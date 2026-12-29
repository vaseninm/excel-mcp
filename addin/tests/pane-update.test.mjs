import assert from "node:assert/strict";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { build } from "vite";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { PaneUpdater, pageVersion } = await loadBridgeModule("src/taskpane/pane-update.ts");

function fixture(overrides = {}) {
  const entries = new Map();
  const state = { reloads: 0, idle: true, served: "/assets/new.js", checks: 0 };
  const options = {
    loaded: "/assets/old.js",
    served: async () => {
      state.checks += 1;
      return state.served;
    },
    idle: () => state.idle,
    reload: () => {
      state.reloads += 1;
    },
    storage: () => ({
      getItem: (key) => entries.get(key) ?? null,
      setItem: (key, value) => entries.set(key, value),
    }),
    busyRetryMs: 5,
    ...overrides,
  };
  return { state, open: () => new PaneUpdater(options) };
}
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

test("the page version is its content-hashed files, regardless of order", () => {
  const page = (paths) => ({
    querySelectorAll: () =>
      paths.map((path) => ({
        getAttribute: (name) => (name === (path.endsWith(".css") ? "href" : "src") ? path : null),
      })),
  });
  assert.equal(
    pageVersion(page(["/assets/b.js", "/assets/a.css"])),
    pageVersion(page(["/assets/a.css", "/assets/b.js"])),
  );
  assert.equal(pageVersion(page(["https://example.com/office.js", "/src/main.ts"])), "");
});

test("the page that is really built has a recognisable version", async () => {
  const output = await build({
    root: fileURLToPath(new URL("../", import.meta.url)),
    logLevel: "silent",
    build: { write: false },
  });
  const html = [output]
    .flat()
    .flatMap((bundle) => bundle.output)
    .find((item) => item.fileName === "taskpane.html").source;
  const tags = [
    ...String(html).matchAll(/<(?:script type="module"|link rel="stylesheet")[^>]*>/g),
  ].map(([tag]) => tag);
  const version = pageVersion({
    querySelectorAll: () =>
      tags.map((tag) => ({
        getAttribute: (name) => tag.match(new RegExp(` ${name}="([^"]+)"`))?.[1] ?? null,
      })),
  });
  assert.match(version, /taskpane-[\w-]+\.css/);
  assert.match(version, /taskpane-[\w-]+\.js/);
});

test("the same version, an unknown page and a failed check leave the pane alone", async () => {
  for (const change of [
    { served: async () => "/assets/old.js" },
    { served: async () => "" },
    { served: async () => Promise.reject(new Error("offline")) },
    { loaded: "" },
  ]) {
    const { state, open } = fixture(change);
    await open().check();
    assert.equal(state.reloads, 0);
  }
});

test("a page that stays old after its reload is not reloaded again", async () => {
  const { state, open } = fixture();
  await open().check();
  assert.equal(state.reloads, 1);
  await open().check();
  assert.equal(state.reloads, 1);
  state.served = "/assets/newer.js";
  await open().check();
  assert.equal(state.reloads, 2);
});

test("without a working reload guard the pane is never reloaded", async () => {
  for (const storage of [
    () => {
      throw new Error("denied");
    },
    () => ({ getItem: () => null, setItem: () => {} }),
  ]) {
    const { state, open } = fixture({ storage });
    await open().check();
    assert.equal(state.reloads, 0);
  }
});

test("a reload waits for the running command and is dropped when the pane closes", async () => {
  const { state, open } = fixture();
  state.idle = false;
  const waiting = open();
  await waiting.check();
  await waiting.check();
  await pause(20);
  assert.equal(state.reloads, 0);
  assert.equal(state.checks, 1);
  state.idle = true;
  await pause(20);
  assert.equal(state.reloads, 1);

  const closed = fixture();
  closed.state.idle = false;
  const updater = closed.open();
  await updater.check();
  updater.stop();
  closed.state.idle = true;
  await pause(20);
  assert.equal(closed.state.reloads, 0);
});
