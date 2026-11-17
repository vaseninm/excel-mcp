// Taskpane entry point: pair with the local relay, then register this workbook
// as a session and hold the command stream open.
//
// Compact reads, sheet operations, and the recovery-gated
// set_range/restore_operation slice are available after pairing.
import "./taskpane.css";
import { Dispatcher } from "../bridge/dispatcher";
import { browserPairingStorage, type PairingCredential, PairingStore } from "../bridge/pairing";
import { RelayClient } from "../bridge/relay-client";
import { AddinTransport, type TransportStatus, type WorkbookIdentity } from "../bridge/transport";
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
import { PairingController, type PairingState, type PairingView } from "./pairing-controller";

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

  const insideExcel = typeof Excel !== "undefined" && typeof Excel.run === "function";
  const identity: () => Promise<WorkbookIdentity> = insideExcel
    ? officeWorkbookIdentity
    : async () => {
        throw new Error("Эта страница открыта вне Excel");
      };

  let transport: AddinTransport | null = null;

  const showRelay = (message: string, phase: string): void => {
    relayStatus.textContent = message;
    relayStatus.dataset.status = phase;
  };

  const connect = (credential: PairingCredential): void => {
    if (transport) return;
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
    const recoveryStore = new OfficeRecoveryStore();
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
        ? { execute_officejs: createOfficeJsScriptHandler() }
        : {}),
    };
    const started = new AddinTransport({
      client,
      dispatcher: new Dispatcher(handlers),
      identity,
      onStatus: (state) => {
        const suffix = state.retained > 0 ? ` Ожидают отправки: ${state.retained}.` : "";
        showRelay(transportMessages[state.phase] + suffix, state.phase);
      },
    });
    transport = started;
    void started.run();
  };

  const disconnect = (): void => {
    transport?.stop();
    transport = null;
    showRelay(transportMessages.stopped, "stopped");
  };

  const view: PairingView = {
    render(state: PairingState) {
      status.textContent = state.message;
      status.dataset.status = state.status;
      form.dataset.status = state.status;
    },
    clearInput() {
      input.value = "";
    },
  };

  const controller = new PairingController(new PairingStore(browserPairingStorage()), view);
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    controller.submit(input.value);
    const credential = controller.credential;
    if (credential) connect(credential);
  });
  forget.addEventListener("click", () => {
    controller.forget();
    disconnect();
  });

  controller.start();
  const restored = controller.credential;
  if (restored) connect(restored);
  else showRelay(transportMessages.idle, "idle");
}

// Office.onReady resolves inside Excel; the browser-only dev preview has no
// Office host, so the form is mounted either way.
if (typeof Office !== "undefined" && typeof Office.onReady === "function") {
  void Office.onReady().then(mount);
} else {
  mount();
}
