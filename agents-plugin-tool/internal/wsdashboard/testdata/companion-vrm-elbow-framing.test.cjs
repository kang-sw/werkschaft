const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const assets = path.join(__dirname, '..', 'assets');
const runtime = import('../assets/companion-vrm-runtime.mjs');
const C = { clamp: (n, lo, hi) => Math.max(lo, Math.min(hi, n)) };
const ctx = vm.createContext({ window: { WsCompanion: C } });
for (const name of ['studio', 'props-models', 'props']) {
  const file = path.join(assets, 'dashboard-companion-vrm-' + name + '.js');
  vm.runInContext(fs.readFileSync(file, 'utf8'), ctx, { filename: file });
}

function makeVrm(THREE, VRMUtils, height, version, sides = ['left', 'right']) {
  const scene = new THREE.Group();
  const authored = new THREE.Group();
  if (version === '0') authored.rotation.y = Math.PI;
  scene.add(authored);
  const bones = new Map();
  const small = height < 1.4;
  function bone(name, x, y, z) {
    const joint = new THREE.Object3D();
    joint.position.set(x * height, y * height, z * height);
    authored.add(joint);
    bones.set(name, joint);
  }

  bone('hips', 0, 0.53, 0);
  bone('upperChest', 0, small ? 0.81 : 0.75, 0);
  bone('head', 0, 0.88, 0);
  for (const side of sides) {
    const sign = side === 'left' ? 1 : -1;
    bone(side + 'UpperArm', sign * 0.085, 0.81, 0);
    bone(side + 'LowerArm', sign * 0.103, 0.715, 0.015);
    bone(side + 'Hand', sign * 0.06, 0.694, 0.09);
    bone(side + 'MiddleDistal', sign * 0.033, 0.680, 0.115);
  }
  const geometry = new THREE.BoxGeometry(0.28 * height, height, 0.16 * height);
  const mesh = new THREE.Mesh(geometry);
  mesh.position.y = height * 0.5;
  authored.add(mesh);

  const vrm = { scene, meta: { metaVersion: version }, humanoid: { getNormalizedBoneNode: name => bones.get(name) } };
  VRMUtils.rotateVRM0(vrm);
  scene.updateMatrixWorld(true);
  return vrm;
}

function layout(THREE, vrm, aspect) {
  const anchors = C.vrmStudio.measureBust(THREE, vrm);
  const framed = C.vrmStudio.solveBustFraming({ ...anchors, aspect, fov: 26 });
  const camera = new THREE.PerspectiveCamera(framed.fov, aspect, 0.01, 30);
  camera.position.set(anchors.centerX, framed.targetY, anchors.headZ + framed.dist);
  camera.lookAt(anchors.centerX, framed.targetY, anchors.headZ);
  const stage = new THREE.Scene();
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene: stage, camera });
  props.buildPropIfNeeded();
  props.layoutProp({ ...anchors, targetY: framed.targetY }, camera);
  const metrics = props.getMetrics();
  const keyboard = props.getPropAnchorWorld(THREE, 'laptop', 'keyboard');
  const headroom = C.vrmStudio.measureFraming(THREE, camera, anchors).headroomPct;
  const deck = props.getLaptopObject().getObjectByName('ws-colead-keyboard');
  assert.ok(deck.getWorldPosition(new THREE.Vector3()).distanceTo(keyboard) < 1e-8);
  const snapshot = { ...metrics, ...anchors, keyboard, headroom };
  assert.equal(stage.children.filter(obj => obj.isMesh).length, 0, "the card border supplies the desk edge");
  props.dispose();
  assert.equal(stage.children.length, 0);
  return snapshot;
}

test('short and tall VRMs put the lowered elbow in frame and their fingertips over a proportional keyboard', async () => {
  const { THREE, VRMUtils } = await runtime;
  for (const aspect of [0.9, 1.15, 1.47]) {
    const short = layout(THREE, makeVrm(THREE, VRMUtils, 1.10, '1'), aspect);
    const tall = layout(THREE, makeVrm(THREE, VRMUtils, 1.87, '1'), aspect);
    assert.ok(short.bustSpan < 0.18 && tall.bustSpan > 0.18);
    assert.ok(short.armChainLen < tall.armChainLen);
    assert.ok(short.basePos.z < 0.38 && tall.basePos.z > short.basePos.z);
    assert.ok(short.baseScale < 0.24 && tall.baseScale > short.baseScale);
    for (const model of [short, tall]) {
      assert.ok(model.headroom >= 10 && model.headroom <= 14);
      assert.ok(model.elbowViewportPct >= 78 && model.elbowViewportPct <= 86, String(model.elbowViewportPct));
      assert.ok(model.keyboardBaseViewportPct >= 95 && model.keyboardBaseViewportPct <= 98.01);
      assert.ok(model.lidTopViewportPct >= 10 && model.lidTopViewportPct < model.chinViewportPct - 12);
      assert.ok(model.lidTopWorldY <= model.chestY + model.bustSpan * 0.06 + 1e-9);
      assert.ok(Math.abs(model.keyboard.z - model.handZ) < model.armChainLen * 0.02);
      assert.ok(model.handY - model.keyboard.y > 0 && model.handY - model.keyboard.y < model.armChainLen * 0.04);
      assert.ok(model.deskPlaneY < model.keyboard.y && model.phoneBasePos.y > model.deskPlaneY);
    }
  }
});

test('VRM 0.x and 1.0 agree in world space after VRM 0.x normalization', async () => {
  const { THREE, VRMUtils } = await runtime;
  const vrm1 = layout(THREE, makeVrm(THREE, VRMUtils, 1.10, '1'), 1.15);
  const vrm0 = layout(THREE, makeVrm(THREE, VRMUtils, 1.10, '0'), 1.15);
  for (const key of ['bustSpan', 'armChainLen', 'elbowViewportPct', 'lidTopViewportPct', 'headroom']) {
    assert.ok(Math.abs(vrm0[key] - vrm1[key]) < 1e-8, key);
  }
  assert.ok(vrm0.keyboard.distanceTo(vrm1.keyboard) < 1e-8);
});

test('a single available arm drives framing and missing arms retain safe bust and laptop placement', async () => {
  const { THREE, VRMUtils } = await runtime;
  const both = layout(THREE, makeVrm(THREE, VRMUtils, 1.10, '1'), 1.15);
  const one = layout(THREE, makeVrm(THREE, VRMUtils, 1.10, '1', ['right']), 1.15);
  const none = layout(THREE, makeVrm(THREE, VRMUtils, 1.10, '1', []), 1.15);
  assert.equal(one.armChainLen, both.armChainLen);
  assert.equal(one.elbowViewportPct, both.elbowViewportPct);
  assert.equal(none.armChainLen, null);
  assert.equal(none.elbowViewportPct, null);
  assert.ok(none.headroom >= 10 && none.headroom <= 14);
  assert.ok(none.lidTopViewportPct >= 10 && none.lidTopViewportPct < none.chinViewportPct);
  assert.ok(none.keyboard.toArray().every(Number.isFinite));
});
