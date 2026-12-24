const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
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

function makeFakeEl(tag, doc) {
  return {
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
    replaceChildren(...items) { this.children = []; this.append(...items); },
    remove() { this.parentNode = null; },
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
    closest() { return null; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    contains(other) { return other === this; },
    focus() {},
    getBoundingClientRect() { return { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }; },
    contentWindow: { postMessage() {} },
    contentDocument: null
  };
}

function loadIntegratedRuntime({ fetchImpl } = {}) {
  const smEvents = [];
  const triggered = [];
  const otherSignals = [];
  const doc = {
    hidden: false,
    visibilityState: "visible",
    documentElement: {
      dataset: { rid: "lead-1" },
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
    addEventListener() {},
    removeEventListener() {},
    getElementById: () => null,
    querySelectorAll: () => []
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
    addEventListener() {},
    removeEventListener() {},
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    fetch: fetchMock,
    WsShell: {
      companionContext(kind) {
        return { routeKind: kind, activity: "idle", inactive: false, openAsks: 0, runningSubagents: 0, pendingApprovals: 0, failures: 0, completions: 0, unreadCount: 0 };
      },
      companionActions: {}
    },
    WsCompanion: {
      record: () => false,
      own: (o, k) => (o && Object.hasOwn(o, k) ? o[k] : undefined),
      triggerGesture(name) { triggered.push(name); return true; },
      wakeStage() {}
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
    performance: { now: () => 5000 },
    CustomEvent: function CustomEvent(t, i) { this.type = t; this.detail = i?.detail; },
    setTimeout: () => 1,
    clearTimeout() {},
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {}
  };
  sandbox.globalThis = sandbox;
  const ctx = vm.createContext(sandbox);
  vm.runInContext(readAsset("dashboard-companion-state-machine-input.js"), ctx);
  ctx.window.WsCompanion.disabledNotificationCues = () => [];
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-state-machine.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-reflex.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-messenger-md.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-messenger-resize.js"), ctx);
  require("./testdata/appearance-bootstrap.cjs")(win);
  vm.runInContext(readAsset("dashboard-companion-messenger-control.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-messenger.js"), ctx);
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-stage-signals.js"), ctx);

  const cancel = makeAbortController();
  const S = {
    doc,
    activeRid: "lead-1",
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
    pairs: { observe() { return false; }, clear() {} },
    runner: null
  };
  const origRunner = { hooks: {}, cue() {}, fire() {}, reset() {}, clear() {}, tick() { return null; } };
  S.runner = origRunner;
  const lib = {
    URGENT_CLASSIC_KINDS: ["ask.open", "session.error"],
    urgentClassicKinds: () => [],
    createClassicTranslator: () => ({
      note() {},
      reset() {},
      counters: () => ({ openAsks: 0, runningSubagents: 0, pendingApprovals: 0, failures: 0, completions: 0, unreadCount: 0 }),
      translate: () => null
    }),
    translateUpdateClassic: () => null,
    shouldDropScriptIntent: () => false
  };
  const host = {
    state: () => ({ status: "active" }),
    contract: () => "legacy", isUpdateActive: () => false,
    queueEvent(event) {
      const smCtx = wrappedRunner.ctx();
      smEvents.push(plain({ event, ctx: smCtx }));
      return { intent: null, fallback: false };
    }
  };
  const wrappedRunner = win.WsCompanion.stateMachine.wrapRunner(S, origRunner, { lib, host, catalog: { clips: [], expressions: [], gestures: [] } });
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
  win.WsCompanion.reflex.setSignalHandler(sig => {
    if (sig && sig.kind !== "brain.state" && sig.kind !== "brain:phase") {
      otherSignals.push(plain(sig));
    }
    signals.receiveSignal(sig);
  });

  return {
    win,
    doc,
    S,
    smEvents,
    triggered,
    otherSignals,
    reflex: win.WsCompanion.reflex,
    stateMachine: win.WsCompanion.stateMachine,
    messenger: win.WsCompanionMessenger
  };
}

async function flushMicrotasks() {
  for (let i = 0; i < 8; i++) await Promise.resolve();
}

test("delayed GET /api/companion/brain after SSE with activity_seq <= SSE seq is rejected deterministically", async () => {
  let resolveGet;
  const h = loadIntegratedRuntime({
    fetchImpl: url => {
      if (url === "/api/companion/brain") {
        return new Promise(resolve => { resolveGet = data => resolve({ ok: true, status: 200, json: async () => data }); });
      }
      return Promise.resolve({ ok: true, status: 200, json: async () => ({ id: "brain-1", status: "running", process: true }) });
    }
  });

  h.messenger.mount({ document: h.doc });
  h.messenger.open();
  assert.equal(typeof resolveGet, "function");

  // SSE advances brain-1 to seq=10 (working) while GET is still in flight.
  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "brain_phase",
    replyId: "brain-1",
    seq: 10,
    phase: "working",
    runningSubagents: 1,
    runningExecJobs: 2
  }), true);
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "working", runningSubagents: 1, runningExecJobs: 2 });
  assert.equal(h.smEvents.length, 1);

  // Delayed GET resolves with older snapshot activity_seq=5 (idle) -> must be rejected.
  resolveGet({
    ready: true,
    epoch: "e1",
    replyId: "brain-1",
    ownWorking: false,
    phase: "idle",
    runningSubagents: 0,
    runningExecJobs: 0,
    activity_seq: 5,
    harness: "codex",
    model: "gpt",
    personaName: "Mika"
  });
  await flushMicrotasks();

  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "working", runningSubagents: 1, runningExecJobs: 2 });
  assert.deepEqual(plain(h.S.brain), { phase: "working", runningSubagents: 1, runningExecJobs: 2 });
  assert.equal(h.smEvents.length, 1, "stale delayed GET must not emit brain:phase back to idle");
  assert.equal(h.messenger.getState().brainMode, true);
  assert.equal(h.messenger.getState().brainInfo.replyId, "brain-1");

  // Re-opening with GET at equal activity_seq=10 is also rejected; higher activity_seq=11 is accepted.
  h.messenger.close();
  h.messenger.open();
  resolveGet({
    ready: true,
    epoch: "e1",
    replyId: "brain-1",
    phase: "idle",
    runningSubagents: 0,
    runningExecJobs: 0,
    activity_seq: 10
  });
  await flushMicrotasks();
  assert.equal(h.stateMachine.brain().phase, "working");
  assert.equal(h.smEvents.length, 1);

  h.messenger.close();
  h.messenger.open();
  resolveGet({
    ready: true,
    epoch: "e1",
    replyId: "brain-1",
    phase: "waiting_subagent",
    runningSubagents: 3,
    runningExecJobs: 0,
    activity_seq: 11
  });
  await flushMicrotasks();
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "waiting_subagent", runningSubagents: 3, runningExecJobs: 0 });
  assert.equal(h.smEvents.length, 2);
  assert.deepEqual(h.smEvents[1].event.payload, { prev: "working", next: "waiting_subagent", runningSubagents: 3, runningExecJobs: 0 });
});

test("GET activity_seq=0 and SSE seq=0 watermarks reject stale zero and accept advances", async () => {
  let resolveGet;
  const h = loadIntegratedRuntime({
    fetchImpl: url => {
      if (url === "/api/companion/brain") {
        return new Promise(resolve => { resolveGet = data => resolve({ ok: true, status: 200, json: async () => data }); });
      }
      return Promise.resolve({ ok: true, status: 200, json: async () => ({ id: "brain-1", status: "idle", process: true }) });
    }
  });

  h.messenger.mount({ document: h.doc });
  h.messenger.open();

  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "brain_phase",
    replyId: "brain-1",
    seq: 1,
    phase: "bg_job",
    runningSubagents: 0,
    runningExecJobs: 2
  }), true);

  resolveGet({
    ready: true,
    epoch: "e1",
    replyId: "brain-1",
    phase: "idle",
    runningSubagents: 0,
    runningExecJobs: 0,
    activity_seq: 0
  });
  await flushMicrotasks();

  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "bg_job", runningSubagents: 0, runningExecJobs: 2 });
  assert.equal(h.smEvents.length, 1);

  // After local reset, initial GET with activity_seq=0 is accepted, duplicate SSE seq=0 is rejected, seq=1 is accepted.
  h.stateMachine.resetBrain();
  h.reflex.resetSeq();
  h.messenger.close();
  h.messenger.open();
  resolveGet({
    ready: true,
    epoch: "e1",
    replyId: "brain-1",
    phase: "working",
    runningSubagents: 0,
    runningExecJobs: 0,
    activity_seq: 0
  });
  await flushMicrotasks();
  assert.equal(h.stateMachine.brain().phase, "working");
  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "brain_phase",
    replyId: "brain-1",
    seq: 0,
    phase: "idle",
    runningSubagents: 0,
    runningExecJobs: 0
  }), false);
  assert.equal(h.stateMachine.brain().phase, "working");
  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "brain_phase",
    replyId: "brain-1",
    seq: 1,
    phase: "idle",
    runningSubagents: 0,
    runningExecJobs: 0
  }), true);
  assert.equal(h.stateMachine.brain().phase, "idle");
});

test("SSE ring and conductor input signals survive GET activity_seq watermarks", async () => {
  const h = loadIntegratedRuntime({
    fetchImpl: async url => {
      if (url === "/api/companion/brain") {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            ready: true,
            epoch: "e1",
            replyId: "brain-1",
            phase: "waiting_subagent",
            runningSubagents: 1,
            runningExecJobs: 0,
            activity_seq: 10
          })
        };
      }
      return { ok: true, status: 200, json: async () => ({ id: "brain-1", status: "running", process: true }) };
    }
  });

  // GET consumes hub seq=10 first.
  h.messenger.mount({ document: h.doc });
  h.messenger.open();
  await flushMicrotasks();
  assert.equal(h.stateMachine.brain().phase, "waiting_subagent");

  // Ring event brain_subagent_spawn with seq=10 arrives over SSE:
  // reportBrain rejects 10<=10 (preserving liveBrain), yet subagent.spawn still fires.
  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "brain_subagent_spawn",
    replyId: "brain-1",
    key: "sub-1",
    seq: 10,
    phase: "idle",
    runningSubagents: 0,
    runningExecJobs: 0
  }), true);
  assert.equal(h.stateMachine.brain().phase, "waiting_subagent");
  assert.deepEqual(h.otherSignals, [{ kind: "subagent.spawn", token: "subagent.spawn:brain-1:sub-1", rid: "brain-1", source: "brain" }]);

  // Brain work input still reaches the conductor when GET consumed seq=11.
  assert.equal(h.stateMachine.reportBrain({
    epoch: "e1",
    replyId: "brain-1",
    activity_seq: 11,
    phase: "working",
    runningSubagents: 0,
    runningExecJobs: 0
  }), true);
  const inputs = [];
  h.stateMachine.reportSignal = (kind, payload) => inputs.push(plain({ kind, payload }));
  h.reflex.onUserSend();
  assert.equal(h.reflex.isPhoneHoldActive(), false);
  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "brain_work_start",
    replyId: "brain-1",
    seq: 11,
    phase: "idle",
    runningSubagents: 0,
    runningExecJobs: 0
  }), true);
  assert.equal(h.reflex.isPhoneHoldActive(), false);
  assert.deepEqual(inputs, [
    { kind: "user:message_send", payload: { surface: "companion-messenger" } },
    { kind: "brain:state", payload: { state: "work_start" } }
  ]);
  assert.deepEqual(h.triggered, []);
  assert.equal(h.stateMachine.brain().phase, "working");
});

test("same-epoch hub seq stays monotonic across identities, rejects stale different-identity non-handoff, and guards in-flight fetch", async () => {
  const resolvers = [];
  let brainCalls = 0;
  const h = loadIntegratedRuntime({
    fetchImpl: url => {
      if (url === "/api/companion/brain") {
        brainCalls++;
        return new Promise(resolve => { resolvers.push(data => resolve({ ok: true, status: 200, json: async () => data })); });
      }
      return Promise.resolve({ ok: true, status: 200, json: async () => ({ id: "brain-2", status: "idle", process: true }) });
    }
  });

  // 1) brain-1 at seq=10 -> handoff brain-2 at monotonic hub seq=11.
  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "brain_phase",
    replyId: "brain-1",
    seq: 10,
    phase: "working",
    runningSubagents: 1,
    runningExecJobs: 0
  }), true);
  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "handoff",
    replyId: "brain-2",
    seq: 11,
    phase: "idle",
    runningSubagents: 0,
    runningExecJobs: 0
  }), true);
  assert.equal(h.stateMachine.brain().phase, "idle");

  // 2) Stale different-identity non-handoff (brain-1, seq=9 <= 11) must NOT reset brain-2's watermark or overwrite liveBrain.
  assert.equal(h.stateMachine.reportBrain({
    epoch: "e1",
    kind: "brain_phase",
    replyId: "brain-1",
    seq: 9,
    phase: "working",
    runningSubagents: 3,
    runningExecJobs: 1
  }), false);
  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "brain_phase",
    replyId: "brain-1",
    seq: 9,
    phase: "working",
    runningSubagents: 3,
    runningExecJobs: 1
  }), false);
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "idle", runningSubagents: 0, runningExecJobs: 0 });
  //brain-2's watermark=11 is preserved: seq=10 is still rejected, seq=12 is accepted.
  assert.equal(h.stateMachine.reportBrain({
    epoch: "e1",
    replyId: "brain-2",
    activity_seq: 10,
    phase: "working"
  }), false);
  assert.equal(h.reflex.onBrainState({
    epoch: "e1",
    kind: "brain_phase",
    replyId: "brain-2",
    seq: 12,
    phase: "bg_job",
    runningSubagents: 0,
    runningExecJobs: 1
  }), true);
  assert.equal(h.stateMachine.brain().phase, "bg_job");

  // 3) Pre-handoff in-flight GET #1 invalidated by clear handoff; GET #2 starts and GET #1's late finally must not clear brainLoading.
  h.messenger.mount({ document: h.doc });
  h.messenger.open();
  assert.equal(brainCalls, 1);
  resolvers[0]({ ready: true, epoch: "e1", replyId: "brain-2", phase: "bg_job", runningSubagents: 0, runningExecJobs: 1, activity_seq: 12 });
  await flushMicrotasks();

  h.messenger.close();
  h.messenger.open();
  assert.equal(brainCalls, 2); // GET #2 in flight for brain-2
  const clearPayload = { epoch: "e1", kind: "handoff", replyId: "", seq: 13, phase: "idle", runningSubagents: 0, runningExecJobs: 0 };
  h.reflex.onBrainState(clearPayload);
  h.messenger.onBrainChanged(clearPayload);
  assert.equal(h.stateMachine.brain().phase, "idle");

  // Open starts GET #3 while GET #2 is still unresolved.
  h.messenger.close();
  h.messenger.open();
  assert.equal(brainCalls, 3);
  // Late GET #2 finishes; its finally must NOT clear S.brainLoading while GET #3 is active.
  resolvers[1]({ ready: true, epoch: "e1", replyId: "brain-2", phase: "working", runningSubagents: 0, runningExecJobs: 0, activity_seq: 12 });
  await flushMicrotasks();
  h.messenger.close();
  h.messenger.open();
  assert.equal(brainCalls, 3, "late GET #2 finally must not allow duplicate GET #4 while GET #3 is in flight");

  // Resolve GET #3 for brain-3 at seq=14 -> accepted; stale brain-2 seq=12 rejected.
  resolvers[2]({ ready: true, epoch: "e1", replyId: "brain-3", phase: "waiting_subagent", runningSubagents: 2, runningExecJobs: 0, activity_seq: 14 });
  await flushMicrotasks();
  assert.equal(h.messenger.getState().brainInfo.replyId, "brain-3");
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "waiting_subagent", runningSubagents: 2, runningExecJobs: 0 });
  assert.equal(h.stateMachine.reportBrain({ epoch: "e1", replyId: "brain-2", activity_seq: 12, phase: "idle" }), false);

  // 4) New daemon epoch resets seq so seq=1 is accepted for new identity; local resetBrain() also resets watermark.
  assert.equal(h.reflex.onBrainState({
    epoch: "e2",
    kind: "handoff",
    replyId: "brain-4",
    seq: 1,
    phase: "working",
    runningSubagents: 0,
    runningExecJobs: 0
  }), true);
  assert.equal(h.stateMachine.brain().phase, "working");

  h.stateMachine.resetBrain();
  h.reflex.resetSeq();
  assert.equal(h.reflex.onBrainState({
    epoch: "e2",
    kind: "brain_phase",
    replyId: "brain-4",
    seq: 1,
    phase: "idle",
    runningSubagents: 0,
    runningExecJobs: 0
  }), true);
  assert.equal(h.stateMachine.brain().phase, "idle");
});

test("legacy payloads missing seq/activity_seq remain safe without clearing numeric watermarks", async () => {
  let nextGet = { ready: true, replyId: "brain-1", phase: "working", runningSubagents: 1, runningExecJobs: 0 };
  const h = loadIntegratedRuntime({
    fetchImpl: async url => {
      if (url === "/api/companion/brain") {
        return { ok: true, status: 200, json: async () => nextGet };
      }
      return { ok: true, status: 200, json: async () => ({ id: "brain-1", status: "running", process: true }) };
    }
  });

  h.messenger.mount({ document: h.doc });
  h.messenger.open();
  await flushMicrotasks();
  assert.deepEqual(plain(h.stateMachine.brain()), { phase: "working", runningSubagents: 1, runningExecJobs: 0 });

  assert.equal(h.reflex.onBrainState({ kind: "brain_phase", replyId: "brain-1", phase: "bg_job", runningSubagents: 0, runningExecJobs: 2 }), true);
  assert.equal(h.stateMachine.brain().phase, "bg_job");

  assert.equal(h.reflex.onBrainState({ epoch: "e1", kind: "brain_phase", replyId: "brain-1", seq: 5, phase: "working", runningSubagents: 0, runningExecJobs: 0 }), true);
  nextGet = { ready: true, replyId: "brain-1", phase: "idle", runningSubagents: 0, runningExecJobs: 0 };
  h.messenger.close();
  h.messenger.open();
  await flushMicrotasks();
  assert.equal(h.stateMachine.brain().phase, "idle");

  assert.equal(h.reflex.onBrainState({ epoch: "e1", kind: "brain_phase", replyId: "brain-1", seq: 4, phase: "working", runningSubagents: 0, runningExecJobs: 0 }), false);
  assert.equal(h.stateMachine.brain().phase, "idle");
  assert.equal(h.reflex.onBrainState({ epoch: "e1", kind: "brain_phase", replyId: "brain-1", seq: 6, phase: "working", runningSubagents: 0, runningExecJobs: 0 }), true);
  assert.equal(h.stateMachine.brain().phase, "working");
});
