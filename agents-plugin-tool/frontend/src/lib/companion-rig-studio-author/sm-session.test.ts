import { SPAWN_PRESET_IDS } from "../companion-state-machine/spawn.ts";
import assert from "node:assert/strict";
import { test } from "node:test";
import type { SandboxDiagnostic, SandboxHost, SandboxLoad, SandboxResult, SandboxState, SandboxUpdateStep } from "../companion-state-machine/host.ts";
import type { BuiltinScenarioTable, MixerState, MixerUpdate, StateMachineContract } from "../companion-state-machine/types.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
import { SMOKE_SEQUENCE } from "./sm-smoke.ts";
import type { ValidationPayload } from "./sm-smoke.ts";
import { createSimSession, REFERENCE_URL, REPLAY_UTC_MS, studioCatalog, VALIDATION_URL } from "./sm-session.ts";
import type { SimDeps, SimPack } from "./sm-session.ts";

type Rec = { [key: string]: unknown };
type Request = { url: string; method: string; headers: Rec; body: unknown };

const settle = () => new Promise<void>(resolve => setImmediate(resolve));
async function drain(times = 6) {
  for (let i = 0; i < times; i++) await settle();
}

/** A sandbox host stand-in: load() answers with the state behave(spec) picks. */
class FakeHost implements SandboxHost {
  loads: SandboxLoad[] = [];
  events: unknown[] = [];
  queuedEvents: unknown[] = [];
  stepCalls: Array<{ dtMs: number; events: unknown[]; ctx: unknown; pendingEpoch?: number }> = [];
  ticks = 0;
  retries = 0;
  disposed = false;
  paused = false;
  hostContract: StateMachineContract | null = "legacy";
  updateActive = false;
  current: SandboxState = { status: "idle" };
  listeners = new Set<(d: SandboxDiagnostic) => void>();
  mixerListeners = new Set<(s: MixerUpdate) => void>();
  swapListeners = new Set<(epoch: number) => void>();
  tickerGetCtx: (() => unknown) | null = null;
  tickerGetEpoch: (() => number | undefined) | null = null;
  log: string[];
  behave: (spec: SandboxLoad) => "active" | "fallback";
  contractFor: (spec: SandboxLoad) => StateMachineContract;
  constructor(
    log: string[],
    behave: (spec: SandboxLoad) => "active" | "fallback" = () => "active",
    contractFor: (spec: SandboxLoad) => StateMachineContract = () => "legacy",
  ) {
    this.log = log;
    this.behave = behave;
    this.contractFor = contractFor;
  }
  emit(kind: SandboxDiagnostic["kind"], message: string) {
    const spec = this.loads.at(-1)!;
    for (const listener of this.listeners) listener({ kind, packId: spec.packId, etag: spec.etag, generationId: 1, message, strikes: 1 });
  }
  emitMixer(update: MixerUpdate) {
    this.updateActive = !("fallback" in update && update.fallback);
    for (const listener of this.mixerListeners) listener(update);
  }
  emitSwap(epoch: number) {
    for (const listener of this.swapListeners) listener(epoch);
  }
  async load(spec: SandboxLoad) {
    this.loads.push(spec);
    this.log.push("load " + spec.etag);
    if (this.behave(spec) === "fallback") {
      this.hostContract = null;
      this.updateActive = false;
      this.current = { status: "fallback", packId: spec.packId, etag: spec.etag, reason: "the state machine did not initialize within 200 ms" };
      this.emit("fallback", "the state machine did not initialize within 200 ms");
    } else {
      this.hostContract = this.contractFor(spec);
      this.updateActive = this.hostContract === "update";
      this.current = { status: "active", packId: spec.packId, etag: spec.etag, generationId: 1 };
    }
    return this.current;
  }
  result(): SandboxResult {
    return this.current.status === "active"
      ? { intent: { id: "scripted", expression: "happy", durationMs: 500 }, durationMs: 0.5, warnings: [], fallback: false }
      : { intent: null, durationMs: 0, warnings: [], fallback: true };
  }
  async onEvent(event: unknown) {
    this.events.push(event);
    return this.result();
  }
  async tick() {
    this.ticks++;
    return this.result();
  }
  async probe() { return null; }
  async retry() {
    this.retries++;
    return this.load(this.loads.at(-1)!);
  }
  dispose() { this.disposed = true; this.hostContract = null; this.updateActive = false; }
  state() { return this.current; }
  onDiagnostic(listener: (d: SandboxDiagnostic) => void) {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  }
  startTicker() { return () => undefined; }
  onMixerState(listener: (state: MixerUpdate) => void) {
    this.mixerListeners.add(listener);
    return () => { this.mixerListeners.delete(listener); };
  }
  onSwapLaptop(listener: (epoch: number) => void) {
    this.swapListeners.add(listener);
    return () => { this.swapListeners.delete(listener); };
  }
  startUpdateTicker(getCtx: () => unknown, _onState?: (state: MixerUpdate) => void, getEpoch?: () => number | undefined) {
    this.tickerGetCtx = getCtx;
    this.tickerGetEpoch = getEpoch ?? null;
    return () => { this.tickerGetCtx = null; this.tickerGetEpoch = null; };
  }
  setPaused(paused: boolean) { this.paused = paused; }
  isUpdateActive() { return this.current.status === "active" && this.hostContract === "update" && this.updateActive; }
  contract() { return this.hostContract; }
  queueEvent(event: unknown) {
    if (this.current.status !== "active" || this.hostContract !== "update") return false;
    this.queuedEvents.push(event);
    return true;
  }
  async stepUpdate(dtMs: number, events: unknown[], ctx: unknown, pendingEpoch?: number): Promise<SandboxUpdateStep> {
    this.stepCalls.push({ dtMs, events, ctx, pendingEpoch });
    return { state: { base: { clip: "wave" } }, durationMs: 0.4, warnings: [], fallback: false, swapLaptop: false };
  }
}

const BUILTINS: BuiltinScenarioTable = {
  oops: { on: "session.error", priority: 50, expression: "sad", durationMs: 900 },
};

/** The daemon's X-Companion-Script-Digest stand-in. */
const digestOf = (text: string) => "d" + text.length + ":" + text.slice(0, 8);

/**
 * moved maps a stale rev to the pack's current one: a GET at the stale rev
 * answers 409 with X-Companion-Current-Rev, as after a clip or pack.json save.
 */
function harness(options: {
  scripts?: Map<string, string>; moved?: Map<string, string>; behave?: (spec: SandboxLoad) => "active" | "fallback";
  contractFor?: (spec: SandboxLoad) => StateMachineContract;
  playerHold?: { holds: number; releases: number };
} = {}) {
  const log: string[] = [];
  const requests: Request[] = [];
  const hosts: FakeHost[] = [];
  const broadcasts: Rec[] = [];
  const mixerStates: MixerState[] = [];
  let mixerStops = 0;
  const scripts = options.scripts ?? new Map<string, string>();
  const moved = options.moved ?? new Map<string, string>();
  let nextRev = 1;
  const deps: SimDeps = {
    async fetch(url, init = {}) {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" && url === VALIDATION_URL ? JSON.parse(init.body) : init.body;
      requests.push({ url, method, headers: { ...(init.headers as Rec) }, body });
      log.push(method + " " + url);
      if (url === REFERENCE_URL) return new Response("export function onEvent() { return null; }\n", { status: 200 });
      if (url === VALIDATION_URL) return new Response(null, { status: 204 });
      const put = /^\/api\/companion\/packs\/([^/]+)\/state-machine$/.exec(url);
      if (put && method === "PUT") {
        const etag = "r" + nextRev++;
        scripts.set(etag, String(init.body));
        return Response.json({ ok: true, packId: put[1], etag, bytes: String(init.body).length });
      }
      const get = /\/state-machine\?rev=(.+)$/.exec(url);
      if (get) {
        const rev = decodeURIComponent(get[1]!);
        if (rev === "gone") return new Response("superseded", { status: 409 });
        const current = moved.get(rev);
        if (current) return new Response("stale", { status: 409, headers: { "X-Companion-Current-Rev": current } });
        const text = scripts.get(rev);
        return text === undefined ? new Response("no script", { status: 404 })
          : new Response(text, { status: 200, headers: { "X-Companion-Script-Digest": digestOf(text) } });
      }
      return new Response("unexpected", { status: 500 });
    },
    createHost() {
      const host = new FakeHost(log, options.behave, options.contractFor);
      hosts.push(host);
      return host;
    },
    broadcast(message) {
      broadcasts.push(message);
      log.push("broadcast " + message.etag);
    },
    now: () => new Date(2026, 5, 3, 12, 0).getTime(),
    builtins: () => BUILTINS,
    catalogOf: (manifest, table) => studioCatalog({ actions: { wave: {} } }, manifest, table),
    mixer: {
      setMixerState: state => { mixerStates.push(state); },
      stop: () => { mixerStops++; },
      active: () => mixerStates.length > 0 && mixerStops === 0,
      mixerState: () => null,
    },
    ...(options.playerHold ? {
      player: {
        play: async () => ({ played: 0, skipped: 0, cancelled: false }),
        stop: () => undefined,
        hold: () => {
          options.playerHold!.holds++;
          let released = false;
          return () => { if (!released) { released = true; options.playerHold!.releases++; } };
        },
      },
    } : {}),
  };
  return { session: createSimSession(deps), log, requests, hosts, broadcasts, scripts, mixerStates, getMixerStops: () => mixerStops };
}

const scripted = (rev = "r0"): SimPack => ({ id: "fork", rev, manifest: { stateMachine: "state-machine.js", expressionMap: { joy: {} } }, editable: true });
const plain = (rev = "r0"): SimPack => ({ id: "fork", rev, manifest: {}, editable: true });

test("an SSE update hot-swaps to the new etag, smokes it, posts validation, then tells the stage", async () => {
  const h = harness({ scripts: new Map([["r0", "export const v = 0;"], ["r1", "export const v = 1;"]]) });
  await h.session.pack(scripted());
  assert.deepEqual(h.log, ["GET /api/companion/packs/fork/state-machine?rev=r0", "load r0"]);
  const spec = h.hosts[0]!.loads[0]!;
  assert.equal(spec.scriptText, "export const v = 0;");
  assert.deepEqual((spec.ctx as { catalog: unknown }).catalog, { clips: ["wave"], expressions: ["joy", "sad"], gestures: [], stickers: [], particles: [...SPAWN_PRESET_IDS] });
  assert.equal(h.session.view().hasScript, true);
  h.log.length = 0;

  await h.session.scriptUpdated("r1");
  assert.deepEqual(h.log, ["GET /api/companion/packs/fork/state-machine?rev=r1", "load r1", "POST " + VALIDATION_URL, "broadcast r1"]);
  const host = h.hosts[0]!;
  assert.equal(host.events.length + host.ticks, SMOKE_SEQUENCE.length, "the whole smoke sequence ran on the new script");
  const post = h.requests.find(r => r.url === VALIDATION_URL)!;
  const body = post.body as ValidationPayload;
  assert.equal(post.headers["Content-Type"], "application/json");
  assert.equal(body.packId, "fork");
  assert.equal(body.etag, "r1");
  assert.equal(body.ok, true);
  assert.equal(body.steps.length, SMOKE_SEQUENCE.length);
  assert.deepEqual(body.errors, []);
  assert.deepEqual(h.broadcasts, [{ type: "script", packId: "fork", etag: "r1" }]);
  assert.equal(h.session.view().etag, "r1");
  assert.equal(h.session.view().sequence?.ok, true);

  h.log.length = 0;
  await h.session.scriptUpdated("r1");
  assert.deepEqual(h.log, [], "a revision already loaded is not reloaded");
});

test("a hostile script falls back: the log shows it and validation reports ok:false", async () => {
  const h = harness({ scripts: new Map([["r0", "ok"], ["r1", "while(true){}"]]), behave: spec => spec.scriptText === "ok" ? "active" : "fallback" });
  await h.session.pack(scripted());
  await h.session.scriptUpdated("r1");
  const body = h.requests.find(r => r.url === VALIDATION_URL)!.body as ValidationPayload;
  assert.equal(body.ok, false);
  assert.match(body.errors[0]!, /^init: the state machine did not initialize within 200 ms/);
  const view = h.session.view();
  assert.equal(view.state.status, "fallback");
  assert.ok(view.log.some(entry => entry.kind === "fallback" && entry.key === "js.companion.rig_studio.author.sim.log_fallback"));
  assert.deepEqual(h.broadcasts, [{ type: "script", packId: "fork", etag: "r1" }], "the stage still hot-swaps (and falls back itself)");
  await h.session.retry();
  assert.equal(h.hosts[0]!.retries, 1);
});

test("state-machine-error lands in the simulator log; a superseded revision is skipped", async () => {
  const h = harness({ scripts: new Map([["r0", "ok"]]) });
  await h.session.pack(scripted());
  h.session.scriptError("state-machine.js: export default is not allowed");
  const entry = h.session.view().log.at(-1)!;
  assert.equal(entry.kind, "error");
  assert.equal(entry.key, "js.companion.rig_studio.author.sim.log_script_error");
  assert.deepEqual(entry.args, ["state-machine.js: export default is not allowed"]);
  h.log.length = 0;
  await h.session.scriptUpdated("gone");
  assert.deepEqual(h.log, ["GET /api/companion/packs/fork/state-machine?rev=gone"], "409: no load, no smoke, no broadcast");
  assert.equal(h.session.view().log.at(-1)!.key, "js.companion.rig_studio.author.sim.log_superseded");
});

test("Start from built-in PUTs the reference with If-Match and the script content type, then hot-swaps to it", async () => {
  const h = harness();
  await h.session.pack(plain("r0"));
  assert.deepEqual(h.log, [], "a pack whose manifest names no script runs the built-in engine without a fetch");
  assert.equal(h.session.view().hasScript, false);
  assert.equal(h.hosts.length, 0, "no sandbox for a script-less pack");

  await h.session.startFromBuiltin();
  await drain();
  const put = h.requests.find(r => r.method === "PUT")!;
  assert.equal(put.url, "/api/companion/packs/fork/state-machine");
  assert.equal(put.headers["If-Match"], "\"r0\"");
  assert.equal(put.headers["Content-Type"], "application/javascript");
  assert.equal(put.body, "export function onEvent() { return null; }\n");
  assert.deepEqual(h.log, [
    "GET " + REFERENCE_URL, "PUT /api/companion/packs/fork/state-machine",
    "GET /api/companion/packs/fork/state-machine?rev=r1", "load r1", "POST " + VALIDATION_URL, "broadcast r1",
  ]);
  assert.equal(h.session.view().hasScript, true);
  h.log.length = 0;
  await h.session.scriptUpdated("r1");
  assert.deepEqual(h.log, [], "the SSE echo of the PUT does not reload it a second time");
});

test("a script-less pack answers presets with the built-in engine; custom JSON rejections are explained", async () => {
  const h = harness();
  await h.session.pack(plain());
  const error = SIM_PRESETS.find(preset => preset.id === "error")!;
  await h.session.preset(error);
  const view = h.session.view();
  assert.equal(view.last?.source, "error");
  assert.equal(view.last?.intent?.id, "oops");
  assert.equal(view.last?.fallback, false);
  assert.equal((view.ctx.lead as { phase: string }).phase, "error", "the preset patched ctx");

  const night = SIM_PRESETS.find(preset => preset.id === "night")!;
  await h.session.preset(night);
  assert.equal(h.session.view().ctx.ui.timeOfDay, "night");

  await h.session.custom("{\"kind\":\"lead:dance\"}");
  assert.deepEqual(h.session.view().rejection, { key: "js.companion.rig_studio.author.sim.reject_kind", args: ["lead:dance"] });
  await h.session.custom("{\"kind\":\"lead:error\",\"payload\":{\"failures\":2,\"extra\":1}}");
  assert.equal(h.session.view().rejection, null);
  assert.equal(h.session.view().last?.source, "lead:error");
  assert.ok(h.session.view().log.some(entry => entry.key === "js.companion.rig_studio.author.sim.log_stripped" && entry.args[0] === "extra"));

  const report = await h.session.sequence();
  assert.equal(report?.ok, true, "the built-in engine passes the smoke sequence");
  assert.equal(report?.rows.length, SMOKE_SEQUENCE.length);
});

test("a clip save during the script fetch is followed: the served rev is loaded, reported with its digest, and announced", async () => {
  const text = "export const v = 1;";
  // r1 announced the script; a clip save moved the pack to c2 before the GET.
  const h = harness({ scripts: new Map([["r0", "ok"], ["c2", text]]), moved: new Map([["r1", "c2"]]) });
  await h.session.pack(scripted());
  h.log.length = 0;
  await h.session.scriptUpdated("r1");
  assert.deepEqual(h.log, [
    "GET /api/companion/packs/fork/state-machine?rev=r1", "GET /api/companion/packs/fork/state-machine?rev=c2",
    "load c2", "POST " + VALIDATION_URL, "broadcast c2",
  ]);
  const body = h.requests.find(r => r.url === VALIDATION_URL)!.body as ValidationPayload;
  assert.equal(body.etag, "c2");
  assert.equal(body.digest, digestOf(text), "the report is keyed by the served script, not only the pack rev");
  assert.equal(h.session.view().etag, "c2");
  assert.equal(h.session.view().pack?.rev, "c2", "the next PUT matches the served rev");
  h.log.length = 0;
  await h.session.scriptUpdated("r1");
  assert.deepEqual(h.log, [], "the announced revision is settled");
});

test("a pack that keeps moving gives up after a bounded number of reads", async () => {
  const h = harness({ scripts: new Map([["r0", "ok"]]), moved: new Map([["r1", "c2"], ["c2", "c3"], ["c3", "c4"], ["c4", "c5"]]) });
  await h.session.pack(scripted());
  h.log.length = 0;
  await h.session.scriptUpdated("r1");
  assert.equal(h.log.filter(line => line.startsWith("GET ")).length, 3);
  assert.equal(h.log.some(line => line.startsWith("load ") || line.startsWith("POST ") || line.startsWith("broadcast ")), false);
  assert.equal(h.session.view().log.at(-1)!.key, "js.companion.rig_studio.author.sim.log_superseded");
});

test("the smoke report carries the served digest, so a rev bump during the run cannot drop it", async () => {
  // The daemon accepts a digest-keyed report whatever the pack rev became
  // meanwhile (TestCompanionStateMachineValidationDigest); the session only
  // has to send the digest of the script it smoked.
  const h = harness({ scripts: new Map([["r0", "ok"], ["r1", "export const v = 1;"]]) });
  await h.session.pack(scripted());
  await h.session.scriptUpdated("r1");
  const validations = h.requests.filter(r => r.url === VALIDATION_URL).map(r => r.body as ValidationPayload);
  assert.equal(validations.length, 1);
  assert.equal(validations[0]!.etag, "r1");
  assert.equal(validations[0]!.digest, digestOf("export const v = 1;"));
});

test("Start from built-in matches the live pack rev after a clip save moved it", async () => {
  const h = harness();
  let live = "r0";
  await h.session.pack({ ...plain("r0"), liveRev: () => live });
  live = "c7";
  await h.session.startFromBuiltin();
  await drain();
  const put = h.requests.find(r => r.method === "PUT")!;
  assert.equal(put.headers["If-Match"], "\"c7\"");
});

test("switching packs discards the old host and drops late results", async () => {
  const h = harness({ scripts: new Map([["r0", "ok"]]) });
  await h.session.pack(scripted());
  const first = h.hosts[0]!;
  await h.session.pack(null);
  assert.equal(first.disposed, true);
  assert.equal(h.session.view().pack, null);
  await h.session.scriptUpdated("r9");
  assert.equal(h.requests.filter(r => r.url.includes("r9")).length, 0, "no pack, no reload");
});

test("voice and typing presets reflect input state and preserve the other channel", async () => {
  const h = harness();
  await h.session.pack(plain());
  for (const id of ["voice_on", "voice_transcribing", "typing_on", "typing_off", "voice_off"]) {
    const preset = SIM_PRESETS.find(p => p.id === id)!;
    await h.session.preset(preset);
    const channel = id.startsWith("voice") ? "voice" : "typing";
    const input = h.session.view().ctx.input?.[channel];
    assert.deepEqual(input, { ...preset.event!.payload,
      ...(channel === "typing" ? { lastTypedMs: new Date(2026, 5, 3, 12, 0).getTime() } : {}) });
    if (channel === "typing") {
      assert.equal(h.session.view().ctx.input?.voice.stage, "transcribing");
      assert.equal(h.session.view().ctx.ui.composerTyping, preset.event!.payload.active);
    }
  }
});

test("brain presets update ctx.brain, track prev edge phase, and leave ctx.lead untouched", async () => {
  const h = harness({ scripts: new Map([["r0", "ok"]]) });
  await h.session.pack(scripted());
  assert.equal(h.session.view().ctx.brain, undefined);

  const leadThinking = SIM_PRESETS.find(p => p.id === "lead_thinking")!;
  await h.session.preset(leadThinking);
  const leadBefore = structuredClone(h.session.view().ctx.lead);

  const sequence = ["brain_working", "brain_waiting_subagent", "brain_bg_job", "brain_idle"] as const;
  const expectedPrevs = ["idle", "working", "waiting_subagent", "bg_job"];
  for (let i = 0; i < sequence.length; i++) {
    const preset = SIM_PRESETS.find(p => p.id === sequence[i])!;
    await h.session.preset(preset);
    const view = h.session.view();
    assert.deepEqual(view.ctx.brain, preset.ctx?.brain);
    assert.deepEqual(view.ctx.lead, leadBefore, "ctx.lead stays untouched");
    const sent = h.hosts[0]!.events.at(-1) as { kind: string; payload: Record<string, unknown> };
    assert.equal(sent.kind, "brain:phase");
    assert.equal(sent.payload["prev"], expectedPrevs[i]);
    assert.equal(sent.payload["next"], preset.event!.payload["next"]);
  }

  // Repeated same-phase preset updates ctx.brain counts/context without emitting brain:phase.
  const eventsBeforeRepeat = h.hosts[0]!.events.length;
  await h.session.preset(SIM_PRESETS.find(p => p.id === "brain_idle")!);
  assert.equal(h.hosts[0]!.events.length, eventsBeforeRepeat, "repeated brain_idle emits no edge");

  await h.session.preset(SIM_PRESETS.find(p => p.id === "brain_waiting_subagent")!);
  assert.equal(h.hosts[0]!.events.length, eventsBeforeRepeat + 1);
  await h.session.preset({
    id: "brain_waiting_subagent_counts",
    label: "Brain Waiting Subagent (3)",
    literalLabel: true,
    group: "signals",
    event: { kind: "brain:phase", payload: { prev: "working", next: "waiting_subagent", runningSubagents: 3, runningExecJobs: 2 } },
    ctx: { brain: { phase: "waiting_subagent", runningSubagents: 3, runningExecJobs: 2 } },
  });
  assert.equal(h.hosts[0]!.events.length, eventsBeforeRepeat + 1, "same phase with new counts emits no brain:phase");
  assert.deepEqual(h.session.view().ctx.brain, { phase: "waiting_subagent", runningSubagents: 3, runningExecJobs: 2 });
  assert.deepEqual(h.session.view().ctx.lead, leadBefore, "ctx.lead remains untouched");
});

test("update contract drives shared mixer, reversible fallback, pendingLaptopSwap/swapLaptop, and clip:mark", async () => {
  const h = harness({
    scripts: new Map([["r0", "export function update() { return null; }"], ["r1", "export function update() { return { base: { clip: 'wave' } }; }"]]),
    contractFor: () => "update",
  });
  await h.session.pack(scripted());
  const host = h.hosts[0]!;
  assert.equal(h.session.view().contract, "update");
  assert.equal(host.paused, true, "update ticker starts paused while Mode D is closed");

  h.session.setActive(true);
  assert.equal(host.paused, false, "opening Mode D unpauses the 20 Hz ticker");

  host.emitMixer({ base: { clip: "wave", loop: true }, expression: "happy" });
  assert.equal(h.mixerStates.length, 1);
  assert.equal(h.mixerStates[0]!.base?.clip, "wave");
  assert.equal(h.session.view().playback.mode, "update");

  // Reversible fallback releases mixer without dropping update contract.
  const stopsBefore = h.getMixerStops();
  host.emitMixer({ fallback: true });
  assert.equal(h.getMixerStops(), stopsBefore + 1);
  assert.equal(h.session.view().contract, "update");
  assert.equal(h.session.view().playback.mode, "idle");

  // session:switch sets pendingLaptopSwap & epoch; onSwapLaptop clears it and logs.
  const sw = SIM_PRESETS.find(p => p.id === "session_switch")!;
  await h.session.preset(sw);
  assert.equal(h.session.view().pendingLaptopSwap, true);
  assert.equal(h.session.view().ctx.pendingLaptopSwap, true);
  const epoch = host.tickerGetEpoch?.();
  assert.equal(typeof epoch, "number");
  assert.equal((host.queuedEvents.at(-1) as { kind: string }).kind, "session:switch");

  host.emitSwap(epoch!);
  assert.equal(h.session.view().pendingLaptopSwap, false);
  assert.equal(h.session.view().ctx.pendingLaptopSwap, false);
  assert.ok(h.session.view().log.some(entry => entry.literal && entry.key.includes("swapLaptop")));

  // clipMark forwards clip:mark into update event queue.
  h.session.clipMark("apex", "wave", 0.4);
  const markEvent = host.queuedEvents.at(-1) as { kind: string; payload: { clip: string; mark: string; timeSec: number } };
  assert.equal(markEvent.kind, "clip:mark");
  assert.deepEqual(markEvent.payload, { clip: "wave", mark: "apex", timeSec: 0.4 });

  // SSE scriptUpdated runs update smoke via stepUpdate without hijacking live preview.
  await h.session.scriptUpdated("r1");
  assert.equal(host.stepCalls.length, SMOKE_SEQUENCE.length);
  const body = h.requests.find(r => r.url === VALIDATION_URL)!.body as ValidationPayload;
  assert.equal(body.ok, true);
  assert.equal(body.steps.length, SMOKE_SEQUENCE.length);

  // Stopping pauses ticker and stops mixer.
  h.session.stopPlayback();
  assert.equal(host.paused, true);
  assert.equal(h.session.view().playback.mode, "idle");
});

test("replaySource is null while loading, and createReplayEngine seeds the reset UTC context on a fresh host", async () => {
  const h = harness({ scripts: new Map([["r0", "export const v = 0;"]]) });
  const pending = h.session.pack(scripted());
  assert.equal(h.session.replaySource(), null, "still loading: no snapshot");
  await pending;
  const source = h.session.replaySource();
  assert.equal(source?.kind, "host");
  assert.equal(source?.etag, "r0");
  assert.deepEqual(source!.baseCtx["notifications"], { autoCues: true, disabled: [] });
  assert.equal(source!.baseCtx["input"], undefined, "the reset context carries no live patches");
  assert.equal(source!.baseCtx["brain"], undefined);
  // Dirties live clock state; the replay load must still use the fixed UTC epoch.
  const clockPreset = SIM_PRESETS.find(entry => entry.clockHour !== undefined)!;
  await h.session.preset(clockPreset);
  const eng = await h.session.createReplayEngine();
  assert.ok(eng, "a fresh replay engine is created");
  assert.equal(h.hosts.length, 2, "the replay engine runs on a fresh host, never the live one");
  const fresh = h.hosts[1]!;
  const ctx = fresh.loads[0]!.ctx as { ui: { clockMs: number; utcClock?: boolean }; pendingLaptopSwap: boolean };
  assert.equal(ctx.ui.clockMs, REPLAY_UTC_MS, "initial load uses the fixed replay UTC clock, not the live clock override");
  assert.equal(ctx.ui.utcClock, true);
  assert.equal(ctx.pendingLaptopSwap, false, "no live swap state leaks into the replay seed");
  eng.dispose();
  assert.equal(fresh.disposed, true);
});

test("replaySource rejects a stale revision", async () => {
  const h = harness({ scripts: new Map([["r0", "export const v = 0;"]]) });
  await h.session.pack(scripted());
  assert.ok(h.session.replaySource());
  h.session.scriptError("boom", "rX");
  assert.equal(h.session.replaySource(), null, "loaded r0 is stale against pack revision rX");
});

test("replaySourceCurrent stays true for the loaded source and turns false on rev move, reload, and mismatched source", async () => {
  const h = harness({ scripts: new Map([["r0", "export const v = 0;"], ["r1", "export const v = 1;"]]) });
  await h.session.pack(scripted());
  const source = h.session.replaySource()!;
  const current = h.session.replaySourceCurrent(source);
  assert.equal(current(), true);
  assert.equal(current(), true, "repeated checks are stable");
  assert.equal(h.session.replaySourceCurrent({ ...source, etag: "rX" })(), false, "a source that is not the loaded etag is never current");
  assert.equal(h.session.replaySourceCurrent({ ...source, packId: "other" })(), false);
  const updated = h.session.scriptUpdated("r1");
  assert.equal(current(), false, "pack rev moving to r1 falsifies synchronously, before the load");
  await updated;
  assert.equal(current(), false);
  const r1 = h.session.replaySourceCurrent(h.session.replaySource()!);
  assert.equal(r1(), true, "the newly loaded r1 source is current");
  await h.session.pack(scripted("r1"));
  assert.equal(r1(), false, "re-packing the same rev still bumps the generation");
});

test("replaySourceCurrent turns false on dispose (unloaded session)", async () => {
  const h = harness({ scripts: new Map([["r0", "export const v = 0;"]]) });
  await h.session.pack(scripted());
  const current = h.session.replaySourceCurrent(h.session.replaySource()!);
  assert.equal(current(), true);
  h.session.dispose();
  assert.equal(current(), false, "disposal falsifies the predicate instead of bypassing the guard");
});

test("holdForReplay pauses the ticker, gates queued work, and restores the prior paused desire", async () => {
  const h = harness({ scripts: new Map([["r0", "export const v = 0;"]]), contractFor: () => "update" });
  await h.session.pack(scripted());
  const host = h.hosts[0]!;
  h.session.setActive(true);
  assert.equal(host.paused, false, "live ticker running");
  const resume = h.session.holdForReplay();
  assert.equal(host.paused, true, "hold pauses the ticker");
  let settled = false;
  const queued = h.session.preset(SIM_PRESETS[0]!).then(() => { settled = true; });
  await drain();
  assert.equal(settled, false, "queued session work waits at the hold gate");
  resume();
  resume();
  await queued;
  assert.equal(settled, true, "queued work runs after resume");
  assert.equal(host.paused, false, "resume restores the running ticker");
  h.session.stopPlayback();
  assert.equal(host.paused, true, "stop pauses the ticker");
  const resumeStopped = h.session.holdForReplay();
  resumeStopped();
  assert.equal(host.paused, true, "a stopped host stays paused across a hold even while the panel is active");
});

test("a script-less pack replays on fresh builtin engines; disposing one leaves the live session working", async () => {
  const h = harness();
  await h.session.pack(plain());
  const source = h.session.replaySource();
  assert.equal(source?.kind, "builtin");
  assert.equal(source?.etag, "r0");
  const first = await h.session.createReplayEngine();
  const second = await h.session.createReplayEngine();
  assert.ok(first && second);
  assert.notEqual(first, second, "each replay gets its own fresh engine");
  assert.equal(first.contract?.(), "legacy");
  const ctx = { ui: { clockMs: REPLAY_UTC_MS, utcClock: true } };
  const ev = { kind: "lead:error", atMs: REPLAY_UTC_MS, payload: { failures: 1 } };
  const a = await first.onEvent(ev, ctx);
  const b = await second.onEvent(ev, ctx);
  assert.equal(a.intent?.id, "oops");
  assert.equal(b.intent?.id, "oops", "fresh builtin engines answer deterministically");
  assert.equal(a.fallback, false);
  first.dispose();
  second.dispose();
  const preset = SIM_PRESETS.find(entry => entry.id === "error")!;
  await h.session.preset(preset);
  assert.equal(h.session.view().last?.intent?.id, "oops", "live builtin engine survives replay disposal");
  assert.equal(await h.session.createReplayEngine({ source: null }), null);
});

test("replaySource snapshots are isolated: mutating one never reaches live state or the next snapshot", async () => {
  const h = harness();
  await h.session.pack(plain());
  const liveBefore = structuredClone(h.session.view().ctx);
  const source = h.session.replaySource()!;
  (source.baseCtx["lead"] as Rec)["phase"] = "error";
  source.catalog.clips.push("evil");
  (source.builtinScenarios["oops"] as { expression?: string }).expression = "evil";
  const fresh = h.session.replaySource()!;
  assert.equal((fresh.baseCtx["lead"] as Rec)["phase"], "idle");
  assert.deepEqual(fresh.catalog.clips, ["wave"]);
  assert.equal(fresh.builtinScenarios["oops"]!.expression, "sad");
  assert.deepEqual(h.session.view().ctx, liveBefore, "live ctx is untouched by snapshot mutation");
});

test("nested holds keep ticker and player held until the last resume, preserving the live clock", async () => {
  const playerHold = { holds: 0, releases: 0 };
  const h = harness({ scripts: new Map([["r0", "export const v = 0;"]]), contractFor: () => "update", playerHold });
  await h.session.pack(scripted());
  const host = h.hosts[0]!;
  const clockPreset = SIM_PRESETS.find(entry => entry.clockHour !== undefined)!;
  await h.session.preset(clockPreset);
  h.session.setActive(true);
  const clockBefore = h.session.view().ctx.ui.clockMs;
  const resume1 = h.session.holdForReplay();
  const resume2 = h.session.holdForReplay();
  assert.equal(host.paused, true);
  assert.deepEqual(playerHold, { holds: 2, releases: 0 });
  assert.equal(h.session.view().ctx.ui.clockMs, clockBefore, "the live clock override is preserved across the hold");
  let settled = false;
  const queued = h.session.preset(SIM_PRESETS[0]!).then(() => { settled = true; });
  await drain();
  resume1();
  resume1();
  await drain();
  assert.equal(settled, false, "queued work stays gated while a nested hold remains");
  assert.equal(host.paused, true);
  assert.deepEqual(playerHold, { holds: 2, releases: 1 });
  resume2();
  await queued;
  assert.equal(settled, true);
  assert.equal(host.paused, false, "last resume restores the prior running desire");
  assert.deepEqual(playerHold, { holds: 2, releases: 2 });
});
