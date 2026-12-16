import type { DockAdapter, DockHandle } from "./global-docking-contract.ts";
import { activityLeaseFor, type ActivityLeaseHandle, type ActivityLeaseRegistry } from "./activity-lease.ts";
import { residencyLedgerFor, type ResidencyLeaseHandle, type WsResidencyLedgerGlobal } from "./residency-ledger.ts";

type IntersectionObserverHost = Window & {
  IntersectionObserver?: typeof IntersectionObserver;
};

type ResidencyReason = "docked" | "focus-ime" | "selection";

const RES_SURFACE = "other";

let lifecycleSeq = 0;

function isNodeInside(root: Node | null | undefined, node: Node | null | undefined): boolean {
  if (!root || !node) return false;
  if (root === node) return true;
  if (typeof root.contains === "function") {
    try {
      return root.contains(node);
    } catch {
      return false;
    }
  }
  for (let cur: Node | null = node.parentNode; cur; cur = cur.parentNode) {
    if (cur === root) return true;
  }
  return false;
}

function resolveIntersectionObserver(win: Window): typeof IntersectionObserver | null {
  const host = win as IntersectionObserverHost;
  if (host && "IntersectionObserver" in host) {
    return typeof host.IntersectionObserver === "function" ? host.IntersectionObserver : null;
  }
  return typeof IntersectionObserver === "function" ? IntersectionObserver : null;
}

/**
 * Coordinates visibility, activity-lease suspension, and persistent residency
 * protection for a single mounted global-docking handle across host transfers.
 */
export class DockLifecycle<H extends DockHandle = DockHandle> {
  private readonly win: Window;
  private readonly doc: Document | null;
  private readonly adapter: DockAdapter<H>;
  private readonly handle: H;
  private readonly owner: string;
  private readonly ledger: WsResidencyLedgerGlobal | null;
  private readonly leaseRegistry: ActivityLeaseRegistry | null;

  private activityLease: ActivityLeaseHandle | null = null;
  private fallbackLeases = new Map<ResidencyReason, ResidencyLeaseHandle>();
  private lastProtectionKey = "";

  private observer: IntersectionObserver | null = null;
  private observerEpoch = 0;

  private intentActive = false;
  private intersecting = false;
  private isShown = false;
  private releaseResume: (() => void) | null = null;

  private focused = false;
  private composing = false;
  private disposed = false;

  private reconciling = false;
  private reconcileDirty = false;

  private readonly cleanups: Array<() => void> = [];

  constructor(win: Window, adapter: DockAdapter<H>, handle: H) {
    this.win = win;
    this.doc = win?.document ?? handle?.root?.ownerDocument ?? null;
    this.adapter = adapter;
    this.handle = handle;
    this.owner = "global-dock:" + (++lifecycleSeq);
    this.ledger = residencyLedgerFor(win);
    this.leaseRegistry = activityLeaseFor(win);

    this.focused = Boolean(this.doc?.activeElement && isNodeInside(this.handle.root, this.doc.activeElement));

    this.attachListeners();
    this.syncProtection();

    if (this.leaseRegistry) {
      this.activityLease = this.leaseRegistry.register({
        owner: this.owner,
        surface: "docked",
        releaseCondition: "inactive, document hidden, offscreen, or disposed",
        sessionScoped: false,
        deferSync: true,
        isActive: () => !this.disposed && this.intentActive && this.isDocVisible() && this.intersecting,
        onActive: () => {
          if (!this.disposed && this.intentActive && this.isDocVisible() && !this.observer) {
            this.startObserving({ resetIntersecting: false });
          }
          this.reconcile("lease-active");
        },
        onSuspend: () => {
          if (!this.disposed && this.intentActive && this.isDocVisible() && !this.isDocActive()) {
            this.stopObserving({ resetIntersecting: false });
          }
          this.reconcile("lease-suspend");
        },
      });
    }
  }

  /**
   * Updates explicit gallery/session/drawer eligibility (default false).
   * Toggling false -> true across a host switch re-evaluates observation.
   */
  setActive(active: boolean): void {
    if (this.disposed) return;
    const next = Boolean(active);
    if (next === this.intentActive) return;
    this.intentActive = next;
    if (next) {
      if (this.isDocVisible() && this.isDocActive()) {
        this.startObserving({ resetIntersecting: true });
      } else {
        this.stopObserving({ resetIntersecting: true });
      }
    } else {
      this.stopObserving({ resetIntersecting: true });
    }
    this.reconcile(next ? "active" : "inactive");
  }

  /** Returns whether transferring or switching stores is safe (false while IME-composing or disposed). */
  canTransfer(): boolean {
    return !this.disposed && !this.composing;
  }

  /** Releases lifecycle listeners, observers, activity leases, and residency protection (does not unmount adapter). */
  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.intentActive = false;
    this.composing = false;
    this.focused = false;

    this.stopObserving({ resetIntersecting: true });
    this.hide();

    while (this.cleanups.length > 0) {
      const fn = this.cleanups.pop();
      if (!fn) continue;
      try {
        fn();
      } catch (err) {
        this.reportError(err);
      }
    }

    const lease = this.activityLease;
    this.activityLease = null;
    if (lease) {
      try {
        lease.dispose("dispose");
      } catch (err) {
        this.reportError(err);
      }
    }

    this.releaseAllResidencyLeases();
  }

  private attachListeners(): void {
    const root = this.handle?.root;
    if (root && typeof root.addEventListener === "function") {
      this.listen(root, "focusin", () => {
        if (this.disposed) return;
        this.focused = true;
        this.syncProtection();
      }, true);
      this.listen(root, "focusout", (event) => {
        if (this.disposed) return;
        const ev = event as FocusEvent | undefined;
        const related = (ev?.relatedTarget as Node | null | undefined) ?? null;
        const target = (ev?.target as Node | null | undefined) ?? null;
        if (related && isNodeInside(root, related)) {
          this.focused = true;
        } else {
          const active = this.doc?.activeElement ?? null;
          this.focused = Boolean(active && active !== target && isNodeInside(root, active));
        }
        this.syncProtection(target);
      }, true);
      this.listen(root, "compositionstart", () => {
        if (this.disposed) return;
        this.composing = true;
        this.syncProtection();
      }, true);
      const onCompositionEnd = () => {
        if (this.disposed) return;
        this.composing = false;
        this.syncProtection();
      };
      this.listen(root, "compositionend", onCompositionEnd, true);
      this.listen(root, "compositioncancel", onCompositionEnd, true);
    }

    const doc = this.doc;
    if (doc && typeof doc.addEventListener === "function") {
      const onVisibility = () => {
        if (this.disposed) return;
        if (!this.isDocVisible()) {
          this.stopObserving({ resetIntersecting: false });
        } else if (this.intentActive && this.isDocActive()) {
          this.startObserving({ resetIntersecting: false });
        }
        this.reconcile("visibility");
      };
      this.listen(doc, "visibilitychange", onVisibility);
      this.listen(doc, "ws-page-visibility", onVisibility);
      this.listen(doc, "selectionchange", () => {
        if (this.disposed) return;
        this.syncProtection();
      });
    }
  }

  private listen(
    target: EventTarget,
    type: string,
    fn: EventListener,
    options?: boolean | AddEventListenerOptions,
  ): void {
    target.addEventListener(type, fn, options);
    this.cleanups.push(() => {
      if (typeof target.removeEventListener === "function") {
        target.removeEventListener(type, fn, options);
      }
    });
  }

  private isDocVisible(): boolean {
    const doc = this.doc;
    if (!doc) return true;
    const root = doc.documentElement;
    if (root && typeof root.hasAttribute === "function" && root.hasAttribute("data-animation-paused")) {
      return false;
    }
    if (doc.hidden === true || doc.visibilityState === "hidden") {
      return false;
    }
    return true;
  }

  private isDocActive(): boolean {
    if (!this.leaseRegistry) return true;
    try {
      return this.leaseRegistry.isDocumentActive();
    } catch {
      return true;
    }
  }

  private canShowNow(): boolean {
    return (
      !this.disposed &&
      this.intentActive &&
      this.isDocVisible() &&
      this.isDocActive() &&
      this.intersecting
    );
  }

  private startObserving(opts: { resetIntersecting: boolean }): void {
    if (this.disposed) return;
    if (opts.resetIntersecting) {
      this.intersecting = false;
    }
    if (this.observer) return;

    const IO = resolveIntersectionObserver(this.win);
    if (!IO) {
      this.intersecting = true;
      return;
    }

    const epoch = ++this.observerEpoch;
    let observer: IntersectionObserver | null = null;
    observer = new IO((entries) => {
      if (this.disposed || epoch !== this.observerEpoch || observer !== this.observer) return;
      let matched = false;
      let nextIntersecting = this.intersecting;
      for (let i = 0; i < entries.length; i++) {
        const entry = entries[i];
        if (!entry) continue;
        if (entry.target === undefined || entry.target === null || entry.target === this.handle.root) {
          nextIntersecting = Boolean(entry.isIntersecting);
          matched = true;
        }
      }
      if (!matched) return;
      this.intersecting = nextIntersecting;
      this.reconcile("intersection");
    });
    this.observer = observer;
    try {
      observer.observe(this.handle.root);
    } catch (err) {
      if (this.observer === observer) {
        this.observer = null;
      }
      this.reportError(err);
    }
  }

  private stopObserving(opts: { resetIntersecting: boolean }): void {
    this.observerEpoch++;
    const observer = this.observer;
    this.observer = null;
    if (opts.resetIntersecting) {
      this.intersecting = false;
    }
    if (observer) {
      try {
        observer.disconnect();
      } catch (err) {
        this.reportError(err);
      }
    }
  }

  private reconcile(reason: string): void {
    if (this.reconciling) {
      this.reconcileDirty = true;
      return;
    }
    this.reconciling = true;
    try {
      do {
        this.reconcileDirty = false;
        if (this.disposed) {
          this.hide();
          continue;
        }
        const lease = this.activityLease;
        if (lease && typeof lease.sync === "function") {
          lease.sync(reason);
        }
        const leaseActive = lease ? lease.isActive() : true;
        if (this.canShowNow() && leaseActive) {
          this.show();
        } else {
          this.hide();
        }
      } while (this.reconcileDirty && !this.disposed);
    } finally {
      this.reconciling = false;
    }
  }

  private show(): void {
    if (this.isShown || this.disposed) return;
    this.isShown = true;
    try {
      this.adapter.shown(this.handle);
    } catch (err) {
      this.reportError(err);
      return;
    }
    if (!this.isShown || !this.canShowNow()) return;

    let release: (() => void) | undefined;
    try {
      release = this.adapter.resume(this.handle);
    } catch (err) {
      this.reportError(err);
      return;
    }
    if (typeof release !== "function") return;
    if (!this.isShown || !this.canShowNow()) {
      try {
        release();
      } catch (err) {
        this.reportError(err);
      }
      return;
    }
    this.releaseResume = release;
  }

  private hide(): void {
    const wasShown = this.isShown;
    const release = this.releaseResume;
    this.isShown = false;
    this.releaseResume = null;
    if (release) {
      try {
        release();
      } catch (err) {
        this.reportError(err);
      }
    }
    if (wasShown) {
      try {
        this.adapter.hidden(this.handle);
      } catch (err) {
        this.reportError(err);
      }
    }
  }

  private hasFocusOrIme(blurringTarget?: Node | null): boolean {
    if (this.composing || this.focused) return true;
    const active = this.doc?.activeElement ?? null;
    if (!active || active === blurringTarget) return false;
    return isNodeInside(this.handle.root, active);
  }

  private hasSelectionInside(): boolean {
    const doc = this.doc;
    let sel: Selection | null = null;
    try {
      if (typeof this.win?.getSelection === "function") {
        sel = this.win.getSelection();
      } else if (doc && typeof doc.getSelection === "function") {
        sel = doc.getSelection();
      }
    } catch {
      return false;
    }
    if (!sel) return false;
    if (sel.isCollapsed === true) return false;

    const root = this.handle.root;
    if (isNodeInside(root, sel.anchorNode) || isNodeInside(root, sel.focusNode)) {
      if (sel.isCollapsed === false) return true;
      if (typeof sel.rangeCount === "number" && sel.rangeCount > 0 && typeof sel.getRangeAt === "function") {
        try {
          const first = sel.getRangeAt(0);
          if (first && first.collapsed === false) return true;
        } catch {
          return false;
        }
      }
      return sel.anchorNode !== sel.focusNode || sel.anchorOffset !== sel.focusOffset;
    }

    if (typeof sel.rangeCount === "number" && typeof sel.getRangeAt === "function") {
      for (let i = 0; i < sel.rangeCount; i++) {
        try {
          const range = sel.getRangeAt(i);
          if (!range || range.collapsed) continue;
          if (
            isNodeInside(root, range.startContainer) ||
            isNodeInside(root, range.endContainer) ||
            (typeof range.intersectsNode === "function" && range.intersectsNode(root))
          ) {
            return true;
          }
        } catch {
          // Ignore detached or invalid range objects.
        }
      }
    }
    return false;
  }

  private syncProtection(blurringTarget?: Node | null): void {
    const ledger = this.ledger;
    if (!ledger || this.disposed) return;

    const reasons: ResidencyReason[] = ["docked"];
    if (this.hasFocusOrIme(blurringTarget)) reasons.push("focus-ime");
    if (this.hasSelectionInside()) reasons.push("selection");

    const key = reasons.join("|");
    if (key === this.lastProtectionKey) return;
    this.lastProtectionKey = key;

    try {
      if (typeof ledger.syncOwnerLeases === "function") {
        ledger.syncOwnerLeases(
          this.owner,
          RES_SURFACE,
          reasons.map((reason) => ({ reason, persistent: true })),
        );
        return;
      }
      const wanted = new Set<ResidencyReason>(reasons);
      for (const [reason, handle] of this.fallbackLeases) {
        if (!wanted.has(reason)) {
          this.fallbackLeases.delete(reason);
          handle.release();
        }
      }
      for (const reason of reasons) {
        const existing = this.fallbackLeases.get(reason);
        if (existing && existing.active()) continue;
        this.fallbackLeases.set(
          reason,
          ledger.acquireLease({
            id: `${RES_SURFACE}:${this.owner}:${reason}`,
            owner: this.owner,
            surface: RES_SURFACE,
            reason,
            persistent: true,
          }),
        );
      }
    } catch (err) {
      this.reportError(err);
    }
  }

  private releaseAllResidencyLeases(): void {
    const ledger = this.ledger;
    this.lastProtectionKey = "";
    for (const handle of this.fallbackLeases.values()) {
      try {
        handle.release();
      } catch (err) {
        this.reportError(err);
      }
    }
    this.fallbackLeases.clear();
    if (!ledger) return;
    try {
      if (typeof ledger.syncOwnerLeases === "function") {
        ledger.syncOwnerLeases(this.owner, RES_SURFACE, []);
      }
      if (typeof ledger.disposeOwner === "function") {
        ledger.disposeOwner(this.owner);
      } else if (typeof ledger.releaseOwner === "function") {
        ledger.releaseOwner(this.owner);
      }
    } catch (err) {
      this.reportError(err);
    }
  }

  private reportError(err: unknown): void {
    try {
      const con = (this.win as (Window & { console?: Console }) | null | undefined)?.console ?? console;
      con?.error?.("DockLifecycle error", err);
    } catch {
      // Ignore logging errors on torn-down windows.
    }
  }
}
