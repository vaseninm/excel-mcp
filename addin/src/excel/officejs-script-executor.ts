import { createOfficeJsScriptHost } from "./officejs-script-host";
import {
  executeParsedOfficeJsScript,
  OFFICEJS_SCRIPT_BUDGETS,
  OfficeJsScriptBudget,
  OfficeJsScriptError,
  type OfficeJsScriptErrorCode,
  parseOfficeJsScript,
} from "./officejs-script-interpreter";
import {
  type PlainScriptValue,
  type ScriptValue,
  scriptValueToPlain,
} from "./officejs-script-values";

type ExcelBatchRunner = <T>(batch: (context: Excel.RequestContext) => Promise<T>) => Promise<T>;

export type OfficeJsScriptExecutionPhase = "parse" | "execute" | "final_sync" | "serialize";
export type OfficeJsScriptMutationOutcome = "not_applied" | "unknown" | "applied";

export interface RestrictedOfficeJsExecutorOptions {
  readonly run?: ExcelBatchRunner;
  readonly resultByteLimit?: number;
  /** Test/trusted host injection only; command arguments cannot supply it. */
  readonly budget?: OfficeJsScriptBudget;
}

export interface RestrictedOfficeJsExecutionResult {
  readonly result: PlainScriptValue;
  readonly result_bytes: number;
}

export class OfficeJsScriptExecutionError extends OfficeJsScriptError {
  readonly phase: OfficeJsScriptExecutionPhase;
  readonly mutationOutcome: OfficeJsScriptMutationOutcome;
  readonly officeCode?: string;

  constructor(options: {
    readonly code: OfficeJsScriptErrorCode;
    readonly message: string;
    readonly phase: OfficeJsScriptExecutionPhase;
    readonly mutationOutcome: OfficeJsScriptMutationOutcome;
    readonly offset?: number;
    readonly officeCode?: string;
  }) {
    super(options.code, options.message, options.offset);
    this.name = "OfficeJsScriptExecutionError";
    this.phase = options.phase;
    this.mutationOutcome = options.mutationOutcome;
    this.officeCode = options.officeCode;
  }
}

export const DEFAULT_OFFICEJS_SCRIPT_RESULT_BYTE_LIMIT = 1024 * 1024;

export const OFFICEJS_SCRIPT_SYNC_PLAN = Object.freeze({
  parseBeforeExcelRun: true,
  scriptSync: "Only explicit await context.sync() calls invoke a mid-script sync",
  finalSync: "One final sync runs only after successful interpretation",
  errorSync: "No executor sync runs after an interpreter error",
});

/**
 * Runs a validated script in one trusted Excel.run boundary. This module is not
 * registered as a production command handler until the remaining security gates pass.
 */
export async function executeRestrictedOfficeJs(
  source: string,
  options: RestrictedOfficeJsExecutorOptions = {},
): Promise<RestrictedOfficeJsExecutionResult> {
  const requestedResultByteLimit = options.resultByteLimit ?? OFFICEJS_SCRIPT_BUDGETS.resultBytes;
  const resultByteLimit = Math.min(
    requestedResultByteLimit,
    DEFAULT_OFFICEJS_SCRIPT_RESULT_BYTE_LIMIT,
  );
  if (!Number.isSafeInteger(resultByteLimit) || resultByteLimit <= 0) {
    throw new TypeError("resultByteLimit must be a positive safe integer");
  }

  const budget = options.budget ?? new OfficeJsScriptBudget();
  let program: ReturnType<typeof parseOfficeJsScript>;
  try {
    program = parseOfficeJsScript(source);
    budget.check(program);
  } catch (error) {
    throw normalizeExecutionError(error, "parse", "not_applied");
  }

  const run: ExcelBatchRunner = options.run ?? ((batch) => Excel.run(batch));
  try {
    return await run(async (context) => {
      const host = createOfficeJsScriptHost(context);
      let scriptResult: ScriptValue;
      try {
        scriptResult = await executeParsedOfficeJsScript(program, { ...host, budget });
      } catch (error) {
        throw normalizeExecutionError(error, "execute", "unknown");
      }

      try {
        budget.check(program);
        await context.sync();
        budget.check(program);
      } catch (error) {
        throw normalizeExecutionError(error, "final_sync", "unknown");
      }

      try {
        return serializeScriptResult(scriptResult, resultByteLimit);
      } catch (error) {
        throw normalizeExecutionError(error, "serialize", "applied");
      }
    });
  } catch (error) {
    throw normalizeExecutionError(error, "execute", "unknown");
  }
}

function serializeScriptResult(
  value: ScriptValue,
  resultByteLimit: number,
): RestrictedOfficeJsExecutionResult {
  let plain: PlainScriptValue;
  try {
    plain = scriptValueToPlain(value) ?? null;
  } catch (error) {
    throw new OfficeJsScriptError(
      "OFFICEJS_POLICY_VIOLATION",
      error instanceof Error ? error.message : "Script result is not serializable",
    );
  }

  let encoded: string;
  try {
    encoded = JSON.stringify(plain);
  } catch {
    throw new OfficeJsScriptError(
      "OFFICEJS_POLICY_VIOLATION",
      "Script result is not serializable as plain JSON",
    );
  }
  const resultBytes = new TextEncoder().encode(encoded).byteLength;
  if (resultBytes > resultByteLimit) {
    throw new OfficeJsScriptError(
      "SCRIPT_BUDGET_EXCEEDED",
      `Script result requires ${resultBytes} bytes, exceeding the ${resultByteLimit}-byte limit`,
    );
  }
  return Object.freeze({ result: plain, result_bytes: resultBytes });
}

function normalizeExecutionError(
  error: unknown,
  phase: OfficeJsScriptExecutionPhase,
  mutationOutcome: OfficeJsScriptMutationOutcome,
): OfficeJsScriptExecutionError {
  if (error instanceof OfficeJsScriptExecutionError) return error;
  if (error instanceof OfficeJsScriptError) {
    return new OfficeJsScriptExecutionError({
      code: error.code,
      message: error.message,
      phase,
      mutationOutcome,
      offset: error.offset,
    });
  }
  const officeCode = safeOfficeCode(error);
  return new OfficeJsScriptExecutionError({
    code: "OFFICEJS_ERROR",
    message: safeErrorMessage(error),
    phase,
    mutationOutcome,
    officeCode,
  });
}

function safeOfficeCode(error: unknown): string | undefined {
  if (typeof error !== "object" || error === null) return undefined;
  const descriptor = Object.getOwnPropertyDescriptor(error, "code");
  return descriptor && "value" in descriptor && typeof descriptor.value === "string"
    ? descriptor.value
    : undefined;
}

function safeErrorMessage(error: unknown): string {
  if (typeof error !== "object" || error === null) return "Office.js script execution failed";
  const descriptor = Object.getOwnPropertyDescriptor(error, "message");
  if (
    descriptor &&
    "value" in descriptor &&
    typeof descriptor.value === "string" &&
    descriptor.value.length > 0
  )
    return descriptor.value;
  return "Office.js script execution failed";
}
