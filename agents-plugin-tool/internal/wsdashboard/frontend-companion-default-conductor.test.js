const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { loadCompanion } = require("./testdata/companion-vrm-test-support.cjs");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const source = name => readAssetSource("wsdashboard", "dashboard-companion-" + name + ".js");
const moduleUrl = name => pathToFileURL(path.join(__dirname, "../../frontend/src", name + ".ts")).href;
const flush = () => new Promise(resolve => setImmediate(resolve));
const plain = value => JSON.parse(JSON.stringify(value));
const DEFAULT = "export function update() {} // default";
const PACK = "export function update() {} // pack";
const response = (status, text) => ({ ok: status === 200, status,
  headers: { get: key => key === "X-Companion-Script-Digest" ? "default-rev" : null }, text: async () => text });

async function fixture(t, options = {}) {
  const lib = await import(moduleUrl("companion-state-machine"));
  const hosts = [], requests = [], reports = [], channels = [], flags = [], applied = [], classic = [], spawns = [], memoryRequests = [], frames = [];
  let channelHandler, switchCallback, markCallback;
  let now = 0, nextTimerId = 1, packLoadSeq = 0;
  const fakeTimers = new Map();
  const timerGlobals = options.manualTimers ? {
    setTimeout(fn, ms) {
      const id = nextTimerId++;
      fakeTimers.set(id, { at: now + Math.max(0, Number(ms) || 0), fn });
      return id;
    },
    clearTimeout(id) { fakeTimers.delete(id); },
  } : {};
  const storage = new Map(options.builtin ? [["ws.companion.stateMachine.builtin.pack", "1"]] : []);
  const { C, context } = loadCompanion({ ...timerGlobals, performance: { now: () => now }, fetch: async (url, init) => {
    // The memory bootstrap shares this fetch; answer it empty (404) outside
    // the script-request accounting below (it is not a script fetch).
    if (String(url).includes("/state-machine/memory")) {
      const call = { url: String(url), init };
      memoryRequests.push(call);
      if (options.memoryHandler) return options.memoryHandler(call.url, init, memoryRequests.length);
      return response(404, "");
    }
    requests.push(url);
    if (url.includes("/default-pack/")) {
      if (options.defaultFetchGate) await options.defaultFetchGate();
      const status = typeof options.defaultHTTP === "function" ? options.defaultHTTP(requests.filter(u => u.includes("/default-pack/")).length) : (options.defaultHTTP || 200);
      return response(status, DEFAULT);
    }
    const status = typeof options.packHTTP === "function" ? options.packHTTP(requests.filter(u => !u.includes("/default-pack/")).length) : (options.packHTTP || 200);
    return response(status, PACK);
  } });
  for (const name of ["vrm-clip", "clip-v2"]) vm.runInContext(source(name), context);
  context.CustomEvent = function (type, init) { this.type = type; this.detail = init.detail; };
  context.window.dispatchEvent = event => { reports.push(plain(event.detail)); };
  context.window.localStorage = { getItem: key => storage.get(key), setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k) };
  context.BroadcastChannel = class {
    addEventListener(_name, fn) { channelHandler = fn; }
    postMessage(message) { channels.push(plain(message)); }
  };
  // capture: the real frontend capture ring wraps this context's console, as on the dashboard shell.
  const warnings = [];
  if (options.capture) {
    const quiet = { warn: (...args) => warnings.push(args.join(" ")), error() {}, debug() {}, log() {} };
    context.console = quiet;
    context.window.console = quiet;
    context.window.addEventListener = () => {};
    context.document = { addEventListener() {}, visibilityState: "visible", hasFocus: () => true };
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-frontend-capture.js"), "utf8"), context);
  }
  function sandbox(hostOptions = {}) {
    let diagnostic, mixer, swap, spec, disposed = false, tickStopped = false;
    // Model host.ts bridge parking: load consumes the slot's parked frame
    // (or creates one), dispose parks a responsive frame back into the
    // slot with its generation floor, and the slot owner may remove it.
    const bridgeSlot = hostOptions.bridgeSlot;
    let frame = null, bridgeReady = false, generation = 0, ownGeneration = 0;
    function ensureFrame() {
      if (frame) return frame;
      if (bridgeSlot?.frame) {
        frame = bridgeSlot.frame;
        bridgeSlot.frame = undefined;
        api.reusedFrame = true;
      } else {
        frame = { removed: false, remove() { this.removed = true; } };
        frames.push(frame);
      }
      return frame;
    }
    const events = [];
    const api = {
      events, loads: [], contexts: [], commitMemory: hostOptions.commitMemory, hostOptions,
      frame: null, generation: 0, reusedFrame: false, packLoadSeq: 0,
      onDiagnostic(fn) { diagnostic = fn; return () => {}; },
      onMixerState(fn) { mixer = fn; return () => {}; },
      onSwapLaptop(fn) { swap = fn; return () => {}; },
      contract: () => {
        const legacy = typeof options.legacy === "function" ? options.legacy(api.packLoadSeq) : options.legacy;
        return spec?.scriptText === PACK && legacy ? "legacy" : "update";
      },
      isUpdateActive: () => !disposed,
      state: () => ({ status: "active" }),
      queueEvent(event) { assert.equal(disposed, false); events.push(plain(event)); },
      setPaused(value) { api.paused = value; },
      async load(next) {
        spec = next; api.loads.push(next);
        ensureFrame();
        bridgeReady = true;
        generation = bridgeSlot ? (bridgeSlot.lastGeneration || 0) + 1 : ++ownGeneration;
        if (bridgeSlot) bridgeSlot.lastGeneration = generation;
        api.frame = frame;
        api.generation = generation;
        if (next.scriptText === PACK) api.packLoadSeq = ++packLoadSeq;
        if (next.scriptText === DEFAULT && options.defaultLoadGate) await options.defaultLoadGate(next, api.loads.length);
        if (next.scriptText === PACK && options.packLoadGate) await options.packLoadGate(next, api.loads.length);
        const throwDefault = typeof options.defaultLoadThrow === "function"
          ? options.defaultLoadThrow(next, api.loads.length) : options.defaultLoadThrow;
        if (next.scriptText === DEFAULT && throwDefault) {
          throw throwDefault instanceof Error ? throwDefault : new Error(typeof throwDefault === "string" ? throwDefault : "default load threw");
        }
        const throwPack = typeof options.packLoadThrow === "function"
          ? options.packLoadThrow(next, api.loads.length) : options.packLoadThrow;
        if (next.scriptText === PACK && throwPack) {
          throw throwPack instanceof Error ? throwPack : new Error(typeof throwPack === "string" ? throwPack : "pack load threw");
        }
        const failDefault = typeof options.defaultLoadFail === "function"
          ? options.defaultLoadFail(next, api.loads.length)
          : options.defaultLoadFail;
        const failPack = typeof options.packLoadFail === "function"
          ? options.packLoadFail(next, api.loads.length)
          : options.packLoadFail;
        if (next.scriptText === DEFAULT && failDefault) {
          return typeof failDefault === "object" ? failDefault : { status: "fallback", reason: "load failed" };
        }
        if (next.scriptText === PACK && failPack) {
          return typeof failPack === "object" ? failPack : { status: "fallback", reason: "load failed" };
        }
        return { status: "active" };
      },
      startUpdateTicker(ctx) { api.contexts.push(ctx); return () => { tickStopped = true; }; },
      dispose() {
        if (disposed) return;
        disposed = true;
        if (frame) {
          if (bridgeSlot && bridgeReady && !frame.removed) {
            bridgeSlot.frame = frame;
            bridgeSlot.lastGeneration = Math.max(bridgeSlot.lastGeneration || 0, generation);
          } else frame.remove();
          frame = null;
        }
      },
      get disposed() { return disposed; }, get stopped() { return tickStopped; },
      emit: value => mixer(value), diagnostic: value => diagnostic(value), swap: epoch => swap(epoch),
    };
    hosts.push(api);
    return api;
  }
  context.testLib = { ...lib, createSandboxHost: sandbox, bindLiveProducers: () => () => {} };
  vm.runInContext(source("state-machine").replace('import("/s/companion-state-machine.mjs")', "Promise.resolve(testLib)"), context);
  const engine = await import(moduleUrl("companion-clip-v2"));
  const clipMixer = engine.createLayeredClipMixer(async () => { throw Error("no clips requested"); }, { onSpawn: value => spawns.push(value) });
  let resets = 0, retryMixerCalls = 0, latestBreakout = -Infinity;
  const breakouts = [];
  const pack = { id: "pack", rev: "r1", renderer: "vrm", manifest: { clips_v2: { actions: [{ key: "custom" }] } },
    ...(options.missing ? { stateMachine: { bytes: 0, missing: true } } : options.noScript ? {} : { stateMachine: { bytes: 1 } }) };
  const runner = C.scenarioRunner();
  runner.fire = kind => classic.push(kind);
  const S = { model: pack, runner, now: 10, posture: { activity: "idle" }, doc: { hidden: false }, vrmRailVisible: true,
    node: { dataset: {} }, cancel: new AbortController(), rig: {
      setUpdatePathActive: value => flags.push(value),
      setMixerState(value) {
        applied.push(value);
        if (!value) { clipMixer.resetSpawnDedupe(); return; }
        clipMixer.setState(value);
        if (value.breakout && value.breakout.seq > latestBreakout) {
          latestBreakout = value.breakout.seq; breakouts.push(value.breakout.seq);
        }
      },
      resetBreakoutDedupe() { resets++; latestBreakout = -Infinity; },
      retryClipMixer() { retryMixerCalls++; return true; },
      clearSpawns() {}, setSessionSwitchCallback(fn) { switchCallback = fn; },
      setClipMarkCallback(fn) { markCallback = fn; }, getCoLeadState: () => null, commitLaptopSwap() {},
    } };
  t.after(() => { C.stateMachine.detach(); clipMixer.stop(true); });
  function attach(next = pack) { S.model = next; C.stateMachine.attach(S, next); }
  async function settled() { await flush(); await flush(); }
  async function advance(ms) {
    const target = now + ms;
    for (;;) {
      const due = [...fakeTimers.entries()].filter(([, entry]) => entry.at <= target)
        .sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0];
      if (!due) break;
      fakeTimers.delete(due[0]);
      now = due[1].at;
      due[1].fn();
      await settled();
    }
    now = target;
  }
  attach();
  await settled();
  return { C, S, pack, hosts, requests, reports, channels, flags, applied, classic, spawns, breakouts, warnings, context, memoryRequests, frames,
    liveFrameCount: () => frames.filter(frame => !frame.removed).length,
    attach, settled, advance, timerCount: () => fakeTimers.size,
    pendingTimerCallbacks: () => [...fakeTimers.values()].map(entry => entry.fn),
    broadcast: data => channelHandler({ data }),
    get resets() { return resets; },
    get retryMixerCalls() { return retryMixerCalls; },
    script: etag => channelHandler({ data: { type: "script", packId: pack.id, etag } }),
    marks: () => markCallback, switches: () => switchCallback };
}

for (const [label, options, status] of [
  ["legacy contract", { legacy: true, manualTimers: true }, "active"],
  ["fetch failure", { packHTTP: 404, manualTimers: true }, "fallback"],
  ["load failure", { packLoadFail: true, manualTimers: true }, "fallback"],
  ["declared missing script", { missing: true }, "none"],
  ["never-loaded script", { noScript: true }, "none"],
  ["builtin preference", { builtin: true }, "builtin"],
]) test(label + " runs the default conductor against the pack catalog", async t => {
  const f = await fixture(t, options);
  await f.advance(300); // inter-generation quiet before the replacement default host
  const active = f.hosts.find(h => !h.disposed);
  assert.equal(active.loads.at(-1).scriptText, DEFAULT);
  assert.equal(active.loads.at(-1).etag, "default-rev");
  assert.ok(active.loads.at(-1).ctx.catalog.clips.includes("custom"));
  assert.equal(f.C.stateMachine.status().status, status);
  assert.equal(f.C.stateMachine.isUpdateActive(), true);
  f.S.runner.fire("ask.open", 10);
  assert.equal(active.events.at(-1).kind, "lead:permission_wait");
  assert.deepEqual(f.classic, []);
  assert.ok(f.channels.some(m => m.type === "status" && m.status === status));
  f.attach({ ...f.pack, id: "next" });
  await f.settled();
  assert.equal(f.requests.filter(u => u.includes("/default-pack/")).length, 1, "page caches script by digest");
});

test("legacy contract pack hands off to the default conductor immediately on its parked bridge frame, and a script revision reclaims the pack on the same frame", async t => {
  const f = await fixture(t, { legacy: seq => seq === 1, manualTimers: true });
  const sm = f.C.stateMachine;
  // No clock advance: a normal handoff owes no 300ms quiet wait.
  assert.equal(f.hosts.length, 2, "default host replaces the legacy host without waiting");
  const [legacyHost, defaultHost] = f.hosts;
  assert.equal(legacyHost.loads.at(-1).scriptText, PACK);
  assert.equal(legacyHost.contract(), "legacy");
  assert.equal(legacyHost.disposed, true);
  assert.equal(defaultHost.loads.at(-1).scriptText, DEFAULT);
  assert.equal(sm.status().status, "active");
  assert.equal(sm.diagnostics().attachment.mode, "default");
  assert.equal(sm.diagnostics().attachment.packFailed, false, "legacy detection never latches a pack failure");
  assert.equal(sm.diagnostics().attachment.recoveryCount, 0, "legacy detection consumes no backoff budget");
  assert.equal(f.timerCount(), 0, "no quiet or recovery timer is armed");
  assert.equal(defaultHost.frame, legacyHost.frame, "default host reuses the disposed legacy host's parked frame");
  assert.equal(defaultHost.reusedFrame, true);
  assert.ok(defaultHost.generation > legacyHost.generation, "generation stays monotonic across the slot transfer");
  assert.notEqual(defaultHost.hostOptions.bridgeSlot, legacyHost.hostOptions.bridgeSlot);
  assert.equal(legacyHost.hostOptions.bridgeSlot.frame, undefined, "source slot no longer parks the transferred frame");
  assert.equal(defaultHost.hostOptions.bridgeSlot.frame, undefined, "target slot is consumed by its live host");
  assert.equal(f.liveFrameCount(), 1, "exactly one conductor frame");
  await f.advance(60_000);
  assert.equal(f.hosts.length, 2, "no automatic pack retry is scheduled for a legacy script");
  assert.equal(f.timerCount(), 0);
  // A script revision from the default conductor re-attempts the pack and
  // reuses the same single frame instead of stranding the default's.
  f.script("r2");
  await f.settled();
  assert.equal(f.hosts.length, 3);
  const revised = f.hosts.at(-1);
  assert.equal(defaultHost.disposed, true);
  assert.equal(revised.loads.at(-1).scriptText, PACK);
  assert.equal(revised.contract(), "update");
  assert.equal(sm.status().status, "active");
  assert.equal(revised.frame, legacyHost.frame, "pack host reuses the same parked frame after the revision");
  assert.equal(revised.reusedFrame, true);
  assert.ok(revised.generation > defaultHost.generation, "generation stays monotonic back to the pack");
  assert.equal(f.liveFrameCount(), 1, "the revision strands no idle extra frame");
});

test("recoverable pack failure keeps the quiet delay and recovery charges while reusing one bridge frame in both directions", async t => {
  let packLoads = 0;
  const f = await fixture(t, {
    manualTimers: true,
    packLoadFail: () => (++packLoads === 1 ? { status: "fallback", reason: "bridge timeout", recoverable: true } : false),
  });
  const sm = f.C.stateMachine;
  assert.equal(f.hosts.length, 1, "real faults keep the 300ms inter-generation quiet");
  await f.advance(299);
  assert.equal(f.hosts.length, 1, "still quiet at 299ms");
  await f.advance(1);
  assert.equal(f.hosts.length, 2);
  const [packHost, defaultHost] = f.hosts;
  assert.equal(defaultHost.loads.at(-1).scriptText, DEFAULT);
  assert.equal(sm.status().status, "fallback");
  assert.equal(sm.diagnostics().attachment.recoveryCount, 1, "the real fault still spends the first backoff step");
  assert.equal(defaultHost.frame, packHost.frame, "fault replacement reuses the parked frame");
  assert.ok(defaultHost.generation > packHost.generation);
  assert.equal(f.liveFrameCount(), 1);
  await f.advance(1000);
  assert.equal(f.hosts.length, 3, "scheduled recovery restarts the pack at 1s");
  const recovered = f.hosts.at(-1);
  assert.equal(defaultHost.disposed, true);
  assert.equal(recovered.loads.at(-1).scriptText, PACK);
  assert.equal(sm.status().status, "active");
  assert.equal(recovered.frame, packHost.frame, "default-to-pack recovery reuses the same frame");
  assert.equal(recovered.reusedFrame, true);
  assert.ok(recovered.generation > defaultHost.generation, "generation stays monotonic across recovery");
  assert.equal(f.liveFrameCount(), 1, "recovery strands no idle extra frame");
  assert.equal(f.timerCount(), 0);
});

test("reversible fallback keeps two live conductor frames, reclaim removes the parked fallback frame, and detach removes every frame", async t => {
  const f = await fixture(t, { manualTimers: true });
  const primary = f.hosts[0];
  primary.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2);
  const fallback = f.hosts[1];
  assert.equal(primary.disposed, false, "the primary stays live beside the fallback");
  assert.equal(fallback.disposed, false);
  assert.notEqual(fallback.frame, primary.frame, "a live primary frame is never shared with the fallback");
  assert.equal(fallback.reusedFrame, false);
  assert.equal(f.liveFrameCount(), 2, "two-live reversible hosts keep two frames");
  primary.emit({ base: null, expression: "happy" });
  assert.equal(fallback.disposed, true);
  assert.equal(fallback.frame.removed, true, "reclaim removes the parked fallback frame instead of stranding it");
  assert.equal(primary.frame.removed, false);
  assert.equal(f.liveFrameCount(), 1);
  primary.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 3);
  assert.equal(f.liveFrameCount(), 2, "a later reversible handoff gets its own second frame again");
  f.C.stateMachine.detach();
  assert.equal(f.liveFrameCount(), 0, "detach tears down every parked frame");
});

for (const options of [
  { defaultLoadFail: true },
  { defaultLoadFail: { status: "fallback", reason: "syntax", recoverable: false } },
])
test("non-recoverable default-conductor failure leaves one static fallback and never retries automatically", async t => {
  const f = await fixture(t, { missing: true, manualTimers: true, ...options });
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 1);
  assertStaticStage(f);
  assert.equal(f.C.stateMachine.recoveryState(), "permanent");
  const count = f.hosts.length;
  // A manual retry is the one explicit reset that may try again; it fails
  // deterministically again and schedules no automatic retry.
  f.C.stateMachine.retry("pack");
  await f.settled();
  assert.equal(f.hosts.length, count + 1, "manual reset makes one fresh attempt");
  assertStaticStage(f);
  assert.equal(f.C.stateMachine.recoveryState(), "permanent");
  f.S.runner.fire("session.error", 10);
  await f.advance(60_000);
  assert.equal(f.hosts.length, count + 1, "no automatic retries after a deterministic failure");
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 2);
  assert.equal(f.timerCount(), 0);
  assert.deepEqual(f.classic, ["session.error"], "the classic runner plays scenarios while static");
  assertStaticStage(f);
});

// assertStaticStage: a static fallback yields the stage. No mixer state may
// remain on the stage or the rig (a null base would still read as
// script-owned in the avatar and suppress the idle sentinel and legacy VRMA).
function assertStaticStage(f) {
  const sm = f.C.stateMachine;
  assert.equal(f.S.mixerState, null, "stage mixer state is cleared");
  assert.equal(f.applied.at(-1), null, "rig mixer state is cleared");
  assert.equal(f.flags.at(-1), false, "rig update path is inactive");
  assert.equal(sm.isUpdateActive(), false, "update authority is yielded");
  assert.equal(sm.scriptOwnsBase(f.S, null), false);
  const passive = { expression: "happy", pose: "lean" };
  assert.equal(sm.composeBeat(f.S, passive, null), passive, "classic beats pass through untouched");
  assert.equal(sm.diagnostics().attachment.mode, "static");
  assert.equal(sm.diagnostics().attachment.updateAuthority, false);
}

test("static fallback after exhausted recovery yields the stage, warns into the capture ring, and a restart reclaims it", async t => {
  let loads = 0;
  const f = await fixture(t, {
    missing: true, manualTimers: true, capture: true,
    defaultLoadFail: () => (++loads <= 5 ? { status: "fallback", reason: "startup timeout", recoverable: true } : false),
  });
  const sm = f.C.stateMachine;
  assertStaticStage(f);
  assert.equal(sm.diagnostics().attachment.recoveryPending, true);
  await f.advance(1000);
  await f.advance(4000);
  await f.advance(15000);
  await f.advance(60000);
  assert.equal(f.hosts.length, 5);
  assert.equal(f.timerCount(), 1, "recovery budget exhausted; the auto-wake timer alone remains");
  assertStaticStage(f);
  assert.equal(sm.recoveryState(), "locked");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true, "locked pill stays while the wake is pending");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4, "one charge per actual restart attempt");
  assert.equal(sm.diagnostics().attachment.recoveryWindowMax, 12);
  const diag = sm.diagnostics();
  assert.equal(diag.attachment.recoveryCount, 4);
  assert.equal(diag.attachment.recoveryPending, false);
  assert.equal(diag.attachment.defaultFailed, true);
  assert.equal(diag.attachment.failureReason, "startup timeout");
  assert.match(diag.lastFault.kind, /recovery exhausted/);
  assert.equal(diag.lastFault.message, "startup timeout");
  f.S.runner.fire("ask.open", 10);
  assert.deepEqual(f.classic, ["ask.open"]);

  // Every fallback step reached console.warn, so the capture ring records it for console.json.
  const ring = f.context.window.WsFrontendLog.snapshot().entries.filter(e => e.kind === "console.warn");
  assert.equal(ring.length, f.warnings.length);
  assert.match(ring[0].msg, /static fallback, retry 1\/4: startup timeout/);
  assert.match(ring[1].msg, /static fallback, retry 2\/4: startup timeout/);
  assert.match(ring.at(-1).msg, /static fallback, recovery exhausted: startup timeout/);

  // The dump collector snapshots the same status and diagnostics without throwing.
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-frontend-dump-collect.js"), "utf8"), f.context);
  const dumped = plain(f.context.window.WsDumpCollect.companionOf(f.context.window));
  assert.equal(dumped.status.status, "fallback");
  assert.equal(dumped.updateActive, false);
  assert.equal(dumped.diagnostics.attachment.mode, "static");
  assert.equal(dumped.diagnostics.attachment.recoveryCount, 4);
  assert.match(dumped.diagnostics.lastFault.kind, /recovery exhausted/);

  // A manual retry of a transient failure restarts the conductor and reclaims the stage.
  sm.retry("pack");
  await f.settled();
  assert.equal(f.hosts.length, 6);
  assert.equal(sm.isUpdateActive(), true, "restart re-enables update authority");
  assert.equal(f.flags.at(-1), true);
  f.hosts.at(-1).diagnostic({ kind: "strike", message: "update ran 40 ms (strike 1/3)" });
  assert.match(f.warnings.at(-1), /strike: update ran 40 ms/);
  f.hosts.at(-1).emit({ base: null, expression: "relaxed" });
  assert.equal(f.S.mixerState.expression, "relaxed");
  assert.equal(sm.scriptOwnsBase(f.S, null), true);
  f.S.runner.fire("ask.open", 10);
  assert.deepEqual(f.classic, ["ask.open"], "the restarted conductor owns runner events again");
  assert.equal(f.hosts.at(-1).events.at(-1).kind, "lead:permission_wait");
});

test("re-attaching a pack whose script failed starts a fresh attachment that retries the pack", async t => {
  const f = await fixture(t, { manualTimers: true,
    packLoadFail: { status: "fallback", reason: "syntax error", recoverable: false } });
  await f.advance(300);
  const sm = f.C.stateMachine;
  assert.equal(sm.diagnostics().attachment.packFailed, true);
  assert.equal(sm.diagnostics().attachment.mode, "default");
  const packFetches = () => f.requests.filter(u => !u.includes("/default-pack/")).length;
  const before = packFetches();
  f.attach({ ...f.pack });
  await f.settled();
  await f.advance(300);
  assert.equal(packFetches(), before + 1, "a fresh attachment fetches the pack script again");
  assert.equal(sm.diagnostics().attachment.packFailed, true, "the same broken script fails again");
  f.attach({ ...f.pack, id: "other" });
  await f.settled();
  assert.equal(sm.diagnostics().attachment.packId, "other");
  assert.equal(sm.isUpdateActive(), true);
});

test("rejected default fetch is evicted so recovery retry or subsequent attach re-fetches and recovers", async t => {
  // Recovery retry at 1s re-fetches after HTTP 500 eviction and activates the default conductor.
  const f = await fixture(t, {
    missing: true, manualTimers: true,
    defaultHTTP: n => (n === 1 ? 500 : 200),
  });
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 1);
  assert.equal(f.requests.filter(u => u.includes("/default-pack/")).length, 1);
  await f.advance(999);
  assert.equal(f.requests.filter(u => u.includes("/default-pack/")).length, 1);
  await f.advance(1);
  assert.equal(f.requests.filter(u => u.includes("/default-pack/")).length, 2, "evicted promise re-fetches at 1s");
  assert.equal(f.C.stateMachine.status().status, "none");
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  assert.equal(f.S.mixerState.expression, "happy");
  assert.equal(f.timerCount(), 1, "only the 30s healthy-reset timer remains armed");

  // Subsequent attach also re-fetches cleanly after a rejected default fetch.
  const f2 = await fixture(t, {
    missing: true, manualTimers: true,
    defaultHTTP: n => (n === 1 ? 500 : 200),
  });
  assert.equal(f2.requests.filter(u => u.includes("/default-pack/")).length, 1);
  f2.attach({ ...f2.pack, id: "next" });
  await f2.settled();
  assert.equal(f2.requests.filter(u => u.includes("/default-pack/")).length, 2);
  assert.equal(f2.C.stateMachine.status().status, "none");
  assert.equal(f2.timerCount(), 0);
});

test("recoverable default-conductor failures run bounded 1s/4s/15s/60s four recovery retries and stop", async t => {
  // Always failing with recoverable: true -> initial + 1s + 4s + 15s + 60s retries = 5 attempts.
  const f = await fixture(t, {
    missing: true, manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "startup timeout", recoverable: true },
  });
  assert.equal(f.hosts.length, 1);
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 1);
  await f.advance(999);
  assert.equal(f.hosts.length, 1);
  await f.advance(1);
  assert.equal(f.hosts.length, 2, "first recovery retry runs at 1s");
  await f.advance(3999);
  assert.equal(f.hosts.length, 2);
  await f.advance(1);
  assert.equal(f.hosts.length, 3, "second recovery retry runs at +4s");
  await f.advance(14999);
  assert.equal(f.hosts.length, 3);
  await f.advance(1);
  assert.equal(f.hosts.length, 4, "third recovery retry runs at +15s");
  await f.advance(59999);
  assert.equal(f.hosts.length, 4);
  await f.advance(1);
  assert.equal(f.hosts.length, 5, "fourth recovery retry runs at +60s");
  await f.advance(60_000);
  assert.equal(f.hosts.length, 5, "bounded to four recovery retries");
  assert.equal(f.timerCount(), 1, "only the auto-wake timer remains");
  assert.equal(f.C.stateMachine.recoveryState(), "locked");
  assert.equal(f.C.stateMachine.diagnostics().attachment.autoWakePending, true);
  // The wake fires at lastAttempt + 120s, resets the backoff index, and
  // makes exactly one fresh attempt (which re-arms the 1s retry).
  await f.advance(59_999);
  assert.equal(f.hosts.length, 5, "wake has not fired before its cooldown");
  await f.advance(1);
  assert.equal(f.hosts.length, 6, "auto-wake made one fresh attempt");
  assert.equal(f.C.stateMachine.diagnostics().attachment.autoWakePending, false);
  assert.equal(f.C.stateMachine.diagnostics().attachment.recoveryPending, true, "the failed wake attempt armed the 1s retry");
  assert.equal(f.C.stateMachine.diagnostics().attachment.recoveryCount, 1);

  // Runtime diagnostic fallback with recoverable: true recovers on 2nd retry (+4s after 1s failure).
  let defaultAttempt = 0;
  const f2 = await fixture(t, {
    missing: true, manualTimers: true,
    defaultLoadFail: () => (++defaultAttempt === 2 ? { status: "fallback", reason: "startup timeout", recoverable: true } : false),
  });
  assert.equal(f2.hosts.length, 1);
  f2.hosts[0].diagnostic({ kind: "fallback", message: "the state machine stalled for 250 ms", recoverable: true });
  await f2.settled();
  assertStaticStage(f2);
  await f2.advance(1000);
  assert.equal(f2.hosts.length, 2, "1s retry attempted and failed recoverably");
  assertStaticStage(f2);
  await f2.advance(4000);
  assert.equal(f2.hosts.length, 3, "4s retry succeeded");
  assert.equal(f2.C.stateMachine.isUpdateActive(), true, "a recovered conductor reclaims update authority");
  f2.hosts.at(-1).emit({ base: null, expression: "relaxed" });
  assert.equal(f2.S.mixerState.expression, "relaxed");

  // Detach cancels any pending recovery timer cleanly.
  const f3 = await fixture(t, { missing: true, manualTimers: true, defaultHTTP: 500 });
  assert.equal(f3.timerCount(), 1);
  f3.C.stateMachine.detach();
  assert.equal(f3.timerCount(), 0);
});

test("recoverable pack failures retry bounded 1s/4s/15s while broken packs stay in fallback during default recovery", async t => {
  // Recoverable pack load failure hands to the default conductor after the
  // 300ms quiet spacing and retries the pack at 1s.
  let packLoads = 0;
  const f = await fixture(t, {
    manualTimers: true,
    packLoadFail: () => (++packLoads === 1 ? { status: "fallback", reason: "bridge timeout", recoverable: true } : false),
  });
  await f.advance(300);
  assert.equal(f.C.stateMachine.status().status, "fallback");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  await f.advance(1000);
  assert.equal(f.C.stateMachine.status().status, "active");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, PACK);
  assert.equal(f.timerCount(), 0);

  // Non-recoverable pack load failure never retries pack; if default fetch fails 500, 1s retry recovers default only.
  const f2 = await fixture(t, {
    manualTimers: true,
    packLoadFail: { status: "fallback", reason: "syntax error", recoverable: false },
    defaultHTTP: n => (n === 1 ? 500 : 200),
  });
  await f2.advance(300);
  const packFetchesBefore = f2.requests.filter(u => !u.includes("/default-pack/")).length;
  assert.equal(f2.C.stateMachine.status().status, "fallback");
  await f2.advance(1000);
  assert.equal(f2.requests.filter(u => !u.includes("/default-pack/")).length, packFetchesBefore, "broken pack is not re-fetched");
  assert.equal(f2.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  assert.equal(f2.C.stateMachine.status().status, "fallback");
  assert.equal(f2.timerCount(), 0);

  // Reversible { fallback: true } keeps live primary intact when secondary default host recovers from HTTP 500.
  const f3 = await fixture(t, {
    manualTimers: true,
    defaultHTTP: n => (n === 1 ? 500 : 200),
  });
  const primary = f3.hosts[0];
  primary.emit({ fallback: true });
  await f3.settled();
  assert.equal(primary.disposed, false);
  await f3.advance(1000);
  assert.equal(primary.disposed, false, "primary remains alive across secondary default recovery");
  assert.equal(f3.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  primary.emit({ base: null, expression: "happy" });
  assert.equal(f3.S.mixerState.expression, "happy");

  // Default conductor emitting healthy MixerState during pending pack recovery must NOT cancel pack retry;
  // the backoff index advances across the revision (no reset on a bare success within 30s).
  let f4PackLoads = 0;
  const f4 = await fixture(t, {
    manualTimers: true,
    packLoadFail: () => (++f4PackLoads === 1 ? { status: "fallback", reason: "bridge timeout", recoverable: true } : false),
  });
  await f4.advance(300);
  assert.equal(f4.C.stateMachine.status().status, "fallback");
  assert.equal(f4.timerCount(), 1);
  // Default-mode primary emits healthy MixerState during pending 1s pack recovery.
  f4.hosts.at(-1).emit({ base: null, expression: "relaxed" });
  assert.equal(f4.S.mixerState.expression, "relaxed");
  assert.equal(f4.timerCount(), 2, "default MixerState must not cancel pending pack load recovery (recovery + healthy timers)");
  await f4.advance(1000);
  assert.equal(f4.C.stateMachine.status().status, "active");
  assert.equal(f4.hosts.at(-1).loads.at(-1).scriptText, PACK);
  assert.equal(f4.timerCount(), 0);

  // Runtime recoverable fallback -> fallbackSandbox default host emits healthy MixerState during pending 4s retry
  // (the 2nd retry; the backoff index was not reset by the 1s success).
  f4.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f4.settled();
  await f4.advance(300);
  assert.equal(f4.C.stateMachine.status().status, "fallback");
  assert.equal(f4.timerCount(), 1);
  f4.hosts.at(-1).emit({ base: null, expression: "blink" });
  assert.equal(f4.S.mixerState.expression, "blink");
  assert.equal(f4.timerCount(), 2, "fallbackSandbox MixerState must not cancel pending pack runtime recovery (recovery + healthy timers)");
  await f4.advance(3999);
  assert.equal(f4.C.stateMachine.status().status, "fallback", "2nd retry waits full 4s (backoff not reset on success)");
  await f4.advance(1);
  assert.equal(f4.C.stateMachine.status().status, "active");
  assert.equal(f4.hosts.at(-1).loads.at(-1).scriptText, PACK);

  // A 3rd recoverable failure in the same revision schedules the 15s retry.
  f4.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f4.settled();
  await f4.advance(300);
  assert.equal(f4.timerCount(), 1, "3rd recovery retry scheduled at 15s");
  await f4.advance(15000);
  assert.equal(f4.C.stateMachine.status().status, "active");
  assert.equal(f4.hosts.at(-1).loads.at(-1).scriptText, PACK);
});

test("manual attachment retry invokes rig.retryClipMixer to clear render fault latch", async t => {
  const f = await fixture(t);
  assert.equal(f.retryMixerCalls, 0);
  f.C.stateMachine.retry("other-pack");
  assert.equal(f.retryMixerCalls, 0);
  f.C.stateMachine.retry("pack");
  await f.settled();
  assert.equal(f.retryMixerCalls, 1);
  assert.equal(f.hosts.length, 2);

  // Even under a permanent default failure, manual retry clears the render
  // fault latch and makes one fresh reset attempt (which fails again here).
  const f2 = await fixture(t, { missing: true, manualTimers: true, defaultLoadFail: true });
  const beforeHosts = f2.hosts.length;
  assert.equal(f2.C.stateMachine.recoveryState(), "permanent");
  f2.C.stateMachine.retry("pack");
  await f2.settled();
  assert.equal(f2.retryMixerCalls, 1);
  assert.equal(f2.hosts.length, beforeHosts + 1, "manual reset restarts even a permanently failed default conductor");
  assert.equal(f2.C.stateMachine.recoveryState(), "permanent");

  // A healthy builtin host is restarted by the same manual reset path.
  const fBuiltin = await fixture(t, { builtin: true });
  const builtinHosts = fBuiltin.hosts.length;
  fBuiltin.C.stateMachine.retry("pack");
  await fBuiltin.settled();
  assert.equal(fBuiltin.retryMixerCalls, 1);
  assert.equal(fBuiltin.hosts.length, builtinHosts + 1);
});

test("manual retry recovers transient default failures (pending timer or exhausted budget) and replenishes the automatic budget", async t => {
  // 1. Pending timer under defaultMode (missing: true) and under prefersBuiltin (builtin: true):
  // manual retry clears the pending timer, makes 1 fresh attempt, succeeds, and leaves no stale timer.
  for (const opts of [{ missing: true }, { builtin: true }]) {
    const f = await fixture(t, {
      ...opts, manualTimers: true,
      defaultHTTP: n => (n === 1 ? 500 : 200),
    });
    assert.equal(f.hosts.length, 1);
    assert.equal(f.timerCount(), 1);
    await f.advance(500);
    assert.equal(f.hosts.length, 1);
    f.C.stateMachine.retry("pack");
    await f.settled();
    assert.equal(f.hosts.length, 2, "manual retry makes 1 fresh attempt immediately");
    assert.equal(f.timerCount(), 0, "pending recovery timer was cleared");
    assert.equal(f.C.stateMachine.status().status, opts.builtin ? "builtin" : "none");
    f.hosts.at(-1).emit({ base: null, expression: "happy" });
    assert.equal(f.S.mixerState.expression, "happy");
    await f.advance(60_000);
    assert.equal(f.hosts.length, 2, "no stale timer fires after manual recovery");
    assert.equal(f.timerCount(), 0);
  }

  // 2. After 4 automatic retries are exhausted, manual retry makes 1 fresh attempt and succeeds.
  let loadAttempt = 0;
  const fExhausted = await fixture(t, {
    missing: true, manualTimers: true,
    defaultLoadFail: () => (++loadAttempt <= 5 ? { status: "fallback", reason: "startup timeout", recoverable: true } : false),
  });
  assert.equal(fExhausted.hosts.length, 1);
  await fExhausted.advance(1000);
  assert.equal(fExhausted.hosts.length, 2);
  await fExhausted.advance(4000);
  assert.equal(fExhausted.hosts.length, 3);
  await fExhausted.advance(15000);
  assert.equal(fExhausted.hosts.length, 4);
  await fExhausted.advance(60000);
  assert.equal(fExhausted.hosts.length, 5);
  assert.equal(fExhausted.timerCount(), 1, "4 auto retries exhausted; wake pending");
  assert.equal(fExhausted.C.stateMachine.diagnostics().attachment.autoWakePending, true);
  assert.equal(fExhausted.C.stateMachine.recoveryState(), "locked");
  fExhausted.C.stateMachine.retry("pack");
  await fExhausted.settled();
  assert.equal(fExhausted.hosts.length, 6, "manual retry makes 1 fresh attempt after exhaustion");
  assert.equal(fExhausted.timerCount(), 0);
  assert.equal(fExhausted.C.stateMachine.recoveryState(), "");
  fExhausted.hosts.at(-1).emit({ base: null, expression: "relaxed" });
  assert.equal(fExhausted.S.mixerState.expression, "relaxed");

  // 3. After 4 auto retries are exhausted, a failing manual retry is a full
  // reset: its transient failure schedules a fresh 1s automatic retry.
  const fPreserve = await fixture(t, {
    builtin: true, manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "startup timeout", recoverable: true },
  });
  await fPreserve.advance(1000);
  await fPreserve.advance(4000);
  await fPreserve.advance(15000);
  await fPreserve.advance(60000);
  assert.equal(fPreserve.hosts.length, 5);
  assert.equal(fPreserve.timerCount(), 1, "wake pending after exhaustion");
  fPreserve.C.stateMachine.retry("pack");
  await fPreserve.settled();
  assert.equal(fPreserve.hosts.length, 6, "manual retry made exactly 1 fresh attempt");
  assert.equal(fPreserve.timerCount(), 1, "full reset replenishes the automatic budget (fresh 1s retry)");
  assert.equal(fPreserve.C.stateMachine.recoveryState(), "", "silent auto-recovery is hidden");
  await fPreserve.advance(1000);
  assert.equal(fPreserve.hosts.length, 7, "the replenished 1s retry runs");

  // 4. Permanent runtime default failure ({ fallback: true }) is revived by
  // the explicit manual reset (and only by it).
  const fPerm = await fixture(t, { missing: true, manualTimers: true });
  assert.equal(fPerm.hosts.length, 1);
  fPerm.hosts[0].emit({ fallback: true });
  await fPerm.settled();
  assert.equal(fPerm.C.stateMachine.status().status, "fallback");
  assert.equal(fPerm.C.stateMachine.recoveryState(), "permanent");
  fPerm.C.stateMachine.retry("pack");
  await fPerm.settled();
  assert.equal(fPerm.hosts.length, 2, "manual reset revives a permanently failed default conductor");
  assert.equal(fPerm.C.stateMachine.recoveryState(), "");
  assert.equal(fPerm.timerCount(), 0);
});

test("runtime fallback fans events to one second host and returns authority with lower seqs", async t => {
  const f = await fixture(t);
  const primary = f.hosts[0];
  const state = (seq, expression) => ({ base: null, expression,
    breakout: { mode: "bleed", target: "rail-alert", seq },
    spawns: [{ id: "cue", kind: "particle", assetId: "mail_new", seq }] });
  primary.emit(state(100, "cry"));
  const initial = f.resets;
  primary.emit({ fallback: true });
  primary.emit({ fallback: true });
  assert.equal(f.hosts.length, 2);
  assert.equal(f.resets, initial + 1);
  await f.settled();
  const fallback = f.hosts[1];
  fallback.emit(state(200, "idle_doze"));
  assert.equal(f.S.mixerState.expression, "idle_doze", "knock classifier sees the effective rig state");
  const primaryEvents = primary.events.length, fallbackEvents = fallback.events.length;
  f.S.runner.fire("mail.recv", 10);
  f.C.stateMachine.reportSignal("alert:fired", { urgency: "alarm" });
  f.marks()("clap", "custom", 0.1, 1);
  f.switches()(true);
  assert.deepEqual(primary.events.slice(primaryEvents), fallback.events.slice(fallbackEvents));
  assert.ok(primary.events.slice(primaryEvents).some(e => e.kind === "clip:mark"));
  f.S.characterHidden = true;
  f.C.stateMachine.syncVisibility(f.S);
  assert.equal(primary.paused, true);
  assert.equal(fallback.paused, true);
  primary.emit(state(1, "happy"));
  assert.equal(fallback.disposed, true);
  assert.equal(fallback.stopped, true);
  assert.equal(f.resets, initial + 2);
  assert.equal(f.S.mixerState.expression, "happy");
  assert.deepEqual(f.breakouts, [100, 200, 1]);
  assert.deepEqual(f.spawns.map(s => s.seq), [100, 200, 1]);
  fallback.emit(state(300, "cry"));
  assert.equal(f.S.mixerState.expression, "happy", "disposed callbacks cannot retake the rig");
  assert.equal(f.C.stateMachine.status().status, "active");
  primary.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 3);
  f.attach({ ...f.pack, id: "next" });
  await f.settled();
  assert.equal(primary.disposed, true);
  assert.equal(f.hosts[2].disposed, true);
  f.hosts.at(-1).emit({ fallback: true });
  await f.settled();
  f.S.cancel.abort();
  assert.ok(f.hosts.every(h => h.disposed));
  assert.equal(f.C.stateMachine.isUpdateActive(), false);
});

test("diagnostic fallback uses the conductor and its own fallback is static once", async t => {
  const f = await fixture(t, { manualTimers: true });
  f.hosts[0].diagnostic({ kind: "fallback", message: "stalled" });
  await f.settled();
  await f.advance(300);
  assert.equal(f.hosts.length, 2);
  const fallback = f.hosts[1];
  fallback.emit({ fallback: true });
  fallback.emit({ fallback: true });
  assert.equal(fallback.disposed, true);
  assertStaticStage(f);
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 1);
  fallback.emit({ base: null, expression: "cry" });
  assertStaticStage(f);
  // The diagnostically faulted primary is dead (hostGone): its ticker was
  // stopped and late mixer states can neither reclaim nor re-hand-off.
  assert.equal(f.hosts[0].stopped, true, "dead primary ticker is stopped");
  f.hosts[0].emit({ base: null, expression: "happy" });
  assertStaticStage(f);
  f.hosts[0].emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "a failed default conductor is never recreated automatically");
  assertStaticStage(f);
  assert.equal(f.timerCount(), 0, "the deterministic diagnostic schedules no recovery");
});

test("dormant missing-script attachment accepts Studio script publication", async t => {
  const f = await fixture(t, { missing: true });
  const fallback = f.hosts[0];
  f.script("studio-rev");
  await f.settled();
  assert.equal(fallback.disposed, true);
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, PACK);
  assert.equal(f.hosts.at(-1).loads.at(-1).etag, "studio-rev");
  assert.equal(f.C.stateMachine.status().status, "active");
});

test("engine preference swaps pack and default-conductor authority", async t => {
  const f = await fixture(t);
  const primary = f.hosts[0], before = f.resets;
  f.C.stateMachine.setBuiltin("pack", true);
  await f.settled();
  const builtin = f.hosts.at(-1);
  assert.equal(primary.disposed, true);
  assert.equal(builtin.loads.at(-1).scriptText, DEFAULT);
  assert.equal(f.C.stateMachine.status().status, "builtin");
  f.C.stateMachine.setBuiltin("pack", false);
  await f.settled();
  assert.equal(builtin.disposed, true);
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, PACK);
  assert.ok(f.resets >= before + 2);
});

// --- Recovery decision matrix (261222 (6546)/(6549)/(6555)-(6557)) ---

test("pending pack recovery is cancelled by a later deterministic default fault and its stale callback is a no-op", async t => {
  let packLoads = 0;
  const f = await fixture(t, { manualTimers: true,
    packLoadFail: () => (++packLoads === 1 ? { status: "fallback", reason: "bridge timeout", recoverable: true } : false) });
  await f.advance(300);
  const sm = f.C.stateMachine;
  assert.equal(sm.status().status, "fallback", "default conductor serves while pack recovery is pending");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  assert.equal(f.timerCount(), 1, "1s pack recovery timer is pending");
  assert.equal(sm.diagnostics().attachment.recoveryPending, true);
  const [staleTimer] = f.pendingTimerCallbacks();
  assert.equal(typeof staleTimer, "function");
  const packFetches = () => f.requests.filter(u => !u.includes("/default-pack/")).length;
  const fetchesBeforeFault = packFetches();
  // The serving default conductor now fails deterministically (manual-only):
  // a default-mode script-requested fallback is a permanent fault.
  f.hosts.at(-1).emit({ fallback: true });
  await f.settled();
  assertStaticStage(f);
  assert.equal(sm.recoveryState(), "permanent");
  assert.equal(sm.diagnostics().attachment.defaultPermanentFailure, true);
  assert.equal(f.timerCount(), 0, "static fallback cancels the pending pack recovery timer");
  const hostsAfterFault = f.hosts.length;
  staleTimer();
  await f.settled();
  assert.equal(f.hosts.length, hostsAfterFault, "forced stale pack-recovery callback must not resurrect a permanently locked conductor");
  assertStaticStage(f);
  assert.equal(sm.recoveryState(), "permanent");
  await f.advance(60_000);
  assert.equal(f.hosts.length, hostsAfterFault, "no automatic retry after the deterministic fault");
  assert.equal(packFetches(), fetchesBeforeFault, "the pack is not re-fetched by the stale timer");
  assert.equal(f.timerCount(), 0);
});

test("manual and Settings-channel resets cancel pending pack recovery and stale-host callbacks cannot retake a replacement", async t => {
  let packLoads = 0;
  const f = await fixture(t, { manualTimers: true,
    packLoadFail: () => (++packLoads === 1 ? { status: "fallback", reason: "bridge timeout", recoverable: true } : false) });
  await f.advance(300);
  assert.equal(f.C.stateMachine.status().status, "fallback");
  assert.equal(f.timerCount(), 1, "pack recovery pending");
  const staleDefault = f.hosts.at(-1);
  const [staleTimer] = f.pendingTimerCallbacks();
  f.broadcast({ type: "retry", packId: "pack" });
  await f.settled();
  const replacement = f.hosts.at(-1);
  assert.notEqual(replacement, staleDefault);
  assert.equal(replacement.loads.at(-1).scriptText, PACK, "Settings retry restarts the pack conductor");
  assert.equal(f.C.stateMachine.status().status, "active");
  assert.equal(f.timerCount(), 0, "pending pack recovery was cancelled by the reset");
  const hostsAfterReset = f.hosts.length;
  staleTimer();
  staleDefault.emit({ base: null, expression: "cry" });
  staleDefault.diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  staleDefault.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, hostsAfterReset, "stale timer and stale-host callbacks spawn nothing");
  assert.equal(replacement.disposed, false, "stale diagnostic cannot kill the replacement");
  assert.equal(f.C.stateMachine.isUpdateActive(), true);
  assert.notEqual(f.S.mixerState?.expression, "cry", "stale host cannot retake the rig");

  let defaultLoads = 0;
  const f2 = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: () => (++defaultLoads === 1 ? { status: "fallback", reason: "syntax error", recoverable: false } : false) });
  assert.equal(f2.C.stateMachine.recoveryState(), "permanent");
  const obsolete = f2.hosts.at(-1);
  f2.broadcast({ type: "retry", packId: "pack" });
  await f2.settled();
  const revived = f2.hosts.at(-1);
  assert.notEqual(revived, obsolete);
  assert.equal(revived.loads.at(-1).scriptText, DEFAULT);
  assert.equal(f2.C.stateMachine.isUpdateActive(), true, "Settings retry revives a permanently locked default conductor");
  const hostsAfterRevive = f2.hosts.length;
  obsolete.emit({ base: null, expression: "cry" });
  obsolete.diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  obsolete.emit({ fallback: true });
  await f2.settled();
  assert.equal(f2.hosts.length, hostsAfterRevive);
  assert.equal(revived.disposed, false);
  assert.equal(f2.S.mixerState?.expression, "idle", "only the replacement authority owns the stage");
  revived.emit({ base: null, expression: "happy" });
  assert.equal(f2.S.mixerState.expression, "happy", "the replacement host still applies clean state");
});

test("script-requested handoff is immediate and consumes no recovery budget, a faulted primary waits 300ms, and a reset during quiet cancels the stale fallback", async t => {
  const f = await fixture(t, { manualTimers: true });
  const sm = f.C.stateMachine;
  const primary = f.hosts[0];
  primary.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "reversible handoff spawns the default host immediately, without a teardown quiet wait");
  assert.equal(primary.disposed, false, "handoff keeps the primary alive");
  assert.equal(sm.diagnostics().attachment.recoveryCount, 0, "handoff consumes no backoff budget");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  primary.emit({ base: null, expression: "happy" });
  assert.equal(f.hosts[1].disposed, true, "clean primary output reclaims authority from the handoff host");
  primary.diagnostic({ kind: "fallback", message: "the state machine stalled for 250 ms", recoverable: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "no replacement host during the inter-generation quiet");
  await f.advance(299);
  assert.equal(f.hosts.length, 2, "still quiet at 299ms");
  await f.advance(1);
  assert.equal(f.hosts.length, 3, "fallback host spawns at the full 300ms quiet");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  assert.equal(sm.diagnostics().attachment.recoveryCount, 1, "the real fault schedules the first (1s) retry, proving the handoff consumed none");
  await f.advance(999);
  assert.equal(f.hosts.length, 3);
  await f.advance(1);
  assert.equal(f.hosts.length, 4, "1s retry runs");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, PACK);
  assert.equal(sm.status().status, "active");

  const f2 = await fixture(t, { manualTimers: true });
  f2.hosts[0].diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f2.settled();
  assert.equal(f2.hosts.length, 1, "fault fallback is inside its quiet wait");
  await f2.advance(100);
  f2.C.stateMachine.resetAndRetry();
  await f2.settled();
  assert.equal(f2.hosts.length, 2, "manual reset makes its one fresh attempt");
  assert.equal(f2.hosts.at(-1).loads.at(-1).scriptText, PACK);
  await f2.advance(1000);
  assert.equal(f2.hosts.length, 2, "the cancelled quiet callback spawns no stale fallback host");
  assert.ok(f2.hosts.every(h => h.loads.every(l => l.scriptText === PACK)), "no DEFAULT host was ever created for the discarded generation");
});

test("30s authoritative clean operation resets the backoff index, and strike or pause interrupts the streak", async t => {
  let loads = 0;
  const f = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: () => (++loads <= 2 || loads === 4 ? { status: "fallback", reason: "startup timeout", recoverable: true } : false) });
  const sm = f.C.stateMachine;
  const count = () => sm.diagnostics().attachment.recoveryCount;
  assert.equal(count(), 1);
  await f.advance(1000);
  assert.equal(f.hosts.length, 2);
  assert.equal(count(), 2);
  await f.advance(4000);
  assert.equal(f.hosts.length, 3, "third default attempt succeeds");
  assert.equal(sm.isUpdateActive(), true);
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  assert.equal(f.timerCount(), 1, "clean authoritative apply arms the healthy-reset timer");
  await f.advance(29_999);
  assert.equal(count(), 2, "no reset before 30s of clean operation");
  await f.advance(1);
  assert.equal(count(), 0, "30s clean resets the backoff index");
  assert.equal(f.timerCount(), 0);
  f.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f.settled();
  assertStaticStage(f);
  await f.advance(999);
  assert.equal(f.hosts.length, 3, "post-reset fault retries at 1s, not the pre-reset 15s step");
  await f.advance(1);
  assert.equal(f.hosts.length, 4);
  assert.equal(count(), 2, "the failed 1s retry schedules the 4s step");
  await f.advance(4000);
  assert.equal(f.hosts.length, 5, "recovered default conductor");
  f.hosts.at(-1).emit({ base: null, expression: "relaxed" });
  assert.equal(f.timerCount(), 1);
  f.hosts.at(-1).diagnostic({ kind: "strike", message: "update ran 40 ms" });
  assert.equal(f.timerCount(), 0, "a strike interrupts the healthy streak");
  await f.advance(30_000);
  assert.equal(count(), 2, "interrupted streak does not reset");
  f.hosts.at(-1).emit({ base: null, expression: "relaxed" });
  assert.equal(f.timerCount(), 1, "a fresh clean streak re-arms");
  f.S.doc.hidden = true;
  sm.syncVisibility(f.S);
  assert.equal(f.timerCount(), 0, "pausing the stage interrupts the healthy streak");
  await f.advance(30_000);
  assert.equal(count(), 2);
  f.S.doc.hidden = false;
  sm.syncVisibility(f.S);
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  assert.equal(f.timerCount(), 1);
  await f.advance(30_000);
  assert.equal(count(), 0, "an uninterrupted 30s streak resets again");
});

test("visibility retry fires exactly at the 15s cooldown edge when locked, and never for a permanent lock", async t => {
  let loads = 0;
  const f = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: () => (++loads <= 5 ? { status: "fallback", reason: "startup timeout", recoverable: true } : false) });
  const sm = f.C.stateMachine;
  const show = () => { f.S.doc.hidden = true; sm.syncVisibility(f.S); f.S.doc.hidden = false; sm.syncVisibility(f.S); };
  await f.advance(1000);
  await f.advance(4000);
  await f.advance(15_000);
  await f.advance(60_000);
  assert.equal(f.hosts.length, 5, "initial attempt plus four automatic retries");
  assert.equal(f.timerCount(), 1, "auto-wake pending behind the locked pill");
  assert.equal(sm.recoveryState(), "locked");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  show();
  await f.settled();
  assert.equal(f.hosts.length, 5, "visibility inside the 15s cooldown does not retry");
  await f.advance(14_999);
  show();
  await f.settled();
  assert.equal(f.hosts.length, 5, "still inside the cooldown at 14999ms since the last attempt");
  await f.advance(1);
  show();
  await f.settled();
  assert.equal(f.hosts.length, 6, "visibility at exactly 15000ms triggers the one automatic retry");
  assert.equal(sm.isUpdateActive(), true);
  assert.equal(sm.recoveryState(), "");
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  assert.equal(f.S.mixerState.expression, "happy");

  const f2 = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "syntax error", recoverable: false } });
  assert.equal(f2.C.stateMachine.recoveryState(), "permanent");
  await f2.advance(60_000);
  f2.S.doc.hidden = true;
  f2.C.stateMachine.syncVisibility(f2.S);
  f2.S.doc.hidden = false;
  f2.C.stateMachine.syncVisibility(f2.S);
  await f2.settled();
  assert.equal(f2.hosts.length, 1, "visibility never retries a permanent (deterministic) lock");
  assert.equal(f2.C.stateMachine.recoveryState(), "permanent");
  assert.equal(f2.timerCount(), 0);
});

test("the 12-per-10-minute rolling cap survives repeated 30s healthy resets, locks with a wake, and slides open at window expiry", async t => {
  let loads = 0;
  const failing = new Set([1, 2, 4, 6, 8, 10, 12]);
  const f = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: () => failing.has(++loads) ? { status: "fallback", reason: "startup timeout", recoverable: true } : false });
  const sm = f.C.stateMachine;
  const count = () => sm.diagnostics().attachment.recoveryCount;
  const fault = () => f.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  const show = () => { f.S.doc.hidden = true; sm.syncVisibility(f.S); f.S.doc.hidden = false; sm.syncVisibility(f.S); };
  await f.advance(1000);
  await f.advance(4000);
  assert.equal(f.hosts.length, 3, "automatic attempts 1-2 consumed");
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  await f.advance(30_000);
  assert.equal(count(), 0, "healthy reset clears the backoff index");
  // Five more fault/healthy cycles, two charged restarts each: the
  // 30s resets never erase the rolling window, so after six cycles
  // exactly twelve charges fill it (loads 3,5,7,9,11,13 succeed).
  for (let cycle = 0; cycle < 5; cycle++) {
    fault();
    await f.settled();
    await f.advance(1000);
    await f.advance(4000);
    f.hosts.at(-1).emit({ base: null, expression: "happy" });
    await f.advance(30_000);
    assert.equal(count(), 0, "healthy reset " + (cycle + 2) + " still clears only the backoff index");
  }
  assert.equal(f.hosts.length, 13, "six healthy cycles consumed twelve window charges");
  fault();
  await f.settled();
  assert.equal(f.hosts.length, 13);
  assert.equal(f.timerCount(), 1, "the thirteenth charged generation is refused; only the wake remains");
  assert.equal(sm.recoveryState(), "locked");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  assert.equal(sm.diagnostics().attachment.recoveryPending, false);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 12);
  assert.equal(sm.diagnostics().attachment.recoveryWindowMax, 12);
  show();
  await f.settled();
  assert.equal(f.hosts.length, 13, "visibility cannot bypass the rolling cap");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true, "a refused visibility retry preserves the wake");
  await f.advance(390_999);
  show();
  await f.settled();
  assert.equal(f.hosts.length, 13, "oldest attempt is still inside the 10-minute window");
  await f.advance(1);
  await f.settled();
  assert.equal(f.hosts.length, 14, "the wake fires the moment the oldest charge ages out");
  assert.equal(sm.isUpdateActive(), true);
  assert.equal(sm.diagnostics().attachment.autoWakePending, false);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 12, "the aged-out charge was pruned and the wake charged exactly one");
});

test("startup budgets step 2000/4000/5000 on fresh default hosts, cap, and reset on booted", async t => {
  const f = await fixture(t, { missing: true, manualTimers: true });
  const budgets = () => f.hosts.map(h => h.hostOptions.startupBudgetMs);
  const fault = () => f.hosts.at(-1).diagnostic({ kind: "fallback", message: "startup timeout", recoverable: true });
  assert.deepEqual(budgets(), [2000]);
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  fault();
  await f.settled();
  await f.advance(1000);
  assert.deepEqual(budgets(), [2000, 4000], "a fresh host object receives the attachment-owned budget");
  f.hosts.at(-1).hostOptions.onBooted();
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  await f.advance(30_000);
  fault();
  await f.settled();
  await f.advance(1000);
  assert.deepEqual(budgets(), [2000, 4000, 2000], "booted resets that target to the 2000ms base");
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  await f.advance(30_000);
  fault();
  await f.settled();
  await f.advance(1000);
  assert.deepEqual(budgets(), [2000, 4000, 2000, 5000]);
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  await f.advance(30_000);
  fault();
  await f.settled();
  await f.advance(1000);
  assert.deepEqual(budgets(), [2000, 4000, 2000, 5000, 5000], "the budget caps at 5000ms");
});

test("startup counters are independent per target and reset by booted, script revision, and manual reset", async t => {
  const f = await fixture(t, { manualTimers: true });
  const budgets = () => f.hosts.map(h => h.hostOptions.startupBudgetMs);
  const sm = f.C.stateMachine;
  const faultPrimary = () => f.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  const healthyReset = async () => { f.hosts.at(-1).emit({ base: null, expression: "happy" }); await f.advance(30_000); };
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, PACK);
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  faultPrimary();
  await f.settled();
  await f.advance(300);
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  assert.equal(budgets().at(-1), 2000, "primary startup timeouts do not inflate the default target");
  await f.advance(1000);
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, PACK);
  assert.equal(budgets().at(-1), 4000, "the primary counter survives host-object replacement");
  f.hosts.at(-1).hostOptions.onBooted();
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  await healthyReset();
  faultPrimary();
  await f.settled();
  await f.advance(300);
  assert.equal(budgets().at(-1), 2000, "default target is still at its base");
  await f.advance(1000);
  assert.equal(budgets().at(-1), 3000, "booted reset the primary counter, then one timeout stepped it once");
  await healthyReset();
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.script("r2");
  await f.settled();
  assert.equal(budgets().at(-1), 2000, "a script revision change resets the primary startup counter");
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  faultPrimary();
  await f.settled();
  await f.advance(300);
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  f.hosts.at(-1).hostOptions.onStartupTimeout();
  f.broadcast({ type: "retry", packId: "pack" });
  await f.settled();
  assert.equal(budgets().at(-1), 2000, "manual reset clears the primary startup counter");
  faultPrimary();
  await f.settled();
  await f.advance(300);
  assert.equal(budgets().at(-1), 2000, "manual reset also cleared the default startup counter");
  assert.equal(sm.status().status, "fallback");
});

test("script acquisition failure is transient while script execution failure is deterministic and manual-only", async t => {
  const f = await fixture(t, { manualTimers: true, packHTTP: n => n === 1 ? 404 : 200 });
  await f.advance(300);
  assert.equal(f.C.stateMachine.status().status, "fallback", "default conductor serves after the fetch failure");
  assert.equal(f.C.stateMachine.diagnostics().attachment.packFailed, false, "acquisition failure does not latch the pack");
  const packFetches = () => f.requests.filter(u => !u.includes("/default-pack/")).length;
  await f.advance(1000);
  assert.equal(packFetches(), 2, "the pack is re-fetched on the automatic retry");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, PACK);
  assert.equal(f.C.stateMachine.status().status, "active");

  const f2 = await fixture(t, { manualTimers: true,
    packLoadFail: { status: "fallback", reason: "syntax error", recoverable: false } });
  await f2.advance(300);
  assert.equal(f2.C.stateMachine.status().status, "fallback", "default conductor serves after the execution failure");
  assert.equal(f2.C.stateMachine.diagnostics().attachment.packFailed, true, "execution failure latches the pack");
  const fetches = f2.requests.filter(u => !u.includes("/default-pack/")).length;
  await f2.advance(60_000);
  assert.equal(f2.requests.filter(u => !u.includes("/default-pack/")).length, fetches, "a deterministic pack failure is never auto-retried");
  assert.equal(f2.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
});

// --- Ephemeral memory binding (primary pack conductor only) ---
const tickCtx = host => host.contexts.at(-1)();
const memCalls = (f, method) => f.memoryRequests.filter(r => (r.init?.method ?? "GET") === method);
const memResponse = (status, body, expiresAtMs) => ({ ok: status >= 200 && status < 300, status,
  headers: { get: key => key === "X-Companion-Memory-Expires-At-Ms" ? String(expiresAtMs) : null },
  text: async () => body });
const commitFor = (value, savedAtMs, ttlMs = 60000) => ({ write: { schema: 1, value, ttlMs },
  snapshot: { schema: 1, value, savedAtMs }, expiresAtMs: savedAtMs + ttlMs });
const okMemory = () => memResponse(200, "", 0);

test("primary conductor bootstraps before load; init and ticker ctx read memory synchronously and commits mirror", async t => {
  let resolveGet;
  const getGate = new Promise(resolve => { resolveGet = resolve; });
  const f = await fixture(t, { memoryHandler: (_url, init) => init?.method === "POST" ? okMemory() : getGate });
  const primary = f.hosts[0];
  assert.equal(primary.loads.length, 0, "host.load is withheld until the bounded bootstrap settles");
  const saved = Date.now() - 1000;
  const snapshot = { schema: 1, value: { n: 41 }, savedAtMs: saved };
  resolveGet(memResponse(200, JSON.stringify(snapshot), saved + 600000));
  await f.settled(); await f.settled();
  assert.deepEqual(primary.loads[0].ctx.memory, snapshot, "init ctx carries the seeded snapshot");
  assert.deepEqual(tickCtx(primary).memory, snapshot, "ticker ctx reads the same snapshot synchronously");
  assert.equal("setMemory" in tickCtx(primary), false, "page ctx never carries the Worker-side helper");
  assert.equal(typeof primary.commitMemory, "function", "primary host is created with the memory sink");
  const saved2 = Date.now();
  const next = commitFor({ n: 42 }, saved2);
  primary.commitMemory(next);
  assert.deepEqual(tickCtx(primary).memory, next.snapshot, "next tick reads the commit synchronously, before the mirror completes");
  await f.settled();
  const posts = memCalls(f, "POST");
  assert.equal(posts.length, 1);
  assert.equal(posts[0].url, "/api/companion/packs/pack/state-machine/memory");
  assert.equal(posts[0].init.credentials, "same-origin");
  assert.equal(posts[0].init.headers["X-Companion-Memory-Saved-At-Ms"], String(saved2));
  assert.equal(posts[0].init.headers["X-Companion-Memory-Expires-At-Ms"], String(saved2 + 60000));
  assert.deepEqual(JSON.parse(posts[0].init.body), next.write);
  primary.commitMemory(null);
  assert.equal("memory" in tickCtx(primary), false, "clear applies synchronously to the next tick read");
});

test("initial default pathways (missing script and builtin preference) never bootstrap, read or write memory", async t => {
  for (const opts of [{ missing: true }, { builtin: true }]) {
    const saved = Date.now() - 1000;
    const trap = memResponse(200, JSON.stringify({ schema: 1, value: { n: 1 }, savedAtMs: saved }), saved + 600000);
    const f = await fixture(t, { ...opts, memoryHandler: () => trap });
    const host = f.hosts.find(h => !h.disposed);
    assert.equal(host.loads.at(-1).scriptText, DEFAULT);
    assert.equal(f.memoryRequests.length, 0, "default path does not bootstrap");
    assert.equal("memory" in host.loads.at(-1).ctx, false, "default init ctx is memory-free");
    assert.equal("memory" in tickCtx(host), false, "default ticker ctx is memory-free");
    host.commitMemory(commitFor({ n: 2 }, Date.now()));
    await f.settled();
    assert.equal(f.memoryRequests.length, 0, "default-mode sink drops writes: no POST or DELETE");
    assert.equal("memory" in tickCtx(host), false);
  }
});

test("separate reversible fallback host cannot read or write memory while the primary stays bound", async t => {
  const f = await fixture(t, { memoryHandler: (_url, init) => init?.method === "POST" ? okMemory() : response(404, "") });
  const primary = f.hosts[0];
  const a = commitFor({ n: 1 }, Date.now());
  primary.commitMemory(a);
  await f.settled();
  assert.deepEqual(tickCtx(primary).memory, a.snapshot);
  primary.emit({ fallback: true });
  await f.settled(); await f.settled();
  const fallback = f.hosts.at(-1);
  assert.notEqual(fallback, primary);
  assert.equal(fallback.loads.at(-1).scriptText, DEFAULT);
  assert.equal(fallback.commitMemory, undefined, "fallback sandbox is created without a memory sink");
  assert.equal("memory" in fallback.loads.at(-1).ctx, false, "default script init ctx cannot read the slot");
  assert.equal("memory" in tickCtx(fallback), false, "default script ticker ctx cannot read the slot");
  assert.equal(memCalls(f, "GET").length, 1, "fallback does not bootstrap");
  assert.deepEqual(tickCtx(primary).memory, a.snapshot, "primary remains bound during the reversible fallback");
  // Jump the page clock past the 750ms mirror interval for this synchronous
  // commit only, so its mirror starts immediately instead of trailing.
  const realNow = Date.now;
  const bSaved = realNow() + 800;
  const b = commitFor({ n: 2 }, bSaved);
  Date.now = () => bSaved;
  try { primary.commitMemory(b); } finally { Date.now = realNow; }
  assert.deepEqual(tickCtx(primary).memory, b.snapshot);
  await f.settled();
  assert.equal(memCalls(f, "POST").length, 2, "primary writes still mirror under fallback");
  primary.emit({ base: null, expression: "happy" });
  assert.equal(fallback.disposed, true);
  assert.deepEqual(tickCtx(primary).memory, b.snapshot, "primary keeps the slot after reclaiming the stage");
});

test("pack replaced by the default conductor cannot read the seeded slot or write; the obsolete primary sink is inert", async t => {
  const saved = Date.now() - 1000;
  const trap = memResponse(200, JSON.stringify({ schema: 1, value: { n: 1 }, savedAtMs: saved }), saved + 600000);
  const f = await fixture(t, {
    manualTimers: true,
    packLoadFail: { status: "fallback", reason: "syntax error", recoverable: false },
    memoryHandler: (_url, init) => init?.method === "POST" ? okMemory() : trap,
  });
  await f.advance(300);
  const obsolete = f.hosts[0];
  const replacement = f.hosts.at(-1);
  assert.notEqual(replacement, obsolete);
  assert.equal(obsolete.disposed, true);
  assert.equal(replacement.loads.at(-1).scriptText, DEFAULT);
  assert.equal(memCalls(f, "GET").length, 1, "the primary branch bootstrapped before the pack load failed");
  assert.equal("memory" in replacement.loads.at(-1).ctx, false, "seeded slot is invisible to the replacement default init ctx");
  assert.equal("memory" in tickCtx(replacement), false, "and to its ticker ctx");
  replacement.commitMemory(commitFor({ n: 2 }, Date.now()));
  obsolete.commitMemory(commitFor({ n: 3 }, Date.now()));
  await f.settled();
  assert.equal(memCalls(f, "POST").length, 0, "neither default-mode nor obsolete-primary writes reach the daemon");
  assert.equal(memCalls(f, "DELETE").length, 0);
});

test("stage detach suspends trailing mirror timers; old ticker getters and disposed primary commits are inert", async t => {
  const f = await fixture(t, { memoryHandler: (_url, init) => init?.method === "POST" ? okMemory() : response(404, "") });
  const primary = f.hosts[0];
  primary.commitMemory(commitFor({ n: 1 }, Date.now()));
  await f.settled();
  assert.equal(memCalls(f, "POST").length, 1);
  // Live-memory timers resolve through the realm-global setTimeout; patch it
  // only for the synchronous commit+detach window to observe the trailing timer.
  const realSet = globalThis.setTimeout, realClear = globalThis.clearTimeout;
  const pendingTimers = new Map();
  let nextTimer = 0;
  globalThis.setTimeout = (fn, ms, ...args) => { const h = ++nextTimer; pendingTimers.set(h, { fn, ms, args }); return h; };
  globalThis.clearTimeout = h => { pendingTimers.delete(h); };
  try {
    primary.commitMemory(commitFor({ n: 2 }, Date.now()));
    assert.equal(pendingTimers.size, 1, "second write arms exactly the trailing mirror timer");
    assert.ok([...pendingTimers.values()][0].ms > 0 && [...pendingTimers.values()][0].ms <= 750);
    assert.equal(memCalls(f, "POST").length, 1, "trailing write has not started yet");
    f.C.stateMachine.detach();
    assert.equal(pendingTimers.size, 0, "detach clears the trailing mirror timer (setHidden in stop)");
  } finally {
    globalThis.setTimeout = realSet;
    globalThis.clearTimeout = realClear;
  }
  await f.settled();
  assert.equal(memCalls(f, "POST").length, 1, "no trailing POST after detach");
  assert.doesNotThrow(() => tickCtx(primary));
  assert.equal("memory" in tickCtx(primary), false, "old ticker getter reads no memory after detach");
  const before = f.memoryRequests.length;
  primary.commitMemory(commitFor({ n: 3 }, Date.now()));
  await f.settled();
  assert.equal(f.memoryRequests.length, before, "disposed primary commits are inert");
});

test("older-daemon 404 and 503 boot empty and unchanged; host RAM still serves commits while mirror errors are swallowed", async t => {
  for (const status of [404, 503]) {
    const f = await fixture(t, { memoryHandler: () => response(status, "") });
    const primary = f.hosts[0];
    assert.equal(f.C.stateMachine.status().status, "active", `status ${status}: pack without memory access runs unchanged`);
    assert.equal("memory" in primary.loads[0].ctx, false);
    assert.equal("memory" in tickCtx(primary), false);
    const commit = commitFor({ n: 1 }, Date.now());
    primary.commitMemory(commit);
    await f.settled();
    assert.equal(memCalls(f, "POST").length, 1, `status ${status}: mirror attempted`);
    assert.deepEqual(tickCtx(primary).memory, commit.snapshot, `status ${status}: RAM remains authoritative`);
  }
});

test("reattaching the pack serves the page-RAM slot again synchronously after a fresh bootstrap", async t => {
  let daemonExpires = 0;
  let daemonSnapshot = null;
  const f = await fixture(t, { memoryHandler: (url, init) => {
    if (init?.method === "POST") {
      const body = JSON.parse(init.body);
      daemonSnapshot = { schema: 1, value: body.value, savedAtMs: Number(init.headers["X-Companion-Memory-Saved-At-Ms"]) };
      daemonExpires = Number(init.headers["X-Companion-Memory-Expires-At-Ms"]);
      return okMemory();
    }
    return daemonSnapshot ? memResponse(200, JSON.stringify(daemonSnapshot), daemonExpires) : response(404, "");
  } });
  const first = f.hosts[0];
  const commit = commitFor({ n: 7 }, Date.now());
  first.commitMemory(commit);
  await f.settled();
  assert.equal(memCalls(f, "POST").length, 1);
  f.attach({ ...f.pack });
  await f.settled(); await f.settled();
  const reloaded = f.hosts.at(-1);
  assert.notEqual(reloaded, first);
  assert.equal(first.disposed, true);
  assert.equal(memCalls(f, "GET").length, 2, "reattachment bootstraps again");
  assert.deepEqual(reloaded.loads.at(-1).ctx.memory, commit.snapshot, "reloaded primary init ctx reads the slot synchronously");
  assert.deepEqual(tickCtx(reloaded).memory, commit.snapshot);
});

// --- Phase-1 lifecycle repairs: pause suspension, visibility, latches ---

test("pending recovery suspends while document- or character-paused, spends no cap, and resumes with its frozen remainder", async t => {
  const f = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "startup timeout", recoverable: true } });
  const sm = f.C.stateMachine;
  assert.equal(f.timerCount(), 1, "1s recovery timer pending");
  assert.equal(sm.diagnostics().attachment.recoveryPending, true);
  const [staleTimer] = f.pendingTimerCallbacks();
  f.S.doc.hidden = true;
  sm.syncVisibility(f.S);
  assert.equal(sm.diagnostics().attachment.recoveryPending, true, "suspended timer keeps ownership while hidden");
  assert.equal(f.timerCount(), 0, "no timer runs while hidden");
  await f.advance(60_000);
  assert.equal(f.hosts.length, 1, "no automatic start fires while hidden");
  f.S.doc.hidden = false;
  sm.syncVisibility(f.S);
  assert.equal(f.timerCount(), 1, "recovery resumes on visibility return");
  staleTimer();
  await f.settled();
  assert.equal(f.hosts.length, 1, "the suspended attempt's stale callback is inert");
  await f.advance(999);
  assert.equal(f.hosts.length, 1, "frozen remainder has not elapsed yet");
  await f.advance(1);
  assert.equal(f.hosts.length, 2, "the deferred 1s retry fires once after resume");

  const f2 = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "startup timeout", recoverable: true } });
  f2.S.characterHidden = true;
  f2.C.stateMachine.syncVisibility(f2.S);
  await f2.advance(5000);
  assert.equal(f2.hosts.length, 1, "character pause also suspends the recovery");
  f2.S.characterHidden = false;
  f2.C.stateMachine.syncVisibility(f2.S);
  await f2.advance(999);
  assert.equal(f2.hosts.length, 1);
  await f2.advance(1);
  assert.equal(f2.hosts.length, 2, "character restore resumes the frozen retry");
});

test("fault quiet wait suspends while paused and keeps the full 300ms after resume", async t => {
  const f = await fixture(t, { manualTimers: true });
  const sm = f.C.stateMachine;
  f.hosts[0].diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f.settled();
  assert.equal(f.hosts.length, 1, "fallback is inside its quiet wait");
  assert.equal(f.hosts[0].stopped, true, "dead primary ticker stops at the fault");
  const [staleQuiet] = f.pendingTimerCallbacks();
  f.S.doc.hidden = true;
  sm.syncVisibility(f.S);
  assert.equal(f.timerCount(), 0, "quiet timer is suspended while hidden");
  await f.advance(10_000);
  assert.equal(f.hosts.length, 1, "no fallback host spawns while hidden");
  f.S.doc.hidden = false;
  sm.syncVisibility(f.S);
  assert.equal(f.timerCount(), 1, "quiet resumes on visibility return");
  staleQuiet();
  await f.settled();
  assert.equal(f.hosts.length, 1, "stale quiet callback cannot settle the resumed wait");
  await f.advance(299);
  assert.equal(f.hosts.length, 1, "still owing quiet at 299ms of active time");
  await f.advance(1);
  assert.equal(f.hosts.length, 2, "fallback spawns at the full 300ms of active quiet");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
});

test("only a true document visibility return spends the exhausted visibility retry, not rail or character restore", async t => {
  let loads = 0;
  const f = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: () => (++loads <= 5 ? { status: "fallback", reason: "startup timeout", recoverable: true } : false) });
  const sm = f.C.stateMachine;
  await f.advance(1000);
  await f.advance(4000);
  await f.advance(15_000);
  await f.advance(60_000);
  assert.equal(f.hosts.length, 5, "automatic budget exhausted");
  assert.equal(sm.recoveryState(), "locked");
  await f.advance(15_000);
  f.S.characterHidden = true;
  sm.syncVisibility(f.S);
  f.S.characterHidden = false;
  sm.syncVisibility(f.S);
  await f.settled();
  assert.equal(f.hosts.length, 5, "character restore does not trigger the visibility retry");
  f.S.vrmRailVisible = false;
  sm.syncVisibility(f.S);
  f.S.vrmRailVisible = true;
  sm.syncVisibility(f.S);
  await f.settled();
  assert.equal(f.hosts.length, 5, "rail restore does not trigger the visibility retry");
  f.S.doc.hidden = true;
  sm.syncVisibility(f.S);
  await f.settled();
  assert.equal(f.hosts.length, 5, "hiding alone does not trigger a retry");
  f.S.doc.hidden = false;
  sm.syncVisibility(f.S);
  await f.settled();
  assert.equal(f.hosts.length, 6, "document return spends exactly one visibility retry");
  assert.equal(sm.isUpdateActive(), true);
  assert.equal(sm.recoveryState(), "");
});

test("eligible visibility return clears a transient pack latch but never a deterministic one", async t => {
  let packLoads = 0;
  const f = await fixture(t, { manualTimers: true,
    packLoadFail: next => {
      if (next.scriptText !== PACK) return false;
      return ++packLoads <= 5 ? { status: "fallback", reason: "bridge timeout", recoverable: true } : false;
    } });
  const sm = f.C.stateMachine;
  // Five failing pack generations: four charged timer restarts move
  // the backoff index to exhaustion, the fifth failure latches the
  // pack transiently behind the healthy default and arms the wake.
  await f.advance(300);
  await f.advance(1000);
  await f.advance(300);
  await f.advance(4000);
  await f.advance(300);
  await f.advance(15_000);
  await f.advance(300);
  await f.advance(60_000);
  await f.advance(300);
  assert.equal(packLoads, 5);
  assert.equal(f.timerCount(), 1, "pack recovery budget exhausted; wake pending");
  assert.equal(sm.diagnostics().attachment.packFailed, true, "transient pack failure latched at exhaustion");
  assert.equal(sm.diagnostics().attachment.defaultPermanentFailure, false, "the exhausted latch is transient, not permanent");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4, "safety handoffs to the default were never charged");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT, "the healthy default keeps serving");
  assert.equal(sm.recoveryState(), "", "no pill while the default serves");
  await f.advance(15_000);
  f.S.doc.hidden = true;
  sm.syncVisibility(f.S);
  f.S.doc.hidden = false;
  sm.syncVisibility(f.S);
  await f.settled();
  assert.equal(sm.diagnostics().attachment.packFailed, false, "visibility return clears the transient latch");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, PACK, "the pack is retried on the visibility attempt");
  assert.equal(sm.status().status, "active");
  assert.equal(sm.diagnostics().attachment.autoWakePending, false, "the accepted visibility retry spent the wake");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 5);
  // Pruned-on-read budget: once every charge ages past the window the
  // attachment reports zero used without any restart having run.
  const hostsAfterRetry = f.hosts.length;
  await f.advance(600_000);
  assert.equal(f.hosts.length, hostsAfterRetry, "no timer fires while the pack serves cleanly");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 0, "aged-out charges read as pruned");

  const f2 = await fixture(t, { manualTimers: true,
    packLoadFail: { status: "fallback", reason: "syntax error", recoverable: false } });
  await f2.advance(300);
  assert.equal(f2.C.stateMachine.diagnostics().attachment.packFailed, true);
  const packFetches = f2.requests.filter(u => !u.includes("/default-pack/")).length;
  const hostCount = f2.hosts.length;
  await f2.advance(15_000);
  f2.S.doc.hidden = true;
  f2.C.stateMachine.syncVisibility(f2.S);
  f2.S.doc.hidden = false;
  f2.C.stateMachine.syncVisibility(f2.S);
  await f2.settled();
  assert.equal(f2.C.stateMachine.diagnostics().attachment.packFailed, true, "deterministic latch survives visibility return");
  assert.equal(f2.requests.filter(u => !u.includes("/default-pack/")).length, packFetches, "no pack refetch for a deterministic latch");
  assert.equal(f2.hosts.length, hostCount, "no restart for a deterministic latch");
});

test("default fault during reversible handoff: permanent latch survives clean reclaim, transient latch cancels", async t => {
  const f = await fixture(t, { manualTimers: true });
  const sm = f.C.stateMachine;
  const primary = f.hosts[0];
  primary.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "reversible handoff host");
  f.hosts[1].emit({ fallback: true });
  await f.settled();
  assertStaticStage(f);
  assert.equal(sm.recoveryState(), "permanent");
  primary.emit({ base: null, expression: "happy" });
  assert.equal(f.S.mixerState.expression, "happy", "live primary reclaims after the handoff fault");
  assert.equal(sm.isUpdateActive(), true);
  assert.equal(sm.recoveryState(), "", "notifyRecovery clears the UI while the primary serves");
  assert.equal(sm.diagnostics().attachment.defaultPermanentFailure, true, "permanent latch is preserved");
  assert.equal(sm.diagnostics().attachment.defaultFailed, true);
  await f.advance(1000);
  assert.equal(f.hosts.length, 2, "no automatic retry for the permanent latch");
  primary.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "the next handoff creates no new default host");
  assertStaticStage(f);
  assert.equal(sm.recoveryState(), "permanent", "the next handoff shows permanent again");

  const f2 = await fixture(t, { manualTimers: true });
  const primary2 = f2.hosts[0];
  primary2.emit({ fallback: true });
  await f2.settled();
  f2.hosts[1].diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f2.settled();
  assertStaticStage(f2);
  assert.equal(f2.C.stateMachine.diagnostics().attachment.defaultFailed, true);
  assert.equal(f2.C.stateMachine.diagnostics().attachment.defaultPermanentFailure, false);
  primary2.emit({ base: null, expression: "happy" });
  assert.equal(f2.S.mixerState.expression, "happy", "live primary reclaims after the transient fault");
  assert.equal(f2.C.stateMachine.diagnostics().attachment.defaultFailed, false, "transient latch is cancelled by the reclaim");
  await f2.advance(2000);
  assert.equal(f2.hosts.length, 2, "the cancelled fallback recovery spawns nothing");
  primary2.emit({ fallback: true });
  await f2.settled();
  assert.equal(f2.hosts.length, 3, "a fresh handoff is permitted after the transient cancellation");
  assert.equal(f2.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
});

test("late fallback fetch or load rejection after primary reclaim cannot force static", async t => {
  let rejectLoad;
  const loadGate = new Promise((_, reject) => { rejectLoad = reject; });
  const f = await fixture(t, { manualTimers: true, defaultLoadGate: () => loadGate });
  f.hosts[0].emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "fallback host created, load pending");
  f.hosts[0].emit({ base: null, expression: "happy" });
  assert.equal(f.S.mixerState.expression, "happy", "primary reclaimed while fallback load was pending");
  rejectLoad(new Error("late load boom"));
  await f.settled();
  assert.equal(f.S.mixerState.expression, "happy", "late load rejection does not force static");
  assert.equal(f.C.stateMachine.isUpdateActive(), true);
  assert.equal(f.C.stateMachine.recoveryState(), "");
  assert.equal(f.hosts.length, 2);

  let rejectFetch;
  const fetchGate = new Promise((_, reject) => { rejectFetch = reject; });
  const f2 = await fixture(t, { manualTimers: true, defaultFetchGate: () => fetchGate });
  f2.hosts[0].emit({ fallback: true });
  await f2.settled();
  assert.equal(f2.hosts.length, 2, "fallback host created, fetch pending");
  f2.hosts[0].emit({ base: null, expression: "happy" });
  assert.equal(f2.S.mixerState.expression, "happy", "primary reclaimed while fallback fetch was pending");
  rejectFetch(new Error("late fetch boom"));
  await f2.settled();
  assert.equal(f2.S.mixerState.expression, "happy", "late fetch rejection does not force static");
  assert.equal(f2.C.stateMachine.isUpdateActive(), true);
  assert.equal(f2.hosts.length, 2);
});

test("script execution rejection is deterministic while fetch failure is transient", async t => {
  const f = await fixture(t, { manualTimers: true, packLoadThrow: true });
  await f.advance(300);
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT, "default serves after pack execution rejection");
  assert.equal(f.C.stateMachine.diagnostics().attachment.packFailed, true, "execution rejection latches the pack");
  const packFetches = f.requests.filter(u => !u.includes("/default-pack/")).length;
  await f.advance(60_000);
  assert.equal(f.requests.filter(u => !u.includes("/default-pack/")).length, packFetches, "deterministic execution rejection is never auto-retried");

  const f2 = await fixture(t, { manualTimers: true, missing: true, defaultLoadThrow: true });
  assert.equal(f2.C.stateMachine.recoveryState(), "permanent", "default execution rejection latches permanent");
  assert.equal(f2.C.stateMachine.diagnostics().attachment.defaultPermanentFailure, true);
  assert.equal(f2.timerCount(), 0);
  await f2.advance(60_000);
  assert.equal(f2.hosts.length, 1, "no automatic retry after default execution rejection");

  const f3 = await fixture(t, { manualTimers: true, missing: true,
    defaultHTTP: n => n === 1 ? 500 : 200 });
  assert.equal(f3.C.stateMachine.diagnostics().attachment.defaultPermanentFailure, false, "fetch failure is not permanent");
  assert.equal(f3.timerCount(), 1, "fetch failure schedules a transient retry");
  await f3.advance(1000);
  assert.equal(f3.hosts.length, 2, "the transient fetch retry recovers the default conductor");
  assert.equal(f3.C.stateMachine.isUpdateActive(), true);
});

test("stale healthy callback cannot clear a newer streak, and a script change resets both startup counters", async t => {
  let loads = 0;
  const f = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: () => ++loads <= 2 ? { status: "fallback", reason: "startup timeout", recoverable: true } : false });
  const sm = f.C.stateMachine;
  const count = () => sm.diagnostics().attachment.recoveryCount;
  await f.advance(1000);
  await f.advance(4000);
  assert.equal(count(), 2);
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  assert.equal(f.timerCount(), 1, "healthy streak armed");
  const [staleHealthy] = f.pendingTimerCallbacks();
  f.S.doc.hidden = true;
  sm.syncVisibility(f.S);
  assert.equal(f.timerCount(), 0, "pause interrupts the streak");
  f.S.doc.hidden = false;
  sm.syncVisibility(f.S);
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  assert.equal(f.timerCount(), 1, "fresh streak armed after resume");
  staleHealthy();
  f.hosts.at(-1).emit({ base: null, expression: "happy" });
  assert.equal(f.timerCount(), 1, "stale healthy callback did not clear the newer handle");
  await f.advance(29_999);
  assert.equal(count(), 2);
  await f.advance(1);
  assert.equal(count(), 0, "the newer streak completes the 30s reset");

  const f2 = await fixture(t, { manualTimers: true });
  const budgets = () => f2.hosts.map(h => h.hostOptions.startupBudgetMs);
  f2.hosts[0].hostOptions.onStartupTimeout();
  f2.hosts[0].hostOptions.onStartupTimeout();
  f2.hosts[0].diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f2.settled();
  await f2.advance(300);
  assert.equal(f2.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  f2.hosts.at(-1).hostOptions.onStartupTimeout();
  f2.hosts.at(-1).hostOptions.onStartupTimeout();
  f2.script("r2");
  await f2.settled();
  assert.equal(budgets().at(-1), 2000, "script change resets the primary startup counter");
  f2.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f2.settled();
  await f2.advance(300);
  assert.equal(f2.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  assert.equal(budgets().at(-1), 2000, "script change also resets the default startup counter");
});

// --- recoverySnapshot diagnostics (261222 (6550)/(6558), phase 3) ---

const HISTORY_CODE_SETS = {
  kind: new Set(["fault", "fallback", "timer", "visibility", "reset"]),
  target: new Set(["primary", "default", "fallback", "static", "none"]),
  reason: new Set(["none", "unknown", "host-fallback", "host-strike", "load-failure", "fetch-failure",
    "execution-failure", "script-requested-fallback", "conductor-requested-fallback", "recovery-window-exhausted"]),
  action: new Set(["static", "fallback", "handoff", "arm", "fire", "cancel", "retry", "reset", "interrupt", "auto-wake"])
};
const HOST_REASON_CODES = new Set(["bridge-timeout", "worker-start-timeout", "init-timeout", "hard-stall",
  "call-timeout", "self-budget", "handler-throw", "protocol-no-duration", "protocol-error", "invalid-intent",
  "invalid-mixer-state", "script-oversize", "bridge-hello-failed", "worker-ready-failed"]);
const HISTORY_KEYS = ["atMs", "kind", "target", "reason", "recoverable", "recoveryCount", "action"];
const HISTORY_KEYS_WITH_HOST = [...HISTORY_KEYS, "hostReason"];
const CONDUCTOR_KEYS = ["generationId", "strikes", "paused", "inflight", "pendingUpdatesCount", "pendingAck", "lastAckAgeMs", "startupBudgetMs"];
function assertHistoryShape(history) {
  assert.ok(Array.isArray(history));
  assert.ok(history.length <= 16, "history ring is bounded at 16");
  let previousAt = -Infinity;
  for (const entry of history) {
    const keys = Object.keys(entry);
    assert.ok(keys.length === HISTORY_KEYS.length || keys.length === HISTORY_KEYS_WITH_HOST.length,
      "seven history fields plus at most hostReason");
    assert.deepEqual(keys.slice(0, HISTORY_KEYS.length), HISTORY_KEYS, "the seven base history fields");
    if (keys.length > HISTORY_KEYS.length) {
      assert.equal(keys.at(-1), "hostReason", "hostReason is the only optional field");
      assert.ok(HOST_REASON_CODES.has(entry.hostReason), "hostReason is a closed code: " + entry.hostReason);
    }
    assert.ok(entry.atMs === null || Number.isFinite(entry.atMs));
    assert.ok(HISTORY_CODE_SETS.kind.has(entry.kind), "kind is a closed code: " + entry.kind);
    assert.ok(HISTORY_CODE_SETS.target.has(entry.target), "target is a closed code: " + entry.target);
    assert.ok(HISTORY_CODE_SETS.reason.has(entry.reason), "reason is a closed code: " + entry.reason);
    assert.equal(typeof entry.recoverable, "boolean");
    assert.ok(Number.isSafeInteger(entry.recoveryCount) && entry.recoveryCount >= 0);
    assert.ok(HISTORY_CODE_SETS.action.has(entry.action), "action is a closed code: " + entry.action);
    if (entry.atMs !== null) {
      assert.ok(entry.atMs >= previousAt, "history atMs is non-decreasing");
      previousAt = entry.atMs;
    }
  }
}
function assertConductorShape(conductor) {
  assert.deepEqual(Object.keys(conductor), CONDUCTOR_KEYS, "exactly the eight conductor fields");
}

test("recoverySnapshot orders fault/fallback/static transitions, redacts raw reasons, and tracks mixerSeq", async t => {
  const f = await fixture(t, { manualTimers: true });
  const sm = f.C.stateMachine;
  const snap = () => plain(sm.recoverySnapshot());
  const SECRET = "TOPSECRET-reason-12345";
  const primary = f.hosts[0];
  assert.deepEqual(Object.keys(snap()).sort(), ["conductor", "history"]);
  assertConductorShape(snap().conductor);
  assert.equal(snap().conductor.startupBudgetMs, 2000, "host without conductorSnapshot falls back to a cold primary snapshot");
  assert.deepEqual(snap().history, [], "a clean activation records no recovery history");

  const seqAfterMount = f.S.mixerSeq;
  assert.ok(Number.isSafeInteger(seqAfterMount) && seqAfterMount > 0, "authority switches apply (and count) the idle mixer");
  primary.emit({ base: null, expression: "happy" });
  assert.equal(f.S.mixerSeq, seqAfterMount + 1, "each applied mixer update increments mixerSeq by one");

  primary.diagnostic({ kind: "strike", message: "update ran long " + SECRET, recoverable: true });
  await f.settled();
  primary.diagnostic({ kind: "fallback", message: "stalled at etag SECRETETAG with " + SECRET, recoverable: true });
  await f.settled();
  await f.advance(300);
  assert.equal(f.hosts.length, 2, "the faulted primary handed off to the fallback conductor");
  const fallback = f.hosts[1];
  let history = snap().history;
  assertHistoryShape(history);
  assert.deepEqual(history.map(e => [e.kind, e.target, e.reason, e.action]), [
    ["fault", "primary", "host-strike", "interrupt"],
    ["fault", "primary", "host-fallback", "fallback"],
    ["fallback", "fallback", "host-fallback", "fallback"],
    ["timer", "primary", "none", "arm"]
  ], "strike, primary fault, fallback activation, then the pack retry arm, in order");
  assert.equal(history[1].recoverable, true);
  assert.equal(history[3].recoveryCount, 1, "the arm spends the first backoff index");
  assert.ok(!JSON.stringify(history).includes(SECRET), "no raw diagnostic message reaches history");
  assert.ok(!JSON.stringify(history).includes("SECRETETAG"), "no raw etag reaches history");

  // The live authority host's conductorSnapshot wins, cleaned to the exact
  // eight primitive fields (extra host fields and secrets are dropped).
  fallback.hostOptions.onStartupTimeout();
  fallback.conductorSnapshot = () => ({ generationId: 7, strikes: 2, paused: true, inflight: true,
    pendingUpdatesCount: 3, pendingAck: true, lastAckAgeMs: 42, startupBudgetMs: 5000,
    packId: SECRET, reason: SECRET });
  const live = snap();
  assertConductorShape(live.conductor);
  assert.deepEqual(live.conductor, { generationId: 7, strikes: 2, paused: true, inflight: true,
    pendingUpdatesCount: 3, pendingAck: true, lastAckAgeMs: 42, startupBudgetMs: 5000 });
  assert.ok(!JSON.stringify(live).includes(SECRET));

  // Copy isolation: mutating a returned snapshot reaches neither the next
  // snapshot nor the host state behind it.
  const seqBeforeFallbackEmit = f.S.mixerSeq;
  fallback.emit({ base: null, expression: "idle_doze" });
  assert.equal(f.S.mixerSeq, seqBeforeFallbackEmit + 1);
  // Mutate the raw (non-plain) snapshot: only a genuinely detached copy
  // leaves the next snapshot untouched.
  const rawLive = sm.recoverySnapshot();
  rawLive.conductor.generationId = 999;
  rawLive.history[0].kind = "reset";
  rawLive.history.push({ atMs: 0, kind: "reset", target: "none", reason: "none", recoverable: false, recoveryCount: 0, action: "reset" });
  const again = snap();
  assert.equal(again.conductor.generationId, 7, "mutating a returned conductor copy is inert");
  assert.equal(again.history.length, 4, "mutating a returned history copy is inert");
  assert.equal(again.history[0].kind, "fault");

  // The fallback conductor requesting fallback lands in static: its fault
  // is recorded against the fallback target, no further mixer applies.
  fallback.emit({ fallback: true });
  await f.settled();
  history = snap().history;
  assertHistoryShape(history);
  assert.deepEqual(history.at(-2), { atMs: 300, kind: "fault", target: "fallback",
    reason: "conductor-requested-fallback", recoverable: false, recoveryCount: 1, action: "static" });
  assert.deepEqual(history.at(-1), { atMs: 300, kind: "timer", target: "primary", reason: "none",
    recoverable: false, recoveryCount: 1, action: "cancel" }, "landing in static cancels the pending pack retry");
  const seqStatic = f.S.mixerSeq;
  fallback.emit({ base: null, expression: "cry" });
  primary.emit({ base: null, expression: "happy" });
  assert.equal(f.S.mixerSeq, seqStatic, "stale emits apply nothing while static");
  assert.equal(f.S.mixerState, null);
  // Static authority has no live host: the cold fallback reports the
  // default target budget (one startup timeout was recorded above).
  assertConductorShape(snap().conductor);
  assert.deepEqual(snap().conductor, { generationId: 0, strikes: 0, paused: false, inflight: false,
    pendingUpdatesCount: 0, pendingAck: false, lastAckAgeMs: null, startupBudgetMs: 3000 });
});

test("recoverySnapshot records timer arm/fire/cancel and explicit reset, and keeps history across a manual restart", async t => {
  const f = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "startup timeout " + "TOPSECRET-load-6789", recoverable: true } });
  const sm = f.C.stateMachine;
  const snap = () => plain(sm.recoverySnapshot());
  let history = snap().history;
  assertHistoryShape(history);
  assert.deepEqual(history[0], { atMs: 0, kind: "fault", target: "default", reason: "load-failure",
    recoverable: true, recoveryCount: 0, action: "static" });
  assert.deepEqual(history[1], { atMs: 0, kind: "timer", target: "primary", reason: "none",
    recoverable: true, recoveryCount: 1, action: "arm" });
  assert.ok(!JSON.stringify(history).includes("TOPSECRET"), "no raw load reason reaches history");

  await f.advance(999);
  assert.equal(snap().history.length, 2, "no fire before the 1s backoff elapses");
  await f.advance(1);
  history = snap().history;
  assertHistoryShape(history);
  assert.deepEqual(history.map(e => e.action), ["static", "arm", "fire", "static", "arm"],
    "the 1s timer fires, the retry faults again, and the 4s backoff arms");
  assert.deepEqual(history[2], { atMs: 1000, kind: "timer", target: "primary", reason: "none",
    recoverable: true, recoveryCount: 1, action: "fire" });
  assert.equal(history[4].recoveryCount, 2);

  // A manual reset cancels the pending timer (recorded before the reset
  // entry) and restarts on the same attachment without clearing history.
  sm.resetAndRetry();
  await f.settled();
  history = snap().history;
  assertHistoryShape(history);
  const cancelAt = history.findIndex(e => e.kind === "timer" && e.action === "cancel");
  const resetAt = history.findIndex(e => e.kind === "reset");
  assert.ok(cancelAt > 0 && resetAt === cancelAt + 1, "timer cancel immediately precedes the reset entry");
  assert.deepEqual(history[resetAt], { atMs: 1000, kind: "reset", target: "static", reason: "none",
    recoverable: false, recoveryCount: 0, action: "reset" });
  assert.deepEqual(history[0], { atMs: 0, kind: "fault", target: "default", reason: "load-failure",
    recoverable: true, recoveryCount: 0, action: "static" }, "the pre-reset history survives the manual restart");
  assert.deepEqual(history.at(-2), { atMs: 1000, kind: "fault", target: "default", reason: "load-failure",
    recoverable: true, recoveryCount: 0, action: "static" }, "the fresh attempt faults with a replenished count");
  assert.equal(history.at(-1).action, "arm");
  assert.equal(history.at(-1).recoveryCount, 1, "the replenished budget arms the 1s retry again");
});

test("recoverySnapshot ring keeps only the newest 16 entries and records the visibility retry", async t => {
  let loads = 0;
  const SECRET = "TOPSECRET-strike-oidc";
  const f = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: () => ++loads <= 5 ? { status: "fallback", reason: "startup timeout " + SECRET, recoverable: true } : false });
  const sm = f.C.stateMachine;
  const show = () => { f.S.doc.hidden = true; sm.syncVisibility(f.S); f.S.doc.hidden = false; sm.syncVisibility(f.S); };
  await f.advance(1000);
  await f.advance(4000);
  await f.advance(15_000);
  await f.advance(60_000);
  assert.equal(f.hosts.length, 5, "initial attempt plus four automatic retries");
  assert.equal(sm.recoveryState(), "locked");
  let history = plain(sm.recoverySnapshot()).history;
  assertHistoryShape(history);
  assert.equal(history.length, 13, "two entries for the initial fault, three per retry, two for the last");
  assert.deepEqual(history.map(e => e.action), ["static", "arm", "fire", "static", "arm", "fire", "static", "arm", "fire", "static", "arm", "fire", "static"]);

  await f.advance(15_000);
  show();
  await f.settled();
  assert.equal(f.hosts.length, 6, "the visibility return spends the locked retry");
  history = plain(sm.recoverySnapshot()).history;
  assertHistoryShape(history);
  assert.deepEqual(history.at(-1), { atMs: 95_000, kind: "visibility", target: "primary", reason: "none",
    recoverable: true, recoveryCount: 4, action: "retry" });

  // Five strike faults overflow the ring: only the newest 16 entries
  // survive, still in chronological order and fully redacted.
  for (let i = 0; i < 5; i++) f.hosts.at(-1).diagnostic({ kind: "strike", message: "self-time " + SECRET });
  await f.settled();
  history = plain(sm.recoverySnapshot()).history;
  assertHistoryShape(history);
  assert.equal(history.length, 16);
  assert.deepEqual(history[0], { atMs: 1000, kind: "fault", target: "default", reason: "load-failure",
    recoverable: true, recoveryCount: 1, action: "static" }, "the three oldest entries were evicted");
  assert.ok(history.some(e => e.kind === "visibility"), "the visibility retry survives inside the ring");
  assert.ok(history.slice(-5).every(e => e.kind === "fault" && e.reason === "host-strike" && e.action === "interrupt"));
  assert.ok(!JSON.stringify(history).includes(SECRET));
});

test("recoverySnapshot falls back to a cold conductor for null/throwing host snapshots and after detach", async t => {
  const f = await fixture(t, { manualTimers: true });
  const sm = f.C.stateMachine;
  const cold = { generationId: 0, strikes: 0, paused: false, inflight: false,
    pendingUpdatesCount: 0, pendingAck: false, lastAckAgeMs: null, startupBudgetMs: 2000 };
  f.hosts[0].conductorSnapshot = () => null;
  assert.deepEqual(plain(sm.recoverySnapshot()).conductor, cold, "a null host snapshot yields the cold primary snapshot");
  f.hosts[0].conductorSnapshot = () => { throw new Error("boom"); };
  assert.deepEqual(plain(sm.recoverySnapshot()).conductor, cold, "a throwing host snapshot yields the cold primary snapshot");
  f.hosts[0].conductorSnapshot = () => ({ generationId: -1, strikes: 1.5, paused: "yes", inflight: 1,
    pendingUpdatesCount: -2, pendingAck: 1, lastAckAgeMs: Infinity, startupBudgetMs: -5 });
  assert.deepEqual(plain(sm.recoverySnapshot()).conductor, cold, "non-finite and wrongly-typed fields are coerced to the cold values");
  sm.detach();
  const detached = plain(sm.recoverySnapshot());
  assert.deepEqual(detached.history, [], "no attachment, no history");
  assert.deepEqual(detached.conductor, cold, "no attachment still reports a cold primary conductor");
});

// --- 261223 phase 1: single charge, healthy-default wake, hostReason ---

// Drive a permanently failing pack through its four charged retries to
// the transient latch behind a healthy default, with a wake pending.
async function drivePackToLatchedWake(f) {
  await f.advance(300);
  await f.advance(1000);
  await f.advance(300);
  await f.advance(4000);
  await f.advance(300);
  await f.advance(15_000);
  await f.advance(300);
  await f.advance(60_000);
  await f.advance(300);
}
const alwaysFailPack = counter => next => {
  if (next.scriptText !== PACK) return false;
  counter.loads++;
  return { status: "fallback", reason: "bridge timeout", recoverable: true };
};

test("healthy default protection: exhausted pack stays latched behind the serving default and the wake retries it once", async t => {
  const counter = { loads: 0 };
  const f = await fixture(t, { manualTimers: true, packLoadFail: alwaysFailPack(counter) });
  const sm = f.C.stateMachine;
  await drivePackToLatchedWake(f);
  assert.equal(counter.loads, 5, "initial generation plus four charged restarts");
  assert.equal(sm.diagnostics().attachment.packFailed, true, "primary pack latched transiently");
  assert.equal(sm.diagnostics().attachment.defaultFailed, false, "the default conductor never failed");
  assert.equal(sm.isUpdateActive(), true, "the healthy default keeps animating the stage");
  assert.equal(sm.recoveryState(), "", "pill hidden while the default serves");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  assert.equal(sm.diagnostics().attachment.recoveryPending, false);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4, "five handoffs, four charges: handoffs are free");
  assert.equal(sm.diagnostics().attachment.recoveryWindowMax, 12);
  assert.equal(f.timerCount(), 1, "only the wake timer is pending");
  // Wake fires at lastCharge + 120s: backoff resets, the transient latch
  // clears, exactly one charge is spent, and the pack is attempted again.
  await f.advance(119_699);
  assert.equal(counter.loads, 5, "wake has not fired before its cooldown");
  await f.advance(1);
  await f.advance(300);
  assert.equal(counter.loads, 6, "the wake made one fresh pack attempt");
  assert.equal(sm.diagnostics().attachment.autoWakePending, false);
  assert.equal(sm.diagnostics().attachment.recoveryPending, true, "the failed wake attempt armed the 1s retry");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 5, "the wake charged exactly once");
  assert.equal(sm.diagnostics().attachment.packFailed, false, "the cleared latch did not strand the retry");
  const wakeEntry = plain(sm.recoverySnapshot()).history.find(e => e.action === "auto-wake");
  assert.ok(wakeEntry, "the wake fire is recorded");
  assert.equal(wakeEntry.kind, "timer");
  assert.equal(wakeEntry.target, "primary");
  assert.equal(wakeEntry.recoveryCount, 0, "the wake reset the backoff index before charging");
});

test("(6760) default fault after its healthy reset during a pending pack wake: ordinary recovery owns the restart", async t => {
  const counter = { loads: 0 };
  const f = await fixture(t, { manualTimers: true, packLoadFail: alwaysFailPack(counter) });
  const sm = f.C.stateMachine;
  await drivePackToLatchedWake(f);
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  const defaultHost = f.hosts.at(-1);
  assert.equal(defaultHost.loads.at(-1).scriptText, DEFAULT);
  // The healthy default completes a clean 30s streak: the backoff index
  // resets, but the pack latch and its wake survive untouched.
  const staleCallbacks = f.pendingTimerCallbacks();
  defaultHost.emit({ base: null, expression: "happy" });
  await f.advance(30_000);
  assert.equal(sm.diagnostics().attachment.recoveryCount, 0, "healthy reset cleared the backoff index");
  assert.equal(sm.diagnostics().attachment.packFailed, true, "the pack latch survives the default healthy reset");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true, "the pack wake is still pending");
  // The default now faults: ordinary recovery (not the wake) must own
  // the restart, with no stale wake callback and no second charge.
  defaultHost.diagnostic({ kind: "fallback", message: "stalled SECRET", recoverable: true, hostReason: "hard-stall" });
  await f.settled();
  assertStaticStage(f);
  assert.equal(sm.diagnostics().attachment.autoWakePending, false, "ordinary recovery cancelled the wake");
  assert.equal(sm.diagnostics().attachment.recoveryPending, true, "the 1s ordinary retry is pending");
  const staticEntry = plain(sm.recoverySnapshot()).history.find(e => e.action === "static" && e.hostReason === "hard-stall");
  assert.ok(staticEntry, "the default fault lands in static with its closed code");
  assert.equal(staticEntry.reason, "host-fallback");
  await f.advance(1000);
  assert.equal(counter.loads, 6, "ordinary recovery attempted the pack exactly once");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 5, "one charge for the ordinary restart, none for the dead wake");
  assert.equal(sm.diagnostics().attachment.packFailed, false,
    "the transient latch was cleared for the restart instead of stranding it on the default");
  for (const stale of staleCallbacks) stale();
  await f.settled();
  assert.equal(counter.loads, 6, "forced stale wake/healthy callbacks spawn nothing");
  await f.advance(300);
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT, "the next generation serves the default again");
  assert.equal(sm.diagnostics().attachment.autoWakePending, false, "no stale wake re-armed behind ordinary recovery");
});

test("hostReason rides runtime strike/fallback entries for every target and startup load() results, never non-host entries or unknown codes", async t => {
  const f = await fixture(t, { manualTimers: true });
  const sm = f.C.stateMachine;
  const primary = f.hosts[0];
  primary.diagnostic({ kind: "strike", message: "self time", recoverable: true, hostReason: "self-budget" });
  await f.settled();
  primary.diagnostic({ kind: "fallback", message: "stalled", recoverable: true, hostReason: "hard-stall" });
  await f.settled();
  await f.advance(300);
  const fallback = f.hosts.at(-1);
  assert.equal(fallback.loads.at(-1).scriptText, DEFAULT);
  let history = plain(sm.recoverySnapshot()).history;
  assertHistoryShape(history);
  const strike = history.find(e => e.reason === "host-strike");
  assert.equal(strike.hostReason, "self-budget", "primary strike carries its triggering code");
  const faultEntries = history.filter(e => e.reason === "host-fallback");
  assert.deepEqual(faultEntries.map(e => [e.target, e.hostReason]),
    [["primary", "hard-stall"], ["fallback", "hard-stall"]],
    "primary fault and fallback activation both carry the runtime code");
  const arm = history.find(e => e.action === "arm");
  assert.equal(Object.hasOwn(arm, "hostReason"), false, "non-host timer entries carry no hostReason");
  // The fallback conductor strikes with an unknown code and then faults
  // with a known one: unknown degrades to omission, known passes through.
  fallback.diagnostic({ kind: "strike", message: "x TOPSECRET-code", recoverable: true, hostReason: "bogus-secret" });
  await f.settled();
  fallback.diagnostic({ kind: "fallback", message: "stalled", recoverable: true, hostReason: "call-timeout" });
  await f.settled();
  history = plain(sm.recoverySnapshot()).history;
  assertHistoryShape(history);
  const fallbackStrike = history.filter(e => e.reason === "host-strike" && e.target === "fallback").at(-1);
  assert.equal(Object.hasOwn(fallbackStrike, "hostReason"), false, "an unknown host code is omitted, not stored");
  assert.ok(!JSON.stringify(history).includes("TOPSECRET"), "no raw code or message reaches history");
  const fallbackFault = history.filter(e => e.reason === "host-fallback" && e.target === "fallback").at(-1);
  assert.equal(fallbackFault.hostReason, "call-timeout", "fallback-target runtime fault carries its code");

  // Startup: the load() fallback result transports the code (6759) for a
  // primary pack failure, landing on both handoff entries.
  let packLoads = 0;
  const f2 = await fixture(t, { manualTimers: true,
    packLoadFail: next => next.scriptText === PACK && ++packLoads === 1
      ? { status: "fallback", reason: "booted never ready SECRET", recoverable: true, hostReason: "init-timeout" } : false });
  await f2.advance(300);
  const startup = plain(f2.C.stateMachine.recoverySnapshot()).history;
  assertHistoryShape(startup);
  assert.deepEqual(startup.filter(e => e.hostReason).map(e => [e.target, e.reason, e.hostReason]),
    [["primary", "load-failure", "init-timeout"], ["default", "load-failure", "init-timeout"]],
    "startup primary failure carries its code on the fault and handoff entries");
  assert.ok(!JSON.stringify(startup).includes("SECRET"), "the raw startup reason never reaches history");

  // Startup default failure: the static entry carries the load() code.
  const f3 = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "bridge never hello SECRET", recoverable: true, hostReason: "bridge-timeout" } });
  const defaultStartup = plain(f3.C.stateMachine.recoverySnapshot()).history;
  assertHistoryShape(defaultStartup);
  const staticEntry = defaultStartup.find(e => e.action === "static");
  assert.equal(staticEntry.hostReason, "bridge-timeout");
  assert.ok(!JSON.stringify(defaultStartup).includes("SECRET"));
});

// --- 261223 item 4 (remaining): wake clock edges, stale wakes, cap slide ---

// Drive a permanently failing default conductor to the backoff lock:
// initial load plus four charged retries, then only the wake remains
// (due 120s after the last charge).
async function driveStaticDefaultToWake(f) {
  await f.advance(1000);
  await f.advance(4000);
  await f.advance(15_000);
  await f.advance(60_000);
}
const alwaysFailDefault = { status: "fallback", reason: "startup timeout", recoverable: true };

test("wake freezes while paused and fires only its frozen remainder after resume; a document return spends it exactly once", async t => {
  const f = await fixture(t, { missing: true, manualTimers: true, defaultLoadFail: alwaysFailDefault });
  const sm = f.C.stateMachine;
  await driveStaticDefaultToWake(f);
  assert.equal(f.hosts.length, 5);
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  await f.advance(30_000);
  const [staleWake] = f.pendingTimerCallbacks();
  f.S.characterHidden = true;
  sm.syncVisibility(f.S);
  assert.equal(f.timerCount(), 0, "suspension disarms the wake timer");
  await f.advance(600_000);
  assert.equal(f.hosts.length, 5, "no wake fires while character-paused, even past its due time");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true, "the frozen wake is still owned while paused");
  f.S.characterHidden = false;
  sm.syncVisibility(f.S);
  assert.equal(f.timerCount(), 1, "resume re-arms the wake with its frozen remainder");
  staleWake();
  await f.settled();
  assert.equal(f.hosts.length, 5, "the suspended attempt's stale callback is inert");
  await f.advance(89_999);
  assert.equal(f.hosts.length, 5, "90s remained when paused; 1ms early is still early");
  await f.advance(1);
  assert.equal(f.hosts.length, 6, "the wake fires exactly at its frozen remainder");
  assert.equal(sm.diagnostics().attachment.autoWakePending, false);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 1, "aged-out charges pruned; the wake charged exactly once");

  const f2 = await fixture(t, { missing: true, manualTimers: true, defaultLoadFail: alwaysFailDefault });
  await driveStaticDefaultToWake(f2);
  const show2 = () => { f2.S.doc.hidden = true; f2.C.stateMachine.syncVisibility(f2.S); f2.S.doc.hidden = false; f2.C.stateMachine.syncVisibility(f2.S); };
  show2();
  await f2.settled();
  assert.equal(f2.hosts.length, 5, "a visibility return inside the cooldown is refused");
  assert.equal(f2.C.stateMachine.diagnostics().attachment.autoWakePending, true, "the refused return preserves the wake");
  assert.equal(f2.C.stateMachine.diagnostics().attachment.recoveryWindowUsed, 4, "the refused return charges nothing");
  f2.S.doc.hidden = true;
  f2.C.stateMachine.syncVisibility(f2.S);
  await f2.advance(300_000);
  assert.equal(f2.hosts.length, 5, "no wake fires while document-hidden, even past its due time");
  f2.S.doc.hidden = false;
  f2.C.stateMachine.syncVisibility(f2.S);
  await f2.settled();
  assert.equal(f2.hosts.length, 6, "the document return spends exactly one restart, not wake plus visibility");
  assert.equal(f2.C.stateMachine.diagnostics().attachment.autoWakePending, true, "the failed return attempt re-arms the next wake instead of double-firing the spent one");
  assert.equal(f2.C.stateMachine.diagnostics().attachment.recoveryWindowUsed, 5, "one charge for the spent wake");
});

test("wake fired while paused without a visibility pass suspends itself at zero remainder and spends nothing", async t => {
  const f = await fixture(t, { missing: true, manualTimers: true, defaultLoadFail: alwaysFailDefault });
  const sm = f.C.stateMachine;
  await driveStaticDefaultToWake(f);
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  const [wakeCallback] = f.pendingTimerCallbacks();
  f.S.characterHidden = true;
  await f.advance(120_000);
  assert.equal(f.hosts.length, 5, "the due wake fired while paused and restarted nothing");
  assert.equal(f.timerCount(), 0, "the wake suspended itself instead of re-arming");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true, "ownership survives the paused fire");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4, "the paused fire spent no charge");
  wakeCallback();
  await f.settled();
  assert.equal(f.hosts.length, 5, "re-invoking the consumed callback is inert");
  f.S.characterHidden = false;
  sm.syncVisibility(f.S);
  await f.advance(1);
  assert.equal(f.hosts.length, 6, "resume fires the zero-remainder wake exactly once");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 5, "exactly one charge when it finally fires");
  assert.equal(sm.diagnostics().attachment.autoWakePending, false);
});

async function driveDefaultCycles(f, cycles, idleMs = 0) {
  const fault = () => f.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  for (let cycle = 0; cycle < cycles; cycle++) {
    fault();
    await f.settled();
    await f.advance(1000);
    f.hosts.at(-1).emit({ base: null, expression: "happy" });
    await f.advance(30_000 + idleMs);
  }
  return fault;
}

for (const [label, idleMs, steps, usedAfterWake, wakeAfter] of [
  ["window term later than cooldown", 0, [119_999, 1, 152_999, 1], 12, true],
  ["cooldown term later than window", 30_000, [62_999, 1, 56_999, 1], 11, false],
]) test("both wake terms apply: " + label + " governs the wake fire", async t => {
  let loads = 0;
  const f = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: () => ++loads > 9 ? alwaysFailDefault : false });
  const sm = f.C.stateMachine;
  const fault = await driveDefaultCycles(f, 8, idleMs);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 8, "eight charges banked across healthy resets");
  assert.equal(sm.diagnostics().attachment.recoveryCount, 0);
  fault();
  await f.settled();
  await f.advance(1000);
  await f.advance(4000);
  await f.advance(15_000);
  await f.advance(60_000);
  assert.equal(f.hosts.length, 13, "the four-charge burst filled the window and exhausted backoff");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 12);
  assert.equal(sm.diagnostics().attachment.recoveryWindowMax, 12);
  assert.equal(sm.diagnostics().attachment.recoveryCount, 4);
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  assert.equal(sm.recoveryState(), "locked");
  assert.equal(f.timerCount(), 1, "only the wake timer remains");
  for (const [index, step] of steps.entries()) {
    await f.advance(step);
    if (index < steps.length - 1) assert.equal(f.hosts.length, 13, "neither term alone fires the wake early (step " + index + ")");
  }
  assert.equal(f.hosts.length, 14, "the wake fires at the later of the two terms");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, usedAfterWake, "one wake charge after pruning aged charges");
  assert.equal(sm.diagnostics().attachment.autoWakePending, wakeAfter, wakeAfter
    ? "the wake charge refilled the window, so the failed wake attempt re-arms a cap wake"
    : "the window had room, so the failed wake attempt arms ordinary backoff instead");
});

test("early wake fire while the window is still full re-arms without charging, clamped to the 1000ms minimum", async t => {
  const f = await fixture(t, { missing: true, manualTimers: true });
  const sm = f.C.stateMachine;
  const fault = await driveDefaultCycles(f, 12);
  fault();
  await f.settled();
  assert.equal(f.hosts.length, 13);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 12);
  assert.equal(sm.diagnostics().attachment.recoveryCount, 0, "cap-only lock: backoff term closed");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  assert.equal(sm.recoveryState(), "locked");
  await f.advance(228_500);
  const [earlyWake] = f.pendingTimerCallbacks();
  earlyWake();
  await f.settled();
  assert.equal(f.hosts.length, 13, "the early fire restarted nothing");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 12, "the early fire charged nothing");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true, "the wake re-armed itself");
  assert.equal(plain(sm.recoverySnapshot()).history.some(e => e.action === "auto-wake"), false, "no wake fire was recorded");
  await f.advance(500);
  assert.equal(f.hosts.length, 13, "window opened but the 1000ms-clamped re-arm has not elapsed");
  await f.advance(499);
  assert.equal(f.hosts.length, 13);
  await f.advance(1);
  assert.equal(f.hosts.length, 14, "the re-armed wake fires once, 1000ms after the early fire");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 12, "aged-out charge pruned, exactly one wake charge");
  assert.equal(sm.diagnostics().attachment.autoWakePending, false);
  assert.equal(sm.isUpdateActive(), true);
});

test("stale wake callbacks are inert after reset, script revision, engine switch, and detach", async t => {
  const drive = async () => {
    const f = await fixture(t, { missing: true, manualTimers: true, defaultLoadFail: alwaysFailDefault });
    await driveStaticDefaultToWake(f);
    assert.equal(f.C.stateMachine.diagnostics().attachment.autoWakePending, true);
    return f;
  };

  const fReset = await drive();
  const [staleReset] = fReset.pendingTimerCallbacks();
  fReset.C.stateMachine.resetAndRetry();
  await fReset.settled();
  assert.equal(fReset.hosts.length, 6, "manual reset makes its own fresh attempt");
  staleReset();
  await fReset.settled();
  assert.equal(fReset.hosts.length, 6, "stale wake after reset spawns nothing");
  assert.equal(fReset.C.stateMachine.diagnostics().attachment.recoveryWindowUsed, 0, "stale wake after reset charges nothing");
  await fReset.advance(1000);
  assert.equal(fReset.hosts.length, 7, "only the reset attempt's own retry fires");
  assert.equal(fReset.C.stateMachine.diagnostics().attachment.recoveryWindowUsed, 1);

  const revCounter = { loads: 0 };
  const fRev = await fixture(t, { manualTimers: true, packLoadFail: alwaysFailPack(revCounter) });
  await drivePackToLatchedWake(fRev);
  assert.equal(fRev.C.stateMachine.diagnostics().attachment.autoWakePending, true);
  const [staleRev] = fRev.pendingTimerCallbacks();
  const revHostsBefore = fRev.hosts.length;
  fRev.script("r2");
  await fRev.settled();
  await fRev.advance(300);
  assert.equal(fRev.hosts.length, revHostsBefore + 2, "revision pack attempt plus its default replacement");
  staleRev();
  await fRev.settled();
  assert.equal(fRev.hosts.length, revHostsBefore + 2, "stale wake after revision spawns nothing");
  assert.equal(fRev.C.stateMachine.diagnostics().attachment.recoveryWindowUsed, 4, "stale wake after revision charges nothing");
  await fRev.advance(1000);
  await fRev.advance(300);
  assert.equal(fRev.hosts.length, revHostsBefore + 4, "only the revision attempt's own retry fires");
  assert.equal(fRev.C.stateMachine.diagnostics().attachment.recoveryWindowUsed, 5, "revision kept the window; its retry charged once");

  const fEngine = await drive();
  const [staleEngine] = fEngine.pendingTimerCallbacks();
  fEngine.C.stateMachine.setBuiltin("pack", true);
  await fEngine.settled();
  assert.equal(fEngine.hosts.length, 6, "engine switch makes its own fresh attempt");
  staleEngine();
  await fEngine.settled();
  assert.equal(fEngine.hosts.length, 6, "stale wake after engine switch spawns nothing");
  assert.equal(fEngine.C.stateMachine.diagnostics().attachment.recoveryWindowUsed, 4, "stale wake after engine switch charges nothing");

  const fStop = await drive();
  const [staleStop] = fStop.pendingTimerCallbacks();
  fStop.C.stateMachine.detach();
  await fStop.settled();
  staleStop();
  await fStop.settled();
  assert.equal(fStop.hosts.length, 5, "stale wake after stop spawns nothing");
  assert.equal(fStop.C.stateMachine.diagnostics().attachment, null, "detached attachment reports no wake");
});

test("clean reversible primary reclaim cancels a pending wake for free and a later handoff is fresh", async t => {
  const f = await fixture(t, { manualTimers: true });
  const sm = f.C.stateMachine;
  const primary = f.hosts[0];
  primary.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "reversible fallback beside the live primary");
  const faultFallback = () => f.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  for (const delay of [1000, 4000, 15_000, 60_000]) {
    faultFallback();
    await f.settled();
    await f.advance(delay);
    await f.advance(300);
  }
  faultFallback();
  await f.settled();
  assert.equal(f.hosts.length, 6);
  assert.equal(primary.disposed, false, "primary stayed live beside the lock");
  assert.equal(sm.recoveryState(), "locked");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4);
  const [staleWake] = f.pendingTimerCallbacks();
  primary.emit({ base: null, expression: "happy" });
  assert.equal(f.S.mixerState.expression, "happy", "live primary reclaims the stage");
  assert.equal(sm.isUpdateActive(), true);
  assert.equal(sm.recoveryState(), "");
  assert.equal(sm.diagnostics().attachment.autoWakePending, false, "reclaim cancels the wake");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4, "reclaim is free: no wake charge, no handoff charge");
  assert.equal(f.hosts.length, 6, "reclaim spawns nothing");
  staleWake();
  await f.settled();
  await f.advance(180_000);
  assert.equal(f.hosts.length, 6, "cancelled wake and its stale callback never restart");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4);
  primary.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 7, "a later reversible handoff spawns a fresh default host");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4, "the fresh handoff is still free");
});

test("permanent primary fallback clears a pending wake without restarting or charging", async t => {
  const f = await fixture(t, { manualTimers: true });
  const sm = f.C.stateMachine;
  const primary = f.hosts[0];
  primary.emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "reversible fallback beside the live primary");

  const faultFallback = () => f.hosts.at(-1).diagnostic({ kind: "fallback", message: "transient", recoverable: true });
  for (const delay of [1000, 4000, 15_000, 60_000]) {
    faultFallback();
    await f.settled();
    await f.advance(delay);
    await f.advance(300);
  }
  faultFallback();
  await f.settled();
  assert.equal(f.hosts.length, 6);
  assert.equal(primary.disposed, false, "primary stayed live beside the lock");
  assert.equal(sm.recoveryState(), "locked");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4);

  primary.diagnostic({ kind: "fallback", message: "deterministic boom", recoverable: false });
  await f.settled();
  assert.equal(sm.diagnostics().attachment.autoWakePending, false, "permanent latch clears the pending wake immediately");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4, "permanent latch spends no recovery charge");
  assert.equal(f.timerCount(), 0, "permanent latch leaves no wake timer");

  await f.advance(120_000);
  assert.equal(f.hosts.length, 6, "cleared wake never restarts the fallback");
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 4, "no later wake charge occurs");
});

test("cap sliding open during the gated replacement load is honored: retry arms instead of wake, and the capped handoff stays free", async t => {
  let releaseGate = null;
  let gatePromise = null;
  const f = await fixture(t, { manualTimers: true,
    packLoadFail: { status: "fallback", reason: "bridge timeout", recoverable: true },
    defaultLoadGate: async () => { if (gatePromise) await gatePromise; } });
  const sm = f.C.stateMachine;
  const used = () => sm.diagnostics().attachment.recoveryWindowUsed;
  for (let step = 0; step < 4000 && used() < 12; step++) {
    await f.advance(1000);
    const host = f.hosts.at(-1);
    if (host && !host.disposed && host.loads.at(-1)?.scriptText === DEFAULT) host.emit({ base: null, expression: "happy" });
  }
  assert.equal(used(), 12, "rolling window filled by charged pack restarts");
  gatePromise = new Promise(resolve => { releaseGate = resolve; });
  const hostsBefore = f.hosts.length;
  f.script("r2");
  await f.settled();
  await f.advance(300);
  await f.settled();
  assert.equal(f.hosts.length, hostsBefore + 2, "revision pack host plus gated default host");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT, "replacement default load is gated");
  assert.equal(used(), 12, "window still full when the replacement began");
  for (let step = 0; step < 2000 && used() === 12; step++) await f.advance(1000);
  assert.equal(used(), 11, "oldest charge aged out while the load was gated");
  releaseGate();
  gatePromise = null;
  await f.settled();
  await f.settled();
  assert.equal(sm.diagnostics().attachment.mode, "default", "the healthy default serves after the gated load");
  assert.equal(sm.diagnostics().attachment.recoveryPending, true, "schedule rechecked eligibility after the wait and armed the pack retry");
  assert.equal(sm.diagnostics().attachment.autoWakePending, false, "no wake armed behind the reopened window");
  assert.equal(used(), 11, "the replacement handoff itself was free");
  await f.advance(1000);
  await f.advance(300);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 12, "the reopened retry charged exactly once");
  assert.equal(sm.diagnostics().attachment.packFailed, true, "pack latched again at the refilled cap");
  assert.equal(sm.diagnostics().attachment.mode, "default", "startup replacement still spawns the healthy default at cap");
  assert.equal(sm.isUpdateActive(), true);
  assert.equal(sm.recoveryState(), "", "no pill while the default serves at cap");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true, "cap-only wake armed behind the healthy default");
  assert.equal(sm.diagnostics().attachment.recoveryPending, false);
});

test("hostReason rides the runtime fallback load() result and unknown startup codes are omitted", async t => {
  const f = await fixture(t, { manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "worker never ready SECRET", recoverable: true, hostReason: "worker-start-timeout" } });
  const sm = f.C.stateMachine;
  f.hosts[0].diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f.settled();
  await f.advance(300);
  const history = plain(sm.recoverySnapshot()).history;
  assertHistoryShape(history);
  const staticEntry = history.find(e => e.action === "static");
  assert.equal(staticEntry.target, "fallback");
  assert.equal(staticEntry.reason, "load-failure");
  assert.equal(staticEntry.hostReason, "worker-start-timeout", "fallbackSandbox load() result transports its closed code");
  assert.ok(!JSON.stringify(history).includes("SECRET"));

  const f2 = await fixture(t, { missing: true, manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "startup SECRET", recoverable: true, hostReason: "bogus-secret" } });
  const startup = plain(f2.C.stateMachine.recoverySnapshot()).history;
  assertHistoryShape(startup);
  const unknownStatic = startup.find(e => e.action === "static");
  assert.equal(Object.hasOwn(unknownStatic, "hostReason"), false, "an unknown startup code is omitted, not stored");
  assert.ok(!JSON.stringify(startup).includes("SECRET"));
  assert.ok(!JSON.stringify(startup).includes("bogus"));
});

test("runtime fallbackSandbox still spawns the healthy default for free at the rolling cap", async t => {
  const f = await fixture(t, { manualTimers: true });
  const sm = f.C.stateMachine;
  const faultPrimary = () => f.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  for (let cycle = 0; cycle < 12; cycle++) {
    faultPrimary();
    await f.settled();
    await f.advance(300);
    assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT, "cycle " + cycle + ": safety fallback serves during the retry wait");
    await f.advance(1000);
    assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, PACK, "cycle " + cycle + ": the charged retry restarts the pack");
    f.hosts.at(-1).emit({ base: null, expression: "happy" });
    await f.advance(30_000);
    assert.equal(sm.diagnostics().attachment.recoveryCount, 0, "healthy reset between cycles");
  }
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 12, "twelve charged restarts fill the window");
  const hostsBefore = f.hosts.length;
  faultPrimary();
  await f.settled();
  await f.advance(300);
  assert.equal(f.hosts.length, hostsBefore + 1, "at cap the runtime fault still spawns a default host");
  assert.equal(f.hosts.at(-1).loads.at(-1).scriptText, DEFAULT);
  assert.equal(sm.diagnostics().attachment.recoveryWindowUsed, 12, "the capped safety handoff is free");
  assert.equal(sm.diagnostics().attachment.packFailed, true, "pack latched transiently at cap");
  assert.equal(sm.diagnostics().attachment.autoWakePending, true, "cap wake armed behind the healthy default");
  assert.equal(sm.diagnostics().attachment.recoveryPending, false);
  assert.equal(sm.diagnostics().attachment.mode, "fallback", "the default conductor serves at cap");
  assert.equal(sm.isUpdateActive(), true);
  assert.equal(sm.recoveryState(), "", "no pill while the default serves at cap");
});
