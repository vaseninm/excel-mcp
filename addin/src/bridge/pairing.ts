/**
 * Pairing credential entered by the user in the taskpane.
 *
 * The secret is never compiled into the bundle, never written into the
 * workbook and never sent anywhere except the `Authorization` header of the
 * local relay. It is deliberately NOT stored in `Office.context.document.settings`:
 * those settings are persisted inside the workbook file and would travel with
 * every copy the user saves or shares. Browser storage is scoped to the relay
 * origin and to this user's Excel WebView profile instead.
 */

export const pairingSecretPrefix = "pair-v1.";

/** 32 random bytes encoded as unpadded base64url, matching the Go host. */
const pairingSecretPattern = /^pair-v1\.[A-Za-z0-9_-]{43}$/;

export const defaultPairingStorageKey = "excel-live-mcp:pairing-secret:v1";

const redacted = "[REDACTED pairing credential]";

export class InvalidPairingSecretError extends Error {
  constructor() {
    // The rejected input is never echoed: it is a credential, possibly a
    // near-miss of the real one.
    super("Pairing secret must look like pair-v1.<43 base64url characters>");
    this.name = "InvalidPairingSecretError";
  }
}

/** Minimal subset of the DOM Storage interface this module depends on. */
export interface PairingCredentialStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

/** Returns true for a syntactically valid relay pairing secret. */
export function isValidPairingSecret(value: unknown): value is string {
  return typeof value === "string" && pairingSecretPattern.test(value);
}

/**
 * Opaque holder for an accepted secret. It exposes the credential only as a
 * ready-made header value, and redacts itself in logs, string interpolation
 * and JSON serialization.
 */
export class PairingCredential {
  readonly #secret: string;

  private constructor(secret: string) {
    this.#secret = secret;
  }

  static parse(raw: unknown): PairingCredential {
    if (!isValidPairingSecret(raw)) throw new InvalidPairingSecretError();
    return new PairingCredential(raw);
  }

  /** Applies the credential to a request without exposing it to the caller. */
  authorize(headers: Headers): void {
    headers.set("Authorization", `Bearer ${this.#secret}`);
  }

  /** Equality check that avoids handing the secret back to compare it. */
  matches(raw: unknown): boolean {
    return isValidPairingSecret(raw) && raw === this.#secret;
  }

  toString(): string {
    return redacted;
  }

  toJSON(): string {
    return redacted;
  }

  get [Symbol.toStringTag](): string {
    return redacted;
  }
}

/**
 * Reads and writes the pairing credential in browser storage.
 *
 * Every storage access is guarded: an Excel WebView can deny storage entirely,
 * and a denied read must leave the taskpane asking for the secret rather than
 * throwing during startup.
 */
export class PairingStore {
  readonly #storage: PairingCredentialStorage | null;
  readonly #key: string;

  constructor(storage: PairingCredentialStorage | null, key: string = defaultPairingStorageKey) {
    this.#storage = storage;
    this.#key = key;
  }

  /** False when this WebView denies storage; pairing then lasts one session. */
  get persistent(): boolean {
    return this.#storage !== null;
  }

  /**
   * Returns the stored credential, or null when absent, unreadable or no
   * longer well-formed. A stored value that fails validation is discarded so a
   * corrupted entry cannot keep the taskpane in a permanently failing state.
   */
  load(): PairingCredential | null {
    if (!this.#storage) return null;
    let stored: string | null = null;
    try {
      stored = this.#storage.getItem(this.#key);
    } catch {
      return null;
    }
    if (stored === null) return null;
    try {
      return PairingCredential.parse(stored);
    } catch {
      this.clear();
      return null;
    }
  }

  /**
   * Validates and stores a secret. The credential is returned even when
   * persistence fails, so a WebView without storage can still pair for the
   * lifetime of the taskpane.
   */
  save(raw: unknown): PairingCredential {
    const credential = PairingCredential.parse(raw);
    if (this.#storage) {
      try {
        this.#storage.setItem(this.#key, raw as string);
      } catch {
        // Quota or a storage-disabled WebView: keep the in-memory credential.
      }
    }
    return credential;
  }

  clear(): void {
    if (!this.#storage) return;
    try {
      this.#storage.removeItem(this.#key);
    } catch {
      // Nothing further to do: the credential is already unusable to us.
    }
  }
}

/**
 * Returns this WebView's local storage, or null when it is unavailable.
 * Accessing `localStorage` itself throws when site data is blocked, so the
 * probe covers the property access as well as a real read.
 */
export function browserPairingStorage(): PairingCredentialStorage | null {
  try {
    const storage = globalThis.localStorage;
    if (!storage) return null;
    const probe = `${defaultPairingStorageKey}:probe`;
    storage.setItem(probe, "1");
    storage.removeItem(probe);
    return storage;
  } catch {
    return null;
  }
}
