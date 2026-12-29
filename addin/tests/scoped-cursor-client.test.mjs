import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { RelayClient, addinCursorsPath, cursorsPath } = await loadBridgeModule(
  "src/bridge/relay-client.ts",
);
const { ScopedCredential } = await loadBridgeModule("src/bridge/managed-pairing.ts");
const { readRangePage } = await loadBridgeModule("src/excel/range-pagination.ts");
const credential = ScopedCredential.parse(`addin-v1.${randomBytes(32).toString("base64url")}`);
const origin = "https://127.0.0.1:33017";
const context = {
  session: "session-a",
  requestId: "request-a",
  nonce: "nonce-a",
  deliveryId: "delivery-a",
  tool: "get_range",
  args: {},
  mutation: false,
  signal: new AbortController().signal,
};
const json = (value) =>
  new Response(JSON.stringify(value), { headers: { "Content-Type": "application/json" } });
function fixture({ maxCells = 1 } = {}) {
  const requests = [];
  const states = new Map();
  let sequence = 0;
  let rejectRegistration = false;
  const client = new RelayClient({
    origin,
    credential,
    fetch: async (url, init) => {
      requests.push({ url, init });
      const path = new URL(url).pathname;
      if (path === "/v1/registrations") {
        if (rejectRegistration) return new Response("denied", { status: 403 });
        const body = JSON.parse(init.body);
        return json({
          version: "1.0.0",
          session: "session-a",
          connection_id: body.connection_id,
          resumed: !!body.resume_credential,
          ...(body.resume_credential ? {} : { resume_credential: "resume-v1.session-a.proof" }),
        });
      }
      assert.ok(path.startsWith(addinCursorsPath));
      assert.equal(init.redirect, "error");
      assert.equal(init.credentials, "omit");
      assert.equal(init.cache, "no-store");
      assert.equal(init.referrerPolicy, "no-referrer");
      assert.equal(init.headers.get("X-Excel-Session"), "session-a");
      assert.ok(init.headers.get("X-Excel-Connection"));
      assert.match(init.headers.get("Authorization"), /^Bearer addin-v1\./);
      if (path === addinCursorsPath) {
        if (init.method === "GET")
          return json({
            version: "1.0.0",
            max_cells: maxCells,
            max_bytes: 4096,
            cursor_ttl_seconds: 300,
          });
        const body = JSON.parse(init.body);
        const token = `cursor-v1.fixture-${++sequence}`;
        states.set(token, { kind: body.kind, state: body.state });
        return json({ version: "1.0.0", cursor: token });
      }
      const token = decodeURIComponent(path.slice(addinCursorsPath.length + 1));
      if (init.method === "DELETE") {
        states.delete(token);
        return new Response(null, { status: 204 });
      }
      const body = JSON.parse(init.body),
        stored = states.get(token);
      if (!stored) return new Response("expired", { status: 410 });
      if (stored.kind !== body.kind) return new Response("invalid", { status: 400 });
      states.delete(token);
      return json({ version: "1.0.0", state: stored.state });
    },
  });
  return {
    client,
    requests,
    states,
    setRejectRegistration(value) {
      rejectRegistration = value;
    },
  };
}
const register = (client) =>
  client.register({ connectionId: "book-connection-a", name: "Book.xlsx", activeSheet: "Data" });

test("scoped cursor operations require proven registration before sending any request", async () => {
  const ctx = fixture();
  for (const operation of [
    () => ctx.client.limits(),
    () => ctx.client.saveCursor("range", {}),
    () => ctx.client.consumeCursor("range", "cursor"),
    () => ctx.client.remove("cursor"),
  ])
    await assert.rejects(operation, /registered workbook session/);
  assert.equal(ctx.requests.length, 0);
});

test("scoped range/find save/take/delete use only the separate route with session headers", async () => {
  const ctx = fixture();
  await register(ctx.client);
  assert.equal((await ctx.client.limits()).maxCells, 1);
  const token = await ctx.client.saveCursor("find", { progress: 1 });
  assert.deepEqual(await ctx.client.consumeCursor("find", token), { progress: 1 });
  const removed = await ctx.client.saveCursor("range", { page: 1 });
  await ctx.client.remove(removed);
  assert.equal(ctx.states.size, 0);
  assert.ok(
    ctx.requests
      .slice(1)
      .every(
        ({ url, init }) =>
          url.startsWith(origin + addinCursorsPath) &&
          init.headers.get("X-Excel-Connection") === "book-connection-a",
      ),
  );
  assert.ok(ctx.requests.every(({ url }) => new URL(url).pathname !== cursorsPath));
});

test("resume updates cursor connection only after a validated successful response", async () => {
  const ctx = fixture();
  const book = await register(ctx.client);
  await ctx.client.register({
    connectionId: "book-new",
    name: "Book.xlsx",
    activeSheet: "Data",
    resumeCredential: book.resumeCredential,
  });
  await ctx.client.limits();
  assert.equal(ctx.requests.at(-1).init.headers.get("X-Excel-Connection"), "book-new");
  ctx.setRejectRegistration(true);
  await assert.rejects(() =>
    ctx.client.register({
      connectionId: "not-confirmed",
      name: "Book.xlsx",
      activeSheet: "Data",
      resumeCredential: book.resumeCredential,
    }),
  );
  await ctx.client.limits();
  assert.equal(ctx.requests.at(-1).init.headers.get("X-Excel-Connection"), "book-new");
});

test("ordinary small get_range works with the registered scoped cursor limits route", async () => {
  const ctx = fixture({ maxCells: 10 });
  await register(ctx.client);
  let reads = 0;
  const adapter = {
    async getRange(input) {
      reads++;
      return {
        workbook: "Book.xlsx",
        sheet: "Data",
        sheetId: "sheet-data",
        sheetGeometry: "A1:A2",
        address: input.range,
        rowCount: 1,
        columnCount: 1,
        include: input.include,
        values: [[42]],
      };
    },
  };
  const page = await readRangePage(
    context,
    { sheet: "Data", range: "A1", include: ["values"], representation: "json" },
    adapter,
    ctx.client,
  );
  assert.deepEqual(page.values, [[42]]);
  assert.equal(page.truncated, false);
  assert.equal(reads, 1);
  assert.equal(ctx.requests.length, 2);
  assert.equal(ctx.requests[1].url, origin + addinCursorsPath);
});

test("range continuation stays one-shot through the scoped client and resumes without rereading first page", async () => {
  const ctx = fixture();
  await register(ctx.client);
  const reads = [];
  const adapter = {
    async getRange(input) {
      reads.push(input.range);
      return {
        workbook: "Book.xlsx",
        sheet: "Data",
        sheetId: "sheet-data",
        sheetGeometry: "A1:A2",
        address: input.range,
        rowCount: 1,
        columnCount: 1,
        include: input.include,
        values: [[input.range]],
      };
    },
  };
  const input = { sheet: "Data", range: "A1:A2", include: ["values"], representation: "json" };
  const first = await readRangePage(context, input, adapter, ctx.client);
  assert.equal(first.truncated, true);
  assert.ok(first.next_cursor);
  const last = await readRangePage(
    context,
    { ...input, cursor: first.next_cursor },
    adapter,
    ctx.client,
  );
  assert.equal(last.truncated, false);
  assert.deepEqual(reads, ["A1", "A2"]);
  await assert.rejects(
    () => ctx.client.consume(first.next_cursor),
    (error) => error.cursorExpired === true,
  );
  assert.equal(ctx.states.size, 0);
});

test("legacy owner cursor behavior retains its old path and requires no new headers", async () => {
  let calls = 0;
  const client = new RelayClient({
    origin,
    credential: {
      authorize(headers) {
        headers.set("Authorization", "Bearer owner-fixture");
      },
    },
    fetch: async (url, init) => {
      calls++;
      assert.equal(url, origin + cursorsPath);
      assert.equal(init.headers.has("X-Excel-Session"), false);
      assert.equal(init.headers.has("X-Excel-Connection"), false);
      return json({ version: "1.0.0", max_cells: 10, max_bytes: 4096, cursor_ttl_seconds: 300 });
    },
  });
  await client.limits();
  assert.equal(calls, 1);
});
