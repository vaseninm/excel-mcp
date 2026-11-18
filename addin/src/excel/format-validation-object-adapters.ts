import { A1AddressError, parseRangeAddress } from "./a1";
import {
  ExcelAdapterCapabilityError,
  ExcelAdapterInputError,
  ExcelObjectNotFoundError,
  ExcelSheetNotFoundError,
} from "./errors";
import type { ModifyObjectInput, ObjectAdapterResult, ObjectCapabilityAdapter } from "./objects";

type ExcelBatchRunner = <T>(batch: (context: Excel.RequestContext) => Promise<T>) => Promise<T>;
type CapabilityCheck = (version: "1.6" | "1.8" | "1.17") => boolean;
type ValidationSettings = {
  readonly rule: Excel.DataValidationRule;
  readonly ignoreBlanks?: boolean;
  readonly errorAlert?: Excel.DataValidationErrorAlert;
};
type ConditionalRule =
  | { readonly type: "Custom"; readonly formula: string }
  | {
      readonly type: "CellValue";
      readonly operator: Excel.ConditionalCellValueRule["operator"];
      readonly formula1: string;
      readonly formula2?: string;
    };

/** Conditional-format create/update/delete for custom and cell-value rules. */
export class OfficeConditionalFormatObjectAdapter
  implements ObjectCapabilityAdapter<"conditional_format">
{
  readonly objectType = "conditional_format" as const;
  readonly #run: ExcelBatchRunner;
  readonly #supportsApi: CapabilityCheck;

  constructor(run?: ExcelBatchRunner, supportsApi: CapabilityCheck = supportsExcelApi) {
    this.#run = run ?? ((batch) => Excel.run(batch));
    this.#supportsApi = supportsApi;
  }

  async execute(
    input: ModifyObjectInput & { readonly objectType: "conditional_format" },
  ): Promise<ObjectAdapterResult> {
    if (!this.#supportsApi("1.6")) {
      throw new ExcelAdapterCapabilityError("conditional format operations require ExcelApi 1.6");
    }
    switch (input.action) {
      case "create":
        return this.#create(input);
      case "update":
        return this.#update(input);
      case "delete":
        return this.#delete(input);
      case "list":
      case "inspect":
      case "refresh":
        throw new ExcelAdapterCapabilityError(
          `conditional format ${input.action} is not supported`,
        );
    }
  }

  async #create(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const address = localRange(input.range, "conditional_format range");
    const rule = conditionalRule(input.rule);
    const format = conditionalFormat(input.format);
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadSheet(context, input.sheet);
      const range = worksheet.getRange(address);
      const created = range.conditionalFormats.add(rule.type);
      applyConditionalRule(created, rule);
      applyConditionalFormat(created, rule.type, format);
      const nativeRange = created.getRangeOrNullObject();
      created.load("id,type");
      nativeRange.load("address,isNullObject");
      await context.sync();
      if (nativeRange.isNullObject) throw new Error("Excel omitted the conditional format range");
      return result(
        input,
        workbook.name,
        worksheet,
        {
          id: nativeString(created.id, "conditional format id"),
          type: String(created.type),
          range: nativeString(nativeRange.address, "conditional format range"),
        },
        created.id,
      );
    });
  }

  async #update(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const id = objectName(input.name);
    const rule = input.rule === undefined ? undefined : conditionalRule(input.rule);
    const format = conditionalFormat(input.format);
    const address =
      input.range === undefined ? undefined : localRange(input.range, "conditional_format range");
    if (!rule && !format && !address) {
      throw new ExcelAdapterInputError("conditional_format update requires range, rule, or format");
    }
    if (address && !this.#supportsApi("1.17")) {
      throw new ExcelAdapterCapabilityError("moving a conditional format requires ExcelApi 1.17");
    }
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadSheet(context, input.sheet);
      const formats = worksheet.getRange().conditionalFormats;
      formats.load("items/id,items/type");
      await context.sync();
      const target = formats.items.find((item) => item.id === id);
      if (!target) throw new ExcelObjectNotFoundError("conditional format", id);
      const targetType = String(target.type);
      if (rule && targetType !== rule.type) {
        throw new ExcelAdapterInputError("conditional_format update cannot change rule type");
      }
      if (rule) applyConditionalRule(target, rule);
      applyConditionalFormat(target, targetType, format);
      if (address) target.setRanges(worksheet.getRange(address));
      await context.sync();
      const nativeRange = target.getRangeOrNullObject();
      target.load("id,type");
      nativeRange.load("address,isNullObject");
      await context.sync();
      if (nativeRange.isNullObject) throw new Error("Excel omitted the conditional format range");
      return result(
        input,
        workbook.name,
        worksheet,
        {
          id: nativeString(target.id, "conditional format id"),
          type: String(target.type),
          range: nativeString(nativeRange.address, "conditional format range"),
        },
        target.id,
      );
    });
  }

  async #delete(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const id = objectName(input.name);
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadSheet(context, input.sheet);
      const formats = worksheet.getRange().conditionalFormats;
      formats.load("items/id,items/type");
      await context.sync();
      const target = formats.items.find((item) => item.id === id);
      if (!target) throw new ExcelObjectNotFoundError("conditional format", id);
      const nativeRange = target.getRangeOrNullObject();
      nativeRange.load("address,isNullObject");
      await context.sync();
      if (nativeRange.isNullObject) throw new Error("Excel omitted the conditional format range");
      const details = { id: target.id, type: String(target.type), range: nativeRange.address };
      target.delete();
      await context.sync();
      formats.load("items/id");
      await context.sync();
      if (formats.items.some((item) => item.id === id)) {
        throw new Error(`Excel did not delete conditional format '${id}'`);
      }
      return result(input, workbook.name, worksheet, details, id);
    });
  }
}

/** Range-addressed data validation create/update/delete. */
export class OfficeDataValidationObjectAdapter
  implements ObjectCapabilityAdapter<"data_validation">
{
  readonly objectType = "data_validation" as const;
  readonly #run: ExcelBatchRunner;
  readonly #supportsApi: CapabilityCheck;

  constructor(run?: ExcelBatchRunner, supportsApi: CapabilityCheck = supportsExcelApi) {
    this.#run = run ?? ((batch) => Excel.run(batch));
    this.#supportsApi = supportsApi;
  }

  async execute(
    input: ModifyObjectInput & { readonly objectType: "data_validation" },
  ): Promise<ObjectAdapterResult> {
    this.#assertSupported();
    switch (input.action) {
      case "create":
        return this.#write(input, "create");
      case "update":
        return this.#write(input, "update");
      case "delete":
        return this.#delete(input);
      case "list":
      case "inspect":
      case "refresh":
        throw new ExcelAdapterCapabilityError(`data validation ${input.action} is not supported`);
    }
  }

  async setList(input: {
    readonly sheet: string;
    readonly range: string;
    readonly options: unknown;
    readonly allowBlank: boolean;
    readonly replace: boolean;
  }) {
    this.#assertSupported();
    const address = localRange(input.range, "data validation range");
    if (
      !Array.isArray(input.options) ||
      input.options.length === 0 ||
      input.options.some(
        (option) =>
          typeof option !== "string" ||
          option.trim() === "" ||
          /[,\r\n\t]/.test(option) ||
          option.includes("\0"),
      )
    ) {
      throw new ExcelAdapterInputError(
        "options must contain non-blank strings without commas or control characters",
      );
    }
    const source = input.options.join(",");
    if (source.trimStart().startsWith("=") || source.length > 255) {
      throw new ExcelAdapterInputError(
        "The list must be literal text and at most 255 characters including separators",
      );
    }
    return this.#writeRule(input.sheet, address, input.replace ? "replace" : "create", {
      rule: { list: { source, inCellDropDown: true } },
      ignoreBlanks: input.allowBlank,
      errorAlert: { showAlert: true, style: "Stop", title: "", message: "" },
    });
  }

  #assertSupported() {
    if (!this.#supportsApi("1.8")) {
      throw new ExcelAdapterCapabilityError("data validation operations require ExcelApi 1.8");
    }
  }

  async #write(
    input: ModifyObjectInput,
    action: "create" | "update",
  ): Promise<ObjectAdapterResult> {
    const requested = action === "create" ? input.range : input.name;
    const address = targetRange(requested, input.sheet, "data validation target");
    if (input.range !== undefined) {
      const explicit = targetRange(input.range, input.sheet, "data_validation range");
      if (explicit !== address) {
        throw new ExcelAdapterInputError("data_validation update cannot move to a different range");
      }
    }
    const updated = await this.#writeRule(
      input.sheet,
      address,
      action,
      dataValidationRule(input.rule),
    );
    return {
      workbook: updated.workbook,
      sheet: updated.sheet,
      sheetId: updated.sheetId,
      objectType: input.objectType,
      action: input.action,
      affectedObject: updated.address,
      details: { id: updated.address, range: updated.address, type: updated.type },
    };
  }

  async #writeRule(
    sheet: string,
    address: string,
    action: "create" | "update" | "replace",
    validation: ValidationSettings,
  ) {
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadSheet(context, sheet);
      const range = worksheet.getRange(address);
      const target = range.dataValidation;
      range.load("address");
      target.load("type");
      await context.sync();
      const current = String(target.type);
      if (action === "create" && current !== "None") {
        throw new ExcelAdapterInputError(`Data validation already exists on '${range.address}'`);
      }
      if (action === "update" && current === "None") {
        throw new ExcelObjectNotFoundError("data validation", range.address);
      }
      if (action === "replace") {
        // Excel rejects assigning a rule across cells with mixed validation.
        // Queue the range-local clear and replacement in the same write batch.
        target.clear();
      }
      target.rule = validation.rule;
      if (validation.ignoreBlanks !== undefined) {
        target.ignoreBlanks = validation.ignoreBlanks;
      }
      if (validation.errorAlert) {
        target.errorAlert = validation.errorAlert;
      }
      target.load(validation.errorAlert ? "type,rule,ignoreBlanks,errorAlert" : "type");
      await context.sync();
      const type = String(target.type);
      if (type === "None") {
        throw new Error("Excel did not apply data validation");
      }
      if (
        validation.errorAlert &&
        (type !== "List" ||
          target.rule.list?.source !== validation.rule.list?.source ||
          !target.rule.list?.inCellDropDown ||
          target.ignoreBlanks !== validation.ignoreBlanks ||
          !target.errorAlert.showAlert ||
          target.errorAlert.style !== "Stop")
      ) {
        throw new Error("Excel did not apply the requested dropdown settings");
      }
      return {
        workbook: workbook.name,
        sheet: worksheet.name,
        sheetId: worksheet.id,
        address: range.address,
        type,
      };
    });
  }

  async #delete(input: ModifyObjectInput): Promise<ObjectAdapterResult> {
    const address = targetRange(input.name, input.sheet, "data validation target");
    return this.#run(async (context) => {
      const { workbook, worksheet } = await loadSheet(context, input.sheet);
      const range = worksheet.getRange(address);
      range.load("address");
      range.dataValidation.load("type");
      await context.sync();
      if (String(range.dataValidation.type) === "None") {
        throw new ExcelObjectNotFoundError("data validation", range.address);
      }
      const previousType = String(range.dataValidation.type);
      range.dataValidation.clear();
      range.dataValidation.load("type");
      await context.sync();
      if (String(range.dataValidation.type) !== "None") {
        throw new Error(`Excel did not clear data validation on '${range.address}'`);
      }
      return result(
        input,
        workbook.name,
        worksheet,
        {
          id: range.address,
          range: range.address,
          type: previousType,
        },
        range.address,
      );
    });
  }
}

function conditionalRule(value: Readonly<Record<string, unknown>> | undefined): ConditionalRule {
  const rule = record(value, "conditional_format rule");
  const type = exactString(rule.type, "conditional_format rule.type");
  if (type === "custom") {
    exactKeys(rule, ["type", "formula"], "conditional_format custom rule");
    return { type: "Custom", formula: formula(rule.formula, "conditional_format formula") };
  }
  if (type === "cell_value") {
    exactKeys(
      rule,
      ["type", "operator", "formula1", "formula2"],
      "conditional_format cell_value rule",
    );
    const operator = conditionalOperator(rule.operator);
    const formula1 = scalarFormula(rule.formula1, "conditional_format formula1");
    const formula2 =
      rule.formula2 === undefined
        ? undefined
        : scalarFormula(rule.formula2, "conditional_format formula2");
    if ((operator === "Between" || operator === "NotBetween") && formula2 === undefined) {
      throw new ExcelAdapterInputError(`${operator} requires formula2`);
    }
    return {
      type: "CellValue",
      operator,
      formula1,
      ...(formula2 === undefined ? {} : { formula2 }),
    };
  }
  throw new ExcelAdapterInputError("conditional_format rule.type must be custom or cell_value");
}

function conditionalFormat(
  value: Readonly<Record<string, unknown>> | undefined,
): Readonly<Record<string, unknown>> | undefined {
  if (value === undefined) return undefined;
  const format = record(value, "conditional_format format");
  exactKeys(format, ["font", "fill", "number_format"], "conditional_format format");
  if (format.font !== undefined) {
    const font = record(format.font, "conditional_format font");
    exactKeys(font, ["bold", "italic", "underline", "color"], "conditional_format font");
  }
  return format;
}

function applyConditionalRule(target: Excel.ConditionalFormat, rule: ConditionalRule): void {
  if (rule.type === "Custom") target.custom.rule.formula = rule.formula;
  else target.cellValue.rule = rule;
}

function applyConditionalFormat(
  target: Excel.ConditionalFormat,
  type: string,
  value: Readonly<Record<string, unknown>> | undefined,
): void {
  if (!value) return;
  if (type !== "Custom" && type !== "CellValue") {
    throw new ExcelAdapterCapabilityError(`format updates are not supported for ${type}`);
  }
  const format = type === "Custom" ? target.custom.format : target.cellValue.format;
  if (value.fill !== undefined)
    format.fill.color = exactString(value.fill, "conditional_format fill");
  if (value.number_format !== undefined)
    format.numberFormat = exactString(
      value.number_format,
      "conditional_format number_format",
      true,
    );
  if (value.font !== undefined) {
    const font = record(value.font, "conditional_format font");
    if (font.bold !== undefined) format.font.bold = exactBoolean(font.bold, "font.bold");
    if (font.italic !== undefined) format.font.italic = exactBoolean(font.italic, "font.italic");
    if (font.color !== undefined) format.font.color = exactString(font.color, "font.color");
    if (font.underline !== undefined) {
      const underline = exactString(font.underline, "font.underline");
      if (underline !== "none" && underline !== "single" && underline !== "double") {
        throw new ExcelAdapterInputError(
          "conditional_format underline must be none, single, or double",
        );
      }
      format.font.underline = ({ none: "None", single: "Single", double: "Double" } as const)[
        underline
      ];
    }
  }
}

function dataValidationRule(
  value: Readonly<Record<string, unknown>> | undefined,
): ValidationSettings {
  const input = record(value, "data_validation rule");
  const type = exactString(input.type, "data_validation rule.type");
  const ignoreBlanks =
    input.ignore_blanks === undefined
      ? undefined
      : exactBoolean(input.ignore_blanks, "ignore_blanks");
  if (type === "list") {
    exactKeys(
      input,
      ["type", "source", "in_cell_dropdown", "ignore_blanks"],
      "data_validation list rule",
    );
    return {
      rule: {
        list: {
          source: exactString(input.source, "list source"),
          inCellDropDown:
            input.in_cell_dropdown === undefined
              ? true
              : exactBoolean(input.in_cell_dropdown, "in_cell_dropdown"),
        },
      },
      ...(ignoreBlanks === undefined ? {} : { ignoreBlanks }),
    };
  }
  if (type === "custom") {
    exactKeys(input, ["type", "formula", "ignore_blanks"], "data_validation custom rule");
    return {
      rule: { custom: { formula: formula(input.formula, "data_validation formula") } },
      ...(ignoreBlanks === undefined ? {} : { ignoreBlanks }),
    };
  }
  const key = (
    { whole_number: "wholeNumber", decimal: "decimal", text_length: "textLength" } as const
  )[type as "whole_number" | "decimal" | "text_length"];
  if (!key) throw new ExcelAdapterInputError("data_validation rule.type is not supported");
  exactKeys(
    input,
    ["type", "operator", "formula1", "formula2", "ignore_blanks"],
    `data_validation ${type} rule`,
  );
  const operator = validationOperator(input.operator);
  const formula1 = numberOrString(input.formula1, "data_validation formula1");
  const formula2 =
    input.formula2 === undefined
      ? undefined
      : numberOrString(input.formula2, "data_validation formula2");
  if ((operator === "Between" || operator === "NotBetween") && formula2 === undefined) {
    throw new ExcelAdapterInputError(`${operator} requires formula2`);
  }
  return {
    rule: { [key]: { operator, formula1, ...(formula2 === undefined ? {} : { formula2 }) } },
    ...(ignoreBlanks === undefined ? {} : { ignoreBlanks }),
  };
}

async function loadSheet(
  context: Excel.RequestContext,
  name: string,
): Promise<{ workbook: Excel.Workbook; worksheet: Excel.Worksheet }> {
  const workbook = context.workbook;
  const worksheet = workbook.worksheets.getItemOrNullObject(name);
  workbook.load("name");
  worksheet.load("id,name,isNullObject");
  await context.sync();
  if (worksheet.isNullObject) throw new ExcelSheetNotFoundError(name);
  return { workbook, worksheet };
}

function result(
  input: ModifyObjectInput,
  workbook: string,
  worksheet: Excel.Worksheet,
  details: Readonly<Record<string, unknown>>,
  affectedObject: string,
): ObjectAdapterResult {
  return {
    workbook,
    sheet: worksheet.name,
    sheetId: worksheet.id,
    objectType: input.objectType,
    action: input.action,
    affectedObject,
    details,
  };
}

function localRange(value: string | undefined, label: string): string {
  if (value === undefined) throw new ExcelAdapterInputError(`${label} is required`);
  try {
    return parseRangeAddress(value).address;
  } catch (error) {
    if (error instanceof A1AddressError)
      throw new ExcelAdapterInputError(`${label}: ${error.message}`);
    throw error;
  }
}

function targetRange(value: string | undefined, sheet: string, label: string): string {
  if (value === undefined) throw new ExcelAdapterInputError(`${label} is required`);
  if (value.includes("[") || value.includes("]"))
    throw new ExcelAdapterInputError(`${label} cannot reference an external workbook`);
  const separator = value.lastIndexOf("!");
  if (separator < 0) return localRange(value, label);
  const qualifier = value
    .slice(0, separator)
    .replace(/^'(.*)'$/, "$1")
    .replaceAll("''", "'");
  if (qualifier !== sheet) throw new ExcelAdapterInputError(`${label} must be on the target sheet`);
  return localRange(value.slice(separator + 1), label);
}

function record(value: unknown, label: string): Readonly<Record<string, unknown>> {
  if (typeof value !== "object" || value === null || Array.isArray(value))
    throw new ExcelAdapterInputError(`${label} must be an object`);
  return value as Readonly<Record<string, unknown>>;
}

function exactKeys(
  value: Readonly<Record<string, unknown>>,
  allowed: readonly string[],
  label: string,
): void {
  const extra = Object.keys(value).find((key) => !allowed.includes(key));
  if (extra) throw new ExcelAdapterInputError(`${label} does not support '${extra}'`);
}

function exactString(value: unknown, label: string, allowEmpty = false): string {
  if (typeof value !== "string" || (!allowEmpty && value.length === 0))
    throw new ExcelAdapterInputError(`${label} must be ${allowEmpty ? "a string" : "non-empty"}`);
  return value;
}

function exactBoolean(value: unknown, label: string): boolean {
  if (typeof value !== "boolean") throw new ExcelAdapterInputError(`${label} must be boolean`);
  return value;
}

function formula(value: unknown, label: string): string {
  const result = exactString(value, label);
  if (!result.startsWith("=")) throw new ExcelAdapterInputError(`${label} must start with '='`);
  return result;
}

function scalarFormula(value: unknown, label: string): string {
  if (
    (typeof value !== "string" && typeof value !== "number") ||
    (typeof value === "number" && !Number.isFinite(value))
  )
    throw new ExcelAdapterInputError(`${label} must be a finite number or string`);
  return String(value);
}

function numberOrString(value: unknown, label: string): string | number {
  if (typeof value === "string" || (typeof value === "number" && Number.isFinite(value)))
    return value;
  throw new ExcelAdapterInputError(`${label} must be a finite number or string`);
}

const conditionalOperators = [
  "Between",
  "NotBetween",
  "EqualTo",
  "NotEqualTo",
  "GreaterThan",
  "LessThan",
  "GreaterThanOrEqual",
  "LessThanOrEqual",
] as const;
function conditionalOperator(value: unknown): (typeof conditionalOperators)[number] {
  if (typeof value === "string" && conditionalOperators.includes(value as never))
    return value as (typeof conditionalOperators)[number];
  throw new ExcelAdapterInputError("conditional_format operator is not supported");
}

const validationOperators = [
  "Between",
  "NotBetween",
  "EqualTo",
  "NotEqualTo",
  "GreaterThan",
  "LessThan",
  "GreaterThanOrEqualTo",
  "LessThanOrEqualTo",
] as const;
function validationOperator(value: unknown): (typeof validationOperators)[number] {
  if (typeof value === "string" && validationOperators.includes(value as never))
    return value as (typeof validationOperators)[number];
  throw new ExcelAdapterInputError("data_validation operator is not supported");
}

function objectName(value: string | undefined): string {
  if (!value) throw new ExcelAdapterInputError("object name must be non-empty");
  return value;
}

function nativeString(value: unknown, label: string): string {
  if (typeof value !== "string" || value.length === 0)
    throw new Error(`Excel returned an invalid ${label}`);
  return value;
}

function supportsExcelApi(version: "1.6" | "1.8" | "1.17"): boolean {
  return (
    typeof Office === "undefined" || Office.context.requirements.isSetSupported("ExcelApi", version)
  );
}
