import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { OfficeNamedRangeObjectAdapter, OfficeTableObjectAdapter, createOfficeObjectAdapters } =
  await loadBridgeModule("src/excel/office-object-adapters.ts");
const { createModifyObjectHandler } = await loadBridgeModule("src/excel/handlers.ts");
const { createUnavailableObjectAdapters } = await loadBridgeModule("src/excel/objects.ts");

function fakeObjectExcel(options = {}) {
  const state = {
    runs: 0,
    syncs: 0,
    operations: [],
    nextTable: 10,
    tables: new Map(),
    names: new Map(),
    sheetExists: options.sheetExists !== false,
  };
  for (const table of options.tables ?? []) state.tables.set(table.name, { ...table });
  for (const item of options.names ?? [])
    state.names.set(item.name, { scope: "Worksheet", ...item });

  function findTable(key) {
    return [...state.tables.values()].find((item) => item.name === key || item.id === key);
  }

  function rangeProxy(address, isNullObject = false) {
    return {
      address: address ?? "",
      isNullObject,
      load(properties) {
        state.operations.push({ kind: "load-range", address: address ?? "", properties });
      },
    };
  }

  function tableProxy(record) {
    if (!record) {
      return {
        id: "",
        name: "",
        showHeaders: false,
        showTotals: false,
        isNullObject: true,
        load(properties) {
          state.operations.push({ kind: "load-null-table", properties });
        },
      };
    }
    return {
      get id() {
        return record.id;
      },
      get name() {
        return record.name;
      },
      set name(value) {
        const previous = record.name;
        state.tables.delete(previous);
        record.name = value;
        state.tables.set(value, record);
        state.operations.push({ kind: "rename-table", previous, value });
      },
      get showHeaders() {
        return record.showHeaders;
      },
      set showHeaders(value) {
        record.showHeaders = value;
        state.operations.push({ kind: "table-headers", name: record.name, value });
      },
      get showTotals() {
        return record.showTotals;
      },
      isNullObject: false,
      load(properties) {
        state.operations.push({ kind: "load-table", name: record.name, properties });
      },
      getRange() {
        return rangeProxy(record.range);
      },
      resize(range) {
        record.range = range.address;
        state.operations.push({ kind: "resize-table", name: record.name, range: range.address });
      },
      delete() {
        state.tables.delete(record.name);
        state.operations.push({ kind: "delete-table", id: record.id, name: record.name });
      },
    };
  }

  function formulaRange(formula) {
    if (typeof formula !== "string" || !formula.startsWith("=")) return null;
    const reference = formula.slice(1).replaceAll("$", "");
    if (/[()]/.test(reference) || !reference.includes("!")) return null;
    return reference.replace(/^'([^']+)'!/, "$1!");
  }

  function namedItemProxy(record) {
    if (!record) {
      return {
        name: "",
        scope: "",
        type: "",
        formula: "",
        isNullObject: true,
        load(properties) {
          state.operations.push({ kind: "load-null-name", properties });
        },
      };
    }
    return {
      get name() {
        return record.name;
      },
      get scope() {
        return record.scope;
      },
      get type() {
        return record.type;
      },
      get formula() {
        return record.formula;
      },
      set formula(value) {
        record.formula = value;
        record.range = formulaRange(value);
        record.type = record.range ? "Range" : "String";
        state.operations.push({ kind: "set-name-formula", name: record.name, value });
      },
      isNullObject: false,
      load(properties) {
        state.operations.push({ kind: "load-name", name: record.name, properties });
      },
      getRangeOrNullObject() {
        return rangeProxy(record.range, !record.range);
      },
      delete() {
        state.names.delete(record.name);
        state.operations.push({ kind: "delete-name", name: record.name });
      },
    };
  }

  const tables = {
    get items() {
      return [...state.tables.values()].map(tableProxy);
    },
    load(properties) {
      state.operations.push({ kind: "load-tables", properties });
    },
    getItemOrNullObject(key) {
      state.operations.push({ kind: "lookup-table", key });
      return tableProxy(findTable(key));
    },
    add(range, hasHeaders) {
      const record = {
        id: `table-${state.nextTable}`,
        name: `Table${state.nextTable}`,
        range: range.address,
        showHeaders: hasHeaders,
        showTotals: false,
      };
      state.nextTable += 1;
      state.tables.set(record.name, record);
      state.operations.push({ kind: "add-table", range: range.address, hasHeaders });
      return tableProxy(record);
    },
  };

  const names = {
    get items() {
      return [...state.names.values()].map(namedItemProxy);
    },
    load(properties) {
      state.operations.push({ kind: "load-names", properties });
    },
    getItemOrNullObject(name) {
      state.operations.push({ kind: "lookup-name", name });
      return namedItemProxy(state.names.get(name));
    },
    add(name, reference) {
      const range = typeof reference === "string" ? formulaRange(reference) : reference.address;
      const record = {
        name,
        scope: "Worksheet",
        type: range ? "Range" : "String",
        formula: typeof reference === "string" ? reference : `=${reference.address}`,
        range,
      };
      state.names.set(name, record);
      state.operations.push({
        kind: "add-name",
        name,
        reference: typeof reference === "string" ? reference : reference.address,
      });
      return namedItemProxy(record);
    },
  };

  const worksheet = state.sheetExists
    ? {
        id: "sheet-data",
        name: "Data",
        isNullObject: false,
        tables,
        names,
        load(properties) {
          state.operations.push({ kind: "load-sheet", properties });
        },
        getRange(address) {
          state.operations.push({ kind: "get-range", address });
          return rangeProxy(`Data!${address}`);
        },
      }
    : {
        id: "",
        name: "",
        isNullObject: true,
        load(properties) {
          state.operations.push({ kind: "load-null-sheet", properties });
        },
      };
  const context = {
    workbook: {
      name: "Book.xlsx",
      tables,
      worksheets: {
        getItemOrNullObject(name) {
          state.operations.push({ kind: "lookup-sheet", name });
          return name === "Data" ? worksheet : { ...worksheet, isNullObject: true };
        },
      },
      load(properties) {
        state.operations.push({ kind: "load-workbook", properties });
      },
    },
    async sync() {
      state.syncs += 1;
    },
  };

  return {
    state,
    async run(batch) {
      state.runs += 1;
      return batch(context);
    },
  };
}

test("table adapter lists, creates, updates and deletes by native name or id", async () => {
  const excel = fakeObjectExcel({
    tables: [
      {
        id: "table-sales",
        name: "Sales",
        range: "Data!A1:B3",
        showHeaders: true,
        showTotals: false,
      },
    ],
  });
  const adapter = new OfficeTableObjectAdapter(excel.run, () => true);

  assert.deepEqual(await adapter.execute({ objectType: "table", action: "list", sheet: "Data" }), {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-data",
    objectType: "table",
    action: "list",
    details: {
      objects: [
        {
          id: "table-sales",
          name: "Sales",
          range: "Data!A1:B3",
          has_headers: true,
          show_totals: false,
        },
      ],
    },
  });

  const created = await adapter.execute({
    objectType: "table",
    action: "create",
    sheet: "Data",
    name: "Forecast",
    sourceRange: "'Data'!$D$1:$E$3",
    hasHeaders: false,
  });
  assert.equal(created.affectedObject, "Forecast");
  assert.deepEqual(created.details, {
    id: "table-10",
    name: "Forecast",
    range: "Data!D1:E3",
    has_headers: false,
    show_totals: false,
  });

  const updated = await adapter.execute({
    objectType: "table",
    action: "update",
    sheet: "Data",
    name: "table-10",
    sourceRange: "F1:G4",
    hasHeaders: true,
  });
  assert.equal(updated.affectedObject, "Forecast");
  assert.deepEqual(updated.details, {
    id: "table-10",
    name: "Forecast",
    range: "Data!F1:G4",
    has_headers: true,
    show_totals: false,
  });

  const deleted = await adapter.execute({
    objectType: "table",
    action: "delete",
    sheet: "Data",
    name: "table-10",
  });
  assert.equal(deleted.affectedObject, "Forecast");
  assert.equal(excel.state.tables.has("Forecast"), false);
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) =>
      ["add-table", "resize-table", "table-headers", "delete-table"].includes(kind),
    ),
    [
      { kind: "add-table", range: "Data!D1:E3", hasHeaders: false },
      { kind: "resize-table", name: "Forecast", range: "Data!F1:G4" },
      { kind: "table-headers", name: "Forecast", value: true },
      { kind: "delete-table", id: "table-10", name: "Forecast" },
    ],
  );
});

test("table adapter rejects unsafe source routing and unavailable resize before Excel.run", async () => {
  const wrongSheet = fakeObjectExcel();
  const adapter = new OfficeTableObjectAdapter(wrongSheet.run, () => true);
  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "table",
        action: "create",
        sheet: "Data",
        name: "WrongSheet",
        sourceRange: "Other!A1:B2",
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /target sheet/.test(error.message),
  );
  assert.equal(wrongSheet.state.runs, 0);

  const unsupported = fakeObjectExcel();
  const unsupportedAdapter = new OfficeTableObjectAdapter(
    unsupported.run,
    (version) => version !== "1.13",
  );
  await assert.rejects(
    () =>
      unsupportedAdapter.execute({
        objectType: "table",
        action: "update",
        sheet: "Data",
        name: "Sales",
        sourceRange: "A1:B4",
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && /ExcelApi 1.13/.test(error.message),
  );
  assert.equal(unsupported.state.runs, 0);
});

test("table adapter distinguishes missing sheets, missing objects and duplicate names", async () => {
  const missingSheet = fakeObjectExcel({ sheetExists: false });
  await assert.rejects(
    () =>
      new OfficeTableObjectAdapter(missingSheet.run).execute({
        objectType: "table",
        action: "list",
        sheet: "Data",
      }),
    (error) => error.code === "SHEET_NOT_FOUND",
  );

  const excel = fakeObjectExcel({
    tables: [
      {
        id: "table-sales",
        name: "Sales",
        range: "Data!A1:B3",
        showHeaders: true,
        showTotals: false,
      },
    ],
  });
  const adapter = new OfficeTableObjectAdapter(excel.run);
  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "table",
        action: "create",
        sheet: "Data",
        name: "Sales",
        sourceRange: "D1:E3",
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /already exists/.test(error.message),
  );
  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "table",
        action: "delete",
        sheet: "Data",
        name: "Missing",
      }),
    (error) => error.code === "OBJECT_NOT_FOUND",
  );
  assert.equal(excel.state.operations.filter(({ kind }) => kind === "add-table").length, 0);
});

test("named-range adapter keeps worksheet scope through list, create, update and delete", async () => {
  const excel = fakeObjectExcel({
    names: [
      {
        name: "Input",
        type: "Range",
        formula: "=Data!A1",
        range: "Data!A1",
      },
      {
        name: "TaxRate",
        type: "Double",
        formula: "=0.2",
        range: null,
      },
    ],
  });
  const adapter = new OfficeNamedRangeObjectAdapter(excel.run, () => true);

  const listed = await adapter.execute({
    objectType: "named_range",
    action: "list",
    sheet: "Data",
  });
  assert.deepEqual(listed.details, {
    objects: [
      {
        name: "Input",
        scope: "Worksheet",
        sheet: "Data",
        range: "Data!A1",
      },
    ],
  });

  const created = await adapter.execute({
    objectType: "named_range",
    action: "create",
    sheet: "Data",
    name: "Budget",
    range: "$B$2:$C$4",
  });
  assert.equal(created.affectedObject, "Budget");
  assert.deepEqual(created.details, {
    name: "Budget",
    scope: "Worksheet",
    sheet: "Data",
    range: "Data!B2:C4",
  });

  const updated = await adapter.execute({
    objectType: "named_range",
    action: "update",
    sheet: "Data",
    name: "Budget",
    range: "D1:D2",
  });
  assert.deepEqual(updated.details, {
    name: "Budget",
    scope: "Worksheet",
    sheet: "Data",
    range: "Data!D1:D2",
  });
  assert.equal(excel.state.names.get("Budget").formula, "=Data!D1:D2");

  const deleted = await adapter.execute({
    objectType: "named_range",
    action: "delete",
    sheet: "Data",
    name: "Budget",
  });
  assert.equal(deleted.affectedObject, "Budget");
  assert.equal(excel.state.names.has("Budget"), false);
});

test("named-range adapter rolls back a formula that does not resolve to a range", async () => {
  const excel = fakeObjectExcel({
    names: [
      {
        name: "Input",
        type: "Range",
        formula: "=Data!A1:A2",
        range: "Data!A1:A2",
      },
    ],
  });
  const adapter = new OfficeNamedRangeObjectAdapter(excel.run, () => true);

  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "named_range",
        action: "create",
        sheet: "Data",
        name: "Constant",
        formula: "=42",
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /resolve to a range/.test(error.message),
  );
  assert.equal(excel.state.names.has("Constant"), false);

  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "named_range",
        action: "update",
        sheet: "Data",
        name: "Input",
        formula: "=42",
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /resolve to a range/.test(error.message),
  );
  assert.equal(excel.state.names.get("Input").formula, "=Data!A1:A2");
  assert.equal(excel.state.names.get("Input").range, "Data!A1:A2");
});

test("production object registry enables implemented adapters and keeps pivot fail-closed", async () => {
  const adapters = createOfficeObjectAdapters();
  assert.equal(adapters.table.objectType, "table");
  assert.equal(adapters.chart.objectType, "chart");
  assert.equal(adapters.named_range.objectType, "named_range");
  assert.equal(adapters.conditional_format.objectType, "conditional_format");
  assert.equal(adapters.data_validation.objectType, "data_validation");
  await assert.rejects(
    () =>
      adapters.pivot_table.execute({
        objectType: "pivot_table",
        action: "list",
        sheet: "Data",
      }),
    (error) => error.code === "API_NOT_SUPPORTED",
  );
});

test("modify_object maps protocol table input through the native adapter and safety result", async () => {
  const excel = fakeObjectExcel();
  const adapters = createUnavailableObjectAdapters();
  adapters.table = new OfficeTableObjectAdapter(excel.run, () => true);
  const handler = createModifyObjectHandler(adapters);

  const outcome = await handler({
    args: {
      object_type: "table",
      action: "create",
      sheet: "Data",
      name: "Forecast",
      source_range: "D1:E3",
      has_headers: true,
    },
    operationId: "operation-create-table",
    session: "session-a",
    tool: "modify_object",
    requestId: "request-create-table",
    nonce: "nonce-create-table",
    deliveryId: "delivery-create-table",
  });

  assert.deepEqual(outcome, {
    result: {
      id: "table-10",
      name: "Forecast",
      range: "Data!D1:E3",
      has_headers: true,
      show_totals: false,
      success: true,
      action: "create",
      object_type: "table",
      workbook: "Book.xlsx",
      sheet: "Data",
      sheet_id: "sheet-data",
      scope: "object",
      affected_object: "Forecast",
      summary: "Created table 'Forecast' on 'Data'",
      restore_supported: false,
    },
    mutation: {
      outcome: "applied",
      recovery: { state: "unavailable", reason: "recovery_not_supported" },
    },
  });
});
