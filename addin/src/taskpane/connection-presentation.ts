import type { TransportPhase } from "../bridge/transport";

export interface ConnectionPresentation {
  readonly phase: "waiting" | "connecting" | "connected" | "attention";
  readonly title: string;
  readonly description: string;
}

export const repairHint =
  "Откройте приложение Excel MCP на компьютере и нажмите «Починить подключение».";

/** Pairing authorizes a profile; only transport ready proves workbook access. */
export function connectionPresentation(
  transport: TransportPhase,
  pairing: string,
  hideable = false,
  pairingMessage = "",
  paused = false,
): ConnectionPresentation {
  if (pairing === "preview") {
    return {
      phase: "waiting",
      title: "Откройте панель в Excel",
      description: "Эта страница подключает книгу, когда открыта как надстройка Excel MCP.",
    };
  }
  if (pairing === "stopped") {
    return {
      phase: "attention",
      title: "Excel MCP отключён",
      description: pairingMessage || repairHint,
    };
  }
  if (paused) {
    return {
      phase: "waiting",
      title: "Книга отключена",
      description:
        "Помощники её больше не видят. Остальные книги работают как раньше. Эта подключится снова, когда вы нажмёте кнопку или заново откроете книгу и панель.",
    };
  }
  if (pairing === "waiting-for-approval") {
    return {
      phase: "waiting",
      title: "Подтвердите подключение",
      description: pairingMessage,
    };
  }
  if (pairing === "repair-required" || pairing === "error" || transport === "failed") {
    return {
      phase: "attention",
      title: "Нет подключения",
      // The reason and the next step belong here, not in a collapsed section.
      description: (transport !== "failed" && pairingMessage) || repairHint,
    };
  }
  if (transport === "connected") {
    return {
      phase: "connected",
      title: "Эта книга на связи",
      description: hideable
        ? "Панель можно свернуть или закрыть, связь останется. Вернуть её: кнопка «Excel MCP» на вкладке «Главная»."
        : "Подключение к книге готово. Оставьте эту панель открытой.",
    };
  }
  if (
    transport === "registering" ||
    transport === "reconnecting" ||
    ["checking", "enrolling", "waiting-for-relay"].includes(pairing)
  ) {
    return {
      phase: "connecting",
      title: transport === "reconnecting" ? "Возвращаем связь" : "Подключаем книгу",
      description:
        transport === "reconnecting" || pairing === "waiting-for-relay"
          ? "Служба Excel MCP пока не отвечает. Панель проверяет связь сама. Если это длится больше минуты, откройте приложение Excel MCP."
          : "Обычно это занимает несколько секунд. Ничего нажимать не нужно.",
    };
  }
  return {
    phase: "waiting",
    title: "Подключим книгу",
    description: "Оставьте панель открытой и продолжите в приложении Excel MCP.",
  };
}
