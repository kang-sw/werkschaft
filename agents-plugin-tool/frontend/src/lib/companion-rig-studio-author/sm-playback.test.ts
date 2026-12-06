import assert from "node:assert/strict";
import { test } from "node:test";
import type { SandboxDiagnostic, SandboxHost, SandboxLoad, SandboxResult, SandboxState } from "../companion-state-machine/host.ts";
import type { CompanionIntent } from "../companion-state-machine/types.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
import { SMOKE_SEQUENCE } from "./sm-smoke.ts";
import { createSimSession } from "./sm-session.ts";
import type { SimDeps, SimPack } from "./sm-session.ts";
import type { PlayOutcome } from "./sm-stage-player.ts";

const settle = () => new Promise<void>(resolve => setImmediate(resolve));
const drain = async (times = 8) => { for (let i = 0; i < times; i++) await settle(); };

const COOLDOWN_MS = 400;
/** The real epoch clock a preset stamps; the smoke sequence stamps 1000, 1500, … */
const NOW = new Date(2026, 5, 3, 12, 0).getTime();

/**
 * A script stand-in with reference.js's flaw: a per-kind module-level
 * `started` map and a cooldown, so contaminated state silently suppresses
 * intents. load() and retry() are a fresh worker: the map starts empty.
 */
class CooldownHost implements SandboxHost {
  started = new Map<string, number>();
  loads = 0;
  retries = 0;
  current: SandboxState = { status: "idle" };
  async load(spec: SandboxLoad) {
    this.loads++;
    this.started = new Map();
    this.current = { status: "active", packId: spec.packId, etag: spec.etag, generationId: this.loads };
    return this.current;
  }
  async retry() {
    this.retries++;
    return this.load({ packId: "fork", etag: "r0" } as SandboxLoad);
  }
  async onEvent(event: { kind: string; atMs: number }): Promise<SandboxResult> {
    const last = this.started.get(event.kind);
    if (last !== undefined && event.atMs - last < COOLDOWN_MS) return { intent: null, durationMs: 0, warnings: [], fallback: false };
    this.started.set(event.kind, event.atMs);
    return { intent: { id: event.kind, pose: "wave", durationMs: 500 }, durationMs: 0.1, warnings: [], fallback: false };
  }
  async tick(): Promise<SandboxResult> { return { intent: null, durationMs: 0, warnings: [], fallback: false }; }
  async probe() { return null; }
  dispose() {}
  state() { return this.current; }
  onDiagnostic(_listener: (d: SandboxDiagnostic) => void) { return () => undefined; }
  startTicker() { return () => undefined; }
  onMixerState() { return () => undefined; }
  onSwapLaptop() { return () => undefined; }
  startUpdateTicker() { return () => undefined; }
  setPaused() {}
  isUpdateActive() { return false; }
  contract() { return this.current.status === "active" ? "legacy" as const : null; }
  queueEvent() { return false; }
}

/** Plays resolve only when the test finishes them or stop() cancels them. */
class FakePlayer {
  plays: CompanionIntent[] = [];
  stops = 0;
  pending: (() => void)[] = [];
  moreFlags: boolean[] = [];
  /** Outcome the next finished play reports. */
  skipped = 0;
  play(intent: CompanionIntent, more = false) {
    // Like the real player, a new play cancels the one in progress.
    for (const finish of this.pending.splice(0)) finish();
    this.plays.push(intent);
    this.moreFlags.push(more);
    const skipped = this.skipped;
    return new Promise<PlayOutcome>(resolve => this.pending.push(() => resolve({ played: skipped ? 0 : 1, skipped, cancelled: false })));
  }
  stop() {
    this.stops++;
    for (const finish of this.pending.splice(0)) finish();
  }
  async finish() {
    this.pending.shift()?.();
    await drain();
  }
}

/** onEvent answers only when the test releases it, so a click can be cancelled mid-run. */
class GatedHost extends CooldownHost {
  gates: (() => void)[] = [];
  override async onEvent(event: { kind: string; atMs: number }): Promise<SandboxResult> {
    await new Promise<void>(resolve => this.gates.push(resolve));
    return super.onEvent(event);
  }
}

function harness(host: CooldownHost = new CooldownHost()) {
  const player = new FakePlayer();
  const deps: SimDeps = {
    async fetch(url) {
      return /state-machine\?rev=/.test(url) ? new Response("export const ok = 1;", { status: 200 }) : new Response(null, { status: 204 });
    },
    createHost: () => host,
    broadcast() {},
    now: () => NOW,
    builtins: () => ({}),
    catalogOf: () => ({ clips: [], expressions: [], gestures: [] }),
    player,
  };
  const session = createSimSession(deps);
  const pack: SimPack = { id: "fork", rev: "r0", manifest: { stateMachine: "state-machine.js" }, editable: true };
  return { session, host, player, ready: session.pack(pack) };
}

const EVENT_STEPS = SMOKE_SEQUENCE.filter(step => step.event).length;
const intentRows = (report: { rows: { intent: unknown }[] } | null) => report!.rows.filter(row => row.intent).length;
const preset = (id: string) => SIM_PRESETS.find(entry => entry.id === id)!;

test("every sequence run starts from a fresh worker: presets and earlier runs cannot suppress intents", async () => {
  const { session, host, ready } = harness();
  await ready;
  const first = await session.sequence();
  assert.equal(intentRows(first), EVENT_STEPS, "a clean run: every event step answers");
  assert.equal(host.retries, 1);

  await session.preset(preset("error"));
  assert.ok([...host.started.values()].some(at => at === NOW), "the preset stamped the real epoch clock");
  const afterPreset = await session.sequence();
  assert.equal(intentRows(afterPreset), EVENT_STEPS, "the real-clock cooldown is gone");

  const again = await session.sequence();
  assert.equal(intentRows(again), EVENT_STEPS, "a repeat run is not under its own cooldown");
  assert.deepEqual(again!.rows.map(row => row.summary), first!.rows.map(row => row.summary), "runs are reproducible");
  assert.equal(host.retries, 3);
  assert.equal(session.view().sequence, again);
});

test("a preset and custom JSON play their intent on the stage, cancelling the previous playback", async () => {
  const { session, player, ready } = harness();
  await ready;
  await session.preset(preset("error"));
  assert.deepEqual(player.plays.map(intent => intent.id), ["lead:error"]);
  assert.equal(session.view().playback.mode, "intent");

  await session.custom("{\"kind\":\"lead:state_change\",\"payload\":{\"phase\":\"replying\"}}");
  assert.deepEqual(player.plays.map(intent => intent.id), ["lead:error", "lead:state_change"]);
  assert.deepEqual(player.moreFlags, [false, false], "a single click is not part of a walk");
  await player.finish();
  assert.equal(session.view().playback.mode, "idle", "a finished playback clears itself");

  await session.custom("{\"kind\":\"lead:state_change\",\"payload\":{\"phase\":\"replying\"}}");
  assert.equal(player.plays.length, 2, "the cooldown answer is null: nothing plays");
  assert.equal(session.view().playback.mode, "idle");
});

test("a preset or custom run that resolves after Stop or a newer click never takes the stage", async () => {
  const host = new GatedHost();
  const { session, player, ready } = harness(host);
  await ready;
  const stopped = session.preset(preset("error"));
  await drain();
  session.stopPlayback();
  host.gates.shift()!();
  await stopped;
  assert.equal(player.plays.length, 0, "Stop before the sandbox answered wins");
  assert.equal(session.view().playback.mode, "idle");

  const custom = session.custom("{\"kind\":\"lead:state_change\",\"payload\":{\"phase\":\"replying\"}}");
  await drain();
  session.stopPlayback();
  host.gates.shift()!();
  await custom;
  assert.equal(player.plays.length, 0, "a custom event is cancelled the same way");

  const live = session.preset(preset("turn_done"));
  await drain();
  host.gates.shift()!();
  await live;
  assert.equal(player.plays.length, 1, "an uncancelled run still plays");
});

test("a rejected custom event plays nothing and cancels the running playback", async () => {
  const { session, player, ready } = harness();
  await ready;
  await session.preset(preset("error"));
  await session.custom("{\"kind\":\"lead:dance\"}");
  assert.equal(player.plays.length, 1);
  assert.equal(session.view().playback.mode, "idle");
});

test("the sequence renders all rows first, then walks the intent rows with an active step", async () => {
  const { session, player, ready } = harness();
  await ready;
  const report = await session.sequence();
  assert.equal(report!.rows.length, SMOKE_SEQUENCE.length, "the whole table is there before any step plays");
  await drain();
  const rows = report!.rows.filter(row => row.intent);
  assert.deepEqual(player.plays, [rows[0]!.intent], "the first intent row plays first");
  assert.deepEqual(session.view().playback, { mode: "sequence", row: rows[0]!.index, step: 1, total: rows.length });

  await player.finish();
  assert.deepEqual(session.view().playback, { mode: "sequence", row: rows[1]!.index, step: 2, total: rows.length });
  assert.equal(player.plays.length, 2);
  for (let i = 2; i < rows.length; i++) await player.finish();
  assert.deepEqual(player.plays, rows.map(row => row.intent), "every intent row played, in order");
  await player.finish();
  assert.equal(session.view().playback.mode, "idle");
});

test("Stop, a preset, a re-run, and dispose each cancel the sequence walk", async () => {
  const { session, player, ready } = harness();
  await ready;
  await session.sequence();
  await drain();
  session.stopPlayback();
  await drain();
  assert.equal(session.view().playback.mode, "idle");
  assert.equal(player.plays.length, 1, "no further row plays after Stop");

  await session.sequence();
  await drain();
  const before = player.plays.length;
  await session.preset(preset("night"));
  await drain();
  assert.notEqual(session.view().playback.mode, "sequence");
  assert.equal(player.plays.length, before, "the sequence did not advance after the preset click");

  await session.sequence();
  await drain();
  const rerunFirst = player.plays.length;
  await session.sequence();
  await drain();
  assert.equal(player.plays.length, rerunFirst + 1, "a re-run restarts from its first intent row");
  assert.equal(session.view().playback.step, 1);

  session.dispose();
  await drain();
  assert.equal(session.view().playback.mode, "idle");
});

test("a click while the dry run is still working wins over the walk that would follow", async () => {
  const { session, player, ready } = harness();
  await ready;
  const running = session.sequence();
  session.stopPlayback();
  await running;
  await drain();
  assert.equal(player.plays.length, 0);
  assert.equal(session.view().playback.mode, "idle");
});

test("clicking a table row replays that step's intent; a row without one does nothing", async () => {
  const { session, player, ready } = harness();
  await ready;
  const report = await session.sequence();
  await drain();
  const rows = report!.rows;
  const withIntent = rows.find(row => row.intent && row.index > 3)!;
  const without = rows.find(row => !row.intent)!;
  assert.equal(session.playRow(without.index), false);
  assert.equal(session.playRow(withIntent.index), true);
  await drain();
  assert.equal(player.plays.at(-1), withIntent.intent);
  assert.deepEqual(session.view().playback, { mode: "intent", row: withIntent.index, step: withIntent.index, total: rows.length });
  const count = player.plays.length;
  await player.finish();
  assert.equal(player.plays.length, count, "a single-row replay does not continue the sequence walk");
  assert.equal(session.view().playback.mode, "idle");
});

test("beats with no playable clip are surfaced per row, and a walk marks all but its last row as followed", async () => {
  const { session, player, ready } = harness();
  await ready;
  player.skipped = 2;
  await session.preset(preset("error"));
  await player.finish();
  assert.deepEqual(session.view().skips, [{ row: null, count: 2 }]);

  player.skipped = 1;
  const report = await session.sequence();
  await drain();
  const rows = report!.rows.filter(row => row.intent);
  assert.equal(session.view().skips.length, 0, "a new run starts with no skips");
  for (let i = 0; i < rows.length; i++) await player.finish();
  assert.deepEqual(session.view().skips.map(skip => skip.row), rows.map(row => row.index));
  assert.ok(session.view().skips.every(skip => skip.count === 1));
  assert.deepEqual(player.moreFlags.slice(-rows.length), rows.map((_, i) => i < rows.length - 1));
});

test("a pack change cancels playback and a session without a player only reports", async () => {
  const { session, player, ready } = harness();
  await ready;
  await session.preset(preset("error"));
  assert.equal(session.view().playback.mode, "intent");
  await session.pack(null);
  assert.equal(session.view().playback.mode, "idle");
  assert.ok(player.stops >= 1);

  const bare = createSimSession({ fetch: async () => new Response(null, { status: 204 }), createHost: () => new CooldownHost(), broadcast() {}, now: () => NOW,
    builtins: () => ({}), catalogOf: () => ({ clips: [], expressions: [], gestures: [] }) });
  await bare.pack({ id: "fork", rev: "r0", manifest: {}, editable: true });
  const report = await bare.sequence();
  assert.equal(report?.rows.length, SMOKE_SEQUENCE.length);
  assert.equal(bare.view().playback.mode, "idle");
  assert.equal(bare.playRow(1), false);
});
