import { test } from "node:test";
import assert from "node:assert/strict";
import { createSandboxHost } from "./host.ts";
import type { FrameHandle, SandboxDiagnostic, SandboxEnv, SandboxHost, SandboxResult } from "./host.ts";
import {
  BRIDGE_STARTUP_TIMEOUT_MS, CALL_TIMEOUT_MS, HARD_STALL_MS, INIT_TIMEOUT_MS, STRIKE_LIMIT, TICK_INTERVAL_MS,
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

test("a reply queued behind the 50 ms timer is drained, not a strike", async () => {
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

test("a main-thread stall past the 50 ms window is not charged; the reply then lands", async () => {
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

test("repeated stalls cannot defer the 250 ms hard stall", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  for (let i = 0; i < 2; i++) {
    fake.stall(CALL_TIMEOUT_MS * 2);
    fake.advance(0);
    await flush();
    assert.equal(host.state().status, "active", "still inside the hard stall");
  }
  fake.stall(CALL_TIMEOUT_MS * 2);
  fake.advance(0);
  await flush();
  assert.equal(host.state().status, "fallback");
  assert.equal(frame.removed, true);
  assert.equal(pending.result?.fallback, true);
  assert.equal(strikes(diagnostics), 0, "the stalls were never charged as strikes");
});

test("a 50 ms miss is a strike; the late reply only proves liveness", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  const post = callPost(frame);
  fake.advance(CALL_TIMEOUT_MS);
  await flush();
  assert.equal(pending.result?.intent, null);
  assert.equal(pending.result?.fallback, false);
  assert.equal(strikes(diagnostics), 1);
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

test("three consecutive strikes terminate the generation; a clean reply resets the count", async () => {
  const { fake, host, frame, diagnostics } = await activeHost();
  for (let i = 0; i < STRIKE_LIMIT - 1; i++) {
    const pending = track(host.onEvent(EVENT, CTX));
    reply(fake, frame, { intent: { pose: "stand" }, durationMs: 6 });
    await flush();
    assert.deepEqual(pending.result?.intent, { pose: "stand", priority: 1 }, "an over-budget intent is still delivered");
  }
  void host.onEvent(EVENT, CTX);
  reply(fake, frame, { durationMs: 1 });
  assert.equal(diagnostics.at(-1)?.kind, "strike");
  for (let i = 0; i < STRIKE_LIMIT - 1; i++) {
    void host.onEvent(EVENT, CTX);
    reply(fake, frame, { durationMs: 6 });
  }
  assert.equal(host.state().status, "active", "the clean reply reset the count");
  void host.onEvent(EVENT, CTX);
  fake.send(frame.window, { type: "result", generationId: callPost(frame).generationId, seq: callPost(frame).seq, intent: null, error: "boom", durationMs: 1 });
  const state = host.state();
  assert.equal(state.status, "fallback");
  assert.match(state.status === "fallback" ? state.reason : "", /3 consecutive strikes/);
  assert.equal(frame.removed, true);
  assert.equal(lastPost(frame).type, "dispose");
  assert.equal(diagnostics.at(-1)?.kind, "fallback");
  const after = await host.onEvent(EVENT, CTX);
  assert.deepEqual(after, { intent: null, durationMs: 0, warnings: [], fallback: true });
});

test("a 250 ms hard stall terminates at once", async () => {
  const { fake, host, frame } = await activeHost();
  const pending = track(host.onEvent(EVENT, CTX));
  const queued = track(host.onEvent(EVENT, CTX));
  fake.advance(HARD_STALL_MS - 1);
  await flush();
  assert.equal(pending.result?.fallback, false, "the 50 ms miss answered the caller first");
  assert.equal(host.state().status, "active");
  fake.advance(1);
  await flush();
  assert.equal(host.state().status, "fallback");
  assert.equal(frame.removed, true);
  assert.equal(queued.result?.fallback, true);
});

const reasonOf = (s: { status: string; reason?: string }) => s.status === "fallback" ? s.reason ?? "" : "";

test("the 200 ms init window starts at the Worker's booted report, not at frame creation", async () => {
  const fake = fakeEnv();
  const host = createSandboxHost({ env: fake.env });
  const loaded = host.load(LOAD);
  const frame = fake.frames[0]!;
  // A slow host: the bridge hello and the Worker spawn take far longer than 200 ms.
  fake.advance(INIT_TIMEOUT_MS * 3);
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  const { generationId } = lastPost(frame);
  fake.advance(INIT_TIMEOUT_MS * 3);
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
  assert.match(reasonOf(state), /did not initialize within 200 ms/);
});

test("a booted script that answers inside 200 ms goes active even after a slow startup", async () => {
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
  assert.match(reasonOf(await noBridge), /bridge did not load within 2000 ms/);
  assert.equal(fake.frames[0]!.removed, true);

  // The hello arrived and init was posted, but the Worker never booted.
  const noWorker = host.load({ ...LOAD, etag: "rev-2" });
  const frame = fake.frames[1]!;
  fake.advance(100);
  fake.send(frame.window, { type: "ready", generationId: 0, ok: true, durationMs: 0 });
  fake.advance(BRIDGE_STARTUP_TIMEOUT_MS - 101);
  assert.equal(host.state().status, "loading", "the startup clock runs from frame creation");
  fake.advance(1);
  assert.match(reasonOf(await noWorker), /Worker did not start within 2000 ms/);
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
  assert.equal(frame.removed, true);

  const second = await activeHost(fakeEnv());
  void second.host.onEvent(EVENT, CTX);
  reply(second.fake, second.frame, { protocolError: "the returned intent is not structured-cloneable" });
  assert.equal(second.host.state().status, "fallback");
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
