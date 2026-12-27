const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { fakeDoc, railFixture, mediaFixture } = require("./testdata/companion-fake-dom.cjs");

// Scenery is independent of the companion level: a chosen scene keeps a scenery-only
// stage (rail window, no character) alive at Off and Messenger, the Messenger host
// coexists with it, and the avatar level swaps it for the avatar stage. This drives the
// shell host's real gate block over the real companion bundle (stage, layout, bay, stage
// window, Messenger host) in a fake DOM: only the scene engine, the VRM runtime and the
// network are doubles, so the slot ownership handoff is the code's own, not a test flag.

const assets = name => fs.readFileSync(name.startsWith("wb/") ? path.join(__dirname, "../wswhiteboard/assets", name.slice(3)) : path.join(__dirname, "assets", name), "utf8");
const settle = () => new Promise(r => setImmediate(r));

function bundleFiles() {
  const pages = fs.readFileSync(path.join(__dirname, "pages.go"), "utf8");
  const block = pages.slice(pages.indexOf("var companionScriptFiles"), pages.indexOf("var companionStyleFiles"));
  const files = block.match(/"[^"]+\.js"/g).map(s => s.slice(1, -1));
  assert.ok(files.includes("dashboard-companion-stage.js") && files.includes("dashboard-companion-messenger-host.js"));
  return files;
}

function load({ width = 1680, height = 960 } = {}) {
  const doc = fakeDoc();
  const media = mediaFixture({ wide: true });
  const frames = [];
  let now = 0;
  const win = {
    innerWidth: width, innerHeight: height, devicePixelRatio: 1,
    location: { origin: "http://127.0.0.1:41234" },
    matchMedia: media.matchMedia,
    listeners: {},
    addEventListener(type, fn, opts) {
      (win.listeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener("abort", () => { win.listeners[type] = win.listeners[type].filter(f => f !== fn); });
    },
    removeEventListener(type, fn) { win.listeners[type] = (win.listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(event) { for (const fn of [...(win.listeners[event.type] || [])]) fn(event); },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    WsShell: { companionContext: () => ({ rid: "r1", frames: [] }) },
    // Shader-pack and weather transport are not under test: no packs, no weather.
    WsShaderPackFeed: { resolve: () => null, subscribe: () => () => {}, acquire: () => () => {}, load: async () => null },
    WsWeatherFeed: { subscribe: () => () => {} },
    wsCompanionStageWindow: "legacy",
    wsCompanionSceneModules: {}
  };
  const fetches = [];
  const fetch = async url => {
    fetches.push(String(url));
    return { ok: true, status: 200, json: async () => ({ seq: 1, state: "laptop_ambient", posture: "laptop", messages: [], unreadClient: 0, unreadAgent: 0, tier1Summary: [], ready: true }) };
  };
  win.fetch = fetch;
  const observers = [];
  const context = vm.createContext({
    URLSearchParams, AbortController, URL, document: doc,
    setTimeout: (fn, ms) => (ms >= 60000 ? 0 : setTimeout(fn, ms)), clearTimeout,
    setInterval: () => 0, clearInterval() {},
    performance: { now: () => now }, fetch, wsT: k => k, console,
    Event: class { constructor(type) { this.type = type; } },
    CustomEvent: class { constructor(type, init) { this.type = type; this.detail = init?.detail; } },
    MutationObserver: class {
      constructor(fn) { this.fn = fn; this.targets = new Set(); this.options = new Map(); observers.push(this); }
      observe(target, options) { if (target) { this.targets.add(target); this.options.set(target, options || {}); } }
      disconnect() { this.targets.clear(); this.options.clear(); }
    },
    ResizeObserver: class { observe() {} disconnect() {} },
    requestAnimationFrame: fn => frames.push(fn),
    cancelAnimationFrame() {},
    window: win
  });
  context.globalThis = context;
  win.document = doc;
  win.requestAnimationFrame = context.requestAnimationFrame;
  win.cancelAnimationFrame = context.cancelAnimationFrame;
  win.performance = context.performance;
  doc.documentElement.style = { setProperty() {}, removeProperty() {} };
  require("./testdata/appearance-bootstrap.cjs")(win, doc);
  const rail = railFixture(doc);
  const rlist = doc.createElement("div");
  rlist.id = "rlist";
  rail.rail.append(rlist);
  rail.rail.rect = { left: 0, top: 0, right: 280, bottom: 934, width: 280, height: 934 };
  rail.slot.rect = { left: 0, top: 700, right: 280, bottom: 934, width: 280, height: 234 };

  // The real bundle in the shipped load order, joined as script_bundles.go serves it:
  // some IIFEs span several files, so no file is evaluated on its own.
  vm.runInContext(bundleFiles().map(assets).join(""), context, { filename: "companion-bundle.js" });
  const C = win.WsCompanion;

  // Doubles: the scene engine and the VRM runtime. Counters make "never loaded" observable.
  const spy = { engineMounts: [], vrmRuntime: 0, packLoader: 0, rig: 0, adapter: 0, stageMounts: [], sceneryEvents: [] };
  C.stageWindowImport = async () => ({
    mount: async (opts) => {
      const handle = {
        disposed: 0, presets: [], binds: 0, wakes: 0, opts,
        wake() { this.wakes++; }, bind() { this.binds++; }, setPreset(id) { this.presets.push(id); }, setOptions() {},
        applyWeatherState() {}, onShaderPackEvent() { return () => {}; }, async setShaderPack() { return { ok: true }; },
        dispose() { this.disposed++; }, debugState() { return { ready: true, frames: 1 }; }
      };
      spy.engineMounts.push(handle);
      return handle;
    }
  });
  const realRuntime = C.vrmExprInternals?.loadVrmRuntime;
  if (C.vrmExprInternals) C.vrmExprInternals.loadVrmRuntime = (...a) => { spy.vrmRuntime++; return realRuntime?.(...a); };
  // The stage builds a pack loader on every mount; what matters is whether it ever loads a pack.
  const realPackLoader = C.packLoader;
  C.packLoader = (...a) => {
    const loader = realPackLoader(...a);
    const load = loader.load;
    loader.load = (...b) => { spy.packLoader++; return load.apply(loader, b); };
    return loader;
  };
  for (const name of ["makeVrmRig", "makeVrmAdapter"]) {
    const real = C[name];
    C[name] = (...a) => { spy[name === "makeVrmRig" ? "rig" : "adapter"]++; return real?.(...a); };
  }
  const realMount = C.mount;
  C.mount = (config, mute, openSettings, onEntryPlace, opts) => {
    const handle = realMount(config, mute, openSettings, onEntryPlace, opts);
    const entry = { opts, handle, disposed: false };
    const dispose = handle.dispose;
    handle.dispose = (...a) => { entry.disposed = true; return dispose.apply(handle, a); };
    spy.stageMounts.push(entry);
    return handle;
  };
  win.addEventListener("ws-companion-scenery-dock", () => spy.sceneryEvents.push(!!C.sceneryDockOwned));

  // The shell host's real gate block, run as-is against that real WsCompanion.
  const src = assets("dashboard-shell-companion.js");
  const start = src.indexOf("  var shCompanion = null");
  const end = src.length;
  assert.ok(start >= 0 && end > start, "dashboard-shell-companion.js companion gate block found");
  const sends = [];
  Object.assign(context, { __send: (kind, active) => sends.push([kind, active]), __opened: [] });
  vm.runInContext(`var shWant = null, shOn = null;
function shSend(ent, kind, m) { __send(kind, m && m.active); }
function shOpenSettings(url, opener) { __opened.push([String(url), opener]); }
${src.slice(start, end)}
window.__configure = shCompanionConfigure;
window.__state = function () { return { kind: shCompanionKind, stage: shCompanion, host: shCompanionHost }; };
`, context, { filename: "dashboard-shell-companion.js" });

  const flush = async () => {
    for (let i = 0; i < 4; i++) {
      await settle();
      const run = frames.splice(0);
      for (const fn of run) fn(0);
      // The rail's attribute mutations notify only currently observing observers, as in a browser.
      observers.filter(o => o.targets.size > 0).forEach(o => o.fn([]));
      await settle();
    }
  };
  // Frames only: observers fire just when a test delivers the mutation they watch.
  const flushFrames = async () => {
    for (let i = 0; i < 4; i++) {
      await settle();
      for (const fn of frames.splice(0)) fn(0);
      await settle();
    }
  };
  // A browser childList mutation on target reaches only observers watching its child list.
  const deliverChildList = target => {
    for (const o of observers.filter(o => o.options.get(target)?.childList)) o.fn([{ type: "childList", target }]);
  };
  return { advance: ms => { now += ms; }, doc, win, C, M: win.WsCompanionMessenger, spy, sends, media, rail: rail.rail, slot: rail.slot, observers, flush, flushFrames, pendingFrames: () => frames.length, deliverChildList, configure: win.__configure, state: win.__state, fetches };
}

const entryBox = h => h.doc.body.all().concat(h.rail.all()).find(el => el.className === "ws-companion-entry");
const SCENE = "ocean";

test("scenery stays independent across Off, Messenger and Avatar and releases the rail slot when it is switched off", async () => {
  const h = load();
  const { C, spy } = h;
  const slotOwnerEvents = () => spy.sceneryEvents.slice();

  // Off + scene on: a scenery-only stage, no host, no entry, no character.
  h.configure({ level: "off", enabled: false, stageScene: SCENE, windowMode: "bottom" });
  await h.flush();
  assert.equal(h.state().kind, "scenery", "scene on at Off mounts the scenery stage");
  assert.equal(h.state().host, null, "Off has no Messenger host");
  assert.equal(spy.stageMounts.length, 1);
  assert.equal(spy.stageMounts[0].opts?.sceneryOnly, true, "through the real sceneryOnly mount path");
  assert.equal(h.slot.hidden, false, "the stage opened the rail slot");
  assert.equal(h.rail.dataset.companionDock, "rail-slot");
  assert.equal(C.sceneryDockOwned, true, "ownership came from the stage's own layout, not a test flag");
  assert.deepEqual(slotOwnerEvents(), [true], "the scenery-dock event announced the claim");
  assert.equal(spy.engineMounts.length, 1, "the scene engine mounted into the rail bay");
  assert.equal(entryBox(h), undefined, "no Messenger entry exists at Off");

  // Messenger + scene on: the host joins the live scenery stage; its entry rides the held slot.
  h.configure({ level: "messenger", enabled: true, stageScene: SCENE, windowMode: "bottom" });
  await h.flush();
  assert.equal(h.state().kind, "scenery", "the scenery stage survives Off -> Messenger");
  assert.equal(spy.stageMounts.length, 1, "no remount: the stage was applied in place");
  assert.ok(h.state().host, "the Messenger host mounted");
  const box = entryBox(h);
  assert.ok(box, "the Messenger entry is available");
  assert.equal(box.dataset.place, "rail");
  assert.equal(box.parentNode, h.slot, "the entry rides the slot the scenery stage holds");
  assert.equal(h.slot.dataset.companionEntry, undefined, "the scenery stage owns the slot's attributes");
  assert.equal(C.sceneryDockOwned, true);
  assert.equal(spy.engineMounts[0].disposed, 0, "the scene did not restart for the host");

  // Avatar: the scenery stage and the host are replaced by the avatar stage.
  h.configure({ level: "avatar", enabled: true, stageScene: SCENE, windowMode: "bottom", pack: "" });
  await h.flush();
  assert.equal(h.state().kind, "avatar");
  assert.equal(h.state().host, null, "the host stands down at Avatar");
  assert.equal(spy.stageMounts.length, 2);
  assert.equal(spy.stageMounts[0].opts?.sceneryOnly, true);
  assert.equal(spy.stageMounts[0].disposed, true, "the scenery stage was disposed");
  assert.equal(spy.stageMounts[1].opts?.sceneryOnly, false, "the avatar stage is not scenery-only");
  assert.equal(C.sceneryDockOwned, false, "the scenery stage let go of the slot (the avatar stage owns it now)");
  assert.equal(spy.engineMounts[0].disposed, 1, "the scenery stage's scene engine was torn down with it");

  // Back to Messenger: the avatar stage goes, a fresh scenery stage + the host come back.
  h.configure({ level: "messenger", enabled: true, stageScene: SCENE, windowMode: "bottom" });
  await h.flush();
  assert.equal(h.state().kind, "scenery", "Avatar -> Messenger hands back to scenery while the scene is on");
  assert.equal(spy.stageMounts.length, 3);
  assert.equal(spy.stageMounts[1].disposed, true, "the avatar stage was disposed");
  assert.equal(spy.stageMounts[2].opts?.sceneryOnly, true);
  assert.ok(h.state().host, "the Messenger host is back");
  const back = entryBox(h);
  assert.ok(back, "the Messenger entry was not lost in the handoff");
  assert.equal(back.parentNode, h.slot);
  assert.equal(C.sceneryDockOwned, true);

  // Scene off at Messenger: the stage is disposed, the slot is released, the host keeps its entry.
  const before = slotOwnerEvents().length;
  h.configure({ level: "messenger", enabled: true, stageScene: "off", windowMode: "bottom" });
  await h.flush();
  assert.equal(h.state().kind, "", "scene off drops the stage");
  assert.equal(h.state().stage, null);
  assert.equal(spy.stageMounts[2].disposed, true);
  assert.equal(C.sceneryDockOwned, false, "ownership released");
  assert.equal(slotOwnerEvents().at(-1), false);
  assert.ok(slotOwnerEvents().length > before, "the release announced itself so the host re-claims the slot");
  assert.ok(h.state().host, "the Messenger host stays");
  const kept = entryBox(h);
  assert.ok(kept, "the entry survives the scene going away");
  assert.equal(kept.dataset.place, "rail", "and re-docks in the freed slot");
  assert.equal(h.slot.dataset.companionEntry, "1", "the host reclaims the slot attribute");

  // Off: the host is disposed, nothing is left behind.
  h.configure({ level: "off", enabled: false, stageScene: "off", windowMode: "bottom" });
  await h.flush();
  assert.equal(h.state().host, null);
  assert.equal(h.state().kind, "");
  assert.equal(entryBox(h), undefined, "no entry remains");
  assert.equal(h.slot.children.length, 0, "and no DOM in the slot");
  assert.equal(h.slot.hidden, true, "the slot is handed back");
  assert.equal(h.rail.dataset.companionDock, undefined);
  assert.equal(C.sceneryDockOwned, false);

  assert.deepEqual(spy.sceneryEvents, [true, false, true, false], "one claim/release announcement per scenery stage lifetime");
  // Scenery-only never touched the VRM stack. The avatar step is the only one allowed to.
  assert.equal(spy.engineMounts.every(e => e.disposed >= 1), true, "every scene engine handle was disposed");
  assert.deepEqual(h.sends.filter(s => s[1] === true).length, h.sends.filter(s => s[1] === false).length, "frame gates are balanced");
});

test("scenery-only mounts load no VRM runtime, pack, rig or adapter", async () => {
  const h = load();
  h.configure({ level: "off", enabled: false, stageScene: SCENE });
  h.configure({ level: "messenger", enabled: true, stageScene: SCENE });
  await h.flush();
  assert.equal(h.state().kind, "scenery");
  assert.deepEqual([h.spy.vrmRuntime, h.spy.packLoader, h.spy.rig, h.spy.adapter], [0, 0, 0, 0]);
  assert.deepEqual(h.fetches.filter(u => /pack|vrm/i.test(u)), [], "no pack or VRM fetch");
  h.configure({ level: "off", enabled: false, stageScene: "off" });
  assert.equal(h.state().kind, "");
});


for (const level of ["off", "messenger"]) {
  test(`scenery at ${level} settles without an avatar and wakes on activity and settings`, async () => {
    const h = load();
    h.advance(90000);
    h.configure({ level, enabled: level !== "off", stageScene: SCENE });
    await h.flush();
    const engine = h.spy.engineMounts.at(-1);
    assert.ok(engine);
    assert.equal(engine.opts.isIdle(), false);
    h.advance(90000);
    assert.equal(engine.opts.isIdle(), true, "scene scheduler reaches idle without avatar frames");
    const wakesBeforeInput = engine.wakes;
    engine.opts.activity();
    assert.equal(engine.wakes, wakesBeforeInput, "engine input avoids recursive wakes");
    assert.equal(engine.opts.isIdle(), false, "scene interaction wakes immediately");
    h.advance(90000);
    assert.equal(engine.opts.isIdle(), true);
    const wakesBeforeState = engine.wakes;
    h.state().stage.wake();
    assert.equal(engine.wakes, wakesBeforeState + 1, "state wake reaches the scene scheduler");
    assert.equal(engine.opts.isIdle(), false, "external state wake works without a rig");
    h.advance(90000);
    assert.equal(engine.opts.isIdle(), true);
    h.configure({ level, enabled: level !== "off", stageScene: SCENE, stageSceneTod: "night" });
    assert.equal(engine.opts.isIdle(), false, "settings wake the scene");
    h.configure({ level: "off", enabled: false, stageScene: "off" });
  });
}

for (const stageScene of ["off", "meadow"]) {
  test(`Messenger rail replacement restores the entry with scene ${stageScene}`, async () => {
    const h = load();
    h.configure({ level: "messenger", enabled: true, stageScene, windowMode: "menu-full" });
    await h.flush();
    const host = h.state().host;
    const box = host.entry.el;
    for (const open of [false, true]) {
      host.entry.setOpen(open);
      const oldSlot = h.rail.querySelector("#rail-companion-slot");
      const slot = h.doc.createElement("div");
      slot.id = "rail-companion-slot";
      slot.hidden = true;
      slot.rect = oldSlot.rect;
      oldSlot.replaceWith(slot);
      h.rail.removeAttribute("data-companion-dock");
      h.rail.style.removeProperty("--companion-slot");
      h.C.railSwapped();
      await h.flush();
      assert.equal(slot.contains(box), true);
      assert.equal(slot.hidden, false);
      assert.equal(box.dataset.place, "rail");
      assert.equal(h.rail.dataset.companionDock, "rail-slot");
      assert.ok(host.entry.anchorRect().width > 0);
    }
    h.configure({ level: "off", enabled: false, stageScene: "off" });
    assert.equal(h.C.messengerHost, null);
    h.C.railSwapped();
    await h.flush();
    assert.equal(box.parentNode, null, "disposed entry stays detached");
  });
}

test("a rail swap re-homes the scenery bay while the VRM stage lease is inactive", async () => {
  const h = load();
  h.configure({ level: "off", enabled: false, stageScene: SCENE, windowMode: "bottom" });
  await h.flush();
  // Settle: the generic flush re-fires every observer, so drain its last queued layout.
  await h.flushFrames();
  assert.equal(h.pendingFrames(), 0, "no layout work is queued before the swap");
  assert.equal(h.state().kind, "scenery");
  const lease = () => h.win.wsActivityLease.snapshot().owners["companion-stage"];
  assert.ok(lease()?.leases >= 1, "the scenery-only stage registered its VRM lease");
  assert.equal(lease().activeLeases, 0, "no VRM model: the stage lease is inactive");
  const oldList = h.rail.querySelector("#rlist");
  const bayIn = list => list.children.find(c => c.className === "rail-companion-window");
  const bay = bayIn(oldList);
  assert.ok(bay, "the scenery bay is mounted in the first rail list");
  const dock = h.rail.dataset.companionDock, slotVar = h.rail.style.getPropertyValue("--companion-slot");
  assert.equal(dock, "rail-slot");

  // The board swaps the rail region's children; #rail itself and its dock/style
  // attributes persist, so the stage window's attribute watch never fires.
  const slot = h.doc.createElement("div");
  slot.id = "rail-companion-slot";
  slot.className = "rail-companion-slot";
  slot.hidden = true;
  slot.rect = h.slot.rect;
  const list = h.doc.createElement("div");
  list.id = "rlist";
  for (const old of h.rail.children) old.parentNode = null;
  h.rail.replaceChildren(list, slot);
  h.deliverChildList(h.rail);
  h.C.railSwapped();
  await h.flushFrames();

  assert.equal(h.rail.dataset.companionDock, dock, "no dock attribute change drove this");
  assert.equal(h.rail.style.getPropertyValue("--companion-slot"), slotVar, "no slot style change drove this");
  // Identity checks: a failing equal() would deep-diff the cyclic fake DOM.
  assert.ok(bay.parentNode === list, "the bay moved into the new rail list");
  assert.ok(bayIn(oldList) === undefined, "nothing stays in the detached list");
  assert.equal(slot.hidden, false, "the replaced rail slot was re-opened");
  assert.equal(h.spy.engineMounts.length, 1, "the scene was re-homed, not remounted");
  assert.equal(h.spy.engineMounts[0].disposed, 0);
  assert.equal(lease().activeLeases, 0, "VRM work stays suspended");

  // Hidden documents do no placement work; becoming visible again catches up.
  h.doc.hidden = true;
  h.doc.visibilityState = "hidden";
  h.win.wsActivityLease.syncVisibility("visibilitychange");
  const hiddenList = h.doc.createElement("div");
  hiddenList.id = "rlist";
  const hiddenSlot = h.doc.createElement("div");
  hiddenSlot.id = "rail-companion-slot";
  hiddenSlot.hidden = true;
  hiddenSlot.rect = h.slot.rect;
  for (const old of h.rail.children) old.parentNode = null;
  h.rail.replaceChildren(hiddenList, hiddenSlot);
  h.C.railSwapped();
  await h.flushFrames();
  assert.ok(bay.parentNode === list, "hidden: the bay is not moved");
  assert.equal(hiddenSlot.hidden, true, "hidden: the slot is not laid out");
  h.doc.hidden = false;
  h.doc.visibilityState = "visible";
  h.win.wsActivityLease.syncVisibility("visibilitychange");
  await h.flushFrames();
  assert.ok(bay.parentNode === hiddenList, "visible again: the bay follows the swapped rail");
  assert.equal(hiddenSlot.hidden, false);
  h.configure({ level: "off", enabled: false, stageScene: "off" });
});

test("stageWindow with wsActivityLease wakes from initial backend off when #rail gets dock/slot attributes", async () => {
  const h = load();
  assert.ok(h.win.wsActivityLease, "wsActivityLease is loaded in the companion bundle");
  const sw = h.C.stageWindow(h.rail, () => "ocean", () => false, () => {}, { windowMode: () => "bottom" });

  assert.equal(sw.debugState().backend, "off");
  assert.equal(h.rail.dataset.companionWindowMode, undefined);
  assert.equal(h.spy.engineMounts.length, 0);
  assert.equal(h.win.wsActivityLease.snapshot().owners["companion-stage-window"].activeLeases, 0,
    "scenery-window lease stays inactive while backend is off");
  assert.equal(h.observers.some(o => o.targets.has(h.rail)), true,
    "rail dock/slot observer is attached even while backend is off");

  // Simulate layout setting #rail dock + slot attributes and firing active rail observers.
  h.rail.dataset.companionDock = "rail-slot";
  h.rail.style.setProperty("--companion-slot", "240px");
  h.observers.filter(o => o.targets.has(h.rail)).forEach(o => o.fn([]));
  await settle();

  assert.equal(sw.debugState().backend, "legacy");
  assert.equal(h.rail.dataset.companionWindowMode, "bottom");
  assert.equal(h.spy.engineMounts.length, 1, "scenery module mounted on dock/slot mutation");
  const rlist = h.rail.querySelector("#rlist");
  const bay = rlist.children.find(c => c.className === "rail-companion-window");
  assert.ok(bay, "scenery bay mounted inside #rlist");
  assert.ok(bay.children.some(c => c.tagName === "CANVAS"), "scenery canvas mounted in bay");
  assert.equal(h.win.wsActivityLease.snapshot().owners["companion-stage-window"].activeLeases, 1);

  // Document hide suspends both window and watch leases and detaches observers.
  h.doc.hidden = true;
  h.doc.visibilityState = "hidden";
  h.win.wsActivityLease.syncVisibility("visibilitychange");
  assert.equal(h.observers.filter(o => o.targets.has(h.rail)).length, 0, "hidden document detaches rail observer");
  assert.equal(h.win.wsActivityLease.snapshot().totals.activeLeases, 0);

  // Document visible resumes observers and wakes the scenery engine.
  h.doc.hidden = false;
  h.doc.visibilityState = "visible";
  h.win.wsActivityLease.syncVisibility("visibilitychange");
  assert.equal(h.observers.some(o => o.targets.has(h.rail)), true, "visible document reattaches rail observer");
  assert.ok(h.spy.engineMounts[0].wakes >= 1);

  sw.dispose();
  assert.equal(sw.debugState().backend, "off");
  assert.equal(h.observers.filter(o => o.targets.has(h.rail)).length, 0);
  assert.equal(h.win.wsActivityLease.snapshot().totals.leases, 0);
});

test("avatar VRM load completion wakes stageWindow, sets window-mode attributes, and mounts scenery", async () => {
  const h = load();
  let deliverPack = null;
  h.C.packLoader = activate => ({
    load(id) { deliverPack = () => activate(id ? { id, rev: "1", renderer: "vrm", manifest: {} } : null); },
    dispose() {}
  });
  h.C.makeVrmAdapter = () => ({
    renderer: "vrm",
    mount() {},
    dispose() {},
    pause() {},
    resume() {},
    view() { return { pose: "stand", render() {} }; }
  });

  h.configure({ level: "avatar", enabled: true, stageScene: "ocean", windowMode: "bottom", pack: "test-vrm" });
  await h.flush();
  assert.equal(entryBox(h)?.dataset.place, "rail", "narrow/messenger entry holds rail-slot before VRM loads");
  assert.equal(h.rail.dataset.companionWindowMode, undefined, "no scenery window before VRM loads");
  assert.equal(h.spy.engineMounts.length, 0);

  // VRM pack finishes loading -> layoutCtrl.layout() -> applyLayout() docks #rail -> stageWindow wakes.
  deliverPack();
  await h.flush();

  assert.equal(h.rail.dataset.companionDock, "rail-slot");
  assert.equal(h.rail.dataset.companionWindowMode, "bottom");
  const companionNode = h.doc.body.children.find(c => c.className === "ws-companion");
  assert.ok(companionNode);
  assert.equal(companionNode.dataset.windowMode, "bottom");
  assert.equal(h.spy.engineMounts.length, 1, "scenery engine mounted once VRM docked the rail");

  h.configure({ level: "off", enabled: false, stageScene: "off" });
  await h.flush();
  assert.equal(h.spy.engineMounts[0].disposed, 1);
});
