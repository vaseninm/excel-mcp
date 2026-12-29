import assert from "node:assert/strict";
import { randomBytes, webcrypto } from "node:crypto";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { inspect } from "node:util";
import { createContext, runInContext } from "node:vm";
import { build } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));
const result = await build({
  root,
  logLevel: "silent",
  build: {
    write: false,
    ssr: fileURLToPath(new URL("../src/bridge/managed-pairing.ts", import.meta.url)),
    rollupOptions: { output: { format: "es" } },
  },
});
const chunk = result.output.find((item) => item.type === "chunk" && item.isEntry);
const pairing = await import(
  `data:text/javascript;base64,${Buffer.from(chunk.code).toString("base64")}`
);
const html = await readFile(new URL("../taskpane.html", import.meta.url), "utf8");
const scripts = [...html.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/g)];
const early = scripts.find(([tag]) => tag.includes("__excelLiveMcpTakeBootstrap"));
assert.ok(early);
assert.ok(html.indexOf(early[0]) < html.indexOf("/hosted/office.js"));

const raw = (prefix) => prefix + randomBytes(32).toString("base64url");
function memory(initial = {}) {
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
function launch(fragment, mode = "normal") {
  const location = { hash: fragment, pathname: "/taskpane.html", search: "?host=excel" };
  const calls = [];
  const window = {
    location,
    history: {
      replaceState(...args) {
        calls.push(args);
        if (mode === "throw") throw new Error(fragment);
        if (mode !== "silent") location.hash = "";
      },
    },
  };
  runInContext(early[1], createContext({ window }));
  const capture = window.__excelLiveMcpTakeBootstrap;
  const value = pairing.takeBootstrapLaunch(capture);
  return { window, location, calls, value, capture };
}

test("invitation is captured once and cleared synchronously before other initialization", () => {
  const invitation = raw("invite-v1.");
  const result = launch(`#bootstrap=${invitation}`);
  assert.equal(result.location.hash, "");
  assert.deepEqual(result.calls, [[null, "", "/taskpane.html?host=excel"]]);
  assert.equal(result.value.state, "invitation");
  assert.equal(Object.hasOwn(result.window, "__excelLiveMcpTakeBootstrap"), false);
  assert.equal(pairing.takeBootstrapLaunch(result.capture).state, "invalid-launch");
  assert.ok(!JSON.stringify(result.value).includes(invitation));
});

test("invalid/aliased fragments are removed without echoing or creating an invitation", () => {
  const invitation = raw("invite-v1.");
  for (const fragment of [
    `#bootstrap=${invitation}&x=1`,
    `#bootstrap=${invitation}&bootstrap=${invitation}`,
    `#bootstrap=${encodeURIComponent(invitation)}=`,
    `#bootstrap=${raw("pair-v1.")}`,
    `#bootstrap=${raw("addin-v1.")}`,
    `#bootstrap=${invitation.slice(0, -1)}B`,
    "#unknown",
    `#bootstrap=${"A".repeat(10000)}`,
  ]) {
    const value = launch(fragment);
    assert.equal(value.value.state, "invalid-launch");
    assert.equal(value.location.hash, "");
    assert.ok(!JSON.stringify(value.value).includes(invitation));
  }
});

test("blocked or falsely successful history removal fails closed without secret handoff", () => {
  const invitation = raw("invite-v1.");
  for (const mode of ["throw", "silent"]) {
    const result = launch(`#bootstrap=${invitation}`, mode);
    assert.equal(result.value.state, "history-blocked");
    assert.ok(!inspect(result.value).includes(invitation));
  }
  assert.equal(pairing.takeBootstrapLaunch(undefined).state, "invalid-launch");
});

test("absence of invitation is distinct and arbitrary marker fragments are not invitations", () => {
  assert.equal(launch("").value.state, "none");
  const result = launch("#setup-probe=public-marker.a");
  assert.equal(result.value.state, "invalid-launch");
  assert.equal(result.location.hash, "");
});

test("scoped and invitation types are canonical/redacted and never accept owner/resume tokens", () => {
  for (const [Type, prefix] of [
    [pairing.ScopedCredential, "addin-v1."],
    [pairing.BootstrapInvitation, "invite-v1."],
  ]) {
    const value = raw(prefix);
    const secret = Type.parse(value);
    for (const exposed of [
      String(secret),
      JSON.stringify(secret),
      JSON.stringify({ secret }),
      inspect(secret),
      Object.keys(secret).join(","),
      Object.prototype.toString.call(secret),
    ])
      assert.ok(!exposed.includes(value));
    for (const invalid of [
      `${value}=`,
      `${value} `,
      ` ${value}`,
      `${value.slice(0, -1)}B`,
      raw("pair-v1."),
      raw("resume-v1."),
      raw(prefix === "addin-v1." ? "invite-v1." : "addin-v1."),
    ])
      assert.throws(
        () => Type.parse(invalid),
        (error) => !error.message.includes(invalid),
      );
  }
  const credential = pairing.ScopedCredential.generate(webcrypto);
  const headers = new Headers();
  credential.authorize(headers);
  assert.match(headers.get("Authorization"), /^Bearer addin-v1\./);
  assert.throws(() => pairing.ScopedCredential.generate(null), { code: "crypto-unavailable" });
  assert.throws(
    () =>
      pairing.ScopedCredential.generate({
        getRandomValues() {
          throw new Error("native secret");
        },
      }),
    { code: "crypto-unavailable" },
  );
});

test("pending is write/read-back verified before use, promoted and reused across books", () => {
  const legacy = raw("pair-v1.");
  const storage = memory({ "excel-live-mcp:pairing-secret:v1": legacy, unrelated: "retained" });
  const first = new pairing.ManagedCredentialStore(() => storage);
  const credential = first.prepare(webcrypto);
  first.assertPending(credential);
  const second = new pairing.ManagedCredentialStore(() => storage);
  const reused = second.prepare({
    getRandomValues() {
      assert.fail("must reuse pending identity");
    },
  });
  const headers = new Headers();
  credential.authorize(headers);
  assert.ok(reused.matches(headers.get("Authorization").slice(7)));
  first.promote(credential);
  assert.equal(first.pending(), null);
  assert.ok(second.active());
  assert.equal(storage.entries.get("excel-live-mcp:pairing-secret:v1"), legacy);
  assert.equal(storage.entries.get("unrelated"), "retained");
  second.forget();
  assert.equal(first.active(), null);
  assert.equal(storage.entries.size, 2);
  assert.ok(
    storage.touched.every((key) =>
      [pairing.scopedCredentialStorageKey, pairing.pendingCredentialStorageKey].includes(key),
    ),
  );
});

test("absent, thrown and silently blocked profile writes never return a prepared key", () => {
  const fail = () => {
    throw new Error("credential-bearing native message");
  };
  for (const profile of [
    null,
    { getItem: fail, setItem: fail, removeItem: fail },
    {
      getItem() {
        return null;
      },
      setItem() {},
      removeItem() {},
    },
  ]) {
    const store = new pairing.ManagedCredentialStore(() => profile);
    assert.throws(() => store.prepare(webcrypto), { code: "storage-unavailable" });
  }
  const store = new pairing.ManagedCredentialStore(() => {
    throw new Error("property blocked");
  });
  assert.throws(() => store.active(), { code: "storage-unavailable" });
});

test("corrupt/concurrently changed state is retained, never silently reset or overwritten", () => {
  const invalid = "malformed retained bytes";
  const storage = memory({ [pairing.pendingCredentialStorageKey]: invalid });
  const store = new pairing.ManagedCredentialStore(() => storage);
  assert.throws(() => store.prepare(webcrypto), { code: "invalid-credential" });
  assert.equal(storage.entries.get(pairing.pendingCredentialStorageKey), invalid);
  const first = pairing.ScopedCredential.parse(raw("addin-v1."));
  const other = raw("addin-v1.");
  storage.entries.set(pairing.scopedCredentialStorageKey, other);
  assert.throws(() => store.promote(first), { code: "storage-conflict" });
  assert.equal(storage.entries.get(pairing.scopedCredentialStorageKey), other);
  let reads = 0;
  const changed = new pairing.ManagedCredentialStore(() => ({
    getItem() {
      reads++;
      return reads % 2 === 0 ? other : null;
    },
  }));
  assert.throws(() => changed.active(), { code: "storage-conflict" });
});

test("failed promotion/clear cannot claim persistent success or erase another pending claim", () => {
  const storage = memory();
  const store = new pairing.ManagedCredentialStore(() => storage);
  const credential = store.prepare(webcrypto);
  const foreign = raw("addin-v1.");
  storage.entries.set(pairing.pendingCredentialStorageKey, foreign);
  store.promote(credential);
  assert.equal(storage.entries.get(pairing.pendingCredentialStorageKey), foreign);
  storage.removeItem = () => {};
  assert.throws(() => store.forget(), { code: "storage-unavailable" });
  assert.ok(store.active());
});
