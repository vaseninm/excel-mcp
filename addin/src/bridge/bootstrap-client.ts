import { BootstrapError, type BootstrapInvitation, type ScopedCredential } from "./managed-pairing";

export const enrollmentPath = "/v1/bootstrap/enroll";
export const enrollmentStatusPath = "/v1/bootstrap/status";
export const panelRequestPath = "/v1/bootstrap/request";
const responseLimit = 512;

export function managedOrigin(origin: string): boolean {
  const match = /^https:\/\/127\.0\.0\.1:([1-9][0-9]{0,4})$/.exec(origin);
  return match !== null && Number(match[1]) >= 1024 && Number(match[1]) <= 65535;
}

/** "waiting" carries the code its owner compares in the Mac app. */
export type PanelRequestReply =
  | { readonly status: "waiting"; readonly code: string }
  | { readonly status: "valid" | "busy" };

export class BootstrapClient {
  readonly #origin: string;
  readonly #fetch: typeof fetch;
  readonly #timeout: number;
  constructor(origin: string, fetcher: typeof fetch = globalThis.fetch, timeoutMs = 8000) {
    if (!managedOrigin(origin)) throw new BootstrapError("unsupported-origin");
    if (!Number.isInteger(timeoutMs) || timeoutMs < 1 || timeoutMs > 8000)
      throw new BootstrapError("invalid-response");
    this.#origin = origin;
    this.#fetch = fetcher.bind(globalThis);
    this.#timeout = timeoutMs;
  }
  async status(credential: ScopedCredential, signal?: AbortSignal): Promise<"valid" | "revoked"> {
    const headers = new Headers({ "Content-Type": "application/json", Accept: "application/json" });
    credential.authorize(headers);
    const status = plainStatus(
      await this.#post(enrollmentStatusPath, `{"version":1}`, headers, signal),
    );
    if (status !== "valid" && status !== "revoked") throw new BootstrapError("invalid-response");
    return status;
  }
  async redeem(
    invitation: BootstrapInvitation,
    credential: ScopedCredential,
    signal?: AbortSignal,
  ): Promise<void> {
    const status = plainStatus(
      await this.#post(
        enrollmentPath,
        credential.enrollmentBody(invitation),
        new Headers({ "Content-Type": "application/json", Accept: "application/json" }),
        signal,
      ),
    );
    if (status !== "ok") throw new BootstrapError("invalid-response");
  }
  /** Asks the owner to connect this key. It grants nothing by itself. */
  async request(credential: ScopedCredential, signal?: AbortSignal): Promise<PanelRequestReply> {
    const raw = await this.#post(
      panelRequestPath,
      credential.requestBody(),
      new Headers({ "Content-Type": "application/json", Accept: "application/json" }),
      signal,
    );
    const match =
      /^\s*\{\s*"version"\s*:\s*1\s*,\s*"status"\s*:\s*"(?:waiting"\s*,\s*"code"\s*:\s*"([0-9]{4})|(valid|busy))"\s*\}\s*$/.exec(
        raw,
      );
    if (match?.[1]) return { status: "waiting", code: match[1] };
    if (match?.[2]) return { status: match[2] === "valid" ? "valid" : "busy" };
    throw new BootstrapError("invalid-response");
  }
  async #post(path: string, body: string, headers: Headers, signal?: AbortSignal): Promise<string> {
    if (signal?.aborted) throw new BootstrapError("cancelled");
    const abort = new AbortController();
    const cancel = () => abort.abort(new BootstrapError("cancelled"));
    signal?.addEventListener("abort", cancel, { once: true });
    const timer = setTimeout(
      () => abort.abort(new BootstrapError("relay-unavailable")),
      this.#timeout,
    );
    let reader: ReadableStreamDefaultReader<Uint8Array> | undefined;
    let onAbort: (() => void) | undefined;
    const interrupted = new Promise<never>((_, reject) => {
      onAbort = () => reject(abort.signal.reason);
      abort.signal.addEventListener("abort", onAbort, { once: true });
    });
    const exchange = async (): Promise<string> => {
      const response = await this.#fetch(this.#origin + path, {
        method: "POST",
        headers,
        body,
        signal: abort.signal,
        credentials: "omit",
        // WebKit sends Origin: null for same-origin mode with no-referrer.
        // CORS mode preserves the browser Origin; the relay still requires an exact match.
        mode: "cors",
        redirect: "error",
        cache: "no-store",
        referrerPolicy: "no-referrer",
      });
      if (abort.signal.aborted) throw abort.signal.reason;
      if (response.status === 401 || response.status === 403) {
        void response.body?.cancel().catch(() => {});
        throw new BootstrapError(
          path === enrollmentPath ? "invitation-denied" : "credential-denied",
        );
      }
      if (path === panelRequestPath && [404, 405, 409].includes(response.status)) {
        void response.body?.cancel().catch(() => {});
        // A service from before codes does not know this path.
        throw new BootstrapError(response.status === 409 ? "limit-reached" : "request-unsupported");
      }
      if (response.status === 429 || response.status >= 500) {
        void response.body?.cancel().catch(() => {});
        throw new BootstrapError("relay-unavailable");
      }
      if (
        !response.ok ||
        !/^application\/json(?:;|$)/i.test(response.headers.get("Content-Type") ?? "") ||
        !response.body
      ) {
        void response.body?.cancel().catch(() => {});
        throw new BootstrapError("invalid-response");
      }
      const announced = response.headers.get("Content-Length");
      if (
        announced !== null &&
        (!/^[0-9]+$/.test(announced) || Number(announced) > responseLimit)
      ) {
        void response.body.cancel().catch(() => {});
        throw new BootstrapError("invalid-response");
      }
      reader = response.body.getReader();
      const decoder = new TextDecoder("utf-8", { fatal: true });
      let raw = "",
        bytes = 0;
      for (;;) {
        const chunk = await reader.read();
        if (chunk.done) break;
        bytes += chunk.value.byteLength;
        if (bytes > responseLimit) {
          void reader.cancel().catch(() => {});
          throw new BootstrapError("invalid-response");
        }
        try {
          raw += decoder.decode(chunk.value, { stream: true });
        } catch {
          throw new BootstrapError("invalid-response");
        }
      }
      try {
        raw += decoder.decode();
      } catch {
        throw new BootstrapError("invalid-response");
      }
      return raw;
    };
    try {
      return await Promise.race([exchange(), interrupted]);
    } catch (error) {
      if (error instanceof BootstrapError) throw error;
      throw new BootstrapError("relay-unavailable");
    } finally {
      clearTimeout(timer);
      signal?.removeEventListener("abort", cancel);
      if (onAbort) abort.signal.removeEventListener("abort", onAbort);
      void reader?.cancel().catch(() => {});
    }
  }
}

// The small flat response accepts either field order, but no duplicate,
// unknown, escaped/aliased fields, unsupported version or trailing JSON.
function plainStatus(raw: string): string {
  const match =
    /^\s*\{\s*(?:"version"\s*:\s*1\s*,\s*"status"\s*:\s*"(ok|valid|revoked)"|"status"\s*:\s*"(ok|valid|revoked)"\s*,\s*"version"\s*:\s*1)\s*\}\s*$/.exec(
      raw,
    );
  const status = match?.[1] ?? match?.[2];
  if (!status) throw new BootstrapError("invalid-response");
  return status;
}
