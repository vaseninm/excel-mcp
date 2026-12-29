import { A1AddressError, parseRangeAddress } from "./a1";
import {
  ExcelAdapterCapabilityError,
  ExcelAdapterInputError,
  ExcelObjectNotFoundError,
  ExcelSheetNotFoundError,
} from "./errors";
import type { ModifyObjectInput, ObjectAdapterResult, ObjectCapabilityAdapter } from "./objects";

type ExcelBatchRunner = <T>(batch: (context: Excel.RequestContext) => Promise<T>) => Promise<T>;
type ChartApiVersion = "1.7" | "1.9";
type NativeChartType = Excel.Chart["chartType"];

interface ChartSource {
  readonly sheet: string;
  readonly address: string;
}

interface ChartIdentity {
  readonly id: string;
  readonly name: string;
  readonly chart_type: string;
  readonly title: string | null;
  readonly left: number;
  readonly top: number;
  readonly width: number;
  readonly height: number;
}

const nativeChartTypes = [
  "ColumnClustered",
  "ColumnStacked",
  "ColumnStacked100",
  "3DColumnClustered",
  "3DColumnStacked",
  "3DColumnStacked100",
  "BarClustered",
  "BarStacked",
  "BarStacked100",
  "3DBarClustered",
  "3DBarStacked",
  "3DBarStacked100",
  "LineStacked",
  "LineStacked100",
  "LineMarkers",
  "LineMarkersStacked",
  "LineMarkersStacked100",
  "PieOfPie",
  "PieExploded",
  "3DPieExploded",
  "BarOfPie",
  "XYScatterSmooth",
  "XYScatterSmoothNoMarkers",
  "XYScatterLines",
  "XYScatterLinesNoMarkers",
  "AreaStacked",
  "AreaStacked100",
  "3DAreaStacked",
  "3DAreaStacked100",
  "DoughnutExploded",
  "RadarMarkers",
  "RadarFilled",
  "Surface",
  "SurfaceWireframe",
  "SurfaceTopView",
  "SurfaceTopViewWireframe",
  "Bubble",
  "Bubble3DEffect",
  "StockHLC",
  "StockOHLC",
  "StockVHLC",
  "StockVOHLC",
  "CylinderColClustered",
  "CylinderColStacked",
  "CylinderColStacked100",
  "CylinderBarClustered",
  "CylinderBarStacked",
  "CylinderBarStacked100",
  "CylinderCol",
  "ConeColClustered",
  "ConeColStacked",
  "ConeColStacked100",
  "ConeBarClustered",
  "ConeBarStacked",
  "ConeBarStacked100",
  "ConeCol",
  "PyramidColClustered",
  "PyramidColStacked",
  "PyramidColStacked100",
  "PyramidBarClustered",
  "PyramidBarStacked",
  "PyramidBarStacked100",
  "PyramidCol",
  "3DColumn",
  "Line",
  "3DLine",
  "3DPie",
  "Pie",
  "XYScatter",
  "3DArea",
  "Area",
  "Doughnut",
  "Radar",
  "Histogram",
  "Boxwhisker",
  "Pareto",
  "RegionMap",
  "Treemap",
  "Waterfall",
  "Sunburst",
  "Funnel",
] as const;

const chartTypeByNormalizedName = new Map<string, NativeChartType>(
  nativeChartTypes.map((value) => [normalizeChartTypeName(value), value as NativeChartType]),
);

chartTypeByNormalizedName.set("column", "ColumnClustered" as NativeChartType);
chartTypeByNormalizedName.set("bar", "BarClustered" as NativeChartType);
chartTypeByNormalizedName.set("scatter", "XYScatter" as NativeChartType);
chartTypeByNormalizedName.set("donut", "Doughnut" as NativeChartType);

const excelApi19ChartTypes = new Set<NativeChartType>([
  "Boxwhisker" as NativeChartType,
  "Pareto" as NativeChartType,
  "RegionMap" as NativeChartType,
  "Treemap" as NativeChartType,
  "Waterfall" as NativeChartType,
  "Sunburst" as NativeChartType,
  "Funnel" as NativeChartType,
]);

/** Native worksheet chart operations with explicit cross-sheet source routing. */
export class OfficeChartObjectAdapter implements ObjectCapabilityAdapter<"chart"> {
  readonly objectType = "chart" as const;
  readonly #run: ExcelBatchRunner;
  readonly #supportsApi: (version: ChartApiVersion) => boolean;
  readonly #isMacHost: () => boolean;

  constructor(
    run?: ExcelBatchRunner,
    supportsApi: (version: ChartApiVersion) => boolean = supportsExcelApi,
    isMacHost: () => boolean = isMacExcelHost,
  ) {
    this.#run = run ?? ((batch) => Excel.run(batch));
    this.#supportsApi = supportsApi;
    this.#isMacHost = isMacHost;
  }

  async execute(
    input: ModifyObjectInput & { readonly objectType: "chart" },
  ): Promise<ObjectAdapterResult> {
    if (!this.#supportsApi("1.7")) {
      throw new ExcelAdapterCapabilityError("chart operations require ExcelApi 1.7");
    }
    switch (input.action) {
      case "list":
        return this.#list(input);
      case "create":
        return this.#create(input);
      case "update":
        return this.#update(input);
      case "delete":
        return this.#delete(input);
      case "inspect":
      case "refresh":
        throw new ExcelAdapterCapabilityError(`chart ${input.action} is not supported`);
    }
  }

  async #list(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadTargetSheet(context, input.sheet);
      const charts = worksheet.charts;
      charts.load(
        "items/id,items/name,items/chartType,items/left,items/top,items/width,items/height",
      );
      await context.sync();
      for (const chart of charts.items) chart.title.load("text,visible");
      await context.sync();

      return objectResult(input, workbook.name, worksheet, {
        objects: charts.items.map(chartIdentity),
      });
    });
  }

  async #create(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const name = objectName(input.name);
    const source = chartSource(input.sourceRange, input.sheet);
    const type = chartType(input.chartType);
    validateChartProperties(input);
    this.#assertChartTypeAvailable(type);

    return this.#run(async (context) => {
      const { workbook, worksheet, sourceRange } = await loadChartSheets(
        context,
        input.sheet,
        source,
      );
      if (!sourceRange) throw new Error("Excel omitted the required chart source range");
      const charts = worksheet.charts;
      charts.load("items/id,items/name");
      sourceRange.load("address");
      await context.sync();
      if (findChart(charts.items, name)) {
        throw new ExcelAdapterInputError(
          `A chart named '${name}' already exists on '${input.sheet}'`,
        );
      }
      const beforeIds = new Set(charts.items.map((item) => item.id));

      const created = charts.add(type, sourceRange);
      created.name = name;
      applyChartProperties(created, input);
      loadChart(created);
      charts.load("items/id,items/name");
      await context.sync();

      const identity = chartIdentity(created);
      if (identity.name !== name)
        throw new Error("Excel did not preserve the requested chart name");
      const added = charts.items.filter((item) => !beforeIds.has(item.id));
      if (added.length !== 1 || added[0]?.id !== identity.id) {
        throw new Error("Excel did not create exactly one requested chart");
      }

      return objectResult(
        input,
        workbook.name,
        worksheet,
        { ...identity, source_range: requiredString(sourceRange.address, "chart source range") },
        identity.name,
      );
    });
  }

  async #update(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const key = objectName(input.name);
    const source =
      input.sourceRange === undefined ? undefined : chartSource(input.sourceRange, input.sheet);
    const type = input.chartType === undefined ? undefined : chartType(input.chartType);
    validateChartProperties(input);
    if (type !== undefined) this.#assertChartTypeAvailable(type);
    if (type === "Waterfall" && this.#isMacHost()) {
      throw new ExcelAdapterCapabilityError(
        "Updating an existing chart to Waterfall is not supported by Excel for Mac",
      );
    }
    if (
      source === undefined &&
      type === undefined &&
      input.title === undefined &&
      input.left === undefined &&
      input.top === undefined &&
      input.width === undefined &&
      input.height === undefined
    ) {
      throw new ExcelAdapterInputError(
        "chart update requires source_range, chart_type, title, position, or size",
      );
    }

    return this.#run(async (context) => {
      const loaded = await loadChartSheets(context, input.sheet, source);
      const { workbook, worksheet, sourceRange } = loaded;
      const charts = worksheet.charts;
      charts.load("items/id,items/name");
      sourceRange?.load("address");
      await context.sync();
      const chart = findChart(charts.items, key);
      if (!chart) throw new ExcelObjectNotFoundError("chart", key);
      const originalId = requiredString(chart.id, "chart id");
      const count = charts.items.length;

      if (sourceRange) chart.setData(sourceRange);
      if (type !== undefined) chart.chartType = type;
      applyChartProperties(chart, input);
      loadChart(chart);
      charts.load("items/id,items/name");
      await context.sync();

      const identity = chartIdentity(chart);
      if (identity.id !== originalId || charts.items.length !== count) {
        throw new Error("Excel chart update changed object identity or created a duplicate");
      }
      const sameIdentity = charts.items.filter((item) => item.id === originalId);
      if (sameIdentity.length !== 1) {
        throw new Error("Excel chart update did not preserve exactly one target chart");
      }

      return objectResult(
        input,
        workbook.name,
        worksheet,
        {
          ...identity,
          ...(sourceRange
            ? { source_range: requiredString(sourceRange.address, "chart source range") }
            : {}),
        },
        identity.name,
      );
    });
  }

  async #delete(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const key = objectName(input.name);
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadTargetSheet(context, input.sheet);
      const charts = worksheet.charts;
      charts.load("items/id,items/name");
      await context.sync();
      const chart = findChart(charts.items, key);
      if (!chart) throw new ExcelObjectNotFoundError("chart", key);
      loadChart(chart);
      await context.sync();
      const identity = chartIdentity(chart);

      chart.delete();
      await context.sync();
      charts.load("items/id,items/name");
      await context.sync();
      if (charts.items.some((item) => item.id === identity.id)) {
        throw new Error(`Excel did not delete chart '${identity.name}'`);
      }

      return objectResult(input, workbook.name, worksheet, { ...identity }, identity.name);
    });
  }

  #assertChartTypeAvailable(type: NativeChartType): void {
    if (excelApi19ChartTypes.has(type) && !this.#supportsApi("1.9")) {
      throw new ExcelAdapterCapabilityError(`${String(type)} chart requires ExcelApi 1.9`);
    }
  }
}

async function loadTargetSheet(
  context: Excel.RequestContext,
  sheet: string,
): Promise<{ readonly workbook: Excel.Workbook; readonly worksheet: Excel.Worksheet }> {
  const workbook = context.workbook;
  const worksheet = workbook.worksheets.getItemOrNullObject(sheet);
  workbook.load("name");
  worksheet.load("id,name,isNullObject");
  await context.sync();
  assertSheet(worksheet, sheet);
  return { workbook, worksheet };
}

async function loadChartSheets(
  context: Excel.RequestContext,
  targetSheet: string,
  source: ChartSource | undefined,
): Promise<{
  readonly workbook: Excel.Workbook;
  readonly worksheet: Excel.Worksheet;
  readonly sourceRange: Excel.Range | undefined;
}> {
  const workbook = context.workbook;
  const worksheet = workbook.worksheets.getItemOrNullObject(targetSheet);
  const sourceWorksheet =
    source === undefined
      ? undefined
      : source.sheet === targetSheet
        ? worksheet
        : workbook.worksheets.getItemOrNullObject(source.sheet);
  workbook.load("name");
  worksheet.load("id,name,isNullObject");
  sourceWorksheet?.load("id,name,isNullObject");
  await context.sync();
  assertSheet(worksheet, targetSheet);
  if (sourceWorksheet && source) assertSheet(sourceWorksheet, source.sheet);
  return {
    workbook,
    worksheet,
    sourceRange: source && sourceWorksheet ? sourceWorksheet.getRange(source.address) : undefined,
  };
}

function loadChart(chart: Excel.Chart): void {
  chart.load("id,name,chartType,left,top,width,height");
  chart.title.load("text,visible");
}

function applyChartProperties(chart: Excel.Chart, input: ModifyObjectInput): void {
  if (input.title !== undefined) {
    chart.title.text = input.title;
    chart.title.visible = input.title.length > 0;
  }
  if (input.left !== undefined) chart.left = input.left;
  if (input.top !== undefined) chart.top = input.top;
  if (input.width !== undefined) chart.width = input.width;
  if (input.height !== undefined) chart.height = input.height;
}

function validateChartProperties(input: ModifyObjectInput): void {
  if (input.left !== undefined) finiteCoordinate(input.left, "left", false);
  if (input.top !== undefined) finiteCoordinate(input.top, "top", false);
  if (input.width !== undefined) finiteCoordinate(input.width, "width", true);
  if (input.height !== undefined) finiteCoordinate(input.height, "height", true);
}

function chartIdentity(chart: Excel.Chart): ChartIdentity {
  return {
    id: requiredString(chart.id, "chart id"),
    name: requiredString(chart.name, "chart name"),
    chart_type: requiredString(chart.chartType, "chart type"),
    title: chart.title.visible ? chart.title.text : null,
    left: finiteNativeNumber(chart.left, "chart left"),
    top: finiteNativeNumber(chart.top, "chart top"),
    width: finiteNativeNumber(chart.width, "chart width"),
    height: finiteNativeNumber(chart.height, "chart height"),
  };
}

function findChart(charts: readonly Excel.Chart[], key: string): Excel.Chart | undefined {
  const normalizedName = key.toLowerCase();
  return charts.find((chart) => chart.id === key || chart.name.toLowerCase() === normalizedName);
}

function chartSource(value: string | undefined, defaultSheet: string): ChartSource {
  if (value === undefined) throw new ExcelAdapterInputError("chart source_range is required");
  if (value.includes("[") || value.includes("]")) {
    throw new ExcelAdapterInputError("chart source_range cannot reference an external workbook");
  }
  const separator = value.lastIndexOf("!");
  const rawSheet = separator < 0 ? defaultSheet : value.slice(0, separator);
  const rawAddress = separator < 0 ? value : value.slice(separator + 1);
  const sheet = unquoteSheetName(rawSheet);
  if (sheet.length === 0) throw new ExcelAdapterInputError("chart source_range sheet is empty");
  try {
    return { sheet, address: parseRangeAddress(rawAddress).address };
  } catch (error) {
    if (error instanceof A1AddressError) {
      throw new ExcelAdapterInputError(`chart source_range: ${error.message}`);
    }
    throw error;
  }
}

function chartType(value: string | undefined): NativeChartType {
  if (typeof value !== "string" || value.length === 0) {
    throw new ExcelAdapterInputError("chart_type must be non-empty");
  }
  const native = chartTypeByNormalizedName.get(normalizeChartTypeName(value));
  if (!native) throw new ExcelAdapterInputError(`Unsupported chart_type: ${value}`);
  return native;
}

function normalizeChartTypeName(value: string): string {
  return value.replaceAll(/[^A-Za-z0-9]/g, "").toLowerCase();
}

function unquoteSheetName(value: string): string {
  if (!value.startsWith("'")) return value;
  if (!value.endsWith("'") || value.length < 2) {
    throw new ExcelAdapterInputError("chart source_range has an invalid sheet qualifier");
  }
  return value.slice(1, -1).replaceAll("''", "'");
}

function objectName(value: string | undefined): string {
  if (typeof value !== "string" || value.length === 0) {
    throw new ExcelAdapterInputError("object name must be non-empty");
  }
  return value;
}

function finiteCoordinate(value: number, label: string, positive: boolean): number {
  if (!Number.isFinite(value) || (positive ? value <= 0 : value < 0)) {
    throw new ExcelAdapterInputError(
      `${label} must be a finite number ${positive ? "greater than" : "at least"} 0`,
    );
  }
  return value;
}

function finiteNativeNumber(value: unknown, label: string): number {
  if (typeof value !== "number" || !Number.isFinite(value)) {
    throw new Error(`Excel returned an invalid ${label}`);
  }
  return value;
}

function requiredString(value: unknown, label: string): string {
  if (typeof value !== "string" || value.length === 0) {
    throw new Error(`Excel returned an invalid ${label}`);
  }
  return value;
}

function assertSheet(
  worksheet: Excel.Worksheet & { readonly isNullObject: boolean },
  requestedName: string,
): void {
  if (worksheet.isNullObject) throw new ExcelSheetNotFoundError(requestedName);
}

function objectResult(
  input: ModifyObjectInput,
  workbook: string,
  worksheet: Excel.Worksheet,
  details: Readonly<Record<string, unknown>>,
  affectedObject?: string,
): ObjectAdapterResult {
  return {
    workbook,
    sheet: worksheet.name,
    sheetId: worksheet.id,
    objectType: input.objectType,
    action: input.action,
    ...(affectedObject === undefined ? {} : { affectedObject }),
    details,
  };
}

function supportsExcelApi(version: ChartApiVersion): boolean {
  return (
    typeof Office === "undefined" || Office.context.requirements.isSetSupported("ExcelApi", version)
  );
}

function isMacExcelHost(): boolean {
  return typeof Office !== "undefined" && Office.context.platform === Office.PlatformType.Mac;
}
