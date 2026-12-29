/**
 * Non-secret, integration-only probe for the setup feasibility gate.
 * It never pairs, contacts the relay, calls Excel.run, or reads workbook data.
 * The main entry imports this module only with the explicit setup probe flag.
 */
export const setupProbeMarker = "excel-live-mcp-setup-probe-v1";
export const setupProbeStorageKey = "excel-live-mcp:setup-probe:v1";

type Marker = "marker_a" | "marker_b";
type FragmentState = Marker | "missing" | "unexpected";
type StorageState = "written" | "reused" | "unavailable" | "unexpected" | "readback_failed";

export interface SetupProbeStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export interface SetupProbeEnvironment {
  readonly location: Pick<Location, "hash" | "pathname" | "search">;
  readonly history: Pick<History, "replaceState">;
  readonly storage: () => SetupProbeStorage | null;
  readonly excelRuntimeAvailable: boolean;
}

export interface SetupProbeReport {
  readonly probe: typeof setupProbeMarker;
  readonly fragment: FragmentState;
  readonly history: "cleared" | "blocked";
  readonly storage: StorageState;
  readonly previous_marker: Marker | "missing" | "unexpected";
  readonly readback: Marker | "missing" | "unexpected";
  readonly excel_runtime_available: boolean;
}

function parseMarker(fragment: string): FragmentState {
  // Only two fixed, public literals are accepted. Unknown fragment contents
  // (including credentials accidentally supplied to this page) are not echoed.
  if (!fragment) return "missing";
  if (fragment === `#setup-probe=${setupProbeMarker}.a`) return "marker_a";
  if (fragment === `#setup-probe=${setupProbeMarker}.b`) return "marker_b";
  return "unexpected";
}

function storedMarker(value: string | null): Marker | "missing" | "unexpected" {
  if (value === null) return "missing";
  if (value === "marker_a" || value === "marker_b") return value;
  return "unexpected";
}

export function runSetupIntegrationProbe(environment: SetupProbeEnvironment): SetupProbeReport {
  const fragment = parseMarker(environment.location.hash);
  let history: SetupProbeReport["history"] = "blocked";
  try {
    if (environment.location.hash) {
      environment.history.replaceState(
        null,
        "",
        environment.location.pathname + environment.location.search,
      );
    }
    if (!environment.location.hash) history = "cleared";
  } catch {
    // Exception text may contain the full URL. Report only the fixed status.
  }

  let storage: StorageState = "unavailable";
  let previous: SetupProbeReport["previous_marker"] = "missing";
  let readback: SetupProbeReport["readback"] = "missing";
  // Do not touch profile storage unless URL cleanup succeeded.
  if (history === "cleared") {
    try {
      const profile = environment.storage();
      if (profile) {
        previous = storedMarker(profile.getItem(setupProbeStorageKey));
        if (previous === "unexpected") {
          // Even this test's own key is not overwritten if its content differs.
          storage = "unexpected";
          readback = "unexpected";
        } else if (previous !== "missing") {
          readback = storedMarker(profile.getItem(setupProbeStorageKey));
          storage = readback === previous ? "reused" : "readback_failed";
        } else if (fragment === "marker_a" || fragment === "marker_b") {
          profile.setItem(setupProbeStorageKey, fragment);
          readback = storedMarker(profile.getItem(setupProbeStorageKey));
          storage = readback === fragment ? "written" : "readback_failed";
        } else {
          readback = "missing";
          storage = "readback_failed";
        }
      }
    } catch {
      storage = "unavailable";
    }
  }
  return {
    probe: setupProbeMarker,
    fragment,
    history,
    storage,
    previous_marker: previous,
    readback,
    excel_runtime_available: environment.excelRuntimeAvailable,
  };
}

export function clearSetupProbeMarker(
  storage: () => SetupProbeStorage | null,
): "cleared" | "blocked" | "unexpected" {
  try {
    const profile = storage();
    if (!profile) return "blocked";
    if (storedMarker(profile.getItem(setupProbeStorageKey)) === "unexpected") return "unexpected";
    profile.removeItem(setupProbeStorageKey);
    return profile.getItem(setupProbeStorageKey) === null ? "cleared" : "blocked";
  } catch {
    return "blocked";
  }
}

/** Replaces the normal taskpane so a diagnostic launch cannot start transport. */
export function mountSetupIntegrationProbe(): void {
  const storage = (): SetupProbeStorage | null => window.localStorage;
  const report = runSetupIntegrationProbe({
    location: window.location,
    history: window.history,
    storage,
    excelRuntimeAvailable: typeof Excel !== "undefined" && typeof Excel.run === "function",
  });
  const main = document.createElement("main");
  main.className = "taskpane";
  const title = document.createElement("h1");
  title.textContent = "Excel MCP: setup probe";
  const notice = document.createElement("p");
  notice.textContent = "Тестовая панель: книга не читается, relay не подключается, ключей нет.";
  const output = document.createElement("pre");
  output.id = "setup-probe-report";
  output.setAttribute("aria-label", "Результат теста настройки");
  output.style.whiteSpace = "pre-wrap";
  output.textContent = JSON.stringify(report, null, 2);
  const clear = document.createElement("button");
  clear.type = "button";
  clear.textContent = "Удалить только тестовый маркер";
  const cleanup = document.createElement("p");
  cleanup.setAttribute("role", "status");
  clear.addEventListener("click", () => {
    cleanup.textContent = `test_marker_cleanup: ${clearSetupProbeMarker(storage)}`;
  });
  main.append(title, notice, output, clear, cleanup);
  document.body.replaceChildren(main);
}
