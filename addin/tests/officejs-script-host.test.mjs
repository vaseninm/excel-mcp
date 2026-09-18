import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { createOfficeJsScriptHost, executeOfficeJsScript, scriptValueToPlain } =
  await loadBridgeModule("src/excel/officejs-script.ts");

function plain(value) {
  const converted = scriptValueToPlain(value);
  return converted === undefined ? undefined : JSON.parse(JSON.stringify(converted));
}

function assertPolicyError(error, message) {
  assert.equal(error?.code, "OFFICEJS_POLICY_VIOLATION");
  assert.match(String(error?.message), message);
  return true;
}

function fakeOfficeContext() {
  const events = [];
  const range = {
    address: "Sheet1!A1:B2",
    rowCount: 2,
    columnCount: 2,
    isNullObject: false,
    values: [
      [1, 2],
      [3, 4],
    ],
    formulas: [
      [1, 2],
      [3, 4],
    ],
    numberFormat: [
      ["General", "General"],
      ["General", "General"],
    ],
    text: [
      ["1", "2"],
      ["3", "4"],
    ],
    load(selection) {
      events.push(["range.load", selection]);
      return this;
    },
    clear(applyTo) {
      events.push(["range.clear", applyTo]);
    },
    select() {
      events.push(["range.select"]);
    },
    copyFrom(source, copyType, skipBlanks, transpose) {
      events.push(["range.copyFrom", source.address, copyType, skipBlanks, transpose]);
    },
    insert(direction) {
      events.push(["range.insert", direction]);
      return this;
    },
    delete(direction) {
      events.push(["range.delete", direction]);
    },
    getOffsetRange(rows, columns) {
      events.push(["range.getOffsetRange", rows, columns]);
      return this;
    },
    getResizedRange(rows, columns) {
      events.push(["range.getResizedRange", rows, columns]);
      return this;
    },
  };
  const worksheet = {
    id: "sheet-1",
    name: "Sheet1",
    position: 0,
    visibility: "Visible",
    isNullObject: false,
    load(selection) {
      events.push(["worksheet.load", selection]);
      return this;
    },
    getRange(address) {
      events.push(["worksheet.getRange", address]);
      return range;
    },
    getUsedRangeOrNullObject(valuesOnly) {
      events.push(["worksheet.getUsedRangeOrNullObject", valuesOnly]);
      return range;
    },
    activate() {
      events.push(["worksheet.activate"]);
    },
    delete() {
      events.push(["worksheet.delete"]);
    },
    calculate(markAllDirty) {
      events.push(["worksheet.calculate", markAllDirty]);
    },
  };
  const worksheets = {
    load(selection) {
      events.push(["worksheets.load", selection]);
      return this;
    },
    getActiveWorksheet() {
      events.push(["worksheets.getActiveWorksheet"]);
      return worksheet;
    },
    getItem(name) {
      events.push(["worksheets.getItem", name]);
      return worksheet;
    },
    getItemOrNullObject(name) {
      events.push(["worksheets.getItemOrNullObject", name]);
      return worksheet;
    },
    add(name) {
      events.push(["worksheets.add", name]);
      return worksheet;
    },
    addFromBase64() {
      throw new Error("external import must never be reachable");
    },
  };
  const workbook = {
    worksheets,
    getSelectedRange() {
      events.push(["workbook.getSelectedRange"]);
      return range;
    },
    refreshAllDataConnections() {
      throw new Error("external connection must never be reachable");
    },
  };
  const context = {
    workbook,
    async sync() {
      events.push(["context.sync"]);
    },
  };
  return { context, events, range, worksheet };
}

test("Office.js host exposes opaque current-workbook handles and explicit enum data", async () => {
  const fake = fakeOfficeContext();
  const host = createOfficeJsScriptHost(fake.context);

  assert.deepEqual(Object.keys(host.bindings).sort(), ["Excel", "context"]);
  assert.deepEqual(Object.keys(host.bindings.context).sort(), ["id", "kind", "type"]);
  assert.equal(host.bindings.context.kind, "host");
  assert.equal(Object.isFrozen(host.bindings.context), true);

  const result = await executeOfficeJsScript(
    `
      const workbookKey = "work" + "book";
      const sheet = context[workbookKey].worksheets.getItem("Sheet1");
      const range = sheet.getRange("A1:B2");
      range.load(["address", "values"]);
      await context.sync();
      range.values = [[5, 6], [7, 8]];
      sheet.visibility = Excel.SheetVisibility.Hidden;
      return {
        address: range.address,
        values: range["val" + "ues"],
        visibility: sheet.visibility
      };
    `,
    host,
  );

  assert.deepEqual(plain(result), {
    address: "Sheet1!A1:B2",
    values: [
      [5, 6],
      [7, 8],
    ],
    visibility: "Hidden",
  });
  assert.deepEqual(fake.events, [
    ["worksheets.getItem", "Sheet1"],
    ["worksheet.getRange", "A1:B2"],
    ["range.load", ["address", "values"]],
    ["context.sync"],
  ]);
});

test("host aliases and computed keys still cross the same closed policy", async () => {
  const fake = fakeOfficeContext();
  const host = createOfficeJsScriptHost(fake.context);

  const result = await executeOfficeJsScript(
    `
      const sheets = context.workbook.worksheets;
      const get = "get" + "ActiveWorksheet";
      const sheet = sheets[get]();
      const range = sheet.getRange("A1:B2");
      range.copyFrom(range, Excel.RangeCopyType.Values, true, false);
      return range.address;
    `,
    host,
  );
  assert.equal(result, "Sheet1!A1:B2");
  assert.deepEqual(fake.events, [
    ["worksheets.getActiveWorksheet"],
    ["worksheet.getRange", "A1:B2"],
    ["range.copyFrom", "Sheet1!A1:B2", "Values", true, false],
  ]);
});

test("positive worksheet and range mutations stay inside the selected workbook", async () => {
  const fake = fakeOfficeContext();
  const host = createOfficeJsScriptHost(fake.context);
  const result = await executeOfficeJsScript(
    `
      const sheet = context.workbook.worksheets.add("Temporary");
      sheet.name = "Temporary 2";
      sheet.activate();
      const range = sheet.getRange("A1:B2");
      range.numberFormat = [["@", "0"], ["0.00", "General"]];
      range.select();
      range.clear(Excel.ClearApplyTo.Formats);
      sheet.delete();
      return { sheet: sheet.name, address: range.address };
    `,
    host,
  );

  assert.deepEqual(plain(result), { sheet: "Temporary 2", address: "Sheet1!A1:B2" });
  assert.deepEqual(fake.events, [
    ["worksheets.add", "Temporary"],
    ["worksheet.activate"],
    ["worksheet.getRange", "A1:B2"],
    ["range.select"],
    ["range.clear", "Formats"],
    ["worksheet.delete"],
  ]);
});

test("formula injection and explicit recalculation are absent from the host policy", async () => {
  const fake = fakeOfficeContext();
  const host = createOfficeJsScriptHost(fake.context);
  const rangeResult = await executeOfficeJsScript(
    `
      const range = context.workbook.getSelectedRange();
      range.values = [
        ['=WEBSERVICE("https://example.invalid")'],
        ["+1"],
        ["-1"],
        ["'literal"]
      ];
      return range.values;
    `,
    host,
  );
  assert.deepEqual(plain(rangeResult), [
    [`'=WEBSERVICE("https://example.invalid")`],
    ["'+1"],
    ["'-1"],
    ["''literal"],
  ]);

  for (const [source, message] of [
    [
      `const range = context.workbook.getSelectedRange(); range.formulas = [['=WEBSERVICE("https://example.invalid")']];`,
      /Writing 'range\.formulas' is not allowed/,
    ],
    [
      `context.workbook.worksheets.getActiveWorksheet().calculate(true);`,
      /Calling 'worksheet\.calculate' is not allowed/,
    ],
  ]) {
    const attempt = fakeOfficeContext();
    await assert.rejects(
      () => executeOfficeJsScript(source, createOfficeJsScriptHost(attempt.context)),
      (error) => assertPolicyError(error, message),
    );
    assert.equal(
      attempt.events.some(([event]) => event === "worksheet.calculate"),
      false,
    );
  }
});

test("unknown properties, native function extraction and external effects are denied", async () => {
  const blocked = [
    [
      `context.workbook.worksheets.addFromBase64("payload");`,
      /Calling 'worksheet_collection\.addFromBase64' is not allowed/,
    ],
    [
      `context.workbook.refreshAllDataConnections();`,
      /Calling 'workbook\.refreshAllDataConnections' is not allowed/,
    ],
    [`return context.workbook.application;`, /Reading 'workbook\.application' is not allowed/],
    [`return context.sync;`, /Reading 'request_context\.sync' is not allowed/],
    [`context.sync.call();`, /Reading 'request_context\.sync' is not allowed/],
    [`Excel.run();`, /Value is not an allowed host handle/],
  ];

  for (const [source, message] of blocked) {
    const fake = fakeOfficeContext();
    const host = createOfficeJsScriptHost(fake.context);
    await assert.rejects(
      () => executeOfficeJsScript(source, host),
      (error) => assertPolicyError(error, message),
    );
    assert.equal(
      fake.events.some(([event]) =>
        ["range.clear", "range.copyFrom", "range.delete", "range.insert"].includes(event),
      ),
      false,
    );
  }
});

test("forbidden names and forged records cannot cross the handle boundary", async () => {
  const attempts = [
    `const key = "con" + "structor"; return context[key];`,
    `const key = "proto" + "type"; return context[key];`,
    `const fake = { kind: "host", type: "range", id: "officejs-1" }; fake.load("values");`,
    `const range = context.workbook.getSelectedRange(); const key = "con" + "structor"; return range[key];`,
    `const values = context.workbook.getSelectedRange().values; const key = "__" + "proto__"; return values[key];`,
  ];
  for (const source of attempts) {
    const fake = fakeOfficeContext();
    const host = createOfficeJsScriptHost(fake.context);
    await assert.rejects(
      () => executeOfficeJsScript(source, host),
      (error) => assertPolicyError(error, /forbidden|allowed host handle/),
    );
    assert.equal(
      fake.events.some(([event]) =>
        ["range.clear", "range.copyFrom", "range.delete", "range.insert"].includes(event),
      ),
      false,
    );
  }
});

test("method arguments and load selections are validated before host effects", async () => {
  const blocked = [
    [`context.workbook.worksheets.getItem({ name: "Sheet1" });`, /must be a string/],
    [
      `const range = context.workbook.getSelectedRange(); range.load("format");`,
      /cannot load 'format'/,
    ],
    [
      `const range = context.workbook.getSelectedRange(); range.values = [[{ value: 1 }]];`,
      /must be a scalar/,
    ],
    [
      `const range = context.workbook.getSelectedRange(); range.clear("Everything");`,
      /not an allowed enum value/,
    ],
    [
      `const range = context.workbook.getSelectedRange(); range.copyFrom({});`,
      /Expected a 'range' host handle/,
    ],
  ];

  for (const [source, message] of blocked) {
    const fake = fakeOfficeContext();
    const host = createOfficeJsScriptHost(fake.context);
    await assert.rejects(
      () => executeOfficeJsScript(source, host),
      (error) => assertPolicyError(error, message),
    );
    assert.equal(
      fake.events.some(([event]) => event === "range.clear"),
      false,
    );
    assert.equal(
      fake.events.some(([event]) => event === "range.copyFrom"),
      false,
    );
  }
});

test("raw functions, class instances, accessors and cyclic host data never enter script values", async () => {
  const maliciousValues = [
    () => "native function",
    new (class RawProxy {})(),
    Object.defineProperty({}, "secret", {
      enumerable: true,
      get() {
        throw new Error("getter must not run");
      },
    }),
  ];
  const cyclic = [];
  cyclic.push(cyclic);
  maliciousValues.push(cyclic);

  for (const value of maliciousValues) {
    const fake = fakeOfficeContext();
    fake.range.values = value;
    const host = createOfficeJsScriptHost(fake.context);
    await assert.rejects(
      () =>
        executeOfficeJsScript(
          `const range = context.workbook.getSelectedRange(); return range.values;`,
          host,
        ),
      (error) => assertPolicyError(error, /unsupported|proxies|accessors|cyclic/),
    );
  }
});

test("host calls never expose callbacks, promises, or raw proxy results", async () => {
  const fake = fakeOfficeContext();
  const host = createOfficeJsScriptHost(fake.context);

  await assert.rejects(
    () => executeOfficeJsScript(`context.sync();`, host),
    (error) => {
      assert.equal(error?.code, "OFFICEJS_UNSUPPORTED_SYNTAX");
      assert.match(String(error?.message), /must be awaited/);
      return true;
    },
  );
  assert.deepEqual(fake.events, []);

  await assert.rejects(
    () => executeOfficeJsScript(`context.workbook.worksheets.getItem(() => "Sheet1");`, host),
    (error) => {
      assert.equal(error?.code, "OFFICEJS_UNSUPPORTED_SYNTAX");
      assert.match(String(error?.message), /ArrowFunctionExpression/);
      return true;
    },
  );

  const handle = await executeOfficeJsScript(`return context.workbook.getSelectedRange();`, host);
  assert.throws(() => scriptValueToPlain(handle), /host handles cannot be serialized/i);
});
