import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const {
  Dispatcher,
  DispatchExecutionLane,
  NormalizedError,
  readSuccessEnvelopeByteLength,
  UncorrelatableCommandError,
} = await loadBridgeModule("src/bridge/dispatcher.ts");

function command(overrides = {}) {
  return {
    version: "1.0.0",
    id: "request-1",
    session: "session-a",
    tool: "get_selection",
    arguments: {},
    nonce: "nonce-1",
    delivery_id: "delivery-1",
    ...overrides,
  };
}

function writeCommand(overrides = {}) {
  return command({
    tool: "set_range",
    operation_id: "op-1",
    arguments: {
      sheet: "Revenue",
      range: "B10",
      operation_id: "op-1",
      formulas: [["=SUM(B2:B9)"]],
    },
    ...overrides,
  });
}

function safeWriteResult(overrides = {}) {
  return {
    success: true,
    scope: "range",
    sheet: "Revenue",
    affected_range: "B10",
    summary: "Updated Revenue!B10",
    restore_supported: false,
    ...overrides,
  };
}

test("a valid read is answered with a correlated success envelope", async () => {
  const dispatcher = new Dispatcher({
    get_selection: async (context) => {
      assert.equal(context.session, "session-a");
      assert.equal(context.operationId, undefined);
      assert.equal(context.requestId, "request-1");
      assert.equal(context.nonce, "nonce-1");
      assert.equal(context.deliveryId, "delivery-1");
      assert.equal(context.connectionId, "addin-1");
      return { result: { address: "B2:B9" } };
    },
  });
  const result = await dispatcher.dispatch(command(), { connectionId: "addin-1" });
  assert.deepEqual(result, {
    version: "1.0.0",
    id: "request-1",
    session: "session-a",
    nonce: "nonce-1",
    delivery_id: "delivery-1",
    ok: true,
    result: { address: "B2:B9" },
  });
  assert.equal(
    readSuccessEnvelopeByteLength(
      {
        session: "session-a",
        tool: "get_selection",
        args: {},
        requestId: "request-1",
        nonce: "nonce-1",
        deliveryId: "delivery-1",
      },
      { address: "B2:B9" },
    ),
    Buffer.byteLength(JSON.stringify(result)),
  );
});

test("a mutation success carries outcome, recovery and no retry permission", async () => {
  const dispatcher = new Dispatcher({
    set_range: async (context) => {
      assert.equal(context.operationId, "op-1");
      return {
        result: safeWriteResult(),
        mutation: { outcome: "applied", recovery: { state: "unavailable", reason: "no snapshot" } },
      };
    },
  });
  const result = await dispatcher.dispatch(writeCommand());
  assert.equal(result.ok, true);
  assert.equal(result.operation_id, "op-1");
  assert.equal(result.execution_state, "succeeded");
  assert.equal(result.mutation_outcome, "applied");
  assert.equal(result.retry_safe, false);
  assert.deepEqual(result.recovery, { state: "unavailable", reason: "no snapshot" });
});

test("a mutation success without write safety metadata is rejected centrally", async () => {
  const dispatcher = new Dispatcher({
    set_range: async () => ({
      result: { success: true, sheet: "Revenue", affected_range: "B10" },
      mutation: { outcome: "applied", recovery: { state: "unavailable", reason: "no snapshot" } },
    }),
  });
  const result = await dispatcher.dispatch(writeCommand());
  assert.equal(result.ok, false);
  assert.equal(result.error.code, "INVALID_RESULT");
  assert.equal(result.execution_state, "unknown");
  assert.equal(result.mutation_outcome, "unknown");
  assert.equal(result.retry_safe, false);
});

test("a mutation without recovery metadata uses the stable no-recovery reason", async () => {
  const dispatcher = new Dispatcher({
    set_range: async () => ({ result: safeWriteResult() }),
  });
  const result = await dispatcher.dispatch(writeCommand());
  assert.deepEqual(result.recovery, {
    state: "unavailable",
    reason: "recovery_not_supported",
  });
});

test("a preview is a success that never claims the workbook changed", async () => {
  const dispatcher = new Dispatcher({
    set_range: async () => ({
      result: {
        requires_confirmation: true,
        session: "session-a",
        scope: "range",
        sheet: "Revenue",
        affected_range: "B10",
        summary: "Overwrite B10",
        restore_supported: false,
      },
    }),
  });
  const result = await dispatcher.dispatch(writeCommand());
  assert.equal(result.ok, true);
  assert.equal(result.execution_state, "not_started");
  assert.equal(result.mutation_outcome, "not_applied");
});

test("an invalid command is rejected before any handler runs", async () => {
  let calls = 0;
  const dispatcher = new Dispatcher({
    set_range: async () => {
      calls += 1;
      return { result: {} };
    },
  });
  // `range` is missing, so the command fails schema validation.
  const result = await dispatcher.dispatch(
    writeCommand({ arguments: { sheet: "Revenue", operation_id: "op-1", values: [[1]] } }),
  );
  assert.equal(calls, 0);
  assert.equal(result.ok, false);
  assert.equal(result.error.code, "INVALID_ARGUMENTS");
  assert.equal(result.execution_state, "not_started");
  assert.equal(result.mutation_outcome, "not_applied");
  assert.equal(result.retry_safe, true, "a command that never started is safe to resend");
});

test("an unknown protocol major is reported as a version failure", async () => {
  const dispatcher = new Dispatcher({ get_selection: async () => ({ result: {} }) });
  const result = await dispatcher.dispatch(command({ version: "2.0.0" }));
  assert.equal(result.ok, false);
  assert.equal(result.error.code, "PROTOCOL_VERSION_UNSUPPORTED");
});

test("a tool with no handler is refused rather than silently ignored", async () => {
  const dispatcher = new Dispatcher({});
  const result = await dispatcher.dispatch(command());
  assert.equal(result.ok, false);
  assert.equal(result.error.code, "UNKNOWN_TOOL");
  assert.equal(result.id, "request-1");
});

test("a command without usable correlation cannot be answered at all", async () => {
  const dispatcher = new Dispatcher({ get_selection: async () => ({ result: {} }) });
  for (const broken of [null, "text", [], {}, command({ id: "" }), command({ delivery_id: 7 })]) {
    await assert.rejects(() => dispatcher.dispatch(broken), UncorrelatableCommandError);
  }
});

test("an unexpected throw is terminal while its mutation outcome remains unknown", async () => {
  const dispatcher = new Dispatcher({
    set_range: async () => {
      throw new TypeError("Office.js exploded");
    },
  });
  const result = await dispatcher.dispatch(writeCommand());
  assert.equal(result.ok, false);
  assert.equal(result.error.code, "OFFICEJS_ERROR");
  // A thrown error is not proof that the workbook is unchanged.
  assert.equal(result.execution_state, "failed");
  assert.equal(result.mutation_outcome, "unknown");
  assert.equal(result.retry_safe, false);
  assert.ok(!JSON.stringify(result).includes("at Object"), "no stack trace is forwarded");
});

test("a handler that proves nothing was applied may say so", async () => {
  const dispatcher = new Dispatcher({
    set_range: async () => {
      throw new NormalizedError("SHEET_NOT_FOUND", "No sheet named Revenue", {
        mutationOutcome: "not_applied",
        recovery: { state: "unavailable", reason: "nothing was written" },
      });
    },
  });
  const result = await dispatcher.dispatch(writeCommand());
  assert.equal(result.error.code, "SHEET_NOT_FOUND");
  assert.equal(result.execution_state, "failed");
  assert.equal(result.mutation_outcome, "not_applied");
  assert.equal(result.retry_safe, false, "a failed mutation is never automatically retryable");
});

test("a normalized error without a proven outcome is terminal but keeps an unknown outcome", async () => {
  const dispatcher = new Dispatcher({
    set_range: async () => {
      throw new NormalizedError("OFFICEJS_ERROR", "sync failed midway");
    },
  });
  const result = await dispatcher.dispatch(writeCommand());
  assert.equal(result.execution_state, "failed");
  assert.equal(result.mutation_outcome, "unknown");
});

test("a normalized mutation error serializes its recovery token", async () => {
  const dispatcher = new Dispatcher({
    set_range: async () => {
      throw new NormalizedError("OFFICEJS_ERROR", "sync failed after applying values", {
        mutationOutcome: "unknown",
        recovery: {
          state: "ready",
          snapshot_id: "snapshot-1",
          restore_token: "restore-v1.payload.signature",
        },
      });
    },
  });
  const result = await dispatcher.dispatch(writeCommand());
  assert.equal(result.ok, false);
  assert.equal(result.execution_state, "failed");
  assert.equal(result.mutation_outcome, "unknown");
  assert.deepEqual(result.recovery, {
    state: "ready",
    snapshot_id: "snapshot-1",
    restore_token: "restore-v1.payload.signature",
  });
});

test("an unserializable handler result becomes an invalid-result failure", async () => {
  const cyclic = {};
  cyclic.self = cyclic;
  const dispatcher = new Dispatcher({
    set_range: async () => ({
      result: cyclic,
      mutation: { outcome: "applied", recovery: { state: "unavailable", reason: "none" } },
    }),
  });
  const result = await dispatcher.dispatch(writeCommand());
  assert.equal(result.ok, false);
  assert.equal(result.error.code, "INVALID_RESULT");
  assert.equal(result.execution_state, "unknown", "the workbook may already have changed");
  assert.equal(result.retry_safe, false);
});

test("mutations of one workbook never interleave", async () => {
  const events = [];
  let release;
  const gate = new Promise((resolve) => {
    release = resolve;
  });
  const dispatcher = new Dispatcher({
    set_range: async (context) => {
      events.push(`start:${context.operationId}`);
      if (context.operationId === "op-1") await gate;
      events.push(`end:${context.operationId}`);
      return {
        result: safeWriteResult({ affected_range: context.operationId === "op-1" ? "A1" : "A2" }),
        mutation: { outcome: "applied", recovery: { state: "unavailable", reason: "none" } },
      };
    },
  });

  const first = dispatcher.dispatch(
    writeCommand({
      id: "request-1",
      operation_id: "op-1",
      arguments: { sheet: "S", range: "A1", operation_id: "op-1", values: [[1]] },
    }),
  );
  const second = dispatcher.dispatch(
    writeCommand({
      id: "request-2",
      operation_id: "op-2",
      nonce: "nonce-2",
      delivery_id: "delivery-2",
      arguments: { sheet: "S", range: "A2", operation_id: "op-2", values: [[2]] },
    }),
  );
  // Give the second dispatch every chance to start early if the queue is broken.
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(events, ["start:op-1"]);
  release();
  await Promise.all([first, second]);
  assert.deepEqual(events, ["start:op-1", "end:op-1", "start:op-2", "end:op-2"]);
});

test("a failed command does not stall the queue", async () => {
  const dispatcher = new Dispatcher({
    set_range: async (context) => {
      if (context.operationId === "op-1") throw new Error("boom");
      return {
        result: safeWriteResult({ affected_range: "A2" }),
        mutation: { outcome: "applied", recovery: { state: "unavailable", reason: "none" } },
      };
    },
  });
  const failed = await dispatcher.dispatch(
    writeCommand({
      id: "request-1",
      operation_id: "op-1",
      arguments: { sheet: "S", range: "A1", operation_id: "op-1", values: [[1]] },
    }),
  );
  assert.equal(failed.ok, false);
  const next = await dispatcher.dispatch(
    writeCommand({
      id: "request-2",
      operation_id: "op-2",
      nonce: "nonce-2",
      delivery_id: "delivery-2",
      arguments: { sheet: "S", range: "A2", operation_id: "op-2", values: [[2]] },
    }),
  );
  assert.equal(next.ok, true);
});

test("connection generations sharing one execution lane never overlap", async () => {
  const lane = new DispatchExecutionLane();
  const events = [];
  let releaseFirst;
  const firstGate = new Promise((resolve) => {
    releaseFirst = resolve;
  });
  const first = new Dispatcher(
    {
      set_range: async () => {
        events.push("old:start");
        await firstGate;
        events.push("old:end");
        return {
          result: safeWriteResult(),
          mutation: { outcome: "applied", recovery: { state: "unavailable", reason: "none" } },
        };
      },
    },
    lane,
  );
  const second = new Dispatcher(
    {
      set_range: async () => {
        events.push("new:start");
        return {
          result: safeWriteResult({ affected_range: "A2" }),
          mutation: { outcome: "applied", recovery: { state: "unavailable", reason: "none" } },
        };
      },
    },
    lane,
  );

  const oldResult = first.dispatch(writeCommand());
  await new Promise((resolve) => setImmediate(resolve));
  const newResult = second.dispatch(
    writeCommand({
      id: "request-2",
      operation_id: "op-2",
      nonce: "nonce-2",
      delivery_id: "delivery-2",
      arguments: { sheet: "S", range: "A2", operation_id: "op-2", values: [[2]] },
    }),
  );
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(events, ["old:start"]);
  releaseFirst();
  await Promise.all([oldResult, newResult]);
  assert.deepEqual(events, ["old:start", "old:end", "new:start"]);
});

test("the handler table is explicit", () => {
  const dispatcher = new Dispatcher({
    set_range: async () => ({ result: {} }),
    get_selection: async () => ({ result: {} }),
  });
  assert.deepEqual(dispatcher.tools, ["get_selection", "set_range"]);
});
