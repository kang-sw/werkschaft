import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';
import { hasUnsavedDrafts, registerDraftGuard } from './leave-guard.ts';
import type { DraftDirtyPredicate } from './leave-guard.ts';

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

test('standalone top: one removable beforeunload guard pulls live predicates with standard semantics', () => {
  const win = new FakeWindow();
  let dirty = false;
  let calls = 0;
  const release = registerDraftGuard(asWindow(win), () => {
    calls++;
    return dirty;
  });
  assert.equal(win.listenerCount('beforeunload'), 1);

  // Clean: no confirmation requested, handler stays out of the way.
  const clean = win.fire('beforeunload');
  assert.equal(clean.event.defaultPrevented, false);
  assert.equal(clean.event.returnValue, undefined);
  assert.deepEqual(clean.results, [undefined]);
  assert.equal(hasUnsavedDrafts(asWindow(win)), false);

  // The predicate flipped after registration: the same listener now blocks.
  dirty = true;
  const blocked = win.fire('beforeunload');
  assert.equal(blocked.event.defaultPrevented, true);
  assert.equal(blocked.event.returnValue, '');
  assert.deepEqual(blocked.results, ['']);
  assert.equal(hasUnsavedDrafts(asWindow(win)), true);
  const hub = surface(win).WsExtDockHub as { hasUnsavedDrafts(): boolean };
  assert.equal(hub.hasUnsavedDrafts(), true);
  assert.equal(surface(win).ExtDockHub, hub);

  // Settled without re-registering: blocking stops on its own.
  dirty = false;
  assert.equal(win.fire('beforeunload').event.defaultPrevented, false);

  release();
  assert.equal(win.listenerCount('beforeunload'), 0);
  assert.equal(surface(win).wsExtDraftGuard, undefined);
  assert.equal(surface(win).WsExtDockHub, undefined);
  assert.equal(surface(win).ExtDockHub, undefined);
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
  assert.equal(surface(win).wsExtDraftGuard, undefined);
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
  dirty = false;
});

test('a predicate that throws cannot prove the window clean', () => {
  const win = new FakeWindow();
  const release = registerDraftGuard(asWindow(win), () => {
    throw new Error('view gone');
  });
  assert.equal(win.fire('beforeunload').event.defaultPrevented, true);
  assert.equal(hasUnsavedDrafts(asWindow(win)), true);
  release();
  assert.equal(hasUnsavedDrafts(asWindow(win)), false);
});

test('same-origin frame registration lands on the top window', () => {
  const top = new FakeWindow();
  const frame = new FakeWindow();
  frame.top = top;
  let dirty = true;
  const release = registerDraftGuard(asWindow(frame), () => dirty);
  assert.equal(top.listenerCount('beforeunload'), 1);
  assert.equal(frame.listenerCount('beforeunload'), 0);
  assert.equal(top.fire('beforeunload').event.defaultPrevented, true);
  assert.equal(hasUnsavedDrafts(asWindow(frame)), true);
  assert.equal(hasUnsavedDrafts(asWindow(top)), true);
  dirty = false;
  assert.equal(top.fire('beforeunload').event.defaultPrevented, false);
  release();
  assert.equal(top.listenerCount('beforeunload'), 0);
  assert.equal(surface(top).wsExtDraftGuard, undefined);
});

test('cross-origin top falls back to the registering window', () => {
  const top = new FakeWindow();
  Object.defineProperty(top, 'wsExtDraftGuard', {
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

test('a hub-provided WsExtDockHub is augmented, then restored on teardown', () => {
  const win = new FakeWindow();
  let hubDirty = false;
  const original = (): boolean => hubDirty;
  const hub: Record<string, unknown> = { hasUnsavedDrafts: original, label: 'hub' };
  surface(win).WsExtDockHub = hub;
  let predicateDirty = false;
  const release = registerDraftGuard(asWindow(win), () => predicateDirty);
  const exposed = surface(win).WsExtDockHub as { hasUnsavedDrafts(): boolean };
  assert.equal(exposed.hasUnsavedDrafts(), false);
  predicateDirty = true;
  assert.equal(exposed.hasUnsavedDrafts(), true, 'registry pull joins the hub aggregate');
  predicateDirty = false;
  hubDirty = true;
  assert.equal(exposed.hasUnsavedDrafts(), true, 'hub aggregate still answers first');
  hubDirty = false;
  release();
  assert.equal(surface(win).WsExtDockHub, hub);
  assert.equal(hub.hasUnsavedDrafts, original, 'teardown restores the hub method');
  assert.equal(hub.label, 'hub');
});

test('invalid predicate is rejected before any listener is installed', () => {
  const win = new FakeWindow();
  assert.throws(
    () => registerDraftGuard(asWindow(win), undefined as unknown as DraftDirtyPredicate),
    TypeError,
  );
  assert.equal(win.listenerCount('beforeunload'), 0);
  assert.equal(hasUnsavedDrafts(asWindow(win)), false);
});

test('guard source installs exactly one beforeunload listener and touches no browser storage', () => {
  const source = readFileSync(new URL('./leave-guard.ts', import.meta.url), 'utf8');
  assert.equal(source.split("addEventListener('beforeunload'").length - 1, 1);
  assert.equal(/localStorage|sessionStorage/.test(source), false);
});

// The real window-close hook from dashboard-lifecycle.js, executed in a VM
// against fake shell state. The slice runs from the draft helper through
// the wsNativeCloseReady assignment in the production file.
const lifecycleSource = readFileSync(
  new URL('../../../internal/wsdashboard/assets/dashboard-lifecycle.js', import.meta.url),
  'utf8',
);
const hookStart = lifecycleSource.indexOf('function wsExtDraftsUnsaved()');
const hookEnd = lifecycleSource.indexOf('// --- desktop app update', hookStart);
const lifecycleHookSource = hookStart >= 0 && hookEnd > hookStart ? lifecycleSource.slice(hookStart, hookEnd) : '';

type CloseReady = () => Promise<boolean>;
interface LifecycleBoot {
  shell: boolean;
  frames: unknown[];
  persist: () => Promise<boolean>;
}
function bootLifecycle(win: FakeWindow, boot: LifecycleBoot): CloseReady | undefined {
  assert.ok(lifecycleHookSource.includes('window.wsNativeCloseReady = async function'), 'hook slice extracted from production file');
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

test('lifecycle hook is only installed on the top window', () => {
  const win = new FakeWindow();
  win.top = new FakeWindow();
  const ready = bootLifecycle(win, { shell: false, frames: [], persist: async () => true });
  assert.equal(ready, undefined);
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
  let dirty = true;
  const release = registerDraftGuard(asWindow(win), () => dirty);
  let persisted = 0;
  const ready = bootLifecycle(win, {
    shell: true,
    frames: [frameEntry(persistingPage(() => persisted++))],
    persist: async () => true,
  });
  assert.equal(await ready!(), false);
  assert.equal(persisted, 0, 'frame persistence was not attempted');
  dirty = false;
  release();
});

test('shell: draft appearing during frame persistence is caught by the post-check', async () => {
  const win = new FakeWindow();
  let dirty = false;
  const release = registerDraftGuard(asWindow(win), () => dirty);
  const ready = bootLifecycle(win, {
    shell: true,
    frames: [frameEntry(persistingPage(() => {
      dirty = true;
    }))],
    persist: async () => true,
  });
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
  const release = registerDraftGuard(asWindow(win), () => true);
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
  release();
});

test('non-shell: draft appearing during persist is caught by the post-check', async () => {
  const win = new FakeWindow();
  let dirty = false;
  const release = registerDraftGuard(asWindow(win), () => dirty);
  const ready = bootLifecycle(win, {
    shell: false,
    frames: [],
    persist: async () => {
      dirty = true;
      return true;
    },
  });
  assert.equal(await ready!(), false);
  release();
});

test('hook honors a hub-only aggregate and a bare predicates set, fail-closed on throw', async () => {
  const win = new FakeWindow();
  surface(win).WsExtDockHub = { hasUnsavedDrafts: () => true };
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
  surface(win2).WsExtDockHub = {
    hasUnsavedDrafts: (): boolean => {
      throw new Error('hub gone');
    },
  };
  const ready2 = bootLifecycle(win2, { shell: false, frames: [], persist: async () => true });
  assert.equal(await ready2!(), false);

  const win3 = new FakeWindow();
  surface(win3).wsExtDraftGuard = { predicates: new Set([() => true]) };
  const ready3 = bootLifecycle(win3, { shell: false, frames: [], persist: async () => true });
  assert.equal(await ready3!(), false, 'bare predicates set fallback pulls live predicates');
});
