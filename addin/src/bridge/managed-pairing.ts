/** Scoped credentials are distinct from advanced/manual owner pairing. */
import type { PairingCredentialStorage } from "./pairing";

export interface RelayCredential {
  readonly transportScope?: "addin";
  authorize(headers: Headers): void;
}

export const scopedCredentialStorageKey = "excel-live-mcp:addin-credential:v1";
export const pendingCredentialStorageKey = "excel-live-mcp:addin-pending:v1";

export type BootstrapErrorCode =
  | "invalid-launch"
  | "history-blocked"
  | "invalid-credential"
  | "storage-unavailable"
  | "storage-conflict"
  | "crypto-unavailable"
  | "unsupported-origin"
  | "credential-denied"
  | "invitation-denied"
  | "request-unsupported"
  | "limit-reached"
  | "relay-unavailable"
  | "invalid-response"
  | "cancelled";

export class BootstrapError extends Error {
  readonly code: BootstrapErrorCode;
  constructor(code: BootstrapErrorCode) {
    // Never include input, response contents, URLs or native exception text.
    super(`Add-in setup: ${code}`);
    this.name = "BootstrapError";
    this.code = code;
  }
}

function token(value: unknown, prefix: string): value is string {
  return (
    typeof value === "string" &&
    value.startsWith(prefix) &&
    // Canonical unpadded base64url for exactly 32 bytes (two unused bits).
    /^[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(value.slice(prefix.length))
  );
}

export class ScopedCredential implements RelayCredential {
  readonly transportScope = "addin" as const;
  readonly #value: string;
  private constructor(value: string) {
    this.#value = value;
  }
  static parse(value: unknown): ScopedCredential {
    if (!token(value, "addin-v1.")) throw new BootstrapError("invalid-credential");
    return new ScopedCredential(value);
  }
  static generate(crypto: Pick<Crypto, "getRandomValues"> | null): ScopedCredential {
    try {
      if (!crypto || typeof crypto.getRandomValues !== "function") throw new Error();
      const bytes = new Uint8Array(32);
      crypto.getRandomValues(bytes);
      const encoded = btoa(String.fromCharCode(...bytes))
        .replace(/\+/g, "-")
        .replace(/\//g, "_")
        .replace(/=+$/, "");
      return ScopedCredential.parse(`addin-v1.${encoded}`);
    } catch {
      throw new BootstrapError("crypto-unavailable");
    }
  }
  authorize(headers: Headers): void {
    headers.set("Authorization", `Bearer ${this.#value}`);
  }
  matches(value: unknown): boolean {
    return value === this.#value;
  }
  /** Only private profile storage and the bounded enrollment POST receive raw bytes. */
  persist(storage: PairingCredentialStorage, key: string): void {
    storage.setItem(key, this.#value);
  }
  enrollmentBody(invitation: BootstrapInvitation): string {
    return invitation.body(this.#value);
  }
  requestBody(): string {
    return JSON.stringify({ version: 1, credential: this.#value });
  }
  toString(): string {
    return "[REDACTED Add-in credential]";
  }
  toJSON(): string {
    return this.toString();
  }
  get [Symbol.toStringTag](): string {
    return this.toString();
  }
}

export class BootstrapInvitation {
  readonly #value: string;
  private constructor(value: string) {
    this.#value = value;
  }
  static parse(value: unknown): BootstrapInvitation {
    if (!token(value, "invite-v1.")) throw new BootstrapError("invalid-launch");
    return new BootstrapInvitation(value);
  }
  body(credential: string): string {
    return JSON.stringify({ version: 1, invitation: this.#value, credential });
  }
  toString(): string {
    return "[REDACTED setup invitation]";
  }
  toJSON(): string {
    return this.toString();
  }
  get [Symbol.toStringTag](): string {
    return this.toString();
  }
}

export type BootstrapLaunch =
  | { readonly state: "none" }
  | { readonly state: "invalid-launch" | "history-blocked" }
  | { readonly state: "invitation"; readonly invitation: BootstrapInvitation };

export type EarlyBootstrapCapture = (receive: (state: string, value: string) => void) => void;

declare global {
  interface Window {
    __excelLiveMcpTakeBootstrap?: EarlyBootstrapCapture;
  }
}

/** The HTML captures/clears the fragment synchronously BEFORE Office.js loads. */
export function takeBootstrapLaunch(capture: EarlyBootstrapCapture | undefined): BootstrapLaunch {
  let launch: BootstrapLaunch = { state: "invalid-launch" };
  if (!capture) return launch;
  try {
    capture((state, value) => {
      if (state === "none") launch = { state: "none" };
      else if (state === "history-blocked") launch = { state: "history-blocked" };
      else if (state === "invitation")
        launch = { state: "invitation", invitation: BootstrapInvitation.parse(value) };
    });
  } catch {
    return { state: "invalid-launch" };
  }
  return launch;
}

export class ManagedCredentialStore {
  readonly #storage: () => PairingCredentialStorage | null;
  constructor(storage: () => PairingCredentialStorage | null) {
    this.#storage = storage;
  }
  #profile(): PairingCredentialStorage {
    try {
      const profile = this.#storage();
      if (profile) return profile;
    } catch {
      /* Do not expose native storage exception text. */
    }
    throw new BootstrapError("storage-unavailable");
  }
  #load(key: string): ScopedCredential | null {
    try {
      const profile = this.#profile();
      const value = profile.getItem(key);
      if (value !== profile.getItem(key)) throw new BootstrapError("storage-conflict");
      return value === null ? null : ScopedCredential.parse(value);
    } catch (error) {
      if (error instanceof BootstrapError) throw error;
      throw new BootstrapError("storage-unavailable");
    }
  }
  active(): ScopedCredential | null {
    return this.#load(scopedCredentialStorageKey);
  }
  pending(): ScopedCredential | null {
    return this.#load(pendingCredentialStorageKey);
  }
  #write(key: string, credential: ScopedCredential): void {
    try {
      const profile = this.#profile();
      const existing = profile.getItem(key);
      if (existing !== null && !credential.matches(existing))
        throw new BootstrapError("storage-conflict");
      credential.persist(profile, key);
      if (!credential.matches(profile.getItem(key)))
        throw new BootstrapError("storage-unavailable");
    } catch (error) {
      if (error instanceof BootstrapError) throw error;
      throw new BootstrapError("storage-unavailable");
    }
  }
  prepare(crypto: Pick<Crypto, "getRandomValues"> | null): ScopedCredential {
    const current = this.pending();
    if (current) return current;
    const created = ScopedCredential.generate(crypto);
    this.#write(pendingCredentialStorageKey, created);
    return created;
  }
  assertPending(credential: ScopedCredential): void {
    const current = this.pending();
    if (!current || !sameCredential(current, credential))
      throw new BootstrapError("storage-conflict");
  }
  promote(credential: ScopedCredential): void {
    this.#write(scopedCredentialStorageKey, credential);
    const profile = this.#profile();
    try {
      // A different pane's pending claim is not ours to erase. An active
      // verified identity takes precedence over any stale pending claim.
      if (credential.matches(profile.getItem(pendingCredentialStorageKey))) {
        profile.removeItem(pendingCredentialStorageKey);
        if (profile.getItem(pendingCredentialStorageKey) !== null) throw new Error();
      }
    } catch {
      throw new BootstrapError("storage-unavailable");
    }
  }
  /** Remove only this refused key; a newer key from another pane stays. */
  discard(refused: ScopedCredential): void {
    try {
      const profile = this.#profile();
      for (const key of [scopedCredentialStorageKey, pendingCredentialStorageKey]) {
        if (!refused.matches(profile.getItem(key))) continue;
        profile.removeItem(key);
        if (profile.getItem(key) !== null) throw new Error();
      }
    } catch {
      throw new BootstrapError("storage-unavailable");
    }
  }
  forget(): void {
    try {
      const profile = this.#profile();
      for (const key of [scopedCredentialStorageKey, pendingCredentialStorageKey]) {
        profile.removeItem(key);
        if (profile.getItem(key) !== null) throw new Error();
      }
    } catch {
      throw new BootstrapError("storage-unavailable");
    }
  }
}

function sameCredential(left: ScopedCredential, right: ScopedCredential): boolean {
  const headers = new Headers();
  left.authorize(headers);
  const other = new Headers();
  right.authorize(other);
  return headers.get("Authorization") === other.get("Authorization");
}
