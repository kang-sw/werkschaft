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
  const hosts = [], requests = [], reports = [], channels = [], flags = [], applied = [], classic = [], spawns = [];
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
  const { C, context } = loadCompanion({ ...timerGlobals, fetch: async url => {
    // The memory bootstrap shares this fetch; answer it empty (404) outside
    // the script-request accounting below (it is not a script fetch).
    if (String(url).includes("/state-machine/memory")) return response(404, "");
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
  function sandbox() {
    let diagnostic, mixer, swap, spec, disposed = false, tickStopped = false;
    const events = [];
    const api = {
      events, loads: [], contexts: [],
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
  return { C, S, pack, hosts, requests, reports, channels, flags, applied, classic, spawns, breakouts, warnings, context,
    attach, settled, advance, timerCount: () => fakeTimers.size, get resets() { return resets; },
    get retryMixerCalls() { return retryMixerCalls; },
    script: etag => channelHandler({ data: { type: "script", packId: pack.id, etag } }),
    marks: () => markCallback, switches: () => switchCallback };
}

for (const [label, options, status] of [
  ["legacy contract", { legacy: true }, "active"],
  ["fetch failure", { packHTTP: 404 }, "fallback"],
  ["load failure", { packLoadFail: true }, "fallback"],
  ["declared missing script", { missing: true }, "none"],
  ["never-loaded script", { noScript: true }, "none"],
  ["builtin preference", { builtin: true }, "builtin"],
]) test(label + " runs the default conductor against the pack catalog", async t => {
  const f = await fixture(t, options);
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
test("non-recoverable default-conductor failure leaves one static fallback and never retries", async t => {
  const f = await fixture(t, { missing: true, manualTimers: true, ...options });
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 1);
  assertStaticStage(f);
  const count = f.hosts.length;
  f.C.stateMachine.retry("pack");
  f.S.runner.fire("session.error", 10);
  await f.advance(60_000);
  assert.equal(f.hosts.length, count);
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 1);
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
    defaultLoadFail: () => (++loads <= 3 ? { status: "fallback", reason: "startup timeout", recoverable: true } : false),
  });
  const sm = f.C.stateMachine;
  assertStaticStage(f);
  assert.equal(sm.diagnostics().attachment.recoveryPending, true);
  await f.advance(1000);
  await f.advance(4000);
  assert.equal(f.hosts.length, 3);
  assert.equal(f.timerCount(), 0, "recovery budget exhausted");
  assertStaticStage(f);
  const diag = sm.diagnostics();
  assert.equal(diag.attachment.recoveryCount, 2);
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
  assert.match(ring[0].msg, /static fallback, retry 1\/2: startup timeout/);
  assert.match(ring[1].msg, /static fallback, retry 2\/2: startup timeout/);
  assert.match(ring.at(-1).msg, /static fallback, recovery exhausted: startup timeout/);

  // The dump collector snapshots the same status and diagnostics without throwing.
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-frontend-dump-collect.js"), "utf8"), f.context);
  const dumped = plain(f.context.window.WsDumpCollect.companionOf(f.context.window));
  assert.equal(dumped.status.status, "fallback");
  assert.equal(dumped.updateActive, false);
  assert.equal(dumped.diagnostics.attachment.mode, "static");
  assert.equal(dumped.diagnostics.attachment.recoveryCount, 2);
  assert.match(dumped.diagnostics.lastFault.kind, /recovery exhausted/);

  // A manual retry of a transient failure restarts the conductor and reclaims the stage.
  sm.retry("pack");
  await f.settled();
  assert.equal(f.hosts.length, 4);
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
  const sm = f.C.stateMachine;
  assert.equal(sm.diagnostics().attachment.packFailed, true);
  assert.equal(sm.diagnostics().attachment.mode, "default");
  const packFetches = () => f.requests.filter(u => !u.includes("/default-pack/")).length;
  const before = packFetches();
  f.attach({ ...f.pack });
  await f.settled();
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
  assert.equal(f.timerCount(), 0);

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

test("recoverable default-conductor failures run bounded 1s/4s two recovery retries and stop", async t => {
  // Always failing with recoverable: true -> initial + 1s retry + 4s retry = 3 total attempts, never a 4th.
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
  await f.advance(60_000);
  assert.equal(f.hosts.length, 3, "bounded to two recovery retries");
  assert.equal(f.timerCount(), 0);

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

test("recoverable pack failures retry bounded 1s/4s while broken packs stay in fallback during default recovery", async t => {
  // Recoverable pack load failure runs default conductor immediately and retries pack at 1s.
  let packLoads = 0;
  const f = await fixture(t, {
    manualTimers: true,
    packLoadFail: () => (++packLoads === 1 ? { status: "fallback", reason: "bridge timeout", recoverable: true } : false),
  });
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

  // Default conductor emitting healthy MixerState during pending pack recovery must NOT cancel pack retry,
  // and recoveryCount stays bounded to at most 2 retries across the revision (no reset on success).
  let f4PackLoads = 0;
  const f4 = await fixture(t, {
    manualTimers: true,
    packLoadFail: () => (++f4PackLoads === 1 ? { status: "fallback", reason: "bridge timeout", recoverable: true } : false),
  });
  assert.equal(f4.C.stateMachine.status().status, "fallback");
  assert.equal(f4.timerCount(), 1);
  // Default-mode primary emits healthy MixerState during pending 1s pack recovery.
  f4.hosts.at(-1).emit({ base: null, expression: "relaxed" });
  assert.equal(f4.S.mixerState.expression, "relaxed");
  assert.equal(f4.timerCount(), 1, "default MixerState must not cancel pending pack load recovery");
  await f4.advance(1000);
  assert.equal(f4.C.stateMachine.status().status, "active");
  assert.equal(f4.hosts.at(-1).loads.at(-1).scriptText, PACK);
  assert.equal(f4.timerCount(), 0);

  // Runtime recoverable fallback -> fallbackSandbox default host emits healthy MixerState during pending 4s retry
  // (using the 2nd and final retry of the 2-retry budget; recoveryCount was NOT reset on the 1s success).
  f4.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f4.settled();
  assert.equal(f4.C.stateMachine.status().status, "fallback");
  assert.equal(f4.timerCount(), 1);
  f4.hosts.at(-1).emit({ base: null, expression: "blink" });
  assert.equal(f4.S.mixerState.expression, "blink");
  assert.equal(f4.timerCount(), 1, "fallbackSandbox MixerState must not cancel pending pack runtime recovery");
  await f4.advance(3999);
  assert.equal(f4.C.stateMachine.status().status, "fallback", "2nd retry waits full 4s (budget not reset on success)");
  await f4.advance(1);
  assert.equal(f4.C.stateMachine.status().status, "active");
  assert.equal(f4.hosts.at(-1).loads.at(-1).scriptText, PACK);

  // A 3rd recoverable failure in the same revision exceeds the 2-retry budget and schedules no retry.
  f4.hosts.at(-1).diagnostic({ kind: "fallback", message: "stalled", recoverable: true });
  await f4.settled();
  assert.equal(f4.timerCount(), 0, "no 3rd recovery retry beyond 2/revision budget");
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

  // Even under builtin or defaultPermanentFailure, manual retry still clears the render fault latch without restarting the host.
  const f2 = await fixture(t, { missing: true, defaultLoadFail: true });
  const beforeHosts = f2.hosts.length;
  f2.C.stateMachine.retry("pack");
  await f2.settled();
  assert.equal(f2.retryMixerCalls, 1);
  assert.equal(f2.hosts.length, beforeHosts);

  // Healthy builtin host is also not restarted by manual retry, while render fault latch still clears.
  const fBuiltin = await fixture(t, { builtin: true });
  const builtinHosts = fBuiltin.hosts.length;
  fBuiltin.C.stateMachine.retry("pack");
  await fBuiltin.settled();
  assert.equal(fBuiltin.retryMixerCalls, 1);
  assert.equal(fBuiltin.hosts.length, builtinHosts);
});

test("manual retry recovers transient default failures (pending timer or exhausted budget) without granting new auto retries", async t => {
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

  // 2. After 2 automatic retries are exhausted, manual retry makes 1 fresh attempt and succeeds.
  let loadAttempt = 0;
  const fExhausted = await fixture(t, {
    missing: true, manualTimers: true,
    defaultLoadFail: () => (++loadAttempt <= 3 ? { status: "fallback", reason: "startup timeout", recoverable: true } : false),
  });
  assert.equal(fExhausted.hosts.length, 1);
  await fExhausted.advance(1000);
  assert.equal(fExhausted.hosts.length, 2);
  await fExhausted.advance(4000);
  assert.equal(fExhausted.hosts.length, 3);
  assert.equal(fExhausted.timerCount(), 0, "2 auto retries exhausted");
  fExhausted.C.stateMachine.retry("pack");
  await fExhausted.settled();
  assert.equal(fExhausted.hosts.length, 4, "manual retry makes 1 fresh attempt after exhaustion");
  assert.equal(fExhausted.timerCount(), 0);
  fExhausted.hosts.at(-1).emit({ base: null, expression: "relaxed" });
  assert.equal(fExhausted.S.mixerState.expression, "relaxed");

  // 3. After 2 auto retries are exhausted, a failing manual retry preserves the 2/revision budget (no new auto retries).
  const fPreserve = await fixture(t, {
    builtin: true, manualTimers: true,
    defaultLoadFail: { status: "fallback", reason: "startup timeout", recoverable: true },
  });
  await fPreserve.advance(1000);
  await fPreserve.advance(4000);
  assert.equal(fPreserve.hosts.length, 3);
  assert.equal(fPreserve.timerCount(), 0);
  fPreserve.C.stateMachine.retry("pack");
  await fPreserve.settled();
  assert.equal(fPreserve.hosts.length, 4, "manual retry made exactly 1 fresh attempt");
  assert.equal(fPreserve.timerCount(), 0, "preserved recoveryCount grants no new automatic budget");
  await fPreserve.advance(60_000);
  assert.equal(fPreserve.hosts.length, 4);

  // 4. Permanent runtime default failure ({ fallback: true }) remains blocked on manual retry.
  const fPerm = await fixture(t, { missing: true, manualTimers: true });
  assert.equal(fPerm.hosts.length, 1);
  fPerm.hosts[0].emit({ fallback: true });
  await fPerm.settled();
  assert.equal(fPerm.C.stateMachine.status().status, "fallback");
  fPerm.C.stateMachine.retry("pack");
  await fPerm.settled();
  assert.equal(fPerm.hosts.length, 1, "permanent default failure remains blocked");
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
  const f = await fixture(t);
  f.hosts[0].diagnostic({ kind: "fallback", message: "stalled" });
  await f.settled();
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
