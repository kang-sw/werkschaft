const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

test("rigStudioStage hides legacy handles and attaches/drags prop gizmo only for calibration", async () => {
  let nowMs = 0;
  const rafQueue = [];
  let nextRafId = 1;
  const attachCalls = [];
  let detachCalls = 0;
  let raycastHits = [];
  const gizmoSelections = [];

  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
    copy(v) { this.x = v.x; this.y = v.y; this.z = v.z; return this; }
    clone() { return new Vector3(this.x, this.y, this.z); }
    project() { return this; }
  }
  class Vector2 { set(x, y) { this.x = x; this.y = y; return this; } }
  class Object3D {
    constructor(name = "") {
      this.name = name;
      this.position = new Vector3();
      this.rotation = { x: 0, y: 0, z: 0, order: "XYZ", set(x, y, z, o) { this.x = x; this.y = y; this.z = z; if (o) this.order = o; } };
      this.scale = new Vector3(1, 1, 1);
      this.children = [];
      this.visible = true;
      this.userData = {};
    }
    add(...items) { this.children.push(...items); }
    dispatchEvent() {}
    remove(item) { this.children = this.children.filter(c => c !== item); }
    traverse(fn) { fn(this); this.children.forEach(c => c.traverse?.(fn)); }
    updateMatrixWorld() {}
    getWorldPosition(t) { return t.copy(this.position); }
  }
  class Box3 {
    constructor() { this.min = new Vector3(0, 0, 0); this.max = new Vector3(0, 1.6, 0); }
    setFromObject() { return this; }
    isEmpty() { return false; }
    union() { return this; }
  }
  const deskProps = [new Object3D("ws-colead-laptop"), new Object3D("ws-colead-phone")];
  let createdTransform = null;
  let createdGizmosGroup = null;
  const canvasListeners = {};
  const fakeRuntime = {
    THREE: {
      LoopOnce: 2200, LoopRepeat: 2201, Vector3, Vector2, Object3D,
      Scene: class extends Object3D {
        add(...items) {
          super.add(...items);
          for (const it of items) if (it?.name === "ws-rig-studio-gizmos") createdGizmosGroup = it;
        }
      },
      Group: Object3D, Box3,
      GridHelper: class extends Object3D {
        constructor() { super(); this.material = { dispose() {} }; this.geometry = { dispose() {} }; }
      },
      PerspectiveCamera: class extends Object3D { constructor() { super(); this.fov = 26; this.aspect = 1; } updateProjectionMatrix() {} },
      WebGLRenderer: class {
        constructor() { this.shadowMap = {}; }
        setClearColor() {} setPixelRatio() {} setSize() {} setScissor() {} setScissorTest() {} setViewport() {} clear() {} render() {} dispose() {}
      },
      OctahedronGeometry: class { dispose() {} }, BoxGeometry: class { dispose() {} }, SphereGeometry: class { dispose() {} },
      MeshBasicMaterial: class { dispose() {} },
      Mesh: class extends Object3D {},
      Raycaster: class { setFromCamera() {} intersectObjects(list) { return raycastHits.filter(h => list.includes(h.object)); } },
      AnimationMixer: class { clipAction() { return { setLoop() { return this; }, reset() { return this; }, play() { return this; }, stop() {} }; } update() {} stopAllAction() {} uncacheRoot() {} },
      SRGBColorSpace: 0, NoToneMapping: 0
    },
    OrbitControls: class { constructor() { this.target = new Vector3(); } addEventListener() {} update() {} dispose() {} },
    TransformControls: class extends Object3D {
      constructor() { super(); this.object = null; this._listeners = {}; this._positionStart = new Vector3(); createdTransform = this; }
      setMode() {} setSize() {} dispose() {}
      addEventListener(ev, fn) { (this._listeners[ev] ||= []).push(fn); }
      dispatchEvent(ev) { for (const fn of this._listeners[ev.type] || []) fn(ev); }
      attach(obj) { this.object = obj; attachCalls.push(obj?.userData?.gizmo || null); }
      detach() { this.object = null; detachCalls++; }
    },
    GLTFLoader: class {
      register() {}
      async parseAsync() {
        const vrmScene = new Object3D("VRM");
        const bones = { hips: new Object3D(), chest: new Object3D(), head: new Object3D(), leftUpperArm: new Object3D(), rightUpperArm: new Object3D() };
        bones.chest.position.set(0, 1.15, 0);
        bones.head.position.set(0, 1.48, 0);
        return { scene: vrmScene, userData: { vrm: { meta: { metaVersion: "1" }, scene: vrmScene, humanoid: { getNormalizedBoneNode: n => bones[n] || null }, expressionManager: { expressions: [], setValue() {} }, lookAt: {}, update() {} } } };
      }
    },
    VRMLoaderPlugin: class {}, VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: () => ({ duration: 0.5 })
  };

  const context = vm.createContext({
    window: {
      devicePixelRatio: 1,
      WsCompanion: {
        vrmRuntimeLoader: async () => fakeRuntime,
        vrmStudio: {
          createStudioLighting: () => ({ applyTheme() {}, attachPropEnvironment() {}, dispose() {} }),
          measureBust: () => ({ headY: 1.45, headZ: 0, chestY: 1.18, centerX: 0, bustSpan: 0.27 }),
          solveBustFraming: () => ({ targetY: 1.35, frameHeight: 0.9, headroomRatio: 0.12, dist: 1.8, limitedBy: "height" })
        },
        vrmCoLeadProps: {
          createCoLeadProps: () => ({
            layoutProp() {}, setCalibration() {}, getPropObjects: () => deskProps, updateVisuals() { const phone = deskProps.find(o => o.name === "ws-colead-phone"); if (phone.userData.wsClipOwned !== true) phone.visible = true; },
            getPropAnchorWorld: () => ({ x: 0.1, y: 1.1, z: 0.2 }), dispose() {}
          })
        },
        vrmIk: {
          measureArmChain: () => ({ chainLen: 0.48, chestPos: [0, 1.15, 0], shoulderOffset: [0.16, 0.2, 0] }),
          chestLocalToWorld: v => v,
          worldToChestLocal: v => v,
          resolveTargetAttach: () => null
        },
        vrmClip: { applySampleToTargets: () => null }
      }
    },
    document: {
      hidden: false, addEventListener() {}, removeEventListener() {},
      createDocumentFragment: () => ({ appendChild() {} }),
      createElementNS: () => ({ setAttribute() {}, textContent: "" })
    },
    performance: { now: () => nowMs },
    requestAnimationFrame: fn => { const id = nextRafId++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame: id => { const i = rafQueue.findIndex(r => r.id === id); if (i >= 0) rafQueue.splice(i, 1); },
    fetch: async () => ({ ok: true, arrayBuffer: async () => new Uint8Array([1, 2, 3]).buffer }),
    URLSearchParams, console
  });

  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-preview.js"), "utf8"), context);
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage-gizmos.js"), "utf8"), context);
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage-quad.js"), "utf8"), context);
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage.js"), "utf8"), context);
  const canvasNode = {
    addEventListener(ev, fn) { (canvasListeners[ev] ||= []).push(fn); },
    removeEventListener() {},
    getBoundingClientRect: () => ({ left: 0, top: 0, width: 640, height: 480 })
  };
  const makeNode = () => ({ addEventListener() {}, removeEventListener() {}, setAttribute() {}, replaceChildren() {}, getBoundingClientRect: () => ({ width: 640, height: 480 }) });
  let dragStateCount = 0;
  const propDrags = [];
  const stage = context.window.WsCompanion.rigStudioStage.createStage({
    canvas: canvasNode, overlaySvg: makeNode(), viewportEl: makeNode(),
    onGizmoSelect: sel => gizmoSelections.push(sel),
    onGizmoDrag: ev => propDrags.push(ev),
    onGizmoDragState: () => { dragStateCount++; }
  });

  await stage.loadVrm("model.vrm", {}, { props: {} });
  const handles = createdGizmosGroup.children;
  const ikHandle = handles.find(h => h.userData.gizmo === "ik");
  const poleHandle = handles.find(h => h.userData.gizmo === "pole");
  const lookHandle = handles.find(h => h.userData.gizmo === "look");
  const propHandle = handles.find(h => h.userData.gizmo === "prop");

  // Built-in preview (clipEditable=false): IK/Pole/Look handles are hidden and detached.
  stage.applyClipSample({ head: { yaw_deg: 0, pitch_deg: 0 }, hands: {} }, null, false);
  assert.equal(stage.getDebugState().clipEditable, false);
  assert.equal(ikHandle.visible, false);
  assert.equal(poleHandle.visible, false);
  assert.equal(lookHandle.visible, false);
  assert.equal(createdTransform.object, null);
  assert.ok(detachCalls >= 1);

  // Raycast click when clipEditable=false must ignore IK handles.
  raycastHits = [{ object: ikHandle }];
  for (const fn of canvasListeners.pointerdown || []) fn({ button: 0, clientX: 100, clientY: 100 });
  assert.equal(gizmoSelections.length, 0, "hidden non-editable IK gizmo must not select on pointerdown");

  // Prop preview alone does not enable the calibration gizmo.
  stage.setProp("smartphone");
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": false, "ws-colead-phone": true });
  stage.setProp("both");
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": true, "ws-colead-phone": true });
  stage.setProp("laptop");
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": true, "ws-colead-phone": false });
  stage.setProp("none");
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": false, "ws-colead-phone": false });
  // Clip-owned props keep clip-driven visibility across every selector
  // mode, whether the clip shows them or explicitly hides them (owners 0).
  const laptopProp = deskProps.find(o => o.name === "ws-colead-laptop"), phoneProp = deskProps.find(o => o.name === "ws-colead-phone");
  phoneProp.userData.wsClipOwned = true; phoneProp.visible = true;
  stage.setProp("laptop");
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": true, "ws-colead-phone": true }, "clip-owned phone survives laptop selector");
  phoneProp.visible = false;
  stage.setProp("both");
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": true, "ws-colead-phone": false }, "clip-hidden phone is not force-shown");
  stage.setProp("none");
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": false, "ws-colead-phone": false });
  laptopProp.userData.wsClipOwned = true; laptopProp.visible = true; phoneProp.visible = true;
  stage.setProp("none");
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": true, "ws-colead-phone": true }, "clip-owned shown props survive none selector");
  laptopProp.userData.wsClipOwned = false; phoneProp.userData.wsClipOwned = false;
  stage.setProp("none");
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": false, "ws-colead-phone": false }, "non-clip-owned props obey the selector again");
  // Capture inputs expose the same inventory dynamically (snapshot +
  // getter); sinks that enroll late creations re-read it after evaluation.
  const captureInputs = stage.getCaptureInputs();
  assert.deepEqual(JSON.parse(JSON.stringify(captureInputs.props.map(o => o.name))), ["ws-colead-laptop", "ws-colead-phone"]);
  assert.deepEqual(JSON.parse(JSON.stringify(captureInputs.getProps().map(o => o.name))), ["ws-colead-laptop", "ws-colead-phone"]);
  stage.setProp("smartphone");
  assert.equal(propHandle.visible, false);
  assert.equal(createdTransform.object, null);
  stage.setCalibrationProp("smartphone");
  assert.equal(propHandle.visible, true);
  assert.equal(createdTransform.object, propHandle);
  assert.ok(attachCalls.includes("prop"));
  raycastHits = [{ object: propHandle }];
  for (const fn of canvasListeners.pointerdown || []) fn({ button: 0, clientX: 100, clientY: 100 });
  assert.equal(gizmoSelections.length, 0, "calibration handle does not emit a cue/bone pick");

  createdTransform._positionStart.set(9, 9, 9);
  createdTransform.dispatchEvent({ type: "dragging-changed", value: true });
  assert.equal(dragStateCount, 1);
  assert.deepEqual([createdTransform._positionStart.x, createdTransform._positionStart.y, createdTransform._positionStart.z], [0.1, 1.1, 0.2]);
  propHandle.position.set(0.2, 1.2, 0.3);
  createdTransform.dispatchEvent({ type: "objectChange" });
  assert.deepEqual(JSON.parse(JSON.stringify(propDrags)), [{ kind: "prop", propId: "smartphone", offset: [0.1, 0.1, 0.1] }]);
  createdTransform.dispatchEvent({ type: "dragging-changed", value: false });
  for (const target of ["", "none", "ci_badge", "missing"]) {
    stage.setCalibrationProp(target);
    assert.equal(propHandle.visible, false);
    assert.equal(createdTransform.object, null);
  }

  for (let tick = 0; tick < 60; tick++) {
    stage.setProp("laptop");
    assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": true, "ws-colead-phone": false });
    stage.setProp("smartphone");
    assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": false, "ws-colead-phone": true });
    stage.setProp("none");
    assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": false, "ws-colead-phone": false });
    stage.setProp("both");
    assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), { "ws-colead-laptop": true, "ws-colead-phone": true });
  }
  // Repeated clip-v2 preview ticks preserve none / smartphone / laptop selector ownership.
  let mockOwnsPhone = false;
  context.window.WsCompanion.clipV2 = { schema: "ws-companion-clip/v2" };
  context.window.WsCompanion.createClipRig = (_eng, handlers) => ({
    authorFrame: () => ({}),
    dispose() {},
    frame(_evalFn, ctx) { handlers.convergence?.(null, mockOwnsPhone); }
  });
  const clipAsset = { document: { schema: "ws-companion-clip/v2" }, engine: { createPlayback: () => ({ periodic: false, info: { duration: 1000, loop: null }, eval: () => ({ sources: [] }) }) }, program: {} };
  for (const [propMode, owns, expected] of [
    ["none", false, { "ws-colead-laptop": false, "ws-colead-phone": false }],
    ["none", true, { "ws-colead-laptop": false, "ws-colead-phone": false }],
    ["smartphone", false, { "ws-colead-laptop": false, "ws-colead-phone": true }],
    ["smartphone", true, { "ws-colead-laptop": false, "ws-colead-phone": true }],
    ["laptop", false, { "ws-colead-laptop": true, "ws-colead-phone": false }],
    ["laptop", true, { "ws-colead-laptop": true, "ws-colead-phone": false }],
    ["both", false, { "ws-colead-laptop": true, "ws-colead-phone": true }],
    ["both", true, { "ws-colead-laptop": true, "ws-colead-phone": true }]
  ]) {
    mockOwnsPhone = owns;
    stage.setProp(propMode);
    for (let tick = 0; tick < 60; tick++) {
      if (owns && tick === 0) deskProps.find(o => o.name === "ws-colead-phone").visible = true;
      stage.applyClipV2(clipAsset, tick / 60, 1 / 60);
      assert.deepEqual(JSON.parse(JSON.stringify(stage.getDebugState().propsVisible)), expected, `prop=${propMode} owns=${owns} tick=${tick}`);
    }
  }
  stage.dispose();
});

test("rigStudioPip caches layout rect, hides editor helpers in scissor pass, restores clearColor/viewport/autoClear on throw, retries zero-size rect, and skips when collapsed", () => {
  const resizeCallbacks = [];
  let canvasRectReads = 0;
  let pipRectReads = 0;
  const rendererCalls = [];
  const renderObservedVis = [];

  class Color {
    constructor(r = 0, g = 0, b = 0) { this.r = r; this.g = g; this.b = b; }
    copy(c) { this.r = c.r; this.g = c.g; this.b = c.b; return this; }
  }
  class PerspectiveCamera {
    constructor(fov, aspect, near, far) {
      this.fov = fov; this.aspect = aspect; this.near = near; this.far = far;
      this.position = { x: 0, y: 0, z: 0, set(x, y, z) { this.x = x; this.y = y; this.z = z; } };
      this.lookTarget = null;
    }
    lookAt(x, y, z) { this.lookTarget = [x, y, z]; }
    updateProjectionMatrix() {}
  }

  const context = vm.createContext({
    window: { WsCompanion: { vrmStudio: { solveBustFraming: ({ aspect, fov }) => ({ targetY: 1.32, dist: aspect < 1 ? 2.1 : 1.7, frameHeight: 0.9, headroomRatio: 0.12, aspect, fov }) } } },
    ResizeObserver: class {
      constructor(cb) { this.cb = cb; resizeCallbacks.push(this); }
      observe() {}
      disconnect() {}
    },
    console
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-pip.js"), "utf8"), context);

  let curPipRect = { left: 0, top: 0, width: 0, height: 0 };
  const canvas = { getBoundingClientRect: () => { canvasRectReads++; return { left: 100, top: 50, width: 800, height: 600 }; } };
  const pipViewEl = { getBoundingClientRect: () => { pipRectReads++; return curPipRect; } };
  const pip = context.window.WsCompanion.rigStudioPip.createPipController({ canvas, pipViewEl });
  const pipCam = pip.init({ PerspectiveCamera, Color });
  pip.setViewportSize(800, 600);
  const framing = { targetY: 1.32, cameraZ: 2.1, fov: 26, topY: 1.7, waistY: 0.9, bustSpan: 0.27, upperWidth: 0.6, frontOffset: 0.1, centerX: 0, headZ: 0 };
  pip.setSlot(240, framing);
  pip.setTheme("light");
  assert.equal(pipCam.position.z, framing.cameraZ);
  assert.equal(pipCam.position.y, framing.targetY);
  assert.ok(Math.abs(pipCam.aspect - 240 / 280) < 1e-6);

  let curClearColor = new Color(0.2, 0.4, 0.6);
  let curClearAlpha = 0.75;
  let shouldThrow = false;
  const scene = { id: "scene" };
  const gizmosGroup = { visible: true };
  const tcRoot = { visible: true };
  const renderer = {
    autoClear: true,
    getClearColor: target => target.copy(curClearColor),
    getClearAlpha: () => curClearAlpha,
    setScissorTest: v => rendererCalls.push(["scissorTest", v]),
    setScissor: (x, y, w, h) => rendererCalls.push(["scissor", x, y, w, h]),
    setViewport: (x, y, w, h) => rendererCalls.push(["viewport", x, y, w, h]),
    setClearColor: (c, a) => {
      curClearColor = typeof c === "number" ? new Color(c, c, c) : new Color(c.r, c.g, c.b);
      curClearAlpha = a;
      rendererCalls.push(["clearColor", typeof c === "number" ? c : [c.r, c.g, c.b], a]);
    },
    clear: (c, d, s) => rendererCalls.push(["clear", c, d, s]),
    render: (sc, cam) => {
      renderObservedVis.push({ gizmo: gizmosGroup.visible, tc: tcRoot.visible, autoClear: renderer.autoClear });
      rendererCalls.push(["render", sc, cam]);
      if (shouldThrow) throw new Error("render-boom");
    }
  };

  // Zero-size initial measurement returns false and keeps rectDirty=true so later layout retries cleanly.
  assert.equal(pip.renderPass(renderer, scene, gizmosGroup, tcRoot), false);
  assert.equal(pip.getDebugState().rectDirty, true);
  assert.equal(pip.getDebugState().rect, null);
  assert.equal(rendererCalls.length, 0);

  // Once layout is non-zero, next pass retries without manual invalidateRect and caches rect.
  curPipRect = { left: 110, top: 456, width: 168, height: 144 };
  assert.equal(pip.renderPass(renderer, scene, gizmosGroup, tcRoot), true);
  assert.equal(pip.getDebugState().rectDirty, false);
  assert.deepEqual(JSON.parse(JSON.stringify(pip.getDebugState().rect)), { x: 10, y: 50, w: 168, h: 144 });
  assert.equal(canvasRectReads, 2);
  assert.equal(pipRectReads, 2);
  assert.deepEqual(renderObservedVis[0], { gizmo: false, tc: false, autoClear: false });
  assert.equal(gizmosGroup.visible, true);
  assert.equal(tcRoot.visible, true);
  assert.equal(renderer.autoClear, true);
  assert.deepEqual([curClearColor.r, curClearColor.g, curClearColor.b, curClearAlpha], [0.2, 0.4, 0.6, 0.75]);
  assert.deepEqual(rendererCalls[0], ["scissorTest", true]);
  assert.deepEqual(rendererCalls[1], ["scissor", 10, 50, 168, 144]); // 600 - (406 + 144) = 50
  assert.deepEqual(rendererCalls[3], ["clearColor", 0xe7e7e2, 1]);
  assert.equal(rendererCalls[5][0], "render");
  assert.equal(rendererCalls[5][2], pipCam);
  assert.deepEqual(rendererCalls[rendererCalls.length - 3], ["clearColor", [0.2, 0.4, 0.6], 0.75]);
  assert.deepEqual(rendererCalls[rendererCalls.length - 2], ["scissorTest", false]);
  assert.deepEqual(rendererCalls[rendererCalls.length - 1], ["viewport", 0, 0, 800, 600]);

  // Second pass must NOT re-read getBoundingClientRect.
  rendererCalls.length = 0;
  assert.equal(pip.renderPass(renderer, scene, gizmosGroup, tcRoot), true);
  assert.equal(canvasRectReads, 2);
  assert.equal(pipRectReads, 2);

  // try/finally restores visibility, scissorTest, viewport, clearColor, and autoClear even when renderer.render throws.
  rendererCalls.length = 0;
  shouldThrow = true;
  assert.throws(() => pip.renderPass(renderer, scene, gizmosGroup, tcRoot), /render-boom/);
  shouldThrow = false;
  assert.equal(gizmosGroup.visible, true);
  assert.equal(tcRoot.visible, true);
  assert.equal(renderer.autoClear, true);
  assert.deepEqual([curClearColor.r, curClearColor.g, curClearColor.b, curClearAlpha], [0.2, 0.4, 0.6, 0.75]);
  assert.deepEqual(rendererCalls[rendererCalls.length - 3], ["clearColor", [0.2, 0.4, 0.6], 0.75]);
  assert.deepEqual(rendererCalls[rendererCalls.length - 2], ["scissorTest", false]);
  assert.deepEqual(rendererCalls[rendererCalls.length - 1], ["viewport", 0, 0, 800, 600]);

  // Slot change updates pipCamera aspect & marks rect dirty once.
  pip.setSlot(220, framing);
  assert.ok(Math.abs(pipCam.aspect - 220 / 280) < 1e-6);
  pip.renderPass(renderer, scene, gizmosGroup, tcRoot);
  assert.equal(pipRectReads, 3);

  // Collapsing skips second render pass completely.
  rendererCalls.length = 0;
  pip.setCollapsed(true);
  assert.equal(pip.renderPass(renderer, scene, gizmosGroup, tcRoot), false);
  assert.equal(rendererCalls.length, 0);
  pip.dispose();
});

test("Rig Studio read-only override button, drag playhead snap, PiP collapse toggle, and 11-locale i18n keys", async () => {
  const docListeners = new Map();
  function mkEl(tag = "div", id = "") {
    const listeners = new Map();
    const el = {
      tagName: tag.toUpperCase(), id, type: "", className: "", dataset: {}, style: {}, attrs: {},
      hidden: false, disabled: false, checked: false, value: "", textContent: "", children: [], parentNode: null,
      offsetLeft: 52, offsetWidth: 400,
      classList: { _s: new Set(), add(c) { this._s.add(c); }, remove(c) { this._s.delete(c); }, toggle(c, f) { const on = f === undefined ? !this._s.has(c) : !!f; if (on) this._s.add(c); else this._s.delete(c); } },
      append(...ns) { for (const n of ns) this.appendChild(n); },
      appendChild(n) { if (n?._isFrag) { n.children.forEach(c => this.appendChild(c)); return n; } n.parentNode = this; this.children.push(n); return n; },
      replaceChildren(...ns) { this.children = []; ns.forEach(n => this.appendChild(n)); },
      contains(t) { return t === this || this.children.some(c => c.contains?.(t)); },
      closest() { return null; },
      querySelector(sel) {
        const want = sel.toUpperCase();
        for (const c of this.children) { if (c.tagName === want) return c; const r = c.querySelector?.(sel); if (r) return r; }
        return null;
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = n => { for (const c of n.children || []) { if ((sel === "button" && c.tagName === "BUTTON") || (sel === ".rs-tab" && String(c.className).includes("rs-tab"))) out.push(c); walk(c); } };
        walk(this); return out;
      },
      setAttribute(k, v) { this.attrs[k] = String(v); },
      getAttribute(k) { return this.attrs[k] ?? null; },
      addEventListener(ev, fn) { (listeners.get(ev) || listeners.set(ev, []).get(ev)).push(fn); },
      dispatch(ev, p = {}) { for (const fn of listeners.get(ev) || []) fn({ target: el, preventDefault() {}, stopPropagation() {}, ...p }); },
      click() { this.dispatch("click"); },
      getBoundingClientRect: () => ({ left: 52, width: 400, top: 0, height: 40 })
    };
    Object.defineProperty(el, "nextSibling", { get() { if (!this.parentNode) return null; const i = this.parentNode.children.indexOf(this); return i >= 0 ? (this.parentNode.children[i + 1] || null) : null; } });
    return el;
  }

  const byId = new Map();
  for (const id of [
    "studioApp", "packPill", "packDot", "packName", "packMenu", "kitChip", "sumBadge",
    "btnUndo", "btnRedo", "vrmaFileInput", "btnImport", "btnExport", "btnSave", "saveLbl", "saveCnt",
    "studioBanner", "studioBannerMsg", "studioBannerReload", "studioBannerDismiss",
    "studioError", "studioErrorTitle", "studioErrorBody", "studioErrorPacks",
    "studioWork", "railScroll", "railFootL", "railFootR",
    "vp", "studioCanvas", "studioOverlay", "vpHint", "btnVpCreateOverride", "vpLoading", "toast",
    "pipCard", "pipSlotBadge", "btnPipToggle", "pipView",
    "segSlot", "segProp", "btnThemeToggle", "btnCamReset",
    "btnPlay", "btnLoop", "tlTime", "pDur", "vDur", "pEase", "vEase",
    "btnSnap", "track", "ruler", "lane", "playhead",
    "inspHead", "inspBody", "expoStrip", "tabBadge",
    "exportScrim", "mdTitle", "mdPre", "mdDownload", "mdCopy", "mdClose",
    "importScrim", "impFileName", "impPickBtn", "impKeyInp", "impSentinelRow", "impSentinelSwt",
    "impSentinelChk", "impReplaceRow", "impReplaceSwt", "impReplaceChk", "impErr", "impCancel", "impSubmit"
  ]) byId.set(id, mkEl("div", id));
  byId.get("studioError").hidden = true;
  byId.get("exportScrim").hidden = true;
  byId.get("importScrim").hidden = true;
  byId.get("studioBanner").hidden = true;
  for (const s of ["220", "280", "360"]) { const b = mkEl("button"); b.dataset.slot = s; byId.get("segSlot").appendChild(b); }
  for (const p of ["none", "laptop", "smartphone"]) { const b = mkEl("button"); b.dataset.prop = p; byId.get("segProp").appendChild(b); }

  let capturedStageOpts = null;
  const stageLog = { editables: [], pipCollapsed: [], slots: [], themes: [] };
  const windowObj = {
    WsRigStudioBoot: {},
    WsCompanion: {
      rigStudioStage: {
        createStage(o) {
          capturedStageOpts = o;
          return {
            loadVrm: async () => ({ isVrm0: false, chains: { right: { chainLen: 0.48 } } }),
            applyClipSample: (_s, _k, editable) => { if (editable !== undefined) stageLog.editables.push(editable); },
            setClipEditable: flag => stageLog.editables.push(flag),
            setTheme: th => stageLog.themes.push(th),
            setSlot: px => stageLog.slots.push(px),
            setPipCollapsed: f => stageLog.pipCollapsed.push(!!f),
            setSide() {}, setProp() {}, setCalibration() {},
            setPlaying() {}, stopVrma() {}, setVrmaLoop() {}, loadVrmaBuffer: async () => ({ duration_s: 1.0 }),
            getDebugState: () => ({ ready: true })
          };
        }
      }
    },
    addEventListener() {}, removeEventListener() {}
  };
  const context = vm.createContext({
    window: windowObj,
    document: {
      documentElement: { dataset: { theme: "dark" } }, activeElement: null,
      getElementById: id => byId.get(id) || null,
      createElement: tag => mkEl(tag),
      createTextNode: txt => ({ nodeType: 3, nodeValue: String(txt), parentNode: null }),
      createDocumentFragment: () => ({ _isFrag: true, children: [], appendChild(n) { this.children.push(n); } }),
      querySelector: () => null, querySelectorAll: () => [],
      addEventListener: (ev, fn) => (docListeners.get(ev) || docListeners.set(ev, []).get(ev)).push(fn)
    },
    URLSearchParams, requestAnimationFrame: fn => { fn(); return 1; }, cancelAnimationFrame() {},
    setTimeout, clearTimeout,
    fetch: async url => String(url).includes("/pack.json")
      ? { ok: true, json: async () => ({ id: "demo", model: "model.vrm", sentinels: {}, actions: [], calibration: { props: {} } }) }
      : { ok: true, json: async () => ({ packs: [{ id: "demo", name: "Demo", renderer: "vrm", rev: "1" }] }) },
    console
  });
  for (const f of [
    "dashboard-companion-vrm-variants.js", "dashboard-companion-vrm-pose-beats.js", "dashboard-companion-vrm-pose.js", "dashboard-companion-vrm-ik.js", "dashboard-companion-vrm-clip.js",
    "dashboard-companion-rig-studio-model.js", "dashboard-companion-rig-studio-history.js",
    "dashboard-companion-rig-studio-timeline.js",
    "dashboard-companion-rig-studio.js"
  ]) vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", f), "utf8"), context, { filename: f });

  for (let i = 0; i < 10 && !windowObj.WsCompanion._rigStudio.stage; i++) await new Promise(r => setImmediate(r));
  const S = windowObj.WsCompanion._rigStudio;

  // Instrument vpHint.textContent & btnVpCreateOverride.hidden to verify zero redundant DOM writes on repeated frames (I1).
  let hintTextWrites = 0;
  let overrideHiddenWrites = 0;
  const vpHintEl = byId.get("vpHint");
  let _hintVal = vpHintEl.textContent;
  Object.defineProperty(vpHintEl, "textContent", {
    get() { return _hintVal; },
    set(v) { hintTextWrites++; _hintVal = String(v); }
  });
  const ovBtnEl = byId.get("btnVpCreateOverride");
  let _ovHidden = ovBtnEl.hidden;
  Object.defineProperty(ovBtnEl, "hidden", {
    get() { return _ovHidden; },
    set(v) { overrideHiddenWrites++; _ovHidden = !!v; }
  });

  // Builtin sentinel: viewport hint shows override button & stage gets editable=false.
  assert.equal(S.getSelectedItem().kind, "builtin");
  assert.equal(byId.get("btnVpCreateOverride").hidden, false);
  assert.equal(stageLog.editables[stageLog.editables.length - 1], false);

  // Repeated evaluateCurrentPose() / syncViewportHint() calls on identical state must not write DOM again.
  const hwBefore = hintTextWrites;
  const ohBefore = overrideHiddenWrites;
  for (let i = 0; i < 5; i++) S.evaluateCurrentPose();
  assert.equal(hintTextWrites, hwBefore, "repeated identical frames must not rewrite vpHint.textContent");
  assert.equal(overrideHiddenWrites, ohBefore, "repeated identical frames must not rewrite btnVpCreateOverride.hidden");

  // M7: non-sentinel builtin item must NOT show #btnVpCreateOverride.
  S.state.items.set("non_sentinel_builtin", { key: "non_sentinel_builtin", isSentinel: false, kind: "builtin" });
  const prevSelKey = S.state.selectedKey;
  S.state.selectedKey = "non_sentinel_builtin";
  S.syncViewportHint();
  assert.equal(byId.get("btnVpCreateOverride").hidden, true);
  S.state.selectedKey = prevSelKey;
  S.syncViewportHint();
  assert.equal(byId.get("btnVpCreateOverride").hidden, false);

  // Mode C calibration gizmo bypass (1994): no-op drag release must not mark calibration dirty or push undo.
  S.state.drawerMode = "calibration";
  S.history.reset();
  S.history.syncSavedBaselinesFromCurrent();
  capturedStageOpts.onGizmoDragState(true);
  capturedStageOpts.onGizmoDragState(false);
  assert.equal(S.state.calibrationDirty, false, "no-op calibration drag release must not mark calibration dirty");
  assert.equal(S.history.canUndo(), false, "no-op calibration drag release must not push undo entry");

  // Mode C calibration gizmo drag mutates state.calibration.props even when a builtin/v2 clip is selected.
  capturedStageOpts.onGizmoDragState(true);
  capturedStageOpts.onGizmoDrag({ kind: "prop", propId: "laptop", offset: [0.12, 0.03, -0.05] });
  capturedStageOpts.onGizmoDragState(false);
  assert.deepEqual(S.state.calibration.props.laptop.offset, [0.12, 0.03, -0.05]);
  assert.equal(S.state.calibrationDirty, true);

  // PiP collapse toggle updates DOM state, aria-expanded, and stage.setPipCollapsed.
  byId.get("btnPipToggle").click();
  assert.equal(S.state.pipCollapsed, true);
  assert.equal(byId.get("pipView").hidden, true);
  assert.equal(byId.get("btnPipToggle").getAttribute("aria-expanded"), "false");
  assert.equal(stageLog.pipCollapsed[stageLog.pipCollapsed.length - 1], true);

  // All 11 locale tables must define the new keys without empty values.
  const i18nDir = path.join(__dirname, "..", "wsi18n", "tables");
  const requiredKeys = [
    "js.companion.rig_studio.hint.readonly_builtin",
    "js.companion.rig_studio.hint.readonly_vrma",
    "js.companion.rig_studio.pip_title",
    "js.companion.rig_studio.pip_collapse",
    "js.companion.rig_studio.pip_expand",
    "js.companion.rig_studio.pip_view_aria"
  ];
  const localeFiles = fs.readdirSync(i18nDir).filter(n => n.endsWith(".json"));
  assert.equal(localeFiles.length, 11);
  for (const lf of localeFiles) {
    const tbl = JSON.parse(fs.readFileSync(path.join(i18nDir, lf), "utf8"));
    for (const k of requiredKeys) {
      assert.equal(typeof tbl[k], "string", `${lf} missing ${k}`);
      assert.ok(tbl[k].trim().length > 0, `${lf} empty ${k}`);
    }
  }
});


test("shared Live and PiP headroom correction keeps camera and prop sink inputs coupled", () => {
  const context = vm.createContext({window:{WsCompanion:{}}, console});
  for (const file of ["dashboard-companion-vrm-studio.js", "dashboard-companion-vrm-props-math.js"])
    vm.runInContext(fs.readFileSync(path.join(__dirname,"assets",file),"utf8"),context);
  const C = context.window.WsCompanion;
  const anchors = {headY:1.5,chestY:1.2,bustSpan:0.3,topY:1.75,waistY:0.9,headZ:0,centerX:0,
    elbowY:1.05,elbowZ:0,handY:0.95,handZ:0.25,armChainLen:0.4,upperWidth:0.6};
  const solved = C.vrmStudio.solveBustFraming({...anchors,aspect:240/280,fov:26});
  const initial = {...anchors,...solved,cameraZ:solved.dist,silhouetteTopY:anchors.topY};
  function calibrate() {
    const fr = {...initial};
    const camera = {aspect:240/280,position:{y:fr.targetY,set(x,y,z){this.x=x;this.y=y;this.z=z;}},
      lookAt(){},updateProjectionMatrix(){},updateMatrixWorld(){}};
    assert.equal(C.vrmStudio.calibrateBustHeadroom(fr,camera,{ratio:0.2},0),true);
    assert.equal(camera.position.y,fr.targetY);
    fr.avatarSinkY = C.vrmCoLeadPropsMath.solveBustSink(fr);
    return fr;
  }
  const fr = calibrate();
  assert.ok(fr.avatarSinkY >= 0 && fr.avatarSinkY <= anchors.bustSpan * 0.4);
  assert.notEqual(fr.targetY, initial.targetY);
  assert.equal(fr.qa.pixelHeadroomPct, 20);
  assert.equal(C.vrmStudio.calibrateBustHeadroom(fr, {}, {ratio:fr.headroomRatio}, 1), false);
});


test("main viewport overlay retains pooled target tethers without slot or headroom guides", () => {
  const children = [];
  const overlay = { setAttribute() {}, appendChild(node) { children.push(node); } };
  const context = vm.createContext({ window: { WsCompanion: {} }, document: {
    createElementNS(_ns, tag) { return { tag, attrs: {}, textContent: "", setAttribute(k,v) { this.attrs[k]=v; } }; }
  } });
  vm.runInContext(fs.readFileSync(path.join(__dirname,"assets","dashboard-companion-rig-studio-pip.js"),"utf8"),context);
  const draw = context.window.WsCompanion.rigStudioPip.createTetherOverlay(overlay);
  const scratch = { set(x,y,z) { this.x=x;this.y=y;this.z=z;return this; }, project() { return this; } };
  draw(640,480,"dark",{},scratch,[]);
  assert.equal(children.length,0,"no dashed safe frame, headroom line or label in an empty viewport");
  const tethers=[{slot:"hand_l",space:"world",from:[0,0,0],to:[.1,.2,.3]}];
  draw(640,480,"dark",{},scratch,tethers);
  assert.deepEqual(children.map(n=>n.tag),["line","circle","text"]);
  assert.equal(children[0].attrs["stroke-dasharray"],"4 3","target tether remains visible");
  assert.equal(children[2].textContent,"hand_l → world");
  draw(320,480,"light",{},scratch,tethers);
  assert.equal(children.length,3,"theme and resize reuse the tether pool");
  draw(320,480,"light",{},scratch,[]);
  assert.ok(children.every(n=>n.attrs.display==="none"));
});
