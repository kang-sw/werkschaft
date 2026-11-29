const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

// (1778) visual polish: phone_hold off-hand clearance, grounded desk phone, and
// livelier typing/working shoulders + head, all bounded and jitter-free.

const DEG = Math.PI / 180;
const ASSETS = path.join(__dirname, "..", "assets");
const MODULES = ["vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props", "vrm-variants", "vrm-pose", "vrm-colead"];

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
  return win.WsCompanion;
}

const num = a => Array.from(a, v => v + 0);

test("phone_hold off-hand floats outward/forward of the torso; phone-typing arm is untouched", () => {
  const P = loadModules(["vrm-variants", "vrm-pose"]).vrmCoLeadPose;
  const at = over => P.computeCoLeadTargets({ elapsed: 1.7, ...over });
  const idle = at({});
  const hold = at({ phoneHoldWeight: 1 });
  // Tight baseline was z ~ 1.27 (uDrop 1.22 + 0.05): the rest arm must clear it clearly.
  assert.ok(hold.rightUpperArm[2] < 1.27 - 0.12, `off-hand z ${hold.rightUpperArm[2]} must sit well outside the 1.27 hug`);
  assert.ok(hold.rightUpperArm[2] > 0.95, `off-hand z ${hold.rightUpperArm[2]} stays a relaxed arm, not raised`);
  assert.ok(hold.rightUpperArm[1] > idle.rightUpperArm[1], "off-hand sits further forward than idle");
  assert.ok(hold.rightShoulder[2] < idle.rightShoulder[2], "right shoulder lifts a touch for clearance");
  // Blend is continuous in phoneHoldWeight.
  let prev = at({ phoneHoldWeight: 0 }).rightUpperArm[2];
  for (let w = 0.05; w <= 1.0001; w += 0.05) {
    const z = at({ phoneHoldWeight: w }).rightUpperArm[2];
    assert.ok(Math.abs(z - prev) < 0.03, `smooth blend at w=${w.toFixed(2)}`);
    prev = z;
  }
  // phone-typing keeps the pre-change right-arm math: 0.85 * rUpperType + 0.15 * (old tight base).
  const t = 1.7;
  const typ = at({ phoneHoldWeight: 1, phoneTypingWeight: 1 });
  const oldBase = [-0.17 * 0.55 + 0, 0.12 * 0.65, 1.22 + Math.sin(t * 1.42) * 0.008 + 0.05];
  const thumb = Math.sin(t * 10.5) * 0.022;
  const type = [-0.03 - thumb * 0.35, 0.53, 1.48];
  for (let i = 0; i < 3; i++) {
    const want = oldBase[i] * 0.15 + type[i] * 0.85;
    assert.ok(Math.abs(typ.rightUpperArm[i] - want) < 1e-9, `typing arm axis ${i}: ${typ.rightUpperArm[i]} vs ${want}`);
  }
  const rest = at({ phoneHoldWeight: 1, phoneTypingWeight: 0 });
  assert.ok(rest.rightUpperArm[2] < typ.rightUpperArm[2], "resting off-hand hangs lower than the typing reach");
});

test("typing/working shoulders, chest and head are livelier but bounded and smooth", () => {
  const P = loadModules(["vrm-variants", "vrm-pose"]).vrmCoLeadPose;
  const run = over => {
    const out = [];
    for (let i = 0; i < 60 * 24; i++) out.push(P.computeCoLeadTargets({ elapsed: i / 60, typingWeight: 1, workingWeight: 1, ...over }));
    return out;
  };
  const span = (frames, bone, axis) => {
    const v = frames.map(f => f[bone][axis]);
    return Math.max(...v) - Math.min(...v);
  };
  const maxStep = (frames, bone, axis) => {
    let m = 0;
    for (let i = 1; i < frames.length; i++) m = Math.max(m, Math.abs(frames[i][bone][axis] - frames[i - 1][bone][axis]));
    return m;
  };
  const w = run({});
  const idle = run({ typingWeight: 0, workingWeight: 0 });
  // Previously: shoulder x/z swing ~0.012 rad p2p, cranium yaw ~0.024, all under 1 degree.
  for (const [bone, axis, lo, hi] of [
    ["leftShoulder", 0, 0.018, 0.08], ["leftShoulder", 2, 0.030, 0.10],
    ["rightShoulder", 0, 0.018, 0.08], ["rightShoulder", 2, 0.030, 0.10],
    ["head", 1, 0.045, 0.16], ["head", 0, 0.020, 0.10], ["head", 2, 0.040, 0.14],
    ["upperChest", 1, 0.004, 0.06]
  ]) {
    const s = span(w, bone, axis);
    assert.ok(s >= lo && s <= hi, `${bone}[${axis}] p2p ${s.toFixed(4)} rad within [${lo}, ${hi}]`);
  }
  assert.ok(span(w, "head", 1) > span(idle, "head", 1) * 2, "typing head yaw swings clearly more than idle");
  // Never a visible per-frame pop (<= 0.35 deg per 60 Hz frame on any lively bone axis).
  for (const [bone, axis] of [["leftShoulder", 0], ["leftShoulder", 2], ["rightShoulder", 2], ["head", 0], ["head", 1], ["head", 2], ["upperChest", 1]]) {
    assert.ok(maxStep(w, bone, axis) < 0.35 * DEG, `${bone}[${axis}] max frame step ${(maxStep(w, bone, axis) / DEG).toFixed(3)} deg`);
  }
  // The head motion fades out on glance-up and never exceeds natural limits (< 6 deg peak yaw/pitch).
  const glance = run({ glanceWeight: 1 });
  assert.ok(span(glance, "head", 1) < span(w, "head", 1) * 0.6, "glance-up suppresses reading sway");
  for (const f of w) {
    assert.ok(Math.abs(f.head[1]) < 6 * DEG && Math.abs(f.head[0]) < 8 * DEG, "head within natural bounds");
  }
  // Monotonic-phase contract: supplied accumulators drive motion; no hidden elapsed-time dependence.
  const phased = e => P.computeCoLeadTargets({ elapsed: e, typingWeight: 1, workingWeight: 1, phases: { typing: 3.1, idleRoll: 0.9, breath: 0.4, sway: 0.2 } });
  assert.deepEqual(num(phased(1).head), num(phased(50).head));
});

test("desk phone rests on the laptop chassis/desk plane, below the lid and still in the bust frame", async () => {
  const rt = await import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href);
  const THREE = rt.THREE;
  const C = loadModules();
  const FRAMING = { headY: 1.45, chestY: 1.18, bustSpan: 0.27, targetY: 1.38, headZ: 0, centerX: 0, cameraZ: 1.85 };
  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(26, 280 / 240, 0.1, 20);
  camera.position.set(0, 1.38, 1.85);
  camera.lookAt(0, 1.3, 0);
  camera.updateMatrixWorld(true);
  const co = C.createVrmCoLead({ THREE, scene, camera });
  co.layoutProp(FRAMING, camera);
  co.syncInitialSession("sess-hero");
  const [laptop, phone] = co.getPropObjects();
  const s = laptop.scale.x; // lidScale * calibration
  const lidTopY = laptop.position.y + 0.316 * s * Math.cos(11 * DEG);
  const hingeY = laptop.position.y - 0.317 * s * Math.cos(11 * DEG);
  // Frame bottom from the camera ray at the laptop plane.
  const dToCam = camera.position.z - laptop.position.z;
  const halfH = dToCam * Math.tan(13 * DEG);
  const frameBottomY = 1.38 - halfH;
  let t = 0;
  const settle = beat => {
    co.setCoLeadBeat(beat);
    for (let i = 0; i < 150; i++) {
      t += 1 / 60;
      co.step({ dt: 1 / 60, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
    }
    return { y: phone.position.y, x: phone.position.x, rx: phone.rotation.x, visible: phone.visible };
  };
  for (const beat of ["phone-buzz", "phone-facedown-merong"]) {
    const p = settle(beat);
    assert.equal(p.visible, true, `${beat}: desk phone is shown`);
    // Not hovering at the lid top (the old lidTopY - 0.03 s): the whole phone sits below the lid top edge.
    const half = 0.2 * s; // phone half-height (body 0.4 * scale)
    assert.ok(p.y + half * Math.cos(32 * DEG) <= lidTopY + 1e-6, `${beat}: phone top ${(p.y + half).toFixed(4)} never above lid top ${lidTopY.toFixed(4)}`);
    assert.ok(p.y < lidTopY - 0.07 * s, `${beat}: phone y ${p.y.toFixed(4)} clearly below the old floating spot ${(lidTopY - 0.03 * s).toFixed(4)}`);
    // Grounded: the phone's base reaches the frame-bottom edge where the cropped chassis/desk plane continues,
    // and it is never raised off that line (centre within half a body of the frame bottom).
    assert.ok(p.y - half * Math.cos(32 * DEG) <= frameBottomY + 0.02 * s, `${beat}: phone base ${(p.y - half).toFixed(4)} sits on the frame-bottom desk line ${frameBottomY.toFixed(4)}`);
    // Never sunk below the chassis/hinge plane, and still readable: > 60% of the body inside the bust frame.
    assert.ok(p.y >= hingeY, `${beat}: phone y ${p.y.toFixed(4)} not below chassis plane ${hingeY.toFixed(4)}`);
    const visible = (p.y + half - frameBottomY) / (2 * half);
    assert.ok(visible > 0.6 && visible <= 1, `${beat}: ${(visible * 100).toFixed(0)}% of the phone stays visible`);
  }
  co.dispose();
});

test("module size budgets hold", () => {
  const pose = fs.statSync(path.join(ASSETS, "dashboard-companion-vrm-pose.js")).size;
  const props = fs.statSync(path.join(ASSETS, "dashboard-companion-vrm-props.js")).size;
  assert.ok(pose < 40960, `pose ${pose} B < 40960`);
  assert.ok(props <= 49152, `props ${props} B <= 49152`);
});
