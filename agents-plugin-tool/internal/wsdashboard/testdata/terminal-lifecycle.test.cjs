const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const source = readAssetSource('wsdashboard', 'terminal.js');

function element(tag = 'div') {
  return {
    tagName: tag, children: [], attrs: {}, listeners: {}, style: {}, hidden: false,
    clientWidth: 0, clientHeight: 0, classList: { toggle() {} },
    appendChild(c) { this.children.push(c); c.parentNode = this; return c; },
    insertBefore(c, before) { const i = this.children.indexOf(before); this.children.splice(i < 0 ? this.children.length : i, 0, c); c.parentNode = this; return c; },
    removeChild(c) { this.children.splice(this.children.indexOf(c), 1); c.parentNode = null; },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k] ?? null; },
    hasAttribute(k) { return k in this.attrs; },
    removeAttribute(k) { delete this.attrs[k]; },
    toggleAttribute(k, on) { if (on) this.setAttribute(k, ''); else this.removeAttribute(k); },
    addEventListener(k, fn) { (this.listeners[k] ||= []).push(fn); },
    querySelector(selector) { return this.querySelectorAll(selector)[0] || null; },
    querySelectorAll(selector) {
      const out = [];
      for (const c of this.children) {
        if (selector.includes(c.tagName)) out.push(c);
        out.push(...c.querySelectorAll(selector));
      }
      return out;
    },
    focus() {},
  };
}
async function settle() { for (let i = 0; i < 12; i++) await Promise.resolve(); }

test('terminal unmount disposes viewers, never touches saved chat-tab keys, and invalidates old responses across remounts', async () => {
  const root = element('html');
  root.setAttribute('data-rid', 'A'); root.setAttribute('data-term', 'xterm.js');
  const slot = element();
  const nodes = { 'board-term-slot': slot };
  const docListeners = {}, winListeners = {}, requests = [], posts = [], opened = [];
  // The retired chat tabs' keys belong to the conversation gallery's one-time
  // migration (cards-convo.js): the terminal kind neither reads nor writes them.
  const store = new Map([
    ['ws.dashboard.cterm.A', JSON.stringify([{ id: 'ta', num: 1 }])],
    ['ws.dashboard.cterm.B', JSON.stringify([{ id: 'tb', num: 2 }])],
  ]);
  let storeReads = 0, storeWrites = 0, observed = 0, disposed = 0, socketsClosed = 0, disconnected = 0;
  const document = {
    documentElement: root, head: element('head'), body: element('body'), hidden: false,
    createElement: element, getElementById: id => nodes[id] || null,
    addEventListener(k, fn) { (docListeners[k] ||= []).push(fn); },
  };
  const liveCards = [], tasks = [], idle = [];
  const drain = () => { while (tasks.length) tasks.shift()(); };
  const ctx = {
    wsSessionAfterPaint: fn => idle.push(fn),
    document, wsT: k => k, setTimeout: fn => { tasks.push(fn); return tasks.length; }, clearTimeout() {},
    location: { protocol: 'http:', host: 'localhost:4242' },
    MutationObserver: class { observe() { observed++; } },
    ResizeObserver: class { observe() { observed++; } disconnect() {} },
    addEventListener(k, fn) { (winListeners[k] ||= []).push(fn); },
    removeEventListener(k, fn) { winListeners[k] = (winListeners[k] || []).filter(x => x !== fn); },
    fetch: url => new Promise(resolve => requests.push({ url, resolve })),
    localStorage: {
      getItem(key) { storeReads++; return store.get(key) || null; },
      setItem(key, value) { storeWrites++; store.set(key, value); },
      removeItem(key) { storeWrites++; store.delete(key); },
    },
    WsCards: { register() {}, icon: () => '', list: () => liveCards, open(kind, data) { opened.push(data.tid); return null; } },
  };
  ctx.window = ctx; vm.createContext(ctx); vm.runInContext(source, ctx);
  const api = ctx.WsTerm;
  assert.equal(api.hasTabs, undefined, 'the chat-tab API is retired');
  assert.equal(api.syncCtab, undefined);
  const setup = () => api.setup({ post: (route, body, done) => posts.push({ route, body, done }) });
  setup(); api.mount(element());
  assert.equal(requests.length, 0, "mount defers its terminal list");
  idle.shift()();
  assert.equal(requests[0].url, '/s/A/terminals');
  requests[0].resolve({ ok: true, json: () => ({ terminals: [{ id: 'ta' }] }) }); await settle();
  assert.deepEqual(opened, [], 'JSON reconciliation defers terminal opens');
  drain();
  assert.deepEqual(opened, ['ta'], 'a listed terminal opens as a card');
  api.list(() => { throw new Error('retired list callback ran'); });
  api.create({}, () => { throw new Error('retired create callback ran'); });
  liveCards.push({ t: { term: { dispose() { disposed++; } }, ws: { close() { socketsClosed++; } }, ro: { disconnect() { disconnected++; } }, io: { disconnect() { disconnected++; } } } });
  api.unmount();
  assert.deepEqual([disposed, socketsClosed, disconnected], [1, 1, 2]);
  api.unmount();
  assert.deepEqual([disposed, socketsClosed, disconnected], [1, 1, 2], 'disposal is idempotent');
  liveCards.length = 0;
  root.setAttribute('data-rid', 'B'); setup(); api.mount(element());
  assert.equal(requests.length, 2);
  api.list(() => {}); // explicit opening bypasses idle
  idle.shift()();
  assert.equal(requests.length, 3, 'idle shares the in-flight explicit read');
  assert.equal(requests[2].url, '/s/B/terminals');
  requests[1].resolve({ ok: true, json: () => ({ terminals: [{ id: 'ta' }] }) });
  posts[0].done(true, { id: 'late-a' }); await settle();
  assert.equal(api.cacheSafe(), false, 'stale list cannot finish the current list');
  assert.deepEqual(opened, ['ta'], 'stale list and create results open nothing');
  requests[2].resolve({ ok: true, json: () => ({ terminals: [{ id: 'tb' }] }) }); await settle(); drain();
  assert.deepEqual(opened, ['ta', 'tb']);
  assert.equal(api.cacheSafe(), true);
  assert.equal(slot.children.length, 2, 'retained toolbar has one button and one popover');
  assert.equal(docListeners.visibilitychange.length, 1);
  assert.equal(docListeners.mousedown.length, 1);
  assert.equal(winListeners.resize.length, 1);
  api.unmount();
  root.setAttribute('data-rid', 'A'); setup(); api.mount(element());
  api.list(() => {});
  assert.equal(requests[3].url, '/s/A/terminals');
  requests[3].resolve({ ok: true, json: () => ({ terminals: [{ id: 'ta' }] }) }); await settle();
  assert.deepEqual(opened, ['ta', 'tb'], 'explicit folder read does not restore cards');
  idle.shift()(); drain();
  assert.equal(requests.length, 4, 'idle restores from the completed list without another fetch');
  assert.deepEqual(opened, ['ta', 'tb', 'ta']);
  assert.equal(slot.children.length, 2);
  assert.equal(docListeners.visibilitychange.length, 1);
  assert.equal(observed, 2, 'theme observer and toolbar observer are installed once');
  assert.deepEqual([storeReads, storeWrites], [0, 0], 'saved chat-tab keys are left for the gallery migration');
  assert.equal(store.size, 2);
});

test('ordered exit retains card viewers through reap, disconnect and reconciliation', async () => {
  const root = element('html');
  root.setAttribute('data-rid', 'A'); root.setAttribute('data-term', 'xterm.js');
  const listeners = {}, sockets = [], timers = new Map();
  const now = 100;
  let nextTimer = 0, confirms = 0, closes = 0;
  const liveCards = [];
  const ctx = {
    document: { documentElement: root, createElement: element, hidden: false,
      addEventListener(k, fn) { listeners[k] = fn; }, getElementById() { return null; } },
    location: { protocol: 'http:', host: 'localhost' }, wsT: k => k,
    Date: { now: () => now }, atob: s => Buffer.from(s, 'base64').toString('binary'), Uint8Array,
    setTimeout(fn) { timers.set(++nextTimer, fn); return nextTimer; },
    clearTimeout(id) { timers.delete(id); },
    MutationObserver: class { observe() {} },
    fetch: async () => ({ ok: true, json: async () => ({ terminals: [] }) }),
    wsConfirm: async () => { confirms++; return true; },
    WsCards: { register() {}, list: () => liveCards },
    WebSocket: class {
      constructor() { this.readyState = 1; sockets.push(this); }
      send() {}
      close() { this.readyState = 3; this.onclose(); }
    },
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  // Expose the shared private handlers only inside this VM, without shipping test hooks.
  vm.runInContext(source.replace('  window.WsTerm =', '  window.__handlers = { frame, connect, retry, reconcile, closing };\n  window.WsTerm ='), ctx);
  const h = ctx.__handlers;
  assert.ok(h);
  ctx.WsTerm.setup({ post: (route, body, done) => { closes++; done(true, {}); } });
  const c = { data: { tid: 'done' }, el: element(),
    t: { born: 0, last: 0, fails: 0, term: { options: {}, write(b) { this.output = b; }, dispose() {} }, endText: element(), end: element() },
    close() { this.t.gone = true; liveCards.splice(liveCards.indexOf(this), 1); },
    title() {} };
  c.el.isConnected = true;
  liveCards.push(c);
  h.connect(c);
  let ws = sockets.at(-1);
  h.frame(c, { t: 'hello', state: 'exited' });
  assert.equal(c.t.exited, undefined, 'hello must allow replay reconnect');
  h.frame(c, { t: 'exit', exit_code: 7 });
  assert.equal(c.t.exited, undefined, 'only a sequenced exit finishes replay');
  ws.close();
  assert.equal(timers.size, 1);
  h.connect(c); ws = sockets.at(-1);
  h.frame(c, { t: 'out', seq: 1, data: Buffer.from('final output').toString('base64') });
  h.frame(c, { t: 'exit', seq: 2, exit_code: 7 });
  const output = c.t.term.output;
  assert.equal(c.t.end.hidden, false);
  assert.equal(c.t.term.options.disableStdin, true);
  h.frame(c, { t: 'closed', reaped: true });
  ws.close(); h.retry(c); h.connect(c);
  assert.equal(sockets.length, 2, 'no reconnect after ordered exit');
  assert.equal(timers.size, 0, 'exit cancels pending retries');
  h.reconcile(); await settle();
  assert.equal(c.t.gone, undefined, 'missing exited view survives reconciliation');
  assert.equal(c.t.term.output, output, 'scrollback emulator survives reap');
  // Plain closed takes precedence even after ordered exit (explicit-close race).
  h.frame(c, { t: 'closed' });
  assert.equal(c.t.gone, true);

  // Missing views without an exit must disappear rather than retry indefinitely.
  c.t.gone = false; c.t.disposed = false; c.t.exited = null;
  liveCards.push(c);
  h.reconcile(); await settle();
  assert.equal(c.t.gone, true);
  assert.equal(confirms, 0);
  assert.equal(closes, 0);
});

test('disposal cancels viewport refresh and guards delayed viewport and resize callbacks', () => {
  const root = element('html');
  root.setAttribute('data-rid', 'A'); root.setAttribute('data-term', 'xterm.js');
  const timers = new Map(), frames = new Map(), observers = [];
  let next = 0, renderer = { dimensions: {} }, syncs = 0, refreshes = 0, fits = 0, disposals = 0;
  const viewport = {
    _refreshAnimationFrame: null,
    syncScrollArea() { assert.ok(renderer.dimensions); syncs++; },
    _innerRefresh() { assert.ok(renderer.dimensions); refreshes++; this._refreshAnimationFrame = null; },
    reset() { ctx.requestAnimationFrame(() => this.syncScrollArea()); },
    _refresh() { this._refreshAnimationFrame = ctx.requestAnimationFrame(() => this._innerRefresh()); },
  };
  const ctx = {
    document: { documentElement: root, createElement: element, addEventListener() {} },
    wsT: k => k, MutationObserver: class { observe() {} },
    WsCards: { register() {}, list: () => [] },
    getComputedStyle: () => ({ getPropertyValue: () => '' }),
    setTimeout(fn) { timers.set(++next, fn); return next; },
    clearTimeout(id) { timers.delete(id); },
    requestAnimationFrame(fn) { frames.set(++next, fn); return next; },
    cancelAnimationFrame(id) { frames.delete(id); },
    addEventListener() {}, removeEventListener() {},
    ResizeObserver: class {
      constructor(fn) { this.callback = fn; observers.push(this); }
      observe() {}
      disconnect() { this.disconnected = true; }
    },
    FitAddon: { FitAddon: class { proposeDimensions() { fits++; return null; } } },
    Terminal: class {
      constructor() { this.options = {}; this._core = { viewport }; }
      loadAddon() {}
      open() { ctx.setTimeout(() => viewport.syncScrollArea()); }
      attachCustomKeyEventHandler() {}
      onData() {} onBinary() {} onWriteParsed() {}
      dispose() { disposals++; renderer = undefined; }
    },
  };
  ctx.window = ctx; vm.createContext(ctx);
  vm.runInContext(source.replace('  window.WsTerm =', '  window.__handlers = { start, stop };\n  window.WsTerm ='), ctx);
  const c = { data: { tid: 'done' }, t: { host: element(), exited: { code: 0 } } };
  c.t.host.clientWidth = c.t.host.clientHeight = 100;
  const { start, stop } = ctx.__handlers;
  start(c);
  // Both entry points still perform their work while the terminal is alive.
  viewport.syncScrollArea(); viewport._innerRefresh();
  assert.deepEqual([syncs, refreshes], [1, 1]);
  viewport.reset(); viewport._refresh();
  const refreshId = viewport._refreshAnimationFrame;
  const pendingRefresh = frames.get(refreshId);
  observers[0].callback();
  const pendingFit = [...timers.values()].at(-1);
  const fitsBefore = fits;
  stop(c); stop(c);
  assert.equal(disposals, 1);
  assert.equal(observers[0].disconnected, true);
  assert.equal(frames.has(refreshId), false, 'owned viewport refresh frame is cancelled');
  assert.equal(viewport._refreshAnimationFrame, null);
  // Dispatch callbacks already queued before cancellation, including the
  // unowned constructor timeout and reset frame from xterm 5.5.
  for (const fn of timers.values()) fn();
  for (const fn of frames.values()) fn();
  pendingRefresh(); pendingFit(); observers[0].callback();
  assert.deepEqual([syncs, refreshes, fits], [1, 1, fitsBefore], 'disposed callbacks never reach renderer or fit addon');
});

function missingWorld() {
  const root = element('html'); root.setAttribute('data-rid', 'A'); root.setAttribute('data-term', 'xterm.js');
  const tasks = [], requests = [], opened = [], spans = [], live = [];
  const ctx = {
    document: { documentElement: root, createElement: element, addEventListener() {}, getElementById: () => null },
    wsT: k => k, MutationObserver: class { observe() {} },
    setTimeout: f => { tasks.push(f); return tasks.length; }, clearTimeout() {},
    fetch: () => new Promise(resolve => requests.push(resolve)),
    WsJank: { begin(kind, op) { return { op }; }, end(tok, meta) { spans.push({ op: tok.op, ...meta }); } },
    WsCards: { register() {}, list: () => live, open(kind, data) {
      opened.push(data.tid);
      const c = { data, t: {}, close() { ctx.__handlers.stop(c); live.splice(live.indexOf(c), 1); } };
      live.push(c); return c;
    } },
  };
  ctx.window = ctx; vm.createContext(ctx);
  vm.runInContext(source.replace('  window.WsTerm =', '  window.__handlers = { reconcile, stop };\n  window.WsTerm ='), ctx);
  ctx.WsTerm.setup({});
  const reply = async ids => { requests.shift()({ ok: true, json: async () => ({ terminals: ids.map(id => ({ id })) }) }); await settle(); };
  return { ctx, tasks, opened, spans, live, reply, reconcile: ctx.__handlers.reconcile };
}
test('missing terminal cards open one per yielded task and skip cards opened or closed meanwhile', async () => {
  const w = missingWorld();
  w.reconcile(); await w.reply(['one', 'two', 'three', 'four']);
  assert.deepEqual(w.opened, []);
  assert.equal(w.ctx.WsTerm.cacheSafe(), false, 'restoration stays uncached until all opens settle');
  w.tasks.shift()();
  assert.deepEqual(w.opened, ['one']);
  // An explicit open and close after JSON must not resurrect a pending card.
  const closed = w.ctx.WsCards.open('term', { tid: 'two' }); closed.close();
  w.ctx.WsCards.open('term', { tid: 'three' });
  while (w.tasks.length) w.tasks.shift()();
  assert.deepEqual(w.opened, ['one', 'two', 'three', 'four']);
  assert.equal(w.ctx.WsTerm.cacheSafe(), true);
  const slices = w.spans.filter(s => s.op === 'terminal:open-missing');
  assert.deepEqual(slices.map(s => [s.slice, s.count, s.remaining]), [[0, 1, 3], [1, 0, 2], [2, 0, 1], [3, 1, 0]]);
  assert.ok(slices.every(s => s.deferred && !s.cancelled));
  assert.equal(w.spans[0].op, 'terminal:reconcile');
});
for (const owner of ['sessionEpoch', 'listSeq']) test('missing opens discard stale tasks after ' + owner + ' changes', async () => {
  const w = missingWorld();
  w.reconcile(); await w.reply(['old-one', 'old-two']);
  if (owner === 'sessionEpoch') { w.ctx.WsTerm.unmount(); w.ctx.WsTerm.setup({}); }
  else w.reconcile();
  w.tasks.shift()();
  assert.deepEqual(w.opened, []);
  assert.equal(w.spans.find(s => s.op === 'terminal:open-missing').cancelled, true);
  w.reconcile(); await w.reply(['fresh']);
  // listSeq case shares the new pending list between both reconcile callers.
  while (w.tasks.length) w.tasks.shift()();
  assert.deepEqual(w.opened, ['fresh']);
});
