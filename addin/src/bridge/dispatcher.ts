/**
 * Command dispatcher.
 *
 * Every command is validated against the shared protocol schema before any
 * Office.js call, handlers are looked up in an explicit table rather than by
 * name resolution, and every outcome leaves as a serializable result envelope
 * with a normalized error code.
 */
import { validateCommand, validateResult } from "./protocol";

export const protocolVersion = "1.0.0";

export type MutationOutcome = "not_applied" | "applied" | "unknown";

export interface RecoveryState {
  readonly state: "unavailable" | "pending" | "ready" | "blocked" | "restored";
  readonly snapshot_id?: string;
  readonly restore_token?: string;
  readonly reason?: string;
}

/** Recovery for an operation that never had a snapshot to begin with. */
const noRecovery: RecoveryState = {
  state: "unavailable",
  reason: "recovery_not_supported",
};

export interface CommandContext {
  readonly session: string;
  readonly tool: string;
  readonly args: Record<string, unknown>;
  readonly requestId: string;
  readonly nonce: string;
  readonly deliveryId: string;
  /** Current authenticated Add-in transport connection, when dispatched by the transport. */
  readonly connectionId?: string;
  /** Present exactly for executing mutations. */
  readonly operationId?: string;
}

export interface DispatchTransportContext {
  readonly connectionId: string;
}

export interface HandlerOutcome {
  /** Serializable tool result body. */
  readonly result: unknown;
  /** Required when the command carried an operation id. */
  readonly mutation?: {
    readonly outcome: MutationOutcome;
    readonly recovery: RecoveryState;
  };
}

/** What a pane may know about a command: its target, never its result data. */
export type ObservedCommand = Pick<CommandContext, "tool" | "args" | "operationId">;

/** Passive view of execution. It cannot delay, change or fail a command. */
export interface DispatchObserver {
  started(command: ObservedCommand): void;
  settled(command: ObservedCommand, envelope: Record<string, unknown>): void;
}

export type CommandHandler = (context: CommandContext) => Promise<HandlerOutcome>;

/** One serial execution lane shared by every connection generation for a workbook. */
export class DispatchExecutionLane {
  #queue: Promise<unknown> = Promise.resolve();

  run<T>(work: () => Promise<T>): Promise<T> {
    const result = this.#queue.then(work, work);
    this.#queue = result.then(
      () => undefined,
      () => undefined,
    );
    return result;
  }
}

/** Exact UTF-8 size of the successful read envelope posted to the relay. */
export function readSuccessEnvelopeByteLength(context: CommandContext, result: unknown): number {
  if (context.operationId !== undefined) {
    throw new Error("Read envelope sizing does not accept mutation operations");
  }
  return new TextEncoder().encode(JSON.stringify(readSuccessEnvelope(context, result))).byteLength;
}

/**
 * Error carrying a normalized code. Handlers that can prove what happened to
 * the workbook should also set `mutationOutcome`; anything else is reported
 * conservatively as an unknown outcome.
 */
export class NormalizedError extends Error {
  readonly code: string;
  readonly details?: unknown;
  readonly mutationOutcome?: MutationOutcome;
  readonly recovery?: RecoveryState;

  constructor(
    code: string,
    message: string,
    options?: {
      details?: unknown;
      mutationOutcome?: MutationOutcome;
      recovery?: RecoveryState;
    },
  ) {
    super(message);
    this.name = "NormalizedError";
    this.code = code;
    this.details = options?.details;
    this.mutationOutcome = options?.mutationOutcome;
    this.recovery = options?.recovery;
  }
}

/** The command envelope itself was unusable, so no result can be correlated. */
export class UncorrelatableCommandError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "UncorrelatableCommandError";
  }
}

interface CommandEnvelope {
  version: string;
  id: string;
  session: string;
  tool: string;
  arguments: Record<string, unknown>;
  nonce: string;
  delivery_id: string;
  operation_id?: string;
}

export class Dispatcher {
  readonly #handlers: ReadonlyMap<string, CommandHandler>;
  readonly #executionLane: DispatchExecutionLane;
  readonly #observer: DispatchObserver | null;

  constructor(
    handlers: Readonly<Record<string, CommandHandler>>,
    executionLane: DispatchExecutionLane = new DispatchExecutionLane(),
    observer: DispatchObserver | null = null,
  ) {
    this.#handlers = new Map(Object.entries(handlers));
    this.#executionLane = executionLane;
    this.#observer = observer;
  }

  get tools(): readonly string[] {
    return [...this.#handlers.keys()].sort();
  }

  /**
   * Validates, executes and returns one serializable result envelope.
   * Throws only when the command cannot be correlated to a reply at all.
   */
  async dispatch(
    command: unknown,
    transportContext?: DispatchTransportContext,
  ): Promise<Record<string, unknown>> {
    const validation = validateCommand(command);
    const envelope = correlatable(command);
    if (!envelope) {
      throw new UncorrelatableCommandError("Command envelope lacks usable correlation fields");
    }
    if (!validation.valid) {
      const code =
        typeof (command as { version?: unknown }).version === "string" &&
        !(command as { version: string }).version.startsWith("1.")
          ? "PROTOCOL_VERSION_UNSUPPORTED"
          : "INVALID_ARGUMENTS";
      return this.#failure(envelope, code, "The command failed protocol validation", {
        details: validation.errors,
        notStarted: true,
      });
    }

    const handler = this.#handlers.get(envelope.tool);
    if (!handler) {
      return this.#failure(
        envelope,
        "UNKNOWN_TOOL",
        `This add-in has no handler for ${envelope.tool}`,
        { notStarted: true },
      );
    }

    return this.#executionLane.run(() => this.#execute(handler, envelope, transportContext));
  }

  async #execute(
    handler: CommandHandler,
    envelope: CommandEnvelope,
    transportContext?: DispatchTransportContext,
  ): Promise<Record<string, unknown>> {
    const context: CommandContext = {
      session: envelope.session,
      tool: envelope.tool,
      args: envelope.arguments,
      requestId: envelope.id,
      nonce: envelope.nonce,
      deliveryId: envelope.delivery_id,
      ...(transportContext === undefined ? {} : { connectionId: transportContext.connectionId }),
      ...(envelope.operation_id === undefined ? {} : { operationId: envelope.operation_id }),
    };
    this.#observe((observer) => observer.started(context));
    let result: Record<string, unknown>;
    try {
      result = this.#success(envelope, await handler(context));
    } catch (error) {
      result = this.#fromThrown(envelope, error);
    }
    this.#observe((observer) => observer.settled(context, result));
    return result;
  }

  #observe(notify: (observer: DispatchObserver) => void): void {
    if (!this.#observer) return;
    try {
      notify(this.#observer);
    } catch {
      // The display is optional; a command result is not.
    }
  }

  #success(envelope: CommandEnvelope, outcome: HandlerOutcome): Record<string, unknown> {
    if (envelope.operation_id === undefined) {
      return this.#checked(
        readSuccessEnvelope(
          {
            session: envelope.session,
            requestId: envelope.id,
            nonce: envelope.nonce,
            deliveryId: envelope.delivery_id,
          },
          outcome.result,
        ),
        envelope,
      );
    }
    const result: Record<string, unknown> = {
      version: protocolVersion,
      id: envelope.id,
      session: envelope.session,
      nonce: envelope.nonce,
      delivery_id: envelope.delivery_id,
      ok: true,
      result: outcome.result,
    };
    const preview = isPreview(outcome.result);
    result.operation_id = envelope.operation_id;
    result.execution_state = preview ? "not_started" : "succeeded";
    result.mutation_outcome = preview ? "not_applied" : (outcome.mutation?.outcome ?? "applied");
    result.recovery = outcome.mutation?.recovery ?? noRecovery;
    result.retry_safe = false;
    return this.#checked(result, envelope);
  }

  #fromThrown(envelope: CommandEnvelope, error: unknown): Record<string, unknown> {
    if (error instanceof NormalizedError) {
      return this.#failure(envelope, error.code, error.message, {
        details: error.details,
        // Without an explicit outcome even a normalized failure stays unknown:
        // a thrown error is not proof the workbook is unchanged.
        outcome: error.mutationOutcome,
        recovery: error.recovery,
      });
    }
    return this.#failure(envelope, "OFFICEJS_ERROR", "The add-in handler failed", {
      details: describe(error),
    });
  }

  #failure(
    envelope: CommandEnvelope,
    code: string,
    message: string,
    options: {
      details?: unknown;
      outcome?: MutationOutcome;
      recovery?: RecoveryState;
      /** True only when execution provably never began. */
      notStarted?: boolean;
    } = {},
  ): Record<string, unknown> {
    const error: Record<string, unknown> = { code, message };
    if (options.details !== undefined) error.details = options.details;

    const result: Record<string, unknown> = {
      version: protocolVersion,
      id: envelope.id,
      session: envelope.session,
      nonce: envelope.nonce,
      delivery_id: envelope.delivery_id,
      ok: false,
      error,
    };
    if (envelope.operation_id !== undefined) {
      const outcome = options.notStarted ? "not_applied" : (options.outcome ?? "unknown");
      result.operation_id = envelope.operation_id;
      // Reaching this path means the handler has settled with an error. The
      // workbook effect may still be unknown, but execution is terminal.
      result.execution_state = options.notStarted ? "not_started" : "failed";
      result.mutation_outcome = outcome;
      result.recovery = options.recovery ?? noRecovery;
      // Only a mutation that provably never started may be retried as is.
      result.retry_safe = options.notStarted === true;
    }
    return this.#checked(result, envelope);
  }

  /**
   * Last line of defence: a handler result that cannot be serialized or fails
   * the result schema must not leave as a malformed envelope.
   */
  #checked(result: Record<string, unknown>, envelope: CommandEnvelope): Record<string, unknown> {
    let plain: Record<string, unknown>;
    try {
      plain = JSON.parse(JSON.stringify(result)) as Record<string, unknown>;
    } catch (error) {
      return this.#invalidResult(envelope, describe(error));
    }
    if (!validateResult(plain).valid) {
      if (plain.ok === false && plain.error !== undefined) {
        // The failure envelope itself is broken; nothing further can be salvaged.
        return this.#invalidResult(envelope, "normalized failure envelope was invalid");
      }
      return this.#invalidResult(envelope, "handler result did not match the protocol");
    }
    return plain;
  }

  #invalidResult(envelope: CommandEnvelope, reason: string): Record<string, unknown> {
    const result: Record<string, unknown> = {
      version: protocolVersion,
      id: envelope.id,
      session: envelope.session,
      nonce: envelope.nonce,
      delivery_id: envelope.delivery_id,
      ok: false,
      error: {
        code: "INVALID_RESULT",
        message: "The add-in produced an unusable result",
        details: reason,
      },
    };
    if (envelope.operation_id !== undefined) {
      // The command reached a handler, so the workbook may already have changed.
      result.operation_id = envelope.operation_id;
      result.execution_state = "unknown";
      result.mutation_outcome = "unknown";
      result.recovery = noRecovery;
      result.retry_safe = false;
    }
    return result;
  }
}

function readSuccessEnvelope(
  context: Pick<CommandContext, "session" | "requestId" | "nonce" | "deliveryId">,
  result: unknown,
): Record<string, unknown> {
  return {
    version: protocolVersion,
    id: context.requestId,
    session: context.session,
    nonce: context.nonce,
    delivery_id: context.deliveryId,
    ok: true,
    result,
  };
}

function isPreview(result: unknown): boolean {
  return (
    typeof result === "object" &&
    result !== null &&
    (result as { requires_confirmation?: unknown }).requires_confirmation === true
  );
}

/**
 * Extracts the correlation fields needed to answer at all. It deliberately
 * does not validate the whole envelope: an invalid command still deserves a
 * correlated normalized error when it can be addressed.
 */
function correlatable(command: unknown): CommandEnvelope | null {
  if (typeof command !== "object" || command === null || Array.isArray(command)) return null;
  const candidate = command as Record<string, unknown>;
  const identifier = (value: unknown): value is string =>
    typeof value === "string" && value.length > 0 && value.length <= 256;
  if (
    !identifier(candidate.id) ||
    !identifier(candidate.session) ||
    !identifier(candidate.nonce) ||
    !identifier(candidate.delivery_id)
  ) {
    return null;
  }
  if (candidate.operation_id !== undefined && !identifier(candidate.operation_id)) return null;
  return {
    version: typeof candidate.version === "string" ? candidate.version : "",
    id: candidate.id,
    session: candidate.session,
    tool: typeof candidate.tool === "string" ? candidate.tool : "",
    arguments:
      typeof candidate.arguments === "object" &&
      candidate.arguments !== null &&
      !Array.isArray(candidate.arguments)
        ? (candidate.arguments as Record<string, unknown>)
        : {},
    nonce: candidate.nonce,
    delivery_id: candidate.delivery_id,
    ...(candidate.operation_id === undefined
      ? {}
      : { operation_id: candidate.operation_id as string }),
  };
}

/** Describes a thrown value without leaking a stack trace to the MCP client. */
function describe(error: unknown): string {
  if (error instanceof Error) return `${error.name}: ${error.message}`;
  return typeof error === "string" ? error : "non-error value thrown";
}
