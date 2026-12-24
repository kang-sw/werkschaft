import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { createContext, runInContext } from "node:vm";
import test from "node:test";
import * as engine from "../../companion-clip-v2.ts";

const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const { readAssetSource } = createRequire(import.meta.url)(
  "../../../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };
const tolerance = 1e-6;
async function fixture(handScale = 1, vrm0 = false, missing = false) {
  const { THREE } = await import(new URL("companion-vrm-runtime.mjs", assets).href);
  const C: any = { clipV2: { schema: "ws-companion-clip/v2" } };
  const context = createContext({ window: { WsCompanion: C } });
  for (const name of ["vrm-pose-beats", "vrm-pose", "vrm-clip-solvers", "vrm-clip-rig", "rig-studio-preview"])
    runInContext(readAssetSource("wsdashboard", "dashboard-companion-" + name + ".js"), context);
  const scene = new THREE.Scene(), root = new THREE.Group(), nodes: any = {};
  scene.add(root);
  function bone(name: string, parent: any, xyz: number[]) {
    const b = new THREE.Bone(); b.position.fromArray(xyz); parent.add(b); nodes[name] = b; return b;
  }
  const hips = bone("hips", root, [0, 1, 0]), chest = bone("chest", hips, [0, .25, 0]);
  bone("head", chest, [0, .25, 0]);
  for (const side of ["left", "right"]) {
    const sign = side === "left" ? 1 : -1;
    const shoulder = bone(side + "Shoulder", chest, [sign * .12, .04, 0]);
    const upper = bone(side + "UpperArm", shoulder, [sign * .06, 0, 0]);
    const lower = bone(side + "LowerArm", upper, [sign * .26, -.09, 0]);
    const hand = bone(side + "Hand", lower, [sign * .23, -.08, 0]);
    hand.scale.setScalar(handScale);
    hand.quaternion.setFromEuler(new THREE.Euler(.23, -.37, .12));
    const index = bone(side + "IndexProximal", hand, [sign * .02, .07, .03]);
    const intermediate = bone(side + "IndexIntermediate", index, [0, .025, 0]);
    bone(side + "IndexDistal", intermediate, [0, .02, 0]);
    if (!missing) bone(side + "LittleProximal", hand, [-sign * .02, .07, .03]);
  }
  scene.updateMatrixWorld(true);
  const vrm = { scene: root, update() {}, meta: { metaVersion: vrm0 ? "0" : "1" }, humanoid: {
    humanBones: nodes, getNormalizedBoneNode: (name: string) => nodes[name],
  } };
  const basis = vrm0 ? new THREE.Quaternion(0, 1, 0, 0) : new THREE.Quaternion();
  const baseline = new Map(Object.values(nodes).map((b: any) => [b, b.quaternion.clone()]));
  function reset() {
    for (const [bone, quat] of baseline) (bone as any).quaternion.copy(quat);
    scene.updateMatrixWorld(true);
  }
  const position = (name: string) => nodes[name].getWorldPosition(new THREE.Vector3());
  const world = (name: string) => nodes[name].getWorldQuaternion(new THREE.Quaternion());
  const solver = C.createClipWorldSolvers(THREE, vrm, basis);
  const options = { THREE, scene, vrm, getProps: () => [] };
  function frame(side = "right") {
    const wrist = position(side + "Hand"), index = position(side + "IndexProximal");
    const little = position(side + "LittleProximal"), middle = index.clone().add(little).multiplyScalar(.5);
    const result: any = {};
    assert.ok(C.vrmCoLeadPose.computePalmFrame(wrist, index, middle, little, side, result));
    return { ...result, midpoint: middle, wrist };
  }
  function target(rotation: any, side = "right", authoredLength = Math.hypot(.07, .03)) {
    const point = position(side + "UpperArm").add(new THREE.Vector3(side === "right" ? -.18 : .18, -.12, .16));
    const offset = (x: number) => new THREE.Vector3(x, authoredLength, 0).applyQuaternion(rotation).add(point).toArray();
    return { effector: side === "right" ? "hand_r" : "hand_l", point: point.toArray(),
      palmIndex: offset(side === "right" ? .02 : -.02), palmLittle: offset(side === "right" ? -.02 : .02),
      pole: point.clone().add(new THREE.Vector3(side === "right" ? -.3 : .3, -.25, -.1)).toArray(),
      rotation: [0, 0, 0, 1], avoid: false, tip: "wrist", solver: "two_bone" } as any;
  }
  function matches(rotation: any, side = "right") {
    const got = frame(side);
    for (const [name, axis] of [["palmX", [1, 0, 0]], ["palmY", [0, 1, 0]], ["palmZ", [0, 0, 1]]] as const) {
      const expected = new THREE.Vector3(...axis).applyQuaternion(rotation);
      assert.ok(expected.distanceTo(new THREE.Vector3(got[name].x, got[name].y, got[name].z)) < tolerance, name);
    }
  }
  const snapshot = () => ["Shoulder", "UpperArm", "LowerArm", "Hand"].map(name => world("right" + name).toArray());
  return { THREE, C, nodes, vrm, basis, solver, options, reset, position, world, frame, target, matches, snapshot };
}

function parity(a: number[][], b: number[][]) {
  for (let i = 0; i < a.length; i++) {
    const sign = a[i]!.reduce((sum, x, j) => sum + x * b[i]![j]!, 0) < 0 ? -1 : 1;
    assert.ok(Math.hypot(...a[i]!.map((x, j) => x - sign * b[i]![j]!)) < tolerance / 2, "bone " + i);
  }
}

test("four-point palm matches authored world frame on both hands and VRM bases, overriding rot", async () => {
  for (const vrm0 of [false, true]) {
    const f = await fixture(1, vrm0);
    const rotation = new f.THREE.Quaternion().setFromEuler(new f.THREE.Euler(.5, -.7, .3));
    for (const side of ["left", "right"]) {
      f.reset(); const target = f.target(rotation, side);
      if (side === "left") delete target.solver;
      f.solver.arm(target, 1, undefined, f.solver.createArmState());
      f.matches(rotation, side);
      assert.ok(f.position(side + "Hand").distanceTo(new f.THREE.Vector3().fromArray(target.point)) < tolerance);
    }
  }
});

test("hand-size retargeting keeps authored MCP midpoint contact and leaves equal size wrist unchanged", async () => {
  for (const scale of [.5, 1, 1.7]) {
    const f = await fixture(scale), rotation = new f.THREE.Quaternion().setFromEuler(new f.THREE.Euler(.3, .2, -.4));
    const authoredLength = Math.hypot(.07, .03), target = f.target(rotation, "right", authoredLength);
    const contact = new f.THREE.Vector3().fromArray(target.palmIndex).add(new f.THREE.Vector3().fromArray(target.palmLittle)).multiplyScalar(.5);
    const expectedWrist = new f.THREE.Vector3().fromArray(target.point).add(
      new f.THREE.Vector3(0, authoredLength * (1 - scale), 0).applyQuaternion(rotation));
    f.solver.arm(target, 1, undefined, f.solver.createArmState());
    f.matches(rotation);
    assert.ok(f.frame().midpoint.distanceTo(contact) < tolerance, "contact at scale " + scale);
    assert.ok(f.frame().wrist.distanceTo(expectedWrist) < tolerance, "wrist at scale " + scale);
  }
});

test("degenerate/missing palm input and excluded solver/tip/pin paths equal written-rotation fallback", async () => {
  for (const missing of [false, true]) {
    const f = await fixture(1, false, missing), q = new f.THREE.Quaternion().setFromEuler(new f.THREE.Euler(.2, .4, -.6));
    const target = f.target(q);
    target.rotation = q.toArray();
    const variants = missing ? [{}] : [
      { palmLittle: target.palmIndex }, { palmIndex: target.point, palmLittle: target.point },
      { palmIndex: [NaN, 0, 0] }, { palmLittle: undefined },
      { palmIndex: [1e308, 1e308, 1e308], palmLittle: [1e308, 1e308, 1e308] },
      { palmIndex: [0, 0, 0], palmLittle: [0, 0, 0] },
      { palmIndex: [target.point[0], target.point[1] + .1, target.point[2]],
        palmLittle: [target.point[0], target.point[1] + .2, target.point[2]] },
      { solver: "phone_tap" }, { solver: "desk_lock" }, { solver: "desk_reach" },
      { tip: "index" }, { pinned: true },
    ];
    for (const patch of variants) {
      const input = { ...target, ...patch };
      f.reset();
      f.solver.arm({ ...input, palmIndex: undefined, palmLittle: undefined }, 1, undefined, f.solver.createArmState());
      const expected = f.snapshot(); f.reset();
      assert.doesNotThrow(() => f.solver.arm(input, 1, undefined, f.solver.createArmState()));
      parity(f.snapshot(), expected);
    }
  }
});

test("four-point sweep preserves lifted twist and conditioned-pole continuity", async context => {
  const f = await fixture(), state = f.solver.createArmState();
  const seed = f.target(new f.THREE.Quaternion());
  f.solver.arm({ ...seed, palmIndex: undefined, palmLittle: undefined }, 1, undefined, state);
  const base = new f.THREE.Quaternion().fromArray(state.lower);
  const axis = f.nodes.rightHand.position.clone().normalize();
  // Convert desired hand orientation into the avatar's actual local palm frame.
  f.reset();
  const pf = f.frame(), matrix = new f.THREE.Matrix4().makeBasis(
    new f.THREE.Vector3(pf.palmX.x, pf.palmX.y, pf.palmX.z),
    new f.THREE.Vector3(pf.palmY.x, pf.palmY.y, pf.palmY.z),
    new f.THREE.Vector3(pf.palmZ.x, pf.palmZ.y, pf.palmZ.z));
  const avatarLocal = f.world("rightHand").invert().multiply(new f.THREE.Quaternion().setFromRotationMatrix(matrix));
  let previous: any, max = 0;
  const twistState = f.solver.createArmState();
  for (let i = 0; i <= 1440; i++) {
    f.reset();
    const hand = base.clone().multiply(new f.THREE.Quaternion().setFromAxisAngle(axis, -.9 * Math.PI + i * Math.PI / 180));
    const rotation = hand.clone().multiply(avatarLocal), target = f.target(rotation);
    f.solver.arm(target, 1, undefined, twistState); f.matches(rotation);
    const lower = f.world("rightLowerArm");
    if (previous) max = Math.max(max, lower.angleTo(previous));
    previous = lower;
    assert.ok(f.snapshot().flat().every(Number.isFinite));
  }
  assert.ok(twistState.twist > 6 * Math.PI, "unwrapped branch survives multiple turns");
  assert.ok(max < .009, "half-angle increment: " + max);
  // Reuse the near-collinear continuity assertion with an authored palm.
  let maxPole = 0; previous = undefined;
  const poleState = f.solver.createArmState();
  for (let i = 0; i <= 1800; i++) {
    f.reset();
    const angle = -.4 + .8 * i / 1800;
    const shoulder = f.position("rightUpperArm"), target = f.target(new f.THREE.Quaternion());
    const next = shoulder.clone().add(new f.THREE.Vector3(-Math.cos(angle), Math.sin(angle), 0).multiplyScalar(.35));
    const shift = next.clone().sub(new f.THREE.Vector3().fromArray(target.point));
    target.point = next.toArray();
    for (const key of ["palmIndex", "palmLittle"]) target[key] = new f.THREE.Vector3().fromArray(target[key]).add(shift).toArray();
    target.pole = shoulder.clone().add(new f.THREE.Vector3(-1, 0, 0)).toArray();
    f.solver.arm(target, 1, undefined, poleState);
    const upper = f.world("rightUpperArm");
    if (previous) maxPole = Math.max(maxPole, upper.angleTo(previous));
    previous = upper;
  }
  assert.ok(maxPole < .12, "singularity angular step: " + maxPole);
  context.diagnostic(JSON.stringify({ maxTwistStep: max, maxPoleStep: maxPole }));
});

test("palm targets retain solved-pose blendFrom/blendAlpha endpoints", async () => {
  const f = await fixture(), q = new f.THREE.Quaternion().setFromEuler(new f.THREE.Euler(.4, -.2, .3));
  const incoming = f.target(q), outgoing = { ...incoming, solver: "desk_lock", palmIndex: undefined, palmLittle: undefined };
  const names = ["rightShoulder", "rightUpperArm", "rightLowerArm", "rightHand"];
  const poses: number[][][] = [];
  for (const target of [outgoing, incoming]) {
    f.reset(); f.solver.arm(target, 1, undefined, f.solver.createArmState());
    poses.push(names.map(name => f.nodes[name].quaternion.toArray()));
  }
  for (const alpha of [0, .5, 1]) {
    f.reset();
    f.solver.arm({ ...incoming, blendFrom: outgoing, blendAlpha: alpha }, 1, undefined, f.solver.createArmState());
    const expected = poses[0]!.map((a, i) => new f.THREE.Quaternion().fromArray(a)
      .slerp(new f.THREE.Quaternion().fromArray(poses[1]![i]), alpha).toArray());
    parity(names.map(name => f.nodes[name].quaternion.toArray()), expected);
  }
});

test("live clip rig and Studio preview four-point solves agree within scrub tolerance", async () => {
  const live = await fixture(1.3), studio = await fixture(1.3);
  const q = new live.THREE.Quaternion().setFromEuler(new live.THREE.Euler(.3, -.4, .7));
  const target = live.target(q);
  const point = (v: number[]) => ["add", ["pos_of", "hips"], [v[0], v[1]! - 1, v[2]]];
  const document = { schema: "ws-companion-clip/v2", key: "palm", dur: 4, fade: [0, "hold"], steps: [
    ["ik", "hand_r", point(target.point), { rot: [12, 34, 56], pole: point(target.pole), avoid: false,
      palm_index: point(target.palmIndex), palm_little: point(target.palmLittle) }],
  ] };
  const program = engine.compileClosure(await engine.loadClipClosure("palm", () => JSON.stringify(document)));
  const playback = engine.createPlayback(program), rig = live.C.createClipRig(engine, live.options);
  const preview = studio.C.rigStudioPreview.createClip(studio.options), asset = { engine, program, document };
  const targets = live.C.rigStudioPreview.neutralTargets();
  for (const time of [.13, .8, 2.1, .4, 3.7]) {
    rig.frame((inputs: any) => playback.eval(time, inputs, { scrub: true }).sources, {
      total: time, dt: 0, scrub: true, targets,
      continuity: { key: playback, inputs: targets, time, duration: 4, loop: null, periodic: playback.periodic,
        at: (t: number, inputs: any) => playback.eval(t, inputs, { scrub: true }).sources },
    });
    preview.sample(asset, time, 0);
    parity(live.snapshot(), studio.snapshot()); live.matches(q); studio.matches(q);
  }
  const player = engine.createPlayer(); player.play(program, { immediate: true });
  for (let i = 0; i < 90; i++) {
    const dt = [.007, .031, .018][i % 3]!;
    const config: any = { total: i * dt, dt, targets };
    rig.frame((inputs: any) => {
      const sources = player.frame(dt, inputs); config.continuity = player.continuity(); return sources;
    }, config);
    preview.sample(asset, player.continuity()!.time, 0);
    parity(live.snapshot(), studio.snapshot());
  }
  rig.dispose(); preview.dispose();
});

test("four-point hot path reuses Three scratch and palm geometry joins rest signature", async () => {
  const f = await fixture();
  let allocations = 0;
  const tracked = { ...f.THREE };
  for (const name of ["Vector3", "Quaternion", "Matrix4"]) tracked[name] = class extends f.THREE[name] {
    constructor(...args: any[]) { super(...args); allocations++; }
  };
  const solver = f.C.createClipWorldSolvers(tracked, f.vrm, f.basis), state = solver.createArmState();
  const target = f.target(new f.THREE.Quaternion()), before = allocations;
  for (let i = 0; i < 100; i++) { f.reset(); solver.arm(target, 1, undefined, state); }
  assert.equal(allocations, before);
  f.nodes.rightIndexProximal.position.y += .001;
  assert.notEqual(f.C.createClipWorldSolvers(tracked, f.vrm, f.basis).restSignature, solver.restSignature);
});
