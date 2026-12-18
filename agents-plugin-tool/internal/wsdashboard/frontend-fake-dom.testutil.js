// Minimal fake DOM shared by the Pi native-login frontend tests (not a *.test.js file, so node --test skips it).
"use strict";
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

function readAsset(name) {
  return fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
}

function readLocale(name) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, "..", "wsi18n", "tables", name + ".json"), "utf8"));
}

function createFakeDOM() {
  class FakeClassList {
    constructor(el) { this.el = el; this.set = new Set(); }
    _sync() { this.el._className = Array.from(this.set).join(" "); }
    _load(str) {
      this.set.clear();
      for (const token of String(str || "").split(/\s+/).filter(Boolean)) this.set.add(token);
      this._sync();
    }
    add(...names) { names.forEach(n => { if (n) this.set.add(n); }); this._sync(); }
    remove(...names) { names.forEach(n => this.set.delete(n)); this._sync(); }
    toggle(name, force) {
      const next = force === undefined ? !this.set.has(name) : !!force;
      if (next) this.set.add(name); else this.set.delete(name);
      this._sync();
      return next;
    }
    contains(name) { return this.set.has(name); }
  }

  function camelToKebab(s) {
    return String(s).replace(/[A-Z]/g, m => "-" + m.toLowerCase());
  }

  function matchesSimple(el, sel) {
    let s = sel.trim();
    if (!s) return false;
    if (s.endsWith(":disabled")) {
      if (!el.disabled) return false;
      s = s.slice(0, -":disabled".length).trim();
    }
    if (!s) return true;
    let rest = s;
    const tagM = rest.match(/^[a-zA-Z0-9_-]+/);
    if (tagM) {
      if (el.tagName !== tagM[0].toUpperCase()) return false;
      rest = rest.slice(tagM[0].length);
    }
    const idM = rest.match(/#([a-zA-Z0-9_-]+)/);
    if (idM) {
      if (el.id !== idM[1]) return false;
      rest = rest.replace(idM[0], "");
    }
    for (const m of rest.matchAll(/\.([a-zA-Z0-9_-]+)/g)) {
      if (!el.classList.contains(m[1])) return false;
    }
    rest = rest.replace(/\.[a-zA-Z0-9_-]+/g, "");
    for (const m of rest.matchAll(/\[([^=\]]+)(?:=["']?([^"'\]]*)["']?)?\]/g)) {
      const attr = m[1];
      const expected = m[2];
      const actual = el.getAttribute(attr);
      if (expected === undefined) {
        if (actual === null) return false;
      } else if (actual !== expected) {
        return false;
      }
    }
    return true;
  }

  function matchesSelector(el, selector) {
    return selector.split(",").some(part => {
      const tokens = part.trim().split(/\s+/).filter(Boolean);
      if (!tokens.length) return false;
      if (!matchesSimple(el, tokens[tokens.length - 1])) return false;
      let cur = el.parentNode;
      for (let i = tokens.length - 2; i >= 0; i--) {
        while (cur && cur.nodeType === 1 && !matchesSimple(cur, tokens[i])) cur = cur.parentNode;
        if (!cur || cur.nodeType !== 1) return false;
        cur = cur.parentNode;
      }
      return true;
    });
  }

  class FakeElement {
    constructor(tag, doc) {
      this.tagName = String(tag || "div").toUpperCase();
      this.nodeType = 1;
      this.tag = String(tag || "div").toLowerCase();
      this.ownerDocument = doc;
      this.parentNode = null;
      this.childNodes = [];
      this.attributes = Object.create(null);
      this.style = {
        _props: Object.create(null),
        setProperty(k, v) { this._props[k] = String(v); },
        removeProperty(k) { delete this._props[k]; }
      };
      this.classList = new FakeClassList(this);
      this._className = "";
      this._textContent = "";
      this.listeners = Object.create(null);
      this.hidden = false;
      this.disabled = false;
      this.readOnly = false;
      this.required = false;
      this.value = "";
      this.type = "";
      this.placeholder = "";
      this.id = "";
      this.title = "";
      this.tabIndex = 0;
      this.maxLength = -1;
      this.focused = false;
      this.scrolledIntoView = false;
      this._rect = { left: 0, top: 0, right: 120, bottom: 32, width: 120, height: 32 };
      const self = this;
      this.dataset = new Proxy(Object.create(null), {
        set(target, prop, val) {
          target[prop] = String(val);
          self.attributes["data-" + camelToKebab(prop)] = String(val);
          return true;
        },
        get(target, prop) { return target[prop]; }
      });
    }
    get parentElement() { return this.parentNode && this.parentNode.nodeType === 1 ? this.parentNode : null; }
    get firstChild() { return this.childNodes[0] || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const arr = this.parentNode.childNodes;
      return arr[arr.indexOf(this) + 1] || null;
    }
    get className() { return this._className; }
    set className(v) { this.classList._load(v); }
    get children() { return this.childNodes.filter(n => n && n.nodeType === 1); }
    get textContent() {
      if (this.childNodes.length) {
        return this.childNodes.map(c => typeof c === "string" ? c : c.textContent).join("");
      }
      return this._textContent;
    }
    set textContent(v) {
      this.childNodes.forEach(c => { if (c && typeof c === "object") c.parentNode = null; });
      const s = String(v == null ? "" : v);
      this.childNodes = s ? [s] : [];
      this._textContent = s;
    }
    get isConnected() {
      let cur = this;
      while (cur) {
        if (cur === this.ownerDocument.body) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    setAttribute(name, val) {
      this.attributes[name] = String(val);
      if (name === "id") this.id = String(val);
      if (name === "class") this.className = String(val);
      if (name.startsWith("data-")) {
        const camel = name.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        this.dataset[camel] = String(val);
      }
    }
    getAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attributes, name) ? this.attributes[name] : null; }
    removeAttribute(name) {
      delete this.attributes[name];
      if (name.startsWith("data-")) {
        const camel = name.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        delete this.dataset[camel];
      }
    }
    toggleAttribute(name, force) {
      const next = force === undefined ? !this.hasAttribute(name) : !!force;
      if (next) this.setAttribute(name, ""); else this.removeAttribute(name);
      return next;
    }
    hasAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attributes, name); }
    append(...items) {
      for (const item of items) {
        if (item == null) continue;
        if (typeof item === "string") {
          this.childNodes.push(item);
        } else {
          if (item.parentNode) item.remove();
          item.parentNode = this;
          this.childNodes.push(item);
        }
      }
    }
    appendChild(item) { this.append(item); return item; }
    insertBefore(item, ref) {
      if (!item) return item;
      if (item.parentNode) item.remove();
      item.parentNode = this;
      const idx = ref ? this.childNodes.indexOf(ref) : -1;
      if (idx < 0) this.childNodes.push(item); else this.childNodes.splice(idx, 0, item);
      return item;
    }
    removeChild(item) {
      if (item && item.parentNode === this) item.remove();
      return item;
    }
    prepend(...items) {
      const normalized = [];
      for (const item of items) {
        if (item == null) continue;
        if (typeof item === "object") {
          if (item.parentNode) item.remove();
          item.parentNode = this;
        }
        normalized.push(item);
      }
      this.childNodes = normalized.concat(this.childNodes);
    }
    after(...items) {
      if (!this.parentNode) return;
      const siblings = this.parentNode.childNodes;
      let idx = siblings.indexOf(this) + 1;
      for (const item of items) {
        if (item == null) continue;
        if (typeof item === "object") {
          if (item.parentNode) item.remove();
          item.parentNode = this.parentNode;
        }
        siblings.splice(idx++, 0, item);
      }
    }
    replaceChildren(...items) {
      this.childNodes.forEach(c => { if (c && typeof c === "object") c.parentNode = null; });
      this.childNodes = [];
      this._textContent = "";
      this.append(...items);
    }
    remove() {
      if (!this.parentNode) return;
      const idx = this.parentNode.childNodes.indexOf(this);
      if (idx >= 0) this.parentNode.childNodes.splice(idx, 1);
      const oldParent = this.parentNode;
      this.parentNode = null;
      if (this.ownerDocument && this.ownerDocument.activeElement && this.contains(this.ownerDocument.activeElement)) {
        this.ownerDocument.activeElement = null;
      }
    }
    matches(sel) { return matchesSelector(this, sel); }
    getClientRects() { return [this.getBoundingClientRect()]; }
    contains(other) {
      let cur = other;
      while (cur) {
        if (cur === this) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    closest(sel) {
      let cur = this;
      while (cur && cur.nodeType === 1) {
        if (matchesSelector(cur, sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = node => {
        for (const child of node.children) {
          if (matchesSelector(child, sel)) out.push(child);
          walk(child);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    focus() {
      this.focused = true;
      this.ownerDocument.activeElement = this;
      if (!this._suppressFocus) this.dispatchEvent({ type: "focus", bubbles: false });
    }
    select() {}
    scrollIntoView() { this.scrolledIntoView = true; }
    getBoundingClientRect() { return this._rect; }
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }
    removeEventListener(type, fn, options) {
      const capture = typeof options === "boolean" ? options : !!(options && options.capture);
      this.listeners[type] = (this.listeners[type] || []).filter(e => !(e.fn === fn && e.capture === capture));
    }
    dispatchEvent(ev) {
      const event = Object.assign({
        target: this,
        currentTarget: this,
        defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() {},
        stopImmediatePropagation() {}
      }, ev);
      for (const fn of (this.listeners[event.type] || []).slice()) fn(event);
      return !event.defaultPrevented;
    }
    click() {
      if (this.disabled) return;
      this.dispatchEvent({ type: "click" });
    }
  }

  const docListeners = Object.create(null);
  const doc = {
    hidden: false,
    activeElement: null,
    documentElement: null,
    body: null,
    createElement(tag) { return new FakeElement(tag, doc); },
    createElementNS(_ns, tag) { return new FakeElement(tag, doc); },
    addEventListener(type, fn, options) {
      const capture = typeof options === "boolean" ? options : !!(options && options.capture);
      const signal = options && typeof options === "object" ? options.signal : null;
      if (signal && signal.aborted) return;
      const entry = { fn, capture };
      (docListeners[type] ||= []).push(entry);
      if (signal) signal.addEventListener("abort", () => this.removeEventListener(type, fn, capture));
    },
    removeEventListener(type, fn, options) {
      const capture = typeof options === "boolean" ? options : !!(options && options.capture);
      docListeners[type] = (docListeners[type] || []).filter(e => !(e.fn === fn && e.capture === capture));
    },
    dispatchEvent(ev) {
      const event = Object.assign({
        target: doc,
        currentTarget: doc,
        bubbles: true,
        defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this._stopped = true; },
        stopImmediatePropagation() { this._stopped = true; this._stopImmediate = true; }
      }, ev);
      for (const entry of (docListeners[event.type] || []).slice()) {
        const fn = entry.fn || entry;
        fn.call(doc, event);
        if (event._stopImmediate) break;
      }
      return !event.defaultPrevented;
    }
  };
  doc.defaultView = null;
  doc.documentElement = new FakeElement("html", doc);
  doc.documentElement.lang = "en";
  doc.body = new FakeElement("body", doc);
  doc.documentElement.append(doc.body);
  return { doc, FakeElement, win: doc.defaultView };
}

// Loads the Pi account modules into a vm context with fake window/document/fetch/EventSource/timers.
function makeEnv(opts = {}) {
  const { doc } = createFakeDOM();
  const en = readLocale("en");
  const timers = [];
  const winListeners = Object.create(null);
  const calls = [];
  const sources = [];
  const beacons = [];
  const routes = opts.routes || {};
  let nextTimerId = 1;

  class FakeES {
    constructor(url) { this.url = url; this.listeners = {}; this.readyState = 1; this.closed = false; sources.push(this); }
    addEventListener(name, fn) { (this.listeners[name] ||= []).push(fn); }
    close() { this.closed = true; this.readyState = 2; }
    emit(name, data) { for (const fn of this.listeners[name] || []) fn({ data: JSON.stringify(data) }); }
    emitBare(name) { for (const fn of this.listeners[name] || []) fn({}); }
  }
  const win = {
    getComputedStyle: element => ({ getPropertyValue: name => element.style[name] || "" }),
    document: doc,
    EventSource: FakeES,
    setTimeout(fn, ms) { const id = nextTimerId++; timers.push({ id, fn, ms, cleared: false }); return id; },
    clearTimeout(id) { const t = timers.find(item => item.id === id); if (t) t.cleared = true; },
    wsT(key, ...args) {
      let raw = en[key] || key;
      args.forEach((arg, idx) => { raw = raw.replaceAll("{" + idx + "}", String(arg)); });
      return raw;
    },
    addEventListener(type, fn) { (winListeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { winListeners[type] = (winListeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(ev) {
      const event = Object.assign({ preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {} }, ev);
      for (const fn of (winListeners[event.type] || []).slice()) fn(event);
    }
  };
  const fetchImpl = async (url, options = {}) => {
    const pathName = String(url).replace("/api/account/", "");
    const body = options.body ? JSON.parse(options.body) : undefined;
    calls.push({ path: pathName, method: options.method || "GET", body, keepalive: options.keepalive === true });
    const route = routes[pathName];
    const out = route ? await route(body) : {};
    if (out && out.__error) return { ok: false, status: out.__status || 400, json: async () => ({ error: out.__error }) };
    return { ok: true, status: 200, json: async () => out };
  };
  const ctx = vm.createContext({
    window: win, document: doc, getComputedStyle: element => win.getComputedStyle(element), fetch: fetchImpl, URL, Date, Uint8Array, atob: globalThis.atob,
    location: { protocol: "http:", host: "127.0.0.1:4123" },
    setTimeout: win.setTimeout, clearTimeout: win.clearTimeout,
    Blob: globalThis.Blob,
    navigator: {
      clipboard: { writeText: async () => {} },
      // opts.noBeacon removes sendBeacon to exercise the keepalive-fetch fallback.
      ...(opts.noBeacon ? {} : { sendBeacon(url, blob) { beacons.push({ url, blob }); return true; } })
    }
  });
  for (const name of ["hold-confirm.js", "dashboard-settings-account-shared.js", "dashboard-settings-account-pirpc-pty.js",
    "dashboard-settings-account-pirpc-picker.js", "dashboard-settings-account-pirpc-native.js", "dashboard-settings-account-pirpc.js"]) {
    vm.runInContext(readAsset(name), ctx);
  }
  const el = (tag, cls, text) => { const n = doc.createElement(tag); if (cls) n.className = cls; if (text != null && text !== "") n.textContent = text; return n; };
  const button = (cls, label, onClick) => { const b = el("button", cls, label); b.type = "button"; if (onClick) b.addEventListener("click", onClick); return b; };
  const append = (parent, ...items) => { parent.append(...items); return parent; };
  const svgIcon = name => { const s = el("span", "svg-icon"); s.dataset.icon = name; return s; };
  const t = win.wsT;
  const h = win.WsSettingsAccountShared.createHelpers({ el, button, append, svgIcon, t });
  const state = { refreshed: 0, invalidated: 0, renders: 0 };
  const uiCtx = {
    el, append, t, h, accountRequest: win.WsSettingsAccountShared.accountRequest,
    refreshStatus: async () => { state.refreshed++; },
    invalidateChoices: () => { state.invalidated++; },
    render: () => { state.renders++; }
  };
  return { doc, win, el, button, append, svgIcon, t, h, uiCtx, state, calls, sources, beacons, timers, winListeners };
}

const tick = async (n = 4) => { for (let i = 0; i < n; i++) await new Promise(r => setImmediate(r)); };

module.exports = { createFakeDOM, makeEnv, tick, readAsset, readLocale };
