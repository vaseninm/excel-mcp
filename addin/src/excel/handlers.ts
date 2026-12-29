import { type CommandHandler, NormalizedError } from "../bridge/dispatcher";
import { assertValid, validateSchema } from "../bridge/protocol";
import { A1AddressError, parseRangeAddress } from "./a1";
import { isCursorExpired, isCursorInvalid } from "./cursor";
import { ExcelSheetNotFoundError } from "./errors";
import {
  FindInputError,
  FindMatchTooLargeError,
  type FindPaginationBackend,
  type FindScope,
  type FindType,
  readFindPage,
} from "./find";
import type { OfficeDataValidationObjectAdapter } from "./format-validation-object-adapters";
import {
  type ModifyObjectAction,
  type ModifyObjectInput,
  type ModifyObjectType,
  type ObjectAdapterResult,
  type ObjectAdapters,
  objectAdapterFor,
} from "./objects";
import {
  ExcelAdapterCapabilityError,
  ExcelAdapterInputError,
  validateSetRangeInput,
} from "./office-workbook-adapter";
import {
  RangePageTooLargeError,
  type RangePaginationBackend,
  readRangePage,
} from "./range-pagination";
import {
  RestoreConflictError,
  type SetRangeRecovery,
  type SetRangeRestorer,
  type UnsupportedSnapshotStateError,
} from "./rollback";
import type { SheetAdapter } from "./sheets";
import {
  type ColumnStructureInput,
  prepareColumns,
  prepareFreezePanes,
  prepareRange,
  prepareRows,
  type RangeStructureInput,
  type RowStructureInput,
  type SheetStructureInput,
  type StructureAdapter,
} from "./structure";
import type {
  CopyRangeInput,
  FormulaMatrix,
  GetRangeInput,
  InspectFormulaInput,
  NumberFormatMatrix,
  RangeInclude,
  RecalculateInput,
  SetRangeInput,
  ValueMatrix,
  WorkbookAdapter,
} from "./types";

export const largeOverwriteCellThreshold = 10_000;

/** Read operations expose only compact metadata or explicitly requested cells. */
export function createReadHandlers(
  adapter: WorkbookAdapter,
  pagination?: RangePaginationBackend & FindPaginationBackend,
): Readonly<
  Record<
    "get_workbook_context" | "get_selection" | "get_range" | "find" | "inspect_formula",
    CommandHandler
  >
> {
  return {
    get_workbook_context: async ({ args }) => {
      return readOutcome(
        adapter.getWorkbookContext({
          includeSelection: args.include_selection !== false,
          includeObjects: args.include_objects === true,
        }),
      );
    },
    get_selection: async () => readOutcome(adapter.getSelection()),
    get_range: async (context) => {
      const { args } = context;
      if (args.cursor !== undefined && pagination === undefined) {
        throw new NormalizedError("API_NOT_SUPPORTED", "Range cursors are implemented in task 7.4");
      }
      const representation = args.representation === "csv" ? "csv" : "json";
      if (representation === "csv" && pagination === undefined) {
        throw new NormalizedError(
          "API_NOT_SUPPORTED",
          "CSV range reads require pagination support",
        );
      }
      const input: GetRangeInput = {
        sheet: requiredString(args.sheet, "sheet"),
        range: requiredString(args.range, "range"),
        include: rangeIncludes(args.include),
      };
      if (
        representation === "csv" &&
        (input.include.length !== 1 || input.include[0] !== "values")
      ) {
        throw new NormalizedError("INVALID_ARGUMENTS", "CSV range reads require include: [values]");
      }
      if (pagination) {
        try {
          return {
            result: await readRangePage(
              context,
              {
                ...input,
                representation,
                ...(args.cursor === undefined
                  ? {}
                  : { cursor: requiredString(args.cursor, "cursor") }),
              },
              adapter,
              pagination,
            ),
          };
        } catch (error) {
          if (error instanceof RangePageTooLargeError) {
            throw new NormalizedError("CELL_TOO_LARGE", error.message, {
              details: {
                address: error.address,
                required_bytes: error.requiredBytes,
                limit_bytes: error.limitBytes,
              },
            });
          }
          if (isCursorExpired(error)) {
            throw new NormalizedError("CURSOR_EXPIRED", (error as Error).message);
          }
          if (isCursorInvalid(error)) {
            throw new NormalizedError("CURSOR_INVALID", (error as Error).message);
          }
          return readOutcome(Promise.reject(error));
        }
      }
      return readOutcome(adapter.getRange(input));
    },
    find: async (context) => {
      if (pagination === undefined) {
        throw new NormalizedError("API_NOT_SUPPORTED", "Find requires bounded cursor support");
      }
      const { args } = context;
      try {
        return {
          result: await readFindPage(
            context,
            {
              type: findType(args.type),
              query: requiredString(args.query, "query"),
              scope: findScope(args.scope),
              ...(args.sheet === undefined ? {} : { sheet: requiredString(args.sheet, "sheet") }),
              ...(args.cursor === undefined
                ? {}
                : { cursor: requiredString(args.cursor, "cursor") }),
            },
            adapter,
            pagination,
          ),
        };
      } catch (error) {
        if (error instanceof FindInputError || error instanceof A1AddressError) {
          throw new NormalizedError("INVALID_ARGUMENTS", error.message);
        }
        if (error instanceof FindMatchTooLargeError) {
          throw new NormalizedError("CELL_TOO_LARGE", error.message, {
            details: {
              address: error.address,
              required_bytes: error.requiredBytes,
              limit_bytes: error.limitBytes,
            },
          });
        }
        if (isCursorExpired(error)) {
          throw new NormalizedError("CURSOR_EXPIRED", (error as Error).message);
        }
        if (isCursorInvalid(error)) {
          throw new NormalizedError("CURSOR_INVALID", (error as Error).message);
        }
        return readOutcome(Promise.reject(error));
      }
    },
    inspect_formula: async ({ args }) => {
      const input: InspectFormulaInput = {
        sheet: requiredString(args.sheet, "sheet"),
        cell: requiredString(args.cell, "cell"),
      };
      const outcome = await readOutcome(adapter.inspectFormula(input));
      const result = outcome.result as Awaited<ReturnType<WorkbookAdapter["inspectFormula"]>>;
      return {
        result: {
          workbook: result.workbook,
          sheet: result.sheet,
          sheet_id: result.sheetId,
          cell: result.cell,
          formula: result.formula,
          is_formula: result.isFormula,
          value: result.value,
          value_type: result.valueType,
          precedents: serializeFormulaDependency(result.precedents),
          dependents: serializeFormulaDependency(result.dependents),
        },
      };
    },
  };
}

/** Formula-safe write handler with snapshot-backed recovery for its full footprint. */
export function createSetRangeHandler(
  adapter: WorkbookAdapter,
  recovery: SetRangeRecovery,
): CommandHandler {
  return async (context) => {
    const { args, operationId } = context;
    if (!operationId) {
      throw notApplied("INVALID_ARGUMENTS", "set_range requires an operation id");
    }
    const input: SetRangeInput = {
      sheet: requiredString(args.sheet, "sheet"),
      range: requiredString(args.range, "range"),
      ...(args.values === undefined ? {} : { values: args.values as ValueMatrix }),
      ...(args.formulas === undefined ? {} : { formulas: args.formulas as FormulaMatrix }),
      ...(args.number_formats === undefined
        ? {}
        : { numberFormats: args.number_formats as NumberFormatMatrix }),
      ...(args.format === undefined ? {} : { format: args.format as SetRangeInput["format"] }),
    };
    try {
      validateSetRangeInput(input);
    } catch (error) {
      if (error instanceof ExcelAdapterInputError || error instanceof A1AddressError) {
        throw notApplied("INVALID_ARGUMENTS", error.message);
      }
      throw error;
    }

    const target = parseRangeAddress(input.range);
    const cellCount = target.rowCount * target.columnCount;
    if (cellCount > largeOverwriteCellThreshold && args.force !== true) {
      let restoreSupported = true;
      let limitation: UnsupportedSnapshotStateError | undefined;
      try {
        await recovery.validateSnapshot(input);
      } catch (error) {
        if (isUnsupportedSnapshotState(error)) {
          restoreSupported = false;
          limitation = error;
        } else {
          throw snapshotValidationFailure(error);
        }
      }
      return {
        result: {
          requires_confirmation: true,
          session: context.session,
          scope: "range",
          sheet: input.sheet,
          affected_range: target.address,
          summary: previewSetRangeSummary(input.sheet, target.address, cellCount, limitation),
          restore_supported: restoreSupported,
        },
      };
    }

    let prepared: Awaited<ReturnType<SetRangeRecovery["prepare"]>>;
    try {
      prepared = await recovery.prepare(context, input);
    } catch (error) {
      if (isUnsupportedSnapshotState(error)) {
        if (args.force !== true) {
          return {
            result: {
              requires_confirmation: true,
              session: context.session,
              scope: "range",
              sheet: input.sheet,
              affected_range: target.address,
              summary: previewSetRangeSummary(input.sheet, target.address, cellCount, error),
              restore_supported: false,
            },
          };
        }
        return executeSetRangeWithoutRecovery(adapter, input, error);
      }
      if (error instanceof ExcelAdapterInputError || error instanceof A1AddressError) {
        throw notApplied("INVALID_ARGUMENTS", error.message);
      }
      if (error instanceof ExcelAdapterCapabilityError) {
        throw notApplied(error.code, error.message);
      }
      throw new NormalizedError("OFFICEJS_ERROR", "Recovery snapshot registration failed", {
        details: describe(error),
        mutationOutcome: "not_applied",
        recovery: {
          state: "unavailable",
          reason: "snapshot_not_registered",
        },
      });
    }

    let result: Awaited<ReturnType<WorkbookAdapter["setRange"]>>;
    try {
      result = await adapter.setRange(input, prepared.target);
    } catch (writeError) {
      try {
        await recovery.captureBaseline(prepared);
      } catch (baselineError) {
        throw new NormalizedError(
          "OFFICEJS_ERROR",
          "The write failed and its recovery baseline could not be verified",
          {
            details: {
              phase: "write_and_baseline",
              write: describe(writeError),
              baseline: recoveryFailureDetails(baselineError),
            },
            mutationOutcome: "unknown",
            recovery: {
              state: "blocked",
              snapshot_id: prepared.snapshotId,
              restore_token: prepared.restoreToken,
              reason: "baseline_unverified",
            },
          },
        );
      }
      throw new NormalizedError("OFFICEJS_ERROR", "The write failed after snapshot registration", {
        details: describe(writeError),
        mutationOutcome: "unknown",
        recovery: readyRecovery(prepared),
      });
    }

    if (
      prepared.target !== undefined &&
      (result.sheetId !== prepared.target.sheetId || result.address !== prepared.target.address)
    ) {
      throw new NormalizedError(
        "OFFICEJS_ERROR",
        "The write result did not prove the prepared recovery target",
        {
          details: {
            expected: prepared.target,
            observed: { sheetId: result.sheetId, address: result.address },
          },
          mutationOutcome: "unknown",
          recovery: {
            state: "blocked",
            snapshot_id: prepared.snapshotId,
            restore_token: prepared.restoreToken,
            reason: "target_identity_unverified",
          },
        },
      );
    }

    try {
      await recovery.captureBaseline(prepared);
    } catch (error) {
      throw new NormalizedError(
        "OFFICEJS_ERROR",
        "The write succeeded but baseline capture failed",
        {
          details: { phase: "baseline", cause: recoveryFailureDetails(error) },
          mutationOutcome: "applied",
          recovery: {
            state: "blocked",
            snapshot_id: prepared.snapshotId,
            restore_token: prepared.restoreToken,
            reason: "baseline_unverified",
          },
        },
      );
    }
    const response = validatedWriteResult({
      success: true,
      workbook: result.workbook,
      sheet: result.sheet,
      sheet_id: result.sheetId,
      scope: "range",
      affected_range: result.address,
      summary: setRangeSummary(result, input.format !== undefined),
      restore_supported: true,
      restore_token: prepared.restoreToken,
      undo_tool: "restore_operation",
      after: {
        address: result.after.address,
        row_count: result.after.rowCount,
        column_count: result.after.columnCount,
        values: result.after.values,
      },
    });
    assertValid("set_range result", validateSchema("set_range_result", response));
    return {
      result: response,
      mutation: { outcome: "applied", recovery: readyRecovery(prepared) },
    };
  };
}

async function executeSetRangeWithoutRecovery(
  adapter: WorkbookAdapter,
  input: SetRangeInput,
  limitation: UnsupportedSnapshotStateError,
): Promise<Awaited<ReturnType<CommandHandler>>> {
  let result: Awaited<ReturnType<WorkbookAdapter["setRange"]>>;
  try {
    result = await adapter.setRange(input);
  } catch (error) {
    throw new NormalizedError("OFFICEJS_ERROR", "The confirmed write failed without recovery", {
      details: describe(error),
      mutationOutcome: "unknown",
      recovery: { state: "unavailable", reason: limitation.reason },
    });
  }
  const response = validatedWriteResult({
    success: true,
    workbook: result.workbook,
    sheet: result.sheet,
    sheet_id: result.sheetId,
    scope: "range",
    affected_range: result.address,
    summary: `${setRangeSummary(result, input.format !== undefined)}; rollback unavailable: ${limitation.message}`,
    restore_supported: false,
    after: {
      address: result.after.address,
      row_count: result.after.rowCount,
      column_count: result.after.columnCount,
      values: result.after.values,
    },
  });
  assertValid("set_range result", validateSchema("set_range_result", response));
  return {
    result: response,
    mutation: {
      outcome: "applied",
      recovery: { state: "unavailable", reason: limitation.reason },
    },
  };
}

function previewSetRangeSummary(
  sheet: string,
  address: string,
  cellCount: number,
  limitation?: UnsupportedSnapshotStateError,
): string {
  const base = `Overwrite ${cellCount} cells in ${sheet}!${address}`;
  return limitation === undefined ? base : `${base}; rollback unavailable: ${limitation.message}`;
}

function recoveryFailureDetails(error: unknown): unknown {
  return isUnsupportedSnapshotState(error)
    ? { reason: error.reason, message: error.message, observed: error.details }
    : describe(error);
}

function snapshotValidationFailure(error: unknown): NormalizedError {
  if (error instanceof ExcelAdapterInputError || error instanceof A1AddressError) {
    return notApplied("INVALID_ARGUMENTS", error.message);
  }
  if (error instanceof ExcelAdapterCapabilityError) {
    return notApplied(error.code, error.message);
  }
  return new NormalizedError("OFFICEJS_ERROR", "Recovery snapshot validation failed", {
    details: describe(error),
    mutationOutcome: "not_applied",
    recovery: { state: "unavailable", reason: "snapshot_validation_failed" },
  });
}

function isUnsupportedSnapshotState(error: unknown): error is UnsupportedSnapshotStateError {
  return (
    error instanceof Error &&
    (error as Error & { code?: unknown }).code === "SNAPSHOT_STATE_UNSUPPORTED" &&
    (error as Error & { reason?: unknown }).reason !== undefined
  );
}

/** Routes each object type through its isolated capability adapter. */
export function createModifyObjectHandler(adapters: ObjectAdapters): CommandHandler {
  return async ({ args, operationId, session }) => {
    const objectType = modifyObjectType(args.object_type);
    const action = modifyObjectAction(args.action);
    const sheet = requiredString(args.sheet, "sheet");
    const input = modifyObjectInput(args, objectType, action, sheet);

    if (action === "delete") {
      const name = requiredString(input.name, "name");
      if (args.force !== true) {
        return {
          result: {
            requires_confirmation: true,
            session,
            scope: "object",
            sheet,
            affected_object: name,
            summary: `Delete ${objectType.replaceAll("_", " ")} '${name}' on '${sheet}'`,
            restore_supported: false,
          },
        };
      }
    }
    const mutation = action !== "list" && action !== "inspect";
    if (mutation && !operationId) {
      throw notApplied("INVALID_ARGUMENTS", "modify_object execution requires an operation id");
    }

    try {
      const result = await objectAdapterFor(adapters, objectType).execute(input);
      validateObjectAdapterResult(result, input);
      const details = result.details ?? {};
      if (!mutation) {
        return {
          result: {
            ...details,
            workbook: result.workbook,
            sheet: result.sheet,
            sheet_id: result.sheetId,
            object_type: result.objectType,
            action: result.action,
          },
        };
      }
      const affectedObject = requiredString(result.affectedObject, "affected object");
      const response = validatedWriteResult({
        ...details,
        success: true,
        action: result.action,
        object_type: result.objectType,
        workbook: result.workbook,
        sheet: result.sheet,
        sheet_id: result.sheetId,
        scope: "object",
        affected_object: affectedObject,
        summary:
          result.summary ??
          `${objectActionPastTense(result.action)} ${result.objectType.replaceAll("_", " ")} '${affectedObject}' on '${result.sheet}'`,
        restore_supported: false,
      });
      return {
        result: response,
        mutation: {
          outcome: "applied" as const,
          recovery: { state: "unavailable" as const, reason: "recovery_not_supported" },
        },
      };
    } catch (error) {
      if (
        hasErrorCode(error, "SHEET_NOT_FOUND") ||
        hasErrorCode(error, "OBJECT_NOT_FOUND") ||
        hasErrorCode(error, "INVALID_ARGUMENTS") ||
        hasErrorCode(error, "API_NOT_SUPPORTED")
      ) {
        throw notApplied(error.code, error.message);
      }
      throw error;
    }
  };
}

function modifyObjectType(value: unknown): ModifyObjectType {
  if (
    value === "table" ||
    value === "chart" ||
    value === "pivot_table" ||
    value === "named_range" ||
    value === "conditional_format" ||
    value === "data_validation"
  ) {
    return value;
  }
  throw notApplied("INVALID_ARGUMENTS", "modify_object object_type is not supported");
}

function modifyObjectAction(value: unknown): ModifyObjectAction {
  if (
    value === "list" ||
    value === "create" ||
    value === "update" ||
    value === "delete" ||
    value === "inspect" ||
    value === "refresh"
  ) {
    return value;
  }
  throw notApplied("INVALID_ARGUMENTS", "modify_object action is not supported");
}

function modifyObjectInput(
  args: Readonly<Record<string, unknown>>,
  objectType: ModifyObjectType,
  action: ModifyObjectAction,
  sheet: string,
): ModifyObjectInput {
  return {
    objectType,
    action,
    sheet,
    ...optionalStringArgument(args.name, "name", "name"),
    ...optionalStringArgument(args.source_range, "source_range", "sourceRange"),
    ...optionalStringArgument(args.range, "range", "range"),
    ...optionalStringArgument(args.chart_type, "chart_type", "chartType"),
    ...optionalStringArgument(args.title, "title", "title", true),
    ...optionalNumberArgument(args.left, "left", "left", 0, false),
    ...optionalNumberArgument(args.top, "top", "top", 0, false),
    ...optionalNumberArgument(args.width, "width", "width", 0, true),
    ...optionalNumberArgument(args.height, "height", "height", 0, true),
    ...(args.has_headers === undefined
      ? {}
      : { hasHeaders: optionalBoolean(args.has_headers, "has_headers") }),
    ...optionalStringArgument(args.formula, "formula", "formula", true),
    ...(args.rule === undefined ? {} : { rule: objectArgument(args.rule, "rule") }),
    ...(args.format === undefined ? {} : { format: objectArgument(args.format, "format") }),
  };
}

function optionalStringArgument(
  value: unknown,
  name: string,
  output: string,
  allowEmpty = false,
): Record<string, string> {
  if (value === undefined) return {};
  if (typeof value !== "string" || (!allowEmpty && value.length === 0)) {
    throw notApplied(
      "INVALID_ARGUMENTS",
      `${name} must be ${allowEmpty ? "a string" : "non-empty"}`,
    );
  }
  return { [output]: value };
}

function optionalNumberArgument(
  value: unknown,
  name: string,
  output: string,
  minimum: number,
  exclusive: boolean,
): Record<string, number> {
  if (value === undefined) return {};
  if (
    typeof value !== "number" ||
    !Number.isFinite(value) ||
    (exclusive ? value <= minimum : value < minimum)
  ) {
    throw notApplied(
      "INVALID_ARGUMENTS",
      `${name} must be a finite number ${exclusive ? "greater than" : "at least"} ${minimum}`,
    );
  }
  return { [output]: value };
}

function validateObjectAdapterResult(result: ObjectAdapterResult, input: ModifyObjectInput): void {
  requiredString(result.workbook, "workbook");
  requiredString(result.sheet, "sheet");
  requiredString(result.sheetId, "sheet id");
  if (result.objectType !== input.objectType || result.action !== input.action) {
    throw new Error("Object adapter returned a result for a different capability");
  }
  if (result.details !== undefined) objectArgument(result.details, "object adapter details");
}

function objectActionPastTense(action: ModifyObjectAction): string {
  switch (action) {
    case "create":
      return "Created";
    case "update":
      return "Updated";
    case "delete":
      return "Deleted";
    case "refresh":
      return "Refreshed";
    case "list":
      return "Listed";
    case "inspect":
      return "Inspected";
  }
}

function setRangeSummary(
  result: Awaited<ReturnType<WorkbookAdapter["setRange"]>>,
  formatted: boolean,
): string {
  const changes: string[] = [];
  if (result.valueCells > 0) changes.push(`${result.valueCells} value cells`);
  if (result.formulaCells > 0) changes.push(`${result.formulaCells} formula cells`);
  if (result.numberFormatCells > 0) {
    changes.push(`${result.numberFormatCells} number-format cells`);
  }
  if (formatted) changes.push("formatting");
  return `Updated ${result.address}: ${changes.join(", ")}`;
}

export function createModifySheetHandler(adapter: SheetAdapter): CommandHandler {
  return async ({ args, operationId, session }) => {
    const action = modifySheetAction(args.action);
    const name = requiredString(args.name, "name");
    if (action === "delete" && args.force !== true) {
      return {
        result: {
          requires_confirmation: true,
          session,
          scope: "sheet",
          sheet: name,
          affected_object: name,
          summary: `Delete sheet '${name}'`,
          restore_supported: false,
        },
      };
    }
    if (!operationId) {
      throw notApplied("INVALID_ARGUMENTS", "modify_sheet execution requires an operation id");
    }

    try {
      switch (action) {
        case "create": {
          const result = await adapter.create({
            name,
            activate: optionalBoolean(args.activate, "activate") ?? true,
          });
          return appliedSheetResult({
            success: true,
            action,
            workbook: result.workbook,
            sheet: result.sheet,
            sheet_id: result.sheetId,
            active_sheet: result.activeSheet,
            created: true,
            summary: `Created sheet '${result.sheet}'`,
          });
        }
        case "rename": {
          const newName = requiredString(args.new_name, "new_name");
          const result = await adapter.rename({ name, newName });
          return appliedSheetResult({
            success: true,
            action,
            workbook: result.workbook,
            sheet: result.sheet,
            sheet_id: result.sheetId,
            active_sheet: result.activeSheet,
            previous_sheet: result.previousSheet,
            changed: result.renamed,
            summary: result.renamed
              ? `Renamed sheet '${result.previousSheet}' to '${result.sheet}'`
              : `Sheet '${result.sheet}' already has the requested name`,
          });
        }
        case "delete": {
          const result = await adapter.delete(name);
          return appliedSheetResult({
            success: true,
            action,
            workbook: result.workbook,
            sheet: result.sheet,
            sheet_id: result.sheetId,
            active_sheet: result.activeSheet,
            deleted: true,
            remaining_sheets: result.remainingSheets,
            summary: `Deleted sheet '${result.sheet}'`,
          });
        }
        case "activate": {
          const result = await adapter.activate(name);
          return appliedSheetResult({
            success: true,
            action,
            workbook: result.workbook,
            sheet: result.sheet,
            sheet_id: result.sheetId,
            active_sheet: result.activeSheet,
            previous_sheet: result.previousSheet,
            used_range:
              result.usedRange === null
                ? null
                : {
                    address: result.usedRange.address,
                    row_count: result.usedRange.rowCount,
                    column_count: result.usedRange.columnCount,
                  },
            summary: `Activated sheet '${result.sheet}'`,
          });
        }
        case "hide":
        case "unhide": {
          const result = await adapter.setVisibility({ name, visible: action === "unhide" });
          return appliedSheetResult({
            success: true,
            action,
            workbook: result.workbook,
            sheet: result.sheet,
            sheet_id: result.sheetId,
            active_sheet: result.activeSheet,
            previous_visibility: result.previousVisibility,
            visibility: result.visibility,
            changed: result.changed,
            summary: result.changed
              ? `${action === "hide" ? "Hid" : "Unhid"} sheet '${result.sheet}'`
              : `Sheet '${result.sheet}' is already ${result.visibility.toLowerCase()}`,
          });
        }
      }
    } catch (error) {
      if (error instanceof ExcelSheetNotFoundError) {
        throw notApplied(error.code, error.message);
      }
      if (error instanceof ExcelAdapterInputError) {
        throw notApplied(error.code, error.message);
      }
      throw error;
    }
  };
}

function appliedSheetResult(
  result: Record<string, unknown> & { readonly sheet: string; readonly summary: string },
) {
  const response = validatedWriteResult({
    ...result,
    scope: "sheet",
    affected_object: result.sheet,
    restore_supported: false,
  });
  return {
    result: response,
    mutation: {
      outcome: "applied" as const,
      recovery: { state: "unavailable" as const, reason: "recovery_not_supported" },
    },
  };
}

function modifySheetAction(
  value: unknown,
): "create" | "rename" | "delete" | "activate" | "hide" | "unhide" {
  if (
    value === "create" ||
    value === "rename" ||
    value === "delete" ||
    value === "activate" ||
    value === "hide" ||
    value === "unhide"
  ) {
    return value;
  }
  throw notApplied("INVALID_ARGUMENTS", "modify_sheet action is not supported");
}

function optionalBoolean(value: unknown, name: string): boolean | undefined {
  if (value === undefined) return undefined;
  if (typeof value !== "boolean") {
    throw notApplied("INVALID_ARGUMENTS", `${name} must be a boolean`);
  }
  return value;
}

export function createDeleteRowsHandler(adapter: StructureAdapter): CommandHandler {
  const modifyStructure = createModifyStructureHandler(adapter);
  return (context) =>
    modifyStructure({
      ...context,
      args: { ...context.args, action: "delete_rows" },
    });
}

export function createSetDataValidationHandler(
  adapter: Pick<OfficeDataValidationObjectAdapter, "setList">,
): CommandHandler {
  return async ({ args, operationId }) => {
    if (!operationId) {
      throw notApplied("INVALID_ARGUMENTS", "set_data_validation requires an operation id");
    }
    const input = {
      sheet: requiredString(args.sheet, "sheet"),
      range: requiredString(args.range, "range"),
      options: args.options,
      allowBlank: optionalBoolean(args.allow_blank, "allow_blank") ?? true,
      replace: optionalBoolean(args.replace, "replace") ?? false,
    };
    try {
      const updated = await adapter.setList(input);
      return {
        result: validatedWriteResult({
          success: true,
          workbook: updated.workbook,
          sheet: updated.sheet,
          sheet_id: updated.sheetId,
          scope: "range",
          affected_range: updated.address,
          summary: `Set list validation on '${updated.address}'`,
          restore_supported: false,
        }),
        mutation: {
          outcome: "applied",
          recovery: { state: "unavailable", reason: "recovery_not_supported" },
        },
      };
    } catch (error) {
      if (
        error instanceof ExcelSheetNotFoundError ||
        error instanceof ExcelAdapterInputError ||
        error instanceof ExcelAdapterCapabilityError
      ) {
        throw notApplied(error.code, error.message);
      }
      throw error;
    }
  };
}

export function createModifyStructureHandler(adapter: StructureAdapter): CommandHandler {
  return async ({ args, operationId, session }) => {
    const action = modifyStructureAction(args.action);
    const sheet = requiredString(args.sheet, "sheet");
    const isRowAction = action.endsWith("_rows");
    const isAutofit = action === "autofit_rows" || action === "autofit_columns";
    const isRangeAction =
      isAutofit || action === "freeze_panes" || action === "merge" || action === "unmerge";
    const isDelete = action === "delete_rows" || action === "delete_columns";

    let input: RowStructureInput | ColumnStructureInput | RangeStructureInput | SheetStructureInput;
    let affectedRange: string;
    try {
      if (isRangeAction) {
        const rangeInput: RangeStructureInput = {
          sheet,
          range: requiredString(args.range, "range"),
        };
        const prepared =
          action === "freeze_panes" ? prepareFreezePanes(rangeInput) : prepareRange(rangeInput);
        input = prepared;
        affectedRange = prepared.range;
      } else if (action === "unfreeze_panes") {
        input = { sheet };
        affectedRange = "A1";
      } else if (isRowAction || action === "set_row_height") {
        const rowInput: RowStructureInput = {
          sheet,
          row: positiveIntegerArgument(args.row, "row"),
          count: positiveIntegerArgument(args.count, "count"),
        };
        const prepared = prepareRows(rowInput);
        input = prepared;
        affectedRange = prepared.address;
      } else {
        const columnInput: ColumnStructureInput = {
          sheet,
          column: requiredString(args.column, "column"),
          count: positiveIntegerArgument(args.count, "count"),
        };
        const prepared = prepareColumns(columnInput);
        input = prepared;
        affectedRange = prepared.address;
      }
    } catch (error) {
      if (error instanceof A1AddressError) {
        throw notApplied("RANGE_INVALID", error.message);
      }
      if (error instanceof ExcelAdapterInputError) {
        throw notApplied("INVALID_ARGUMENTS", error.message);
      }
      throw error;
    }

    if (isDelete && args.force !== true) {
      return {
        result: {
          requires_confirmation: true,
          session,
          scope: "range",
          sheet,
          affected_range: affectedRange,
          summary: `${action === "delete_rows" ? "Delete rows" : "Delete columns"} ${affectedRange} on '${sheet}'`,
          restore_supported: false,
        },
      };
    }
    if (!operationId) {
      throw notApplied("INVALID_ARGUMENTS", "modify_structure execution requires an operation id");
    }

    try {
      if (isAutofit) {
        const rangeInput = input as RangeStructureInput;
        const result =
          action === "autofit_rows"
            ? await adapter.autofitRows(rangeInput)
            : await adapter.autofitColumns(rangeInput);
        return appliedStructureResult(action, result, {
          axis: action === "autofit_rows" ? "rows" : "columns",
        });
      }
      if (action === "freeze_panes") {
        const result = await adapter.freezePanes(input as RangeStructureInput);
        return appliedStructureResult(action, result, {
          first_unfrozen_cell: result.address,
        });
      }
      if (action === "unfreeze_panes") {
        const result = await adapter.unfreezePanes(input as SheetStructureInput);
        return appliedStructureResult(action, result, {
          first_unfrozen_cell: result.address,
        });
      }
      if (action === "merge" || action === "unmerge") {
        const rangeInput = input as RangeStructureInput;
        const result =
          action === "merge"
            ? await adapter.mergeRange(rangeInput)
            : await adapter.unmergeRange(rangeInput);
        return appliedStructureResult(action, result, { merged: action === "merge" });
      }
      if (isRowAction || action === "set_row_height") {
        const rowInput = input as RowStructureInput;
        const result =
          action === "set_row_height"
            ? await adapter.setRowHeight(rowInput, nonNegativeNumberArgument(args.height, "height"))
            : action === "insert_rows"
              ? await adapter.insertRows(rowInput)
              : action === "delete_rows"
                ? await adapter.deleteRows(rowInput)
                : await adapter.setRowsHidden(rowInput, action === "hide_rows");
        return appliedStructureResult(action, result, {
          row: result.row,
          count: result.count,
          ...(action === "hide_rows" || action === "unhide_rows"
            ? { hidden: action === "hide_rows" }
            : {}),
          ...(action === "set_row_height" ? { height: args.height } : {}),
        });
      }

      const columnInput = input as ColumnStructureInput;
      const result =
        action === "set_column_width"
          ? await adapter.setColumnWidth(
              columnInput,
              nonNegativeNumberArgument(args.width, "width"),
            )
          : action === "insert_columns"
            ? await adapter.insertColumns(columnInput)
            : action === "delete_columns"
              ? await adapter.deleteColumns(columnInput)
              : await adapter.setColumnsHidden(columnInput, action === "hide_columns");
      return appliedStructureResult(action, result, {
        column: result.column,
        count: result.count,
        ...(action === "hide_columns" || action === "unhide_columns"
          ? { hidden: action === "hide_columns" }
          : {}),
        ...(action === "set_column_width" ? { width: args.width } : {}),
      });
    } catch (error) {
      if (error instanceof ExcelSheetNotFoundError) {
        throw notApplied(error.code, error.message);
      }
      if (error instanceof A1AddressError) {
        throw notApplied("RANGE_INVALID", error.message);
      }
      if (error instanceof ExcelAdapterInputError) {
        throw notApplied("INVALID_ARGUMENTS", error.message);
      }
      if (error instanceof ExcelAdapterCapabilityError) {
        throw notApplied(error.code, error.message);
      }
      throw error;
    }
  };
}

type ImplementedStructureAction =
  | "insert_rows"
  | "delete_rows"
  | "hide_rows"
  | "unhide_rows"
  | "set_row_height"
  | "insert_columns"
  | "delete_columns"
  | "hide_columns"
  | "unhide_columns"
  | "set_column_width"
  | "autofit_rows"
  | "autofit_columns"
  | "freeze_panes"
  | "unfreeze_panes"
  | "merge"
  | "unmerge";

function modifyStructureAction(value: unknown): ImplementedStructureAction {
  if (
    value === "insert_rows" ||
    value === "delete_rows" ||
    value === "hide_rows" ||
    value === "unhide_rows" ||
    value === "set_row_height" ||
    value === "insert_columns" ||
    value === "delete_columns" ||
    value === "hide_columns" ||
    value === "unhide_columns" ||
    value === "set_column_width" ||
    value === "autofit_rows" ||
    value === "autofit_columns" ||
    value === "freeze_panes" ||
    value === "unfreeze_panes" ||
    value === "merge" ||
    value === "unmerge"
  ) {
    return value;
  }
  throw notApplied("INVALID_ARGUMENTS", "modify_structure action is not supported");
}

function appliedStructureResult(
  action: ImplementedStructureAction,
  result: {
    readonly workbook: string;
    readonly sheet: string;
    readonly sheetId: string;
    readonly address: string;
  },
  details: Record<string, unknown>,
) {
  const response = validatedWriteResult({
    success: true,
    action,
    workbook: result.workbook,
    sheet: result.sheet,
    sheet_id: result.sheetId,
    scope: "range",
    affected_range: result.address,
    ...details,
    summary: `${structureActionPastTense(action)} ${result.address} on '${result.sheet}'`,
    restore_supported: false,
  });
  return {
    result: response,
    mutation: {
      outcome: "applied" as const,
      recovery: { state: "unavailable" as const, reason: "recovery_not_supported" },
    },
  };
}

function structureActionPastTense(action: ImplementedStructureAction): string {
  switch (action) {
    case "insert_rows":
      return "Inserted rows";
    case "delete_rows":
      return "Deleted rows";
    case "hide_rows":
      return "Hid rows";
    case "unhide_rows":
      return "Unhid rows";
    case "set_row_height":
      return "Set row height for";
    case "insert_columns":
      return "Inserted columns";
    case "delete_columns":
      return "Deleted columns";
    case "hide_columns":
      return "Hid columns";
    case "unhide_columns":
      return "Unhid columns";
    case "set_column_width":
      return "Set column width for";
    case "autofit_rows":
      return "Autofitted rows in";
    case "autofit_columns":
      return "Autofitted columns in";
    case "freeze_panes":
      return "Froze panes at";
    case "unfreeze_panes":
      return "Unfroze panes at";
    case "merge":
      return "Merged";
    case "unmerge":
      return "Unmerged";
  }
}

function positiveIntegerArgument(value: unknown, name: string): number {
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1) {
    throw notApplied("INVALID_ARGUMENTS", `${name} must be a positive integer`);
  }
  return value;
}

function nonNegativeNumberArgument(value: unknown, name: string): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value < 0) {
    throw notApplied("INVALID_ARGUMENTS", `${name} must be a non-negative finite number`);
  }
  return value;
}

export function createRecalculateHandler(adapter: WorkbookAdapter): CommandHandler {
  return async ({ args, operationId }) => {
    if (!operationId) {
      throw notApplied("INVALID_ARGUMENTS", "recalculate requires an operation id");
    }
    const input: RecalculateInput = { mode: requestedRecalculateMode(args.mode) };
    let result: Awaited<ReturnType<WorkbookAdapter["recalculate"]>>;
    try {
      result = await adapter.recalculate(input);
    } catch (error) {
      if (error instanceof ExcelAdapterInputError) {
        throw notApplied("INVALID_ARGUMENTS", error.message);
      }
      if (error instanceof ExcelAdapterCapabilityError) {
        throw notApplied(error.code, error.message);
      }
      throw error;
    }
    const response = validatedWriteResult({
      success: true,
      workbook: result.workbook,
      scope: "workbook",
      mode: result.mode,
      sheet_count: result.sheetCount,
      summary:
        result.mode === "full"
          ? `Fully recalculated ${result.workbook} across ${result.sheetCount} sheets`
          : `Recalculated ${result.workbook} across ${result.sheetCount} sheets`,
      restore_supported: false,
    });
    assertValid("recalculate result", validateSchema("recalculate_result", response));
    return {
      result: response,
      mutation: {
        outcome: "applied",
        recovery: { state: "unavailable", reason: "recovery_not_supported" },
      },
    };
  };
}

/**
 * Integration-only copy handler used by the real Excel for Mac suite.
 *
 * Production must not register this handler until copy-specific snapshot and
 * restore support is complete. Keeping the handler factory here lets the Mac
 * suite exercise the real dispatcher/relay boundary without publishing an
 * unsafe mutation in the normal taskpane build.
 */
export function createCopyRangeIntegrationHandler(adapter: WorkbookAdapter): CommandHandler {
  return async ({ args, operationId }) => {
    if (!operationId) {
      throw notApplied("INVALID_ARGUMENTS", "copy_range requires an operation id");
    }
    const source = objectArgument(args.source, "source");
    const destination = objectArgument(args.destination, "destination");
    const input: CopyRangeInput = {
      source: {
        sheet: requiredString(source.sheet, "source.sheet"),
        range: requiredString(source.range, "source.range"),
      },
      destination: {
        sheet: requiredString(destination.sheet, "destination.sheet"),
        range: requiredString(destination.range, "destination.range"),
      },
      mode: requestedCopyRangeMode(args.mode),
    };

    let result: Awaited<ReturnType<WorkbookAdapter["copyRange"]>>;
    try {
      result = await adapter.copyRange(input);
    } catch (error) {
      if (error instanceof ExcelAdapterInputError || error instanceof A1AddressError) {
        throw notApplied("INVALID_ARGUMENTS", error.message);
      }
      if (error instanceof ExcelAdapterCapabilityError) {
        throw notApplied(error.code, error.message);
      }
      throw error;
    }

    const response = validatedWriteResult({
      success: true,
      workbook: result.workbook,
      scope: "range",
      sheet: result.destination.sheet,
      affected_range: result.destination.address,
      mode: result.mode,
      source: {
        sheet: result.source.sheet,
        sheet_id: result.source.sheetId,
        address: result.source.address,
      },
      destination: {
        sheet: result.destination.sheet,
        sheet_id: result.destination.sheetId,
        address: result.destination.address,
        row_count: result.destination.rowCount,
        column_count: result.destination.columnCount,
        values: result.destination.values,
      },
      summary: `Copied ${result.source.sheet}!${result.source.address} to ${result.destination.sheet}!${result.destination.address}`,
      restore_supported: false,
    });
    return {
      result: response,
      mutation: {
        outcome: "applied",
        recovery: { state: "unavailable", reason: "recovery_not_supported" },
      },
    };
  };
}

export function createRestoreOperationHandler(restorer: SetRangeRestorer): CommandHandler {
  return async ({ args, operationId, session, requestId, nonce, deliveryId, connectionId }) => {
    if (!operationId || !connectionId) {
      throw notApplied(
        "INVALID_ARGUMENTS",
        "restore_operation requires operation and transport connection ids",
      );
    }
    const restoreToken = requiredString(args.restore_token, "restore_token");
    try {
      const result = await restorer.restore({
        id: requestId,
        session,
        nonce,
        deliveryId,
        operationId,
        connectionId,
        restoreToken,
      });
      const response = validatedWriteResult({
        success: true,
        restored: true,
        snapshot_id: result.snapshotId,
        sheet_id: result.sheetId,
        scope: "range",
        affected_range: result.address,
        summary: `Restored ${result.address} on sheet ${result.sheetId}`,
        restore_supported: false,
        ...(result.cleanupPending === true ? { cleanup_pending: true } : {}),
      });
      return {
        result: response,
        mutation: {
          outcome: "applied",
          recovery: { state: "restored", snapshot_id: result.snapshotId },
        },
      };
    } catch (error) {
      if (error instanceof RestoreConflictError) {
        throw new NormalizedError(error.code, error.message, { mutationOutcome: "not_applied" });
      }
      if (error instanceof NormalizedError) throw error;
      if (
        hasErrorCode(error, "RESTORE_NOT_READY") ||
        hasErrorCode(error, "RESTORE_KEY_UNAVAILABLE")
      ) {
        throw new NormalizedError(error.code, describe(error), { mutationOutcome: "not_applied" });
      }
      throw error;
    }
  };
}

function validatedWriteResult<T extends Record<string, unknown>>(result: T): T {
  assertValid("write result safety", validateSchema("write_result_safety", result));
  return result;
}

function requiredString(value: unknown, name: string): string {
  if (typeof value !== "string" || value.length === 0) {
    throw notApplied("INVALID_ARGUMENTS", `${name} must be a non-empty string`);
  }
  return value;
}

function objectArgument(value: unknown, name: string): Record<string, unknown> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    throw notApplied("INVALID_ARGUMENTS", `${name} must be an object`);
  }
  return value as Record<string, unknown>;
}

function requestedCopyRangeMode(value: unknown): NonNullable<CopyRangeInput["mode"]> {
  if (value === undefined || value === "all") return "all";
  if (value === "values" || value === "formulas" || value === "formats") return value;
  throw notApplied("INVALID_ARGUMENTS", "mode must be all, values, formulas, or formats");
}

function requestedRecalculateMode(value: unknown): "workbook" | "full" {
  if (value === undefined || value === "workbook") return "workbook";
  if (value === "full") return value;
  throw notApplied("INVALID_ARGUMENTS", "mode must be workbook or full");
}

function findScope(value: unknown): FindScope {
  if (value === undefined || value === "workbook") return "workbook";
  if (value === "sheet") return value;
  throw new NormalizedError("INVALID_ARGUMENTS", "scope must be workbook or sheet");
}

function findType(value: unknown): FindType {
  if (
    value === "value" ||
    value === "formula" ||
    value === "sheet" ||
    value === "named_range" ||
    value === "table" ||
    value === "chart" ||
    value === "format" ||
    value === "error"
  ) {
    return value;
  }
  throw new NormalizedError("INVALID_ARGUMENTS", "type is not a supported find type");
}

const defaultRangeIncludes: readonly RangeInclude[] = ["values", "formulas"];
const rangeIncludeValues = new Set<RangeInclude>([
  "values",
  "formulas",
  "number_formats",
  "formatting",
]);

function rangeIncludes(value: unknown): readonly RangeInclude[] {
  if (value === undefined) return defaultRangeIncludes;
  if (!Array.isArray(value) || value.length === 0) {
    throw new NormalizedError("INVALID_ARGUMENTS", "include must be a non-empty array");
  }
  const result: RangeInclude[] = [];
  for (const entry of value) {
    if (typeof entry !== "string" || !rangeIncludeValues.has(entry as RangeInclude)) {
      throw new NormalizedError("INVALID_ARGUMENTS", "include contains an unknown category");
    }
    if (result.includes(entry as RangeInclude)) {
      throw new NormalizedError("INVALID_ARGUMENTS", "include categories must be unique");
    }
    result.push(entry as RangeInclude);
  }
  return result;
}

function notApplied(code: string, message: string): NormalizedError {
  return new NormalizedError(code, message, { mutationOutcome: "not_applied" });
}

function readyRecovery(prepared: Awaited<ReturnType<SetRangeRecovery["prepare"]>>): {
  readonly state: "ready";
  readonly snapshot_id: string;
  readonly restore_token: string;
} {
  return {
    state: "ready",
    snapshot_id: prepared.snapshotId,
    restore_token: prepared.restoreToken,
  };
}

function hasErrorCode<T extends string>(error: unknown, code: T): error is Error & { code: T } {
  return error instanceof Error && (error as Error & { code?: unknown }).code === code;
}

function describe(error: unknown): string {
  return error instanceof Error ? `${error.name}: ${error.message}` : "non-error value thrown";
}

async function readOutcome(result: Promise<unknown>): Promise<{ readonly result: unknown }> {
  try {
    return { result: await result };
  } catch (error) {
    if (hasErrorCode(error, "SHEET_NOT_FOUND")) {
      throw new NormalizedError(error.code, error.message);
    }
    if (error instanceof ExcelAdapterInputError || error instanceof A1AddressError) {
      throw new NormalizedError("INVALID_ARGUMENTS", error.message);
    }
    if (error instanceof ExcelAdapterCapabilityError) {
      throw new NormalizedError(error.code, error.message);
    }
    throw error;
  }
}

function serializeFormulaDependency(
  dependency: Awaited<ReturnType<WorkbookAdapter["inspectFormula"]>>["precedents"],
): unknown {
  if (dependency.status !== "unsupported") return dependency;
  return {
    status: dependency.status,
    scope: dependency.scope,
    limitation: {
      code: dependency.limitation.code,
      message: dependency.limitation.message,
      requirement_set: dependency.limitation.requirementSet,
    },
  };
}
