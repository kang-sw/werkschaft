// The shared harness of the web card's isolated-browser tests
// (webcard-native.test.cjs, webcard-native-visibility.test.cjs): a minimal
// element, the top page's relay (dashboard-native-browser.js) over a mock
// bridge, and the card frame's side (webcard-native.js) over a mock relay.
const vm = require('node:vm');

const { readAssetSource } = require('./asset-source.cjs');
const read = f => readAssetSource('wsdashboard', f);
const plain = v => JSON.parse(JSON.stringify(v));
const drop = (map, t, fn) => { map[t] = (map[t] || []).filter(x => x !== fn); };

function el(over = {}) {
  const e = {
    nodeType: 1, tagName: 'DIV', className: '', children: [], attrs: {}, listeners: {}, hidden: false, disabled: false, style: {},
    textContent: '', innerHTML: '', title: '', value: '', src: '', rects: [1], box: { left: 0, top: 0, right: 100, bottom: 50 },
    parentElement: null, inert: false,
    appendChild(c) { this.children.push(c); c.parentElement = this; return c; },
    insertBefore(c, ref) { const i = this.children.indexOf(ref); this.children.splice(i < 0 ? this.children.length : i, 0, c); c.parentElement = this; return c; },
    setAttribute(k, v) { this.attrs[k] = String(v); }, getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    hasAttribute(k) { return k in this.attrs; }, removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); },
    fire(t, ev = {}) { for (const fn of this.listeners[t] || []) fn(ev); },
    focus() {}, blur() {}, contains(x) { for (let n = x; n; n = n.parentElement) if (n === this) return true; return false; },
    matches(list) {
      return list.split(',').some(part => {
        const sel = part.trim();
        if (sel === '[inert]') return this.inert;
        if (sel === 'dialog:modal') return !!this.modal;
        if (sel === 'dialog[open]') return this.tagName === 'DIALOG' && this.hasAttribute('open');
        if (sel.startsWith('.')) return sel.slice(1).split('.').every(c => this.className.split(' ').includes(c));
        const m = /^\[([\w-]+)(?:="([^"]+)")?\]$/.exec(sel);
        return !!m && this.hasAttribute(m[1]) && (!m[2] || this.getAttribute(m[1]) === m[2]);
      });
    },
    querySelector(sel) { return this.children.find(child => child.matches(sel) || child.querySelector(sel)); },
    closest(sel) { for (let n = this; n; n = n.parentElement) if (n.matches(sel)) return n; return null; },
    getAnimations() { return []; },
    getClientRects() { return this.rects; }, getBoundingClientRect() { return this.box; },
  };
  return Object.assign(e, over);
}

// Exercise the shipped document scheduler and capturing scroll adapter.
const dash = read('dashboard.js');
const adapter = dash.slice(dash.indexOf('  var dashboardScroll ='), dash.indexOf('  if (paneObserver && $("files"))'));
function install(ctx, docListeners, windowListeners, overlays, floats) {
  const observers = [], rafs = new Map(), layers = [];
  let seq = 0;
  class Observer {
    constructor(fn) { this.fn = fn; this.targets = new Set(); observers.push(this); }
    observe(target, options) { this.targets.add(target); this.options = options; }
    unobserve(target) { this.targets.delete(target); }
    get live() { return !!this.targets.size; }
    disconnect() { this.targets.clear(); }
  }
  class ResizeObserver extends Observer {}
  const doc = ctx.document;
  doc.querySelectorAll = sel => sel.includes('.rscrim') ? layers.filter(el => el.matches(sel)) :
    sel.includes('.wstoasts') ? floats : overlays;
  Object.assign(ctx, {
    doc, PANES: [], crypto: require('node:crypto').webcrypto, MutationObserver: Observer, ResizeObserver,
    requestAnimationFrame(fn) { rafs.set(++seq, fn); return seq; },
    cancelAnimationFrame(id) { rafs.delete(id); },
    setTimeout(fn, ms) { if (!ms) fn(); return 0; }, clearTimeout() {},
    addEventListener(t, fn) { (windowListeners[t] ||= []).push(fn); },
    removeEventListener(t, fn) { drop(windowListeners, t, fn); },
  });
  ctx.window = ctx;
  vm.createContext(ctx);
  for (const source of [read('wb/layout-phase.js'), adapter, read('dashboard-desktop-caps.js'), read('dashboard-native-browser.js')]) {
    vm.runInContext(source, ctx);
  }
  function fireDoc(t, target = doc) { for (const fn of [...docListeners[t] || []]) fn({ target }); }
  function fireWindow(t) { for (const fn of [...windowListeners[t] || []]) fn({}); }
  function mutate(target = doc.documentElement, attributeName = 'class') {
    for (const o of observers) {
      if (!o.live || !o.options?.attributeFilter.includes(attributeName)) continue;
      o.fn([{ type: 'attributes', target, attributeName }]);
    }
  }
  function change(el, add) {
    if (add) layers.push(el);
    else layers.splice(layers.indexOf(el), 1);
    for (const o of observers) {
      if (!o.live || !o.options?.childList) continue;
      o.fn([{ type: 'childList', target: doc.documentElement, addedNodes: add ? [el] : [], removedNodes: add ? [] : [el] }]);
    }
  }
  function resize(target) {
    for (const o of observers) if (o instanceof ResizeObserver && o.targets.has(target)) o.fn([{ target }]);
  }
  function frames() { const batch = [...rafs.values()]; rafs.clear(); batch.forEach(fn => fn()); }
  return { frames, fireDoc, fireWindow, windowListeners, mutate, resize, observers, layers, change, pending: () => rafs.size };
}

// ---- the top page's relay ----------------------------------------------------------------
// topVisible, when given, is dashboard.js's corrected window state (wsTopVisible).
function relay({ send = true, topVisible, v2 = false } = {}) {
  const calls = [], attrs = new Set(), classes = new Set(), overlays = [], floats = [], docListeners = {};
  let listener = null;
  const bridge = {
    open: (...a) => { calls.push(['open', ...plain(a)]); return send; },
    navigate: (...a) => calls.push(['navigate', ...a]), setBounds: (id, r) => calls.push(['bounds', id, { ...r }]),
    setCover: (...a) => calls.push(['cover', ...a]),
    setVisible: (...a) => calls.push(['visible', ...a]), goBack: (...a) => calls.push(['back', ...a]),
    goForward: (...a) => calls.push(['forward', ...a]), reload: (...a) => calls.push(['reload', ...a]),
    close: (...a) => calls.push(['close', ...a]), onState: fn => { listener = fn; return () => {}; },
  };
  const root = el({ hasAttribute: n => attrs.has(n), classList: { contains: n => classes.has(n) } });
  const document = {
    documentElement: root, hidden: false,
    addEventListener: (t, fn) => { (docListeners[t] ||= []).push(fn); }, removeEventListener: (t, fn) => drop(docListeners, t, fn),
  };
  const ctx = {
    document, innerWidth: 1400, innerHeight: 900, wsDaemonNativeBrowser: bridge, getComputedStyle: e => e.style || {},
  };
  if (v2) ctx.__wsDesktopCaps = { shell: 'electron', apiVersion: 1, features: ['browser.v1', 'browser.v2'] };
  if (topVisible) ctx.wsTopVisible = topVisible;
  ctx.top = ctx;
  const tools = install(ctx, docListeners, {}, overlays, floats);
  const global = vm.runInContext('window', ctx);
  const shell = (left = 200, top = 100) => ({
    parent: global,
    frameElement: el({ box: { left, top, width: 800, height: 600 }, clientLeft: 0, clientTop: 0, offsetWidth: 800, offsetHeight: 600 }),
  });
  return { host: ctx.WsNativeBrowser, calls, attrs, classes, overlays, floats, shell, emit: s => listener(s), ctx, docListeners, ...tools };
}
const BOX = { x: 10, y: 20, w: 300, h: 200 };

// ---- the card frame's side ---------------------------------------------------------------
// topVisible, when given, is the top page's corrected window state (wsTopVisible).
function frame({ bridge = true, wsCards = {}, topVisible, v2 = false } = {}) {
  const calls = [], attrs = new Set(), overlays = [], floats = [], windowListeners = {}, docListeners = {};
  let scrim = null;
  const host = {
    v2: () => v2, on: bridge, readyFns: [], cb: null,
    ready() { return this.on; }, onReady(fn) { this.readyFns.push(fn); },
    open(win, id, url, box, cb, ...args) { calls.push(['open', id, url, plain(box), ...args]); this.cb = cb; return true; },
    place(win, id, box, ...args) { calls.push(['place', id, plain(box), ...args]); },
    navigate(win, id, url) { calls.push(['navigate', id, url]); }, goBack(win, id) { calls.push(['back', id]); },
    goForward(win, id) { calls.push(['forward', id]); }, reload(win, id) { calls.push(['reload', id]); },
    discard(key) { calls.push(['discard', key]); },
    close(win, id) { calls.push(['close', id]); }, release() { calls.push(['release']); },
  };
  const document = {
    documentElement: el({ hasAttribute: n => attrs.has(n), getAttribute: () => null }), body: el(), activeElement: null,
    createElement: tag => el({ tagName: tag.toUpperCase() }), getElementById: () => null,
    // The one selector the card frame asks alone: the sheet's scrim, while it shows.
    querySelector: sel => (sel.includes('.bc-scrim') ? scrim : null), addEventListener: (t, fn) => { (docListeners[t] ||= []).push(fn); },
    removeEventListener: (t, fn) => drop(docListeners, t, fn),
  };
  const top = { WsNativeBrowser: host };
  if (topVisible) top.wsTopVisible = topVisible;
  const ctx = {
    document, URL, JSON, Math, Array, String, wsT: (k, ...a) => k + (a.length ? ':' + a.join(',') : ''),
    innerWidth: 1000, innerHeight: 800, getComputedStyle: e => e.style,
    top, WsCards: { icon: n => '<svg>' + n + '</svg>', ...wsCards },
  };
  const tools = install(ctx, docListeners, windowListeners, overlays, floats);
  vm.runInContext(read('webcard-native.js'), ctx);
  const setScrim = s => { scrim = s; };
  return { WN: ctx.WsWebNative, host, calls, attrs, overlays, floats, docListeners, ctx, setScrim, ...tools };
}

module.exports = { read, plain, el, relay, frame, BOX };
