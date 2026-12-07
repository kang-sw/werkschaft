const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

// Co-lead laptop chassis variants, seeded looks, die-cut sticker painter, the
// off-frame resting Pineapple Phone, the deep under-desk swap, and the prop
// review fixes (accent sync, single bounce light, no per-frame wrappers, CSP-
// safe painters).

let runtimePromise = null;
function loadThree() {
  runtimePromise ||= import(pathToFileURL(path.join(__dirname, "assets", "companion-vrm-runtime.mjs")).href);
  return runtimePromise.then(rt => rt.THREE);
}

const DEG = Math.PI / 180;
const ASSETS = path.join(__dirname, "assets");
const MODULES = ["vrm-fx", "vrm-studio", "vrm-motion", "vrm-actuators", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead-state", "vrm-colead-frame", "vrm-colead"];

// Recording 2D context: methods are counted no-ops; stroke/fill snapshot the
// style, line width and shadow color in effect at draw time.
function makeRecordingCanvas(stats, { quadratic = true } = {}) {
  const canvas = { width: 0, height: 0 };
  const store = { canvas };
  const ctx = new Proxy(store, {
    get(target, prop) {
      if (prop in target) return target[prop];
      if (prop === "quadraticCurveTo" && !quadratic) return undefined;
      if (prop === "createLinearGradient" || prop === "createRadialGradient") {
        return () => ({ addColorStop: (o, c) => stats.stops.push(c) });
      }
      return () => {
        stats.calls[prop] = (stats.calls[prop] || 0) + 1;
        if (prop === "stroke") stats.strokes.push({ style: target.strokeStyle, width: target.lineWidth, shadow: target.shadowColor || "" });
        if (prop === "fill") stats.fills.push({ style: target.fillStyle, shadow: target.shadowColor || "" });
      };
    },
    set(target, prop, value) {
      target[prop] = value;
      return true;
    }
  });
  canvas.getContext = kind => (kind === "2d" ? ctx : null);
  stats.canvases.push(canvas);
  return canvas;
}

function makeStats() {
  return { canvases: [], calls: {}, stops: [], strokes: [], fills: [] };
}

function loadModules({ canvas = true, quadratic = true } = {}) {
  const stats = makeStats();
  const win = { WsCompanion: {} };
  const globals = { window: win, performance: { now: () => 0 } };
  if (canvas) {
    globals.document = { createElement: () => makeRecordingCanvas(stats, { quadratic }) };
    globals.Path2D = class { constructor(d) { this.d = d; } };
  }
  const ctx = vm.createContext(globals);
  for (const name of MODULES) {
    const src = fs.readFileSync(path.join(ASSETS, `dashboard-companion-${name}.js`), "utf8");
    vm.runInContext(src, ctx, { filename: `dashboard-companion-${name}.js` });
  }
  return { C: win.WsCompanion, stats };
}

function makeCamera(THREE) {
  const camera = new THREE.PerspectiveCamera(26, 280 / 240, 0.1, 20);
  camera.position.set(0, 1.38, 1.85);
  camera.lookAt(0, 1.3, 0);
  camera.updateMatrixWorld(true);
  return camera;
}

const FRAMING = { headY: 1.45, chestY: 1.18, bustSpan: 0.27, targetY: 1.38, headZ: 0, centerX: 0, cameraZ: 1.85 };
const REST_OFFSET = { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 };

function frame(props, over = {}) {
  props.updateVisuals({
    dt: 1 / 60, elapsed: 1, accentHex: "#5b9eff", targetOffset: REST_OFFSET, immediateOffset: false,
    phoneTarget: { x: 0.25, y: 1.1, z: 0.4, rx: -0.8, ry: -0.2, rz: -0.1 },
    targetPhoneGlow: 0.14, targetBuzzRingAlpha: 0, targetGlow: 0.13, emblemTarget: 0.88,
    ...over
  });
}

function seedsByVariant(S) {
  const out = {};
  for (let s = 1; Object.keys(out).length < 3 && s < 500; s++) {
    const v = S.deriveLaptopLook(s, "dark").variant;
    if (!(v in out)) out[v] = s;
  }
  return out;
}

// NDC y range of a mesh tree's world AABB (only own-visible meshes).
function ndcYRange(THREE, root, camera) {
  const box = new THREE.Box3().setFromObject(root);
  const v = new THREE.Vector3();
  let lo = Infinity, hi = -Infinity;
  for (let i = 0; i < 8; i++) {
    v.set(i & 1 ? box.max.x : box.min.x, i & 2 ? box.max.y : box.min.y, i & 4 ? box.max.z : box.min.z).project(camera);
    lo = Math.min(lo, v.y);
    hi = Math.max(hi, v.y);
  }
  return { lo, hi };
}

test("three laptop chassis are built once and toggled by visibility only", async () => {
  const THREE = await loadThree();
  const { C } = loadModules();
  const S = C.vrmPropStickers;
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  const laptop = scene.getObjectByName("ws-colead-laptop");
  const lids = laptop.children.slice(0, 3);
  assert.deepEqual(lids.map(l => l.name), ["ws-colead-lid", "ws-colead-lid", "ws-colead-lid"]);
  assert.deepEqual(lids.map(l => l.userData.variant), ["pineapple-pro", "ultrabook-x", "field-unit"]);
  assert.ok(lids.every(l => l.material === lids[0].material), "one shared lid material + canvas");
  assert.ok(laptop.getObjectByName("ws-colead-pro-logo"), "mirror pineapple logo");
  assert.ok(laptop.getObjectByName("ws-colead-ux-emblem"), "ultrabook emblem");
  assert.ok(laptop.getObjectByName("ws-colead-crest"), "field crest contract mesh kept");

  const uuids = new Set();
  laptop.traverse(o => { if (o.isMesh) uuids.add(o.geometry.uuid); });
  const bySeed = seedsByVariant(S);
  const tris = {};
  for (const v of ["pineapple-pro", "ultrabook-x", "field-unit"]) {
    const look = props.applyLaptopVariant(v === "pineapple-pro" ? 0 : bySeed[v]);
    assert.equal(look.variant, v);
    assert.deepEqual(lids.map(l => l.visible), lids.map(l => l.userData.variant === v), `${v}: only its lid slab renders`);
    for (const k of Object.keys(S.VARIANT_COLORWAYS)) {
      assert.equal(laptop.getObjectByName("ws-colead-chassis-" + k).visible, k === v, `${v}: chassis ${k} visibility`);
    }
    tris[v] = props.getMetrics().propStats.laptopTriangles;
    assert.ok(tris[v] > 200, `${v} triangle count reported (${tris[v]})`);
    if (v === "pineapple-pro") {
      const pro = laptop.getObjectByName("ws-colead-chassis-pineapple-pro");
      const names = [];
      pro.traverse(o => { if (o.isMesh) names.push(o.name); });
      assert.deepEqual(names.sort(), ["ws-colead-pro-hinge", "ws-colead-pro-logo"], "zero screws, vents, serials");
    }
  }
  assert.notEqual(tris["pineapple-pro"], tris["field-unit"], "stats follow the visible chassis");
  laptop.traverse(o => { if (o.isMesh) assert.ok(uuids.has(o.geometry.uuid), "no geometry rebuilt on switch"); });
  props.dispose();
});

test("deriveLaptopLook is deterministic, hero-first and places stickers in safe zones", () => {
  const { C } = loadModules({ canvas: false });
  const S = C.vrmPropStickers;
  const hero = S.deriveLaptopLook(0, "dark");
  assert.equal(hero.variant, "pineapple-pro");
  assert.equal(hero.colorway, "space-gray");
  assert.equal(S.deriveLaptopLook(0, "light").colorway, "silver");
  assert.equal(hero.stickers[0].id, "ci", "CI corner sticker on the hero");
  assert.ok(Math.abs(hero.stickers[0].rot) > 5 * DEG, "CI sticker is tilted");
  assert.ok(hero.stickers.length >= 2 && hero.stickers.length <= 3, "1-2 companions");

  const variants = new Set();
  const colorways = new Set();
  const stickerIds = new Set();
  let ciCount = 0;
  const N = 400;
  for (let s = 1; s <= N; s++) {
    const a = S.deriveLaptopLook(s, "dark");
    assert.deepEqual(S.deriveLaptopLook(s, "dark"), a, "same seed, same look");
    variants.add(a.variant);
    colorways.add(a.colorway);
    assert.ok(S.VARIANT_COLORWAYS[a.variant].includes(a.colorway), `${a.colorway} is curated for ${a.variant}`);
    assert.ok(a.stickers.length >= 1 && a.stickers.length <= 4, `seed ${s}: 1-4 stickers`);
    if (a.variant === "pineapple-pro") assert.equal(a.stickers[0].id, "ci", "CI mark always on pineapple-pro");
    if (a.stickers.some(st => st.id === "ci")) ciCount++;
    a.stickers.forEach((st, i) => {
      stickerIds.add(st.id);
      assert.ok(Math.abs(st.rot) <= 14 * DEG + 1e-9, "rotation within +/-14 deg");
      assert.ok(st.r >= 0.05 && st.r <= 0.082, "scale variation stays bounded");
      const b = S.stickerBound(st);
      assert.equal(S.isBlocked(a.variant, st.x, st.y, b), false, `seed ${s}: ${st.id} avoids logo / vents / medallion`);
      for (const o of a.stickers.slice(0, i)) {
        assert.ok(Math.hypot(o.x - st.x, o.y - st.y) >= S.stickerBound(o) + b, `seed ${s}: ${st.id} and ${o.id} do not overlap`);
      }
    });
  }
  assert.equal(variants.size, 3, "all three chassis appear");
  assert.ok(colorways.size >= 6, `curated colorways all reachable (${[...colorways]})`);
  assert.ok(ciCount / N > 0.7, `CI mark is weighted high (${ciCount}/${N})`);
  for (const id of S.STICKER_IDS) assert.ok(stickerIds.has(id), `${id} sticker reachable`);
});

test("session seeds recall each session's laptop and every switch changes it", async () => {
  const THREE = await loadThree();
  const { C } = loadModules();
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  assert.equal(props.laptopSeedForSession("first", true), 0, "initial session gets the hero");
  props.applyLaptopVariant(0);
  const seen = new Map([["first", 0]]);
  let prev = props.getMetrics().laptopLook;
  const order = ["s-a", "s-b", "first", "s-c", "s-a", "s-d", "s-e", "s-b", "s-f", "s-g"];
  for (const rid of order) {
    const seed = props.laptopSeedForSession(rid, false);
    const fresh = !seen.has(rid);
    if (fresh) {
      assert.notEqual(seed, 0);
      seen.set(rid, seed);
    } else assert.equal(seed, seen.get(rid), `${rid} recalls its laptop`);
    const look = props.applyLaptopVariant(seed);
    assert.notEqual(look.seed, prev.seed, `${rid}: a different session never shares the laptop`);
    if (fresh) {
      // A new session always lands on a different chassis or colorway; a
      // recalled one keeps its own look (stickers still differ by seed).
      assert.ok(look.variant !== prev.variant || look.colorway !== prev.colorway, `${rid}: switch visibly changes the laptop`);
    } else {
      assert.notDeepEqual(look.stickers, prev.stickers, `${rid}: recalled look still differs`);
    }
    prev = look;
  }
  assert.equal(props.getLaptopSeed(), seen.get("s-g"));
  props.dispose();
});

test("die-cut sticker painter: cream border with a lifted shadow, art, gloss; CSP-safe", () => {
  const { C, stats } = loadModules();
  const S = C.vrmPropStickers;
  assert.equal(S.CREAM, "#F7F4EC");
  for (const id of S.STICKER_IDS) {
    stats.strokes.length = 0;
    stats.fills.length = 0;
    stats.calls.fillRect = 0;
    const ctx = makeRecordingCanvas(stats).getContext("2d");
    assert.equal(S.drawSticker(ctx, id, 100, 100, 40, 10 * DEG, "dark"), true, `${id} draws`);
    const border = stats.strokes[0];
    assert.equal(border.style, S.CREAM, `${id}: cream die-cut border first`);
    assert.ok(border.width >= 4);
    assert.notEqual(border.shadow, "rgba(0,0,0,0)", `${id}: lifted drop shadow under the border`);
    assert.equal(stats.fills[0].style, S.CREAM, `${id}: cream backing`);
    assert.equal(stats.fills[0].shadow, "rgba(0,0,0,0)", `${id}: art never inherits the shadow`);
    assert.ok(stats.fills.length + stats.calls.fillRect >= 3, `${id}: has art + gloss`);
  }
  assert.equal(S.drawSticker(null, "ci", 0, 0, 10, 0), false);
  assert.equal(S.drawSticker(makeRecordingCanvas(stats).getContext("2d"), "nope", 0, 0, 10, 0), false);

  stats.strokes.length = 0;
  const ctx = makeRecordingCanvas(stats).getContext("2d");
  const hero = S.deriveLaptopLook(0, "dark");
  assert.equal(S.paintLaptopLid(ctx, 1024, 640, hero), true);
  assert.equal(stats.strokes.filter(s => s.style === S.CREAM && s.shadow !== "rgba(0,0,0,0)").length, hero.stickers.length, "one shadowed cream border per sticker");
  assert.equal(stats.calls.drawImage, undefined, "no images");

  for (const f of ["dashboard-companion-vrm-props-stickers.js", "dashboard-companion-vrm-props-paint.js"]) {
    const src = fs.readFileSync(path.join(ASSETS, f), "utf8");
    for (const banned of ["new Image", "data:image", "<svg", "fetch(", "XMLHttpRequest", "ai-docs/ref"]) {
      assert.equal(src.includes(banned), false, `${f} has no ${banned}`);
    }
  }
});

test("lid canvas repaints only when the look key changes; frames never repaint", async () => {
  const THREE = await loadThree();
  const { C, stats } = loadModules();
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  const lid = scene.getObjectByName("ws-colead-laptop").children[0];
  const tex = lid.material.map;
  assert.equal(tex.name, "ws-ci-lid");
  const canvases = stats.canvases.length;
  const v0 = tex.version;
  props.applyLaptopVariant(0);
  assert.equal(tex.version, v0, "same seed + theme: no repaint");
  for (let i = 0; i < 120; i++) frame(props, { accentHex: i < 60 ? "#5b9eff" : "#34d399" });
  assert.equal(tex.version, v0, "frames never repaint");
  props.applyLaptopVariant(7);
  assert.equal(tex.version, v0 + 1, "new seed: one repaint");
  props.applyLaptopVariant(7);
  assert.equal(tex.version, v0 + 1);
  assert.equal(lid.material.map, tex, "one reused CanvasTexture");
  assert.equal(stats.canvases.length, canvases, "one reused offscreen canvas");
  props.dispose();
});

test("the resting Pineapple Phone parks off-frame hidden and enters only when lifted", async () => {
  const THREE = await loadThree();
  const { C } = loadModules();
  const P = C.vrmCoLeadPose;
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  const phone = scene.getObjectByName("ws-colead-phone");
  const m = props.getMetrics();
  assert.equal(phone.visible, false, "hidden from the first frame");
  assert.ok(m.phoneRestPos.y < m.frameBottomY, "rest pose sits below the frame bottom");
  phone.visible = true;
  phone.updateMatrixWorld(true);
  assert.ok(ndcYRange(THREE, phone, camera).hi < -1, "rest pose is fully outside the camera frame");
  phone.visible = false;
  assert.equal(m.phoneBasePos.y > m.frameBottomY, true, "desk pose is inside the frame");

  const base = { elapsed: 1, phases: null, basePos: m.basePos, baseScale: m.baseScale, baseVisH: m.baseVisH, baseVisHalfW: m.baseVisHalfW, phoneBasePos: m.phoneBasePos, lidTopWorldY: m.lidTopWorldY, phoneRestPos: m.phoneRestPos };
  const target = over => P.evalPhonePropTarget({ ...base, activePhoneStage: "desk", wantPhoneHold: false, wantPhoneTyping: false, phoneIsFacedownNow: false, ...over }).phoneTarget;
  assert.equal(target({}).y, m.phoneRestPos.y, "idle/typing: off-frame rest");
  assert.equal(target({ phoneIsFacedownNow: true }).y, m.phoneRestPos.y, "face-down rest stays off-frame");
  assert.equal(target({ activePhoneStage: "putdown" }).y, m.phoneRestPos.y, "put away after use");
  assert.ok(target({ activePhoneStage: "buzz" }).y >= m.phoneBasePos.y, "buzz presents the phone on the desk");
  assert.ok(target({ activePhoneStage: "facedown-merong" }).y > m.phoneBasePos.y, "merong gag stays visible");
  assert.ok(target({ activePhoneStage: "pickup", wantPhoneHold: true }).y > m.lidTopWorldY, "held phone lifts above the lid");

  const rest = target({});
  for (let i = 0; i < 30; i++) frame(props, { phoneTarget: rest });
  assert.equal(phone.visible, false, "stays hidden at rest");
  const buzz = target({ activePhoneStage: "buzz" });
  frame(props, { phoneTarget: buzz });
  assert.equal(phone.visible, true, "enters as soon as it is lifted");
  for (let i = 0; i < 40; i++) frame(props, { phoneTarget: buzz });
  phone.updateMatrixWorld(true);
  assert.ok(ndcYRange(THREE, phone, camera).hi > -0.9, "buzzing phone is in frame");
  let hiddenAt = -1;
  for (let i = 0; i < 90 && hiddenAt < 0; i++) {
    frame(props, { phoneTarget: rest });
    if (!phone.visible) hiddenAt = i;
  }
  assert.ok(hiddenAt > 3 && hiddenAt < 60, `slides out smoothly, then hides (${hiddenAt} frames)`);
  assert.equal(props.getMetrics().phoneRestHidden, true);

  // Host-driven visibility (Rig Studio prop preview) is never overridden.
  phone.visible = true;
  frame(props, { dt: 1, phoneTarget: { x: 0, y: FRAMING.chestY + 0.05, z: 0.34, rx: 0, ry: 0, rz: 0 } });
  assert.equal(phone.visible, true, "explicit preview stays visible");
  phone.visible = false;
  frame(props, { dt: 1, phoneTarget: { x: 0, y: FRAMING.chestY + 0.05, z: 0.34, rx: 0, ry: 0, rz: 0 } });
  assert.equal(phone.visible, false, "explicitly hidden phone stays hidden");
  props.dispose();
});

test("deep under-desk swap: anticipation, deep duck + reach, invisible trough, heave and settle bounce", () => {
  const { C } = loadModules({ canvas: false });
  const P = C.vrmCoLeadPose;
  const outDur = 0.62, inDur = 0.42, settleDur = 0.3, visH = 0.3, scale = 0.32;
  const at = t => P.evalSwapBeat({
    forcedSwapOut: false, forcedSwapIn: false, outDur, inDur, settleDur, swapElapsed: t, swapDir: 1,
    swapStartPose: REST_OFFSET, gx: 0, baseScale: scale, baseVisH: visH
  });
  assert.ok(at(0.03).duck < -0.05, "anticipation rise before the dive");
  assert.ok(at(0.03).targetOffset.dy > 0, "laptop lifts with the anticipation");
  const trough = at(outDur * 0.56);
  assert.ok(trough.duck > 0.98, "fully ducked when the dive lands");
  assert.ok(trough.reach > 0.95, "arms reach below the desk");
  assert.ok(Math.abs(trough.targetOffset.dy + visH * 0.48) < 1e-6, "laptop at the deep trough");
  for (let t = outDur * 0.56; t < outDur; t += 0.01) {
    const s = at(t);
    assert.equal(s.swapStage, "swap-out");
    assert.ok(s.duck > 0.95 && s.targetOffset.dy < -visH * 0.4, "holds deep while rummaging");
  }
  const inMid = at(outDur + inDur * 0.5);
  assert.equal(inMid.swapStage, "swap-in");
  let peak = -Infinity, minDuck = Infinity;
  for (let t = outDur; t < outDur + inDur; t += 0.005) {
    peak = Math.max(peak, at(t).targetOffset.dy);
    minDuck = Math.min(minDuck, at(t).duck);
  }
  assert.ok(peak > visH * 0.015 && peak < visH * 0.04, `heave pops past rest (${(peak / visH).toFixed(3)} visH)`);
  assert.ok(minDuck < -0.03, "heave overshoots upright");
  let settleDip = 0;
  for (let t = outDur + inDur; t <= outDur + inDur + settleDur; t += 0.005) settleDip = Math.max(settleDip, at(t).duck);
  assert.ok(settleDip > 0.05, "crisp settle bounce");
  const end = at(outDur + inDur + settleDur);
  assert.ok(Math.abs(end.duck) < 1e-9 && Math.abs(end.targetOffset.dy) < 1e-9 && end.reach === 0, "ends exactly at rest");

  // Continuity across stage boundaries (1 ms steps).
  let prev = at(0);
  for (let t = 0.001; t <= outDur + inDur + settleDur; t += 0.001) {
    const s = at(t);
    assert.ok(Math.abs(s.duck - prev.duck) < 0.03, `duck continuous at t=${t.toFixed(3)}`);
    assert.ok(Math.abs(s.targetOffset.dy - prev.targetOffset.dy) < visH * 0.02, `laptop continuous at t=${t.toFixed(3)}`);
    assert.ok(s.immediateOffset, "laptop follows the beat exactly");
    prev = s;
  }

  // Bone targets: deep forward pitch down the spine chain; reaching arms; no gimbal-range angles.
  const params = d => ({ elapsed: 1, duckWeight: d, reachWeight: d, swapWeight: 1 });
  const rest = P.computeCoLeadTargets(params(0));
  const deep = P.computeCoLeadTargets(params(1));
  const gain = b => deep[b][0] - rest[b][0];
  assert.ok(Math.abs(gain("spine") - 0.2) < 1e-9 && Math.abs(gain("chest") - 0.17) < 1e-9, "hips/spine pitch deep forward");
  assert.ok(gain("upperChest") > 0.1 && gain("neck") > 0.1 && gain("head") > 0.05, "head dips low");
  assert.deepEqual(Array.from(deep.leftUpperArm, v => Number(v.toFixed(3))), [-0.06, -1.2, -1]);
  assert.deepEqual(Array.from(deep.rightUpperArm, v => Number(v.toFixed(3))), [-0.06, 1.2, 1]);
  for (const [bone, rot] of Object.entries(deep)) {
    for (const v of rot) assert.ok(Number.isFinite(v) && Math.abs(v) < 1.5, `${bone} stays well inside gimbal range`);
    // VRM 0.x conjugation [-x, y, -z] keeps magnitudes: no flips.
    assert.ok(Math.abs(-rot[0]) === Math.abs(rot[0]));
  }
});

test("co-lead exposes the calibrated smartphone scale that Live's clip rig consumes", async () => {
  const THREE = await loadThree();
  const { C } = loadModules();
  const co = C.createVrmCoLead({ THREE, scene: new THREE.Scene(), camera: makeCamera(THREE) });
  assert.equal(typeof co.getPhoneScale, "function", "co-lead API exposes getPhoneScale");
  const base = co.getPhoneScale();
  co.setCalibration({ props: { smartphone: { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1.4 } } });
  assert.equal(co.getPhoneScale(), 1.4);
  assert.notEqual(co.getPhoneScale(), base);
  // Live wires the clip rig's phoneScale through this accessor.
  const live = fs.readFileSync(path.join(ASSETS, "dashboard-companion-vrm.js"), "utf8");
  assert.match(live, /phoneScale:\s*\(\)\s*=>\s*S\.coLead\?\.getPhoneScale\?\.\(\)/);
});

test("co-lead swaps the laptop look invisibly at the trough and recalls sessions", async () => {
  const THREE = await loadThree();
  const { C, stats } = loadModules();
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const co = C.createVrmCoLead({ THREE, scene, camera });
  co.layoutProp(FRAMING, camera);
  co.syncInitialSession("sess-hero");
  let st = co.getCoLeadState();
  assert.equal(st.laptopSeed, 0);
  assert.deepEqual([st.laptopVariant, st.laptopColorway], ["pineapple-pro", "space-gray"]);
  assert.equal(st.laptopHidden, false, "laptop visible at rest");
  const tex = scene.getObjectByName("ws-colead-laptop").children[0].material.map;
  const canvases = stats.canvases.length;
  let t = 0;
  const run = (seconds, onFrame) => {
    for (let i = 0; i < Math.round(seconds * 60); i++) {
      t += 1 / 60;
      co.step({ dt: 1 / 60, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
      if (onFrame) onFrame(co.getCoLeadState());
    }
  };
  run(0.5);
  const v0 = tex.version;
  co.onSessionSwitch("sess-other", { nowMs: 1000 });
  const otherSeed = co.getCoLeadState().laptopSeed;
  assert.notEqual(otherSeed, 0);
  let switched = null, maxDuck = 0;
  run(2, s => {
    maxDuck = Math.max(maxDuck, s.duckWeight);
    if (!switched && (s.laptopVariant !== "pineapple-pro" || s.laptopColorway !== "space-gray")) switched = s;
  });
  assert.ok(switched, "the laptop look changed");
  assert.equal(switched.laptopHidden, true, "switched only while the laptop was below the frame");
  assert.ok(switched.duckWeight > 0.8, "switched at the deep-duck trough");
  assert.ok(maxDuck > 0.95);
  st = co.getCoLeadState();
  assert.equal(st.swapActive, false);
  assert.equal(st.laptopHidden, false, "the new laptop is back in frame");
  assert.equal(tex.version, v0 + 1, "exactly one lid repaint per switch");
  const otherLook = [st.laptopVariant, st.laptopColorway, st.laptopStickers];

  co.onSessionSwitch("sess-hero", { nowMs: 4000 });
  run(2);
  st = co.getCoLeadState();
  assert.deepEqual([st.laptopSeed, st.laptopVariant, st.laptopColorway], [0, "pineapple-pro", "space-gray"], "hero recalled");
  co.onSessionSwitch("sess-other", { nowMs: 7000 });
  run(2);
  st = co.getCoLeadState();
  assert.equal(st.laptopSeed, otherSeed);
  assert.deepEqual([st.laptopVariant, st.laptopColorway, st.laptopStickers], otherLook, "session laptop recalled");
  assert.equal(stats.canvases.length, canvases, "no canvases allocated by swaps");
  co.dispose();
});

// Co-lead rig for the swap-deferral regressions: run() steps at 60 fps and
// records every frame's step beat + state so tests can assert the laptop look
// never changes on-desk and the laptop never teleports.
async function makeSwapRig() {
  const THREE = await loadThree();
  const { C } = loadModules();
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const co = C.createVrmCoLead({ THREE, scene, camera });
  co.layoutProp(FRAMING, camera);
  co.syncInitialSession("sess-hero");
  let t = 0;
  const run = seconds => {
    const frames = [];
    for (let i = 0; i < Math.round(seconds * 60); i++) {
      t += 1 / 60;
      const res = co.step({ dt: 1 / 60, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
      frames.push({ beat: res.beat, s: co.getCoLeadState() });
    }
    return frames;
  };
  run(0.5);
  return { co, run, hero: co.getCoLeadState() };
}

const lookOf = s => `${s.laptopVariant}/${s.laptopColorway}/${s.laptopStickers}`;
const SWAP_BEATS = new Set(["swap-out", "swap-in", "swap-settle"]);

// No frame may change the look while the laptop is on the desk, and the laptop
// never jumps: the old swap-in resume snapped it the full trough depth in one
// frame, while the steepest scripted dive/heave frame moves ~1/7 of it.
const MAX_FRAME_JUMP = 0.065;
function assertNoPopOrSnap(frames, prevState, tag) {
  let prev = prevState;
  for (const f of frames) {
    if (lookOf(f.s) !== lookOf(prev)) assert.equal(f.s.laptopHidden, true, `${tag}: look changed only below the frame`);
    const jump = Math.abs(f.s.liveLaptopOffsetY - prev.liveLaptopOffsetY);
    assert.ok(jump < MAX_FRAME_JUMP, `${tag}: laptop moved ${jump.toFixed(4)} in one frame (beat ${f.beat})`);
    prev = f.s;
  }
}

// After the blocker clears, the deferred swap must run as one fresh under-desk
// dive: starts at swap-out, switches the look at the trough, ends at rest.
function assertCleanDive(frames, tag, before) {
  const swapBeats = frames.filter(f => SWAP_BEATS.has(f.beat));
  assert.ok(swapBeats.length > 0, `${tag}: deferred swap ran`);
  assert.equal(swapBeats[0].beat, "swap-out", `${tag}: the deferred swap starts with a fresh dive (no swap-in resume)`);
  const switched = frames.find(f => lookOf(f.s) !== lookOf(before));
  assert.ok(switched, `${tag}: the new laptop arrived`);
  assert.equal(switched.s.laptopHidden, true, `${tag}: switched below the frame`);
  assert.ok(switched.s.duckWeight > 0.8, `${tag}: switched at the deep-duck trough`);
  const depth = -Math.min(...frames.map(f => f.s.liveLaptopOffsetY));
  assert.ok(depth > MAX_FRAME_JUMP * 3, `${tag}: a one-frame trough snap (${depth.toFixed(3)}) would trip the jump bound`);
  const end = frames[frames.length - 1].s;
  assert.equal(end.swapActive, false);
  assert.equal(end.swapDeferred, false);
  assert.equal(end.laptopHidden, false, `${tag}: new laptop back in frame`);
}

test("session switch during phone-buzz defers the laptop swap until the phone is back on the desk", async () => {
  const { co, run, hero } = await makeSwapRig();
  co.setPhoneState({ state: "laptop_ambient", posture: "laptop", unreadAgent: 2 });
  assert.equal(co.getCoLeadState().phoneMode, "buzz");
  const res = co.onSessionSwitch("sess-b", { nowMs: 1000 });
  assert.equal(res.swapped, false);
  assert.equal(res.swapDeferred, true);
  assert.notEqual(res.laptopSeed, 0, "the session's laptop seed is recorded at once");
  // Well past swapOutDuration (0.62 s) and the whole swap: the buzz persists.
  const held = run(2.4);
  assertNoPopOrSnap(held, hero, "buzz");
  for (const f of held) {
    assert.equal(SWAP_BEATS.has(f.beat), false, `buzz: no swap beat while the phone buzzes (got ${f.beat})`);
    assert.equal(lookOf(f.s), lookOf(hero), "buzz: the on-desk laptop keeps its look");
    assert.equal(f.s.swapActive, false);
  }
  assert.equal(held[held.length - 1].s.swapDeferred, true);
  // Read the message: putdown -> desk, then one clean under-desk swap.
  co.setPhoneState({ state: "laptop_ambient", posture: "laptop", unreadAgent: 0 });
  const after = run(3.2);
  assertNoPopOrSnap(after, held[held.length - 1].s, "buzz->desk");
  const firstSwap = after.findIndex(f => SWAP_BEATS.has(f.beat));
  assert.ok(firstSwap > 0 && after.slice(0, firstSwap).every(f => f.s.phoneMode !== "desk"), "the swap waited for the putdown");
  assert.equal(after[firstSwap].s.phoneMode, "desk", "the swap starts as the phone lands");
  assertCleanDive(after, "buzz->desk", hero);
  co.dispose();
});

test("session switch during a knock defers the swap; no on-desk pop or swap-in teleport when it ends", async () => {
  const { co, run, hero } = await makeSwapRig();
  co.triggerKnock({ nowMs: 1000 });
  assert.equal(co.getCoLeadState().knockKind, "knock-startle");
  const res = co.onSessionSwitch("sess-b", { nowMs: 1050 });
  assert.equal(res.swapped, false);
  assert.equal(res.swapDeferred, true);
  const frames = run(3.4);
  const knockFrames = frames.filter(f => f.s.knockActive);
  assert.ok(knockFrames.length > 50, "the awake knock (1.75 s) outlasts swapOutDuration (0.62 s)");
  for (const f of knockFrames) {
    assert.equal(lookOf(f.s), lookOf(hero), "knock: the on-desk laptop keeps its look");
    assert.equal(SWAP_BEATS.has(f.beat), false, `knock: no swap beat during the awake knock (got ${f.beat})`);
  }
  assertNoPopOrSnap(frames, hero, "knock");
  assertCleanDive(frames.slice(knockFrames.length), "knock", hero);
  co.dispose();
});

test("a knock or phone beat interrupting an active swap parks it without pop-in or snap", async () => {
  // Pre-trough: the old laptop is still visible; park, then dive afresh.
  {
    const { co, run, hero } = await makeSwapRig();
    assert.equal(co.onSessionSwitch("sess-b", { nowMs: 1000 }).swapped, true);
    const dive = run(0.25);
    assert.equal(dive[dive.length - 1].beat, "swap-out");
    co.triggerKnock({ nowMs: 1300 });
    const frames = run(3.4);
    assert.equal(frames[0].s.swapActive, false, "the knock parks the swap in the same frame");
    assert.equal(frames[0].s.swapDeferred, true);
    const knockFrames = frames.filter(f => f.s.knockActive);
    for (const f of knockFrames) {
      assert.equal(lookOf(f.s), lookOf(hero), "pre-trough knock: old look kept on the desk");
      assert.equal(SWAP_BEATS.has(f.beat), false, `pre-trough knock: swap frozen (got ${f.beat})`);
    }
    assertNoPopOrSnap(frames, dive[dive.length - 1].s, "pre-trough knock");
    assertCleanDive(frames.slice(knockFrames.length), "pre-trough knock", hero);
    co.dispose();
  }
  // Post-trough: the new look already swapped in below the desk; a phone buzz
  // cancels the heave and the laptop springs back up with no second swap.
  {
    const { co, run, hero } = await makeSwapRig();
    co.onSessionSwitch("sess-b", { nowMs: 1000 });
    const rise = run(0.75);
    const atCut = rise[rise.length - 1];
    assert.equal(atCut.beat, "swap-in");
    assert.notEqual(lookOf(atCut.s), lookOf(hero), "the new look arrived at the trough");
    const newLook = lookOf(atCut.s);
    co.setPhoneState({ state: "laptop_ambient", posture: "laptop", unreadAgent: 1 });
    const buzz = run(1.6);
    assert.equal(buzz[0].s.swapActive, false);
    assertNoPopOrSnap(buzz, atCut.s, "post-trough buzz");
    for (const f of buzz) assert.equal(SWAP_BEATS.has(f.beat), false, `post-trough buzz: no swap beat (got ${f.beat})`);
    assert.equal(lookOf(buzz[buzz.length - 1].s), newLook);
    assert.equal(buzz[buzz.length - 1].s.laptopHidden, false, "the laptop springs back into frame");
    co.setPhoneState({ state: "laptop_ambient", posture: "laptop", unreadAgent: 0 });
    const done = run(2);
    for (const f of done) assert.equal(SWAP_BEATS.has(f.beat), false, "no redundant swap once the phone is down");
    assert.equal(done[done.length - 1].s.swapDeferred, false);
    assert.equal(lookOf(done[done.length - 1].s), newLook);
    co.dispose();
  }
  // Initial load never swaps on its own.
  {
    const { co, run, hero } = await makeSwapRig();
    co.setPhoneState({ state: "laptop_ambient", posture: "laptop", unreadAgent: 1 });
    run(0.5);
    co.setPhoneState({ state: "laptop_ambient", posture: "laptop", unreadAgent: 0 });
    co.triggerKnock({ nowMs: 500 });
    const idle = run(3);
    for (const f of idle) assert.equal(SWAP_BEATS.has(f.beat), false, "no spurious swap without a session switch");
    assert.equal(lookOf(idle[idle.length - 1].s), lookOf(hero));
    co.dispose();
  }
});

test("prop review fixes: accent sync, single bounce light, stable metrics, guarded painters", async () => {
  const THREE = await loadThree();
  const { C } = loadModules();
  const M = C.vrmPropModels;
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  const strip = scene.getObjectByName("ws-colead-hinge-accent");
  // M1: the LED follows a goal accent change carried by updateVisuals.
  for (let i = 0; i < 5; i++) frame(props, { accentHex: "#5b9eff" });
  assert.equal(strip.material.color.getHex(), M.idleLedHex([0x5b, 0x9e, 0xff]));
  frame(props, { accentHex: "#fb7185" });
  assert.equal(strip.material.color.getHex(), M.idleLedHex([0xfb, 0x71, 0x85]), "LED tone synced to the goal accent");
  // ...and applyAccentVisuals updates the goal so the next frame keeps it.
  props.applyAccentVisuals("#34d399", false);
  frame(props, { accentHex: "#34d399" });
  assert.equal(strip.material.color.getHex(), M.idleLedHex([0x34, 0xd3, 0x99]));

  // M3: one metrics view and one stats object, refreshed in place.
  const a = props.getMetrics();
  const b = props.getMetrics();
  assert.equal(a, b, "getMetrics() reuses one object");
  assert.equal(a.propStats, b.propStats, "propStats is not re-wrapped");
  assert.equal(a.propStats.textures, 9, "texture count recorded at creation");
  const src = fs.readFileSync(path.join(ASSETS, "dashboard-companion-vrm-props.js"), "utf8");
  const body = src.slice(src.indexOf("function updateVisuals("), src.indexOf("function getLaptopObject("));
  assert.ok(body.length > 500);
  assert.doesNotMatch(body, /new [A-Z]|\{\s*\.\.\.|for \(const \w+ of \[|:\s*\{|=>/, "updateVisuals allocates nothing per frame");
  const metricsBody = src.slice(src.indexOf("function getMetrics("), src.indexOf("function dispose("));
  assert.doesNotMatch(metricsBody, /\{\s*\.\.\.|return \{/, "getMetrics returns the reused view");
  props.dispose();

  // M2: a light-only fallback (no models module) never stacks bounce lights.
  const saved = C.vrmPropModels;
  C.vrmPropModels = undefined;
  const scene2 = new THREE.Scene();
  const p2 = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene: scene2, camera });
  for (let i = 0; i < 5; i++) p2.layoutProp(FRAMING, camera, {});
  assert.equal(scene2.children.filter(c => c.isPointLight).length, 1, "one bounce light across rebuild attempts");
  p2.dispose();
  C.vrmPropModels = saved;

  // M4: painters require quadraticCurveTo (rounded paths) and degrade to null.
  const noQuad = loadModules({ quadratic: false }).C.vrmPropPaint;
  assert.equal(noQuad.makeLidTexture(THREE), null, "no quadraticCurveTo, no canvas texture");
  assert.equal(noQuad.makePhoneBackTexture(THREE), null);

  // Roam AABB union skips hidden props (the parked phone).
  const viewport = fs.readFileSync(path.join(ASSETS, "dashboard-companion-vrm-viewport.js"), "utf8");
  assert.ok(viewport.includes("if (p && p.visible !== false) roots.push(p);"));
});
