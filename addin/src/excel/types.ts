/** What the Excel layer accepts and returns. Transport and session fields stay outside. */
import type { Format, ToolCopyRange, ToolRecalculate } from "../bridge/protocol.generated";

type Matrix<Cell> = readonly (readonly Cell[])[];

export type PrimitiveCellValue = string | number | boolean | null;
export type ValueMatrix = Matrix<PrimitiveCellValue>;
/** null leaves that cell to the matching entry of the values matrix. */
export type FormulaMatrix = Matrix<string | null>;
export type NumberFormatMatrix = Matrix<string>;
export type RangeInclude = "values" | "formulas" | "number_formats" | "formatting";

export interface RangeShape {
  readonly address: string;
  readonly rowCount: number;
  readonly columnCount: number;
}

export interface SetRangeInput {
  readonly sheet: string;
  readonly range: string;
  readonly values?: ValueMatrix;
  readonly formulas?: FormulaMatrix;
  readonly numberFormats?: NumberFormatMatrix;
  readonly format?: Format;
}

/** The exact worksheet and cells a recovery snapshot was taken from. */
export interface SetRangeTarget {
  readonly sheetId: string;
  readonly address: string;
}

export interface SetRangeResult extends RangeShape {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly valueCells: number;
  readonly formulaCells: number;
  readonly numberFormatCells: number;
  readonly after: RangeShape & { readonly values: ValueMatrix };
}

export interface CopyRangeInput {
  readonly source: {
    readonly sheet: string;
    readonly range: string;
  };
  readonly destination: {
    readonly sheet: string;
    readonly range: string;
  };
  readonly mode?: NonNullable<ToolCopyRange["mode"]>;
}

export interface CopyRangeResult {
  readonly workbook: string;
  readonly mode: NonNullable<ToolCopyRange["mode"]>;
  readonly source: {
    readonly sheet: string;
    readonly sheetId: string;
    readonly address: string;
  };
  readonly destination: {
    readonly sheet: string;
    readonly sheetId: string;
    readonly address: string;
    readonly rowCount: number;
    readonly columnCount: number;
    readonly values: ValueMatrix;
  };
}

export interface RecalculateInput {
  readonly mode?: NonNullable<ToolRecalculate["mode"]>;
}

export interface RecalculateResult {
  readonly workbook: string;
  readonly mode: NonNullable<ToolRecalculate["mode"]>;
  readonly sheetCount: number;
}

export interface WorkbookContextOptions {
  readonly includeSelection: boolean;
  readonly includeObjects: boolean;
}

export interface WorkbookContextSheet {
  readonly id: string;
  readonly name: string;
  readonly position: number;
  readonly visibility: string;
  readonly usedRange: null | {
    readonly address: string;
    readonly rowCount: number;
    readonly columnCount: number;
  };
}

export interface WorkbookContextResult {
  readonly workbook: string;
  readonly activeSheet: string;
  readonly selection?: {
    readonly sheet: string;
    readonly address: string;
  };
  readonly sheets: readonly WorkbookContextSheet[];
  readonly tables?: readonly {
    readonly id: string;
    readonly name: string;
    readonly sheet: string;
  }[];
  readonly charts?: readonly {
    readonly id: string;
    readonly name: string;
    readonly sheet: string;
    readonly type: string;
  }[];
  readonly pivotTables?: readonly {
    readonly id: string;
    readonly name: string;
    readonly sheet: string;
  }[];
  readonly namedRanges?: readonly {
    readonly name: string;
    readonly scope: string;
    readonly sheet?: string;
  }[];
}

export interface RangeFormatting {
  readonly font: {
    readonly name: string | null;
    readonly size: number | null;
    readonly bold: boolean | null;
    readonly italic: boolean | null;
    readonly underline: string | null;
    readonly color: string | null;
  };
  readonly fill: {
    readonly color: string | null;
  };
  readonly horizontalAlignment: string | null;
  readonly verticalAlignment: string | null;
  readonly wrapText: boolean | null;
  readonly rowHeight?: number;
  readonly columnWidth?: number;
}

export interface GetRangeInput {
  readonly sheet: string;
  readonly range: string;
  readonly include: readonly RangeInclude[];
}

export interface GetRangeResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  /** Used-range geometry observed in the same Excel.run as this page. */
  readonly sheetGeometry: string | null;
  readonly address: string;
  readonly rowCount: number;
  readonly columnCount: number;
  readonly include: readonly RangeInclude[];
  readonly values?: readonly (readonly unknown[])[];
  readonly formulas?: readonly (readonly (string | null)[])[];
  readonly numberFormats?: NumberFormatMatrix;
  readonly formatting?: readonly (readonly RangeFormatting[])[];
}

export type FindCellType = "value" | "formula" | "format" | "error";

export interface FindCellScanInput {
  readonly sheet: string;
  readonly range: string;
  readonly type: FindCellType;
}

/** Internal bounded scan result; it is never returned directly over MCP. */
export interface FindCellScanResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly sheetGeometry: string | null;
  readonly address: string;
  readonly rowCount: number;
  readonly columnCount: number;
  readonly values?: readonly (readonly unknown[])[];
  readonly formulas?: readonly (readonly (string | null)[])[];
  readonly valueTypes?: readonly (readonly string[])[];
  readonly numberFormats?: NumberFormatMatrix;
  readonly formatting?: readonly (readonly RangeFormatting[])[];
}

export interface InspectFormulaInput {
  readonly sheet: string;
  readonly cell: string;
}

export type FormulaDependency =
  | {
      readonly status: "available";
      readonly scope: "direct";
      readonly ranges: readonly string[];
    }
  | {
      readonly status: "none";
      readonly scope: "direct";
      readonly ranges: readonly [];
    }
  | {
      readonly status: "unsupported";
      readonly scope: "direct";
      readonly limitation: {
        readonly code: "API_NOT_SUPPORTED";
        readonly message: string;
        readonly requirementSet: "ExcelApi 1.12" | "ExcelApi 1.13";
      };
    }
  | {
      readonly status: "error";
      readonly scope: "direct";
      readonly error: {
        readonly code: "OFFICEJS_ERROR";
        readonly message: string;
      };
    };

export interface InspectFormulaResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly cell: string;
  readonly formula: string | null;
  readonly isFormula: boolean;
  readonly value: PrimitiveCellValue;
  readonly valueType: string;
  readonly precedents: FormulaDependency;
  readonly dependents: FormulaDependency;
}

export interface SelectionResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly address: string;
  readonly rowCount: number;
  readonly columnCount: number;
  readonly values: readonly (readonly unknown[])[];
  /** Null marks a constant cell; formula strings are always A1 formulas. */
  readonly formulas: readonly (readonly (string | null)[])[];
  readonly numberFormats: NumberFormatMatrix;
  /** Uniform range-level metadata; null means the selection has mixed values. */
  readonly formatting: RangeFormatting;
}

export interface WorkbookAdapter {
  getWorkbookContext(options: WorkbookContextOptions): Promise<WorkbookContextResult>;
  getSelection(): Promise<SelectionResult>;
  getRange(input: GetRangeInput): Promise<GetRangeResult>;
  scanFindRange(input: FindCellScanInput): Promise<FindCellScanResult>;
  inspectFormula(input: InspectFormulaInput): Promise<InspectFormulaResult>;
  setRange(input: SetRangeInput, target?: SetRangeTarget): Promise<SetRangeResult>;
  copyRange(input: CopyRangeInput): Promise<CopyRangeResult>;
  recalculate(input: RecalculateInput): Promise<RecalculateResult>;
}
