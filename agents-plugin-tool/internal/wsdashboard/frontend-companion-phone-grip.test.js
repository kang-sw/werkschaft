const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const { readAssetSource } = require("./testdata/asset-source.cjs");
const vm = require("node:vm");

const assets = path.join(__dirname, "assets");
const generated = path.join(assets, "generated/companion-clip-v2.mjs");
const engineReady = fs.existsSync(generated) ? {} : { skip: process.env.WS_REQUIRE_FRONTEND_BUILD !== "1" };
const clipFile = path.join(assets, "companion/clip-std/motion/phone_check.clip2.json");

async function loadGrip() {
  const { THREE } = await import(pathToFileURL(path.join(assets, "companion-vrm-runtime.mjs")).href);
  const C = {};
  const file = path.join(assets, "dashboard-companion-vrm-props-models.js");
  vm.runInContext(fs.readFileSync(file, "utf8"), vm.createContext({ window: { WsCompanion: C } }), { filename: file });
  return { THREE, grip: C.vrmPropModels.createPhoneGrip(THREE) };
}

function frame(THREE, side) {
  const v = (x, y, z) => new THREE.Vector3(x, y, z);
  return {
    side, length: 0.09, width: 0.08,
    palmX: v(side === "right" ? -1 : 1, 0, 0), palmY: v(0, 1, 0), palmZ: v(0, 0, 1),
    center: v(0.1, 1.2, 0.2)
  };
}

test("shared phone grip mirrors palm_l onto palm_r and scales with the hand", async () => {
  const { THREE, grip } = await loadGrip();
  const L = { position: new THREE.Vector3(), quaternion: new THREE.Quaternion() };
  const R = { position: new THREE.Vector3(), quaternion: new THREE.Quaternion() };
  const sl = grip.solve(frame(THREE, "left"), 1, L);
  const sr = grip.solve(frame(THREE, "right"), 1, R);
  assert.equal(sl, sr);
  assert.ok(sl > 0);
  // Mirror about the palm center: across offset flips, along/lift match.
  const dl = L.position.clone().sub(new THREE.Vector3(0.1, 1.2, 0.2));
  const dr = R.position.clone().sub(new THREE.Vector3(0.1, 1.2, 0.2));
  const fl = frame(THREE, "left"), fr = frame(THREE, "right");
  assert.ok(Math.abs(dl.dot(fl.palmX) + dr.dot(fr.palmX)) < 1e-9);
  assert.ok(Math.abs(dl.y - dr.y) < 1e-9 && Math.abs(dl.z - dr.z) < 1e-9);
  assert.ok(dl.dot(fl.palmX) > 0, "left phone sits across the palm toward +palmX");
  // Calibration scale is applied; releasing returns control to the caller's rest scale.
  assert.ok(Math.abs(grip.solve(frame(THREE, "left"), 0.5, L) - sl * 0.5) < 1e-12);
});

test("phone_check reaches the phone grip with left-hand IK and leaves the right hand relaxed", engineReady, async () => {
  const data = JSON.parse(fs.readFileSync(clipFile, "utf8"));
  const reach = data.steps.find(s => s[0] === "ik" && s[1] === "hand_l");
  assert.ok(reach, "left hand reaches the phone");
  assert.deepEqual(reach[2], ["pos_of", "phone#grip"]);
  assert.ok(data.steps.some(s => s[0] === "ik_off" && s[1] === "hand_l"), "left hand releases after putdown");
  assert.equal(data.steps.some(s => s[0] === "bone" && /^(left|right)(UpperArm|LowerArm|Hand)$/.test(s[1])), false,
    "FK arm cues must not compete with IK");
  assert.equal(data.steps.some(s => s[0] === "ik" && s[1] === "hand_r"), false, "right hand must not arch over the phone");
  const engine = await import(pathToFileURL(generated).href);
  const read = (kind, ref) => kind === "std"
    ? fs.readFileSync(path.join(assets, "companion/clip-std", ref.slice(4) + ".clip2.json"), "utf8") : undefined;
  const asset = await engine.loadClipClosure("std:motion/phone_check", read);
  const playback = engine.createPlayback(engine.compileClosure(asset));
  assert.ok(playback);
});

test("clip rig fits the phone to the palm and restores its rest scale on release", engineReady, async () => {
  const engine = await import(pathToFileURL(generated).href);
  const { THREE } = await import(pathToFileURL(path.join(assets, "companion-vrm-runtime.mjs")).href);
  const C = { clamp: (x, min, max) => Math.max(min, Math.min(max, x)) };
  const context = vm.createContext({ window: { WsCompanion: C } });
  for (const name of ["vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-clip", "clip-v2", "vrm-clip-solvers", "vrm-clip-rig", "vrm-expr", "vrm-motion", "vrm-actuators", "vrm-avatar", "vrm-props-models"]) {
    const file = "dashboard-companion-" + name + ".js";
    vm.runInContext(readAssetSource("wsdashboard", file), context, { filename: file });
  }
  const scene = new THREE.Scene(), root = new THREE.Group();
  scene.add(root);
  const nodes = {};
  const bone = (name, parent, x, y, z) => {
    const node = new THREE.Bone();
    node.position.set(x, y, z);
    parent.add(node);
    nodes[name] = node;
    return node;
  };
  const hips = bone("hips", root, 0, 1, 0), chest = bone("chest", hips, 0, 0.25, 0);
  const upper = bone("leftUpperArm", chest, 0.2, 0, 0), lower = bone("leftLowerArm", upper, 0.25, 0, 0);
  const hand = bone("leftHand", lower, 0.25, 0, 0);
  bone("leftIndexProximal", hand, 0.08, 0, 0.02);
  bone("leftMiddleProximal", hand, 0.085, 0, 0);
  bone("leftLittleProximal", hand, 0.07, 0, -0.025);
  bone("head", chest, 0, 0.23, 0);
  const vrm = { scene: root, meta: { metaVersion: "1" }, humanoid: { humanBones: nodes, getNormalizedBoneNode: key => nodes[key] } };
  const phone = new THREE.Object3D();
  phone.name = "ws-colead-phone";
  phone.scale.setScalar(2);
  scene.add(phone);
  const rig = C.createClipRig(engine, { THREE, scene, vrm, getProps: () => [phone], phoneScale: () => 1 });
  rig.frame(() => [], { total: 0, dt: 0, scrub: true });
  const { host } = rig.authorFrame();
  scene.updateMatrixWorld(true);
  const target = { name: "phone", socket: "palm_l", transform: { position: [0, 0, 0], rotation: [0, 0, 0, 1] } };
  host.prop(target, 1, 1);
  assert.ok(Math.abs(phone.scale.x - 2) > 1e-3, "grip resizes the phone from the hand");
  assert.ok(phone.visible);
  host.prop({ ...target, socket: "desk#spot" }, 1, 0);
  assert.equal(phone.scale.x, 2, "release restores the rest scale");
  assert.equal(phone.visible, false);
  rig.dispose();
});
