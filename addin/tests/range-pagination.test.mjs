import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const {
  rangeRectangle,
  readRangePage,
  rectangleAddress,
  rectangleCellCount,
  splitOversizedChunk,
  takeCellBoundedChunk,
} = await loadBridgeModule("src/excel/range-pagination.ts");
const { validateSchema } = await loadBridgeModule("src/bridge/protocol.ts");

function paginationBackend(limits) {
  const states = new Map();
  const removed = [];
  let sequence = 0;
  return {
    states,
    removed,
    backend: {
      async limits() {
        return limits;
      },
      async consume(cursor) {
        const state = states.get(cursor);
        if (!state) throw new Error("cursor missing");
        states.delete(cursor);
        return structuredClone(state);
      },
      async save(state) {
        sequence += 1;
        const cursor = `cursor-${String(sequence).padStart(4, "0")}`;
        states.set(cursor, structuredClone(state));
        return cursor;
      },
      async remove(cursor) {
        removed.push(cursor);
        states.delete(cursor);
      },
    },
  };
}

function rangeAdapter(valueFor = (address) => address) {
  const calls = [];
  let sheetGeometry = "A1:Z100";
  return {
    calls,
    setSheetGeometry(value) {
      sheetGeometry = value;
    },
    adapter: {
      kind: "office",
      label: "fake",
      async getRange(input) {
        calls.push(structuredClone(input));
        const rectangle = rangeRectangle(input.range);
        const values = Array.from({ length: rectangle.endRow - rectangle.startRow + 1 }, (_, row) =>
          Array.from({ length: rectangle.endColumn - rectangle.startColumn + 1 }, (_, column) =>
            valueFor(`${rectangle.startRow + row}:${rectangle.startColumn + column}`),
          ),
        );
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          sheetGeometry,
          address: input.range,
          rowCount: values.length,
          columnCount: values[0].length,
          include: input.include,
          values,
        };
      },
    },
  };
}

const commandContext = {
  session: "session-a",
  tool: "get_range",
  args: {},
  requestId: "request-a",
  nonce: "nonce-a",
  deliveryId: "delivery-a",
};

test("cell-limited paging splits a wide single row by columns", () => {
  const first = takeCellBoundedChunk([rangeRectangle("A1:J1")], 4);
  assert.equal(rectangleAddress(first.chunk), "A1:D1");
  assert.deepEqual(first.remaining.map(rectangleAddress), ["E1:J1"]);

  const second = takeCellBoundedChunk(first.remaining, 4);
  const third = takeCellBoundedChunk(second.remaining, 4);
  assert.equal(rectangleAddress(second.chunk), "E1:H1");
  assert.equal(rectangleAddress(third.chunk), "I1:J1");
  assert.deepEqual(third.remaining, []);
});

test("two-dimensional paging produces disjoint row-major rectangles", () => {
  let pending = [rangeRectangle("B2:H6")];
  const addresses = [];
  const cells = new Set();
  while (pending.length > 0) {
    const page = takeCellBoundedChunk(pending, 10);
    addresses.push(rectangleAddress(page.chunk));
    assert.ok(rectangleCellCount(page.chunk) <= 10);
    for (let row = page.chunk.startRow; row <= page.chunk.endRow; row += 1) {
      for (let column = page.chunk.startColumn; column <= page.chunk.endColumn; column += 1) {
        const key = `${row}:${column}`;
        assert.equal(cells.has(key), false, `duplicate ${key}`);
        cells.add(key);
      }
    }
    pending = page.remaining;
  }
  assert.deepEqual(addresses, ["B2:H2", "B3:H3", "B4:H4", "B5:H5", "B6:H6"]);
  assert.equal(cells.size, 35);
});

test("byte-driven split keeps the unserved half before older remainder", () => {
  const initial = takeCellBoundedChunk([rangeRectangle("A1:H4")], 32);
  const columns = splitOversizedChunk(initial);
  assert.equal(rectangleAddress(columns.chunk), "A1:D4");
  assert.deepEqual(columns.remaining.map(rectangleAddress), ["E1:H4"]);

  const rows = splitOversizedChunk({
    chunk: rangeRectangle("A1:B6"),
    remaining: [rangeRectangle("C1:C6")],
  });
  assert.equal(rectangleAddress(rows.chunk), "A1:B3");
  assert.deepEqual(rows.remaining.map(rectangleAddress), ["A4:B6", "C1:C6"]);
});

test("page planner rejects invalid limits, empty queues and unsplittable cells", () => {
  assert.throws(() => takeCellBoundedChunk([rangeRectangle("A1")], 0), RangeError);
  assert.throws(() => takeCellBoundedChunk([], 1), RangeError);
  assert.throws(
    () => splitOversizedChunk({ chunk: rangeRectangle("A1"), remaining: [] }),
    RangeError,
  );
});

test("range pages continue through every cell without loading over the cell limit", async () => {
  const cursor = paginationBackend({ maxCells: 4, maxBytes: 10_000 });
  const excel = rangeAdapter();
  const pages = [];
  let next;
  do {
    const page = await readRangePage(
      commandContext,
      {
        sheet: "Data",
        range: "A1:F2",
        include: ["values"],
        representation: "json",
        ...(next ? { cursor: next } : {}),
      },
      excel.adapter,
      cursor.backend,
    );
    pages.push(page);
    next = page.next_cursor;
  } while (next);

  assert.deepEqual(
    pages.map((page) => page.address),
    ["A1:D1", "E1:F1", "A2:D2", "E2:F2"],
  );
  assert.equal(pages.at(-1).truncated, false);
  assert.ok(pages.every((page) => validateSchema("range_page", page).valid));
  assert.ok(excel.calls.every((call) => rectangleCellCount(rangeRectangle(call.range)) <= 4));
  assert.deepEqual(
    pages.flatMap((page) => page.values.flat()),
    ["1:1", "1:2", "1:3", "1:4", "1:5", "1:6", "2:1", "2:2", "2:3", "2:4", "2:5", "2:6"],
  );
  assert.equal(cursor.states.size, 0, "the final continuation removes the consumed cursor");
});

test("byte overflow splits a loaded candidate by columns and measures the cursor envelope", async () => {
  const cursor = paginationBackend({ maxCells: 8, maxBytes: 430 });
  const excel = rangeAdapter(() => "x".repeat(55));
  const first = await readRangePage(
    commandContext,
    { sheet: "Data", range: "A1:H1", include: ["values"], representation: "json" },
    excel.adapter,
    cursor.backend,
  );

  assert.ok(first.truncated);
  assert.notEqual(first.address, "A1:H1");
  assert.equal(excel.calls[0].range, "A1:H1", "cell-bounded candidate is loaded first");
  assert.equal(excel.calls.at(-1).range, first.address, "a smaller candidate is reloaded");
  assert.ok(cursor.removed.length > 0, "discarded candidate cursors do not leak");
});

test("CSV pages reuse the same continuation and omit the JSON values matrix", async () => {
  const cursor = paginationBackend({ maxCells: 2, maxBytes: 10_000 });
  const excel = rangeAdapter((address) => (address === "1:1" ? 'a,"b"' : "line\nnext"));
  const first = await readRangePage(
    commandContext,
    { sheet: "Data", range: "A1:B2", include: ["values"], representation: "csv" },
    excel.adapter,
    cursor.backend,
  );
  assert.equal(first.csv, '"a,""b""","line\nnext"');
  assert.equal("values" in first, false);
  assert.equal(first.truncated, true);
  assert.equal(validateSchema("range_page", first).valid, true);

  const second = await readRangePage(
    commandContext,
    {
      sheet: "Data",
      range: "A1:B2",
      include: ["values"],
      representation: "csv",
      cursor: first.next_cursor,
    },
    excel.adapter,
    cursor.backend,
  );
  assert.equal(second.truncated, false);
  assert.equal(validateSchema("range_page", second).valid, true);
});

test("continuation rejects changed worksheet geometry before returning another page", async () => {
  const cursor = paginationBackend({ maxCells: 1, maxBytes: 10_000 });
  const excel = rangeAdapter();
  const first = await readRangePage(
    commandContext,
    { sheet: "Data", range: "A1:B1", include: ["values"], representation: "json" },
    excel.adapter,
    cursor.backend,
  );
  excel.setSheetGeometry("A1:Z101");
  await assert.rejects(
    () =>
      readRangePage(
        commandContext,
        {
          sheet: "Data",
          range: "A1:B1",
          include: ["values"],
          representation: "json",
          cursor: first.next_cursor,
        },
        excel.adapter,
        cursor.backend,
      ),
    (error) => error?.cursorInvalid === true,
  );
  assert.equal(cursor.states.size, 0, "an invalidated continuation remains consumed");
});

test("continuation rejects overlapping state without loading Excel", async () => {
  const cursor = paginationBackend({ maxCells: 2, maxBytes: 10_000 });
  cursor.states.set("cursor-corrupt", {
    page: 1,
    session: "session-a",
    sheet: "Data",
    sheetId: "sheet-data",
    sheetGeometry: "A1:Z100",
    originalRange: "A1:C1",
    include: ["values"],
    representation: "json",
    remaining: ["A1:B1", "B1:C1"],
  });
  const excel = rangeAdapter();
  await assert.rejects(
    () =>
      readRangePage(
        commandContext,
        {
          sheet: "Data",
          range: "A1:C1",
          include: ["values"],
          representation: "json",
          cursor: "cursor-corrupt",
        },
        excel.adapter,
        cursor.backend,
      ),
    (error) => error?.cursorInvalid === true,
  );
  assert.equal(excel.calls.length, 0);
});
