// The shared harness of the web card's isolated-browser tests
// (webcard-native.test.cjs, webcard-native-visibility.test.cjs): a minimal
// element, the top page's relay (dashboard-native-browser.js) over a mock
// bridge, and the card frame's side (webcard-native.js) over a mock relay.
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const read = f => fs.readFileSync(path.join(__dirname, '..', 'assets', f), 'utf8');
const plain = v => JSON.parse(JSON.stringify(v));
const drop = (map, t, fn) => { map[t] = (map[t] || []).filter(x => x !== fn); };

function el(over = {}) {
  const e = {
    tagName: 'DIV', className: '', children: [], attrs: {}, listeners: {}, hidden: false, disabled: false, style: {},
    textContent: '', innerHTML: '', title: '', value: '', src: '', rects: [1], box: { left: 0, top: 0, right: 100, bottom: 50 },
    parentElement: null, inert: false,
    appendChild(c) { this.children.push(c); c.parentElement = this; return c; },
    insertBefore(c, ref) { const i = this.children.indexOf(ref); this.children.splice(i < 0 ? this.children.length : i, 0, c); c.parentElement = this; return c; },
    setAttribute(k, v) { this.attrs[k] = String(v); }, getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    hasAttribute(k) { return k in this.attrs; }, removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); },
    fire(t, ev = {}) { for (const fn of this.listeners[t] || []) fn(ev); },
    focus() {}, blur() {}, contains(x) { return x === this; },
    closest() { for (let n = this; n; n = n.parentElement) if (n.inert) return n; return null; },
    getClientRects() { return this.rects; }, getBoundingClientRect() { return this.box; },
  };
  return Object.assign(e, over);
}

// ---- the top page's relay ----------------------------------------------------------------
// topVisible, when given, is dashboard.js's corrected window state (wsTopVisible).
function relay({ send = true, topVisible } = {}) {
  const calls = [], attrs = new Set(), classes = new Set(), overlays = [], floats = [], observers = [], docListeners = {};
  let listener = null;
  const bridge = {
    open: (...a) => { calls.push(['open', ...plain(a)]); return send; },
    navigate: (...a) => calls.push(['navigate', ...a]), setBounds: (id, r) => calls.push(['bounds', id, { ...r }]),
    setVisible: (...a) => calls.push(['visible', ...a]), goBack: (...a) => calls.push(['back', ...a]),
    goForward: (...a) => calls.push(['forward', ...a]), reload: (...a) => calls.push(['reload', ...a]),
    close: (...a) => calls.push(['close', ...a]), onState: fn => { listener = fn; return () => {}; },
  };
  class Observer {
    constructor(fn) { this.fn = fn; this.live = false; observers.push(this); }
    observe() { this.live = true; } disconnect() { this.live = false; }
  }
  const root = { hasAttribute: n => attrs.has(n), classList: { contains: n => classes.has(n) } };
  // The relay asks for the modal selector and the floating one apart.
  const document = {
    documentElement: root, hidden: false, querySelectorAll: sel => (sel.includes('.wstoasts') ? floats : overlays),
    addEventListener: (t, fn) => { (docListeners[t] ||= []).push(fn); }, removeEventListener: (t, fn) => drop(docListeners, t, fn),
  };
  const ctx = {
    document, Object, Array, Map, WeakMap, Math, MutationObserver: Observer, innerWidth: 1400, innerHeight: 900, wsDaemonNativeBrowser: bridge,
    getComputedStyle: e => e.style || {},
  };
  if (topVisible) ctx.wsTopVisible = topVisible;
  ctx.window = ctx;
  ctx.top = ctx;
  vm.createContext(ctx);
  vm.runInContext(read('dashboard-native-browser.js'), ctx);
  // Inside a vm context `window` is the context's global, not the sandbox object.
  const global = vm.runInContext('window', ctx);
  // A session frame: an iframe element of the top page, shown unless its style says otherwise.
  const shell = (left = 200, top = 100) => ({
    parent: global,
    frameElement: {
      hidden: false, style: {}, rects: [1], getClientRects() { return this.rects; },
      getBoundingClientRect: () => ({ left, top, width: 800, height: 600 }), clientLeft: 0, clientTop: 0, offsetWidth: 800, offsetHeight: 600,
    },
  });
  const fireDoc = t => (docListeners[t] || []).slice().forEach(fn => fn({}));
  return { host: ctx.WsNativeBrowser, calls, attrs, classes, overlays, floats, observers, shell, emit: s => listener(s), ctx, docListeners, fireDoc };
}
const BOX = { x: 10, y: 20, w: 300, h: 200 };

// ---- the card frame's side ---------------------------------------------------------------
// topVisible, when given, is the top page's corrected window state (wsTopVisible).
function frame({ bridge = true, wsCards = {}, topVisible } = {}) {
  const calls = [], rafs = new Map(), attrs = new Set(), overlays = [], floats = [], windowListeners = {}, docListeners = {};
  let rafSeq = 0, scrim = null;
  const host = {
    on: bridge, readyFns: [], cb: null,
    ready() { return this.on; }, onReady(fn) { this.readyFns.push(fn); },
    open(win, id, url, box, cb) { calls.push(['open', id, url, plain(box)]); this.cb = cb; return true; },
    place(win, id, box) { calls.push(['place', id, plain(box)]); },
    navigate(win, id, url) { calls.push(['navigate', id, url]); }, goBack(win, id) { calls.push(['back', id]); },
    goForward(win, id) { calls.push(['forward', id]); }, reload(win, id) { calls.push(['reload', id]); },
    close(win, id) { calls.push(['close', id]); }, release() { calls.push(['release']); },
  };
  const document = {
    documentElement: { hasAttribute: n => attrs.has(n), getAttribute: () => null }, body: el(), activeElement: null,
    querySelectorAll: sel => (sel.includes('.wstoasts') ? floats : overlays), createElement: tag => el({ tagName: tag.toUpperCase() }), getElementById: () => null,
    // The one selector the card frame asks alone: the sheet's scrim, while it shows.
    querySelector: sel => (sel.includes('.bc-scrim') ? scrim : null), addEventListener: (t, fn) => { (docListeners[t] ||= []).push(fn); },
    removeEventListener: (t, fn) => drop(docListeners, t, fn),
  };
  const top = { WsNativeBrowser: host };
  if (topVisible) top.wsTopVisible = topVisible;
  const ctx = {
    document, URL, JSON, Math, Array, String, wsT: (k, ...a) => k + (a.length ? ':' + a.join(',') : ''),
    setTimeout: () => 0, clearTimeout() {},
    requestAnimationFrame: fn => { rafs.set(++rafSeq, fn); return rafSeq; }, cancelAnimationFrame: id => { rafs.delete(id); },
    innerWidth: 1000, innerHeight: 800,
    getComputedStyle: e => e.style, addEventListener: (t, fn) => { (windowListeners[t] ||= []).push(fn); },
    removeEventListener: (t, fn) => drop(windowListeners, t, fn),
    top, WsCards: { icon: n => '<svg>' + n + '</svg>', ...wsCards },
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(read('webcard-native.js'), ctx);
  const frames = () => { const n = [...rafs.values()]; rafs.clear(); n.forEach(f => f()); };
  const fireDoc = t => (docListeners[t] || []).slice().forEach(fn => fn({}));
  const setScrim = s => { scrim = s; };
  return { WN: ctx.WsWebNative, host, calls, attrs, overlays, floats, windowListeners, docListeners, ctx, frames, fireDoc, setScrim, pending: () => rafs.size };
}

module.exports = { read, plain, el, relay, frame, BOX };
