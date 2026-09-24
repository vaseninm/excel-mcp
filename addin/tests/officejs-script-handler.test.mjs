import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { validateResult } = await loadBridgeModule("src/bridge/protocol.ts");
const { Dispatcher } = await loadBridgeModule("src/bridge/dispatcher.ts");
const {
  createOfficeJsScriptHandler,
  createOfficeJsScriptPreviewHandler,
  RELAY_PENDING_CONFIRMATION_TOKEN,
} = await loadBridgeModule("src/excel/officejs-script-handler.ts");

function context(argumentsValue) {
  return {
    args: argumentsValue,
    session: "session-book",
    tool: "execute_officejs",
    requestId: "request-preview",
    nonce: "nonce-preview",
    deliveryId: "delivery-preview",
  };
}

test("every valid script gets a schema-valid workbook preview without Excel execution", async () => {
  const originalExcel = globalThis.Excel;
  let runCalls = 0;
  globalThis.Excel = {
    run: async () => {
      runCalls += 1;
    },
  };
  try {
    const handler = createOfficeJsScriptPreviewHandler();
    for (const code of [
      `return context.workbook.getSelectedRange().address;`,
      `context.workbook.worksheets.getActiveWorksheet().delete();`,
    ]) {
      const outcome = await handler(context({ code }));
      assert.deepEqual(outcome.result, {
        requires_confirmation: true,
        session: "session-book",
        scope: "workbook",
        summary: "Confirm the exact restricted Office.js script for this workbook",
        restore_supported: false,
        effects: "unknown",
        code_hash: outcome.result.code_hash,
        confirmation_token: RELAY_PENDING_CONFIRMATION_TOKEN,
      });
      assert.match(outcome.result.code_hash, /^[a-f0-9]{64}$/);
      assert.equal(
        validateResult({
          version: "1.0.0",
          id: "request-preview",
          session: "session-book",
          nonce: "nonce-preview",
          delivery_id: "delivery-preview",
          ok: true,
          result: outcome.result,
        }).valid,
        true,
      );
    }
    assert.equal(runCalls, 0);
  } finally {
    if (originalExcel === undefined) delete globalThis.Excel;
    else globalThis.Excel = originalExcel;
  }
});

test("preview validates the AST and never accepts force execution", async () => {
  const handler = createOfficeJsScriptPreviewHandler();
  await assert.rejects(
    () => handler(context({ code: `while (true) {}` })),
    (error) => error.code === "OFFICEJS_UNSUPPORTED_SYNTAX",
  );
  await assert.rejects(
    () =>
      handler(
        context({
          code: `return 1;`,
          force: true,
          operation_id: "operation-preview",
          confirmation_token: "confirm-placeholder",
        }),
      ),
    (error) => error.code === "DESTRUCTIVE_CONFIRMATION_REQUIRED",
  );
});

test("confirmed handler executes only the exact operation-shaped request", async () => {
  const calls = [];
  const handler = createOfficeJsScriptHandler(async (code) => {
    calls.push(code);
    return { result: { value: 7 }, result_bytes: 11 };
  });
  const confirmedContext = {
    ...context({
      code: `return 7;`,
      force: true,
      operation_id: "operation-confirmed",
      confirmation_token: "confirm-v1.placeholder",
    }),
    operationId: "operation-confirmed",
  };
  const outcome = await handler(confirmedContext);
  assert.deepEqual(calls, [`return 7;`]);
  assert.deepEqual(outcome, {
    result: {
      success: true,
      scope: "workbook",
      summary: "Executed the confirmed restricted Office.js script",
      restore_supported: false,
      script_result: { value: 7 },
      result_bytes: 11,
    },
    mutation: {
      outcome: "applied",
      recovery: { state: "unavailable", reason: "recovery_not_supported" },
    },
  });
  assert.equal(
    validateResult({
      version: "1.0.0",
      id: confirmedContext.requestId,
      session: confirmedContext.session,
      nonce: confirmedContext.nonce,
      delivery_id: confirmedContext.deliveryId,
      operation_id: confirmedContext.operationId,
      ok: true,
      result: outcome.result,
      execution_state: "succeeded",
      mutation_outcome: outcome.mutation.outcome,
      recovery: outcome.mutation.recovery,
      retry_safe: false,
    }).valid,
    true,
  );
});

test("confirmed handler rejects missing or mismatched relay confirmation fields", async () => {
  let calls = 0;
  const handler = createOfficeJsScriptHandler(async () => {
    calls += 1;
    return { result: null, result_bytes: 4 };
  });
  for (const args of [
    { code: `return 1;`, force: true, operation_id: "operation-a" },
    {
      code: `return 1;`,
      force: true,
      operation_id: "operation-other",
      confirmation_token: "confirm-v1.placeholder",
    },
  ]) {
    await assert.rejects(
      () => handler({ ...context(args), operationId: "operation-a" }),
      (error) => error.code === "DESTRUCTIVE_CONFIRMATION_REQUIRED",
    );
  }
  assert.equal(calls, 0);
});

test("full handler keeps destructive code in preview until force is confirmed", async () => {
  let calls = 0;
  const handler = createOfficeJsScriptHandler(async () => {
    calls += 1;
    return { result: null, result_bytes: 4 };
  });
  const outcome = await handler(
    context({ code: `context.workbook.worksheets.getActiveWorksheet().delete();` }),
  );
  assert.equal(outcome.result.requires_confirmation, true);
  assert.equal(outcome.result.effects, "unknown");
  assert.equal(calls, 0);
});

test("confirmation never bypasses parser and sandbox checks", async () => {
  const originalExcel = globalThis.Excel;
  let runCalls = 0;
  globalThis.Excel = {
    run: async (batch) => {
      runCalls += 1;
      return batch({ workbook: {}, sync: async () => undefined });
    },
  };
  try {
    const handler = createOfficeJsScriptHandler();
    await assert.rejects(
      () =>
        handler({
          ...context({
            code: `return globalThis;`,
            force: true,
            operation_id: "operation-sandbox",
            confirmation_token: "confirm-v1.placeholder",
          }),
          operationId: "operation-sandbox",
        }),
      (error) => error.code === "OFFICEJS_POLICY_VIOLATION",
    );
    assert.equal(runCalls, 1);
  } finally {
    if (originalExcel === undefined) delete globalThis.Excel;
    else globalThis.Excel = originalExcel;
  }
});

test("dispatcher holds the workbook queue until confirmed Office.js execution settles", async () => {
  const calls = [];
  let releaseFirst;
  const firstGate = new Promise((resolve) => {
    releaseFirst = resolve;
  });
  const handler = createOfficeJsScriptHandler(async (code) => {
    calls.push(`start:${code}`);
    if (code === "return 1;") await firstGate;
    calls.push(`end:${code}`);
    return { result: Number(code.at(-2)), result_bytes: 1 };
  });
  const dispatcher = new Dispatcher({ execute_officejs: handler });
  const command = (id, operationId, code) => ({
    version: "1.0.0",
    id,
    session: "session-book",
    tool: "execute_officejs",
    arguments: {
      code,
      force: true,
      operation_id: operationId,
      confirmation_token: "confirm-v1.placeholder",
    },
    nonce: `nonce-${id}`,
    delivery_id: `delivery-${id}`,
    operation_id: operationId,
  });

  const first = dispatcher.dispatch(command("request-1", "operation-1", "return 1;"));
  const second = dispatcher.dispatch(command("request-2", "operation-2", "return 2;"));
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(calls, ["start:return 1;"]);

  releaseFirst();
  const [firstResult, secondResult] = await Promise.all([first, second]);
  assert.equal(firstResult.ok, true);
  assert.equal(secondResult.ok, true);
  assert.deepEqual(calls, ["start:return 1;", "end:return 1;", "start:return 2;", "end:return 2;"]);
});

test("script handler is available only behind the explicit integration gate", async () => {
  const taskpaneSource = await readFile(
    new URL("../src/taskpane/main.ts", import.meta.url),
    "utf8",
  );
  assert.match(
    taskpaneSource,
    /VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS === "1"[\s\S]*execute_officejs:[\s\S]*createOfficeJsScriptHandler/,
  );
});
