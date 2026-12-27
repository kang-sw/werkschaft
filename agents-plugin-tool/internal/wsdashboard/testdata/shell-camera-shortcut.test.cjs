const assert = require('node:assert/strict');
const { test } = require('node:test');
const vm = require('node:vm');
const { getEventListeners } = require('node:events');
const { readAssetSource } = require('./asset-source.cjs');

function deferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

async function flushMicrotasks(turns = 8) {
  for (let i = 0; i < turns; i++) await Promise.resolve();
}

function createReceiverFrame(rid = 'sess1') {
  const view = new EventTarget();
  const ctext = {
    wsc: {},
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
      contentWindow: view,
      contentDocument: {
        defaultView: view,
        addEventListener() {},
        querySelector() { return null; },
        querySelectorAll() { return []; },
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
    readyState: opts.readyState || 'complete',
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

  const ent = opts.receiver === undefined ? createReceiverFrame('sess1') : opts.receiver;
  const win = Object.assign(new EventTarget(), {
    WsDesktopCaps: caps,
    wsWindowCamera: camera,
    werkschaftDesktop: opts.werkschaftDesktop ?? false,
    WsShellHost: {
      activeLead() { return ent ? { rid: ent.f.rid, label: 'Lead ' + ent.f.rid } : null; },
    },
    WsToast: {
      show(text, options) { toasts.push({ text, options }); },
    },
  });

  const ctx = {
    shell: true,
    $: (id) => (id === 'camera' ? btn : null),
    shOn: ent,
    shFrames: ent ? [ent] : [],
    shWant: null,
    shSend: opts.send || (() => {}),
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
        openFrozenOverlay: opts.openFrozenOverlay,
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
    win, camera: defaultCamera,
    fireDoc(type) { docListeners.get(type)?.({ type }); },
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

for (const [signal, readyState, fire] of [
  ['werkschaft-update-ready', 'complete', (f) => f.win.dispatchEvent(new Event('werkschaft-update-ready'))],
  ['DOMContentLoaded', 'loading', (f) => f.fireDoc('DOMContentLoaded')],
]) {
  test(`a desktop bridge installed after evaluation unhides #camera on ${signal}`, () => {
    const f = createShellControlsFixture({ camera: null, caps: null, readyState });
    assert.equal(f.btn.hidden, true, 'a plain browser hides the button');

    f.win.werkschaftDesktop = Object.freeze({ update: {} });
    fire(f);

    assert.equal(f.btn.hidden, false);
    assert.equal(f.attrs.get('data-camera'), 'unavailable');
  });
}

test('a late wsWindowCamera.onEvent binds once across every late signal', () => {
  const f = createShellControlsFixture({ camera: null, readyState: 'loading' });
  assert.equal(f.eventListeners.length, 0);

  f.win.wsWindowCamera = f.camera;
  f.fireDoc('DOMContentLoaded');
  f.win.dispatchEvent(new Event('werkschaft-update-ready'));
  f.fireDoc('ws-shell-route');
  f.fireDoc('ws-shell-route');

  assert.equal(f.eventListeners.length, 1);
  assert.equal(f.attrs.get('data-camera'), 'ready');
});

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
  const secondFrame = createReceiverFrame('sess2');
  f.setReceiver(secondFrame);

  load.resolve();
  await flushMicrotasks();

  assert.equal(f.mountCalls.length, 1);
  assert.equal(f.ctlCaptures.length, 1);
  assert.equal(f.ctlCaptures[0].target, 42);
  assert.equal(f.ctlCaptures[0].entry.rid, 'sess1', 'receiver pin captured before lazy import');
  assert.deepEqual(f.toasts, []);

  // Subsequent shortcut once mounted invokes capture synchronously without re-importing.
  f.emit({ type: 'shortcut', target: 7 });
  assert.equal(f.imports.length, 1);
  assert.equal(f.ctlCaptures.length, 2);
  assert.equal(f.ctlCaptures[1].target, 7);
  assert.equal(f.ctlCaptures[1].entry.rid, 'sess2');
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
  assert.equal(f.ctlToggles[0].rid, 'sess1');
});

// Run the two production message listeners in separate realms. Queue both
// directions so tests can drop, delay or replay a delivery independently.
async function openReview(result = { ok: true }) {
  const ent = createReceiverFrame();
  const { contentWindow: frame, contentDocument: doc } = ent.el;
  const focusCalls = [];
  ent.el.focus = opts => focusCalls.push(['iframe', opts ? { ...opts } : opts]);
  const ctext = doc.getElementById('ctext');
  ctext.focus = opts => focusCalls.push(['ctext', opts ? { ...opts } : opts]);
  const sent = [], replies = [], insertions = [], steers = [], closed = [];
  const location = { origin: 'https://dashboard.test' };
  const layer = { children: [], appendChild(el) { this.children.push(el); } };
  let overlay;
  const f = createShellControlsFixture({
    receiver: ent,
    send(to, wsShell, fields) { sent.push({ to, data: structuredClone({ wsShell, ...fields }) }); },
    openFrozenOverlay(config) {
      overlay = config;
      return { layer, close: config.onClose };
    },
  });
  const shell = f.ctx.window;
  const popups = [];
  shell.BoardPopupComposer = class {
    constructor(opts) { this.opts = opts; popups.push(this); }
    getElement() { return this; }
    open(target) { this.target = target; }
    destroy() { this.destroyed = true; }
  };
  Object.assign(f.ctx, {
    Blob, URL, location, compact: false, framed: false,
    shSettingsDialog: null, shSettingsEntry: null, shTop: null,
    shEnt(source) { return f.ctx.shFrames.find(e => e.el.contentWindow === source); },
  });
  const schema = readAssetSource('wsdashboard', 'shell.js');
  const bridge = readAssetSource('wsdashboard', 'dashboard-shell-bridge.js');
  vm.runInContext(schema, f.ctx);
  vm.runInContext(bridge, f.ctx);

  Object.assign(frame, {
    frameElement: ent.el, parent: shell, location,
    WsComposer: { addPreviewRegionCapture(spec) { insertions.push(spec); return result; } },
  });
  const receiver = vm.createContext({
    window: frame, Blob, URL, location, doc, root: doc.documentElement, rid: ent.f.rid,
    history: {}, shell: false, framed: true, compact: false, shHidden: false,
    wsReadPhase() {},
    sendAndSteerAll() {
      const receipt = ent.el.wsCameraApply(doc, sent.at(-1).data);
      steers.push({ inserted: insertions.length, verdict: receipt.ok });
    },
    shPost(wsShell, fields) {
      if (wsShell === 'camera-ack') replies.push({ wsShell, ...fields });
    },
  });
  vm.runInContext(schema, receiver);
  vm.runInContext(bridge, receiver);
  receiver.shFrameInit();

  f.emit({ type: 'shortcut', target: 10 });
  await flushMicrotasks();
  const pin = f.ctlCaptures[0].entry;
  const host = f.mountCalls[0].host;
  const review = host.openReview(pin, { id: 'capture' }, reason => closed.push(reason));
  const request = {
    captureId: 'capture', requestId: 'request1',
    spec: {
      card: 'window', raster: 'ok', lineage: null, lineageState: 'empty', projection: null, note: 'Typed',
      image: new Blob(['png'], { type: 'image/png' }), rect: { x: 0, y: 0, width: 50, height: 50 },
      context: { v: 1, source: 'main', partial: false, truncated: false, hits: [], nodes: [] },
    },
  };
  function message(view, data, source, origin = location.origin) {
    view.dispatchEvent(Object.assign(new Event('message'), { source, origin, data }));
  }
  return {
    ent, frame, doc, shell, pin, host, overlay, review, layer, popups, closed, focusCalls, ctx: f.ctx,
    sent, replies, insertions, steers, request,
    send(data, source = shell, origin) { message(frame, data, source, origin); },
    ack(data, source = frame, origin) { message(shell, data, source, origin); },
    attach(apply = request, sendAndSteer = false) {
      const controller = new AbortController();
      const reply = overlay.host.attach(apply, controller.signal, sendAndSteer);
      return { controller, reply, data: sent.at(-1)?.data };
    },
  };
}

test('review omits pre-attach note popup, focuses pinned composer on applied close, and releases pagehide listener', async () => {
  const f = await openReview();
  assert.equal(f.overlay.doc, f.ctx.doc);
  assert.equal(f.overlay.recipient, f.pin.label);
  assert.equal('openCaptureNote' in f.overlay.host, false);
  assert.equal(getEventListeners(f.frame, 'pagehide').length, 1);
  assert.equal(f.popups.length, 0);
  assert.equal(f.sent.length, 0);
  f.review.close('cancel');
  assert.equal(f.popups.length, 0);
  assert.deepEqual(f.focusCalls, [], 'cancel does not focus the composer');
  assert.equal(getEventListeners(f.frame, 'pagehide').length, 0);
  assert.deepEqual(f.closed, ['cancel']);

  // On applied close without sendAndSteer, focus lands on the pinned frame and #ctext.
  const f2 = await openReview();
  const pending = f2.attach({ ...f2.request, spec: { ...f2.request.spec, note: '' } }, false);
  f2.send(pending.data);
  f2.ack(f2.replies[0]);
  assert.deepEqual({ ...await pending.reply }, { ok: true, reason: '' });
  f2.review.close('applied');
  assert.deepEqual(f2.focusCalls, [
    ['iframe', { preventScroll: true }],
    ['ctext', { preventScroll: true }],
  ]);
  assert.equal(getEventListeners(f2.frame, 'pagehide').length, 0);
  assert.deepEqual(f2.closed, ['applied']);

  // sendAndSteer=true skips post-attach composer focus.
  const f3 = await openReview();
  const steered = f3.attach(f3.request, true);
  f3.send(steered.data);
  f3.ack(f3.replies[0]);
  await steered.reply;
  f3.review.close('applied');
  assert.deepEqual(f3.focusCalls, []);
});

test('Apply accepts only the pinned source, origin, document, generation and correlated ack', async () => {
  const f = await openReview();
  const { reply, data } = f.attach();
  assert.equal(f.sent[0].to, f.ent);
  assert.equal(data.wsShell, 'camera-attach');
  assert.equal(data.rid, f.pin.rid);
  assert.equal(data.gen, f.pin.gen);
  const foreign = createReceiverFrame('sess2');
  f.ctx.shFrames.push(foreign);
  const changes = [{ gen: data.gen + 1 }, { rid: 'sess2' }, { captureId: 'other' }, { requestId: 'old' }];
  f.send(data, foreign.el.contentWindow);
  f.send(data, f.shell, 'https://other.test');
  for (const patch of changes) f.send({ ...data, ...patch });
  assert.equal(f.ent.el.wsCameraApply(foreign.el.contentDocument, data), null);
  assert.equal(f.insertions.length, 0);
  assert.equal(f.replies.length, 0);
  f.send({ ...data, sendAndSteer: true, spec: { ...data.spec, sendAndSteer: true } });
  assert.deepEqual(f.steers, [], 'message fields cannot promote a plain Apply');
  assert.equal(f.insertions.length, 1);
  assert.equal(f.insertions[0].note, 'Typed');
  const ack = f.replies[0];
  assert.deepEqual(ack, {
    wsShell: 'camera-ack', captureId: 'capture', requestId: 'request1',
    rid: f.pin.rid, gen: f.pin.gen, ok: true, reason: '',
  });
  f.ack(ack, foreign.el.contentWindow);
  f.ack(ack, f.frame, 'https://other.test');
  for (const patch of changes) f.ack({ ...ack, ...patch });
  assert.ok(f.ent.el.wsCameraApply(f.doc, data), 'foreign replies leave the original Apply pending');
  f.ack(ack);
  assert.deepEqual({ ...await reply }, { ok: true, reason: '' });
  assert.equal(f.ent.el.wsCameraApply, undefined);
  f.review.close('applied');
});

for (const ok of [true, false]) {
  test('a lost ack replays the saved ' + (ok ? 'success' : 'refusal') + ' without a second composer call', async () => {
    const result = { ok, reason: ok ? '' : 'unsupported' };
    const f = await openReview(result);
    const first = f.attach(f.request, true);
    assert.equal('sendAndSteer' in first.data, false);
    assert.equal('sendAndSteer' in first.data.spec, false);
    f.send(first.data);
    assert.deepEqual(f.steers, ok ? [{ inserted: 1, verdict: true }] : []);
    assert.equal(f.insertions.length, 1);
    assert.equal(f.replies.length, 1);
    const prior = f.ent.el.wsCameraApply;
    const receipt = prior(f.doc, first.data);
    first.controller.abort();
    assert.deepEqual({ ...await first.reply }, { ok: false, reason: 'timeout' });
    assert.equal(f.ent.el.wsCameraApply, undefined);
    f.send(first.data);
    assert.equal(f.replies.length, 1, 'no replay outside a live Apply');
    const retry = f.attach(f.request, true);
    assert.equal(prior(f.doc, first.data), null);
    assert.equal(f.ent.el.wsCameraApply(f.doc, retry.data), receipt);
    f.send(retry.data, {});
    f.send(retry.data, f.shell, 'https://other.test');
    f.send({ ...retry.data, gen: retry.data.gen + 1 });
    assert.equal(f.replies.length, 1, 'replay still requires the correct source, origin and generation');
    f.send(retry.data);
    assert.equal(f.insertions.length, 1);
    assert.deepEqual(f.replies[1], f.replies[0]);
    assert.deepEqual(f.steers, ok ? [{ inserted: 1, verdict: true }] : []);
    f.ack(f.replies[1]);
    assert.deepEqual({ ...await retry.reply }, result);
    assert.equal(getEventListeners(retry.controller.signal, 'abort').length, 0);
    f.review.close(ok ? 'applied' : 'cancel');
  });
}

test('a chord after a lost plain Apply ack cannot flush a later draft', async () => {
  const f = await openReview();
  const first = f.attach();
  f.send(first.data);
  first.controller.abort();
  await first.reply;
  const retry = f.attach(f.request, true);
  f.send(retry.data);
  f.ack(f.replies[1]);
  assert.equal((await retry.reply).ok, true);
  assert.equal(f.insertions.length, 1);
  assert.deepEqual(f.steers, []);
  f.review.close('applied');
});

test('an undelivered chord does not authorize a later plain retry', async () => {
  const f = await openReview();
  const first = f.attach(f.request, true);
  first.controller.abort();
  await first.reply;
  const retry = f.attach();
  f.send(first.data);
  f.send(retry.data);
  f.ack(f.replies[1]);
  assert.equal((await retry.reply).ok, true);
  assert.equal(f.insertions.length, 1);
  assert.deepEqual(f.steers, []);
  f.review.close('applied');
});

test('a pin invalidated during insertion cannot send', async () => {
  const f = await openReview();
  const pending = f.attach(f.request, true);
  f.frame.WsComposer.addPreviewRegionCapture = () => {
    f.ent.camGen++;
    return { ok: true };
  };
  f.send(pending.data);
  assert.deepEqual(f.steers, []);
  pending.controller.abort();
  await pending.reply;
  f.review.close('cancel');
});

test('an edited Apply cannot be completed by a late ack or replay an old receipt', async () => {
  const f = await openReview();
  const first = f.attach();
  f.send(first.data);
  first.controller.abort();
  await first.reply;
  const second = f.attach({ ...f.request, requestId: 'request2', spec: { ...f.request.spec, note: 'edited' } });
  f.ack(f.replies[0]);
  f.send(first.data);
  f.send(second.data);
  assert.deepEqual(f.insertions.map(spec => spec.note), ['Typed', 'edited']);
  assert.equal(f.replies.length, 2);
  f.ack(f.replies[1]);
  assert.equal((await second.reply).ok, true);
  f.review.close('applied');
});

for (const change of ['pagehide', 'replacement document', 'swapping']) {
  test('a stale pin blocks queued and retried Apply after ' + change, async () => {
    const f = await openReview();
    const pending = f.attach(f.request, true);
    if (change === 'pagehide') f.frame.dispatchEvent(new Event('pagehide'));
    if (change === 'replacement document') f.ent.el.contentDocument = createReceiverFrame().el.contentDocument;
    if (change === 'swapping') f.ent.swapping = true;
    assert.equal(f.host.alive(f.pin), false);
    f.send(pending.data);
    assert.equal(f.insertions.length, 0);
    assert.deepEqual(f.steers, []);
    assert.equal(f.replies.length, 0);
    pending.controller.abort();
    await pending.reply;
    assert.deepEqual({ ...await f.attach().reply }, { ok: false, reason: 'no-session' });
    assert.equal(f.sent.length, 1);
    assert.equal(f.ent.el.wsCameraApply, undefined);
    f.review.close('cancel');
  });
}

test('a saved success cannot be replayed into a receiver that lost its composer', async () => {
  const f = await openReview();
  const first = f.attach();
  f.send(first.data);
  assert.equal(f.replies[0].ok, true);
  first.controller.abort();
  await first.reply;

  // The shell still sees a live input, but the frame has lost its capsule editor.
  f.doc.getElementById('ctext').wsc = null;
  const retry = f.attach();
  f.send(retry.data);
  assert.equal(f.insertions.length, 1);
  assert.equal(f.replies.length, 2);
  f.ack(f.replies[1]);
  assert.deepEqual({ ...await retry.reply }, { ok: false, reason: 'no-session' });
  f.review.close('no-session');
});
