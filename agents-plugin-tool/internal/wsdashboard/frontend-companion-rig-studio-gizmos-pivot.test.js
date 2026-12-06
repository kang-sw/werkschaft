const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function nearVec(actual, expected, eps = 1e-6) {
  assert.equal(actual.length, expected.length);
  for (let i = 0; i < expected.length; i++) {
    assert.ok(Math.abs(actual[i] - expected[i]) <= eps, `index ${i}: ${actual[i]} != ${expected[i]}`);
  }
}

function makeFakeThree({ onIntersect } = {}) {
  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
    copy(v) { this.x = v.x; this.y = v.y; this.z = v.z; return this; }
    clone() { return new Vector3(this.x, this.y, this.z); }
    fromArray(a, o = 0) { this.x = a[o]; this.y = a[o + 1]; this.z = a[o + 2]; return this; }
    toArray() { return [this.x, this.y, this.z]; }
    worldToLocal(v) { return v; }
    project() { return this; }
  }
  class Vector2 { set(x, y) { this.x = x; this.y = y; return this; } }
  class Quaternion {
    constructor(x = 0, y = 0, z = 0, w = 1) { this.x = x; this.y = y; this.z = z; this.w = w; }
    set(x, y, z, w) { this.x = x; this.y = y; this.z = z; this.w = w; return this; }
    copy(q) { return this.set(q.x, q.y, q.z, q.w); }
    fromArray(a) { return this.set(a[0], a[1], a[2], a[3]); }
    toArray() { return [this.x, this.y, this.z, this.w]; }
  }
  class Object3D {
    constructor(name = "") {
      this.name = name;
      this.position = new Vector3();
      this.quaternion = new Quaternion();
      this.rotation = { x: 0, y: 0, z: 0, order: "XYZ", set(x, y, z, o) { this.x = x; this.y = y; this.z = z; if (o) this.order = o; } };
      this.scale = new Vector3(1, 1, 1);
      this.children = [];
      this.parent = null;
      this.visible = true;
      this.userData = {};
    }
    add(...items) {
      for (const it of items) { it.parent = this; this.children.push(it); }
    }
    remove(item) {
      this.children = this.children.filter(c => c !== item);
      if (item) item.parent = null;
    }
    traverse(fn) { fn(this); for (const c of this.children) c.traverse?.(fn); }
    updateMatrixWorld() {}
    updateWorldMatrix() {}
    getWorldPosition(out) { return out.copy(this.position); }
    getWorldQuaternion(out) { return out.copy(this.quaternion); }
  }
  class Mesh extends Object3D {
    constructor(geom, mat) {
      super();
      this.isMesh = true;
      this.geometry = geom || {};
      this.material = mat || {};
    }
  }
  class SkinnedMesh extends Mesh {
    constructor(geom, mat) {
      super(geom, mat);
      this.isSkinnedMesh = true;
    }
  }
  class Box3 {
    constructor() { this.min = new Vector3(0, 0, 0); this.max = new Vector3(0, 1.6, 0); }
    setFromObject() { return this; }
    isEmpty() { return false; }
  }
  class Raycaster {
    setFromCamera(pointer, camera) { this.pointer = pointer; this.camera = camera; }
    intersectObjects(list) { return onIntersect ? onIntersect(list, this) : []; }
  }
  const THREE = {
    LoopOnce: 2200, LoopRepeat: 2201, SRGBColorSpace: 0, NoToneMapping: 0,
    Vector3, Vector2, Quaternion, Object3D, Group: Object3D, Scene: Object3D,
    Mesh, SkinnedMesh, Box3, Raycaster,
    GridHelper: class extends Object3D { constructor() { super(); this.isGridHelper = true; this.material = { dispose() {} }; this.geometry = { dispose() {} }; } },
    PerspectiveCamera: class extends Object3D { constructor() { super(); this.fov = 26; this.aspect = 1; } updateProjectionMatrix() {} },
    WebGLRenderer: class {
      constructor() { this.shadowMap = {}; }
      setClearColor() {} setPixelRatio() {} setSize() {} setScissor() {} setScissorTest() {} setViewport() {} clear() {} render() {} dispose() {}
    },
    OctahedronGeometry: class { dispose() {} }, BoxGeometry: class { dispose() {} }, SphereGeometry: class { dispose() {} },
    MeshBasicMaterial: class { dispose() {} },
    AnimationMixer: class { clipAction() { return { setLoop() { return this; }, reset() { return this; }, play() { return this; }, stop() {} }; } update() {} stopAllAction() {} uncacheRoot() {} }
  };
  return THREE;
}

function makeCanvasHarness(width = 640, height = 480) {
  const docListeners = [];
  const doc = {
    hidden: false,
    addEventListener(type, fn, capture = false) { docListeners.push({ type, fn, capture: !!capture }); },
    removeEventListener(type, fn, capture = false) {
      const idx = docListeners.findIndex(l => l.type === type && l.fn === fn && l.capture === !!capture);
      if (idx >= 0) docListeners.splice(idx, 1);
    },
    createDocumentFragment: () => ({ appendChild() {} }),
    createElementNS: () => ({ setAttribute() {}, textContent: "" })
  };
  const canvasListeners = new Map();
  const canvas = {
    ownerDocument: doc,
    contains: node => node === canvas,
    getBoundingClientRect: () => ({ left: 0, top: 0, width, height }),
    addEventListener(type, fn) { canvasListeners.set(type, fn); },
    removeEventListener(type) { canvasListeners.delete(type); }
  };
  function emitPointer(type, ev) {
    const payload = { target: canvas, button: 0, clientX: 200, clientY: 200, altKey: false, ctrlKey: false, metaKey: false, ...ev };
    for (const l of docListeners) if (l.type === type && l.capture) l.fn(payload);
    canvasListeners.get(type)?.(payload);
    for (const l of docListeners) if (l.type === type && !l.capture) l.fn(payload);
    return payload;
  }
  return { doc, docListeners, canvas, canvasListeners, emitPointer };
}

function createGizmosFixture({ onIntersect, authorStep } = {}) {
  const THREE = makeFakeThree({ onIntersect });
  const { doc, canvas, emitPointer, docListeners, canvasListeners } = makeCanvasHarness();
  let createdTransform = null;
  class TransformControls extends THREE.Object3D {
    constructor() {
      super();
      this.enabled = true;
      this.axis = null;
      this.mode = "translate";
      this.space = "local";
      this.object = null;
      this.listeners = {};
      createdTransform = this;
    }
    setMode(m) { this.mode = m; }
    setSpace(s) { this.space = s; }
    setSize() {}
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }
    attach(obj) { this.object = obj; }
    detach() { this.object = null; }
    dispose() {}
  }

  const bones = {
    hips: new THREE.Object3D("hips"),
    head: new THREE.Object3D("head"),
    leftHand: new THREE.Object3D("leftHand"),
    rightHand: new THREE.Object3D("rightHand"),
    leftLowerArm: new THREE.Object3D("leftLowerArm"),
    jaw: new THREE.Object3D("jaw")
  };
  bones.rightHand.position.set(0.3, 1.2, 0.2);
  bones.leftHand.position.set(-0.3, 1.2, 0.2);
  bones.leftLowerArm.position.set(-0.25, 1.1, 0.1);
  bones.jaw.position.set(0, 1.4, 0.05);
  const vrmRoot = new THREE.Group("VRM");
  for (const node of Object.values(bones)) vrmRoot.add(node);

  const propGroup = new THREE.Group("props");
  const visibleProp = new THREE.Mesh({}, { visible: true, opacity: 1 });
  visibleProp.name = "ws-colead-laptop";
  const hiddenParent = new THREE.Group("hidden-wrap");
  hiddenParent.visible = false;
  const hiddenPropChild = new THREE.Mesh({}, { visible: true, opacity: 1 });
  hiddenParent.add(hiddenPropChild);
  const transparentProp = new THREE.Mesh({}, { visible: true, opacity: 0 });
  propGroup.add(visibleProp, hiddenParent, transparentProp);

  const selections = [];
  const pivots = [];
  let activeMode = "ik";
  let activeSide = "right";
  let clipEditable = false;
  let playingKind = "clip";
  let authorEnabled = false;
  let boneNames = ["hips", "head", "leftHand", "rightHand", "leftLowerArm", "jaw"];

  const C = {
    createStudioStageAuthoring({ mesh, transform }) {
      return {
        set(binding) {
          authorEnabled = !!binding;
          mesh.visible = !!binding;
          if (binding && binding.mode !== "readonly") transform.attach(mesh);
          else transform.detach();
        },
        drag() {},
        enabled: () => authorEnabled,
        boneQuaternion: q => q,
        humanoidPose: () => ({}),
        hipsPosition: () => [0, 1, 0],
        boneEdit: () => undefined,
        basis: () => undefined,
        edit: () => undefined
      };
    },
    rigStudioPreview: { syncLegacyGizmoPositions() {} }
  };
  vm.runInNewContext(
    fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage-gizmos.js"), "utf8"),
    { window: { WsCompanion: C } }
  );

  const vrmObj = { scene: vrmRoot, meta: { metaVersion: "1" }, humanoid: { getNormalizedBoneNode: n => bones[n] || null }, update() {} };
  const ctrl = C.rigStudioStageGizmos.createController({
    getVrm: () => vrmObj,
    getBoneNames: () => boneNames,
    getAuthorAsset: () => ({}),
    getPlayingKind: () => playingKind,
    isPlaying: () => false,
    getClipPreview: () => ({ authorFrame: () => ({}) }),
    getActiveMode: () => activeMode,
    setActiveMode: m => { activeMode = m; },
    getActiveSide: () => activeSide,
    setActiveSide: s => { activeSide = s; },
    getActivePropId: () => "laptop",
    getClipEditable: () => clipEditable,
    getProps: () => ({ getPropObjects: () => [propGroup] }),
    getPivotProps: () => [propGroup],
    getRuntime: () => ({ THREE }),
    getFraming: () => ({}),
    getArmChains: () => ({}),
    getCurrentKeyframe: () => null,
    getCurrentSample: () => null,
    boneWorld: n => bones[n]?.position.toArray() || null,
    onGizmoSelect: s => selections.push(s),
    onCameraPivot: pt => pivots.push(pt),
    requestRender() {},
    markActive() {},
    isInLoop: () => false
  });
  ctrl.init({ THREE, TransformControls, scene: new THREE.Scene(), camera: new THREE.PerspectiveCamera(), canvas, disposables: [], getOrbit: () => ({ enabled: true }) });
  if (authorStep) ctrl.setAuthorGizmo({ stepIndex: 0, slot: "target", mode: "offset", path: ["steps", 0, 2], basis: { kind: "hips" } }, authorStep);

  return {
    THREE, ctrl, bones, vrmRoot, visibleProp, hiddenPropChild, transparentProp,
    get transform() { return createdTransform; },
    emitPointer, selections, pivots, docListeners, canvasListeners,
    setClipEditable(v) { clipEditable = v; },
    setPlayingKind(k) { playingKind = k; },
    get activeMode() { return activeMode; },
    get activeSide() { return activeSide; }
  };
}

test("#1: IK and Pole gizmos take precedence over overlapping FK bone markers (legacy and clip-v2 authorStage)", () => {
  let nextHits = [];
  const f = createGizmosFixture({ onIntersect: list => nextHits.filter(h => list.includes(h.object)) });
  f.ctrl.setAuthorBoneEditable(true);
  f.ctrl.setJointDotsVisible(true);
  f.setClipEditable(true);
  f.ctrl.syncGizmoAttachment(false);

  const handles = f.ctrl.getGroup().children;
  const boneRightHand = handles.find(h => h.userData.gizmo === "bone" && h.userData.bone === "rightHand");
  const ikRight = handles.find(h => h.userData.gizmo === "ik" && h.userData.side === "right");
  const boneLeftElbow = handles.find(h => h.userData.gizmo === "bone" && h.userData.bone === "leftLowerArm");
  const poleLeft = handles.find(h => h.userData.gizmo === "pole" && h.userData.side === "left");
  const boneJaw = handles.find(h => h.userData.gizmo === "bone" && h.userData.bone === "jaw");
  const lookMesh = handles.find(h => h.userData.gizmo === "look");

  // Make both IK and Pole handles visible alongside joint dots to test overlapping raycast hits.
  ikRight.visible = true;
  poleLeft.visible = true;

  // FK marker sorted ahead of IK in raw intersection order -> IK still wins.
  nextHits = [{ object: boneRightHand }, { object: ikRight }];
  f.emitPointer("pointerdown", { clientX: 120, clientY: 140 });
  assert.equal(f.ctrl.getSelectedAuthorBone(), null);
  assert.equal(f.activeMode, "ik");
  assert.equal(f.activeSide, "right");
  assert.deepEqual(JSON.parse(JSON.stringify(f.selections.at(-1))), { mode: "ik", side: "right" });

  // FK marker sorted ahead of Pole -> Pole still wins.
  nextHits = [{ object: boneLeftElbow }, { object: poleLeft }];
  f.emitPointer("pointerdown", { clientX: 120, clientY: 140 });
  assert.equal(f.ctrl.getSelectedAuthorBone(), null);
  assert.equal(f.activeMode, "pole");
  assert.equal(f.activeSide, "left");
  assert.deepEqual(JSON.parse(JSON.stringify(f.selections.at(-1))), { mode: "pole", side: "left" });

  // Clip-v2 active IK author handle on gizmos.look beats overlapping FK bone marker even when clipEditable=false.
  f.setClipEditable(false);
  f.ctrl.setAuthorGizmo({ stepIndex: 0, slot: "target", mode: "offset", path: ["steps", 0, 2], basis: { kind: "hips" } }, ["ik", "hand_r", [0.1, 0, 0]]);
  assert.equal(lookMesh.visible, true);
  nextHits = [{ object: boneRightHand }, { object: lookMesh }];
  f.emitPointer("pointerdown", { clientX: 120, clientY: 140 });
  assert.equal(f.ctrl.getSelectedAuthorBone(), null);
  assert.equal(f.transform.object, lookMesh);

  // Lone FK bone hit still selects FK bone normally.
  nextHits = [{ object: boneJaw }];
  f.emitPointer("pointerdown", { clientX: 120, clientY: 140 });
  assert.equal(f.ctrl.getSelectedAuthorBone(), "jaw");
  f.ctrl.dispose();
  assert.equal(f.canvasListeners.size, 0);
  assert.equal(f.docListeners.length, 0);
});

test("#5: Alt+left-click pivot priority (joint exact node > visible props > posed VRM refreshed bounds > background noop), >=5px ignored, Alt never picks gizmo/bone", () => {
  const refreshedOrder = [];
  let rayHitsByFilter = () => [];
  const f = createGizmosFixture({ onIntersect: (list, ray) => rayHitsByFilter(list, ray) });
  f.ctrl.setAuthorBoneEditable(true);
  f.ctrl.setJointDotsVisible(true);
  f.setClipEditable(true);
  f.ctrl.syncGizmoAttachment(false);

  const handles = f.ctrl.getGroup().children;
  const boneRightHand = handles.find(h => h.userData.gizmo === "bone" && h.userData.bone === "rightHand");
  const ikRight = handles.find(h => h.userData.gizmo === "ik" && h.userData.side === "right");
  ikRight.visible = true;

  const vrmMesh = new f.THREE.SkinnedMesh({}, { visible: true, opacity: 1 });
  let bbCount = 0, bsCount = 0;
  vrmMesh.computeBoundingBox = () => { bbCount++; refreshedOrder.push("bb"); };
  vrmMesh.computeBoundingSphere = () => { bsCount++; refreshedOrder.push("bs"); };
  f.vrmRoot.add(vrmMesh);

  // 1) All 3 tiers match: joint marker hit point is offset (+0.009z surface), prop + VRM also present ->
  //    exact normalized joint world node [0.3, 1.2, 0.2] wins! Also verifies Alt never picks IK/bone and TransformControls.enabled drops during Alt click.
  let seenEnabledDuringDown = true;
  f.canvasListeners.get("pointerdown");
  rayHitsByFilter = list => {
    if (list.includes(ikRight) || list.includes(boneRightHand)) {
      if (list.includes(ikRight)) return [{ object: ikRight }, { object: boneRightHand }];
      return [{ object: boneRightHand, point: new f.THREE.Vector3(0.3, 1.2, 0.209) }];
    }
    if (list.includes(f.visibleProp)) return [{ object: f.visibleProp, point: new f.THREE.Vector3(2.2, 1.1, 0.4) }];
    if (list.includes(vrmMesh)) return [{ object: vrmMesh, point: new f.THREE.Vector3(-0.5, 0.9, 0.1) }];
    return [];
  };

  f.emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 1, clientX: 100, clientY: 100 });
  seenEnabledDuringDown = f.transform.enabled;
  assert.equal(seenEnabledDuringDown, false, "Alt+left-click must disable TransformControls before gizmo drag");
  assert.equal(f.selections.length, 0, "Alt+left-click must never select gizmos");
  assert.equal(f.ctrl.getSelectedAuthorBone(), null, "Alt+left-click must never select FK bone");
  f.emitPointer("pointerup", { altKey: true, button: 0, pointerId: 1, clientX: 103, clientY: 103 }); // hypot ~4.24px (<5px)
  assert.equal(f.transform.enabled, true, "TransformControls.enabled must restore after Alt pointerup");
  assert.equal(f.pivots.length, 1);
  nearVec(f.pivots[0], [0.3, 1.2, 0.2]);

  // 2) Hidden props ignored; visible prop beats posed VRM mesh.
  rayHitsByFilter = list => {
    if (list.includes(f.hiddenPropChild)) return [{ object: f.hiddenPropChild, point: new f.THREE.Vector3(9, 9, 9) }];
    if (list.includes(f.transparentProp)) return [{ object: f.transparentProp, point: new f.THREE.Vector3(8, 8, 8) }];
    if (list.includes(f.visibleProp)) return [{ object: f.visibleProp, point: new f.THREE.Vector3(2.2, 1.1, 0.4) }];
    if (list.includes(vrmMesh)) return [{ object: vrmMesh, point: new f.THREE.Vector3(-0.5, 0.9, 0.1) }];
    return [];
  };
  f.emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 2, clientX: 150, clientY: 150 });
  f.emitPointer("pointerup", { altKey: true, button: 0, pointerId: 2, clientX: 150, clientY: 150 });
  assert.equal(f.pivots.length, 2);
  nearVec(f.pivots[1], [2.2, 1.1, 0.4]);

  // 3) Posed VRM mesh refreshes boundingBox + boundingSphere BEFORE raycaster.intersectObjects runs.
  refreshedOrder.length = 0;
  const beforeBB = bbCount, beforeBS = bsCount;
  rayHitsByFilter = list => {
    if (list.includes(vrmMesh)) {
      refreshedOrder.push("raycast");
      return [{ object: vrmMesh, point: new f.THREE.Vector3(-0.5, 0.9, 0.1) }];
    }
    return [];
  };
  f.emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 3, clientX: 200, clientY: 200 });
  f.emitPointer("pointerup", { altKey: true, button: 0, pointerId: 3, clientX: 202, clientY: 201 });
  assert.equal(f.pivots.length, 3);
  nearVec(f.pivots[2], [-0.5, 0.9, 0.1]);
  assert.equal(bbCount, beforeBB + 1);
  assert.equal(bsCount, beforeBS + 1);
  assert.deepEqual(refreshedOrder, ["bb", "bs", "raycast"]);

  // 4) Background strict no-op (empty raycast results).
  rayHitsByFilter = () => [];
  f.emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 4, clientX: 10, clientY: 10 });
  f.emitPointer("pointerup", { altKey: true, button: 0, pointerId: 4, clientX: 10, clientY: 10 });
  assert.equal(f.pivots.length, 3);

  // 5) Drag >= 5px ignored (exact 5px 3-4-5 triangle, excursion >=5px on pointermove, pointercancel).
  rayHitsByFilter = list => list.includes(vrmMesh) ? [{ object: vrmMesh, point: new f.THREE.Vector3(1, 1, 1) }] : [];
  f.emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 5, clientX: 100, clientY: 100 });
  f.emitPointer("pointerup", { altKey: true, button: 0, pointerId: 5, clientX: 103, clientY: 104 }); // hypot = 5
  assert.equal(f.pivots.length, 3);

  f.emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 6, clientX: 100, clientY: 100 });
  f.emitPointer("pointermove", { altKey: true, pointerId: 6, clientX: 106, clientY: 100 });
  f.emitPointer("pointerup", { altKey: true, button: 0, pointerId: 6, clientX: 101, clientY: 100 });
  assert.equal(f.pivots.length, 3);

  f.emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 7, clientX: 100, clientY: 100 });
  assert.equal(f.transform.enabled, false);
  f.emitPointer("pointercancel", { pointerId: 7 });
  assert.equal(f.transform.enabled, true);
  f.emitPointer("pointerup", { altKey: true, button: 0, pointerId: 7, clientX: 100, clientY: 100 });
  assert.equal(f.pivots.length, 3);
  f.ctrl.dispose();
});

test("#5 stage integration: equal shift, custom/manual callback, 150-180ms ease, and cancellation (orbit start, wheel, preset, reset)", async () => {
  const THREE = makeFakeThree({
    onIntersect: list => list.map(obj => ({ object: obj, point: new THREE.Vector3(0.5, 1.8, -0.3) })).slice(0, 1)
  });
  let nowMs = 1000;
  let nextRafId = 1;
  const rafQueue = [];
  const stepRaf = targetNow => {
    nowMs = targetNow;
    const due = rafQueue.splice(0, rafQueue.length);
    for (const item of due) item.fn(targetNow);
  };

  const { doc, canvas, emitPointer } = makeCanvasHarness();
  let createdOrbit = null;
  class OrbitControls {
    constructor(camera) { this.camera = camera; this.target = new THREE.Vector3(); this.enableDamping = true; this.listeners = {}; createdOrbit = this; }
    addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); }
    emit(t, ev = {}) { for (const fn of this.listeners[t] || []) fn(ev); }
    update() {}
    dispose() {}
  }
  class TransformControls extends THREE.Object3D {
    constructor() { super(); this.enabled = true; this.listeners = {}; }
    setMode() {} setSpace() {} setSize() {} addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); } attach() {} detach() {} dispose() {}
  }
  const fakeRuntime = {
    THREE, OrbitControls, TransformControls,
    GLTFLoader: class {
      register() {}
      async parseAsync() {
        const vrmScene = new THREE.Group("VRM");
        const mesh = new THREE.SkinnedMesh({}, { visible: true, opacity: 1 });
        vrmScene.add(mesh);
        const bones = { hips: new THREE.Object3D(), chest: new THREE.Object3D(), head: new THREE.Object3D() };
        bones.chest.position.set(0, 1.15, 0);
        bones.head.position.set(0, 1.48, 0);
        return { scene: vrmScene, userData: { vrm: { meta: { metaVersion: "1" }, scene: vrmScene, humanoid: { getNormalizedBoneNode: n => bones[n] || null }, expressionManager: { expressions: [], setValue() {} }, lookAt: {}, update() {} } } };
      }
    },
    VRMLoaderPlugin: class {}, VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: () => ({ duration: 1 })
  };

  const ctx = vm.createContext({
    window: {
      devicePixelRatio: 1,
      WsCompanion: {
        vrmRuntimeLoader: async () => fakeRuntime,
        vrmStudio: {
          createStudioLighting: () => ({ applyTheme() {}, attachPropEnvironment() {}, dispose() {} }),
          measureBust: () => ({ headY: 1.45, headZ: 0, chestY: 1.18, centerX: 0, bustSpan: 0.27 }),
          solveBustFraming: () => ({ targetY: 1.35, frameHeight: 0.9, headroomRatio: 0.12, dist: 1.8, limitedBy: "height" })
        }
      }
    },
    document: doc,
    performance: { now: () => nowMs },
    requestAnimationFrame: fn => { const id = nextRafId++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame: id => { const i = rafQueue.findIndex(r => r.id === id); if (i >= 0) rafQueue.splice(i, 1); },
    fetch: async () => ({ ok: true, arrayBuffer: async () => new Uint8Array([1]).buffer }),
    URLSearchParams, console
  });

  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-preview.js"), "utf8"), ctx);
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage-gizmos.js"), "utf8"), ctx);
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage.js"), "utf8"), ctx);

  const cameraChanges = [];
  const makeEl = () => ({ addEventListener() {}, removeEventListener() {}, setAttribute() {}, replaceChildren() {}, getBoundingClientRect: () => ({ left: 0, top: 0, width: 640, height: 480 }) });
  const stage = ctx.window.WsCompanion.rigStudioStage.createStage({
    canvas, overlaySvg: makeEl(), viewportEl: makeEl(),
    onCameraChange: (state, source) => cameraChanges.push({ state: JSON.parse(JSON.stringify(state)), source })
  });
  await stage.loadVrm("vrm.vrm", {}, { props: {} });
  stepRaf(nowMs + 16);

  // Start at a known preset view; delta between camera and target is [1, 0.6, 4].
  stage.setCameraView({ preset: "front", position: [1, 2, 4], target: [0, 1.4, 0] });
  stepRaf(nowMs + 16);
  const preCount = cameraChanges.length;

  // Alt+left-click recenter on posed VRM hit [0.5, 1.8, -0.3] -> custom callback + 165ms ease + equal shift.
  emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 10, clientX: 200, clientY: 200 });
  emitPointer("pointerup", { altKey: true, button: 0, pointerId: 10, clientX: 201, clientY: 201 });
  assert.equal(cameraChanges.length, preCount + 1);
  assert.equal(cameraChanges.at(-1).source, "pivot");
  assert.equal(cameraChanges.at(-1).state.preset, "custom");
  assert.equal(stage.getDebugState().rafActive, true);

  // Mid-ease (~80ms): still moving, equal shift maintained (pos - target === [1, 0.6, 4]).
  stepRaf(nowMs + 80);
  const mid = stage.getCameraState();
  assert.ok(mid.target[0] > 0 && mid.target[0] < 0.5, `mid target x=${mid.target[0]} should be mid-ease`);
  nearVec([mid.position[0] - mid.target[0], mid.position[1] - mid.target[1], mid.position[2] - mid.target[2]], [1, 0.6, 4], 1e-3);
  assert.equal(stage.getDebugState().rafActive, true);

  // Completed at +100ms (total 180ms >= 165ms ease): exact target, equal shift, idle rAF stopped.
  stepRaf(nowMs + 100);
  const end = stage.getCameraState();
  nearVec(end.target, [0.5, 1.8, -0.3], 1e-4);
  nearVec(end.position, [1.5, 2.4, 3.7], 1e-4);
  assert.equal(stage.getDebugState().rafActive, false, "idle rAF must stop after ease finishes");

  // Cancellation 1: orbit "start" cancels in-flight ease and notifies custom/orbit callback.
  stage.setCameraView({ preset: "front", position: [0, 1.4, 3], target: [0, 1.4, 0] });
  stepRaf(nowMs + 16);
  emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 11, clientX: 200, clientY: 200 });
  emitPointer("pointerup", { altKey: true, button: 0, pointerId: 11, clientX: 200, clientY: 200 });
  stepRaf(nowMs + 50);
  const beforeOrbit = stage.getCameraState().target.slice();
  createdOrbit.emit("start");
  assert.equal(cameraChanges.at(-1).source, "orbit");
  assert.equal(cameraChanges.at(-1).state.preset, "custom");
  stepRaf(nowMs + 200);
  nearVec(stage.getCameraState().target, beforeOrbit, 1e-4);

  // Cancellation 2: wheel cancels in-flight ease cleanly.
  stage.setCameraView({ preset: "front", position: [0, 1.4, 3], target: [0, 1.4, 0] });
  stepRaf(nowMs + 16);
  emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 12, clientX: 200, clientY: 200 });
  emitPointer("pointerup", { altKey: true, button: 0, pointerId: 12, clientX: 200, clientY: 200 });
  stepRaf(nowMs + 50);
  const beforeWheel = stage.getCameraState().target.slice();
  emitPointer("wheel", { deltaY: -120 });
  stepRaf(nowMs + 200);
  nearVec(stage.getCameraState().target, beforeWheel, 1e-4);

  // Cancellation 3: setCameraView (preset) cancels in-flight ease cleanly.
  emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 13, clientX: 200, clientY: 200 });
  emitPointer("pointerup", { altKey: true, button: 0, pointerId: 13, clientX: 200, clientY: 200 });
  stepRaf(nowMs + 50);
  stage.setCameraView({ preset: "side", position: [3, 1.5, 0], target: [0, 1.5, 0] });
  stepRaf(nowMs + 200);
  assert.equal(stage.getCameraState().preset, "side");
  nearVec(stage.getCameraState().target, [0, 1.5, 0], 1e-4);
  nearVec(stage.getCameraState().position, [3, 1.5, 0], 1e-4);

  // Cancellation 4: resetCamera cancels in-flight ease cleanly.
  emitPointer("pointerdown", { altKey: true, button: 0, pointerId: 14, clientX: 200, clientY: 200 });
  emitPointer("pointerup", { altKey: true, button: 0, pointerId: 14, clientX: 200, clientY: 200 });
  stepRaf(nowMs + 50);
  stage.resetCamera();
  stepRaf(nowMs + 200);
  assert.equal(stage.getCameraState().preset, "reset");
  assert.notDeepEqual(stage.getCameraState().target, [0.5, 1.8, -0.3]);

  stage.dispose();
});

test("#5 realistic DOM OrbitControls: Alt+left capture disables orbit before OrbitControls sees pointerdown, enforces background strict no-op and <5px immobility, and preserves prior enabled state", async () => {
  let rayHits = [];
  const THREE = makeFakeThree({ onIntersect: list => rayHits.filter(h => list.includes(h.object)) });
  let nowMs = 2000;
  let nextRafId = 1;
  const rafQueue = [];
  const stepRaf = targetNow => {
    nowMs = targetNow;
    const due = rafQueue.splice(0, rafQueue.length);
    for (const item of due) item.fn(targetNow);
  };

  // Real DOM-style multi-listener event dispatcher (OrbitControls registers before gizmoCtrl).
  const docListeners = [];
  const canvasListeners = {};
  const doc = {
    hidden: false,
    addEventListener(type, fn, capture = false) { docListeners.push({ type, fn, capture: !!capture }); },
    removeEventListener(type, fn, capture = false) {
      const idx = docListeners.findIndex(l => l.type === type && l.fn === fn && l.capture === !!capture);
      if (idx >= 0) docListeners.splice(idx, 1);
    },
    createDocumentFragment: () => ({ appendChild() {} }),
    createElementNS: () => ({ setAttribute() {}, textContent: "" })
  };
  const canvas = {
    ownerDocument: doc,
    contains: n => n === canvas,
    getBoundingClientRect: () => ({ left: 0, top: 0, width: 640, height: 480 }),
    addEventListener(t, fn) { (canvasListeners[t] ||= []).push(fn); },
    removeEventListener(t, fn) {
      const a = canvasListeners[t];
      if (!a) return;
      const i = a.indexOf(fn);
      if (i >= 0) a.splice(i, 1);
    }
  };
  const emitDom = (type, ev, onDocOnly = false) => {
    const payload = { target: onDocOnly ? doc : canvas, button: 0, clientX: 200, clientY: 200, altKey: false, ctrlKey: false, metaKey: false, ...ev };
    for (const l of [...docListeners]) if (l.type === type && l.capture) l.fn(payload);
    if (!onDocOnly) for (const fn of [...(canvasListeners[type] || [])]) fn(payload);
    for (const l of [...docListeners]) if (l.type === type && !l.capture) l.fn(payload);
  };

  let createdOrbit = null;
  let orbitStarts = 0, orbitEnds = 0;
  class RealisticOrbitControls {
    constructor(camera, domEl) {
      this.camera = camera; this.domElement = domEl; this.target = new THREE.Vector3();
      this.enabled = true; this.enableDamping = true; this.listeners = {};
      this._dragging = false; this._lastX = 0;
      createdOrbit = this;
      this._onDown = ev => {
        if (!this.enabled) return;
        this._dragging = true; this._lastX = ev.clientX;
        this.emit("start");
        domEl.ownerDocument.addEventListener("pointermove", this._onMove);
        domEl.ownerDocument.addEventListener("pointerup", this._onUp);
      };
      this._onMove = ev => {
        if (!this.enabled || !this._dragging) return;
        this.camera.position.x += (ev.clientX - this._lastX) * 0.01;
        this._lastX = ev.clientX;
        this.emit("change");
      };
      this._onUp = () => {
        if (!this._dragging) return;
        this._dragging = false;
        domEl.ownerDocument.removeEventListener("pointermove", this._onMove);
        domEl.ownerDocument.removeEventListener("pointerup", this._onUp);
        if (this.enabled) this.emit("end");
      };
      domEl.addEventListener("pointerdown", this._onDown);
    }
    addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); }
    emit(t, ev = {}) {
      if (t === "start") orbitStarts++;
      if (t === "end") orbitEnds++;
      for (const fn of this.listeners[t] || []) fn(ev);
    }
    update() {}
    dispose() { this.domElement.removeEventListener("pointerdown", this._onDown); }
  }
  class TransformControls extends THREE.Object3D {
    constructor() { super(); this.enabled = true; this.listeners = {}; }
    setMode() {} setSpace() {} setSize() {} addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); } attach() {} detach() {} dispose() {}
  }

  let vrmMesh = null;
  const fakeRuntime = {
    THREE, OrbitControls: RealisticOrbitControls, TransformControls,
    GLTFLoader: class {
      register() {}
      async parseAsync() {
        const vrmScene = new THREE.Group("VRM");
        vrmMesh = new THREE.SkinnedMesh({}, { visible: true, opacity: 1 });
        vrmScene.add(vrmMesh);
        const bones = { hips: new THREE.Object3D(), chest: new THREE.Object3D(), head: new THREE.Object3D() };
        bones.chest.position.set(0, 1.15, 0);
        bones.head.position.set(0, 1.48, 0);
        return { scene: vrmScene, userData: { vrm: { meta: { metaVersion: "1" }, scene: vrmScene, humanoid: { getNormalizedBoneNode: n => bones[n] || null }, expressionManager: { expressions: [], setValue() {} }, lookAt: {}, update() {} } } };
      }
    },
    VRMLoaderPlugin: class {}, VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: () => ({ duration: 1 })
  };

  const ctx = vm.createContext({
    window: {
      devicePixelRatio: 1,
      WsCompanion: {
        vrmRuntimeLoader: async () => fakeRuntime,
        vrmStudio: {
          createStudioLighting: () => ({ applyTheme() {}, attachPropEnvironment() {}, dispose() {} }),
          measureBust: () => ({ headY: 1.45, headZ: 0, chestY: 1.18, centerX: 0, bustSpan: 0.27 }),
          solveBustFraming: () => ({ targetY: 1.35, frameHeight: 0.9, headroomRatio: 0.12, dist: 1.8, limitedBy: "height" })
        }
      }
    },
    document: doc,
    performance: { now: () => nowMs },
    requestAnimationFrame: fn => { const id = nextRafId++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame: id => { const i = rafQueue.findIndex(r => r.id === id); if (i >= 0) rafQueue.splice(i, 1); },
    fetch: async () => ({ ok: true, arrayBuffer: async () => new Uint8Array([1]).buffer }),
    URLSearchParams, console
  });

  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-preview.js"), "utf8"), ctx);
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage-gizmos.js"), "utf8"), ctx);
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage.js"), "utf8"), ctx);

  const cameraChanges = [];
  const makeEl = () => ({ addEventListener() {}, removeEventListener() {}, setAttribute() {}, replaceChildren() {}, getBoundingClientRect: () => ({ left: 0, top: 0, width: 640, height: 480 }) });
  const stage = ctx.window.WsCompanion.rigStudioStage.createStage({
    canvas, overlaySvg: makeEl(), viewportEl: makeEl(),
    onCameraChange: (state, source) => cameraChanges.push({ state: JSON.parse(JSON.stringify(state)), source })
  });
  await stage.loadVrm("vrm.vrm", {}, { props: {} });
  stepRaf(nowMs + 16);
  stage.setCameraView({ preset: "front", position: [1, 2, 4], target: [0, 1.4, 0] });
  stepRaf(nowMs + 16);

  // 1) Alt+left background click with tiny (<5px) jitter: OrbitControls never starts/moves, callback never fires, preset stays "front".
  rayHits = [];
  emitDom("pointerdown", { altKey: true, button: 0, pointerId: 1, clientX: 50, clientY: 50 });
  assert.equal(createdOrbit.enabled, false, "orbit must be disabled during Alt gesture");
  emitDom("pointermove", { altKey: true, pointerId: 1, clientX: 53, clientY: 51 });
  emitDom("pointerup", { altKey: true, button: 0, pointerId: 1, clientX: 53, clientY: 51 });
  assert.equal(createdOrbit.enabled, true, "orbit prior enabled=true restored after release");
  assert.equal(orbitStarts, 0);
  assert.equal(orbitEnds, 0);
  assert.equal(cameraChanges.length, 0);
  assert.equal(stage.getCameraState().preset, "front");
  nearVec(stage.getCameraState().position, [1, 2, 4]);
  nearVec(stage.getCameraState().target, [0, 1.4, 0]);
  assert.equal(stage.getDebugState().rafActive, false);

  // 2) Alt+left <5px hit on VRM: OrbitControls still doesn't fire orbit start/end or move during <5px jitter, only pivot callback fires.
  rayHits = [{ object: vrmMesh, point: new THREE.Vector3(0.4, 1.6, -0.2) }];
  emitDom("pointerdown", { altKey: true, button: 0, pointerId: 2, clientX: 120, clientY: 120 });
  emitDom("pointermove", { altKey: true, pointerId: 2, clientX: 123, clientY: 120 });
  emitDom("pointerup", { altKey: true, button: 0, pointerId: 2, clientX: 123, clientY: 120 });
  assert.equal(createdOrbit.enabled, true);
  assert.equal(orbitStarts, 0);
  assert.equal(orbitEnds, 0);
  assert.equal(cameraChanges.length, 1);
  assert.equal(cameraChanges[0].source, "pivot");
  stepRaf(nowMs + 180);
  nearVec(stage.getCameraState().target, [0.4, 1.6, -0.2], 1e-4);
  nearVec(stage.getCameraState().position, [1.4, 2.2, 3.8], 1e-4);

  // 3) Record prior orbit.enabled=false and restore it safely on pointercancel/release (never force true!).
  createdOrbit.enabled = false;
  emitDom("pointerdown", { altKey: true, button: 0, pointerId: 3, clientX: 120, clientY: 120 });
  assert.equal(createdOrbit.enabled, false);
  emitDom("pointercancel", { pointerId: 3 });
  assert.equal(createdOrbit.enabled, false, "prior orbit.enabled=false must be preserved on cancel");
  createdOrbit.enabled = true;

  // 4) Normal non-Alt left drag still triggers OrbitControls start/end normally.
  emitDom("pointerdown", { altKey: false, button: 0, pointerId: 4, clientX: 120, clientY: 120 });
  emitDom("pointermove", { altKey: false, pointerId: 4, clientX: 150, clientY: 120 });
  emitDom("pointerup", { altKey: false, button: 0, pointerId: 4, clientX: 150, clientY: 120 });
  assert.equal(orbitStarts, 1);
  assert.equal(orbitEnds, 1);
  assert.equal(cameraChanges.at(-1).source, "orbit");

  stage.dispose();
});
