/**
 * Writing one rectangle: check the whole request first, queue every change in
 * one Office.js batch, then read back what Excel actually stored.
 */
import { type ParsedRangeAddress, parseRangeAddress } from "./a1";
import { ExcelAdapterInputError } from "./errors";
import {
  applyRangeFormatting,
  type PreparedRangeFormatting,
  prepareRangeFormatting,
  RangeFormattingInputError,
} from "./formatting";
import type {
  PrimitiveCellValue,
  RangeShape,
  SetRangeInput,
  SetRangeResult,
  SetRangeTarget,
} from "./types";

interface CellFormula {
  readonly row: number;
  readonly column: number;
  readonly formula: string;
}

/** A checked request. `contents` says which native property carries the cells. */
interface WritePlan {
  readonly area: ParsedRangeAddress;
  readonly contents:
    | { readonly kind: "untouched" }
    | { readonly kind: "formulas"; readonly matrix: string[][] }
    | {
        readonly kind: "values";
        readonly matrix: PrimitiveCellValue[][];
        readonly formulas: readonly CellFormula[];
      };
  readonly numberFormats?: string[][];
  readonly formatting?: PreparedRangeFormatting;
}

export function validateSetRangeInput(input: SetRangeInput): void {
  planWrite(input);
}

export function planWrite(input: SetRangeInput, target?: SetRangeTarget): WritePlan {
  if (typeof input.sheet !== "string" || input.sheet.trim().length === 0) {
    throw new ExcelAdapterInputError("sheet must be a non-empty name");
  }
  const area = parseRangeAddress(input.range);
  if (target !== undefined && target.address !== area.address) {
    throw new ExcelAdapterInputError(
      "prepared set_range target address does not match the requested range",
    );
  }
  if (
    input.values === undefined &&
    input.formulas === undefined &&
    input.numberFormats === undefined &&
    input.format === undefined
  ) {
    throw new ExcelAdapterInputError(
      "set_range needs values, formulas, number_formats or format to write",
    );
  }

  const numberFormats =
    input.numberFormats === undefined
      ? undefined
      : checkedMatrix(input.numberFormats, area, "number_formats", formatCode);
  const formatting = input.format === undefined ? undefined : checkedFormatting(input.format);
  if (numberFormats !== undefined && formatting?.numberFormat !== undefined) {
    throw new ExcelAdapterInputError("use either number_formats or format.number_format, not both");
  }
  return {
    area,
    contents: planContents(input, area),
    ...(numberFormats === undefined ? {} : { numberFormats }),
    ...(formatting === undefined ? {} : { formatting }),
  };
}

function planContents(input: SetRangeInput, area: ParsedRangeAddress): WritePlan["contents"] {
  const matrix =
    input.values === undefined
      ? undefined
      : checkedMatrix(input.values, area, "values", literalCell);
  const optional =
    input.formulas === undefined
      ? undefined
      : checkedMatrix(input.formulas, area, "formulas", optionalFormula);
  if (matrix !== undefined) {
    const formulas = (optional ?? []).flatMap((cells, row) =>
      cells.flatMap((formula, column) => (formula === null ? [] : [{ row, column, formula }])),
    );
    return { kind: "values", matrix, formulas };
  }
  if (optional === undefined) return { kind: "untouched" };
  return {
    kind: "formulas",
    matrix: optional.map((cells, row) =>
      cells.map((formula, column) => {
        if (formula !== null) return formula;
        throw new ExcelAdapterInputError(
          `formulas[${row}][${column}] is null, but no values were given for that cell`,
        );
      }),
    ),
  };
}

/** Queues the plan's changes. Nothing reaches Excel until the caller syncs. */
function queueWrite(range: Excel.Range, plan: WritePlan): void {
  const { area, contents, formatting, numberFormats } = plan;
  if (contents.kind === "formulas") range.formulas = contents.matrix;
  if (contents.kind === "values") {
    range.values = contents.matrix;
    if (contents.formulas.length === area.rowCount * area.columnCount) {
      range.formulas = Array.from({ length: area.rowCount }, (_, row) =>
        contents.formulas
          .slice(row * area.columnCount, (row + 1) * area.columnCount)
          .map(({ formula }) => formula),
      );
    } else {
      for (const { row, column, formula } of contents.formulas) {
        range.getCell(row, column).formulas = [[formula]];
      }
    }
  }
  if (numberFormats !== undefined) range.numberFormat = numberFormats;
  if (formatting !== undefined) {
    applyRangeFormatting(range, formatting, area.rowCount, area.columnCount);
  }
}

export async function writeRange(
  context: Excel.RequestContext,
  plan: WritePlan,
  worksheetKey: string,
): Promise<SetRangeResult> {
  const { workbook } = context;
  // Worksheets are found by name or by id. After a recovery snapshot the key is
  // the id, so a different sheet that took over the name is never written to.
  const worksheet = workbook.worksheets.getItem(worksheetKey);
  const range = worksheet.getRange(plan.area.address);
  queueWrite(range, plan);
  await context.sync();

  workbook.load("name");
  worksheet.load(["id", "name"]);
  range.load(["address", "rowCount", "columnCount", "values"]);
  await context.sync();
  const after = readBack(range, plan.area, "set_range");

  const { address, rowCount, columnCount } = plan.area;
  const cells = rowCount * columnCount;
  const formulaCells =
    plan.contents.kind === "formulas"
      ? cells
      : plan.contents.kind === "values"
        ? plan.contents.formulas.length
        : 0;
  return {
    workbook: workbook.name,
    sheet: worksheet.name,
    sheetId: worksheet.id,
    address,
    rowCount,
    columnCount,
    valueCells: plan.contents.kind === "values" ? cells - formulaCells : 0,
    formulaCells,
    numberFormatCells:
      plan.numberFormats === undefined && plan.formatting?.numberFormat === undefined ? 0 : cells,
    after,
  };
}

/** Refuses to report success for cells Excel did not return as requested. */
export function readBack(
  range: Excel.Range,
  area: RangeShape,
  operation: string,
): SetRangeResult["after"] {
  const { address, rowCount, columnCount } = area;
  const returned = range.address.slice(range.address.lastIndexOf("!") + 1);
  if (
    parseRangeAddress(returned).address !== address ||
    range.rowCount !== rowCount ||
    range.columnCount !== columnCount
  ) {
    throw new Error(`Excel returned a different ${operation} after-read range`);
  }
  const values: unknown = range.values;
  if (!hasShape(values, area)) {
    throw new Error(`Excel returned an invalid ${operation} after-read values matrix`);
  }
  if (!values.every((row) => row.every(isScalar))) {
    throw new Error(`Excel returned a non-scalar ${operation} after-read value`);
  }
  return { address, rowCount, columnCount, values: values as PrimitiveCellValue[][] };
}

function isScalar(value: unknown): value is PrimitiveCellValue {
  return (
    value === null ||
    typeof value === "string" ||
    typeof value === "boolean" ||
    Number.isFinite(value)
  );
}

function hasShape(value: unknown, area: RangeShape): value is unknown[][] {
  return (
    Array.isArray(value) &&
    value.length === area.rowCount &&
    value.every((row) => Array.isArray(row) && row.length === area.columnCount)
  );
}

function checkedMatrix<T>(
  value: unknown,
  area: ParsedRangeAddress,
  field: string,
  convert: (cell: unknown, path: string) => T,
): T[][] {
  if (!hasShape(value, area)) {
    throw new ExcelAdapterInputError(
      `${field} must be a ${area.rowCount} by ${area.columnCount} matrix to fill ${area.address}`,
    );
  }
  return value.map((cells, row) =>
    Array.from(cells, (cell, column) => convert(cell, `${field}[${row}][${column}]`)),
  );
}

/**
 * Excel would run a string starting with one of these as a formula, or swallow
 * a leading apostrophe. One more apostrophe keeps the text exactly as given.
 */
function literalCell(cell: unknown, path: string): PrimitiveCellValue {
  if (typeof cell === "string") return /^[=+\-']/.test(cell) ? `'${cell}` : cell;
  if (isScalar(cell)) return cell;
  throw new ExcelAdapterInputError(`${path} must be text, a finite number, a boolean or null`);
}

function optionalFormula(cell: unknown, path: string): string | null {
  if (cell === null || (typeof cell === "string" && cell.startsWith("="))) return cell;
  throw new ExcelAdapterInputError(`${path} must be null or a formula starting with "="`);
}

// Recovery snapshots cannot store a longer one, so it must be refused before writing.
const maxFormatCodeLength = 1024;

function formatCode(cell: unknown, path: string): string {
  if (typeof cell === "string" && cell.length <= maxFormatCodeLength) return cell;
  throw new ExcelAdapterInputError(
    `${path} must be a string of at most ${maxFormatCodeLength} characters`,
  );
}

function checkedFormatting(format: NonNullable<SetRangeInput["format"]>): PreparedRangeFormatting {
  try {
    return prepareRangeFormatting(format);
  } catch (error) {
    if (error instanceof RangeFormattingInputError) throw new ExcelAdapterInputError(error.message);
    throw error;
  }
}
