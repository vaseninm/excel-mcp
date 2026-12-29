import assert from "node:assert/strict";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { build } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));
async function load(path) {
  const result = await build({
    root,
    logLevel: "silent",
    ssr: { noExternal: true },
    build: { write: false, ssr: `${root}${path}`, rollupOptions: { output: { format: "es" } } },
  });
  const chunk = result.output.find((item) => item.type === "chunk" && item.isEntry);
  return import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString("base64")}`);
}
const { ActivityLog } = await load("src/taskpane/activity.ts");
const { Dispatcher } = await load("src/bridge/dispatcher.ts");

function log() {
  const views = [];
  let settled = 0;
  return {
    views,
    settled: () => settled,
    log: new ActivityLog(
      (view) => views.push(view),
      () => {
        settled += 1;
      },
    ),
  };
}
const write = { tool: "set_range", args: { sheet: "ШР", range: "A1:B3" }, operationId: "op" };
const applied = (restore, state = "pending") => ({
  ok: true,
  mutation_outcome: "applied",
  recovery: { state },
  result: { restore_supported: restore },
});
const rows = { tool: "delete_rows", args: { sheet: "ШР", row: 12, count: 3 } };
const asks = { ok: true, result: { requires_confirmation: true } };
const unknown = { ok: false, mutation_outcome: "unknown" };

test("finished work is visible in the workbook, so the pane stays quiet", () => {
  const { views, settled, log: activity } = log();
  const read = { tool: "get_range", args: { sheet: "ШР", range: "C1" } };
  for (const [command, envelope] of [
    [write, applied(true)],
    [write, applied(false)],
    [write, { ok: false, mutation_outcome: "not_applied" }],
    [read, { ok: true, result: {} }],
    [read, { ok: false }],
  ]) {
    activity.started(command);
    activity.settled(command, envelope);
  }
  assert.deepEqual(views, []);
  assert.equal(settled(), 5, "stored previous values are looked for after every command");
});

test("a question names the place and goes once the assistant continues or it expires", () => {
  const { views, log: activity } = log();
  activity.settled(rows, asks);
  assert.equal(views.at(-1).kind, "question");
  assert.match(views.at(-1).label, /Помощник просит подтвердить/);
  assert.equal(views.at(-1).text, "Хочет удалить строки: «ШР», строки 12–14");
  activity.started(rows);
  assert.equal(views.at(-1), null);
  activity.settled(
    { tool: "modify_sheet", args: { action: "delete", name: "Старый" }, operationId: "op" },
    asks,
  );
  assert.equal(views.at(-1).text, "Хочет удалить лист: «Старый»");
  activity.questionClosed();
  assert.equal(views.at(-1), null);
});

test("an unconfirmed change stays until the person has checked it", () => {
  const { views, log: activity } = log();
  activity.settled(write, unknown);
  assert.equal(views.at(-1).text, "«ШР», A1:B3");
  assert.match(views.at(-1).note, /не подтвердил/);
  activity.settled(rows, asks);
  assert.equal(views.at(-1).kind, "question");
  activity.started(rows);
  assert.equal(views.at(-1).kind, "doubt");
  activity.settled(rows, applied(true));
  assert.equal(views.at(-1).kind, "doubt");
  activity.checked();
  assert.equal(views.at(-1), null);
});

test("cell contents and restore tokens never reach the display", () => {
  const { views, log: activity } = log();
  const command = {
    ...write,
    args: { ...write.args, values: [["СЕКРЕТ"]], restore_token: "TOKEN" },
  };
  for (const base of [asks, unknown]) {
    const result = { ...base.result, restore_token: "TOKEN", after: { values: [["СЕКРЕТ"]] } };
    activity.settled(command, { ...base, result });
  }
  assert.equal(views.length, 2);
  assert.doesNotMatch(JSON.stringify(views), /СЕКРЕТ|TOKEN/);
});

test("a failing display cannot change a command result", async () => {
  const command = {
    version: "1.0.0",
    id: "request-1",
    session: "session-1",
    tool: "get_selection",
    arguments: {},
    nonce: "nonce-1",
    delivery_id: "delivery-1",
  };
  const handlers = {
    get_selection: async () => {
      throw new Error("handler");
    },
  };
  const broken = {
    started() {
      throw new Error("display");
    },
    settled() {
      throw new Error("display");
    },
  };
  const plain = await new Dispatcher(handlers).dispatch(command);
  assert.equal(plain.ok, false);
  assert.deepEqual(await new Dispatcher(handlers, undefined, broken).dispatch(command), plain);
});
