import assert from "node:assert/strict";
import { createServer } from "node:http";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { ServerSentEventParser } = await loadBridgeModule("src/bridge/sse.ts");
const { RelayClient, ResumeRejectedError, RelayError } = await loadBridgeModule(
  "src/bridge/relay-client.ts",
);
const { AddinTransport } = await loadBridgeModule("src/bridge/transport.ts");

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

function newClient(origin) {
  return new RelayClient({
    origin: "https://localhost:3000",
    credential,
    fetch: httpsBridgedFetch(origin),
  });
}

test("the client rejects a non-HTTPS relay origin", () => {
  assert.throws(() => new RelayClient({ origin: "http://localhost:3000", credential }), /HTTPS/);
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
  relay.events = async function* () {
    const channel = newChannel();
    relay.streams.push(channel);
    relay.openStream = channel;
    yield* channel.iterate();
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

test("the transport registers, answers a command and acknowledges it", async (t) => {
  const relay = fakeRelay();
  const dispatched = [];
  const dispatcher = {
    dispatch: async (command) => {
      dispatched.push(command.id);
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

  assert.deepEqual(dispatched, ["request-1"]);
  assert.equal(relay.posted.length, 1);
  assert.equal(relay.posted[0].id, "request-1");
  assert.equal(relay.acknowledgements.length, 1);
  assert.equal(relay.acknowledgements[0].delivery_id, "delivery-1");
  assert.equal(transport.retainedCount, 0, "a durably posted result is released");
});

test("a reconnect resumes the same session and re-posts an undelivered result", async (t) => {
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
  relay.openStream.emit("command", readCommand("request-1", "delivery-1"));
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
