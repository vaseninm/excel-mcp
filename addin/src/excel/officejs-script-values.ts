export const SCRIPT_UNDEFINED = Object.freeze({ kind: "undefined" as const });

export type ScriptPrimitive = null | boolean | number | string;
export type ScriptUndefined = typeof SCRIPT_UNDEFINED;

export class ScriptArrayValue {
  readonly kind = "array" as const;
  readonly items: ScriptValue[];

  constructor(items: readonly ScriptValue[]) {
    this.items = [...items];
  }
}

export class ScriptRecordValue {
  readonly kind = "record" as const;
  readonly fields: Map<string, ScriptValue>;

  constructor(entries: Iterable<readonly [string, ScriptValue]> = []) {
    this.fields = new Map(entries);
  }
}

/** Opaque interpreter value. It never contains an Office.js proxy directly. */
export interface ScriptHostHandle {
  readonly kind: "host";
  readonly type: string;
  readonly id: string;
}

export type ScriptValue =
  | ScriptPrimitive
  | ScriptUndefined
  | ScriptArrayValue
  | ScriptRecordValue
  | ScriptHostHandle;

export type ScriptHostInvocation =
  | { readonly kind: "value"; readonly invoke: () => ScriptValue }
  | { readonly kind: "awaitable"; readonly invoke: () => Promise<ScriptValue> };

/**
 * Abstract capability boundary. Task 12.2 only defines the typed contract;
 * the Office.js handle implementation and allowlist belong to task 12.3.
 */
export interface ScriptHostRuntime {
  isHandle(value: ScriptValue): value is ScriptHostHandle;
  get(handle: ScriptHostHandle, property: string): ScriptValue;
  set(handle: ScriptHostHandle, property: string, value: ScriptValue): void;
  prepareCall(
    handle: ScriptHostHandle,
    property: string,
    args: readonly ScriptValue[],
  ): ScriptHostInvocation;
}

export type PlainScriptValue =
  | null
  | boolean
  | number
  | string
  | readonly PlainScriptValue[]
  | { readonly [key: string]: PlainScriptValue };

/** Converts local data to plain JSON-shaped values and refuses host handles. */
export function scriptValueToPlain(value: ScriptValue): PlainScriptValue | undefined {
  return convertScriptValue(value, new Set());
}

function convertScriptValue(
  value: ScriptValue,
  ancestors: Set<ScriptArrayValue | ScriptRecordValue>,
): PlainScriptValue | undefined {
  if (value === SCRIPT_UNDEFINED) return undefined;
  if (value === null || typeof value === "boolean" || typeof value === "string") {
    return value;
  }
  if (typeof value === "number") {
    if (!Number.isFinite(value)) throw new TypeError("Script numbers must be finite");
    return value;
  }
  if (value instanceof ScriptArrayValue) {
    assertAcyclic(value, ancestors);
    ancestors.add(value);
    try {
      return value.items.map((item) => {
        const plain = convertScriptValue(item, ancestors);
        return plain === undefined ? null : plain;
      });
    } finally {
      ancestors.delete(value);
    }
  }
  if (value instanceof ScriptRecordValue) {
    assertAcyclic(value, ancestors);
    ancestors.add(value);
    try {
      const plain = Object.create(null) as Record<string, PlainScriptValue>;
      for (const [key, item] of value.fields) {
        const converted = convertScriptValue(item, ancestors);
        if (converted !== undefined) plain[key] = converted;
      }
      return plain;
    } finally {
      ancestors.delete(value);
    }
  }
  throw new TypeError("Office.js host handles cannot be serialized as script data");
}

function assertAcyclic(
  value: ScriptArrayValue | ScriptRecordValue,
  ancestors: ReadonlySet<ScriptArrayValue | ScriptRecordValue>,
): void {
  if (ancestors.has(value)) throw new TypeError("Cyclic script data cannot be serialized");
}
