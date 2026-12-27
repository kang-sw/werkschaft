"use strict";

// Shared fake DOM, VM bridge, and fetch/timer plumbing for the session
// controls tests. The VM harness loads the real hold-confirm.js, generated
// session controls classic bundle, and dashboard-whiteboard-only.js.

const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const assetsDir = path.join(__dirname, "..", "assets");

function makeEvent(type, props = {}) {
  const event = {
    type,
    defaultPrevented: false,
    _stopped: false,
    _stoppedImmediate: false,
    preventDefault() { this.defaultPrevented = true; },
    stopPropagation() { this._stopped = true; },
    stopImmediatePropagation() { this._stopped = true; this._stoppedImmediate = true; },
  };
  return Object.assign(event, props);
}

class Target {
  constructor() {
    this._listeners = new Map();
  }
  addEventListener(type, fn, opts) {
    if (typeof fn !== "function") return;
    const capture = typeof opts === "boolean" ? opts : !!(opts && opts.capture);
    const signal = opts && typeof opts === "object" ? opts.signal : undefined;
    if (signal && signal.aborted) return;
    const list = this._listeners.get(type) || [];
    if (list.some((entry) => entry.fn === fn && entry.capture === capture)) return;
    const entry = { fn, capture, once: !!(opts && typeof opts === "object" && opts.once) };
    entry.remove = () => this.removeEventListener(type, fn, opts);
    if (signal) {
      entry.signal = signal;
      entry.signalFn = entry.remove;
      signal.addEventListener("abort", entry.remove, { once: true });
    }
    list.push(entry);
    this._listeners.set(type, list);
  }
  removeEventListener(type, fn, opts) {
    const capture = typeof opts === "boolean" ? opts : !!(opts && opts.capture);
    const list = this._listeners.get(type);
    if (!list) return;
    const index = list.findIndex((entry) => entry.fn === fn && entry.capture === capture);
    if (index < 0) return;
    const [entry] = list.splice(index, 1);
    if (entry.signal && entry.signalFn) entry.signal.removeEventListener("abort", entry.signalFn);
    if (!list.length) this._listeners.delete(type);
  }
  listenerCount(type) {
    if (type) return (this._listeners.get(type) || []).length;
    let total = 0;
    for (const list of this._listeners.values()) total += list.length;
    return total;
  }
  listenerTypes() {
    return [...this._listeners.keys()];
  }
}

function dispatch(target, event, windowObj, documentObj) {
  const ev = event && event.type ? event : makeEvent(String(event));
  if (typeof ev.preventDefault !== "function") {
    Object.assign(ev, makeEvent(ev.type), ev);
  }
  ev.target = ev.target || target;
  const path = [];
  if (target instanceof El) {
    for (let node = target; node; node = node.parentNode) path.push(node);
    if (documentObj && path[path.length - 1] !== documentObj) path.push(documentObj);
    if (windowObj) path.push(windowObj);
  } else if (target === documentObj && windowObj) {
    path.push(documentObj, windowObj);
  } else {
    path.push(target);
  }
  const call = (node, capture) => {
    if (ev._stoppedImmediate) return;
    const list = node._listeners && node._listeners.get(ev.type);
    if (!list) return;
    for (const entry of list.slice()) {
      if (entry.capture !== capture) continue;
      if (!list.includes(entry)) continue;
      if (entry.once) node.removeEventListener(ev.type, entry.fn, entry.capture);
      ev.currentTarget = node;
      entry.fn.call(node, ev);
      if (ev._stoppedImmediate) return;
    }
  };
  for (let i = path.length - 1; i >= 0 && !ev._stopped; i--) call(path[i], true);
  for (let i = 0; i < path.length && !ev._stopped; i++) call(path[i], false);
  return ev;
}

class FakeNode extends Target {
  constructor(nodeType) {
    super();
    this.nodeType = nodeType;
    this.parentNode = null;
  }
}

class El extends FakeNode {
  constructor(tag, attrs = {}, ownerDocument = null) {
    super(1);
    this.tagName = String(tag).toUpperCase();
    this.ownerDocument = ownerDocument;
    this.attrs = new Map();
    this.children = [];
    this.text = "";
    this._rect = { left: 0, top: 0, right: 120, bottom: 24, width: 120, height: 24 };
    this._style = {};
    this.style = new Proxy(this._style, {
      get: (obj, prop) => {
        if (prop === "setProperty") return (name, value) => { obj[name] = String(value); };
        if (prop === "removeProperty") return (name) => { delete obj[name]; };
        if (prop === "getPropertyValue") return (name) => obj[name] || "";
        return obj[prop] ?? "";
      },
      set: (obj, prop, value) => { obj[prop] = String(value); return true; },
    });
    for (const [key, value] of Object.entries(attrs)) this.setAttribute(key, value);
    const self = this;
    this.classList = {
      add(...names) {
        const list = self._classes();
        for (const name of names) if (name && !list.includes(name)) list.push(name);
        self._setClasses(list);
      },
      remove(...names) {
        self._setClasses(self._classes().filter((name) => !names.includes(name)));
      },
      contains(name) { return self._classes().includes(name); },
      toggle(name, force) {
        const want = force === undefined ? !self.classList.contains(name) : !!force;
        if (want) self.classList.add(name); else self.classList.remove(name);
        return want;
      },
    };
    this.dataset = new Proxy({}, {
      get: (_, prop) => {
        if (typeof prop !== "string") return undefined;
        const attr = "data-" + prop.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
        return self.attrs.has(attr) ? self.attrs.get(attr) : undefined;
      },
      set: (_, prop, value) => {
        if (typeof prop !== "string") return true;
        self.setAttribute("data-" + prop.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase()), value);
        return true;
      },
      deleteProperty: (_, prop) => {
        if (typeof prop !== "string") return true;
        self.removeAttribute("data-" + prop.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase()));
        return true;
      },
      ownKeys: () => [...self.attrs.keys()].filter((key) => key.startsWith("data-")).map((key) =>
        key.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase())),
      getOwnPropertyDescriptor: (_, prop) => {
        if (typeof prop !== "string") return undefined;
        const attr = "data-" + prop.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
        return self.attrs.has(attr) ? { enumerable: true, configurable: true, value: self.attrs.get(attr) } : undefined;
      },
    });
  }
  _classes() { return (this.attrs.get("class") || "").split(/\s+/).filter(Boolean); }
  _setClasses(list) {
    if (list.length) this.attrs.set("class", list.join(" "));
    else this.attrs.delete("class");
  }
  get id() { return this.getAttribute("id") || ""; }
  set id(value) { this.setAttribute("id", value); }
  get className() { return this.attrs.get("class") || ""; }
  set className(value) { this.setAttribute("class", value); }
  get title() { return this.getAttribute("title") || ""; }
  set title(value) { this.setAttribute("title", value); }
  get type() { return this.getAttribute("type") || ""; }
  set type(value) { this.setAttribute("type", value); }
  get disabled() { return this.attrs.get("disabled") === "" || this.attrs.get("disabled") === "true"; }
  set disabled(value) { if (value) this.attrs.set("disabled", ""); else this.attrs.delete("disabled"); }
  get hidden() { return this.attrs.has("hidden"); }
  set hidden(value) { if (value) this.attrs.set("hidden", ""); else this.attrs.delete("hidden"); }
  get textContent() { return this.text + this.children.map((child) => child.textContent || "").join(""); }
  set textContent(value) {
    for (const child of this.children) child.parentNode = null;
    this.children = [];
    this.text = String(value == null ? "" : value);
  }
  get innerHTML() { return this.outerHTML; }
  set innerHTML(value) {
    for (const child of this.children) child.parentNode = null;
    this.children = [];
    this.text = String(value == null ? "" : value);
  }
  get outerHTML() {
    const attrs = [...this.attrs].map(([key, value]) => value === "" ? ` ${key}` : ` ${key}="${value}"`).join("");
    const tag = this.tagName.toLowerCase();
    return `<${tag}${attrs}>${this.text}${this.children.map((child) => child.outerHTML || "").join("")}</${tag}>`;
  }
  get firstChild() { return this.children[0] || null; }
  get firstElementChild() { return this.children[0] || null; }
  get lastElementChild() { return this.children[this.children.length - 1] || null; }
  get nextSibling() { return this.sibling(1); }
  get nextElementSibling() { return this.sibling(1); }
  get previousElementSibling() { return this.sibling(-1); }
  sibling(delta) {
    if (!this.parentNode) return null;
    const siblings = this.parentNode.children || [];
    return siblings[siblings.indexOf(this) + delta] || null;
  }
  get isConnected() {
    let node = this;
    while (node) {
      if (node.nodeType === 9) return true;
      node = node.parentNode;
    }
    return false;
  }
  getAttribute(name) { return this.attrs.has(name) ? this.attrs.get(name) : null; }
  setAttribute(name, value) { this.attrs.set(name, String(value)); }
  removeAttribute(name) { this.attrs.delete(name); }
  hasAttribute(name) { return this.attrs.has(name); }
  toggleAttribute(name, force) {
    const want = force === undefined ? !this.hasAttribute(name) : !!force;
    if (want) this.setAttribute(name, ""); else this.removeAttribute(name);
    return want;
  }
  getBoundingClientRect() { return this._rect; }
  setRect(rect) { this._rect = { ...this._rect, ...rect }; return this; }
  contains(node) {
    for (let current = node; current; current = current.parentNode) if (current === this) return true;
    return false;
  }
  appendChild(child) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  insertBefore(child, ref) {
    if (child.parentNode) child.parentNode.removeChild(child);
    const index = ref ? this.children.indexOf(ref) : -1;
    child.parentNode = this;
    if (index < 0) this.children.push(child); else this.children.splice(index, 0, child);
    return child;
  }
  removeChild(child) {
    const index = this.children.indexOf(child);
    if (index >= 0) this.children.splice(index, 1);
    child.parentNode = null;
    return child;
  }
  replaceChild(next, old) {
    const index = this.children.indexOf(old);
    if (index < 0) throw new Error("replaceChild: old is not a child");
    if (next.parentNode) next.parentNode.removeChild(next);
    this.children[index] = next;
    next.parentNode = this;
    old.parentNode = null;
    return old;
  }
  replaceChildren(...nodes) {
    for (const child of this.children) child.parentNode = null;
    this.children = [];
    for (const node of nodes) this.appendChild(node);
  }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  after(...nodes) {
    if (!this.parentNode) return;
    const parent = this.parentNode;
    let ref = this.nextSibling;
    for (const node of nodes) parent.insertBefore(node, ref);
  }
  focus() {
    if (this.ownerDocument) this.ownerDocument.activeElement = this;
  }
  click() {
    return dispatch(this, makeEvent("click", { detail: 0 }), this.ownerDocument && this.ownerDocument.defaultView, this.ownerDocument);
  }
  dispatchEvent(event) {
    return dispatch(this, event, this.ownerDocument && this.ownerDocument.defaultView, this.ownerDocument);
  }
  closest(selector) {
    for (let node = this; node && node.matches; node = node.parentNode) if (node.matches(selector)) return node;
    return null;
  }
  matches(selector) {
    return String(selector).split(",").some((part) => matchSimple(this, part.trim()));
  }
  querySelectorAll(selector) {
    const out = [];
    const walk = (node) => {
      for (const child of node.children || []) {
        if (child.matches && child.matches(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  walk(out = []) { for (const child of this.children) { out.push(child); child.walk(out); } return out; }
}

function matchSimple(el, selector) {
  if (!selector) return false;
  let rest = selector;
  const enabled = rest.includes(":enabled");
  const disabled = rest.includes(":disabled");
  rest = rest.replace(/:(?:enabled|disabled)/g, "");
  if (enabled && el.disabled) return false;
  if (disabled && !el.disabled) return false;
  const attrRe = /\[([^\]=]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]]+)))?\]/g;
  let match;
  while ((match = attrRe.exec(rest))) {
    const name = match[1];
    const value = match[2] !== undefined ? match[2] : match[3] !== undefined ? match[3] : match[4];
    if (!el.hasAttribute(name)) return false;
    if (value !== undefined && el.getAttribute(name) !== value) return false;
  }
  rest = rest.replace(attrRe, "");
  const idMatch = /#([\w-]+)/.exec(rest);
  if (idMatch && el.id !== idMatch[1]) return false;
  rest = rest.replace(/#[\w-]+/g, "");
  const tagMatch = /^([a-zA-Z][\w-]*)/.exec(rest);
  if (tagMatch && el.tagName !== tagMatch[1].toUpperCase()) return false;
  rest = rest.replace(/^[a-zA-Z][\w-]*/, "");
  for (const cls of rest.matchAll(/\.([\w-]+)/g)) if (!el.classList.contains(cls[1])) return false;
  return true;
}

class Document extends FakeNode {
  constructor() {
    super(9);
    this.readyState = "complete";
    this.hidden = false;
    this.activeElement = null;
    this.defaultView = null;
    this.documentElement = null;
    this.body = null;
  }
  createElement(tag) { return new El(tag, {}, this); }
  createElementNS(_ns, tag) { return new El(tag, {}, this); }
  createTextNode(text) { return { nodeType: 3, textContent: String(text), parentNode: null }; }
  querySelectorAll(selector) { return this.documentElement ? this.documentElement.querySelectorAll(selector) : []; }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  getElementById(id) { return this.querySelector("#" + id); }
  dispatchEvent(event) {
    return dispatch(this, event, this.defaultView, this);
  }
}

class Window extends Target {
  constructor() {
    super();
    this.document = null;
    this.parent = this;
    this.innerWidth = 1280;
    this.innerHeight = 800;
    this.location = { origin: "http://127.0.0.1" };
    this.navigator = { vibrate: (ms) => this.vibrations.push(ms), platform: "MacIntel", userAgent: "test" };
    this.vibrations = [];
    this.CSS = { supports: () => true };
    this.IntersectionObserver = undefined;
  }
  dispatchEvent(event) {
    return dispatch(this, event, this, this.document);
  }
  addEventListener(type, fn, opts) { return super.addEventListener(type, fn, opts); }
  getComputedStyle() { return { display: "block", visibility: "visible" }; }
}

function createDom(opts = {}) {
  const document = new Document();
  const window = new Window();
  window.document = document;
  document.defaultView = window;
  const root = new El("html", {}, document);
  const body = new El("body", {}, document);
  document.documentElement = root;
  root.parentNode = document;
  root.appendChild(body);
  document.body = body;
  window.document = document;

  let nextId = 1;
  let now = 0;
  const timers = [];
  const setTimeoutFn = (fn, ms) => {
    const id = nextId++;
    const delay = Number(ms) || 0;
    timers.push({ id, fn, ms: delay, due: now + delay });
    return id;
  };
  const clearTimeoutFn = (id) => {
    const index = timers.findIndex((timer) => timer.id === id);
    if (index >= 0) timers.splice(index, 1);
  };
  const advance = (ms) => {
    now += ms;
    let guard = 0;
    while (guard++ < 1000) {
      const due = timers.filter((timer) => timer.due <= now).sort((a, b) => a.due - b.due || a.id - b.id)[0];
      if (!due) break;
      const index = timers.indexOf(due);
      timers.splice(index, 1);
      due.fn();
    }
  };
  window.setTimeout = setTimeoutFn;
  window.clearTimeout = clearTimeoutFn;
  let rafId = 1;
  const rafs = new Map();
  window.requestAnimationFrame = (fn) => { const id = rafId++; rafs.set(id, fn); return id; };
  window.cancelAnimationFrame = (id) => { rafs.delete(id); };

  let readQueue = [], writeQueue = [], phase = "";
  const enqueue = (kind, fn, job) => {
    const ticket = { queued: true, cancel() { ticket.queued = false; } };
    const queue = kind === "read" ? readQueue : writeQueue;
    queue.push({ fn, job: job || {}, ticket });
    return ticket;
  };
  const scheduler = {
    version: 1,
    readPhase(fn, job) { return enqueue("read", fn, job); },
    writePhase(fn, job) { return enqueue("write", fn, job); },
    cancelOwner(owner) {
      for (const queue of [readQueue, writeQueue]) {
        for (const item of queue) if (item.job && item.job.owner === owner) item.ticket.queued = false;
      }
      readQueue = readQueue.filter((item) => item.ticket.queued);
      writeQueue = writeQueue.filter((item) => item.ticket.queued);
    },
    phase() { return phase; },
    flush() {
      phase = "read";
      while (readQueue.length) {
        const item = readQueue.shift();
        if (item.ticket.queued) item.fn();
      }
      phase = "write";
      while (writeQueue.length) {
        const item = writeQueue.shift();
        if (item.ticket.queued) item.fn();
      }
      phase = "";
    },
  };
  window.wsLayoutScheduler = scheduler;
  loadClassic(vm.createContext({ window, document }), "generated/model-picker-classic.mjs");

  const store = new Map(opts.stored ? Object.entries(opts.stored) : []);
  const storageWrites = [];
  const localStorage = {
    getItem(key) { return store.has(key) ? store.get(key) : null; },
    setItem(key, value) { storageWrites.push([key, String(value)]); store.set(key, String(value)); },
    removeItem(key) { storageWrites.push([key]); store.delete(key); },
    clear() { storageWrites.push(["*clear"]); store.clear(); },
  };
  window.localStorage = localStorage;

  const elements = new Map();
  const trigger = new El("button", {
    id: "session-controls-trigger",
    class: "d-sc-trigger",
    type: "button",
    "aria-expanded": "false",
    "aria-haspopup": "dialog",
  }, document);
  const countBadge = new El("span", { class: "d-sc-trigger-count", hidden: "" }, document);
  trigger.appendChild(countBadge);
  elements.set("session-controls-trigger", trigger);
  const composer = new El("div", { id: "composer", class: "composer" }, document);
  const cfoot = new El("div", { class: "cfoot" }, document);
  const cacts = new El("div", { class: "cfoot-actions" }, document);
  cacts.appendChild(trigger);
  cfoot.appendChild(cacts);
  composer.appendChild(cfoot);
  body.appendChild(composer);

  const convlive = new El("div", { id: "r-convlive" }, document);
  const clive = new El("div", { class: "conv clive" }, document);
  convlive.appendChild(clive);
  body.appendChild(convlive);

  const agent = {
    id: opts.id || "r1",
    backend: opts.backend || "claude",
    status: "idle",
    lead: true,
    can_control: true,
    process: true,
    safe_stop: false,
    permission_level: "full",
    whiteboard_only: false,
    whiteboard_only_rev: 0,
    whiteboard_sidecar: false,
    dashboard_control_access: false,
    dashboard_control_access_effective: false,
    conv_history_access: false,
    conv_history_access_effective: false,
    ext_chat_access: [],
    ext_chat_access_effective: [],
    computer_use_access: false,
    computer_use_access_effective: false,
    ...(opts.agent || {}),
  };
  const state = {
    agent,
    hire: opts.hire === undefined ? { enabled: false } : opts.hire,
    plugins: opts.plugins === undefined ? [] : opts.plugins,
    // Owner HTTP auth slot metadata; undefined answers 404 like a non-local viewer.
    curlSlots: opts.curlSlots,
    support: opts.support === undefined ? [{
      harness: agent.backend, lead: true, available: true, dashboard_control: true,
      computer_use_access: true, curl_access: true, whiteboard_sidecar: true,
    }] : opts.support,
    hidden: false,
  };

  const fetchCalls = [];
  const tkCalls = [];
  const route = (call) => {
    const url = new URL(call.url, "http://127.0.0.1");
    const pathname = url.pathname;
    const id = agent.id;
    if (call.method === "POST" && pathname === "/s/" + encodeURIComponent(id) + "/whiteboard-only") {
      if (typeof opts.boardPost === "function") {
        const custom = opts.boardPost(call, { agent, clive, state });
        if (custom !== undefined) return custom;
      }
      const on = !!(call.body && call.body.whiteboard_only);
      const changed = agent.whiteboard_only !== on;
      agent.whiteboard_only = on;
      if (changed) agent.whiteboard_only_rev = (agent.whiteboard_only_rev || 0) + 1;
      clive.setAttribute("data-wbonly", on ? "1" : "0");
      if (agent.whiteboard_only_rev) clive.setAttribute("data-wbonly-rev", String(agent.whiteboard_only_rev));
      return makeResponse(200, { whiteboard_only: on, whiteboard_only_rev: agent.whiteboard_only_rev });
    }
    if (call.method === "GET" && pathname === "/agents/" + encodeURIComponent(id)) {
      return makeResponse(200, { ...agent });
    }
    if (pathname === "/s/" + encodeURIComponent(id) + "/hiring") {
      if (call.method === "POST") {
        state.hire = { ...state.hire, enabled: !!(call.body && call.body.enabled) };
        return makeResponse(200, { ...state.hire });
      }
      return makeResponse(200, { ...state.hire });
    }
    if (call.method === "GET" && pathname === "/api/ext/chat/plugins") {
      return makeResponse(200, { plugins: state.plugins });
    }
    if (call.method === "GET" && pathname === "/api/http-auth/slots") {
      if (state.curlSlots === undefined) return makeResponse(404, { error: "not_found" });
      return makeResponse(200, { slots: state.curlSlots });
    }
    if (call.method === "GET" && pathname === "/support/choices") {
      return makeResponse(200, { harnesses: state.support });
    }
    if (call.method === "POST" && pathname === "/agents/" + encodeURIComponent(id) + "/settings/dashboard-control") {
      if (call.body && typeof call.body.dashboard_control_access === "boolean") {
        agent.dashboard_control_access = call.body.dashboard_control_access;
      }
      return makeResponse(200, { ...agent });
    }
    if (call.method === "POST" && pathname === "/agents/" + encodeURIComponent(id) + "/settings") {
      for (const key of ["whiteboard_sidecar", "conv_history_access", "ext_chat_access", "computer_use_access", "curl_access", "curl_slot_grants"]) {
        if (call.body && key in call.body) {
          if (key === "curl_access" && !call.body[key]) delete agent.curl_access;
          else agent[key] = call.body[key];
        }
      }
      return makeResponse(200, { ...agent });
    }
    if (call.method === "POST" && pathname === "/agents/" + encodeURIComponent(id) + "/stop") {
      if (opts.stopStatus) return makeResponse(opts.stopStatus, opts.stopBody === undefined ? { error: "stop failed" } : opts.stopBody);
      return makeResponse(200, { ...agent });
    }
    if (call.method === "GET" && pathname === "/computer-use.mjs") return makeResponse(404, "");
    return makeResponse(404, "not found");
  };

  const fetch = (url, init = {}) => {
    let body;
    if (typeof init.body === "string" && init.body) {
      try { body = JSON.parse(init.body); } catch { body = init.body; }
    }
    const call = { url, init, method: String(init.method || "GET").toUpperCase(), body };
    fetchCalls.push(call);
    const handler = opts.fetchImpl || ((url, init, call) => route(call));
    return Promise.resolve().then(() => handler(call.url, call.init, call)).then(normalizeResponse);
  };
  window.fetch = fetch;

  const tkFetch = (url, body, done) => {
    tkCalls.push({ url, body });
    const init = body === undefined ? {} : {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    };
    fetch(url, init).then(async (response) => {
      const text = await response.text();
      let data = null;
      try { data = text ? JSON.parse(text) : null; } catch { data = null; }
      done(response.status, data, "", text);
    }, () => done(0, null, "", ""));
  };

  return {
    window, document, root, body, composer, cfoot, cacts, trigger, countBadge,
    convlive, clive, elements, agent, state, localStorage, store, storageWrites,
    timers, setTimeout: setTimeoutFn, clearTimeout: clearTimeoutFn, advance,
    scheduler, fetch, fetchCalls, tkFetch, tkCalls, route, makeResponse,
    hidden: false, vibrations: window.vibrations, listenerTypes: (target) => target.listenerTypes(),
    fireWindow(type, props = {}) { return window.dispatchEvent(makeEvent(type, props)); },
    fireDocument(type, props = {}) { return document.dispatchEvent(makeEvent(type, props)); },
  };
}

function makeResponse(status = 200, data = "") {
  const text = typeof data === "string" ? data : data === undefined ? "" : JSON.stringify(data);
  return {
    ok: status >= 200 && status < 300,
    status,
    async text() { return text; },
    async json() { return text ? JSON.parse(text) : null; },
  };
}

function normalizeResponse(response) {
  if (response && typeof response.text === "function") return response;
  if (response && typeof response === "object" && "status" in response) {
    return makeResponse(response.status, response.body !== undefined ? response.body : response.data);
  }
  if (response === undefined || response === null) return makeResponse(404, "");
  return makeResponse(200, response);
}

function loadClassic(sandbox, file) {
  const full = path.isAbsolute(file) ? file : path.join(assetsDir, file);
  vm.runInContext(fs.readFileSync(full, "utf8"), sandbox, { filename: path.basename(full) });
}

function installHoldConfirm(dom) {
  const sandbox = {
    window: dom.window, document: dom.document, setTimeout: dom.setTimeout, clearTimeout: dom.clearTimeout,
    Date, WeakRef, navigator: dom.window.navigator,
  };
  vm.createContext(sandbox);
  loadClassic(sandbox, "hold-confirm.js");
  return dom.window.WsHoldConfirm;
}

function createSessionHarness(opts = {}) {
  const id = opts.id || "r1";
  const serverOn = opts.serverOn === undefined ? false : opts.serverOn;
  const serverRev = opts.serverRev === undefined ? 1 : opts.serverRev;
  const dom = createDom({
    ...opts,
    id,
    stored: opts.stored ? { ["ws.dashboard.whiteboardFirst." + id]: opts.stored, ...(opts.storedMap || {}) } : opts.storedMap,
    agent: {
      ...(opts.agent || {}),
      id,
      whiteboard_only: serverOn === null ? false : !!serverOn,
      whiteboard_only_rev: serverOn === null ? 0 : serverRev,
    },
  });
  if (opts.parent) dom.window.parent = opts.parent;
  if (opts.serverOn !== null) {
    dom.clive.setAttribute("data-wbonly", serverOn ? "1" : "0");
    if (serverRev > 0) dom.clive.setAttribute("data-wbonly-rev", String(serverRev));
  }
  dom.trigger.setAttribute("data-wbonly", serverOn ? "1" : "0");
  if (opts.triggerOn !== undefined) dom.trigger.setAttribute("data-wbonly", opts.triggerOn ? "1" : "0");
  if (opts.trigger === false) {
    if (dom.trigger.parentNode) dom.trigger.parentNode.removeChild(dom.trigger);
    dom.elements.delete("session-controls-trigger");
  }

  const tr = opts.tr || ((key, ...args) => {
    let text = String(key);
    for (let i = 0; i < args.length; i++) text = text.replace("{" + i + "}", String(args[i]));
    return text;
  });
  const warnings = [];
  const boots = [];
  const resets = [];
  const draws = { n: 0 };
  const lead = { st: { ...dom.agent }, gone: false, busy: false, again: false };

  const sandbox = {
    window: dom.window, document: dom.document, root: dom.root, rid: id,
    $: (name) => dom.elements.get(name) || null,
    region: (name) => (name === "convlive" ? dom.convlive : null),
    entriesBox: () => null,
    wsT: tr, wsTn: (key, n) => tr(key, n),
    localStorage: dom.localStorage, fetch: dom.fetch,
    AbortController, AbortSignal, structuredClone,
    Node: FakeNode, Element: El,
    setTimeout: dom.setTimeout, clearTimeout: dom.clearTimeout,
    requestAnimationFrame: dom.window.requestAnimationFrame,
    cancelAnimationFrame: dom.window.cancelAnimationFrame,
    navigator: dom.window.navigator,
    getComputedStyle: dom.window.getComputedStyle,
    MutationObserver: undefined,
    pageHidden: () => dom.hidden,
    onSessionReset: (fn) => resets.push(fn),
    onSessionBoot: (fn) => boots.push(fn),
    lead, leadEpoch: 0, leadDraw: () => { draws.n++; },
    noteWarn: (message) => warnings.push(message),
    leadActions: new Set(), stopNeedsHold: new Set(),
    tkFetch: dom.tkFetch, leadFetch: null,
    wbControls: null,
  };
  sandbox.leadFetch = function leadFetch() {
    if (lead.busy) { lead.again = true; return; }
    lead.busy = true;
    const updateControls = sandbox.wbControls && sandbox.wbControls.beginRead
      ? sandbox.wbControls.beginRead() : null;
    dom.tkFetch("/agents/" + encodeURIComponent(id), undefined, (status, value) => {
      lead.busy = false;
      if (updateControls && (status === 200 || status === 404)) {
        value = updateControls(status === 200 ? value : null);
        if (value === undefined) return;
        status = value ? 200 : 404;
      }
      if (status === 200 && value && value.id) { lead.st = value; lead.gone = false; }
      else if (status === 404) { lead.st = null; lead.gone = true; }
      sandbox.leadDraw();
      if (lead.again) { lead.again = false; leadFetch(); }
    });
  };
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  if (opts.hold !== false) loadClassic(sandbox, "hold-confirm.js");
  loadClassic(sandbox, path.join(assetsDir, "generated", "session-hire-model-classic.mjs"));
  if (opts.controls !== false) {
    loadClassic(sandbox, path.join(assetsDir, "generated", "session-controls-classic.mjs"));
    loadClassic(sandbox, "dashboard-whiteboard-only.js");
  }

  const flush = async (turns = 40) => {
    for (let i = 0; i < turns; i++) await Promise.resolve();
  };
  const panel = () => dom.document.querySelector(".d-sc-popover") || dom.document.querySelector(".d-session-controls");
  const row = (key, scope) => (scope || panel() || dom.document).querySelector('[data-control="' + key + '"]');
  const openPanel = async () => {
    dom.trigger.click();
    await flush();
    return panel();
  };
  const setHidden = (hidden) => {
    dom.hidden = !!hidden;
    dom.document.hidden = !!hidden;
    dom.fireDocument("ws-page-visibility");
  };
  const pagehide = () => dom.fireWindow("pagehide");
  const pageshow = (persisted = true) => dom.fireWindow("pageshow", { persisted });
  const reset = () => { for (const fn of resets.slice()) fn(); };
  const boot = () => { for (const fn of boots.slice()) fn(); };
  const pointer = (el, type, extra = {}) => el.dispatchEvent(makeEvent(type, {
    button: 0, isPrimary: true, pointerId: 1, clientX: 10, clientY: 10, ...extra,
  }));
  const hold = async (el, duration) => {
    pointer(el, "pointerdown");
    const timer = dom.timers.find((entry) => entry.ms === duration);
    if (!timer) throw new Error("no " + duration + "ms hold timer");
    dom.timers.splice(dom.timers.indexOf(timer), 1);
    timer.fn();
    dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
    el.click();
    await flush();
  };
  const keyHold = async (el, key, duration) => {
    el.dispatchEvent(makeEvent("keydown", { key, ctrlKey: false, metaKey: false, altKey: false, repeat: false }));
    const timer = dom.timers.find((entry) => entry.ms === duration);
    if (!timer) throw new Error("no " + duration + "ms hold timer");
    dom.timers.splice(dom.timers.indexOf(timer), 1);
    timer.fn();
    dom.fireWindow("keyup", { key });
    await flush();
  };
  const listenerSnapshot = () => ({
    window: dom.window.listenerCount(),
    document: dom.document.listenerCount(),
    trigger: dom.trigger.listenerCount(),
    triggerTypes: dom.trigger.listenerTypes(),
  });

  return {
    dom, sandbox, id, tr, warnings, boots, resets, draws, lead,
    trigger: dom.trigger, clive: dom.clive, convlive: dom.convlive,
    store: dom.store, localStorage: dom.localStorage, timers: dom.timers,
    fetchCalls: dom.fetchCalls, tkCalls: dom.tkCalls, scheduler: dom.scheduler,
    advance: dom.advance, flush, panel, row, openPanel, setHidden, pagehide, pageshow,
    reset, boot, pointer, hold, keyHold, listenerSnapshot,
    get wbControls() { return sandbox.wbControls; },
    get agent() { return dom.agent; },
    get state() { return dom.state; },
    wbOnlyOn: () => sandbox.wbOnlyOn(),
    wbSyncFromServer: () => sandbox.wbSyncFromServer(),
  };
}

module.exports = {
  El, FakeNode, Document, Window, Target, createDom, createSessionHarness,
  installHoldConfirm, loadClassic, makeResponse, makeEvent,
};
