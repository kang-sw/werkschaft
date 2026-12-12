import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";
import test from "node:test";

const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
async function fixture(scale = 1, vrm0 = false) {
  const { THREE } = await import(new URL("companion-vrm-runtime.mjs", assets).href);
  const C: any = {};
  runInContext(readFileSync(new URL("dashboard-companion-vrm-clip-solvers.js", assets), "utf8"),
    createContext({ window: { WsCompanion: C } }));
  const scene = new THREE.Scene(), nodes: any = {};
  function bone(name: string, parent: any, xyz: number[]) {
    const b = new THREE.Bone(); b.position.fromArray(xyz).multiplyScalar(scale);
    parent.add(b); nodes[name] = b; return b;
  }
  const hips = bone("hips", scene, [0, 1, 0]);
  const chest = bone("chest", hips, [0, .25, 0]);
  bone("head", chest, [0, .25, 0]);
  for (const side of ["left", "right"]) {
    const sign = side === "left" ? 1 : -1;
    const clavicle = bone(side + "Shoulder", chest, [sign * .12, .04, 0]);
    const upper = bone(side + "UpperArm", clavicle, [sign * .06, 0, 0]);
    const lower = bone(side + "LowerArm", upper, [sign * .26, -.09, 0]);
    const hand = bone(side + "Hand", lower, [sign * .23, -.08, 0]);
    const index = bone(side + "IndexIntermediate", hand, [sign * .04, 0, .02]);
    bone(side + "IndexDistal", index, [sign * .025, 0, .01]);
  }
  const humanoid = { getNormalizedBoneNode: (name: string) => nodes[name] };
  const vrm = { scene, humanoid };
  const basis = vrm0 ? new THREE.Quaternion(0, 1, 0, 0) : new THREE.Quaternion();
  const solver = C.createClipWorldSolvers(THREE, vrm, basis);
  const reset = () => {
    for (const b of Object.values(nodes) as any[]) b.quaternion.identity();
    scene.updateMatrixWorld(true);
  };
  reset();
  const shoulder = nodes.rightUpperArm.getWorldPosition(new THREE.Vector3());
  const length = nodes.rightLowerArm.position.length() + nodes.rightHand.position.length();
  const axis = nodes.rightHand.position.clone().normalize();
  const target = { effector: "hand_r", point: shoulder.clone().add(new THREE.Vector3(-.2, .15, .25).multiplyScalar(scale)).toArray(),
    pole: shoulder.clone().add(new THREE.Vector3(-.42, -.3, .14).multiplyScalar(scale)).toArray(), avoid: false } as any;
  const world = (name: string) => nodes[name].getWorldQuaternion(new THREE.Quaternion());
  const finite = () => {
    for (const b of Object.values(nodes) as any[]) {
      assert.ok(b.quaternion.toArray().every(Number.isFinite));
      assert.ok(Math.abs(b.quaternion.length() - 1) < 1e-10);
    }
  };
  return { THREE, C, solver, nodes, humanoid, reset, shoulder, length, axis, target, world, finite, basis };
}

test("state factories copy deeply, stateless equals fresh, signature uses immutable rest offsets", async () => {
  const f = await fixture(), { solver, target, reset, world, C } = f;
  assert.equal(C.clipSolverVersion, 5);
  const state = solver.createArmState(), copy = solver.createArmState();
  const signature = solver.restSignature;
  target.rotation = new f.THREE.Quaternion().setFromEuler(new f.THREE.Euler(.2, .3, -.4)).toArray();
  assert.match(signature, /^ik:2:/);
  state.twistBias = .3;
  solver.arm(target, 1, undefined, state);
  solver.copyArmState(copy, state);
  assert.deepEqual(copy, state);
  for (const field of ["pole", "upper", "lower"]) assert.notEqual(copy[field], state[field]);
  copy.pole[0] += 1; assert.notDeepEqual(copy.pole, state.pole);
  assert.equal(state.twistBias, .3);
  reset(); solver.arm(target, 1);
  const stateless = ["rightUpperArm", "rightLowerArm", "rightHand"].map(world);
  reset(); solver.arm(target, 1, undefined, solver.createArmState());
  stateless.forEach((q, i) => assert.ok(q.angleTo(world(["rightUpperArm", "rightLowerArm", "rightHand"][i]!)) < 1e-7));
  assert.equal(solver.restSignature, signature);
  f.nodes.rightHand.position.x -= .001;
  assert.notEqual(C.createClipWorldSolvers(f.THREE, { scene: f.nodes.hips.parent, humanoid: f.humanoid }, f.basis).restSignature, signature);
});

test("multi-turn residual twist allocation is periodic, bounded and continuous with input bias", async () => {
  const { THREE, solver, target, reset, world, axis, finite } = await fixture();
  const state = solver.createArmState();
  solver.arm(target, 1, undefined, state);
  const base = new THREE.Quaternion().fromArray(state.lower);
  let previous: any;
  let maxDelta = 0;
  for (let i = 0; i <= 1440; i++) {
    const theta = -Math.PI * .9 + i * Math.PI / 180;
    reset();
    target.rotation = base.clone().multiply(new THREE.Quaternion().setFromAxisAngle(axis, theta)).toArray();
    solver.arm(target, 1, undefined, state);
    const lower = world("rightLowerArm");
    assert.ok(world("rightHand").angleTo(new THREE.Quaternion().fromArray(target.rotation)) < 1e-7);
    assert.ok(Math.abs(state.twist - theta) < 1e-9);
    assert.ok(lower.angleTo(base.clone().multiply(new THREE.Quaternion().setFromAxisAngle(axis, Math.sin(theta) / 2))) < 1e-7);
    assert.ok(lower.angleTo(base) <= .5 + 1e-7, "bounded allocation");
    if (previous) maxDelta = Math.max(maxDelta, previous.angleTo(lower));
    previous = lower; finite();
  }
  assert.ok(maxDelta < .009, "half-angle increment: " + maxDelta);
  state.twistBias = .6;
  reset(); solver.arm(target, 1, undefined, state);
  const expected = base.clone().multiply(new THREE.Quaternion().setFromAxisAngle(axis, Math.sin(state.twist - .6) / 2));
  assert.ok(world("rightLowerArm").angleTo(expected) < 1e-7);
  assert.equal(state.twistBias, .6);
});

test("perpendicular wrist half-turn carries the lift through the ill-conditioned zone", async () => {
  const { THREE, solver, target, reset, world, axis, finite } = await fixture();
  const state = solver.createArmState();
  solver.arm(target, 1, undefined, state);
  const base = new THREE.Quaternion().fromArray(state.lower);
  const perpendicular = new THREE.Vector3().crossVectors(axis, new THREE.Vector3(0, 0, 1)).normalize();
  const rotation = (angle: number) => base.clone()
    .multiply(new THREE.Quaternion().setFromAxisAngle(perpendicular, angle))
    .multiply(new THREE.Quaternion().setFromAxisAngle(axis, 2.5)).toArray();
  let previous: any, max = 0;
  for (let i = 0; i <= 600; i++) {
    reset(); target.rotation = rotation(Math.PI - .5 + i / 600);
    solver.arm(target, 1, undefined, state);
    if (Math.abs(Math.cos((Math.PI - .5 + i / 600) / 2)) < .1) assert.ok(Math.abs(state.twist - 2.5) < 1e-9);
    const lower = world("rightLowerArm");
    if (previous) max = Math.max(max, lower.angleTo(previous));
    previous = lower; finite();
  }
  assert.ok(max < .03, "conditioning ramp: " + max);
});

test("changing axial twist in the conditioning ramp exits continuously for clip and desk wrists", async () => {
  for (const solverName of [undefined, "desk_lock"]) {
    const { THREE, solver, target, reset, world, axis } = await fixture();
    target.solver = solverName;
    const state = solver.createArmState();
    solver.arm(target, 1, undefined, state);
    const base = new THREE.Quaternion().fromArray(state.lower);
    const perpendicular = new THREE.Vector3().crossVectors(axis, new THREE.Vector3(0, 0, 1)).normalize();
    let previous: any, max = 0;
    for (let i = 0; i <= 500; i++) {
      const m = i < 100 ? .2 - .12 * i / 100 : i < 300 ? .08 : .08 + .17 * (i - 300) / 200;
      const axial = i < 100 ? 0 : Math.min(3, 3 * (i - 100) / 200);
      reset();
      target.rotation = base.clone()
        .multiply(new THREE.Quaternion().setFromAxisAngle(perpendicular, 2 * Math.acos(m)))
        .multiply(new THREE.Quaternion().setFromAxisAngle(axis, axial)).toArray();
      solver.arm(target, 1, undefined, state);
      const lower = world("rightLowerArm");
      if (previous) max = Math.max(max, lower.angleTo(previous));
      previous = lower;
      assert.ok(world("rightHand").angleTo(new THREE.Quaternion().fromArray(target.rotation)) < 1e-7);
    }
    assert.ok(max < .02, String(solverName) + " ramp exit delta: " + max);
  }
});

test("reported chest-relative wave fixture and scaled head avoidance arc remain smooth on authored pole side", async () => {
  for (const scale of [.1, 1, 10]) {
    const { THREE, solver, nodes, target, shoulder, length, reset, world, finite } = await fixture(scale);
    const state = solver.createArmState(), radius = length * .74;
    let previous: any, previousElbow: any, max = 0, maxElbow = 0, minHead = Infinity, maxHead = 0;
    for (let i = 0; i <= 520; i++) {
      const t = i / 520;
      reset();
      // Synthetic wave: rot_of chest, rot [-88, 90 +/- 26, -6],
      // pole ["rel","shoulder_r",-.42,-.3,.14], constant shoulder radius.
      const chestQ = nodes.chest.getWorldQuaternion(new THREE.Quaternion());
      target.rotation = chestQ.multiply(new THREE.Quaternion().setFromEuler(
        new THREE.Euler(-88 * Math.PI / 180, (64 + 52 * t) * Math.PI / 180, -6 * Math.PI / 180, "XYZ"))).toArray();
      target.point = shoulder.clone().add(new THREE.Vector3(0, Math.sin(-.2 + t * 1.1), Math.cos(-.2 + t * 1.1)).multiplyScalar(radius)).toArray();
      target.avoid = true;
      const ratio = new THREE.Vector3().fromArray(target.point).distanceTo(nodes.head.getWorldPosition(new THREE.Vector3())) / length;
      minHead = Math.min(minHead, ratio); maxHead = Math.max(maxHead, ratio);
      solver.arm(target, 1, undefined, state);
      const elbow = nodes.rightLowerArm.getWorldPosition(new THREE.Vector3()), q = world("rightLowerArm");
      const dir = new THREE.Vector3().fromArray(target.point).sub(shoulder).normalize();
      const authored = new THREE.Vector3().fromArray(target.pole).sub(shoulder).normalize();
      authored.addScaledVector(dir, -authored.dot(dir)).normalize();
      assert.ok(elbow.clone().sub(shoulder).dot(authored) > 0, "authored elbow side");
      if (previous) max = Math.max(max, q.angleTo(previous));
      if (previousElbow) maxElbow = Math.max(maxElbow, elbow.distanceTo(previousElbow) / length);
      previous = q; previousElbow = elbow; finite();
    }
    assert.ok(minHead < .65 && maxHead > .65, "arc crosses the old boundary");
    assert.ok(max < .03, "wave angular step: " + max);
    assert.ok(maxElbow < .006, "elbow step: " + maxElbow);
  }
});

test("near-collinear authored pole and antiparallel rest-to-raised sweep stay finite and continuous", async () => {
  const { THREE, solver, target, shoulder, reset, world, finite, length } = await fixture();
  for (const collinear of [true, false]) {
    const state = solver.createArmState();
    let previous: any, max = 0;
    for (let i = 0; i <= 1800; i++) {
      reset();
      const t = i / 1800, angle = collinear ? -.4 + .8 * t : Math.PI * t;
      const dir = new THREE.Vector3(-Math.cos(angle), Math.sin(angle), 0);
      target.point = shoulder.clone().addScaledVector(dir, .7 * length).toArray();
      target.pole = shoulder.clone().add(collinear ? new THREE.Vector3(-1, 0, 0) : new THREE.Vector3(0, 0, -1)).toArray();
      solver.arm(target, 1, undefined, state);
      const q = world("rightUpperArm");
      if (previous) max = Math.max(max, q.angleTo(previous));
      previous = q; finite();
    }
    assert.ok(max < .12, "singularity angular step: " + max);
  }
});

test("rest-like A-pose preserves calibrated roll on both sides and VRM bases; unauthored hand is rigid with forearm", async () => {
  for (const vrm0 of [false, true]) {
    const { THREE, solver, nodes, reset, world, basis } = await fixture(1, vrm0);
    for (const side of ["left", "right"]) {
      reset();
      const upper = nodes[side + "UpperArm"], lower = nodes[side + "LowerArm"], hand = nodes[side + "Hand"];
      const shoulder = upper.getWorldPosition(new THREE.Vector3());
      const F = new THREE.Vector3(0, 0, 1).applyQuaternion(basis);
      const B = new THREE.Vector3().crossVectors(lower.position.clone().normalize(), F).normalize();
      const initialHand = world(side + "Hand"), initialLower = world(side + "LowerArm");
      const target = { effector: side === "left" ? "hand_l" : "hand_r",
        point: shoulder.clone().addScaledVector(lower.position.clone().normalize(), .84 * (lower.position.length() + hand.position.length())).toArray(),
        pole: shoulder.clone().sub(F).toArray(), avoid: false };
      solver.arm(target, 1, undefined, solver.createArmState());
      // A rest-direction target inside clavicle travel preserves the calibrated hinge/roll.
      assert.ok(B.clone().applyQuaternion(world(side + "UpperArm")).distanceTo(B) < 1e-8);
      const lowerAxis = hand.position.clone().normalize();
      const lowerBend = B.clone().addScaledVector(lowerAxis, -B.dot(lowerAxis)).normalize();
      assert.ok(lowerBend.applyQuaternion(world(side + "LowerArm")).distanceTo(B) < 1e-8);
      const rigid = world(side + "LowerArm").multiply(initialLower.invert()).multiply(initialHand);
      assert.ok(rigid.angleTo(world(side + "Hand")) < 1e-7);
    }
  }
});

test("desk-lock direct targets share unwrapped twist state without changing the hand target", async () => {
  const { THREE, C, solver, humanoid, target, reset, world, axis, finite } = await fixture();
  const lock = C.vrmDeskMotion.createDeskArmLock(THREE, humanoid);
  const state = solver.createArmState();
  lock.applyTarget("hand_r", target.point, new THREE.Quaternion(), 1, state);
  const base = new THREE.Quaternion().fromArray(state.lower);
  state.hasTwist = false;
  let previous: any, max = 0;
  for (let i = 0; i <= 400; i++) {
    reset();
    const hand = base.clone().multiply(new THREE.Quaternion().setFromAxisAngle(axis, 2.8 + i * .002));
    assert.ok(lock.applyTarget("hand_r", target.point, hand, 1, state));
    assert.ok(world("rightHand").angleTo(hand) < 1e-7);
    const lower = world("rightLowerArm");
    if (previous) max = Math.max(max, lower.angleTo(previous));
    previous = lower; finite();
  }
  assert.ok(max < .002);
});


test("arm and desk-lock hot paths allocate no Three scratch objects", async () => {
  const { THREE, C, humanoid, target, reset, nodes, basis } = await fixture();
  let allocations = 0;
  const tracked = { ...THREE };
  for (const name of ["Vector3", "Quaternion", "Matrix4"]) {
    tracked[name] = class extends THREE[name] {
      constructor(...args: any[]) { super(...args); allocations++; }
    };
  }
  const solver = C.createClipWorldSolvers(tracked, { scene: nodes.hips.parent, humanoid }, basis);
  const state = solver.createArmState();
  target.rotation = [0, 0, 0, 1];
  const created = allocations;
  for (const solverName of [undefined, "desk_lock"]) {
    target.solver = solverName;
    for (let i = 0; i < 100; i++) { reset(); solver.arm(target, 1, undefined, state); }
  }
  assert.equal(allocations, created);
});

test("sleepy_deep desk_reach/index -> two_bone/wrist winding cannot invert the incoming forearm", async () => {
  const { THREE, solver, target, reset, axis, world } = await fixture();
  const state = solver.createArmState();
  solver.arm(target, 1, undefined, state);
  const base = new THREE.Quaternion().fromArray(state.lower);
  // Residual sweep measured during canonical replay of sleepy_deep steps[8]->[19].
  const from = -150.57 * Math.PI / 180, to = -309.103 * Math.PI / 180;
  for (let i = 0; i <= 41; i++) {
    reset();
    const theta = from + (to - from) * i / 41;
    const rotation = base.clone().multiply(new THREE.Quaternion().setFromAxisAngle(axis, theta));
    solver.arm({ ...target, solver: "two_bone", tip: "wrist", rotation: rotation.toArray(),
      blendFrom: { ...target, solver: "desk_reach", tip: "index" }, blendAlpha: i / 41 }, 1, undefined, state);
  }
  assert.equal(state.twistBranch, -1, "fixture actually crosses the principal cut");
  assert.ok(Math.abs(state.twist - to) < 1e-8);
  const lower = world("rightLowerArm");
  assert.ok(lower.angleTo(base) <= .5 + 1e-7, "allocation stays within 28.65 degrees");
  const expected = base.clone().multiply(new THREE.Quaternion().setFromAxisAngle(axis, .5 * Math.sin(to)));
  assert.ok(lower.angleTo(expected) < 1e-7);
  reset();
  solver.arm({ ...target, rotation: base.clone().multiply(new THREE.Quaternion().setFromAxisAngle(axis, to)).toArray() },
    1, undefined, solver.createArmState());
  assert.ok(lower.angleTo(world("rightLowerArm")) < 1e-7, "winding-independent endpoint");
});
