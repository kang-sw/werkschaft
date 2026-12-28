const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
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
    const s = sel.trim();
    if (!s) return false;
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
    removeAttribute(name) { delete this.attributes[name]; }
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
      this.parentNode = null;
    }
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
    }
    select() {}
    scrollIntoView() { this.scrolledIntoView = true; }
    getBoundingClientRect() { return this._rect; }
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); }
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
    addEventListener(type, fn) { (docListeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { docListeners[type] = (docListeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(ev) {
      const event = Object.assign({
        preventDefault() {},
        stopPropagation() {},
        stopImmediatePropagation() {}
      }, ev);
      for (const fn of (docListeners[event.type] || []).slice()) fn(event);
    }
  };
  doc.documentElement = new FakeElement("html", doc);
  doc.documentElement.lang = "en";
  doc.body = new FakeElement("body", doc);
  doc.documentElement.append(doc.body);
  return { doc, FakeElement };
}

function makeAccountEnv(opts = {}) {
  const { doc } = createFakeDOM();
  const en = readLocale("en");
  const winListeners = Object.create(null);
  const timers = [];
  let nextTimerId = 1;

  const setTimeoutStub = (fn, ms) => {
    const id = nextTimerId++;
    timers.push({ id, fn, ms, cleared: false });
    return id;
  };
  const clearTimeoutStub = (id) => {
    const t = timers.find(item => item.id === id);
    if (t) t.cleared = true;
  };

  const storageMap = new Map();
  const localStorageStub = opts.localStorage !== undefined ? opts.localStorage : {
    getItem(k) { return storageMap.has(String(k)) ? storageMap.get(String(k)) : null; },
    setItem(k, v) { storageMap.set(String(k), String(v)); },
    removeItem(k) { storageMap.delete(String(k)); },
    clear() { storageMap.clear(); }
  };

  const win = {
    document: doc,
    localStorage: localStorageStub,
    getComputedStyle: element => ({ getPropertyValue: name => element.style[name] || "" }),
    setTimeout: opts.fakeTimers ? setTimeoutStub : setTimeout,
    clearTimeout: opts.fakeTimers ? clearTimeoutStub : clearTimeout,
    wsT(key, ...args) {
      let raw = en[key] || key;
      args.forEach((arg, idx) => { raw = raw.replaceAll("{" + idx + "}", String(arg)); });
      return raw;
    },
    addEventListener(type, fn) { (winListeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { winListeners[type] = (winListeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(ev) {
      const event = Object.assign({
        preventDefault() {},
        stopPropagation() {},
        stopImmediatePropagation() {}
      }, ev);
      for (const fn of (winListeners[event.type] || []).slice()) fn(event);
    }
  };

  const fetchCalls = [];
  const fetchImpl = async (url, options = {}) => {
    const body = options.body ? JSON.parse(options.body) : undefined;
    fetchCalls.push({ url, method: options.method || "GET", body });
    if (typeof opts.onFetch === "function") return opts.onFetch(url, options, body);
    return { ok: true, status: 200, json: async () => ({}) };
  };

  const ctx = vm.createContext({
    window: win,
    document: doc,
    localStorage: localStorageStub,
    getComputedStyle: element => win.getComputedStyle(element),
    fetch: fetchImpl,
    URL,
    Date,
    Uint8Array,
    atob: globalThis.atob,
    location: { protocol: "http:", host: "127.0.0.1:4123" },
    setTimeout: win.setTimeout,
    clearTimeout: win.clearTimeout,
    navigator: { clipboard: { writeText: async () => {} } }
  });
  vm.runInContext(readAsset("hold-confirm.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-account-shared.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-account-harness-render.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-account-harness.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-account-runtime.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-account-pirpc-pty.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-account-pirpc-picker.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-account-pirpc-native.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-account-pirpc.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-account.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-adapters.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-voice-modal.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-voice.js"), ctx);

  function el(tag, cls, text) {
    const node = doc.createElement(tag);
    if (cls) node.className = cls;
    if (text != null && text !== "") node.textContent = text;
    return node;
  }
  function button(cls, label, onClick) {
    const b = el("button", cls, label);
    b.type = "button";
    if (onClick) b.addEventListener("click", onClick);
    return b;
  }
  function append(parent, ...items) { parent.append(...items); return parent; }
  function svgIcon(name) { const s = el("span", "svg-icon"); s.dataset.icon = name; return s; }

  return { doc, win, el, button, append, svgIcon, fetchCalls, timers, localStorage: localStorageStub };
}

function mountAdaptersPolicy(opts = {}) {
  const env = makeAccountEnv({
    fakeTimers: true,
    onFetch: opts.onFetch || (async url => {
      if (url === "/api/account/status") {
        return { ok: true, status: 200, json: async () => ({ loopback_peer: true, slots: {}, harness_auth: [], voice_keys: {} }) };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    })
  });
  const requestCalls = [];
  let currentValue = opts.initialValue || "";
  let gate = null;
  let failNext = false;
  let throwNext = false;
  let snapshotFails = !!opts.snapshotFails;
  const request = (path, body) => {
    requestCalls.push({ path, body });
    if (path === "/api/config/snapshot?scope=global") {
      if (snapshotFails) { snapshotFails = false; return Promise.reject(new Error("snapshot failed")); }
      return Promise.resolve({ entries: [
        { key: "agent.werk_endpoints", value: "{}" },
        { key: "agent.disabled_harnesses", value: currentValue }
      ] });
    }
    if (path === "/api/config/set") {
      if (throwNext) { throwNext = false; throw new Error("synchronous write failure"); }
      if (failNext) { failNext = false; return Promise.reject(new Error("write failed")); }
      const apply = () => {
        currentValue = body.value || "";
        return { entry: { key: body.key, value: currentValue } };
      };
      if (gate) { const pending = gate; gate = null; return pending.then(apply); }
      return Promise.resolve(apply());
    }
    if (path === "/api/config/reset") {
      currentValue = "";
      return Promise.resolve({ entry: { key: body.key, value: "" } });
    }
    return Promise.resolve({});
  };
  const events = [];
  env.doc.addEventListener("ws-account-changed", event => events.push(event));
  const combobox = { invalidated: 0, invalidateChoices() { this.invalidated++; } };
  env.win.WsSettingsCombobox = combobox;
  let scope = opts.scope || "global";
  const controller = env.win.WsSettingsAdapters.create({
    el: env.el, append: env.append, t: env.win.wsT, request,
    getScope: () => scope
  });
  env.doc.body.append(controller.element);
  const chip = name => controller.element.querySelector('[data-harness-chip="' + name + '"]');
  const chips = () => controller.element.querySelectorAll("[data-harness-chip]");
  const pendingTimers = () => env.timers.filter(t => !t.cleared);
  const runHoldTimer = () => {
    const timer = pendingTimers().find(t => t.ms === 1000);
    assert.ok(timer, "expected a 1000ms hold-confirm timer");
    timer.cleared = true;
    timer.fn();
  };
  const hold = (name, complete = true) => {
    const el = chip(name);
    el.dispatchEvent({ type: "pointerdown", button: 0, pointerId: 1, target: el });
    if (complete) {
      runHoldTimer();
      assert.equal(el.getAttribute("data-hold-state"), "ready");
      env.win.dispatchEvent({ type: "pointerup", pointerId: 1, target: el });
    }
  };
  const keyHold = (name, key, complete = true) => {
    const el = chip(name);
    let prevented = 0;
    el.dispatchEvent({ type: "keydown", key, repeat: false, preventDefault() { prevented++; } });
    if (complete) {
      runHoldTimer();
      assert.equal(el.getAttribute("data-hold-state"), "ready");
      env.win.dispatchEvent({ type: "keyup", key, target: el });
    }
    return prevented;
  };
  return {
    env, controller, requestCalls, events, combobox, chip, chips, pendingTimers, runHoldTimer, hold, keyHold,
    setScope(value) { scope = value; },
    holdNextWrite() {
      let resolve;
      const promise = new Promise(done => { resolve = done; });
      gate = promise;
      return () => resolve();
    },
    failNextWrite() { failNext = true; },
    throwNextWrite() { throwNext = true; },
    currentValue: () => currentValue
  };
}

const flushAccount = () => new Promise(resolve => setImmediate(resolve));

test("Account panel no longer mounts harness policy controls and hides the harness group when empty", async () => {
  const env = makeAccountEnv({
    onFetch: async url => {
      if (url === "/api/account/status") return { ok: true, status: 200, json: async () => ({ loopback_peer: true, slots: {}, harness_auth: [], voice_keys: {} }) };
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });
  const request = async (path) => {
    if (path === "/api/config/snapshot?scope=global") return { entries: [{ key: "agent.werk_endpoints", value: "{}" }, { key: "agent.disabled_harnesses", value: "codex" }] };
    return {};
  };
  const controller = env.win.WsSettingsAccount.create({
    el: env.el, button: env.button, append: env.append, svgIcon: env.svgIcon,
    request, showTiers: () => {}, onChange: () => {},
    endpointSpec: { label: "js.settings.key.agent.werk_endpoints.label", description: "js.settings.key.agent.werk_endpoints.description" },
    openVoice: () => {}, isVoiceOpenRouterShared: () => true
  });
  env.doc.body.append(controller.panel);
  await flushAccount();
  assert.equal(controller.panel.querySelector("[data-adapters-harness-policy]"), null, "policy block left Account");
  assert.equal(controller.panel.querySelector("[data-harness-chip]"), null, "no harness chips inside Account");
  const harnessGroup = controller.panel.querySelector('[data-account-group="harness"]');
  assert.equal(harnessGroup.hidden, true, "empty harness group stays hidden");
});

test("Adapters harness chip bar renders five compact chips, holds 1000ms both directions, and guards the last enabled harness", async () => {
  const t = mountAdaptersPolicy();
  const { env, controller, requestCalls, events, combobox, chip, chips, env: e } = t;
  await flushAccount();
  const en = readLocale("en");
  assert.deepEqual(chips().map(c => c.dataset.harnessChip), ["claude", "codex", "agy", "werk", "pi-rpc"]);
  assert.equal(controller.element.dataset.settingsSearchTarget, "adapters-harness-policy");
  assert.equal(chip("claude").querySelector(".adp-chip-name").textContent, "Claude Code");
  assert.equal(chip("codex").querySelector(".adp-chip-name").textContent, "Codex CLI");
  assert.equal(chip("agy").querySelector(".adp-chip-name").textContent, "Antigravity");
  assert.equal(chip("werk").querySelector(".adp-chip-name").textContent, en["js.settings.section.werk"]);
  assert.equal(chip("pi-rpc").querySelector(".adp-chip-name").textContent, "Pi");
  assert.equal(controller.element.querySelector(".adp-chip-bar").children.length, 5);

  // Plain click does not toggle.
  chip("codex").click();
  await flushAccount();
  assert.equal(requestCalls.filter(c => c.path === "/api/config/set").length, 0, "plain click rejected");
  assert.equal(chip("codex").dataset.disabled, "false");

  // Short hold release gives localized rejection feedback and does not toggle.
  const codex = chip("codex");
  codex.dispatchEvent({ type: "pointerdown", button: 0, pointerId: 1, target: codex });
  env.win.dispatchEvent({ type: "pointerup", pointerId: 1, target: codex });
  assert.equal(codex.getAttribute("data-hold-state"), null);
  assert.ok(codex.classList.contains("d-hold-rejected"), "early release rejects");
  const badge = env.doc.body.querySelector(".d-hold-reject-badge");
  assert.ok(badge, "rejection badge shown");
  assert.equal(badge.textContent, en["js.settings.adapters.harness_hold_reject"]);
  assert.equal(requestCalls.filter(c => c.path === "/api/config/set").length, 0);

  // ON -> OFF after a full 1000ms hold.
  t.hold("codex", true);
  await flushAccount();
  assert.deepEqual(JSON.parse(JSON.stringify(requestCalls.at(-1))), {
    path: "/api/config/set",
    body: { scope: "global", key: "agent.disabled_harnesses", selectors: {}, value: "codex" }
  });
  assert.equal(chip("codex").dataset.disabled, "true");
  assert.equal(chip("codex").getAttribute("aria-checked"), "false");
  assert.equal(chip("codex").getAttribute("aria-label"), "Enable Codex CLI");
  assert.equal(chip("codex").title, "Enable Codex CLI · " + en["js.settings.adapters.harness_hold_hint"]);
  assert.equal(events.length, 1);
  assert.deepEqual(Array.from(events.at(-1).detail.disabled_harnesses), ["codex"]);
  assert.equal(combobox.invalidated, 1);

  // OFF -> ON also requires a full 1000ms hold.
  t.hold("codex", true);
  await flushAccount();
  assert.deepEqual(JSON.parse(JSON.stringify(requestCalls.at(-1).body)), { scope: "global", key: "agent.disabled_harnesses", selectors: {} });
  assert.equal(Object.prototype.hasOwnProperty.call(requestCalls.at(-1).body, "value"), false);
  assert.equal(requestCalls.at(-1).path, "/api/config/reset");
  assert.equal(chip("codex").dataset.disabled, "false");
  assert.equal(events.length, 2);
  assert.deepEqual(Array.from(events.at(-1).detail.disabled_harnesses), []);
  assert.equal(combobox.invalidated, 2);

  // Keyboard Space hold confirms too.
  const prevented = t.keyHold("codex", " ", true);
  assert.equal(prevented, 1);
  await flushAccount();
  assert.equal(chip("codex").dataset.disabled, "true");
  assert.equal(events.length, 3);

  // Disable the remaining harnesses to leave only Claude enabled.
  for (const name of ["agy", "werk", "pi-rpc"]) {
    t.hold(name, true);
    await flushAccount();
  }
  const claude = chip("claude");
  assert.equal(claude.dataset.locked, "true");
  assert.equal(claude.disabled, true);
  assert.equal(claude.getAttribute("aria-disabled"), "true");
  assert.equal(claude.getAttribute("aria-checked"), "true");
  const note = controller.element.querySelector("[data-harness-policy-note]");
  assert.equal(note.hidden, false);
  assert.equal(note.textContent, en["js.settings.adapters.harness_disable_last_lead"]);
  assert.equal(note.getAttribute("role"), "status");
  const beforeLocked = requestCalls.length;
  claude.dispatchEvent({ type: "pointerdown", button: 0, pointerId: 2, target: claude });
  assert.equal(claude.getAttribute("data-hold-state"), null, "last enabled harness cannot start a hold");
  claude.click();
  await flushAccount();
  assert.equal(requestCalls.length, beforeLocked);
  assert.equal(chip("pi-rpc").disabled, false, "disabled harnesses remain re-enablable");

  // Re-enable Pi: Claude unlocks.
  t.hold("pi-rpc", true);
  await flushAccount();
  assert.equal(claude.dataset.locked, "false");
  assert.equal(claude.disabled, false);
  assert.equal(note.hidden, true);
  assert.deepEqual(Array.from(events.at(-1).detail.disabled_harnesses), ["codex", "agy", "werk"]);
});

test("Adapters chip bar cancels holds on leave, Escape, and release, and blocks non-global scopes", async () => {
  const t = mountAdaptersPolicy();
  const { env, controller, requestCalls, chip } = t;
  await flushAccount();
  const en = readLocale("en");
  const claude = chip("claude");

  // Pointer leave cancels.
  claude.dispatchEvent({ type: "pointerdown", button: 0, pointerId: 1, target: claude });
  assert.equal(claude.getAttribute("data-hold-state"), "holding");
  claude.dispatchEvent({ type: "pointerleave" });
  assert.equal(claude.getAttribute("data-hold-state"), null);
  assert.equal(requestCalls.filter(c => c.path === "/api/config/set").length, 0);

  // Escape cancels keyboard hold.
  claude.dispatchEvent({ type: "keydown", key: "Enter", repeat: false, preventDefault() {} });
  assert.equal(claude.getAttribute("data-hold-state"), "holding");
  env.win.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(claude.getAttribute("data-hold-state"), null);
  assert.equal(requestCalls.filter(c => c.path === "/api/config/set").length, 0);

  // Enter keyboard hold confirms after 1000ms.
  claude.dispatchEvent({ type: "keydown", key: "Enter", repeat: false, preventDefault() {} });
  t.runHoldTimer();
  assert.equal(claude.getAttribute("data-hold-state"), "ready");
  env.win.dispatchEvent({ type: "keyup", key: "Enter", target: claude });
  await flushAccount();
  assert.equal(requestCalls.at(-1).body.value, "claude");
  assert.equal(chip("claude").dataset.disabled, "true");

  // Non-global scope renders read-only with canonical global_only lock.
  t.setScope("repo");
  controller.sync();
  const lock = controller.element.querySelector("[data-adapters-policy-lock]");
  assert.equal(lock.hidden, false);
  assert.equal(lock.textContent, en["js.settings.disabled.global_only"]);
  for (const name of ["claude", "codex", "agy", "werk", "pi-rpc"]) {
    assert.equal(chip(name).disabled, true, name + " read-only outside global scope");
    assert.equal(chip(name).getAttribute("aria-disabled"), "true");
  }
  const beforeScope = requestCalls.length;
  chip("codex").dispatchEvent({ type: "pointerdown", button: 0, pointerId: 3, target: chip("codex") });
  assert.equal(chip("codex").getAttribute("data-hold-state"), null);
  chip("codex").click();
  await flushAccount();
  assert.equal(requestCalls.length, beforeScope);
  assert.equal(controller.element.dataset.scopeReadonly, "true");

  t.setScope("global");
  controller.sync();
  assert.equal(lock.hidden, true);
  assert.equal(chip("codex").disabled, false);
});

test("Adapters chip bar recovers from load and write failures, holds pending state, and accepts external policy updates", async () => {
  const t = mountAdaptersPolicy({ snapshotFails: true });
  const { controller, requestCalls, events, combobox, chip } = t;
  await flushAccount();
  const en = readLocale("en");
  const notice = controller.element.querySelector("[data-harness-policy-error]");
  assert.equal(notice.hidden, false);
  assert.match(notice.textContent, /Could not load disabled harnesses/);
  for (const name of ["claude", "codex", "agy", "werk", "pi-rpc"]) assert.equal(chip(name).disabled, true);
  const retry = notice.querySelectorAll("button").find(button => button.textContent.trim() === "Retry");
  assert.ok(retry, "failed policy load offers a retry");
  retry.click();
  await flushAccount();
  assert.equal(notice.hidden, true);
  assert.equal(chip("claude").disabled, false);
  assert.equal(requestCalls.filter(call => call.path === "/api/config/snapshot?scope=global").length, 2);

  t.failNextWrite();
  t.hold("codex", true);
  await flushAccount();
  assert.equal(chip("codex").dataset.disabled, "false");
  const note = controller.element.querySelector("[data-harness-policy-note]");
  assert.equal(note.hidden, false);
  assert.equal(note.textContent, en["js.settings.adapters.harness_toggle_failed"]);
  assert.equal(note.getAttribute("role"), "alert");
  assert.ok(note.classList.contains("fail"));
  assert.equal(events.length, 0);
  assert.equal(combobox.invalidated, 0);

  t.throwNextWrite();
  t.hold("agy", true);
  await flushAccount();
  assert.equal(chip("agy").dataset.disabled, "false");
  assert.equal(controller.element.querySelector("[data-harness-policy-note]").getAttribute("role"), "alert");

  const release = t.holdNextWrite();
  t.hold("codex", true);
  assert.equal(chip("codex").dataset.pending, "true");
  for (const name of ["claude", "codex", "agy", "werk", "pi-rpc"]) {
    assert.equal(chip(name).disabled, true, name + " is blocked while a write is pending");
  }
  const beforePending = requestCalls.length;
  chip("werk").dispatchEvent({ type: "pointerdown", button: 0, pointerId: 4, target: chip("werk") });
  assert.equal(chip("werk").getAttribute("data-hold-state"), null);
  await flushAccount();
  assert.equal(requestCalls.length, beforePending);
  assert.equal(events.length, 0);
  release();
  await flushAccount();
  assert.equal(chip("codex").dataset.disabled, "true");
  assert.equal(chip("codex").dataset.pending, "false");
  assert.equal(chip("codex").disabled, false);
  assert.equal(controller.element.querySelector("[data-harness-policy-note]").hidden, true);
  assert.deepEqual(Array.from(events.at(-1).detail.disabled_harnesses), ["codex"]);
  assert.equal(combobox.invalidated, 1);

  t.hold("agy", true);
  await flushAccount();
  assert.equal(requestCalls.at(-1).body.value, "codex,agy");
  assert.equal(events.length, 2);
  assert.equal(combobox.invalidated, 2);

  controller.applyDisabledHarnesses(["werk", "pi-rpc"]);
  assert.equal(chip("werk").dataset.disabled, "true");
  assert.equal(chip("pi-rpc").dataset.disabled, "true");
  assert.equal(chip("codex").dataset.disabled, "false");
  assert.equal(chip("agy").dataset.disabled, "false");
  assert.equal(events.length, 2, "applying an external policy event does not echo another event");
  assert.equal(combobox.invalidated, 2);
  assert.equal(t.currentValue(), "codex,agy");
});

test("Adapters harness policy locale keys stay in parity and hb.disabled.title points at Harness adapters", () => {
  const keys = [
    "js.settings.adapters.harness_policy_title",
    "js.settings.adapters.harness_hold_hint",
    "js.settings.adapters.harness_hold_reject",
    "js.settings.adapters.harness_disable_last_lead",
    "js.settings.adapters.harness_toggle_disable",
    "js.settings.adapters.harness_toggle_enable",
    "js.settings.adapters.harness_toggle_failed",
    "js.settings.adapters.harness_toggle_load_failed"
  ];
  const removed = [
    "harness_policy_title",
    "harness_disable_last_lead",
    "harness_toggle_disable",
    "harness_toggle_enable",
    "harness_toggle_failed",
    "harness_toggle_load_failed"
  ];
  const en = readLocale("en");
  for (const name of ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"]) {
    const table = readLocale(name);
    for (const key of keys) {
      assert.ok(typeof table[key] === "string" && table[key].trim(), name + " missing " + key);
      assert.equal((table[key].match(/\{\d+\}/g) || []).length, (en[key].match(/\{\d+\}/g) || []).length, name + " placeholder parity " + key);
    }
    for (const suffix of removed) assert.equal(Object.prototype.hasOwnProperty.call(table, "js.settings.account." + suffix), false, name + " retained Account " + suffix);
    assert.ok(table["js.hb.disabled.title"].includes(table["js.settings.section.adapters"]), name + " hb.disabled.title should name the adapters section");
  }
});

test("split account and voice modules stay well under 1,000 lines and pages.go loads them in dependency order", () => {
  const files = [
    "dashboard-settings-account-shared.js",
    "dashboard-settings-account-harness-render.js",
    "dashboard-settings-account-harness.js",
    "dashboard-settings-account-runtime.js",
    "dashboard-settings-account-pirpc-pty.js",
    "dashboard-settings-account-pirpc-picker.js",
    "dashboard-settings-account-pirpc-native.js",
    "dashboard-settings-account-pirpc.js",
    "dashboard-settings-account.js",
    "dashboard-settings-voice-modal.js",
    "dashboard-settings-voice.js"
  ];
  for (const name of files) {
    const lines = readAsset(name).split("\n").length;
    assert.ok(lines < 1000, `${name} has ${lines} lines; must remain below 1,000 lines`);
  }
  const bundlesGo = fs.readFileSync(path.join(__dirname, "script_bundles.go"), "utf8");
  const sharedIdx = bundlesGo.indexOf("dashboard-settings-account-shared.js");
  const harnessRenderIdx = bundlesGo.indexOf("dashboard-settings-account-harness-render.js");
  const harnessIdx = bundlesGo.indexOf("dashboard-settings-account-harness.js");
  const runtimeIdx = bundlesGo.indexOf("dashboard-settings-account-runtime.js");
  const pirpcIdx = bundlesGo.indexOf("dashboard-settings-account-pirpc.js");
  const voiceModalIdx = bundlesGo.indexOf("dashboard-settings-voice-modal.js");
  const voiceIdx = bundlesGo.indexOf("dashboard-settings-voice.js");
  const accountIdx = bundlesGo.indexOf("dashboard-settings-account.js");
  const settingsIdx = bundlesGo.indexOf("dashboard-settings.js");
  assert.ok(sharedIdx > 0 && harnessRenderIdx > sharedIdx && harnessIdx > harnessRenderIdx && runtimeIdx > harnessIdx && pirpcIdx > runtimeIdx && accountIdx > pirpcIdx && settingsIdx > accountIdx,
    "script_bundles.go must load account shared -> harness render -> harness -> runtime -> pirpc -> coordinator before dashboard-settings.js");
  assert.ok(voiceModalIdx > 0 && voiceIdx > voiceModalIdx && voiceIdx < settingsIdx, "script_bundles.go must load dashboard-settings-voice-modal.js before dashboard-settings-voice.js and dashboard-settings.js");
});

test("dashboard-settings.js registers voice section, groups Account, HTTP Auth and Voice under account_auth, hides voice without module, and normalizes legacy ?section=account&provider=voice", () => {
  const src = ["dashboard-settings-sections.js", "dashboard-settings-render.js", "dashboard-settings.js"].map(readAsset).join("\n;\n");
  assert.match(src, /var sections = \[[^\]]*"account",\s*"http_auth",\s*"voice"/);
  assert.match(src, /voice:\s*"js\.settings\.section\.voice"/);
  assert.match(src, /voice:\s*"js\.settings\.section_note\.voice"/);
  assert.match(src, /name === "voice" \? !!state\.voice/);
  assert.match(readAsset("dashboard-settings-nav.js"), /id: "account-auth", label: "js\.settings\.nav\.account_auth", items: \[\["account"\], \["http_auth"\], \["voice"\]\]/);

  // Extract startup query parsing normalization logic contract
  assert.match(src, /if \(requestedSection === "account" && requestedProvider === "voice"\)\s*\{\s*requestedSection = "voice";\s*requestedProvider = "";\s*\}/);
  // Extract selectSection normalization contract
  assert.match(src, /if \(name === "account" && provider === "voice"\)\s*\{\s*name = "voice";\s*provider = "";\s*\}/);
});

test("Account OpenRouter chip follows key and link changes and opens only on trusted clicks", async () => {
  let configured = false, slots = [], reads = 0;
  const link = { id: "slt_or", linked_provider: "openrouter" };
  const env = makeAccountEnv({
    onFetch: async url => {
      assert.equal(url, "/api/account/status");
      return { ok: true, status: 200, json: async () => ({
        loopback_peer: true, openrouter: { configured }, slots: {}, harness_auth: [], voice_keys: {}
      }) };
    }
  });
  const opened = [], sections = [];
  env.win.openHTTPAuthRegistration = opts => opened.push({ ...opts });
  const controller = env.win.WsSettingsAccount.create({
    el: env.el, button: env.button, append: env.append, svgIcon: env.svgIcon,
    showTiers() {}, onChange() {}, selectSection: (...args) => sections.push(args),
    endpointSpec: { label: "js.settings.key.agent.werk_endpoints.label", description: "js.settings.key.agent.werk_endpoints.description" },
    request: async url => {
      if (url === "/api/config/snapshot?scope=global") return { entries: [{ key: "agent.werk_endpoints", value: "{}" }] };
      assert.equal(url, "/api/http-auth/slots");
      reads++;
      return { slots, linked_key_configured: configured };
    }
  });
  env.doc.body.append(controller.panel);
  await controller.refreshStatus();
  controller.ensureEndpoints();
  await flushAccount();
  const chip = () => controller.panel.querySelector("[data-account-curl-chip]");
  const trusted = () => chip().dispatchEvent({ type: "click", isTrusted: true });
  const changed = action => env.win.dispatchEvent({ type: "ws:http-auth-changed", detail: { action, slot: link } });
  assert.equal(chip().dataset.accountCurlChip, "unset");
  assert.equal(chip().disabled, true);
  trusted();
  assert.equal(sections.length, 0);

  configured = true;
  await controller.refreshStatus();
  assert.equal(chip().dataset.accountCurlChip, "create");
  assert.equal(chip().getAttribute("data-ws-dom-exclude"), "1");
  chip().click();
  assert.equal(sections.length, 0);
  trusted();
  assert.deepEqual(sections, [["http_auth", "openrouter"]]);
  slots = [link];
  changed("saved");
  await flushAccount();
  assert.equal(chip().dataset.accountCurlChip, "manage");
  trusted();
  configured = false;
  await controller.refreshStatus();
  assert.equal(chip().dataset.accountCurlChip, "missing");
  trusted();
  assert.deepEqual(sections, Array(3).fill(["http_auth", "openrouter"]));
  assert.equal(opened.length, 0, "the chip never opens the registration modal");

  slots = [];
  changed("deleted");
  await flushAccount();
  assert.equal(chip().dataset.accountCurlChip, "unset");
  assert.equal(reads, 5);
  controller.closeEditors();
  changed("saved");
  assert.equal(reads, 5);
  assert.equal(chip(), null);
  controller.ensureEndpoints();
  await flushAccount();
  assert.equal(reads, 6);
  controller.destroy();
  changed("deleted");
  assert.equal(reads, 6);
});

test("Account panel renders 2 purpose groups, inline slot rename validation + API call, disabled OpenAI consent when signed out, OpenRouter voice chip, and SSE rename preservation", async () => {
  let renameResponse = null;
  let statusPayload = {
    loopback_peer: true,
    openrouter: { configured: true, masked: "...9f3c", verification: { state: "verified" } },
    openai: null,
    openai_ready: false,
    sign_in: { state: "idle" },
    consent_prompt: 0,
    local_keys: [],
    slots: {
      claude: [
        { id: "default", label: "Default", kind: "default", active: true, signed_in: true, config_dir: "/home/u/.claude" },
        { id: "work-1", label: "Work", kind: "managed", active: false, signed_in: true, config_dir: "/home/u/.claude-work" }
      ],
      codex: [
        { id: "default", label: "Default", kind: "default", active: true, signed_in: true, config_dir: "/home/u/.codex" }
      ]
    },
    harness_auth: [
      { harness: "agy", label: "Antigravity", probed: true, auth_required: false }
    ],
    voice_keys: {}
  };

  let voiceOpened = 0;
  let voiceShared = true;
  const env = makeAccountEnv({
    onFetch: async (url, _opts, body) => {
      if (url === "/api/account/status") return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload)) };
      if (url === "/api/account/slots/rename") {
        if (renameResponse) return renameResponse;
        const slot = statusPayload.slots[body.harness].find(s => s.id === body.slot_id);
        slot.label = body.label;
        return { ok: true, status: 200, json: async () => Object.assign({}, slot) };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });

  const controller = env.win.WsSettingsAccount.create({
    el: env.el,
    button: env.button,
    append: env.append,
    svgIcon: env.svgIcon,
    request: async () => ({ entries: [{ key: "agent.werk_endpoints", value: "{}" }] }),
    showTiers: () => {},
    onChange: () => {},
    endpointSpec: { label: "js.settings.key.agent.werk_endpoints.label", description: "js.settings.key.agent.werk_endpoints.description" },
    openVoice: () => { voiceOpened++; },
    isVoiceOpenRouterShared: () => voiceShared
  });
  env.doc.body.append(controller.panel);
  await controller.refreshStatus();

  // 1. Three purpose groups in order (pirpc hidden when status.pi_runtime is absent)
  const groups = controller.panel.querySelectorAll("[data-account-group]");
  assert.deepEqual(groups.map(g => g.dataset.accountGroup), ["harness", "runtime", "pirpc"]);
  assert.equal(groups[2].hidden, true, "pirpc group must stay hidden when status.pi_runtime is absent");

  // 2. OpenAI consent sub-setting lives inside OpenAI's .acc-kids stem and is visible & disabled when signed out
  const oaBlock = controller.panel.querySelector('[data-account-row="openai"]');
  const consentRow = oaBlock.querySelector('.acc-kids [data-account-row="openai-consent"]');
  assert.ok(consentRow, "OpenAI consent sub-setting must live inside OpenAI's Level-2 .acc-kids stem");
  const consentSwitch = consentRow.querySelector('[role="switch"]');
  assert.equal(consentSwitch.disabled, true);
  assert.equal(consentSwitch.getAttribute("aria-checked"), "false");

  // 3. OpenRouter voice shared chip appears and triggers openVoice()
  const chip = controller.panel.querySelector('[data-account-voice-chip]');
  assert.ok(chip, "OpenRouter row must render clickable Voice chip when shared key mode is active");
  chip.click();
  assert.equal(voiceOpened, 1);

  // When voice stops sharing OpenRouter, syncVoiceState hides the chip
  voiceShared = false;
  controller.syncVoiceState();
  assert.equal(controller.panel.querySelector('[data-account-voice-chip]'), null);

  // 4. Default slot is NOT renameable/removable; non-default slot supports inline rename
  const getClaudeBlock = () => controller.panel.querySelector('[data-account-row="slots-claude"]');
  const slotRows = getClaudeBlock().querySelectorAll("[data-slot-id]");
  assert.equal(slotRows.length, 2);
  const defaultBtns = slotRows[0].querySelectorAll(".acc-row-act button").map(b => b.textContent);
  assert.deepEqual(defaultBtns, ["Refresh login"], "Default slot offers only Refresh login (no rename/remove)");

  const renameBtn = slotRows[1].querySelectorAll(".acc-row-act button").find(b => b.textContent === "Rename");
  assert.ok(renameBtn, "Non-default slot must render Rename button");
  renameBtn.click();

  const renameInput = getClaudeBlock().querySelector("[data-slot-rename-input]");
  assert.ok(renameInput, "Inline rename input should open");
  assert.equal(renameInput.value, "Work");

  // SSE refresh while rename input is open preserves the editor and user's typed draft!
  renameInput.value = "Team Alpha";
  await controller.refreshStatus();
  const preservedInput = getClaudeBlock().querySelector("[data-slot-rename-input]");
  assert.ok(preservedInput, "Inline rename editor must survive background SSE refresh");
  assert.equal(preservedInput.value, "Team Alpha");

  // Validation: empty label rejected client-side without hitting API
  const beforeCalls = env.fetchCalls.length;
  preservedInput.value = "   ";
  preservedInput.parentNode.dispatchEvent({ type: "submit" });
  assert.equal(env.fetchCalls.length, beforeCalls);
  assert.equal(preservedInput.getAttribute("aria-invalid"), "true");

  // Validation: >80 runes rejected client-side without hitting API
  preservedInput.value = "가".repeat(81);
  preservedInput.parentNode.dispatchEvent({ type: "submit" });
  assert.equal(env.fetchCalls.length, beforeCalls);

  // Server error preserves editor and displays mapped error message
  renameResponse = { ok: false, status: 400, json: async () => ({ error: "default_slot_immutable" }) };
  preservedInput.value = "Team Beta";
  preservedInput.parentNode.dispatchEvent({ type: "submit" });
  await new Promise(r => setImmediate(r));
  assert.ok(getClaudeBlock().querySelector("[data-slot-rename-input]"), "Editor stays open on server error");
  assert.match(getClaudeBlock().querySelector(".acc-rename-err").textContent, /cannot be renamed/);

  // Successful rename posts POST /api/account/slots/rename and updates label
  renameResponse = null;
  preservedInput.value = "Team Gamma";
  preservedInput.parentNode.dispatchEvent({ type: "submit" });
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  const renameCall = env.fetchCalls.filter(c => c.url === "/api/account/slots/rename").at(-1);
  assert.deepEqual(renameCall.body, { harness: "claude", slot_id: "work-1", label: "Team Gamma" });
  assert.equal(getClaudeBlock().querySelector("[data-slot-rename-input]"), null);
  assert.match(getClaudeBlock().textContent, /Team Gamma/);
  assert.equal(env.doc.activeElement, getClaudeBlock().querySelector('[data-slot-rename="work-1"]'), "Focus returns to Rename button after save");

  // Escape cancels open rename editor cleanly and restores focus
  const renameBtn2 = getClaudeBlock().querySelector('[data-slot-rename="work-1"]');
  renameBtn2.click();
  const inp2 = getClaudeBlock().querySelector("[data-slot-rename-input]");
  inp2.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(getClaudeBlock().querySelector("[data-slot-rename-input]"), null);
  assert.equal(env.doc.activeElement, getClaudeBlock().querySelector('[data-slot-rename="work-1"]'), "Focus returns to Rename button after Escape");

  // OpenAI consent becomes enabled when account is signed in and ready
  statusPayload.openai = { client_id: "cid-1", email: "user@example.test", signed_in: true, plan_enabled: true, background_consent: false };
  statusPayload.openai_ready = true;
  await controller.refreshStatus();
  assert.equal(consentSwitch.disabled, false);
  controller.destroy();
});

test("holdBar cancels on pointerleave, Escape, blur, and visibilitychange, and confirms only after full 1.5s hold", () => {
  const env = makeAccountEnv({ fakeTimers: true });
  const h = env.win.WsSettingsAccountShared.createHelpers({
    el: env.el,
    button: env.button,
    append: env.append,
    svgIcon: env.svgIcon,
    t: env.win.wsT
  });
  let confirmed = 0;
  const btn = h.holdBar("Remove", "Remove slot work", () => { confirmed++; });
  env.doc.body.append(btn);

  // Plain click does not trigger
  btn.click();
  assert.equal(confirmed, 0);

  // 1. Pointer leave cancels before timer completes
  btn.dispatchEvent({ type: "pointerdown", button: 0, pointerId: 1 });
  assert.equal(btn.getAttribute("data-hold-state"), "holding");
  btn.dispatchEvent({ type: "pointerleave" });
  assert.equal(btn.getAttribute("data-hold-state"), null);
  assert.equal(confirmed, 0);

  // 2. Escape cancels keyboard hold
  btn.dispatchEvent({ type: "keydown", key: " " });
  assert.equal(btn.getAttribute("data-hold-state"), "holding");
  env.win.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(btn.getAttribute("data-hold-state"), null);
  assert.equal(confirmed, 0);

  // 3. Window blur cancels hold
  btn.dispatchEvent({ type: "keydown", key: "Enter" });
  assert.equal(btn.getAttribute("data-hold-state"), "holding");
  env.win.dispatchEvent({ type: "blur" });
  assert.equal(btn.getAttribute("data-hold-state"), null);

  // 4. Document visibilitychange (hidden) cancels hold
  btn.dispatchEvent({ type: "pointerdown", button: 0, pointerId: 2 });
  env.doc.hidden = true;
  env.doc.dispatchEvent({ type: "visibilitychange" });
  assert.equal(btn.getAttribute("data-hold-state"), null);
  env.doc.hidden = false;

  // 5. Complete keyboard Space hold for 1500ms confirms on keyup
  btn.dispatchEvent({ type: "keydown", key: " " });
  const activeTimer = env.timers.filter(t => !t.cleared).at(-1);
  assert.equal(activeTimer.ms, 1500);
  activeTimer.fn();
  assert.equal(btn.getAttribute("data-hold-state"), "ready");
  env.win.dispatchEvent({ type: "keyup", key: " " });
  assert.equal(confirmed, 1);
});

test("WsSettingsVoice mounts independently for Settings -> Voice and renders Manage shared key in Account back-link", async () => {
  const env = makeAccountEnv();
  let openedAccount = 0;
  let status = { openrouter: { configured: true, masked: "...9f3c" }, voice_keys: [] };
  const voice = env.win.WsSettingsVoice.create({
    el: env.el,
    button: env.button,
    append: env.append,
    request: async () => ({ entries: [] }),
    accountRequest: async () => ({}),
    hold: () => {},
    message: (text) => env.el("p", "", text),
    password: () => env.el("input", "inp"),
    field: (label, control) => env.append(env.el("div", ""), env.el("label", "", label), control),
    errorText: (c) => c || "err",
    getStatus: () => status,
    getEndpoints: () => ({}),
    onOpenAccount: () => { openedAccount++; },
    window: env.win,
    document: env.doc
  });
  env.doc.body.append(voice.element);
  voice.applyConfigSnapshot({
    entries: [
      { key: "dashboard.voice_backend_order", value: "native openrouter" }
    ]
  });
  assert.equal(voice.isSharedOpenRouterKey(), true, "unset shared flag defaults to automatic fallback");
  status = {
    openrouter: { configured: true, masked: "...9f3c" },
    voice_keys: [{ provider: "openrouter_voice", configured: true, masked: "...1234" }]
  };
  assert.equal(voice.isSharedOpenRouterKey(), false, "dedicated key wins over shared fallback");
  const backLink = voice.element.querySelector(".vprow-chip-link");
  assert.ok(backLink, "Voice section must render back-link to Account for managing the shared OpenRouter key");
  backLink.click();
  assert.equal(openedAccount, 1);
  voice.destroy();
});

test("dashboard-settings-account.css uses borderless tonal surfaces, 2px indentation stem, responsive <760px rules, and zero :has()", () => {
  const css = readAsset("dashboard-settings-account.css");
  assert.doesNotMatch(css, /:has\(/, "zero :has() selectors");
  assert.match(css, /\.acc-grp\b/);
  assert.match(css, /\.acc-kids\b/);
  assert.match(css, /--acc-stem/);
  assert.match(css, /@media \(max-width:\s*760px\)/);
  assert.match(css, /\.acc-pi-prog-bar\b/);
  assert.match(css, /transform:\s*scaleX\(var\(--p,\s*0\)\)/);
  assert.match(css, /\.acc-pty-backdrop\b/);
});

test("Pi (pi-rpc) group filters pi-rpc out of Group 1, handles readiness checks, slot CRUD, choices invalidation, and ephemeral PTY login modal lifecycle", async () => {
  let statusPayload = {
    loopback_peer: true,
    openrouter: { configured: false },
    openai: null,
    openai_ready: false,
    sign_in: { state: "idle" },
    consent_prompt: 0,
    local_keys: [],
    pi_runtime: { installed: false, version: "1.5.2", installing: false, error: "" },
    pi_login: { state: "idle" },
    slots: {
      claude: [{ id: "default", label: "Default", active: true }],
      "pi-rpc": [
        { id: "default", label: "Default", active: true, config_dir: "/home/u/.pi/agent" },
        { id: "work-pi", label: "Work Pi", active: false, managed: true, config_dir: "/tmp/slots/pi-rpc/work-pi" }
      ]
    },
    harness_auth: [],
    voice_keys: {}
  };

  let completeCalls = 0;
  let cancelCalls = 0;
  let invalidated = 0;
  let runtimePostError = null;
  const runtimePosts = [];
  const env = makeAccountEnv({
    fakeTimers: true,
    onFetch: async (url, _opts, body) => {
      if (url === "/api/account/status") {
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload)) };
      }
      if (url === "/api/account/pi/runtime/install" || url === "/api/account/pi/runtime/uninstall") {
        runtimePosts.push(url.slice("/api/account/pi/runtime/".length));
        if (runtimePostError) {
          const error = runtimePostError;
          runtimePostError = null;
          return { ok: false, status: 503, json: async () => ({ error }) };
        }
        // Current daemon contract: both legacy POSTs only report readiness
        // (same installed state, no progress, no availability change).
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload.pi_runtime)) };
      }
      if (url === "/api/account/slots/switch") {
        statusPayload.slots[body.harness].forEach(s => { s.active = s.id === body.slot_id; });
        return { ok: true, status: 200, json: async () => ({ ok: true }) };
      }
      if (url === "/api/account/slots/rename") {
        const s = statusPayload.slots[body.harness].find(x => x.id === body.slot_id);
        s.label = body.label;
        return { ok: true, status: 200, json: async () => Object.assign({}, s) };
      }
      if (url === "/api/account/slots/remove") {
        statusPayload.slots[body.harness] = statusPayload.slots[body.harness].filter(x => x.id !== body.slot_id);
        return { ok: true, status: 200, json: async () => ({ ok: true }) };
      }
      if (url === "/api/account/pi/login/start") {
        statusPayload.pi_login = {
          state: "running", attempt: "att-1", slot_id: body.existing ? body.slot_id : "new-pi-1",
          label: body.label || "New Pi", existing: !!body.existing, provider: body.provider || "",
          ws_path: "/api/account/pi/login/ws?attempt=att-1"
        };
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload.pi_login)) };
      }
      if (url === "/api/account/pi/login/complete") {
        completeCalls++;
        if (completeCalls === 1) {
          return { ok: false, status: 422, json: async () => ({ error: "auth_not_ready" }) };
        }
        statusPayload.pi_login = { state: "succeeded", attempt: "att-1", slot_id: "new-pi-1", auth_ready: true };
        statusPayload.slots["pi-rpc"].push({ id: "new-pi-1", label: "New Pi", active: false, managed: true, config_dir: "/tmp/slots/pi-rpc/new-pi-1" });
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload.pi_login)) };
      }
      if (url === "/api/account/pi/login/cancel") {
        cancelCalls++;
        statusPayload.pi_login = { state: "cancelled", attempt: body.attempt || "att-1" };
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload.pi_login)) };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });

  env.doc.documentElement.setAttribute("data-term", "xterm-abc123.js");
  env.win.WsSettingsCombobox = { invalidateChoices() { invalidated++; } };

  // Mock xterm.js, FitAddon, ResizeObserver, WebSocket.
  const termInstances = [];
  env.win.Terminal = class FakeTerminal {
    constructor(opts) {
      this.options = opts;
      this.rows = 24;
      this.cols = 80;
      this.written = [];
      this.disposed = false;
      this._onData = null;
      termInstances.push(this);
    }
    loadAddon(a) { this.addon = a; }
    open(host) { this.host = host; }
    focus() { this.focused = true; }
    onData(fn) { this._onData = fn; }
    write(chunk) { this.written.push(Buffer.from(chunk).toString("utf8")); }
    writeln(line) { this.written.push(line); }
    dispose() { this.disposed = true; }
  };
  env.win.FitAddon = {
    FitAddon: class FakeFitAddon {
      fit() { this.fitted = (this.fitted || 0) + 1; }
    }
  };
  const roInstances = [];
  env.win.ResizeObserver = class FakeRO {
    constructor(cb) { this.cb = cb; this.disconnected = false; roInstances.push(this); }
    observe() {}
    disconnect() { this.disconnected = true; }
  };
  const wsInstances = [];
  env.win.WebSocket = class FakeWS {
    constructor(url) {
      this.url = url;
      this.readyState = 1;
      this.sent = [];
      this.closed = false;
      wsInstances.push(this);
    }
    send(msg) { this.sent.push(JSON.parse(msg)); }
    close() { this.closed = true; this.readyState = 3; }
  };

  const controller = env.win.WsSettingsAccount.create({
    el: env.el,
    button: env.button,
    append: env.append,
    svgIcon: env.svgIcon,
    request: async () => ({ entries: [{ key: "agent.werk_endpoints", value: "{}" }] }),
    showTiers: () => {},
    onChange: () => {},
    endpointSpec: { label: "js.settings.key.agent.werk_endpoints.label", description: "js.settings.key.agent.werk_endpoints.description" }
  });
  env.doc.body.append(controller.panel);
  await controller.refreshStatus();

  // 1. Group 1 (harness) must filter out pi-rpc even though status.slots["pi-rpc"] exists.
  const harnessGrp = controller.panel.querySelector('[data-account-group="harness"]');
  assert.equal(harnessGrp.querySelector('[data-account-row="slots-pi-rpc"]'), null, "pi-rpc must not appear in Group 1");
  assert.ok(harnessGrp.querySelector('[data-account-row="slots-claude"]'), "claude remains in Group 1");

  // 2. Group 3 (pirpc) is visible when status.pi_runtime is present.
  const pirpcGrp = controller.panel.querySelector('[data-account-group="pirpc"]');
  assert.equal(pirpcGrp.hidden, false);

  // 3. Unavailable and ready readiness states: the runtime block and both
  // unchanged legacy POST selectors only report readiness, never install/download/remove.
  const runtimeRow = () => pirpcGrp.querySelector('[data-account-row="pi-runtime"]');
  const assertReadinessCopy = (row) => {
    assert.doesNotMatch(row.textContent, /install|download|uninstall|remove/i, `runtime copy must not promise install/download/remove: ${row.textContent}`);
    for (const node of row.querySelectorAll("[aria-label], [title]")) {
      const label = [node.getAttribute("aria-label"), node.getAttribute("title")].filter(Boolean).join(" ");
      assert.doesNotMatch(label, /install|download|uninstall|remove/i, `runtime accessible copy must not promise install/download/remove: ${label}`);
    }
  };
  function triggerHold(btn) {
    btn.dispatchEvent({ type: "keydown", key: " " });
    const holdTimer = env.timers.filter(t => !t.cleared && t.ms === 1500).at(-1);
    assert.ok(holdTimer, "expected 1500ms hold-confirm timer");
    holdTimer.fn();
    assert.equal(btn.getAttribute("data-hold-state"), "ready");
    env.win.dispatchEvent({ type: "keyup", key: " " });
  }

  let row = runtimeRow();
  assert.ok(row, "expected Pi runtime block");
  assert.match(row.textContent, /Bundled Pi SDK runtime/);
  assert.match(row.textContent, /Not ready/);
  assertReadinessCopy(row);

  runtimePostError = "runtime_unavailable";
  row.querySelector("[data-pi-runtime-install]").click();
  await new Promise(r => setImmediate(r));
  assert.deepEqual(runtimePosts, ["install"]);
  assert.match(runtimeRow().querySelector(".acc-prov-notice").textContent, /Bundled Pi SDK runtime is unavailable/);
  assertReadinessCopy(runtimeRow());

  runtimeRow().querySelector("[data-pi-runtime-install]").click();
  await new Promise(r => setImmediate(r));
  assert.deepEqual(runtimePosts, ["install", "install"]);
  assert.equal(pirpcGrp.querySelector(".acc-pi-prog-bar"), null, "readiness POST renders no legacy progress");
  assert.equal(statusPayload.pi_runtime.installed, false);
  assert.equal(invalidated, 0, "unavailable readiness check must not invalidate choices");
  assertReadinessCopy(runtimeRow());

  statusPayload.pi_runtime = { installed: true, version: "1.5.2", installing: false, error: "" };
  await controller.refreshStatus();
  row = runtimeRow();
  assert.match(row.textContent, /Bundled Pi SDK runtime/);
  assert.match(row.textContent, /Ready/);
  assertReadinessCopy(row);

  row.querySelector("[data-pi-runtime-install]").click();
  await new Promise(r => setImmediate(r));
  assert.deepEqual(runtimePosts, ["install", "install", "install"]);
  assert.equal(pirpcGrp.querySelector(".acc-pi-prog-bar"), null, "recheck renders no legacy progress");
  assert.equal(statusPayload.pi_runtime.installed, true);
  assert.equal(invalidated, 1, "ready recheck invalidates choices");
  assertReadinessCopy(runtimeRow());

  triggerHold(runtimeRow().querySelector("[data-pi-runtime-uninstall]"));
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.deepEqual(runtimePosts, ["install", "install", "install", "uninstall"]);
  assert.equal(statusPayload.pi_runtime.installed, true, "uninstall POST preserves readiness");
  assert.equal(invalidated, 2, "readiness refresh invalidates choices");
  assertReadinessCopy(runtimeRow());

  // 4. Switch slot invalidates choices; inline rename preserves draft across SSE refresh and saves.
  const swBtn = pirpcGrp.querySelector('[data-slot-switch="work-pi"]');
  swBtn.click();
  await new Promise(r => setImmediate(r));
  assert.equal(invalidated, 3, "slot switch must invalidate choices");

  const rnBtn = pirpcGrp.querySelector('[data-slot-rename="work-pi"]');
  rnBtn.click();
  const rnInput = pirpcGrp.querySelector(".acc-rename-inp");
  rnInput.value = "Work Pi Updated";
  await controller.refreshStatus();
  assert.equal(pirpcGrp.querySelector(".acc-rename-inp").value, "Work Pi Updated", "SSE refresh must preserve open rename draft");
  pirpcGrp.querySelector(".acc-rename-form").dispatchEvent({ type: "submit" });
  await new Promise(r => setImmediate(r));
  assert.equal(statusPayload.slots["pi-rpc"].find(s => s.id === "work-pi").label, "Work Pi Updated");

  // 5. Add Account opens the native picker; its Terminal Login (Fallback) footer launches the PTY login modal -> WS hello/out/ping/in/size -> 422 stays open -> 200 closes & invalidates.
  pirpcGrp.querySelector("[data-pi-add-account]").click();
  await new Promise(r => setImmediate(r));
  const pickerEl = env.doc.body.querySelector("[data-pi-picker]");
  assert.ok(pickerEl, "expected add-account provider picker");
  pickerEl.querySelector("[data-pi-picker-label]").value = "New Pi";
  pickerEl.querySelector("[data-pi-picker-fallback]").click();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));

  const modalEl = env.doc.body.querySelector("[data-pi-pty-modal]");
  assert.ok(modalEl, "expected ephemeral PTY login modal in document.body");
  assert.equal(wsInstances.length, 1);
  assert.match(wsInstances[0].url, /\/api\/account\/pi\/login\/ws\?attempt=att-1$/);

  wsInstances[0].onopen();
  wsInstances[0].onmessage({ data: JSON.stringify({ t: "hello", state: "running", rows: 24, cols: 80 }) });
  wsInstances[0].onmessage({ data: JSON.stringify({ t: "out", data: Buffer.from("READY\r\n").toString("base64") }) });
  wsInstances[0].onmessage({ data: JSON.stringify({ t: "ping" }) });
  termInstances[0]._onData("/login\r");

  assert.ok(termInstances[0].written.includes("READY\r\n"));
  assert.ok(wsInstances[0].sent.some(f => f.t === "size" && f.rows === 24 && f.cols === 80));
  assert.ok(wsInstances[0].sent.some(f => f.t === "pong"));
  assert.ok(wsInstances[0].sent.some(f => f.t === "in" && f.data === "/login\r"));

  // First Verify & Save returns 422 auth_not_ready -> error shown, modal stays open.
  modalEl.querySelector("[data-pi-modal-complete]").click();
  await new Promise(r => setImmediate(r));
  assert.ok(env.doc.body.querySelector("[data-pi-pty-modal]"), "422 must keep modal open");
  assert.equal(modalEl.querySelector(".acc-pty-err").hidden, false);

  // Second Verify & Save succeeds -> invalidates choices, closes modal, disposes terminal + RO + WS.
  modalEl.querySelector("[data-pi-modal-complete]").click();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(env.doc.body.querySelector("[data-pi-pty-modal]"), null, "succeeded login closes modal");
  assert.equal(invalidated, 4, "succeeded login must invalidate choices");
  assert.equal(termInstances[0].disposed, true);
  assert.equal(wsInstances[0].closed, true);
  assert.equal(roInstances[0].disconnected, true);

  // 6. Existing-slot Terminal Login -> Cancel sends POST pi/login/cancel and cleans up.
  pirpcGrp.querySelector('[data-pi-slot-login="default"]').click();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  const modal2 = env.doc.body.querySelector("[data-pi-pty-modal]");
  assert.ok(modal2);
  modal2.querySelector("[data-pi-modal-cancel]").click();
  await new Promise(r => setImmediate(r));
  assert.equal(cancelCalls, 1);
  assert.equal(env.doc.body.querySelector("[data-pi-pty-modal]"), null);

  // 7. Hold-confirm Remove slot invalidates choices and removes only the slot.
  triggerHold(pirpcGrp.querySelector('[data-slot-remove="new-pi-1"]'));
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(invalidated, 5, "slot remove must invalidate choices");
  assert.equal(statusPayload.slots["pi-rpc"].some(s => s.id === "new-pi-1"), false);

  controller.destroy();
});

test("legacy Pi runtime progress fixture renders without download copy for older daemon responses", async () => {
  const statusPayload = {
    loopback_peer: true,
    openrouter: { configured: false },
    openai: null,
    openai_ready: false,
    sign_in: { state: "idle" },
    consent_prompt: 0,
    local_keys: [],
    pi_runtime: {
      installed: false, version: "1.5.2", installing: true,
      progress: { phase: "download", downloaded: 10485760, total: 41943040 }, error: ""
    },
    pi_login: { state: "idle" },
    slots: { "pi-rpc": [{ id: "default", label: "Default", active: true }] },
    harness_auth: [],
    voice_keys: {}
  };
  const env = makeAccountEnv({
    fakeTimers: true,
    onFetch: async (url) => {
      if (url === "/api/account/status") {
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload)) };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });
  const controller = env.win.WsSettingsAccount.create({
    el: env.el,
    button: env.button,
    append: env.append,
    svgIcon: env.svgIcon,
    request: async () => ({ entries: [] }),
    showTiers: () => {},
    onChange: () => {},
    endpointSpec: { label: "l", description: "d" }
  });
  env.doc.body.append(controller.panel);
  await controller.refreshStatus();

  const row = controller.panel.querySelector('[data-account-row="pi-runtime"]');
  assert.ok(row, "expected legacy installing runtime block");
  const progBar = row.querySelector(".acc-pi-prog-bar");
  assert.ok(progBar, "expected legacy progress bar for older daemon responses");
  assert.equal(progBar.style._props["--p"], "0.2500");
  assert.match(row.querySelector(".acc-pi-prog-bytes").textContent, /10\.0 \/ 40\.0 MB/);
  assert.match(row.textContent, /Preparing runtime/);
  assert.doesNotMatch(row.textContent, /install|download|uninstall|remove/i);
  controller.destroy();
});

test("Managed Pi (pi-rpc) handles immediate terminal login/start responses without ws_path and preserves Escape inside active xterm PTY", async () => {
  let startResponse = null;
  let pendingStart = null;
  let statusPayload = {
    loopback_peer: true,
    openrouter: { configured: false },
    openai: null,
    openai_ready: false,
    sign_in: { state: "idle" },
    consent_prompt: 0,
    local_keys: [],
    pi_runtime: { installed: true, version: "1.5.2", installing: false, error: "" },
    pi_login: { state: "idle" },
    slots: {
      "pi-rpc": [{ id: "default", label: "Default", active: true, config_dir: "/home/u/.pi/agent" }]
    },
    harness_auth: [],
    voice_keys: {}
  };

  let cancelCalls = 0;
  let invalidated = 0;
  const env = makeAccountEnv({
    fakeTimers: true,
    onFetch: async (url, _opts, body) => {
      if (url === "/api/account/status") {
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload)) };
      }
      if (url === "/api/account/pi/login/start") {
        if (pendingStart) {
          const res = await pendingStart;
          return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(res)) };
        }
        statusPayload.pi_login = JSON.parse(JSON.stringify(startResponse));
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(startResponse)) };
      }
      if (url === "/api/account/pi/login/cancel") {
        cancelCalls++;
        statusPayload.pi_login = { state: "cancelled", attempt: body.attempt || "att-esc" };
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload.pi_login)) };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });

  env.doc.documentElement.setAttribute("data-term", "xterm-abc123.js");
  env.win.WsSettingsCombobox = { invalidateChoices() { invalidated++; } };

  const wsInstances = [];
  env.win.WebSocket = class FakeWS {
    constructor(url) {
      this.url = url;
      this.readyState = 1;
      this.sent = [];
      this.closed = false;
      wsInstances.push(this);
    }
    send(msg) { this.sent.push(JSON.parse(msg)); }
    close() { this.closed = true; this.readyState = 3; }
  };
  env.win.Terminal = class FakeTerminal {
    constructor() { this.rows = 24; this.cols = 80; }
    loadAddon() {}
    open(host) {
      this.host = host;
      this.textarea = env.doc.createElement("textarea");
      host.append(this.textarea);
    }
    focus() { if (this.textarea) this.textarea.focus(); }
    onData() {}
    write() {}
    writeln() {}
    dispose() {}
  };
  env.win.FitAddon = { FitAddon: class { fit() {} } };

  const controller = env.win.WsSettingsAccount.create({
    el: env.el,
    button: env.button,
    append: env.append,
    svgIcon: env.svgIcon,
    request: async () => ({ entries: [] }),
    showTiers: () => {},
    onChange: () => {},
    endpointSpec: { label: "l", description: "d" }
  });
  env.doc.body.append(controller.panel);
  await controller.refreshStatus();

  const pirpcGrp = controller.panel.querySelector('[data-account-group="pirpc"]');

  // 1. Immediate failed exit (200 with state=failed and no ws_path) must NOT open modal or WebSocket.
  startResponse = { state: "failed", attempt: "att-fast-fail", slot_id: "new-1", reason: "auth_not_ready" };
  pirpcGrp.querySelector('[data-pi-slot-login="default"]').click();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(env.doc.body.querySelector("[data-pi-pty-modal]"), null, "immediate failed start must not open PTY modal");
  assert.equal(wsInstances.length, 0, "immediate failed start must not construct WebSocket");
  assert.equal(invalidated, 0);
  const slotNotice = pirpcGrp.querySelector('[data-account-row="slots-pi-rpc"] .acc-prov-notice');
  assert.ok(slotNotice && !slotNotice.hidden && slotNotice.textContent.trim().length > 0, "immediate failed start must surface slotError");

  // 2. Immediate succeeded exit (no ws_path) must NOT open modal and MUST invalidate choices.
  startResponse = { state: "succeeded", attempt: "att-fast-ok", slot_id: "default", existing: true, auth_ready: true };
  pirpcGrp.querySelector('[data-pi-slot-login="default"]').click();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(env.doc.body.querySelector("[data-pi-pty-modal]"), null, "immediate succeeded start must not open PTY modal");
  assert.equal(wsInstances.length, 0);
  assert.equal(invalidated, 1, "immediate succeeded start must invalidate choices");

  // 2b. SSE refreshStatus updating pi_login BEFORE /login/start resolves (so trailing refreshStatus sees no diff)
  //     must still render: closing the add-account drawer, re-enabling buttons, and showing slotError.
  pirpcGrp.querySelector("[data-pi-add-account]").click();
  await new Promise(r => setImmediate(r));
  const drawerEl = env.doc.body.querySelector("[data-pi-picker]");
  assert.ok(drawerEl, "expected add-account picker open");
  let resolveStart = null;
  pendingStart = new Promise(r => { resolveStart = r; });
  drawerEl.querySelector("[data-pi-picker-fallback]").click();
  await new Promise(r => setImmediate(r));
  assert.equal(pirpcGrp.querySelector("[data-pi-add-account]").disabled, true, "buttons disabled while slotBusy");

  const sseOutcome = { state: "failed", attempt: "att-sse-first", slot_id: "new-2", reason: "auth_not_ready" };
  statusPayload.pi_login = JSON.parse(JSON.stringify(sseOutcome));
  await controller.refreshStatus(); // simulates SSE ws-account-changed arriving before POST /login/start resolves

  resolveStart(sseOutcome);
  pendingStart = null;
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(env.doc.body.querySelector("[data-pi-picker]"), null, "picker must close when the terminal fallback launches");
  assert.equal(pirpcGrp.querySelector("[data-pi-add-account]").disabled, false, "add button must re-enable after slotBusy clears");
  assert.equal(pirpcGrp.querySelector('[data-pi-slot-login="default"]').disabled, false, "slot login button must re-enable");
  const sseNotice = pirpcGrp.querySelector('[data-account-row="slots-pi-rpc"] .acc-prov-notice');
  assert.ok(sseNotice && !sseNotice.hidden && sseNotice.textContent.trim().length > 0, "slotError must render even when trailing refreshStatus sees no diff");
  assert.equal(env.doc.body.querySelector("[data-pi-pty-modal]"), null);
  assert.equal(wsInstances.length, 0);

  // 3. Active PTY modal: Escape inside termHost is NOT intercepted while running; Escape outside closes modal.
  startResponse = {
    state: "running", attempt: "att-esc", slot_id: "default", existing: true,
    ws_path: "/api/account/pi/login/ws?attempt=att-esc"
  };
  pirpcGrp.querySelector('[data-pi-slot-login="default"]').click();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  const modalEl = env.doc.body.querySelector("[data-pi-pty-modal]");
  assert.ok(modalEl, "running start with ws_path opens PTY modal");
  assert.equal(wsInstances.length, 1);

  const termHost = modalEl.querySelector(".acc-pty-term");
  const termTextarea = termHost.querySelector("textarea");
  assert.ok(termTextarea, "fake terminal mounted textarea inside termHost");
  termTextarea.focus();

  // Escape targeting xterm textarea while running -> must pass through (no preventDefault, no cancel).
  let prevented = false;
  let stopped = false;
  env.doc.dispatchEvent({
    type: "keydown",
    key: "Escape",
    target: termTextarea,
    preventDefault() { prevented = true; },
    stopPropagation() { stopped = true; }
  });
  assert.equal(prevented, false, "Escape inside active xterm must not call preventDefault");
  assert.equal(stopped, false, "Escape inside active xterm must not call stopPropagation");
  assert.equal(cancelCalls, 0, "Escape inside active xterm must not cancel login");
  assert.ok(env.doc.body.querySelector("[data-pi-pty-modal]"), "modal stays open after in-xterm Escape");

  // Escape when activeElement is inside termHost even if target is document.body -> also passes through while running.
  env.doc.dispatchEvent({
    type: "keydown",
    key: "Escape",
    target: env.doc.body,
    preventDefault() { prevented = true; },
    stopPropagation() { stopped = true; }
  });
  assert.equal(prevented, false, "Escape with activeElement inside active xterm must not be intercepted");
  assert.equal(cancelCalls, 0);

  // Move focus outside termHost -> Escape cancels and closes modal.
  const cancelBtn = modalEl.querySelector("[data-pi-modal-cancel]");
  cancelBtn.focus();
  env.doc.dispatchEvent({
    type: "keydown",
    key: "Escape",
    target: cancelBtn,
    preventDefault() { prevented = true; },
    stopPropagation() { stopped = true; }
  });
  await new Promise(r => setImmediate(r));
  assert.equal(prevented, true, "Escape outside xterm must be intercepted to close modal");
  assert.equal(stopped, true);
  assert.equal(cancelCalls, 1);
  assert.equal(env.doc.body.querySelector("[data-pi-pty-modal]"), null, "Escape outside xterm closes modal");

  // 4. After PTY WS exit frame, Escape closes modal even while focus stays inside termHost.
  startResponse = {
    state: "running", attempt: "att-exit-esc", slot_id: "default", existing: true,
    ws_path: "/api/account/pi/login/ws?attempt=att-exit-esc"
  };
  pirpcGrp.querySelector('[data-pi-slot-login="default"]').click();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  const modalAfterExit = env.doc.body.querySelector("[data-pi-pty-modal]");
  assert.ok(modalAfterExit, "second PTY modal opened");
  const ta2 = modalAfterExit.querySelector(".acc-pty-term textarea");
  ta2.focus();
  wsInstances.at(-1).onmessage({ data: JSON.stringify({ t: "exit", code: 1 }) });

  let exitPrev = false;
  let exitStop = false;
  env.doc.dispatchEvent({
    type: "keydown",
    key: "Escape",
    target: ta2,
    preventDefault() { exitPrev = true; },
    stopPropagation() { exitStop = true; }
  });
  await new Promise(r => setImmediate(r));
  assert.equal(exitPrev, true, "Escape after PTY exit must intercept even when focus is inside termHost");
  assert.equal(exitStop, true);
  assert.equal(env.doc.body.querySelector("[data-pi-pty-modal]"), null, "Escape after PTY exit must close modal");

  controller.destroy();
});

async function mountAgyAccount(statusPayload, onFetch) {
  const env = makeAccountEnv({
    onFetch: async (url, opts, body) => {
      if (url === "/api/account/status") return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload)) };
      const custom = onFetch && await onFetch(url, opts, body);
      return custom || { ok: true, status: 200, json: async () => ({}) };
    }
  });
  const controller = env.win.WsSettingsAccount.create({
    el: env.el,
    button: env.button,
    append: env.append,
    svgIcon: env.svgIcon,
    request: async () => ({ entries: [{ key: "agent.werk_endpoints", value: "{}" }] }),
    showTiers: () => {},
    onChange: () => {},
    endpointSpec: { label: "js.settings.key.agent.werk_endpoints.label", description: "js.settings.key.agent.werk_endpoints.description" },
    openVoice: () => {},
    isVoiceOpenRouterShared: () => false
  });
  env.doc.body.append(controller.panel);
  await controller.refreshStatus();
  return { env, controller };
}

const agyDefaultSlot = { id: "default", label: "Default", kind: "default", implicit: true, active: true, config_dir: "/home/u/.gemini" };
const agyWorkSlot = { id: "work", label: "work@example.com", kind: "managed", managed: true, active: false, config_dir: "/slots/agy/work" };

test("Settings merges Antigravity default Keychain status and multi-account slots into one card", async () => {
  const statusPayload = {
    loopback_peer: true,
    openrouter: { configured: false },
    sign_in: { state: "idle" },
    local_keys: [],
    slots: { agy: [agyDefaultSlot] },
    slot_login_modes: { agy: ["browser"] },
    harness_auth: [{ harness: "agy", label: "Antigravity", available: true, probed: true, auth_required: false }]
  };
  const { env, controller } = await mountAgyAccount(statusPayload);

  // 0 managed slots: one merged card with default auth status, Re-verify and the add-account action.
  const cards = controller.panel.querySelectorAll('[data-account-row="slots-agy"]');
  assert.equal(cards.length, 1, "one merged Antigravity card");
  assert.equal(controller.panel.querySelectorAll('[data-account-row="harness-auth-agy"]').length, 0, "no standalone single-account card once slots exist");
  const card = cards[0];
  assert.match(card.textContent, /Antigravity/);
  assert.match(card.textContent, /Signed in/);
  const labels = card.querySelectorAll("button").map(b => b.textContent);
  const addNew = card.querySelector('.acc-add-footer [data-slot-add-new="agy"]');
  assert.ok(addNew, "add-account action lives in the footer: " + labels.join("|"));
  assert.equal(addNew.textContent, "+ Add new account");
  assert.equal(card.querySelector(".acc-prov-act button"), null, "header carries no login actions");
  assert.ok(labels.includes("Re-verify"), "default Keychain re-verify present");
  assert.ok(!labels.includes("Add existing folder"), "agy slots are created by sign-in only");
  assert.ok(!labels.includes("Device login"));
  const defaultRow = card.querySelector('[data-slot-id="default"]');
  assert.ok(defaultRow, "default slot row present");
  assert.equal(defaultRow.dataset.harnessAuth, "agy", "default row owns the auth status when default is active");
  assert.equal(defaultRow.querySelector('[data-slot-refresh="default"]').disabled, false, "agy Default refresh enabled while Default is active");

  const reverify = card.querySelectorAll("button").find(b => b.textContent === "Re-verify");
  reverify.click();
  await new Promise(r => setImmediate(r));
  const call = env.fetchCalls.find(c => c.url === "/api/account/harness-auth/reverify");
  assert.ok(call, "Re-verify posts the default harness-auth reverify");
  assert.deepEqual(call.body, { harness: "agy" });
  controller.destroy();
});

test("Settings shows Antigravity auth status and Re-verify on the active named slot row, not the default row", async () => {
  const statusPayload = {
    loopback_peer: true, openrouter: { configured: false }, sign_in: { state: "idle" }, local_keys: [],
    slots: { agy: [{ ...agyDefaultSlot, active: false }, { ...agyWorkSlot, active: true }] },
    slot_login_modes: { agy: ["browser"] },
    harness_auth: [{ harness: "agy", label: "Antigravity", slot_id: "work", available: true, probed: true, auth_required: true }]
  };
  const { controller } = await mountAgyAccount(statusPayload);
  try {
    const card = controller.panel.querySelector('[data-account-row="slots-agy"]');
    assert.ok(card, "merged Antigravity card");
    const rows = card.querySelectorAll("[data-slot-id]");
    assert.deepEqual(rows.map(r => r.dataset.slotId), ["default", "work"]);
    const btnLabels = row => row.querySelectorAll(".acc-row-act button").map(b => b.textContent);
    assert.equal(rows[0].dataset.harnessAuth, undefined, "default row must not carry the active slot's auth state");
    assert.ok(!btnLabels(rows[0]).includes("Re-verify"), "default row has no Re-verify while a named slot is active");
    assert.ok(!btnLabels(rows[0]).includes("Sign in again"), "default row offers no Keychain sign-in while a named slot is active");
    const blockedRefresh = rows[0].querySelector('[data-slot-refresh="default"]');
    const blockedTip = readLocale("en")["js.settings.account.agy_default_refresh_blocked"];
    assert.equal(blockedRefresh.disabled, true, "agy Default refresh disabled while a named slot is active");
    assert.equal(blockedRefresh.title, blockedTip);
    assert.equal(blockedRefresh.closest(".acc-act-primary").title, blockedTip, "tooltip also on the column (disabled buttons ignore pointer events)");
    assert.equal(rows[1].dataset.harnessAuth, "agy", "active named slot row owns the auth state");
    assert.ok(btnLabels(rows[1]).includes("Re-verify"), "Re-verify renders on the active named slot row");
    assert.ok(!btnLabels(rows[1]).includes("Sign in again"), "a named slot is never offered the default Keychain sign-in");
    assert.ok(!card.querySelectorAll("button").some(b => b.textContent === "Sign in again"), "no default Keychain sign-in anywhere on the card");
  } finally {
    controller.destroy();
  }
});

test("Settings agy sign-in drawer uses the authorization-code label, hides absent agy, and lists managed slots with rename/remove", async () => {
  // agy implicit-only without any detected auth stays hidden.
  const hidden = await mountAgyAccount({
    loopback_peer: true, openrouter: { configured: false }, sign_in: { state: "idle" }, local_keys: [],
    slots: { agy: [agyDefaultSlot] }, slot_login_modes: { agy: ["browser"] }, harness_auth: []
  });
  assert.equal(hidden.controller.panel.querySelectorAll('[data-account-row="slots-agy"]').length, 0, "agy card hidden when CLI auth is not detected");
  hidden.controller.destroy();

  const statusPayload = {
    loopback_peer: true, openrouter: { configured: false }, sign_in: { state: "idle" }, local_keys: [],
    slots: { agy: [agyDefaultSlot, agyWorkSlot] },
    slot_login_modes: { agy: ["browser"] },
    harness_auth: [{ harness: "agy", label: "Antigravity", available: true, probed: false, auth_required: false }]
  };
  let signIn = { state: "idle" };
  const { env, controller } = await mountAgyAccount(statusPayload, async (url, _o, body) => {
    if (url === "/api/account/slots/sign-in/start") {
      signIn = { state: "waiting", harness: "agy", mode: "browser", attempt: "att-1", authorize_url: "https://accounts.google.com/o/oauth2/auth?client_id=x", stdin_ready: true };
      return { ok: true, status: 202, json: async () => signIn };
    }
    if (url === "/api/account/slots/sign-in/complete") {
      signIn = { state: "succeeded", harness: "agy", attempt: body.attempt };
      return { ok: true, status: 202, json: async () => signIn };
    }
    if (url === "/api/account/slots/sign-in/status") return { ok: true, status: 200, json: async () => signIn };
    return null;
  });

  try {
    const card = () => controller.panel.querySelector('[data-account-row="slots-agy"]');
    assert.ok(card());
    const rows = card().querySelectorAll("[data-slot-id]");
    assert.deepEqual(rows.map(r => r.dataset.slotId), ["default", "work"]);
    assert.ok(!rows[0].querySelectorAll(".acc-row-act button").some(b => b.textContent === "Rename" || /^Remove/.test(b.textContent)), "default slot is not renameable/removable");
    assert.ok(rows[0].querySelectorAll(".acc-row-act button").some(b => b.textContent === "Re-verify"), "default slot row carries the Keychain re-verify");
    assert.ok(rows[1].querySelectorAll(".acc-row-act button").some(b => b.textContent === "Rename"));

    card().querySelector('[data-slot-add-new="agy"]').click();
    await new Promise(r => setImmediate(r));
    const start = env.fetchCalls.find(c => c.url === "/api/account/slots/sign-in/start");
    assert.ok(start, "start call missing; calls=" + JSON.stringify(env.fetchCalls.map(c => c.url)) + " disabled=" + card().querySelectorAll("button").map(b => b.textContent + ":" + b.disabled).join(","));
    assert.deepEqual(start.body, { harness: "agy", mode: "browser" });

    const paste = card().querySelector("[data-slot-paste]");
    assert.ok(paste, "paste input shown while the agy sign-in waits for the code");
    assert.equal(paste.placeholder, "Paste authorization code or full callback URL");
    const drawerText = card().textContent;
    assert.match(drawerText, /Authorization code or full callback URL/);
    assert.doesNotMatch(drawerText, /127\.0\.0\.1/, "agy help must not mention the loopback callback");

    paste.value = "4/0AeaYSHsecret";
    paste.closest("form").dispatchEvent({ type: "submit" });
    await new Promise(r => setImmediate(r));
    const complete = env.fetchCalls.find(c => c.url === "/api/account/slots/sign-in/complete");
    assert.deepEqual(complete.body, { attempt: "att-1", input: "4/0AeaYSHsecret" });
    assert.equal(paste.value, "", "pasted code is cleared from the input after submit");
  } finally {
    controller.destroy();
  }
});

test("agy slot i18n keys exist with parity in all eleven locales", () => {
  const keys = [
    "js.settings.account.agy_slots_description",
    "js.settings.account.agy_slot_paste_label",
    "js.settings.account.agy_slot_paste_placeholder",
    "js.settings.account.agy_slot_paste_help"
  ];
  const en = readLocale("en");
  for (const name of ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"]) {
    const table = readLocale(name);
    for (const key of keys) {
      assert.ok(typeof table[key] === "string" && table[key].trim(), name + " missing " + key);
      assert.equal((table[key].match(/\{\d+\}/g) || []).length, (en[key].match(/\{\d+\}/g) || []).length, name + " placeholder parity " + key);
    }
  }
  assert.ok(readAsset("dashboard-settings-account-harness-render.js").length < 40960);
  assert.ok(readAsset("dashboard-settings-account-harness.js").length < 40960);
});

test("Managed harness slot re-auth: Refresh login visibility, single/multi-mode dispatch, localStorage memory, active drawer/guards, errorText, and 11-locale parity", async () => {
  const newKeys = [
    "js.settings.account.slot_refresh_login",
    "js.settings.account.slot_reauth_picker_title",
    "js.settings.account.slot_reauth_picker_help",
    "js.settings.account.slot_reauth_in_progress",
    "js.settings.account.slot_reauth_started",
    "js.settings.account.slot_reauth_running_note",
    "js.settings.account.slot_reauth_succeeded",
    "js.settings.account.slot_unmanaged_unsupported",
    "js.settings.account.slot_sign_in_in_progress"
  ];
  const en = readLocale("en");
  for (const name of ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"]) {
    const table = readLocale(name);
    for (const key of newKeys) {
      assert.ok(typeof table[key] === "string" && table[key].trim(), name + " missing " + key);
      assert.equal((table[key].match(/\{\d+\}/g) || []).length, (en[key].match(/\{\d+\}/g) || []).length, name + " placeholder parity " + key);
    }
  }

  let statusPayload = {
    loopback_peer: true,
    openrouter: { configured: false },
    openai: null,
    openai_ready: false,
    sign_in: { state: "idle" },
    consent_prompt: 0,
    local_keys: [],
    slots: {
      claude: [
        { id: "default", label: "Default", kind: "default", active: true, config_dir: "/home/u/.claude" },
        { id: "work-c", label: "Claude Work", kind: "managed", managed: true, active: false, config_dir: "/slots/claude/work-c" },
        { id: "custom-c", label: "Custom Claude", kind: "custom", managed: false, active: false, config_dir: "/custom/claude" }
      ],
      codex: [
        { id: "default", label: "Default", kind: "default", active: true, config_dir: "/home/u/.codex" },
        { id: "work-x", label: "Codex Work", kind: "managed", managed: true, active: false, config_dir: "/slots/codex/work-x" }
      ],
      agy: [
        { id: "default", label: "Default", kind: "default", active: true, config_dir: "/home/u/.gemini" },
        { id: "work-a", label: "Agy Work", kind: "managed", managed: true, active: false, config_dir: "/slots/agy/work-a" }
      ]
    },
    slot_login_modes: {
      claude: ["browser"],
      codex: ["browser", "device_auth"],
      agy: ["browser"]
    },
    slot_sign_in: { state: "idle" },
    harness_auth: [{ harness: "agy", label: "Antigravity", available: true, probed: true, auth_required: false }],
    voice_keys: {}
  };

  let nextStartOverride = null;
  let nextCompleteOverride = null;
  const env = makeAccountEnv({
    fakeTimers: true,
    onFetch: async (url, _opts, body) => {
      if (url === "/api/account/status") {
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload)) };
      }
      if (url === "/api/account/slots/sign-in/start") {
        if (nextStartOverride) {
          const fn = nextStartOverride;
          nextStartOverride = null;
          return fn(body);
        }
        statusPayload.slot_sign_in = {
          reauth: !!body.reauth,
          state: "waiting",
          attempt: "att-" + body.harness + "-" + body.mode,
          harness: body.harness,
          slot_id: body.slot_id,
          label: statusPayload.slots[body.harness].find(s => s.id === body.slot_id)?.label || body.slot_id,
          mode: body.mode,
          authorize_url: body.mode === "browser" ? "https://auth.example/authorize" : undefined,
          verify_url: body.mode === "device_auth" ? "https://auth.example/device" : undefined,
          user_code: body.mode === "device_auth" ? "ABCD-1234" : undefined,
          callback_ready: body.mode === "browser",
          stdin_ready: body.harness === "agy"
        };
        return { ok: true, status: 202, json: async () => JSON.parse(JSON.stringify(statusPayload.slot_sign_in)) };
      }
      if (url === "/api/account/slots/sign-in/complete") {
        if (nextCompleteOverride) {
          const fn = nextCompleteOverride;
          nextCompleteOverride = null;
          return fn(body);
        }
        statusPayload.slot_sign_in = Object.assign({}, statusPayload.slot_sign_in, { state: "succeeded" });
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload.slot_sign_in)) };
      }
      if (url === "/api/account/slots/sign-in/status") {
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload.slot_sign_in)) };
      }
      if (url === "/api/account/slots/sign-in/cancel") {
        statusPayload.slot_sign_in = { state: "cancelled", harness: statusPayload.slot_sign_in.harness, reauth: statusPayload.slot_sign_in.reauth };
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload.slot_sign_in)) };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });

  // errorText mappings
  const h = env.win.WsSettingsAccountShared.createHelpers({
    el: env.el, button: env.button, append: env.append, svgIcon: env.svgIcon, t: env.win.wsT
  });
  assert.equal(h.errorText("unmanaged_slot_unsupported"), en["js.settings.account.slot_unmanaged_unsupported"]);
  assert.equal(h.errorText("sign_in_in_progress"), en["js.settings.account.slot_sign_in_in_progress"]);

  const controller = env.win.WsSettingsAccount.create({
    el: env.el,
    button: env.button,
    append: env.append,
    svgIcon: env.svgIcon,
    request: async () => ({ entries: [{ key: "agent.werk_endpoints", value: "{}" }] }),
    showTiers: () => {},
    onChange: () => {},
    endpointSpec: { label: "l", description: "d" }
  });
  env.doc.body.append(controller.panel);
  await controller.refreshStatus();

  const card = name => controller.panel.querySelector('[data-account-row="slots-' + name + '"]');

  // 1. Visibility: present on managed non-default slots, absent on default and custom unmanaged slots
  for (const [harness, id] of [["claude", "work-c"], ["codex", "work-x"], ["agy", "work-a"]]) {
    const btn = card(harness).querySelector('[data-slot-refresh="' + id + '"]');
    assert.ok(btn, "Refresh login button must appear on managed " + harness + " slot");
    assert.equal(btn.textContent, "Refresh login");
    assert.equal(btn.disabled, false);
    const defBtn = card(harness).querySelector('[data-slot-id="default"] [data-slot-refresh="default"]');
    assert.ok(defBtn, "Default row offers Refresh login on " + harness);
    assert.equal(defBtn.disabled, false);
  }
  assert.equal(card("claude").querySelector('[data-slot-id="custom-c"] [data-slot-refresh]'), null, "absent on custom unmanaged slot");

  // Disabled when !loopback_peer
  statusPayload.loopback_peer = false;
  await controller.refreshStatus();
  assert.equal(card("claude").querySelector('[data-slot-refresh="work-c"]').disabled, true, "disabled when not loopback_peer");
  statusPayload.loopback_peer = true;
  await controller.refreshStatus();

  // 2. Single-mode claude direct click: cancels open rename editor on that slot and starts reauth
  card("claude").querySelector('[data-slot-rename="work-c"]').click();
  assert.ok(card("claude").querySelector("[data-slot-rename-input]"), "rename editor opened");
  card("claude").querySelector('[data-slot-refresh="work-c"]').click();
  await new Promise(r => setImmediate(r));
  const claudeStart = env.fetchCalls.filter(c => c.url === "/api/account/slots/sign-in/start").at(-1);
  assert.deepEqual(claudeStart.body, { harness: "claude", slot_id: "work-c", mode: "browser", reauth: true });
  assert.equal(card("claude").querySelector("[data-slot-rename-input]"), null, "open rename editor closed when reauth started");

  // 4. Active reauth drawer copy, running-session note, busy pill, and disabled Rename/Remove
  const drawer = card("claude").querySelector('.account-signin-drawer[data-sign-in-drawer="work-c"]');
  assert.ok(drawer, "reauth drawer visible");
  assert.match(drawer.querySelector(".acc-dr-head").textContent, /Refreshing login…/);
  assert.equal(drawer.parentNode.children.indexOf(drawer) - 1, drawer.parentNode.children.indexOf(card("claude").querySelector('[data-slot-id="work-c"]')), "drawer mounts right after its row");
  assert.match(drawer.textContent, /Finish signing in to refresh credentials for Claude Work\./);
  assert.match(drawer.textContent, /Already-running sessions stay active/);
  assert.equal(card("claude").querySelector('[data-slot-rename="work-c"]').disabled, true, "Rename disabled during active reauth");
  assert.equal(card("claude").querySelector('[data-slot-remove="work-c"]').disabled, true, "Remove disabled during active reauth");
  // Other harness refresh buttons also disabled while anySignActive
  assert.equal(card("codex").querySelector('[data-slot-refresh="work-x"]').disabled, true, "other refresh disabled during active sign-in");

  // Complete directly via callback form -> triggers refreshStatus and renders ok notice
  const paste = card("claude").querySelector("[data-slot-paste]");
  paste.value = "http://127.0.0.1:9999/cb?code=ok";
  paste.closest("form").dispatchEvent({ type: "submit" });
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  const okNotice = card("claude").querySelector(".acc-prov-notice .account-message.ok");
  assert.ok(okNotice, "ok notice shown on reauth success");
  assert.match(okNotice.textContent, /Login refreshed for Claude Work\./);
  assert.equal(card("claude").querySelector('[data-slot-rename="work-c"]').disabled, false, "Rename re-enabled after completion");
  assert.equal(card("claude").querySelector('[data-slot-remove="work-c"]').disabled, false, "Remove re-enabled after completion");

  // Single-mode agy direct click + polling completion
  statusPayload.slot_sign_in = { state: "idle" };
  await controller.refreshStatus();
  card("agy").querySelector('[data-slot-refresh="work-a"]').click();
  await new Promise(r => setImmediate(r));
  const agyStart = env.fetchCalls.filter(c => c.url === "/api/account/slots/sign-in/start").at(-1);
  assert.deepEqual(agyStart.body, { harness: "agy", slot_id: "work-a", mode: "browser", reauth: true });
  statusPayload.slot_sign_in = Object.assign({}, statusPayload.slot_sign_in, { state: "succeeded" });
  const pollTimer = env.timers.filter(t => !t.cleared && t.ms === 900).at(-1);
  assert.ok(pollTimer, "slot poll scheduled");
  await pollTimer.fn();
  await new Promise(r => setImmediate(r));
  assert.match(card("agy").querySelector(".acc-prov-notice .account-message.ok").textContent, /Login refreshed for Agy Work\./);

  // 3. Multi-mode codex picker: default preferred=browser, Escape/Cancel/closeEditors/addForm/slot removal dismissal, localStorage memory
  statusPayload.slot_sign_in = { state: "idle" };
  await controller.refreshStatus();
  card("codex").querySelector('[data-slot-refresh="work-x"]').click();
  let picker = card("codex").querySelector('[data-slot-reauth-picker="work-x"]');
  assert.ok(picker, "codex opens inline reauth mode picker");
  assert.match(picker.textContent, /Refresh login for Codex Work/);
  assert.match(picker.textContent, /Choose how to re-authenticate/);
  const brBtn = picker.querySelector('[data-reauth-mode="browser"]');
  const dvBtn = picker.querySelector('[data-reauth-mode="device_auth"]');
  assert.equal(brBtn.dataset.preferred, "1");
  assert.equal(brBtn.classList.contains("solid"), true);
  assert.equal(dvBtn.dataset.preferred, undefined);
  assert.equal(dvBtn.classList.contains("pri"), true);

  // Escape inside picker dismisses and restores focus to Refresh login button
  picker.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(card("codex").querySelector("[data-slot-reauth-picker]"), null, "Escape closes picker");
  assert.equal(env.doc.activeElement, card("codex").querySelector('[data-slot-refresh="work-x"]'), "Escape restores focus");

  // Reopen and dismiss via Cancel
  card("codex").querySelector('[data-slot-refresh="work-x"]').click();
  picker = card("codex").querySelector('[data-slot-reauth-picker="work-x"]');
  picker.querySelectorAll("button").find(b => b.textContent === "Cancel").click();
  assert.equal(card("codex").querySelector("[data-slot-reauth-picker]"), null, "Cancel closes picker");
  assert.equal(env.doc.activeElement, card("codex").querySelector('[data-slot-refresh="work-x"]'), "Cancel restores focus");

  // Reopen and dismiss via closeEditors()
  card("codex").querySelector('[data-slot-refresh="work-x"]').click();
  assert.ok(card("codex").querySelector("[data-slot-reauth-picker]"));
  controller.closeEditors();
  assert.equal(card("codex").querySelector("[data-slot-reauth-picker]"), null, "closeEditors closes picker");

  // Reopen and dismiss via opening slotAddForm
  card("codex").querySelector('[data-slot-refresh="work-x"]').click();
  assert.ok(card("codex").querySelector("[data-slot-reauth-picker]"));
  card("codex").querySelector('.acc-add-footer [data-slot-add-existing="codex"]').click();
  assert.equal(card("codex").querySelector("[data-slot-reauth-picker]"), null, "opening Add existing folder closes picker");
  controller.closeEditors();

  // Select device_auth -> persists in localStorage, cancels rename, starts reauth
  card("codex").querySelector('[data-slot-rename="work-x"]').click();
  card("codex").querySelector('[data-slot-refresh="work-x"]').click();
  picker = card("codex").querySelector('[data-slot-reauth-picker="work-x"]');
  picker.querySelector('[data-reauth-mode="device_auth"]').click();
  await new Promise(r => setImmediate(r));
  assert.equal(env.localStorage.getItem("ws.account.codexReauthMode"), "device_auth");
  assert.equal(card("codex").querySelector("[data-slot-reauth-picker]"), null);
  assert.equal(card("codex").querySelector("[data-slot-rename-input]"), null, "choosing mode closes open rename");
  const codexStart = env.fetchCalls.filter(c => c.url === "/api/account/slots/sign-in/start").at(-1);
  assert.deepEqual(codexStart.body, { harness: "codex", slot_id: "work-x", mode: "device_auth", reauth: true });
  assert.match(card("codex").querySelector(".account-signin-drawer").textContent, /ABCD-1234/);

  // Cancel active codex reauth
  card("codex").querySelector('[data-sign-in-drawer="work-x"] [data-sign-in-cancel]').click();
  await new Promise(r => setImmediate(r));
  assert.match(card("codex").querySelector(".acc-prov-notice").textContent, /Sign-in cancelled\./);

  // Reopen codex picker -> device_auth is now preferred from localStorage
  statusPayload.slot_sign_in = { state: "idle" };
  await controller.refreshStatus();
  card("codex").querySelector('[data-slot-refresh="work-x"]').click();
  picker = card("codex").querySelector('[data-slot-reauth-picker="work-x"]');
  assert.equal(picker.querySelector('[data-reauth-mode="device_auth"]').dataset.preferred, "1");
  assert.equal(picker.querySelector('[data-reauth-mode="device_auth"]').classList.contains("solid"), true);
  assert.equal(picker.querySelector('[data-reauth-mode="browser"]').dataset.preferred, undefined);

  // Slot becoming unmanaged on re-render dismisses picker
  statusPayload.slots.codex[1].managed = false;
  await controller.refreshStatus();
  assert.equal(card("codex").querySelector("[data-slot-reauth-picker]"), null, "unmanaged transition dismisses picker");

  // Error surfaced on 400 unmanaged_slot_unsupported
  statusPayload.slots.codex[1].managed = true;
  await controller.refreshStatus();
  nextStartOverride = async () => ({ ok: false, status: 400, json: async () => ({ error: "unmanaged_slot_unsupported" }) });
  card("claude").querySelector('[data-slot-refresh="work-c"]').click();
  await new Promise(r => setImmediate(r));
  assert.match(card("claude").querySelector(".acc-prov-notice .account-message.fail").textContent, /managed account slots/);

  controller.destroy();
});

test("Default login refresh routes through harness-auth on every harness, with footer actions, inline drawers, carrier split, guards and errorText", async () => {
  const en = readLocale("en");
  const keys = [
    "js.settings.account.slot_add_account", "js.settings.account.mode_recent", "js.settings.account.mode_browser_short",
    "js.settings.account.mode_device_short", "js.settings.account.default_reauth_picker_help", "js.settings.account.default_reauth_note",
    "js.settings.account.new_account_picker_title", "js.settings.account.new_account_picker_help", "js.settings.account.new_account_tag",
    "js.settings.account.new_managed_slot_tag", "js.settings.account.drawer_reauth_title", "js.settings.account.drawer_new_title",
    "js.settings.account.agy_default_refresh_blocked", "js.settings.account.harness_auth_slot_active",
    "js.settings.account.harness_auth_unsupported", "js.settings.account.slot_sign_in_browser"
  ];
  for (const name of ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"]) {
    const table = readLocale(name);
    for (const key of keys) {
      assert.ok(typeof table[key] === "string" && table[key].trim(), name + " missing " + key);
      assert.equal((table[key].match(/\{\d+\}/g) || []).length, (en[key].match(/\{\d+\}/g) || []).length, name + " placeholder parity " + key);
    }
  }

  // claude/codex harness_auth entries are default-login carriers (Go sends probed/probing/auth_required/single_slot as false).
  const carrier = harness => ({ harness, label: harness, available: true, probed: false, probing: false, auth_required: false, single_slot: false, sign_in: { state: "idle" } });
  const statusPayload = {
    loopback_peer: true, openrouter: { configured: false }, openai: null, openai_ready: false, sign_in: { state: "idle" },
    consent_prompt: 0, local_keys: [], voice_keys: {},
    slots: {
      claude: [
        { id: "default", label: "Default", kind: "default", active: false, config_dir: "/home/u/.claude" },
        { id: "work-c", label: "Claude Work", kind: "managed", managed: true, active: true, config_dir: "/slots/claude/work-c" },
        { id: "custom-c", label: "Custom Claude", kind: "custom", managed: false, active: false, config_dir: "/custom/claude" }
      ],
      codex: [
        { id: "default", label: "Default", kind: "default", active: true, config_dir: "/home/u/.codex" },
        { id: "work-x", label: "Codex Work", kind: "managed", managed: true, active: false, config_dir: "/slots/codex/work-x" }
      ],
      agy: [
        { id: "default", label: "Default", kind: "default", active: false, config_dir: "/home/u/.gemini" },
        { id: "work-a", label: "Agy Work", kind: "managed", managed: true, active: true, config_dir: "/slots/agy/work-a" }
      ]
    },
    slot_login_modes: { claude: ["browser"], codex: ["browser", "device_auth"], agy: ["browser"] },
    slot_sign_in: { state: "idle" },
    harness_auth: [carrier("claude"), carrier("codex"), { harness: "agy", label: "Antigravity", slot_id: "work-a", available: true, probed: true, auth_required: false, sign_in: { state: "idle" } }]
  };
  const authOf = harness => statusPayload.harness_auth.find(i => i.harness === harness);
  let nextAuthStart = null;
  const env = makeAccountEnv({
    fakeTimers: true,
    onFetch: async (url, _opts, body) => {
      const ok = (payload, status = 200) => ({ ok: true, status, json: async () => JSON.parse(JSON.stringify(payload)) });
      if (url === "/api/account/status") return ok(statusPayload);
      if (url === "/api/account/harness-auth/start") {
        if (nextAuthStart) { const fn = nextAuthStart; nextAuthStart = null; return fn(body); }
        const mode = body.mode || "browser";
        const signIn = mode === "device_auth"
          ? { state: "waiting", harness: body.harness, mode, attempt: "ha-" + body.harness, verify_url: "https://auth.example/device", user_code: "WXYZ-9876" }
          : { state: "waiting", harness: body.harness, mode, attempt: "ha-" + body.harness, authorize_url: "https://auth.example/" + body.harness, callback_ready: true };
        authOf(body.harness).sign_in = signIn;
        return ok(signIn, 202);
      }
      if (url === "/api/account/harness-auth/cancel") {
        authOf(body.harness).sign_in = { state: "cancelled", harness: body.harness, attempt: body.attempt };
        return ok(authOf(body.harness).sign_in);
      }
      if (url === "/api/account/slots/sign-in/start") {
        statusPayload.slot_sign_in = { state: "waiting", harness: body.harness, mode: body.mode, attempt: "new-" + body.harness, authorize_url: "https://auth.example/new", callback_ready: true };
        return ok(statusPayload.slot_sign_in, 202);
      }
      if (url === "/api/account/slots/sign-in/cancel") {
        statusPayload.slot_sign_in = { state: "cancelled", harness: statusPayload.slot_sign_in.harness };
        return ok(statusPayload.slot_sign_in);
      }
      return ok({});
    }
  });
  const h = env.win.WsSettingsAccountShared.createHelpers({ el: env.el, button: env.button, append: env.append, svgIcon: env.svgIcon, t: env.win.wsT });
  assert.equal(h.errorText("harness_auth_slot_active"), en["js.settings.account.harness_auth_slot_active"]);
  assert.equal(h.errorText("harness_auth_unsupported"), en["js.settings.account.harness_auth_unsupported"]);

  const controller = env.win.WsSettingsAccount.create({
    el: env.el, button: env.button, append: env.append, svgIcon: env.svgIcon,
    request: async () => ({ entries: [{ key: "agent.werk_endpoints", value: "{}" }] }),
    showTiers: () => {}, onChange: () => {}, endpointSpec: { label: "l", description: "d" }
  });
  env.doc.body.append(controller.panel);
  await controller.refreshStatus();
  const tick = () => new Promise(r => setImmediate(r));
  const card = name => controller.panel.querySelector('[data-account-row="slots-' + name + '"]');
  const row = (harness, id) => card(harness).querySelector('[data-slot-id="' + id + '"]');
  const nextOf = node => node.parentNode.children[node.parentNode.children.indexOf(node) + 1];
  const authStarts = () => env.fetchCalls.filter(c => c.url === "/api/account/harness-auth/start");
  const slotStarts = () => env.fetchCalls.filter(c => c.url === "/api/account/slots/sign-in/start");

  // Layout: header carries no login actions; footer has add-new everywhere and add-existing on claude/codex.
  for (const harness of ["claude", "codex", "agy"]) {
    assert.equal(card(harness).querySelector(".acc-prov-act button"), null, harness + " header has binary actions only");
    const footer = card(harness).querySelector('.acc-add-footer[data-slot-footer="' + harness + '"]');
    assert.ok(footer, harness + " footer");
    assert.equal(footer.querySelector("[data-slot-add-new]").textContent, "+ Add new account");
    assert.equal(!!footer.querySelector("[data-slot-add-existing]"), harness !== "agy", harness + " add-existing visibility");
    assert.ok(row(harness, "default").querySelector('.acc-act-cols .acc-act-primary [data-slot-refresh="default"]'), harness + " default refresh in primary column");
  }
  // Carriers: no standalone card, auth pill, or Re-verify; their Default refresh stays enabled while a managed slot is active.
  for (const harness of ["claude", "codex"]) {
    assert.equal(controller.panel.querySelector('[data-account-row="harness-auth-' + harness + '"]'), null, harness + " has no standalone card");
    assert.equal(card(harness).querySelector("[data-harness-auth]"), null, harness + " rows carry no auth pill");
    assert.ok(!card(harness).querySelectorAll("button").some(b => b.textContent === "Re-verify"), harness + " has no Re-verify");
  }
  assert.equal(row("claude", "default").querySelector('[data-slot-refresh="default"]').disabled, false, "claude default refresh enabled while work-c is active");
  // Custom rows omit refresh but keep rename and the hold-to-confirm remove.
  assert.equal(row("claude", "custom-c").querySelector("[data-slot-refresh]"), null);
  assert.ok(row("claude", "custom-c").querySelector('.acc-act-secondary [data-slot-rename="custom-c"]'));
  const holdRm = row("claude", "custom-c").querySelector('.acc-act-secondary [data-slot-remove="custom-c"]');
  assert.ok(holdRm && holdRm.title.includes(en["js.settings.account.hold_hint"]), "custom remove keeps hold-to-confirm");
  // agy: probed provider keeps pill + Re-verify on the active slot; Default refresh blocked with a tooltip.
  assert.equal(row("agy", "work-a").dataset.harnessAuth, "agy");
  assert.equal(row("agy", "default").querySelector('[data-slot-refresh="default"]').disabled, true);
  assert.equal(row("agy", "default").querySelector(".acc-act-primary").title, en["js.settings.account.agy_default_refresh_blocked"]);

  // !loopback_peer disables refresh and add-new everywhere.
  statusPayload.loopback_peer = false;
  await controller.refreshStatus();
  for (const harness of ["claude", "codex", "agy"]) {
    assert.equal(card(harness).querySelector('[data-slot-refresh="default"]').disabled, true, harness + " default refresh needs loopback");
    assert.equal(card(harness).querySelector("[data-slot-add-new]").disabled, true, harness + " add-new needs loopback");
  }
  statusPayload.loopback_peer = true;
  await controller.refreshStatus();

  // Claude: single mode -> harness-auth/start {harness, mode}; drawer mounts right after the Default row.
  row("claude", "default").querySelector('[data-slot-refresh="default"]').click();
  await tick();
  assert.deepEqual(authStarts().at(-1).body, { harness: "claude", mode: "browser" });
  let drawer = card("claude").querySelector('[data-sign-in-drawer="default"]');
  assert.ok(drawer, "claude default drawer");
  assert.equal(nextOf(row("claude", "default")), drawer, "drawer is the Default row's next sibling");
  assert.ok(row("claude", "default").classList.contains("is-drawer-open"));
  assert.ok(row("claude", "default").querySelector('[data-slot-refresh="default"]').classList.contains("is-selected"));
  assert.match(drawer.querySelector(".acc-dr-head").textContent, /Refreshing login…/);
  assert.match(drawer.textContent, /Refresh login for Default \(Browser\)/);
  assert.match(drawer.textContent, /slot name and location stay unchanged/);
  // Any active sign-in disables every trigger on every card.
  assert.equal(card("codex").querySelector('[data-slot-refresh="work-x"]').disabled, true);
  assert.equal(card("agy").querySelector("[data-slot-add-new]").disabled, true);
  assert.equal(card("claude").querySelector("[data-slot-add-existing]").disabled, true);
  // Paste draft and drawer placement survive an SSE re-render.
  const oldDrawer = drawer;
  const oldPaste = card("claude").querySelector("[data-harness-auth-paste]");
  oldPaste.value = "partial-code";
  authOf("claude").sign_in.authorize_url = "https://auth.example/claude-refresh";
  await controller.refreshStatus();
  drawer = card("claude").querySelector('[data-sign-in-drawer="default"]');
  const newPaste = card("claude").querySelector("[data-harness-auth-paste]");
  assert.notEqual(drawer, oldDrawer, "drawer is replaced by the SSE re-render");
  assert.notEqual(newPaste, oldPaste, "paste input is replaced by the SSE re-render");
  assert.equal(nextOf(row("claude", "default")), drawer, "drawer stays anchored after re-render");
  assert.equal(newPaste.value, "partial-code");
  drawer.querySelector('[data-sign-in-cancel="default"]').click();
  await tick();
  const cancel = env.fetchCalls.filter(c => c.url === "/api/account/harness-auth/cancel").at(-1);
  assert.deepEqual(cancel.body, { harness: "claude", attempt: "ha-claude" });
  await controller.refreshStatus();
  assert.equal(card("claude").querySelector("[data-sign-in-drawer]"), null);
  assert.match(card("claude").querySelector(".acc-prov-notice").textContent, /Sign-in cancelled\./);

  // Codex: Default refresh opens the picker beneath the Default row; choice persists to the shared localStorage key.
  row("codex", "default").querySelector('[data-slot-refresh="default"]').click();
  let picker = card("codex").querySelector('[data-slot-reauth-picker="default"]');
  assert.ok(picker);
  assert.equal(nextOf(row("codex", "default")), picker, "picker is the Default row's next sibling");
  assert.match(picker.textContent, /refresh the Default account/);
  assert.equal(picker.querySelector('[data-reauth-mode="browser"]').dataset.preferred, "1");
  assert.equal(picker.querySelector(".acc-mode-badge"), null, "no Last used badge before any choice");
  picker.querySelector('[data-reauth-mode="device_auth"]').click();
  await tick();
  assert.equal(env.localStorage.getItem("ws.account.codexReauthMode"), "device_auth");
  assert.deepEqual(authStarts().at(-1).body, { harness: "codex", mode: "device_auth" });
  drawer = card("codex").querySelector('[data-sign-in-drawer="default"]');
  assert.equal(nextOf(row("codex", "default")), drawer);
  assert.match(drawer.textContent, /WXYZ-9876/);
  assert.ok(drawer.querySelectorAll("a").some(a => a.href === "https://auth.example/device"), "device drawer links the verify URL");
  assert.equal(drawer.querySelector("[data-harness-auth-paste]"), null, "device mode has no paste form");
  drawer.querySelector("[data-sign-in-cancel]").click();
  await tick();
  await controller.refreshStatus();

  // Managed codex row shares the remembered mode.
  row("codex", "work-x").querySelector('[data-slot-refresh="work-x"]').click();
  picker = card("codex").querySelector('[data-slot-reauth-picker="work-x"]');
  assert.equal(picker.querySelector('[data-reauth-mode="device_auth"]').dataset.preferred, "1");
  assert.match(picker.querySelector('[data-reauth-mode="device_auth"]').textContent, /Last used/);
  picker.dispatchEvent({ type: "keydown", key: "Escape" });

  // Codex new account: picker mounts after the footer, then slots/sign-in/start without slot_id.
  card("codex").querySelector('[data-slot-add-new="codex"]').click();
  picker = card("codex").querySelector('[data-slot-add-picker="codex"]');
  assert.equal(nextOf(card("codex").querySelector(".acc-add-footer")), picker, "new-account picker sits beneath the footer");
  picker.querySelector('[data-reauth-mode="browser"]').click();
  await tick();
  assert.deepEqual(slotStarts().at(-1).body, { harness: "codex", mode: "browser" });
  assert.equal(env.localStorage.getItem("ws.account.codexReauthMode"), "browser");
  drawer = card("codex").querySelector('[data-sign-in-drawer="new"]');
  assert.equal(nextOf(card("codex").querySelector(".acc-add-footer")), drawer, "new-account drawer sits beneath the footer");
  assert.match(drawer.textContent, /New managed slot/);
  drawer.querySelector("[data-sign-in-cancel]").click();
  await tick();
  statusPayload.slot_sign_in = { state: "idle" };
  await controller.refreshStatus();

  // agy: once Default is active, refresh posts {harness:"agy"} only.
  statusPayload.slots.agy[0].active = true;
  statusPayload.slots.agy[1].active = false;
  delete authOf("agy").slot_id;
  await controller.refreshStatus();
  const agyRefresh = row("agy", "default").querySelector('[data-slot-refresh="default"]');
  assert.equal(agyRefresh.disabled, false);
  assert.equal(agyRefresh.title, "");
  nextAuthStart = async () => ({ ok: false, status: 409, json: async () => ({ error: "harness_auth_slot_active" }) });
  agyRefresh.click();
  await tick();
  assert.deepEqual(authStarts().at(-1).body, { harness: "agy" });
  assert.equal(card("agy").querySelector(".acc-prov-notice .account-message.fail").textContent, en["js.settings.account.harness_auth_slot_active"]);
  assert.equal(card("claude").querySelector(".acc-prov-notice .account-message.fail"), null, "error stays on its own card");

  // 409 sign_in_in_progress on a carrier surfaces through errorText.
  nextAuthStart = async () => ({ ok: false, status: 409, json: async () => ({ error: "sign_in_in_progress" }) });
  row("claude", "default").querySelector('[data-slot-refresh="default"]').click();
  await tick();
  assert.equal(card("claude").querySelector(".acc-prov-notice .account-message.fail").textContent, en["js.settings.account.slot_sign_in_in_progress"]);

  // A pending claude default login reported by status (reload/another tab) is adopted.
  authOf("claude").sign_in = { state: "waiting", harness: "claude", mode: "browser", attempt: "ha-adopt", authorize_url: "https://auth.example/adopt", callback_ready: true };
  await controller.refreshStatus();
  drawer = card("claude").querySelector('[data-sign-in-drawer="default"]');
  assert.equal(nextOf(row("claude", "default")), drawer, "adopted attempt renders beneath the Default row");
  assert.equal(drawer.querySelector("[data-harness-auth-paste]").dataset.attempt, "ha-adopt");
  assert.equal(card("agy").querySelector('[data-slot-refresh="default"]').disabled, true, "adopted attempt disables other triggers");

  assert.ok(!slotStarts().some(c => c.body.slot_id === "default"), "Default refresh never goes through slots/sign-in/start");
  controller.destroy();
});

test('Managed slot named new stays distinct from the add-account picker', async () => {
  for (const harness of ['claude', 'codex']) {
    const status = {
      loopback_peer: true, local_keys: [], voice_keys: {},
      slots: { [harness]: [
        { id: 'default', label: 'Default', active: true },
        { id: 'new', label: 'Existing new', managed: true }
      ] },
      slot_login_modes: { [harness]: ['browser', 'device_auth'] },
      slot_sign_in: { state: 'idle' }, harness_auth: []
    };
    const env = makeAccountEnv({ fakeTimers: true, onFetch: async (url) => ({
      ok: true, status: 200,
      json: async () => url === '/api/account/status' ? status : { state: 'idle' }
    }) });
    const controller = env.win.WsSettingsAccount.create({
      el: env.el, button: env.button, append: env.append, svgIcon: env.svgIcon,
      request: async () => ({ entries: [] }), showTiers: () => {}, onChange: () => {},
      endpointSpec: { label: 'l', description: 'd' }
    });
    env.doc.body.append(controller.panel);
    await controller.refreshStatus();
    const card = () => controller.panel.querySelector('[data-account-row="slots-' + harness + '"]');
    card().querySelector('[data-slot-refresh="new"]').click();
    let picker = card().querySelector('[data-slot-reauth-picker="new"]');
    assert.ok(picker);
    assert.equal(picker.parentNode.children.indexOf(picker),
      picker.parentNode.children.indexOf(card().querySelector('[data-slot-id="new"]')) + 1);
    assert.equal(card().querySelector('[data-slot-add-picker]'), null);
    picker.querySelector('[data-reauth-mode="device_auth"]').click();
    await new Promise(r => setImmediate(r));
    assert.deepEqual(env.fetchCalls.filter(c => c.url === '/api/account/slots/sign-in/start').at(-1).body,
      { harness, slot_id: 'new', mode: 'device_auth', reauth: true });

    card().querySelector('[data-slot-add-new]').click();
    picker = card().querySelector('[data-slot-add-picker]');
    assert.ok(picker);
    assert.equal(card().querySelector('[data-slot-reauth-picker]'), null);
    picker.querySelector('[data-reauth-mode="browser"]').click();
    await new Promise(r => setImmediate(r));
    assert.deepEqual(env.fetchCalls.filter(c => c.url === '/api/account/slots/sign-in/start').at(-1).body,
      { harness, mode: 'browser' });
    controller.destroy();
  }
});
