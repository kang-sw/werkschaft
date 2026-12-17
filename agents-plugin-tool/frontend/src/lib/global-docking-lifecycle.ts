import type { DockAdapter, DockHandle } from "./global-docking-contract.ts";
import { activityLeaseFor, type ActivityLeaseHandle, type ActivityLeaseRegistry } from "./activity-lease.ts";
import { residencyLedgerFor, type WsResidencyLedgerGlobal } from "./residency-ledger.ts";

type VisibilityWindow = Window & {
  IntersectionObserver?: typeof IntersectionObserver;
  MutationObserver?: typeof MutationObserver;
  wsTopVisible?: () => boolean;
};

type ResidencyReason = "docked" | "focus-ime" | "selection";

const RES_SURFACE = "other";

let lifecycleSeq = 0;

function isNodeInside(root: Node, node: Node | null | undefined): boolean {
  return Boolean(node && (root === node || root.contains(node)));
}

// The first mutation of each edge gives its original parent. Partition the
// final subtrees at those edges so moves cost no walk and nested edits count
// once, even if a removed subtree changed before observer delivery.
function nodeDelta(root: HTMLElement, records: MutationRecord[]): number {
  const before = new Map<Node, Node | null>();
  for (const record of records) {
    for (const node of record.removedNodes) if (!before.has(node)) before.set(node, record.target);
    for (const node of record.addedNodes) if (!before.has(node)) before.set(node, null);
  }
  let delta = 0;
  for (const [node, original] of before) {
    let parent = original;
    while (parent && parent !== root) parent = before.has(parent) ? before.get(parent)! : parent.parentNode;
    const inside = root.contains(node);
    if (inside === (parent === root)) continue;
    const stack = [node];
    while (stack.length) {
      const current = stack.pop()!;
      if (current.nodeType !== 11) delta += inside ? 1 : -1;
      const content = (current as HTMLTemplateElement).content;
      if (content?.nodeType === 11) stack.push(content);
      for (const child of current.childNodes) if (!before.has(child)) stack.push(child);
    }
  }
  return delta;
}

function hasActiveInputSelection(el: Element): boolean {
  const input = el as Partial<HTMLInputElement>;
  try {
    return (
      typeof input.selectionStart === "number" &&
      typeof input.selectionEnd === "number" &&
      input.selectionStart !== input.selectionEnd
    );
  } catch {
    // Reading selectionStart on non-text <input> types throws InvalidStateError.
    return false;
  }
}

function isDocumentVisible(win: Window, doc: Document): boolean {
  if (doc.documentElement?.hasAttribute("data-animation-paused")) return false;
  if (doc.hidden === true || doc.visibilityState === "hidden") {
    try {
      const topWin = win.top as VisibilityWindow | null;
      if (topWin && topWin !== win) {
        if (typeof topWin.wsTopVisible === "function") return Boolean(topWin.wsTopVisible());
        if (topWin.document && topWin.document.hidden === false) return true;
      }
      const visWin = win as VisibilityWindow;
      if (typeof visWin.wsTopVisible === "function") return Boolean(visWin.wsTopVisible());
    } catch {
      // Cross-origin top falls back to local document visibility.
    }
    return false;
  }
  return true;
}

function resolveIntersectionObserver(win: Window): typeof IntersectionObserver | undefined {
  const host = win as VisibilityWindow;
  if ("IntersectionObserver" in host) return host.IntersectionObserver;
  return typeof IntersectionObserver === "function" ? IntersectionObserver : undefined;
}

/**
 * Coordinates activity-gated observation, IntersectionObserver-gated renderer
 * hooks, IME transfer safety, and persistent residency protection for one
 * mounted global-docking handle across host transfers.
 */
export class DockLifecycle<H extends DockHandle = DockHandle> {
  private readonly win: Window;
  private readonly doc: Document;
  private readonly adapter: DockAdapter<H>;
  private readonly handle: H;
  private readonly owner: string;
  private readonly ledger: WsResidencyLedgerGlobal | null;
  private readonly leaseRegistry: ActivityLeaseRegistry | null;

  private activityLease: ActivityLeaseHandle | null = null;
  private reasons: ResidencyReason[] = [];
  private nodes = 0;

  private observer: IntersectionObserver | null = null;
  private observerEpoch = 0;
  private showEpoch = 0;

  private intentActive = false;
  private observing = false;
  private intersecting = false;
  private isShown = false;
  private releaseResume: (() => void) | null = null;

  private focused = false;
  private composing = false;
  private disposed = false;

  private readonly cleanups: Array<() => void> = [];

  constructor(win: Window, adapter: DockAdapter<H>, handle: H) {
    this.win = win;
    this.doc = win.document ?? handle.root.ownerDocument;
    this.adapter = adapter;
    this.handle = handle;
    this.owner = "global-dock:" + (++lifecycleSeq);
    this.ledger = residencyLedgerFor(win);
    this.leaseRegistry = activityLeaseFor(win);

    this.focused = isNodeInside(this.handle.root, this.doc.activeElement);
    this.attachListeners();
    if (this.ledger) this.trackNodes(this.ledger);
    this.syncProtection();

    if (this.leaseRegistry) {
      this.activityLease = this.leaseRegistry.register({
        owner: this.owner,
        surface: "docked",
        releaseCondition: "inactive, document hidden, or disposed",
        sessionScoped: false,
        active: false,
        isActive: () => !this.disposed && this.intentActive,
        onActive: () => this.beginObservation(),
        onSuspend: () => this.endObservation(),
      });
    }
  }

  /**
   * Updates explicit gallery/session/drawer eligibility (default false).
   * Toggling false -> true across a host switch restarts fresh observation.
   */
  setActive(active: boolean): void {
    if (this.disposed) return;
    // Session reset keeps persistent leases but clears surface keys, even
    // for retained views whose activity never changes during remount.
    if (this.ledger && !this.ledger.surfaceItemNodes(RES_SURFACE, this.owner)) {
      this.ledger.setSurfaceItemNodes(RES_SURFACE, this.owner, this.nodes);
    }
    const next = Boolean(active);
    if (next === this.intentActive) return;
    this.intentActive = next;
    if (this.activityLease) {
      this.activityLease.setActive(next, next ? "active" : "inactive");
      if (!next && (this.observing || this.isShown)) {
        this.endObservation();
      }
    } else {
      this.syncFallbackObservation();
    }
    if (next && !this.disposed) {
      this.syncProtection();
    }
  }

  /** Returns whether transferring or switching stores is safe (false while IME-composing or disposed). */
  canTransfer(): boolean {
    return !this.disposed && !this.composing;
  }

  /** Releases lifecycle listeners, observers, activity lease, and residency protection (does not unmount adapter). */
  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.intentActive = false;
    this.composing = false;
    this.focused = false;
    this.reasons = [];

    this.endObservation();

    const lease = this.activityLease;
    this.activityLease = null;
    if (lease) {
      try {
        lease.dispose("dispose");
      } catch (err) {
        this.reportError(err);
      }
    }

    while (this.cleanups.length > 0) {
      const fn = this.cleanups.pop();
      if (!fn) continue;
      try {
        fn();
      } catch (err) {
        this.reportError(err);
      }
    }

    if (this.ledger) {
      try {
        this.ledger.deleteSurfaceItemNodes(RES_SURFACE, this.owner);
        this.ledger.disposeOwner(this.owner);
      } catch (err) {
        this.reportError(err);
      }
    }
  }

  // Structural bookkeeping follows the retained root across hosts. It
  // never wakes a renderer or schedules work while the view is hidden.
  private trackNodes(ledger: WsResidencyLedgerGlobal): void {
    const root = this.handle.root;
    this.nodes = ledger.countDomNodes(root);
    ledger.setSurfaceItemNodes(RES_SURFACE, this.owner, this.nodes);
    const Observer = (this.win as VisibilityWindow).MutationObserver;
    if (!Observer) return;
    const changes = new Observer(records => {
      if (this.disposed) return;
      const delta = nodeDelta(root, records);
      if (!delta) return;
      this.nodes += delta;
      ledger.setSurfaceItemNodes(RES_SURFACE, this.owner, this.nodes);
      this.publishLeases();
    });
    changes.observe(root, { childList: true, subtree: true });
    this.cleanups.push(() => changes.disconnect());
  }

  private attachListeners(): void {
    const root = this.handle.root;
    this.listen(root, "focusin", () => {
      if (this.disposed) return;
      this.focused = true;
      this.syncProtection();
    }, true);
    this.listen(root, "focusout", (event) => {
      if (this.disposed) return;
      const ev = event as FocusEvent;
      const related = ev.relatedTarget as Node | null;
      const target = ev.target as Node | null;
      this.focused = related
        ? isNodeInside(root, related)
        : Boolean(this.doc.activeElement && this.doc.activeElement !== target && isNodeInside(root, this.doc.activeElement));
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
    this.listen(root, "select", () => {
      if (this.disposed) return;
      this.syncProtection();
    }, true);

    if (!this.leaseRegistry) {
      const onVisibility = () => {
        if (!this.disposed) this.syncFallbackObservation();
      };
      this.listen(this.doc, "visibilitychange", onVisibility);
      this.listen(this.doc, "ws-page-visibility", onVisibility);
    }

    this.listen(this.doc, "selectionchange", () => {
      if (this.disposed) return;
      if (!this.intentActive && !this.focused && !this.composing && !this.reasons.includes("selection")) return;
      this.syncProtection();
    });
  }

  private listen(
    target: EventTarget,
    type: string,
    fn: EventListener,
    options?: boolean | AddEventListenerOptions,
  ): void {
    target.addEventListener(type, fn, options);
    this.cleanups.push(() => target.removeEventListener(type, fn, options));
  }

  private syncFallbackObservation(): void {
    if (!this.disposed && this.intentActive && isDocumentVisible(this.win, this.doc)) {
      this.beginObservation();
    } else {
      this.endObservation();
    }
  }

  private canShow(): boolean {
    return !this.disposed && this.intentActive && this.observing && this.intersecting;
  }

  private beginObservation(): void {
    if (this.disposed || !this.intentActive || this.observing) return;
    this.observing = true;
    this.intersecting = false;
    const epoch = ++this.observerEpoch;

    const IO = resolveIntersectionObserver(this.win);
    if (!IO) {
      this.intersecting = true;
      this.show();
      return;
    }

    let observer: IntersectionObserver;
    observer = new IO((entries) => {
      if (this.disposed || !this.observing || epoch !== this.observerEpoch || observer !== this.observer) {
        return;
      }
      let matched = false;
      let next = this.intersecting;
      for (const entry of entries) {
        if (entry && (entry.target == null || entry.target === this.handle.root)) {
          next = Boolean(entry.isIntersecting);
          matched = true;
        }
      }
      if (!matched) return;
      this.intersecting = next;
      if (this.canShow()) this.show();
      else this.hide();
    });
    this.observer = observer;
    try {
      observer.observe(this.handle.root);
    } catch (err) {
      if (this.observer === observer) {
        this.observer = null;
        try {
          observer.disconnect();
        } catch {
          // Ignore secondary disconnect failure on invalid root.
        }
      }
      this.reportError(err);
    }
  }

  private endObservation(): void {
    this.observing = false;
    this.observerEpoch++;
    this.intersecting = false;
    const observer = this.observer;
    this.observer = null;
    if (observer) {
      try {
        observer.disconnect();
      } catch (err) {
        this.reportError(err);
      }
    }
    this.hide();
  }

  private show(): void {
    if (this.isShown || !this.canShow()) return;
    const epoch = ++this.showEpoch;
    this.isShown = true;
    try {
      this.adapter.shown(this.handle);
    } catch (err) {
      this.reportError(err);
      if (this.showEpoch === epoch) this.isShown = false;
      return;
    }
    if (this.showEpoch !== epoch) return;
    if (!this.isShown || !this.canShow()) {
      this.hide();
      return;
    }

    let release: (() => void) | undefined;
    try {
      release = this.adapter.resume(this.handle);
    } catch (err) {
      this.reportError(err);
      if (this.showEpoch === epoch) this.hide();
      return;
    }
    const validRelease = typeof release === "function" ? release : null;
    if (this.showEpoch !== epoch || !this.isShown || !this.canShow()) {
      if (validRelease) {
        try {
          validRelease();
        } catch (err) {
          this.reportError(err);
        }
      }
      if (this.showEpoch === epoch) this.hide();
      return;
    }
    this.releaseResume = validRelease;
  }

  private hide(): void {
    this.showEpoch++;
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

  private hasSelectionInside(blurringTarget?: Node | null): boolean {
    const root = this.handle.root;
    const active = this.doc.activeElement;
    if (active && active !== blurringTarget && isNodeInside(root, active) && hasActiveInputSelection(active)) {
      return true;
    }

    const sel = this.win.getSelection?.() ?? this.doc.getSelection?.();
    if (!sel || sel.isCollapsed) return false;
    if (isNodeInside(root, sel.anchorNode) || isNodeInside(root, sel.focusNode)) return true;

    for (let i = 0; i < sel.rangeCount; i++) {
      try {
        const range = sel.getRangeAt(i);
        if (
          range &&
          !range.collapsed &&
          (isNodeInside(root, range.startContainer) ||
            isNodeInside(root, range.endContainer) ||
            range.intersectsNode(root))
        ) {
          return true;
        }
      } catch {
        // Ignore invalid or detached range objects.
      }
    }
    return false;
  }

  private syncProtection(blurringTarget?: Node | null): void {
    if (!this.ledger || this.disposed) return;

    const reasons: ResidencyReason[] = ["docked"];
    if (this.composing || this.focused) reasons.push("focus-ime");
    if (this.hasSelectionInside(blurringTarget)) reasons.push("selection");

    if (reasons.join("|") === this.reasons.join("|")) return;
    this.reasons = reasons;
    this.publishLeases();
  }

  private publishLeases(): void {
    if (!this.ledger || this.disposed) return;
    try {
      this.ledger.syncOwnerLeases(
        this.owner,
        RES_SURFACE,
        this.reasons.map(reason => ({ reason, nodes: this.nodes, persistent: true })),
      );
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
