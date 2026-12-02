import assert from "node:assert/strict";
import test from "node:test";
import { createScene } from "../../companion-scene-moraine.ts";
import { SCENE_VIEWS } from "../views.ts";
import { makeTerrain } from "./terrain.ts";
import { createShaders } from "./shaders.ts";
import { createWater } from "./water.ts";
import { fakeThree } from "../test-support.ts";
import { createEngine } from "../engine.ts";
import * as glsl from "../glsl.ts";
import * as geom from "../geom.ts";
import * as sky from "../sky.ts";
import * as particles from "../particles.ts";
import * as tod from "../tod.ts";
import { createResources, sceneResources, disposeObject } from "../resources.ts";
import { reflectionSize } from "../quality.ts";
import type { BeforeRender, EngineApi, Quality, Frame } from "../types.ts";
import type { ShaderMaterial } from "../three-types.ts";

function fixture(t: test.TestContext, quality: Quality = "balanced", float = true) {
  const fake = fakeThree(float), THREE = fake.THREE;
  let vectors = 0;
  THREE.Vector3 = new Proxy(THREE.Vector3, { construct(C, args) { vectors++; return Reflect.construct(C, args); } });
  THREE.Vector4 = new Proxy(THREE.Vector4, { construct(C, args) { vectors++; return Reflect.construct(C, args); } });
  const engine = createEngine(THREE, {} as HTMLCanvasElement, quality);
  t.after(() => engine.dispose());
  const abort = new AbortController();
  let yields = 0, onYield: () => void | Promise<void> = () => {};
  const context = { fillRect() {}, beginPath() {}, moveTo() {}, lineTo() {}, quadraticCurveTo() {}, stroke() {}, ellipse() {}, fill() {} };
  const previous = Object.getOwnPropertyDescriptor(globalThis, "document");
  Object.defineProperty(globalThis, "document", { configurable: true, value: {
    createElement: () => ({ getContext: () => context }),
  } });
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, "document", previous);
    else Reflect.deleteProperty(globalThis, "document");
  });
  const api: EngineApi = {
    ...engine, glsl, geom, sky, particles, tod, reflectionSize, createResources, sceneResources, disposeObject,
    get hdr() { return engine.hdr; },
    async yieldBuild(s) { yields++; s.throwIfAborted(); await onYield(); s.throwIfAborted(); },
  };
  const baseline = fake.created.length;
  return {
    fake, THREE, api, engine, abort, baseline, get yields() { return yields; },
    onYield(fn: typeof onYield) { onYield = fn; },
    build: (view?: string) => createScene({ THREE, engineApi: api, signal: abort.signal, quality, view }),
    vectors: () => vectors,
    allocations: () => fake.created.slice(baseline),
  };
}

test("Moraine cancels before any allocation or instance", async t => {
  const f = fixture(t);
  f.abort.abort(new Error("already cancelled"));
  await assert.rejects(f.build(), /already cancelled/);
  assert.equal(f.allocations().length, 0);
});

test("Moraine abort during a suspended terrain chunk disposes partial geometry and returns no instance", async t => {
  const f = fixture(t);
  let entered!: () => void, release!: () => void, mounted = false;
  const chunk = new Promise<void>(r => entered = r), gate = new Promise<void>(r => release = r);
  f.onYield(async () => { if (f.yields === 3) { entered(); await gate; } });
  const building = f.build().then(scene => { mounted = true; scene.dispose(); });
  await chunk;
  assert.ok(f.allocations().some(r => r.kind === "geometry" && r.disposed === 0));
  f.abort.abort(new Error("cancelled chunk")); release();
  await assert.rejects(building, /cancelled chunk/);
  assert.equal(mounted, false);
  assert.deepEqual(f.allocations().filter(r => r.disposed !== 1), []);
});

test("Moraine abort after scenery, reflection and sky construction releases all allocations", async t => {
  const f = fixture(t);
  f.onYield(() => { if (f.allocations().some(r => r.kind === "target")) f.abort.abort(new Error("cancelled scene")); });
  await assert.rejects(f.build(), /cancelled scene/);
  assert.ok(f.allocations().some(r => r.kind === "instances"));
  assert.deepEqual(f.allocations().filter(r => r.disposed !== 1), []);
});

test("Moraine retains dock framing, terrain sun occlusion and lantern; disposal frees every allocation exactly once", async t => {
  const f = fixture(t);
  const scene = await f.build();
  assert.deepEqual(scene.dock, { dist: 1.85, height: 1.38, fov: 26 });
  assert.equal(scene.shiftRefAspect, 1.0);
  assert.equal(scene.anchor.position.x, 8); assert.equal(scene.anchor.position.z, 36);
  assert.equal(scene.interiorLight?.parent, scene.anchor);
  assert.deepEqual(scene.interiorLight?.color, [1, 0.78, 0.55]);
  assert.equal(scene.fx?.petal, "#e8b13a");
  assert.equal(scene.cascades?.length, 2);
  const head = scene.anchor.position.clone(); head.y += scene.dock.height;
  assert.equal(scene.sunVisibility!(head, new f.THREE.Vector3(0, -1, 0)), 0);
  assert.equal(scene.sunVisibility!(head, new f.THREE.Vector3(0, 1, 0)), 1);
  let blocked = false;
  for (const y of [0.001, 0.1, 0.5, 1]) for (const x of [-1, 0, 1]) for (const z of [-1, 0, 1]) {
    const sun = new f.THREE.Vector3(x, y, z).normalize();
    const vis = scene.sunVisibility!(head, sun);
    assert.ok(Number.isFinite(vis) && vis >= 0 && vis <= 1);
    assert.equal(scene.sunVisibility!(head, sun), vis, "cached occlusion agrees");
    blocked ||= vis < 1;
  }
  assert.equal(blocked, true, "Ten Peaks/Babel occlude low sun directions");
  scene.resize!(f.api.size, "high");
  scene.dispose(); scene.dispose(); scene.sky!.dispose();
  assert.deepEqual(f.allocations().filter(r => r.disposed !== 1), []);
  assert.equal(scene.scene.children.length, 0);
});

for (const quality of ["low", "balanced", "high"] as const) test(quality + " reflection obeys half-resolution caps, resizes only on demand and frees its target", t => {
  const f = fixture(t, quality), resources = sceneResources(f.THREE), T = resources.THREE;
  const scene = new T.Scene(), water = createWater(T, f.api, scene, createShaders(f.api), quality);
  const material = scene.children[0]!.material as ShaderMaterial;
  const camera = new T.PerspectiveCamera(); camera.position.y = 20;
  const frame: BeforeRender = { dt: 0, time: 0, idle: false, reducedMotion: false, scroll: 0, view: "", quality,
    camera, sunDir: new T.Vector3(0, 1, 0), preset: tod.DEFAULT_PRESETS.day, renderer: f.api.renderer, engineApi: f.api };
  const targetCount = () => f.allocations().filter(r => r.kind === "target").length;
  const before = f.engine.renderTargets;
  water.resize({ w: 240, h: 280, pr: 1, W: 240, H: 280 }, quality);
  const target = material.uniforms.uRefl!.value;
  water.beforeRender(frame); const reflection = f.api.renderer.getRenderTarget();
  assert.equal(reflection, null, "restores main target");
  const draws = f.fake.renders, count = targetCount();
  for (let i = 0; i < 100; i++) water.beforeRender(frame);
  assert.equal(targetCount(), count, "render ticks never allocate targets");
  water.resize({ w: 240, h: 280, pr: 1, W: 240, H: 280 }, quality);
  assert.equal(material.uniforms.uRefl!.value, target, "unchanged size keeps the texture");
  water.resize({ w: 4000, h: 3000, pr: 2, W: 8000, H: 6000 }, quality);
  assert.equal(targetCount(), count + (quality === "low" ? 0 : 1), "only dimension changes allocate a replacement");
  if (quality === "low") {
    assert.equal(count, 0); assert.equal(material.uniforms.uReflOn!.value, 0);
    assert.equal(material.uniforms.uRefl!.value, null); assert.equal(draws, 0);
  } else {
    assert.ok(draws > 0);
    assert.notEqual(material.uniforms.uRefl!.value, target, "changed size replaces the texture");
    assert.equal(f.engine.renderTargets, before, "replacement stays tracked without growing live target count");
    assert.ok(f.allocations().filter(r => r.kind === "target").slice(0, -1).every(r => r.disposed === 1));
    // Capture the target in the actual render pass, before state restoration.
    let dimensions: [number, number] | undefined;
    const renderTo = f.api.renderTo;
    f.api.renderTo = (rt, ...args) => { dimensions = [rt!.width, rt!.height]; renderTo(rt, ...args); };
    water.beforeRender(frame);
    assert.deepEqual(dimensions, quality === "balanced" ? [512, 384] : [1024, 768]);
    assert.equal(material.uniforms.uReflOn!.value, 1);
    water.resize({ w: 240, h: 280, pr: 1, W: 240, H: 280 }, quality);
    water.beforeRender(frame); assert.deepEqual(dimensions, [120, 140]);
    water.resize(f.api.size, "low");
    assert.equal(material.uniforms.uRefl!.value, null);
    water.beforeRender(frame); assert.equal(material.uniforms.uReflOn!.value, 0);
    water.resize(f.api.size, quality); assert.equal(targetCount(), count + 3);
  }
  water.dispose(); water.dispose(); resources.dispose();
  assert.deepEqual(f.allocations().filter(r => r.disposed !== 1), []);
  assert.equal(f.engine.renderTargets, before - (quality === "low" ? 0 : 1));
});

test("balanced refreshes the reflection every 3rd draw, high every draw, and both at once on movement", t => {
  const counts: Record<string, number> = {};
  for (const quality of ["balanced", "high"] as const) {
    const f = fixture(t, quality), resources = sceneResources(f.THREE), T = resources.THREE;
    const scene = new T.Scene(), water = createWater(T, f.api, scene, createShaders(f.api), quality);
    t.after(() => { water.dispose(); resources.dispose(); });
    water.resize({ w: 240, h: 280, pr: 1, W: 240, H: 280 }, quality);
    const camera = new T.PerspectiveCamera(); camera.position.y = 20;
    const frame: BeforeRender = { dt: 0, time: 0, idle: false, reducedMotion: false, scroll: 0, view: "", quality,
      camera, sunDir: new T.Vector3(0, 1, 0), preset: tod.DEFAULT_PRESETS.day, renderer: f.api.renderer, engineApi: f.api };
    let draws = 0; const renderTo = f.api.renderTo;
    f.api.renderTo = (...args) => { draws++; renderTo(...args); };
    for (let i = 0; i < 9; i++) water.beforeRender(frame);
    counts[quality] = draws;
    const steady = draws; camera.position.y = 30; water.beforeRender(frame);
    assert.equal(draws, steady + 1, quality + ": a scroll-sized camera move refreshes at once");
    if (quality === "balanced") {
      const idleFrame = { ...frame, idle: true }, before = draws;
      for (let i = 0; i < 3; i++) water.beforeRender(idleFrame);
      assert.equal(draws - before, 3, "sparse idle draws always refresh");
    }
  }
  assert.deepEqual(counts, { balanced: 3, high: 9 });
});

test("balanced reflection re-renders at once when the camera rises back above the waterline by a small step", t => {
  const quality="balanced" as const;
  const f = fixture(t, quality), resources = sceneResources(f.THREE), T = resources.THREE;
  const scene = new T.Scene(), water = createWater(T, f.api, scene, createShaders(f.api), quality);
  t.after(() => { water.dispose(); resources.dispose(); });
  water.resize({ w: 240, h: 280, pr: 1, W: 240, H: 280 }, quality);
  const camera = new T.PerspectiveCamera(); camera.position.y = 0.06;
  const frame: BeforeRender = { dt: 0, time: 0, idle: false, reducedMotion: false, scroll: 0, view: "", quality,
    camera, sunDir: new T.Vector3(0, 1, 0), preset: tod.DEFAULT_PRESETS.day, renderer: f.api.renderer, engineApi: f.api };
  let draws = 0; const renderTo = f.api.renderTo;
  f.api.renderTo = (...args) => { draws++; renderTo(...args); };
  water.beforeRender(frame); water.beforeRender(frame);
  assert.equal(draws, 1, "steady above the waterline is throttled");
  camera.position.y = 0.01; water.beforeRender(frame);
  assert.equal(draws, 1, "below the waterline draws nothing");
  camera.position.y = 0.06; water.beforeRender(frame);
  assert.equal(draws, 2, "a sub-epsilon rise re-renders immediately instead of staying off");
});

test("reflection restores water, clip uniform and renderer state even if the reflection draw throws", t => {
  const f = fixture(t), resources = sceneResources(f.THREE), T = resources.THREE;
  const scene = new T.Scene(), water = createWater(T, f.api, scene, createShaders(f.api), "balanced");
  t.after(() => { water.dispose(); resources.dispose(); });
  const renderer = f.api.renderer, previous = f.engine.createRenderTarget(4, 4);
  renderer.setRenderTarget(previous); renderer.setClearColor(0x123456, 0.7);
  renderer.toneMapping = 42; renderer.toneMappingExposure = 0.8; renderer.outputColorSpace = "previous"; renderer.autoClear = false;
  f.api.shared.uClipReflect.value = 0.2;
  f.api.renderTo = (target) => {
    assert.notEqual(target, previous); renderer.setRenderTarget(target);
    renderer.setClearColor(0, 0); assert.equal(scene.children[0]!.visible, false);
    assert.equal(f.api.shared.uClipReflect.value, 1);
    throw new Error("draw failure");
  };
  const camera = new T.PerspectiveCamera(); camera.position.y = 20;
  assert.throws(() => water.beforeRender({ dt: 0, time: 0, idle: false, reducedMotion: false, scroll: 0, view: "", quality: "balanced",
    camera, sunDir: new T.Vector3(0, 1, 0), preset: tod.DEFAULT_PRESETS.day, renderer, engineApi: f.api }), /draw failure/);
  assert.equal(renderer.getRenderTarget(), previous);
  const color = new T.Color(); renderer.getClearColor(color);
  assert.deepEqual([color.r, color.g, color.b, renderer.getClearAlpha()], [0x12, 0x34, 0x56, 0.7]);
  assert.equal(renderer.toneMapping, 42); assert.equal(renderer.toneMappingExposure, 0.8);
  assert.equal(renderer.outputColorSpace, "previous"); assert.equal(renderer.autoClear, false);
  assert.equal(scene.children[0]!.visible, true); assert.equal(f.api.shared.uClipReflect.value, 0.2);
});

test("missing float color buffers keep glacial water without allocating a reflection", t => {
  const f = fixture(t, "high", false), resources = sceneResources(f.THREE);
  const water = createWater(resources.THREE, f.api, new f.THREE.Scene(), createShaders(f.api), "high");
  water.dispose(); resources.dispose();
  assert.equal(f.allocations().filter(r => r.kind === "target").length, 0);
  assert.deepEqual(f.allocations().filter(r => r.disposed !== 1), []);
});

test("Moraine outlook fallback and scroll tilt/FOV preserve the real terrain clearing and sightline", async t => {
  const f = fixture(t, "low"), scene = await f.build("arch-portal");
  t.after(() => scene.dispose());
  const pose = scene.pose!, anchor = scene.anchor, anchorPosition = anchor.position.clone();
  const cascades = scene.cascades, allocationCount = f.fake.created.length;
  assert.equal(scene.views, SCENE_VIEWS.moraine);
  assert.deepEqual(scene.views.map(v => v.id), ["outlook"]);
  assert.deepEqual(pose, { yaw: 0, pitch: 0, fov: 26 });
  for (const id of ["", "outlook", "foreign", "grand-rim", "arch-portal"]) assert.equal(scene.setView!(id), false);
  assert.equal(scene.anchor, anchor); assert.equal(scene.cascades, cascades);
  assert.equal(f.fake.created.length, allocationCount, "fallback never rebuilds");
  const { H } = makeTerrain(f.api), camera = new f.THREE.Vector3(), target = new f.THREE.Vector3();
  const frame: Frame = { dt: 0, time: 0, scroll: 0, view: "outlook", idle: true, reducedMotion: true,
    quality: "low", camera: new f.THREE.PerspectiveCamera(), sunDir: new f.THREE.Vector3(0, 1, 0), preset: scene.tod!.day };
  const vectors = f.vectors();
  for (let i = 0; i <= 100; i++) {
    const s = i / 100; frame.scroll = s; scene.update!(frame);
    assert.equal(scene.pose, pose, "camera pose stays pre-allocated");
    assert.equal(pose.yaw, 0);
    assert.equal(pose.pitch, s === 0 ? 0 : (-8 * Math.PI / 180) * s);
    assert.equal(pose.fov, 26 + 6 * s);
    if (s > 0) { assert.ok(pose.pitch < 0); assert.ok(pose.fov > 26); }
    // Include the full pointer parallax and maximum hand-held breathing range.
    for (const yawOffset of [-0.0222, 0, 0.0222]) for (const pitchOffset of [-0.0115, 0, 0.0115]) {
      const yaw = pose.yaw + yawOffset, pitch = pose.pitch + pitchOffset, dock = scene.dock;
      camera.set(Math.sin(yaw) * Math.cos(pitch) * dock.dist, dock.height + Math.sin(pitch) * dock.dist,
        Math.cos(yaw) * Math.cos(pitch) * dock.dist);
      target.set(0, dock.height, 0);
      anchor.localToWorld(camera); anchor.localToWorld(target);
      assert.ok(Math.hypot(camera.x - 8, camera.z - 36) < 3.4, `camera clearing at s=${s}`);
      assert.ok(camera.y >= H(camera.x, camera.z) + 0.05, `terrain clearance at s=${s}`);
      // Continue the lens ray beyond the look target down the first 11 m.
      for (let j = 1; j < 110; j++) {
        const z = 36 - j / 10, tRay = (z - camera.z) / (target.z - camera.z);
        const x = camera.x + (target.x - camera.x) * tRay;
        const y = camera.y + (target.y - camera.y) * tRay;
        assert.ok(Math.abs(x - 8) < 2.6, `lens corridor at s=${s}, z=${z}`);
        assert.ok(y >= H(x, z) + 0.05, `lens clears real terrain at s=${s}, z=${z}`);
      }
    }
    assert.deepEqual(anchor.position, anchorPosition, "avatar stays on its slab");
  }
  assert.equal(f.vectors(), vectors, "updates allocate no vectors");
  assert.equal(f.fake.created.length, allocationCount, "updates allocate no GPU resources");
  for (const s of [-1, 2, 0]) {
    frame.scroll = s; scene.update!(frame);
    const clamped = Math.min(1, Math.max(0, s));
    assert.equal(pose.pitch, clamped === 0 ? 0 : (-8 * Math.PI / 180) * clamped);
    assert.equal(pose.fov, 26 + 6 * clamped);
  }
  assert.deepEqual(pose, { yaw: 0, pitch: 0, fov: 26 });
  scene.dispose(); frame.scroll = 1; scene.update!(frame);
  assert.deepEqual(pose, { yaw: 0, pitch: 0, fov: 26 });
  assert.deepEqual(f.allocations().filter(r => r.disposed !== 1), []);
});
