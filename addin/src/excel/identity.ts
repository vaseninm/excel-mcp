/**
 * The only workbook access this Add-in performs so far: the display name and
 * the active sheet name, both required to register a session.
 *
 * This reads no cell values, formulas or formatting, and changes nothing. The
 * relay stores these strings as display metadata only and never uses them to
 * locate or select a session.
 */
import type { WorkbookIdentity } from "../bridge/transport";

export async function officeWorkbookIdentity(): Promise<WorkbookIdentity> {
  return Excel.run(async (context) => {
    const workbook = context.workbook;
    workbook.load("name");
    const sheet = workbook.worksheets.getActiveWorksheet();
    sheet.load("name");
    await context.sync();
    return { name: workbook.name, activeSheet: sheet.name };
  });
}
