export class ExcelAdapterInputError extends Error {
  readonly code = "INVALID_ARGUMENTS";

  constructor(message: string) {
    super(message);
    this.name = "ExcelAdapterInputError";
  }
}

export class ExcelAdapterCapabilityError extends Error {
  readonly code = "API_NOT_SUPPORTED";

  constructor(message: string) {
    super(message);
    this.name = "ExcelAdapterCapabilityError";
  }
}

export class ExcelSheetNotFoundError extends Error {
  readonly code = "SHEET_NOT_FOUND";

  constructor(sheetName: string) {
    super(`Sheet not found: ${sheetName}`);
    this.name = "ExcelSheetNotFoundError";
  }
}

export class ExcelObjectNotFoundError extends Error {
  readonly code = "OBJECT_NOT_FOUND";

  constructor(objectType: string, name: string) {
    super(`${objectType.replaceAll("_", " ")} not found: ${name}`);
    this.name = "ExcelObjectNotFoundError";
  }
}
