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

// Minimal DOM harness supporting selectors, datasets, classList, events, forms, and geometry.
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

  class FakeElement {
    constructor(tag, doc) {
      this.tagName = String(tag || "div").toUpperCase();
      this.nodeType = 1;
      this.ownerDocument = doc;
      this.parentNode = null;
      this.childNodes = [];
      this.attributes = Object.create(null);
      this.style = {};
      this.classList = new FakeClassList(this);
      this._className = "";
      this._textContent = "";
      this.listeners = Object.create(null);
      this.hidden = false;
      this.disabled = false;
      this.value = "";
      this.type = "";
      this.placeholder = "";
      this.id = "";
      this.title = "";
      this.tabIndex = 0;
      this.draggable = false;
      this.focused = false;
      this.scrolledIntoView = false;
      this._rect = { left: 0, top: 0, right: 140, bottom: 52, width: 140, height: 52 };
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
    focus() {
      this.focused = true;
      this.ownerDocument.activeElement = this;
    }
    scrollIntoView() { this.scrolledIntoView = true; }
    getBoundingClientRect() { return this._rect; }
    addEventListener(type, fn) {
      if (!this.listeners[type]) this.listeners[type] = [];
      this.listeners[type].push(fn);
    }
    removeEventListener(type, fn) {
      if (!this.listeners[type]) return;
      this.listeners[type] = this.listeners[type].filter(f => f !== fn);
    }
    dispatchEvent(event) {
      const ev = Object.assign({
        target: this,
        currentTarget: this,
        defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this._stopped = true; }
      }, event);
      let node = this;
      while (node) {
        ev.currentTarget = node;
        const list = (node.listeners[ev.type] || []).slice();
        for (const fn of list) fn.call(node, ev);
        if (!ev.bubbles || ev._stopped) break;
        node = node.parentNode;
      }
      return !ev.defaultPrevented;
    }
    click() {
      if (this.disabled) return;
      this.dispatchEvent({ type: "click", bubbles: true });
    }
    matches(selector) {
      const parts = selector.trim().split(/\s+/);
      if (parts.length > 1) {
        const last = parts[parts.length - 1];
        if (!this._matchesSimple(last)) return false;
        let cur = this.parentNode;
        for (let i = parts.length - 2; i >= 0; i--) {
          let found = false;
          while (cur) {
            if (cur._matchesSimple(parts[i])) { found = true; cur = cur.parentNode; break; }
            cur = cur.parentNode;
          }
          if (!found) return false;
        }
        return true;
      }
      return this._matchesSimple(selector.trim());
    }
    _matchesSimple(sel) {
      let rest = sel;
      const tagMatch = /^[a-z0-9-]+/i.exec(rest);
      if (tagMatch) {
        if (this.tagName !== tagMatch[0].toUpperCase()) return false;
        rest = rest.slice(tagMatch[0].length);
      }
      const attrRegex = /\[([a-z0-9_-]+)(?:="([^"]*)")?\]/gi;
      let m;
      while ((m = attrRegex.exec(rest))) {
        const val = this.getAttribute(m[1]);
        if (val === null) return false;
        if (m[2] !== undefined && val !== m[2]) return false;
      }
      rest = rest.replace(attrRegex, "");
      const classRegex = /\.([a-z0-9_-]+)/gi;
      while ((m = classRegex.exec(rest))) {
        if (!this.classList.contains(m[1])) return false;
      }
      return true;
    }
    closest(selector) {
      let cur = this;
      while (cur) {
        if (cur.matches && cur.matches(selector)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    querySelectorAll(selector) {
      const out = [];
      const walk = (node) => {
        for (const c of node.children) {
          if (c.matches(selector)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  }

  const doc = {
    body: null,
    activeElement: null,
    listeners: Object.create(null),
    createElement(tag) { return new FakeElement(tag, doc); },
    addEventListener(type, fn) {
      if (!this.listeners[type]) this.listeners[type] = [];
      this.listeners[type].push(fn);
    },
    removeEventListener(type, fn) {
      if (!this.listeners[type]) return;
      this.listeners[type] = this.listeners[type].filter(f => f !== fn);
    },
    dispatchEvent(event) {
      const list = (this.listeners[event.type] || []).slice();
      for (const fn of list) fn(event);
    }
  };
  doc.body = new FakeElement("body", doc);
  return { doc, FakeElement };
}

function mountVoiceSection(opts = {}) {
  const { doc } = createFakeDOM();
  const en = readLocale("en");
  const nativeSubscribers = [];
  let nativeSnap = Object.assign({
    desktop: true,
    available: true,
    on_device: true,
    locale: "en-US",
    reason: "",
    ready: true
  }, opts.native || {});

  const win = {
    document: doc,
    wsT(key, ...args) {
      let str = en[key] || key;
      for (const arg of args) str = str.replace("%s", String(arg)).replace("%d", String(arg));
      return str;
    },
    WsVoiceNative: {
      getStatus: () => Object.assign({}, nativeSnap),
      subscribe(fn) {
        nativeSubscribers.push(fn);
        return () => {
          const idx = nativeSubscribers.indexOf(fn);
          if (idx >= 0) nativeSubscribers.splice(idx, 1);
        };
      }
    }
  };
  const ctx = vm.createContext({ window: win, document: doc });
  vm.runInContext(readAsset("dashboard-settings-voice-model.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-voice-modal.js"), ctx);
  vm.runInContext(readAsset("dashboard-settings-voice.js"), ctx);

  const status = opts.status || {
    openrouter: { configured: false, masked: "" },
    voice_keys: [
      { provider: "openrouter_voice", configured: false, masked: "" },
      { provider: "openai_api", configured: false, masked: "" },
      { provider: "groq", configured: false, masked: "" }
    ]
  };
  let endpoints = opts.endpoints || {};
  const configWrites = [];
  const resetWrites = [];
  const modelFetches = [];
  const accountCalls = [];
  let changeCount = 0;

  function el(tag, className, text) {
    const node = doc.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }
  function button(className, label, action) {
    const node = el("button", className, label);
    node.type = "button";
    if (action) node.addEventListener("click", action);
    return node;
  }
  function append(parent, ...items) { parent.append(...items); return parent; }
  function message(text, tone) { return el("p", "account-note" + (tone ? " " + tone : ""), text); }
  function password(name, placeholder) {
    const inp = el("input");
    inp.type = "password";
    inp.name = name;
    inp.placeholder = placeholder || "";
    return inp;
  }
  function field(label, control, hint) {
    const f = el("label", "account-field");
    f.append(el("span", "", label), control);
    if (hint) f.append(hint);
    return f;
  }
  function hold(_icon, label, action) {
    const b = button("reset-icon-btn", label, action);
    b.dataset.holdRemove = "1";
    return b;
  }

  const section = win.WsSettingsVoice.create({
    window: win,
    document: doc,
    el,
    button,
    append,
    hold,
    message,
    password,
    field,
    errorText: code => code || "error",
    getStatus: () => status,
    getEndpoints: () => endpoints,
    onChange: () => { changeCount++; },
    request: async (url, body) => {
      if (url === "/api/config/set") {
        configWrites.push(body);
        if (opts.configError) throw { code: opts.configError };
        return { ok: true };
      }
      if (url === "/api/config/reset") {
        resetWrites.push(body);
        return { ok: true };
      }
      if (url === "/api/voice/openrouter/models") {
        modelFetches.push(url);
        if (opts.models === null) throw Object.assign(new Error("404"), { code: "not_found" });
        return opts.models || { source: "live", default_model: "openai/gpt-4o-transcribe", models: [
          { id: "openai/gpt-4o-transcribe", recommended: true },
          { id: "elevenlabs/scribe-v2", diarize: true, recommended: true, pricing: "prompt 0.01" },
          { id: "acme/stt-x", name: "Acme STT" }
        ] };
      }
      return { entries: opts.entries || [] };
    },
    accountRequest: async (kind, body) => {
      const copy = Object.assign({}, body);
      accountCalls.push({ kind, body: copy });
      if (kind === "key") {
        if (body.op === "set") {
          return { status: { provider: body.provider, configured: true, masked: body.key.slice(0, 6) + "…" } };
        }
        if (body.op === "remove") {
          return { status: { provider: body.provider, configured: false, masked: "" } };
        }
      }
      return {};
    }
  });

  doc.body.append(section.element);
  if (opts.entries) section.applyConfigSnapshot({ entries: opts.entries });

  return {
    win,
    doc,
    section,
    status,
    configWrites,
    resetWrites,
    modelFetches,
    accountCalls,
    getChangeCount: () => changeCount,
    setNative(next) {
      nativeSnap = Object.assign({}, nativeSnap, next);
      nativeSubscribers.forEach(fn => fn(Object.assign({}, nativeSnap)));
    },
    setEndpoints(next) { endpoints = next; section.render(); }
  };
}

test("computeEffectiveVoiceConfig honors stored order, legacy voice_backend, and default-true shared fallback", () => {
  const win = {};
  vm.runInNewContext(readAsset("dashboard-settings-voice.js"), { window: win });
  const { computeEffectiveVoiceConfig } = win.WsSettingsVoice;

  // Fresh install -> native first, shared fallback ON by default
  const fresh = computeEffectiveVoiceConfig([
    { key: "dashboard.voice_backend_order", value: "", layers: [] },
    { key: "dashboard.voice_backend", value: "", layers: [] },
    { key: "dashboard.voice_openrouter_shared_key", value: false, layers: [] }
  ]);
  assert.deepEqual(Array.from(fresh.order), ["native"]);
  assert.equal(fresh.sharedExplicit, false);
  assert.equal(fresh.sharedEffective, true);

  // Legacy voice_backend=openrouter without explicit toggle or order -> shared fallback ON
  const legacy = computeEffectiveVoiceConfig([
    { key: "dashboard.voice_backend_order", value: "", layers: [] },
    { key: "dashboard.voice_backend", value: "openrouter", layers: [{ scope: "global", present: true, value: "openrouter" }] },
    { key: "dashboard.voice_openrouter_shared_key", value: false, layers: [] }
  ]);
  assert.deepEqual(Array.from(legacy.order), ["openrouter"]);
  assert.equal(legacy.sharedEffective, true);

  // Explicit global false override disables shared fallback
  const explicitOff = computeEffectiveVoiceConfig([
    { key: "dashboard.voice_backend_order", value: "", layers: [] },
    { key: "dashboard.voice_backend", value: "openrouter", layers: [{ scope: "global", present: true, value: "openrouter" }] },
    { key: "dashboard.voice_openrouter_shared_key", value: false, layers: [{ scope: "global", present: true, value: false }] }
  ]);
  assert.equal(explicitOff.sharedExplicit, true);
  assert.equal(explicitOff.sharedEffective, false);

  // Unparsable explicit global override falls back to default true
  const invalid = computeEffectiveVoiceConfig([
    { key: "dashboard.voice_openrouter_shared_key", value: "maybe", layers: [{ scope: "global", present: true, value: "maybe" }] }
  ]);
  assert.equal(invalid.sharedEffective, true);

  // Stored order deduplicates and wins over legacy backend
  const stored = computeEffectiveVoiceConfig([
    { key: "dashboard.voice_backend_order", value: "groq native groq openrouter", layers: [{ scope: "global", present: true }] },
    { key: "dashboard.voice_backend", value: "openrouter", layers: [] },
    { key: "dashboard.voice_openrouter_shared_key", value: true, layers: [{ scope: "global", present: true }] }
  ]);
  assert.deepEqual(Array.from(stored.order), ["groq", "native", "openrouter"]);
  assert.equal(stored.sharedEffective, true);
});

test("Voice Providers section renders rows, dims native in browser, and surfaces desktop unavailable reasons", () => {
  const { section, setNative } = mountVoiceSection({
    native: { desktop: false, available: false, reason: "desktop_only" },
    status: {
      openrouter: { configured: false, masked: "" },
      voice_keys: [
        { provider: "openrouter_voice", configured: false, masked: "" },
        { provider: "openai_api", configured: false, masked: "" },
        { provider: "groq", configured: true, masked: "gsk_12…" }
      ]
    },
    entries: [
      { key: "dashboard.voice_backend_order", value: "native groq", layers: [{ scope: "global", present: true }] },
      { key: "dashboard.voice_openrouter_shared_key", value: false, layers: [] }
    ]
  });

  const rows = section.element.querySelectorAll(".vprow");
  assert.deepEqual(rows.map(r => r.dataset.voiceProvider), ["native", "openrouter", "openai_api", "groq", "local"]);

  // Browser-only: native row dimmed + Desktop only pill; Powerline falls through to groq
  const nativeRow = section.element.querySelector('[data-voice-provider="native"]');
  assert.equal(nativeRow.classList.contains("is-dimmed"), true);
  assert.match(nativeRow.textContent, /Desktop only/);

  const segs = section.element.querySelectorAll(".vpl-seg");
  assert.deepEqual(segs.map(s => s.dataset.voiceId), ["native", "groq"]);
  assert.equal(segs[0].classList.contains("is-unavailable"), true);
  assert.equal(segs[1].classList.contains("is-active"), true);

  // Desktop unavailable reason: permission_denied -> not dimmed, surfaces permission hint
  setNative({ desktop: true, available: false, reason: "permission_denied" });
  const nativeRowAfter = section.element.querySelector('[data-voice-provider="native"]');
  assert.equal(nativeRowAfter.classList.contains("is-dimmed"), false);
  assert.match(nativeRowAfter.textContent, /OS Native STT \(Desktop\)/);
  assert.match(nativeRowAfter.textContent, /Permission required/);

  // Desktop unavailable reason: privacy_disabled -> surfaces Windows privacy hint
  setNative({ desktop: true, available: false, reason: "privacy_disabled" });
  assert.match(section.element.querySelector('[data-voice-provider="native"]').textContent, /Speech privacy disabled/);

  // Desktop unavailable reason: offline_pack_missing -> surfaces language pack hint
  setNative({ desktop: true, available: false, reason: "offline_pack_missing" });
  assert.match(section.element.querySelector('[data-voice-provider="native"]').textContent, /Language pack missing/);

  // Desktop available -> native becomes active, groq becomes standby
  setNative({ desktop: true, available: true, on_device: true, reason: "" });
  const segsReady = section.element.querySelectorAll(".vpl-seg");
  assert.equal(segsReady[0].classList.contains("is-active"), true);
  assert.equal(segsReady[1].classList.contains("is-standby"), true);
});

test("OpenRouter (Voice) modal keeps dedicated input editable with fallback ON, prefers dedicated key, and only persists touched visible toggle", async () => {
  // Case A: Top OpenRouter key configured, shared fallback defaulted ON -> toggle visible & ON,
  // dedicated key input stays ENABLED, saving untouched toggle does NOT write shared key setting.
  const m1 = mountVoiceSection({
    status: {
      openrouter: { configured: true, masked: "sk-or-top…" },
      voice_keys: [
        { provider: "openrouter_voice", configured: false, masked: "" },
        { provider: "openai_api", configured: false, masked: "" },
        { provider: "groq", configured: false, masked: "" }
      ]
    },
    entries: [
      { key: "dashboard.voice_backend_order", value: "native", layers: [] }
    ]
  });

  // Row shows fallback active when no dedicated key is set
  assert.match(m1.section.element.querySelector('[data-voice-provider="openrouter"]').textContent, /Reusing Werk key/);
  assert.equal(m1.section.isSharedOpenRouterKey(), true);

  // Open modal via Configure button
  const orBtn = m1.section.element.querySelector('[data-voice-provider="openrouter"] button');
  orBtn.click();
  let sw = m1.doc.body.querySelector("[data-voice-or-shared]");
  let inp = m1.doc.body.querySelector("[data-voice-or-key-input]");
  assert.ok(sw, "shared toggle must be shown when the Werk OpenRouter key is configured");
  assert.equal(sw.getAttribute("aria-checked"), "true");
  assert.equal(inp.disabled, false, "dedicated key input must remain editable while fallback is ON");

  // Save a dedicated key WITHOUT touching the shared toggle -> sets openrouter_voice, does NOT write shared flag,
  // and dedicated key wins over shared fallback.
  inp.value = "sk-or-v1-dedicated-first";
  inp.dispatchEvent({ type: "input" });
  m1.doc.body.querySelector("[data-voice-or-save]").click();
  await new Promise(r => setImmediate(r));
  assert.equal(m1.configWrites.some(w => w.key === "dashboard.voice_openrouter_shared_key"), false,
    "untouched default shared toggle must not be materialized");
  assert.equal(m1.accountCalls.length, 1);
  assert.equal(m1.accountCalls[0].body.provider, "openrouter_voice");
  assert.equal(m1.accountCalls[0].body.op, "set");
  assert.equal(m1.configWrites[0].key, "dashboard.voice_backend_order");
  assert.equal(m1.configWrites[0].value, "native openrouter");
  assert.equal(m1.section.isSharedOpenRouterKey(), false, "dedicated key must take precedence over shared fallback");
  assert.match(m1.section.element.querySelector('[data-voice-provider="openrouter"]').textContent, /Voice key set/);

  // Reopen modal with both dedicated key and shared fallback ON -> Remove button is visible and works.
  orBtn.click();
  sw = m1.doc.body.querySelector("[data-voice-or-shared]");
  assert.equal(sw.getAttribute("aria-checked"), "true");
  const removeBtn = m1.doc.body.querySelectorAll(".vmodal-foot button").find(b => /Remove voice key/.test(b.textContent));
  assert.ok(removeBtn, "Remove voice key button must stay visible even while shared fallback is ON");
  removeBtn.click();
  await new Promise(r => setImmediate(r));
  assert.equal(m1.accountCalls[1].body.provider, "openrouter_voice");
  assert.equal(m1.accountCalls[1].body.op, "remove");
  assert.equal(m1.section.isSharedOpenRouterKey(), true, "removing dedicated key falls back to shared key");

  // Reopen and explicitly toggle fallback OFF -> persists dashboard.voice_openrouter_shared_key=false.
  orBtn.click();
  sw = m1.doc.body.querySelector("[data-voice-or-shared]");
  sw.click();
  sw = m1.doc.body.querySelector("[data-voice-or-shared]");
  assert.equal(sw.getAttribute("aria-checked"), "false");
  m1.doc.body.querySelector("[data-voice-or-save]").click();
  await new Promise(r => setImmediate(r));
  const sharedWrite = m1.configWrites.find(w => w.key === "dashboard.voice_openrouter_shared_key");
  assert.ok(sharedWrite, "toggled shared switch must persist");
  assert.equal(sharedWrite.value, false);
  assert.equal(m1.section.isSharedOpenRouterKey(), false);

  // Case B: No Werk OpenRouter key -> toggle hidden, dedicated key input enabled,
  // saving NEVER writes dashboard.voice_openrouter_shared_key=false.
  const m2 = mountVoiceSection({
    status: {
      openrouter: { configured: false, masked: "" },
      voice_keys: [
        { provider: "openrouter_voice", configured: false, masked: "" },
        { provider: "openai_api", configured: false, masked: "" },
        { provider: "groq", configured: false, masked: "" }
      ]
    },
    entries: [
      { key: "dashboard.voice_backend_order", value: "native", layers: [] }
    ]
  });

  m2.section.element.querySelector('[data-voice-provider="openrouter"] button').click();
  assert.equal(m2.doc.body.querySelector("[data-voice-or-shared]"), null, "shared toggle must NOT be shown without top key");
  const inp2 = m2.doc.body.querySelector("[data-voice-or-key-input]");
  assert.equal(inp2.disabled, false);

  // Invalid prefix blocked without network calls
  inp2.value = "sk-wrong-123";
  inp2.dispatchEvent({ type: "input" });
  m2.doc.body.querySelector("[data-voice-or-save]").click();
  assert.equal(m2.configWrites.length, 0);
  assert.ok(m2.doc.body.querySelector(".vmodal-err"));

  // Valid sk-or- dedicated key -> stores openrouter_voice, appends openrouter to order,
  // NEVER silently persists dashboard.voice_openrouter_shared_key=false.
  const inp2b = m2.doc.body.querySelector("[data-voice-or-key-input]");
  inp2b.value = "sk-or-v1-dedicated-secret";
  inp2b.dispatchEvent({ type: "input" });
  m2.doc.body.querySelector("[data-voice-or-save]").click();
  await new Promise(r => setImmediate(r));
  assert.equal(m2.configWrites.some(w => w.key === "dashboard.voice_openrouter_shared_key"), false,
    "saving without a visible shared toggle must never write false");
  assert.equal(m2.accountCalls[0].kind, "key");
  assert.equal(m2.accountCalls[0].body.provider, "openrouter_voice");
  assert.equal(m2.accountCalls[0].body.op, "set");
  assert.equal(m2.configWrites[0].key, "dashboard.voice_backend_order");
  assert.equal(m2.configWrites[0].value, "native openrouter");
});

test("Powerline priority bar supports keyboard ArrowLeft/ArrowRight and drag-and-drop reordering with persistence", async () => {
  const { section, configWrites } = mountVoiceSection({
    native: { desktop: true, available: true, on_device: true, reason: "" },
    status: {
      openrouter: { configured: true, masked: "sk-or-…" },
      voice_keys: [
        { provider: "openrouter_voice", configured: true, masked: "sk-or-v…" },
        { provider: "openai_api", configured: false, masked: "" },
        { provider: "groq", configured: true, masked: "gsk_1…" }
      ]
    },
    entries: [
      { key: "dashboard.voice_backend_order", value: "native openrouter groq", layers: [{ scope: "global", present: true }] },
      { key: "dashboard.voice_openrouter_shared_key", value: false, layers: [{ scope: "global", present: true }] }
    ]
  });

  // Keyboard ArrowRight on first segment (native -> index 1)
  const pl = section.element.querySelector(".vpl");
  const firstSeg = pl.querySelector('[data-voice-id="native"]');
  firstSeg.dispatchEvent({ type: "keydown", key: "ArrowRight", bubbles: true });
  await new Promise(r => setImmediate(r));
  assert.deepEqual(pl.querySelectorAll(".vpl-seg").map(s => s.dataset.voiceId), ["openrouter", "native", "groq"]);
  assert.equal(configWrites.at(-1).key, "dashboard.voice_backend_order");
  assert.equal(configWrites.at(-1).value, "openrouter native groq");
  assert.equal(pl.querySelector('[data-voice-id="native"]').focused, true, "focus stays on moved segment");

  // Keyboard ArrowLeft on groq (index 2 -> index 1)
  pl.querySelector('[data-voice-id="groq"]').dispatchEvent({ type: "keydown", key: "ArrowLeft", bubbles: true });
  await new Promise(r => setImmediate(r));
  assert.deepEqual(pl.querySelectorAll(".vpl-seg").map(s => s.dataset.voiceId), ["openrouter", "groq", "native"]);
  assert.equal(configWrites.at(-1).value, "openrouter groq native");

  // Drag-and-drop: drag "native" (index 2) to the left of segment 0 (clientX = 10)
  const segs = pl.querySelectorAll(".vpl-seg");
  segs[0]._rect = { left: 0, right: 140, width: 140, top: 0, bottom: 52, height: 52 };
  segs[1]._rect = { left: 140, right: 280, width: 140, top: 0, bottom: 52, height: 52 };
  segs[2]._rect = { left: 280, right: 420, width: 140, top: 0, bottom: 52, height: 52 };
  pl._rect = { left: 0, right: 420, width: 420, top: 0, bottom: 52, height: 52 };

  segs[2].dispatchEvent({ type: "dragstart", bubbles: true, dataTransfer: { setData() {} } });
  pl.dispatchEvent({ type: "dragover", bubbles: true, clientX: 10, dataTransfer: {} });
  pl.dispatchEvent({ type: "drop", bubbles: true });
  await new Promise(r => setImmediate(r));
  assert.deepEqual(pl.querySelectorAll(".vpl-seg").map(s => s.dataset.voiceId), ["native", "openrouter", "groq"]);
  assert.equal(configWrites.at(-1).value, "native openrouter groq");
});

test("saving a dedicated OpenAI or Groq voice key appends the provider to dashboard.voice_backend_order", async () => {
  const { section, configWrites, accountCalls } = mountVoiceSection({
    entries: [
      { key: "dashboard.voice_backend_order", value: "native", layers: [{ scope: "global", present: true }] },
      { key: "dashboard.voice_openrouter_shared_key", value: false, layers: [] }
    ]
  });

  const groqRow = section.element.querySelector('[data-voice-provider="groq"]');
  groqRow.querySelector("button").click();
  const form = groqRow.querySelector("form");
  const input = form.querySelector("input");
  input.value = "gsk_test_key_999";
  form.dispatchEvent({ type: "submit" });
  await new Promise(r => setImmediate(r));

  assert.equal(accountCalls[0].kind, "key");
  assert.equal(accountCalls[0].body.provider, "groq");
  assert.equal(accountCalls[0].body.op, "set");
  assert.equal(configWrites[0].key, "dashboard.voice_backend_order");
  assert.equal(configWrites[0].value, "native groq");
});

test("section.focus('voice') focuses and scrolls the Voice Providers section", () => {
  const { section } = mountVoiceSection();
  assert.equal(section.focus("voice"), true);
  assert.equal(section.element.focused, true);
  assert.equal(section.element.scrolledIntoView, true);
  assert.equal(section.element.classList.contains("vsec-focus"), true);

  assert.equal(section.focus("openrouter_voice"), true);
  const orRow = section.element.querySelector('[data-voice-provider="openrouter"]');
  assert.equal(orRow.focused, true);
  assert.equal(orRow.scrolledIntoView, true);
  assert.equal(section.focus("unknown-provider"), false);
});

test("Voice Providers CSS has zero :has() selectors, uses tonal tokens, and account file shrank", () => {
  const css = readAsset("dashboard-settings-voice.css");
  assert.doesNotMatch(css, /:has\(/, "dashboard-settings-voice.css must not use :has()");
  assert.match(css, /var\(--wb-primary\)/);
  assert.match(css, /prefers-reduced-motion/);

  const accountLines = readAsset("dashboard-settings-account.js").split("\n").length;
  assert.ok(accountLines < 1446, `expected dashboard-settings-account.js (${accountLines}) < 1446 baseline`);
});

test("all js.settings.voice.* i18n keys exist and are non-empty across all 11 locales", () => {
  const locales = ["en", "ko", "ja", "zh-Hans", "zh-Hant", "de", "es", "fr", "it", "pt-BR", "ru"];
  const en = readLocale("en");
  const voiceKeys = Object.keys(en).filter(k => k.startsWith("js.settings.voice."));
  assert.ok(voiceKeys.length >= 60, `expected >= 60 voice settings i18n keys, got ${voiceKeys.length}`);
  for (const locale of locales) {
    const table = readLocale(locale);
    for (const key of voiceKeys) {
      assert.equal(typeof table[key], "string", `${locale} missing ${key}`);
      assert.notEqual(table[key].trim(), "", `${locale} empty ${key}`);
    }
  }
});

const flush = () => new Promise(r => setImmediate(r));
const OR_ENTRY = v => ({ key: "dashboard.voice_openrouter_model", value: v, layers: v ? [{ scope: "global", present: true, value: v }] : [] });

test("computeEffectiveVoiceConfig exposes the OpenRouter model, legacy voice_model and language hint", () => {
  const win = {};
  vm.runInNewContext(readAsset("dashboard-settings-voice.js"), { window: win });
  const cfg = win.WsSettingsVoice.computeEffectiveVoiceConfig([
    OR_ENTRY("elevenlabs/scribe-v2"),
    { key: "dashboard.voice_model", value: "whisper-1", layers: [] },
    { key: "dashboard.voice_language", value: "ko", layers: [] }
  ]);
  assert.equal(cfg.openrouterModel, "elevenlabs/scribe-v2");
  assert.equal(cfg.voiceModel, "whisper-1");
  assert.equal(cfg.language, "ko");
});

test("OpenRouter model picker lists presets with diarize badge, saves a preset, and resets on Default", async () => {
  const m = mountVoiceSection({ entries: [OR_ENTRY("")] });
  const row = m.section.element.querySelector('[data-voice-provider="openrouter"]');
  assert.match(row.textContent, /openai\/gpt-4o-transcribe/, "pill shows the effective default model");
  row.querySelector("button").click();
  await flush();
  assert.equal(m.modelFetches.length, 1);
  const rows = m.doc.body.querySelectorAll(".vmodel-row");
  assert.deepEqual(Array.from(rows).map(r => r.dataset.voiceModel),
    ["", "openai/gpt-4o-transcribe", "elevenlabs/scribe-v2", "acme/stt-x"]);
  const scribe = m.doc.body.querySelector('[data-voice-model="elevenlabs/scribe-v2"]');
  assert.match(scribe.textContent, /Diarization/);
  assert.match(scribe.textContent, /prompt 0\.01/);
  assert.doesNotMatch(m.doc.body.querySelector('[data-voice-model="acme/stt-x"]').textContent, /Diarization/);
  assert.match(m.doc.body.textContent, /Live OpenRouter catalog/);
  scribe.click();
  assert.equal(scribe.getAttribute("aria-checked"), "true");
  m.doc.body.querySelector("[data-voice-or-save]").click();
  await flush();
  const w = m.configWrites.find(c => c.key === "dashboard.voice_openrouter_model");
  assert.ok(w, "model written");
  assert.equal(w.value, "elevenlabs/scribe-v2");
  assert.equal(w.scope, "global");

  // Snapshot now carries the override; picking Default resets the key.
  m.section.applyConfigSnapshot({ entries: [OR_ENTRY("elevenlabs/scribe-v2")] });
  m.section.element.querySelector('[data-voice-provider="openrouter"] button').click();
  await flush();
  m.doc.body.querySelector('[data-voice-model=""]').click();
  m.doc.body.querySelector("[data-voice-or-save]").click();
  await flush();
  assert.equal(m.resetWrites.filter(r => r.key === "dashboard.voice_openrouter_model").length, 1);
});

test("picking Default clears a stale legacy voice_model so the pill and the modal agree", async () => {
  const entries = [
    OR_ENTRY(""),
    { key: "dashboard.voice_backend", value: "openrouter", layers: [{ scope: "global", present: true, value: "openrouter" }] },
    { key: "dashboard.voice_model", value: "openai/whisper-1", layers: [{ scope: "global", present: true, value: "openai/whisper-1" }] }
  ];
  const m = mountVoiceSection({ entries });
  const open = () => m.section.element.querySelector('[data-voice-provider="openrouter"] button').click();
  assert.match(m.section.element.querySelector('[data-voice-provider="openrouter"]').textContent, /openai\/whisper-1/, "pill shows the legacy model in effect");
  open();
  await flush();
  assert.equal(m.doc.body.querySelector("[data-voice-model-custom]").value, "openai/whisper-1",
    "the modal shows the legacy model in effect instead of claiming Default");
  assert.equal(m.doc.body.querySelector('[data-voice-model=""]').getAttribute("aria-checked"), "false");
  m.doc.body.querySelector('[data-voice-model=""]').click();
  m.doc.body.querySelector("[data-voice-or-save]").click();
  await flush();
  const reset = m.resetWrites.map(r => r.key);
  assert.ok(reset.includes("dashboard.voice_openrouter_model"), "new key reset");
  assert.ok(reset.includes("dashboard.voice_model"), "stale legacy key reset too");

  // Without a legacy OpenRouter model, Default must not touch dashboard.voice_model.
  const clean = mountVoiceSection({ entries: [OR_ENTRY("elevenlabs/scribe-v2")] });
  clean.section.element.querySelector('[data-voice-provider="openrouter"] button').click();
  await flush();
  clean.doc.body.querySelector('[data-voice-model=""]').click();
  clean.doc.body.querySelector("[data-voice-or-save]").click();
  await flush();
  assert.deepEqual(clean.resetWrites.map(r => r.key), ["dashboard.voice_openrouter_model"]);

  // A direct-provider legacy model is not an OpenRouter model and stays alone.
  const direct = mountVoiceSection({ entries: [OR_ENTRY(""),
    { key: "dashboard.voice_backend", value: "groq", layers: [{ scope: "global", present: true, value: "groq" }] },
    { key: "dashboard.voice_model", value: "whisper-large-v3", layers: [{ scope: "global", present: true, value: "whisper-large-v3" }] }] });
  assert.doesNotMatch(direct.section.element.querySelector('[data-voice-provider="openrouter"]').textContent, /whisper-large-v3/);
});

test("OpenRouter model picker accepts a custom ID, rejects malformed IDs, and falls back offline", async () => {
  const m = mountVoiceSection({ models: null, entries: [OR_ENTRY("")] });
  m.section.element.querySelector('[data-voice-provider="openrouter"] button').click();
  await flush();
  assert.match(m.doc.body.textContent, /Offline list/);
  assert.ok(m.doc.body.querySelector('[data-voice-model="deepgram/nova-3"]'), "offline presets render");
  const custom = m.doc.body.querySelector("[data-voice-model-custom]");
  custom.value = "bad id with spaces";
  custom.dispatchEvent({ type: "input" });
  m.doc.body.querySelector("[data-voice-or-save]").click();
  await flush();
  assert.equal(m.configWrites.length, 0, "malformed ID never reaches the daemon");
  assert.match(m.doc.body.textContent, /provider\/model/);
  const custom2 = m.doc.body.querySelector("[data-voice-model-custom]"); // modal re-rendered with the error
  assert.equal(custom2.value, "bad id with spaces", "draft survives the re-render");
  custom2.value = "vendor/my-stt:v2";
  custom2.dispatchEvent({ type: "input" });
  m.doc.body.querySelector("[data-voice-or-save]").click();
  await flush();
  const w = m.configWrites.find(c => c.key === "dashboard.voice_openrouter_model");
  assert.equal(w && w.value, "vendor/my-stt:v2");
});

test("Language hint row saves presets, smart default, explicit Auto, and custom codes", async () => {
  const m = mountVoiceSection({ entries: [{ key: "dashboard.voice_language", value: "", layers: [] }] });
  const rowEl = () => m.section.element.querySelector("[data-voice-language]");
  assert.ok(rowEl(), "language row rendered in the Voice section");
  const sel = () => rowEl().querySelector("select");
  sel().value = "ko";
  sel().dispatchEvent({ type: "change" });
  await flush();
  assert.deepEqual(m.configWrites.filter(c => c.key === "dashboard.voice_language").map(c => c.value), ["ko"]);

  sel().value = "";
  sel().dispatchEvent({ type: "change" });
  await flush();
  assert.equal(m.resetWrites.filter(r => r.key === "dashboard.voice_language").length, 1);

  sel().value = "auto";
  sel().dispatchEvent({ type: "change" });
  await flush();
  assert.equal(m.configWrites[m.configWrites.length - 1].value, "auto");

  sel().value = "__custom";
  sel().dispatchEvent({ type: "change" });
  const input = rowEl().querySelector(".vlang-in");
  assert.ok(input, "custom input appears");
  const before = m.configWrites.length;
  const resetsBefore = m.resetWrites.length;
  input.value = "not a code!";
  input.dispatchEvent({ type: "change" });
  await flush();
  assert.ok(rowEl().querySelector(".vlang-err"), "invalid code shows an alert");
  assert.equal(m.configWrites.length, before, "an invalid code must not be written");
  assert.equal(m.resetWrites.length, resetsBefore, "an invalid code must not reset either");
  rowEl().querySelector(".vlang-in").value = "pt-BR,ko"; // multi-code input stays valid
  rowEl().querySelector(".vlang-in").dispatchEvent({ type: "change" });
  await flush();
  assert.equal(m.configWrites[m.configWrites.length - 1].value, "pt-BR,ko");
});

test("voice-model module loads before the voice section in the settings bundle and CSS stays token-only", () => {
  const bundles = fs.readFileSync(path.join(__dirname, "script_bundles.go"), "utf8");
  const settingsBundle = bundles.slice(bundles.indexOf("dashboardSettingsScriptFiles"));
  const a = settingsBundle.indexOf('"dashboard-settings-voice-model.js"');
  const m = settingsBundle.indexOf('"dashboard-settings-voice-modal.js"');
  const b = settingsBundle.indexOf('"dashboard-settings-voice.js"');
  assert.ok(a > 0 && m > a && b > m, "model and modal modules precede the voice section script");
  const css = readAsset("dashboard-settings-voice.css");
  assert.match(css, /\.vmodel-badge/);
  assert.doesNotMatch(css, /:has\(/);
  // The picker/pill/language rules must take colors from --wb-* tokens only.
  let checked = 0;
  for (const m of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (!/\.vmodel|\.vlang|\.vprow-pill\.model/.test(m[1])) continue;
    checked++;
    assert.doesNotMatch(m[2], /#[0-9a-fA-F]{3,8}\b|\brgba?\(|\bhsla?\(/, `literal color in rule ${m[1].trim()}`);
  }
  assert.ok(checked >= 10, `expected the new picker/language rules to be checked, saw ${checked}`);
});

test("duck volume defaults, preserves zero, and clamps integer settings", () => {
  const m = mountVoiceSection();
  const compute = m.win.WsSettingsVoice.computeEffectiveVoiceConfig;
  assert.equal(compute([]).pttDuckVolumePercent, 15);
  for (const [value, want] of [[0, 0], ["0", 0], [45, 45], [-3, 0], [120, 100], ["bad", 15], ["", 15]]) {
    assert.equal(compute([{key: "dashboard.voice_ptt_duck_volume_percent", value}]).pttDuckVolumePercent, want);
  }
});

test("duck volume renders percent input and saves global numeric JSON", async () => {
  const m = mountVoiceSection();
  const input = m.section.element.querySelector("[data-voice-duck]");
  assert.equal(input.type, "number");
  assert.equal(input.min, "0");
  assert.equal(input.max, "100");
  assert.equal(input.step, "1");
  assert.equal(input.value, "15");
  assert.match(m.section.element.textContent, /%/);
  input.value = "0";
  input.dispatchEvent({type: "change"});
  await flush();
  assert.equal(m.configWrites[0].scope, "global");
  assert.equal(m.configWrites[0].key, "dashboard.voice_ptt_duck_volume_percent");
  assert.equal(m.configWrites[0].value, 0);
  assert.equal(m.getChangeCount(), 1);
});

test("duck volume rolls back and reports save errors", async () => {
  const m = mountVoiceSection({configError: "invalid_request"});
  const input = m.section.element.querySelector("[data-voice-duck]");
  input.value = "100";
  input.dispatchEvent({type: "change"});
  await flush();
  assert.equal(input.value, "15");
  assert.equal(input.disabled, false);
  assert.equal(m.getChangeCount(), 0);
  assert.match(m.section.element.textContent, /invalid_request/);
});

const CHUNK_ENTRY = v => ({ key: "dashboard.voice_silence_chunking", value: v, layers: [{ scope: "global", present: true, value: v }] });
const THRESHOLD_ENTRY = v => ({ key: "dashboard.voice_silence_threshold_ms", value: v, layers: [{ scope: "global", present: true, value: v }] });

test("computeEffectiveVoiceConfig defaults silence chunking on at 500ms and clamps the threshold", () => {
  const win = {};
  vm.runInNewContext(readAsset("dashboard-settings-voice.js"), { window: win });
  const compute = win.WsSettingsVoice.computeEffectiveVoiceConfig;
  const fresh = compute([]);
  assert.equal(fresh.silenceChunking, true);
  assert.equal(fresh.silenceThresholdMs, 500);
  assert.equal(compute([CHUNK_ENTRY(false)]).silenceChunking, false);
  assert.equal(compute([CHUNK_ENTRY("false")]).silenceChunking, false);
  assert.equal(compute([CHUNK_ENTRY("FALSE")]).silenceChunking, false);
  assert.equal(compute([CHUNK_ENTRY(" False ")]).silenceChunking, false);
  assert.equal(compute([CHUNK_ENTRY(true)]).silenceChunking, true);
  assert.equal(compute([CHUNK_ENTRY("")]).silenceChunking, true, "an unset value keeps the default");
  assert.equal(compute([THRESHOLD_ENTRY(750)]).silenceThresholdMs, 750);
  assert.equal(compute([THRESHOLD_ENTRY("900")]).silenceThresholdMs, 900);
  assert.equal(compute([THRESHOLD_ENTRY(50)]).silenceThresholdMs, 200);
  assert.equal(compute([THRESHOLD_ENTRY(9000)]).silenceThresholdMs, 3000);
  assert.equal(compute([THRESHOLD_ENTRY("soon")]).silenceThresholdMs, 500);
  assert.equal(compute([THRESHOLD_ENTRY(0)]).silenceThresholdMs, 500);
});

test("silence-chunking switch stores an explicit false, disables the threshold, and turns back on", async () => {
  const m = mountVoiceSection({ entries: [] });
  const row = () => m.section.element.querySelector("[data-voice-chunking]");
  const sw = () => row().querySelector("[data-voice-silence-chunking]");
  const input = () => row().querySelector("[data-voice-silence-threshold]");
  assert.ok(row(), "chunking row rendered in the Voice section");
  assert.equal(sw().getAttribute("role"), "switch");
  assert.equal(sw().getAttribute("aria-checked"), "true", "default is on");
  assert.equal(input().disabled, false);
  assert.equal(input().value, "500");
  assert.equal(input().getAttribute("min"), "200");
  assert.equal(input().getAttribute("max"), "3000");
  assert.match(row().textContent, /ms/);

  const changesBefore = m.getChangeCount();
  sw().click();
  await flush();
  const off = m.configWrites.filter(c => c.key === "dashboard.voice_silence_chunking");
  assert.equal(off.length, 1);
  assert.equal(off[0].value, false, "false is written, not reset to the default");
  assert.equal(off[0].scope, "global");
  assert.deepEqual(Object.keys(off[0].selectors), []);
  assert.equal(m.resetWrites.filter(r => r.key === "dashboard.voice_silence_chunking").length, 0);
  assert.equal(sw().getAttribute("aria-checked"), "false");
  assert.equal(input().disabled, true, "threshold is disabled while chunking is off");
  assert.ok(m.getChangeCount() > changesBefore, "onChange refreshes after a save");

  // A snapshot carrying the stored false keeps the row off.
  m.section.applyConfigSnapshot({ entries: [CHUNK_ENTRY(false)] });
  assert.equal(sw().getAttribute("aria-checked"), "false");
  assert.equal(input().disabled, true);

  sw().click();
  await flush();
  const writes = m.configWrites.filter(c => c.key === "dashboard.voice_silence_chunking").map(c => c.value);
  assert.deepEqual(writes, [false, true]);
  assert.equal(input().disabled, false);
});

test("silence threshold saves a valid integer and rejects out-of-range input with an alert", async () => {
  const m = mountVoiceSection({ entries: [THRESHOLD_ENTRY(600)] });
  const row = () => m.section.element.querySelector("[data-voice-chunking]");
  const input = () => row().querySelector("[data-voice-silence-threshold]");
  assert.equal(input().value, "600");

  input().value = "750";
  input().dispatchEvent({ type: "change" });
  await flush();
  const w = m.configWrites.filter(c => c.key === "dashboard.voice_silence_threshold_ms");
  assert.equal(w.length, 1);
  assert.equal(w[0].value, 750);
  assert.equal(typeof w[0].value, "number");
  assert.equal(w[0].scope, "global");
  assert.equal(input().value, "750");

  for (const bad of ["150", "3500", "abc", "500.5", ""]) {
    const before = m.configWrites.length;
    input().value = bad;
    input().dispatchEvent({ type: "change" });
    await flush();
    assert.equal(m.configWrites.length, before, `${JSON.stringify(bad)} must not be written`);
    const err = row().querySelector(".vchunk-err");
    assert.ok(err, `${JSON.stringify(bad)} shows an alert`);
    assert.equal(err.getAttribute("role"), "alert");
    assert.match(err.textContent, /200 to 3000/);
    assert.equal(input().value, bad, "the rejected draft stays visible");
  }

  input().value = "1200";
  input().dispatchEvent({ type: "change" });
  await flush();
  assert.equal(m.configWrites.at(-1).value, 1200);
  assert.equal(row().querySelector(".vchunk-err"), null, "a valid save clears the alert");
});
