import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { OfficeChartObjectAdapter } = await loadBridgeModule("src/excel/chart-object-adapter.ts");
const { createModifyObjectHandler } = await loadBridgeModule("src/excel/handlers.ts");
const { createUnavailableObjectAdapters } = await loadBridgeModule("src/excel/objects.ts");

function fakeChartExcel(options = {}) {
  const state = {
    runs: 0,
    syncs: 0,
    nextChart: 10,
    operations: [],
    charts: (options.charts ?? []).map((chart) => ({ ...chart })),
    sheets: new Map(
      (
        options.sheets ?? [
          { id: "sheet-dashboard", name: "Dashboard" },
          { id: "sheet-revenue", name: "Revenue" },
        ]
      ).map((sheet) => [sheet.name, { ...sheet }]),
    ),
  };

  function rangeProxy(sheet, address) {
    return {
      address: `${sheet}!${address}`,
      load(properties) {
        state.operations.push({ kind: "load-range", sheet, address, properties });
      },
    };
  }

  function chartProxy(record) {
    return {
      get id() {
        return record.id;
      },
      get name() {
        return record.name;
      },
      set name(value) {
        const previous = record.name;
        record.name = value;
        state.operations.push({ kind: "rename-chart", previous, value });
      },
      get chartType() {
        return record.chartType;
      },
      set chartType(value) {
        record.chartType = value;
        state.operations.push({ kind: "chart-type", id: record.id, value });
      },
      get left() {
        return record.left;
      },
      set left(value) {
        record.left = value;
        state.operations.push({ kind: "chart-left", id: record.id, value });
      },
      get top() {
        return record.top;
      },
      set top(value) {
        record.top = value;
        state.operations.push({ kind: "chart-top", id: record.id, value });
      },
      get width() {
        return record.width;
      },
      set width(value) {
        record.width = value;
        state.operations.push({ kind: "chart-width", id: record.id, value });
      },
      get height() {
        return record.height;
      },
      set height(value) {
        record.height = value;
        state.operations.push({ kind: "chart-height", id: record.id, value });
      },
      title: {
        get text() {
          return record.title;
        },
        set text(value) {
          record.title = value;
          state.operations.push({ kind: "chart-title", id: record.id, value });
        },
        get visible() {
          return record.titleVisible;
        },
        set visible(value) {
          record.titleVisible = value;
          state.operations.push({ kind: "chart-title-visible", id: record.id, value });
        },
        load(properties) {
          state.operations.push({ kind: "load-chart-title", id: record.id, properties });
        },
      },
      load(properties) {
        state.operations.push({ kind: "load-chart", id: record.id, properties });
      },
      setData(range) {
        record.source = range.address;
        state.operations.push({ kind: "chart-source", id: record.id, range: range.address });
      },
      delete() {
        state.charts = state.charts.filter((chart) => chart.id !== record.id);
        state.operations.push({ kind: "delete-chart", id: record.id, name: record.name });
      },
    };
  }

  const charts = {
    get items() {
      return state.charts.map(chartProxy);
    },
    load(properties) {
      state.operations.push({ kind: "load-charts", properties });
    },
    add(type, sourceRange) {
      const record = {
        id: `chart-${state.nextChart}`,
        name: `Chart ${state.nextChart}`,
        chartType: type,
        title: "",
        titleVisible: false,
        left: 0,
        top: 0,
        width: 480,
        height: 288,
        source: sourceRange.address,
      };
      state.nextChart += 1;
      state.charts.push(record);
      state.operations.push({ kind: "add-chart", type, range: sourceRange.address });
      return chartProxy(record);
    },
  };

  function worksheetProxy(record) {
    if (!record) {
      return {
        id: "",
        name: "",
        isNullObject: true,
        load(properties) {
          state.operations.push({ kind: "load-null-sheet", properties });
        },
      };
    }
    return {
      id: record.id,
      name: record.name,
      isNullObject: false,
      charts: record.name === "Dashboard" ? charts : { ...charts, items: [] },
      load(properties) {
        state.operations.push({ kind: "load-sheet", name: record.name, properties });
      },
      getRange(address) {
        state.operations.push({ kind: "get-range", sheet: record.name, address });
        return rangeProxy(record.name, address);
      },
    };
  }

  const context = {
    workbook: {
      name: "Book.xlsx",
      worksheets: {
        getItemOrNullObject(name) {
          state.operations.push({ kind: "lookup-sheet", name });
          return worksheetProxy(state.sheets.get(name));
        },
      },
      load(properties) {
        state.operations.push({ kind: "load-workbook", properties });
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

function existingChart(overrides = {}) {
  return {
    id: "chart-revenue",
    name: "RevenueTrend",
    chartType: "Line",
    title: "Revenue",
    titleVisible: true,
    left: 12,
    top: 24,
    width: 640,
    height: 360,
    source: "Revenue!A1:M20",
    ...overrides,
  };
}

test("chart adapter lists metadata and creates a cross-sheet line chart", async () => {
  const excel = fakeChartExcel({ charts: [existingChart()] });
  const adapter = new OfficeChartObjectAdapter(excel.run, () => true);

  const listed = await adapter.execute({
    objectType: "chart",
    action: "list",
    sheet: "Dashboard",
  });
  assert.deepEqual(listed.details, {
    objects: [
      {
        id: "chart-revenue",
        name: "RevenueTrend",
        chart_type: "Line",
        title: "Revenue",
        left: 12,
        top: 24,
        width: 640,
        height: 360,
      },
    ],
  });

  const created = await adapter.execute({
    objectType: "chart",
    action: "create",
    sheet: "Dashboard",
    name: "ForecastTrend",
    sourceRange: "'Revenue'!$A$1:$M$20",
    chartType: "line",
    title: "Forecast",
    left: 20,
    top: 30,
    width: 720,
    height: 400,
  });
  assert.equal(created.affectedObject, "ForecastTrend");
  assert.deepEqual(created.details, {
    id: "chart-10",
    name: "ForecastTrend",
    chart_type: "Line",
    title: "Forecast",
    left: 20,
    top: 30,
    width: 720,
    height: 400,
    source_range: "Revenue!A1:M20",
  });
  assert.equal(excel.state.charts.length, 2);
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind === "add-chart"),
    [{ kind: "add-chart", type: "Line", range: "Revenue!A1:M20" }],
  );
});

test("chart update preserves native identity and count while changing every MVP field", async () => {
  const excel = fakeChartExcel({ charts: [existingChart()] });
  const adapter = new OfficeChartObjectAdapter(excel.run, () => true);

  const updated = await adapter.execute({
    objectType: "chart",
    action: "update",
    sheet: "Dashboard",
    name: "chart-revenue",
    sourceRange: "Revenue!B2:N21",
    chartType: "column_clustered",
    title: "Revenue FY27",
    left: 40,
    top: 50,
    width: 800,
    height: 440,
  });

  assert.equal(excel.state.charts.length, 1);
  assert.equal(excel.state.charts[0].id, "chart-revenue");
  assert.deepEqual(updated.details, {
    id: "chart-revenue",
    name: "RevenueTrend",
    chart_type: "ColumnClustered",
    title: "Revenue FY27",
    left: 40,
    top: 50,
    width: 800,
    height: 440,
    source_range: "Revenue!B2:N21",
  });
  assert.equal(excel.state.operations.filter(({ kind }) => kind === "add-chart").length, 0);
  assert.deepEqual(
    excel.state.operations.filter(({ kind }) => kind === "chart-source"),
    [{ kind: "chart-source", id: "chart-revenue", range: "Revenue!B2:N21" }],
  );
});

test("modify_object maps protocol chart fields through the native adapter", async () => {
  const excel = fakeChartExcel();
  const adapters = createUnavailableObjectAdapters();
  adapters.chart = new OfficeChartObjectAdapter(excel.run, () => true);
  const handler = createModifyObjectHandler(adapters);

  const outcome = await handler({
    args: {
      object_type: "chart",
      action: "create",
      sheet: "Dashboard",
      name: "RevenueTrend",
      source_range: "Revenue!A1:M20",
      chart_type: "line",
      title: "Revenue",
      left: 12,
      top: 24,
      width: 640,
      height: 360,
    },
    operationId: "operation-create-chart",
    session: "session-a",
    tool: "modify_object",
    requestId: "request-create-chart",
    nonce: "nonce-create-chart",
    deliveryId: "delivery-create-chart",
  });

  assert.equal(outcome.result.success, true);
  assert.equal(outcome.result.object_type, "chart");
  assert.equal(outcome.result.affected_object, "RevenueTrend");
  assert.equal(outcome.result.chart_type, "Line");
  assert.equal(outcome.result.source_range, "Revenue!A1:M20");
  assert.deepEqual(outcome.mutation, {
    outcome: "applied",
    recovery: { state: "unavailable", reason: "recovery_not_supported" },
  });
});

test("chart delete verifies removal and a missing chart cannot mutate another chart", async () => {
  const excel = fakeChartExcel({
    charts: [existingChart(), existingChart({ id: "chart-other", name: "Other" })],
  });
  const adapter = new OfficeChartObjectAdapter(excel.run, () => true);

  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "chart",
        action: "update",
        sheet: "Dashboard",
        name: "Missing",
        title: "Do not apply",
      }),
    (error) => error.code === "OBJECT_NOT_FOUND",
  );
  assert.equal(excel.state.charts[0].title, "Revenue");
  assert.equal(excel.state.charts[1].title, "Revenue");

  const deleted = await adapter.execute({
    objectType: "chart",
    action: "delete",
    sheet: "Dashboard",
    name: "chart-revenue",
  });
  assert.equal(deleted.affectedObject, "RevenueTrend");
  assert.deepEqual(
    excel.state.charts.map(({ id }) => id),
    ["chart-other"],
  );
});

test("chart adapter rejects unsafe, duplicate and unavailable operations before mutation", async () => {
  const unsupported = fakeChartExcel();
  await assert.rejects(
    () =>
      new OfficeChartObjectAdapter(unsupported.run, () => false).execute({
        objectType: "chart",
        action: "list",
        sheet: "Dashboard",
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && /ExcelApi 1.7/.test(error.message),
  );
  assert.equal(unsupported.state.runs, 0);

  const excel = fakeChartExcel({ charts: [existingChart()] });
  const adapter = new OfficeChartObjectAdapter(excel.run, () => true);
  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "chart",
        action: "create",
        sheet: "Dashboard",
        name: "External",
        sourceRange: "[Other.xlsx]Revenue!A1:B2",
        chartType: "line",
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /external workbook/.test(error.message),
  );
  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "chart",
        action: "create",
        sheet: "Dashboard",
        name: "BadType",
        sourceRange: "Revenue!A1:B2",
        chartType: "not-a-chart",
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /Unsupported chart_type/.test(error.message),
  );
  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "chart",
        action: "create",
        sheet: "Dashboard",
        name: "revenuetrend",
        sourceRange: "Revenue!A1:B2",
        chartType: "line",
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /already exists/.test(error.message),
  );
  assert.equal(excel.state.operations.filter(({ kind }) => kind === "add-chart").length, 0);

  const invalidLayout = fakeChartExcel();
  await assert.rejects(
    () =>
      new OfficeChartObjectAdapter(invalidLayout.run, () => true).execute({
        objectType: "chart",
        action: "create",
        sheet: "Dashboard",
        name: "BadLayout",
        sourceRange: "Revenue!A1:B2",
        chartType: "line",
        width: 0,
      }),
    (error) => error.code === "INVALID_ARGUMENTS" && /width/.test(error.message),
  );
  assert.equal(invalidLayout.state.runs, 0);

  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "chart",
        action: "create",
        sheet: "Dashboard",
        name: "MissingSource",
        sourceRange: "Missing!A1:B2",
        chartType: "line",
      }),
    (error) => error.code === "SHEET_NOT_FOUND" && /Missing/.test(error.message),
  );
  assert.equal(excel.state.operations.filter(({ kind }) => kind === "add-chart").length, 0);

  const oldExcel = fakeChartExcel();
  const oldAdapter = new OfficeChartObjectAdapter(oldExcel.run, (version) => version !== "1.9");
  await assert.rejects(
    () =>
      oldAdapter.execute({
        objectType: "chart",
        action: "create",
        sheet: "Dashboard",
        name: "Waterfall",
        sourceRange: "Revenue!A1:B2",
        chartType: "waterfall",
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && /ExcelApi 1.9/.test(error.message),
  );
  assert.equal(oldExcel.state.runs, 0);
});

test("Mac rejects Waterfall chart updates before Excel.run but still permits create", async () => {
  const excel = fakeChartExcel({ charts: [existingChart()] });
  const adapter = new OfficeChartObjectAdapter(
    excel.run,
    () => true,
    () => true,
  );
  await assert.rejects(
    () =>
      adapter.execute({
        objectType: "chart",
        action: "update",
        sheet: "Dashboard",
        name: "RevenueTrend",
        chartType: "waterfall",
      }),
    (error) => error.code === "API_NOT_SUPPORTED" && /Waterfall/.test(error.message),
  );
  assert.equal(excel.state.runs, 0);
  assert.deepEqual(excel.state.charts, [existingChart()]);

  const created = await adapter.execute({
    objectType: "chart",
    action: "create",
    sheet: "Dashboard",
    name: "WaterfallNative",
    sourceRange: "Revenue!A1:B2",
    chartType: "waterfall",
  });
  assert.equal(created.details.chart_type, "Waterfall");
  assert.equal(excel.state.charts.length, 2);

  const nonMac = fakeChartExcel({ charts: [existingChart()] });
  const nonMacAdapter = new OfficeChartObjectAdapter(
    nonMac.run,
    () => true,
    () => false,
  );
  const updated = await nonMacAdapter.execute({
    objectType: "chart",
    action: "update",
    sheet: "Dashboard",
    name: "RevenueTrend",
    chartType: "waterfall",
  });
  assert.equal(updated.details.chart_type, "Waterfall");
});
