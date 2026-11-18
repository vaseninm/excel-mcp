import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { OfficeConditionalFormatObjectAdapter, OfficeDataValidationObjectAdapter } =
  await loadBridgeModule("src/excel/format-validation-object-adapters.ts");

function fakeExcel() {
  const state = {
    runs: 0,
    syncs: 0,
    nextFormat: 1,
    formats: [],
    validations: new Map(),
    operations: [],
  };

  function simpleFormat(record) {
    return {
      font: record.format.font,
      fill: record.format.fill,
      get numberFormat() {
        return record.format.numberFormat;
      },
      set numberFormat(value) {
        record.format.numberFormat = value;
      },
    };
  }

  function formatProxy(record) {
    return {
      get id() {
        return record.id;
      },
      get type() {
        return record.type;
      },
      isNullObject: false,
      load(properties) {
        state.operations.push({ kind: "load-format", id: record.id, properties });
      },
      custom: {
        rule: {
          get formula() {
            return record.rule.formula;
          },
          set formula(value) {
            record.rule = { formula: value };
          },
        },
        format: simpleFormat(record),
      },
      cellValue: {
        get rule() {
          return record.rule;
        },
        set rule(value) {
          record.rule = { ...value };
        },
        format: simpleFormat(record),
      },
      getRangeOrNullObject() {
        return rangeProxy(record.range);
      },
      setRanges(range) {
        record.range = range.address;
        state.operations.push({ kind: "move-format", id: record.id, range: range.address });
      },
      delete() {
        state.formats = state.formats.filter((item) => item !== record);
        state.operations.push({ kind: "delete-format", id: record.id });
      },
    };
  }

  function formatCollection(defaultRange) {
    return {
      get items() {
        return state.formats.map(formatProxy);
      },
      load(properties) {
        state.operations.push({ kind: "load-formats", properties });
      },
      add(type) {
        const record = {
          id: `cf-${state.nextFormat++}`,
          type,
          range: defaultRange,
          rule: {},
          format: { font: {}, fill: {}, numberFormat: undefined },
        };
        state.formats.push(record);
        state.operations.push({ kind: "add-format", id: record.id, type, range: defaultRange });
        return formatProxy(record);
      },
    };
  }

  function validationProxy(address) {
    return {
      get type() {
        return state.validations.get(address)?.type ?? "None";
      },
      get rule() {
        return state.validations.get(address)?.rule;
      },
      set rule(value) {
        if (["MixedCriteria", "Inconsistent"].includes(state.validations.get(address)?.type)) {
          throw new Error("Excel requires mixed validation to be cleared before replacement");
        }
        const key = Object.keys(value)[0];
        const types = {
          list: "List",
          custom: "Custom",
          wholeNumber: "WholeNumber",
          decimal: "Decimal",
          textLength: "TextLength",
        };
        state.validations.set(address, {
          ...(state.validations.get(address) ?? {}),
          type: types[key],
          rule: value,
        });
        state.operations.push({ kind: "set-validation", address, rule: value });
      },
      get ignoreBlanks() {
        return state.validations.get(address)?.ignoreBlanks;
      },
      set ignoreBlanks(value) {
        state.validations.set(address, {
          ...(state.validations.get(address) ?? {}),
          ignoreBlanks: value,
        });
      },
      get errorAlert() {
        return state.validations.get(address)?.errorAlert;
      },
      set errorAlert(value) {
        state.validations.set(address, { ...state.validations.get(address), errorAlert: value });
      },
      load(properties) {
        state.operations.push({ kind: "load-validation", address, properties });
      },
      clear() {
        state.validations.delete(address);
        state.operations.push({ kind: "clear-validation", address });
      },
    };
  }

  function rangeProxy(address) {
    const qualified = address?.includes("!") ? address : `Data!${address ?? "A1:XFD1048576"}`;
    return {
      address: qualified,
      isNullObject: false,
      load(properties) {
        state.operations.push({ kind: "load-range", address: qualified, properties });
      },
      conditionalFormats: formatCollection(qualified),
      dataValidation: validationProxy(qualified),
    };
  }

  const worksheet = {
    id: "sheet-data",
    name: "Data",
    isNullObject: false,
    load() {},
    getRange(address) {
      return rangeProxy(address);
    },
  };
  const context = {
    workbook: {
      name: "Book.xlsx",
      load() {},
      worksheets: {
        getItemOrNullObject: (name) =>
          name === "Data" ? worksheet : { isNullObject: true, load() {} },
      },
    },
    async sync() {
      state.syncs += 1;
    },
  };
  return {
    state,
    async run(batch) {
      state.runs += 1;
      return batch(context);
    },
  };
}

test("conditional-format adapter creates, updates, moves and deletes a stable native id", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeConditionalFormatObjectAdapter(excel.run, () => true);
  const created = await adapter.execute({
    objectType: "conditional_format",
    action: "create",
    sheet: "Data",
    range: "A1:A5",
    rule: { type: "custom", formula: "=A1>10" },
    format: { fill: "#FF0000", font: { bold: true, color: "#FFFFFF" } },
  });
  assert.equal(created.affectedObject, "cf-1");
  assert.deepEqual(created.details, { id: "cf-1", type: "Custom", range: "Data!A1:A5" });
  assert.equal(excel.state.formats[0].rule.formula, "=A1>10");
  assert.deepEqual(excel.state.formats[0].format, {
    font: { bold: true, color: "#FFFFFF" },
    fill: { color: "#FF0000" },
    numberFormat: undefined,
  });

  const updated = await adapter.execute({
    objectType: "conditional_format",
    action: "update",
    sheet: "Data",
    name: "cf-1",
    range: "B1:B5",
    rule: { type: "custom", formula: "=B1>20" },
  });
  assert.deepEqual(updated.details, { id: "cf-1", type: "Custom", range: "Data!B1:B5" });

  const deleted = await adapter.execute({
    objectType: "conditional_format",
    action: "delete",
    sheet: "Data",
    name: "cf-1",
  });
  assert.equal(deleted.affectedObject, "cf-1");
  assert.equal(excel.state.formats.length, 0);
});

test("conditional-format adapter rejects unsupported shapes before mutation", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeConditionalFormatObjectAdapter(excel.run, () => true);
  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "conditional_format",
        action: "create",
        sheet: "Data",
        range: "A1",
        rule: { type: "data_bar" },
      }),
    (error) => error.code === "INVALID_ARGUMENTS",
  );
  assert.equal(excel.state.runs, 0);
});

test("data-validation adapter uses the qualified range as identifier for create, update and delete", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeDataValidationObjectAdapter(excel.run, () => true);
  const created = await adapter.execute({
    objectType: "data_validation",
    action: "create",
    sheet: "Data",
    range: "A1:A3",
    rule: { type: "list", source: "Yes,No", in_cell_dropdown: true, ignore_blanks: false },
  });
  assert.equal(created.affectedObject, "Data!A1:A3");
  assert.equal(created.details.type, "List");

  const updated = await adapter.execute({
    objectType: "data_validation",
    action: "update",
    sheet: "Data",
    name: "Data!A1:A3",
    rule: { type: "whole_number", operator: "Between", formula1: 1, formula2: 10 },
  });
  assert.equal(updated.details.type, "WholeNumber");

  const deleted = await adapter.execute({
    objectType: "data_validation",
    action: "delete",
    sheet: "Data",
    name: "Data!A1:A3",
  });
  assert.equal(deleted.details.type, "WholeNumber");
  assert.equal(excel.state.validations.has("Data!A1:A3"), false);
});

test("format and validation capability checks fail before Excel.run", async () => {
  const excel = fakeExcel();
  await assert.rejects(
    () =>
      new OfficeConditionalFormatObjectAdapter(excel.run, () => false).execute({
        objectType: "conditional_format",
        action: "delete",
        sheet: "Data",
        name: "cf-1",
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && /1.6/.test(error.message),
  );
  await assert.rejects(
    () =>
      new OfficeDataValidationObjectAdapter(excel.run, () => false).execute({
        objectType: "data_validation",
        action: "delete",
        sheet: "Data",
        name: "Data!A1",
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && /1.8/.test(error.message),
  );
  assert.equal(excel.state.runs, 0);
});

test("list validation requires explicit replacement for a partly validated range", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeDataValidationObjectAdapter(excel.run, () => true);
  const input = {
    sheet: "Data",
    range: "A1:A3",
    options: ["Общий", "Командный"],
    allowBlank: false,
    replace: false,
  };
  const address = "Data!A1:A3";
  const previous = { type: "MixedCriteria" };
  excel.state.validations.set(address, previous);
  await assert.rejects(() => adapter.setList(input), { code: "INVALID_ARGUMENTS" });
  assert.equal(excel.state.validations.get(address), previous);
  assert.equal(
    excel.state.operations.some(({ kind }) => kind === "clear-validation"),
    false,
  );
  excel.state.operations.length = 0;
  const syncsBeforeReplace = excel.state.syncs;
  await adapter.setList({ ...input, replace: true });
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) =>
      ["clear-validation", "set-validation"].includes(kind),
    ),
    [
      { kind: "clear-validation", address },
      {
        kind: "set-validation",
        address,
        rule: { list: { source: "Общий,Командный", inCellDropDown: true } },
      },
    ],
  );
  assert.equal(excel.state.syncs - syncsBeforeReplace, 3);
  assert.deepEqual(excel.state.validations.get(address), {
    type: "List",
    rule: { list: { source: "Общий,Командный", inCellDropDown: true } },
    ignoreBlanks: false,
    errorAlert: { showAlert: true, style: "Stop", title: "", message: "" },
  });
});

test("list replacement clears inconsistent rules only on the requested range", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeDataValidationObjectAdapter(excel.run, () => true);
  const untouched = { type: "List", rule: { list: { source: "Outside" } } };
  excel.state.validations.set("Data!B1:B3", { type: "Inconsistent" });
  excel.state.validations.set("Data!A1:A3", untouched);
  await adapter.setList({
    sheet: "Data",
    range: "B1:B3",
    options: ["Общий", "Командный"],
    allowBlank: true,
    replace: true,
  });
  assert.equal(excel.state.validations.get("Data!A1:A3"), untouched);
  assert.equal(excel.state.validations.get("Data!B1:B3").type, "List");
});

test("list validation rejects sources that Excel could misinterpret before Excel.run", async () => {
  const excel = fakeExcel();
  const adapter = new OfficeDataValidationObjectAdapter(excel.run, () => true);
  for (const options of [[], [" "], ["A,B"], ["A\nB"], [" =A1"], ["A".repeat(254), "B"]]) {
    await assert.rejects(
      () =>
        adapter.setList({ sheet: "Data", range: "A1", options, allowBlank: true, replace: false }),
      { code: "INVALID_ARGUMENTS" },
    );
  }
  assert.equal(excel.state.runs, 0);
});
