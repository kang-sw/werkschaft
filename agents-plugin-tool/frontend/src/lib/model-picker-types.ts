// Adapters own catalogs and submitted values. In particular, the same id can
// occur under several providers, with a different form value for each.
export interface ModelChoice {
  harness: string;
  provider?: string;
  id: string;
  label?: string;
  /** Exact adapter value. Defaults to id, including the empty default row. */
  value?: string;
  thinking?: boolean;
  available?: boolean;
  isDefault?: boolean;
}

export interface ModelPickerOptions {
  label: string;
  tr: (key: string) => string;
  choices: () => readonly ModelChoice[];
  /** Selection only. Typing into an editable trigger remains native input. */
  onPick: (value: string, choice: ModelChoice) => void;
  minWidth?: number;
  /** Editable controls can supply their wrapper and a show-all button. */
  anchor?: HTMLElement;
  toggle?: HTMLButtonElement;
  onOpen?: (popup: HTMLElement) => void;
  onClose?: (popup: HTMLElement) => void;
}

export interface ModelPicker {
  open(showAll?: boolean): void;
  close(restoreFocus?: boolean): boolean;
  /** Read the trigger's current value, disabled state and latest choices. */
  refresh(): void;
  dispose(): void;
}

export interface ModelPickerAPI {
  /** Buttons select immediately. Inputs retain custom text until an explicit pick.
   * A pick sets trigger.value before onPick. Adapters own change notification. */
  attach(trigger: HTMLButtonElement | HTMLInputElement, options: ModelPickerOptions): ModelPicker;
  /** True for a target inside a popup whose trigger belongs to owner. */
  owns(owner: HTMLElement, target: EventTarget | null): boolean;
}

declare global {
  interface Window {
    /** Source builds can omit the generated classic script. */
    WsModelPicker?: ModelPickerAPI;
  }
}
