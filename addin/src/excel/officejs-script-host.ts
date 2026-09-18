import { OfficeJsScriptError } from "./officejs-script-interpreter";
import {
  SCRIPT_UNDEFINED,
  ScriptArrayValue,
  type ScriptHostHandle,
  type ScriptHostInvocation,
  type ScriptHostRuntime,
  ScriptRecordValue,
  type ScriptValue,
} from "./officejs-script-values";

type HostHandleType =
  | "request_context"
  | "workbook"
  | "worksheet_collection"
  | "worksheet"
  | "range";

interface HostRecord {
  readonly type: HostHandleType;
  readonly target: object;
}

interface HostPropertyPolicy {
  readonly get?: (target: object, runtime: AllowlistedOfficeJsHostRuntime) => ScriptValue;
  readonly set?: (
    target: object,
    value: ScriptValue,
    runtime: AllowlistedOfficeJsHostRuntime,
  ) => void;
}

interface PreparedHostCall {
  readonly kind: "value" | "awaitable";
  readonly invoke: () => ScriptValue | Promise<ScriptValue>;
}

interface HostMethodPolicy {
  readonly prepare: (
    target: object,
    args: readonly ScriptValue[],
    runtime: AllowlistedOfficeJsHostRuntime,
  ) => PreparedHostCall;
}

type ValueMethodPreparer = (
  target: object,
  args: readonly ScriptValue[],
  runtime: AllowlistedOfficeJsHostRuntime,
) => () => ScriptValue;

type AwaitableMethodPreparer = (
  target: object,
  args: readonly ScriptValue[],
  runtime: AllowlistedOfficeJsHostRuntime,
) => () => Promise<ScriptValue>;

interface HostTypePolicy {
  readonly properties: Readonly<Record<string, HostPropertyPolicy>>;
  readonly methods: Readonly<Record<string, HostMethodPolicy>>;
}

export interface OfficeJsScriptHost {
  readonly host: ScriptHostRuntime;
  readonly bindings: Readonly<Record<string, ScriptValue>>;
}

const forbiddenProperties = new Set(["constructor", "prototype", "__proto__"]);

const sheetVisibility = new Set(["Visible", "Hidden", "VeryHidden"]);
const clearApplyTo = new Set(["All", "Contents", "Formats", "Hyperlinks", "RemoveHyperlinks"]);
const copyTypes = new Set(["All", "Formulas", "Link", "Values", "Formats"]);
const insertDirections = new Set(["Down", "Right"]);
const deleteDirections = new Set(["Left", "Up"]);

const worksheetCollectionLoadProperties = new Set([
  "items/id",
  "items/name",
  "items/position",
  "items/visibility",
]);
const worksheetLoadProperties = new Set(["id", "name", "position", "visibility", "isNullObject"]);
const rangeLoadProperties = new Set([
  "address",
  "rowCount",
  "columnCount",
  "values",
  "formulas",
  "numberFormat",
  "text",
  "isNullObject",
]);

/**
 * Builds the only host surface available to an interpreted Office.js script.
 * Native proxies stay in private maps; scripts receive frozen identity tokens.
 */
export function createOfficeJsScriptHost(context: Excel.RequestContext): OfficeJsScriptHost {
  const runtime = new AllowlistedOfficeJsHostRuntime();
  return Object.freeze({
    host: runtime,
    bindings: Object.freeze({
      context: runtime.expose("request_context", context),
      Excel: excelEnumBindings(),
    }),
  });
}

class AllowlistedOfficeJsHostRuntime implements ScriptHostRuntime {
  readonly #records = new Map<ScriptHostHandle, HostRecord>();
  readonly #handlesByTarget = new WeakMap<object, Map<HostHandleType, ScriptHostHandle>>();
  #nextHandleId = 1;

  expose(type: HostHandleType, target: object): ScriptHostHandle {
    if ((typeof target !== "object" && typeof target !== "function") || target === null) {
      throw policyViolation(`Host '${type}' did not return an object`);
    }
    let byType = this.#handlesByTarget.get(target);
    if (!byType) {
      byType = new Map();
      this.#handlesByTarget.set(target, byType);
    }
    const existing = byType.get(type);
    if (existing) return existing;
    const handle = Object.freeze({
      kind: "host" as const,
      type,
      id: `officejs-${this.#nextHandleId++}`,
    });
    byType.set(type, handle);
    this.#records.set(handle, { type, target });
    return handle;
  }

  isHandle(value: ScriptValue): value is ScriptHostHandle {
    return (
      typeof value === "object" && value !== null && this.#records.has(value as ScriptHostHandle)
    );
  }

  get(handle: ScriptHostHandle, property: string): ScriptValue {
    assertPropertyName(property);
    const record = this.#record(handle);
    const descriptor = hostPolicies[record.type].properties[property];
    if (!descriptor?.get) {
      throw policyViolation(`Reading '${record.type}.${property}' is not allowed`);
    }
    return this.#validateResult(descriptor.get(record.target, this));
  }

  set(handle: ScriptHostHandle, property: string, value: ScriptValue): void {
    assertPropertyName(property);
    const record = this.#record(handle);
    const descriptor = hostPolicies[record.type].properties[property];
    if (!descriptor?.set) {
      throw policyViolation(`Writing '${record.type}.${property}' is not allowed`);
    }
    descriptor.set(record.target, value, this);
  }

  prepareCall(
    handle: ScriptHostHandle,
    property: string,
    args: readonly ScriptValue[],
  ): ScriptHostInvocation {
    assertPropertyName(property);
    const record = this.#record(handle);
    const descriptor = hostPolicies[record.type].methods[property];
    if (!descriptor) {
      throw policyViolation(`Calling '${record.type}.${property}' is not allowed`);
    }
    const prepared = descriptor.prepare(record.target, args, this);
    if (prepared.kind === "awaitable") {
      return {
        kind: "awaitable",
        invoke: async () => this.#validateResult(await prepared.invoke()),
      };
    }
    return {
      kind: "value",
      invoke: () => {
        const result = prepared.invoke();
        if (result instanceof Promise) {
          throw policyViolation(
            `Synchronous host call '${record.type}.${property}' returned a promise`,
          );
        }
        return this.#validateResult(result);
      },
    };
  }

  target(handle: ScriptValue, expectedType: HostHandleType): object {
    if (!this.isHandle(handle)) throw policyViolation(`Expected a '${expectedType}' host handle`);
    const record = this.#record(handle);
    if (record.type !== expectedType) {
      throw policyViolation(`Expected a '${expectedType}' host handle, received '${record.type}'`);
    }
    return record.target;
  }

  #record(handle: ScriptHostHandle): HostRecord {
    const record = this.#records.get(handle);
    if (!record) throw policyViolation("Unknown or forged Office.js host handle");
    if (handle.type !== record.type) throw policyViolation("Office.js host handle type mismatch");
    return record;
  }

  #validateResult(value: ScriptValue): ScriptValue {
    assertScriptValue(value, this, new Set());
    return value;
  }
}

const hostPolicies: Readonly<Record<HostHandleType, HostTypePolicy>> = Object.freeze({
  request_context: Object.freeze({
    properties: Object.freeze({
      workbook: readable((target, runtime) =>
        runtime.expose("workbook", (target as Excel.RequestContext).workbook),
      ),
    }),
    methods: Object.freeze({
      sync: awaitableMethod((target, args) => {
        expectArgumentCount(args, 0, "context.sync");
        return async () => {
          await (target as Excel.RequestContext).sync();
          return SCRIPT_UNDEFINED;
        };
      }),
    }),
  }),
  workbook: Object.freeze({
    properties: Object.freeze({
      worksheets: readable((target, runtime) =>
        runtime.expose("worksheet_collection", (target as Excel.Workbook).worksheets),
      ),
    }),
    methods: Object.freeze({
      getSelectedRange: valueMethod((target, args, runtime) => {
        expectArgumentCount(args, 0, "workbook.getSelectedRange");
        return () => runtime.expose("range", (target as Excel.Workbook).getSelectedRange());
      }),
    }),
  }),
  worksheet_collection: Object.freeze({
    properties: Object.freeze({}),
    methods: Object.freeze({
      load: valueMethod((target, args, runtime) => {
        const selection = loadSelection(args, worksheetCollectionLoadProperties, "worksheets.load");
        return () => {
          (target as Excel.WorksheetCollection).load(selection);
          return runtime.expose("worksheet_collection", target);
        };
      }),
      getActiveWorksheet: valueMethod((target, args, runtime) => {
        expectArgumentCount(args, 0, "worksheets.getActiveWorksheet");
        return () =>
          runtime.expose("worksheet", (target as Excel.WorksheetCollection).getActiveWorksheet());
      }),
      getItem: valueMethod((target, args, runtime) => {
        const name = singleStringArgument(args, "worksheets.getItem");
        return () =>
          runtime.expose("worksheet", (target as Excel.WorksheetCollection).getItem(name));
      }),
      getItemOrNullObject: valueMethod((target, args, runtime) => {
        const name = singleStringArgument(args, "worksheets.getItemOrNullObject");
        return () =>
          runtime.expose(
            "worksheet",
            (target as Excel.WorksheetCollection).getItemOrNullObject(name),
          );
      }),
      add: valueMethod((target, args, runtime) => {
        expectArgumentRange(args, 0, 1, "worksheets.add");
        const name = args.length === 0 ? undefined : expectString(args[0], "worksheet name");
        return () => runtime.expose("worksheet", (target as Excel.WorksheetCollection).add(name));
      }),
    }),
  }),
  worksheet: Object.freeze({
    properties: Object.freeze({
      id: readable((target) => hostDataToScriptValue((target as Excel.Worksheet).id)),
      name: readWrite(
        (target) => hostDataToScriptValue((target as Excel.Worksheet).name),
        (target, value) => {
          (target as Excel.Worksheet).name = expectString(value, "worksheet.name");
        },
      ),
      position: readWrite(
        (target) => hostDataToScriptValue((target as Excel.Worksheet).position),
        (target, value) => {
          (target as Excel.Worksheet).position = expectInteger(value, "worksheet.position");
        },
      ),
      visibility: readWrite(
        (target) => hostDataToScriptValue((target as Excel.Worksheet).visibility),
        (target, value) => {
          (target as Excel.Worksheet).visibility = expectEnum(
            value,
            sheetVisibility,
            "worksheet.visibility",
          ) as Excel.SheetVisibility;
        },
      ),
      isNullObject: readable((target) =>
        hostDataToScriptValue((target as Excel.Worksheet).isNullObject),
      ),
    }),
    methods: Object.freeze({
      load: valueMethod((target, args, runtime) => {
        const selection = loadSelection(args, worksheetLoadProperties, "worksheet.load");
        return () => {
          (target as Excel.Worksheet).load(selection);
          return runtime.expose("worksheet", target);
        };
      }),
      getRange: valueMethod((target, args, runtime) => {
        const address = singleStringArgument(args, "worksheet.getRange");
        return () => runtime.expose("range", (target as Excel.Worksheet).getRange(address));
      }),
      getUsedRangeOrNullObject: valueMethod((target, args, runtime) => {
        expectArgumentRange(args, 0, 1, "worksheet.getUsedRangeOrNullObject");
        const valuesOnly = args.length === 0 ? undefined : expectBoolean(args[0], "valuesOnly");
        return () =>
          runtime.expose("range", (target as Excel.Worksheet).getUsedRangeOrNullObject(valuesOnly));
      }),
      activate: valueMethod((target, args) => {
        expectArgumentCount(args, 0, "worksheet.activate");
        return () => {
          (target as Excel.Worksheet).activate();
          return SCRIPT_UNDEFINED;
        };
      }),
      delete: valueMethod((target, args) => {
        expectArgumentCount(args, 0, "worksheet.delete");
        return () => {
          (target as Excel.Worksheet).delete();
          return SCRIPT_UNDEFINED;
        };
      }),
      calculate: valueMethod((target, args) => {
        expectArgumentRange(args, 0, 1, "worksheet.calculate");
        const markAllDirty = args.length === 0 ? undefined : expectBoolean(args[0], "markAllDirty");
        return () => {
          (target as Excel.Worksheet).calculate(markAllDirty ?? false);
          return SCRIPT_UNDEFINED;
        };
      }),
    }),
  }),
  range: Object.freeze({
    properties: Object.freeze({
      address: readable((target) => hostDataToScriptValue((target as Excel.Range).address)),
      rowCount: readable((target) => hostDataToScriptValue((target as Excel.Range).rowCount)),
      columnCount: readable((target) => hostDataToScriptValue((target as Excel.Range).columnCount)),
      isNullObject: readable((target) =>
        hostDataToScriptValue((target as Excel.Range).isNullObject),
      ),
      values: readWrite(
        (target) => hostDataToScriptValue((target as Excel.Range).values),
        (target, value) => {
          (target as Excel.Range).values = scalarMatrix(value, "range.values");
        },
      ),
      formulas: readWrite(
        (target) => hostDataToScriptValue((target as Excel.Range).formulas),
        (target, value) => {
          (target as Excel.Range).formulas = scalarMatrix(value, "range.formulas");
        },
      ),
      numberFormat: readWrite(
        (target) => hostDataToScriptValue((target as Excel.Range).numberFormat),
        (target, value) => {
          (target as Excel.Range).numberFormat = stringMatrix(value, "range.numberFormat");
        },
      ),
      text: readable((target) => hostDataToScriptValue((target as Excel.Range).text)),
    }),
    methods: Object.freeze({
      load: valueMethod((target, args, runtime) => {
        const selection = loadSelection(args, rangeLoadProperties, "range.load");
        return () => {
          (target as Excel.Range).load(selection);
          return runtime.expose("range", target);
        };
      }),
      clear: valueMethod((target, args) => {
        expectArgumentRange(args, 0, 1, "range.clear");
        const applyTo =
          args.length === 0
            ? undefined
            : (expectEnum(args[0], clearApplyTo, "range.clear applyTo") as Excel.ClearApplyTo);
        return () => {
          (target as Excel.Range).clear(applyTo);
          return SCRIPT_UNDEFINED;
        };
      }),
      select: valueMethod((target, args) => {
        expectArgumentCount(args, 0, "range.select");
        return () => {
          (target as Excel.Range).select();
          return SCRIPT_UNDEFINED;
        };
      }),
      copyFrom: valueMethod((target, args, runtime) => {
        expectArgumentRange(args, 1, 4, "range.copyFrom");
        const source = runtime.target(args[0] ?? SCRIPT_UNDEFINED, "range") as Excel.Range;
        const copyType =
          args.length < 2
            ? undefined
            : (expectEnum(args[1], copyTypes, "range.copyFrom copyType") as Excel.RangeCopyType);
        const skipBlanks =
          args.length < 3 ? undefined : expectBoolean(args[2], "range.copyFrom skipBlanks");
        const transpose =
          args.length < 4 ? undefined : expectBoolean(args[3], "range.copyFrom transpose");
        return () => {
          (target as Excel.Range).copyFrom(source, copyType, skipBlanks, transpose);
          return SCRIPT_UNDEFINED;
        };
      }),
      insert: valueMethod((target, args, runtime) => {
        expectArgumentCount(args, 1, "range.insert");
        const direction = expectEnum(args[0], insertDirections, "range.insert direction");
        return () =>
          runtime.expose(
            "range",
            (target as Excel.Range).insert(direction as Excel.InsertShiftDirection),
          );
      }),
      delete: valueMethod((target, args) => {
        expectArgumentCount(args, 1, "range.delete");
        const direction = expectEnum(args[0], deleteDirections, "range.delete direction");
        return () => {
          (target as Excel.Range).delete(direction as Excel.DeleteShiftDirection);
          return SCRIPT_UNDEFINED;
        };
      }),
      getOffsetRange: valueMethod((target, args, runtime) => {
        expectArgumentCount(args, 2, "range.getOffsetRange");
        const rowOffset = expectInteger(args[0], "rowOffset");
        const columnOffset = expectInteger(args[1], "columnOffset");
        return () =>
          runtime.expose("range", (target as Excel.Range).getOffsetRange(rowOffset, columnOffset));
      }),
      getResizedRange: valueMethod((target, args, runtime) => {
        expectArgumentCount(args, 2, "range.getResizedRange");
        const deltaRows = expectInteger(args[0], "deltaRows");
        const deltaColumns = expectInteger(args[1], "deltaColumns");
        return () =>
          runtime.expose("range", (target as Excel.Range).getResizedRange(deltaRows, deltaColumns));
      }),
    }),
  }),
});

function readable(
  get: (target: object, runtime: AllowlistedOfficeJsHostRuntime) => ScriptValue,
): HostPropertyPolicy {
  return Object.freeze({ get });
}

function readWrite(
  get: (target: object, runtime: AllowlistedOfficeJsHostRuntime) => ScriptValue,
  set: (target: object, value: ScriptValue, runtime: AllowlistedOfficeJsHostRuntime) => void,
): HostPropertyPolicy {
  return Object.freeze({ get, set });
}

function valueMethod(prepare: ValueMethodPreparer): HostMethodPolicy {
  return Object.freeze({
    prepare: (
      target: object,
      args: readonly ScriptValue[],
      runtime: AllowlistedOfficeJsHostRuntime,
    ) => ({
      kind: "value" as const,
      invoke: prepare(target, args, runtime),
    }),
  });
}

function awaitableMethod(prepare: AwaitableMethodPreparer): HostMethodPolicy {
  return Object.freeze({
    prepare: (
      target: object,
      args: readonly ScriptValue[],
      runtime: AllowlistedOfficeJsHostRuntime,
    ) => ({
      kind: "awaitable" as const,
      invoke: prepare(target, args, runtime),
    }),
  });
}

function assertPropertyName(property: string): void {
  if (forbiddenProperties.has(property)) {
    throw policyViolation(`Property '${property}' is forbidden`);
  }
}

function expectArgumentCount(args: readonly ScriptValue[], count: number, operation: string): void {
  if (args.length !== count) {
    throw policyViolation(`${operation} expects ${count} argument(s), received ${args.length}`);
  }
}

function expectArgumentRange(
  args: readonly ScriptValue[],
  minimum: number,
  maximum: number,
  operation: string,
): void {
  if (args.length < minimum || args.length > maximum) {
    throw policyViolation(
      `${operation} expects ${minimum}-${maximum} argument(s), received ${args.length}`,
    );
  }
}

function singleStringArgument(args: readonly ScriptValue[], operation: string): string {
  expectArgumentCount(args, 1, operation);
  return expectString(args[0], `${operation} argument`);
}

function expectString(value: ScriptValue | undefined, label: string): string {
  if (typeof value !== "string") throw policyViolation(`${label} must be a string`);
  return value;
}

function expectBoolean(value: ScriptValue | undefined, label: string): boolean {
  if (typeof value !== "boolean") throw policyViolation(`${label} must be a boolean`);
  return value;
}

function expectInteger(value: ScriptValue | undefined, label: string): number {
  if (typeof value !== "number" || !Number.isSafeInteger(value)) {
    throw policyViolation(`${label} must be a safe integer`);
  }
  return value;
}

function expectEnum(
  value: ScriptValue | undefined,
  allowed: ReadonlySet<string>,
  label: string,
): string {
  const item = expectString(value, label);
  if (!allowed.has(item)) throw policyViolation(`${label} is not an allowed enum value`);
  return item;
}

function loadSelection(
  args: readonly ScriptValue[],
  allowed: ReadonlySet<string>,
  operation: string,
): string | string[] {
  expectArgumentCount(args, 1, operation);
  const value = args[0];
  const selections =
    typeof value === "string"
      ? [value]
      : value instanceof ScriptArrayValue
        ? value.items.map((item) => expectString(item, `${operation} selector`))
        : (() => {
            throw policyViolation(`${operation} requires a string or local string array`);
          })();
  if (selections.length === 0) throw policyViolation(`${operation} selection cannot be empty`);
  for (const selection of selections) {
    if (!allowed.has(selection)) {
      throw policyViolation(`${operation} cannot load '${selection}'`);
    }
  }
  return typeof value === "string" ? value : selections;
}

function scalarMatrix(value: ScriptValue, label: string): (string | number | boolean)[][] {
  if (!(value instanceof ScriptArrayValue) || value.items.length === 0) {
    throw policyViolation(`${label} must be a non-empty local matrix`);
  }
  let width: number | undefined;
  return value.items.map((row, rowIndex) => {
    if (!(row instanceof ScriptArrayValue) || row.items.length === 0) {
      throw policyViolation(`${label}[${rowIndex}] must be a non-empty local array`);
    }
    width ??= row.items.length;
    if (row.items.length !== width) throw policyViolation(`${label} must be rectangular`);
    return row.items.map((cell, columnIndex) => {
      if (typeof cell !== "string" && typeof cell !== "number" && typeof cell !== "boolean") {
        throw policyViolation(`${label}[${rowIndex}][${columnIndex}] must be a scalar`);
      }
      if (typeof cell === "number" && !Number.isFinite(cell)) {
        throw policyViolation(`${label}[${rowIndex}][${columnIndex}] must be finite`);
      }
      return cell;
    });
  });
}

function stringMatrix(value: ScriptValue, label: string): string[][] {
  return scalarMatrix(value, label).map((row, rowIndex) =>
    row.map((cell, columnIndex) => {
      if (typeof cell !== "string") {
        throw policyViolation(`${label}[${rowIndex}][${columnIndex}] must be a string`);
      }
      return cell;
    }),
  );
}

function hostDataToScriptValue(value: unknown, ancestors = new Set<object>()): ScriptValue {
  if (value === undefined) return SCRIPT_UNDEFINED;
  if (value === null || typeof value === "string" || typeof value === "boolean") return value;
  if (typeof value === "number") {
    if (!Number.isFinite(value)) throw policyViolation("Host returned a non-finite number");
    return value;
  }
  if (typeof value !== "object") {
    throw policyViolation(`Host returned unsupported '${typeof value}' data`);
  }
  if (ancestors.has(value)) throw policyViolation("Host returned cyclic data");
  ancestors.add(value);
  try {
    if (Array.isArray(value)) {
      const names = Object.getOwnPropertyNames(value);
      if (names.some((name) => name !== "length" && !/^(?:0|[1-9][0-9]*)$/.test(name))) {
        throw policyViolation("Host array contains non-index properties");
      }
      const items: ScriptValue[] = [];
      for (let index = 0; index < value.length; index += 1) {
        const descriptor = Object.getOwnPropertyDescriptor(value, String(index));
        if (!descriptor || !("value" in descriptor)) {
          throw policyViolation("Host array contains a hole or accessor");
        }
        items.push(hostDataToScriptValue(descriptor.value, ancestors));
      }
      return new ScriptArrayValue(items);
    }
    const prototype = Object.getPrototypeOf(value);
    if (prototype !== Object.prototype && prototype !== null) {
      throw policyViolation("Raw Office.js proxies and class instances cannot enter script data");
    }
    if (Object.getOwnPropertySymbols(value).length !== 0) {
      throw policyViolation("Host data cannot contain symbol properties");
    }
    const entries: Array<readonly [string, ScriptValue]> = [];
    for (const name of Object.getOwnPropertyNames(value)) {
      assertPropertyName(name);
      const descriptor = Object.getOwnPropertyDescriptor(value, name);
      if (!descriptor || !("value" in descriptor) || !descriptor.enumerable) {
        throw policyViolation("Host data cannot contain accessors or hidden properties");
      }
      entries.push([name, hostDataToScriptValue(descriptor.value, ancestors)]);
    }
    return new ScriptRecordValue(entries);
  } finally {
    ancestors.delete(value);
  }
}

function assertScriptValue(
  value: ScriptValue,
  runtime: AllowlistedOfficeJsHostRuntime,
  ancestors: Set<ScriptArrayValue | ScriptRecordValue>,
): void {
  if (
    value === SCRIPT_UNDEFINED ||
    value === null ||
    typeof value === "string" ||
    typeof value === "boolean"
  ) {
    return;
  }
  if (typeof value === "number") {
    if (!Number.isFinite(value)) throw policyViolation("Host returned a non-finite script number");
    return;
  }
  if (runtime.isHandle(value)) return;
  if (value instanceof ScriptArrayValue) {
    if (ancestors.has(value)) throw policyViolation("Host returned cyclic script data");
    ancestors.add(value);
    try {
      for (const item of value.items) assertScriptValue(item, runtime, ancestors);
    } finally {
      ancestors.delete(value);
    }
    return;
  }
  if (value instanceof ScriptRecordValue) {
    if (ancestors.has(value)) throw policyViolation("Host returned cyclic script data");
    ancestors.add(value);
    try {
      for (const [key, item] of value.fields) {
        assertPropertyName(key);
        assertScriptValue(item, runtime, ancestors);
      }
    } finally {
      ancestors.delete(value);
    }
    return;
  }
  throw policyViolation("Host returned a raw function, proxy, or untyped object");
}

function excelEnumBindings(): ScriptRecordValue {
  return new ScriptRecordValue([
    ["ClearApplyTo", enumRecord(clearApplyTo)],
    ["DeleteShiftDirection", enumRecord(deleteDirections)],
    ["InsertShiftDirection", enumRecord(insertDirections)],
    ["RangeCopyType", enumRecord(copyTypes)],
    ["SheetVisibility", enumRecord(sheetVisibility)],
  ]);
}

function enumRecord(values: ReadonlySet<string>): ScriptRecordValue {
  return new ScriptRecordValue([...values].map((value) => [value, value] as const));
}

function policyViolation(message: string): OfficeJsScriptError {
  return new OfficeJsScriptError("OFFICEJS_POLICY_VIOLATION", message);
}
