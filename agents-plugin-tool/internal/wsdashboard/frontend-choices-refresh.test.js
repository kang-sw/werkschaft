const assert = require("node:assert/strict");
const test = require("node:test");
const vm = require("node:vm");

const { createFakeDOM, readAsset, readLocale, tick } = require("./frontend-fake-dom.testutil.js");
const { installModelPicker } = require("./testdata/model-picker-fixture.cjs");
const { makeEnv } = require("./new-session-fixture.cjs");
const { readAssetSource } = require("./testdata/asset-source.cjs");

test("WsSettingsCombobox.reloadChoices skips unmounted views, refreshes open comboboxes and bundle modal subscribers", async () => {
  const { doc, FakeElement } = createFakeDOM();
  const FakeElProto = Object.getPrototypeOf(doc.body);
  if (!FakeElProto.insertBefore) {
    FakeElProto.insertBefore = function (node, ref) {
      if (node.parentNode) node.remove();
      node.parentNode = this;
      const idx = ref ? this.childNodes.indexOf(ref) : -1;
      if (idx < 0) this.childNodes.push(node);
      else this.childNodes.splice(idx, 0, node);
      return node;
    };
  }
  if (!FakeElProto.removeChild) {
    FakeElProto.removeChild = function (node) { if (node && node.parentNode === this) node.remove(); return node; };
  }
  if (!FakeElProto.getBoundingClientRect) {
    FakeElProto.getBoundingClientRect = function () { return this._rect || { left: 0, top: 0, width: 120, height: 32, bottom: 32 }; };
  }
  const parentListeners = {};
  const winListeners = {};
  const parentDoc = {
    addEventListener(t, fn) { (parentListeners[t] ||= []).push(fn); },
    removeEventListener(t, fn) { parentListeners[t] = (parentListeners[t] || []).filter(f => f !== fn); }
  };
  const win = {
    document: doc,
    parent: { document: parentDoc },
    innerWidth: 1024,
    innerHeight: 768,
    wsT: k => k,
    addEventListener(t, fn) { (winListeners[t] ||= []).push(fn); },
    removeEventListener(t, fn) { winListeners[t] = (winListeners[t] || []).filter(f => f !== fn); }
  };
  win.window = win;
  class FakeEvent {
    constructor(type, init = {}) {
      this.type = type;
      this.bubbles = !!init.bubbles;
      this.defaultPrevented = false;
    }
    preventDefault() { this.defaultPrevented = true; }
    stopPropagation() {}
  }
  let fetchCalls = 0;
  let stage = 0;
  const payloads = [
    {
      harnesses: [
        { harness: "codex", available: true, models: [{ id: "gpt-old" }], efforts: ["low"] },
        { harness: "werk", available: true, model_providers: ["openrouter"], models: [{ id: "m1", provider: "openrouter", efforts: ["low"] }], efforts: ["low"] }
      ]
    },
    {
      harnesses: [
        { harness: "codex", available: true, models: [{ id: "gpt-5" }, { id: "gpt-5-mini" }], efforts: ["low", "high"] },
        { harness: "werk", available: true, model_providers: ["openrouter", "openai", "local/office"], models: [{ id: "m1", provider: "openrouter", efforts: ["low", "high"] }, { id: "m2", provider: "local/office", efforts: ["xhigh"] }], efforts: ["low", "high"] }
      ]
    }
  ];
  const ctx = vm.createContext({
    window: win,
    document: doc,
    Event: FakeEvent,
    CustomEvent: class CustomEvent { constructor(t, i) { this.type = t; this.detail = i && i.detail; } },
    setTimeout: () => 0,
    clearTimeout: () => {},
    fetch: async (url) => {
      assert.equal(url, "/support/choices");
      fetchCalls++;
      return { ok: true, json: async () => payloads[Math.min(stage, payloads.length - 1)] };
    }
  });
  class FakeInput {
    static [Symbol.hasInstance](obj) { return !!obj && obj.tagName === "INPUT"; }
  }
  installModelPicker(ctx, { classes: { Node: FakeElement, Element: FakeElement, HTMLInputElement: FakeInput } });
  vm.runInContext(readAsset("dashboard-settings-combobox.js"), ctx);
  const cb = win.WsSettingsCombobox;

  // With zero mounted pickers/inspectors, reloadChoices only clears cache without eager fetching.
  const emptyRes = await cb.reloadChoices();
  assert.equal(emptyRes, null);
  assert.equal(fetchCalls, 0);

  // Mount an open model combobox and bundle modal slot controls.
  const input = doc.createElement("input");
  doc.body.append(input);
  const ctrl = cb.attach(input, { getOptions: () => cb.modelOptions("codex") });
  ctrl.button.click();
  await tick();
  assert.equal(fetchCalls, 1);
  assert.deepEqual(ctrl.popup.children.map(li => li.dataset.value), ["gpt-old"]);

  for (const name of ["model-reach", "model", "graph-layout", "graph", "bundle-ops", "bundle-modal"]) {
    vm.runInContext(readAsset("dashboard-settings-tiers-" + name + ".js"), ctx);
  }
  const controls = win.WsTierBundleModal.buildSlotControls(
    { harness: "werk", model: "m1", provider: "openrouter", effort: "low" }, {});
  const {harnessSel: hSel, modelWrap: mCell, effortSel: effSel, providerSel: provSel} = controls;
  doc.body.append(hSel, provSel, mCell, effSel);
  await tick();
  assert.deepEqual(provSel.children.map(o => o.value), ["", "openrouter", "openai"]);
  assert.deepEqual(effSel.children.map(o => o.value), ["", "low"]);

  // Parent ws-account-changed event reloads choices automatically and refreshes mounted views.
  stage = 1;
  assert.equal((parentListeners["ws-account-changed"] || []).length, 1);
  for (const fn of parentListeners["ws-account-changed"] || []) await fn({});
  await tick();
  assert.equal(fetchCalls, 2);
  assert.deepEqual(ctrl.popup.children.map(li => li.dataset.value), ["gpt-5", "gpt-5-mini"]);
  assert.deepEqual(provSel.children.map(o => o.value), ["", "openrouter", "openai", "local/office"]);
  assert.deepEqual(effSel.children.map(o => o.value), ["", "low", "high"]);
  assert.equal(effSel.value, "low");

  // Detaching the node prunes its hook so subsequent reloads do not refetch when unmounted.
  ctrl.close();
  ctrl.node.parentNode.removeChild(ctrl.node);
  hSel.parentNode.removeChild(hSel);
  provSel.parentNode.removeChild(provSel);
  mCell.parentNode.removeChild(mCell);
  effSel.parentNode.removeChild(effSel);
  await cb.reloadChoices();
  assert.equal(fetchCalls, 2, "unmounted pickers are pruned before refetching");

  // pagehide cleans up the parent document listener.
  for (const fn of winListeners.pagehide || []) fn({});
  assert.equal((parentListeners["ws-account-changed"] || []).length, 0);
});

test("Settings choices expire at five minutes and refresh the opening dropdown with one GET", async () => {
  const { doc } = createFakeDOM();
  doc.body.removeChild = node => node.remove();
  const win = { document: doc, addEventListener() {}, removeEventListener() {} };
  const ttl = 5 * 60 * 1000;
  let now = 1000;
  const requests = [];
  const ctx = vm.createContext({
    window: win, document: doc, Date: { now: () => now },
    fetch: async (url, options) => {
      requests.push([options.method || "GET", url]);
      const id = "model-" + requests.length;
      const data = options.method === "POST" ? { ok: true }
        : { harnesses: [{ harness: "pi-rpc", models: [{ id }] }] };
      return { ok: true, json: async () => data };
    }
  });
  vm.runInContext(readAsset("dashboard-settings-combobox.js"), ctx);
  const cb = win.WsSettingsCombobox;
  const ctrl = cb.attach(doc.createElement("input"), { getOptions: () => cb.modelOptions("pi-rpc") });
  doc.body.append(ctrl.node);
  function checkOpen(id) {
    assert.equal(ctrl.popup.hidden, false);
    assert.deepEqual(ctrl.popup.children.map(li => li.dataset.value), [id]);
  }

  await cb.loadChoices();
  now += ttl - 1;
  ctrl.button.click();
  checkOpen("model-1");
  ctrl.close();
  assert.equal(requests.length, 1);

  now++;
  ctrl.button.click();
  assert.equal(requests.length, 2, "opening the picker starts the expired read");
  await Promise.all([cb.loadChoices(), cb.loadChoices()]);
  checkOpen("model-2");
  const get = ["GET", "/support/choices"];
  assert.deepEqual(requests, [get, get], "concurrent loads share the opening GET");

  // Both explicit invalidations bypass the fresh cache without another open.
  assert.equal(await cb.reloadModels(), "success");
  checkOpen("model-4");
  doc.dispatchEvent({ type: "ws-account-changed" });
  await tick();
  checkOpen("model-5");
  assert.deepEqual(requests, [get, get, ["POST", "/support/choices/refresh"], get, get]);
  ctrl.dispose();

  now += ttl;
  const fresh = await cb.loadChoices();
  assert.equal(fresh.harnesses[0].models[0].id, "model-6", "load without opening also expires");
});

test("Settings choices drop stale TTL replies across disable toggles, filter disabled harnesses, and restore on re-enable", async () => {
  const { doc } = createFakeDOM();
  doc.body.removeChild = node => node.remove();
  const en = readLocale("en");
  const win = {
    document: doc,
    wsT(k, ...args) {
      let s = en[k] || k;
      args.forEach((v, i) => { s = s.replaceAll("{" + i + "}", String(v)); });
      return s;
    },
    addEventListener() {}, removeEventListener() {}
  };
  const ttl = 5 * 60 * 1000;
  let now = 1000;
  const requests = [];
  const pending = [];
  const ctx = vm.createContext({
    window: win, document: doc, Date: { now: () => now },
    fetch: (url, options = {}) => {
      requests.push([options.method || "GET", url]);
      return new Promise(resolve => pending.push(resolve));
    }
  });
  vm.runInContext(readAsset("dashboard-settings-combobox.js"), ctx);
  const cb = win.WsSettingsCombobox;
  const input = doc.createElement("input");
  const ctrl = cb.attach(input, { getOptions: () => cb.backendOptions(input.value) });
  doc.body.append(ctrl.node);
  const pi = { harness: "pi-rpc", available: true, models: [{ id: "pi-model" }] };
  const codex = { harness: "codex", available: true, models: [{ id: "gpt-5" }] };
  const respond = (index, data) => pending[index]({ ok: true, json: async () => data });
  const get = ["GET", "/support/choices"];
  const disabledTag = en["js.settings.tier_routing.disabled.tag"];
  const disabledTitle = en["js.settings.tier_routing.disabled.reference"].replace("{0}", "pi-rpc");

  const initial = cb.loadChoices();
  respond(0, { harnesses: [pi, codex], disabled_harnesses: [] });
  await initial;
  assert.deepEqual(cb.backendOptions("").map(o => o.id), ["pi-rpc", "codex"]);

  // The five-minute cache expires when the picker opens; its GET is held
  // while the Account toggle disables pi-rpc and starts a replacement read.
  now += ttl;
  ctrl.button.click();
  assert.equal(requests.length, 2, "opening the expired picker starts a GET");
  const stale = cb.loadChoices();
  doc.dispatchEvent({ type: "ws-account-changed", detail: { disabled_harnesses: ["pi-rpc"] } });
  assert.equal(requests.length, 3, "the disable toggle starts a replacement GET");
  assert.deepEqual(Array.from(cb.disabledHarnesses()), ["pi-rpc"]);

  const fresh = cb.loadChoices();
  respond(2, { harnesses: [pi, codex], disabled_harnesses: ["pi-rpc"] });
  const freshData = await fresh;
  assert.deepEqual(freshData.harnesses.map(h => h.harness), ["codex"], "disabled harnesses are filtered from harnesses");
  assert.deepEqual(freshData.all_harnesses.map(h => h.harness), ["pi-rpc", "codex"]);
  assert.deepEqual(cb.backendOptions("").map(o => o.id), ["codex"], "disabled pi-rpc is not offered as a normal option");
  const disabledOpt = cb.backendOptions("pi-rpc").find(o => o.id === "pi-rpc");
  assert.deepEqual({ ...disabledOpt }, {
    id: "pi-rpc", tag: disabledTag, unavailable: true, disabled: true, title: disabledTitle
  });
  assert.deepEqual(Array.from(cb.modelOptions("pi-rpc")), [], "disabled harness model options stay hidden");
  assert.deepEqual(ctrl.popup.children.map(li => li.dataset.value), ["codex"], "the open picker filters disabled harnesses");

  // The older TTL response tries to re-enable pi-rpc after the fresh answer;
  // its generation and policy are stale, so it must be discarded.
  respond(1, { harnesses: [pi, codex], disabled_harnesses: [] });
  await stale;
  assert.deepEqual(Array.from(cb.disabledHarnesses()), ["pi-rpc"], "stale TTL response cannot change the disabled policy");
  assert.deepEqual(cb.backendOptions("").map(o => o.id), ["codex"], "stale TTL response cannot resurrect pi-rpc");
  assert.deepEqual(Array.from(cb.modelOptions("pi-rpc")), []);
  assert.deepEqual(requests, [get, get, get]);

  // Re-enabling through Account restores pi-rpc and its models.
  doc.dispatchEvent({ type: "ws-account-changed", detail: { disabled_harnesses: [] } });
  assert.equal(requests.length, 4, "re-enable reloads choices");
  const restored = cb.loadChoices();
  respond(3, { harnesses: [pi, codex], disabled_harnesses: [] });
  await restored;
  assert.deepEqual(Array.from(cb.disabledHarnesses()), []);
  assert.deepEqual(cb.backendOptions("").map(o => o.id), ["pi-rpc", "codex"]);
  assert.equal(cb.backendOptions("pi-rpc").find(o => o.id === "pi-rpc").disabled, undefined);
  assert.deepEqual(Array.from(cb.modelOptions("pi-rpc"), o => o.id), ["pi-model"]);
  assert.deepEqual(ctrl.popup.children.map(li => li.dataset.value), ["pi-rpc", "codex"]);
  ctrl.dispose();
});

test("Settings Account harness actions and ws-account-changed invalidate and reload combobox choices", async () => {
  const { doc } = createFakeDOM();
  let invalidated = 0;
  let reloaded = 0;
  let statusRefreshes = 0;
  const comboboxMock = {
    invalidateChoices() { invalidated++; },
    reloadChoices() { reloaded++; return Promise.resolve(null); }
  };
  const holdConfirmSrc = readAsset("hold-confirm.js");
  const sharedSrc = readAsset("dashboard-settings-account-shared.js");
  const harnessRenderSrc = readAsset("dashboard-settings-account-harness-render.js");
  const harnessSrc = readAsset("dashboard-settings-account-harness.js");
  const listeners = [];
  const timers = [];
  const fakeWin = {
    document: doc,
    WsSettingsCombobox: comboboxMock,
    parent: { document: { addEventListener(t, fn) { if (t === "ws-account-changed") listeners.push(fn); }, removeEventListener() {} } },
    setTimeout(fn) { timers.push(fn); return timers.length; },
    clearTimeout() {},
    addEventListener() {},
    removeEventListener() {},
    localStorage: { getItem: () => null, setItem() {} }
  };
  fakeWin.window = fakeWin;
  const routes = {};
  const ctx = vm.createContext({
    window: fakeWin,
    document: doc,
    CustomEvent: class CustomEvent { constructor(t, i) { this.type = t; this.detail = i && i.detail; } },
    Event: class Event { constructor(t) { this.type = t; } },
    fetch: async (url, opt = {}) => {
      const p = String(url).replace("/api/account/", "");
      const body = opt.body ? JSON.parse(opt.body) : {};
      const out = routes[p] ? routes[p](body) : {};
      return { ok: true, status: 200, json: async () => out };
    }
  });
  vm.runInContext(holdConfirmSrc + "\n" + sharedSrc + "\n" + harnessRenderSrc + "\n" + harnessSrc, ctx);
  fakeWin.WsSettingsAccountHarness = ctx.window.WsSettingsAccountHarness;

  const el = (tag, cls, text) => { const n = doc.createElement(tag); if (cls) n.className = cls; if (text != null) n.textContent = text; return n; };
  const button = (cls, label, fn) => { const b = el("button", cls, label); if (fn) b.addEventListener("click", fn); return b; };
  const append = (p, ...c) => { p.append(...c); return p; };
  const svgIcon = () => el("span");
  const t = k => k;
  const h = fakeWin.WsSettingsAccountShared.createHelpers({ el, button, append, svgIcon, t });
  const nav = { status: {
    loopback_peer: "127.0.0.1",
    slots: { codex: [{ id: "default", label: "Default", active: true }, { id: "work", label: "Work", active: false }] },
    slot_login_modes: { codex: ["browser"] },
    slot_sign_in: { state: "idle" },
    harness_auth: [{ harness: "agy", label: "Antigravity", available: true, auth_required: true, single_slot: true, sign_in: { state: "idle" } }]
  } };
  const ctrl = fakeWin.WsSettingsAccountHarness.create({
    el, button, append, svgIcon, t, h, nav,
    accountRequest: fakeWin.WsSettingsAccountShared.accountRequest,
    pending: s => !!(s && (s.state === "starting" || s.state === "waiting")),
    refreshStatus: async () => { statusRefreshes++; },
    onChange: () => {}
  });
  ctrl.applyStatus(null, nav.status);
  const byText = (label) => ctrl.element.querySelectorAll("button").find(b => b.textContent.trim() === label);

  // 1. Switch slot invalidates choices.
  routes["slots/switch"] = () => ({ account_slot_id: "work" });
  ctrl.element.querySelector('[data-slot-id="work"] .acc-lead button').click();
  await tick();
  assert.equal(invalidated, 1, "slots/switch invalidates choices");

  // 2. Harness-auth poll settling to succeeded invalidates choices.
  routes["harness-auth/start"] = () => ({ state: "waiting", harness: "agy", attempt: "a1" });
  byText("js.settings.account.sign_in_again").click();
  await tick();
  assert.equal(timers.length, 1);
  routes["harness-auth/status"] = () => ({ sign_in: { state: "succeeded", harness: "agy", attempt: "a1" }, providers: [{ harness: "agy", available: true, auth_required: false, probed: true }] });
  await timers.shift()();
  await tick();
  assert.equal(invalidated, 2, "harness-auth poll success invalidates choices");

  // 3. Harness-auth reverify invalidates choices.
  routes["harness-auth/reverify"] = () => ({ harness: "agy", available: true });
  byText("js.settings.account.reverify").click();
  await tick();
  assert.equal(invalidated, 3, "harness-auth/reverify invalidates choices");

  // 4. Slot sign-in polling settling to succeeded invalidates choices.
  routes["slots/sign-in/start"] = () => ({ state: "waiting", harness: "codex", slot_id: "team", attempt: "s1", mode: "browser" });
  byText("js.settings.account.slot_add_account").click();
  await tick();
  routes["slots/sign-in/status"] = () => ({ state: "succeeded", harness: "codex", slot_id: "team", attempt: "s1" });
  assert.ok(timers.length >= 1);
  await timers.pop()();
  await tick();
  assert.equal(invalidated, 4, "slot sign-in poll success invalidates choices");
  assert.equal(statusRefreshes, 4);

  // Preserve Settings shell wrapper listener contract and cleanup while combobox owns reloadChoices.
  const settingsSrc = readAsset("dashboard-settings-render.js");
  const wrapperMatch = settingsSrc.match(/var onAccountChanged = (function \(event\) \{[\s\S]*?\n        \});/);
  assert.ok(wrapperMatch, "dashboard-settings-render.js defines the onAccountChanged wrapper");
  assert.match(settingsSrc, /addEventListener\("ws-account-changed",\s*onAccountChanged\)/);
  assert.match(settingsSrc, /removeEventListener\("ws-account-changed",\s*onAccountChanged\)/);
  const order = [];
  const applied = [];
  let renders = 0;
  const policyEntries = [{ key: "agent.disabled_harnesses", value: "" }];
  const wrapperCtx = vm.createContext({
    account: {
      refreshStatus() { order.push("refreshStatus"); }
    },
    adapterPolicy: {
      applyDisabledHarnesses(names) { order.push("apply"); applied.push(Array.from(names)); }
    },
    snapshot: { entries: policyEntries },
    renderCounts() { renders++; }
  });
  wrapperCtx.state = wrapperCtx;
  const onAccountChanged = vm.runInContext("(" + wrapperMatch[1] + ")", wrapperCtx);
  onAccountChanged({ detail: { disabled_harnesses: ["codex", "werk"] } });
  assert.deepEqual(order, ["refreshStatus", "apply"], "refreshStatus runs before applying disabled_harnesses");
  assert.deepEqual(applied, [["codex", "werk"]]);
  assert.equal(policyEntries[0].value, "codex,werk");
  assert.equal(renders, 1);
  onAccountChanged({ detail: { unrelated: true } });
  assert.deepEqual(order, ["refreshStatus", "apply", "refreshStatus"]);
  assert.equal(applied.length, 1);
  assert.equal(renders, 1);
  onAccountChanged(undefined);
  assert.equal(order.filter(step => step === "refreshStatus").length, 3);
  assert.equal(reloaded, 0);
});

test("New Session invalidates closed cache and live-reloads open modal on account-changed", () => {
  const fetches = [];
  let rpActive = null;
  const claudeDown = { harness: "claude", lead: true, available: false, error: "not signed in", models: [], efforts: [], permission_modes: [] };
  const claudeReady = { harness: "claude", lead: true, available: true, models: [{ id: "opus" }, { id: "sonnet" }], efforts: ["low", "high"], permission_modes: ["auto", "plan"] };
  const codexReady = { harness: "codex", lead: true, available: true, models: [{ id: "gpt-5" }], efforts: ["medium"], permission_modes: ["read-only"] };

  const env = makeEnv({
    supChoices: { harnesses: [claudeDown, codexReady] },
    tkFetch(path, opt, cb) {
      assert.equal(path, "/support/choices");
      fetches.push(cb);
    }
  });
  env.c.rp = { get P() { return rpActive; } };
  env.c.rpLive = (p, gen) => rpActive === p && p.gen === gen;
  const { p, btn, seg, start } = env;

  // 1. Closed New Session modal receives account-changed: stale supChoices cleared so next open waits for fresh choices.
  rpActive = null;
  env.c.permAccountChanged();
  assert.equal(env.c.supChoices, null);
  rpActive = p;
  p.open("root", "name", btn);
  assert.equal(p.loading, true, "cleared cache forces loading wait until fresh choices arrive");
  assert.equal(fetches.length, 1);

  // 2. account-changed arrives while initial P.open fetch is still in flight:
  // restarts the initial read immediately; the invalidated response is ignored.
  env.c.permAccountChanged();
  assert.equal(p.loading, true, "restart keeps waiting for fresh choices");
  assert.equal(fetches.length, 2, "account-changed restarts the pending initial read");
  fetches.shift()(200, { harnesses: [claudeDown, codexReady] });
  assert.equal(p.loading, true, "stale pre-change response cannot finish the open");
  assert.equal(fetches.length, 1);
  fetches.shift()(200, { harnesses: [claudeDown, codexReady] });
  assert.equal(p.loading, false);
  assert.equal(p.harness, "codex", "unavailable claude reroutes during initial open selection");

  // 3. Open modal picks codex + types custom text; a refresh finishes with claude now available.
  env.typeModel("gpt-5");
  p.permSync(true);
  assert.equal(fetches.length, 1);
  fetches.shift()(200, { harnesses: [claudeReady, codexReady] });
  const claudeBtn = env.find(seg, e => e.attrs["data-harness"] === "claude");
  assert.equal(claudeBtn.disabled, false, "newly ready claude button enables live in open modal");
  assert.equal(env.modelInput.value, "gpt-5", "existing model selection is preserved");
  assert.equal(start.disabled, false);

  // 4. Subsequent account-changed while modal stays open triggers immediate live refresh without dropping UI.
  env.c.permAccountChanged();
  assert.equal(fetches.length, 1);
  fetches.shift()(200, { harnesses: [claudeReady, { ...codexReady, models: [{ id: "gpt-5" }, { id: "gpt-5.4" }] }] });
  assert.deepEqual(env.modelOptions(), ["gpt-5", "gpt-5.4"]);
  env.typeModel("");
  assert.deepEqual(env.modelOptions(), ["", "gpt-5", "gpt-5.4"]);

  // 5. Real doc event listener in dashboard-lead-permissions.js invokes permSync(true) and supAccountChanged().
  const docListeners = {};
  let syncCalls = 0;
  let supCalls = 0;
  const lpCtx = vm.createContext({
    mode: "index",
    root: { hasAttribute: () => false },
    supChoices: { harnesses: [codexReady] },
    doc: {
      body: { appendChild() {} },
      addEventListener(t, fn) { (docListeners[t] ||= []).push(fn); }
    },
    rp: { P: { permSync(v) { if (v) syncCalls++; } } },
    supAccountChanged() { supCalls++; },
    supHarness: () => null,
    tkFetch: () => {},
    wsT: k => k,
    mk: () => ({ appendChild() {}, setAttribute() {}, classList: { toggle() {} }, style: {}, addEventListener() {} }),
    rpBtn: () => ({ addEventListener() {} }),
    rpId: () => "id"
  });
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-lead-permissions.js"), lpCtx);
  assert.equal((docListeners["ws-account-changed"] || []).length, 1);
  for (const fn of docListeners["ws-account-changed"]) fn({});
  assert.equal(syncCalls, 1);
  assert.equal(supCalls, 1);
  assert.equal(lpCtx.supChoices.wsStale, true);
});

test("New Session excludes disabled harnesses on account changes, restores on re-enable, and ignores stale choices callbacks", () => {
  const fetches = [];
  const claudeReady = { harness: "claude", lead: true, available: true, models: [{ id: "opus" }], efforts: ["low"], permission_modes: ["auto"] };
  const codexReady = { harness: "codex", lead: true, available: true, models: [{ id: "gpt-5" }], efforts: ["medium"], permission_modes: ["read-only"] };
  const werkReady = { harness: "werk", lead: true, available: true, models: [{ id: "m1", provider: "openrouter" }], efforts: ["low"], permission_modes: [] };
  const env = makeEnv({
    supChoices: { harnesses: [claudeReady, codexReady, werkReady], disabled_harnesses: ["codex"] },
    tkFetch(path, opt, cb) {
      assert.equal(path, "/support/choices");
      fetches.push(cb);
    }
  });
  env.c.supChoicesGen = 0;
  const { p, btn, seg } = env;
  env.c.rp = { P: p };
  const harnessButtons = () => env.all(seg, e => e.attrs && e.attrs["data-harness"]).map(e => e.attrs["data-harness"]);

  p.open("root", "name", btn);
  assert.deepEqual(harnessButtons(), ["claude", "werk"], "initial disabled_harnesses hides codex before the refresh resolves");
  assert.equal(p.loading, false, "held choices answer immediately");
  assert.equal(fetches.length, 1);
  const oldPolicyGen = env.c.wsHarnessPolicyGen();

  // Account event disables werk and re-enables codex; the in-flight pre-change
  // response must not resurrect werk or overwrite the new policy.
  env.doc.dispatchEvent({ type: "ws-account-changed", detail: { disabled_harnesses: ["werk"] } });
  assert.deepEqual(Array.from(env.c.wsDisabledHarnessNames()), ["werk"]);
  assert.equal(env.c.supChoices.wsStale, true);
  assert.equal(fetches.length, 2, "account event starts a fresh choices read");
  fetches[0](200, { harnesses: [claudeReady, codexReady, werkReady], disabled_harnesses: [] });
  assert.deepEqual(Array.from(env.c.wsDisabledHarnessNames()), ["werk"], "stale pre-change choices cannot re-enable werk");
  assert.equal(env.c.wsAdoptChoicesDisabled({ disabled_harnesses: ["codex"] }, oldPolicyGen), false, "stale policy generation callback is rejected");
  assert.deepEqual(Array.from(env.c.wsDisabledHarnessNames()), ["werk"]);
  assert.equal(fetches.length, 2);
  fetches[1](200, { harnesses: [claudeReady, codexReady, werkReady], disabled_harnesses: ["werk"] });
  assert.deepEqual(harnessButtons(), ["claude", "codex"], "fresh choices hide werk and restore codex");

  // Re-enable through another account event and fresh choices restores the button.
  env.doc.dispatchEvent({ type: "ws-account-changed", detail: { disabled_harnesses: [] } });
  assert.equal(fetches.length, 3);
  fetches[2](200, { harnesses: [claudeReady, codexReady, werkReady], disabled_harnesses: [] });
  assert.deepEqual(harnessButtons(), ["claude", "codex", "werk"]);
  assert.deepEqual(Array.from(env.c.wsDisabledHarnessNames()), []);
});

test("New Session immediately clears a selected harness disabled by ws-account-changed, preserves drafts, and blocks Start", () => {
  const fetches = [];
  const claudeReady = { harness: "claude", lead: true, available: true, models: [{ id: "opus" }, { id: "sonnet" }], efforts: ["low", "high"], permission_modes: ["auto", "plan"], permission_levels: ["read-only"] };
  const codexReady = { harness: "codex", lead: true, available: true, models: [{ id: "gpt-5" }, { id: "gpt-5-mini" }], efforts: ["medium", "high"], permission_modes: ["read-only"], permission_levels: ["read-only"] };
  const savedRaw = JSON.stringify({ harness: "codex", harnesses: { codex: { model: "gpt-5", provider: "", mode: "read-only", effort: "medium", iso: "default" }, claude: { model: "opus", provider: "", mode: "plan", effort: "high", iso: "default" } }, whiteboardOnly: true });
  let writes = 0, stored = savedRaw;
  const env = makeEnv({
    supChoices: { harnesses: [claudeReady, codexReady], disabled_harnesses: [] },
    localStorage: { getItem: () => stored, setItem(k, v) { writes++; stored = v; } },
    tkFetch(path, opt, cb) { assert.equal(path, "/support/choices"); fetches.push(cb); }
  });
  env.c.supChoicesGen = 0;
  const { p, btn, seg, start, modelInput } = env;
  env.c.rp = { P: p };
  const harnessButtons = () => env.all(seg, e => e.attrs && e.attrs["data-harness"]).map(e => e.attrs["data-harness"]);
  const err = env.find(p.el, e => e.cls.split(/\s+/).includes("err"));

  p.open("root", "name", btn);
  assert.equal(p.loading, false);
  assert.equal(p.harness, "codex");
  assert.equal(modelInput.value, "gpt-5");
  assert.equal(fetches.length, 1);

  // Edit the active form so its per-harness draft differs from the saved record.
  env.typeModel("gpt-5-mini");
  env.pickEffort("high");
  p.level = "read-only";
  assert.equal(p.model, "gpt-5-mini");
  assert.equal(p.effort, "high");

  env.doc.dispatchEvent({ type: "ws-account-changed", detail: { disabled_harnesses: ["codex"] } });
  assert.deepEqual(harnessButtons(), ["claude"], "disabled harness disappears before fresh choices arrive");
  assert.equal(p.harness, "", "active form is not silently rerouted");
  assert.equal(p.model, "");
  assert.equal(modelInput.value, "");
  assert.equal(modelInput.disabled, true);
  assert.equal(p.effort, "");
  assert.equal(env.effortKnob.attrs["aria-disabled"], "true");
  assert.equal(p.level, "");
  assert.equal(start.disabled, true, "Start is blocked until an enabled target is chosen");
  assert.equal(err.hidden, false);
  assert.match(err.textContent, /js\.hb\.disabled\.title.*codex/);
  assert.equal(fetches.length, 2);
  assert.equal(writes, 0, "no saved record is rewritten");

  // The stale pre-change response is ignored; fresh choices keep the cleared form.
  fetches.shift()(200, { harnesses: [claudeReady, codexReady], disabled_harnesses: [] });
  assert.deepEqual(Array.from(env.c.wsDisabledHarnessNames()), ["codex"]);
  fetches.shift()(200, { harnesses: [claudeReady, codexReady], disabled_harnesses: ["codex"] });
  assert.deepEqual(harnessButtons(), ["claude"]);
  assert.equal(p.harness, "");
  assert.equal(start.disabled, true);
  assert.equal(err.hidden, false);

  // Choosing an enabled target clears the hint and re-enables Start.
  env.pickHarness("claude");
  assert.equal(p.harness, "claude");
  assert.equal(err.hidden, true);
  assert.equal(err.textContent, "");
  assert.equal(start.disabled, false);
  assert.equal(modelInput.value, "opus");

  // Re-enabling restores the button and its preserved per-harness draft.
  env.doc.dispatchEvent({ type: "ws-account-changed", detail: { disabled_harnesses: [] } });
  fetches.shift()(200, { harnesses: [claudeReady, codexReady], disabled_harnesses: [] });
  assert.deepEqual(harnessButtons(), ["claude", "codex"]);
  env.pickHarness("codex");
  assert.equal(p.harness, "codex");
  assert.equal(modelInput.value, "gpt-5-mini", "per-harness draft survives the disable");
  assert.equal(p.effort, "high");
  assert.equal(writes, 0, "saved records stay untouched");
  assert.equal(stored, savedRaw);
});

test("New Session restarts the initial choices read on account-changed during cold open and ignores the stale response", () => {
  const fetches = [];
  const claudeReady = { harness: "claude", lead: true, available: true, models: [{ id: "opus" }], efforts: ["low"], permission_modes: ["auto"] };
  const codexReady = { harness: "codex", lead: true, available: true, models: [{ id: "gpt-5" }], efforts: ["medium"], permission_modes: ["read-only"] };
  const werkReady = { harness: "werk", lead: true, available: true, models: [{ id: "m1", provider: "openrouter" }], efforts: ["low"], permission_modes: [] };
  const env = makeEnv({
    supChoices: null,
    tkFetch(path, opt, cb) { assert.equal(path, "/support/choices"); fetches.push(cb); }
  });
  env.c.supChoicesGen = 0;
  const { p, btn, seg, start } = env;
  env.c.rp = { P: p };
  const harnessButtons = () => env.all(seg, e => e.attrs && e.attrs["data-harness"]).map(e => e.attrs["data-harness"]);

  p.open("root", "name", btn);
  assert.equal(p.loading, true);
  assert.equal(fetches.length, 1);

  // Account change arrives while the first choices request is still pending.
  env.doc.dispatchEvent({ type: "ws-account-changed", detail: { disabled_harnesses: ["werk"] } });
  assert.equal(p.loading, true);
  assert.equal(fetches.length, 2, "account change restarts the pending initial read immediately");
  assert.deepEqual(Array.from(env.c.wsDisabledHarnessNames()), ["werk"]);

  // The invalidated first response must not complete the open or overwrite policy.
  fetches.shift()(200, { harnesses: [claudeReady, codexReady, werkReady], disabled_harnesses: [] });
  assert.equal(p.loading, true, "stale response cannot finish the open");
  assert.equal(env.c.supChoices, null);
  assert.deepEqual(Array.from(env.c.wsDisabledHarnessNames()), ["werk"]);
  assert.equal(fetches.length, 1);

  // The fresh response completes loading with the current policy.
  fetches.shift()(200, { harnesses: [claudeReady, codexReady, werkReady], disabled_harnesses: ["werk"] });
  assert.equal(p.loading, false);
  assert.equal(p.harness, "claude");
  assert.deepEqual(harnessButtons(), ["claude", "codex"]);
  assert.equal(start.disabled, false);
  assert.deepEqual(Array.from(env.c.wsDisabledHarnessNames()), ["werk"]);
});

test("Tracker and lead choices discard reversed pre-account-change responses", () => {
  const trackerRequests = [];
  let trackerRedraws = 0;
  const tracker = vm.createContext({
    wsT: k => k,
    harnessPopoverPlace() {},
    harnessPopoverDraw() { trackerRedraws++; },
    tkErrText: (status, value) => value && value.error || String(status),
    tkFetch(path, options, done) {
      assert.equal(path, "/support/choices");
      trackerRequests.push(done);
    }
  });
  vm.runInContext(readAsset("dashboard-tracker-support.js"), tracker);
  const oldTracker = { harness: "codex", models: [{ id: "old-model" }] };
  const newTracker = { harness: "codex", models: [{ id: "new-model" }] };
  const chat = { id: "store", loaded: true, pop: true, selecting: false, conv: null, sel: null };
  tracker.supChats = { store: chat };
  tracker.supChoices = { harnesses: [oldTracker] };
  tracker.supDraw = () => { trackerRedraws++; };
  tracker.trackerHarnessAdapter(chat).load(() => { trackerRedraws++; });
  tracker.supAccountChanged();
  assert.equal(trackerRequests.length, 2);
  trackerRequests[1](200, { harnesses: [newTracker] });
  const redrawsAfterNew = trackerRedraws;
  trackerRequests[0](200, { harnesses: [oldTracker] });
  assert.deepEqual(tracker.supChoices.harnesses[0].models, [{ id: "new-model" }]);
  assert.equal(tracker.supChoicesBusy, false);
  assert.equal(trackerRedraws, redrawsAfterNew, "stale Tracker response does not redraw the picker");
  tracker.trackerHarnessAdapter(chat).load(() => { trackerRedraws++; });
  tracker.supAccountChanged();
  assert.equal(trackerRequests.length, 4);
  const redrawsBeforeStaleBusy = trackerRedraws;
  trackerRequests[2](200, { harnesses: [oldTracker] });
  assert.equal(tracker.supChoicesBusy, true, "stale Tracker response cannot release the replacement request");
  assert.equal(trackerRedraws, redrawsBeforeStaleBusy);
  trackerRequests[3](200, { harnesses: [newTracker] });
  assert.equal(tracker.supChoicesBusy, false);

  const leadRequests = [];
  let leadDone = 0;
  let leadRefreshes = 0;
  let leadAccountChanged = 0;
  const lead = vm.createContext({
    mode: "index",
    root: { hasAttribute: () => false },
    supChoices: { harnesses: [oldTracker] },
    supChoicesGen: 0,
    supAccountChanged() { lead.supChoicesGen++; leadAccountChanged++; },
    doc: {
      body: { appendChild() {} },
      addEventListener(type, fn) { if (type === "ws-account-changed") lead.accountChanged = fn; }
    },
    rp: { P: { permSync(on) { if (on) lead.startReplacement(); } } },
    supHarness: () => null,
    tkFetch(path, options, done) {
      assert.equal(path, "/support/choices");
      leadRequests.push(done);
    },
    wsT: k => k,
    mk: () => ({ appendChild() {}, setAttribute() {}, classList: { toggle() {} }, style: {}, addEventListener() {} }),
    rpBtn: () => ({ addEventListener() {} }),
    rpId: () => "id"
  });
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-lead-permissions.js"), lead);
  lead.startReplacement = () => lead.leadChoices(() => { leadDone++; }, () => { leadRefreshes++; }, () => true);
  lead.leadChoices(() => { leadDone++; }, () => { leadRefreshes++; }, () => true);
  assert.equal(leadRequests.length, 1);
  lead.accountChanged({});
  assert.equal(leadAccountChanged, 1);
  assert.equal(leadRequests.length, 2);
  leadRequests[1](200, { harnesses: [newTracker] });
  const leadRefreshesAfterNew = leadRefreshes;
  const leadDoneAfterNew = leadDone;
  leadRequests[0](200, { harnesses: [oldTracker] });
  assert.deepEqual(lead.supChoices.harnesses[0].models, [{ id: "new-model" }]);
  assert.equal(leadRefreshes, leadRefreshesAfterNew, "stale lead response does not refresh the picker");
  assert.equal(leadDone, leadDoneAfterNew, "stale lead response does not complete the pending read");
});

test("Lead manual reload discards a stale reply after a policy change without an account event", () => {
  const requests = [];
  const doneCalls = [];
  const heldChoices = {
    harnesses: [
      { harness: "claude", lead: true, available: true, models: [{ id: "opus" }], efforts: ["low"], permission_levels: ["read-only"] },
      { harness: "pi-rpc", lead: true, available: true, models: [{ id: "held-pi" }], efforts: ["low"], permission_levels: [] }
    ],
    disabled_harnesses: [],
    wsEpoch: 0
  };
  const lead = vm.createContext({
    mode: "index",
    root: { hasAttribute: () => false },
    supChoices: heldChoices,
    supChoicesGen: 0,
    doc: {
      body: { appendChild() {} },
      addEventListener() {}
    },
    rp: { P: {} },
    supHarness: () => null,
    tkFetch(path, options, done) {
      assert.equal(path, "/support/choices");
      requests.push(done);
    },
    wsT: k => k,
    mk: () => ({ appendChild() {}, setAttribute() {}, classList: { toggle() {} }, style: {}, addEventListener() {} }),
    rpBtn: () => ({ addEventListener() {} }),
    rpId: () => "id"
  });
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-lead-permissions.js"), lead);
  const request = lead.beginLeadChoices();
  lead.leadChoices((...args) => { doneCalls.push(args); }, null, () => true, null, request);
  assert.equal(requests.length, 1);
  assert.deepEqual(doneCalls, [], "a manual reload waits for its choices GET");

  assert.deepEqual(Array.from(lead.wsSetDisabledHarnesses(["pi-rpc"])), ["pi-rpc"]);
  requests[0](200, {
    harnesses: [
      { harness: "claude", lead: true, available: true, models: [{ id: "opus" }], efforts: ["low"], permission_levels: ["read-only"] },
      { harness: "pi-rpc", lead: true, available: true, models: [{ id: "stale-pi" }], efforts: ["low"], permission_levels: [] }
    ],
    disabled_harnesses: []
  });

  assert.deepEqual(doneCalls, [[false]], "the stale manual reload finishes done(false) so the button is released");
  assert.deepEqual(Array.from(lead.wsDisabledHarnessNames()), ["pi-rpc"], "the newer policy survives the old response");
  assert.equal(lead.supChoices, heldChoices, "the held choices object stays intact");
  assert.deepEqual(Array.from(lead.supChoices.harnesses.map(h => h.harness)), ["claude", "pi-rpc"]);
  assert.deepEqual(Array.from(lead.supChoices.disabled_harnesses), []);
  assert.equal(lead.supChoices.wsEpoch, 0);

  // leadPreflight keeps its fail-closed disabled-harness semantics.
  lead.supHarness = name => ((lead.supChoices && lead.supChoices.harnesses) || []).find(h => h.harness === name) || null;
  const preflight = [];
  lead.leadPreflight("pi-rpc", null, (ok, h) => preflight.push([ok, h && h.harness]));
  assert.equal(requests.length, 2);
  const fresh = { harnesses: heldChoices.harnesses, disabled_harnesses: ["pi-rpc"] };
  requests[1](200, fresh);
  assert.deepEqual(preflight, [[false, "pi-rpc"]], "leadPreflight refuses a disabled harness");
  assert.deepEqual(Array.from(lead.wsDisabledHarnessNames()), ["pi-rpc"]);
  const allowed = [];
  lead.leadPreflight("claude", null, ok => allowed.push(ok));
  assert.equal(requests.length, 3);
  requests[2](200, { ...fresh });
  assert.deepEqual(allowed, [true], "leadPreflight still admits an enabled harness");
});

test("Tracker account invalidation after picker close releases the choices gate", () => {
  const requests = [];
  let redraws = 0;
  const tracker = vm.createContext({
    wsT: k => k,
    harnessPopoverPlace() {},
    harnessPopoverDraw() { redraws++; },
    tkErrText: (status, value) => value && value.error || String(status),
    tkFetch(path, options, done) {
      assert.equal(path, "/support/choices");
      requests.push(done);
    }
  });
  vm.runInContext(readAsset("dashboard-tracker-support.js"), tracker);
  const oldChoices = { harness: "codex", models: [{ id: "old-model" }] };
  const newChoices = { harness: "codex", models: [{ id: "new-model" }] };
  const chat = { id: "store", loaded: true, pop: true, selecting: false, conv: null, sel: null };
  tracker.supChats = { store: chat };
  tracker.supChoices = { harnesses: [oldChoices] };
  tracker.trackerHarnessAdapter(chat).load(() => { redraws++; });
  assert.equal(requests.length, 1);

  chat.pop = false;
  tracker.supAccountChanged();
  assert.equal(tracker.supChoicesBusy, false, "closed picker invalidation releases the shared choices gate");
  requests[0](200, { harnesses: [oldChoices] });
  assert.deepEqual(tracker.supChoices.harnesses[0].models, [{ id: "old-model" }]);

  chat.pop = true;
  tracker.trackerHarnessAdapter(chat).load(() => { redraws++; });
  assert.equal(requests.length, 2, "reopening the picker starts a replacement request");
  requests[1](200, { harnesses: [newChoices] });
  assert.deepEqual(tracker.supChoices.harnesses[0].models, [{ id: "new-model" }]);
  assert.equal(tracker.supChoicesBusy, false);
  assert.equal(redraws, 2);
});

test("Onboarding harness step reloads choices on ws-account-changed and harness-auth completion", async () => {
  const { doc } = createFakeDOM();
  const en = readLocale("en");
  const parentListeners = {};
  const parentDoc = {
    addEventListener(type, fn) { (parentListeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { parentListeners[type] = (parentListeners[type] || []).filter(f => f !== fn); }
  };
  const win = { document: doc, parent: { document: parentDoc } };
  let pollFn = null;
  const ctx = vm.createContext({ window: win, document: doc, setInterval: fn => { pollFn = fn; return 1; }, clearInterval: () => { pollFn = null; } });
  vm.runInContext(readAsset("dashboard-onboarding-harness.js"), ctx, { filename: "dashboard-onboarding-harness.js" });

  let ready = false;
  let choicesFetches = 0;
  let authState = "waiting";
  const host = doc.createElement("div");
  doc.body.append(host);
  const el = (tag, cls, text) => { const n = doc.createElement(tag); if (cls) n.className = cls; if (text !== undefined) n.textContent = text; return n; };
  const button = (cls, text, fn) => { const b = el("button", cls, text); b.type = "button"; if (fn) b.addEventListener("click", fn); return b; };

  const ctrl = win.WsOnboarding.harness.mount({
    t: (k, ...a) => { let s = en[k] || k; a.forEach((v, i) => { s = s.replaceAll("{" + i + "}", String(v)); }); return s; },
    el, button, state: {},
    openSettings: () => {},
    api: async url => {
      if (url === "/support/choices") {
        choicesFetches++;
        return { ok: true, data: { harnesses: [{ harness: "codex", available: ready, lead: true }] } };
      }
      return {
        ok: true,
        data: {
          harness_auth: [{ harness: "codex", available: ready, auth_required: !ready && authState !== "succeeded", sign_in: { attempt: "a1", state: authState } }],
          pi_runtime: { installed: false }
        }
      };
    },
    postJson: async () => ({ ok: true, status: 200, data: { attempt: "a1", state: "waiting" } })
  }, host);

  await tick();
  assert.equal(choicesFetches, 1);
  assert.equal(host.querySelector('.wob-card[data-harness="codex"]').getAttribute("data-state"), "missing");

  // External ws-account-changed reloads choices + status.
  ready = true;
  authState = "succeeded";
  for (const fn of parentListeners["ws-account-changed"] || []) fn({});
  await tick();
  assert.equal(choicesFetches, 2);
  assert.equal(host.querySelector('.wob-card[data-harness="codex"]').getAttribute("data-state"), "ready");

  // Dispose removes listener.
  ctrl.dispose();
  assert.equal((parentListeners["ws-account-changed"] || []).length, 0);
  assert.equal(pollFn, null);
});
