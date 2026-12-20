import assert from "node:assert/strict";
import { test } from "node:test";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import * as engine from "../../companion-clip-v2.ts";
import { sanitizeEvent } from "../companion-state-machine/dto.ts";
import { validateIntent } from "../companion-state-machine/intent.ts";
import type { SandboxHost } from "../companion-state-machine/host.ts";
import type { CompanionSpawn, MixerState } from "../companion-state-machine/types.ts";
import { mountClipMarkControls } from "./sm-clip-mark-controls.ts";
import { createStudioCuePreview, createStudioSpawnPreview } from "./sm-spawn-preview.ts";
import { createSimSession, studioCatalog } from "./sm-session.ts";
import { createStudioMixerDriver } from "./sm-stage-driver.ts";
import { createIntentPlayer } from "./sm-stage-player.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
import { Element } from "./workspace-fixture.test.ts";
import type { StudioAsset } from "./asset.ts";
import type { StudioBridge } from "./bridge.ts";

const settle = () => new Promise<void>(resolve => setImmediate(resolve));
const plain = (v: unknown) => JSON.parse(JSON.stringify(v));
const spawn: CompanionSpawn = { id: "accent", kind: "particle", assetId: "sparkle", anchor: "head#top", ttlMs: 2000 };
async function asset(key = "wave", name = "apex", time = .375): Promise<StudioAsset> {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key, dur: 2, steps: [["at", time], ["mark", name]] });
  const closure = await engine.loadClipClosure(key, async () => raw);
  return { engine, document: engine.validateClipV2(raw).document, program: engine.compileClosure(closure), duration: 2, loop: null };
}
function host(contract: "update" | "legacy", events: unknown[]): SandboxHost {
  return {
    async load(spec) { return { status: "active", packId: spec.packId, etag: spec.etag, generationId: 1 }; },
    async onEvent(event) { events.push(sanitizeEvent(event)); return { intent: null, durationMs: 0, warnings: [], fallback: false }; },
    async tick() { return { intent: null, durationMs: 0, warnings: [], fallback: false }; },
    async retry() { return { status: "active", packId: "one", etag: "r1", generationId: 2 }; },
    async probe() { return null; }, dispose() {}, state: () => ({ status: "active", packId: "one", etag: "r1", generationId: 1 }),
    onDiagnostic: () => () => {}, onMixerState: () => () => {}, onSwapLaptop: () => () => {},
    startTicker: () => () => {}, startUpdateTicker: () => () => {}, setPaused() {},
    contract: () => contract, isUpdateActive: () => contract === "update",
    queueEvent(event) { events.push(sanitizeEvent(event)); return true; },
  };
}

for (const contract of ["legacy", "update"] as const) {
  test("compiled clip/mark pickers deliver exactly one manual clip:mark to " + contract, async () => {
    Object.assign(globalThis, { document: { createElement: (tag: string) => new Element(tag) }, window: {} });
    const events: unknown[] = [], h = host(contract, events);
    const session = createSimSession({
      fetch: async () => new Response("script"), createHost: () => h, broadcast() {}, now: () => 1000,
      builtins: () => ({}), catalogOf: (manifest, table) => studioCatalog({}, manifest, table),
    });
    const assets = new Map([["wave", await asset()], ["nod", await asset("nod", "tap", .625)]]);
    let selected = "wave";
    const controls = mountClipMarkControls(session, {
      keys: () => [...assets.keys()], selected: () => selected, revision: () => "r1",
      cached: key => assets.get(key), load: async key => assets.get(key) ?? null,
    });
    await session.pack({ id: "one", rev: "r1", manifest: { stateMachine: "state-machine.js" }, editable: true });
    session.setActive(true);
    await settle();
    const root = controls.node as unknown as Element;
    const clip = root.querySelector('[data-sim-field="clip"]')!;
    const mark = root.querySelector('[data-sim-field="mark"]')!;
    assert.deepEqual(clip.children.map(o => o.value), ["wave", "nod"]);
    assert.deepEqual(mark.children.map(o => o.textContent), ["apex · 0.375s"]);
    controls.fire(); await settle();
    assert.deepEqual(events, [{ kind: "clip:mark", atMs: 1000, payload: { clip: "wave", mark: "apex", timeSec: .375 } }]);
    selected = "nod"; controls.sync(); await settle();
    assert.equal(clip.value, "nod");
    assert.deepEqual(mark.children.map(o => o.textContent), ["tap · 0.625s"]);
    // A draft compilation replaces the marks without changing the selection.
    assets.set("nod", await asset("nod", "edited", .8));
    controls.sync(); await settle();
    assert.deepEqual(mark.children.map(o => o.textContent), ["edited · 0.800s"]);
    session.clipMark("played", "nod", .81234, 1); await settle();
    assert.equal(events.length, 2);
    assert.deepEqual((events[1] as { payload: unknown }).payload, { clip: "nod", mark: "played", timeSec: .812 });
    session.setActive(false);
    session.clipMark("hidden", "nod", 1, 2); await settle();
    assert.equal(events.length, 2);
    session.dispose();
  });
}

test("Studio forwards validated mixer and legacy step spawns with host ownership and reload clearing", async () => {
  Object.assign(globalThis, { window: {} });
  const entries: unknown[] = [], owners: Array<() => unknown> = [], captured: unknown[] = [];
  let context!: { getPack(): unknown; getOwner(): unknown }, clears = 0;
  const S = { state: { packInfo: { id: "one" }, rev: "r1", manifest: { stickers: { dot: { file: "dot.png" } } } },
    stage: {
      setSpawnContext(v: typeof context) { context = v; },
      spawnFromMixer(v: unknown) { entries.push(plain(v)); captured.push(context.getOwner()); },
      spawn(v: unknown, owner: () => unknown) { entries.push(plain(v)); owners.push(owner); },
      clearSpawns() { clears++; },
    } } as unknown as StudioBridge;
  const preview = createStudioSpawnPreview(S), wave = await asset();
  assert.deepEqual(context.getPack(), { id: "one", rev: "r1", manifest: S.state.manifest });
  const driver = createStudioMixerDriver({
    ...preview, has: key => key === "wave", programOf: () => wave.program, loadAsset: async () => wave,
    engine: () => engine, busy: () => false, applyPreview: (v, _t, dt) => { v.frame(dt, { anchor: () => undefined }); },
    restorePreview() {},
  }, () => () => {});
  const state: MixerState = { base: { clip: "wave", seq: 1 }, spawns: [{ ...spawn, seq: 1 }] };
  driver.setMixerState(state);
  const owner = context.getOwner();
  assert.ok(owner);
  assert.equal(captured[0], owner, "owner is installed before synchronous mixer spawn");
  assert.deepEqual(entries[0], state.spawns![0]);
  driver.setMixerState(state);
  assert.equal(entries.length, 1, "same id/seq never repeats");
  assert.equal(context.getOwner(), owner);
  driver.setMixerState({ base: { clip: "wave", seq: 2 } });
  assert.notEqual(context.getOwner(), owner);
  driver.stop();
  assert.equal(context.getOwner(), null);

  let timer!: () => void;
  const player = createIntentPlayer({ ...driver.deps, ...preview, after(_ms, fn) { timer = fn; return () => {}; } });
  const checked = validateIntent({ clip: "wave", spawn, steps: [{ ms: 300, spawn: { ...spawn, id: "first" } }, { ms: 300, spawn: { ...spawn, id: "second" } }] },
    studioCatalog({ actions: { wave: {} } }, S.state.manifest, {}));
  assert.equal(checked.ok, true);
  if (!checked.ok || !checked.intent) return assert.fail();
  const playback = player.play(checked.intent);
  await settle();
  assert.equal(entries.length, 3, "top-level and first step each deliver once");
  const legacyOwner = owners[0]!();
  assert.ok(legacyOwner);
  timer(); await settle();
  assert.equal(entries.length, 4);
  assert.equal(owners[2]!(), legacyOwner, "steps keep the intent identity");
  timer(); await playback;
  assert.equal(owners[0]!(), null);
  preview.clearSpawns(); assert.equal(clears, 1);
  const ttlOnly = player.play({ spawn: [spawn] });
  await settle(); assert.equal(owners.at(-1)!(), null);
  timer(); await ttlOnly;
});

test("Studio notification previews yield to update and retain legacy opt-outs", async () => {
  const C = { own: (o: Record<string, unknown> | undefined, k: string) => o && Object.hasOwn(o, k) ? o[k] : undefined };
  const globals = { window: { WsCompanion: C }, Date, console };
  const path = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
  for (const file of ["builtins", "scenarios"]) runInNewContext(readFileSync(new URL("dashboard-companion-" + file + ".js", path), "utf8"), globals);
  const runner = C as unknown as { scenarioRunner(overrides: unknown): ReturnType<Parameters<typeof createStudioCuePreview>[0]> };
  let now = 1000;
  for (const contract of ["legacy", "update"] as const) {
    const pops: unknown[] = [], events: unknown[] = [];
    const cue = createStudioCuePreview(overrides => runner.scenarioRunner(overrides), p => pops.push(plain(p)), () => now);
    let clears = 0;
    const session = createSimSession({
      fetch: async () => new Response("script"), createHost: () => host(contract, events), broadcast() {}, now: () => now,
      builtins: () => ({}), catalogOf: () => studioCatalog({}, {}, {}), cue, clearSpawns() { clears++; },
    });
    const pack = { id: "one", rev: contract, manifest: { stateMachine: "state-machine.js" }, editable: true };
    await session.pack(pack); session.setActive(true);
    for (const id of ["unread_mail", "subagent_spawn", "subagent_return"]) {
      await session.preset(SIM_PRESETS.find(p => p.id === id)!); now += 1000;
    }
    assert.deepEqual(pops, contract === "update" ? [] : [{ id: "mail_new", at: "laptop" }, { id: "agent_spawn", at: "laptop" }, { id: "agent_done", at: "laptop" }]);
    assert.equal(events.length, 3, "cue pass never consumes the script event");
    cue("unread_mail", { ...pack, manifest: { notifications: { auto_cues: false } } }, contract === "update");
    assert.equal(pops.length, contract === "update" ? 0 : 3);
    cue("unread_mail", { ...pack, rev: "disabled", manifest: { scenarios: { mailbox_bonk: { disabled: true } } } }, contract === "update");
    assert.equal(pops.length, contract === "update" ? 0 : 3);
    const before = clears;
    await session.scriptUpdated("r2");
    assert.ok(clears > before, "SM reload clears preview instances");
    session.dispose();
  }
});


test("Studio derives notification context from each pack manifest", async () => {
  for (const [manifest, expected] of [
    [{}, {autoCues:true, disabled:[]}],
    [{notifications:{auto_cues:false}}, {autoCues:false, disabled:[]}],
    [{scenarios:{mailbox_bonk:{disabled:true}, subagent_dispatch:{disabled:true}}}, {autoCues:true, disabled:["agent_spawn","mail_new"]}],
  ] as const) {
    let notifications: unknown;
    const h = host("update", []);
    h.load = async spec => {
      notifications = (spec.ctx as { notifications?: unknown } | undefined)?.notifications;
      return {status:"active",packId:spec.packId,etag:spec.etag,generationId:1};
    };
    const session = createSimSession({fetch:async()=>new Response("script"),createHost:()=>h,
      broadcast(){},now:()=>1000,builtins:()=>({}),catalogOf:()=>studioCatalog({}, {}, {})});
    await session.pack({id:"one",rev:"r1",manifest:{stateMachine:"state-machine.js",...manifest},editable:true});
    assert.deepEqual(notifications,expected);
    session.dispose();
  }
});

test("no-script Studio cue preview retains host pops", () => {
  const pops: unknown[] = [];
  const cue = createStudioCuePreview(() => ({cue(_event,_now,_state,pop){pop({id:"mail_new"});}}), p => pops.push(p), () => 0);
  cue("unread_mail", {id:"none",rev:"1",manifest:{},editable:true});
  assert.deepEqual(pops,[{id:"mail_new"}]);
});

test("replay owner multiplexes without clobbering the live spawn context and forwards stage replay controls", async () => {
  Object.assign(globalThis, { window: {} });
  const calls: string[] = [];
  const replayContexts: Array<{ getOwner(): unknown } | null> = [];
  let context!: { getPack(): unknown; getOwner(): unknown }, contextSets = 0;
  let lifecycleCb: ((event: never) => void) | null = null;
  const readyResult = { ready: ["dot"], pending: [] as string[], failed: [] as string[] };
  const S = { state: { packInfo: { id: "one" }, rev: "r1", manifest: {} },
    stage: {
      setSpawnContext(v: typeof context) { contextSets++; context = v; },
      setReplaySpawnContext(v: { getOwner(): unknown } | null) { replayContexts.push(v); calls.push(v ? "replay-ctx" : "replay-clear"); },
      setSpawnLifecycle(cb: ((event: never) => void) | null) { lifecycleCb = cb; calls.push("lifecycle"); },
      setSpawnsSuspended(on: boolean) { calls.push("suspend:" + on); },
      frameSpawns(dt: number) { calls.push("frame:" + dt); },
      setLiveRenderGuarded(on: boolean) { calls.push("guard:" + on); },
      spawnsReady(opts?: { timeoutMs?: number }) { calls.push("ready:" + opts?.timeoutMs); return Promise.resolve(readyResult); },
      spawnFromMixer() {}, spawn() {}, clearSpawns() {},
    } } as unknown as StudioBridge;
  const preview = createStudioSpawnPreview(S);
  assert.equal(contextSets, 1, "live spawn context is installed once at construction");
  preview.onState({ base: { clip: "wave", seq: 1 } });
  const liveOwner = context.getOwner();
  assert.ok(liveOwner, "live owner derives from the mixer base");
  preview.setReplayOwner(() => "replay-token");
  assert.equal(replayContexts[0]!.getOwner(), "replay-token", "stage receives a dedicated replay context");
  assert.equal(context.getOwner(), "replay-token", "replay owner wins while installed");
  assert.equal(contextSets, 1, "installing replay never replaces the live spawn context");
  preview.setReplayOwner(null);
  assert.equal(replayContexts[1], null, "clearing replay forwards a null stage context");
  assert.equal(context.getOwner(), liveOwner, "clearing replay restores the live owner exactly");
  const cb = () => {};
  preview.setSpawnLifecycle(cb);
  assert.equal(lifecycleCb, cb, "lifecycle callback forwards to the stage unchanged");
  preview.setSpawnsSuspended(true);
  preview.frameSpawns(0.05);
  preview.setLiveRenderGuarded(true);
  assert.deepEqual(calls.slice(2), ["lifecycle", "suspend:true", "frame:0.05", "guard:true"]);
  assert.deepEqual(await preview.spawnsReady({ timeoutMs: 25 }), readyResult, "readiness forwards options and result");
  assert.equal(calls.at(-1), "ready:25");

  const bare = createStudioSpawnPreview({ state: { rev: "", manifest: {} },
    stage: { setSpawnContext() {} } } as unknown as StudioBridge);
  assert.deepEqual(await bare.spawnsReady(), { ready: [], pending: [], failed: [] }, "absent stage readiness resolves empty and never throws");
  assert.doesNotThrow(() => {
    bare.setSpawnLifecycle(cb); bare.setSpawnsSuspended(true); bare.frameSpawns(1);
    bare.setLiveRenderGuarded(true); bare.setReplayOwner(() => null);
  }, "absent optional stage replay controls are inert");
});
