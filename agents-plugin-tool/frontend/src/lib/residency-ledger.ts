// Typed bridge to the per-document DOM residency ledger.
//
// Every document that runs dashboard or whiteboard scripts installs one ledger
// (the classic-script residency-ledger fragment right beside layout-phase.js)
// and publishes it as `window.wsResidencyLedger`. Surfaces report connected DOM
// counts, transient detached transition/template nodes, byte-counted caches,
// mounted doc-frames, and reasoned protection leases through this shared
// singleton so total document residency stays bounded across board, whiteboard
// history, conversation, probes, and frames.

export type ResidencySurface = "board" | "whiteboard" | "conversation" | "probes" | "frames" | "other";

export type ProtectionReason =
  | "focus-ime"
  | "selection"
  | "open-ask"
  | "terminal"
  | "docked"
  | "nav-transaction"
  | "palette"
  | "maximized"
  | "overview-live"
  | "pinned"
  | "viewport";

export interface ResidencyLimits {
  readonly connectedNodes: number;
  readonly detachedNodes: number;
  readonly transitionNodes: number;
  readonly cacheBytes: number;
  readonly frames: number;
  readonly whiteboardRows: number;
  readonly convoEntries: number;
}

export interface ResidencyLeaseSpec {
  readonly id?: string;
  readonly owner: string;
  readonly surface: ResidencySurface | string;
  readonly reason: ProtectionReason | string;
  readonly nodes?: number;
  readonly frames?: number;
  readonly persistent?: boolean;
  readonly meta?: Record<string, unknown> | null;
}

export interface ResidencyLeaseHandle {
  readonly id: string;
  readonly owner: string;
  readonly surface: string;
  readonly reason: string;
  active(): boolean;
  update(patch: Partial<Omit<ResidencyLeaseSpec, "id" | "owner">>): ResidencyLeaseHandle;
  release(): boolean;
}

export interface ResidencyLeaseSnapshot {
  readonly id: string;
  readonly owner: string;
  readonly surface: string;
  readonly reason: string;
  readonly nodes: number;
  readonly frames: number;
  readonly persistent: boolean;
  readonly meta: Record<string, unknown> | null;
}

export interface ResidencyExhaustionState {
  readonly connected: boolean;
  readonly protectedNodes: boolean;
  readonly frames: boolean;
  readonly protectedFrames: boolean;
  readonly any: boolean;
  readonly autoExpandPaused: boolean;
}

export interface ResidencySnapshot {
  readonly version: number;
  readonly limits: ResidencyLimits;
  readonly connectedNodes: {
    readonly total: number;
    readonly board: number;
    readonly whiteboard: number;
    readonly conversation: number;
    readonly probes: number;
    readonly other: number;
    readonly document: number | null;
  };
  readonly detachedNodes: {
    readonly total: number;
    readonly transitions: number;
    readonly templates: number;
    readonly byTransition: Record<string, number>;
    readonly byTemplate: Record<string, number>;
  };
  readonly cachedBytes: {
    readonly total: number;
    readonly board: number;
    readonly whiteboard: number;
    readonly conversation: number;
    readonly other: number;
    /** Bytes held by never-dropped caches; droppable caches budget against the rest. */
    readonly nonDroppable: number;
    readonly entries: {
      readonly total: number;
      readonly board: number;
      readonly whiteboard: number;
      readonly conversation: number;
      readonly other: number;
    };
  };
  readonly protectedResidency: {
    readonly leaseCount: number;
    readonly nodes: number;
    readonly frames: number;
    readonly byReason: Record<string, { readonly leases: number; readonly nodes: number; readonly frames: number }>;
    readonly bySurface: Record<string, { readonly leases: number; readonly owners: number; readonly nodes: number; readonly frames: number }>;
    readonly leases: readonly ResidencyLeaseSnapshot[];
  };
  readonly frames: {
    readonly mounted: number;
    readonly protected: number;
    readonly limit: number;
  };
  readonly exhaustion: ResidencyExhaustionState;
}

export interface ResidencyByteCacheOptions<T = unknown> {
  readonly name?: string;
  readonly maxBytes?: number;
  readonly droppable?: boolean;
  readonly preserveOnReset?: boolean;
  readonly isProtected?: (key: string, value: T) => boolean;
  readonly onDrop?: (key: string, value: T) => void;
}

export interface ResidencyByteCacheSetOptions {
  readonly bytes?: number;
  readonly owner?: string;
  readonly pinned?: boolean;
}

export interface ResidencyByteCache<T = unknown> {
  readonly name: string;
  readonly surface: string;
  get(key: string): T | undefined;
  peek(key: string): T | undefined;
  has(key: string): boolean;
  set(key: string, value: T, opts?: ResidencyByteCacheSetOptions): number;
  delete(key: string): boolean;
  clear(): void;
  bytes(): number;
  size(): number;
  keys(): string[];
  droppable(): boolean;
  setDroppable(flag: boolean): void;
  destroy(): void;
}

export interface WsResidencyLedgerGlobal {
  readonly version: number;
  readonly DEFAULT_LIMITS: ResidencyLimits;
  readonly PROTECTION_REASONS: readonly string[];
  readonly SHARED_OWNERS: { readonly openAsk: string; readonly docked: string; readonly terminal: string };
  limits(): ResidencyLimits;
  configure(partial: Partial<ResidencyLimits>): ResidencyLimits;
  resetLimits(): ResidencyLimits;
  countDomNodes(root: unknown): number;
  estimateBytes(val: unknown): number;
  setSurfaceNodes(surface: ResidencySurface | string, count: number): number;
  setSurfaceItemNodes(surface: ResidencySurface | string, itemKey: string, count: number): number;
  deleteSurfaceItemNodes(surface: ResidencySurface | string, itemKey: string): number;
  surfaceItemNodes(surface: ResidencySurface | string, itemKey: string): number;
  setFrameMounted(frameKey: string, mounted: boolean): number;
  setFramesMounted(count: number): number;
  beginTransition(key: string, nodesOrRoots: unknown): number;
  endTransition(key: string): number;
  clearTransitions(): void;
  setTemplateNodes(key: string, nodesOrRoots: unknown): number;
  clearTemplateNodes(key?: string): void;
  acquireLease(spec: ResidencyLeaseSpec): ResidencyLeaseHandle;
  releaseLease(id: string): boolean;
  releaseOwner(owner: string): number;
  releaseSurface(surface: string): number;
  syncOwnerLeases(owner: string, surface: ResidencySurface | string, specs: ReadonlyArray<string | Partial<ResidencyLeaseSpec>>): void;
  hasLease(owner: string, reason?: ProtectionReason | string): boolean;
  hasReason(reason: ProtectionReason | string): boolean;
  leasesFor(owner?: string): ResidencyLeaseSnapshot[];
  onDisposeOwner(fn: (owner: string) => void): () => void;
  disposeOwner(owner: string): number;
  onExhaustionChange(fn: (state: ResidencyExhaustionState) => void): () => void;
  createByteCache<T = unknown>(surface: ResidencySurface | string, opts?: ResidencyByteCacheOptions<T>): ResidencyByteCache<T>;
  isProtectedExhausted(surface?: ResidencySurface | string): boolean;
  canAutoExpand(surface?: ResidencySurface | string, estimatedNodes?: number, estimatedFrames?: number): boolean;
  exhaustionState(): ResidencyExhaustionState;
  resetSession(): void;
  snapshot(opts?: { measureDocument?: boolean }): ResidencySnapshot;
}

type LedgerHost = { wsResidencyLedger?: WsResidencyLedgerGlobal | null } | null | undefined;

/**
 * Returns the residency ledger installed in `win`'s document, or null when
 * unavailable (cross-origin, torn down, or non-dashboard/whiteboard document).
 */
export function residencyLedgerFor(win: LedgerHost | Window): WsResidencyLedgerGlobal | null {
  let raw: WsResidencyLedgerGlobal | null | undefined;
  try {
    raw = (win as LedgerHost)?.wsResidencyLedger;
  } catch {
    return null; // cross-origin window access throws
  }
  if (!raw || typeof raw.snapshot !== "function" || typeof raw.acquireLease !== "function") return null;
  return raw;
}

/** Pure policy helper: whether protected leases alone fill the ceiling. */
export function isSnapshotProtectedExhausted(snap: ResidencySnapshot, surface?: ResidencySurface): boolean {
  if (surface === "frames") return snap.exhaustion.protectedFrames;
  return snap.exhaustion.protectedNodes;
}

/** Pure policy helper: whether automatic optional expansion should pause. */
export function shouldPauseAutoExpand(snap: ResidencySnapshot, surface?: ResidencySurface): boolean {
  if (surface === "frames") return snap.exhaustion.frames || snap.exhaustion.autoExpandPaused;
  return snap.exhaustion.autoExpandPaused;
}
