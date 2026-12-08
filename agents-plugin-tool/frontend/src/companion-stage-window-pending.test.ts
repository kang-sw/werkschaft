import assert from "node:assert/strict";
import test from "node:test";
import { mount } from "./companion-stage-window.ts";
import { pack } from "./shader-pack/testing/engine-fixtures.ts";
import { recordingGL } from "./shader-pack/testing/recording-gl.ts";
import type { ShaderPackStats } from "./shader-pack/engine-types.ts";

for (const wallStart of [0, 58800, 59800, 59999]) {
test(`reduced-motion pack loads return to minute alignment (wall start ${wallStart}ms)`, async t => {
  const r = recordingGL({ parallel: true });
  let now = 1000, serial = 0;
  // Scheduling uses monotonic time, but the idle deadline follows wall time.
  t.mock.method(Date, "now", () => wallStart + now - 1000);
  const tasks = new Map<number, { at: number; frame: boolean; run: () => void }>();
  const enqueue = (delay: number, frame: boolean, run: () => void) => {
    const id = ++serial;
    tasks.set(id, { at: now + delay, frame, run });
    return id;
  };
  const doc = Object.assign(new EventTarget(), {
    hidden: false, documentElement: { classList: { contains: () => false } },
  });
  const rect = { top: 0, bottom: 180, width: 320, height: 180 };
  const list = Object.assign(new EventTarget(), {
    clientHeight: 180, scrollHeight: 180, scrollTop: 0, getBoundingClientRect: () => rect,
  });
  const bay = { ownerDocument: doc, getBoundingClientRect: () => rect };
  const canvas = Object.assign(new EventTarget(), { width: 0, height: 0, getContext: () => r.gl });
  const stubs = {
    matchMedia: () => ({ matches: true, addEventListener() {} }),
    devicePixelRatio: 1,
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    performance: { now: () => now },
    requestAnimationFrame: (cb: (time: number) => void) => enqueue(1000 / 60, true, () => cb(now)),
    cancelAnimationFrame: (id: number) => tasks.delete(id),
    clearTimeout: (id: number) => tasks.delete(id),
    window: { setTimeout: (cb: () => void, delay: number) => enqueue(delay, false, cb) },
  };
  const saved = new Map<string, PropertyDescriptor | undefined>();
  for (const [key, value] of Object.entries(stubs)) {
    saved.set(key, Object.getOwnPropertyDescriptor(globalThis, key));
    Object.defineProperty(globalThis, key, { value, configurable: true, writable: true });
  }
  let stage: ReturnType<typeof mount> | undefined;
  t.after(() => {
    stage?.dispose();
    for (const [key, descriptor] of saved) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor);
      else delete (globalThis as Record<string, unknown>)[key];
    }
  });
  stage = mount({ bay: bay as never, canvas: canvas as never,
    fallback() {}, isIdle: () => true, activity() {} }, null);
  stage.bind(list as never);
  const stats = () => (canvas as unknown as {
    __wsCompanionStageStats: { pack: { rev: string } | null; shaderPack: ShaderPackStats | null };
  }).__wsCompanionStageStats;
  function advance(milliseconds: number) {
    const end = now + milliseconds;
    for (;;) {
      const next = [...tasks].sort((a, b) => a[1].at - b[1].at)[0];
      if (!next || next[1].at > end) break;
      tasks.delete(next[0]); now = next[1].at; next[1].run();
    }
    now = end;
  }
  for (const rev of ["one", "two"]) {
    r.parallelComplete = false;
    const source = pack({}, { "out.glsl": "precision highp float; out vec4 o; void main(){o=vec4(" + (rev === "one" ? "1." : "0.5") + ");}" });
    source.rev = rev;
    const outcome = stage.setShaderPack(source);
    assert.equal(stats().shaderPack?.pending, true);
    assert.ok([...tasks.values()].some(task => task.at - now < 1000), "pending compilation gets a short polling deadline");
    advance(100);
    assert.equal(stats().shaderPack?.pending, true, "incomplete programs keep polling");
    doc.hidden = true; doc.dispatchEvent(new Event("visibilitychange"));
    assert.equal(tasks.size, 0, "hidden hosts cancel compile polling synchronously");
    doc.hidden = false; doc.dispatchEvent(new Event("visibilitychange"));
    r.parallelComplete = true;
    advance(100);
    assert.equal(stats().shaderPack?.pending, false);
    assert.equal((await outcome)?.ok, true);
    assert.equal(stats().pack?.rev, rev);
    assert.equal(tasks.size, 1);
    const remaining = [...tasks.values()][0]!;
    assert.equal(remaining.frame, false);
    const minuteDelay = 60000 - Date.now() % 60000;
    assert.ok(Math.abs(remaining.at - now - minuteDelay) < 1e-6,
      "settled reduced-motion hosts schedule the next wall-clock minute, even within its last second");
    advance(120000);
    assert.equal(stats().shaderPack?.pending, false);
    assert.equal(stats().pack?.rev, rev);
    assert.equal(tasks.size, 1, "idle hosts retain only the minute timer");
    assert.equal([...tasks.values()][0]!.frame, false);
  }
});
}
