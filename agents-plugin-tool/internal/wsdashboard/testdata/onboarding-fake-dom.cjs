"use strict";
// A small DOM for the Home onboarding unit tests (onboarding*.test.cjs): an
// element tree with attributes, text, events, a selector subset (tag, #id,
// .class, [attr], [attr="v"], descendant, comma lists), controllable timers,
// select/option values, a recording fetch, localStorage, requestIdleCallback, MutationObserver,
// BroadcastChannel, cloneNode, and a settable document.visibilityState.
// page() builds a window (at opts.pathname, "/" by default) as a vm context
// and loads assets.
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const { readAssetSource } = require("./asset-source.cjs");
const read = (n) => readAssetSource("wsdashboard", n);
const { installModelPicker, flushScheduler } = require("./model-picker-fixture.cjs");

class Events {
  constructor() { this.listeners = {}; }
  addEventListener(type, fn, options) {
    if (!fn) return;
    const capture = typeof options === "boolean" ? options : !!(options && options.capture);
    const signal = options && typeof options === "object" ? options.signal : null;
    if (signal && signal.aborted) return;
    const entry = { fn, capture };
    (this.listeners[type] = this.listeners[type] || []).push(entry);
    if (signal) signal.addEventListener("abort", () => this.removeEventListener(type, fn, capture));
  }
  removeEventListener(type, fn, options) {
    const capture = typeof options === "boolean" ? options : !!(options && options.capture);
    this.listeners[type] = (this.listeners[type] || []).filter((e) => !(e.fn === fn && e.capture === capture));
  }
  listenerCount(type) { return (this.listeners[type] || []).length; }
  dispatchEvent(ev) {
    if (!ev.target) ev.target = this;
    if (!ev.preventDefault) ev.preventDefault = () => { ev.defaultPrevented = true; };
    (this.listeners[ev.type] || []).slice().forEach((entry) => {
      const fn = typeof entry === "function" ? entry : entry.fn;
      fn.call(this, ev);
    });
    return true;
  }
}

function parseCompound(s) {
  const out = { tag: "", id: "", classes: [], attrs: [], disabled: false };
  const re = /^([a-zA-Z][a-zA-Z0-9-]*)|#([\w-]+)|\.([\w-]+)|\[([\w-]+)(?:=(?:"([^"]*)"|([^\]]*)))?\]|(:disabled)/g;
  let m, pos = 0;
  while ((m = re.exec(s))) {
    if (m.index !== pos) throw new Error("bad selector " + s);
    pos = re.lastIndex;
    if (m[1]) out.tag = m[1].toUpperCase();
    else if (m[2]) out.id = m[2];
    else if (m[3]) out.classes.push(m[3]);
    else if (m[7]) out.disabled = true;
    else out.attrs.push([m[4], m[5] !== undefined ? m[5] : m[6]]);
    if (re.lastIndex === 0) break;
  }
  if (pos !== s.length) throw new Error("bad selector " + s);
  return out;
}
function matchCompound(el, c) {
  if (c.tag && el.tagName !== c.tag) return false;
  if (c.id && el.id !== c.id) return false;
  const cls = el.className.split(/\s+/);
  if (!c.classes.every((k) => cls.includes(k))) return false;
  if (c.disabled && !el.disabled) return false;
  return c.attrs.every(([k, v]) => el.hasAttribute(k) && (v === undefined || el.getAttribute(k) === v));
}
function matches(el, sel) {
  return sel.split(",").some((part) => {
    const chain = part.trim().split(/\s+/).map(parseCompound);
    if (!matchCompound(el, chain[chain.length - 1])) return false;
    let i = chain.length - 2, n = el.parentNode;
    while (i >= 0 && n && n.nodeType === 1) {
      if (matchCompound(n, chain[i])) i--;
      n = n.parentNode;
    }
    return i < 0;
  });
}

class El extends Events {
  constructor(doc, tag) {
    super();
    this.ownerDocument = doc;
    this.tagName = String(tag).toUpperCase();
    this.nodeType = 1;
    this.children = [];
    this.parentNode = null;
    this.attrs = new Map();
    this._text = "";
    this.style = {
      _props: Object.create(null),
      setProperty(k, v) { this._props[k] = String(v); this[k] = String(v); },
      removeProperty(k) { delete this._props[k]; delete this[k]; },
      getPropertyValue(k) { return this._props[k] || this[k] || ""; }
    };
    this.hidden = false;
    this.disabled = false;
    this.checked = false;
    this._value = "";
    this._selected = false;
    this._selectionAssigned = false;
    this.rect = null;
    const self = this;
    this.classList = {
      add(...cls) {
        const set = new Set((self.className || "").split(/\s+/).filter(Boolean));
        cls.forEach((c) => { if (c) set.add(c); });
        self.className = [...set].join(" ");
      },
      remove(...cls) {
        const drop = new Set(cls);
        self.className = (self.className || "").split(/\s+/).filter((c) => c && !drop.has(c)).join(" ");
      },
      toggle(c, force) {
        const has = this.contains(c);
        const on = force !== undefined ? !!force : !has;
        if (on) this.add(c); else this.remove(c);
        return on;
      },
      contains(c) { return (self.className || "").split(/\s+/).includes(c); }
    };
    this.dataset = new Proxy({}, {
      get(_, prop) {
        if (typeof prop !== "string") return undefined;
        const attr = "data-" + prop.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
        const v = self.getAttribute(attr);
        return v === null ? undefined : v;
      },
      set(_, prop, val) {
        if (typeof prop !== "string") return true;
        const attr = "data-" + prop.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
        self.setAttribute(attr, String(val));
        return true;
      },
      deleteProperty(_, prop) {
        if (typeof prop !== "string") return true;
        const attr = "data-" + prop.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
        self.removeAttribute(attr);
        return true;
      }
    });
  }

  get options() { return this.tagName === "SELECT" ? this.children.filter((c) => c.tagName === "OPTION") : undefined; }
  add(option, before) { this.insertBefore(option, typeof before === "number" ? this.options[before] : before); }
  get value() {
    if (this.tagName === "OPTION") return this.getAttribute("value") ?? this.textContent;
    if (this.tagName === "SELECT") return (this.options.find((o) => o.selected) || {}).value || "";
    return this._value;
  }
  set value(v) {
    if (this.tagName === "OPTION") { this.setAttribute("value", String(v)); return; }
    if (this.tagName === "SELECT") {
      this._selectionAssigned = true;
      let matched = false;
      this.options.forEach((o) => { o._selected = !matched && o.value === String(v); if (o._selected) matched = true; });
      return;
    }
    this._value = v;
  }
  get selected() { return this._selected; }
  set selected(on) {
    this._selected = !!on;
    if (on && this.parentNode && this.parentNode.tagName === "SELECT")
      this.parentNode.options.forEach((o) => { if (o !== this) o._selected = false; });
  }
  replaceWith(node) { if (this.parentNode) { this.parentNode.insertBefore(node, this); this.remove(); } }
  after(node) { if (this.parentNode) this.parentNode.insertBefore(node, this.nextSibling); }
  showModal() { this.open = true; }
  close() { this.open = false; this.dispatchEvent({ type: "close" }); }
  get isConnected() { return this.attached(); }
  select() {}
  blur() { if (this.ownerDocument.activeElement === this) this.ownerDocument.activeElement = null; }
  append(...nodes) { nodes.forEach((n) => { if (n && n.nodeType === 1) this.appendChild(n); else if (n != null) this._text += String(n); }); }
  replaceChildren(...nodes) { this.textContent = ""; this.append(...nodes); }
  get className() { return this.attrs.get("class") || ""; }
  set className(v) { this.attrs.set("class", String(v)); }
  get id() { return this.attrs.get("id") || ""; }
  set id(v) { this.attrs.set("id", String(v)); }
  set tabIndex(v) { this.attrs.set("tabindex", String(v)); }
  get tabIndex() { return Number(this.attrs.get("tabindex") || 0); }
  get textContent() { return this._text + this.children.map((c) => c.textContent).join(""); }
  set textContent(v) {
    this.children.forEach((c) => { c.parentNode = null; });
    this.children = [];
    this._text = v == null ? "" : String(v);
    this._selectionAssigned = false;
    this.ownerDocument._mut(this);
  }
  get firstChild() { return this.children[0] || null; }
  get lastChild() { return this.children[this.children.length - 1] || null; }
  get nextSibling() {
    const p = this.parentNode;
    if (!p) return null;
    return p.children[p.children.indexOf(this) + 1] || null;
  }
  appendChild(c) { return this.insertBefore(c, null); }
  insertBefore(c, ref) {
    if (c.parentNode) c.remove();
    c.parentNode = this;
    const i = ref ? this.children.indexOf(ref) : -1;
    if (i < 0) this.children.push(c); else this.children.splice(i, 0, c);
    if (this.tagName === "SELECT" && c.tagName === "OPTION") {
      if (c.selected) this.options.forEach((o) => { if (o !== c) o._selected = false; });
      else if (!this._selectionAssigned && !this.options.some((o) => o.selected)) this.options[0]._selected = true;
    }
    this.ownerDocument._mut(this);
    return c;
  }
  remove() {
    const p = this.parentNode;
    if (!p) return;
    p.children = p.children.filter((c) => c !== this);
    this.parentNode = null;
    this.ownerDocument._mut(p);
  }
  contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
  cloneNode(deep) {
    const c = new El(this.ownerDocument, this.tagName);
    this.attrs.forEach((v, k) => c.attrs.set(k, v));
    c._text = this._text;
    if (deep) this.children.forEach((k) => c.appendChild(k.cloneNode(true)));
    return c;
  }
  setAttribute(k, v) {
    this.attrs.set(k, String(v));
    if (this.ownerDocument) this.ownerDocument._mut(this, "attributes", k);
  }
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) {
    this.attrs.delete(k);
    if (this.ownerDocument) this.ownerDocument._mut(this, "attributes", k);
  }
  descendants() {
    const out = [];
    const walk = (n) => n.children.forEach((c) => { out.push(c); walk(c); });
    walk(this);
    return out;
  }
  querySelectorAll(sel) { return this.descendants().filter((n) => matches(n, sel)); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  matches(sel) { return matches(this, sel); }
  closest(sel) { for (let n = this; n && n.nodeType === 1; n = n.parentNode) if (matches(n, sel)) return n; return null; }
  attached() { let n = this; while (n.parentNode) n = n.parentNode; return n === this.ownerDocument.documentElement; }
  shownInTree() {
    for (let n = this; n && n.nodeType === 1; n = n.parentNode) if (n.hidden || n.style.display === "none") return false;
    return this.attached();
  }
  getClientRects() { return this.shownInTree() ? [this.getBoundingClientRect()] : []; }
  getBoundingClientRect() { return this.rect || { left: 10, top: 10, width: 120, height: 32, right: 130, bottom: 42 }; }
  focus() { this.ownerDocument.activeElement = this; }
  click() {
    if (this.disabled) return;
    const ev = { type: "click", target: this, bubbles: true, stopped: false, stopPropagation() { this.stopped = true; } };
    for (let n = this; n && n.nodeType === 1; n = n.parentNode) {
      n.dispatchEvent(Object.assign(ev, { currentTarget: n }));
      if (ev.stopped) break;
    }
  }
  // all text below this node, for assertions
  text() { return this.textContent; }
}

class Doc extends Events {
  constructor() {
    super();
    this.nodeType = 9;
    this.observers = [];
    this.documentElement = new El(this, "html");
    this.head = new El(this, "head");
    this.body = new El(this, "body");
    this.documentElement.appendChild(this.head);
    this.documentElement.appendChild(this.body);
    this.activeElement = null;
    this.defaultView = null;
    this.visibilityState = "visible";
  }
  createElement(tag) { return new El(this, tag); }
  createElementNS(_ns, tag) { return new El(this, tag); }
  getElementById(id) { return this.documentElement.querySelector("#" + id); }
  querySelectorAll(sel) { return this.documentElement.querySelectorAll(sel); }
  querySelector(sel) { return this.documentElement.querySelector(sel); }
  _mut(target, kind, attr) {
    const k = kind || "childList";
    this.observers.forEach((o) => {
      if (!o.target || o.target !== target) return;
      if (k === "attributes") {
        if (!o.opts.attributes) return;
        if (o.opts.attributeFilter && !o.opts.attributeFilter.includes(attr)) return;
      } else if (o.opts.childList === false) {
        return;
      }
      o.pending = true;
    });
  }
}

// h builds a tree: h(doc, "div#id.cls[attr=v]", [children]).
function h(doc, spec, kids) {
  const m = /^([a-z0-9]+)/i.exec(spec);
  const n = doc.createElement(m ? m[1] : "div");
  const rest = spec.slice(m ? m[1].length : 0);
  const c = parseCompound(rest);
  if (c.id) n.id = c.id;
  if (c.classes.length) n.className = c.classes.join(" ");
  c.attrs.forEach(([k, v]) => n.setAttribute(k, v === undefined ? "" : v));
  (kids || []).forEach((k) => n.appendChild(k));
  return n;
}

function timers() {
  let seq = 0, now = 0;
  const map = new Map();
  return {
    setTimeout(fn, ms) { const id = ++seq; map.set(id, { fn, at: now + (ms || 0), every: 0 }); return id; },
    setInterval(fn, ms) { const id = ++seq; map.set(id, { fn, at: now + ms, every: ms }); return id; },
    clearTimeout(id) { map.delete(id); },
    clearInterval(id) { map.delete(id); },
    intervals() { return [...map.values()].filter((t) => t.every).map((t) => t.every); },
    count() { return map.size; },
    advance(ms) {
      const to = now + ms;
      for (;;) {
        const due = [...map.entries()].filter(([, t]) => t.at <= to).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        const [id, t] = due;
        now = Math.max(now, t.at);
        if (t.every) t.at = now + t.every; else map.delete(id);
        t.fn();
      }
      now = to;
    }
  };
}

// router answers fetch calls: routes maps "METHOD path" (path without query)
// or "path" to a body, {status, body}, or a function (url, opts) -> either.
function fetcher(routes, log) {
  return function (url, opts) {
    opts = opts || {};
    const method = (opts.method || "GET").toUpperCase();
    const pathOnly = String(url).split("?")[0];
    log.push({ url: String(url), method, opts, body: typeof opts.body === "string" ? safeJson(opts.body) : opts.body });
    let r = routes[method + " " + pathOnly];
    if (r === undefined) r = routes[pathOnly];
    if (typeof r === "function") r = r(String(url), opts);
    return Promise.resolve(r).then((result) => {
      if (result === undefined) result = { status: 404, body: { error: "not found" } };
      if (!(result && typeof result === "object" && typeof result.status === "number")) result = { status: 200, body: result };
      const text = result.body == null ? "" : JSON.stringify(result.body);
      return { ok: result.status >= 200 && result.status < 300, status: result.status,
        json: async () => JSON.parse(text), text: async () => text };
    });
  };
}
function safeJson(s) { try { return JSON.parse(s); } catch (_) { return s; } }

// page builds one window: mode "index" | "shell", local (data-sysopen),
// frame (data-frame), and loads the named asset files in order.
function page(opts) {
  opts = opts || {};
  const doc = new Doc();
  const root = doc.documentElement;
  root.setAttribute("data-mode", opts.mode || "index");
  if (opts.local !== false) root.setAttribute("data-sysopen", "");
  if (opts.frame) root.setAttribute("data-frame", "");
  const clock = timers();
  const log = [];
  const storage = new Map();
  const idle = [];
  const channels = [];
  const win = new Events();
  const defaultLangs = [
    { code: "de", name: "Deutsch", tag: "de" },
    { code: "en", name: "English", tag: "en" },
    { code: "es", name: "Español", tag: "es" },
    { code: "fr", name: "Français", tag: "fr" },
    { code: "it", name: "Italiano", tag: "it" },
    { code: "ja", name: "日本語", tag: "ja" },
    { code: "ko", name: "한국어", tag: "ko" },
    { code: "pt-BR", name: "Português (Brasil)", tag: "pt-BR" },
    { code: "ru", name: "Русский", tag: "ru" },
    { code: "zh-Hans", name: "中文（简体）", tag: "zh-Hans" },
    { code: "zh-Hant", name: "中文（繁體）", tag: "zh-Hant" }
  ];
  Object.assign(win, {
    document: doc,
    location: { origin: "http://127.0.0.1:1", pathname: opts.pathname || "/", search: opts.search || "", href: "http://127.0.0.1:1" + (opts.pathname || "/") },
    navigator: Object.assign({ userAgent: "node" }, opts.navigator || {}),
    wsI18nLanguages: opts.languages !== undefined ? opts.languages : defaultLangs,
    wsTierRoutingAssets: opts.tierRoutingAssets !== undefined ? opts.tierRoutingAssets : { css: "/s/tr.css", js: "/s/tr.js", i18n: "/s/tr-i18n.js" },
    console, AbortController,
    setTimeout: clock.setTimeout, clearTimeout: clock.clearTimeout,
    setInterval: clock.setInterval, clearInterval: clock.clearInterval,
    fetch: fetcher(opts.routes || {}, log),
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k)
    },
    requestIdleCallback: (fn) => { idle.push(fn); return idle.length; },
    getComputedStyle: (el) => ({ display: el.style.display || "block", visibility: el.style.visibility || "visible" }),
    wsT: (k, ...a) => (a.length ? k + "|" + a.join(",") : k),
    MutationObserver: class {
      constructor(fn) { this.fn = fn; this.target = null; this.opts = {}; this.pending = false; this.live = false; }
      observe(target, opts) { this.target = target; this.opts = opts || {}; this.live = true; doc.observers.push(this); }
      disconnect() { this.live = false; doc.observers = doc.observers.filter((o) => o !== this); }
    },
    BroadcastChannel: class {
      constructor(name) { this.name = name; this.sent = []; this.closed = false; channels.push(this); }
      postMessage(m) { this.sent.push(m); }
      close() { this.closed = true; }
    }
  });
  win.window = win;
  win.self = win;
  win.parent = opts.parent || win;
  doc.defaultView = win;
  if (opts.build) opts.build(doc, win);
  const ctx = vm.createContext(win);
  class FakeInputElement {
    static [Symbol.hasInstance](obj) { return !!obj && obj.tagName === "INPUT"; }
  }
  installModelPicker(ctx, { classes: { Node: El, Element: El, HTMLInputElement: FakeInputElement } });
  const load = (files) => files.forEach((f) => vm.runInContext(read(f), ctx, { filename: f }));
  if (opts.files) load(opts.files);
  return {
    win, doc, clock, log, storage, idle, channels, load, flushScheduler: () => flushScheduler(win),
    // observe delivers pending MutationObserver records, like a microtask.
    observe() { doc.observers.slice().forEach((o) => { if (o.pending && o.live) { o.pending = false; o.fn([]); } }); },
    message(data, source, origin) {
      win.dispatchEvent({ type: "message", data, source, origin: origin || win.location.origin });
    }
  };
}

// flush lets promise chains settle: each round yields to the event loop once.
async function flush(rounds) {
  for (let i = 0; i < (rounds || 12); i++) await new Promise((r) => setImmediate(r));
}

const ONBOARDING_FILES = [
  "shell.js",
  "dashboard-numeric-input.js",
  "dashboard-compaction-widget.js",
  "dashboard-onboarding-tiers.js",
  "harness-install-classic.mjs",
  "dashboard-onboarding-harness.js",
  "dashboard-onboarding-workflow.js",
  "dashboard-vrm-discovery.js",
  "dashboard-onboarding-vrm.js",
  "dashboard-onboarding-tour.js",
  "dashboard-onboarding-routing.js",
  "dashboard-onboarding-advanced.js",
  "dashboard-onboarding-release-notes.js",
  "dashboard-onboarding.js"
];

module.exports = { El, Doc, h, page, flush, read, matches, ONBOARDING_FILES };
