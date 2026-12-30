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
      for (const tok of String(str || "").split(/\s+/).filter(Boolean)) this.set.add(tok);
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
      const actual = el.getAttribute(m[1]);
      if (m[2] === undefined ? actual === null : actual !== m[2]) return false;
    }
    return true;
  }

  class FakeNode {
    constructor(tagName) {
      this.tagName = String(tagName || "DIV").toUpperCase();
      this.childNodes = [];
      this.parentElement = null;
      this.attributes = new Map();
      this.listeners = new Map();
      this.classList = new FakeClassList(this);
      this._className = "";
      this._text = "";
      this.hidden = false;
      this.disabled = false;
      this.value = "";
      this.type = "";
      this.id = "";
      this.title = "";
      this.style = {};
      this.dataset = new Proxy({}, {
        get: (_, p) => this.attributes.get("data-" + camelToKebab(p)),
        set: (_, p, v) => { this.attributes.set("data-" + camelToKebab(p), String(v)); return true; }
      });
    }
    get className() { return this._className; }
    set className(v) { this.classList._load(v); }
    get children() { return this.childNodes.filter(c => c instanceof FakeNode && c.tagName !== "#FRAGMENT"); }
    get nextSibling() {
      if (!this.parentElement) return null;
      const idx = this.parentElement.childNodes.indexOf(this);
      return idx >= 0 ? (this.parentElement.childNodes[idx + 1] || null) : null;
    }
    get isConnected() {
      let cur = this;
      while (cur) { if (cur.tagName === "BODY") return true; cur = cur.parentElement; }
      return false;
    }
    get textContent() {
      if (!this.childNodes.length) return this._text;
      return this.childNodes.map(c => typeof c === "string" ? c : c.textContent).join("");
    }
    set textContent(v) {
      this.childNodes = [];
      this._text = v == null ? "" : String(v);
    }
    setAttribute(k, v) {
      if (k === "id") this.id = String(v);
      this.attributes.set(k, String(v));
    }
    getAttribute(k) {
      if (k === "id") return this.id || null;
      return this.attributes.has(k) ? this.attributes.get(k) : null;
    }
    removeAttribute(k) { this.attributes.delete(k); }
    append(...items) {
      for (const item of items) {
        if (item == null || item === false) continue;
        if (item instanceof FakeNode && item.tagName === "#FRAGMENT") {
          this.append(...item.childNodes.slice());
          item.childNodes = [];
          continue;
        }
        if (item instanceof FakeNode) item.parentElement = this;
        this.childNodes.push(item);
      }
    }
    prepend(...items) {
      const flat = [];
      for (const item of items) {
        if (item == null || item === false) continue;
        if (item instanceof FakeNode) item.parentElement = this;
        flat.push(item);
      }
      this.childNodes.unshift(...flat);
    }
    appendChild(item) { this.append(item); return item; }
    replaceChildren(...items) {
      this.childNodes = [];
      this._text = "";
      this.append(...items);
    }
    remove() {
      if (!this.parentElement) return;
      const idx = this.parentElement.childNodes.indexOf(this);
      if (idx >= 0) this.parentElement.childNodes.splice(idx, 1);
      this.parentElement = null;
    }
    addEventListener(ev, fn) {
      if (!this.listeners.has(ev)) this.listeners.set(ev, []);
      this.listeners.get(ev).push(fn);
    }
    dispatchEvent(ev) {
      const event = typeof ev === "string" ? { type: ev } : ev;
      event.target = event.target || this;
      event.preventDefault = event.preventDefault || (() => { event.defaultPrevented = true; });
      event.stopPropagation = event.stopPropagation || (() => { event.propagationStopped = true; });
      for (const fn of (this.listeners.get(event.type) || [])) fn(event);
      return !event.defaultPrevented;
    }
    click() { if (!this.disabled) this.dispatchEvent("click"); }
    focus() { if (this._doc) this._doc.activeElement = this; }
    contains(other) {
      let cur = other;
      while (cur) { if (cur === this) return true; cur = cur.parentElement; }
      return false;
    }
    querySelectorAll(selector) {
      const parts = selector.split(",").map(s => s.trim()).filter(Boolean);
      const out = [];
      const walk = node => {
        for (const c of node.childNodes) {
          if (!(c instanceof FakeNode)) continue;
          if (parts.some(p => matchesSimple(c, p))) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  }

  const doc = {
    body: new FakeNode("BODY"),
    activeElement: null,
    createElement(tag) { const n = new FakeNode(tag); n._doc = doc; return n; },
    createDocumentFragment() { const f = new FakeNode("#FRAGMENT"); f._doc = doc; return f; }
  };
  doc.body._doc = doc;
  return { doc, FakeNode };
}

function makeAccountBinaryEnv({ onFetch } = {}) {
  const { doc } = createFakeDOM();
  const en = readLocale("en");
  const fetchCalls = [];
  const win = {
    document: doc,
    localStorage: { getItem: () => null, setItem: () => {} },
    navigator: {},
    setTimeout: (fn) => { return { fn }; },
    clearTimeout: () => {},
    wsT: (key, ...args) => {
      let s = en[key] || key;
      args.forEach((a, i) => { s = s.replaceAll("{" + i + "}", String(a)); });
      return s;
    },
    fetch: async (url, opts = {}) => {
      const body = opts.body ? JSON.parse(opts.body) : null;
      fetchCalls.push({ url, method: opts.method || "GET", body });
      return onFetch(url, opts, body);
    }
  };
  const ctx = vm.createContext({ window: win, document: doc, fetch: win.fetch, localStorage: win.localStorage, navigator: win.navigator, URL });
  const generatedPicker = path.join(__dirname, "assets", "generated", "harness-binary-picker-classic.mjs");
  assert.ok(fs.existsSync(generatedPicker), "compiled harness-binary-picker-classic.mjs must exist (run node agents-plugin-tool/frontend/build.mjs)");
  vm.runInContext(fs.readFileSync(generatedPicker, "utf8"), ctx, { filename: "harness-binary-picker-classic.mjs" });
  for (const name of [
    "dashboard-settings-account-shared.js",
    "dashboard-settings-account-binary.js",
    "dashboard-settings-account-harness-render.js",
    "dashboard-settings-account-harness.js",
    "dashboard-settings-account-runtime.js",
    "dashboard-settings-account.js"
  ]) {
    vm.runInContext(readAsset(name), ctx, { filename: name });
  }
  const el = (tag, cls, text) => {
    const n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  };
  const button = (cls, text, fn) => {
    const b = el("button", cls, text);
    b.type = "button";
    if (fn) b.addEventListener("click", fn);
    return b;
  };
  const append = (p, ...kids) => { p.append(...kids); return p; };
  const svgIcon = name => { const s = el("span", "svg-icon"); s.dataset.icon = name; return s; };
  return { doc, win, el, button, append, svgIcon, fetchCalls };
}

test("Settings Account Option A picker: visibility when unavailable, D7 options, select/rescan/custom validation/missing_override restore, and catalog sync", async () => {
  let binaryChanges = 0;
  let statusPayload = {
    loopback_peer: true,
    openrouter: { configured: false },
    openai: null,
    openai_ready: false,
    sign_in: { state: "idle" },
    consent_prompt: 0,
    local_keys: [],
    slots: {
      claude: [{ id: "default", label: "Default", kind: "default", active: true, config_dir: "/home/u/.claude" }]
    },
    slot_login_modes: { claude: ["browser"], codex: ["browser"], agy: ["browser"] },
    harness_auth: [
      {
        harness: "claude", label: "Claude Code", available: true,
        configured_override: "", binary_path: "/Users/me/.local/bin/claude", binary_source: "heuristic", version: "1.0.34",
        discovered_binaries: [
          { path: "/Users/me/.local/bin/claude", source: "heuristic", version: "1.0.34", recommended: true },
          { path: "/opt/homebrew/bin/claude", source: "path", version: "1.0.30", recommended: false }
        ]
      },
      {
        harness: "codex", label: "Codex CLI", available: false,
        configured_override: "", binary_path: "", binary_source: "not_found", version: "",
        discovered_binaries: []
      },
      {
        harness: "agy", label: "Antigravity", single_slot: true, available: false,
        configured_override: "/old/bin/agy", binary_path: "", binary_source: "missing_override", version: "",
        discovered_binaries: [{ path: "/Users/me/.local/bin/agy", source: "heuristic", version: "0.4.2", recommended: true }]
      }
    ]
  };

  const env = makeAccountBinaryEnv({
    onFetch: async (url, _opts, body) => {
      if (url === "/api/account/status") {
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload)) };
      }
      if (url === "/api/account/harness-binary/select") {
        if (body.path && body.path.includes("missing")) {
          return { ok: false, status: 422, json: async () => ({ error: "binary_path_invalid", message: "file not found" }) };
        }
        const entry = statusPayload.harness_auth.find(h => h.harness === body.harness);
        if (body.path === "") {
          entry.configured_override = "";
          entry.binary_path = entry.discovered_binaries[0]?.path || "";
          entry.binary_source = entry.discovered_binaries[0]?.source || "not_found";
          entry.version = entry.discovered_binaries[0]?.version || "";
          entry.available = !!entry.binary_path;
        } else {
          entry.configured_override = body.path;
          entry.binary_path = body.path;
          entry.binary_source = "explicit";
          entry.available = true;
        }
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload)) };
      }
      if (url === "/api/account/harness-binary/rescan") {
        const codex = statusPayload.harness_auth.find(h => h.harness === "codex");
        codex.available = true;
        codex.binary_path = "/opt/homebrew/bin/codex";
        codex.binary_source = "path";
        codex.version = "0.91.0";
        codex.discovered_binaries = [{ path: "/opt/homebrew/bin/codex", source: "path", version: "0.91.0", recommended: true }];
        return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(statusPayload)) };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });

  const ctrl = env.win.WsSettingsAccount.create({
    el: env.el, button: env.button, append: env.append, svgIcon: env.svgIcon,
    request: async () => ({ entries: [{ key: "agent.werk_endpoints", value: "{}" }] }),
    showTiers: () => {}, onChange: () => {},
    onBinaryChange: () => { binaryChanges += 1; },
    endpointSpec: { label: "js.settings.key.agent.werk_endpoints.label", description: "js.settings.key.agent.werk_endpoints.description" },
    openVoice: () => {}, isVoiceOpenRouterShared: () => false
  });
  env.doc.body.append(ctrl.panel);
  await ctrl.refreshStatus();

  // 1. All 3 cards visible even when Codex (not_found, no slots) and AgY (missing_override) are unavailable.
  assert.ok(ctrl.panel.querySelector('[data-account-row="slots-claude"]'), "claude card visible");
  assert.ok(ctrl.panel.querySelector('[data-account-row="slots-codex"]'), "unavailable codex card visible");
  assert.ok(ctrl.panel.querySelector('[data-account-row="slots-agy"]'), "missing_override agy card visible");

  // 2. Claude dropdown has Auto, D7 recommended-only-when-true candidates, and custom sentinel.
  const claudeSel = ctrl.panel.querySelector('[data-binary-select="claude"]');
  const optLabels = claudeSel.children.map(o => o.textContent);
  assert.equal(optLabels[0], "Auto (priority order)");
  assert.match(optLabels[1], /Auto-detected · Recommended · 1\.0\.34/);
  assert.doesNotMatch(optLabels[2], /Recommended/);
  assert.match(optLabels[2], /PATH · 1\.0\.30/);
  assert.equal(optLabels[3], "Enter custom path…");

  // 3. Selecting a discovered candidate calls /harness-binary/select and notifies catalog sync.
  claudeSel.value = "/opt/homebrew/bin/claude";
  claudeSel.dispatchEvent("change");
  await new Promise(r => setImmediate(r));
  const selectCall = env.fetchCalls.find(c => c.url === "/api/account/harness-binary/select");
  assert.deepEqual(selectCall.body, { harness: "claude", path: "/opt/homebrew/bin/claude" });
  assert.equal(binaryChanges, 1, "onBinaryChange fired to sync Settings catalog");
  assert.equal(ctrl.panel.querySelector('[data-binary-picker="claude"]').dataset.binaryState, "explicit");

  // 4. Missing override on AgY shows amber .is-broken box, warning, and Restore Auto button.
  const agyBox = ctrl.panel.querySelector('[data-binary-picker="agy"]');
  assert.ok(agyBox.classList.contains("is-broken"), "missing_override uses amber broken styling");
  assert.ok(ctrl.panel.querySelector('[data-binary-missing-warn="agy"]'), "missing_override warning displayed");
  ctrl.panel.querySelector('[data-binary-restore-auto="agy"]').click();
  await new Promise(r => setImmediate(r));
  assert.equal(ctrl.panel.querySelector('[data-binary-picker="agy"]').dataset.binaryState, "auto");
  assert.equal(ctrl.panel.querySelector('[data-binary-restore-auto="agy"]'), null, "Restore Auto disappears once restored");

  // 5. Rescan discovers previously missing Codex without reload.
  ctrl.panel.querySelector('[data-binary-rescan="codex"]').click();
  await new Promise(r => setImmediate(r));
  assert.equal(ctrl.panel.querySelector('[data-binary-picker="codex"]').dataset.binaryState, "auto");
  assert.match(ctrl.panel.querySelector('[data-binary-picker="codex"]').textContent, /\/opt\/homebrew\/bin\/codex/);

  // 6. Custom path inline toggle validates relative paths locally and surfaces HTTP 422 server errors inline.
  ctrl.panel.querySelector('[data-binary-custom-toggle="codex"]').click();
  const input = ctrl.panel.querySelector('[data-binary-custom-input="codex"]');
  const form = ctrl.panel.querySelector('[data-binary-custom-form="codex"]');
  const beforeCalls = env.fetchCalls.length;
  input.value = "relative/codex";
  input.dispatchEvent("input");
  form.dispatchEvent("submit");
  assert.equal(env.fetchCalls.length, beforeCalls, "relative path rejected client-side without POST");
  assert.match(ctrl.panel.querySelector('[data-binary-error="codex"]').textContent, /absolute path/i);

  const input2 = ctrl.panel.querySelector('[data-binary-custom-input="codex"]');
  const form2 = ctrl.panel.querySelector('[data-binary-custom-form="codex"]');
  input2.value = "/nonexistent/missing/codex";
  input2.dispatchEvent("input");
  form2.dispatchEvent("submit");
  await new Promise(r => setImmediate(r));
  assert.match(ctrl.panel.querySelector('[data-binary-error="codex"]').textContent, /Invalid binary path.*file not found/);

  ctrl.destroy();
});

test("Settings Account applies provider install status without the optional installer bundle", async () => {
  const env = makeAccountBinaryEnv({
    onFetch: async () => ({ ok: true, status: 200, json: async () => ({
      loopback_peer: true,
      sign_in: { state: "idle" },
      local_keys: [],
      slots: {},
      harness_auth: [{
        harness: "codex", label: "Codex CLI", available: false,
        configured_override: "", binary_path: "", binary_source: "not_found", version: "",
        discovered_binaries: [],
        install: { can_run: true, host_os: "linux", shell: "sh", command: "fake-install" }
      }]
    }) })
  });
  assert.equal(env.win.WsHarnessInstall, undefined);
  const ctrl = env.win.WsSettingsAccount.create({
    el: env.el, button: env.button, append: env.append, svgIcon: env.svgIcon,
    request: async () => ({ entries: [] }),
    showTiers: () => {}, onChange: () => {}, onBinaryChange: () => {},
    endpointSpec: { label: "js.settings.key.agent.werk_endpoints.label", description: "js.settings.key.agent.werk_endpoints.description" },
    openVoice: () => {}, isVoiceOpenRouterShared: () => false
  });
  env.doc.body.append(ctrl.panel);
  await ctrl.refreshStatus();

  assert.doesNotMatch(ctrl.panel.textContent, new RegExp(readLocale("en")["js.settings.account.status_failed"]));
  assert.ok(ctrl.panel.querySelector('[data-binary-picker="codex"]'), "binary picker stays rendered");
  assert.ok(ctrl.panel.querySelector('[data-binary-rescan="codex"]'), "rescan stays available");
  ctrl.destroy();
});

test("Onboarding harness step renders missing_override distinct from missing, shows resolved binary info, and rescans via POST", async () => {
  const { doc } = createFakeDOM();
  const en = readLocale("en");
  const win = { document: doc };
  const ctx = vm.createContext({ window: win, document: doc, setInterval: () => 1, clearInterval: () => {} });
  vm.runInContext(readAsset("dashboard-onboarding-harness.js"), ctx, { filename: "dashboard-onboarding-harness.js" });

  let rescanned = false;
  const opened = [];
  const posts = [];
  const el = (tag, cls, text) => { const n = doc.createElement(tag); if (cls) n.className = cls; if (text !== undefined) n.textContent = text; return n; };
  const button = (cls, text, fn) => { const b = el("button", cls, text); b.type = "button"; if (fn) b.addEventListener("click", fn); return b; };
  const host = el("div");
  doc.body.append(host);

  const ctrl = win.WsOnboarding.harness.mount({
    t: (k, ...args) => { let s = en[k] || k; args.forEach((a, i) => { s = s.replaceAll("{" + i + "}", String(a)); }); return s; },
    el, button, state: {},
    openSettings: url => opened.push(url),
    api: async url => {
      if (url === "/support/choices") {
        return {
          ok: true,
          data: {
            harnesses: [
              { harness: "claude", available: true, lead: true },
              { harness: "codex", available: rescanned },
              { harness: "agy", available: false, error: "configured path missing" }
            ]
          }
        };
      }
      return {
        ok: true,
        data: {
          harness_auth: [
            { harness: "claude", available: true, binary_path: "/Users/me/.local/bin/claude", binary_source: "heuristic", version: "1.0.34" },
            { harness: "codex", available: rescanned, binary_path: rescanned ? "/opt/homebrew/bin/codex" : "", binary_source: rescanned ? "path" : "not_found", version: rescanned ? "0.91.0" : "" },
            { harness: "agy", available: false, configured_override: "/bad/agy", binary_source: "missing_override" }
          ],
          pi_runtime: { installed: true, version: "0.60.0" }
        }
      };
    },
    postJson: async (url, body) => {
      posts.push({ url, body });
      if (url === "/api/account/harness-binary/rescan") rescanned = true;
      return { ok: true, status: 200, data: {} };
    }
  }, host);

  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));

  const agyCard = host.querySelector('.wob-card[data-harness="agy"]');
  assert.equal(agyCard.getAttribute("data-state"), "missing_override");
  assert.match(agyCard.textContent, /Missing path/);
  assert.match(agyCard.textContent, /\/bad\/agy/);
  agyCard.querySelector('[data-onboarding-open-account="agy"]').click();
  assert.deepEqual(opened, ["/settings?section=account&provider=agy"]);

  const claudeCard = host.querySelector('.wob-card[data-harness="claude"]');
  assert.equal(claudeCard.getAttribute("data-state"), "ready");
  assert.match(claudeCard.querySelector(".wob-found").textContent, /\/Users\/me\/\.local\/bin\/claude/);
  assert.match(claudeCard.querySelector(".wob-found").textContent, /Auto-detected/);

  const codexCardBefore = host.querySelector('.wob-card[data-harness="codex"]');
  assert.equal(codexCardBefore.getAttribute("data-state"), "missing");
  codexCardBefore.querySelector('[data-onboarding-rescan="codex"]').click();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));

  assert.equal(posts[0].url, "/api/account/harness-binary/rescan");
  assert.equal(host.querySelector('.wob-card[data-harness="codex"]').getAttribute("data-state"), "ready");
  assert.equal(host.querySelector("[data-onboarding-rescan-status]").getAttribute("data-onboarding-rescan-status"), "ok");

  ctrl.dispose();
});

test("pages.go loads compiled TS binary picker ahead of classic fragment without duplicating pure logic, and all touched assets stay under 40960 bytes with LF endings", () => {
  const pagesGo = fs.readFileSync(path.join(__dirname, "pages.go"), "utf8");
  const bundlesGo = fs.readFileSync(path.join(__dirname, "script_bundles.go"), "utf8");
  const sharedIdx = bundlesGo.indexOf("dashboard-settings-account-shared.js");
  const genIdx = bundlesGo.indexOf("harnessBinaryPickerModule", sharedIdx);
  const binaryIdx = bundlesGo.indexOf("dashboard-settings-account-binary.js");
  const harnessRenderIdx = bundlesGo.indexOf("dashboard-settings-account-harness-render.js");
  const harnessIdx = bundlesGo.indexOf("dashboard-settings-account-harness.js");
  assert.ok(sharedIdx > 0 && genIdx > sharedIdx && binaryIdx > genIdx && harnessRenderIdx > binaryIdx && harnessIdx > harnessRenderIdx);
  assert.match(pagesGo, /const harnessBinaryPickerModule = "harness-binary-picker-classic\.mjs"/);

  const binarySrc = readAsset("dashboard-settings-account-binary.js");
  assert.match(binarySrc, /window\.WsHarnessBinaryPicker/);
  assert.doesNotMatch(binarySrc, /function isAbsolutePath\(/);
  assert.doesNotMatch(binarySrc, /const SOURCE_KEY =/);

  for (const name of [
    "dashboard-settings-account-shared.js",
    "dashboard-settings-account-binary.js",
    "dashboard-settings-account-harness-render.js",
    "dashboard-settings-account-harness.js",
    "dashboard-settings-account.js",
    "dashboard-settings-account.css",
    "dashboard-onboarding-harness.js",
    "dashboard-onboarding.css"
  ]) {
    const raw = fs.readFileSync(path.join(__dirname, "assets", name));
    assert.ok(raw.length < 40960, `${name} is ${raw.length} bytes (limit 40960)`);
    assert.equal(raw.includes("\r\n"), false, `${name} must use LF line endings`);
  }
});
