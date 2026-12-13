// Companion Slice 2 visibility, phased layout reads, and animation-restart contracts.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const assetsDir = path.join(__dirname, "..", "assets");
const whiteboardAssetsDir = path.join(__dirname, "..", "..", "wswhiteboard", "assets");
const readAsset = (dir, name) => fs.readFileSync(path.join(dir, name), "utf8");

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
    setTimeout(fn) {
      try { fn(); } catch (err) { asyncErrors.push(err); }
      return 0;
    },
    clearTimeout() {}
  });
  win.window = win;

  vm.runInContext(readAsset(whiteboardAssetsDir, "layout-phase.js"), context);
  for (const name of ["builtins", "scenarios", "quip", "alert", "stage-signals"]) {
    vm.runInContext(readAsset(assetsDir, `dashboard-companion-${name}.js`), context);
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
    assert.deepEqual(win.wsLayoutScheduler.violations, []);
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
    unreadPop,
    cancel: new AbortController(),
    vw: 1280,
    vh: 800,
    now: 1000,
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
  assert.deepEqual(S.railMark, { x: 136, y: 240 });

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
  assert.deepEqual(S.railMark, { x: 136, y: 310 });

  // Reset clears the cache cleanly.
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
    unreadPop,
    cancel: new AbortController(),
    unreadCount: 0,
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
  signals.syncUnread(1, "1 unread");
  assert.equal(h.counts.offsetReads, 0, "initial unreadArrive triggers zero layout reads");
  assert.equal(popover.dataset.unread, "1");
  h.step();
  assert.equal(unreadPop.classList.contains("is-arriving"), true, "frame 1 write phase applies is-arriving");

  // Active restart (1 -> 2): removes class in frame N write phase, re-adds in frame N+1 write phase.
  signals.syncUnread(2, "2 unread");
  assert.equal(h.counts.offsetReads, 0, "restart unreadArrive avoids void offsetWidth flush");
  assert.equal(popover.dataset.unread, "2");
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
  const alert = h.C.alert.create(parent, h.doc);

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
