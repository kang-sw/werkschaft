import assert from "node:assert/strict";
import test from "node:test";
import { createScene } from "../../companion-scene-moraine.ts";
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
import type { BeforeRender, EngineApi, Quality } from "../types.ts";
import type { ShaderMaterial } from "../three-types.ts";

function fixture(t: test.TestContext, quality: Quality = "balanced", float = true) {
  const fake = fakeThree(float), THREE = fake.THREE;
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
    build: () => createScene({ THREE, engineApi: api, signal: abort.signal, quality }),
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
