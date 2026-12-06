import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";
import test from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { sampleTrack } from "./track.ts";
import { validateClipV2 } from "./validate.ts";
import { planStages } from "./stage-plan.ts";
import { eulerXYZ, inverse, multiply, rotate, scale, sub, add } from "./math.ts";
import type { Quat, Vec3 } from "./math.ts";

const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const raw = (steps: unknown[]) => JSON.stringify({ schema: "ws-companion-clip/v2", key: "probe",
  dur: 1, mask: "full", fade: [0, "hold"], steps });
async function program(steps: unknown[]) {
  return engine.compileClosure(await engine.loadClipClosure("probe", () => raw(steps)));
}
const neutral = {};
async function fixture(metaVersion = "1") {
  const { THREE } = await import(new URL("companion-vrm-runtime.mjs", assets).href);
  let allocations = 0;
  const tracked = { ...THREE };
  for (const name of ["Vector3", "Quaternion", "Matrix4", "Euler"]) {
    tracked[name] = class extends THREE[name] { constructor(...args: any[]) { super(...args); allocations++; } };
  }
  const C: any = {};
  const ctx = createContext({ window: { WsCompanion: C } });
  for (const suffix of ["solvers", "rig"]) runInContext(readFileSync(new URL(
    "dashboard-companion-vrm-clip-" + suffix + ".js", assets), "utf8"), ctx);
  const scene = new THREE.Scene(), avatar = new THREE.Group(), nodes: any = {};
  scene.add(avatar);
  if (metaVersion === "0") avatar.rotation.y = Math.PI;
  const bone = (name: string, parent: any, xyz: number[]) => {
    const b = new THREE.Bone(); b.position.fromArray(xyz);
    if (metaVersion === "0") { b.position.x *= -1; b.position.z *= -1; }
    parent.add(b); nodes[name] = b; return b;
  };
  const hips = bone("hips", avatar, [0, 1, 0]), chest = bone("chest", hips, [0, .25, 0]);
  bone("head", chest, [0, .25, 0]);
  for (const side of ["left", "right"]) {
    const sign = side === "left" ? 1 : -1;
    const shoulder = bone(side + "Shoulder", chest, [sign * .12, .04, 0]);
    const upper = bone(side + "UpperArm", shoulder, [sign * .06, 0, 0]);
    const lower = bone(side + "LowerArm", upper, [sign * .22, -.05, .02]);
    const hand = bone(side + "Hand", lower, [sign * .10, -.12, .18]);
    const finger = bone(side + "IndexProximal", hand, [0, 0, .035]);
    const mid = bone(side + "IndexIntermediate", finger, [0, 0, .025]);
    bone(side + "IndexDistal", mid, [0, 0, .02]);
  }
  const laptop = new THREE.Group(); laptop.name = "ws-colead-laptop"; laptop.scale.setScalar(1.7);
  laptop.position.set(0, 1.05, .24); scene.add(laptop); scene.updateMatrixWorld(true);
  const vrm = { scene, meta: { metaVersion }, humanoid: {
    humanBones: nodes, getNormalizedBoneNode: (name: string) => nodes[name]
  } };
  let replaySteps = 0, mixerCount = 0;
  const rigEngine = { createMixer(host: any) {
    const replay = mixerCount++ === 1, mixer = engine.createMixer(host);
    return { frame(sources: any, time: any) { if (replay) replaySteps++; return mixer.frame(sources, time); } };
  } };
  const rig = C.createClipRig(rigEngine, { THREE: tracked, scene, vrm, getProps: () => [laptop],
    propPoint: () => laptop.localToWorld(new THREE.Vector3(0, .02, 0)) });
  const quats = (): number[][] => ["left", "right"].flatMap(side => ["Shoulder", "UpperArm", "LowerArm", "Hand"]
    .map(part => nodes[side + part].quaternion.toArray()));
  function hand(side: string, tip = "wrist") {
    const node = nodes[side + "Hand"];
    let position = node.getWorldPosition(new THREE.Vector3());
    if (tip === "index") {
      position = nodes[side + "IndexDistal"].getWorldPosition(new THREE.Vector3());
      position.addScaledVector(position.clone().sub(nodes[side + "IndexIntermediate"].getWorldPosition(new THREE.Vector3())), .65);
    }
    return { position: position.toArray() as Vec3,
      rotation: node.getWorldQuaternion(new THREE.Quaternion()).toArray() as Quat };
  }
  function frame(playback: any, t: number, scrub = true, targets = neutral, explicitInputs = true) {
    rig.frame((host: any) => playback.eval(t, host, { scrub }).sources, {
      total: t, dt: scrub ? 0 : 1 / 60, scrub, targets,
      continuity: { key: playback, inputs: explicitInputs ? targets : undefined, time: t, duration: playback.info.duration / 1000,
        periodic: playback.periodic,
        loop: Array.isArray(playback.info.loop) ? playback.info.loop.map((n: number) => n / 1000) : null,
        at: (time: number, host: any) => playback.eval(time, host, { scrub: true }).sources }
    });
  }
  function anchor() {
    return { position: laptop.localToWorld(new THREE.Vector3(0, .02, 0)).toArray() as Vec3,
      rotation: laptop.getWorldQuaternion(new THREE.Quaternion()).toArray() as Quat,
      relativeScale: laptop.getWorldScale(new THREE.Vector3()).x };
  }
  return { THREE, C, nodes, scene, vrm, rig, hand, frame, anchor, quats, allocations: () => allocations, replayCount: () => replaySteps };
}
function near(a: readonly number[], b: readonly number[], epsilon = 1e-8) {
  assert.ok(Math.hypot(...a.map((v, i) => v - b[i]!)) < epsilon, JSON.stringify({ a, b }));
}
function samePose(a: number[][], b: number[][]) { a.forEach((q, i) => near(q, b[i]!)); }
const placement = ["prop", "laptop", ["world", ["add", ["pos_of", "hips"], [0, .05, .24]]], { show: true }];
const move = [["at", .2], ["prop", "laptop", ["world", ["add", ["pos_of", "hips"], [.005, .07, .23]]],
  { rot: [0, 4, 1], dur: .5 }]];
const desk = (side: string) => ["ik", side, ["pos_of", "laptop#keyboard"], { solver: "desk_reach" }];
function pins(tip?: string, options = {}) {
  return [placement, desk("hand_l"), desk("hand_r"), ["at", .04],
    ...["hand_l", "hand_r"].map(side => ["ik", side, ["pin", "laptop#keyboard"],
      { solver: "two_bone", dur: .1, ...(tip ? { tip } : {}), ...options }]), ...move];
}

test("pin validation, compilation and prop dependency ordering retain legacy form", async () => {
  for (const target of [["pin"], ["pin", "laptop#keyboard"]]) {
    validateClipV2(raw([["ik", "hand_l", target]]));
  }
  for (const target of [["pin", ""], ["pin", 123], ["pin", null], ["pin", ["pos_of", "hips"]], ["pin", "a", "b"]]) {
    assert.throws(() => validateClipV2(raw([["ik", "hand_l", target]])));
  }
  const p = await program(pins());
  const sources = engine.createPlayback(p).eval(.3, { anchor: () => undefined }, { scrub: true }).sources;
  const inputs = sources.flatMap(s => s.tracks.map(track => ({ ...track,
    name: track.cue.kind === "prop" ? track.cue.name : track.cue.kind === "ik" ? track.cue.effector : "" })));
  const ordered = planStages(inputs).map(p => p.node.key);
  assert.equal(ordered[0], "prop:laptop");
  const cue = p.clips.get("probe")!.tracks.get("ik:hand_l")![1]!;
  assert.ok(cue.kind === "ik");
  assert.deepEqual(cue.target, { kind: "pin", anchor: "laptop#keyboard" });
  assert.ok(cue.anchors.some(a => a.name === "laptop#keyboard"));
});

for (const tip of [undefined, "index"]) test("anchor pin rigid follow and exact cold/reverse/live parity: " + (tip ?? "wrist"), async () => {
  const p = await program(pins(tip)), playback = engine.createPlayback(p), live = await fixture();
  const outgoing = await fixture(), prior = engine.createPlayback(await program([placement, desk("hand_l"), desk("hand_r"), ...move]));
  outgoing.frame(prior, .04);
  live.frame(playback, .04);
  samePose(live.quats(), outgoing.quats());
  const captured = ["left", "right"].map(side => outgoing.hand(side, tip));
  const at = live.anchor();
  const local = captured.map(h => ({
    position: scale(rotate(sub(h.position, at.position), inverse(at.rotation)), 1 / at.relativeScale),
    rotation: multiply(inverse(at.rotation), h.rotation)
  }));
  const samples = [.04, .041, .05, .09, .14, .201, .37, .7, .91];
  const expected: number[][][] = [];
  for (const t of samples) {
    const cold = await fixture(); cold.frame(engine.createPlayback(p), t); expected.push(cold.quats());
    live.frame(playback, t, false); samePose(live.quats(), cold.quats());
    if (t >= .14) {
      const a = live.anchor();
      for (const [i, side] of ["left", "right"].entries()) {
        const h = live.hand(side, tip);
        near(h.position, add(a.position, rotate(scale(local[i]!.position, a.relativeScale), a.rotation)), 1e-6);
        near(h.rotation, multiply(a.rotation, local[i]!.rotation), 1e-7);
      }
      assert.ok(live.hand("left").position[0] > live.hand("right").position[0], "wrists retain their sides");
    }
    cold.rig.dispose();
  }
  for (const i of [8, 3, 6, 0, 4, 1]) {
    live.frame(playback, samples[i]!); samePose(live.quats(), expected[i]!);
  }
  live.rig.dispose(); outgoing.rig.dispose();
});

test("anchor pin offset and rotation nudges compose in captured grip frame", async () => {
  const p = await program(pins(undefined, { offset: [.003, -.002, .004], rot: [2, 3, -1] }));
  const initial = await fixture(), prior = engine.createPlayback(await program([placement, desk("hand_l"), desk("hand_r")]));
  initial.frame(prior, .04);
  const entry = initial.hand("left"), a = initial.anchor();
  const localPos = scale(rotate(sub(entry.position, a.position), inverse(a.rotation)), 1 / a.relativeScale);
  const localRot = multiply(inverse(a.rotation), entry.rotation);
  const f = await fixture(); f.frame(engine.createPlayback(p), .7);
  const current = f.anchor(), grip = multiply(current.rotation, localRot);
  near(f.hand("left").position, add(add(current.position, rotate(scale(localPos, current.relativeScale), current.rotation)),
    rotate([.003, -.002, .004], grip)), 1e-6);
  near(f.hand("left").rotation, multiply(grip, eulerXYZ([2, 3, -1])), 1e-7);
  f.rig.dispose(); initial.rig.dispose();
});

test("solver and tip switches slerp solved local bone poses from the same FK baseline without scratch allocations", async () => {
  const f = await fixture(), { THREE, nodes, C, vrm } = f;
  const solver = C.createClipWorldSolvers(THREE, vrm, new THREE.Quaternion());
  const names = ["rightShoulder", "rightUpperArm", "rightLowerArm", "rightHand"];
  const baseline = names.map(n => nodes[n].quaternion.clone());
  function reset() { names.forEach((n, i) => nodes[n].quaternion.copy(baseline[i])); f.scene.updateMatrixWorld(true); }
  const a: any = { kind: "ik", effector: "hand_r", point: [0, 1.08, .24], split: .5,
    tip: "wrist", solver: "desk_reach", avoid: true };
  const b: any = { ...a, point: [-.35, 1.02, .25], solver: "two_bone", rotation: [0, 0, 0, 1] };
  for (const incoming of [b, { ...b, solver: "desk_reach", tip: "index" }]) {
    reset(); solver.arm(a, 1, undefined, solver.createArmState());
    const outgoing = names.map(n => nodes[n].quaternion.clone());
    reset(); solver.arm(incoming, 1, undefined, solver.createArmState());
    const endpoint = names.map(n => nodes[n].quaternion.clone());
    let previous = 0;
    const allocations = f.allocations();
    for (const alpha of [.00001, .001, .05, .5, .95, .9999]) {
      reset(); solver.arm({ ...incoming, blendFrom: a, blendAlpha: alpha }, 1, undefined, solver.createArmState());
      names.forEach((n, i) => {
        near(nodes[n].quaternion.toArray(), outgoing[i].clone().slerp(endpoint[i], alpha).toArray(), 1e-9);
      });
      const distance = outgoing[2].angleTo(nodes.rightLowerArm.quaternion);
      assert.ok(distance + 1e-9 >= previous); previous = distance;
    }
    assert.equal(f.allocations(), allocations, "solves create no Three scratch objects");
  }
  f.rig.dispose();
});

test("timed solver switch is continuous at off-grid boundary and deterministic through interruption", async () => {
  const steps = [placement, desk("hand_l"), desk("hand_r"), ["at", .04],
    ...["hand_l", "hand_r"].map(side => ["ik", side, ["rel", "hips", side === "hand_l" ? .4 : -.4, .05, .25],
      { solver: "two_bone", rot: [0, 0, 0], dur: .5, ease: "ease_in_out" }]), ...move];
  const p = await program(steps), playback = engine.createPlayback(p), f = await fixture();
  const times = [.039, .04, .041, .05, .29, .539, .54];
  const poses: number[][][] = [];
  for (const t of times) {
    f.frame(playback, t, false); poses.push(f.quats());
    const cold = await fixture(); cold.frame(engine.createPlayback(p), t); samePose(f.quats(), cold.quats()); cold.rig.dispose();
    if (t === .04 || t === .041 || t === .05) {
      const delta = Math.max(...f.quats().map((q, i) => Math.hypot(...q.map((v, j) => v - poses[0]![i]![j]!))));
      assert.ok(delta < .005, "no entry snap at " + t + ": " + delta);
    }
  }
  for (let i = times.length - 1; i >= 0; i--) { f.frame(playback, times[i]!); samePose(f.quats(), poses[i]!); }
  const interrupted = await program([...steps.slice(0, -move.length), ["at", .19],
    ["ik", "hand_r", ["rel", "hips", -.3, .15, .25], { solver: "desk_lock", dur: .2 }], ...move]);
  const ip = engine.createPlayback(interrupted);
  for (const t of [.19, .191, .23, .39, .192]) {
    f.frame(ip, t, false); const cold = await fixture(); cold.frame(engine.createPlayback(interrupted), t);
    samePose(f.quats(), cold.quats()); cold.rig.dispose();
  }
  const sampled = engine.createPlayback(p).eval(.05, { anchor: () => undefined }, { scrub: true }).sources[0]!.tracks
    .find(t => t.cue.kind === "ik" && t.cue.effector === "hand_l")!;
  const channel = sampleTrack(sampled, {});
  assert.equal(channel, undefined, "missing anchors skip the sample safely");
  f.rig.dispose();
});

test("pins inside delayed and sped-up child clips capture on the root timeline", async () => {
  const steps = pins();
  steps.splice(4, 0, ["prop", "laptop", ["world", ["add", ["pos_of", "hips"], [.002, .06, .24]]], { show: true }]);
  const childProgram = await program(steps), childRaw = raw(steps);
  for (const speed of [.3, .5, .7, 2, 3]) {
    const rootRaw = JSON.stringify({ schema: "ws-companion-clip/v2", key: "root", dur: 3,
      mask: "full", fade: [0, "hold"], steps: [["at", .1], ["blend", "probe", { speed }]] });
    const p = engine.compileClosure(await engine.loadClipClosure("root", (_kind, ref) => ref === "root" ? rootRaw : childRaw));
    const nested = await fixture(), direct = await fixture();
    const playback = engine.createPlayback(p), child = engine.createPlayback(childProgram);
    for (const t of [.04, .05, .14, .37, .7, .91, .04]) {
      nested.frame(playback, .1 + t / speed);
      direct.frame(child, t);
      samePose(nested.quats(), direct.quats());
    }
    nested.rig.dispose(); direct.rig.dispose();
  }
});

test("immediate pin captures the solved wrist or index point without entry displacement", async () => {
  for (const tip of [undefined, "index"]) {
    const prior = await fixture(), f = await fixture();
    prior.frame(engine.createPlayback(await program([placement, desk("hand_l"), desk("hand_r")])), .04);
    f.frame(engine.createPlayback(await program(pins(tip, { dur: 0 }))), .04);
    for (const side of ["left", "right"]) {
      near(f.hand(side, tip).position, prior.hand(side, tip).position, 1e-7);
      near(f.hand(side, tip).rotation, prior.hand(side, tip).rotation, 1e-7);
    }
    f.rig.dispose(); prior.rig.dispose();
  }
});

test("same solver and tip or duration zero keep the numeric target interpolation path", async () => {
  const host = { anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: [0, 0, 0, 1] as Quat }) };
  for (const change of [{ solver: "two_bone", dur: .5 }, { solver: "desk_reach", dur: 0 }]) {
    const p = await program([["ik", "hand_l", ["rel", "hips", .2, .1, .2]],
      ["at", .04], ["ik", "hand_l", ["rel", "hips", .4, .2, .4], change]]);
    const track = engine.createPlayback(p).eval(.29, host, { scrub: true }).sources[0]!.tracks[0]!;
    const sampled = sampleTrack(track, {});
    assert.ok(sampled?.kind === "ik");
    assert.equal(sampled.blendFrom, undefined);
    near(sampled.point, change.dur === 0 ? [.4, .2, .4] : [.3, .15, .3]);
  }
});

test("captured local grip follows changing anchor scale and preserves authored pole", async () => {
  const p = await program([["ik", "hand_l", ["pin", "laptop#keyboard"],
    { pole: ["rel", "hips", .3, -.2, .1], offset: [.01, 0, 0], rot: [0, 3, 0] }]]);
  const entry = { position: [.1, .2, .3] as Vec3, rotation: eulerXYZ([10, 20, 30]), relativeScale: 1.7 };
  const captured = { position: [.4, .6, .5] as Vec3, rotation: eulerXYZ([20, 15, 5]) };
  const current = { position: [-.2, .3, .1] as Vec3, rotation: eulerXYZ([15, -30, 5]), relativeScale: 2.4 };
  const inputs = { anchor: (name: string) => name === "hips"
    ? { position: [0, 0, 0] as Vec3, rotation: [0, 0, 0, 1] as Quat } : current };
  const track = engine.createPlayback(p).eval(.4, inputs, { scrub: true }).sources[0]!.tracks[0]!;
  const sampled = sampleTrack(track, { capturePin: () => ({ anchor: entry, effector: captured }) });
  assert.ok(sampled?.kind === "ik");
  const pos = scale(rotate(sub(captured.position, entry.position), inverse(entry.rotation)), 1 / entry.relativeScale);
  const rot = multiply(current.rotation, multiply(inverse(entry.rotation), captured.rotation));
  near(sampled.point, add(add(current.position, rotate(scale(pos, current.relativeScale), current.rotation)), rotate([.01, 0, 0], rot)));
  near(sampled.rotation!, multiply(rot, eulerXYZ([0, 3, 0])));
  near(sampled.pole!, [.3, -.2, .1]);
});

test("overshooting eases stay on solved-pose endpoints instead of extrapolating Cartesian targets", async () => {
  const host = { anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: [0, 0, 0, 1] as Quat }) };
  for (const ease of ["ease_out_back", "spring"]) {
    const p = await program([desk("hand_r"), ["at", .04],
      ["ik", "hand_r", ["rel", "hips", -.4, .1, .2], { solver: "two_bone", dur: .5, ease }]]);
    const playback = engine.createPlayback(p);
    for (let t = .041; t < .54; t += .007) {
      const sample = sampleTrack(playback.eval(t, host, { scrub: true }).sources[0]!.tracks[0]!, {});
      assert.ok(sample?.kind === "ik");
      near(sample.point, [-.4, .1, .2]);
      assert.ok(sample.blendAlpha === undefined || sample.blendAlpha >= 0 && sample.blendAlpha <= 1);
    }
  }
});

test("IK-off and long interrupted same-solver chains retain the complete outgoing pose on cold seeks", async () => {
  const start = [placement, desk("hand_r"), ["at", .04],
    ["ik", "hand_r", ["rel", "hips", -.35, .1, .25], { solver: "two_bone", dur: .5 }]];
  const chains = [
    [...start, ["at", .09], ["ik_off", "hand_r", { dur: .2 }]],
    [...start, ["at", .09], ["ik", "hand_r", ["rel", "hips", -.3, .1, .25], { dur: .3 }],
      ["at", .14], ["ik", "hand_r", ["rel", "hips", -.32, .1, .25], { dur: .3 }]]
  ];
  for (const steps of chains) {
    const p = await program(steps), playback = engine.createPlayback(p), live = await fixture();
    const expected: number[][][] = [];
    const times = [.039, .04, .05, .09, .10, .14, .15, .23, .29, .44, .10];
    for (const t of times) {
      const cold = await fixture(); cold.frame(engine.createPlayback(p), t);
      expected.push(cold.quats()); live.frame(playback, t, false);
      samePose(live.quats(), cold.quats()); cold.rig.dispose();
    }
    for (let i = times.length - 1; i >= 0; i--) {
      live.frame(playback, times[i]!); samePose(live.quats(), expected[i]!);
    }
    live.rig.dispose();
  }
});

test("periodic pin captures reuse bounded canonical replay across loop cycles", async () => {
  const doc = JSON.parse(raw(pins())); doc.loop = true;
  const p = engine.compileClosure(await engine.loadClipClosure("probe", () => JSON.stringify(doc)));
  const f = await fixture(), playback = engine.createPlayback(p);
  f.frame(playback, .37); const expected = f.quats(), first = f.replayCount();
  for (const t of [1.37, 4.37, 10.37, .37]) {
    f.frame(playback, t); samePose(f.quats(), expected);
  }
  assert.ok(f.replayCount() - first < 10, "looped pins reuse entry captures and checkpoints");
  f.rig.dispose();
});

test("VRM0 wrist and index captures preserve solved world grip at entry and follow the prop", async () => {
  for (const tip of [undefined, "index"]) {
    const f = await fixture("0"), prior = await fixture("0");
    prior.frame(engine.createPlayback(await program([placement, desk("hand_l"), desk("hand_r")])), .04);
    const p = await program(pins(tip, { dur: 0 })), playback = engine.createPlayback(p);
    f.frame(playback, .04);
    const a = f.anchor(), captured = prior.hand("left", tip);
    near(f.hand("left", tip).position, captured.position, 1e-7);
    near(f.hand("left", tip).rotation, captured.rotation, 1e-7);
    const localPos = scale(rotate(sub(captured.position, a.position), inverse(a.rotation)), 1 / a.relativeScale);
    const localRot = multiply(inverse(a.rotation), captured.rotation);
    f.frame(playback, .7);
    const moved = f.anchor();
    near(f.hand("left", tip).position, add(moved.position, rotate(scale(localPos, moved.relativeScale), moved.rotation)), 1e-6);
    near(f.hand("left", tip).rotation, multiply(moved.rotation, localRot), 1e-7);
    f.rig.dispose(); prior.rig.dispose();
  }
});

test("outgoing player clip pins use their own replay closure during an active clip crossfade", async () => {
  const oldProgram = await program(pins()), nextProgram = await program([["bone", "head", 10, 0, 0]]);
  const live = await fixture(), player = engine.createPlayer();
  player.play(oldProgram, { immediate: true });
  let lastSources: any;
  function tick(dt: number) {
    const config: any = { total: 0, dt, targets: neutral };
    live.rig.frame((inputs: any) => {
      const sources = player.frame(dt, inputs); lastSources = sources; config.continuity = player.continuity(); return sources;
    }, config);
  }
  tick(.02); player.play(nextProgram);
  tick(.03); // Outgoing pin first enters while active's continuity belongs to nextProgram.
  const reference = await fixture(), oldPlayback = engine.createPlayback(oldProgram), weight = lastSources[0].weight;
  reference.rig.frame((host: any) => oldPlayback.eval(.05, host, { weight }).sources, {
    total: .05, dt: .03, targets: neutral,
    continuity: { key: oldPlayback, inputs: neutral, time: .05, duration: 1, loop: null,
      at: (t: number, host: any) => oldPlayback.eval(t, host, { scrub: true }).sources }
  });
  for (const side of ["left", "right"]) {
    near(live.hand(side).position, reference.hand(side).position, 1e-7);
    near(live.hand(side).rotation, reference.hand(side).rotation, 1e-7);
  }
  reference.rig.dispose();
  const author = live.rig.authorFrame();
  const previous = live.hand("left");
  const captured = author.host.capturePin("hand_l", .04, "laptop#keyboard", "wrist");
  near(captured.effector.position, previous.position, 1e-7);
  live.rig.dispose();
});

test("pin memories and entry caches invalidate together for changed inputs and solver versions", async () => {
  const p = await program(pins()), f = await fixture(), playback = engine.createPlayback(p);
  const targets = { chest: [0, 0, 0] };
  f.frame(playback, .4, false, targets, false);
  const initial = f.hand("left").position;
  targets.chest[0] = .07;
  f.frame(playback, .4, false, targets, false);
  const cold = await fixture(); cold.frame(engine.createPlayback(p), .4, false, targets, false);
  samePose(f.quats(), cold.quats());
  assert.notDeepEqual(f.hand("left").position, initial);
  const before = f.replayCount(); f.C.clipSolverVersion++;
  f.frame(playback, .4, false, targets, false);
  assert.ok(f.replayCount() > before, "solver revision rebuilds canonical states");
  samePose(f.quats(), cold.quats());
  f.rig.dispose(); cold.rig.dispose();
});

test("same-time named and legacy pins replace earlier cues without recursive entry capture", async () => {
  for (const target of [["pin", "hips"], ["pin"], ["pin", "laptop#keyboard"]]) {
    for (const at of [0, .04]) {
      const cues = [
        ["ik", "hand_r", target, { offset: [.02, 0, 0] }],
        ["ik", "hand_r", target],
        ["ik", "hand_r", target]
      ];
      const prefix = at ? [placement, desk("hand_r"), ["at", at]] : [];
      const p = await program([...prefix, ...cues]);
      const replaced = await program([...prefix, cues.at(-1)!]);
      const live = await fixture(), playback = engine.createPlayback(p);
      for (const time of [at, at + .001, .2, .7, at]) {
        const cold = await fixture(), single = await fixture();
        cold.frame(engine.createPlayback(p), time);
        single.frame(engine.createPlayback(replaced), time);
        live.frame(playback, time, false);
        assert.ok(cold.quats().flat().every(Number.isFinite));
        samePose(cold.quats(), single.quats());
        samePose(live.quats(), cold.quats());
        cold.rig.dispose(); single.rig.dispose();
      }
      live.rig.dispose();
    }
  }
});
