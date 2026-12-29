/**
 * Authenticated HTTP boundary to the local relay.
 *
 * Every call carries the pairing credential as a bearer header and nothing
 * else: the credential is applied by the opaque `PairingCredential` and is
 * never read back out by this module.
 */

import { CursorExpiredError, CursorInvalidError, type CursorKind } from "../excel/cursor";
import type { RangeCursorState, RangePaginationLimits } from "../excel/range-pagination";
import type { RelayCredential } from "./managed-pairing";
import { assertValid, validateSchema } from "./protocol";
import type {
  RecoveryBaselineRegistration,
  RecoveryBaselineRegistrationResult,
  RecoveryOperationKind,
  RecoveryRestoreAuthorization,
  RecoveryRestoreAuthorizationResult,
  RecoveryRestoredRegistration,
  RecoveryRestoredRegistrationResult,
  RecoverySnapshotRegistration,
  RecoverySnapshotRegistrationResult,
  SetRangeSnapshot,
} from "./protocol.generated";
import { readServerSentEvents, type ServerSentEvent } from "./sse";

export const protocolVersion = "1.0.0";

export const eventsPath = "/v1/events";
export const acknowledgementsPath = "/v1/acknowledgements";
export const resultsPath = "/v1/results";
export const registrationsPath = "/v1/registrations";
export const recoverySnapshotsPath = "/v1/recovery/snapshots";
export const recoveryBaselinesPath = "/v1/recovery/baselines";
export const recoveryRestoreAuthorizationsPath = "/v1/recovery/restore-authorizations";
export const recoveryRestoredPath = "/v1/recovery/restored";
export const cursorsPath = "/v1/cursors";
export const addinCursorsPath = "/v1/addin/cursors";

/** Identity the relay issued for one open workbook. */
export interface WorkbookSession {
  readonly session: string;
  /**
   * Memory-only proof of this session. It is never persisted: losing it means
   * the next registration legitimately creates a new session rather than
   * guessing one from the workbook name.
   */
  readonly resumeCredential: string;
  readonly resumed: boolean;
}

export interface RegistrationRequest {
  readonly connectionId: string;
  readonly name: string;
  readonly activeSheet: string;
  readonly resumeCredential?: string;
}

export interface RecoverySnapshotRequest {
  readonly id: string;
  readonly session: string;
  readonly nonce: string;
  readonly deliveryId: string;
  readonly operationId: string;
  readonly connectionId: string;
  readonly operationKind: RecoveryOperationKind;
  readonly snapshotId: string;
  readonly snapshot: SetRangeSnapshot;
}

export interface RecoveryBaselineRequest {
  readonly id: string;
  readonly session: string;
  readonly nonce: string;
  readonly deliveryId: string;
  readonly operationId: string;
  readonly connectionId: string;
  readonly operationKind: RecoveryOperationKind;
  readonly snapshotId: string;
  readonly snapshotDigest: string;
  readonly footprintDigest: string;
  readonly baseline: SetRangeSnapshot;
}

export interface RecoveryRestoreRequest {
  readonly id: string;
  readonly session: string;
  readonly nonce: string;
  readonly deliveryId: string;
  readonly operationId: string;
  readonly connectionId: string;
  readonly restoreToken: string;
}

export interface RecoveryRestoredRequest extends RecoveryRestoreRequest {
  readonly sourceOperationId: string;
  readonly snapshotId: string;
}

export class RelayError extends Error {
  readonly status: number;
  readonly retryable: boolean;

  constructor(message: string, status: number, retryable: boolean) {
    super(message);
    this.name = "RelayError";
    this.status = status;
    this.retryable = retryable;
  }
}

/** A rejected resume credential; the caller must register anew. */
export class ResumeRejectedError extends RelayError {
  /**
   * Stable discriminator. `instanceof` is unsound whenever this module is
   * loaded more than once — separate bundles, or a test that builds modules
   * independently — and a missed check here would retry forever.
   */
  readonly resumeRejected = true;

  constructor() {
    super("The relay rejected the resume credential", 403, false);
    this.name = "ResumeRejectedError";
  }
}

export function isResumeRejected(error: unknown): boolean {
  return (
    typeof error === "object" &&
    error !== null &&
    (error as { resumeRejected?: unknown }).resumeRejected === true
  );
}

export interface RelayClientOptions {
  readonly origin: string;
  readonly credential: RelayCredential;
  readonly fetch?: typeof globalThis.fetch;
  /** Deadline for finite HTTP requests; the SSE stream is deliberately excluded. */
  readonly finiteRequestTimeoutMs?: number;
  readonly scheduleRequestDeadline?: (callback: () => void, milliseconds: number) => () => void;
}

const defaultFiniteRequestTimeoutMs = 15_000;

export class RelayClient {
  readonly #origin: string;
  readonly #credential: RelayCredential;
  readonly #fetch: typeof globalThis.fetch;
  readonly #finiteRequestTimeoutMs: number;
  readonly #scheduleRequestDeadline: NonNullable<RelayClientOptions["scheduleRequestDeadline"]>;
  #cursorTarget: { session: string; connection: string } | null = null;

  constructor(options: RelayClientOptions) {
    const origin = new URL(options.origin);
    if (origin.protocol !== "https:") {
      throw new Error("The relay origin must be HTTPS");
    }
    this.#origin = origin.origin;
    this.#credential = options.credential;
    // Bound so a caller-supplied fetch is not invoked as a method of this class.
    this.#fetch = (options.fetch ?? globalThis.fetch).bind(globalThis);
    this.#finiteRequestTimeoutMs = options.finiteRequestTimeoutMs ?? defaultFiniteRequestTimeoutMs;
    this.#scheduleRequestDeadline =
      options.scheduleRequestDeadline ??
      ((callback, milliseconds) => {
        const timer = setTimeout(callback, milliseconds);
        return () => clearTimeout(timer);
      });
  }

  async #finiteFetch(
    context: string,
    input: string,
    init: RequestInit,
    signal?: AbortSignal,
  ): Promise<Response> {
    const controller = new AbortController();
    let deadlineExpired = false;
    const abortFromCaller = (): void => controller.abort(signal?.reason);
    if (signal?.aborted) abortFromCaller();
    else signal?.addEventListener("abort", abortFromCaller, { once: true });
    const cancelDeadline = this.#scheduleRequestDeadline(() => {
      deadlineExpired = true;
      controller.abort();
    }, this.#finiteRequestTimeoutMs);
    try {
      return await this.#fetch(input, { ...init, signal: controller.signal });
    } catch (error) {
      if (deadlineExpired) {
        throw new RelayError(`The relay ${context} request timed out`, 0, true);
      }
      if (signal?.aborted) {
        // Cancellation ends this connection generation. A retained result may
        // still be delivered by the next authenticated generation.
        throw new RelayError(`The relay ${context} request was cancelled`, 0, true);
      }
      throw error;
    } finally {
      cancelDeadline();
      signal?.removeEventListener("abort", abortFromCaller);
    }
  }

  #headers(extra?: Record<string, string>): Headers {
    const headers = new Headers(extra);
    this.#credential.authorize(headers);
    return headers;
  }

  #cursorPath(): string {
    return this.#credential.transportScope === "addin" ? addinCursorsPath : cursorsPath;
  }

  #cursorHeaders(extra?: Record<string, string>): Headers {
    const headers = this.#headers(extra);
    if (this.#credential.transportScope === "addin") {
      if (!this.#cursorTarget)
        throw new RelayError("Scoped cursors require a registered workbook session", 0, false);
      headers.set("X-Excel-Session", this.#cursorTarget.session);
      headers.set("X-Excel-Connection", this.#cursorTarget.connection);
    }
    return headers;
  }

  #cursorPolicy(): Pick<RequestInit, "credentials" | "redirect" | "cache" | "referrerPolicy"> {
    return this.#credential.transportScope === "addin"
      ? { credentials: "omit", redirect: "error", cache: "no-store", referrerPolicy: "no-referrer" }
      : {};
  }

  /**
   * Registers this workbook. Supplying a resume credential asks for exactly
   * the session it proves; the workbook name is display metadata and never
   * selects a session.
   */
  async register(request: RegistrationRequest, signal?: AbortSignal): Promise<WorkbookSession> {
    const body: Record<string, unknown> = {
      version: protocolVersion,
      connection_id: request.connectionId,
      name: request.name,
      active_sheet: request.activeSheet,
    };
    if (request.resumeCredential) body.resume_credential = request.resumeCredential;
    assertValid("session registration", validateSchema("session_registration", body));

    const response = await this.#finiteFetch(
      "registration",
      this.#origin + registrationsPath,
      {
        method: "POST",
        headers: this.#headers({ "Content-Type": "application/json", Accept: "application/json" }),
        body: JSON.stringify(body),
      },
      signal,
    );
    if (response.status === 403) throw new ResumeRejectedError();
    if (!response.ok) throw relayError("registration", response.status);

    const payload: unknown = await response.json();
    assertValid(
      "session registration result",
      validateSchema("session_registration_result", payload),
    );
    const result = payload as {
      session: string;
      connection_id: string;
      resumed: boolean;
      resume_credential?: string;
    };
    if (result.connection_id !== request.connectionId) {
      throw new RelayError("The relay answered a different connection", response.status, false);
    }
    if (result.resumed) {
      if (!request.resumeCredential) {
        throw new RelayError(
          "The relay resumed a session we did not ask for",
          response.status,
          false,
        );
      }
      this.#cursorTarget = { session: result.session, connection: request.connectionId };
      return { session: result.session, resumeCredential: request.resumeCredential, resumed: true };
    }
    // The schema already requires a credential on a new registration.
    this.#cursorTarget = { session: result.session, connection: request.connectionId };
    return {
      session: result.session,
      resumeCredential: result.resume_credential as string,
      resumed: false,
    };
  }

  /** Confirms one current delivery. A stale acknowledgement is not an error worth retrying. */
  async acknowledge(acknowledgement: Record<string, unknown>, signal?: AbortSignal): Promise<void> {
    assertValid("acknowledgement", validateSchema("acknowledgement", acknowledgement));
    const response = await this.#finiteFetch(
      "acknowledgement",
      this.#origin + acknowledgementsPath,
      {
        method: "POST",
        headers: this.#headers({ "Content-Type": "application/json" }),
        body: JSON.stringify(acknowledgement),
      },
      signal,
    );
    if (!response.ok) throw relayError("acknowledgement", response.status);
  }

  /**
   * Posts a terminal result. Returning normally is the durable ACK: only then
   * may the caller stop retaining the result.
   */
  async postResult(result: Record<string, unknown>, signal?: AbortSignal): Promise<void> {
    assertValid("result", validateSchema("result", result));
    const response = await this.#finiteFetch(
      "result",
      this.#origin + resultsPath,
      {
        method: "POST",
        headers: this.#headers({ "Content-Type": "application/json" }),
        body: JSON.stringify(result),
      },
      signal,
    );
    if (!response.ok) throw relayError("result", response.status);
  }

  /**
   * Registers an already round-tripped inert snapshot before the first target
   * mutation. A normal return is the host's durable ACK and signed binding.
   */
  async registerRecoverySnapshot(
    request: RecoverySnapshotRequest,
  ): Promise<RecoverySnapshotRegistrationResult> {
    const body: RecoverySnapshotRegistration = {
      version: protocolVersion,
      id: request.id,
      session: request.session,
      nonce: request.nonce,
      delivery_id: request.deliveryId,
      operation_id: request.operationId,
      connection_id: request.connectionId,
      operation_kind: request.operationKind,
      snapshot_id: request.snapshotId,
      snapshot: request.snapshot,
    };
    assertValid(
      "recovery snapshot registration",
      validateSchema("recovery_snapshot_registration", body),
    );
    const response = await this.#finiteFetch(
      "recovery snapshot registration",
      this.#origin + recoverySnapshotsPath,
      {
        method: "POST",
        headers: this.#headers({
          "Content-Type": "application/json",
          Accept: "application/json",
        }),
        body: JSON.stringify(body),
      },
    );
    if (!response.ok) throw relayError("recovery snapshot registration", response.status);

    const payload: unknown = await response.json();
    assertValid(
      "recovery snapshot registration result",
      validateSchema("recovery_snapshot_registration_result", payload),
    );
    const result = payload as RecoverySnapshotRegistrationResult;
    if (result.snapshot_id !== request.snapshotId) {
      throw new RelayError("The relay answered a different snapshot", response.status, false);
    }
    return result;
  }

  /** Registers the actual verified post-mutation footprint and awaits ready. */
  async registerRecoveryBaseline(
    request: RecoveryBaselineRequest,
  ): Promise<RecoveryBaselineRegistrationResult> {
    const body: RecoveryBaselineRegistration = {
      version: protocolVersion,
      id: request.id,
      session: request.session,
      nonce: request.nonce,
      delivery_id: request.deliveryId,
      operation_id: request.operationId,
      connection_id: request.connectionId,
      operation_kind: request.operationKind,
      snapshot_id: request.snapshotId,
      snapshot_digest: request.snapshotDigest,
      footprint_digest: request.footprintDigest,
      baseline: request.baseline,
    };
    assertValid(
      "recovery baseline registration",
      validateSchema("recovery_baseline_registration", body),
    );
    const response = await this.#finiteFetch(
      "recovery baseline registration",
      this.#origin + recoveryBaselinesPath,
      {
        method: "POST",
        headers: this.#headers({
          "Content-Type": "application/json",
          Accept: "application/json",
        }),
        body: JSON.stringify(body),
      },
    );
    if (!response.ok) throw relayError("recovery baseline registration", response.status);

    const payload: unknown = await response.json();
    assertValid(
      "recovery baseline registration result",
      validateSchema("recovery_baseline_registration_result", payload),
    );
    const result = payload as RecoveryBaselineRegistrationResult;
    if (result.snapshot_id !== request.snapshotId || result.state !== "ready") {
      throw new RelayError(
        "The relay answered a different recovery baseline",
        response.status,
        false,
      );
    }
    return result;
  }

  async authorizeRecoveryRestore(
    request: RecoveryRestoreRequest,
  ): Promise<RecoveryRestoreAuthorizationResult> {
    const body: RecoveryRestoreAuthorization = {
      version: protocolVersion,
      id: request.id,
      session: request.session,
      nonce: request.nonce,
      delivery_id: request.deliveryId,
      operation_id: request.operationId,
      connection_id: request.connectionId,
      restore_token: request.restoreToken,
    };
    assertValid(
      "recovery restore authorization",
      validateSchema("recovery_restore_authorization", body),
    );
    const response = await this.#finiteFetch(
      "recovery restore authorization",
      this.#origin + recoveryRestoreAuthorizationsPath,
      {
        method: "POST",
        headers: this.#headers({
          "Content-Type": "application/json",
          Accept: "application/json",
        }),
        body: JSON.stringify(body),
      },
    );
    if (!response.ok) throw relayError("recovery restore authorization", response.status);
    const payload: unknown = await response.json();
    assertValid(
      "recovery restore authorization result",
      validateSchema("recovery_restore_authorization_result", payload),
    );
    return payload as RecoveryRestoreAuthorizationResult;
  }

  async markRecoveryRestored(
    request: RecoveryRestoredRequest,
  ): Promise<RecoveryRestoredRegistrationResult> {
    const body: RecoveryRestoredRegistration = {
      version: protocolVersion,
      id: request.id,
      session: request.session,
      nonce: request.nonce,
      delivery_id: request.deliveryId,
      operation_id: request.operationId,
      connection_id: request.connectionId,
      source_operation_id: request.sourceOperationId,
      snapshot_id: request.snapshotId,
      restore_token: request.restoreToken,
    };
    assertValid(
      "recovery restored registration",
      validateSchema("recovery_restored_registration", body),
    );
    const response = await this.#finiteFetch(
      "recovery restored registration",
      this.#origin + recoveryRestoredPath,
      {
        method: "POST",
        headers: this.#headers({
          "Content-Type": "application/json",
          Accept: "application/json",
        }),
        body: JSON.stringify(body),
      },
    );
    if (!response.ok) throw relayError("recovery restored registration", response.status);
    const payload: unknown = await response.json();
    assertValid(
      "recovery restored registration result",
      validateSchema("recovery_restored_registration_result", payload),
    );
    const result = payload as RecoveryRestoredRegistrationResult;
    if (
      result.source_operation_id !== request.sourceOperationId ||
      result.snapshot_id !== request.snapshotId ||
      result.state !== "restored"
    ) {
      throw new RelayError(
        "The relay answered a different restored operation",
        response.status,
        false,
      );
    }
    return result;
  }

  async limits(): Promise<RangePaginationLimits> {
    const response = await this.#finiteFetch(
      "range pagination limits",
      this.#origin + this.#cursorPath(),
      {
        ...this.#cursorPolicy(),
        method: "GET",
        headers: this.#cursorHeaders({ Accept: "application/json" }),
      },
    );
    if (!response.ok) throw relayError("range pagination limits", response.status);
    const payload: unknown = await response.json();
    if (!isRecord(payload) || payload.version !== protocolVersion) {
      throw new RelayError(
        "The relay returned invalid range pagination limits",
        response.status,
        false,
      );
    }
    const maxCells = positiveInteger(payload.max_cells);
    const maxBytes = positiveInteger(payload.max_bytes);
    const cursorTtlSeconds = positiveInteger(payload.cursor_ttl_seconds);
    if (maxCells === undefined || maxBytes === undefined || cursorTtlSeconds === undefined) {
      throw new RelayError(
        "The relay returned invalid range pagination limits",
        response.status,
        false,
      );
    }
    return { maxCells, maxBytes, cursorTtlSeconds };
  }

  async save(state: RangeCursorState): Promise<string> {
    return this.saveCursor("range", state);
  }

  async saveCursor(kind: CursorKind, state: unknown): Promise<string> {
    const response = await this.#finiteFetch(
      "range cursor creation",
      this.#origin + this.#cursorPath(),
      {
        ...this.#cursorPolicy(),
        method: "POST",
        headers: this.#cursorHeaders({
          "Content-Type": "application/json",
          Accept: "application/json",
        }),
        body: JSON.stringify({ version: protocolVersion, kind, state }),
      },
    );
    if (!response.ok) throw relayError("range cursor creation", response.status);
    const payload: unknown = await response.json();
    if (
      !isRecord(payload) ||
      payload.version !== protocolVersion ||
      typeof payload.cursor !== "string" ||
      payload.cursor.length === 0
    ) {
      throw new RelayError("The relay returned an invalid range cursor", response.status, false);
    }
    return payload.cursor;
  }

  async consume(cursor: string): Promise<RangeCursorState> {
    const state = await this.consumeCursor("range", cursor);
    if (!rangeCursorState(state)) {
      throw new CursorInvalidError("The relay returned invalid range cursor state");
    }
    return state;
  }

  async consumeCursor(kind: CursorKind, cursor: string): Promise<unknown> {
    const response = await this.#finiteFetch(
      "range cursor lookup",
      `${this.#origin}${this.#cursorPath()}/${encodeURIComponent(cursor)}`,
      {
        ...this.#cursorPolicy(),
        method: "POST",
        headers: this.#cursorHeaders({
          "Content-Type": "application/json",
          Accept: "application/json",
        }),
        body: JSON.stringify({ version: protocolVersion, kind }),
      },
    );
    if (response.status === 410) throw new CursorExpiredError();
    if (response.status === 400) throw new CursorInvalidError();
    if (!response.ok) throw relayError("range cursor lookup", response.status);
    const payload: unknown = await response.json();
    if (!isRecord(payload) || payload.version !== protocolVersion || !("state" in payload)) {
      throw new CursorInvalidError("The relay returned invalid cursor state");
    }
    return payload.state;
  }

  async remove(cursor: string): Promise<void> {
    const response = await this.#finiteFetch(
      "range cursor removal",
      `${this.#origin}${this.#cursorPath()}/${encodeURIComponent(cursor)}`,
      { ...this.#cursorPolicy(), method: "DELETE", headers: this.#cursorHeaders() },
    );
    if (!response.ok) throw relayError("range cursor removal", response.status);
  }

  /** Opens the command stream for one workbook session and connection. */
  async *events(
    session: string,
    connectionId: string,
    signal: AbortSignal,
  ): AsyncGenerator<ServerSentEvent> {
    const url = new URL(this.#origin + eventsPath);
    url.searchParams.set("session", session);
    url.searchParams.set("connection_id", connectionId);
    const response = await this.#fetch(url.toString(), {
      method: "GET",
      headers: this.#headers({ Accept: "text/event-stream" }),
      signal,
    });
    if (!response.ok) throw relayError("event stream", response.status);
    if (!response.body) throw new RelayError("The relay event stream had no body", 0, true);
    yield* readServerSentEvents(response.body, signal);
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function positiveInteger(value: unknown): number | undefined {
  return typeof value === "number" && Number.isInteger(value) && value > 0 ? value : undefined;
}

function rangeCursorState(value: unknown): value is RangeCursorState {
  if (!isRecord(value)) return false;
  if (
    Object.keys(value).length !== 9 ||
    !Number.isSafeInteger(value.page) ||
    (value.page as number) < 1
  ) {
    return false;
  }
  return (
    nonEmptyString(value.session) &&
    nonEmptyString(value.sheet) &&
    nonEmptyString(value.sheetId) &&
    (value.sheetGeometry === null || nonEmptyString(value.sheetGeometry)) &&
    nonEmptyString(value.originalRange) &&
    (value.representation === "json" || value.representation === "csv") &&
    Array.isArray(value.include) &&
    value.include.length > 0 &&
    new Set(value.include).size === value.include.length &&
    value.include.every((item) =>
      ["values", "formulas", "number_formats", "formatting"].includes(String(item)),
    ) &&
    Array.isArray(value.remaining) &&
    value.remaining.length > 0 &&
    value.remaining.every((item) => typeof item === "string")
  );
}

function nonEmptyString(value: unknown): value is string {
  return typeof value === "string" && value.length > 0;
}

/**
 * 4xx other than 408/429 means this request will not succeed as sent; anything
 * else is worth another attempt after a backoff.
 */
function relayError(context: string, status: number): RelayError {
  const permanent = status >= 400 && status < 500 && status !== 408 && status !== 429;
  return new RelayError(`The relay rejected the ${context} request`, status, !permanent);
}
