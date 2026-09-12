import Ajv2020, { type ErrorObject, type ValidateFunction } from "ajv/dist/2020.js";
import addFormats from "ajv-formats";
import protocolSchema from "../../../shared/schemas/protocol.json";

export const protocolSchemaId = "https://excel-live-mcp.local/schemas/v1/protocol.json";

type JsonRecord = Record<string, unknown>;

export type ProtocolValidationResult =
  | { readonly valid: true }
  | { readonly valid: false; readonly errors: readonly ProtocolValidationIssue[] };

export interface ProtocolValidationIssue {
  readonly instancePath: string;
  readonly schemaPath: string;
  readonly keyword: string;
  readonly message: string;
}

export class ProtocolValidationError extends Error {
  readonly issues: readonly ProtocolValidationIssue[];

  constructor(context: string, issues: readonly ProtocolValidationIssue[]) {
    super(`Invalid ${context}: ${issues.map((issue) => issue.message).join("; ")}`);
    this.name = "ProtocolValidationError";
    this.issues = issues;
  }
}

const schemaDocument = protocolSchema as {
  readonly $id?: unknown;
  readonly $defs?: Readonly<Record<string, unknown>>;
};

if (schemaDocument.$id !== protocolSchemaId) {
  throw new Error(`Unexpected protocol schema id: ${String(schemaDocument.$id)}`);
}

const ajv = new Ajv2020({
  allErrors: true,
  allowUnionTypes: true,
  strict: true,
  // Conditional fragments intentionally refer to properties declared by their
  // enclosing definition. They are valid Draft 2020-12 schemas but Ajv's
  // optional strict authoring checks cannot resolve that outer scope.
  strictRequired: false,
  strictTypes: false,
});
addFormats(ajv);
ajv.addSchema(protocolSchema);

const validators = new Map<string, ValidateFunction>();

function isRecord(value: unknown): value is JsonRecord {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isPlainJson(value: unknown, ancestors = new Set<object>()): boolean {
  if (value === null || typeof value === "string" || typeof value === "boolean") return true;
  if (typeof value === "number") return Number.isFinite(value);
  if (typeof value !== "object" || ancestors.has(value)) return false;

  try {
    const prototype = Object.getPrototypeOf(value);
    if (Array.isArray(value)) {
      if (prototype !== Array.prototype) return false;
      const descriptors = Object.getOwnPropertyDescriptors(value);
      const keys = Reflect.ownKeys(descriptors);
      if (
        keys.some((key) => typeof key !== "string" || (key !== "length" && !isArrayIndex(key))) ||
        keys.length !== value.length + 1
      ) {
        return false;
      }
      ancestors.add(value);
      for (let index = 0; index < value.length; index += 1) {
        const descriptor = descriptors[String(index)];
        if (!descriptor?.enumerable || !Object.hasOwn(descriptor, "value")) return false;
        if (!isPlainJson(descriptor.value, ancestors)) return false;
      }
      ancestors.delete(value);
      return true;
    }

    if (prototype !== Object.prototype && prototype !== null) return false;
    const descriptors = Object.getOwnPropertyDescriptors(value);
    if (Reflect.ownKeys(descriptors).some((key) => typeof key !== "string")) return false;
    ancestors.add(value);
    for (const descriptor of Object.values(descriptors)) {
      if (!descriptor.enumerable || !Object.hasOwn(descriptor, "value")) return false;
      if (!isPlainJson(descriptor.value, ancestors)) return false;
    }
    ancestors.delete(value);
    return true;
  } catch {
    // Host proxies can throw while exposing a prototype or property descriptor.
    return false;
  }
}

function isArrayIndex(key: string): boolean {
  const number = Number(key);
  return Number.isInteger(number) && number >= 0 && number < 2 ** 32 - 1 && String(number) === key;
}

function issues(
  errors: readonly ErrorObject[] | null | undefined,
): readonly ProtocolValidationIssue[] {
  return (errors ?? []).map((error) => ({
    instancePath: error.instancePath,
    schemaPath: error.schemaPath,
    keyword: error.keyword,
    message: error.message ?? error.keyword,
  }));
}

function invalid(message: string): ProtocolValidationResult {
  return {
    valid: false,
    errors: [
      {
        instancePath: "",
        schemaPath: "",
        keyword: "semantic",
        message,
      },
    ],
  };
}

function validatorFor(schemaName: string): ValidateFunction | undefined {
  const definitions = schemaDocument.$defs;
  if (!definitions || !Object.hasOwn(definitions, schemaName)) return undefined;

  const existing = validators.get(schemaName);
  if (existing) return existing;

  const validator = ajv.getSchema(`${protocolSchemaId}#/$defs/${schemaName}`);
  if (!validator) throw new Error(`Protocol schema definition did not compile: ${schemaName}`);
  validators.set(schemaName, validator);
  return validator;
}

/** Validates data against a named root definition in the shared protocol schema. */
export function validateSchema(schemaName: string, data: unknown): ProtocolValidationResult {
  if (!isPlainJson(data)) return invalid("Protocol data must be finite plain JSON");
  const validator = validatorFor(schemaName);
  if (!validator) return invalid(`Unknown protocol schema definition: ${schemaName}`);
  if (!validator(data)) return { valid: false, errors: issues(validator.errors) };
  if (schemaName === "command" || schemaName === "relay_command") {
    return validateCommandRelationships(data);
  }
  return { valid: true };
}

/** Validates public tool input directly from the source-of-truth `tool_<name>` definition. */
export function validateTool(toolName: string, argumentsValue: unknown): ProtocolValidationResult {
  return validateSchema(`tool_${toolName}`, argumentsValue);
}

/**
 * Validates the transport envelope plus relationships that JSON Schema cannot
 * compare dynamically: duplicated operation and optional session identifiers.
 */
export function validateCommand(command: unknown): ProtocolValidationResult {
  return validateSchema("command", command);
}

function validateCommandRelationships(command: unknown): ProtocolValidationResult {
  if (!isRecord(command) || !isRecord(command.arguments)) return { valid: true };

  const argumentsValue = command.arguments;
  if (
    typeof argumentsValue.operation_id === "string" &&
    command.operation_id !== argumentsValue.operation_id
  ) {
    return invalid("command.operation_id must equal arguments.operation_id");
  }
  if (typeof argumentsValue.session === "string" && command.session !== argumentsValue.session) {
    return invalid("command.session must equal arguments.session when explicitly supplied");
  }
  return { valid: true };
}

export function validateResult(result: unknown): ProtocolValidationResult {
  return validateSchema("result", result);
}

export function validateOperationStatus(status: unknown): ProtocolValidationResult {
  return validateSchema("operation_status", status);
}

export function assertValid(
  context: string,
  result: ProtocolValidationResult,
): asserts result is { readonly valid: true } {
  if (!result.valid) throw new ProtocolValidationError(context, result.errors);
}

export function assertValidCommand(command: unknown): void {
  assertValid("command", validateCommand(command));
}

export function assertValidTool(toolName: string, argumentsValue: unknown): void {
  assertValid(`arguments for ${toolName}`, validateTool(toolName, argumentsValue));
}
