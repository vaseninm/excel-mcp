import type { Border, Font, Format } from "../bridge/protocol.generated";

export class RangeFormattingInputError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "RangeFormattingInputError";
  }
}

interface PreparedFont {
  readonly name?: string;
  readonly size?: number;
  readonly bold?: boolean;
  readonly italic?: boolean;
  readonly underline?: string;
  readonly color?: string;
}

interface PreparedBorder {
  readonly edge: string;
  readonly style?: string;
  readonly color?: string;
  readonly weight?: string;
}

export interface PreparedRangeFormatting {
  readonly font?: PreparedFont;
  readonly fill?: string;
  readonly numberFormat?: string;
  readonly horizontalAlignment?: string;
  readonly verticalAlignment?: string;
  readonly wrapText?: boolean;
  readonly borders?: readonly PreparedBorder[];
  readonly rowHeight?: number;
  readonly columnWidth?: number;
  readonly autofitRows?: true;
  readonly autofitColumns?: true;
}

const formatKeys = new Set([
  "font",
  "fill",
  "number_format",
  "horizontal_alignment",
  "vertical_alignment",
  "wrap_text",
  "borders",
  "row_height",
  "column_width",
  "autofit_rows",
  "autofit_columns",
]);
const fontKeys = new Set(["name", "size", "bold", "italic", "underline", "color"]);
const borderKeys = new Set(["edge", "style", "color", "weight"]);

const underlineStyles = {
  none: "None",
  single: "Single",
  double: "Double",
  single_accountant: "SingleAccountant",
  double_accountant: "DoubleAccountant",
} as const satisfies Record<NonNullable<Font["underline"]>, string>;

const horizontalAlignments = {
  general: "General",
  left: "Left",
  center: "Center",
  right: "Right",
  fill: "Fill",
  justify: "Justify",
  center_across_selection: "CenterAcrossSelection",
  distributed: "Distributed",
} as const satisfies Record<NonNullable<Format["horizontal_alignment"]>, string>;

const verticalAlignments = {
  top: "Top",
  center: "Center",
  bottom: "Bottom",
  justify: "Justify",
  distributed: "Distributed",
} as const satisfies Record<NonNullable<Format["vertical_alignment"]>, string>;

const borderEdges = {
  top: "EdgeTop",
  bottom: "EdgeBottom",
  left: "EdgeLeft",
  right: "EdgeRight",
  inside_horizontal: "InsideHorizontal",
  inside_vertical: "InsideVertical",
  diagonal_down: "DiagonalDown",
  diagonal_up: "DiagonalUp",
} as const satisfies Record<Border["edge"], string>;

const borderStyles = {
  none: "None",
  continuous: "Continuous",
  dash: "Dash",
  dash_dot: "DashDot",
  dash_dot_dot: "DashDotDot",
  dot: "Dot",
  double: "Double",
  slant_dash_dot: "SlantDashDot",
} as const satisfies Record<string, string>;

const borderWeights = {
  hairline: "Hairline",
  thin: "Thin",
  medium: "Medium",
  thick: "Thick",
} as const satisfies Record<NonNullable<Border["weight"]>, string>;

export function prepareRangeFormatting(input: Format): PreparedRangeFormatting {
  const record = plainRecord(input, "format");
  assertKnownKeys(record, formatKeys, "format");
  if (Object.keys(record).length === 0) {
    throw new RangeFormattingInputError("format must contain at least one property");
  }

  const font = input.font === undefined ? undefined : prepareFont(input.font);
  const borders = input.borders === undefined ? undefined : prepareBorders(input.borders);
  const fill = input.fill === undefined ? undefined : nonEmptyString(input.fill, "format.fill");
  const numberFormat =
    input.number_format === undefined
      ? undefined
      : stringValue(input.number_format, "format.number_format");
  const rowHeight =
    input.row_height === undefined
      ? undefined
      : nonNegativeNumber(input.row_height, "format.row_height");
  const columnWidth =
    input.column_width === undefined
      ? undefined
      : nonNegativeNumber(input.column_width, "format.column_width");
  const autofitRows = autofitValue(input.autofit_rows, "format.autofit_rows");
  const autofitColumns = autofitValue(input.autofit_columns, "format.autofit_columns");
  if (rowHeight !== undefined && autofitRows) {
    throw new RangeFormattingInputError("format.row_height conflicts with format.autofit_rows");
  }
  if (columnWidth !== undefined && autofitColumns) {
    throw new RangeFormattingInputError(
      "format.column_width conflicts with format.autofit_columns",
    );
  }

  return {
    ...(font === undefined ? {} : { font }),
    ...(fill === undefined ? {} : { fill }),
    ...(numberFormat === undefined ? {} : { numberFormat }),
    ...(input.horizontal_alignment === undefined
      ? {}
      : {
          horizontalAlignment: enumValue(
            horizontalAlignments,
            input.horizontal_alignment,
            "format.horizontal_alignment",
          ),
        }),
    ...(input.vertical_alignment === undefined
      ? {}
      : {
          verticalAlignment: enumValue(
            verticalAlignments,
            input.vertical_alignment,
            "format.vertical_alignment",
          ),
        }),
    ...(input.wrap_text === undefined
      ? {}
      : { wrapText: booleanValue(input.wrap_text, "format.wrap_text") }),
    ...(borders === undefined ? {} : { borders }),
    ...(rowHeight === undefined ? {} : { rowHeight }),
    ...(columnWidth === undefined ? {} : { columnWidth }),
    ...(autofitRows ? { autofitRows } : {}),
    ...(autofitColumns ? { autofitColumns } : {}),
  };
}

export function applyRangeFormatting(
  range: Excel.Range,
  formatting: PreparedRangeFormatting,
  rows: number,
  columns: number,
): void {
  const target = range.format;
  if (formatting.font) {
    if (formatting.font.name !== undefined) target.font.name = formatting.font.name;
    if (formatting.font.size !== undefined) target.font.size = formatting.font.size;
    if (formatting.font.bold !== undefined) target.font.bold = formatting.font.bold;
    if (formatting.font.italic !== undefined) target.font.italic = formatting.font.italic;
    if (formatting.font.underline !== undefined)
      target.font.underline = formatting.font.underline as Excel.RangeUnderlineStyle;
    if (formatting.font.color !== undefined) target.font.color = formatting.font.color;
  }
  if (formatting.fill !== undefined) target.fill.color = formatting.fill;
  if (formatting.numberFormat !== undefined) {
    range.numberFormat = Array.from({ length: rows }, () =>
      Array.from({ length: columns }, () => formatting.numberFormat as string),
    );
  }
  if (formatting.horizontalAlignment !== undefined)
    target.horizontalAlignment = formatting.horizontalAlignment as Excel.HorizontalAlignment;
  if (formatting.verticalAlignment !== undefined)
    target.verticalAlignment = formatting.verticalAlignment as Excel.VerticalAlignment;
  if (formatting.wrapText !== undefined) target.wrapText = formatting.wrapText;
  for (const border of formatting.borders ?? []) {
    const targetBorder = target.borders.getItem(border.edge as Excel.BorderIndex);
    if (border.style !== undefined) targetBorder.style = border.style as Excel.BorderLineStyle;
    if (border.color !== undefined) targetBorder.color = border.color;
    if (border.weight !== undefined) targetBorder.weight = border.weight as Excel.BorderWeight;
  }
  if (formatting.rowHeight !== undefined) target.rowHeight = formatting.rowHeight;
  if (formatting.columnWidth !== undefined) target.columnWidth = formatting.columnWidth;
  if (formatting.autofitRows) target.autofitRows();
  if (formatting.autofitColumns) target.autofitColumns();
}

function prepareFont(input: Font): PreparedFont {
  const record = plainRecord(input, "format.font");
  assertKnownKeys(record, fontKeys, "format.font");
  if (Object.keys(record).length === 0) {
    throw new RangeFormattingInputError("format.font must contain at least one property");
  }
  return {
    ...(input.name === undefined ? {} : { name: nonEmptyString(input.name, "format.font.name") }),
    ...(input.size === undefined ? {} : { size: positiveNumber(input.size, "format.font.size") }),
    ...(input.bold === undefined ? {} : { bold: booleanValue(input.bold, "format.font.bold") }),
    ...(input.italic === undefined
      ? {}
      : { italic: booleanValue(input.italic, "format.font.italic") }),
    ...(input.underline === undefined
      ? {}
      : {
          underline: enumValue(underlineStyles, input.underline, "format.font.underline"),
        }),
    ...(input.color === undefined
      ? {}
      : { color: nonEmptyString(input.color, "format.font.color") }),
  };
}

function prepareBorders(input: readonly Border[]): readonly PreparedBorder[] {
  if (!Array.isArray(input) || input.length === 0) {
    throw new RangeFormattingInputError("format.borders must be a non-empty array");
  }
  const seen = new Set<string>();
  return input.map((border, index) => {
    const path = `format.borders[${index}]`;
    const record = plainRecord(border, path);
    assertKnownKeys(record, borderKeys, path);
    const edge = enumValue(borderEdges, border.edge, `${path}.edge`);
    if (seen.has(edge)) throw new RangeFormattingInputError(`${path}.edge is duplicated`);
    seen.add(edge);
    if (border.style === undefined && border.color === undefined && border.weight === undefined) {
      throw new RangeFormattingInputError(`${path} must change style, color, or weight`);
    }
    return {
      edge,
      ...(border.style === undefined
        ? {}
        : { style: enumValue(borderStyles, border.style, `${path}.style`) }),
      ...(border.color === undefined
        ? {}
        : { color: nonEmptyString(border.color, `${path}.color`) }),
      ...(border.weight === undefined
        ? {}
        : { weight: enumValue(borderWeights, border.weight, `${path}.weight`) }),
    };
  });
}

function plainRecord(value: unknown, path: string): Record<string, unknown> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    throw new RangeFormattingInputError(`${path} must be an object`);
  }
  return value as Record<string, unknown>;
}

function assertKnownKeys(
  value: Record<string, unknown>,
  known: ReadonlySet<string>,
  path: string,
): void {
  const unknown = Object.keys(value).find((key) => !known.has(key));
  if (unknown !== undefined) throw new RangeFormattingInputError(`${path}.${unknown} is unknown`);
}

function stringValue(value: unknown, path: string): string {
  if (typeof value !== "string") throw new RangeFormattingInputError(`${path} must be a string`);
  return value;
}

function nonEmptyString(value: unknown, path: string): string {
  const result = stringValue(value, path);
  if (result.length === 0) throw new RangeFormattingInputError(`${path} must not be empty`);
  return result;
}

function booleanValue(value: unknown, path: string): boolean {
  if (typeof value !== "boolean") throw new RangeFormattingInputError(`${path} must be a boolean`);
  return value;
}

function positiveNumber(value: unknown, path: string): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) {
    throw new RangeFormattingInputError(`${path} must be a positive finite number`);
  }
  return value;
}

function nonNegativeNumber(value: unknown, path: string): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value < 0) {
    throw new RangeFormattingInputError(`${path} must be a non-negative finite number`);
  }
  return value;
}

function autofitValue(value: unknown, path: string): true | undefined {
  if (value === undefined) return undefined;
  if (value !== true) throw new RangeFormattingInputError(`${path} must be true when supplied`);
  return true;
}

function enumValue<T>(values: Record<string, T>, value: unknown, path: string): T {
  if (typeof value !== "string" || !Object.hasOwn(values, value)) {
    throw new RangeFormattingInputError(`${path} is not supported`);
  }
  return values[value] as T;
}
