export type CursorKind = "range" | "find";

export class CursorExpiredError extends Error {
  readonly cursorExpired = true;

  constructor(message = "Cursor state expired or is no longer available") {
    super(message);
    this.name = "CursorExpiredError";
  }
}

export class CursorInvalidError extends Error {
  readonly cursorInvalid = true;

  constructor(message = "Cursor is invalid for this operation") {
    super(message);
    this.name = "CursorInvalidError";
  }
}

export function isCursorExpired(error: unknown): boolean {
  return (
    typeof error === "object" &&
    error !== null &&
    (error as { cursorExpired?: unknown }).cursorExpired === true
  );
}

export function isCursorInvalid(error: unknown): boolean {
  return (
    typeof error === "object" &&
    error !== null &&
    (error as { cursorInvalid?: unknown }).cursorInvalid === true
  );
}
