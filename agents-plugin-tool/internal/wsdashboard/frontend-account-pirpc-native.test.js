const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const { makeEnv, tick, readAsset, readLocale } = require("./frontend-fake-dom.testutil.js");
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
    assert.doesNotMatch(src, /console\./);
    assert.doesNotMatch(src, /localStorage|sessionStorage/);
  }
  assert.ok(!/\binnerHTML\b/.test(readAsset("dashboard-settings-account-pirpc-native.js")));
  const bundlesGo = fs.readFileSync(path.join(__dirname, "script_bundles.go"), "utf8");
  const order = ["-pirpc-pty.js", "-pirpc-picker.js", "-pirpc-native.js", "-pirpc.js"].map(n => bundlesGo.indexOf("dashboard-settings-account" + n));
  assert.ok(order.every((i, k) => i > 0 && (k === 0 || i > order[k - 1])), `script_bundles.go script order: ${order}`);
  const pagesGo = fs.readFileSync(path.join(__dirname, "pages.go"), "utf8");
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
  assert.match(err.textContent, /Bundled Pi SDK runtime is unavailable/);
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
  assert.deepEqual(env.calls[0], { path: "pi/native-login/start", method: "POST", body: { provider: "deepseek", method: "api_key", label: "Work Pi" }, keepalive: false });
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

function makePiGroupWith(env, status, t, locale) {
  if (locale) env.doc.documentElement.lang = locale;
  const nav = { status };
  const ctx = Object.assign({ nav, refreshStatus: async () => { env.state.refreshed++; } }, { el: env.el, append: env.append, t, h: env.h, accountRequest: env.win.WsSettingsAccountShared.accountRequest });
  const pirpc = env.win.WsSettingsAccountPiRPC.create(ctx);
  env.doc.body.append(pirpc.element);
  pirpc.render();
  return { nav, pirpc };
}

function makePiGroup(env, status) {
  return makePiGroupWith(env, status, env.t);
}

function localeT(locale) {
  const table = readLocale(locale);
  return (key, ...args) => {
    let raw = table[key] ?? key;
    args.forEach((arg, i) => { raw = raw.replaceAll('{' + i + '}', String(arg)); });
    return raw;
  };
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

test("Add Account opens the labelled picker directly; fallback buttons in the picker and failed modal launch the PTY modal", async () => {
  const env = makeEnv({ routes: {
    "pi/providers": () => ({ providers: catalog.providers, slots: {} }),
    "pi/native-login/start": body => (env.failStart ? { __error: "login_exited", __status: 500 } : startRoute()(body)),
    "pi/login/start": () => ({ state: "running", attempt: "pty-1", slot_id: "default", label: "Default", ws_path: "/api/account/pi/login/ws?attempt=pty-1" }),
    "pi/login/cancel": () => ({ state: "cancelled" })
  } });
  env.doc.documentElement.setAttribute("data-term", "xterm.js");
  const terminals = [], observers = [];
  let fits = 0;
  env.doc.documentElement.style["--ws-font-term"] = "Menlo, monospace";
  env.win.Terminal = class {
    constructor(options) { this.options = options; this.rows = 24; this.cols = 80; this.atlasClears = 0; terminals.push(this); }
    loadAddon() {} open() {} write() {} onData() {} dispose() {} focus() {}
    clearTextureAtlas() { this.atlasClears++; }
  };
  env.win.FitAddon = { FitAddon: class { fit() { fits++; } } };
  env.win.MutationObserver = class {
    constructor(callback) { this.callback = callback; observers.push(this); }
    observe(target, options) { this.target = target; this.options = options; }
    disconnect() { this.disconnected = true; }
  };
  const sockets = [];
  env.win.WebSocket = class { constructor(url) { this.url = url; this.readyState = 1; this.sent = []; sockets.push(this); } send(m) { this.sent.push(m); } close() { this.readyState = 3; } };
  const { pirpc } = makePiGroup(env, piStatus());
  const root = pirpc.element;
  assert.equal(root.querySelector("[data-pi-add-drawer]"), null, "there is no pre-picker drawer");

  root.querySelector("[data-pi-add-account]").click();
  await tick();
  let pk = body(env).querySelector("[data-pi-picker]");
  assert.ok(pk && pk.querySelector("[data-pi-picker-label]"), "Add Account opens the picker with the label input");
  pk.querySelector("[data-pi-picker-label]").value = "Team Pi";
  pk.querySelector('[data-pi-provider="deepseek"] [data-pi-method="api_key"]').click();
  await tick();
  assert.deepEqual(env.calls.find(c => c.path === "pi/native-login/start").body, { provider: "deepseek", method: "api_key", label: "Team Pi" });
  body(env).querySelector("[data-pi-native-cancel]").click();
  await tick();

  root.querySelector("[data-pi-add-account]").click();
  await tick();
  pk = body(env).querySelector("[data-pi-picker]");
  pk.querySelector("[data-pi-picker-label]").value = "Fallback Pi";
  pk.querySelector("[data-pi-picker-fallback]").click();
  await tick();
  assert.equal(body(env).querySelector("[data-pi-picker]"), null);
  const pty = body(env).querySelector("[data-pi-pty-modal]");
  assert.ok(pty, "the picker footer opens the xterm.js PTY modal");
  assert.deepEqual({ ...env.calls.find(c => c.path === "pi/login/start").body }, { existing: false, rows: 24, cols: 80, label: "Fallback Pi" });
  assert.equal(sockets[0].url, "ws://127.0.0.1:4123/api/account/pi/login/ws?attempt=pty-1");
  assert.equal(terminals[0].options.fontFamily, 'Menlo, monospace, "WsNerdSymbols"');
  assert.deepEqual(Array.from(observers[0].options.attributeFilter), ["data-theme", "style"]);
  const initialFits = fits;
  env.doc.documentElement.style["--ws-font-term"] = "Consolas, monospace";
  observers[0].callback();
  assert.equal(terminals[0].options.fontFamily, 'Consolas, monospace, "WsNerdSymbols"');
  assert.equal(terminals[0].atlasClears, 1);
  assert.ok(fits > initialFits, "live font change refits the PTY terminal");
  assert.deepEqual(JSON.parse(sockets[0].sent.at(-1)), {t: "size", rows: 24, cols: 80});
  pty.querySelector("[data-pi-modal-cancel]").click();
  await tick();
  assert.deepEqual(env.calls.find(c => c.path === "pi/login/cancel").body, { attempt: "pty-1" });
  assert.equal(observers[0].disconnected, true);

  // A failed native login offers Retry and Terminal Login (Fallback) for the same slot.
  env.failStart = true;
  root.querySelector('[data-pi-slot-signin="work"]').click();
  await tick();
  body(env).querySelector('[data-pi-provider="openai"] [data-pi-method="api_key"]').click();
  await tick();
  assert.equal(body(env).querySelector("[data-pi-native-retry]").hidden, false);
  env.failStart = false;
  body(env).querySelector("[data-pi-native-retry]").click();
  await tick();
  assert.equal(env.sources.length, 2, "retry restarts the native login");
  body(env).querySelector("[data-pi-native-cancel]").click();
  await tick();
  env.failStart = true;
  root.querySelector('[data-pi-slot-signin="work"]').click();
  await tick();
  body(env).querySelector('[data-pi-provider="openai"] [data-pi-method="api_key"]').click();
  await tick();
  body(env).querySelector("[data-pi-native-fallback]").click();
  await tick();
  assert.equal(env.calls.filter(c => c.path === "pi/login/start").at(-1).body.slot_id, "work");
  assert.ok(body(env).querySelector("[data-pi-pty-modal]"));
  assert.equal(body(env).querySelector("[data-pi-native-modal]"), null);
  pirpc.destroy();
});

test("picker filter chips count and narrow providers; slot chips show catalog display names", async () => {
  const env = makeEnv({ routes: { "pi/providers": () => ({ providers: catalog.providers, slots: { default: [{ id: "openai", type: "oauth" }] } }) } });
  const { pirpc } = makePiGroup(env, piStatus());
  await tick();
  assert.match(pirpc.element.querySelector('[data-pi-providers="default"] [data-pi-provider="openai"]').textContent, /OpenAI|ChatGPT/i);
  pirpc.element.querySelector('[data-pi-slot-signin="default"]').click();
  await tick();
  const dlg = body(env).querySelector("[data-pi-picker]");
  const chip = id => dlg.querySelector(`[data-pi-filter="${id}"]`);
  assert.match(chip("all").textContent, /\(43\)/);
  assert.match(chip("oauth").textContent, /\(9\)/);
  assert.match(chip("api_key").textContent, /\(42\)/);
  assert.match(chip("connected").textContent, /\(1\)/);
  chip("oauth").click();
  assert.equal(dlg.querySelectorAll(".acc-pk-row").length, 9);
  assert.equal(chip("oauth").getAttribute("aria-pressed"), "true");
  chip("connected").click();
  assert.deepEqual(dlg.querySelectorAll(".acc-pk-row").map(r => r.getAttribute("data-pi-provider")), ["openai"]);
  chip("api_key").click();
  dlg.querySelector('[data-pi-provider="deepseek"]').click();
  await tick();
  assert.equal(env.calls.find(c => c.path === "pi/native-login/start").body.provider, "deepseek", "a single-method row launches from the whole row");
  pirpc.destroy();
});

test("Pi OpenRouter recheck posts only the slot, prevents duplicates, and refreshes verification and balance", async t => {
  const status = piStatus();
  const [primary, work] = status.slots["pi-rpc"];
  const provider = openrouter => ({ id: "openrouter", name: "OpenRouter", type: "api_key", openrouter });
  primary.pi_providers = [provider({ verification: "verified", credits_restricted: true, limit_remaining: 0 })];
  work.pi_providers = [provider({ verification: "unverified" })];
  const replies = [];
  const env = makeEnv({ routes: {
    "pi/openrouter/recheck": () => new Promise(resolve => replies.push(resolve))
  } });
  const { pirpc } = makePiGroup(env, status);
  t.after(() => pirpc.destroy());
  const root = pirpc.element;
  const chip = slot => root.querySelector('[data-pi-providers="' + slot + '"] [data-pi-provider="openrouter"][data-verification]');
  const recheck = slot => root.querySelector('[data-pi-recheck="' + slot + '"]');
  const badge = () => chip("work").querySelector(".acc-pill");
  assert.equal(chip("default").querySelector(".acc-pv-balance").textContent, "Credits restricted · Key limit $0.00 left");
  const unchanged = chip("default").textContent;
  assert.equal(chip("work").dataset.verification, "unverified");
  assert.equal(badge().querySelector(".lbl").textContent, "Unverified");
  assert.equal(chip("work").querySelector(".acc-pv-balance"), null);
  assert.equal(recheck("work").getAttribute("aria-label"), "Check again · OpenRouter · Work Pi");
  recheck("work").focus();
  recheck("work").click();
  assert.equal(badge().textContent, "Checking…");
  assert.equal(recheck("work").getAttribute("aria-disabled"), "true");
  assert.equal(recheck("default").disabled, true);
  recheck("work").click();
  assert.deepEqual(env.calls.map(({ path, method, body }) => [path, method, body]),
    [["pi/openrouter/recheck", "POST", { slot_id: "work" }]]);
  const checked = Date.UTC(2026, 10, 29, 12);
  replies[0]({ slot_id: "work", openrouter: { verification: "verified", checked_at: checked, balance: 12.5, limit_remaining: 0.002 } });
  await tick();
  assert.equal(env.state.refreshed, 1);
  assert.equal(env.doc.activeElement, recheck("work"));
  assert.equal(chip("work").dataset.verification, "verified");
  assert.equal(badge().querySelector(".lbl").textContent, "Verified");
  assert.equal(badge().title, "Last checked " + new Date(checked).toLocaleString("en"));
  assert.equal(chip("work").querySelector(".acc-pv-balance").textContent, "Balance $12.50 · Key limit $0.0020 left");
  assert.equal(chip("default").textContent, unchanged);

  recheck("work").click();
  assert.equal(chip("work").querySelector(".acc-pv-balance"), null);
  replies[1]({ slot_id: "work", openrouter: { verification: "rejected" } });
  await tick();
  assert.equal(chip("work").dataset.verification, "rejected");
  assert.equal(badge().querySelector(".lbl").textContent, "Key rejected");
  assert.equal(chip("work").querySelector(".acc-pv-balance"), null);
  assert.equal(chip("default").textContent, unchanged);
  assert.equal(env.state.refreshed, 2);
});

test("Pi OpenRouter failed recheck clears stale balance and offers retry after a credential change", async t => {
  const env = makeEnv({ routes: { "pi/openrouter/recheck": () => ({ __error: "credential_changed", __status: 409 }) } });
  const status = piStatus();
  status.slots["pi-rpc"][0].pi_providers = [
    { id: "openrouter", type: "api_key", openrouter: { verification: "verified", balance: 5 } }
  ];
  const { pirpc } = makePiGroup(env, status);
  t.after(() => pirpc.destroy());
  const root = pirpc.element;
  assert.equal(root.querySelector(".acc-pv-balance").textContent, "Balance $5.00");
  root.querySelector('[data-pi-recheck="default"]').click();
  await tick();
  assert.equal(env.state.refreshed, 1);
  assert.match(root.querySelector('[role="alert"]').textContent, /credential changed/);
  assert.ok(root.querySelector('[data-pi-provider="openrouter"][data-verification="unverified"]'));
  assert.equal(root.querySelector(".acc-pv-balance"), null);
  const retry = root.querySelector('[data-pi-recheck="default"]');
  assert.ok(!retry.disabled);
  assert.equal(retry.getAttribute("aria-disabled"), null);
});

test("Pi OpenRouter OAuth renders key controls while old API-key payloads and other providers retain logout without key controls", t => {
  const env = makeEnv();
  const status = piStatus();
  const [primary, work] = status.slots["pi-rpc"];
  const summary = { verification: "verified", balance: 19 };
  primary.pi_providers = [
    { id: "openrouter", type: "oauth", openrouter: summary },
    { id: "deepseek", type: "api_key", openrouter: summary }
  ];
  work.pi_providers = [{ id: "openrouter", type: "api_key" }];
  const { pirpc } = makePiGroup(env, status);
  t.after(() => pirpc.destroy());
  const root = pirpc.element;
  const oauthChip = root.querySelector('[data-pi-providers="default"] [data-pi-provider="openrouter"]');
  assert.match(oauthChip.textContent, /OAuth/);
  assert.equal(oauthChip.dataset.verification, "verified");
  assert.equal(oauthChip.querySelector(".acc-pv-balance").textContent, "Balance $19.00");
  assert.ok(oauthChip.querySelector('[data-pi-recheck="default"]'));
  for (const chip of [
    root.querySelector('[data-pi-providers="default"] [data-pi-provider="deepseek"]'),
    root.querySelector('[data-pi-providers="work"] [data-pi-provider="openrouter"]')
  ]) {
    assert.equal(chip.querySelector("[data-verification], [data-pi-recheck], .acc-pv-balance"), null);
  }
  assert.deepEqual(root.querySelectorAll("[data-pi-logout]").map(button => button.dataset.piLogout),
    ["default:openrouter", "default:deepseek", "work:openrouter"]);
  assert.deepEqual(env.calls, []);
});

test("Pi OpenRouter OAuth renders verified balance, restricted credits, unverified and rejected states with reset details", t => {
  const env = makeEnv();
  const status = piStatus();
  const [primary, work] = status.slots["pi-rpc"];
  const iso = "2026-12-21T06:30:00.000Z";
  const checked = Date.UTC(2026, 11, 21, 6, 0);
  primary.pi_providers = [{ id: "openrouter", name: "OpenRouter", type: "oauth", openrouter: {
    verification: "verified", checked_at: checked, balance: 19, limit_remaining: 0.002,
    limit_reset: "weekly", resets_at: iso
  } }];
  work.pi_providers = [{ id: "openrouter", name: "OpenRouter", type: "oauth", openrouter: {
    verification: "verified", credits_restricted: true, balance: 99, limit_remaining: 3,
    limit_reset: "monthly", resets_at: iso
  } }];
  const { pirpc } = makePiGroup(env, status);
  t.after(() => pirpc.destroy());
  const root = pirpc.element;
  const chip = slot => root.querySelector(`[data-pi-providers="${slot}"] [data-pi-provider="openrouter"]`);
  const details = node => {
    const d = node.querySelector(".acc-pv-balance");
    return d ? d.textContent : null;
  };
  const verified = chip("default");
  assert.equal(verified.querySelector(".acc-pv-type").textContent, "OAuth");
  assert.equal(verified.dataset.verification, "verified");
  assert.equal(verified.querySelector(".acc-pill .lbl").textContent, "Verified");
  assert.equal(verified.querySelector(".acc-pill").title, "Last checked " + new Date(checked).toLocaleString("en"));
  assert.equal(details(verified),
    "Balance $19.00 · Key limit $0.0020 left · Weekly · Resets " + new Date(iso).toLocaleString("en"));
  assert.ok(verified.querySelector('[data-pi-recheck="default"]'));
  assert.ok(verified.querySelector('[data-pi-logout="default:openrouter"]'));

  const restricted = chip("work");
  assert.equal(restricted.dataset.verification, "verified");
  assert.equal(details(restricted),
    "Credits restricted · Key limit $3.00 left · Monthly · Resets " + new Date(iso).toLocaleString("en"));
  assert.equal(restricted.textContent.includes("$99.00"), false);
  assert.equal(restricted.querySelector('[data-pi-recheck="work"]').getAttribute("aria-label"),
    "Check again · OpenRouter · Work Pi");

  primary.pi_providers[0].openrouter = { verification: "unverified" };
  pirpc.render();
  const unverified = chip("default");
  assert.equal(unverified.dataset.verification, "unverified");
  assert.equal(unverified.querySelector(".acc-pill .lbl").textContent, "Unverified");
  assert.equal(details(unverified), null);
  assert.equal(unverified.querySelector('[data-pi-recheck="default"]').disabled, false);

  primary.pi_providers[0].openrouter = {
    verification: "rejected", balance: 5, limit_remaining: 1, limit_reset: "daily", resets_at: iso
  };
  pirpc.render();
  const rejected = chip("default");
  assert.equal(rejected.dataset.verification, "rejected");
  assert.equal(rejected.querySelector(".acc-pill .lbl").textContent, "Key rejected");
  assert.equal(details(rejected), null);
  assert.equal(rejected.querySelector('[data-pi-recheck="default"]').disabled, false);
  assert.deepEqual(env.calls, []);
});

test("Pi OpenRouter reset metadata localizes and falls back across all eleven locales", t => {
  const iso = "2026-12-21T06:30:00.000Z";
  const locales = fs.readdirSync(path.join(__dirname, "..", "wsi18n", "tables"))
    .filter(name => name.endsWith(".json")).map(name => name.slice(0, -5));
  assert.equal(locales.length, 11);
  for (const loc of locales) {
    const tr = localeT(loc);
    const stamp = new Date(iso).toLocaleString(loc);
    const base = tr("js.settings.account.pi_openrouter_balance", "$12.50") + " · " +
      tr("js.settings.account.pi_openrouter_limit", "$0.50") + " · ";
    const env = makeEnv();
    const status = piStatus();
    const summary = {
      verification: "verified", balance: 12.5, limit_remaining: 0.5, limit_reset: "weekly", resets_at: iso
    };
    status.slots["pi-rpc"][0].pi_providers = [{ id: "openrouter", type: "oauth", openrouter: summary }];
    const { pirpc } = makePiGroupWith(env, status, tr, loc);
    t.after(() => pirpc.destroy());
    const root = pirpc.element;
    const details = () => root.querySelector(".acc-pv-balance").textContent;
    const cadenceKeys = {
      daily: "js.usage.werk_reset_daily",
      weekly: "js.usage.werk_reset_weekly",
      monthly: "js.usage.werk_reset_monthly"
    };
    for (const cadence of Object.keys(cadenceKeys)) {
      summary.limit_reset = " " + cadence.toUpperCase() + " ";
      pirpc.render();
      assert.equal(details(), base + tr(cadenceKeys[cadence]) + " · " +
        tr("js.usage.tm_resets_at", stamp), loc + " " + cadence);
    }
    assert.doesNotMatch(root.textContent, /js\.(usage|settings)\./, loc);

    summary.limit_reset = "  every-3-hours  ";
    pirpc.render();
    assert.equal(details(), base + "every-3-hours · " + tr("js.usage.tm_resets_at", stamp), loc + " unknown");

    // Empty locale lookup falls back to the trimmed provider cadence in every locale.
    const fallbackEnv = makeEnv();
    const fallbackStatus = piStatus();
    fallbackStatus.slots["pi-rpc"][0].pi_providers = [{ id: "openrouter", type: "oauth", openrouter: {
      verification: "verified", balance: 12.5, limit_remaining: 0.5, limit_reset: " Weekly ", resets_at: iso
    } }];
    const tFallback = (key, ...args) => key === "js.usage.werk_reset_weekly" ? "" : tr(key, ...args);
    const fallback = makePiGroupWith(fallbackEnv, fallbackStatus, tFallback, loc);
    t.after(() => fallback.pirpc.destroy());
    assert.equal(fallback.pirpc.element.querySelector(".acc-pv-balance").textContent,
      base + "Weekly · " + tr("js.usage.tm_resets_at", stamp), loc + " fallback");
    assert.doesNotMatch(fallback.pirpc.element.textContent, /js\.(usage|settings)\./, loc + " fallback");
  }
});

test("Pi OpenRouter summaries consume normalized snake_case fields and safely omit invalid or untrusted values", t => {
  const env = makeEnv();
  const status = piStatus();
  const [primary, work] = status.slots["pi-rpc"];
  const iso = "2026-12-21T06:30:00.000Z";
  const stamp = new Date(iso).toLocaleString("en");
  const summary = { verification: "verified", balance: 4.5 };
  primary.pi_providers = [{ id: "openrouter", type: "oauth", openrouter: summary }];
  work.pi_providers = [
    { id: "openrouter", type: "oauth" },
    { id: "deepseek", type: "api_key", openrouter: summary }
  ];
  const { pirpc } = makePiGroup(env, status);
  t.after(() => pirpc.destroy());
  const root = pirpc.element;
  const chip = () => root.querySelector('[data-pi-providers="default"] [data-pi-provider="openrouter"]');
  const details = () => {
    const d = chip().querySelector(".acc-pv-balance");
    return d ? d.textContent : null;
  };
  const renderSummary = patch => {
    Object.keys(summary).forEach(key => delete summary[key]);
    Object.assign(summary, { verification: "verified", balance: 4.5 }, patch);
    pirpc.render();
  };

  assert.equal(details(), "Balance $4.50");
  assert.ok(chip().querySelector('[data-pi-recheck="default"]'));
  for (const node of [
    root.querySelector('[data-pi-providers="work"] [data-pi-provider="openrouter"]'),
    root.querySelector('[data-pi-providers="work"] [data-pi-provider="deepseek"]')
  ]) {
    assert.equal(node.querySelector("[data-verification], [data-pi-recheck], .acc-pv-balance"), null);
  }

  // Only normalized snake_case Pi summary fields are consumed.
  renderSummary({ limitReset: "weekly", resetsAt: iso, effective_budget: { reset_interval: "weekly", resets_at: iso } });
  assert.equal(details(), "Balance $4.50");
  renderSummary({ limit_reset: null, resets_at: null, limit_remaining: null, balance: null });
  assert.equal(details(), null);
  renderSummary({ limit_reset: 123, resets_at: 456, balance: 3 });
  assert.equal(details(), "Balance $3.00");
  renderSummary({ limit_reset: "   ", resets_at: "   ", balance: 3 });
  assert.equal(details(), "Balance $3.00");
  renderSummary({ limit_reset: "weekly", resets_at: "not-a-date", balance: 3 });
  assert.equal(details(), "Balance $3.00 · Weekly");
  renderSummary({ limit_reset: "weekly", resets_at: { at: iso }, balance: 3 });
  assert.equal(details(), "Balance $3.00 · Weekly");
  renderSummary({ limit_reset: 42, resets_at: iso, balance: 3 });
  assert.equal(details(), "Balance $3.00 · Resets " + stamp);
  renderSummary({ limit_reset: "  hourly  ", resets_at: iso, balance: 3 });
  assert.equal(details(), "Balance $3.00 · hourly · Resets " + stamp);
  renderSummary({ limit_reset: "DAILY", resets_at: " " + iso + " ", balance: 3 });
  assert.equal(details(), "Balance $3.00 · Daily · Resets " + stamp);

  const untrusted = '<img src=x onerror="window.__pwn=1">';
  renderSummary({ limit_reset: untrusted, resets_at: iso, balance: 3 });
  assert.equal(details(), "Balance $3.00 · " + untrusted + " · Resets " + stamp);
  assert.equal(chip().querySelector(".acc-pv-balance").children.length, 0);
  assert.equal(root.querySelector("img"), null);
  assert.equal(env.win.__pwn, undefined);
  renderSummary({ limit_reset: "weekly", resets_at: iso, balance: 3 });
  assert.equal(details(), "Balance $3.00 · Weekly · Resets " + stamp);
});

test("Pi OpenRouter OAuth recheck posts only the slot, guards loopback/login, and ignores mismatched responses", async t => {
  const replies = [];
  const env = makeEnv({ routes: { "pi/openrouter/recheck": () => new Promise(resolve => replies.push(resolve)) } });
  const status = piStatus();
  const [primary, work] = status.slots["pi-rpc"];
  const iso = "2026-12-21T06:30:00.000Z";
  primary.pi_providers = [{ id: "openrouter", type: "oauth", openrouter: { verification: "verified", balance: 5 } }];
  work.pi_providers = [{ id: "openrouter", type: "oauth", openrouter: { verification: "unverified" } }];
  const { pirpc } = makePiGroup(env, status);
  t.after(() => pirpc.destroy());
  const root = pirpc.element;
  const chip = slot => root.querySelector(`[data-pi-providers="${slot}"] [data-pi-provider="openrouter"]`);
  const recheck = slot => root.querySelector(`[data-pi-recheck="${slot}"]`);
  const beforeDefault = chip("default").textContent;
  assert.equal(chip("default").querySelector(".acc-pv-balance").textContent, "Balance $5.00");

  recheck("work").click();
  await tick();
  assert.equal(recheck("work").getAttribute("aria-disabled"), "true");
  assert.equal(recheck("default").disabled, true);
  assert.deepEqual(env.calls.map(c => [c.path, c.method, c.body]),
    [["pi/openrouter/recheck", "POST", { slot_id: "work" }]]);

  // A response for another slot must not patch the requested provider.
  replies[0]({ slot_id: "default", openrouter: { verification: "rejected" } });
  await tick();
  assert.equal(chip("work").dataset.verification, "unverified");
  assert.equal(chip("default").textContent, beforeDefault);
  assert.equal(env.state.refreshed, 1);

  recheck("work").click();
  await tick();
  assert.deepEqual(env.calls.at(-1).body, { slot_id: "work" });
  replies[1]({ slot_id: "work", openrouter: {
    verification: "verified", balance: 12.5, limit_remaining: 0.002, limit_reset: "daily", resets_at: iso
  } });
  await tick();
  assert.equal(chip("work").dataset.verification, "verified");
  assert.equal(chip("work").querySelector(".acc-pv-balance").textContent,
    "Balance $12.50 · Key limit $0.0020 left · Daily · Resets " + new Date(iso).toLocaleString("en"));
  assert.equal(chip("default").textContent, beforeDefault);
  assert.equal(env.state.refreshed, 2);

  // Failed recheck clears stale OAuth balance/reset details and stays retryable.
  const failed = makeEnv({ routes: { "pi/openrouter/recheck": () => ({ __error: "credential_changed", __status: 409 }) } });
  const failedStatus = piStatus();
  failedStatus.slots["pi-rpc"][0].pi_providers = [{ id: "openrouter", type: "oauth", openrouter: {
    verification: "verified", balance: 7, limit_reset: "weekly", resets_at: iso
  } }];
  const failedGroup = makePiGroup(failed, failedStatus);
  t.after(() => failedGroup.pirpc.destroy());
  failedGroup.pirpc.element.querySelector('[data-pi-recheck="default"]').click();
  await tick();
  assert.ok(failedGroup.pirpc.element.querySelector('[data-pi-provider="openrouter"][data-verification="unverified"]'));
  assert.equal(failedGroup.pirpc.element.querySelector(".acc-pv-balance"), null);
  assert.equal(failedGroup.pirpc.element.querySelector('[data-pi-recheck="default"]').disabled, false);

  // Loopback-disabled and login-active slots guard recheck with zero network calls.
  const guarded = makeEnv({ routes: { "pi/openrouter/recheck": () => { throw new Error("must not be called"); } } });
  const offlineStatus = piStatus();
  offlineStatus.loopback_peer = false;
  offlineStatus.slots["pi-rpc"][0].pi_providers = [{ id: "openrouter", type: "oauth", openrouter: { verification: "verified", balance: 5 } }];
  const offline = makePiGroup(guarded, offlineStatus);
  t.after(() => offline.pirpc.destroy());
  const offlineBtn = offline.pirpc.element.querySelector('[data-pi-recheck="default"]');
  assert.equal(offlineBtn.disabled, true);
  offlineBtn.dispatchEvent({ type: "click" });
  await tick();
  assert.deepEqual(guarded.calls, []);

  const loginEnv = makeEnv({ routes: { "pi/openrouter/recheck": () => { throw new Error("must not be called"); } } });
  const loginStatus = piStatus();
  loginStatus.pi_login = { state: "running", slot_id: "work", harness: "pi-rpc" };
  loginStatus.slots["pi-rpc"][0].pi_providers = [{ id: "openrouter", type: "oauth", openrouter: { verification: "verified", balance: 5 } }];
  const loginGroup = makePiGroup(loginEnv, loginStatus);
  t.after(() => loginGroup.pirpc.destroy());
  const loginBtn = loginGroup.pirpc.element.querySelector('[data-pi-recheck="default"]');
  assert.equal(loginBtn.disabled, true);
  loginBtn.dispatchEvent({ type: "click" });
  await tick();
  assert.deepEqual(loginEnv.calls, []);
});
