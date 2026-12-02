const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const assets = path.join(__dirname, "assets");
const generated = path.join(assets, "generated/companion-clip-v2.mjs");
const engineReady = fs.existsSync(generated) ? {} : { skip: process.env.WS_REQUIRE_FRONTEND_BUILD !== "1" };
const clipFile = path.join(assets, "companion/clip-std/motion/phone_check.clip2.json");

async function loadGrip() {
  const { THREE } = await import(path.join(assets, "companion-vrm-runtime.mjs"));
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

test("phone_check carries a left-wrist rot and elbow pole and evaluates", engineReady, async () => {
  const data = JSON.parse(fs.readFileSync(clipFile, "utf8"));
  const carry = data.steps.find(s => s[0] === "ik" && s[1] === "hand_l" && Array.isArray(s[2]) && s[2][0] === "rel");
  assert.ok(carry, "left hand carry step");
  assert.equal(carry[3].rot.length, 3);
  assert.ok(carry[3].rot.every(Number.isFinite));
  assert.equal(carry[3].pole[0], "rel");
  const engine = await import(generated);
  const read = (kind, ref) => kind === "std"
    ? fs.readFileSync(path.join(assets, "companion/clip-std", ref.slice(4) + ".clip2.json"), "utf8") : undefined;
  const asset = await engine.loadClipClosure("std:motion/phone_check", read);
  const playback = engine.createPlayback(engine.compileClosure(asset));
  assert.ok(playback);
});
