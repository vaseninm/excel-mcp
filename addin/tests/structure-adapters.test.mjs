import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { OfficeSheetAdapter } = await loadBridgeModule("src/excel/sheets.ts");
const { OfficeStructureAdapter } = await loadBridgeModule("src/excel/structure.ts");

function fakeSheets(initialNames, activeName = initialNames[0]) {
  const state = {
    runs: 0,
    syncs: 0,
    operations: [],
    activeName,
    records: new Map(
      initialNames.map((name, index) => [
        name,
        {
          id: `sheet-${index + 1}`,
          name,
          visibility: "Visible",
          usedRange: name === "Data" ? "Data!A1:C4" : null,
        },
      ]),
    ),
  };

  function sheetProxy(record) {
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
      isNullObject: false,
      get name() {
        return record.name;
      },
      set name(value) {
        const previous = record.name;
        state.records.delete(previous);
        record.name = value;
        state.records.set(value, record);
        if (state.activeName === previous) state.activeName = value;
        state.operations.push({ kind: "rename", previous, value });
      },
      get visibility() {
        return record.visibility;
      },
      set visibility(value) {
        const previous = record.visibility;
        record.visibility = value;
        state.operations.push({ kind: "visibility", name: record.name, previous, value });
      },
      load(properties) {
        state.operations.push({ kind: "load-sheet", name: record.name, properties });
      },
      activate() {
        state.activeName = record.name;
        state.operations.push({ kind: "activate", name: record.name });
      },
      delete() {
        state.records.delete(record.name);
        state.operations.push({ kind: "delete", name: record.name });
        if (state.activeName === record.name) state.activeName = state.records.keys().next().value;
      },
      getUsedRangeOrNullObject() {
        const address = record.usedRange;
        return {
          address: address ?? "",
          rowCount: address ? 4 : 0,
          columnCount: address ? 3 : 0,
          isNullObject: address === null,
          load(properties) {
            state.operations.push({ kind: "load-used-range", name: record.name, properties });
          },
        };
      },
    };
  }

  const worksheets = {
    get items() {
      return [...state.records.values()].map(sheetProxy);
    },
    load(properties) {
      state.operations.push({ kind: "load-sheets", properties });
    },
    getActiveWorksheet() {
      return sheetProxy(state.records.get(state.activeName));
    },
    getItemOrNullObject(name) {
      state.operations.push({ kind: "lookup", name });
      return sheetProxy(state.records.get(name));
    },
    add(name) {
      const record = {
        id: `sheet-${state.records.size + 1}`,
        name,
        visibility: "Visible",
        usedRange: null,
      };
      state.records.set(name, record);
      state.operations.push({ kind: "add", name });
      return sheetProxy(record);
    },
  };
  const context = {
    workbook: {
      name: "Book.xlsx",
      worksheets,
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

test("sheet adapter checks uniqueness before creating and preserves donor activation behavior", async () => {
  const excel = fakeSheets(["Data", "Archive"], "Data");
  const adapter = new OfficeSheetAdapter(excel.run);

  assert.deepEqual(await adapter.create({ name: "  Report  " }), {
    workbook: "Book.xlsx",
    sheet: "Report",
    sheetId: "sheet-3",
    activeSheet: "Report",
    created: true,
  });
  assert.equal(excel.state.syncs, 2);
  assert.deepEqual(
    excel.state.operations.filter(
      ({ kind }) => kind === "lookup" || kind === "add" || kind === "activate",
    ),
    [
      { kind: "lookup", name: "Report" },
      { kind: "add", name: "Report" },
      { kind: "activate", name: "Report" },
    ],
  );

  await assert.rejects(
    () => adapter.create({ name: "Archive", activate: false }),
    (error) => error?.code === "INVALID_ARGUMENTS" && /already exists/.test(error.message),
  );
  assert.equal(excel.state.operations.filter(({ kind }) => kind === "add").length, 1);
});

test("sheet adapter characterizes rename no-op, conflict, missing target, and active-name refresh", async () => {
  const noopExcel = fakeSheets(["Data", "Archive"], "Data");
  const noop = await new OfficeSheetAdapter(noopExcel.run).rename({
    name: "Data",
    newName: "Data",
  });
  assert.equal(noop.renamed, false);
  assert.equal(noopExcel.state.syncs, 1);
  assert.equal(
    noopExcel.state.operations.some(({ kind }) => kind === "rename"),
    false,
  );

  const excel = fakeSheets(["Data", "Archive"], "Data");
  const adapter = new OfficeSheetAdapter(excel.run);
  assert.deepEqual(await adapter.rename({ name: "Data", newName: "Revenue" }), {
    workbook: "Book.xlsx",
    sheet: "Revenue",
    sheetId: "sheet-1",
    activeSheet: "Revenue",
    previousSheet: "Data",
    renamed: true,
  });
  assert.equal(excel.state.syncs, 3);

  await assert.rejects(
    () => adapter.rename({ name: "Revenue", newName: "Archive" }),
    (error) => error?.code === "INVALID_ARGUMENTS" && /already exists/.test(error.message),
  );
  await assert.rejects(
    () => adapter.rename({ name: "Missing", newName: "Other" }),
    (error) => error?.code === "SHEET_NOT_FOUND",
  );
});

test("sheet adapter activates with used-range metadata and rejects a missing sheet", async () => {
  const excel = fakeSheets(["Start", "Data"], "Start");
  const adapter = new OfficeSheetAdapter(excel.run);
  assert.deepEqual(await adapter.activate("Data"), {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-2",
    activeSheet: "Data",
    previousSheet: "Start",
    usedRange: { address: "A1:C4", rowCount: 4, columnCount: 3 },
  });
  assert.equal(excel.state.syncs, 2);
  await assert.rejects(
    () => adapter.activate("Missing"),
    (error) => error?.code === "SHEET_NOT_FOUND",
  );
});

test("sheet adapter refuses last-sheet deletion and otherwise uses native delete", async () => {
  const last = fakeSheets(["Only"]);
  await assert.rejects(
    () => new OfficeSheetAdapter(last.run).delete("Only"),
    (error) => error?.code === "INVALID_ARGUMENTS" && /last worksheet/.test(error.message),
  );
  assert.equal(
    last.state.operations.some(({ kind }) => kind === "delete"),
    false,
  );

  const excel = fakeSheets(["Data", "Archive"], "Data");
  const result = await new OfficeSheetAdapter(excel.run).delete("Data");
  assert.deepEqual(result, {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-1",
    activeSheet: "Archive",
    remainingSheets: 1,
    deleted: true,
  });
  assert.equal(excel.state.syncs, 3);
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind === "delete"),
    [{ kind: "delete", name: "Data" }],
  );
});

test("sheet adapter hides an active sheet via a visible fallback and unhides idempotently", async () => {
  const excel = fakeSheets(["Data", "Archive"], "Data");
  const adapter = new OfficeSheetAdapter(excel.run);
  assert.deepEqual(await adapter.setVisibility({ name: "Data", visible: false }), {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-1",
    activeSheet: "Archive",
    previousVisibility: "Visible",
    visibility: "Hidden",
    changed: true,
  });
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind === "activate" || kind === "visibility"),
    [
      { kind: "activate", name: "Archive" },
      { kind: "visibility", name: "Data", previous: "Visible", value: "Hidden" },
    ],
  );

  assert.equal((await adapter.setVisibility({ name: "Data", visible: false })).changed, false);
  assert.deepEqual(await adapter.setVisibility({ name: "Data", visible: true }), {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-1",
    activeSheet: "Archive",
    previousVisibility: "Hidden",
    visibility: "Visible",
    changed: true,
  });

  const lastVisible = fakeSheets(["Only"]);
  await assert.rejects(
    () => new OfficeSheetAdapter(lastVisible.run).setVisibility({ name: "Only", visible: false }),
    (error) => error?.code === "INVALID_ARGUMENTS" && /last visible/.test(error.message),
  );
  assert.equal(
    lastVisible.state.operations.some(({ kind }) => kind === "visibility"),
    false,
  );
});

function fakeStructure({ missing = false } = {}) {
  const state = { runs: 0, syncs: 0, operations: [] };
  const context = {
    workbook: {
      name: "Book.xlsx",
      load(properties) {
        state.operations.push({ kind: "load-workbook", properties });
      },
      worksheets: {
        getItemOrNullObject(name) {
          state.operations.push({ kind: "lookup", name });
          if (missing) {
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
            id: "sheet-data",
            name,
            isNullObject: false,
            freezePanes: {
              unfreeze() {
                state.operations.push({ kind: "unfreeze-panes" });
              },
              freezeRows(count) {
                state.operations.push({ kind: "freeze-rows", count });
              },
              freezeColumns(count) {
                state.operations.push({ kind: "freeze-columns", count });
              },
            },
            load(properties) {
              state.operations.push({ kind: "load-sheet", properties });
            },
            getRange(address) {
              state.operations.push({ kind: "range", address });
              return {
                address: `${name}!${address}`,
                format: {
                  set rowHeight(value) {
                    state.operations.push({ kind: "row-height", address, value });
                  },
                  set columnWidth(value) {
                    state.operations.push({ kind: "column-width", address, value });
                  },
                  autofitRows() {
                    state.operations.push({ kind: "autofit-rows", address });
                  },
                  autofitColumns() {
                    state.operations.push({ kind: "autofit-columns", address });
                  },
                },
                load(properties) {
                  state.operations.push({ kind: "load-range", properties });
                },
                insert(direction) {
                  state.operations.push({ kind: "insert", address, direction });
                },
                delete(direction) {
                  state.operations.push({ kind: "delete", address, direction });
                },
                merge(across) {
                  state.operations.push({ kind: "merge", address, across });
                },
                unmerge() {
                  state.operations.push({ kind: "unmerge", address });
                },
                set rowHidden(value) {
                  state.operations.push({ kind: "row-hidden", address, value });
                },
                set columnHidden(value) {
                  state.operations.push({ kind: "column-hidden", address, value });
                },
              };
            },
          };
        },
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

test("structure adapter preserves native row and column insert/delete directions", async () => {
  const excel = fakeStructure();
  const adapter = new OfficeStructureAdapter(excel.run);
  assert.equal((await adapter.insertRows({ sheet: "Data", row: 3, count: 2 })).address, "3:4");
  assert.equal((await adapter.deleteRows({ sheet: "Data", row: 8, count: 2 })).address, "8:9");
  assert.deepEqual(await adapter.insertColumns({ sheet: "Data", column: "b", count: 3 }), {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-data",
    address: "B:D",
    column: "B",
    count: 3,
  });
  assert.equal(
    (await adapter.deleteColumns({ sheet: "Data", column: "XFD", count: 1 })).address,
    "XFD:XFD",
  );
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind === "insert" || kind === "delete"),
    [
      { kind: "insert", address: "3:4", direction: "Down" },
      { kind: "delete", address: "8:9", direction: "Up" },
      { kind: "insert", address: "B:D", direction: "Right" },
      { kind: "delete", address: "XFD:XFD", direction: "Left" },
    ],
  );
  assert.equal(excel.state.syncs, 8);
});

test("structure adapter validates grid bounds before Excel.run and reports missing sheets explicitly", async () => {
  const excel = fakeStructure();
  const adapter = new OfficeStructureAdapter(excel.run);
  for (const input of [
    () => adapter.insertRows({ sheet: "Data", row: 0, count: 1 }),
    () => adapter.insertRows({ sheet: "Data", row: 1_048_576, count: 2 }),
    () => adapter.deleteColumns({ sheet: "Data", column: "XFE", count: 1 }),
    () => adapter.deleteColumns({ sheet: "Data", column: "XFD", count: 2 }),
    () => adapter.insertColumns({ sheet: "", column: "A", count: 1 }),
  ]) {
    await assert.rejects(input, (error) => error?.code === "INVALID_ARGUMENTS");
  }
  assert.equal(excel.state.runs, 0);

  const missing = fakeStructure({ missing: true });
  await assert.rejects(
    () =>
      new OfficeStructureAdapter(missing.run).insertRows({ sheet: "Missing", row: 1, count: 1 }),
    (error) => error?.code === "SHEET_NOT_FOUND",
  );
  assert.equal(missing.state.syncs, 1);
  assert.equal(
    missing.state.operations.some(({ kind }) => kind === "insert"),
    false,
  );
});

test("structure adapter hides and unhides whole native row and column ranges", async () => {
  const excel = fakeStructure();
  const adapter = new OfficeStructureAdapter(excel.run);
  assert.equal(
    (await adapter.setRowsHidden({ sheet: "Data", row: 5, count: 2 }, true)).address,
    "5:6",
  );
  assert.equal(
    (await adapter.setRowsHidden({ sheet: "Data", row: 5, count: 2 }, false)).address,
    "5:6",
  );
  assert.equal(
    (await adapter.setColumnsHidden({ sheet: "Data", column: "C", count: 2 }, true)).address,
    "C:D",
  );
  assert.equal(
    (await adapter.setColumnsHidden({ sheet: "Data", column: "C", count: 2 }, false)).address,
    "C:D",
  );
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind.endsWith("-hidden")),
    [
      { kind: "row-hidden", address: "5:6", value: true },
      { kind: "row-hidden", address: "5:6", value: false },
      { kind: "column-hidden", address: "C:D", value: true },
      { kind: "column-hidden", address: "C:D", value: false },
    ],
  );
});

test("structure adapter sets whole-axis sizes and autofits an explicit bounded range", async () => {
  const excel = fakeStructure();
  const adapter = new OfficeStructureAdapter(excel.run);
  assert.equal(
    (await adapter.setRowHeight({ sheet: "Data", row: 2, count: 3 }, 24.5)).address,
    "2:4",
  );
  assert.equal(
    (await adapter.setColumnWidth({ sheet: "Data", column: "B", count: 2 }, 18)).address,
    "B:C",
  );
  assert.equal((await adapter.autofitRows({ sheet: "Data", range: "b2:a1" })).address, "A1:B2");
  assert.equal(
    (await adapter.autofitColumns({ sheet: "Data", range: "$C$3:$D$4" })).address,
    "C3:D4",
  );
  assert.deepEqual(
    excel.state.operations.filter(
      ({ kind }) => kind === "row-height" || kind === "column-width" || kind.startsWith("autofit-"),
    ),
    [
      { kind: "row-height", address: "2:4", value: 24.5 },
      { kind: "column-width", address: "B:C", value: 18 },
      { kind: "autofit-rows", address: "A1:B2" },
      { kind: "autofit-columns", address: "C3:D4" },
    ],
  );
});

test("structure sizing rejects invalid dimensions and autofit ranges before Excel.run", async () => {
  const excel = fakeStructure();
  const adapter = new OfficeStructureAdapter(excel.run);
  for (const invoke of [
    () => adapter.setRowHeight({ sheet: "Data", row: 1, count: 1 }, -1),
    () => adapter.setColumnWidth({ sheet: "Data", column: "A", count: 1 }, Number.NaN),
    () => adapter.autofitRows({ sheet: "Data", range: "A:A" }),
    () => adapter.autofitColumns({ sheet: "Data", range: "Other!A1" }),
  ]) {
    await assert.rejects(invoke);
  }
  assert.equal(excel.state.runs, 0);
});

test("structure adapter maps a first-unfrozen cell to native pane counts", async () => {
  const excel = fakeStructure();
  const adapter = new OfficeStructureAdapter(excel.run, () => true);
  assert.deepEqual(await adapter.freezePanes({ sheet: "Data", range: "$C$4" }), {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-data",
    address: "C4",
  });
  assert.equal((await adapter.freezePanes({ sheet: "Data", range: "A1" })).address, "A1");
  assert.equal((await adapter.unfreezePanes({ sheet: "Data" })).address, "A1");
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind.includes("freeze")),
    [
      { kind: "unfreeze-panes" },
      { kind: "freeze-rows", count: 3 },
      { kind: "freeze-columns", count: 2 },
      { kind: "unfreeze-panes" },
      { kind: "unfreeze-panes" },
    ],
  );
});

test("structure adapter merges and unmerges canonical native ranges", async () => {
  const excel = fakeStructure();
  const adapter = new OfficeStructureAdapter(excel.run, () => true);
  assert.equal((await adapter.mergeRange({ sheet: "Data", range: "B2:A1" })).address, "A1:B2");
  assert.equal(
    (await adapter.unmergeRange({ sheet: "Data", range: "$C$3:$D$4" })).address,
    "C3:D4",
  );
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind === "merge" || kind === "unmerge"),
    [
      { kind: "merge", address: "A1:B2", across: false },
      { kind: "unmerge", address: "C3:D4" },
    ],
  );
});

test("pane and merge capability checks fail before Excel.run", async () => {
  const excel = fakeStructure();
  const adapter = new OfficeStructureAdapter(excel.run, () => false);
  await assert.rejects(
    () => adapter.freezePanes({ sheet: "Data", range: "B2" }),
    (error) => error?.code === "API_NOT_SUPPORTED" && /1\.7/.test(error.message),
  );
  await assert.rejects(
    () => adapter.mergeRange({ sheet: "Data", range: "A1:B2" }),
    (error) => error?.code === "API_NOT_SUPPORTED" && /1\.2/.test(error.message),
  );
  await assert.rejects(
    () => adapter.freezePanes({ sheet: "Data", range: "A1:A2" }),
    (error) => error?.code === "INVALID_ARGUMENTS",
  );
  assert.equal(excel.state.runs, 0);
});
