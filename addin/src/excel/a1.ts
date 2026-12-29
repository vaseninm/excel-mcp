/**
 * A1 addressing for a single worksheet. Sheet names, whole rows/columns and
 * anything outside Excel's grid are refused rather than guessed at.
 */

export const excelMaxRows = 2 ** 20;
export const excelMaxColumns = 2 ** 14;

const alphabetSize = 26;
const codeBeforeA = "A".charCodeAt(0) - 1;
const cellPattern =
  /^(?<columnLock>\$?)(?<column>[a-z]{1,3})(?<rowLock>\$?)(?<row>[1-9][0-9]{0,6})$/i;

export interface ParsedCellAddress {
  readonly row: number;
  readonly column: number;
  readonly rowAbsolute: boolean;
  readonly columnAbsolute: boolean;
}

export interface ParsedRangeAddress {
  readonly startRow: number;
  readonly endRow: number;
  readonly startColumn: number;
  readonly endColumn: number;
  readonly rowCount: number;
  readonly columnCount: number;
  readonly address: string;
}

export class A1AddressError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "A1AddressError";
  }
}

export function columnLabelToNumber(label: string): number {
  if (!/^[a-z]{1,3}$/i.test(label)) {
    throw new A1AddressError(`Not an Excel column: ${label}`);
  }
  let column = 0;
  for (const letter of label.toUpperCase()) {
    column = column * alphabetSize + letter.charCodeAt(0) - codeBeforeA;
  }
  if (column > excelMaxColumns) {
    throw new A1AddressError(`Column ${label} is past the last Excel column XFD`);
  }
  return column;
}

export function columnNumberToLabel(column: number): string {
  requireWithin(column, excelMaxColumns, "Column number");
  const letters: string[] = [];
  // Column labels count from one in every position, so each step borrows one.
  for (let rest = column; rest > 0; ) {
    const digit = ((rest - 1) % alphabetSize) + 1;
    letters.unshift(String.fromCharCode(codeBeforeA + digit));
    rest = (rest - digit) / alphabetSize;
  }
  return letters.join("");
}

export function parseCellAddress(address: string): ParsedCellAddress {
  const parts = cellPattern.exec(address)?.groups;
  if (parts === undefined) {
    throw new A1AddressError(`Expected one A1 cell without a sheet name, got: ${address}`);
  }
  const row = Number(parts.row);
  requireWithin(row, excelMaxRows, "Row number");
  return {
    row,
    column: columnLabelToNumber(parts.column as string),
    rowAbsolute: parts.rowLock === "$",
    columnAbsolute: parts.columnLock === "$",
  };
}

export function getCellAddress(row: number, column: number): string {
  requireWithin(row, excelMaxRows, "Row number");
  return `${columnNumberToLabel(column)}${row}`;
}

/** Corners may come in any order; the result always runs top-left to bottom-right. */
export function parseRangeAddress(address: string): ParsedRangeAddress {
  const corners = address.split(":");
  if (corners.length > 2) {
    throw new A1AddressError(`Expected one A1 rectangle, got: ${address}`);
  }
  const first = parseCellAddress(corners[0] as string);
  const second = corners.length === 2 ? parseCellAddress(corners[1] as string) : first;
  const startRow = Math.min(first.row, second.row);
  const endRow = Math.max(first.row, second.row);
  const startColumn = Math.min(first.column, second.column);
  const endColumn = Math.max(first.column, second.column);
  const topLeft = getCellAddress(startRow, startColumn);
  const bottomRight = getCellAddress(endRow, endColumn);
  return {
    startRow,
    endRow,
    startColumn,
    endColumn,
    rowCount: endRow - startRow + 1,
    columnCount: endColumn - startColumn + 1,
    address: topLeft === bottomRight ? topLeft : `${topLeft}:${bottomRight}`,
  };
}

/** Lists every cell row by row. Callers bound the size of the range first. */
export function expandRange(address: string): string[] {
  const area = parseRangeAddress(address);
  return Array.from({ length: area.rowCount * area.columnCount }, (_, index) =>
    getCellAddress(
      area.startRow + Math.floor(index / area.columnCount),
      area.startColumn + (index % area.columnCount),
    ),
  );
}

function requireWithin(value: number, maximum: number, what: string): void {
  if (!Number.isInteger(value) || value < 1 || value > maximum) {
    throw new A1AddressError(`${what} must be a whole number from 1 to ${maximum}, got ${value}`);
  }
}
