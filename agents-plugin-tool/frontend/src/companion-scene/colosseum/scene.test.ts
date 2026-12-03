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
import { SCENE_VIEWS } from "../views.ts";
import { createLiftRig } from "./elevator.ts";
import { VIEWPOINTS, curve, groundHeight } from "./reference.ts";
import { masonryShaders } from "./masonry-shaders.ts";
import type { ShaderMaterial, Object3D } from "../three-types.ts";
import type { EngineApi, Frame } from "../types.ts";

const reference = { VIEWPOINTS, curve };
const referenceGroundHeight = groundHeight;

function near(actual: number, expected: number, message = "") {
  assert.ok(Math.abs(actual - expected) < 1e-10, `${message}: ${actual} ~= ${expected}`);
}

function fixture(t: test.TestContext, abortAt = Infinity) {
  const fake = fakeThree(), THREE = fake.THREE;
  let vectors = 0, scopes = 0, yields = 0;
  THREE.Vector3 = new Proxy(THREE.Vector3, { construct(C, args) { vectors++; return Reflect.construct(C, args); } });
  THREE.Vector4 = new Proxy(THREE.Vector4, { construct(C, args) { vectors++; return Reflect.construct(C, args); } });
  const engine = createEngine(THREE, {} as HTMLCanvasElement, "low");
  t.after(() => engine.dispose());
  const signal = new AbortController();
  const api: EngineApi = {
    ...engine, glsl, sky, particles, tod, reflectionSize, createResources, disposeObject, geom,
    sceneResources(runtime) { scopes++; return sceneResources(runtime); },
    async yieldBuild(s) {
      s.throwIfAborted();
      if (++yields === abortAt) signal.abort(new Error("cancelled build"));
      s.throwIfAborted();
    },
  };
  const baseline = fake.created.length;
  return { fake, THREE, api, signal, baseline,
    vectors: () => vectors, yields: () => yields, scopes: () => scopes };
}

test("Colosseum rejects an already aborted build without allocating", async t => {
  const f = fixture(t);
  f.signal.abort(new Error("already cancelled"));
  await assert.rejects(createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "low" }), /already cancelled/);
  assert.equal(f.fake.created.length, f.baseline);
});

for (const abortAt of [1, 2, 3, 4, 5, 6, 7, 8]) test("Colosseum abort cleans partial build at yield " + abortAt, async t => {
  const f = fixture(t, abortAt);
  await assert.rejects(createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "balanced" }), /cancelled build/);
  const allocated = f.fake.created.slice(f.baseline);
  assert.ok(allocated.length > 0);
  assert.deepEqual(allocated.filter(r => r.disposed !== 1), []);
});

test("Colosseum disposal frees sky and instance allocations exactly once", async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "high" });
  assert.deepEqual(scene.dock, { dist: 1.7, height: 1.38, fov: 26 });
  assert.equal(scene.shiftRefAspect, 0.75);
  assert.equal(scene.anchor.parent?.name, "cabin");
  assert.equal(scene.anchor.parent?.position.y, 15);
  // Open air: no cabin lamp, roof shade or petal bubble remain without a glass cabin.
  assert.equal(scene.interiorLight, undefined);
  assert.equal(scene.sunVisibility, undefined);
  assert.equal(scene.exclude, undefined);
  assert.equal(scene.cascades?.length, 2);
  assert.ok(scene.sky!.puffCount > 100);
  scene.dispose(); scene.dispose(); scene.sky!.dispose();
  assert.deepEqual(f.fake.created.slice(f.baseline).filter(r => r.disposed !== 1), []);
  assert.equal(scene.scene.children.length, 0);
});

function frameFor(f: ReturnType<typeof fixture>): Frame {
  return { dt: 0.1, time: 0, idle: false, reducedMotion: false, scroll: 0, view: "", quality: "balanced",
    camera: new f.THREE.PerspectiveCamera(), sunDir: new f.THREE.Vector3(0, 1, 0), preset: tod.DEFAULT_PRESETS.day };
}

for (const [index, view] of SCENE_VIEWS.colosseum.entries()) test(view.id + " matches approved curves, shaft, shadows and an unrendered lift", async t => {
  const f = fixture(t), vp = reference.VIEWPOINTS[index]!;
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "balanced", view: view.id });
  t.after(() => scene.dispose());
  assert.equal(f.yields(), 8, "abort matrix covers every build yield");
  assert.equal(scene.views, SCENE_VIEWS.colosseum);
  const cabin = scene.anchor.parent!, shaft = cabin.parent!;
  near(shaft.position.x, vp.shaft.x); near(shaft.position.z, vp.shaft.z);
  near(shaft.rotation.y, -(vp.psiRef * Math.PI) / 180 - 0.58);
  // The lift is only a transform chain: no lift geometry, and nothing of it reaches the scene graph.
  assert.equal(shaft.parent, null, "lift rig is not attached to the scene");
  assert.deepEqual(shaft.children.map(c => c.name), ["cabin"]);
  assert.deepEqual(cabin.children.map(c => c.name), ["companion-anchor"]);
  const emitted = new Set<Object3D>(); scene.scene.traverse(o => { emitted.add(o); });
  shaft.traverse(o => { assert.ok(!o.isMesh && !emitted.has(o), "lift part must not be drawn"); });
  assert.deepEqual(scene.cascades![0]!.center.toArray(), vp.cascade?.center ?? [0, 8, 12]);
  assert.equal(scene.cascades![0]!.radius, vp.cascade?.radius ?? 128);
  assert.equal(scene.cascades![0]!.range, 1200); assert.equal(scene.cascades![0]!.bias, 0.12);
  assert.deepEqual(scene.cascades![1]!.center.toArray(), [0, 0, 0]);
  assert.equal(scene.cascades![1]!.radius, 1500);
  const frame = frameFor(f), pose = scene.pose!;
  const vectors = f.vectors(), allocations = f.fake.created.length;
  let previousY = -Infinity;
  for (let i = 0; i <= 200; i++) {
    const s = i / 200; frame.scroll = s;
    frame.idle = i % 2 === 0; frame.reducedMotion = i % 3 === 0; frame.dt = i % 4 === 0 ? 0 : 0.1;
    scene.update!(frame);
    assert.equal(scene.pose, pose);
    near(cabin.position.y, reference.curve(vp.keys.y, s), "floor");
    near(pose.yaw, ((vp.psiRef - reference.curve(vp.keys.psi, s)) * Math.PI) / 180, "yaw");
    near(pose.pitch, (-reference.curve(vp.keys.tilt, s) * Math.PI) / 180, "pitch");
    near(pose.fov, reference.curve(vp.keys.fov, s), "fov");
    assert.ok(cabin.position.y >= previousY, "monotone ascent has no overshoot"); previousY = cabin.position.y;
  }
  for (const s of [2, 1, 0.5, -1, 0]) {
    frame.scroll = s; scene.update!(frame);
    near(cabin.position.y, reference.curve(vp.keys.y, Math.min(1, Math.max(0, s))));
  }
  const y = cabin.position.y, restingPose = { ...pose };
  for (let i = 0; i < 600; i++) { frame.time += 0.1; scene.update!(frame); }
  assert.equal(cabin.position.y, y); assert.deepEqual(pose, restingPose);
  assert.equal(f.fake.created.length, allocations); assert.equal(f.vectors(), vectors, "ticks allocate no vectors");
});

for (const view of [undefined, "", "unknown", "outlook"]) test("Colosseum initial fallback: " + String(view), async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "low", view });
  t.after(() => scene.dispose());
  const anchor = scene.anchor, cascades = scene.cascades, n = f.fake.created.length;
  assert.equal(anchor.parent!.position.y, 15);
  for (const id of ["", "unknown", "outlook", "grand-rim"]) assert.equal(scene.setView!(id), false);
  assert.equal(scene.anchor, anchor); assert.equal(scene.cascades, cascades);
  assert.equal(f.fake.created.length, n); assert.equal(f.scopes(), 1, "only the world scope exists");
});

test("view switches reposition the lift, apply current scroll immediately, and dispose exactly once", async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "high" });
  t.after(() => scene.dispose());
  const frame = frameFor(f); frame.scroll = 0.63; scene.update!(frame);
  const pose = scene.pose, world = scene.scene.children.slice();
  const order = [1, 2, 3, 4, 0];
  for (const index of order) {
    const view = SCENE_VIEWS.colosseum[index]!;
    const oldLift = scene.anchor.parent!.parent!, oldCascades = scene.cascades;
    assert.equal(scene.setView!(view.id), true);
    assert.notEqual(scene.anchor.parent!.parent, oldLift);
    assert.equal(oldLift.parent, null);
    assert.ok(!scene.scene.children.includes(scene.anchor.parent!.parent!), "replacement lift stays out of the scene graph");
    const vp = reference.VIEWPOINTS[index]!;
    const lift = scene.anchor.parent!.parent!;
    near(lift.position.x, vp.shaft.x); near(lift.position.z, vp.shaft.z);
    near(scene.anchor.parent!.position.y, reference.curve(vp.keys.y, frame.scroll));
    near(scene.pose!.fov, reference.curve(vp.keys.fov, frame.scroll));
    assert.equal(scene.pose, pose);
    assert.notEqual(scene.cascades, oldCascades);
    assert.deepEqual(scene.cascades![0]!.center.toArray(), vp.cascade?.center ?? [0, 8, 12]);
    assert.equal(scene.cascades![0]!.radius, vp.cascade?.radius ?? 128);
    assert.ok(world.every(o => scene.scene.children.includes(o)), "world/sky are retained");
    const currentCascades = scene.cascades, currentAnchor = scene.anchor, count = f.fake.created.length;
    assert.equal(scene.setView!(view.id), false);
    assert.equal(scene.cascades, currentCascades); assert.equal(scene.anchor, currentAnchor);
    assert.equal(f.fake.created.length, count);
  }
  assert.equal(scene.setView!("foreign"), false);
  assert.equal(f.scopes(), 1, "switches open no per-view resource scope");
  scene.dispose(); scene.dispose(); scene.sky!.dispose();
  assert.equal(scene.setView!("sunbeam"), false);
  assert.deepEqual(f.fake.created.slice(f.baseline).filter(r => r.disposed !== 1), []);
  assert.equal(scene.scene.children.length, 0);
});

test("landmark meshes, flame cypresses and extra umbrella pines are built and released", async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "low" });
  t.after(() => scene.dispose());
  const placements = [[-125, 118, -30, 0.3], [-168, -96, 120, 0], [-330, -150, 110, 0.5],
    [-372, -112, 95, 0.5], [-300, -188, 130, 0.5], [-405, -170, 80, 0.5], [-262, -128, -70, 0.3]] as const;
  for (const [x, z, face, lift] of placements) {
    const mesh = scene.scene.children.find(o => o.position.x === x && o.position.z === z);
    assert.ok(mesh?.isMesh, `landmark at ${x}, ${z}`);
    near(mesh.position.y, referenceGroundHeight(x, z) - lift);
    near(mesh.rotation.y, Math.PI - face * Math.PI / 180);
    assert.ok(mesh.userData.depthMat);
  }
  const trees = scene.scene.children.filter(o => (o.material as ShaderMaterial | undefined)?.fragmentShader === masonryShaders(glsl).PINE_FRAG);
  const counts = trees.map(o => (o as unknown as { count: number }).count);
  assert.ok(counts.includes(62), "26 San Gregorio + 36 Via Sacra flame cypresses");
  assert.ok(counts.includes(316), "270 park pines + 46 extra avenue/flanking pines");
  assert.equal(trees.length, 2);
  // City blocks must stay clear of the Forum valley and Via di San Gregorio avenue (colosseum.mjs:753).
  const city = scene.scene.children.find(o => (o.material as ShaderMaterial | undefined)?.fragmentShader === masonryShaders(glsl).CITY_FRAG && (o as unknown as { count?: number }).count === 1500) as unknown as { count: number; instanceMatrix: { array: Float32Array } } | undefined;
  assert.ok(city && city.count === 1500, "city blocks InstancedMesh");
  const clearZones = [[-360, -130, 190], [-10, 360, 120], [70, 470, 110]] as const;
  for (let i = 0; i < city.count; i++) {
    const x = city.instanceMatrix.array[i * 16 + 12]!, z = city.instanceMatrix.array[i * 16 + 14]!;
    for (const [px, pz, pr] of clearZones) {
      assert.ok(Math.hypot(x - px, z - pz) >= pr, `city block at (${x.toFixed(1)}, ${z.toFixed(1)}) intrudes into clearing (${px}, ${pz}, r=${pr})`);
    }
  }
  scene.dispose(); scene.dispose();
  assert.deepEqual(f.fake.created.slice(f.baseline).filter(r => r.disposed !== 1), []);
});

test("lift rig is a clamped kinematic chain with no visual geometry", t => {
  const f = fixture(t), scope = sceneResources(f.THREE);
  t.after(() => scope.dispose());
  const lift = createLiftRig(scope.THREE, { x: 3, z: -4, heading: 0.5, levels: [4, 19, 34] });
  assert.equal(lift.group.name, "elevator");
  near(lift.group.position.x, 3); near(lift.group.position.z, -4); near(lift.group.rotation.y, 0.5);
  assert.deepEqual(lift.group.children.map(c => c.name), ["cabin"]);
  assert.deepEqual(lift.cabin.children.map(c => c.name), ["companion-anchor"]);
  assert.equal(lift.cabin.position.y, 4);
  lift.update(12); assert.equal(lift.cabin.position.y, 12);
  lift.update(100); assert.equal(lift.cabin.position.y, 34);
  lift.update(-100); assert.equal(lift.cabin.position.y, 4);
});
