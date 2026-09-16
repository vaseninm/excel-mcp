/**
 * Native worksheet operations adapted from henrysouchien/excel-mcp
 * addin/src/taskpane/services/OfficeService.ts at
 * 6c912246232e80c282ab4f3d4fc5b27e9901dbe5.
 *
 * Preview, snapshot, and restore-token behavior is intentionally outside this
 * adapter. The public handlers add those safety rules before calling a
 * destructive primitive.
 */
import { ExcelAdapterInputError, ExcelSheetNotFoundError } from "./errors";

type ExcelBatchRunner = <T>(batch: (context: Excel.RequestContext) => Promise<T>) => Promise<T>;

export interface CreateSheetInput {
  readonly name: string;
  readonly activate?: boolean;
}

export interface RenameSheetInput {
  readonly name: string;
  readonly newName: string;
}

export interface SheetIdentityResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly activeSheet: string;
}

export interface CreateSheetResult extends SheetIdentityResult {
  readonly created: true;
}

export interface RenameSheetResult extends SheetIdentityResult {
  readonly previousSheet: string;
  readonly renamed: boolean;
}

export interface DeleteSheetResult {
  readonly workbook: string;
  readonly sheet: string;
  readonly sheetId: string;
  readonly activeSheet: string;
  readonly remainingSheets: number;
  readonly deleted: true;
}

export interface ActivateSheetResult extends SheetIdentityResult {
  readonly previousSheet: string;
  readonly usedRange: null | {
    readonly address: string;
    readonly rowCount: number;
    readonly columnCount: number;
  };
}

export interface SetSheetVisibilityInput {
  readonly name: string;
  readonly visible: boolean;
}

export interface SetSheetVisibilityResult extends SheetIdentityResult {
  readonly previousVisibility: string;
  readonly visibility: "Visible" | "Hidden";
  readonly changed: boolean;
}

export interface SheetAdapter {
  create(input: CreateSheetInput): Promise<CreateSheetResult>;
  rename(input: RenameSheetInput): Promise<RenameSheetResult>;
  delete(name: string): Promise<DeleteSheetResult>;
  activate(name: string): Promise<ActivateSheetResult>;
  setVisibility(input: SetSheetVisibilityInput): Promise<SetSheetVisibilityResult>;
}

export class OfficeSheetAdapter implements SheetAdapter {
  readonly #run: ExcelBatchRunner;

  constructor(run?: ExcelBatchRunner) {
    this.#run = run ?? ((batch) => Excel.run(batch));
  }

  async create(input: CreateSheetInput): Promise<CreateSheetResult> {
    const name = requiredSheetName(input.name, "name");
    const activate = input.activate !== false;
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheets = workbook.worksheets;
      const existing = worksheets.getItemOrNullObject(name);
      workbook.load("name");
      existing.load("name,isNullObject");
      await context.sync();

      if (!existing.isNullObject) {
        throw new ExcelAdapterInputError(`A sheet named '${name}' already exists`);
      }

      const created = worksheets.add(name);
      if (activate) created.activate();
      const activeSheet = worksheets.getActiveWorksheet();
      created.load("id,name");
      activeSheet.load("name");
      await context.sync();

      return {
        workbook: workbook.name,
        sheet: created.name,
        sheetId: created.id,
        activeSheet: activeSheet.name,
        created: true,
      };
    });
  }

  async rename(input: RenameSheetInput): Promise<RenameSheetResult> {
    const name = requiredSheetName(input.name, "name");
    const newName = requiredSheetName(input.newName, "new_name");
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheets = workbook.worksheets;
      const activeSheet = worksheets.getActiveWorksheet();
      const target = worksheets.getItemOrNullObject(name);
      const conflicting = worksheets.getItemOrNullObject(newName);
      workbook.load("name");
      activeSheet.load("name");
      target.load("id,name,isNullObject");
      conflicting.load("name,isNullObject");
      await context.sync();

      if (target.isNullObject) throw new ExcelSheetNotFoundError(name);
      if (target.name === newName) {
        return {
          workbook: workbook.name,
          sheet: target.name,
          sheetId: target.id,
          activeSheet: activeSheet.name,
          previousSheet: target.name,
          renamed: false,
        };
      }
      if (!conflicting.isNullObject) {
        throw new ExcelAdapterInputError(`A sheet named '${newName}' already exists`);
      }

      const previousSheet = target.name;
      target.name = newName;
      await context.sync();
      const currentActive = worksheets.getActiveWorksheet();
      currentActive.load("name");
      await context.sync();

      return {
        workbook: workbook.name,
        sheet: newName,
        sheetId: target.id,
        activeSheet: currentActive.name,
        previousSheet,
        renamed: true,
      };
    });
  }

  async delete(nameInput: string): Promise<DeleteSheetResult> {
    const name = requiredSheetName(nameInput, "name");
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheets = workbook.worksheets;
      const target = worksheets.getItemOrNullObject(name);
      workbook.load("name");
      worksheets.load("items/name");
      target.load("id,name,isNullObject");
      await context.sync();

      if (target.isNullObject) throw new ExcelSheetNotFoundError(name);
      if (worksheets.items.length <= 1) {
        throw new ExcelAdapterInputError("Cannot delete the last worksheet in a workbook");
      }

      const deletedName = target.name;
      const deletedId = target.id;
      target.delete();
      await context.sync();
      worksheets.load("items/name");
      const activeSheet = worksheets.getActiveWorksheet();
      activeSheet.load("name");
      await context.sync();

      return {
        workbook: workbook.name,
        sheet: deletedName,
        sheetId: deletedId,
        activeSheet: activeSheet.name,
        remainingSheets: worksheets.items.length,
        deleted: true,
      };
    });
  }

  async activate(nameInput: string): Promise<ActivateSheetResult> {
    const name = requiredSheetName(nameInput, "name");
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const previousSheet = workbook.worksheets.getActiveWorksheet();
      const target = workbook.worksheets.getItemOrNullObject(name);
      workbook.load("name");
      previousSheet.load("name");
      target.load("id,name,isNullObject");
      await context.sync();

      if (target.isNullObject) throw new ExcelSheetNotFoundError(name);

      target.activate();
      const usedRange = target.getUsedRangeOrNullObject();
      usedRange.load("address,rowCount,columnCount,isNullObject");
      await context.sync();

      return {
        workbook: workbook.name,
        sheet: target.name,
        sheetId: target.id,
        activeSheet: target.name,
        previousSheet: previousSheet.name,
        usedRange: usedRange.isNullObject
          ? null
          : {
              address: localAddress(usedRange.address),
              rowCount: usedRange.rowCount,
              columnCount: usedRange.columnCount,
            },
      };
    });
  }

  async setVisibility(input: SetSheetVisibilityInput): Promise<SetSheetVisibilityResult> {
    const name = requiredSheetName(input.name, "name");
    return this.#run(async (context) => {
      const workbook = context.workbook;
      const worksheets = workbook.worksheets;
      const target = worksheets.getItemOrNullObject(name);
      const activeSheet = worksheets.getActiveWorksheet();
      workbook.load("name");
      worksheets.load("items/name,items/visibility");
      target.load("id,name,visibility,isNullObject");
      activeSheet.load("name");
      await context.sync();

      if (target.isNullObject) throw new ExcelSheetNotFoundError(name);
      const desired = input.visible ? "Visible" : "Hidden";
      const previousVisibility = String(target.visibility);
      if (previousVisibility === desired) {
        return {
          workbook: workbook.name,
          sheet: target.name,
          sheetId: target.id,
          activeSheet: activeSheet.name,
          previousVisibility,
          visibility: desired,
          changed: false,
        };
      }

      if (!input.visible) {
        const fallback = worksheets.items.find(
          (sheet) => sheet.name !== target.name && String(sheet.visibility) === "Visible",
        );
        if (fallback === undefined) {
          throw new ExcelAdapterInputError("Cannot hide the last visible worksheet in a workbook");
        }
        if (activeSheet.name === target.name) fallback.activate();
      }

      target.visibility = desired as Excel.SheetVisibility;
      await context.sync();
      const currentActive = worksheets.getActiveWorksheet();
      currentActive.load("name");
      await context.sync();

      return {
        workbook: workbook.name,
        sheet: target.name,
        sheetId: target.id,
        activeSheet: currentActive.name,
        previousVisibility,
        visibility: desired,
        changed: true,
      };
    });
  }
}

function requiredSheetName(value: unknown, path: string): string {
  if (typeof value !== "string" || value.trim().length === 0) {
    throw new ExcelAdapterInputError(`${path} must be a non-empty sheet name`);
  }
  return value.trim();
}

function localAddress(address: string): string {
  const separator = address.lastIndexOf("!");
  return separator < 0 ? address : address.slice(separator + 1);
}
