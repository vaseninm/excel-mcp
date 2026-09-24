import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const {
  SCRIPT_UNDEFINED,
  OFFICEJS_SCRIPT_BUDGETS,
  OfficeJsScriptBudget,
  SUPPORTED_OFFICEJS_SCRIPT_NODES,
  ScriptArrayValue,
  ScriptRecordValue,
  executeOfficeJsScript,
  parseOfficeJsScript,
  scriptValueToPlain,
} = await loadBridgeModule("src/excel/officejs-script.ts");

function plain(value) {
  const converted = scriptValueToPlain(value);
  return converted === undefined ? undefined : JSON.parse(JSON.stringify(converted));
}

function assertScriptError(error, code, message) {
  assert.equal(error?.code, code);
  assert.match(String(error?.message), message);
  assert.equal(Number.isInteger(error?.offset), true);
  return true;
}

test("interpreter executes typed locals, blocks, assignments, conditionals and for-of", async () => {
  const result = await executeOfficeJsScript(`
    const rows = [1, 2, 3, 4];
    let total = 0;
    for (const value of rows) {
      if (value >= 3) {
        total += value;
      }
    }
    const output = { total: total, label: "before", count: rows.length };
    output.label = "after";
    return output;
  `);

  assert.deepEqual(plain(result), { total: 7, label: "after", count: 4 });
});

test("published source and AST budgets fail before recursive validation", () => {
  assert.throws(
    () => parseOfficeJsScript(" ".repeat(OFFICEJS_SCRIPT_BUDGETS.sourceBytes + 1)),
    (error) => assertScriptError(error, "SCRIPT_BUDGET_EXCEEDED", /source/i),
  );
  const tooManyNodes = `let value = 0;${"value = 1;".repeat(3_500)}`;
  assert.throws(
    () => parseOfficeJsScript(tooManyNodes),
    (error) => assertScriptError(error, "SCRIPT_BUDGET_EXCEEDED", /AST node/i),
  );
  const tooDeep = `return ${"[".repeat(70)}0${"]".repeat(70)};`;
  assert.throws(
    () => parseOfficeJsScript(tooDeep),
    (error) => assertScriptError(error, "SCRIPT_BUDGET_EXCEEDED", /AST depth/i),
  );
});

test("runtime budgets yield, stop iterations, host calls, cells, local data and late awaits", async () => {
  let yields = 0;
  await assert.rejects(
    () =>
      executeOfficeJsScript("let total = 0; total += 1; total += 1; return total;", {
        budget: new OfficeJsScriptBudget({
          limits: { steps: 8, yieldEverySteps: 2 },
          yieldNow: async () => {
            yields += 1;
          },
        }),
      }),
    (error) => assertScriptError(error, "SCRIPT_BUDGET_EXCEEDED", /step/i),
  );
  assert.equal(yields > 0, true);

  await assert.rejects(
    () =>
      executeOfficeJsScript("for (const value of [1, 2, 3]) { let copy = value; }", {
        budget: new OfficeJsScriptBudget({ limits: { iterations: 2 } }),
      }),
    (error) => assertScriptError(error, "SCRIPT_BUDGET_EXCEEDED", /iteration/i),
  );

  const sheet = Object.freeze({ kind: "host", type: "worksheet", id: "sheet-1" });
  let prepared = 0;
  const host = {
    isHandle: (value) => value === sheet,
    get: () => SCRIPT_UNDEFINED,
    set: () => {},
    prepareCall: () => {
      prepared += 1;
      return { kind: "value", invoke: () => SCRIPT_UNDEFINED };
    },
  };
  await assert.rejects(
    () =>
      executeOfficeJsScript("sheet.first(); sheet.second();", {
        bindings: { sheet },
        host,
        budget: new OfficeJsScriptBudget({ limits: { hostCalls: 1 } }),
      }),
    (error) => assertScriptError(error, "SCRIPT_BUDGET_EXCEEDED", /host call/i),
  );
  assert.equal(prepared, 1);

  prepared = 0;
  await assert.rejects(
    () =>
      executeOfficeJsScript('sheet.getRange("A1:Z500");', {
        bindings: { sheet },
        host,
      }),
    (error) => assertScriptError(error, "SCRIPT_BUDGET_EXCEEDED", /cell/i),
  );
  assert.equal(prepared, 0);

  await assert.rejects(
    () =>
      executeOfficeJsScript('return "0123456789" + "abcdefghij";', {
        budget: new OfficeJsScriptBudget({ limits: { localDataBytes: 30 } }),
      }),
    (error) => assertScriptError(error, "SCRIPT_BUDGET_EXCEEDED", /local data/i),
  );

  let now = 0;
  let lateCalls = 0;
  const contextHandle = Object.freeze({ kind: "host", type: "context", id: "context-1" });
  const lateHost = {
    isHandle: (value) => value === contextHandle,
    get: () => SCRIPT_UNDEFINED,
    set: () => {},
    prepareCall: (_handle, property) => ({
      kind: "awaitable",
      async invoke() {
        lateCalls += 1;
        if (property === "first") now = 11;
        return SCRIPT_UNDEFINED;
      },
    }),
  };
  await assert.rejects(
    () =>
      executeOfficeJsScript("await context.first(); await context.second();", {
        bindings: { context: contextHandle },
        host: lateHost,
        budget: new OfficeJsScriptBudget({ now: () => now, limits: { deadlineMs: 10 } }),
      }),
    (error) => assertScriptError(error, "SCRIPT_BUDGET_EXCEEDED", /deadline/i),
  );
  assert.equal(lateCalls, 1);
});

test("interpreter keeps records prototype-free and supports safe computed local access", async () => {
  const result = await executeOfficeJsScript(`
    const key = "answer";
    const record = { answer: 40 };
    record[key] += 2;
    return { value: record[key], missing: record.unknown ?? null };
  `);

  assert.equal(result instanceof ScriptRecordValue, true);
  assert.equal(Object.getPrototypeOf(scriptValueToPlain(result)), null);
  assert.deepEqual(plain(result), { value: 42, missing: null });
});

test("interpreter has explicit lexical scope and const semantics", async () => {
  const result = await executeOfficeJsScript(`
    let value = 1;
    {
      const value = 5;
      if (value === 5 && true) {
        return value;
      }
    }
    return value;
  `);
  assert.equal(result, 5);

  await assert.rejects(
    () => executeOfficeJsScript("const value = 1; value = 2; return value;"),
    (error) => assertScriptError(error, "OFFICEJS_ERROR", /Cannot assign to const/),
  );
});

test("AST whitelist rejects functions, unbounded loops, regex, constructors and coercive operators", () => {
  const unsupported = [
    ["var x = 1;", /Only const and let/],
    ["while (true) {}", /WhileStatement/],
    ["for (;;) {}", /ForStatement/],
    ["do {} while (true);", /DoWhileStatement/],
    ["function f() {}", /FunctionDeclaration/],
    ["const f = () => 1;", /ArrowFunctionExpression/],
    ["class Example {}", /ClassDeclaration/],
    ["return new Date();", /NewExpression/],
    ["return /unsafe/;", /Regex and bigint/],
    ["return `template`;", /TemplateLiteral/],
    ['return 1 == "1";', /operator '=='/i],
  ];
  for (const [source, message] of unsupported) {
    assert.throws(
      () => parseOfficeJsScript(source),
      (error) => assertScriptError(error, "OFFICEJS_UNSUPPORTED_SYNTAX", message),
      source,
    );
  }
});

test("only declared bindings exist; browser, Node and dynamic evaluators are unavailable", async () => {
  for (const name of ["globalThis", "window", "document", "process", "require", "Function"]) {
    await assert.rejects(
      () => executeOfficeJsScript(`return ${name};`),
      (error) => assertScriptError(error, "OFFICEJS_POLICY_VIOLATION", /is not available/),
      name,
    );
  }
  assert.throws(
    () => parseOfficeJsScript('eval("1 + 1");'),
    (error) => assertScriptError(error, "OFFICEJS_UNSUPPORTED_SYNTAX", /member calls/),
  );
});

test("forbidden properties are rejected after computed-key evaluation", async () => {
  await assert.rejects(
    () =>
      executeOfficeJsScript(`
        const record = { safe: 1 };
        const prefix = "con";
        const key = prefix + "structor";
        return record[key];
      `),
    (error) => assertScriptError(error, "OFFICEJS_POLICY_VIOLATION", /constructor.*forbidden/),
  );
  for (const property of ["prototype", "__proto__"]) {
    await assert.rejects(
      () => executeOfficeJsScript(`const value = {}; return value["${property}"];`),
      (error) => assertScriptError(error, "OFFICEJS_POLICY_VIOLATION", /forbidden/),
    );
  }

  const contextHandle = Object.freeze({ kind: "host", type: "context", id: "context-returned" });
  const returnedHandle = Object.freeze({ kind: "host", type: "range", id: "range-returned" });
  let forbiddenGetCalls = 0;
  const host = {
    isHandle: (value) => value === contextHandle || value === returnedHandle,
    get: () => {
      forbiddenGetCalls += 1;
      return SCRIPT_UNDEFINED;
    },
    set: () => {},
    prepareCall: () => ({ kind: "value", invoke: () => returnedHandle }),
  };
  await assert.rejects(
    () =>
      executeOfficeJsScript(
        'const value = context.getRange(); const key = "con" + "structor"; return value[key];',
        { bindings: { context: contextHandle }, host },
      ),
    (error) => assertScriptError(error, "OFFICEJS_POLICY_VIOLATION", /constructor.*forbidden/),
  );
  assert.equal(forbiddenGetCalls, 0);
});

test("typed host runtime receives only opaque handles, properties and script values", async () => {
  const contextHandle = Object.freeze({ kind: "host", type: "context", id: "context-1" });
  const workbookHandle = Object.freeze({ kind: "host", type: "workbook", id: "workbook-1" });
  let title = "Original";
  const events = [];
  const host = {
    isHandle(value) {
      return value === contextHandle || value === workbookHandle;
    },
    get(handle, property) {
      events.push(["get", handle.type, property]);
      if (handle === contextHandle && property === "workbook") return workbookHandle;
      if (handle === workbookHandle && property === "title") return title;
      throw new Error(`unexpected get ${handle.type}.${property}`);
    },
    set(handle, property, value) {
      events.push(["set", handle.type, property, value]);
      if (handle === workbookHandle && property === "title" && typeof value === "string") {
        title = value;
        return;
      }
      throw new Error(`unexpected set ${handle.type}.${property}`);
    },
    prepareCall(handle, property, args) {
      events.push(["prepare", handle.type, property, args]);
      if (handle === workbookHandle && property === "read") {
        return {
          kind: "value",
          invoke() {
            events.push(["call", handle.type, property, args]);
            return `read:${args[0]}`;
          },
        };
      }
      if (handle === contextHandle && property === "sync") {
        return {
          kind: "awaitable",
          async invoke() {
            events.push(["call", handle.type, property, args]);
            return new ScriptRecordValue([["synced", true]]);
          },
        };
      }
      throw new Error(`unexpected prepare ${handle.type}.${property}`);
    },
  };

  const result = await executeOfficeJsScript(
    `
      const workbook = context.workbook;
      const value = workbook.read("A1");
      const syncResult = await context.sync();
      workbook.title = "Updated";
      return { value: value, title: workbook.title, synced: syncResult.synced };
    `,
    { bindings: { context: contextHandle }, host },
  );

  assert.deepEqual(plain(result), { value: "read:A1", title: "Updated", synced: true });
  assert.deepEqual(events, [
    ["get", "context", "workbook"],
    ["prepare", "workbook", "read", ["A1"]],
    ["call", "workbook", "read", ["A1"]],
    ["prepare", "context", "sync", []],
    ["call", "context", "sync", []],
    ["set", "workbook", "title", "Updated"],
    ["get", "workbook", "title"],
  ]);
});

test("await is limited to host calls and async host calls require explicit await", async () => {
  assert.throws(
    () => parseOfficeJsScript("const value = 1; return await value;"),
    (error) => assertScriptError(error, "OFFICEJS_UNSUPPORTED_SYNTAX", /host call/),
  );

  const handle = Object.freeze({ kind: "host", type: "context", id: "context-1" });
  let invoked = false;
  const host = {
    isHandle: (value) => value === handle,
    get: () => SCRIPT_UNDEFINED,
    set: () => {},
    prepareCall: () => ({
      kind: "awaitable",
      async invoke() {
        invoked = true;
        return true;
      },
    }),
  };
  await assert.rejects(
    () =>
      executeOfficeJsScript("context.sync(); return true;", {
        bindings: { context: handle },
        host,
      }),
    (error) => assertScriptError(error, "OFFICEJS_UNSUPPORTED_SYNTAX", /must be awaited/),
  );
  assert.equal(invoked, false);
});

test("arrays are own data only and cannot expose prototype methods or create holes", async () => {
  const result = await executeOfficeJsScript(`
    const values = [1, 2];
    values[1] = 5;
    return values;
  `);
  assert.equal(result instanceof ScriptArrayValue, true);
  assert.deepEqual(plain(result), [1, 5]);

  await assert.rejects(
    () => executeOfficeJsScript("const values = [1]; return values.map;"),
    (error) => assertScriptError(error, "OFFICEJS_POLICY_VIOLATION", /not allowed/),
  );
  await assert.rejects(
    () => executeOfficeJsScript("const values = [1]; values[3] = 4; return values;"),
    (error) => assertScriptError(error, "OFFICEJS_ERROR", /cannot create holes/),
  );
});

test("host handles cannot leave the typed interpreter as plain JSON", () => {
  const handle = Object.freeze({ kind: "host", type: "range", id: "range-1" });
  assert.throws(() => scriptValueToPlain(handle), /cannot be serialized/);

  const cyclic = new ScriptRecordValue();
  cyclic.fields.set("self", cyclic);
  assert.throws(() => scriptValueToPlain(cyclic), /Cyclic script data/);
  assert.throws(() => scriptValueToPlain(Number.NaN), /must be finite/);
});

test("pinned parser and explicit whitelist use only gated taskpane registration", async () => {
  assert.equal(SUPPORTED_OFFICEJS_SCRIPT_NODES.includes("WhileStatement"), false);
  assert.equal(SUPPORTED_OFFICEJS_SCRIPT_NODES.includes("FunctionExpression"), false);

  const packageJSON = JSON.parse(
    await readFile(new URL("../package.json", import.meta.url), "utf8"),
  );
  const interpreterSource = await readFile(
    new URL("../src/excel/officejs-script-interpreter.ts", import.meta.url),
    "utf8",
  );
  const taskpaneSource = await readFile(
    new URL("../src/taskpane/main.ts", import.meta.url),
    "utf8",
  );

  assert.equal(packageJSON.dependencies.acorn, "8.18.0");
  assert.doesNotMatch(interpreterSource, /\beval\s*\(/);
  assert.doesNotMatch(interpreterSource, /\b(?:new\s+)?Function\s*\(/);
  assert.match(
    taskpaneSource,
    /VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS === "1"[\s\S]*execute_officejs:[\s\S]*createOfficeJsScriptHandler/,
  );
});
