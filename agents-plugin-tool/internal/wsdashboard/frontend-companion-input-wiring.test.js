const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const ASSETS = path.join(__dirname, "assets");

function readAsset(rel) {
  return fs.readFileSync(path.join(ASSETS, rel), "utf8");
}

function createTimerHarness(startNow = 10000, startEpoch = 1796544000000) {
  let now = startNow;
  let seq = 0;
  const scheduled = new Map();

  class FakeDate extends Date {
    constructor(...args) {
      super(args.length ? args[0] : startEpoch + (now - startNow));
    }
    static now() {
      return startEpoch + (now - startNow);
    }
  }

  function setTimeoutFn(fn, delay = 0) {
    const id = ++seq;
    const ms = Math.max(0, Number(delay) || 0);
    scheduled.set(id, { id, fn, runAt: now + ms });
    return id;
  }

  function clearTimeoutFn(id) {
    scheduled.delete(id);
  }

  function advanceBy(ms) {
    const target = now + ms;
    while (true) {
      let next = null;
      for (const entry of scheduled.values()) {
        if (entry.runAt <= target && (!next || entry.runAt < next.runAt || (entry.runAt === next.runAt && entry.id < next.id))) {
          next = entry;
        }
      }
      if (!next) break;
      scheduled.delete(next.id);
      now = Math.max(now, next.runAt);
      next.fn();
    }
    now = target;
  }

  return {
    now: () => now,
    epochNow: () => FakeDate.now(),
    Date: FakeDate,
    setTimeout: setTimeoutFn,
    clearTimeout: clearTimeoutFn,
    advanceBy,
    pendingCount: () => scheduled.size
  };
}

function makeTarget(opts = {}) {
  const closestSet = new Set(opts.closestSelectors || []);
  const matchSet = new Set(opts.matchSelectors || []);
  return {
    id: opts.id || "",
    tagName: opts.tagName || "TEXTAREA",
    type: opts.type || "text",
    closest(sel) {
      for (const s of sel.split(",").map(p => p.trim())) {
        if (closestSet.has(s)) return this;
      }
      return null;
    },
    matches(sel) {
      for (const s of sel.split(",").map(p => p.trim())) {
        if (matchSet.has(s)) return true;
      }
      return false;
    }
  };
}

function createRelayRuntime(opts = {}) {
  const timers = opts.timers || createTimerHarness();
  const docListeners = new Map();
  const winListeners = new Map();
  const posts = [];
  let compact = !!opts.compact;
  let whiteboardOnly = !!opts.whiteboardOnly;
  let phase = opts.phase || "idle";

  function CustomEventPolyfill(type, init = {}) {
    this.type = type;
    this.detail = init.detail;
  }

  const doc = {
    documentElement: {
      getAttribute(k) { return k === "data-compact" && compact ? "1" : ""; },
      hasAttribute: k => k === "data-sysopen"
    },
    getElementById: () => null,
    body: {
      classList: { contains: cls => cls === "whiteboard-only" && whiteboardOnly }
    },
    querySelector(sel) {
      if (sel.includes(".clive")) return { dataset: { phase, subdeep: 0 } };
      return null;
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, new Set());
      docListeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      docListeners.get(type)?.delete(fn);
    },
    dispatchEvent(ev) {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
      return true;
    }
  };

  const win = {
    document: doc,
    CustomEvent: CustomEventPolyfill,
    WsShell: { companionContext: routeKind => ({ routeKind, landmarks: {} }) },
    location: { origin: "http://127.0.0.1", hostname: "127.0.0.1" },
    navigator: { userAgent: opts.userAgent || "Mozilla/5.0" },
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, new Set());
      winListeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      winListeners.get(type)?.delete(fn);
    },
    dispatchEvent(ev) {
      for (const fn of winListeners.get(ev.type) || []) fn(ev);
      return true;
    }
  };
  win.top = win;
  if (opts.desktopShell) win.werkschaftDesktop = true;
  if (opts.webview) win.chrome = { webview: {} };

  const compactPosts = [];
  const context = vm.createContext({
    window: win,
    document: doc,
    doc,
    compact,
    CustomEvent: CustomEventPolyfill,
    AbortController,
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    performance: { now: timers.now },
    Date: timers.Date,
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    queueMicrotask: fn => timers.setTimeout(fn, 0),
    requestAnimationFrame: fn => timers.setTimeout(() => fn(timers.now()), 0),
    cancelAnimationFrame: id => timers.clearTimeout(id),
    rid: opts.rid === undefined ? "lead-1" : opts.rid,
    route: "session",
    lead: { st: null },
    boardLatest: null,
    TL_ASK: ".ask",
    companionStreamReady: true,
    q: () => [],
    boardQ: () => [],
    entriesBox: () => ({ children: [] }),
    region: () => ({}),
    hudReadData: () => ({ roots: [], completed: 0 }),
    $: () => null,
    pageHidden: () => !!opts.hidden,
    showRegions() {},
    shPost: (kind, payload) => {
      const snap = JSON.parse(JSON.stringify(payload));
      if (kind === "companion-context") posts.push(snap);
      if (kind === "companion-input") compactPosts.push(snap);
    },
    innerHeight: 900,
    innerWidth: 1400,
    Promise
  });

  if (opts.withVoice) {
    vm.runInContext(readAssetSource("wsdashboard", "dashboard-frontend-capture.js"), context);
    vm.runInContext(readAssetSource("wsdashboard", "dashboard-voice-ptt.js"), context);
    vm.runInContext(readAssetSource("wsdashboard", "dashboard-voice.js"), context);
    vm.runInContext(readAsset("dashboard-voice-field.js"), context);
    vm.runInContext(readAsset("dashboard-voice-meeting.js"), context);
  }
  const relayBoot = opts.compactOnly
    ? readAssetSource("wsdashboard", "dashboard-companion-relay.js") + "\nthis.__relay = compactInputRelay;"
    : readAssetSource("wsdashboard", "dashboard-companion-relay.js") + "\nthis.__relay = startCompanionRelay();";
  win.performance = context.performance;
  win.requestAnimationFrame = context.requestAnimationFrame;
  win.cancelAnimationFrame = context.cancelAnimationFrame;
  vm.runInContext(readAsset("../../wswhiteboard/assets/layout-phase.js") +
    readAsset("../../wswhiteboard/assets/activity-lease.js"), context);
  vm.runInContext(relayBoot, context);

  // Settle initial reveal baseline when full relay is active.
  timers.advanceBy(300);
  posts.length = 0;

  return {
    context,
    win,
    doc,
    timers,
    posts,
    compactPosts,
    events() {
      return posts.flatMap(p => p.events || []);
    },
    compactEvents() {
      return compactPosts.flatMap(p => p.events || []);
    },
    setCompact(v) { compact = !!v; context.compact = !!v; },
    setPhase(v) { phase = v; doc.dispatchEvent({ type: "change" }); },
    emitDoc(type, ev = {}) {
      for (const fn of docListeners.get(type) || []) fn(ev);
    },
    dispose() { context.__relay?.dispose?.(); }
  };
}

function plain(v) {
  return JSON.parse(JSON.stringify(v));
}

function createStateMachineFixture(opts = {}) {
  const ctxGlobals = {
    performance: { now: () => 0 },
    window: { WsCompanion: {} },
    document: {},
    Date,
    Set,
    WeakSet,
    Map,
    Promise
  };
  const ctx = vm.createContext(ctxGlobals);
  vm.runInContext(readAsset("dashboard-companion-state-machine-input.js"), ctx);
  ctx.window.WsCompanion.disabledNotificationCues = () => [];
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-state-machine.js"), ctx);
  const firedOriginal = [];
  const injected = [];
  const onEventCalls = [];
  let status = opts.scriptActive === false ? "error" : "active";

  const translator = {
    counters() {
      return { openAsks: 0, runningSubagents: 0, pendingApprovals: 0, failures: 0, completions: 0, unreadCount: 0 };
    },
    translate(kind, now) {
      if (kind === "session.idle") return { kind: "lead:state_change", atMs: now, payload: { phase: "idle", inactive: false } };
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
  const sandbox = {
    state: () => ({ status }),
    contract: () => "legacy", isUpdateActive: () => false,
    queueEvent: event => {
      const smCtx = wrap.ctx();
      onEventCalls.push({ event, ctx: smCtx });
      return opts.onEventResult ? opts.onEventResult(event, smCtx) : { intent: null, fallback: false };
    }
  };
  const S = {
    activeRid: "rid-1",
    posture: { activity: "idle" },
    sessionInactive: false,
    now: 1000,
    guards: {},
    state: { activity: "idle" },
    runner: {
      cue() {},
      hooks: {},
      fire(kind, now, guards, signal) { firedOriginal.push({ kind, now, signal }); },
      reset() {},
      clear() {},
      inject(beats, now, priority, id, kind) { injected.push({ beats, now, priority, id, kind }); return true; },
      tick() { return null; }
    }
  };
  S.runner = Object.assign(S.runner, {});
  const origRunner = S.runner;
  const wrap = ctx.window.WsCompanion.stateMachine.wrapRunner(S, origRunner, { lib, host: sandbox, catalog: { clips: [], expressions: [], gestures: [] } });
  return {
    stateMachine: ctx.window.WsCompanion.stateMachine,
    S,
    runner: origRunner,
    wrap,
    firedOriginal,
    injected,
    onEventCalls,
    setStatus(next) { status = next; }
  };
}

test("relay 2500ms typing timer expires cleanly, refreshes on keystroke, and emits edges only", () => {
  const h = createRelayRuntime();
  const composerTarget = makeTarget({ closestSelectors: ["#composer"], matchSelectors: ["#composer textarea"] });

  h.emitDoc("input", { target: composerTarget, data: "SECRET_KEYSTROKE" });
  h.timers.advanceBy(300);

  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0].activity, "typing_user");
  assert.deepEqual(h.posts[0].input.typing, {
    active: true,
    lastTypedMs: h.timers.epochNow() - 300,
    source: "browser",
    surface: "main-composer"
  });
  const onEvents = h.posts[0].events.filter(e => e.kind === "user:typing_activity");
  assert.equal(onEvents.length, 1);
  assert.deepEqual(Object.keys(h.posts[0].input.typing).sort(), ["active", "lastTypedMs", "source", "surface"]);
  assert.ok(!JSON.stringify(h.posts).includes("SECRET_KEYSTROKE"), "privacy: keystroke text must not appear");

  // Second keystroke at +1500ms refreshes the 2500ms cooldown without emitting a duplicate edge event.
  h.timers.advanceBy(1200);
  h.emitDoc("input", { target: composerTarget, data: "SECRET_2" });
  h.timers.advanceBy(300);
  assert.equal(h.events().filter(e => e.kind === "user:typing_activity").length, 1, "no duplicate on-edge");

  // Switching surface while already typing updates ctx.input.typing.surface without emitting a new edge event.
  const wbTarget = makeTarget({ id: "mnote", closestSelectors: ["#mnote"] });
  h.emitDoc("input", { target: wbTarget, data: "SECRET_WB" });
  h.timers.advanceBy(300);
  assert.equal(h.posts.at(-1).input.typing.surface, "whiteboard");
  assert.equal(h.events().filter(e => e.kind === "user:typing_activity").length, 1, "surface switch while active must not emit new typing edge");
  // Restore back to main-composer before expiry assertions.
  h.emitDoc("input", { target: composerTarget, data: "SECRET_3" });
  h.timers.advanceBy(300);
  assert.equal(h.events().filter(e => e.kind === "user:typing_activity").length, 1, "surface switch back while active must not emit new typing edge");

  // Advance 2499ms past the refresh -> still active.
  h.timers.advanceBy(2199);
  assert.equal(h.posts.at(-1).input.typing.active, true);

  // Advance final 1ms -> cooldown hits 2500ms, publish runs and emits off-edge retaining origin.
  h.timers.advanceBy(1);
  h.timers.advanceBy(300);
  const allTyping = h.events().filter(e => e.kind === "user:typing_activity");
  assert.equal(allTyping.length, 2);
  assert.deepEqual(allTyping[1].payload, {
    active: false,
    lastTypedMs: h.posts.at(-1).input.typing.lastTypedMs,
    source: "browser",
    surface: "main-composer"
  });
  h.dispose();
});

test("relay holds typing active across >2500ms IME composition until compositionend + 2500ms", () => {
  const h = createRelayRuntime();
  const noteTarget = makeTarget({ id: "mnote", closestSelectors: ["#mnote"] });

  h.emitDoc("compositionstart", { target: noteTarget, data: "SECRET_HANGUL" });
  h.timers.advanceBy(300);
  assert.equal(h.posts.at(-1).input.typing.active, true);
  assert.equal(h.posts.at(-1).input.typing.surface, "whiteboard");
  // Non-composer surface must not pretend classic main-composer typing_user when replying/idle check distinguishes surface.
  assert.equal(h.posts.at(-1).activity, "idle");

  // Wait 4000ms (> 2500ms) while IME composition is still open.
  h.emitDoc("input", { target: noteTarget, isComposing: true, data: "SECRET_HANGUL_MID" });
  h.timers.advanceBy(4000);
  h.emitDoc("compositionupdate", { target: noteTarget, data: "SECRET_HANGUL_UPDATE" });
  h.timers.advanceBy(300);
  assert.equal(h.posts.at(-1).input.typing.active, true, "IME holds active beyond 2500ms");
  assert.equal(h.events().filter(e => e.kind === "user:typing_activity").length, 1);

  // End composition: starts fresh 2500ms cooldown.
  h.emitDoc("compositionend", { target: noteTarget, data: "SECRET_FINAL" });
  h.timers.advanceBy(2400);
  assert.equal(h.posts.at(-1).input.typing.active, true, "still within 2500ms post-compositionend cooldown");

  h.timers.advanceBy(400);
  const lastPost = h.posts.at(-1);
  assert.equal(lastPost.input.typing.active, false);
  assert.equal(lastPost.input.typing.surface, "whiteboard");
  assert.equal(h.events().filter(e => e.kind === "user:typing_activity").length, 2);
  assert.ok(!JSON.stringify(h.posts).includes("SECRET_"));
  h.dispose();
});

test("relay routes surfaces (companion-messenger, whiteboard, main-composer), desktop source, and rejects secret password fields", () => {
  const h = createRelayRuntime({ compact: true, desktopShell: true });
  const messengerTarget = makeTarget({ closestSelectors: [".ccomp-real"] });
  const passwordTarget = makeTarget({ tagName: "INPUT", type: "password", closestSelectors: [".ccomp-real"] });

  // Password fields must never trigger typing activity.
  h.emitDoc("input", { target: passwordTarget, data: "SUPER_SECRET_PASSWORD" });
  h.timers.advanceBy(300);
  assert.equal(h.posts.length, 0);

  h.emitDoc("input", { target: messengerTarget });
  h.timers.advanceBy(300);
  assert.equal(h.posts.at(-1).input.typing.source, "desktop");
  assert.equal(h.posts.at(-1).input.typing.surface, "companion-messenger");
  h.dispose();
});

test("voice controller, field PTT, and meeting emit privacy-bounded stages with desktop/browser sources", async () => {
  const h = createRelayRuntime({ withVoice: true });
  const voice = h.win.WsVoiceInput;

  const events = [];
  const off = voice.onActivityChange(ev => events.push(ev));

  let resolveUpload = null;
  let stopFn = null;
  voice.registerBackend({
    id: "cloud",
    label: "Cloud",
    available: () => true,
    start: async () => {},
    stop: async () => await new Promise(res => { stopFn = res; })
  });
  voice.registerBackend({
    id: "native",
    kind: "native",
    label: "Native",
    available: () => true,
    start: async () => ({ stop: async () => ({ text: "SECRET_TRANSCRIPT" }) })
  });

  h.win.fetch = async url => {
    if (String(url).includes("/api/voice/capabilities")) {
      return { ok: true, json: async () => ({ eligible: true, order: ["cloud"], selected: "cloud", backends: [] }) };
    }
    return { ok: false, status: 404 };
  };
  const composerEl = makeTarget({ id: "ctext", closestSelectors: ["#composer"] });
  const ctrl = voice.createController({
    window: h.win,
    document: h.doc,
    fetch: h.win.fetch,
    target: composerEl,
    postProcess: async text => {
      await new Promise(res => { resolveUpload = res; });
      return "REFINED_" + text;
    }
  });

  await ctrl.refreshCapabilities();
  await ctrl.start();
  h.timers.advanceBy(300);
  const stopPromise = ctrl.stop();
  stopFn({ text: "SECRET_RAW_VOICE" });
  await new Promise(res => setImmediate(res));
  assert.deepEqual(events.map(e => [e.active, e.stage, e.source, e.surface]), [
    [true, "recording", "browser", "main-composer"],
    [true, "transcribing", "browser", "main-composer"],
    [true, "refining", "browser", "main-composer"]
  ]);
  resolveUpload("SECRET_REFINED");
  await stopPromise;
  assert.deepEqual(plain(events.at(-1)), { active: false, stage: "idle", source: "browser", surface: "main-composer" });

  // Verify relay saw the privacy-bounded voice states & events with zero transcripts leaked.
  h.timers.advanceBy(300);
  const voiceEvents = h.events().filter(e => e.kind === "user:voice_activity");
  assert.deepEqual(voiceEvents.map(e => [e.payload.active, e.payload.stage]), [
    [true, "recording"], [true, "transcribing"], [true, "refining"], [false, "idle"]
  ]);
  assert.ok(!JSON.stringify(events).includes("SECRET_"));
  assert.ok(!JSON.stringify(h.posts).includes("SECRET_"));

  // Desktop source when using native backend on whiteboard field PTT.
  const desktopCtrl = voice.createController({
    window: h.win,
    document: h.doc,
    fetch: async () => ({ ok: true, json: async () => ({ eligible: true, order: ["native"], selected: "native", backends: [] }) }),
    surface: "whiteboard"
  });
  await desktopCtrl.refreshCapabilities();
  await desktopCtrl.start();
  assert.deepEqual(plain(voice.getVoiceActivity()), { active: true, stage: "recording", source: "desktop", surface: "whiteboard" });
  await desktopCtrl.stop();
  assert.deepEqual(plain(voice.getVoiceActivity()), { active: false, stage: "idle", source: "desktop", surface: "whiteboard" });

  // Spoofed/dirty event values posted on ws-companion-voice are sanitized strictly before reaching relay ctx.
  h.doc.dispatchEvent(new h.win.CustomEvent("ws-companion-voice", {
    detail: { active: true, stage: "bogus", source: "evil", surface: "hacked", transcript: "SECRET_LEAK" }
  }));
  h.timers.advanceBy(300);
  assert.deepEqual(plain(h.posts.at(-1).input.voice), { active: false, stage: "idle", source: "none", surface: "none" });
  assert.ok(!JSON.stringify(h.posts).includes("SECRET_LEAK"));
  assert.ok(!JSON.stringify(h.posts).includes("hacked"));

  // Field PTT reports whiteboard surface & WsVoiceNative.isDesktop() reports desktop source.
  h.win.WsVoiceNative = { isDesktop: () => true };
  const fieldTarget = Object.assign(makeTarget({ id: "mnote", closestSelectors: ["#mnote"] }), {
    ownerDocument: h.doc,
    setAttribute() {},
    getAttribute: () => null,
    removeAttribute() {},
    hasAttribute: () => false
  });
  const fieldHandle = voice.attachField(fieldTarget, { surface: "whiteboard" });
  assert.ok(fieldHandle);
  fieldHandle.toggle();
  await new Promise(res => setImmediate(res));
  assert.deepEqual(plain(voice.getVoiceActivity()), { active: false, stage: "idle", source: "desktop", surface: "whiteboard" });
  fieldHandle.destroy();

  off();
  ctrl.destroy();
  desktopCtrl.destroy();
  h.dispose();
});

test("voice meeting maps starting/active/paused/saturated/ended cleanly and sanitizes on stop", async () => {
  const h = createRelayRuntime({ withVoice: true });
  const rootAttrs = new Map([["data-hosted", "1"], ["data-sysopen", "1"], ["data-rid", "r1"]]);
  const composerNode = {
    children: [],
    appendChild(n) { this.children.push(n); },
    setAttribute() {},
    getAttribute: () => null,
    removeAttribute() {},
    closest: sel => (sel === "#composer" || sel === "#ctext" || sel === "#composer, #ctext, .cfield" ? composerNode : null)
  };
  const makeNode = () => ({
    children: [],
    className: "",
    textContent: "",
    style: {},
    listeners: {},
    setAttribute() {},
    getAttribute: () => null,
    removeAttribute() {},
    appendChild(n) { this.children.push(n); },
    remove() {},
    focus() {},
    addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); },
    removeEventListener() {},
    querySelectorAll: () => [],
    contains: () => false
  });
  h.doc.documentElement.hasAttribute = k => rootAttrs.has(k);
  h.doc.documentElement.getAttribute = k => rootAttrs.get(k) || "";
  h.doc.createElement = () => makeNode();
  h.win.isSecureContext = true;
  h.win.location = { hostname: "127.0.0.1" };
  h.win.navigator.mediaDevices = { getUserMedia: async () => ({}) };

  let onUpdate = null;
  h.win.WsVoiceChunker = {
    createMeetingSession(opts) {
      onUpdate = opts.onChange;
      return {
        start: async () => {},
        snapshot: () => ({ state: "active", elapsedMs: 1000, utterances: 1, speakers: 1, latestText: "SECRET_MEETING" }),
        pause() {},
        resume: async () => {},
        stop: async () => {},
        pagehide() {}
      };
    }
  };
  const micBtn = makeNode();
  const meeting = h.win.WsVoiceMeeting.attach({
    window: h.win, document: h.doc, composer: composerNode, button: micBtn,
    capabilities: async () => ({ eligible: true }), t: k => k
  });
  const mic2 = makeNode();
  let ctxHandler = null;
  mic2.addEventListener = (t, fn) => { if (t === "contextmenu") ctxHandler = fn; };
  let startHandler = null;
  const originalCreateEl = h.doc.createElement;
  h.doc.createElement = tag => {
    const node = originalCreateEl(tag);
    node.querySelectorAll = () => [{ focus() {}, addEventListener() {} }];
    return node;
  };
  h.doc.body.appendChild = node => {
    if (node?.className === "voice-meeting-menu") {
      startHandler = node.children?.[0]?.listeners?.click?.[0] || null;
    }
  };
  const m2 = h.win.WsVoiceMeeting.attach({
    window: h.win, document: h.doc, composer: composerNode, button: mic2,
    capabilities: async () => ({ eligible: true }), t: k => k
  });
  ctxHandler({ preventDefault() {} });
  await new Promise(res => setImmediate(res));
  startHandler();

  const seen = [];
  h.win.WsVoiceInput.onActivityChange(v => seen.push(v));
  onUpdate({ state: "active", elapsedMs: 1000, utterances: 1, speakers: 1, latestText: "SECRET_TURN_1" });
  onUpdate({ state: "paused", elapsedMs: 2000, utterances: 1, speakers: 1, latestText: "SECRET_TURN_1" });
  onUpdate({ state: "saturated", elapsedMs: 3000, utterances: 2, speakers: 1, latestText: "SECRET_TURN_2" });
  onUpdate({ state: "ended", elapsedMs: 4000, utterances: 2, speakers: 1, latestText: "" });

  assert.deepEqual(seen.map(s => [s.active, s.stage, s.surface]), [
    [true, "recording", "main-composer"],
    [false, "idle", "main-composer"],
    [true, "transcribing", "main-composer"],
    [false, "idle", "main-composer"]
  ]);
  assert.ok(!JSON.stringify(seen).includes("SECRET_"));
  meeting.destroy();
  m2.destroy();
  h.dispose();
});

test("wrapRunner populates privacy-bounded ctx.input, ui.composerTyping, direct input events, and classic user.typing passthrough", async () => {
  const f = createStateMachineFixture({
    onEventResult(event) {
      if (event.kind === "user:voice_activity") return { intent: { id: "mic-listen", expression: "curious", priority: 20 }, fallback: false };
      return { intent: null, fallback: false };
    }
  });

  // Unsanitized input fields on S.state.input must be stripped and bounded.
  f.S.state = {
    activity: "replying",
    input: {
      voice: { active: true, stage: "refining", source: "desktop", surface: "whiteboard", transcript: "SECRET_AUDIO" },
      typing: { active: true, lastTypedMs: 12345.6, source: "browser", surface: "companion-messenger", rawText: "SECRET_DRAFT" }
    }
  };
  let smCtx = f.wrap.ctx();
  assert.deepEqual(plain(smCtx.input), {
    voice: { active: true, stage: "refining", source: "desktop", surface: "whiteboard" },
    typing: { active: true, lastTypedMs: 12346, source: "browser", surface: "companion-messenger" }
  });
  assert.equal(smCtx.ui.composerTyping, false, "companion-messenger typing is not composerTyping");
  assert.ok(!JSON.stringify(smCtx).includes("SECRET_"));

  // main-composer typing sets ui.composerTyping even when lead is replying.
  f.S.state.input.typing.surface = "main-composer";
  smCtx = f.wrap.ctx();
  assert.equal(smCtx.ui.composerTyping, true);

  // user:voice_activity queues sanitized metadata for the update conductor.
  f.runner.fire("user:voice_activity", 4200.4, {}, { payload: { active: true, stage: "recording", source: "browser", surface: "main-composer", secret: "NOPE" } });
  await new Promise(res => setImmediate(res));
  assert.equal(f.onEventCalls.length, 1);
  assert.deepEqual(plain(f.onEventCalls[0].event), {
    kind: "user:voice_activity",
    atMs: 4200,
    payload: { active: true, stage: "recording", source: "browser", surface: "main-composer" }
  });
  assert.equal(f.injected.length, 0, "conductor events never inject classic intents");

  // Classic user.typing does not translate to user:typing_activity.
  f.runner.fire("user.typing", 4300, {}, { source: "frame" });
  await new Promise(res => setImmediate(res));
  assert.equal(f.onEventCalls.length, 1, "classic user.typing must remain passthrough");
  assert.equal(f.firedOriginal.length, 0);

  // reportInput() supplies top-window fallback cleanly.
  f.S.state = { activity: "idle" };
  f.stateMachine.reportInput({ voice: { active: true, stage: "recording", source: "desktop", surface: "companion-messenger", pii: "SECRET" } });
  assert.deepEqual(plain(f.wrap.ctx().input.voice), {
    active: true,
    stage: "recording",
    source: "desktop",
    surface: "companion-messenger"
  });
  // Later S.state.input off-update must override earlier live reportInput active state (no stale active).
  f.S.state = {
    activity: "idle",
    input: {
      voice: { active: false, stage: "idle", source: "desktop", surface: "companion-messenger" },
      typing: { active: false, lastTypedMs: 4400, source: "browser", surface: "main-composer" }
    }
  };
  assert.deepEqual(plain(f.wrap.ctx().input.voice), {
    active: false,
    stage: "idle",
    source: "desktop",
    surface: "companion-messenger"
  });
  f.wrap.unwrap();
});

test("reference.js returns null on user:voice_activity and user:typing_activity while preserving SCENARIOS parity and prompt contract", async () => {
  const refUrl = new URL("./assets/companion/state-machine/reference.js", require("node:url").pathToFileURL(__filename)).href;
  const ref = await import(refUrl);
  const builtinsCtx = vm.createContext({ window: {} });
  vm.runInContext(readAsset("dashboard-companion-builtins.js"), builtinsCtx);
  assert.deepEqual(plain(ref.SCENARIOS), plain(builtinsCtx.window.WsCompanionBuiltins.scenarios));

  const ctx = { lead: { runningSubagents: 0 }, messenger: { unreadCount: 0 }, rail: { completions: 0 }, ui: { clockMs: 1000 } };
  assert.equal(ref.onEvent({ kind: "user:voice_activity", atMs: 100, payload: { active: true, stage: "recording", source: "browser", surface: "main-composer" } }, ctx), null);
  assert.equal(ref.onEvent({ kind: "user:typing_activity", atMs: 110, payload: { active: true, lastTypedMs: 110, source: "desktop", surface: "whiteboard" } }, ctx), null);

  const promptMd = readAsset("companion/state-machine/optimize-prompt.md");
  assert.ok(promptMd.includes("input?: InputActivityContext"));
  assert.ok(promptMd.includes('"user:voice_activity"'));
  assert.ok(promptMd.includes('"user:typing_activity"'));
});

test("compact relay delivers semantic edges immediately even while hidden", () => {
  const h = createRelayRuntime({ compact: true, compactOnly: true, hidden: true });
  const target = { id: "ctext", tagName: "TEXTAREA", matches: () => true };
  h.emitDoc("compositionstart", { target });
  assert.equal(h.compactPosts.at(-1).input.typing.active, true);
  h.emitDoc("ws-companion-voice", { detail: { active: true, stage: "recording", source: "browser", surface: "companion-messenger" } });
  assert.equal(h.compactEvents().at(-1).kind, "user:voice_activity");
  assert.equal(h.compactEvents().at(-1).payload.stage, "recording");
  h.emitDoc("ws-companion-voice", { detail: { active: true, stage: "transcribing", source: "browser", surface: "companion-messenger" } });
  assert.equal(h.compactEvents().at(-1).payload.stage, "transcribing", "consecutive stages do not wait for a debounce");
  assert.equal(h.timers.pendingCount(), 0);
  h.dispose();
});

test("compact relay forwards bounded typing and voice through authenticated messenger control without main-frame clobber", async () => {
  const h = createRelayRuntime({ compact: true, compactOnly: true, withVoice: true });
  h.doc.documentElement.getAttribute = k => (k === "data-compact" ? "1" : "");
  const topReportCalls = [];
  h.win.top = { WsCompanion: { stateMachine: { reportInput: (p, o) => topReportCalls.push({ p, o }) } } };

  const ctext = { id: "ctext", tagName: "TEXTAREA", matches: () => true };
  h.emitDoc("input", { target: ctext });
  h.timers.advanceBy(10);
  assert.equal(h.compactPosts.length, 1);
  assert.equal(h.compactPosts[0].input.typing.active, true);
  assert.equal(h.compactPosts[0].input.typing.surface, "companion-messenger");
  assert.deepEqual(h.compactEvents().map(e => [e.kind, e.payload.active]), [["user:typing_activity", true]]);

  h.win.WsVoiceInput.reportVoiceActivity("recording", { surface: "companion-messenger", target: ctext, window: h.win, document: h.doc });
  assert.equal(topReportCalls.length, 0, "compact iframe must not bypass brain-frame auth via window.top");
  h.timers.advanceBy(300);
  assert.ok(h.compactEvents().some(e => e.kind === "user:voice_activity" && e.payload.active && e.payload.surface === "companion-messenger"));
  h.timers.advanceBy(2600);
  assert.equal(h.compactEvents().at(-1).kind, "user:typing_activity");
  assert.equal(h.compactEvents().at(-1).payload.active, false);

  const forwarded = [];
  const sm = { reportInput(patch, opts) { forwarded.push({ patch: plain(patch), opts: plain(opts) }); } };
  const mcListeners = new Map();
  const makeEl = tag => {
    const attrs = {};
    return {
      tagName: String(tag || "div").toUpperCase(),
      className: "",
      children: [],
      dataset: {},
      style: { setProperty() {}, getPropertyValue: () => "", removeProperty() {} },
      classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
      setAttribute(k, v) { attrs[k] = String(v); },
      getAttribute(k) { return attrs[k] ?? null; },
      hasAttribute(k) { return Object.hasOwn(attrs, k); },
      removeAttribute(k) { delete attrs[k]; },
      addEventListener() {},
      replaceChildren(...kids) { this.children = [...kids]; },
      append(...kids) { this.children.push(...kids); },
      prepend(...kids) { this.children.unshift(...kids); },
      insertBefore(kid) { this.children.push(kid); },
      remove() {},
      focus() {},
      contains: () => false,
      closest: () => null,
      querySelector: () => null,
      getBoundingClientRect: () => ({ left: 10, top: 20, right: 110, bottom: 60, width: 100, height: 40 }),
      contentWindow: { postMessage() {} }
    };
  };
  const fakeDoc = {
    body: makeEl("body"),
    documentElement: makeEl("html"),
    createElement: makeEl,
    createElementNS: (_ns, tag) => makeEl(tag),
    addEventListener() {},
    removeEventListener() {},
    querySelector: () => null,
    dispatchEvent() {}
  };
  const mcGlobals = {
    window: {
      innerWidth: 1280,
      innerHeight: 800,
      location: { origin: "http://127.0.0.1:7777" },
      document: fakeDoc,
      WsCompanion: { stateMachine: sm },
      addEventListener(type, fn) { mcListeners.set(type, [...(mcListeners.get(type) || []), fn]); },
      removeEventListener() {}
    },
    document: fakeDoc,
    URLSearchParams,
    CustomEvent: class CustomEvent { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    AbortController,
    setTimeout,
    clearTimeout,
    fetch: async () => ({ ok: true, status: 200, json: async () => ({ ready: true, replyId: "rid-brain" }) })
  };
  mcGlobals.window.window = mcGlobals.window;
  const mcCtx = vm.createContext(mcGlobals);
  for (const asset of [
    "dashboard-companion-messenger-md.js",
    "dashboard-companion-messenger-control.js",
    "dashboard-companion-messenger.js"
  ]) {
    vm.runInContext(readAsset(asset), mcCtx);
  }
  const ctrl = mcGlobals.window.WsCompanionMessenger;
  ctrl.mount({ getChatButton: () => null, fetch: mcGlobals.fetch });
  ctrl.open();
  await new Promise(res => setImmediate(res));

  const onMsg = mcListeners.get("message")?.[0];
  assert.ok(onMsg);
  onMsg({
    origin: "http://127.0.0.1:7777",
    source: { postMessage() {} },
    data: { wsShell: "companion-input", input: { typing: { active: true, surface: "companion-messenger" } }, events: [] }
  });
  assert.equal(forwarded.length, 0, "unauthenticated source must be ignored");

  let brainWin = null;
  const walk = n => {
    if (!n) return;
    if (n.className === "ws-cm-frame") brainWin = n.contentWindow;
    for (const c of n.children || []) walk(c);
  };
  walk(fakeDoc.body);
  assert.ok(brainWin);

  onMsg({
    origin: "http://evil.example",
    source: brainWin,
    data: { wsShell: "companion-input", input: { typing: { active: true, surface: "companion-messenger" } }, events: [] }
  });
  assert.equal(forwarded.length, 0, "wrong origin must be ignored");

  onMsg({
    origin: "http://127.0.0.1:7777",
    source: brainWin,
    data: {
      wsShell: "companion-input",
      input: {
        voice: { active: true, stage: "recording", source: "desktop", surface: "companion-messenger", secret: "NO" },
        typing: { active: true, lastTypedMs: 777, source: "browser", surface: "main-composer" }
      },
      events: [{ kind: "user:voice_activity", payload: { active: true, stage: "recording", source: "desktop", surface: "companion-messenger" } }]
    }
  });
  assert.equal(forwarded.length, 1);
  assert.deepEqual(forwarded[0].patch, {
    voice: { active: true, stage: "recording", source: "desktop", surface: "companion-messenger" },
    typing: { active: true, lastTypedMs: 777, source: "browser", surface: "none" }
  });
  assert.equal(forwarded[0].opts.emit, true);
  assert.equal(forwarded[0].opts.events.length, 1);

  ctrl.close();
  assert.equal(forwarded.length, 2);
  assert.equal(forwarded[1].patch.voice.active, false);
  assert.equal(forwarded[1].patch.typing.active, false);
  assert.deepEqual(forwarded[1].opts.events.map(e => [e.kind, e.payload.active]), [
    ["user:voice_activity", false],
    ["user:typing_activity", false]
  ]);
  h.dispose();
});

test("stage-signals forwards sanitized payload and bumps lastBusy only when active === true", () => {
  const fired = [];
  const C = {
    clamp: (v, lo, hi) => Math.max(lo, Math.min(hi, v)),
    mix: (a, b, t) => a + (b - a) * t,
    record: () => true
  };
  const ctx = vm.createContext({
    window: { WsCompanion: C, WsShell: { companionContext: () => ({ activity: "idle", routeKind: "session" }) } },
    performance: { now: () => 5000 },
    Number,
    Set,
    Map,
    Math,
    Date,
    setTimeout,
    clearTimeout
  });
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-stage-signals.js"), ctx);
  const S = {
    now: 2000,
    lastBusy: 100,
    nextIdle: 45100,
    activeRid: "rid-1",
    state: { activity: "idle", routeKind: "session" },
    posture: { activity: "idle", rid: "" },
    guards: {},
    marks: {},
    doc: { hidden: false },
    characterHidden: true,
    vrmRailVisible: false,
    pairs: { observe: () => false, clear() {} },
    railEvents: { posture: (_rid, act) => ({ activity: act, rid: "" }), pending: () => false, counts: () => null },
    runner: {
      cue() {},
      reset() {},
      fire(kind, _now, _guards, signal) { fired.push({ kind, signal: plain(signal) }); }
    }
  };
  const sigApi = ctx.window.WsCompanion.stageSignals.create(S, {
    isVrm: () => false,
    isModalDimActive: () => false,
    requestPack() {},
    invalidated() {},
    reportFocus() {},
    markVrmActivity() {},
    schedule() {},
    abortVrmBreakout() {}
  });

  sigApi.context({
    sessionId: "rid-1",
    activity: "idle",
    landmarks: {},
    events: [{
      kind: "user:typing_activity",
      token: "t-off",
      payload: { active: false, lastTypedMs: 1500, source: "browser", surface: "main-composer", rawText: "SECRET" }
    }]
  }, { left: 0, top: 0 });
  assert.equal(S.lastBusy, 100, "off-edge must not refresh lastBusy");
  assert.equal(S.nextIdle, 45100, "off-edge must not refresh nextIdle");
  assert.equal(fired.length, 1);
  assert.deepEqual(fired[0].signal.payload, { active: false, lastTypedMs: 1500, source: "browser", surface: "main-composer" });

  S.now = 9000;
  sigApi.context({
    sessionId: "rid-1",
    activity: "idle",
    landmarks: {},
    events: [{
      kind: "user:voice_activity",
      token: "v-on",
      payload: { active: true, stage: "recording", source: "desktop", surface: "companion-messenger", secret: "DROP" }
    }]
  }, { left: 0, top: 0 });
  assert.equal(S.lastBusy, 9000);
  assert.equal(S.nextIdle, 54000);
  assert.deepEqual(fired[1].signal.payload, { active: true, stage: "recording", source: "desktop", surface: "companion-messenger" });
});

test("state-machine handles in-place S.state.input mutation, protects companion-messenger from main-frame idle, resets seq on detach, and emits direct events", async () => {
  const f = createStateMachineFixture({
    onEventResult(event) {
      if (event.kind === "user:voice_activity" && event.payload?.active) {
        return { intent: { id: "voice-on", expression: "curious", priority: 20 }, fallback: false };
      }
      return { intent: null, fallback: false };
    }
  });
  f.S.state = {
    activity: "idle",
    input: {
      voice: { active: false, stage: "idle", source: "none", surface: "none" },
      typing: { active: true, lastTypedMs: 1000, source: "browser", surface: "main-composer" }
    }
  };
  assert.equal(f.wrap.ctx().input.typing.active, true);
  f.S.state.input.typing.active = false;
  assert.equal(f.wrap.ctx().input.typing.active, false);

  f.stateMachine.reportInput({ typing: { active: true, lastTypedMs: 2000, source: "browser", surface: "companion-messenger" } });
  f.S.state.input.typing = { active: false, lastTypedMs: 2100, source: "browser", surface: "main-composer" };
  assert.equal(f.wrap.ctx().input.typing.active, true);
  assert.equal(f.wrap.ctx().input.typing.surface, "companion-messenger");

  f.stateMachine.reportInput({ typing: { active: false, lastTypedMs: 2200, source: "browser", surface: "companion-messenger" } });
  assert.equal(f.wrap.ctx().input.typing.active, false);

  f.stateMachine.reportInput({ voice: { active: true, stage: "recording", source: "desktop", surface: "whiteboard" } });
  assert.equal(f.wrap.ctx().input.voice.active, true);
  f.stateMachine.detach();
  f.S.state = { activity: "idle" };
  assert.equal(f.wrap.ctx().input.voice.active, false);

  const S2 = {
    activeRid: "rid-2",
    model: { id: "p1", stateMachine: { missing: true, bytes: 0 } },
    posture: { activity: "idle" },
    state: { activity: "idle" },
    guards: {},
    now: 5000,
    lastBusy: 100,
    nextIdle: 45100,
    runner: {
      cue() {},
      fire(kind, _now, _g, sig) { f.firedOriginal.push({ kind, sig }); },
      reset() {},
      clear() {},
    }
  };
  f.stateMachine.attach(S2, S2.model);
  f.stateMachine.reportInput({ voice: { active: true, stage: "recording", source: "desktop", surface: "whiteboard" } }, { emit: true });
  assert.equal(S2.lastBusy, 5000);
  assert.equal(S2.nextIdle, 50000);
  assert.equal(f.firedOriginal.at(-1).kind, "user:voice_activity");
  S2.now = 7000;
  f.stateMachine.reportInput({ voice: { active: false, stage: "idle", source: "desktop", surface: "whiteboard" } }, { emit: true });
  assert.equal(S2.lastBusy, 5000, "off-edge via reportInput({ emit: true }) must not refresh lastBusy");
  const off = { active: false, stage: "idle", source: "desktop", surface: "whiteboard" };
  const count = f.firedOriginal.length;
  f.stateMachine.reportInput({ voice: off }, { emit: true, events: [{ kind: "user:voice_activity", payload: off }] });
  assert.equal(f.firedOriginal.length, count, "duplicate off-edge from frame hide must be suppressed");
  f.stateMachine.detach();
  f.wrap.unwrap();
});

for (const compact of [false, true]) for (const reset of ["empty", "blur", "ime-blur", "ime-empty", "editable"]) {
  test(`typing reset ${reset}, compact=${compact}: one off-edge and no late timer`, () => {
    const h = createRelayRuntime({ compact, compactOnly: compact });
    const target = makeTarget({ closestSelectors: ["#composer"] });
    target.value = "PRIVATE";
    if (reset === "editable") {
      delete target.value;
      target.isContentEditable = true;
      target.textContent = "PRIVATE";
    }
    const ime = reset.startsWith("ime");
    h.emitDoc(ime ? "compositionstart" : "input", { target });
    h.timers.advanceBy(300);
    const posts = compact ? h.compactPosts : h.posts;
    assert.equal(posts.at(-1).input.typing.active, true);
    if (reset.includes("blur")) h.emitDoc("focusout", { target });
    else {
      if (reset === "editable") target.textContent = "";
      else target.value = "";
      h.emitDoc(ime ? "compositionend" : "input", { target });
    }
    assert.equal(posts.at(-1).input.typing.active, false, "reset publishes immediately");
    const f = createStateMachineFixture();
    f.S.state = posts.at(-1);
    assert.equal(f.wrap.ctx().input.typing.active, false);
    assert.equal(f.wrap.ctx().ui.composerTyping, false);
    h.timers.advanceBy(3000);
    const edges = posts.flatMap(p => p.events || []).filter(e => e.kind === "user:typing_activity");
    assert.deepEqual(edges.map(e => e.payload.active), [true, false]);
    assert.ok(!JSON.stringify(posts).includes("PRIVATE"));
    f.wrap.unwrap();
    h.dispose();
  });
}
