const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const ASSETS_DIR = path.join(__dirname, "assets");

function readAsset(name) {
  return fs.readFileSync(path.join(ASSETS_DIR, name), "utf8");
}

function plain(v) {
  return JSON.parse(JSON.stringify(v));
}

function makeAbortController() {
  const listeners = [];
  const signal = {
    aborted: false,
    addEventListener(type, fn) {
      if (type === "abort") listeners.push(fn);
    }
  };
  return {
    signal,
    abort() {
      if (signal.aborted) return;
      signal.aborted = true;
      for (const fn of [...listeners]) fn();
    }
  };
}

function loadBrainRuntime() {
  let scheduled = 0;
  let vrmActivity = 0;
  let wakes = 0;
  const triggered = [];
  const origFired = [];
  const smEvents = [];

  const doc = { hidden: false };
  const win = {
    WsShell: {
      companionContext(kind) {
        return {
          routeKind: kind,
          activity: "idle",
          inactive: false,
          openAsks: 0,
          runningSubagents: 0,
          pendingApprovals: 0,
          failures: 0,
          completions: 0,
          unreadCount: 0
        };
      },
      companionActions: {}
    },
    WsCompanion: {
      record: () => false,
      own: (o, k) => (o && Object.hasOwn(o, k) ? o[k] : undefined),
      triggerGesture(name) {
        triggered.push(name);
        return true;
      },
      wakeStage() {
        wakes++;
      }
    }
  };

  const sandbox = {
    window: win,
    document: doc,
    performance: { now: () => 5000 },
    CustomEvent: function CustomEvent(type, init) {
      this.type = type;
      this.detail = init?.detail;
    },
    setTimeout() { return 1; },
    clearTimeout() {}
  };
  const ctx = vm.createContext(sandbox);
  vm.runInContext(readAsset("dashboard-companion-reflex.js"), ctx);
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-stage-signals.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-state-machine-input.js"), ctx);
  ctx.window.WsCompanion.disabledNotificationCues = () => [];
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-state-machine.js"), ctx);

  const cancel = makeAbortController();
  const S = {
    doc,
    activeRid: "lead-sess-1",
    sessionInactive: false,
    characterHidden: false,
    vrmRailVisible: true,
    now: 2000,
    lastBusy: 0,
    nextIdle: 0,
    view: { pose: "stand" },
    posture: { activity: "idle" },
    guards: { routeKind: "session", pose: "stand", idleMs: 0 },
    marks: Object.create(null),
    railEvents: { inactive: () => false, posture: () => ({ activity: "idle", tone: "" }), pending: () => false, read: () => null },
    state: win.WsShell.companionContext("session"),
    cancel,
    pairs: {
      observe() { return false; },
      clear() {}
    },
    runner: null
  };

  const origRunner = { hooks: {}, cue() {},
    fire(kind, now, guards, signal) {
      origFired.push({ kind, now, signal });
    },
    reset() {},
    clear() {},
    inject() { return true; },
    tick() { return null; }
  };
  S.runner = origRunner;

  const translator = {
    note() {},
    reset() {},
    counters() {
      return { openAsks: 0, runningSubagents: 0, pendingApprovals: 0, failures: 0, completions: 0, unreadCount: 0 };
    },
    translate(kind, now) {
      if (kind === "session.idle") {
        return { kind: "lead:state_change", atMs: now, payload: { phase: "idle", inactive: false } };
      }
      return null;
    }
  };
  const lib = {
    URGENT_CLASSIC_KINDS: ["ask.open", "session.error"],
    urgentClassicKinds: () => [],
    createClassicTranslator: () => translator,
    translateUpdateClassic: () => null,
    shouldDropScriptIntent: () => false
  };
  const smHost = {
    state: () => ({ status: "active" }),
    contract: () => "legacy", isUpdateActive: () => false,
    queueEvent(event) {
      const smCtx = wrappedRunner.ctx();
      smEvents.push({
        event: JSON.parse(JSON.stringify(event)),
        ctx: JSON.parse(JSON.stringify(smCtx))
      });
      return { intent: null, fallback: false };
    }
  };

  const wrappedRunner = win.WsCompanion.stateMachine.wrapRunner(S, origRunner, {
    lib,
    host: smHost,
    catalog: { clips: [], expressions: [], gestures: [] }
  });

  const signals = win.WsCompanion.stageSignals.create(S, {
    isVrm: () => false,
    isModalDimActive: () => false,
    markVrmActivity: () => { vrmActivity++; },
    reportFocus: () => {},
    requestPack: () => {},
    schedule: () => { scheduled++; },
    abortVrmBreakout: () => {},
    invalidated: () => {},
    syncUnreadPop: () => {},
    syncPose: () => {}
  });
  win.WsCompanion.reflex.setSignalHandler(signal => signals.receiveSignal(signal));

  return {
    win,
    S,
    reflex: win.WsCompanion.reflex,
    signals,
    stateMachine: win.WsCompanion.stateMachine,
    wrappedRunner,
    cancel,
    origFired,
    smEvents,
    triggered,
    get scheduled() { return scheduled; },
    get vrmActivity() { return vrmActivity; },
    get wakes() { return wakes; },
    lib,
    smHost
  };
}

function makeFakeEl(tag, doc) {
  const el = {
    tagName: String(tag).toUpperCase(),
    className: "",
    id: "",
    textContent: "",
    hidden: false,
    disabled: false,
    src: "",
    value: "",
    dataset: {},
    attrs: {},
    children: [],
    style: {
      setProperty(k, v) { this[k] = v; },
      removeProperty(k) { delete this[k]; },
      getPropertyValue(k) { return this[k] || ""; }
    },
    classList: {
      set: new Set(),
      add(...xs) { for (const x of xs) this.set.add(x); },
      remove(...xs) { for (const x of xs) this.set.delete(x); },
      toggle(x, on) { if (on === undefined ? !this.set.has(x) : on) this.set.add(x); else this.set.delete(x); },
      contains(x) { return this.set.has(x); }
    },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); },
    getAttribute(k) { return Object.hasOwn(this.attrs, k) ? this.attrs[k] : null; },
    removeAttribute(k) { delete this.attrs[k]; },
    append(...items) { for (const x of items) if (x && typeof x === "object") { x.parentNode = this; this.children.push(x); } },
    appendChild(x) { this.append(x); return x; },
    prepend(...items) { for (const x of items.reverse()) if (x && typeof x === "object") { x.parentNode = this; this.children.unshift(x); } },
    replaceChildren(...items) { this.children = []; this.append(...items); },
    remove() { this.parentNode = null; },
    addEventListener(type, fn, opts) {
      (this._listeners ||= {})[type] ||= [];
      this._listeners[type].push(fn);
      opts?.signal?.addEventListener?.("abort", () => {
        this._listeners[type] = this._listeners[type].filter(f => f !== fn);
      });
    },
    removeEventListener() {},
    dispatchEvent() {},
    closest() { return null; },
    querySelector(sel) {
      const want = sel.startsWith(".") ? sel.slice(1) : sel.startsWith("#") ? sel.slice(1) : sel;
      for (const c of this.children) {
        if (c.id === want || c.className?.split(/\s+/).includes(want)) return c;
        const hit = c.querySelector?.(sel);
        if (hit) return hit;
      }
      return null;
    },
    querySelectorAll() { return []; },
    contains(other) { return other === this; },
    focus() {},
    getBoundingClientRect() { return { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }; },
    contentWindow: { postMessage() {} },
    contentDocument: null
  };
  return el;
}

function loadMessengerBridge({ fetchImpl } = {}) {
  const winListeners = {};
  const docListeners = {};
  const reported = [];
  let resets = 0;

  const doc = {
    hidden: false,
    visibilityState: "visible",
    documentElement: {
      dataset: { rid: "lead-sess-1" },
      style: { setProperty() {}, removeProperty() {} },
      classList: { contains: () => false },
      hasAttribute: () => false,
      getAttribute: () => null,
      setAttribute() {},
      removeAttribute() {}
    },
    body: null,
    createElement: tag => makeFakeEl(tag, doc),
    createElementNS: (_ns, tag) => makeFakeEl(tag, doc),
    createTextNode: s => ({ nodeType: 3, textContent: String(s) }),
    addEventListener(type, fn, opts) {
      (docListeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener?.("abort", () => {
        docListeners[type] = docListeners[type].filter(f => f !== fn);
      });
    },
    removeEventListener(type, fn) {
      docListeners[type] = (docListeners[type] || []).filter(f => f !== fn);
    },
    getElementById() { return null; },
    querySelectorAll() { return []; }
  };
  doc.body = makeFakeEl("body", doc);

  const fetchMock = fetchImpl || (async () => ({
    ok: true,
    status: 200,
    json: async () => ({ ready: true, replyId: "brain-1", phase: "idle", runningSubagents: 0, runningExecJobs: 0 })
  }));

  const win = {
    innerWidth: 1280,
    innerHeight: 800,
    location: { origin: "http://127.0.0.1:41234" },
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    addEventListener(type, fn, opts) {
      (winListeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener?.("abort", () => {
        winListeners[type] = winListeners[type].filter(f => f !== fn);
      });
    },
    removeEventListener(type, fn) {
      winListeners[type] = (winListeners[type] || []).filter(f => f !== fn);
    },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    fetch: fetchMock,
    WsShell: { companionActions: {} },
    WsCompanion: {
      stateMachine: {
        reportBrain(data) {
          reported.push(JSON.parse(JSON.stringify(data)));
          return true;
        },
        resetBrain() {
          resets++;
          reported.push({ phase: "idle", runningSubagents: 0, runningExecJobs: 0, _reset: true });
          return true;
        }
      }
    }
  };
  win.document = doc;

  const sandbox = {
    window: win,
    document: doc,
    URL,
    URLSearchParams,
    AbortController,
    wsT: k => k,
    console,
    fetch: fetchMock,
    CustomEvent: function CustomEvent(t, i) { this.type = t; this.detail = i?.detail; },
    setTimeout,
    clearTimeout,
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {}
  };
  sandbox.globalThis = sandbox;
  const ctx = vm.createContext(sandbox);
  vm.runInContext(readAsset("dashboard-companion-messenger-md.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-messenger-resize.js"), ctx);
  require("./testdata/appearance-bootstrap.cjs")(win);
  vm.runInContext(readAsset("dashboard-companion-messenger-control.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-messenger.js"), ctx);

  const M = win.WsCompanionMessenger;
  const ctrl = win.WsCompanionMessengerControl;
  return {
    win,
    doc,
    M,
    ctrl,
    reported,
    get resets() { return resets; },
    dispatchWindowMessage(ev) {
      for (const fn of [...(winListeners.message || [])]) fn(ev);
    },
    makeFakeEl: tag => makeFakeEl(tag, doc)
  };
}

test("initial rail SSE mid-wait snapshot hydrates ctx.brain and emits brain:phase without opening Messenger or touching ctx.lead", () => {
  const h = loadBrainRuntime();
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "idle", runningSubagents: 0, runningExecJobs: 0 });

  // Mid-wait initial SSE snapshot arrives over rail SSE before Messenger ever opens.
  const accepted = h.reflex.onBrainState({
    epoch: "e1",
    seq: 1,
    kind: "brain_phase",
    replyId: "brain-secret-rid",
    ownWorking: false,
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1,
    mood: "focused"
  });

  assert.equal(accepted, true);
  assert.equal(h.vrmActivity, 1);
  assert.equal(h.scheduled, 1);
  assert.equal(h.origFired.length, 0, "classic runner must not receive synthetic brain.state/brain:phase");
  assert.equal(h.smEvents.length, 1);

  const { event, ctx } = h.smEvents[0];
  assert.equal(event.kind, "brain:phase");
  assert.equal(typeof event.atMs, "number");
  assert.deepEqual(event.payload, {
    prev: "idle",
    next: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });
  assert.deepEqual(Object.keys(event.payload).sort(), ["next", "prev", "runningExecJobs", "runningSubagents"]);

  assert.deepEqual(ctx.brain, {
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });
  assert.deepEqual(Object.keys(ctx.brain).sort(), ["phase", "runningExecJobs", "runningSubagents"]);
  assert.deepEqual(ctx.lead, {
    sessionId: "lead-sess-1",
    phase: "idle",
    openAsks: 0,
    runningSubagents: 0,
    inactive: false
  });
});

test("pre-SM initial SSE hydration survives initial boot signals.reset(rid, false) and hydrates late-attaching SM", () => {
  const win = {
    WsShell: {
      companionContext(kind) {
        return { routeKind: kind, activity: "idle", inactive: false, openAsks: 0, runningSubagents: 0, pendingApprovals: 0, failures: 0, completions: 0, unreadCount: 0 };
      },
      companionActions: {}
    },
    WsCompanion: {
      record: () => false,
      own: (o, k) => (o && Object.hasOwn(o, k) ? o[k] : undefined),
      triggerGesture() { return true; },
      wakeStage() {}
    }
  };
  const doc = { hidden: false };
  const ctx = vm.createContext({
    window: win,
    document: doc,
    performance: { now: () => 100 },
    CustomEvent: function CustomEvent(t, i) { this.type = t; this.detail = i?.detail; },
    setTimeout() { return 1; },
    clearTimeout() {}
  });
  vm.runInContext(readAsset("dashboard-companion-reflex.js"), ctx);
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-stage-signals.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-state-machine-input.js"), ctx);
  ctx.window.WsCompanion.disabledNotificationCues = () => [];
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-state-machine.js"), ctx);

  const classicRunner = { hooks: {}, fire() {}, reset() {}, clear() {}, inject() { return true; } };
  const S = {
    doc,
    activeRid: "",
    sessionInactive: false,
    characterHidden: false,
    vrmRailVisible: true,
    now: 100,
    lastBusy: 0,
    nextIdle: 0,
    view: { pose: "stand" },
    posture: { activity: "idle" },
    guards: {},
    marks: Object.create(null),
    railEvents: { inactive: () => false, posture: () => ({ activity: "idle", tone: "" }), pending: () => false, read: () => null },
    state: win.WsShell.companionContext("session"),
    pairs: { observe() { return false; }, clear() {} },
    runner: classicRunner
  };
  const signals = win.WsCompanion.stageSignals.create(S, {
    isVrm: () => false,
    isModalDimActive: () => false,
    markVrmActivity() {},
    reportFocus() {},
    requestPack() {},
    schedule() {},
    abortVrmBreakout() {},
    invalidated() {},
    syncUnreadPop() {}
  });
  win.WsCompanion.reflex.setSignalHandler(sig => signals.receiveSignal(sig));

  // SSE arrives mid-wait before SM finishes loading.
  win.WsCompanion.reflex.onBrainState({
    epoch: "e1",
    seq: 1,
    kind: "brain_phase",
    phase: "bg_job",
    runningSubagents: 0,
    runningExecJobs: 3
  });

  // Initial session boot reset(id, false) must preserve hydrated Brain activity.
  signals.reset("lead-sess-1", false);
  assert.deepEqual(plain(S.brain), { phase: "bg_job", runningSubagents: 0, runningExecJobs: 3 });

  // Late SM attachment sees the hydrated Brain state immediately on first event ctx.
  const seen = [];
  const wrapped = win.WsCompanion.stateMachine.wrapRunner(S, classicRunner, {
    lib: {
      URGENT_CLASSIC_KINDS: ["ask.open", "session.error"],
      urgentClassicKinds: () => [],
      createClassicTranslator: () => ({
        note() {},
        reset() {},
        counters: () => ({ openAsks: 0, runningSubagents: 0, pendingApprovals: 0, failures: 0, completions: 0, unreadCount: 0 }),
        translate(k, now) { return { kind: "lead:state_change", atMs: now, payload: { phase: "idle", inactive: false } }; }
      }),
      translateUpdateClassic: () => null,
    shouldDropScriptIntent: () => false
    },
    host: {
      state: () => ({ status: "active" }),
    contract: () => "legacy", isUpdateActive: () => false,
      queueEvent(ev) { seen.push(plain({ ev, smCtx: wrapped.ctx() })); }
    },
    catalog: { clips: [], expressions: [], gestures: [] }
  });
  classicRunner.fire("session.idle", 200, {});
  assert.deepEqual(seen[0].smCtx.brain, { phase: "bg_job", runningSubagents: 0, runningExecJobs: 3 });
});

test("brain:phase deduplicates count-only updates, enforces epoch/seq ordering, and sanitizes invalid values", () => {
  const h = loadBrainRuntime();

  // Transition idle -> working (subagents=0, execJobs=0) -> emits edge #1.
  h.reflex.onBrainState({ epoch: "e1", seq: 1, kind: "brain_phase", phase: "working", runningSubagents: 0, runningExecJobs: 0 });
  assert.equal(h.smEvents.length, 1);

  // Count-only change while staying in working -> ctx.brain updates, NO brain:phase edge.
  h.reflex.onBrainState({ epoch: "e1", seq: 2, kind: "brain_phase", phase: "working", runningSubagents: 2, runningExecJobs: 1 });
  assert.equal(h.smEvents.length, 1);
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "working", runningSubagents: 2, runningExecJobs: 1 });

  // Transition working -> waiting_subagent -> emits edge #2.
  h.reflex.onBrainState({ epoch: "e1", seq: 3, kind: "brain_phase", phase: "waiting_subagent", runningSubagents: 2, runningExecJobs: 1 });
  assert.equal(h.smEvents.length, 2);
  assert.deepEqual(h.smEvents[1].event.payload, {
    prev: "working",
    next: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });

  // Same phase with count change (2 -> 4) -> NO duplicate edge.
  h.reflex.onBrainState({ epoch: "e1", seq: 4, kind: "brain_phase", phase: "waiting_subagent", runningSubagents: 4, runningExecJobs: 0 });
  assert.equal(h.smEvents.length, 2);

  // Stale/duplicate seq in same epoch is rejected cleanly.
  assert.equal(h.reflex.onBrainState({ epoch: "e1", seq: 4, kind: "brain_phase", phase: "idle", runningSubagents: 0, runningExecJobs: 0 }), false);
  assert.equal(h.reflex.onBrainState({ epoch: "e1", seq: 2, kind: "brain_phase", phase: "idle", runningSubagents: 0, runningExecJobs: 0 }), false);
  assert.equal(h.stateMachine.brain().phase, "waiting_subagent");

  // New epoch accepts seq=1 and clamps over-max/negative/invalid values safely.
  assert.equal(
    h.reflex.onBrainState({ epoch: "e2", seq: 1, kind: "brain_phase", phase: "bg_job", runningSubagents: -5, runningExecJobs: 999999 }),
    true
  );
  assert.equal(h.smEvents.length, 3);
  assert.deepEqual(h.smEvents[2].ctx.brain, { phase: "bg_job", runningSubagents: 0, runningExecJobs: 9999 });

  // Invalid phase normalizes safely to idle and emits transition.
  assert.equal(
    h.reflex.onBrainState({ epoch: "e2", seq: 2, kind: "brain_phase", phase: "hacked_phase", runningSubagents: NaN, runningExecJobs: Infinity }),
    true
  );
  assert.equal(h.smEvents.length, 4);
  assert.deepEqual(h.smEvents[3].event.payload, { prev: "bg_job", next: "idle", runningSubagents: 0, runningExecJobs: 0 });

  // Repeated idle emits no duplicate edge.
  assert.equal(h.reflex.onBrainState({ epoch: "e2", seq: 3, kind: "brain_phase", phase: "idle", runningSubagents: 0, runningExecJobs: 0 }), true);
  assert.equal(h.smEvents.length, 4);

  // External runner.fire("brain:phase", ...) deduplicates next against liveBrain.phase alone
  // even when payload.prev is stale.
  h.reflex.onBrainState({ epoch: "e2", seq: 4, kind: "brain_phase", phase: "working", runningSubagents: 1, runningExecJobs: 0 });
  assert.equal(h.smEvents.length, 5);
  h.S.runner.fire("brain:phase", 4000, h.S.guards, {
    payload: { prev: "idle", next: "working", runningSubagents: 4, runningExecJobs: 2 }
  });
  assert.equal(h.smEvents.length, 5, "stale prev must not emit duplicate brain:phase edge");
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "working", runningSubagents: 4, runningExecJobs: 2 });
});

test("attach() preserves pre-attach hydrated liveBrain across internal cleanup and passes it to host.load ctx", async () => {
  const hostLoads = [];
  const doc = { hidden: false };
  const win = {
    WsShell: {
      companionContext(kind) {
        return { routeKind: kind, activity: "idle", inactive: false, openAsks: 0, runningSubagents: 0, pendingApprovals: 0, failures: 0, completions: 0, unreadCount: 0 };
      },
      companionActions: {}
    },
    WsCompanion: {
      record: () => false,
      own: (o, k) => (o && Object.hasOwn(o, k) ? o[k] : undefined),
      triggerGesture() { return true; },
      wakeStage() {}
    }
  };
  const cancel = makeAbortController();
  const smEvents = [];
  const { createLiveMemory } = await import(pathToFileURL(path.join(__dirname, "../../frontend/src/lib/companion-state-machine/live-memory.ts")).href);
  const libMock = {
    createLiveMemory,
    URGENT_CLASSIC_KINDS: ["ask.open", "session.error"],
    urgentClassicKinds: () => [],
    mergeScenarioTable: (base, extra) => ({ ...base, ...(extra || {}) }),
    scriptCatalog: () => ({ clips: [], expressions: [], gestures: [] }),
    createClassicTranslator: () => ({
      note() {},
      reset() {},
      counters: () => ({ openAsks: 0, runningSubagents: 0, pendingApprovals: 0, failures: 0, completions: 0, unreadCount: 0 }),
      translate(k, now) { return { kind: "lead:state_change", atMs: now, payload: { phase: "idle", inactive: false } }; }
    }),
    translateUpdateClassic: () => null,
    shouldDropScriptIntent: () => false,
    createLiveSignals: () => ({ report() {}, context: () => ({}) }),
    bindLiveProducers: () => () => {},
    createSandboxHost: () => ({
      setPaused() {}, onMixerState: () => () => {}, onSwapLaptop: () => () => {},
      onDiagnostic() {},
      startUpdateTicker() { return () => {}; },
      queueEvent(ev) { smEvents.push(plain({ ev })); },
      async load(arg) { hostLoads.push(plain(arg)); return { status: "active" }; },
      state: () => ({ status: "active" }),
    contract: () => "update", isUpdateActive: () => true,
      async onEvent(ev, smCtx) { smEvents.push(plain({ ev, smCtx })); return { intent: null, fallback: false }; },
      dispose() {}
    })
  };
  const sandbox = {
    window: win,
    document: doc,
    console,
    performance: { now: () => 500 },
    fetch: async url => String(url).includes("/state-machine/memory")
      ? { ok: false, status: 404, headers: { get: () => null }, text: async () => "" }
      : { ok: true, status: 200, headers: { get: () => "rev-1" }, text: async () => "export function onEvent() {}" },
    CustomEvent: function CustomEvent(t, i) { this.type = t; this.detail = i?.detail; },
    setTimeout() { return 1; },
    clearTimeout() {}
  };
  const ctx = vm.createContext(sandbox);
  const importModuleDynamically = async () => libMock;
  vm.runInContext(readAsset("dashboard-companion-reflex.js"), ctx);
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-stage-signals.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-state-machine-input.js"), ctx);
  ctx.window.WsCompanion.disabledNotificationCues = () => [];
  const smScript = new vm.Script(readAssetSource("wsdashboard", "dashboard-companion-state-machine.js"), { importModuleDynamically });
  smScript.runInContext(ctx);

  const origRunner = { hooks: {}, cue() {}, fire() {}, reset() {}, clear() {}, tick() { return null; } };
  const S = {
    doc,
    activeRid: "lead-sess-1",
    now: 500,
    lastBusy: 0,
    nextIdle: 0,
    view: { pose: "stand" },
    posture: { activity: "idle" },
    guards: {},
    marks: Object.create(null),
    railEvents: { inactive: () => false, posture: () => ({ activity: "idle", tone: "" }), pending: () => false, read: () => null },
    state: win.WsShell.companionContext("session"),
    pairs: { observe() { return false; }, clear() {} },
    cancel,
    runner: origRunner
  };
  const signals = win.WsCompanion.stageSignals.create(S, {
    isVrm: () => false,
    isModalDimActive: () => false,
    markVrmActivity() {},
    reportFocus() {},
    requestPack() {},
    schedule() {},
    abortVrmBreakout() {},
    invalidated() {},
    syncUnreadPop() {},
    syncPose() {}
  });
  win.WsCompanion.reflex.setSignalHandler(sig => signals.receiveSignal(sig));

  // Pre-attach hydration arrives before stateMachine.attach(S, pack) runs.
  win.WsCompanion.reflex.onBrainState({
    epoch: "e1",
    seq: 1,
    kind: "brain_phase",
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });

  const pack = { id: "mika", rev: "rev-1", stateMachine: { missing: false, bytes: 128 }, manifest: {} };
  S.model = pack;
  win.WsCompanion.stateMachine.attach(S, pack);

  // attach() calls detachInternal(true) — pre-attach liveBrain & S.brain must survive!
  assert.deepEqual(plain(win.WsCompanion.stateMachine.brain()), {
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });
  assert.deepEqual(plain(S.brain), {
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });

  // Switching/attaching another pack also preserves hydrated liveBrain across attach cleanup.
  win.WsCompanion.stateMachine.attach(S, { id: "other-pack" });
  assert.deepEqual(plain(win.WsCompanion.stateMachine.brain()), {
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });

  // Subsequent wrapRunner attachment sees the preserved hydrated Brain state in ctx.
  win.WsCompanion.stateMachine.attach(S, pack);
  const finalWrap = win.WsCompanion.stateMachine.wrapRunner(S, origRunner, {
    lib: libMock,
    host: libMock.createSandboxHost(),
    catalog: { clips: [], expressions: [], gestures: [] }
  });
  origRunner.fire("session.idle", 600, {});
  assert.equal(smEvents.length, 1);
  assert.deepEqual(plain(finalWrap.ctx().brain), {
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });

  // Cancel abort (stage dispose) still resets Brain cleanly to idle.
  cancel.abort();
  assert.deepEqual(plain(win.WsCompanion.stateMachine.brain()), { phase: "idle", runningSubagents: 0, runningExecJobs: 0 });
  assert.deepEqual(plain(S.brain), { phase: "idle", runningSubagents: 0, runningExecJobs: 0 });
});

test("workspace session switch preserves singleton Brain while SM detach and reflex.reset clear Brain activity to idle", () => {
  const h = loadBrainRuntime();

  h.reflex.onBrainState({ epoch: "e1", seq: 1, kind: "brain_phase", phase: "working", runningSubagents: 1, runningExecJobs: 2 });
  assert.equal(h.smEvents.length, 1);

  // Switching workspace session in main pane does NOT reset singleton Brain or emit spurious edge.
  h.signals.reset("lead-sess-2", true);
  assert.equal(h.smEvents.length, 1, "workspace navigation must not clear singleton Brain");
  assert.deepEqual(plain(h.S.brain), { phase: "working", runningSubagents: 1, runningExecJobs: 2 });
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "working", runningSubagents: 1, runningExecJobs: 2 });

  // Reflex reset clears both seq guard and Brain state.
  h.reflex.reset();
  assert.equal(h.smEvents.length, 2);
  assert.deepEqual(h.smEvents[1].event.payload, { prev: "working", next: "idle", runningSubagents: 0, runningExecJobs: 0 });

  // Sequence restarts from 1 after reflex.reset().
  assert.equal(h.reflex.onBrainState({ epoch: "e1", seq: 1, kind: "brain_phase", phase: "bg_job", runningSubagents: 0, runningExecJobs: 3 }), true);
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "bg_job", runningSubagents: 0, runningExecJobs: 3 });

  // SM detach() clears active Brain cleanly.
  h.stateMachine.detach();
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "idle", runningSubagents: 0, runningExecJobs: 0 });
  assert.deepEqual(plain(h.S.brain), { phase: "idle", runningSubagents: 0, runningExecJobs: 0 });
});

test("dashboard-lifecycle installs listener before stream connects, caches pre-mount companion-brain-state, and replays at stage mount", () => {
  const docListeners = {};
  const installOrder = [];
  const doc = {
    hidden: false,
    visibilityState: "visible",
    readyState: "complete",
    documentElement: {
      dataset: { rid: "" },
      hasAttribute: k => k === "data-shell",
      getAttribute: k => (k === "data-shell" ? "1" : ""),
      setAttribute() {},
      removeAttribute() {}
    },
    head: makeFakeEl("head"),
    body: makeFakeEl("body"),
    getElementById: () => null,
    querySelector: () => null,
    querySelectorAll: () => [],
    createElement: tag => makeFakeEl(tag),
    addEventListener(type, fn) {
      if (type === "ws-companion-brain-state") installOrder.push("listener");
      (docListeners[type] ||= []).push(fn);
    },
    removeEventListener(type, fn) { docListeners[type] = (docListeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(ev) {
      for (const fn of [...(docListeners[ev.type] || [])]) fn(ev);
      return true;
    }
  };

  let wsInstance = null;
  class FakeWebSocket {
    constructor() { installOrder.push("websocket"); this.readyState = 1; wsInstance = this; }
    send() {}
    close() {}
  }
  FakeWebSocket.OPEN = 1;

  let shCompanion = null;
  let shCompanionKind = "";
  const stageSignals = [];
  const win = {
    location: { protocol: "http:", host: "127.0.0.1:41234", origin: "http://127.0.0.1:41234", pathname: "/", search: "", hash: "" },
    history: { state: null, replaceState() {}, pushState() {} },
    wsCompanionConfig: { level: "off", enabled: false },
    WebSocket: FakeWebSocket,
    WsShell: {},
    WsCompanion: {
      triggerGesture() { return true; },
      wakeStage() {},
      focus: { token() {}, config() {} }
    },
    addEventListener() {},
    removeEventListener() {},
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    setInterval: () => 1,
    clearInterval() {}
  };

  const sandbox = {
    window: win,
    document: doc,
    doc,
    root: doc.documentElement,
    location: win.location,
    history: win.history,
    shell: true,
    framed: false,
    rid: "",
    base: "",
    worktree: "",
    booted: false,
    assetsSkewed: false,
    swapBoot: false,
    cardBoard: false,
    mode: "live",
    modeHash: "",
    liveMode: true,
    withoutBoard: false,
    boardLatest: null,
    hiddenRegions: {},
    mainStream: null,
    mainRetry: null,
    WsRail: null,
    held: () => "",
    connected() {},
    trackerLost() {},
    shOn: null,
    shWant: null,
    current: () => true,
    shHost: () => null,
    shApplyConfig() {},
    shOpenSettings() {},
    onSessionReset() {},
    WebSocket: FakeWebSocket,
    URL,
    URLSearchParams,
    console,
    performance: { now: () => 100 },
    CustomEvent: function CustomEvent(t, i) { this.type = t; this.detail = i?.detail; },
    setTimeout() { return 1; },
    clearTimeout() {},
    setInterval() { return 1; },
    clearInterval() {},
    swapStep() {},
    bootConvo() {},
    shShellInit() {},
    shFrameInit() {},
    shCompanionConfigure(cfg) {
      if (cfg?.level !== "avatar") { shCompanion = null; shCompanionKind = ""; return; }
      shCompanionKind = "avatar";
      if (!shCompanion) {
        shCompanion = {
          phoneState() {},
          brainUnread() {},
          setMood() {},
          command() {},
          receiveSignal(sig) {
            stageSignals.push(plain(sig));
            if (sig?.kind === "brain.state") {
              win.WsCompanion.stateMachine.reportBrain(sig.brain);
              sig.handled = true;
            }
          }
        };
      }
    },
    shCompanionStop() { shCompanion = null; shCompanionKind = ""; },
    shCompanionHostStop() {},
    persistForWindowClose: () => true,
    frontendDumpMenuMount() {},
    traceMenuMount() {},
    syncSpinnerPhases() {},
    compact: false,
    shHidden: false,
    flushRegionApplies() {},
    stopMainStream() {},
    sseOn: false,
    mainPaused: false,
    mainEpoch: "",
    mainProbe: null,
    pageHidden: () => false,
    fetch: () => Promise.resolve({ ok: true, json: async () => ({}) }),
    fmtTimes() {},
    mermaid() {},
    math() {},
    pinConvo() {},
    restoreSessionView() {},
    nearTop() {},
    syncBadge() {},
    initAssetDriftGuard() {}
  };
  Object.defineProperty(sandbox, "shCompanion", {
    get() { return shCompanion; },
    set(v) { shCompanion = v; }
  });
  Object.defineProperty(sandbox, "shCompanionKind", {
    get() { return shCompanionKind; }
  });
  Object.defineProperty(win, "shCompanion", {
    get() { return shCompanion; },
    set(v) { shCompanion = v; }
  });

  const ctx = vm.createContext(sandbox);
  vm.runInContext(readAsset("dashboard-companion-reflex.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-state-machine-input.js"), ctx);
  ctx.window.WsCompanion.disabledNotificationCues = () => [];
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-state-machine.js"), ctx);
  // dashboard-stream.js + dashboard-lifecycle.js live inside one IIFE in dashboard.js.
  vm.runInContext("(function () {\n" + readAsset("dashboard-stream-input.js") + "\n" + readAssetSource("wsdashboard", "dashboard-stream.js") + "\n" + readAsset("dashboard-lifecycle.js"), ctx);

  assert.ok(wsInstance && typeof wsInstance.onmessage === "function", "shell WebSocket must attach onmessage");
  assert.deepEqual(installOrder, ["listener", "websocket"], "lifecycle must register ws-companion-brain-state listener before stream connects");

  // 1) Initial rail stream frame arrives BEFORE stage mounts -> cached by dashboard-lifecycle on window.wsCompanionBrainState.
  wsInstance.onmessage({
    data: JSON.stringify({
      event: "companion-brain-state",
      data: {
        epoch: "e1",
        seq: 1,
        kind: "brain_phase",
        replyId: "brain-1",
        phase: "waiting_subagent",
        runningSubagents: 2,
        runningExecJobs: 1
      }
    })
  });
  assert.equal(win.wsCompanionBrainState.phase, "waiting_subagent");
  assert.deepEqual(plain(win.WsCompanion.stateMachine.brain()), { phase: "idle", runningSubagents: 0, runningExecJobs: 0 });
  assert.equal(stageSignals.length, 0);

  // 2) Stage mounts later via ws-companion-config -> lifecycle replays cached wsCompanionBrainState.
  doc.dispatchEvent(new sandbox.CustomEvent("ws-companion-config", { detail: { level: "avatar", enabled: true } }));
  assert.equal(stageSignals.length, 1);
  assert.deepEqual(plain(win.WsCompanion.stateMachine.brain()), {
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });

  // Subsequent unrelated config refresh with same mounted stage must NOT replay identically.
  doc.dispatchEvent(new sandbox.CustomEvent("ws-companion-config", { detail: { level: "avatar", enabled: true } }));
  assert.equal(stageSignals.length, 1);

  // Mode toggle avatar -> messenger -> avatar (disposal resets liveBrain to idle,
  // no new SSE arrives): new stage mount calls resetSeq() and replays cached Brain state.
  doc.dispatchEvent(new sandbox.CustomEvent("ws-companion-config", { detail: { level: "messenger", enabled: true } }));
  win.WsCompanion.stateMachine.resetBrain();
  assert.deepEqual(plain(win.WsCompanion.stateMachine.brain()), { phase: "idle", runningSubagents: 0, runningExecJobs: 0 });
  doc.dispatchEvent(new sandbox.CustomEvent("ws-companion-config", { detail: { level: "avatar", enabled: true } }));
  assert.equal(stageSignals.length, 2);
  assert.deepEqual(plain(win.WsCompanion.stateMachine.brain()), {
    phase: "waiting_subagent",
    runningSubagents: 2,
    runningExecJobs: 1
  });
});

test("Messenger bridge hydrates /api/companion/brain, resets on close/dispose/handoff/absence, and preserves same-origin security", async () => {
  let nextResponse = async () => ({
    ok: true,
    status: 200,
    json: async () => ({ ready: true, replyId: "brain-1", ownWorking: true, phase: "working", runningSubagents: 1, runningExecJobs: 2 })
  });
  const m = loadMessengerBridge({ fetchImpl: (...args) => nextResponse(...args) });
  const container = m.makeFakeEl("div");
  m.doc.body.append(container);

  // Mount and open Messenger to trigger initial /api/companion/brain hydration.
  m.M.mount(container);
  m.M.open();
  await new Promise(res => setTimeout(res, 10));
  assert.deepEqual(m.reported.at(-1), {
    ready: true,
    replyId: "brain-1",
    ownWorking: true,
    phase: "working",
    runningSubagents: 1,
    runningExecJobs: 2
  });

  // Cross-origin and wrong-source postMessage payloads are ignored cleanly.
  const SRef = { compact: false };
  m.dispatchWindowMessage({ origin: "https://evil.example", source: container, data: { type: "wsCompanionCompact", open: true } });
  m.dispatchWindowMessage({ origin: "http://127.0.0.1:41234", source: { fake: true }, data: { type: "wsCompanionCompact", open: true } });
  assert.equal(SRef.compact, false);

  // Handoff SSE updates phase when fields are present, and resets on empty replyId (close).
  m.M.onBrainChanged({ replyId: "brain-2", phase: "bg_job", runningSubagents: 0, runningExecJobs: 3 });
  assert.deepEqual(m.reported.at(-1), { replyId: "brain-2", phase: "bg_job", runningSubagents: 0, runningExecJobs: 3 });
  const resetsAfterBg = m.resets;
  m.M.onBrainChanged({ replyId: "" });
  assert.equal(m.resets, resetsAfterBg + 1);

  // Absence (503 unready, 403 denied, fetch rejection) resets active Brain.
  nextResponse = async () => ({ ok: false, status: 503, json: async () => ({ ready: false, error: "off" }) });
  m.M.open();
  await new Promise(res => setTimeout(res, 10));
  assert.equal(m.resets, resetsAfterBg + 2);

  nextResponse = async () => ({ ok: false, status: 403, json: async () => ({}) });
  m.M.open();
  await new Promise(res => setTimeout(res, 10));
  assert.equal(m.resets, resetsAfterBg + 3);

  nextResponse = async () => { throw new Error("network down"); };
  m.M.open();
  await new Promise(res => setTimeout(res, 10));
  assert.equal(m.resets, resetsAfterBg + 4);

  // Messenger dispose() resets Brain state cleanly.
  m.M.dispose();
  assert.equal(m.resets, resetsAfterBg + 5);
});

test("main-composer visible-editor focusout clears typing even when hidden textarea was composingTarget", () => {
  const docListeners = {};
  const winListeners = {};
  const posts = [];
  const doc = {
    hidden: false,
    visibilityState: "visible",
    activeElement: null,
    hasFocus: () => true,
    addEventListener(t, fn, o) { (docListeners[t] ||= []).push(fn); o?.signal?.addEventListener?.("abort", () => { docListeners[t] = docListeners[t].filter(f => f !== fn); }); },
    removeEventListener() {},
    querySelector: () => null
  };
  const win = {
    document: doc,
    WsCompanion: {},
    WsShell: {},
    navigator: { userAgent: "Mozilla/5.0" },
    addEventListener(t, fn, o) { (winListeners[t] ||= []).push(fn); o?.signal?.addEventListener?.("abort", () => { winListeners[t] = winListeners[t].filter(f => f !== fn); }); },
    removeEventListener() {},
    location: { origin: "http://127.0.0.1:41234" }
  };
  let nextTid = 1;
  const timers = new Map();
  let nowMs = 1000;
  const sandbox = {
    window: win,
    document: doc,
    doc,
    compact: true,
    rid: "lead-1",
    pageHidden: () => false,
    shPost: (_kind, body) => { posts.push(JSON.parse(JSON.stringify(body))); },
    performance: { now: () => nowMs },
    navigator: win.navigator,
    AbortController,
    CustomEvent: function CustomEvent(t, i) { this.type = t; this.detail = i?.detail; },
    setTimeout(fn, ms) { const id = nextTid++; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    queueMicrotask
  };
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-relay.js"), vm.createContext(sandbox));
  const flushDebounce = () => {
    nowMs += 300;
    for (const [id, entry] of [...timers.entries()]) {
      if (entry.ms <= 350) {
        timers.delete(id);
        entry.fn();
      }
    }
  };
  const hiddenTextarea = {
    tagName: "TEXTAREA",
    value: "draft",
    matches: sel => sel.includes("#composer textarea"),
    closest: sel => (sel.includes("#composer") ? {} : null)
  };
  const visibleEditor = {
    tagName: "DIV",
    value: "draft",
    isContentEditable: true,
    matches: () => false,
    closest: sel => (sel.includes("#composer") ? {} : null)
  };
  const sidebarOther = { tagName: "BUTTON", matches: () => false, closest: () => null };

  for (const fn of docListeners.input || []) fn({ target: hiddenTextarea, data: "a" });
  flushDebounce();
  assert.equal(posts.at(-1).input.typing.active, true);

  for (const fn of docListeners.focusout || []) fn({ target: visibleEditor, relatedTarget: sidebarOther });
  flushDebounce();
  assert.equal(posts.at(-1).input.typing.active, false);
});
