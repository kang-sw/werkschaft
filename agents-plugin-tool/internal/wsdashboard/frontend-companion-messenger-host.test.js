const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

// Three-tier companion activation (off | messenger | avatar): the level
// resolver, the focus reporter's avatar-only agent gate, the shell host's
// per-level mount and runtime switching, and the Messenger-only host.

const assets = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
const tick = () => new Promise(r => setImmediate(r));

// A small DOM double with real parent links (append moves a node), enough for
// the entry, the messenger popup and the shell host.
function fakeElement(tag, doc) {
  const el = {
    tagName: tag.toUpperCase(), className: "", id: "", title: "", textContent: "", value: "", type: "", src: "",
    hidden: false, disabled: false, tabIndex: 0, rows: 1, scrollHeight: 28, scrollTop: 0, clientHeight: 300,
    offsetWidth: 160, offsetHeight: 32, children: [], dataset: {}, attrs: {}, listeners: {}, ownerDocument: doc, parentNode: null,
    style: { setProperty(k, v) { this[k] = v; }, getPropertyValue(k) { return this[k] || ""; }, removeProperty(k) { delete this[k]; } },
    classList: {
      add(...n) { el.className = [...new Set([...el.className.split(/\s+/).filter(Boolean), ...n])].join(" "); },
      remove(...n) { el.className = el.className.split(/\s+/).filter(c => c && !n.includes(c)).join(" "); },
      contains(n) { return el.className.split(/\s+/).includes(n); },
      toggle(n, on) { if (on === undefined ? !el.classList.contains(n) : on) el.classList.add(n); else el.classList.remove(n); }
    },
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k.startsWith("data-")) this.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = String(v);
    },
    getAttribute(k) { return this.attrs[k] ?? null; },
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); },
    removeAttribute(k) {
      delete this.attrs[k];
      if (k.startsWith("data-")) delete this.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())];
    },
    addEventListener(type, fn, opts) {
      (this.listeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener("abort", () => { this.listeners[type] = this.listeners[type].filter(f => f !== fn); });
    },
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(event) { for (const fn of [...(this.listeners[event.type] || [])]) fn(event); },
    append(...items) {
      for (const item of items) {
        if (item && item.parentNode) item.parentNode.children = item.parentNode.children.filter(c => c !== item);
        if (item && typeof item === "object") item.parentNode = this;
        this.children.push(item);
      }
    },
    prepend(...items) { this.children.unshift(...items); },
    insertBefore(item) { this.children.push(item); },
    replaceChildren(...items) { this.children = [...items]; for (const i of items) if (i && typeof i === "object") i.parentNode = this; },
    remove() {
      this.removed = true;
      if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(c => c !== this);
      this.parentNode = null;
    },
    setPointerCapture() {},
    getContext() { return null; },
    rect: null,
    getBoundingClientRect() { return this.rect || { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }; },
    all() { return this.children.flatMap(c => [c, ...(c && typeof c.all === "function" ? c.all() : [])]); },
    contains(other) { return other === this || this.all().includes(other); },
    querySelector(sel) { return sel.startsWith("#") ? this.all().find(c => c.id === sel.slice(1)) || null : null; },
    querySelectorAll() { return []; },
    focus() { this.focused = true; }
  };
  return el;
}

function fakeDoc() {
  const listeners = {};
  const created = [];
  const rootAttrs = {};
  const doc = {
    hidden: false,
    visibilityState: "visible",
    body: null,
    documentElement: {
      dataset: { rid: "s1" },
      classList: { contains: () => false },
      hasAttribute: k => Object.hasOwn(rootAttrs, k),
      getAttribute: k => rootAttrs[k] ?? null,
      setAttribute(k, v) { rootAttrs[k] = String(v); },
      removeAttribute(k) { delete rootAttrs[k]; }
    },
    rail: null,
    getElementById(id) { return id === "rail" ? doc.rail : null; },
    createElement: tag => { const el = fakeElement(tag, doc); created.push(el); return el; },
    createElementNS: (_ns, tag) => fakeElement(tag, doc),
    createTextNode: s => ({ nodeType: 3, textContent: String(s) }),
    addEventListener(type, fn, opts) {
      (listeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener("abort", () => { listeners[type] = listeners[type].filter(f => f !== fn); });
    },
    removeEventListener(type, fn) { listeners[type] = (listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(event) { for (const fn of [...(listeners[event.type] || [])]) fn(event); }
  };
  doc.body = fakeElement("body", doc);
  doc.dispatch = event => { for (const fn of [...(listeners[event.type] || [])]) fn(event); };
  doc.listenerCount = () => Object.values(listeners).reduce((n, l) => n + l.length, 0);
  doc.created = created;
  return doc;
}

function railFixture(doc) {
  const rail = fakeElement("aside", doc);
  rail.id = "rail";
  const slot = fakeElement("div", doc);
  slot.id = "rail-companion-slot";
  slot.className = "rail-companion-slot";
  slot.hidden = true;
  rail.append(slot);
  doc.rail = rail;
  return { rail, slot };
}

// A matchMedia double whose answers the test flips; change listeners fire on flip.
function mediaFixture(initial = {}) {
  const state = { wide: false, narrow: false, ...initial };
  const lists = [];
  function matchMedia(query) {
    const key = query.includes("min-width: 1600px") ? "wide" : query.includes("max-width: 1099.98px") ? "narrow" : "";
    const listeners = [];
    const mql = {
      get matches() { return !!state[key]; },
      addEventListener(type, fn, opts) {
        listeners.push(fn);
        opts?.signal?.addEventListener("abort", () => { listeners.splice(listeners.indexOf(fn), 1); });
      },
      removeEventListener(type, fn) { listeners.splice(listeners.indexOf(fn), 1); },
      listeners
    };
    lists.push(mql);
    return mql;
  }
  return {
    matchMedia,
    set(next) { Object.assign(state, next); for (const l of lists) for (const fn of [...l.listeners]) fn({}); },
    listenerCount: () => lists.reduce((n, l) => n + l.listeners.length, 0)
  };
}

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
  for (const name of ["builtins", "packs", "focus", "reflex", "messenger-md", "messenger-resize", "messenger-control", "messenger", "messenger-presence", "messenger-host"]) {
    vm.runInContext(assets(`dashboard-companion-${name}.js`), context);
  }
  const C = win.WsCompanion, M = win.WsCompanionMessenger;
  const realLoader = C.packLoader;
  C.packLoader = (...a) => { spy.packLoader++; return realLoader(...a); };
  C.mount = () => { spy.stageMount++; throw new Error("the messenger level must not mount the stage"); };
  C.reflex.onUserSend = () => { spy.reflexSend++; };
  C.reflex.onBrainState = () => { spy.reflexBrain++; };
  C.messengerPresence = { set(v) { spy.presence.push(!!v); } };
  const mutate = () => observers.filter(o => !o.off).forEach(o => o.fn([]));
  return { doc, win, C, M, fetches, spy, media, mutate, observers };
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
  const src = assets("dashboard-shell-host.js");
  const start = src.indexOf("  var shCompanion = null");
  const end = src.indexOf("  function shHistoryIndex()");
  assert.ok(start > 0 && end > start, "dashboard-shell-host.js companion gate block found");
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

test("top entry placement does not send retired float composer insets", () => {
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
  assert.equal(box.dataset.place, "top", "1100-1599px: top entry");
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
  assert.ok(parseInt(popup.style.top, 10) >= 88, "and below the top entry");
  const caret = popup.children.find(el => el.className === "ws-cm-caret");
  assert.equal(caret.dataset.side, "none", "no side caret above the entry");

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
  assert.doesNotMatch(assets("dashboard-companion-stage-layout.js"), /reflex: false/, "the stage keeps the reflex");
  const lifecycle = assets("dashboard-lifecycle.js");
  assert.match(lifecycle, /if \(shCompanionKind === "avatar"\) window\.WsCompanion\?\.reflex\?\.onBrainState\?\.\(detail\);/,
    "Brain-state reflex moves run only with the avatar stage mounted (a scenery-only stage has no body)");
  assert.match(lifecycle, /if \(detail\.kind === "handoff"\) window\.WsCompanionMessenger\?\.onBrainChanged\?\.\(detail\);/,
    "the handoff reaches the messenger at every level");
});

test("messenger host entry places: rail footer when the rail is docked, top when collapsed, top-right below 1100px; switching releases the slot", async () => {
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
  assert.equal(box.dataset.place, "top", "a collapsed rail beats the wide viewport");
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
  assert.equal(box.dataset.place, "top", "below 1100px: top-right");
  assert.equal(slot.hidden, true);

  const entry = box.children[0];
  entry.rect = { left: 368, top: 44, right: 412, bottom: 88, width: 44, height: 44 };
  h.win.innerWidth = 424; h.win.innerHeight = 800;
  h.M.open();
  await tick();
  assert.equal(popup.style.left, "12px");
  assert.equal(popup.style.width, "400px", "the popup stretches across the phone");
  assert.equal(popup.style.top, "96px", "from under the entry");
  assert.equal(parseInt(popup.style.top, 10) + parseInt(popup.style.height, 10), 800 - 38, "down to just above #shell-bottom");
  h.M.close();

  media.set({ wide: true, narrow: false });
  assert.equal(box.dataset.place, "rail");
  assert.deepEqual(places, ["rail", "top", "rail", "top", "rail"], "the shell hears each place change once");
  h.doc.documentElement.setAttribute("data-rail-collapsed", "true");
  h.mutate();
  host.dispose();
  assert.deepEqual(places.slice(5), ["top", "hidden"], "dispose reports hidden once, clearing the shell's float flag");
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
  const css = pages.slice(pages.indexOf("var companionStyleFiles"), pages.indexOf("var dashboardStyleFiles"));
  assert.ok(css.includes('"dashboard-companion-messenger-host.css"'));
  assert.ok(css.includes('"dashboard-companion-messenger-themes.css"'));
  const dashCss = pages.slice(pages.indexOf("var dashboardStyleFiles"), pages.indexOf("var trackerStyleFiles"));
  assert.ok(dashCss.includes('"dashboard-compact-themes.css"'));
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
  const source = assets("dashboard-companion-stage-layout.js");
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
