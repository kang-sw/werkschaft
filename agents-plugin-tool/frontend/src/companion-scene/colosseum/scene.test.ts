import assert from "node:assert/strict";
import test from "node:test";
import { createScene } from "../../companion-scene-colosseum.ts";
import { fakeThree } from "../test-support.ts";
import { createEngine } from "../engine.ts";
import * as glsl from "../glsl.ts";
import * as geom from "../geom.ts";
import * as sky from "../sky.ts";
import * as particles from "../particles.ts";
import * as tod from "../tod.ts";
import { createResources, sceneResources, disposeObject } from "../resources.ts";
import { reflectionSize } from "../quality.ts";
import type { EngineApi, Frame } from "../types.ts";

function fixture(t: test.TestContext, abortAt = Infinity, failConsole = false) {
  const fake = fakeThree(), THREE = fake.THREE;
  const engine = createEngine(THREE, {} as HTMLCanvasElement, "low");
  t.after(() => engine.dispose());
  const signal = new AbortController();
  let yields = 0, draws = 0;
  const context = {
    fillRect() { draws++; }, fillText() {}, beginPath() {}, moveTo() {}, lineTo() {}, arc() {}, fill() {},
  };
  const previous = Object.getOwnPropertyDescriptor(globalThis, "document");
  Object.defineProperty(globalThis, "document", { configurable: true, value: {
    createElement: () => ({ getContext: () => failConsole ? null : context }),
  } });
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, "document", previous);
    else Reflect.deleteProperty(globalThis, "document");
  });
  const api: EngineApi = {
    ...engine, glsl, geom, sky, particles, tod, reflectionSize, createResources, sceneResources, disposeObject,
    async yieldBuild(s) {
      s.throwIfAborted();
      if (++yields === abortAt) signal.abort(new Error("cancelled build"));
      s.throwIfAborted();
    },
  };
  const baseline = fake.created.length;
  return { fake, THREE, api, signal, baseline, draws: () => draws };
}

test("Colosseum rejects an already aborted build without allocating", async t => {
  const f = fixture(t);
  f.signal.abort(new Error("already cancelled"));
  await assert.rejects(createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "low" }), /already cancelled/);
  assert.equal(f.fake.created.length, f.baseline);
});

for (const abortAt of [1, 2, 3, 4, 5, 6, 7]) test("Colosseum abort cleans partial build at yield " + abortAt, async t => {
  const f = fixture(t, abortAt);
  await assert.rejects(createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "balanced" }), /cancelled build/);
  const allocated = f.fake.created.slice(f.baseline);
  assert.ok(allocated.length > 0);
  assert.deepEqual(allocated.filter(r => r.disposed !== 1), []);
});

test("Colosseum disposal frees all prototype, sky, console and instance allocations exactly once", async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "high" });
  assert.deepEqual(scene.dock, { dist: 1.7, height: 1.38, fov: 26 });
  assert.equal(scene.anchor.parent?.name, "cabin");
  assert.equal(scene.anchor.parent?.position.y, 3);
  assert.equal(scene.interiorLight?.parent, scene.anchor.parent);
  assert.deepEqual(scene.interiorLight?.color, [1, 0.86, 0.7]);
  assert.equal(scene.cascades?.length, 2);
  assert.ok(scene.sky!.puffCount > 100);
  scene.dispose(); scene.dispose(); scene.sky!.dispose();
  assert.deepEqual(f.fake.created.slice(f.baseline).filter(r => r.disposed !== 1), []);
  assert.equal(scene.scene.children.length, 0);
});

test("Colosseum cleans the cabin's partial build when Canvas2D is unavailable", async t => {
  const f = fixture(t, Infinity, true);
  await assert.rejects(createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "low" }), /Canvas2D/);
  assert.deepEqual(f.fake.created.slice(f.baseline).filter(r => r.disposed !== 1), []);
});

test("elevator travels L1/L2/L3 and back with positive active dt, pausing without console redraws", async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "balanced" });
  t.after(() => scene.dispose());
  const cabin = scene.anchor.parent!;
  const frame: Frame = { dt: 0.1, time: 0, idle: false, reducedMotion: false, scroll: 0, view: "", quality: "balanced",
    camera: new f.THREE.PerspectiveCamera(), sunDir: new f.THREE.Vector3(0, 1, 0), preset: scene.tod!.day };
  const step = (n: number) => { for (let i = 0; i < n; i++) scene.update!(frame); };
  for (const frozen of [{ dt: 0 }, { dt: 0.1, idle: true }, { idle: false, reducedMotion: true }]) {
    Object.assign(frame, frozen);
    const y = cabin.position.y, draws = f.draws();
    step(200);
    assert.equal(cabin.position.y, y);
    assert.equal(f.draws(), draws);
  }
  Object.assign(frame, { dt: 0.1, idle: false, reducedMotion: false });
  step(80);
  assert.ok(cabin.position.y > 3 && cabin.position.y < 17);
  for (const mode of ["idle", "reducedMotion"] as const) {
    const y = cabin.position.y, draws = f.draws();
    frame[mode] = true; step(200); frame[mode] = false;
    assert.equal(cabin.position.y, y);
    assert.equal(f.draws(), draws);
  }
  const stops = new Set<number>();
  for (let i = 0; i < 600; i++) { step(1); if ([3, 17, 31.5].includes(cabin.position.y)) stops.add(cabin.position.y); }
  assert.deepEqual([...stops].sort((a,b) => a-b), [3, 17, 31.5]);
  const head = new f.THREE.Vector3(-0.55, cabin.position.y + 1.4, 45.45);
  assert.equal(scene.sunVisibility!(head, new f.THREE.Vector3(0, 1, 0)), 0);
  assert.equal(scene.sunVisibility!(head, new f.THREE.Vector3(0, -1, 0)), 1);
});
