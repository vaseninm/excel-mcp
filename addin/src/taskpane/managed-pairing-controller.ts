import type { BootstrapClient, PanelRequestReply } from "../bridge/bootstrap-client";
import {
  BootstrapError,
  type BootstrapErrorCode,
  type BootstrapLaunch,
  type ManagedCredentialStore,
  type ScopedCredential,
} from "../bridge/managed-pairing";
import { OutageBackoff } from "../bridge/outage-backoff";

export type ManagedPairingPhase =
  | "checking"
  | "enrolling"
  | "ready"
  | "waiting-for-relay"
  | "waiting-for-approval"
  | "repair-required"
  | "stopped";
export interface ManagedPairingState {
  readonly phase: ManagedPairingPhase;
  readonly message: string;
  readonly persistent: boolean;
  readonly reason?: BootstrapErrorCode | "revoked" | "missing-invitation";
  /** The owner compares it with the setup app; absent while another panel asks. */
  readonly code?: string;
}
export interface ManagedPairingOptions {
  readonly launch: BootstrapLaunch;
  readonly store: ManagedCredentialStore;
  readonly client: BootstrapClient;
  readonly crypto: Pick<Crypto, "getRandomValues"> | null;
  readonly onState: (state: ManagedPairingState) => void;
  readonly onReady: (credential: ScopedCredential) => void;
  readonly retryMs?: number;
  readonly recheckMs?: number;
  readonly askMs?: number;
}

const repair = "Откройте приложение Excel MCP на компьютере и нажмите «Починить подключение».";
// Excel reads a new invitation only when it starts.
const repairKey = `${repair} Затем сохраните книги, полностью закройте Excel (на Mac — ⌘Q) и откройте его снова.`;
const repairMessages: Record<string, string> = {
  "history-blocked": `Excel не дал безопасно завершить подключение. ${repair}`,
  "storage-unavailable":
    "Excel не разрешил сохранить ключ подключения. Перезапустите Excel и откройте панель снова.",
  "storage-conflict":
    "Подключение изменилось в другой панели Excel MCP. Закройте лишнюю панель и нажмите «Проверить связь».",
  "invalid-credential": `Сохранённый ключ повреждён. ${repairKey}`,
  "crypto-unavailable": `Excel не дал создать ключ подключения. ${repair}`,
  "unsupported-origin": `Панель открыта с неподходящего адреса. ${repair}`,
  "invalid-launch": `Приглашение не подошло. ${repairKey}`,
  "invitation-denied": `Приглашение истекло или уже использовано. ${repairKey}`,
  "credential-denied": `Служба Excel MCP не узнала сохранённый ключ. ${repairKey}`,
  revoked: `Ключ этой надстройки отозван. ${repairKey}`,
  "missing-invitation": `Эта панель ещё не подключена. ${repairKey}`,
  "limit-reached":
    "Служба Excel MCP больше не принимает новые подключения: их было слишком много. Сохраните журнал: в приложении Excel MCP нажмите жучка внизу окна.",
  "invalid-response": `Служба Excel MCP ответила неправильно. ${repair}`,
};

const refusedReasons = new Set(["revoked", "credential-denied"]);
const replaceMessage =
  "Сохранённый ключ больше не действует. Нажмите «Подключить заново» и, если панель покажет код, подтвердите его в приложении Excel MCP.";
const approvalMessage =
  "Откройте приложение Excel MCP на компьютере, сверьте код и нажмите «Подключить». Excel перезапускать не нужно.";
const busyMessage =
  "Сейчас подключения ждёт другая панель Excel. Сначала подтвердите или закройте её, затем код появится здесь.";
/** Short outages keep the shown code; a dead service must not hide behind it. */
const askMisses = 3;

/**
 * Only for a service from before codes: another book may save a key at any
 * time, and the setup app learns from these repeats that a panel is open.
 */
const recheckedReasons = new Set(["invitation-denied", "missing-invitation"]);

/** Problems that another check from this same pane can actually clear. */
const retryableReasons = new Set(["storage-conflict", "storage-unavailable", "invalid-response"]);

export class ManagedPairingController {
  readonly #options: ManagedPairingOptions;
  #launch: BootstrapLaunch;
  #abort: AbortController | null = null;
  #attempt: Promise<void> | null = null;
  #timer: ReturnType<typeof setTimeout> | null = null;
  #stopped = false;
  #revision = 0;
  readonly #backoff: OutageBackoff;
  /** The saved key last checked; replaced only by an explicit press. */
  #checked: ScopedCredential | null = null;
  /** The question now on screen: its code, or "busy". */
  #asked: string | null = null;
  #misses = 0;
  constructor(options: ManagedPairingOptions) {
    this.#options = options;
    this.#launch = options.launch;
    this.#backoff = new OutageBackoff(options.retryMs ?? 1000, 15_000);
  }
  start(quiet = false): Promise<void> {
    if (this.#stopped) return Promise.resolve();
    if (this.#attempt) return this.#attempt;
    if (this.#timer !== null) clearTimeout(this.#timer);
    this.#timer = null;
    const revision = this.#revision;
    this.#abort = new AbortController();
    this.#attempt = this.#run(revision, this.#abort.signal, quiet).finally(() => {
      this.#attempt = null;
      this.#abort = null;
    });
    return this.#attempt;
  }
  /** False when pressing "check" could only repeat the same refusal. */
  canRetry(state: ManagedPairingState): boolean {
    if (this.#stopped || ["stopped", "ready", "waiting-for-approval"].includes(state.phase))
      return false;
    return state.phase !== "repair-required" || retryableReasons.has(state.reason ?? "");
  }
  /** Only the person replaces a refused key; the panel never does it by itself. */
  canReplaceKey(state: ManagedPairingState): boolean {
    return (
      !this.#stopped &&
      state.phase === "repair-required" &&
      refusedReasons.has(state.reason ?? "") &&
      this.#checked !== null
    );
  }
  replaceKey(): Promise<void> {
    const refused = this.#checked;
    // A quiet repeat may be under way at the moment of the press.
    if (this.#attempt) return this.#attempt.then(() => this.replaceKey());
    if (this.#stopped || !refused) return Promise.resolve();
    try {
      this.#options.store.discard(refused);
    } catch {
      this.#repair("storage-unavailable");
      return Promise.resolve();
    }
    this.#checked = null;
    return this.start();
  }
  stop(): void {
    this.#stopped = true;
    this.#revision++;
    this.#abort?.abort();
    if (this.#timer !== null) clearTimeout(this.#timer);
    this.#timer = null;
  }
  forget(): void {
    this.stop();
    try {
      this.#options.store.forget();
      this.#emit({
        phase: "stopped",
        message:
          "Ключ удалён из Excel на этом компьютере. Это не отзыв ключа в службе. Чтобы подключиться снова, нажмите кнопку и подтвердите код в приложении Excel MCP.",
        persistent: false,
      });
    } catch {
      this.#repair("storage-unavailable");
    }
  }
  /** The way back after `forget`: a new key, connected like any other. */
  resume(): Promise<void> {
    if (this.#attempt) return this.#attempt.then(() => this.resume());
    this.#stopped = false;
    this.#checked = null;
    return this.start();
  }
  #alive(revision: number): boolean {
    return !this.#stopped && this.#revision === revision;
  }
  #emit(state: ManagedPairingState): void {
    if (state.phase !== "waiting-for-approval") this.#asked = null;
    this.#options.onState(state);
  }
  #repair(reason: BootstrapErrorCode | "revoked" | "missing-invitation"): void {
    const replaceable = refusedReasons.has(reason) && this.#checked !== null;
    this.#emit({
      phase: "repair-required",
      message: replaceable ? replaceMessage : (repairMessages[reason] ?? repair),
      persistent: false,
      reason,
    });
    if (this.#stopped || !recheckedReasons.has(reason)) return;
    this.#timer = setTimeout(() => {
      this.#timer = null;
      void this.start(true);
    }, this.#options.recheckMs ?? 30_000);
  }
  /** Shows the code of this key and repeats quietly until the owner decides. */
  async #ask(
    revision: number,
    signal: AbortSignal,
    pending: ScopedCredential,
    otherwise: "invitation-denied" | "invalid-launch" | "missing-invitation",
  ): Promise<void> {
    this.#checked = pending;
    let reply: PanelRequestReply;
    try {
      reply = await this.#options.client.request(pending, signal);
    } catch (error) {
      if (!(error instanceof BootstrapError) || error.code !== "request-unsupported") throw error;
      if (this.#alive(revision)) this.#repair(otherwise);
      return;
    }
    if (!this.#alive(revision)) return;
    this.#launch = { state: "none" }; // A refused invitation stays refused.
    this.#misses = 0;
    if (reply.status === "valid") {
      this.#options.store.promote(pending);
      this.#ready(pending);
      return;
    }
    const code = reply.status === "waiting" ? reply.code : undefined;
    if (this.#asked !== (code ?? "busy")) {
      this.#asked = code ?? "busy";
      this.#emit({
        phase: "waiting-for-approval",
        message: code ? approvalMessage : busyMessage,
        persistent: false,
        ...(code ? { code } : {}),
      });
    }
    this.#askAgain();
  }
  #askAgain(): void {
    this.#timer = setTimeout(() => {
      this.#timer = null;
      void this.start(true);
    }, this.#options.askMs ?? 5000);
  }
  async #run(revision: number, signal: AbortSignal, quiet: boolean): Promise<void> {
    try {
      if (this.#launch.state === "history-blocked") throw new BootstrapError("history-blocked");
      if (!quiet)
        this.#emit({
          phase: "checking",
          message: "Проверка сохранённого подключения…",
          persistent: false,
        });
      const active = this.#options.store.active();
      this.#checked = active;
      if (active) {
        const status = await this.#options.client.status(active, signal);
        if (!this.#alive(revision)) return;
        if (status === "revoked") {
          this.#repair("revoked");
          return;
        }
        this.#ready(active);
        return;
      }
      let pending = this.#options.store.pending();
      // While a code is shown, the request itself tells that it was approved.
      if (pending && this.#asked === null) {
        this.#checked = pending;
        try {
          const status = await this.#options.client.status(pending, signal);
          if (!this.#alive(revision)) return;
          if (status === "revoked") {
            this.#repair("revoked");
            return;
          }
          this.#options.store.promote(pending);
          this.#ready(pending);
          return;
        } catch (error) {
          if (!(error instanceof BootstrapError) || error.code !== "credential-denied") throw error;
        }
      }
      pending ??= this.#options.store.prepare(this.#options.crypto);
      this.#options.store.assertPending(pending);
      if (this.#launch.state !== "invitation") {
        await this.#ask(
          revision,
          signal,
          pending,
          this.#launch.state === "invalid-launch" ? "invalid-launch" : "missing-invitation",
        );
        return;
      }
      if (!quiet)
        this.#emit({
          phase: "enrolling",
          message: "Автоматическое подключение надстройки…",
          persistent: false,
        });
      try {
        await this.#options.client.redeem(this.#launch.invitation, pending, signal);
      } catch (error) {
        if (!this.#alive(revision)) return;
        if (
          !(error instanceof BootstrapError) ||
          !["invitation-denied", "relay-unavailable"].includes(error.code)
        )
          throw error;
        // Lost durable success or a simultaneous same-identity redemption is
        // recovered by status, never by generating another permanent key.
        try {
          const status = await this.#options.client.status(pending, signal);
          if (!this.#alive(revision)) return;
          if (status === "revoked") {
            this.#repair("revoked");
            return;
          }
        } catch (statusError) {
          if (!(statusError instanceof BootstrapError) || statusError.code !== "credential-denied")
            throw statusError;
          if (error.code !== "invitation-denied") throw error;
          if (this.#alive(revision))
            await this.#ask(revision, signal, pending, "invitation-denied");
          return;
        }
      }
      if (!this.#alive(revision)) return;
      this.#options.store.promote(pending);
      this.#ready(pending);
    } catch (error) {
      if (!this.#alive(revision)) return;
      const reason = error instanceof BootstrapError ? error.code : "invalid-response";
      if (reason === "cancelled") return;
      if (reason === "relay-unavailable" && this.#asked !== null && ++this.#misses < askMisses) {
        this.#askAgain();
      } else if (reason === "relay-unavailable") {
        this.#emit({
          phase: "waiting-for-relay",
          message:
            "Служба Excel MCP пока не отвечает. Проверка повторяется сама и не меняет книгу.",
          persistent: false,
          reason,
        });
        this.#timer = setTimeout(() => {
          this.#timer = null;
          void this.start(true);
        }, this.#backoff.next());
      } else this.#repair(reason);
    }
  }
  #ready(credential: ScopedCredential): void {
    this.#launch = { state: "none" };
    this.#backoff.reset();
    this.#emit({
      phase: "ready",
      message: "Ключ надстройки проверен и сохранён в этом профиле Excel.",
      persistent: true,
    });
    this.#options.onReady(credential);
  }
}
