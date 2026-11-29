"use strict";

// Werkschaft CI 3D lapel pin (dashboard-companion-vrm-badge.js): pin geometry
// and leak-free disposal, one-time skinned-surface raycast placement with
// normal offset / tilt clamp / deterministic fallback, VRM 0.x vs 1.0
// orientation parity, and pack calibration offset / toggle / reset (T0).

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

const ASSETS = path.join(__dirname, "..", "assets");
let threePromise = null;
const loadThree = () => (threePromise ||= import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href).then(rt => rt.THREE));

function makeCanvasFactory(stats) {
  return () => {
    const canvas = { width: 0, height: 0 };
    const ctx = new Proxy({}, {
      get(target, prop) {
        if (prop in target) return target[prop];
        if (prop === "createLinearGradient" || prop === "createRadialGradient") return () => ({ addColorStop() {} });
        return (...args) => {
          stats.calls[prop] = (stats.calls[prop] || 0) + 1;
          if (prop === "stroke") stats.strokes.push(target.strokeStyle);
          if (prop === "fill") stats.fills.push(target.fillStyle);
          return args.length ? undefined : undefined;
        };
      },
      set(target, prop, value) { target[prop] = value; return true; }
    });
    canvas.getContext = kind => (kind === "2d" ? ctx : null);
    stats.canvases++;
    return canvas;
  };
}

function loadBadge({ canvas = true } = {}) {
  const stats = { canvases: 0, calls: {}, strokes: [], fills: [] };
  const win = { WsCompanion: {} };
  const globals = { window: win, performance: { now: () => 0 } };
  if (canvas) globals.document = { createElement: makeCanvasFactory(stats) };
  const ctx = vm.createContext(globals);
  for (const name of ["vrm-props-paint", "vrm-badge"]) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(fs.readFileSync(path.join(ASSETS, file), "utf8"), ctx, { filename: file });
  }
  return { B: win.WsCompanion.vrmBadge, stats };
}

// Synthetic humanoid in VRM model space: VRM 1.0 faces +Z with the wearer's
// left on +X; VRM 0.x faces -Z with the left on -X and rotateVRM0 turns the
// scene root by PI. Torso = skinned ellipsoid on upperChest, plus a hair card
// hanging in front of the left chest (weighted to head) that must be ignored.
function makeRig(THREE, { version = "1", upperChest = true, torso = "ellipsoid", hair = true, tilt = 0 } = {}) {
  const f = version === "0" ? -1 : 1;
  const scene = new THREE.Group();
  if (version === "0") scene.rotation.y = Math.PI;
  const mk = (name, parent, x, y, z) => {
    const b = new THREE.Bone();
    b.name = name;
    b.position.set(x, y, z);
    parent.add(b);
    return b;
  };
  const hips = mk("J_Hips", scene, 0, 0.95, 0);
  const spine = mk("J_Spine", hips, 0, 0.1, 0);
  const chest = mk("J_Chest", spine, 0, 0.13, 0);
  const uc = upperChest ? mk("J_UpperChest", chest, 0, 0.12, 0) : null;
  const top = uc || chest;
  const neck = mk("J_Neck", top, 0, upperChest ? 0.15 : 0.27, 0);
  const head = mk("J_Head", neck, 0, 0.1, 0);
  const lSh = mk("J_L_Shoulder", top, f * 0.04, upperChest ? 0.1 : 0.22, 0);
  const rSh = mk("J_R_Shoulder", top, -f * 0.04, upperChest ? 0.1 : 0.22, 0);
  const lArm = mk("J_L_UpperArm", lSh, f * 0.12, 0, 0);
  const rArm = mk("J_R_UpperArm", rSh, -f * 0.12, 0, 0);
  const bones = [hips, spine, chest, uc, neck, head, lSh, rSh, lArm, rArm].filter(Boolean);
  const map = { hips, spine, chest, upperChest: uc, neck, head, leftShoulder: lSh, rightShoulder: rSh, leftUpperArm: lArm, rightUpperArm: rArm };
  scene.updateMatrixWorld(true);
  const skeleton = new THREE.Skeleton(bones);
  const skin = (geo, bone) => {
    const n = geo.attributes.position.count;
    const idx = new Uint16Array(n * 4);
    const w = new Float32Array(n * 4);
    const bi = bones.indexOf(bone);
    for (let i = 0; i < n; i++) { idx[i * 4] = bi; w[i * 4] = 1; }
    geo.setAttribute("skinIndex", new THREE.Uint16BufferAttribute(idx, 4));
    geo.setAttribute("skinWeight", new THREE.Float32BufferAttribute(w, 4));
  };
  const addSkinned = (name, geo, bone) => {
    skin(geo, bone);
    const mesh = new THREE.SkinnedMesh(geo, new THREE.MeshBasicMaterial());
    mesh.name = name;
    scene.add(mesh);
    scene.updateMatrixWorld(true);
    mesh.bind(skeleton);
    return mesh;
  };
  if (torso === "ellipsoid") {
    const g = new THREE.SphereGeometry(1, 48, 32);
    g.scale(0.17, 0.3, 0.12);
    g.translate(0, 1.3, 0);
    addSkinned("Body", g, top);
  } else if (torso === "slope") {
    // Flat chest plate rotated `tilt` degrees upward (normal leans toward +Y).
    const g = new THREE.PlaneGeometry(0.5, 0.5, 8, 8);
    g.rotateX(-tilt * Math.PI / 180);
    if (f < 0) g.rotateY(Math.PI);
    g.translate(0, 1.29, f * 0.11);
    addSkinned("Body", g, top);
  }
  if (hair) {
    const g = new THREE.PlaneGeometry(0.12, 0.3);
    if (f < 0) g.rotateY(Math.PI);
    g.translate(f * 0.09, 1.38, f * 0.2);
    addSkinned("Hair001", g, head);
  }
  const humanoid = {
    getRawBoneNode: n => map[n] || null,
    getNormalizedBoneNode: n => map[n] || null,
    update() {}
  };
  return { scene, humanoid, meta: { metaVersion: version }, bones: map };
}

// vm-realm objects/arrays: compare structurally across realms.
const plain = v => JSON.parse(JSON.stringify(v));
const close = (a, b, eps, msg) => assert.ok(Math.abs(a - b) <= eps, `${msg}: ${a} vs ${b} (+-${eps})`);

function badgeWorld(THREE, obj) {
  obj.updateWorldMatrix(true, false);
  const pos = new THREE.Vector3();
  const q = new THREE.Quaternion();
  const s = new THREE.Vector3();
  obj.matrixWorld.decompose(pos, q, s);
  const e = obj.matrixWorld.elements;
  const x = new THREE.Vector3(e[0], e[1], e[2]).normalize();
  const y = new THREE.Vector3(e[4], e[5], e[6]).normalize();
  const z = new THREE.Vector3(e[8], e[9], e[10]).normalize();
  return { pos, x, y, z, scale: s.x, det: obj.matrixWorld.determinant() };
}

test("pin model: 36 mm x 3.5 mm bezel + recessed face + mark texture, leak-free dispose", async () => {
  const THREE = await loadThree();
  const { B, stats } = loadBadge();
  const m = B.buildPinModel(THREE);
  assert.equal(m.group.name, "ws-ci-badge");
  assert.deepEqual(m.group.children.map(c => c.name), ["ws-ci-badge-shadow", "ws-ci-badge-bezel", "ws-ci-badge-face"]);
  assert.equal(m.geometries.length, 3);
  assert.equal(m.materials.length, 3);
  assert.equal(m.textures.length, 3, "face colour + data (bump/rough/metal) + contact shadow");
  const box = new THREE.Box3().setFromObject(m.meshes.bezel);
  close(box.max.x - box.min.x, 0.036, 1e-4, "bezel diameter");
  close(box.max.y - box.min.y, 0.036, 2e-4, "bezel height");
  close(box.max.z - box.min.z, 0.0035, 1e-6, "pin thickness");
  close(box.min.z, -0.00175, 1e-6, "volume centred on z=0");
  const fbox = new THREE.Box3().setFromObject(m.meshes.face);
  assert.ok(fbox.max.z < box.max.z - 0.0009, "enamel face recessed under the bezel crown");
  assert.ok(fbox.max.x <= 0.01506, "face inside the bezel lip");
  const face = m.meshes.face.material;
  assert.equal(face.map.name, "ws-ci-badge-face");
  assert.equal(face.bumpMap, face.roughnessMap, "one data texture carries bump/roughness/metalness");
  assert.equal(face.metalnessMap, face.bumpMap);
  assert.ok(face.emissiveMap === face.map && face.emissiveIntensity > 0, "subtle emissive keeps the mark legible");
  assert.ok(face.clearcoat >= 0.6 && face.clearcoatRoughness <= 0.3, "specular enamel glaze");
  const fn = m.meshes.face.geometry.attributes.normal;
  let rimLean = 0;
  for (let i = 0; i < fn.count; i++) rimLean = Math.max(rimLean, Math.acos(Math.min(1, fn.getZ(i))) * 180 / Math.PI);
  assert.ok(rimLean > 9 && rimLean < 13, `glaze dome normals lean ~11 deg at the rim (${rimLean})`);
  assert.ok(Math.abs(fn.getZ(0) - 1) < 1e-9, "dome centre faces straight out");
  assert.equal(face.map.colorSpace, THREE.SRGBColorSpace);
  assert.equal(face.bumpMap.colorSpace, THREE.NoColorSpace, "data texture stays linear");
  assert.ok(face.metalness >= 0.3 && m.meshes.bezel.material.metalness >= 0.3, "metals qualify for the prop PMREM env");
  // Official mark painted twice (colour + data): 6 cream strokes + rim on colour.
  assert.ok(stats.strokes.filter(s => s === "#f2ebdd").length === 6, "cream mark strokes on the colour face");
  assert.ok(stats.fills.includes("#f3a712") && stats.fills.includes("#e4572e"), "amber + vermilion enamel");
  assert.ok(!stats.fills.includes("#1e2235"), "navy app tile omitted: obsidian face carries the mark");
  const shadow = m.meshes.shadow.material;
  assert.ok(shadow.transparent && !shadow.depthWrite && shadow.polygonOffset, "contact shadow never z-fights");

  const disposed = new Set();
  for (const r of [...m.geometries, ...m.materials, ...m.textures]) r.addEventListener("dispose", () => disposed.add(r));
  const total = m.geometries.length + m.materials.length + m.textures.length;
  B.disposeModel(m);
  assert.equal(disposed.size, total, "every geometry/material/texture released");
  assert.equal(m.geometries.length + m.materials.length + m.textures.length, 0);

  const bare = loadBadge({ canvas: false }).B.buildPinModel(THREE);
  assert.equal(bare.textures.length, 0, "no DOM canvas -> flat-colour fallback");
  assert.equal(bare.meshes.shadow.visible, false);
  B.disposeModel(bare);
});

for (const version of ["1", "0"]) {
  test(`VRM ${version === "0" ? "0.x" : "1.0"}: one-time raycast lands on the anatomical-left upper chest`, async () => {
    const THREE = await loadThree();
    const { B } = loadBadge();
    const vrm = makeRig(THREE, { version });
    const ctl = B.createBadgeController({ THREE });
    const d = ctl.attach(vrm, { props: {} });
    assert.equal(d.method, "raycast");
    assert.equal(d.bone, "upperChest");
    assert.equal(d.node, "J_UpperChest");
    assert.equal(d.vrmVersion, version);
    assert.equal(d.rays, 9);
    assert.equal(d.hits, 9, "all grid rays hit the torso; the head-weighted hair card is filtered");
    assert.ok(d.triangles > 0 && d.meshes === 1, "only the torso mesh contributes triangles");
    const obj = ctl.getObject();
    assert.equal(obj.parent, vrm.bones.upperChest, "parented to the skinning upperChest bone");
    const w = badgeWorld(THREE, obj);
    assert.ok(w.pos.x > 0.05 && w.pos.x < 0.12, `wearer's left (+X after rotateVRM0): ${w.pos.x}`);
    // Lapel height: 0.36 x shoulder span (0.32) under the upper-arm line (y 1.40).
    assert.ok(w.pos.y > 1.25 && w.pos.y < 1.33, `upper chest height: ${w.pos.y}`);
    // Ellipsoid surface z at (x, y) + 3 mm (1.75 half-thickness + 1.25 clearance) + convexity lift.
    const surf = 0.12 * Math.sqrt(1 - (w.pos.x / 0.17) ** 2 - ((w.pos.y - 1.3) / 0.3) ** 2);
    assert.ok(w.pos.z > surf + 0.002 && w.pos.z < surf + 0.0075, `rests on the surface: z=${w.pos.z} surface=${surf}`);
    assert.ok(w.z.z > Math.cos(36 * Math.PI / 180), "+Z faces outward/front");
    assert.ok(w.y.y > 0.9, "+Y follows the bone up (not upside-down)");
    assert.ok(w.x.x > 0.8 && w.det > 0, "+X = wearer's left, right-handed (mark never mirrored)");
    close(w.scale, 1, 1e-6, "true-size pin");
    close(d.hitDistance + d.surfaceDepth, 1.2 * d.shoulderSpan, 1e-3, "hit distance + depth = ray reach (1.2 x shoulder span)");
    assert.equal(d.localNormal.length, 3);
    ctl.dispose();
  });
}

test("VRM 0.x and 1.0 resolve identical world placements", async () => {
  const THREE = await loadThree();
  const { B } = loadBadge({ canvas: false });
  const out = ["0", "1"].map(version => {
    const ctl = B.createBadgeController({ THREE });
    ctl.attach(makeRig(THREE, { version }), {});
    const w = badgeWorld(THREE, ctl.getObject());
    ctl.dispose();
    return w;
  });
  assert.ok(out[0].pos.distanceTo(out[1].pos) < 1e-4, "same world position");
  assert.ok(out[0].z.angleTo(out[1].z) < 1e-3 && out[0].y.angleTo(out[1].y) < 1e-3, "same orientation");
});

test("surface normal tilt is clamped to 35 degrees off bone forward", async () => {
  const THREE = await loadThree();
  const { B } = loadBadge({ canvas: false });
  const ctl = B.createBadgeController({ THREE });
  const d = ctl.attach(makeRig(THREE, { torso: "slope", tilt: 55, hair: false }), {});
  assert.equal(d.method, "raycast");
  close(d.tiltDeg, 55, 0.5, "raw surface tilt");
  assert.equal(d.clamped, true);
  const w = badgeWorld(THREE, ctl.getObject());
  close(w.z.angleTo(new THREE.Vector3(0, 0, 1)) * 180 / Math.PI, 35, 0.2, "clamped normal");
  assert.ok(w.z.y > 0, "clamped toward the true surface side");
  const gentle = B.createBadgeController({ THREE }).attach(makeRig(THREE, { torso: "slope", tilt: 20, hair: false }), {});
  assert.equal(gentle.clamped, false);
  close(gentle.tiltDeg, 20, 0.5, "gentle slopes keep the surface normal");
  ctl.dispose();
});

test("no torso surface -> deterministic bone-local fallback; chest fallback without upperChest", async () => {
  const THREE = await loadThree();
  const { B } = loadBadge({ canvas: false });
  const a = B.createBadgeController({ THREE });
  const d1 = a.attach(makeRig(THREE, { torso: "none", hair: true }), {});
  assert.equal(d1.method, "fallback");
  assert.equal(d1.hits, 0);
  const d2 = B.createBadgeController({ THREE }).attach(makeRig(THREE, { torso: "none", hair: true }), {});
  assert.deepEqual(plain(d2.localPosition), plain(d1.localPosition), "fallback is deterministic");
  assert.deepEqual(plain(d1.localNormal.map(v => Math.round(v * 1000) / 1000 + 0)), [0, 0, 1], "fallback faces bone forward");
  const w = badgeWorld(THREE, a.getObject());
  assert.ok(w.pos.x > 0.05 && w.pos.z > 0.09, "fallback still on the left front");

  const c = B.createBadgeController({ THREE });
  const d3 = c.attach(makeRig(THREE, { upperChest: false }), {});
  assert.equal(d3.bone, "chest");
  assert.equal(d3.method, "raycast");
  assert.equal(c.getObject().parent.name, "J_Chest");
  assert.equal(B.createBadgeController({ THREE }).attach({ scene: new THREE.Group(), humanoid: { getRawBoneNode: () => null } }).method, "no-torso-bone");
});

test("bone-parented: follows the skeleton with zero per-frame work", async () => {
  const THREE = await loadThree();
  const { B } = loadBadge({ canvas: false });
  const vrm = makeRig(THREE, {});
  const ctl = B.createBadgeController({ THREE });
  ctl.attach(vrm, {});
  assert.equal(typeof ctl.update, "undefined", "no per-frame hook exists");
  const before = badgeWorld(THREE, ctl.getObject()).pos.clone();
  vrm.bones.upperChest.rotation.y = 0.4;
  vrm.scene.updateMatrixWorld(true);
  const after = badgeWorld(THREE, ctl.getObject()).pos;
  assert.ok(after.distanceTo(before) > 0.02, "pin moves rigidly with the chest bone");
  const local = vrm.bones.upperChest.worldToLocal(after.clone());
  assert.ok(local.distanceTo(ctl.getObject().position) < 1e-6, "bone-local pose unchanged");
  ctl.detach();
  assert.equal(ctl.getObject(), null);
  assert.equal(vrm.bones.upperChest.children.some(c => c.name === "ws-ci-badge"), false, "detached before VRM deepDispose");
  ctl.dispose();
});

test("calibration: pruned defaults, clamped offsets, toggle and reset to auto-raycast", async () => {
  const THREE = await loadThree();
  const { B } = loadBadge({ canvas: false });
  assert.deepEqual(plain({ ...B.LIMITS }), { x: [-0.08, 0.08], y: [-0.08, 0.08], z: [-0.02, 0.04], scale: [0.6, 1.6] });
  const cal = { props: { laptop: { offset: [0.1, 0, 0] } } };
  assert.deepEqual(plain(B.normalizeBadgeCalibration(cal)), { enabled: true, offset: [0, 0, 0], scale: 1 });
  B.writeBadgeCalibration(cal, { x: 0.02, z: 0.5, scale: 9 });
  assert.deepEqual(plain(cal.badge), { offset: [0.02, 0, 0.04], scale: 1.6 }, "clamped to the slider limits");
  assert.deepEqual(plain(cal.props.laptop.offset), [0.1, 0, 0], "props untouched");
  B.writeBadgeCalibration(cal, { enabled: false });
  B.resetBadgeCalibration(cal);
  assert.deepEqual(plain(cal.badge), { enabled: false }, "reset keeps the toggle, drops manual offset/scale");
  B.writeBadgeCalibration(cal, { enabled: true });
  assert.equal("badge" in cal, false, "all-default badge leaves no key (no false dirty state)");
  assert.deepEqual(plain(B.normalizeBadgeCalibration({ badge: { offset: ["x", null], scale: "big" } })), { enabled: true, offset: [0, 0, 0], scale: 1 });

  const vrm = makeRig(THREE, {});
  const ctl = B.createBadgeController({ THREE });
  ctl.attach(vrm, {});
  const auto = badgeWorld(THREE, ctl.getObject());
  ctl.setCalibration({ badge: { offset: [0, 0, 0.01] } });
  const lifted = badgeWorld(THREE, ctl.getObject());
  close(lifted.pos.distanceTo(auto.pos), 0.01, 1e-6, "Z offset moves along the pin normal");
  ctl.setCalibration({ badge: { offset: [0.03, -0.02, 0] } });
  const moved = badgeWorld(THREE, ctl.getObject());
  close(moved.pos.x - auto.pos.x, 0.03, 0.004, "X slides toward the wearer's left");
  close(moved.pos.y - auto.pos.y, -0.02, 0.004, "Y slides down");
  const surf = 0.12 * Math.sqrt(1 - (moved.pos.x / 0.17) ** 2 - ((moved.pos.y - 1.3) / 0.3) ** 2);
  assert.ok(moved.pos.z > surf + 0.002 && moved.pos.z < surf + 0.0075, "re-projected onto the surface");
  ctl.setCalibration({ badge: { scale: 1.5 } });
  close(badgeWorld(THREE, ctl.getObject()).scale, 1.5, 1e-6, "scale");
  ctl.setCalibration({ badge: { enabled: false } });
  assert.equal(ctl.getObject(), null, "disabled pin is unparented");
  assert.equal(ctl.getDiagnostics().enabled, false);
  ctl.setCalibration({});
  const reset = badgeWorld(THREE, ctl.getObject());
  assert.ok(reset.pos.distanceTo(auto.pos) < 1e-9, "reset restores the auto-raycast pose");
  const disabled = B.createBadgeController({ THREE });
  disabled.attach(makeRig(THREE, {}), { badge: { enabled: false } });
  assert.deepEqual(plain(disabled.getResourceCounts()), { geometries: 0, materials: 0, textures: 0 }, "disabled pin never builds GPU resources");
  ctl.dispose();
  assert.deepEqual(plain(ctl.getResourceCounts()), { geometries: 0, materials: 0, textures: 0 });
});

for (const version of ["1", "0"]) {
  test(`VRM ${version}: desk clearance refit respects manual Y and resets when the avatar rises`, async () => {
    const THREE = await loadThree();
    const { B } = loadBadge();
    const ctl = B.createBadgeController({ THREE });
    const manualY = { badge: { offset: [0, -0.02, 0] } };
    const camera = new THREE.PerspectiveCamera(15, 1.2, 0.01, 10);
    camera.position.set(0, 1.3, 2);
    camera.updateMatrixWorld();
    ctl.attach(makeRig(THREE, { version }), manualY);
    const pin = ctl.getObject();
    const manual = pin.position.clone();
    ctl.setCalibration({});
    const original = pin.position.clone();
    const lidPct = (pin.getWorldPosition(new THREE.Vector3()).project(camera).y + 1) * 50;
    ctl.fitDockedClearance(camera, lidPct);
    assert.ok(pin.position.distanceTo(original) > 0.02);
    const raised = pin.position.clone();
    assert.equal(ctl.getDiagnostics().method, "raycast");
    ctl.setCalibration(manualY);
    assert.ok(pin.position.distanceTo(manual) < 1e-8);
    ctl.fitDockedClearance(camera, lidPct);
    assert.ok(pin.position.distanceTo(manual) < 1e-8);
    ctl.setCalibration({});
    ctl.fitDockedClearance(camera, lidPct);
    assert.ok(pin.position.distanceTo(original) > 0.02);
    ctl.resetDockedClearance();
    assert.ok(pin.position.distanceTo(original) < 1e-8);

    camera.setViewOffset(1200, 1000, 0, 180, 1200, 780);
    assert.notEqual(camera.projectionMatrix.elements[9], 0);
    const clippedLidPct = (pin.getWorldPosition(new THREE.Vector3()).project(camera).y + 1) * 50;
    ctl.fitDockedClearance(camera, clippedLidPct);
    assert.ok(pin.position.distanceTo(raised) < 1e-8, "same fit in an off-axis crop");
    ctl.resetDockedClearance();
    for (const invalid of [0, -1, Infinity, NaN]) {
      camera.projectionMatrix.elements[5] = invalid;
      ctl.fitDockedClearance(camera, clippedLidPct);
      assert.ok(pin.position.distanceTo(original) < 1e-8);
    }
    ctl.dispose();
  });
}
