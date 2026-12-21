import assert from "node:assert/strict";
import { test } from "node:test";
import { buildContext, timeOfDay, utcHour } from "../companion-state-machine/dto.ts";
import type { SandboxHost, SandboxLoad, SandboxState } from "../companion-state-machine/host.ts";
import {
  cloneReplayCatalog, cloneScenarioTable, freshCtx, loadReplayHostEngine,
  REPLAY_RNG_SEED, REPLAY_UTC_MS, resetReplayBaseCtx, studioNotifications,
} from "./layered-replay-session.ts";
import type { SimReplaySource } from "./layered-replay-session.ts";

type Rec = { [key: string]: unknown };
const settle = () => new Promise<void>(resolve => setImmediate(resolve));
async function drain(times = 4) { for (let i = 0; i < times; i++) await settle(); }

const catalog = () => ({
  clips: ["wave"], expressions: ["joy"], gestures: ["point"],
  stickers: ["star"], particles: ["sparkle"],
});
const hostSource = (over: Partial<Extract<SimReplaySource, { kind: "host" }>> = {}): Extract<SimReplaySource, { kind: "host" }> => ({
  kind: "host", packId: "fork", etag: "r0", scriptText: "export {};",
  builtinScenarios: { oops: { on: "session.error", durationMs: 900, steps: [{ clip: "sad", ms: 900 }] } },
  catalog: catalog(),
  baseCtx: { ui: { clockMs: 123, windowMode: "floating" }, pendingLaptopSwap: true, lead: { phase: "thinking" } },
  ...over,
});

/** Minimal SandboxHost stand-in recording loads/disposals. */
class FakeHost {
  loads: SandboxLoad[] = [];
  disposeCalls = 0;
  loadBehavior: (spec: SandboxLoad) => Promise<SandboxState> =
    async spec => ({ status: "active", packId: spec.packId, etag: spec.etag, generationId: 1 });
  async load(spec: SandboxLoad): Promise<SandboxState> {
    this.loads.push(spec);
    return this.loadBehavior(spec);
  }
  dispose() { this.disposeCalls++; }
}
const asHost = (h: FakeHost) => h as unknown as SandboxHost;

test("replay UTC epoch is fixed and derives the UTC time-of-day in any timezone", () => {
  assert.equal(REPLAY_UTC_MS, Date.UTC(2026, 0, 15, 10, 0, 0));
  const at = (clockMs: number, utcClock?: boolean) =>
    buildContext({ ui: { clockMs, ...(utcClock ? { utcClock: true } : {}) } }).ui;
  assert.equal(at(REPLAY_UTC_MS, true).timeOfDay, timeOfDay(utcHour(REPLAY_UTC_MS)));
  assert.equal(at(REPLAY_UTC_MS, true).timeOfDay, "morning", "10:00 UTC is morning wherever the runner sits");
  assert.equal(at(REPLAY_UTC_MS, true).utcClock, true);
  assert.equal(at(REPLAY_UTC_MS + 14 * 3_600_000, true).timeOfDay, "night", "the same instant +14h is 00:00 UTC");
  const ordinary = at(REPLAY_UTC_MS + 14 * 3_600_000);
  assert.equal(ordinary.utcClock, undefined, "ordinary clocks never carry the replay flag");
});

test("freshCtx and resetReplayBaseCtx are deterministic, isolated, and manifest-driven", () => {
  assert.deepEqual(freshCtx(), {
    lead: { phase: "idle", openAsks: 0, runningSubagents: 0, inactive: false, lastToolKind: "none" },
    rail: { pendingApprovals: 0, failures: 0, completions: 0, activeSessions: 1 },
    ui: { composerTyping: false, scrollVelocity: 0, windowMode: "docked", hover: "none" },
    messenger: { unreadCount: 0 },
    notifications: { autoCues: true, disabled: [] },
    pendingLaptopSwap: false,
  });
  const a = freshCtx(); const b = freshCtx();
  (a["lead"] as Rec)["phase"] = "error";
  assert.equal((b["lead"] as Rec)["phase"], "idle", "each call returns fresh nested objects");

  const manifest: Rec = {
    notifications: { auto_cues: false },
    scenarios: { subagent_dispatch: { disabled: true }, mail_send: { disabled: true }, other: { disabled: true } },
  };
  assert.deepEqual(studioNotifications(manifest), { autoCues: false, disabled: ["agent_spawn", "mail_sent"] });
  assert.deepEqual(studioNotifications({}), { autoCues: true, disabled: [] });

  const base = resetReplayBaseCtx(manifest);
  assert.deepEqual(base["notifications"], { autoCues: false, disabled: ["agent_spawn", "mail_sent"] });
  assert.equal("memory" in base || "input" in base || "brain" in base, false, "no live patches leak into the reset context");
  (base["notifications"] as Rec)["disabled"] = ["mutated"];
  assert.deepEqual(resetReplayBaseCtx(manifest)["notifications"], { autoCues: false, disabled: ["agent_spawn", "mail_sent"] });
});

test("replay clones copy arrays deeply enough that mutations never reach the source", () => {
  const src = catalog();
  const clone = cloneReplayCatalog(src);
  clone.clips.push("evil"); clone.stickers!.push("evil"); clone.particles!.push("evil");
  assert.deepEqual(src, catalog());
  const bare = cloneReplayCatalog({ clips: [], expressions: [], gestures: [] });
  assert.equal("stickers" in bare, false, "absent optional arrays stay absent");

  const table = hostSource().builtinScenarios;
  const tableClone = cloneScenarioTable(table);
  tableClone["oops"]!.steps![0]!.clip = "evil";
  assert.equal(table["oops"]!.steps![0]!.clip, "sad");
  assert.notEqual(tableClone, table);
});

test("loadReplayHostEngine seeds the fresh host at the replay UTC clock and never disposes it", async () => {
  const host = new FakeHost();
  const src = hostSource();
  const eng = await loadReplayHostEngine(() => asHost(host), src);
  assert.equal(eng, host, "the fresh host itself is the replay engine");
  assert.equal(host.disposeCalls, 0);
  const ctx = host.loads[0]!.ctx as Rec;
  const ui = ctx["ui"] as Rec;
  assert.equal(ui["clockMs"], REPLAY_UTC_MS);
  assert.equal(ui["utcClock"], true);
  assert.equal(ui["windowMode"], "floating", "base ui fields survive under the replay clock");
  assert.equal(ctx["pendingLaptopSwap"], false, "a live swap flag in baseCtx is cleared for replay");
  assert.equal(ctx["catalog"], src.catalog);
  assert.equal(host.loads[0]!.scriptText, "export {};");
  assert.equal(host.loads[0]!.rngSeed, REPLAY_RNG_SEED, "replay loads carry the fixed replay RNG seed");
  assert.equal(REPLAY_RNG_SEED, Math.floor(REPLAY_UTC_MS / 1000) >>> 0, "the replay RNG seed is pinned to the fixed replay epoch");
});

test("loadReplayHostEngine returns null without creating a host for a pre-aborted signal", async () => {
  let created = 0;
  const controller = new AbortController();
  controller.abort();
  const eng = await loadReplayHostEngine(() => { created++; return asHost(new FakeHost()); }, hostSource(), controller.signal);
  assert.equal(eng, null);
  assert.equal(created, 0);
});

test("loadReplayHostEngine aborts a stalled load, disposes exactly once, and fences the late settle", async () => {
  const host = new FakeHost();
  let settleLoad!: () => void;
  host.loadBehavior = spec => new Promise(resolve => { settleLoad = () => resolve({ status: "active", packId: spec.packId, etag: spec.etag, generationId: 1 }); });
  const controller = new AbortController();
  const pending = loadReplayHostEngine(() => asHost(host), hostSource(), controller.signal);
  await drain();
  assert.equal(host.loads.length, 1, "the load started before the abort");
  controller.abort();
  assert.equal(await pending, null);
  assert.equal(host.disposeCalls, 1);
  settleLoad();
  await drain();
  assert.equal(host.disposeCalls, 1, "a late-resolving load never resurrects or re-disposes the host");
});

test("loadReplayHostEngine disposes exactly once on fallback, sync throw, and rejection", async () => {
  const fallback = new FakeHost();
  fallback.loadBehavior = async spec => ({ status: "fallback", packId: spec.packId, etag: spec.etag, reason: "nope" });
  assert.equal(await loadReplayHostEngine(() => asHost(fallback), hostSource()), null);
  assert.equal(fallback.disposeCalls, 1);

  const throwing = new FakeHost();
  throwing.loadBehavior = () => { throw new Error("sync boom"); };
  assert.equal(await loadReplayHostEngine(() => asHost(throwing), hostSource()), null);
  assert.equal(throwing.disposeCalls, 1);

  const rejecting = new FakeHost();
  rejecting.loadBehavior = async () => { throw new Error("async boom"); };
  assert.equal(await loadReplayHostEngine(() => asHost(rejecting), hostSource()), null);
  assert.equal(rejecting.disposeCalls, 1);
});

test("loadReplayHostEngine removes its abort listener once the load lands", async () => {
  const host = new FakeHost();
  const controller = new AbortController();
  let removed = 0;
  const signal = {
    get aborted() { return controller.signal.aborted; },
    addEventListener: controller.signal.addEventListener.bind(controller.signal),
    removeEventListener: (...args: Parameters<typeof controller.signal.removeEventListener>) => {
      removed++;
      controller.signal.removeEventListener(...args);
    },
  } as unknown as AbortSignal;
  const eng = await loadReplayHostEngine(() => asHost(host), hostSource(), signal);
  assert.ok(eng);
  assert.equal(removed, 1);
  controller.abort();
  await drain();
  assert.equal(host.disposeCalls, 0, "a post-load abort cannot dispose a handed-off engine");
});
