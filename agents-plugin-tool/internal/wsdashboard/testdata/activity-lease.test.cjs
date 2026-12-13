'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const leaseSource = fs.readFileSync(
  path.resolve(__dirname, '../../wswhiteboard/assets/activity-lease.js'),
  'utf8'
);

function createTarget() {
  const map = new Map();
  return {
    addEventListener(type, fn, opts) {
      let set = map.get(type);
      if (!set) { set = new Set(); map.set(type, set); }
      set.add({ fn, opts });
    },
    removeEventListener(type, fn) {
      const set = map.get(type);
      if (!set) return;
      for (const entry of set) {
        if (entry.fn === fn) set.delete(entry);
      }
    },
    emit(type, ev = {}) {
      const set = map.get(type);
      if (!set) return;
      for (const entry of [...set]) entry.fn(ev);
    },
    listenerCount(type) {
      const set = map.get(type);
      return set ? set.size : 0;
    },
  };
}

function createHarness(opts = {}) {
  let clock = opts.startTime ?? 1000;
  let nextTimerId = 1;
  const timeouts = new Map();
  const intervals = new Map();
  const attrs = new Set(opts.paused ? ['data-animation-paused'] : []);
  const docTarget = createTarget();
  const doc = {
    hidden: !!opts.hidden,
    visibilityState: opts.hidden ? 'hidden' : 'visible',
    documentElement: {
      hasAttribute: name => attrs.has(name),
      setAttribute: name => attrs.add(name),
      removeAttribute: name => attrs.delete(name),
    },
    addEventListener: docTarget.addEventListener,
    removeEventListener: docTarget.removeEventListener,
    fire: docTarget.emit,
  };
  const cancelledOwners = [];
  const resetHooks = [];
  const win = {
    document: doc,
    performance: { now: () => clock },
    console,
    setTimeout(fn, delay) {
      const id = nextTimerId++;
      timeouts.set(id, { fn, delay });
      return id;
    },
    clearTimeout(id) { timeouts.delete(id); },
    setInterval(fn, delay) {
      const id = nextTimerId++;
      intervals.set(id, { fn, delay });
      return id;
    },
    clearInterval(id) { intervals.delete(id); },
    wsLayoutScheduler: {
      cancelOwner(owner) { cancelledOwners.push(owner); },
    },
  };
  win.window = win;
  win.top = opts.top || win;
  if (opts.wsTopVisible) win.wsTopVisible = opts.wsTopVisible;

  const ctx = vm.createContext({
    window: win,
    document: doc,
    console,
    Map,
    Set,
    Array,
    Object,
    Number,
    Math,
    Date,
    setTimeout: win.setTimeout,
    clearTimeout: win.clearTimeout,
    setInterval: win.setInterval,
    clearInterval: win.clearInterval,
    onSessionReset(fn) { resetHooks.push(fn); },
  });
  vm.runInContext(leaseSource, ctx);

  return {
    win,
    doc,
    ctx,
    reg: win.wsActivityLease,
    timeouts,
    intervals,
    cancelledOwners,
    advance(ms) { clock += ms; },
    flushTimeouts() {
      const batch = [...timeouts.entries()];
      timeouts.clear();
      for (const [, entry] of batch) entry.fn();
    },
    tickIntervals() {
      for (const [, entry] of [...intervals.entries()]) entry.fn();
    },
    triggerSessionReset() {
      for (const fn of resetHooks) fn();
    },
    reinstall() {
      vm.runInContext(leaseSource, ctx);
      return win.wsActivityLease;
    },
  };
}

function createFakeObserver() {
  const observed = new Set();
  return {
    observed,
    disconnects: 0,
    observe(target) { observed.add(target); },
    unobserve(target) { observed.delete(target); },
    disconnect() { this.disconnects++; observed.clear(); },
  };
}

test('singleton install is idempotent across re-evaluation', () => {
  const h = createHarness();
  const first = h.reg;
  assert.equal(first.version, 1);
  assert.equal(h.reinstall(), first);
});

test('document hide suspends managed listeners, observers, and timers with 0 callbacks and wakes with suspendedMs', () => {
  const h = createHarness({ startTime: 100 });
  const target = createTarget();
  const obs = createFakeObserver();
  const elA = { id: 'a' };
  const elB = { id: 'b' };
  const events = [];
  let listenerCalls = 0;
  let timerCalls = 0;
  let intervalCalls = 0;

  const lease = h.reg.register({
    owner: 'companion-stage',
    surface: 'vrm-loop',
    releaseCondition: 'hidden | opted-out',
    active: false,
    onActive(meta) { events.push(['active', meta.reason, meta.suspendedMs]); },
    onSuspend(meta) { events.push(['suspend', meta.reason]); },
  });

  lease.addListener(target, 'resize', () => { listenerCalls++; });
  lease.observe(obs, elA);
  lease.observe(obs, elB);

  // Starts inactive: nothing attached yet.
  assert.equal(target.listenerCount('resize'), 0);
  assert.equal(obs.observed.size, 0);

  // Activate surface while document is visible.
  lease.setActive(true, 'mount');
  lease.setTimeout(() => { timerCalls++; }, 50);
  lease.setInterval(() => { intervalCalls++; }, 100);
  lease.setResources({ raf: 1 });

  assert.equal(lease.isActive(), true);
  assert.equal(target.listenerCount('resize'), 1);
  assert.equal(obs.observed.size, 2);
  assert.equal(h.timeouts.size, 1);
  assert.equal(h.intervals.size, 1);

  let snap = JSON.parse(JSON.stringify(h.reg.snapshot()));
  assert.equal(snap.documentActive, true);
  assert.equal(snap.visibilityState, 'visible');
  assert.deepEqual(snap.totals, { leases: 1, activeLeases: 1, raf: 1, timers: 2, observers: 1, listeners: 1 });
  assert.equal(snap.owners['companion-stage'].entries[0].releaseCondition, 'hidden | opted-out');

  // Hide document -> everything detaches and timers clear immediately.
  h.doc.hidden = true;
  h.doc.visibilityState = 'hidden';
  h.doc.fire('visibilitychange');
  lease.setResources({ raf: 0 });

  assert.equal(lease.isActive(), false);
  assert.equal(target.listenerCount('resize'), 0);
  assert.equal(obs.observed.size, 0);
  assert.equal(h.timeouts.size, 0);
  assert.equal(h.intervals.size, 0);

  // Events and timers while hidden trigger 0 callbacks.
  target.emit('resize');
  h.flushTimeouts();
  h.tickIntervals();
  assert.equal(listenerCalls, 0);
  assert.equal(timerCalls, 0);
  assert.equal(intervalCalls, 0);

  snap = JSON.parse(JSON.stringify(h.reg.diagnostics()));
  assert.equal(snap.documentActive, false);
  assert.equal(snap.visibilityState, 'hidden');
  assert.deepEqual(snap.totals, { leases: 1, activeLeases: 0, raf: 0, timers: 0, observers: 0, listeners: 0 });

  // Wake 4200ms later -> observers/listeners reattach and suspendedMs is reported.
  h.advance(4200);
  h.doc.hidden = false;
  h.doc.visibilityState = 'visible';
  h.doc.fire('visibilitychange');

  assert.equal(lease.isActive(), true);
  assert.equal(target.listenerCount('resize'), 1);
  assert.equal(obs.observed.size, 2);
  target.emit('resize');
  assert.equal(listenerCalls, 1);
  assert.deepEqual(events, [
    ['active', 'mount', 0],
    ['suspend', 'visibilitychange'],
    ['active', 'visibilitychange', 4200],
  ]);
});

test('data-animation-paused and WKWebView wsTopVisible govern initial and synced document activity', () => {
  const paused = createHarness({ paused: true });
  assert.equal(paused.reg.isDocumentActive(), false);
  assert.equal(paused.reg.snapshot().visibilityState, 'paused');
  paused.doc.documentElement.removeAttribute('data-animation-paused');
  paused.doc.fire('ws-page-visibility');
  assert.equal(paused.reg.isDocumentActive(), true);

  const wkTop = createHarness({ hidden: true, wsTopVisible: () => true });
  assert.equal(wkTop.reg.isDocumentActive(), true);
});

test('releaseOwner evicts all leases for shared owner IDs and cancels layout scheduler owner', () => {
  const h = createHarness();
  const disposed = [];
  const a = h.reg.register({
    owner: 'open-ask',
    surface: 'ask-1',
    releaseCondition: 'closed | evicted',
    active: true,
    onDispose() { disposed.push('ask-1'); },
  });
  const b = h.reg.register({
    owner: 'open-ask',
    surface: 'ask-2',
    releaseCondition: 'closed | evicted',
    active: true,
    onDispose() { disposed.push('ask-2'); },
  });
  const other = h.reg.register({
    owner: 'docked',
    surface: 'panel',
    releaseCondition: 'undocked | hidden',
    active: true,
  });

  a.setResources({ observers: 1 });
  b.setResources({ listeners: 2 });
  assert.equal(h.reg.snapshot().owners['open-ask'].leases, 2);

  const count = h.reg.releaseOwner('open-ask', 'evicted');
  assert.equal(count, 2);
  assert.deepEqual(disposed, ['ask-1', 'ask-2']);
  assert.equal(a.isDisposed(), true);
  assert.equal(b.isDisposed(), true);
  assert.equal(other.isActive(), true);
  assert.deepEqual(h.cancelledOwners, ['open-ask']);
  assert.equal(h.reg.snapshot().owners['open-ask'], undefined);
  assert.equal(h.reg.snapshot().totals.leases, 1);
});

test('sessionScoped leases dispose on session reset while shell-scoped leases survive', () => {
  const h = createHarness();
  const s = h.reg.register({
    owner: 'companion-relay',
    releaseCondition: 'hidden | session-reset',
    active: true,
    sessionScoped: true,
  });
  const persistent = h.reg.register({
    owner: 'companion-stage',
    releaseCondition: 'hidden | opted-out',
    active: true,
  });
  h.triggerSessionReset();
  assert.equal(s.isDisposed(), true);
  assert.equal(persistent.isActive(), true);
  assert.equal(h.reg.snapshot().totals.leases, 1);
});
