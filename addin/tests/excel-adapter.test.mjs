import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const {
  A1AddressError,
  columnLabelToNumber,
  columnNumberToLabel,
  expandRange,
  getCellAddress,
  parseCellAddress,
  parseRangeAddress,
} = await loadBridgeModule("src/excel/a1.ts");
const {
  ExcelAdapterCapabilityError,
  ExcelAdapterInputError,
  OfficeWorkbookAdapter,
  validateSetRangeInput,
} = await loadBridgeModule("src/excel/office-workbook-adapter.ts");

test("A1 helpers accept absolute markers and canonicalize reversed rectangles", () => {
  assert.deepEqual(parseCellAddress("$xFd$1048576"), {
    row: 1_048_576,
    column: 16_384,
    rowAbsolute: true,
    columnAbsolute: true,
  });
  assert.deepEqual(parseRangeAddress("$B$3:a$1"), {
    startRow: 1,
    endRow: 3,
    startColumn: 1,
    endColumn: 2,
    rowCount: 3,
    columnCount: 2,
    address: "A1:B3",
  });
  assert.equal(columnLabelToNumber("AA"), 27);
  assert.equal(columnNumberToLabel(16_384), "XFD");
  assert.equal(getCellAddress(10, 2), "B10");
  assert.deepEqual(expandRange("B2:A1"), ["A1", "B1", "A2", "B2"]);
});

test("A1 helpers reject qualified, unbounded and out-of-grid addresses", () => {
  for (const address of ["Sheet1!A1", " A1", "A1 ", "A:A", "1:1", "XFE1", "A1048577"])
    assert.throws(() => parseRangeAddress(address), A1AddressError, address);
  for (const column of [0, 16_385, 1.5])
    assert.throws(() => columnNumberToLabel(column), A1AddressError, String(column));
});

function fakeExcel() {
  const state = {
    runs: 0,
    syncs: 0,
    sheets: [],
    ranges: [],
    operations: [],
    afterValues: null,
  };
  const font = {
    set name(value) {
      state.operations.push({ kind: "font-name", value });
    },
    set size(value) {
      state.operations.push({ kind: "font-size", value });
    },
    set bold(value) {
      state.operations.push({ kind: "font-bold", value });
    },
    set italic(value) {
      state.operations.push({ kind: "font-italic", value });
    },
    set underline(value) {
      state.operations.push({ kind: "font-underline", value });
    },
    set color(value) {
      state.operations.push({ kind: "font-color", value });
    },
  };
  const format = {
    font,
    fill: {
      set color(value) {
        state.operations.push({ kind: "fill-color", value });
      },
    },
    borders: {
      getItem(edge) {
        const record = { edge };
        return {
          set style(value) {
            state.operations.push({ kind: "border-style", ...record, value });
          },
          set color(value) {
            state.operations.push({ kind: "border-color", ...record, value });
          },
          set weight(value) {
            state.operations.push({ kind: "border-weight", ...record, value });
          },
        };
      },
    },
    set horizontalAlignment(value) {
      state.operations.push({ kind: "horizontal-alignment", value });
    },
    set verticalAlignment(value) {
      state.operations.push({ kind: "vertical-alignment", value });
    },
    set wrapText(value) {
      state.operations.push({ kind: "wrap-text", value });
    },
    set rowHeight(value) {
      state.operations.push({ kind: "row-height", value });
    },
    set columnWidth(value) {
      state.operations.push({ kind: "column-width", value });
    },
    autofitRows() {
      state.operations.push({ kind: "autofit-rows" });
    },
    autofitColumns() {
      state.operations.push({ kind: "autofit-columns" });
    },
  };
  const range = {
    format,
    address: "Data!A1",
    rowCount: 1,
    columnCount: 1,
    load() {},
    get values() {
      return structuredClone(
        state.afterValues ??
          Array.from({ length: range.rowCount }, () => Array(range.columnCount).fill(null)),
      );
    },
    set values(value) {
      state.operations.push({ kind: "values", value: structuredClone(value) });
    },
    set formulas(value) {
      state.operations.push({ kind: "formulas", value: structuredClone(value) });
    },
    set numberFormat(value) {
      state.operations.push({ kind: "number-format", value: structuredClone(value) });
    },
    getCell(row, column) {
      return {
        set formulas(value) {
          state.operations.push({
            kind: "cell-formula",
            row,
            column,
            value: structuredClone(value),
          });
        },
      };
    },
  };
  const context = {
    workbook: {
      name: "Book.xlsx",
      load() {},
      worksheets: {
        getItem(name) {
          state.sheets.push(name);
          return {
            id: "sheet-data",
            name,
            load() {},
            getRange(address) {
              state.ranges.push(address);
              const parsed = parseRangeAddress(address);
              range.address = `${name}!${parsed.address}`;
              range.rowCount = parsed.rowCount;
              range.columnCount = parsed.columnCount;
              return range;
            },
          };
        },
      },
    },
    async sync() {
      state.syncs += 1;
    },
  };
  const run = async (batch) => {
    state.runs += 1;
    return batch(context);
  };
  return { run, state };
}

function fakeCopyExcel() {
  const state = {
    runs: 0,
    syncs: 0,
    rangeCalls: [],
    copyCalls: [],
    afterValues: null,
  };
  const sheets = new Map();
  const worksheet = (name) => {
    if (sheets.has(name)) return sheets.get(name);
    const sheet = {
      id: `sheet-${name.toLowerCase().replaceAll(" ", "-")}`,
      name,
      load() {},
      getRange(address) {
        const parsed = parseRangeAddress(address);
        state.rangeCalls.push([name, parsed.address]);
        const range = {
          sheet: name,
          address: `${name}!${parsed.address}`,
          rowCount: parsed.rowCount,
          columnCount: parsed.columnCount,
          load() {},
          get values() {
            return structuredClone(
              state.afterValues ??
                Array.from({ length: parsed.rowCount }, () => Array(parsed.columnCount).fill(null)),
            );
          },
          copyFrom(source, copyType, skipBlanks, transpose) {
            state.copyCalls.push({
              source,
              destination: range,
              copyType,
              skipBlanks,
              transpose,
            });
          },
        };
        return range;
      },
    };
    sheets.set(name, sheet);
    return sheet;
  };
  const context = {
    workbook: {
      name: "Book.xlsx",
      load() {},
      worksheets: { getItem: worksheet },
    },
    async sync() {
      state.syncs += 1;
    },
  };
  const run = async (batch) => {
    state.runs += 1;
    return batch(context);
  };
  return { run, state };
}

function fakeCalculationExcel() {
  const state = { runs: 0, syncs: 0, calculations: [] };
  const items = ["Inputs", "Forecast", "Hidden"].map((name) => ({
    id: `sheet-${name.toLowerCase()}`,
    name,
    calculate(markAllDirty) {
      state.calculations.push([name, markAllDirty]);
    },
  }));
  const context = {
    workbook: {
      name: "Book.xlsx",
      load() {},
      worksheets: { items, load() {} },
    },
    async sync() {
      state.syncs += 1;
    },
  };
  const run = async (batch) => {
    state.runs += 1;
    return batch(context);
  };
  return { run, state };
}

test("setRange keeps formula-like values on the values path and escapes Excel coercion", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const values = [
    ["=text", "+caption"],
    ["-identifier", 7],
  ];
  excel.state.afterValues = structuredClone(values);
  const result = await adapter.setRange({ sheet: "Data", range: "$B$2:A1", values });

  assert.deepEqual(
    values,
    [
      ["=text", "+caption"],
      ["-identifier", 7],
    ],
    "caller input stays immutable",
  );
  assert.deepEqual(excel.state.operations, [
    {
      kind: "values",
      value: [
        ["'=text", "'+caption"],
        ["'-identifier", 7],
      ],
    },
  ]);
  assert.deepEqual(result, {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-data",
    address: "A1:B2",
    rowCount: 2,
    columnCount: 2,
    valueCells: 4,
    formulaCells: 0,
    numberFormatCells: 0,
    after: {
      address: "A1:B2",
      rowCount: 2,
      columnCount: 2,
      values,
    },
  });
  assert.equal(excel.state.runs, 1);
  assert.equal(excel.state.syncs, 2);
});

test("setRange writes formulas only through the native formulas API", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  await adapter.setRange({
    sheet: "Data",
    range: "A1:B1",
    formulas: [["=SUM(A2:A9)", "=$A$1"]],
  });
  assert.deepEqual(excel.state.operations, [
    { kind: "formulas", value: [["=SUM(A2:A9)", "=$A$1"]] },
  ]);
});

test("setRange returns Excel-computed values from a separate after-read", async () => {
  const excel = fakeExcel();
  excel.state.afterValues = [[45]];
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.setRange({
    sheet: "Data",
    range: "B10",
    formulas: [["=SUM(B2:B9)"]],
  });
  assert.deepEqual(result.after, {
    address: "B10",
    rowCount: 1,
    columnCount: 1,
    values: [[45]],
  });
  assert.equal(result.workbook, "Book.xlsx");
  assert.equal(result.sheet, "Data");
  assert.equal(result.sheetId, "sheet-data");
  assert.equal(excel.state.syncs, 2, "the second batch reads the post-write Excel value");
});

test("setRange resolves a prepared recovery target by worksheet id instead of a reused name", async () => {
  const excel = fakeExcel();
  excel.state.afterValues = [[99]];
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.setRange(
    { sheet: "Data", range: "A1", values: [[99]] },
    { sheetId: "sheet-original", address: "A1" },
  );

  assert.deepEqual(excel.state.sheets, ["sheet-original"]);
  assert.equal(result.sheetId, "sheet-data");
  assert.deepEqual(excel.state.operations, [{ kind: "values", value: [[99]] }]);
});

test("setRange never falls back to a worksheet name when the prepared id is missing", async () => {
  const requested = [];
  const adapter = new OfficeWorkbookAdapter(async (batch) =>
    batch({
      workbook: {
        worksheets: {
          getItem(key) {
            requested.push(key);
            throw Object.assign(new Error("worksheet missing"), { code: "ItemNotFound" });
          },
        },
      },
    }),
  );

  await assert.rejects(
    () =>
      adapter.setRange(
        { sheet: "Data", range: "A1", values: [[99]] },
        { sheetId: "sheet-deleted", address: "A1" },
      ),
    /worksheet missing/,
  );
  assert.deepEqual(requested, ["sheet-deleted"]);
});

test("setRange rejects a prepared target with different geometry before Excel.run", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  await assert.rejects(
    () =>
      adapter.setRange(
        { sheet: "Data", range: "A1", values: [[99]] },
        { sheetId: "sheet-original", address: "B2" },
      ),
    /prepared set_range target address/,
  );
  assert.equal(excel.state.runs, 0);
});

test("setRange rejects a malformed after-read instead of returning unverifiable success", async () => {
  const excel = fakeExcel();
  excel.state.afterValues = [[45]];
  const adapter = new OfficeWorkbookAdapter(excel.run);
  await assert.rejects(
    () =>
      adapter.setRange({
        sheet: "Data",
        range: "A1:B1",
        values: [[1, 2]],
      }),
    /after-read values matrix/,
  );
  assert.deepEqual(excel.state.operations, [{ kind: "values", value: [[1, 2]] }]);
  assert.equal(excel.state.syncs, 2);
});

test("setRange rejects an after-read of different cells or non-scalar values", async () => {
  for (const [property, value, message] of [
    ["address", "Data!A1:B2", /after-read range/],
    ["rowCount", 2, /after-read range/],
    ["values", [[{ basicType: "Error" }]], /non-scalar set_range/],
  ]) {
    const excel = fakeExcel();
    const run = (batch) =>
      excel.run((context) => {
        const { getItem } = context.workbook.worksheets;
        context.workbook.worksheets.getItem = (name) => {
          const sheet = getItem(name);
          const { getRange } = sheet;
          sheet.getRange = (address) =>
            new Proxy(getRange(address), {
              get: (range, key) => (key === property ? value : Reflect.get(range, key)),
              set: (range, key, next) => Reflect.set(range, key, next),
            });
          return sheet;
        };
        return batch(context);
      });
    await assert.rejects(
      () => new OfficeWorkbookAdapter(run).setRange({ sheet: "Data", range: "A1", values: [[1]] }),
      message,
    );
  }
});

test("setRange writes formulas for every cell in one call even when values are supplied", async () => {
  const excel = fakeExcel();
  await new OfficeWorkbookAdapter(excel.run).setRange({
    sheet: "Data",
    range: "A1:B2",
    values: [
      [1, 2],
      [3, 4],
    ],
    formulas: [
      ["=C1", "=D1"],
      ["=C2", "=D2"],
    ],
  });
  assert.deepEqual(excel.state.operations.at(-1), {
    kind: "formulas",
    value: [
      ["=C1", "=D1"],
      ["=C2", "=D2"],
    ],
  });
});

test("setRange applies a rectangular number format matrix in the same batch", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.setRange({
    sheet: "Data",
    range: "A1:B1",
    values: [[1, 2]],
    numberFormats: [["0.00", "0%"]],
  });
  assert.deepEqual(excel.state.operations, [
    { kind: "values", value: [[1, 2]] },
    { kind: "number-format", value: [["0.00", "0%"]] },
  ]);
  assert.equal(result.numberFormatCells, 2);
});

test("setRange applies number formats without rewriting cell contents", async () => {
  const excel = fakeExcel();
  excel.state.afterValues = [[1, 2]];
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.setRange({
    sheet: "Data",
    range: "A1:B1",
    numberFormats: [["0.00", "0%"]],
  });
  assert.deepEqual(excel.state.operations, [{ kind: "number-format", value: [["0.00", "0%"]] }]);
  assert.deepEqual(result, {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-data",
    address: "A1:B1",
    rowCount: 1,
    columnCount: 2,
    valueCells: 0,
    formulaCells: 0,
    numberFormatCells: 2,
    after: {
      address: "A1:B1",
      rowCount: 1,
      columnCount: 2,
      values: [[1, 2]],
    },
  });
  assert.equal(excel.state.runs, 1);
  assert.equal(excel.state.syncs, 2);
});

test("setRange validates and applies values, formulas, and number formats in one batch", async () => {
  const excel = fakeExcel();
  excel.state.afterValues = [
    [1, 2],
    ["=literal", 4],
  ];
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.setRange({
    sheet: "Data",
    range: "B2:C3",
    values: [
      [1, "formula placeholder"],
      ["=literal", 4],
    ],
    formulas: [
      [null, "=B2*2"],
      [null, null],
    ],
    numberFormats: [
      ["0", "0.00"],
      ["@", "0"],
    ],
  });
  assert.deepEqual(excel.state.operations, [
    {
      kind: "values",
      value: [
        [1, "formula placeholder"],
        ["'=literal", 4],
      ],
    },
    { kind: "cell-formula", row: 0, column: 1, value: [["=B2*2"]] },
    {
      kind: "number-format",
      value: [
        ["0", "0.00"],
        ["@", "0"],
      ],
    },
  ]);
  assert.deepEqual(result, {
    workbook: "Book.xlsx",
    sheet: "Data",
    sheetId: "sheet-data",
    address: "B2:C3",
    rowCount: 2,
    columnCount: 2,
    valueCells: 3,
    formulaCells: 1,
    numberFormatCells: 4,
    after: {
      address: "B2:C3",
      rowCount: 2,
      columnCount: 2,
      values: [
        [1, 2],
        ["=literal", 4],
      ],
    },
  });
  assert.equal(excel.state.runs, 1);
  assert.equal(excel.state.syncs, 2);
});

test("setRange maps the complete supported visual format before the write sync", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.setRange({
    sheet: "Data",
    range: "A1:B2",
    format: {
      font: {
        name: "Aptos",
        size: 12,
        bold: true,
        italic: false,
        underline: "double_accountant",
        color: "#112233",
      },
      fill: "#DDEEFF",
      number_format: "#,##0.00",
      horizontal_alignment: "center_across_selection",
      vertical_alignment: "bottom",
      wrap_text: true,
      borders: [
        { edge: "top", style: "continuous", color: "#000000", weight: "thin" },
        { edge: "inside_vertical", style: "dash_dot", weight: "medium" },
      ],
      row_height: 22,
      column_width: 14,
    },
  });
  assert.deepEqual(excel.state.operations, [
    { kind: "font-name", value: "Aptos" },
    { kind: "font-size", value: 12 },
    { kind: "font-bold", value: true },
    { kind: "font-italic", value: false },
    { kind: "font-underline", value: "DoubleAccountant" },
    { kind: "font-color", value: "#112233" },
    { kind: "fill-color", value: "#DDEEFF" },
    {
      kind: "number-format",
      value: [
        ["#,##0.00", "#,##0.00"],
        ["#,##0.00", "#,##0.00"],
      ],
    },
    { kind: "horizontal-alignment", value: "CenterAcrossSelection" },
    { kind: "vertical-alignment", value: "Bottom" },
    { kind: "wrap-text", value: true },
    { kind: "border-style", edge: "EdgeTop", value: "Continuous" },
    { kind: "border-color", edge: "EdgeTop", value: "#000000" },
    { kind: "border-weight", edge: "EdgeTop", value: "Thin" },
    { kind: "border-style", edge: "InsideVertical", value: "DashDot" },
    { kind: "border-weight", edge: "InsideVertical", value: "Medium" },
    { kind: "row-height", value: 22 },
    { kind: "column-width", value: 14 },
  ]);
  assert.equal(result.numberFormatCells, 4);
  assert.equal(excel.state.runs, 1);
  assert.equal(excel.state.syncs, 2);
});

test("setRange maps row and column autofit as explicit one-shot operations", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  await adapter.setRange({
    sheet: "Data",
    range: "A1:C3",
    format: { autofit_rows: true, autofit_columns: true },
  });
  assert.deepEqual(excel.state.operations, [{ kind: "autofit-rows" }, { kind: "autofit-columns" }]);
  assert.equal(excel.state.syncs, 2);
});

test("setRange preserves leading apostrophes instead of losing Excel text-prefixes", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  await adapter.setRange({
    sheet: "Data",
    range: "A1:C1",
    values: [["'foo", "'=foo", "''foo"]],
  });
  assert.deepEqual(excel.state.operations, [
    { kind: "values", value: [["''foo", "''=foo", "'''foo"]] },
  ]);
});

test("setRange combines values and sparse formulas without formula-as-value", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.setRange({
    sheet: "Data",
    range: "A1:B2",
    values: [
      ["heading", "placeholder"],
      [3, "=literal"],
    ],
    formulas: [
      [null, "=A2"],
      ["=1+2", null],
    ],
  });
  assert.deepEqual(excel.state.operations, [
    {
      kind: "values",
      value: [
        ["heading", "placeholder"],
        [3, "'=literal"],
      ],
    },
    { kind: "cell-formula", row: 0, column: 1, value: [["=A2"]] },
    { kind: "cell-formula", row: 1, column: 0, value: [["=1+2"]] },
  ]);
  assert.equal(result.valueCells, 2);
  assert.equal(result.formulaCells, 2);
  assert.equal(excel.state.runs, 1);
  assert.equal(excel.state.syncs, 2);
});

test("setRange rejects ambiguous null formulas and invalid matrices before Excel.run", async () => {
  const cases = [
    { sheet: "Data", range: "A1" },
    { sheet: "Data", range: "A1", formulas: [[null]] },
    { sheet: "Data", range: "A1:B2", values: [[1, 2]] },
    { sheet: "Data", range: "A1:B2", values: [[1], [2, 3]] },
    { sheet: "Data", range: "A1", formulas: [["SUM(A1)"]] },
    { sheet: "Data", range: "A1", values: [[Number.NaN]] },
    { sheet: "Data", range: "A1:B1", values: [[1, 2]], numberFormats: [["0.00"]] },
    { sheet: "Data", range: "A1", values: [[1]], numberFormats: [[7]] },
    { sheet: "Data", range: "A1", numberFormats: [["0".repeat(1025)]] },
    { sheet: "  ", range: "A1", values: [[1]] },
    { sheet: "Data", range: "A1", format: {} },
    { sheet: "Data", range: "A1", format: { font: {} } },
    { sheet: "Data", range: "A1", format: { autofit_rows: false } },
    { sheet: "Data", range: "A1", format: { row_height: 20, autofit_rows: true } },
    { sheet: "Data", range: "A1", format: { column_width: 10, autofit_columns: true } },
    { sheet: "Data", range: "A1", format: { borders: [{ edge: "top" }] } },
    {
      sheet: "Data",
      range: "A1",
      format: {
        borders: [
          { edge: "top", style: "continuous" },
          { edge: "top", color: "red" },
        ],
      },
    },
    {
      sheet: "Data",
      range: "A1",
      numberFormats: [["0"]],
      format: { number_format: "0.00" },
    },
  ];
  for (const input of cases) {
    const excel = fakeExcel();
    const adapter = new OfficeWorkbookAdapter(excel.run);
    await assert.rejects(() => adapter.setRange(input), ExcelAdapterInputError);
    assert.equal(excel.state.runs, 0, JSON.stringify(input));
  }
  validateSetRangeInput({ sheet: "Data", range: "A1", numberFormats: [["0".repeat(1024)]] });
});

test("copyRange maps every mode to native Excel copyFrom and returns the live destination", async () => {
  const modes = new Map([
    ["all", "All"],
    ["values", "Values"],
    ["formulas", "Formulas"],
    ["formats", "Formats"],
  ]);
  for (const [mode, copyType] of modes) {
    const excel = fakeCopyExcel();
    excel.state.afterValues = [[11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21]];
    const adapter = new OfficeWorkbookAdapter(excel.run);
    const result = await adapter.copyRange({
      source: { sheet: "Inputs", range: "$B$10" },
      destination: { sheet: "Forecast", range: "$M$10:C$10" },
      mode,
    });

    assert.deepEqual(excel.state.rangeCalls, [
      ["Inputs", "B10"],
      ["Forecast", "C10:M10"],
    ]);
    assert.equal(excel.state.copyCalls.length, 1);
    const call = excel.state.copyCalls[0];
    assert.equal(call.source.sheet, "Inputs");
    assert.equal(call.source.address, "Inputs!B10");
    assert.equal(call.destination.sheet, "Forecast");
    assert.equal(call.destination.address, "Forecast!C10:M10");
    assert.equal(call.copyType, copyType);
    assert.equal(call.skipBlanks, false);
    assert.equal(call.transpose, false);
    assert.deepEqual(result, {
      workbook: "Book.xlsx",
      mode,
      source: {
        sheet: "Inputs",
        sheetId: "sheet-inputs",
        address: "B10",
      },
      destination: {
        sheet: "Forecast",
        sheetId: "sheet-forecast",
        address: "C10:M10",
        rowCount: 1,
        columnCount: 11,
        values: excel.state.afterValues,
      },
    });
    assert.equal(excel.state.runs, 1);
    assert.equal(excel.state.syncs, 2, "copy and after-read use separate syncs");
  }
});

test("copyRange defaults to native All mode", async () => {
  const excel = fakeCopyExcel();
  excel.state.afterValues = [[42]];
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.copyRange({
    source: { sheet: "Data", range: "A1" },
    destination: { sheet: "Data", range: "B1" },
  });
  assert.equal(excel.state.copyCalls[0].copyType, "All");
  assert.equal(result.mode, "all");
});

test("copyRange rejects invalid inputs and unavailable native copy before Excel.run", async () => {
  const cases = [
    {
      source: { sheet: "", range: "A1" },
      destination: { sheet: "Data", range: "B1" },
    },
    {
      source: { sheet: "Data" },
      destination: { sheet: "Data", range: "B1" },
    },
    {
      source: { sheet: "Data", range: "A:A" },
      destination: { sheet: "Data", range: "B1" },
    },
    {
      source: { sheet: "Data", range: "A1" },
      destination: { sheet: "Data" },
    },
    {
      source: { sheet: "Data", range: "A1" },
      destination: { sheet: "Data", range: "B1" },
      mode: "unsupported",
    },
  ];
  for (const input of cases) {
    const excel = fakeCopyExcel();
    const adapter = new OfficeWorkbookAdapter(excel.run);
    await assert.rejects(() => adapter.copyRange(input));
    assert.equal(excel.state.runs, 0, JSON.stringify(input));
  }

  const excel = fakeCopyExcel();
  const previousOffice = globalThis.Office;
  globalThis.Office = {
    context: { requirements: { isSetSupported: () => false } },
  };
  try {
    const adapter = new OfficeWorkbookAdapter(excel.run);
    await assert.rejects(
      () =>
        adapter.copyRange({
          source: { sheet: "Data", range: "A1" },
          destination: { sheet: "Data", range: "B1" },
        }),
      ExcelAdapterCapabilityError,
    );
    assert.equal(excel.state.runs, 0);
  } finally {
    if (previousOffice === undefined) delete globalThis.Office;
    else globalThis.Office = previousOffice;
  }
});

test("recalculate uses the Excel engine for every sheet in only the selected workbook", async () => {
  for (const [mode, markAllDirty] of [
    ["workbook", false],
    ["full", true],
  ]) {
    const excel = fakeCalculationExcel();
    const adapter = new OfficeWorkbookAdapter(excel.run);
    const result = await adapter.recalculate({ mode });
    assert.deepEqual(excel.state.calculations, [
      ["Inputs", markAllDirty],
      ["Forecast", markAllDirty],
      ["Hidden", markAllDirty],
    ]);
    assert.deepEqual(result, { workbook: "Book.xlsx", mode, sheetCount: 3 });
    assert.equal(excel.state.runs, 1);
    assert.equal(excel.state.syncs, 2, "sheet discovery completes before calculation is synced");
  }
});

test("recalculate defaults to workbook mode and rejects unsupported execution before Excel.run", async () => {
  const excel = fakeCalculationExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.recalculate({});
  assert.equal(result.mode, "workbook");
  assert.ok(excel.state.calculations.every(([, markAllDirty]) => markAllDirty === false));

  const invalid = fakeCalculationExcel();
  await assert.rejects(
    () => new OfficeWorkbookAdapter(invalid.run).recalculate({ mode: "invalid" }),
    ExcelAdapterInputError,
  );
  assert.equal(invalid.state.runs, 0);

  const unsupported = fakeCalculationExcel();
  const previousOffice = globalThis.Office;
  globalThis.Office = {
    context: { requirements: { isSetSupported: () => false } },
  };
  try {
    await assert.rejects(
      () => new OfficeWorkbookAdapter(unsupported.run).recalculate({ mode: "full" }),
      ExcelAdapterCapabilityError,
    );
    assert.equal(unsupported.state.runs, 0);
  } finally {
    if (previousOffice === undefined) delete globalThis.Office;
    else globalThis.Office = previousOffice;
  }
});

function fakeReadExcel() {
  const state = {
    runs: 0,
    syncs: 0,
    selectedCalls: 0,
    rangeCalls: [],
    supportsFormulaMask: true,
    dependencyMethods: { precedents: true, dependents: true },
    dependencyAddresses: {
      precedents: ["'Data Sheet'!A1", "Inputs!B2:B3"],
      dependents: ["'Data Sheet'!D4"],
    },
    dependencyErrors: { precedents: null, dependents: null },
    pendingSyncError: null,
    selected: {
      address: "'Data Sheet'!B2:C3",
      rowIndex: 1,
      columnIndex: 1,
      rowCount: 2,
      columnCount: 2,
      values: [
        [10, 20],
        ["=text", true],
      ],
      formulas: [
        [10, "=A1"],
        ["=text", "=1=1"],
      ],
      numberFormat: [
        ["0", "0.00"],
        ["General", "General"],
      ],
      format: {
        horizontalAlignment: "Center",
        verticalAlignment: "Bottom",
        wrapText: true,
        font: {
          name: "Aptos",
          size: 11,
          bold: true,
          italic: false,
          underline: "None",
          color: "#112233",
        },
        fill: { color: "#DDEEFF" },
      },
      formulaAreas: [{ rowIndex: 1, columnIndex: 2, rowCount: 2, columnCount: 1 }],
    },
    range: {
      address: "'Data Sheet'!A1:B2",
      rowIndex: 0,
      columnIndex: 0,
      rowCount: 2,
      columnCount: 2,
      values: [
        [1, 2],
        [3, "=literal"],
      ],
      formulas: [
        [1, "=A1+1"],
        ["=SUM(A1:B1)", "=literal"],
      ],
      numberFormat: [
        ["0", "0.00"],
        ["0", "General"],
      ],
      valueTypes: [
        ["Double", "Double"],
        ["Double", "Error"],
      ],
      format: {
        horizontalAlignment: "Right",
        verticalAlignment: "Center",
        wrapText: null,
        rowHeight: 19,
        columnWidth: 73,
        font: {
          name: null,
          size: 11,
          bold: null,
          italic: false,
          underline: "None",
          color: null,
        },
        fill: { color: null },
      },
      formulaAreas: [
        { rowIndex: 0, columnIndex: 1, rowCount: 1, columnCount: 1 },
        { rowIndex: 1, columnIndex: 0, rowCount: 1, columnCount: 1 },
      ],
    },
    inspect: {
      address: "'Data Sheet'!B2",
      rowIndex: 1,
      columnIndex: 1,
      rowCount: 1,
      columnCount: 1,
      values: [[20]],
      formulas: [["=A1+1"]],
      valueTypes: [["Double"]],
      numberFormat: [["0"]],
      format: {
        horizontalAlignment: "Right",
        verticalAlignment: "Center",
        wrapText: false,
        font: {
          name: "Aptos",
          size: 11,
          bold: false,
          italic: false,
          underline: "None",
          color: null,
        },
        fill: { color: null },
      },
      formulaAreas: [{ rowIndex: 1, columnIndex: 1, rowCount: 1, columnCount: 1 }],
    },
  };
  const loadable = (value) => ({ ...value, load() {} });
  const collection = (items) => ({ items: items.map(loadable), load() {} });
  const sheets = [
    loadable({
      id: "sheet-data",
      name: "Data Sheet",
      position: 0,
      visibility: "Visible",
      tables: collection([{ id: "table-sales", name: "Sales" }]),
      charts: collection([
        { id: "chart-sales", name: "Sales chart", chartType: "ColumnClustered" },
      ]),
      pivotTables: collection([{ id: "pivot-sales", name: "Sales pivot" }]),
      names: collection([
        { name: "LocalInput", scope: "Worksheet", type: "Range" },
        { name: "LocalConstant", scope: "Worksheet", type: "Double" },
      ]),
      getUsedRangeOrNullObject() {
        return loadable({
          isNullObject: false,
          address: "'Data Sheet'!A1:C8",
          rowCount: 8,
          columnCount: 3,
        });
      },
    }),
    loadable({
      id: "sheet-empty",
      name: "Empty",
      position: 1,
      visibility: "Hidden",
      tables: collection([]),
      charts: collection([]),
      pivotTables: collection([]),
      names: collection([]),
      getUsedRangeOrNullObject() {
        return loadable({ isNullObject: true });
      },
    }),
  ];
  const readableRange = (source, worksheet) => {
    const data = structuredClone(source);
    const readableFormat = (format) =>
      loadable({
        ...format,
        font: loadable(format.font),
        fill: loadable(format.fill),
      });
    const range = loadable({
      ...data,
      worksheet,
      format: readableFormat(data.format),
      getCell(row, column) {
        return { format: readableFormat(data.cellFormats?.[row]?.[column] ?? data.format) };
      },
    });
    if (state.supportsFormulaMask) {
      range.getSpecialCellsOrNullObject = () =>
        loadable({
          isNullObject: data.formulaAreas.length === 0,
          areas: {
            items: data.formulaAreas.map((area) => loadable(area)),
            load() {},
          },
        });
    }
    if (source === state.inspect) {
      if (state.dependencyMethods.precedents) {
        range.getDirectPrecedents = () => {
          state.pendingSyncError = state.dependencyErrors.precedents;
          return loadable({ addresses: [...state.dependencyAddresses.precedents] });
        };
      }
      if (state.dependencyMethods.dependents) {
        range.getDirectDependents = () => {
          state.pendingSyncError = state.dependencyErrors.dependents;
          return loadable({ addresses: [...state.dependencyAddresses.dependents] });
        };
      }
    }
    return range;
  };
  for (const sheet of sheets) {
    sheet.getRange = (address) => {
      state.rangeCalls.push([sheet.name, address]);
      return readableRange(address === "B2" ? state.inspect : state.range, sheet);
    };
  }
  const run = async (batch) => {
    state.runs += 1;
    const workbook = loadable({
      name: "Budget.xlsx",
      worksheets: {
        items: sheets,
        load() {},
        getActiveWorksheet() {
          return sheets[0];
        },
        getItem(name) {
          return sheets.find((sheet) => sheet.name === name) ?? sheets[0];
        },
      },
      names: collection([
        { name: "RevenueInput", scope: "Workbook", type: "Range" },
        { name: "TaxRate", scope: "Workbook", type: "Double" },
      ]),
      getSelectedRange() {
        state.selectedCalls += 1;
        return readableRange(state.selected, sheets[0]);
      },
    });
    return batch({
      workbook,
      async sync() {
        state.syncs += 1;
        if (state.pendingSyncError) {
          const error = state.pendingSyncError;
          state.pendingSyncError = null;
          throw error;
        }
      },
    });
  };
  return { run, state };
}

test("getWorkbookContext returns compact sheet metadata and used ranges", async () => {
  const excel = fakeReadExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.getWorkbookContext({
    includeSelection: true,
    includeObjects: false,
  });

  assert.deepEqual(result, {
    workbook: "Budget.xlsx",
    activeSheet: "Data Sheet",
    selection: { sheet: "Data Sheet", address: "B2:C3" },
    sheets: [
      {
        id: "sheet-data",
        name: "Data Sheet",
        position: 0,
        visibility: "Visible",
        usedRange: { address: "A1:C8", rowCount: 8, columnCount: 3 },
      },
      {
        id: "sheet-empty",
        name: "Empty",
        position: 1,
        visibility: "Hidden",
        usedRange: null,
      },
    ],
  });
  assert.equal(excel.state.runs, 1);
  assert.equal(excel.state.syncs, 2, "sheet items and their used ranges need two batches");
});

test("getWorkbookContext can omit selection without touching the selection API", async () => {
  const excel = fakeReadExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.getWorkbookContext({
    includeSelection: false,
    includeObjects: false,
  });
  assert.equal("selection" in result, false);
  assert.equal("tables" in result, false);
  assert.equal(excel.state.selectedCalls, 0);
});

test("getWorkbookContext optionally returns compact object identities without cell data", async () => {
  const excel = fakeReadExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.getWorkbookContext({
    includeSelection: false,
    includeObjects: true,
  });

  assert.deepEqual(result.tables, [{ id: "table-sales", name: "Sales", sheet: "Data Sheet" }]);
  assert.deepEqual(result.charts, [
    {
      id: "chart-sales",
      name: "Sales chart",
      sheet: "Data Sheet",
      type: "ColumnClustered",
    },
  ]);
  assert.deepEqual(result.pivotTables, [
    { id: "pivot-sales", name: "Sales pivot", sheet: "Data Sheet" },
  ]);
  assert.deepEqual(result.namedRanges, [
    { name: "RevenueInput", scope: "Workbook" },
    { name: "LocalInput", scope: "Worksheet", sheet: "Data Sheet" },
  ]);
  assert.equal(JSON.stringify(result).includes("LocalConstant"), false);
  assert.equal(JSON.stringify(result).includes("TaxRate"), false);
  assert.equal(excel.state.syncs, 2, "object metadata shares the used-range metadata batch");
});

test("scanFindRange loads error values and native value types in one bounded range", async () => {
  const excel = fakeReadExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.scanFindRange({
    sheet: "Data Sheet",
    range: "A1:B2",
    type: "error",
  });

  assert.deepEqual(result.values, [
    [1, 2],
    [3, "=literal"],
  ]);
  assert.deepEqual(result.valueTypes, [
    ["Double", "Double"],
    ["Double", "Error"],
  ]);
  assert.equal(result.sheetId, "sheet-data");
  assert.equal(result.sheetGeometry, "A1:C8");
  assert.equal(result.address, "A1:B2");
});

test("getSelection reads live state every time and separates formulas from constants", async () => {
  const excel = fakeReadExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const first = await adapter.getSelection();
  excel.state.selected = {
    address: "'Data Sheet'!D4",
    rowIndex: 3,
    columnIndex: 3,
    rowCount: 1,
    columnCount: 1,
    values: [[42]],
    formulas: [["=SUM(A1:A3)"]],
    numberFormat: [["0"]],
    format: {
      horizontalAlignment: "General",
      verticalAlignment: "Top",
      wrapText: false,
      font: {
        name: "Aptos",
        size: 11,
        bold: false,
        italic: true,
        underline: "Single",
        color: "#445566",
      },
      fill: { color: null },
    },
    formulaAreas: [{ rowIndex: 3, columnIndex: 3, rowCount: 1, columnCount: 1 }],
  };
  const second = await adapter.getSelection();

  assert.deepEqual(first.formulas, [
    [null, "=A1"],
    [null, "=1=1"],
  ]);
  assert.deepEqual(first.numberFormats, [
    ["0", "0.00"],
    ["General", "General"],
  ]);
  assert.deepEqual(first.formatting, {
    font: {
      name: "Aptos",
      size: 11,
      bold: true,
      italic: false,
      underline: "None",
      color: "#112233",
    },
    fill: { color: "#DDEEFF" },
    horizontalAlignment: "Center",
    verticalAlignment: "Bottom",
    wrapText: true,
  });
  assert.deepEqual(second, {
    workbook: "Budget.xlsx",
    sheet: "Data Sheet",
    address: "D4",
    rowCount: 1,
    columnCount: 1,
    values: [[42]],
    formulas: [["=SUM(A1:A3)"]],
    numberFormats: [["0"]],
    formatting: {
      font: {
        name: "Aptos",
        size: 11,
        bold: false,
        italic: true,
        underline: "Single",
        color: "#445566",
      },
      fill: { color: null },
      horizontalAlignment: "General",
      verticalAlignment: "Top",
      wrapText: false,
    },
  });
  assert.equal(excel.state.selectedCalls, 2);
  assert.equal(excel.state.runs, 2);
  assert.equal(excel.state.syncs, 4);
});

test("getSelection fails explicitly when an exact formula mask is unavailable", async () => {
  const excel = fakeReadExcel();
  excel.state.supportsFormulaMask = false;
  const adapter = new OfficeWorkbookAdapter(excel.run);
  await assert.rejects(() => adapter.getSelection(), ExcelAdapterCapabilityError);
  assert.equal(excel.state.syncs, 0);
});

test("getRange returns only requested rectangular categories with exact formulas", async () => {
  const excel = fakeReadExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.getRange({
    sheet: "Data Sheet",
    range: "B2:A1",
    include: ["values", "formulas", "number_formats", "formatting"],
  });

  assert.deepEqual(excel.state.rangeCalls, [["Data Sheet", "A1:B2"]]);
  assert.deepEqual(result, {
    workbook: "Budget.xlsx",
    sheet: "Data Sheet",
    sheetId: "sheet-data",
    sheetGeometry: "A1:C8",
    address: "A1:B2",
    rowCount: 2,
    columnCount: 2,
    include: ["values", "formulas", "number_formats", "formatting"],
    values: [
      [1, 2],
      [3, "=literal"],
    ],
    formulas: [
      [null, "=A1+1"],
      ["=SUM(A1:B1)", null],
    ],
    numberFormats: [
      ["0", "0.00"],
      ["0", "General"],
    ],
    formatting: Array.from({ length: 2 }, () =>
      Array.from({ length: 2 }, () => ({
        font: {
          name: null,
          size: 11,
          bold: null,
          italic: false,
          underline: "None",
          color: null,
        },
        fill: { color: null },
        horizontalAlignment: "Right",
        verticalAlignment: "Center",
        wrapText: null,
        rowHeight: 19,
        columnWidth: 73,
      })),
    ),
  });
});

test("getRange values-only does not require the formula-mask API or leak other fields", async () => {
  const excel = fakeReadExcel();
  excel.state.supportsFormulaMask = false;
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.getRange({
    sheet: "Data Sheet",
    range: "A1:B2",
    include: ["values"],
  });

  assert.deepEqual(result.values, [
    [1, 2],
    [3, "=literal"],
  ]);
  assert.equal("formulas" in result, false);
  assert.equal("numberFormats" in result, false);
  assert.equal("formatting" in result, false);
  assert.equal(excel.state.syncs, 1);
});

test("getRange rejects invalid or qualified A1 input before Excel.run", async () => {
  for (const range of ["A:A", "Other!A1", "XFE1"]) {
    const excel = fakeReadExcel();
    const adapter = new OfficeWorkbookAdapter(excel.run);
    await assert.rejects(
      () => adapter.getRange({ sheet: "Data Sheet", range, include: ["values"] }),
      (error) => error?.name === "A1AddressError",
    );
    assert.equal(excel.state.runs, 0, range);
  }
});

test("getRange maps Office.js missing-sheet errors without masking other failures", async () => {
  const excel = fakeReadExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  excel.state.pendingSyncError = Object.assign(new Error("Worksheet was deleted"), {
    code: "ItemNotFound",
  });
  await assert.rejects(
    () => adapter.getRange({ sheet: "Deleted", range: "A1", include: ["values"] }),
    (error) => error?.code === "SHEET_NOT_FOUND" && /Deleted/.test(error.message),
  );

  const other = Object.assign(new Error("Excel is busy"), { code: "GeneralException" });
  excel.state.pendingSyncError = other;
  await assert.rejects(
    () => adapter.getRange({ sheet: "Data Sheet", range: "A1", include: ["values"] }),
    (error) => error === other,
  );
});

test("inspectFormula returns exact formula/value and independent direct dependencies", async () => {
  const excel = fakeReadExcel();
  excel.state.dependencyErrors.dependents = Object.assign(new Error("no dependents"), {
    code: "ItemNotFound",
  });
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.inspectFormula({ sheet: "Data Sheet", cell: "$B$2" });

  assert.deepEqual(result, {
    workbook: "Budget.xlsx",
    sheet: "Data Sheet",
    sheetId: "sheet-data",
    cell: "B2",
    formula: "=A1+1",
    isFormula: true,
    value: 20,
    valueType: "Double",
    precedents: {
      status: "available",
      scope: "direct",
      ranges: ["'Data Sheet'!A1", "Inputs!B2:B3"],
    },
    dependents: { status: "none", scope: "direct", ranges: [] },
  });
  assert.deepEqual(excel.state.rangeCalls, [
    ["Data Sheet", "B2"],
    ["Data Sheet", "B2"],
    ["Data Sheet", "B2"],
  ]);
  assert.equal(excel.state.runs, 3);
});

test("inspectFormula keeps literal equals text distinct and reports missing APIs", async () => {
  const excel = fakeReadExcel();
  excel.state.inspect.values = [["=literal"]];
  excel.state.inspect.formulas = [["=literal"]];
  excel.state.inspect.valueTypes = [["String"]];
  excel.state.inspect.formulaAreas = [];
  excel.state.dependencyMethods = { precedents: false, dependents: false };
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.inspectFormula({ sheet: "Data Sheet", cell: "B2" });

  assert.equal(result.formula, null);
  assert.equal(result.isFormula, false);
  assert.equal(result.value, "=literal");
  assert.deepEqual(result.precedents, {
    status: "unsupported",
    scope: "direct",
    limitation: {
      code: "API_NOT_SUPPORTED",
      message: "Direct precedents require ExcelApi 1.12",
      requirementSet: "ExcelApi 1.12",
    },
  });
  assert.equal(result.dependents.status, "unsupported");
});

test("inspectFormula contains one dependency failure without losing the other side", async () => {
  const excel = fakeReadExcel();
  excel.state.dependencyErrors.precedents = Object.assign(new Error("host failure"), {
    code: "GeneralException",
  });
  const adapter = new OfficeWorkbookAdapter(excel.run);
  const result = await adapter.inspectFormula({ sheet: "Data Sheet", cell: "B2" });

  assert.deepEqual(result.precedents, {
    status: "error",
    scope: "direct",
    error: {
      code: "OFFICEJS_ERROR",
      message: "Direct precedents lookup failed: host failure",
    },
  });
  assert.deepEqual(result.dependents, {
    status: "available",
    scope: "direct",
    ranges: ["'Data Sheet'!D4"],
  });
  assert.equal(result.formula, "=A1+1");
  assert.equal(result.value, 20);
});

test("inspectFormula probes the distinct direct dependency requirement sets", async () => {
  const excel = fakeReadExcel();
  const versions = [];
  const previousOffice = globalThis.Office;
  globalThis.Office = {
    context: {
      requirements: {
        isSetSupported(name, version) {
          assert.equal(name, "ExcelApi");
          versions.push(version);
          return version !== "1.13";
        },
      },
    },
  };
  try {
    const adapter = new OfficeWorkbookAdapter(excel.run);
    const result = await adapter.inspectFormula({ sheet: "Data Sheet", cell: "B2" });
    assert.equal(result.precedents.status, "available");
    assert.deepEqual(result.dependents, {
      status: "unsupported",
      scope: "direct",
      limitation: {
        code: "API_NOT_SUPPORTED",
        message: "Direct dependents require ExcelApi 1.13",
        requirementSet: "ExcelApi 1.13",
      },
    });
    assert.deepEqual(versions, ["1.9", "1.12", "1.13"]);
    assert.equal(excel.state.runs, 2, "unsupported dependency direction must not call Excel.run");
  } finally {
    if (previousOffice === undefined) delete globalThis.Office;
    else globalThis.Office = previousOffice;
  }
});

test("inspectFormula rejects ranges before Excel.run", async () => {
  const excel = fakeReadExcel();
  const adapter = new OfficeWorkbookAdapter(excel.run);
  await assert.rejects(
    () => adapter.inspectFormula({ sheet: "Data Sheet", cell: "A1:B2" }),
    ExcelAdapterInputError,
  );
  assert.equal(excel.state.runs, 0);
});
