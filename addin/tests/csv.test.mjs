import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { encodeCsv } = await loadBridgeModule("src/excel/csv.ts");

test("encodes a rectangular matrix with CRLF rows", () => {
  assert.equal(
    encodeCsv([
      [1, true, null],
      [undefined, "text", 2.5],
    ]),
    "1,true,\r\n,text,2.5",
  );
});

test("escapes commas, quotes, CR, and LF and doubles quotes", () => {
  assert.equal(
    encodeCsv([["a,b", 'say "hi"', "line\r\nnext"]]),
    '"a,b","say ""hi""","line\r\nnext"',
  );
});

test("rejects empty, non-rectangular, and invalid-value matrices", () => {
  assert.throws(() => encodeCsv([]), TypeError);
  assert.throws(() => encodeCsv([[1], [2, 3]]), TypeError);
  assert.throws(() => encodeCsv([[Number.NaN]]), TypeError);
  assert.throws(() => encodeCsv([[Infinity]]), TypeError);
  assert.throws(() => encodeCsv([[{}]]), TypeError);
  assert.throws(() => encodeCsv([[[]]]), TypeError);
});
