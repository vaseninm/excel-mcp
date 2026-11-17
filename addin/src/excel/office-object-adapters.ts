import { A1AddressError, parseRangeAddress } from "./a1";
import { OfficeChartObjectAdapter } from "./chart-object-adapter";
import {
  ExcelAdapterCapabilityError,
  ExcelAdapterInputError,
  ExcelObjectNotFoundError,
  ExcelSheetNotFoundError,
} from "./errors";
import {
  OfficeConditionalFormatObjectAdapter,
  OfficeDataValidationObjectAdapter,
} from "./format-validation-object-adapters";
import {
  createUnavailableObjectAdapters,
  type ModifyObjectInput,
  type ObjectAdapterResult,
  type ObjectAdapters,
  type ObjectCapabilityAdapter,
} from "./objects";
import { OfficePivotTableObjectAdapter } from "./pivot-object-adapter";

type ExcelBatchRunner = <T>(batch: (context: Excel.RequestContext) => Promise<T>) => Promise<T>;
type ObjectApiVersion = "1.7" | "1.13";

interface TableIdentity {
  readonly id: string;
  readonly name: string;
  readonly range: string;
  readonly has_headers: boolean;
  readonly show_totals: boolean;
}

interface NamedRangeIdentity {
  readonly name: string;
  readonly scope: string;
  readonly sheet: string;
  readonly range: string;
}

/** Native table operations scoped to the explicitly selected worksheet. */
export class OfficeTableObjectAdapter implements ObjectCapabilityAdapter<"table"> {
  readonly objectType = "table" as const;
  readonly #run: ExcelBatchRunner;
  readonly #supportsApi: (version: ObjectApiVersion) => boolean;

  constructor(
    run?: ExcelBatchRunner,
    supportsApi: (version: ObjectApiVersion) => boolean = supportsExcelApi,
  ) {
    this.#run = run ?? ((batch) => Excel.run(batch));
    this.#supportsApi = supportsApi;
  }

  async execute(
    input: ModifyObjectInput & { readonly objectType: "table" },
  ): Promise<ObjectAdapterResult> {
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
        throw new ExcelAdapterCapabilityError(`table ${input.action} is not supported`);
    }
  }

  async #list(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItemOrNullObject(input.sheet);
      workbook.load("name");
      worksheet.load("id,name,isNullObject");
      await context.sync();
      assertSheet(worksheet, input.sheet);

      const tables = worksheet.tables;
      tables.load("items/id,items/name,items/showHeaders,items/showTotals");
      await context.sync();
      const ranges = tables.items.map((table) => {
        const range = table.getRange();
        range.load("address");
        return range;
      });
      await context.sync();

      return objectResult(input, workbook.name, worksheet, {
        objects: tables.items.map((table, index) => tableIdentity(table, ranges[index])),
      });
    });
  }

  async #create(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const name = objectName(input.name);
    const sourceRange = tableSourceRange(input.sourceRange, input.sheet);
    const hasHeaders = input.hasHeaders ?? true;
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItemOrNullObject(input.sheet);
      workbook.load("name");
      worksheet.load("id,name,isNullObject");
      await context.sync();
      assertSheet(worksheet, input.sheet);

      const existing = workbook.tables.getItemOrNullObject(name);
      existing.load("id,name,isNullObject");
      await context.sync();
      if (!existing.isNullObject) {
        throw new ExcelAdapterInputError(`A table named '${name}' already exists in the workbook`);
      }

      const source = worksheet.getRange(sourceRange);
      const created = worksheet.tables.add(source, hasHeaders);
      created.name = name;
      const range = created.getRange();
      created.load("id,name,showHeaders,showTotals");
      range.load("address");
      await context.sync();
      const identity = tableIdentity(created, range);
      if (identity.name !== name)
        throw new Error("Excel did not preserve the requested table name");

      return objectResult(input, workbook.name, worksheet, { ...identity }, identity.name);
    });
  }

  async #update(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const name = objectName(input.name);
    const sourceRange =
      input.sourceRange === undefined
        ? undefined
        : tableSourceRange(input.sourceRange, input.sheet);
    if (sourceRange === undefined && input.hasHeaders === undefined) {
      throw new ExcelAdapterInputError("table update requires source_range or has_headers");
    }
    if (sourceRange !== undefined && !this.#supportsApi("1.13")) {
      throw new ExcelAdapterCapabilityError("table source update requires ExcelApi 1.13");
    }

    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItemOrNullObject(input.sheet);
      workbook.load("name");
      worksheet.load("id,name,isNullObject");
      await context.sync();
      assertSheet(worksheet, input.sheet);

      const table = worksheet.tables.getItemOrNullObject(name);
      table.load("id,name,showHeaders,showTotals,isNullObject");
      await context.sync();
      if (table.isNullObject) throw new ExcelObjectNotFoundError("table", name);

      if (sourceRange !== undefined) table.resize(worksheet.getRange(sourceRange));
      if (input.hasHeaders !== undefined) table.showHeaders = input.hasHeaders;
      const range = table.getRange();
      table.load("id,name,showHeaders,showTotals");
      range.load("address");
      await context.sync();
      const identity = tableIdentity(table, range);

      return objectResult(input, workbook.name, worksheet, { ...identity }, identity.name);
    });
  }

  async #delete(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const name = objectName(input.name);
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItemOrNullObject(input.sheet);
      workbook.load("name");
      worksheet.load("id,name,isNullObject");
      await context.sync();
      assertSheet(worksheet, input.sheet);

      const table = worksheet.tables.getItemOrNullObject(name);
      table.load("id,name,showHeaders,showTotals,isNullObject");
      await context.sync();
      if (table.isNullObject) throw new ExcelObjectNotFoundError("table", name);
      const range = table.getRange();
      range.load("address");
      await context.sync();
      const identity = tableIdentity(table, range);

      table.delete();
      await context.sync();
      const deleted = worksheet.tables.getItemOrNullObject(identity.id);
      deleted.load("isNullObject");
      await context.sync();
      if (!deleted.isNullObject) throw new Error(`Excel did not delete table '${identity.name}'`);

      return objectResult(input, workbook.name, worksheet, { ...identity }, identity.name);
    });
  }
}

/** Native worksheet-scoped named-range operations. */
export class OfficeNamedRangeObjectAdapter implements ObjectCapabilityAdapter<"named_range"> {
  readonly objectType = "named_range" as const;
  readonly #run: ExcelBatchRunner;
  readonly #supportsApi: (version: ObjectApiVersion) => boolean;

  constructor(
    run?: ExcelBatchRunner,
    supportsApi: (version: ObjectApiVersion) => boolean = supportsExcelApi,
  ) {
    this.#run = run ?? ((batch) => Excel.run(batch));
    this.#supportsApi = supportsApi;
  }

  async execute(
    input: ModifyObjectInput & { readonly objectType: "named_range" },
  ): Promise<ObjectAdapterResult> {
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
        throw new ExcelAdapterCapabilityError(`named range ${input.action} is not supported`);
    }
  }

  async #list(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItemOrNullObject(input.sheet);
      workbook.load("name");
      worksheet.load("id,name,isNullObject");
      await context.sync();
      assertSheet(worksheet, input.sheet);

      const names = worksheet.names;
      names.load("items/name,items/scope,items/type");
      await context.sync();
      const rangeItems = names.items.filter((item) => String(item.type) === "Range");
      const ranges = rangeItems.map((item) => {
        const range = item.getRangeOrNullObject();
        range.load("address,isNullObject");
        return range;
      });
      await context.sync();

      return objectResult(input, workbook.name, worksheet, {
        objects: rangeItems.flatMap((item, index) => {
          const range = ranges[index];
          return range?.isNullObject ? [] : [namedRangeIdentity(item, worksheet.name, range)];
        }),
      });
    });
  }

  async #create(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const name = objectName(input.name);
    const reference = namedRangeReference(input);
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItemOrNullObject(input.sheet);
      workbook.load("name");
      worksheet.load("id,name,isNullObject");
      await context.sync();
      assertSheet(worksheet, input.sheet);

      const existing = worksheet.names.getItemOrNullObject(name);
      existing.load("name,isNullObject");
      await context.sync();
      if (!existing.isNullObject) {
        throw new ExcelAdapterInputError(
          `A worksheet-scoped name '${name}' already exists on '${input.sheet}'`,
        );
      }

      const nativeReference =
        reference.kind === "range" ? worksheet.getRange(reference.address) : reference.formula;
      const created = worksheet.names.add(name, nativeReference);
      const range = created.getRangeOrNullObject();
      created.load("name,scope,type");
      range.load("address,isNullObject");
      await context.sync();
      if (range.isNullObject || String(created.type) !== "Range") {
        created.delete();
        await context.sync();
        throw new ExcelAdapterInputError("named_range formula must resolve to a range");
      }
      const identity = namedRangeIdentity(created, worksheet.name, range);
      if (identity.name !== name)
        throw new Error("Excel did not preserve the requested named range");

      return objectResult(input, workbook.name, worksheet, { ...identity }, identity.name);
    });
  }

  async #update(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const name = objectName(input.name);
    const reference = namedRangeReference(input);
    if (!this.#supportsApi("1.7")) {
      throw new ExcelAdapterCapabilityError("named range update requires ExcelApi 1.7");
    }

    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItemOrNullObject(input.sheet);
      workbook.load("name");
      worksheet.load("id,name,isNullObject");
      await context.sync();
      assertSheet(worksheet, input.sheet);

      const item = worksheet.names.getItemOrNullObject(name);
      item.load("formula,name,scope,type,isNullObject");
      await context.sync();
      if (item.isNullObject || String(item.type) !== "Range") {
        throw new ExcelObjectNotFoundError("named range", name);
      }
      if (typeof item.formula !== "string")
        throw new Error("Excel returned an invalid named range formula");
      const previousFormula = item.formula;

      if (reference.kind === "range") {
        const nextRange = worksheet.getRange(reference.address);
        nextRange.load("address");
        await context.sync();
        item.formula = `=${nextRange.address}`;
      } else {
        item.formula = reference.formula;
      }
      await context.sync();

      item.load("name,scope,type");
      const resolved = item.getRangeOrNullObject();
      resolved.load("address,isNullObject");
      await context.sync();
      if (resolved.isNullObject || String(item.type) !== "Range") {
        item.formula = previousFormula;
        await context.sync();
        throw new ExcelAdapterInputError("named_range formula must resolve to a range");
      }
      const identity = namedRangeIdentity(item, worksheet.name, resolved);

      return objectResult(input, workbook.name, worksheet, { ...identity }, identity.name);
    });
  }

  async #delete(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const name = objectName(input.name);
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheet = workbook.worksheets.getItemOrNullObject(input.sheet);
      workbook.load("name");
      worksheet.load("id,name,isNullObject");
      await context.sync();
      assertSheet(worksheet, input.sheet);

      const item = worksheet.names.getItemOrNullObject(name);
      item.load("name,scope,type,isNullObject");
      await context.sync();
      if (item.isNullObject || String(item.type) !== "Range") {
        throw new ExcelObjectNotFoundError("named range", name);
      }
      const range = item.getRangeOrNullObject();
      range.load("address,isNullObject");
      await context.sync();
      if (range.isNullObject) throw new ExcelObjectNotFoundError("named range", name);
      const identity = namedRangeIdentity(item, worksheet.name, range);

      item.delete();
      await context.sync();
      const deleted = worksheet.names.getItemOrNullObject(identity.name);
      deleted.load("isNullObject");
      await context.sync();
      if (!deleted.isNullObject)
        throw new Error(`Excel did not delete named range '${identity.name}'`);

      return objectResult(input, workbook.name, worksheet, { ...identity }, identity.name);
    });
  }
}

/** Production registry: only completed object capabilities replace fail-closed entries. */
export function createOfficeObjectAdapters(): ObjectAdapters & {
  readonly data_validation: OfficeDataValidationObjectAdapter;
} {
  return {
    ...createUnavailableObjectAdapters(),
    table: new OfficeTableObjectAdapter(),
    chart: new OfficeChartObjectAdapter(),
    pivot_table: new OfficePivotTableObjectAdapter(),
    named_range: new OfficeNamedRangeObjectAdapter(),
    conditional_format: new OfficeConditionalFormatObjectAdapter(),
    data_validation: new OfficeDataValidationObjectAdapter(),
  };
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

function tableIdentity(table: Excel.Table, range: Excel.Range | undefined): TableIdentity {
  if (!range) throw new Error("Excel omitted a table range");
  return {
    id: requiredNativeString(table.id, "table id"),
    name: requiredNativeString(table.name, "table name"),
    range: requiredNativeString(range.address, "table range"),
    has_headers: table.showHeaders,
    show_totals: table.showTotals,
  };
}

function namedRangeIdentity(
  item: Excel.NamedItem,
  sheet: string,
  range: Excel.Range | undefined,
): NamedRangeIdentity {
  if (!range) throw new Error("Excel omitted a named range address");
  return {
    name: requiredNativeString(item.name, "named range name"),
    scope: requiredNativeString(String(item.scope), "named range scope"),
    sheet,
    range: requiredNativeString(range.address, "named range address"),
  };
}

function namedRangeReference(
  input: ModifyObjectInput,
):
  | { readonly kind: "range"; readonly address: string }
  | { readonly kind: "formula"; readonly formula: string } {
  if ((input.range === undefined) === (input.formula === undefined)) {
    throw new ExcelAdapterInputError("named_range requires exactly one of range or formula");
  }
  if (input.range !== undefined) {
    try {
      return { kind: "range", address: parseRangeAddress(input.range).address };
    } catch (error) {
      throw a1InputError(error, "named_range range");
    }
  }
  if (!input.formula?.startsWith("=")) {
    throw new ExcelAdapterInputError("named_range formula must start with '='");
  }
  return { kind: "formula", formula: input.formula };
}

function tableSourceRange(value: string | undefined, sheet: string): string {
  if (value === undefined) throw new ExcelAdapterInputError("table source_range is required");
  if (value.includes("[") || value.includes("]")) {
    throw new ExcelAdapterInputError("table source_range cannot reference an external workbook");
  }
  const separator = value.lastIndexOf("!");
  const address = separator < 0 ? value : value.slice(separator + 1);
  if (separator >= 0) {
    const qualifier = unquoteSheetName(value.slice(0, separator));
    if (qualifier !== sheet) {
      throw new ExcelAdapterInputError("table source_range must be on the target sheet");
    }
  }
  try {
    return parseRangeAddress(address).address;
  } catch (error) {
    throw a1InputError(error, "table source_range");
  }
}

function unquoteSheetName(value: string): string {
  if (!value.startsWith("'")) return value;
  if (!value.endsWith("'") || value.length < 2) {
    throw new ExcelAdapterInputError("table source_range has an invalid sheet qualifier");
  }
  return value.slice(1, -1).replaceAll("''", "'");
}

function a1InputError(error: unknown, label: string): ExcelAdapterInputError {
  if (error instanceof A1AddressError)
    return new ExcelAdapterInputError(`${label}: ${error.message}`);
  throw error;
}

function objectName(value: string | undefined): string {
  if (typeof value !== "string" || value.length === 0) {
    throw new ExcelAdapterInputError("object name must be non-empty");
  }
  return value;
}

function assertSheet(
  worksheet: Excel.Worksheet & { readonly isNullObject: boolean },
  requestedName: string,
): void {
  if (worksheet.isNullObject) throw new ExcelSheetNotFoundError(requestedName);
}

function requiredNativeString(value: unknown, label: string): string {
  if (typeof value !== "string" || value.length === 0) {
    throw new Error(`Excel returned an invalid ${label}`);
  }
  return value;
}

function supportsExcelApi(version: ObjectApiVersion): boolean {
  return (
    typeof Office === "undefined" || Office.context.requirements.isSetSupported("ExcelApi", version)
  );
}
