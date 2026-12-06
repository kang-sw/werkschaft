import assert from "node:assert/strict";
import test from "node:test";
import { mount } from "./companion-stage-window.ts";
import { pack } from "./shader-pack/testing/engine-fixtures.ts";
import { recordingGL } from "./shader-pack/testing/recording-gl.ts";
import type { ShaderPackEngineEvent, ShaderPackStats } from "./shader-pack/engine-types.ts";

test("clearQuarantine keeps the fallback until the rebuilt pack commits and draws", async t => {
  const r = recordingGL();
  let now = 1000, serial = 0;
  const tasks = new Map<number, { at: number; run: () => void }>();
  const enqueue = (delay: number, run: () => void) => {
    const id = ++serial;
    tasks.set(id, { at: now + delay, run });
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
    matchMedia: (query: string) => ({ matches: query.includes("min-width"), addEventListener() {} }),
    devicePixelRatio: 1,
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    performance: { now: () => now },
    requestAnimationFrame: (cb: (time: number) => void) => enqueue(1000 / 60, () => cb(now)),
    cancelAnimationFrame: (id: number) => tasks.delete(id),
    clearTimeout: (id: number) => tasks.delete(id),
    window: { setTimeout: (cb: () => void, delay: number) => enqueue(delay, cb) },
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
  const fallbacks: boolean[] = [];
  stage = mount({ bay: bay as never, canvas: canvas as never,
    fallback: enabled => { fallbacks.push(enabled); }, isIdle: () => true, activity() {} }, null);
  stage.bind(list as never);
  const events: ShaderPackEngineEvent[] = [];
  stage.onShaderPackEvent(event => events.push(event));
  const stats = () => (canvas as unknown as {
    __wsCompanionStageStats: { shaderPack: ShaderPackStats | null };
  }).__wsCompanionStageStats.shaderPack!;
  function advance(milliseconds: number) {
    const end = now + milliseconds;
    for (let guard = 0; ; guard++) {
      assert.ok(guard < 10000, "scheduler settles");
      const next = [...tasks].sort((a, b) => a[1].at - b[1].at)[0];
      if (!next || next[1].at > end) break;
      tasks.delete(next[0]); now = next[1].at; next[1].run();
    }
    now = end;
  }
  const source = pack({}, { "out.glsl": "precision highp float; out vec4 o; void main(){o=vec4(0.123457);}" });
  assert.equal((await stage.setShaderPack(source))?.ok, true);
  assert.equal(fallbacks.at(-1), false);
  const cycle = () => {
    canvas.dispatchEvent(new Event("webglcontextlost", { cancelable: true }));
    canvas.dispatchEvent(new Event("webglcontextrestored"));
  };
  cycle(); cycle();
  assert.equal(stats().quarantined, true);
  assert.equal(fallbacks.at(-1), true);

  r.options.failCompile = "0.123457";
  events.length = 0;
  stage.clearQuarantine();
  assert.equal(stats().quarantined, true, "a failed rebuild re-quarantines");
  assert.deepEqual(events.map(event => event.type), ["error"]);
  assert.equal(fallbacks.at(-1), true, "a failed rebuild keeps the fallback tint while nothing draws");
  const idle = stats().frames;
  advance(1000);
  assert.equal(stats().frames, idle, "a re-quarantined pack stays unscheduled");

  const next = pack({}, { "out.glsl": "precision highp float; out vec4 o; void main(){o=vec4(0.75);}" });
  next.rev = "next";
  events.length = 0;
  assert.equal((await stage.setShaderPack(next))?.ok, true);
  assert.deepEqual(events.map(event => event.type), ["committed"]);
  assert.equal(stats().quarantined, true, "quarantine survives a new revision");
  assert.equal(fallbacks.at(-1), true, "a revision committed under quarantine keeps the fallback");
  advance(1000);
  assert.equal(stats().frames, idle);

  r.options.failCompile = undefined;
  events.length = 0;
  stage.clearQuarantine();
  assert.equal(stats().quarantined, false);
  assert.equal(stats().rev, "next");
  assert.deepEqual(events.map(event => event.type), ["committed"]);
  assert.equal(fallbacks.at(-1), false, "the committed rebuild leaves the fallback");
  advance(1000);
  assert.ok(stats().frames > idle, "the rebuilt pack draws again");
});
