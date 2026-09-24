/**
 * Taskpane pairing state, kept free of DOM access so it can be exercised
 * directly. `main.ts` binds this controller to the real form.
 */
import { isValidPairingSecret, type PairingCredential, type PairingStore } from "../bridge/pairing";

export type PairingStatus = "unpaired" | "paired" | "error";

export interface PairingState {
  readonly status: PairingStatus;
  readonly message: string;
  /** True while the secret survives only until this taskpane closes. */
  readonly ephemeral: boolean;
}

export interface PairingView {
  render(state: PairingState): void;
  /** Removes the typed secret from the input so it does not linger in the DOM. */
  clearInput(): void;
}

const messages = {
  unpaired: "Не подключено. Введите pairing secret из команды `pairing show`.",
  restored: "Secret сохранён в этом профиле Excel.",
  accepted: "Secret принят.",
  ephemeral: "Secret принят, но это хранилище недоступно — он будет забыт при закрытии панели.",
  forgotten: "Secret удалён из этого профиля Excel.",
  invalid: "Неверный формат. Ожидается pair-v1. и 43 символа base64url.",
} as const;

export class PairingController {
  readonly #store: PairingStore;
  readonly #view: PairingView;
  #credential: PairingCredential | null = null;

  constructor(store: PairingStore, view: PairingView) {
    this.#store = store;
    this.#view = view;
  }

  /** The accepted credential, or null while the taskpane is unpaired. */
  get credential(): PairingCredential | null {
    return this.#credential;
  }

  /** Restores a previously stored credential without contacting the relay. */
  start(): void {
    this.#credential = this.#store.load();
    this.#view.render(
      this.#credential
        ? { status: "paired", message: messages.restored, ephemeral: false }
        : { status: "unpaired", message: messages.unpaired, ephemeral: !this.#store.persistent },
    );
  }

  submit(raw: string): void {
    // A mistyped secret is ordinary user input, not an exceptional condition,
    // so it is checked rather than caught: `instanceof` would also be unsound
    // across separately bundled copies of the pairing module.
    const secret = raw.trim();
    if (!isValidPairingSecret(secret)) {
      // The rejected input is never rendered back into the page.
      this.#view.clearInput();
      this.#view.render({ status: "error", message: messages.invalid, ephemeral: false });
      return;
    }
    this.#credential = this.#store.save(secret);
    this.#view.clearInput();
    this.#view.render({
      status: "paired",
      message: this.#store.persistent ? messages.accepted : messages.ephemeral,
      ephemeral: !this.#store.persistent,
    });
  }

  forget(): void {
    this.#store.clear();
    this.#credential = null;
    this.#view.clearInput();
    this.#view.render({ status: "unpaired", message: messages.forgotten, ephemeral: false });
  }
}

export const pairingMessages = messages;
