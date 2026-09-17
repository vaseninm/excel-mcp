/**
 * Office.js execution boundary adapted from BuWH/open-excel
 * src/lib/adapters/officeWorkbook.ts at
 * 5bd3d3e4d3fd62bd997992b2e0a4003ecfb595eb.
 *
 * The donor's direct formulas/values split is retained, while this version
 * validates rectangular matrices, supports mixed formula/value targets and
 * protects literal strings that Excel would otherwise interpret as formulas
 * or consume as a text-prefix.
 * It is intentionally not registered in the public dispatcher yet.
 */
import { parseRangeAddress } from "./a1";
import { ExcelAdapterCapabilityError, ExcelAdapterInputError } from "./errors";
import {
  applyRangeFormatting,
  type PreparedRangeFormatting,
  prepareRangeFormatting,
  RangeFormattingInputError,
} from "./formatting";
import type {
  CopyRangeInput,
  CopyRangeResult,
  FindCellScanInput,
  FindCellScanResult,
  FormulaDependency,
  FormulaMatrix,
  GetRangeInput,
  GetRangeResult,
  InspectFormulaInput,
  InspectFormulaResult,
  NumberFormatMatrix,
  PrimitiveCellValue,
  RangeFormatting,
  RecalculateInput,
  RecalculateResult,
  SelectionResult,
  SetRangeInput,
  SetRangeResult,
  ValueMatrix,
  WorkbookAdapter,
  WorkbookContextOptions,
  WorkbookContextResult,
} from "./types";

const copyTypes = {
  all: "All",
  values: "Values",
  formulas: "Formulas",
  formats: "Formats",
} as const satisfies Record<NonNullable<CopyRangeInput["mode"]>, string>;

export { ExcelAdapterCapabilityError, ExcelAdapterInputError } from "./errors";

type ExcelBatchRunner = <T>(batch: (context: Excel.RequestContext) => Promise<T>) => Promise<T>;

export class OfficeWorkbookAdapter implements WorkbookAdapter {
  readonly kind = "office" as const;
  readonly label = "Excel Office.js host";
  readonly #run: ExcelBatchRunner;

  constructor(run?: ExcelBatchRunner) {
    this.#run = run ?? ((batch) => Excel.run(batch));
  }

  async getWorkbookContext(options: WorkbookContextOptions): Promise<WorkbookContextResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const activeSheet = workbook.worksheets.getActiveWorksheet();
      const worksheets = workbook.worksheets;
      const selection = options.includeSelection ? workbook.getSelectedRange() : undefined;
      const workbookNames = options.includeObjects ? workbook.names : undefined;

      workbook.load("name");
      activeSheet.load("name");
      worksheets.load("items/id,items/name,items/position,items/visibility");
      selection?.load("address");
      workbookNames?.load("items/name,items/scope,items/type");
      await context.sync();

      const sheetMetadata = worksheets.items.map((sheet) => {
        const usedRange = sheet.getUsedRangeOrNullObject();
        usedRange.load("address,rowCount,columnCount,isNullObject");
        if (!options.includeObjects) return { sheet, usedRange };

        const tables = sheet.tables;
        const charts = sheet.charts;
        const pivotTables = sheet.pivotTables;
        const namedItems = sheet.names;
        tables.load("items/id,items/name");
        charts.load("items/id,items/name,items/chartType");
        pivotTables.load("items/id,items/name");
        namedItems.load("items/name,items/scope,items/type");
        return { sheet, usedRange, tables, charts, pivotTables, namedItems };
      });
      await context.sync();

      const objects = options.includeObjects
        ? {
            tables: sheetMetadata.flatMap(({ sheet, tables }) =>
              (tables?.items ?? []).map((table) => ({
                id: table.id,
                name: table.name,
                sheet: sheet.name,
              })),
            ),
            charts: sheetMetadata.flatMap(({ sheet, charts }) =>
              (charts?.items ?? []).map((chart) => ({
                id: chart.id,
                name: chart.name,
                sheet: sheet.name,
                type: String(chart.chartType),
              })),
            ),
            pivotTables: sheetMetadata.flatMap(({ sheet, pivotTables }) =>
              (pivotTables?.items ?? []).map((pivotTable) => ({
                id: pivotTable.id,
                name: pivotTable.name,
                sheet: sheet.name,
              })),
            ),
            namedRanges: [
              ...(workbookNames?.items ?? [])
                .filter((item) => String(item.type) === "Range")
                .map((item) => ({ name: item.name, scope: String(item.scope) })),
              ...sheetMetadata.flatMap(({ sheet, namedItems }) =>
                (namedItems?.items ?? [])
                  .filter((item) => String(item.type) === "Range")
                  .map((item) => ({
                    name: item.name,
                    scope: String(item.scope),
                    sheet: sheet.name,
                  })),
              ),
            ],
          }
        : {};

      return {
        workbook: workbook.name,
        activeSheet: activeSheet.name,
        ...(selection === undefined
          ? {}
          : {
              selection: {
                sheet: activeSheet.name,
                address: localAddress(selection.address),
              },
            }),
        sheets: sheetMetadata.map(({ sheet, usedRange }) => ({
          id: sheet.id,
          name: sheet.name,
          position: sheet.position,
          visibility: String(sheet.visibility),
          usedRange: usedRange.isNullObject
            ? null
            : {
                address: localAddress(usedRange.address),
                rowCount: usedRange.rowCount,
                columnCount: usedRange.columnCount,
              },
        })),
        ...objects,
      };
    });
  }

  async getSelection(): Promise<SelectionResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const selection = workbook.getSelectedRange();
      const worksheet = selection.worksheet;
      if (
        typeof selection.getSpecialCellsOrNullObject !== "function" ||
        (typeof Office !== "undefined" &&
          !Office.context.requirements.isSetSupported("ExcelApi", "1.9"))
      ) {
        throw new ExcelAdapterCapabilityError(
          "Exact formula detection for get_selection requires ExcelApi 1.9",
        );
      }
      const formulaAreas = selection.getSpecialCellsOrNullObject("Formulas");
      const format = selection.format;

      workbook.load("name");
      worksheet.load("name");
      selection.load(
        "address,rowIndex,columnIndex,rowCount,columnCount,values,formulas,numberFormat",
      );
      formulaAreas.load("isNullObject");
      loadRangeFormatting(format);
      await context.sync();

      let formulaRanges: readonly Excel.Range[] = [];
      if (!formulaAreas.isNullObject) {
        formulaAreas.areas.load(
          "items/rowIndex,items/columnIndex,items/rowCount,items/columnCount",
        );
        await context.sync();
        formulaRanges = formulaAreas.areas.items;
      }

      return {
        workbook: workbook.name,
        sheet: worksheet.name,
        address: localAddress(selection.address),
        rowCount: selection.rowCount,
        columnCount: selection.columnCount,
        values: cloneMatrix(selection.values),
        formulas: exactFormulaMatrix(selection, formulaRanges),
        numberFormats: cloneMatrix(selection.numberFormat),
        formatting: readRangeFormatting(format),
      };
    });
  }

  async getRange(input: GetRangeInput): Promise<GetRangeResult> {
    const target = parseRangeAddress(input.range);
    const included = new Set(input.include);
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItem(input.sheet);
      const range = worksheet.getRange(target.address);
      const usedRange = worksheet.getUsedRangeOrNullObject(true);
      const loadProperties = ["address", "rowIndex", "columnIndex", "rowCount", "columnCount"];
      if (included.has("values")) loadProperties.push("values");
      if (included.has("formulas")) loadProperties.push("formulas");
      if (included.has("number_formats")) loadProperties.push("numberFormat");

      const formulaAreas = included.has("formulas") ? exactFormulaAreas(range) : undefined;
      const formatting = included.has("formatting")
        ? Array.from({ length: target.rowCount }, (_, row) =>
            Array.from(
              { length: target.columnCount },
              (_, column) => range.getCell(row, column).format,
            ),
          )
        : undefined;
      workbook.load("name");
      worksheet.load("id,name");
      usedRange.load("isNullObject,address");
      range.load(loadProperties.join(","));
      formulaAreas?.load("isNullObject");
      for (const row of formatting ?? []) {
        for (const format of row) loadRangeFormatting(format);
      }
      await context.sync();

      let formulaRanges: readonly Excel.Range[] = [];
      if (formulaAreas && !formulaAreas.isNullObject) {
        formulaAreas.areas.load(
          "items/rowIndex,items/columnIndex,items/rowCount,items/columnCount",
        );
        await context.sync();
        formulaRanges = formulaAreas.areas.items;
      }

      return {
        workbook: workbook.name,
        sheet: worksheet.name,
        sheetId: worksheet.id,
        sheetGeometry: usedRange.isNullObject ? null : localAddress(usedRange.address),
        address: localAddress(range.address),
        rowCount: range.rowCount,
        columnCount: range.columnCount,
        include: [...input.include],
        ...(included.has("values") ? { values: cloneMatrix(range.values) } : {}),
        ...(included.has("formulas") ? { formulas: exactFormulaMatrix(range, formulaRanges) } : {}),
        ...(included.has("number_formats")
          ? { numberFormats: cloneMatrix(range.numberFormat) }
          : {}),
        ...(formatting
          ? { formatting: formatting.map((row) => row.map(readRangeFormatting)) }
          : {}),
      };
    });
  }

  async scanFindRange(input: FindCellScanInput): Promise<FindCellScanResult> {
    const target = parseRangeAddress(input.range);
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItem(input.sheet);
      const range = worksheet.getRange(target.address);
      // Formatting is itself searchable, so this geometry must include cells
      // used only by formatting and match getWorkbookContext's find index.
      const usedRange = worksheet.getUsedRangeOrNullObject();
      const loadProperties = ["address", "rowIndex", "columnIndex", "rowCount", "columnCount"];
      if (input.type === "value" || input.type === "error") loadProperties.push("values");
      if (input.type === "formula") loadProperties.push("formulas");
      if (input.type === "error") loadProperties.push("valueTypes");
      if (input.type === "format") loadProperties.push("numberFormat");

      const formulaAreas = input.type === "formula" ? exactFormulaAreas(range) : undefined;
      const formatting =
        input.type === "format"
          ? Array.from({ length: target.rowCount }, (_, row) =>
              Array.from(
                { length: target.columnCount },
                (_, column) => range.getCell(row, column).format,
              ),
            )
          : undefined;
      workbook.load("name");
      worksheet.load("id,name");
      usedRange.load("isNullObject,address");
      range.load(loadProperties.join(","));
      formulaAreas?.load("isNullObject");
      for (const row of formatting ?? []) {
        for (const format of row) loadRangeFormatting(format);
      }
      await context.sync();

      let formulaRanges: readonly Excel.Range[] = [];
      if (formulaAreas && !formulaAreas.isNullObject) {
        formulaAreas.areas.load(
          "items/rowIndex,items/columnIndex,items/rowCount,items/columnCount",
        );
        await context.sync();
        formulaRanges = formulaAreas.areas.items;
      }

      return {
        workbook: workbook.name,
        sheet: worksheet.name,
        sheetId: worksheet.id,
        sheetGeometry: usedRange.isNullObject ? null : localAddress(usedRange.address),
        address: localAddress(range.address),
        rowCount: range.rowCount,
        columnCount: range.columnCount,
        ...(input.type === "value" || input.type === "error"
          ? { values: cloneMatrix(range.values) }
          : {}),
        ...(input.type === "formula" ? { formulas: exactFormulaMatrix(range, formulaRanges) } : {}),
        ...(input.type === "error"
          ? { valueTypes: range.valueTypes.map((row) => row.map(String)) }
          : {}),
        ...(input.type === "format"
          ? {
              numberFormats: cloneMatrix(range.numberFormat),
              formatting: formatting?.map((row) => row.map(readRangeFormatting)) ?? [],
            }
          : {}),
      };
    });
  }

  async inspectFormula(input: InspectFormulaInput): Promise<InspectFormulaResult> {
    const target = parseRangeAddress(input.cell);
    if (target.rowCount !== 1 || target.columnCount !== 1) {
      throw new ExcelAdapterInputError("inspect_formula cell must identify exactly one cell");
    }

    const base = await this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItem(input.sheet);
      const range = worksheet.getRange(target.address);
      const formulaAreas = exactFormulaAreas(range);

      workbook.load("name");
      worksheet.load("id,name");
      range.load("address,rowIndex,columnIndex,rowCount,columnCount,values,formulas,valueTypes");
      formulaAreas.load("isNullObject");
      await context.sync();

      let formulaRanges: readonly Excel.Range[] = [];
      if (!formulaAreas.isNullObject) {
        formulaAreas.areas.load(
          "items/rowIndex,items/columnIndex,items/rowCount,items/columnCount",
        );
        await context.sync();
        formulaRanges = formulaAreas.areas.items;
      }

      if (range.rowCount !== 1 || range.columnCount !== 1) {
        throw new Error("Excel returned non-cell geometry for inspect_formula");
      }
      const value = primitiveCellValue(range.values[0]?.[0]);
      const valueType = range.valueTypes[0]?.[0];
      if (typeof valueType !== "string" || valueType.length === 0) {
        throw new Error("Excel returned inspect_formula without a value type");
      }
      const formula = exactFormulaMatrix(range, formulaRanges)[0]?.[0] ?? null;
      return {
        workbook: workbook.name,
        sheet: worksheet.name,
        sheetId: worksheet.id,
        cell: localAddress(range.address),
        formula,
        isFormula: formula !== null,
        value,
        valueType,
      };
    });

    const precedents = await this.#inspectFormulaDependency(input, target.address, "precedents");
    const dependents = await this.#inspectFormulaDependency(input, target.address, "dependents");
    return { ...base, precedents, dependents };
  }

  async #inspectFormulaDependency(
    input: InspectFormulaInput,
    address: string,
    direction: "precedents" | "dependents",
  ): Promise<FormulaDependency> {
    const requirementSet = direction === "precedents" ? "ExcelApi 1.12" : "ExcelApi 1.13";
    const requirementVersion = direction === "precedents" ? "1.12" : "1.13";
    const label = direction === "precedents" ? "Direct precedents" : "Direct dependents";
    if (!supportsExcelApi(requirementVersion)) {
      return unsupportedDependency(label, requirementSet);
    }

    try {
      return await this.#run(async (context) => {
        const worksheet = context.workbook.worksheets.getItem(input.sheet);
        const range = worksheet.getRange(address);
        const method =
          direction === "precedents" ? range.getDirectPrecedents : range.getDirectDependents;
        if (typeof method !== "function") {
          return unsupportedDependency(label, requirementSet);
        }

        const areas = method.call(range);
        areas.load("addresses");
        await context.sync();
        const ranges = areas.addresses.filter(
          (dependencyAddress): dependencyAddress is string =>
            typeof dependencyAddress === "string" && dependencyAddress.length > 0,
        );
        return ranges.length === 0
          ? { status: "none", scope: "direct", ranges: [] }
          : { status: "available", scope: "direct", ranges };
      });
    } catch (error) {
      if (officeErrorCode(error) === "ItemNotFound") {
        return { status: "none", scope: "direct", ranges: [] };
      }
      return {
        status: "error",
        scope: "direct",
        error: {
          code: "OFFICEJS_ERROR",
          message: `${label} lookup failed: ${errorMessage(error)}`,
        },
      };
    }
  }

  async setRange(input: SetRangeInput): Promise<SetRangeResult> {
    const plan = prepareSetRange(input);
    return this.#run(async (context) => {
      const worksheet = context.workbook.worksheets.getItem(plan.sheet);
      const range = worksheet.getRange(plan.address);

      if (plan.values) range.values = plan.values;
      if (plan.formulas) {
        if (plan.formulaCells === plan.rowCount * plan.columnCount) {
          range.formulas = plan.formulas as string[][];
        } else {
          for (let row = 0; row < plan.rowCount; row += 1) {
            for (let column = 0; column < plan.columnCount; column += 1) {
              const formula = plan.formulas[row]?.[column];
              if (formula !== null && formula !== undefined) {
                range.getCell(row, column).formulas = [[formula]];
              }
            }
          }
        }
      }
      if (plan.numberFormats) range.numberFormat = plan.numberFormats;
      if (plan.formatting)
        applyRangeFormatting(range, plan.formatting, plan.rowCount, plan.columnCount);

      await context.sync();
      context.workbook.load("name");
      worksheet.load("id,name");
      range.load("address,rowCount,columnCount,values");
      await context.sync();
      const afterAddress = parseRangeAddress(localAddress(range.address)).address;
      if (
        afterAddress !== plan.address ||
        range.rowCount !== plan.rowCount ||
        range.columnCount !== plan.columnCount
      ) {
        throw new Error("Excel returned unexpected set_range after-read geometry");
      }
      const afterValues = validateAfterValues(range.values, plan.rowCount, plan.columnCount);
      return {
        workbook: context.workbook.name,
        sheet: worksheet.name,
        sheetId: worksheet.id,
        address: plan.address,
        rowCount: plan.rowCount,
        columnCount: plan.columnCount,
        valueCells: plan.valueCells,
        formulaCells: plan.formulaCells,
        numberFormatCells:
          plan.numberFormats === undefined && plan.formatting?.numberFormat === undefined
            ? 0
            : plan.rowCount * plan.columnCount,
        after: {
          address: afterAddress,
          rowCount: range.rowCount,
          columnCount: range.columnCount,
          values: afterValues,
        },
      };
    });
  }

  async copyRange(input: CopyRangeInput): Promise<CopyRangeResult> {
    const plan = prepareCopyRange(input);
    if (!supportsExcelApi("1.9")) {
      throw new ExcelAdapterCapabilityError("Native range copy requires ExcelApi 1.9");
    }
    return this.#run(async (context) => {
      const sourceSheet = context.workbook.worksheets.getItem(plan.source.sheet);
      const destinationSheet = context.workbook.worksheets.getItem(plan.destination.sheet);
      const source = sourceSheet.getRange(plan.source.address);
      const destination = destinationSheet.getRange(plan.destination.address);
      destination.copyFrom(source, plan.copyType as Excel.RangeCopyType, false, false);
      await context.sync();

      context.workbook.load("name");
      sourceSheet.load("id,name");
      destinationSheet.load("id,name");
      destination.load("address,rowCount,columnCount,values");
      await context.sync();
      const destinationAddress = parseRangeAddress(localAddress(destination.address)).address;
      if (
        destinationAddress !== plan.destination.address ||
        destination.rowCount !== plan.destination.rowCount ||
        destination.columnCount !== plan.destination.columnCount
      ) {
        throw new Error("Excel returned unexpected copy_range destination geometry");
      }
      const values = validateAfterValues(
        destination.values,
        destination.rowCount,
        destination.columnCount,
        "copy_range",
      );
      return {
        workbook: context.workbook.name,
        mode: plan.mode,
        source: {
          sheet: sourceSheet.name,
          sheetId: sourceSheet.id,
          address: plan.source.address,
        },
        destination: {
          sheet: destinationSheet.name,
          sheetId: destinationSheet.id,
          address: destinationAddress,
          rowCount: destination.rowCount,
          columnCount: destination.columnCount,
          values,
        },
      };
    });
  }

  async recalculate(input: RecalculateInput): Promise<RecalculateResult> {
    const mode = recalculateMode(input.mode);
    if (!supportsExcelApi("1.6")) {
      throw new ExcelAdapterCapabilityError("Workbook recalculation requires ExcelApi 1.6");
    }
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheets = workbook.worksheets;
      workbook.load("name");
      worksheets.load("items/id,items/name");
      await context.sync();

      for (const worksheet of worksheets.items) worksheet.calculate(mode === "full");
      await context.sync();
      return {
        workbook: workbook.name,
        mode,
        sheetCount: worksheets.items.length,
      };
    });
  }
}

function recalculateMode(value: RecalculateInput["mode"]): RecalculateResult["mode"] {
  if (value === undefined || value === "workbook") return "workbook";
  if (value === "full") return value;
  throw new ExcelAdapterInputError("recalculate mode must be workbook or full");
}

interface CopyRangePlan {
  readonly source: { readonly sheet: string; readonly address: string };
  readonly destination: {
    readonly sheet: string;
    readonly address: string;
    readonly rowCount: number;
    readonly columnCount: number;
  };
  readonly mode: NonNullable<CopyRangeInput["mode"]>;
  readonly copyType: string;
}

export function validateCopyRangeInput(input: CopyRangeInput): void {
  prepareCopyRange(input);
}

function prepareCopyRange(input: CopyRangeInput): CopyRangePlan {
  const sourceSheet = requiredSheet(input.source?.sheet, "source.sheet");
  const destinationSheet = requiredSheet(input.destination?.sheet, "destination.sheet");
  const source = requiredRange(input.source?.range, "source.range");
  const destination = requiredRange(input.destination?.range, "destination.range");
  const mode = input.mode ?? "all";
  if (!Object.hasOwn(copyTypes, mode)) {
    throw new ExcelAdapterInputError("copy_range mode is not supported");
  }
  return {
    source: { sheet: sourceSheet, address: source.address },
    destination: {
      sheet: destinationSheet,
      address: destination.address,
      rowCount: destination.rowCount,
      columnCount: destination.columnCount,
    },
    mode,
    copyType: copyTypes[mode],
  };
}

function requiredSheet(value: unknown, path: string): string {
  if (typeof value !== "string" || value.trim().length === 0) {
    throw new ExcelAdapterInputError(`${path} must be a non-empty name`);
  }
  return value;
}

function requiredRange(value: unknown, path: string): ReturnType<typeof parseRangeAddress> {
  if (typeof value !== "string" || value.length === 0) {
    throw new ExcelAdapterInputError(`${path} must be a non-empty A1 range`);
  }
  return parseRangeAddress(value);
}

interface SetRangePlan {
  readonly sheet: string;
  readonly address: string;
  readonly rowCount: number;
  readonly columnCount: number;
  readonly values?: PrimitiveCellValue[][];
  readonly formulas?: (string | null)[][];
  readonly numberFormats?: string[][];
  readonly formatting?: PreparedRangeFormatting;
  readonly valueCells: number;
  readonly formulaCells: number;
}

export function validateSetRangeInput(input: SetRangeInput): void {
  prepareSetRange(input);
}

function prepareSetRange(input: SetRangeInput): SetRangePlan {
  if (typeof input.sheet !== "string" || input.sheet.trim().length === 0) {
    throw new ExcelAdapterInputError("sheet must be a non-empty name");
  }
  const target = parseRangeAddress(input.range);
  if (
    input.values === undefined &&
    input.formulas === undefined &&
    input.numberFormats === undefined &&
    input.format === undefined
  ) {
    throw new ExcelAdapterInputError(
      "set_range requires values, formulas, number_formats, or format",
    );
  }

  const values =
    input.values === undefined
      ? undefined
      : validateValues(input.values, target.rowCount, target.columnCount);
  const formulas =
    input.formulas === undefined
      ? undefined
      : validateFormulas(input.formulas, target.rowCount, target.columnCount, values !== undefined);
  const numberFormats =
    input.numberFormats === undefined
      ? undefined
      : validateNumberFormats(input.numberFormats, target.rowCount, target.columnCount);
  let formatting: PreparedRangeFormatting | undefined;
  if (input.format !== undefined) {
    try {
      formatting = prepareRangeFormatting(input.format);
    } catch (error) {
      if (error instanceof RangeFormattingInputError) {
        throw new ExcelAdapterInputError(error.message);
      }
      throw error;
    }
  }
  if (numberFormats !== undefined && formatting?.numberFormat !== undefined) {
    throw new ExcelAdapterInputError(
      "number_formats conflicts with the scalar format.number_format",
    );
  }
  let formulaCells = 0;
  for (const row of formulas ?? []) {
    for (const formula of row) if (formula !== null) formulaCells += 1;
  }

  return {
    sheet: input.sheet,
    address: target.address,
    rowCount: target.rowCount,
    columnCount: target.columnCount,
    ...(values === undefined ? {} : { values }),
    ...(formulas === undefined ? {} : { formulas }),
    ...(numberFormats === undefined ? {} : { numberFormats }),
    ...(formatting === undefined ? {} : { formatting }),
    valueCells: values === undefined ? 0 : target.rowCount * target.columnCount - formulaCells,
    formulaCells,
  };
}

function validateNumberFormats(
  matrix: NumberFormatMatrix,
  rows: number,
  columns: number,
): string[][] {
  validateMatrixShape("number_formats", matrix, rows, columns);
  return matrix.map((row, rowIndex) =>
    row.map((format, columnIndex) => {
      if (typeof format !== "string" || format.length > 1024) {
        throw new ExcelAdapterInputError(
          `number_formats[${rowIndex}][${columnIndex}] must be a string of at most 1024 characters`,
        );
      }
      return format;
    }),
  );
}

function validateValues(
  matrix: ValueMatrix,
  rows: number,
  columns: number,
): PrimitiveCellValue[][] {
  validateMatrixShape("values", matrix, rows, columns);
  return matrix.map((row, rowIndex) =>
    row.map((value, columnIndex) => {
      if (
        value !== null &&
        typeof value !== "string" &&
        typeof value !== "number" &&
        typeof value !== "boolean"
      ) {
        throw new ExcelAdapterInputError(
          `values[${rowIndex}][${columnIndex}] is not a primitive cell value`,
        );
      }
      if (typeof value === "number" && !Number.isFinite(value)) {
        throw new ExcelAdapterInputError(
          `values[${rowIndex}][${columnIndex}] must be a finite number`,
        );
      }
      return escapeFormulaLikeLiteral(value);
    }),
  );
}

function validateFormulas(
  matrix: FormulaMatrix,
  rows: number,
  columns: number,
  hasValues: boolean,
): (string | null)[][] {
  validateMatrixShape("formulas", matrix, rows, columns);
  return matrix.map((row, rowIndex) =>
    row.map((formula, columnIndex) => {
      if (formula === null) {
        if (!hasValues) {
          throw new ExcelAdapterInputError(
            `formulas[${rowIndex}][${columnIndex}] is null without a matching values matrix`,
          );
        }
        return null;
      }
      if (typeof formula !== "string" || !formula.startsWith("=")) {
        throw new ExcelAdapterInputError(
          `formulas[${rowIndex}][${columnIndex}] must start with = or be null`,
        );
      }
      return formula;
    }),
  );
}

function validateMatrixShape(
  name: string,
  matrix: readonly (readonly unknown[])[],
  rows: number,
  columns: number,
): void {
  if (!Array.isArray(matrix) || matrix.length !== rows) {
    throw new ExcelAdapterInputError(`${name} must contain exactly ${rows} rows`);
  }
  for (let row = 0; row < matrix.length; row += 1) {
    if (!Array.isArray(matrix[row]) || matrix[row]?.length !== columns) {
      throw new ExcelAdapterInputError(`${name}[${row}] must contain exactly ${columns} columns`);
    }
  }
}

function validateAfterValues(
  matrix: unknown,
  rows: number,
  columns: number,
  operation = "set_range",
): PrimitiveCellValue[][] {
  if (!Array.isArray(matrix) || matrix.length !== rows) {
    throw new Error(`Excel returned an invalid ${operation} after-read values matrix`);
  }
  return matrix.map((row) => {
    if (!Array.isArray(row) || row.length !== columns) {
      throw new Error(`Excel returned an invalid ${operation} after-read values matrix`);
    }
    return row.map((value) => {
      if (
        value === null ||
        typeof value === "string" ||
        typeof value === "boolean" ||
        (typeof value === "number" && Number.isFinite(value))
      ) {
        return value;
      }
      throw new Error(`Excel returned a non-scalar ${operation} after-read value`);
    });
  });
}

/**
 * Range.values treats leading +, - and = as formulas and consumes a leading
 * apostrophe as its text-prefix. Prefixing either case with one apostrophe
 * preserves the caller's exact literal and is verified again in G1.
 */
function escapeFormulaLikeLiteral(value: PrimitiveCellValue): PrimitiveCellValue {
  return typeof value === "string" && /^['+=-]/.test(value) ? `'${value}` : value;
}

function localAddress(address: string): string {
  const separator = address.lastIndexOf("!");
  return separator < 0 ? address : address.slice(separator + 1);
}

function cloneMatrix<T>(matrix: readonly (readonly T[])[]): T[][] {
  return matrix.map((row) => [...row]);
}

function primitiveCellValue(value: unknown): PrimitiveCellValue {
  if (
    value === null ||
    typeof value === "string" ||
    typeof value === "boolean" ||
    (typeof value === "number" && Number.isFinite(value))
  ) {
    return value;
  }
  throw new Error("Excel returned a non-scalar inspect_formula value");
}

function supportsExcelApi(version: "1.6" | "1.9" | "1.12" | "1.13"): boolean {
  return (
    typeof Office === "undefined" || Office.context.requirements.isSetSupported("ExcelApi", version)
  );
}

function unsupportedDependency(
  label: string,
  requirementSet: "ExcelApi 1.12" | "ExcelApi 1.13",
): FormulaDependency {
  return {
    status: "unsupported",
    scope: "direct",
    limitation: {
      code: "API_NOT_SUPPORTED",
      message: `${label} require ${requirementSet}`,
      requirementSet,
    },
  };
}

function officeErrorCode(error: unknown): string | undefined {
  if (typeof error !== "object" || error === null || !("code" in error)) return undefined;
  return typeof error.code === "string" ? error.code : undefined;
}

function errorMessage(error: unknown): string {
  return error instanceof Error && error.message.length > 0
    ? error.message
    : "unknown Office.js error";
}

function exactFormulaAreas(range: Excel.Range): Excel.RangeAreas {
  if (
    typeof range.getSpecialCellsOrNullObject !== "function" ||
    (typeof Office !== "undefined" &&
      !Office.context.requirements.isSetSupported("ExcelApi", "1.9"))
  ) {
    throw new ExcelAdapterCapabilityError("Exact formula detection requires ExcelApi 1.9");
  }
  return range.getSpecialCellsOrNullObject("Formulas");
}

function loadRangeFormatting(format: Excel.RangeFormat): void {
  format.load("horizontalAlignment,verticalAlignment,wrapText,rowHeight,columnWidth");
  format.font.load("name,size,bold,italic,underline,color");
  format.fill.load("color");
}

function readRangeFormatting(format: Excel.RangeFormat): RangeFormatting {
  const rowHeight = nullableNumber(format.rowHeight);
  const columnWidth = nullableNumber(format.columnWidth);
  return {
    font: {
      name: nullableString(format.font.name),
      size: nullableNumber(format.font.size),
      bold: nullableBoolean(format.font.bold),
      italic: nullableBoolean(format.font.italic),
      underline: nullableString(format.font.underline),
      color: nullableString(format.font.color),
    },
    fill: { color: nullableString(format.fill.color) },
    horizontalAlignment: nullableString(format.horizontalAlignment),
    verticalAlignment: nullableString(format.verticalAlignment),
    wrapText: nullableBoolean(format.wrapText),
    ...(rowHeight === null ? {} : { rowHeight }),
    ...(columnWidth === null ? {} : { columnWidth }),
  };
}

function nullableString(value: unknown): string | null {
  return typeof value === "string" ? value : null;
}

function nullableNumber(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function nullableBoolean(value: unknown): boolean | null {
  return typeof value === "boolean" ? value : null;
}

function exactFormulaMatrix(
  selection: Excel.Range,
  formulaRanges: readonly Excel.Range[],
): (string | null)[][] {
  const mask = Array.from({ length: selection.rowCount }, () =>
    Array.from({ length: selection.columnCount }, () => false),
  );
  for (const range of formulaRanges) {
    const firstRow = range.rowIndex - selection.rowIndex;
    const firstColumn = range.columnIndex - selection.columnIndex;
    for (let row = firstRow; row < firstRow + range.rowCount; row += 1) {
      for (let column = firstColumn; column < firstColumn + range.columnCount; column += 1) {
        const cell = mask[row];
        if (cell?.[column] === undefined) {
          throw new Error("Excel returned a formula area outside the selected range");
        }
        cell[column] = true;
      }
    }
  }
  return selection.formulas.map((row, rowIndex) =>
    row.map((formula, columnIndex) => {
      if (mask[rowIndex]?.[columnIndex] !== true) return null;
      if (typeof formula !== "string" || !formula.startsWith("=")) {
        throw new Error("Excel returned a formula cell without an A1 formula string");
      }
      return formula;
    }),
  );
}
