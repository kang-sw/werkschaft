// The dashboard document owns live views. Only DockSpec.data crosses the
// existing custom panel data boundary. Panel ids identify persisted shells.
export type DockKind = "ext-chat" | "ext-mail" | "tracker" | "tasks";
export type DockSpec = { title?: string } & (
  | { kind: "ext-chat" | "ext-mail"; data: { drawer_id: string } & Record<string, unknown> }
  | { kind: "tasks"; data: { host_id: "local" } }
  | { kind: "tracker"; data: { store_id: string } & Record<string, unknown> }
);
export type DockPanel = DockSpec & { id: string };
export type DockHost =
  | { mode: "global"; body: HTMLElement; panel: DockPanel }
  | { mode: "drawer"; body: HTMLElement; release(): void };

// A single controller and root travel together, including during rollback.
// The adapter owns the contents and subview anchors. It starts suspended.
export interface DockHandle {
  readonly root: HTMLElement;
}

// One action a docked view adds to its card's own menu. The gallery lists these
// above its own items. `act` names the item in the DOM: keep it unique within
// the menu and apart from the gallery's "promote", "demote" and "remove".
export interface DockMenuItem {
  act: string;
  label: string;
  cls?: string;
  // Runs only after press-and-hold. Without the page's hold helper it stays disabled.
  hold?: boolean;
  // Present on one of several choices. True marks the current one.
  checked?: boolean;
  run(): void;
}

export interface DockAdapter<H extends DockHandle> {
  icon?: string;
  // A localized singleton label need not become a saved title.
  pickerLabel?: string;
  // Read each time the card menu opens or its button is refreshed, and only
  // while the handle is docked. Must be cheap and free of side effects.
  menu?(handle: H): readonly DockMenuItem[];
  drawer(target: DockSpec): Extract<DockHost, { mode: "drawer" }> | null;
  mount(host: DockHost, target: DockSpec): H;
  focus(handle: H): void;
  // Synchronous. A false detach cancels before moving. Attach moves the same
  // root, including when called with the source again to roll back.
  detach(handle: H, source: DockHost): H | false;
  attach(handle: H, destination: DockHost): void;
  // Required for Tracker. Save the old store view and restore the selected one.
  selectStore?(handle: H, storeID: string): void;
  shown(handle: H): void;
  hidden(handle: H): void;
  // Resume renderer-local work and return its complete suspension callback.
  // Shared semantic ingestion stays outside this lease.
  resume(handle: H): () => void;
  closing?(handle: H): boolean | Promise<boolean>;
  unmount(handle: H): void;
}

// WsCards additions. False means unavailable, refused, cancelled or failed.
// Register each available target once and release it when it goes away.
export interface GlobalDocking {
  registerGlobalKind<H extends DockHandle>(kind: DockKind, adapter: DockAdapter<H>): boolean;
  registerGlobalTarget(spec: DockSpec): (() => void) | false;
  // Initial mode only affects a new owner. Repeated launches focus the owner.
  focusOrCreateGlobal(spec: DockSpec, initial?: DockHost["mode"]): Promise<boolean>;
  createGlobalPanel(spec: DockSpec): Promise<boolean>;
  dockGlobal(spec: DockSpec): Promise<boolean>;
  floatGlobal(spec: DockSpec): Promise<boolean>;
  removeGlobalPanel(target: DockSpec | string): Promise<boolean>;
  // Call when menu() starts or stops returning items for a docked target.
  // Moves refresh on their own. A page without this member never reads menu(),
  // so its adapters have to keep their own menu.
  refreshGlobalMenu?(spec: DockSpec): void;
}
