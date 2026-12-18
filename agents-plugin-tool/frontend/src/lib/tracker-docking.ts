import type { DockAdapter, DockHandle, DockHost, DockSpec, GlobalDocking } from "./global-docking-contract.ts";

// The classic renderer lives for the document. Its sheet and the drawer
// clip already exist before a store or a persisted card becomes available.
export interface TrackerRenderer extends DockHandle {
  readonly clip: HTMLElement;
  attach(mode: DockHost["mode"], store?: string): void;
  select(store: string): void;
  focus(): void;
  shown(): void;
  hidden(): void;
  resume(): () => void;
  closing(): boolean | Promise<boolean>;
  unmount(): void;
}

declare global {
  interface Window {
    installTrackerDocking?: typeof installTrackerDocking;
  }
}

function tracker(store_id: string): DockSpec {
  // The picker labels targets by identity. The gallery derives the current
  // title from data, so a store change cannot strand a stale saved title.
  return { kind: "tracker", data: { store_id } };
}

function moveSheet(root: HTMLElement, body: HTMLElement): void {
  if (root.parentNode === body) return;
  if (body.moveBefore && body.isConnected && root.isConnected) body.moveBefore(root, null);
  else body.appendChild(root);
}

export function installTrackerDocking(cards: GlobalDocking, renderer: TrackerRenderer) {
  const releases = new Map<string, () => void>();
  const adapter: DockAdapter<TrackerRenderer> = {
    icon: "list",
    drawer() {
      // The clip belongs to the permanent header, including after a rollback.
      return { mode: "drawer", body: renderer.clip, release() {} };
    },
    mount(host, target) {
      if (target.kind !== "tracker") throw new Error("Invalid Tracker target");
      moveSheet(renderer.root, host.body);
      try {
        renderer.attach(host.mode, target.data.store_id);
        return renderer;
      } catch (error) {
        moveSheet(renderer.root, renderer.clip);
        renderer.unmount();
        throw error;
      }
    },
    detach(handle, source) {
      return handle.root.parentNode === source.body ? handle : false;
    },
    attach(handle, host) {
      moveSheet(handle.root, host.body);
      handle.attach(host.mode);
    },
    selectStore(handle, store) { handle.select(store); },
    focus(handle) { handle.focus(); },
    shown(handle) { handle.shown(); },
    hidden(handle) { handle.hidden(); },
    resume(handle) { return handle.resume(); },
    closing(handle) { return handle.closing(); },
    unmount(handle) {
      moveSheet(handle.root, handle.clip);
      handle.unmount();
    },
  };

  let registered = false;
  return {
    // Call only at bootstrap and semantic registry changes. Registration
    // synchronously reconciles and may mount an already persisted card.
    sync(stores: readonly string[]) {
      if (!registered && stores.length) registered = cards.registerGlobalKind("tracker", adapter);
      if (!registered) return;
      const available = new Set(stores);
      for (const [id, release] of releases) {
        if (available.has(id)) continue;
        releases.delete(id);
        release();
      }
      for (const id of available) {
        if (releases.has(id)) continue;
        const release = cards.registerGlobalTarget(tracker(id));
        if (release) releases.set(id, release);
      }
    },
    open: (id: string) => cards.focusOrCreateGlobal(tracker(id), "drawer"),
    dock: (id: string) => cards.dockGlobal(tracker(id)),
    float: (id: string) => cards.floatGlobal(tracker(id)),
    close: (id: string) => cards.removeGlobalPanel(tracker(id)),
  };
}
