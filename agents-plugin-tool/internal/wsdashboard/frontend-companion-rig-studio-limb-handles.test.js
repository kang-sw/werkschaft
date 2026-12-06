const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

// Classic glue for Phase 3 direct manipulation: default-hidden translate TransformControls,
// camera-plane object drags with held axis locks, and limb-handle routing into workspace.limbs.
async function fixture() {
  const { createStudioStageAuthoring } = await import("../../frontend/src/lib/companion-rig-studio-author/stage.ts");
  const { bindGizmo } = await import("../../frontend/src/lib/companion-rig-studio-author/gizmo.ts");
  const engine = await import("../../frontend/src/companion-clip-v2.ts");
  const { THREE: { Vector3, PerspectiveCamera } } = await import("./assets/companion-rig-studio-runtime.mjs");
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
    const ev = { type, target: canvas, button: 0, clientX: 200, clientY: 200, pointerId: 1, preventDefault() {}, stopImmediatePropagation() {}, ...extra };
    for (const l of docListeners) if (l.type === type && l.capture) l.fn(ev);
    for (const fn of listeners.get(type) || []) fn(ev);
    for (const l of docListeners) if (l.type === type && !l.capture) l.fn(ev);
  }
  class Quaternion {
    constructor() { this.fromArray([0, 0, 0, 1]); }
    fromArray(a) { [this.x, this.y, this.z, this.w] = a; return this; }
    toArray() { return [this.x, this.y, this.z, this.w]; }
    copy(q) { return this.fromArray(q.toArray()); }
  }
  class Object3D {
    constructor() { this.position = new Vector3(); this.quaternion = new Quaternion(); this.scale = new Vector3(1, 1, 1); this.children = []; this.userData = {}; this.visible = true; }
    add(...items) { for (const o of items) { o.parent = this; this.children.push(o); } }
    remove(...items) { this.children = this.children.filter(c => !items.includes(c)); }
    updateMatrixWorld() {} updateWorldMatrix() {}
    getWorldPosition(p) { return p.copy(this.position); } getWorldQuaternion(q) { return q.copy(this.quaternion); }
  }
  class Mesh extends Object3D { constructor(geometry, material) { super(); this.geometry = geometry; this.material = material; } }
  class Geometry { dispose() {} setFromPoints(points) { this.points = points.map(p => p.toArray()); return this; } }
  class Material { constructor(options) { Object.assign(this, options); } dispose() {} }
  let hits = [], tc;
  const orbit = { enabled: true };
  class TransformControls extends Object3D {
    constructor() { super(); tc = this; this.enabled = true; this.axis = null; this.object = null; this.listeners = {}; }
    setMode(mode) { this.mode = mode; } setSpace(space) { this.space = space; } setSize() {}
    attach(obj) { this.object = obj; } detach() { this.object = null; }
    addEventListener(type, fn) { this.listeners[type] = fn; }
    dispose() {}
  }
  // Orthographic-like picking ray: NDC maps straight onto the world XY plane, looking down −Z.
  class Raycaster {
    setFromCamera(v) { this.ray = { origin: new Vector3(v.x, v.y, 5), direction: new Vector3(0, 0, -1) }; }
    intersectObjects(list) { return hits.filter(h => list.includes(h.object)); }
  }
  const THREE = { Vector3, Quaternion, Object3D, Group: Object3D, Mesh,
    SphereGeometry: Geometry, OctahedronGeometry: Geometry, BoxGeometry: Geometry, BufferGeometry: Geometry, TorusGeometry: Geometry,
    MeshBasicMaterial: Material, LineDashedMaterial: Material, LineBasicMaterial: Material,
    Line: class extends Mesh { computeLineDistances() {} },
    Vector2: class { set(x, y) { this.x = x; this.y = y; return this; } }, Raycaster
  };
  const bones = Object.fromEntries(["hips", "head", "leftLowerArm", "rightLowerArm"].map(name => [name, new Object3D()]));
  const calls = [];
  let focus = null;
  const arm = side => {
    const k = side === "left" ? 1 : -1, base = { side, owner: "transient", suspended: false, available: true };
    const shoulder = [k * .2, 1.4, 0], elbow = [k * .45, 1.4, -.05], wrist = [k * .7, 1.4, 0];
    return [{ ...base, id: `wrist:${side}`, kind: "wrist", position: wrist },
      { ...base, id: `elbow:${side}`, kind: "elbow", position: [k * .45, 1.4, -.4], elbow, shoulder },
      { ...base, id: `swivel:${side}`, kind: "swivel", position: elbow, elbow, shoulder },
      { ...base, id: `palm:${side}`, kind: "palm", position: wrist, rotation: [0, 0, 0, 1], elbow }];
  };
  const limbs = {
    state: () => ({ focus, handFocus: null, fingers: false, autoClavicle: false, autoClavicleApplicable: false,
      handles: [...arm("left"), ...arm("right")], suspendedBones: new Set() }),
    focus(side) { calls.push(["focus", side]); focus = side; }, handFocus(side) { calls.push(["handFocus", side]); },
    subscribe: () => () => {}, begin(id) { calls.push(["begin", id]); return true; },
    move(id, target) { calls.push(["move", id, target]); }, end(commit) { calls.push(["end", commit]); }
  };
  let asset;
  const picks = [];
  const C = { createStudioStageAuthoring, rigStudioPreview: { syncLegacyGizmoPositions() {} }, _rigStudio: { author: { limbs } } };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-rig-studio-stage-gizmos.js"), "utf8"), { window: { WsCompanion: C } });
  const vrm = { humanoid: { getNormalizedBoneNode: name => bones[name] }, update() {} };
  const ctrl = C.rigStudioStageGizmos.createController({ getVrm: () => vrm, getBoneNames: () => Object.keys(bones),
    getProps: () => null, getRuntime: () => ({ THREE }), getAuthorAsset: () => asset, getPlayingKind: () => "clip", isPlaying: () => false, isInLoop: () => false,
    getClipPreview: () => ({ authorFrame: () => ({ total: 0, host: { anchor: () => ({ position: [0, 1, 0], rotation: [0, 0, 0, 1] }) } }) }),
    boneWorld: name => bones[name]?.position.toArray(), getCalibrationPropId: () => "",
    onGizmoSelect: pick => picks.push(pick), onCameraPivot() {}, requestRender() {}, markActive() {}
  });
  ctrl.init({ THREE, TransformControls, camera: new PerspectiveCamera(26, 4 / 3, .05, 30), canvas, scene: new Object3D(), disposables: [], getOrbit: () => orbit });
  const step = ["ik", "hand_l", ["rel", "hips", 1, 1, 3], { pole: ["rel", "hips", 4, 4, 6] }];
  async function select(slot = "target", view) {
    const raw = { schema: "ws-companion-clip/v2", key: "limbs", dur: 1, steps: [["at", 0], step] };
    const closure = await engine.loadClipClosure("limbs", async () => JSON.stringify(raw));
    asset = { engine, document: closure.clips.get("limbs").document, program: engine.compileClosure(closure), duration: 1, loop: null };
    ctrl.setAuthorGizmo(bindGizmo(asset.document, 1, slot), step, view);
  }
  const limbRoot = () => ctrl.getGroup().children.find(c => c.name === "ws-rig-studio-limb-handles");
  return { ctrl, select, emit, calls, picks, orbit, get tc() { return tc; }, limbRoot,
    hit(objects) { hits = objects.map(object => ({ object })); },
    target: () => ctrl.getGroup().children.find(m => m.userData.gizmo === "look"),
    // Entry order per side: palm tilt, roll, roll, wrist, elbow, swivel (limb-viewport.ts).
    limbMesh: index => limbRoot().children.find(m => m.userData.limbEntry === index) };
}

test("translate TransformControls stay attached but hidden; T-axes and rotate mode bring them back", async () => {
  const f = await fixture();
  await f.select();
  // The controller runs in a vm realm; compare plain JSON shapes.
  const axes = () => JSON.parse(JSON.stringify(f.ctrl.getDebugState().transformAxes));
  assert.equal(f.ctrl.getDebugState().directDrag, true);
  assert.ok(f.limbRoot(), "limb handle layer is built under the gizmo group");
  assert.equal(f.tc.object, f.target(), "the cue target stays attached, so axes remain reachable");
  assert.equal(f.tc.mode, "translate");
  assert.deepEqual(axes(), { shown: false, visible: false, enabled: false });
  f.ctrl.authorMethods().setTransformAxesVisible(true);
  assert.equal(f.ctrl.authorMethods().isTransformAxesVisible(), true);
  assert.deepEqual(axes(), { shown: true, visible: true, enabled: true });
  f.ctrl.authorMethods().setTransformAxesVisible(false);
  assert.deepEqual(axes(), { shown: false, visible: false, enabled: false });
  await f.select("target", { transformMode: "rotate", space: "world", editable: true });
  assert.equal(f.tc.mode, "rotate");
  assert.deepEqual(axes(), { shown: false, visible: true, enabled: true }, "rotate rings are unchanged");
  f.ctrl.dispose();
});

test("the attached object drags in the camera plane, honors a held axis, and Esc cancels", async () => {
  const f = await fixture();
  await f.select();
  const start = f.target().position.toArray();
  f.hit([f.target()]);
  f.emit("pointerdown");
  assert.equal(f.orbit.enabled, false, "the direct press owns the gesture");
  f.emit("pointermove", { clientX: 210 });
  assert.equal(f.ctrl.isDragging(), true);
  const moved = f.target().position.toArray();
  assert.ok(Math.abs(moved[0] - start[0] - 2 * 10 / 640) < 1e-9 && moved[1] === start[1] && moved[2] === start[2], JSON.stringify(moved));
  f.emit("keydown", { code: "Escape" });
  assert.deepEqual(f.target().position.toArray(), start, "Esc restores the press position");
  assert.equal(f.ctrl.isDragging(), false);
  f.emit("pointerup");
  assert.equal(f.orbit.enabled, true);

  f.emit("pointerdown");
  f.emit("keydown", { code: "KeyY" });
  f.emit("pointermove", { clientX: 230, clientY: 190 });
  const locked = f.target().position.toArray();
  assert.ok(locked[0] === start[0] && Math.abs(locked[1] - start[1] - 2 * 10 / 480) < 1e-9 && locked[2] === start[2], JSON.stringify(locked));
  f.emit("pointerup");
  f.emit("keyup", { code: "KeyY" });
  assert.deepEqual(f.target().position.toArray(), locked, "pointer up commits");
  f.ctrl.dispose();
});

test("limb handles route presses into workspace.limbs: a click focuses, a drag is one transaction", async () => {
  const f = await fixture();
  await f.select();
  f.ctrl.setAuthorGizmo(null);
  f.ctrl.setAuthorBoneEditable(true);
  f.hit([f.limbMesh(3)]);
  f.emit("pointerdown");
  f.emit("pointerup");
  assert.deepEqual(f.calls, [["focus", "left"]]);
  f.calls.length = 0;
  f.emit("pointerdown");
  f.emit("pointermove", { clientX: 210 });
  assert.equal(f.ctrl.isDragging(), true);
  assert.equal(f.ctrl.getDebugState().limbHandles.dragging, "wrist:left");
  f.emit("pointerup");
  assert.deepEqual(f.calls.map(c => c[0]), ["begin", "move", "end"]);
  assert.equal(f.calls[0][1], "wrist:left");
  assert.equal(f.calls[1][1], "wrist:left");
  assert.ok(Math.abs(f.calls[1][2].position[0] - .7 - 2 * 10 / 640) < 1e-9, JSON.stringify(f.calls[1][2]));
  assert.deepEqual(f.calls[2], ["end", true]);
  assert.equal(f.picks.length, 0, "limb presses never reach cue/bone selection");
  assert.equal(f.orbit.enabled, true);
  f.ctrl.dispose();
});

test("limb Escape cancels the transaction and held keys update its active lock", async () => {
  const f = await fixture();
  await f.select();
  f.ctrl.setAuthorGizmo(null);
  f.ctrl.setAuthorBoneEditable(true);
  f.hit([f.limbMesh(3)]);
  f.emit("pointerdown");
  f.emit("pointermove", { clientX: 220, clientY: 190 });
  assert.equal(f.ctrl.getDebugState().limbHandles.dragging, "wrist:left");
  f.emit("keydown", { code: "KeyX" });
  const moved = f.calls.filter(c => c[0] === "move").at(-1)[2].position;
  assert.ok(Math.abs(moved[0] - .7) > 1e-6);
  assert.equal(moved[1], 1.4, "a held key reprojects the active drag onto world X");
  assert.equal(moved[2], 0);
  f.emit("keydown", { code: "Escape" });
  assert.deepEqual(f.calls.at(-1), ["end", false]);
  assert.equal(f.ctrl.getDebugState().limbHandles.dragging, null);
  assert.equal(f.orbit.enabled, true);
  f.emit("pointerup");
  assert.equal(f.calls.filter(c => c[0] === "end").length, 1, "pointer release cannot commit the cancelled gesture");
  f.ctrl.dispose();
});
