import assert from "node:assert/strict";
import test from "node:test";

import { createLocalConvMotionPort } from "./local-port.ts";
import { fakeCanvas, manualScheduler, outbox, recordingContext } from "./test-fakes.ts";

function setup(useWin = false) {
  const rec = recordingContext();
  const canvas = fakeCanvas(rec);
  const sched = manualScheduler();
  const box = outbox();
  const frameSource = {
    requestAnimationFrame: (cb: (ts: number) => void) => sched.requestFrame(cb),
    cancelAnimationFrame: (id: number) => sched.cancelFrame(id),
  };
  const before = { count: 0 };
  const port = createLocalConvMotionPort(canvas, {
    frames: useWin ? null : frameSource,
    win: useWin ? frameSource : null,
    now: () => sched.now(),
    setTimeout: (cb, ms) => sched.setTimeout(cb, ms),
    clearTimeout: id => sched.clearTimeout(id),
    rng: () => 0.25,
    beforeFrame: () => { before.count++; },
  }, box.push);
  return { rec, canvas, sched, box, port, before };
}

test("getContext runs only on the first canvas message", () => {
  const { canvas, port } = setup();
  port.post({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  port.post({ type: "size", width: 200, height: 100, dpr: 1 });
  assert.equal(canvas.getContextCalls, 0);
  assert.equal(port.inspect().contextResolved, false);
  port.post({ type: "canvas", canvas: null, width: 200, height: 100, dpr: 2 });
  assert.equal(canvas.getContextCalls, 1);
  assert.equal(canvas.width, 400);
  port.post({ type: "canvas", canvas: null, width: 220, height: 100, dpr: 2 });
  assert.equal(canvas.getContextCalls, 1);
  assert.equal(canvas.width, 440);
  assert.equal(port.inspect().contextResolved, true);
});

test("a foreign surface is never asked for a context; the port draws into its own canvas", () => {
  const { canvas, port } = setup();
  const foreign = { width: 0, height: 0, getContextCalls: 0, getContext() { foreign.getContextCalls++; return null; } };
  port.post({ type: "canvas", canvas: foreign, width: 100, height: 50, dpr: 1 });
  assert.equal(foreign.getContextCalls, 0);
  assert.equal(foreign.width, 0);
  assert.equal(canvas.getContextCalls, 1);
  assert.equal(canvas.width, 100);
});

test("wake starts the loop on the frame source and gates stop it", () => {
  const { sched, box, port, before } = setup();
  port.post({ type: "canvas", canvas: null, width: 200, height: 100, dpr: 1 });
  port.post({ type: "arrival", id: 1, kind: "tool", braid: false });
  port.post({ type: "wake", urgent: false });
  assert.equal(sched.frames.size, 1);
  assert.equal(port.inspect().rafActive, true);
  sched.flushFrames();
  assert.equal(before.count, 1);
  assert.equal(port.inspect().frames, 1);
  port.post({ type: "visibility", visible: false });
  assert.equal(sched.frames.size + sched.timers.size, 0);
  assert.deepEqual(box.ofType("loop").at(-1), { type: "loop", active: false, rate: "idle" });
  assert.equal(port.inspect().rafActive, false);
});

test("the window frame source is used when no explicit frames are given", () => {
  const { sched, port } = setup(true);
  port.post({ type: "canvas", canvas: null, width: 200, height: 100, dpr: 1 });
  port.post({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  port.post({ type: "wake", urgent: false });
  assert.equal(sched.frames.size, 1);
});

test("frame messages step and render synchronously", () => {
  const { rec, port } = setup();
  port.post({ type: "canvas", canvas: null, width: 200, height: 100, dpr: 1 });
  port.post({ type: "pulse", fail: true });
  const before = rec.calls.length;
  port.post({ type: "frame", dt: 0.1 });
  assert.ok(rec.calls.length > before);
  assert.equal(port.inspect().impacts, 1);
  assert.equal(port.inspect().draws, 1);
});

test("clear drops particles and stops the loop", () => {
  const { sched, box, port } = setup();
  port.post({ type: "canvas", canvas: null, width: 200, height: 100, dpr: 1 });
  port.post({ type: "arrival", id: 7, kind: "tool", braid: false });
  port.post({ type: "wake", urgent: false });
  port.post({ type: "clear" });
  assert.equal(sched.frames.size, 0);
  assert.deepEqual(box.ofType("entryRetired").map(m => m.id), [7]);
  assert.deepEqual(port.inspect().arrivals, []);
});

test("dispose cancels frames and ignores later messages", () => {
  const { canvas, sched, port } = setup();
  port.post({ type: "canvas", canvas: null, width: 200, height: 100, dpr: 1 });
  port.post({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  port.post({ type: "wake", urgent: false });
  port.dispose();
  assert.equal(sched.frames.size + sched.timers.size, 0);
  port.post({ type: "canvas", canvas: null, width: 300, height: 100, dpr: 1 });
  port.post({ type: "wake", urgent: false });
  assert.equal(sched.frames.size, 0);
  assert.equal(canvas.getContextCalls, 1);
  assert.equal(port.inspect().contextResolved, false);
  port.post({ type: "dispose" });
});

test("default now prefers performance.now() over Date.now() while honoring host.now precedence", () => {
  const perfDesc = Object.getOwnPropertyDescriptor(globalThis, "performance");
  const origDateNow = Date.now;
  let perfNowValue = 1234;
  let dateNowValue = 1_700_000_000_000;
  try {
    Object.defineProperty(globalThis, "performance", {
      configurable: true,
      writable: true,
      value: { now: () => perfNowValue },
    });
    Date.now = () => dateNowValue;

    // Without host.now, slow-loop sleep compares against performance.now(), matching rAF timestamps.
    const sched = manualScheduler();
    const timeouts: number[] = [];
    let rafCb: ((ts: number) => void) | null = null;
    const portPerf = createLocalConvMotionPort(fakeCanvas(recordingContext()), {
      frames: {
        requestAnimationFrame(cb) { rafCb = cb; return 1; },
        cancelAnimationFrame() { rafCb = null; },
      },
      setTimeout(cb, ms) { timeouts.push(ms); return sched.setTimeout(cb, ms); },
      clearTimeout(id) { sched.clearTimeout(id); },
    }, () => {});
    portPerf.post({ type: "canvas", canvas: null, width: 200, height: 100, dpr: 1 });
    portPerf.post({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
    portPerf.post({ type: "wake", urgent: false });
    assert.ok(rafCb);
    perfNowValue = 1254;
    (rafCb as (ts: number) => void)(1234);
    assert.equal(timeouts.length, 1);
    assert.ok(timeouts[0]! > 0 && timeouts[0]! < 1000 / 15, `expected bounded slow-loop delay, got ${timeouts[0]}`);
    portPerf.dispose();

    // Injected host.now takes precedence over performance.now().
    let hostNowCalls = 0;
    const hostPort = createLocalConvMotionPort(fakeCanvas(recordingContext()), {
      frames: {
        requestAnimationFrame(cb) { rafCb = cb; return 1; },
        cancelAnimationFrame() { rafCb = null; },
      },
      now: () => { hostNowCalls++; return 5010; },
      setTimeout(cb, ms) { timeouts.push(ms); return sched.setTimeout(cb, ms); },
      clearTimeout(id) { sched.clearTimeout(id); },
    }, () => {});
    hostPort.post({ type: "canvas", canvas: null, width: 200, height: 100, dpr: 1 });
    hostPort.post({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
    hostPort.post({ type: "wake", urgent: false });
    (rafCb as (ts: number) => void)(5000);
    assert.ok(hostNowCalls > 0);
    assert.equal(Math.round(timeouts.at(-1)!), Math.round(1000 / 15 - 10));
    hostPort.dispose();

    // Without globalThis.performance.now, falls back to Date.now().
    Object.defineProperty(globalThis, "performance", {
      configurable: true,
      writable: true,
      value: undefined,
    });
    const fallbackPort = createLocalConvMotionPort(fakeCanvas(recordingContext()), {
      frames: {
        requestAnimationFrame(cb) { rafCb = cb; return 1; },
        cancelAnimationFrame() { rafCb = null; },
      },
      setTimeout(cb, ms) { timeouts.push(ms); return sched.setTimeout(cb, ms); },
      clearTimeout(id) { sched.clearTimeout(id); },
    }, () => {});
    fallbackPort.post({ type: "canvas", canvas: null, width: 200, height: 100, dpr: 1 });
    fallbackPort.post({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
    fallbackPort.post({ type: "wake", urgent: false });
    dateNowValue = 1_700_000_000_012;
    (rafCb as (ts: number) => void)(1_700_000_000_000);
    assert.equal(Math.round(timeouts.at(-1)!), Math.round(1000 / 15 - 12));
    fallbackPort.dispose();
  } finally {
    Date.now = origDateNow;
    if (perfDesc) Object.defineProperty(globalThis, "performance", perfDesc);
    else delete (globalThis as { performance?: unknown }).performance;
  }
});
