/**
 * Add-in transport loop: register a workbook session, stream commands, and
 * return exactly one terminal result per request.
 *
 * Two rules drive the design:
 *  - a terminal result is retained until the relay durably acknowledges it, and
 *    is re-posted with backoff and on reconnect;
 *  - a request that already produced a result is never executed a second time,
 *    no matter how many times the relay redelivers it.
 */
import type { Dispatcher } from "./dispatcher";
import { UncorrelatableCommandError } from "./dispatcher";
import { OutageBackoff } from "./outage-backoff";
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
  /** Base backoff in milliseconds; see `OutageBackoff` for reconnecting. */
  readonly retryBaseMs?: number;
  readonly retryMaxMs?: number;
  /** Schedules a result-only retry and returns its cancellation function. */
  readonly scheduleResultRetry?: (callback: () => void, milliseconds: number) => () => void;
  /** Maximum transient retries after the initial result POST in one connection generation. */
  readonly resultRetryLimit?: number;
  /** Bound on remembered settled request ids. */
  readonly settledHistory?: number;
}

interface RetainedResult {
  envelope: Record<string, unknown>;
  retryable: boolean;
  terminal: boolean;
  attempts: number;
  generation: number;
  inFlight?: Promise<void>;
}

const defaultRetryBase = 500;
const defaultRetryMax = 15_000;
const defaultSettledHistory = 256;
const defaultResultRetryLimit = 5;

export class AddinTransport {
  #client: RelayClient;
  #dispatcher: Dispatcher;
  readonly #identity: () => Promise<WorkbookIdentity>;
  #onStatus: (status: TransportStatus) => void;
  readonly #newConnectionId: () => string;
  readonly #sleep: (milliseconds: number) => Promise<void>;
  readonly #retryBase: number;
  readonly #retryMax: number;
  readonly #settledHistory: number;
  readonly #resultRetryLimit: number;
  readonly #scheduleResultRetry: NonNullable<TransportOptions["scheduleResultRetry"]>;

  #session: WorkbookSession | null = null;
  #abort: AbortController | null = null;
  #running = false;
  #runPromise: Promise<void> | null = null;
  #phase: TransportPhase = "idle";
  #wakeRetry: (() => void) | null = null;
  #cancelResultRetry: (() => void) | null = null;
  #resultRetryFailures = 0;
  #retryingResults = false;
  #resultRetryGeneration = 0;
  #connectionGeneration = 0;
  /** Terminal results awaiting a durable ACK, keyed by request id. */
  readonly #retained = new Map<string, RetainedResult>();
  /** Request ids whose result the relay already stored durably. */
  readonly #settled = new Set<string>();

  #commands = 0;
  /** The current connection got as far as a usable stream. */
  #reached = false;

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
    this.#resultRetryLimit = options.resultRetryLimit ?? defaultResultRetryLimit;
    this.#scheduleResultRetry =
      options.scheduleResultRetry ??
      ((callback, milliseconds) => {
        const timer = setTimeout(callback, milliseconds);
        return () => clearTimeout(timer);
      });
  }

  get session(): string | null {
    return this.#session?.session ?? null;
  }

  get retainedCount(): number {
    return this.#retained.size;
  }

  /** No command is being executed and no result still waits for the relay. */
  get isIdle(): boolean {
    return this.#commands === 0 && this.#retained.size === 0;
  }

  get isRunning(): boolean {
    return this.#running;
  }

  /** Runs until `stop()`; resolves when the loop has finished. */
  run(): Promise<void> {
    if (this.#runPromise !== null) throw new Error("The transport is already running");
    let tracked: Promise<void>;
    const loop = this.#runLoop();
    tracked = loop.finally(() => {
      if (this.#runPromise === tracked) this.#runPromise = null;
    });
    this.#runPromise = tracked;
    return tracked;
  }

  async #runLoop(): Promise<void> {
    this.#running = true;
    const backoff = new OutageBackoff(this.#retryBase, this.#retryMax);

    while (this.#running) {
      this.#reached = false;
      try {
        await this.#cycle();
        // A clean stream end is still a disconnect; reconnect without penalty.
        backoff.reset();
      } catch (error) {
        if (!this.#running) break;
        // Outages before this connection say nothing about the present one.
        if (this.#reached) backoff.reset();
        this.#report("reconnecting", describe(error));
      }
      if (!this.#running) break;
      await Promise.race([
        this.#sleep(backoff.next()),
        new Promise<void>((resolve) => {
          this.#wakeRetry = resolve;
        }),
      ]);
      this.#wakeRetry = null;
    }
    if (this.#phase !== "failed") this.#report("stopped");
  }

  /** Stops intake and resolves only after already-started command work drains. */
  stop(): Promise<void> {
    this.#running = false;
    this.#abort?.abort();
    this.#wakeRetry?.();
    this.#clearResultRetry();
    return this.#runPromise ?? Promise.resolve();
  }

  /** Re-pair without discarding the session or results awaiting a durable ACK. */
  updateConnection(
    client: RelayClient,
    dispatcher: Dispatcher,
    onStatus?: (status: TransportStatus) => void,
  ): void {
    this.#client = client;
    this.#dispatcher = dispatcher;
    if (onStatus !== undefined) this.#onStatus = onStatus;
    for (const retained of this.#retained.values()) {
      retained.terminal = false;
      retained.retryable = true;
      retained.attempts = 0;
      retained.generation = -1;
    }
    // End the old authenticated stream; the next cycle resumes this session
    // with the new client and re-posts any retained terminal results.
    this.#abort?.abort();
    this.#wakeRetry?.();
  }

  async #cycle(): Promise<void> {
    const connectionId = this.#newConnectionId();
    const abort = new AbortController();
    this.#abort = abort;
    try {
      const identity = await this.#identity();
      if (!this.#running || abort.signal.aborted) return;
      // During an outage each attempt is quiet: the pane keeps one message.
      if (this.#phase !== "reconnecting") this.#report("registering");
      this.#session = await this.#register(connectionId, identity, abort.signal);
      this.#connectionGeneration += 1;
      const stream = this.#client.events(this.#session.session, connectionId, abort.signal);
      // The relay's `ready` event marks a usable stream: only then is it worth
      // re-posting results the previous connection could not deliver.
      let ready = false;
      for await (const event of stream) {
        if (!this.#running) return;
        switch (event.event) {
          case "ready":
            ready = true;
            this.#reached = true;
            this.#report("connected");
            await this.#flushRetained();
            break;
          case "heartbeat":
            break;
          case "command":
            if (!ready) this.#report("connected");
            ready = true;
            this.#reached = true;
            this.#commands += 1;
            try {
              await this.#handleCommand(event.data, connectionId, abort.signal);
            } finally {
              this.#commands -= 1;
            }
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
  async #register(
    connectionId: string,
    identity: WorkbookIdentity,
    signal: AbortSignal,
  ): Promise<WorkbookSession> {
    const credential = this.#session?.resumeCredential;
    if (credential) {
      try {
        return await this.#client.register(
          {
            connectionId,
            name: identity.name,
            activeSheet: identity.activeSheet,
            resumeCredential: credential,
          },
          signal,
        );
      } catch (error) {
        if (!isResumeRejected(error)) throw error;
        // The proof is no longer valid; results retained for the old session
        // can never be delivered, so they are dropped deliberately.
        this.#session = null;
        this.#retained.clear();
        this.#clearResultRetry();
      }
    }
    return this.#client.register(
      {
        connectionId,
        name: identity.name,
        activeSheet: identity.activeSheet,
      },
      signal,
    );
  }

  async #flushRetained(retryOnly = false): Promise<void> {
    for (const [requestId, retained] of [...this.#retained]) {
      if (retryOnly && (!this.#running || !retained.retryable)) continue;
      await this.#deliver(requestId, retained, this.#abort?.signal);
    }
    this.#report(this.#phase);
  }

  async #handleCommand(data: string, connectionId: string, signal: AbortSignal): Promise<void> {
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
      await this.#client.acknowledge(
        {
          version: protocolVersion,
          id: correlation.id,
          session: correlation.session,
          nonce: correlation.nonce,
          delivery_id: correlation.delivery_id,
          ...(correlation.operation_id === undefined
            ? {}
            : { operation_id: correlation.operation_id }),
        },
        signal,
      );
    } catch {
      // Ignored on purpose: acknowledgement is an optimization, not a gate.
    }
    if (!this.#running || signal.aborted) return;

    const retained = this.#retained.get(correlation.id);
    if (retained) {
      // Already executed. A replay only rotates the transport delivery id, so
      // the stored result is rebound and re-posted without touching Excel.
      retained.envelope.delivery_id = correlation.delivery_id;
      await this.#deliver(correlation.id, retained, signal);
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
    const entry: RetainedResult = {
      envelope,
      retryable: true,
      terminal: false,
      attempts: 0,
      generation: this.#connectionGeneration,
    };
    this.#retained.set(correlation.id, entry);
    this.#report(this.#phase);
    // Disconnect stops network intake, not an already-started Excel command.
    // Its terminal result remains in this pane-lifetime outbox for the next
    // authenticated generation.
    if (!this.#running) return;
    await this.#deliver(correlation.id, entry, signal);
  }

  async #deliver(requestId: string, retained: RetainedResult, signal?: AbortSignal): Promise<void> {
    // The timer, reconnect and replay may all arrive during the same POST.
    while (retained.inFlight) await retained.inFlight;
    if (this.#retained.get(requestId) !== retained) return;
    if (retained.generation !== this.#connectionGeneration && !retained.terminal) {
      retained.generation = this.#connectionGeneration;
      retained.attempts = 0;
      retained.retryable = true;
    }
    if (!retained.retryable) return;
    retained.attempts += 1;
    const envelope = { ...retained.envelope };
    const client = this.#client;
    const delivery = (async () => {
      try {
        await client.postResult(envelope, signal);
        // A late ACK cannot settle a discarded session or a newer delivery.
        if (
          this.#retained.get(requestId) === retained &&
          retained.envelope.delivery_id === envelope.delivery_id
        ) {
          this.#markSettled(requestId);
        }
      } catch (error) {
        if (this.#retained.get(requestId) === retained) {
          const permanent =
            typeof error === "object" &&
            error !== null &&
            "retryable" in error &&
            error.retryable === false;
          retained.terminal = permanent;
          retained.retryable = !permanent && retained.attempts <= this.#resultRetryLimit;
          if (definitiveAccessDenial(error)) this.#failAccess(error);
        }
      }
    })();
    retained.inFlight = delivery;
    try {
      await delivery;
    } finally {
      if (retained.inFlight === delivery) delete retained.inFlight;
      this.#scheduleRetainedRetry();
    }
  }

  #scheduleRetainedRetry(): void {
    if (
      !this.#running ||
      this.#cancelResultRetry ||
      this.#retryingResults ||
      ![...this.#retained.values()].some((entry) => entry.retryable && !entry.inFlight)
    )
      return;
    const delay = Math.min(
      this.#retryMax,
      this.#retryBase * 2 ** Math.min(this.#resultRetryFailures, 10),
    );
    const generation = this.#resultRetryGeneration;
    this.#cancelResultRetry = this.#scheduleResultRetry(() => {
      if (generation !== this.#resultRetryGeneration) return;
      this.#cancelResultRetry = null;
      if (!this.#running) return;
      this.#retryingResults = true;
      void this.#flushRetained(true).finally(() => {
        if (generation !== this.#resultRetryGeneration) return;
        this.#retryingResults = false;
        if (this.#retained.size > 0) this.#resultRetryFailures += 1;
        else this.#resultRetryFailures = 0;
        this.#scheduleRetainedRetry();
      });
    }, delay);
  }

  #clearResultRetry(): void {
    this.#cancelResultRetry?.();
    this.#cancelResultRetry = null;
    this.#resultRetryFailures = 0;
    this.#resultRetryGeneration += 1;
    this.#retryingResults = false;
  }

  #failAccess(error: unknown): void {
    this.#running = false;
    this.#clearResultRetry();
    this.#report("failed", describe(error));
    this.#abort?.abort();
    this.#wakeRetry?.();
  }

  #markSettled(requestId: string): void {
    this.#retained.delete(requestId);
    if (this.#retained.size === 0) this.#clearResultRetry();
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

function definitiveAccessDenial(error: unknown): boolean {
  if (typeof error !== "object" || error === null) return false;
  const candidate = error as { status?: unknown; retryable?: unknown };
  return (candidate.status === 401 || candidate.status === 403) && candidate.retryable === false;
}

function describe(error: unknown): string {
  if (error instanceof Error) return `${error.name}: ${error.message}`;
  return "transport failure";
}
