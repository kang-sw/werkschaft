'use strict';
// ui/strip.js against a stubbed DOM and the strip preload's API
// (window.werkschaftStripNative). Replaces scripts/test-strip.cjs, which drove
// the Tauri invoke bridge.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const UI = path.resolve(__dirname, '../ui');
const source = fs.readFileSync(path.join(UI, 'strip.js'), 'utf8');

function classList() {
  const set = new Set();
  return {
    set,
    add: (c) => set.add(c),
    remove: (c) => set.delete(c),
    toggle: (c, on) => { if (on) set.add(c); else set.delete(c); },
    contains: (c) => set.has(c),
  };
}

function element({ dataset = {}, rect = { left: 0, bottom: 0 } } = {}) {
  const listeners = {};
  const attrs = new Map();
  return {
    dataset, classList: classList(), textContent: '', title: '', listeners, attrs,
    setAttribute: (k, v) => attrs.set(k, v),
    getBoundingClientRect: () => rect,
    addEventListener: (type, fn) => { listeners[type] = fn; },
  };
}

// Loads strip.js with a fake native API whose popup is answered per call.
function load({ popup, native = true } = {}) {
  const calls = [];
  const pending = [];
  const subscribed = {};
  const title = element();
  const max = element({ dataset: { cap: 'toggle-maximize' } });
  const min = element({ dataset: { cap: 'minimize' } });
  const close = element({ dataset: { cap: 'close' } });
  const menus = ['File', 'Edit'].map((m, i) => element({ dataset: { menu: m }, rect: { left: 10 + i * 40, bottom: 0 } }));
  const strip = element({ rect: { left: 0, bottom: 34 } });
  const rootEl = element();
  const docListeners = {};
  const doc = {
    documentElement: rootEl,
    getElementById: (id) => (id === 'title' ? title : strip),
    querySelector: (sel) => { assert.equal(sel, '.cap.max'); return max; },
    querySelectorAll: (sel) => (sel === '.menu' ? menus : [min, max, close]),
    addEventListener: (type, fn) => { docListeners[type] = fn; },
  };
  const api = {
    popup: popup || ((menu, x, y) => { calls.push(['popup', menu, x, y]); return new Promise((resolve) => pending.push(resolve)); }),
    minimize: () => calls.push(['minimize']),
    toggleMaximize: () => calls.push(['toggleMaximize']),
    close: () => calls.push(['close']),
    onState: (cb) => { subscribed.state = cb; },
    onOpenMenu: (cb) => { subscribed.open = cb; },
  };
  const ctx = { document: doc, Array, Object, Promise };
  if (native) ctx.werkschaftStripNative = api;
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(source, ctx);
  return { ctx, calls, pending, subscribed, title, max, min, close, menus, rootEl, docListeners };
}

const flush = () => new Promise((r) => setImmediate(r));

test('caption buttons send their command on a primary click only', () => {
  const s = load();
  s.min.listeners.click({ button: 0 });
  s.max.listeners.click({ button: 0 });
  s.close.listeners.click({ button: 0 });
  s.min.listeners.click({ button: 2 });
  assert.deepEqual(s.calls, [['minimize'], ['toggleMaximize'], ['close']]);
});

test('the strip markup names exactly the commands strip.js knows', () => {
  const html = fs.readFileSync(path.join(UI, 'strip.html'), 'utf8');
  const caps = [...html.matchAll(/data-cap="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(caps, ['minimize', 'toggle-maximize', 'close']);
  const menus = [...html.matchAll(/data-menu="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(menus, require('../electron/window-chrome.cjs').MENUS.slice());
});

test('the drag area is CSS: the strip drags, menus and caps do not, and no :has(', () => {
  const css = fs.readFileSync(path.join(UI, 'strip.css'), 'utf8');
  assert.ok(!css.includes(':has('));
  assert.match(css, /-webkit-app-region:\s*drag/);
  assert.match(css, /\.menu,\s*\.cap\s*\{[^}]*-webkit-app-region:\s*no-drag/);
  // No page-side drag handler any more: the strip element gets no mousedown.
  const s = load();
  assert.equal(s.ctx.document.getElementById('strip').listeners.mousedown, undefined);
});

test('a menu label pops the native menu once and releases the guard when it closes', async () => {
  const s = load();
  const down = (button, label = s.menus[0]) => label.listeners.mousedown({ button, preventDefault() {} });
  down(2);
  assert.equal(s.calls.length, 0);
  down(0);
  assert.deepEqual(s.calls, [['popup', 'File', 10, 34]]);
  assert.ok(s.menus[0].classList.contains('is-open'));
  down(0);
  down(0, s.menus[1]);
  assert.equal(s.calls.length, 1, 'no second popup while one is open');
  s.pending[0](true);
  await flush();
  assert.ok(!s.menus[0].classList.contains('is-open'));
  down(0, s.menus[1]);
  assert.deepEqual(s.calls[1], ['popup', 'Edit', 50, 34]);
});

test('the guard is released even when the popup throws or rejects', async () => {
  for (const popup of [() => { throw new Error('x'); }, () => Promise.reject(new Error('x'))]) {
    const s = load({ popup });
    s.ctx.werkschaftStrip.openMenu('Edit');
    await flush();
    assert.ok(!s.menus[1].classList.contains('is-open'));
    s.ctx.werkschaftStrip.openMenu('Edit');
    await flush();
    assert.ok(!s.menus[1].classList.contains('is-open'));
  }
});

test('the shell\'s keyboard open goes through the same popup; unknown menus are ignored', () => {
  const s = load();
  s.subscribed.open('Nope');
  assert.equal(s.calls.length, 0);
  s.subscribed.open('Edit');
  assert.deepEqual(s.calls, [['popup', 'Edit', 50, 34]]);
});

test('state pushes apply maximized, focus, title, theme and hover states', () => {
  const s = load();
  const set = s.subscribed.state;
  assert.equal(set, s.ctx.werkschaftStrip.set);
  set({ maximized: true, focused: false, title: 'Doc', theme: 'dark', maxHover: true, maxPressed: true });
  assert.ok(s.rootEl.classList.contains('maximized'));
  assert.ok(s.rootEl.classList.contains('unfocused'));
  assert.equal(s.max.attrs.get('aria-label'), 'Restore');
  assert.equal(s.title.textContent, 'Doc');
  assert.equal(s.title.title, 'Doc');
  assert.equal(s.rootEl.dataset.theme, 'dark');
  assert.ok(s.max.classList.contains('is-hover') && s.max.classList.contains('is-pressed'));
  set({ maximized: false, focused: true, theme: 'sepia', maxHover: false, maxPressed: false });
  assert.ok(!s.rootEl.classList.contains('maximized'));
  assert.ok(!s.rootEl.classList.contains('unfocused'));
  assert.equal(s.max.attrs.get('aria-label'), 'Maximize');
  assert.equal(s.rootEl.dataset.theme, undefined);
  set({ title: 5 });
  set(null);
  assert.equal(s.title.textContent, 'Doc');
});

test('without the native API the page still loads and does nothing', async () => {
  const s = load({ native: false });
  s.min.listeners.click({ button: 0 });
  s.ctx.werkschaftStrip.openMenu('File');
  await flush();
  assert.ok(!s.menus[0].classList.contains('is-open'));
});

test('context menu is suppressed; werkschaftStrip is frozen and fixed', () => {
  const s = load();
  let prevented = false;
  s.docListeners.contextmenu({ preventDefault: () => { prevented = true; } });
  assert.ok(prevented);
  assert.ok(Object.isFrozen(s.ctx.werkschaftStrip));
  assert.throws(() => vm.runInContext("'use strict'; window.werkschaftStrip = 1", s.ctx), /read only/);
});

test('bundled fallback pages declare capability and gate all titlebar layout', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  for (const name of ['index.html', 'python-missing.html']) {
    const html = fs.readFileSync(path.join(__dirname, '../ui', name), 'utf8');
    assert.match(html, /name="ws-unified-titlebar" content="1"/);
    assert.match(html, /class="local-titlebar"/);
    assert.match(html, /aria-label="Application menu"/);
    assert.match(html, /titlebar.js/);
  }
  const css = fs.readFileSync(path.join(__dirname, '../ui/titlebar.css'), 'utf8');
  assert.match(css, /\.local-titlebar \{ display: none/);
  assert.match(css, /:root\[data-desktop-titlebar\]/);
});
