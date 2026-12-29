import assert from "node:assert/strict";
import { randomBytes, webcrypto } from "node:crypto";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { build } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));
const entry = "virtual:managed-test";
const result = await build({
  root,
  logLevel: "silent",
  plugins: [
    {
      name: "managed-test-entry",
      resolveId(id) {
        if (id === entry) return id;
      },
      load(id) {
        if (id === entry)
          return `export * from ${JSON.stringify(`${root}src/bridge/managed-pairing.ts`)}; export * from ${JSON.stringify(`${root}src/bridge/bootstrap-client.ts`)}; export * from ${JSON.stringify(`${root}src/taskpane/managed-pairing-controller.ts`)};`;
      },
    },
  ],
  build: { write: false, ssr: true, rollupOptions: { input: entry, output: { format: "es" } } },
});
const chunk = result.output.find((item) => item.type === "chunk" && item.isEntry);
const runtime = await import(
  `data:text/javascript;base64,${Buffer.from(chunk.code).toString("base64")}`
);
const {
  BootstrapClient,
  BootstrapError,
  BootstrapInvitation,
  ScopedCredential,
  ManagedCredentialStore,
  ManagedPairingController,
  scopedCredentialStorageKey: activeKey,
  pendingCredentialStorageKey: pendingKey,
} = runtime;
const origin = "https://127.0.0.1:33017";
const raw = (prefix) => prefix + randomBytes(32).toString("base64url");
const invitation = BootstrapInvitation.parse(raw("invite-v1."));
const credential = ScopedCredential.parse(raw("addin-v1."));
const json = (status = "valid", options = {}) =>
  new Response(JSON.stringify({ version: 1, status }), {
    headers: { "Content-Type": "application/json" },
    ...options,
  });
const rejects = (promise, code) =>
  assert.rejects(
    promise,
    (error) =>
      error instanceof BootstrapError &&
      error.code === code &&
      error.message === `Add-in setup: ${code}`,
  );
function memory(initial = {}) {
  const entries = new Map(Object.entries(initial));
  return {
    entries,
    getItem(key) {
      return entries.get(key) ?? null;
    },
    setItem(key, value) {
      entries.set(key, value);
    },
    removeItem(key) {
      entries.delete(key);
    },
  };
}
function controller(client, options = {}) {
  const storage = options.storage ?? memory();
  const states = [];
  const ready = [];
  const store = new ManagedCredentialStore(() => storage);
  const instance = new ManagedPairingController({
    store,
    // Unless a test says otherwise, the service is one from before codes.
    client: {
      async request() {
        throw new BootstrapError("request-unsupported");
      },
      ...client,
    },
    crypto: webcrypto,
    launch: { state: "invitation", invitation },
    onState: (state) => states.push(state),
    onReady: (key) => ready.push(key),
    ...options,
  });
  return { instance, store, storage, states, ready };
}

test("managed enrollment/status preserve browser Origin with no-referrer at the numeric HTTPS origin", async () => {
  const requests = [];
  const client = new BootstrapClient(origin, async (url, init) => {
    requests.push({ url, init });
    return json(url.endsWith("/enroll") ? "ok" : "valid");
  });
  await client.redeem(invitation, credential);
  assert.equal(await client.status(credential), "valid");
  assert.deepEqual(
    requests.map((r) => r.url),
    [origin + runtime.enrollmentPath, origin + runtime.enrollmentStatusPath],
  );
  for (const { init } of requests) {
    assert.equal(init.method, "POST");
    assert.equal(init.credentials, "omit");
    // Excel WebKit otherwise sends Origin: null and the exact-origin gate denies both POSTs.
    assert.equal(init.mode, "cors");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    assert.equal(init.referrerPolicy, "no-referrer");
    assert.equal(init.headers.has("Origin"), false);
    assert.equal(init.headers.get("Content-Type"), "application/json");
  }
  assert.equal(requests[0].init.headers.has("Authorization"), false);
  const body = JSON.parse(requests[0].init.body);
  assert.equal(body.version, 1);
  assert.ok(body.invitation.startsWith("invite-v1."));
  assert.ok(credential.matches(body.credential));
  assert.equal(requests[1].init.body, '{"version":1}');
  assert.equal(requests[1].init.headers.get("Authorization"), `Bearer ${body.credential}`);
  for (const invalid of [
    "http://127.0.0.1:33017",
    "https://localhost:33017",
    "https://127.0.0.1",
    "https://127.0.0.1:0",
    "https://127.0.0.1:1023",
    "https://127.0.0.1:033017",
    "https://127.0.0.1:65536",
    `${origin}/`,
    `${origin}?x=1`,
    "https://example.com:33017",
  ])
    assert.throws(() => new BootstrapClient(invalid), { code: "unsupported-origin" });
  for (const port of [1024, 65535])
    assert.equal(runtime.managedOrigin(`https://127.0.0.1:${port}`), true);
});

test("status and enrollment validate response version, exact fields and expected status", async () => {
  for (const value of ['{"status":"valid","version":1}', ' \n{"version":1,"status":"valid"}\n'])
    assert.equal(
      await new BootstrapClient(
        origin,
        async () =>
          new Response(value, { headers: { "Content-Type": "application/json; charset=utf-8" } }),
      ).status(credential),
      "valid",
    );
  for (const value of [
    '{"version":1,"status":"ok"}',
    '{"version":2,"status":"valid"}',
    '{"version":1,"status":"valid","extra":"secret"}',
    '{"version":1,"version":1,"status":"valid"}',
    '{"version":1,"status":"valid","status":"revoked"}',
    '{"version":1,"statu\\u0073":"valid"}',
    '{"version":1,"status":"valid"}{}',
    "null",
    '{"version":1,"status":"VALID"}',
  ])
    await rejects(
      new BootstrapClient(
        origin,
        async () => new Response(value, { headers: { "Content-Type": "application/json" } }),
      ).status(credential),
      "invalid-response",
    );
  await rejects(
    new BootstrapClient(origin, async () => json("valid")).redeem(invitation, credential),
    "invalid-response",
  );
});

test("error bodies/native exceptions are never read or exposed", async () => {
  const sentinel = raw("invite-v1.");
  for (const [status, code] of [
    [401, "credential-denied"],
    [403, "credential-denied"],
    [429, "relay-unavailable"],
    [500, "relay-unavailable"],
    [404, "invalid-response"],
    [302, "invalid-response"],
  ]) {
    let reads = 0;
    const response = {
      status,
      ok: false,
      headers: new Headers(),
      body: {
        cancel: async () => {},
        getReader() {
          reads++;
          throw new Error(sentinel);
        },
      },
    };
    await rejects(new BootstrapClient(origin, async () => response).status(credential), code);
    assert.equal(reads, 0);
  }
  await rejects(
    new BootstrapClient(origin, async () => new Response(sentinel, { status: 403 })).redeem(
      invitation,
      credential,
    ),
    "invitation-denied",
  );
  await rejects(
    new BootstrapClient(origin, async () => {
      throw new Error(sentinel);
    }).status(credential),
    "relay-unavailable",
  );
});

test("response bytes, announced length and UTF-8 are strictly bounded", async () => {
  for (const response of [
    new Response("x".repeat(513), { headers: { "Content-Type": "application/json" } }),
    new Response("{}", {
      headers: { "Content-Type": "application/json", "Content-Length": "513" },
    }),
    new Response("{}", {
      headers: { "Content-Type": "application/json", "Content-Length": "bad" },
    }),
    new Response("{}", { headers: { "Content-Type": "text/html" } }),
    new Response(new Uint8Array([0xff]), { headers: { "Content-Type": "application/json" } }),
    new Response(new Uint8Array([0xe2, 0x82]), { headers: { "Content-Type": "application/json" } }),
  ])
    await rejects(
      new BootstrapClient(origin, async () => response).status(credential),
      "invalid-response",
    );
  const bytes = new TextEncoder().encode('{"version":1,"status":"valid"}');
  const response = new Response(
    new ReadableStream({
      start(c) {
        for (const byte of bytes) c.enqueue(new Uint8Array([byte]));
        c.close();
      },
    }),
    { headers: { "Content-Type": "application/json" } },
  );
  assert.equal(await new BootstrapClient(origin, async () => response).status(credential), "valid");
});

test("timeout/cancellation bound both ignored-abort fetches and hanging bodies", async () => {
  await rejects(
    new BootstrapClient(origin, () => new Promise(() => {}), 10).status(credential),
    "relay-unavailable",
  );
  let cancelled = false;
  await rejects(
    new BootstrapClient(
      origin,
      async () =>
        new Response(
          new ReadableStream({
            cancel() {
              cancelled = true;
            },
          }),
          { headers: { "Content-Type": "application/json" } },
        ),
      10,
    ).status(credential),
    "relay-unavailable",
  );
  assert.equal(cancelled, true);
  const abort = new AbortController();
  const pending = new BootstrapClient(origin, () => new Promise(() => {})).status(
    credential,
    abort.signal,
  );
  abort.abort(new Error("native secret"));
  await rejects(pending, "cancelled");
  let calls = 0;
  await rejects(
    new BootstrapClient(origin, async () => {
      calls++;
      return json();
    }).status(credential, abort.signal),
    "cancelled",
  );
  assert.equal(calls, 0);
});

test("first enrollment persists pending before POST, then verifies promotion before readiness", async () => {
  let ctx;
  let enrolls = 0;
  ctx = controller({
    async status() {
      assert.fail("no pending identity yet");
    },
    async redeem(_invite, key) {
      enrolls++;
      assert.ok(key.matches(ctx.storage.entries.get(pendingKey)));
      assert.equal(ctx.storage.entries.has(activeKey), false);
    },
  });
  await ctx.instance.start();
  ctx.instance.stop();
  assert.equal(enrolls, 1);
  assert.equal(ctx.ready.length, 1);
  assert.equal(ctx.store.pending(), null);
  assert.ok(ctx.store.active());
  assert.equal(ctx.states.at(-1).persistent, true);
  const exposed = JSON.stringify(ctx.states);
  assert.ok(!exposed.includes(ctx.storage.entries.get(activeKey)));
  assert.ok(!exposed.includes("invite-v1."));
});

test("active identity wins over stale/malformed invitation and resumes across books", async () => {
  const value = raw("addin-v1.");
  const storage = memory({ [activeKey]: value });
  let statuses = 0;
  const client = {
    async status(key) {
      statuses++;
      assert.ok(key.matches(value));
      return "valid";
    },
    async redeem() {
      assert.fail("must not consume invitation");
    },
  };
  for (const launch of [
    { state: "none" },
    { state: "invalid-launch" },
    { state: "invitation", invitation },
  ]) {
    const ctx = controller(client, { storage, launch });
    await ctx.instance.start();
    ctx.instance.stop();
    assert.equal(ctx.ready.length, 1);
  }
  assert.equal(statuses, 3);
  assert.equal(storage.entries.get(activeKey), value);
});

test("pending durable success is recovered even after fragment/response is lost", async () => {
  const value = raw("addin-v1.");
  const ctx = controller(
    {
      async status(key) {
        assert.ok(key.matches(value));
        return "valid";
      },
      async redeem() {
        assert.fail("must recover by status");
      },
    },
    { storage: memory({ [pendingKey]: value }), launch: { state: "none" } },
  );
  await ctx.instance.start();
  ctx.instance.stop();
  assert.equal(ctx.ready.length, 1);
  assert.equal(ctx.storage.entries.get(activeKey), value);
  assert.equal(ctx.store.pending(), null);
});

test("lost enroll reply and same-identity repeat recover by status, never by rotating key", async () => {
  for (const code of ["relay-unavailable", "invitation-denied"]) {
    let calls = 0;
    let pending;
    const ctx = controller({
      async status(key) {
        calls++;
        assert.equal(key, pending);
        return "valid";
      },
      async redeem(_invite, key) {
        pending = key;
        throw new BootstrapError(code);
      },
    });
    await ctx.instance.start();
    ctx.instance.stop();
    assert.equal(calls, 1);
    assert.equal(ctx.ready.length, 1);
    assert.ok(ctx.ready[0].matches(ctx.storage.entries.get(activeKey)));
  }
});

test("pre-commit outage retries the same retained pending identity", async () => {
  let offline = true;
  const posted = [];
  const ctx = controller(
    {
      async status() {
        throw new BootstrapError("credential-denied");
      },
      async redeem(_invite, key) {
        const headers = new Headers();
        key.authorize(headers);
        posted.push(headers.get("Authorization"));
        if (offline) throw new BootstrapError("relay-unavailable");
      },
    },
    { retryMs: 100000 },
  );
  await ctx.instance.start();
  assert.equal(ctx.states.at(-1).phase, "waiting-for-relay");
  assert.equal(ctx.ready.length, 0);
  const pending = ctx.storage.entries.get(pendingKey);
  offline = false;
  await ctx.instance.start();
  ctx.instance.stop();
  assert.equal(ctx.ready.length, 1);
  assert.deepEqual(posted, [`Bearer ${pending}`, `Bearer ${pending}`]);
});

test("revoked/unknown active identities are retained and never autorotated or reenrolled", async () => {
  for (const outcome of ["revoked", "credential-denied"]) {
    const value = raw("addin-v1.");
    const ctx = controller(
      {
        async status() {
          if (outcome === "revoked") return outcome;
          throw new BootstrapError(outcome);
        },
        async redeem() {
          assert.fail("no auto re-pair");
        },
      },
      { storage: memory({ [activeKey]: value }) },
    );
    await ctx.instance.start();
    ctx.instance.stop();
    assert.equal(ctx.ready.length, 0);
    assert.equal(ctx.states.at(-1).phase, "repair-required");
    assert.equal(ctx.states.at(-1).reason, outcome);
    assert.equal(ctx.storage.entries.get(activeKey), value);
  }
});

test("a refused key is replaced only by an explicit press", async () => {
  for (const slot of [activeKey, pendingKey]) {
    const value = raw("addin-v1.");
    let redeemed = 0;
    const ctx = controller(
      {
        async status() {
          return "revoked";
        },
        async redeem(_invite, key) {
          redeemed++;
          assert.equal(key.matches(value), false);
        },
      },
      { storage: memory({ [slot]: value }) },
    );
    await ctx.instance.start();
    assert.equal(ctx.instance.canReplaceKey(ctx.states.at(-1)), true);
    assert.match(ctx.states.at(-1).message, /Подключить заново/);
    assert.equal(redeemed, 0);
    await ctx.instance.replaceKey();
    ctx.instance.stop();
    assert.equal(redeemed, 1);
    assert.equal(ctx.ready.length, 1);
    assert.ok(ctx.ready[0].matches(ctx.storage.entries.get(activeKey)));
  }
  const without = controller(
    {
      async status() {
        return "revoked";
      },
    },
    { storage: memory({ [activeKey]: raw("addin-v1.") }), launch: { state: "none" } },
  );
  await without.instance.start();
  assert.equal(without.instance.canReplaceKey(without.states.at(-1)), true);
  assert.match(without.states.at(-1).message, /Подключить заново.*код/);
  assert.ok(without.storage.entries.has(activeKey));
  await without.instance.replaceKey();
  without.instance.stop();
  assert.equal(without.storage.entries.has(activeKey), false);
  assert.match(without.states.at(-1).message, /Починить подключение/, "an older service");
});

const settle = (ms = 30) => new Promise((resolve) => setTimeout(resolve, ms));
const unknownKey = async () => {
  throw new BootstrapError("credential-denied");
};

test("a panel without a usable invitation shows a code and connects once it is approved", async () => {
  for (const launch of [
    { state: "none" },
    { state: "invalid-launch" },
    { state: "invitation", invitation },
  ]) {
    let approved = false;
    let redeemed = 0;
    const keys = [];
    const ctx = controller(
      {
        status: unknownKey,
        async redeem() {
          redeemed++;
          throw new BootstrapError("invitation-denied");
        },
        async request(key) {
          keys.push(key);
          return approved ? { status: "valid" } : { status: "waiting", code: "0421" };
        },
      },
      { launch, askMs: 5 },
    );
    await ctx.instance.start();
    const waiting = ctx.states.at(-1);
    assert.equal(waiting.phase, "waiting-for-approval");
    assert.equal(waiting.code, "0421");
    assert.equal(waiting.message.includes("0421"), false, "the code has its own place");
    assert.equal(ctx.instance.canRetry(waiting), false);
    const shown = ctx.states.length;
    await settle();
    assert.equal(ctx.states.length, shown, "an unchanged code does not flicker");
    assert.ok(keys.length > 1);
    assert.equal(ctx.ready.length, 0);
    assert.ok(redeemed <= 1, "a spent invitation is not repeated");
    approved = true;
    await settle();
    assert.equal(ctx.ready.length, 1);
    assert.ok(ctx.ready[0].matches(ctx.storage.entries.get(activeKey)));
    assert.equal(ctx.storage.entries.has(pendingKey), false);
    const settled = keys.length;
    await settle();
    ctx.instance.stop();
    assert.equal(keys.length, settled, "a connected panel stops asking");
  }
});

test("a waiting panel follows a new code, another panel's turn and short outages", async () => {
  let reply = { status: "busy" };
  const ctx = controller(
    {
      status: unknownKey,
      async request() {
        if (reply instanceof Error) throw reply;
        return reply;
      },
    },
    { launch: { state: "none" }, askMs: 5, retryMs: 5 },
  );
  await ctx.instance.start();
  assert.equal(ctx.states.at(-1).phase, "waiting-for-approval");
  assert.equal(ctx.states.at(-1).code, undefined);
  assert.match(ctx.states.at(-1).message, /другая панель/);
  reply = { status: "waiting", code: "1111" };
  await settle();
  assert.equal(ctx.states.at(-1).code, "1111");
  reply = new BootstrapError("relay-unavailable");
  await settle(100);
  assert.ok(
    ctx.states.some((state) => state.phase === "waiting-for-relay"),
    "a dead service is not hidden behind an old code",
  );
  reply = { status: "waiting", code: "2222" };
  await settle(100);
  assert.equal(ctx.states.at(-1).code, "2222");
  ctx.instance.stop();
});

test("a waiting panel picks up a key which another book has saved", async () => {
  const saved = raw("addin-v1.");
  const ctx = controller(
    {
      async status(key) {
        return key.matches(saved) ? "valid" : unknownKey();
      },
      async request() {
        return { status: "waiting", code: "1234" };
      },
    },
    { launch: { state: "none" }, askMs: 5 },
  );
  await ctx.instance.start();
  ctx.storage.entries.set(activeKey, saved);
  ctx.storage.entries.delete(pendingKey);
  await settle();
  ctx.instance.stop();
  assert.equal(ctx.ready.length, 1);
  assert.ok(ctx.ready[0].matches(saved));
});

test("refused and exhausted requests explain themselves", async () => {
  for (const [code, pattern, replaceable] of [
    ["credential-denied", /Подключить заново/, true],
    ["limit-reached", /больше не принимает/, false],
  ]) {
    const ctx = controller(
      {
        status: unknownKey,
        async request() {
          throw new BootstrapError(code);
        },
      },
      { launch: { state: "none" } },
    );
    await ctx.instance.start();
    const canReplace = ctx.instance.canReplaceKey(ctx.states.at(-1));
    ctx.instance.stop();
    assert.equal(ctx.states.at(-1).phase, "repair-required");
    assert.match(ctx.states.at(-1).message, pattern);
    assert.equal(ctx.states.at(-1).reason, code);
    assert.equal(canReplace, replaceable);
  }
});

test("a removed key comes back by a new code without reopening the panel", async () => {
  const old = raw("addin-v1.");
  const ctx = controller(
    {
      async status() {
        return "valid";
      },
      async request(key) {
        assert.equal(key.matches(old), false);
        return { status: "waiting", code: "1234" };
      },
    },
    { storage: memory({ [activeKey]: old }), launch: { state: "none" } },
  );
  await ctx.instance.start();
  ctx.instance.forget();
  assert.equal(ctx.states.at(-1).phase, "stopped");
  await ctx.instance.resume();
  assert.equal(ctx.states.at(-1).code, "1234");
  ctx.instance.stop();
});

test("the code request accepts only its exact bounded answers", async () => {
  const answer = (body, status = 200) =>
    new BootstrapClient(origin, async (url, init) => {
      assert.equal(url, `${origin}/v1/bootstrap/request`);
      assert.equal(new Headers(init.headers).has("Authorization"), false);
      assert.deepEqual(Object.keys(JSON.parse(init.body)), ["version", "credential"]);
      return new Response(typeof body === "string" ? body : JSON.stringify(body), {
        status,
        headers: { "Content-Type": "application/json" },
      });
    }).request(credential);
  assert.deepEqual(await answer({ version: 1, status: "waiting", code: "0421" }), {
    status: "waiting",
    code: "0421",
  });
  for (const status of ["valid", "busy"])
    assert.deepEqual(await answer({ version: 1, status }), { status });
  for (const body of [
    { version: 1, status: "waiting" },
    { version: 1, status: "waiting", code: "421" },
    { version: 1, status: "waiting", code: "<b>1" },
    { version: 1, status: "valid", code: "0421" },
    { version: 1, status: "ok" },
    { version: 2, status: "busy" },
    { version: 1, status: "busy", extra: 1 },
  ])
    await rejects(answer(body), "invalid-response");
  for (const [status, code] of [
    [403, "credential-denied"],
    [404, "request-unsupported"],
    [409, "limit-reached"],
    [429, "relay-unavailable"],
    [503, "relay-unavailable"],
  ])
    await rejects(answer("private text", status), code);
});

test("replacing a refused key never discards a newer key from another pane", async () => {
  const storage = memory({ [activeKey]: raw("addin-v1.") });
  const newer = raw("addin-v1.");
  const ctx = controller(
    {
      async status(key) {
        return key.matches(newer) ? "valid" : "revoked";
      },
      async redeem() {
        assert.fail("the newer key already works");
      },
    },
    { storage },
  );
  await ctx.instance.start();
  storage.entries.set(activeKey, newer);
  await ctx.instance.replaceKey();
  ctx.instance.stop();
  assert.equal(ctx.ready.length, 1);
  assert.equal(storage.entries.get(activeKey), newer);
});

test("denied/expired invitation and fresh/cleared profiles require explicit wizard re-pair", async () => {
  const denied = controller({
    async status() {
      throw new BootstrapError("credential-denied");
    },
    async redeem() {
      throw new BootstrapError("invitation-denied");
    },
  });
  await denied.instance.start();
  denied.instance.stop();
  assert.equal(denied.states.at(-1).reason, "invitation-denied");
  assert.ok(denied.store.pending());
  assert.equal(denied.ready.length, 0);
  for (const launch of [
    { state: "none" },
    { state: "invalid-launch" },
    { state: "history-blocked" },
  ]) {
    let calls = 0;
    const ctx = controller(
      {
        async status() {
          calls++;
        },
        async redeem() {
          calls++;
        },
      },
      { launch },
    );
    await ctx.instance.start();
    ctx.instance.stop();
    assert.equal(calls, 0);
    assert.equal(ctx.ready.length, 0);
    assert.equal(ctx.states.at(-1).phase, "repair-required");
  }
});

test("storage/crypto/promotion failures withhold success and never leak native messages", async () => {
  for (const storage of [
    null,
    {
      getItem() {
        return null;
      },
      setItem() {},
      removeItem() {},
    },
  ]) {
    let calls = 0;
    const ctx = controller(
      {
        async redeem() {
          calls++;
        },
      },
      { storage, store: new ManagedCredentialStore(() => storage) },
    );
    await ctx.instance.start();
    ctx.instance.stop();
    assert.equal(calls, 0);
    assert.equal(ctx.states.at(-1).reason, "storage-unavailable");
  }
  const noCrypto = controller(
    {
      async redeem() {
        assert.fail();
      },
    },
    { crypto: null },
  );
  await noCrypto.instance.start();
  noCrypto.instance.stop();
  assert.equal(noCrypto.states.at(-1).reason, "crypto-unavailable");
  const storage = memory();
  const write = storage.setItem;
  storage.setItem = (key, value) => {
    if (key === activeKey) throw new Error(value);
    write(key, value);
  };
  const failure = controller({ async redeem() {} }, { storage });
  await failure.instance.start();
  failure.instance.stop();
  assert.equal(failure.ready.length, 0);
  assert.equal(failure.states.at(-1).reason, "storage-unavailable");
  assert.ok(failure.store.pending());
});

test("overlapping starts share one attempt; stop prevents late promotion/register", async () => {
  let release;
  let calls = 0;
  const ctx = controller({
    async redeem() {
      calls++;
      await new Promise((resolve) => {
        release = resolve;
      });
    },
  });
  const first = ctx.instance.start();
  const second = ctx.instance.start();
  assert.equal(first, second);
  assert.equal(calls, 1);
  ctx.instance.stop();
  release();
  await first;
  assert.equal(ctx.ready.length, 0);
  assert.equal(ctx.store.active(), null);
  assert.ok(ctx.store.pending());
});

test("automatic outage retry checks saved key only and never replays workbook work", async () => {
  let calls = 0;
  const value = raw("addin-v1.");
  const ctx = controller(
    {
      async status() {
        if (++calls === 1) throw new BootstrapError("relay-unavailable");
        return "valid";
      },
      async redeem() {
        assert.fail("no replay/enrollment");
      },
    },
    { storage: memory({ [activeKey]: value }), retryMs: 5 },
  );
  await ctx.instance.start();
  await new Promise((resolve) => setTimeout(resolve, 40));
  ctx.instance.stop();
  assert.equal(calls, 2);
  assert.equal(ctx.ready.length, 1);
  assert.equal(ctx.storage.entries.get(activeKey), value);
});

test("a refused panel keeps asking quietly and picks up a key another book has saved", async () => {
  let asked = 0;
  const ctx = controller(
    {
      async status(key) {
        if (ctx.storage.entries.get(activeKey) && key.matches(ctx.storage.entries.get(activeKey)))
          return "valid";
        throw new BootstrapError("credential-denied");
      },
      async redeem() {
        asked++;
        throw new BootstrapError("invitation-denied");
      },
    },
    { recheckMs: 5 },
  );
  await ctx.instance.start();
  const shown = ctx.states.length;
  await new Promise((resolve) => setTimeout(resolve, 40));
  assert.ok(asked > 1, "the Mac app learns that the panel is still open");
  assert.ok(ctx.states.slice(shown).every((state) => state.phase === "repair-required"));
  ctx.storage.entries.set(activeKey, raw("addin-v1."));
  await new Promise((resolve) => setTimeout(resolve, 30));
  assert.equal(ctx.ready.length, 1);
  const settled = asked;
  await new Promise((resolve) => setTimeout(resolve, 20));
  ctx.instance.stop();
  assert.equal(asked, settled);
});

test("forget only clears own profile keys and stops ongoing enrollment, not relay revoke", async () => {
  const storage = memory({
    [activeKey]: raw("addin-v1."),
    [pendingKey]: raw("addin-v1."),
    legacy: "retained",
  });
  let calls = 0;
  const ctx = controller(
    {
      async status() {
        calls++;
        return "valid";
      },
    },
    { storage },
  );
  ctx.instance.forget();
  await ctx.instance.start();
  assert.equal(calls, 0);
  assert.equal(ctx.store.active(), null);
  assert.equal(ctx.store.pending(), null);
  assert.equal(storage.entries.get("legacy"), "retained");
  assert.equal(ctx.states.at(-1).persistent, false);
  assert.match(ctx.states.at(-1).message, /не отзыв/);
});
