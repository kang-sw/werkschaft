const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { readAssetSource } = require("./testdata/asset-source.cjs");
const assets = path.join(__dirname, "assets");

test("clip anchors reuse outputs, preserve legacy transforms, and place head bubbles in camera space", async () => {
  const { THREE: real } = await import(pathToFileURL(path.join(assets, "companion-vrm-runtime.mjs")).href);
  let allocations = 0;
  const THREE = { ...real, Vector3: class extends real.Vector3 { constructor(...args) { super(...args); allocations++; } },
    Quaternion: class extends real.Quaternion { constructor(...args) { super(...args); allocations++; } } };
  const C = {};
  const context = vm.createContext({ window: { WsCompanion: C } });
  for (const name of ["vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-props-math", "vrm-clip-solvers", "vrm-clip-rig"]) {
    vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), context);
  }
  const scene = new THREE.Scene(), camera = new THREE.Object3D(), nodes = {};
  for (const name of ["hips", "spine", "chest", "head", "leftHand", "rightHand", "leftUpperArm", "rightUpperArm", "leftLowerArm", "rightLowerArm",
    "leftIndexProximal", "leftMiddleProximal", "leftLittleProximal", "rightIndexProximal", "rightMiddleProximal", "rightLittleProximal"]) {
    const node = nodes[name] = new THREE.Bone(); scene.add(node);
    node.position.set(name.startsWith("left") ? 0.2 : -0.2, name === "head" ? 1.5 : 1, 0);
  }
  for (const side of ["left", "right"]) {
    nodes[side + "IndexProximal"].position.set(0.1, 1.1, 0.02);
    nodes[side + "MiddleProximal"].position.set(0.1, 1.2, 0);
    nodes[side + "LittleProximal"].position.set(0.1, 1.1, -0.02);
  }
  const laptop = new THREE.Object3D(), phone = new THREE.Object3D();
  laptop.name = "ws-colead-laptop"; phone.name = "ws-colead-phone";
  laptop.rotation.x = C.vrmCoLeadPropsMath.LID_TILT_RAD;
  scene.add(laptop, phone, camera);
  let hidden = false, absent = false;
  const propPoint = (id, anchor, out) => hidden && anchor === "top" ? null :
    C.vrmCoLeadPropsMath.getPropAnchorWorld(THREE, absent ? null : laptop, phone, 1, THREE, id, anchor, out);
  const rest = { pos: [2, 3, 4], quat: [0, 0, 0, 1] };
  const rig = C.createClipRig({ createMixer: () => ({ frame() {} }) }, {
    THREE, scene, camera, vrm: { meta: { metaVersion: "1" }, humanoid: { humanBones: nodes, getNormalizedBoneNode: name => nodes[name] } },
    getPropRestWorld: (name, outPos, outQuat) => {
      if (outPos && outQuat) { outPos.fromArray(rest.pos); outQuat.fromArray(rest.quat); }
      return rest;
    },
    getProps: () => absent ? [phone] : [laptop, phone], propPoint, framing: () => framing
  });
  const framing = { bustSpan: 0.3 };
  rig.frame(() => [], { total: 0, dt: 0 });
  const { host } = rig.authorFrame(), p = new THREE.Vector3(), q = new THREE.Quaternion();
  const names = ["desk#laptop", "desk#spot", "desk#surface", "camera", "head", "head#cheek", "head#chin", "head#top", "head#side", "hand_l", "hand_r", "palm_l", "palm_r", "shoulder_l", "shoulder_r", "spine", "laptop#keyboard", "laptop#top", "phone#screen", "smartphone#screen"];
  for (const name of names) {
    const legacy = host.anchor(name);
    assert.equal(rig.anchorInto(name, p, q), true, name);
    assert.ok(p.distanceTo(new THREE.Vector3().fromArray(legacy.position)) < 1e-10, name);
    assert.ok(q.angleTo(new THREE.Quaternion().fromArray(legacy.rotation)) < 1e-7, name);
  }
  rig.anchorInto("laptop#top", p, q);
  assert.ok(p.y > laptop.localToWorld(new THREE.Vector3(0, 0.316, 0.013)).y);
  assert.equal(propPoint("laptop", "top", p), p);
  for (const anchor of ["keyboard", "top", "unknown"]) assert.equal(propPoint("laptop", anchor, p), p);
  for (const anchor of ["screen", "unknown"]) assert.equal(propPoint("smartphone", anchor, p), p);
  for (const mode of ["hidden", "invisible", "absent"]) {
    hidden = mode === "hidden"; laptop.visible = mode !== "invisible"; absent = mode === "absent";
    rig.frame(() => [], { total: 0, dt: 0 });
    assert.equal(rig.anchorInto("laptop#top", p, q), false, mode);
    assert.equal(host.anchor("laptop#top"), undefined, mode);
  }
  hidden = absent = false; laptop.visible = true;
  rig.frame(() => [], { total: 0, dt: 0 });
  nodes.head.rotation.y = Math.PI / 2;
  rig.anchorInto("head#top", p, q);
  assert.ok(p.y > nodes.head.position.y + framing.bustSpan * 0.4, "above crown");
  rig.anchorInto("head#side", p, q);
  assert.ok(p.x > nodes.head.position.x); assert.ok(Math.abs(p.z) < 1e-10);
  assert.ok(q.angleTo(nodes.head.quaternion) < 1e-7, "carries yaw");
  camera.rotation.y = Math.PI / 2;
  rig.anchorInto("head#side", p, q);
  assert.ok(p.z < nodes.head.position.z, "camera right follows camera rotation");
  const before = allocations;
  for (let frame = 0; frame < 100; frame++) for (const name of names) assert.equal(rig.anchorInto(name, p, q), true);
  assert.equal(allocations, before, "no Vector3/Quaternion constructed during steady state");
  assert.equal(rig.anchorInto("unknown", p, q), false);
  rig.dispose();
});
