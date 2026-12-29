// Taskpane entry point: pair with the local relay, then register this workbook
// as a session and hold the command stream open.
//
// Compact reads, sheet operations, and the recovery-gated
// set_range/restore_operation slice are available after pairing.
import "./taskpane.css";
import { BootstrapClient, managedOrigin } from "../bridge/bootstrap-client";
import { DispatchExecutionLane, Dispatcher } from "../bridge/dispatcher";
import {
  ManagedCredentialStore,
  type RelayCredential,
  takeBootstrapLaunch,
} from "../bridge/managed-pairing";
import { browserPairingStorage, PairingStore } from "../bridge/pairing";
import { RelayClient } from "../bridge/relay-client";
import {
  AddinTransport,
  type TransportPhase,
  type TransportStatus,
  type WorkbookIdentity,
} from "../bridge/transport";
import {
  createCopyRangeIntegrationHandler,
  createDeleteRowsHandler,
  createModifyObjectHandler,
  createModifySheetHandler,
  createModifyStructureHandler,
  createReadHandlers,
  createRecalculateHandler,
  createRestoreOperationHandler,
  createSetDataValidationHandler,
  createSetRangeHandler,
} from "../excel/handlers";
import { officeWorkbookIdentity } from "../excel/identity";
import { createOfficeObjectAdapters } from "../excel/office-object-adapters";
import { OfficeWorkbookAdapter } from "../excel/office-workbook-adapter";
import { createOfficeJsScriptHandler } from "../excel/officejs-script";
import {
  HostVerifiedSetRangeRestorer,
  OfficeRecoveryStore,
  SetRangeRecoveryCoordinator,
} from "../excel/rollback";
import { OfficeSheetAdapter } from "../excel/sheets";
import { OfficeStructureAdapter } from "../excel/structure";
import { ActivityLog, type ActivityView } from "./activity";
import { connectionPresentation, repairHint } from "./connection-presentation";
import { ManagedPairingController } from "./managed-pairing-controller";
import { PairingController, type PairingState, type PairingView } from "./pairing-controller";
import { PaneUpdater, pageVersion } from "./pane-update";

// The inline head script already removed the fragment before Office.js. Take
// its one-shot opaque handoff now, before waiting for the Office host.
const launch =
  import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_SETUP_PROBE === "1"
    ? { state: "none" as const }
    : takeBootstrapLaunch(window.__excelLiveMcpTakeBootstrap);

function required<T extends Element>(id: string): T {
  const element = document.getElementById(id);
  if (!element) throw new Error(`Taskpane markup is missing #${id}`);
  return element as unknown as T;
}

const transportMessages: Record<TransportStatus["phase"], string> = {
  idle: "Ожидание подключения.",
  registering: "Регистрация книги…",
  connected: "Книга подключена.",
  reconnecting: "Соединение потеряно, повтор…",
  stopped: "Отключено.",
  failed: "Подключиться не удалось.",
};

function mount(): void {
  const form = required<HTMLFormElement>("pairing-form");
  const input = required<HTMLInputElement>("pairing-secret");
  const status = required<HTMLParagraphElement>("pairing-status");
  const relayStatus = required<HTMLParagraphElement>("relay-status");
  const forget = required<HTMLButtonElement>("pairing-forget");
  const managedActions = required<HTMLDivElement>("managed-actions");
  const managedRetry = required<HTMLButtonElement>("managed-retry");
  const managedProfile = required<HTMLDivElement>("managed-profile");
  const managedForget = required<HTMLButtonElement>("managed-forget");
  const bookOff = required<HTMLButtonElement>("book-disconnect");
  const forgetConfirm = required<HTMLDivElement>("managed-forget-confirm");
  const forgetYes = required<HTMLButtonElement>("managed-forget-yes");
  const forgetNo = required<HTMLButtonElement>("managed-forget-no");
  const activity = required<HTMLElement>("activity");
  const activityLabel = required<HTMLElement>("activity-label");
  const activityText = required<HTMLElement>("activity-text");
  const activityNote = required<HTMLElement>("activity-note");
  const activityDone = required<HTMLButtonElement>("activity-done");
  const copies = required<HTMLElement>("copies");
  const copiesText = required<HTMLElement>("copies-text");
  const copiesRemove = required<HTMLButtonElement>("copies-remove");
  const copiesConfirm = required<HTMLDivElement>("copies-confirm");
  const copiesYes = required<HTMLButtonElement>("copies-yes");
  const copiesNo = required<HTMLButtonElement>("copies-no");
  const advanced = required<HTMLDetailsElement>("advanced-pairing");
  const pane = required<HTMLElement>("connection-pane");
  const connectionTitle = required<HTMLHeadingElement>("connection-title");
  const connectionDescription = required<HTMLParagraphElement>("connection-description");
  const connectionCode = required<HTMLParagraphElement>("connection-code");
  const bookName = required<HTMLElement>("workbook-name");
  const hide = required<HTMLButtonElement>("pane-hide");
  const bug = required<HTMLButtonElement>("pane-bug");
  const help = required<HTMLElement>("pane-help");
  const logCopy = required<HTMLButtonElement>("pane-log-copy");
  const logText = required<HTMLTextAreaElement>("pane-log");
  // Phase names and times only: no workbook names, contents, keys or messages.
  const journal: string[] = [];
  const note = (event: string): void => {
    const line = `${new Date().toISOString()} ${event}`;
    if (journal.at(-1)?.endsWith(` ${event}`)) return;
    journal.push(line);
    if (journal.length > 128) journal.shift();
  };
  const showHelp = (open: boolean): void => {
    help.hidden = !open;
    bug.ariaExpanded = String(open);
    logCopy.textContent = "Скопировать журнал панели";
    logText.hidden = true;
  };
  bug.addEventListener("click", () => showHelp(help.hidden));
  help.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    showHelp(false);
    bug.focus();
  });
  logCopy.addEventListener("click", () => {
    const text = ["Excel MCP, журнал панели", ...journal].join("\n");
    const byHand = (): void => {
      logText.value = text;
      logText.hidden = false;
      logText.focus();
      logText.select();
      logCopy.textContent = "Выделено: нажмите ⌘C";
    };
    // Excel's web view may refuse the clipboard; the text is then selected.
    if (!navigator.clipboard) return byHand();
    navigator.clipboard.writeText(text).then(() => {
      logCopy.textContent = "Журнал скопирован";
    }, byHand);
  });
  // Only the manifest's shared runtime entry survives a hidden or closed pane.
  // An older manifest opens the plain entry, where closing ends the connection.
  const hideable =
    new URLSearchParams(window.location.search).get("pane") === "shared" &&
    typeof Office !== "undefined" &&
    Office.context.requirements.isSetSupported("SharedRuntime", "1.1");
  let workbookName = "";
  let transportPhase: TransportPhase = "idle";
  // This book alone was switched off here; the key shared by all books stays.
  let paused = false;
  const renderConnection = (): void => {
    const view = connectionPresentation(
      transportPhase,
      status.dataset.status ?? "",
      hideable,
      status.textContent ?? "",
      paused,
    );
    pane.dataset.connection = view.phase;
    connectionTitle.textContent = view.title;
    connectionDescription.textContent = view.description;
    const code = paused || status.dataset.status !== "waiting-for-approval" ? "" : panelCode;
    connectionCode.hidden = code === "";
    if (connectionCode.textContent !== code) connectionCode.textContent = code;
    // A lost connection does not change which workbook is open.
    bookName.textContent =
      view.phase === "connected" || ((paused || transportPhase === "reconnecting") && workbookName)
        ? workbookName || "Текущая книга"
        : "Ваша книга";
    bookName.title = bookName.textContent;
    note(
      `connection=${view.phase} transport=${transportPhase} pairing=${status.dataset.status ?? "none"}`,
    );
    const removed = status.dataset.status === "stopped";
    managedRetry.hidden =
      !paused && !removed && (view.phase === "connected" || !(retryUseful || replaceUseful));
    managedRetry.textContent =
      paused || removed
        ? "Подключить снова"
        : replaceUseful
          ? "Подключить заново"
          : "Проверить связь";
    bookOff.hidden =
      paused || mode !== "managed" || !["connected", "reconnecting"].includes(transportPhase);
  };
  let mode: "managed" | "manual" = "manual";
  let retryUseful = true;
  let replaceUseful = false;
  let panelCode = "";
  // The confirmation the assistant holds is valid for five minutes.
  let questionTimer: ReturnType<typeof setTimeout> | undefined;
  const activityLog = new ActivityLog(
    (view: ActivityView | null) => {
      clearTimeout(questionTimer);
      activity.hidden = view === null;
      if (!view) return;
      note(`attention=${view.kind}`);
      activityLabel.textContent = view.label;
      activityText.textContent = view.text;
      activityNote.textContent = view.note;
      activityDone.hidden = view.kind !== "doubt";
      if (view.kind === "question")
        questionTimer = setTimeout(() => activityLog.questionClosed(), 5 * 60_000);
    },
    () => void showCopies(),
  );
  activityDone.addEventListener("click", () => activityLog.checked());

  if (hideable) {
    hide.hidden = false;
    hide.addEventListener("click", () => {
      Office.addin.hide().catch(() => {
        hide.hidden = true;
        connectionDescription.textContent =
          "Excel не смог свернуть панель. Связь работает, оставьте панель открытой.";
      });
    });
  }

  // Undo keeps previous values inside the workbook file itself. Say so while
  // they are there, and let the person remove them before sharing the file.
  const recoveryStore = new OfficeRecoveryStore();
  const executionLane = new DispatchExecutionLane();
  const showCopies = async (): Promise<void> => {
    if (!insideExcel) return;
    let present: boolean;
    try {
      present = await executionLane.run(() => recoveryStore.hasCopies());
    } catch {
      return; // Unknown is not "none": keep what is shown.
    }
    if (!copiesConfirm.hidden) return; // The question stays as asked.
    if (present) {
      copiesText.textContent =
        "Чтобы отменить изменения ячеек, попросите помощника вернуть как было, пока книга открыта. Для этого прежние значения хранятся в книге на скрытом листе. Если отправите файл, они уйдут вместе с ним.";
      copiesRemove.hidden = false;
      copies.hidden = false;
    } else if (!copiesRemove.hidden) copies.hidden = true;
  };
  copiesRemove.addEventListener("click", () => {
    copiesRemove.hidden = true;
    copiesConfirm.hidden = false;
    copiesNo.focus();
  });
  copiesNo.addEventListener("click", () => {
    copiesRemove.hidden = false;
    copiesConfirm.hidden = true;
    copiesRemove.focus();
  });
  copiesYes.addEventListener("click", () => {
    copiesConfirm.hidden = true;
    copiesText.textContent = "Удаляем прежние значения…";
    // The same lane as commands: never while the assistant changes the book.
    void executionLane
      .run(() => recoveryStore.purge())
      .then(
        () => {
          copiesRemove.hidden = true;
          copiesText.textContent =
            "Прежние значения удалены. Сохраните книгу, чтобы они исчезли и из файла.";
        },
        () => {
          copiesText.textContent =
            "Excel не дал удалить прежние значения. Если структура книги защищена, снимите защиту и попробуйте снова.";
          copiesRemove.hidden = false;
        },
      );
  });

  const insideExcel = typeof Excel !== "undefined" && typeof Excel.run === "function";
  const identity: () => Promise<WorkbookIdentity> = insideExcel
    ? async () => {
        const value = await officeWorkbookIdentity();
        workbookName = value.name;
        return value;
      }
    : async () => {
        throw new Error("Эта страница открыта вне Excel");
      };

  let transport: AddinTransport | null = null;
  let transportGeneration = 0;
  let connectedCredential: RelayCredential | null = null;
  let managed: ManagedPairingController | null = null;
  const updater = insideExcel
    ? new PaneUpdater({
        loaded: pageVersion(document),
        served: async () => {
          const response = await fetch(window.location.pathname, {
            cache: "no-store",
            credentials: "omit",
            redirect: "error",
          });
          if (!response.ok) throw new Error("The current pane is unavailable");
          return pageVersion(new DOMParser().parseFromString(await response.text(), "text/html"));
        },
        // A reload would connect a book the person switched off.
        idle: () => !paused && (transport?.isIdle ?? false),
        reload: () => window.location.reload(),
        storage: () => window.sessionStorage,
      })
    : null;

  const showRelay = (message: string, phase: TransportPhase): void => {
    relayStatus.textContent = message;
    relayStatus.dataset.status = phase;
    transportPhase = phase;
    renderConnection();
  };

  const onTransportStatus =
    (generation: number) =>
    (state: TransportStatus): void => {
      if (generation !== transportGeneration) return;
      const suffix = state.retained > 0 ? ` Ожидают отправки: ${state.retained}.` : "";
      const connected = state.phase === "connected" && transportPhase !== "connected";
      const repeated = transportPhase === "reconnecting"; // Say it once per outage.
      showRelay(transportMessages[state.phase] + suffix, state.phase);
      if (connected) void updater?.check();
      // Keep the existing transport's no-replay/result retention behavior.
      // A separate scoped status check stops it only on definitive denial.
      if (state.phase === "reconnecting" && mode === "managed") void managed?.start(repeated);
    };

  const connect = (credential: RelayCredential): void => {
    if (transport && connectedCredential) {
      const previous = new Headers();
      connectedCredential.authorize(previous);
      const next = new Headers();
      credential.authorize(next);
      if (previous.get("Authorization") === next.get("Authorization") && transport.isRunning)
        return;
    }
    if (!insideExcel) {
      showRelay("Браузерный просмотр не подключается к книге.", "idle");
      return;
    }
    let client: RelayClient;
    try {
      // The taskpane is served by the relay itself, so its own origin is the
      // relay origin. A plain-HTTP dev preview is rejected here by design.
      client = new RelayClient({ origin: window.location.origin, credential });
    } catch {
      showRelay("Панель должна открываться с HTTPS-адреса локального сервера.", "failed");
      return;
    }
    const adapter = new OfficeWorkbookAdapter();
    const sheetAdapter = new OfficeSheetAdapter();
    const structureAdapter = new OfficeStructureAdapter();
    const objectAdapters = createOfficeObjectAdapters();
    const recovery = new SetRangeRecoveryCoordinator({ store: recoveryStore, client });
    const restorer = new HostVerifiedSetRangeRestorer({ store: recoveryStore, client });
    const handlers = {
      ...createReadHandlers(adapter, client),
      delete_rows: createDeleteRowsHandler(structureAdapter),
      modify_object: createModifyObjectHandler(objectAdapters),
      modify_sheet: createModifySheetHandler(sheetAdapter),
      modify_structure: createModifyStructureHandler(structureAdapter),
      recalculate: createRecalculateHandler(adapter),
      set_data_validation: createSetDataValidationHandler(objectAdapters.data_validation),
      set_range: createSetRangeHandler(adapter, recovery),
      restore_operation: createRestoreOperationHandler(restorer),
      ...(import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_COPY_RANGE === "1"
        ? { copy_range: createCopyRangeIntegrationHandler(adapter) }
        : {}),
      ...(import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS === "1"
        ? {
            execute_officejs: createOfficeJsScriptHandler(
              import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS_SYNC_PROBE === "1"
                ? async (code) => {
                    const { executeOfficeJsSyncIntegrationProbe } = await import(
                      "./officejs-sync-integration-probe"
                    );
                    return executeOfficeJsSyncIntegrationProbe(code);
                  }
                : undefined,
            ),
          }
        : {}),
    };
    const dispatcher = new Dispatcher(handlers, executionLane, activityLog);
    connectedCredential = credential;
    const generation = ++transportGeneration;
    if (transport) {
      const existing = transport;
      void (async () => {
        await existing.stop();
        if (generation !== transportGeneration || transport !== existing) return;
        existing.updateConnection(client, dispatcher, onTransportStatus(generation));
        void existing.run();
      })();
      return;
    }
    const started = new AddinTransport({
      client,
      dispatcher,
      identity,
      onStatus: onTransportStatus(generation),
    });
    transport = started;
    void started.run();
  };

  const disconnect = (): void => {
    transportGeneration += 1;
    void transport?.stop();
    connectedCredential = null;
    showRelay(transportMessages.stopped, "stopped");
  };

  void showCopies();

  const view: PairingView = {
    render(state: PairingState) {
      status.textContent = state.message;
      status.dataset.status = state.status;
      form.dataset.status = state.status;
      renderConnection();
    },
    clearInput() {
      input.value = "";
    },
  };

  const legacyStore = new PairingStore(browserPairingStorage());
  const controller = new PairingController(legacyStore, view);
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const submitted = input.value.trim();
    controller.submit(input.value);
    const credential = controller.credential;
    if (credential?.matches(submitted)) {
      managed?.stop();
      mode = "manual";
      paused = false;
      managedActions.hidden = true;
      managedProfile.hidden = true;
      connect(credential);
    }
  });
  forget.addEventListener("click", () => {
    controller.forget();
    disconnect();
  });

  const store = new ManagedCredentialStore(() => window.localStorage);
  let useManaged = launch.state !== "none";
  if (!useManaged && managedOrigin(window.location.origin)) {
    try {
      useManaged =
        store.active() !== null || store.pending() !== null || legacyStore.load() === null;
    } catch {
      useManaged = true;
    } // No automatic fallback to an owner key.
  }
  if (useManaged) {
    mode = "managed";
    managedActions.hidden = false;
    managedProfile.hidden = false;
    if (!insideExcel) {
      status.textContent = "Браузерный просмотр не выполняет настройку профиля Excel.";
      status.dataset.status = "preview";
      managedRetry.disabled = true;
      managedForget.disabled = true;
      showRelay("Браузерный просмотр не подключается к книге.", "idle");
      return;
    }
    try {
      managed = new ManagedPairingController({
        launch,
        store,
        client: new BootstrapClient(window.location.origin),
        crypto: window.crypto,
        onState(state) {
          status.textContent = state.message;
          status.dataset.status = state.phase;
          status.dataset.persistent = String(state.persistent);
          retryUseful = managed?.canRetry(state) ?? true;
          replaceUseful = managed?.canReplaceKey(state) ?? false;
          panelCode = state.code ?? "";
          renderConnection();
          if (["repair-required", "stopped", "waiting-for-approval"].includes(state.phase))
            disconnect();
        },
        onReady(credential) {
          if (!paused) connect(credential);
        },
      });
      managedRetry.addEventListener("click", () => {
        if (paused) {
          paused = false;
          renderConnection();
          void managed?.start();
        } else if (status.dataset.status === "stopped") {
          managedProfile.hidden = false;
          managedForget.hidden = false;
          void managed?.resume();
        } else if (replaceUseful) void managed?.replaceKey();
        else void managed?.start();
      });
      bookOff.addEventListener("click", () => {
        paused = true;
        disconnect();
        managedRetry.focus();
      });
      managedForget.addEventListener("click", () => {
        managedForget.hidden = true;
        forgetConfirm.hidden = false;
        forgetNo.focus(); // Also scrolls the whole question into view.
      });
      forgetNo.addEventListener("click", () => {
        managedForget.hidden = false;
        forgetConfirm.hidden = true;
      });
      forgetYes.addEventListener("click", () => {
        paused = false;
        forgetConfirm.hidden = true;
        showHelp(false);
        managedProfile.hidden = true;
        managed?.forget();
        retryUseful = false;
        replaceUseful = false;
        disconnect();
      });
      void managed.start();
    } catch {
      status.textContent = `Панель открыта с неподходящего адреса. ${repairHint}`;
      retryUseful = false;
      status.dataset.status = "repair-required";
      status.dataset.persistent = "false";
      showRelay(transportMessages.stopped, "stopped");
    }
  } else {
    showHelp(true);
    advanced.open = true;
    controller.start();
    const restored = controller.credential;
    if (restored) connect(restored);
    else showRelay(transportMessages.idle, "idle");
  }
  window.addEventListener(
    "pagehide",
    () => {
      updater?.stop();
      managed?.stop();
      transport?.stop();
    },
    { once: true },
  );
}

// Office.onReady resolves inside Excel; the browser-only dev preview has no
// Office host, so the form is mounted either way.
if (import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_SETUP_PROBE === "1") {
  // Diagnostic mode must never mount the pairing form or workbook transport.
  void import("./setup-integration-probe").then(({ mountSetupIntegrationProbe }) => {
    mountSetupIntegrationProbe();
  });
} else if (typeof Office !== "undefined" && typeof Office.onReady === "function") {
  void Office.onReady().then(mount);
} else {
  mount();
}
