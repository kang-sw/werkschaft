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

const { createFakeDOM } = require("./frontend-fake-dom.testutil.js");

function makeEnv(opts = {}) {
  const { doc } = createFakeDOM();
  const en = readLocale("en");
  const timers = [];
  const winListeners = Object.create(null);
  const calls = [];
  const sources = [];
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
    calls.push({ path: pathName, method: options.method || "GET", body });
    const route = routes[pathName];
    const out = route ? await route(body) : {};
    if (out && out.__error) return { ok: false, status: out.__status || 400, json: async () => ({ error: out.__error }) };
    return { ok: true, status: 200, json: async () => out };
  };
  const ctx = vm.createContext({
    window: win, document: doc, fetch: fetchImpl, URL, Date, Uint8Array, atob: globalThis.atob,
    location: { protocol: "http:", host: "127.0.0.1:4123" },
    setTimeout: win.setTimeout, clearTimeout: win.clearTimeout,
    navigator: { clipboard: { writeText: async () => {} } }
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
  return { doc, win, el, button, append, svgIcon, t, h, uiCtx, state, calls, sources, timers, winListeners };
}

const tick = async (n = 4) => { for (let i = 0; i < n; i++) await new Promise(r => setImmediate(r)); };
const catalog = JSON.parse(fs.readFileSync(path.join(__dirname, "pi_providers.json"), "utf8"));
const sizeOf = name => Buffer.byteLength(readAsset(name));
const body = env => env.doc.body;

test("native login sources stay inside their size budgets, never log, and pages.go loads them in order", () => {
  const budgets = {
    "dashboard-settings-account-pirpc-pty.js": 20 * 1024,
    "dashboard-settings-account-pirpc-picker.js": 18 * 1024,
    "dashboard-settings-account-pirpc-native.js": 28 * 1024,
    "dashboard-settings-account-pirpc.js": 30 * 1024,
    "dashboard-settings-account-native.css": 10 * 1024
  };
  for (const [name, max] of Object.entries(budgets)) assert.ok(sizeOf(name) < max, `${name} is ${sizeOf(name)} bytes; budget ${max}`);
  for (const name of Object.keys(budgets).filter(n => n.endsWith(".js"))) {
    const src = readAsset(name);
    assert.doesNotMatch(src, /console\./, `${name} must not log`);
    assert.doesNotMatch(src, /localStorage|sessionStorage/, `${name} must not persist state`);
  }
  assert.ok(!/\binnerHTML\b/.test(readAsset("dashboard-settings-account-pirpc-native.js")), "provider text must never be parsed as HTML");
  const pagesGo = fs.readFileSync(path.join(__dirname, "pages.go"), "utf8");
  const order = ["pirpc-pty.js", "pirpc-picker.js", "pirpc-native.js", "pirpc.js", "dashboard-settings-account.js"].map(n => pagesGo.indexOf("dashboard-settings-account" + (n.startsWith("dashboard") ? n.slice("dashboard-settings-account".length) : "-" + n)));
  assert.ok(order.every(i => i > 0) && order.every((i, k) => k === 0 || i > order[k - 1]), `pages.go script order: ${order}`);
  assert.ok(pagesGo.indexOf("dashboard-settings-account-native.css") > pagesGo.indexOf("dashboard-settings-account.css"));
  const css = readAsset("dashboard-settings-account-native.css");
  assert.doesNotMatch(css, /:has\(/);
  assert.doesNotMatch(css, /border:\s*1px/, "borderless tonal surfaces");
});

test("every i18n key the native login modules use exists in all 11 locale tables with matching placeholders", () => {
  const files = ["dashboard-settings-account-pirpc-picker.js", "dashboard-settings-account-pirpc-native.js", "dashboard-settings-account-pirpc.js"];
  const keys = new Set();
  for (const f of files) for (const m of readAsset(f).matchAll(/"(js\.settings\.account\.pi_native_[a-z_]+)"/g)) keys.add(m[1]);
  assert.ok(keys.size >= 30, `only ${keys.size} native keys found`);
  const locales = fs.readdirSync(path.join(__dirname, "..", "wsi18n", "tables")).filter(n => n.endsWith(".json")).map(n => n.slice(0, -5));
  assert.equal(locales.length, 11);
  const en = readLocale("en");
  for (const loc of locales) {
    const tbl = readLocale(loc);
    for (const k of keys) {
      assert.ok(typeof tbl[k] === "string" && tbl[k].trim(), `${loc} lacks ${k}`);
      assert.deepEqual(tbl[k].match(/\{\d\}/g) || [], en[k].match(/\{\d\}/g) || [], `${loc} ${k} placeholders`);
    }
  }
});

test("picker lists all 43 catalog providers with method pills, filters by search, and flags authenticated providers", async () => {
  const env = makeEnv({ routes: { "pi/providers": () => ({ version: "1.5.2", providers: catalog.providers, slots: { work: [{ id: "anthropic", type: "oauth" }] } }) } });
  const picker = env.win.WsSettingsAccountPiPicker.create(env.uiCtx);
  const picked = [];
  const opener = env.button("", "opener");
  env.doc.body.append(opener);
  picker.open({ slotId: "work", slotLabel: "Work Pi", opener, onPick: (sel, o) => picked.push({ sel, o }) });
  await tick();
  const dlg = body(env).querySelector("[data-pi-picker]");
  assert.ok(dlg && picker.isOpen());
  assert.equal(dlg.querySelectorAll(".acc-pk-row").length, 43);
  assert.equal(dlg.querySelectorAll(".acc-pk-pill.oauth").length, 9);
  assert.equal(dlg.querySelectorAll(".acc-pk-pill.key").length, 42);
  assert.equal(dlg.querySelectorAll('[data-pi-method="oauth"]').length, 9);
  assert.equal(dlg.querySelectorAll('[data-pi-method="api_key"]').length, 42);
  assert.equal(dlg.querySelectorAll("[data-pi-authenticated]").length, 1);
  assert.equal(dlg.querySelector('[data-pi-provider="anthropic"] [data-pi-authenticated]').getAttribute("data-pi-authenticated"), "oauth");
  assert.equal(dlg.querySelector('[data-pi-provider="openai-codex"] [data-pi-method="api_key"]'), null, "OAuth-only provider offers no API key");
  assert.match(dlg.querySelector('[data-pi-provider="openai"] [data-pi-method="oauth"]').textContent, /Sign in with ChatGPT/);
  assert.match(dlg.textContent, /Work Pi/);

  const search = dlg.querySelector("[data-pi-picker-search]");
  search.value = "BEDROCK";
  search.dispatchEvent({ type: "input" });
  assert.deepEqual(dlg.querySelectorAll(".acc-pk-row").map(r => r.getAttribute("data-pi-provider")), ["amazon-bedrock"]);
  search.value = "zzz-none";
  search.dispatchEvent({ type: "input" });
  assert.equal(dlg.querySelectorAll(".acc-pk-row").length, 0);
  const emptyNote = dlg.querySelectorAll(".acc-nat-note").find(n => /No providers match|match/i.test(n.textContent) && !n.hidden);
  assert.ok(emptyNote, "an empty search result shows the no-match note");
  search.value = "";
  search.dispatchEvent({ type: "input" });
  assert.equal(dlg.querySelectorAll(".acc-pk-row").length, 43);

  dlg.querySelector('[data-pi-provider="deepseek"] [data-pi-method="api_key"]').click();
  assert.equal(picked.length, 1);
  assert.deepEqual({ ...picked[0].sel }, { provider: "deepseek", providerName: picked[0].sel.providerName, method: "api_key", label: "", slotId: "work", slotLabel: "Work Pi" });
  assert.equal(picked[0].o, opener);
  assert.equal(body(env).querySelector("[data-pi-picker]"), null, "picking closes the picker");
});

test("picker validates the new-account label, closes on Escape restoring focus, and reports load failures", async () => {
  const env = makeEnv({ routes: { "pi/providers": () => ({ providers: catalog.providers, slots: {} }) } });
  const picker = env.win.WsSettingsAccountPiPicker.create(env.uiCtx);
  const opener = env.button("", "opener");
  env.doc.body.append(opener);
  const picked = [];
  picker.open({ askLabel: true, label: "Draft", opener, onPick: sel => picked.push(sel) });
  await tick();
  const dlg = body(env).querySelector("[data-pi-picker]");
  const labelInp = dlg.querySelector("[data-pi-picker-label]");
  assert.equal(labelInp.value, "Draft");
  labelInp.value = "x".repeat(81);
  dlg.querySelector('[data-pi-provider="openai"] [data-pi-method="api_key"]').click();
  assert.equal(picked.length, 0, "an over-long label blocks the pick");
  assert.equal(dlg.querySelector(".acc-nat-err").hidden, false);
  labelInp.value = "  Team Pi  ";
  dlg.querySelector('[data-pi-provider="openai"] [data-pi-method="api_key"]').click();
  assert.equal(picked[0].label, "Team Pi");
  assert.equal(picked[0].slotId, "");

  picker.open({ opener, onPick: () => {} });
  env.doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(body(env).querySelector("[data-pi-picker]"), null);
  assert.equal(env.doc.activeElement, opener);

  const failing = makeEnv({ routes: { "pi/providers": () => ({ __error: "runtime_unavailable", __status: 503 }) } });
  const p2 = failing.win.WsSettingsAccountPiPicker.create(failing.uiCtx);
  p2.open({ onPick: () => {} });
  await tick();
  const err = failing.doc.body.querySelector("[data-pi-picker] .acc-nat-err");
  assert.equal(err.hidden, false);
  assert.match(err.textContent, /Managed Pi runtime is unavailable/);
});

async function startNative(env, sel, startBody) {
  const native = env.win.WsSettingsAccountPiNative.create(env.uiCtx);
  const opener = env.button("", "opener");
  env.doc.body.append(opener);
  await native.start(Object.assign({ provider: "deepseek", providerName: "DeepSeek", method: "api_key", label: "", slotId: "", slotLabel: "" }, sel), opener);
  await tick();
  return { native, opener, es: env.sources[env.sources.length - 1] };
}
const startRoute = (extra = {}) => body => Object.assign({ attempt: "att-1", slot_id: body.slot_id || "new-1", label: "New", existing: !!body.slot_id, events_path: "/api/account/pi/native-login/events?attempt=att-1" }, extra);

test("native API-key flow: secret prompt posts once, never lingers in the DOM, and done closes the modal", async () => {
  const SECRET = "sk-live-ABCDEF-123456";
  const env = makeEnv({ routes: { "pi/native-login/start": startRoute(), "pi/native-login/respond": () => ({ ok: true }) } });
  const { es, opener } = await startNative(env, { label: "Work Pi" });
  assert.deepEqual(env.calls[0], { path: "pi/native-login/start", method: "POST", body: { provider: "deepseek", method: "api_key", label: "Work Pi" } });
  assert.equal(es.url, "/api/account/pi/native-login/events?attempt=att-1");
  es.emit("hello", { attempt: "att-1", provider: "deepseek", method: "api_key", slot_id: "new-1", label: "Work Pi", existing: false });
  es.emit("prompt", { prompt_id: "p1", kind: "secret", message: "Enter DeepSeek API key" });
  const input = body(env).querySelector('[data-pi-native-input="secret"]');
  assert.equal(input.type, "password");
  assert.equal(input.autocomplete, "off");
  assert.match(body(env).querySelector("[data-pi-native-prompt]").textContent, /Enter DeepSeek API key/);

  const form = body(env).querySelector("[data-pi-native-prompt]");
  input.value = "   ";
  form.dispatchEvent({ type: "submit" });
  await tick();
  assert.equal(env.calls.filter(c => c.path === "pi/native-login/respond").length, 0, "blank secret is not sent");
  input.value = SECRET;
  form.dispatchEvent({ type: "submit" });
  form.dispatchEvent({ type: "submit" });
  await tick();
  const responds = env.calls.filter(c => c.path === "pi/native-login/respond");
  assert.equal(responds.length, 1, "double submit must send once");
  assert.deepEqual(responds[0].body, { attempt: "att-1", prompt_id: "p1", value: SECRET });
  assert.equal(body(env).querySelector("[data-pi-native-input]"), null, "prompt is removed after the answer is accepted");
  assert.ok(!JSON.stringify(body(env).textContent).includes(SECRET), "secret must not stay in page text");
  assert.ok(!JSON.stringify(env.sources.map(s => s.url)).includes(SECRET));

  es.emit("done", { slot_id: "new-1", label: "Work Pi", providers: [{ id: "deepseek", type: "api_key" }] });
  await tick();
  assert.equal(body(env).querySelector("[data-pi-native-modal]"), null, "done closes the modal");
  assert.equal(es.closed, true);
  assert.equal(env.state.invalidated, 1);
  assert.ok(env.state.refreshed >= 1);
  assert.equal(env.doc.activeElement, opener);
});

test("native OAuth flow: auth link, unsafe URL guard, manual_code auto-dismiss on prompt_cancel, progress, done", async () => {
  const env = makeEnv({ routes: { "pi/native-login/start": startRoute() } });
  const { es } = await startNative(env, { provider: "anthropic", providerName: "Anthropic", method: "oauth", slotId: "work", slotLabel: "Work Pi" });
  assert.deepEqual(env.calls[0].body, { provider: "anthropic", method: "oauth", slot_id: "work" });
  es.emit("auth_url", { url: "https://example.test/auth?x=1&y=2", instructions: "Sign in to continue" });
  const open = body(env).querySelector("[data-pi-native-open]");
  assert.equal(open.href, "https://example.test/auth?x=1&y=2");
  assert.equal(open.rel, "noopener noreferrer");
  assert.equal(open.target, "_blank");
  assert.match(body(env).querySelector("[data-pi-native-auth]").textContent, /Sign in to continue/);
  es.emit("prompt", { prompt_id: "p1", kind: "manual_code", message: "Paste the authorization code" });
  assert.ok(body(env).querySelector('[data-pi-native-input="manual_code"]'));
  es.emit("progress", { message: "Waiting for browser callback..." });
  assert.match(body(env).querySelector(".acc-nat-progress").textContent, /Waiting for browser callback/);
  es.emit("prompt_cancel", { prompt_id: "other" });
  assert.ok(body(env).querySelector("[data-pi-native-prompt]"), "a cancel for another prompt keeps the form");
  es.emit("prompt_cancel", { prompt_id: "p1" });
  assert.equal(body(env).querySelector("[data-pi-native-prompt]"), null, "manual_code auto-dismisses when the browser callback wins");
  es.emit("auth_url", { url: "javascript:alert(1)" });
  assert.equal(body(env).querySelector("[data-pi-native-open]"), null, "a non-http(s) URL is never made clickable");
  es.emit("done", { slot_id: "work", label: "Work Pi", providers: [] });
  await tick();
  assert.equal(body(env).querySelector("[data-pi-native-modal]"), null);
});

test("native device_code, info links, select and text prompts", async () => {
  const env = makeEnv({ routes: { "pi/native-login/start": startRoute(), "pi/native-login/respond": () => ({ ok: true }) } });
  const { es } = await startNative(env, { provider: "github-copilot", providerName: "GitHub Copilot", method: "oauth" });
  es.emit("device_code", { userCode: "ABCD-1234", verificationUri: "https://example.test/device", intervalSeconds: 5 });
  assert.equal(body(env).querySelector("[data-pi-native-code]").textContent, "ABCD-1234");
  assert.equal(body(env).querySelector("[data-pi-native-device] [data-pi-native-open]").href, "https://example.test/device");
  es.emit("info", { message: "Docs available", links: [{ label: "Docs", url: "https://docs.example.test/a" }] });
  assert.match(body(env).querySelector(".acc-nat-modal").textContent, /Docs available/);
  assert.equal(body(env).querySelectorAll("[data-pi-native-open]").length, 2);

  es.emit("prompt", { prompt_id: "p1", kind: "select", message: "Choose a mode", options: [{ id: "bearer", label: "Bearer token", description: "paste a token" }, { id: "chain", label: "Credential chain" }] });
  const opts = body(env).querySelectorAll("[data-pi-option]");
  assert.deepEqual(opts.map(o => o.getAttribute("data-pi-option")), ["bearer", "chain"]);
  assert.match(opts[0].textContent, /paste a token/);
  opts[0].click();
  await tick();
  assert.deepEqual(env.calls.find(c => c.path === "pi/native-login/respond").body, { attempt: "att-1", prompt_id: "p1", value: "bearer" });
  assert.equal(body(env).querySelector("[data-pi-native-prompt]"), null);

  es.emit("prompt", { prompt_id: "p2", kind: "text", message: "Enterprise URL", placeholder: "blank for github.com" });
  const text = body(env).querySelector('[data-pi-native-input="text"]');
  assert.equal(text.type, "text");
  assert.equal(text.placeholder, "blank for github.com");
  text.value = "";
  body(env).querySelector("[data-pi-native-prompt]").dispatchEvent({ type: "submit" });
  await tick();
  const sent = env.calls.filter(c => c.path === "pi/native-login/respond");
  assert.deepEqual(sent[1].body, { attempt: "att-1", prompt_id: "p2", value: "" }, "an empty text answer is valid");
});

test("native errors: failure pill, localized message, stale prompt, retry on respond failure, stream loss", async () => {
  const env = makeEnv({ routes: {
    "pi/native-login/start": startRoute(),
    "pi/native-login/respond": () => (env.respondError ? { __error: env.respondError, __status: 409 } : { ok: true })
  } });
  const { es } = await startNative(env, {});
  es.emitBare("error"); // the browser's own connection event carries no data and must be ignored
  assert.ok(body(env).querySelector("[data-pi-native-modal]"));
  es.emit("prompt", { prompt_id: "p1", kind: "text", message: "Name" });
  const text = body(env).querySelector('[data-pi-native-input="text"]');
  text.value = "abc";
  env.respondError = "invalid_value";
  body(env).querySelector("[data-pi-native-prompt]").dispatchEvent({ type: "submit" });
  await tick();
  assert.ok(body(env).querySelector("[data-pi-native-prompt]"), "the form stays after a failed respond");
  assert.equal(text.disabled, false, "controls re-enable so the user can retry");
  assert.equal(body(env).querySelector(".acc-nat-err").hidden, false);
  env.respondError = "prompt_not_active";
  body(env).querySelector("[data-pi-native-prompt]").dispatchEvent({ type: "submit" });
  await tick();
  assert.equal(body(env).querySelector("[data-pi-native-prompt]"), null, "a stale prompt is dropped");

  es.emit("error", { code: "unsafe_url", message: "unsafe" });
  await tick();
  assert.match(body(env).querySelector(".acc-nat-err").textContent, /not safe to open/);
  assert.equal(body(env).querySelector("[data-pi-native-cancel]").hidden, true);
  assert.equal(body(env).querySelector("[data-pi-native-close]").hidden, false);
  assert.equal(es.closed, true);
  body(env).querySelector("[data-pi-native-close]").click();
  assert.equal(body(env).querySelector("[data-pi-native-modal]"), null);
  assert.equal(env.state.invalidated, 0, "a failure does not invalidate model choices");

  const lost = makeEnv({ routes: { "pi/native-login/start": startRoute() } });
  const second = await startNative(lost, {});
  second.es.readyState = 0;
  second.es.onerror();
  assert.ok(lost.doc.body.querySelector("[data-pi-native-modal]"), "a reconnecting stream keeps the modal");
  second.es.readyState = 2;
  second.es.onerror();
  assert.match(lost.doc.body.querySelector(".acc-nat-err").textContent, /Lost connection/);

  const rejected = makeEnv({ routes: { "pi/native-login/start": () => ({ __error: "login_in_progress", __status: 409 }) } });
  await startNative(rejected, {});
  assert.match(rejected.doc.body.querySelector(".acc-nat-err").textContent, /already running/);
  assert.equal(rejected.sources.length, 0, "no stream is opened when start fails");
});

test("native cancel posts the attempt, closes the stream, and a cancel before the start response is still delivered", async () => {
  const env = makeEnv({ routes: { "pi/native-login/start": startRoute(), "pi/native-login/cancel": () => ({ state: "cancelled" }) } });
  const { native, es, opener } = await startNative(env, {});
  assert.equal(native.isRunning(), true);
  body(env).querySelector("[data-pi-native-cancel]").click();
  await tick();
  assert.deepEqual(env.calls.find(c => c.path === "pi/native-login/cancel").body, { attempt: "att-1" });
  assert.equal(es.closed, true);
  assert.equal(body(env).querySelector("[data-pi-native-modal]"), null);
  assert.equal(native.isRunning(), false);
  assert.equal(env.doc.activeElement, opener);

  let release;
  const gate = new Promise(r => { release = r; });
  const slow = makeEnv({ routes: { "pi/native-login/start": async b => { await gate; return startRoute()(b); }, "pi/native-login/cancel": () => ({ state: "cancelled" }) } });
  const n2 = slow.win.WsSettingsAccountPiNative.create(slow.uiCtx);
  const pending = n2.start({ provider: "deepseek", providerName: "DeepSeek", method: "api_key" }, null);
  await tick();
  slow.doc.dispatchEvent({ type: "keydown", key: "Escape" });
  await tick();
  assert.equal(body(slow).querySelector("[data-pi-native-modal]"), null, "Escape closes the modal immediately");
  release();
  await pending;
  await tick();
  assert.equal(slow.sources.length, 0, "no stream opens after cancel");
  assert.deepEqual(slow.calls.find(c => c.path === "pi/native-login/cancel").body, { attempt: "att-1" });
});

function makePiGroup(env, status) {
  const nav = { status };
  const ctx = Object.assign({ nav, refreshStatus: async () => { env.state.refreshed++; } }, { el: env.el, append: env.append, t: env.t, h: env.h, accountRequest: env.win.WsSettingsAccountShared.accountRequest });
  const pirpc = env.win.WsSettingsAccountPiRPC.create(ctx);
  env.doc.body.append(pirpc.element);
  pirpc.render();
  return { nav, pirpc };
}
const piStatus = () => ({
  loopback_peer: true,
  pi_runtime: { installed: true, version: "1.5.2", installing: false, error: "" },
  slots: { "pi-rpc": [
    { id: "default", harness: "pi-rpc", active: true, pi_providers: [{ id: "openai", type: "oauth" }, { id: "deepseek", type: "api_key" }] },
    { id: "work", harness: "pi-rpc", label: "Work Pi", managed: true, config_dir: "/slots/work" }
  ] }
});
function triggerHold(env, btn) {
  btn.dispatchEvent({ type: "keydown", key: " " });
  const holdTimer = env.timers.filter(x => !x.cleared && x.ms === 1500).at(-1);
  assert.ok(holdTimer, "expected the 1500ms hold timer");
  holdTimer.fn();
  env.win.dispatchEvent({ type: "keyup", key: " " });
}

test("Pi slot cards show provider pills, native Sign In primary, Terminal Login fallback, and hold-to-logout", async () => {
  const env = makeEnv({ routes: {
    "pi/providers": () => ({ providers: catalog.providers, slots: { default: [{ id: "openai", type: "oauth" }] } }),
    "pi/native-login/start": startRoute(),
    "pi/native-login/logout": () => ({ ok: true, slot_id: "default", providers: [{ id: "deepseek", type: "api_key" }] })
  } });
  env.doc.documentElement.setAttribute("data-term", "xterm.js");
  const { pirpc } = makePiGroup(env, piStatus());
  const root = pirpc.element;
  const chips = root.querySelectorAll('[data-pi-providers="default"] .acc-pv');
  assert.deepEqual(chips.map(c => c.getAttribute("data-pi-provider") + ":" + c.getAttribute("data-pi-type")), ["openai:oauth", "deepseek:api_key"]);
  assert.match(root.querySelector('[data-pi-providers="default"]').textContent, /OAuth/);
  assert.match(root.querySelector('[data-pi-providers="work"]').textContent, /No providers signed in/);
  const signin = root.querySelector('[data-pi-slot-signin="default"]');
  const term = root.querySelector('[data-pi-slot-login="default"]');
  assert.match(signin.textContent, /Sign In \/ Add Provider/);
  assert.ok(signin.classList.contains("pri"));
  assert.match(term.textContent, /Terminal Login \(Fallback\)/);
  assert.ok(!term.classList.contains("pri"));

  signin.click();
  await tick();
  assert.ok(body(env).querySelector("[data-pi-picker]"), "Sign In opens the provider picker");
  assert.equal(body(env).querySelector('[data-pi-provider="openai"] [data-pi-authenticated]').getAttribute("data-pi-authenticated"), "oauth");
  body(env).querySelector('[data-pi-provider="anthropic"] [data-pi-method="oauth"]').click();
  await tick();
  assert.deepEqual(env.calls.find(c => c.path === "pi/native-login/start").body, { provider: "anthropic", method: "oauth", slot_id: "default" });
  assert.ok(body(env).querySelector("[data-pi-native-modal]"));
  assert.equal(root.querySelector('[data-pi-slot-signin="default"]').disabled, true, "sign-in is disabled while a native login runs");
  body(env).querySelector("[data-pi-native-cancel]").click();
  await tick();

  triggerHold(env, root.querySelector('[data-pi-logout="default:openai"]'));
  await tick();
  assert.deepEqual(env.calls.find(c => c.path === "pi/native-login/logout").body, { slot_id: "default", provider: "openai" });
  assert.ok(env.state.refreshed >= 1);
  pirpc.destroy();
});

test("Add Account offers the native picker with a label and keeps the terminal fallback wired to the PTY modal", async () => {
  const env = makeEnv({ routes: {
    "pi/providers": () => ({ providers: catalog.providers, slots: {} }),
    "pi/native-login/start": startRoute(),
    "pi/login/start": () => ({ state: "running", attempt: "pty-1", slot_id: "default", label: "Default", ws_path: "/api/account/pi/login/ws?attempt=pty-1" }),
    "pi/login/cancel": () => ({ state: "cancelled" })
  } });
  env.doc.documentElement.setAttribute("data-term", "xterm.js");
  env.win.Terminal = class { constructor() { this.rows = 24; this.cols = 80; } loadAddon() {} open() {} write() {} onData() {} dispose() {} focus() {} };
  env.win.FitAddon = { FitAddon: class { fit() {} } };
  const sockets = [];
  env.win.WebSocket = class { constructor(url) { this.url = url; this.readyState = 1; this.sent = []; sockets.push(this); } send(m) { this.sent.push(m); } close() { this.readyState = 3; } };
  const { pirpc } = makePiGroup(env, piStatus());
  const root = pirpc.element;

  root.querySelector("[data-pi-add-account]").click();
  const drawer = root.querySelector("[data-pi-add-drawer]");
  assert.ok(drawer.querySelector("[data-pi-add-native]"), "the drawer offers the native provider picker");
  assert.ok(drawer.querySelector("[data-pi-login-provider]"), "terminal fallback fields remain");
  drawer.querySelector("[data-pi-login-label]").value = "Team Pi";
  drawer.querySelector("[data-pi-add-native]").click();
  await tick();
  assert.equal(body(env).querySelector("[data-pi-picker-label]").value, "Team Pi");
  body(env).querySelector('[data-pi-provider="deepseek"] [data-pi-method="api_key"]').click();
  await tick();
  assert.deepEqual(env.calls.find(c => c.path === "pi/native-login/start").body, { provider: "deepseek", method: "api_key", label: "Team Pi" });
  body(env).querySelector("[data-pi-native-cancel]").click();
  await tick();

  root.querySelector('[data-pi-slot-login="work"]').click();
  await tick();
  const pty = body(env).querySelector("[data-pi-pty-modal]");
  assert.ok(pty, "Terminal Login (Fallback) still opens the xterm.js PTY modal");
  assert.equal(sockets[0].url, "ws://127.0.0.1:4123/api/account/pi/login/ws?attempt=pty-1");
  assert.equal(env.calls.find(c => c.path === "pi/login/start").body.slot_id, "work");
  pty.querySelector("[data-pi-modal-cancel]").click();
  await tick();
  assert.deepEqual(env.calls.find(c => c.path === "pi/login/cancel").body, { attempt: "pty-1" });
  assert.equal(body(env).querySelector("[data-pi-pty-modal]"), null);
  pirpc.destroy();
});
