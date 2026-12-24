import { test } from "node:test";
import assert from "node:assert/strict";
import { createSandboxHost } from "./host.ts";
import { MEMORY_INVALID_WARNING } from "./memory.ts";
import type { FrameHandle, SandboxEnv, SandboxDiagnostic, SandboxState } from "./host.ts";
import { HARD_STALL_MS, SELF_BUDGET_MS, STRIKE_LIMIT } from "./types.ts";
import type { HostToBridge, MemoryCommit, MixerUpdate } from "./types.ts";

type Update = Extract<HostToBridge, { type: "update" }>;
function fixture(opts: { sink?: boolean; sinkThrows?: boolean; onCleanUpdate?: () => void } = {}) {
  let now = 0, hidden = false, next = 0;
  const timers = new Map<number, { at: number; fn(): void }>();
  let receive: (source: unknown, data: unknown) => void = () => {};
  const visibility = new Set<() => void>();
  const posts: HostToBridge[] = [];
  const source = {};
  let removed = false;
  const frame: FrameHandle = { window: source, post: m => posts.push(structuredClone(m)), remove: () => { removed = true; } };
  const env: SandboxEnv = {
    now: () => now, setTimer: (fn, ms) => { const id = ++next; timers.set(id, { at: now + ms, fn }); return id; },
    clearTimer: id => void timers.delete(id as number), createFrame: () => frame,
    listen: fn => { receive = fn; return () => {}; }, hidden: () => hidden,
    onVisibilityChange: fn => { visibility.add(fn); return () => visibility.delete(fn); },
  };
  const commits: MemoryCommit[] = [];
  const host = createSandboxHost({ env, ...(opts.onCleanUpdate ? { onCleanUpdate: opts.onCleanUpdate } : {}), ...(opts.sink === false ? {} : { commitMemory: (change: MemoryCommit) => {
    commits.push(change);
    if (opts.sinkThrows) throw new Error("sink broke");
  } }) });
  const states: MixerUpdate[] = [], swaps: number[] = [], diagnostics: SandboxDiagnostic[] = [];
  host.onMixerState(state => states.push(state));
  host.onSwapLaptop(epoch => swaps.push(epoch));
  host.onDiagnostic(d => diagnostics.push(d));
  const send = (data: Record<string, unknown>) => receive(source, { generationId: 1, ...data });
  const advance = (ms: number) => {
    const target = now + ms;
    for (;;) {
      const due = [...timers.entries()].filter(([, t]) => t.at <= target).sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0];
      if (!due) break;
      timers.delete(due[0]); now = Math.max(now, due[1].at); due[1].fn();
    }
    now = target;
  };
  return { host, posts, states, swaps, diagnostics, commits, timers, send, advance,
    stall(ms: number) { now += ms; },
    hidden(value: boolean) { hidden = value; for (const fn of visibility) fn(); },
    get removed() { return removed; },
    async ready(contract = "update") {
      const loaded = host.load({ packId: "a", etag: "1", scriptText: "test", builtinScenarios: {},
        ctx: { catalog: { clips: ["idle"], expressions: [], gestures: [] } } });
      send({ type: "ready", generationId: 0, ok: true });
      send({ type: "ready", ok: true, durationMs: 1, contract });
      await loaded;
    },
    updates: () => posts.filter((p): p is Update => p.type === "update"),
    reply(update: Update, data: Record<string, unknown> = {}) {
      send({ type: "update-result", seq: update.seq, durationMs: 1, ...data });
    },
  };
}
const event = (atMs: number) => ({ kind: "session:switch" as const, atMs, payload: { changed: true } });
const ctx = () => ({ catalog: { clips: ["idle"] } });
const hostReasonOf = (s: SandboxState) => s.status === "fallback" ? s.hostReason : undefined;

test("50ms update posts are fire-and-forget; hold has no per-call timeout; ack bounds hard stalls", async () => {
  const f = fixture(); await f.ready();
  assert.equal(f.host.contract(), "update"); assert.equal(f.host.isUpdateActive(), true);
  f.host.startUpdateTicker(ctx);
  f.advance(999);
  assert.equal(f.updates().length, 19);
  assert.equal(f.host.state().status, "active");
  f.advance(1);
  const ack = f.updates().at(-1)!;
  assert.equal(ack.ack, true);
  f.advance(HARD_STALL_MS - 1); assert.equal(f.host.state().status, "active");
  f.advance(1); assert.equal(f.host.state().status, "fallback"); assert.equal(f.removed, true);
  assert.equal(hostReasonOf(f.host.state()), "hard-stall", "ack stall code");
  assert.equal(f.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "hard-stall");
  assert.equal(f.host.isUpdateActive(), false);
});

test("fallback is reversible, omitted fields replace, and hint persists through holds", async () => {
  const f = fixture(); await f.ready(); f.host.startUpdateTicker(ctx);
  f.advance(50); f.reply(f.updates().at(-1)!, { state: { base: { clip: "idle" }, nextTickMs: 700 } });
  f.advance(699); assert.equal(f.updates().length, 1);
  f.advance(1); assert.equal(f.updates().length, 2);
  f.reply(f.updates().at(-1)!, { state: { fallback: true } });
  assert.equal(f.host.isUpdateActive(), false); assert.equal(f.host.contract(), "update");
  f.advance(700); f.reply(f.updates().at(-1)!, { state: {} });
  assert.equal(f.host.isUpdateActive(), true); assert.deepEqual(f.states.at(-1), {});
  f.host.dispose(); assert.equal(f.timers.size, 0);
});

test("events cap at 32 oldest first; scroll and hover coalesce; clicks stay distinct; events shorten hints", async () => {
  const f = fixture(); await f.ready(); f.host.startUpdateTicker(ctx);
  f.advance(50); f.reply(f.updates().at(-1)!, { state: { nextTickMs: 1000 } });
  for (let i = 0; i < 40; i++) f.host.queueEvent(event(i));
  f.advance(49); assert.equal(f.updates().length, 1);
  f.advance(1); assert.equal(f.updates().length, 2);
  assert.equal(f.updates().at(-1)!.events.length, 32);
  assert.equal(f.updates().at(-1)!.events[0]!.atMs, 8);
  assert.ok(f.diagnostics.some(d => /dropped/.test(d.message)));
  for (let i = 0; i < 4; i++) {
    f.host.queueEvent({ kind: "ui:scroll", atMs: i, payload: { scrollVelocity: i } });
    f.host.queueEvent({ kind: "ui:pointer", atMs: i, payload: { hover: "stage" } });
    f.host.queueEvent({ kind: "ui:pointer", atMs: i, payload: { hover: "stage", action: "click" } });
  }
  f.advance(50);
  const events = f.updates().at(-1)!.events;
  assert.equal(events.filter(e => e.kind === "ui:scroll").length, 1);
  assert.equal(events.filter(e => e.kind === "ui:pointer").length, 5);
});

test("hidden and collapsed pause posts, keep events and resume once with true elapsed dt and fresh context", async () => {
  const f = fixture(); await f.ready();
  let pending = false;
  f.host.startUpdateTicker(() => ({ ...ctx(), pendingLaptopSwap: pending }));
  f.advance(50);
  f.hidden(true); f.advance(2000);
  f.host.queueEvent(event(100)); pending = true;
  assert.equal(f.updates().length, 1);
  f.hidden(false);
  assert.equal(f.updates().length, 2);
  assert.equal(f.updates().at(-1)!.dtMs, 2000);
  assert.equal(f.updates().at(-1)!.events.length, 1);
  assert.equal(f.updates().at(-1)!.ctx.pendingLaptopSwap, true);
  f.host.setPaused(true); f.advance(4000); assert.equal(f.updates().length, 2);
  f.host.setPaused(false); assert.equal(f.updates().at(-1)!.dtMs, 4000);
});

test("strikes reset only clean valid results or clean alive; strike-limit budget violations stop generation", async () => {
  const f = fixture(); await f.ready(); f.host.startUpdateTicker(ctx);
  // Boundary: exactly SELF_BUDGET_MS is within budget and never strikes.
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: SELF_BUDGET_MS });
  assert.equal(f.diagnostics.some(d => d.kind === "strike"), false, "at-budget hold is clean");
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: SELF_BUDGET_MS + 1 });
  f.advance(50); f.reply(f.updates().at(-1)!, { error: "boom" });
  assert.equal(f.host.state().status, "active");
  assert.deepEqual(f.diagnostics.filter(d => d.kind === "strike").map(d => d.hostReason), ["self-budget", "handler-throw"]);
  f.advance(50); f.reply(f.updates().at(-1)!, { state: {} });
  for (let i = 0; i < STRIKE_LIMIT - 1; i++) { f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: SELF_BUDGET_MS + 1 }); }
  assert.equal(f.host.state().status, "active");
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: SELF_BUDGET_MS + 1 });
  assert.equal(f.host.state().status, "fallback");
  const struck = f.host.state();
  assert.equal(struck.status === "fallback" ? struck.recoverable : undefined, true, "strike-limit fallbacks are transient timing pressure");
  assert.equal(hostReasonOf(struck), "self-budget");
  assert.equal(f.diagnostics.findLast(d => d.kind === "strike")?.hostReason, "self-budget");
  assert.equal(f.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "self-budget");
});

test("epoch-matched clean flags commit once; stale and errored flags never commit", async () => {
  const f = fixture(); await f.ready();
  let epoch = 7; f.host.startUpdateTicker(ctx, undefined, () => epoch);
  f.advance(50); const old = f.updates().at(-1)!; epoch = 8;
  f.reply(old, { swapLaptop: true, pendingEpoch: 7 }); assert.deepEqual(f.swaps, []);
  f.advance(50); const fresh = f.updates().at(-1)!;
  f.reply(fresh, { swapLaptop: true, pendingEpoch: 8 }); f.reply(fresh, { swapLaptop: true, pendingEpoch: 8 });
  assert.deepEqual(f.swaps, [8]);
  f.advance(50); f.reply(f.updates().at(-1)!, { swapLaptop: true, pendingEpoch: 8, error: "fail" });
  assert.deepEqual(f.swaps, [8]);
});

test("legacy and update tickers can coexist without dispatching the wrong contract", async () => {
  const f = fixture();
  f.host.startTicker(ctx, () => {});
  f.host.startUpdateTicker(ctx);
  await f.ready(); f.advance(250);
  assert.equal(f.posts.filter(p => p.type === "tick").length, 0);
  assert.equal(f.updates().length, 5);
  const legacy = fixture(); await legacy.ready("legacy");
  legacy.host.queueEvent(event(1)); legacy.host.startUpdateTicker(ctx); legacy.advance(1000);
  assert.equal(legacy.updates().length, 0);
  assert.equal(legacy.host.isUpdateActive(), false);
});

test("clean alive clears ack hard stall and resets strikes; over-budget alive keeps strike count", async () => {
  const f = fixture(); await f.ready(); f.host.startUpdateTicker(ctx);
  // Two budget strikes before the 1 Hz ack.
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: SELF_BUDGET_MS + 1 });
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: SELF_BUDGET_MS + 1 });
  assert.equal(f.host.state().status, "active");
  f.advance(900);
  const firstAck = f.updates().at(-1)!;
  assert.equal(firstAck.ack, true);
  // Over-budget alive proves liveness (clears hard stall) without resetting strikes or double-striking.
  f.send({ type: "alive", seq: firstAck.seq, durationMs: SELF_BUDGET_MS + 1 });
  f.advance(300);
  assert.equal(f.host.state().status, "active");
  // Next 1 Hz ack gets a clean within-budget alive, resetting strikes to 0.
  f.advance(700);
  const secondAck = f.updates().at(-1)!;
  assert.equal(secondAck.ack, true);
  f.send({ type: "alive", seq: secondAck.seq, durationMs: 1 });
  // STRIKE_LIMIT-1 more strikes stay active only because clean alive reset
  // the count (the two pre-ack strikes would otherwise carry over).
  for (let i = 0; i < STRIKE_LIMIT - 1; i++) { f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: SELF_BUDGET_MS + 1 }); }
  assert.equal(f.host.state().status, "active");
  f.host.dispose();
});

test("stepUpdate posts ack:true, resolves holds on alive, returns state/swap, and bounds hangs", async () => {
  const f = fixture(); await f.ready();
  const holdPromise = f.host.stepUpdate!(50, [event(1)], ctx(), 3);
  const first = f.updates().at(-1)!;
  assert.equal(first.ack, true);
  assert.equal(first.pendingEpoch, 3);
  f.send({ type: "alive", seq: first.seq, durationMs: 1 });
  assert.deepEqual(await holdPromise, { state: null, durationMs: 1, warnings: [], fallback: false, swapLaptop: false });

  const statePromise = f.host.stepUpdate!(50, [], ctx(), 4);
  const second = f.updates().at(-1)!;
  f.reply(second, { state: { base: { clip: "idle" } }, swapLaptop: true, pendingEpoch: 4 });
  const res = await statePromise;
  assert.equal(res.fallback, false);
  assert.equal(res.swapLaptop, true);
  assert.equal(res.pendingEpoch, 4);
  assert.deepEqual(f.swaps, [4]);

  const stallPromise = f.host.stepUpdate!(50, [], ctx());
  f.advance(HARD_STALL_MS);
  const stalled = await stallPromise;
  assert.equal(stalled.fallback, true);
  assert.equal(f.host.state().status, "fallback");
  assert.equal(hostReasonOf(f.host.state()), "hard-stall", "stepUpdate stall code");
  assert.equal(f.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "hard-stall");
});

test("stepUpdate replay option carries all injected events plus mark feedback; ordinary batches keep the 32 cap", async () => {
  const f = fixture(); await f.ready();
  const events = Array.from({ length: 100 }, (_, i) => event(i + 1));
  const replayPromise = f.host.stepUpdate!(50, events, ctx(), undefined, { replay: true });
  const replayMsg = f.updates().at(-1)!;
  assert.equal(replayMsg.events.length, 100, "replay delivers every injected event and mark, none dropped oldest-first");
  f.reply(replayMsg, { state: { base: { clip: "idle" } } });
  await replayPromise;
  const ordinaryPromise = f.host.stepUpdate!(50, events, ctx());
  const ordinaryMsg = f.updates().at(-1)!;
  assert.equal(ordinaryMsg.events.length, 32, "the real-time bound is unchanged without the replay option");
  assert.equal(ordinaryMsg.events[0]!.atMs, 69, "ordinary batches still drop oldest first");
  f.reply(ordinaryMsg, {});
  await ordinaryPromise;
});

test("ack and stepUpdate hard watchdogs measure responsive time, invalidate on visibility, and classify recoverable", async () => {
  // Ack watchdog survives a single long main-thread stall and invalidates across visibility changes.
  const f = fixture(); await f.ready();
  f.host.startUpdateTicker(ctx);
  f.advance(1000);
  const ack = f.updates().at(-1)!;
  assert.equal(ack.ack, true);
  f.stall(1000);
  f.advance(0);
  assert.equal(f.host.state().status, "active", "single main-thread stall consumes only one 100 ms slice");
  f.send({ type: "alive", seq: ack.seq, durationMs: 1 });
  f.advance(50);
  const ack2 = f.updates().at(-1)!;
  assert.equal(ack2.ack, true);
  f.advance(HARD_STALL_MS - 50);
  f.hidden(true);
  f.advance(5000);
  assert.equal(f.host.state().status, "active");
  f.hidden(false);
  f.advance(HARD_STALL_MS - 1);
  assert.equal(f.host.state().status, "active", "resumed ack gets a full hard-stall responsive window");
  f.advance(1);
  const st = f.host.state();
  assert.equal(st.status, "fallback");
  assert.equal(st.status === "fallback" ? st.recoverable : undefined, true);
  assert.equal(hostReasonOf(st), "hard-stall");
  assert.equal(f.diagnostics.findLast(d => d.kind === "fallback")?.recoverable, true);
  assert.equal(f.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "hard-stall");
  f.host.dispose();

  // stepUpdate hard watchdog survives stalls, invalidates on visibility, and marks stall recoverable: true.
  const f2 = fixture(); await f2.ready();
  const pending = f2.host.stepUpdate!(50, [], ctx());
  f2.stall(500);
  f2.advance(0);
  assert.equal(f2.host.state().status, "active");
  f2.advance(100);
  f2.hidden(true);
  f2.advance(2000);
  f2.hidden(false);
  f2.advance(HARD_STALL_MS - 1);
  assert.equal(f2.host.state().status, "active");
  f2.advance(1);
  assert.equal((await pending).fallback, true);
  const st2 = f2.host.state();
  assert.equal(st2.status === "fallback" ? st2.recoverable : undefined, true);
  assert.equal(hostReasonOf(st2), "hard-stall");
  assert.equal(f2.diagnostics.findLast(d => d.kind === "fallback")?.recoverable, true);
  assert.equal(f2.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "hard-stall");
  f2.host.dispose();

  // Protocol violation in update-host is classified recoverable: false.
  const f3 = fixture(); await f3.ready();
  const bad = f3.host.stepUpdate!(50, [], ctx());
  f3.reply(f3.updates().at(-1)!, { protocolError: "not cloneable" });
  assert.equal((await bad).fallback, true);
  const st3 = f3.host.state();
  assert.equal(st3.status === "fallback" ? st3.recoverable : undefined, false);
  assert.equal(hostReasonOf(st3), "protocol-error");
  assert.equal(f3.diagnostics.findLast(d => d.kind === "fallback")?.recoverable, false);
  assert.equal(f3.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "protocol-error");
  f3.host.dispose();

  // Missing duration in update-host -> protocol-no-duration, permanent. The
  // pending step is never resolved on this path, so do not await it.
  const f4 = fixture(); await f4.ready();
  void f4.host.stepUpdate!(50, [], ctx());
  const noDurationSeq = f4.updates().at(-1)!.seq;
  f4.send({ type: "update-result", seq: noDurationSeq });
  const st4 = f4.host.state();
  assert.equal(st4.status === "fallback" ? st4.recoverable : undefined, false);
  assert.equal(hostReasonOf(st4), "protocol-no-duration");
  assert.equal(f4.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "protocol-no-duration");
  assert.equal(f4.diagnostics.findLast(d => d.kind === "fallback")?.recoverable, false);
  f4.host.dispose();
});

const FAKE_NOW = 1700000000000;
const WRITE_A = { schema: 1, value: { n: 1 }, ttlMs: 1500.9 };
function replyAt<T>(now: number, fn: () => T): T {
  const real = Date.now;
  Date.now = () => now;
  try { return fn(); } finally { Date.now = real; }
}
const memoryStamps = (f: ReturnType<typeof fixture>) =>
  f.commits.map(c => c === null ? null : { savedAtMs: c.snapshot.savedAtMs, expiresAtMs: c.expiresAtMs });

test("update-host stamps and commits clean state, hold and clear writes exactly once with host timestamps", async () => {
  const f = fixture(); await f.ready(); f.host.startUpdateTicker(ctx);
  f.advance(50);
  replyAt(FAKE_NOW, () => f.reply(f.updates().at(-1)!, { state: { base: { clip: "idle" } }, memory: WRITE_A }));
  assert.deepEqual(f.commits, [{
    write: WRITE_A,
    snapshot: { schema: 1, value: { n: 1 }, savedAtMs: FAKE_NOW },
    expiresAtMs: FAKE_NOW + 1500.9,
  }]);
  f.advance(50);
  replyAt(FAKE_NOW + 50, () => f.reply(f.updates().at(-1)!, { memory: { schema: 1, value: { n: 2 } } }));
  assert.deepEqual(f.commits[1], {
    write: { schema: 1, value: { n: 2 } },
    snapshot: { schema: 1, value: { n: 2 }, savedAtMs: FAKE_NOW + 50 },
    expiresAtMs: FAKE_NOW + 50 + 1800000,
  }, "memory-only hold reply commits");
  f.advance(50);
  f.reply(f.updates().at(-1)!, { state: {}, memory: null });
  assert.equal(f.commits[2], null, "null commits a clear");
  f.advance(50);
  f.reply(f.updates().at(-1)!, { state: {} });
  assert.equal(f.commits.length, 3, "absent memory key commits nothing");
  f.host.dispose();
});

test("update-host warn-drops malformed memory with no strike or fallback and state handling unaffected", async () => {
  const f = fixture(); await f.ready();
  const overhead = JSON.stringify({ schema: 1, value: { s: "" } }).length;
  let getterCalls = 0;
  const accessor: Record<string, unknown> = {};
  Object.defineProperty(accessor, "a", { enumerable: true, get: () => { getterCalls++; return 1; } });
  const malformed: unknown[] = [
    [], { schema: 2, value: {} }, { schema: 1, value: [] },
    { schema: 1, value: { n: NaN } }, { schema: 1, value: accessor },
    { schema: 1, value: JSON.parse('{"__proto__":{}}') as unknown },
    { schema: 1, value: { a: { b: { c: { d: {} } } } } },
    { schema: 1, value: {}, ttlMs: 0 }, { schema: 1, value: {}, ttlMs: 1800001 },
    { schema: 1, value: {}, ttlMs: "500" }, { schema: 1, value: {}, extra: 1 },
    { schema: 1, value: { s: "x".repeat(1024 - overhead) } },
    { schema: 1, value: { s: "x".repeat(1100) } }, undefined,
  ];
  for (const [index, bad] of malformed.entries()) {
    const pending = f.host.stepUpdate!(50, [], ctx());
    replyAt(FAKE_NOW, () => f.reply(f.updates().at(-1)!, { state: {}, memory: bad }));
    const step = await pending;
    assert.deepEqual(step.warnings, [MEMORY_INVALID_WARNING], `case ${index}`);
    assert.deepEqual(step.state, {}, `case ${index}: state survives`);
    assert.equal(step.fallback, false, `case ${index}`);
    assert.equal(f.host.state().status, "active", `case ${index}: no strike`);
  }
  assert.deepEqual(f.commits, []);
  assert.equal(getterCalls, 0);
  assert.equal(f.diagnostics.filter(d => d.message === MEMORY_INVALID_WARNING).length, malformed.length);
  // Hold-reply malformed memory warns the same way and still resolves as a hold.
  const hold = f.host.stepUpdate!(50, [], ctx());
  f.reply(f.updates().at(-1)!, { memory: { schema: 9, value: {} } });
  const holdStep = await hold;
  assert.equal(holdStep.state, null);
  assert.deepEqual(holdStep.warnings, [MEMORY_INVALID_WARNING]);
  assert.deepEqual(f.commits, []);
  f.host.dispose();
});

test("update-host never commits memory on error, protocol-error, invalid-state, over-budget or alive replies", async () => {
  const cases: Array<{ label: string; data: Record<string, unknown>; applied: boolean; status: string }> = [
    { label: "error", data: { error: "boom", memory: WRITE_A }, applied: false, status: "active" },
    { label: "invalid state", data: { state: { base: [] }, memory: WRITE_A }, applied: false, status: "fallback" },
    { label: "over-budget state", data: { state: { base: { clip: "idle" } }, durationMs: SELF_BUDGET_MS + 1, memory: WRITE_A }, applied: true, status: "active" },
    { label: "over-budget hold", data: { durationMs: SELF_BUDGET_MS + 1, memory: WRITE_A }, applied: false, status: "active" },
    { label: "protocol error", data: { protocolError: "uncloneable", memory: WRITE_A }, applied: false, status: "fallback" },
  ];
  for (const c of cases) {
    const f = fixture(); await f.ready(); f.host.startUpdateTicker(ctx);
    f.advance(50);
    f.reply(f.updates().at(-1)!, c.data);
    assert.deepEqual(f.commits, [], c.label);
    assert.equal(f.states.length, c.applied ? 1 : 0, c.label);
    assert.equal(f.host.state().status, c.status, c.label);
    f.host.dispose();
  }
  const f = fixture(); await f.ready(); f.host.startUpdateTicker(ctx);
  f.advance(50);
  f.send({ type: "alive", seq: f.updates().at(-1)!.seq, durationMs: 1, memory: WRITE_A });
  assert.deepEqual(f.commits, [], "alive replies never carry commits");
  f.host.dispose();
});

test("update-host drops duplicate and older-seq memory writes silently; newer seqs still commit", async () => {
  const f = fixture(); await f.ready(); f.host.startUpdateTicker(ctx);
  f.advance(150);
  const [first, second, third] = f.updates();
  replyAt(FAKE_NOW, () => f.reply(third!, { memory: { schema: 1, value: { v: "new" } } }));
  assert.equal(f.commits.length, 1);
  f.reply(second!, { memory: { schema: 1, value: { v: "old" } } });
  assert.equal(f.commits.length, 1, "older seq than the committed write is dropped");
  f.reply(third!, { memory: { schema: 1, value: { v: "dup" } } });
  assert.equal(f.commits.length, 1, "duplicate seq is consumed exactly once");
  f.reply(first!, { memory: null });
  assert.equal(f.commits.length, 1, "late clear from an older seq is dropped");
  assert.equal(f.diagnostics.some(d => d.message === MEMORY_INVALID_WARNING), false, "stale drops are silent");
  f.advance(50);
  replyAt(FAKE_NOW + 200, () => f.reply(f.updates().at(-1)!, { memory: { schema: 1, value: { v: "next" } } }));
  assert.deepEqual(memoryStamps(f), [
    { savedAtMs: FAKE_NOW, expiresAtMs: FAKE_NOW + 1800000 },
    { savedAtMs: FAKE_NOW + 200, expiresAtMs: FAKE_NOW + 200 + 1800000 },
  ]);
  f.host.dispose();
});

test("update-host epoch mismatch under the ticker drops memory and swap together; throwing epoch getters drop both", async () => {
  const f = fixture(); await f.ready();
  let epoch: unknown = 7;
  let epochThrows = false;
  f.host.startUpdateTicker(ctx, undefined, () => { if (epochThrows) throw new Error("epoch broke"); return epoch as number; });
  f.advance(50);
  const dispatched7 = f.updates().at(-1)!;
  epoch = 8;
  f.reply(dispatched7, { swapLaptop: true, pendingEpoch: 7, memory: WRITE_A });
  assert.deepEqual(f.swaps, [], "stale echo: no swap commit");
  assert.deepEqual(f.commits, [], "stale echo: no memory commit");
  f.advance(50);
  replyAt(FAKE_NOW, () => f.reply(f.updates().at(-1)!, { swapLaptop: true, pendingEpoch: 8, memory: WRITE_A }));
  assert.deepEqual(f.swaps, [8]);
  assert.equal(f.commits.length, 1);
  f.advance(50);
  const dispatched8 = f.updates().at(-1)!;
  epoch = 9;
  f.reply(dispatched8, { memory: WRITE_A });
  assert.equal(f.commits.length, 1, "no echo but dispatch epoch stale under ticker: dropped");
  epochThrows = true;
  f.advance(50);
  f.reply(f.updates().at(-1)!, { swapLaptop: true, pendingEpoch: 9, memory: WRITE_A });
  assert.deepEqual(f.swaps, [8], "throwing epoch getter: no swap");
  assert.equal(f.commits.length, 1, "throwing epoch getter: no memory");
  assert.equal(f.host.state().status, "active");
  f.host.dispose();

  // stepUpdate: an echo disagreeing with the dispatched epoch drops both, neither needs a ticker.
  const f2 = fixture(); await f2.ready();
  const pending = f2.host.stepUpdate!(50, [], ctx(), 3);
  f2.reply(f2.updates().at(-1)!, { state: {}, swapLaptop: true, pendingEpoch: 4, memory: WRITE_A });
  await pending;
  assert.deepEqual(f2.swaps, []);
  assert.deepEqual(f2.commits, []);
  const pending2 = f2.host.stepUpdate!(50, [], ctx());
  replyAt(FAKE_NOW, () => f2.reply(f2.updates().at(-1)!, { memory: WRITE_A }));
  await pending2;
  assert.equal(f2.commits.length, 1, "epoch-free stepUpdate commits memory");
  f2.host.dispose();
});

test("update-host without a memory sink (Studio/fallback shape) drops valid writes silently; a throwing sink cannot break state", async () => {
  const f = fixture({ sink: false }); await f.ready(); f.host.startUpdateTicker(ctx);
  f.advance(50);
  f.reply(f.updates().at(-1)!, { state: {}, memory: WRITE_A });
  assert.deepEqual(f.states, [{}]);
  assert.equal(f.host.state().status, "active");
  assert.equal(f.diagnostics.some(d => d.message === MEMORY_INVALID_WARNING), false);
  f.host.dispose();

  const f2 = fixture({ sinkThrows: true }); await f2.ready(); f2.host.startUpdateTicker(ctx);
  f2.advance(50);
  f2.reply(f2.updates().at(-1)!, { state: {}, memory: WRITE_A });
  assert.equal(f2.commits.length, 1, "sink saw the commit before throwing");
  assert.deepEqual(f2.states, [{}], "state still applied");
  assert.equal(f2.host.state().status, "active");
  f2.host.dispose();
});

test("onCleanUpdate fires only for validated within-budget update, hold and alive replies", async () => {
  let clean = 0;
  const f = fixture({ onCleanUpdate: () => { clean++; } });
  await f.ready();

  // Clean state result.
  const statePromise = f.host.stepUpdate!(50, [], ctx());
  f.reply(f.updates().at(-1)!, { state: {} });
  await statePromise;
  assert.equal(clean, 1);

  // Clean hold (no state field) still counts as clean operation.
  const holdPromise = f.host.stepUpdate!(50, [], ctx());
  f.reply(f.updates().at(-1)!, {});
  await holdPromise;
  assert.equal(clean, 2);

  // Clean alive heartbeat resolving a stepUpdate hold.
  const alivePromise = f.host.stepUpdate!(50, [], ctx());
  const aliveUpdate = f.updates().at(-1)!;
  f.send({ type: "alive", seq: aliveUpdate.seq, durationMs: 1 });
  await alivePromise;
  assert.equal(clean, 3);

  // Over-budget alive proves liveness without counting as clean.
  const slowAlive = f.host.stepUpdate!(50, [], ctx());
  f.send({ type: "alive", seq: f.updates().at(-1)!.seq, durationMs: SELF_BUDGET_MS + 1 });
  await slowAlive;
  assert.equal(clean, 3);

  // Over-budget state, an error, and an invalid mixer state never count clean.
  const overBudget = f.host.stepUpdate!(50, [], ctx());
  f.reply(f.updates().at(-1)!, { state: {}, durationMs: SELF_BUDGET_MS + 1 });
  await overBudget;
  assert.equal(clean, 3);
  const errored = f.host.stepUpdate!(50, [], ctx());
  f.reply(f.updates().at(-1)!, { error: "boom" });
  await errored;
  assert.equal(clean, 3);
  assert.equal(f.host.state().status, "active");
  const invalid = f.host.stepUpdate!(50, [], ctx());
  f.reply(f.updates().at(-1)!, { state: { base: [] } });
  await invalid;
  assert.equal(clean, 3);
  // Invalid mixer state is deterministic protocol failure, not another
  // strike: the generation latches as a non-recoverable fallback at once
  // (strike-limit real self-time strikes stay recoverable; see strikes test).
  assert.equal(f.host.state().status, "fallback");
  const st = f.host.state();
  assert.equal(st.status === "fallback" ? st.recoverable : undefined, false);
  assert.equal(hostReasonOf(st), "invalid-mixer-state");
  f.host.dispose();

  // A protocol violation is deterministic and never clean.
  let clean2 = 0;
  const f2 = fixture({ onCleanUpdate: () => { clean2++; } });
  await f2.ready();
  const bad = f2.host.stepUpdate!(50, [], ctx());
  f2.reply(f2.updates().at(-1)!, { protocolError: "not cloneable" });
  await bad;
  assert.equal(clean2, 0);
  const st2 = f2.host.state();
  assert.equal(st2.status === "fallback" ? st2.recoverable : undefined, false);
  assert.equal(hostReasonOf(st2), "protocol-error");
  f2.host.dispose();
});

test("invalid mixer state is an immediate deterministic protocol fallback, first upon and after strikes", async () => {
  // First invalid reply alone: no strike needed. The pending step resolves
  // as fallback, and swap/memory/clean/state application are all suppressed.
  let clean = 0;
  const f = fixture({ onCleanUpdate: () => { clean++; } });
  await f.ready();
  const bad = f.host.stepUpdate!(50, [], ctx(), 4);
  f.reply(f.updates().at(-1)!, { state: { base: [] }, swapLaptop: true, pendingEpoch: 4, memory: WRITE_A });
  assert.deepEqual(await bad, { state: null, durationMs: 1, warnings: [], fallback: true, swapLaptop: false });
  const st = f.host.state();
  assert.equal(st.status, "fallback");
  assert.equal(st.status === "fallback" ? st.recoverable : undefined, false);
  assert.equal(hostReasonOf(st), "invalid-mixer-state");
  const fallbackDiag = f.diagnostics.findLast(d => d.kind === "fallback");
  assert.match(fallbackDiag?.message ?? "", /protocol violation: invalid mixer state:/);
  assert.equal(fallbackDiag?.recoverable, false);
  assert.equal(fallbackDiag?.hostReason, "invalid-mixer-state");
  assert.equal(f.diagnostics.some(d => d.kind === "strike"), false, "invalid state is not a strike");
  assert.deepEqual(f.states, []);
  assert.deepEqual(f.swaps, [], "swap suppressed");
  assert.deepEqual(f.commits, [], "memory suppressed");
  assert.equal(clean, 0, "clean suppressed");

  // The same etag cannot be reloaded without a reset; retry() clears the latch.
  const postsBefore = f.posts.length;
  const again = await f.host.load({ packId: "a", etag: "1", scriptText: "test", builtinScenarios: {},
    ctx: { catalog: { clips: ["idle"], expressions: [], gestures: [] } } });
  assert.equal(again.status, "fallback");
  assert.equal(again.status === "fallback" ? again.recoverable : undefined, false);
  assert.equal(hostReasonOf(again), "invalid-mixer-state", "remembered fallback keeps its closed code");
  assert.equal(f.posts.length, postsBefore, "same-etag reload starts nothing");
  const retried = f.host.retry();
  f.send({ type: "ready", generationId: 0, ok: true });
  const retryGeneration = f.posts.at(-1)!.generationId;
  f.send({ type: "ready", generationId: retryGeneration, ok: true, durationMs: 1, contract: "update" });
  assert.equal((await retried).status, "active", "retry() resets the deterministic latch");
  f.host.dispose();

  // Mixed: two real strikes (over-budget, handler throw) stay active; an
  // invalid state then latches deterministic fallback instead of counting
  // as another (recoverable) strike.
  let clean2 = 0;
  const f2 = fixture({ onCleanUpdate: () => { clean2++; } });
  await f2.ready();
  const overBudget = f2.host.stepUpdate!(50, [], ctx());
  f2.reply(f2.updates().at(-1)!, { state: {}, durationMs: SELF_BUDGET_MS + 1 });
  await overBudget;
  const thrown = f2.host.stepUpdate!(50, [], ctx());
  f2.reply(f2.updates().at(-1)!, { error: "boom" });
  await thrown;
  assert.equal(f2.host.state().status, "active", "two strikes do not end the generation");
  const mixedBad = f2.host.stepUpdate!(50, [], ctx(), 5);
  f2.reply(f2.updates().at(-1)!, { state: { base: [] }, swapLaptop: true, pendingEpoch: 5, memory: WRITE_A });
  assert.deepEqual(await mixedBad, { state: null, durationMs: 1, warnings: [], fallback: true, swapLaptop: false });
  const st2 = f2.host.state();
  assert.equal(st2.status, "fallback");
  assert.equal(st2.status === "fallback" ? st2.recoverable : undefined, false,
    "invalid after strikes is deterministic, not a recoverable strike");
  assert.equal(hostReasonOf(st2), "invalid-mixer-state");
  assert.deepEqual(f2.diagnostics.filter(d => d.kind === "strike").map(d => d.hostReason), ["self-budget", "handler-throw"]);
  assert.equal(f2.diagnostics.filter(d => d.kind === "strike").length, 2, "invalid adds no strike");
  assert.deepEqual(f2.swaps, []);
  assert.deepEqual(f2.commits, []);
  assert.equal(clean2, 0);
  assert.equal(f2.states.length, 1, "only the valid over-budget state applied; invalid applies none");
  f2.host.dispose();
});

test("conductorSnapshot reports cold, pending, ack, elapsed, paused, and reset states", async () => {
  const f = fixture();
  const snap = () => f.host.conductorSnapshot!();
  // Cold: a never-loaded host has no generation, ticker, or ack marker.
  assert.deepEqual(snap(), {
    generationId: 0, strikes: 0, paused: false, inflight: false,
    pendingUpdatesCount: 0, pendingAck: false, lastAckAgeMs: null, startupBudgetMs: 2000,
  });
  await f.ready();
  assert.equal(snap().generationId, 1);
  assert.equal(snap().lastAckAgeMs, null, "no ticker yet: the ack age is the null sentinel");

  // Ticker running: fire-and-forget updates stay pending until replied to,
  // and the ack age counts from the ticker's lastAckAt cadence marker (0).
  f.host.startUpdateTicker(ctx);
  assert.equal(snap().lastAckAgeMs, 0);
  assert.equal(snap().pendingUpdatesCount, 0);
  f.advance(120);
  assert.equal(f.updates().length, 2);
  assert.equal(snap().pendingUpdatesCount, 2);
  assert.equal(snap().pendingAck, false);
  assert.equal(snap().lastAckAgeMs, 120);
  f.reply(f.updates()[1]!, { state: {} });
  f.reply(f.updates()[0]!, { state: {} });
  assert.equal(snap().pendingUpdatesCount, 0);
  assert.equal(snap().lastAckAgeMs, 120, "replies do not move the ack-cadence marker");

  // The 1 Hz ack tick posts ack:true, arms pendingAck, and resets the age
  // to 0 at dispatch; the age then grows until the next ack tick.
  f.advance(880);
  const ackPost = f.updates().at(-1)!;
  assert.equal(ackPost.ack, true);
  assert.equal(snap().pendingAck, true);
  assert.equal(snap().lastAckAgeMs, 0);
  assert.equal(snap().pendingUpdatesCount, 18, "every unreplied ticker post stays pending");
  f.advance(30);
  assert.equal(snap().lastAckAgeMs, 30);
  assert.equal(snap().pendingAck, true);
  f.send({ type: "alive", seq: ackPost.seq, durationMs: 1 });
  assert.equal(snap().pendingAck, false, "a clean alive releases the ack slot");
  assert.equal(snap().lastAckAgeMs, 30, "the ack reply itself does not move the marker");

  // Explicit pause: no posts, the ack slot is released, and the age keeps
  // counting from the same marker. Resuming fires a fresh ack tick.
  f.host.setPaused(true);
  assert.equal(snap().paused, true);
  const postsAtPause = f.updates().length;
  f.advance(4000);
  assert.equal(f.updates().length, postsAtPause);
  assert.equal(snap().paused, true);
  assert.equal(snap().lastAckAgeMs, 4030);
  f.host.setPaused(false);
  assert.equal(snap().paused, false);
  assert.equal(snap().pendingAck, true, "resume posts an overdue ack tick immediately");
  assert.equal(snap().lastAckAgeMs, 0);

  // Hidden behaves like the explicit pause for the snapshot.
  f.hidden(true);
  assert.equal(snap().paused, true);
  assert.equal(snap().pendingAck, false);
  f.hidden(false);
  assert.equal(snap().paused, false);

  // Dispose resets the update side: nothing pending, no ticker marker.
  f.host.dispose();
  assert.deepEqual(snap(), {
    generationId: 0, strikes: 0, paused: false, inflight: false,
    pendingUpdatesCount: 0, pendingAck: false, lastAckAgeMs: null, startupBudgetMs: 2000,
  });
});

test("conductorSnapshot counts stepUpdate pendings without arming the ticker ack, and stays detached", async () => {
  const f = fixture(); await f.ready();
  const snap = () => f.host.conductorSnapshot!();
  assert.equal(snap().lastAckAgeMs, null);
  const pending = f.host.stepUpdate!(50, [], ctx());
  assert.equal(snap().pendingUpdatesCount, 1);
  assert.equal(snap().pendingAck, false, "stepUpdate never arms the ticker ack slot");
  assert.equal(snap().inflight, false, "the legacy call slot is untouched by updates");
  f.reply(f.updates().at(-1)!, { state: {} });
  await pending;
  assert.equal(snap().pendingUpdatesCount, 0);

  // A secret-bearing handler error strikes through diagnostics, yet never
  // reaches the snapshot, and scribbling on a returned copy is harmless.
  const secret = "do-not-leak-6550";
  const struck = f.host.stepUpdate!(50, [], ctx());
  f.reply(f.updates().at(-1)!, { error: "boom " + secret });
  await struck;
  const copy = snap();
  assert.equal(copy.strikes, 1);
  assert.ok(!JSON.stringify(copy).includes(secret));
  copy.strikes = 99;
  copy.pendingUpdatesCount = 99;
  copy.lastAckAgeMs = 99;
  const fresh = snap();
  assert.notStrictEqual(fresh, copy);
  assert.equal(fresh.strikes, 1);
  assert.equal(fresh.pendingUpdatesCount, 0);
  assert.equal(fresh.lastAckAgeMs, null);
  f.host.dispose();
});
