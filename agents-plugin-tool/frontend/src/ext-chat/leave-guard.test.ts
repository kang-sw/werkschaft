import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';
import { registerDraftGuard } from './leave-guard.ts';
import type { DraftDirtyPredicate, ExtDockHubDraftSurface } from './leave-guard.ts';

// A window stand-in with listener bookkeeping: how many beforeunload
// listeners were installed (and removed) is part of the contract.
type Handler = (event: FakeEvent) => string | undefined;
class FakeEvent {
  type: string;
  persisted: boolean;
  defaultPrevented = false;
  returnValue: string | undefined = undefined;
  constructor(type: string, persisted = false) {
    this.type = type;
    this.persisted = persisted;
  }
  preventDefault(): void {
    this.defaultPrevented = true;
  }
}
class FakeWindow {
  top: FakeWindow;
  listeners = new Map<string, Set<Handler>>();
  constructor() {
    this.top = this;
  }
  addEventListener(type: string, handler: Handler): void {
    const set = this.listeners.get(type) ?? new Set<Handler>();
    set.add(handler);
    this.listeners.set(type, set);
  }
  removeEventListener(type: string, handler: Handler): void {
    this.listeners.get(type)?.delete(handler);
  }
  listenerCount(type: string): number {
    return this.listeners.get(type)?.size ?? 0;
  }
  fire(type: string, persisted = false): { event: FakeEvent; results: unknown[] } {
    const event = new FakeEvent(type, persisted);
    const results: unknown[] = [];
    for (const handler of this.listeners.get(type) ?? []) results.push(handler(event));
    return { event, results };
  }
}

const asWindow = (win: FakeWindow): Window => win as unknown as Window;
const surface = (win: FakeWindow): Record<string, unknown> => win as unknown as Record<string, unknown>;
const hubOf = (win: FakeWindow): ExtDockHubDraftSurface | undefined =>
  surface(win).ExtDockHub as ExtDockHubDraftSurface | undefined;
const unsavedOn = (win: FakeWindow): boolean => hubOf(win)?.hasUnsavedDrafts() ?? false;

// The real top-window hooks from dashboard-lifecycle.js, executed in a VM
// against fake shell state. The slice runs from the draft helper through
// the wsNativeCloseReady assignment in the production file, so the
// registration hook, listener and hub surface under test are the shipped
// top-realm ones.
const lifecycleSource = readFileSync(
  new URL('../../../internal/wsdashboard/assets/dashboard-lifecycle.js', import.meta.url),
  'utf8',
);
const hookStart = lifecycleSource.indexOf('function wsExtDraftsUnsaved()');
const hookEnd = lifecycleSource.indexOf('var jankMenuMounted = false;', hookStart);
const lifecycleHookSource = hookStart >= 0 && hookEnd > hookStart ? lifecycleSource.slice(hookStart, hookEnd) : '';

type CloseReady = () => Promise<boolean>;
interface LifecycleBoot {
  shell: boolean;
  frames: unknown[];
  persist: () => Promise<boolean>;
}
function bootLifecycle(win: FakeWindow, boot: LifecycleBoot): CloseReady | undefined {
  assert.ok(lifecycleHookSource.includes('window.wsNativeCloseReady = async function'), 'hook slice extracted from production file');
  assert.ok(lifecycleHookSource.includes('window.wsExtDockRegister = function'), 'registration hook slice extracted from production file');
  const sandbox: Record<string, unknown> = {
    window: win,
    shell: boot.shell,
    shFrames: boot.frames,
    persistForWindowClose: boot.persist,
  };
  vm.runInContext(lifecycleHookSource, vm.createContext(sandbox), { filename: 'dashboard-lifecycle-hook.js' });
  return surface(win).wsNativeCloseReady as CloseReady | undefined;
}
const frameEntry = (page: Record<string, unknown>): unknown => ({ el: { contentWindow: page } });
const persistingPage = (onPersist: () => void): Record<string, unknown> => ({
  wsPersistDraftForWindowClose: async (): Promise<boolean> => {
    onPersist();
    return true;
  },
});

// --- Standalone fallback: no lifecycle script on the window. ---

test('standalone top: one removable beforeunload guard pulls live predicates with standard semantics', () => {
  const win = new FakeWindow();
  let dirty = false;
  let calls = 0;
  const release = registerDraftGuard(asWindow(win), () => {
    calls++;
    return dirty;
  });
  assert.equal(win.listenerCount('beforeunload'), 1);
  const hub = hubOf(win);
  assert.ok(hub);

  // Clean: no confirmation requested, handler stays out of the way.
  const clean = win.fire('beforeunload');
  assert.equal(clean.event.defaultPrevented, false);
  assert.equal(clean.event.returnValue, undefined);
  assert.deepEqual(clean.results, [undefined]);
  assert.equal(hub.hasUnsavedDrafts(), false);

  // The predicate flipped after registration: the same listener now blocks.
  dirty = true;
  const blocked = win.fire('beforeunload');
  assert.equal(blocked.event.defaultPrevented, true);
  assert.equal(blocked.event.returnValue, '');
  assert.deepEqual(blocked.results, ['']);
  assert.equal(hub.hasUnsavedDrafts(), true);

  // Settled without re-registering: blocking stops on its own.
  dirty = false;
  assert.equal(win.fire('beforeunload').event.defaultPrevented, false);

  release();
  assert.equal(win.listenerCount('beforeunload'), 0);
  assert.equal(hubOf(win), undefined);
  const settledCalls = calls;
  win.fire('beforeunload');
  assert.equal(calls, settledCalls, 'released predicate is no longer pulled');
});

test('multiple registrants share one listener; releasing one keeps the others', () => {
  const win = new FakeWindow();
  let firstDirty = false;
  let secondDirty = false;
  const releaseFirst = registerDraftGuard(asWindow(win), () => firstDirty);
  const releaseSecond = registerDraftGuard(asWindow(win), () => secondDirty);
  assert.equal(win.listenerCount('beforeunload'), 1);

  secondDirty = true;
  assert.equal(win.fire('beforeunload').event.defaultPrevented, true);
  releaseFirst();
  assert.equal(win.listenerCount('beforeunload'), 1);
  assert.equal(win.fire('beforeunload').event.defaultPrevented, true, 'second registrant still pulls');

  secondDirty = false;
  assert.equal(win.fire('beforeunload').event.defaultPrevented, false);
  releaseSecond();
  assert.equal(win.listenerCount('beforeunload'), 0);
  assert.equal(hubOf(win), undefined);
});

test('release is idempotent and duplicate registration of one predicate refcounts', () => {
  const win = new FakeWindow();
  let dirty = true;
  const predicate: DraftDirtyPredicate = () => dirty;
  const releaseA = registerDraftGuard(asWindow(win), predicate);
  const releaseB = registerDraftGuard(asWindow(win), predicate);
  assert.equal(win.listenerCount('beforeunload'), 1);
  releaseA();
  releaseA();
  assert.equal(win.listenerCount('beforeunload'), 1, 'second registration still holds the guard');
  assert.equal(win.fire('beforeunload').event.defaultPrevented, true);
  releaseB();
  releaseB();
  assert.equal(win.listenerCount('beforeunload'), 0);
  assert.equal(hubOf(win), undefined);
  dirty = false;
});

test('a predicate that throws cannot prove the window clean', () => {
  const win = new FakeWindow();
  const release = registerDraftGuard(asWindow(win), () => {
    throw new Error('view gone');
  });
  assert.equal(win.fire('beforeunload').event.defaultPrevented, true);
  assert.equal(unsavedOn(win), true);
  release();
  assert.equal(hubOf(win), undefined);
});

test('same-origin frame without a lifecycle top falls back to its own window', () => {
  const top = new FakeWindow();
  const frame = new FakeWindow();
  frame.top = top;
  const release = registerDraftGuard(asWindow(frame), () => true);
  assert.equal(frame.listenerCount('beforeunload'), 1);
  assert.equal(top.listenerCount('beforeunload'), 0);
  assert.equal(hubOf(top), undefined);
  assert.equal(unsavedOn(frame), true);
  assert.equal(frame.fire('beforeunload').event.defaultPrevented, true);
  release();
  assert.equal(frame.listenerCount('beforeunload'), 0);
  assert.equal(hubOf(frame), undefined);
});

test('cross-origin top falls back to the registering window', () => {
  const top = new FakeWindow();
  Object.defineProperty(top, 'wsExtDockRegister', {
    get(): never {
      throw new Error('cross-origin access denied');
    },
  });
  const frame = new FakeWindow();
  frame.top = top;
  const release = registerDraftGuard(asWindow(frame), () => true);
  assert.equal(frame.listenerCount('beforeunload'), 1);
  assert.equal(top.listenerCount('beforeunload'), 0);
  assert.equal(frame.fire('beforeunload').event.defaultPrevented, true);
  release();
  assert.equal(frame.listenerCount('beforeunload'), 0);
});

test('a throwing top accessor falls back to the registering window', () => {
  const frame = new FakeWindow();
  Object.defineProperty(frame, 'top', {
    get(): never {
      throw new Error('top unavailable');
    },
  });
  const release = registerDraftGuard(asWindow(frame), () => true);
  assert.equal(frame.listenerCount('beforeunload'), 1);
  assert.equal(frame.fire('beforeunload').event.defaultPrevented, true);
  release();
  assert.equal(frame.listenerCount('beforeunload'), 0);
});

test('bfcache round-trip keeps the guard installed without doubling it', () => {
  const win = new FakeWindow();
  let dirty = true;
  const release = registerDraftGuard(asWindow(win), () => dirty);
  win.fire('pagehide', true);
  win.fire('pageshow', true);
  assert.equal(win.listenerCount('beforeunload'), 1);
  assert.equal(win.fire('beforeunload').event.defaultPrevented, true);
  const releaseSecond = registerDraftGuard(asWindow(win), () => false);
  assert.equal(win.listenerCount('beforeunload'), 1, 'restored page does not install a second listener');
  releaseSecond();
  release();
  assert.equal(win.listenerCount('beforeunload'), 0);
  dirty = false;
});

test('invalid predicate is rejected before any listener is installed', () => {
  const win = new FakeWindow();
  assert.throws(
    () => registerDraftGuard(asWindow(win), undefined as unknown as DraftDirtyPredicate),
    TypeError,
  );
  assert.equal(win.listenerCount('beforeunload'), 0);
  assert.equal(hubOf(win), undefined);
});

test('guard sources install exactly one beforeunload listener each and touch no browser storage', () => {
  const source = readFileSync(new URL('./leave-guard.ts', import.meta.url), 'utf8');
  assert.equal(source.split("addEventListener('beforeunload'").length - 1, 1);
  assert.equal(/localStorage|sessionStorage/.test(source), false);
  assert.equal(lifecycleSource.split('addEventListener("beforeunload"').length - 1, 1);
  assert.equal(/localStorage|sessionStorage/.test(lifecycleSource), false);
});

// --- Lifecycle-owned top guard: the production top-realm registration. ---

test('lifecycle-owned top guard: a released frame drops only its own registration', async () => {
  const top = new FakeWindow();
  const ready = bootLifecycle(top, { shell: false, frames: [], persist: async () => true });
  assert.equal(typeof ready, 'function');
  const frameA = new FakeWindow();
  frameA.top = top;
  const frameB = new FakeWindow();
  frameB.top = top;
  let aCalls = 0;
  let bDirty = false;
  const releaseA = registerDraftGuard(asWindow(frameA), () => {
    aCalls++;
    return true;
  });
  const releaseB = registerDraftGuard(asWindow(frameB), () => bDirty);
  assert.equal(top.listenerCount('beforeunload'), 1);
  assert.equal(frameA.listenerCount('beforeunload'), 0);
  assert.equal(frameB.listenerCount('beforeunload'), 0);
  const hub = hubOf(top);
  assert.ok(hub);
  const listener = [...top.listeners.get('beforeunload')!][0];
  assert.equal(hub.hasUnsavedDrafts(), true, 'first frame predicate pulls dirty');
  assert.equal(await ready!(), false, 'native close pre-check sees the frame draft');

  // The first frame tears down while its sibling stays registered: the
  // top-owned listener and hub surface are untouched, and only the
  // released frame's predicate stops being pulled.
  releaseA();
  releaseA();
  assert.equal(top.listenerCount('beforeunload'), 1, 'sibling keeps the top listener');
  assert.equal([...top.listeners.get('beforeunload')!][0], listener, 'top listener identity is unchanged');
  assert.equal(hubOf(top), hub, 'top hub surface identity is unchanged');
  const settledA = aCalls;
  assert.equal(hub.hasUnsavedDrafts(), false);
  assert.equal(aCalls, settledA, 'released frame predicate is no longer pulled');

  bDirty = true;
  assert.equal(top.fire('beforeunload').event.defaultPrevented, true, 'sibling draft still blocks');
  assert.equal(await ready!(), false);
  assert.equal(aCalls, settledA);

  // A new frame registers after the first frame unloaded, on the same
  // top-owned listener and hub surface.
  const frameC = new FakeWindow();
  frameC.top = top;
  let cDirty = false;
  const releaseC = registerDraftGuard(asWindow(frameC), () => cDirty);
  assert.equal(top.listenerCount('beforeunload'), 1);
  assert.equal(hubOf(top), hub);
  bDirty = false;
  cDirty = true;
  assert.equal(hub.hasUnsavedDrafts(), true);
  releaseB();
  assert.equal(top.listenerCount('beforeunload'), 1, 'third frame keeps the guard after the second releases');
  cDirty = false;
  assert.equal(top.fire('beforeunload').event.defaultPrevented, false);
  assert.equal(await ready!(), true, 'clean sibling registrations close natively');
  releaseC();
  assert.equal(top.listenerCount('beforeunload'), 0, 'last release removes the top listener');
  assert.equal(hubOf(top), undefined, 'last release deletes the top hub surface');

  // Registration after full teardown recreates the surface afresh.
  const releaseD = registerDraftGuard(asWindow(frameB), () => true);
  assert.equal(top.listenerCount('beforeunload'), 1);
  assert.notEqual(hubOf(top), hub);
  assert.equal(top.fire('beforeunload').event.defaultPrevented, true);
  releaseD();
  assert.equal(top.listenerCount('beforeunload'), 0);
  assert.equal(hubOf(top), undefined);
});

test('lifecycle-owned top guard survives a bfcache round-trip without doubling', () => {
  const top = new FakeWindow();
  bootLifecycle(top, { shell: false, frames: [], persist: async () => true });
  const frame = new FakeWindow();
  frame.top = top;
  let dirty = true;
  const release = registerDraftGuard(asWindow(frame), () => dirty);
  top.fire('pagehide', true);
  top.fire('pageshow', true);
  assert.equal(top.listenerCount('beforeunload'), 1);
  assert.equal(top.fire('beforeunload').event.defaultPrevented, true);
  const releaseSecond = registerDraftGuard(asWindow(frame), () => false);
  assert.equal(top.listenerCount('beforeunload'), 1, 'restored page does not install a second listener');
  releaseSecond();
  release();
  assert.equal(top.listenerCount('beforeunload'), 0);
  dirty = false;
});

// --- Native-close integration through the production lifecycle hook. ---

test('lifecycle hook is only installed on the top window', () => {
  const win = new FakeWindow();
  win.top = new FakeWindow();
  const ready = bootLifecycle(win, { shell: false, frames: [], persist: async () => true });
  assert.equal(ready, undefined);
  assert.equal(surface(win).wsExtDockRegister, undefined);
});

test('shell: clean ext drafts close when frames persist and settings are clean', async () => {
  const win = new FakeWindow();
  let persisted = 0;
  const ready = bootLifecycle(win, {
    shell: true,
    frames: [frameEntry(persistingPage(() => persisted++))],
    persist: async () => true,
  });
  assert.equal(await ready!(), true);
  assert.equal(persisted, 1);
});

test('shell: dirty ext draft pre-check returns false before any frame persistence', async () => {
  const win = new FakeWindow();
  let persisted = 0;
  const ready = bootLifecycle(win, {
    shell: true,
    frames: [frameEntry(persistingPage(() => persisted++))],
    persist: async () => true,
  });
  let dirty = true;
  const release = registerDraftGuard(asWindow(win), () => dirty);
  assert.equal(await ready!(), false);
  assert.equal(persisted, 0, 'frame persistence was not attempted');
  dirty = false;
  release();
});

test('shell: draft appearing during frame persistence is caught by the post-check', async () => {
  const win = new FakeWindow();
  let dirty = false;
  const ready = bootLifecycle(win, {
    shell: true,
    frames: [frameEntry(persistingPage(() => {
      dirty = true;
    }))],
    persist: async () => true,
  });
  const release = registerDraftGuard(asWindow(win), () => dirty);
  assert.equal(await ready!(), false);
  release();
});

test('shell: settings repo drafts still block after clean ext and frame checks', async () => {
  const win = new FakeWindow();
  surface(win).wsSettingsRepoDrafts = new Map([['repo', new Set([1])]]);
  let persisted = 0;
  const ready = bootLifecycle(win, {
    shell: true,
    frames: [frameEntry(persistingPage(() => persisted++))],
    persist: async () => true,
  });
  assert.equal(await ready!(), false);
  assert.equal(persisted, 1, 'existing frame persistence still ran');
});

test('shell: frames changing during persistence still block', async () => {
  const win = new FakeWindow();
  const frames: unknown[] = [];
  frames.push(frameEntry(persistingPage(() => {
    frames.push(frameEntry(persistingPage(() => {})));
  })));
  const ready = bootLifecycle(win, { shell: true, frames, persist: async () => true });
  assert.equal(await ready!(), false);
});

test('shell: a frame that does not persist clean blocks', async () => {
  const win = new FakeWindow();
  const ready = bootLifecycle(win, {
    shell: true,
    frames: [frameEntry({ wsPersistDraftForWindowClose: async () => false })],
    persist: async () => true,
  });
  assert.equal(await ready!(), false);
  const win2 = new FakeWindow();
  const ready2 = bootLifecycle(win2, {
    shell: true,
    frames: [frameEntry({})],
    persist: async () => true,
  });
  assert.equal(await ready2!(), false, 'frame without a persist hook blocks');
});

test('non-shell: clean persist closes, failed persist blocks', async () => {
  const win = new FakeWindow();
  const ready = bootLifecycle(win, { shell: false, frames: [], persist: async () => true });
  assert.equal(await ready!(), true);
  const win2 = new FakeWindow();
  const ready2 = bootLifecycle(win2, { shell: false, frames: [], persist: async () => false });
  assert.equal(await ready2!(), false);
});

test('non-shell: dirty ext draft blocks before the early-return persistence', async () => {
  const win = new FakeWindow();
  let persisted = 0;
  const ready = bootLifecycle(win, {
    shell: false,
    frames: [],
    persist: async () => {
      persisted++;
      return true;
    },
  });
  const release = registerDraftGuard(asWindow(win), () => true);
  assert.equal(await ready!(), false);
  assert.equal(persisted, 0);
  release();
});

test('non-shell: draft appearing during persist is caught by the post-check', async () => {
  const win = new FakeWindow();
  let dirty = false;
  const ready = bootLifecycle(win, {
    shell: false,
    frames: [],
    persist: async () => {
      dirty = true;
      return true;
    },
  });
  const release = registerDraftGuard(asWindow(win), () => dirty);
  assert.equal(await ready!(), false);
  release();
});

test('hook honors the single ExtDockHub aggregate, fail-closed on throw', async () => {
  const win = new FakeWindow();
  surface(win).ExtDockHub = { hasUnsavedDrafts: () => true };
  let persisted = 0;
  const ready = bootLifecycle(win, {
    shell: false,
    frames: [],
    persist: async () => {
      persisted++;
      return true;
    },
  });
  assert.equal(await ready!(), false);
  assert.equal(persisted, 0);

  const win2 = new FakeWindow();
  surface(win2).ExtDockHub = {
    hasUnsavedDrafts: (): boolean => {
      throw new Error('hub gone');
    },
  };
  const ready2 = bootLifecycle(win2, { shell: false, frames: [], persist: async () => true });
  assert.equal(await ready2!(), false);
});
