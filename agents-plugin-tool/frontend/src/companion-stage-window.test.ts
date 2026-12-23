import assert from "node:assert/strict";
import test from "node:test";
import { createRenderer, type Frame } from "./companion-stage/renderer.ts";
import { createStageSky, stageLighting } from "./companion-stage/sky-adapter.ts";
import { evaluateRuntimeBlend } from "./scenery/runtime-blend.ts";
import { palette } from "./companion-stage/palette.ts";
import { mount, type StageScene } from "./companion-stage-window.ts";
import type { ShaderPackStats, ShaderPackPose, ShaderPackEngineEvent } from "./shader-pack/engine-types.ts";
import { pack } from "./shader-pack/testing/engine-fixtures.ts";
import { recordingGL } from "./shader-pack/testing/recording-gl.ts";
import { recordingSkyGL } from "./shader-pack/testing/sky-gl.ts";
import { projection, type WindowMode } from "./companion-stage/window-geometry.ts";

type GLCall = { name: string; args: unknown[]; program: object | null; depth: boolean };
function stageGL(overrides: Record<string, (...args: never[]) => unknown> = {}) {
  const enums = new Map<string, number>();
  const calls: GLCall[] = [];
  const sources = new Map<object, string>(), uniforms = new Map<object, string[]>();
  const live = new Map<string, Set<object>>();
  let current: object | null = null;
  let depth = false;
  const gl = new Proxy({} as WebGL2RenderingContext, {
    get(_target, key: string) {
      if (key === "canvas") return { addEventListener() {}, removeEventListener() {} };
      if (/^[A-Z_0-9]+$/.test(key)) {
        if (!enums.has(key)) enums.set(key, enums.size + 1);
        return enums.get(key);
      }
      return (...args: unknown[]) => {
        if (key === "enable" && args[0] === enums.get("DEPTH_TEST")) depth = true;
        if (key === "disable" && args[0] === enums.get("DEPTH_TEST")) depth = false;
        calls.push({ name: key, args, program: current, depth });
        if (overrides[key]) return overrides[key](...args as never[]);
        if (key === "isContextLost" || key === "isEnabled") return false;
        if (key === "getExtension") return { loseContext() {} };
        if (key === "getParameter") return args[0] === enums.get("VIEWPORT") || args[0] === enums.get("SCISSOR_BOX")
          ? [0, 0, 300, 200] : args[0] === enums.get("COLOR_WRITEMASK") ? [true, true, true, true] : 0;
        if (key === "shaderSource") sources.set(args[0] as object, args[1] as string);
        if (key === "attachShader") {
          const p = args[0] as object;
          const names = [...sources.get(args[1] as object)!.matchAll(/uniform(?:\s+(?:highp|mediump|lowp))?\s+\w+\s+(\w+)/g)].map(m => m[1]!);
          uniforms.set(p, [...new Set([...(uniforms.get(p) ?? []), ...names])]);
        }
        if (key === "getProgramParameter") return args[1] === enums.get("ACTIVE_UNIFORMS") ? uniforms.get(args[0] as object)?.length ?? 0 : true;
        if (key === "getActiveUniform") return { name: uniforms.get(args[0] as object)![args[1] as number] };
        if (key === "getShaderParameter") return true;
        if (key === "checkFramebufferStatus") return enums.get("FRAMEBUFFER_COMPLETE");
        if (key.startsWith("create")) {
          const type = key.slice(6), value = {};
          if (!live.has(type)) live.set(type, new Set());
          live.get(type)!.add(value);
          return value;
        }
        if (key.startsWith("delete")) live.get(key.slice(6))?.delete(args[0] as object);
        if (key === "getUniformLocation") return args[1];
        if (key === "useProgram") current = args[0] as object | null;
        return undefined;
      };
    },
  });
  void gl.FRAMEBUFFER_COMPLETE;
  return { gl, calls, live, sources };
}

// Drives the real mount() frame loop on virtual time. rAF fires on rounded 60 Hz
// boundaries like a browser; a Proxy GL context counts draws through uTime.
function harness(idle: boolean, hz = 60, preset: StageScene = "earth", config: { bind?: boolean; gl?: WebGL2RenderingContext; reduced?: boolean; onVisibility?: (visible: boolean) => void; activity?: () => void } = {}) {
  let now = 1000, id = 0;
  const tasks = new Map<number, { at: number; run: (timestamp?: number) => void }>();
  const frames = new Set<number>();
  const times: number[] = [];
  let uniformCalls = 0;
  const fake = stageGL({
    uniform1f: (loc: string, value: number) => {
      if (loc !== "uTime") return;
      uniformCalls++;
      times.push(value);
    },
  });
  let contexts = 0;
  const drawLog: { name: string; framebuffer: unknown }[] = [];
  let drawFramebuffer: unknown = null, readFramebuffer: unknown = null;
  const drawNames = new Set(["drawArrays", "drawArraysInstanced", "drawElements", "drawElementsInstanced"]);
  function glConstant(target: object, name: string): number | undefined {
    try {
      const value = Reflect.get(target, name);
      return typeof value === "number" ? value : undefined;
    } catch { return undefined; }
  }
  function trackedGL(source: WebGL2RenderingContext): WebGL2RenderingContext {
    return new Proxy(source, {
      get(target, key) {
        if (key === "bindFramebuffer") return (targetFb: number, fb: unknown) => {
          const both = glConstant(target, "FRAMEBUFFER");
          const draw = glConstant(target, "DRAW_FRAMEBUFFER");
          const read = glConstant(target, "READ_FRAMEBUFFER");
          if (targetFb === both) { drawFramebuffer = fb; readFramebuffer = fb; }
          else if (targetFb === draw) drawFramebuffer = fb;
          else if (targetFb === read) readFramebuffer = fb;
          return Reflect.apply(Reflect.get(target, "bindFramebuffer") as (...args: unknown[]) => unknown, target, [targetFb, fb]);
        };
        if (key === "getParameter") return (p: number) => {
          const both = glConstant(target, "FRAMEBUFFER_BINDING");
          const draw = glConstant(target, "DRAW_FRAMEBUFFER_BINDING");
          const read = glConstant(target, "READ_FRAMEBUFFER_BINDING");
          if ((both !== undefined && p === both) || (draw !== undefined && p === draw)) return drawFramebuffer;
          if (read !== undefined && p === read) return readFramebuffer;
          return Reflect.apply(Reflect.get(target, "getParameter") as (...args: unknown[]) => unknown, target, [p]);
        };
        if (typeof key === "string" && drawNames.has(key)) return (...args: unknown[]) => {
          drawLog.push({ name: key, framebuffer: drawFramebuffer });
          return Reflect.apply(Reflect.get(target, key) as (...args: unknown[]) => unknown, target, args);
        };
        const value = Reflect.get(target, key);
        return typeof value === "function" ? value.bind(target) : value;
      },
    }) as WebGL2RenderingContext;
  }
  const gl = trackedGL(config.gl ?? fake.gl);
  const listRect = { top: 0, bottom: 200, width: 300, height: 200 };
  const bayRect = { top: 0, bottom: 200, width: 300, height: 200 };
  const listListeners: Record<string, ((event?: unknown) => void)[]> = {};
  const list = {
    getBoundingClientRect: () => listRect, clientHeight: 200, scrollHeight: 200, scrollTop: 0,
    addEventListener(type: string, fn: (event?: unknown) => void) { (listListeners[type] ??= []).push(fn); },
    removeEventListener(type: string, fn: (event?: unknown) => void) { listListeners[type] = (listListeners[type] ?? []).filter(x => x !== fn); },
  };
  const docListeners = new Map<string, { fn: (event?: unknown) => void; options?: unknown }[]>();
  function addDocListener(type: string, fn: (event?: unknown) => void, options?: unknown) {
    const entry = { fn, options };
    const current = docListeners.get(type) ?? [];
    current.push(entry);
    docListeners.set(type, current);
    const signal = options && typeof options === "object" && "signal" in options
      ? (options as { signal?: AbortSignal }).signal : undefined;
    if (signal) {
      const remove = () => {
        const list = docListeners.get(type);
        if (list) docListeners.set(type, list.filter(item => item !== entry));
      };
      if (signal.aborted) remove();
      else signal.addEventListener("abort", remove, { once: true });
    }
  }
  function removeDocListener(type: string, fn: (event?: unknown) => void) {
    const list = docListeners.get(type);
    if (list) docListeners.set(type, list.filter(item => item.fn !== fn));
  }
  let railOpen = false, wideMatches = true;
  const doc = {
    hidden: false,
    documentElement: { classList: { contains: (c: string) => c === "rail-open" && railOpen } },
    addEventListener: addDocListener,
    removeEventListener: removeDocListener,
  };
  const bay = { ownerDocument: doc, getBoundingClientRect: () => bayRect };
  const canvas = Object.assign(new EventTarget(), { width: 0, height: 0, getContext: () => { contexts++; return gl; } });
  const fallbacks: boolean[] = [];
  const visibilityEvents: boolean[] = [];
  const enqueue = (at: number, run: (timestamp?: number) => void) => {
    const key = ++id; tasks.set(key, { at, run }); return key;
  };
  const stubs = {
    matchMedia: (query: string) => ({ get matches() { return query.includes("min-width") ? wideMatches : !!config.reduced; }, addEventListener() {} }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    devicePixelRatio: 1,
    requestAnimationFrame: (cb: (t: number) => void) => {
      const key = enqueue((Math.floor(now / (1000 / hz) + 1e-7) + 1) * (1000 / hz),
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
  function restore() {
    for (const [name, descriptor] of saved) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else delete (globalThis as Record<string, unknown>)[name];
    }
    saved.clear();
  }
  let idleNow = idle;
  let stage: ReturnType<typeof mount>;
  let passes = 0;
  let activityCalls = 0;
  try {
    stage = mount({
      bay: bay as never, canvas: canvas as never, fallback: enabled => fallbacks.push(enabled), isIdle: () => idleNow,
      activity: () => { activityCalls++; config.activity?.(); },
      onVisibility: v => { visibilityEvents.push(v); config.onVisibility?.(v); },
    }, preset);
    if (config.bind !== false) stage.bind(list as never);
    passes = uniformCalls;
    if (preset && config.bind !== false) assert.ok(passes > 0, "bind draws the first frame");
  } catch (error) {
    restore();
    throw error;
  }
  function advance(milliseconds: number) {
    const end = now + milliseconds;
    for (;;) {
      const next = [...tasks].sort((a, b) => a[1].at - b[1].at)[0];
      if (!next || next[1].at > end) break;
      // A task overdue after a stall fires at the stalled time; the clock never runs backward.
      tasks.delete(next[0]); frames.delete(next[0]); now = Math.max(now, next[1].at); next[1].run();
    }
    now = Math.max(now, end);
  }
  return {
    advance, stage, fake, visibilityEvents, bayRect, list, canvas, fallbacks, doc,
    fireList(type: string) { for (const fn of [...(listListeners[type] ?? [])]) fn({}); },
    fireDoc(type: string) { for (const entry of [...(docListeners.get(type) ?? [])]) entry.fn({}); },
    docListenerCount: (type: string) => docListeners.get(type)?.length ?? 0,
    activity: () => activityCalls,
    fboDraws: () => drawLog.filter(entry => entry.framebuffer !== null && entry.framebuffer !== undefined).length,
    screenDraws: () => drawLog.filter(entry => entry.framebuffer === null).length,
    get contexts() { return contexts; },
    pose: (pose: ShaderPackPose | null) => (canvas as unknown as { __wsShaderPackPose: (pose: ShaderPackPose | null) => void }).__wsShaderPackPose(pose),
    setNarrowRail: (narrow: boolean, open: boolean) => { wideMatches = !narrow; railOpen = open; stage.refresh(); },
    stats: () => (canvas as unknown as { __wsCompanionStageStats: { frames: number; fpsMode: number; ambientPaused: boolean; preset: string | null; profileKey: string | null; weatherActive: boolean; pack: { id: string; layer: string; rev: string } | null; shaderPack: ShaderPackStats | null } }).__wsCompanionStageStats,
    pending: () => ({ timers: tasks.size - frames.size, frames: frames.size }),
    stop: () => stage.bind(null),
    refresh: () => stage.refresh(true),
    draws: () => (canvas as unknown as { __wsCompanionStageStats: { frames: number } }).__wsCompanionStageStats.frames,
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
      if (saved.size) try { stage.dispose(); } finally { restore(); }
    },
  };
}

test("stage window holds ~30 fps active and ~6 fps idle on rounded 60/120Hz timestamps", () => {
  for (const hz of [60, 120]) {
    for (const idle of [false, true]) {
      const h = harness(idle, hz);
      try {
        h.advance(10000);
        const expected = idle ? 60 : 300;
        assert.ok(Math.abs(h.draws() - expected) <= 2, `${hz}Hz idle=${idle}: ${h.draws()}`);
      } finally { h.dispose(); }
    }
  }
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
  const before = h.draws();
  // The overdue frame fires at the stalled timestamp; the clock never moves backward.
  h.advance(17);
  assert.equal(h.draws() - before, 1, "one draw for the stalled frame, no catch-up burst");
  const times = h.frameTimes();
  const dts = times.slice(1).map((time, i) => time - times[i]!);
  assert.ok(dts.every(dt => dt >= 0 && dt <= 0.2 + 1e-9), `dts ${dts}`);
  assert.ok(Math.abs(dts[dts.length - 1]! - 0.2) < 1e-9, `stall dt clamped to 0.2, got ${dts[dts.length - 1]}`);
  h.advance(1000);
  assert.ok(h.draws() - before >= 29, "cadence resumes after the stall");
});

type Rect = { top: number; bottom: number; height: number; width: number };
const rect = (top: number, bottom: number, width = 300): Rect => ({ top, bottom, height: bottom - top, width });

// Synchronous geometry harness: refresh draws immediately, so uWin/uProjection and
// observer roots are read without advancing any clock.
function modes(mode: WindowMode | undefined, { bind = true } = {}) {
  let contexts = 0;
  const uniforms: Record<string, number[]> = {};
  const { gl } = stageGL({
    uniform4f: (loc: string, ...value: number[]) => { uniforms[loc] = value; },
  });
  class Box extends EventTarget {
    box = rect(0, 900);
    clientHeight = 900; scrollHeight = 900; scrollTop = 0;
    getBoundingClientRect() { return this.box; }
  }
  const doc = { hidden: false, documentElement: { classList: { contains: () => false } }, addEventListener() {} };
  const panel = new Box(), list = new Box();
  const bay = Object.assign(new Box(), { ownerDocument: doc, parentElement: panel as Box | null });
  bay.box = rect(580, 900);
  const canvas = { width: 0, height: 0, getContext: () => { contexts++; return gl; }, addEventListener() {} };
  const observers: { root: unknown; disconnected: boolean }[] = [];
  let id = 0, frameTime = 2000;
  const queue = new Map<number, (t: number) => void>();
  const stubs = {
    matchMedia: (query: string) => ({ matches: query.includes("min-width"), addEventListener() {} }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class {
      record: { root: unknown; disconnected: boolean };
      constructor(_f: unknown, options: { root: unknown }) { this.record = { root: options.root, disconnected: false }; observers.push(this.record); }
      observe() {} disconnect() { this.record.disconnected = true; }
    },
    devicePixelRatio: 1,
    requestAnimationFrame: (cb: (t: number) => void) => { queue.set(++id, cb); return id; },
    cancelAnimationFrame: (key: number) => { queue.delete(key); }, clearTimeout() {},
    window: { setTimeout: () => ++id },
    performance: { now: () => 1000 },
  };
  const saved = new Map<string, PropertyDescriptor | undefined>();
  for (const [name, value] of Object.entries(stubs)) {
    saved.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    Object.defineProperty(globalThis, name, { value, configurable: true, writable: true });
  }
  const stage = mount({ bay: bay as never, canvas: canvas as never, fallback() {}, isIdle: () => false, activity() {}, mode }, "meadow");
  if (bind) stage.bind(list as never);
  return {
    stage, panel, list, bay, observers, uniforms,
    get contexts() { return contexts; },
    live: () => observers.filter(o => !o.disconnected),
    // A scroll event only schedules one animation frame; `scroll` runs it, as the next browser frame would.
    scrollEvent(top: number) { list.scrollTop = top; list.dispatchEvent(new Event("scroll")); },
    get pendingFrames() { return queue.size; },
    flush() {
      frameTime += 20;
      for (const [key, cb] of [...queue]) { queue.delete(key); cb(frameTime); }
    },
    scroll(top: number) { this.scrollEvent(top); this.flush(); },
    dispose() {
      try { stage.dispose(); } finally {
        for (const [name, descriptor] of saved) {
          if (descriptor) Object.defineProperty(globalThis, name, descriptor);
          else delete (globalThis as Record<string, unknown>)[name];
        }
      }
    },
  };
}

// Each harness replaces the globals, so harnesses never overlap.
function within(h: ReturnType<typeof modes>, run: () => void) {
  try { run(); } finally { h.dispose(); }
}

test("pinned modes drive uWin.w over the full scroll range and keep the horizon framed", () => {
  for (const mode of ["scene-front", "menu-slot", "menu-full"] as const) {
    const h = modes(mode);
    within(h, () => {
      h.bay.box = mode === "menu-full" ? rect(0, 900) : rect(580, 900);
      h.list.scrollHeight = 1700;
      const ph = 300 / 1.25; // pinned tall panes keep the 1.25 dock's horizontal span
      for (const [top, elevation] of [[800, 0], [600, 0.25], [400, 0.5], [0, 1], [-30, 1], [830, 0], [400, 0.5]] as const) {
        h.scroll(top);
        assert.deepEqual(h.uniforms.uWin, [300, ph, 0, elevation], `${mode} scrollTop ${top}`);
        assert.deepEqual(h.uniforms.uProjection, projection(300, h.bay.box.height, 300, ph, 0), "projection uses a zero offset");
      }
      h.list.scrollHeight = 900;
      h.scroll(0);
      assert.deepEqual(h.uniforms.uWin, [300, ph, 0, 0], "a list without overflow stays at elevation 0");
    });
  }
});

test("the inline bottom window keeps the legacy aperture curve and horizon offset", () => {
  for (const mode of [undefined, "bottom"] as const) {
    const h = modes(mode);
    within(h, () => {
      h.list.scrollHeight = 1700;
      for (const [top, distance, elevation] of [[800, 0, 0], [640, 160, 0.5], [400, 400, 1]] as const) {
        h.scroll(top);
        assert.deepEqual(h.uniforms.uWin, [300, 320, distance, elevation]);
        assert.deepEqual(h.uniforms.uProjection, projection(300, 320, 300, 320, distance));
      }
    });
  }
});

test("a burst of scroll events schedules one animation frame and draws the latest altitude once", () => {
  const h = modes("menu-slot");
  within(h, () => {
    h.list.scrollHeight = 1700;
    h.flush();
    let draws = 0;
    const before = h.uniforms.uWin;
    for (let top = 800; top >= 400; top -= 4) { h.scrollEvent(top); draws++; }
    assert.ok(draws > 90, "a long burst");
    assert.equal(h.pendingFrames, 1, "one frame for the whole burst");
    assert.equal(h.uniforms.uWin, before, "no synchronous draw from scroll events");
    h.flush();
    assert.deepEqual(h.uniforms.uWin, [300, 300 / 1.25, 0, 0.5], "the frame reads the latest scrollTop");
    assert.equal(h.pendingFrames <= 1, true);
  });
});

test("pinned modes clip against the bay's panel, so a bay outside the list still renders", () => {
  // The list ends at 500 while the pinned bay covers 580-900 of the panel.
  const shrink = (h: ReturnType<typeof modes>) => {
    h.list.box = rect(0, 500); h.list.clientHeight = 500; h.list.scrollHeight = 1300; h.list.scrollTop = 400;
  };
  const fixedBay = modes("menu-slot", { bind: false });
  within(fixedBay, () => {
    shrink(fixedBay);
    fixedBay.stage.bind(fixedBay.list as never);
    assert.deepEqual(fixedBay.uniforms.uWin, [300, 240, 0, 0.5]);
    assert.equal(fixedBay.observers[0]!.root, fixedBay.panel);
  });
  const fullRail = modes("menu-full", { bind: false });
  within(fullRail, () => {
    shrink(fullRail);
    fullRail.bay.box = rect(0, 900);
    fullRail.stage.bind(fullRail.list as never);
    assert.deepEqual(fullRail.uniforms.uWin, [300, 240, 0, 0.5]);
    assert.equal(fullRail.observers[0]!.root, fullRail.panel);
  });
  const inline = modes("bottom", { bind: false });
  within(inline, () => {
    shrink(inline);
    inline.stage.bind(inline.list as never);
    assert.equal(inline.uniforms.uWin, undefined, "the inline window is scrolled out of view");
    inline.bay.parentElement = null;
    inline.stage.setOptions({ mode: "scene-front" });
    assert.equal(inline.uniforms.uWin, undefined, "without a panel the list remains the clip host");
    assert.equal(inline.live()[0]!.root, inline.list);
  });
});

test("crossing inline and pinned modes rebuilds the observer; pinned-to-pinned keeps it and the context", () => {
  const h = modes("bottom");
  within(h, () => {
    assert.deepEqual(h.live().map(o => o.root), [h.list]);
    h.stage.setOptions({ mode: "bottom" });
    h.stage.setOptions({});
    assert.equal(h.observers.length, 1, "an unchanged mode is a no-op");
    h.stage.setOptions({ mode: "scene-front" });
    assert.equal(h.observers.length, 2);
    assert.deepEqual(h.live().map(o => o.root), [h.panel]);
    h.list.scrollHeight = 1700; h.list.scrollTop = 400;
    for (const mode of ["menu-slot", "menu-full", "scene-front"] as const) {
      h.stage.setOptions({ mode });
      assert.equal(h.observers.length, 2, `${mode} reuses the panel observer`);
    }
    assert.deepEqual(h.uniforms.uWin, [300, 240, 0, 0.5]);
    h.stage.setOptions({ mode: "bottom" });
    assert.deepEqual(h.live().map(o => o.root), [h.list]);
    assert.deepEqual(h.uniforms.uWin, [300, 320, 400, 1]);
    h.scroll(800);
    assert.deepEqual(h.uniforms.uWin, [300, 320, 0, 0], "the rebound list still drives scroll");
    assert.equal(h.contexts, 1, "mode switches never re-create the GL context");
  });
});

test("mode changes before bind or after dispose are safe", () => {
  const h = modes("bottom", { bind: false });
  within(h, () => {
    h.stage.setOptions({ mode: "menu-full" });
    assert.equal(h.observers.length, 0);
    h.stage.bind(h.list as never);
    assert.deepEqual(h.live().map(o => o.root), [h.panel]);
    h.stage.dispose();
    h.stage.setOptions({ mode: "bottom" });
    assert.equal(h.observers.length, 1);
  });
});


test("stage sleeps until the remaining interval then queues one frame and cancels either phase", () => {
  for (const phase of ["timer", "frame"]) {
    const h = harness(false);
    try {
      assert.deepEqual(h.pending(), { timers: 1, frames: 0 });
      h.advance(30);
      assert.equal(h.draws(), 1);
      assert.deepEqual(h.pending(), { timers: 1, frames: 0 });
      if (phase === "frame") { h.waitForFrame(); assert.deepEqual(h.pending(), { timers: 0, frames: 1 }); }
      h.stop();
      assert.deepEqual(h.pending(), { timers: 0, frames: 0 });
      h.advance(1000);
      assert.equal(h.draws(), 1);
    } finally { h.dispose(); }
  }
});

test("stage disposal cancels timer and frame and blocks later refresh", () => {
  for (const phase of ["timer", "frame"]) {
    const h = harness(false);
    if (phase === "frame") h.waitForFrame();
    h.dispose();
    assert.deepEqual(h.pending(), { timers: 0, frames: 0 });
    h.refresh();
    h.advance(1000);
    assert.equal(h.draws(), 1);
    assert.deepEqual(h.pending(), { timers: 0, frames: 0 });
  }
});


const sampleFrame = (): Frame => ({
  w: 240, h: 280, dpr: 1, y: 0, rows: 280, win: [240, 280, 0, 0],
  projection: projection(240, 280, 240, 280, 0), time: 1, timeOfDay: 12, tp: palette(12),
});

test("scene switches release four atmospheric targets plus cirrus or all four banks", () => {
  const fake = stageGL(), sky = createStageSky(fake.gl);
  const weather = { weather: "snow", season: "winter", tod: "blue", seed: 817 } as const;
  const runtime = evaluateRuntimeBlend(new Date(2024, 0, 15, 22), 0, weather);
  sky.applyWeatherState(weather);
  sky.setRuntimeBlend(runtime);
  for (const preset of ["cloud", "ocean", "meadow", "city", "forest", "cloud", "earth", "ocean"] as const) {
    sky.setPreset(preset);
    if (preset === "earth") {
      assert.equal(sky.update(1), null);
      assert.equal(fake.live.get("Texture")?.size ?? 0, 0);
      assert.equal(fake.live.get("Framebuffer")?.size ?? 0, 0);
      continue;
    }
    const e = sky.update(1)!;
    assert.equal(e.profileId, "rail-compact");
    assert.deepEqual(e.enabledLayers, preset === "cloud" ? ["cirrus"] : ["cirrus", "hero", "bank", "near", "shadow"]);
    assert.equal(fake.live.get("Framebuffer")?.size, 4 + (preset === "cloud" ? 3 : 12));
    assert.equal(sky.getPrecipCount(), 900);
    assert.equal(e.seed, 817);
    assert.equal(e.precipType, 2);
    assert.equal(e.nightFactor, 1);
    assert.ok(e.snowCover > 0);
    assert.deepEqual(stageLighting(e).sunDir, [e.sunDir[0], e.sunDir[1], -e.sunDir[2]]);
    assert.deepEqual(stageLighting(e).moonDir, [e.moonDir[0], e.moonDir[1], -e.moonDir[2]]);
    assert.deepEqual(stageLighting(e).keyDir, [e.keyDir[0], e.keyDir[1], -e.keyDir[2]]);
  }
  sky.applyWeatherState(null);
  sky.setRuntimeBlend(evaluateRuntimeBlend(new Date(2024, 6, 15, 12), 0, null));
  assert.equal(sky.update(2)!.precipType, 2, "the old weather stays until the new sky is completely baked");
  for (let i = 0; i < 1000 && sky.isTransitioning(); i++) sky.update(2 + i / 30);
  const fallback = sky.update(40)!;
  assert.equal(fallback.weather, "partly_cloudy");
  assert.equal(fallback.precipType, 0);
  assert.deepEqual(fallback.seasonTint, evaluateRuntimeBlend(new Date(2024, 6, 15, 12), 0, null).seasonTintRgb);
  sky.dispose();
  for (const [kind, objects] of fake.live) assert.equal(objects.size, 0, kind);
});

test("excluded presets allocate no sky resources and keep the palette lighting uploads", () => {
  for (const preset of ["earth"] as const) {
    const fake = stageGL(), renderer = createRenderer(fake.gl), frame = sampleFrame();
    renderer.applyWeatherState({ weather: "snow", season: "winter" });
    renderer.render(preset, frame);
    assert.equal(fake.live.get("Texture")?.size ?? 0, 0);
    assert.equal(renderer.getProfileKey(), null);
    assert.equal(renderer.needsActiveCadence(), false);
    const last = fake.calls.filter(c => c.name === "uniform3f" && c.args[0] === "uSunDir").at(-1)!;
    assert.deepEqual(last.args.slice(1), frame.tp.sunDir);
    assert.ok([...fake.sources.values()].every(source => !source.includes("sampleBakedSkyRGBA")));
    renderer.dispose();
    for (const [kind, objects] of fake.live) assert.equal(objects.size, 0, kind);
  }
});

test("Left base samplers keep scenery directions while mesh lighting flips Z; rain uses scene depth and never runs above the deck", () => {
  for (const preset of ["ocean", "meadow", "city", "forest", "cloud"] as const) {
    const fake = stageGL(), renderer = createRenderer(fake.gl);
    const blend = evaluateRuntimeBlend(new Date(2024, 6, 15, 12), 0, { weather: "rain" });
    renderer.applyWeatherState({ ...blend.weatherState, seed: blend.seed });
    renderer.setRuntimeBlend(blend);
    renderer.render(preset, sampleFrame());
    const bakedPrograms = new Set(fake.calls.filter(c => c.name === "uniform1i" && c.args[0] === "uCloudLayer0").map(c => c.program));
    assert.equal(bakedPrograms.size, 1);
    for (const c of fake.calls.filter(c => bakedPrograms.has(c.program) && (c.args[0] === "uSunDir" || c.args[0] === "uMoonDir"))) {
      assert.notEqual(c.name, "uniform3f", "Left must never overwrite sampler direction uniforms");
    }
    for (const source of fake.sources.values()) {
      const uniforms = [...source.matchAll(/uniform(?:\s+(?:highp|mediump|lowp))?\s+\w+\s+(\w+)/g)].map(m => m[1]);
      assert.equal(new Set(uniforms).size, uniforms.length, "no duplicate uniform declarations");
      if (source.includes("sampleStageSkyLinear")) {
        assert.match(source, /sampleBakedSkyRGBA\(vec3\(rd.x, rd.y, -rd.z\)\)/);
        assert.doesNotMatch(source, /skyGrade\(col\)|skyGrade\(hdr\)/);
      }
    }
    const precipitation = fake.calls.filter(c => c.name === "drawArraysInstanced" && c.args[3] === 900);
    assert.equal(precipitation.length, preset === "cloud" ? 0 : 1);
    if (preset !== "cloud") assert.equal(precipitation[0]!.depth, preset !== "ocean");
    if (preset === "meadow" || preset === "city" || preset === "forest") {
      const coreDir = fake.calls.find(c => c.name === "uniform3fv" && c.args[0] === "uSunDir")!.args[1] as number[];
      const meshDir = fake.calls.find(c => c.name === "uniform3f" && c.args[0] === "uSunDir")!.args.slice(1);
      assert.deepEqual(meshDir, [coreDir[0], coreDir[1], -coreDir[2]!]);
    }
    renderer.dispose();
    for (const [kind, objects] of fake.live) assert.equal(objects.size, 0, kind);
  }
});

test("mounted terrestrial stage blends calendar seasons with null weather and keeps 30 fps for transitions and precipitation", () => {
  const originalNow = Date.now;
  Date.now = () => new Date(2024, 0, 15, 12).getTime();
  const h = harness(true, 60, "meadow");
  try {
    const expected = evaluateRuntimeBlend(new Date(Date.now()), 0, null);
    const tint = () => h.fake.calls.filter(c => c.name === "uniform4f" && c.args[0] === "uSeasonTint").at(-1)!.args.slice(1, 4);
    assert.deepEqual(tint(), expected.seasonTintRgb);
    assert.equal(h.stats().weatherActive, false);
    assert.equal(h.stats().profileKey, "ground");
    assert.equal(h.stats().fpsMode, 30, "initial burst bake holds cadence");
    h.stage.applyWeatherState({ weather: "rain", season: "summer" });
    const start = h.draws();
    h.advance(10000);
    assert.ok(Math.abs(h.draws() - start - 300) <= 2);
    assert.equal(h.stats().fpsMode, 30);
    assert.equal(h.stats().weatherActive, true);
    h.stage.applyWeatherState(null);
    assert.equal(h.stats().weatherActive, false);
    h.advance(10000);
    assert.deepEqual(tint(), expected.seasonTintRgb, "the season returns with the crossfaded sky");
    h.stage.setPreset("earth");
    assert.equal(h.stats().profileKey, null);
    assert.equal(h.stats().fpsMode, 6);
    const stopped = h.draws();
    h.advance(10000);
    assert.ok(Math.abs(h.draws() - stopped - 60) <= 2);
    h.stage.setPreset("cloud");
    assert.equal(h.stats().profileKey, "cirrus");
    h.stage.setPreset("earth");
    assert.equal(h.stats().profileKey, null);
  } finally { h.dispose(); Date.now = originalNow; }
});

test("reduced motion finishes a requested sky at active cadence, then holds a still frame", () => {
  const originalNow = Date.now;
  Date.now = () => new Date(2024, 0, 15, 12).getTime();
  const h = harness(true, 60, "meadow", { reduced: true });
  try {
    const weather = () => h.fake.calls.filter(c => c.name === "uniform4f" && c.args[0] === "uAtmosphereExt").at(-1)!.args;
    h.advance(10000);
    const settled = h.draws();
    h.advance(20000);
    assert.equal(h.draws(), settled, "a settled sky draws nothing before the minute boundary");
    h.stage.applyWeatherState({ weather: "rain" });
    assert.equal(weather()[4], 0, "the request is not shown before it is baked");
    h.advance(10000);
    assert.equal(weather()[4], 1, "the baked rain sky replaces it without waiting for minute ticks");
    const done = h.draws();
    h.advance(20000);
    assert.equal(h.draws(), done, "visible precipitation alone does not animate under reduced motion");
  } finally { h.dispose(); Date.now = originalNow; }
});

test("onVisibility and isVisible track offscreen clipping, collapsed narrow rail, recovery and dispose", () => {
  const h = harness(false, 60, "ocean");
  try {
    assert.equal(h.stage.isVisible(), true);
    assert.deepEqual(h.visibilityEvents, [true]);
    // Bay scrolled below list viewport becomes invisible.
    h.bayRect.top = 250; h.bayRect.bottom = 450;
    h.stage.refresh();
    assert.equal(h.stage.isVisible(), false);
    assert.deepEqual(h.visibilityEvents, [true, false]);
    // Bay scrolled back in view becomes visible again.
    h.bayRect.top = 0; h.bayRect.bottom = 200;
    h.stage.refresh();
    assert.equal(h.stage.isVisible(), true);
    assert.deepEqual(h.visibilityEvents, [true, false, true]);
    // Collapsed narrow rail (not wide, no rail-open) hides the stage.
    h.setNarrowRail(true, false);
    assert.equal(h.stage.isVisible(), false);
    assert.deepEqual(h.visibilityEvents, [true, false, true, false]);
    // Opening the narrow rail restores visibility.
    h.setNarrowRail(true, true);
    assert.equal(h.stage.isVisible(), true);
    assert.deepEqual(h.visibilityEvents, [true, false, true, false, true]);
  } finally {
    h.dispose();
  }
  assert.equal(h.stage.isVisible(), false);
  assert.equal(h.visibilityEvents.at(-1), false);
});

function cameraPack() {
  return pack({ camera: { companionStage: { source: "screens", altitudeKnots: [[0, 0], [1, 1]] } },
    cadence: { activeWhen: "uAltitude > 0", activeFps: 30, idleFps: 6 } }, {
    "out.glsl": "#include <ws/env.glsl>\nout vec4 o; void main(){o=vec4(uAltitude+uSeason+uTime);}",
  });
}
function uniform(r: { calls: { name: string; args: unknown[] }[] }, name: string) {
  const call = r.calls.filter(c => c.name.startsWith("uniform") && (c.args[0] as { name?: string })?.name === name).at(-1);
  return call && /^uniform[234]f$/.test(call.name) ? call.args.slice(1) : call?.args[1];
}

test("pack mount waits for a visible render, applies only the latest queued source and hides fallback on commit", async () => {
  const r = recordingSkyGL(), h = harness(true, 60, null, { bind: false, gl: r.gl });
  try {
    const events: ShaderPackEngineEvent[] = [];
    const unsubscribe = h.stage.onShaderPackEvent(e => events.push(e));
    assert.equal(h.stats().shaderPack, null);
    const first = h.stage.setShaderPack(pack());
    const source = cameraPack(), second = h.stage.setShaderPack(source);
    assert.deepEqual(await first, { ok: false, superseded: true });
    assert.equal(h.contexts, 0);
    assert.equal(r.calls.length, 0, "deferred loads make no GL calls");
    h.bayRect.top = 300; h.bayRect.bottom = 500;
    h.stage.bind(h.list as never);
    assert.equal(h.contexts, 0, "binding an offscreen bay stays lazy");
    h.bayRect.top = 0; h.bayRect.bottom = 200;
    h.stage.refresh();
    assert.deepEqual(await second, { ok: true, id: source.id, layer: source.layer, rev: source.rev });
    assert.equal(h.contexts, 1);
    assert.deepEqual(h.fallbacks, [false]);
    assert.equal(h.stats().preset, null); assert.equal(h.stats().profileKey, null);
    assert.deepEqual(h.stats().pack, { id: source.id, layer: source.layer, rev: source.rev });
    assert.equal(h.stats().shaderPack?.rev, source.rev);
    assert.deepEqual(events.map(e => e.type), ["committed"]);
    h.stage.setPreset("earth");
    assert.equal(h.stats().preset, null, "setPreset is inert on a pack mount");
    unsubscribe();
    await h.stage.setShaderPack(null);
    assert.equal(h.stats().pack, null); assert.equal(h.stats().shaderPack?.id, null);
    assert.equal(events.length, 1);
  } finally { h.dispose(); }
});

test("first-load failure shows fallback; a failed reload retains the committed revision and keeps drawing", async () => {
  const r = recordingSkyGL(), h = harness(true, 60, null, { gl: r.gl });
  try {
    const events: ShaderPackEngineEvent[] = [];
    h.stage.onShaderPackEvent(e => events.push(e));
    r.options.failCompile = "FAIL";
    const bad = pack({}, { "out.glsl": "FAIL" }); bad.rev = "bad";
    assert.equal((await h.stage.setShaderPack(bad))?.ok, false);
    assert.equal(h.fallbacks.at(-1), true); assert.equal(h.stats().pack, null);
    const source = cameraPack();
    assert.equal((await h.stage.setShaderPack(source))?.ok, true);
    assert.equal(h.fallbacks.at(-1), false);
    assert.equal((await h.stage.setShaderPack(bad))?.ok, false);
    assert.equal(h.fallbacks.at(-1), false, "reload errors keep the previous scene visible");
    assert.equal(h.stats().pack?.rev, source.rev);
    const before = h.stats().shaderPack!.frames;
    h.advance(1000);
    assert.ok(h.stats().shaderPack!.frames > before);
    assert.deepEqual(events.map(e => e.type), ["error", "committed", "error"]);
    h.stage.clearQuarantine();
    assert.equal(h.stats().pack?.rev, source.rev, "rebuilding after a failed reload retains committed metadata");
  } finally { h.dispose(); }
});

test("quarantine shows fallback, cancels all scheduling and clearQuarantine rebuilds and resumes", async () => {
  const r = recordingSkyGL(), h = harness(true, 60, null, { gl: r.gl });
  try {
    const events: ShaderPackEngineEvent[] = [];
    h.stage.onShaderPackEvent(e => events.push(e));
    await h.stage.setShaderPack(cameraPack());
    const loss = () => h.canvas.dispatchEvent(new Event("webglcontextlost", { cancelable: true }));
    loss();
    assert.deepEqual(h.pending(), { timers: 0, frames: 0 });
    h.canvas.dispatchEvent(new Event("webglcontextrestored"));
    assert.equal(h.fallbacks.at(-1), false);
    loss(); h.canvas.dispatchEvent(new Event("webglcontextrestored"));
    assert.equal(h.stats().shaderPack?.quarantined, true);
    assert.equal(h.fallbacks.at(-1), true); assert.equal(h.stats().fpsMode, 0);
    assert.deepEqual(h.pending(), { timers: 0, frames: 0 });
    const before = h.draws(); h.advance(2000); h.refresh();
    assert.equal(h.draws(), before);
    assert.ok(events.some(e => e.type === "quarantine" && e.reason === "context-loss"));
    h.stage.clearQuarantine();
    assert.equal(h.stats().shaderPack?.quarantined, false);
    assert.equal(h.fallbacks.at(-1), false);
    h.advance(1000); assert.ok(h.draws() > before);
  } finally { h.dispose(); }
});

test("pack cadence holds 30 fps when active and 6 when idle and dry; pending loads remain active", async () => {
  const r = recordingGL({ parallel: true }), h = harness(true, 60, null, { gl: r.gl });
  try {
    const events: ShaderPackEngineEvent[] = [];
    h.stage.onShaderPackEvent(e => events.push(e));
    const first = h.stage.setShaderPack(cameraPack());
    assert.equal(h.stats().shaderPack?.pending, true);
    assert.equal(h.stats().fpsMode, 30);
    const next = cameraPack(); next.rev = "two";
    const second = h.stage.setShaderPack(next);
    assert.deepEqual(await first, { ok: false, superseded: true });
    r.parallelComplete = true; h.advance(100);
    assert.equal((await second)?.ok, true);
    assert.equal(h.stats().fpsMode, 6);
    let before = h.draws(); h.advance(10000);
    assert.ok(Math.abs(h.draws() - before - 60) <= 2);
    h.pose({ elevation: .5 });
    assert.equal(h.stats().fpsMode, 30);
    before = h.draws(); h.advance(10000);
    assert.ok(Math.abs(h.draws() - before - 300) <= 2);
    assert.ok(events.some(e => e.type === "quality"), "governor events reach overlay subscribers");
    h.pose(null); h.setIdle(false); h.refresh();
    assert.equal(h.stats().fpsMode, 30, "host activity still wakes a dry pack");
  } finally { h.dispose(); }
});

test("pack camera reads CSS scroll distance, range and aperture; pinned uses panorama-limited win height", async () => {
  const r = recordingSkyGL(), h = harness(true, 60, null, { gl: r.gl });
  try {
    h.list.scrollHeight = 1200; h.list.scrollTop = 900;
    await h.stage.setShaderPack(cameraPack());
    assert.deepEqual(uniform(r, "uScroll"), [Math.fround(.1), .5, 0, 100]);
    assert.deepEqual(uniform(r, "uWin"), [300, 200, 0, .5]);
    assert.deepEqual(uniform(r, "uResolution"), [300, 200]);
    const compat = cameraPack();
    compat.text["out.glsl"] = "#include <ws/stage-compat.glsl>\nout vec4 o; void main(){o=vec4(1);}";
    await h.stage.setShaderPack(compat);
    assert.deepEqual(uniform(r, "uProjection"), [1.6, 2.4, 0, 184 / 200 - 1]);
    h.bayRect.height = 600; h.bayRect.bottom = 600;
    h.stage.setOptions({ mode: "scene-front" });
    const scroll = uniform(r, "uScroll") as number[];
    assert.equal(scroll[0], Math.fround(.1));
    assert.equal(scroll[1], Math.fround(100 / 240));
    assert.equal(scroll[3], 0);
    assert.deepEqual(uniform(r, "uWin"), [300, 240, 0, Math.fround(.1)]);
    assert.ok(r.calls.some(c => c.name === "scissor" && c.args[1] === 400 && c.args[3] === 200));
  } finally { h.dispose(); }
});

test("pack weather runs only for declared sky or precipitation and season follows payload or local calendar", async () => {
  const savedNow = Date.now;
  Date.now = () => new Date(2024, 0, 15, 12).getTime();
  const r = recordingSkyGL(), h = harness(true, 60, null, { gl: r.gl });
  try {
    await h.stage.setShaderPack(cameraPack());
    const textures = r.calls.filter(c => c.name === "createTexture").length;
    h.stage.applyWeatherState({ weather: "rain", season: "summer", seed: 817 });
    assert.equal(h.stats().weatherActive, false);
    assert.equal(uniform(r, "uSeason"), 1);
    assert.equal(r.calls.filter(c => c.name === "createTexture").length, textures);
    for (const type of ["ws-sky", "ws-precip"] as const) {
      const source = cameraPack(); source.rev = type;
      source.manifest.passes.unshift(type === "ws-sky"
        ? { id: "weather", type, profile: "rail-compact", layers: "ground" }
        : { id: "weather", type, target: "screen" });
      if (type === "ws-precip") source.manifest.passes.unshift({ id: "sky", type: "ws-sky", profile: "rail-compact", layers: "ground" });
      source.manifestText = JSON.stringify(source.manifest);
      const outcome = await h.stage.setShaderPack(source);
      assert.equal(outcome?.ok, true, JSON.stringify(outcome));
      assert.equal(h.stats().weatherActive, true);
      assert.equal(uniform(r, "uSeason"), 1);
      const weather = uniform(r, "uWeather") as number[];
      assert.ok(weather[0]! > 0, "the retained rain payload reaches the newly selected sky");
      assert.equal(weather[1], 0);
    }
    h.stage.applyWeatherState(null);
    assert.equal(h.stats().weatherActive, false);
    assert.equal(uniform(r, "uSeason"), 3);
  } finally { h.dispose(); Date.now = savedNow; }
});

test("capture pose holds time and altitude until release; reduced motion passes zero host time", async () => {
  for (const reduced of [false, true]) {
    const r = recordingSkyGL(), h = harness(true, 60, null, { gl: r.gl, reduced });
    try {
      h.pose({ elevation: .4, time: 12 });
      await h.stage.setShaderPack(cameraPack());
      assert.equal(uniform(r, "uTime"), 12); assert.equal(uniform(r, "uAltitude"), .4);
      h.advance(1000); h.refresh();
      assert.equal(uniform(r, "uTime"), 12);
      h.pose(null); h.advance(1000); h.refresh();
      assert.equal(uniform(r, "uAltitude"), 0);
      assert.equal(Number(uniform(r, "uTime")) > 0, !reduced);
    } finally { h.dispose(); }
  }
});

test("legacy mounts ignore the pack handle and capture hook and never construct an engine", async () => {
  const h = harness(true);
  try {
    const calls = h.fake.calls.length, draws = h.draws();
    assert.equal(await h.stage.setShaderPack(cameraPack()), null);
    h.pose({ elevation: .5, time: 10 }); h.pose(null); h.stage.clearQuarantine();
    assert.equal(h.fake.calls.length, calls); assert.equal(h.draws(), draws);
    assert.equal(h.stats().pack, null); assert.equal(h.stats().shaderPack, null);
    assert.ok(!h.fake.calls.some(c => c.name === "getExtension" && c.args[0] === "EXT_disjoint_timer_query_webgl2"));
  } finally { h.dispose(); }
});

test("pack capture clock also holds the runtime sky blend", async () => {
  const r = recordingSkyGL(), h = harness(true, 60, null, { gl: r.gl });
  try {
    const source = cameraPack();
    source.manifest.passes.unshift({ id: "sky", type: "ws-sky", profile: "rail-compact", layers: "ground" });
    source.manifestText = JSON.stringify(source.manifest);
    h.pose({ elevation: .4, time: 6 });
    await h.stage.setShaderPack(source);
    const wind = uniform(r, "uWindVec");
    h.advance(2000); h.stage.applyWeatherState(null); h.refresh();
    assert.deepEqual(uniform(r, "uWindVec"), wind);
    h.pose(null); h.advance(2000); h.stage.applyWeatherState(null); h.refresh();
    assert.notDeepEqual(uniform(r, "uWindVec"), wind);
  } finally { h.dispose(); }
});

test("overlay yield cancels stage callbacks and GL and resumes with one frame", () => {
  const h = harness(false, 60, "earth");
  try {
    h.advance(500);
    const calls = h.fake.calls.length, frames = h.stats().frames, visibility = h.visibilityEvents.length;
    h.stage.setOverlayYield(true);
    assert.equal(h.stats().fpsMode, 0);
    assert.equal(h.visibilityEvents.at(-1), false);
    assert.deepEqual(h.pending(), { timers: 0, frames: 0 });
    h.advance(2000);
    assert.equal(h.fake.calls.length, calls, "zero GL callbacks while yielded");
    assert.equal(h.stats().frames, frames, "zero draw callbacks while yielded");
    assert.equal(h.visibilityEvents.length, visibility + 1, "yield reports visibility once");
    h.stage.setOverlayYield(false);
    assert.equal(h.stats().frames, frames + 1, "close renders one immediate resume frame");
    assert.equal(h.stats().fpsMode, 30);
    h.advance(1000);
    assert.ok(h.stats().frames > frames + 1, "scheduling resumes after the single resume frame");
  } finally { h.dispose(); }
});

test("initial overlay yield suppresses the first GL frame until close", () => {
  const h = harness(false, 60, "earth", { bind: false });
  try {
    h.stage.setOverlayYield(true);
    const calls = h.fake.calls.length;
    h.stage.bind(h.list as never);
    h.advance(500);
    assert.equal(h.fake.calls.length, calls, "no GL work before or during initial yield");
    assert.equal(h.stats().frames, 0);
    assert.equal(h.stats().fpsMode, 0);
    assert.deepEqual(h.pending(), { timers: 0, frames: 0 });
    h.stage.setOverlayYield(false);
    assert.equal(h.stats().frames, 1);
    assert.ok(h.fake.calls.length > calls, "closing the initial yield renders the first frame");
  } finally { h.dispose(); }
});

function settleStageBursts(h: ReturnType<typeof harness>, limitMs = 30000) {
  let elapsed = 0;
  while (elapsed < limitMs && h.stats().fpsMode !== 6) {
    h.advance(100);
    elapsed += 100;
  }
  assert.equal(h.stats().fpsMode, 6, "initial sky bursts settle before input");
}

test("overlay yield resume absorbs synchronous null and cached weather into one render and one schedule", () => {
  const originalNow = Date.now;
  Date.now = () => new Date(2024, 6, 15, 12).getTime();
  const cached = { weather: "rain", season: "summer", seed: 817 } as const;
  let stageRef: ReturnType<typeof mount> | null = null;
  let visible = false, weatherOff: (() => void) | null = null, subscriptions = 0;
  const feed = {
    subscribe(listener: (snap: { adapted: typeof cached }) => void) {
      subscriptions++;
      listener({ adapted: cached });
      return () => { weatherOff = null; };
    },
  };
  function syncWeather() {
    if (!stageRef || !visible) {
      weatherOff?.();
      weatherOff = null;
      return;
    }
    if (weatherOff) return;
    stageRef.applyWeatherState(null);
    weatherOff = feed.subscribe(snap => stageRef!.applyWeatherState(snap.adapted));
  }
  const h = harness(false, 60, "cloud", {
    bind: false,
    onVisibility(next) { visible = next; syncWeather(); },
  });
  try {
    stageRef = h.stage;
    h.stage.bind(h.list as never);
    assert.equal(subscriptions, 1);
    assert.equal(h.stats().frames, 1, "initial bind renders once with the latest weather");
    assert.equal(h.stats().weatherActive, true);
    assert.equal(h.stats().profileKey, "cirrus");
    h.stage.setOverlayYield(true);
    assert.equal(visible, false);
    assert.equal(weatherOff, null, "overlay yield unsubscribes weather");
    h.advance(500);
    const frames = h.stats().frames, screen = h.screenDraws(), calls = h.fake.calls.length;
    h.stage.setOverlayYield(false);
    assert.equal(subscriptions, 2, "one resumed weather subscription");
    assert.equal(h.stats().frames, frames + 1, "exactly one immediate resume render");
    assert.equal(h.screenDraws(), screen + 1, "exactly one visible draw for the resumed cloud scene");
    assert.equal(h.stats().weatherActive, true, "latest cached weather is applied");
    const weather = h.fake.calls.slice(calls).filter(c => c.name === "uniform4f" && c.args[0] === "uWeatherEnv");
    assert.ok(weather.length > 0, "weather uniforms reach the resumed render");
    assert.ok(Number(weather.at(-1)!.args[3]) > 0, "cached rain weather reached the single render");
    assert.deepEqual(h.pending(), { timers: 1, frames: 0 }, "one resumed scheduler chain");
    const resumed = h.stats().frames;
    h.advance(1000);
    assert.ok(h.stats().frames - resumed >= 28, "cadence resumes normally after the resume frame");
    const pending = h.pending();
    assert.equal(pending.timers + pending.frames, 1, "still a single scheduler chain");
    const updateFrames = h.stats().frames;
    h.stage.applyWeatherState({ weather: "snow", season: "winter", seed: 817 });
    assert.equal(h.stats().frames, updateFrames + 1, "ordinary weather updates still render once");
    assert.equal(h.stats().profileKey, "cirrus", "the scene survives weather restoration");
    const snowCover = () => Number(h.fake.calls.filter(c => c.name === "uniform4f" && c.args[0] === "uWeatherEnv").at(-1)!.args[2]);
    assert.equal(snowCover(), 0, "the scene holds its weather while the next sky bakes off-screen");
    h.advance(6000);
    assert.ok(snowCover() > 0, "ordinary snow update reaches the scene");
  } finally { h.dispose(); Date.now = originalNow; }
});

test("keyboard, pointer, wheel and scroll input plus wake pause ambient bakes while legacy drawing continues", () => {
  const originalNow = Date.now;
  Date.now = () => new Date(2024, 0, 15, 12).getTime();
  const h = harness(true, 60, "meadow");
  let disposed = false;
  try {
    settleStageBursts(h);
    assert.equal(h.stats().profileKey, "ground", "meadow mounts a real SkyBase profile");
    h.setIdle(false);
    h.refresh();
    const baseFbo = h.fboDraws(), baseScreen = h.screenDraws();
    h.advance(1000);
    assert.ok(h.fboDraws() > baseFbo, "ambient sky bakes draw to offscreen targets");
    assert.ok(h.screenDraws() > baseScreen, "visible scene draws continue before input");
    const inputFbo = h.fboDraws(), inputScreen = h.screenDraws(), inputActivity = h.activity();
    const inputs = ["pointermove", "pointerdown", "keydown", "wheel", "touchstart"];
    for (const type of inputs) {
      h.fireDoc(type);
      assert.equal(h.stats().ambientPaused, true, `${type} pauses ambient baking`);
      h.advance(100);
    }
    assert.equal(h.list.scrollTop, 0, "ordinary input did not scroll the list");
    assert.ok(h.activity() >= inputActivity + inputs.length, "ordinary input reaches the host activity seam");
    assert.equal(h.fboDraws(), inputFbo, "ambient-only bake draws stop during active input");
    assert.ok(h.screenDraws() > inputScreen, "visible companion animation keeps drawing");
    assert.equal(h.stats().ambientPaused, true, "repeated input extends the debounce");
    const scrollScreen = h.screenDraws();
    h.list.scrollTop = 100;
    h.fireList("scroll");
    assert.equal(h.stats().ambientPaused, true);
    h.advance(100);
    assert.equal(h.fboDraws(), inputFbo, "scroll input also suppresses ambient bakes");
    assert.ok(h.screenDraws() > scrollScreen, "scroll input keeps visible draws");
    h.advance(79);
    assert.equal(h.stats().ambientPaused, true, "pause holds through the debounce");
    h.advance(1);
    assert.equal(h.stats().ambientPaused, false, "ambient resumes causally after input stops");
    const resumedFbo = h.fboDraws();
    assert.equal(resumedFbo, inputFbo, "resume adds no catch-up bake");
    const beforeFrame = h.screenDraws();
    for (let i = 0; i < 100 && h.screenDraws() === beforeFrame; i++) h.advance(1);
    assert.ok(h.screenDraws() > beforeFrame, "visible frame after resume");
    assert.equal(h.fboDraws(), resumedFbo, "first resumed frame adds no elapsed-time catch-up debt");
    h.advance(1000);
    assert.ok(h.fboDraws() > resumedFbo, "fresh debt resumes ambient bakes");
    const wakeFbo = h.fboDraws(), wakeScreen = h.screenDraws(), wakeFrames = h.stats().frames;
    h.stage.wake();
    assert.equal(h.stats().ambientPaused, true, "wake pulses ambient pause");
    assert.equal(h.stats().frames, wakeFrames + 1, "wake renders one visible frame");
    assert.equal(h.fboDraws(), wakeFbo, "wake frame suppresses ambient bakes");
    assert.ok(h.screenDraws() > wakeScreen, "wake keeps visible scene draws");
    h.stage.setOverlayYield(true);
    assert.deepEqual(h.pending(), { timers: 0, frames: 0 }, "overlay cancels the ambient debounce timer");
    assert.equal(h.stats().ambientPaused, false);
    const yieldedActivity = h.activity();
    h.fireDoc("keydown");
    assert.equal(h.activity(), yieldedActivity, "yielded stage ignores input listeners");
    h.stage.setOverlayYield(false);
    h.fireDoc("keydown");
    assert.equal(h.stats().ambientPaused, true);
    h.dispose();
    disposed = true;
    assert.deepEqual(h.pending(), { timers: 0, frames: 0 }, "dispose cancels the ambient debounce timer");
    assert.equal(h.docListenerCount("keydown"), 0, "dispose removes input listeners");
    const disposedActivity = h.activity();
    h.fireDoc("keydown");
    assert.equal(h.activity(), disposedActivity, "disposed stage ignores input");
  } finally {
    if (!disposed) h.dispose();
    Date.now = originalNow;
  }
});

test("keyboard, pointer and wheel input pauses a mounted ShaderPack sky ambient bake while pack frames continue", async () => {
  const originalNow = Date.now;
  Date.now = () => new Date(2024, 0, 15, 12).getTime();
  const r = recordingSkyGL(), h = harness(true, 60, null, { gl: r.gl });
  try {
    const source = cameraPack();
    source.manifest.cadence = { activeWhen: "skyBusy", activeFps: 30, idleFps: 6 };
    source.manifest.passes.unshift({ id: "sky", type: "ws-sky", profile: "rail-compact", layers: "ground" });
    source.manifestText = JSON.stringify(source.manifest);
    assert.equal((await h.stage.setShaderPack(source))?.ok, true);
    settleStageBursts(h);
    h.setIdle(false);
    h.refresh();
    const baseFbo = h.fboDraws(), baseScreen = h.screenDraws();
    h.advance(1000);
    assert.ok(h.fboDraws() > baseFbo, "pack sky ambient bakes draw to offscreen targets");
    assert.ok(h.screenDraws() > baseScreen, "visible pack draws continue before input");
    const inputFbo = h.fboDraws(), inputScreen = h.screenDraws(), inputActivity = h.activity();
    const inputs = ["pointermove", "keydown", "wheel"];
    for (const type of inputs) {
      h.fireDoc(type);
      assert.equal(h.stats().ambientPaused, true, `${type} pauses pack sky ambient baking`);
      h.advance(100);
    }
    assert.equal(h.list.scrollTop, 0, "ordinary input did not scroll the list");
    assert.ok(h.activity() >= inputActivity + inputs.length, "pack input reaches the host activity seam");
    assert.equal(h.fboDraws(), inputFbo, "ambient-only pack sky bakes stop during active input");
    assert.ok(h.screenDraws() > inputScreen, "pack frames keep drawing");
    const scrollScreen = h.screenDraws();
    h.list.scrollTop = 100;
    h.fireList("scroll");
    h.advance(100);
    assert.equal(h.fboDraws(), inputFbo, "scroll input also suppresses pack ambient bakes");
    assert.ok(h.screenDraws() > scrollScreen, "scroll input keeps pack frames drawing");
    h.advance(79);
    assert.equal(h.stats().ambientPaused, true);
    h.advance(1);
    assert.equal(h.stats().ambientPaused, false);
    const resumedFbo = h.fboDraws();
    assert.equal(resumedFbo, inputFbo, "pack resume adds no catch-up bake");
    const beforeFrame = h.screenDraws();
    for (let i = 0; i < 100 && h.screenDraws() === beforeFrame; i++) h.advance(1);
    assert.ok(h.screenDraws() > beforeFrame, "pack frame after resume");
    assert.equal(h.fboDraws(), resumedFbo, "first resumed pack frame adds no elapsed-time catch-up debt");
    h.advance(1000);
    assert.ok(h.fboDraws() > resumedFbo, "fresh debt resumes pack sky ambient bakes");
    const wakeFbo = h.fboDraws(), wakeFrames = h.stats().frames, wakeScreen = h.screenDraws();
    h.stage.wake();
    assert.equal(h.stats().ambientPaused, true);
    assert.equal(h.stats().frames, wakeFrames + 1);
    assert.equal(h.fboDraws(), wakeFbo);
    assert.ok(h.screenDraws() > wakeScreen);
  } finally { h.dispose(); Date.now = originalNow; }
});
