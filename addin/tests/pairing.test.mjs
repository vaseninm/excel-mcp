import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { build } from "vite";

const addinRoot = new URL("../", import.meta.url);

async function loadModule(entry) {
  const output = await build({
    root: fileURLToPath(addinRoot),
    logLevel: "silent",
    ssr: { noExternal: true },
    build: {
      write: false,
      ssr: fileURLToPath(new URL(entry, addinRoot)),
      rollupOptions: { output: { format: "es" } },
    },
  });
  const bundles = Array.isArray(output) ? output : [output];
  const chunk = bundles
    .flatMap((bundle) => bundle.output)
    .find((item) => item.type === "chunk" && item.isEntry);
  assert.ok(chunk, `Vite should emit an entry module for ${entry}`);
  return import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString("base64")}`);
}

const pairing = await loadModule("src/bridge/pairing.ts");
const controllerModule = await loadModule("src/taskpane/pairing-controller.ts");

/** Mirrors how the Go host generates a credential: 32 bytes, unpadded base64url. */
function generateSecret() {
  return `pair-v1.${randomBytes(32).toString("base64url")}`;
}

function fakeStorage(initial = {}) {
  const entries = new Map(Object.entries(initial));
  return {
    entries,
    getItem: (key) => (entries.has(key) ? entries.get(key) : null),
    setItem: (key, value) => {
      entries.set(key, value);
    },
    removeItem: (key) => {
      entries.delete(key);
    },
  };
}

function throwingStorage() {
  const fail = () => {
    throw new Error("storage is disabled");
  };
  return { getItem: fail, setItem: fail, removeItem: fail };
}

function recordingView() {
  const states = [];
  let cleared = 0;
  return {
    states,
    get cleared() {
      return cleared;
    },
    get last() {
      return states.at(-1);
    },
    render: (state) => {
      states.push(state);
    },
    clearInput: () => {
      cleared += 1;
    },
  };
}

test("accepts exactly the credential format the Go host generates", () => {
  for (let attempt = 0; attempt < 20; attempt += 1) {
    assert.equal(pairing.isValidPairingSecret(generateSecret()), true);
  }
  const body = randomBytes(32).toString("base64url");
  assert.equal(body.length, 43);
  for (const rejected of [
    "",
    "pair-v1.",
    `pair-v1.${body.slice(0, 42)}`,
    `pair-v1.${body}A`,
    `pair-v1.${randomBytes(32).toString("base64")}`,
    `pair-v2.${body}`,
    `PAIR-V1.${body}`,
    body,
    ` pair-v1.${body}`,
    `pair-v1.${body} `,
    null,
    undefined,
    42,
  ]) {
    assert.equal(pairing.isValidPairingSecret(rejected), false, `accepted ${String(rejected)}`);
  }
});

test("credential applies a bearer header and never reveals itself", () => {
  const secret = generateSecret();
  const credential = pairing.PairingCredential.parse(secret);
  const headers = new Headers();
  credential.authorize(headers);
  assert.equal(headers.get("Authorization"), `Bearer ${secret}`);

  assert.equal(credential.matches(secret), true);
  assert.equal(credential.matches(generateSecret()), false);

  const exposures = [
    String(credential),
    `${credential}`,
    credential.toString(),
    JSON.stringify(credential),
    JSON.stringify({ credential }),
    Object.prototype.toString.call(credential),
    Object.keys(credential).join(","),
    JSON.stringify(Object.getOwnPropertyNames(credential)),
  ];
  for (const exposure of exposures) {
    assert.ok(!exposure.includes(secret), `secret leaked via ${exposure}`);
  }
  assert.throws(() => pairing.PairingCredential.parse("nope"), pairing.InvalidPairingSecretError);
});

test("rejected input is not echoed back in the error", () => {
  const secret = generateSecret();
  try {
    pairing.PairingCredential.parse(`${secret}-tampered`);
    assert.fail("expected a rejection");
  } catch (error) {
    assert.ok(!error.message.includes(secret));
  }
});

test("store round-trips a credential and forgets it on request", () => {
  const storage = fakeStorage();
  const store = new pairing.PairingStore(storage);
  assert.equal(store.persistent, true);
  assert.equal(store.load(), null);

  const secret = generateSecret();
  const credential = store.save(secret);
  assert.equal(credential.matches(secret), true);
  assert.equal(storage.entries.get(pairing.defaultPairingStorageKey), secret);
  assert.equal(store.load().matches(secret), true);

  store.clear();
  assert.equal(store.load(), null);
  assert.equal(storage.entries.size, 0);
});

test("store discards a stored value that is no longer well formed", () => {
  const storage = fakeStorage({ [pairing.defaultPairingStorageKey]: "pair-v1.corrupted" });
  const store = new pairing.PairingStore(storage);
  assert.equal(store.load(), null);
  assert.equal(storage.entries.size, 0, "a corrupt entry must not survive to fail again");
});

test("an invalid secret is rejected before it reaches storage", () => {
  const storage = fakeStorage();
  const store = new pairing.PairingStore(storage);
  assert.throws(() => store.save("pair-v1.short"), pairing.InvalidPairingSecretError);
  assert.equal(storage.entries.size, 0);
});

test("a WebView that denies storage still pairs for the current session", () => {
  const denied = new pairing.PairingStore(throwingStorage());
  assert.equal(denied.load(), null);
  const secret = generateSecret();
  assert.equal(denied.save(secret).matches(secret), true);
  assert.doesNotThrow(() => denied.clear());

  const absent = new pairing.PairingStore(null);
  assert.equal(absent.persistent, false);
  assert.equal(absent.load(), null);
  assert.equal(absent.save(secret).matches(secret), true);
});

test("controller restores a stored credential on start", () => {
  const secret = generateSecret();
  const store = new pairing.PairingStore(
    fakeStorage({ [pairing.defaultPairingStorageKey]: secret }),
  );
  const view = recordingView();
  const controller = new controllerModule.PairingController(store, view);
  controller.start();
  assert.equal(view.last.status, "paired");
  assert.equal(controller.credential.matches(secret), true);
});

test("controller reports an invalid secret without storing or echoing it", () => {
  const storage = fakeStorage();
  const view = recordingView();
  const controller = new controllerModule.PairingController(
    new pairing.PairingStore(storage),
    view,
  );
  controller.start();
  assert.equal(view.last.status, "unpaired");

  controller.submit("pair-v1.not-a-real-secret");
  assert.equal(view.last.status, "error");
  assert.equal(view.last.message, controllerModule.pairingMessages.invalid);
  assert.ok(!view.last.message.includes("not-a-real-secret"));
  assert.equal(controller.credential, null);
  assert.equal(storage.entries.size, 0);
  assert.equal(view.cleared, 1, "the rejected secret must be cleared from the input");
});

test("controller accepts, persists and forgets a secret", () => {
  const storage = fakeStorage();
  const view = recordingView();
  const controller = new controllerModule.PairingController(
    new pairing.PairingStore(storage),
    view,
  );
  controller.start();

  const secret = generateSecret();
  controller.submit(`  ${secret}  `);
  assert.equal(view.last.status, "paired");
  assert.equal(view.last.ephemeral, false);
  assert.equal(controller.credential.matches(secret), true);
  assert.equal(storage.entries.get(pairing.defaultPairingStorageKey), secret);
  assert.equal(view.cleared, 1);

  controller.forget();
  assert.equal(view.last.status, "unpaired");
  assert.equal(controller.credential, null);
  assert.equal(storage.entries.size, 0);
});

test("controller warns when the accepted secret cannot be persisted", () => {
  const view = recordingView();
  const controller = new controllerModule.PairingController(new pairing.PairingStore(null), view);
  controller.start();
  controller.submit(generateSecret());
  assert.equal(view.last.status, "paired");
  assert.equal(view.last.ephemeral, true);
  assert.equal(view.last.message, controllerModule.pairingMessages.ephemeral);
});
