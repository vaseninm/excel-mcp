import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { createReadHandlers, createRestoreOperationHandler, createSetRangeHandler } =
  await loadBridgeModule("src/excel/handlers.ts");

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
          address: input.range,
          rowCount: 1,
          columnCount: 1,
          include: input.include,
          values: [[input.range]],
        };
      },
      async setRange(input) {
        calls.push(["set", input]);
        return { sheet: input.sheet, address: input.range, rowCount: 1, columnCount: 1 };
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
      async prepare(context, input) {
        calls.push(["prepare", context.operationId, context.connectionId, input]);
        return prepared;
      },
      async captureBaseline(value) {
        calls.push(["baseline", value.snapshotId]);
      },
    },
  };
}

test("read handler table exposes context, selection and targeted range reads", async () => {
  const fake = fakeAdapter();
  const handlers = createReadHandlers(fake.adapter);
  assert.deepEqual(Object.keys(handlers).sort(), [
    "get_range",
    "get_selection",
    "get_workbook_context",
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
    async load(cursor) {
      return states.get(cursor);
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
  assert.equal(outcome.mutation.outcome, "applied");
  assert.deepEqual(outcome.mutation.recovery, {
    state: "ready",
    snapshot_id: "snapshot-1",
    restore_token: "restore-v1.payload.signature",
  });
});

test("minimal set handler accepts number formats but still refuses richer formatting", async () => {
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

  await assert.rejects(
    () =>
      handler({
        args: { sheet: "Data", range: "A1", values: [[1]], format: { fill: "#fff" } },
        operationId: "op-2",
        session: "session-a",
        tool: "set_range",
        requestId: "request-2",
        nonce: "nonce-2",
        deliveryId: "delivery-2",
        connectionId: "addin-1",
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && error.mutationOutcome === "not_applied",
  );
  assert.equal(fake.calls.length, 1);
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
      error.mutationOutcome === "not_applied" &&
      error.recovery?.state === "unavailable" &&
      error.recovery?.reason === "snapshot_not_registered",
  );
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
      error.recovery?.state === "ready",
  );
  assert.deepEqual(snapshots.calls.at(-1), ["baseline", "snapshot-1"]);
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
      error.recovery?.reason === "baseline_unverified",
  );
  assert.deepEqual(fake.calls, [["set", { sheet: "Data", range: "A1", values: [[1]] }]]);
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
      error.recovery?.snapshot_id === "snapshot-partial",
  );
  assert.deepEqual(state.values, [[7]], "the value phase was already applied");
  assert.deepEqual(state.numberFormats, [["General"]], "formatting was not applied");
  assert.deepEqual(state.baseline, {
    values: [[7]],
    numberFormats: [["General"]],
  });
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
});
