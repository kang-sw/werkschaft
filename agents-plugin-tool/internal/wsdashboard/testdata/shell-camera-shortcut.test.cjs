const assert = require('node:assert/strict');
const { test } = require('node:test');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

function deferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

async function flushMicrotasks(turns = 8) {
  for (let i = 0; i < turns; i++) await Promise.resolve();
}

function createReceiverFrame(rid = 'sess-1') {
  const ctext = {
    isConnected: true,
    disabled: false,
    closest(sel) {
      if (sel === '[hidden]') return null;
      if (sel === '#composer') return {};
      return null;
    },
  };
  const docEl = {
    getAttribute(name) {
      if (name === 'data-rid') return rid;
      if (name === 'data-mode') return 'live';
      return null;
    },
  };
  return {
    f: { rid },
    loaded: true,
    ready: true,
    swapping: false,
    camGen: 1,
    el: {
      contentDocument: {
        documentElement: docEl,
        getElementById(id) { return id === 'ctext' ? ctext : null; },
      },
    },
  };
}

function createShellControlsFixture(opts = {}) {
  const raw = readAssetSource('wsdashboard', 'dashboard-shell-controls.js');
  assert.ok(raw.includes('import(url)'), 'dashboard-shell-controls.js should lazily import(url)');
  const source = raw.replace('import(url)', '__import(url)');

  const attrs = new Map();
  const btnListeners = new Map();
  const btn = {
    hidden: false,
    title: '',
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? null; },
    addEventListener(type, fn) { btnListeners.set(type, fn); },
  };
  const docListeners = new Map();
  const doc = {
    addEventListener(type, fn) { docListeners.set(type, fn); },
  };
  const root = {
    getAttribute(name) {
      if (name === 'data-preview-region-module') return opts.moduleUrl === undefined ? '/s/preview-region.mjs' : opts.moduleUrl;
      return null;
    },
  };

  const toasts = [];
  const imports = [];
  const mountCalls = [];
  const ctlToggles = [];
  const ctlCaptures = [];
  const eventListeners = [];
  let ctlState = opts.initialState || 'idle';

  const mockCtl = {
    toggle(entry) { ctlToggles.push(entry); },
    capture(target, entry) { ctlCaptures.push({ target, entry }); },
    check() {},
    frameState() {},
    state() { return ctlState; },
    dispose() {},
  };

  const defaultCamera = {
    list() { return Promise.resolve([]); },
    arm() { return Promise.resolve(true); },
    capture() { return Promise.resolve(true); },
    cancel() {},
    onEvent(fn) {
      eventListeners.push(fn);
      return () => {
        const idx = eventListeners.indexOf(fn);
        if (idx >= 0) eventListeners.splice(idx, 1);
      };
    },
    onCollect() { return () => {}; },
  };
  const camera = opts.camera === undefined ? defaultCamera : opts.camera;
  const caps = opts.caps === undefined
    ? { present: () => true, has: (f) => f === 'capture.window.v1' }
    : opts.caps;

  const ent = opts.receiver === undefined ? createReceiverFrame('sess-1') : opts.receiver;
  const win = {
    WsDesktopCaps: caps,
    wsWindowCamera: camera,
    werkschaftDesktop: opts.werkschaftDesktop ?? false,
    WsShellHost: {
      activeLead() { return ent ? { rid: ent.f.rid, label: 'Lead ' + ent.f.rid } : null; },
    },
    WsToast: {
      show(text, options) { toasts.push({ text, options }); },
    },
  };

  const ctx = {
    shell: true,
    $: (id) => (id === 'camera' ? btn : null),
    shOn: ent,
    shFrames: ent ? [ent] : [],
    shWant: null,
    shSend() {},
    root,
    doc,
    wsT: (key) => key,
    isMacPlatform: false,
    dcCollectCamera: () => Promise.resolve(null),
    window: win,
    __import(url) {
      imports.push(url);
      if (opts.importImpl) return opts.importImpl(url, { mockCtl, mountCalls });
      return Promise.resolve({
        mountShellCamera(config) {
          mountCalls.push(config);
          return mockCtl;
        },
      });
    },
  };
  vm.createContext(ctx);
  vm.runInContext(source, ctx);

  return {
    ctx, btn, attrs, toasts, imports, mountCalls, ctlToggles, ctlCaptures, eventListeners, mockCtl,
    emit(ev) { for (const fn of [...eventListeners]) fn(ev); },
    clickCamera() {
      const fn = btnListeners.get('click');
      assert.ok(fn, 'camera button click listener must be registered');
      fn({ preventDefault() {} });
    },
    setCtlState(s) { ctlState = s; },
    setReceiver(next) {
      ctx.shOn = next;
      ctx.shFrames = next ? [next] : [];
    },
  };
}

test('shortcut before mount lazily imports once, pins before import, and calls capture', async () => {
  const load = deferred();
  const f = createShellControlsFixture({
    importImpl: (_url, { mockCtl, mountCalls }) => load.promise.then(() => ({
      mountShellCamera(cfg) { mountCalls.push(cfg); return mockCtl; },
    })),
  });

  assert.equal(f.eventListeners.length, 1, 'shell subscribes once at boot');
  assert.equal(f.imports.length, 0, 'no eager import at boot');

  // First shortcut press starts lazy import with current receiver pinned.
  f.emit({ type: 'shortcut', target: 42 });
  assert.equal(f.imports.length, 1);
  assert.equal(f.ctlCaptures.length, 0);

  // Repeated shortcut press while loading is ignored.
  f.emit({ type: 'shortcut', target: 99 });
  assert.equal(f.imports.length, 1);

  // A session swap while loading must not alter the entry already pinned before import.
  const secondFrame = createReceiverFrame('sess-2');
  f.setReceiver(secondFrame);

  load.resolve();
  await flushMicrotasks();

  assert.equal(f.mountCalls.length, 1);
  assert.equal(f.ctlCaptures.length, 1);
  assert.equal(f.ctlCaptures[0].target, 42);
  assert.equal(f.ctlCaptures[0].entry.rid, 'sess-1', 'receiver pin captured before lazy import');
  assert.deepEqual(f.toasts, []);

  // Subsequent shortcut once mounted invokes capture synchronously without re-importing.
  f.emit({ type: 'shortcut', target: 7 });
  assert.equal(f.imports.length, 1);
  assert.equal(f.ctlCaptures.length, 2);
  assert.equal(f.ctlCaptures[1].target, 7);
  assert.equal(f.ctlCaptures[1].entry.rid, 'sess-2');
});

test('shortcut with no live receiver shows nosession toast and does not import', async () => {
  const f = createShellControlsFixture({ receiver: null });
  f.emit({ type: 'shortcut', target: 10 });
  await flushMicrotasks();
  assert.equal(f.imports.length, 0);
  assert.equal(f.ctlCaptures.length, 0);
  assert.deepEqual(f.toasts.map((t) => t.text), ['js.camera.nosession']);
});

test('shortcut when camera is unavailable shows unavailable toast and does not import', async () => {
  const f = createShellControlsFixture({
    caps: { present: () => true, has: () => false },
  });
  f.emit({ type: 'shortcut', target: 10 });
  await flushMicrotasks();
  assert.equal(f.imports.length, 0);
  assert.equal(f.ctlCaptures.length, 0);
  assert.deepEqual(f.toasts.map((t) => t.text), ['js.camera.unavailable']);
});

test('shortcut is ignored when controller is not idle or picking, and accepted when picking', async () => {
  const f = createShellControlsFixture();
  // Mount controller via first shortcut.
  f.emit({ type: 'shortcut', target: 10 });
  await flushMicrotasks();
  assert.equal(f.ctlCaptures.length, 1);

  for (const busy of ['arming', 'armed', 'collecting', 'review']) {
    f.setCtlState(busy);
    f.emit({ type: 'shortcut', target: 10 });
  }
  assert.equal(f.ctlCaptures.length, 1, 'non-idle/non-picking states ignore shortcut');
  assert.deepEqual(f.toasts, []);

  f.setCtlState('picking');
  f.emit({ type: 'shortcut', target: 15 });
  assert.equal(f.ctlCaptures.length, 2, 'picking state accepts shortcut');
  assert.equal(f.ctlCaptures[1].target, 15);
});

test('shortcut ignores non-safe-integer targets and non-shortcut events', async () => {
  const f = createShellControlsFixture();
  f.emit({ type: 'frozen', target: 10 });
  f.emit({ type: 'shortcut', target: '10' });
  f.emit({ type: 'shortcut', target: Number.NaN });
  f.emit({ type: 'shortcut', target: 1.5 });
  f.emit({ type: 'shortcut' });
  await flushMicrotasks();
  assert.equal(f.imports.length, 0);
  assert.equal(f.ctlCaptures.length, 0);
  assert.deepEqual(f.toasts, []);
});

test('failed lazy import resets loading state and allows a later shortcut retry', async () => {
  let attempt = 0;
  const f = createShellControlsFixture({
    importImpl: (_url, { mockCtl, mountCalls }) => {
      attempt++;
      if (attempt === 1) return Promise.reject(new Error('network error'));
      return Promise.resolve({
        mountShellCamera(cfg) { mountCalls.push(cfg); return mockCtl; },
      });
    },
  });

  f.emit({ type: 'shortcut', target: 10 });
  await flushMicrotasks();
  assert.deepEqual(f.toasts.map((t) => t.text), ['js.camera.failed']);
  assert.equal(f.ctlCaptures.length, 0);

  f.emit({ type: 'shortcut', target: 10 });
  await flushMicrotasks();
  assert.equal(f.imports.length, 2);
  assert.equal(f.ctlCaptures.length, 1);
  assert.equal(f.ctlCaptures[0].target, 10);
});

test('shCamToggle shares lazy mount and ignores a second click while loading', async () => {
  const load = deferred();
  const f = createShellControlsFixture({
    importImpl: (_url, { mockCtl, mountCalls }) => load.promise.then(() => ({
      mountShellCamera(cfg) { mountCalls.push(cfg); return mockCtl; },
    })),
  });

  f.clickCamera();
  f.clickCamera();
  assert.equal(f.imports.length, 1);

  load.resolve();
  await flushMicrotasks();
  assert.equal(f.ctlToggles.length, 1);
  assert.equal(f.ctlToggles[0].rid, 'sess-1');
});
