const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const assets = path.join(__dirname, '..', 'assets');
const runtime = import('../assets/companion-vrm-runtime.mjs');
const C = {
  clamp: (n, lo, hi) => Math.max(lo, Math.min(hi, n)),
  vrmExprInternals: { DEG: Math.PI / 180, BASE_FOV: 26 },
  vrmMath: {}
};
const ctx = vm.createContext({ window: { WsCompanion: C } });
for (const name of ['studio', 'props-paint', 'props-stickers', 'props-models', 'props-math', 'props', 'motion', 'actuators', 'avatar']) {
  const file = path.join(assets, 'dashboard-companion-vrm-' + name + '.js');
  vm.runInContext(fs.readFileSync(file, 'utf8'), ctx, { filename: file });
}

function makeVrm(THREE, VRMUtils, height, version, { sides = ['left', 'right'], wideHair = false, bustOnly = false, hasHips = true } = {}) {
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

  if (hasHips) bone('hips', 0, 0.53, 0);
  bone('upperChest', 0, small ? 0.81 : 0.75, 0);
  bone('head', 0, 0.88, 0);
  const handY = small ? 0.68 : 0.64;
  for (const side of sides) {
    const sign = side === 'left' ? 1 : -1;
    bone(side + 'UpperArm', sign * 0.085, 0.81, 0);
    bone(side + 'LowerArm', sign * 0.103, handY + 0.035, 0.015);
    bone(side + 'Hand', sign * 0.06, handY + 0.014, 0.09);
    bone(side + 'MiddleDistal', sign * 0.033, handY, 0.115);
  }
  const bottom = bustOnly ? 0.57 : 0;
  const body = new THREE.Mesh(new THREE.BoxGeometry(0.28 * height, (1 - bottom) * height, 0.16 * height));
  body.position.y = height * (1 + bottom) * 0.5;
  authored.add(body);
  if (wideHair) {
    const hair = new THREE.Mesh(new THREE.BoxGeometry(0.65 * height, 0.12 * height, 0.18 * height));
    hair.position.y = height * 0.94;
    authored.add(hair);
  }

  const vrm = { scene, meta: { metaVersion: version }, humanoid: { getNormalizedBoneNode: name => bones.get(name) } };
  VRMUtils.rotateVRM0(vrm);
  scene.updateMatrixWorld(true);
  return vrm;
}

function layout(THREE, vrm, aspect, renderer) {
  const anchors = C.vrmStudio.normalizeAvatar(THREE, vrm, renderer);
  assert.ok(vrm.scene.scale.toArray().every(scale => scale === anchors.avatarScale));
  const framed = C.vrmStudio.solveBustFraming({ ...anchors, aspect, fov: 26 });
  const camera = new THREE.PerspectiveCamera(framed.fov, aspect, 0.01, 30);
  camera.position.set(anchors.centerX, framed.targetY, anchors.headZ + framed.dist);
  camera.lookAt(anchors.centerX, framed.targetY, anchors.headZ);
  const stage = new THREE.Scene();
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene: stage, camera });
  props.buildPropIfNeeded();
  const framing = { ...anchors, targetY: framed.targetY, cameraZ: camera.position.z };
  props.layoutProp(framing, camera);
  const metrics = props.getMetrics();
  const keyboard = props.getPropAnchorWorld(THREE, 'laptop', 'keyboard');
  const headroom = C.vrmStudio.measureFraming(THREE, camera, anchors).headroomPct;
  const deck = props.getLaptopObject().getObjectByName('ws-colead-keyboard');
  assert.ok(deck.getWorldPosition(new THREE.Vector3()).distanceTo(keyboard) < 1e-8);
  const liveKeyboard = new THREE.Vector3();
  assert.equal(props.readKeyboardWorld(liveKeyboard), liveKeyboard);
  assert.ok(liveKeyboard.distanceTo(keyboard) < 1e-8);
  const slot = { width: 200 * aspect, height: 200 };
  const laptopBounds = props.projectLaptopBounds(camera, slot, slot, false);
  const avatarSinkY = C.vrmCoLeadProps.solveBustSink(framing);
  const snapshot = { ...metrics, ...anchors, keyboard, headroom, laptopBounds, avatarSinkY };
  props.layoutProp({ ...framing, avatarSinkY }, camera);
  assert.ok(props.readKeyboardWorld(liveKeyboard).distanceTo(keyboard) < 1e-8);
  assert.deepEqual(props.projectLaptopBounds(camera, slot, slot, false), laptopBounds);
  snapshot.seatedElbowPct = props.getMetrics().elbowViewportPct;
  assert.equal(stage.children.filter(obj => obj.isMesh).length, 0, "the card border supplies the desk edge");
  const laptop = props.getLaptopObject();
  props.setCalibration({ laptop: { offset: [.02, -.03, .04], rotation_deg: [4, 5, 6], scale: 1 } });
  stage.position.set(.2, .3, .4); stage.rotation.y = .25; stage.updateMatrixWorld(true);
  const rest = props.getPropRestWorld("laptop");
  assert.ok(new THREE.Vector3().fromArray(rest.pos).distanceTo(laptop.getWorldPosition(new THREE.Vector3())) < 1e-10);
  assert.ok(new THREE.Quaternion().fromArray(rest.quat).angleTo(laptop.getWorldQuaternion(new THREE.Quaternion())) < 1e-7);
  laptop.position.y -= .34; laptop.rotation.x += .5;
  assert.deepEqual(props.getPropRestWorld("laptop"), rest);
  assert.equal(props.getPropRestWorld("smartphone"), null);
  props.dispose();
  assert.equal(stage.children.length, 0);
  return snapshot;
}

test('short and tall VRMs scale uniformly around the same physical and projected keyboard', async () => {
  const { THREE, VRMUtils } = await runtime;
  for (const aspect of [0.9, 1.15, 1.47]) {
    const short = layout(THREE, makeVrm(THREE, VRMUtils, 1.10, '1'), aspect);
    const tall = layout(THREE, makeVrm(THREE, VRMUtils, 1.87, '1'), aspect);
    assert.ok(short.avatarScale > 1 && short.avatarScale <= 1.85);
    assert.ok(tall.avatarScale < 1 && tall.avatarScale >= 0.65);
    assert.ok(Math.abs(short.rawHeight - 1.10) < 1e-6);
    assert.ok(Math.abs(tall.rawHeight - 1.87) < 1e-6);
    assert.equal(short.baseScale, 0.30);
    assert.equal(tall.baseScale, short.baseScale);
    assert.equal(short.laptopBounds.width, tall.laptopBounds.width);
    assert.equal(short.laptopBounds.height, tall.laptopBounds.height);
    for (const model of [short, tall]) {
      assert.ok(model.headroom >= 10 && model.headroom <= 14, String(model.headroom));
      assert.ok(model.elbowViewportPct >= 78 && model.elbowViewportPct <= 89, String(model.elbowViewportPct));
      assert.ok(model.laptopDropY > 0, String(model.laptopDropY));
      assert.ok(model.keyboardBaseViewportPct > 98 && model.keyboardBaseViewportPct <= 100.2, String(model.keyboardBaseViewportPct));
      assert.ok(model.lidTopViewportPct >= 10 && model.lidTopViewportPct < model.chinViewportPct - 12);
      assert.ok(Math.abs(model.keyboard.z - model.handZ) < 1e-8);
      assert.ok(model.handY - (model.keyboard.y + model.laptopDropY) > 0 && model.handY - (model.keyboard.y + model.laptopDropY) <= 0.01);
      assert.ok(model.avatarSinkY > 0.04);
      const elbowGap = model.elbowY - model.avatarSinkY - (model.keyboard.y + model.laptopDropY);
      assert.ok(elbowGap >= -1e-8 && elbowGap < 0.025, String(elbowGap));
      assert.ok(model.seatedElbowPct > model.elbowViewportPct);
      assert.ok(model.deskPlaneY < model.keyboard.y && model.phoneBasePos.y > model.deskPlaneY);
    }
  }
});

test('a visible crown inside the mesh bounds adjusts avatar scale without changing the laptop projection', async () => {
  const { THREE, VRMUtils } = await runtime;
  const vrm = makeVrm(THREE, VRMUtils, 1.10, '0');
  const geometry = layout(THREE, vrm, 1.15);
  const color = new THREE.Color(0x224466);
  const alpha = 0.4;
  const previousTarget = { id: 'previous' };
  let target = previousTarget;
  let disposed = false;
  let clear = { color: color.getHex(), alpha };
  const renderer = {
    getRenderTarget: () => target,
    getClearColor: out => out.copy(color),
    getClearAlpha: () => alpha,
    setRenderTarget(next) {
      if (next !== previousTarget) next.addEventListener('dispose', () => { disposed = true; });
      target = next;
    },
    setClearColor: (value, opacity) => {
      clear = { color: value?.isColor ? value.getHex() : value, alpha: opacity };
    },
    clear() {},
    render(root) {
      assert.equal(root, vrm.scene);
      assert.deepEqual(clear, { color: 0, alpha: 0 });
    },
    readRenderTargetPixels(current, _x, _y, width, height, pixels) {
      assert.equal(current, target);
      pixels.fill(0);
      const top = Math.round(height * 0.155);
      const index = (height - 1 - top) * width * 4 + 3;
      pixels[index] = pixels[index + 4] = 255;
    }
  };
  const silhouette = layout(THREE, vrm, 1.15, renderer);
  assert.ok(silhouette.avatarScale > geometry.avatarScale);
  assert.equal(silhouette.baseScale, geometry.baseScale);
  assert.deepEqual(silhouette.laptopBounds, geometry.laptopBounds);
  assert.equal(target, previousTarget);
  assert.deepEqual(clear, { color: color.getHex(), alpha });
  assert.equal(disposed, true);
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
  const oneVrm = makeVrm(THREE, VRMUtils, 1.10, '1', { sides: ['right'] });
  const one = layout(THREE, oneVrm, 1.15);
  const none = layout(THREE, makeVrm(THREE, VRMUtils, 1.10, '1', { sides: [] }), 1.15);
  assert.equal(one.armChainLen, both.armChainLen);
  assert.equal(one.elbowViewportPct, both.elbowViewportPct);
  oneVrm.scene.position.x = 0.4;
  oneVrm.scene.updateMatrixWorld(true);
  assert.ok(Math.abs(C.vrmStudio.measureBust(THREE, oneVrm).upperWidth / one.avatarScale - none.upperWidth) < 1e-8);
  assert.equal(none.avatarScale, 1);
  assert.equal(none.armChainLen, null);
  assert.equal(none.elbowViewportPct, null);
  assert.ok(none.headroom >= 10 && none.headroom <= 14);
  assert.equal(none.avatarSinkY, 0);
  assert.ok(none.lidTopViewportPct >= 10 && none.lidTopViewportPct < none.chinViewportPct);
  assert.ok(none.keyboard.toArray().every(Number.isFinite));
});

test('a wide-haired VRM at aspect 0.9 keeps crown headroom and responds to alpha calibration', async () => {
  const { THREE, VRMUtils } = await runtime;
  const vrm = makeVrm(THREE, VRMUtils, 1.10, '1', { wideHair: true });
  const { measureFraming } = C.vrmStudio;
  const { keyboardBaseViewportPct, headroom } = layout(THREE, vrm, 0.9);
  assert.ok(headroom >= 10 && headroom <= 14);
  assert.ok(keyboardBaseViewportPct > 50 && keyboardBaseViewportPct < 95);

  const rect = { left: 0, top: 0, width: 180, height: 200 };
  const camera = new THREE.PerspectiveCamera(26, 0.9, 0.01, 30);
  let visibleTopY;
  const gl = {
    readPixels(_x, _y, width, height, _format, _type, pixels) {
      const projected = new THREE.Vector3(0, visibleTopY, 0).project(camera);
      const row = Math.round((1 - projected.y) * height / 2);
      const index = (height - 1 - row) * width * 4 + 3;
      pixels.fill(0);
      pixels[index] = pixels[index + 4] = 255;
    }
  };
  const avatar = C.vrmAvatar.create({ state: {
    runtime: { THREE },
    camera,
    vp: { getAnchorRect: () => rect, getDimensions: () => rect, markLaptopBoundsDirty() {} },
    renderer: { getContext: () => gl }
  } });
  avatar.autoFrameBust(vrm);
  const fr = avatar.getCameraFraming();
  assert.equal(fr.limitedBy, 'width');
  assert.ok(fr.keyboardCrop);
  const { targetY, cameraZ, silhouetteTopY } = fr;
  visibleTopY = silhouetteTopY - fr.frameHeight * 0.05;
  avatar.calibrateHeadroom(rect, { vh: rect.height });
  assert.ok(fr.silhouetteTopY < silhouetteTopY && fr.targetY < targetY);
  assert.equal(fr.cameraZ, cameraZ);
  assert.equal(fr.limitedBy, 'width');
  const calibrated = measureFraming(THREE, camera, { ...fr, topY: visibleTopY }).headroomPct;
  assert.ok(calibrated >= 10 && calibrated <= 14, String(calibrated));
});

function bottomGap(THREE, props, camera, { lidOnly = false } = {}) {
  // Lowest projected vertex of the visible laptop meshes (or lid slab alone when
  // lidOnly is set) above the frame bottom, as a fraction of the frame height.
  // A world AABB of the tilted lid would overshoot the true corner by ~1.9%,
  // so scan the real vertices instead.
  const laptop = props.getLaptopObject();
  laptop.updateMatrixWorld(true);
  camera.updateMatrixWorld(true);
  const v = new THREE.Vector3();
  let lowest = Infinity;
  laptop.traverse((o) => {
    if (!o.isMesh || (lidOnly && o.name !== 'ws-colead-lid')) return;
    for (let p = o; p && p !== laptop.parent; p = p.parent) if (p.visible === false) return;
    const pos = o.geometry.attributes.position;
    for (let i = 0; i < pos.count; i++) lowest = Math.min(lowest, v.fromBufferAttribute(pos, i).applyMatrix4(o.matrixWorld).project(camera).y);
  });
  return (lowest + 1) / 2;
}

function propsFor(THREE, vrm, aspect) {
  const anchors = C.vrmStudio.normalizeAvatar(THREE, vrm);
  const framed = C.vrmStudio.solveBustFraming({ ...anchors, aspect, fov: 26 });
  const camera = new THREE.PerspectiveCamera(framed.fov, aspect, 0.01, 30);
  camera.position.set(anchors.centerX, framed.targetY, anchors.headZ + framed.dist);
  camera.lookAt(anchors.centerX, framed.targetY, anchors.headZ);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene: new THREE.Scene(), camera });
  props.buildPropIfNeeded();
  const framing = { ...anchors, targetY: framed.targetY, cameraZ: camera.position.z };
  return { props, camera, framing };
}

test('the canonical 98% deck fit adds a small bottom bleed so the lid seats past the slot bottom', async () => {
  const { THREE, VRMUtils } = await runtime;
  for (const aspect of [0.9, 1.15, 1.47]) for (const height of [1.10, 1.87]) {
    const { props, camera, framing } = propsFor(THREE, makeVrm(THREE, VRMUtils, height, '1'), aspect);
    props.layoutProp(framing, camera);
    const m = props.getMetrics();
    assert.ok(m.laptopDropY > 0 && m.laptopDropY <= m.baseVisH * 0.09 + 1e-9, `aspect ${aspect} height ${height}`);
    assert.ok(m.keyboardBaseViewportPct > 98 && m.keyboardBaseViewportPct <= 100.2, String(m.keyboardBaseViewportPct));
    const lidGap = bottomGap(THREE, props, camera, { lidOnly: true });
    assert.ok(lidGap <= -0.006 && lidGap >= -0.016, `lid bleeds cleanly past bottom (lidGap ${lidGap})`);
    props.dispose();
  }
});

test('every laptop variant across canonical and narrow rail slots bleeds past the bottom edge', async () => {
  const { THREE, VRMUtils } = await runtime;
  const slots = [
    [220, 230], [220, 256], [250, 230], [250, 256], [250.4, 230.6],
    [280, 152], [280, 200], [280, 250], [280, 300], [360, 256]
  ];
  for (const [slotW, slotH] of slots) {
    const { props, camera, framing } = propsFor(THREE, makeVrm(THREE, VRMUtils, 1.10, '1'), slotW / slotH);
    const seen = new Set();
    for (let seed = 0; seed < 40 && seen.size < 3; seed++) {
      const look = props.applyLaptopVariant(seed);
      if (!look || seen.has(look.variant)) continue;
      seen.add(look.variant);
      props.layoutProp(framing, camera);
      const m = props.getMetrics();
      assert.ok(m.laptopDropY > 0, `${look.variant} slot ${slotW}x${slotH}`);
      const lidGap = bottomGap(THREE, props, camera, { lidOnly: true });
      assert.ok(lidGap * slotH <= -1.0, `${look.variant} slot ${slotW}x${slotH} lid bleed ${(lidGap * slotH).toFixed(2)}px`);
      assert.ok(lidGap >= -0.016, `${look.variant} slot ${slotW}x${slotH} lidGap ${lidGap}`);
      assert.ok(m.lidTopViewportPct >= 10, `${look.variant} slot ${slotW}x${slotH} lidTop ${m.lidTopViewportPct}`);
    }
    assert.equal(seen.size, 3);
    props.dispose();
  }
});

test('a width-limited fit that leaves the laptop floating seats the lid itself past the slot bottom', async () => {
  const { THREE, VRMUtils } = await runtime;
  const { props, camera, framing } = propsFor(THREE, makeVrm(THREE, VRMUtils, 1.10, '1'), 280 / 360);
  props.layoutProp(framing, camera);
  const m = props.getMetrics();
  assert.ok(m.laptopDropY > 0, 'laptop is lowered');
  assert.ok(m.laptopDropY <= m.baseVisH * 0.09 + 1e-9, 'bounded by the 9% frame-height cap');
  const lidGap = bottomGap(THREE, props, camera, { lidOnly: true });
  assert.ok(lidGap <= -0.006 && lidGap >= -0.016, `lid lowest vertex bleeds below bottom (lidGap ${lidGap})`);
  props.dispose();
});

test('a laptop that stops short of the slot bottom is seated on it without leaving the hand/desk invariants', async () => {
  const { THREE, VRMUtils } = await runtime;
  const { props, camera, framing } = propsFor(THREE, makeVrm(THREE, VRMUtils, 1.10, '1'), 0.9);
  // Raise the deck so the unadjusted chassis would float above the bottom edge by ~3% of the frame.
  const shift = 0.03 * 0.68;
  const lifted = { ...framing, targetY: framing.targetY - shift };
  camera.position.y = lifted.targetY;
  camera.lookAt(framing.centerX, lifted.targetY, framing.headZ);
  props.layoutProp(lifted, camera);
  const m = props.getMetrics();
  const keyboardY = props.getPropAnchorWorld(THREE, 'laptop', 'keyboard').y;
  assert.ok(m.laptopDropY > 0, 'laptop is lowered');
  assert.ok(m.laptopDropY <= m.baseVisH * 0.09 + 1e-9, 'bounded by the 9% frame-height cap');
  const lidGap = bottomGap(THREE, props, camera, { lidOnly: true });
  assert.ok(lidGap >= -0.016 && lidGap <= -0.006, `lowest lid vertex bleeds below the bottom edge (lidGap ${lidGap})`);
  assert.ok(m.deskPlaneY < keyboardY && m.phoneBasePos.y > m.deskPlaneY, 'phone still rests on the lowered desk plane');
  assert.ok(m.phoneRestPos.y < m.frameBottomY, 'phone rest park stays below the frame');

  // Deterministic: live spring/calibration offsets never feed back into the drop.
  const first = { drop: m.laptopDropY, y: m.basePos.y, lid: m.lidTopWorldY };
  props.getMetrics().liveLaptopOffset.dy = 0.05;
  props.setCalibration?.({ laptop: { offset: [0, -0.02, 0], rotation_deg: [0, 0, 0], scale: 1 } });
  props.layoutProp(lifted, camera);
  const again = props.getMetrics();
  assert.equal(again.laptopDropY, first.drop);
  assert.equal(again.basePos.y, first.y);
  assert.equal(again.lidTopWorldY, first.lid);
  props.dispose();
});

test('a wide-haired width-limited fit lowers the laptop within the cap and never raises it', async () => {
  const { THREE, VRMUtils } = await runtime;
  const { props, camera, framing } = propsFor(THREE, makeVrm(THREE, VRMUtils, 1.10, '1', { wideHair: true }), 0.9);
  props.layoutProp(framing, camera);
  const m = props.getMetrics();
  assert.ok(m.laptopDropY >= 0 && m.laptopDropY <= m.baseVisH * 0.09 + 1e-9, String(m.laptopDropY));
  const lidGap = bottomGap(THREE, props, camera, { lidOnly: true });
  assert.ok((lidGap >= -0.016 && lidGap <= -0.006) || Math.abs(m.laptopDropY - m.baseVisH * 0.09) < 1e-9, `lidGap ${lidGap} drop ${m.laptopDropY}`);
  props.dispose();
});

test('bust-only assets retain the fallback camera and phone desk position', async () => {
  const { THREE, VRMUtils } = await runtime;
  const vrm = makeVrm(THREE, VRMUtils, 1.10, '1', { bustOnly: true });
  const model = layout(THREE, vrm, 1.15);
  assert.equal(model.bustOnly, true);
  assert.equal(model.avatarScale, 1);
  assert.equal(C.vrmCoLeadProps.solveTypingProp(model), null);
  assert.equal(model.keyboardBaseViewportPct, null);
  assert.equal(model.deskPlaneY, null);
  assert.ok(model.headroom >= 10 && model.headroom <= 14);
  assert.ok(model.lidTopViewportPct >= 14 && model.lidTopViewportPct <= 19);
  assert.ok(model.phoneBasePos.y > model.frameBottomY);
  const noHips = makeVrm(THREE, VRMUtils, 1.10, '1', { bustOnly: true, hasHips: false });
  assert.equal(C.vrmStudio.measureBust(THREE, noHips).bustOnly, false);
});

test('the typing prop rejects invalid bust dimensions and falls back for invalid optional bone positions', () => {
  const { solveBustSink, solveTypingProp } = C.vrmCoLeadProps;
  const framing = { headY: 1.1, chestY: 0.9, bustSpan: 0.2, headZ: 0, elbowY: 0.72, targetY: 0.95, cameraZ: 2 };
  for (const key of ['headY', 'chestY', 'bustSpan']) {
    assert.equal(solveTypingProp({ ...framing, [key]: NaN }), null);
  }
  const prop = solveTypingProp({ ...framing, elbowZ: Infinity, armChainLen: Infinity, handY: NaN, handZ: NaN });
  assert.ok(Object.values(prop).every(Number.isFinite));
  assert.ok(solveBustSink(framing) > 0);
  assert.equal(solveBustSink(null), 0);
  for (const key of ['headY', 'chestY', 'bustSpan', 'elbowY', 'headZ', 'targetY', 'cameraZ']) {
    assert.equal(solveBustSink({ ...framing, [key]: Infinity }), 0);
  }
});
