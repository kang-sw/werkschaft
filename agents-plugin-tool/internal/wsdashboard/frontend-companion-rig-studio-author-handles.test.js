const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

async function fixture() {
  const { createStudioStageAuthoring } = await import("../../frontend/src/lib/companion-rig-studio-author/stage.ts");
  const { bindGizmo } = await import("../../frontend/src/lib/companion-rig-studio-author/gizmo.ts");
  const engine = await import("../../frontend/src/companion-clip-v2.ts");
  const listeners = new Map(), docListeners = [];
  const doc = {
    addEventListener(type, fn, capture) { docListeners.push({ type, fn, capture }); },
    removeEventListener(type, fn) { const i = docListeners.findIndex(l => l.type === type && l.fn === fn); if (i >= 0) docListeners.splice(i, 1); }
  };
  const canvas = { ownerDocument: doc, contains: node => node === canvas,
    getBoundingClientRect: () => ({ left: 0, top: 0, width: 640, height: 480 }),
    addEventListener(type, fn) { const list = listeners.get(type) || []; list.push(fn); listeners.set(type, list); },
    removeEventListener(type, fn) { const list = listeners.get(type) || []; const i = list.indexOf(fn); if (i >= 0) list.splice(i, 1); }
  };
  function emit(type, extra = {}) {
    const ev = { target: canvas, button: 0, clientX: 200, clientY: 200, pointerId: 1, ...extra };
    for (const l of docListeners) if (l.type === type && l.capture) l.fn(ev);
    for (const fn of listeners.get(type) || []) fn(ev);
    for (const l of docListeners) if (l.type === type && !l.capture) l.fn(ev);
  }
  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.set(x, y, z); }
    set(x, y, z) { Object.assign(this, { x, y, z }); return this; }
    fromArray(a) { return this.set(...a); } toArray() { return [this.x, this.y, this.z]; }
    copy(v) { return this.set(v.x, v.y, v.z); }
  }
  class Quaternion {
    constructor() { this.fromArray([0, 0, 0, 1]); }
    fromArray(a) { [this.x, this.y, this.z, this.w] = a; return this; }
    toArray() { return [this.x, this.y, this.z, this.w]; }
    copy(q) { return this.fromArray(q.toArray()); }
  }
  class Object3D {
    constructor() { this.position = new Vector3(); this.quaternion = new Quaternion(); this.children = []; this.userData = {}; this.visible = true; }
    add(...items) { for (const o of items) { o.parent = this; this.children.push(o); } }
    updateMatrixWorld() {} updateWorldMatrix() {}
    getWorldPosition(p) { return p.copy(this.position); } getWorldQuaternion(q) { return q.copy(this.quaternion); }
  }
  class Mesh extends Object3D { constructor(geometry, material) { super(); this.geometry = geometry; this.material = material; } }
  class Geometry { dispose() {} setFromPoints(points) { this.points = points.map(p => p.toArray()); return this; } }
  class Material { constructor(options) { Object.assign(this, options); } dispose() {} }
  let hits = [], tc;
  const pointerSawEnabled = [], orbit = { enabled: true };
  class TransformControls extends Object3D {
    constructor(camera, dom) {
      super(); tc = this; this.enabled = true; this.axis = null; this.object = null; this.listeners = {};
      // Like real TC, this listener is registered before the controller's canvas listener.
      dom.addEventListener("pointerdown", () => pointerSawEnabled.push(this.enabled));
    }
    setMode(mode) { this.mode = mode; } setSpace(space) { this.space = space; } setSize() {}
    attach(obj) { this.object = obj; } detach() { this.object = null; }
    addEventListener(type, fn) { this.listeners[type] = fn; }
    fire(type, ev) { this.listeners[type]?.(ev); }
    dispose() {}
  }
  const THREE = { Vector3, Quaternion, Object3D, Group: Object3D, Mesh,
    SphereGeometry: Geometry, OctahedronGeometry: Geometry, BoxGeometry: Geometry, BufferGeometry: Geometry,
    MeshBasicMaterial: Material, LineDashedMaterial: Material,
    Line: class extends Mesh { computeLineDistances() { this.distanceUpdates = (this.distanceUpdates || 0) + 1; } },
    Vector2: class { set() {} }, Raycaster: class { setFromCamera() {} intersectObjects(list) { return hits.filter(h => list.includes(h.object)); } }
  };
  const bones = Object.fromEntries(["hips", "head", "leftLowerArm", "rightLowerArm", "leftLowerLeg", "rightLowerLeg"].map(name => [name, new Object3D()]));
  bones.leftLowerArm.position.fromArray([-0.3, 1, 0]); bones.rightLowerArm.position.fromArray([0.3, 1, 0]);
  bones.leftLowerLeg.position.fromArray([-0.2, 0.5, 0]); bones.rightLowerLeg.position.fromArray([0.2, 0.5, 0]);
  const pivots = [], picks = [];
  let asset, stageOptions;
  const C = { createStudioStageAuthoring(options) { stageOptions = options; return createStudioStageAuthoring(options); }, rigStudioPreview: { syncLegacyGizmoPositions() {} } };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-rig-studio-stage-gizmos.js"), "utf8"), { window: { WsCompanion: C } });
  const vrm = { humanoid: { getNormalizedBoneNode: name => bones[name] }, update() {} };
  const ctrl = C.rigStudioStageGizmos.createController({ getVrm: () => vrm, getBoneNames: () => Object.keys(bones),
    getProps: () => null, getRuntime: () => ({ THREE }), getAuthorAsset: () => asset, getPlayingKind: () => "clip", isPlaying: () => false, isInLoop: () => false,
    getClipPreview: () => ({ authorFrame: () => ({ total: 0, host: { anchor: () => ({ position: [0, 1, 0], rotation: [0, 0, 0, 1] }) } }) }),
    boneWorld: name => bones[name]?.position.toArray(), getCalibrationPropId: () => "",
    onGizmoSelect: pick => picks.push(JSON.parse(JSON.stringify(pick))), onCameraPivot: p => pivots.push(Array.from(p)), requestRender() {}, markActive() {}
  });
  ctrl.init({ THREE, TransformControls, camera: new Object3D(), canvas, scene: new Object3D(), disposables: [], getOrbit: () => orbit });
  async function select(step, slot = "target", view) {
    const raw = { schema: "ws-companion-clip/v2", key: "handles", dur: 1, steps: [["at", 0], step] };
    assert.doesNotThrow(() => engine.validateClipV2(JSON.stringify(raw)));
    const closure = await engine.loadClipClosure("handles", async () => JSON.stringify(raw));
    asset = { engine, document: closure.clips.get("handles").document, program: engine.compileClosure(closure), duration: 1, loop: null };
    const binding = bindGizmo(asset.document, 1, slot);
    ctrl.setAuthorGizmo(binding, step, view);
    return binding;
  }
  return { ctrl, select, get stageOptions() { return stageOptions; }, get tc() { return tc; }, bones, picks, pivots, emit, orbit, pointerSawEnabled,
    hit(objects) { hits = objects.map(object => ({ object })); },
    target: () => ctrl.getGroup().children.find(m => m.userData.gizmo === "look"),
    pole: () => ctrl.getGroup().children.find(m => m.userData.slot === "pole"),
    tether: () => ctrl.getGroup().children.find(m => m instanceof THREE.Line)
  };
}

test("author rotation view, orientation, pole attachment, and sampled dashed limb tether", async () => {
  const f = await fixture();
  assert.equal(f.ctrl.focusSelection(), false);
  assert.equal(f.ctrl.isHelpersVisible(), true);
  for (const [effector, joint] of [["hand_l", "leftLowerArm"], ["hand_r", "rightLowerArm"]]) {
    const step = ["ik", effector, ["rel", "hips", 1, 1, 3], { pole: ["rel", "hips", 4, 4, 6], rot: [0, 30, 0] }];
    const binding = await f.select(step, "pole");
    assert.equal(f.tc.object, f.pole());
    assert.equal(f.target().visible, true);
    assert.equal(f.pole().visible, true);
    assert.equal(f.tether().visible, true);
    assert.deepEqual(Array.from(f.tether().geometry.points[0]), f.bones[joint].position.toArray());
    assert.deepEqual(Array.from(f.tether().geometry.points[1]), [4, 5, 6]);
    assert.ok(f.tether().material.dashSize > 0);
    assert.ok(f.tether().distanceUpdates > 0);
    assert.deepEqual(Array.from(f.ctrl.getAuthorBasis(binding).orientation), f.pole().quaternion.toArray());
    assert.equal(f.ctrl.getAttachedGizmo(), "pole");
    f.tc.fire("dragging-changed", { value: true });
    f.pole().position.fromArray([5, 7, 9]);
    f.tc.fire("objectChange", {});
    assert.deepEqual(Array.from(f.ctrl.getAuthorEdit().delta), [1, 2, 3]);
    assert.deepEqual(Array.from(f.tether().geometry.points[1]), [5, 7, 9]);
    f.tc.fire("dragging-changed", { value: false });
  }
  // Foot cues are reserved by v2 validation; exercise the renderer callback directly.
  for (const [effector, joint] of [["foot_l", "leftLowerLeg"], ["foot_r", "rightLowerLeg"]]) {
    f.stageOptions.poleTether([5, 7, 9], effector);
    assert.deepEqual(Array.from(f.tether().geometry.points[0]), f.bones[joint].position.toArray());
  }
  const binding = await f.select(["prop", "phone", ["world", ["lerp", ["rel", "hips", 1, 1, 3], ["rel", "hips", 1, 1, 3], 0.5]], { rot: [0, 20, 0] }], "target",
    { transformMode: "rotate", space: "world", editable: true });
  assert.equal(binding.mode, "readonly");
  assert.equal(f.tc.object, f.target());
  assert.equal(f.tc.mode, "rotate");
  assert.equal(f.tc.space, "world");
  assert.equal(f.pole().visible, false);
  assert.equal(f.tether().visible, false);
  f.tc.fire("dragging-changed", { value: true });
  f.target().quaternion.fromArray([0, 0, 1, 0]);
  assert.equal(f.ctrl.getAuthorEdit().kind, "rotation");
  assert.deepEqual(Array.from(f.ctrl.getAuthorEdit().rotation), [0, 0, 1, 0]);
  f.tc.fire("dragging-changed", { value: false });
  await f.select(["ik", "hand_l", ["rel", "hips", 1, 1, 3]], "target", { transformMode: "rotate", space: "local", editable: false });
  assert.equal(f.tc.object, null);
  assert.equal(f.pole().visible, false);
  assert.equal(f.tether().visible, false);
  assert.equal(f.picks.length, 0, "programmatic cue selections emit no pick");
  f.ctrl.dispose();
});

test("capture unblocks distinct handles and bone picks; helper visibility preserves selection and focus", async () => {
  const f = await fixture(), step = ["ik", "hand_l", ["rel", "hips", 1, 1, 3], { pole: ["rel", "hips", 4, 4, 6] }];
  await f.select(step);
  f.ctrl.setAuthorBoneEditable(true); f.ctrl.setJointDotsVisible(true);
  const bone = f.ctrl.getGroup().children.find(m => m.userData.bone === "head");
  assert.equal(f.ctrl.focusSelection(), true);
  assert.deepEqual(f.pivots.at(-1), [1, 2, 3]);
  f.hit([bone, f.pole()]); f.tc.axis = "X";
  f.emit("pointerdown");
  assert.equal(f.pointerSawEnabled.at(-1), false, "capture disables TC before its pointerdown listener");
  assert.deepEqual(f.picks.at(-1), { kind: "cue", slot: "pole" });
  assert.equal(f.orbit.enabled, false);
  f.emit("pointermove"); assert.equal(f.tc.enabled, false, "pick guard spans the gesture");
  f.emit("pointerup"); assert.equal(f.tc.enabled, true); assert.equal(f.orbit.enabled, true);
  await f.select(step, "pole");
  f.hit([bone, f.target()]); f.emit("pointerdown");
  assert.deepEqual(f.picks.at(-1), { kind: "cue", slot: "target" });
  f.emit("pointercancel"); assert.equal(f.tc.enabled, true);
  f.hit([bone]); f.emit("pointerdown");
  assert.deepEqual(f.picks.at(-1), { kind: "bone", bone: "head" });
  f.emit("pointerup");
  assert.equal(f.ctrl.getSelectedAuthorBone(), "head");
  assert.equal(f.ctrl.focusSelection(), true);
  assert.deepEqual(f.pivots.at(-1), [0, 0, 0]);
  await f.select(step, "pole");
  const before = f.picks.length;
  f.ctrl.setHelpersVisible(false);
  f.hit([f.target(), f.pole(), bone]); f.emit("pointerdown"); f.emit("pointerup");
  assert.equal(f.picks.length, before);
  assert.equal(f.ctrl.getGroup().visible, false);
  assert.equal(f.ctrl.getTcRoot().visible, false);
  assert.equal(f.tc.enabled, false);
  assert.equal(f.tc.object, f.pole());
  assert.equal(f.ctrl.getAttachedGizmo(), "pole");
  assert.equal(f.ctrl.getDebugState().poleHandle.visible, false);
  assert.equal(f.ctrl.focusSelection(), true);
  assert.deepEqual(f.pivots.at(-1), [4, 5, 6]);
  f.ctrl.setHelpersVisible(true);
  assert.equal(f.ctrl.getGroup().visible, true); assert.equal(f.ctrl.getTcRoot().visible, true);
  assert.equal(f.ctrl.getDebugState().poleHandle.visible, true);
  assert.equal(f.ctrl.getDebugState().tcMode, "translate");
  f.ctrl.setAuthorGizmo(null); f.ctrl.selectAuthorBone(null);
  assert.equal(f.ctrl.focusSelection(), false);
  f.ctrl.dispose();
});
