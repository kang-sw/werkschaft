import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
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
import { createElevator, MULLIONS_OPEN } from "./elevator.ts";
import { elevatorShaders } from "./elevator-shaders.ts";
import { masonryShaders } from "./masonry-shaders.ts";
import type { ShaderMaterial, Object3D } from "../three-types.ts";
import type { EngineApi, Frame } from "../types.ts";

type Keys = [number, number][];
interface MockView {
  shaft: { x: number; z: number }; psiRef: number;
  keys: { y: Keys; psi: Keys; tilt: Keys; fov: Keys };
  cascade: { center: [number, number, number]; radius: number } | null;
}
const mockRoot = new URL("../../../../../ai-docs/assets/mockups/261202/colosseum-viewpoints/", import.meta.url);
const reference = await import(new URL("viewpoints.mjs", mockRoot).href) as {
  VIEWPOINTS: MockView[]; curve(keys: Keys, s: number): number;
};
const mockWorld = readFileSync(new URL("colosseum.mjs", mockRoot), "utf8");
const heightStart = mockWorld.indexOf("  function groundHeight(");
const heightEnd = mockWorld.indexOf(String.fromCharCode(10) + "  }", heightStart) + 4;
const referenceGroundHeight = runInNewContext(mockWorld.slice(heightStart, heightEnd) + "; groundHeight", {
  ...geom, noise: geom.createNoise2D(1771),
}) as (x: number, z: number) => number;

function near(actual: number, expected: number, message = "") {
  assert.ok(Math.abs(actual - expected) < 1e-10, `${message}: ${actual} ~= ${expected}`);
}

function fixture(t: test.TestContext, abortAt = Infinity, failConsole = false) {
  const fake = fakeThree(), THREE = fake.THREE;
  let vectors = 0, worldUpdates = 0, scopes = 0;
  THREE.Vector3 = new Proxy(THREE.Vector3, { construct(C, args) { vectors++; return Reflect.construct(C, args); } });
  THREE.Vector4 = new Proxy(THREE.Vector4, { construct(C, args) { vectors++; return Reflect.construct(C, args); } });
  // The shared fake ignores rotation; add Y transforms for the rotated shafts.
  for (const key of ["Group", "Object3D"] as const) THREE[key] = new Proxy(THREE[key], {
    construct(C, args) {
      const o = Reflect.construct(C, args) as Object3D;
      o.localToWorld = function(v) {
        const c = Math.cos(this.rotation.y), s = Math.sin(this.rotation.y), x = v.x, z = v.z;
        v.set(c * x + s * z + this.position.x, v.y + this.position.y, -s * x + c * z + this.position.z);
        return this.parent ? this.parent.localToWorld(v) : v;
      };
      o.worldToLocal = function(v) {
        this.parent?.worldToLocal(v);
        const c = Math.cos(this.rotation.y), s = Math.sin(this.rotation.y), x = v.x - this.position.x, z = v.z - this.position.z;
        return v.set(c * x - s * z, v.y - this.position.y, s * x + c * z);
      };
      o.updateWorldMatrix = (parents, children) => { assert.equal(parents, true); assert.equal(children, false); worldUpdates++; };
      return o;
    },
  });
  const boxes: Parameters<typeof geom.boxPart>[] = [];
  const engine = createEngine(THREE, {} as HTMLCanvasElement, "low");
  t.after(() => engine.dispose());
  const signal = new AbortController();
  let yields = 0, draws = 0;
  const context = {
    fillRect() { draws++; }, fillText() {}, beginPath() {}, moveTo() {}, lineTo() {}, arc() {}, fill() {},
  };
  let consoleFails = failConsole;
  const previous = Object.getOwnPropertyDescriptor(globalThis, "document");
  Object.defineProperty(globalThis, "document", { configurable: true, value: {
    createElement: () => ({ getContext: () => consoleFails ? null : context }),
  } });
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, "document", previous);
    else Reflect.deleteProperty(globalThis, "document");
  });
  const api: EngineApi = {
    ...engine, glsl, sky, particles, tod, reflectionSize, createResources, disposeObject,
    geom: { ...geom, boxPart(...args) { boxes.push(args); return geom.boxPart(...args); } },
    sceneResources(runtime) { scopes++; return sceneResources(runtime); },
    async yieldBuild(s) {
      s.throwIfAborted();
      if (++yields === abortAt) signal.abort(new Error("cancelled build"));
      s.throwIfAborted();
    },
  };
  const baseline = fake.created.length;
  return { fake, THREE, api, signal, baseline, boxes,
    setFailConsole: (next: boolean) => { consoleFails = next; },
    draws: () => draws, vectors: () => vectors, worldUpdates: () => worldUpdates, yields: () => yields, scopes: () => scopes };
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

test("Colosseum disposal frees all prototype, sky, console and instance allocations exactly once", async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "high" });
  assert.deepEqual(scene.dock, { dist: 1.7, height: 1.38, fov: 26 });
  assert.equal(scene.shiftRefAspect, 0.75);
  assert.equal(scene.anchor.parent?.name, "cabin");
  assert.equal(scene.anchor.parent?.position.y, 15);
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

function frameFor(f: ReturnType<typeof fixture>): Frame {
  return { dt: 0.1, time: 0, idle: false, reducedMotion: false, scroll: 0, view: "", quality: "balanced",
    camera: new f.THREE.PerspectiveCamera(), sunDir: new f.THREE.Vector3(0, 1, 0), preset: tod.DEFAULT_PRESETS.day };
}

for (const [index, view] of SCENE_VIEWS.colosseum.entries()) test(view.id + " matches approved curves, shaft, shadows and cabin exclusion", async t => {
  const f = fixture(t), vp = reference.VIEWPOINTS[index]!;
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "balanced", view: view.id });
  t.after(() => scene.dispose());
  assert.equal(f.yields(), 8, "abort matrix covers every build yield");
  assert.equal(scene.views, SCENE_VIEWS.colosseum);
  const cabin = scene.anchor.parent!, shaft = cabin.parent!;
  near(shaft.position.x, vp.shaft.x); near(shaft.position.z, vp.shaft.z);
  near(shaft.rotation.y, -(vp.psiRef * Math.PI) / 180 - 0.58);
  const foundation = f.boxes.find(([, w, h, d]) => w === 4.4 && h === 2.5 && d === 2.6)!;
  near(foundation[5]!, referenceGroundHeight(vp.shaft.x, vp.shaft.z) - 1);
  near(foundation[6]!, 2.25);
  assert.deepEqual(scene.cascades![0]!.center.toArray(), vp.cascade?.center ?? [0, 8, 12]);
  assert.equal(scene.cascades![0]!.radius, vp.cascade?.radius ?? 128);
  assert.equal(scene.cascades![0]!.range, 1200); assert.equal(scene.cascades![0]!.bias, 0.12);
  assert.deepEqual(scene.cascades![1]!.center.toArray(), [0, 0, 0]);
  assert.equal(scene.cascades![1]!.radius, 1500);
  const frame = frameFor(f), pose = scene.pose!, sphere = scene.exclude!()!;
  const vectors = f.vectors(), allocations = f.fake.created.length, updates = f.worldUpdates();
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
    assert.equal(scene.exclude!(), sphere);
    near(sphere.x, vp.shaft.x + Math.sin(shaft.rotation.y) * 0.1);
    near(sphere.y, cabin.position.y + 1.2);
    near(sphere.z, vp.shaft.z + Math.cos(shaft.rotation.y) * 0.1);
    assert.equal(sphere.w, 1.45);
  }
  assert.equal(f.worldUpdates() - updates, 201);
  for (const s of [2, 1, 0.5, -1, 0]) {
    frame.scroll = s; scene.update!(frame);
    near(cabin.position.y, reference.curve(vp.keys.y, Math.min(1, Math.max(0, s))));
  }
  const draws = f.draws(), y = cabin.position.y, restingPose = { ...pose };
  for (let i = 0; i < 600; i++) { frame.time += 0.1; scene.update!(frame); scene.exclude!(); }
  assert.equal(cabin.position.y, y); assert.deepEqual(pose, restingPose);
  assert.equal(f.draws(), draws, "zero scroll never drifts or redraws the console");
  assert.equal(f.fake.created.length, allocations); assert.equal(f.vectors(), vectors, "ticks allocate no vectors");
  const head = cabin.localToWorld(new f.THREE.Vector3(-0.55, 1.4, -0.55));
  assert.equal(scene.sunVisibility!(head, new f.THREE.Vector3(0, 1, 0)), 0);
  assert.equal(scene.sunVisibility!(head, new f.THREE.Vector3(0, -1, 0)), 1);
});

for (const view of [undefined, "", "unknown", "outlook"]) test("Colosseum initial fallback: " + String(view), async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "low", view });
  t.after(() => scene.dispose());
  const anchor = scene.anchor, cascades = scene.cascades, n = f.fake.created.length;
  assert.equal(anchor.parent!.position.y, 15);
  for (const id of ["", "unknown", "outlook", "grand-rim"]) assert.equal(scene.setView!(id), false);
  assert.equal(scene.anchor, anchor); assert.equal(scene.cascades, cascades);
  assert.equal(f.fake.created.length, n); assert.equal(f.scopes(), 2);
});

test("view switches replace only their child scope, apply current scroll immediately, and dispose exactly once", async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "high" });
  t.after(() => scene.dispose());
  const frame = frameFor(f); frame.scroll = 0.63; scene.update!(frame);
  const pose = scene.pose, light = scene.interiorLight;
  const world = scene.scene.children.filter(o => o !== scene.anchor.parent!.parent);
  const order = [1, 2, 3, 4, 0];
  for (const index of order) {
    const view = SCENE_VIEWS.colosseum[index]!;
    const oldCabin = scene.anchor.parent!, oldShaft = oldCabin.parent!, oldShade = scene.sunVisibility;
    const oldResources: { disposed: number }[] = [];
    oldShaft.traverse(o => {
      if (o.geometry) oldResources.push(o.geometry as unknown as { disposed: number });
      if (o.material) {
        assert.ok(!Array.isArray(o.material)); oldResources.push(o.material as unknown as { disposed: number });
      }
    });
    assert.equal(scene.setView!(view.id), true);
    assert.equal(oldShaft.parent, null); assert.ok(!scene.scene.children.includes(oldShaft));
    assert.ok(oldResources.every(r => r.disposed === 1));
    assert.notEqual(scene.anchor.parent, oldCabin); assert.notEqual(scene.sunVisibility, oldShade);
    assert.equal(scene.pose, pose); assert.equal(scene.interiorLight, light);
    assert.equal(light!.parent, scene.anchor.parent);
    const vp = reference.VIEWPOINTS[index]!;
    near(scene.anchor.parent!.position.y, reference.curve(vp.keys.y, frame.scroll));
    near(scene.pose!.fov, reference.curve(vp.keys.fov, frame.scroll));
    assert.deepEqual(scene.cascades![0]!.center.toArray(), vp.cascade?.center ?? [0, 8, 12]);
    assert.equal(scene.cascades![0]!.radius, vp.cascade?.radius ?? 128);
    assert.ok(world.every(o => scene.scene.children.includes(o)), "world/sky are retained");
    const currentCascades = scene.cascades, currentAnchor = scene.anchor, count = f.fake.created.length;
    assert.equal(scene.setView!(view.id), false);
    assert.equal(scene.cascades, currentCascades); assert.equal(scene.anchor, currentAnchor);
    assert.equal(f.fake.created.length, count);
  }
  assert.equal(scene.setView!("foreign"), false);
  assert.equal(f.scopes(), 7, "one main scope plus one child per effective view");
  scene.dispose(); scene.dispose(); scene.sky!.dispose();
  assert.equal(scene.exclude!(), null); assert.equal(scene.setView!("sunbeam"), false);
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

test("elevator console redraws only on nearest-level/direction changes and selects the nearest level", t => {
  const f = fixture(t), scope = sceneResources(f.THREE);
  t.after(() => scope.dispose());
  const lift = createElevator(scope.THREE, f.api, { levels: [4, 19, 34], name: "test-lift" });
  assert.equal(lift.group.name, "test-lift");
  assert.deepEqual(MULLIONS_OPEN, [Math.PI / 2, Math.PI, (3 * Math.PI) / 2]);
  const material = lift.group.children[0]!.material as ShaderMaterial;
  const check = (y: number, dir: number, redraw: boolean, level: number) => {
    const before = f.draws(); lift.update(y, dir);
    assert.equal(f.draws() > before, redraw);
    assert.equal(material.uniforms.uLevelSel!.value, level);
  };
  check(4, 0, false, 0); check(5, 2, true, 0); check(6, 1, false, 0);
  check(6, -2, true, 0); check(7, -1, false, 0); check(12, -1, true, 1);
  check(19, 1, true, 1); check(19, -1, false, 1); check(34, 0, true, 2);
  check(100, 0, false, 2); assert.equal(lift.cabin.position.y, 34);
  check(-100, 0, true, 0); assert.equal(lift.cabin.position.y, 4);
});

test("glass retro-glare suppression stays verbatim with the approved shader", () => {
  const source = readFileSync(new URL("elevator.mjs", mockRoot), "utf8");
  const start = source.indexOf("  // Front-lit docked"), end = source.indexOf("  // anime shine streaks", start);
  assert.ok(elevatorShaders(glsl).GLASS_FRAG.includes(source.slice(start, end)));
});

test("setView preserves the active elevator on build failure and recovers on retry", async t => {
  const f = fixture(t);
  const scene = await createScene({ THREE: f.THREE, engineApi: f.api, signal: f.signal.signal, quality: "low", view: "grand-rim" });
  t.after(() => scene.dispose());
  const prevAnchor = scene.anchor, prevCascades = scene.cascades, prevLightParent = scene.interiorLight!.parent;
  const beforeFail = f.fake.created.length;
  f.setFailConsole(true);
  assert.throws(() => scene.setView!("sunbeam"), /Canvas2D/);
  assert.equal(scene.anchor, prevAnchor, "previous elevator stays active after failed switch");
  assert.equal(scene.cascades, prevCascades);
  assert.equal(scene.interiorLight!.parent, prevLightParent);
  assert.deepEqual(f.fake.created.slice(beforeFail).filter(r => r.disposed !== 1), [], "failed scope resources disposed");
  f.setFailConsole(false);
  assert.equal(scene.setView!("sunbeam"), true, "retry of target view succeeds");
  assert.notEqual(scene.anchor, prevAnchor);
  scene.dispose();
  assert.deepEqual(f.fake.created.slice(f.baseline).filter(r => r.disposed !== 1), []);
});
