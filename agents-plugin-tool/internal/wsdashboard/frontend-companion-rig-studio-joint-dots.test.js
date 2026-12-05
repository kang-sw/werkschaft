const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

// Joint dots are a View overlay: default off, the selected bone keeps its marker
// and TransformControls attachment, and the toggle never changes selection.
test("rigStudioStageGizmos joint dots default off, keep the selected bone, and toggle unselected markers", () => {
  class Vec { constructor() { this.x = 0; this.y = 0; this.z = 0; } set() { return this; } copy(v) { Object.assign(this, { x: v.x, y: v.y, z: v.z }); return this; } setScalar() { return this; } }
  class Quat { set() { return this; } toArray() { return [0, 0, 0, 1]; } }
  class Object3D {
    constructor() { this.position = new Vec(); this.quaternion = new Quat(); this.scale = new Vec(); this.children = []; this.visible = true; this.userData = {}; }
    add(...items) { this.children.push(...items); }
    updateMatrixWorld() {}
    getWorldPosition(t) { return t.copy(this.position); }
    getWorldQuaternion(t) { return t; }
  }
  class Mesh extends Object3D { constructor(geometry, material) { super(); this.geometry = geometry; this.material = material; } }
  class Thing { constructor(opts) { this.opts = opts; } }
  let attached = null;
  class TransformControls {
    constructor() { this.mode = "translate"; }
    setMode(mode) { this.mode = mode; } setSize() {} setSpace() {} addEventListener() {}
    attach(object) { attached = object; this.object = object; } detach() { attached = null; this.object = null; } dispose() {}
  }
  const THREE = { Object3D, Group: Object3D, Mesh, Quaternion: Quat, Vector2: Vec, Raycaster: Thing,
    SphereGeometry: Thing, BoxGeometry: Thing, OctahedronGeometry: Thing, MeshBasicMaterial: Thing };
  const bones = { hips: new Object3D(), head: new Object3D(), leftHand: new Object3D() };
  const vrm = { humanoid: { getNormalizedBoneNode: name => bones[name] || null }, update() {} };
  let renders = 0;
  const known = {
    getVrm: () => vrm, getAuthorAsset: () => ({ v: 2 }), getPlayingKind: () => "clip-v2", isPlaying: () => false,
    getBoneNames: () => Object.keys(bones), requestRender: () => { renders++; }, getActivePropId: () => "none",
  };
  const opts = new Proxy(known, { get: (target, key) => key in target ? target[key] : () => undefined });
  const context = vm.createContext({ window: { WsCompanion: {
    createStudioStageAuthoring: () => ({ set() {}, enabled: () => false, drag() {} }),
    rigStudioPreview: { syncLegacyGizmoPositions() {} },
  } }, console });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage-gizmos.js"), "utf8"), context);
  const ctrl = context.window.WsCompanion.rigStudioStageGizmos.createController(opts);
  const scene = new Object3D();
  ctrl.init({ THREE, TransformControls, scene, camera: {}, canvas: { addEventListener() {} }, disposables: [], getOrbit: () => null });
  ctrl.setAuthorBoneEditable(true);

  const markers = () => ctrl.getGroup().children.filter(child => child.userData.gizmo === "bone" && child.userData.bone);
  const visible = () => markers().filter(marker => marker.visible).map(marker => marker.userData.bone).sort();
  assert.equal(ctrl.isJointDotsVisible(), false, "joint dots default off");
  assert.equal(markers().length, 3);
  assert.deepEqual(visible(), [], "no unselected joint dots while off");

  assert.equal(ctrl.selectAuthorBone("head"), true, "inspector selection works with dots off");
  assert.deepEqual(visible(), ["head"], "the selected bone keeps its marker");
  assert.equal(attached && attached.userData.gizmo, "bone", "gizmo attaches to the selected bone proxy");

  const before = renders;
  ctrl.setJointDotsVisible(true);
  assert.equal(ctrl.isJointDotsVisible(), true);
  assert.ok(renders > before, "toggling requests a render");
  assert.deepEqual(visible(), ["head", "hips", "leftHand"]);
  assert.equal(ctrl.getSelectedAuthorBone(), "head", "toggling keeps the selection");

  ctrl.setJointDotsVisible(false);
  assert.deepEqual(visible(), ["head"]);
  assert.equal(attached && attached.userData.gizmo, "bone", "attachment survives the toggle");

  ctrl.setAuthorBoneEditable(false);
  ctrl.setJointDotsVisible(true);
  assert.deepEqual(visible(), [], "dots still require an editable bone context");
});
