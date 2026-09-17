import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { OfficePivotTableObjectAdapter } = await loadBridgeModule(
  "src/excel/pivot-object-adapter.ts",
);
const { createModifyObjectHandler } = await loadBridgeModule("src/excel/handlers.ts");
const { createUnavailableObjectAdapters } = await loadBridgeModule("src/excel/objects.ts");

function fakePivotExcel(options = {}) {
  const state = {
    runs: 0,
    syncs: 0,
    nextPivot: 10,
    operations: [],
    pivots: (options.pivots ?? []).map((pivot) => ({ ...pivot })),
    sheets: new Map(
      (
        options.sheets ?? [
          { id: "sheet-dashboard", name: "Dashboard" },
          { id: "sheet-data", name: "Data" },
        ]
      ).map((sheet) => [sheet.name, { ...sheet }]),
    ),
  };

  function rangeProxy(sheet, address) {
    return {
      address: `${sheet}!${address}`,
      load(properties) {
        state.operations.push({ kind: "load-range", sheet, address, properties });
      },
    };
  }

  function pivotProxy(record) {
    return {
      get id() {
        return record.id;
      },
      get name() {
        return record.name;
      },
      layout: {
        getRange() {
          state.operations.push({ kind: "pivot-range", id: record.id });
          const separator = record.range.indexOf("!");
          return rangeProxy(record.range.slice(0, separator), record.range.slice(separator + 1));
        },
      },
      load(properties) {
        state.operations.push({ kind: "load-pivot", id: record.id, properties });
      },
      refresh() {
        state.operations.push({ kind: "refresh-pivot", id: record.id });
      },
      delete() {
        state.pivots = state.pivots.filter((pivot) => pivot.id !== record.id);
        state.operations.push({ kind: "delete-pivot", id: record.id, name: record.name });
      },
      getDataSourceString() {
        state.operations.push({ kind: "pivot-source-string", id: record.id });
        return { value: record.source };
      },
      getDataSourceType() {
        state.operations.push({ kind: "pivot-source-type", id: record.id });
        return { value: record.sourceType };
      },
    };
  }

  function collection(sheet) {
    return {
      get items() {
        return state.pivots
          .filter((pivot) => sheet === undefined || pivot.sheet === sheet)
          .map(pivotProxy);
      },
      load(properties) {
        state.operations.push({ kind: "load-pivots", sheet: sheet ?? "workbook", properties });
      },
      add(name, sourceRange, destinationRange) {
        const record = {
          id: `pivot-${state.nextPivot}`,
          name,
          sheet,
          source: sourceRange.address,
          sourceType: "LocalRange",
          range: destinationRange.address,
        };
        state.nextPivot += 1;
        state.pivots.push(record);
        state.operations.push({
          kind: "add-pivot",
          name,
          source: sourceRange.address,
          destination: destinationRange.address,
        });
        return pivotProxy(record);
      },
    };
  }

  function worksheetProxy(record) {
    if (!record) {
      return {
        id: "",
        name: "",
        isNullObject: true,
        load(properties) {
          state.operations.push({ kind: "load-null-sheet", properties });
        },
      };
    }
    return {
      id: record.id,
      name: record.name,
      isNullObject: false,
      pivotTables: collection(record.name),
      load(properties) {
        state.operations.push({ kind: "load-sheet", name: record.name, properties });
      },
      getRange(address) {
        state.operations.push({ kind: "get-range", sheet: record.name, address });
        return rangeProxy(record.name, address);
      },
    };
  }

  const context = {
    workbook: {
      name: "Book.xlsx",
      pivotTables: collection(),
      worksheets: {
        getItemOrNullObject(name) {
          state.operations.push({ kind: "lookup-sheet", name });
          return worksheetProxy(state.sheets.get(name));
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

function existingPivot(overrides = {}) {
  return {
    id: "pivot-sales",
    name: "SalesPivot",
    sheet: "Dashboard",
    source: "Data!A1:C20",
    sourceType: "LocalRange",
    range: "Dashboard!E2:G10",
    ...overrides,
  };
}

test("pivot adapter lists capabilities and creates a cross-sheet PivotTable", async () => {
  const excel = fakePivotExcel({ pivots: [existingPivot()] });
  const adapter = new OfficePivotTableObjectAdapter(excel.run, () => true);

  const listed = await adapter.execute({
    objectType: "pivot_table",
    action: "list",
    sheet: "Dashboard",
  });
  assert.deepEqual(listed.details, {
    objects: [{ id: "pivot-sales", name: "SalesPivot" }],
    capabilities: {
      list: true,
      create: true,
      inspect: true,
      refresh: true,
      delete: true,
      source_metadata: true,
      modify_source: false,
    },
  });

  const created = await adapter.execute({
    objectType: "pivot_table",
    action: "create",
    sheet: "Dashboard",
    name: "ForecastPivot",
    sourceRange: "'Data'!$A$1:$D$30",
    range: "$J$2",
  });
  assert.equal(created.affectedObject, "ForecastPivot");
  assert.equal(created.details.id, "pivot-10");
  assert.equal(created.details.source_range, "Data!A1:D30");
  assert.equal(created.details.range, "Dashboard!J2");
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind === "add-pivot"),
    [
      {
        kind: "add-pivot",
        name: "ForecastPivot",
        source: "Data!A1:D30",
        destination: "Dashboard!J2",
      },
    ],
  );
});

test("pivot inspect, refresh and delete preserve native identity", async () => {
  const excel = fakePivotExcel({ pivots: [existingPivot()] });
  const adapter = new OfficePivotTableObjectAdapter(excel.run, () => true);

  const inspected = await adapter.execute({
    objectType: "pivot_table",
    action: "inspect",
    sheet: "Dashboard",
    name: "pivot-sales",
  });
  assert.deepEqual(inspected.details.source, {
    available: true,
    type: "LocalRange",
    reference: "Data!A1:C20",
  });
  assert.equal(inspected.details.range, "Dashboard!E2:G10");

  const refreshed = await adapter.execute({
    objectType: "pivot_table",
    action: "refresh",
    sheet: "Dashboard",
    name: "salespivot",
  });
  assert.equal(refreshed.affectedObject, "SalesPivot");
  assert.equal(refreshed.details.refreshed, true);
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind === "refresh-pivot"),
    [{ kind: "refresh-pivot", id: "pivot-sales" }],
  );

  const deleted = await adapter.execute({
    objectType: "pivot_table",
    action: "delete",
    sheet: "Dashboard",
    name: "pivot-sales",
  });
  assert.equal(deleted.affectedObject, "SalesPivot");
  assert.equal(excel.state.pivots.length, 0);
});

test("pivot inspect degrades source metadata without hiding supported inspection", async () => {
  const excel = fakePivotExcel({ pivots: [existingPivot()] });
  const adapter = new OfficePivotTableObjectAdapter(excel.run, (version) => version !== "1.15");

  const inspected = await adapter.execute({
    objectType: "pivot_table",
    action: "inspect",
    sheet: "Dashboard",
    name: "SalesPivot",
  });
  assert.deepEqual(inspected.details.source, {
    available: false,
    reason: "pivot table source metadata requires ExcelApi 1.15",
  });
  assert.equal(inspected.details.capabilities.source_metadata, false);
  assert.equal(
    excel.state.operations.filter(({ kind }) => kind.startsWith("pivot-source-")).length,
    0,
  );
});

test("pivot source update is explicit API_NOT_SUPPORTED before Excel.run", async () => {
  const excel = fakePivotExcel({ pivots: [existingPivot()] });
  const adapter = new OfficePivotTableObjectAdapter(excel.run, () => true);

  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "pivot_table",
        action: "update",
        sheet: "Dashboard",
        name: "SalesPivot",
        sourceRange: "Data!A1:D30",
      }),
    (error) =>
      error.code === "API_NOT_SUPPORTED" && /not exposed.*Office\.js API/.test(error.message),
  );
  assert.equal(excel.state.runs, 0);
});

test("pivot adapter rejects invalid creation and missing objects without mutation", async () => {
  const excel = fakePivotExcel({ pivots: [existingPivot()] });
  const adapter = new OfficePivotTableObjectAdapter(excel.run, () => true);

  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "pivot_table",
        action: "create",
        sheet: "Dashboard",
        name: "WideDestination",
        sourceRange: "Data!A1:C20",
        range: "J2:K3",
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /single cell/.test(error.message),
  );
  assert.equal(excel.state.runs, 0);

  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "pivot_table",
        action: "create",
        sheet: "Dashboard",
        name: "salespivot",
        sourceRange: "Data!A1:C20",
        range: "J2",
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /already exists/.test(error.message),
  );
  assert.equal(excel.state.operations.filter(({ kind }) => kind === "add-pivot").length, 0);

  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "pivot_table",
        action: "refresh",
        sheet: "Dashboard",
        name: "Missing",
      }),
    (error) => error.code === "OBJECT_NOT_FOUND",
  );
  assert.equal(excel.state.operations.filter(({ kind }) => kind === "refresh-pivot").length, 0);
});

test("pivot capability checks fail before Excel.run", async () => {
  const noIds = fakePivotExcel();
  await assert.rejects(
    () =>
      new OfficePivotTableObjectAdapter(noIds.run, () => false).execute({
        objectType: "pivot_table",
        action: "list",
        sheet: "Dashboard",
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && /ExcelApi 1.5/.test(error.message),
  );
  assert.equal(noIds.state.runs, 0);

  const oldExcel = fakePivotExcel();
  const oldAdapter = new OfficePivotTableObjectAdapter(
    oldExcel.run,
    (version) => version !== "1.8",
  );
  await assert.rejects(
    () =>
      oldAdapter.execute({
        objectType: "pivot_table",
        action: "create",
        sheet: "Dashboard",
        name: "ForecastPivot",
        sourceRange: "Data!A1:C20",
        range: "J2",
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && /ExcelApi 1.8/.test(error.message),
  );
  assert.equal(oldExcel.state.runs, 0);
});

test("modify_object maps PivotTable source and destination through the native adapter", async () => {
  const excel = fakePivotExcel();
  const adapters = createUnavailableObjectAdapters();
  adapters.pivot_table = new OfficePivotTableObjectAdapter(excel.run, () => true);
  const handler = createModifyObjectHandler(adapters);

  const outcome = await handler({
    args: {
      object_type: "pivot_table",
      action: "create",
      sheet: "Dashboard",
      name: "ForecastPivot",
      source_range: "Data!A1:D30",
      range: "J2",
    },
    operationId: "operation-create-pivot",
    session: "session-a",
    tool: "modify_object",
    requestId: "request-create-pivot",
    nonce: "nonce-create-pivot",
    deliveryId: "delivery-create-pivot",
  });

  assert.equal(outcome.result.success, true);
  assert.equal(outcome.result.object_type, "pivot_table");
  assert.equal(outcome.result.affected_object, "ForecastPivot");
  assert.equal(outcome.result.source_range, "Data!A1:D30");
  assert.equal(outcome.result.range, "Dashboard!J2");
  assert.equal(outcome.mutation.outcome, "applied");
});
