"use strict";

// Cached-session re-entry hotfix regressions:
// 1. dashboard-audit-rows.js coalesces event/observer triggers via rAF/timer.
// 2. dashboard-whiteboard-only.js skips unchanged server posture revisions.
// 3. dashboard-companion-relay.js defers reveal reconcile(true) off the reveal
//    turn and cancels it on dispose; hide cancels only geometry work.
// 4. dashboard-conv-motion.js suppresses catch-up flights, pop-in layout reads,
//    and badge reflows during the post-reveal settle window.
// 5. dashboard-frames.js & dashboard-board.js snap wbUnmounted/returning
//    doc-frames without WAAPI growth and batch/skip boardFlash reflows.

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { installDocumentFragments } = require("./document-fragments.cjs");
const { createSessionHarness } = require("./session-controls-fixture.cjs");
const { readAssetSource } = require("./asset-source.cjs");

function readAsset(name) {
  return readAssetSource("wsdashboard", name);
}

function extractFunc(source, name) {
  const m = source.match(
    new RegExp(
      "\\n  function " +
        name +
        "\\([^\\n]*\\)\\s*\\{[^\\n]*\\}\\n|\\n  function " +
        name +
        "\\([\\s\\S]*?\\n  \\}\\n"
    )
  );
  assert.ok(m, "function not found: " + name);
  return m[0];
}

test("dashboard-audit-rows coalesces reveal bursts into one scheduled reconcile pass", async () => {
  const src = readAsset("dashboard-audit-plan.js") + readAsset("dashboard-audit-rows.js");
  const listeners = {};
  const observerCbs = [];
  const rafs = new Map();
  let nextRaf = 1;
  let reconcileScans = 0;

  const entryNode = {
    nodeType: 1,
    nextElementSibling: null,
    classList: { contains: () => false },
    hasAttribute(k) {
      return k === "data-entry";
    },
    getAttribute(k) {
      if (k === "data-entry") return "e1";
      return null;
    },
    matches(sel) {
      return sel.includes("[data-entry]");
    },
    querySelectorAll() {
      return [];
    },
    querySelector() {
      return null;
    },
  };

  const entriesEl = {
    firstElementChild: entryNode,
    children: [entryNode],
    querySelectorAll() {
      return [];
    },
    querySelector() {
      return null;
    },
  };

  const liveEl = {
    querySelector(sel) {
      if (sel.includes("[data-retry-attempt]")) return { getAttribute: () => "1" };
      if (sel.includes("[data-audit-owner]")) return {};
      return null;
    },
  };

  const convoEl = {
    querySelectorAll(sel) {
      if (sel === "[data-au-row-key]") reconcileScans++;
      return [];
    },
  };

  const doc = {
    hidden: false,
    addEventListener(type, fn) {
      (listeners[type] ||= []).push(fn);
    },
    getElementById(id) {
      if (id === "r-convlive") return liveEl;
      if (id === "r-entries") return { querySelector: () => entriesEl };
      if (id === "convo") return convoEl;
      return null;
    },
    querySelector(sel) {
      if (sel.includes(".centries")) return entriesEl;
      return null;
    },
    querySelectorAll() {
      return [];
    },
  };

  const ctx = vm.createContext({
    doc,
    root: { getAttribute: () => "lead-reentry" },
    $: (id) => (id === "convo" ? convoEl : null),
    window: { WsAudit: {} },
    rid: "lead-reentry",
    sessionAfterPaint: f => f(),
    shHidden: false,
    stick: false,
    Map,
    Set,
    WeakMap,
    Array,
    Object,
    Promise,
    requestAnimationFrame(fn) {
      const id = nextRaf++;
      rafs.set(id, fn);
      return id;
    },
    cancelAnimationFrame(id) {
      rafs.delete(id);
    },
    MutationObserver: class {
      constructor(cb) {
        observerCbs.push(cb);
      }
      observe() {}
      takeRecords() {
        return [];
      }
    },
    fetch: () => Promise.resolve({ ok: true, json: () => Promise.resolve({ events: [] }) }),
  });

  vm.runInContext(src, ctx);

  // Initial init ran once synchronously.
  const initScans = reconcileScans;
  assert.equal(initScans, 1);
  assert.equal(rafs.size, 0);

  // Multiple burst events in the same turn queue only one rAF reconcile.
  (listeners["ws-entries-merged"] || []).forEach((fn) => fn());
  (listeners["ws-approval-rows-changed"] || []).forEach((fn) => fn());
  observerCbs.forEach((cb) => cb());

  assert.equal(rafs.size, 1, "expected burst triggers to share one rAF");
  assert.equal(reconcileScans, initScans, "burst should not reconcile synchronously");

  const scheduled = [...rafs.values()];
  rafs.clear();
  scheduled.forEach((fn) => fn());
  assert.equal(reconcileScans, initScans + 1, "flushing rAF performs one reconcile");

  // Direct WsAuditRows.reconcile() runs synchronously and cancels queued work.
  (listeners["ws-approval-rows-changed"] || []).forEach((fn) => fn());
  assert.equal(rafs.size, 1);
  ctx.window.WsAuditRows.reconcile();
  assert.equal(rafs.size, 0, "synchronous reconcile clears pending scheduled tick");
  assert.equal(reconcileScans, initScans + 2);
});

// Ticket 261212 retires visual folding; server posture sync remains live.
test("dashboard-whiteboard-only skips unchanged server revisions on reentry", async () => {
  const h = createSessionHarness({ serverOn: true, serverRev: 1, stored: "on" });
  assert.equal(h.wbOnlyOn(), true, "initial server posture applied");
  assert.equal(h.clive.getAttribute("data-wbonly"), "1");
  const baseline = [h.dom.storageWrites.length, h.dom.store.size];
  h.wbSyncFromServer();
  h.wbSyncFromServer();
  await h.flush();
  assert.deepEqual([h.dom.storageWrites.length, h.dom.store.size], baseline, "unchanged revision causes no storage writes");
  assert.equal(h.wbOnlyOn(), true);

  h.clive.setAttribute("data-wbonly", "0");
  h.clive.setAttribute("data-wbonly-rev", "2");
  h.wbSyncFromServer();
  await h.flush();
  assert.equal(h.wbOnlyOn(), false, "newer server revision syncs the mode");
  assert.equal(h.dom.store.has("ws.dashboard.whiteboardFirst.r1"), false);
});

test("dashboard-companion-relay defers reveal reconcile off visible() and cancels on dispose; hide cancels only geometry", () => {
  const src = readAsset("dashboard-companion-relay.js");

  function setup() {
    let hidden = true;
    const listeners = {};
    const rafs = new Map();
    const timers = new Map();
    const microtasks = [];
    let nextId = 1;
    let collects = 0;

    const row = {
      dataset: { entry: "e1" },
      hasAttribute: () => false,
      matches: () => false,
      querySelector: () => null,
    };

    const doc = {
      body: { classList: { contains: () => false } },
      querySelector: () => null,
      addEventListener(type, fn) {
        (listeners[type] ||= []).push(fn);
      },
      removeEventListener() {},
    };

    const ctxObj = {
      doc,
      window: {
        WsShell: { companionContext: () => ({ landmarks: {} }) },
        addEventListener() {},
        removeEventListener() {},
        // The shared layout scheduler frames on window.requestAnimationFrame.
        requestAnimationFrame(fn) {
          const id = nextId++;
          rafs.set(id, fn);
          return id;
        },
        cancelAnimationFrame(id) {
          rafs.delete(id);
        },
      },
      AbortController,
      MutationObserver: class {
        observe() {}
        disconnect() {}
      },
      ResizeObserver: class {
        observe() {}
        disconnect() {}
      },
      performance: { now: () => 1000 },
      Date,
      setTimeout(fn) {
        const id = nextId++;
        timers.set(id, fn);
        return id;
      },
      clearTimeout(id) {
        timers.delete(id);
      },
      queueMicrotask: (fn) => microtasks.push(fn),
      rid: "lead",
      lead: {},
      boardLatest: null,
      TL_ASK: "ask",
      companionStreamReady: true,
      q: () => [],
      boardQ: () => [],
      region: () => ({}),
      hudReadData: () => ({ roots: [], completed: 0 }),
      entriesBox() {
        collects++;
        return { children: [row] };
      },
      $: () => null,
      pageHidden: () => hidden,
      showRegions() {},
      shPost() {},
      innerHeight: 1000,
      innerWidth: 1000,
    };

    const ctx = vm.createContext(ctxObj);
    installDocumentFragments(ctx);
    vm.runInContext(src + "\nthis.relay = startCompanionRelay();", ctx);
    return {
      ctx,
      rafs,
      timers,
      getCollects: () => collects,
      drainMicrotasks() {
        while (microtasks.length) microtasks.shift()();
      },
      setHidden(v) {
        hidden = v;
        (listeners.visibilitychange || []).forEach((fn) => fn());
      },
    };
  }

  // Reveal: neither start nor visible() reconciles synchronously; the
  // semantic baseline runs off that turn and geometry waits for a read phase.
  const a = setup();
  assert.equal(a.rafs.size, 0, "a hidden relay queues no geometry frame");
  a.setHidden(false);
  assert.equal(a.getCollects(), 0, "reveal must not synchronously run reconcile/collect");
  assert.equal(a.rafs.size, 1, "reveal queues one shared geometry frame");
  assert.equal(a.timers.size, 0, "reveal schedules no timer");
  a.drainMicrotasks();
  assert.ok(a.getCollects() > 0, "the deferred reveal runs reconcile(true)");
  a.ctx.relay.dispose();

  // Hiding cancels the pending geometry frame, but semantic reconciliation
  // still runs so hidden pages never drop asks or session changes.
  const b = setup();
  b.setHidden(false);
  assert.equal(b.rafs.size, 1);
  b.setHidden(true);
  assert.equal(b.rafs.size, 0, "hiding must cancel the pending geometry frame");
  assert.equal(b.getCollects(), 0);
  b.drainMicrotasks();
  assert.ok(b.getCollects() > 0, "hidden pages still reconcile semantic state");
  assert.equal(b.rafs.size, 0, "hidden semantic delivery queues no geometry");
  b.ctx.relay.dispose();

  // dispose() cancels the pending reveal.
  const c = setup();
  c.setHidden(false);
  c.ctx.relay.dispose();
  c.drainMicrotasks();
  assert.equal(c.getCollects(), 0, "dispose must cancel the pending reveal");
  assert.equal(c.rafs.size, 0, "dispose must cancel the pending geometry frame");
  assert.equal(c.timers.size, 0);
});

test("dashboard-conv-motion suppresses catch-up bursts during return settle window and resumes after", () => {
  const src = readAsset("dashboard-conv-motion.js");
  let now = 10000;
  let rafId = 1;
  const rafs = new Map();
  let rectReads = 0;

  const canvas = {
    width: 400,
    height: 300,
    style: {},
    hidden: false,
    getBoundingClientRect() {
      rectReads++;
      return { left: 0, top: 0, width: 400, height: 300 };
    },
    getContext: () => ({ clearRect() {}, save() {}, restore() {}, translate() {}, scale() {}, setTransform() {} }),
  };

  const convoEl = {
    querySelectorAll: () => [],
    querySelector: () => null,
    getBoundingClientRect() {
      rectReads++;
      return { left: 0, top: 0, width: 400, height: 300 };
    },
  };

  const doc = {
    hidden: false,
    documentElement: { getAttribute: () => null },
    getElementById: (id) => (id === "convo" ? convoEl : null),
    addEventListener() {},
    removeEventListener() {},
    querySelector: () => null,
  };

  const ctx = vm.createContext({
    doc,
    window: { addEventListener() {}, removeEventListener() {} },
    Map,
    Set,
    WeakMap,
    Math,
    Date,
    setTimeout: () => 1,
    clearTimeout() {},
    ResizeObserver: undefined,
  });

  // The engine bridge (WsConvMotionCore) loads before the adapter.
  vm.runInContext(readAsset("generated/conv-motion-classic.mjs") + "\n" + src, ctx);
  const engine = ctx.window.WsConvMotion.createEngine({
    doc,
    convo: convoEl,
    canvas,
    now: () => now,
    perfNow: () => now,
    hidden: false,
    enabled: true,
    returnSettleMs: 1500,
    requestAnimationFrame(fn) {
      const id = rafId++;
      rafs.set(id, fn);
      return id;
    },
    cancelAnimationFrame(id) {
      rafs.delete(id);
    },
  });

  const entry = key => ({
    getAttribute: k => k === "data-call" ? key : k === "data-sumi" ? "tool" : null,
    hasAttribute: () => false, matches: () => true, querySelectorAll: () => [],
  });
  // Initial seed while visible.
  engine.observe({ turn: "t1", phase: "tool", tool: "read_file", done: 1, failed: 0, exactTokens: 100, hasActivity: true });

  // Hide and re-reveal -> clears particles, opens settle window, still ensures rAF loop.
  engine.setHidden(true);
  now += 5000;
  engine.setHidden(false);
  assert.equal(rafs.size, 1, "ensureLoop still starts on reveal");

  const rectsBefore = rectReads;
  engine.syncEntries([entry("catch-up")], true);
  assert.deepEqual(Array.from(engine.getState().arrivals), [], "catch-up rows must not replay");
  // Re-entry catch-up deltas during 1500ms settle window must NOT pulse or synchronous geometry reads.
  engine.observe({ turn: "t1", phase: "tool", tool: "read_file", done: 3, failed: 0, exactTokens: 300, hasActivity: true });
  engine.observe({ turn: "t1", phase: "tool", tool: "edit_file", done: 6, failed: 1, exactTokens: 600, hasActivity: true });
  assert.equal(engine.getState().impacts, 0, "catch-up deltas must not pulse during settle");
  assert.equal(rectReads, rectsBefore, "catch-up tool switch must not force synchronous geometry reads");

  // Once returnSettleMs expires, fresh rows resume and geometry syncs geometry cleanly.
  now += 1600;
  engine.syncEntries([entry("live-after-settle")], true);
  assert.deepEqual(Array.from(engine.getState().arrivals), ["tool"], "fresh live rows resume after settle");
  engine.syncEntries([entry("catch-up")], true);
  assert.deepEqual(Array.from(engine.getState().arrivals), ["tool"], "seeded catch-up identity never replays");
  engine.observe({ turn: "t1", phase: "tool", tool: "run_command", done: 7, failed: 1, exactTokens: 700, hasActivity: true });
  assert.equal(engine.getState().impacts, 0, "per-call rows already animated this turn suppress the counter-only pulse");
  assert.ok(rectReads > rectsBefore, "post-settle tool change measures geometry normally");
});

test("dashboard-frames and dashboard-board snap unmounted/returning frames and gate boardFlash", () => {
  const framesSrc = readAsset("dashboard-frames.js");
  const boardSrc = readAsset("dashboard-board-staging.js");

  class Element {
    constructor(tag, attrs = {}) {
      this.tagName = tag.toUpperCase();
      this.attrs = { ...attrs };
      this.style = {};
      this.parentNode = null;
      this.children = [];
      this.isConnected = true;
      this.animateCalls = [];
      this.offsetReads = 0;
      this.classList = {
        set: new Set((attrs.class || "").split(/\s+/).filter(Boolean)),
        contains: (c) => this.classList.set.has(c),
        add: (c) => this.classList.set.add(c),
        remove: (c) => this.classList.set.delete(c),
      };
    }
    get attributes() {
      return Object.entries(this.attrs).map(([name, value]) => ({ name, value }));
    }
    hasAttribute(k) {
      return k in this.attrs;
    }
    getAttribute(k) {
      return k in this.attrs ? this.attrs[k] : null;
    }
    addEventListener() {}
    setAttribute(k, v) {
      this.attrs[k] = String(v);
    }
    get offsetWidth() {
      this.offsetReads++;
      return 120;
    }
    animate(kf, opts) {
      this.animateCalls.push({ kf, opts });
    }
  }

  let topicCards = [];
  const doc = {
    createElement: (tag) => new Element(tag),
  };

  const ctx = vm.createContext({
    Map,
    Set,
    Array,
    Math,
    parseFloat,
    doc,
    shHidden: false,
    shStaged: false,
    convoFrameSwap() {}, convoFrameHeights() {}, routerFrameHeights() {}, routerFrame: () => false,
    // Isolate height lifecycle from cap eviction; every mount is admitted.
    frameCapCanMount: () => true, frameCapMount() {},
    frameMeasureClock: 0, boardLandingMounted() {}, boardLandingMeasured() {}, boardLandingRetire() {},
    boardReturnTimer: 1,
    frameSizes: new Map(),
    frameSizeFrame: 0, window: {},
    requestAnimationFrame() {
      return 1;
    },
    clearTimeout() {},
    setTimeout: () => 1,
    boardKeep: () => ({ scroller: () => ({ wbScrollOwner: false }), h: { apply() {}, end() {} } }),
    postTheme() {},
    boardBoxes: () => [{}],
    q: () => topicCards,
    topicKey: (n) => n.getAttribute("data-topic"),
    boardExposed: () => true,
  });

  vm.runInContext(
    extractFunc(framesSrc, "frameUnband") +
      extractFunc(framesSrc, "mountFrame") +
      extractFunc(framesSrc, "applyFrameHeights") +
      extractFunc(boardSrc, "boardFlash"),
    ctx
  );

  // 1. mountFrame forwards p.wbUnmounted while keeping f.wbGrow intact.
  const parent = {
    replaceChild(n, old) {
      n.parentNode = parent;
      old.parentNode = null;
    },
  };
  const p = new Element("div", { "data-srcdoc": "<p>ok</p>" });
  p.parentNode = parent;
  p.wbUnmounted = true;
  p.wbGrow = true;
  const f = ctx.mountFrame(p);
  assert.equal(f.wbUnmounted, true);
  assert.equal(f.wbGrow, true);

  // 2. applyFrameHeights skips animate during wbUnmounted and clears flag.
  ctx.boardReturnTimer = 0;
  f.style.height = "0px";
  ctx.frameSizes.set(f, 320);
  ctx.applyFrameHeights();
  assert.equal(f.style.height, "320px");
  assert.equal(f.animateCalls.length, 0, "wbUnmounted frame must snap height without WAAPI animation");
  assert.equal(f.wbUnmounted, false);

  // 3. applyFrameHeights skips animate during boardReturnTimer even for regular wbGrow frame.
  const fRet = new Element("iframe");
  fRet.style.height = "100px";
  fRet.wbGrow = true;
  ctx.boardReturnTimer = 1;
  ctx.frameSizes.set(fRet, 260);
  ctx.applyFrameHeights();
  assert.equal(fRet.style.height, "260px");
  assert.equal(fRet.animateCalls.length, 0, "boardReturnTimer must suppress WAAPI height grow");

  // 4. Normal post-return wbGrow still animates.
  const fLive = new Element("iframe");
  fLive.style.height = "100px";
  fLive.wbGrow = true;
  ctx.boardReturnTimer = 0;
  ctx.frameSizes.set(fLive, 260);
  ctx.applyFrameHeights();
  assert.equal(fLive.animateCalls.length, 1, "live wbGrow frame outside return still animates");

  // 5. boardFlash is suppressed during boardReturnTimer, and batches reflows cleanly after.
  const t1 = new Element("section", { "data-topic": "a", class: "board-fresh" });
  const t2 = new Element("section", { "data-topic": "b", class: "board-fresh" });
  topicCards = [t1, t2];

  ctx.boardReturnTimer = 1;
  ctx.boardFlash(["a", "b"], false);
  assert.equal(t1.offsetReads + t2.offsetReads, 0, "boardFlash during return must not force reflow");

  ctx.boardReturnTimer = 0;
  ctx.boardFlash(["a", "b"], false);
  assert.equal(t1.offsetReads + t2.offsetReads, 1, "batched boardFlash performs one single offsetWidth flush");
  assert.equal(t1.classList.contains("board-fresh"), true);
  assert.equal(t2.classList.contains("board-fresh"), true);
});
