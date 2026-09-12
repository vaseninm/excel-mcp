import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { build } from "vite";

const addinRoot = new URL("../", import.meta.url);
const fixturesUrl = new URL("../../shared/fixtures/protocol.json", import.meta.url);

async function loadProtocolModule() {
  const output = await build({
    root: fileURLToPath(addinRoot),
    logLevel: "silent",
    ssr: { noExternal: true },
    build: {
      write: false,
      ssr: fileURLToPath(new URL("src/bridge/protocol.ts", addinRoot)),
      rollupOptions: { output: { format: "es" } },
    },
  });
  const bundles = Array.isArray(output) ? output : [output];
  const entry = bundles
    .flatMap((bundle) => bundle.output)
    .find((item) => item.type === "chunk" && item.isEntry);
  assert.ok(entry, "Vite should emit a protocol validation entry module");
  return import(`data:text/javascript;base64,${Buffer.from(entry.code).toString("base64")}`);
}

const protocol = await loadProtocolModule();
const fixtures = JSON.parse(await readFile(fixturesUrl, "utf8"));

test("shared protocol fixtures are a non-empty fixture array", () => {
  assert.ok(Array.isArray(fixtures));
  assert.ok(fixtures.length > 0);
});

for (const fixture of fixtures) {
  test(`protocol fixture: ${fixture.name}`, () => {
    assert.equal(typeof fixture.schema, "string");
    assert.equal(typeof fixture.valid, "boolean");
    const outcome = protocol.validateSchema(fixture.schema, fixture.data);
    assert.equal(outcome.valid, fixture.valid, JSON.stringify(outcome.errors ?? []));
  });
}

const mutationCommand = {
  version: "1.0.0",
  id: "request-1",
  session: "session-1",
  tool: "set_range",
  arguments: {
    session: "session-1",
    operation_id: "operation-1",
    sheet: "Sheet1",
    range: "A1",
    values: [[42]],
  },
  nonce: "nonce-1",
  delivery_id: "delivery-1",
  operation_id: "operation-1",
};

test("command validation rejects semantic operation and explicit session mismatches", () => {
  assert.equal(protocol.validateCommand(mutationCommand).valid, true);
  assert.equal(
    protocol.validateCommand({ ...mutationCommand, operation_id: "operation-2" }).valid,
    false,
  );
  assert.equal(protocol.validateCommand({ ...mutationCommand, session: "session-2" }).valid, false);
});

test("relay-local tools cannot be dispatched to the add-in command envelope", () => {
  assert.equal(
    protocol.validateCommand({ ...mutationCommand, tool: "get_operation_status" }).valid,
    false,
  );
});

test("validation rejects non-serializable values before accepting unconstrained result bodies", () => {
  const fixture = fixtures.find(
    (candidate) =>
      candidate.name === "read result" && candidate.schema === "result" && candidate.valid,
  );
  assert.ok(fixture, "fixtures should include a valid read result");

  const invalidValues = [Number.NaN, new Date(), undefined];
  for (const value of invalidValues) {
    const outcome = protocol.validateResult({ ...fixture.data, result: value });
    assert.equal(outcome.valid, false);
    assert.match(outcome.errors[0]?.message ?? "", /finite plain JSON/);
  }

  const cyclic = {};
  cyclic.self = cyclic;
  const outcome = protocol.validateResult({ ...fixture.data, result: cyclic });
  assert.equal(outcome.valid, false);
  assert.match(outcome.errors[0]?.message ?? "", /finite plain JSON/);
});

test("plain JSON validation does not execute array getters", () => {
  let getterCalls = 0;
  const accessorBacked = [0];
  Object.defineProperty(accessorBacked, "0", {
    configurable: true,
    enumerable: true,
    get() {
      getterCalls += 1;
      return 1;
    },
  });

  assert.equal(protocol.validateSchema("values", [accessorBacked]).valid, false);
  assert.equal(getterCalls, 0);
});

test("command boundary rejects malformed input before the fake executor", () => {
  let executions = 0;
  const execute = (command) => {
    protocol.assertValidCommand(command);
    executions += 1;
  };

  const rejected = [
    { ...mutationCommand, version: "2.0.0" },
    { ...mutationCommand, tool: "list_workbooks" },
    { ...mutationCommand, arguments: { ...mutationCommand.arguments, range: "not-a-range" } },
    { ...mutationCommand, operation_id: "other-operation" },
  ];
  for (const command of rejected) {
    assert.throws(() => execute(command), protocol.ProtocolValidationError);
  }
  assert.equal(executions, 0);

  execute(mutationCommand);
  assert.equal(executions, 1);
});
