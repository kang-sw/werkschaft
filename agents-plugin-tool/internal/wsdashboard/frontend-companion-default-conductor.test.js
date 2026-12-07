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
  const storage = new Map(options.builtin ? [["ws.companion.stateMachine.builtin.pack", "1"]] : []);
  const { C, context } = loadCompanion({ fetch: async url => {
    requests.push(url);
    if (url.includes("/default-pack/")) return response(options.defaultHTTP || 200, DEFAULT);
    return response(options.packHTTP || 200, PACK);
  } });
  for (const name of ["vrm-clip", "clip-v2"]) vm.runInContext(source(name), context);
  context.CustomEvent = function (type, init) { this.type = type; this.detail = init.detail; };
  context.window.dispatchEvent = event => { reports.push(plain(event.detail)); };
  context.window.localStorage = { getItem: key => storage.get(key), setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k) };
  context.BroadcastChannel = class {
    addEventListener(_name, fn) { channelHandler = fn; }
    postMessage(message) { channels.push(plain(message)); }
  };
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
        return next.scriptText === DEFAULT && options.defaultLoadFail ||
          next.scriptText === PACK && options.packLoadFail
          ? { status: "fallback", reason: "load failed" } : { status: "active" };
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
  let resets = 0, latestBreakout = -Infinity;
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
      clearSpawns() {}, setSessionSwitchCallback(fn) { switchCallback = fn; },
      setClipMarkCallback(fn) { markCallback = fn; }, getCoLeadState: () => null, commitLaptopSwap() {},
    } };
  t.after(() => { C.stateMachine.detach(); clipMixer.stop(true); });
  function attach(next = pack) { S.model = next; C.stateMachine.attach(S, next); }
  async function settled() { await flush(); await flush(); }
  attach();
  await settled();
  return { C, S, pack, hosts, requests, reports, channels, flags, applied, classic, spawns, breakouts,
    attach, settled, get resets() { return resets; },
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

for (const options of [{ defaultHTTP: 500 }, { defaultLoadFail: true }])
test("default-conductor failure leaves one static fallback and never retries", async t => {
  const f = await fixture(t, { missing: true, ...options });
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 1);
  assert.equal(f.S.mixerState.base, null);
  assert.equal(f.S.mixerState.expression, "idle");
  assert.equal(f.C.stateMachine.isUpdateActive(), true, "the failed conductor retains update authority");
  const count = f.hosts.length;
  f.C.stateMachine.retry("pack");
  f.S.runner.fire("session.error", 10);
  await f.settled();
  assert.equal(f.hosts.length, count);
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 1);
  assert.deepEqual(f.classic, []);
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
  assert.equal(f.S.mixerState.base, null);
  assert.equal(f.reports.filter(r => r.status === "fallback").length, 1);
  f.hosts[0].emit({ base: null, expression: "happy" });
  f.hosts[0].emit({ fallback: true });
  await f.settled();
  assert.equal(f.hosts.length, 2, "a failed default conductor is never recreated automatically");
  assert.equal(f.S.mixerState.expression, "idle");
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
