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

interface RowPlan {
  readonly sheet: string;
  readonly row: number;
  readonly count: number;
  readonly address: string;
}

interface ColumnPlan {
  readonly sheet: string;
  readonly column: string;
  readonly count: number;
  readonly address: string;
}

export class OfficeStructureAdapter {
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

  async insertColumns(input: ColumnStructureInput): Promise<ColumnStructureResult> {
    return this.#modifyColumns(prepareColumns(input), "insert");
  }

  async deleteColumns(input: ColumnStructureInput): Promise<ColumnStructureResult> {
    return this.#modifyColumns(prepareColumns(input), "delete");
  }

  async #modifyRows(plan: RowPlan, operation: "insert" | "delete"): Promise<RowStructureResult> {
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
    plan: ColumnPlan,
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
}

function prepareRows(input: RowStructureInput): RowPlan {
  const sheet = requiredSheetName(input.sheet);
  const row = positiveInteger(input.row, "row");
  const count = positiveInteger(input.count, "count");
  const endRow = row + count - 1;
  if (endRow > excelMaxRows) {
    throw new ExcelAdapterInputError(`row plus count exceeds the Excel row limit ${excelMaxRows}`);
  }
  return { sheet, row, count, address: `${row}:${endRow}` };
}

function prepareColumns(input: ColumnStructureInput): ColumnPlan {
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

function localAddress(address: string): string {
  const separator = address.lastIndexOf("!");
  return separator < 0 ? address : address.slice(separator + 1);
}
