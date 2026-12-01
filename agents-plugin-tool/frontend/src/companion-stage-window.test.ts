import assert from "node:assert/strict";
import test from "node:test";
import { mount } from "./companion-stage-window.ts";

// Drives the real mount() frame loop on virtual time. rAF fires on rounded 60 Hz
// boundaries like a browser; a Proxy GL context counts draws through uTime.
function harness(idle: boolean) {
  let now = 1000, id = 0;
  const tasks = new Map<number, { at: number; run: (timestamp?: number) => void }>();
  const frames = new Set<number>();
  const times: number[] = [];
  let uniformCalls = 0;
  const gl = new Proxy({}, {
    get: (_t, key: string) => {
      if (/^[A-Z][A-Z_0-9]*$/.test(key)) return 1;
      if (key === "getExtension") return () => ({ loseContext() {} });
      if (key === "getUniformLocation") return (_p: unknown, name: string) => name;
      if (key === "uniform1f") return (loc: string, value: number) => {
        if (loc !== "uTime") return;
        uniformCalls++;
        times.push(value);
      };
      return () => true;
    },
  });
  const rect = { top: 0, bottom: 200, width: 300, height: 200 };
  const list = {
    getBoundingClientRect: () => rect, clientHeight: 200, scrollHeight: 200, scrollTop: 0,
    addEventListener() {},
  };
  const doc = { hidden: false, documentElement: { classList: { contains: () => false } }, addEventListener() {} };
  const bay = { ownerDocument: doc, getBoundingClientRect: () => rect };
  const canvas = { width: 0, height: 0, getContext: () => gl, addEventListener() {} };
  const enqueue = (at: number, run: (timestamp?: number) => void) => {
    const key = ++id; tasks.set(key, { at, run }); return key;
  };
  const stubs = {
    matchMedia: (query: string) => ({ matches: query.includes("min-width"), addEventListener() {} }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    devicePixelRatio: 1,
    requestAnimationFrame: (cb: (t: number) => void) => {
      const key = enqueue((Math.floor(now / (1000 / 60) + 1e-7) + 1) * (1000 / 60),
        timestamp => cb(timestamp ?? Math.round(now * 10) / 10));
      frames.add(key);
      return key;
    },
    cancelAnimationFrame: (key: number) => { tasks.delete(key); frames.delete(key); },
    clearTimeout: (key: number) => { tasks.delete(key); },
    window: { setTimeout: (cb: () => void, delay: number) => enqueue(now + delay, cb) },
    performance: { now: () => now },
  };
  const saved = new Map<string, PropertyDescriptor | undefined>();
  for (const [name, value] of Object.entries(stubs)) {
    saved.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    Object.defineProperty(globalThis, name, { value, configurable: true, writable: true });
  }
  let idleNow = idle;
  const stage = mount({
    bay: bay as never, canvas: canvas as never, fallback() {}, isIdle: () => idleNow, activity() {},
  }, "meadow");
  stage.bind(list as never);
  const passes = uniformCalls;
  assert.ok(passes > 0, "bind draws the first frame");
  function advance(milliseconds: number) {
    const end = now + milliseconds;
    for (;;) {
      const next = [...tasks].sort((a, b) => a[1].at - b[1].at)[0];
      if (!next || next[1].at > end) break;
      tasks.delete(next[0]); frames.delete(next[0]); now = next[1].at; next[1].run();
    }
    now = end;
  }
  return {
    advance,
    draws: () => uniformCalls / passes,
    // uTime of the first pass of each draw.
    frameTimes: () => times.filter((_, i) => i % passes === 0),
    setIdle(value: boolean) { idleNow = value; },
    // Runs the pending animation frame with a caller-chosen (possibly hostile) timestamp.
    injectFrame(timestamp: number) {
      const key = [...frames][0];
      assert.ok(key !== undefined, "an animation frame is pending");
      const task = tasks.get(key)!;
      tasks.delete(key); frames.delete(key);
      task.run(timestamp);
    },
    waitForFrame() {
      for (let i = 0; i < 600 && frames.size === 0; i++) advance(1);
      assert.ok(frames.size > 0, "a frame is scheduled");
    },
    stall(milliseconds: number) { now += milliseconds; },
    dispose() {
      stage.dispose();
      for (const [name, descriptor] of saved) {
        if (descriptor) Object.defineProperty(globalThis, name, descriptor);
        else delete (globalThis as Record<string, unknown>)[name];
      }
    },
  };
}

test("stage window holds ~30 fps active and ~6 fps idle on rounded 60Hz timestamps", (t) => {
  const active = harness(false);
  t.after(active.dispose);
  active.advance(10000);
  assert.ok(active.draws() >= 299 && active.draws() <= 302, `active ${active.draws()}`);
  const idle = harness(true);
  t.after(idle.dispose);
  idle.advance(10000);
  assert.ok(idle.draws() >= 59 && idle.draws() <= 62, `idle ${idle.draws()}`);
});

test("stage window ignores non-finite and backward timestamps and keeps drawing afterwards", (t) => {
  const h = harness(false);
  t.after(h.dispose);
  h.advance(500);
  const before = h.draws();
  for (const bad of [NaN, Infinity, -Infinity, -5]) {
    h.waitForFrame();
    h.injectFrame(bad);
    assert.equal(h.draws(), before, `timestamp ${bad} must not draw`);
  }
  assert.ok(h.frameTimes().every(Number.isFinite), "no non-finite frame time reaches the renderer");
  h.advance(1000);
  assert.ok(h.draws() - before >= 28, `cadence resumes: ${h.draws() - before}`);
});

test("stage window clamps frame dt across a long stall", (t) => {
  const h = harness(false);
  t.after(h.dispose);
  h.advance(500);
  h.stall(5000);
  h.waitForFrame();
  const count = h.frameTimes().length;
  h.advance(100);
  const times = h.frameTimes();
  assert.ok(times.length > count, "a frame drew after the stall");
  for (let i = 1; i < times.length; i++) {
    const dt = times[i]! - times[i - 1]!;
    assert.ok(dt >= 0 && dt <= 0.2 + 1e-9, `dt ${dt}`);
  }
});
