import assert from "node:assert/strict";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { build } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));
const moduleBuild = await build({
  root,
  logLevel: "silent",
  build: {
    write: false,
    ssr: fileURLToPath(new URL("../src/taskpane/setup-integration-probe.ts", import.meta.url)),
    rollupOptions: { output: { format: "es" } },
  },
});
const chunk = moduleBuild.output.find((entry) => entry.type === "chunk" && entry.isEntry);
assert.ok(chunk);
const probe = await import(
  `data:text/javascript;base64,${Buffer.from(chunk.code).toString("base64")}`
);

function memoryStorage(initial = {}) {
  const entries = new Map(Object.entries(initial));
  const touched = [];
  return {
    entries,
    touched,
    getItem(key) {
      touched.push(key);
      return entries.get(key) ?? null;
    },
    setItem(key, value) {
      touched.push(key);
      entries.set(key, value);
    },
    removeItem(key) {
      touched.push(key);
      entries.delete(key);
    },
  };
}

function environment(marker = "a", storage = memoryStorage()) {
  const location = {
    pathname: "/taskpane.html",
    search: "?diagnostic=1",
    hash: marker === null ? "" : `#setup-probe=${probe.setupProbeMarker}.${marker}`,
  };
  const calls = [];
  return {
    calls,
    location,
    history: {
      replaceState(...args) {
        calls.push(args);
        location.hash = "";
      },
    },
    storage: () => storage,
    excelRuntimeAvailable: true,
  };
}

test("fixed first-launch marker is consumed before writing and verified by read-back", () => {
  const storage = memoryStorage({ "unrelated-key": "leave me" });
  const env = environment("a", storage);
  const report = probe.runSetupIntegrationProbe(env);
  assert.deepEqual(report, {
    probe: probe.setupProbeMarker,
    fragment: "marker_a",
    history: "cleared",
    storage: "written",
    previous_marker: "missing",
    readback: "marker_a",
    excel_runtime_available: true,
  });
  assert.deepEqual(env.calls, [[null, "", "/taskpane.html?diagnostic=1"]]);
  assert.equal(storage.entries.get("unrelated-key"), "leave me");
  assert.ok(storage.touched.every((key) => key === probe.setupProbeStorageKey));
});

test("another taskpane sees marker A while receiving refreshed manifest marker B", () => {
  const storage = memoryStorage();
  probe.runSetupIntegrationProbe(environment("a", storage));
  const report = probe.runSetupIntegrationProbe(environment("b", storage));
  assert.equal(report.fragment, "marker_b");
  assert.equal(report.previous_marker, "marker_a");
  assert.equal(report.readback, "marker_a");
  assert.equal(report.storage, "reused");
});

test("a reload without fragment can report the already-retained marker", () => {
  const storage = memoryStorage({ [probe.setupProbeStorageKey]: "marker_a" });
  const env = environment(null, storage);
  const report = probe.runSetupIntegrationProbe(env);
  assert.equal(report.fragment, "missing");
  assert.equal(report.storage, "reused");
  assert.deepEqual(env.calls, []);
});

test("unexpected or credential-shaped fragments are never echoed or stored", () => {
  for (const fragment of ["#bootstrap=do-not-echo", "#setup-probe=unknown", "#a=1&b=2"]) {
    const storage = memoryStorage();
    const env = environment(null, storage);
    env.location.hash = fragment;
    const report = probe.runSetupIntegrationProbe(env);
    assert.equal(report.fragment, "unexpected");
    assert.equal(report.history, "cleared");
    assert.equal(storage.entries.size, 0);
    assert.ok(!JSON.stringify(report).includes(fragment));
  }
});

test("blocked or ineffective history cleanup prevents storage access", () => {
  for (const replaceState of [
    () => {
      throw new Error("secret URL must not escape");
    },
    () => {},
  ]) {
    const storage = memoryStorage();
    const env = environment("a", storage);
    env.history.replaceState = replaceState;
    const report = probe.runSetupIntegrationProbe(env);
    assert.equal(report.history, "blocked");
    assert.equal(storage.touched.length, 0);
    assert.ok(!JSON.stringify(report).includes("secret URL"));
  }
});

test("unavailable or throwing storage produces only a fixed diagnostic", () => {
  for (const read of [
    () => null,
    () => {
      throw new Error("private storage exception");
    },
    () => ({
      getItem() {
        throw new Error("private storage exception");
      },
    }),
  ]) {
    const env = environment();
    env.storage = read;
    const report = probe.runSetupIntegrationProbe(env);
    assert.equal(report.storage, "unavailable");
    assert.ok(!JSON.stringify(report).includes("private storage"));
  }
});

test("silent failed writes and inconsistent repeated reads are not persistent success", () => {
  const env = environment("a", { getItem: () => null, setItem: () => {} });
  assert.equal(probe.runSetupIntegrationProbe(env).storage, "readback_failed");
  let reads = 0;
  env.storage = () => ({ getItem: () => (++reads === 1 ? "marker_a" : null) });
  assert.equal(probe.runSetupIntegrationProbe(env).storage, "readback_failed");
});

test("unknown content at the probe key is preserved and never rendered", () => {
  const storage = memoryStorage({ [probe.setupProbeStorageKey]: "unexpected private value" });
  const report = probe.runSetupIntegrationProbe(environment("b", storage));
  assert.equal(report.storage, "unexpected");
  assert.equal(storage.entries.get(probe.setupProbeStorageKey), "unexpected private value");
  assert.ok(!JSON.stringify(report).includes("private value"));
  assert.equal(
    probe.clearSetupProbeMarker(() => storage),
    "unexpected",
  );
});

test("cleanup removes only a known test marker and verifies removal", () => {
  const storage = memoryStorage({ [probe.setupProbeStorageKey]: "marker_a", other: "keep" });
  assert.equal(
    probe.clearSetupProbeMarker(() => storage),
    "cleared",
  );
  assert.deepEqual([...storage.entries], [["other", "keep"]]);
  assert.equal(
    probe.clearSetupProbeMarker(() => null),
    "blocked",
  );
  assert.equal(
    probe.clearSetupProbeMarker(() => ({ getItem: () => "marker_b", removeItem: () => {} })),
    "blocked",
  );
});

test("browser preview is explicitly different from an available Excel runtime", () => {
  const env = environment();
  env.excelRuntimeAvailable = false;
  assert.equal(probe.runSetupIntegrationProbe(env).excel_runtime_available, false);
});

test("normal production excludes the setup probe and only the explicit flag enables it", async () => {
  const collect = (result) =>
    result.output
      .map((entry) => (entry.type === "chunk" ? entry.code : String(entry.source)))
      .join("\n");
  const production = await build({ root, logLevel: "silent", build: { write: false } });
  assert.ok(!collect(production).includes(probe.setupProbeMarker));
  assert.ok(!collect(production).includes(probe.setupProbeStorageKey));
  assert.ok(!production.output.some((entry) => entry.fileName.includes("setup-integration-probe")));
  const integration = await build({
    root,
    logLevel: "silent",
    define: { "import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_SETUP_PROBE": JSON.stringify("1") },
    build: { write: false },
  });
  assert.ok(collect(integration).includes(probe.setupProbeMarker));
  assert.ok(collect(integration).includes("setup-probe-report"));
  assert.ok(!collect(integration).includes("Регистрация книги…"));
});
