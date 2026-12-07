import { test } from "node:test";
import assert from "node:assert/strict";
import { createSandboxHost } from "./host.ts";
import type { FrameHandle, SandboxEnv, SandboxDiagnostic } from "./host.ts";
import type { HostToBridge, MixerUpdate } from "./types.ts";

type Update = Extract<HostToBridge, { type: "update" }>;
function fixture() {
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
  const host = createSandboxHost({ env });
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
  return { host, posts, states, swaps, diagnostics, timers, send, advance,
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
  f.advance(249); assert.equal(f.host.state().status, "active");
  f.advance(1); assert.equal(f.host.state().status, "fallback"); assert.equal(f.removed, true);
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

test("strikes reset only clean valid results or clean alive; three budget violations stop generation", async () => {
  const f = fixture(); await f.ready(); f.host.startUpdateTicker(ctx);
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: 6 });
  f.advance(50); f.reply(f.updates().at(-1)!, { state: { base: [] } });
  assert.equal(f.host.state().status, "active");
  f.advance(50); f.reply(f.updates().at(-1)!, { state: {} });
  for (let i = 0; i < 2; i++) { f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: 6 }); }
  assert.equal(f.host.state().status, "active");
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: 6 });
  assert.equal(f.host.state().status, "fallback");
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
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: 6 });
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: 6 });
  assert.equal(f.host.state().status, "active");
  f.advance(900);
  const firstAck = f.updates().at(-1)!;
  assert.equal(firstAck.ack, true);
  // Over-budget alive proves liveness (clears hard stall) without resetting strikes or double-striking.
  f.send({ type: "alive", seq: firstAck.seq, durationMs: 6 });
  f.advance(300);
  assert.equal(f.host.state().status, "active");
  // Next 1 Hz ack gets a clean within-budget alive, resetting strikes to 0.
  f.advance(700);
  const secondAck = f.updates().at(-1)!;
  assert.equal(secondAck.ack, true);
  f.send({ type: "alive", seq: secondAck.seq, durationMs: 1 });
  // Two more strikes should stay active because clean alive reset the count.
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: 6 });
  f.advance(50); f.reply(f.updates().at(-1)!, { durationMs: 6 });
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
  f.advance(250);
  const stalled = await stallPromise;
  assert.equal(stalled.fallback, true);
  assert.equal(f.host.state().status, "fallback");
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
  f.advance(200);
  f.hidden(true);
  f.advance(5000);
  assert.equal(f.host.state().status, "active");
  f.hidden(false);
  f.advance(249);
  assert.equal(f.host.state().status, "active", "resumed ack gets a full 250 ms responsive window");
  f.advance(1);
  const st = f.host.state();
  assert.equal(st.status, "fallback");
  assert.equal(st.status === "fallback" ? st.recoverable : undefined, true);
  assert.equal(f.diagnostics.findLast(d => d.kind === "fallback")?.recoverable, true);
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
  f2.advance(249);
  assert.equal(f2.host.state().status, "active");
  f2.advance(1);
  assert.equal((await pending).fallback, true);
  const st2 = f2.host.state();
  assert.equal(st2.status === "fallback" ? st2.recoverable : undefined, true);
  assert.equal(f2.diagnostics.findLast(d => d.kind === "fallback")?.recoverable, true);
  f2.host.dispose();

  // Protocol violation in update-host is classified recoverable: false.
  const f3 = fixture(); await f3.ready();
  const bad = f3.host.stepUpdate!(50, [], ctx());
  f3.reply(f3.updates().at(-1)!, { protocolError: "not cloneable" });
  assert.equal((await bad).fallback, true);
  const st3 = f3.host.state();
  assert.equal(st3.status === "fallback" ? st3.recoverable : undefined, false);
  assert.equal(f3.diagnostics.findLast(d => d.kind === "fallback")?.recoverable, false);
  f3.host.dispose();
});
