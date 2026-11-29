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

test("held handset clears the palm plane and lines both rails up with the grip in VRM 0.x and 1.0", async () => {
  const { THREE } = await import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href);
  const C = loadModules();
  const targets = C.vrmCoLeadPose.computeCoLeadTargets({ elapsed: 1.7, phoneHoldWeight: 1 });
  // Approximate normalized T-pose landmarks, in metres from the wrist.
  const fingers = {
    Thumb: [[0.003, -0.0084, 0.0133], [0.0324, -0.0101, 0.0386], [0.0512, -0.0109, 0.0533]],
    Index: [[0.0546, 0.0062, 0.0164], [0.0823, 0.0062, 0.0159], [0.0994, 0.0057, 0.0152]],
    Middle: [[0.0553, 0.0062, 0.0017], [0.0862, 0.0062, 0.0017], [0.1053, 0.0062, 0.0017]],
    Ring: [[0.0547, 0.0062, -0.0113], [0.0833, 0.0062, -0.0113], [0.0999, 0.0062, -0.0113]],
    Little: [[0.0509, 0.0062, -0.0243], [0.0771, 0.0062, -0.0243], [0.0922, 0.0062, -0.0243]]
  };
  const v = (x, y, z) => new THREE.Vector3(x, y, z);
  const outcomes = [];
  for (const sign of [1, -1]) {
    const rig = new THREE.Group();
    rig.position.set(0.10, 1.16, 0.22);
    // rotateVRM0 rotates the root by pi; the avatar conjugates normalized X/Z.
    rig.rotation.y = sign === -1 ? Math.PI : 0;
    const wrist = new THREE.Object3D();
    rig.add(wrist);
    const bones = { leftHand: wrist };
    const setTarget = (bone, name) => {
      const [x, y, z] = targets[name];
      bone.rotation.set(sign * x, y, sign * z);
    };
    setTarget(wrist, "leftHand");
    for (const [digit, joints] of Object.entries(fingers)) {
      const segments = digit === "Thumb" ? ["Metacarpal", "Proximal", "Distal"] : ["Proximal", "Intermediate", "Distal"];
      let parent = wrist;
      let prev = v(0, 0, 0);
      joints.forEach(([x, y, z], i) => {
        const rest = v(sign * x, y, sign * z);
        const name = `left${digit}${segments[i]}`;
        const bone = new THREE.Object3D();
        bone.position.copy(rest).sub(prev);
        setTarget(bone, name);
        parent.add(bone);
        bones[name] = bone;
        parent = bone;
        prev = rest;
      });
    }
    bones.head = new THREE.Object3D();
    bones.head.position.set(0.10 * sign, -0.22, -0.07 * sign);
    wrist.add(bones.head);

    const scene = new THREE.Scene();
    const camera = new THREE.PerspectiveCamera(26, 1.2, 0.1, 20);
    camera.position.set(0, 1.38, 1.85);
    const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
    props.layoutProp({ headY: 1.45, chestY: 1.18, targetY: 1.38 }, camera);
    const [, phone] = props.getPropObjects();
    const deskScale = phone.scale.x;
    const probe = C.vrmStudio.createPalmProbe(THREE, "left");
    assert.ok(C.vrmStudio.samplePalmProbe({ getNormalizedBoneNode: name => bones[name] }, probe));
    props.syncPhoneToHand(probe, 1);
    phone.updateMatrixWorld(true);
    const palm = {};
    assert.ok(C.vrmCoLeadPose.computePalmFrame(probe.wrist, probe.index, probe.middle, probe.little, "left", palm));
    const normal = v().copy(palm.palmZ);
    assert.ok(normal.dot(wrist.localToWorld(v(0, -1, 0)).sub(probe.wrist)) > 0.95, "normal points to the palm side");

    const surface = phone.getObjectByName("ws-colead-phone-body");
    let min = Infinity;
    for (const mesh of [surface, phone.getObjectByName("ws-colead-phone-camera")]) {
      const vertices = mesh.geometry.getAttribute("position");
      const p = v();
      for (let i = 0; i < vertices.count; i++) {
        mesh.localToWorld(p.fromBufferAttribute(vertices, i));
        min = Math.min(min, p.sub(palm.center).dot(normal));
      }
    }
    assert.ok(min > 0.70 * palm.width, `handset and camera clear the cuff/palm envelope (${min})`);
    assert.ok(props.getMetrics().palmGrip.screenFacing > 0.75, "screen faces the avatar");
    const local = name => phone.worldToLocal(bones[name].getWorldPosition(v()));
    const halfWidth = C.vrmPropModels.PHONE_DIMS.w * 0.5;
    for (const digit of ["Index", "Middle", "Ring", "Little"]) {
      const start = local(`left${digit}Proximal`);
      const tip = local(`left${digit}Distal`);
      assert.ok(tip.z > start.z + 0.10, `${digit} flexes away from the back of the hand`);
      assert.ok(tip.x < start.x && tip.x > halfWidth && tip.x - halfWidth < 0.06, `${digit} follows the outer rail`);
      assert.ok(Math.abs(tip.y) < 0.15, `${digit} stays below the top edge`);
    }
    const thumb = local("leftThumbDistal");
    assert.ok(Math.abs(thumb.x + halfWidth) < 0.025 && thumb.z < 0, "thumb supports the near rail from behind");
    outcomes.push({ center: phone.position.clone(), quaternion: phone.quaternion.clone(), scale: phone.scale.x });
    props.layoutProp({ headY: 1.45, chestY: 1.18, targetY: 1.38 }, new THREE.PerspectiveCamera(26, 0.8, 0.1, 20));
    props.syncPhoneToHand(probe, 1);
    assert.equal(phone.scale.x, outcomes.at(-1).scale, "the same hand fits the phone across viewport widths");
    props.layoutProp({ headY: 1.45, chestY: 1.18, targetY: 1.38 }, camera);
    props.syncPhoneToHand(null, 0);
    assert.equal(phone.scale.x, deskScale, "releasing restores the desk scale");
    props.dispose();
  }
  assert.ok(outcomes[0].center.distanceTo(outcomes[1].center) < 1e-9);
  assert.ok(outcomes[0].quaternion.angleTo(outcomes[1].quaternion) < 1e-7);
  assert.ok(Math.abs(outcomes[0].scale - outcomes[1].scale) < 1e-9);
});

test("module size budgets hold", () => {
  const pose = fs.statSync(path.join(ASSETS, "dashboard-companion-vrm-pose.js")).size;
  const props = fs.statSync(path.join(ASSETS, "dashboard-companion-vrm-props.js")).size;
  assert.ok(pose < 40960, `pose ${pose} B < 40960`);
  assert.ok(props <= 49152, `props ${props} B <= 49152`);
});
