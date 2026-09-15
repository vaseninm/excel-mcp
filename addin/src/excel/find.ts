import { type CommandContext, readSuccessEnvelopeByteLength } from "../bridge/dispatcher";
import { getCellAddress, parseRangeAddress } from "./a1";
import { CursorInvalidError } from "./cursor";
import {
  type RangePaginationLimits,
  type RangeRectangle,
  rangeRectangle,
  rectangleAddress,
  rectangleCellCount,
  splitOversizedChunk,
  takeCellBoundedChunk,
} from "./range-pagination";
import type {
  FindCellScanResult,
  FindCellType,
  RangeFormatting,
  WorkbookAdapter,
  WorkbookContextResult,
} from "./types";

export type FindType = FindCellType | "sheet" | "named_range" | "table" | "chart";
export type FindScope = "workbook" | "sheet";

export interface FindInput {
  readonly type: FindType;
  readonly query: string;
  readonly scope: FindScope;
  readonly sheet?: string;
  readonly cursor?: string;
}

export interface FindPaginationBackend {
  limits(): Promise<RangePaginationLimits>;
  consumeCursor(kind: "find", cursor: string): Promise<unknown>;
  saveCursor(kind: "find", state: FindCursorState): Promise<string>;
  remove(cursor: string): Promise<void>;
}

export type FindMatch =
  | {
      readonly kind: "cell";
      readonly sheet: string;
      readonly sheet_id: string;
      readonly address: string;
      readonly value: string | number | boolean;
    }
  | {
      readonly kind: "cell";
      readonly sheet: string;
      readonly sheet_id: string;
      readonly address: string;
      readonly formula: string;
    }
  | {
      readonly kind: "cell";
      readonly sheet: string;
      readonly sheet_id: string;
      readonly address: string;
      readonly format: { readonly field: FormatField; readonly value: string | number | boolean };
    }
  | {
      readonly kind: "cell";
      readonly sheet: string;
      readonly sheet_id: string;
      readonly address: string;
      readonly error: string;
    }
  | {
      readonly kind: "sheet";
      readonly id: string;
      readonly name: string;
      readonly visibility: string;
    }
  | {
      readonly kind: "named_range";
      readonly name: string;
      readonly scope: string;
      readonly sheet?: string;
    }
  | {
      readonly kind: "table";
      readonly id: string;
      readonly name: string;
      readonly sheet: string;
    }
  | {
      readonly kind: "chart";
      readonly id: string;
      readonly name: string;
      readonly sheet: string;
      readonly chart_type: string;
    };

export interface FindPageResult {
  readonly session: string;
  readonly type: FindType;
  readonly query: string;
  readonly scope: FindScope;
  readonly sheet?: string;
  readonly matches: readonly FindMatch[];
  readonly truncated: boolean;
  readonly next_cursor?: string;
}

interface FindTarget {
  readonly sheet: string;
  readonly sheetId: string;
  readonly sheetGeometry: string;
  readonly range: string;
}

interface FindCursorBase {
  readonly page: number;
  readonly session: string;
  readonly type: FindType;
  readonly query: string;
  readonly scope: FindScope;
  readonly sheet?: string;
  readonly snapshot: string;
}

interface FindCellCursorState extends FindCursorBase {
  readonly mode: "cells";
  readonly remaining: readonly FindTarget[];
}

interface FindMetadataCursorState extends FindCursorBase {
  readonly mode: "metadata";
  readonly offset: number;
}

export type FindCursorState = FindCellCursorState | FindMetadataCursorState;

export class FindInputError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "FindInputError";
  }
}

export class FindMatchTooLargeError extends Error {
  readonly address: string;
  readonly requiredBytes: number;
  readonly limitBytes: number;

  constructor(address: string, requiredBytes: number, limitBytes: number) {
    super(`Find match ${address} needs ${requiredBytes} bytes but the page limit is ${limitBytes}`);
    this.name = "FindMatchTooLargeError";
    this.address = address;
    this.requiredBytes = requiredBytes;
    this.limitBytes = limitBytes;
  }
}

export type FormatField =
  | "font.name"
  | "font.size"
  | "font.bold"
  | "font.italic"
  | "font.underline"
  | "font.color"
  | "fill.color"
  | "number_format"
  | "horizontal_alignment"
  | "vertical_alignment"
  | "wrap_text";

export interface FormatQuery {
  readonly field: FormatField;
  readonly expected: string | number | boolean;
}

const formatFields = new Set<FormatField>([
  "font.name",
  "font.size",
  "font.bold",
  "font.italic",
  "font.underline",
  "font.color",
  "fill.color",
  "number_format",
  "horizontal_alignment",
  "vertical_alignment",
  "wrap_text",
]);

export function parseFormatQuery(query: string): FormatQuery {
  const separator = query.indexOf("=");
  if (separator < 1) {
    throw new FindInputError("format query must use field=value syntax");
  }
  const field = query.slice(0, separator).trim().toLowerCase() as FormatField;
  const raw = query.slice(separator + 1).trim();
  if (!formatFields.has(field) || raw.length === 0) {
    throw new FindInputError("format query has an unsupported field or empty value");
  }
  if (field === "font.bold" || field === "font.italic" || field === "wrap_text") {
    const normalized = raw.toLowerCase();
    if (normalized !== "true" && normalized !== "false") {
      throw new FindInputError(`${field} must be true or false`);
    }
    return { field, expected: normalized === "true" };
  }
  if (field === "font.size") {
    const value = Number(raw);
    if (!Number.isFinite(value)) throw new FindInputError("font.size must be a finite number");
    return { field, expected: value };
  }
  return { field, expected: raw };
}

export async function readFindPage(
  context: CommandContext,
  input: FindInput,
  adapter: WorkbookAdapter,
  backend: FindPaginationBackend,
): Promise<FindPageResult> {
  validateInput(input);
  const formatQuery = input.type === "format" ? parseFormatQuery(input.query) : undefined;
  const continuation = input.cursor
    ? parseCursorState(await backend.consumeCursor("find", input.cursor))
    : undefined;
  if (continuation) assertContinuationBinding(continuation, context.session, input);

  const limits = await backend.limits();
  assertLimits(limits);
  if (isCellType(input.type)) {
    if (continuation?.mode === "metadata") {
      throw new CursorInvalidError("Find cursor mode does not match the requested type");
    }
    return readCellPage(
      context,
      { ...input, type: input.type },
      formatQuery,
      continuation,
      adapter,
      backend,
      limits,
    );
  }
  if (continuation?.mode === "cells") {
    throw new CursorInvalidError("Find cursor mode does not match the requested type");
  }
  return readMetadataPage(context, input, continuation, adapter, backend, limits);
}

async function readCellPage(
  context: CommandContext,
  input: FindInput & { readonly type: FindCellType },
  formatQuery: FormatQuery | undefined,
  continuation: FindCellCursorState | undefined,
  adapter: WorkbookAdapter,
  backend: FindPaginationBackend,
  limits: RangePaginationLimits,
): Promise<FindPageResult> {
  const workbook = await adapter.getWorkbookContext({
    includeSelection: false,
    includeObjects: false,
  });
  const sheets = scopedSheets(workbook, input);
  const snapshot = cellSnapshot(workbook.workbook, sheets);
  if (continuation && continuation.snapshot !== snapshot) {
    throw new CursorInvalidError("Find cursor workbook identity or worksheet geometry changed");
  }
  const pending =
    continuation?.remaining.map((target) => ({ ...target })) ??
    sheets.flatMap((sheet) =>
      sheet.usedRange === null
        ? []
        : [
            {
              sheet: sheet.name,
              sheetId: sheet.id,
              sheetGeometry: sheet.usedRange.address,
              range: sheet.usedRange.address,
            },
          ],
    );
  if (pending.length === 0) return checkedEmptyPage(context, input, limits.maxBytes);

  const target = pending[0] as FindTarget;
  const chunkPlan = takeCellBoundedChunk([rangeRectangle(target.range)], limits.maxCells);
  let chunk = chunkPlan.chunk;
  let remaining = [
    ...chunkPlan.remaining.map((rectangle) => ({ ...target, range: rectangleAddress(rectangle) })),
    ...pending.slice(1),
  ];

  for (;;) {
    const scan = await adapter.scanFindRange({
      sheet: target.sheet,
      range: rectangleAddress(chunk),
      type: input.type,
    });
    assertScan(scan, workbook.workbook, target, chunk);
    assertScanPayload(scan, input.type);
    const matches = cellMatches(scan, input.type, input.query, formatQuery);
    let nextCursor: string | undefined;
    if (remaining.length > 0) {
      nextCursor = await backend.saveCursor("find", {
        mode: "cells",
        page: (continuation?.page ?? 0) + 1,
        session: context.session,
        type: input.type,
        query: input.query,
        scope: input.scope,
        ...(input.sheet === undefined ? {} : { sheet: input.sheet }),
        snapshot,
        remaining,
      });
    }
    const page = basePage(context.session, input, matches, nextCursor);
    const bytes = readSuccessEnvelopeByteLength(context, page);
    if (bytes <= limits.maxBytes) return page;
    if (nextCursor) await backend.remove(nextCursor);
    if (rectangleCellCount(chunk) === 1) {
      const match = matches[0];
      throw new FindMatchTooLargeError(
        match?.kind === "cell" ? match.address : rectangleAddress(chunk),
        bytes,
        limits.maxBytes,
      );
    }
    const split = splitOversizedChunk({ chunk, remaining: [] });
    chunk = split.chunk;
    remaining = [
      ...split.remaining.map((rectangle) => ({ ...target, range: rectangleAddress(rectangle) })),
      ...remaining,
    ];
  }
}

async function readMetadataPage(
  context: CommandContext,
  input: FindInput,
  continuation: FindMetadataCursorState | undefined,
  adapter: WorkbookAdapter,
  backend: FindPaginationBackend,
  limits: RangePaginationLimits,
): Promise<FindPageResult> {
  const workbook = await adapter.getWorkbookContext({
    includeSelection: false,
    includeObjects: true,
  });
  scopedSheets(workbook, input);
  const snapshot = metadataSnapshot(workbook);
  if (continuation && continuation.snapshot !== snapshot) {
    throw new CursorInvalidError("Find cursor workbook objects changed");
  }
  const allMatches = metadataMatches(workbook, input);
  const offset = continuation?.offset ?? 0;
  if (offset > allMatches.length || (continuation && offset === allMatches.length)) {
    throw new CursorInvalidError("Find cursor offset is invalid");
  }
  if (offset === allMatches.length) return checkedEmptyPage(context, input, limits.maxBytes);

  let count = Math.min(limits.maxCells, allMatches.length - offset);
  for (;;) {
    const matches = allMatches.slice(offset, offset + count);
    const nextOffset = offset + count;
    let nextCursor: string | undefined;
    if (nextOffset < allMatches.length) {
      nextCursor = await backend.saveCursor("find", {
        mode: "metadata",
        page: (continuation?.page ?? 0) + 1,
        session: context.session,
        type: input.type,
        query: input.query,
        scope: input.scope,
        ...(input.sheet === undefined ? {} : { sheet: input.sheet }),
        snapshot,
        offset: nextOffset,
      });
    }
    const page = basePage(context.session, input, matches, nextCursor);
    const bytes = readSuccessEnvelopeByteLength(context, page);
    if (bytes <= limits.maxBytes) return page;
    if (nextCursor) await backend.remove(nextCursor);
    if (count === 1) {
      const match = matches[0];
      throw new FindMatchTooLargeError(matchAddress(match), bytes, limits.maxBytes);
    }
    count = Math.max(1, Math.floor(count / 2));
  }
}

function cellMatches(
  scan: FindCellScanResult,
  type: FindCellType,
  query: string,
  formatQuery: FormatQuery | undefined,
): FindMatch[] {
  const parsed = parseRangeAddress(scan.address);
  const needle = query.toLowerCase();
  const matches: FindMatch[] = [];
  for (let row = 0; row < scan.rowCount; row += 1) {
    for (let column = 0; column < scan.columnCount; column += 1) {
      const common = {
        kind: "cell" as const,
        sheet: scan.sheet,
        sheet_id: scan.sheetId,
        address: getCellAddress(parsed.startRow + row, parsed.startColumn + column),
      };
      if (type === "value") {
        const value = scan.values?.[row]?.[column];
        if (isCellValue(value) && textContains(value, needle)) {
          matches.push({ ...common, value });
        }
      } else if (type === "formula") {
        const formula = scan.formulas?.[row]?.[column];
        if (typeof formula === "string" && formula.toLowerCase().includes(needle)) {
          matches.push({ ...common, formula });
        }
      } else if (type === "error") {
        const valueType = scan.valueTypes?.[row]?.[column];
        const value = scan.values?.[row]?.[column];
        if (
          valueType?.toLowerCase() === "error" &&
          typeof value === "string" &&
          textContains(value, needle)
        ) {
          matches.push({ ...common, error: value });
        }
      } else {
        const parsedQuery = formatQuery as FormatQuery;
        const value = observedFormatValue(
          parsedQuery.field,
          scan.formatting?.[row]?.[column],
          scan.numberFormats?.[row]?.[column],
        );
        if (value !== null && equalFormatValue(value, parsedQuery.expected)) {
          matches.push({ ...common, format: { field: parsedQuery.field, value } });
        }
      }
    }
  }
  return matches;
}

function metadataMatches(workbook: WorkbookContextResult, input: FindInput): FindMatch[] {
  const needle = input.query.toLowerCase();
  const sheetAllowed = (sheet: string): boolean =>
    input.scope === "workbook" || sheet === input.sheet;
  switch (input.type) {
    case "sheet":
      return workbook.sheets
        .filter((sheet) => sheetAllowed(sheet.name) && textContains(sheet.name, needle))
        .map((sheet) => ({
          kind: "sheet",
          id: sheet.id,
          name: sheet.name,
          visibility: sheet.visibility,
        }));
    case "named_range":
      return (workbook.namedRanges ?? [])
        .filter(
          (item) =>
            (input.scope === "workbook" || item.sheet === input.sheet) &&
            textContains(item.name, needle),
        )
        .map((item) => ({
          kind: "named_range",
          name: item.name,
          scope: item.scope,
          ...(item.sheet === undefined ? {} : { sheet: item.sheet }),
        }));
    case "table":
      return (workbook.tables ?? [])
        .filter((item) => sheetAllowed(item.sheet) && textContains(item.name, needle))
        .map((item) => ({ kind: "table", id: item.id, name: item.name, sheet: item.sheet }));
    case "chart":
      return (workbook.charts ?? [])
        .filter((item) => sheetAllowed(item.sheet) && textContains(item.name, needle))
        .map((item) => ({
          kind: "chart",
          id: item.id,
          name: item.name,
          sheet: item.sheet,
          chart_type: item.type,
        }));
    default:
      throw new FindInputError(`Unsupported metadata find type: ${input.type}`);
  }
}

function scopedSheets(workbook: WorkbookContextResult, input: FindInput) {
  if (input.scope === "workbook") return workbook.sheets;
  const selected = workbook.sheets.filter((sheet) => sheet.name === input.sheet);
  if (selected.length !== 1) throw new FindInputError(`Worksheet not found: ${input.sheet}`);
  return selected;
}

function cellSnapshot(workbook: string, sheets: ReturnType<typeof scopedSheets>): string {
  return JSON.stringify({
    workbook,
    sheets: sheets.map((sheet) => ({
      id: sheet.id,
      name: sheet.name,
      position: sheet.position,
      geometry: sheet.usedRange?.address ?? null,
    })),
  });
}

function metadataSnapshot(workbook: WorkbookContextResult): string {
  return JSON.stringify({
    workbook: workbook.workbook,
    sheets: workbook.sheets,
    namedRanges: workbook.namedRanges ?? [],
    tables: workbook.tables ?? [],
    charts: workbook.charts ?? [],
  });
}

function assertScan(
  scan: FindCellScanResult,
  workbook: string,
  target: FindTarget,
  chunk: RangeRectangle,
): void {
  let address: string;
  try {
    address = parseRangeAddress(scan.address).address;
  } catch {
    throw new CursorInvalidError("Excel returned an invalid find range address");
  }
  if (
    scan.workbook !== workbook ||
    scan.sheet !== target.sheet ||
    scan.sheetId !== target.sheetId ||
    scan.sheetGeometry !== target.sheetGeometry ||
    address !== rectangleAddress(chunk) ||
    scan.rowCount !== chunk.endRow - chunk.startRow + 1 ||
    scan.columnCount !== chunk.endColumn - chunk.startColumn + 1
  ) {
    throw new CursorInvalidError("Worksheet identity or geometry changed during find");
  }
}

function assertScanPayload(scan: FindCellScanResult, type: FindCellType): void {
  if (type === "value") assertMatrix("values", scan.values, scan.rowCount, scan.columnCount);
  if (type === "formula") {
    assertMatrix("formulas", scan.formulas, scan.rowCount, scan.columnCount);
  }
  if (type === "error") {
    assertMatrix("values", scan.values, scan.rowCount, scan.columnCount);
    assertMatrix("valueTypes", scan.valueTypes, scan.rowCount, scan.columnCount);
  }
  if (type === "format") {
    assertMatrix("numberFormats", scan.numberFormats, scan.rowCount, scan.columnCount);
    assertMatrix("formatting", scan.formatting, scan.rowCount, scan.columnCount);
  }
}

function assertMatrix(
  name: string,
  matrix: readonly (readonly unknown[])[] | undefined,
  rows: number,
  columns: number,
): void {
  if (
    matrix?.length !== rows ||
    matrix.some((row) => !Array.isArray(row) || row.length !== columns)
  ) {
    throw new Error(`Excel returned an invalid ${name} matrix for find`);
  }
}

function basePage(
  session: string,
  input: FindInput,
  matches: readonly FindMatch[],
  nextCursor: string | undefined,
): FindPageResult {
  return {
    session,
    type: input.type,
    query: input.query,
    scope: input.scope,
    ...(input.sheet === undefined ? {} : { sheet: input.sheet }),
    matches,
    truncated: nextCursor !== undefined,
    ...(nextCursor === undefined ? {} : { next_cursor: nextCursor }),
  };
}

function checkedEmptyPage(
  context: CommandContext,
  input: FindInput,
  maxBytes: number,
): FindPageResult {
  const page = basePage(context.session, input, [], undefined);
  const bytes = readSuccessEnvelopeByteLength(context, page);
  if (bytes > maxBytes) throw new FindMatchTooLargeError("request", bytes, maxBytes);
  return page;
}

function validateInput(input: FindInput): void {
  if (input.query.length === 0) throw new FindInputError("query must be non-empty");
  if (input.scope === "sheet" && !input.sheet) {
    throw new FindInputError("sheet is required when scope is sheet");
  }
  if (input.scope === "workbook" && input.sheet !== undefined) {
    throw new FindInputError("sheet is only allowed when scope is sheet");
  }
}

function assertLimits(limits: RangePaginationLimits): void {
  if (!Number.isSafeInteger(limits.maxCells) || limits.maxCells < 1) {
    throw new RangeError("Find page cell limit must be a positive integer");
  }
  if (!Number.isSafeInteger(limits.maxBytes) || limits.maxBytes < 1) {
    throw new RangeError("Find page byte limit must be a positive integer");
  }
}

function assertContinuationBinding(
  state: FindCursorState,
  session: string,
  input: FindInput,
): void {
  if (
    state.session !== session ||
    state.type !== input.type ||
    state.query !== input.query ||
    state.scope !== input.scope ||
    state.sheet !== input.sheet
  ) {
    throw new CursorInvalidError("Find cursor does not match the requested parameters");
  }
}

function parseCursorState(value: unknown): FindCursorState {
  if (!isRecord(value) || !validCursorBase(value)) {
    throw new CursorInvalidError("The relay returned invalid find cursor state");
  }
  if (
    value.mode === "metadata" &&
    Number.isSafeInteger(value.offset) &&
    Number(value.offset) >= 1
  ) {
    return value as unknown as FindMetadataCursorState;
  }
  if (value.mode === "cells" && Array.isArray(value.remaining) && value.remaining.length > 0) {
    for (const target of value.remaining) {
      if (
        !isRecord(target) ||
        !nonempty(target.sheet) ||
        !nonempty(target.sheetId) ||
        !nonempty(target.sheetGeometry) ||
        !nonempty(target.range)
      ) {
        throw new CursorInvalidError("The relay returned invalid find cursor targets");
      }
      try {
        parseRangeAddress(target.range);
      } catch {
        throw new CursorInvalidError("The relay returned an invalid find cursor range");
      }
    }
    return value as unknown as FindCellCursorState;
  }
  throw new CursorInvalidError("The relay returned invalid find cursor progress");
}

function validCursorBase(value: Record<string, unknown>): boolean {
  return (
    Number.isSafeInteger(value.page) &&
    Number(value.page) >= 1 &&
    nonempty(value.session) &&
    isFindType(value.type) &&
    nonempty(value.query) &&
    (value.scope === "workbook" || value.scope === "sheet") &&
    nonempty(value.snapshot) &&
    (value.sheet === undefined || nonempty(value.sheet))
  );
}

function observedFormatValue(
  field: FormatField,
  format: RangeFormatting | undefined,
  numberFormat: string | undefined,
): string | number | boolean | null {
  if (field === "number_format") return numberFormat ?? null;
  if (!format) return null;
  switch (field) {
    case "font.name":
      return format.font.name;
    case "font.size":
      return format.font.size;
    case "font.bold":
      return format.font.bold;
    case "font.italic":
      return format.font.italic;
    case "font.underline":
      return format.font.underline;
    case "font.color":
      return format.font.color;
    case "fill.color":
      return format.fill.color;
    case "horizontal_alignment":
      return format.horizontalAlignment;
    case "vertical_alignment":
      return format.verticalAlignment;
    case "wrap_text":
      return format.wrapText;
  }
}

function equalFormatValue(actual: string | number | boolean, expected: string | number | boolean) {
  if (typeof actual === "string" && typeof expected === "string") {
    return actual.toLowerCase() === expected.toLowerCase();
  }
  return actual === expected;
}

function textContains(value: unknown, lowercaseNeedle: string): boolean {
  return String(value).toLowerCase().includes(lowercaseNeedle);
}

function isCellValue(value: unknown): value is string | number | boolean {
  return (
    typeof value === "string" ||
    typeof value === "boolean" ||
    (typeof value === "number" && Number.isFinite(value))
  );
}

function matchAddress(match: FindMatch | undefined): string {
  if (!match) return "metadata";
  if (match.kind === "cell") return `${match.sheet}!${match.address}`;
  return "sheet" in match ? `${match.sheet}!${match.name}` : match.name;
}

function isCellType(type: FindType): type is FindCellType {
  return type === "value" || type === "formula" || type === "format" || type === "error";
}

function isFindType(value: unknown): value is FindType {
  return (
    value === "value" ||
    value === "formula" ||
    value === "sheet" ||
    value === "named_range" ||
    value === "table" ||
    value === "chart" ||
    value === "format" ||
    value === "error"
  );
}

function nonempty(value: unknown): value is string {
  return typeof value === "string" && value.length > 0;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
