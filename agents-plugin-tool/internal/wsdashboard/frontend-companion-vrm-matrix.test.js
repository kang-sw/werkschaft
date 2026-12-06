const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

test("prop anchors follow local, ancestor and reparent mutations without visiting meshes", async () => {
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  const C = {};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-vrm-props-math.js"), "utf8"),
    { window: { WsCompanion: C } });
  const math = C.vrmCoLeadPropsMath;
  const root = new THREE.Group(), parent = new THREE.Group(), other = new THREE.Group();
  root.add(parent, other);
  parent.position.set(2, 3, 4);
  other.position.set(-4, 2, 1);
  const prop = new THREE.Group(), mesh = new THREE.Object3D();
  parent.add(prop);
  prop.add(mesh);
  let descendantVisits = 0;
  mesh.updateMatrixWorld = mesh.updateWorldMatrix = () => { descendantVisits++; };
  const local = new THREE.Vector3(), expected = new THREE.Vector3();
  function check() {
    for (const [id, anchor, offset] of [
      ["laptop", "keyboard", [0, math.KEYBOARD_Y, math.KEYBOARD_Z]],
      ["laptop", "origin", [0, 0, -0.02]],
      ["smartphone", "screen", [0, 0, 0.016]],
      ["smartphone", "origin", [0, 0, 0]]
    ]) {
      // Independent FK oracle: compose each local transform, without world caches.
      expected.fromArray(offset);
      for (let node = prop; node; node = node.parent) {
        expected.multiply(node.scale).applyQuaternion(node.quaternion).add(node.position);
      }
      const actual = math.getPropAnchorWorld(THREE, prop, prop, 1, null, id, anchor, local);
      assert.ok(actual.distanceTo(expected) < 1e-10, id + ":" + anchor);
    }
  }
  check();
  prop.position.set(0.3, -0.2, 0.4); check();
  prop.rotation.set(0.2, 0.7, -0.3); prop.scale.set(2, 0.8, 1.2); check();
  parent.position.x += 4; parent.rotation.z = 0.8; root.rotation.y = -0.4; check();
  other.add(prop); check();
  other.rotation.x = 0.6; prop.position.y += 1; check();
  assert.equal(descendantVisits, 0, "anchor reads must not walk prop descendants");
});

test("auto-updated Object3D still propagates updateMatrixWorld(false)", async () => {
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  const root = new THREE.Group(), child = new THREE.Object3D();
  root.add(child);
  root.updateMatrixWorld(true);
  let calls = 0;
  const update = child.updateMatrixWorld;
  child.updateMatrixWorld = function(force) {
    calls++;
    assert.equal(force, true, "updateMatrix marks the auto-updated root dirty again");
    return update.call(this, force);
  };
  root.updateMatrixWorld(false);
  assert.equal(calls, 1);
});

test("standalone arm solvers follow mutable ancestors without refreshing finger descendants", async () => {
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  const C = {};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-vrm-clip-solvers.js"), "utf8"),
    { window: { WsCompanion: C } });
  const root = new THREE.Group(), other = new THREE.Group();
  const nodes = {};
  function bone(name, parent, x, y, z) {
    const node = nodes[name] = new THREE.Object3D();
    node.position.set(x, y, z);
    parent.add(node);
    return node;
  }
  const hips = bone("hips", root, 0, 0.8, 0);
  const chest = bone("chest", hips, 0, 0.2, 0);
  const upper = bone("rightUpperArm", chest, 0.2, 0, 0);
  const lower = bone("rightLowerArm", upper, 0.3, 0, 0);
  const hand = bone("rightHand", lower, 0.3, 0, 0);
  const finger = new THREE.Object3D();
  hand.add(finger);
  let fingerVisits = 0;
  const fingerUpdate = finger.updateWorldMatrix;
  finger.updateWorldMatrix = function(...args) { fingerVisits++; return fingerUpdate.apply(this, args); };
  const solver = C.createClipWorldSolvers(THREE,
    { scene: root, humanoid: { getNormalizedBoneNode: name => nodes[name] } }, new THREE.Quaternion());
  const target = new THREE.Vector3(), actual = new THREE.Vector3();
  for (const mode of ["ik", "desk_lock"]) {
    for (let i = 0; i < 4; i++) {
      upper.quaternion.identity(); lower.quaternion.identity(); hand.quaternion.identity();
      root.position.set(i * 0.1, i * -0.03, 0.1);
      root.rotation.set(i * 0.06, i * 0.1, -i * 0.04);
      if (i === 3) { other.position.set(-0.2, 0.1, 0.3); other.add(root); }
      // Independent local-to-world FK, avoiding a preparatory matrix refresh.
      target.set(0.5, 1.15, 0.15);
      for (let node = root; node; node = node.parent)
        target.multiply(node.scale).applyQuaternion(node.quaternion).add(node.position);
      solver.arm({ effector: "hand_r", solver: mode, pinned: true, point: target.toArray() }, 1);
      hand.getWorldPosition(actual);
      assert.ok(actual.distanceTo(target) < 1e-5, mode + ":" + i + " residual=" + actual.distanceTo(target));
    }
    if (mode === "ik") assert.equal(fingerVisits, 0, "joint writes must not walk finger descendants");
  }
});
