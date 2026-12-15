import assert from "node:assert/strict";
import test from "node:test";

import { createConvMotionCore, type ConvMotionCore } from "./core.ts";
import { createConvMotionRunner, MAX_STEP_MS, SLOW_FRAME_MS } from "./runner.ts";
import { fakeCanvas, manualScheduler, outbox, recordingContext } from "./test-fakes.ts";

function setup() {
  const rec = recordingContext();
  const canvas = fakeCanvas(rec);
  const box = outbox();
  const inner = createConvMotionCore({ rng: () => 0.5, emit: box.push, contextFor: () => canvas.getContext("2d") });
  inner.handle({ type: "canvas", canvas, width: 300, height: 200, dpr: 1 });
  const dts: number[] = [];
  const renders = { count: 0 };
  const core: ConvMotionCore = {
    ...inner,
    step(dt) { dts.push(dt); inner.step(dt); },
    render() { renders.count++; inner.render(); },
  };
  const sched = manualScheduler();
  const runner = createConvMotionRunner({ scheduler: sched, core, emit: box.push });
  return { core: inner, sched, runner, box, dts, renders };
}

function thinking(core: ConvMotionCore): void {
  core.handle({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
}

test("thinking alone runs at 15 fps on a timer between frames", () => {
  const { core, sched, runner, box, renders } = setup();
  thinking(core);
  runner.sync(false);
  assert.equal(sched.frames.size, 1);
  assert.deepEqual(box.ofType("loop").at(-1), { type: "loop", active: true, rate: "slow" });
  assert.equal(sched.flushFrames(), 1);
  assert.equal(sched.frames.size, 0, "no per-frame rAF while only the runner animates");
  assert.equal(sched.timers.size, 1);
  const [timer] = [...sched.timers.values()];
  assert.ok(Math.abs(timer!.ms - SLOW_FRAME_MS) < 1e-9, `slow deadline ${timer!.ms}`);
  assert.equal(renders.count, 1);
  sched.flushTimers();
  assert.equal(sched.frames.size, 1);
  sched.flushFrames();
  assert.equal(runner.state().frames, 2);
  assert.equal(runner.state().rate, "slow");
});

test("a burst steps every display frame on the fast path", () => {
  const { core, sched, runner, box } = setup();
  core.handle({ type: "arrival", id: 1, kind: "tool", braid: false });
  runner.sync(false);
  assert.deepEqual(box.ofType("loop").at(-1), { type: "loop", active: true, rate: "fast" });
  for (let i = 0; i < 5; i++) {
    sched.advance(16);
    assert.equal(sched.flushFrames(), 1);
    assert.equal(sched.timers.size, 0);
    assert.equal(sched.frames.size, 1);
  }
});

test("the loop stops once nothing animates and reports idle", () => {
  const { core, sched, runner, box } = setup();
  core.handle({ type: "arrival", id: 1, kind: "user", braid: false });
  runner.sync(false);
  let ticks = 0;
  while (sched.frames.size && ticks < 400) {
    sched.advance(16);
    sched.flushFrames();
    ticks++;
  }
  assert.equal(sched.frames.size, 0);
  assert.equal(sched.timers.size, 0);
  assert.ok(ticks > 10 && ticks < 400, `ticks ${ticks}`);
  assert.deepEqual(box.ofType("loop").at(-1), { type: "loop", active: false, rate: "idle" });
  assert.equal(runner.state().active, false);
  assert.deepEqual(box.ofType("entryRetired").map(m => m.id), [1]);
});

test("a hidden surface runs zero ticks", () => {
  const { core, sched, runner, dts } = setup();
  thinking(core);
  core.handle({ type: "visibility", visible: false });
  runner.sync(false);
  assert.equal(sched.frames.size, 0);
  assert.equal(sched.timers.size, 0);
  // A frame already queued before the hide stops without stepping.
  core.handle({ type: "visibility", visible: true });
  runner.sync(false);
  core.handle({ type: "visibility", visible: false });
  sched.flushFrames();
  assert.deepEqual(dts, []);
  assert.equal(sched.frames.size + sched.timers.size, 0);
  assert.equal(runner.state().active, false);
});

test("the first step after a long wait is clamped, never a catch-up burst", () => {
  const { core, sched, runner, dts } = setup();
  core.handle({ type: "arrival", id: 1, kind: "wb", braid: false });
  runner.sync(false);
  sched.flushFrames();
  assert.ok(Math.abs(dts[0]! - 1 / 60) < 1e-9);
  sched.advance(5000);
  sched.flushFrames();
  assert.equal(dts[1], MAX_STEP_MS / 1000);
  sched.advance(16);
  sched.flushFrames();
  assert.ok(Math.abs(dts[2]! - 0.016) < 1e-9);
});

test("urgent sync drops a pending slow-rate wait; plain sync keeps it", () => {
  const { core, sched, runner } = setup();
  thinking(core);
  runner.sync(false);
  sched.flushFrames();
  assert.equal(sched.timers.size, 1);
  runner.sync(false);
  assert.equal(sched.timers.size, 1);
  assert.equal(sched.frames.size, 0);
  core.handle({ type: "arrival", id: 2, kind: "tool", braid: false });
  runner.sync(true);
  assert.equal(sched.timers.size, 0);
  assert.equal(sched.frames.size, 1);
});

test("loop messages are emitted only on transitions; stop always reports idle", () => {
  const { core, sched, runner, box } = setup();
  thinking(core);
  runner.sync(false);
  sched.flushFrames();
  sched.flushTimers();
  sched.flushFrames();
  assert.deepEqual(box.ofType("loop"), [{ type: "loop", active: true, rate: "slow" }]);
  core.handle({ type: "arrival", id: 3, kind: "tool", braid: false });
  runner.sync(true);
  assert.deepEqual(box.ofType("loop").at(-1), { type: "loop", active: true, rate: "fast" });
  runner.stop();
  runner.stop();
  const loops = box.ofType("loop");
  assert.deepEqual(loops.slice(-2), [{ type: "loop", active: false, rate: "idle" }, { type: "loop", active: false, rate: "idle" }]);
  assert.equal(sched.frames.size + sched.timers.size, 0);
});

test("manual steps render synchronously and stop once work finishes", () => {
  const { core, sched, runner, renders, box } = setup();
  core.handle({ type: "pulse", fail: false });
  runner.manual(0.2);
  assert.equal(renders.count, 1);
  runner.manual(1);
  assert.equal(core.hasActiveWork(), false);
  assert.deepEqual(box.ofType("loop").at(-1), { type: "loop", active: false, rate: "idle" });
  assert.equal(sched.frames.size, 0);
});
