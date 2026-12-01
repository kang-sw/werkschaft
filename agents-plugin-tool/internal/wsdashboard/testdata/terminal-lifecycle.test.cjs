const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../assets/terminal.js'), 'utf8');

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
        if (selector.includes(c.tagName) || selector === '[data-ctab-add-term]' && c.hasAttribute('data-ctab-add-term')) out.push(c);
        out.push(...c.querySelectorAll(selector));
      }
      return out;
    },
    focus() {},
  };
}
async function settle() { for (let i = 0; i < 12; i++) await Promise.resolve(); }

test('terminal unmount preserves saved tabs, disposes viewers, and invalidates old responses across remounts', async () => {
  const root = element('html');
  root.setAttribute('data-rid', 'A'); root.setAttribute('data-term', 'xterm.js');
  const slot = element(), ctabs = element(), grid = element(), add = element('button');
  add.setAttribute('data-ctab-add-term', ''); ctabs.appendChild(add);
  const nodes = { 'board-term-slot': slot, ctabs, grid };
  const docListeners = {}, winListeners = {}, requests = [], posts = [], opened = [], staged = [];
  const store = new Map([
    ['ws.dashboard.cterm.A', JSON.stringify([{ id: 'ta', num: 1 }])],
    ['ws.dashboard.cterm.B', JSON.stringify([{ id: 'tb', num: 2 }])],
  ]);
  let storeWrites = 0, observed = 0, disposed = 0, socketsClosed = 0, disconnected = 0;
  const document = {
    documentElement: root, head: element('head'), body: element('body'), hidden: false,
    createElement: element, getElementById: id => nodes[id] || null,
    addEventListener(k, fn) { (docListeners[k] ||= []).push(fn); },
  };
  const liveCards = [];
  const ctx = {
    document, wsT: k => k, setTimeout: () => 1, clearTimeout() {},
    location: { protocol: 'http:', host: 'localhost:4242' },
    MutationObserver: class { observe() { observed++; } },
    ResizeObserver: class { observe() { observed++; } disconnect() {} },
    addEventListener(k, fn) { (winListeners[k] ||= []).push(fn); },
    removeEventListener(k, fn) { winListeners[k] = (winListeners[k] || []).filter(x => x !== fn); },
    fetch: url => new Promise(resolve => requests.push({ url, resolve })),
    localStorage: {
      getItem: key => store.get(key) || null,
      setItem(key, value) { storeWrites++; store.set(key, value); },
      removeItem(key) { storeWrites++; store.delete(key); },
    },
    WsCards: { register() {}, icon: () => '', list: () => liveCards, open(kind, data) { opened.push(data); return null; } },
  };
  ctx.window = ctx; vm.createContext(ctx); vm.runInContext(source, ctx);
  const api = ctx.WsTerm;
  const setup = () => api.setup({ post: (route, body, done) => posts.push({ route, body, done }), stage: fn => staged.push(fn) });
  setup(); api.mount(element());
  assert.equal(requests[0].url, '/s/A/terminals');
  requests[0].resolve({ ok: true, json: () => ({ terminals: [{ id: 'ta' }] }) }); await settle();
  assert.equal(api.hasTabs(), true);
  assert.equal(ctabs.children.length, 2);
  assert.equal(opened.length, 0, 'saved terminal restores as a chat tab');
  api.list(() => { throw new Error('retired list callback ran'); });
  api.create({}, () => { throw new Error('retired create callback ran'); });
  const savedA = store.get('ws.dashboard.cterm.A'), writesBefore = storeWrites;
  liveCards.push({ t: { term: { dispose() { disposed++; } }, ws: { close() { socketsClosed++; } }, ro: { disconnect() { disconnected++; } }, io: { disconnect() { disconnected++; } } } });
  api.unmount();
  assert.equal(api.hasTabs(), false);
  assert.equal(ctabs.children.length, 1);
  assert.equal(storeWrites, writesBefore, 'unmount never rewrites tab placement');
  assert.equal(store.get('ws.dashboard.cterm.A'), savedA);
  assert.deepEqual([disposed, socketsClosed, disconnected], [1, 1, 2]);
  api.unmount();
  assert.deepEqual([disposed, socketsClosed, disconnected], [1, 1, 2], 'disposal is idempotent');
  liveCards.length = 0;
  root.setAttribute('data-rid', 'B'); setup(); api.mount(element());
  assert.equal(requests[2].url, '/s/B/terminals');
  requests[1].resolve({ ok: true, json: () => ({ terminals: [{ id: 'ta' }] }) });
  posts[0].done(true, { id: 'late-a' }); await settle();
  assert.equal(api.cacheSafe(), false, 'stale list cannot finish the current list');
  assert.equal(api.hasTabs(), false);
  requests[2].resolve({ ok: true, json: () => ({ terminals: [{ id: 'tb' }] }) }); await settle();
  assert.equal(api.hasTabs(), true);
  assert.equal(ctabs.children[0].getAttribute('data-ctab-tid'), 'tb');
  assert.equal(opened.length, 0);
  assert.equal(store.get('ws.dashboard.cterm.A'), savedA);
  assert.equal(slot.children.length, 2, 'retained toolbar has one button and one popover');
  assert.equal(grid.children.length, 1, 'retained terminal pane container is reused');
  assert.equal(docListeners.visibilitychange.length, 1);
  assert.equal(docListeners.mousedown.length, 1);
  assert.equal(winListeners.resize.length, 1);
  api.unmount();
  root.setAttribute('data-rid', 'A'); setup(); api.mount(element());
  assert.equal(requests[3].url, '/s/A/terminals');
  requests[3].resolve({ ok: true, json: () => ({ terminals: [{ id: 'ta' }] }) }); await settle();
  assert.equal(ctabs.children[0].getAttribute('data-ctab-tid'), 'ta', 'returning to A restores its saved tab');
  assert.equal(store.get('ws.dashboard.cterm.A'), savedA);
  assert.equal(slot.children.length, 2);
  assert.equal(docListeners.visibilitychange.length, 1);
  assert.equal(observed, 2, 'theme observer and toolbar observer are installed once');
  staged[0]();
  assert.equal(document.head.children.length, 0, 'retired staged tab cannot start an emulator');
});

test('ordered exit retains card and tab viewers through reap, disconnect and reconciliation', async () => {
  for (const isTab of [false, true]) {
    const root = element('html');
    root.setAttribute('data-rid', 'A'); root.setAttribute('data-term', 'xterm.js');
    const ctabs = element(), panes = element(), listeners = {}, sockets = [], timers = new Map();
    const now = 100;
    let nextTimer = 0, confirms = 0, closes = 0;
    const storage = new Map();
    const liveCards = [];
    const ctx = {
      document: { documentElement: root, createElement: element, hidden: false,
        addEventListener(k, fn) { listeners[k] = fn; }, getElementById() { return null; } },
      location: { protocol: 'http:', host: 'localhost' }, wsT: k => k,
      Date: { now: () => now }, atob: s => Buffer.from(s, 'base64').toString('binary'), Uint8Array,
      setTimeout(fn) { timers.set(++nextTimer, fn); return nextTimer; },
      clearTimeout(id) { timers.delete(id); },
      MutationObserver: class { observe() {} },
      localStorage: { getItem: k => storage.get(k), setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k) },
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
    vm.runInContext(source.replace('  window.WsTerm =', '  window.__handlers = { frame, connect, retry, reconcile, closing, closeTab, removeTab, reconcileTabs, saveTabStore, add: function(c) { tabList.push(c); tabUI.ctabs = c.tabEl.parentNode; tabUI.panes = c.paneEl.parentNode; } };\n  window.WsTerm ='), ctx);
    const h = ctx.__handlers;
    assert.ok(h);
    ctx.WsTerm.setup({ post: (route, body, done) => { closes++; done(true, {}); } });
    const c = { isTab, data: { tid: 'done' }, el: element(), tabEl: element(), paneEl: element(),
      t: { born: 0, last: 0, fails: 0, term: { options: {}, write(b) { this.output = b; }, dispose() {} }, endText: element(), end: element() },
      close() { if (isTab) h.removeTab('done'); else { this.t.gone = true; liveCards.splice(liveCards.indexOf(this), 1); } },
      title() {} };
    c.el.isConnected = true; ctabs.appendChild(c.tabEl); panes.appendChild(c.paneEl);
    if (isTab) h.add(c); else liveCards.push(c);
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
    if (isTab) assert.equal(ctabs.children.length, 0, 'plain closed removes the exited tab');

    // Missing views without an exit must disappear rather than retry indefinitely.
    c.t.gone = false; c.t.disposed = false; c.t.exited = null;
    if (!isTab) liveCards.push(c);
    else { ctabs.appendChild(c.tabEl); panes.appendChild(c.paneEl); h.add(c); }
    h.reconcile(); await settle();
    assert.equal(c.t.gone, true);
    assert.equal(confirms, 0);
    assert.equal(closes, 0);
  }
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
  const c = { isTab: true, data: { tid: 'done' }, t: { host: element(), exited: { code: 0 } } };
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
