/** Encode a rectangular cell matrix as RFC 4180-style CSV. */
export function encodeCsv(values: readonly (readonly unknown[])[]): string {
  if (!Array.isArray(values) || values.length === 0) {
    throw new TypeError("CSV values must be a non-empty rectangular matrix");
  }

  const columnCount = values[0]?.length;
  if (columnCount === undefined || columnCount === 0) {
    throw new TypeError("CSV values must be a non-empty rectangular matrix");
  }

  return values
    .map((row, rowIndex) => {
      if (!Array.isArray(row) || row.length !== columnCount) {
        throw new TypeError(`CSV values row ${rowIndex} is not rectangular`);
      }
      return row.map(encodeCell).join(",");
    })
    .join("\r\n");
}

function encodeCell(value: unknown): string {
  if (value === null || value === undefined) {
    return "";
  }

  let text: string;
  if (typeof value === "string") {
    text = value;
  } else if (typeof value === "boolean") {
    text = JSON.stringify(value);
  } else if (typeof value === "number") {
    if (!Number.isFinite(value)) {
      throw new TypeError("CSV values cannot contain non-finite numbers");
    }
    text = JSON.stringify(value);
  } else {
    throw new TypeError(
      "CSV values can only contain strings, booleans, finite numbers, null, or undefined",
    );
  }

  return /[",\r\n]/u.test(text) ? `"${text.replaceAll('"', '""')}"` : text;
}
