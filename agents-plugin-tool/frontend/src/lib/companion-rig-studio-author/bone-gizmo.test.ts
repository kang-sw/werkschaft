import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { test } from "node:test";
import vm from "node:vm";

const { readAssetSource } = createRequire(import.meta.url)(
  "../../../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };
import { eulerXYZ, multiply, inverse, rotate, toVrm0 } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { isHumanoidBone } from "../companion-clip-v2/validate.ts";
import { createStudioStageAuthoring } from "./stage.ts";
import { HUMANOID_BONES, discoverHumanoidBones, mirrorBone, mirrorPose, copyPose, pastePose,
  resetPose, normalizedBoneRotation, localBoneQuaternion } from "./bone-gizmo.ts";
import type { GizmoBinding } from "./gizmo.ts";
import type { BoneGizmoEdit, HumanoidPose } from "./bone-gizmo.ts";

function near(actual: readonly number[], expected: readonly number[], epsilon = 1e-8) {
  assert.equal(actual.length, expected.length);
  actual.forEach((value, index) => assert.ok(Math.abs(value - expected[index]!) < epsilon, `${actual} != ${expected}`));
}
function sameRotation(actual: Quat, expected: Quat) {
  const sign = actual.reduce((sum, value, i) => sum + value * expected[i]!, 0) < 0 ? -1 : 1;
  near(actual, expected.map(value => value * sign));
}

test("discovers all 55 canonical normalized nodes and skips every missing optional node", () => {
  assert.equal(HUMANOID_BONES.length, 55);
  assert.equal(new Set(HUMANOID_BONES).size, 55);
  assert.ok(HUMANOID_BONES.every(isHumanoidBone));
  for (const absent of HUMANOID_BONES) {
    const found = discoverHumanoidBones({ getNormalizedBoneNode: name => name === absent ? null : { name } });
    assert.equal(found.size, 54);
    assert.ok(!found.has(absent));
    assert.ok([...found].every(([name, node]) => node.name === name));
  }
  assert.equal(discoverHumanoidBones(null).size, 0);
  assert.equal(discoverHumanoidBones(undefined).size, 0);
});

test("pose mirror swaps every side pair and flips yaw and roll including fingers, eyes and legs", () => {
  const pose: HumanoidPose = Object.fromEntries(HUMANOID_BONES.map((name, i) => [name, [i + 1, i + 2, i + 3]]));
  const mirrored = mirrorPose(pose);
  assert.deepEqual(mirrorPose(mirrored), pose);
  for (const [name, value] of Object.entries(pose)) {
    assert.ok(isHumanoidBone(mirrorBone(name)));
    near(mirrored[mirrorBone(name)]!, [value[0], -value[1], -value[2]]);
    const q = eulerXYZ(value);
    sameRotation(eulerXYZ(mirrored[mirrorBone(name)]!), [q[0], -q[1], -q[2], q[3]]);
  }
  assert.deepEqual(mirrorPose({ leftIndexDistal: [15, -4, 2] }), { rightIndexDistal: [15, 4, -2] });
});

test("copy, filtered paste and selected/full reset preserve independent standard pose state", () => {
  const original: HumanoidPose = { head: [3, 4, 5], hips: [1, 2, 3], leftFoot: [8, 9, 10] };
  const clipboard = copyPose(original);
  clipboard.head![0] = 99;
  assert.equal(original.head![0], 3);
  const pasted = pastePose(original, { head: [7, 8, 9], jaw: [1, 2, 3] });
  assert.deepEqual(pasted, { ...original, head: [7, 8, 9] });
  pasted.hips![0] = 100;
  assert.equal(original.hips![0], 1);
  assert.deepEqual(resetPose(original, "head"), { ...original, head: [0, 0, 0] });
  assert.ok(Object.values(resetPose(original)).every(value => value.every(n => n === 0)));
  assert.deepEqual(resetPose(original, "jaw"), original);
  assert.deepEqual(copyPose({ unknown: [1, 2, 3], head: [NaN, 0, 0] }), {});
  assert.deepEqual(pastePose({}, { jaw: [1, 2, 3] }, ["jaw"]), { jaw: [1, 2, 3] });
});

test("normalized XYZ degrees undo VRM0 conjugation including both gimbal-lock poles", () => {
  for (const angles of [[12, -23, 34], [45, 90, -67], [11, -90, 33], [0, 0, 0]] as Vec3[]) {
    const q = eulerXYZ(angles);
    sameRotation(eulerXYZ(normalizedBoneRotation(q)), q);
    sameRotation(eulerXYZ(normalizedBoneRotation(toVrm0(q), true)), q);
  }
  near(normalizedBoneRotation([0, 0, 0, 0]), [0, 0, 0]);
  const parent = eulerXYZ([25, -10, 37]), local = eulerXYZ([12, 8, -24]);
  sameRotation(localBoneQuaternion(multiply(parent, local), parent), local);
});

interface TestVector {
  x: number; y: number; z: number;
  set(x: number, y: number, z: number): TestVector;
  fromArray(value: readonly number[]): TestVector;
  toArray(): [number, number, number];
  copy(value: TestVector): TestVector;
}
interface TestQuaternion {
  fromArray(value: readonly number[]): TestQuaternion;
  toArray(): Quat;
  copy(value: TestQuaternion): TestQuaternion;
}
interface TestNode {
  position: TestVector;
  quaternion: TestQuaternion;
  parent: TestNode | null;
  children: TestNode[];
  visible: boolean;
  userData: { gizmo?: string; bone?: string };
  add(...nodes: TestNode[]): void;
  getWorldPosition(target: TestVector): TestVector;
  getWorldQuaternion(target: TestQuaternion): TestQuaternion;
}
interface TestTransform {
  object: TestNode | null;
  mode: string;
  space: string;
  axis: string | null;
  emit(type: string, value?: boolean): void;
}
interface Controller {
  init(context: unknown): void;
  syncGizmoPositions(): void;
  syncGizmoAttachment(active?: boolean): void;
  selectAuthorBone(name: string | null): boolean;
  getSelectedAuthorBone(): string | null;
  setAuthorBoneEditable(flag: boolean): void;
  setJointDotsVisible(flag: boolean): void;
  setAuthorTransform(mode: string, space: string): void;
  setAuthorGizmo(binding: GizmoBinding | null): void;
  getHumanoidPose(): HumanoidPose;
  getAuthorHipsPosition(): Vec3 | undefined;
  getAuthorBoneEdit(): BoneGizmoEdit | undefined;
  getGroup(): TestNode;
  dispose(): void;
}

// Scene doubles keep the real controller, author stage and engine quaternion math.
// Events are driven synchronously, so callbacks establish drag ordering.
function controllerFixture(vrm0 = false) {
  const classes = vm.runInNewContext(`
    class Vector {
      constructor(x=0,y=0,z=0) { this.set(x,y,z); }
      set(x,y,z) { this.x=x; this.y=y; this.z=z; return this; }
      fromArray(a) { return this.set(...a); }
      toArray() { return [this.x,this.y,this.z]; }
      copy(v) { return this.fromArray(v.toArray()); }
      setScalar(n) { return this.set(n,n,n); }
    }
    class Quaternion {
      constructor() { this.value=[0,0,0,1]; }
      set(...v) { this.value=v; return this; }
      fromArray(v) { this.value=[...v]; return this; }
      toArray() { return [...this.value]; }
      copy(q) { return this.fromArray(q.toArray()); }
    }
    class Object3D {
      constructor() {
        this.position=new Vector(); this.quaternion=new Quaternion(); this.scale=new Vector(1,1,1);
        this.children=[]; this.parent=null; this.userData={}; this.visible=true;
      }
      add(...nodes) { for(const n of nodes) { n.parent=this; this.children.push(n); } }
      getWorldPosition(v) {
        const p=this.parent?.getWorldPosition(new Vector()).toArray() || [0,0,0];
        const q=this.parent?.getWorldQuaternion(new Quaternion()).toArray() || [0,0,0,1];
        return v.fromArray(rotate(this.position.toArray(),q).map((n,i)=>n+p[i]));
      }
      getWorldQuaternion(q) {
        return q.fromArray(this.parent ? multiply(this.parent.getWorldQuaternion(new Quaternion()).toArray(),this.quaternion.toArray()) : this.quaternion.toArray());
      }
      worldToLocal(v) {
        const p=this.getWorldPosition(new Vector()).toArray();
        return v.fromArray(rotate(v.toArray().map((n,i)=>n-p[i]),inverse(this.getWorldQuaternion(new Quaternion()).toArray())));
      }
      updateMatrixWorld() {} updateWorldMatrix() {}
    }
    class Mesh extends Object3D { constructor(geometry,material) { super(); this.geometry=geometry; this.material=material; } }
    class Geometry { dispose() {} }
    class Material { constructor(options) { Object.assign(this,options); } dispose() {} }
    class Transform extends Object3D {
      constructor() { super(); this.object=null; this.listeners={}; this.axis=null; Transform.latest=this; }
      setMode(mode) { this.mode=mode; } setSpace(space) { this.space=space; } setSize() {}
      addEventListener(type,fn) { this.listeners[type]=fn; }
      emit(type,value) { this.listeners[type]?.({value}); }
      attach(object) { this.object=object; } detach() { this.object=null; }
      getHelper() { return new Object3D(); } dispose() {}
    }
    class Raycaster {
      constructor() { Raycaster.latest=this; this.hits=[]; }
      setFromCamera() {} intersectObjects(visible) { return this.hits.filter(h=>visible.includes(h.object)); }
    }
    ({THREE:{Group:Object3D,Object3D,Mesh,Quaternion,SphereGeometry:Geometry,BoxGeometry:Geometry,
      OctahedronGeometry:Geometry,MeshBasicMaterial:Material,Raycaster,Vector2:Vector},Transform})
  `, { rotate, inverse, multiply }) as {
    THREE: { Group: new () => TestNode; Object3D: new () => TestNode;
      Quaternion: new () => TestQuaternion; Raycaster: { latest: { hits: { object: TestNode }[] } } };
    Transform: { latest: TestTransform };
  };
  const listeners = new Map<string, (event: { button: number; clientX: number; clientY: number }) => void>();
  const canvas = { addEventListener: (type: string, fn: typeof listeners extends Map<string, infer F> ? F : never) => listeners.set(type, fn),
    removeEventListener: (type: string) => listeners.delete(type), getBoundingClientRect: () => ({ left: 0, top: 0, width: 400, height: 400 }) };
  const root = new classes.THREE.Group();
  root.position.set(0.1, -0.2, 0.3);
  root.quaternion.fromArray(eulerXYZ([10, 20, -15]));
  const nodes = new Map<string, TestNode>();
  for (const name of ["hips", "head", "leftIndexDistal", "rightFoot", "jaw"]) {
    const node = new classes.THREE.Object3D();
    node.position.set(0.01, 1.2, 0.1);
    const q = eulerXYZ([12, -23, 34]);
    node.quaternion.fromArray(vrm0 ? toVrm0(q) : q);
    root.add(node); nodes.set(name, node);
  }
  let playing = false, kind = "clip", vrm = { humanoid: { getNormalizedBoneNode: (name: string) => nodes.get(name) }, meta: { metaVersion: vrm0 ? "0" : "1" }, update() {} };
  const hipsBase = nodes.get("hips")!.getWorldPosition(new classes.THREE.Object3D().position).toArray(), hipsRatio = 1.2;
  const events: unknown[] = [];
  const C = { createStudioStageAuthoring, rigStudioPreview: { syncLegacyGizmoPositions() {} }, rigStudioStageGizmos: undefined as unknown as { createController(opts: unknown): Controller } };
  vm.runInNewContext(readAssetSource("wsdashboard", "dashboard-companion-rig-studio-stage-gizmos.js"), { window: { WsCompanion: C } });
  const controller = C.rigStudioStageGizmos.createController({ getVrm: () => vrm, getBoneNames: () => HUMANOID_BONES,
    getAuthorAsset: () => ({}), getPlayingKind: () => kind, isPlaying: () => playing, getClipPreview: () => ({ authorFrame: () => ({ total: 0, host: { base: () => ({ hips: hipsBase, hipsHeightRatio: hipsRatio }) } }) }),
    getActivePropId: () => "none", getClipEditable: () => false,
    boneWorld: (name: string) => nodes.get(name)?.getWorldPosition(new classes.THREE.Object3D().position).toArray(),
    onGizmoSelect: (event: unknown) => events.push(event), onGizmoDrag: (event: unknown) => events.push(event),
    onGizmoDragState: (value: boolean) => events.push(value), requestRender() {}, markActive() {}, isInLoop: () => false,
    getProps() {}, getRuntime() {}, getFraming: () => ({}), getArmChains: () => ({}), getCurrentKeyframe() {}, getCurrentSample() {} });
  const orbit = { enabled: true };
  controller.init({ ...classes, TransformControls: classes.Transform, scene: new classes.THREE.Group(), camera: {}, canvas, disposables: [], getOrbit: () => orbit });
  return { controller, nodes, root, events, listeners, orbit, hipsBase, hipsRatio, transform: classes.Transform.latest,
    ray: classes.THREE.Raycaster.latest, setPlaying(value: boolean) { playing = value; }, setKind(value: string) { kind = value; },
    reload() { vrm = { ...vrm }; controller.syncGizmoAttachment(false); } };
}

test("controller selects normalized markers, keeps selected proxy on resample, and rejects absent names", () => {
  const f = controllerFixture();
  f.controller.setAuthorBoneEditable(true);
  const markers = f.controller.getGroup().children.filter(node => node.userData.bone);
  assert.equal(markers.length, 55);
  // Joint dots are a View overlay that defaults off; enable them to pick markers.
  assert.equal(markers.filter(node => node.visible).length, 0);
  f.controller.setJointDotsVisible(true);
  assert.deepEqual([...markers].filter(node => node.visible).map(node => node.userData.bone).sort(), [...f.nodes.keys()].sort());
  assert.equal(f.controller.selectAuthorBone("leftToes"), false);
  assert.equal(f.controller.selectAuthorBone("leftIndexDistal"), true);
  assert.equal(f.transform.mode, "rotate");
  assert.equal(f.transform.space, "local");
  const proxy = f.transform.object!;
  f.nodes.get("leftIndexDistal")!.position.set(1, 2, 3);
  f.controller.syncGizmoAttachment(false);
  assert.equal(f.transform.object, proxy);
  assert.equal(f.controller.getSelectedAuthorBone(), "leftIndexDistal");
  const expected = rotate(f.nodes.get("leftIndexDistal")!.position.toArray(), f.root.quaternion.toArray())
    .map((value, i) => value + f.root.position.toArray()[i]!);
  near(proxy.position.toArray(), expected);
  const picked = markers.find(node => node.userData.bone === "jaw")!;
  f.ray.hits = [{ object: picked }];
  f.listeners.get("pointerdown")!({ button: 0, clientX: 100, clientY: 100 });
  assert.equal(f.controller.getSelectedAuthorBone(), "jaw");
  f.controller.setAuthorGizmo(null);
  assert.equal(f.controller.getSelectedAuthorBone(), "jaw");
  f.controller.setAuthorGizmo({ stepIndex: 0, slot: "target", mode: "vector", path: ["steps", 0, 1], basis: { kind: "world" } });
  assert.equal(f.controller.getSelectedAuthorBone(), null);
  assert.equal(f.transform.mode, "translate");
  assert.equal(f.controller.getAuthorBoneEdit(), undefined);
  f.controller.selectAuthorBone("head");
  f.reload();
  assert.equal(f.controller.getSelectedAuthorBone(), null);
  f.controller.dispose();
  assert.equal(f.listeners.size, 0);
});

test("FK proxy rotations preserve parent frame, VRM version and existing draft-edit callbacks", () => {
  for (const vrm0 of [false, true]) for (const space of ["local", "world"]) {
    const f = controllerFixture(vrm0);
    f.controller.setAuthorBoneEditable(true);
    f.controller.selectAuthorBone("leftIndexDistal");
    f.controller.setAuthorTransform("rotate", space);
    assert.equal(f.transform.space, space);
    const local = eulerXYZ([27, -13, 42]);
    const actualLocal = vrm0 ? toVrm0(local) : local;
    const world = multiply(f.root.quaternion.toArray(), actualLocal);
    f.transform.emit("dragging-changed", true);
    assert.equal(f.orbit.enabled, false);
    f.transform.object!.quaternion.fromArray(world);
    f.transform.emit("objectChange");
    near(f.controller.getAuthorBoneEdit()!.rotation, [27, -13, 42]);
    assert.equal(f.controller.getAuthorBoneEdit()!.position, undefined);
    assert.ok(f.events.some(event => typeof event === "object" && event !== null && (event as {kind?: string}).kind === "v2"));
    f.transform.emit("dragging-changed", false);
    assert.equal(f.orbit.enabled, true);
    near(f.controller.getHumanoidPose().leftIndexDistal!, [27, -13, 42]);
  }
});

test("hips translate defaults, world readback, playback and read-only guards detach handles", () => {
  const f = controllerFixture();
  assert.equal(f.controller.selectAuthorBone("hips"), true);
  assert.equal(f.transform.object, null);
  f.controller.setAuthorBoneEditable(true);
  assert.equal(f.transform.mode, "translate");
  f.controller.setAuthorTransform("translate", "world");
  f.transform.emit("dragging-changed", true);
  f.transform.object!.position.set(0.5, 1.7, -0.4);
  f.transform.emit("objectChange");
  const expected = [0.5, 1.7, -0.4].map((value, i) => (value - f.hipsBase[i]!) / f.hipsRatio);
  near(f.controller.getAuthorBoneEdit()!.position!, expected);
  near(f.controller.getAuthorHipsPosition()!, expected);
  f.transform.emit("dragging-changed", false);
  f.controller.setAuthorTransform("rotate", "local");
  assert.equal(f.transform.mode, "rotate");
  assert.equal(f.controller.getAuthorBoneEdit()!.position, undefined);
  near(f.controller.getAuthorHipsPosition()!, expected);
  f.setPlaying(true); f.controller.syncGizmoAttachment(false);
  assert.equal(f.transform.object, null);
  f.setPlaying(false); f.controller.syncGizmoAttachment(false);
  assert.ok(f.transform.object);
  f.controller.setAuthorBoneEditable(false);
  assert.equal(f.transform.object, null);
  f.controller.setAuthorBoneEditable(true); f.setKind("vrma"); f.controller.syncGizmoAttachment(false);
  assert.equal(f.transform.object, null);
  assert.equal(f.controller.selectAuthorBone(null), true);
  assert.equal(f.controller.getSelectedAuthorBone(), null);
});


test("preview asset replacement and draft discard use the loaded rig rest, including hips and optional legs", () => {
  const f = controllerFixture(), foot = f.nodes.get("rightFoot")!, hips = f.nodes.get("hips")!;
  const restRotation = foot.quaternion.toArray(), restPosition = hips.position.toArray();
  const original = { foot: eulerXYZ([20, 0, 0]), hips: [0.1, 0, 0] };
  const firstDraft = { foot: eulerXYZ([60, 0, 0]), hips: [0.2, 0, 0] };
  const secondDraft = { hips: [0.3, 0, 0] };
  const captures: { rotation: Quat; position: Vec3 }[] = [];
  let loaded: unknown, initialRotation: Quat, initialPosition: Vec3;
  const C = {
    rigStudioStage: undefined as unknown as { createStage(options: unknown): {
      __primeTest(vrm: unknown): void; applyClipV2(asset: unknown, total: number): void } },
    rigStudioStageGizmos: { createController: () => ({ isDragging: () => false, syncGizmoAttachment() {},
      authorMethods: () => ({ getAuthorBasis() {}, getAuthorEdit() {}, getAuthorLimbContext() {} }) }) },
    rigStudioPreview: {
      createExpressions: () => () => {},
      createClip: () => ({
        // The playback rig captures its initial rotations/hips when the asset changes.
        sample(asset: { foot?: Quat; hips: number[] }) {
          if (asset !== loaded) {
            loaded = asset;
            initialRotation = foot.quaternion.toArray(); initialPosition = hips.position.toArray();
            captures.push({ rotation: initialRotation, position: initialPosition });
          }
          foot.quaternion.fromArray(asset.foot ?? initialRotation);
          hips.position.fromArray(initialPosition.map((value, i) => value + asset.hips[i]! * Math.abs(initialPosition[1])));
        },
      }),
    },
  };
  let source = readAssetSource("wsdashboard", "dashboard-companion-rig-studio-stage.js");
  const hook = "    return {\n      init,";
  assert.ok(source.includes(hook));
  // Expose the real private capture helper to prime a loaded VRM without WebGL/network.
  source = source.replace(hook, "    return {\n      __primeTest(value) { vrm = value; runtime = { THREE: {} }; captureVrmRestPose(); },\n      init,");
  vm.runInNewContext(source, { window: { WsCompanion: C }, document: { hidden: true } });
  const stage = C.rigStudioStage.createStage({ canvas: {} });
  stage.__primeTest({ humanoid: { getNormalizedBoneNode: (name: string) => f.nodes.get(name) }, scene: { updateMatrixWorld() {} } });
  stage.applyClipV2(original, 0);
  sameRotation(foot.quaternion.toArray(), original.foot);
  stage.applyClipV2(firstDraft, 0);
  sameRotation(foot.quaternion.toArray(), firstDraft.foot);
  stage.applyClipV2(secondDraft, 0);
  sameRotation(foot.quaternion.toArray(), restRotation);
  stage.applyClipV2(original, 0);
  sameRotation(foot.quaternion.toArray(), original.foot);
  near(hips.position.toArray(), restPosition.map((value, i) => value + original.hips[i]! * Math.abs(restPosition[1])));
  assert.equal(captures.length, 4);
  for (const capture of captures) { sameRotation(capture.rotation, restRotation); near(capture.position, restPosition); }
});
