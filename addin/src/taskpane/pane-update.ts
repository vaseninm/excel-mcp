// An open pane keeps running the code it was loaded with, also after the app
// and its relay were updated. Compare it with the page the relay serves now and
// reload once per new version, only while no workbook command is in progress.

const attemptKey = "excel-live-mcp:pane-update:v1";
const selector = 'script[type="module"][src], link[rel="stylesheet"][href]';

/** The content-hashed files a page loads identify its version. */
export function pageVersion(page: Pick<Document, "querySelectorAll">): string {
  return [...page.querySelectorAll(selector)]
    .map((item) => item.getAttribute("src") ?? item.getAttribute("href") ?? "")
    .filter((path) => /^(\.\/|\/)assets\//.test(path))
    .sort()
    .join("\n");
}

export interface PaneUpdaterOptions {
  /** Version of the running page, taken before anything else is loaded. */
  readonly loaded: string;
  readonly served: () => Promise<string>;
  readonly idle: () => boolean;
  readonly reload: () => void;
  readonly storage: () => Pick<Storage, "getItem" | "setItem">;
  readonly busyRetryMs?: number;
}

export class PaneUpdater {
  readonly #options: PaneUpdaterOptions;
  #checking = false;
  #stopped = false;
  #timer: ReturnType<typeof setTimeout> | null = null;

  constructor(options: PaneUpdaterOptions) {
    this.#options = options;
  }

  /** Never throws: a failed check leaves the working pane as it is. */
  async check(): Promise<void> {
    if (this.#stopped || this.#checking || this.#timer !== null || this.#options.loaded === "")
      return;
    this.#checking = true;
    try {
      const served = await this.#options.served();
      if (served !== "" && served !== this.#options.loaded) this.#reloadWhenIdle(served);
    } catch {
      // The next connection checks again.
    } finally {
      this.#checking = false;
    }
  }

  stop(): void {
    this.#stopped = true;
    if (this.#timer !== null) clearTimeout(this.#timer);
    this.#timer = null;
  }

  #reloadWhenIdle(version: string): void {
    this.#timer = null;
    if (this.#stopped) return;
    if (!this.#options.idle()) {
      this.#timer = setTimeout(
        () => this.#reloadWhenIdle(version),
        this.#options.busyRetryMs ?? 2000,
      );
      return;
    }
    try {
      // A page that is still old after its reload must not reload forever.
      const storage = this.#options.storage();
      if (storage.getItem(attemptKey) === version) return;
      storage.setItem(attemptKey, version);
      if (storage.getItem(attemptKey) !== version) return;
    } catch {
      return;
    }
    this.#stopped = true;
    this.#options.reload();
  }
}
