import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import { test } from "node:test";
import { loadClipClosure } from "./closure.ts";
import { compileClosure } from "./compile.ts";
import { emitMarks } from "./clock.ts";
import { createMixer } from "./mixer.ts";
import type { MixedPose, MixerHost } from "./mixer.ts";
import { createPlayback } from "./playback.ts";
import { createPlayer } from "./player.ts";
import { eulerXYZ, IDENTITY } from "./math.ts";
import type { Quat, Vec3 } from "./math.ts";
import type { Channel } from "./track.ts";
import { sampleTrack } from "./track.ts";
import { stageAnchors } from "./stage-plan.ts";
import { compileValue } from "./value.ts";
import type { AnchorFrame, ValueInputs } from "./value.ts";

const empty: ValueInputs = { anchor: () => undefined };

function raw(key: string, steps: unknown[][], header = {}): string {
  return JSON.stringify({ schema: "ws-companion-clip/v2", key, dur: 3, ...header, steps });
}

async function program(text: string, std = new Map<string, string>()) {
  return compileClosure(await loadClipClosure("root", (source, ref) => (
    source === "std" ? std.get(ref) : source === "v2" && ref === "root" ? text : undefined
  )));
}

function approx(got: readonly number[], want: readonly number[]): void {
  assert.equal(got.length, want.length);
  for (let i = 0; i < got.length; ++i) assert.ok(Math.abs(got[i]! - want[i]!) < 1e-8, `${got[i]} != ${want[i]}`);
}

test("cue clock wraps while oscillation time continues and release enters the outro", async () => {
  const playback = createPlayback(await program(raw("root", [
    ["mark", "intro"], ["at", 0.5], ["mark", "loop_in"],
    ["bone", "head", ["osc", 10, 0.2], 0, 0],
    ["at", 1.5], ["mark", "putdown"], ["bone", "head", 0, 0, 0, { dur: 0.5 }],
  ], { loop: [0.5, 1.5] })));
  const names: string[] = [];
  const onMark = (name: string) => names.push(name);
  const wrapped = playback.eval(1.6, empty, { onMark });
  assert.deepEqual(names, ["intro", "loop_in", "loop_in"]);
  const sample = sampleTrack(wrapped.sources[0]!.tracks[0]!, {});
  assert.ok(sample?.kind === "bone");
  approx(sample.rotation, eulerXYZ([10 * Math.sin(2 * Math.PI * 1.6 * 0.2), 0, 0]));
  assert.equal(playback.eval(1.8, empty, { onMark, release: 1.75 }).done, false);
  assert.deepEqual(names, ["intro", "loop_in", "loop_in", "putdown"]);
  assert.equal(playback.eval(3.3, empty, { onMark, release: 1.75 }).done, true);
  assert.equal(names.filter(name => name === "putdown").length, 1);
  playback.eval(1.2, empty, { onMark, scrub: true });
  assert.equal(names.length, 4);
});

test("an exact wrap defers the in marker to the next half-open interval", () => {
  const fired: string[] = [];
  const marks = [{ tick: 500, name: "start" }, { tick: 1000, name: "middle" }, { tick: 1500, name: "outro" }];
  const fire = (name: string) => fired.push(name);
  emitMarks(marks, 500, 1500, [500, 1500], undefined, fire);
  assert.deepEqual(fired, ["start", "middle"]);
  emitMarks(marks, 1500, 1550, [500, 1500], undefined, fire);
  assert.deepEqual(fired, ["start", "middle", "start"]);
  emitMarks(marks, 1550, 1700, [500, 1500], 1600, fire);
  assert.deepEqual(fired, ["start", "middle", "start", "outro"]);
});

test("live oscillator integrates changes in frequency and scrub uses pinned frequency", () => {
  let hz = 1;
  const inputs = { ...empty, signal: () => hz };
  const phases = new Map();
  const wave = compileValue(["osc", 1, ["sig", "mood.energy"]]);
  const evalAt = (total: number, scrub = false) => wave.eval({ total, scrub, inputs, phases }) as number;
  approx([evalAt(0), evalAt(0.25)], [0, 1]);
  hz = 2;
  approx([evalAt(0.25), evalAt(0.375)], [1, 0]);
  approx([evalAt(0.375, true)], [-1]);
});

test("reactive metadata follows signal and clock operands through every cue and blend closure", async () => {
  for (const value of [1, [1, 2, 3], ["osc", 1, 2], ["pulse", 1, 2], ["noise", 1, 2]]) {
    assert.equal(compileValue(value).dynamic, false);
  }
  for (const value of [["sig", "mood.energy"], ["clock", "breath"],
    ["osc", 1, ["add", 1, ["sig", "mood.energy"]]]]) {
    assert.equal(compileValue(value).dynamic, true);
  }
  const scalar = ["sig", "mood.energy"], vector = [scalar, 0, 0];
  const point = ["add", ["pos_of", "hips"], vector];
  const steps: unknown[][] = [
    ["bone", "head", scalar, 0, 0], ["pose", { head: vector }],
    ["hips", vector], ["hips", [0, 0, 0], vector],
    ["ik", "hand_r", point], ["look", point],
    ["look", ["dir", scalar, 0]], ["look", ["dir", 0, scalar]],
    ["expr", "happy", scalar],
    ["prop", "phone", ["attach", "desk#spot"], { pos: vector }],
    ["prop", "phone", ["world", point]],
  ];
  for (const [option, value] of Object.entries({ w: scalar, rot: vector, aim: point,
    arc: vector, via: point, offset: vector, pole: point, split: scalar })) {
    steps.push(["ik", "hand_r", ["pos_of", "hips"], { [option]: value }]);
  }
  for (const step of steps) {
    const compiled = await program(raw("root", [step]));
    assert.equal(compiled.clips.get("root")!.reactive, true, JSON.stringify(step));
    assert.equal(compiled.reactive, true);
    const player = createPlayer(); player.play(compiled);
    assert.equal(player.continuity(), null);
  }
  const std = new Map([["std:fx/child", raw("child", [["bone", "head", ["clock", "breath"], 0, 0]])]]);
  const nested = await program(raw("root", [["blend", "std:fx/child"]]), std);
  assert.equal(nested.clips.get("root")!.reactive, false);
  assert.equal(nested.clips.get("std:fx/child")!.reactive, true);
  assert.equal(nested.reactive, true, "nested reactive cue affects the whole playback");
  std.set("std:fx/child", raw("child", [["bone", "head", 0, 0, 0]]));
  const weighted = await program(raw("root", [["blend", "std:fx/child", { w: scalar }]]), std);
  assert.equal(weighted.clips.get("root")!.reactive, true, "blend weights are reactive too");
  assert.equal(weighted.reactive, true);
});

test("runtime overflow falls through until a finite sample exists, then holds it", async () => {
  const playback = createPlayback(await program(raw("root", [
    ["ik", "hand_l", ["add", ["pos_of", "chest"], ["vec", ["mul", ["sig", "speech.amp"], 1e200], 0, 0]]],
  ])));
  let amp = 1e200;
  const inputs = {
    anchor: () => ({ position: [1, 2, 3] as Vec3, rotation: IDENTITY }),
    signal: () => amp,
  };
  const sample = (time: number) => sampleTrack(playback.eval(time, inputs).sources[0]!.tracks[0]!, {});
  assert.equal(sample(0), undefined);
  amp = 2e-200;
  const finite = sample(0.1);
  assert.ok(finite?.kind === "ik");
  approx(finite.point, [3, 2, 3]);
  amp = 1e200;
  assert.deepEqual(sample(0.2), finite);

  playback.reset();
  const host: MixerHost = { ...inputs, base: () => ({ bones: new Map() }), pose() {} };
  const mixer = createMixer(host);
  const mix = (total: number) => mixer.frame(playback.eval(total, host).sources, { total, dt: 0.1 }).touched;
  const chain = ["leftShoulder", "leftUpperArm", "leftLowerArm", "leftHand"];
  assert.deepEqual([...mix(0)], []);
  amp = 2e-200;
  assert.deepEqual([...mix(0.1)], chain);
  amp = 1e200;
  assert.deepEqual([...mix(0.2)], chain);
});

test("touched tracks ramp over L0 and internal add shares no override weight", async () => {
  const std = new Map([["std:fx/tilt", raw("tilt", [["bone", "head", 0, 0, 10]])]]);
  const playback = createPlayback(await program(raw("root", [
    ["blend", "std:fx/tilt", { mode: "add" }],
    ["at", 1], ["bone", "head", 0, 0, 30, { dur: 1 }],
    ["ik", "hand_r", ["pos_of", "chest"], { dur: 1 }],
  ]), std));
  const observed: MixedPose[] = [];
  const host: MixerHost = {
    anchor: () => ({ position: [0, 0, 0], rotation: IDENTITY }),
    base: () => ({ bones: new Map([["head", eulerXYZ([0, 0, 20])]]) }),
    pose: pose => observed.push(pose),
  };
  const mixer = createMixer(host);
  const render = (total: number) => mixer.frame(playback.eval(total, host, { scrub: true }).sources, { total, dt: 0, scrub: true });
  render(0.5);
  approx(observed[0]!.bones.get("head")!, eulerXYZ([0, 0, 30]));
  assert.equal(observed[0]!.touched.has("rightShoulder"), false);
  render(1.5);
  approx(observed[1]!.bones.get("head")!, eulerXYZ([0, 0, 35]));
  for (const name of ["rightShoulder", "rightUpperArm", "rightLowerArm", "rightHand"]) assert.ok(observed[1]!.touched.has(name));
});

test("mirroring swaps and flips finger curl and VRM 0 conjugates additive quaternions", async () => {
  const std = new Map([["std:hand/fist", raw("fist", [["bone", "leftIndexProximal", 23, 12, -40]])]]);
  const playback = createPlayback(await program(raw("root", [["blend", "std:hand/fist", { mirror: true, mode: "add" }]]), std));
  const output: Quat[] = [];
  for (const vrm0 of [false, true]) {
    const host: MixerHost = {
      ...empty, vrm0, base: () => ({ bones: new Map() }),
      pose: pose => {
        assert.equal(pose.bones.has("leftIndexProximal"), false);
        output.push(pose.bones.get("rightIndexProximal")!);
      },
    };
    createMixer(host).frame(playback.eval(0.3, host, { scrub: true }).sources, { total: 0.3, dt: 0 });
  }
  const expected = eulerXYZ([23, -12, 40]);
  approx(output[0]!, expected);
  const [x, y, z, w] = expected;
  approx(output[1]!, [-x, y, -z, w]);
});

test("body props precede head gaze, chin-rest IK follows it, and release freezes the arm", async () => {
  const playback = createPlayback(await program(raw("root", [
    ["ik", "hand_r", ["pos_of", "head#chin"]],
    ["ik", "head", ["pos_of", "phone#screen"], { split: 0.48 }],
    ["ik", "hand_l", ["pos_of", "phone#grip"]],
    ["prop", "phone", ["attach", "desk#spot"], { show: true }],
    ["at", 1], ["ik_off", "hand_l", { dur: 0.5 }], ["prop", "phone", ["attach", "desk#spot"], { show: false }],
  ])));
  const frame = (x: number): AnchorFrame => ({ position: [x, 0, 0], rotation: IDENTITY });
  const anchors = new Map([["desk#spot", frame(1)], ["head#chin", frame(0)]]);
  const order: string[] = [];
  const arms: Channel[] = [];
  const host: MixerHost = {
    anchor: name => anchors.get(name),
    base: () => ({ bones: new Map() }),
    pose: () => order.push("pose"),
    prop: prop => {
      order.push("prop");
      if (prop.visible) {
        anchors.set("phone#screen", frame(2));
        anchors.set("phone#grip", frame(3));
      } else {
        anchors.delete("phone#screen");
        anchors.delete("phone#grip");
      }
    },
    head: target => {
      order.push("head");
      assert.equal(target.split, 0.48);
      anchors.set("head#chin", frame(4));
    },
    arm: (target, weight) => { order.push(target.effector); arms.push({ ...target, weight }); },
    expressions: () => order.push("expressions"),
    spring: () => order.push("spring"),
    eyes: () => order.push("eyes"),
    convergence: () => order.push("convergence"),
    eyeSmile: () => order.push("eye smile"),
  };
  const mixer = createMixer(host);
  const render = (total: number) => mixer.frame(playback.eval(total, host).sources, { total, dt: 0.016 });
  render(0.4);
  assert.deepEqual(order, ["pose", "prop", "hand_l", "head", "hand_r", "expressions", "spring", "eyes", "convergence", "eye smile"]);
  assert.equal(arms[1]?.kind === "ik" && arms[1].point[0], 4);
  render(1.25);
  const frozen = arms.filter(arm => arm.kind === "ik" && arm.effector === "hand_l").at(-1);
  assert.ok(frozen?.kind === "ik");
  assert.equal(frozen.point[0], 3);
});

test("v1 player preserves crossfade, duration and host holdLast", async () => {
  const closure = await loadClipClosure("root", source => source !== "v1" ? undefined : JSON.stringify({
    schema: "ws-companion-clip/v1", key: "root", duration_s: 1, keyframes: [{ t: 0 }, { t: 1 }],
  }));
  const player = createPlayer();
  player.play(compileClosure(closure), { duration_s: 0.5, holdLast: true });
  const first = player.frame(0.11, empty);
  assert.equal(first[0]?.weight, 0.5);
  assert.equal(first[0]?.legacy?.duration, 0.5);
  for (let i = 0; i < 3; ++i) player.frame(0.2, empty);
  assert.equal(player.state()?.holding, true);
  player.stop();
  player.frame(0.2, empty);
  assert.ok(player.state()?.weight);
  player.frame(0.2, empty);
  assert.equal(player.state(), null);
});

test("two-hand handoff captures the incoming grip and keeps one prop owner", async () => {
  const playback = createPlayback(await program(raw("root", [
    ["prop", "cup", ["attach", "palm_l"], { show: true }],
    ["at", 0.5], ["ik", "hand_r", ["pos_of", "cup#grip"]],
    ["prop", "cup", ["attach", "palm_r"], { dur: 0.3, show: true }],
  ])));
  const anchor = (x: number): AnchorFrame => ({ position: [x, 0, 0], rotation: IDENTITY });
  const anchors = new Map([["palm_l", anchor(1)], ["palm_r", anchor(2)]]);
  const captures: number[] = [];
  const host: MixerHost = {
    anchor: name => anchors.get(name),
    base: () => ({ bones: new Map() }),
    pose() {},
    arm(target) { captures.push(target.point[0]); },
    prop(target, _weight, owners) {
      assert.equal(owners, 1);
      anchors.set("cup#grip", anchor(target.transform.position[0]));
    },
  };
  const mixer = createMixer(host);
  for (const total of [0.4, 0.6, 0.7, 1]) {
    mixer.frame(playback.eval(total, host).sources, { total, dt: 0.1 });
  }
  assert.deepEqual(captures, [1, 1, 1]);
  assert.equal(anchors.get("cup#grip")?.position[0], 2);
});

test("large mark jumps and nested finite speed overflow keep callbacks and clocks bounded", async () => {
  let count = 0;
  emitMarks([{ tick: 0, name: "pulse" }], 0, 1e100, [0, 1], undefined, () => ++count);
  assert.equal(count, 256);
  const std = new Map([
    ["std:fx/parent", raw("parent", [
      ["mark", "pulse"], ["blend", "std:fx/child", { speed: Number.MAX_VALUE }],
    ], { dur: 0.001, loop: true })],
    ["std:fx/child", raw("child", [
      ["mark", "pulse"], ["bone", "head", ["osc", 20, 1], 0, 0],
    ], { dur: 0.001, loop: true })],
  ]);
  const playback = createPlayback(await program(raw("root", [
    ["blend", "std:fx/parent", { speed: Number.MAX_VALUE }],
  ]), std));
  count = 0;
  const frame = playback.eval(1, empty, { onMark: () => ++count });
  assert.equal(count, 256);
  const track = frame.sources.at(-1)!.tracks[0]!;
  assert.ok(Number.isFinite(track.frame.total));
  assert.equal(sampleTrack(track, {})?.kind, "bone");
});

test("release captures a partially transitioned loop cue for both skipped frames and scrubs", async () => {
  const playback = createPlayback(await program(raw("root", [
    ["bone", "head", 0, 0, 0],
    ["at", 0.5], ["bone", "head", 90, 0, 0, { dur: 0.4, ease: "linear" }],
    ["at", 1], ["bone", "head", 0, 0, 0, { dur: 0.2, ease: "linear" }],
  ], { loop: [0.3, 1] })));
  const read = (total: number, release?: number, scrub?: boolean) => {
    const rotation = sampleTrack(playback.eval(total, empty, { release, scrub }).sources[0]!.tracks[0]!, {});
    assert.ok(rotation?.kind === "bone");
    return rotation.rotation;
  };
  read(0.52);
  const afterJump = read(0.8, 0.7);
  approx(afterJump, eulerXYZ([22.5, 0, 0]));
  approx(read(0.8, 0.7, true), afterJump);
  approx(read(0.7, 0.7, true), eulerXYZ([45, 0, 0]));
});

test("omitted prop visibility retains the last authored state when cues are skipped", async () => {
  const playback = createPlayback(await program(raw("root", [
    ["prop", "cup", ["attach", "desk#spot"], { show: true }],
    ["at", 0.4], ["prop", "cup", ["attach", "palm_r"]],
    ["at", 0.6], ["prop", "cup", ["attach", "palm_l"]],
    ["at", 1], ["prop", "cup", ["detach"], { show: false }],
    ["at", 1.1], ["prop", "cup", ["attach", "desk#spot"]],
  ])));
  const inputs = { anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: IDENTITY }) };
  const read = (total: number, scrub?: boolean) => {
    const prop = sampleTrack(playback.eval(total, inputs, { scrub }).sources[0]!.tracks[0]!, {});
    assert.ok(prop?.kind === "prop");
    return prop.visible;
  };
  assert.equal(read(0.8, true), true);
  assert.equal(read(0.1), true);
  assert.equal(read(0.8), true);
  assert.equal(read(1.2, true), false);
  assert.equal(read(1.2), false);
});

test("permanent IK/prop cycles are rejected at compile time", async () => {
  await assert.rejects(program(raw("root", [
    ["ik", "hand_l", ["pos_of", "cup#grip"]],
    ["prop", "cup", ["attach", "palm_l"], { dur: 0.3, show: true }],
  ])), /cyclic IK\/prop/);
});

test("cold handoff scrub derives a prop grip from its pre-transition attachment", async () => {
  const playback = createPlayback(await program(raw("root", [
    ["prop", "cup", ["attach", "palm_l"], { show: true }],
    ["at", 0.5], ["ik", "hand_r", ["pos_of", "cup#grip"]],
    ["prop", "cup", ["attach", "palm_r"], { dur: 0.3 }],
  ])));
  const inputs: ValueInputs = {
    anchor: name => name === "palm_l" || name === "palm_r"
      ? { position: [name === "palm_l" ? 1 : 2, 0, 0], rotation: IDENTITY } : undefined,
  };
  const points: Vec3[] = [];
  const host: MixerHost = {
    ...inputs, base: () => ({ bones: new Map() }), pose() {},
    propAnchor(_name, _anchor, transform) {
      return { ...transform, position: [transform.position[0] + 0.1, 0, 0] };
    },
    arm: target => points.push(target.point),
  };
  const total = 0.63;
  createMixer(host).frame(playback.eval(total, host, { scrub: true }).sources, { total, dt: 0, scrub: true });
  assert.deepEqual(points, [[1.1, 0, 0]]);
});

test("same-solver IK overlaps stage only the immediate predecessor while solver switches keep ancestry", async () => {
  const steps: unknown[][] = [
    ["prop", "phone", ["attach", "desk#spot"], { show: true }],
    ["ik", "hand_l", ["pos_of", "phone#grip"]],
    ["at", .3], ["ik", "hand_l", ["pos_of", "desk#spot"], { dur: 1 }],
    ["at", .5], ["ik", "hand_l", ["pos_of", "desk#surface"], { dur: .5 }],
    ["prop", "phone", ["attach", "palm_l"], { show: true }],
  ];
  await program(raw("root", steps));
  const ikAnchors = async (clip: unknown[][], time: number) => {
    const track = createPlayback(await program(raw("root", clip))).eval(time, empty, { scrub: true })
      .sources[0]!.tracks.find(t => t.cue.kind === "ik")!;
    return stageAnchors({ cue: track.cue, previous: track.previous, name: "hand_l", fraction: track.fraction })
      .map(anchor => anchor.name);
  };
  const overlapping = await ikAnchors(steps, .6);
  assert.ok(overlapping.includes("desk#spot") && overlapping.includes("desk#surface"));
  assert.ok(!overlapping.includes("phone#grip"), "same-solver sampler evaluates only the immediate predecessor");
  const switched = await ikAnchors([
    ["prop", "phone", ["attach", "desk#spot"], { show: true }],
    ["ik", "hand_l", ["pos_of", "phone#grip"], { solver: "two_bone", dur: 1 }],
    ["at", .3], ["ik", "hand_l", ["pos_of", "desk#spot"], { solver: "desk_lock", dur: 1 }],
    ["at", .5], ["ik", "hand_l", ["pos_of", "desk#surface"], { solver: "desk_lock", dur: .5 }],
  ], .6);
  assert.ok(switched.includes("phone#grip"), "solver-switch ancestry still stages its phone read");
});

test("instant palm attach pins a prior-only arm transition to the previous grip", async () => {
  const steps: unknown[][] = [
    ["prop", "phone", ["attach", "desk#spot"], { show: true }],
    ["ik", "hand_l", ["pos_of", "phone#grip"]],
    ["at", .5], ["ik", "hand_l", ["pos_of", "desk#surface"], { dur: .5 }],
    ["prop", "phone", ["attach", "palm_l"], { show: true }],
  ];
  const playback = createPlayback(await program(raw("root", steps)));
  const frame = (x: number): AnchorFrame => ({ position: [x, 0, 0], rotation: IDENTITY });
  const anchors = new Map([["desk#spot", frame(1)], ["desk#surface", frame(3)], ["palm_l", frame(2)]]);
  const order: string[] = [];
  const points: Vec3[] = [];
  const host: MixerHost = {
    anchor: name => anchors.get(name), base: () => ({ bones: new Map() }), pose() {},
    propAnchor: (_name, _anchor, transform) => transform,
    prop: target => { order.push("prop"); anchors.set("phone#grip", frame(target.transform.position[0])); },
    arm: target => { order.push("arm"); points.push(target.point); },
  };
  createMixer(host).frame(playback.eval(.65, host, { scrub: true }).sources, { total: .65, dt: 0, scrub: true });
  assert.deepEqual(order, ["arm", "prop"]);
  approx(points[0]!, [1.216, 0, 0]);
  await assert.rejects(program(raw("root", [
    ["prop", "phone", ["attach", "desk#spot"], { show: true }],
    ["ik", "hand_l", ["pos_of", "phone#grip"]],
    ["at", .5], ["ik", "hand_l", ["pos_of", "phone#grip"], { dur: .5 }],
    ["prop", "phone", ["attach", "palm_l"], { show: true }],
  ])), /cyclic IK\/prop/);
});

test("outgoing handoff pins a newly aimed arm to the boundary grip until landing", async () => {
  const playback = createPlayback(await program(raw("root", [
    ["prop", "phone", ["attach", "palm_l"], { show: true }],
    ["ik", "hand_l", ["pos_of", "desk#spot"]],
    ["at", .8], ["prop", "phone", ["attach", "laptop#keyboard"], { show: true, dur: .095 }],
    ["ik", "hand_l", ["pos_of", "phone#grip"]],
  ])));
  const frame = (x: number): AnchorFrame => ({ position: [x, 0, 0], rotation: IDENTITY });
  const anchors = new Map([["palm_l", frame(1)], ["laptop#keyboard", frame(2)], ["desk#spot", frame(3)]]);
  const order: string[] = [];
  const points: Vec3[] = [];
  const host: MixerHost = {
    anchor: name => anchors.get(name), base: () => ({ bones: new Map() }), pose() {},
    propAnchor: (_name, _anchor, transform) => transform,
    prop: target => { order.push("prop"); anchors.set("phone#grip", frame(target.transform.position[0])); },
    arm: target => { order.push("arm"); points.push(target.point); },
  };
  const mixer = createMixer(host);
  const render = (time: number) => {
    order.length = 0; points.length = 0;
    mixer.frame(playback.eval(time, host, { scrub: true }).sources, { total: time, dt: 0, scrub: true });
  };
  render(.85);
  assert.deepEqual(order, ["arm", "prop"]);
  approx(points[0]!, [1, 0, 0]);
  render(.9);
  assert.deepEqual(order, ["prop", "arm"]);
  approx(points[0]!, [2, 0, 0]);
});

test("a blended outgoing prop sibling does not mask a permanent palm cycle", async () => {
  const std = new Map([
    ["std:pose/outgoing", raw("outgoing", [
      ["prop", "phone", ["attach", "palm_l"], { show: true }],
      ["at", .5], ["prop", "phone", ["attach", "laptop#keyboard"], { show: true, dur: .5 }],
    ])],
    ["std:pose/stuck", raw("stuck", [["prop", "phone", ["attach", "palm_l"], { show: true }]])],
    ["std:pose/hand", raw("hand", [["ik", "hand_l", ["pos_of", "phone#grip"]]])],
  ]);
  const playback = createPlayback(await program(raw("root", [
    ["blend", "std:pose/outgoing", { id: "out" }],
    ["blend", "std:pose/stuck", { id: "stuck" }],
    ["blend", "std:pose/hand", { id: "hand" }],
  ]), std));
  const host: MixerHost = {
    anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: IDENTITY }),
    base: () => ({ bones: new Map() }), pose() {}, prop() {}, arm() {},
  };
  assert.throws(
    () => createMixer(host).frame(playback.eval(.75, host, { scrub: true }).sources, { total: .75, dt: 0, scrub: true }),
    /cyclic IK\/prop/,
  );
});

for (const id of [undefined, "hand"]) {
  test(`blend replacement (${id ?? "implicit slot"}) mixes bone and expression once against the base`, async () => {
    for (const angle of [40, 80]) {
      const std = new Map([
        ["std:fx/one", raw("one", [["bone", "head", 40, 0, 0], ["expr", "happy", 0.4]])],
        ["std:fx/two", raw("two", [["bone", "head", angle, 0, 0], ["expr", "happy", angle / 100]])],
      ]);
      const playback = createPlayback(await program(raw("root", [
        ["blend", "std:fx/one", { id }],
        ["at", 1], ["blend", "std:fx/two", { id, dur: 1, ease: "linear" }],
      ]), std));
      const host: MixerHost = {
        ...empty, base: () => ({ bones: new Map() }), pose() {},
        expressions: amounts => approx([amounts.get("happy")!], [(40 + angle) / 200]),
      };
      const total = 1.5;
      const pose = createMixer(host).frame(playback.eval(total, host, { scrub: true }).sources, { total, dt: 0 });
      approx(pose.bones.get("head")!, eulerXYZ([(40 + angle) / 2, 0, 0]));
    }
  });
}

test("player never overlaps more than 32 expanded blend instances", async () => {
  const std = new Map([["std:fx/head", raw("head", [["bone", "head", 1, 0, 0]])]]);
  const pack = (n: number) => program(raw("root", Array.from({ length: n }, () => [
    "blend", "std:fx/head", { mode: "add" },
  ])), std);
  const player = createPlayer();
  const [first, second, third] = await Promise.all([pack(16), pack(16), pack(17)]);
  player.play(first, { immediate: true });
  player.frame(0.1, empty);
  player.play(second);
  assert.equal(player.frame(0.1, empty).length, 34); // Two roots and 32 children.
  player.play(third);
  assert.equal(player.frame(0.1, empty).length, 18);
});

test("v1 early stop fades down from its current weight", async () => {
  const closure = await loadClipClosure("root", source => source !== "v1" ? undefined : JSON.stringify({
    schema: "ws-companion-clip/v1", key: "root", duration_s: 1, keyframes: [{ t: 0 }, { t: 1 }],
  }));
  const player = createPlayer();
  player.play(compileClosure(closure));
  player.frame(0.055, empty);
  assert.equal(player.state()?.weight, 0.25);
  player.stop();
  assert.deepEqual(player.frame(0.055, empty), []);
  assert.equal(player.state(), null);
});

test("phone_check and laptop_work retain their initial touched weights across wraps", async () => {
  const library = new URL("../../../../internal/wsdashboard/assets/companion/clip-std/", import.meta.url);
  const load = (ref: string) => readFileSync(new URL(ref.slice(4) + ".clip2.json", library), "utf8");
  const trackWeights = async (key: string, time: number, release?: number) => {
    const ref = "std:motion/" + key;
    const closure = await loadClipClosure(ref, (source, ref) => source === "std" ? load(ref) : undefined);
    const playback = createPlayback(compileClosure(closure));
    return playback.eval(time, empty, { release }).sources[0]!.tracks;
  };
  const phone = (time: number) => trackWeights("phone_check", time).then(tracks =>
    tracks.find(({ cue }) => cue.kind === "bone" && cue.name === "leftIndexProximal")?.maskWeight);
  // The held-phone finger track starts before the loop and stays fully weighted across wraps.
  assert.equal(await phone(0.85), 1);
  assert.equal(await phone(2.2), 1);
  assert.equal(await phone(3.55), 1);
  const laptop = async (time: number) => (await trackWeights("laptop_work", time))
    .filter(track => track.cue.kind === "expr" || track.cue.kind === "look").map(track => track.maskWeight);
  assert.deepEqual(await laptop(0), [1, 1]);
  assert.deepEqual(await laptop(2.4), [1, 1]);
  assert.deepEqual(await laptop(4.8), [1, 1]);
});

test("a track introduced in the outro ramps after release even after multiple wraps", async () => {
  const playback = createPlayback(await program(raw("root", [
    ["at", 0.5], ["bone", "head", 0, 20, 0, { dur: 0.25 }],
    ["at", 1], ["bone", "head", 0, 0, 0, { dur: 0.2 }],
    ["expr", "happy", 0.4, { dur: 0.5 }],
  ], { loop: [0.5, 1] })));
  const weights = (total: number) => playback.eval(total, empty, { scrub: true, release: 2.06 })
    .sources[0]!.tracks.map(track => track.maskWeight);
  assert.deepEqual(weights(1.5), [1]);
  assert.deepEqual(weights(2.06), [1, 0]);
  assert.deepEqual(weights(2.31), [1, 0.5]);
});

test("an internal add blend changes arm and hips transforms without claiming override ownership", async () => {
  const std = new Map([["std:fx/shift", raw("shift", [
    ["bone", "leftUpperArm", 10, 0, 0],
    ["hips", [0, 0.1, 0], [12, 20, 35]],
  ])]]);
  const playback = createPlayback(await program(raw("root", [
    ["blend", "std:fx/shift", { mode: "add", mirror: true }],
  ]), std));
  const host: MixerHost = { ...empty, base: () => ({ bones: new Map() }), pose() {} };
  const pose = createMixer(host).frame(playback.eval(0.1, host).sources, { total: 0.1, dt: 0.1 });
  assert.deepEqual([...pose.touched], []);
  approx(pose.bones.get("rightUpperArm")!, eulerXYZ([10, 0, 0]));
  approx(pose.bones.get("hips")!, eulerXYZ([12, -20, -35]));
  approx(pose.hips!, [0, 0.1, 0]);
});

test("mirrored pin captures and follows the effective hand in the hips frame", async () => {
  const std = new Map([["std:pose/pin", raw("pin", [["ik", "hand_l", ["pin"]]])]]);
  const playback = createPlayback(await program(raw("root", [
    ["blend", "std:pose/pin", { mirror: true }],
  ]), std));
  let hipsX = 0;
  const points: Vec3[] = [];
  const captures: string[] = [];
  const host: MixerHost = {
    anchor: name => name === "hips" ? { position: [hipsX, 0, 0], rotation: IDENTITY } : undefined,
    base: () => ({ bones: new Map() }), pose() {},
    captureEffector(effector) {
      captures.push(effector);
      return { position: [effector === "hand_l" ? 1 : -1, 0, 0], rotation: IDENTITY };
    },
    arm(target) {
      assert.equal(target.effector, "hand_r");
      points.push(target.point);
    },
  };
  const mixer = createMixer(host);
  for (const total of [0, 0.1]) {
    mixer.frame(playback.eval(total, host).sources, { total, dt: 0.1 });
    hipsX += 0.5;
  }
  assert.deepEqual(captures, ["hand_r"]);
  assert.deepEqual(points, [[-1, 0, 0], [-0.5, 0, 0]]);
});

test("mirrored IK plans and samples bone anchors while leaving surfaces and world anchors fixed", async () => {
  const std = new Map([["std:pose/reach", raw("reach", [
    ["ik", "hand_l", ["add", ["pos_of", "palm_r"], ["local", "shoulder_r", 0, 1, 0]], { rot_of: "rightHand" }],
    ["at", 1], ["ik", "hand_l", ["uv_of", "palm_r", 0.5, 0.5], { rot_of: "desk#spot" }],
  ])], ["std:pose/assist", raw("assist", [["ik", "hand_l", ["pos_of", "desk#spot"]]])]]);
  const playback = createPlayback(await program(raw("root", [
    ["blend", "std:pose/reach", { mirror: true, id: "reach" }],
    ["blend", "std:pose/assist", { id: "assist" }],
  ]), std));
  const anchors = new Map<string, AnchorFrame>([
    ["palm_l", { position: [0, 0, 0], rotation: IDENTITY }],
    ["palm_r", { position: [-3, 0, 0], rotation: IDENTITY, surface: [1, 1] }],
    ["shoulder_l", { position: [5, 0, 0], rotation: eulerXYZ([0, 0, -90]) }],
    ["leftHand", { position: [0, 0, 0], rotation: eulerXYZ([12, 3, 4]) }],
    ["desk#spot", { position: [2, 0, 0], rotation: eulerXYZ([21, 3, 4]) }],
  ]);
  const order: string[] = [];
  const points: Vec3[] = [];
  const rotations: Quat[] = [];
  const host: MixerHost = {
    anchor: name => anchors.get(name), base: () => ({ bones: new Map() }), pose() {},
    arm(target) {
      order.push(target.effector);
      if (target.effector === "hand_l") {
        anchors.set("palm_l", { position: target.point, rotation: IDENTITY });
      } else {
        points.push(target.point);
        rotations.push(target.rotation!);
      }
    },
  };
  const mixer = createMixer(host);
  for (const total of [0.1, 1.1]) {
    mixer.frame(playback.eval(total, host, { scrub: true }).sources, { total, dt: 0.1, scrub: true });
  }
  assert.deepEqual(order.slice(0, 2), ["hand_l", "hand_r"], "the left arm updates its anchor before the mirrored right arm");
  approx(points[0]!, [3, 0, 0]);
  approx(rotations[0]!, anchors.get("leftHand")!.rotation);
  approx(points[1]!, [-3, 0, 0]);
  approx(rotations[1]!, anchors.get("desk#spot")!.rotation);
});

test("prop authored transform flags survive interpolation and blending and clear at handoff", async () => {
  const inputs = { anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: IDENTITY }) };
  for (const options of [{ pos: [0, 0, 0] }, { rot: [0, 0, 0] }, { rot_of: "head" },
    { offset: [0, 0, 0] }, { aim: ["pos_of", "head"] }, { arc: [0, 1, 0] }, { via: ["pos_of", "head"] }]) {
    const playback = createPlayback(await program(raw("root", [
      ["prop", "phone", ["attach", "palm_l"], { ...options, show: true }],
      ["at", 1], ["prop", "phone", ["attach", "palm_l"], { dur: 1, show: true }],
      ["at", 2.2], ["prop", "phone", ["detach"], { dur: .5 }],
    ])));
    for (const [time, authored] of [[.5, true], [1.5, true], [2, false], [2.4, false]] as const) {
      const sources = playback.eval(time, inputs, { scrub: true }).sources;
      const sample = sampleTrack(sources[0]!.tracks[0]!, {});
      assert.ok(sample?.kind === "prop");
      assert.equal(sample.authoredTransform, authored);
    }
    const authored = playback.eval(.5, inputs, { scrub: true }).sources;
    const plain = createPlayback(await program(raw("root", [["prop", "phone", ["attach", "palm_l"], { show: true }]])))
      .eval(.5, inputs, { scrub: true }).sources;
    let target: any;
    const mixer = createMixer({ ...inputs, base: () => ({ bones: new Map() }), pose() {}, prop(t) { target = t; } });
    for (const sources of [[...authored, ...plain], [...plain, ...authored]]) {
      mixer.frame(sources, { total: .5, dt: 0, scrub: true });
      assert.equal(target.authoredTransform, true);
    }
    mixer.frame(plain, { total: .6, dt: 0, scrub: true });
    assert.equal(target.authoredTransform, false);
    mixer.frame(authored, { total: .7, dt: 0, scrub: true });
    mixer.frame([], { total: .8, dt: 0, scrub: true });
    assert.equal(target.authoredTransform, false);
    assert.equal(target.visible, false);
  }
});

test("additive reflex participates in highest weight resolution above one half", async () => {
  const std = new Map([["std:fx/eyes", raw("eyes", [["reflex", "blink", "off"]], { blend: "add" })]]);
  const playback = createPlayback(await program(raw("root", [
    ["reflex", "blink", "on", { w: 0.6 }],
    ["blend", "std:fx/eyes", { mode: "add" }],
  ]), std));
  let blink: unknown;
  const host: MixerHost = { ...empty, base: () => ({ bones: new Map() }), pose() {},
    expressions(_amounts, reflexes) { blink = reflexes.get("blink"); } };
  const sources = playback.eval(0.1, host).sources;
  createMixer(host).frame(sources, { total: 0.1, dt: 0.1 });
  assert.equal(blink, "off");
  createMixer(host).frame(sources.map(source => source.mode === "add" ? { ...source, tracks: source.tracks.map(track => ({ ...track, blendWeight: 0.5 })) } : source), { total: 0.1, dt: 0.1 });
  assert.equal(blink, "on");
});

test("phone gaze weight eases monotonically to exactly zero across 0.22/0.18 hides while visible until the end (#102)", async () => {
  const inputs = { anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: IDENTITY }) };
  for (const dur of [0.22, 0.18]) {
    const playback = createPlayback(await program(raw("root", [
      ["prop", "phone", ["attach", "palm_l"], { show: true }],
      ["at", 1.08],
      ["prop", "phone", ["attach", "palm_l"], { show: false, dur }],
    ])));
    const atFraction = (fraction: number) => {
      const sample = sampleTrack(playback.eval(1.08 + dur * fraction, inputs, { scrub: true }).sources[0]!.tracks[0]!, {});
      assert.ok(sample?.kind === "prop");
      return sample;
    };
    const samples = [0, 0.25, 0.5, 0.75, 0.9, 0.99].map(atFraction);
    assert.equal(samples[0]!.phoneGazeWeight, 1);
    for (const sample of samples) assert.equal(sample.visible, true, "visible through the fade");
    for (let i = 1; i < samples.length; ++i)
      assert.ok(samples[i]!.phoneGazeWeight <= samples[i - 1]!.phoneGazeWeight, "monotonic fade");
    const nearEnd = samples.at(-1)!;
    assert.ok(nearEnd.phoneGazeWeight > 0 && nearEnd.phoneGazeWeight < 1e-4, ".99 fraction is negligible");
    const end = atFraction(1);
    assert.equal(end.phoneGazeWeight, 0);
    assert.equal(end.visible, false);
  }
});

test("zero phone gaze weight still counts visible owners during overshoot and show ramp (#102)", async () => {
  const inputs = { anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: IDENTITY }) };
  const render = async (steps: unknown[][], time: number) => {
    let seen: { target: Parameters<NonNullable<MixerHost["prop"]>>[0]; weight: number; owners: number } | undefined;
    const host: MixerHost = { ...inputs, base: () => ({ bones: new Map() }), pose() {},
      prop(target, weight, owners) { seen = { target, weight, owners }; } };
    createMixer(host).frame(createPlayback(await program(raw("root", steps))).eval(time, host, { scrub: true }).sources,
      { total: time, dt: 0, scrub: true });
    assert.ok(seen);
    return seen;
  };
  const overshoot = await render([
    ["prop", "phone", ["attach", "palm_l"], { show: true }],
    ["at", 1.08],
    ["prop", "phone", ["attach", "palm_l"], { show: false, dur: 0.22, ease: "ease_out_back" }],
  ], 1.08 + 0.22 * 0.8);
  assert.equal(overshoot.target.visible, true);
  assert.equal(overshoot.target.phoneGazeWeight, 0);
  assert.equal(overshoot.owners, 1);
  assert.ok(overshoot.weight > 0);
  const ramp = await render([
    ["prop", "phone", ["attach", "palm_l"], { show: false }],
    ["at", 1],
    ["prop", "phone", ["attach", "palm_l"], { show: true, dur: 0.22 }],
  ], 1);
  assert.equal(ramp.target.visible, true);
  assert.equal(ramp.target.phoneGazeWeight, 0);
  assert.equal(ramp.owners, 1);
});

test("phone gaze aggregates source-weighted, ignores hidden, clamps, masks and releases (#102)", async () => {
  const inputs = { anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: IDENTITY }) };
  const shown = createPlayback(await program(raw("root", [["prop", "phone", ["attach", "palm_l"], { show: true }]])));
  const hidden = createPlayback(await program(raw("root", [["prop", "phone", ["attach", "palm_l"], { show: false }]])));
  type Seen = { target: Parameters<NonNullable<MixerHost["prop"]>>[0]; weight: number; owners: number };
  let last: Seen | undefined;
  const released: string[] = [];
  const host: MixerHost = { ...inputs, base: () => ({ bones: new Map() }), pose() {},
    prop(target, weight, owners) { last = { target, weight, owners }; },
    releaseProp(name) { released.push(name); } };
  const mixer = createMixer(host);
  const scaled = (playback: ReturnType<typeof createPlayback>, factor: number) => {
    const source = playback.eval(0.5, host, { scrub: true }).sources[0]!;
    return { ...source, tracks: source.tracks.map(track => ({ ...track, blendWeight: track.blendWeight * factor })) };
  };
  const frame = (sources: ReturnType<typeof scaled>[]) => {
    mixer.frame(sources, { total: 0.5, dt: 0, scrub: true });
    assert.ok(last);
    return last;
  };
  const gazeIs = (seen: Seen, expected: number) =>
    assert.ok(Math.abs(seen.target.phoneGazeWeight - expected) < 1e-9, `${seen.target.phoneGazeWeight} != ${expected}`);
  for (const [a, b] of [[0.25, 0.75], [0.5, 0.5], [0.9, 0.1]] as const) {
    const seen = frame([scaled(shown, a), scaled(shown, b)]);
    gazeIs(seen, 1); assert.equal(seen.weight, 1); assert.equal(seen.owners, 2); assert.equal(seen.target.visible, true);
  }
  const lone = frame([scaled(shown, 0.02)]);
  gazeIs(lone, 0.02); assert.equal(lone.owners, 1);
  const mixed = frame([scaled(hidden, 1), scaled(shown, 0.5)]);
  gazeIs(mixed, 0.5); assert.equal(mixed.owners, 1);
  const hiddenOnly = frame([scaled(hidden, 1)]);
  gazeIs(hiddenOnly, 0); assert.equal(hiddenOnly.weight, 0); assert.equal(hiddenOnly.owners, 0); assert.equal(hiddenOnly.target.visible, false);
  const clamped = frame([scaled(shown, 0.8), scaled(shown, 0.8)]);
  gazeIs(clamped, 1); assert.equal(clamped.weight, 1); assert.equal(clamped.owners, 2);
  const before = last;
  mixer.frame([{ ...scaled(shown, 1), mask: ["bone"] }], { total: 0.5, dt: 0, scrub: true });
  assert.deepEqual(released, ["phone"]);
  assert.equal(last, before);
  gazeIs(frame([scaled(hidden, 1)]), 0);
  let fallback: Seen | undefined;
  const bare: MixerHost = { ...inputs, base: () => ({ bones: new Map() }), pose() {},
    prop(target, weight, owners) { fallback = { target, weight, owners }; } };
  const bareMixer = createMixer(bare);
  bareMixer.frame(shown.eval(0.5, bare, { scrub: true }).sources, { total: 0.5, dt: 0, scrub: true });
  assert.ok(fallback?.target.visible);
  bareMixer.frame([], { total: 0.6, dt: 0, scrub: true });
  assert.ok(fallback);
  assert.equal(fallback.target.visible, false);
  assert.equal(fallback.target.phoneGazeWeight, 0);
  assert.equal(fallback.weight, 0);
  assert.equal(fallback.owners, 0);
});

test("interrupted phone fades carry the eased gaze weight on cold scrub and live sampling (#102)", async () => {
  const inputs = { anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: IDENTITY }) };
  const gaze = (sample: Channel | undefined, expected: number, label: string) => {
    assert.ok(sample?.kind === "prop", label);
    assert.ok(Math.abs(sample.phoneGazeWeight - expected) < 1e-9, `${label}: ${sample.phoneGazeWeight} != ${expected}`);
    return sample;
  };
  for (const hide of [["attach", "palm_l"], ["detach"]] as const) {
    const compiled = await program(raw("root", [
      ["prop", "phone", ["attach", "palm_l"], { show: true }],
      ["at", 1],
      ["prop", "phone", [...hide], { show: false, dur: 0.22 }],
      ["at", 1.11],
      ["prop", "phone", ["attach", "palm_l"], { show: true, dur: 0.2 }],
    ]));
    const scrub = createPlayback(compiled);
    const scrubAt = (time: number) => sampleTrack(scrub.eval(time, inputs, { scrub: true }).sources[0]!.tracks[0]!, {});
    const before = scrubAt(1.109);
    assert.ok(before?.kind === "prop");
    assert.ok(before.visible, "visible through the interrupted hide");
    assert.ok(before.phoneGazeWeight > 0.5 && before.phoneGazeWeight < 0.53, `scrubbed hide is partial: ${before.phoneGazeWeight}`);
    const entry = gaze(scrubAt(1.11), 0.5, "cold scrub show entry continues the interrupted hide");
    assert.equal(entry.visible, true);
    gaze(scrubAt(1.21), 0.75, "cold scrub mid show ramp");
    gaze(scrubAt(1.31), 1, "cold scrub completed show");

    const live = createPlayback(compiled);
    const liveAt = (time: number) => sampleTrack(live.eval(time, inputs).sources[0]!.tracks[0]!, {});
    liveAt(0.5);
    const liveBefore = liveAt(1.109);
    assert.ok(liveBefore?.kind === "prop" && liveBefore.phoneGazeWeight > 0.5 && liveBefore.phoneGazeWeight < 0.53);
    const liveEntry = liveAt(1.11);
    assert.ok(liveEntry?.kind === "prop" && Math.abs(liveEntry.phoneGazeWeight - 0.5) < 0.02 && liveEntry.visible,
      `live entry stays near the interrupted weight: ${liveEntry?.kind}`);
    const liveMid = liveAt(1.21);
    assert.ok(liveMid?.kind === "prop" && Math.abs(liveMid.phoneGazeWeight - 0.75) < 0.03);

    const freshLive = createPlayback(compiled);
    const freshLiveAt = (time: number) => sampleTrack(freshLive.eval(time, inputs).sources[0]!.tracks[0]!, {});
    freshLiveAt(1.11);
    gaze(freshLiveAt(1.12), 0.50025, "fresh live entry retains the folded hide fade");
    gaze(freshLiveAt(1.21), 0.75, "fresh live mid show ramp retains the folded hide fade");
  }
  for (const hide of [["attach", "palm_l"], ["detach"]] as const) {
    const playback = createPlayback(await program(raw("root", [
      ["prop", "phone", ["attach", "palm_l"], { show: false }],
      ["at", 1],
      ["prop", "phone", ["attach", "palm_l"], { show: true, dur: 0.22, ease: "linear" }],
      ["at", 1.11],
      ["prop", "phone", [...hide], { show: false, dur: 0.2, ease: "linear" }],
    ])));
    const scrubAt = (time: number) => sampleTrack(playback.eval(time, inputs, { scrub: true }).sources[0]!.tracks[0]!, {});
    gaze(scrubAt(1.109), 0.109 / 0.22, "reverse scrub before interruption");
    const entry = gaze(scrubAt(1.11), 0.5, "reverse cold scrub hide entry");
    assert.equal(entry.visible, true);
    gaze(scrubAt(1.21), 0.25, "reverse cold scrub mid hide");
    const end = gaze(scrubAt(1.31), 0, "reverse cold scrub completed hide");
    assert.equal(end.visible, false);
  }
});

test("release sampling reconstructs a two-level interrupted phone fade at the loop boundary (#102)", async () => {
  const inputs = { anchor: () => ({ position: [0, 0, 0] as Vec3, rotation: IDENTITY }) };
  for (const hide of [["attach", "palm_l"], ["detach"]] as const) {
    const playback = createPlayback(await program(raw("root", [
      ["prop", "phone", ["attach", "palm_l"], { show: true }],
      ["at", 0.3],
      ["prop", "phone", [...hide], { show: false, dur: 0.6, ease: "linear" }],
      ["at", 0.6],
      ["prop", "phone", ["attach", "palm_l"], { show: true, dur: 0.4, ease: "linear" }],
      ["at", 1.2],
      ["prop", "phone", ["attach", "palm_l"], { show: true, dur: 0.4, ease: "linear" }],
    ], { dur: 3, loop: [0, 1] })));
    const at = (time: number) => sampleTrack(
      playback.eval(time, inputs, { scrub: true, release: 0.8 }).sources[0]!.tracks[0]!, {});
    const entry = at(1.0);
    assert.ok(entry?.kind === "prop" && entry.visible);
    assert.ok(Math.abs(entry.phoneGazeWeight - 0.75) < 1e-6,
      `release entry carries the two-level interrupted weight: ${entry.phoneGazeWeight}`);
    const mid = at(1.2);
    assert.ok(mid?.kind === "prop" && Math.abs(mid.phoneGazeWeight - 0.875) < 1e-6);
  }
});

test("looped outgoing handoff recaptures its pin at each live entry with timeline conversion (#103)", async () => {
  const std = new Map([["std:pose/handoff", raw("handoff", [
    ["prop", "phone", ["attach", "palm_l"], { show: true }],
    ["ik", "hand_l", ["pos_of", "desk#spot"], { tip: "index" }],
    ["at", 0.8],
    ["prop", "phone", ["attach", "laptop#keyboard"], { show: true, dur: 0.095 }],
    ["ik", "hand_l", ["pos_of", "phone#grip"]],
  ], { dur: 1, loop: true })]]);
  const playback = createPlayback(await program(raw("root", [
    ["at", 0.2], ["blend", "std:pose/handoff", { speed: 2, loop: true }],
  ]), std));
  const frame = (x: number): AnchorFrame => ({ position: [x, 0, 0], rotation: IDENTITY });
  const anchors = new Map([["palm_l", frame(1)], ["laptop#keyboard", frame(2)], ["desk#spot", frame(3)]]);
  type Capture = { effector: string; cueTime: number; anchor: string; tip: string; offset: number | undefined; rate: number | undefined; total: number | undefined; scrub: boolean | undefined; revision: number };
  const captures: Capture[] = [];
  let revision = 0;
  const arms: Vec3[] = [];
  const host: MixerHost = {
    anchor: name => anchors.get(name),
    captureRevision: () => revision,
    capturePin: (effector, cueTime, anchor, tip, valueFrame) => {
      captures.push({ effector, cueTime, anchor, tip, offset: valueFrame?.timelineOffset,
        rate: valueFrame?.timelineRate, total: valueFrame?.total, scrub: valueFrame?.scrub, revision });
      return { effector: { position: [0, 0, 0], rotation: IDENTITY }, anchor: frame(cueTime) };
    },
    base: () => ({ bones: new Map() }), pose() {},
    prop: target => { anchors.set("phone#grip", frame(target.transform.position[0]!)); },
    arm: target => { arms.push(target.point); },
  };
  const mixer = createMixer(host);
  const render = (time: number) => {
    arms.length = 0;
    mixer.frame(playback.eval(time, host).sources, { total: time, dt: 0.01 });
    assert.equal(arms.length, 1, `arm at ${time}`);
    return arms[0]!;
  };
  approx(render(0.25), [3, 0, 0]);
  approx(render(0.61), [0.6, 0, 0]);
  approx(render(0.625), [0.6, 0, 0]);
  assert.equal(captures.length, 1, "held frames do not recapture");
  revision = 1;
  approx(render(0.63), [0.6, 0, 0]);
  assert.equal(captures.length, 2, "a capture revision change recaptures the held boundary");
  approx(render(0.67), [2, 0, 0]);
  approx(render(0.75), [3, 0, 0]);
  approx(render(1.11), [1.1, 0, 0]);
  approx(render(1.125), [1.1, 0, 0]);
  assert.deepEqual(captures, [
    { effector: "hand_l", cueTime: 0.2 + 0.8 / 2, anchor: "phone#grip", tip: "index", offset: 0.2, rate: 2, total: 0.82, scrub: false, revision: 0 },
    { effector: "hand_l", cueTime: 0.2 + 0.8 / 2, anchor: "phone#grip", tip: "index", offset: 0.2, rate: 2, total: 0.86, scrub: false, revision: 1 },
    { effector: "hand_l", cueTime: 1.1, anchor: "phone#grip", tip: "index", offset: 0.2, rate: 2, total: 1.82, scrub: false, revision: 1 },
  ]);
});
