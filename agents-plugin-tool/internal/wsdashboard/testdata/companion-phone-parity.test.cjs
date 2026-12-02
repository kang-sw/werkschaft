const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

// Phone pose parity: std:hand/phone-grip and std:motion/phone_check (clip2
// JSON), the procedural phone_hold / phone_typing targets, and the Rig Studio
// clip rig, checked on a VRM 0.x and a VRM 1.0 skeleton. Self-contained: no
// real VRM file, no browser. The engine checks need the built clip-v2 bundle.

const ASSETS = path.join(__dirname, "..", "assets");
const CLIPS = path.join(ASSETS, "companion", "clip-std");
const GENERATED = path.join(ASSETS, "generated", "companion-clip-v2.mjs");
const engineSkip = fs.existsSync(GENERATED) ? false : (process.env.WS_REQUIRE_FRONTEND_BUILD === "1" ? false : "clip-v2 bundle not built; run node frontend/build.mjs");
const RIG_MODULES = ["vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-clip", "vrm-phone-tap", "clip-v2", "vrm-clip-solvers", "vrm-clip-rig", "vrm-expr", "vrm-avatar", "vrm-props-models"];
const DIGITS = { Thumb: ["Metacarpal", "Proximal", "Distal"], Index: ["Proximal", "Intermediate", "Distal"], Middle: ["Proximal", "Intermediate", "Distal"], Ring: ["Proximal", "Intermediate", "Distal"], Little: ["Proximal", "Intermediate", "Distal"] };
const FINGER_BONES = Object.entries(DIGITS).flatMap(([digit, segs]) => segs.map(seg => digit + seg));
const SAMPLE_TIMES = [0.1, 0.5, 0.9, 1.5, 2.3];

const readJSON = file => JSON.parse(fs.readFileSync(path.join(CLIPS, file), "utf8"));
const mirrorLR = ([x, y, z]) => [x, -y, -z];
const finite = v => Array.isArray(v) ? v.every(Number.isFinite) : Number.isFinite(v);
const grip = readJSON(path.join("hand", "phone-grip.clip2.json"));
const check = readJSON(path.join("motion", "phone_check.clip2.json"));

// The timeline is the step list with each non-`at` step tagged by the most recent `at`.
function timelineOf(steps) {
  const out = [];
  let now = 0;
  for (const step of steps) {
    if (step[0] === "at") now = step[1];
    else out.push({ at: now, kind: step[0], args: step.slice(1) });
  }
  return out;
}

test("phone-grip clip2: schema, exactly 30 finger bones, finite Euler triples, left mirrors right", () => {
  assert.equal(grip.schema, "ws-companion-clip/v2");
  assert.equal(grip.key, "phone_grip");
  assert.equal(grip.mask, "hands");
  assert.ok(Number.isFinite(grip.dur) && grip.dur > 0);
  assert.deepEqual(grip.steps.map(s => s[0]), ["at", "pose"]);
  const pose = grip.steps[1][1];
  const expected = ["left", "right"].flatMap(side => FINGER_BONES.map(bone => side + bone)).sort();
  assert.deepEqual(Object.keys(pose).sort(), expected);
  assert.equal(Object.keys(pose).length, 30);
  for (const [name, value] of Object.entries(pose)) assert.ok(Array.isArray(value) && value.length === 3 && finite(value), name);
  // Tolerance, not deepEqual: a zero component mirrors to -0, which strict equality rejects.
  for (const bone of FINGER_BONES) {
    const want = mirrorLR(pose["right" + bone]), got = pose["left" + bone];
    assert.ok(got.every((v, i) => Math.abs(v - want[i]) < 1e-12), "left mirrors right: " + bone);
  }
});

test("phone_check clip2: ordered steps, left-only IK and grip blend, prop handoff desk -> palm -> desk", () => {
  assert.equal(check.schema, "ws-companion-clip/v2");
  assert.equal(check.key, "phone_check");
  assert.equal(check.mask, "touched");
  assert.ok(check.dur > 0 && check.loop[0] < check.loop[1] && check.loop[1] <= check.dur);
  assert.ok(check.fade.every(v => v >= 0 && v <= check.dur));
  const times = check.steps.filter(s => s[0] === "at").map(s => s[1]);
  assert.deepEqual(times, [...times].sort((a, b) => a - b), "at-times are non-decreasing");
  assert.ok(times.every(t => t >= 0 && t <= check.dur));
  const tl = timelineOf(check.steps);
  const find = (pred, label) => { const hit = tl.filter(pred); assert.ok(hit.length, label); return hit; };

  assert.equal(tl.some(e => e.kind === "ik" && e.args[0] === "hand_r"), false, "the right hand never reaches over the phone");
  const ikOn = find(e => e.kind === "ik" && e.args[0] === "hand_l", "left-hand IK starts")[0];
  const ikOff = find(e => e.kind === "ik_off" && e.args[0] === "hand_l", "left-hand IK is released").filter(e => e.at >= ikOn.at);
  assert.ok(ikOff.length > 0 && ikOff[0].at > ikOn.at, "IK release follows IK start");
  assert.deepEqual(ikOn.args[1], ["pos_of", "phone#grip"], "IK targets the phone grip");

  const grab = find(e => e.kind === "mark" && e.args[0] === "grab", "grab mark")[0];
  const palm = find(e => e.kind === "prop" && e.args[0] === "phone" && e.args[1][1] === "palm_l", "phone attaches to palm_l")[0];
  assert.equal(palm.at, grab.at, "palm attach happens on the grab mark");
  assert.ok(ikOn.at < grab.at, "the left-hand IK starts before the grab");

  const blendOn = find(e => e.kind === "blend" && e.args[0] === "std:hand/phone-grip", "phone-grip blend")[0];
  const blendOff = find(e => e.kind === "blend_off" && e.args[0] === "std:hand/phone-grip", "phone-grip blend release")[0];
  assert.equal(blendOn.args[1].side, "left");
  assert.equal(blendOff.args[1].side, "left", "the grip blend releases on the side it started");
  assert.ok(blendOff.at > blendOn.at && blendOff.at <= check.dur);

  const putdown = find(e => e.kind === "mark" && e.args[0] === "putdown", "putdown mark")[0];
  const desk = find(e => e.kind === "prop" && e.args[0] === "phone" && e.args[1][1] === "desk#spot" && e.at === putdown.at, "phone returns to desk#spot")[0];
  assert.ok(desk.at > palm.at, "desk handoff follows the palm handoff");
  assert.ok(find(e => e.kind === "mark" && e.args[0] === "tap_loop", "tap_loop mark")[0].at >= check.loop[0]);
  assert.equal(putdown.at, check.loop[1], "the loop closes on the putdown");

  // The FK left arm carries the phone to the palm: every arm bone is set once, with finite angles.
  for (const bone of ["leftUpperArm", "leftLowerArm", "leftHand"]) {
    const step = find(e => e.kind === "bone" && e.args[0] === bone && e.at === grab.at, "FK " + bone)[0];
    assert.ok(step.args.slice(1, 4).every(Number.isFinite), bone + " finite");
  }
});

test("clip2 validator and closure compile accept both files (built engine)", { skip: engineSkip }, async () => {
  const engine = await import(pathToFileURL(GENERATED).href);
  const raw = file => fs.readFileSync(path.join(CLIPS, file), "utf8");
  assert.equal(engine.validateClipV2(raw(path.join("hand", "phone-grip.clip2.json")), "phone_grip").document.key, "phone_grip");
  assert.equal(engine.validateClipV2(raw(path.join("motion", "phone_check.clip2.json")), "phone_check").document.key, "phone_check");
  const closure = await engine.loadClipClosure("std:motion/phone_check", readStd);
  assert.ok(engine.createPlayback(engine.compileClosure(closure)));
});

function readStd(kind, ref) {
  return kind === "std" ? fs.readFileSync(path.join(CLIPS, ref.slice(4) + ".clip2.json"), "utf8") : undefined;
}

// Procedural evaluator (vrmCoLeadPose.computeCoLeadTargets). phone_hold holds the
// phone; phone_typing also types with the right hand.
const HOLD = { phoneHoldWeight: 1, phoneTypingWeight: 0 };
const TYPING = { phoneHoldWeight: 1, phoneTypingWeight: 1 };
const NEUTRAL = { phoneHoldWeight: 0, phoneTypingWeight: 0 };

function loadWsCompanion(names) {
  const win = { WsCompanion: {} };
  const ctx = vm.createContext({ window: win, performance: { now: () => 0 } });
  for (const name of names) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(fs.readFileSync(path.join(ASSETS, file), "utf8"), ctx, { filename: file });
  }
  return win.WsCompanion;
}

test("procedural phone targets: 30 finger bones, all finite across a hold/typing/time grid", () => {
  const P = loadWsCompanion(["vrm-pose-beats", "vrm-pose"]).vrmCoLeadPose;
  let count = 0;
  for (const base of [NEUTRAL, HOLD, TYPING]) {
    for (const t of [0, 0.37, 1.3, 2.9]) {
      const out = P.computeCoLeadTargets({ elapsed: t, ...base });
      for (const bone of FINGER_BONES) for (const side of ["left", "right"]) assert.ok(finite(out[side + bone]), `${side}${bone} at t=${t}`);
      for (const [name, value] of Object.entries(out)) { assert.ok(finite(value), `${name} finite at t=${t}`); count++; }
    }
  }
  assert.ok(count > 0);
});

test("procedural mirror convention: at neutral every left bone is the sign-flipped right partner", () => {
  const P = loadWsCompanion(["vrm-pose-beats", "vrm-pose"]).vrmCoLeadPose;
  // Spread into a host-realm array: vm-context arrays fail strict prototype checks.
  assert.deepEqual([...P.mirrorLR(1, 2, 3)], [1, -2, -3]);
  for (const t of SAMPLE_TIMES) {
    const out = P.computeCoLeadTargets({ elapsed: t, ...NEUTRAL });
    const lefts = Object.keys(out).filter(k => k.startsWith("left"));
    assert.equal(lefts.length, 19, "shoulder, arm, hand and 15 fingers per side");
    for (const left of lefts) {
      const want = P.mirrorLR(...out["right" + left.slice(4)]);
      assert.ok(out[left].every((v, i) => Math.abs(v - want[i]) < 1e-12), `${left} at t=${t}`);
    }
  }
});

test("procedural grip: the left fingers hold the phone identically while typing", () => {
  const P = loadWsCompanion(["vrm-pose-beats", "vrm-pose"]).vrmCoLeadPose;
  for (const t of SAMPLE_TIMES) {
    const hold = P.computeCoLeadTargets({ elapsed: t, ...HOLD });
    const typing = P.computeCoLeadTargets({ elapsed: t, ...TYPING });
    for (const bone of FINGER_BONES) {
      const a = typing["left" + bone], b = hold["left" + bone];
      assert.ok(a.every((v, i) => Math.abs(v - b[i]) < 1e-12), `left${bone} unchanged by typing at t=${t}`);
    }
  }
});

test("procedural typing: the right index is extended and the other right fingers curl", () => {
  const P = loadWsCompanion(["vrm-pose-beats", "vrm-pose"]).vrmCoLeadPose;
  for (const t of SAMPLE_TIMES) {
    const hold = P.computeCoLeadTargets({ elapsed: t, ...HOLD });
    const typing = P.computeCoLeadTargets({ elapsed: t, ...TYPING });
    assert.ok(Math.abs(typing.rightIndexIntermediate[2]) < 0.3, `index extended at t=${t}`);
    assert.ok(Math.abs(typing.rightIndexIntermediate[2]) < Math.abs(hold.rightIndexIntermediate[2]), `typing extends the index relative to hold at t=${t}`);
    for (const finger of ["Middle", "Ring", "Little"]) assert.ok(Math.abs(typing[`right${finger}Intermediate`][2]) > 0.8, `${finger} curled at t=${t}`);
  }
});

// Rig Studio side. The skeleton follows the bust used by the phone-typing tests:
// a VRM 0.x rig is rotated by pi with local X and Z negated, so world positions
// match VRM 1.0 for the same bone layout.
function makeSkeleton(THREE, metaVersion) {
  const is0 = metaVersion === "0";
  const scene = new THREE.Scene(), root = new THREE.Group();
  scene.add(root);
  if (is0) root.rotation.y = Math.PI;
  const sx = is0 ? -1 : 1, sz = is0 ? -1 : 1, bones = {};
  const add = (name, parent, [x, y, z]) => {
    const bone = new THREE.Bone();
    bone.name = name;
    bone.position.set(x * sx, y, z * sz);
    parent.add(bone);
    bones[name] = bone;
    return bone;
  };
  const hips = add("hips", root, [0, 0.9, 0]);
  const chest = add("chest", add("spine", hips, [0, 0.1, 0]), [0, 0.15, 0]);
  const upper = add("upperChest", chest, [0, 0.1, 0]);
  add("head", add("neck", upper, [0, 0.1, 0]), [0, 0.08, 0]);
  const digitBase = { Thumb: [0.02, -0.005, 0.025], Index: [0.08, 0, 0.022], Middle: [0.085, 0, 0.004], Ring: [0.08, 0, -0.014], Little: [0.072, 0, -0.03] };
  for (const side of ["left", "right"]) {
    const s = side === "left" ? 1 : -1;
    const shoulder = add(side + "Shoulder", upper, [s * 0.06, 0.04, 0]);
    const hand = add(side + "Hand", add(side + "LowerArm", add(side + "UpperArm", shoulder, [s * 0.1, 0, 0]), [s * 0.22, 0, 0]), [s * 0.2, 0, 0]);
    for (const [digit, segs] of Object.entries(DIGITS)) {
      const base = digitBase[digit];
      let parent = hand;
      segs.forEach((seg, i) => { parent = add(side + digit + seg, parent, i === 0 ? [s * base[0], base[1], base[2]] : [s * 0.03, 0, 0]); });
    }
  }
  root.updateMatrixWorld(true);
  const vrm = { scene, meta: { metaVersion }, humanoid: { humanBones: bones, getNormalizedBoneNode: name => bones[name] || null } };
  return { scene, vrm, bones };
}

async function rigFor(engine, THREE, C, metaVersion) {
  const sk = makeSkeleton(THREE, metaVersion);
  const phone = new THREE.Object3D();
  phone.name = "ws-colead-phone";
  sk.scene.add(phone);
  const rig = C.createClipRig(engine, { THREE, scene: sk.scene, vrm: sk.vrm, getProps: () => [phone], phoneScale: () => 1 });
  return { ...sk, phone, rig };
}

const PARITY_BONES = ["leftHand", "rightHand", "leftIndexDistal", "rightIndexDistal", "leftLowerArm", "rightLowerArm"];
// phone-grip uses the hands mask: both wrists and all 30 finger bones must match in world space.
const GRIP_PARITY_BONES = ["leftHand", "rightHand", ...FINGER_BONES.map(b => "left" + b), ...FINGER_BONES.map(b => "right" + b)];

function worldOf(THREE, object) {
  object.updateWorldMatrix(true, false);
  return object.getWorldPosition(new THREE.Vector3());
}

function assertFiniteBones(rig, label) {
  for (const bone of Object.values(rig.bones)) assert.ok(bone.quaternion.toArray().every(Number.isFinite), `${label}: ${bone.name} quaternion finite`);
}

test("Rig Studio clip rig: phone_check and phone-grip give finite, matching hand and phone poses on VRM 0.x and 1.0", { skip: engineSkip }, async () => {
  const engine = await import(pathToFileURL(GENERATED).href);
  const THREE = (await import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href)).THREE;
  const C = loadWsCompanion(RIG_MODULES);
  const playbacks = {
    check: engine.createPlayback(engine.compileClosure(await engine.loadClipClosure("std:motion/phone_check", readStd))),
    grip: engine.createPlayback(engine.compileClosure(await engine.loadClipClosure("std:hand/phone-grip", readStd)))
  };
  const v0 = await rigFor(engine, THREE, C, "0");
  const v1 = await rigFor(engine, THREE, C, "1");
  // Rest world positions before any playback, so the grip can be shown to move the fingers.
  const restFinger = {};
  for (const bone of FINGER_BONES) restFinger[bone] = worldOf(THREE, v0.bones["left" + bone]);
  let gripFingerMoved = 0;
  for (const [name, playback] of Object.entries(playbacks)) {
    for (const t of SAMPLE_TIMES) {
      for (const r of [v0, v1]) {
        r.rig.frame(host => playback.eval(t, host, { scrub: true }).sources, { total: t, dt: 0, scrub: true });
        assertFiniteBones(r, `${name} t=${t} ${r.vrm.meta.metaVersion}`);
      }
      const parityBones = name === "check" ? PARITY_BONES : GRIP_PARITY_BONES;
      for (const bone of parityBones) {
        const a = worldOf(THREE, v0.bones[bone]), b = worldOf(THREE, v1.bones[bone]);
        assert.ok(finite(a.toArray()) && finite(b.toArray()), `${name}: ${bone} world finite at t=${t}`);
        assert.ok(a.distanceTo(b) < 1e-3, `${name}: ${bone} matches across VRM 0.x and 1.0 at t=${t} (${a.distanceTo(b)})`);
      }
      if (name === "grip") {
        for (const bone of FINGER_BONES) gripFingerMoved = Math.max(gripFingerMoved, worldOf(THREE, v0.bones["left" + bone]).distanceTo(restFinger[bone]));
        continue;
      }
      const pa = worldOf(THREE, v0.phone), pb = worldOf(THREE, v1.phone);
      assert.ok(pa.distanceTo(pb) < 1e-3, `phone matches across skeletons at t=${t} (${pa.distanceTo(pb)})`);
    }
  }
  // Without this, matching fingers could be two identical rest poses.
  assert.ok(gripFingerMoved > 1e-3, `phone-grip moves the left fingers from rest (max ${gripFingerMoved})`);
  // After the grab, the phone is held near the left wrist on both skeletons.
  for (const r of [v0, v1]) {
    r.rig.frame(host => playbacks.check.eval(1.5, host, { scrub: true }).sources, { total: 1.5, dt: 0, scrub: true });
    const held = worldOf(THREE, r.phone).distanceTo(worldOf(THREE, r.bones.leftHand));
    assert.ok(held < 0.3, `phone sits within a hand span of the left wrist on VRM ${r.vrm.meta.metaVersion} (${held})`);
  }
  v0.rig.dispose();
  v1.rig.dispose();
});

test("Rig Studio clip rig: procedural phone_hold and phone_typing targets match across VRM 0.x and 1.0", { skip: engineSkip }, async () => {
  const engine = await import(pathToFileURL(GENERATED).href);
  const THREE = (await import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href)).THREE;
  const C = loadWsCompanion(RIG_MODULES);
  const P = C.vrmCoLeadPose;
  const v0 = await rigFor(engine, THREE, C, "0");
  const v1 = await rigFor(engine, THREE, C, "1");
  for (const [label, weights] of [["phone_hold", HOLD], ["phone_typing", TYPING]]) {
    for (const t of SAMPLE_TIMES) {
      const targets = P.computeCoLeadTargets({ elapsed: t, ...weights });
      for (const r of [v0, v1]) {
        r.rig.frame(() => [], { total: t, dt: 0, scrub: true, targets });
        assertFiniteBones(r, `${label} t=${t}`);
      }
      for (const bone of PARITY_BONES) {
        const a = worldOf(THREE, v0.bones[bone]), b = worldOf(THREE, v1.bones[bone]);
        assert.ok(a.distanceTo(b) < 1e-3, `${label} ${bone} matches at t=${t} (${a.distanceTo(b)})`);
      }
    }
  }
});
