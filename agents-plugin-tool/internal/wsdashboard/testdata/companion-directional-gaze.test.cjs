// Live host gaze contracts: real THREE, the shipped clip engine and pack clips.
// Only DOM, WebGL and asset transport are fixtures; all poses use view.render().
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

const ASSETS = path.join(__dirname, "..", "assets");
const ENGINE = path.join(ASSETS, "generated/companion-clip-v2.mjs");
const ready = { skip: !fs.existsSync(ENGINE) && process.env.WS_REQUIRE_FRONTEND_BUILD !== "1" };
const DEG = Math.PI / 180;
const DT = 1 / 60;
const STACK = ["builtins", "packs", "focus", "compositor", "scenarios", "menu",
  "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers",
  "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats",
  "vrm-pose", "vrm-ik", "vrm-clip", "clip-v2", "vrm-clip-solvers", "vrm-clip-rig",
  "vrm-phone-tap", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds",
  "vrm-viewport", "vrm-textures", "vrm-actuators", "vrm-avatar", "vrm-spring", "vrm"];
const near = (actual, expected, tolerance, label) =>
  assert.ok(Math.abs(actual - expected) <= tolerance, label + ": " + actual + " vs " + expected);
const clamp = (value, lo, hi) => Math.max(lo, Math.min(hi, value));

function ctx2d() {
  const p = new Proxy({}, {
    get: (t, k) => (k in t ? t[k] : k === "getImageData" ? () => ({ data: [] }) : k === "measureText" ? () => ({ width: 10 }) : () => p),
    set: (t, k, v) => { t[k] = v; return true; }
  });
  return p;
}

function fakeEl(tag, doc) {
  const el = {
    tagName: tag.toUpperCase(), className: "", id: "", title: "", textContent: "", hidden: false, width: 0, height: 0,
    offsetWidth: 120, offsetHeight: 24, children: [], dataset: {}, attrs: {}, listeners: {}, ownerDocument: doc,
    classList: { add() {}, remove() {}, contains: () => false },
    setAttribute(k, v) { this.attrs[k] = String(v); }, getAttribute(k) { return this.attrs[k] ?? null; },
    removeAttribute(k) { delete this.attrs[k]; }, hasAttribute(k) { return Object.hasOwn(this.attrs, k); },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }, removeEventListener() {},
    dispatchEvent() {}, append(...items) { this.children.push(...items); }, prepend(...items) { this.children.unshift(...items); },
    insertBefore(item) { this.children.push(item); }, replaceChildren(...items) { this.children = [...items]; },
    remove() { this.removed = true; }, setPointerCapture() {}, querySelector: () => null, querySelectorAll: () => [],
    getContext: kind => kind === "2d" ? ctx2d() : null,
    getBoundingClientRect() { return { left: 0, top: 0, right: this.offsetWidth, bottom: this.offsetHeight, width: this.offsetWidth, height: this.offsetHeight }; },
    focus() {}
  };
  el.style = {
    setProperty(k, v) { this[k] = String(v); }, getPropertyValue(k) { return this[k] || ""; },
    removeProperty(k) { delete this[k]; }
  };
  return el;
}

// Bust skeleton (VRM 1.0 layout, or VRM 0.x rotated by PI with local X/Z negated
// so world positions match VRM 1.0 exactly), with full finger chains.
function makeBustVrm(THREE, metaVersion) {
  const root = new THREE.Group();
  const is0 = metaVersion === "0";
  if (is0) root.rotation.y = Math.PI;
  const xs = is0 ? -1 : 1, zs = is0 ? -1 : 1, bones = new Map();
  const addBone = (name, parent, x, y, z) => {
    const n = new THREE.Object3D();
    n.name = name;
    n.position.set(x * xs, y, z * zs);
    parent.add(n);
    bones.set(name, n);
    return n;
  };
  const hips = addBone("hips", root, 0, 0.90, 0);
  const spine = addBone("spine", hips, 0, 0.10, 0);
  const chest = addBone("chest", spine, 0, 0.15, 0);
  const upperChest = addBone("upperChest", chest, 0, 0.10, 0);
  const neck = addBone("neck", upperChest, 0, 0.10, 0);
  addBone("head", neck, 0, 0.08, 0);
  for (const side of ["left", "right"]) {
    const s = side === "left" ? 1 : -1;
    const sh = addBone(side + "Shoulder", upperChest, s * 0.06, 0.04, 0);
    const u = addBone(side + "UpperArm", sh, s * 0.10, 0, 0);
    const l = addBone(side + "LowerArm", u, s * 0.22, 0, 0);
    const hand = addBone(side + "Hand", l, s * 0.20, 0, 0);
    const chain = (digit, segs, base, step) => {
      let parent = hand;
      segs.forEach((seg, i) => { const p = i === 0 ? base : step; parent = addBone(side + digit + seg, parent, s * p[0], p[1], p[2]); });
    };
    chain("Thumb", ["Metacarpal", "Proximal", "Distal"], [0.02, -0.005, 0.025], [0.025, 0, 0.012]);
    chain("Index", ["Proximal", "Intermediate", "Distal"], [0.08, 0, 0.022], [0.032, 0, 0]);
    chain("Middle", ["Proximal", "Intermediate", "Distal"], [0.085, 0, 0.004], [0.034, 0, 0]);
    chain("Ring", ["Proximal", "Intermediate", "Distal"], [0.08, 0, -0.014], [0.031, 0, 0]);
    chain("Little", ["Proximal", "Intermediate", "Distal"], [0.072, 0, -0.03], [0.025, 0, 0]);
  }
  chest.add(new THREE.Mesh(new THREE.BoxGeometry(0.28, 0.34, 0.18), new THREE.MeshBasicMaterial()));
  root.updateMatrixWorld(true);
  const vals = new Map();
  const presets = is0 ? { neutral: {}, blink: {}, joy: {} } : { neutral: {}, blink: {}, happy: {} };
  return {
    meta: { metaVersion }, scene: root, bones,
    humanoid: { getNormalizedBoneNode: name => bones.get(name) || null, update() { root.updateMatrixWorld(true); } },
    expressionManager: {
      presetExpressionMap: presets, customExpressionMap: {},
      expressions: Object.keys(presets).map(expressionName => ({ expressionName })),
      setValue: (k, v) => vals.set(k, v), getValue: k => vals.get(k) ?? 0, update() {}
    },
    lookAt: { target: null, autoUpdate: true, update() {} },
    update() { root.updateMatrixWorld(true); }
  };
}


async function mountRig() {
  const { THREE } = await import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href);
  const engine = await import(pathToFileURL(ENGINE).href);
  const model = makeBustVrm(THREE, "1");
  const warnings = [], convergence = [], fetched = [];
  let state, now = 0;
  class Renderer {
    constructor() { this.shadowMap = {}; this.info = { render: { calls: 1, triangles: 12 } }; }
    setClearColor() {} setPixelRatio() {} setSize() {} render() {}
    dispose() {} forceContextLoss() {}
  }
  const doc = {
    documentElement: { dataset: {}, getAttribute: () => null },
    createElement: tag => fakeEl(tag, doc), querySelector: () => null, addEventListener() {}
  };
  const context = vm.createContext({
    window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1, addEventListener() {} },
    document: doc, URLSearchParams, AbortController, setTimeout, clearTimeout,
    performance: { now: () => now }, console: { ...console, warn: (...args) => warnings.push(args.join(" ")) },
    fetch: async url => {
      fetched.push(url);
      if (/\.vrm(?:\?|$)/.test(url)) return { ok: true, status: 200, arrayBuffer: async () => new ArrayBuffer(4) };
      const std = url.match(/\/clips-v2\/std\/([\w/-]+)\.clip2\.json/);
      const pack = url.match(/\/packs\/[^/]+\/clips-v2\/([\w-]+)\.clip2\.json/);
      const file = std ? path.join(ASSETS, "companion/clip-std", std[1] + ".clip2.json")
        : pack ? path.join(ASSETS, "companion/default-pack/clips-v2", pack[1] + ".clip2.json") : "";
      return file && fs.existsSync(file)
        ? { ok: true, status: 200, text: async () => fs.readFileSync(file, "utf8") }
        : { ok: false, status: 404, text: async () => "" };
    }
  });
  for (const name of STACK) {
    const file = "dashboard-companion-" + name + ".js";
    vm.runInContext(fs.readFileSync(path.join(ASSETS, file), "utf8"), context, { filename: file });
  }
  const C = context.window.WsCompanion;
  C.loadClipEngine = async () => engine;
  C.vrmRuntimeLoader = async () => ({
    THREE: { ...THREE, WebGLRenderer: Renderer },
    GLTFLoader: class { register() {} async parseAsync() { return { scene: model.scene, userData: { vrm: model } }; } },
    VRMLoaderPlugin: class {}, VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip() {}
  });
  // Observe existing host dependencies and the final convergence actuator input.
  // These wrappers preserve the production implementation and add no debug API.
  const createAvatar = C.vrmAvatar.create;
  C.vrmAvatar.create = deps => {
    state = deps.state;
    return createAvatar(deps);
  };
  const createPhoneGaze = C.vrmPhoneTap.createPhoneGaze;
  C.vrmPhoneTap.createPhoneGaze = (...args) => {
    const gaze = createPhoneGaze(...args), converge = gaze.convergeEyes;
    gaze.convergeEyes = (...input) => {
      convergence.push(input[2]);
      return converge(...input);
    };
    return gaze;
  };
  const pack = {
    id: "gaze-contract", rev: "r1", renderer: "vrm", modelFile: "avatar.vrm",
    expressionMap: {}, animations: {},
    manifest: JSON.parse(fs.readFileSync(path.join(ASSETS, "companion/default-pack/catalog.json"), "utf8"))
  };
  const rig = C.makeVrmRig(pack);
  await rig.mount(fakeEl("div", doc), { width: 300, height: 245, dpr: 1 });
  const view = rig.view("stand", null, "idle", []);
  const frame = (cursor = { x: 0, y: 0 }) => {
    now += DT * 1000;
    convergence.length = 0;
    view.render(now / 1000, cursor, null, {});
    assert.equal(warnings.length, 0, "no load/render fallback: " + warnings.join("\n"));
  };
  const step = (frames = 60, cursor) => { for (let i = 0; i < frames; i++) frame(cursor); };
  const set = (base, gaze) => rig.setMixerState({
    base: base ? { clip: base, seq: 1, loop: true } : null,
    gaze,
    reflex: { blink: "off", saccade: "off" }
  });
  const load = async base => {
    set(base);
    await state.clipRt.warm();
    // All asset responses are memory-backed promises. Drain their async closure
    // work to the next event-loop turn, without advancing animation time.
    await new Promise(resolve => setImmediate(resolve));
    frame();
    assert.ok(state.clipRt.mixerEngine(), "real layered clip engine is active");
    if (base) assert.ok(fetched.some(url => url.includes("/" + base + ".clip2.json")), "pack clip loaded: " + base);
  };
  const head = () => model.bones.get("head").getWorldPosition(new THREE.Vector3());
  const total = () => model.bones.get("neck").quaternion.clone().multiply(model.bones.get("head").quaternion);
  const eyes = () => model.lookAt.target.position.clone();
  return { THREE, C, rig, model, state, set, load, frame, step, head, total, eyes, convergence };
}

function relativeAngles(f, baseline) {
  // TOTAL neck + head: each local bone may receive only a fraction of the
  // additive direction. A head-only assertion would miss double application.
  const q = baseline.total().invert().multiply(f.total());
  const e = new f.THREE.Euler().setFromQuaternion(q, "XYZ");
  return { yaw: e.y / DEG, pitch: e.x / DEG, roll: e.z / DEG };
}

function eyeAngles(f) {
  const d = f.eyes().sub(f.head());
  // The live host's directional eye target has radius 1.6 m, with independent
  // sine components for yaw and pitch (rather than an Euler applied to a ray).
  return { yaw: Math.asin(clamp(d.x / 1.6, -1, 1)) / DEG,
    pitch: Math.asin(clamp(d.y / 1.6, -1, 1)) / DEG };
}

for (const clip of ["phone_browse", "laptop_work"]) {
  test("live " + clip + ": post-clip TOTAL head/neck, eyes, convergence and eased attack/release", ready, async t => {
    const baseline = await mountRig(), f = await mountRig();
    t.after(() => { baseline.rig.dispose(); f.rig.dispose(); });
    await Promise.all([baseline.load(clip), f.load(clip)]);
    for (let i = 0; i < 90; i++) { baseline.frame(); f.frame(); }
    assert.ok(baseline.state.clipRt.getState()?.layers?.some(layer => layer.clip === clip), "the authored pack clip is active: " + JSON.stringify(baseline.state.clipRt.getState()));
    assert.ok(baseline.total().angleTo(new f.THREE.Quaternion()) > 0.01, "authored head/neck pose is non-neutral");
    if (clip === "phone_browse") {
      assert.ok(baseline.convergence.length > 0 && baseline.convergence[0] > 0.9,
        "the real held-phone clip runs convergence before directional gaze");
    }
    for (const { x, y, weight } of [
      { x: 0.8, y: -0.6, weight: 1 },
      { x: -0.8, y: 0.6, weight: 1 },
      { x: 0.8, y: 0.6, weight: 0.5 }
    ]) {
      f.set(clip, { target: "dir", x, y, weight });
      let previous = relativeAngles(f, baseline).yaw;
      for (let i = 0; i < 30; i++) {
        baseline.frame(); f.frame();
        const angles = relativeAngles(f, baseline);
        assert.ok(Math.abs(angles.yaw - previous) < Math.abs(13 * x * weight) * 0.5,
          "attack has no single-frame half-amplitude jump: " + previous + " -> " + angles.yaw);
        previous = angles.yaw;
        if (clip === "phone_browse" && f.convergence.length) {
          const observedStrength = angles.yaw / (13 * x);
          near(f.convergence[0], baseline.convergence[0] * (1 - observedStrength), 0.035,
            "phone convergence follows (1-g) during attack");
        }
      }
      const a = relativeAngles(f, baseline);
      near(a.yaw, 13 * x * weight, 0.3, "post-clip total yaw");
      near(a.pitch, 5 * y * weight, 0.5, "post-clip total pitch");
      // Local quaternion additions on an already pitched clip couple Euler roll/yaw.
      assert.ok(a.roll * -x > 0, "post-clip total roll follows the directional sign");
      if (weight === 1) {
        const e = eyeAngles(f);
        near(e.yaw, 7 * x, 0.08, "eyes override authored look yaw");
        near(e.pitch, -4 * y, 0.08, "eyes override authored look pitch");
      }
      if (clip === "phone_browse") {
        // A skipped convergence call is equivalent to zero only at full gaze.
        const actual = f.convergence[0] ?? 0;
        near(actual, baseline.convergence[0] * (1 - weight), 1e-6, "steady phone convergence");
      }
      f.set(clip);
      previous = a.yaw;
      for (let i = 0; i < 36; i++) {
        baseline.frame(); f.frame();
        const yaw = relativeAngles(f, baseline).yaw;
        assert.ok(Math.abs(yaw - previous) < Math.abs(13 * x * weight) * 0.5,
          "release has no single-frame half-amplitude jump: " + previous + " -> " + yaw);
        previous = yaw;
        if (clip === "phone_browse") {
          const strength = yaw / (13 * x);
          near(f.convergence[0] ?? 0, baseline.convergence[0] * (1 - strength), 0.035,
            "phone convergence follows (1-g) during release");
        }
      }
      near(previous, 0, 0.02, "release restores authored clip pose");
      if (clip === "phone_browse") near(f.convergence[0], baseline.convergence[0], 1e-6, "release restores phone convergence");
    }
    f.set(clip, { target: "dir", x: 0.8, y: -0.6, weight: 0 });
    for (let i = 0; i < 30; i++) { baseline.frame(); f.frame(); }
    near(relativeAngles(f, baseline).yaw, 0, 1e-6, "zero weight preserves authored head pose");
    assert.ok(f.eyes().distanceTo(baseline.eyes()) < 1e-6, "zero weight preserves authored eye target");
    if (clip === "phone_browse") near(f.convergence[0], baseline.convergence[0], 1e-6, "zero weight preserves convergence");

    f.set(clip, { target: "dir", x: 0.8, y: -0.6 });
    for (let i = 0; i < 30; i++) { baseline.frame(); f.frame(); }
    near(relativeAngles(f, baseline).yaw, 13 * 0.8, 0.3, "omitted weight defaults to full strength");
    f.set(clip, { target: "dir", x: -0.8, y: 0.6 });
    let previous = relativeAngles(f, baseline).yaw;
    for (let i = 0; i < 30; i++) {
      baseline.frame(); f.frame();
      const yaw = relativeAngles(f, baseline).yaw;
      assert.ok(Math.abs(yaw - previous) < (13 * 0.8 * 2) * 0.5,
        "full-strength retarget has no single-frame snap: " + previous + " -> " + yaw);
      previous = yaw;
    }
    near(previous, -13 * 0.8, 0.3, "active direction retarget settles on the opposite side");
    near(eyeAngles(f).yaw, -7 * 0.8, 0.08, "eyes follow the retarget");
    near(eyeAngles(f).pitch, -4 * 0.6, 0.08, "eyes follow the retarget pitch");
  });
}

function assertWorldTarget(f, point, label) {
  assert.ok(f.eyes().toArray().every(Number.isFinite), label + ": finite eyes");
  assert.ok(f.eyes().distanceTo(point) < 1e-6, label + ": eyes equal resolved world point");
}

function assertHeadWorldAngles(f, neutral, point, label) {
  const d = point.clone().sub(f.head());
  const yaw = clamp(Math.atan2(d.x, d.z) / DEG, -12, 12);
  const pitch = clamp(-Math.atan2(d.y, Math.hypot(d.x, d.z)) / DEG, -8, 8);
  const actual = relativeAngles(f, neutral);
  assert.ok(Object.values(actual).every(Number.isFinite), label + ": finite total head pose");
  near(actual.yaw, yaw, 0.3, label + ": yaw_right maps through passive 12-degree gain");
  near(actual.pitch, pitch, 0.3, label + ": pitch_up maps to negative passive pitch via 8-degree gain");
}

test("live camera: actual offset world position, both yaw/pitch signs and passive head gains", ready, async t => {
  const f = await mountRig(), neutral = await mountRig();
  t.after(() => { f.rig.dispose(); neutral.rig.dispose(); });
  await Promise.all([f.load(null), neutral.load(null)]);
  f.set(null, "camera");
  for (const [dx, dy, dz] of [[0.15, 0.10, 2], [-0.15, -0.10, 2], [0.8, -0.8, 1], [-0.8, 0.8, 1]]) {
    const at = f.head().add(new f.THREE.Vector3(dx, dy, dz));
    // Place camera under an offset ancestor too: camera.position is local.
    const parent = new f.THREE.Group();
    parent.position.set(0.07, -0.03, 0.11);
    f.state.scene.add(parent);
    parent.add(f.state.camera);
    f.state.camera.position.copy(parent.worldToLocal(at.clone()));
    f.state.camera.updateWorldMatrix(true, false);
    for (let i = 0; i < 240; i++) {
      neutral.frame(); f.frame({ x: -Math.sign(dx), y: Math.sign(dy) });
    }
    const target = f.state.camera.getWorldPosition(new f.THREE.Vector3());
    assertWorldTarget(f, target, "offset camera");
    assertHeadWorldAngles(f, neutral, target, "offset camera");
    f.state.scene.attach(f.state.camera);
    parent.removeFromParent();
  }
});

test("live props: screen -> grip -> rest, ancestor refresh, hidden/missing passive fallback", ready, async t => {
  const f = await mountRig(), passive = await mountRig();
  t.after(() => { f.rig.dispose(); passive.rig.dispose(); });
  await Promise.all([f.load(null), passive.load(null)]);
  const { THREE, state } = f;
  const cursor = { x: -0.45, y: 0.35 };
  const h = f.head();
  const propParent = new THREE.Group(), prop = new THREE.Group();
  propParent.position.copy(h).add(new THREE.Vector3(0.14, 0.09, 1.9));
  propParent.rotation.y = 0.2;
  state.scene.add(propParent); propParent.add(prop);
  const screen = new THREE.Object3D(), grip = new THREE.Object3D();
  screen.position.set(0.04, 0.06, 0.02); grip.position.set(-0.07, -0.04, 0.08);
  prop.add(screen, grip);
  const rest = h.clone().add(new THREE.Vector3(-0.16, -0.11, 1.8));
  const calls = [];
  let available = "screen", exists = true;
  const getObject = state.props.getPropObject.bind(state.props);
  const getAnchor = state.props.getPropAnchorWorld.bind(state.props);
  const getRest = state.props.getPropRestWorld.bind(state.props);
  // A fixture prop provides the same world-anchor dependency as a pack prop.
  // Existing laptop/phone calls still use the real production prop host.
  state.props.getPropObject = id => id === "gaze_fixture" ? (exists ? prop : null) : getObject(id);
  state.props.getPropAnchorWorld = (T, id, anchor, out) => {
    if (id !== "gaze_fixture") return getAnchor(T, id, anchor, out);
    calls.push(anchor);
    if ((anchor === "screen" && available === "screen") ||
        (anchor === "grip" && available !== "rest")) {
      return (anchor === "screen" ? screen : grip).getWorldPosition(out || new THREE.Vector3());
    }
    return null;
  };
  state.props.getPropRestWorld = (id, outPos, outQuat) => {
    if (id !== "gaze_fixture") return getRest(id, outPos, outQuat);
    calls.push("rest");
    if (outPos) outPos.copy(rest);
    if (outQuat) outQuat.identity();
    return { pos: rest.toArray(), quat: [0, 0, 0, 1] };
  };
  f.set(null, "prop:gaze_fixture");
  for (const stage of ["screen", "grip", "rest"]) {
    available = stage; calls.length = 0;
    // No updateMatrixWorld here: the anchor lookup must refresh ancestors.
    propParent.position.x += 0.025;
    for (let i = 0; i < 240; i++) { passive.frame(); f.frame(cursor); }
    const target = stage === "rest" ? rest : (stage === "screen" ? screen : grip).getWorldPosition(new THREE.Vector3());
    assertWorldTarget(f, target, stage);
    assertHeadWorldAngles(f, passive, target, stage);
    assert.ok(calls.includes("screen"), stage + ": screen is attempted first");
    if (stage !== "screen") assert.ok(calls.includes("grip"), stage + ": grip is tried after screen");
    if (stage === "rest") assert.ok(calls.includes("rest"), "rest follows both absent anchors");
    const first = calls.slice(0, stage === "screen" ? 1 : stage === "grip" ? 2 : 3);
    assert.deepEqual(first, stage === "screen" ? ["screen"] : stage === "grip" ? ["screen", "grip"] : ["screen", "grip", "rest"]);
  }
  for (const unavailable of ["hidden-prop", "hidden-parent", "missing"]) {
    prop.visible = unavailable !== "hidden-prop";
    propParent.visible = unavailable !== "hidden-parent";
    exists = unavailable !== "missing";
    calls.length = 0;
    for (let i = 0; i < 240; i++) { passive.frame(cursor); f.frame(cursor); }
    assert.ok(f.eyes().distanceTo(passive.eyes()) < 1e-5, unavailable + ": passive eye target");
    near(relativeAngles(f, passive).yaw, 0, 0.01, unavailable + ": passive head yaw");
    near(relativeAngles(f, passive).pitch, 0, 0.01, unavailable + ": passive head pitch");
    assert.equal(calls.length, 0, unavailable + ": hidden/missing anchor is never consulted");
  }
});

test("live real laptop anchor follows changed ancestors on the next render", ready, async t => {
  const f = await mountRig();
  t.after(() => f.rig.dispose());
  await f.load(null);
  f.set(null, "prop:laptop");
  const object = f.state.props.getPropObject("laptop");
  assert.ok(object, "real laptop prop exists");
  const ancestor = new f.THREE.Group();
  f.state.scene.add(ancestor);
  ancestor.attach(object);
  for (const x of [0.06, -0.09]) {
    ancestor.position.set(x, 0.04, 0.1);
    // render() resolves the existing prop lookup without a manual matrix flush.
    f.frame();
    const expected = f.state.props.getPropAnchorWorld(f.THREE, "laptop", "screen", new f.THREE.Vector3());
    assertWorldTarget(f, expected, "real laptop ancestor " + x);
  }
});
