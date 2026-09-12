/**
 * Authenticated HTTP boundary to the local relay.
 *
 * Every call carries the pairing credential as a bearer header and nothing
 * else: the credential is applied by the opaque `PairingCredential` and is
 * never read back out by this module.
 */
import type { PairingCredential } from "./pairing";
import { assertValid, validateSchema } from "./protocol";
import { readServerSentEvents, type ServerSentEvent } from "./sse";

export const protocolVersion = "1.0.0";

export const eventsPath = "/v1/events";
export const acknowledgementsPath = "/v1/acknowledgements";
export const resultsPath = "/v1/results";
export const registrationsPath = "/v1/registrations";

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
  readonly credential: PairingCredential;
  readonly fetch?: typeof globalThis.fetch;
}

export class RelayClient {
  readonly #origin: string;
  readonly #credential: PairingCredential;
  readonly #fetch: typeof globalThis.fetch;

  constructor(options: RelayClientOptions) {
    const origin = new URL(options.origin);
    if (origin.protocol !== "https:") {
      throw new Error("The relay origin must be HTTPS");
    }
    this.#origin = origin.origin;
    this.#credential = options.credential;
    // Bound so a caller-supplied fetch is not invoked as a method of this class.
    this.#fetch = (options.fetch ?? globalThis.fetch).bind(globalThis);
  }

  #headers(extra?: Record<string, string>): Headers {
    const headers = new Headers(extra);
    this.#credential.authorize(headers);
    return headers;
  }

  /**
   * Registers this workbook. Supplying a resume credential asks for exactly
   * the session it proves; the workbook name is display metadata and never
   * selects a session.
   */
  async register(request: RegistrationRequest): Promise<WorkbookSession> {
    const body: Record<string, unknown> = {
      version: protocolVersion,
      connection_id: request.connectionId,
      name: request.name,
      active_sheet: request.activeSheet,
    };
    if (request.resumeCredential) body.resume_credential = request.resumeCredential;
    assertValid("session registration", validateSchema("session_registration", body));

    const response = await this.#fetch(this.#origin + registrationsPath, {
      method: "POST",
      headers: this.#headers({ "Content-Type": "application/json", Accept: "application/json" }),
      body: JSON.stringify(body),
    });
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
      return { session: result.session, resumeCredential: request.resumeCredential, resumed: true };
    }
    // The schema already requires a credential on a new registration.
    return {
      session: result.session,
      resumeCredential: result.resume_credential as string,
      resumed: false,
    };
  }

  /** Confirms one current delivery. A stale acknowledgement is not an error worth retrying. */
  async acknowledge(acknowledgement: Record<string, unknown>): Promise<void> {
    assertValid("acknowledgement", validateSchema("acknowledgement", acknowledgement));
    const response = await this.#fetch(this.#origin + acknowledgementsPath, {
      method: "POST",
      headers: this.#headers({ "Content-Type": "application/json" }),
      body: JSON.stringify(acknowledgement),
    });
    if (!response.ok) throw relayError("acknowledgement", response.status);
  }

  /**
   * Posts a terminal result. Returning normally is the durable ACK: only then
   * may the caller stop retaining the result.
   */
  async postResult(result: Record<string, unknown>): Promise<void> {
    assertValid("result", validateSchema("result", result));
    const response = await this.#fetch(this.#origin + resultsPath, {
      method: "POST",
      headers: this.#headers({ "Content-Type": "application/json" }),
      body: JSON.stringify(result),
    });
    if (!response.ok) throw relayError("result", response.status);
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

/**
 * 4xx other than 408/429 means this request will not succeed as sent; anything
 * else is worth another attempt after a backoff.
 */
function relayError(context: string, status: number): RelayError {
  const permanent = status >= 400 && status < 500 && status !== 408 && status !== 429;
  return new RelayError(`The relay rejected the ${context} request`, status, !permanent);
}
