// Draft leave guard for external Chat/Mail drafts.
//
// registerDraftGuard(win, dirty) hooks one live dirty predicate per hub
// module instance and returns an idempotent release for its teardown.
// When the same-origin top window carries the dashboard lifecycle
// registration hook (dashboard-lifecycle.js), registration delegates
// there: the top realm owns the registration set, the single removable
// beforeunload listener and the ExtDockHub.hasUnsavedDrafts() surface,
// so a frame's release drops only its own registration and no
// frame-realm function is retained on the top window past it. Pages
// with no lifecycle script — a standalone top window, or a frame whose
// top is unreachable or cross-origin — fall back to the same contract
// on the registering window itself, created here in that window's own
// realm.
//
// Predicates are pulled live at leave/native-close time, never
// snapshotted at registration: a draft that appears later blocks, one
// that settles stops blocking without re-registering. A predicate that
// throws cannot prove its window clean, so it counts as dirty
// (fail-closed). Predicates are memory-only closures over live views —
// nothing here reads or writes browser storage.

export type DraftDirtyPredicate = () => boolean;

// The single public surface both owners install on their window: the
// aggregate answer the lifecycle native-close check and any same-origin
// reader pull. Created on the first registration, deleted on the last.
export interface ExtDockHubDraftSurface {
  hasUnsavedDrafts(): boolean;
}

type GuardWindow = Window & Record<string, unknown>;
type BeforeUnloadListener = (event: BeforeUnloadEvent) => string | undefined;
type LifecycleRegister = (dirty: DraftDirtyPredicate) => () => void;

const REGISTER_KEY = 'wsExtDockRegister';
const HUB_KEY = 'ExtDockHub';

function pullEntries(entries: Iterable<() => boolean>): boolean {
  for (const entry of entries) {
    let dirty: unknown;
    try {
      dirty = entry();
    } catch {
      return true;
    }
    if (dirty) return true;
  }
  return false;
}

// The lifecycle hook on a guard window, when that window's realm has
// installed one. Reading it doubles as the same-origin probe: on a
// cross-origin top window the access throws.
function lifecycleRegister(target: GuardWindow): LifecycleRegister | null {
  try {
    const register: unknown = target[REGISTER_KEY];
    return typeof register === 'function' ? register as LifecycleRegister : null;
  } catch {
    return null;
  }
}

// The same-origin top window for win, or null when win is its own top,
// has no reachable top, or the top cannot be probed (cross-origin).
function sameOriginTop(win: Window): GuardWindow | null {
  let top: Window | null = null;
  try {
    top = win.top ?? null;
  } catch {
    top = null;
  }
  if (!top || top === win) return null;
  try {
    void (top as GuardWindow)[REGISTER_KEY];
    if (typeof top.addEventListener !== 'function') return null;
    return top as GuardWindow;
  } catch {
    return null;
  }
}

interface FallbackState {
  entries: Set<() => boolean>;
  listener: BeforeUnloadListener;
  hub: Record<string, unknown>;
}

// Standalone fallback state, keyed by the registering window itself.
// Only windows with no lifecycle hook land here, and then this module
// runs in that window's own realm, so the state dies with the window
// and is deleted on the last release either way.
const fallbackByWindow = new WeakMap<GuardWindow, FallbackState>();

function registerFallback(target: GuardWindow, dirty: DraftDirtyPredicate): () => void {
  if (typeof target.addEventListener !== 'function') {
    throw new TypeError('registerDraftGuard: window does not accept a beforeunload guard');
  }
  let state = fallbackByWindow.get(target);
  if (!state) {
    const entries = new Set<() => boolean>();
    const listener: BeforeUnloadListener = (event) => {
      if (!pullEntries(entries)) return undefined;
      event.preventDefault?.();
      event.returnValue = '';
      return '';
    };
    const hub: Record<string, unknown> = { hasUnsavedDrafts: (): boolean => pullEntries(entries) };
    state = { entries, listener, hub };
    target.addEventListener('beforeunload', listener);
    try {
      target[HUB_KEY] = hub;
    } catch (error) {
      try {
        target.removeEventListener?.('beforeunload', listener);
      } catch {
        // Best-effort rollback of the listener installed above.
      }
      throw error;
    }
    fallbackByWindow.set(target, state);
  }
  const registrations = state.entries;
  const entry = (): boolean => dirty();
  registrations.add(entry);
  let released = false;
  return (): void => {
    if (released) return;
    released = true;
    registrations.delete(entry);
    if (registrations.size > 0) return;
    if (fallbackByWindow.get(target) !== state) return;
    fallbackByWindow.delete(target);
    try {
      target.removeEventListener?.('beforeunload', state.listener);
    } catch {
      // Listener removal is best-effort against a tearing-down window.
    }
    try {
      if (target[HUB_KEY] === state.hub) delete target[HUB_KEY];
    } catch {
      // The window itself is going away.
    }
  };
}

// Register one live dirty predicate for win and return the idempotent
// release to call on teardown. Registration lands on the same-origin
// top window's lifecycle hook when one is installed there, so a
// frame-owned hub still protects the top-level leave; otherwise it
// falls back to win itself.
export function registerDraftGuard(win: Window, dirty: DraftDirtyPredicate): () => void {
  if (typeof dirty !== 'function') {
    throw new TypeError('registerDraftGuard: dirty predicate must be a function');
  }
  const target = win as GuardWindow;
  const register = lifecycleRegister(sameOriginTop(win) ?? target);
  if (register) {
    try {
      const release = register(dirty);
      if (typeof release === 'function') {
        let released = false;
        return (): void => {
          if (released) return;
          released = true;
          release();
        };
      }
    } catch {
      // The lifecycle hook could not take the registration; the
      // standalone fallback below still guards this window.
    }
  }
  return registerFallback(target, dirty);
}
