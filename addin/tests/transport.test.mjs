import assert from "node:assert/strict";
import { createServer } from "node:http";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { ServerSentEventParser } = await loadBridgeModule("src/bridge/sse.ts");
const { RelayClient, ResumeRejectedError, RelayError } = await loadBridgeModule(
  "src/bridge/relay-client.ts",
);
const { AddinTransport, defaultConnectionId } = await loadBridgeModule("src/bridge/transport.ts");

const secret = `pair-v1.${"A".repeat(43)}`;
const credential = {
  authorize(headers) {
    headers.set("Authorization", `Bearer ${secret}`);
  },
};

// ---------------------------------------------------------------- SSE parsing

test("the parser handles multi-line data, comments and split chunks", () => {
  const parser = new ServerSentEventParser();
  assert.deepEqual(parser.push(": keep-alive\n\n"), []);
  assert.deepEqual(parser.push("event: ready\ndata: {}\n\n"), [
    { event: "ready", id: "", data: "{}" },
  ]);
  assert.deepEqual(parser.push('event: command\nid: delivery-1\ndata: {"a":1,\n'), []);
  assert.deepEqual(parser.push('data: "b":2}\n\n'), [
    { event: "command", id: "delivery-1", data: '{"a":1,\n"b":2}' },
  ]);
});

test("the parser tolerates CRLF split across chunks and keeps the last id", () => {
  const parser = new ServerSentEventParser();
  assert.deepEqual(parser.push("event: command\r\nid: delivery-1\r\ndata: one\r"), []);
  assert.deepEqual(parser.push("\n\r\n"), [{ event: "command", id: "delivery-1", data: "one" }]);
  // A later event without its own id inherits the last one, per the SSE spec.
  assert.deepEqual(parser.push("event: heartbeat\ndata: {}\n\n"), [
    { event: "heartbeat", id: "delivery-1", data: "{}" },
  ]);
});

test("a block without data lines is not an event", () => {
  const parser = new ServerSentEventParser();
  assert.deepEqual(parser.push("event: ready\n\n"), []);
  assert.deepEqual(parser.push("retry: 500\n\n"), []);
});

// ------------------------------------------------------------- relay client

async function startRelayStub(t, routes) {
  const seen = [];
  const server = createServer(async (request, response) => {
    const chunks = [];
    for await (const chunk of request) chunks.push(chunk);
    const body = Buffer.concat(chunks).toString("utf8");
    seen.push({
      path: request.url.split("?")[0],
      query: request.url.includes("?") ? request.url.split("?")[1] : "",
      authorization: request.headers.authorization ?? "",
      body: body ? JSON.parse(body) : null,
    });
    const route = routes[request.url.split("?")[0]];
    if (!route) {
      response.writeHead(404).end();
      return;
    }
    await route(request, response, body);
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => new Promise((resolve) => server.close(resolve)));
  const origin = `http://127.0.0.1:${server.address().port}`;
  return { origin, seen };
}

/** The client requires HTTPS, so tests reach the stub through a patched fetch. */
function httpsBridgedFetch(origin) {
  return (input, init) => {
    const url = new URL(typeof input === "string" ? input : input.url);
    return fetch(origin + url.pathname + url.search, init);
  };
}

function newClient(origin, options = {}) {
  return new RelayClient({
    origin: "https://localhost:3000",
    credential,
    fetch: httpsBridgedFetch(origin),
    ...options,
  });
}

test("connection identity generation fails closed without Web Crypto", () => {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, "crypto");
  Object.defineProperty(globalThis, "crypto", { configurable: true, value: undefined });
  try {
    assert.throws(() => defaultConnectionId(), /Web Crypto is required/);
  } finally {
    if (descriptor) Object.defineProperty(globalThis, "crypto", descriptor);
    else delete globalThis.crypto;
  }
});

test("the client rejects a non-HTTPS relay origin", () => {
  assert.throws(() => new RelayClient({ origin: "http://localhost:3000", credential }), /HTTPS/);
});

function manualDeadline() {
  const tasks = [];
  return {
    schedule(callback, milliseconds) {
      const task = { callback, milliseconds, active: true };
      tasks.push(task);
      return () => {
        task.active = false;
      };
    },
    expire() {
      const task = tasks.find((candidate) => candidate.active);
      assert.ok(task, "a finite request deadline must be scheduled");
      task.active = false;
      task.callback();
    },
    get scheduled() {
      return tasks.filter((task) => task.active).length;
    },
  };
}

function hangingFetch(signals) {
  return (_input, init) =>
    new Promise((_resolve, reject) => {
      signals.push(init.signal);
      init.signal.addEventListener(
        "abort",
        () => reject(init.signal.reason ?? new Error("aborted")),
        { once: true },
      );
    });
}

test("registration, acknowledgement and result posts have finite deadlines", async () => {
  const cases = [
    [
      "registration",
      (client) =>
        client.register({
          connectionId: "addin-deadline",
          name: "model.xlsx",
          activeSheet: "Revenue",
        }),
    ],
    [
      "acknowledgement",
      (client) =>
        client.acknowledge({
          version: "1.0.0",
          id: "request-deadline",
          session: "session-a",
          nonce: "nonce-deadline",
          delivery_id: "delivery-deadline",
        }),
    ],
    [
      "result",
      (client) =>
        client.postResult({
          version: "1.0.0",
          id: "request-deadline",
          session: "session-a",
          nonce: "nonce-deadline",
          delivery_id: "delivery-deadline",
          ok: true,
          result: {},
        }),
    ],
  ];
  for (const [name, invoke] of cases) {
    const deadline = manualDeadline();
    const signals = [];
    const client = new RelayClient({
      origin: "https://localhost:3000",
      credential,
      fetch: hangingFetch(signals),
      finiteRequestTimeoutMs: 123,
      scheduleRequestDeadline: deadline.schedule,
    });
    const pending = invoke(client);
    assert.equal(signals.length, 1, `${name} passes an abort signal to fetch`);
    deadline.expire();
    await assert.rejects(
      () => pending,
      (error) =>
        error instanceof RelayError &&
        error.status === 0 &&
        error.retryable === true &&
        /timed out/.test(error.message),
    );
    assert.equal(signals[0].aborted, true);
  }
});

test("caller cancellation aborts a finite request while SSE has no finite deadline", async () => {
  const deadline = manualDeadline();
  const signals = [];
  const client = new RelayClient({
    origin: "https://localhost:3000",
    credential,
    fetch: hangingFetch(signals),
    scheduleRequestDeadline: deadline.schedule,
  });
  const controller = new AbortController();
  const pending = client.register(
    { connectionId: "addin-cancel", name: "model.xlsx", activeSheet: "Revenue" },
    controller.signal,
  );
  controller.abort();
  await assert.rejects(
    () => pending,
    (error) => error instanceof RelayError && error.status === 0 && /cancelled/.test(error.message),
  );
  assert.equal(deadline.scheduled, 0, "cancellation clears the finite deadline");

  let schedules = 0;
  const sseClient = new RelayClient({
    origin: "https://localhost:3000",
    credential,
    fetch: async () =>
      new Response("event: ready\ndata: {}\n\n", {
        status: 200,
        headers: { "Content-Type": "text/event-stream" },
      }),
    scheduleRequestDeadline() {
      schedules += 1;
      return () => {};
    },
  });
  const streamAbort = new AbortController();
  const events = [];
  for await (const event of sseClient.events("session-a", "addin-sse", streamAbort.signal)) {
    events.push(event.event);
  }
  assert.deepEqual(events, ["ready"]);
  assert.equal(schedules, 0, "the long-lived SSE request does not use a finite deadline");
});

test("range pagination limits and opaque cursor state round trip through authenticated relay calls", async (t) => {
  let stored;
  const { origin, seen } = await startRelayStub(t, {
    "/v1/cursors": (request, response, body) => {
      if (request.method === "GET") {
        response.writeHead(200, { "Content-Type": "application/json" }).end(
          JSON.stringify({
            version: "1.0.0",
            max_cells: 25,
            max_bytes: 4096,
            cursor_ttl_seconds: 300,
          }),
        );
        return;
      }
      const parsed = JSON.parse(body);
      assert.equal(parsed.kind, "range");
      stored = parsed.state;
      response
        .writeHead(200, { "Content-Type": "application/json" })
        .end(JSON.stringify({ version: "1.0.0", cursor: "cursor-v1.opaque" }));
    },
    "/v1/cursors/cursor-v1.opaque": (request, response, body) => {
      if (request.method === "DELETE") {
        response.writeHead(204).end();
        return;
      }
      assert.deepEqual(JSON.parse(body), { version: "1.0.0", kind: "range" });
      response
        .writeHead(200, { "Content-Type": "application/json" })
        .end(JSON.stringify({ version: "1.0.0", state: stored }));
    },
  });
  const client = newClient(origin);
  const state = {
    page: 1,
    session: "session-a",
    sheet: "Data",
    sheetId: "sheet-a",
    sheetGeometry: "A1:B2",
    originalRange: "A1:B2",
    include: ["values"],
    representation: "json",
    remaining: ["A2:B2"],
  };

  assert.deepEqual(await client.limits(), {
    maxCells: 25,
    maxBytes: 4096,
    cursorTtlSeconds: 300,
  });
  const cursor = await client.save(state);
  assert.equal(cursor, "cursor-v1.opaque");
  assert.deepEqual(await client.consume(cursor), state);
  await client.remove(cursor);
  assert.ok(seen.every((entry) => entry.authorization === `Bearer ${secret}`));
  assert.deepEqual(
    seen.map((entry) => entry.path),
    ["/v1/cursors", "/v1/cursors", "/v1/cursors/cursor-v1.opaque", "/v1/cursors/cursor-v1.opaque"],
  );
});

test("cursor consume maps expired, invalid, and malformed relay state distinctly", async (t) => {
  const { origin } = await startRelayStub(t, {
    "/v1/cursors/expired": (_request, response) => {
      response.writeHead(410, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          error: { code: "CURSOR_EXPIRED", message: "expired" },
        }),
      );
    },
    "/v1/cursors/invalid": (_request, response) => {
      response.writeHead(400, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          error: { code: "CURSOR_INVALID", message: "invalid" },
        }),
      );
    },
    "/v1/cursors/malformed": (_request, response) => {
      response
        .writeHead(200, { "Content-Type": "application/json" })
        .end(JSON.stringify({ version: "1.0.0", state: { page: 1 } }));
    },
  });
  const client = newClient(origin);
  await assert.rejects(
    () => client.consume("expired"),
    (error) => error?.cursorExpired === true,
  );
  await assert.rejects(
    () => client.consume("invalid"),
    (error) => error?.cursorInvalid === true,
  );
  await assert.rejects(
    () => client.consume("malformed"),
    (error) => error?.cursorInvalid === true,
  );
});

test("registration sends the bearer header and returns the issued identity", async (t) => {
  const { origin, seen } = await startRelayStub(t, {
    "/v1/registrations": (_request, response, body) => {
      const parsed = JSON.parse(body);
      response.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          session: "session-a",
          connection_id: parsed.connection_id,
          resumed: false,
          resume_credential: "resume-v1.session-a.proof",
        }),
      );
    },
  });
  const session = await newClient(origin).register({
    connectionId: "addin-1",
    name: "model.xlsx",
    activeSheet: "Revenue",
  });
  assert.deepEqual(session, {
    session: "session-a",
    resumeCredential: "resume-v1.session-a.proof",
    resumed: false,
  });
  assert.equal(seen[0].authorization, `Bearer ${secret}`);
  assert.deepEqual(seen[0].body, {
    version: "1.0.0",
    connection_id: "addin-1",
    name: "model.xlsx",
    active_sheet: "Revenue",
  });
});

test("a resume keeps the credential the add-in already holds", async (t) => {
  const { origin, seen } = await startRelayStub(t, {
    "/v1/registrations": (_request, response) => {
      response.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          session: "session-a",
          connection_id: "addin-2",
          resumed: true,
        }),
      );
    },
  });
  const session = await newClient(origin).register({
    connectionId: "addin-2",
    name: "model.xlsx",
    activeSheet: "Revenue",
    resumeCredential: "resume-v1.session-a.proof",
  });
  assert.deepEqual(session, {
    session: "session-a",
    resumeCredential: "resume-v1.session-a.proof",
    resumed: true,
  });
  assert.equal(seen[0].body.resume_credential, "resume-v1.session-a.proof");
});

test("a refused resume is distinguishable from an outage", async (t) => {
  const { origin } = await startRelayStub(t, {
    "/v1/registrations": (_request, response) => response.writeHead(403).end(),
  });
  await assert.rejects(
    () =>
      newClient(origin).register({
        connectionId: "addin-1",
        name: "model.xlsx",
        activeSheet: "Revenue",
        resumeCredential: "resume-v1.forged.proof",
      }),
    ResumeRejectedError,
  );

  const { origin: downOrigin } = await startRelayStub(t, {
    "/v1/registrations": (_request, response) => response.writeHead(503).end(),
  });
  await assert.rejects(
    () =>
      newClient(downOrigin).register({
        connectionId: "addin-1",
        name: "model.xlsx",
        activeSheet: "Revenue",
      }),
    (error) => error instanceof RelayError && error.retryable,
  );
});

test("a registration answering a different connection is refused", async (t) => {
  const { origin } = await startRelayStub(t, {
    "/v1/registrations": (_request, response) => {
      response.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          session: "session-a",
          connection_id: "someone-else",
          resumed: false,
          resume_credential: "resume-v1.session-a.proof",
        }),
      );
    },
  });
  await assert.rejects(
    () =>
      newClient(origin).register({
        connectionId: "addin-1",
        name: "model.xlsx",
        activeSheet: "Revenue",
      }),
    /different connection/,
  );
});

test("results are posted as validated envelopes and failures surface", async (t) => {
  let status = 204;
  const { origin, seen } = await startRelayStub(t, {
    "/v1/results": (_request, response) => response.writeHead(status).end(),
  });
  const client = newClient(origin);
  const envelope = {
    version: "1.0.0",
    id: "request-1",
    session: "session-a",
    nonce: "nonce-1",
    delivery_id: "delivery-1",
    ok: true,
    result: {},
  };
  await client.postResult(envelope);
  assert.deepEqual(seen[0].body, envelope);

  status = 503;
  await assert.rejects(() => client.postResult(envelope), RelayError);
  // A malformed envelope never reaches the network.
  await assert.rejects(() => client.postResult({ version: "1.0.0" }), /Invalid result/);
  assert.equal(seen.length, 2);
});

test("recovery snapshot registration is authenticated, validated and correlation-complete", async (t) => {
  const { origin, seen } = await startRelayStub(t, {
    "/v1/recovery/snapshots": (_request, response, body) => {
      const request = JSON.parse(body);
      response.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          snapshot_id: request.snapshot_id,
          snapshot_digest: "a".repeat(64),
          footprint_digest: "b".repeat(64),
          restore_token: "restore-v1.payload.signature",
        }),
      );
    },
  });
  const snapshot = {
    version: 1,
    sheet_id: "sheet-1",
    address: "B10",
    row_count: 1,
    column_count: 1,
    cells: [[{ kind: "formula", formula: "=A1" }]],
    number_formats: [["General"]],
    footprint: { contents: true, number_format: false },
  };
  const result = await newClient(origin).registerRecoverySnapshot({
    id: "request-1",
    session: "session-a",
    nonce: "nonce-1",
    deliveryId: "delivery-1",
    operationId: "op-1",
    connectionId: "addin-1",
    operationKind: "set_range",
    snapshotId: "snapshot-1",
    snapshot,
  });
  assert.equal(seen[0].authorization, `Bearer ${secret}`);
  assert.deepEqual(seen[0].body, {
    version: "1.0.0",
    id: "request-1",
    session: "session-a",
    nonce: "nonce-1",
    delivery_id: "delivery-1",
    operation_id: "op-1",
    connection_id: "addin-1",
    operation_kind: "set_range",
    snapshot_id: "snapshot-1",
    snapshot,
  });
  assert.equal(result.snapshot_digest, "a".repeat(64));
});

test("recovery registration rejects a mismatched snapshot response", async (t) => {
  const { origin } = await startRelayStub(t, {
    "/v1/recovery/snapshots": (_request, response) => {
      response.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          snapshot_id: "snapshot-other",
          snapshot_digest: "a".repeat(64),
          footprint_digest: "b".repeat(64),
          restore_token: "restore-v1.payload.signature",
        }),
      );
    },
  });
  await assert.rejects(
    () =>
      newClient(origin).registerRecoverySnapshot({
        id: "request-1",
        session: "session-a",
        nonce: "nonce-1",
        deliveryId: "delivery-1",
        operationId: "op-1",
        connectionId: "addin-1",
        operationKind: "set_range",
        snapshotId: "snapshot-1",
        snapshot: {
          version: 1,
          sheet_id: "sheet-1",
          address: "A1",
          row_count: 1,
          column_count: 1,
          cells: [[{ kind: "blank" }]],
          number_formats: [["General"]],
          footprint: { contents: true, number_format: false },
        },
      }),
    /different snapshot/,
  );
});

test("recovery baseline registration is authenticated and correlation-complete", async (t) => {
  const { origin, seen } = await startRelayStub(t, {
    "/v1/recovery/baselines": (_request, response, body) => {
      const request = JSON.parse(body);
      response.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          snapshot_id: request.snapshot_id,
          baseline_digest: "b".repeat(64),
          baseline_attestation: "baseline-v1.payload.signature",
          state: "ready",
        }),
      );
    },
  });
  const baseline = {
    version: 1,
    sheet_id: "sheet-1",
    address: "B10",
    row_count: 1,
    column_count: 1,
    cells: [[{ kind: "number", value: 42 }]],
    number_formats: [["General"]],
    footprint: { contents: true, number_format: false },
  };
  const result = await newClient(origin).registerRecoveryBaseline({
    id: "request-1",
    session: "session-a",
    nonce: "nonce-1",
    deliveryId: "delivery-1",
    operationId: "op-1",
    connectionId: "addin-1",
    operationKind: "set_range",
    snapshotId: "snapshot-1",
    snapshotDigest: "a".repeat(64),
    footprintDigest: "c".repeat(64),
    baseline,
  });
  assert.equal(seen[0].authorization, `Bearer ${secret}`);
  assert.deepEqual(seen[0].body, {
    version: "1.0.0",
    id: "request-1",
    session: "session-a",
    nonce: "nonce-1",
    delivery_id: "delivery-1",
    operation_id: "op-1",
    connection_id: "addin-1",
    operation_kind: "set_range",
    snapshot_id: "snapshot-1",
    snapshot_digest: "a".repeat(64),
    footprint_digest: "c".repeat(64),
    baseline,
  });
  assert.equal(result.baseline_digest, "b".repeat(64));
  assert.equal(result.state, "ready");
});

test("restore authorization and restored commit preserve the exact delivery binding", async (t) => {
  const { origin, seen } = await startRelayStub(t, {
    "/v1/recovery/restore-authorizations": (_request, response) => {
      response.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          source_operation_id: "operation-source",
          operation_kind: "set_range",
          snapshot_id: "snapshot-1",
          snapshot_digest: "a".repeat(64),
          footprint_digest: "b".repeat(64),
          baseline_digest: "c".repeat(64),
        }),
      );
    },
    "/v1/recovery/restored": (_request, response, body) => {
      const request = JSON.parse(body);
      response.writeHead(200, { "Content-Type": "application/json" }).end(
        JSON.stringify({
          version: "1.0.0",
          source_operation_id: request.source_operation_id,
          snapshot_id: request.snapshot_id,
          state: "restored",
        }),
      );
    },
  });
  const request = {
    id: "request-restore",
    session: "session-a",
    nonce: "nonce-restore",
    deliveryId: "delivery-restore",
    operationId: "operation-restore",
    connectionId: "addin-1",
    restoreToken: "restore-v1.payload.signature",
  };
  const authorization = await newClient(origin).authorizeRecoveryRestore(request);
  assert.equal(authorization.source_operation_id, "operation-source");
  const result = await newClient(origin).markRecoveryRestored({
    ...request,
    sourceOperationId: authorization.source_operation_id,
    snapshotId: authorization.snapshot_id,
  });
  assert.equal(result.state, "restored");
  assert.equal(seen[0].authorization, `Bearer ${secret}`);
  assert.deepEqual(seen[0].body, {
    version: "1.0.0",
    id: "request-restore",
    session: "session-a",
    nonce: "nonce-restore",
    delivery_id: "delivery-restore",
    operation_id: "operation-restore",
    connection_id: "addin-1",
    restore_token: "restore-v1.payload.signature",
  });
  assert.deepEqual(seen[1].body, {
    ...seen[0].body,
    source_operation_id: "operation-source",
    snapshot_id: "snapshot-1",
  });
});

test("the event stream carries the session, connection and bearer", async (t) => {
  const { origin, seen } = await startRelayStub(t, {
    "/v1/events": (_request, response) => {
      response.writeHead(200, { "Content-Type": "text/event-stream" });
      response.write("event: ready\ndata: {}\n\n");
      response.write('event: command\nid: delivery-1\ndata: {"id":"request-1"}\n\n');
      response.end();
    },
  });
  const events = [];
  const controller = new AbortController();
  for await (const event of newClient(origin).events("session-a", "addin-1", controller.signal)) {
    events.push(event);
  }
  assert.deepEqual(
    events.map((event) => event.event),
    ["ready", "command"],
  );
  assert.match(seen[0].query, /session=session-a/);
  assert.match(seen[0].query, /connection_id=addin-1/);
  assert.equal(seen[0].authorization, `Bearer ${secret}`);
});

// ---------------------------------------------------------- transport loop

/** A controllable stand-in for the relay's HTTP surface. */
function fakeRelay() {
  const relay = {
    registrations: [],
    acknowledgements: [],
    posted: [],
    streams: [],
    sessionCounter: 0,
    rejectResume: false,
    failResults: 0,
    openStream: null,
  };

  relay.register = async (request) => {
    relay.registrations.push(request);
    if (request.resumeCredential) {
      if (relay.rejectResume) throw new ResumeRejectedError();
      return { session: "session-a", resumeCredential: request.resumeCredential, resumed: true };
    }
    relay.sessionCounter += 1;
    return {
      session: `session-${relay.sessionCounter}`,
      resumeCredential: `resume-v1.session-${relay.sessionCounter}.proof`,
      resumed: false,
    };
  };
  relay.acknowledge = async (acknowledgement) => {
    relay.acknowledgements.push(acknowledgement);
  };
  relay.postResult = async (envelope) => {
    if (relay.failResults > 0) {
      relay.failResults -= 1;
      throw new RelayError("relay unavailable", 503, true);
    }
    relay.posted.push(structuredClone(envelope));
  };
  relay.events = async function* (_session, _connectionId, signal) {
    const channel = newChannel();
    relay.streams.push(channel);
    relay.openStream = channel;
    const onAbort = () => channel.close();
    signal?.addEventListener("abort", onAbort, { once: true });
    try {
      yield* channel.iterate();
    } finally {
      signal?.removeEventListener("abort", onAbort);
    }
  };
  return relay;
}

function newChannel() {
  const pending = [];
  const waiting = [];
  let closed = false;
  return {
    emit(event, data) {
      const value = { event, id: "", data: typeof data === "string" ? data : JSON.stringify(data) };
      const next = waiting.shift();
      if (next) next({ value, done: false });
      else pending.push(value);
    },
    close() {
      closed = true;
      const next = waiting.shift();
      if (next) next({ value: undefined, done: true });
    },
    async *iterate() {
      while (true) {
        if (pending.length > 0) {
          yield pending.shift();
          continue;
        }
        if (closed) return;
        const result = await new Promise((resolve) => waiting.push(resolve));
        if (result.done) return;
        yield result.value;
      }
    },
  };
}

function readCommand(id, deliveryId) {
  return {
    version: "1.0.0",
    id,
    session: "session-1",
    tool: "get_selection",
    arguments: {},
    nonce: `nonce-${id}`,
    delivery_id: deliveryId,
  };
}

function setRangeCommand(id, deliveryId, operationId) {
  return {
    version: "1.0.0",
    id,
    session: "session-1",
    tool: "set_range",
    arguments: {
      operation_id: operationId,
      sheet: "Revenue",
      range: "B10",
      values: [[42]],
    },
    nonce: `nonce-${id}`,
    delivery_id: deliveryId,
    operation_id: operationId,
  };
}

function startTransport(t, relay, dispatcher, overrides = {}) {
  const statuses = [];
  let connections = 0;
  let retries = 0;
  const transport = new AddinTransport({
    client: relay,
    dispatcher,
    identity: async () => ({ name: "model.xlsx", activeSheet: "Revenue" }),
    newConnectionId: () => {
      connections += 1;
      return `addin-${connections}`;
    },
    // Backoff is instant in tests, so a reconnect bug would spin forever.
    // Stopping after a generous bound turns that into a readable failure
    // instead of exhausting memory.
    sleep: async () => {
      retries += 1;
      if (retries > 50) {
        transport.stop();
        relay.openStream?.close();
        throw new Error("the transport reconnected without making progress");
      }
    },
    onStatus: (status) => {
      if (statuses.length < 500) statuses.push(status);
    },
    ...overrides,
  });
  const finished = transport.run();
  t.after(async () => {
    transport.stop();
    relay.openStream?.close();
    await finished;
  });
  return { transport, statuses, finished };
}

async function settle() {
  for (let index = 0; index < 10; index += 1) await new Promise((resolve) => setImmediate(resolve));
}

function resultRetryClock() {
  const tasks = [];
  const delays = [];
  return {
    delays,
    schedule(callback, delay) {
      delays.push(delay);
      const task = { callback, active: true };
      tasks.push(task);
      return () => {
        task.active = false;
      };
    },
    get pending() {
      return tasks.filter((task) => task.active).length;
    },
    async tick() {
      const task = tasks.find((candidate) => candidate.active);
      assert.ok(task, "a result retry must be pending");
      task.active = false;
      task.callback();
      await settle();
    },
  };
}

test("stop aborts a hung registration and lets the run loop finish", async () => {
  const signals = [];
  const client = new RelayClient({
    origin: "https://localhost:3000",
    credential,
    fetch: hangingFetch(signals),
    scheduleRequestDeadline: () => () => {},
  });
  const transport = new AddinTransport({
    client,
    dispatcher: { dispatch: async () => assert.fail("registration never completed") },
    identity: async () => ({ name: "model.xlsx", activeSheet: "Revenue" }),
    newConnectionId: () => "addin-hung-registration",
    sleep: async () => new Promise(() => {}),
  });

  const finished = transport.run();
  await settle();
  assert.equal(signals.length, 1);
  await transport.stop();
  await finished;
  assert.equal(signals[0].aborted, true);
  assert.equal(transport.isRunning, false);
});

function terminalResult(command) {
  return {
    version: "1.0.0",
    id: command.id,
    session: command.session,
    nonce: command.nonce,
    delivery_id: command.delivery_id,
    operation_id: command.operation_id,
    execution_state: "succeeded",
    mutation_outcome: "applied",
    retry_safe: false,
    recovery: { state: "unavailable", reason: "recovery_not_supported" },
    ok: true,
    result: { success: true },
  };
}

test("a retained mutation result reaches the relay with SSE still connected and no new execution", async (t) => {
  const relay = fakeRelay();
  const clock = resultRetryClock();
  let executions = 0;
  const { transport, statuses } = startTransport(
    t,
    relay,
    {
      async dispatch(command) {
        executions++;
        return terminalResult(command);
      },
    },
    { scheduleResultRetry: clock.schedule },
  );
  await settle();
  relay.failResults = 1;
  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", setRangeCommand("retry-live", "delivery-1", "operation-live"));
  await settle();
  assert.equal(transport.retainedCount, 1);
  assert.equal(clock.pending, 1);
  relay.openStream.emit("heartbeat", {});
  await clock.tick();
  assert.equal(relay.registrations.length, 1);
  assert.equal(relay.posted.length, 1);
  assert.equal(relay.posted[0].operation_id, "operation-live");
  assert.equal(relay.posted[0].mutation_outcome, "applied");
  assert.equal(executions, 1);
  assert.equal(transport.retainedCount, 0);
  assert.equal(clock.pending, 0);
  assert.equal(statuses.at(-1).retained, 0);
});

test("result retries back off to the cap and stop cancels further attempts", async (t) => {
  const relay = fakeRelay();
  const clock = resultRetryClock();
  let attempts = 0;
  relay.postResult = async () => {
    attempts++;
    throw new Error("temporary network failure");
  };
  const { transport } = startTransport(
    t,
    relay,
    {
      async dispatch(command) {
        return terminalResult(command);
      },
    },
    {
      scheduleResultRetry: clock.schedule,
      retryBaseMs: 10,
      retryMaxMs: 25,
    },
  );
  await settle();
  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", setRangeCommand("retry-cap", "delivery-1", "operation-cap"));
  await settle();
  for (let index = 0; index < 3; index++) {
    assert.equal(clock.pending, 1);
    await clock.tick();
  }
  assert.deepEqual(clock.delays, [10, 20, 25, 25]);
  assert.equal(attempts, 4);
  transport.stop();
  assert.equal(clock.pending, 0);
  await settle();
  assert.equal(attempts, 4);
  assert.equal(transport.retainedCount, 1);
});

test("an outage after a working connection starts with short pauses and one message", async (t) => {
  const relay = fakeRelay();
  const register = relay.register.bind(relay);
  let offline = true;
  relay.register = async (...parts) => {
    if (offline) throw new Error("connection refused");
    return register(...parts);
  };
  const pauses = [];
  let wake = () => {};
  const { statuses } = startTransport(
    t,
    relay,
    { dispatch: async () => terminalResult({}) },
    {
      sleep: (ms) => {
        pauses.push(ms);
        return new Promise((resolve) => {
          wake = resolve;
        });
      },
    },
  );
  for (let index = 0; index < 4; index++) {
    await settle();
    wake();
  }
  await settle();
  assert.deepEqual(pauses, [500, 1000, 1500, 1500, 1500]);
  offline = false;
  wake();
  await settle();
  relay.openStream.emit("ready", {});
  await settle();
  const phases = statuses
    .map((status) => status.phase)
    .filter((phase, i, all) => phase !== all[i - 1]);
  assert.deepEqual(phases, ["registering", "reconnecting", "connected"]);
  offline = true;
  relay.openStream.close();
  await settle();
  assert.equal(pauses.at(-1), 500);
});

test("result retry budget exhausts without dropping or re-executing the command", async (t) => {
  const relay = fakeRelay();
  const clock = resultRetryClock();
  let attempts = 0;
  let executions = 0;
  relay.postResult = async () => {
    attempts += 1;
    throw new RelayError("temporary", 503, true);
  };
  const { transport } = startTransport(
    t,
    relay,
    {
      async dispatch(command) {
        executions += 1;
        return terminalResult(command);
      },
    },
    {
      scheduleResultRetry: clock.schedule,
      resultRetryLimit: 2,
      retryBaseMs: 10,
    },
  );
  await settle();
  relay.openStream.emit("ready", {});
  relay.openStream.emit(
    "command",
    setRangeCommand("retry-budget", "delivery-budget", "operation-budget"),
  );
  await settle();
  await clock.tick();
  await clock.tick();

  assert.equal(attempts, 3, "one initial POST plus two bounded retries");
  assert.equal(executions, 1);
  assert.equal(clock.pending, 0);
  assert.equal(transport.retainedCount, 1);
});

test("permanent result rejection stays retained and terminates the denied generation", async (t) => {
  const relay = fakeRelay();
  const clock = resultRetryClock();
  let attempts = 0;
  relay.postResult = async () => {
    attempts++;
    throw new RelayError("revoked credential", 403, false);
  };
  const { transport, statuses, finished } = startTransport(
    t,
    relay,
    {
      async dispatch(command) {
        return terminalResult(command);
      },
    },
    { scheduleResultRetry: clock.schedule },
  );
  await settle();
  relay.openStream.emit(
    "command",
    setRangeCommand("retry-denied", "delivery-1", "operation-denied"),
  );
  await settle();
  assert.equal(attempts, 1);
  assert.equal(clock.pending, 0);
  assert.equal(transport.retainedCount, 1);
  await finished;
  assert.equal(transport.isRunning, false);
  assert.equal(statuses.at(-1).phase, "failed");
});

test("timer delivery and reconnect share one in-flight result POST", async (t) => {
  const relay = fakeRelay();
  const clock = resultRetryClock();
  let attempts = 0,
    executions = 0,
    release;
  relay.postResult = async (envelope) => {
    attempts++;
    if (attempts === 1) throw new RelayError("temporary", 503, true);
    await new Promise((resolve) => {
      release = resolve;
    });
    relay.posted.push(structuredClone(envelope));
  };
  const { transport } = startTransport(
    t,
    relay,
    {
      async dispatch(command) {
        executions++;
        return terminalResult(command);
      },
    },
    { scheduleResultRetry: clock.schedule },
  );
  await settle();
  relay.openStream.emit("ready", {});
  relay.openStream.emit(
    "command",
    setRangeCommand("retry-overlap", "delivery-1", "operation-overlap"),
  );
  await settle();
  await clock.tick();
  assert.equal(attempts, 2);
  relay.openStream.close();
  await settle();
  relay.openStream.emit("ready", {});
  await settle();
  assert.equal(attempts, 2);
  release();
  await settle();
  assert.equal(relay.posted.length, 1);
  assert.equal(transport.retainedCount, 0);
  assert.equal(executions, 1);
});

test("a replay during result retry cannot settle a newer delivery with an old ACK", async (t) => {
  const relay = fakeRelay();
  const clock = resultRetryClock();
  const deliveries = [];
  let executions = 0,
    release;
  relay.postResult = async (envelope) => {
    deliveries.push(envelope.delivery_id);
    if (deliveries.length === 1) throw new RelayError("temporary", 503, true);
    if (deliveries.length === 2)
      await new Promise((resolve) => {
        release = resolve;
      });
    relay.posted.push(structuredClone(envelope));
  };
  const { transport } = startTransport(
    t,
    relay,
    {
      async dispatch(command) {
        executions++;
        return terminalResult(command);
      },
    },
    { scheduleResultRetry: clock.schedule },
  );
  await settle();
  relay.openStream.emit("command", readCommand("retry-replay", "delivery-1"));
  await settle();
  await clock.tick();
  relay.openStream.emit("command", readCommand("retry-replay", "delivery-2"));
  await settle();
  assert.deepEqual(deliveries, ["delivery-1", "delivery-1"]);
  release();
  await settle();
  assert.deepEqual(deliveries, ["delivery-1", "delivery-1", "delivery-2"]);
  assert.equal(relay.posted.at(-1).delivery_id, "delivery-2");
  assert.equal(executions, 1);
  assert.equal(transport.retainedCount, 0);
  assert.equal(clock.pending, 0);
});

test("a late retry ACK from a refused session cannot delete a new session result", async (t) => {
  const relay = fakeRelay();
  const clock = resultRetryClock();
  let attempts = 0,
    release;
  relay.postResult = async (envelope) => {
    attempts++;
    if (attempts === 1 || attempts === 3 || attempts === 4)
      throw new RelayError("temporary", 503, true);
    if (attempts === 2)
      await new Promise((resolve) => {
        release = resolve;
      });
    relay.posted.push(structuredClone(envelope));
  };
  const { transport } = startTransport(
    t,
    relay,
    {
      async dispatch(command) {
        return terminalResult(command);
      },
    },
    { scheduleResultRetry: clock.schedule },
  );
  await settle();
  relay.openStream.emit("command", readCommand("same-request", "old-delivery"));
  await settle();
  await clock.tick();
  relay.rejectResume = true;
  relay.openStream.close();
  await settle();
  assert.equal(transport.session, "session-2");
  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", {
    ...readCommand("same-request", "new-delivery"),
    session: "session-2",
  });
  await settle();
  assert.equal(transport.retainedCount, 1);
  // The lost session's still-pending POST must not block the new retry worker.
  assert.equal(clock.pending, 1);
  await clock.tick();
  assert.equal(attempts, 4);
  assert.equal(transport.retainedCount, 1);
  release();
  await settle();
  assert.equal(transport.retainedCount, 1);
  assert.equal(clock.pending, 1);
  await clock.tick();
  assert.equal(relay.posted.at(-1).session, "session-2");
  assert.equal(relay.posted.at(-1).delivery_id, "new-delivery");
  assert.equal(transport.retainedCount, 0);
});

test("the transport registers, answers a command and acknowledges it", async (t) => {
  const relay = fakeRelay();
  const dispatched = [];
  const dispatcher = {
    dispatch: async (command, transportContext) => {
      dispatched.push([command.id, transportContext.connectionId]);
      return {
        version: "1.0.0",
        id: command.id,
        session: command.session,
        nonce: command.nonce,
        delivery_id: command.delivery_id,
        ok: true,
        result: { address: "B2" },
      };
    },
  };
  const { transport } = startTransport(t, relay, dispatcher);
  await settle();

  assert.deepEqual(relay.registrations, [
    { connectionId: "addin-1", name: "model.xlsx", activeSheet: "Revenue" },
  ]);
  assert.equal(transport.session, "session-1");

  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", readCommand("request-1", "delivery-1"));
  await settle();

  assert.deepEqual(dispatched, [["request-1", "addin-1"]]);
  assert.equal(relay.posted.length, 1);
  assert.equal(relay.posted[0].id, "request-1");
  assert.equal(relay.acknowledgements.length, 1);
  assert.equal(relay.acknowledgements[0].delivery_id, "delivery-1");
  assert.equal(transport.retainedCount, 0, "a durably posted result is released");
});

test("the transport is idle only without a running command or an undelivered result", async (t) => {
  const relay = fakeRelay();
  const clock = resultRetryClock();
  let finish;
  const { transport } = startTransport(
    t,
    relay,
    {
      dispatch: (command) =>
        new Promise((resolve) => {
          finish = () => resolve(terminalResult(command));
        }),
    },
    { scheduleResultRetry: clock.schedule },
  );
  await settle();
  relay.failResults = 1;
  relay.openStream.emit("ready", {});
  assert.equal(transport.isIdle, true);
  relay.openStream.emit("command", setRangeCommand("idle", "delivery-1", "operation-idle"));
  await settle();
  assert.equal(transport.isIdle, false, "the command is still running");
  finish();
  await settle();
  assert.equal(transport.retainedCount, 1);
  assert.equal(transport.isIdle, false, "its result is not delivered yet");
  await clock.tick();
  assert.equal(transport.isIdle, true);
});

test("a lost mutation result is re-posted after reconnect without a second mutation", async (t) => {
  const relay = fakeRelay();
  let executions = 0;
  const dispatcher = {
    dispatch: async (command) => {
      executions += 1;
      return {
        version: "1.0.0",
        id: command.id,
        session: command.session,
        nonce: command.nonce,
        delivery_id: command.delivery_id,
        ok: true,
        result: {},
      };
    },
  };
  const { transport } = startTransport(t, relay, dispatcher);
  await settle();

  // The relay is unreachable exactly while the result is posted.
  relay.failResults = 1;
  relay.openStream.emit("ready", {});
  relay.openStream.emit(
    "command",
    setRangeCommand("request-1", "delivery-1", "operation-result-loss"),
  );
  await settle();
  assert.equal(executions, 1);
  assert.equal(relay.posted.length, 0);
  assert.equal(transport.retainedCount, 1, "an unacknowledged result must be retained");

  // Dropping the stream forces a reconnect.
  relay.openStream.close();
  await settle();
  assert.equal(relay.registrations.length, 2);
  assert.deepEqual(relay.registrations[1], {
    connectionId: "addin-2",
    name: "model.xlsx",
    activeSheet: "Revenue",
    resumeCredential: "resume-v1.session-1.proof",
  });

  relay.openStream.emit("ready", {});
  await settle();
  assert.equal(relay.posted.length, 1, "the retained result is re-posted on reconnect");
  assert.equal(executions, 1, "reconnect must not re-execute the command");
  assert.equal(transport.retainedCount, 0);
});

test("re-pairing resumes the same session and retains an unacknowledged result", async (t) => {
  const relay = fakeRelay();
  const registrations = [];
  const clients = ["old", "new"].map((credential) => ({
    register: async (request) => {
      registrations.push(credential);
      const registered = await relay.register(request);
      return request.resumeCredential ? { ...registered, session: "session-1" } : registered;
    },
    events: (...args) => relay.events(...args),
    acknowledge: (...args) => relay.acknowledge(...args),
    postResult: (...args) => relay.postResult(...args),
  }));
  let oldExecutions = 0;
  let newExecutions = 0;
  const result = (command) => ({
    version: "1.0.0",
    id: command.id,
    session: command.session,
    nonce: command.nonce,
    delivery_id: command.delivery_id,
    ok: true,
    result: {},
  });
  const oldDispatcher = {
    dispatch: async (command) => {
      oldExecutions += 1;
      return result(command);
    },
  };
  const newDispatcher = {
    dispatch: async (command) => {
      newExecutions += 1;
      return result(command);
    },
  };
  const { transport } = startTransport(t, clients[0], oldDispatcher);
  await settle();
  const originalSession = transport.session;
  relay.failResults = 1;
  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", setRangeCommand("request-1", "delivery-1", "rotation-op"));
  await settle();
  assert.equal(transport.retainedCount, 1);

  transport.updateConnection(clients[1], newDispatcher);
  await settle();
  assert.deepEqual(registrations, ["old", "new"]);
  assert.equal(transport.session, originalSession);
  assert.equal(relay.registrations[1].resumeCredential, "resume-v1.session-1.proof");
  relay.openStream.emit("ready", {});
  await settle();
  assert.equal(relay.posted.length, 1);
  assert.equal(relay.posted[0].id, "request-1");
  assert.equal(transport.retainedCount, 0);
  assert.equal(oldExecutions, 1, "the mutation is not executed again");

  relay.openStream.emit("command", readCommand("request-2", "delivery-2"));
  await settle();
  assert.equal(newExecutions, 1, "subsequent commands use the new dispatcher");
});

test("re-pairing wakes a transport waiting in reconnect backoff", async (t) => {
  const relay = fakeRelay();
  const oldClient = {
    ...relay,
    register: async () => {
      throw new Error("old credential rejected");
    },
  };
  const dispatcher = { dispatch: async () => assert.fail("no command expected") };
  const transport = new AddinTransport({
    client: oldClient,
    dispatcher,
    identity: async () => ({ name: "model.xlsx", activeSheet: "Revenue" }),
    newConnectionId: () => "addin-repaired",
    sleep: async () => new Promise(() => {}),
  });
  const finished = transport.run();
  t.after(async () => {
    transport.stop();
    await finished;
  });
  await settle();
  assert.equal(relay.registrations.length, 0);

  transport.updateConnection(relay, dispatcher);
  await settle();
  assert.equal(relay.registrations.length, 1);
  assert.equal(transport.session, "session-1");
});

test("stop drains a started command and retains its result for the next generation", async (t) => {
  const relay = fakeRelay();
  let release;
  const gate = new Promise((resolve) => {
    release = resolve;
  });
  let started = false;
  const dispatcher = {
    dispatch: async (command) => {
      started = true;
      await gate;
      return {
        version: "1.0.0",
        id: command.id,
        session: command.session,
        nonce: command.nonce,
        delivery_id: command.delivery_id,
        operation_id: command.operation_id,
        ok: true,
        result: {},
        mutation: {
          outcome: "applied",
          recovery: { state: "unavailable", reason: "fixture" },
        },
      };
    },
  };
  const transport = new AddinTransport({
    client: relay,
    dispatcher,
    identity: async () => ({ name: "model.xlsx", activeSheet: "Revenue" }),
    newConnectionId: () => "addin-drain",
    sleep: async () => new Promise(() => {}),
  });
  const firstRun = transport.run();
  t.after(async () => {
    await transport.stop();
    relay.openStream?.close();
  });
  await settle();
  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", setRangeCommand("request-drain", "delivery-drain", "op-drain"));
  await settle();
  assert.equal(started, true);

  let drained = false;
  const stopping = transport.stop().then(() => {
    drained = true;
  });
  await settle();
  assert.equal(drained, false, "stop waits for the already-started handler");
  release();
  await stopping;
  await firstRun;
  assert.equal(transport.retainedCount, 1);
  assert.equal(relay.posted.length, 0, "the stopped generation does not post through old auth");

  transport.updateConnection(relay, dispatcher);
  const secondRun = transport.run();
  await settle();
  relay.openStream.emit("ready", {});
  await settle();
  assert.equal(relay.posted.length, 1);
  assert.equal(relay.posted[0].id, "request-drain");
  assert.equal(transport.retainedCount, 0);
  await transport.stop();
  await secondRun;
});

test("a replayed delivery rebinds the delivery id without touching Excel", async (t) => {
  const relay = fakeRelay();
  let executions = 0;
  const dispatcher = {
    dispatch: async (command) => {
      executions += 1;
      return {
        version: "1.0.0",
        id: command.id,
        session: command.session,
        nonce: command.nonce,
        delivery_id: command.delivery_id,
        ok: true,
        result: {},
      };
    },
  };
  const { transport } = startTransport(t, relay, dispatcher);
  await settle();

  relay.failResults = 1;
  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", readCommand("request-1", "delivery-1"));
  await settle();
  assert.equal(transport.retainedCount, 1);

  // The relay replays the same request with a rotated delivery id.
  relay.openStream.emit("command", readCommand("request-1", "delivery-2"));
  await settle();
  assert.equal(executions, 1, "a replay must never run the command again");
  assert.equal(relay.posted.length, 1);
  assert.equal(relay.posted[0].delivery_id, "delivery-2", "the result follows the new delivery");
  assert.equal(relay.posted[0].id, "request-1", "request correlation stays exact");
  assert.equal(
    relay.acknowledgements.length,
    2,
    "every delivery is acknowledged, including a replay",
  );
});

test("a request already settled durably is never executed again", async (t) => {
  const relay = fakeRelay();
  let executions = 0;
  const dispatcher = {
    dispatch: async (command) => {
      executions += 1;
      return {
        version: "1.0.0",
        id: command.id,
        session: command.session,
        nonce: command.nonce,
        delivery_id: command.delivery_id,
        ok: true,
        result: {},
      };
    },
  };
  startTransport(t, relay, dispatcher);
  await settle();
  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", readCommand("request-1", "delivery-1"));
  await settle();
  assert.equal(executions, 1);
  assert.equal(relay.posted.length, 1);

  relay.openStream.emit("command", readCommand("request-1", "delivery-2"));
  await settle();
  assert.equal(executions, 1, "a settled request must not run again");
  assert.equal(relay.posted.length, 1, "and must not post a duplicate result");
});

test("a refused resume starts a new session and drops undeliverable results", async (t) => {
  const relay = fakeRelay();
  const dispatcher = {
    dispatch: async (command) => ({
      version: "1.0.0",
      id: command.id,
      session: command.session,
      nonce: command.nonce,
      delivery_id: command.delivery_id,
      ok: true,
      result: {},
    }),
  };
  const { transport } = startTransport(t, relay, dispatcher);
  await settle();

  relay.failResults = 1;
  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", readCommand("request-1", "delivery-1"));
  await settle();
  assert.equal(transport.retainedCount, 1);

  relay.rejectResume = true;
  relay.openStream.close();
  await settle();

  assert.equal(transport.session, "session-2", "a rejected credential yields a new session");
  assert.equal(
    transport.retainedCount,
    0,
    "results bound to the lost session cannot be delivered and are dropped",
  );
  assert.equal(relay.posted.length, 0);
});

test("an uncorrelatable or malformed command is ignored without stopping the loop", async (t) => {
  const relay = fakeRelay();
  let executions = 0;
  const dispatcher = {
    dispatch: async (command) => {
      executions += 1;
      return {
        version: "1.0.0",
        id: command.id,
        session: command.session,
        nonce: command.nonce,
        delivery_id: command.delivery_id,
        ok: true,
        result: {},
      };
    },
  };
  const { transport } = startTransport(t, relay, dispatcher);
  await settle();
  relay.openStream.emit("ready", {});
  relay.openStream.emit("command", "{not json");
  relay.openStream.emit("command", { id: "request-1" });
  relay.openStream.emit("unknown-event", {});
  relay.openStream.emit("heartbeat", {});
  await settle();

  assert.equal(executions, 0);
  assert.equal(relay.posted.length, 0);

  relay.openStream.emit("command", readCommand("request-1", "delivery-1"));
  await settle();
  assert.equal(executions, 1, "the loop still serves the next valid command");
  assert.equal(transport.session, "session-1");
});
