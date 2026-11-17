import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { createDeleteRowsHandler, createModifyStructureHandler } =
  await loadBridgeModule("src/excel/handlers.ts");
const { Dispatcher } = await loadBridgeModule("src/bridge/dispatcher.ts");

function command(args, operationId = "op-structure") {
  return {
    session: "session-1",
    tool: "modify_structure",
    args,
    requestId: "request-1",
    nonce: "nonce-1",
    deliveryId: "delivery-1",
    ...(operationId === undefined ? {} : { operationId }),
  };
}

function fakeStructureAdapter() {
  const calls = [];
  const rowResult = (input) => ({
    workbook: "Book.xlsx",
    sheet: input.sheet,
    sheetId: "sheet-data",
    address: `${input.row}:${input.row + input.count - 1}`,
    row: input.row,
    count: input.count,
  });
  const columnResult = (input) => ({
    workbook: "Book.xlsx",
    sheet: input.sheet,
    sheetId: "sheet-data",
    address: input.count === 1 ? `${input.column}:${input.column}` : `${input.column}:D`,
    column: input.column,
    count: input.count,
  });
  return {
    calls,
    adapter: {
      async insertRows(input) {
        calls.push({ method: "insertRows", input });
        return rowResult(input);
      },
      async deleteRows(input) {
        calls.push({ method: "deleteRows", input });
        return rowResult(input);
      },
      async setRowsHidden(input, hidden) {
        calls.push({ method: "setRowsHidden", input, hidden });
        return rowResult(input);
      },
      async setRowHeight(input, height) {
        calls.push({ method: "setRowHeight", input, height });
        return rowResult(input);
      },
      async insertColumns(input) {
        calls.push({ method: "insertColumns", input });
        return columnResult(input);
      },
      async deleteColumns(input) {
        calls.push({ method: "deleteColumns", input });
        return columnResult(input);
      },
      async setColumnsHidden(input, hidden) {
        calls.push({ method: "setColumnsHidden", input, hidden });
        return columnResult(input);
      },
      async setColumnWidth(input, width) {
        calls.push({ method: "setColumnWidth", input, width });
        return columnResult(input);
      },
      async autofitRows(input) {
        calls.push({ method: "autofitRows", input });
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          address: input.range,
        };
      },
      async autofitColumns(input) {
        calls.push({ method: "autofitColumns", input });
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          address: input.range,
        };
      },
      async freezePanes(input) {
        calls.push({ method: "freezePanes", input });
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          address: input.range,
        };
      },
      async unfreezePanes(input) {
        calls.push({ method: "unfreezePanes", input });
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          address: "A1",
        };
      },
      async mergeRange(input) {
        calls.push({ method: "mergeRange", input });
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          address: input.range,
        };
      },
      async unmergeRange(input) {
        calls.push({ method: "unmergeRange", input });
        return {
          workbook: "Book.xlsx",
          sheet: input.sheet,
          sheetId: "sheet-data",
          address: input.range,
        };
      },
    },
  };
}

test("delete_rows publishes a preview and forwards only confirmed whole-row deletion", async () => {
  const fake = fakeStructureAdapter();
  const dispatcher = new Dispatcher({ delete_rows: createDeleteRowsHandler(fake.adapter) });
  const request = {
    version: "1.0.0",
    id: "delete-request",
    nonce: "delete-nonce",
    delivery_id: "delete-delivery",
    tool: "delete_rows",
    session: "session-1",
  };
  const args = { sheet: "Data", row: 4, count: 3 };
  const preview = await dispatcher.dispatch({ ...request, arguments: args });
  assert.equal(preview.result.affected_range, "4:6");
  assert.equal(preview.result.requires_confirmation, true);
  const rejected = await dispatcher.dispatch({ ...request, arguments: { ...args, force: true } });
  assert.equal(rejected.error.code, "INVALID_ARGUMENTS");
  assert.deepEqual(fake.calls, []);
  const deletion = await dispatcher.dispatch({
    ...request,
    operation_id: "delete-confirmed",
    arguments: { ...args, force: true, operation_id: "delete-confirmed" },
  });
  assert.equal(deletion.mutation_outcome, "applied");
  assert.equal(deletion.result.restore_supported, false);
  assert.deepEqual(fake.calls, [{ method: "deleteRows", input: { ...args, address: "4:6" } }]);
});

test("modify_structure delete previews validate geometry without touching Excel", async () => {
  const fake = fakeStructureAdapter();
  const handler = createModifyStructureHandler(fake.adapter);
  assert.deepEqual(
    await handler(
      command({ action: "delete_rows", sheet: "Data", row: 4, count: 3, force: false }, undefined),
    ),
    {
      result: {
        requires_confirmation: true,
        session: "session-1",
        scope: "range",
        sheet: "Data",
        affected_range: "4:6",
        summary: "Delete rows 4:6 on 'Data'",
        restore_supported: false,
      },
    },
  );
  assert.equal(
    (
      await handler(
        command({ action: "delete_columns", sheet: "Data", column: "B", count: 2 }, undefined),
      )
    ).result.affected_range,
    "B:C",
  );
  assert.deepEqual(fake.calls, []);
});

test("modify_structure maps native row and column actions with recovery unavailable", async () => {
  const fake = fakeStructureAdapter();
  const handler = createModifyStructureHandler(fake.adapter);
  const requests = [
    { action: "insert_rows", sheet: "Data", row: 2, count: 1 },
    { action: "delete_rows", sheet: "Data", row: 3, count: 2, force: true },
    { action: "hide_rows", sheet: "Data", row: 5, count: 2 },
    { action: "unhide_rows", sheet: "Data", row: 5, count: 2 },
    { action: "set_row_height", sheet: "Data", row: 2, count: 3, height: 24.5 },
    { action: "insert_columns", sheet: "Data", column: "C", count: 2 },
    { action: "delete_columns", sheet: "Data", column: "C", count: 2, force: true },
    { action: "hide_columns", sheet: "Data", column: "C", count: 2 },
    { action: "unhide_columns", sheet: "Data", column: "C", count: 2 },
    { action: "set_column_width", sheet: "Data", column: "C", count: 2, width: 18 },
    { action: "autofit_rows", sheet: "Data", range: "B2:A1" },
    { action: "autofit_columns", sheet: "Data", range: "$C$3:$D$4" },
    { action: "freeze_panes", sheet: "Data", range: "$C$4" },
    { action: "unfreeze_panes", sheet: "Data" },
    { action: "merge", sheet: "Data", range: "B2:A1" },
    { action: "unmerge", sheet: "Data", range: "$C$3:$D$4" },
  ];
  const outcomes = [];
  for (const request of requests) outcomes.push(await handler(command(request)));

  assert.deepEqual(
    outcomes.map(({ result }) => result.action),
    requests.map(({ action }) => action),
  );
  assert.equal(outcomes[2].result.hidden, true);
  assert.equal(outcomes[3].result.hidden, false);
  assert.equal(outcomes[7].result.hidden, true);
  assert.equal(outcomes[8].result.hidden, false);
  assert.equal(outcomes[4].result.height, 24.5);
  assert.equal(outcomes[9].result.width, 18);
  assert.equal(outcomes[10].result.affected_range, "A1:B2");
  assert.equal(outcomes[11].result.affected_range, "C3:D4");
  assert.equal(outcomes[12].result.first_unfrozen_cell, "C4");
  assert.equal(outcomes[13].result.first_unfrozen_cell, "A1");
  assert.equal(outcomes[14].result.merged, true);
  assert.equal(outcomes[15].result.merged, false);
  for (const outcome of outcomes) {
    assert.equal(outcome.result.scope, "range");
    assert.equal(outcome.result.sheet, "Data");
    assert.equal(outcome.result.restore_supported, false);
    assert.equal(typeof outcome.result.summary, "string");
    assert.equal(outcome.mutation.outcome, "applied");
    assert.deepEqual(outcome.mutation.recovery, {
      state: "unavailable",
      reason: "recovery_not_supported",
    });
  }
  assert.deepEqual(
    fake.calls.map(({ method }) => method),
    [
      "insertRows",
      "deleteRows",
      "setRowsHidden",
      "setRowsHidden",
      "setRowHeight",
      "insertColumns",
      "deleteColumns",
      "setColumnsHidden",
      "setColumnsHidden",
      "setColumnWidth",
      "autofitRows",
      "autofitColumns",
      "freezePanes",
      "unfreezePanes",
      "mergeRange",
      "unmergeRange",
    ],
  );
});

test("modify_structure rejects invalid geometry before calling its adapter", async () => {
  const fake = fakeStructureAdapter();
  const handler = createModifyStructureHandler(fake.adapter);
  await assert.rejects(
    () => handler(command({ action: "insert_rows", sheet: "Data", row: 0, count: 1 })),
    (error) => error?.code === "INVALID_ARGUMENTS" && error?.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler(command({ action: "insert_columns", sheet: "Data", column: "XFD", count: 2 })),
    (error) => error?.code === "INVALID_ARGUMENTS" && error?.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler(command({ action: "hide_rows", sheet: "Data", row: 1, count: 1 }, "")),
    (error) => error?.code === "INVALID_ARGUMENTS" && error?.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () =>
      handler(command({ action: "set_row_height", sheet: "Data", row: 1, count: 1, height: -1 })),
    (error) => error?.code === "INVALID_ARGUMENTS" && error?.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler(command({ action: "autofit_rows", sheet: "Data", range: "A:A" })),
    (error) => error?.code === "RANGE_INVALID" && error?.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler(command({ action: "freeze_panes", sheet: "Data", range: "A1:A2" })),
    (error) => error?.code === "INVALID_ARGUMENTS" && error?.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler(command({ action: "freeze_panes", sheet: "Data", range: "A:A" })),
    (error) => error?.code === "RANGE_INVALID" && error?.mutationOutcome === "not_applied",
  );
  await assert.rejects(
    () => handler(command({ action: "merge", sheet: "Data", range: "XFE1" })),
    (error) => error?.code === "RANGE_INVALID" && error?.mutationOutcome === "not_applied",
  );
  assert.deepEqual(fake.calls, []);
});
