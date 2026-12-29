import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const {
  createCopyRangeIntegrationHandler,
  createModifyObjectHandler,
  createReadHandlers,
  createRecalculateHandler,
  createRestoreOperationHandler,
  createSetRangeHandler,
} = await loadBridgeModule("src/excel/handlers.ts");
const { CursorExpiredError, CursorInvalidError } = await loadBridgeModule("src/excel/cursor.ts");
const { Dispatcher, NormalizedError } = await loadBridgeModule("src/bridge/dispatcher.ts");
const { ExcelObjectNotFoundError, ExcelSheetNotFoundError } =
  await loadBridgeModule("src/excel/errors.ts");
const { OfficeWorkbookAdapter } = await loadBridgeModule("src/excel/office-workbook-adapter.ts");
const { createUnavailableObjectAdapters } = await loadBridgeModule("src/excel/objects.ts");

function fakeAdapter() {
  const calls = [];
  return {
    calls,
    adapter: {
      kind: "office",
      label: "fake",
      async getWorkbookContext(options) {
        calls.push(["context", options]);
        return { workbook: "Book.xlsx", activeSheet: "Data", sheets: [] };
      },
      async getSelection() {
        calls.push(["selection"]);
        return { workbook: "Book.xlsx", sheet: "Data", address: "A1" };
      },
      async getRange(input) {
        calls.push(["range", input]);
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          sheetGeometry: "A1:Z100",
          address: input.range,
          rowCount: 1,
          columnCount: 1,
          include: input.include,
          values: [[input.range]],
        };
      },
      async scanFindRange(input) {
        calls.push(["find-range", input]);
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          sheetGeometry: "A1",
          address: input.range,
          rowCount: 1,
          columnCount: 1,
          values: [["needle"]],
        };
      },
      async inspectFormula(input) {
        calls.push(["inspect-formula", input]);
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          cell: input.cell,
          formula: "=A1+1",
          isFormula: true,
          value: 2,
          valueType: "Double",
          precedents: {
            status: "available",
            scope: "direct",
            ranges: ["Data!A1"],
          },
          dependents: {
            status: "unsupported",
            scope: "direct",
            limitation: {
              code: "API_NOT_SUPPORTED",
              message: "Direct dependents require ExcelApi 1.13",
              requirementSet: "ExcelApi 1.13",
            },
          },
        };
      },
      async setRange(input) {
        calls.push(["set", input]);
        const source = input.values ?? input.formulas ?? input.numberFormats ?? [[null]];
        const rowCount = source.length;
        const columnCount = source[0].length;
        const formulaCells = (input.formulas ?? [])
          .flat()
          .filter((formula) => formula !== null).length;
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          address: input.range,
          rowCount,
          columnCount,
          valueCells: input.values === undefined ? 0 : rowCount * columnCount - formulaCells,
          formulaCells,
          numberFormatCells: input.numberFormats === undefined ? 0 : rowCount * columnCount,
          after: {
            address: input.range,
            rowCount,
            columnCount,
            values:
              input.values ?? Array.from({ length: rowCount }, () => Array(columnCount).fill(42)),
          },
        };
      },
      async recalculate(input) {
        calls.push(["recalculate", input]);
        return { workbook: "Book.xlsx", mode: input.mode ?? "workbook", sheetCount: 3 };
      },
      async copyRange(input) {
        calls.push(["copy", input]);
        return {
          workbook: "Book.xlsx",
          mode: input.mode ?? "all",
          source: { sheet: input.source.sheet, sheetId: "sheet-data", address: input.source.range },
          destination: {
            sheet: input.destination.sheet,
            sheetId: "sheet-data",
            address: input.destination.range,
            rowCount: 1,
            columnCount: 3,
            values: [[22, 222, 2222]],
          },
        };
      },
    },
  };
}

function fakeRecovery() {
  const calls = [];
  const prepared = {
    snapshotId: "snapshot-1",
    snapshotDigest: "a".repeat(64),
    restoreToken: "restore-v1.payload.signature",
    snapshot: { version: 1 },
  };
  return {
    calls,
    recovery: {
      async validateSnapshot(input) {
        calls.push(["validate", input]);
      },
      async prepare(context, input) {
        calls.push(["prepare", context.operationId, context.connectionId, input]);
        return {
          ...prepared,
          target: { sheetId: "sheet-data", address: input.range },
        };
      },
      async captureBaseline(value) {
        calls.push(["baseline", value.snapshotId]);
      },
    },
  };
}

function checkpointExcel(failureAt) {
  const state = {
    values: [[0]],
    numberFormats: [["General"]],
  };
  const pending = {};
  let syncCount = 0;
  const range = {
    address: "Data!A1",
    rowCount: 1,
    columnCount: 1,
    load() {},
    get values() {
      return structuredClone(state.values);
    },
    set values(value) {
      pending.values = structuredClone(value);
    },
    get numberFormat() {
      return structuredClone(state.numberFormats);
    },
    set numberFormat(value) {
      pending.numberFormats = structuredClone(value);
    },
  };
  const worksheet = {
    id: "sheet-data",
    name: "Data",
    load() {},
    getRange(address) {
      assert.equal(address, "A1");
      return range;
    },
  };
  const workbook = {
    name: "Book.xlsx",
    load() {},
    worksheets: {
      getItem(name) {
        assert.equal(name, "Data");
        return worksheet;
      },
    },
  };
  const applyPending = () => {
    if (pending.values !== undefined) state.values = structuredClone(pending.values);
    if (pending.numberFormats !== undefined) {
      state.numberFormats = structuredClone(pending.numberFormats);
    }
  };
  return {
    state,
    get syncCount() {
      return syncCount;
    },
    async run(batch) {
      return batch({
        workbook,
        async sync() {
          syncCount += 1;
          if (syncCount === 1 && failureAt === "write-before-commit") {
            throw new Error("write sync failed before commit");
          }
          if (syncCount === 1) applyPending();
          if (syncCount === 1 && failureAt === "write-after-commit") {
            throw new Error("write sync failed after commit");
          }
          if (syncCount === 2 && failureAt === "readback") {
            throw new Error("after-read sync failed");
          }
        },
      });
    },
  };
}

test("read handler table exposes context, selection and targeted range reads", async () => {
  const fake = fakeAdapter();
  const handlers = createReadHandlers(fake.adapter);
  assert.deepEqual(Object.keys(handlers).sort(), [
    "find",
    "get_range",
    "get_selection",
    "get_workbook_context",
    "inspect_formula",
  ]);

  await handlers.get_workbook_context({
    args: {},
    session: "session-a",
    tool: "get_workbook_context",
  });
  await handlers.get_workbook_context({
    args: { include_selection: false },
    session: "session-a",
    tool: "get_workbook_context",
  });
  await handlers.get_workbook_context({
    args: { include_objects: true },
    session: "session-a",
    tool: "get_workbook_context",
  });
  await handlers.get_selection({ args: {}, session: "session-a", tool: "get_selection" });
  await handlers.get_range({
    args: { sheet: "Data", range: "A1:B2" },
    session: "session-a",
    tool: "get_range",
  });
  assert.deepEqual(fake.calls, [
    ["context", { includeSelection: true, includeObjects: false }],
    ["context", { includeSelection: false, includeObjects: false }],
    ["context", { includeSelection: true, includeObjects: true }],
    ["selection"],
    ["range", { sheet: "Data", range: "A1:B2", include: ["values", "formulas"] }],
  ]);
});

test("get_range normalizes a missing worksheet after Office.js sync", async () => {
  const fake = fakeAdapter();
  fake.adapter.getRange = async () => {
    throw new ExcelSheetNotFoundError("Deleted");
  };
  const handler = createReadHandlers(fake.adapter).get_range;
  await assert.rejects(
    () =>
      handler({ args: { sheet: "Deleted", range: "A1" }, session: "session-a", tool: "get_range" }),
    (error) => error?.code === "SHEET_NOT_FOUND" && /Deleted/.test(error.message),
  );
});

test("inspect_formula handler delegates a cell and serializes capability metadata", async () => {
  const fake = fakeAdapter();
  const handler = createReadHandlers(fake.adapter).inspect_formula;
  const outcome = await handler({
    args: { sheet: "Data", cell: "B2" },
    session: "session-a",
    tool: "inspect_formula",
  });

  assert.deepEqual(fake.calls, [["inspect-formula", { sheet: "Data", cell: "B2" }]]);
  assert.deepEqual(outcome.result, {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheet_id: "sheet-data",
    cell: "B2",
    formula: "=A1+1",
    is_formula: true,
    value: 2,
    value_type: "Double",
    precedents: {
      status: "available",
      scope: "direct",
      ranges: ["Data!A1"],
    },
    dependents: {
      status: "unsupported",
      scope: "direct",
      limitation: {
        code: "API_NOT_SUPPORTED",
        message: "Direct dependents require ExcelApi 1.13",
        requirement_set: "ExcelApi 1.13",
      },
    },
  });
});

test("context forwards an explicit object-listing request to the adapter", async () => {
  const fake = fakeAdapter();
  const handler = createReadHandlers(fake.adapter).get_workbook_context;
  await handler({
    args: { include_objects: true },
    session: "session-a",
    tool: "get_workbook_context",
  });
  assert.deepEqual(fake.calls, [["context", { includeSelection: true, includeObjects: true }]]);
});

test("range handler preserves selective include order and rejects deferred modes", async () => {
  const fake = fakeAdapter();
  const handler = createReadHandlers(fake.adapter).get_range;
  await handler({
    args: {
      sheet: "Data",
      range: "B2:C4",
      include: ["number_formats", "values", "formatting"],
      representation: "json",
    },
    session: "session-a",
    tool: "get_range",
  });
  assert.deepEqual(fake.calls, [
    [
      "range",
      {
        sheet: "Data",
        range: "B2:C4",
        include: ["number_formats", "values", "formatting"],
      },
    ],
  ]);

  await assert.rejects(
    () =>
      handler({
        args: { sheet: "Data", range: "A1", cursor: "cursor-v1.value" },
        session: "session-a",
        tool: "get_range",
      }),
    (error) => error.code === "API_NOT_SUPPORTED",
  );
  await assert.rejects(
    () =>
      handler({
        args: { sheet: "Data", range: "A1", include: ["values"], representation: "csv" },
        session: "session-a",
        tool: "get_range",
      }),
    (error) => error.code === "API_NOT_SUPPORTED",
  );
  assert.equal(fake.calls.length, 1, "deferred modes must not reach Office.js");
});

test("range handler emits a bound page and opaque continuation through the relay backend", async () => {
  const fake = fakeAdapter();
  const states = new Map();
  const pagination = {
    async limits() {
      return { maxCells: 1, maxBytes: 10_000 };
    },
    async consume(cursor) {
      const state = states.get(cursor);
      states.delete(cursor);
      return state;
    },
    async save(state) {
      states.set("cursor-next", structuredClone(state));
      return "cursor-next";
    },
    async remove(cursor) {
      states.delete(cursor);
    },
  };
  const handler = createReadHandlers(fake.adapter, pagination).get_range;
  const outcome = await handler({
    args: { sheet: "Data", range: "A1:B1", include: ["values"] },
    session: "session-a",
    tool: "get_range",
    requestId: "request-a",
    nonce: "nonce-a",
    deliveryId: "delivery-a",
  });

  assert.deepEqual(outcome.result, {
    session: "session-a",
    sheet: "Data",
    sheet_id: "sheet-data",
    address: "A1",
    original_range: "A1:B1",
    include: ["values"],
    representation: "json",
    values: [["A1"]],
    truncated: true,
    next_cursor: "cursor-next",
  });
  assert.deepEqual(states.get("cursor-next").remaining, ["B1"]);
});

test("range handler preserves expired and invalid cursor error codes", async () => {
  for (const [error, code] of [
    [new CursorExpiredError(), "CURSOR_EXPIRED"],
    [new CursorInvalidError(), "CURSOR_INVALID"],
  ]) {
    const fake = fakeAdapter();
    const pagination = {
      async limits() {
        return { maxCells: 1, maxBytes: 10_000 };
      },
      async consume() {
        throw error;
      },
      async save() {
        throw new Error("must not save");
      },
      async remove() {},
    };
    const handler = createReadHandlers(fake.adapter, pagination).get_range;
    await assert.rejects(
      () =>
        handler({
          args: { sheet: "Data", range: "A1:B1", include: ["values"], cursor: "cursor" },
          session: "session-a",
          tool: "get_range",
          requestId: "request-a",
          nonce: "nonce-a",
          deliveryId: "delivery-a",
        }),
      (caught) => caught?.code === code,
    );
    assert.equal(fake.calls.length, 0, `${code} must fail before Office.js`);
  }
});

test("find handler publishes a bounded cell result through find cursor transport", async () => {
  const fake = fakeAdapter();
  fake.adapter.getWorkbookContext = async (options) => {
    fake.calls.push(["context", options]);
    return {
      workbook: "Book.xlsx",
      activeSheet: "Data",
      sheets: [
        {
          id: "sheet-data",
          name: "Data",
          position: 0,
          visibility: "Hidden",
          usedRange: { address: "A1", rowCount: 1, columnCount: 1 },
        },
      ],
    };
  };
  const pagination = {
    async limits() {
      return { maxCells: 100, maxBytes: 10_000 };
    },
    async consume() {
      throw new Error("must not consume a range cursor");
    },
    async save() {
      throw new Error("must not save a range cursor");
    },
    async consumeCursor() {
      throw new Error("must not consume a find cursor");
    },
    async saveCursor() {
      throw new Error("must not save a completed find page");
    },
    async remove() {},
  };
  const outcome = await createReadHandlers(fake.adapter, pagination).find({
    args: { type: "value", query: "need" },
    session: "session-a",
    tool: "find",
    requestId: "request-a",
    nonce: "nonce-a",
    deliveryId: "delivery-a",
  });

  assert.deepEqual(outcome.result, {
    session: "session-a",
    type: "value",
    query: "need",
    scope: "workbook",
    matches: [
      {
        kind: "cell",
        sheet: "Data",
        sheet_id: "sheet-data",
        address: "A1",
        value: "needle",
      },
    ],
    truncated: false,
  });
  assert.deepEqual(fake.calls, [
    ["context", { includeSelection: false, includeObjects: false }],
    ["find-range", { sheet: "Data", range: "A1", type: "value" }],
  ]);
});

test("CELL_TOO_LARGE fits the host minimum envelope without truncating the cell", async () => {
  const fake = fakeAdapter();
  fake.adapter.getRange = async (input) => ({
    workbook: "Book.xlsx",
    sheet: input.sheet,
    sheetId: "sheet-data",
    sheetGeometry: "A1",
    address: input.range,
    rowCount: 1,
    columnCount: 1,
    include: input.include,
    values: [["x".repeat(5_000)]],
  });
  const pagination = {
    async limits() {
      return { maxCells: 1, maxBytes: 2_048 };
    },
    async consume() {
      throw new Error("must not consume");
    },
    async save() {
      throw new Error("must not save");
    },
    async remove() {},
  };
  const handler = createReadHandlers(fake.adapter, pagination).get_range;
  let cellError;
  await assert.rejects(
    () =>
      handler({
        args: { sheet: "Data", range: "A1", include: ["values"] },
        session: "session-a",
        tool: "get_range",
        requestId: "request-a",
        nonce: "nonce-a",
        deliveryId: "delivery-a",
      }),
    (error) => {
      cellError = error;
      return error?.code === "CELL_TOO_LARGE";
    },
  );
  const dispatcher = new Dispatcher({
    get_range: async () => {
      throw new NormalizedError("CELL_TOO_LARGE", cellError.message, {
        details: cellError.details,
      });
    },
  });
  const identifier = "i".repeat(256);
  const result = await dispatcher.dispatch({
    version: "1.0.0",
    id: identifier,
    session: identifier,
    tool: "get_range",
    arguments: { sheet: "Data", range: "A1", include: ["values"] },
    nonce: identifier,
    delivery_id: identifier,
  });
  assert.equal(result.ok, false);
  assert.equal(result.error.code, "CELL_TOO_LARGE");
  assert.ok(result.error.details.required_bytes > 2_048);
  assert.equal(new TextEncoder().encode(JSON.stringify(result)).byteLength <= 2_048, true);
});

test("formula-safe set handler exists for tests but is absent from the read table", async () => {
  const fake = fakeAdapter();
  const snapshots = fakeRecovery();
  assert.equal("set_range" in createReadHandlers(fake.adapter), false);
  const handler = createSetRangeHandler(fake.adapter, snapshots.recovery);
  const outcome = await handler({
    args: { sheet: "Data", range: "B10", formulas: [["=A1"]] },
    operationId: "op-1",
    session: "session-a",
    tool: "set_range",
    requestId: "request-1",
    nonce: "nonce-1",
    deliveryId: "delivery-1",
    connectionId: "addin-1",
  });
  assert.deepEqual(fake.calls, [["set", { sheet: "Data", range: "B10", formulas: [["=A1"]] }]]);
  assert.deepEqual(snapshots.calls, [
    ["prepare", "op-1", "addin-1", { sheet: "Data", range: "B10", formulas: [["=A1"]] }],
    ["baseline", "snapshot-1"],
  ]);
  assert.deepEqual(outcome.result, {
    success: true,
    workbook: "Book.xlsx",
    sheet: "Data",
    sheet_id: "sheet-data",
    scope: "range",
    affected_range: "B10",
    summary: "Updated B10: 1 formula cells",
    restore_supported: true,
    restore_token: "restore-v1.payload.signature",
    undo_tool: "restore_operation",
    after: {
      address: "B10",
      row_count: 1,
      column_count: 1,
      values: [[42]],
    },
  });
  assert.equal(outcome.mutation.outcome, "applied");
  assert.deepEqual(outcome.mutation.recovery, {
    state: "ready",
    snapshot_id: "snapshot-1",
    restore_token: "restore-v1.payload.signature",
  });
});

test("large set_range validates snapshot support before a non-mutating preview", async () => {
  const fake = fakeAdapter();
  const snapshots = fakeRecovery();
  const handler = createSetRangeHandler(fake.adapter, snapshots.recovery);
  const values = Array.from({ length: 10_001 }, (_, row) => [row]);
  const outcome = await handler({
    args: { sheet: "Data", range: "$A$10001:$A$1", values, force: false },
    operationId: "op-large-preview",
    session: "session-a",
    tool: "set_range",
    requestId: "request-large-preview",
    nonce: "nonce-large-preview",
    deliveryId: "delivery-large-preview",
    connectionId: "addin-1",
  });
  assert.deepEqual(outcome, {
    result: {
      requires_confirmation: true,
      session: "session-a",
      scope: "range",
      sheet: "Data",
      affected_range: "A1:A10001",
      summary: "Overwrite 10001 cells in Data!A1:A10001",
      restore_supported: true,
    },
  });
  assert.deepEqual(fake.calls, []);
  assert.deepEqual(snapshots.calls, [
    ["validate", { sheet: "Data", range: "$A$10001:$A$1", values }],
  ]);
});

test("unsupported snapshot state previews first and force confirms a write without rollback", async () => {
  const fake = fakeAdapter();
  const calls = [];
  const unsupported = Object.assign(
    new Error("Merged ranges are outside the minimal rollback boundary"),
    { code: "SNAPSHOT_STATE_UNSUPPORTED", reason: "merged_range" },
  );
  const recovery = {
    async validateSnapshot() {
      throw unsupported;
    },
    async prepare() {
      calls.push("prepare");
      throw unsupported;
    },
    async captureBaseline() {
      assert.fail("a write without rollback must not capture a recovery baseline");
    },
  };
  const handler = createSetRangeHandler(fake.adapter, recovery);
  const context = {
    args: { sheet: "Data", range: "A1", values: [[7]] },
    operationId: "op-unsupported-preview",
    session: "session-a",
    tool: "set_range",
    requestId: "request-unsupported-preview",
    nonce: "nonce-unsupported-preview",
    deliveryId: "delivery-unsupported-preview",
    connectionId: "addin-1",
  };

  const preview = await handler(context);
  assert.deepEqual(preview, {
    result: {
      requires_confirmation: true,
      session: "session-a",
      scope: "range",
      sheet: "Data",
      affected_range: "A1",
      summary:
        "Overwrite 1 cells in Data!A1; rollback unavailable: Merged ranges are outside the minimal rollback boundary",
      restore_supported: false,
    },
  });
  assert.deepEqual(fake.calls, []);

  const outcome = await handler({
    ...context,
    args: { ...context.args, force: true },
    operationId: "op-unsupported-force",
    requestId: "request-unsupported-force",
    nonce: "nonce-unsupported-force",
    deliveryId: "delivery-unsupported-force",
  });
  assert.deepEqual(fake.calls, [["set", { sheet: "Data", range: "A1", values: [[7]] }]]);
  assert.deepEqual(calls, ["prepare", "prepare"]);
  assert.equal(outcome.result.restore_supported, false);
  assert.equal("restore_token" in outcome.result, false);
  assert.match(outcome.result.summary, /rollback unavailable/);
  assert.deepEqual(outcome.mutation, {
    outcome: "applied",
    recovery: { state: "unavailable", reason: "merged_range" },
  });
});

test("large preview reports unsupported snapshot state without creating recovery storage", async () => {
  const fake = fakeAdapter();
  const unsupported = Object.assign(new Error("Spill formulas cannot be restored"), {
    code: "SNAPSHOT_STATE_UNSUPPORTED",
    reason: "spill_or_array_formula",
  });
  const handler = createSetRangeHandler(fake.adapter, {
    async validateSnapshot() {
      throw unsupported;
    },
    async prepare() {
      assert.fail("large preview must not create a snapshot");
    },
    async captureBaseline() {
      assert.fail("large preview must not capture a baseline");
    },
  });
  const values = Array.from({ length: 10_001 }, () => [1]);
  const outcome = await handler({
    args: { sheet: "Data", range: "A1:A10001", values },
    operationId: "op-large-unsupported",
    session: "session-a",
    tool: "set_range",
    requestId: "request-large-unsupported",
    nonce: "nonce-large-unsupported",
    deliveryId: "delivery-large-unsupported",
    connectionId: "addin-1",
  });
  assert.equal(outcome.result.restore_supported, false);
  assert.match(outcome.result.summary, /rollback unavailable/);
  assert.deepEqual(fake.calls, []);
});

test("the 10000-cell boundary executes and force confirms a larger overwrite", async () => {
  const fake = fakeAdapter();
  const snapshots = fakeRecovery();
  const handler = createSetRangeHandler(fake.adapter, snapshots.recovery);

  await handler({
    args: {
      sheet: "Data",
      range: "A1:A10000",
      number_formats: Array.from({ length: 10_000 }, () => ["0"]),
    },
    operationId: "op-boundary",
    session: "session-a",
    tool: "set_range",
    requestId: "request-boundary",
    nonce: "nonce-boundary",
    deliveryId: "delivery-boundary",
    connectionId: "addin-1",
  });
  await handler({
    args: {
      sheet: "Data",
      range: "A1:A10001",
      number_formats: Array.from({ length: 10_001 }, () => ["0"]),
      force: true,
    },
    operationId: "op-large-force",
    session: "session-a",
    tool: "set_range",
    requestId: "request-large-force",
    nonce: "nonce-large-force",
    deliveryId: "delivery-large-force",
    connectionId: "addin-1",
  });

  assert.equal(fake.calls.length, 2);
  assert.equal(snapshots.calls.filter(([method]) => method === "prepare").length, 2);
});

test("modify_object delete remains preview-only while its capability adapter is unavailable", async () => {
  const handler = createModifyObjectHandler(createUnavailableObjectAdapters());
  const context = {
    args: {
      object_type: "pivot_table",
      action: "delete",
      sheet: "Data",
      name: "Pivot1",
    },
    operationId: "operation-object",
    session: "session-a",
    tool: "modify_object",
    requestId: "request-object",
    nonce: "nonce-object",
    deliveryId: "delivery-object",
  };
  assert.deepEqual(await handler(context), {
    result: {
      requires_confirmation: true,
      session: "session-a",
      scope: "object",
      sheet: "Data",
      affected_object: "Pivot1",
      summary: "Delete pivot table 'Pivot1' on 'Data'",
      restore_supported: false,
    },
  });
  await assert.rejects(
    () => handler({ ...context, args: { ...context.args, force: true } }),
    (error) => error.code === "API_NOT_SUPPORTED" && error.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () =>
      handler({
        ...context,
        args: { object_type: "pivot_table", action: "list", sheet: "Data" },
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && error.mutationOutcome === "not_applied",
  );
});

test("modify_object routes every object type through exactly one capability adapter", async () => {
  const objectTypes = [
    "table",
    "chart",
    "pivot_table",
    "named_range",
    "conditional_format",
    "data_validation",
  ];
  const calls = [];
  const adapters = Object.fromEntries(
    objectTypes.map((objectType) => [
      objectType,
      {
        objectType,
        async execute(input) {
          calls.push(input);
          return {
            workbook: "Book.xlsx",
            sheet: input.sheet,
            sheetId: "sheet-data",
            objectType,
            action: input.action,
            details: { objects: [{ id: `${objectType}-1`, name: `${objectType} one` }] },
          };
        },
      },
    ]),
  );
  const handler = createModifyObjectHandler(adapters);

  for (const objectType of objectTypes) {
    const outcome = await handler({
      args: { object_type: objectType, action: "list", sheet: "Data" },
      session: "session-a",
      tool: "modify_object",
      requestId: `request-${objectType}`,
      nonce: `nonce-${objectType}`,
      deliveryId: `delivery-${objectType}`,
    });
    assert.deepEqual(outcome.result, {
      objects: [{ id: `${objectType}-1`, name: `${objectType} one` }],
      workbook: "Book.xlsx",
      sheet: "Data",
      sheet_id: "sheet-data",
      object_type: objectType,
      action: "list",
    });
  }
  assert.deepEqual(
    calls.map(({ objectType }) => objectType),
    objectTypes,
  );
});

test("modify_object wraps an adapter mutation in the shared write-safety contract", async () => {
  const adapters = createUnavailableObjectAdapters();
  adapters.chart = {
    objectType: "chart",
    async execute(input) {
      assert.deepEqual(input, {
        objectType: "chart",
        action: "update",
        sheet: "Dashboard",
        name: "Revenue chart",
        title: "Revenue FY26",
        left: 12,
        width: 640,
      });
      return {
        workbook: "Book.xlsx",
        sheet: "Dashboard",
        sheetId: "sheet-dashboard",
        objectType: "chart",
        action: "update",
        affectedObject: "Revenue chart",
        details: { title: "Revenue FY26", left: 12, width: 640 },
      };
    },
  };
  const handler = createModifyObjectHandler(adapters);
  const outcome = await handler({
    args: {
      object_type: "chart",
      action: "update",
      sheet: "Dashboard",
      name: "Revenue chart",
      title: "Revenue FY26",
      left: 12,
      width: 640,
    },
    operationId: "operation-chart",
    session: "session-a",
    tool: "modify_object",
    requestId: "request-chart",
    nonce: "nonce-chart",
    deliveryId: "delivery-chart",
  });
  assert.deepEqual(outcome, {
    result: {
      title: "Revenue FY26",
      left: 12,
      width: 640,
      success: true,
      action: "update",
      object_type: "chart",
      workbook: "Book.xlsx",
      sheet: "Dashboard",
      sheet_id: "sheet-dashboard",
      scope: "object",
      affected_object: "Revenue chart",
      summary: "Updated chart 'Revenue chart' on 'Dashboard'",
      restore_supported: false,
    },
    mutation: {
      outcome: "applied",
      recovery: { state: "unavailable", reason: "recovery_not_supported" },
    },
  });
});

test("modify_object preserves OBJECT_NOT_FOUND across capability module boundaries", async () => {
  const adapters = createUnavailableObjectAdapters();
  adapters.chart = {
    objectType: "chart",
    async execute() {
      throw new ExcelObjectNotFoundError("chart", "Missing chart");
    },
  };
  const handler = createModifyObjectHandler(adapters);

  await assert.rejects(
    () =>
      handler({
        args: {
          object_type: "chart",
          action: "update",
          sheet: "Dashboard",
          name: "Missing chart",
          title: "Updated title",
        },
        operationId: "operation-missing-chart",
        session: "session-a",
        tool: "modify_object",
        requestId: "request-missing-chart",
        nonce: "nonce-missing-chart",
        deliveryId: "delivery-missing-chart",
      }),
    (error) =>
      error.code === "OBJECT_NOT_FOUND" &&
      error.mutationOutcome === "not_applied" &&
      error.message === "chart not found: Missing chart",
  );
});

test("recalculate handler returns explicit workbook scope and non-reversible mutation metadata", async () => {
  const fake = fakeAdapter();
  const handler = createRecalculateHandler(fake.adapter);
  const outcome = await handler({
    args: { mode: "full" },
    operationId: "op-calc",
    session: "session-a",
    tool: "recalculate",
    requestId: "request-calc",
    nonce: "nonce-calc",
    deliveryId: "delivery-calc",
    connectionId: "addin-1",
  });
  assert.deepEqual(fake.calls, [["recalculate", { mode: "full" }]]);
  assert.deepEqual(outcome, {
    result: {
      success: true,
      workbook: "Book.xlsx",
      scope: "workbook",
      mode: "full",
      sheet_count: 3,
      summary: "Fully recalculated Book.xlsx across 3 sheets",
      restore_supported: false,
    },
    mutation: {
      outcome: "applied",
      recovery: { state: "unavailable", reason: "recovery_not_supported" },
    },
  });
});

test("recalculate handler defaults the mode and rejects invalid requests before the adapter", async () => {
  const fake = fakeAdapter();
  const handler = createRecalculateHandler(fake.adapter);
  const context = {
    args: {},
    operationId: "op-calc",
    session: "session-a",
    tool: "recalculate",
    requestId: "request-calc",
    nonce: "nonce-calc",
    deliveryId: "delivery-calc",
    connectionId: "addin-1",
  };
  const outcome = await handler(context);
  assert.equal(outcome.result.mode, "workbook");
  assert.deepEqual(fake.calls, [["recalculate", { mode: "workbook" }]]);

  await assert.rejects(
    () => handler({ ...context, args: { mode: "invalid" } }),
    (error) => error.code === "INVALID_ARGUMENTS" && error.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler({ ...context, operationId: undefined }),
    (error) => error.code === "INVALID_ARGUMENTS" && error.mutationOutcome === "not_applied",
  );
  assert.equal(fake.calls.length, 1);
});

test("integration-only copy handler preserves native endpoints and reports computed values", async () => {
  const fake = fakeAdapter();
  const handler = createCopyRangeIntegrationHandler(fake.adapter);
  const outcome = await handler({
    args: {
      source: { sheet: "Data", range: "B1" },
      destination: { sheet: "Data", range: "C1:E1" },
      mode: "formulas",
    },
    operationId: "op-copy",
    session: "session-a",
    tool: "copy_range",
    requestId: "request-copy",
    nonce: "nonce-copy",
    deliveryId: "delivery-copy",
    connectionId: "addin-1",
  });
  assert.deepEqual(fake.calls, [
    [
      "copy",
      {
        source: { sheet: "Data", range: "B1" },
        destination: { sheet: "Data", range: "C1:E1" },
        mode: "formulas",
      },
    ],
  ]);
  assert.deepEqual(outcome, {
    result: {
      success: true,
      workbook: "Book.xlsx",
      scope: "range",
      sheet: "Data",
      affected_range: "C1:E1",
      mode: "formulas",
      source: { sheet: "Data", sheet_id: "sheet-data", address: "B1" },
      destination: {
        sheet: "Data",
        sheet_id: "sheet-data",
        address: "C1:E1",
        row_count: 1,
        column_count: 3,
        values: [[22, 222, 2222]],
      },
      summary: "Copied Data!B1 to Data!C1:E1",
      restore_supported: false,
    },
    mutation: {
      outcome: "applied",
      recovery: { state: "unavailable", reason: "recovery_not_supported" },
    },
  });
});

test("integration-only copy handler rejects malformed requests before the adapter", async () => {
  const fake = fakeAdapter();
  const handler = createCopyRangeIntegrationHandler(fake.adapter);
  const context = {
    args: {
      source: { sheet: "Data", range: "B1" },
      destination: { sheet: "Data", range: "C1" },
    },
    operationId: "op-copy",
    session: "session-a",
    tool: "copy_range",
    requestId: "request-copy",
    nonce: "nonce-copy",
    deliveryId: "delivery-copy",
    connectionId: "addin-1",
  };
  await assert.rejects(
    () => handler({ ...context, operationId: undefined }),
    (error) => error.code === "INVALID_ARGUMENTS" && error.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler({ ...context, args: { ...context.args, source: null } }),
    (error) => error.code === "INVALID_ARGUMENTS" && error.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler({ ...context, args: { ...context.args, mode: "invalid" } }),
    (error) => error.code === "INVALID_ARGUMENTS" && error.mutationOutcome === "not_applied",
  );
  assert.equal(fake.calls.length, 0);
});

test("set handler sends rich formatting through snapshot-backed recovery", async () => {
  const fake = fakeAdapter();
  const snapshots = fakeRecovery();
  const handler = createSetRangeHandler(fake.adapter, snapshots.recovery);
  await handler({
    args: { sheet: "Data", range: "A1", values: [[1]], number_formats: [["0"]] },
    operationId: "op-1",
    session: "session-a",
    tool: "set_range",
    requestId: "request-1",
    nonce: "nonce-1",
    deliveryId: "delivery-1",
    connectionId: "addin-1",
  });
  assert.deepEqual(fake.calls[0], [
    "set",
    { sheet: "Data", range: "A1", values: [[1]], numberFormats: [["0"]] },
  ]);

  await handler({
    args: {
      sheet: "Data",
      range: "A1",
      values: [[1]],
      format: { fill: "#fff", font: { bold: true }, autofit_columns: true },
    },
    operationId: "op-2",
    session: "session-a",
    tool: "set_range",
    requestId: "request-2",
    nonce: "nonce-2",
    deliveryId: "delivery-2",
    connectionId: "addin-1",
  });
  assert.deepEqual(fake.calls[1], [
    "set",
    {
      sheet: "Data",
      range: "A1",
      values: [[1]],
      format: { fill: "#fff", font: { bold: true }, autofit_columns: true },
    },
  ]);
  assert.deepEqual(snapshots.calls.at(-2), [
    "prepare",
    "op-2",
    "addin-1",
    {
      sheet: "Data",
      range: "A1",
      values: [[1]],
      format: { fill: "#fff", font: { bold: true }, autofit_columns: true },
    },
  ]);
});

test("set handler accepts number-format-only writes and validates every matrix before recovery", async () => {
  const fake = fakeAdapter();
  const snapshots = fakeRecovery();
  const handler = createSetRangeHandler(fake.adapter, snapshots.recovery);
  await handler({
    args: { sheet: "Data", range: "A1:B1", number_formats: [["0.00", "0%"]] },
    operationId: "op-format",
    session: "session-a",
    tool: "set_range",
    requestId: "request-format",
    nonce: "nonce-format",
    deliveryId: "delivery-format",
    connectionId: "addin-1",
  });
  assert.deepEqual(fake.calls, [
    ["set", { sheet: "Data", range: "A1:B1", numberFormats: [["0.00", "0%"]] }],
  ]);
  assert.deepEqual(snapshots.calls[0], [
    "prepare",
    "op-format",
    "addin-1",
    { sheet: "Data", range: "A1:B1", numberFormats: [["0.00", "0%"]] },
  ]);

  const invalid = [{ values: [[1]] }, { formulas: [["=1"]] }, { number_formats: [["0"]] }];
  for (const [index, fields] of invalid.entries()) {
    await assert.rejects(
      () =>
        handler({
          args: { sheet: "Data", range: "A1:B1", ...fields },
          operationId: `op-invalid-${index}`,
          session: "session-a",
          tool: "set_range",
          requestId: `request-invalid-${index}`,
          nonce: `nonce-invalid-${index}`,
          deliveryId: `delivery-invalid-${index}`,
          connectionId: "addin-1",
        }),
      (error) => error.code === "INVALID_ARGUMENTS" && error.mutationOutcome === "not_applied",
    );
  }
  assert.equal(fake.calls.length, 1, "invalid matrices never reach the adapter");
  assert.equal(snapshots.calls.length, 2, "invalid matrices never create snapshots");
});

test("snapshot preparation failure proves the target write did not start", async () => {
  const fake = fakeAdapter();
  const handler = createSetRangeHandler(fake.adapter, {
    async prepare() {
      throw new Error("relay unavailable");
    },
    async captureBaseline() {
      assert.fail("baseline must not be captured before a write");
    },
  });
  for (const force of [false, true]) {
    await assert.rejects(
      () =>
        handler({
          args: { sheet: "Data", range: "A1", values: [[1]], force },
          operationId: `op-${force}`,
          session: "session-a",
          tool: "set_range",
          requestId: `request-${force}`,
          nonce: `nonce-${force}`,
          deliveryId: `delivery-${force}`,
          connectionId: "addin-1",
        }),
      (error) =>
        error.code === "OFFICEJS_ERROR" &&
        error.mutationOutcome === "not_applied" &&
        error.recovery?.state === "unavailable" &&
        error.recovery?.reason === "snapshot_not_registered",
    );
  }
  assert.deepEqual(fake.calls, []);
});

test("a failed write still captures the actual footprint baseline", async () => {
  const fake = fakeAdapter();
  fake.adapter.setRange = async (input) => {
    fake.calls.push(["set", input]);
    throw new Error("sync failed");
  };
  const snapshots = fakeRecovery();
  const handler = createSetRangeHandler(fake.adapter, snapshots.recovery);
  await assert.rejects(
    () =>
      handler({
        args: { sheet: "Data", range: "A1", values: [[1]] },
        operationId: "op-1",
        session: "session-a",
        tool: "set_range",
        requestId: "request-1",
        nonce: "nonce-1",
        deliveryId: "delivery-1",
        connectionId: "addin-1",
      }),
    (error) =>
      error.code === "OFFICEJS_ERROR" &&
      error.mutationOutcome === "unknown" &&
      error.recovery?.state === "ready" &&
      error.recovery?.restore_token === "restore-v1.payload.signature",
  );
  assert.deepEqual(snapshots.calls.at(-1), ["baseline", "snapshot-1"]);
});

test("recovery-protected set_range passes the snapshot target into the actual write", async () => {
  const calls = [];
  const adapter = {
    async setRange(input, target) {
      calls.push({ input, target });
      return {
        workbook: "Book.xlsx",
        sheet: "Archive",
        sheetId: target.sheetId,
        address: target.address,
        rowCount: 1,
        columnCount: 1,
        valueCells: 1,
        formulaCells: 0,
        numberFormatCells: 0,
        after: { address: target.address, rowCount: 1, columnCount: 1, values: [[99]] },
      };
    },
  };
  const prepared = {
    snapshotId: "snapshot-stable",
    snapshotDigest: "a".repeat(64),
    footprintDigest: "b".repeat(64),
    restoreToken: "restore-v1.payload.signature",
    snapshot: { version: 1, sheet_id: "sheet-original", address: "A1" },
    target: { sheetId: "sheet-original", address: "A1" },
  };
  const handler = createSetRangeHandler(adapter, {
    async prepare() {
      return prepared;
    },
    async captureBaseline(value) {
      assert.equal(value, prepared);
    },
  });

  const outcome = await handler({
    args: { sheet: "Data", range: "A1", values: [[99]] },
    operationId: "op-stable",
    session: "session-a",
    tool: "set_range",
    requestId: "request-stable",
    nonce: "nonce-stable",
    deliveryId: "delivery-stable",
    connectionId: "addin-1",
  });

  assert.deepEqual(calls, [
    {
      input: { sheet: "Data", range: "A1", values: [[99]] },
      target: { sheetId: "sheet-original", address: "A1" },
    },
  ]);
  assert.equal(outcome.result.sheet, "Archive");
  assert.equal(outcome.result.sheet_id, "sheet-original");
  assert.equal(outcome.mutation.recovery.state, "ready");
});

test("set_range never reports ready recovery when the adapter result target differs", async () => {
  const prepared = {
    snapshotId: "snapshot-stable",
    snapshotDigest: "a".repeat(64),
    footprintDigest: "b".repeat(64),
    restoreToken: "restore-v1.payload.signature",
    snapshot: { version: 1, sheet_id: "sheet-original", address: "A1" },
    target: { sheetId: "sheet-original", address: "A1" },
  };
  const handler = createSetRangeHandler(
    {
      async setRange() {
        return {
          workbook: "Book.xlsx",
          sheet: "Data",
          sheetId: "sheet-replacement",
          address: "A1",
          rowCount: 1,
          columnCount: 1,
          valueCells: 1,
          formulaCells: 0,
          numberFormatCells: 0,
          after: { address: "A1", rowCount: 1, columnCount: 1, values: [[99]] },
        };
      },
    },
    {
      async prepare() {
        return prepared;
      },
      async captureBaseline() {
        assert.fail("a mismatched write target must not be registered as ready");
      },
    },
  );

  await assert.rejects(
    () =>
      handler({
        args: { sheet: "Data", range: "A1", values: [[99]] },
        operationId: "op-mismatch",
        session: "session-a",
        tool: "set_range",
        requestId: "request-mismatch",
        nonce: "nonce-mismatch",
        deliveryId: "delivery-mismatch",
        connectionId: "addin-1",
      }),
    (error) =>
      error.mutationOutcome === "unknown" &&
      error.recovery?.state === "blocked" &&
      error.recovery?.reason === "target_identity_unverified",
  );
});

test("a baseline capture failure reports the stable blocked-recovery reason", async () => {
  const fake = fakeAdapter();
  const handler = createSetRangeHandler(fake.adapter, {
    async prepare() {
      return {
        snapshotId: "snapshot-1",
        snapshotDigest: "a".repeat(64),
        restoreToken: "restore-v1.payload.signature",
        snapshot: { version: 1 },
      };
    },
    async captureBaseline() {
      throw new Error("baseline relay unavailable");
    },
  });
  await assert.rejects(
    () =>
      handler({
        args: { sheet: "Data", range: "A1", values: [[1]] },
        operationId: "op-1",
        session: "session-a",
        tool: "set_range",
        requestId: "request-1",
        nonce: "nonce-1",
        deliveryId: "delivery-1",
        connectionId: "addin-1",
      }),
    (error) =>
      error.code === "OFFICEJS_ERROR" &&
      error.mutationOutcome === "applied" &&
      error.recovery?.state === "blocked" &&
      error.recovery?.restore_token === "restore-v1.payload.signature" &&
      error.recovery?.reason === "baseline_unverified",
  );
  assert.deepEqual(fake.calls, [["set", { sheet: "Data", range: "A1", values: [[1]] }]]);
});

test("unavailable formula metadata previews precisely and force executes once without recovery", async () => {
  const fake = fakeAdapter();
  const unsupported = Object.assign(
    new Error(
      "Excel formula state unavailable at Data!B5 (hasSpill=false, savedAsArray=unavailable:undefined)",
    ),
    {
      code: "SNAPSHOT_STATE_UNSUPPORTED",
      reason: "formula_state_unavailable",
      details: { address: "Data!B5", has_spill: "false", saved_as_array: "unavailable:undefined" },
    },
  );
  const handler = createSetRangeHandler(fake.adapter, {
    async prepare() {
      throw unsupported;
    },
    async captureBaseline() {
      assert.fail("no snapshot exists");
    },
  });
  const context = {
    args: { sheet: "Data", range: "B5", formulas: [["=SUMPRODUCT(A1:A2,B1:B2)"]] },
    operationId: "formula-state",
    session: "session-a",
    tool: "set_range",
    requestId: "r-state",
    nonce: "n-state",
    deliveryId: "d-state",
    connectionId: "addin-1",
  };
  const preview = await handler(context);
  assert.equal(preview.result.requires_confirmation, true);
  assert.equal(preview.result.restore_supported, false);
  assert.match(preview.result.summary, /Data!B5.*hasSpill=false.*savedAsArray=unavailable/);
  assert.equal(fake.calls.length, 0);
  const outcome = await handler({ ...context, args: { ...context.args, force: true } });
  assert.equal(fake.calls.length, 1);
  assert.equal(outcome.result.restore_supported, false);
  assert.equal("restore_token" in outcome.result, false);
  assert.deepEqual(outcome.mutation, {
    outcome: "applied",
    recovery: { state: "unavailable", reason: "formula_state_unavailable" },
  });
});

test("baseline formula diagnostics retain applied outcome and blocked recovery", async () => {
  const fake = fakeAdapter();
  const details = { address: "Data!A1", has_spill: "false", saved_as_array: "null" };
  const handler = createSetRangeHandler(fake.adapter, {
    async prepare() {
      return {
        snapshotId: "snapshot-1",
        snapshotDigest: "a".repeat(64),
        restoreToken: "restore-token",
        snapshot: { version: 1 },
      };
    },
    async captureBaseline() {
      throw Object.assign(new Error("Formula state unavailable"), {
        code: "SNAPSHOT_STATE_UNSUPPORTED",
        reason: "formula_state_unavailable",
        details,
      });
    },
  });
  await assert.rejects(
    () =>
      handler({
        args: { sheet: "Data", range: "A1", values: [[1]] },
        operationId: "baseline-state",
        session: "session-a",
        tool: "set_range",
        requestId: "r",
        nonce: "n",
        deliveryId: "d",
      }),
    (error) =>
      error.mutationOutcome === "applied" &&
      error.recovery.state === "blocked" &&
      error.details.phase === "baseline" &&
      error.details.cause.observed === details,
  );
  assert.equal(fake.calls.length, 1);
});

test("test-only fault after values sync captures partial state before formatting", async () => {
  const state = {
    values: [[0]],
    numberFormats: [["General"]],
    baseline: null,
  };
  const prepared = {
    snapshotId: "snapshot-partial",
    snapshotDigest: "a".repeat(64),
    restoreToken: "restore-v1.payload.signature",
    snapshot: { version: 1 },
  };
  const adapter = {
    kind: "office",
    label: "fault-injected fake",
    async getWorkbookContext() {
      throw new Error("unused");
    },
    async getSelection() {
      throw new Error("unused");
    },
    async setRange(input) {
      // Test-only fault boundary: Excel has accepted the values sync, but the
      // following formatting phase never completes.
      state.values = structuredClone(input.values);
      throw new Error("injected failure before formatting");
    },
  };
  const recovery = {
    async prepare() {
      return prepared;
    },
    async captureBaseline(value) {
      assert.equal(value, prepared);
      state.baseline = {
        values: structuredClone(state.values),
        numberFormats: structuredClone(state.numberFormats),
      };
    },
  };
  const handler = createSetRangeHandler(adapter, recovery);
  await assert.rejects(
    () =>
      handler({
        args: {
          sheet: "Data",
          range: "A1",
          values: [[7]],
          number_formats: [["0.00"]],
        },
        operationId: "operation-partial",
        session: "session-a",
        tool: "set_range",
        requestId: "request-partial",
        nonce: "nonce-partial",
        deliveryId: "delivery-partial",
        connectionId: "addin-1",
      }),
    (error) =>
      error.code === "OFFICEJS_ERROR" &&
      error.mutationOutcome === "unknown" &&
      error.recovery?.state === "ready" &&
      error.recovery?.snapshot_id === "snapshot-partial" &&
      error.recovery?.restore_token === "restore-v1.payload.signature",
  );
  assert.deepEqual(state.values, [[7]], "the value phase was already applied");
  assert.deepEqual(state.numberFormats, [["General"]], "formatting was not applied");
  assert.deepEqual(state.baseline, {
    values: [[7]],
    numberFormats: [["General"]],
  });
});

test("set_range captures the actual state at every Office.js sync failure checkpoint", async () => {
  const cases = [
    {
      failureAt: "write-before-commit",
      expected: { values: [[0]], numberFormats: [["General"]] },
      syncCount: 1,
    },
    {
      failureAt: "write-after-commit",
      expected: { values: [[7]], numberFormats: [["0.00"]] },
      syncCount: 1,
    },
    {
      failureAt: "readback",
      expected: { values: [[7]], numberFormats: [["0.00"]] },
      syncCount: 2,
    },
  ];

  for (const testCase of cases) {
    const excel = checkpointExcel(testCase.failureAt);
    const prepared = {
      snapshotId: `snapshot-${testCase.failureAt}`,
      snapshotDigest: "a".repeat(64),
      restoreToken: "restore-v1.payload.signature",
      snapshot: { version: 1 },
    };
    let baseline;
    const handler = createSetRangeHandler(new OfficeWorkbookAdapter(excel.run), {
      async prepare() {
        return prepared;
      },
      async captureBaseline(value) {
        assert.equal(value, prepared);
        baseline = structuredClone(excel.state);
      },
    });

    await assert.rejects(
      () =>
        handler({
          args: {
            sheet: "Data",
            range: "A1",
            values: [[7]],
            number_formats: [["0.00"]],
          },
          operationId: `operation-${testCase.failureAt}`,
          session: "session-a",
          tool: "set_range",
          requestId: `request-${testCase.failureAt}`,
          nonce: `nonce-${testCase.failureAt}`,
          deliveryId: `delivery-${testCase.failureAt}`,
          connectionId: "addin-1",
        }),
      (error) =>
        error.code === "OFFICEJS_ERROR" &&
        error.mutationOutcome === "unknown" &&
        error.recovery?.state === "ready" &&
        error.recovery?.restore_token === "restore-v1.payload.signature",
      testCase.failureAt,
    );
    assert.equal(excel.syncCount, testCase.syncCount, testCase.failureAt);
    assert.deepEqual(baseline, testCase.expected, testCase.failureAt);
  }
});

test("restore_operation delegates only after input checks and reports restored state", async () => {
  const calls = [];
  const handler = createRestoreOperationHandler({
    async restore(request) {
      calls.push(request);
      return { snapshotId: "snapshot-1", sheetId: "sheet-1", address: "B10", restored: true };
    },
  });
  const outcome = await handler({
    args: { operation_id: "restore-1", restore_token: "restore-v1.payload.signature" },
    operationId: "restore-1",
    session: "session-a",
    tool: "restore_operation",
    requestId: "request-2",
    nonce: "nonce-2",
    deliveryId: "delivery-2",
    connectionId: "addin-1",
  });
  assert.deepEqual(calls, [
    {
      id: "request-2",
      session: "session-a",
      nonce: "nonce-2",
      deliveryId: "delivery-2",
      operationId: "restore-1",
      connectionId: "addin-1",
      restoreToken: "restore-v1.payload.signature",
    },
  ]);
  assert.equal(outcome.mutation.outcome, "applied");
  assert.deepEqual(outcome.mutation.recovery, { state: "restored", snapshot_id: "snapshot-1" });
  assert.deepEqual(outcome.result, {
    success: true,
    restored: true,
    snapshot_id: "snapshot-1",
    sheet_id: "sheet-1",
    scope: "range",
    affected_range: "B10",
    summary: "Restored B10 on sheet sheet-1",
    restore_supported: false,
  });
});
