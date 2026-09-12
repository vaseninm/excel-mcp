// Taskpane entry point. It wires the pairing form to the credential store and
// nothing else: registering a workbook session and opening the relay stream
// belong to the Add-in transport tasks and stay unimplemented here.
import "./taskpane.css";
import { browserPairingStorage, PairingStore } from "../bridge/pairing";
import { PairingController, type PairingState, type PairingView } from "./pairing-controller";

function required<T extends Element>(id: string): T {
  const element = document.getElementById(id);
  if (!element) throw new Error(`Taskpane markup is missing #${id}`);
  return element as unknown as T;
}

function mount(): void {
  const form = required<HTMLFormElement>("pairing-form");
  const input = required<HTMLInputElement>("pairing-secret");
  const status = required<HTMLParagraphElement>("pairing-status");
  const forget = required<HTMLButtonElement>("pairing-forget");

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
  });
  forget.addEventListener("click", () => {
    controller.forget();
  });
  controller.start();
}

// Office.onReady resolves inside Excel; the browser-only dev preview has no
// Office host, so the form is mounted either way.
if (typeof Office !== "undefined" && typeof Office.onReady === "function") {
  void Office.onReady().then(mount);
} else {
  mount();
}
