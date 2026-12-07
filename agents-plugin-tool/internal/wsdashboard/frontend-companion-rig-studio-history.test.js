"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

function makeStudioDomHarness() {
  const docListeners = new Map();
  function makeMockEl(tag = "div", id = "") {
    const listeners = new Map();
    const el = {
      tagName: tag.toUpperCase(),
      id,
      type: "",
      className: "",
      dataset: {},
      style: {},
      hidden: false,
      disabled: false,
      checked: false,
      value: "",
      textContent: "",
      children: [],
      parentNode: null,
      classList: {
        _set: new Set(),
        add(c) { this._set.add(c); },
        remove(c) { this._set.delete(c); },
        toggle(c, f) {
          if (f === undefined) {
            if (this._set.has(c)) this._set.delete(c); else this._set.add(c);
          } else if (f) this._set.add(c); else this._set.delete(c);
        }
      },
      _listeners: listeners,
      _replaceCalls: 0,
      _rectCalls: 0,
      offsetLeft: 52,
      offsetWidth: 400,
      append(...nodes) { for (const n of nodes) this.appendChild(n); },
      appendChild(n) {
        if (n && n._isFrag) {
          for (const c of n.children) this.appendChild(c);
          return n;
        }
        n.parentNode = this;
        this.children.push(n);
        return n;
      },
      replaceChildren(...nodes) {
        this._replaceCalls++;
        this.children = [];
        for (const n of nodes) this.appendChild(n);
      },
      contains(target) {
        if (target === this) return true;
        return this.children.some(c => c.contains?.(target));
      },
      closest() { return null; },
      querySelector(sel) {
        const want = sel.toUpperCase();
        for (const c of this.children) {
          if (c.tagName === want) return c;
          const nested = c.querySelector?.(sel);
          if (nested) return nested;
        }
        return null;
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = node => {
          for (const c of node.children || []) {
            if (sel === "button" && c.tagName === "BUTTON") out.push(c);
            else if (sel === ".rs-tab" && String(c.className || "").includes("rs-tab")) out.push(c);
            walk(c);
          }
        };
        walk(this);
        return out;
      },
      setAttribute() {},
      addEventListener(ev, fn) {
        if (!listeners.has(ev)) listeners.set(ev, []);
        listeners.get(ev).push(fn);
      },
      dispatch(ev, payload = {}) {
        const list = listeners.get(ev) || [];
        for (const fn of list) fn({ target: el, preventDefault() {}, stopPropagation() {}, ...payload });
      },
      click() { this.dispatch("click"); },
      getBoundingClientRect() {
        this._rectCalls++;
        return { left: 52, width: 400, top: 0, height: 40 };
      }
    };
    Object.defineProperty(el, "nextSibling", {
      get() {
        if (!this.parentNode) return null;
        const idx = this.parentNode.children.indexOf(this);
        return idx >= 0 ? (this.parentNode.children[idx + 1] || null) : null;
      }
    });
    return el;
  }

  const byId = new Map();
  const ids = [
    "studioApp", "packPill", "packDot", "packName", "packMenu", "kitChip", "sumBadge",
    "btnUndo", "btnRedo", "vrmaFileInput", "btnImport", "btnExport", "btnSave", "saveLbl", "saveCnt",
    "studioBanner", "studioBannerMsg", "studioBannerReload", "studioBannerDismiss",
    "studioError", "studioErrorTitle", "studioErrorBody", "studioErrorPacks",
    "studioWork", "railScroll", "railFootL", "railFootR",
    "vp", "studioCanvas", "studioOverlay", "vpHint", "vpLoading", "toast",
    "segSlot", "segProp", "btnThemeToggle", "btnCamReset",
    "btnPlay", "btnLoop", "tlTime", "pDur", "vDur", "pEase", "vEase",
    "btnSnap", "track", "ruler", "lane", "playhead",
    "inspHead", "inspBody", "expoStrip", "tabBadge",
    "exportScrim", "mdTitle", "mdPre", "mdDownload", "mdCopy", "mdClose",
    "importScrim", "impFileName", "impPickBtn", "impKeyInp", "impSentinelRow", "impSentinelSwt",
    "impSentinelChk", "impReplaceRow", "impReplaceSwt", "impReplaceChk", "impErr", "impCancel", "impSubmit"
  ];
  for (const id of ids) byId.set(id, makeMockEl("div", id));
  byId.get("studioError").hidden = true;
  byId.get("exportScrim").hidden = true;
  byId.get("importScrim").hidden = true;
  byId.get("studioBanner").hidden = true;
  const initB = makeMockEl("b");
  initB.textContent = "0.00";
  const initTxt = { nodeType: 3, nodeValue: " / 1.40s", parentNode: null };
  byId.get("tlTime").append(initB, initTxt);

  for (const prop of ["none", "laptop", "smartphone"]) {
    const b = makeMockEl("button");
    b.dataset.prop = prop;
    byId.get("segProp").appendChild(b);
  }

  const documentObj = {
    documentElement: { dataset: { theme: "dark" } },
    activeElement: null,
    getElementById: id => byId.get(id) || null,
    createElement: tag => makeMockEl(tag),
    createTextNode: txt => ({ nodeType: 3, nodeValue: String(txt), parentNode: null }),
    createDocumentFragment: () => ({ _isFrag: true, children: [], appendChild(n) { this.children.push(n); } }),
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener(ev, fn) {
      if (!docListeners.has(ev)) docListeners.set(ev, []);
      docListeners.get(ev).push(fn);
    },
    dispatch(ev, payload = {}) {
      let prevented = false;
      const e = { preventDefault() { prevented = true; }, ...payload };
      for (const fn of docListeners.get(ev) || []) fn(e);
      return prevented;
    }
  };

  const windowObj = {
    WsCompanion: {},
    WsRigStudioBoot: {},
    addEventListener() {},
    removeEventListener() {}
  };

  return { byId, initB, initTxt, documentObj, windowObj, makeMockEl };
}

test("P0-1 & P0-2 & P1-1 & M1: rigStudioStage prevents 2^N rAF explosion, stops idle rAF, avoids layout/SVG teardown, and wakes on gizmo hover", async () => {
  let nowMs = 0;
  const rafQueue = [];
  let nextRafId = 1;
  let maxConcurrentRaf = 0;
  let webglOpts = null;
  let vpRectCalls = 0;
  let svgReplaceCalls = 0;
  let tcInstance = null;

  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
    copy(v) { this.x = v.x; this.y = v.y; this.z = v.z; return this; }
    clone() { return new Vector3(this.x, this.y, this.z); }
    project() { return this; }
  }
  class Vector2 { set() { return this; } }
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
  class GLTFLoader {
    register() {}
    async parseAsync() {
      const vrmScene = new Object3D("vrm");
      const bones = {
        hips: new Object3D(), chest: new Object3D(), head: new Object3D(),
        leftUpperArm: new Object3D(), rightUpperArm: new Object3D()
      };
      bones.chest.position.set(0, 1.15, 0);
      bones.head.position.set(0, 1.48, 0);
      return {
        scene: vrmScene,
        userData: {
          vrm: {
            meta: { metaVersion: "1" },
            scene: vrmScene,
            humanoid: { getNormalizedBoneNode: n => bones[n] || null },
            expressionManager: { expressions: [], setValue() {} },
            lookAt: {},
            update() {}
          }
        }
      };
    }
  }

  const fakeRuntime = {
    THREE: {
      LoopOnce: 2200, LoopRepeat: 2201, Vector3, Vector2, Object3D, Scene: Object3D, Group: Object3D, Box3,
      GridHelper: class extends Object3D {
        constructor() { super(); this.material = { dispose() {} }; this.geometry = { dispose() {} }; }
      },
      PerspectiveCamera: class extends Object3D { constructor() { super(); this.fov = 26; this.aspect = 1; } updateProjectionMatrix() {} },
      WebGLRenderer: class {
        constructor(o) { webglOpts = o; this.shadowMap = {}; }
        setClearColor() {} setPixelRatio() {} setSize() {} setScissorTest() {} setScissor() {} setViewport() {} render() {} dispose() {}
      },
      OctahedronGeometry: class { dispose() {} }, BoxGeometry: class { dispose() {} }, SphereGeometry: class { dispose() {} },
      MeshBasicMaterial: class { dispose() {} },
      Mesh: class extends Object3D {},
      Raycaster: class { setFromCamera() {} intersectObjects() { return []; } },
      AnimationMixer: class { stopAllAction() {} uncacheRoot() {} },
      SRGBColorSpace: 0, NoToneMapping: 0
    },
    OrbitControls: class { constructor() { this.target = new Vector3(); } addEventListener() {} update() {} dispose() {} },
    TransformControls: class extends Object3D {
      constructor() {
        super();
        this.object = null;
        this.axis = null;
        this._ev = new Map();
        tcInstance = this;
      }
      setMode() {} setSize() {}
      addEventListener(k, fn) { if (!this._ev.has(k)) this._ev.set(k, []); this._ev.get(k).push(fn); }
      attach(obj) { this.object = obj; }
      detach() { this.object = null; }
      dispose() {}
    },
    GLTFLoader,
    VRMLoaderPlugin: class {},
    VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: a => a
  };

  const makeSvgEl = tag => ({ tag, attrs: {}, textContent: "", setAttribute(k, v) { this.attrs[k] = String(v); } });
  const svgChildren = [];
  const overlaySvg = {
    attrs: {},
    setAttribute(k, v) { this.attrs[k] = String(v); },
    appendChild(n) { svgChildren.push(n); return n; },
    replaceChildren() { svgReplaceCalls++; }
  };
  const viewportEl = {
    addEventListener() {}, removeEventListener() {},
    getBoundingClientRect() { vpRectCalls++; return { width: 640, height: 480 }; }
  };
  const canvasListeners = new Map();
  const canvas = {
    addEventListener(ev, fn) { if (!canvasListeners.has(ev)) canvasListeners.set(ev, []); canvasListeners.get(ev).push(fn); },
    removeEventListener(ev, fn) {
      const list = canvasListeners.get(ev);
      if (list) canvasListeners.set(ev, list.filter(f => f !== fn));
    },
    dispatch(ev) { for (const fn of canvasListeners.get(ev) || []) fn({}); },
    getBoundingClientRect: () => ({ width: 640, height: 480, left: 0, top: 0 })
  };

  const context = vm.createContext({
    window: {
      devicePixelRatio: 1,
      WsCompanion: {
        vrmRuntimeLoader: async () => fakeRuntime,
        vrmCoLeadProps: { createCoLeadProps: () => ({
          layoutProp() {}, setCalibration() {}, getPropObjects: () => [], updateVisuals() {},
          getPropAnchorWorld: () => ({ x: 0, y: 1, z: 0 }), dispose() {}
        }) },
        vrmStudio: {
          createStudioLighting: () => ({ applyTheme() {}, attachPropEnvironment() {}, dispose() {} }),
          measureBust: () => ({ headY: 1.45, headZ: 0, chestY: 1.18, centerX: 0, bustSpan: 0.27 }),
          solveBustFraming: () => ({ targetY: 1.35, frameHeight: 0.9, headroomRatio: 0.12, dist: 1.8, limitedBy: "height" })
        },
        vrmClip: {
          applySampleToTargets: () => ({ eyeYaw: 0, eyePitch: 0, expressionTargets: null })
        }
      }
    },
    document: {
      hidden: false,
      addEventListener() {}, removeEventListener() {},
      createElementNS: (_ns, tag) => makeSvgEl(tag)
    },
    performance: { now: () => nowMs },
    requestAnimationFrame: fn => {
      const id = nextRafId++;
      rafQueue.push({ id, fn });
      if (rafQueue.length > maxConcurrentRaf) maxConcurrentRaf = rafQueue.length;
      return id;
    },
    cancelAnimationFrame: id => {
      const i = rafQueue.findIndex(r => r.id === id);
      if (i >= 0) rafQueue.splice(i, 1);
    },
    fetch: async () => ({ ok: true, arrayBuffer: async () => new Uint8Array([1, 2, 3]).buffer }),
    console
  });

  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-pip.js"), "utf8"), context);
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-preview.js"), "utf8"), context);
  vm.runInContext(
    fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage-gizmos.js"), "utf8"),
    context,
    { filename: "dashboard-companion-rig-studio-stage-gizmos.js" }
  );
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage-quad.js"), "utf8"), context);
  vm.runInContext(
    fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-stage.js"), "utf8"),
    context,
    { filename: "dashboard-companion-rig-studio-stage.js" }
  );

  const sample = { head: { yaw_deg: 5, pitch_deg: 0 }, hands: {}, expression: null };
  let stageRef = null;
  const stage = context.window.WsCompanion.rigStudioStage.createStage({
    canvas, overlaySvg, viewportEl,
    getSpeed: () => 1.0,
    onPlayStep: () => {
      stageRef.applyClipSample(sample, null);
      stageRef.markActive();
    }
  });
  stageRef = stage;

  await stage.loadVrm("model.vrm");
  assert.equal(webglOpts?.powerPreference, "high-performance");
  assert.equal(stage.isGridVisible(), true);
  stage.setGridVisible(false);
  assert.equal(stage.getDebugState().gridVisible, false);
  stage.setTheme("light");
  stage.setGridVisible(true);
  const points = stage.getHumanoidFramingPoints();
  assert.deepEqual(Array.from(points.head), [0, 1.48, 0]);
  assert.deepEqual(Array.from(points.min), [0, 0, 0]);
  assert.equal(points.leftHand, undefined, "optional missing bones are omitted");
  stage.setCameraView({ preset: "face", position: [0.123456, 1.6, 2.1], target: [0, 1.5, 0] });
  const cameraState = JSON.parse(JSON.stringify(stage.getCameraState()));
  assert.deepEqual(cameraState, { preset: "face", position: [0.1235, 1.6, 2.1], target: [0, 1.5, 0] });
  stage.setCameraView({ position: [NaN, 0, 0], target: [0, 0, 0] });
  assert.deepEqual(JSON.parse(JSON.stringify(stage.getCameraState())), cameraState);
  stage.resetCamera();
  assert.equal(stage.getCameraState().preset, "reset");


  assert.equal(rafQueue.length, 1);
  nowMs += 16;
  rafQueue.shift().fn(nowMs);
  assert.equal(rafQueue.length, 0, "idle stage must stop rAF after 1 frame");
  assert.equal(stage.getDebugState().rafActive, false);

  // M1: Hovering a gizmo axis wakes 1 on-demand frame; empty-canvas pointermove wakes 0 frames.
  stage.setCalibrationProp("laptop");
  while (rafQueue.length > 0) rafQueue.shift().fn(nowMs);
  tcInstance.axis = null;
  canvas.dispatch("pointermove");
  assert.equal(rafQueue.length, 0, "moving pointer over empty canvas must not wake rAF");
  tcInstance.axis = "X";
  canvas.dispatch("pointermove");
  assert.equal(rafQueue.length, 1, "hovering gizmo axis must wake 1 frame on demand");
  nowMs += 16;
  rafQueue.shift().fn(nowMs);
  assert.equal(rafQueue.length, 0);

  // Re-entrant playback never exceeds 1 concurrent rAF and avoids layout/SVG rebuilds.
  const rectCallsBeforePlay = vpRectCalls;
  stage.setPlaying(true, "clip");
  assert.equal(rafQueue.length, 1);
  for (let i = 0; i < 20; i++) {
    nowMs += 16;
    const batch = rafQueue.splice(0, rafQueue.length);
    assert.equal(batch.length, 1, `frame ${i}: expected 1 live rAF`);
    batch[0].fn(nowMs);
    assert.equal(rafQueue.length, 1, `frame ${i}: expected 1 scheduled rAF`);
  }
  assert.equal(maxConcurrentRaf, 1);
  assert.equal(vpRectCalls, rectCallsBeforePlay);
  assert.equal(svgReplaceCalls, 0);
  assert.equal(svgChildren.length, 0, "main viewport creates no safe-frame guide nodes");

  stage.setPlaying(false, "clip");
  while (rafQueue.length > 0) {
    nowMs += 16;
    rafQueue.shift().fn(nowMs);
  }
  assert.equal(stage.getDebugState().rafActive, false);
  stage.dispose();
  assert.equal((canvasListeners.get("pointermove") || []).length, 0, "dispose removes pointermove listener");
});

test("P1-1 CSS: WebGL-overlapping rig-studio floating controls remove backdrop-filter", () => {
  const css = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio.css"), "utf8");
  const layout = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-layout.css"), "utf8");
  assert.doesNotMatch(css + layout, /backdrop-filter\s*:/);
  // Segments sit on the opaque toolbar/popover surfaces; the bar itself is an opaque card.
  assert.match(css, /\.rs-seg\s*\{[^}]*background:\s*var\(--wb-well\)/);
  assert.match(css, /\.rs-seg-btn\s*\{[^}]*background:\s*var\(--wb-card\)/);
  assert.match(layout, /\.rs-vp-bar\s*\{[^}]*background:\s*var\(--wb-card\)/);
  assert.match(layout, /\.rs-pop\s*\{[^}]*background:\s*var\(--wb-card\)/);
  // The bottom-left hint is plain dim text and never intercepts the stage.
  assert.match(css, /\.rs-hint\s*\{[^}]*pointer-events:\s*none/);
  assert.match(css, /\.rs-playhead\s*\{[^}]*will-change:\s*transform/);
});

test("Undo/Redo history manager: coalescing, MAX_HISTORY=100, vrmaBuffer ref, I2 save fencing, I3 canonicalization, I4 leak recovery, M6 zero-stringify drag", () => {
  const context = vm.createContext({ window: { WsCompanion: {} }, console });
  vm.runInContext(
    fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-history.js"), "utf8"),
    context,
    { filename: "dashboard-companion-rig-studio-history.js" }
  );
  const H = context.window.WsCompanion.rigStudioHistory;
  assert.equal(H.MAX_HISTORY, 100);

  const items = new Map();
  let calibration = { props: {} };
  let calibrationDirty = false;
  let sel = { selectedKey: "wave_hi", selectedKfIdx: 0 };
  const timers = new Map();
  let nextTimerId = 1;
  const runAllTimers = () => {
    for (const [id, fn] of Array.from(timers.entries())) { timers.delete(id); fn(); }
  };

  const hist = H.createHistoryManager({
    getItems: () => items,
    getCalibration: () => calibration,
    setCalibration: c => { calibration = c; },
    setCalibrationDirty: d => { calibrationDirty = d; },
    getSelection: () => sel,
    setTimer: (fn) => { const id = nextTimerId++; timers.set(id, fn); return id; },
    clearTimer: id => { timers.delete(id); }
  });

  // I3: Sparse clip baseline (missing default head fields, hands, expression) matches post-ensureKf shape.
  const sharedVrmaBuf = new ArrayBuffer(16);
  items.set("wave_hi", {
    key: "wave_hi", isSentinel: false, saved: true, kind: "clip", file: "clips/wave_hi.clip.json",
    description: "Initial", expression: "", prop: "", expose_to_agent: false, loop: false, duration_s: 1.4,
    rawEntry: { key: "wave_hi", rev: 1 },
    clip: { schema: "ws-companion-clip/v1", key: "wave_hi", duration_s: 1.4, loop: false, keyframes: [{ t: 0, label: "start", head: { yaw_deg: 0 } }] },
    vrmaBuffer: sharedVrmaBuf,
    dirty: false
  });
  hist.syncSavedBaselinesFromCurrent();
  assert.equal(hist.isItemDirty(items.get("wave_hi")), false);
  assert.equal(hist.isCalibrationDirty(calibration), false);

  // Simulate ensureKf() + appendPropCalibrationSection() lazily populating defaults after baseline.
  const kf0 = items.get("wave_hi").clip.keyframes[0];
  kf0.head = { yaw_deg: 0, pitch_deg: 0, roll_deg: 0, lean_deg: 0, turn_deg: 0 };
  kf0.hands = {
    left: { ik: [0.38, -0.42, 0.28], pole: [0.3, -0.4, -0.85], fingers: { preset: "relaxed" } },
    right: { ik: [-0.38, -0.42, 0.28], pole: [-0.3, -0.4, -0.85], fingers: { preset: "relaxed" } }
  };
  kf0.expression = {};
  calibration.props.smartphone = { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 };
  assert.equal(hist.isItemDirty(items.get("wave_hi")), false, "I3: ensureKf defaults must not mark clip dirty");
  assert.equal(hist.isCalibrationDirty(calibration), false, "I3: default prop calibration must not mark dirty");

  // Gesture coalescing + M6 (syncItemDirty skips JSON.stringify during active gesture, reconciles on commitTx).
  const vmJson = vm.runInContext("JSON", context);
  const origStringify = vmJson.stringify;
  let stringifyCalls = 0;
  vmJson.stringify = (...args) => { stringifyCalls++; return origStringify(...args); };
  hist.beginTx({ kind: "item", key: "wave_hi" });
  assert.equal(hist.isGestureTxActive(), true);
  const stringifyBeforeLoop = stringifyCalls;
  for (let i = 1; i <= 10; i++) {
    items.get("wave_hi").clip.keyframes[0].head.yaw_deg = i * 3;
    hist.syncItemDirty(items.get("wave_hi"));
  }
  assert.equal(stringifyCalls, stringifyBeforeLoop, "M6: syncItemDirty during active gesture drag must not run JSON.stringify");
  assert.equal(hist.commitTx(), true);
  vmJson.stringify = origStringify;
  assert.equal(hist.isGestureTxActive(), false);
  assert.equal(hist.getDebugState().undoCount, 1);
  assert.equal(items.get("wave_hi").dirty, true);

  // Undo back to post-ensureKf beforeSnap clears dirty (I3) and preserves vrmaBuffer reference.
  hist.undo();
  assert.equal(items.get("wave_hi").clip.keyframes[0].head.yaw_deg, 0);
  assert.equal(items.get("wave_hi").dirty, false, "I3: undoing to pre-edit state after ensureKf must clear dirty");
  assert.equal(items.get("wave_hi").vrmaBuffer, sharedVrmaBuf);

  // Calibration edit -> Undo clears calibrationDirty even with default smartphone entry present (I3).
  hist.beginTx({ kind: "calibration" });
  calibration.props.smartphone.offset = [0.2, -0.1, 0.05];
  hist.syncCalibrationDirty();
  hist.commitTx();
  assert.equal(calibrationDirty, true);
  hist.undo();
  assert.equal(calibrationDirty, false, "I3: undoing calibration back to default clears calibrationDirty");

  // I2: Already-saved clip edited, saved with updated rawEntry/file, then undone preserves live server metadata.
  hist.redo(); // redo calibration
  hist.undo(); // back to clean cal
  hist.runTx({ kind: "item", key: "wave_hi" }, () => {
    items.get("wave_hi").clip.keyframes[0].head.yaw_deg = 25;
    hist.syncItemDirty(items.get("wave_hi"));
  });
  items.get("wave_hi").rawEntry = { key: "wave_hi", rev: 2, serverTag: "live" };
  items.get("wave_hi").file = "clips/wave_hi.clip.json";
  hist.recordSavedItem(items.get("wave_hi"));
  assert.equal(items.get("wave_hi").dirty, false);
  hist.undo();
  assert.equal(items.get("wave_hi").clip.keyframes[0].head.yaw_deg, 0);
  assert.equal(items.get("wave_hi").saved, true, "I2: undo across save keeps saved=true");
  assert.deepEqual({ ...items.get("wave_hi").rawEntry }, { key: "wave_hi", rev: 2, serverTag: "live" }, "I2: undo across save preserves live rawEntry");
  assert.equal(items.get("wave_hi").dirty, true);
  hist.redo();
  assert.equal(items.get("wave_hi").dirty, false);

  // I2: Newly created clip saved -> undo must NOT delete server-saved clip or revert saved=false.
  hist.beginTx({ kind: "item", key: "new_clip" });
  items.set("new_clip", {
    key: "new_clip", isSentinel: false, saved: false, kind: "clip", file: "clips/new_clip.clip.json",
    description: "", expression: "", prop: "", expose_to_agent: false, loop: false, duration_s: 1.4,
    rawEntry: null,
    clip: { schema: "ws-companion-clip/v1", key: "new_clip", duration_s: 1.4, loop: false, keyframes: [{ t: 0, label: "start", head: { yaw_deg: 0 } }] },
    dirty: true
  });
  hist.commitTx({ nextKey: "new_clip", selectedKey: "new_clip" });
  hist.runTx({ kind: "item", key: "new_clip" }, () => {
    items.get("new_clip").clip.keyframes[0].head.yaw_deg = 12;
  });
  items.get("new_clip").saved = true;
  items.get("new_clip").rawEntry = { key: "new_clip", kind: "clip", file: "clips/new_clip.clip.json" };
  hist.recordSavedItem(items.get("new_clip"));
  // First undo reverts yaw 12 -> 0 while keeping saved=true.
  hist.undo();
  assert.equal(items.get("new_clip").clip.keyframes[0].head.yaw_deg, 0);
  assert.equal(items.get("new_clip").saved, true);
  assert.equal(items.get("new_clip").dirty, true);
  // Further undos must NOT delete new_clip (creation entry was fenced on save).
  while (hist.canUndo()) hist.undo();
  assert.ok(items.has("new_clip"), "I2: undo must never locally delete a server-saved new clip");
  assert.equal(items.get("new_clip").saved, true, "I2: saved clip must never revert to saved=false");

  // I4: Leaked non-debounced transaction does not lock out subsequent beginTx/runTx.
  hist.reset({ clearSaved: false });
  hist.beginTx({ kind: "item", key: "wave_hi" });
  items.get("wave_hi").clip.keyframes[0].head.yaw_deg = 11;
  // Simulate leak (no commitTx called): next beginTx auto-commits leaked tx and opens new one cleanly.
  assert.equal(hist.beginTx({ kind: "item", key: "wave_hi" }), true, "I4: beginTx must recover from leaked tx");
  items.get("wave_hi").clip.keyframes[0].head.yaw_deg = 22;
  assert.equal(hist.commitTx(), true);
  assert.equal(hist.getDebugState().undoCount, 2);

  // Debounced text burst flushes on undo; isGestureTxActive is false during debounced edit.
  hist.touchDebouncedTx({ kind: "item", key: "wave_hi", fieldTag: "description" });
  assert.equal(hist.isGestureTxActive(), false, "I4: debounced text edit is not a gesture tx");
  items.get("wave_hi").description = "Burst";
  hist.undo();
  assert.equal(items.get("wave_hi").description, "Initial");
  runAllTimers();

  // MAX_HISTORY = 100 cap.
  hist.reset({ clearSaved: false });
  for (let i = 1; i <= 125; i++) {
    hist.runTx({ kind: "item", key: "wave_hi" }, () => {
      items.get("wave_hi").clip.keyframes[0].head.yaw_deg = i;
    });
  }
  assert.equal(hist.getDebugState().undoCount, 100);
  while (hist.canUndo()) hist.undo();
  assert.equal(items.get("wave_hi").clip.keyframes[0].head.yaw_deg, 25);
});

test("I1, I4, M2, M3, M5, P0-2 & P1-2: discard sentinel override, shortcut guards, calibration undo keeps selection, VRMA catch + prop resync, translateX & in-place inspector sync", async () => {
  const { byId, initB, initTxt, documentObj, windowObj, makeMockEl } = makeStudioDomHarness();
  const stageCalls = { setProp: [], setCalibration: [], setPlaying: [], stopVrma: 0, loadVrmaBuffer: [] };
  let rejectNextVrma = false;

  const context = vm.createContext({
    window: windowObj,
    document: documentObj,
    URLSearchParams,
    requestAnimationFrame: fn => { fn(); return 1; },
    cancelAnimationFrame() {},
    setTimeout,
    clearTimeout,
    fetch: async url => {
      if (String(url).includes("/pack.json")) {
        return { ok: true, json: async () => ({ id: "demo", model: "model.vrm", sentinels: {}, actions: [], calibration: { props: {} } }) };
      }
      return { ok: true, json: async () => ({ packs: [{ id: "demo", name: "Demo", renderer: "vrm", rev: "1" }] }) };
    },
    console
  });

  windowObj.WsCompanion.rigStudioStage = {
    createStage: () => ({
      loadVrm: async () => ({ isVrm0: false, chains: { right: { chainLen: 0.48 } } }),
      applyClipSample() {},
      setTheme() {}, setSlot() {}, setSide() {},
      setProp: p => stageCalls.setProp.push(p),
      setCalibration: c => stageCalls.setCalibration.push(c),
      setPlaying: (f, k) => stageCalls.setPlaying.push([f, k]),
      stopVrma: () => { stageCalls.stopVrma++; },
      setVrmaLoop() {},
      loadVrmaBuffer: (buf, loop) => {
        stageCalls.loadVrmaBuffer.push([buf, loop]);
        if (rejectNextVrma) return Promise.reject(new Error("corrupt vrma"));
        return Promise.resolve({ duration_s: 1.0 });
      },
      getDebugState: () => ({ ready: true })
    })
  };

  for (const file of [
    "dashboard-companion-vrm-variants.js",
    "dashboard-companion-vrm-pose-beats.js",
    "dashboard-companion-vrm-pose.js",
    "dashboard-companion-vrm-ik.js",
    "dashboard-companion-vrm-clip.js",
    "dashboard-companion-rig-studio-model.js",
    "dashboard-companion-rig-studio-history.js",
    "dashboard-companion-rig-studio-timeline.js",
    "dashboard-companion-rig-studio.js"
  ]) {
    vm.runInContext(
      fs.readFileSync(path.join(__dirname, "assets", file), "utf8"),
      context,
      { filename: file }
    );
  }

  // Wait for loadPackAndBoot() to finish creating coordinator's stage handle.
  for (let i = 0; i < 10 && !windowObj.WsCompanion._rigStudio.stage; i++) {
    await new Promise(r => setImmediate(r));
  }
  const S = windowObj.WsCompanion._rigStudio;
  const rs = windowObj.WsCompanion.rigStudio;
  assert.ok(S.stage, "coordinator booted stage handle");
  byId.get("studioError").hidden = true;

  // P0-2: translateX playhead & zero-replace tlTime update.
  const clip = rs.makeDefaultClip("wave_hi", { duration_s: 2.0 });
  S.state.items.set("wave_hi", {
    key: "wave_hi", isSentinel: false, saved: true, kind: "clip",
    file: "clips/wave_hi.clip.json", prop: "smartphone", loop: false, duration_s: 2.0,
    clip, dirty: false
  });
  S.history.recordSavedItem(S.state.items.get("wave_hi"));
  S.state.selectedKey = "wave_hi";
  S.state.selectedKfIdx = 0;
  S.state.propId = "laptop";
  S.state.calibration = { props: { laptop: { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 } } };
  S.history.recordSavedCalibration(S.state.calibration);

  S.measureTimelineMetrics();
  const rectBefore = byId.get("lane")._rectCalls + byId.get("track")._rectCalls;
  const replaceBefore = byId.get("tlTime")._replaceCalls;
  S.state.playTime = 1.0;
  S.updateTimelineTimeReadout(2.0);
  assert.equal(initB.textContent, "1.00");
  assert.equal(initTxt.nodeValue, " / 2.00s");
  assert.equal(byId.get("playhead").style.transform, "translateX(252.0px)");
  assert.equal(byId.get("playhead").style.left, undefined);
  assert.equal(byId.get("tlTime")._replaceCalls, replaceBefore);
  assert.equal(byId.get("lane")._rectCalls + byId.get("track")._rectCalls, rectBefore);

  clip.keyframes[0].head.yaw_deg = 22;

  // M3: Undoing calibration slice must NOT switch selected clip or stop playback!
  S.state.selectedKey = "wave_hi";
  S.history.runTx({ kind: "calibration" }, () => {
    S.state.calibration.props.laptop.offset = [0.15, 0, 0];
    S.history.syncCalibrationDirty();
  });
  S.state.selectedKey = "idle";
  S.state.playing = true;
  const stopCallsBeforeCalUndo = stageCalls.setPlaying.length;
  windowObj.WsRigStudio.undo();
  assert.equal(S.state.selectedKey, "idle", "M3: calibration undo must not switch selectedKey");
  assert.equal(S.state.playing, true, "M3: calibration undo must not stop playback");
  assert.equal(stageCalls.setPlaying.length, stopCallsBeforeCalUndo);
  assert.equal(S.state.calibrationDirty, false);

  // I4 & M2: Keyboard shortcut blocked during active gesture tx AND when focus is inside <select>.
  S.state.selectedKey = "wave_hi";
  S.history.runTx({ kind: "item", key: "wave_hi" }, () => {
    S.state.items.get("wave_hi").clip.keyframes[0].head.yaw_deg = 33;
  });
  const selectEl = makeMockEl("select");
  documentObj.activeElement = selectEl;
  const preventedOnSelect = documentObj.dispatch("keydown", { key: "z", metaKey: true, target: selectEl });
  assert.equal(preventedOnSelect, false, "M2: Cmd+Z must not intercept when <select> is focused");
  assert.equal(S.state.items.get("wave_hi").clip.keyframes[0].head.yaw_deg, 33);

  documentObj.activeElement = null;
  S.history.beginTx({ kind: "item", key: "wave_hi" });
  const preventedInGesture = documentObj.dispatch("keydown", { key: "z", metaKey: true, target: byId.get("vp") });
  assert.equal(preventedInGesture, false, "I4: Cmd+Z must be ignored during active gesture drag");
  S.history.cancelTx();

  // Normal Cmd+Z executes undo and re-syncs stage prop (M5).
  const preventedNormal = documentObj.dispatch("keydown", { key: "z", metaKey: true, target: byId.get("vp") });
  assert.equal(preventedNormal, true);
  assert.equal(S.state.items.get("wave_hi").clip.keyframes[0].head.yaw_deg, 22);
  assert.equal(S.state.propId, "smartphone", "M5: undo re-syncs stage prop to restored clip prop");

  // Q1: even an incorrectly marked editable std preview cannot reach saving.
  S.state.items.set("std:pose/test", { key: "std:pose/test", kind: "clip-v2", stdRef: "std:pose/test", readOnly: false, dirty: true });
  assert.equal(S.dirtyItems().some(it => it.stdRef), false);
  S.state.items.delete("std:pose/test");

  // Q3: closed modal markup must not block Space; focused controls and open modals must.
  S.state.drawerMode = "timeline-v1";
  const space = target => documentObj.dispatch("keydown", { key: " ", target });
  assert.equal(space(byId.get("vp")), true);
  const interactive = makeMockEl("button");
  interactive.closest = () => interactive;
  documentObj.activeElement = interactive;
  assert.equal(space(interactive), false);
  documentObj.activeElement = null;
  documentObj.querySelector = selector => selector === ".rs-modal-scrim:not([hidden])" ? {} : null;
  assert.equal(space(byId.get("vp")), false);
  documentObj.querySelector = () => null;

  // Q7: preview loop never alters saved metadata or creates a history transaction.
  const vrma = { key: "preview", kind: "vrma", loop: true, saved: true, readOnly: true, vrmaBuffer: new ArrayBuffer(8), dirty: false };
  S.state.items.set(vrma.key, vrma);
  const loopCalls = [];
  S.stage.setVrmaLoop = value => loopCalls.push(value);
  await windowObj.WsRigStudio.selectClip(vrma.key);
  const historyBefore = JSON.stringify(S.history.getDebugState());
  const dirtyBefore = windowObj.WsRigStudio.getState().dirtyCount;
  byId.get("btnLoop").click();
  assert.equal(vrma.loop, true);
  assert.equal(vrma.dirty, false);
  assert.equal(S.state.vrmaPreviewLoop, false);
  assert.deepEqual(loopCalls, [false]);
  assert.equal(byId.get("btnLoop").classList._set.has("rs-on"), false);
  assert.equal(windowObj.WsRigStudio.getState().dirtyCount, dirtyBefore);
  assert.equal(JSON.stringify(S.history.getDebugState()), historyBefore);
  await windowObj.WsRigStudio.selectClip("wave_hi");
  await windowObj.WsRigStudio.selectClip(vrma.key);
  assert.equal(S.state.vrmaPreviewLoop, true);
  assert.equal(byId.get("btnLoop").classList._set.has("rs-on"), true);

  // M5: Rejected stage.loadVrmaBuffer during undo/redo is caught and shows banner (no unhandled rejection).
  const vrmaBuf = new ArrayBuffer(8);
  S.state.items.set("dance_vrma", {
    key: "dance_vrma", isSentinel: false, saved: true, kind: "vrma",
    file: "clips/dance_vrma.vrma", loop: true, duration_s: 1.0,
    vrmaBuffer: vrmaBuf, dirty: false
  });
  S.history.recordSavedItem(S.state.items.get("dance_vrma"));
  S.state.selectedKey = "dance_vrma";
  S.history.runTx({ kind: "item", key: "dance_vrma" }, () => {
    S.state.items.get("dance_vrma").loop = false;
  });
  S.state.selectedKey = "wave_hi";
  byId.get("studioBanner").hidden = true;
  rejectNextVrma = true;
  windowObj.WsRigStudio.undo();
  await new Promise(r => setImmediate(r));
  assert.equal(byId.get("studioBanner").hidden, false, "M5: rejected loadVrmaBuffer must surface banner instead of unhandled rejection");
  assert.match(byId.get("studioBannerMsg").textContent, /corrupt vrma/);

  // Draft undo/redo priority on toolbar (#btnUndo/#btnRedo) and Ctrl/Cmd+Z, Shift+Z, Ctrl+Y without calling S.author.restore().
  rejectNextVrma = false;
  windowObj.WsRigStudio.redo();
  await new Promise(r => setImmediate(r));
  let draftLevel = 0;
  let maxDraft = 1;
  let draftActive = false;
  let restoreCalls = 0;
  let draftUndoCalls = 0;
  let draftRedoCalls = 0;
  const classicBeforeDraft = S.history.getDebugState().undoCount;
  S.author = {
    restore() { restoreCalls++; },
    syncChrome() {},
    flush: async () => {},
  };
  S.draftHistory = {
    canUndo: () => !draftActive && draftLevel > 0,
    canRedo: () => !draftActive && draftLevel < maxDraft,
    isActive: () => draftActive,
    undo() {
      if (draftLevel <= 0) return false;
      draftLevel--;
      draftUndoCalls++;
      return true;
    },
    redo() {
      if (draftLevel >= maxDraft) return false;
      draftLevel++;
      draftRedoCalls++;
      return true;
    },
  };
  draftLevel = 1;
  S.syncTopBar();
  assert.equal(byId.get("btnUndo").disabled, false, "toolbar Undo enables for draft history");
  assert.equal(byId.get("btnRedo").disabled, true);

  // Active draft gesture blocks keyboard shortcuts.
  draftActive = true;
  assert.equal(documentObj.dispatch("keydown", { key: "z", ctrlKey: true, target: byId.get("vp") }), false);
  assert.equal(draftUndoCalls, 0);
  draftActive = false;

  // Ctrl+Z undoes draft first without touching classic history or calling restore().
  assert.equal(documentObj.dispatch("keydown", { key: "z", ctrlKey: true, target: byId.get("vp") }), true);
  assert.equal(draftUndoCalls, 1);
  assert.equal(restoreCalls, 0);
  assert.equal(S.history.getDebugState().undoCount, classicBeforeDraft);
  assert.equal(byId.get("btnRedo").disabled, false, "toolbar Redo enables after draft undo");

  // Ctrl+Y redoes draft step, Cmd+Shift+Z redoes draft step, #btnUndo/#btnRedo trigger draft first.
  assert.equal(documentObj.dispatch("keydown", { key: "y", ctrlKey: true, target: byId.get("vp") }), true);
  assert.equal(draftRedoCalls, 1);
  assert.equal(draftLevel, 1);
  byId.get("btnUndo").click();
  assert.equal(draftUndoCalls, 2);
  assert.equal(draftLevel, 0);
  assert.equal(documentObj.dispatch("keydown", { key: "Z", metaKey: true, shiftKey: true, target: byId.get("vp") }), true);
  assert.equal(draftRedoCalls, 2);
  assert.equal(draftLevel, 1);
  assert.equal(restoreCalls, 0, "draft undo/redo never calls workspace restore()");

  // Exhausting draft undo falls back to classic history undo and calls restore().
  byId.get("btnUndo").click();
  assert.equal(draftLevel, 0);
  if (classicBeforeDraft > 0) {
    byId.get("btnUndo").click();
    assert.equal(S.history.getDebugState().undoCount, classicBeforeDraft - 1);
    assert.equal(restoreCalls, 1);
  }
});
