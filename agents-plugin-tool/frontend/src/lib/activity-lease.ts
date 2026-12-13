// Typed bridge to the per-document visibility and activity-lease registry.
//
// Every document that runs dashboard, companion, or whiteboard scripts installs
// exactly one registry (the classic-script activity-lease fragment) alongside
// the layout scheduler and publishes it as `window.wsActivityLease`.
//
// Each surface registers an activity lease with an explicit release condition.
// When the document/frame hides or the surface closes, becomes off-screen, or
// opts out, its lease suspends managed observers/listeners/timers and invokes
// `onSuspend` so inactive surfaces execute 0 recurring callbacks.

/** Shared owner identifiers coordinated across activity and residency leases. */
export const SHARED_LEASE_OWNERS = {
  openAsk: "open-ask",
  docked: "docked",
  terminal: "terminal",
} as const;

export type ActivityResourceKind = "raf" | "timers" | "observers" | "listeners";

export interface ActivityResourceCounts {
  readonly raf?: number;
  readonly timers?: number;
  readonly observers?: number;
  readonly listeners?: number;
}

export interface ActivityLeaseEventMeta {
  readonly reason: string;
  readonly suspendedMs: number;
  readonly lease: ActivityLeaseHandle;
}

export interface ObservableTarget {
  observe(target: Element | Node, options?: unknown): void;
  unobserve?(target: Element | Node): void;
  disconnect(): void;
}

export interface EventTargetLike {
  addEventListener(type: string, listener: EventListenerOrEventListenerObject, options?: boolean | AddEventListenerOptions): void;
  removeEventListener(type: string, listener: EventListenerOrEventListenerObject, options?: boolean | EventListenerOptions): void;
}

export interface ActivityLeaseSpec {
  readonly owner: string;
  readonly surface?: string;
  readonly releaseCondition: string;
  readonly active?: boolean;
  readonly isActive?: () => boolean;
  readonly ignoreDocumentVisibility?: boolean;
  readonly sessionScoped?: boolean;
  readonly cancelScheduler?: boolean;
  readonly deferSync?: boolean;
  readonly onActive?: (meta: ActivityLeaseEventMeta) => void;
  readonly onSuspend?: (meta: ActivityLeaseEventMeta) => void;
  readonly onChange?: (active: boolean, meta: ActivityLeaseEventMeta) => void;
  readonly onDispose?: (meta: ActivityLeaseEventMeta) => void;
}

export interface ActivityLeaseHandle {
  readonly id: string;
  readonly owner: string;
  readonly surface: string;
  readonly releaseCondition: string;
  isActive(): boolean;
  isSurfaceActive(): boolean;
  isDisposed(): boolean;
  setActive(active: boolean, reason?: string): boolean;
  sync(reason?: string): boolean;
  setResources(counts: ActivityResourceCounts): void;
  setCount(kind: ActivityResourceKind, value: number): void;
  addListener(
    target: EventTargetLike,
    type: string,
    fn: EventListenerOrEventListenerObject,
    opts?: boolean | AddEventListenerOptions,
  ): () => void;
  observe(observer: ObservableTarget, target: Element | Node, opts?: unknown): () => void;
  setTimeout(fn: () => void, delay?: number): () => void;
  setInterval(fn: () => void, delay?: number): () => void;
  suspendManaged(): void;
  release(reason?: string): void;
  dispose(reason?: string): void;
}

export interface ActivityLeaseEntrySnapshot {
  readonly id: string;
  readonly surface: string;
  readonly releaseCondition: string;
  readonly active: boolean;
  readonly surfaceActive: boolean;
  readonly ignoreDocumentVisibility: boolean;
  readonly raf: number;
  readonly timers: number;
  readonly observers: number;
  readonly listeners: number;
}

export interface ActivityLeaseTotals {
  readonly leases: number;
  readonly activeLeases: number;
  readonly raf: number;
  readonly timers: number;
  readonly observers: number;
  readonly listeners: number;
}

export interface ActivityLeaseOwnerSnapshot extends ActivityLeaseTotals {
  readonly entries: readonly ActivityLeaseEntrySnapshot[];
}

export interface ActivityLeaseSnapshot {
  readonly version: number;
  readonly documentActive: boolean;
  readonly visibilityState: "visible" | "hidden" | "paused";
  readonly totals: ActivityLeaseTotals;
  readonly owners: Readonly<Record<string, ActivityLeaseOwnerSnapshot>>;
}

export interface ActivityLeaseRegistry {
  readonly version: number;
  register(spec: ActivityLeaseSpec): ActivityLeaseHandle;
  releaseOwner(owner: string, reason?: string): number;
  setDocumentActive(active: boolean, reason?: string): boolean;
  isDocumentActive(): boolean;
  syncVisibility(reason?: string): boolean;
  resetSession(reason?: string): void;
  snapshot(): ActivityLeaseSnapshot;
  diagnostics(): ActivityLeaseSnapshot;
}

export type WsActivityLeaseGlobal = ActivityLeaseRegistry;

type ActivityLeaseHost = { wsActivityLease?: WsActivityLeaseGlobal | null } | null | undefined;

/**
 * The activity-lease registry installed in `win`'s document, or null when that
 * document has none (cross-origin, torn down, or outside dashboard/whiteboard).
 */
export function activityLeaseFor(win: ActivityLeaseHost | Window): ActivityLeaseRegistry | null {
  let raw: WsActivityLeaseGlobal | null | undefined;
  try {
    raw = (win as ActivityLeaseHost)?.wsActivityLease;
  } catch {
    return null; // cross-origin window access throws
  }
  if (!raw || typeof raw.register !== "function" || typeof raw.snapshot !== "function") return null;
  const g = raw;
  return {
    version: g.version,
    register: spec => g.register(spec),
    releaseOwner: (owner, reason) => g.releaseOwner(owner, reason),
    setDocumentActive: (active, reason) => g.setDocumentActive(active, reason),
    isDocumentActive: () => g.isDocumentActive(),
    syncVisibility: reason => g.syncVisibility(reason),
    resetSession: reason => g.resetSession(reason),
    snapshot: () => g.snapshot(),
    diagnostics: () => g.diagnostics(),
  };
}

/**
 * Clamp a resumed simulation step so waking after a hidden/suspended period
 * never produces a catch-up animation burst.
 */
export function clampWakeDelta(elapsedMs: number, maxMs: number): number {
  if (!Number.isFinite(elapsedMs) || elapsedMs <= 0) return 0;
  if (!Number.isFinite(maxMs) || maxMs <= 0) return 0;
  return elapsedMs > maxMs ? maxMs : elapsedMs;
}
