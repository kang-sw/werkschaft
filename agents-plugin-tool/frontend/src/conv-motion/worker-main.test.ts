import assert from "node:assert/strict";
import test from "node:test";

import type { ConvMotionInbound, ConvMotionWorkerOutbound } from "./protocol.ts";
import { fakeCanvas, manualScheduler, recordingContext } from "./test-fakes.ts";
import { installConvMotionWorker, WORKER_FALLBACK_FRAME_MS, type ConvMotionWorkerScope } from "./worker-main.ts";

// A DedicatedWorkerGlobalScope stand-in driven by the manual scheduler.
function fakeScope(nativeFrames = true) {
  const sched = manualScheduler();
  const posted: ConvMotionWorkerOutbound[] = [];
  let listener: ((event: { data: unknown }) => void) | null = null;
  const scope: ConvMotionWorkerScope = {
    postMessage(message) { posted.push(message); },
    addEventListener(_type, l) { listener = l; },
    requestAnimationFrame: nativeFrames ? cb => sched.requestFrame(cb) : null,
    cancelAnimationFrame: nativeFrames ? id => sched.cancelFrame(id) : null,
    setTimeout: (cb, ms) => sched.setTimeout(cb, ms),
    clearTimeout: id => sched.clearTimeout(id),
    performance: { now: () => sched.now() },
  };
  const worker = installConvMotionWorker(scope);
  const send = (gen: number, msg: ConvMotionInbound): void => {
    assert.ok(listener, "the worker listens for messages");
    listener({ data: { gen, msg } });
  };
  const ofGen = (gen: number) => posted.filter(p => p.gen === gen).map(p => p.msg);
  return { sched, posted, worker, send, ofGen };
}

function offscreen() {
  const rec = recordingContext();
  return { rec, canvas: fakeCanvas(rec) };
}

test("a transferred canvas gets its 2D context inside the worker and is sized there", () => {
  const { worker, send } = fakeScope();
  const { canvas } = offscreen();
  send(1, { type: "canvas", canvas, width: 0, height: 0, dpr: 1 });
  assert.equal(canvas.getContextCalls, 1);
  assert.equal(worker.state().contextResolved, true);
  // The adapter's own canvas message carries no surface: the transferred one stays.
  send(1, { type: "canvas", canvas: null, width: 200, height: 100, dpr: 2 });
  assert.equal(canvas.getContextCalls, 1);
  assert.equal(canvas.width, 400);
  send(1, { type: "size", width: 220, height: 100, dpr: 2 });
  assert.equal(canvas.width, 440);
});

test("a null 2D context throws before mount and queued work cannot start a loop", () => {
  const { sched, worker, send, posted } = fakeScope();
  const requests: string[] = [];
  const canvas = {
    width: 300, height: 150,
    getContext(id: string) { requests.push(id); return null; },
  };
  assert.throws(() => send(1, { type: "canvas", canvas, width: 0, height: 0, dpr: 1 }), /2D context/);
  assert.deepEqual(requests, ["2d"]);
  assert.equal(worker.state().mounted, false);
  assert.equal(worker.state().runner, null);

  // The adapter can already have posted these when the error reaches the main thread.
  send(1, { type: "canvas", canvas: null, width: 200, height: 100, dpr: 1 });
  send(1, { type: "pulse", fail: false });
  send(1, { type: "wake", urgent: true });
  assert.equal(worker.state().mounted, false);
  assert.equal(sched.frames.size + sched.timers.size, 0);
  assert.deepEqual(posted, []);
});

test("wake runs the loop on the worker's own frames and replies with its generation", () => {
  const { sched, worker, send, ofGen } = fakeScope();
  const { rec, canvas } = offscreen();
  send(3, { type: "canvas", canvas, width: 200, height: 100, dpr: 1 });
  send(3, { type: "pulse", fail: false });
  send(3, { type: "wake", urgent: false });
  assert.equal(sched.frames.size, 1);
  assert.equal(worker.state().nativeFrames, true);
  assert.deepEqual(ofGen(3).at(-1), { type: "loop", active: true, rate: "fast" });
  const before = rec.calls.length;
  sched.flushFrames();
  assert.ok(rec.calls.length > before, "the frame rastered into the transferred canvas");
  assert.equal(worker.state().runner?.frames, 1);
});

test("a thinking runner rasters at the slow cadence between worker frames", () => {
  const { sched, send, ofGen } = fakeScope();
  const { canvas } = offscreen();
  send(1, { type: "canvas", canvas, width: 200, height: 100, dpr: 1 });
  send(1, { type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  send(1, { type: "wake", urgent: false });
  sched.flushFrames();
  assert.equal(sched.frames.size, 0);
  assert.equal(sched.timers.size, 1);
  assert.deepEqual(ofGen(1).at(-1), { type: "loop", active: true, rate: "slow" });
});

test("without requestAnimationFrame the worker falls back to a frame timer", () => {
  const { sched, worker, send } = fakeScope(false);
  const { canvas } = offscreen();
  send(1, { type: "canvas", canvas, width: 200, height: 100, dpr: 1 });
  send(1, { type: "pulse", fail: true });
  send(1, { type: "wake", urgent: false });
  assert.equal(worker.state().nativeFrames, false);
  assert.equal(sched.frames.size, 0);
  assert.deepEqual([...sched.timers.values()].map(t => t.ms), [WORKER_FALLBACK_FRAME_MS]);
  sched.flushTimers();
  assert.equal(worker.state().runner?.frames, 1);
  send(1, { type: "dispose" });
  assert.equal(sched.frames.size + sched.timers.size, 0);
});

test("a remount's new canvas drops the previous engine; older generations are ignored", () => {
  const { sched, worker, send, ofGen } = fakeScope();
  const first = offscreen();
  send(1, { type: "canvas", canvas: first.canvas, width: 200, height: 100, dpr: 1 });
  send(1, { type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  send(1, { type: "wake", urgent: false });
  assert.equal(sched.frames.size, 1);

  const second = offscreen();
  send(2, { type: "canvas", canvas: second.canvas, width: 120, height: 60, dpr: 1 });
  assert.equal(sched.frames.size + sched.timers.size, 0, "the old loop stopped");
  assert.deepEqual(ofGen(1).at(-1), { type: "loop", active: false, rate: "idle" });
  assert.equal(worker.state().gen, 2);
  assert.equal(second.canvas.getContextCalls, 1);
  assert.equal(worker.state().snapshot?.runnerMode, "idle", "the new engine starts fresh");

  // A late message from the old mount changes nothing.
  send(1, { type: "wake", urgent: true });
  send(1, { type: "runner", mode: "sway", catId: "git", reset: true, popIn: null });
  assert.equal(sched.frames.size, 0);
  assert.equal(worker.state().snapshot?.runnerMode, "idle");
  assert.equal(first.canvas.getContextCalls, 1);
});

test("dispose tears the loop down and the worker waits for the next canvas", () => {
  const { sched, worker, send, posted } = fakeScope();
  const { canvas } = offscreen();
  send(1, { type: "canvas", canvas, width: 200, height: 100, dpr: 1 });
  send(1, { type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  send(1, { type: "wake", urgent: false });
  send(1, { type: "dispose" });
  assert.equal(sched.frames.size + sched.timers.size, 0);
  assert.equal(worker.state().mounted, false);
  const count = posted.length;
  send(1, { type: "wake", urgent: false });
  assert.equal(sched.frames.size, 0);
  assert.equal(posted.length, count);
  const next = offscreen();
  send(2, { type: "canvas", canvas: next.canvas, width: 200, height: 100, dpr: 1 });
  assert.equal(worker.state().mounted, true);
});

test("a closed gate stops the worker loop at once", () => {
  const { sched, send, ofGen } = fakeScope();
  const { canvas } = offscreen();
  send(1, { type: "canvas", canvas, width: 200, height: 100, dpr: 1 });
  send(1, { type: "arrival", id: 4, kind: "tool", braid: false });
  send(1, { type: "wake", urgent: false });
  send(1, { type: "visibility", visible: false });
  assert.equal(sched.frames.size + sched.timers.size, 0);
  assert.deepEqual(ofGen(1).at(-1), { type: "loop", active: false, rate: "idle" });
});

test("malformed messages are ignored", () => {
  const { worker } = fakeScope();
  worker.handle(null);
  worker.handle({ gen: "1", msg: { type: "wake" } });
  worker.handle({ gen: 1 });
  worker.handle({ gen: 1, msg: { type: "wake", urgent: false } });
  assert.equal(worker.state().mounted, false);
});
