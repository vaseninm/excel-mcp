/**
 * A1 helpers adapted from BuWH/open-excel
 * src/lib/excel/a1.ts at 5bd3d3e4d3fd62bd997992b2e0a4003ecfb595eb.
 *
 * This version accepts absolute markers, rejects qualified/unbounded input,
 * enforces the real Excel grid and returns a canonical top-left:bottom-right
 * rectangle for the Office.js boundary.
 */

export const excelMaxRows = 1_048_576;
export const excelMaxColumns = 16_384;

export interface ParsedCellAddress {
  /** One-based row number. */
  readonly row: number;
  /** One-based column number. */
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
  /** Canonical unqualified address without absolute markers. */
  readonly address: string;
}

const cellPattern = /^(\$?)([A-Za-z]{1,3})(\$?)([1-9][0-9]{0,6})$/;

export class A1AddressError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "A1AddressError";
  }
}

export function columnLabelToNumber(label: string): number {
  if (!/^[A-Za-z]{1,3}$/.test(label)) {
    throw new A1AddressError(`Invalid Excel column label: ${label}`);
  }
  let value = 0;
  for (const character of label.toUpperCase()) {
    value = value * 26 + (character.charCodeAt(0) - 64);
  }
  if (value < 1 || value > excelMaxColumns) {
    throw new A1AddressError(`Excel column is outside A:XFD: ${label}`);
  }
  return value;
}

export function columnNumberToLabel(column: number): string {
  if (!Number.isInteger(column) || column < 1 || column > excelMaxColumns) {
    throw new A1AddressError(`Excel column is outside 1:${excelMaxColumns}: ${column}`);
  }
  let value = column;
  let label = "";
  while (value > 0) {
    const remainder = (value - 1) % 26;
    label = String.fromCharCode(65 + remainder) + label;
    value = Math.floor((value - 1) / 26);
  }
  return label;
}

export function parseCellAddress(address: string): ParsedCellAddress {
  const match = cellPattern.exec(address);
  if (!match?.[2] || !match[4]) {
    throw new A1AddressError(`Invalid unqualified A1 cell address: ${address}`);
  }
  const row = Number.parseInt(match[4], 10);
  if (row > excelMaxRows) {
    throw new A1AddressError(`Excel row is outside 1:${excelMaxRows}: ${row}`);
  }
  return {
    column: columnLabelToNumber(match[2]),
    row,
    columnAbsolute: match[1] === "$",
    rowAbsolute: match[3] === "$",
  };
}

export function getCellAddress(row: number, column: number): string {
  if (!Number.isInteger(row) || row < 1 || row > excelMaxRows) {
    throw new A1AddressError(`Excel row is outside 1:${excelMaxRows}: ${row}`);
  }
  return `${columnNumberToLabel(column)}${row}`;
}

export function parseRangeAddress(address: string): ParsedRangeAddress {
  const parts = address.split(":");
  if (parts.length < 1 || parts.length > 2 || !parts[0]) {
    throw new A1AddressError(`Invalid unqualified A1 range: ${address}`);
  }
  const start = parseCellAddress(parts[0]);
  const end = parseCellAddress(parts[1] ?? parts[0]);
  const startRow = Math.min(start.row, end.row);
  const endRow = Math.max(start.row, end.row);
  const startColumn = Math.min(start.column, end.column);
  const endColumn = Math.max(start.column, end.column);
  const first = getCellAddress(startRow, startColumn);
  const last = getCellAddress(endRow, endColumn);
  return {
    startRow,
    endRow,
    startColumn,
    endColumn,
    rowCount: endRow - startRow + 1,
    columnCount: endColumn - startColumn + 1,
    address: first === last ? first : `${first}:${last}`,
  };
}

export function expandRange(address: string): string[] {
  const parsed = parseRangeAddress(address);
  const cells: string[] = [];
  for (let row = parsed.startRow; row <= parsed.endRow; row += 1) {
    for (let column = parsed.startColumn; column <= parsed.endColumn; column += 1) {
      cells.push(getCellAddress(row, column));
    }
  }
  return cells;
}
