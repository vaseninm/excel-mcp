import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const {
  DEFAULT_OFFICEJS_SCRIPT_RESULT_BYTE_LIMIT,
  OFFICEJS_SCRIPT_SYNC_PLAN,
  OfficeJsScriptBudget,
  executeRestrictedOfficeJs,
} = await loadBridgeModule("src/excel/officejs-script.ts");

function fakeExecution(options = {}) {
  const events = [];
  let values = [[1]];
  const range = {
    address: "Sheet1!A1",
    rowCount: 1,
    columnCount: 1,
    isNullObject: false,
    formulas: [[1]],
    numberFormat: [["General"]],
    text: [["1"]],
    get values() {
      return values;
    },
    set values(next) {
      events.push(["range.values", next]);
      values = next;
      options.onValuesSet?.();
    },
    load(selection) {
      events.push(["range.load", selection]);
      return this;
    },
  };
  const workbook = {
    worksheets: {},
    getSelectedRange() {
      events.push(["workbook.getSelectedRange"]);
      if (options.getRangeError) throw options.getRangeError;
      return range;
    },
  };
  const context = {
    workbook,
    async sync() {
      events.push(["context.sync"]);
      await options.onSync?.();
      if (options.syncError) throw options.syncError;
    },
  };
  let runCalls = 0;
  const run = async (batch) => {
    runCalls += 1;
    if (options.runError) throw options.runError;
    return batch(context);
  };
  return { context, events, range, run, runCalls: () => runCalls };
}

function assertExecutionError(error, expected) {
  assert.equal(error?.name, "OfficeJsScriptExecutionError");
  assert.equal(error?.code, expected.code);
  assert.equal(error?.phase, expected.phase);
  assert.equal(error?.mutationOutcome, expected.mutationOutcome);
  if (expected.message) assert.match(String(error?.message), expected.message);
  if (expected.officeCode) assert.equal(error?.officeCode, expected.officeCode);
  return true;
}

test("executor parses before Excel.run and publishes its explicit sync plan", async () => {
  const fake = fakeExecution();
  await assert.rejects(
    () => executeRestrictedOfficeJs("while (true) {}", { run: fake.run }),
    (error) =>
      assertExecutionError(error, {
        code: "OFFICEJS_UNSUPPORTED_SYNTAX",
        phase: "parse",
        mutationOutcome: "not_applied",
        message: /WhileStatement/,
      }),
  );
  assert.equal(fake.runCalls(), 0);
  assert.equal(OFFICEJS_SCRIPT_SYNC_PLAN.parseBeforeExcelRun, true);
  assert.match(OFFICEJS_SCRIPT_SYNC_PLAN.finalSync, /successful interpretation/);
  assert.match(OFFICEJS_SCRIPT_SYNC_PLAN.errorSync, /No executor sync/);
});

test("successful execution stays in one Excel.run and performs one final sync", async () => {
  const fake = fakeExecution();
  const output = await executeRestrictedOfficeJs(
    `
      const range = context.workbook.getSelectedRange();
      range.values = [[42]];
      return { address: range.address, value: range.values[0][0] };
    `,
    { run: fake.run },
  );

  assert.deepEqual(JSON.parse(JSON.stringify(output.result)), {
    address: "Sheet1!A1",
    value: 42,
  });
  assert.equal(output.result_bytes, Buffer.byteLength(JSON.stringify(output.result)));
  assert.equal(fake.runCalls(), 1);
  assert.deepEqual(fake.events, [
    ["workbook.getSelectedRange"],
    ["range.values", [[42]]],
    ["context.sync"],
  ]);
});

test("an explicit script sync is followed by the documented final success sync", async () => {
  const fake = fakeExecution();
  const output = await executeRestrictedOfficeJs(
    `
      const range = context.workbook.getSelectedRange();
      range.values = [[7]];
      await context.sync();
      return range.values;
    `,
    { run: fake.run },
  );
  assert.deepEqual(output.result, [[7]]);
  assert.deepEqual(fake.events, [
    ["workbook.getSelectedRange"],
    ["range.values", [[7]]],
    ["context.sync"],
    ["context.sync"],
  ]);
});

test("interpreter failure never triggers the executor final sync", async () => {
  const fake = fakeExecution();
  await assert.rejects(
    () =>
      executeRestrictedOfficeJs(
        `
          const range = context.workbook.getSelectedRange();
          range.values = [[9]];
          return unavailableGlobal;
        `,
        { run: fake.run },
      ),
    (error) =>
      assertExecutionError(error, {
        code: "OFFICEJS_POLICY_VIOLATION",
        phase: "execute",
        mutationOutcome: "unknown",
        message: /Global 'unavailableGlobal' is not available/,
      }),
  );
  assert.deepEqual(fake.events, [["workbook.getSelectedRange"], ["range.values", [[9]]]]);
});

test("deadline after a pending write stops before any hidden final sync", async () => {
  let now = 0;
  const fake = fakeExecution({
    onValuesSet() {
      now = 11;
    },
  });
  const budget = new OfficeJsScriptBudget({
    now: () => now,
    limits: { deadlineMs: 10 },
  });

  await assert.rejects(
    () =>
      executeRestrictedOfficeJs(
        `
          const range = context.workbook.getSelectedRange();
          range.values = [[9]];
          return 1;
        `,
        { run: fake.run, budget },
      ),
    (error) =>
      assertExecutionError(error, {
        code: "SCRIPT_BUDGET_EXCEEDED",
        phase: "execute",
        mutationOutcome: "unknown",
        message: /deadline budget/,
      }),
  );
  assert.deepEqual(fake.events, [["workbook.getSelectedRange"], ["range.values", [[9]]]]);
});

test("plain JSON serialization is bounded and undefined becomes null", async () => {
  const empty = fakeExecution();
  const emptyOutput = await executeRestrictedOfficeJs("let value; return value;", {
    run: empty.run,
  });
  assert.deepEqual(emptyOutput, { result: null, result_bytes: 4 });

  const oversized = fakeExecution();
  await assert.rejects(
    () =>
      executeRestrictedOfficeJs(`return "12345";`, {
        run: oversized.run,
        resultByteLimit: 6,
      }),
    (error) =>
      assertExecutionError(error, {
        code: "SCRIPT_BUDGET_EXCEEDED",
        phase: "serialize",
        mutationOutcome: "applied",
        message: /7 bytes.*6-byte limit/,
      }),
  );
  assert.deepEqual(oversized.events, [["context.sync"]]);
  assert.equal(DEFAULT_OFFICEJS_SCRIPT_RESULT_BYTE_LIMIT, 1024 * 1024);
});

test("host handles and cyclic local values are refused after the final sync", async () => {
  for (const source of [
    `return context.workbook.getSelectedRange();`,
    `const value = [null]; value[0] = value; return value;`,
  ]) {
    const fake = fakeExecution();
    await assert.rejects(
      () => executeRestrictedOfficeJs(source, { run: fake.run }),
      (error) =>
        assertExecutionError(error, {
          code: "OFFICEJS_POLICY_VIOLATION",
          phase: "serialize",
          mutationOutcome: "applied",
          message: /host handles|Cyclic script data/,
        }),
    );
    assert.equal(fake.events.at(-1)?.[0], "context.sync");
  }
});

test("browser, network, storage, Node and Office globals remain unavailable end to end", async () => {
  const globals = [
    "globalThis",
    "window",
    "document",
    "navigator",
    "location",
    "fetch",
    "XMLHttpRequest",
    "WebSocket",
    "localStorage",
    "sessionStorage",
    "indexedDB",
    "process",
    "require",
    "Office",
    "OfficeRuntime",
  ];
  for (const name of globals) {
    const fake = fakeExecution();
    await assert.rejects(
      () => executeRestrictedOfficeJs(`return ${name};`, { run: fake.run }),
      (error) =>
        assertExecutionError(error, {
          code: "OFFICEJS_POLICY_VIOLATION",
          phase: "execute",
          mutationOutcome: "unknown",
          message: new RegExp(`Global '${name}' is not available`),
        }),
      name,
    );
    assert.equal(fake.runCalls(), 1);
    assert.deepEqual(fake.events, []);
  }
});

test("Office.js and runner failures are normalized without invoking error getters", async () => {
  const officeError = new Error("native Office failure");
  officeError.code = "InvalidArgument";
  const hostFailure = fakeExecution({ getRangeError: officeError });
  await assert.rejects(
    () =>
      executeRestrictedOfficeJs(`context.workbook.getSelectedRange(); return null;`, {
        run: hostFailure.run,
      }),
    (error) =>
      assertExecutionError(error, {
        code: "OFFICEJS_ERROR",
        phase: "execute",
        mutationOutcome: "unknown",
        message: /native Office failure/,
        officeCode: "InvalidArgument",
      }),
  );

  const runnerError = new Error("Excel.run unavailable");
  runnerError.code = "HostNotReady";
  const runFailure = fakeExecution({ runError: runnerError });
  await assert.rejects(
    () => executeRestrictedOfficeJs("return null;", { run: runFailure.run }),
    (error) =>
      assertExecutionError(error, {
        code: "OFFICEJS_ERROR",
        phase: "execute",
        mutationOutcome: "unknown",
        message: /Excel\.run unavailable/,
        officeCode: "HostNotReady",
      }),
  );

  const getterError = Object.create(Error.prototype);
  Object.defineProperties(getterError, {
    message: {
      get() {
        throw new Error("message getter must not run");
      },
    },
    code: {
      get() {
        throw new Error("code getter must not run");
      },
    },
  });
  const getterFailure = fakeExecution({ runError: getterError });
  await assert.rejects(
    () => executeRestrictedOfficeJs("return null;", { run: getterFailure.run }),
    (error) =>
      assertExecutionError(error, {
        code: "OFFICEJS_ERROR",
        phase: "execute",
        mutationOutcome: "unknown",
        message: /Office\.js script execution failed/,
      }),
  );
});

test("final sync failures are normalized with an unknown mutation outcome", async () => {
  const syncError = new Error("sync failed");
  syncError.code = "GeneralException";
  const fake = fakeExecution({ syncError });
  await assert.rejects(
    () => executeRestrictedOfficeJs("return 1;", { run: fake.run }),
    (error) =>
      assertExecutionError(error, {
        code: "OFFICEJS_ERROR",
        phase: "final_sync",
        mutationOutcome: "unknown",
        message: /sync failed/,
        officeCode: "GeneralException",
      }),
  );
  assert.deepEqual(fake.events, [["context.sync"]]);
});

test("deadline reached during final sync is reported as an unknown outcome", async () => {
  let now = 0;
  const fake = fakeExecution({
    onSync() {
      now = 11;
    },
  });
  const budget = new OfficeJsScriptBudget({
    now: () => now,
    limits: { deadlineMs: 10 },
  });

  await assert.rejects(
    () => executeRestrictedOfficeJs("return 1;", { run: fake.run, budget }),
    (error) =>
      assertExecutionError(error, {
        code: "SCRIPT_BUDGET_EXCEEDED",
        phase: "final_sync",
        mutationOutcome: "unknown",
        message: /deadline budget/,
      }),
  );
  assert.deepEqual(fake.events, [["context.sync"]]);
});

test("executor remains detached from the dispatcher module", async () => {
  const taskpaneSource = await readFile(
    new URL("../src/taskpane/main.ts", import.meta.url),
    "utf8",
  );
  const dispatcherSource = await readFile(
    new URL("../src/bridge/dispatcher.ts", import.meta.url),
    "utf8",
  );
  assert.doesNotMatch(taskpaneSource, /officejs-script-executor|executeRestrictedOfficeJs/);
  assert.match(taskpaneSource, /VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS === "1"/);
  assert.doesNotMatch(dispatcherSource, /officejs-script-executor|executeRestrictedOfficeJs/);
});
