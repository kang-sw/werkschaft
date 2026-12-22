const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { loadCompanion } = require("./testdata/companion-vrm-test-support.cjs");

const source = name => fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-" + name + ".js"), "utf8");
const moduleUrl = name => pathToFileURL(path.join(__dirname, "../../frontend/src", name + ".ts")).href;
const flush = () => new Promise(resolve => setImmediate(resolve));
const plain = value => JSON.parse(JSON.stringify(value));
const DEFAULT = "export function update() {} // default";
const PACK = "export function update() {} // pack";
const response = (status, text) => ({ ok: status === 200, status,
  headers: { get: key => key === "X-Companion-Script-Digest" ? "default-rev" : null }, text: async () => text });

async function fixture(t, options = {}) {
  const lib = await import(moduleUrl("companion-state-machine"));
  const hosts = [], requests = [], reports = [], channels = [], flags = [], applied = [], classic = [], spawns = [], memoryRequests = [];
  let channelHandler, switchCallback, markCallback;
  let now = 0, nextTimerId = 1;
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
    const events = [];
    const api = {
      events, loads: [], contexts: [], commitMemory: hostOptions.commitMemory, hostOptions,
      onDiagnostic(fn) { diagnostic = fn; return () => {}; },
      onMixerState(fn) { mixer = fn; return () => {}; },
      onSwapLaptop(fn) { swap = fn; return () => {}; },
      contract: () => spec?.scriptText === PACK && options.legacy ? "legacy" : "update",
      isUpdateActive: () => !disposed,
      state: () => ({ status: "active" }),
      queueEvent(event) { assert.equal(disposed, false); events.push(plain(event)); },
      setPaused(value) { api.paused = value; },
      async load(next) {
        spec = next; api.loads.push(next);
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
      dispose() { disposed = true; },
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
  return { C, S, pack, hosts, requests, reports, channels, flags, applied, classic, spawns, breakouts, warnings, context, memoryRequests,
    attach, settled, advance, timerCount: () => fakeTimers.size, get resets() { return resets; },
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
  assert.equal(f.timerCount(), 0, "recovery budget exhausted");
  assertStaticStage(f);
  assert.equal(sm.recoveryState(), "locked");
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
  assert.equal(f.timerCount(), 0);
  assert.equal(f.C.stateMachine.recoveryState(), "locked");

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
  assert.equal(fExhausted.timerCount(), 0, "4 auto retries exhausted");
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
  assert.equal(fPreserve.timerCount(), 0);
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
  f.hosts[0].emit({ base: null, expression: "happy" });
  assert.equal(f.S.mixerState.expression, "happy", "the primary returns and reclaims the stage");
  assert.equal(f.C.stateMachine.isUpdateActive(), true);
  f.hosts[0].emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "a failed default conductor is never recreated automatically");
  assertStaticStage(f);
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
