import type { DockHandle, DockHost, DockKind, DockMenuItem, DockPanel, DockSpec, GlobalDocking } from "./lib/global-docking-contract.ts";
import { installTasksDocking } from "./lib/tasks-docking.ts";
import { installTrackerDocking } from "./lib/tracker-docking.ts";
import { DockLifecycle } from "./lib/global-docking-lifecycle.ts";
import { residencyLedgerFor } from "./lib/residency-ledger.ts";
import {
  cleanup,
  createDockTransferOps,
  createDockWriteChannel,
  drawerSpec,
  handles,
  identity,
  isValidAdapter,
  pair,
  pickerId,
  release,
  selectCatalogPanels,
  slot,
  valid,
} from "./lib/global-docking-helpers.ts";
import type {
  Adapter,
  GlobalDockingBridge,
  Live,
  Mode,
  Panel,
  Picker,
  Request,
  Snapshot,
  Target,
} from "./lib/global-docking-helpers.ts";
export type { GlobalDockingBridge } from "./lib/global-docking-helpers.ts";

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

declare global {
  interface Window {
    createGlobalDocking?: typeof createGlobalDocking;
    WsGalLaunch?: Picker;
  }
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

  const catalog = () => selectCatalogPanels(bridge.panels(), owners);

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

  const { intercept, write } = createDockWriteChannel(bridge, () => disposed);
  const { reveal, transfer, float, dock } = createDockTransferOps({
    bridge,
    owners,
    targets,
    allowed,
    writable,
    isDisposed: () => disposed,
    availableSlots: () => availableSlots,
    catalog,
    syncVisibility,
    menuChanged,
    afterComposition,
    select,
    mountDeferred,
    write,
  });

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
        id, kind: spec.kind, label: spec.title || adapter.pickerLabel || identity(spec), icon: adapter.icon,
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
      if (!isValidAdapter(kind, adapter)) return false;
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
  window.installTasksDocking = installTasksDocking;
}
