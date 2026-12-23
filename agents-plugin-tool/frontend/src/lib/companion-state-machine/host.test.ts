import { test } from "node:test";
import assert from "node:assert/strict";
import { createSandboxHost } from "./host.ts";
import type { FrameHandle, SandboxBridgeSlot, SandboxDiagnostic, SandboxEnv, SandboxHost, SandboxResult, SandboxState } from "./host.ts";
import { TIMESTAMP_MAX } from "./dto.ts";
import {
  BRIDGE_STARTUP_TIMEOUT_MS, CALL_TIMEOUT_MS, HARD_STALL_MS, INIT_TIMEOUT_MS, SELF_BUDGET_MS, STRIKE_LIMIT, TICK_INTERVAL_MS,
} from "./types.ts";
import type { HostToBridge } from "./types.ts";
import { SCRIPT_MAX_BYTES } from "./types.ts";

type FakeFrame = FrameHandle & { posts: HostToBridge[]; removed: boolean; src: string };
type Timer = { due: number; order: number; fn: () => void };

/** Deterministic env: a manual clock, recorded frames and a direct message bus. */
function fakeEnv() {
  let now = 0, order = 0, nextId = 1, hidden = false;
  const timers = new Map<number, Timer>();
  const frames: FakeFrame[] = [];
  let handler: ((source: unknown, data: unknown) => void) | null = null;
  const visibility = new Set<() => void>();
  const env: SandboxEnv = {
    now: () => now,
    setTimer(fn, ms) {
      const id = nextId++;
      timers.set(id, { due: now + Math.max(0, ms), order: order++, fn });
      return id;
    },
    clearTimer: handle => void timers.delete(handle as number),
    createFrame(src) {
      const frame: FakeFrame = {
        window: { frame: frames.length }, posts: [], removed: false, src,
        post(message) { frame.posts.push(structuredClone(message)); },
        remove() { frame.removed = true; },
      };
      frames.push(frame);
      return frame;
    },
    listen(fn) {
      handler = fn;
      return () => { handler = null; };
    },
    hidden: () => hidden,
    onVisibilityChange(fn) {
      visibility.add(fn);
      return () => visibility.delete(fn);
    },
  };
  return {
    env, frames, timers,
    get time() { return now; },
    /** Runs every timer due within ms, in (due, registration) order, including ones registered meanwhile. */
    advance(ms: number) {
      const target = now + ms;
      for (;;) {
        let next: [number, Timer] | null = null;
        for (const entry of timers) {
          if (entry[1].due > target) continue;
          if (!next || entry[1].due < next[1].due || (entry[1].due === next[1].due && entry[1].order < next[1].order)) next = entry;
        }
        if (!next) break;
        timers.delete(next[0]);
        // An overdue timer (after a stall) fires late, at the current time.
        now = Math.max(now, next[1].due);
        next[1].fn();
      }
      now = target;
    },
    /** A main-thread stall: the clock moves and no timer fires until the next advance. */
    stall(ms: number) { now += ms; },
    send(source: unknown, data: unknown) { handler?.(source, data); },
    setHidden(value: boolean) {
      hidden = value;
      for (const fn of [...visibility]) fn();
    },
  };
}

type Fake = ReturnType<typeof fakeEnv>;

const flush = () => new Promise<void>(resolve => setImmediate(resolve));

function lastPost(frame: FakeFrame): HostToBridge {
  const post = frame.posts.at(-1);
  assert.ok(post, "the host posted nothing");
  return post;
}

function callPost(frame: FakeFrame): { generationId: number; seq: number; type: string } & { [key: string]: unknown } {
  const post = lastPost(frame);
  assert.ok(post.type === "event" || post.type === "tick" || post.type === "probe", "last post is " + post.type);
  return post as never;
}

const EVENT = { kind: "lead:state_change", atMs: 10, payload: { phase: "replying", inactive: false } };
const CTX = { catalog: { clips: ["wave_clip"], expressions: ["happy"], gestures: [] } };
const LOAD = { packId: "pack-a", etag: "rev-1", scriptText: "export function onEvent() { return null; }", builtinScenarios: {} };

async function activeHost(fake: Fake = fakeEnv(), load = LOAD) {
  const host = createSandboxHost({ env: fake.env });
  const diagnostics: SandboxDiagnostic[] = [];
  host.onDiagnostic(d => diagnostics.push(d));
  const loaded = host.load(load);
  const frame = fake.frames.at(-1)!;
  assert.equal(frame.src, "/companion/state-machine-sandbox");
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const init = lastPost(frame);
  assert.equal(init.type, "init");
  fake.send(frame.window, { type: "booted", generationId: init.generationId });
  fake.send(frame.window, { type: "ready", generationId: init.generationId, ok: true, durationMs: 1 });
  assert.equal((await loaded).status, "active");
  return { fake, host, frame, generationId: init.generationId, diagnostics };
}

function track(promise: Promise<SandboxResult>) {
  const box: { result?: SandboxResult } = {};
  void promise.then(result => { box.result = result; });
  return box;
}

function reply(fake: Fake, frame: FakeFrame, extra: { [key: string]: unknown } = {}) {
  const post = callPost(frame);
  fake.send(frame.window, { type: "result", generationId: post.generationId, seq: post.seq, intent: null, durationMs: 1, ...extra });
}

const strikes = (diagnostics: SandboxDiagnostic[]) => diagnostics.filter(d => d.kind === "strike").length;
const hostReasonOf = (s: SandboxState) => s.status === "fallback" ? s.hostReason : undefined;

test("watchdog constants pin the relaxed budgets with call-to-hard-stall drift margin", () => {
  assert.deepEqual([SELF_BUDGET_MS, INIT_TIMEOUT_MS, CALL_TIMEOUT_MS, HARD_STALL_MS, STRIKE_LIMIT], [15, 1500, 150, 1000, 5]);
  assert.ok(HARD_STALL_MS - CALL_TIMEOUT_MS >= 100, "call window keeps >= 100 ms drift margin below the hard stall");
});

test("init waits for the bridge hello and posts allowlisted ctx", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  void host.load({ ...LOAD, ctx: { lead: { phase: "tool", title: "secret title" }, prose: "never" } });
  const frame = fake.frames[0]!;
  assert.equal(frame.posts.length, 0, "nothing is posted before the hello");
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const init = lastPost(frame);
  assert.equal(init.type, "init");
  if (init.type !== "init") return;
  assert.ok(init.generationId > 0);
  assert.equal(init.initialCtx.lead.phase, "tool");
  assert.ok(!JSON.stringify(init).includes("secret") && !JSON.stringify(init).includes("never"));
  assert.equal(host.state().status, "loading");
});

test("replay rngSeed is forwarded to the worker init; live loads omit it", async () => {
  const initFor = (load: typeof LOAD & { rngSeed?: number }) => {
    const fake = fakeEnv();
    const host = createSandboxHost({ env: fake.env });
    void host.load(load);
    const frame = fake.frames[0]!;
    fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
    const init = lastPost(frame);
    assert.equal(init.type, "init");
    host.dispose();
    return init;
  };
  const seeded = initFor({ ...LOAD, rngSeed: 12345 });
  if (seeded.type !== "init") return;
  assert.equal(seeded.rngSeed, 12345);
  const live = initFor(LOAD);
  assert.equal("rngSeed" in live, false, "live loads never seed the worker random");
  const bogus = initFor({ ...LOAD, rngSeed: Number.NaN });
  assert.equal("rngSeed" in bogus, false, "a non-finite seed is dropped, never posted");
});

test("events and ctx are sanitized before postMessage", async () => {
  const { fake, host, frame } = await activeHost();
  const pending = track(host.onEvent({ ...EVENT, payload: { ...EVENT.payload, text: "prose" }, extra: 1 }, { ...CTX, lead: { model: "/etc/passwd" } }));
  const post = callPost(frame);
  assert.deepEqual(post["event"], { kind: "lead:state_change", atMs: 10, payload: { phase: "replying", inactive: false } });
  assert.equal((post["ctx"] as { lead: { model: string } }).lead.model, "");
  reply(fake, frame);
  await flush();
  assert.equal(pending.result?.fallback, false);
  const rejected = await host.onEvent({ kind: "lead:unknown", atMs: 1 }, CTX);
  assert.deepEqual(rejected.warnings, ["the event was rejected by the allowlist"]);
});

test("messages from another source, a stale generation or an unknown seq are dropped", async () => {
  const { fake, host, frame, generationId } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  const { seq } = callPost(frame);
  const intent = { pose: "stand" };
  fake.send({ frame: "other" }, { type: "result", generationId, seq, intent, durationMs: 1 });
  fake.send(frame.window, { type: "result", generationId: generationId + 1, seq, intent, durationMs: 1 });
  fake.send(frame.window, { type: "result", generationId, seq: seq + 1, intent, durationMs: 1 });
  fake.send(frame.window, { type: "ready", generationId, ok: false, durationMs: 0 });
  await flush();
  // Compared as a boolean: an assertion on pending.result itself would narrow it to undefined below.
  assert.equal(pending.result === undefined, true);
  assert.equal(host.state().status, "active");
  fake.send(frame.window, { type: "result", generationId, seq, intent, durationMs: 1 });
  await flush();
  assert.deepEqual(pending.result?.intent, { pose: "stand", priority: 1 });
  // A duplicate of the answered seq is no longer pending.
  fake.send(frame.window, { type: "result", generationId, seq, intent: { pose: 1 }, durationMs: 1 });
  assert.equal(host.state().status, "active");
});

test("a reply queued behind the call timer is drained, not a strike", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  const { generationId, seq } = callPost(frame);
  // Registered after the host's deadline with the same due time: it models a
  // reply already queued when a main-thread stall releases the timer.
  fake.env.setTimer(() => fake.send(frame.window, { type: "result", generationId, seq, intent: { pose: "stand" }, durationMs: 1 }), CALL_TIMEOUT_MS);
  fake.advance(CALL_TIMEOUT_MS);
  await flush();
  assert.deepEqual(pending.result?.intent, { pose: "stand", priority: 1 });
  assert.equal(strikes(diagnostics), 0);
});

test("a main-thread stall past the call window is not charged; the reply then lands", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  const { generationId, seq } = callPost(frame);
  fake.stall(CALL_TIMEOUT_MS * 2);
  fake.advance(0);
  await flush();
  const settled = (): boolean => pending.result !== undefined;
  assert.equal(settled(), false, "the window re-armed instead of expiring");
  assert.equal(strikes(diagnostics), 0);
  fake.send(frame.window, { type: "result", generationId, seq, intent: { pose: "stand" }, durationMs: 1 });
  await flush();
  assert.deepEqual(pending.result?.intent, { pose: "stand", priority: 1 });
  assert.equal(strikes(diagnostics), 0);
});

test("after a stall, a genuinely stuck handler still strikes on the re-armed window", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  const post = callPost(frame);
  fake.stall(CALL_TIMEOUT_MS * 2);
  fake.advance(0);
  await flush();
  assert.equal(strikes(diagnostics), 0, "the stalled window is not charged");
  fake.advance(CALL_TIMEOUT_MS);
  await flush();
  assert.equal(pending.result?.intent, null);
  assert.equal(pending.result?.fallback, false);
  assert.equal(strikes(diagnostics), 1, "no reply on the re-armed window is a strike");
  assert.equal(host.state().status, "active");
  assert.equal(callPost(frame).seq, post.seq);
});

test("repeated stalls cannot defer the hard stall", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  // Each stall fires one 100 ms responsive slice late, so HARD_STALL_MS/100
  // stalls exhaust the hard watchdog no matter how often the call re-arms.
  for (let i = 0; i < HARD_STALL_MS / 100 - 1; i++) {
    fake.stall(CALL_TIMEOUT_MS * 2);
    fake.advance(0);
    await flush();
    assert.equal(host.state().status, "active", "still inside the hard stall");
  }
  fake.stall(CALL_TIMEOUT_MS * 2);
  fake.advance(0);
  await flush();
  assert.equal(host.state().status, "fallback");
  assert.equal(hostReasonOf(host.state()), "hard-stall");
  assert.equal(diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "hard-stall");
  assert.equal(frame.removed, true);
  assert.equal(pending.result?.fallback, true);
  assert.equal(strikes(diagnostics), 0, "the stalls were never charged as strikes");
});

test("a call-window miss is a strike; the late reply only proves liveness", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  const post = callPost(frame);
  fake.advance(CALL_TIMEOUT_MS);
  await flush();
  assert.equal(pending.result?.intent, null);
  assert.equal(pending.result?.fallback, false);
  assert.equal(strikes(diagnostics), 1);
  assert.equal(diagnostics.findLast(d => d.kind === "strike")?.hostReason, "call-timeout");
  const next = track(host.onEvent(EVENT, CTX));
  assert.equal(callPost(frame).seq, post.seq, "the next call waits behind the late one");
  fake.advance(100);
  fake.send(frame.window, { type: "result", generationId: post.generationId, seq: post.seq, intent: { pose: "stand" }, durationMs: 120 });
  assert.equal(strikes(diagnostics), 1, "the late reply is not counted twice");
  reply(fake, frame, { intent: { pose: "wave" } });
  await flush();
  assert.deepEqual(next.result?.intent, { pose: "wave", priority: 1 });
  assert.equal(host.state().status, "active");
});

test("strike limit terminates the generation; a clean reply resets the count", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  // Boundary: exactly SELF_BUDGET_MS is within budget and never strikes.
  const boundary = track(host.onEvent(EVENT, CTX));
  reply(fake, frame, { intent: { pose: "stand" }, durationMs: SELF_BUDGET_MS });
  await flush();
  assert.deepEqual(boundary.result?.intent, { pose: "stand", priority: 1 });
  assert.equal(strikes(diagnostics), 0, "at-budget replies are clean");
  for (let i = 0; i < STRIKE_LIMIT - 1; i++) {
    const pending = track(host.onEvent(EVENT, CTX));
    reply(fake, frame, { intent: { pose: "stand" }, durationMs: SELF_BUDGET_MS + 1 });
    await flush();
    assert.deepEqual(pending.result?.intent, { pose: "stand", priority: 1 }, "an over-budget intent is still delivered");
  }
  void host.onEvent(EVENT, CTX);
  reply(fake, frame, { durationMs: 1 });
  assert.equal(diagnostics.at(-1)?.kind, "strike");
  for (let i = 0; i < STRIKE_LIMIT - 1; i++) {
    void host.onEvent(EVENT, CTX);
    reply(fake, frame, { durationMs: SELF_BUDGET_MS + 1 });
  }
  assert.equal(host.state().status, "active", "the clean reply reset the count");
  void host.onEvent(EVENT, CTX);
  fake.send(frame.window, { type: "result", generationId: callPost(frame).generationId, seq: callPost(frame).seq, intent: null, error: "boom", durationMs: 1 });
  const state = host.state();
  assert.equal(state.status, "fallback");
  assert.match(state.status === "fallback" ? state.reason : "", new RegExp(STRIKE_LIMIT + " consecutive strikes"));
  assert.equal(hostReasonOf(state), "handler-throw");
  assert.equal(diagnostics.findLast(d => d.kind === "strike")?.hostReason, "handler-throw");
  assert.equal(diagnostics.at(-1)?.hostReason, "handler-throw");
  assert.equal(frame.removed, true);
  assert.equal(lastPost(frame).type, "dispose");
  assert.equal(diagnostics.at(-1)?.kind, "fallback");
  const after = await host.onEvent(EVENT, CTX);
  assert.deepEqual(after, { intent: null, durationMs: 0, warnings: [], fallback: true });
});

test("a hard stall terminates at once", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  const queued = track(host.onEvent(EVENT, CTX));
  fake.advance(HARD_STALL_MS - 1);
  await flush();
  assert.equal(pending.result?.fallback, false, "the call-window miss answered the caller first");
  assert.equal(host.state().status, "active");
  fake.advance(1);
  await flush();
  assert.equal(host.state().status, "fallback");
  assert.equal(hostReasonOf(host.state()), "hard-stall");
  assert.equal(diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "hard-stall");
  assert.equal(frame.removed, true);
  assert.equal(queued.result?.fallback, true);
});

const reasonOf = (s: { status: string; reason?: string }) => s.status === "fallback" ? s.reason ?? "" : "";

test("the init window starts at the Worker's booted report, not at frame creation", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  const diagnostics: SandboxDiagnostic[] = [];
  host.onDiagnostic(d => diagnostics.push(d));
  const loaded = host.load(LOAD);
  const frame = fake.frames[0]!;
  // A slow host: each startup leg takes half the init window (750 ms), so
  // the pair exceeds the old 200 ms window but stays inside the 2000 ms
  // startup budget that bounds the pre-booted clocks.
  fake.advance(Math.floor(INIT_TIMEOUT_MS / 2));
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const { generationId } = lastPost(frame);
  fake.advance(Math.floor(INIT_TIMEOUT_MS / 2));
  assert.equal(host.state().status, "loading", "startup is not charged to the script");
  // A booted report from another generation does not open the window.
  fake.send(frame.window, { type: "booted", generationId: generationId + 1 });
  fake.send(frame.window, { type: "booted", generationId });
  fake.advance(INIT_TIMEOUT_MS - 1);
  assert.equal(host.state().status, "loading");
  // A second booted does not restart the window.
  fake.send(frame.window, { type: "booted", generationId });
  fake.advance(1);
  await flush();
  const state = await loaded;
  assert.equal(state.status, "fallback");
  assert.match(reasonOf(state), new RegExp("did not initialize within " + INIT_TIMEOUT_MS + " ms"));
  assert.equal(state.status === "fallback" ? state.recoverable : undefined, true, "init timeout is transient");
  assert.equal(hostReasonOf(state), "init-timeout");
  assert.equal(diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "init-timeout");
  assert.equal(diagnostics.findLast(d => d.kind === "fallback")?.recoverable, true);
});

test("a booted script that answers inside the init window goes active even after a slow startup", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  const loaded = host.load(LOAD);
  const frame = fake.frames[0]!;
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS / 2);
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const { generationId } = lastPost(frame);
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS / 2 - 1);
  fake.send(frame.window, { type: "booted", generationId });
  fake.advance(INIT_TIMEOUT_MS - 1);
  fake.send(frame.window, { type: "ready", generationId, ok: true, durationMs: 150 });
  assert.equal((await loaded).status, "active");
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS * 2);
  assert.equal(host.state().status, "active", "no startup timer survives the boot");
});

test("the bridge-startup deadline falls back when the bridge or the Worker never starts", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  const noBridge = host.load(LOAD);
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS - 1);
  assert.equal(host.state().status, "loading");
  fake.advance(1);
  const noBridgeState = await noBridge;
  assert.match(reasonOf(noBridgeState), /bridge did not load within 2000 ms/);
  assert.equal(hostReasonOf(noBridgeState), "bridge-timeout", "startup timeout before init was posted");
  assert.equal(fake.frames[0]!.removed, true);

  // The hello arrived and init was posted, but the Worker never booted.
  const noWorker = host.load({ ...LOAD, etag: "rev-2" });
  const frame = fake.frames[1]!;
  fake.advance(100);
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS - 101);
  assert.equal(host.state().status, "loading", "the startup clock runs from frame creation");
  fake.advance(1);
  const noWorkerState = await noWorker;
  assert.match(reasonOf(noWorkerState), /Worker did not start within 2000 ms/);
  assert.equal(hostReasonOf(noWorkerState), "worker-start-timeout", "startup timeout after init was posted");
});

test("the bridge-startup clock does not charge a main-thread stall", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  const stalled = host.load(LOAD);
  // The page parses a model for 5 s; the overdue slice counts 100 ms only.
  fake.stall(BRIDGE_STARTUP_TIMEOUT_MS * 2.5);
  fake.advance(0);
  assert.equal(host.state().status, "loading", "a stall is not startup time");
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS - 101);
  assert.equal(host.state().status, "loading");
  // Responsive time still runs out: a bridge that never loads falls back.
  fake.advance(1);
  assert.match(reasonOf(await stalled), /bridge did not load within 2000 ms/);

  // After a stall, a bridge that does load goes active as usual.
  const late = host.load({ ...LOAD, etag: "rev-2" });
  const frame = fake.frames[1]!;
  fake.stall(BRIDGE_STARTUP_TIMEOUT_MS * 2);
  fake.advance(0);
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const { generationId } = lastPost(frame);
  fake.send(frame.window, { type: "booted", generationId });
  fake.send(frame.window, { type: "ready", generationId, ok: true, durationMs: 3 });
  assert.equal((await late).status, "active");
});

test("init failure falls back; the bridge stand-in falls back at once", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });

  const second = host.load({ ...LOAD, etag: "rev-2" });
  const frame = fake.frames[0]!;
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  fake.send(frame.window, { type: "booted", generationId: lastPost(frame).generationId });
  fake.send(frame.window, { type: "ready", generationId: lastPost(frame).generationId, ok: false, error: "SyntaxError: x", durationMs: 2 });
  const failed = await second;
  assert.match(reasonOf(failed), /failed to load: SyntaxError/);

  const third = host.load({ ...LOAD, etag: "rev-3" });
  fake.send(fake.frames[1]!.window, { type: "ready", generationId: 0, ok: false, durationMs: 0 });
  assert.match(reasonOf(await third), /bridge is unavailable/);
});

test("a protocol violation falls back at once; an unknown asset is only a warning", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const asset = track(host.onEvent(EVENT, CTX));
  reply(fake, frame, { intent: { pose: "stand", clip: "missing_clip", expression: "happy" } });
  await flush();
  assert.deepEqual(asset.result?.intent, { pose: "stand", expression: "happy", priority: 1 });
  assert.match(asset.result?.warnings[0] ?? "", /not in the pack catalog/);
  assert.equal(diagnostics.at(-1)?.kind, "warning");
  assert.equal(host.state().status, "active");

  const violation = track(host.onEvent(EVENT, CTX));
  reply(fake, frame, { intent: { pose: 7 } });
  await flush();
  assert.equal(violation.result?.fallback, true);
  assert.equal(host.state().status, "fallback");
  assert.equal(hostReasonOf(host.state()), "invalid-intent");
  assert.equal(frame.removed, true);

  const second = await activeHost(fakeEnv());
  void second.host.onEvent(EVENT, CTX);
  reply(second.fake, second.frame, { protocolError: "the returned intent is not structured-cloneable" });
  assert.equal(second.host.state().status, "fallback");
  assert.equal(hostReasonOf(second.host.state()), "protocol-error");
});

test("fallback persists per etag and resets on a new etag or retry", async () => {
  const { fake, host, frame } = await activeHost();
  void host.onEvent(EVENT, CTX);
  reply(fake, frame, { intent: [] });
  assert.equal(host.state().status, "fallback");
  const frames = fake.frames.length;

  const again = await host.load(LOAD);
  assert.equal(again.status, "fallback");
  assert.equal(fake.frames.length, frames, "the failed revision does not start a Worker");

  void host.load({ ...LOAD, etag: "rev-2" });
  assert.equal(fake.frames.length, frames + 1);
  assert.equal(host.state().status, "loading");
  const fresh = fake.frames.at(-1)!;
  fake.send(fresh.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const oldGeneration = lastPost(frame).generationId;
  assert.ok(lastPost(fresh).generationId > oldGeneration, "generations are monotonic");
  fake.send(fresh.window, { type: "ready", generationId: lastPost(fresh).generationId, ok: true, durationMs: 0 });
  assert.equal(host.state().status, "active");

  void host.onEvent(EVENT, CTX);
  reply(fake, fresh, { intent: "nope" });
  assert.equal(host.state().status, "fallback");
  const retried = host.retry();
  const retryFrame = fake.frames.at(-1)!;
  assert.notEqual(retryFrame, fresh);
  fake.send(retryFrame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  fake.send(retryFrame.window, { type: "ready", generationId: lastPost(retryFrame).generationId, ok: true, durationMs: 0 });
  assert.equal((await retried).status, "active");
});

test("retry honors the script size cap: an oversized script never starts a Worker", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  const big = { ...LOAD, scriptText: "//" + "x".repeat(SCRIPT_MAX_BYTES) };
  assert.equal((await host.load(big)).status, "fallback");
  const frames = fake.frames.length;
  const state = await host.retry();
  assert.equal(state.status, "fallback");
  assert.match(state.status === "fallback" ? state.reason : "", /exceeds/);
  assert.equal(fake.frames.length, frames, "retry starts no new frame for an oversized script");
  assert.equal((await host.retry()).status, "fallback");
});

test("the ticker runs every 250 ms and pauses while the document is hidden", async () => {
  const { fake, host, frame } = await activeHost();
  const intents: unknown[] = [];
  const stop = host.startTicker(() => CTX, intent => intents.push(intent));
  const before = frame.posts.length;
  fake.advance(TICK_INTERVAL_MS - 1);
  assert.equal(frame.posts.length, before);
  fake.advance(1);
  const first = callPost(frame);
  assert.equal(first.type, "tick");
  assert.equal(first["dtMs"], TICK_INTERVAL_MS);
  reply(fake, frame, { intent: { pose: "stand" } });
  await flush();
  assert.deepEqual(intents, [{ pose: "stand", priority: 1 }]);

  fake.setHidden(true);
  const hiddenAt = frame.posts.length;
  fake.advance(10 * TICK_INTERVAL_MS);
  assert.equal(frame.posts.length, hiddenAt, "no tick while hidden");
  fake.setHidden(false);
  fake.advance(TICK_INTERVAL_MS);
  const resumed = callPost(frame);
  assert.equal(resumed.type, "tick");
  assert.equal(resumed["dtMs"], TICK_INTERVAL_MS, "hidden time is not part of dt");
  reply(fake, frame);
  await flush();
  stop();
  const stoppedAt = frame.posts.length;
  fake.advance(10 * TICK_INTERVAL_MS);
  assert.equal(frame.posts.length, stoppedAt);
});

test("a queued tick is coalesced and dispose resolves everything", async () => {
  const { fake, host, frame } = await activeHost();
  const busy = track(host.onEvent(EVENT, CTX));
  const tick1 = track(host.tick(250, CTX));
  const tick2 = track(host.tick(250, CTX));
  await flush();
  assert.deepEqual(tick1.result?.warnings, ["tick coalesced with a newer tick"]);
  host.dispose();
  await flush();
  assert.equal(busy.result?.fallback, true);
  assert.equal(tick2.result?.fallback, true);
  assert.equal(host.state().status, "idle");
  assert.equal(frame.removed, true);
  assert.equal((await host.onEvent(EVENT, CTX)).fallback, true);
  void fake;
});

test("an idle host answers with no opinion", async () => {
  const host: SandboxHost = createSandboxHost({ env: fakeEnv().env });
  assert.deepEqual(host.state(), { status: "idle" });
  assert.equal((await host.tick(250, CTX)).fallback, true);
  assert.equal(await host.probe(), null);
});

test("load and tick sanitize ctx.input and strip hostile keys before postMessage", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  const loaded = host.load({
    ...LOAD,
    ctx: {
      input: {
        voice: { active: true, stage: "refining", source: "desktop", surface: "whiteboard", transcript: "SECRET" },
        typing: { active: "yes", lastTypedMs: -5, source: "bogus", surface: "bogus", draft: "SECRET" },
        extra: "SECRET",
      },
    },
  });
  const frame = fake.frames[0]!;
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const init = lastPost(frame);
  assert.equal(init.type, "init");
  if (init.type !== "init") return;
  assert.deepEqual(init.initialCtx.input, {
    voice: { active: true, stage: "refining", source: "desktop", surface: "whiteboard" },
    typing: { active: false, lastTypedMs: 0, source: "none", surface: "none" },
  });
  assert.equal(JSON.stringify(init).includes("SECRET"), false);
  fake.send(frame.window, { type: "booted", generationId: init.generationId });
  fake.send(frame.window, { type: "ready", generationId: init.generationId, ok: true, durationMs: 1 });
  assert.equal((await loaded).status, "active");

  const stop = host.startTicker(() => ({
    ...CTX,
    input: {
      voice: { active: false, stage: "bad", source: "bad", surface: "bad", text: "SECRET" },
      typing: { active: true, lastTypedMs: 1e20, source: "browser", surface: "main-composer", draft: "SECRET" },
    },
  }), () => {});
  fake.advance(TICK_INTERVAL_MS);
  const tickPost = callPost(frame);
  assert.equal(tickPost.type, "tick");
  assert.deepEqual((tickPost["ctx"] as { input?: unknown }).input, {
    voice: { active: false, stage: "idle", source: "none", surface: "none" },
    typing: { active: true, lastTypedMs: TIMESTAMP_MAX, source: "browser", surface: "main-composer" },
  });
  assert.equal(JSON.stringify(tickPost).includes("SECRET"), false);
  reply(fake, frame);
  await flush();
  stop();
  host.dispose();
});

test("onEvent sanitizer flow for user:voice_activity and user:typing_activity strips secrets and rejects bad inputs", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const epochMs = new Date(2026, 11, 6, 16, 30).getTime();

  const voicePending = track(host.onEvent(
    {
      kind: "user:voice_activity",
      atMs: 100,
      transcript: "SECRET_TOP",
      payload: {
        active: true, stage: "recording", source: "browser", surface: "main-composer",
        transcript: "SECRET_BODY", audio: [1, 2],
      },
    },
    {
      ...CTX,
      input: {
        voice: { active: true, stage: "recording", source: "browser", surface: "main-composer", text: "SECRET_CTX" },
        typing: { active: false, lastTypedMs: epochMs, source: "none", surface: "none", draft: "SECRET_DRAFT" },
      },
    },
  ));
  const voicePost = callPost(frame);
  assert.deepEqual(voicePost["event"], {
    kind: "user:voice_activity",
    atMs: 100,
    payload: { active: true, stage: "recording", source: "browser", surface: "main-composer" },
  });
  assert.deepEqual((voicePost["ctx"] as { input?: unknown }).input, {
    voice: { active: true, stage: "recording", source: "browser", surface: "main-composer" },
    typing: { active: false, lastTypedMs: epochMs, source: "none", surface: "none" },
  });
  assert.equal(JSON.stringify(voicePost).includes("SECRET"), false);
  reply(fake, frame, { intent: { pose: "stand", expression: "happy" } });
  await flush();
  assert.deepEqual(voicePending.result, {
    intent: { pose: "stand", expression: "happy", priority: 1 },
    durationMs: 1,
    warnings: [],
    fallback: false,
  });

  const typingPending = track(host.onEvent(
    {
      kind: "user:typing_activity",
      atMs: 200,
      payload: { active: true, lastTypedMs: -42, source: "desktop", surface: "companion-messenger", text: "SECRET" },
    },
    CTX,
  ));
  const typingPost = callPost(frame);
  assert.deepEqual(typingPost["event"], {
    kind: "user:typing_activity",
    atMs: 200,
    payload: { active: true, lastTypedMs: 0, source: "desktop", surface: "companion-messenger" },
  });
  assert.equal("input" in (typingPost["ctx"] as Record<string, unknown>), false);
  assert.equal(JSON.stringify(typingPost).includes("SECRET"), false);
  reply(fake, frame);
  await flush();
  assert.equal(typingPending.result?.fallback, false);

  const postsBeforeReject = frame.posts.length;
  for (const invalid of [
    { kind: "user:voice_activity", atMs: 210, payload: { stage: "bogus" } },
    { kind: "user:voice_activity", atMs: 211, payload: { active: "yes" } },
    { kind: "user:typing_activity", atMs: 212, payload: { lastTypedMs: Infinity } },
    { kind: "user:typing_activity", atMs: 213, payload: { surface: "terminal" } },
  ]) {
    const rejected = await host.onEvent(invalid, CTX);
    assert.deepEqual(rejected, {
      intent: null, durationMs: 0, warnings: ["the event was rejected by the allowlist"], fallback: false,
    });
  }
  assert.equal(frame.posts.length, postsBeforeReject, "rejected events never cross postMessage");
  assert.equal(strikes(diagnostics), 0, "allowlist rejections do not charge strikes");

  host.dispose();
  const idleRejected = await host.onEvent({ kind: "user:voice_activity", atMs: 220, payload: { stage: "bad" } }, CTX);
  assert.deepEqual(idleRejected, {
    intent: null, durationMs: 0, warnings: ["the event was rejected by the allowlist"], fallback: true,
  });
});

test("load, tick, and onEvent sanitize ctx.brain and brain:phase while leaving ctx.lead untouched", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  const diagnostics: SandboxDiagnostic[] = [];
  host.onDiagnostic(d => diagnostics.push(d));
  const loaded = host.load({
    ...LOAD,
    ctx: {
      lead: { phase: "thinking", runningSubagents: 4 },
      brain: { phase: "bg_job", runningSubagents: -1, runningExecJobs: 1e9, secret: "SECRET" },
    },
  });
  const frame = fake.frames[0]!;
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const init = lastPost(frame);
  assert.equal(init.type, "init");
  if (init.type !== "init") return;
  assert.deepEqual(init.initialCtx.brain, { phase: "bg_job", runningSubagents: 0, runningExecJobs: 9999 });
  assert.equal(init.initialCtx.lead.phase, "thinking");
  assert.equal(init.initialCtx.lead.runningSubagents, 4);
  assert.equal(JSON.stringify(init).includes("SECRET"), false);
  fake.send(frame.window, { type: "booted", generationId: init.generationId });
  fake.send(frame.window, { type: "ready", generationId: init.generationId, ok: true, durationMs: 1 });
  assert.equal((await loaded).status, "active");

  const eventPending = track(host.onEvent(
    {
      kind: "brain:phase",
      atMs: 500,
      payload: { prev: "idle", next: "waiting_subagent", runningSubagents: 2.8, runningExecJobs: -5, title: "SECRET" },
    },
    {
      lead: { phase: "idle", runningSubagents: 0 },
      brain: { phase: "waiting_subagent", runningSubagents: 2.8, runningExecJobs: -5, replyId: "SECRET" },
    },
  ));
  const eventPost = callPost(frame);
  assert.deepEqual(eventPost["event"], {
    kind: "brain:phase",
    atMs: 500,
    payload: { prev: "idle", next: "waiting_subagent", runningSubagents: 2, runningExecJobs: 0 },
  });
  assert.deepEqual((eventPost["ctx"] as { brain?: unknown }).brain, {
    phase: "waiting_subagent", runningSubagents: 2, runningExecJobs: 0,
  });
  assert.equal((eventPost["ctx"] as { lead: { phase: string } }).lead.phase, "idle");
  assert.equal(JSON.stringify(eventPost).includes("SECRET"), false);
  reply(fake, frame, { intent: { pose: "stand", expression: "happy" } });
  await flush();
  assert.equal(eventPending.result?.fallback, false);

  const postsBeforeReject = frame.posts.length;
  for (const invalid of [
    { kind: "brain:phase", atMs: 510, payload: { prev: "thinking", next: "working" } },
    { kind: "brain:phase", atMs: 511, payload: { prev: "idle", next: "unknown" } },
    { kind: "brain:phase", atMs: 512, payload: { prev: "idle", next: "working", runningExecJobs: Infinity } },
  ]) {
    const rejected = await host.onEvent(invalid, CTX);
    assert.deepEqual(rejected, {
      intent: null, durationMs: 0, warnings: ["the event was rejected by the allowlist"], fallback: false,
    });
  }
  assert.equal(frame.posts.length, postsBeforeReject);
  assert.equal(strikes(diagnostics), 0);
  host.dispose();
});

test("queued voice/typing events keep call-time sanitized snapshots and handle fake-timer misses/stalls", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  const diagnostics: SandboxDiagnostic[] = [];
  host.onDiagnostic(d => diagnostics.push(d));
  const loaded = host.load(LOAD);
  const frame = fake.frames[0]!;

  const mutableRaw: { input: { voice: { active: boolean; stage: string; source: string; surface: string; secret?: string } } } = {
    input: { voice: { active: true, stage: "recording", source: "browser", surface: "main-composer", secret: "SECRET_MUT" } },
  };
  const queuedVoice = track(host.onEvent(
    { kind: "user:voice_activity", atMs: 10, payload: { active: true, stage: "recording", source: "browser", surface: "main-composer" } },
    mutableRaw,
  ));
  mutableRaw.input.voice.stage = "idle";
  const queuedTyping = track(host.onEvent(
    { kind: "user:typing_activity", atMs: 20, payload: { active: true, lastTypedMs: 1200, source: "browser", surface: "whiteboard" } },
    { ...CTX, input: { typing: { active: true, lastTypedMs: 1200, source: "browser", surface: "whiteboard" } } },
  ));

  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const init = lastPost(frame);
  fake.send(frame.window, { type: "booted", generationId: init.generationId });
  fake.send(frame.window, { type: "ready", generationId: init.generationId, ok: true, durationMs: 1 });
  assert.equal((await loaded).status, "active");

  const first = callPost(frame);
  assert.equal((first["event"] as { kind: string }).kind, "user:voice_activity");
  assert.equal((first["ctx"] as { input: { voice: { stage: string } } }).input.voice.stage, "recording");
  assert.equal(JSON.stringify(first).includes("SECRET_MUT"), false);

  // Miss CALL_TIMEOUT_MS on voice_activity, then resolve late before HARD_STALL_MS.
  fake.advance(CALL_TIMEOUT_MS);
  await flush();
  assert.equal(queuedVoice.result?.fallback, false);
  assert.equal(queuedVoice.result?.intent, null);
  assert.equal(strikes(diagnostics), 1);

  fake.advance(10);
  fake.send(frame.window, { type: "result", generationId: first.generationId, seq: first.seq, intent: null, durationMs: SELF_BUDGET_MS + 10 });
  await flush();

  // Second queued event drains in order; a third waits behind it and receives fallback: true on HARD_STALL_MS.
  const second = callPost(frame);
  assert.equal((second["event"] as { kind: string }).kind, "user:typing_activity");
  assert.equal((second["ctx"] as { input: { typing: { surface: string } } }).input.typing.surface, "whiteboard");
  const third = track(host.onEvent(
    { kind: "user:voice_activity", atMs: 30, payload: { active: false, stage: "idle", source: "browser", surface: "whiteboard" } },
    CTX,
  ));
  fake.advance(HARD_STALL_MS);
  await flush();
  assert.equal(queuedTyping.result?.fallback, false);
  assert.equal(third.result?.fallback, true);
  assert.equal(host.state().status, "fallback");
  assert.equal(frame.removed, true);
});

test("hard watchdog counts responsive time and survives a single long main-thread stall", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  // One 1000 ms main-thread stall consumes only one 100 ms responsive slice.
  fake.stall(HARD_STALL_MS * 4);
  fake.advance(0);
  await flush();
  assert.equal(host.state().status, "active");
  assert.equal(strikes(diagnostics), 0);

  // Reply arrives after the main-thread stall: caller was answered at the first re-check, generation stays active.
  reply(fake, frame, { intent: { pose: "stand" } });
  await flush();
  assert.deepEqual(pending.result?.intent, { pose: "stand", priority: 1 });
  assert.equal(host.state().status, "active");

  // Without a reply, the remaining responsive time still expires recoverable.
  const hung = track(host.onEvent(EVENT, CTX));
  fake.stall(HARD_STALL_MS * 4);
  fake.advance(0);
  assert.equal(host.state().status, "active");
  fake.advance(HARD_STALL_MS - 101);
  assert.equal(host.state().status, "active");
  fake.advance(1);
  await flush();
  assert.equal(hung.result?.fallback, false);
  const state = host.state();
  assert.equal(state.status, "fallback");
  assert.equal(state.status === "fallback" ? state.recoverable : undefined, true);
  assert.equal(hostReasonOf(state), "hard-stall");
  const fbDiag = diagnostics.findLast(d => d.kind === "fallback");
  assert.equal(fbDiag?.recoverable, true);
  assert.equal(fbDiag?.hostReason, "hard-stall");
});

test("visibility changes invalidate responsive watchdogs and pause while hidden", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  // Spend nearly all of the hard watchdog, then hide the document.
  fake.advance(HARD_STALL_MS - 50);
  assert.equal(host.state().status, "active");
  fake.setHidden(true);
  fake.advance(HARD_STALL_MS * 20);
  await flush();
  assert.equal(host.state().status, "active", "hidden time never triggers hard fallback or strikes");
  assert.equal(pending.result?.fallback, false);

  // Returning visible invalidates the pre-hide responsive time and grants a fresh hard window.
  fake.setHidden(false);
  const next = track(host.onEvent(EVENT, CTX));
  fake.advance(HARD_STALL_MS - 1);
  assert.equal(host.state().status, "active");
  fake.advance(1);
  await flush();
  assert.equal(host.state().status, "fallback");
  assert.equal(next.result?.fallback, true);
  assert.equal(diagnostics.findLast(d => d.kind === "fallback")?.recoverable, true);
  assert.equal(diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "hard-stall");

  // Visibility flicker (hidden -> visible synchronously) also invalidates in-flight call/init/startup watchdogs.
  const f2 = await activeHost();
  const flickerCall = track(f2.host.onEvent(EVENT, CTX));
  f2.fake.advance(CALL_TIMEOUT_MS - 10);
  f2.fake.setHidden(true);
  f2.fake.setHidden(false);
  f2.fake.advance(CALL_TIMEOUT_MS - 10);
  assert.equal(strikes(f2.diagnostics), 0, "flicker invalidated the call window");
  reply(f2.fake, f2.frame, { intent: { pose: "wave" } });
  await flush();
  assert.deepEqual(flickerCall.result?.intent, { pose: "wave", priority: 1 });
  const flickerHard = track(f2.host.onEvent(EVENT, CTX));
  f2.fake.advance(HARD_STALL_MS - 50);
  f2.fake.setHidden(true);
  f2.fake.setHidden(false);
  f2.fake.advance(HARD_STALL_MS - 1);
  assert.equal(f2.host.state().status, "active", "flicker invalidated the hard watchdog");
  f2.fake.advance(1);
  await flush();
  assert.equal(f2.host.state().status, "fallback");
  assert.equal(flickerHard.result?.fallback, false);
  f2.host.dispose();

  // Startup and init watchdogs also pause while hidden and survive a single main-thread stall.
  const f3 = fakeEnv();
  const h3 = createSandboxHost({ env: f3.env });
  const loading = h3.load(LOAD);
  const frame3 = f3.frames[0]!;
  f3.advance(BRIDGE_STARTUP_TIMEOUT_MS - 100);
  f3.setHidden(true);
  f3.advance(BRIDGE_STARTUP_TIMEOUT_MS * 5);
  assert.equal(h3.state().status, "loading");
  f3.setHidden(false);
  f3.send(frame3.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const init = lastPost(frame3);
  f3.send(frame3.window, { type: "booted", generationId: init.generationId });
  f3.stall(INIT_TIMEOUT_MS);
  f3.advance(0);
  assert.equal(h3.state().status, "loading", "init window ignores a single main-thread stall");
  f3.advance(INIT_TIMEOUT_MS - 101);
  assert.equal(h3.state().status, "loading");
  f3.advance(1);
  const loaded = await loading;
  assert.equal(loaded.status, "fallback");
  assert.equal(loaded.status === "fallback" ? loaded.recoverable : undefined, true, "init timeout is transient");
  assert.equal(hostReasonOf(loaded), "init-timeout");
  h3.dispose();
  void frame;
});

test("recoverable classification separates transient timeouts from script and protocol failures", async () => {
  // Startup timeout -> recoverable: true (and remembered fallback keeps recoverable).
  const f1 = fakeEnv();
  const h1 = createSandboxHost({ env: f1.env });
  const p1 = h1.load(LOAD);
  f1.advance(BRIDGE_STARTUP_TIMEOUT_MS);
  const s1 = await p1;
  assert.equal(s1.status, "fallback");
  assert.equal(s1.status === "fallback" ? s1.recoverable : undefined, true);
  assert.equal(hostReasonOf(s1), "bridge-timeout");
  const remembered = await h1.load(LOAD);
  assert.equal(remembered.status === "fallback" ? remembered.recoverable : undefined, true);
  assert.equal(hostReasonOf(remembered), "bridge-timeout", "remembered fallback keeps its closed code");
  // A new generation clears the previous fallback code.
  void h1.load({ ...LOAD, etag: "rev-2" });
  assert.equal("hostReason" in h1.state(), false, "loading a fresh generation clears hostReason");
  h1.dispose();

  // Bridge unavailable -> recoverable: false.
  const f2 = fakeEnv();
  const h2 = createSandboxHost({ env: f2.env });
  const p2 = h2.load(LOAD);
  f2.send(f2.frames[0]!.window, { type: "ready", generationId: 0, ok: false, durationMs: 0 });
  const s2 = await p2;
  assert.equal(s2.status === "fallback" ? s2.recoverable : undefined, false);
  assert.equal(hostReasonOf(s2), "bridge-hello-failed");
  h2.dispose();

  // Script init failure -> recoverable: false.
  const f3 = fakeEnv();
  const h3 = createSandboxHost({ env: f3.env });
  const p3 = h3.load(LOAD);
  const frame3 = f3.frames[0]!;
  f3.send(frame3.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const init3 = lastPost(frame3);
  f3.send(frame3.window, { type: "booted", generationId: init3.generationId });
  f3.send(frame3.window, { type: "ready", generationId: init3.generationId, ok: false, error: "SyntaxError", durationMs: 1 });
  const s3 = await p3;
  assert.equal(s3.status === "fallback" ? s3.recoverable : undefined, false);
  assert.equal(hostReasonOf(s3), "worker-ready-failed");
  h3.dispose();

  // Oversized script -> recoverable: false.
  const f4 = fakeEnv();
  const h4 = createSandboxHost({ env: f4.env });
  const s4 = await h4.load({ ...LOAD, scriptText: "//" + "x".repeat(SCRIPT_MAX_BYTES) });
  assert.equal(s4.status === "fallback" ? s4.recoverable : undefined, false);
  assert.equal(hostReasonOf(s4), "script-oversize");
  h4.dispose();

  // Strike-limit consecutive strikes -> recoverable: true (timing pressure, (6546)).
  const a5 = await activeHost();
  for (let i = 0; i < STRIKE_LIMIT; i++) {
    void a5.host.onEvent(EVENT, CTX);
    reply(a5.fake, a5.frame, { durationMs: SELF_BUDGET_MS + 1 });
  }
  const s5 = a5.host.state();
  assert.equal(s5.status === "fallback" ? s5.recoverable : undefined, true);
  assert.equal(hostReasonOf(s5), "self-budget");
  assert.equal(a5.diagnostics.findLast(d => d.kind === "strike")?.hostReason, "self-budget");
  assert.equal(a5.diagnostics.findLast(d => d.kind === "fallback")?.recoverable, true);
  assert.equal(a5.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "self-budget");
  a5.host.dispose();

  // Protocol violation -> recoverable: false.
  const a6 = await activeHost();
  void a6.host.onEvent(EVENT, CTX);
  reply(a6.fake, a6.frame, { intent: { pose: 7 } });
  const s6 = a6.host.state();
  assert.equal(s6.status === "fallback" ? s6.recoverable : undefined, false);
  assert.equal(hostReasonOf(s6), "invalid-intent");
  assert.equal(a6.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "invalid-intent");
  a6.host.dispose();

  // Reply without a duration -> protocol-no-duration, permanent.
  const a7 = await activeHost();
  void a7.host.onEvent(EVENT, CTX);
  const noDurationPost = callPost(a7.frame);
  a7.fake.send(a7.frame.window, { type: "result", generationId: noDurationPost.generationId, seq: noDurationPost.seq, intent: null });
  const s7 = a7.host.state();
  assert.equal(s7.status === "fallback" ? s7.recoverable : undefined, false);
  assert.equal(hostReasonOf(s7), "protocol-no-duration");
  assert.equal(a7.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "protocol-no-duration");
  a7.host.dispose();

  // Protocol/clone error -> protocol-error, permanent.
  const a8 = await activeHost();
  void a8.host.onEvent(EVENT, CTX);
  reply(a8.fake, a8.frame, { protocolError: "uncloneable" });
  const s8 = a8.host.state();
  assert.equal(s8.status === "fallback" ? s8.recoverable : undefined, false);
  assert.equal(hostReasonOf(s8), "protocol-error");
  assert.equal(a8.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "protocol-error");
  a8.host.dispose();

  // Call-window misses accumulate call-timeout strikes (late replies prove
  // liveness without resetting) and latch at the strike limit, transient.
  const a9 = await activeHost();
  for (let i = 0; i < STRIKE_LIMIT - 1; i++) {
    void a9.host.onEvent(EVENT, CTX);
    a9.fake.advance(CALL_TIMEOUT_MS);
    await flush();
    reply(a9.fake, a9.frame, { durationMs: 1 });
    await flush();
    assert.equal(a9.host.state().status, "active", "late replies do not reset call strikes");
  }
  void a9.host.onEvent(EVENT, CTX);
  a9.fake.advance(CALL_TIMEOUT_MS);
  await flush();
  const s9 = a9.host.state();
  assert.equal(s9.status === "fallback" ? s9.recoverable : undefined, true);
  assert.equal(hostReasonOf(s9), "call-timeout");
  assert.deepEqual(a9.diagnostics.filter(d => d.kind === "strike").map(d => d.hostReason),
    Array.from({ length: STRIKE_LIMIT }, () => "call-timeout"));
  assert.equal(a9.diagnostics.findLast(d => d.kind === "fallback")?.hostReason, "call-timeout");
  a9.host.dispose();
});

test("startupBudgetMs is bounded to 2000..5000 and the startup/boot hooks fire once", async () => {
  // Over-ceiling request clamps to 5000; onStartupTimeout fires exactly once.
  const fake = fakeEnv();
  let timeouts = 0;
  const host = createSandboxHost({ env: fake.env, startupBudgetMs: 99999, onStartupTimeout: () => { timeouts++; } });
  const loaded = host.load(LOAD);
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS);
  assert.equal(host.state().status, "loading", "the clamped budget runs past the 2000 ms base");
  fake.advance(3000 - 1);
  assert.equal(host.state().status, "loading");
  fake.advance(1);
  const state = await loaded;
  assert.match(reasonOf(state), /bridge did not load within 5000 ms/);
  assert.equal(hostReasonOf(state), "bridge-timeout");
  assert.equal(timeouts, 1);
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS);
  assert.equal(timeouts, 1, "the startup timeout does not refire");
  host.dispose();

  // Under-floor and non-finite requests clamp to the 2000 ms base.
  for (const budget of [1, Number.NaN]) {
    const f = fakeEnv();
    const h = createSandboxHost({ env: f.env, startupBudgetMs: budget });
    const p = h.load(LOAD);
    f.advance(BRIDGE_STARTUP_TIMEOUT_MS - 1);
    assert.equal(h.state().status, "loading");
    f.advance(1);
    assert.match(reasonOf(await p), /bridge did not load within 2000 ms/);
    h.dispose();
  }

  // onBooted fires once on the booted transition, never on a duplicate.
  const f2 = fakeEnv();
  let boots = 0;
  const h2 = createSandboxHost({ env: f2.env, startupBudgetMs: 3500, onBooted: () => { boots++; } });
  const p2 = h2.load(LOAD);
  const frame2 = f2.frames[0]!;
  f2.send(frame2.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const { generationId } = lastPost(frame2);
  f2.send(frame2.window, { type: "booted", generationId });
  f2.send(frame2.window, { type: "booted", generationId });
  assert.equal(boots, 1);
  f2.send(frame2.window, { type: "ready", generationId, ok: true, durationMs: 1 });
  assert.equal((await p2).status, "active");
  h2.dispose();
});

test("a slotted responsive bridge is parked on fallback and reused on the next generation", async () => {
  const fake = fakeEnv();
  const slot: SandboxBridgeSlot = {};
  const host = createSandboxHost({ env: fake.env, bridgeSlot: slot });
  const loaded = host.load(LOAD);
  const frame = fake.frames[0]!;
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const first = lastPost(frame);
  assert.equal(first.type, "init");
  fake.send(frame.window, { type: "booted", generationId: first.generationId });
  fake.send(frame.window, { type: "ready", generationId: first.generationId, ok: true, durationMs: 1 });
  assert.equal((await loaded).status, "active");

  // A deterministic protocol violation ends the generation: the old Worker
  // is disposed, but the responsive bridge is parked, not removed.
  void host.onEvent(EVENT, CTX);
  reply(fake, frame, { intent: { pose: 7 } });
  assert.equal(host.state().status, "fallback");
  assert.equal(frame.removed, false);
  assert.equal(slot.frame, frame);
  assert.equal(slot.lastGeneration, first.generationId);
  assert.equal(lastPost(frame).type, "dispose");

  // Retry reuses the parked bridge: no new frame, init posts immediately
  // (the bridge's one-time hello is not awaited again), generation advances.
  const retried = host.retry();
  assert.equal(fake.frames.length, 1);
  assert.equal(slot.frame, undefined, "the host owns the frame again");
  const second = lastPost(frame);
  assert.equal(second.type, "init");
  assert.ok(second.generationId > first.generationId, "generations stay unique on a reused frame");
  fake.send(frame.window, { type: "booted", generationId: second.generationId });
  fake.send(frame.window, { type: "ready", generationId: second.generationId, ok: true, durationMs: 1 });
  assert.equal((await retried).status, "active");

  // Stale-generation traffic on the same window is rejected.
  const pending = track(host.onEvent(EVENT, CTX));
  const { seq } = callPost(frame);
  fake.send(frame.window, { type: "result", generationId: first.generationId, seq, intent: { pose: "stand" }, durationMs: 1 });
  await flush();
  assert.equal(pending.result === undefined, true);
  reply(fake, frame, { intent: { pose: "stand" } });
  await flush();
  assert.deepEqual(pending.result?.intent, { pose: "stand", priority: 1 });
  host.dispose();
});

test("a slotted bridge is recreated on a failed handshake or an unresponsive startup", async () => {
  const fake = fakeEnv();
  const slot: SandboxBridgeSlot = {};
  let timeouts = 0;
  const host = createSandboxHost({ env: fake.env, bridgeSlot: slot, onStartupTimeout: () => { timeouts++; } });

  // Bridge never loads within the budget: removed, nothing parked.
  const noBridge = host.load(LOAD);
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS);
  assert.match(reasonOf(await noBridge), /bridge did not load/);
  assert.equal(fake.frames[0]!.removed, true);
  assert.equal(slot.frame, undefined);
  assert.equal(timeouts, 1);

  // Bridge stand-in reports unavailable: a failed handshake, removed.
  const unavailable = host.load({ ...LOAD, etag: "rev-2" });
  assert.equal(fake.frames.length, 2, "a fresh frame replaces the timed-out one");
  fake.send(fake.frames[1]!.window, { type: "ready", generationId: 0, ok: false, durationMs: 0 });
  assert.match(reasonOf(await unavailable), /bridge is unavailable/);
  assert.equal(fake.frames[1]!.removed, true);
  assert.equal(slot.frame, undefined);

  // Hello landed and init posted, but the Worker never boots: removed.
  const noWorker = host.load({ ...LOAD, etag: "rev-3" });
  assert.equal(fake.frames.length, 3);
  const frame3 = fake.frames[2]!;
  fake.send(frame3.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  assert.equal(lastPost(frame3).type, "init");
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS);
  assert.match(reasonOf(await noWorker), /Worker did not start/);
  assert.equal(frame3.removed, true);
  assert.equal(slot.frame, undefined);
  assert.equal(timeouts, 2);
  host.dispose();
});

test("a slotted bridge survives live host disposal and is reused by a replacement host", async () => {
  const fake = fakeEnv();
  const slot: SandboxBridgeSlot = {};
  const first = createSandboxHost({ env: fake.env, bridgeSlot: slot });
  const loaded = first.load(LOAD);
  const frame = fake.frames[0]!;
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const init1 = lastPost(frame);
  fake.send(frame.window, { type: "booted", generationId: init1.generationId });
  fake.send(frame.window, { type: "ready", generationId: init1.generationId, ok: true, durationMs: 1 });
  assert.equal((await loaded).status, "active");

  first.dispose();
  assert.equal(frame.removed, false, "dispose parks a responsive slotted frame");
  assert.equal(slot.frame, frame);
  assert.equal(slot.lastGeneration, init1.generationId);
  assert.equal(lastPost(frame).type, "dispose");

  const second = createSandboxHost({ env: fake.env, bridgeSlot: slot });
  const reloaded = second.load(LOAD);
  assert.equal(fake.frames.length, 1, "the replacement host reuses the parked frame");
  const init2 = lastPost(frame);
  assert.equal(init2.type, "init", "init posts without a second hello");
  assert.ok(init2.generationId > init1.generationId, "the generation counter travels with the slot");
  // A delayed reply for the disposed host's generation cannot authenticate.
  fake.send(frame.window, { type: "ready", generationId: init1.generationId, ok: true, durationMs: 1 });
  assert.equal(second.state().status, "loading");
  fake.send(frame.window, { type: "booted", generationId: init2.generationId });
  fake.send(frame.window, { type: "ready", generationId: init2.generationId, ok: true, durationMs: 1 });
  assert.equal((await reloaded).status, "active");

  second.dispose();
  assert.equal(slot.frame, frame);
  // Detach is the slot owner's job: it removes the parked frame itself.
  slot.frame!.remove();
  slot.frame = undefined;
  assert.equal(frame.removed, true);
});

test("without a bridgeSlot the frame is still removed when a generation ends", async () => {
  const { fake, host, frame } = await activeHost();
  void host.onEvent(EVENT, CTX);
  reply(fake, frame, { intent: { pose: 7 } });
  assert.equal(host.state().status, "fallback");
  assert.equal(frame.removed, true, "standalone Studio cleanup is preserved");
  const retried = host.retry();
  assert.equal(fake.frames.length, 2, "the next generation frames fresh without a slot");
  const fresh = fake.frames[1]!;
  assert.equal(fresh.posts.length, 0, "a fresh frame awaits its hello again");
  host.dispose();
  void retried;
});

const CONDUCTOR_KEYS = [
  "generationId", "strikes", "paused", "inflight",
  "pendingUpdatesCount", "pendingAck", "lastAckAgeMs", "startupBudgetMs",
];

test("conductorSnapshot is cold-readable, exactly ticket-shaped, and reports the clamped setup budget", () => {
  const cases: Array<[number | undefined, number]> = [
    [undefined, BRIDGE_STARTUP_TIMEOUT_MS],
    [3500, 3500],
    [99999, 5000],
    [1, BRIDGE_STARTUP_TIMEOUT_MS],
    [Number.NaN, BRIDGE_STARTUP_TIMEOUT_MS],
    [Number.POSITIVE_INFINITY, BRIDGE_STARTUP_TIMEOUT_MS],
  ];
  for (const [budget, expected] of cases) {
    const fake = fakeEnv();
    const host = createSandboxHost({ env: fake.env, ...(budget === undefined ? {} : { startupBudgetMs: budget }) });
    const snap = host.conductorSnapshot!();
    assert.deepEqual(Object.keys(snap), CONDUCTOR_KEYS, "exactly the (6550) conductor fields, in order");
    assert.deepEqual(snap, {
      generationId: 0, strikes: 0, paused: false, inflight: false,
      pendingUpdatesCount: 0, pendingAck: false, lastAckAgeMs: null, startupBudgetMs: expected,
    });
    host.dispose();
  }
});

test("conductorSnapshot tracks legacy inflight and strikes, hides secrets, and is a detached copy", async () => {
  const secret = "do-not-leak-6550";
  const { fake, host, frame, generationId } = await activeHost(fakeEnv(), {
    ...LOAD, packId: "pack-" + secret, etag: "rev-" + secret,
    scriptText: "export const token = '" + secret + "';",
  });
  const snap = () => host.conductorSnapshot!();
  assert.deepEqual(snap(), {
    generationId, strikes: 0, paused: false, inflight: false,
    pendingUpdatesCount: 0, pendingAck: false, lastAckAgeMs: null, startupBudgetMs: BRIDGE_STARTUP_TIMEOUT_MS,
  });

  // A thrown handler carrying a secret string strikes (1) but the raw
  // reason/error text, pack, etag and script bytes never reach a snapshot.
  const struck = track(host.onEvent(EVENT, CTX));
  assert.equal(snap().inflight, true, "the legacy call slot is occupied while the call is out");
  reply(fake, frame, { error: "boom " + secret });
  await flush();
  assert.equal(struck.result?.fallback, false);
  const afterStrike = snap();
  assert.equal(afterStrike.strikes, 1);
  assert.equal(afterStrike.inflight, false);
  assert.deepEqual(Object.keys(afterStrike), CONDUCTOR_KEYS);
  assert.ok(Object.values(afterStrike).every(v => v === null || typeof v === "number" || typeof v === "boolean"),
    "every conductor field is a number, boolean or null");
  const serialized = JSON.stringify(afterStrike);
  assert.ok(!serialized.includes(secret), "no secret-bearing strings in the snapshot: " + serialized);

  // A clean reply resets strikes, and mutating a returned snapshot cannot
  // reach host state: the next call is a fresh, unaffected object.
  const clean = track(host.onEvent(EVENT, CTX));
  assert.equal(snap().inflight, true);
  reply(fake, frame);
  await flush();
  assert.equal(clean.result?.fallback, false);
  afterStrike.strikes = 99;
  afterStrike.generationId = 99;
  afterStrike.lastAckAgeMs = 99;
  const fresh = snap();
  assert.notStrictEqual(fresh, afterStrike);
  assert.equal(fresh.strikes, 0, "a clean reply reset the strike count");
  assert.equal(fresh.generationId, generationId);
  assert.equal(fresh.lastAckAgeMs, null);

  // Paused follows document visibility and the explicit pause switch even
  // with no update ticker running (the legacy contract).
  fake.setHidden(true);
  assert.equal(snap().paused, true);
  fake.setHidden(false);
  assert.equal(snap().paused, false);
  host.setPaused(true);
  assert.equal(snap().paused, true);
  host.setPaused(false);
  assert.equal(snap().paused, false);

  // Dispose resets to the cold shape (generation dropped, nothing pending).
  host.dispose();
  assert.deepEqual(snap(), {
    generationId: 0, strikes: 0, paused: false, inflight: false,
    pendingUpdatesCount: 0, pendingAck: false, lastAckAgeMs: null, startupBudgetMs: BRIDGE_STARTUP_TIMEOUT_MS,
  });
});
