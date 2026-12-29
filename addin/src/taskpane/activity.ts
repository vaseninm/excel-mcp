/**
 * What the assistant needs from the person in this workbook, in plain language.
 *
 * Finished changes are visible in the workbook itself, so the pane names a place
 * only when somebody has to answer or look there. Cell values, formulas and
 * restore tokens are never copied here.
 */
import type { DispatchObserver, ObservedCommand } from "../bridge/dispatcher";

export interface ActivityView {
  readonly kind: "question" | "doubt";
  readonly label: string;
  readonly text: string;
  readonly note: string;
}

const wants: Record<string, string> = {
  set_range: "изменить ячейки",
  delete_rows: "удалить строки",
  set_data_validation: "настроить выпадающий список",
};

function wish(command: ObservedCommand): string {
  if (command.tool === "modify_sheet" && command.args.action === "delete") return "удалить лист";
  return wants[command.tool] ?? "изменить книгу";
}

function place(command: ObservedCommand): string {
  const { args } = command;
  const text = (value: unknown): string => (typeof value === "string" ? value : "");
  if (command.tool === "modify_sheet") return text(args.name) && `«${text(args.name)}»`;
  const parts: string[] = [];
  if (text(args.sheet)) parts.push(`«${text(args.sheet)}»`);
  if (text(args.range)) parts.push(text(args.range));
  if (command.tool === "delete_rows" && typeof args.row === "number") {
    const last = args.row + (typeof args.count === "number" ? args.count : 1) - 1;
    parts.push(last > args.row ? `строки ${args.row}–${last}` : `строка ${args.row}`);
  }
  return parts.join(", ");
}

function record(value: unknown): Record<string, unknown> {
  return typeof value === "object" && value !== null ? (value as Record<string, unknown>) : {};
}

export class ActivityLog implements DispatchObserver {
  readonly #render: (view: ActivityView | null) => void;
  readonly #settled: () => void;
  #question: ActivityView | null = null;
  /** Stays until the person says it was checked: later work does not prove it. */
  #doubt: ActivityView | null = null;

  constructor(render: (view: ActivityView | null) => void, settled: () => void = () => {}) {
    this.#render = render;
    this.#settled = settled;
  }

  /** The assistant went on, so its question was answered in the chat. */
  started(_command: ObservedCommand): void {
    this.questionClosed();
  }

  questionClosed(): void {
    if (!this.#question) return;
    this.#question = null;
    this.#render(this.#doubt);
  }

  checked(): void {
    this.#doubt = null;
    this.#render(this.#question);
  }

  settled(command: ObservedCommand, envelope: Record<string, unknown>): void {
    const where = place(command);
    if (envelope.ok === true && record(envelope.result).requires_confirmation === true) {
      this.#question = {
        kind: "question",
        label: "Помощник просит подтвердить",
        text: `Хочет ${wish(command)}${where ? `: ${where}` : ""}`,
        note: "Книга пока не изменена. Ответьте помощнику в его чате: да или нет.",
      };
    } else if (envelope.mutation_outcome === "unknown") {
      this.#doubt = {
        kind: "doubt",
        label: "Проверьте книгу",
        text: where || "Последнее изменение",
        note: "Excel не подтвердил, что изменение записалось. Проверьте это место, прежде чем просить помощника повторить.",
      };
    }
    const view = this.#question ?? this.#doubt;
    if (view) this.#render(view);
    this.#settled();
  }
}
