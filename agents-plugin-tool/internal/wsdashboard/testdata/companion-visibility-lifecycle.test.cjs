// Companion Slice 2 visibility, phased layout reads, and animation-restart contracts.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const assetsDir = path.join(__dirname, "..", "assets");
const whiteboardAssetsDir = path.join(__dirname, "..", "..", "wswhiteboard", "assets");
const readAsset = (dir, name) => fs.readFileSync(path.join(dir, name), "utf8");
const { loadCompanion } = require("./companion-vrm-test-support.cjs");
const { readAssetSource } = require("./asset-source.cjs");
const { fakeDoc, railFixture, mediaFixture } = require("./companion-fake-dom.cjs");

function makeTrackedEl(tag, doc, counts, extra = {}) {
  const classes = new Set();
  const children = [];
  const style = {
    setProperty(k, v) { this[k] = v; },
    getPropertyValue(k) { return this[k] || ""; },
    removeProperty(k) { delete this[k]; }
  };
  let ow = extra.offsetWidth ?? 120;
  let oh = extra.offsetHeight ?? 28;
  let rect = extra.rect || { left: 10, top: 120, right: 210, bottom: 148, width: 200, height: 28 };
  const el = {
    tagName: tag.toUpperCase(),
    id: "",
    title: "",
    textContent: "",
    hidden: false,
    dataset: {},
    attrs: {},
    style,
    children,
    ownerDocument: doc,
    classList: {
      add(...names) { names.forEach(n => n && classes.add(n)); el.className = [...classes].join(" "); },
      remove(...names) { names.forEach(n => classes.delete(n)); el.className = [...classes].join(" "); },
      contains(n) { return classes.has(n); },
      toggle(n, force) {
        const next = force === undefined ? !classes.has(n) : !!force;
        if (next) classes.add(n); else classes.delete(n);
        el.className = [...classes].join(" ");
        return next;
      }
    },
    className: "",
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k.startsWith("data-")) {
        const key = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        this.dataset[key] = String(v);
      }
    },
    getAttribute(k) { return this.attrs[k] ?? null; },
    append(...items) { children.push(...items); items.forEach(i => { if (i && typeof i === "object") i.parentElement = el; }); },
    appendChild(item) { this.append(item); return item; },
    insertBefore(item) { this.append(item); return item; },
    replaceChildren(...items) { children.length = 0; this.append(...items); },
    addEventListener() {},
    remove() { this.removed = true; },
    closest() { return null; },
    matches() { return false; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    get offsetWidth() { counts.offsetReads++; return ow; },
    set offsetWidth(v) { ow = v; },
    get offsetHeight() { counts.offsetReads++; return oh; },
    set offsetHeight(v) { oh = v; },
    getBoundingClientRect() { counts.rectReads++; return { ...rect }; },
    setRect(next) { rect = { ...next }; }
  };
  return el;
}

function makePhasedHarness(options = {}) {
  const counts = { offsetReads: 0, rectReads: 0, bottomReads: 0 };
  const frames = new Map();
  let seq = 0;
  let shellBottomHeight = options.shellBottomHeight ?? 26;
  const raf = fn => { frames.set(++seq, fn); return seq; };
  const caf = id => { frames.delete(id); };

  class FakeElement {}
  class FakeMutationObserver { observe() {} disconnect() {} takeRecords() { return []; } }

  const doc = {
    hidden: false,
    body: null,
    documentElement: null,
    createElement: tag => makeTrackedEl(tag, doc, counts),
    getElementById(id) {
      if (id !== "shell-bottom") return null;
      return {
        hidden: false,
        getBoundingClientRect() {
          counts.bottomReads++;
          return { height: shellBottomHeight };
        }
      };
    },
    querySelector() { return null; },
    addEventListener() {}
  };

  const win = {
    innerWidth: 1280,
    innerHeight: 800,
    devicePixelRatio: 1,
    document: doc,
    Element: FakeElement,
    MutationObserver: FakeMutationObserver,
    wsLayoutPhaseAssert: "throw",
    requestAnimationFrame: raf,
    cancelAnimationFrame: caf,
    WsShell: { companionContext: kind => ({ routeKind: kind, activity: "idle" }) }
  };

  const asyncErrors = [];
  const context = vm.createContext({
    window: win,
    document: doc,
    CSS: { escape: s => String(s) },
    URLSearchParams,
    AbortController,
    performance: { now: () => 1000 },
    requestAnimationFrame: raf,
    cancelAnimationFrame: caf,
    setTimeout() { return ++seq; },
    clearTimeout() {}
  });
  win.window = win;

  vm.runInContext(readAsset(whiteboardAssetsDir, "layout-phase.js"), context);
  for (const name of ["state-machine-input", "builtins", "scenes", "packs", "compositor", "scenarios", "quip", "alert", "stage-signals"]) {
    vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), context);
  }

  function step() {
    const pending = [...frames.values()];
    frames.clear();
    for (const fn of pending) fn();
  }

  function flushAll(limit = 8) {
    let steps = 0;
    while (frames.size && steps < limit) { step(); steps++; }
    return steps;
  }

  function assertNoViolations() {
    assert.equal(win.wsLayoutScheduler.violations.length, 0);
    assert.deepEqual(asyncErrors, []);
  }

  return {
    C: win.WsCompanion,
    win,
    doc,
    counts,
    frames,
    step,
    flushAll,
    assertNoViolations,
    setShellBottomHeight(h) { shellBottomHeight = h; }
  };
}

test("stage signals refresh rail landmark rects via wsReadPhase and perform zero steady reads", () => {
  const h = makePhasedHarness();
  const rowEl = makeTrackedEl("a", h.doc, h.counts, {
    rect: { left: 16, top: 240, right: 256, bottom: 276, width: 240, height: 36 }
  });
  const rail = makeTrackedEl("aside", h.doc, h.counts);
  rail.querySelector = sel => sel.includes('data-rid="r-alert"') ? rowEl : null;

  const node = makeTrackedEl("div", h.doc, h.counts);
  const menu = makeTrackedEl("div", h.doc, h.counts);
  node.append(menu);
  const popover = makeTrackedEl("div", h.doc, h.counts);
  const unreadBadge = makeTrackedEl("span", h.doc, h.counts);
  const unreadPop = makeTrackedEl("button", h.doc, h.counts);
  unreadPop.append(popover);

  const S = {
    rail,
    doc: h.doc,
    node,
    menu,
    unreadBadge,
    character: makeTrackedEl("button", h.doc, h.counts),
    unreadPopNum: makeTrackedEl("span", h.doc, h.counts),
    unreadPopTip: makeTrackedEl("span", h.doc, h.counts),
    unreadPop,
    cancel: new AbortController(),
    vw: 1280,
    vh: 800,
    now: 1000,
    state: { activity: "idle", routeKind: "session" },
    size: 160,
    vrmHeight: 200,
    activeRid: "r-active",
    position: { x: 140, y: 760 },
    home: { x: 140, y: 760, rail: true },
    bodyBox: { x: 60, y: 560, width: 160, height: 200 },
    cursor: { x: 0, y: 0 },
    cursorSeen: false,
    gaze: { x: 0, y: 0 },
    marks: Object.create(null),
    beat: { gaze: "rail-alert" },
    guards: {},
    posture: { activity: "idle", rid: "r-alert" },
    railEvents: {
      read: () => null,
      inactive: () => false,
      pending: () => true,
      posture: () => ({ activity: "idle", rid: "r-alert" })
    },
    runner: h.C.scenarioRunner(),
    pairs: h.C.signalPairs(),
    rig: null
  };

  const signals = h.C.stageSignals.create(S, {
    isVrm: () => true,
    schedule() {},
    markVrmActivity() {},
    invalidated() {},
    requestPack() {},
    reportFocus() {},
    abortVrmBreakout() {}
  });

  // Uncached look() schedules wsReadPhase without synchronous getBoundingClientRect.
  signals.look(0.1, 16, null);
  assert.equal(h.counts.rectReads, 0, "look() does not read rail geometry synchronously");
  assert.equal(h.frames.size, 1, "uncached rail landmark schedules a wsReadPhase job");

  h.step();
  assert.equal(h.counts.rectReads, 1, "wsReadPhase refreshes the rail row rect once");
  assert.deepEqual({ ...S.railMark }, { x: 136, y: 240 });

  // Steady animation frames perform zero layout reads while reusing cached coords.
  h.counts.rectReads = 0;
  for (let i = 0; i < 10; i++) signals.look(0.2 + i * 0.016, 16, null);
  assert.equal(h.counts.rectReads, 0, "steady look()/gazeMark()/railLandmark() performs zero layout reads");
  assert.equal(h.frames.size, 0, "cached landmark schedules no extra read jobs");

  // Rail mutation invalidates cache and schedules a fresh read-phase update on next look.
  rowEl.setRect({ left: 16, top: 310, right: 256, bottom: 346, width: 240, height: 36 });
  signals.observeRail(null, "r-active", null);
  assert.equal(h.counts.rectReads, 0, "observeRail performs zero synchronous layout reads");
  signals.look(0.5, 16, null);
  assert.equal(h.counts.rectReads, 0, "post-observe look schedules read rather than reading inline");
  assert.equal(h.frames.size, 1);
  h.step();
  assert.equal(h.counts.rectReads, 1);
  assert.deepEqual({ ...S.railMark }, { x: 136, y: 310 });

  // Reset clears the cache cleanly.
  h.counts.rectReads = 0;
  signals.reset("r-next", false);
  signals.look(0.6, 16, null);
  assert.equal(h.counts.rectReads, 0, "look after reset schedules read without sync measurement");
  assert.equal(h.frames.size, 1);
  h.step();
  assert.equal(h.counts.rectReads, 1);
  h.assertNoViolations();
});

test("stage effects measure decoration via wsReadPhase after count changes with zero steady reads", () => {
  const h = makePhasedHarness();
  const node = makeTrackedEl("div", h.doc, h.counts);
  const menu = makeTrackedEl("div", h.doc, h.counts);
  node.append(menu);
  const unreadBadge = makeTrackedEl("span", h.doc, h.counts);
  const unreadPop = makeTrackedEl("button", h.doc, h.counts);
  unreadPop.append(makeTrackedEl("div", h.doc, h.counts));

  const S = {
    doc: h.doc,
    node,
    menu,
    unreadBadge,
    character: makeTrackedEl("button", h.doc, h.counts),
    unreadPopNum: makeTrackedEl("span", h.doc, h.counts),
    unreadPopTip: makeTrackedEl("span", h.doc, h.counts),
    unreadPop,
    cancel: new AbortController(),
    vw: 1280,
    vh: 800,
    size: 160,
    vrmHeight: 200,
    position: { x: 140, y: 760 },
    bodyBox: { x: 60, y: 560, width: 160, height: 200 },
    fx: { data: { kind: "badge", text: "!" } },
    lastCount: null,
    quipCtrl: null,
    alertCtrl: null
  };

  const signals = h.C.stageSignals.create(S, {
    isVrm: () => true,
    schedule() {},
    markVrmActivity() {},
    invalidated() {},
    requestPack() {},
    reportFocus() {},
    abortVrmBreakout() {}
  });

  signals.effects({ count: 2 }, 0.25, 0);
  assert.equal(h.counts.offsetReads, 0, "effects() avoids synchronous offsetWidth/offsetHeight reads");
  assert.equal(h.frames.size, 1, "decoration change queues wsReadPhase fx-measure");

  // Customize element dimensions before the read phase runs.
  S.decoration.offsetWidth = 84;
  S.decoration.offsetHeight = 30;
  h.step();
  assert.equal(h.counts.offsetReads, 2, "fx-measure reads offsetWidth and offsetHeight inside read phase");
  assert.equal(S.fxWidth, 84);
  assert.equal(S.fxHeight, 30);

  // Steady frames reuse cached S.fxWidth/S.fxHeight with zero reads.
  h.counts.offsetReads = 0;
  for (let i = 0; i < 6; i++) signals.effects({ count: 2 }, 0.3 + i * 0.1, i * 0.1);
  assert.equal(h.counts.offsetReads, 0, "steady effects() frames perform zero layout reads");

  // Hiding before flush cancels pending fx-measure read.
  signals.effects({ count: 3 }, 0.5, 0);
  assert.equal(h.frames.size, 1);
  S.fx = { data: null };
  signals.effects(null, 0, 0);
  h.flushAll();
  assert.equal(h.counts.offsetReads, 0, "hiding decoration cancels pending fx-measure read");
  h.assertNoViolations();
});

test("unreadArrive restarts is-arriving across write phases without synchronous offsetWidth reads", () => {
  const h = makePhasedHarness();
  const node = makeTrackedEl("div", h.doc, h.counts);
  const menu = makeTrackedEl("div", h.doc, h.counts);
  node.append(menu);
  const unreadBadge = makeTrackedEl("span", h.doc, h.counts);
  const popover = makeTrackedEl("div", h.doc, h.counts);
  const unreadPop = makeTrackedEl("button", h.doc, h.counts);
  unreadPop.append(popover);

  const S = {
    doc: h.doc,
    node,
    menu,
    unreadBadge,
    character: makeTrackedEl("button", h.doc, h.counts),
    unreadPopNum: makeTrackedEl("span", h.doc, h.counts),
    unreadPopTip: makeTrackedEl("span", h.doc, h.counts),
    unreadPop,
    cancel: new AbortController(),
    unreadCount: 0,
    knockTimers: new Set(),
    unreadLabel: ""
  };

  const signals = h.C.stageSignals.create(S, {
    isVrm: () => true,
    schedule() {},
    markVrmActivity() {},
    invalidated() {},
    requestPack() {},
    reportFocus() {},
    abortVrmBreakout() {}
  });

  // First arrival (0 -> 1): schedules write phase to add is-arriving, zero offset reads.
  signals.syncUnread(); // Establish the opening baseline before a later arrival.
  S.brainUnread = { unread: 1 };
  signals.syncUnread();
  assert.equal(h.counts.offsetReads, 0, "initial unreadArrive triggers zero layout reads");
  assert.equal(S.character.dataset.unread, "1");
  assert.equal(S.unreadPopNum.textContent, "1");
  h.step();
  assert.equal(unreadPop.classList.contains("is-arriving"), true, "frame 1 write phase applies is-arriving");

  // Active restart (1 -> 2): removes class in frame N write phase, re-adds in frame N+1 write phase.
  S.brainUnread = { unread: 2 };
  signals.syncUnread();
  assert.equal(h.counts.offsetReads, 0, "restart unreadArrive avoids void offsetWidth flush");
  assert.equal(S.unreadPopNum.textContent, "2");
  h.step();
  assert.equal(unreadPop.classList.contains("is-arriving"), false, "frame N write phase strips is-arriving");
  assert.equal(h.frames.size, 1, "frame N+1 write phase is queued to re-apply is-arriving");
  h.step();
  assert.equal(unreadPop.classList.contains("is-arriving"), true, "frame N+1 write phase restores is-arriving");
  assert.equal(h.counts.offsetReads, 0, "entire multi-frame unread restart performs zero layout reads");
  h.assertNoViolations();
});

test("quip controller measures bubble size and shell-bottom via wsReadPhase with zero steady reads", () => {
  const h = makePhasedHarness({ shellBottomHeight: 28 });
  const parent = makeTrackedEl("div", h.doc, h.counts);
  const quip = h.C.quip.create(parent, h.doc);

  assert.equal(quip.set("Hello from wsReadPhase"), true);
  assert.equal(h.counts.offsetReads, 0, "set() performs zero synchronous offset reads");
  assert.equal(h.counts.bottomReads, 0, "set() performs zero synchronous shell-bottom reads");
  assert.equal(h.frames.size, 1);

  const el = parent.children[0];
  el.offsetWidth = 188;
  el.offsetHeight = 36;

  // Before flush, position() uses fallback dimensions and requests measure without inline reads.
  const first = quip.position({ vw: 1280, vh: 800, isVrm: true, position: { x: 200, y: 600 }, vrmHeight: 200 });
  assert.ok(first);
  assert.equal(h.counts.offsetReads, 0);
  assert.equal(h.counts.bottomReads, 0);

  // Flush read phase once: reads bubble dimensions and shell-bottom height once.
  h.step();
  assert.equal(h.counts.offsetReads, 2, "read phase measures bubble width and height once");
  assert.equal(h.counts.bottomReads, 1, "read phase measures shell-bottom once for vh=800");

  // Steady frames perform zero reads even as headAnchor moves.
  h.counts.offsetReads = 0;
  h.counts.bottomReads = 0;
  let lastBox = null;
  for (let i = 0; i < 8; i++) {
    lastBox = quip.position({
      vw: 1280,
      vh: 800,
      isVrm: true,
      headAnchor: { viewportX: 210 + i * 2, viewportY: 420 },
      position: { x: 200, y: 600 },
      vrmHeight: 200
    });
  }
  assert.equal(lastBox.width, 188);
  assert.equal(lastBox.height, 36);
  assert.equal(h.counts.offsetReads, 0, "steady quip.position performs zero offset reads");
  assert.equal(h.counts.bottomReads, 0, "steady quip.position performs zero shell-bottom reads");
  assert.equal(h.frames.size, 0, "steady quip.position schedules no redundant reads");

  // Viewport height change schedules a refreshed shell-bottom read via wsReadPhase.
  h.setShellBottomHeight(40);
  quip.position({ vw: 1280, vh: 900, isVrm: true, position: { x: 200, y: 600 }, vrmHeight: 200 });
  assert.equal(h.counts.bottomReads, 0, "vh change avoids synchronous shell-bottom read");
  h.step();
  assert.equal(h.counts.bottomReads, 1, "vh change refreshes shell-bottom in read phase");

  // Pending measure cancels cleanly on dispose.
  quip.set("Another message");
  assert.equal(h.frames.size, 1);
  quip.dispose();
  h.counts.offsetReads = 0;
  h.counts.bottomReads = 0;
  h.flushAll();
  assert.equal(h.counts.offsetReads, 0);
  assert.equal(h.counts.bottomReads, 0);
  h.assertNoViolations();
});

test("alert pill measures size and shell-bottom via wsReadPhase with zero steady reads", () => {
  const h = makePhasedHarness({ shellBottomHeight: 30 });
  const parent = makeTrackedEl("div", h.doc, h.counts);
  const alert = h.C.alertSource.create(parent, h.doc);

  assert.equal(alert.show({ rid: "s-1", title: "Worker session", reason: "approval" }), true);
  assert.equal(h.counts.offsetReads, 0, "show() performs zero synchronous offset reads");
  assert.equal(h.counts.bottomReads, 0, "show() performs zero synchronous bottom reads");

  const el = parent.children[0];
  el.offsetWidth = 172;
  el.offsetHeight = 26;

  // Position before flush performs zero layout reads.
  const first = alert.position({ vw: 1280, vh: 800, position: { x: 200, y: 600 }, vrmHeight: 200 });
  assert.ok(first);
  assert.equal(h.counts.offsetReads, 0);
  assert.equal(h.counts.bottomReads, 0);

  // Flush read phase once.
  h.step();
  assert.equal(h.counts.offsetReads, 2, "read phase measures alert pill width and height once");
  assert.equal(h.counts.bottomReads, 1, "read phase measures shell-bottom once for vh=800");

  // Steady frames perform zero reads.
  h.counts.offsetReads = 0;
  h.counts.bottomReads = 0;
  let lastBox = null;
  for (let i = 0; i < 8; i++) {
    lastBox = alert.position({
      vw: 1280,
      vh: 800,
      headAnchor: { viewportX: 200 + i * 3, viewportY: 430 },
      above: 380,
      position: { x: 200, y: 600 },
      vrmHeight: 200
    });
  }
  assert.equal(lastBox.width, 172);
  assert.equal(lastBox.height, 26);
  assert.equal(h.counts.offsetReads, 0, "steady alert.position performs zero offset reads");
  assert.equal(h.counts.bottomReads, 0, "steady alert.position performs zero bottom reads");

  // Finite bottomInset skips shell-bottom reads even across vh changes.
  alert.position({ vw: 1280, vh: 920, bottomInset: 24, position: { x: 200, y: 600 }, vrmHeight: 200 });
  h.flushAll();
  assert.equal(h.counts.bottomReads, 0, "explicit bottomInset never measures shell-bottom");

  // Dispose cancels pending read work.
  alert.show({ rid: "s-2", title: "Other session", reason: "ask" });
  alert.dispose();
  h.counts.offsetReads = 0;
  h.counts.bottomReads = 0;
  h.flushAll();
  assert.equal(h.counts.offsetReads, 0);
  assert.equal(h.counts.bottomReads, 0);
  h.assertNoViolations();
});

// Run the actual stage, layout, signals, scheduler and lease registry. Only the
// pack transport, quick menu and GPU rig are doubles; all clocks are simulated.
function stageHarness() {
  let now = 1000, seq = 0, contextLost = false, railShown = true;
  const frames = new Map(), timers = new Map(), errors = [], reads = [], renders = [];
  const observers = [];
  const doc = fakeDoc(), media = mediaFixture({ wide: true });
  const { rail, slot } = railFixture(doc);
  const list = doc.createElement("div"); list.id = "rlist"; rail.append(list);
  const win = {
    document: doc, innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1,
    performance: { now: () => now }, localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: media.matchMedia, addEventListener() {}, removeEventListener() {},
    WsShell: { companionContext: () => ({ activity: "idle", routeKind: "session", landmarks: {}, events: [] }) },
    wsLayoutPhaseAssert: "throw", console: { error: (...args) => errors.push(args) }
  };
  const raf = fn => { frames.set(++seq, fn); return seq; };
  const caf = id => frames.delete(id);
  const timeout = (fn, ms) => { timers.set(++seq, { fn, at: now + ms }); return seq; };
  Object.assign(win, { requestAnimationFrame: raf, cancelAnimationFrame: caf, setTimeout: timeout, clearTimeout: id => timers.delete(id) });
  doc.defaultView = win;
  class Observer {
    constructor(fn) { this.fn = fn; this.targets = new Set(); observers.push(this); }
    observe(target) { this.targets.add(target); }
    unobserve(target) { this.targets.delete(target); }
    disconnect() { this.targets.clear(); }
  }
  const { C, context } = loadCompanion({ window: win, document: doc, localStorage: win.localStorage,
    performance: win.performance, console: win.console, wsT: k => k,
    requestAnimationFrame: raf, cancelAnimationFrame: caf,
    setTimeout: timeout, clearTimeout: win.clearTimeout,
    MutationObserver: Observer, ResizeObserver: Observer });
  for (const name of ["layout-phase.js", "activity-lease.js"]) vm.runInContext(readAsset(whiteboardAssetsDir, name), context);
  vm.runInContext(readAsset(assetsDir, "dashboard-companion-alert.js"), context);
  const read = name => { reads.push([name, win.wsLayoutScheduler.phase()]); };
  rail.getBoundingClientRect = () => { read("rail"); return { left: 0, top: 36, bottom: 934, width: 280, height: 898 }; };
  slot.getBoundingClientRect = () => { read("slot"); return { left: 0, top: 694, bottom: 934, width: 280, height: 240 }; };
  let top = 0;
  Object.defineProperty(list, "scrollTop", { get() { read("scrollTop"); return top; }, set(v) { top = v; } });
  win.getComputedStyle = () => { read("style"); return { visibility: railShown ? "visible" : "hidden", display: "flex" }; };
  let S, hideCharacter, stops = 0, speaking = false;
  const rig = {
    renderer: "vrm", mount() {}, dispose() {}, pause() {}, resume() {},
    isContextLost: () => contextLost, isSpeaking: () => speaking,
    startSpeech() { speaking = true; return true; }, stopSpeech() { speaking = false; stops++; },
    setViewport() {}, setAnchorRect() {},
    view() { return { pose: "stand", render(_age, _gaze, _unused, extra) { renders.push({ now: S.now, ...extra }); } }; }
  };
  let callbacks;
  C.makeVrmAdapter = (_pack, options) => { callbacks = options; return rig; };
  const pack = { id: "test", rev: "1", renderer: "vrm", manifest: {} };
  C.packLoader = activate => {
    let selected;
    return { load(id, _state, force) { if (selected === id && !force) return; selected = id; activate(id ? pack : null); }, dispose() {} };
  };
  C.quickMenu = (_node, _character, _menu, _options, handlers) => {
    hideCharacter = handlers.mute;
    return { close() {}, rebuild() {}, place() {}, measure() {} };
  };
  C.focus?.dispose(); C.focus = null;
  const create = C.stageSignals.create;
  C.stageSignals.create = (state, deps) => { S = state; return create(state, deps); };
  const api = C.mount({ level: "avatar", enabled: true, pack: "test", stageScene: "off" });
  function step(ms = 200) {
    now += ms;
    for (const [id, timer] of [...timers]) if (timer.at <= now) { timers.delete(id); timer.fn(); }
    const batch = [...frames.values()]; frames.clear();
    batch.forEach(fn => fn(now));
    assert.deepEqual(errors, [], "lease and scheduler callbacks must not swallow errors");
  }
  function settle() { for (let i = 0; i < 8; i++) step(); }
  function hidden(value) {
    doc.hidden = value; doc.visibilityState = value ? "hidden" : "visible";
    doc.dispatchEvent({ type: "visibilitychange" });
  }
  function invalidateRoot() {
    observers.filter(o => o.targets.has(doc.documentElement)).forEach(o => o.fn([]));
  }
  settle(); reads.length = 0;
  return { api, C, S, doc, win, rail, list, frames, timers, reads, renders, rig, step, settle, hidden, hideCharacter,
    stops: () => stops, advance(ms) { now += ms; }, snapshot: () => win.wsActivityLease.snapshot(),
    loseContext(value) { contextLost = value; callbacks[value ? "onContextLost" : "onContextRestored"](); },
    showRail(value) { railShown = value; invalidateRoot(); settle(); },
    resize() { observers.filter(o => o.targets.has(rail)).forEach(o => o.fn([])); }
  };
}

test("visible opted-in VRM animates at idle and during rail scrolling with no steady geometry reads", () => {
  const h = stageHarness();
  h.advance(90001); h.step(); h.step();
  assert.equal(h.S.vrmIdleMode, true);
  const rendered = h.renders.length;
  for (let i = 0; i < 10; i++) h.step();
  assert.ok(h.renders.length > rendered, "idle breathing keeps rendering");
  assert.ok(h.frames.size + h.timers.size > 0, "idle remains scheduled");
  assert.equal(h.reads.length, 0, "steady idle ticks read no layout geometry");
  for (let i = 0; i < 5; i++) {
    h.list.scrollTop += 40;
    h.reads.length = 0;
    h.list.dispatchEvent({ type: "scroll", target: h.list });
    assert.equal(h.reads.length, 0, "scroll listener records intent without measuring");
    h.step();
    assert.deepEqual(h.reads.map(r => r[1]), ["read"], "scrollTop sampling runs in wsReadPhase");
  }
  assert.equal(h.S.vrmIdleMode, false);
  assert.ok(h.frames.size + h.timers.size > 0, "scrolling keeps VRM scheduled");
  h.reads.length = 0; h.step(); h.step();
  assert.equal(h.reads.length, 0, "steady active frames use cached character/container geometry");
  h.resize();
  assert.equal(h.reads.length, 0, "observer only marks geometry dirty");
  h.step();
  assert.ok(h.reads.length > 0);
  assert.ok(h.reads.every(r => r[1] === "read"));
  h.api.dispose();
});

for (const reason of ["document", "character", "rail", "context", "opt-out", "dispose"]) {
  test(`${reason} cancels stage producers and wake remeasures once with bounded dt`, () => {
    const h = stageHarness();
    if (reason === "document") h.hidden(true);
    if (reason === "character") h.hideCharacter();
    if (reason === "rail") h.showRail(false);
    if (reason === "context") h.loseContext(true);
    if (reason === "opt-out") h.api.apply({ level: "off", enabled: false, pack: "", stageScene: "off" });
    if (reason === "dispose") h.api.dispose();
    assert.equal(h.frames.size, 0, "no actual queued frames");
    assert.equal(h.timers.size, 0, "no actual timers");
    assert.equal(h.snapshot().totals.raf, 0);
    assert.equal(h.snapshot().totals.timers, 0);
    if (reason === "document") {
      assert.equal(h.snapshot().totals.observers, 0);
      assert.equal(h.snapshot().totals.listeners, 0);
    }
    h.reads.length = 0;
    h.list.dispatchEvent({ type: "scroll", target: h.list }); h.step(300000);
    assert.equal(h.reads.length, 0, "suspended producers cannot measure");
    const priorNow = h.S.now;
    if (reason === "document") h.hidden(false);
    if (reason === "character") h.api.showCharacter();
    if (reason === "rail") h.showRail(true);
    if (reason === "context") h.loseContext(false);
    if (reason === "opt-out") h.api.apply({ level: "avatar", enabled: true, pack: "test", stageScene: "off" });
    if (reason !== "dispose") {
      h.settle();
      assert.ok(h.S.now > priorNow, "wake resumes simulation");
      assert.ok(h.S.now - priorNow <= 8 * 200, "hidden wall time never becomes catch-up dt");
      assert.equal(h.reads.filter(r => r[0] === "rail").length, 1, "wake refreshes container geometry once");
      assert.ok(h.reads.every(r => r[1] === "read"), "all wake reads use wsReadPhase");
    }
    h.api.dispose();
  });
}

for (const gate of ["document", "character", "rail"]) {
  test(`speech survives ${gate} suspension while hidden commands keep their visibility gates`, () => {
    const h = stageHarness();
    const speech = "Keep this speech across suspension. ".repeat(3).trim();
    assert.equal(h.api.command({ sessionId: "*", quip: speech, ttl_ms: 30000 }), true);
    h.step(16);
    const beforeDeadline = h.S.quipUntil, stops = h.stops();
    if (gate === "document") h.hidden(true);
    if (gate === "character") h.hideCharacter();
    if (gate === "rail") h.showRail(false);
    assert.equal(h.api.command({ sessionId: "*", quip: "Hidden speech", pop: { id: "sweat", at: "side" } }), false);
    assert.equal(h.frames.size + h.timers.size, 0);
    h.step(300000);
    assert.equal(h.stops(), stops, "suspension cannot clear active speech");
    assert.equal(h.S.pendingQuip || h.S.quipCtrl.element()?.textContent, speech);
    if (gate === "document") h.hidden(false);
    if (gate === "character") h.api.showCharacter();
    if (gate === "rail") h.showRail(true);
    h.settle();
    assert.ok(h.S.quipUntil > beforeDeadline + 290000, "bubble lifetime pauses with the speech driver");
    assert.equal(h.S.pendingQuip || h.S.quipCtrl.element()?.textContent, speech);
    assert.equal(h.stops(), stops);
    h.api.dispose();
  });
}

test("hidden semantic asks, errors, unread and session changes survive with no visual producers", () => {
  const h = stageHarness(), fired = [];
  h.hidden(true);
  h.api.reset("new-session", true);
  const fire = h.S.runner.fire;
  h.S.runner.fire = (...args) => { fired.push(args[0]); return fire(...args); };
  for (const kind of ["ask.open", "session.error"]) {
    h.api.receiveSignal({ kind, rid: "new-session", token: kind, source: "rail", reason: "approval" });
  }
  h.api.context({ activity: "permission", routeKind: "session", sessionId: "new-session", landmarks: {}, events: [] }, { left: 0, top: 0 });
  h.api.brainUnread({ epoch: 1, seq: 1, replyId: "new-session", unread: 3 });
  assert.ok(fired.includes("ask.open")); assert.ok(fired.includes("session.error"));
  assert.equal(h.S.activeRid, "new-session");
  assert.equal(h.S.state.activity, "permission");
  assert.equal(h.S.unreadCount, 3);
  assert.equal(h.S.alertCtrl.isVisible(), false, "hidden asks retain semantic state without a stale pill");
  assert.equal(h.frames.size + h.timers.size, 0);
  assert.equal(h.snapshot().totals.raf + h.snapshot().totals.timers, 0);
  h.hidden(false); h.settle();
  assert.equal(h.S.activeRid, "new-session");
  assert.equal(h.S.state.activity, "permission");
  assert.equal(h.S.unreadCount, 3);
  assert.ok(h.renders.length > 0);
  h.api.dispose();
});

test("stage dt retains the active 50ms and idle 200ms clamps", () => {
  const h = stageHarness();
  let before = h.S.now;
  h.step(1000);
  assert.equal(h.S.now - before, 50);
  h.advance(90001); before = h.S.now; h.step(1000);
  assert.equal(h.S.vrmIdleMode, true);
  assert.equal(h.S.now - before, 200);
  h.hidden(true); h.step(300000); before = h.S.now;
  h.hidden(false);
  for (let i = 0; i < 4 && h.S.now === before; i++) h.step(16);
  assert.equal(h.S.now - before, 16, "first wake frame resets its clock");
  h.api.dispose();
});

test("reloading an active pack retains the layout job that reactivates its replacement", () => {
  const h = stageHarness(), renders = h.renders.length;
  h.api.packsChanged(); h.settle();
  assert.equal(h.S.vrmRailVisible, true);
  assert.ok(h.renders.length > renders);
  assert.ok(h.snapshot().owners["companion-stage"].activeLeases > 0);
  h.api.dispose();
});

test("suspending a stage during a resize cancels its pending drag frame", () => {
  const h = stageHarness();
  const event = type => ({ type, button: 0, pointerId: 1, clientX: 20, clientY: type === "pointerdown" ? 800 : 760, preventDefault() {} });
  h.S.grip.dispatchEvent(event("pointerdown"));
  h.S.grip.dispatchEvent(event("pointermove"));
  h.hidden(true);
  assert.equal(h.frames.size + h.timers.size, 0);
  assert.equal(h.snapshot().totals.raf + h.snapshot().totals.timers, 0);
  h.api.dispose();
});

test("stage schedule() called during early stageWindow setup does not hit a stageLease TDZ ReferenceError", () => {
  const doc = fakeDoc();
  const { rail } = railFixture(doc);
  const win = {
    document: doc, innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1,
    performance: { now: () => 1000 }, localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: mediaFixture({ wide: true }).matchMedia, addEventListener() {}, removeEventListener() {},
    WsShell: { companionContext: () => ({ activity: "idle", routeKind: "session", landmarks: {}, events: [] }) },
    requestAnimationFrame: () => 1, cancelAnimationFrame() {}, setTimeout: () => 1, clearTimeout() {}
  };
  doc.defaultView = win;
  class Observer { observe() {} unobserve() {} disconnect() {} }
  const { C, context } = loadCompanion({
    window: win, document: doc, localStorage: win.localStorage,
    performance: win.performance, wsT: k => k,
    requestAnimationFrame: win.requestAnimationFrame, cancelAnimationFrame: win.cancelAnimationFrame,
    setTimeout: win.setTimeout, clearTimeout: win.clearTimeout,
    MutationObserver: Observer, ResizeObserver: Observer
  });
  vm.runInContext(readAsset(whiteboardAssetsDir, "activity-lease.js"), context);
  C.stageWindow = (_rail, _scene, _idle, onWake) => {
    onWake();
    return { sync() {}, refresh() {}, wake() {}, dispose() {} };
  };
  C.packLoader = () => ({ load() {}, reload() {}, dispose() {} });
  const api = C.mount({ level: "avatar", enabled: true, pack: "test", stageScene: "off" });
  api.dispose();
});
