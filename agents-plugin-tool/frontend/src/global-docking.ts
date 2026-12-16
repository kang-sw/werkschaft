import type { DockAdapter, DockHandle, DockHost, DockKind, DockPanel, DockSpec, GlobalDocking } from "./lib/global-docking-contract.ts";
import { DockLifecycle } from "./lib/global-docking-lifecycle.ts";

// The gallery owns the catalog and the keyed page shells, including shells
// for unrelated kinds. Only validated custom records reach adapters.
type Panel = { id: string; kind: string; title?: string; data?: unknown; source_workspace?: string };
type Snapshot = { rev: number; panels: Panel[]; panel?: Panel; ok?: boolean; writable?: boolean };
type Mutation =
  | { action: "add"; id?: string; source_workspace?: string; kind: DockKind; title?: string; data: DockSpec["data"] }
  | { action: "update"; id: string; data: DockSpec["data"] }
  | { action: "remove"; id: string };

export interface GlobalDockingBridge {
  panels(): readonly Panel[];
  body(id: string): HTMLElement | null;
  placeholder(id: string): void;
  // Synchronously reconcile shells and call controller.reconcile().
  apply(snapshot: Snapshot): void;
  // Return the complete server reply without applying it.
  post(payload: Mutation): Promise<Snapshot>;
  show(id: string): boolean;
  ready(): Promise<boolean>;
  allowed(): boolean;
  writable(): boolean;
  active(): string | null;
  epoch(): number;
}

export interface GlobalDockingController extends GlobalDocking {
  handles(kind: string): kind is DockKind;
  intercept(snapshot: Snapshot): boolean;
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
type Live = { adapter: Adapter; handle: DockHandle; life: DockLifecycle; host: DockHost; spec: DockSpec };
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
  let disposed = false, suspended = false, generation = 0;
  const allowed = () => !disposed && !suspended && bridge.allowed();
  const writable = () => allowed() && bridge.writable();

  function destroy(view: Live): void {
    owners.delete(slot(view.spec));
    view.life.dispose();
    cleanup(() => view.adapter.unmount(view.handle));
    release(view.host);
  }

  function mount(adapter: Adapter, host: DockHost, spec: DockSpec): Live | undefined {
    let handle: DockHandle | undefined;
    try {
      if (host.mode === "global") host.body.replaceChildren();
      handle = adapter.mount(host, spec);
      const life = new DockLifecycle(win, adapter, handle);
      const view = { adapter, host, spec, handle, life };
      owners.set(slot(spec), view);
      return view;
    } catch {
      if (handle) cleanup(() => adapter.unmount(handle!));
      release(host);
    }
  }

  function syncVisibility(): void {
    const enabled = allowed(), active = enabled ? bridge.active() : null;
    for (const view of owners.values()) {
      view.life.setActive(enabled && (view.host.mode === "drawer" || view.host.panel.id === active));
    }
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

  function reconcile(): void {
    if (disposed) return;
    if (bridge.allowed()) suspended = false;
    if (!allowed()) {
      syncVisibility();
      const live = new Set<string>();
      for (const { host } of owners.values()) if (host.mode === "global") live.add(host.panel.id);
      for (const p of bridge.panels()) if (handles(p.kind) && !live.has(p.id)) bridge.placeholder(p.id);
      return;
    }
    const chosen = catalog();
    for (const [key, view] of owners) {
      const panel = chosen.get(key);
      if (view.host.mode === "drawer") {
        if (!targets.has(pair(view.spec))) destroy(view);
      } else if (!panel || panel.id !== view.host.panel.id || !targets.has(pair(panel))) {
        destroy(view);
      }
    }
    for (const panel of bridge.panels()) {
      if (!handles(panel.kind)) continue;
      if (valid(panel) && chosen.get(slot(panel))?.id === panel.id && targets.has(pair(panel))) {
        const body = bridge.body(panel.id), view = owners.get(slot(panel));
        if (body && !view && mount(adapters.get(panel.kind)!, { mode: "global", body, panel }, panel)) continue;
        if (body && view?.host.mode === "global") {
          if (select(view, panel)) view.host.panel = panel;
          continue;
        }
      }
      bridge.placeholder(panel.id);
    }
    syncVisibility();
  }

  // One document queue also serializes changes that identify a shell by id
  // against requests that identify the same view by its target.
  // Limit outstanding distinct commands to one full gallery of work.
  const queueLimit = 32;
  let tail = Promise.resolve(false), queued = 0;
  let last: { key: string; target?: Target; request: Request } | undefined;
  function enqueue(key: string, target: Target | undefined, run: (request: Request) => Promise<boolean>): Promise<boolean> {
    if (!allowed()) return Promise.resolve(false);
    if (last?.key === key && last.target === target && last.request.current()) return tail;
    if (queued >= queueLimit) return Promise.resolve(false);
    const epoch = bridge.epoch(), stamp = generation;
    let active: string | null, focus: Element | null;
    const request = {
      current: () => stamp === generation && epoch === bridge.epoch() && allowed()
        && (!target || targets.get(pair(target.spec)) === target),
      canFocus: () => request.current() && bridge.active() === active && win.document.activeElement === focus,
    };
    last = { key, target, request };
    queued++;
    tail = tail.then(async () => {
      if (!request.current()) return false;
      active = bridge.active();
      focus = win.document.activeElement;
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

  async function write(payload: Mutation): Promise<Snapshot> {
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
      const held = pending.held && pending.latest;
      pending = undefined;
      if (held && !disposed) bridge.apply(held);
      throw error;
    } finally {
      pending = undefined;
    }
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
    view.host = source;
    cleanup(() => view.adapter.attach(view.handle, source));
    moveRoot(source.body, view.handle.root);
    select(view, spec);
    syncVisibility();
  }

  function transfer(view: Live, destination: DockHost, spec: DockSpec, request: Request): boolean {
    const source = view.host, previous = view.spec;
    const restore = captureFocus(view.handle.root);
    view.life.setActive(false);
    try {
      if (!request.current() || !view.life.canTransfer()) return false;
      if (view.adapter.detach(view.handle, source) !== view.handle) {
        if (!source.body.contains(view.handle.root)) restoreSource(view, source, previous);
        return false;
      }
      view.adapter.attach(view.handle, destination);
      moveRoot(destination.body, view.handle.root);
      view.host = destination;
      if (!request.current() || !select(view, spec) || !reveal(view, restore) || !request.current()) {
        throw new Error("Transfer cancelled");
      }
      release(source);
      return true;
    } catch {
      if (owners.get(slot(previous)) === view) restoreSource(view, source, previous);
      return false;
    } finally {
      if (view.host === source) {
        release(destination);
        syncVisibility();
        if (restore && request.current()) cleanup(restore);
      }
    }
  }

  async function float(view: Live, spec: DockSpec, request: Request): Promise<boolean> {
    const source = view.host, previous = view.spec;
    if (source.mode !== "global" || !writable() || !view.life.canTransfer()) return false;
    const destination = view.adapter.drawer(spec);
    if (!destination || !transfer(view, destination, spec, request)) return false;
    // The source shell stays connected until persistence succeeds. A veto
    // or an attach failure therefore never needs a destructive remove.
    const panel = source.panel;
    let committed = false;
    try {
      if (!writable() || !request.current()) return false;
      const snap = await write({ action: "remove", id: panel.id });
      if (snap.panels.some(p => p.id === panel.id)) {
        if (!disposed) bridge.apply(snap);
        return false;
      }
      if (!request.current() && writable() && snap.writable !== false) {
        try {
          const restored = await write({ action: "add", id: panel.id, kind: panel.kind,
            data: panel.data, title: panel.title, source_workspace: (panel as Panel).source_workspace });
          if (!disposed) bridge.apply(restored);
          return false;
        } catch {
          // The removal is durable. Keep the live drawer if undo failed.
        }
      }
      committed = true;
      if (!disposed) bridge.apply(snap);
      return request.current();
    } finally {
      if (!committed && owners.get(slot(spec)) === view) {
        const restore = captureFocus(view.handle.root);
        if (bridge.body(panel.id) === source.body && bridge.panels().some(p => p.id === panel.id)) {
          // Remove only the inert fallback installed by an intervening paint.
          source.body.replaceChildren();
          restoreSource(view, source, previous);
          release(destination);
          if (request.current() && restore) cleanup(restore);
        }
      }
    }
  }

  async function dock(spec: DockSpec, request: Request, view?: Live): Promise<boolean> {
    if (!writable() || (view && !view.life.canTransfer())) return false;
    const existing = catalog().get(slot(spec));
    if (existing && pair(existing) !== pair(spec)) return false;
    const data = { ...view?.spec.data, ...spec.data };
    const snap = existing ? undefined : await write({ action: "add", kind: spec.kind, data, title: spec.title });
    const id = existing?.id ?? snap?.panel?.id;
    if (!id || disposed) return false;
    let success = false;
    try {
      if (snap && request.canFocus()) bridge.apply(snap);
      const panel = catalog().get(slot(spec));
      if (!panel || panel.id !== id || pair(panel) !== pair(spec) || !request.canFocus() || !writable()) return false;
      if (!view) {
        const mounted = owners.get(slot(spec));
        success = !!mounted && reveal(mounted);
      } else {
        const body = bridge.body(id);
        if (!body || !view.life.canTransfer() || owners.get(slot(spec)) !== view) return false;
        body.replaceChildren();
        success = transfer(view, { mode: "global", panel, body }, panel, request);
      }
      return success;
    } finally {
      // Undo only the exact shell this request added. A pre-existing record
      // (for example from another window) is never removed as compensation.
      if (!success && snap) {
        let recovery = snap;
        try {
          if (writable() && snap.writable !== false && snap.panels.some(p => p.id === id && valid(p) && pair(p) === pair(spec))) {
            recovery = await write({ action: "remove", id });
          }
        } finally {
          if (!disposed) bridge.apply(recovery);
        }
      }
    }
  }

  async function launch(spec: DockSpec, mode: Mode, explicit: boolean, request: Request): Promise<boolean> {
    const view = owners.get(slot(spec)), panel = catalog().get(slot(spec));
    if (!view) {
      if (panel || (spec.kind === "tracker" && bridge.panels().some(p => p.kind === "tracker"))) return false;
      if (mode === "global") return dock(spec, request);
      const adapter = adapters.get(spec.kind)!, host = adapter.drawer(spec);
      if (!host) return false;
      const mounted = mount(adapter, host, spec);
      if (!mounted) return false;
      try { return reveal(mounted); }
      catch { destroy(mounted); return false; }
    }
    if (explicit && mode !== view.host.mode) {
      return mode === "drawer" ? float(view, spec, request) : dock(spec, request, view);
    }
    if (pair(view.spec) !== pair(spec)) {
      if (spec.kind !== "tracker" || !view.life.canTransfer()) return false;
      if (view.host.mode === "global") {
        if (!writable() || !panel) return false;
        const id = panel.id, store_id = spec.data.store_id;
        const snap = await write({ action: "update", id, data: { ...panel.data, store_id } });
        if (disposed) return false;
        const next = snap.panels.find(p => p.id === id);
        if (next && valid(next) && pair(next) === pair(spec)) {
          if (!request.current() || owners.get(slot(spec)) !== view || !select(view, next)) {
            if (writable() && snap.writable !== false) {
              try {
                const undo = await write({ action: "update", id, data: { ...next.data, store_id: identity(panel) } });
                if (!disposed) bridge.apply(undo);
                return false;
              } catch {
                // Reconcile the confirmed server state if undo also failed.
              }
            }
            bridge.apply(snap);
            return false;
          }
        }
        bridge.apply(snap);
        if (!request.canFocus() || owners.get(slot(spec)) !== view || pair(view.spec) !== pair(spec)) return false;
      } else if (!select(view, spec)) return false;
    }
    return request.current() && reveal(view);
  }

  function open(spec: DockSpec, mode: Mode, explicit: boolean): Promise<boolean> {
    const target = valid(spec) && targets.get(pair(spec));
    if (!target || (mode !== "drawer" && mode !== "global")) return Promise.resolve(false);
    const copy = { ...spec, title: spec.title ?? target.spec.title, data: { ...target.spec.data, ...spec.data } } as DockSpec;
    const key = pair(spec);
    if (!explicit && last?.target === target && !last.key.startsWith("remove") && last.request.current()) return tail;
    const moving = explicit && (mode === "drawer" || owners.has(slot(spec)));
    return enqueue((moving ? "move:" : "open:") + mode + ":" + key, target,
      request => launch(copy, mode, explicit, request));
  }

  function removeGlobalPanel(value: DockSpec | string): Promise<boolean> {
    const byId = typeof value === "string";
    const record = byId ? bridge.panels().find(p => p.id === value) : value;
    const target = record && valid(record) ? targets.get(pair(record)) : undefined;
    if (!byId && !target) return Promise.resolve(false);
    return enqueue(byId ? "remove-id:" + value : "remove:" + pair(value), target, async request => {
      const panel = byId ? bridge.panels().find(p => p.id === value && handles(p.kind)) : catalog().get(slot(value));
      if (byId && !panel) return false;
      const view = byId ? panel && valid(panel) && owners.get(slot(panel)) : owners.get(slot(value));
      if (!byId && (!view || pair(view.spec) !== pair(value))) return false;
      const live = view && (!byId || (view.host.mode === "global" && view.host.panel.id === value)) ? view : undefined;
      if (live?.host.mode !== "drawer" && !writable()) return false;
      if (live) {
        if (!live.life.canTransfer() || (live.adapter.closing && await live.adapter.closing(live.handle) !== true)) return false;
        if (!request.current() || owners.get(slot(live.spec)) !== live || !live.life.canTransfer()) return false;
        if (live.host.mode === "drawer") {
          destroy(live);
          return true;
        }
      }
      if (!panel || !writable() || !bridge.panels().some(p => p.id === panel.id)) return false;
      const snap = await write({ action: "remove", id: panel.id });
      if (!disposed) bridge.apply(snap);
      return request.current() && !snap.panels.some(p => p.id === panel.id);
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
          const ok = ready() && await open(target.spec, "global", false);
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
    handles, intercept, reconcile, syncVisibility, suspend,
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
    dispose() {
      if (disposed) return;
      disposed = true;
      suspend();
      for (const target of targets.values()) target.unregister();
      for (const view of owners.values()) destroy(view);
      adapters.clear();
    },
  };
}

if (typeof window !== "undefined") window.createGlobalDocking = createGlobalDocking;
