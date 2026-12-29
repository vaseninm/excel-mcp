import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const {
  canonicalSnapshotJSON,
  decodeSnapshotChunks,
  digestSnapshot,
  digestFootprint,
  encodeSnapshotChunks,
  sameSnapshotFootprint,
  SetRangeRecoveryCoordinator,
  HostVerifiedSetRangeRestorer,
  snapshotFromLoadedRange,
  OfficeRecoveryStore,
  RestoreConflictError,
  UnsupportedSnapshotStateError,
  WorkbookStructuralContinuity,
} = await loadBridgeModule("src/excel/rollback.ts");

function snapshot(overrides = {}) {
  return {
    version: 1,
    sheet_id: "sheet-1",
    address: "A1:B2",
    row_count: 2,
    column_count: 2,
    cells: [
      [
        { kind: "string", value: "=literal" },
        { kind: "formula", formula: "=A1" },
      ],
      [{ kind: "blank" }, { kind: "number", value: 42 }],
    ],
    number_formats: [
      ["General", "0.00"],
      ["General", "0"],
    ],
    footprint: { contents: true, number_format: true },
    ...overrides,
  };
}

test("typed snapshots distinguish formula-like text from exact A1 formulas", () => {
  const range = {
    address: "'Data'!A1:B2",
    rowIndex: 0,
    columnIndex: 0,
    rowCount: 2,
    columnCount: 2,
    values: [
      ["=literal", 10],
      ["", true],
    ],
    formulas: [
      ["=literal", "=A1"],
      ["", true],
    ],
    valueTypes: [
      ["String", "Double"],
      ["Empty", "Boolean"],
    ],
    numberFormat: [
      ["General", "0.00"],
      ["General", "General"],
    ],
  };
  const typed = snapshotFromLoadedRange(
    "sheet-1",
    range,
    [{ rowIndex: 0, columnIndex: 1, rowCount: 1, columnCount: 1 }],
    true,
    true,
  );
  assert.deepEqual(typed.cells, [
    [
      { kind: "string", value: "=literal" },
      { kind: "formula", formula: "=A1" },
    ],
    [{ kind: "blank" }, { kind: "boolean", value: true }],
  ]);
  assert.equal("values" in typed, false, "computed values are absent from the payload");
});

test("unsupported/error cell types and invalid formula masks fail closed", () => {
  const base = {
    address: "A1",
    rowIndex: 0,
    columnIndex: 0,
    rowCount: 1,
    columnCount: 1,
    values: [["#VALUE!"]],
    formulas: [["#VALUE!"]],
    valueTypes: [["Error"]],
    numberFormat: [["General"]],
  };
  assert.throws(() => snapshotFromLoadedRange("sheet-1", base, [], true, false), /value type/);
  assert.throws(
    () =>
      snapshotFromLoadedRange(
        "sheet-1",
        { ...base, valueTypes: [["Double"]], values: [[1]], formulas: [[1]] },
        [{ rowIndex: 2, columnIndex: 0, rowCount: 1, columnCount: 1 }],
        true,
        false,
      ),
    /outside the target range/,
  );
});

test("snapshot chunks are inert base64url and round trip Unicode/formulas exactly", () => {
  const original = snapshot({
    cells: [
      [
        { kind: "string", value: "Привет =SUM(A1:A2)" },
        { kind: "formula", formula: "='Other Sheet'!$A$1" },
      ],
      [{ kind: "blank" }, { kind: "number", value: 1.25 }],
    ],
  });
  const chunks = encodeSnapshotChunks(original);
  assert.ok(chunks.every((chunk) => /^[A-Za-z0-9_-]*$/.test(chunk)));
  assert.deepEqual(decodeSnapshotChunks(chunks), original);
  assert.throws(() => decodeSnapshotChunks(["=1+1"]), /chunks are invalid/);
});

test("canonical digest ignores object insertion order but not snapshot data", async () => {
  const original = snapshot();
  const reordered = {
    footprint: original.footprint,
    number_formats: original.number_formats,
    cells: original.cells,
    column_count: original.column_count,
    row_count: original.row_count,
    address: original.address,
    sheet_id: original.sheet_id,
    version: original.version,
  };
  assert.equal(canonicalSnapshotJSON(original), canonicalSnapshotJSON(reordered));
  assert.equal(await digestSnapshot(original), await digestSnapshot(reordered));
  assert.notEqual(
    await digestSnapshot(original),
    await digestSnapshot(
      snapshot({
        cells: [
          [{ kind: "blank" }, { kind: "formula", formula: "=A1" }],
          [{ kind: "blank" }, { kind: "number", value: 42 }],
        ],
      }),
    ),
  );
});

test("canonical snapshot JSON matches Go encoding/json HTML and separator escaping", () => {
  const value = snapshot({
    cells: [
      [
        { kind: "string", value: "<&>\u2028\u2029" },
        { kind: "formula", formula: "=A1" },
      ],
      [{ kind: "blank" }, { kind: "number", value: 42 }],
    ],
  });
  const canonical = canonicalSnapshotJSON(value);
  assert.match(canonical, /\\u003c\\u0026\\u003e\\u2028\\u2029/);
  assert.equal(canonical.includes("<&>"), false);
});

test("footprint comparison ignores number formats unless the write touched them", () => {
  const baseline = snapshot({ footprint: { contents: true, number_format: false } });
  const changedFormat = snapshot({
    footprint: { contents: true, number_format: false },
    number_formats: [
      ["@", "@"],
      ["@", "@"],
    ],
  });
  assert.equal(sameSnapshotFootprint(changedFormat, baseline), true);
  assert.equal(
    sameSnapshotFootprint(
      { ...changedFormat, footprint: { contents: true, number_format: true } },
      { ...baseline, footprint: { contents: true, number_format: true } },
    ),
    false,
  );
});

test("footprint comparison ignores contents when a format-only write did not touch them", () => {
  const baseline = snapshot({ footprint: { contents: false, number_format: true } });
  const changedContents = snapshot({
    footprint: { contents: false, number_format: true },
    cells: [
      [{ kind: "string", value: "manual edit" }, { kind: "blank" }],
      [
        { kind: "boolean", value: false },
        { kind: "number", value: 99 },
      ],
    ],
  });
  assert.equal(sameSnapshotFootprint(changedContents, baseline), true);
  assert.equal(
    sameSnapshotFootprint(
      { ...changedContents, footprint: { contents: true, number_format: true } },
      { ...baseline, footprint: { contents: true, number_format: true } },
    ),
    false,
  );
});

test("footprint comparison is canonical for equivalent formatting property order", () => {
  const leftCell = { font: { bold: true, color: "#112233" }, fill: "#ffffff" };
  const rightCell = { fill: "#ffffff", font: { color: "#112233", bold: true } };
  const footprint = {
    contents: false,
    number_format: false,
    font: ["bold", "color"],
    fill: true,
  };
  const left = snapshot({
    geometry_revision: 3,
    footprint,
    formatting: [
      [leftCell, leftCell],
      [leftCell, leftCell],
    ],
  });
  const right = snapshot({
    geometry_revision: 3,
    footprint,
    formatting: [
      [rightCell, rightCell],
      [rightCell, rightCell],
    ],
  });
  assert.equal(sameSnapshotFootprint(left, right), true);
  assert.equal(sameSnapshotFootprint({ ...left, geometry_revision: 4 }, right), false);
});

test("structural continuity advances only for geometry-changing or unknown events", async () => {
  const changed = [];
  const deleted = [];
  let registrations = 0;
  const continuity = new WorkbookStructuralContinuity(async (batch) =>
    batch({
      workbook: {
        worksheets: {
          onChanged: {
            add(handler) {
              registrations += 1;
              changed.push(handler);
            },
          },
          onDeleted: {
            add(handler) {
              registrations += 1;
              deleted.push(handler);
            },
          },
        },
      },
      async sync() {},
    }),
  );
  await continuity.ensureStarted();
  await continuity.ensureStarted();
  assert.equal(registrations, 2, "event handlers register exactly once");
  changed[0]({ worksheetId: "sheet-1", changeType: "RangeEdited" });
  assert.equal(continuity.revision("sheet-1"), 0);
  changed[0]({ worksheetId: "sheet-1", changeType: "ColumnInserted" });
  changed[0]({ worksheetId: "sheet-1", changeType: "Unknown" });
  assert.equal(continuity.revision("sheet-1"), 2);
  deleted[0]({ worksheetId: "sheet-1" });
  assert.equal(continuity.revision("sheet-1"), 3);
});

test("coordinator registers the exact round-tripped snapshot before exposing it", async () => {
  const events = [];
  const stored = snapshot();
  const digest = await digestSnapshot(stored);
  const footprintDigest = await digestFootprint(stored);
  const coordinator = new SetRangeRecoveryCoordinator({
    store: {
      async captureAndStore(snapshotId, input) {
        events.push(["store", snapshotId, input]);
        return stored;
      },
      async captureBaseline(snapshotId, original) {
        events.push(["baseline", snapshotId, original]);
        return stored;
      },
    },
    client: {
      async registerRecoverySnapshot(request) {
        events.push(["register", request]);
        return {
          version: "1.0.0",
          snapshot_id: request.snapshotId,
          snapshot_digest: digest,
          footprint_digest: footprintDigest,
          restore_token: "restore-v1.payload.signature",
        };
      },
      async registerRecoveryBaseline(request) {
        events.push(["register-baseline", request]);
        return {
          version: "1.0.0",
          snapshot_id: request.snapshotId,
          baseline_digest: digest,
          baseline_attestation: "baseline-v1.payload.signature",
          state: "ready",
        };
      },
    },
    newSnapshotId: () => "snapshot-1",
  });
  const context = {
    session: "session-a",
    tool: "set_range",
    args: {},
    requestId: "request-1",
    nonce: "nonce-1",
    deliveryId: "delivery-1",
    operationId: "op-1",
    connectionId: "addin-1",
  };
  const prepared = await coordinator.prepare(context, {
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
  });
  assert.deepEqual(
    events.map(([kind]) => kind),
    ["store", "register"],
  );
  assert.deepEqual(prepared.target, {
    sheetId: stored.sheet_id,
    address: stored.address,
  });
  assert.deepEqual(events[1][1], {
    id: "request-1",
    session: "session-a",
    nonce: "nonce-1",
    deliveryId: "delivery-1",
    operationId: "op-1",
    connectionId: "addin-1",
    operationKind: "set_range",
    snapshotId: "snapshot-1",
    snapshot: stored,
  });
  await coordinator.captureBaseline(prepared);
  assert.deepEqual(
    events.map(([kind]) => kind),
    ["store", "register", "baseline", "register-baseline"],
  );
  assert.deepEqual(events[3][1], {
    id: "request-1",
    session: "session-a",
    nonce: "nonce-1",
    deliveryId: "delivery-1",
    operationId: "op-1",
    connectionId: "addin-1",
    operationKind: "set_range",
    snapshotId: "snapshot-1",
    snapshotDigest: digest,
    footprintDigest,
    baseline: stored,
  });
});

test("coordinator rejects a host digest mismatch before mutation can begin", async () => {
  const coordinator = new SetRangeRecoveryCoordinator({
    store: {
      async captureAndStore() {
        return snapshot();
      },
    },
    client: {
      async registerRecoverySnapshot(request) {
        return {
          version: "1.0.0",
          snapshot_id: request.snapshotId,
          snapshot_digest: "0".repeat(64),
          footprint_digest: "0".repeat(64),
          restore_token: "restore-v1.payload.signature",
        };
      },
    },
    newSnapshotId: () => "snapshot-1",
  });
  await assert.rejects(
    () =>
      coordinator.prepare(
        {
          session: "session-a",
          tool: "set_range",
          args: {},
          requestId: "request-1",
          nonce: "nonce-1",
          deliveryId: "delivery-1",
          operationId: "op-1",
          connectionId: "addin-1",
        },
        { sheet: "Data", range: "A1", values: [[1]] },
      ),
    /different snapshot digest/,
  );
});

function fakeRecoveryExcel({ requireGeometrySync = false } = {}) {
  const pendingGeometryLoads = [];
  const border = (style, color, weight) => ({ style, color, weight, load() {} });
  const cellFormat = (overrides = {}) => {
    const borderItems = {
      EdgeTop: border("Continuous", "#445566", "Thin"),
      EdgeLeft: border("Dash", "#778899", "Medium"),
    };
    return {
      font: {
        name: "Aptos",
        size: 11,
        bold: false,
        italic: true,
        underline: "None",
        color: "#112233",
        load() {},
      },
      fill: { color: "#F0F0F0", load() {} },
      horizontalAlignment: "Left",
      verticalAlignment: "Bottom",
      wrapText: false,
      borders: {
        getItem(edge) {
          return borderItems[edge];
        },
      },
      load() {},
      ...overrides,
    };
  };
  const state = {
    recoveryExists: false,
    recoveryVisibility: "Visible",
    recoveryRows: [],
    changedHandlers: [],
    deletedHandlers: [],
    loadedProperties: [],
    target: {
      address: "Data!A1:B2",
      rowIndex: 0,
      columnIndex: 0,
      values: [
        ["=literal", 2],
        ["", true],
      ],
      formulas: [
        ["=literal", "=A1+1"],
        ["", true],
      ],
      valueTypes: [
        ["String", "Double"],
        ["Empty", "Boolean"],
      ],
      numberFormat: [
        ["General", "0.00"],
        ["General", "General"],
      ],
      cellFormats: [
        [cellFormat(), cellFormat()],
        [cellFormat(), cellFormat()],
      ],
      rowHeights: [17, 23],
      columnWidths: [64, 91],
      formulaCells: [[0, 1]],
      hasSpill: false,
      savedAsArray: false,
      merged: false,
    },
  };

  const loadable = (value) => ({ ...value, load() {} });
  function recoverySheet() {
    const sheet = {
      isNullObject: !state.recoveryExists,
      load() {},
      get visibility() {
        return state.recoveryVisibility;
      },
      set visibility(value) {
        state.recoveryVisibility = value;
      },
      delete() {
        // Excel refuses to delete a very hidden worksheet.
        if (state.recoveryVisibility === "VeryHidden" || state.protected)
          throw new Error("InvalidOperation");
        state.recoveryExists = false;
        state.recoveryRows = [];
      },
      getRange(address) {
        assert.equal(address, "A1");
        return {
          load() {},
          get values() {
            return [[state.recoveryRows[0]?.[0]]];
          },
          set values(value) {
            state.recoveryRows[0] = [value[0][0], "", "", "", "", ""];
          },
        };
      },
      getUsedRangeOrNullObject() {
        const present = state.recoveryRows.some((row) => row?.some((value) => value !== ""));
        return loadable({
          isNullObject: !present,
          rowCount: state.recoveryRows.length,
          values: structuredClone(state.recoveryRows),
        });
      },
      getRangeByIndexes(startRow, startColumn, rowCount, columnCount) {
        assert.equal(startColumn, 0);
        assert.equal(columnCount, 6);
        return {
          set values(rows) {
            for (let offset = 0; offset < rowCount; offset += 1) {
              state.recoveryRows[startRow + offset] = structuredClone(rows[offset]);
            }
          },
          clear() {
            for (let offset = 0; offset < rowCount; offset += 1) {
              state.recoveryRows[startRow + offset] = ["", "", "", "", "", ""];
            }
          },
        };
      },
    };
    return sheet;
  }

  function targetRange() {
    const target = state.target;
    let geometryReady = !requireGeometrySync;
    const range = {
      address: target.address,
      rowIndex: target.rowIndex,
      columnIndex: target.columnIndex,
      get rowCount() {
        if (!geometryReady) throw new Error("rowCount read before load/context.sync");
        return target.values.length;
      },
      get columnCount() {
        if (!geometryReady) throw new Error("columnCount read before load/context.sync");
        return target.values[0].length;
      },
      values: structuredClone(target.values),
      formulas: structuredClone(target.formulas),
      valueTypes: structuredClone(target.valueTypes),
      hasSpill: target.hasSpill,
      savedAsArray: target.savedAsArray,
      load(properties) {
        state.loadedProperties.push(properties);
        if (properties.includes("rowCount") && properties.includes("columnCount")) {
          pendingGeometryLoads.push(() => {
            geometryReady = true;
          });
        }
      },
      getSpecialCellsOrNullObject() {
        return loadable({
          isNullObject: target.formulaCells.length === 0,
          areas: {
            items: target.formulaCells.map(([row, column]) =>
              loadable({
                rowIndex: row,
                columnIndex: column,
                rowCount: 1,
                columnCount: 1,
              }),
            ),
            load() {},
          },
        });
      },
      getMergedAreasOrNullObject() {
        return loadable({ isNullObject: !target.merged });
      },
      clear() {
        target.values = target.values.map((row) => row.map(() => ""));
        target.formulas = target.formulas.map((row) => row.map(() => ""));
        target.valueTypes = target.valueTypes.map((row) => row.map(() => "Empty"));
        target.formulaCells = [];
      },
      getCell(row, column) {
        return {
          format: target.cellFormats[row][column],
          set formulas(value) {
            target.formulas[row][column] = value[0][0];
            target.values[row][column] = 999;
            target.valueTypes[row][column] = "Double";
            if (!target.formulaCells.some(([r, c]) => r === row && c === column)) {
              target.formulaCells.push([row, column]);
            }
          },
          set values(value) {
            const raw = value[0][0];
            const actual = typeof raw === "string" && raw.startsWith("'") ? raw.slice(1) : raw;
            target.values[row][column] = actual;
            target.formulas[row][column] = actual;
            target.valueTypes[row][column] =
              actual === null || actual === ""
                ? "Empty"
                : typeof actual === "string"
                  ? "String"
                  : typeof actual === "boolean"
                    ? "Boolean"
                    : Number.isInteger(actual)
                      ? "Integer"
                      : "Double";
          },
        };
      },
      getRow(row) {
        return {
          getEntireRow() {
            return {
              format: {
                get rowHeight() {
                  return target.rowHeights[row];
                },
                set rowHeight(value) {
                  target.rowHeights[row] = value;
                },
                load() {},
              },
            };
          },
        };
      },
      getColumn(column) {
        return {
          getEntireColumn() {
            return {
              format: {
                get columnWidth() {
                  return target.columnWidths[column];
                },
                set columnWidth(value) {
                  target.columnWidths[column] = value;
                },
                load() {},
              },
            };
          },
        };
      },
      get numberFormat() {
        return structuredClone(target.numberFormat);
      },
      set numberFormat(value) {
        target.numberFormat = structuredClone(value);
      },
    };
    return range;
  }

  const run = async (batch) =>
    batch({
      workbook: {
        worksheets: {
          onChanged: {
            add(handler) {
              state.changedHandlers.push(handler);
            },
          },
          onDeleted: {
            add(handler) {
              state.deletedHandlers.push(handler);
            },
          },
          getItem(nameOrId) {
            if (nameOrId === "Data" || nameOrId === "sheet-1") {
              return { id: "sheet-1", load() {}, getRange: () => targetRange() };
            }
            if (nameOrId === "_xlmcp_recovery_v1" && state.recoveryExists) {
              return recoverySheet();
            }
            throw new Error(`missing worksheet ${nameOrId}`);
          },
          getItemOrNullObject(name) {
            assert.equal(name, "_xlmcp_recovery_v1");
            return recoverySheet();
          },
          add(name) {
            assert.equal(name, "_xlmcp_recovery_v1");
            state.recoveryExists = true;
            return recoverySheet();
          },
        },
      },
      async sync() {
        for (const completeLoad of pendingGeometryLoads.splice(0)) completeLoad();
      },
    });
  return {
    state,
    run,
    emitChanged(changeType, worksheetId = "sheet-1") {
      for (const handler of state.changedHandlers) handler({ changeType, worksheetId });
    },
    emitDeleted(worksheetId = "sheet-1") {
      for (const handler of state.deletedHandlers) handler({ worksheetId });
    },
  };
}

test("Office recovery store loads range geometry before preparing formatting snapshot", async () => {
  const excel = fakeRecoveryExcel({ requireGeometrySync: true });
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const captured = await store.captureAndStore("geometry-load-1", {
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
    format: { fill: "#010203", row_height: 21, column_width: 50 },
  });
  assert.equal(captured.row_count, 2);
  assert.equal(captured.column_count, 2);
  assert.equal(captured.formatting?.length, 2);
  assert.deepEqual(captured.row_heights, [17, 23]);
  assert.deepEqual(captured.column_widths, [64, 91]);
});

test("recovery marker collision rejects snapshot before changing the target", async () => {
  const excel = fakeRecoveryExcel();
  excel.state.recoveryExists = true;
  excel.state.recoveryRows = [["e2e-collision", "", "", "", "", ""]];
  const originalValues = structuredClone(excel.state.target.values);
  const originalFormulas = structuredClone(excel.state.target.formulas);
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  await assert.rejects(
    () =>
      store.captureAndStore("collision-1", {
        sheet: "Data",
        range: "A1:B2",
        values: [
          [1, 2],
          [3, 4],
        ],
      }),
    RestoreConflictError,
  );
  assert.deepEqual(excel.state.target.values, originalValues);
  assert.deepEqual(excel.state.target.formulas, originalFormulas);
});

test("Office recovery store round-trips inert snapshot, baseline and exact restore", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-1", {
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
    numberFormats: [
      ["0", "0"],
      ["0", "0"],
    ],
  });
  assert.equal(excel.state.recoveryVisibility, "VeryHidden");
  assert.ok(
    excel.state.recoveryRows.slice(1).every((row) => /^[A-Za-z0-9_-]*$/.test(row[4])),
    "stored payload cells contain inert base64url only",
  );

  excel.state.target.values = [
    [10, 20],
    [30, 40],
  ];
  excel.state.target.formulas = structuredClone(excel.state.target.values);
  excel.state.target.valueTypes = [
    ["Integer", "Integer"],
    ["Integer", "Integer"],
  ];
  excel.state.target.formulaCells = [];
  excel.state.target.numberFormat = [
    ["0", "0"],
    ["0", "0"],
  ];
  await store.captureBaseline("snapshot-1", original);
  const result = await store.restore("snapshot-1", await digestSnapshot(original));
  assert.deepEqual(result, {
    snapshotId: "snapshot-1",
    sheetId: "sheet-1",
    address: "A1:B2",
    restored: true,
  });
  assert.deepEqual(excel.state.target.values, [
    ["=literal", 999],
    ["", true],
  ]);
  assert.deepEqual(excel.state.target.formulas[0][1], "=A1+1");
  assert.deepEqual(excel.state.target.numberFormat, [
    ["General", "0.00"],
    ["General", "General"],
  ]);
  assert.equal(
    excel.state.recoveryRows.slice(1).some((row) => row[0] === "snapshot-1"),
    true,
  );
  await store.deleteSnapshot("snapshot-1");
  assert.equal(
    excel.state.recoveryRows.slice(1).some((row) => row[0] === "snapshot-1"),
    false,
  );
});

test("stored copies can be found and removed, but never a foreign or protected sheet", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  assert.equal(await store.hasCopies(), false);
  await store.purge(); // Nothing to remove is not an error.
  const input = {
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
  };
  const original = await store.captureAndStore("snapshot-1", input);
  await store.captureBaseline("snapshot-1", original);
  assert.equal(await store.hasCopies(), true);
  excel.state.protected = true;
  await assert.rejects(store.purge());
  assert.equal(excel.state.recoveryVisibility, "VeryHidden");
  assert.equal(await store.hasCopies(), true);
  excel.state.protected = false;
  const rows = excel.state.recoveryRows;
  excel.state.recoveryRows = [["someone else's sheet"], ["data"]];
  assert.equal(await store.hasCopies(), false);
  await assert.rejects(store.purge());
  assert.equal(excel.state.recoveryExists, true);
  excel.state.recoveryRows = rows;
  await store.purge();
  assert.equal(excel.state.recoveryExists, false);
  assert.equal(await store.hasCopies(), false);
  await assert.rejects(store.restore("snapshot-1", await digestSnapshot(original)));
  await store.captureAndStore("snapshot-2", input); // The next change is undoable again.
  assert.equal(await store.hasCopies(), true);
});

test("recovery inventory timestamps snapshots and retains orphaned, legacy, and corrupt rows", async () => {
  const excel = fakeRecoveryExcel();
  let now = new Date("2026-09-17T10:00:00.000Z");
  const store = new OfficeRecoveryStore({
    run: excel.run,
    supportsApi: () => true,
    now: () => now,
  });
  const original = await store.captureAndStore("snapshot-inventory", {
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
  });
  assert.deepEqual(await store.inspectSnapshots(), {
    snapshots: [
      {
        snapshotId: "snapshot-inventory",
        snapshot: "complete",
        baseline: "missing",
        snapshotCreatedAt: "2026-09-17T10:00:00.000Z",
        baselineCreatedAt: null,
      },
    ],
    corruptRows: 0,
  });

  now = new Date("2036-09-17T10:00:00.000Z");
  assert.equal(
    excel.state.recoveryRows.slice(1).some((row) => row[0] === "snapshot-inventory"),
    true,
    "age alone never deletes a workbook snapshot",
  );
  await store.captureBaseline("snapshot-inventory", original);
  const legacyRow = excel.state.recoveryRows.find(
    (row) => row[0] === "snapshot-inventory" && row[1] === "snapshot",
  );
  legacyRow[5] = "";
  excel.state.recoveryRows.push([
    "snapshot-incomplete",
    "snapshot",
    1,
    2,
    "abc",
    "2036-09-17T10:00:00.000Z",
  ]);
  excel.state.recoveryRows.push(["bad id!", "snapshot", 0, 1, "abc", ""]);

  assert.deepEqual(await store.inspectSnapshots(), {
    snapshots: [
      {
        snapshotId: "snapshot-incomplete",
        snapshot: "incomplete",
        baseline: "missing",
        snapshotCreatedAt: "2036-09-17T10:00:00.000Z",
        baselineCreatedAt: null,
      },
      {
        snapshotId: "snapshot-inventory",
        snapshot: "complete",
        baseline: "complete",
        snapshotCreatedAt: null,
        baselineCreatedAt: "2036-09-17T10:00:00.000Z",
      },
    ],
    corruptRows: 1,
  });
});

test("format-only recovery restores number formats without overwriting later contents", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-format", {
    sheet: "Data",
    range: "A1:B2",
    numberFormats: [
      ["0", "0"],
      ["0", "0"],
    ],
  });
  assert.deepEqual(original.footprint, { contents: false, number_format: true });

  excel.state.target.numberFormat = [
    ["0", "0"],
    ["0", "0"],
  ];
  await store.captureBaseline("snapshot-format", original);
  excel.state.target.values[0][0] = "manual edit";
  excel.state.target.formulas[0][0] = "manual edit";
  excel.state.target.valueTypes[0][0] = "String";

  await store.restore("snapshot-format", await digestSnapshot(original));
  assert.equal(excel.state.target.values[0][0], "manual edit");
  assert.equal(excel.state.target.formulas[0][0], "manual edit");
  assert.deepEqual(excel.state.target.numberFormat, [
    ["General", "0.00"],
    ["General", "General"],
  ]);
});

test("rich formatting snapshot stores the complete requested footprint without copy-all formulas", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-rich-format", {
    sheet: "Data",
    range: "A1:B2",
    format: {
      font: {
        name: "Courier New",
        size: 14,
        bold: true,
        italic: false,
        underline: "single",
        color: "#ABCDEF",
      },
      fill: "#010203",
      number_format: "0.000",
      horizontal_alignment: "center",
      vertical_alignment: "top",
      wrap_text: true,
      borders: [
        { edge: "top", style: "continuous" },
        { edge: "inside_vertical", color: "#FFFFFF" },
      ],
      autofit_rows: true,
      autofit_columns: true,
    },
  });

  assert.deepEqual(original.footprint, {
    contents: false,
    number_format: true,
    font: ["name", "size", "bold", "italic", "underline", "color"],
    fill: true,
    horizontal_alignment: true,
    vertical_alignment: true,
    wrap_text: true,
    borders: ["top", "inside_vertical"],
    row_height: true,
    column_width: true,
  });
  assert.deepEqual(original.row_heights, [17, 23]);
  assert.deepEqual(original.column_widths, [64, 91]);
  assert.deepEqual(original.formatting[0][0], {
    font: {
      name: "Aptos",
      size: 11,
      bold: false,
      italic: true,
      underline: "None",
      color: "#112233",
    },
    fill: "#F0F0F0",
    horizontal_alignment: "Left",
    vertical_alignment: "Bottom",
    wrap_text: false,
    borders: [{ edge: "top", style: "Continuous", color: "#445566", weight: "Thin" }],
  });
  assert.deepEqual(original.formatting[0][1].borders, [
    { edge: "top", style: "Continuous", color: "#445566", weight: "Thin" },
    { edge: "left", style: "Dash", color: "#778899", weight: "Medium" },
  ]);
  assert.deepEqual(original.cells[0], [{ kind: "blank" }, { kind: "blank" }]);
  assert.equal("values" in original, false);
  assert.equal("formulas" in original, false);
});

test("border-only snapshots keep untouched cells empty and map inside edges to physical cells", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-borders", {
    sheet: "Data",
    range: "A1:B2",
    format: {
      borders: [
        { edge: "top", style: "continuous" },
        { edge: "inside_vertical", style: "dash" },
      ],
    },
  });
  assert.deepEqual(original.formatting, [
    [
      { borders: [{ edge: "top", style: "Continuous", color: "#445566", weight: "Thin" }] },
      {
        borders: [
          { edge: "top", style: "Continuous", color: "#445566", weight: "Thin" },
          { edge: "left", style: "Dash", color: "#778899", weight: "Medium" },
        ],
      },
    ],
    [{}, { borders: [{ edge: "left", style: "Dash", color: "#778899", weight: "Medium" }] }],
  ]);
  assert.deepEqual(decodeSnapshotChunks(encodeSnapshotChunks(original)), original);
});

test("rich formatting restore reapplies every saved property and whole-axis size", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-rich-restore", {
    sheet: "Data",
    range: "A1:B2",
    format: {
      font: {
        name: "Courier New",
        size: 14,
        bold: true,
        italic: false,
        underline: "single",
        color: "#ABCDEF",
      },
      fill: "#010203",
      number_format: "0.000",
      horizontal_alignment: "center",
      vertical_alignment: "top",
      wrap_text: true,
      borders: [
        { edge: "top", style: "continuous" },
        { edge: "inside_vertical", color: "#FFFFFF" },
      ],
      autofit_rows: true,
      autofit_columns: true,
    },
  });

  excel.state.target.numberFormat = [
    ["0.000", "0.000"],
    ["0.000", "0.000"],
  ];
  for (let row = 0; row < excel.state.target.cellFormats.length; row += 1) {
    for (let column = 0; column < excel.state.target.cellFormats[row].length; column += 1) {
      const format = excel.state.target.cellFormats[row][column];
      Object.assign(format.font, {
        name: "Courier New",
        size: 14,
        bold: true,
        italic: false,
        underline: "Single",
        color: "#ABCDEF",
      });
      format.fill.color = "#010203";
      format.horizontalAlignment = "Center";
      format.verticalAlignment = "Top";
      format.wrapText = true;
      if (row === 0) {
        Object.assign(format.borders.getItem("EdgeTop"), {
          style: "Double",
          color: "#010101",
          weight: "Thick",
        });
      }
      if (column > 0) {
        Object.assign(format.borders.getItem("EdgeLeft"), {
          style: "Dot",
          color: "#020202",
          weight: "Hairline",
        });
      }
    }
  }
  excel.state.target.rowHeights = [31, 32];
  excel.state.target.columnWidths = [101, 102];
  await store.captureBaseline("snapshot-rich-restore", original);

  await store.restore("snapshot-rich-restore", await digestSnapshot(original));
  assert.deepEqual(excel.state.target.numberFormat, [
    ["General", "0.00"],
    ["General", "General"],
  ]);
  assert.deepEqual(excel.state.target.rowHeights, [17, 23]);
  assert.deepEqual(excel.state.target.columnWidths, [64, 91]);
  for (let row = 0; row < excel.state.target.cellFormats.length; row += 1) {
    for (let column = 0; column < excel.state.target.cellFormats[row].length; column += 1) {
      const format = excel.state.target.cellFormats[row][column];
      assert.deepEqual(
        {
          name: format.font.name,
          size: format.font.size,
          bold: format.font.bold,
          italic: format.font.italic,
          underline: format.font.underline,
          color: format.font.color,
          fill: format.fill.color,
          horizontalAlignment: format.horizontalAlignment,
          verticalAlignment: format.verticalAlignment,
          wrapText: format.wrapText,
        },
        {
          name: "Aptos",
          size: 11,
          bold: false,
          italic: true,
          underline: "None",
          color: "#112233",
          fill: "#F0F0F0",
          horizontalAlignment: "Left",
          verticalAlignment: "Bottom",
          wrapText: false,
        },
      );
      if (row === 0) {
        assert.deepEqual(
          { ...format.borders.getItem("EdgeTop"), load: undefined },
          { style: "Continuous", color: "#445566", weight: "Thin", load: undefined },
        );
      }
      if (column > 0) {
        assert.deepEqual(
          { ...format.borders.getItem("EdgeLeft"), load: undefined },
          { style: "Dash", color: "#778899", weight: "Medium", load: undefined },
        );
      }
    }
  }
});

test("restore leaves formatting outside the write footprint untouched", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-bold-only", {
    sheet: "Data",
    range: "A1:B2",
    format: { font: { bold: true } },
  });
  for (const row of excel.state.target.cellFormats) {
    for (const format of row) format.font.bold = true;
  }
  await store.captureBaseline("snapshot-bold-only", original);

  excel.state.target.cellFormats[0][0].fill.color = "#DEADBE";
  excel.state.target.cellFormats[0][0].font.color = "#C0FFEE";
  excel.state.target.cellFormats[0][0].font.italic = false;
  await store.restore("snapshot-bold-only", await digestSnapshot(original));

  assert.equal(excel.state.target.cellFormats[0][0].font.bold, false);
  assert.equal(excel.state.target.cellFormats[0][0].fill.color, "#DEADBE");
  assert.equal(excel.state.target.cellFormats[0][0].font.color, "#C0FFEE");
  assert.equal(excel.state.target.cellFormats[0][0].font.italic, false);
});

test("restore rejects a later change inside the formatting footprint and retains the snapshot", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-fill-conflict", {
    sheet: "Data",
    range: "A1:B2",
    format: { fill: "#010203" },
  });
  for (const row of excel.state.target.cellFormats) {
    for (const format of row) format.fill.color = "#010203";
  }
  await store.captureBaseline("snapshot-fill-conflict", original);
  excel.state.target.cellFormats[0][0].fill.color = "#AABBCC";

  await assert.rejects(
    () =>
      digestSnapshot(original).then((digest) => store.restore("snapshot-fill-conflict", digest)),
    RestoreConflictError,
  );
  assert.equal(excel.state.target.cellFormats[0][0].fill.color, "#AABBCC");
  assert.equal(
    excel.state.recoveryRows.slice(1).some((row) => row[0] === "snapshot-fill-conflict"),
    true,
  );
});

test("rich snapshot includes only requested properties and rejects dimension drift", () => {
  const range = {
    address: "Data!A1",
    rowIndex: 0,
    columnIndex: 0,
    rowCount: 1,
    columnCount: 1,
    values: [[1]],
    formulas: [[1]],
    valueTypes: [["Double"]],
    numberFormat: [["General"]],
  };
  const footprint = {
    contents: false,
    number_format: false,
    font: ["bold"],
    row_height: true,
  };
  const captured = snapshotFromLoadedRange("sheet-1", range, [], false, false, {
    footprint,
    loadedFormatting: {
      cells: [[{ format: { font: { bold: true } }, borders: [] }]],
      rowFormats: [{ rowHeight: 19 }],
    },
  });
  assert.deepEqual(captured.formatting, [[{ font: { bold: true } }]]);
  assert.deepEqual(captured.row_heights, [19]);
  assert.equal("column_widths" in captured, false);

  assert.throws(
    () =>
      canonicalSnapshotJSON({
        ...captured,
        formatting: [captured.formatting[0], captured.formatting[0]],
      }),
    /formatting matrix does not match/,
  );
  assert.throws(
    () => canonicalSnapshotJSON({ ...captured, row_heights: [19, 20] }),
    /row heights do not match/,
  );
});

test("host-verified restorer authorizes, restores, commits and only then cleans up", async () => {
  const events = [];
  const restorer = new HostVerifiedSetRangeRestorer({
    store: {
      async restore(snapshotId, digest) {
        events.push(["restore", snapshotId, digest]);
        return { snapshotId, sheetId: "sheet-1", address: "B10", restored: true };
      },
      async deleteSnapshot(snapshotId) {
        events.push(["delete", snapshotId]);
      },
    },
    client: {
      async authorizeRecoveryRestore(request) {
        events.push(["authorize", request]);
        return {
          version: "1.0.0",
          source_operation_id: "operation-source",
          operation_kind: "set_range",
          snapshot_id: "snapshot-1",
          snapshot_digest: "a".repeat(64),
          footprint_digest: "b".repeat(64),
          baseline_digest: "c".repeat(64),
        };
      },
      async markRecoveryRestored(request) {
        events.push(["mark", request]);
        return {
          version: "1.0.0",
          source_operation_id: request.sourceOperationId,
          snapshot_id: request.snapshotId,
          state: "restored",
        };
      },
    },
  });
  const request = {
    id: "request-restore",
    session: "session-a",
    nonce: "nonce-restore",
    deliveryId: "delivery-restore",
    operationId: "operation-restore",
    connectionId: "addin-1",
    restoreToken: "restore-v1.payload.signature",
  };
  const result = await restorer.restore(request);
  assert.deepEqual(
    events.map(([kind]) => kind),
    ["authorize", "restore", "mark", "delete"],
  );
  assert.deepEqual(events[2][1], {
    ...request,
    sourceOperationId: "operation-source",
    snapshotId: "snapshot-1",
  });
  assert.deepEqual(result, {
    snapshotId: "snapshot-1",
    sheetId: "sheet-1",
    address: "B10",
    restored: true,
  });
});

test("host-verified restorer never deletes a snapshot before the durable restored commit", async () => {
  const events = [];
  const restorer = new HostVerifiedSetRangeRestorer({
    store: {
      async restore() {
        events.push("restore");
        return { snapshotId: "snapshot-1", sheetId: "sheet-1", address: "A1", restored: true };
      },
      async deleteSnapshot() {
        events.push("delete");
      },
    },
    client: {
      async authorizeRecoveryRestore() {
        events.push("authorize");
        return {
          version: "1.0.0",
          source_operation_id: "operation-source",
          operation_kind: "set_range",
          snapshot_id: "snapshot-1",
          snapshot_digest: "a".repeat(64),
          footprint_digest: "b".repeat(64),
          baseline_digest: "c".repeat(64),
        };
      },
      async markRecoveryRestored() {
        events.push("mark");
        throw new Error("durable commit failed");
      },
    },
  });
  await assert.rejects(
    () =>
      restorer.restore({
        id: "request-restore",
        session: "session-a",
        nonce: "nonce-restore",
        deliveryId: "delivery-restore",
        operationId: "operation-restore",
        connectionId: "addin-1",
        restoreToken: "restore-v1.payload.signature",
      }),
    /durable commit failed/,
  );
  assert.deepEqual(events, ["authorize", "restore", "mark"]);
});

test("host-verified restorer preserves the snapshot when restore application fails", async () => {
  const events = [];
  const restorer = new HostVerifiedSetRangeRestorer({
    store: {
      async restore() {
        events.push("restore");
        throw new Error("restore application failed");
      },
      async deleteSnapshot() {
        events.push("delete");
      },
    },
    client: {
      async authorizeRecoveryRestore() {
        events.push("authorize");
        return {
          version: "1.0.0",
          source_operation_id: "operation-source",
          operation_kind: "set_range",
          snapshot_id: "snapshot-1",
          snapshot_digest: "a".repeat(64),
          footprint_digest: "b".repeat(64),
          baseline_digest: "c".repeat(64),
        };
      },
      async markRecoveryRestored() {
        events.push("mark");
      },
    },
  });
  await assert.rejects(
    () =>
      restorer.restore({
        id: "request-restore",
        session: "session-a",
        nonce: "nonce-restore",
        deliveryId: "delivery-restore",
        operationId: "operation-restore",
        connectionId: "addin-1",
        restoreToken: "restore-v1.payload.signature",
      }),
    /restore application failed/,
  );
  assert.deepEqual(events, ["authorize", "restore"]);
});

test("Office recovery store preserves snapshot rows when baseline conflicts", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-1", {
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
  });
  await store.captureBaseline("snapshot-1", original);
  excel.state.target.values[1][1] = false;
  await assert.rejects(
    () => digestSnapshot(original).then((digest) => store.restore("snapshot-1", digest)),
    RestoreConflictError,
  );
  assert.equal(
    excel.state.recoveryRows.slice(1).some((row) => row[0] === "snapshot-1"),
    true,
  );
});

test("restore rejects observed structural drift and retains the signed snapshot", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-geometry", {
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
  });
  assert.equal(original.geometry_revision, 0);
  await store.captureBaseline("snapshot-geometry", original);
  excel.emitChanged("RowInserted");
  await assert.rejects(
    () => digestSnapshot(original).then((digest) => store.restore("snapshot-geometry", digest)),
    (error) =>
      error instanceof RestoreConflictError &&
      /geometry is no longer continuous/.test(error.message),
  );
  assert.equal(
    excel.state.recoveryRows.slice(1).some((row) => row[0] === "snapshot-geometry"),
    true,
  );
});

test("legacy snapshots without a structural revision fail closed at baseline capture", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  await assert.rejects(
    () => store.captureBaseline("legacy-snapshot", snapshot()),
    (error) =>
      error instanceof RestoreConflictError &&
      /does not prove structural observation/.test(error.message),
  );
});

test("range edits outside the footprint do not create a structural conflict", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-range-edit", {
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
  });
  excel.state.target.values = [
    [10, 20],
    [30, 40],
  ];
  excel.state.target.formulas = structuredClone(excel.state.target.values);
  excel.state.target.valueTypes = [
    ["Integer", "Integer"],
    ["Integer", "Integer"],
  ];
  excel.state.target.formulaCells = [];
  await store.captureBaseline("snapshot-range-edit", original);
  excel.emitChanged("RangeEdited");
  const restored = await store.restore("snapshot-range-edit", await digestSnapshot(original));
  assert.equal(restored.restored, true);
});

test("formula recalculation and selection changes do not create a restore conflict", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-recalculation", {
    sheet: "Data",
    range: "A1:B2",
    formulas: [
      [null, "=A1*2"],
      [null, null],
    ],
  });
  excel.state.target.formulas[0][1] = "=A1*2";
  excel.state.target.values[0][1] = 4;
  await store.captureBaseline("snapshot-recalculation", original);

  excel.state.target.values[0][1] = 4000;
  excel.state.selection = "XFD1048576";
  excel.emitChanged("RangeEdited");
  const restored = await store.restore("snapshot-recalculation", await digestSnapshot(original));

  assert.equal(restored.restored, true);
  assert.equal(excel.state.target.formulas[0][1], "=A1+1");
  assert.equal(excel.state.selection, "XFD1048576");
});

test("whole-column sizing detects a later width change outside the target rows", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const original = await store.captureAndStore("snapshot-column-width", {
    sheet: "Data",
    range: "A1:B2",
    format: { autofit_columns: true },
  });
  excel.state.target.columnWidths = [70, 80];
  await store.captureBaseline("snapshot-column-width", original);
  excel.state.target.columnWidths[0] = 99;
  await assert.rejects(
    () => digestSnapshot(original).then((digest) => store.restore("snapshot-column-width", digest)),
    RestoreConflictError,
  );
  assert.equal(
    excel.state.recoveryRows.slice(1).some((row) => row[0] === "snapshot-column-width"),
    true,
  );
});

test("Office recovery store distinguishes unsupported target states from snapshot failures", async () => {
  const excel = fakeRecoveryExcel();
  const unavailable = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => false });
  await assert.rejects(
    () => unavailable.captureAndStore("snapshot-1", { sheet: "Data", range: "A1", values: [[1]] }),
    /ExcelApi 1.13/,
  );
  excel.state.target.hasSpill = true;
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  await assert.rejects(
    () =>
      store.captureAndStore("snapshot-2", {
        sheet: "Data",
        range: "A1:B2",
        values: [
          [1, 2],
          [3, 4],
        ],
      }),
    (error) =>
      error instanceof UnsupportedSnapshotStateError && error.reason === "spill_or_array_formula",
  );
  excel.state.target.hasSpill = false;
  excel.state.target.savedAsArray = true;
  await assert.rejects(
    () =>
      store.captureAndStore("snapshot-array", {
        sheet: "Data",
        range: "A1:B2",
        values: [
          [1, 2],
          [3, 4],
        ],
      }),
    (error) =>
      error instanceof UnsupportedSnapshotStateError && error.reason === "spill_or_array_formula",
  );
  excel.state.target.savedAsArray = false;
  excel.state.target.merged = true;
  await assert.rejects(
    () =>
      store.captureAndStore("snapshot-3", {
        sheet: "Data",
        range: "A1:B2",
        values: [
          [1, 2],
          [3, 4],
        ],
      }),
    (error) => error instanceof UnsupportedSnapshotStateError && error.reason === "merged_range",
  );
  excel.state.target.merged = false;
  excel.state.target.valueTypes[1][1] = "Error";
  await assert.rejects(
    () =>
      store.captureAndStore("snapshot-4", {
        sheet: "Data",
        range: "A1:B2",
        values: [
          [1, 2],
          [3, 4],
        ],
      }),
    (error) =>
      error instanceof UnsupportedSnapshotStateError && error.reason === "unsupported_value_type",
  );
  assert.equal(excel.state.recoveryExists, false);
});

test("snapshot validation is read-only and does not create the recovery worksheet", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  await store.validateSnapshot({
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
  });
  assert.equal(excel.state.recoveryExists, false);
  assert.deepEqual(excel.state.recoveryRows, []);
});

test("formula inspection distinguishes mixed ranges from unavailable metadata before storage", async () => {
  for (const [hasSpill, savedAsArray, reason] of [
    [null, false, "spill_or_array_formula"],
    [false, null, "spill_or_array_formula"],
    [undefined, false, "formula_state_unavailable"],
    [false, undefined, "formula_state_unavailable"],
    ["invalid", false, "formula_state_unavailable"],
  ]) {
    const excel = fakeRecoveryExcel();
    excel.state.target.hasSpill = hasSpill;
    excel.state.target.savedAsArray = savedAsArray;
    const values = structuredClone(excel.state.target.values);
    const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
    await assert.rejects(
      () =>
        store.captureAndStore("inspection", {
          sheet: "Data",
          range: "A1:B2",
          values: [
            [1, 2],
            [3, 4],
          ],
        }),
      (error) =>
        error.reason === reason &&
        error.details.address === "Data!A1:B2" &&
        error.details.row_count === 2 &&
        typeof error.details.has_spill === "string" &&
        typeof error.details.saved_as_array === "string",
    );
    assert.equal(excel.state.recoveryExists, false);
    assert.deepEqual(excel.state.target.values, values);
  }
});

test("scalar SUMPRODUCT at B5 is snapshotted exactly and singleton null is diagnosed", async () => {
  const excel = fakeRecoveryExcel();
  Object.assign(excel.state.target, {
    address: "Data!B5",
    rowIndex: 4,
    columnIndex: 1,
    values: [[42]],
    formulas: [['=SUMPRODUCT((ШР!$O$7:$O$218="Нет")*ШР!$I$7:$I$218*ШР!$L$7:$L$218)']],
    valueTypes: [["Double"]],
    numberFormat: [["0.00"]],
    formulaCells: [[4, 1]],
  });
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const input = {
    sheet: "Data",
    range: "B5",
    formulas: [["=SUMPRODUCT(ШР!$R$7:$R$218,ШР!$L$7:$L$218)"]],
  };
  const snapshot = await store.captureAndStore("scalar-b5", input);
  assert.deepEqual(snapshot.cells, [
    [{ kind: "formula", formula: excel.state.target.formulas[0][0] }],
  ]);
  excel.state.target.savedAsArray = null;
  await assert.rejects(
    () => store.validateSnapshot(input),
    (error) =>
      error.reason === "formula_state_unavailable" &&
      error.details.address === "Data!B5" &&
      error.details.saved_as_array === "null",
  );
});

test("format-only recovery ignores spill, array and value types without restoring contents", async () => {
  for (const [hasSpill, savedAsArray] of [
    [true, true],
    [null, null],
    [undefined, undefined],
  ]) {
    const excel = fakeRecoveryExcel();
    excel.state.target.hasSpill = hasSpill;
    excel.state.target.savedAsArray = savedAsArray;
    excel.state.target.valueTypes[1][1] = "Error";
    const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
    const snapshot = await store.captureAndStore("format-array", {
      sheet: "Data",
      range: "A1:B2",
      format: { font: { bold: true } },
    });
    for (const row of excel.state.target.cellFormats) for (const cell of row) cell.font.bold = true;
    await store.captureBaseline("format-array", snapshot);
    excel.state.target.formulas[0][1] = "=SUMPRODUCT(A1:A2,B1:B2)";
    const contents = structuredClone(excel.state.target.formulas);
    await store.restore("format-array", await digestSnapshot(snapshot));
    assert.equal(excel.state.target.cellFormats[0][0].font.bold, false);
    assert.deepEqual(excel.state.target.formulas, contents);
    assert.ok(
      excel.state.loadedProperties.every(
        (properties) =>
          !/hasSpill|savedAsArray|values|formulas|valueTypes|numberFormat/.test(properties),
      ),
    );
    assert.ok(snapshot.cells.flat().every((cell) => cell.kind === "blank"));
  }
});

test("a new mixed baseline preserves the original snapshot and reports observed formula state", async () => {
  const excel = fakeRecoveryExcel();
  const store = new OfficeRecoveryStore({ run: excel.run, supportsApi: () => true });
  const snapshot = await store.captureAndStore("baseline-mixed", {
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
  });
  const saved = structuredClone(excel.state.recoveryRows);
  excel.state.target.savedAsArray = null;
  await assert.rejects(
    () => store.captureBaseline("baseline-mixed", snapshot),
    (error) => error.reason === "spill_or_array_formula" && error.details.saved_as_array === "null",
  );
  assert.deepEqual(excel.state.recoveryRows, saved);
});
