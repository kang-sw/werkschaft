const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const EXPR_NAMES = ["neutral", "happy", "sad", "blink", "relaxed", "angry", "surprised"];
const BONES = ["spine", "chest", "upperChest", "neck", "head", "leftUpperArm", "rightUpperArm"];
const MIXED_X = 0.05;

function makeQuat() {
  return {
    x: 0, y: 0, z: 0, w: 1,
    set(x, y, z, w) { this.x = x; this.y = y; this.z = z; this.w = w; }
  };
}

function loadPreview() {
  const exprValues = new Map();
  const eyeSmileMorph = [0.25];
  const lookTarget = { position: { x: 0, y: 0, z: 0, set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; } } };
  const bones = Object.fromEntries(BONES.map(name => [name, makeQuat()]));
  const expressionManager = {
    expressions: EXPR_NAMES.map(expressionName => ({ expressionName })),
    setValue(name, value) { exprValues.set(name, value); },
    getValue(name) { return exprValues.get(name) ?? 0; },
    update() {}
  };
  const scene = {
    traverse(fn) {
      fn({ morphTargetDictionary: { Fcl_EYE_Joy: 0 }, morphTargetInfluences: eyeSmileMorph });
    },
    updateMatrixWorld() {}
  };
  const boneNodes = Object.fromEntries(BONES.map(name => [name, {
    quaternion: bones[name],
    ...(name === "head" ? { getWorldPosition(target) { target.x = 0; target.y = 1.4; target.z = 0; return target; } } : {})
  }]));
  const vrm = {
    scene, meta: { metaVersion: "1" }, update() {}, expressionManager,
    humanoid: { getNormalizedBoneNode: name => boneNodes[name] || null }
  };
  const C = {
    clipV2: { schema: "ws-companion-clip/v2" },
    own: (object, key) => Object.prototype.hasOwnProperty.call(object, key) ? object[key] : undefined,
    clamp: (value, lo, hi) => Math.max(lo, Math.min(hi, value))
  };
  const context = vm.createContext({ window: { WsCompanion: C }, console });
  for (const name of ["vrm-motion", "vrm-actuators", "vrm-expr", "rig-studio-preview"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", `dashboard-companion-${name}.js`), "utf8"), context);
  }
  const rigs = [];
  let frameAmounts = new Map();
  let frameReflexes = new Map();
  let eyeStepCalls = 0;
  let eyeNonPositiveSteps = 0;
  const realCreateEye = C.vrmActuators.createEyeActuator;
  C.vrmActuators = {
    ...C.vrmActuators,
    createEyeActuator(seed) {
      const eye = realCreateEye(seed);
      const realStep = eye.step;
      return {
        ...eye,
        step(dt, blink, saccade) {
          eyeStepCalls++;
          if (!(Number.isFinite(dt) && dt > 0)) eyeNonPositiveSteps++;
          return realStep(dt, blink, saccade);
        }
      };
    }
  };
  C.createClipRig = (engine, clipOptions) => {
    const rig = {
      frames: 0,
      frame(evaluate, config) {
        rig.frames++;
        for (const name of BONES) bones[name].set(MIXED_X, 0, 0, Math.sqrt(1 - MIXED_X * MIXED_X));
        evaluate({});
        clipOptions.expressions?.(frameAmounts, frameReflexes, config);
        clipOptions.baseEyes?.();
        clipOptions.eyeSmile?.();
      },
      dispose() { rig.disposed = true; },
      getPropObjects: () => [],
      anchorInto: () => false,
      authorFrame: () => ({ host: {}, total: 0 })
    };
    rigs.push(rig);
    return rig;
  };
  const options = { vrm, THREE: {}, scene, lookTarget, expressionMap: {} };
  const preview = C.rigStudioPreview.createClip(options);
  const asset = (config = {}) => {
    const state = { expression: config.expression ?? "idle", reflex: config.reflex, breakout: config.breakout ?? null, gaze: config.gaze ?? null };
    return {
      kind: "layered-mixer",
      engine: {},
      state,
      frame() { return ["mixer"]; },
      expression() { return state.expression; },
      reflex() { return state.reflex; },
      breakout() { return state.breakout; },
      gaze() { return state.gaze; },
      continuity() { return null; },
      active() { return true; },
      amounts: config.amounts ? new Map(Object.entries(config.amounts)) : new Map(),
      reflexes: new Map(Object.entries(config.reflexes || {}))
    };
  };
  const sample = (assetValue, total, dt) => {
    frameAmounts = assetValue.amounts;
    frameReflexes = assetValue.reflexes;
    preview.sample(assetValue, total, dt);
  };
  const values = () => Object.fromEntries(EXPR_NAMES.map(name => [name, exprValues.get(name) ?? 0]));
  const poses = () => Object.fromEntries(BONES.map(name => [name, [bones[name].x, bones[name].y, bones[name].z, bones[name].w]]));
  const eyes = () => ({ x: lookTarget.position.x, y: lookTarget.position.y, z: lookTarget.position.z });
  return {
    C, vrm, preview, asset, sample, values, poses, eyes, exprValues, eyeSmileMorph, rigs,
    eyeCalls: () => ({ total: eyeStepCalls, nonPositive: eyeNonPositiveSteps })
  };
}

const near = (a, b, eps, label) => assert.ok(Math.abs(a - b) <= eps, `${label || "value"}: ${a} != ${b}`);
const poseDelta = (poseA, poseB) => {
  let max = 0;
  for (const name of BONES) {
    const a = poseA[name], b = poseB[name];
    for (let i = 0; i < 4; i++) max = Math.max(max, Math.abs(a[i] - b[i]));
  }
  return max;
};

test("replay zero/duplicate samples are stable, exact t=0 applies instantaneously, and eye/breakout do not step", () => {
  const h = loadPreview();
  const asset = h.asset({ expression: "happy", breakout: { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 1 } });
  h.preview.setReplayIsolation(true);
  h.sample(asset, 0, 0);
  const first = h.values();
  const firstPose = h.poses();
  const firstEyes = h.eyes();
  assert.equal(first.happy, 1, "t=0 instantaneous expression target includes preexisting controller baseline");
  assert.equal(first.neutral, 0);
  assert.equal(h.eyeCalls().total, 0, "zero-delta sample never steps the eye actuator");
  assert.equal(h.eyeCalls().nonPositive, 0);
  assert.deepEqual(h.poses(), firstPose, "t=0 declared breakout has no advanced pose");

  h.sample(asset, 0, 0);
  h.sample(asset, 0, 0);
  assert.deepEqual(h.values(), first, "duplicate t=0 samples produce identical facial output");
  assert.deepEqual(h.poses(), firstPose, "duplicate t=0 samples produce identical breakout pose");
  assert.deepEqual(h.eyes(), firstEyes, "duplicate t=0 samples do not advance saccade state");
  assert.equal(h.eyeCalls().total, 0);

  // Advance positive time so both eyes and breakout become visible, then repeat.
  for (let i = 1; i <= 12; i++) h.sample(asset, i * 0.05, 0.05);
  assert.ok(h.eyeCalls().total > 0, "positive replay steps advance the real eye actuator");
  assert.equal(h.eyeCalls().nonPositive, 0, "replay never passes a non-positive dt to the eye actuator");
  const advancedValues = h.values();
  const advancedPose = h.poses();
  const advancedEyes = h.eyes();
  assert.ok(poseDelta(advancedPose, firstPose) > 0.001, "real breakout lean is applied on positive steps");
  assert.ok(Math.abs(advancedEyes.x - firstEyes.x) > 1e-6 || Math.abs(advancedEyes.y - firstEyes.y) > 1e-6,
    "real eye saccade output moves on positive steps");

  h.sample(asset, 0.6, 0);
  h.sample(asset, 0.6, 0);
  assert.deepEqual(h.values(), advancedValues, "duplicate nonzero timestamp keeps facial values exact");
  assert.deepEqual(h.poses(), advancedPose, "duplicate nonzero timestamp keeps breakout pose exact");
  assert.deepEqual(h.eyes(), advancedEyes, "duplicate nonzero timestamp does not step the eye controller");

  // A target change at a held timestamp still applies instantaneously without stepping timers.
  asset.state.expression = "cry";
  h.sample(asset, 0.6, 0);
  const changed = h.values();
  assert.equal(changed.sad, 1, "held-timestamp target change applies instantly");
  assert.equal(changed.happy, 0);
  h.sample(asset, 0.6, 0);
  assert.deepEqual(h.values(), changed, "repeated held target change stays stable");
  assert.deepEqual(h.poses(), advancedPose, "held target change does not advance breakout");
  assert.deepEqual(h.eyes(), advancedEyes, "held target change does not advance eyes");
});

test("replay is isolated from live facial/eye/breakout state across acquisition and unwind, including errors", () => {
  const h = loadPreview();
  const liveAsset = h.asset({ expression: "happy", amounts: { happy: 0.5 }, breakout: { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 1 } });
  for (let i = 1; i <= 12; i++) h.sample(liveAsset, i * 0.05, 0.05);
  // Seed a preexisting manager-only value after live playback has run so the
  // isolation snapshot captures it alongside the live controller outputs.
  h.exprValues.set("relaxed", 0.17);
  h.vrm.expressionManager.setValue("relaxed", 0.17);
  const liveValues = h.values();
  const livePose = h.poses();
  const liveEyes = h.eyes();
  const liveSmile = h.eyeSmileMorph[0];
  assert.ok(liveValues.happy > 0 && liveValues.happy < 1, "live expression weights are partially converged");
  assert.ok(liveSmile > 0.05, "live eye-smile morph is active before replay");
  assert.ok(poseDelta(livePose, { ...Object.fromEntries(BONES.map(n => [n, [0, 0, 0, 1]])) }) > 0.001);

  const replayAsset = h.asset({ expression: "cry", breakout: { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 1 } });
  h.preview.setReplayIsolation(true);
  h.sample(replayAsset, 0, 0);
  assert.equal(h.values().sad, 1, "replay starts from a clean t=0 target baseline");
  assert.equal(h.values().happy, 0, "replay does not inherit live happy weights");
  assert.equal(h.exprValues.get("relaxed"), 0, "replay controller owns its own baseline");
  replayAsset.state.expression = "happy";
  h.sample(replayAsset, 0.05, 0.05);
  const steppedValues = h.values();
  assert.ok(steppedValues.happy > 0 && steppedValues.happy < 1, "positive replay step advances replay weights");
  assert.ok(steppedValues.sad > 0 && steppedValues.sad < 1, "positive replay step interpolates away the t=0 target");
  h.sample(replayAsset, 0.05, 0);
  const replayValues = h.values();
  const replayPose = h.poses();
  assert.deepEqual(replayValues, steppedValues, "held nonzero replay timestamp keeps exact facial values");
  assert.ok(poseDelta(replayPose, livePose) > 0.001, "replay pose diverges from live pose");

  h.preview.setReplayIsolation(false);
  const restored = h.values();
  for (const name of EXPR_NAMES) {
    near(restored[name], liveValues[name], 1e-9, "restored " + name);
  }
  assert.equal(h.exprValues.get("relaxed"), 0.17, "preexisting expression manager value restored");
  near(h.eyeSmileMorph[0], liveSmile, 1e-9, "shared eye-smile morph preserved on unwind");

  // Live resumes from its preserved controllers/timers, matching an uninterrupted control run.
  const control = loadPreview();
  const controlLive = control.asset({ expression: "happy", amounts: { happy: 0.5 }, breakout: { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 1 } });
  for (let i = 1; i <= 13; i++) control.sample(controlLive, i * 0.05, 0.05);
  h.sample(liveAsset, 0.65, 0.05);
  near(h.values().happy, control.values().happy, 1e-9, "resumed live expression weight");
  near(h.values().sad, control.values().sad, 1e-9, "resumed live sad weight");
  for (const name of BONES) {
    for (let i = 0; i < 4; i++) near(h.poses()[name][i], control.poses()[name][i], 1e-9, "resumed live pose " + name);
  }
  near(h.eyes().x, control.eyes().x, 1e-9, "resumed live saccade x");
  near(h.eyes().y, control.eyes().y, 1e-9, "resumed live saccade y");
  assert.ok(Math.abs(h.eyes().x - liveEyes.x) > 1e-9 || Math.abs(h.eyes().y - liveEyes.y) > 1e-9,
    "live eye timers continued rather than being reset by replay");

  // Error/unwind path: entering and leaving isolation restores live state too.
  h.preview.setReplayIsolation(true);
  const errorAsset = h.asset({ expression: "cry", breakout: { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 1 } });
  h.sample(errorAsset, 0, 0);
  assert.equal(h.values().sad, 1);
  h.preview.setReplayIsolation(false);
  assert.equal(h.values().sad, 0, "unwind clears replay expression state");
  near(h.values().happy, control.values().happy, 1e-9, "unwind error restores live weights");
});

test("repeated replays after different live histories produce identical facial and breakout output", () => {
  const run = liveSteps => {
    const h = loadPreview();
    const liveAsset = h.asset({ expression: "happy", breakout: { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 3 } });
    for (let i = 1; i <= liveSteps; i++) h.sample(liveAsset, i * 0.05, 0.05);
    const replayAsset = h.asset({ expression: "cry", breakout: { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 1 } });
    h.preview.setReplayIsolation(true);
    h.sample(replayAsset, 0, 0);
    const zero = { values: h.values(), pose: h.poses(), eyes: h.eyes() };
    h.sample(replayAsset, 0, 0);
    const duplicate = { values: h.values(), pose: h.poses(), eyes: h.eyes() };
    for (let i = 1; i <= 6; i++) h.sample(replayAsset, i * 0.05, 0.05);
    const advanced = { values: h.values(), pose: h.poses(), eyes: h.eyes() };
    h.preview.setReplayIsolation(false);
    return { zero, duplicate, advanced, liveRestored: h.values() };
  };
  const a = run(3);
  const b = run(11);
  assert.deepEqual(a.zero, a.duplicate);
  assert.deepEqual(a.zero, b.zero, "t=0 replay output independent of live history");
  assert.deepEqual(a.advanced, b.advanced, "positive replay facial/breakout/eye output independent of live history");
  assert.notDeepEqual(a.liveRestored, b.liveRestored, "each run restores its own distinct live state");
});

test("live/solo behavior is unchanged without replay isolation", () => {
  const h = loadPreview();
  const liveAsset = h.asset({ expression: "happy" });
  h.sample(liveAsset, 0, 0);
  assert.ok(h.values().happy > 0 && h.values().happy < 1, "live zero-dt keeps its existing lerp behavior");
  near(h.values().happy, 1 * Math.min(1, Math.max(0, 0.016) * 11), 1e-9, "live zero-dt rate");
  assert.equal(h.eyeCalls().nonPositive, 1, "live zero-dt still steps eyeActuator with dt=0 as before");
  h.sample(liveAsset, 0.05, 0.05);
  assert.ok(h.values().happy > 0.5, "live positive playback continues");
  assert.equal(typeof h.preview.setReplayIsolation, "function", "preview exposes the replay isolation seam");
});


function loadStageHarness() {
  const previews = [];
  let previewCount = 0;
  const makePreview = () => {
    const entry = { id: ++previewCount, events: [] };
    previews.push(entry);
    return {
      sample(asset, _total, dt) {
        entry.events.push("sample:" + asset.id + ":" + dt);
        if (asset.throwOnSample) throw new Error("sample failed");
      },
      setReplayIsolation(on) { entry.events.push("isolate:" + !!on); },
      dispose() { entry.events.push("dispose"); },
      getPropObjects: () => [],
      anchorInto: () => false
    };
  };
  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
    toArray() { return [this.x, this.y, this.z]; }
    fromArray(a) { this.x = a[0]; this.y = a[1]; this.z = a[2]; return this; }
    copy(v) { return this.set(v.x, v.y, v.z); }
  }
  const makeQuaternion = () => ({
    x: 0, y: 0, z: 0, w: 1,
    set(x, y, z, w) { this.x = x; this.y = y; this.z = z; this.w = w; return this; },
    toArray() { return [this.x, this.y, this.z, this.w]; },
    fromArray(a) { return this.set(a[0], a[1], a[2], a[3]); }
  });
  class Object3D {
    constructor(name = "") {
      this.name = name;
      this.position = new Vector3();
      this.rotation = { x: 0, y: 0, z: 0, set(x, y, z) { this.x = x; this.y = y; this.z = z; } };
      this.quaternion = makeQuaternion();
      this.scale = new Vector3(1, 1, 1);
      this.children = [];
      this.visible = true;
      this.userData = {};
    }
    add(...items) { this.children.push(...items); }
    remove() {}
    traverse(fn) { fn(this); for (const c of this.children) c.traverse?.(fn); }
    updateMatrixWorld() {}
    dispatchEvent() {}
    getWorldPosition(t) { return t.copy(this.position); }
  }
  const THREE = {
    Scene: class extends Object3D {},
    Group: class extends Object3D {},
    GridHelper: class extends Object3D { constructor() { super(); this.material = {}; this.geometry = {}; } },
    PerspectiveCamera: class extends Object3D { constructor() { super(); this.fov = 26; this.aspect = 1; } updateProjectionMatrix() {} },
    WebGLRenderer: class {
      constructor() { this.shadowMap = {}; }
      setClearColor() {} setPixelRatio() {} setSize() {} render() {} dispose() {}
    },
    Object3D, Vector3, SRGBColorSpace: 0, NoToneMapping: 0,
    AnimationMixer: class { update() {} stopAllAction() {} uncacheRoot() {} }
  };
  const boneNode = {
    rotation: { x: 0, y: 0, z: 0, set(x, y, z) { this.x = x; this.y = y; this.z = z; } },
    quaternion: makeQuaternion(),
    position: new Vector3(),
    getWorldPosition(t) { return t.copy(this.position); }
  };
  const vrmScene = new Object3D("vrm");
  const vrm = {
    meta: { metaVersion: "1" }, scene: vrmScene,
    humanoid: { getNormalizedBoneNode: () => boneNode },
    expressionManager: { expressions: [{ expressionName: "happy" }], setValue() {}, getValue: () => 0 },
    lookAt: {}, update() {}
  };
  const runtime = {
    THREE,
    OrbitControls: class { constructor() { this.target = new Vector3(); } addEventListener() {} dispose() {} },
    TransformControls: class {},
    GLTFLoader: class {
      register() {}
      async parseAsync() { return { scene: vrmScene, userData: { vrm } }; }
    },
    VRMLoaderPlugin: class {}, VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} }
  };
  const gizmo = {
    authorMethods: () => ({}), init() {}, dispose() {}, isDragging: () => false,
    syncGizmoAttachment() {}, syncGizmoPositions() {}, getGroup: () => null, getTcRoot: () => null,
    getDebugState: () => ({})
  };
  const cameras = {
    resize() {}, setEnabled: () => false, enabled: () => false, orbit: () => ({}),
    reset() {}, busy: () => false, tick() {}, render() {}, drawOverlay() {},
    pivot() {}, view() {}, state: () => ({}), debug: () => null,
    getCaptureCameras: () => [], perspective: () => ({ camera: {}, orbit: {} })
  };
  const spawns = {
    active: () => false, frame() {}, setSuspended() {}, clear() {}, reset() {},
    spawn() {}, fromMixer() {}, pop: () => null, dispose() {},
    ready: async () => ({ ready: [], pending: [], failed: [] }),
    debugState: () => ({})
  };
  const C = {
    rigStudioStageGizmos: { createController: () => gizmo },
    rigStudioQuad: { createController: () => cameras },
    vrmSpawn: { create: () => spawns },
    vrmRuntimeLoader: async () => runtime,
    vrmStudio: {
      typingFramingTargets: () => ({}),
      normalizeAvatar: () => ({ headY: 1.4, chestY: 1.2, waistY: 0.9, topY: 1.7, centerX: 0, headZ: 0, bustSpan: 0.27 }),
      solveBustFraming: () => ({ targetY: 1.35, frameHeight: 0.9, headroomRatio: 0.12, dist: 1.8, fov: 26, limitedBy: "height", keyboardCrop: false, silhouetteTopY: 1.7 })
    },
    rigStudioPreview: {
      createExpressions: () => () => {},
      neutralTargets: () => ({}),
      createClip: () => makePreview()
    }
  };
  const rafQueue = [];
  let rafId = 1;
  const context = vm.createContext({
    window: { WsCompanion: C, devicePixelRatio: 1 },
    document: { hidden: false, addEventListener() {}, removeEventListener() {} },
    performance: { now: () => 1000 },
    requestAnimationFrame: fn => { const id = rafId++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame: id => { const i = rafQueue.findIndex(r => r.id === id); if (i >= 0) rafQueue.splice(i, 1); },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1]).buffer }),
    URLSearchParams, console
  });
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-rig-studio-stage.js"), context);
  const canvas = { addEventListener() {}, removeEventListener() {}, getBoundingClientRect: () => ({ left: 0, top: 0, width: 640, height: 480 }) };
  const viewport = { addEventListener() {}, removeEventListener() {}, getBoundingClientRect: () => ({ width: 640, height: 480 }) };
  const stage = C.rigStudioStage.createStage({ canvas, overlaySvg: {}, viewportEl: viewport });
  return { stage, previews, count: () => previewCount };
}

test("stage replay guard isolates an existing or replay-created preview once and unwinds on error", async () => {
  const h = loadStageHarness();
  await h.stage.loadVrm("model.vrm", {}, { props: {} });
  const live = { id: "live" };
  h.stage.applyClipV2(live, 0, 0);
  assert.equal(h.previews.length, 1, "live preview created once");
  assert.deepEqual(h.previews[0].events, ["sample:live:0"], "unguarded live sampling does not activate isolation");

  h.stage.setLiveRenderGuarded(true);
  assert.equal(h.previews[0].events.at(-1), "isolate:true", "guard isolates the existing preview");
  const replay = { id: "replay" };
  h.stage.applyClipV2(replay, 0, 0);
  h.stage.applyClipV2(replay, 0, 0);
  assert.equal(h.previews.length, 1, "replay reuses the shared preview instead of creating duplicate rigs");
  assert.equal(h.previews[0].events.filter(e => e.startsWith("isolate:")).at(-1), "isolate:true");
  h.stage.setLiveRenderGuarded(false);
  assert.equal(h.previews[0].events.at(-1), "isolate:false", "unwind restores live isolation state");
  h.stage.applyClipV2(live, 0, 0);
  assert.equal(h.previews.length, 1, "live resumes on the same preview instance");

  const h2 = loadStageHarness();
  await h2.stage.loadVrm("model.vrm", {}, { props: {} });
  h2.stage.setLiveRenderGuarded(true);
  h2.stage.applyClipV2({ id: "replay-first" }, 0, 0);
  assert.equal(h2.previews.length, 1, "preview first created during replay is singular");
  assert.deepEqual(h2.previews[0].events, ["isolate:true", "sample:replay-first:0"],
    "replay-created preview is isolated before its first sample");
  assert.throws(() => h2.stage.applyClipV2({ id: "boom", throwOnSample: true }, 0, 0), /sample failed/);
  assert.equal(h2.previews[0].events.at(-1), "sample:boom:0", "sample error propagates without duplicate previews");
  h2.stage.setLiveRenderGuarded(false);
  assert.equal(h2.previews[0].events.at(-1), "isolate:false", "error unwind restores isolation through the guard");
  assert.equal(h2.previews.length, 1);
});
