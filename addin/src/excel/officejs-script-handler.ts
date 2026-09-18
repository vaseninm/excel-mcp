import { type CommandHandler, NormalizedError } from "../bridge/dispatcher";
import { OfficeJsScriptError, parseOfficeJsScript } from "./officejs-script-interpreter";

export const RELAY_PENDING_CONFIRMATION_TOKEN = "relay-pending";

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
