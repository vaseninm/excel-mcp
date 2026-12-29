import assert from "node:assert/strict";
import { randomBytes, webcrypto } from "node:crypto";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { formatWithOptions } from "node:util";
import { runInNewContext } from "node:vm";
import { build } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));
const mocks = {
  "virtual:relay-client": `export class RelayClient {constructor(options){globalThis.fixture.clients.push(options)}}`,
  "virtual:transport": `export class AddinTransport {constructor(options){this.options=options;this.stops=0;this.isRunning=false;this.isIdle=true;globalThis.fixture.transports.push(this)} async run(){this.isRunning=true;if(globalThis.fixture.readIdentity)globalThis.fixture.identities.push(await this.options.identity());this.options.onStatus({phase:"connected",retained:0,session:"fixture"})} async stop(){this.stops++;this.isRunning=false} updateConnection(client,dispatcher,onStatus){this.options.client=client;this.options.dispatcher=dispatcher;if(onStatus)this.options.onStatus=onStatus}}`,
};
const html = await readFile(`${root}taskpane.html`, "utf8");
const bootstrapScript = html.match(/<script data-excel-bootstrap>([\s\S]*?)<\/script>/)?.[1];
assert.ok(bootstrapScript);
const result = await build({
  root,
  logLevel: "silent",
  ssr: { noExternal: true },
  plugins: [
    {
      name: "taskpane-fixture",
      enforce: "pre",
      resolveId(source, importer) {
        if (importer?.endsWith("/src/taskpane/main.ts")) {
          if (source === "../bridge/relay-client") return "virtual:relay-client";
          if (source === "../bridge/transport") return "virtual:transport";
        }
      },
      load(id) {
        return mocks[id];
      },
    },
  ],
  build: {
    write: false,
    ssr: `${root}src/taskpane/main.ts`,
    rollupOptions: { output: { format: "es" } },
  },
});
const chunk = result.output.find((item) => item.type === "chunk" && item.isEntry);
assert.ok(chunk);
assert.match(chunk.code, /globalThis.fixture.clients/);
assert.match(chunk.code, /globalThis.fixture.transports/);
let sequence = 0;
const raw = (prefix) => prefix + randomBytes(32).toString("base64url");
const activeKey = "excel-live-mcp:addin-credential:v1",
  pendingKey = "excel-live-mcp:addin-pending:v1",
  legacyKey = "excel-live-mcp:pairing-secret:v1";
const wait = () => new Promise((resolve) => setTimeout(resolve, 10));
function element() {
  return {
    textContent: "",
    value: "",
    dataset: {},
    hidden: true,
    disabled: false,
    open: false,
    listeners: {},
    addEventListener(name, fn) {
      this.listeners[name] = fn;
    },
    focus() {},
    select() {},
    click() {
      this.listeners.click?.();
    },
    submit() {
      this.listeners.submit?.({ preventDefault() {} });
    },
  };
}
function confirmForget(ctx) {
  ctx.elements.get("managed-forget").click();
  ctx.elements.get("managed-forget-yes").click();
}
function settingsFixture() {
  const calls = [];
  const values = new Map([["unrelated", "keep"]]);
  const surface = (name) =>
    new Proxy(
      {
        get(key) {
          calls.push([name, "get", key]);
          return values.get(key);
        },
        set(key, value) {
          calls.push([name, "set", key, value]);
          values.set(key, value);
        },
        add(key, value) {
          calls.push([name, "add", key, value]);
          values.set(key, value);
        },
        remove(key) {
          calls.push([name, "remove", key]);
          values.delete(key);
        },
        saveAsync() {
          calls.push([name, "saveAsync"]);
        },
      },
      {
        get(target, key) {
          calls.push([name, "property-read", String(key)]);
          return target[key];
        },
        set(target, key, value) {
          calls.push([name, "property-write", String(key), value]);
          target[key] = value;
          return true;
        },
      },
    );
  const surfaces = { document: surface("document"), workbook: surface("workbook") };
  return {
    calls,
    values,
    ...surfaces,
    attach(owner, name) {
      Object.defineProperty(owner, "settings", {
        get() {
          calls.push([name, "settings-read"]);
          return surfaces[name];
        },
        set(value) {
          calls.push([name, "settings-replacement", value]);
        },
      });
      return owner;
    },
  };
}
async function mount({
  initial = {},
  launch = "none",
  origin = "https://127.0.0.1:33017",
  excel = true,
  storageDenied = false,
  writeDenied = false,
  status = "valid",
  invitation = raw("invite-v1."),
  nativeError = "native private data",
  crypto = webcrypto,
  readIdentity = false,
  earlyBootstrap = false,
  search = "",
  sharedRuntime = true,
  hide = async () => {},
  fetcher,
  assets = [],
  servedAssets = assets,
  recovery = null,
  // Answers of the code request; without them the service is an older one.
  request = null,
} = {}) {
  const entries = new Map(Object.entries(initial));
  const requests = [];
  const elements = new Map(
    [
      "pairing-form",
      "pairing-secret",
      "pairing-status",
      "relay-status",
      "pairing-forget",
      "managed-actions",
      "managed-retry",
      "managed-profile",
      "book-disconnect",
      "managed-forget",
      "managed-forget-confirm",
      "managed-forget-yes",
      "managed-forget-no",
      "activity",
      "activity-label",
      "activity-text",
      "activity-note",
      "activity-done",
      "pane-bug",
      "pane-help",
      "pane-log-copy",
      "pane-log",
      "copies",
      "copies-text",
      "copies-remove",
      "copies-confirm",
      "copies-yes",
      "copies-no",
      "advanced-pairing",
      "connection-pane",
      "connection-title",
      "connection-description",
      "connection-code",
      "workbook-name",
      "pane-hide",
    ].map((id) => [id, element()]),
  );
  const storage = {
    getItem(key) {
      return entries.get(key) ?? null;
    },
    setItem(key, value) {
      if (!writeDenied) entries.set(key, value);
    },
    removeItem(key) {
      entries.delete(key);
    },
  };
  const listeners = {};
  const settings = settingsFixture();
  const metadata = [];
  const window = {
    location: {
      origin,
      pathname: "/taskpane.html",
      search,
      hash: launch === "none" ? "" : `#bootstrap=${invitation}`,
    },
    crypto,
    console,
    history: {
      replaceState() {
        if (launch === "history-blocked") throw new Error(nativeError);
        window.location.hash = "";
      },
    },
    __excelLiveMcpTakeBootstrap(receive) {
      delete window.__excelLiveMcpTakeBootstrap;
      receive(launch, launch === "invitation" ? invitation : "");
    },
    addEventListener(name, fn) {
      listeners[name] = fn;
    },
  };
  if (earlyBootstrap) runInNewContext(bootstrapScript, { window });
  Object.defineProperty(window, "localStorage", {
    get() {
      if (storageDenied) throw new Error(nativeError);
      return storage;
    },
  });
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true,
    get() {
      return window.localStorage;
    },
  });
  globalThis.fixture = { clients: [], transports: [], identities: [], readIdentity };
  globalThis.window = window;
  const page = (paths) => ({
    querySelectorAll: () =>
      paths.map((path) => ({ getAttribute: (name) => (name === "src" ? path : null) })),
  });
  globalThis.document = { getElementById: (id) => elements.get(id), ...page(assets) };
  globalThis.DOMParser = class {
    parseFromString() {
      return page(servedAssets);
    }
  };
  const session = new Map();
  window.sessionStorage = {
    getItem: (key) => session.get(key) ?? null,
    setItem: (key, value) => session.set(key, value),
  };
  let reloads = 0;
  window.location.reload = () => {
    reloads += 1;
  };
  globalThis.Office = {
    onReady: async () => {},
    context: {
      document: settings.attach({}, "document"),
      requirements: { isSetSupported: (name) => name === "SharedRuntime" && sharedRuntime },
    },
    addin: { hide },
  };
  if (excel)
    globalThis.Excel = {
      async run(callback) {
        if (recovery) return callback({ workbook: { worksheets: recovery }, async sync() {} });
        if (!readIdentity) assert.fail("the fixture must not execute workbook operations");
        return callback({
          workbook: settings.attach(
            {
              name: "Synthetic workbook",
              load(name) {
                metadata.push(["workbook", name]);
              },
              worksheets: {
                getActiveWorksheet() {
                  return {
                    name: "Synthetic sheet",
                    load(name) {
                      metadata.push(["sheet", name]);
                    },
                  };
                },
              },
            },
            "workbook",
          ),
          async sync() {
            metadata.push(["sync"]);
          },
        });
      },
    };
  else delete globalThis.Excel;
  globalThis.fetch = async (url, init) => {
    requests.push({
      url,
      init,
      fragmentAtRequest: window.location.hash,
      handoffAtRequest: Object.hasOwn(window, "__excelLiveMcpTakeBootstrap"),
    });
    if (url.endsWith("/request")) {
      const answer = request?.();
      return new Response(JSON.stringify({ version: 1, ...answer }), {
        status: answer ? 200 : 404,
        headers: { "Content-Type": "application/json" },
      });
    }
    if (fetcher) return fetcher(url, init, requests.length);
    return new Response(
      JSON.stringify({ version: 1, status: url.endsWith("/enroll") ? "ok" : status }),
      { headers: { "Content-Type": "application/json" } },
    );
  };
  await import(
    `data:text/javascript;base64,${Buffer.from(chunk.code).toString("base64")}#${sequence++}`
  );
  await wait();
  const mounted = {
    entries,
    requests,
    elements,
    listeners,
    fixture: globalThis.fixture,
    window,
    settings,
    metadata,
    reloads: () => reloads,
  };
  mounted.stop = () => listeners.pagehide?.();
  return mounted;
}

test("managed first launch stores scoped identity and registers only after confirmed enrollment", async () => {
  const ctx = await mount({ launch: "invitation" });
  try {
    assert.equal(ctx.requests.length, 1);
    assert.ok(ctx.requests[0].url.endsWith("/enroll"));
    assert.equal(ctx.fixture.clients.length, 1);
    assert.equal(ctx.fixture.transports.length, 1);
    assert.equal(ctx.elements.get("pairing-status").dataset.persistent, "true");
    assert.equal(ctx.elements.get("advanced-pairing").open, false);
    assert.equal(ctx.elements.get("pairing-secret").value, "");
    assert.ok(ctx.entries.get(activeKey));
    assert.equal(ctx.entries.has(pendingKey), false);
    const exposed = JSON.stringify([...ctx.elements.values()]);
    assert.ok(!exposed.includes("addin-v1."));
    assert.ok(!exposed.includes("invite-v1."));
    assert.equal(Object.hasOwn(ctx.window, "__excelLiveMcpTakeBootstrap"), false);
  } finally {
    ctx.stop();
  }
});
test("connection display follows workbook stream, not the paired profile, and clears on disconnect", async () => {
  const ctx = await mount({ launch: "invitation", readIdentity: true });
  try {
    const pane = ctx.elements.get("connection-pane");
    const book = ctx.elements.get("workbook-name");
    const stream = ctx.fixture.transports[0];
    assert.equal(ctx.elements.get("pairing-status").dataset.status, "ready");
    assert.equal(pane.dataset.connection, "connected");
    assert.equal(book.textContent, ctx.fixture.identities[0].name);
    stream.options.onStatus({ phase: "registering", retained: 0, session: null });
    assert.equal(pane.dataset.connection, "connecting");
    assert.equal(book.textContent, "Ваша книга");
    stream.options.onStatus({ phase: "connected", retained: 0, session: "fixture" });
    assert.equal(pane.dataset.connection, "connected");
    stream.options.onStatus({ phase: "reconnecting", retained: 1, session: "fixture" });
    assert.equal(pane.dataset.connection, "connecting");
    assert.match(ctx.elements.get("relay-status").textContent, /Ожидают отправки: 1/);
    confirmForget(ctx);
    assert.notEqual(pane.dataset.connection, "connected");
    assert.equal(book.textContent, "Ваша книга");
    stream.options.onStatus({ phase: "connected", retained: 0, session: "stale" });
    assert.notEqual(pane.dataset.connection, "connected", "a stopped generation cannot repaint UI");
    assert.equal(book.textContent, "Ваша книга");
  } finally {
    ctx.stop();
  }
});

test("one book disconnects at once, keeps the shared key and comes back in one press", async () => {
  const value = raw("addin-v1.");
  const ctx = await mount({ initial: { [activeKey]: value }, readIdentity: true });
  try {
    const off = ctx.elements.get("book-disconnect");
    const back = ctx.elements.get("managed-retry");
    const pane = ctx.elements.get("connection-pane");
    const stream = ctx.fixture.transports[0];
    assert.equal(off.hidden, false);
    off.click();
    assert.ok(stream.stops > 0);
    assert.equal(ctx.entries.get(activeKey), value, "other books still need the key");
    assert.equal(pane.dataset.connection, "waiting");
    assert.equal(ctx.elements.get("connection-title").textContent, "Книга отключена");
    assert.match(ctx.elements.get("connection-description").textContent, /Остальные книги/);
    assert.equal(ctx.elements.get("workbook-name").textContent, ctx.fixture.identities[0].name);
    assert.equal(off.hidden, true);
    assert.equal(back.hidden, false);
    assert.equal(back.textContent, "Подключить снова");
    stream.options.onStatus({ phase: "connected", retained: 0, session: "stale" });
    assert.equal(pane.dataset.connection, "waiting");
    back.click();
    await wait();
    assert.equal(ctx.fixture.transports.length, 1, "the same stream keeps its waiting results");
    assert.equal(pane.dataset.connection, "connected");
    assert.equal(off.hidden, false);
    assert.equal(back.hidden, true);
  } finally {
    ctx.stop();
  }
});

test("a connection check that finishes after the disconnect does not reconnect the book", async () => {
  let answer;
  let slow = false;
  const reply = () =>
    new Response(JSON.stringify({ version: 1, status: "valid" }), {
      headers: { "Content-Type": "application/json" },
    });
  const ctx = await mount({
    initial: { [activeKey]: raw("addin-v1.") },
    fetcher: () =>
      slow
        ? new Promise((resolve) => {
            answer = () => resolve(reply());
          })
        : reply(),
  });
  try {
    slow = true;
    ctx.fixture.transports[0].options.onStatus({
      phase: "reconnecting",
      retained: 0,
      session: "x",
    });
    await wait();
    ctx.elements.get("book-disconnect").click();
    answer();
    await wait();
    assert.equal(ctx.elements.get("connection-title").textContent, "Книга отключена");
    assert.equal(ctx.elements.get("book-disconnect").hidden, true);
  } finally {
    ctx.stop();
  }
});

test("removing the shared key needs a second press and leaves a working way back", async () => {
  const value = raw("addin-v1.");
  let answer = null;
  const ctx = await mount({ initial: { [activeKey]: value }, request: () => answer });
  try {
    ctx.elements.get("managed-forget").click();
    assert.equal(ctx.elements.get("managed-forget-confirm").hidden, false);
    assert.equal(ctx.entries.get(activeKey), value);
    assert.equal(ctx.fixture.transports[0].stops, 0);
    ctx.elements.get("managed-forget-no").click();
    assert.equal(ctx.elements.get("managed-forget-confirm").hidden, true);
    assert.equal(ctx.elements.get("connection-pane").dataset.connection, "connected");
    confirmForget(ctx);
    assert.equal(ctx.entries.has(activeKey), false);
    assert.equal(ctx.elements.get("connection-pane").dataset.connection, "attention");
    assert.equal(ctx.elements.get("managed-retry").hidden, false);
    assert.equal(ctx.elements.get("managed-retry").textContent, "Подключить снова");
    assert.equal(ctx.elements.get("managed-profile").hidden, true);
    assert.equal(ctx.elements.get("managed-forget-confirm").hidden, true);
    assert.equal(ctx.elements.get("book-disconnect").hidden, true);
    assert.equal(ctx.elements.get("pane-help").hidden, true, "the result must be in sight");
    assert.match(ctx.elements.get("connection-description").textContent, /подтвердите код/);
    answer = { status: "waiting", code: "0421" };
    ctx.elements.get("managed-retry").click();
    await wait();
    assert.equal(ctx.elements.get("connection-code").textContent, "0421");
    assert.equal(ctx.elements.get("managed-profile").hidden, false);
    assert.equal(ctx.elements.get("managed-forget").hidden, false);
  } finally {
    ctx.stop();
  }
});

test("stored previous values are announced and removed only after a second press", async () => {
  const removed = [];
  const sheet = {
    isNullObject: false,
    visibility: "VeryHidden",
    load() {},
    getRange: () => ({ load() {}, values: [["excel-live-mcp:recovery:v1"]] }),
    getUsedRangeOrNullObject: () => ({ load() {}, isNullObject: false, rowCount: 3 }),
    delete() {
      removed.push(this.visibility);
      this.isNullObject = true;
    },
  };
  const ctx = await mount({
    initial: { [activeKey]: raw("addin-v1.") },
    recovery: { getItemOrNullObject: () => sheet },
  });
  try {
    assert.equal(ctx.elements.get("copies").hidden, false);
    assert.match(ctx.elements.get("copies-text").textContent, /скрытом листе/);
    ctx.elements.get("copies-remove").click();
    assert.equal(ctx.elements.get("copies-confirm").hidden, false);
    ctx.elements.get("copies-no").click();
    assert.equal(ctx.elements.get("copies-confirm").hidden, true);
    await wait();
    assert.deepEqual(removed, []);
    ctx.elements.get("copies-remove").click();
    ctx.elements.get("copies-yes").click();
    await wait();
    assert.deepEqual(removed, ["Hidden"]);
    assert.match(ctx.elements.get("copies-text").textContent, /Сохраните книгу/);
    assert.equal(ctx.elements.get("copies-remove").hidden, true);
  } finally {
    ctx.stop();
  }
  const clean = await mount({
    initial: { [activeKey]: raw("addin-v1.") },
    recovery: { getItemOrNullObject: () => ({ isNullObject: true, load() {} }) },
  });
  assert.equal(clean.elements.get("copies").hidden, true);
  clean.stop();
});

test("a refused key offers one clear way back once the app issued an invitation", async () => {
  const ctx = await mount({
    launch: "invitation",
    initial: { [activeKey]: raw("addin-v1.") },
    status: "revoked",
  });
  try {
    const button = ctx.elements.get("managed-retry");
    assert.equal(button.hidden, false);
    assert.equal(button.textContent, "Подключить заново");
    button.click();
    await wait();
    assert.equal(ctx.elements.get("connection-pane").dataset.connection, "connected");
  } finally {
    ctx.stop();
  }
});

test("an unconnected panel shows its code large and never writes it to the journal", async () => {
  const ctx = await mount({ launch: "none", request: () => ({ status: "waiting", code: "0421" }) });
  try {
    const code = ctx.elements.get("connection-code");
    assert.equal(code.hidden, false);
    assert.equal(code.textContent, "0421");
    assert.equal(ctx.elements.get("connection-title").textContent, "Подтвердите подключение");
    assert.match(
      ctx.elements.get("connection-description").textContent,
      /сверьте код.*«Подключить»/,
    );
    assert.equal(ctx.elements.get("managed-retry").hidden, true);
    assert.equal(ctx.fixture.transports.length, 0, "nothing is connected before the approval");
    ctx.elements.get("pane-bug").click();
    ctx.elements.get("pane-log-copy").click();
    await wait();
    assert.equal(ctx.elements.get("pane-log").value.includes("0421"), false);
    ctx.elements.get("pairing-secret").value = raw("pair-v1.");
    ctx.elements.get("pairing-form").submit();
    assert.equal(code.hidden, true, "another way of connecting ends the question");
  } finally {
    ctx.stop();
  }
});

test("a refused pane shows the reason and offers a check only when it can help", async () => {
  const refused = await mount({ launch: "none" });
  try {
    assert.equal(refused.elements.get("managed-retry").hidden, true);
    assert.match(
      refused.elements.get("connection-description").textContent,
      /ещё не подключена.*Починить подключение/,
    );
  } finally {
    refused.stop();
  }
  const denied = await mount({ launch: "invitation", storageDenied: true });
  try {
    assert.equal(denied.elements.get("managed-retry").hidden, false);
  } finally {
    denied.stop();
  }
  const offline = await mount({
    initial: { [activeKey]: raw("addin-v1.") },
    fetcher() {
      throw new Error("offline");
    },
  });
  try {
    assert.equal(offline.elements.get("managed-retry").hidden, false);
    assert.match(offline.elements.get("connection-description").textContent, /больше минуты/);
  } finally {
    offline.stop();
  }
});

test("a lost connection keeps the workbook name and a working pane asks for nothing", async () => {
  const ctx = await mount({ launch: "invitation", readIdentity: true });
  try {
    assert.equal(ctx.elements.get("activity").hidden, true);
    assert.match(ctx.elements.get("connection-title").textContent, /на связи/);
    assert.equal(ctx.elements.get("managed-retry").hidden, true);
    assert.doesNotMatch(ctx.elements.get("pairing-status").textContent, /Ожидание/);
    ctx.fixture.transports[0].options.onStatus({
      phase: "reconnecting",
      retained: 0,
      session: "fixture",
    });
    assert.equal(ctx.elements.get("workbook-name").textContent, "Synthetic workbook");
    assert.equal(ctx.elements.get("managed-retry").hidden, false);
  } finally {
    ctx.stop();
  }
});

test("a connected pane loads the version its updated relay serves", async () => {
  for (const [servedAssets, expected] of [
    [["/assets/pane-old.js"], 0],
    [["/assets/pane-new.js"], 1],
  ]) {
    const ctx = await mount({
      launch: "invitation",
      assets: ["/assets/pane-old.js"],
      servedAssets,
    });
    try {
      await wait();
      assert.equal(ctx.reloads(), expected);
      const checks = ctx.requests.filter((item) => item.url === "/taskpane.html");
      assert.equal(checks.length, 1);
      assert.equal(checks[0].init.cache, "no-store");
      assert.equal(checks[0].init.headers, undefined, "the page check carries no credential");
    } finally {
      ctx.stop();
    }
  }
});

test("the shared pane hides without touching the workbook connection", async () => {
  let hides = 0;
  const search = "?_host_Info=Excel$Mac&pane=shared";
  const hide = async () => {
    hides += 1;
  };
  const ctx = await mount({ launch: "invitation", search, hide });
  try {
    const button = ctx.elements.get("pane-hide");
    const stream = ctx.fixture.transports[0];
    assert.equal(button.hidden, false);
    assert.match(ctx.elements.get("connection-description").textContent, /связь останется/);
    button.click();
    await wait();
    assert.equal(hides, 1);
    assert.equal(stream.isRunning, true);
    assert.equal(stream.stops, 0);
    assert.equal(ctx.elements.get("connection-pane").dataset.connection, "connected");
  } finally {
    ctx.stop();
  }
  const refused = await mount({
    launch: "invitation",
    search,
    hide: () => Promise.reject(new Error("native private data")),
  });
  try {
    refused.elements.get("pane-hide").click();
    await wait();
    const text = refused.elements.get("connection-description").textContent;
    assert.match(text, /оставьте панель открытой/);
    assert.doesNotMatch(text, /native private data/);
    assert.equal(refused.fixture.transports[0].isRunning, true);
  } finally {
    refused.stop();
  }
});
test("a pane that would lose its connection when closed does not offer to hide", async () => {
  for (const options of [{}, { search: "?pane=shared", sharedRuntime: false }]) {
    const ctx = await mount({ launch: "invitation", ...options });
    try {
      assert.equal(ctx.elements.get("pane-hide").hidden, true);
      assert.match(ctx.elements.get("connection-description").textContent, /Оставьте эту панель/);
    } finally {
      ctx.stop();
    }
  }
});

test("reopen with stored scoped identity ignores stale invitation and requires actual relay status", async () => {
  const value = raw("addin-v1.");
  const ctx = await mount({ initial: { [activeKey]: value }, launch: "invitation" });
  try {
    assert.equal(ctx.requests.length, 1);
    assert.ok(ctx.requests[0].url.endsWith("/status"));
    assert.equal(ctx.entries.get(activeKey), value);
    assert.equal(ctx.fixture.transports.length, 1);
    ctx.elements.get("managed-retry").click();
    await wait();
    assert.equal(ctx.requests.length, 2);
    assert.equal(ctx.fixture.transports.length, 1);
  } finally {
    ctx.stop();
  }
});
test("storage denial, failed read-back and revoked key never register a workbook", async () => {
  for (const options of [
    { storageDenied: true, launch: "invitation" },
    { writeDenied: true, launch: "invitation" },
    { initial: { [activeKey]: raw("addin-v1.") }, status: "revoked" },
    { launch: "history-blocked" },
  ]) {
    const ctx = await mount(options);
    try {
      assert.equal(ctx.fixture.clients.length, 0);
      assert.equal(ctx.fixture.transports.length, 0);
      assert.equal(ctx.elements.get("pairing-status").dataset.status, "repair-required");
      assert.equal(ctx.elements.get("pairing-status").dataset.persistent, "false");
      if (options.storageDenied || options.writeDenied || options.launch === "history-blocked")
        assert.equal(ctx.requests.length, 0);
    } finally {
      ctx.stop();
    }
  }
});
test("browser preview neither enrolls nor saves a key nor registers workbook", async () => {
  const ctx = await mount({ launch: "invitation", excel: false });
  try {
    assert.equal(ctx.requests.length, 0);
    assert.equal(ctx.entries.size, 0);
    assert.equal(ctx.fixture.transports.length, 0);
    assert.equal(ctx.elements.get("pairing-status").dataset.status, "preview");
  } finally {
    ctx.stop();
  }
});
test("managed forget stops transport and clears only scoped profile keys", async () => {
  const legacy = raw("pair-v1.");
  const ctx = await mount({
    initial: { [activeKey]: raw("addin-v1."), [legacyKey]: legacy, unrelated: "keep" },
  });
  try {
    confirmForget(ctx);
    assert.equal(ctx.entries.has(activeKey), false);
    assert.equal(ctx.entries.get(legacyKey), legacy);
    assert.equal(ctx.entries.get("unrelated"), "keep");
    assert.ok(ctx.fixture.transports[0].stops > 0);
    assert.match(ctx.elements.get("pairing-status").textContent, /не отзыв/);
  } finally {
    ctx.stop();
  }
});
test("existing manual owner profile remains compatible but managed mode never falls back to it", async () => {
  const legacy = raw("pair-v1.");
  const manual = await mount({ initial: { [legacyKey]: legacy } });
  try {
    assert.equal(manual.requests.length, 0);
    assert.equal(manual.fixture.clients.length, 1);
    assert.equal(manual.elements.get("advanced-pairing").open, true);
    assert.equal(manual.elements.get("managed-actions").hidden, true);
  } finally {
    manual.stop();
  }
  const scoped = await mount({
    initial: { [legacyKey]: legacy, [activeKey]: raw("addin-v1.") },
    status: "revoked",
  });
  try {
    assert.equal(scoped.fixture.clients.length, 0);
    assert.equal(scoped.elements.get("advanced-pairing").open, false);
    assert.equal(scoped.entries.get(legacyKey), legacy);
  } finally {
    scoped.stop();
  }
});
test("switching to advanced manual mode requires an explicit valid owner submission", async () => {
  const ctx = await mount({ launch: "none" });
  try {
    assert.equal(ctx.fixture.clients.length, 0);
    const value = raw("pair-v1.");
    ctx.elements.get("pairing-secret").value = value;
    ctx.elements.get("pairing-form").submit();
    assert.equal(ctx.fixture.clients.length, 1);
    assert.equal(ctx.entries.get(legacyKey), value);
    assert.equal(ctx.elements.get("pairing-secret").value, "");
    assert.equal(ctx.elements.get("managed-actions").hidden, true);
  } finally {
    ctx.stop();
  }
});

test("workbook-settings observer detects both Office settings APIs and direct writes", () => {
  const settings = settingsFixture();
  settings.document.set("synthetic", "document value");
  settings.document.saveAsync();
  settings.workbook.add("synthetic", "workbook value");
  settings.workbook.items = ["synthetic"];
  const document = settings.attach({}, "document");
  document.settings = { synthetic: "replacement" };
  document.settings.get("unrelated");
  assert.ok(settings.calls.some(([, action]) => action === "set"));
  assert.ok(settings.calls.some(([, action]) => action === "saveAsync"));
  assert.ok(settings.calls.some(([, action]) => action === "add"));
  assert.ok(settings.calls.some(([, action]) => action === "property-write"));
  assert.ok(settings.calls.some(([, action]) => action === "settings-replacement"));
  assert.ok(settings.calls.some(([, action]) => action === "settings-read"));
});

test("bootstrap lifecycle never sends credentials to workbook settings, UI or console", async (t) => {
  const invitation = raw("invite-v1.");
  const scoped = raw("addin-v1.");
  const owner = raw("pair-v1.");
  const nativeError = [invitation, scoped, owner].join(" ");
  const reply = (status, httpStatus = 200) =>
    new Response(JSON.stringify({ version: 1, status }), {
      status: httpStatus,
      headers: { "Content-Type": "application/json" },
    });
  const cases = [
    { name: "first enrollment and forget", clients: 1 },
    {
      name: "stored identity retry and forget",
      initial: { [activeKey]: scoped },
      clients: 1,
      retry: true,
    },
    {
      name: "pending identity recovers a lost enrollment reply",
      fetcher(url) {
        if (url.endsWith("/enroll")) throw new Error(nativeError);
        return reply("valid");
      },
      clients: 1,
    },
    {
      name: "existing pending identity survives reopen",
      initial: { [pendingKey]: scoped },
      clients: 1,
    },
    {
      name: "expired invitation and unknown identity",
      fetcher(url) {
        return new Response(nativeError, {
          status: url.endsWith("/enroll") ? 403 : 401,
        });
      },
      phase: "repair-required",
    },
    {
      name: "revoked stored identity",
      initial: { [activeKey]: scoped },
      status: "revoked",
      phase: "repair-required",
    },
    { name: "native storage failure", storageDenied: true, requests: 0, phase: "repair-required" },
    {
      name: "failed durable storage readback",
      writeDenied: true,
      requests: 0,
      phase: "repair-required",
    },
    {
      name: "native cryptography failure",
      crypto: {
        getRandomValues() {
          throw new Error(nativeError);
        },
      },
      requests: 0,
      phase: "repair-required",
    },
    {
      name: "blocked fragment cleanup",
      launch: "history-blocked",
      requests: 0,
      phase: "repair-required",
    },
    {
      name: "unexpected relay response containing raw credentials",
      fetcher() {
        return new Response(JSON.stringify({ version: 1, status: "ok", detail: nativeError }), {
          headers: { "Content-Type": "application/json" },
        });
      },
      phase: "repair-required",
    },
    {
      name: "network failure containing raw credentials",
      fetcher() {
        throw new Error(nativeError);
      },
      phase: "waiting-for-relay",
    },
    {
      name: "explicit manual owner submission",
      launch: "none",
      initial: { [legacyKey]: null },
      manual: true,
      clients: 1,
    },
  ];
  for (const fixture of cases) {
    await t.test(fixture.name, async (t) => {
      const logs = [];
      for (const method of [
        "log",
        "info",
        "warn",
        "error",
        "debug",
        "trace",
        "dir",
        "dirxml",
        "table",
        "group",
        "groupCollapsed",
        "assert",
        "count",
        "countReset",
        "time",
        "timeLog",
        "timeEnd",
      ]) {
        t.mock.method(console, method, (...args) => {
          logs.push(formatWithOptions({ depth: 8, maxStringLength: Infinity }, ...args));
        });
      }
      // Prove that Error text and nested values are visible to the observer.
      console.error(new Error(nativeError), { credential: scoped });
      assert.ok(logs.some((entry) => entry.includes(owner) && entry.includes(scoped)));
      logs.length = 0;
      const ctx = await mount({
        launch: "invitation",
        invitation,
        nativeError,
        readIdentity: true,
        earlyBootstrap: true,
        ...fixture,
        initial: { [legacyKey]: owner, unrelated: "keep", ...fixture.initial },
      });
      try {
        if (fixture.manual) {
          ctx.elements.get("pairing-secret").value = owner;
          ctx.elements.get("pairing-form").submit();
          await wait();
        }
        if (fixture.retry) {
          ctx.elements.get("managed-retry").click();
          await wait();
          assert.equal(ctx.requests.length, 2);
          assert.equal(ctx.entries.get(activeKey) === scoped, true);
        }
        assert.equal(ctx.fixture.clients.length, fixture.clients ?? 0);
        assert.equal(ctx.fixture.transports.length, fixture.clients ?? 0);
        assert.equal(ctx.fixture.identities.length, fixture.clients ?? 0);
        if (fixture.clients) {
          assert.deepEqual(ctx.fixture.identities[0], {
            name: "Synthetic workbook",
            activeSheet: "Synthetic sheet",
          });
          assert.deepEqual(ctx.metadata, [["workbook", "name"], ["sheet", "name"], ["sync"]]);
        }
        if (fixture.phase) {
          assert.equal(ctx.elements.get("pairing-status").dataset.status, fixture.phase);
        }
        if (fixture.requests === 0) assert.equal(ctx.requests.length, 0);
        else assert.ok(ctx.requests.length > 0, "the network scenario must exercise bootstrap");
        for (const request of ctx.requests) {
          assert.equal(request.fragmentAtRequest, "", "fragment must be removed before fetch");
          assert.equal(request.handoffAtRequest, false, "handoff must be consumed before fetch");
          const url = new URL(request.url);
          assert.equal(url.search, "");
          assert.equal(url.hash, "");
          assert.equal(request.init.referrerPolicy, "no-referrer");
          assert.equal(request.init.cache, "no-store");
          assert.equal(request.init.credentials, "omit");
        }
        const secrets = [invitation, scoped, owner];
        for (const request of ctx.requests) {
          const body = JSON.parse(request.init.body);
          if (body.credential) secrets.push(body.credential);
        }
        const check = () => {
          const visible = JSON.stringify([...ctx.elements.values()]) + logs.join("\n");
          assert.ok(
            secrets.every((secret) => !visible.includes(secret)),
            "UI/console leaked a credential",
          );
          assert.equal(ctx.settings.calls.length, 0, "pairing accessed workbook settings");
          assert.ok(
            JSON.stringify([...ctx.settings.values]) === JSON.stringify([["unrelated", "keep"]]),
            "pairing changed workbook settings",
          );
          assert.equal(ctx.entries.get("unrelated"), "keep");
        };
        check();
        if (!fixture.manual) {
          confirmForget(ctx);
          check();
          assert.equal(ctx.entries.get(legacyKey) === owner, true);
        }
        ctx.stop();
        check();
      } finally {
        ctx.stop();
      }
    });
  }
});

test("the bug button offers a journal without names, contents or keys", async () => {
  const copied = [];
  const previous = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  const clipboard = { writeText: async (text) => void copied.push(text) };
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: { clipboard } });
  const ctx = await mount({ launch: "invitation", readIdentity: true });
  try {
    const help = ctx.elements.get("pane-help");
    ctx.elements.get("pane-bug").click();
    assert.equal(help.hidden, false);
    ctx.elements.get("pane-log-copy").click();
    await wait();
    assert.match(ctx.elements.get("pane-log-copy").textContent, /скопирован/);
    assert.match(copied[0], /connection=connected transport=connected pairing=ready/);
    assert.doesNotMatch(copied[0], /Synthetic workbook|addin-v1|invite-v1/);
    ctx.elements.get("pane-bug").click();
    assert.equal(help.hidden, true);
  } finally {
    ctx.stop();
    if (previous) Object.defineProperty(globalThis, "navigator", previous);
    else delete globalThis.navigator;
  }
});
