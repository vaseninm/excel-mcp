/**
 * Add-in transport loop: register a workbook session, stream commands, and
 * return exactly one terminal result per request.
 *
 * Two rules drive the design:
 *  - a terminal result is retained until the relay durably acknowledges it, and
 *    is re-posted on reconnect;
 *  - a request that already produced a result is never executed a second time,
 *    no matter how many times the relay redelivers it.
 */
import type { Dispatcher } from "./dispatcher";
import { UncorrelatableCommandError } from "./dispatcher";
import {
  isResumeRejected,
  protocolVersion,
  type RelayClient,
  type WorkbookSession,
} from "./relay-client";

/** Display metadata the relay stores but never uses to locate a session. */
export interface WorkbookIdentity {
  readonly name: string;
  readonly activeSheet: string;
}

export type TransportPhase =
  | "idle"
  | "registering"
  | "connected"
  | "reconnecting"
  | "stopped"
  | "failed";

export interface TransportStatus {
  readonly phase: TransportPhase;
  readonly session: string | null;
  /** Terminal results still waiting for a durable relay acknowledgement. */
  readonly retained: number;
  readonly message?: string;
}

export interface TransportOptions {
  readonly client: RelayClient;
  readonly dispatcher: Dispatcher;
  readonly identity: () => Promise<WorkbookIdentity>;
  readonly onStatus?: (status: TransportStatus) => void;
  readonly newConnectionId?: () => string;
  readonly sleep?: (milliseconds: number) => Promise<void>;
  /** Base backoff in milliseconds; doubled per consecutive failure. */
  readonly retryBaseMs?: number;
  readonly retryMaxMs?: number;
  /** Bound on remembered settled request ids. */
  readonly settledHistory?: number;
}

interface RetainedResult {
  envelope: Record<string, unknown>;
}

const defaultRetryBase = 500;
const defaultRetryMax = 15_000;
const defaultSettledHistory = 256;

export class AddinTransport {
  readonly #client: RelayClient;
  readonly #dispatcher: Dispatcher;
  readonly #identity: () => Promise<WorkbookIdentity>;
  readonly #onStatus: (status: TransportStatus) => void;
  readonly #newConnectionId: () => string;
  readonly #sleep: (milliseconds: number) => Promise<void>;
  readonly #retryBase: number;
  readonly #retryMax: number;
  readonly #settledHistory: number;

  #session: WorkbookSession | null = null;
  #abort: AbortController | null = null;
  #running = false;
  #phase: TransportPhase = "idle";
  /** Terminal results awaiting a durable ACK, keyed by request id. */
  readonly #retained = new Map<string, RetainedResult>();
  /** Request ids whose result the relay already stored durably. */
  readonly #settled = new Set<string>();

  constructor(options: TransportOptions) {
    this.#client = options.client;
    this.#dispatcher = options.dispatcher;
    this.#identity = options.identity;
    this.#onStatus = options.onStatus ?? (() => {});
    this.#newConnectionId = options.newConnectionId ?? defaultConnectionId;
    this.#sleep = options.sleep ?? ((ms) => new Promise((resolve) => setTimeout(resolve, ms)));
    this.#retryBase = options.retryBaseMs ?? defaultRetryBase;
    this.#retryMax = options.retryMaxMs ?? defaultRetryMax;
    this.#settledHistory = options.settledHistory ?? defaultSettledHistory;
  }

  get session(): string | null {
    return this.#session?.session ?? null;
  }

  get retainedCount(): number {
    return this.#retained.size;
  }

  /** Runs until `stop()`; resolves when the loop has finished. */
  async run(): Promise<void> {
    if (this.#running) throw new Error("The transport is already running");
    this.#running = true;
    let failures = 0;

    while (this.#running) {
      try {
        await this.#cycle();
        // A clean stream end is still a disconnect; reconnect without penalty.
        failures = 0;
      } catch (error) {
        if (!this.#running) break;
        failures += 1;
        this.#report("reconnecting", describe(error));
      }
      if (!this.#running) break;
      const delay = Math.min(this.#retryMax, this.#retryBase * 2 ** Math.min(failures, 10));
      await this.#sleep(delay);
    }
    this.#report("stopped");
  }

  stop(): void {
    this.#running = false;
    this.#abort?.abort();
  }

  async #cycle(): Promise<void> {
    const connectionId = this.#newConnectionId();
    const identity = await this.#identity();
    this.#report("registering");
    this.#session = await this.#register(connectionId, identity);

    const abort = new AbortController();
    this.#abort = abort;
    try {
      const stream = this.#client.events(this.#session.session, connectionId, abort.signal);
      // The relay's `ready` event marks a usable stream: only then is it worth
      // re-posting results the previous connection could not deliver.
      let ready = false;
      for await (const event of stream) {
        if (!this.#running) return;
        switch (event.event) {
          case "ready":
            ready = true;
            this.#report("connected");
            await this.#flushRetained();
            break;
          case "heartbeat":
            break;
          case "command":
            if (!ready) this.#report("connected");
            ready = true;
            await this.#handleCommand(event.data, connectionId);
            break;
          default:
            // Unknown control events are ignored rather than fatal.
            break;
        }
      }
    } finally {
      this.#abort = null;
      abort.abort();
    }
  }

  /**
   * Resumes the exact session this runtime already holds. Losing the
   * credential, or having it refused, legitimately creates a new session: the
   * workbook name must never be used to guess an old one.
   */
  async #register(connectionId: string, identity: WorkbookIdentity): Promise<WorkbookSession> {
    const credential = this.#session?.resumeCredential;
    if (credential) {
      try {
        return await this.#client.register({
          connectionId,
          name: identity.name,
          activeSheet: identity.activeSheet,
          resumeCredential: credential,
        });
      } catch (error) {
        if (!isResumeRejected(error)) throw error;
        // The proof is no longer valid; results retained for the old session
        // can never be delivered, so they are dropped deliberately.
        this.#session = null;
        this.#retained.clear();
      }
    }
    return this.#client.register({
      connectionId,
      name: identity.name,
      activeSheet: identity.activeSheet,
    });
  }

  async #flushRetained(): Promise<void> {
    for (const [requestId, retained] of [...this.#retained]) {
      try {
        await this.#client.postResult(retained.envelope);
        this.#markSettled(requestId);
      } catch {
        // Keep the result: the next successful connection tries again.
        return;
      }
    }
    this.#report(this.#phase);
  }

  async #handleCommand(data: string, connectionId: string): Promise<void> {
    let command: unknown;
    try {
      command = JSON.parse(data);
    } catch {
      // The relay validates before sending, so this is not correlatable.
      return;
    }
    const correlation = correlationOf(command);
    if (!correlation) return;

    // Acknowledge receipt first. A stale acknowledgement is expected after a
    // reconnect and must not stop the command from being answered.
    try {
      await this.#client.acknowledge({
        version: protocolVersion,
        id: correlation.id,
        session: correlation.session,
        nonce: correlation.nonce,
        delivery_id: correlation.delivery_id,
        ...(correlation.operation_id === undefined
          ? {}
          : { operation_id: correlation.operation_id }),
      });
    } catch {
      // Ignored on purpose: acknowledgement is an optimization, not a gate.
    }

    const retained = this.#retained.get(correlation.id);
    if (retained) {
      // Already executed. A replay only rotates the transport delivery id, so
      // the stored result is rebound and re-posted without touching Excel.
      retained.envelope.delivery_id = correlation.delivery_id;
      await this.#deliver(correlation.id, retained);
      return;
    }
    if (this.#settled.has(correlation.id)) {
      // The relay already stored this result durably; re-running would be a
      // second mutation for one operation id.
      return;
    }

    let envelope: Record<string, unknown>;
    try {
      envelope = await this.#dispatcher.dispatch(command, { connectionId });
    } catch (error) {
      // Same cross-bundle caveat as the resume check: match on the name.
      if (
        error instanceof UncorrelatableCommandError ||
        nameOf(error) === "UncorrelatableCommandError"
      ) {
        return;
      }
      throw error;
    }
    const entry: RetainedResult = { envelope };
    this.#retained.set(correlation.id, entry);
    this.#report(this.#phase);
    await this.#deliver(correlation.id, entry);
  }

  async #deliver(requestId: string, retained: RetainedResult): Promise<void> {
    try {
      await this.#client.postResult(retained.envelope);
      this.#markSettled(requestId);
    } catch {
      // The result stays retained until a reconnect can deliver it.
    }
  }

  #markSettled(requestId: string): void {
    this.#retained.delete(requestId);
    this.#settled.add(requestId);
    while (this.#settled.size > this.#settledHistory) {
      const oldest = this.#settled.values().next();
      if (oldest.done) break;
      this.#settled.delete(oldest.value);
    }
    this.#report(this.#phase);
  }

  #report(phase: TransportPhase, message?: string): void {
    this.#phase = phase;
    this.#onStatus({
      phase,
      session: this.session,
      retained: this.#retained.size,
      ...(message === undefined ? {} : { message }),
    });
  }
}

interface Correlation {
  id: string;
  session: string;
  nonce: string;
  delivery_id: string;
  operation_id?: string;
}

function correlationOf(command: unknown): Correlation | null {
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
    id: candidate.id,
    session: candidate.session,
    nonce: candidate.nonce,
    delivery_id: candidate.delivery_id,
    ...(candidate.operation_id === undefined
      ? {}
      : { operation_id: candidate.operation_id as string }),
  };
}

export function defaultConnectionId(): string {
  const random = globalThis.crypto;
  if (!random) {
    throw new Error("Web Crypto is required to create an Add-in connection identity");
  }
  if (typeof random.randomUUID === "function") return `addin-${random.randomUUID()}`;
  if (typeof random.getRandomValues !== "function") {
    throw new Error("Web Crypto random generation is unavailable");
  }
  const bytes = new Uint8Array(16);
  random.getRandomValues(bytes);
  return `addin-${[...bytes].map((byte) => byte.toString(16).padStart(2, "0")).join("")}`;
}

function nameOf(error: unknown): string {
  return typeof error === "object" && error !== null && typeof (error as Error).name === "string"
    ? (error as Error).name
    : "";
}

function describe(error: unknown): string {
  if (error instanceof Error) return `${error.name}: ${error.message}`;
  return "transport failure";
}
