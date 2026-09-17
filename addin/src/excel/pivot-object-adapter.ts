import { A1AddressError, parseRangeAddress } from "./a1";
import {
  ExcelAdapterCapabilityError,
  ExcelAdapterInputError,
  ExcelObjectNotFoundError,
  ExcelSheetNotFoundError,
} from "./errors";
import type { ModifyObjectInput, ObjectAdapterResult, ObjectCapabilityAdapter } from "./objects";

type ExcelBatchRunner = <T>(batch: (context: Excel.RequestContext) => Promise<T>) => Promise<T>;
type PivotApiVersion = "1.5" | "1.8" | "1.15";

interface PivotSource {
  readonly sheet: string;
  readonly address: string;
}

interface PivotIdentity {
  readonly id: string;
  readonly name: string;
}

interface PivotCapabilities {
  readonly list: true;
  readonly create: boolean;
  readonly inspect: boolean;
  readonly refresh: true;
  readonly delete: boolean;
  readonly source_metadata: boolean;
  readonly modify_source: false;
}

/** Capability-aware native PivotTable operations for the current Excel host. */
export class OfficePivotTableObjectAdapter implements ObjectCapabilityAdapter<"pivot_table"> {
  readonly objectType = "pivot_table" as const;
  readonly #run: ExcelBatchRunner;
  readonly #supportsApi: (version: PivotApiVersion) => boolean;

  constructor(
    run?: ExcelBatchRunner,
    supportsApi: (version: PivotApiVersion) => boolean = supportsExcelApi,
  ) {
    this.#run = run ?? ((batch) => Excel.run(batch));
    this.#supportsApi = supportsApi;
  }

  async execute(
    input: ModifyObjectInput & { readonly objectType: "pivot_table" },
  ): Promise<ObjectAdapterResult> {
    if (input.action === "update") return this.#unsupportedSourceUpdate(input);
    if (!this.#supportsApi("1.5")) {
      throw new ExcelAdapterCapabilityError(
        `pivot table ${input.action} requires ExcelApi 1.5 for stable identifiers`,
      );
    }
    switch (input.action) {
      case "list":
        return this.#list(input);
      case "create":
        return this.#create(input);
      case "inspect":
        return this.#inspect(input);
      case "refresh":
        return this.#refresh(input);
      case "delete":
        return this.#delete(input);
    }
  }

  async #list(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadTargetSheet(context, input.sheet);
      const pivots = worksheet.pivotTables;
      pivots.load("items/id,items/name");
      await context.sync();
      return objectResult(input, workbook.name, worksheet, {
        objects: pivots.items.map(pivotIdentity),
        capabilities: this.#capabilities(),
      });
    });
  }

  async #create(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    this.#requireApi("1.8", "pivot table create");
    const name = objectName(input.name);
    const source = pivotSource(input.sourceRange, input.sheet);
    const destination = pivotDestination(input.range);

    return this.#run(async (context) => {
      const { workbook, worksheet, sourceRange, destinationRange } = await loadPivotSheets(
        context,
        input.sheet,
        source,
        destination,
      );
      const allPivots = workbook.pivotTables;
      allPivots.load("items/id,items/name");
      sourceRange.load("address");
      destinationRange.load("address");
      await context.sync();
      if (findPivot(allPivots.items, name)) {
        throw new ExcelAdapterInputError(`A pivot table named '${name}' already exists`);
      }
      const beforeIds = new Set(allPivots.items.map((pivot) => pivot.id));

      const created = worksheet.pivotTables.add(name, sourceRange, destinationRange);
      const outputRange = created.layout.getRange();
      created.load("id,name");
      outputRange.load("address");
      allPivots.load("items/id,items/name");
      await context.sync();

      const identity = pivotIdentity(created);
      const added = allPivots.items.filter((pivot) => !beforeIds.has(pivot.id));
      if (identity.name !== name || added.length !== 1 || added[0]?.id !== identity.id) {
        throw new Error("Excel did not create exactly one requested pivot table");
      }

      return objectResult(
        input,
        workbook.name,
        worksheet,
        {
          ...identity,
          source_range: nativeString(sourceRange.address, "pivot table source range"),
          range: nativeString(outputRange.address, "pivot table output range"),
          capabilities: this.#capabilities(),
        },
        identity.name,
      );
    });
  }

  async #inspect(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    this.#requireApi("1.8", "pivot table inspect");
    const key = objectName(input.name);
    const canReadSource = this.#supportsApi("1.15");
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadTargetSheet(context, input.sheet);
      const pivots = worksheet.pivotTables;
      pivots.load("items/id,items/name");
      await context.sync();
      const pivot = findPivot(pivots.items, key);
      if (!pivot) throw new ExcelObjectNotFoundError("pivot table", key);

      const outputRange = pivot.layout.getRange();
      outputRange.load("address");
      const sourceString = canReadSource ? pivot.getDataSourceString() : undefined;
      const sourceType = canReadSource ? pivot.getDataSourceType() : undefined;
      await context.sync();
      const identity = pivotIdentity(pivot);

      return objectResult(input, workbook.name, worksheet, {
        ...identity,
        range: nativeString(outputRange.address, "pivot table output range"),
        source: canReadSource
          ? {
              available: true,
              type: nativeString(sourceType?.value, "pivot table source type"),
              reference: nativeString(sourceString?.value, "pivot table source reference", true),
            }
          : {
              available: false,
              reason: "pivot table source metadata requires ExcelApi 1.15",
            },
        capabilities: this.#capabilities(),
      });
    });
  }

  async #refresh(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const key = objectName(input.name);
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadTargetSheet(context, input.sheet);
      const pivots = worksheet.pivotTables;
      pivots.load("items/id,items/name");
      await context.sync();
      const pivot = findPivot(pivots.items, key);
      if (!pivot) throw new ExcelObjectNotFoundError("pivot table", key);
      const identity = pivotIdentity(pivot);

      pivot.refresh();
      pivot.load("id,name");
      await context.sync();
      const refreshed = pivotIdentity(pivot);
      if (refreshed.id !== identity.id) {
        throw new Error("Excel changed pivot table identity while refreshing it");
      }

      return objectResult(
        input,
        workbook.name,
        worksheet,
        { ...refreshed, refreshed: true, capabilities: this.#capabilities() },
        refreshed.name,
      );
    });
  }

  async #delete(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    this.#requireApi("1.8", "pivot table delete");
    const key = objectName(input.name);
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadTargetSheet(context, input.sheet);
      const pivots = worksheet.pivotTables;
      pivots.load("items/id,items/name");
      await context.sync();
      const pivot = findPivot(pivots.items, key);
      if (!pivot) throw new ExcelObjectNotFoundError("pivot table", key);
      const outputRange = pivot.layout.getRange();
      outputRange.load("address");
      await context.sync();
      const identity = pivotIdentity(pivot);
      const range = nativeString(outputRange.address, "pivot table output range");

      pivot.delete();
      await context.sync();
      pivots.load("items/id,items/name");
      await context.sync();
      if (pivots.items.some((item) => item.id === identity.id)) {
        throw new Error(`Excel did not delete pivot table '${identity.name}'`);
      }

      return objectResult(
        input,
        workbook.name,
        worksheet,
        { ...identity, range, capabilities: this.#capabilities() },
        identity.name,
      );
    });
  }

  async #unsupportedSourceUpdate(input: ModifyObjectInput): Promise<never> {
    objectName(input.name);
    pivotSource(input.sourceRange, input.sheet);
    throw new ExcelAdapterCapabilityError(
      "pivot table source update is not exposed by the current production Office.js API",
    );
  }

  #requireApi(version: PivotApiVersion, operation: string): void {
    if (!this.#supportsApi(version)) {
      throw new ExcelAdapterCapabilityError(`${operation} requires ExcelApi ${version}`);
    }
  }

  #capabilities(): PivotCapabilities {
    const excelApi18 = this.#supportsApi("1.8");
    return {
      list: true,
      create: excelApi18,
      inspect: excelApi18,
      refresh: true,
      delete: excelApi18,
      source_metadata: this.#supportsApi("1.15"),
      modify_source: false,
    };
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

async function loadPivotSheets(
  context: Excel.RequestContext,
  targetSheet: string,
  source: PivotSource,
  destination: string,
): Promise<{
  readonly workbook: Excel.Workbook;
  readonly worksheet: Excel.Worksheet;
  readonly sourceRange: Excel.Range;
  readonly destinationRange: Excel.Range;
}> {
  const workbook = context.workbook;
  const worksheet = workbook.worksheets.getItemOrNullObject(targetSheet);
  const sourceWorksheet =
    source.sheet === targetSheet
      ? worksheet
      : workbook.worksheets.getItemOrNullObject(source.sheet);
  workbook.load("name");
  worksheet.load("id,name,isNullObject");
  sourceWorksheet.load("id,name,isNullObject");
  await context.sync();
  assertSheet(worksheet, targetSheet);
  assertSheet(sourceWorksheet, source.sheet);
  return {
    workbook,
    worksheet,
    sourceRange: sourceWorksheet.getRange(source.address),
    destinationRange: worksheet.getRange(destination),
  };
}

function pivotIdentity(pivot: Excel.PivotTable): PivotIdentity {
  return {
    id: nativeString(pivot.id, "pivot table id"),
    name: nativeString(pivot.name, "pivot table name"),
  };
}

function findPivot(pivots: readonly Excel.PivotTable[], key: string): Excel.PivotTable | undefined {
  const normalizedName = key.toLowerCase();
  return pivots.find((pivot) => pivot.id === key || pivot.name.toLowerCase() === normalizedName);
}

function pivotSource(value: string | undefined, defaultSheet: string): PivotSource {
  if (value === undefined) throw new ExcelAdapterInputError("pivot table source_range is required");
  if (value.includes("[") || value.includes("]")) {
    throw new ExcelAdapterInputError(
      "pivot table source_range cannot reference an external workbook",
    );
  }
  const separator = value.lastIndexOf("!");
  const rawSheet = separator < 0 ? defaultSheet : value.slice(0, separator);
  const rawAddress = separator < 0 ? value : value.slice(separator + 1);
  const sheet = unquoteSheetName(rawSheet);
  if (sheet.length === 0) {
    throw new ExcelAdapterInputError("pivot table source_range sheet is empty");
  }
  return { sheet, address: canonicalRange(rawAddress, "pivot table source_range") };
}

function pivotDestination(value: string | undefined): string {
  if (value === undefined) {
    throw new ExcelAdapterInputError("pivot table create requires destination range");
  }
  const parsed = parseCanonicalRange(value, "pivot table destination range");
  if (parsed.rowCount !== 1 || parsed.columnCount !== 1) {
    throw new ExcelAdapterInputError("pivot table destination range must be a single cell");
  }
  return parsed.address;
}

function canonicalRange(value: string, label: string): string {
  return parseCanonicalRange(value, label).address;
}

function parseCanonicalRange(value: string, label: string) {
  try {
    return parseRangeAddress(value);
  } catch (error) {
    if (error instanceof A1AddressError) {
      throw new ExcelAdapterInputError(`${label}: ${error.message}`);
    }
    throw error;
  }
}

function unquoteSheetName(value: string): string {
  if (!value.startsWith("'")) return value;
  if (!value.endsWith("'") || value.length < 2) {
    throw new ExcelAdapterInputError("pivot table source_range has an invalid sheet qualifier");
  }
  return value.slice(1, -1).replaceAll("''", "'");
}

function objectName(value: string | undefined): string {
  if (typeof value !== "string" || value.length === 0) {
    throw new ExcelAdapterInputError("object name must be non-empty");
  }
  return value;
}

function nativeString(value: unknown, label: string, allowEmpty = false): string {
  if (typeof value !== "string" || (!allowEmpty && value.length === 0)) {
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

function supportsExcelApi(version: PivotApiVersion): boolean {
  return (
    typeof Office === "undefined" || Office.context.requirements.isSetSupported("ExcelApi", version)
  );
}
