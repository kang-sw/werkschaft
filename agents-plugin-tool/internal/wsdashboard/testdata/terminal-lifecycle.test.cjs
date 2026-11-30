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
