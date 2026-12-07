const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

// Laptop pull-out & working-posture direction variants (left / center / right):
// the non-repeating 3-bag, mirror symmetry, evalSwapBeat continuity for every
// direction, the dirDxMax clamp with the desk phone sliding along, and the
// (1 - swapWeight) fold that keeps the work-side slide from compounding with
// the swap path.

const DEG = Math.PI / 180;
const ASSETS = path.join(__dirname, "..", "assets");
const MODULES = ["vrm-fx", "vrm-studio", "vrm-motion", "vrm-actuators", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead-state", "vrm-colead-frame", "vrm-colead"];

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
    vm.runInContext(fs.readFileSync(path.join(ASSETS, file), "utf8"), ctx, { filename: file });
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

  // Full computeCoLeadTargets: dirWeight deltas mirror left <-> right.
  const base = { elapsed: 1.3, typingWeight: 1, workingWeight: 1, headYaw: 0, headPitch: 0.1 };
  const t0 = Pose.computeCoLeadTargets({ ...base, dirWeight: 0 });
  const tp = Pose.computeCoLeadTargets({ ...base, dirWeight: 0.7 });
  const tn = Pose.computeCoLeadTargets({ ...base, dirWeight: -0.7 });
  const d = (t, b) => t[b].map((v, i) => v - t0[b][i]);
  for (const b of ["spine", "chest", "upperChest", "neck", "head"]) {
    const dp = d(tp, b), dn = d(tn, b);
    near(dn[0], dp[0], 1e-12, `${b} pitch delta`);
    near(dn[1], -dp[1], 1e-12, `${b} yaw delta mirrors`);
    near(dn[2], -dp[2], 1e-12, `${b} roll delta mirrors`);
  }
  const mp = Pose.mirrorLR(...d(tp, "leftUpperArm")), dn = d(tn, "rightUpperArm");
  for (let i = 0; i < 3; i++) near(dn[i], mp[i], 1e-12, "upper-arm delta mirrors across sides");
});

function swapParams(over) {
  return {
    forcedSwapOut: false, forcedSwapIn: false, outDur: 0.62, inDur: 0.42, settleDur: 0.30, swapElapsed: 0,
    swapDir: 1, swapStartPose: { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 }, gx: 0, baseScale: 0.3, baseVisH: 0.5, ...over
  };
}

test("evalSwapBeat is continuous for left / center / right and settles exactly at rest", () => {
  const { C } = loadModules();
  const Pose = C.vrmCoLeadPose, V = C.vrmVariants;
  const total = 0.62 + 0.42 + 0.30;
  const ANG = 0.6 * DEG; // per millisecond
  const keys = ["wantHeadYaw", "wantHeadPitch", "extraHeadRoll", "eyeYaw", "eyePitch"];
  for (const dir of [-1, 0, 1]) {
    const name = V.variantName(dir);
    let prev = null;
    for (let ms = 0; ms <= Math.round(total * 1000); ms++) {
      const r = Pose.evalSwapBeat(swapParams({ swapDir: dir, swapElapsed: ms / 1000 }));
      if (prev) {
        assert.ok(Math.abs(r.duck - prev.duck) < 0.03, `${name}: duck continuous at ${ms} ms`);
        assert.ok(Math.abs(r.reach - prev.reach) < 0.03, `${name}: reach continuous at ${ms} ms`);
        assert.ok(Math.abs(r.swapSweep - prev.swapSweep) < 0.02, `${name}: sweep continuous at ${ms} ms`);
        for (const k of ["dx", "dy", "dz"]) assert.ok(Math.abs(r.targetOffset[k] - prev.targetOffset[k]) < 0.01, `${name}: ${k} continuous at ${ms} ms`);
        for (const k of ["rx", "ry", "rz"]) assert.ok(Math.abs(r.targetOffset[k] - prev.targetOffset[k]) < ANG, `${name}: ${k} continuous at ${ms} ms`);
        for (const k of keys) assert.ok(Math.abs(r[k] - prev[k]) < ANG, `${name}: ${k} continuous at ${ms} ms (${r.swapStage})`);
      }
      prev = r;
    }
    for (const k of Object.keys(prev.targetOffset)) near(prev.targetOffset[k], 0, 1e-9, `${name}: ends at rest (${k})`);
    near(prev.duck, 0, 1e-3, `${name}: duck back to rest`);
    near(prev.swapSweep, 0, 0, `${name}: sweep back to rest`);

    // Dive and heave stay on the variant's side; center stays on the midline.
    const trough = Pose.evalSwapBeat(swapParams({ swapDir: dir, swapElapsed: 0.62 * 0.56 }));
    const heave = Pose.evalSwapBeat(swapParams({ swapDir: dir, forcedSwapIn: true }));
    for (const r of [trough, heave]) {
      if (dir === 0) {
        near(r.targetOffset.dx, 0, 1e-12, "center dx");
        near(r.wantHeadYaw, 0, 1e-12, "center head yaw");
        near(r.swapSweep, 0, 1e-12, "center sweep");
      } else {
        assert.equal(Math.sign(r.targetOffset.dx), dir, `${name}: laptop on its side (${r.swapStage})`);
        assert.equal(Math.sign(r.wantHeadYaw), dir, `${name}: head turns toward the side (${r.swapStage})`);
        assert.equal(Math.sign(r.swapSweep), dir, `${name}: arms/torso sweep toward the side (${r.swapStage})`);
      }
    }
    near(trough.targetOffset.dy, -0.5 * 0.48, 1e-9, `${name}: trough depth`);
    assert.ok(trough.duck > 0.98 && trough.reach > 0.95, `${name}: deep dive`);
    // Lively arc: the heave rises faster than it slides back in.
    if (dir !== 0) {
      const riseFrac = 1 - heave.targetOffset.dy / trough.targetOffset.dy;
      const slideFrac = 1 - heave.targetOffset.dx / (dir * 0.23 * 0.3);
      assert.ok(riseFrac > slideFrac + 0.3, `${name}: arc (rise ${riseFrac.toFixed(2)} vs slide ${slideFrac.toFixed(2)})`);
    }
  }
  // Center's dive is the deepest symmetric nod.
  const c = Pose.evalSwapBeat(swapParams({ swapDir: 0, swapElapsed: 0.62 * 0.56 }));
  const r = Pose.evalSwapBeat(swapParams({ swapDir: 1, swapElapsed: 0.62 * 0.56 }));
  assert.ok(c.wantHeadPitch > r.wantHeadPitch && c.duck > r.duck, "center nods deeper and tucks forward");
});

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

test("desk contact survives pauses and fades through other arm postures", async () => {
  const { co, run } = await makeRig();
  const idle = { disableIdleRoam: true };
  co.setCoLeadBeat("typing");
  assert.ok(run(1, idle).every(f => f.keyboardW === 1));
  co.setCoLeadBeat("auto");
  const reading = run(2.8, idle);
  assert.ok(reading.some(f => f.beat === "reading"));
  assert.ok(reading.every(f => f.keyboardW === 1));
  for (const beat of ["reading-left", "reading-right", "glance-up"]) {
    co.setCoLeadBeat(beat);
    assert.ok(run(0.5, idle).every(f => f.keyboardW === 1), beat);
  }
  co.setCoLeadBeat("auto");
  const working = run(6, { ...idle, ...WORKING });
  assert.ok(working.some(f => f.beat === "working-read"));
  assert.ok(working.every(f => f.keyboardW === 1));

  for (const beat of ["phone-pickup", "annoyed-tap", "sleepy", "dizzy", "wakeup-jolt", "swap-out", "bleed"]) {
    co.setCoLeadBeat(beat);
    const departure = run(0.4, idle);
    assert.ok(departure[0].keyboardW > 0.8, beat);
    assert.ok(departure.at(-1).keyboardW < 0.1, beat);
    co.abortBreakout("test");
    co.setCoLeadBeat("typing");
    const returning = run(0.6, idle);
    assert.ok(returning[0].keyboardW < 0.3, beat);
    assert.ok(returning.at(-1).keyboardW > 0.99, beat);
  }

  // Gentle awake knock is a head/eye reaction only: hands stay on the keyboard.
  co.setCoLeadBeat("knock-startle");
  assert.ok(run(0.4, idle).every(f => f.keyboardW > 0.99), "knock-startle");
  co.abortBreakout("test");
});

test("hero starts centered and keeps center through its first working spell; later edges draw from the bag", async () => {
  const { co, run } = await makeRig();
  let st = co.getCoLeadState();
  assert.deepEqual([st.workingDir, st.swapDir, st.workingDirOverride], ["center", 0, null]);
  run(1.5, WORKING);
  st = co.getCoLeadState();
  assert.equal(st.workingDir, "center", "hero seed 0 maps to center");
  near(st.liveLaptopOffsetX, 0, 1e-4, "centered laptop");
  const seen = [st.workingDir];
  for (let i = 0; i < 9; i++) {
    run(0.6);
    const before = co.getCoLeadState().workingDir;
    const frames = run(1.2, WORKING);
    const dirs = new Set(frames.map(f => f.s.workingDir));
    assert.equal(dirs.size, 1, "drawn once at the idle->working edge, never per frame");
    const now = frames[frames.length - 1].s.workingDir;
    assert.notEqual(now, before, `edge ${i}: no repeat`);
    seen.push(now);
  }
  assert.deepEqual([...new Set(seen)].sort(), ["center", "left", "right"]);
  co.dispose();
});

test("variants are swap-only: working/idle/transitions carry zero direction weight and identical motion across sides; swap troughs differ", async () => {
  const { C, co, run } = await makeRig();
  const V = C.vrmVariants;
  assert.ok(co.getCoLeadState().dirDxMax > 0, "room to slide");
  // idle -> working -> idle per side: zero variant weight/offset in every frame, identical laptop motion across sides.
  const cycle = side => {
    co.setWorkingDirOverride(side);
    const pull = run(3.5, WORKING);
    const stow = run(4);
    return [...pull, ...stow];
  };
  const center = cycle("center"), right = cycle("right"), left = cycle("left");
  for (const fr of [...center, ...right, ...left]) {
    assert.equal(fr.s.dirWeight, 0, "zero variant weight outside swap");
    assert.equal(fr.s.laptopDirDx, 0, "zero variant dx outside swap");
  }
  const n = Math.min(center.length, right.length, left.length);
  for (let i = Math.floor(n / 3); i < n; i++) {
    if (center[i].beat.startsWith("swap") || right[i].beat.startsWith("swap") || left[i].beat.startsWith("swap")) continue;
    near(right[i].s.liveLaptopOffsetX, center[i].s.liveLaptopOffsetX, 1e-3, "no sideways twitch on idle<->working");
    near(left[i].s.liveLaptopOffsetX, center[i].s.liveLaptopOffsetX, 1e-3, "no sideways twitch on idle<->working");
  }
  const last = [center, right, left].map(f => f[f.length - 1].s);
  for (const s of last) near(s.liveLaptopOffsetX, 0, 5e-4, "steady idle laptop centered");
  assert.ok(V.swapProfile(-1).dx < 0 && V.swapProfile(1).dx > 0 && V.swapProfile(0).dx === 0, "swap profiles differ per side");
  assert.equal(V.swapProfile(1).dx, -V.swapProfile(-1).dx, "mirrored swap troughs");
  // Layout clamp math: lid half + slide and phone edge + slide both stay inside the visible half-width.
  near(V.laptopDirDxMax(1, 0.6, 0.9), Math.min(1 - 0.6, 1 - 0.9), 1e-12, "min of lid and phone room");
  assert.equal(V.laptopDirDxMax(0.5, 0.6, 0.4), 0, "never negative");
  const o = V.laptopDirOffset(1, 10, 0.05, {});
  assert.deepEqual([o.dx, o.ry], [0.05, 8 * DEG], "dx clamped to dirDxMax, ry ~8 deg toward the side");
  const o2 = V.laptopDirOffset(-1, 10, 0.05, o);
  assert.equal(o2, o, "writes into out (no allocation)");
  assert.deepEqual([o.dx, o.ry], [-0.05, -8 * DEG]);
  // A runtime calibration change refreshes the limit without a relayout.
  const before = co.getCoLeadState().dirDxMax;
  co.setCalibration({ props: { laptop: { offset: [2, 0, 0] } } });
  assert.equal(co.getCoLeadState().dirDxMax, 0, "a lid pushed off-frame leaves no slide room");
  co.setCalibration({});
  assert.equal(co.getCoLeadState().dirDxMax, before, "reset calibration restores the limit");
  co.dispose();
});

test("(1 - swapWeight) fold: the work-side slide never compounds with the swap path and the hand-off never jumps", async () => {
  const { C, co, run } = await makeRig();
  const V = C.vrmVariants;
  co.setWorkingDirOverride("right");
  run(1.0, WORKING);
  run(0.4);
  const settled = run(2.0, WORKING);
  const pre = settled[settled.length - 1].s;
  assert.equal(pre.workingDir, "right");
  near(pre.liveLaptopOffsetX, 0, 5e-4, "steady working: laptop centered");
  assert.equal(pre.laptopDirDx, 0);
  co.onSessionSwitch("sess-b", { nowMs: 9000 });
  // Swap (~1.34 s) plus the damped return of workingWeight -> dirWeight.
  const frames = run(3.4, WORKING);
  let prevX = pre.liveLaptopOffsetX;
  for (const f of frames) {
    assert.ok(Math.abs(f.s.liveLaptopOffsetX - prevX) < 0.02, `no lateral pop (${f.beat}: ${prevX} -> ${f.s.liveLaptopOffsetX})`);
    prevX = f.s.liveLaptopOffsetX;
  }
  const troughFrame = frames.find(f => f.beat === "swap-out" && f.s.duckWeight > 0.97);
  assert.ok(troughFrame, "reached the trough");
  // Trough dx is the profile's alone (+/- the rummage wiggle), not profile + slide.
  assert.ok(troughFrame.s.liveLaptopOffsetX > 0.01, "right swap trough dives below-right");
  assert.ok(V.swapProfile(-1).dx < 0 && V.swapProfile(0).dx === 0, "swap profiles keep left/center/right");
  const end = frames[frames.length - 1].s;
  assert.equal(end.swapActive, false);
  near(end.liveLaptopOffsetX, 0, 2e-3, "centered again after the swap settles");
  assert.equal(end.dirWeight, 0);
  // Unit view of the fold: full swap weight zeroes the slide.
  assert.equal(V.laptopDirOffset(1 * (1 - 1), 0.3, 1, {}).dx, 0);
  co.dispose();
});
