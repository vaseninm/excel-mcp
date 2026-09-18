import { type CommandHandler, NormalizedError } from "../bridge/dispatcher";
import {
  executeRestrictedOfficeJs,
  OfficeJsScriptExecutionError,
  type RestrictedOfficeJsExecutionResult,
} from "./officejs-script-executor";
import { OfficeJsScriptError, parseOfficeJsScript } from "./officejs-script-interpreter";

export const RELAY_PENDING_CONFIRMATION_TOKEN = "relay-pending";

type RestrictedOfficeJsExecutor = (source: string) => Promise<RestrictedOfficeJsExecutionResult>;

/**
 * Builds the non-executing half of execute_officejs. The relay adds the exact
 * code hash and its connection-bound confirmation token after this preview has
 * passed the protocol boundary.
 */
export function createOfficeJsScriptPreviewHandler(): CommandHandler {
  return async ({ args, session }) => {
    const code = requiredCode(args.code);
    if (args.force === true) {
      throw new NormalizedError(
        "DESTRUCTIVE_CONFIRMATION_REQUIRED",
        "Confirmed Office.js execution is not enabled until the relay validates its token",
        { mutationOutcome: "not_applied" },
      );
    }

    try {
      parseOfficeJsScript(code);
    } catch (error) {
      if (error instanceof OfficeJsScriptError) {
        throw new NormalizedError(error.code, error.message, {
          ...(error.offset === undefined ? {} : { details: { offset: error.offset } }),
          mutationOutcome: "not_applied",
        });
      }
      throw error;
    }

    const codeHash = await exactCodeHash(code);

    return {
      result: {
        requires_confirmation: true,
        session,
        scope: "workbook",
        summary: "Confirm the exact restricted Office.js script for this workbook",
        restore_supported: false,
        effects: "unknown",
        code_hash: codeHash,
        confirmation_token: RELAY_PENDING_CONFIRMATION_TOKEN,
      },
    };
  };
}

/**
 * Builds both halves of execute_officejs. The relay is the authority that
 * validates and binds confirmation_token; this boundary still fails closed on
 * missing confirmation fields and always executes through the restricted
 * interpreter.
 */
export function createOfficeJsScriptHandler(
  execute: RestrictedOfficeJsExecutor = executeRestrictedOfficeJs,
): CommandHandler {
  const preview = createOfficeJsScriptPreviewHandler();
  return async (context) => {
    if (context.args.force !== true) return preview(context);

    const code = requiredCode(context.args.code);
    const operationId = context.args.operation_id;
    const confirmationToken = context.args.confirmation_token;
    if (
      typeof operationId !== "string" ||
      operationId.length === 0 ||
      operationId !== context.operationId ||
      typeof confirmationToken !== "string" ||
      confirmationToken.length === 0
    ) {
      throw new NormalizedError(
        "DESTRUCTIVE_CONFIRMATION_REQUIRED",
        "Confirmed execution requires the relay-bound token and operation id",
        { mutationOutcome: "not_applied" },
      );
    }

    try {
      const execution = await execute(code);
      return {
        result: {
          success: true,
          scope: "workbook",
          summary: "Executed the confirmed restricted Office.js script",
          restore_supported: false,
          script_result: execution.result,
          result_bytes: execution.result_bytes,
        },
        mutation: {
          outcome: "applied",
          recovery: { state: "unavailable", reason: "recovery_not_supported" },
        },
      };
    } catch (error) {
      if (error instanceof OfficeJsScriptExecutionError) {
        throw new NormalizedError(error.code, error.message, {
          details: {
            phase: error.phase,
            ...(error.offset === undefined ? {} : { offset: error.offset }),
            ...(error.officeCode === undefined ? {} : { office_code: error.officeCode }),
          },
          mutationOutcome: error.mutationOutcome,
          recovery: { state: "unavailable", reason: "recovery_not_supported" },
        });
      }
      throw error;
    }
  };
}

async function exactCodeHash(code: string): Promise<string> {
  if (!globalThis.crypto?.subtle) {
    throw new NormalizedError("OFFICEJS_ERROR", "Secure script hashing is unavailable", {
      mutationOutcome: "not_applied",
    });
  }
  const digest = await globalThis.crypto.subtle.digest("SHA-256", new TextEncoder().encode(code));
  return [...new Uint8Array(digest)].map((byte) => byte.toString(16).padStart(2, "0")).join("");
}

function requiredCode(value: unknown): string {
  if (typeof value !== "string" || value.length === 0) {
    throw new NormalizedError("INVALID_ARGUMENTS", "code must be a non-empty string", {
      mutationOutcome: "not_applied",
    });
  }
  return value;
}
