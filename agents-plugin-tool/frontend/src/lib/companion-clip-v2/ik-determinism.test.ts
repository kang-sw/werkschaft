import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { createContext, runInContext } from "node:vm";
import test from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { sampleTrack } from "./track.ts";

const { readAssetSource } = createRequire(import.meta.url)("../../../../internal/wsdashboard/testdata/asset-source.cjs");
const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const tolerance = 1e-6;
const neutral = {};
async function program(steps: unknown[], extra: Record<string, unknown> = {}) {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key: "probe", dur: 4,
    fade: [0, "hold"], mask: "touched", steps, ...extra });
  return engine.compileClosure(await engine.loadClipClosure("probe", () => raw));
}
async function fixture(sourceStep?: number) {
  const { THREE } = await import(new URL("companion-vrm-runtime.mjs", assets).href);
  let allocations = 0;
  const tracked = { ...THREE };
  for (const name of ["Vector3", "Quaternion", "Euler", "Matrix4"]) tracked[name] = class extends THREE[name] {
    constructor(...args: any[]) { super(...args); allocations++; }
  };
  const C: any = {};
  const checkpointMaps: Map<unknown, unknown>[] = [];
  class ObservedMap extends Map {
    override set(key: unknown, value: any) {
      if (typeof key === "number" && value?.hand_l && value?.hand_r && !checkpointMaps.includes(this)) checkpointMaps.push(this);
      return super.set(key, value);
    }
  }
  const context = createContext({ window: { WsCompanion: C }, Map: ObservedMap });
  for (const name of ["solvers", "rig"]) {
    let source = readAssetSource("wsdashboard", "dashboard-companion-vrm-clip-" + name + ".js");
    if (sourceStep && name === "rig") source = source.replace("const step = 1 / 30", "const step = " + sourceStep);
    runInContext(source, context);
  }
  const scene = new THREE.Scene(), nodes: any = {};
  function bone(name: string, parent: any, xyz: number[]) {
    const node = new THREE.Bone(); node.position.fromArray(xyz); parent.add(node); nodes[name] = node; return node;
  }
  const hips = bone("hips", scene, [0, 1, 0]), chest = bone("chest", hips, [0, .25, 0]);
  bone("head", chest, [0, .25, 0]);
  for (const side of ["left", "right"]) {
    const sign = side === "left" ? 1 : -1;
    const shoulder = bone(side + "Shoulder", chest, [sign * .12, .04, 0]);
    const upper = bone(side + "UpperArm", shoulder, [sign * .06, 0, 0]);
    const lower = bone(side + "LowerArm", upper, [sign * .26, -.09, 0]);
    bone(side + "Hand", lower, [sign * .23, -.08, 0]);
  }
  const props = ["phone", "laptop"].map(name => {
    const object = new THREE.Group(); object.name = "ws-colead-" + name;
    object.position.set(.2, .8, .3); object.visible = name === "laptop"; scene.add(object); return object;
  });
  scene.updateMatrixWorld(true);
  const vrm = { scene, meta: { metaVersion: "1" }, humanoid: {
    humanBones: nodes, getNormalizedBoneNode: (name: string) => nodes[name]
  } };
  let replaySteps = 0, mixerCount = 0, expressions = 0, presentations = 0, afterPoses = 0;
  const observed: any = {};
  const createSolvers = C.createClipWorldSolvers;
  C.createClipWorldSolvers = (...args: any[]) => {
    const solver = createSolvers(...args), arm = solver.arm;
    solver.arm = (target: any, weight: number, phone: any, state: any) => {
      arm(target, weight, phone, state);
      observed[target.effector] = { target, state: structuredClone(state) };
    };
    return solver;
  };
  const rigEngine = { createMixer(host: any) {
    const replay = mixerCount++ === 1, mixer = engine.createMixer(host);
    return { frame(sources: any, time: any) { if (replay) replaySteps++; return mixer.frame(sources, time); } };
  } };
  const options = { THREE: tracked, scene, vrm, getProps: () => props,
    pose(bones: ReadonlyMap<string, number[]>) {
      presentations++;
      for (const [name, value] of bones) nodes[name]?.quaternion.fromArray(value);
    },
    afterPose() { afterPoses++; }, expressions() { expressions++; }
  };
  const rig = C.createClipRig(rigEngine, options);
  function snapshot() {
    return { elbow: nodes.rightLowerArm.getWorldPosition(new THREE.Vector3()).toArray(),
      quats: ["rightUpperArm", "rightLowerArm", "rightHand"].map(name => nodes[name].getWorldQuaternion(new THREE.Quaternion()).toArray()) };
  }
  function scrub(playback: any, time: number, targets = neutral) {
    return rig.frame((inputs: any) => playback.eval(time, inputs, { scrub: true }).sources, {
      total: time, dt: 0, scrub: true, targets,
      continuity: { key: playback, inputs: targets, time, duration: playback.info.duration / 1000,
        periodic: playback.periodic,
        loop: Array.isArray(playback.info.loop) ? playback.info.loop.map((t: number) => t / 1000) : null,
        at: (t: number, inputs: any) => playback.eval(t, inputs, { scrub: true, weight: 1 }).sources }
    });
  }
  return { THREE, C, rig, nodes, props, options, observed, snapshot, scrub,
    counts: () => ({ replaySteps, expressions, presentations, afterPoses, allocations, checkpoints: checkpointMaps.reduce((n, map) => n + map.size, 0) }) };
}
type Pose = ReturnType<Awaited<ReturnType<typeof fixture>>["snapshot"]>;
function parity(a: Pose, b: Pose) {
  assert.ok(Math.hypot(...a.elbow.map((value: number, i: number) => value - b.elbow[i])) <= tolerance, "elbow parity");
  a.quats.forEach((q: number[], i: number) => {
    // A sign-invariant chord is stable at identity, unlike acos near 1.
    const sign = q.reduce((sum: number, value: number, j: number) => sum + value * b.quats[i][j], 0) < 0 ? -1 : 1;
    const distance = Math.hypot(...q.map((value: number, j: number) => value - sign * b.quats[i][j]));
    assert.ok(distance <= tolerance / 2, "quaternion parity bone " + i + " distance " + distance);
  });
}
const wave = ["ik", "hand_r", ["rel", "shoulder_r", 0, ["osc", .548, .25], ["osc", .548, .25, .25]],
  { rot_of: "chest", rot: [-88, ["add", 90, ["osc", 26, .25]], -6], pole: ["rel", "shoulder_r", -.42, -.3, .14] }];

test("wave canonical samples agree across cold, forward, reverse, repeated loops and exact grid times within 1e-6", async () => {
  const p = await program([wave], { loop: true });
  const f = await fixture(), playback = engine.createPlayback(p);
  const times = [.133, .5, 1, 1.731, 2.9, 3.99];
  const expected = [];
  for (const t of times) {
    const cold = await fixture(); cold.scrub(engine.createPlayback(p), t); expected.push(cold.snapshot()); cold.rig.dispose();
  }
  for (let i = 0; i < times.length; i++) {
    for (let t = i ? times[i - 1]! + .017 : 0; t < times[i]!; t += .017) f.scrub(playback, t);
    f.scrub(playback, times[i]!); parity(f.snapshot(), expected[i]!);
  }
  for (const i of [5, 2, 4, 0, 3, 1]) {
    f.scrub(playback, times[i]!); parity(f.snapshot(), expected[i]!);
    f.scrub(playback, times[i]! + 12); parity(f.snapshot(), expected[i]!);
  }
  f.rig.dispose();
});

// Author a turn as successive quaternion-nearby Euler keyframes, rather than
// asking shortest-path interpolation to infer a 360-degree turn from endpoints.
async function twistProgram(f: Awaited<ReturnType<typeof fixture>>, turns = 1, loop = true, swing = 0, varying = false) {
  const point = ["add", ["pos_of", "hips"], [-.38, .44, .25]];
  const pole = ["rel", "shoulder_r", -.42, -.3, .14];
  const seed = await program([["ik", "hand_r", point, { rot: [0, 0, 0], pole, avoid: false }]]);
  f.scrub(engine.createPlayback(seed), 0);
  const base = new f.THREE.Quaternion().fromArray(f.observed.hand_r.state.lower);
  const axis = f.nodes.rightHand.position.clone().normalize();
  const steps: unknown[] = [];
  for (let i = 0; i < 32; i++) {
    const hand = base.clone().multiply(new f.THREE.Quaternion().setFromAxisAngle(axis, (i ? i + 1 : 0) / 32 * turns * 2 * Math.PI));
    if (swing) {
      const perpendicular = new f.THREE.Vector3(0, 0, 1).cross(axis).normalize();
      hand.multiply(new f.THREE.Quaternion().setFromAxisAngle(perpendicular, swing + (varying ? .04 * Math.sin(i / 32 * 2 * Math.PI) : 0)));
    }
    const e = new f.THREE.Euler().setFromQuaternion(hand, "XYZ");
    steps.push(["at", i / 8], ["ik", "hand_r", point, {
      rot: [e.x, e.y, e.z].map(x => x * 180 / Math.PI), pole, avoid: false, dur: i ? .125 : 0, ease: "linear"
    }]);
  }
  return { p: await program(steps, { loop }), base, axis };
}

test("odd wrist winding redistributes continuously with one-cycle poses and unchanged hand and pole", async context => {
  const f = await fixture(), { p } = await twistProgram(f), playback = engine.createPlayback(p);
  let previous: any, maxDelta = 0;
  for (let t = 3.9; t <= 4.101; t += .002) {
    f.scrub(playback, t);
    const lower = new f.THREE.Quaternion().fromArray(f.snapshot().quats[1]);
    if (previous) maxDelta = Math.max(maxDelta, previous.angleTo(lower));
    previous = lower;
  }
  assert.ok(maxDelta < .02, "seam delta " + maxDelta);
  context.diagnostic(JSON.stringify({ maxSeamDeltaRadians: maxDelta, sampleStep: .002 }));
  for (const t of [0, .125, .9, 1.99, 3.97, 4]) {
    f.scrub(playback, t); const first = f.snapshot();
    const expectedHand = new f.THREE.Quaternion().fromArray(f.observed.hand_r.target.rotation);
    for (const cycle of [1, 2, 9]) {
      f.scrub(playback, t + cycle * 4);
      try { parity(f.snapshot(), first); } catch (error) {
        throw new Error(JSON.stringify({ t, cycle, state: f.observed.hand_r.state }), { cause: error });
      }
    }
    assert.ok(new f.THREE.Quaternion().fromArray(first.quats[2]).angleTo(expectedHand) < tolerance);
    const shoulder = f.nodes.rightUpperArm.getWorldPosition(new f.THREE.Vector3());
    const elbow = new f.THREE.Vector3().fromArray(first.elbow).sub(shoulder);
    assert.ok(elbow.dot(new f.THREE.Vector3(-.42, -.3, .14)) > 0, "authored pole side");
  }
  f.rig.dispose();
});

test("random seeks through +/-180 degrees keep the lifted forearm branch", async context => {
  const f = await fixture(), { p } = await twistProgram(f, 2, false), playback = engine.createPlayback(p);
  const samples: any[] = [];
  for (let i = 0; i < 121; i++) {
    const t = 1.7 + (i * 37 % 121) / 200;
    f.scrub(playback, t); samples.push({ t, q: new f.THREE.Quaternion().fromArray(f.snapshot().quats[1]) });
  }
  samples.sort((a, b) => a.t - b.t);
  let max = 0;
  for (let i = 1; i < samples.length; i++) max = Math.max(max, samples[i].q.angleTo(samples[i - 1].q));
  assert.ok(max < .03, "seek twist delta " + max);
  context.diagnostic(JSON.stringify({ maxSeekDeltaRadians: max }));
  f.rig.dispose();
});

test("real player with fresh targets and FPS jitter keeps warm replay bounded and matches scrub", async context => {
  const p = await program([wave], { loop: true }), live = await fixture(), preview = await fixture();
  const playback = engine.createPlayback(p), player = engine.createPlayer(); player.play(p, { immediate: true });
  const dts = [.007, .031, .018, .044, .011];
  let maxWarmSteps = 0, warmSteps = 0;
  for (let i = 0; i < 180; i++) {
    const dt = dts[i % dts.length]!, config: any = { total: 100 + i * dt, dt, targets: {} };
    const before = live.counts().replaySteps;
    live.rig.frame((inputs: any) => { const sources = player.frame(dt, inputs); config.continuity = player.continuity(); return sources; }, config);
    if (i > 0) {
      const steps = live.counts().replaySteps - before;
      assert.ok(steps <= Math.ceil(dt * 30), "warm work follows crossed steps: " + steps);
      maxWarmSteps = Math.max(maxWarmSteps, steps); warmSteps += steps;
    }
    preview.scrub(playback, player.continuity()!.time); parity(live.snapshot(), preview.snapshot());
  }
  const dynamic = await program([["bone", "head", ["osc", 30, ["sig", "mood.energy"]], 0, 0]], { loop: true });
  function history(speeds: number[]) {
    const player = engine.createPlayer(); player.play(dynamic, { immediate: true });
    let sampled: any;
    for (const speed of speeds) {
      const source = player.frame(.1, { anchor: () => undefined, signal: () => speed })[0]!;
      sampled = sampleTrack(source.tracks[0]!, {});
    }
    return sampled;
  }
  assert.notDeepEqual(history([1, 1, 1, 1]).rotation, history([3, 3, 3, 1]).rotation);
  context.diagnostic(JSON.stringify({ maxWarmSteps, warmSteps, frames: 179 }));
  player.stop(); assert.equal(player.continuity(), null);
  live.rig.dispose(); preview.rig.dispose();
});

test("reactive live arm keeps integrated oscillator history and carry through principal twist cuts", async context => {
  const f = await fixture(), dt = 1 / 120;
  const p = await program([["ik", "hand_r", ["add", ["pos_of", "hips"], [-.38, .44, .25]], {
    rot: [["osc", 300, ["sig", "mood.energy"]], 0, 0],
    pole: ["rel", "shoulder_r", -.42, -.3, .14], avoid: false,
  }]], { dur: 8 });
  assert.equal(p.reactive, true);
  const player = engine.createPlayer(); player.play(p, { immediate: true });
  assert.equal(player.continuity(), null);
  let phase = 0, previous: any, previousPrincipal = 0, cuts = 0, maxDelta = 0;
  for (let i = 0; i < 960; i++) {
    const hz = i < 180 ? .2 : .35;
    phase += dt * hz;
    const config: any = { total: (i + 1) * dt, dt, targets: {}, signals: { "mood.energy": hz } };
    f.rig.frame((inputs: any) => {
      const sources = player.frame(dt, inputs); config.continuity = player.continuity(); return sources;
    }, config);
    assert.equal(config.continuity, null);
    const lower = new f.THREE.Quaternion().fromArray(f.snapshot().quats[1]);
    if (previous) maxDelta = Math.max(maxDelta, lower.angleTo(previous));
    previous = lower;
    const twist = f.observed.hand_r.state.twist;
    const principal = Math.atan2(Math.sin(twist), Math.cos(twist));
    if (Math.abs(principal - previousPrincipal) > Math.PI) cuts++;
    previousPrincipal = principal;
    const expected = new f.THREE.Quaternion().setFromEuler(new f.THREE.Euler(
      300 * Math.sin(2 * Math.PI * phase) * Math.PI / 180, 0, 0, "XYZ"));
    assert.ok(expected.angleTo(new f.THREE.Quaternion().fromArray(f.observed.hand_r.target.rotation)) < 1e-6,
      "authored rotation uses actual integrated phase");
  }
  assert.ok(cuts >= 2, "live twist crossed principal cuts: " + cuts);
  assert.ok(maxDelta < .15, "no half-twist forearm snap: " + maxDelta);
  assert.equal(f.counts().replaySteps, 0, "reactive live frames never fabricate replay history");
  player.play(await program([wave]), { immediate: true });
  assert.ok(player.continuity(), "non-reactive programs retain canonical continuity");
  context.diagnostic(JSON.stringify({ cuts, maxDeltaRadians: maxDelta, replaySteps: f.counts().replaySteps }));
  f.rig.dispose();
});

test("solve-only replay restores props and invokes presentation and expression hooks only once", async () => {
  const f = await fixture();
  const playback = engine.createPlayback(await program([
    ["prop", "phone", ["attach", "desk#spot"], { show: true }],
    ["prop", "coffee", ["attach", "desk#spot"], { show: true }], ["expr", "happy", .8], wave,
  ]));
  const snapshot = () => f.props.map((o: any) => [o.position.toArray(), o.quaternion.toArray(), o.scale.toArray(), o.visible]);
  const before = snapshot(), counts = f.counts();
  f.rig.frame(() => [], { total: 3, dt: 0, scrub: true, targets: neutral, continuity: {
    key: playback, time: 3, duration: 4, loop: null,
    at: (t: number, inputs: any) => playback.eval(t, inputs, { scrub: true }).sources
  } });
  assert.deepEqual(snapshot(), before);
  assert.equal(f.counts().expressions - counts.expressions, 1);
  assert.equal(f.counts().presentations - counts.presentations, 1);
  assert.equal(f.counts().afterPoses - counts.afterPoses, 1);
  assert.equal(f.counts().allocations, counts.allocations, "no new THREE scratch in driver replay");
  // Replay must not leave a prop baseline that a later release would restore.
  f.props[0].position.x = .7;
  f.rig.frame(() => [], { total: 3.1, dt: 0, scrub: true });
  assert.equal(f.props[0].position.x, .7);
  f.rig.dispose();
});

test("incremental live solves hand off to forward carry, while descriptor-free scrubs stay history-free", async () => {
  const f = await fixture(), { p } = await twistProgram(f, 2, false), playback = engine.createPlayback(p);
  function frame(time: number, canonical: boolean, scrub = false) {
    f.rig.frame((inputs: any) => playback.eval(time, inputs, { scrub: true }).sources, {
      total: time, dt: 1 / 60, targets: neutral, scrub,
      continuity: canonical ? { key: playback, time, duration: 4, loop: null,
        at: (t: number, inputs: any) => playback.eval(t, inputs, { scrub: true }).sources } : null
    });
    return f.observed.hand_r.state.twist;
  }
  for (let t = 0; t < 1.1; t += 1 / 60) frame(t, true);
  const canonical = frame(1.1, true);
  assert.ok(canonical > Math.PI, "lift crosses principal boundary");
  const carried = frame(1.11, false);
  assert.ok(Math.abs(carried - canonical) < .1, "released descriptor retains last canonical lift");
  for (let t = 1.12; t <= 3.9; t += .02) frame(t, false);
  assert.ok(f.observed.hand_r.state.twist > 3 * Math.PI, "forward frames commit carry");
  frame(1.1, false, true); const stateless = f.snapshot();
  assert.ok(f.observed.hand_r.state.twist < 0, "scrub begins with fresh twist branch");
  frame(3.7, false, true); frame(1.1, false, true); parity(f.snapshot(), stateless);
  f.rig.dispose();
});

test("player descriptor owns only the active slot and stateless replay neither emits marks nor alters its clock", async () => {
  const p = await program([["mark", "pulse"], wave], { loop: [1, 3] });
  const player = engine.createPlayer(), inputs = { anchor: () => undefined };
  assert.equal(player.continuity(), null);
  player.play(p); player.frame(.1, inputs);
  const first = player.continuity()!;
  assert.equal(first.duration, 4); assert.deepEqual(first.loop, [1, 3]);
  first.at(2, inputs); assert.equal(player.continuity()!.time, .1);
  assert.equal(player.continuity()!.key, first.key);
  player.stop(); assert.equal(player.continuity(), null);
  player.play(p, { token: {} }); assert.notEqual(player.continuity()!.key, first.key);
  player.stop(true); assert.equal(player.continuity(), null);
  const legacy = engine.compileClosure(await engine.loadClipClosure("probe", kind => kind === "v1" ? JSON.stringify({
    schema: "ws-companion-clip/v1", key: "probe", duration_s: 2, loop: true, keyframes: [{ t: 0 }, { t: 2 }]
  }) : undefined));
  player.play(legacy, { loop: true, duration_s: 3 });
  assert.equal(player.continuity()!.duration, 3); assert.equal(player.continuity()!.loop, null);
});

test("checkpoint work is bounded and final peeks cannot contaminate replay; invalidation uses identities", async t => {
  const f = await fixture(), playback = engine.createPlayback(await program([wave], { dur: 600 }));
  const count = (time: number, targets = neutral) => {
    const before = f.counts().replaySteps; f.scrub(playback, time, targets); return f.counts().replaySteps - before;
  };
  const cold = count(20), warm = count(20.04), back = count(12.24);
  assert.equal(cold, 600); assert.ok(warm <= 2); assert.ok(back <= 15);
  f.scrub(playback, 12.24); const expected = f.snapshot();
  f.scrub(playback, 19.417); f.scrub(playback, 12.24); parity(f.snapshot(), expected);
  assert.ok(count(12.24, {}) >= 367, "new authored input identity resets trajectory");
  f.C.clipSolverVersion++; assert.ok(count(12.24) >= 367, "solver version reset");
  assert.equal(count(600), 18000 - 368);
  const thinnedBack = count(597.1); assert.ok(thinnedBack <= 480, "bounded thinned checkpoint replay " + thinnedBack);
  t.diagnostic(JSON.stringify({ h: 1 / 30, N: 15, cold, warm, back, thinnedBack }));
  f.rig.dispose();
});

test("fixed-step convergence of reported wave at 30, 60 and 120 Hz", async t => {
  const p = await program([wave], { loop: true });
  const fixtures = await Promise.all([fixture(), fixture(1 / 60), fixture(1 / 120)]);
  let maxChord = 0, maxElbow = 0;
  for (const time of [.1, .77, 1.5, 2.99, 3.9]) {
    const poses = fixtures.map(f => { f.scrub(engine.createPlayback(p), time); return f.snapshot(); });
    for (const pose of poses.slice(1)) {
      maxElbow = Math.max(maxElbow, Math.hypot(...pose.elbow.map((x: number, i: number) => x - poses[0]!.elbow[i])));
      for (let i = 0; i < 3; i++) {
        const q = poses[0]!.quats[i], other = pose.quats[i], sign = q.reduce((s: number, x: number, j: number) => s + x * other[j], 0) < 0 ? -1 : 1;
        maxChord = Math.max(maxChord, Math.hypot(...q.map((x: number, j: number) => x - sign * other[j])));
      }
    }
  }
  assert.ok(maxChord < tolerance); assert.ok(maxElbow < tolerance);
  t.diagnostic(JSON.stringify({ maxChord, maxElbow }));
  for (const f of fixtures) f.rig.dispose();
});


test("conditioned winding has one-cycle poses at constant and varying extreme wrist swing", async () => {
  for (const varying of [false, true]) {
    const f = await fixture(), { p, axis } = await twistProgram(f, 1, true, 2 * Math.acos(.125), varying);
    const playback = engine.createPlayback(p);
    for (const t of [0, .4, 1.3, 2.5, 3.99]) {
      f.scrub(playback, t); const first = f.snapshot();
      const state = f.observed.hand_r;
      const residual = new f.THREE.Quaternion().fromArray(state.state.lower).invert()
        .multiply(new f.THREE.Quaternion().fromArray(state.target.rotation));
      const m = Math.hypot(residual.w, residual.x * axis.x + residual.y * axis.y + residual.z * axis.z);
      assert.ok(m > .05 && m < .2, "conditioning gain strictly between zero and one: " + m);
      for (const cycle of [1, 2, 7]) { f.scrub(playback, t + 4 * cycle); parity(first, f.snapshot()); }
    }
    f.rig.dispose();
  }
});

test("literal mismatched oscillator replays unwrapped history without a half-turn snap", async () => {
  const f = await fixture();
  const p = await program([["ik", "hand_r", ["add", ["pos_of", "hips"], [-.38, .44, .25]], {
    rot: [["osc", 300, .1], 0, 0], pole: ["rel", "shoulder_r", -.42, -.3, .14], avoid: false
  }]], { loop: true });
  const playback = engine.createPlayback(p);
  assert.equal(playback.periodic, false);
  let previous: any, max = 0;
  for (let t = 4.9; t < 5.2; t += .001) {
    f.scrub(playback, t);
    const q = new f.THREE.Quaternion().fromArray(f.snapshot().quats[1]);
    if (previous) max = Math.max(max, q.angleTo(previous));
    previous = q;
  }
  assert.ok(max < .02, "no pi snap: " + max);
  f.rig.dispose();
});


test("child with a different loop period keeps its unwrapped branch history", async () => {
  const doc = (key: string, dur: number, steps: unknown[]) => JSON.stringify({
    schema: "ws-companion-clip/v2", key, dur, loop: true, fade: [0, "hold"], mask: "touched", steps
  });
  const root = doc("probe", 4, [["blend", "child"]]);
  const child = doc("child", 10, [["ik", "hand_r", ["add", ["pos_of", "hips"], [-.38, .44, .25]], {
    rot: [["osc", 300, .1], 0, 0], pole: ["rel", "shoulder_r", -.42, -.3, .14], avoid: false
  }]]);
  const p = engine.compileClosure(await engine.loadClipClosure("probe", (kind, ref) => kind === "v2" ? ref === "probe" ? root : child : undefined));
  const playback = engine.createPlayback(p), f = await fixture();
  assert.equal(playback.periodic, false);
  let previous: any, max = 0;
  for (let t = 4.9; t < 5.2; t += .001) {
    f.scrub(playback, t);
    const q = new f.THREE.Quaternion().fromArray(f.snapshot().quats[1]);
    if (previous) max = Math.max(max, q.angleTo(previous));
    previous = q;
  }
  assert.ok(max < .02, "no child pi snap: " + max);
  f.rig.dispose();
});


test("pulse total-time inputs require compatible root periods too", async () => {
  for (const hz of [.1, .25]) {
    const playback = engine.createPlayback(await program([["bone", "head", ["pulse", 30, hz], 0, 0]], { loop: true }));
    assert.equal(playback.periodic, hz === .25);
  }
});

test("non-periodic live loop does one solve at 300..600 seconds with changing targets and no checkpoint history", async t => {
  const p = await program([[...wave.slice(0, 3), {
    rot: [["osc", 300, .1], 0, 0], pole: ["rel", "shoulder_r", -.42, -.3, .14], avoid: false
  }]], { loop: true });
  const player = engine.createPlayer(), f = await fixture();
  player.play(p, { immediate: true, startTime: 300 });
  assert.equal(player.continuity()!.periodic, false);
  const initial = f.counts();
  // Neither cold entry nor a solver revision may manufacture hundreds of
  // seconds of live input history.
  for (let i = 0; i < 18_000; i++) {
    if (i === 9000) f.C.clipSolverVersion++;
    const config: any = { total: 300 + i / 60, dt: 1 / 60,
      targets: { chest: [.035 * Math.sin(i / 83), .02 * Math.sin(i / 97), 0] } };
    f.rig.frame((host: any) => {
      const sources = player.frame(config.dt, host);
      config.continuity = player.continuity();
      return sources;
    }, config);
    assert.equal(f.counts().replaySteps, initial.replaySteps, "no live replay at frame " + i);
    assert.equal(f.counts().checkpoints, 0, "live retains only carried solver state");
    assert.equal(f.counts().presentations - initial.presentations, i + 1, "one displayed solve per frame");
  }
  assert.equal(f.counts().allocations, initial.allocations, "no Three scratch allocations in live frames");
  const preview = await fixture(), playback = engine.createPlayback(p);
  f.scrub(playback, 2); preview.scrub(engine.createPlayback(p), 2);
  parity(f.snapshot(), preview.snapshot());
  f.scrub(playback, .7); f.scrub(playback, 2); parity(f.snapshot(), preview.snapshot());
  t.diagnostic(JSON.stringify({ liveFrames: 18000, replaySteps: 0, liveCheckpoints: 0 }));
  f.rig.dispose(); preview.rig.dispose();
});

test("section continuity keeps its unwrapped clock while presentation wraps", async () => {
  const p = await program([wave], { loop: true });
  const { createSlot, slotContinuity, slotState } = await import("./player-slot.ts");
  const section = createSlot(p, { range: [1, 3], loopOverride: true, startTime: 301.25 });
  assert.equal(slotContinuity(section)!.time, 301.25);
  assert.equal(slotState(section).time, 1.25);
});

test("incremental periodic winding is continuous at the live seam", async () => {
  const author = await fixture(), { p } = await twistProgram(author, 1, true, 2 * Math.acos(.125), true);
  const live = await fixture();
  const player = engine.createPlayer(); player.play(p, { immediate: true });
  let previous: any, max = 0;
  for (let i = 0; i <= 500; i++) {
    const config: any = { total: i / 120, dt: 1 / 120, targets: {} };
    live.rig.frame((host: any) => {
      const sources = player.frame(config.dt, host); config.continuity = player.continuity(); return sources;
    }, config);
    const q = new live.THREE.Quaternion().fromArray(live.snapshot().quats[1]);
    if (previous) max = Math.max(max, previous.angleTo(q));
    previous = q;
  }
  assert.ok(max < .03, "live winding seam: " + max);
  for (const f of [author, live]) f.rig.dispose();
});

test("periodic winding initializes when live playback reaches a partial loop after its intro", async () => {
  const author = await fixture(), { p } = await twistProgram(author, 2);
  const doc = { ...p.closure.clips.get("probe")!.document, loop: [1, 3] };
  const partial = engine.compileClosure(await engine.loadClipClosure("probe", () => JSON.stringify(doc)));
  const f = await fixture(), player = engine.createPlayer(); player.play(partial, { immediate: true });
  let previous: any, max = 0, initialized = false;
  for (let i = 0; i < 390; i++) {
    const config: any = { total: i / 120, dt: 1 / 120, targets: {} };
    f.rig.frame((host: any) => {
      const sources = player.frame(config.dt, host); config.continuity = player.continuity(); return sources;
    }, config);
    initialized ||= Math.abs(f.observed.hand_r.state.twistBias) > .1;
    const q = new f.THREE.Quaternion().fromArray(f.snapshot().quats[1]);
    if (previous && i > 130) max = Math.max(max, previous.angleTo(q));
    previous = q;
  }
  assert.ok(initialized, "the intro does not suppress loop winding initialization");
  assert.ok(max < .04, "partial loop live seam: " + max);
  f.rig.dispose(); author.rig.dispose();
});
