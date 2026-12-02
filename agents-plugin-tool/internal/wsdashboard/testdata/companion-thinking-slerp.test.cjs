const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

// Hotfix (1869)=a: passive thinking no longer lifts the arm for `coffee`, and the live
// VRM follower damps mixer output as a shortest-arc quaternion (no +-90deg Y Euler flip).

const ASSETS = path.join(__dirname, "..", "assets");
const DEG = Math.PI / 180;

function loadModules(names) {
  const win = { WsCompanion: {} };
  const ctx = vm.createContext({ window: win, URLSearchParams, AbortController, performance: { now: () => 1000 } });
  for (const name of names) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(fs.readFileSync(path.join(ASSETS, file), "utf8"), ctx, { filename: file });
  }
  return win.WsCompanion;
}

test("passive thinking emits no gesture while explicit coffee still resolves std:motion/coffee", () => {
  const C = loadModules(["builtins", "packs", "focus", "compositor", "scenarios"]);
  const thinking = C.timing().passive.thinking;
  assert.equal(thinking.gesture, undefined);
  assert.equal(thinking.gaze, "up");
  assert.equal(thinking.fx, "ponder");

  const V2 = loadModules(["clip-v2"]).clipV2;
  assert.ok(V2.motionKeys.includes("coffee"));
  const entries = V2.catalog({});
  assert.equal(V2.selection({}, entries, "coffee", ""), null); // arm clips gated in live default
  V2.allowStockArmClips = true;
  const picked = V2.selection({}, entries, "coffee", "");
  assert.equal(picked.ref, "std:motion/coffee");
  assert.equal(picked.kind, "clip-v2");
});

let threePromise;
const loadThree = () => (threePromise ||= import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href).then(rt => rt.THREE));

function angle(a, b) {
  return 2 * Math.acos(Math.min(1, Math.abs(a.dot(b))));
}

for (const vrm0 of [false, true]) {
  for (const withClip of [false, true]) {
    test(`leftLowerArm crosses -90deg Y without a long-way swing (vrm0=${vrm0}, clip=${withClip})`, async () => {
      const THREE = await loadThree();
      const C = loadModules(["vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-expr", "vrm-avatar"]);
      const nodes = new Map();
      const node = name => nodes.get(name) || nodes.set(name, new THREE.Object3D()).get(name);
      const state = {
        vrm: { humanoid: { getNormalizedBoneNode: node } },
        lookTarget: new THREE.Object3D(), runtime: { THREE }
      };
      const avatar = C.vrmAvatar.create({ state });
      avatar.setVrm0(vrm0);
      const quat = (x, y, z) => new THREE.Quaternion().setFromEuler(new THREE.Euler(x * DEG, y * DEG, z * DEG, "XYZ"));
      const A = quat(10, -85, 8), B = quat(10, -98.6, 8);
      const other = quat(5, 20, -5);
      const dt = 1 / 60;
      const build = q => {
        const m = new Map([["leftLowerArm", q.toArray()]]);
        if (withClip) m.set("rightUpperArm", other.toArray());
        return m;
      };
      for (const [from, to] of [[A, B], [B, A]]) {
        avatar.disposeVrmState();
        avatar.followPose(null, dt, build(from)); // first frame snaps
        assert.ok(angle(node("leftLowerArm").quaternion, from) < 1e-6);
        let prevDist = angle(node("leftLowerArm").quaternion, to);
        let prevQ = node("leftLowerArm").quaternion.clone();
        for (let i = 0; i < 90; i++) {
          avatar.followPose(null, dt, build(to));
          const q = node("leftLowerArm").quaternion;
          const dist = angle(q, to);
          assert.ok(dist <= prevDist + 1e-9, `step ${i}: distance grew ${prevDist} -> ${dist}`);
          assert.ok(angle(q, prevQ) < 5 * DEG, `step ${i}: jump ${angle(q, prevQ) / DEG}deg`);
          assert.ok(Math.abs(q.length() - 1) < 1e-6);
          prevDist = dist;
          prevQ = q.clone();
        }
        assert.ok(prevDist < 0.5 * DEG);
        if (withClip) assert.ok(angle(node("rightUpperArm").quaternion, other) < 1e-6);
      }
    });
  }
}

test("procedural (non-mixer) follow keeps the VRM 0.x sign contract", async () => {
  const THREE = await loadThree();
  const C = loadModules(["vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-expr", "vrm-avatar"]);
  for (const vrm0 of [false, true]) {
    const bone = new THREE.Object3D();
    const state = {
      vrm: { humanoid: { getNormalizedBoneNode: n => (n === "leftUpperArm" ? bone : null) } },
      lookTarget: new THREE.Object3D(), runtime: { THREE }
    };
    const avatar = C.vrmAvatar.create({ state });
    avatar.setVrm0(vrm0);
    avatar.followPose({ leftUpperArm: [0.2, 0.3, 0.4] }, 1 / 60);
    const s = vrm0 ? -1 : 1;
    assert.ok(Math.abs(bone.rotation.x - s * 0.2) < 1e-9);
    assert.ok(Math.abs(bone.rotation.y - 0.3) < 1e-9);
    assert.ok(Math.abs(bone.rotation.z - s * 0.4) < 1e-9);
  }
});
