const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

// Three-tier companion activation (off | messenger | avatar): the level
// resolver, the focus reporter's avatar-only agent gate, the shell host's
// per-level mount and runtime switching, and the Messenger-only host.

const assets = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
const tick = () => new Promise(r => setImmediate(r));

const { fakeElement, fakeDoc, railFixture, mediaFixture } = require("./testdata/companion-fake-dom.cjs");

// loadHost loads the companion bundle's messenger half (never the stage, VRM or
// relay files) and spies on everything the messenger level must not touch.
function loadHost({ width = 1280, height = 800, media = mediaFixture(), brain } = {}) {
  const doc = fakeDoc();
  const fetches = [];
  const observers = [];
  const spy = { packLoader: 0, stageMount: 0, reflexSend: 0, reflexBrain: 0, raf: 0, presence: [] };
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
    fire(event) { for (const fn of [...(win.listeners[event.type] || [])]) fn(event); },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} }
  };
  const fetch = async (url, init) => {
    fetches.push({ url: String(url), method: init?.method || "GET", body: init?.body || "" });
    if (url === "/api/companion/brain") return brain ? brain() : { ok: true, status: 200, json: async () => ({ ready: true, replyId: "brain-1", harness: "codex", model: "gpt", personaName: "Mika" }) };
    return { ok: true, status: 200, json: async () => ({ seq: 1, state: "laptop_ambient", posture: "laptop", messages: [], unreadClient: 0, unreadAgent: 0, tier1Summary: [] }) };
  };
  win.fetch = fetch;
  const context = vm.createContext({
    // The focus reporter arms a 5-minute away timer at load: long timers are dropped so the run can exit.
    URLSearchParams, AbortController, document: doc,
    setTimeout: (fn, ms) => (ms >= 60000 ? 0 : setTimeout(fn, ms)), clearTimeout,
    setInterval: () => 0, clearInterval() {},
    performance: { now: () => 0 }, fetch, wsT: k => k, console,
    CustomEvent: class { constructor(type, init) { this.type = type; this.detail = init?.detail; } },
    MutationObserver: class { constructor(fn) { this.fn = fn; observers.push(this); } observe() {} disconnect() { this.off = true; } },
    requestAnimationFrame: () => { spy.raf++; return 1; },
    cancelAnimationFrame() {},
    window: win
  });
  context.globalThis = context;
  win.document = doc;
  doc.documentElement.style = {setProperty() {}, removeProperty() {}};
  require("./testdata/appearance-bootstrap.cjs")(win, doc);
  const launcherBundle = path.join(__dirname, "assets", "generated", "companion-launcher-classic.mjs");
  if (fs.existsSync(launcherBundle)) {
    vm.runInContext(fs.readFileSync(launcherBundle, "utf8"), context);
  }
  for (const name of ["builtins", "packs", "focus", "reflex", "messenger-md", "messenger-resize", "messenger-control", "messenger", "messenger-presence", "messenger-host"]) {
    vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), context);
  }
  const C = win.WsCompanion, M = win.WsCompanionMessenger;
  const realLoader = C.packLoader;
  C.packLoader = (...a) => { spy.packLoader++; return realLoader(...a); };
  C.mount = () => { spy.stageMount++; throw new Error("the messenger level must not mount the stage"); };
  C.reflex.onUserSend = () => { spy.reflexSend++; };
  C.reflex.onBrainState = () => { spy.reflexBrain++; };
  C.messengerPresence = { set(v) { spy.presence.push(!!v); } };
  const mutate = () => observers.filter(o => !o.off).forEach(o => o.fn([]));
  return { doc, win, C, M, fetches, spy, media, mutate, observers, ctx: context };
}

// ---------------------------------------------------------------------------

test("levelOf resolves the level, falling back to the legacy enabled flag for an older daemon", () => {
  const { C } = loadHost();
  assert.equal(C.levelOf({ level: "off", enabled: true }), "off", "a valid level wins over enabled");
  assert.equal(C.levelOf({ level: "messenger", enabled: true }), "messenger");
  assert.equal(C.levelOf({ level: "avatar", enabled: true }), "avatar");
  assert.equal(C.levelOf({ enabled: true }), "avatar", "no level (older daemon): on reads as avatar");
  assert.equal(C.levelOf({ enabled: false }), "off");
  assert.equal(C.levelOf({}), "off");
  assert.equal(C.levelOf({ level: "bogus", enabled: true }), "avatar", "an unknown level falls back to enabled");
  assert.equal(C.levelOf({ level: "bogus" }), "off");
  assert.equal(C.levelOf(null), "off");
  assert.equal(C.levelOf(undefined), "off");
});

function focusHarness(C) {
  const listeners = {}, calls = [];
  const doc = { visibilityState: "visible", addEventListener: (name, fn) => { listeners[name] = fn; } };
  const reporter = C.focusReporter({ document: doc, fetch: (url, init) => { calls.push({ url, body: JSON.parse(init.body) }); return Promise.resolve({ ok: true, status: 204 }); } });
  const hide = state => { doc.visibilityState = state; listeners.visibilitychange(); };
  return { reporter, calls, hide };
}

test("focus agent() is avatar-only: the messenger level posts zero /api/companion/focus even with director agent", () => {
  const { C } = loadHost();
  const h = focusHarness(C);
  h.reporter.config({ level: "messenger", enabled: true, director: "agent", pack: "auto" });
  h.reporter.token("t1");
  h.reporter.show("rid1", "default");
  h.hide("hidden");
  h.hide("visible");
  h.reporter.show("rid2", "default");
  h.reporter.token("t2");
  assert.equal(h.calls.length, 0, "messenger + agent sends nothing");

  h.reporter.config({ level: "avatar", enabled: true, director: "agent", pack: "auto" });
  assert.deepEqual(h.calls.map(c => c.body), [{ token: "t2", sessionId: "rid2", pack: "default" }], "avatar + agent reports");
  h.reporter.config({ level: "messenger", enabled: true, director: "agent" });
  assert.deepEqual(h.calls.at(-1).body, { token: "t2", sessionId: "", pack: "" }, "leaving avatar clears once");
  const n = h.calls.length;
  h.reporter.show("rid3", "default");
  assert.equal(h.calls.length, n, "and stays silent");

  const legacy = focusHarness(C);
  legacy.reporter.config({ enabled: true, director: "agent" });
  legacy.reporter.token("t1");
  legacy.reporter.show("rid1", "default");
  assert.equal(legacy.calls.length, 1, "an older daemon's enabled config (no level) keeps reporting as avatar");
});

// The shell host's gate block, run as-is with stub hosts that count what mounts.
function shellGate(C) {
  const src = assets("dashboard-shell-companion.js");
  const start = src.indexOf("  var shCompanion = null");
  const end = src.length;
  assert.ok(start >= 0 && end > start, "dashboard-shell-companion.js companion gate block found");
  const log = [];
  const sends = [];
  const entrySends = [];
  const themes = [];
  const live = { stage: null, host: null };
  const win = {
    WsCompanionMessenger: {
      syncMessengerTheme(t) { themes.push(t); }
    },
    WsCompanion: {
      levelOf: C.levelOf,
      mount(config, mute, openSettings, onEntryPlace) {
        const handle = {
          kind: "stage", config, disposed: false, mute, openSettings, onEntryPlace,
          apply(next) { log.push("stage.apply"); handle.config = next; },
          reset() {}, trackFrame() {},
          dispose() { handle.disposed = true; log.push("stage.dispose"); if (live.stage === handle) live.stage = null; }
        };
        log.push("stage.mount");
        live.stage = handle;
        return handle;
      },
      mountMessengerHost(config, openSettings, onEntryPlace) {
        const handle = {
          kind: "host", config, disposed: false, openSettings, onEntryPlace,
          apply(next) { log.push("host.apply"); handle.config = next; },
          dispose() { handle.disposed = true; log.push("host.dispose"); if (live.host === handle) live.host = null; }
        };
        log.push("host.mount");
        live.host = handle;
        return handle;
      }
    }
  };
  const settingsOpened = [];
  const context = vm.createContext({
    window: win, URL, location: { origin: "http://127.0.0.1:41234" },
    shOpenSettings(url, opener) { settingsOpened.push([String(url), opener]); }
  });
  const frame = { loaded: true, f: { rid: "r1" }, el: {}, name: "shown" };
  const cached = { loaded: true, f: { rid: "r2" }, el: {}, name: "cached" };
  vm.runInContext(`var shWant = null, shOn = null, shFrames = [__frame, __cached];
function shSend(ent, kind, m) {
  if (kind === "companion-entry") __entry(ent.name, m.float);
  else __send(kind, m && m.active);
}
${src.slice(start, end)}
window.__configure = shCompanionConfigure;
window.__target = shCompanionTarget;
window.__show = function (ent) { shOn = ent; };
`, Object.assign(context, {
    __send: (kind, active) => sends.push([kind, active]),
    __entry: (name, float) => entrySends.push([name, float]),
    __frame: frame, __cached: cached
  }));
  return { configure: win.__configure, target: win.__target, show: win.__show,  log, sends, entrySends, themes, live, frame, cached, settingsOpened };
}

test("shCompanionConfigure: off mounts nothing, messenger mounts the host only, avatar the stage; frames stay gated off below avatar", () => {
  const { C } = loadHost();
  const g = shellGate(C);
  g.show(g.frame);

  g.configure({ level: "off", enabled: false, director: "agent" });
  assert.deepEqual(g.log, [], "off mounts nothing");
  assert.deepEqual(g.sends, []);

  g.configure({ level: "messenger", enabled: true, director: "agent", pack: "" });
  assert.deepEqual(g.log, ["host.mount"], "messenger mounts only the Messenger host");
  assert.equal(g.live.stage, null, "no stage at the messenger level");
  g.target(g.frame, true);
  assert.deepEqual(g.sends, [], "no frame is ever targeted: companion-gate never goes active");
  g.configure({ level: "messenger", enabled: true, director: "rules", pack: "" });
  assert.deepEqual(g.log, ["host.mount", "host.apply"], "a same-level config applies in place");

  g.live.host.openSettings("opener");
  assert.deepEqual(g.settingsOpened, [["http://127.0.0.1:41234/settings?section=companion", "opener"]], "the host's gear opens the companion section");

  g.configure({ level: "avatar", enabled: true, director: "agent", pack: "fox" });
  assert.deepEqual(g.log.slice(2), ["host.dispose", "stage.mount"], "messenger -> avatar tears the host down before the stage mounts");
  assert.deepEqual(g.sends, [["companion-gate", true]], "the avatar stage targets the shown frame");

  g.configure({ level: "messenger", enabled: true, director: "agent", pack: "fox" });
  assert.deepEqual(g.log.slice(4), ["stage.dispose", "host.mount"], "avatar -> messenger disposes the stage first");
  assert.deepEqual(g.sends.at(-1), ["companion-gate", false], "the frame is released");
  const sendsBefore = g.sends.length;
  g.target(g.frame, true);
  assert.equal(g.sends.length, sendsBefore, "and never targeted again in messenger");

  g.configure({ level: "off", enabled: false });
  assert.deepEqual(g.log.slice(6), ["host.dispose"], "messenger -> off disposes the host");
  assert.equal(g.live.host, null);
  assert.equal(g.live.stage, null);

  g.configure({ enabled: true, pack: "fox" });
  assert.deepEqual(g.log.slice(7), ["stage.mount"], "an older daemon's enabled config (no level) mounts the avatar stage");
  g.configure({ level: "off", enabled: false });
  assert.deepEqual(g.log.slice(8), ["stage.dispose"]);
  assert.deepEqual(g.sends.at(-1), ["companion-gate", false]);
});

test("floating entry placement does not send retired float composer insets", () => {
  const { C } = loadHost();
  const g = shellGate(C);
  g.configure({ level: "messenger", enabled: true });
  assert.equal(g.live.host.onEntryPlace, undefined);
  g.configure({ level: "avatar", enabled: true });
  assert.equal(g.live.stage.onEntryPlace, undefined);
  g.configure({ level: "off", enabled: false });
  assert.deepEqual(g.entrySends, []);
});

test("shCompanionConfigure: a muted avatar stage stays down until the level changes", () => {
  const { C } = loadHost();
  const g = shellGate(C);
  g.configure({ level: "avatar", enabled: true, pack: "fox" });
  g.live.stage.mute();
  assert.deepEqual(g.log, ["stage.mount", "stage.dispose"]);
  g.configure({ level: "avatar", enabled: true, pack: "fox" });
  assert.deepEqual(g.log, ["stage.mount", "stage.dispose"], "muted: the same level does not remount");
  g.configure({ level: "messenger", enabled: true });
  g.configure({ level: "avatar", enabled: true, pack: "fox" });
  assert.deepEqual(g.log.slice(2), ["host.mount", "host.dispose", "stage.mount"], "a level change clears the mute");
});

test("messenger host: no stage, pack loader, canvas, frame loop or reflex; the entry toggles the popup and reports presence", async () => {
  const h = loadHost();
  const settings = [];
  const docListeners = h.doc.listenerCount(), winListeners = Object.values(h.win.listeners).reduce((n, l) => n + l.length, 0);
  const host = h.C.mountMessengerHost({ level: "messenger", enabled: true, director: "agent", pack: "fox" }, opener => settings.push(opener));
  await tick();
  const box = h.doc.body.children.find(el => el.className === "ws-companion-entry");
  const entry = box?.children.find(el => el.id === "companion-narrow-entry");
  const gear = box?.children.find(el => el.className === "ws-companion-entry-gear");
  assert.ok(box && entry && gear, "the entry mounts under body");
  assert.equal(box.dataset.place, "float", "1100-1599px: floating entry");
  assert.equal(entry.className, "ws-companion-narrow-entry");
  assert.equal(entry.getAttribute("aria-controls"), "companion-messenger");
  assert.equal(entry.getAttribute("aria-haspopup"), "dialog");
  assert.equal(entry.getAttribute("aria-label"), "Open messenger");
  const popup = h.doc.body.children.find(el => el.id === "companion-messenger");
  assert.ok(popup, "the messenger popup mounts");

  entry.rect = { left: 12, top: 44, right: 56, bottom: 88, width: 44, height: 44 };
  entry.dispatchEvent({ type: "click", stopPropagation() {} });
  await tick(); await tick();
  assert.equal(h.M.isOpen(), true, "the entry opens the messenger");
  assert.deepEqual(h.spy.presence, [true], "presence reports open");
  assert.equal(entry.getAttribute("aria-expanded"), "true");
  assert.equal(entry.getAttribute("aria-label"), "Close messenger");
  assert.equal(popup.style.left, "12px", "popup clamped inside the viewport");
  assert.ok(parseInt(popup.style.top, 10) >= 88, "and below a high-positioned floating entry");
  const caret = popup.children.find(el => el.className === "ws-cm-caret");
  assert.equal(caret.dataset.side, "none", "no side caret below the entry");

  h.doc.dispatch({ type: "pointerdown", target: entry });
  assert.equal(h.M.isOpen(), true, "the entry's own press does not close first");
  entry.dispatchEvent({ type: "click", stopPropagation() {} });
  assert.equal(h.M.isOpen(), false, "a second click closes it");
  assert.deepEqual(h.spy.presence, [true, false]);

  // Brain handoff swaps the Brain frame (the shell's companion-brain-state path).
  entry.dispatchEvent({ type: "click", stopPropagation() {} });
  await tick(); await tick();
  const frame = popup.all().find(el => el.tagName === "IFRAME");
  assert.equal(frame?.getAttribute("src"), "/s/brain-1?frame=1&compact=1");
  h.M.onBrainChanged({ kind: "handoff", replyId: "brain-2" });
  assert.equal(frame.getAttribute("src"), "/s/brain-2?frame=1&compact=1", "a handoff reloads the Brain frame in place");

  // A Brain send does not wake the reflex layer (no body to animate).
  frame.contentWindow = {};
  let activity = 0;
  h.doc.addEventListener("ws-shell-activity", () => { activity++; });
  h.win.fire({ type: "message", origin: h.win.location.origin, source: frame.contentWindow, data: { wsCompanionCompact: "user-send" } });
  assert.equal(activity, 1, "the send still counts as presence");
  assert.equal(h.spy.reflexSend, 0, "but never reaches reflex.onUserSend");

  gear.dispatchEvent({ type: "click", stopPropagation() {} });
  assert.deepEqual(settings, [gear], "the gear opens companion settings");

  assert.equal(h.spy.packLoader, 0, "no PackLoader");
  assert.equal(h.spy.stageMount, 0, "no VRM stage");
  assert.equal(h.spy.raf, 0, "no frame loop");
  assert.equal(h.doc.created.some(el => el.tagName === "CANVAS"), false, "no canvas");
  const urls = h.fetches.map(f => f.url);
  assert.ok(urls.every(u => !u.includes("/api/companion/packs") && !u.includes("/api/companion/focus") && !u.includes("vrm-runtime")),
    "no pack catalog, focus or VRM runtime request: " + urls.join(", "));

  host.dispose();
  assert.equal(box.removed, true, "dispose removes the entry");
  assert.equal(h.doc.body.children.some(el => el.id === "companion-messenger"), false, "and the popup");
  assert.equal(h.spy.presence.at(-1), false, "presence closes");
  assert.equal(h.doc.listenerCount(), docListeners + 1, "no document listener leaks (only the test's own activity listener)");
  assert.equal(Object.values(h.win.listeners).reduce((n, l) => n + l.length, 0), winListeners, "no window listener leaks");
  assert.equal(h.media.listenerCount(), 0, "no media-query listener leaks");
});

test("messenger host: a Brain user-send never reaches the reflex layer, while the avatar stage's mount still does", () => {
  const src = assets("dashboard-companion-messenger-control.js");
  assert.match(src, /if \(S\.opts\?\.reflex !== false\) global\.WsCompanion\?\.reflex\?\.onUserSend\?\.\(data\);/);
  const host = assets("dashboard-companion-messenger-host.js");
  assert.match(host, /reflex: false,/, "the Messenger-only host opts out");
  assert.doesNotMatch(readAssetSource("wsdashboard", "dashboard-companion-stage-layout.js"), /reflex: false/, "the stage keeps the reflex");
  const lifecycle = assets("dashboard-lifecycle.js");
  assert.match(lifecycle, /if \(shCompanionKind === "avatar"\) window\.WsCompanion\?\.reflex\?\.onBrainState\?\.\(detail\);/,
    "Brain-state reflex moves run only with the avatar stage mounted (a scenery-only stage has no body)");
  assert.match(lifecycle, /if \(detail\.kind === "handoff"\) window\.WsCompanionMessenger\?\.onBrainChanged\?\.\(detail\);/,
    "the handoff reaches the messenger at every level");
});

test("messenger host entry places: rail footer when the rail is docked, float when collapsed or below 1600px; switching releases the slot", async () => {
  const media = mediaFixture({ wide: true });
  const h = loadHost({ width: 1680, height: 960, media });
  const { rail, slot } = railFixture(h.doc);
  const places = [];
  const host = h.C.mountMessengerHost({ level: "messenger", enabled: true }, () => {}, place => places.push(place));
  const box = h.doc.body.all().concat(rail.all()).find(el => el.className === "ws-companion-entry");
  assert.equal(box.dataset.place, "rail", ">=1600px with an expanded rail: the rail footer");
  assert.equal(box.parentNode, slot, "the entry rides #rail-companion-slot");
  assert.equal(slot.hidden, false);
  assert.equal(slot.dataset.companionEntry, "1");
  assert.equal(rail.dataset.companionDock, "rail-slot");
  assert.equal(rail.style.getPropertyValue("--companion-slot"), "58px", "a compact ~58px footer");
  slot.rect = { left: 0, top: 876, right: 280, bottom: 934, width: 280, height: 58 };
  h.M.open();
  await tick();
  const popup = h.doc.body.children.find(el => el.id === "companion-messenger");
  assert.equal(popup.style.left, "292px", "the popup opens beside the rail (slot right + 12px)");
  assert.equal(parseInt(popup.style.top, 10) + parseInt(popup.style.height, 10), 934 - 10, "its foot 10px above the footer's, clear of #shell-bottom (mockup bottom: 36px)");
  h.M.close();

  h.doc.documentElement.setAttribute("data-rail-collapsed", "true");
  h.mutate();
  assert.equal(box.dataset.place, "float", "a collapsed rail beats the wide viewport");
  assert.equal(box.parentNode, h.doc.body);
  assert.equal(slot.hidden, true, "the slot is handed back");
  assert.equal(rail.dataset.companionDock, undefined);
  assert.equal(slot.dataset.companionEntry, undefined);
  assert.equal(rail.style.getPropertyValue("--companion-slot"), "");

  h.doc.documentElement.setAttribute("data-home-rail", "");
  h.mutate();
  assert.equal(box.dataset.place, "rail", "Home docks the rail (and the entry) at every width");
  h.doc.documentElement.removeAttribute("data-home-rail");
  h.doc.documentElement.removeAttribute("data-rail-collapsed");
  media.set({ wide: false, narrow: true });
  assert.equal(box.dataset.place, "float", "below 1100px: floating launcher");
  assert.equal(slot.hidden, true);

  const entry = box.children[0];
  entry.rect = { left: 12, top: 690, right: 56, bottom: 734, width: 44, height: 44 };
  h.win.innerWidth = 424; h.win.innerHeight = 800;
  h.M.open();
  await tick();
  assert.equal(popup.style.left, "12px");
  assert.equal(popup.style.width, "360px", "floating popup keeps preferred width within viewport");
  assert.ok(parseInt(popup.style.top, 10) + parseInt(popup.style.height, 10) <= 690 - 10, "opens above the lower-left launcher");
  h.M.close();

  // Four-direction popup placement around the floating anchor on a shorter viewport.
  h.win.innerWidth = 1280; h.win.innerHeight = 640;
  entry.rect = { left: 20, top: 300, right: 64, bottom: 344, width: 44, height: 44 };
  h.M.open();
  await tick();
  assert.ok(parseInt(popup.style.left, 10) >= 64 + 10, "mid-left anchor opens popup to the right");
  assert.equal(popup.children.find(el => el.className === "ws-cm-caret").dataset.side, "left");
  h.M.close();

  entry.rect = { left: 1210, top: 300, right: 1254, bottom: 344, width: 44, height: 44 };
  h.M.open();
  await tick();
  assert.ok(parseInt(popup.style.left, 10) + parseInt(popup.style.width, 10) <= 1210 - 10, "mid-right anchor opens popup to the left");
  assert.equal(popup.children.find(el => el.className === "ws-cm-caret").dataset.side, "right");
  h.M.close();

  media.set({ wide: true, narrow: false });
  assert.equal(box.dataset.place, "rail");
  assert.deepEqual(places, ["rail", "float", "rail", "float", "rail"], "the shell hears each place change once");
  h.doc.documentElement.setAttribute("data-rail-collapsed", "true");
  h.mutate();
  host.dispose();
  assert.deepEqual(places.slice(5), ["float", "hidden"], "dispose reports hidden once, clearing the shell's float flag");
  h.doc.documentElement.removeAttribute("data-rail-collapsed");
  assert.equal(slot.hidden, true, "dispose releases the slot");
  assert.equal(rail.dataset.companionDock, undefined);
  assert.equal(slot.children.length, 0, "and leaves no entry DOM behind");
  assert.equal(h.media.listenerCount(), 0);
});

test("messenger host entry stays in the rail slot a scenery-only stage holds, and the popup anchors to a footer-sized strip", async () => {
  const media = mediaFixture({ wide: true });
  const h = loadHost({ width: 1680, height: 960, media });
  const { rail, slot } = railFixture(h.doc);
  h.C.sceneryDockOwned = true;
  h.C.mountMessengerHost({ level: "messenger", enabled: true }, () => {}, () => {});
  const box = h.doc.body.all().concat(rail.all()).find(el => el.className === "ws-companion-entry");
  assert.equal(box.dataset.place, "rail", "a held slot keeps the entry in the rail, not top-right");
  assert.equal(box.parentNode, slot, "the entry rides the slot");
  assert.equal(slot.dataset.companionEntry, undefined, "the scenery stage owns the slot's attributes");
  assert.equal(rail.style.getPropertyValue("--companion-slot"), "", "the entry does not resize the slot");
  slot.rect = { left: 0, top: 700, right: 280, bottom: 934, width: 280, height: 234 };
  h.M.open();
  await tick();
  const popup = h.doc.body.children.find(el => el.id === "companion-messenger");
  assert.equal(popup.style.left, "292px", "beside the rail");
  assert.equal(parseInt(popup.style.top, 10) + parseInt(popup.style.height, 10), 934 - 10, "foot 10px above the slot's bottom, as for the 58px footer");
  // The popup is bottom-aligned to its anchor, so a tall slot only skews the caret: it must
  // point at the entry in the footer strip (clamped to 28px), not the tall slot's midpoint.
  const caret = popup.all().find(el => el.dataset && el.dataset.side);
  assert.ok(caret, "the popup has a caret");
  assert.equal(caret.style.bottom, "28px", "the caret points at the entry, not the tall slot's midpoint");
  h.M.close();
});

test("bundle: the Messenger host and its stylesheet ship in the companion bundle", () => {
  const pages = fs.readFileSync(path.join(__dirname, "pages.go"), "utf8");
  const js = pages.slice(pages.indexOf("var companionScriptFiles"), pages.indexOf("var companionStyleFiles"));
  assert.ok(js.indexOf('"dashboard-companion-messenger-host.js"') > js.indexOf('"dashboard-companion-messenger.js"'));
  assert.ok(js.indexOf('"dashboard-companion-messenger-host.js"') < js.indexOf('"dashboard-companion-stage.js"'), "before the stage, which builds its fallback entry from it");
  const bundles = fs.readFileSync(path.join(__dirname, "script_bundles.go"), "utf8");
  assert.match(pages, /CompanionScript:\s*template\.JS\(dashboardCompanionPageScript\(get, string\(companionLauncherJS\)\)\)/);
  assert.match(bundles, /return launcher \+ "\\n;\\n" \+ dashboardJoinedScript\(get, nil, companionScriptFiles, ""\)/, "launcher geometry ships ahead of the companion bundle");
  const css = pages.slice(pages.indexOf("var companionStyleFiles"), pages.indexOf("var dashboardStyleFiles"));
  assert.ok(css.includes('"dashboard-companion-messenger-host.css"'));
  assert.ok(css.includes('"dashboard-companion-messenger-themes.css"'));
  const dashCss = pages.slice(pages.indexOf("var dashboardStyleFiles"), pages.indexOf("var trackerStyleFiles"));
  assert.ok(dashCss.includes('"dashboard-compact-themes.css"'));
});

test("messenger host: dragging the floating launcher suppresses click toggle while keyboard moves persist", async () => {
  const store = new Map();
  const h = loadHost({ width: 1280, height: 800 });
  h.win.localStorage = {
    getItem: k => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => { store.set(k, String(v)); },
    removeItem: k => { store.delete(k); }
  };
  const host = h.C.mountMessengerHost({ level: "messenger", enabled: true }, () => {});
  await tick();
  const box = h.doc.body.children.find(el => el.className === "ws-companion-entry");
  const entry = box.children.find(el => el.id === "companion-narrow-entry");
  assert.equal(box.dataset.place, "float");

  // Drag beyond threshold -> commits new coordinates and suppresses trailing click.
  const beforeLeft = parseInt(box.style.left, 10);
  const beforeTop = parseInt(box.style.top, 10);
  entry.dispatchEvent({ type: "pointerdown", pointerId: 1, button: 0, clientX: beforeLeft + 10, clientY: beforeTop + 10 });
  h.doc.dispatch({ type: "pointermove", pointerId: 1, clientX: beforeLeft + 160, clientY: beforeTop - 120 });
  h.doc.dispatch({ type: "pointerup", pointerId: 1, clientX: beforeLeft + 160, clientY: beforeTop - 120 });
  entry.dispatchEvent({ type: "click", stopPropagation() {} });
  await tick();
  assert.equal(h.M.isOpen(), false, "completing a drag never toggles the popup");
  assert.equal(parseInt(box.style.left, 10), beforeLeft + 150);
  assert.equal(parseInt(box.style.top, 10), beforeTop - 130);
  assert.ok(store.has("ws.companion.launcher.position"), "drag commit writes storage");

  // Keyboard ArrowLeft moves by 16px and Home resets to default.
  entry.dispatchEvent({ type: "keydown", key: "ArrowLeft", preventDefault() {} });
  assert.equal(parseInt(box.style.left, 10), beforeLeft + 134);
  entry.dispatchEvent({ type: "keydown", key: "Home", preventDefault() {} });
  assert.equal(parseInt(box.style.left, 10), beforeLeft);
  assert.equal(parseInt(box.style.top, 10), beforeTop);
  assert.equal(store.has("ws.companion.launcher.position"), false, "Home clears saved position");

  host.dispose();
});

test("leaving floating mode disconnects frame observers and releases frame load listeners until re-entry", async () => {
  const h = loadHost();
  railFixture(h.doc);
  const moEvents = [];
  const roEvents = [];
  const loadListeners = [];

  const innerGrid = {
    getBoundingClientRect: () => ({ left: 0, top: 0, right: 1200, bottom: 720, width: 1200, height: 720 })
  };
  const innerComposer = {
    getBoundingClientRect: () => ({ left: 16, top: 650, right: 500, bottom: 710, width: 484, height: 60 })
  };
  const innerDoc = {
    defaultView: { getComputedStyle: () => ({ display: "block", visibility: "visible" }) },
    getElementById(id) {
      if (id === "grid") return innerGrid;
      return null;
    },
    querySelector(sel) {
      if (sel === "#grid") return innerGrid;
      if (sel.includes(".composer") || sel.includes("#composer")) return innerComposer;
      return null;
    }
  };
  const activeFrame = {
    className: "sframe on",
    contentDocument: innerDoc,
    ownerDocument: { defaultView: { getComputedStyle: () => ({ display: "block", visibility: "visible" }) } },
    getBoundingClientRect: () => ({ left: 0, top: 44, right: 1280, bottom: 774, width: 1280, height: 730 }),
    addEventListener(type, fn) { if (type === "load") loadListeners.push(fn); },
    removeEventListener(type, fn) {
      if (type === "load") {
        const idx = loadListeners.indexOf(fn);
        if (idx >= 0) loadListeners.splice(idx, 1);
      }
    }
  };
  const origQuerySelector = typeof h.doc.querySelector === "function" ? h.doc.querySelector.bind(h.doc) : () => null;
  h.doc.querySelector = sel => (sel === ".sframe.on" ? activeFrame : origQuerySelector(sel));

  class FakeMutationObserver {
    constructor(cb) { this.cb = cb; this.targets = []; }
    observe(target) { this.targets.push(target); moEvents.push({ op: "observe", target }); }
    disconnect() { moEvents.push({ op: "disconnect", targets: [...this.targets] }); this.targets = []; }
  }
  class FakeResizeObserver {
    constructor(cb) { this.cb = cb; this.targets = []; }
    observe(target) { this.targets.push(target); roEvents.push({ op: "observe", target }); }
    disconnect() { roEvents.push({ op: "disconnect", targets: [...this.targets] }); this.targets = []; }
  }
  h.ctx.MutationObserver = FakeMutationObserver;
  h.ctx.ResizeObserver = FakeResizeObserver;

  const entry = h.C.messengerEntry({ doc: h.doc, onToggle() {} });
  entry.refresh();
  assert.equal(entry.place(), "float", "starts floating");
  assert.equal(loadListeners.length, 1, "active frame load listener attached in float");
  assert.ok(moEvents.some(e => e.op === "observe" && e.target === innerGrid), "inner grid MutationObserver attached in float");
  assert.ok(roEvents.some(e => e.op === "observe" && e.target === innerComposer), "inner composer ResizeObserver attached in float");

  // Transition float -> rail (e.g. Home rail or wide dock): frame watch must disconnect immediately.
  h.doc.documentElement.setAttribute("data-home-rail", "1");
  entry.refresh();
  assert.equal(entry.place(), "rail", "docked in rail");
  assert.equal(loadListeners.length, 0, "frame load listener released when leaving float");
  assert.ok(moEvents.some(e => e.op === "disconnect" && e.targets.includes(innerGrid)), "inner MutationObserver disconnected on exit from float");
  assert.ok(roEvents.some(e => e.op === "disconnect" && e.targets.includes(innerComposer)), "inner ResizeObserver disconnected on exit from float");

  // Re-entering float reattaches frame observers cleanly.
  h.doc.documentElement.removeAttribute("data-home-rail");
  entry.refresh();
  assert.equal(entry.place(), "float", "back to float");
  assert.equal(loadListeners.length, 1, "frame load listener reattached on float re-entry");

  entry.dispose();
  assert.equal(loadListeners.length, 0, "frame load listener released on dispose");
});

test("shCompanionConfigure propagates messengerTheme live on mount and config updates", () => {
  const { C } = loadHost();
  const g = shellGate(C);
  g.configure({ level: "messenger", enabled: true, messengerTheme: "butter" });
  g.configure({ level: "messenger", enabled: true, messengerTheme: "forest" });
  g.configure({ level: "avatar", enabled: true, pack: "fox", messengerTheme: "channel" });
  g.configure({ level: "avatar", enabled: true, pack: "fox", messengerTheme: "skyline" });
  assert.deepEqual(g.themes, ["butter", "forest", "channel", "skyline"]);
});

test("messenger registers the mounted Brain once with the shared overlay broker", async () => {
  const h = loadHost();
  const registered = [];
  h.win.WsOverlayBroker = { registerFrame: frame => registered.push(frame) };
  const host = h.C.mountMessengerHost({ level: "messenger" }, () => {});
  await tick(); await tick();
  h.M.open();
  await tick(); await tick();
  const frame = h.doc.created.find(el => el.tagName === "IFRAME");
  assert.ok(frame);
  assert.deepEqual(registered, [frame]);
  h.M.open();
  await tick();
  assert.deepEqual(registered, [frame], "reopening reuses its registered frame");
  host.dispose();
});

test("docked VRM anchor uses the laptop edge and preserves invalid/2D/top fallbacks", () => {
  const source = readAssetSource("wsdashboard", "dashboard-companion-stage-layout.js");
  const body = source.slice(source.indexOf("getAnchorRect() {") + "getAnchorRect() {".length, source.indexOf("\n          },", source.indexOf("getAnchorRect() {")));
  const slot = { left: 12, right: 352, top: 720, bottom: 948, width: 340, height: 228 };
  let laptop = { left: 120, right: 200, top: 800, bottom: 860, width: 80, height: 60 };
  let docked = true, hidden = false;
  const fallback = { left: 1500, right: 1544, top: 44, bottom: 88, width: 44, height: 44 };
  const S = { rail: { querySelector: () => ({ hidden, getBoundingClientRect: () => slot }) },
    laptopHit: { getBoundingClientRect: () => laptop }, hit: {} };
  const anchor = () => vm.runInNewContext(`(function(){${body}})()`, { S, isDockedVrm: () => docked, narrowEntryRect: () => fallback });
  assert.equal(anchor().right, 200);
  assert.equal(anchor().bottom, slot.bottom);
  laptop = { ...laptop, width: 0 };
  assert.equal(anchor(), slot, "zero projected laptop keeps the slot");
  laptop = { left: -1, right: 200, top: 800, bottom: 860, width: 201, height: 60 };
  assert.equal(anchor(), slot, "outside slot keeps fallback");
  laptop = null;
  assert.equal(anchor(), slot, "missing laptop keeps fallback");
  docked = false;
  assert.equal(anchor(), slot, "2D keeps the slot");
  hidden = true;
  assert.equal(anchor(), fallback, "hidden rail keeps top entry");
});
