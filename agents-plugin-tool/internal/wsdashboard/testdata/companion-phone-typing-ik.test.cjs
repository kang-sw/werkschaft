const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

// Phone-typing right arm: closed-loop 2-bone IK (vrmPhoneTap.createPhoneTapArm)
// over the FK pose. The index tip targets a positive clearance in front of the
// live held-phone screen; a zero-alloc world-space copy of the vrmIk 2-bone solve
// places the elbow and world quaternions are mapped back to locals, so no XYZ
// Euler singularity (the old rLowerType.y = 2.52) or VRM 0.x conjugation enters.
// The module lives outside vrm-ik.js (shared with the rig studio, 24 KiB cap).

const ASSETS = path.join(__dirname, "..", "assets");
const STACK = ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-clip", "vrm-phone-tap", "vrm-colead-state", "vrm-colead-frame", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-actuators", "vrm-avatar", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage"];
const TAP_MODS = ["vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-phone-tap"];
const DEG = Math.PI / 180;

let runtimePromise = null;
function loadThree() {
  runtimePromise ||= import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href);
  return runtimePromise.then(rt => rt.THREE);
}

function loadModules(names) {
  const win = { WsCompanion: {} };
  const ctx = vm.createContext({ window: win, performance: { now: () => 0 } });
  for (const name of names) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(fs.readFileSync(path.join(ASSETS, file), "utf8"), ctx, { filename: file });
  }
  return { C: win.WsCompanion };
}

function makeFakeElement(tag, doc) {
  return {
    tagName: tag.toUpperCase(), className: "", children: [], dataset: {}, attrs: {}, listeners: {},
    width: 0, height: 0, offsetWidth: 160, offsetHeight: 32, ownerDocument: doc,
    classList: { add() {}, remove() {}, contains() { return false; }, toggle() {} },
    style: { setProperty(k, v) { this[k] = v; }, getPropertyValue(k) { return this[k] || ""; }, removeProperty(k) { delete this[k]; } },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k] ?? null; },
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); },
    removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    removeEventListener() {}, dispatchEvent() {},
    append(...items) { this.children.push(...items); },
    prepend(...items) { this.children.unshift(...items); },
    insertBefore(item) { this.children.push(item); },
    replaceChildren(...items) { this.children = [...items]; },
    remove() { this.removed = true; },
    getContext(kind) {
      if (kind !== "2d") return null;
      return { canvas: this, clearRect() {}, drawImage() {}, setTransform() {}, save() {}, restore() {}, translate() {}, rotate() {}, beginPath() {}, closePath() {}, moveTo() {}, lineTo() {}, arc() {}, ellipse() {}, stroke() {}, fill() {}, getImageData: () => ({ data: [] }) };
    },
    getBoundingClientRect() { return { left: 0, top: 0, right: this.offsetWidth, bottom: this.offsetHeight, width: this.offsetWidth, height: this.offsetHeight }; },
    contains(other) { return other === this; },
    querySelector() { return null; }, querySelectorAll() { return []; }, focus() {}
  };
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
    humanoid: { getNormalizedBoneNode: name => bones.get(name) || null },
    expressionManager: {
      presetExpressionMap: presets, customExpressionMap: {},
      expressions: Object.keys(presets).map(expressionName => ({ expressionName })),
      setValue: (k, v) => vals.set(k, v), getValue: k => vals.get(k) ?? 0
    },
    lookAt: { target: null },
    update() { root.updateMatrixWorld(true); }
  };
}

async function mountRig(THREE, vrmObj, observeCoLeadStep) {
  let capturedScene = null;
  class StubRenderer {
    constructor() { this.shadowMap = { enabled: true }; this.info = { render: { calls: 2, triangles: 200 } }; }
    setClearColor() {} setPixelRatio() {} setSize() {}
    render(sc) { capturedScene = sc; }
    dispose() {} forceContextLoss() {}
  }
  const stubRuntime = {
    THREE: { ...THREE, WebGLRenderer: StubRenderer },
    GLTFLoader: class { register() {} async parseAsync() { return { scene: vrmObj.scene, userData: { vrm: vrmObj } }; } },
    VRMLoaderPlugin: class {}, VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: () => ({})
  };
  let now = 0;
  const doc = { createElement: tag => makeFakeElement(tag, doc), addEventListener() {} };
  const context = vm.createContext({
    window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1, addEventListener() {} },
    URLSearchParams, AbortController, setTimeout, clearTimeout, document: doc,
    console: { ...console, warn() {} },
    performance: { now: () => now },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
  });
  for (const name of STACK) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(fs.readFileSync(path.join(ASSETS, file), "utf8"), context, { filename: file });
  }
  const C = context.window.WsCompanion;
  C.vrmRuntimeLoader = async () => stubRuntime;
  if (observeCoLeadStep) {
    const create = C.createVrmCoLead;
    C.createVrmCoLead = opts => {
      const coLead = create(opts);
      const step = coLead.step;
      coLead.step = ctx => {
        const state = step(ctx);
        observeCoLeadStep(state);
        return state;
      };
      return coLead;
    };
  }
  const rig = C.makeVrmRig({ id: `vrm-${vrmObj.meta.metaVersion}`, rev: "r1", renderer: "vrm", modelFile: "avatar.vrm", manifest: {}, expressionMap: {}, animations: {} });
  await rig.mount(makeFakeElement("div", doc), { width: 300, height: 245, dpr: 1 });
  const view = rig.view("stand", "", "idle", []);
  const frame = (fps = 30) => { now += 1000 / fps; view.render(now / 1000, { x: 0, y: 0 }, null, { progress: 0.5 }); };
  const step = (seconds, fps = 30) => { for (let i = 0; i < Math.round(seconds * fps); i++) frame(fps); };
  return { C, rig, step, frame, scene: () => capturedScene };
}

const finite3 = (v, msg) => assert.ok(Number.isFinite(v.x) && Number.isFinite(v.y) && Number.isFinite(v.z), msg);

test("pose.js: no right-arm phone-typing Euler constants; FK right arm stays inside |Y| < pi/2", () => {
  const src = fs.readFileSync(path.join(ASSETS, "dashboard-companion-vrm-pose.js"), "utf8");
  assert.doesNotMatch(src, /\br(Upper|Lower|Hand)Type\b/, "stale right-arm phone-typing Euler arrays removed");
  assert.doesNotMatch(src, /\b2\.52\b/, "the rLowerType.y = 2.52 singularity constant is gone");
  const { C } = loadModules(["vrm-pose-beats", "vrm-pose"]);
  const P = C.vrmCoLeadPose;
  for (const w of [0, 0.5, 1]) {
    for (const t of [0, 0.37, 1.9]) {
      const tg = P.computeCoLeadTargets({ elapsed: t, phoneHoldWeight: 1, phoneTypingWeight: w });
      for (const b of ["rightUpperArm", "rightLowerArm", "rightHand"]) {
        assert.ok(tg[b].every(Number.isFinite), `${b} finite at w=${w}`);
        assert.ok(Math.abs(tg[b][1]) < Math.PI / 2, `${b} Y=${tg[b][1]} must stay inside the XYZ singularity band at w=${w}`);
      }
      if (w === 1) {
        // Point preset: index extended, the other fingers curled (not splayed).
        assert.ok(Math.abs(tg.rightIndexIntermediate[2]) < 0.3, `index extended (${tg.rightIndexIntermediate[2]})`);
        for (const f of ["Middle", "Ring", "Little"]) assert.ok(Math.abs(tg[`right${f}Intermediate`][2]) > 0.8, `${f} curled`);
      }
    }
  }
});

// Synthetic held phone in front of the chest; screen faces up/back toward the face.
function syntheticGrip(ps = 0.38) {
  return {
    mode: "palm", side: "left", weight: 1,
    origin: { x: 0.05, y: 1.16, z: 0.25 },
    axisX: { x: -1, y: 0, z: 0 }, axisY: { x: 0, y: 0.8, z: 0.6 }, axisZ: { x: 0, y: 0.6, z: -0.8 },
    screenDepth: 0.0145 * ps, halfW: 0.097 * ps, halfH: 0.187 * ps
  };
}

function indexTipWorld(THREE, vrm) {
  const d = vrm.bones.get("rightIndexDistal");
  return d.position.clone().multiplyScalar(0.85).applyMatrix4(d.matrixWorld);
}

test("createPhoneTapArm: finite at w = 0 / 0.5 / 1, positive clearance, no per-frame THREE allocations (VRM 0.x + 1.0)", async () => {
  const THREE = await loadThree();
  const { C } = loadModules(TAP_MODS);
  assert.equal(C.vrmIk.createPhoneTapArm, undefined, "the tap stays out of vrm-ik.js (shared rig-studio playback budget)");
  const tips = {};
  for (const ver of ["1", "0"]) {
    const counts = { n: 0 };
    class V3 extends THREE.Vector3 { constructor(...a) { super(...a); counts.n++; } }
    class Q4 extends THREE.Quaternion { constructor(...a) { super(...a); counts.n++; } }
    class M4 extends THREE.Matrix4 { constructor(...a) { super(...a); counts.n++; } }
    const T = { ...THREE, Vector3: V3, Quaternion: Q4, Matrix4: M4 };
    const angles = {};
    for (const w of [0, 0.5, 1]) {
      const vrm = makeBustVrm(THREE, ver);
      const arm = C.vrmPhoneTap.createPhoneTapArm(T);
      const grip = syntheticGrip();
      const fk = ["rightUpperArm", "rightLowerArm", "rightHand"].map(n => vrm.bones.get(n));
      let applied = false, baseline = -1;
      for (let f = 0; f < 75; f++) {
        for (const b of fk) b.quaternion.identity(); // avatar FK pass rewrites the pose each frame
        applied = arm.apply(vrm, grip, w, 1 / 30);
        if (f === 2) baseline = counts.n;
        if (f > 2) assert.equal(counts.n, baseline, `VRM ${ver} w=${w}: apply() must not allocate THREE objects per frame`);
      }
      for (const b of fk) {
        const q = b.quaternion;
        assert.ok([q.x, q.y, q.z, q.w].every(Number.isFinite) && Math.abs(q.length() - 1) < 1e-6, `VRM ${ver} w=${w}: ${b.name} quaternion finite/unit`);
        finite3(b.rotation, `VRM ${ver} w=${w}: ${b.name} Euler finite`);
      }
      for (const [k, v] of Object.entries(arm.stats)) if (typeof v === "number") assert.ok(Number.isFinite(v), `VRM ${ver} w=${w}: stats.${k} finite`);
      if (w === 0) {
        assert.equal(applied, false, "w = 0 leaves the FK pose untouched");
        for (const b of fk) assert.ok(b.quaternion.equals(new THREE.Quaternion()), `${b.name} untouched at w = 0`);
        continue;
      }
      assert.equal(applied, true);
      angles[w] = 2 * Math.acos(Math.min(1, Math.abs(fk[0].quaternion.w)));
      if (w === 1) {
        const st = arm.stats;
        assert.ok(st.weight > 0.999, `gate settled (${st.weight})`);
        assert.ok(st.clearance > 0, `VRM ${ver}: index tip in front of the screen (clearance ${st.clearance})`);
        assert.ok(st.otherClear > 0, `VRM ${ver}: knuckles/curled fingers clear of the glass (${st.otherClear})`);
        assert.ok(st.reachErr < 1e-4, `VRM ${ver}: target reachable (err ${st.reachErr})`);
        assert.ok(Math.abs(st.u) < 1 && Math.abs(st.v) < 1, `VRM ${ver}: tip over the screen plate (u ${st.u}, v ${st.v})`);
        assert.ok(st.wristBendDeg <= arm.TAP.maxBend / DEG + 0.5, `VRM ${ver}: natural wrist swing (${st.wristBendDeg} deg)`);
        // Independent check from the posed skeleton.
        vrm.scene.updateMatrixWorld(true);
        const tip = indexTipWorld(THREE, vrm);
        const n = new THREE.Vector3(grip.axisZ.x, grip.axisZ.y, grip.axisZ.z);
        const rel = tip.clone().sub(new THREE.Vector3(grip.origin.x, grip.origin.y, grip.origin.z));
        assert.ok(rel.dot(n) - grip.screenDepth > 0, `VRM ${ver}: skeleton tip clearance ${rel.dot(n) - grip.screenDepth}`);
        const sh = vrm.bones.get("rightUpperArm").getWorldPosition(new THREE.Vector3());
        const el = vrm.bones.get("rightLowerArm").getWorldPosition(new THREE.Vector3());
        const wr = vrm.bones.get("rightHand").getWorldPosition(new THREE.Vector3());
        assert.ok(el.y < sh.y, `VRM ${ver}: elbow hangs below the shoulder`);
        assert.ok(el.x < wr.x, `VRM ${ver}: elbow sits outward (character right) of the wrist`);
        // The world-space solve is the shared vrmIk 2-bone solver: same elbow for
        // the posed shoulder -> wrist with the down/out/back pole.
        const lsh = vrm.bones.get("leftUpperArm").getWorldPosition(new THREE.Vector3());
        const R = sh.clone().sub(lsh).setY(0).normalize(), F = new THREE.Vector3(0, 1, 0).cross(R);
        const pole = new THREE.Vector3(0, -1, 0).addScaledVector(R, 0.55).addScaledVector(F, -0.2);
        const ref = C.vrmIk.solveTwoBoneArmIK({ side: "right", shoulder: sh.toArray(), target: wr.toArray(), pole: pole.toArray(),
          upperLen: fk[1].position.length(), lowerLen: fk[2].position.length() });
        assert.ok(el.distanceTo(new THREE.Vector3(...ref.elbow)) < 1e-5, `VRM ${ver}: elbow matches vrmIk.solveTwoBoneArmIK (${el.distanceTo(new THREE.Vector3(...ref.elbow))})`);
        assert.ok(wr.distanceTo(new THREE.Vector3(...ref.end)) < 1e-5, `VRM ${ver}: wrist on the solved chain end`);
        tips[ver] = tip;
      }
    }
    assert.ok(angles[0.5] > 0.05 && angles[0.5] < angles[1], `VRM ${ver}: w = 0.5 blends between FK and IK (${angles[0.5]} vs ${angles[1]})`);
  }
  assert.ok(tips["1"].distanceTo(tips["0"]) < 1e-4, `VRM 0.x and 1.0 reach the same tip (${tips["1"].distanceTo(tips["0"])})`);
});

test("createPhoneTapArm: steers the tap clear of left grip fingers lying on the glass (VRM 0.x + 1.0)", async () => {
  const THREE = await loadThree();
  const { C } = loadModules(TAP_MODS);
  const tips = {};
  for (const ver of ["1", "0"]) {
    const run = (withFinger) => {
      const counts = { n: 0 };
      class V3 extends THREE.Vector3 { constructor(...a) { super(...a); counts.n++; } }
      const vrm = makeBustVrm(THREE, ver);
      const arm = C.vrmPhoneTap.createPhoneTapArm({ ...THREE, Vector3: V3 });
      const grip = syntheticGrip(), T = arm.TAP;
      const O = new THREE.Vector3(grip.origin.x, grip.origin.y, grip.origin.z);
      const ax = new THREE.Vector3(grip.axisX.x, grip.axisX.y, grip.axisX.z), ay = new THREE.Vector3(grip.axisY.x, grip.axisY.y, grip.axisY.z);
      const n = new THREE.Vector3(grip.axisZ.x, grip.axisZ.y, grip.axisZ.z);
      if (withFinger) {
        // Left index lies across the tap anchor row just above the glass (fingers run along world +X = -axisX).
        const anchor = O.clone().addScaledVector(ax, T.au * grip.halfW).addScaledVector(ay, T.av * grip.halfH - 0.006).addScaledVector(n, grip.screenDepth + 0.004);
        const hand = vrm.bones.get("leftHand");
        const want = anchor.add(new THREE.Vector3(-0.05 - 0.08, 0, -0.022));
        vrm.scene.updateMatrixWorld(true);
        hand.position.copy(hand.parent.worldToLocal(want));
        vrm.scene.updateMatrixWorld(true);
      }
      const fk = ["rightUpperArm", "rightLowerArm", "rightHand"].map(b => vrm.bones.get(b));
      let baseline = -1;
      for (let f = 0; f < 90; f++) {
        for (const b of fk) b.quaternion.identity();
        assert.equal(arm.apply(vrm, grip, 1, 1 / 30), true);
        if (f === 2) baseline = counts.n;
        if (f > 2) assert.equal(counts.n, baseline, `VRM ${ver}: left-finger guard allocates nothing per frame`);
      }
      vrm.scene.updateMatrixWorld(true);
      return { vrm, arm, tip: indexTipWorld(THREE, vrm), O, n };
    };
    const free = run(false), held = run(true);
    assert.ok(free.arm.stats.leftGap > 0 && held.arm.stats.leftGap > 0, `VRM ${ver}: left gap positive (${free.arm.stats.leftGap}, ${held.arm.stats.leftGap})`);
    assert.ok(held.arm.stats.clearance > 0 && held.arm.stats.otherClear > 0, `VRM ${ver}: still clear of the glass`);
    assert.ok(Math.abs(held.arm.stats.u) < 1 && Math.abs(held.arm.stats.v) < 1, `VRM ${ver}: still over the screen`);
    assert.ok(held.tip.distanceTo(free.tip) > 0.005, `VRM ${ver}: guard moved the tip (${held.tip.distanceTo(free.tip)})`);
    // Independent: right index tip vs the posed left index / middle finger segments.
    const seg = (a, b, p) => { const ab = b.clone().sub(a), t = Math.min(1, Math.max(0, p.clone().sub(a).dot(ab) / ab.lengthSq())); return a.clone().addScaledVector(ab, t).distanceTo(p); };
    const W = name => held.vrm.bones.get(name).getWorldPosition(new THREE.Vector3());
    const rf = held.arm.TAP.rf * held.vrm.bones.get("rightMiddleProximal").position.length();
    for (const k of ["Index", "Middle"]) {
      const pts = ["leftHand", `left${k}Proximal`, `left${k}Intermediate`, `left${k}Distal`].map(W);
      for (let i = 0; i < 3; i++) assert.ok(seg(pts[i], pts[i + 1], held.tip) > 2 * rf, `VRM ${ver}: right tip clear of the left ${k} finger (${seg(pts[i], pts[i + 1], held.tip)})`);
    }
    tips[ver] = held.tip;
  }
  assert.ok(tips["1"].distanceTo(tips["0"]) < 1e-4, `VRM 0.x / 1.0 guarded tips agree (${tips["1"].distanceTo(tips["0"])})`);
});

test("phone-typing rig: right index taps in front of the held screen, continuous desk <-> phone transitions (VRM 0.x + 1.0)", async () => {
  const THREE = await loadThree();
  const tips = {};
  for (const ver of ["1", "0"]) {
    const vrm = makeBustVrm(THREE, ver);
    const { C, rig, step, frame, scene } = await mountRig(THREE, vrm);
    const fore = vrm.bones.get("rightLowerArm"), hand = vrm.bones.get("rightHand");
    const prev = { f: new THREE.Quaternion(), h: new THREE.Quaternion() }, q = new THREE.Quaternion();
    let maxStep = 0, primed = false;
    const track = (frames) => {
      for (let i = 0; i < frames; i++) {
        frame();
        for (const [k, b] of [["f", fore], ["h", hand]]) {
          b.getWorldQuaternion(q);
          if (primed) maxStep = Math.max(maxStep, prev[k].angleTo(q));
          prev[k].copy(q);
        }
        primed = true;
      }
    };
    step(1.0);
    track(1);
    C.setCoLeadBeat("phone-typing");
    track(75);
    const st0 = rig.debugState().coLead;
    assert.equal(st0.palmGrip.mode, "palm", `VRM ${ver}: phone held in the left palm`);
    assert.ok(st0.phoneTap && st0.phoneTap.active, `VRM ${ver}: tap IK active`);
    let minClear = Infinity, minOther = Infinity;
    const phone = scene().children.find(c => c.name === "ws-colead-phone");
    assert.ok(phone, "phone group in scene");
    for (let i = 0; i < 40; i++) {
      frame();
      const tap = rig.debugState().coLead.phoneTap;
      assert.ok(tap.weight > 0.98, `VRM ${ver}: full IK weight (${tap.weight})`);
      assert.ok(Math.abs(tap.u) < 1 && Math.abs(tap.v) < 1, `VRM ${ver}: tip over the screen (u ${tap.u}, v ${tap.v})`);
      assert.ok(tap.wristBendDeg < 35, `VRM ${ver}: wrist swing ${tap.wristBendDeg}`);
      minClear = Math.min(minClear, tap.clearance);
      minOther = Math.min(minOther, tap.otherClear);
      // Independent: skeleton tip vs the rendered phone's screen plane.
      phone.updateMatrixWorld(true);
      const pq = phone.getWorldQuaternion(new THREE.Quaternion());
      const n = new THREE.Vector3(0, 0, 1).applyQuaternion(pq);
      const rel = indexTipWorld(THREE, vrm).sub(phone.getWorldPosition(new THREE.Vector3()));
      assert.ok(rel.dot(n) - 0.0145 * phone.scale.x > 0, `VRM ${ver}: skeleton tip never penetrates the glass`);
    }
    assert.ok(minClear > 0 && minOther > 0, `VRM ${ver}: clearance stays positive (tip ${minClear}, others ${minOther})`);
    tips[ver] = indexTipWorld(THREE, vrm);
    C.setCoLeadBeat("working");
    track(75);
    // Forced beats snap the weights, so the left (phone) hand itself swings ~33 deg
    // per frame at onset; a pi/2 Euler flip would show as a 90-180 deg jump.
    assert.ok(maxStep < 40 * DEG, `VRM ${ver}: right forearm/hand never flip between frames (max ${maxStep / DEG} deg)`);
    rig.dispose();
  }
  assert.ok(tips["1"].distanceTo(tips["0"]) < 2e-3, `VRM 0.x / 1.0 tips agree (${tips["1"].distanceTo(tips["0"])})`);
});

test("phone gaze tracks moving screen centers with bounded head angles, parity, and no per-frame allocations", async () => {
  const THREE = await loadThree();
  const { C } = loadModules(TAP_MODS);
  let allocations = 0;
  class Vector3 extends THREE.Vector3 { constructor(...args) { super(...args); allocations++; } }
  class Quaternion extends THREE.Quaternion { constructor(...args) { super(...args); allocations++; } }
  class Euler extends THREE.Euler { constructor(...args) { super(...args); allocations++; } }
  const aim = C.vrmPhoneTap.createPhoneGaze({ ...THREE, Vector3, Quaternion, Euler });
  const initialAllocations = allocations;
  const screen = new THREE.Object3D();
  screen.rotation.set(0.4, -0.6, 0.7);
  const read = (out, x = 0, y = 0) => screen.localToWorld(out.set(x, y, 0));
  const target = new THREE.Object3D();
  const results = {};
  class BoneApplier {
    static type = "bone";
    rangeMapHorizontalInner = { outputScale: 8 };
    rangeMapHorizontalOuter = { outputScale: 12 };
    rangeMapVerticalDown = { outputScale: 10 };
    rangeMapVerticalUp = { outputScale: 10 };
  }
  for (const version of ["0", "1"]) {
    const vrm = makeBustVrm(THREE, version);
    const sign = version === "0" ? -1 : 1;
    const head = vrm.bones.get("head"), neck = vrm.bones.get("neck");
    const rawEyeParent = new THREE.Group();
    rawEyeParent.rotation.set(0.26, 0.34, -0.24);
    head.add(rawEyeParent);
    const restRawRotation = rawEyeParent.quaternion.clone().invert();
    const rawEyes = new Map();
    vrm.humanoid.getRawBoneNode = name => rawEyes.get(name);
    vrm.lookAt.applier = new BoneApplier();
    for (const [side, x] of [["leftEye", 0.035], ["rightEye", -0.035]]) {
      const eye = new THREE.Object3D();
      eye.position.set(sign * x, 0.055, sign * 0.035);
      head.add(eye);
      vrm.bones.set(side, eye);
      const raw = new THREE.Object3D();
      raw.position.copy(eye.position).applyQuaternion(restRawRotation);
      rawEyeParent.add(raw);
      rawEyes.set(side, raw);
    }
    const origin = head.getWorldPosition(new THREE.Vector3());
    const forward = () => new THREE.Vector3(0, 0, sign).applyQuaternion(head.getWorldQuaternion(new THREE.Quaternion()));
    const combinedPose = () => new THREE.Euler(0, 0, 0, "YXZ")
      .setFromQuaternion(neck.quaternion.clone().multiply(head.quaternion));
    const eyeMid = () => vrm.bones.get("leftEye").getWorldPosition(new THREE.Vector3())
      .lerp(vrm.bones.get("rightEye").getWorldPosition(new THREE.Vector3()), 0.5);
    const reset = () => {
      neck.quaternion.identity();
      head.rotation.set(sign * 0.08, 0.16, sign * 0.04);
      target.position.set(0.18, 1.6, 1.5);
      for (const [side, raw] of rawEyes) {
        vrm.bones.get(side).quaternion.identity();
        raw.quaternion.copy(restRawRotation);
      }
    };

    reset();
    const original = [head.quaternion.clone(), neck.quaternion.clone(), target.position.clone()];
    const unusedScreen = () => assert.fail("zero-weight gaze must leave the original target and pose alone");
    assert.equal(aim.apply(vrm, unusedScreen, target, 0, 1), false);
    assert.equal(aim.apply(vrm, () => null, target, 1, 1), false);
    assert.equal(aim.apply(vrm, v => v.set(NaN, 0, 0), target, 1, 1), false);
    assert.equal(aim.apply(null, read, target, 1, 1), false);
    assert.ok(head.quaternion.equals(original[0]) && neck.quaternion.equals(original[1]) && target.position.equals(original[2]));

    results[version] = [];
    for (const x of [0.12, -0.10]) {
      reset();
      screen.position.copy(origin).add(new THREE.Vector3(x, -0.10, 0.28));
      const middle = target.position.clone().lerp(screen.position, 0.5);
      assert.equal(aim.apply(vrm, read, target, 0.5, 0), true);
      assert.ok(target.position.distanceTo(middle) < 1e-9, "the target blends with the previous gaze");
      reset();
      const roll = combinedPose().z;
      assert.equal(aim.apply(vrm, read, target, 1, 0), true);
      assert.ok(Math.abs(combinedPose().z - roll) < 1e-9, "full hold preserves the FK roll");
      assert.ok(target.position.equals(screen.position), "full weight aims at the new center in the current frame");
      const look = forward();
      const ray = screen.position.clone().sub(eyeMid());
      const headPitch = Math.asin(-look.y) / DEG;
      assert.ok(Math.sign(look.x) === Math.sign(x) && headPitch > 0 && headPitch <= 22.01,
        "the face turns toward the screen without bowing");
      const eyeShare = look.angleTo(ray) / DEG;
      assert.ok(eyeShare > 7 && eyeShare < 10.5, `VRM ${version} uses the authored eye range (${eyeShare}°)`);
      results[version].push(look);
      aim.convergeEyes(vrm, target, 1.5);
      for (const raw of rawEyes.values()) {
        const ray = new THREE.Vector3(0, 0, sign).applyQuaternion(raw.getWorldQuaternion(new THREE.Quaternion()));
        const toScreen = screen.position.clone().sub(raw.getWorldPosition(new THREE.Vector3()));
        assert.ok(ray.angleTo(toScreen) < 0.5 * DEG, "each raw eye converges on the screen");
      }
    }

    reset();
    screen.position.copy(origin).add(new THREE.Vector3(0.3, -0.55, -0.12));
    assert.equal(aim.apply(vrm, read, target, 1, 0.23), true);
    const look = forward();
    const yaw = Math.atan2(look.x, look.z) / DEG;
    assert.ok(yaw > 36 && yaw <= 42.01, "horizontal turning uses the wider range and stops at its cap");
    assert.ok(Math.asin(-look.y) <= 22.01 * DEG, "a low target cannot pull the face past the pitch cap");
    vrm.lookAt.applier.rangeMapVerticalDown.outputScale = 35;
    aim.convergeEyes(vrm, target, 1);
    const toHead = head.getWorldQuaternion(new THREE.Quaternion()).invert();
    for (const raw of rawEyes.values()) {
      const localEye = new THREE.Vector3(0, 0, sign).applyQuaternion(raw.getWorldQuaternion(new THREE.Quaternion())).applyQuaternion(toHead);
      assert.ok(Math.abs(Math.asin(-localEye.y) / DEG - 12) < 0.01,
        "the phone gaze caps look-down even when the model allows more rotation");
    }
    delete vrm.humanoid.getRawBoneNode;
    assert.doesNotThrow(() => aim.convergeEyes(vrm, target, 1));
    const local = screen.worldToLocal(target.position.clone());
    assert.ok(Math.abs(local.x) <= 0.0041 && Math.abs(local.y) <= 0.0041 && Math.abs(local.z) < 1e-9);
    assert.equal(allocations, initialAllocations, "gaze uses only its preallocated scratch objects");
  }
  for (const [i, gaze] of results["0"].entries()) assert.ok(gaze.distanceTo(results["1"][i]) < 1e-9);
});

test("disposing the avatar resets the phone gaze solver before the next VRM", async () => {
  const THREE = await loadThree();
  const { C } = loadModules([...TAP_MODS, "vrm-expr", "vrm-motion", "vrm-actuators", "vrm-avatar"]);
  const first = makeBustVrm(THREE, "1"), next = makeBustVrm(THREE, "0");
  const lookTarget = new THREE.Object3D();
  const state = {
    vrm: first, lookTarget, runtime: { THREE },
    coLead: { getPhoneScreenWorld: (out, x = 0, y = 0) => out.set(x, 1.3 + y, 0.25) }
  };
  const createPhoneGaze = C.vrmPhoneTap.createPhoneGaze;
  let instances = 0, eyePasses = 0;
  C.vrmPhoneTap.createPhoneGaze = runtime => {
    instances++;
    const solver = createPhoneGaze(runtime);
    const converge = solver.convergeEyes;
    solver.convergeEyes = (...args) => {
      eyePasses++;
      return converge(...args);
    };
    return solver;
  };
  const avatar = C.vrmAvatar.create({ state });

  assert.equal(avatar.aimAtPhone(1), true);
  avatar.convergePhoneEyes(1);
  assert.equal(instances, 1);
  assert.equal(eyePasses, 1);

  avatar.disposeVrmState();
  state.vrm = next;
  avatar.convergePhoneEyes(1);
  assert.equal(eyePasses, 1, "the disposed solver cannot run on the next VRM");
  assert.equal(avatar.aimAtPhone(1), true);
  assert.equal(instances, 2, "the next VRM starts with a fresh solver");
});

test("phone gaze reaches the rendered screen before LookAt in the same frame", async () => {
  const THREE = await loadThree();
  for (const version of ["0", "1"]) {
    const vrm = makeBustVrm(THREE, version);
    const { lookAt, humanoid } = vrm;
    humanoid.getRawBoneNode = humanoid.getNormalizedBoneNode;
    const worldTarget = new THREE.Vector3();
    let looks = 0;
    lookAt.autoUpdate = true;
    lookAt.update = () => {
      if (!lookAt.autoUpdate) return;
      worldTarget.setFromMatrixPosition(lookAt.target.matrixWorld);
      looks++;
    };
    vrm.update = () => {
      vrm.scene.updateMatrixWorld(true);
      lookAt.update();
    };
    const { C, rig, frame, step, scene } = await mountRig(THREE, vrm);
    step(0.3);
    const head = vrm.bones.get("head");
    const headPos = head.getWorldPosition(new THREE.Vector3());
    assert.ok(lookAt.target.position.distanceTo(headPos) > 1.5, "idle keeps the legacy distant look target");

    for (const beat of ["phone-pickup", "phone-typing"]) {
      C.setCoLeadBeat(beat);
      step(0.8);
      const screen = scene().getObjectByName("ws-colead-phone-screen");
      assert.ok(screen);
      const before = screen.getWorldPosition(new THREE.Vector3());
      const last = looks;
      vrm.bones.get("leftHand").position.x += version === "0" ? -0.07 : 0.07;
      frame();
      const after = screen.getWorldPosition(new THREE.Vector3());
      assert.equal(looks, last + 1, "one automatic LookAt evaluation in the frame");
      assert.ok(after.distanceTo(before) > 0.02, "the live prop moved substantially");
      assert.ok(after.distanceTo(worldTarget) < 0.01, "LookAt saw the flushed current-frame target");
      const local = screen.worldToLocal(worldTarget.clone());
      assert.ok(Math.abs(local.x) < 0.005 && Math.abs(local.y) < 0.005 && Math.abs(local.z) < 1e-7);
    }

    C.setCoLeadBeat("phone-facedown-merong");
    frame();
    assert.ok(lookAt.target.position.distanceTo(head.getWorldPosition(headPos)) > 1.5, "zero hold weight restores the original gaze");
    rig.dispose();
  }
});

test("phone LookAt publishes expressions in the same frame on rigs without eye bones", async () => {
  const THREE = await loadThree();
  class ExpressionApplier {
    static type = "expression";

    constructor() {
      this.rangeMapVerticalDown = { outputScale: 1 };
      this.results = [];
      this.pending = 0;
      this.expressions = { update: () => this.results.push(this.pending) };
    }
  }

  for (const version of ["0", "1"]) {
    const vrm = makeBustVrm(THREE, version);
    const { lookAt, humanoid } = vrm;
    humanoid.getRawBoneNode = humanoid.getNormalizedBoneNode;
    assert.equal(humanoid.getRawBoneNode("leftEye"), null);
    assert.equal(humanoid.getRawBoneNode("rightEye"), null);
    const applier = lookAt.applier = new ExpressionApplier();
    const target = new THREE.Vector3(), headPos = new THREE.Vector3();
    lookAt.autoUpdate = true;
    lookAt.update = () => {
      if (!lookAt.autoUpdate) return;
      target.setFromMatrixPosition(lookAt.target.matrixWorld);
      humanoid.getRawBoneNode("head").getWorldPosition(headPos);
      applier.pending = target.y - headPos.y;
    };
    vrm.update = () => {
      vrm.scene.updateMatrixWorld(true);
      lookAt.update();
      applier.expressions.update();
    };

    const { rig, step, frame, scene } = await mountRig(THREE, vrm);
    rig.setCoLeadBeat("phone-typing");
    step(0.8);
    const before = applier.pending;
    applier.results.length = 0;
    vrm.bones.get("leftShoulder").position.y -= 0.06;
    assert.doesNotThrow(() => frame());
    finite3(target, "expression LookAt target stays finite");
    assert.ok(target.distanceTo(scene().getObjectByName("ws-colead-phone-screen").getWorldPosition(new THREE.Vector3())) < 0.003);
    assert.ok(Number.isFinite(applier.pending) && Math.abs(before - applier.pending) > 0.01);
    assert.deepEqual(applier.results, [before, applier.pending], "the late LookAt result reaches the expression manager before render");
    rig.dispose();
  }
});

test("auto phone typing blends out of screen gaze on merong while the forced beat clears it immediately", async () => {
  const THREE = await loadThree();
  const vrm = makeBustVrm(THREE, "1");
  const { lookAt, humanoid } = vrm;
  humanoid.getRawBoneNode = humanoid.getNormalizedBoneNode;
  lookAt.autoUpdate = true;
  lookAt.update = () => {};
  let state;
  const { rig, step, frame } = await mountRig(THREE, vrm, next => { state = next; });
  try {
    assert.equal(rig.triggerGesture("phone_typing"), true);
    step(1.5, 60);
    assert.equal(state.mode, "phone-typing");
    assert.ok(state.phoneHoldW > 0.99);
    const initialGaze = lookAt.target.position.clone();
    const head = humanoid.getNormalizedBoneNode("head");
    const before = head.getWorldQuaternion(new THREE.Quaternion());

    assert.equal(rig.triggerGesture("phone_merong_facedown"), true);
    let previous = state.phoneHoldW;
    for (let i = 0; i < 18; i++) {
      frame(60);
      assert.equal(state.mode, "phone-facedown-merong");
      assert.equal(state.phonePose, "held");
      assert.ok(state.phoneHoldW < previous && previous - state.phoneHoldW < 0.17, "gaze weight decays frame by frame");
      if (i === 0) {
        assert.ok(head.getWorldQuaternion(new THREE.Quaternion()).angleTo(before) < 10 * DEG, "head eases out of phone aim");
        assert.ok(lookAt.target.position.distanceTo(initialGaze) < 0.35, "first frame only partially releases the screen");
      }
      previous = state.phoneHoldW;
    }
    assert.ok(state.phoneHoldW < 0.07, "gaze has mostly faded after 300 ms");

    rig.setCoLeadBeat("phone-typing");
    frame(60);
    assert.equal(state.phoneHoldW, 1);
    rig.setCoLeadBeat("phone-facedown-merong");
    frame(60);
    assert.equal(state.phoneHoldW, 0, "forced merong clears gaze immediately");
  } finally {
    rig.dispose();
  }
});
