import type { CommandContext } from "../bridge/dispatcher";
import { assertValid, validateSchema } from "../bridge/protocol";
import type {
  RecoveryRestoreAuthorizationResult,
  SetRangeSnapshot,
  SnapshotBorderEdge,
  SnapshotCellFormat,
  TypedSnapshotCell,
} from "../bridge/protocol.generated";
import {
  type RecoveryBaselineRequest,
  type RecoveryRestoredRequest,
  type RecoveryRestoreRequest,
  type RecoverySnapshotRequest,
  type RelayClient,
  RelayError,
} from "../bridge/relay-client";
import { parseRangeAddress } from "./a1";
import { prepareRangeFormatting } from "./formatting";
import { ExcelAdapterCapabilityError, ExcelAdapterInputError } from "./office-workbook-adapter";
import type { PrimitiveCellValue, SetRangeInput, SetRangeTarget } from "./types";

const recoverySheetName = "_xlmcp_recovery_v1";
const recoveryMarker = "excel-live-mcp:recovery:v1";
const chunkLength = 24_000;
const recoveryColumnCount = 6;

type ExcelBatchRunner = <T>(batch: (context: Excel.RequestContext) => Promise<T>) => Promise<T>;
type SnapshotPart = "snapshot" | "baseline";
type SnapshotFootprint = SetRangeSnapshot["footprint"];
type WorksheetChangeType = Excel.WorksheetChangedEventArgs["changeType"];

const structuralChangeTypes = new Set<WorksheetChangeType>([
  "Unknown",
  "RowInserted",
  "RowDeleted",
  "ColumnInserted",
  "ColumnDeleted",
  "CellInserted",
  "CellDeleted",
]);

export interface StructuralContinuity {
  ensureStarted(): Promise<void>;
  revision(sheetId: string): number;
}

/** Tracks structural changes for the lifetime of this Add-in workbook session. */
export class WorkbookStructuralContinuity implements StructuralContinuity {
  readonly #run: ExcelBatchRunner;
  readonly #revisions = new Map<string, number>();
  #starting: Promise<void> | undefined;

  constructor(run: ExcelBatchRunner = (batch) => Excel.run(batch)) {
    this.#run = run;
  }

  async ensureStarted(): Promise<void> {
    if (this.#starting === undefined) {
      this.#starting = this.#run(async (context) => {
        const worksheets = context.workbook.worksheets;
        worksheets.onChanged.add(async (event) => {
          if (structuralChangeTypes.has(event.changeType)) this.#advance(event.worksheetId);
        });
        worksheets.onDeleted.add(async (event) => this.#advance(event.worksheetId));
        await context.sync();
      }).catch((error) => {
        this.#starting = undefined;
        throw error;
      });
    }
    await this.#starting;
  }

  revision(sheetId: string): number {
    return this.#revisions.get(sheetId) ?? 0;
  }

  #advance(sheetId: string): void {
    this.#revisions.set(sheetId, this.revision(sheetId) + 1);
  }
}

interface LoadedCellFormat {
  readonly format: Excel.RangeFormat;
  readonly borders: readonly {
    readonly edge: SnapshotBorderEdge;
    readonly border: Excel.RangeBorder;
  }[];
}

interface LoadedSnapshotFormatting {
  readonly cells?: readonly (readonly LoadedCellFormat[])[];
  readonly rowFormats?: readonly Excel.RangeFormat[];
  readonly columnFormats?: readonly Excel.RangeFormat[];
}

const nativeBorderEdges: Record<SnapshotBorderEdge, string> = {
  top: "EdgeTop",
  bottom: "EdgeBottom",
  left: "EdgeLeft",
  right: "EdgeRight",
  inside_horizontal: "InsideHorizontal",
  inside_vertical: "InsideVertical",
  diagonal_down: "DiagonalDown",
  diagonal_up: "DiagonalUp",
};

export class RestoreConflictError extends Error {
  readonly code = "RESTORE_CONFLICT";

  constructor(message: string) {
    super(message);
    this.name = "RestoreConflictError";
  }
}

export type UnsupportedSnapshotStateReason =
  | "spill_or_array_formula"
  | "formula_state_unavailable"
  | "merged_range"
  | "unsupported_value_type";

/**
 * The workbook state is readable, but is outside the snapshot round-trip
 * boundary that this version can honestly restore. Callers may offer an
 * explicit no-rollback confirmation for this error only.
 */
export class UnsupportedSnapshotStateError extends Error {
  readonly code = "SNAPSHOT_STATE_UNSUPPORTED";
  readonly reason: UnsupportedSnapshotStateReason;
  readonly details?: Readonly<Record<string, unknown>>;

  constructor(
    reason: UnsupportedSnapshotStateReason,
    message: string,
    details?: Readonly<Record<string, unknown>>,
  ) {
    super(message);
    this.name = "UnsupportedSnapshotStateError";
    this.reason = reason;
    this.details = details;
  }
}

function requireScalarFormulaState(range: Excel.Range): void {
  // Office.js types declare boolean, but the documented aggregate is tri-state.
  const hasSpill: unknown = range.hasSpill;
  const savedAsArray: unknown = range.savedAsArray;
  if (hasSpill === false && savedAsArray === false) return;
  const state = (value: unknown): string =>
    value === null
      ? "null"
      : typeof value === "boolean"
        ? String(value)
        : `unavailable:${typeof value}`;
  const details = {
    address: range.address,
    row_count: range.rowCount,
    column_count: range.columnCount,
    has_spill: state(hasSpill),
    saved_as_array: state(savedAsArray),
  };
  const mixedRange = range.rowCount * range.columnCount > 1;
  const containsArray =
    hasSpill === true ||
    savedAsArray === true ||
    (mixedRange && (hasSpill === null || savedAsArray === null));
  throw new UnsupportedSnapshotStateError(
    containsArray ? "spill_or_array_formula" : "formula_state_unavailable",
    `${containsArray ? "Spill or array formulas are outside the rollback boundary" : "Excel did not return reliable formula state"} at ${range.address} (hasSpill=${details.has_spill}, savedAsArray=${details.saved_as_array})`,
    details,
  );
}

export interface RestoreResult {
  readonly snapshotId: string;
  readonly sheetId: string;
  readonly address: string;
  readonly restored: true;
  readonly cleanupPending?: true;
}

export interface RecoverySnapshotInventoryItem {
  readonly snapshotId: string;
  readonly snapshot: "missing" | "complete" | "incomplete";
  readonly baseline: "missing" | "complete" | "incomplete";
  readonly snapshotCreatedAt: string | null;
  readonly baselineCreatedAt: string | null;
}

export interface RecoverySnapshotInventory {
  readonly snapshots: readonly RecoverySnapshotInventoryItem[];
  readonly corruptRows: number;
}

export interface PreparedSetRangeRecovery {
  readonly snapshotId: string;
  readonly snapshotDigest: string;
  readonly footprintDigest: string;
  readonly restoreToken: string;
  readonly snapshot: SetRangeSnapshot;
  /** The exact worksheet/range captured before the host registration wait. */
  readonly target: SetRangeTarget;
  readonly correlation: Omit<
    RecoveryBaselineRequest,
    "snapshotId" | "snapshotDigest" | "footprintDigest" | "baseline"
  >;
}

export interface SetRangeRecovery {
  validateSnapshot(input: SetRangeInput): Promise<void>;
  prepare(context: CommandContext, input: SetRangeInput): Promise<PreparedSetRangeRecovery>;
  captureBaseline(prepared: PreparedSetRangeRecovery): Promise<void>;
}

export interface SetRangeRestorer {
  restore(request: RecoveryRestoreRequest): Promise<RestoreResult>;
}

function snapshotFootprint(input: SetRangeInput): SnapshotFootprint {
  if (input.format !== undefined) prepareRangeFormatting(input.format);
  const font = input.format?.font === undefined ? undefined : Object.keys(input.format.font);
  const borders = input.format?.borders?.map((border) => border.edge as SnapshotBorderEdge);
  const footprint: SnapshotFootprint = {
    contents: input.values !== undefined || input.formulas !== undefined,
    number_format: input.numberFormats !== undefined || input.format?.number_format !== undefined,
    ...(font === undefined || font.length === 0
      ? {}
      : { font: font as NonNullable<SnapshotFootprint["font"]> }),
    ...(input.format?.fill === undefined ? {} : { fill: true as const }),
    ...(input.format?.horizontal_alignment === undefined
      ? {}
      : { horizontal_alignment: true as const }),
    ...(input.format?.vertical_alignment === undefined
      ? {}
      : { vertical_alignment: true as const }),
    ...(input.format?.wrap_text === undefined ? {} : { wrap_text: true as const }),
    ...(borders === undefined
      ? {}
      : { borders: borders as NonNullable<SnapshotFootprint["borders"]> }),
    ...(input.format?.row_height === undefined && input.format?.autofit_rows !== true
      ? {}
      : { row_height: true as const }),
    ...(input.format?.column_width === undefined && input.format?.autofit_columns !== true
      ? {}
      : { column_width: true as const }),
  };
  if (Object.keys(footprint).length === 2 && !footprint.contents && !footprint.number_format) {
    throw new ExcelAdapterInputError("set_range recovery footprint is empty");
  }
  return footprint;
}

function loadSnapshotFormatting(
  range: Excel.Range,
  footprint: SnapshotFootprint,
): LoadedSnapshotFormatting {
  const needsCells =
    footprint.font !== undefined ||
    footprint.fill === true ||
    footprint.horizontal_alignment === true ||
    footprint.vertical_alignment === true ||
    footprint.wrap_text === true ||
    footprint.borders !== undefined;
  const cells = needsCells
    ? Array.from({ length: range.rowCount }, (_, row) =>
        Array.from({ length: range.columnCount }, (_, column) => {
          const format = range.getCell(row, column).format;
          if (footprint.font !== undefined) format.font.load(footprint.font.join(","));
          if (footprint.fill) format.fill.load("color");
          const rangeProperties = [
            ...(footprint.horizontal_alignment ? ["horizontalAlignment"] : []),
            ...(footprint.vertical_alignment ? ["verticalAlignment"] : []),
            ...(footprint.wrap_text ? ["wrapText"] : []),
          ];
          if (rangeProperties.length > 0) format.load(rangeProperties.join(","));
          const borders = snapshotBorderEdges(
            footprint.borders ?? [],
            row,
            column,
            range.rowCount,
            range.columnCount,
          ).map((edge) => {
            const border = format.borders.getItem(nativeBorderEdges[edge] as Excel.BorderIndex);
            border.load("style,color,weight");
            return { edge, border };
          });
          return { format, borders };
        }),
      )
    : undefined;
  const rowFormats = footprint.row_height
    ? Array.from({ length: range.rowCount }, (_, row) => {
        const format = range.getRow(row).getEntireRow().format;
        format.load("rowHeight");
        return format;
      })
    : undefined;
  const columnFormats = footprint.column_width
    ? Array.from({ length: range.columnCount }, (_, column) => {
        const format = range.getColumn(column).getEntireColumn().format;
        format.load("columnWidth");
        return format;
      })
    : undefined;
  return {
    ...(cells === undefined ? {} : { cells }),
    ...(rowFormats === undefined ? {} : { rowFormats }),
    ...(columnFormats === undefined ? {} : { columnFormats }),
  };
}

function snapshotBorderEdges(
  requested: readonly SnapshotBorderEdge[],
  row: number,
  column: number,
  rowCount: number,
  columnCount: number,
): SnapshotBorderEdge[] {
  const edges: SnapshotBorderEdge[] = [];
  const add = (edge: SnapshotBorderEdge): void => {
    if (!edges.includes(edge)) edges.push(edge);
  };
  for (const edge of requested) {
    switch (edge) {
      case "top":
        if (row === 0) add("top");
        break;
      case "bottom":
        if (row === rowCount - 1) add("bottom");
        break;
      case "left":
        if (column === 0) add("left");
        break;
      case "right":
        if (column === columnCount - 1) add("right");
        break;
      case "inside_horizontal":
        if (row > 0) add("top");
        break;
      case "inside_vertical":
        if (column > 0) add("left");
        break;
      case "diagonal_down":
      case "diagonal_up":
        add(edge);
        break;
    }
  }
  return edges;
}

class RestoreHostError extends Error {
  readonly code: "RESTORE_NOT_READY" | "RESTORE_KEY_UNAVAILABLE";

  constructor(code: "RESTORE_NOT_READY" | "RESTORE_KEY_UNAVAILABLE", message: string) {
    super(message);
    this.name = "RestoreHostError";
    this.code = code;
  }
}

/** Coordinates workbook persistence with the host's durable pre-write ACK. */
export class SetRangeRecoveryCoordinator implements SetRangeRecovery {
  readonly #store: OfficeRecoveryStore;
  readonly #client: Pick<RelayClient, "registerRecoverySnapshot" | "registerRecoveryBaseline">;
  readonly #newSnapshotId: () => string;

  constructor(options: {
    readonly store: OfficeRecoveryStore;
    readonly client: Pick<RelayClient, "registerRecoverySnapshot" | "registerRecoveryBaseline">;
    readonly newSnapshotId?: () => string;
  }) {
    this.#store = options.store;
    this.#client = options.client;
    this.#newSnapshotId = options.newSnapshotId ?? defaultSnapshotId;
  }

  async validateSnapshot(input: SetRangeInput): Promise<void> {
    await this.#store.validateSnapshot(input);
  }

  async prepare(context: CommandContext, input: SetRangeInput): Promise<PreparedSetRangeRecovery> {
    if (!context.operationId || !context.connectionId) {
      throw new ExcelAdapterInputError(
        "Snapshot registration requires operation and transport connection ids",
      );
    }
    const snapshotId = this.#newSnapshotId();
    requireSnapshotId(snapshotId);
    const snapshot = await this.#store.captureAndStore(snapshotId, input);
    const request: RecoverySnapshotRequest = {
      id: context.requestId,
      session: context.session,
      nonce: context.nonce,
      deliveryId: context.deliveryId,
      operationId: context.operationId,
      connectionId: context.connectionId,
      operationKind: "set_range",
      snapshotId,
      snapshot,
    };
    const registration = await this.#client.registerRecoverySnapshot(request);
    const localDigest = await digestSnapshot(snapshot);
    if (registration.snapshot_digest !== localDigest) {
      throw new Error("The relay registered a different snapshot digest");
    }
    const localFootprintDigest = await digestFootprint(snapshot);
    if (registration.footprint_digest !== localFootprintDigest) {
      throw new Error("The relay registered a different footprint digest");
    }
    return {
      snapshotId,
      snapshotDigest: registration.snapshot_digest,
      footprintDigest: registration.footprint_digest,
      restoreToken: registration.restore_token,
      snapshot,
      target: { sheetId: snapshot.sheet_id, address: snapshot.address },
      correlation: {
        id: context.requestId,
        session: context.session,
        nonce: context.nonce,
        deliveryId: context.deliveryId,
        operationId: context.operationId,
        connectionId: context.connectionId,
        operationKind: "set_range",
      },
    };
  }

  async captureBaseline(prepared: PreparedSetRangeRecovery): Promise<void> {
    const baseline = await this.#store.captureBaseline(prepared.snapshotId, prepared.snapshot);
    const registration = await this.#client.registerRecoveryBaseline({
      ...prepared.correlation,
      snapshotId: prepared.snapshotId,
      snapshotDigest: prepared.snapshotDigest,
      footprintDigest: prepared.footprintDigest,
      baseline,
    });
    const localDigest = await digestSnapshot(baseline);
    if (registration.baseline_digest !== localDigest) {
      throw new Error("The relay registered a different baseline digest");
    }
  }
}

/** Executes restore only from a host-verified, durably ready token binding. */
export class HostVerifiedSetRangeRestorer implements SetRangeRestorer {
  readonly #store: OfficeRecoveryStore;
  readonly #client: Pick<RelayClient, "authorizeRecoveryRestore" | "markRecoveryRestored">;

  constructor(options: {
    readonly store: OfficeRecoveryStore;
    readonly client: Pick<RelayClient, "authorizeRecoveryRestore" | "markRecoveryRestored">;
  }) {
    this.#store = options.store;
    this.#client = options.client;
  }

  async restore(request: RecoveryRestoreRequest): Promise<RestoreResult> {
    let authorization: RecoveryRestoreAuthorizationResult;
    try {
      authorization = await this.#client.authorizeRecoveryRestore(request);
    } catch (error) {
      if (error instanceof RelayError && error.status === 503) {
        throw new RestoreHostError(
          "RESTORE_KEY_UNAVAILABLE",
          "The host cannot verify the restore signing key",
        );
      }
      if (error instanceof RelayError && error.status === 409) {
        throw new RestoreHostError(
          "RESTORE_NOT_READY",
          "The restore token is invalid or its source operation is not ready",
        );
      }
      throw error;
    }
    const restored = await this.#store.restore(
      authorization.snapshot_id,
      authorization.snapshot_digest,
    );
    const restoredRequest: RecoveryRestoredRequest = {
      ...request,
      sourceOperationId: authorization.source_operation_id,
      snapshotId: authorization.snapshot_id,
    };
    await this.#client.markRecoveryRestored(restoredRequest);
    try {
      await this.#store.deleteSnapshot(authorization.snapshot_id);
      return restored;
    } catch {
      // Recovery is already applied and durably recorded. Retaining inert
      // chunks is safer than misreporting the workbook mutation as failed.
      return { ...restored, cleanupPending: true };
    }
  }
}

/**
 * Workbook-local recovery store. Snapshot payloads never leave this boundary
 * except transiently for host hashing/signing during pre-mutation registration.
 */
export class OfficeRecoveryStore {
  readonly #run: ExcelBatchRunner;
  readonly #supportsApi: () => boolean;
  readonly #now: () => Date;
  readonly #continuity: StructuralContinuity;

  constructor(options?: {
    readonly run?: ExcelBatchRunner;
    readonly supportsApi?: () => boolean;
    readonly now?: () => Date;
    readonly continuity?: StructuralContinuity;
  }) {
    this.#run = options?.run ?? ((batch) => Excel.run(batch));
    this.#supportsApi = options?.supportsApi ?? supportsRollbackApi;
    this.#now = options?.now ?? (() => new Date());
    this.#continuity = options?.continuity ?? new WorkbookStructuralContinuity(this.#run);
  }

  async captureAndStore(snapshotId: string, input: SetRangeInput): Promise<SetRangeSnapshot> {
    requireSnapshotId(snapshotId);
    const target = parseRangeAddress(input.range);
    const snapshot = await this.#capture(input.sheet, target.address, snapshotFootprint(input));
    await this.#writePart(snapshotId, "snapshot", snapshot);
    const roundTripped = await this.#readPart(snapshotId, "snapshot");
    if (!snapshotsEqual(snapshot, roundTripped)) {
      throw new Error("Snapshot storage round trip changed the payload");
    }
    return snapshot;
  }

  /** Validates the exact snapshot payload without creating recovery storage. */
  async validateSnapshot(input: SetRangeInput): Promise<void> {
    const target = parseRangeAddress(input.range);
    await this.#capture(input.sheet, target.address, snapshotFootprint(input));
  }

  async captureBaseline(snapshotId: string, original: SetRangeSnapshot): Promise<SetRangeSnapshot> {
    const baseline = await this.#captureTarget(original);
    await this.#writePart(snapshotId, "baseline", baseline);
    const roundTripped = await this.#readPart(snapshotId, "baseline");
    if (!snapshotsEqual(baseline, roundTripped)) {
      throw new Error("Baseline storage round trip changed the payload");
    }
    return baseline;
  }

  /** Restores only after the host has verified the token and supplied its digest. */
  async restore(snapshotId: string, expectedSnapshotDigest: string): Promise<RestoreResult> {
    requireSnapshotId(snapshotId);
    if (!/^[a-f0-9]{64}$/.test(expectedSnapshotDigest)) {
      throw new ExcelAdapterInputError("expected snapshot digest is invalid");
    }
    const original = await this.#readPart(snapshotId, "snapshot");
    if ((await digestSnapshot(original)) !== expectedSnapshotDigest) {
      throw new RestoreConflictError("The stored snapshot no longer matches its signed digest");
    }
    const baseline = await this.#readPart(snapshotId, "baseline");
    const current = await this.#captureTarget(original);
    if (sameSnapshotFootprint(current, original)) {
      return restoreResult(snapshotId, original);
    }
    if (!sameSnapshotFootprint(current, baseline)) {
      throw new RestoreConflictError("The affected workbook state changed after the operation");
    }

    await this.#apply(original);
    const restored = await this.#captureTarget(original);
    if (!sameSnapshotFootprint(restored, original)) {
      throw new Error("Excel did not round trip the restored state exactly");
    }
    return restoreResult(snapshotId, original);
  }

  async #captureTarget(reference: SetRangeSnapshot): Promise<SetRangeSnapshot> {
    if (reference.geometry_revision === undefined) {
      throw new RestoreConflictError(
        "The legacy snapshot does not prove structural observation continuity",
      );
    }
    await this.#continuity.ensureStarted();
    if (this.#continuity.revision(reference.sheet_id) !== reference.geometry_revision) {
      throw new RestoreConflictError("The snapshot target geometry is no longer continuous");
    }
    const captured = await this.#capture(
      reference.sheet_id,
      reference.address,
      reference.footprint,
    );
    if (
      captured.sheet_id !== reference.sheet_id ||
      captured.address !== reference.address ||
      captured.row_count !== reference.row_count ||
      captured.column_count !== reference.column_count ||
      captured.geometry_revision !== reference.geometry_revision
    ) {
      throw new RestoreConflictError("The snapshot target geometry is no longer continuous");
    }
    return captured;
  }

  async #capture(
    sheetNameOrId: string,
    address: string,
    footprint: SnapshotFootprint,
  ): Promise<SetRangeSnapshot> {
    if (!this.#supportsApi()) {
      throw new ExcelAdapterCapabilityError("Safe set_range rollback requires ExcelApi 1.13");
    }
    await this.#continuity.ensureStarted();
    return this.#run(async (context) => {
      const worksheet = context.workbook.worksheets.getItem(sheetNameOrId);
      const range = worksheet.getRange(address);
      if (
        (footprint.contents && typeof range.getSpecialCellsOrNullObject !== "function") ||
        typeof range.getMergedAreasOrNullObject !== "function"
      ) {
        throw new ExcelAdapterCapabilityError(
          "Safe set_range rollback requires formula and merged-area inspection",
        );
      }
      const formulaAreas = footprint.contents
        ? range.getSpecialCellsOrNullObject("Formulas")
        : undefined;
      const mergedAreas = range.getMergedAreasOrNullObject();
      worksheet.load("id");
      range.load(
        [
          "address,rowIndex,columnIndex,rowCount,columnCount",
          ...(footprint.contents ? ["values,formulas,valueTypes,hasSpill,savedAsArray"] : []),
          ...(footprint.number_format ? ["numberFormat"] : []),
        ].join(","),
      );
      formulaAreas?.load("isNullObject");
      mergedAreas.load("isNullObject");
      await context.sync();

      if (footprint.contents) requireScalarFormulaState(range);
      if (!mergedAreas.isNullObject) {
        throw new UnsupportedSnapshotStateError(
          "merged_range",
          "Merged ranges are outside the minimal rollback boundary",
        );
      }

      const loadedFormatting = loadSnapshotFormatting(range, footprint);
      let formulaRanges: readonly Excel.Range[] = [];
      if (formulaAreas && !formulaAreas.isNullObject) {
        formulaAreas.areas.load(
          "items/rowIndex,items/columnIndex,items/rowCount,items/columnCount",
        );
      }
      if (
        loadedFormatting.cells !== undefined ||
        loadedFormatting.rowFormats !== undefined ||
        loadedFormatting.columnFormats !== undefined ||
        (formulaAreas && !formulaAreas.isNullObject)
      ) {
        await context.sync();
      }
      if (formulaAreas && !formulaAreas.isNullObject) {
        formulaRanges = formulaAreas.areas.items;
      }
      return snapshotFromLoadedRange(
        worksheet.id,
        range,
        formulaRanges,
        footprint.contents,
        footprint.number_format,
        {
          footprint,
          loadedFormatting,
          geometryRevision: this.#continuity.revision(worksheet.id),
        },
      );
    });
  }

  async #apply(snapshot: SetRangeSnapshot): Promise<void> {
    validateSnapshotDimensions(snapshot);
    await this.#run(async (context) => {
      const worksheet = context.workbook.worksheets.getItem(snapshot.sheet_id);
      const range = worksheet.getRange(snapshot.address);
      if (snapshot.footprint.contents) {
        range.clear("Contents");
        for (let row = 0; row < snapshot.row_count; row += 1) {
          for (let column = 0; column < snapshot.column_count; column += 1) {
            const value = snapshot.cells[row]?.[column];
            if (!value || value.kind === "blank") continue;
            const cell = range.getCell(row, column);
            if (value.kind === "formula") cell.formulas = [[value.formula]];
            else cell.values = [[escapeFormulaLikeLiteral(value.value)]];
          }
        }
      }
      if (snapshot.footprint.number_format)
        range.numberFormat = cloneStringMatrix(snapshot.number_formats);
      if (snapshot.formatting !== undefined) {
        for (let row = 0; row < snapshot.row_count; row += 1) {
          for (let column = 0; column < snapshot.column_count; column += 1) {
            const saved = snapshot.formatting[row]?.[column];
            if (!saved) throw new Error("Recovery formatting cell is missing");
            applySnapshotCellFormat(range.getCell(row, column).format, saved, snapshot.footprint);
          }
        }
      }
      for (let row = 0; row < (snapshot.row_heights?.length ?? 0); row += 1) {
        range.getRow(row).getEntireRow().format.rowHeight = snapshot.row_heights?.[row] as number;
      }
      for (let column = 0; column < (snapshot.column_widths?.length ?? 0); column += 1) {
        range.getColumn(column).getEntireColumn().format.columnWidth = snapshot.column_widths?.[
          column
        ] as number;
      }
      await context.sync();
    });
  }

  async #writePart(
    snapshotId: string,
    part: SnapshotPart,
    snapshot: SetRangeSnapshot,
  ): Promise<void> {
    const chunks = encodeSnapshotChunks(snapshot);
    const createdAt = recoveryTimestamp(this.#now());
    await this.#run(async (context) => {
      const sheet = await recoverySheet(context);
      const used = sheet.getUsedRangeOrNullObject(true);
      used.load("isNullObject,rowCount");
      await context.sync();
      const startRow = used.isNullObject ? 1 : Math.max(1, used.rowCount);
      const rows = chunks.map((chunk, index) => [
        snapshotId,
        part,
        index,
        chunks.length,
        chunk,
        createdAt,
      ]);
      sheet.getRangeByIndexes(startRow, 0, rows.length, recoveryColumnCount).values = rows;
      await context.sync();
    });
  }

  async #readPart(snapshotId: string, part: SnapshotPart): Promise<SetRangeSnapshot> {
    return this.#run(async (context) => {
      const sheet = context.workbook.worksheets.getItemOrNullObject(recoverySheetName);
      sheet.load("isNullObject");
      await context.sync();
      if (sheet.isNullObject) throw new RestoreConflictError("Recovery worksheet is missing");
      const used = sheet.getUsedRangeOrNullObject(true);
      used.load("isNullObject,values");
      await context.sync();
      if (used.isNullObject) throw new RestoreConflictError("Recovery snapshot is missing");
      const rows = used.values
        .slice(1)
        .filter((row) => row[0] === snapshotId && row[1] === part)
        .map((row) => ({ index: row[2], total: row[3], chunk: row[4] }));
      if (rows.length === 0) throw new RestoreConflictError(`Recovery ${part} is missing`);
      const total = rows[0]?.total;
      if (!Number.isInteger(total) || total !== rows.length) {
        throw new RestoreConflictError(`Recovery ${part} chunks are incomplete`);
      }
      rows.sort((left, right) => Number(left.index) - Number(right.index));
      for (let index = 0; index < rows.length; index += 1) {
        if (
          rows[index]?.index !== index ||
          rows[index]?.total !== total ||
          typeof rows[index]?.chunk !== "string"
        ) {
          throw new RestoreConflictError(`Recovery ${part} chunks are invalid`);
        }
      }
      let decoded: unknown;
      try {
        decoded = decodeSnapshotChunks(rows.map((row) => row.chunk as string));
      } catch {
        throw new RestoreConflictError(`Recovery ${part} payload is invalid`);
      }
      assertValid(`stored recovery ${part}`, validateSchema("set_range_snapshot", decoded));
      return decoded as SetRangeSnapshot;
    });
  }

  async deleteSnapshot(snapshotId: string): Promise<void> {
    await this.#run(async (context) => {
      const sheet = context.workbook.worksheets.getItemOrNullObject(recoverySheetName);
      sheet.load("isNullObject");
      await context.sync();
      if (sheet.isNullObject) return;
      const used = sheet.getUsedRangeOrNullObject(true);
      used.load("isNullObject,values");
      await context.sync();
      if (used.isNullObject) return;
      for (let row = 1; row < used.values.length; row += 1) {
        if (used.values[row]?.[0] === snapshotId) {
          sheet.getRangeByIndexes(row, 0, 1, recoveryColumnCount).clear("Contents");
        }
      }
      await context.sync();
    });
  }

  /** Whether this workbook file carries previous values of changed cells. */
  async hasCopies(): Promise<boolean> {
    return this.#run(async (context) => {
      const sheet = context.workbook.worksheets.getItemOrNullObject(recoverySheetName);
      sheet.load("isNullObject");
      await context.sync();
      if (sheet.isNullObject) return false;
      const marker = sheet.getRange("A1");
      marker.load("values");
      const used = sheet.getUsedRangeOrNullObject(true);
      used.load("isNullObject,rowCount");
      await context.sync();
      return marker.values[0]?.[0] === recoveryMarker && !used.isNullObject && used.rowCount > 1;
    });
  }

  /**
   * Remove every stored copy with its own worksheet. The user asks for this
   * explicitly: earlier changes cannot be undone afterwards.
   */
  async purge(): Promise<void> {
    await this.#run(async (context) => {
      const sheet = context.workbook.worksheets.getItemOrNullObject(recoverySheetName);
      sheet.load("isNullObject");
      await context.sync();
      if (sheet.isNullObject) return;
      const marker = sheet.getRange("A1");
      marker.load("values");
      await context.sync();
      if (marker.values[0]?.[0] !== recoveryMarker) {
        throw new RestoreConflictError("The recovery worksheet name is already in use");
      }
      try {
        // Excel refuses to delete a very hidden worksheet.
        sheet.visibility = "Hidden" as Excel.SheetVisibility;
        sheet.delete();
        await context.sync();
      } catch (error) {
        sheet.visibility = "VeryHidden" as Excel.SheetVisibility;
        await context.sync().catch(() => undefined);
        throw error;
      }
    });
  }

  /** Read-only metadata for conservative manual recovery/cleanup decisions. */
  async inspectSnapshots(): Promise<RecoverySnapshotInventory> {
    return this.#run(async (context) => {
      const sheet = context.workbook.worksheets.getItemOrNullObject(recoverySheetName);
      sheet.load("isNullObject");
      await context.sync();
      if (sheet.isNullObject) return { snapshots: [], corruptRows: 0 };
      const used = sheet.getUsedRangeOrNullObject(true);
      used.load("isNullObject,values");
      await context.sync();
      if (used.isNullObject) return { snapshots: [], corruptRows: 0 };
      return recoverySnapshotInventory(used.values.slice(1));
    });
  }
}

function recoveryTimestamp(value: Date): string {
  if (!(value instanceof Date) || !Number.isFinite(value.getTime())) {
    throw new Error("Recovery snapshot clock returned an invalid timestamp");
  }
  return value.toISOString();
}

function recoverySnapshotInventory(
  rows: readonly (readonly unknown[])[],
): RecoverySnapshotInventory {
  const grouped = new Map<string, { snapshot: unknown[][]; baseline: unknown[][] }>();
  let corruptRows = 0;
  for (const row of rows) {
    if (row.every((value) => value === "" || value === null || value === undefined)) continue;
    const snapshotId = row[0];
    const part = row[1];
    if (
      typeof snapshotId !== "string" ||
      !validSnapshotId(snapshotId) ||
      (part !== "snapshot" && part !== "baseline")
    ) {
      corruptRows += 1;
      continue;
    }
    const entry = grouped.get(snapshotId) ?? { snapshot: [], baseline: [] };
    entry[part].push([...row]);
    grouped.set(snapshotId, entry);
  }
  const snapshots = [...grouped.entries()]
    .map(([snapshotId, parts]) => {
      const snapshot = inspectRecoveryPart(parts.snapshot);
      const baseline = inspectRecoveryPart(parts.baseline);
      return {
        snapshotId,
        snapshot: snapshot.state,
        baseline: baseline.state,
        snapshotCreatedAt: snapshot.createdAt,
        baselineCreatedAt: baseline.createdAt,
      } satisfies RecoverySnapshotInventoryItem;
    })
    .sort((left, right) => left.snapshotId.localeCompare(right.snapshotId));
  return { snapshots, corruptRows };
}

function inspectRecoveryPart(rows: readonly (readonly unknown[])[]): {
  readonly state: "missing" | "complete" | "incomplete";
  readonly createdAt: string | null;
} {
  if (rows.length === 0) return { state: "missing", createdAt: null };
  const total = rows[0]?.[3];
  const indices = rows.map((row) => row[2]);
  const timestamps = rows
    .map((row) => row[5])
    .filter((value) => value !== undefined && value !== "");
  const legacy = timestamps.length === 0;
  const timestamp =
    !legacy &&
    timestamps.length === rows.length &&
    timestamps.every((value) => value === timestamps[0])
      ? parseRecoveryTimestamp(timestamps[0])
      : null;
  const complete =
    Number.isInteger(total) &&
    (total as number) > 0 &&
    rows.length === total &&
    indices.every((index) => Number.isInteger(index)) &&
    new Set(indices).size === rows.length &&
    indices.every((_, index) => indices.includes(index)) &&
    rows.every((row) => row[3] === total && typeof row[4] === "string") &&
    (legacy || timestamp !== null);
  return { state: complete ? "complete" : "incomplete", createdAt: timestamp };
}

function parseRecoveryTimestamp(value: unknown): string | null {
  if (typeof value !== "string") return null;
  const timestamp = Date.parse(value);
  return Number.isFinite(timestamp) && new Date(timestamp).toISOString() === value ? value : null;
}

function restoreResult(snapshotId: string, snapshot: SetRangeSnapshot): RestoreResult {
  return {
    snapshotId,
    sheetId: snapshot.sheet_id,
    address: snapshot.address,
    restored: true,
  };
}

async function recoverySheet(context: Excel.RequestContext): Promise<Excel.Worksheet> {
  const worksheets = context.workbook.worksheets;
  let sheet = worksheets.getItemOrNullObject(recoverySheetName);
  sheet.load("isNullObject,visibility");
  await context.sync();
  if (sheet.isNullObject) {
    sheet = worksheets.add(recoverySheetName);
    sheet.getRange("A1").values = [[recoveryMarker]];
  } else {
    const marker = sheet.getRange("A1");
    marker.load("values");
    await context.sync();
    if (marker.values[0]?.[0] !== recoveryMarker) {
      throw new RestoreConflictError("The recovery worksheet name is already in use");
    }
  }
  sheet.visibility = "VeryHidden" as Excel.SheetVisibility;
  await context.sync();
  return sheet;
}

export function snapshotFromLoadedRange(
  sheetId: string,
  range: Excel.Range,
  formulaRanges: readonly Excel.Range[],
  contentsFootprint: boolean,
  numberFormatFootprint: boolean,
  options?: {
    readonly footprint: SnapshotFootprint;
    readonly loadedFormatting: LoadedSnapshotFormatting;
    readonly geometryRevision?: number;
  },
): SetRangeSnapshot {
  const footprint = options?.footprint ?? {
    contents: contentsFootprint,
    number_format: numberFormatFootprint,
  };
  const formatting = options?.loadedFormatting.cells?.map((row) =>
    row.map((loaded) => snapshotCellFormat(loaded, footprint)),
  );
  const rowHeights = options?.loadedFormatting.rowFormats?.map((format) =>
    requiredFiniteNumber(format.rowHeight, "row height"),
  );
  const columnWidths = options?.loadedFormatting.columnFormats?.map((format) =>
    requiredFiniteNumber(format.columnWidth, "column width"),
  );
  const snapshot = {
    version: 1,
    sheet_id: sheetId,
    address: localAddress(range.address),
    row_count: range.rowCount,
    column_count: range.columnCount,
    ...(options?.geometryRevision === undefined
      ? {}
      : { geometry_revision: options.geometryRevision }),
    cells: footprint.contents
      ? typedCells(range, formulaRanges)
      : Array.from({ length: range.rowCount }, () =>
          Array.from({ length: range.columnCount }, () => ({ kind: "blank" as const })),
        ),
    number_formats: footprint.number_format
      ? stringMatrix("numberFormat", range.numberFormat, range.rowCount, range.columnCount)
      : Array.from({ length: range.rowCount }, () =>
          Array.from({ length: range.columnCount }, () => "General"),
        ),
    ...(formatting === undefined ? {} : { formatting }),
    ...(rowHeights === undefined ? {} : { row_heights: rowHeights }),
    ...(columnWidths === undefined ? {} : { column_widths: columnWidths }),
    footprint,
  } as SetRangeSnapshot;
  assertValid("set_range snapshot", validateSchema("set_range_snapshot", snapshot));
  validateSnapshotDimensions(snapshot);
  return snapshot;
}

function snapshotCellFormat(
  loaded: LoadedCellFormat,
  footprint: SnapshotFootprint,
): SnapshotCellFormat {
  const font = footprint.font?.reduce<Record<string, string | number | boolean>>(
    (result, property) => {
      const value = loaded.format.font[property];
      if (property === "size") result[property] = requiredFiniteNumber(value, `font.${property}`);
      else if (property === "bold" || property === "italic")
        result[property] = requiredBoolean(value, `font.${property}`);
      else result[property] = requiredString(value, `font.${property}`);
      return result;
    },
    {},
  );
  const snapshot = {
    ...(font === undefined ? {} : { font }),
    ...(footprint.fill ? { fill: requiredString(loaded.format.fill.color, "fill color") } : {}),
    ...(footprint.horizontal_alignment
      ? {
          horizontal_alignment: requiredString(
            loaded.format.horizontalAlignment,
            "horizontal alignment",
          ),
        }
      : {}),
    ...(footprint.vertical_alignment
      ? {
          vertical_alignment: requiredString(loaded.format.verticalAlignment, "vertical alignment"),
        }
      : {}),
    ...(footprint.wrap_text
      ? { wrap_text: requiredBoolean(loaded.format.wrapText, "wrap text") }
      : {}),
    ...(loaded.borders.length === 0
      ? {}
      : {
          borders: loaded.borders.map(({ edge, border }) => ({
            edge,
            style: requiredString(border.style, `${edge} border style`),
            color: requiredString(border.color, `${edge} border color`),
            weight: requiredString(border.weight, `${edge} border weight`),
          })),
        }),
  } as SnapshotCellFormat;
  return snapshot;
}

function applySnapshotCellFormat(
  target: Excel.RangeFormat,
  saved: SnapshotCellFormat,
  footprint: SnapshotFootprint,
): void {
  for (const property of footprint.font ?? []) {
    const value = saved.font?.[property];
    switch (property) {
      case "name":
        target.font.name = requiredString(value, `font.${property}`);
        break;
      case "size":
        target.font.size = requiredFiniteNumber(value, `font.${property}`);
        break;
      case "bold":
        target.font.bold = requiredBoolean(value, `font.${property}`);
        break;
      case "italic":
        target.font.italic = requiredBoolean(value, `font.${property}`);
        break;
      case "underline":
        target.font.underline = requiredString(
          value,
          `font.${property}`,
        ) as Excel.RangeUnderlineStyle;
        break;
      case "color":
        target.font.color = requiredString(value, `font.${property}`);
        break;
    }
  }
  if (footprint.fill) target.fill.color = requiredString(saved.fill, "fill color");
  if (footprint.horizontal_alignment) {
    target.horizontalAlignment = requiredString(
      saved.horizontal_alignment,
      "horizontal alignment",
    ) as Excel.HorizontalAlignment;
  }
  if (footprint.vertical_alignment) {
    target.verticalAlignment = requiredString(
      saved.vertical_alignment,
      "vertical alignment",
    ) as Excel.VerticalAlignment;
  }
  if (footprint.wrap_text) target.wrapText = requiredBoolean(saved.wrap_text, "wrap text");
  for (const savedBorder of saved.borders ?? []) {
    const targetBorder = target.borders.getItem(
      nativeBorderEdges[savedBorder.edge] as Excel.BorderIndex,
    );
    targetBorder.style = savedBorder.style as Excel.BorderLineStyle;
    targetBorder.color = savedBorder.color;
    targetBorder.weight = savedBorder.weight as Excel.BorderWeight;
  }
}

function requiredString(value: unknown, name: string): string {
  if (typeof value !== "string") {
    throw new ExcelAdapterCapabilityError(`Excel returned an invalid ${name}`);
  }
  return value;
}

function requiredFiniteNumber(value: unknown, name: string): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value < 0) {
    throw new ExcelAdapterCapabilityError(`Excel returned an invalid ${name}`);
  }
  return value;
}

function requiredBoolean(value: unknown, name: string): boolean {
  if (typeof value !== "boolean") {
    throw new ExcelAdapterCapabilityError(`Excel returned an invalid ${name}`);
  }
  return value;
}

function typedCells(
  range: Excel.Range,
  formulaRanges: readonly Excel.Range[],
): SetRangeSnapshot["cells"] {
  const mask = formulaMask(range, formulaRanges);
  const rows: TypedSnapshotCell[][] = [];
  for (let row = 0; row < range.rowCount; row += 1) {
    const cells: TypedSnapshotCell[] = [];
    for (let column = 0; column < range.columnCount; column += 1) {
      if (mask[row]?.[column]) {
        const formula = range.formulas[row]?.[column];
        if (typeof formula !== "string" || !formula.startsWith("=")) {
          throw new ExcelAdapterCapabilityError("Excel did not return an exact A1 formula string");
        }
        cells.push({ kind: "formula", formula });
        continue;
      }
      const value = range.values[row]?.[column];
      switch (String(range.valueTypes[row]?.[column]).toLowerCase()) {
        case "empty":
          cells.push({ kind: "blank" });
          break;
        case "string":
          if (typeof value !== "string") throw unsupportedValueType(row, column);
          cells.push({ kind: "string", value });
          break;
        case "integer":
        case "double":
          if (typeof value !== "number" || !Number.isFinite(value)) {
            throw unsupportedValueType(row, column);
          }
          cells.push({ kind: "number", value });
          break;
        case "boolean":
          if (typeof value !== "boolean") throw unsupportedValueType(row, column);
          cells.push({ kind: "boolean", value });
          break;
        default:
          throw unsupportedValueType(row, column);
      }
    }
    rows.push(cells);
  }
  return rows as SetRangeSnapshot["cells"];
}

function formulaMask(range: Excel.Range, formulaRanges: readonly Excel.Range[]): boolean[][] {
  const mask = Array.from({ length: range.rowCount }, () =>
    Array.from({ length: range.columnCount }, () => false),
  );
  for (const area of formulaRanges) {
    const firstRow = area.rowIndex - range.rowIndex;
    const firstColumn = area.columnIndex - range.columnIndex;
    for (let row = firstRow; row < firstRow + area.rowCount; row += 1) {
      for (let column = firstColumn; column < firstColumn + area.columnCount; column += 1) {
        const maskRow = mask[row];
        if (maskRow?.[column] === undefined) {
          throw new ExcelAdapterCapabilityError(
            "Excel returned a formula outside the target range",
          );
        }
        maskRow[column] = true;
      }
    }
  }
  return mask;
}

function unsupportedValueType(row: number, column: number): UnsupportedSnapshotStateError {
  return new UnsupportedSnapshotStateError(
    "unsupported_value_type",
    `Cell ${row + 1},${column + 1} has a value type outside the minimal rollback boundary`,
  );
}

function stringMatrix(
  name: string,
  matrix: unknown,
  rows: number,
  columns: number,
): SetRangeSnapshot["number_formats"] {
  if (!Array.isArray(matrix) || matrix.length !== rows) {
    throw new ExcelAdapterCapabilityError(`Excel returned an invalid ${name} matrix`);
  }
  const result = matrix.map((row) => {
    if (
      !Array.isArray(row) ||
      row.length !== columns ||
      row.some((value) => typeof value !== "string")
    ) {
      throw new ExcelAdapterCapabilityError(`Excel returned an invalid ${name} matrix`);
    }
    return [...row] as string[];
  });
  return result as SetRangeSnapshot["number_formats"];
}

function validateSnapshotDimensions(snapshot: SetRangeSnapshot): void {
  const rectangular = (matrix: readonly (readonly unknown[])[] | undefined): boolean =>
    matrix !== undefined &&
    matrix.length === snapshot.row_count &&
    matrix.every((row) => row.length === snapshot.column_count);
  if (!rectangular(snapshot.cells) || !rectangular(snapshot.number_formats)) {
    throw new ExcelAdapterCapabilityError("Recovery snapshot matrices do not match its geometry");
  }
  const cellFormatting =
    snapshot.footprint.font !== undefined ||
    snapshot.footprint.fill === true ||
    snapshot.footprint.horizontal_alignment === true ||
    snapshot.footprint.vertical_alignment === true ||
    snapshot.footprint.wrap_text === true ||
    snapshot.footprint.borders !== undefined;
  if (
    cellFormatting !== (snapshot.formatting !== undefined) ||
    (snapshot.formatting !== undefined && !rectangular(snapshot.formatting))
  ) {
    throw new ExcelAdapterCapabilityError(
      "Recovery formatting matrix does not match its footprint",
    );
  }
  for (let row = 0; row < (snapshot.formatting?.length ?? 0); row += 1) {
    for (let column = 0; column < (snapshot.formatting?.[row]?.length ?? 0); column += 1) {
      validateSnapshotCellFootprint(
        snapshot.formatting?.[row]?.[column] as SnapshotCellFormat,
        snapshot.footprint,
        row,
        column,
        snapshot.row_count,
        snapshot.column_count,
      );
    }
  }
  if (
    (snapshot.footprint.row_height === true) !== (snapshot.row_heights !== undefined) ||
    (snapshot.row_heights !== undefined && snapshot.row_heights.length !== snapshot.row_count)
  ) {
    throw new ExcelAdapterCapabilityError("Recovery row heights do not match its footprint");
  }
  if (
    (snapshot.footprint.column_width === true) !== (snapshot.column_widths !== undefined) ||
    (snapshot.column_widths !== undefined &&
      snapshot.column_widths.length !== snapshot.column_count)
  ) {
    throw new ExcelAdapterCapabilityError("Recovery column widths do not match its footprint");
  }
}

function validateSnapshotCellFootprint(
  cell: SnapshotCellFormat,
  footprint: SnapshotFootprint,
  row: number,
  column: number,
  rowCount: number,
  columnCount: number,
): void {
  const actualFont = cell.font === undefined ? [] : Object.keys(cell.font).sort();
  const expectedFont = [...(footprint.font ?? [])].sort();
  if (JSON.stringify(actualFont) !== JSON.stringify(expectedFont)) {
    throw new ExcelAdapterCapabilityError("Recovery font does not match its footprint");
  }
  const propertyPresence: readonly [keyof SnapshotCellFormat, boolean][] = [
    ["fill", footprint.fill === true],
    ["horizontal_alignment", footprint.horizontal_alignment === true],
    ["vertical_alignment", footprint.vertical_alignment === true],
    ["wrap_text", footprint.wrap_text === true],
  ];
  for (const [property, expected] of propertyPresence) {
    if (Object.hasOwn(cell, property) !== expected) {
      throw new ExcelAdapterCapabilityError(`Recovery ${property} does not match its footprint`);
    }
  }
  const actualBorders = cell.borders?.map((border) => border.edge) ?? [];
  const expectedBorders = snapshotBorderEdges(
    footprint.borders ?? [],
    row,
    column,
    rowCount,
    columnCount,
  );
  if (JSON.stringify(actualBorders) !== JSON.stringify(expectedBorders)) {
    throw new ExcelAdapterCapabilityError("Recovery borders do not match their footprint");
  }
}

export function sameSnapshotFootprint(left: SetRangeSnapshot, right: SetRangeSnapshot): boolean {
  if (
    left.sheet_id !== right.sheet_id ||
    left.address !== right.address ||
    left.row_count !== right.row_count ||
    left.column_count !== right.column_count ||
    left.geometry_revision !== right.geometry_revision
  ) {
    return false;
  }
  if (canonicalJSONValue(left.footprint) !== canonicalJSONValue(right.footprint)) return false;
  if (
    right.footprint.contents &&
    canonicalJSONValue(left.cells) !== canonicalJSONValue(right.cells)
  ) {
    return false;
  }
  if (
    right.footprint.number_format &&
    canonicalJSONValue(left.number_formats) !== canonicalJSONValue(right.number_formats)
  ) {
    return false;
  }
  if (
    right.formatting !== undefined &&
    canonicalJSONValue(left.formatting) !== canonicalJSONValue(right.formatting)
  ) {
    return false;
  }
  if (
    right.footprint.row_height &&
    canonicalJSONValue(left.row_heights) !== canonicalJSONValue(right.row_heights)
  ) {
    return false;
  }
  return (
    !right.footprint.column_width ||
    canonicalJSONValue(left.column_widths) === canonicalJSONValue(right.column_widths)
  );
}

export function snapshotsEqual(left: SetRangeSnapshot, right: SetRangeSnapshot): boolean {
  return canonicalSnapshotJSON(left) === canonicalSnapshotJSON(right);
}

export function canonicalSnapshotJSON(snapshot: SetRangeSnapshot): string {
  assertValid("set_range snapshot", validateSchema("set_range_snapshot", snapshot));
  validateSnapshotDimensions(snapshot);
  return canonicalJSONValue(snapshot);
}

function canonicalJSONValue(value: unknown): string {
  // Match Go encoding/json's default string escaping used by the host after it
  // recursively sorts object keys. Replacing after JSON.stringify is safe:
  // these code points are escaped everywhere Go would escape them, including
  // inside property names.
  return JSON.stringify(sortJson(value))
    .replaceAll("&", "\\u0026")
    .replaceAll("<", "\\u003c")
    .replaceAll(">", "\\u003e")
    .replaceAll("\u2028", "\\u2028")
    .replaceAll("\u2029", "\\u2029");
}

export function encodeSnapshotChunks(snapshot: SetRangeSnapshot): string[] {
  assertValid("set_range snapshot", validateSchema("set_range_snapshot", snapshot));
  return splitChunks(encodeBase64Url(JSON.stringify(snapshot)));
}

export function decodeSnapshotChunks(chunks: readonly string[]): SetRangeSnapshot {
  if (chunks.length === 0 || chunks.some((chunk) => !/^[A-Za-z0-9_-]*$/.test(chunk))) {
    throw new RestoreConflictError("Recovery snapshot chunks are invalid");
  }
  const decoded: unknown = JSON.parse(decodeBase64Url(chunks.join("")));
  assertValid("stored recovery snapshot", validateSchema("set_range_snapshot", decoded));
  const snapshot = decoded as SetRangeSnapshot;
  validateSnapshotDimensions(snapshot);
  return snapshot;
}

export async function digestSnapshot(snapshot: SetRangeSnapshot): Promise<string> {
  return digestCanonicalJSON(canonicalSnapshotJSON(snapshot));
}

export async function digestFootprint(snapshot: SetRangeSnapshot): Promise<string> {
  return digestJSONValue(snapshot.footprint);
}

async function digestJSONValue(value: unknown): Promise<string> {
  return digestCanonicalJSON(canonicalJSONValue(value));
}

async function digestCanonicalJSON(canonical: string): Promise<string> {
  if (!globalThis.crypto?.subtle) throw new Error("Web Crypto SHA-256 is unavailable");
  const bytes = new TextEncoder().encode(canonical);
  const digest = new Uint8Array(await globalThis.crypto.subtle.digest("SHA-256", bytes));
  return [...digest].map((byte) => byte.toString(16).padStart(2, "0")).join("");
}

function sortJson(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(sortJson);
  if (typeof value !== "object" || value === null) return value;
  const result: Record<string, unknown> = {};
  for (const key of Object.keys(value).sort()) {
    result[key] = sortJson((value as Record<string, unknown>)[key]);
  }
  return result;
}

function splitChunks(value: string): string[] {
  const chunks: string[] = [];
  for (let index = 0; index < value.length; index += chunkLength) {
    chunks.push(value.slice(index, index + chunkLength));
  }
  return chunks.length === 0 ? [""] : chunks;
}

function encodeBase64Url(value: string): string {
  const bytes = new TextEncoder().encode(value);
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

function decodeBase64Url(value: string): string {
  const base64 = value.replaceAll("-", "+").replaceAll("_", "/");
  const padded = base64 + "=".repeat((4 - (base64.length % 4)) % 4);
  const binary = atob(padded);
  const bytes = Uint8Array.from(binary, (character) => character.charCodeAt(0));
  return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
}

function cloneStringMatrix(matrix: readonly (readonly string[])[]): string[][] {
  return matrix.map((row) => [...row]);
}

function escapeFormulaLikeLiteral(value: PrimitiveCellValue): PrimitiveCellValue {
  return typeof value === "string" && /^['+=-]/.test(value) ? `'${value}` : value;
}

function localAddress(address: string): string {
  const separator = address.lastIndexOf("!");
  return separator < 0 ? address : address.slice(separator + 1);
}

function requireSnapshotId(value: string): void {
  if (!validSnapshotId(value)) {
    throw new ExcelAdapterInputError("snapshot id is invalid");
  }
}

function validSnapshotId(value: string): boolean {
  return /^[A-Za-z0-9][A-Za-z0-9._:-]{0,255}$/.test(value);
}

function supportsRollbackApi(): boolean {
  return (
    typeof Office !== "undefined" && Office.context.requirements.isSetSupported("ExcelApi", "1.13")
  );
}

function defaultSnapshotId(): string {
  if (!globalThis.crypto?.randomUUID) {
    throw new Error("Web Crypto randomUUID is required for recovery snapshots");
  }
  return `snapshot-${globalThis.crypto.randomUUID()}`;
}
