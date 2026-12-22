// Top-window draft leave guard for external Chat/Mail drafts.
//
// The document-level hub registers one pull predicate per live owner and
// calls the returned release on teardown (final frame/controller disposal;
// a Dock/Float transfer keeps its registration, so coverage never gaps).
// Registration lands on the same-origin top window when one is reachable,
// so a frame-owned hub still protects the top-level leave; a standalone
// top window registers on itself, and a cross-origin top falls back to
// the registering window's own beforeunload.
//
// One removable beforeunload listener per top window pulls every live
// predicate at unload time instead of snapshotting answers at
// registration: a draft that appears after registration blocks, and one
// that settles (sent or discarded) stops blocking without re-registering.
// A predicate that throws cannot prove the window clean, so it counts as
// dirty. Predicates are memory-only closures over live views — nothing
// here reads or writes browser storage — and a release drops its
// predicate (and, for the last registrant, the listener plus the window
// surfaces below), so a torn-down frame leaks neither.

export type DraftDirtyPredicate = () => boolean;

// Minimal surface the top window exposes for the native-close path and
// for the hub's own hasUnsavedDrafts() aggregate.
export interface ExtDockHubDraftSurface {
  hasUnsavedDrafts(): boolean;
}

type GuardWindow = Window & Record<string, unknown>;
type BeforeUnloadListener = (event: BeforeUnloadEvent) => string | undefined;

interface DraftGuardRegistry {
  // Live predicates by function identity, with a refcount so registering
  // the same predicate twice (for example a transfer that re-registers
  // before releasing the old registration) needs both releases.
  counts: Map<DraftDirtyPredicate, number>;
  // The same predicates as a plain set, for classic-script readers that
  // only need to iterate function values.
  predicates: Set<DraftDirtyPredicate>;
  listener: BeforeUnloadListener;
  hasUnsavedDrafts: () => boolean;
  hubObject: Record<string, unknown> | null;
  hubCreated: boolean;
  hubAliasCreated: boolean;
  hubOriginal: (() => boolean) | undefined;
  hubWrapped: (() => boolean) | undefined;
  hubInstalledOurs: boolean;
}

// Shared with dashboard-lifecycle.js, which reads this registry from the
// classic-script side to answer wsNativeCloseReady(). Stored on the
// guard window itself so every module copy and same-origin frame sees
// the one registry (and the one listener) for that window.
const REGISTRY_KEY = 'wsExtDraftGuard';
const HUB_KEY = 'WsExtDockHub';
const HUB_ALIAS_KEY = 'ExtDockHub';

function pullPredicates(registry: DraftGuardRegistry): boolean {
  for (const predicate of registry.counts.keys()) {
    let dirty: unknown;
    try {
      dirty = predicate();
    } catch {
      return true;
    }
    if (dirty) return true;
  }
  return false;
}

function asRegistry(value: unknown): DraftGuardRegistry | null {
  if (!value || typeof value !== 'object') return null;
  const candidate = value as Partial<DraftGuardRegistry>;
  // Duck-typed, not instanceof: a registry created by a same-origin frame
  // bundle lives in that frame's realm, so its Map/Set fail instanceof
  // checks here.
  if (typeof candidate.hasUnsavedDrafts !== 'function' || typeof candidate.listener !== 'function') return null;
  const counts = candidate.counts as Map<DraftDirtyPredicate, number> | undefined;
  if (!counts || typeof counts.keys !== 'function' || typeof counts.get !== 'function') return null;
  return candidate as DraftGuardRegistry;
}

function registryOf(target: GuardWindow): DraftGuardRegistry | null {
  try {
    return asRegistry(target[REGISTRY_KEY]);
  } catch {
    return null;
  }
}

function pullRegistry(registry: DraftGuardRegistry): boolean {
  try {
    return registry.hasUnsavedDrafts() === true;
  } catch {
    return true;
  }
}

function guardWindowFor(win: Window): GuardWindow {
  let top: Window | null = null;
  try {
    top = win.top ?? null;
  } catch {
    top = null;
  }
  if (!top || top === win) return win as GuardWindow;
  try {
    // Same-origin probe: reading a custom property on a cross-origin
    // top window throws, as does touching its listener surface.
    void (top as GuardWindow)[REGISTRY_KEY];
    if (typeof top.addEventListener !== 'function') return win as GuardWindow;
    return top as GuardWindow;
  } catch {
    return win as GuardWindow;
  }
}

function createRegistry(): DraftGuardRegistry {
  let registry: DraftGuardRegistry;
  const listener: BeforeUnloadListener = (event) => {
    if (!pullPredicates(registry)) return undefined;
    event.preventDefault?.();
    event.returnValue = '';
    return '';
  };
  registry = {
    counts: new Map(),
    predicates: new Set(),
    listener,
    hasUnsavedDrafts: () => pullPredicates(registry),
    hubObject: null,
    hubCreated: false,
    hubAliasCreated: false,
    hubOriginal: undefined,
    hubWrapped: undefined,
    hubInstalledOurs: false,
  };
  return registry;
}

// Expose the aggregate on the guard window as WsExtDockHub (the dashboard
// naming for window surfaces) with ExtDockHub as an alias of the same
// object. A hub-provided object is augmented, never replaced: its own
// hasUnsavedDrafts keeps answering first, the registry pull joins it,
// and teardown restores whatever was there before.
function exposeHub(target: GuardWindow, registry: DraftGuardRegistry): void {
  try {
    const existing = target[HUB_KEY] as Record<string, unknown> | undefined;
    if (!existing || typeof existing !== 'object') {
      const hub: Record<string, unknown> = { hasUnsavedDrafts: registry.hasUnsavedDrafts };
      target[HUB_KEY] = hub;
      registry.hubObject = hub;
      registry.hubCreated = true;
      try {
        target[HUB_ALIAS_KEY] = hub;
        registry.hubAliasCreated = true;
      } catch {
        registry.hubAliasCreated = false;
      }
      return;
    }
    registry.hubObject = existing;
    const current: unknown = existing.hasUnsavedDrafts;
    if (current === registry.hasUnsavedDrafts || current === registry.hubWrapped) return;
    if (typeof current === 'function') {
      const original = current as () => boolean;
      const wrapped = (): boolean => {
        try {
          if (original.call(existing)) return true;
        } catch {
          return true;
        }
        return pullPredicates(registry);
      };
      registry.hubOriginal = original;
      registry.hubWrapped = wrapped;
      existing.hasUnsavedDrafts = wrapped;
    } else {
      existing.hasUnsavedDrafts = registry.hasUnsavedDrafts;
      registry.hubInstalledOurs = true;
    }
  } catch {
    // The hub surface is best-effort; the registry and listener above
    // already protect the leave.
  }
}

function releaseRegistry(target: GuardWindow, registry: DraftGuardRegistry): void {
  try {
    target.removeEventListener?.('beforeunload', registry.listener);
  } catch {
    // Listener removal is best-effort against a tearing-down window.
  }
  try {
    if (target[REGISTRY_KEY] === registry) delete target[REGISTRY_KEY];
  } catch {
    // The window itself is going away.
  }
  try {
    const hub = registry.hubObject;
    if (!hub) return;
    if (registry.hubCreated) {
      if (target[HUB_KEY] === hub) delete target[HUB_KEY];
      if (registry.hubAliasCreated && target[HUB_ALIAS_KEY] === hub) delete target[HUB_ALIAS_KEY];
    } else if (registry.hubWrapped && hub.hasUnsavedDrafts === registry.hubWrapped) {
      if (registry.hubOriginal) hub.hasUnsavedDrafts = registry.hubOriginal;
      else delete hub.hasUnsavedDrafts;
    } else if (registry.hubInstalledOurs && hub.hasUnsavedDrafts === registry.hasUnsavedDrafts) {
      delete hub.hasUnsavedDrafts;
    }
  } catch {
    // Same teardown path as the listener removal above.
  }
}

function acquireRegistry(target: GuardWindow): DraftGuardRegistry | null {
  const existing = registryOf(target);
  if (existing) return existing;
  const registry = createRegistry();
  try {
    if (typeof target.addEventListener !== 'function') return null;
    target.addEventListener('beforeunload', registry.listener);
    try {
      target[REGISTRY_KEY] = registry;
    } catch (error) {
      try {
        target.removeEventListener?.('beforeunload', registry.listener);
      } catch {
        // Best-effort rollback of the listener installed above.
      }
      throw error;
    }
    exposeHub(target, registry);
    return registry;
  } catch {
    return null;
  }
}

// Register one live dirty predicate with the guard window for win (its
// same-origin top window when reachable, otherwise win itself) and
// return the idempotent release to call on teardown. The first
// registration installs the single beforeunload listener; releasing the
// last registrant removes it and the registry surfaces.
export function registerDraftGuard(win: Window, dirty: DraftDirtyPredicate): () => void {
  if (typeof dirty !== 'function') {
    throw new TypeError('registerDraftGuard: dirty predicate must be a function');
  }
  const primary = guardWindowFor(win);
  let target = primary;
  let registry = acquireRegistry(target);
  if (!registry && primary !== (win as GuardWindow)) {
    target = win as GuardWindow;
    registry = acquireRegistry(target);
  }
  if (!registry) {
    throw new TypeError('registerDraftGuard: window does not accept a beforeunload guard');
  }
  registry.counts.set(dirty, (registry.counts.get(dirty) ?? 0) + 1);
  registry.predicates.add(dirty);
  let released = false;
  return (): void => {
    if (released) return;
    released = true;
    const remaining = (registry.counts.get(dirty) ?? 0) - 1;
    if (remaining > 0) {
      registry.counts.set(dirty, remaining);
      return;
    }
    registry.counts.delete(dirty);
    registry.predicates.delete(dirty);
    if (registry.counts.size === 0) releaseRegistry(target, registry);
  };
}

// Aggregate pull for win's guard window (and win itself when a fallback
// registration landed there): true while any live predicate reports a
// draft, including hidden controllers. Backs the top window's
// WsExtDockHub.hasUnsavedDrafts() surface.
export function hasUnsavedDrafts(win: Window): boolean {
  const primary = guardWindowFor(win);
  const seen = new Set<GuardWindow>();
  for (const target of [primary, win as GuardWindow]) {
    if (seen.has(target)) continue;
    seen.add(target);
    const registry = registryOf(target);
    if (registry && pullRegistry(registry)) return true;
  }
  return false;
}
