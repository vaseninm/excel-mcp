import { ExcelAdapterCapabilityError, ExcelAdapterInputError } from "./errors";

export const modifyObjectTypes = [
  "table",
  "chart",
  "pivot_table",
  "named_range",
  "conditional_format",
  "data_validation",
] as const;

export type ModifyObjectType = (typeof modifyObjectTypes)[number];
export type ModifyObjectAction = "list" | "create" | "update" | "delete" | "inspect" | "refresh";

export interface ModifyObjectInput {
  readonly objectType: ModifyObjectType;
  readonly action: ModifyObjectAction;
  readonly sheet: string;
  readonly name?: string;
  readonly sourceRange?: string;
  readonly range?: string;
  readonly chartType?: string;
  readonly title?: string;
  readonly left?: number;
  readonly top?: number;
  readonly width?: number;
  readonly height?: number;
  readonly hasHeaders?: boolean;
  readonly formula?: string;
  readonly rule?: Readonly<Record<string, unknown>>;
  readonly format?: Readonly<Record<string, unknown>>;
}

export interface ObjectAdapterResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly objectType: ModifyObjectType;
  readonly action: ModifyObjectAction;
  readonly affectedObject?: string;
  readonly summary?: string;
  readonly details?: Readonly<Record<string, unknown>>;
}

export interface ObjectCapabilityAdapter<T extends ModifyObjectType = ModifyObjectType> {
  readonly objectType: T;
  execute(input: ModifyObjectInput & { readonly objectType: T }): Promise<ObjectAdapterResult>;
}

export type ObjectAdapters = {
  readonly [T in ModifyObjectType]: ObjectCapabilityAdapter<T>;
};

/** Selects one capability boundary without allowing cross-type fallback. */
export function objectAdapterFor<T extends ModifyObjectType>(
  adapters: ObjectAdapters,
  objectType: T,
): ObjectCapabilityAdapter<T> {
  const adapter = adapters[objectType];
  if (adapter.objectType !== objectType) {
    throw new ExcelAdapterInputError(`Object adapter '${objectType}' is misconfigured`);
  }
  return adapter;
}

class UnavailableObjectCapabilityAdapter<T extends ModifyObjectType>
  implements ObjectCapabilityAdapter<T>
{
  readonly objectType: T;

  constructor(objectType: T) {
    this.objectType = objectType;
  }

  async execute(input: ModifyObjectInput & { readonly objectType: T }): Promise<never> {
    throw new ExcelAdapterCapabilityError(
      `${input.objectType.replaceAll("_", " ")} ${input.action} is not implemented`,
    );
  }
}

/**
 * Fail-closed production registry used while type-specific Office.js methods
 * are introduced by tasks 11.2-11.5. Replacing one entry cannot accidentally
 * enable another object type.
 */
export function createUnavailableObjectAdapters(): ObjectAdapters {
  return {
    table: new UnavailableObjectCapabilityAdapter("table"),
    chart: new UnavailableObjectCapabilityAdapter("chart"),
    pivot_table: new UnavailableObjectCapabilityAdapter("pivot_table"),
    named_range: new UnavailableObjectCapabilityAdapter("named_range"),
    conditional_format: new UnavailableObjectCapabilityAdapter("conditional_format"),
    data_validation: new UnavailableObjectCapabilityAdapter("data_validation"),
  };
}
