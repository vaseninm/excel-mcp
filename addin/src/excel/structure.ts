/**
 * Native row/column operations adapted from henrysouchien/excel-mcp
 * addin/src/taskpane/services/OfficeService.ts at
 * 6c912246232e80c282ab4f3d4fc5b27e9901dbe5.
 *
 * These are internal execution primitives. Delete preview and recovery are
 * composed by the public safety layer rather than copied from the donor's
 * unsigned restore-token implementation.
 */
import {
  A1AddressError,
  columnLabelToNumber,
  columnNumberToLabel,
  excelMaxColumns,
  excelMaxRows,
  parseRangeAddress,
} from "./a1";
import { ExcelAdapterInputError, ExcelSheetNotFoundError } from "./errors";

type ExcelBatchRunner = <T>(batch: (context: Excel.RequestContext) => Promise<T>) => Promise<T>;

export interface RowStructureInput {
  readonly sheet: string;
  readonly row: number;
  readonly count: number;
}

export interface ColumnStructureInput {
  readonly sheet: string;
  readonly column: string;
  readonly count: number;
}

export interface RangeStructureInput {
  readonly sheet: string;
  readonly range: string;
}

export interface RowStructureResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly address: string;
  readonly row: number;
  readonly count: number;
}

export interface ColumnStructureResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly address: string;
  readonly column: string;
  readonly count: number;
}

export interface RangeStructureResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly address: string;
}

export interface RowStructurePlan {
  readonly sheet: string;
  readonly row: number;
  readonly count: number;
  readonly address: string;
}

export interface ColumnStructurePlan {
  readonly sheet: string;
  readonly column: string;
  readonly count: number;
  readonly address: string;
}

export interface StructureAdapter {
  insertRows(input: RowStructureInput): Promise<RowStructureResult>;
  deleteRows(input: RowStructureInput): Promise<RowStructureResult>;
  setRowsHidden(input: RowStructureInput, hidden: boolean): Promise<RowStructureResult>;
  setRowHeight(input: RowStructureInput, height: number): Promise<RowStructureResult>;
  insertColumns(input: ColumnStructureInput): Promise<ColumnStructureResult>;
  deleteColumns(input: ColumnStructureInput): Promise<ColumnStructureResult>;
  setColumnsHidden(input: ColumnStructureInput, hidden: boolean): Promise<ColumnStructureResult>;
  setColumnWidth(input: ColumnStructureInput, width: number): Promise<ColumnStructureResult>;
  autofitRows(input: RangeStructureInput): Promise<RangeStructureResult>;
  autofitColumns(input: RangeStructureInput): Promise<RangeStructureResult>;
}

export class OfficeStructureAdapter implements StructureAdapter {
  readonly #run: ExcelBatchRunner;

  constructor(run?: ExcelBatchRunner) {
    this.#run = run ?? ((batch) => Excel.run(batch));
  }

  async insertRows(input: RowStructureInput): Promise<RowStructureResult> {
    return this.#modifyRows(prepareRows(input), "insert");
  }

  async deleteRows(input: RowStructureInput): Promise<RowStructureResult> {
    return this.#modifyRows(prepareRows(input), "delete");
  }

  async setRowsHidden(input: RowStructureInput, hidden: boolean): Promise<RowStructureResult> {
    return this.#setRowsHidden(prepareRows(input), hidden);
  }

  async setRowHeight(input: RowStructureInput, height: number): Promise<RowStructureResult> {
    return this.#setRowHeight(prepareRows(input), nonNegativeNumber(height, "height"));
  }

  async insertColumns(input: ColumnStructureInput): Promise<ColumnStructureResult> {
    return this.#modifyColumns(prepareColumns(input), "insert");
  }

  async deleteColumns(input: ColumnStructureInput): Promise<ColumnStructureResult> {
    return this.#modifyColumns(prepareColumns(input), "delete");
  }

  async setColumnsHidden(
    input: ColumnStructureInput,
    hidden: boolean,
  ): Promise<ColumnStructureResult> {
    return this.#setColumnsHidden(prepareColumns(input), hidden);
  }

  async setColumnWidth(input: ColumnStructureInput, width: number): Promise<ColumnStructureResult> {
    return this.#setColumnWidth(prepareColumns(input), nonNegativeNumber(width, "width"));
  }

  async autofitRows(input: RangeStructureInput): Promise<RangeStructureResult> {
    return this.#autofitRange(prepareRange(input), "rows");
  }

  async autofitColumns(input: RangeStructureInput): Promise<RangeStructureResult> {
    return this.#autofitRange(prepareRange(input), "columns");
  }

  async #modifyRows(
    plan: RowStructurePlan,
    operation: "insert" | "delete",
  ): Promise<RowStructureResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const sheet = workbook.worksheets.getItemOrNullObject(plan.sheet);
      workbook.load("name");
      sheet.load("id,name,isNullObject");
      await context.sync();
      if (sheet.isNullObject) throw new ExcelSheetNotFoundError(plan.sheet);

      const range = sheet.getRange(plan.address);
      range.load("address");
      if (operation === "insert") {
        range.insert("Down" as Excel.InsertShiftDirection);
      } else {
        range.delete("Up" as Excel.DeleteShiftDirection);
      }
      await context.sync();

      return {
        workbook: workbook.name,
        sheet: sheet.name,
        sheetId: sheet.id,
        address: localAddress(range.address),
        row: plan.row,
        count: plan.count,
      };
    });
  }

  async #modifyColumns(
    plan: ColumnStructurePlan,
    operation: "insert" | "delete",
  ): Promise<ColumnStructureResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const sheet = workbook.worksheets.getItemOrNullObject(plan.sheet);
      workbook.load("name");
      sheet.load("id,name,isNullObject");
      await context.sync();
      if (sheet.isNullObject) throw new ExcelSheetNotFoundError(plan.sheet);

      const range = sheet.getRange(plan.address);
      range.load("address");
      if (operation === "insert") {
        range.insert("Right" as Excel.InsertShiftDirection);
      } else {
        range.delete("Left" as Excel.DeleteShiftDirection);
      }
      await context.sync();

      return {
        workbook: workbook.name,
        sheet: sheet.name,
        sheetId: sheet.id,
        address: localAddress(range.address),
        column: plan.column,
        count: plan.count,
      };
    });
  }

  async #setRowsHidden(plan: RowStructurePlan, hidden: boolean): Promise<RowStructureResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const sheet = workbook.worksheets.getItemOrNullObject(plan.sheet);
      workbook.load("name");
      sheet.load("id,name,isNullObject");
      await context.sync();
      if (sheet.isNullObject) throw new ExcelSheetNotFoundError(plan.sheet);

      const range = sheet.getRange(plan.address);
      range.load("address");
      range.rowHidden = hidden;
      await context.sync();
      return rowResult(workbook, sheet, range, plan);
    });
  }

  async #setColumnsHidden(
    plan: ColumnStructurePlan,
    hidden: boolean,
  ): Promise<ColumnStructureResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const sheet = workbook.worksheets.getItemOrNullObject(plan.sheet);
      workbook.load("name");
      sheet.load("id,name,isNullObject");
      await context.sync();
      if (sheet.isNullObject) throw new ExcelSheetNotFoundError(plan.sheet);

      const range = sheet.getRange(plan.address);
      range.load("address");
      range.columnHidden = hidden;
      await context.sync();
      return columnResult(workbook, sheet, range, plan);
    });
  }

  async #setRowHeight(plan: RowStructurePlan, height: number): Promise<RowStructureResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const sheet = workbook.worksheets.getItemOrNullObject(plan.sheet);
      workbook.load("name");
      sheet.load("id,name,isNullObject");
      await context.sync();
      if (sheet.isNullObject) throw new ExcelSheetNotFoundError(plan.sheet);

      const range = sheet.getRange(plan.address);
      range.load("address");
      range.format.rowHeight = height;
      await context.sync();
      return rowResult(workbook, sheet, range, plan);
    });
  }

  async #setColumnWidth(plan: ColumnStructurePlan, width: number): Promise<ColumnStructureResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const sheet = workbook.worksheets.getItemOrNullObject(plan.sheet);
      workbook.load("name");
      sheet.load("id,name,isNullObject");
      await context.sync();
      if (sheet.isNullObject) throw new ExcelSheetNotFoundError(plan.sheet);

      const range = sheet.getRange(plan.address);
      range.load("address");
      range.format.columnWidth = width;
      await context.sync();
      return columnResult(workbook, sheet, range, plan);
    });
  }

  async #autofitRange(
    plan: RangeStructureInput,
    axis: "rows" | "columns",
  ): Promise<RangeStructureResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const sheet = workbook.worksheets.getItemOrNullObject(plan.sheet);
      workbook.load("name");
      sheet.load("id,name,isNullObject");
      await context.sync();
      if (sheet.isNullObject) throw new ExcelSheetNotFoundError(plan.sheet);

      const range = sheet.getRange(plan.range);
      range.load("address");
      if (axis === "rows") range.format.autofitRows();
      else range.format.autofitColumns();
      await context.sync();
      return {
        workbook: workbook.name,
        sheet: sheet.name,
        sheetId: sheet.id,
        address: localAddress(range.address),
      };
    });
  }
}

export function prepareRows(input: RowStructureInput): RowStructurePlan {
  const sheet = requiredSheetName(input.sheet);
  const row = positiveInteger(input.row, "row");
  const count = positiveInteger(input.count, "count");
  const endRow = row + count - 1;
  if (endRow > excelMaxRows) {
    throw new ExcelAdapterInputError(`row plus count exceeds the Excel row limit ${excelMaxRows}`);
  }
  return { sheet, row, count, address: `${row}:${endRow}` };
}

export function prepareColumns(input: ColumnStructureInput): ColumnStructurePlan {
  const sheet = requiredSheetName(input.sheet);
  if (typeof input.column !== "string" || input.column.trim().length === 0) {
    throw new ExcelAdapterInputError("column must be an Excel column label");
  }
  let columnNumber: number;
  try {
    columnNumber = columnLabelToNumber(input.column.trim());
  } catch (error) {
    if (error instanceof A1AddressError) throw new ExcelAdapterInputError(error.message);
    throw error;
  }
  const count = positiveInteger(input.count, "count");
  const endColumn = columnNumber + count - 1;
  if (endColumn > excelMaxColumns) {
    throw new ExcelAdapterInputError(
      `column plus count exceeds the Excel column limit ${excelMaxColumns}`,
    );
  }
  const column = columnNumberToLabel(columnNumber);
  const end = columnNumberToLabel(endColumn);
  return { sheet, column, count, address: `${column}:${end}` };
}

export function prepareRange(input: RangeStructureInput): RangeStructureInput {
  const sheet = requiredSheetName(input.sheet);
  if (typeof input.range !== "string" || input.range.length === 0) {
    throw new ExcelAdapterInputError("range must be a non-empty A1 range");
  }
  return { sheet, range: parseRangeAddress(input.range).address };
}

function requiredSheetName(value: unknown): string {
  if (typeof value !== "string" || value.trim().length === 0) {
    throw new ExcelAdapterInputError("sheet must be a non-empty name");
  }
  return value.trim();
}

function positiveInteger(value: unknown, path: string): number {
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1) {
    throw new ExcelAdapterInputError(`${path} must be a positive integer`);
  }
  return value;
}

function nonNegativeNumber(value: unknown, path: string): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value < 0) {
    throw new ExcelAdapterInputError(`${path} must be a non-negative finite number`);
  }
  return value;
}

function localAddress(address: string): string {
  const separator = address.lastIndexOf("!");
  return separator < 0 ? address : address.slice(separator + 1);
}

function rowResult(
  workbook: Excel.Workbook,
  sheet: Excel.Worksheet,
  range: Excel.Range,
  plan: RowStructurePlan,
): RowStructureResult {
  return {
    workbook: workbook.name,
    sheet: sheet.name,
    sheetId: sheet.id,
    address: localAddress(range.address),
    row: plan.row,
    count: plan.count,
  };
}

function columnResult(
  workbook: Excel.Workbook,
  sheet: Excel.Worksheet,
  range: Excel.Range,
  plan: ColumnStructurePlan,
): ColumnStructureResult {
  return {
    workbook: workbook.name,
    sheet: sheet.name,
    sheetId: sheet.id,
    address: localAddress(range.address),
    column: plan.column,
    count: plan.count,
  };
}
