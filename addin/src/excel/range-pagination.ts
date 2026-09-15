import { type CommandContext, readSuccessEnvelopeByteLength } from "../bridge/dispatcher";
import { getCellAddress, type ParsedRangeAddress, parseRangeAddress } from "./a1";
import { encodeCsv } from "./csv";
import { CursorInvalidError } from "./cursor";
import type { GetRangeResult, RangeFormatting, RangeInclude, WorkbookAdapter } from "./types";

export interface RangeRectangle {
  readonly startRow: number;
  readonly endRow: number;
  readonly startColumn: number;
  readonly endColumn: number;
}

export interface RangeChunkPlan {
  readonly chunk: RangeRectangle;
  readonly remaining: readonly RangeRectangle[];
}

export interface RangePaginationLimits {
  readonly maxCells: number;
  readonly maxBytes: number;
  readonly cursorTtlSeconds?: number;
}

export interface RangeCursorState {
  readonly page: number;
  readonly session: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly sheetGeometry: string | null;
  readonly originalRange: string;
  readonly include: readonly RangeInclude[];
  readonly representation: "json" | "csv";
  readonly remaining: readonly string[];
}

export interface RangePaginationBackend {
  limits(): Promise<RangePaginationLimits>;
  consume(cursor: string): Promise<RangeCursorState>;
  save(state: RangeCursorState): Promise<string>;
  remove(cursor: string): Promise<void>;
}

export interface RangePageResult {
  readonly session: string;
  readonly sheet: string;
  readonly sheet_id: string;
  readonly address: string;
  readonly original_range: string;
  readonly include: readonly RangeInclude[];
  readonly representation: "json" | "csv";
  readonly values?: readonly (readonly unknown[])[];
  readonly formulas?: readonly (readonly string[])[];
  readonly number_formats?: readonly (readonly string[])[];
  readonly formatting?: readonly (readonly RangeFormatting[])[];
  readonly csv?: string;
  readonly truncated: boolean;
  readonly next_cursor?: string;
}

export class RangePageTooLargeError extends Error {
  readonly address: string;
  readonly requiredBytes: number;
  readonly limitBytes: number;

  constructor(address: string, requiredBytes: number, limitBytes: number) {
    super(`Cell ${address} needs ${requiredBytes} bytes but the range page limit is ${limitBytes}`);
    this.name = "RangePageTooLargeError";
    this.address = address;
    this.requiredBytes = requiredBytes;
    this.limitBytes = limitBytes;
  }
}

export async function readRangePage(
  context: CommandContext,
  input: {
    readonly sheet: string;
    readonly range: string;
    readonly include: readonly RangeInclude[];
    readonly representation: "json" | "csv";
    readonly cursor?: string;
  },
  adapter: WorkbookAdapter,
  backend: RangePaginationBackend,
): Promise<RangePageResult> {
  const originalRange = parseRangeAddress(input.range).address;
  const continuation = input.cursor ? await backend.consume(input.cursor) : undefined;
  if (continuation) assertContinuationBinding(continuation, context.session, input, originalRange);

  const limits = await backend.limits();
  assertLimits(limits);
  const pending = continuation
    ? continuation.remaining.map(rangeRectangle)
    : [rangeRectangle(originalRange)];
  let plan = takeCellBoundedChunk(pending, limits.maxCells);
  let sheetId = continuation?.sheetId;
  let sheetGeometry = continuation?.sheetGeometry;

  for (;;) {
    const result = await adapter.getRange({
      sheet: input.sheet,
      range: rectangleAddress(plan.chunk),
      include: input.include,
    });
    assertReturnedChunk(result, plan.chunk);
    if (sheetId !== undefined && result.sheetId !== sheetId) {
      throw new CursorInvalidError("Range cursor worksheet identity changed");
    }
    if (continuation && result.sheetGeometry !== sheetGeometry) {
      throw new CursorInvalidError("Range cursor worksheet geometry changed");
    }
    if (sheetId === undefined) {
      sheetId = result.sheetId;
      sheetGeometry = result.sheetGeometry;
    } else if (result.sheetGeometry !== sheetGeometry) {
      throw new CursorInvalidError("Worksheet geometry changed while producing a range page");
    }

    const remaining = plan.remaining.map(rectangleAddress);
    let nextCursor: string | undefined;
    if (remaining.length > 0) {
      nextCursor = await backend.save({
        page: (continuation?.page ?? 0) + 1,
        session: context.session,
        sheet: input.sheet,
        sheetId: result.sheetId,
        sheetGeometry: result.sheetGeometry,
        originalRange,
        include: [...input.include],
        representation: input.representation,
        remaining,
      });
    }
    const page = rangePage(
      context.session,
      originalRange,
      input.include,
      input.representation,
      result,
      nextCursor,
    );
    const bytes = readSuccessEnvelopeByteLength(context, page);
    if (bytes <= limits.maxBytes) {
      return page;
    }

    if (nextCursor) await backend.remove(nextCursor);
    if (rectangleCellCount(plan.chunk) === 1) {
      throw new RangePageTooLargeError(page.address, bytes, limits.maxBytes);
    }
    plan = splitOversizedChunk(plan);
  }
}

export function rectangleAddress(rectangle: RangeRectangle): string {
  const first = getCellAddress(rectangle.startRow, rectangle.startColumn);
  const last = getCellAddress(rectangle.endRow, rectangle.endColumn);
  return first === last ? first : `${first}:${last}`;
}

export function rectangleCellCount(rectangle: RangeRectangle): number {
  return (
    (rectangle.endRow - rectangle.startRow + 1) * (rectangle.endColumn - rectangle.startColumn + 1)
  );
}

export function rangeRectangle(address: string): RangeRectangle {
  return toRectangle(parseRangeAddress(address));
}

/**
 * Takes the row-major top-left page of the first pending rectangle. The two
 * remainders are disjoint: the right strip covers only the selected rows and
 * the bottom strip keeps the original width.
 */
export function takeCellBoundedChunk(
  pending: readonly RangeRectangle[],
  maxCells: number,
): RangeChunkPlan {
  if (!Number.isInteger(maxCells) || maxCells < 1) {
    throw new RangeError("Range page cell limit must be a positive integer");
  }
  const source = pending[0];
  if (!source) throw new RangeError("Range page queue cannot be empty");

  const rowCount = source.endRow - source.startRow + 1;
  const columnCount = source.endColumn - source.startColumn + 1;
  const chunkColumns = Math.min(columnCount, maxCells);
  const chunkRows = Math.min(rowCount, Math.max(1, Math.floor(maxCells / chunkColumns)));
  const chunk: RangeRectangle = {
    startRow: source.startRow,
    endRow: source.startRow + chunkRows - 1,
    startColumn: source.startColumn,
    endColumn: source.startColumn + chunkColumns - 1,
  };
  const remaining: RangeRectangle[] = [];
  if (chunk.endColumn < source.endColumn) {
    remaining.push({
      startRow: source.startRow,
      endRow: chunk.endRow,
      startColumn: chunk.endColumn + 1,
      endColumn: source.endColumn,
    });
  }
  if (chunk.endRow < source.endRow) {
    remaining.push({
      startRow: chunk.endRow + 1,
      endRow: source.endRow,
      startColumn: source.startColumn,
      endColumn: source.endColumn,
    });
  }
  remaining.push(...pending.slice(1));
  return { chunk, remaining };
}

/** Splits an already loaded oversized candidate without losing its queue. */
export function splitOversizedChunk(plan: RangeChunkPlan): RangeChunkPlan {
  const chunk = plan.chunk;
  const rows = chunk.endRow - chunk.startRow + 1;
  const columns = chunk.endColumn - chunk.startColumn + 1;
  if (rows === 1 && columns === 1) {
    throw new RangeError("A single-cell range page cannot be split further");
  }

  let first: RangeRectangle;
  let second: RangeRectangle;
  if (columns >= rows && columns > 1) {
    const firstColumns = Math.ceil(columns / 2);
    first = { ...chunk, endColumn: chunk.startColumn + firstColumns - 1 };
    second = { ...chunk, startColumn: first.endColumn + 1 };
  } else {
    const firstRows = Math.ceil(rows / 2);
    first = { ...chunk, endRow: chunk.startRow + firstRows - 1 };
    second = { ...chunk, startRow: first.endRow + 1 };
  }
  return { chunk: first, remaining: [second, ...plan.remaining] };
}

function toRectangle(range: ParsedRangeAddress): RangeRectangle {
  return {
    startRow: range.startRow,
    endRow: range.endRow,
    startColumn: range.startColumn,
    endColumn: range.endColumn,
  };
}

function rangePage(
  session: string,
  originalRange: string,
  include: readonly RangeInclude[],
  representation: "json" | "csv",
  result: GetRangeResult,
  nextCursor: string | undefined,
): RangePageResult {
  const common = {
    session,
    sheet: result.sheet,
    sheet_id: result.sheetId,
    address: result.address,
    original_range: originalRange,
    include: [...include],
    representation,
    truncated: nextCursor !== undefined,
    ...(nextCursor === undefined ? {} : { next_cursor: nextCursor }),
  } as const;
  if (representation === "csv") {
    if (result.values === undefined) throw new TypeError("CSV range page requires values");
    return { ...common, csv: encodeCsv(result.values) };
  }
  return {
    ...common,
    ...(result.values === undefined ? {} : { values: result.values }),
    ...(result.formulas === undefined
      ? {}
      : { formulas: result.formulas.map((row) => row.map((formula) => formula ?? "")) }),
    ...(result.numberFormats === undefined ? {} : { number_formats: result.numberFormats }),
    ...(result.formatting === undefined ? {} : { formatting: result.formatting }),
  };
}

function assertContinuationBinding(
  state: RangeCursorState,
  session: string,
  input: {
    readonly sheet: string;
    readonly include: readonly RangeInclude[];
    readonly representation: "json" | "csv";
  },
  originalRange: string,
): void {
  if (
    !Number.isSafeInteger(state.page) ||
    state.page < 1 ||
    state.session !== session ||
    state.sheet !== input.sheet ||
    state.originalRange !== originalRange ||
    state.representation !== input.representation ||
    state.include.length !== input.include.length ||
    state.include.some((value, index) => value !== input.include[index])
  ) {
    throw new CursorInvalidError("Range cursor does not match the requested range parameters");
  }
  assertRemainingRectangles(state.remaining, originalRange);
}

function assertReturnedChunk(result: GetRangeResult, chunk: RangeRectangle): void {
  const expected = rectangleAddress(chunk);
  let actual: string;
  try {
    actual = parseRangeAddress(result.address).address;
  } catch {
    throw new CursorInvalidError("Excel returned an invalid range page address");
  }
  const expectedRows = chunk.endRow - chunk.startRow + 1;
  const expectedColumns = chunk.endColumn - chunk.startColumn + 1;
  if (
    actual !== expected ||
    result.rowCount !== expectedRows ||
    result.columnCount !== expectedColumns
  ) {
    throw new CursorInvalidError("Excel returned unexpected range page geometry");
  }
}

function assertRemainingRectangles(remaining: readonly string[], originalRange: string): void {
  if (remaining.length === 0) {
    throw new CursorInvalidError("Range cursor has no remaining cells");
  }
  let original: RangeRectangle;
  let rectangles: RangeRectangle[];
  try {
    original = rangeRectangle(originalRange);
    rectangles = remaining.map(rangeRectangle);
  } catch {
    throw new CursorInvalidError("Range cursor contains an invalid rectangle");
  }
  for (const rectangle of rectangles) {
    if (
      rectangle.startRow < original.startRow ||
      rectangle.endRow > original.endRow ||
      rectangle.startColumn < original.startColumn ||
      rectangle.endColumn > original.endColumn
    ) {
      throw new CursorInvalidError("Range cursor rectangle is outside the original range");
    }
  }
  for (const [index, left] of rectangles.entries()) {
    for (const right of rectangles.slice(index + 1)) {
      if (rectanglesOverlap(left, right)) {
        throw new CursorInvalidError("Range cursor contains overlapping rectangles");
      }
    }
  }
}

function rectanglesOverlap(left: RangeRectangle, right: RangeRectangle): boolean {
  return !(
    left.endRow < right.startRow ||
    right.endRow < left.startRow ||
    left.endColumn < right.startColumn ||
    right.endColumn < left.startColumn
  );
}

function assertLimits(limits: RangePaginationLimits): void {
  if (!Number.isInteger(limits.maxCells) || limits.maxCells < 1) {
    throw new RangeError("Range page cell limit must be a positive integer");
  }
  if (!Number.isInteger(limits.maxBytes) || limits.maxBytes < 1) {
    throw new RangeError("Range page byte limit must be a positive integer");
  }
}
