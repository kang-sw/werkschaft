// Head-crown anchor for the above-head alert pill and quip bubble:
// - computeHeadCrown derives a head-local crown (x = 0) from head-weighted
//   skinned vertices, ignoring outline meshes, twin-tails, hanging hair,
//   lone ahoge spikes and body vertices, with a never-NaN fallback;
// - rig.getHeadAnchor projects the crown with the current frame's pose into
//   viewport px (docked and overlay/roam frusta agree on the pixel);
// - alert/quip placement prefers ctx.headAnchor, keeps stacking and the
//   projected-bounds fallback, snaps to device px and skips duplicate writes.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

const assets = path.join(__dirname, "..", "assets");
const read = name => fs.readFileSync(path.join(assets, name), "utf8");
const RIG_MODULES = ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "reflex", "quip", "alert", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead-state", "vrm-colead-frame", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-clip-solvers", "vrm-actuators", "vrm-avatar", "vrm"];
const loadThree = async () => (await import(pathToFileURL(path.join(assets, "companion-vrm-runtime.mjs")).href)).THREE;

function load(modules, globals = {}) {
  const context = vm.createContext({ window: {}, URLSearchParams, AbortController, setTimeout, clearTimeout, performance: { now: () => 0 }, ...globals });
  context.window = context.window || {};
  for (const name of modules) vm.runInContext(read(`dashboard-companion-${name}.js`), context);
  return context.window.WsCompanion;
}

// ctx2d is a permissive 2D context: every method returns a chainable
// stand-in (gradients, patterns) and property writes stick.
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
  // Count transform writes so dirty-checking is observable.
  let transform = "";
  el.writes = 0;
  el.style = {
    setProperty(k, v) { this[k] = String(v); }, getPropertyValue(k) { return this[k] || ""; }, removeProperty(k) { delete this[k]; },
    get transform() { return transform; }, set transform(v) { transform = v; el.writes++; }
  };
  return el;
}

// skinnedPart appends one skinned point cloud: pts are world positions,
// weights [[boneIndex, weight], ...] apply to every point.
function skinnedMesh(THREE, skeleton, name, parts) {
  const pos = [], idx = [], wts = [];
  for (const { pts, weights } of parts) {
    for (const p of pts) {
      pos.push(p[0], p[1], p[2]);
      const pad = [...weights, [0, 0], [0, 0], [0, 0]].slice(0, 4);
      for (const [i, w] of pad) { idx.push(i); wts.push(w); }
    }
  }
  const g = new THREE.BufferGeometry();
  g.setAttribute("position", new THREE.Float32BufferAttribute(pos, 3));
  g.setAttribute("skinIndex", new THREE.Uint16BufferAttribute(idx, 4));
  g.setAttribute("skinWeight", new THREE.Float32BufferAttribute(wts, 4));
  const mesh = new THREE.SkinnedMesh(g, new THREE.MeshBasicMaterial());
  mesh.name = name;
  mesh.bind(skeleton);
  return mesh;
}

function sphere(cx, cy, cz, r, n, keep = () => true) {
  const out = [];
  for (let i = 0; i < n; i++) {
    const t = Math.acos(1 - 2 * (i + 0.5) / n), ph = Math.PI * (1 + Math.sqrt(5)) * i;
    const p = [cx + r * Math.sin(t) * Math.cos(ph), cy + r * Math.cos(t), cz + r * Math.sin(t) * Math.sin(ph)];
    if (keep(p)) out.push(p);
  }
  return out;
}

// makeHeadVrm builds a bone rig (hips > neck > head > hair) whose head bone
// sits at y=1.4 m (normalized head scaled by headScale) plus skinned parts.
function makeHeadVrm(THREE, opts = {}) {
  const root = new THREE.Group();
  const hips = new THREE.Bone(); hips.name = "hips"; hips.position.set(0, 0.9, 0); root.add(hips);
  const neck = new THREE.Bone(); neck.name = "neck"; neck.position.set(0, 0.4, 0); hips.add(neck);
  const head = new THREE.Bone(); head.name = "head"; head.position.set(0, 0.1, 0); neck.add(head);
  const hair = new THREE.Bone(); hair.name = "hair"; hair.position.set(0, 0.05, 0); head.add(hair);
  const normHead = new THREE.Object3D(); normHead.position.set(0, 1.4, 0); normHead.scale.setScalar(opts.headScale || 1); root.add(normHead);
  root.updateMatrixWorld(true);
  const skeleton = new THREE.Skeleton([hips, head, hair]);
  const B = { hips: 0, head: 1, hair: 2 };
  for (const [name, parts] of opts.meshes ? opts.meshes(B) : []) root.add(skinnedMesh(THREE, skeleton, name, parts));
  root.updateMatrixWorld(true);
  return {
    scene: root, head: normHead,
    humanoid: {
      getNormalizedBoneNode: n => (n === "head" && !opts.noHead ? normHead : null),
      getRawBoneNode: n => (n === "head" ? head : null)
    }
  };
}

test("computeHeadCrown: head-weighted skull/hair top, x=0, ignoring outline, twin-tails, ahoge, hanging hair and body", async () => {
  const THREE = await loadThree();
  const C = load(RIG_MODULES);
  const vrm = makeHeadVrm(THREE, {
    meshes: B => [
      ["Face", [
        { pts: sphere(0, 1.5, 0.01, 0.09, 260), weights: [[B.head, 1]] }, // skull top y=0.19 local
        { pts: sphere(0, 1.1, 0, 0.15, 120), weights: [[B.hips, 1]] }, // body
        { pts: sphere(0, 1.9, 0, 0.03, 30), weights: [[B.head, 0.4], [B.hips, 0.6]] } // <0.5 head weight
      ]],
      ["Hair", [
        { pts: sphere(0, 1.5, 0.01, 0.1, 400, p => p[1] > 1.5), weights: [[B.hair, 1]] }, // hair top y=0.20 local
        { pts: [-0.22, 0.22].flatMap(x => sphere(x, 1.65, 0, 0.06, 60)), weights: [[B.hair, 1]] }, // twin-tails up to 0.31
        { pts: sphere(0, 1.3, -0.16, 0.05, 60), weights: [[B.hair, 0.7], [B.head, 0.3]] }, // hanging back hair
        { pts: [[0, 1.82, 0.01]], weights: [[B.hair, 1]] } // lone ahoge spike 0.42
      ]],
      ["Hair_outline", [{ pts: sphere(0, 1.9, 0, 0.05, 80), weights: [[B.head, 1]] }]]
    ]
  });
  const crown = C.vrmAvatar.computeHeadCrown(THREE, vrm, 0.27);
  assert.equal(crown.source, "mesh");
  assert.equal(crown.node, vrm.head);
  assert.equal(crown.local.x, 0, "crown is centered on the head's local x");
  assert.ok(crown.local.y >= 0.19 && crown.local.y <= 0.2005, `crown y must be the skull/hair top (got ${crown.local.y})`);
  assert.ok(Math.abs(crown.local.z - 0.01) < 0.03, `crown z follows the crown samples (got ${crown.local.z})`);
  assert.ok(crown.samples > 600 && crown.samples < 1000, `outline and <0.5 head-weighted vertices are excluded (got ${crown.samples})`);
  assert.ok(crown.scratch && crown.scratch !== crown.local);

  // A scaled normalized head expresses the crown in its own local units.
  const scaled = makeHeadVrm(THREE, { headScale: 2, meshes: B => [["Face", [{ pts: sphere(0, 1.5, 0, 0.09, 260), weights: [[B.head, 1]] }]]] });
  const sc = C.vrmAvatar.computeHeadCrown(THREE, scaled, 0.27);
  assert.equal(sc.source, "mesh");
  assert.ok(Math.abs(sc.local.y - 0.095) < 0.004, `scaled head crown must be in head-local units (got ${sc.local.y})`);
});

test("computeHeadCrown: geometric fallback without head weights is finite; no head bone yields null", async () => {
  const THREE = await loadThree();
  const C = load(RIG_MODULES);
  const bodyOnly = makeHeadVrm(THREE, { meshes: B => [["Body", [{ pts: sphere(0, 1.1, 0, 0.15, 80), weights: [[B.hips, 1]] }]]] });
  const fb = C.vrmAvatar.computeHeadCrown(THREE, bodyOnly, 0.27);
  assert.equal(fb.source, "fallback");
  assert.deepEqual([fb.local.x, +fb.local.y.toFixed(6), fb.local.z], [0, 0.216, 0]);
  assert.equal(+C.vrmAvatar.computeHeadCrown(THREE, bodyOnly, undefined).local.y.toFixed(6), 0.216);
  assert.equal(+C.vrmAvatar.computeHeadCrown(THREE, bodyOnly, 0.05).local.y.toFixed(6), 0.12);
  // Non-finite or non-positive bustSpan uses the 0.27 default, never leaking into fallbackY.
  for (const bad of [NaN, Infinity, -Infinity, -0.3, 0, "x"]) {
    assert.equal(+C.vrmAvatar.computeHeadCrown(THREE, bodyOnly, bad).local.y.toFixed(6), 0.216, `bustSpan ${String(bad)}`);
  }
  assert.equal(+C.vrmAvatar.computeHeadCrown(THREE, makeHeadVrm(THREE, { headScale: 2 }), 0.27).local.y.toFixed(6), 0.108);
  // Non-finite vertices are skipped, never poisoning the crown.
  const nan = makeHeadVrm(THREE, { meshes: B => [["Face", [{ pts: sphere(NaN, 1.5, 0, 0.09, 40), weights: [[B.head, 1]] }]]] });
  const nc = C.vrmAvatar.computeHeadCrown(THREE, nan, 0.27);
  assert.ok(Number.isFinite(nc.local.y) && Number.isFinite(nc.local.z) && nc.source === "fallback");
  assert.equal(C.vrmAvatar.computeHeadCrown(THREE, makeHeadVrm(THREE, { noHead: true }), 0.27), null);
  assert.equal(C.vrmAvatar.computeHeadCrown(THREE, null, 0.27), null);
});

function bustVrm(THREE, fullBody) {
  const root = new THREE.Group();
  const bones = new Map();
  const add = (name, parent, x, y, z) => { const n = new THREE.Object3D(); n.name = name; n.position.set(x, y, z); parent.add(n); bones.set(name, n); return n; };
  const hips = add("hips", root, 0, 0.9, 0), spine = add("spine", hips, 0, 0.1, 0), chest = add("chest", spine, 0, 0.15, 0);
  const upper = add("upperChest", chest, 0, 0.1, 0), neck = add("neck", upper, 0, 0.1, 0), head = add("head", neck, 0, 0.08, 0);
  for (const [s, side] of [[1, "left"], [-1, "right"]]) {
    add(side + "Shoulder", upper, s * 0.06, 0.04, 0);
    const u = add(side + "UpperArm", upper, s * 0.16, 0.04, 0), l = add(side + "LowerArm", u, s * 0.22, 0, 0);
    const hand = add(side + "Hand", l, s * 0.2, 0, 0);
    if (fullBody && side === "left") add(side + "MiddleDistal", hand, s * 0.08, 0, 0);
  }
  chest.add(new THREE.Mesh(new THREE.BoxGeometry(0.28, 0.34, 0.18), new THREE.MeshBasicMaterial()));
  const headMesh = new THREE.Mesh(new THREE.BoxGeometry(0.2, 0.24, 0.2), new THREE.MeshBasicMaterial());
  headMesh.position.set(0, 0.1, 0);
  head.add(headMesh);
  if (fullBody) hips.add(new THREE.Mesh(new THREE.BoxGeometry(0.2, 1, 0.15)));
  root.updateMatrixWorld(true);
  const presets = { neutral: {}, blink: {}, happy: {}, sad: {}, angry: {}, relaxed: {}, surprised: {} };
  const vals = new Map();
  return {
    meta: { metaVersion: "1" }, scene: root, bones,
    humanoid: { getNormalizedBoneNode: name => bones.get(name) || null },
    expressionManager: {
      presetExpressionMap: presets, customExpressionMap: {}, expressions: Object.keys(presets).map(expressionName => ({ expressionName })),
      setValue: (k, v) => vals.set(k, v), getValue: k => vals.get(k) ?? 0
    },
    lookAt: { target: null },
    update() { root.updateMatrixWorld(true); }
  };
}

async function mountRig(THREE, mountOpts, fullBody = false) {
  const vrmObj = bustVrm(THREE, fullBody);
  const cap = { camera: null, model: vrmObj };
  class StubRenderer {
    constructor() { this.shadowMap = { enabled: true }; this.info = { render: { calls: 1, triangles: 12 } }; }
    setClearColor() {} setPixelRatio() {} setSize() {} setScissorTest() {} setScissor() {} setViewport() {} clear() {}
    render(scene, camera) { cap.scene = scene; cap.camera = camera; }
    dispose() {} forceContextLoss() {}
  }
  const botBar = { getBoundingClientRect: () => ({ left: 0, top: 934, width: 1680, height: 26 }) };
  const doc = {
    documentElement: { dataset: {}, getAttribute: () => null },
    createElement: tag => fakeEl(tag, doc),
    querySelector: sel => (sel === ".shell-bottom" ? botBar : null),
    addEventListener() {}
  };
  const C = load(RIG_MODULES, {
    document: doc,
    window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1, addEventListener() {} },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
  });
  C.vrmRuntimeLoader = async () => ({
    THREE: { ...THREE, WebGLRenderer: StubRenderer },
    GLTFLoader: class { register() {} async parseAsync() { return { scene: cap.model.scene, userData: { vrm: cap.model } }; } },
    VRMLoaderPlugin: class {}, VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: () => ({})
  });
  const rig = C.makeVrmRig({ id: "vrm-crown", rev: "r1", renderer: "vrm", modelFile: "a.vrm", manifest: {}, expressionMap: {}, animations: {} }, { onReady: () => cap.ready?.() });
  assert.equal(rig.getHeadAnchor(), null, "before mount there is no anchor");
  const container = fakeEl("div", doc);
  await rig.mount(container, mountOpts);
  cap.canvas = container.children[0].children[0];
  return { rig, vrmObj, cap };
}

// manual projects the crown independently: head-local crown -> world ->
// the camera's current view/projection -> the given scissor rect.
function manual(THREE, rig, vrmObj, camera, R) {
  const local = rig.debugState().headCrown.local;
  const head = vrmObj.bones.get("head");
  head.updateWorldMatrix(true, false);
  camera.updateMatrixWorld();
  const v = head.localToWorld(new THREE.Vector3(...local)).project(camera);
  return { x: R.left + (v.x * 0.5 + 0.5) * Math.round(R.width), y: R.top + (-v.y * 0.5 + 0.5) * Math.round(R.height) };
}

const near = (a, b, eps, msg) => assert.ok(Math.abs(a - b) <= eps, `${msg}: ${a} vs ${b}`);

test("getHeadAnchor (docked canvas): projects the current-frame crown, follows the head with no TTL lag, null when unavailable", async () => {
  const THREE = await loadThree();
  const { rig, vrmObj, cap } = await mountRig(THREE, { width: 340, height: 240, dpr: 1 });
  const crown = rig.debugState().headCrown;
  assert.ok(crown && crown.local[0] === 0 && Number.isFinite(crown.local[1]), `crown computed at load: ${JSON.stringify(crown)}`);
  const a = rig.getHeadAnchor();
  assert.ok(a && Number.isFinite(a.viewportX) && Number.isFinite(a.viewportY));
  const m = manual(THREE, rig, vrmObj, cap.camera, { left: 0, top: 0, width: 340, height: 240 });
  near(a.viewportX, m.x, 1e-6, "docked anchor x");
  near(a.viewportY, m.y, 1e-6, "docked anchor y");
  assert.ok(a.viewportX > 100 && a.viewportX < 240 && a.viewportY > 0 && a.viewportY < 120, `crown projects above the head center: ${JSON.stringify(a)}`);
  assert.deepEqual(rig.debugState().headAnchor, a);

  // The head moves: the very next call reflects it (no cached bounds TTL).
  const head = vrmObj.bones.get("head");
  head.position.x += 0.04;
  const b = rig.getHeadAnchor();
  assert.ok(b.viewportX > a.viewportX + 5, `anchor must follow the head immediately (${a.viewportX} -> ${b.viewportX})`);
  head.position.x -= 0.04;

  // Crown behind the camera -> null; disposed rig -> null.
  const camZ = cap.camera.position.z;
  head.position.z += camZ * 4 + 10;
  assert.equal(rig.getHeadAnchor(), null, "a crown behind the camera has no anchor");
  head.position.z -= camZ * 4 + 10;
  rig.dispose();
  assert.equal(rig.getHeadAnchor(), null);
});

test("getHeadAnchor (overlay): docked and roam frusta map the crown to the same pixel inside the active scissor rect", async () => {
  const THREE = await loadThree();
  const anchorRect = { left: 0, top: 694, width: 280, height: 240 };
  const { rig, vrmObj, cap } = await mountRig(THREE, { width: 280, height: 240, dpr: 1, viewport: { width: 1680, height: 960, dpr: 1 }, anchorRect });
  assert.equal(rig.getRenderMetrics().overlayMode, true);
  const docked = rig.getHeadAnchor();
  const dockR = rig.getRenderMetrics().scissorRect;
  const md = manual(THREE, rig, vrmObj, cap.camera, dockR);
  near(docked.viewportX, md.x, 1e-6, "overlay docked x");
  near(docked.viewportY, md.y, 1e-6, "overlay docked y");
  assert.ok(docked.viewportY > anchorRect.top && docked.viewportY < anchorRect.top + 120, `docked anchor in the rail slot: ${JSON.stringify(docked)}`);

  // Switch to roam and render a frame so the active scissor rect becomes
  // the roam rect with its own asymmetric frustum.
  rig.setRenderMode("roam");
  rig.view("stand", null, "idle", []).render(0.016, { x: 0, y: 0 }, null, {});
  const roamR = rig.getRenderMetrics().scissorRect;
  assert.equal(rig.getRenderMetrics().mode, "roam");
  assert.notDeepEqual(roamR, dockR, "roam renders into its own scissor rect");
  const roam = rig.getHeadAnchor();
  const mr = manual(THREE, rig, vrmObj, cap.camera, roamR);
  near(roam.viewportX, mr.x, 1e-6, "roam x vs manual");
  near(roam.viewportY, mr.y, 1e-6, "roam y vs manual");
  // Pixel continuity: back to the docked rect with the same pose (no render
  // in between), the anchor re-pairs frustum and rect and lands on the same px.
  rig.setRenderMode("docked");
  assert.deepEqual(rig.getRenderMetrics().scissorRect, dockR);
  const back = rig.getHeadAnchor();
  near(back.viewportX, roam.viewportX, 1e-6, "roam/docked pixel continuity x");
  near(back.viewportY, roam.viewportY, 1e-6, "roam/docked pixel continuity y");
  rig.dispose();
});

test("getHeadAnchor follows the seated avatar while the docked camera stays pinned", async () => {
  const THREE = await loadThree();
  const { rig, vrmObj, cap } = await mountRig(THREE, { width: 340, height: 240, dpr: 1 }, true);
  const cameraPos = cap.camera.position.clone();
  const initialY = vrmObj.scene.position.y;
  const view = rig.view("stand", null, "idle", []);
  for (let i = 0; i < 20; i++) view.render(0.016, { x: 0, y: 0 }, null, {});
  const { framing, headroomCalibPending } = rig.debugState();
  assert.equal(headroomCalibPending, false);
  assert.ok(framing.avatarSinkY > 0);
  near(vrmObj.scene.position.y, initialY - framing.avatarSinkY, 1e-8, "avatar root sits lower");
  assert.ok(cap.camera.position.equals(cameraPos), "docked camera stays pinned");
  const cropped = manual(THREE, rig, vrmObj, cap.camera, { left: 0, top: 0, width: 340, height: 240 });
  near(rig.getHeadAnchor().viewportY, cropped.y, 1e-6, "crown follows the seated avatar");
  rig.dispose();
});

test("seated hands reach the keys through desk pauses, resize, and model replacement", { timeout: 5000 }, async () => {
  const THREE = await loadThree();
  const { rig, vrmObj, cap } = await mountRig(THREE, { width: 340, height: 240, dpr: 1 }, true);
  const view = rig.view("stand", null, "idle", []);
  let frame = 0;
  const settle = () => {
    for (let i = 0; i < 70; i++) view.render(++frame / 60, { x: 0, y: 0 }, null, {});
    const st = rig.debugState();
    assert.equal(st.headroomCalibPending, false);
    return st.framing.avatarSinkY;
  };
  const checkReach = beat => {
    rig.setCoLeadBeat(beat);
    settle();
    const worldY = bone => bone.getWorldPosition(new THREE.Vector3()).y;
    const keyboardY = worldY(cap.scene.getObjectByName("ws-colead-keyboard"));
    const tipY = worldY(cap.model.bones.get("leftMiddleDistal"));
    const wristY = worldY(cap.model.bones.get("rightHand"));
    assert.ok(tipY >= keyboardY + 0.002 && tipY <= keyboardY + 0.015, `${beat} fingertip gap: ${tipY - keyboardY}`);
    assert.ok(wristY >= keyboardY + 0.015 && wristY <= keyboardY + 0.036, `${beat} fingerless wrist gap: ${wristY - keyboardY}`);
  };
  for (const beat of ["typing", "auto", "reading-left", "glance-up"]) checkReach(beat);

  rig.resize(310, 240, 1);
  near(vrmObj.scene.position.y, 0, 1e-8, "resize restores the reference root while reframing");
  const firstResizeSink = settle();
  near(vrmObj.scene.position.y, -firstResizeSink, 1e-8, "resize seats the old model once");
  rig.resize(340, 240, 1);
  const resizedSink = settle();
  near(vrmObj.scene.position.y, -resizedSink, 1e-8, "second resize seats the old model once");

  // The context-restore path disposes the old avatar before parsing a fresh one.
  cap.model = bustVrm(THREE, true);
  cap.model.scene.position.y = 0.025;
  const restored = new Promise(resolve => { cap.ready = resolve; });
  cap.canvas.listeners.webglcontextlost[0]({ preventDefault() {} });
  cap.canvas.listeners.webglcontextrestored[0]();
  await restored;
  near(vrmObj.scene.position.y, 0, 1e-8, "replaced root is restored before disposal");
  near(cap.model.scene.position.y, 0.025, 1e-8, "replacement starts at its own root");
  const newSink = settle();
  assert.ok(newSink > 0);
  near(cap.model.scene.position.y, 0.025 - newSink, 1e-8, "replacement is seated from its own root");
  checkReach("glance-up");
  rig.dispose();
});

function alertCtl(dpr = 1) {
  const C = load(["alert"], { window: { WsCompanion: {}, devicePixelRatio: dpr } });
  const doc = { createElement: tag => fakeEl(tag, doc), getElementById: () => null, querySelector: () => null };
  const ctl = C.alertSource.create(fakeEl("div", doc), doc);
  assert.equal(ctl.show({ rid: "alpha02", title: "기능 1", reason: "ask" }), true);
  return { ctl, el: ctl.element() };
}

function quipCtl(dpr = 1) {
  const C = load(["quip"], { window: { WsCompanion: {}, devicePixelRatio: dpr } });
  const doc = { createElement: tag => fakeEl(tag, doc), getElementById: () => null, querySelector: () => null };
  const ctl = C.quip.create(fakeEl("div", doc), doc);
  const el = (ctl.set("새 질문이 들어왔어요!"), ctl.element());
  return { ctl, el };
}

const base = { vw: 1680, vh: 960, isVrm: true, bottomInset: 32 };
const pb = { viewportX: 40, viewportY: 690, width: 200, height: 240 };

test("alert pill: head anchor wins over projected bounds, stacks above the quip, falls back verbatim, snaps and dirty-checks", () => {
  const { ctl, el } = alertCtl(1);
  const ha = { viewportX: 150.4, viewportY: 720.3 };
  const r1 = ctl.position({ ...base, headAnchor: ha, projectedBounds: pb });
  assert.deepEqual([r1.left, r1.top], [Math.round(150.4 - 60), Math.round(720.3 - 24 - 6)]);
  assert.equal(el.style.transform, `translate3d(${r1.left}px,${r1.top}px,0)`);
  assert.equal(el.writes, 1);
  // Same placement -> no write; sub-pixel jitter rounding to the same px -> no write.
  ctl.position({ ...base, headAnchor: ha, projectedBounds: pb });
  ctl.position({ ...base, headAnchor: { viewportX: 150.45, viewportY: 720.32 }, projectedBounds: pb });
  assert.equal(el.writes, 1, "unchanged snapped placement must skip the transform write");
  // Stacks above an above-placed quip top.
  const r2 = ctl.position({ ...base, headAnchor: ha, projectedBounds: pb, above: 650 });
  assert.equal(r2.top, 650 - 24 - 6);
  assert.equal(el.writes, 2);
  // Invalid anchor -> projected bounds (center/top) exactly as before.
  const r3 = ctl.position({ ...base, headAnchor: { viewportX: NaN, viewportY: 1 }, projectedBounds: pb });
  assert.deepEqual([r3.left, r3.top], [40 + 100 - 60, 690 - 24 - 6]);
  const r4 = ctl.position({ ...base, headAnchor: null, projectedBounds: null, bodyBox: { x: 300, y: 500, width: 100 } });
  assert.deepEqual([r4.left, r4.top], [350 - 60, 500 - 30]);
  // Clamped near the top edge.
  assert.equal(ctl.position({ ...base, headAnchor: { viewportX: 150, viewportY: 10 } }).top, 8);
});

test("alert pill and quip snap to half device pixels at DPR 2 (DPR clamps to 1..2)", () => {
  const { ctl, el } = alertCtl(2);
  const r = ctl.position({ ...base, headAnchor: { viewportX: 150.3, viewportY: 720.8 } });
  assert.deepEqual([r.left, r.top], [90.5, 691]);
  assert.equal(el.style.transform, "translate3d(90.5px,691px,0)");
  const q = quipCtl(3); // clamps to 2
  const rq = q.ctl.position({ ...base, headAnchor: { viewportX: 150.3, viewportY: 720.8 } });
  assert.deepEqual([rq.left, rq.top], [Math.round((150.3 - 60) * 2) / 2, Math.round((720.8 - 24 - 10) * 2) / 2]);
});

test("quip: head anchor placement above the crown, below-fallback uses projected bounds bottom, fallback and dirty-checks", () => {
  const { ctl, el } = quipCtl(1);
  const ha = { viewportX: 150.4, viewportY: 720.3 };
  const r1 = ctl.position({ ...base, headAnchor: ha, projectedBounds: pb });
  assert.equal(r1.placement, "above");
  assert.deepEqual([r1.left, r1.top], [Math.round(150.4 - 60), Math.round(720.3 - 24 - 10)]);
  assert.equal(r1.tailX, Math.round(150.4 - r1.left));
  assert.equal(el.writes, 1);
  const tailWrites = () => el.style["--quip-tail-x"];
  assert.equal(tailWrites(), r1.tailX + "px");
  ctl.position({ ...base, headAnchor: { viewportX: 150.41, viewportY: 720.31 }, projectedBounds: pb });
  assert.equal(el.writes, 1, "steady quip must skip transform writes");
  // Crown near the top edge: flips below, using the projected-bounds bottom.
  const r2 = ctl.position({ ...base, vh: 2000, headAnchor: { viewportX: 150, viewportY: 20 }, projectedBounds: { viewportX: 40, viewportY: 10, width: 200, height: 240 } });
  assert.equal(r2.placement, "below");
  assert.equal(el.dataset.placement, "below");
  assert.equal(r2.top, 250 + 10);
  // Without projected bounds the crown itself is the below anchor.
  const r3 = ctl.position({ ...base, headAnchor: { viewportX: 150, viewportY: 20 } });
  assert.deepEqual([r3.placement, r3.top], ["below", 30]);
  // Invalid anchor -> projected bounds fallback, verbatim.
  const r4 = ctl.position({ ...base, headAnchor: { viewportX: 1, viewportY: Infinity }, projectedBounds: pb });
  assert.deepEqual([r4.placement, r4.left, r4.top], ["above", 140 - 60, 690 - 24 - 10]);
  // Non-VRM ignores the anchor entirely.
  const r5 = ctl.position({ vw: 1680, vh: 960, bottomInset: 32, isVrm: false, headAnchor: ha, position: { x: 500, y: 600 }, size: 100 });
  assert.equal(r5.left, 500 - 60);
});

test("quip: a lazy projectedBounds getter runs only for the below fallback or without a head anchor", () => {
  const { ctl } = quipCtl(1);
  let calls = 0;
  const lazy = box => () => (calls++, box);
  ctl.position({ ...base, headAnchor: { viewportX: 150, viewportY: 720 }, projectedBounds: lazy(pb) });
  assert.equal(calls, 0, "above the crown never needs the bounds");
  const r = ctl.position({ ...base, vh: 2000, headAnchor: { viewportX: 150, viewportY: 20 }, projectedBounds: lazy({ viewportX: 40, viewportY: 10, width: 200, height: 240 }) });
  assert.deepEqual([calls, r.placement, r.top], [1, "below", 260]);
  const r2 = ctl.position({ ...base, headAnchor: null, projectedBounds: lazy(pb) });
  assert.deepEqual([calls, r2.left, r2.top], [2, 140 - 60, 690 - 24 - 10]);
});

test("alert pill and quip lifecycle: hide->show keeps the written transform cache, dispose->show rewrites the new element", () => {
  const ha = { viewportX: 150.4, viewportY: 720.3 };
  const { ctl, el } = alertCtl(1);
  ctl.position({ ...base, headAnchor: ha });
  assert.equal(el.writes, 1);
  ctl.hide();
  assert.equal(ctl.position({ ...base, headAnchor: ha }), null, "hidden pill does not position");
  ctl.show({ rid: "alpha02", title: "기능 1", reason: "ask" });
  assert.equal(ctl.element(), el, "hide keeps the element");
  ctl.position({ ...base, headAnchor: ha });
  assert.equal(el.writes, 1, "same element keeps its transform, so no rewrite");
  ctl.position({ ...base, headAnchor: { viewportX: 170, viewportY: 720.3 } });
  assert.equal(el.writes, 2);
  ctl.dispose();
  assert.ok(el.removed);
  ctl.show({ rid: "alpha02", title: "기능 1", reason: "ask" });
  const el2 = ctl.element();
  assert.notEqual(el2, el);
  ctl.position({ ...base, headAnchor: { viewportX: 170, viewportY: 720.3 } });
  assert.equal(el2.writes, 1, "a fresh element must get its transform even at the cached placement");
  assert.equal(el2.style.transform, el.style.transform);

  const q = quipCtl(1);
  q.ctl.position({ ...base, headAnchor: ha });
  q.ctl.hide();
  q.ctl.set("다시 왔어요");
  assert.equal(q.ctl.element(), q.el);
  q.ctl.position({ ...base, headAnchor: ha });
  assert.equal(q.el.writes, 1, "quip hide->set keeps its transform");
  q.ctl.dispose();
  q.ctl.set("다시 왔어요");
  const qel2 = q.ctl.element();
  assert.notEqual(qel2, q.el);
  q.ctl.position({ ...base, headAnchor: ha });
  assert.equal(qel2.writes, 1, "quip dispose->set rewrites the fresh element");
  assert.equal(qel2.style.transform, q.el.style.transform);
  assert.equal(qel2.dataset.placement, "above");
});

function signalsHarness(anchor) {
  const C = load(["builtins", "quip", "alert", "stage-signals"], { window: { WsCompanion: {}, devicePixelRatio: 1 } });
  const doc = { createElement: tag => fakeEl(tag, doc), getElementById: () => null, querySelector: () => null };
  const alertCtrl = C.alertSource.create(fakeEl("div", doc), doc);
  const quipCtrl = C.quip.create(fakeEl("div", doc), doc);
  const seen = { alert: [], quip: [], bounds: 0, anchors: 0 };
  const wrap = (ctrl, key) => { const pos = ctrl.position; ctrl.position = ctx => (seen[key].push(ctx), pos(ctx)); };
  wrap(alertCtrl, "alert");
  wrap(quipCtrl, "quip");
  const S = {
    vw: 1680, vh: 960, bodyBox: { x: 0, y: 0, width: 0, height: 0 }, position: { x: 140, y: 930 }, vrmHeight: 240, size: 96,
    now: 0, alertUntil: 1e9, railEvents: { pending: () => false }, alertCtrl, quipCtrl, doc,
    rig: { getHeadAnchor: () => (seen.anchors++, anchor), getCharacterBounds: () => (seen.bounds++, pb) }
  };
  alertCtrl.show({ rid: "alpha02", title: "기능 1", reason: "ask" });
  return { signals: C.stageSignals.create(S, {}), S, seen, quipCtrl };
}

test("stage effects: alertPill skips getCharacterBounds with a valid head anchor and falls back to it when null", () => {
  const ok = signalsHarness({ viewportX: 150, viewportY: 720 });
  ok.signals.effects(null, 0, 0);
  assert.equal(ok.seen.alert.length, 1);
  assert.equal(ok.seen.alert[0].projectedBounds, null);
  assert.deepEqual([ok.seen.bounds, ok.seen.anchors], [0, 1], "pill-only frame: one crown projection, no AABB scan");
  // Quip visible too: one shared anchor; the quip's lazy bounds stay unread above the crown.
  ok.quipCtrl.set("새 질문이 들어왔어요!");
  ok.signals.effects(null, 0, 0);
  assert.equal(typeof ok.seen.quip[0].projectedBounds, "function");
  assert.equal(ok.seen.alert[1].above, 720 - 24 - 10, "pill stacks above the above-placed quip top");
  assert.equal(ok.seen.alert[1].projectedBounds, null);
  assert.deepEqual([ok.seen.bounds, ok.seen.anchors], [0, 2]);

  const none = signalsHarness(null);
  none.signals.effects(null, 0, 0);
  assert.equal(none.seen.alert[0].headAnchor, null);
  assert.equal(none.seen.alert[0].projectedBounds, pb);
  assert.equal(none.seen.bounds, 1, "null anchor falls back to the projected bounds");
  const bad = signalsHarness({ viewportX: NaN, viewportY: 3 });
  bad.signals.effects(null, 0, 0);
  assert.deepEqual([bad.seen.alert[0].projectedBounds, bad.seen.bounds], [pb, 1], "non-finite anchor falls back too");
});
