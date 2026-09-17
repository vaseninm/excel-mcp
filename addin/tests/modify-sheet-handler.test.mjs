import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { createModifySheetHandler } = await loadBridgeModule("src/excel/handlers.ts");

function command(args, operationId = "op-sheet") {
  return {
    session: "session-1",
    tool: "modify_sheet",
    args,
    requestId: "request-1",
    nonce: "nonce-1",
    deliveryId: "delivery-1",
    ...(operationId === undefined ? {} : { operationId }),
  };
}

function fakeSheetAdapter() {
  const calls = [];
  return {
    calls,
    adapter: {
      async create(input) {
        calls.push({ method: "create", input });
        return {
          workbook: "Book.xlsx",
          sheet: input.name,
          sheetId: "sheet-created",
          activeSheet: input.activate ? input.name : "Data",
          created: true,
        };
      },
      async rename(input) {
        calls.push({ method: "rename", input });
        return {
          workbook: "Book.xlsx",
          sheet: input.newName,
          sheetId: "sheet-data",
          activeSheet: input.newName,
          previousSheet: input.name,
          renamed: true,
        };
      },
      async delete(name) {
        calls.push({ method: "delete", name });
        return {
          workbook: "Book.xlsx",
          sheet: name,
          sheetId: "sheet-data",
          activeSheet: "Archive",
          remainingSheets: 1,
          deleted: true,
        };
      },
      async activate(name) {
        calls.push({ method: "activate", name });
        return {
          workbook: "Book.xlsx",
          sheet: name,
          sheetId: "sheet-archive",
          activeSheet: name,
          previousSheet: "Data",
          usedRange: { address: "A1:C4", rowCount: 4, columnCount: 3 },
        };
      },
      async setVisibility(input) {
        calls.push({ method: "setVisibility", input });
        return {
          workbook: "Book.xlsx",
          sheet: input.name,
          sheetId: "sheet-data",
          activeSheet: input.visible ? "Archive" : "Archive",
          previousVisibility: input.visible ? "Hidden" : "Visible",
          visibility: input.visible ? "Visible" : "Hidden",
          changed: true,
        };
      },
    },
  };
}

test("modify_sheet delete preview is non-mutating and schema-shaped", async () => {
  const fake = fakeSheetAdapter();
  const outcome = await createModifySheetHandler(fake.adapter)(
    command({ action: "delete", name: "Data", force: false }, undefined),
  );
  assert.deepEqual(outcome, {
    result: {
      requires_confirmation: true,
      session: "session-1",
      scope: "sheet",
      sheet: "Data",
      affected_object: "Data",
      summary: "Delete sheet 'Data'",
      restore_supported: false,
    },
  });
  assert.deepEqual(fake.calls, []);
});

test("modify_sheet maps every executing action to the modular sheet adapter", async () => {
  const fake = fakeSheetAdapter();
  const handler = createModifySheetHandler(fake.adapter);

  const created = await handler(command({ action: "create", name: "Report", activate: false }));
  assert.equal(created.result.action, "create");
  assert.equal(created.result.active_sheet, "Data");
  assert.equal(created.mutation.outcome, "applied");

  const renamed = await handler(command({ action: "rename", name: "Data", new_name: "Revenue" }));
  assert.equal(renamed.result.previous_sheet, "Data");
  assert.equal(renamed.result.sheet, "Revenue");

  const activated = await handler(command({ action: "activate", name: "Archive" }));
  assert.deepEqual(activated.result.used_range, {
    address: "A1:C4",
    row_count: 4,
    column_count: 3,
  });

  const hidden = await handler(command({ action: "hide", name: "Data" }));
  assert.equal(hidden.result.visibility, "Hidden");
  const unhidden = await handler(command({ action: "unhide", name: "Data" }));
  assert.equal(unhidden.result.visibility, "Visible");

  const deleted = await handler(command({ action: "delete", name: "Data", force: true }));
  assert.equal(deleted.result.deleted, true);
  assert.equal(deleted.result.remaining_sheets, 1);

  assert.deepEqual(fake.calls, [
    { method: "create", input: { name: "Report", activate: false } },
    { method: "rename", input: { name: "Data", newName: "Revenue" } },
    { method: "activate", name: "Archive" },
    { method: "setVisibility", input: { name: "Data", visible: false } },
    { method: "setVisibility", input: { name: "Data", visible: true } },
    { method: "delete", name: "Data" },
  ]);
  for (const outcome of [created, renamed, activated, hidden, unhidden, deleted]) {
    assert.equal(outcome.result.scope, "sheet");
    assert.equal(outcome.result.affected_object, outcome.result.sheet);
    assert.equal(outcome.result.restore_supported, false);
    assert.equal(typeof outcome.result.summary, "string");
    assert.deepEqual(outcome.mutation.recovery, {
      state: "unavailable",
      reason: "recovery_not_supported",
    });
  }
});

test("modify_sheet rejects malformed direct calls before the adapter", async () => {
  const fake = fakeSheetAdapter();
  const handler = createModifySheetHandler(fake.adapter);
  await assert.rejects(
    () => handler(command({ action: "create", name: "Report" }, "")),
    (error) => error?.code === "INVALID_ARGUMENTS" && error?.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler(command({ action: "rename", name: "Data" })),
    (error) => error?.code === "INVALID_ARGUMENTS" && error?.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler(command({ action: "unsupported", name: "Data" })),
    (error) => error?.code === "INVALID_ARGUMENTS" && error?.mutationOutcome === "not_applied",
  );
  assert.deepEqual(fake.calls, []);
});
