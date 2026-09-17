import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { LegacyOfficeJsCharacterizationAdapter } = await loadBridgeModule(
  "src/excel/officejs-characterization.ts",
);

function harness({ runtimeResult, runtimeError, syncError } = {}) {
  const events = [];
  const context = {
    async sync() {
      events.push("sync");
      if (syncError) throw syncError;
    },
  };
  const excelApi = { marker: "fake-excel-api" };
  const runtimeCalls = [];
  const adapter = new LegacyOfficeJsCharacterizationAdapter({
    excelApi,
    async run(batch) {
      events.push("run");
      return batch(context);
    },
    async runtime(code, receivedExcel, receivedContext) {
      events.push("runtime");
      runtimeCalls.push({ code, excelApi: receivedExcel, context: receivedContext });
      if (runtimeError) throw runtimeError;
      return runtimeResult;
    },
  });
  return { adapter, context, events, excelApi, runtimeCalls };
}

test("legacy characterization preserves exact code, Excel.run ordering and JSON cloning", async () => {
  const source = { values: [1, undefined, { nested: true }] };
  const { adapter, context, events, excelApi, runtimeCalls } = harness({ runtimeResult: source });

  const result = await adapter.executeOfficeJs("return context.workbook.name;");

  assert.deepEqual(events, ["run", "runtime", "sync"]);
  assert.deepEqual(runtimeCalls, [{ code: "return context.workbook.name;", excelApi, context }]);
  assert.deepEqual(result, { values: [1, null, { nested: true }] });
  assert.notEqual(result, source);
});

test("legacy characterization keeps nullish success fallback without changing falsy results", async () => {
  for (const [runtimeResult, expected] of [
    [undefined, { success: true }],
    [null, { success: true }],
    [false, false],
    [0, 0],
    ["", ""],
  ]) {
    const { adapter } = harness({ runtimeResult });
    assert.deepEqual(await adapter.executeOfficeJs("return value;"), expected);
  }
});

test("legacy characterization propagates runtime and sync errors at donor boundaries", async () => {
  const runtimeFailure = new Error("runtime failed");
  const runtimeHarness = harness({ runtimeError: runtimeFailure });
  await assert.rejects(
    () => runtimeHarness.adapter.executeOfficeJs("throw error;"),
    runtimeFailure,
  );
  assert.deepEqual(runtimeHarness.events, ["run", "runtime"]);

  const syncFailure = new Error("sync failed");
  const syncHarness = harness({ runtimeResult: { queued: true }, syncError: syncFailure });
  await assert.rejects(() => syncHarness.adapter.executeOfficeJs("return queued;"), syncFailure);
  assert.deepEqual(syncHarness.events, ["run", "runtime", "sync"]);
});

test("legacy characterization syncs before rejecting a non-serializable result", async () => {
  const cyclic = {};
  cyclic.self = cyclic;
  const { adapter, events } = harness({ runtimeResult: cyclic });

  await assert.rejects(() => adapter.executeOfficeJs("return cyclic;"), TypeError);
  assert.deepEqual(events, ["run", "runtime", "sync"]);
});

test("characterization baseline contains no native evaluator and is not published", async () => {
  const moduleSource = await readFile(
    new URL("../src/excel/officejs-characterization.ts", import.meta.url),
    "utf8",
  );
  const taskpaneSource = await readFile(
    new URL("../src/taskpane/main.ts", import.meta.url),
    "utf8",
  );

  assert.doesNotMatch(moduleSource, /\beval\s*\(/);
  assert.doesNotMatch(moduleSource, /\b(?:new\s+)?Function\s*\(/);
  assert.doesNotMatch(taskpaneSource, /officejs-characterization|execute_officejs/i);
});
