const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { readAssetSource } = require("./asset-source.cjs");

// Laptop pull-out & working-posture direction variants (left / center / right):
// the non-repeating 3-bag, mirror symmetry, evalSwapBeat continuity for every
// direction, the dirDxMax clamp with the desk phone sliding along, and the
// (1 - swapWeight) fold that keeps the work-side slide from compounding with
// the swap path.

const DEG = Math.PI / 180;
const ASSETS = path.join(__dirname, "..", "assets");
const MODULES = ["vrm-fx", "vrm-studio", "vrm-motion", "vrm-actuators", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead"];

let runtimePromise = null;
function loadThree() {
  runtimePromise ||= import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href);
  return runtimePromise.then(rt => rt.THREE);
}

function loadModules(names = MODULES) {
  const win = { WsCompanion: {} };
  const globals = { window: win, performance: { now: () => 0 } };
  globals.document = { createElement: () => ({ width: 0, height: 0, getContext: () => null }) };
  globals.Path2D = class { constructor(d) { this.d = d; } };
  const ctx = vm.createContext(globals);
  for (const name of names) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(readAssetSource("wsdashboard", file), ctx, { filename: file });
  }
  return { C: win.WsCompanion, win };
}

const near = (a, b, eps, msg) => assert.ok(Math.abs(a - b) <= eps, `${msg}: ${a} vs ${b} (eps ${eps})`);

test("variants module registers once on WsCompanion and window, frozen", () => {
  const { C, win } = loadModules(["vrm-variants"]);
  const V = C.vrmVariants;
  assert.ok(V && Object.isFrozen(V));
  assert.equal(win.WsCompanionVrmVariants, V);
  assert.deepEqual(Array.from(V.VARIANTS), ["left", "center", "right"]);
  assert.equal(V.HERO_VARIANT, "center");
  assert.deepEqual(["left", "center", "right", "LEFT", " Right ", "up", null, 0, -1, 1, 0.2].map(V.normalizeVariant),
    ["left", "center", "right", "left", "right", null, null, "center", "left", "right", "center"]);
  assert.deepEqual(["left", "center", "right", "bogus"].map(V.variantDir), [-1, 0, 1, 0]);
  const src = fs.readFileSync(path.join(ASSETS, "dashboard-companion-vrm-variants.js"));
  assert.ok(src.length < 20 * 1024, `variants module stays under 20 KB (${src.length} B)`);
  assert.equal(/isVrm0|vrmVersion|metaVersion/.test(src.toString()), false, "no VRM-version branches in direction math");
});

test("3-bag shuffle: permutations, no adjacent duplicates over refills, deterministic per session, hero -> center", () => {
  const { C } = loadModules(["vrm-variants"]);
  const V = C.vrmVariants;
  // Every refill is a permutation whose head never equals the avoided variant.
  const out = [];
  for (let seed = 0; seed < 64; seed++) {
    for (let cycle = 0; cycle < 24; cycle++) {
      for (const avoid of V.VARIANTS) {
        const bag = V.shuffleBag(V.fnv1a("s" + seed), cycle, avoid, out);
        assert.equal(bag, out, "writes into the caller's array");
        assert.deepEqual([...bag].sort(), ["center", "left", "right"]);
        assert.notEqual(bag[0], avoid);
      }
    }
  }
  const draw = (key, n) => { const b = V.createDirectionBag(key); return Array.from({ length: n }, () => b.next()); };
  const counts = { left: 0, center: 0, right: 0 };
  for (const key of ["sess-hero", "sess-a", "sess-b", "7f3e", ""]) {
    const seq = draw(key, 48);
    assert.notEqual(seq[0], "center", `${key}: the first draw leaves the hero's center`);
    for (let i = 1; i < seq.length; i++) assert.notEqual(seq[i], seq[i - 1], `${key}: no repeat at draw ${i}`);
    for (let i = 0; i + 3 <= seq.length; i += 3) assert.deepEqual(seq.slice(i, i + 3).sort(), ["center", "left", "right"], `${key}: bag ${i / 3} holds all three`);
    assert.deepEqual(draw(key, 48), seq, `${key}: deterministic per session id`);
    for (const v of seq) counts[v]++;
  }
  assert.ok(counts.left === counts.center && counts.center === counts.right, "balanced over full bags");
  assert.notDeepEqual(draw("sess-a", 12), draw("sess-b", 12), "different sessions shuffle differently");

  // Override pins draws; clearing resumes without repeating the pinned side.
  const bag = V.createDirectionBag("sess-a");
  assert.equal(bag.setOverride("left"), "left");
  assert.deepEqual([bag.next(), bag.next(), bag.next()], ["left", "left", "left"]);
  assert.equal(bag.setOverride(null), null);
  let prev = "left";
  for (let i = 0; i < 31; i++) { const v = bag.next(); assert.notEqual(v, prev); prev = v; }
  // reset() re-seeds and keeps the avoid-last guarantee.
  bag.reset("sess-hero", "right");
  assert.notEqual(bag.next(), "right");
});

test("swap profiles and working deltas are exact sagittal mirrors (mirrorLR)", () => {
  const { C } = loadModules();
  const V = C.vrmVariants, Pose = C.vrmCoLeadPose;
  const L = V.swapProfile(-1), R = V.swapProfile(1), M = V.swapProfile(0);
  for (const k of ["dx", "ry", "rz", "yaw", "wiggle", "roll", "eye", "sweep", "settleYaw", "settleRoll"]) assert.equal(L[k], -R[k], `profile ${k} mirrors`);
  for (const k of ["dz", "rx", "nod", "tuck"]) assert.equal(L[k], R[k], `profile ${k} is shared`);
  for (const k of ["dx", "ry", "rz", "yaw", "roll", "eye", "sweep", "settleYaw"]) assert.equal(M[k] + 0, 0, `center ${k} is symmetric`);
  assert.ok(M.nod > 0 && M.tuck > 0 && M.rx > R.rx, "center adds the deep nod + forward tuck");

  const blank = () => {
    const t = {};
    for (const b of ["spine", "chest", "upperChest", "neck", "head", "leftUpperArm", "rightUpperArm"]) t[b] = [0, 0, 0];
    return t;
  };
  const pos = V.applyWorkingDirection(blank(), 0.8, 0.4), neg = V.applyWorkingDirection(blank(), -0.8, -0.4);
  for (const b of ["spine", "chest", "upperChest", "neck", "head"]) {
    // Array.from: mirrorLR builds its array in the vm realm.
    assert.deepEqual(Array.from(Pose.mirrorLR(...pos[b]), v => v + 0), Array.from(neg[b], v => v + 0), `${b} mirrors`);
    assert.equal(pos[b][0], 0, `${b} pitch untouched`);
  }
  assert.deepEqual(Array.from(Pose.mirrorLR(...pos.leftUpperArm), v => v + 0), Array.from(neg.rightUpperArm, v => v + 0), "arms swap sides under the mirror");
  near(pos.neck[1] + pos.head[1], 0.8 * 4 * DEG, 1e-12, "head yaw bias ~4 deg at full weight");
  assert.ok(pos.spine[1] > 0 && pos.spine[2] < 0, "right: torso yaws toward +X and leans into it");
  assert.equal(pos.leftUpperArm[1], pos.rightUpperArm[1], "symmetric upper-arm yaw bias");
  // Zero weight + zero sweep is a strict no-op.
  const z = V.applyWorkingDirection(blank(), 0, 0);
  for (const b of Object.keys(z)) assert.deepEqual(z[b], [0, 0, 0]);


});

function swapParams(over) {
  return {
    forcedSwapOut: false, forcedSwapIn: false, outDur: 0.62, inDur: 0.42, settleDur: 0.30, swapElapsed: 0,
    swapDir: 1, swapStartPose: { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 }, gx: 0, baseScale: 0.3, baseVisH: 0.5, ...over
  };
}



const FRAMING = { headY: 1.45, chestY: 1.18, bustSpan: 0.27, targetY: 1.38, headZ: 0, centerX: 0, cameraZ: 1.85 };

async function makeRig() {
  const THREE = await loadThree();
  const { C } = loadModules();
  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(26, 280 / 240, 0.1, 20);
  camera.position.set(0, 1.38, 1.85);
  camera.lookAt(0, 1.3, 0);
  camera.updateMatrixWorld(true);
  const co = C.createVrmCoLead({ THREE, scene, camera });
  co.layoutProp(FRAMING, camera);
  co.syncInitialSession("sess-hero");
  const phone = scene.getObjectByName("ws-colead-phone");
  let t = 0;
  const run = (seconds, ctx = {}) => {
    const frames = [];
    for (let i = 0; i < Math.round(seconds * 60); i++) {
      t += 1 / 60;
      const res = co.step({ dt: 1 / 60, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false, ...ctx });
      frames.push({ beat: res.beat, keyboardW: res.keyboardW, s: co.getCoLeadState(), phoneX: phone ? phone.position.x : NaN });
    }
    return frames;
  };
  return { C, co, run, phone };
}
const WORKING = { expression: "focused", rawPose: "typing" };
