import type { DockAdapter, DockHandle, DockHost, DockKind, DockPanel, DockSpec } from "./global-docking-contract.ts";
import { DockLifecycle } from "./global-docking-lifecycle.ts";

// The gallery owns the catalog and the keyed page shells, including shells
// for unrelated kinds. Only validated custom records reach adapters.
export type Panel = { id: string; kind: string; title?: string; data?: unknown; source_workspace?: string };
export type Snapshot = { rev: number; panels: Panel[]; panel?: Panel; ok?: boolean; writable?: boolean };
export type Mutation =
  | { action: "add"; id?: string; source_workspace?: string; kind: DockKind; title?: string; data: DockSpec["data"] }
  | { action: "update"; id: string; data: DockSpec["data"] }
  | { action: "remove"; id: string };

export interface GlobalDockingBridge {
  rev(): number;
  panels(): readonly Panel[];
  body(id: string): HTMLElement | null;
  placeholder(id: string): void;
  // Synchronously reconcile shells and call controller.reconcile().
  apply(snapshot: Snapshot): void;
  // Return the complete server reply without applying it. HTTP errors
  // carry a numeric status so a refusal is distinct from a lost reply.
  post(payload: Mutation): Promise<Snapshot>;
  // Read without sharing an older in-flight fetch or applying the result.
  read(): Promise<Snapshot>;
  dismiss(id: string): void;
  show(id: string): boolean;
  ready(): Promise<boolean>;
  allowed(): boolean;
  writable(): boolean;
  active(): string | null;
  epoch(): number;
  // The card's extension items may have changed. `moved` means the view came,
  // left or was put back, so a menu open on this card is stale.
  menuChanged?(id: string, moved: boolean): void;
}

export interface Picker {
  register(def: {
    id: string; kind: DockKind; icon?: string; label: string; global: true; globalOnly: true;
    ready(): boolean;
    launch(ctx: { done(err: null, ok: boolean): void }): Promise<void>;
  }): unknown;
  unregister(id: string): void;
}

export type Adapter = DockAdapter<DockHandle>;
export type Live = {
  adapter: Adapter; handle: DockHandle; life: DockLifecycle; host: DockHost; spec: DockSpec;
  restoreDrawer?: () => void;
  cancelCompositionWait?: () => void;
  pendingDock?: string;
  rollbackFloat?: () => void;
  closing?: boolean;
  missing?: { checked: boolean };
  uncertain?: { baseline: number; undo: Mutation; target: string };
};
export type Mode = DockHost["mode"];
export type Target = { spec: DockSpec; unregister(): void };
export type Request = { current(): boolean; canFocus(): boolean };

export function handles(kind: string): kind is DockKind {
  return kind === "ext-chat" || kind === "ext-mail" || kind === "tracker" || kind === "tasks";
}

export function valid(spec: { kind: string; data?: unknown }): spec is DockSpec {
  if (!spec || !handles(spec.kind) || !spec.data || typeof spec.data !== "object" || Array.isArray(spec.data)) return false;
  if (spec.kind === "tasks") {
    return Object.hasOwn(spec.data, "host_id") && (spec.data as Record<string, unknown>).host_id === "local";
  }
  const field = spec.kind === "tracker" ? "store_id" : "drawer_id";
  const id = (spec.data as Record<string, unknown>)[field];
  return Object.hasOwn(spec.data, field) && typeof id === "string" && !!id.trim();
}

export function identity(spec: DockSpec): string {
  if (spec.kind === "tasks") return spec.data.host_id;
  return spec.kind === "tracker" ? spec.data.store_id : spec.data.drawer_id;
}

export function pair(spec: DockSpec): string {
  return spec.kind + ":" + identity(spec);
}

// A store switch changes Tracker's canonical pair, but never allocates
// a second controller, even when the two requests name different hosts.
export function slot(spec: DockSpec): string {
  return spec.kind === "tracker" ? spec.kind : pair(spec);
}

// A dropped POST response may leave only the SSE snapshot. A caller-supplied
// id lets rollback distinguish this add from another window's matching card.
export function newPanelId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(12));
  return "gp-" + Array.from(bytes, byte => byte.toString(16).padStart(2, "0")).join("");
}

export function pickerId(spec: DockSpec): string {
  const id = identity(spec);
  let key = "dock-" + spec.kind + "-";
  for (let i = 0; i < id.length; i++) key += id.charCodeAt(i).toString(16).padStart(4, "0");
  return key;
}

export function cleanup(run: () => void): void {
  try { run(); } catch (error) { console.error("Global docking cleanup failed", error); }
}

export function release(host: DockHost): void {
  if (host.mode === "drawer") cleanup(() => host.release());
}

// Capture boundary nodes directly. A live Range follows removal of its root
// and can collapse into the old parent when moveBefore isn't available.
export function captureFocus(root: HTMLElement): (() => void) | undefined {
  const doc = root.ownerDocument;
  const active = doc.activeElement as HTMLElement | null;
  const inside = active && root.contains(active);
  const input = inside && "selectionStart" in active ? active as HTMLInputElement : null;
  const start = input?.selectionStart, end = input?.selectionEnd, direction = input?.selectionDirection;
  const sel = doc.getSelection?.();
  const anchor = sel?.anchorNode, focus = sel?.focusNode;
  const selected = anchor && focus && root.contains(anchor) && root.contains(focus)
    && (!sel.isCollapsed || (inside && active.isContentEditable));
  const a = sel?.anchorOffset, f = sel?.focusOffset;
  if (!inside && !selected) return;
  return () => {
    if (inside && root.contains(active)) {
      if (doc.activeElement !== active) active.focus({ preventScroll: true });
      if (input && start != null && end != null) input.setSelectionRange(start, end, direction ?? undefined);
    }
    if (selected && root.contains(anchor) && root.contains(focus)) sel.setBaseAndExtent(anchor, a!, focus, f!);
  };
}

export function moveRoot(body: HTMLElement, root: HTMLElement): void {
  if (body.contains(root)) return;
  if (body.moveBefore && body.isConnected && root.isConnected) body.moveBefore(root, null);
  else body.appendChild(root);
}

// Tracker sends only the store identity on Float and drawer store changes.
// Keep the rest on the live sheet until Dock creates its new panel. Catalog
// reconciliation and rollback still replace the spec with an exact snapshot.
export function drawerSpec(view: Live, spec: DockSpec): DockSpec {
  if (spec.kind !== "tracker") return spec;
  return { ...spec, title: spec.title ?? view.spec.title, data: { ...view.spec.data, ...spec.data } };
}

// Prefer a live shell over a duplicate even if a reorder puts it last.
export function selectCatalogPanels(panels: readonly Panel[], owners: ReadonlyMap<string, Live>): Map<string, DockPanel> {
  const chosen = new Map<string, DockPanel>();
  for (const panel of panels) {
    if (!valid(panel)) continue;
    const key = slot(panel), host = owners.get(key)?.host;
    if (!chosen.has(key) || (host?.mode === "global" && host.panel.id === panel.id)) chosen.set(key, panel);
  }
  return chosen;
}

export function isValidAdapter(kind: DockKind, adapter: Adapter): boolean {
  for (const name of ["mount", "drawer", "focus", "detach", "attach", "shown", "hidden", "resume", "unmount"] as const) {
    if (typeof adapter[name] !== "function") return false;
  }
  return kind !== "tracker" || typeof adapter.selectStore === "function";
}

export type DockWriteResult = Snapshot & { failed?: boolean };
export type DockWriteFn = (
  payload: Mutation,
  onUnreadable?: (baseline: number, rejection?: number) => void,
) => Promise<DockWriteResult>;

// A write publishes SSE before returning its HTTP reply. Keep one complete
// revision only when it would replace this write's source or destination.
export function createDockWriteChannel(bridge: GlobalDockingBridge, isDisposed: () => boolean): {
  intercept(snapshot: Snapshot): boolean;
  write: DockWriteFn;
} {
  let pending: { affects(panels: Panel[]): boolean; latest?: Snapshot; held?: boolean; readOnly?: boolean } | undefined;

  function intercept(snapshot: Snapshot): boolean {
    if (!pending || !Array.isArray(snapshot.panels)) return false;
    if (pending.latest && snapshot.rev < pending.latest.rev) return true;
    pending.latest = snapshot;
    if (snapshot.writable !== undefined) pending.readOnly = !snapshot.writable;
    pending.held = pending.affects(snapshot.panels);
    return pending.held;
  }

  async function write(
    payload: Mutation,
    onUnreadable?: (baseline: number, rejection?: number) => void,
  ): Promise<DockWriteResult> {
    const baseline = bridge.rev();
    const before = payload.action !== "add" && bridge.panels().find(p => p.id === payload.id);
    pending = {
      affects(panels) {
        if (payload.action === "add" && valid(payload)) return panels.some(p => valid(p) && slot(p) === slot(payload));
        const next = panels.find(p => p.id === payload.id);
        return !next || !before || !valid(before) || !valid(next) || pair(next) !== pair(before);
      },
    };
    try {
      const reply = await bridge.post(payload);
      if (reply.ok === false || !Array.isArray(reply.panels)) throw new Error("Missing panel snapshot");
      const latest = pending.latest;
      const result = latest && latest.rev > reply.rev ? { ...latest, panel: reply.panel } : reply;
      return pending.readOnly ? { ...result, writable: false } : result;
    } catch (error) {
      // A committed mutation can lose its HTTP reply before the independent
      // event stream catches up. Keep intercepting until the fresh read ends.
      const status = (error as { status?: number } | null)?.status;
      const rejection = typeof status === "number" && status >= 400 && status < 500 ? status : undefined;
      let fresh: Snapshot | undefined;
      if (!pending.held && !isDisposed()) {
        try {
          const snap = await bridge.read();
          if (snap.ok !== false && Array.isArray(snap.panels) && Number.isFinite(snap.rev) && snap.rev >= baseline) fresh = snap;
        } catch {
          // An event arriving during the read can still confirm the mutation.
        }
      }
      const latest = pending.latest;
      const result = latest && (!fresh || latest.rev > fresh.rev) ? latest : fresh;
      // A replay of the starting revision cannot confirm a lost POST.
      if (!result || (!fresh && result.rev <= baseline)) {
        if (!isDisposed()) onUnreadable?.(baseline, rejection);
        throw error;
      }
      const recovered = { ...result, writable: pending.readOnly || fresh?.writable === false ? false : result.writable };
      if (rejection) {
        // The server refused this write. Any observed change belongs to
        // another writer, so reconcile it outside the compensation paths.
        pending = undefined;
        if (!isDisposed()) bridge.apply(recovered);
        throw error;
      }
      return { ...recovered, failed: true };
    } finally {
      pending = undefined;
    }
  }

  return { intercept, write };
}

export interface DockTransferOpsContext {
  bridge: GlobalDockingBridge;
  owners: Map<string, Live>;
  targets: Map<string, Target>;
  allowed(): boolean;
  writable(): boolean;
  isDisposed(): boolean;
  availableSlots(): number;
  catalog(): Map<string, DockPanel>;
  syncVisibility(): void;
  menuChanged(host: DockHost, moved?: boolean): void;
  afterComposition(view: Live): void;
  select(view: Live, spec: DockSpec): boolean;
  mountDeferred(id: string): Live | undefined;
  write: DockWriteFn;
}

export function createDockTransferOps(ctx: DockTransferOpsContext): {
  reveal(view: Live, restore?: () => void): boolean;
  restoreSource(view: Live, source: DockHost, spec: DockSpec): void;
  transfer(view: Live, destination: DockHost, spec: DockSpec, request?: Request): boolean;
  float(view: Live, spec: DockSpec, request: Request): Promise<boolean>;
  dock(spec: DockSpec, request: Request, view?: Live): Promise<boolean>;
} {
  const { bridge, owners, targets, write } = ctx;

  function reveal(view: Live, restore?: () => void): boolean {
    if (view.host.mode === "global" && !bridge.show(view.host.panel.id)) return false;
    ctx.syncVisibility();
    if (restore) restore();
    else if (view.life.canTransfer()) view.adapter.focus(view.handle);
    return true;
  }

  // Attach is synchronous. Even a throwing adapter may already have moved
  // the subtree. Give it the source back, then ensure the root is reachable.
  function restoreSource(view: Live, source: DockHost, spec: DockSpec): void {
    view.life.setActive(false);
    if (view.host !== source) view.restoreDrawer?.();
    view.host = source;
    cleanup(() => view.adapter.attach(view.handle, source));
    moveRoot(source.body, view.handle.root);
    ctx.select(view, spec);
    ctx.syncVisibility();
    ctx.menuChanged(source);
  }

  // Reconciliation of an already committed move must not activate a page
  // or restore the previous session's focus.
  function transfer(view: Live, destination: DockHost, spec: DockSpec, request?: Request): boolean {
    const source = view.host, previous = view.spec;
    const current = () => owners.get(slot(previous)) === view && (request ? request.current() : ctx.allowed());
    const restore = request && captureFocus(view.handle.root);
    view.life.setActive(false);
    try {
      if (!current() || !view.life.canTransfer()) return false;
      if (view.adapter.detach(view.handle, source) !== view.handle) {
        if (!source.body.contains(view.handle.root)) restoreSource(view, source, previous);
        return false;
      }
      if (!current()) throw new Error("Transfer cancelled");
      view.adapter.attach(view.handle, destination);
      if (!current()) throw new Error("Transfer cancelled");
      moveRoot(destination.body, view.handle.root);
      view.host = destination;
      if (!current() || !ctx.select(view, spec) || (request && !reveal(view, restore)) || !current()) {
        throw new Error("Transfer cancelled");
      }
      if (source.mode === "drawer") view.restoreDrawer?.();
      release(source);
      ctx.menuChanged(source);
      ctx.menuChanged(destination);
      return true;
    } catch {
      if (owners.get(slot(previous)) === view) restoreSource(view, source, previous);
      return false;
    } finally {
      if (view.host === source) {
        release(destination);
        ctx.syncVisibility();
        if (restore && current()) cleanup(restore);
      }
    }
  }

  async function float(view: Live, spec: DockSpec, request: Request): Promise<boolean> {
    const source = view.host;
    if (source.mode !== "global" || !ctx.writable() || !view.life.canTransfer()) return false;
    const destination = view.adapter.drawer(spec);
    if (!destination || !transfer(view, destination, drawerSpec(view, spec), request)) return false;
    // The source shell stays connected until persistence succeeds. A veto
    // or an attach failure therefore never needs a destructive remove.
    const panel = source.panel;
    if (view.missing) {
      view.missing = undefined;
      bridge.dismiss(panel.id);
      return true;
    }
    const undo: Mutation = { action: "add", id: panel.id, kind: panel.kind,
      data: panel.data, title: panel.title, source_workspace: (panel as Panel).source_workspace };
    let committed = false;
    try {
      if (!ctx.writable() || !request.current()) return false;
      const snap = await write({ action: "remove", id: panel.id }, (baseline, rejection) => {
        if (!rejection) view.uncertain = { baseline, undo, target: pair(panel) };
        else if (rejection === 404 && owners.get(slot(spec)) === view && view.host === destination) {
          // The source may already be gone in another window.
          // Keep the live drawer so that event cannot close the editor.
          committed = true;
          if (bridge.body(panel.id) === source.body) bridge.placeholder(panel.id);
        }
      });
      if (snap.panels.some(p => p.id === panel.id)) {
        if (!ctx.isDisposed()) bridge.apply(snap);
        return false;
      }
      if ((snap.failed || !request.current()) && ctx.writable() && snap.writable !== false
          && !snap.panels.some(p => valid(p) && slot(p) === slot(panel))) {
        try {
          const restored = await write(undo);
          if (!ctx.isDisposed()) bridge.apply(restored);
          return false;
        } catch {
          // The removal is durable. Keep the live drawer if undo failed.
        }
      }
      committed = true;
      if (!ctx.isDisposed()) bridge.apply(snap);
      return !snap.failed && request.current();
    } finally {
      if (!committed && owners.get(slot(spec)) === view) {
        // Composition can start in the drawer while the remove is in flight.
        // Resume from reconciliation so a replacement shell is never cleared.
        view.rollbackFloat = () => {
          const current = ctx.catalog().get(slot(panel));
          if (view.host !== destination || current?.id !== panel.id || bridge.body(panel.id) !== source.body
              || !targets.has(pair(current))) {
            view.rollbackFloat = undefined;
            return;
          }
          if (!ctx.allowed()) return;
          if (!view.life.canTransfer()) return ctx.afterComposition(view);
          view.rollbackFloat = undefined;
          const restore = request.current() && bridge.active() === panel.id && captureFocus(view.handle.root);
          source.body.replaceChildren();
          source.panel = current;
          restoreSource(view, source, current);
          release(destination);
          if (restore && request.current()) cleanup(restore);
        };
        view.rollbackFloat();
      }
    }
  }

  async function dock(spec: DockSpec, request: Request, view?: Live): Promise<boolean> {
    if (!ctx.writable() || ctx.availableSlots() <= 0 || (view && !view.life.canTransfer())) return false;
    const existing = ctx.catalog().get(slot(spec));
    if (existing && pair(existing) !== pair(spec)) return false;
    const data = { ...view?.spec.data, ...spec.data };
    const title = spec.title ?? (spec.kind === "tracker" ? view?.spec.title : undefined);
    const requestedId = existing?.id ?? newPanelId();
    const snap = existing ? undefined : await write({ action: "add", id: requestedId, kind: spec.kind, data, title },
      (baseline, rejection) => {
        if (view && !rejection) view.uncertain = { baseline, undo: { action: "remove", id: requestedId }, target: pair(spec) };
      });
    const id = snap?.failed ? requestedId : snap?.panel?.id ?? requestedId;
    if (ctx.isDisposed()) return false;
    let success = false, attempted = false;
    try {
      if (snap?.failed) return false;
      if (snap && request.canFocus()) bridge.apply(snap);
      const panel = ctx.catalog().get(slot(spec));
      if (!panel || panel.id !== id || pair(panel) !== pair(spec) || !request.canFocus() || !ctx.writable()) return false;
      if (!view) {
        const mounted = owners.get(slot(spec)) ?? ctx.mountDeferred(id);
        success = !!mounted && reveal(mounted);
      } else {
        const body = bridge.body(id);
        if (!body || ctx.availableSlots() <= 0 || !view.life.canTransfer() || owners.get(slot(spec)) !== view) return false;
        body.replaceChildren();
        attempted = true;
        success = transfer(view, { mode: "global", panel, body }, panel, request);
        if (!success && existing && bridge.body(id) === body && owners.get(slot(spec)) === view
            && view.host.mode === "drawer") bridge.placeholder(id);
      }
      return success;
    } finally {
      // Undo only the exact shell this request added. A pre-existing record
      // (for example from another window) is never removed as compensation.
      if (!success && snap) {
        const added = (p: Panel) => p.id === id && valid(p) && pair(p) === pair(spec);
        let recovery = snap;
        try {
          if (ctx.writable() && snap.writable !== false && snap.panels.some(added)) {
            recovery = await write({ action: "remove", id });
          }
        } finally {
          // A stale add can survive a restricted or failed rollback. Adopt
          // that shell once on remount, without retrying an adapter veto.
          if (view && !attempted && !request.current() && recovery.panels.some(added)) view.pendingDock = id;
          if (!ctx.isDisposed()) bridge.apply(recovery);
        }
      }
    }
  }

  return { reveal, restoreSource, transfer, float, dock };
}
