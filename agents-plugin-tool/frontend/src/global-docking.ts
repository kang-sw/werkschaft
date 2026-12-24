import type { DockAdapter, DockHandle, DockHost, DockKind, DockMenuItem, DockPanel, DockSpec, GlobalDocking } from "./lib/global-docking-contract.ts";
import { installTrackerDocking } from "./lib/tracker-docking.ts";
import { DockLifecycle } from "./lib/global-docking-lifecycle.ts";
import { residencyLedgerFor } from "./lib/residency-ledger.ts";

// The gallery owns the catalog and the keyed page shells, including shells
// for unrelated kinds. Only validated custom records reach adapters.
type Panel = { id: string; kind: string; title?: string; data?: unknown; source_workspace?: string };
type Snapshot = { rev: number; panels: Panel[]; panel?: Panel; ok?: boolean; writable?: boolean };
type Mutation =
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

export interface GlobalDockingController extends GlobalDocking {
  handles(kind: string): kind is DockKind;
  menuItems(id: string): readonly DockMenuItem[];
  intercept(snapshot: Snapshot): boolean;
  retain(panels: Panel[]): Panel[];
  reconcile(): void;
  syncVisibility(): void;
  suspend(): void;
  dispose(): void;
}

interface Picker {
  register(def: {
    id: string; kind: DockKind; icon?: string; label: string; global: true; globalOnly: true;
    ready(): boolean;
    launch(ctx: { done(err: null, ok: boolean): void }): Promise<void>;
  }): unknown;
  unregister(id: string): void;
}

declare global {
  interface Window {
    createGlobalDocking?: typeof createGlobalDocking;
    WsGalLaunch?: Picker;
  }
}

type Adapter = DockAdapter<DockHandle>;
type Live = {
  adapter: Adapter; handle: DockHandle; life: DockLifecycle; host: DockHost; spec: DockSpec;
  restoreDrawer?: () => void;
  cancelCompositionWait?: () => void;
  pendingDock?: string;
  rollbackFloat?: () => void;
  closing?: boolean;
  missing?: { checked: boolean };
  uncertain?: { baseline: number; undo: Mutation; target: string };
};
type Mode = DockHost["mode"];
type Target = { spec: DockSpec; unregister(): void };
type Request = { current(): boolean; canFocus(): boolean };

function handles(kind: string): kind is DockKind {
  return kind === "ext-chat" || kind === "ext-mail" || kind === "tracker";
}

function valid(spec: { kind: string; data?: unknown }): spec is DockSpec {
  if (!spec || !handles(spec.kind) || !spec.data || typeof spec.data !== "object" || Array.isArray(spec.data)) return false;
  const field = spec.kind === "tracker" ? "store_id" : "drawer_id";
  const id = (spec.data as Record<string, unknown>)[field];
  return Object.hasOwn(spec.data, field) && typeof id === "string" && !!id.trim();
}

function identity(spec: DockSpec): string {
  return spec.kind === "tracker" ? spec.data.store_id : spec.data.drawer_id;
}

function pair(spec: DockSpec): string {
  return spec.kind + ":" + identity(spec);
}

// A store switch changes Tracker's canonical pair, but never allocates
// a second controller, even when the two requests name different hosts.
function slot(spec: DockSpec): string {
  return spec.kind === "tracker" ? spec.kind : pair(spec);
}

// A dropped POST response may leave only the SSE snapshot. A caller-supplied
// id lets rollback distinguish this add from another window's matching card.
function newPanelId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(12));
  return "gp-" + Array.from(bytes, byte => byte.toString(16).padStart(2, "0")).join("");
}

function pickerId(spec: DockSpec): string {
  const id = identity(spec);
  let key = "dock-" + spec.kind + "-";
  for (let i = 0; i < id.length; i++) key += id.charCodeAt(i).toString(16).padStart(4, "0");
  return key;
}

function cleanup(run: () => void): void {
  try { run(); } catch (error) { console.error("Global docking cleanup failed", error); }
}

function release(host: DockHost): void {
  if (host.mode === "drawer") cleanup(() => host.release());
}

// Capture boundary nodes directly. A live Range follows removal of its root
// and can collapse into the old parent when moveBefore isn't available.
function captureFocus(root: HTMLElement): (() => void) | undefined {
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

function moveRoot(body: HTMLElement, root: HTMLElement): void {
  if (body.contains(root)) return;
  if (body.moveBefore && body.isConnected && root.isConnected) body.moveBefore(root, null);
  else body.appendChild(root);
}

export function createGlobalDocking(win: Window, bridge: GlobalDockingBridge): GlobalDockingController {
  const adapters = new Map<DockKind, Adapter>();
  const targets = new Map<string, Target>();
  const owners = new Map<string, Live>();
  const deferred = new Map<string, DockPanel>();
  const galleryLimit = 32;
  let availableSlots = galleryLimit;
  let disposed = false, suspended = false, generation = 0;
  const allowed = () => !disposed && !suspended && bridge.allowed();
  const writable = () => allowed() && bridge.writable();

  function menuChanged(host: DockHost, moved = true): void {
    if (host.mode === "global") cleanup(() => bridge.menuChanged?.(host.panel.id, moved));
  }

  function menuItems(id: string): readonly DockMenuItem[] {
    if (!allowed()) return [];
    for (const { host, adapter, handle } of owners.values()) {
      if (host.mode !== "global" || host.panel.id !== id) continue;
      try { return adapter.menu?.(handle) ?? []; }
      catch (error) { console.error("Global docking menu failed", error); return []; }
    }
    return [];
  }

  function destroy(view: Live): void {
    owners.delete(slot(view.spec));
    view.cancelCompositionWait?.();
    view.life.dispose();
    cleanup(() => view.adapter.unmount(view.handle));
    view.restoreDrawer?.();
    release(view.host);
    menuChanged(view.host);
  }

  function mount(adapter: Adapter, host: DockHost, spec: DockSpec): Live | undefined {
    let handle: DockHandle | undefined;
    try {
      if (host.mode === "global") host.body.replaceChildren();
      handle = adapter.mount(host, spec);
      const life = new DockLifecycle(win, adapter, handle);
      const view = { adapter, host, spec, handle, life };
      owners.set(slot(spec), view);
      menuChanged(host);
      return view;
    } catch {
      if (handle) cleanup(() => adapter.unmount(handle!));
      release(host);
    }
  }

  // Only canonical, available shells without a live owner can be deferred.
  // An explicit open or page activation admits that one shell immediately.
  function mountDeferred(id: string): Live | undefined {
    const panel = deferred.get(id);
    if (!panel || !allowed() || availableSlots <= 0 || owners.has(slot(panel))) return;
    deferred.delete(id);
    const body = bridge.body(id);
    if (!body) return;
    const view = mount(adapters.get(panel.kind)!, { mode: "global", body, panel }, panel);
    if (view) availableSlots--;
    else bridge.placeholder(id);
    return view;
  }

  function syncVisibility(): void {
    const enabled = allowed(), active = enabled ? bridge.active() : null;
    if (active) mountDeferred(active);
    for (const view of owners.values()) {
      if (view.host.mode === "drawer") {
        const { body } = view.host;
        if (enabled) view.restoreDrawer?.();
        else if (!view.restoreDrawer) {
          const { hidden, inert } = body, display = body.style.display;
          body.hidden = body.inert = true;
          body.style.display = "none";
          view.restoreDrawer = () => {
            body.hidden = hidden;
            body.inert = inert;
            body.style.display = display;
            view.restoreDrawer = undefined;
          };
        }
      }
      view.life.setActive(enabled && (view.host.mode === "drawer" ? !view.host.body.hidden : view.host.panel.id === active));
    }
  }

  // Re-read the catalog after the edit finishes. Several SSE updates can
  // arrive during one composition, and only the latest store should win.
  function afterComposition(view: Live): void {
    if (view.cancelCompositionWait) return;
    const { root } = view.handle;
    const resume = () => {
      view.cancelCompositionWait?.();
      if (allowed() && owners.get(slot(view.spec)) === view) reconcile();
    };
    root.addEventListener("compositionend", resume, true);
    root.addEventListener("compositioncancel", resume, true);
    view.cancelCompositionWait = () => {
      root.removeEventListener("compositionend", resume, true);
      root.removeEventListener("compositioncancel", resume, true);
      view.cancelCompositionWait = undefined;
    };
  }

  function select(view: Live, spec: DockSpec): boolean {
    if (pair(view.spec) !== pair(spec)) {
      if (!view.life.canTransfer() || spec.kind !== "tracker") return false;
      try { view.adapter.selectStore!(view.handle, spec.data.store_id); }
      catch { return false; }
    }
    view.spec = spec;
    return true;
  }

  // Prefer a live shell over a duplicate even if a reorder puts it last.
  function catalog(): Map<string, DockPanel> {
    const chosen = new Map<string, DockPanel>();
    for (const panel of bridge.panels()) {
      if (!valid(panel)) continue;
      const key = slot(panel), host = owners.get(key)?.host;
      if (!chosen.has(key) || (host?.mode === "global" && host.panel.id === panel.id)) chosen.set(key, panel);
    }
    return chosen;
  }

  // Called before the gallery drops shells. Keep only the live handles
  // missing from this revision, never a saved copy of an entire catalog.
  function retain(panels: Panel[]): Panel[] {
    const ids = new Set(panels.map(p => p.id)), local: Panel[] = [];
    const rev = bridge.rev();
    for (const view of owners.values()) {
      const { host, uncertain } = view;
      if (host.mode === "global" && !ids.has(host.panel.id)) {
        view.missing ??= { checked: !!view.closing || !!uncertain };
        local.push(host.panel);
      } else {
        view.missing = undefined;
      }
      if (!uncertain || rev <= uncertain.baseline) continue;
      view.uncertain = undefined;
      if (uncertain.undo.action === "add" ? view.missing : ids.has(uncertain.undo.id)) recoverLate(view, uncertain);
    }
    return local;
  }

  function dismiss(view: Live): void {
    if (!view.missing || view.host.mode !== "global") return;
    const { id } = view.host.panel;
    destroy(view);
    bridge.dismiss(id);
  }

  // One prompt per disappearance. A veto or rejection leaves a normal
  // local close available, without holding unrelated snapshots or commands.
  async function guardMissing(view: Live): Promise<void> {
    const missing = view.missing;
    if (!missing || missing.checked || view.closing) return;
    if (!view.life.canTransfer()) return afterComposition(view);
    missing.checked = true;
    view.closing = true;
    const key = pair(view.spec), host = view.host, epoch = bridge.epoch(), stamp = generation;
    try {
      if (await (view.adapter.closing ? view.adapter.closing(view.handle) : true) !== true) return;
      if (allowed() && generation === stamp && bridge.epoch() === epoch
          && view.missing === missing && view.host === host && pair(view.spec) === key
          && owners.get(slot(view.spec)) === view && view.life.canTransfer()) dismiss(view);
    } catch {
      // Failed confirmation is a veto.
    } finally {
      view.closing = false;
    }
  }

  function reconcile(): void {
    if (disposed) return;
    if (bridge.allowed()) suspended = false;
    const enabled = allowed(), chosen = catalog();
    deferred.clear();
    // Vetoed editors occupy a normal gallery slot. Do not accumulate
    // another full gallery of live owners on every remote replacement.
    let capacity = galleryLimit;
    for (const [key, view] of owners) {
      const panel = chosen.get(key);
      if (view.host.mode === "drawer") {
        if (!targets.has(pair(view.spec))) destroy(view);
        else {
          view.rollbackFloat?.();
          if (view.pendingDock !== panel?.id) view.pendingDock = undefined;
        }
      } else if (!panel || panel.id !== view.host.panel.id || bridge.body(panel.id) !== view.host.body) {
        destroy(view);
      } else if (view.missing) {
        if (enabled) void guardMissing(view);
      } else if (enabled && pair(view.spec) !== pair(panel) && !view.life.canTransfer()) {
        afterComposition(view);
      } else if (!targets.has(pair(panel))) destroy(view);
      if (view.host.mode === "global" && owners.get(key) === view) capacity--;
    }
    for (const panel of bridge.panels()) {
      if (!handles(panel.kind)) continue;
      if (valid(panel) && chosen.get(slot(panel))?.id === panel.id) {
        const view = owners.get(slot(panel)), available = enabled && targets.has(pair(panel));
        if (view?.host.mode === "global") {
          if (available && select(view, panel)) view.host.panel = panel;
          continue;
        }
        if (available && capacity > 0 && !view) {
          deferred.set(panel.id, panel);
          continue;
        }
        const body = available && capacity > 0 && bridge.body(panel.id);
        if (body && view?.pendingDock === panel.id) {
          if (!view.life.canTransfer()) afterComposition(view);
          else {
            view.pendingDock = undefined;
            body.replaceChildren();
            if (transfer(view, { mode: "global", panel, body }, panel)) {
              capacity--;
              continue;
            }
          }
        }
      }
      bridge.placeholder(panel.id);
    }
    availableSlots = capacity;
    // Restore retained counts after a session reset and admit the visible
    // page before spending any remaining budget on inactive pages.
    syncVisibility();
    // The residency registry installs after this controller is constructed.
    const ledger = residencyLedgerFor(win);
    for (const id of deferred.keys()) {
      if (availableSlots > 0 && (!ledger || ledger.canAutoExpand("other", 1))) mountDeferred(id);
      else bridge.placeholder(id);
    }
  }

  // One document queue also serializes changes that identify a shell by id
  // against requests that identify the same view by its target.
  // Limit outstanding distinct commands to one full gallery of work.
  let tail = Promise.resolve(false), queued = 0;
  let last: { key: string; target?: Target; request: Request } | undefined;
  function enqueue(key: string, target: Target | undefined, run: (request: Request) => Promise<boolean>,
    pickerButton?: Element): Promise<boolean> {
    if (!allowed()) return Promise.resolve(false);
    if (last?.key === key && last.target === target && last.request.current()) return tail;
    if (queued >= galleryLimit) return Promise.resolve(false);
    const epoch = bridge.epoch(), stamp = generation;
    let active: string | null, focus: Element | null;
    const request = {
      current: () => stamp === generation && epoch === bridge.epoch() && allowed()
        && (!target || targets.get(pair(target.spec)) === target),
      // The launcher disables its button before dispatch. The browser can blur
      // it to body during the write, but focus on another control takes priority.
      canFocus: () => request.current() && bridge.active() === active && (win.document.activeElement === focus
        || (win.document.activeElement === win.document.body && !!pickerButton?.matches("button[disabled][data-busy]"))),
    };
    last = { key, target, request };
    queued++;
    tail = tail.then(async () => {
      if (!request.current()) return false;
      active = bridge.active();
      focus = pickerButton ?? win.document.activeElement;
      if (!await bridge.ready() || !request.current()) return false;
      reconcile();
      return request.canFocus() && run(request);
    }).catch(() => false).finally(() => {
      queued--;
      if (last?.request === request) last = undefined;
    });
    return tail;
  }

  // A write publishes SSE before returning its HTTP reply. Keep one complete
  // revision only when it would replace this write's source or destination.
  let pending: { affects(panels: Panel[]): boolean; latest?: Snapshot; held?: boolean; readOnly?: boolean } | undefined;
  function intercept(snapshot: Snapshot): boolean {
    if (!pending || !Array.isArray(snapshot.panels)) return false;
    if (pending.latest && snapshot.rev < pending.latest.rev) return true;
    pending.latest = snapshot;
    if (snapshot.writable !== undefined) pending.readOnly = !snapshot.writable;
    pending.held = pending.affects(snapshot.panels);
    return pending.held;
  }

  async function write(payload: Mutation,
    onUnreadable?: (baseline: number, rejection?: number) => void): Promise<Snapshot & { failed?: boolean }> {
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
      if (!pending.held && !disposed) {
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
        if (!disposed) onUnreadable?.(baseline, rejection);
        throw error;
      }
      const recovered = { ...result, writable: pending.readOnly || fresh?.writable === false ? false : result.writable };
      if (rejection) {
        // The server refused this write. Any observed change belongs to
        // another writer, so reconcile it outside the compensation paths.
        pending = undefined;
        if (!disposed) bridge.apply(recovered);
        throw error;
      }
      return { ...recovered, failed: true };
    } finally {
      pending = undefined;
    }
  }

  // When both requests failed the next newer revision resolves the uncertainty.
  // Serialize one undo behind outstanding commands, checking the live host
  // and the latest catalog again before touching the server.
  function recoverLate(view: Live, { undo, target }: NonNullable<Live["uncertain"]>): void {
    const host = view.host, missing = view.missing, source = pair(view.spec);
    tail = tail.then(async result => {
      if (!writable() || owners.get(slot(view.spec)) !== view || view.host !== host
          || pair(view.spec) !== source || view.missing !== missing) return result;
      const conflict = undo.action === "add" && bridge.panels().some(p =>
        valid(p) && slot(p) === slot(view.spec) && p.id !== undo.id);
      const panel = bridge.panels().find(p => p.id === undo.id);
      if (conflict || !panel || !valid(panel) || pair(panel) !== target) return result;
      try {
        const snap = await write(undo);
        if (!disposed) bridge.apply(snap);
      } catch {
        // Keep the local owner. Never queue a second undo for this failure.
      }
      return result;
    });
  }

  function reveal(view: Live, restore?: () => void): boolean {
    if (view.host.mode === "global" && !bridge.show(view.host.panel.id)) return false;
    syncVisibility();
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
    select(view, spec);
    syncVisibility();
    menuChanged(source);
  }

  // Reconciliation of an already committed move must not activate a page
  // or restore the previous session's focus.
  function transfer(view: Live, destination: DockHost, spec: DockSpec, request?: Request): boolean {
    const source = view.host, previous = view.spec;
    const current = () => owners.get(slot(previous)) === view && (request ? request.current() : allowed());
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
      if (!current() || !select(view, spec) || (request && !reveal(view, restore)) || !current()) {
        throw new Error("Transfer cancelled");
      }
      if (source.mode === "drawer") view.restoreDrawer?.();
      release(source);
      menuChanged(source);
      menuChanged(destination);
      return true;
    } catch {
      if (owners.get(slot(previous)) === view) restoreSource(view, source, previous);
      return false;
    } finally {
      if (view.host === source) {
        release(destination);
        syncVisibility();
        if (restore && current()) cleanup(restore);
      }
    }
  }

  // Tracker sends only the store identity on Float and drawer store changes.
  // Keep the rest on the live sheet until Dock creates its new panel. Catalog
  // reconciliation and rollback still replace the spec with an exact snapshot.
  function drawerSpec(view: Live, spec: DockSpec): DockSpec {
    if (spec.kind !== "tracker") return spec;
    return { ...spec, title: spec.title ?? view.spec.title, data: { ...view.spec.data, ...spec.data } };
  }

  async function float(view: Live, spec: DockSpec, request: Request): Promise<boolean> {
    const source = view.host;
    if (source.mode !== "global" || !writable() || !view.life.canTransfer()) return false;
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
      if (!writable() || !request.current()) return false;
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
        if (!disposed) bridge.apply(snap);
        return false;
      }
      if ((snap.failed || !request.current()) && writable() && snap.writable !== false
          && !snap.panels.some(p => valid(p) && slot(p) === slot(panel))) {
        try {
          const restored = await write(undo);
          if (!disposed) bridge.apply(restored);
          return false;
        } catch {
          // The removal is durable. Keep the live drawer if undo failed.
        }
      }
      committed = true;
      if (!disposed) bridge.apply(snap);
      return !snap.failed && request.current();
    } finally {
      if (!committed && owners.get(slot(spec)) === view) {
        // Composition can start in the drawer while the remove is in flight.
        // Resume from reconciliation so a replacement shell is never cleared.
        view.rollbackFloat = () => {
          const current = catalog().get(slot(panel));
          if (view.host !== destination || current?.id !== panel.id || bridge.body(panel.id) !== source.body
              || !targets.has(pair(current))) {
            view.rollbackFloat = undefined;
            return;
          }
          if (!allowed()) return;
          if (!view.life.canTransfer()) return afterComposition(view);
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
    if (!writable() || availableSlots <= 0 || (view && !view.life.canTransfer())) return false;
    const existing = catalog().get(slot(spec));
    if (existing && pair(existing) !== pair(spec)) return false;
    const data = { ...view?.spec.data, ...spec.data };
    const title = spec.title ?? (spec.kind === "tracker" ? view?.spec.title : undefined);
    const requestedId = existing?.id ?? newPanelId();
    const snap = existing ? undefined : await write({ action: "add", id: requestedId, kind: spec.kind, data, title },
      (baseline, rejection) => {
        if (view && !rejection) view.uncertain = { baseline, undo: { action: "remove", id: requestedId }, target: pair(spec) };
      });
    const id = snap?.failed ? requestedId : snap?.panel?.id ?? requestedId;
    if (disposed) return false;
    let success = false, attempted = false;
    try {
      if (snap?.failed) return false;
      if (snap && request.canFocus()) bridge.apply(snap);
      const panel = catalog().get(slot(spec));
      if (!panel || panel.id !== id || pair(panel) !== pair(spec) || !request.canFocus() || !writable()) return false;
      if (!view) {
        const mounted = owners.get(slot(spec)) ?? mountDeferred(id);
        success = !!mounted && reveal(mounted);
      } else {
        const body = bridge.body(id);
        if (!body || availableSlots <= 0 || !view.life.canTransfer() || owners.get(slot(spec)) !== view) return false;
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
          if (writable() && snap.writable !== false && snap.panels.some(added)) {
            recovery = await write({ action: "remove", id });
          }
        } finally {
          // A stale add can survive a restricted or failed rollback. Adopt
          // that shell once on remount, without retrying an adapter veto.
          if (view && !attempted && !request.current() && recovery.panels.some(added)) view.pendingDock = id;
          if (!disposed) bridge.apply(recovery);
        }
      }
    }
  }

  async function launch(spec: DockSpec, mode: Mode, explicit: boolean, request: Request): Promise<boolean> {
    const panel = catalog().get(slot(spec));
    let view = owners.get(slot(spec)) ?? (panel && mountDeferred(panel.id));
    if (view && (explicit || pair(view.spec) !== pair(spec))) view.uncertain = undefined;
    if (!view && !panel) {
      if (spec.kind === "tracker" && bridge.panels().some(p => p.kind === "tracker")) return false;
      if (mode === "global") return dock(spec, request);
      const adapter = adapters.get(spec.kind)!, host = adapter.drawer(spec);
      if (!host) return false;
      const mounted = mount(adapter, host, spec);
      if (!mounted) return false;
      try { return reveal(mounted); }
      catch { destroy(mounted); return false; }
    }
    if (view?.missing && pair(view.spec) !== pair(spec)) return false;
    if (view && explicit && mode !== view.host.mode) {
      return mode === "drawer" ? float(view, spec, request) : dock(spec, request, view);
    }
    if (!view || pair(view.spec) !== pair(spec)) {
      if (spec.kind !== "tracker" || (view && !view.life.canTransfer())) return false;
      if (view?.host.mode === "drawer") {
        if (!select(view, drawerSpec(view, spec))) return false;
      } else {
        // An unavailable store still occupies the singleton. Update its
        // record in place and let reconciliation mount the requested store.
        if (!writable() || !panel || pair(panel) === pair(spec) || (!view && targets.has(pair(panel)))) return false;
        const id = panel.id, store_id = spec.data.store_id;
        const snap = await write({ action: "update", id, data: { ...panel.data, store_id } });
        if (disposed) return false;
        const next = snap.panels.find(p => p.id === id);
        if (!next || !valid(next) || pair(next) !== pair(spec)) {
          bridge.apply(snap);
          return false;
        }
        const accepted = !snap.failed && request.current() && owners.get(slot(spec)) === view && (!view || select(view, next));
        if (accepted) {
          bridge.apply(snap);
          view = owners.get(slot(spec)) ?? mountDeferred(id);
          if (view && pair(view.spec) === pair(spec)) {
            if (!request.canFocus()) return false;
            return explicit && mode === "drawer" ? float(view, spec, request) : reveal(view);
          }
        }
        if (writable() && snap.writable !== false) {
          try {
            const undo = await write({ action: "update", id, data: { ...next.data, store_id: identity(panel) } });
            if (!disposed) bridge.apply(undo);
            return false;
          } catch {
            // Reconcile the confirmed server state if undo also failed.
          }
        }
        if (!accepted && !disposed) bridge.apply(snap);
        return false;
      }
    }
    return request.current() && reveal(view);
  }

  function open(spec: DockSpec, mode: Mode, explicit: boolean, pickerButton?: Element): Promise<boolean> {
    const target = valid(spec) && targets.get(pair(spec));
    if (!target || (mode !== "drawer" && mode !== "global")) return Promise.resolve(false);
    const copy = { ...spec, title: spec.title ?? target.spec.title, data: { ...target.spec.data, ...spec.data } } as DockSpec;
    const key = pair(spec);
    if (!explicit && last?.target === target && !last.key.startsWith("remove") && last.request.current()) return tail;
    const moving = explicit && (mode === "drawer" || owners.has(slot(spec)));
    return enqueue((moving ? "move:" : "open:") + mode + ":" + key, target,
      request => launch(copy, mode, explicit, request), pickerButton);
  }

  function removeGlobalPanel(value: DockSpec | string): Promise<boolean> {
    const byId = typeof value === "string";
    const record = byId ? bridge.panels().find(p => p.id === value) : value;
    const target = record && valid(record) ? targets.get(pair(record)) : undefined;
    if (!byId && !target) return Promise.resolve(false);
    return enqueue(byId ? "remove-id:" + value : "remove:" + pair(value), target, async request => {
      const panel = byId ? bridge.panels().find(p => p.id === value && handles(p.kind)) : catalog().get(slot(value));
      if (byId && (!panel || (target && (!valid(panel) || pair(panel) !== pair(target.spec))))) return false;
      const view = byId ? panel && valid(panel) && owners.get(slot(panel)) : owners.get(slot(value));
      if (!byId) {
        const current = view ? view.spec : panel && deferred.get(panel.id);
        if (!current || pair(current) !== pair(value)) return false;
      }
      const live = view && (!byId || (view.host.mode === "global" && view.host.panel.id === value)) ? view : undefined;
      if (live?.host.mode !== "drawer" && !writable()) return false;
      if (live?.closing) return false;
      try {
        if (live) {
          const host = live.host, key = pair(live.spec), missing = live.missing;
          const id = host.mode === "global" ? host.panel.id : undefined;
          live.closing = true;
          live.uncertain = undefined;
          if (!live.life.canTransfer() || (live.adapter.closing && await live.adapter.closing(live.handle) !== true)) return false;
          if (!request.current() || owners.get(slot(live.spec)) !== live || live.host !== host
              || pair(live.spec) !== key || !live.life.canTransfer()) return false;
          if (host.mode === "drawer") {
            destroy(live);
            return true;
          }
          // A Tracker store switch reuses both the handle and the shell.
          const current = bridge.panels().find(p => p.id === id);
          if (!current || !valid(current) || pair(current) !== key || host.panel.id !== id
              || pair(host.panel) !== key || bridge.body(host.panel.id) !== host.body || !writable()) return false;
          if (missing && live.missing !== missing) return false;
          if (live.missing) {
            dismiss(live);
            return true;
          }
        }
        if (!panel || !writable()) return false;
        const snap = await write({ action: "remove", id: panel.id });
        const removed = !snap.panels.some(p => p.id === panel.id);
        if (removed && live && owners.get(slot(live.spec)) === live && live.life.canTransfer()) destroy(live);
        if (!disposed) bridge.apply(snap);
        return !snap.failed && request.current() && removed;
      } finally {
        if (live) live.closing = false;
      }
    });
  }

  function registerGlobalTarget(spec: DockSpec): (() => void) | false {
    if (disposed || !valid(spec) || targets.has(pair(spec))) return false;
    const adapter = adapters.get(spec.kind), picker = win.WsGalLaunch;
    if (!adapter || !picker) return false;
    const key = pair(spec), id = pickerId(spec);
    const target: Target = {
      spec: { ...spec, data: { ...spec.data } } as DockSpec,
      unregister() {
        if (targets.get(key) !== target) return;
        targets.delete(key);
        cleanup(() => picker.unregister(id));
        reconcile();
      },
    };
    targets.set(key, target);
    try {
      const ready = () => targets.get(key) === target && writable();
      picker.register({
        id, kind: spec.kind, label: spec.title || identity(spec), icon: adapter.icon,
        global: true, globalOnly: true, ready,
        async launch(ctx) {
          const focus = win.document.activeElement;
          const button = focus?.getAttribute("data-launch") === id ? focus : undefined;
          const ok = ready() && await open(target.spec, "global", false, button);
          ctx.done(null, ok);
        },
      });
      reconcile();
      return target.unregister;
    } catch {
      target.unregister();
      return false;
    }
  }

  function suspend(): void {
    generation++;
    suspended = true;
    syncVisibility();
  }

  const dockGlobal = (spec: DockSpec) => open(spec, "global", true);
  return {
    handles, menuItems, intercept, retain, reconcile, syncVisibility, suspend,
    registerGlobalKind(kind, adapter) {
      if (disposed || !handles(kind) || !adapter || adapters.has(kind)) return false;
      for (const name of ["mount", "drawer", "focus", "detach", "attach", "shown", "hidden", "resume", "unmount"] as const) {
        if (typeof adapter[name] !== "function") return false;
      }
      if (kind === "tracker" && typeof adapter.selectStore !== "function") return false;
      adapters.set(kind, adapter);
      return true;
    },
    registerGlobalTarget,
    focusOrCreateGlobal: (spec, initial = "global") => open(spec, initial, false),
    createGlobalPanel: dockGlobal,
    dockGlobal,
    floatGlobal: spec => open(spec, "drawer", true),
    removeGlobalPanel,
    refreshGlobalMenu(spec) {
      const view = valid(spec) && owners.get(slot(spec));
      if (view) menuChanged(view.host, false);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      suspend();
      for (const target of targets.values()) target.unregister();
      for (const view of owners.values()) destroy(view);
      deferred.clear();
      adapters.clear();
    },
  };
}

if (typeof window !== "undefined") {
  window.createGlobalDocking = createGlobalDocking;
  window.installTrackerDocking = installTrackerDocking;
}
