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
    MutationObserver: class { constructor(fn) { this.fn = fn; observers.push(this); } observe() {} disconnect() { this.off = true; } },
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

  // Everything below is the real bundle, in the shipped load order.
  for (const name of bundleFiles()) vm.runInContext(assets(name), context, { filename: name });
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
      // The rail's attribute mutations notify the stage window's observer, as in a browser.
      observers.filter(o => !o.off).forEach(o => o.fn([]));
      await settle();
    }
  };
  return { advance: ms => { now += ms; }, doc, win, C, M: win.WsCompanionMessenger, spy, sends, media, rail: rail.rail, slot: rail.slot, flush, configure: win.__configure, state: win.__state, fetches };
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
