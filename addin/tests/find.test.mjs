import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { parseRangeAddress } = await loadBridgeModule("src/excel/a1.ts");
const { parseFormatQuery, readFindPage } = await loadBridgeModule("src/excel/find.ts");
const { CursorInvalidError } = await loadBridgeModule("src/excel/cursor.ts");

function context(session = "session-a") {
  return {
    args: {},
    session,
    tool: "find",
    requestId: "request-a",
    nonce: "nonce-a",
    deliveryId: "delivery-a",
  };
}

function backend({ maxCells = 2, maxBytes = 10_000 } = {}) {
  const states = new Map();
  let sequence = 0;
  return {
    states,
    async limits() {
      return { maxCells, maxBytes };
    },
    async saveCursor(kind, state) {
      assert.equal(kind, "find");
      const cursor = `cursor-${++sequence}`;
      states.set(cursor, structuredClone(state));
      return cursor;
    },
    async consumeCursor(kind, cursor) {
      assert.equal(kind, "find");
      const state = states.get(cursor);
      states.delete(cursor);
      if (!state) throw new CursorInvalidError();
      return structuredClone(state);
    },
    async remove(cursor) {
      states.delete(cursor);
    },
  };
}

const plainFormat = {
  font: {
    name: "Aptos",
    size: 11,
    bold: false,
    italic: false,
    underline: "None",
    color: "#000000",
  },
  fill: { color: "#FFFFFF" },
  horizontalAlignment: "General",
  verticalAlignment: "Bottom",
  wrapText: false,
};

function fakeAdapter() {
  const calls = [];
  const workbook = {
    workbook: "Book.xlsx",
    activeSheet: "Visible",
    sheets: [
      {
        id: "sheet-visible",
        name: "Visible",
        position: 0,
        visibility: "Visible",
        usedRange: { address: "A1:B2", rowCount: 2, columnCount: 2 },
      },
      {
        id: "sheet-hidden",
        name: "Hidden Data",
        position: 1,
        visibility: "Hidden",
        usedRange: { address: "A1:A2", rowCount: 2, columnCount: 1 },
      },
    ],
    tables: [
      { id: "table-sales", name: "Sales table", sheet: "Visible" },
      { id: "table-hidden", name: "Sales archive", sheet: "Hidden Data" },
    ],
    charts: [
      {
        id: "chart-sales",
        name: "Sales chart",
        sheet: "Visible",
        type: "ColumnClustered",
      },
    ],
    namedRanges: [
      { name: "SalesRate", scope: "Workbook" },
      { name: "SalesLocal", scope: "Worksheet", sheet: "Hidden Data" },
    ],
  };
  const grids = {
    Visible: {
      values: [
        ["plain", "computed lookup"],
        ["=VLOOKUP literal", "#DIV/0!"],
      ],
      formulas: [
        [null, "=VLOOKUP(A1,Hidden!A:B,2,FALSE)"],
        [null, "=1/0"],
      ],
      valueTypes: [
        ["String", "String"],
        ["String", "Error"],
      ],
      numberFormats: [
        ["General", "0.00"],
        ["General", "General"],
      ],
      formatting: [
        [plainFormat, { ...plainFormat, font: { ...plainFormat.font, bold: true } }],
        [plainFormat, plainFormat],
      ],
    },
    "Hidden Data": {
      values: [["hidden lookup"], ["#N/A"]],
      formulas: [["=VLOOKUP(1,A:B,2,FALSE)"], [null]],
      valueTypes: [["String"], ["Error"]],
      numberFormats: [["General"], ["General"]],
      formatting: [[{ ...plainFormat, fill: { color: "#FFFF00" } }], [plainFormat]],
    },
  };

  return {
    calls,
    workbook,
    adapter: {
      kind: "office",
      label: "fake",
      async getWorkbookContext(options) {
        calls.push(["context", options]);
        return structuredClone(
          options.includeObjects
            ? workbook
            : {
                workbook: workbook.workbook,
                activeSheet: workbook.activeSheet,
                sheets: workbook.sheets,
              },
        );
      },
      async scanFindRange(input) {
        calls.push(["scan", input]);
        const sheet = workbook.sheets.find((item) => item.name === input.sheet);
        const grid = grids[input.sheet];
        const range = parseRangeAddress(input.range);
        const slice = (matrix) =>
          matrix
            .slice(range.startRow - 1, range.endRow)
            .map((row) => row.slice(range.startColumn - 1, range.endColumn));
        return {
          workbook: workbook.workbook,
          sheet: sheet.name,
          sheetId: sheet.id,
          sheetGeometry: sheet.usedRange.address,
          address: range.address,
          rowCount: range.rowCount,
          columnCount: range.columnCount,
          values: slice(grid.values),
          formulas: slice(grid.formulas),
          valueTypes: slice(grid.valueTypes),
          numberFormats: slice(grid.numberFormats),
          formatting: slice(grid.formatting),
        };
      },
    },
  };
}

async function collect(input, fake, pages = backend()) {
  const matches = [];
  let cursor;
  let pageCount = 0;
  do {
    const page = await readFindPage(
      context(),
      { ...input, ...(cursor === undefined ? {} : { cursor }) },
      fake.adapter,
      pages,
    );
    matches.push(...page.matches);
    cursor = page.next_cursor;
    pageCount += 1;
    assert.equal(page.truncated, cursor !== undefined);
  } while (cursor !== undefined);
  return { matches, pageCount };
}

test("format queries use the agreed field=value grammar", () => {
  assert.deepEqual(parseFormatQuery("font.bold=true"), {
    field: "font.bold",
    expected: true,
  });
  assert.deepEqual(parseFormatQuery("fill.color=#ffff00"), {
    field: "fill.color",
    expected: "#ffff00",
  });
  assert.deepEqual(parseFormatQuery("font.size=12.5"), {
    field: "font.size",
    expected: 12.5,
  });
  assert.throws(() => parseFormatQuery("bold"), /field=value/);
  assert.throws(() => parseFormatQuery("font.bold=yes"), /true or false/);
  assert.throws(() => parseFormatQuery("border.color=#fff"), /unsupported/);
});

test("formula search scans visible and hidden sheets without duplicates", async () => {
  const fake = fakeAdapter();
  const result = await collect(
    { type: "formula", query: "vlookup", scope: "workbook" },
    fake,
    backend({ maxCells: 2 }),
  );
  assert.deepEqual(
    result.matches.map(({ sheet, address, formula }) => [sheet, address, formula]),
    [
      ["Visible", "B1", "=VLOOKUP(A1,Hidden!A:B,2,FALSE)"],
      ["Hidden Data", "A1", "=VLOOKUP(1,A:B,2,FALSE)"],
    ],
  );
  assert.ok(result.pageCount > 1);
  assert.equal(
    result.matches.some((match) => match.address === "A2" && match.sheet === "Visible"),
    false,
    "a literal beginning with = is not a formula match",
  );
});

test("value, error and format searches use their distinct cell representations", async () => {
  const value = await collect(
    { type: "value", query: "lookup", scope: "sheet", sheet: "Visible" },
    fakeAdapter(),
  );
  assert.deepEqual(
    value.matches.map(({ address }) => address),
    ["B1", "A2"],
  );

  const error = await collect({ type: "error", query: "#", scope: "workbook" }, fakeAdapter());
  assert.deepEqual(
    error.matches.map(({ sheet, address, error: value }) => [sheet, address, value]),
    [
      ["Visible", "B2", "#DIV/0!"],
      ["Hidden Data", "A2", "#N/A"],
    ],
  );

  const format = await collect(
    { type: "format", query: "fill.color=#ffff00", scope: "workbook" },
    fakeAdapter(),
  );
  assert.deepEqual(format.matches, [
    {
      kind: "cell",
      sheet: "Hidden Data",
      sheet_id: "sheet-hidden",
      address: "A1",
      format: { field: "fill.color", value: "#FFFF00" },
    },
  ]);
});

test("metadata search paginates explicitly and respects sheet scope", async () => {
  const fake = fakeAdapter();
  const workbook = await collect(
    { type: "table", query: "sales", scope: "workbook" },
    fake,
    backend({ maxCells: 1 }),
  );
  assert.deepEqual(
    workbook.matches.map(({ id }) => id),
    ["table-sales", "table-hidden"],
  );
  assert.equal(workbook.pageCount, 2);

  const local = await collect(
    { type: "named_range", query: "sales", scope: "sheet", sheet: "Hidden Data" },
    fakeAdapter(),
  );
  assert.deepEqual(
    local.matches.map(({ name }) => name),
    ["SalesLocal"],
  );
});

test("continuation is bound to query and known workbook geometry", async () => {
  const fake = fakeAdapter();
  const pages = backend({ maxCells: 1 });
  const first = await readFindPage(
    context(),
    { type: "value", query: "lookup", scope: "workbook" },
    fake.adapter,
    pages,
  );
  assert.ok(first.next_cursor);
  await assert.rejects(
    () =>
      readFindPage(
        context(),
        {
          type: "value",
          query: "different",
          scope: "workbook",
          cursor: first.next_cursor,
        },
        fake.adapter,
        pages,
      ),
    (error) => error?.name === "CursorInvalidError",
  );

  const next = await readFindPage(
    context(),
    { type: "value", query: "lookup", scope: "workbook" },
    fake.adapter,
    pages,
  );
  fake.workbook.sheets[0].usedRange.address = "A1:C2";
  await assert.rejects(
    () =>
      readFindPage(
        context(),
        { type: "value", query: "lookup", scope: "workbook", cursor: next.next_cursor },
        fake.adapter,
        pages,
      ),
    (error) => error?.name === "CursorInvalidError",
  );
});

test("pages with no matches still expose remaining scan work", async () => {
  const fake = fakeAdapter();
  const page = await readFindPage(
    context(),
    { type: "formula", query: "not-present", scope: "workbook" },
    fake.adapter,
    backend({ maxCells: 1 }),
  );
  assert.deepEqual(page.matches, []);
  assert.equal(page.truncated, true);
  assert.ok(page.next_cursor);
});

test("a workbook switch between index and bounded scan fails closed", async () => {
  const fake = fakeAdapter();
  const scan = fake.adapter.scanFindRange;
  fake.adapter.scanFindRange = async (input) => ({
    ...(await scan(input)),
    workbook: "Other.xlsx",
  });
  await assert.rejects(
    () =>
      readFindPage(
        context(),
        { type: "value", query: "plain", scope: "workbook" },
        fake.adapter,
        backend(),
      ),
    (error) => error?.name === "CursorInvalidError",
  );
});
