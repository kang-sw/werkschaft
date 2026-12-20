import assert from "node:assert/strict";
import test from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { IDENTITY, eulerXYZ, mixVec, rotate, add } from "./math.ts";
import type { Vec3 } from "./math.ts";
import type { MixerHost } from "./mixer.ts";
import type { IKTarget } from "./track.ts";
import { sampleTrack } from "./track.ts";
import { planRuntimeStages, planStages, stageAnchors } from "./stage-plan.ts";
import type { StageInput } from "./stage-plan.ts";
import type { AnchorFrame } from "./value.ts";

const wrist: Vec3 = [.2, 1.1, .3];
const index: Vec3 = [.17, 1.2, .3], little: Vec3 = [.23, 1.2, .3];
const rot: Vec3 = [23, -14, 37];
const palm = { palm_index: index, palm_little: little, rot };
const at = (position: Vec3): AnchorFrame => ({ position, rotation: IDENTITY });
async function program(steps: unknown[], children: Record<string, unknown[]> = {}) {
  const point = (value: unknown): unknown => Array.isArray(value) && value.length === 3 && typeof value[0] === "number"
    ? ["add", ["pos_of", "world"], value] : value;
  const raw = (key: string, steps: unknown[]) => JSON.stringify({
    schema: "ws-companion-clip/v2", key: key.split("/").at(-1), dur: 4, fade: [0, "hold"],
    steps: (steps as unknown[][]).map(step => {
      if (step[0] === "ik") {
        const options = { ...step[3] as Record<string, unknown> };
        for (const name of ["palm_index", "palm_little", "pole"]) if (name in options) options[name] = point(options[name]);
        return [step[0], step[1], point(step[2]), options];
      }
      if (step[0] === "prop" && Array.isArray(step[2]) && step[2][0] === "world")
        return [step[0], step[1], ["world", point(step[2][1])], step[3]];
      return step;
    }),
  });
  return engine.compileClosure(await engine.loadClipClosure("root", (_source, ref) =>
    ref === "root" ? raw("root", steps) : children[ref] && raw(ref, children[ref]!)));
}
function host(anchor: MixerHost["anchor"] = () => undefined) {
  const arms: (IKTarget & { weight: number })[] = [];
  const h: MixerHost = { anchor: name => name === "world" ? at([0, 0, 0]) : anchor(name), base: () => ({ bones: new Map() }), pose() {}, arm: (target, weight) => arms.push({ ...target, weight }) };
  return { h, arms };
}
function render(p: Awaited<ReturnType<typeof program>>, total: number, h: MixerHost, scrub = true) {
  engine.createMixer(h).frame(engine.createPlayback(p).eval(total, h, { scrub }).sources, { total, dt: 0, scrub });
}
function approx(actual: readonly number[] | undefined, expected: readonly number[]) {
  assert.ok(actual);
  assert.ok(actual.every((v, i) => Math.abs(v - expected[i]!) < 1e-12), actual + " vs " + expected);
}

test("world palm points reach host.arm with the written fallback rotation", async () => {
  const { h, arms } = host();
  render(await program([["ik", "hand_l", wrist, palm]]), .5, h);
  approx(arms[0]!.palmIndex, index); approx(arms[0]!.palmLittle, little);
  approx(arms[0]!.point, wrist); approx(arms[0]!.rotation, eulerXYZ(rot));
});

test("object-local palm points follow staged prop/socket transforms", async () => {
  let phone = at([9, 9, 9]);
  const q = eulerXYZ([0, 0, 90]);
  const { h, arms } = host(name => name === "phone#grip" ? phone : undefined);
  h.prop = target => { phone = { ...target.transform, relativeScale: 2 }; };
  render(await program([
    ["prop", "phone", ["world", [1, 2, 3]], { rot: [0, 0, 90], show: true }],
    ["ik", "hand_l", wrist, { ...palm, palm_index: ["rel", "phone#grip", .03, .1, 0],
      palm_little: ["rel", "phone#grip", -.03, .1, 0] }],
  ]), .5, h);
  approx(arms[0]!.palmIndex, add([1, 2, 3], rotate([.06, .2, 0], q)));
  approx(arms[0]!.palmLittle, add([1, 2, 3], rotate([-.06, .2, 0], q)));
});

test("one missing or non-finite palm anchor drops both points, retaining wrist and rot", async () => {
  for (const missing of ["phone#index", "phone#little"]) {
    const { h, arms } = host(name => name === missing ? undefined : at(index));
    const p = await program([["ik", "hand_l", wrist, { ...palm,
      palm_index: ["pos_of", "phone#index"], palm_little: ["pos_of", "phone#little"] }]]);
    render(p, .5, h);
    assert.equal(arms[0]!.palmIndex, undefined); assert.equal(arms[0]!.palmLittle, undefined);
    approx(arms[0]!.rotation, eulerXYZ(rot)); approx(arms[0]!.point, wrist);
  }
  const { h, arms } = host(() => at([Infinity, 0, 0]));
  render(await program([["ik", "hand_l", wrist, { ...palm, palm_index: ["pos_of", "phone#index"] }]]), .5, h);
  assert.equal(arms[0]!.palmIndex, undefined); assert.equal(arms[0]!.palmLittle, undefined);
});

test("palm interpolation follows pole rules, including a plain wrist endpoint", async () => {
  const nextIndex: Vec3 = [.3, 1.3, .4], nextLittle: Vec3 = [.4, 1.3, .4];
  for (const endpoint of [{ ...palm, palm_index: nextIndex, palm_little: nextLittle }, { rot }]) {
    const { h, arms } = host();
    render(await program([["ik", "hand_l", wrist, { ...palm, pole: index }], ["at", 1],
      ["ik", "hand_l", wrist, { ...endpoint, pole: nextIndex, dur: 1, ease: "linear" }]]), 1.5, h);
    approx(arms[0]!.palmIndex, "palm_index" in endpoint ? mixVec(index, nextIndex, .5) : index);
    approx(arms[0]!.palmLittle, "palm_little" in endpoint ? mixVec(little, nextLittle, .5) : little);
    approx(arms[0]!.pole, mixVec(index, nextIndex, .5));
  }
});

test("missing palm during a live transition cannot resurrect the outgoing palm", async () => {
  let present = true;
  const { h, arms } = host(() => present ? at(index) : undefined);
  const p = engine.createPlayback(await program([["ik", "hand_l", wrist, palm], ["at", 1],
    ["ik", "hand_l", wrist, { ...palm, palm_index: ["pos_of", "phone#index"], dur: 1 }]]));
  const mixer = engine.createMixer(h);
  for (const time of [.5, 1.1, 1.2]) {
    if (time > 1.1) present = false;
    mixer.frame(p.eval(time, h).sources, { total: time, dt: .1 });
  }
  assert.equal(arms.at(-1)!.palmIndex, undefined); assert.equal(arms.at(-1)!.palmLittle, undefined);
});

test("mirrored sources swap palm anchor sides just like wrist and pole", async () => {
  const seen: string[] = [];
  const { h, arms } = host(name => { seen.push(name); return at(name.endsWith("_r") ? [2, 3, 4] : [7, 8, 9]); });
  render(await program([["blend", "std:pose/palm", { mirror: true }]], {
    "std:pose/palm": [["ik", "hand_l", ["pos_of", "hand_r"], {
      palm_index: ["rel", "palm_r", .02, 0, 0], palm_little: ["rel", "palm_r", -.02, 0, 0],
      pole: ["pos_of", "shoulder_l"],
    }]],
  }), .5, h);
  assert.equal(arms[0]!.effector, "hand_r");
  approx(arms[0]!.point, [7, 8, 9]); approx(arms[0]!.pole, [2, 3, 4]);
  approx(arms[0]!.palmIndex, [7.02, 8, 9]); approx(arms[0]!.palmLittle, [6.98, 8, 9]);
  assert.ok(seen.includes("palm_l"));
});

test("palm handoff lookups use the captured prop rather than its newly attached frame", async () => {
  let phone = at([1, 2, 3]);
  const { h, arms } = host(name => name.startsWith("phone#") ? phone : at([8, 8, 8]));
  h.prop = target => { phone = target.transform; };
  h.propAnchor = (_name, _anchor, transform) => transform;
  render(await program([
    ["prop", "phone", ["world", [1, 2, 3]], { show: true }],
    ["ik", "hand_l", wrist, { ...palm, palm_index: ["rel", "phone#grip", .02, .1, 0],
      palm_little: ["rel", "phone#grip", -.02, .1, 0] }],
    ["at", 1], ["prop", "phone", ["attach", "palm_l"], { dur: .5, show: true }],
  ]), 1.2, h);
  approx(arms[0]!.palmIndex, [1.02, 2.1, 3]); approx(arms[0]!.palmLittle, [.98, 2.1, 3]);
});

test("cross-source palm cycle falls back every frame and preserves the raw compiled cues", async () => {
  const p = await program([["blend", "std:pose/arm", { id: "arm" }], ["blend", "std:pose/prop", { id: "prop" }]], {
    "std:pose/arm": [["ik", "hand_l", wrist, { ...palm,
      palm_index: ["rel", "phone#grip", .02, .1, 0], palm_little: ["rel", "phone#grip", -.02, .1, 0] }]],
    "std:pose/prop": [["prop", "phone", ["attach", "palm_l"], { show: true }]],
  });
  const { h, arms } = host(() => at([1, 2, 3]));
  const playback = engine.createPlayback(p), mixer = engine.createMixer(h);
  for (let i = 0; i < 4; i++) {
    const sources = playback.eval(i / 10, h).sources;
    const inputs = sources.flatMap(s => s.tracks.map(track => ({
      cue: track.cue, previous: track.previous,
      name: track.cue.kind === "ik" ? track.cue.effector : track.cue.kind === "prop" ? track.cue.name : "",
    })));
    assert.throws(() => planStages(inputs), /cyclic IK\/prop/);
    assert.doesNotThrow(() => mixer.frame(sources, { total: i / 10, dt: .1 }));
    assert.equal(arms.at(-1)!.palmIndex, undefined); assert.equal(arms.at(-1)!.palmLittle, undefined);
    approx(arms.at(-1)!.point, wrist); approx(arms.at(-1)!.rotation, eulerXYZ(rot));
    const cue = inputs.find(i => i.cue.kind === "ik")!.cue;
    assert.ok(cue.kind === "ik" && cue.palmIndex && cue.palmAnchors!.length);
  }
});

test("palm fallback retains duplicated target/pole/rot anchors and non-palm cycles still throw", async () => {
  for (const option of ["pole", "rot_of", "target"]) {
    const opts = { ...palm, palm_index: ["pos_of", "phone#grip"], palm_little: ["rel", "phone#grip", .1, 0, 0],
      ...(option === "pole" ? { pole: ["pos_of", "phone#grip"] } : option === "rot_of" ? { rot_of: "phone#grip" } : {}) };
    const p = await program([["ik", "hand_l", option === "target" ? ["pos_of", "phone#grip"] : wrist, opts]]);
    const track = engine.createPlayback(p).eval(0, { anchor: () => at(index) }).sources[0]!.tracks[0]!;
    const item: StageInput = { cue: track.cue, name: "hand_l", omitPalm: true };
    assert.ok(stageAnchors(item).some(a => a.name === "phone#grip"), option);
    const prop = await program([["prop", "phone", ["attach", "palm_l"], { show: true }]]);
    const other = engine.createPlayback(prop).eval(0, { anchor: () => at(index) }).sources[0]!.tracks[0]!;
    assert.throws(() => planRuntimeStages([item, { cue: other.cue, name: "phone" }]), /cyclic IK\/prop/);
  }
  const p = await program([["blend", "std:pose/arm", { id: "arm" }], ["blend", "std:pose/prop", { id: "prop" }]], {
    "std:pose/arm": [["ik", "hand_l", ["pos_of", "phone#grip"], { rot }]],
    "std:pose/prop": [["prop", "phone", ["attach", "palm_l"], { show: true }]],
  });
  const { h } = host(() => at(index));
  assert.throws(() => render(p, 0, h), /cyclic IK\/prop/);
});

test("cycle fallback strips outgoing palm ancestry and IK-off fades", async () => {
  const p = await program([["blend", "std:pose/arm", { id: "arm" }], ["blend", "std:pose/prop", { id: "prop" }]], {
    "std:pose/arm": [
      ["ik", "hand_l", wrist, { ...palm, solver: "two_bone" }],
      ["at", .5], ["ik", "hand_l", wrist, { solver: "desk_lock", rot, dur: 1 }],
      ["at", .7], ["ik", "hand_l", wrist, { ...palm, dur: 1,
        palm_index: ["pos_of", "phone#index"], palm_little: ["pos_of", "phone#little"] }],
      ["at", .9], ["ik_off", "hand_l", { dur: 1 }],
    ],
    "std:pose/prop": [["prop", "phone", ["attach", "palm_l"], { show: true }]],
  });
  const { h, arms } = host(() => at(index)), playback = engine.createPlayback(p), mixer = engine.createMixer(h);
  for (const total of [.1, .6, .8, 1]) {
    mixer.frame(playback.eval(total, h, { scrub: true }).sources, { total, dt: 0, scrub: true });
    if (total < .8) continue;
    let target: IKTarget | undefined = arms.at(-1)!;
    for (; target; target = target.blendFrom) {
      assert.equal(target.palmIndex, undefined); assert.equal(target.palmLittle, undefined);
    }
  }
  assert.ok(arms.at(-1)!.weight > 0, "release retains wrist solve");
});

test("acyclic runtime planning retains input identity without fallback copies", async () => {
  const p = await program([["ik", "hand_l", wrist, palm]]);
  const track = engine.createPlayback(p).eval(0, { anchor: () => undefined }).sources[0]!.tracks[0]!;
  const item = { cue: track.cue, name: "hand_l" };
  assert.equal(planRuntimeStages([item])[0]!.node.items[0], item);
});

test("palm-ignoring sampling equals the pre-feature wrist target and written rot", async () => {
  const { h } = host();
  const withPalm = engine.createPlayback(await program([["ik", "hand_l", wrist, palm]]));
  const plain = engine.createPlayback(await program([["ik", "hand_l", wrist, { rot }]]));
  const a = sampleTrack(withPalm.eval(.5, h, { scrub: true }).sources[0]!.tracks[0]!, {}, undefined, false, true);
  const b = sampleTrack(plain.eval(.5, h, { scrub: true }).sources[0]!.tracks[0]!, {});
  assert.deepEqual(a, b);
});

test("#103 cold scrub and live palm_l -> laptop#keyboard handoff keep phone#screen continuous (#103)", async () => {
  const laptop: Vec3 = [2, 1, .5];
  // The prop is authored before the hand on purpose: staging must still run
  // the hand first so the transition start reads the post-IK palm, not the
  // pre-IK bone pose, at the exact handoff tick.
  const p = await program([
    ["prop", "phone", ["attach", "palm_l"], { show: true }],
    ["ik", "hand_l", wrist, { rot }],
    ["ik", "head", ["pos_of", "phone#screen"]],
    ["at", .8], ["prop", "phone", ["attach", "laptop#keyboard"], { show: true, dur: .095 }],
  ]);
  const run = (scrub: boolean) => {
    let palm = at([-2, 2, -1]);
    let screen = at([0, 0, 0]);
    const order: string[] = [];
    const heads: Vec3[] = [];
    const h: MixerHost = {
      anchor: name => name === "world" ? at([0, 0, 0]) : name === "palm_l" ? palm
        : name === "laptop#keyboard" ? at(laptop) : name === "phone#screen" ? screen : undefined,
      base: () => ({ bones: new Map() }), pose() {},
      arm(target) { order.push("arm:" + target.effector); if (target.effector === "hand_l") palm = at(target.point); },
      head(target) { order.push("head"); heads.push(target.point); },
      prop(target) { order.push("prop:" + target.name); if (target.name === "phone") screen = target.transform; },
    };
    const playback = engine.createPlayback(p), mixer = engine.createMixer(h);
    const seen = new Map<number, Vec3>(), orders = new Map<number, string[]>();
    for (const time of [.79, .799, .8, .81, .85, .895, .9]) {
      if (scrub) { palm = at([-2, 2, -1]); screen = at([0, 0, 0]); }
      order.length = 0; heads.length = 0;
      mixer.frame(playback.eval(time, h, { scrub }).sources, { total: time, dt: .01, scrub });
      assert.equal(heads.length, 1, "head reads phone#screen at " + time);
      seen.set(time, heads[0]!); orders.set(time, [...order]);
    }
    return { seen, orders };
  };
  const cold = run(true), live = run(false);
  assert.deepEqual(cold.orders.get(.8), ["arm:hand_l", "prop:phone", "head"], "hand stages before the outgoing prop at .800");
  approx(cold.seen.get(.799), wrist);
  approx(cold.seen.get(.8), wrist);
  approx(cold.seen.get(.895), laptop);
  approx(cold.seen.get(.9), laptop);
  for (const result of [cold, live]) {
    let toLaptop = Infinity, fromPalm = -Infinity;
    for (const time of [.79, .799, .8, .81, .85, .895, .9]) {
      const point = result.seen.get(time)!;
      const dLaptop = Math.hypot(...point.map((v, i) => v - laptop[i]!));
      const dPalm = Math.hypot(...point.map((v, i) => v - wrist[i]!));
      assert.ok(dLaptop <= toLaptop + 1e-9 && dPalm >= fromPalm - 1e-9, "no snap or backtrack at " + time);
      toLaptop = dLaptop; fromPalm = dPalm;
    }
    approx(result.seen.get(.8), wrist);
  }
  for (const time of [.79, .799, .8, .81, .85, .895, .9]) approx(live.seen.get(time), cold.seen.get(time)!);
});

test("#103 outgoing attach cycle pins only during the transition, then reads the landed prop (#103)", async () => {
  const children = {
    "std:pose/propfirst": [["prop", "phone", ["attach", "palm_l"], { show: true }],
      ["at", .5], ["prop", "phone", ["attach", "laptop#keyboard"], { show: true, dur: .5 }]],
    "std:pose/handphone": [["ik", "hand_l", wrist, { ...palm,
      palm_index: ["rel", "phone#grip", .02, .1, 0], palm_little: ["rel", "phone#grip", -.02, .1, 0] }]],
  };
  for (const mode of ["capture", "fallback"] as const) {
    let grip = at([0, 0, 0]);
    const arms: IKTarget[] = [];
    const order: string[] = [];
    let pinCalls = 0;
    const h: MixerHost = {
      anchor: name => name === "world" ? at([0, 0, 0]) : name === "palm_l" ? at([1, 2, 3])
        : name === "laptop#keyboard" ? at([2, 1, .5]) : name.startsWith("phone#") ? grip : undefined,
      base: () => ({ bones: new Map() }), pose() {},
      arm(target) { arms.push(target); order.push("arm"); },
      prop(target) { order.push("prop"); grip = target.transform; },
      propAnchor: (_name, _anchor, transform) => transform,
      ...(mode === "capture" ? { capturePin: () => { ++pinCalls; return { effector: at([0, 0, 0]), anchor: at([9, 9, 9]) }; } } : {}),
    };
    const playback = engine.createPlayback(await program([
      ["blend", "std:pose/propfirst", { id: "prop" }],
      ["blend", "std:pose/handphone", { id: "hand" }],
    ], children)), mixer = engine.createMixer(h);
    const frame = (time: number) => {
      arms.length = 0; order.length = 0;
      mixer.frame(playback.eval(time, h, { scrub: true }).sources, { total: time, dt: .01, scrub: true });
      assert.equal(arms.length, 1);
      return arms[0]!;
    };
    // Mid-transition the arm reads the boundary grip: the capturePin stub
    // value when the host can capture it, else the previous attachment.
    const pinned = frame(.75);
    approx(pinned.palmIndex, mode === "capture" ? [9.02, 9.1, 9] : [1.02, 2.1, 3]);
    approx(pinned.palmLittle, mode === "capture" ? [8.98, 9.1, 9] : [.98, 2.1, 3]);
    assert.deepEqual(order, ["arm", "prop"], "the blocked arm stages first under the pin");
    // After the transition the pin is released: the palm reads the landed
    // prop at the laptop and no further boundary capture is taken.
    const landed = frame(1.1);
    approx(landed.palmIndex, [2.02, 1.1, .5]);
    approx(landed.palmLittle, [1.98, 1.1, .5]);
    assert.deepEqual(order, ["prop", "arm"]);
    if (mode === "capture") assert.equal(pinCalls, 1);
  }
});

test("#103 previous anchors stage only while transitioning; stale and zero-duration edges drop (#103)", async () => {
  const stageInput = async (steps: unknown[], time: number, kind: "prop" | "ik", fraction?: number) => {
    const p = await program(steps);
    const track = engine.createPlayback(p).eval(time, { anchor: () => at([0, 0, 0]) }, { scrub: true })
      .sources[0]!.tracks.find(t => t.cue.kind === kind)!;
    const cue = track.cue;
    const item: StageInput = { cue, previous: track.previous,
      name: cue.kind === "prop" ? cue.name : cue.kind === "ik" ? cue.effector : "", fraction };
    return item;
  };
  const names = (item: StageInput) => stageAnchors(item).map(a => a.name);
  const keys = (items: StageInput[]) => planStages(items).map(p => p.node.key);
  const handSteps = [["ik", "hand_l", ["pos_of", "phone#grip"], { rot: [0, 0, 0] }]];
  const hand = await stageInput(handSteps, .1, "ik");
  const propSteps = [["prop", "phone", ["attach", "palm_l"], { show: true }],
    ["at", .8], ["prop", "phone", ["attach", "laptop#keyboard"], { show: true, dur: .095 }]];
  const prop = await stageInput(propSteps, .85, "prop");
  // Outgoing prop: the previous palm attachment is a real dependency only
  // while the transition runs; the IK predecessor behaves the same way.
  assert.ok(names({ ...prop, fraction: .5 }).includes("palm_l"));
  assert.deepEqual(names({ ...prop, fraction: 1 }), ["laptop#keyboard"]);
  const ikSteps = [["ik", "hand_l", ["pos_of", "phone#grip"], { rot: [0, 0, 0] }],
    ["at", 1], ["ik", "hand_l", ["pos_of", "world"], { rot: [0, 0, 0], dur: 1 }]];
  const ik = await stageInput(ikSteps, 1.5, "ik");
  assert.ok(names({ ...ik, fraction: .5 }).some(n => n === "phone#grip"));
  assert.ok(!names({ ...ik, fraction: 1 }).includes("phone#grip"));
  // Planning follows the same edges: hand first under the outgoing handoff,
  // prop first once the edge is stale, and no edge at zero duration.
  assert.deepEqual(keys([hand, { ...prop, fraction: .5 }]), ["ik:hand_l", "prop:phone"]);
  assert.deepEqual(keys([hand, { ...prop, fraction: 1 }]), ["prop:phone", "ik:hand_l"]);
  const zeroProp = await stageInput([["prop", "phone", ["attach", "palm_l"], { show: true }],
    ["at", .8], ["prop", "phone", ["attach", "laptop#keyboard"], { show: true }]], .85, "prop");
  assert.deepEqual(names({ ...zeroProp, fraction: 0 }), ["laptop#keyboard"]);
  assert.deepEqual(keys([hand, { ...zeroProp, fraction: 0 }]), ["prop:phone", "ik:hand_l"]);
  // Permanent cycles still reject strictly: a hand reading the palm-attached
  // prop with no transition away, and a leaving prop whose current cue still
  // reads the hand.
  const stuck = await stageInput([["prop", "phone", ["attach", "palm_l"], { show: true }]], .1, "prop");
  assert.throws(() => planRuntimeStages([hand, stuck]), /cyclic IK\/prop/);
  const aiming = await stageInput([["prop", "phone", ["attach", "palm_l"], { show: true }],
    ["at", .5], ["prop", "phone", ["attach", "laptop#keyboard"], { show: true, dur: .5, aim: ["pos_of", "palm_l"] }]], .75, "prop");
  assert.throws(() => planRuntimeStages([hand, { ...aiming, fraction: .5 }]), /cyclic IK\/prop/);
});

test("#103 previous-only palm refs omit in blended cycles, preserving non-palm reads unmutated (#103)", async () => {
  const wristB: Vec3 = [.3, 1.2, .4];
  const anchors = new Map<string, Vec3>([["desk#spot", [3, 0, 0]], ["chest", [5, 0, 0]]]);
  const { h, arms } = host(name => { const point = anchors.get(name); return point ? at(point) : undefined; });
  h.prop = () => {};
  const p = await program([
    ["blend", "std:pose/armpalm", { id: "arm" }],
    ["blend", "std:pose/prophand", { id: "prop" }],
  ], {
    "std:pose/armpalm": [
      ["ik", "hand_l", wrist, { ...palm,
        palm_index: ["rel", "phone#grip", .02, .1, 0], palm_little: ["rel", "phone#grip", -.02, .1, 0],
        pole: ["pos_of", "desk#spot"] }],
      ["at", 1], ["ik", "hand_l", wristB, { rot, pole: ["pos_of", "chest"], dur: 1 }],
    ],
    "std:pose/prophand": [["prop", "phone", ["attach", "palm_l"], { show: true }]],
  });
  const playback = engine.createPlayback(p);
  const sources = playback.eval(1.5, h, { scrub: true }).sources;
  const tracks = sources.flatMap(s => s.tracks);
  const armTrack = tracks.find(t => t.cue.kind === "ik")!;
  const propTrack = tracks.find(t => t.cue.kind === "prop")!;
  const previous = armTrack.previous;
  assert.ok(previous?.kind === "ik" && previous.palmAnchors?.length);
  const beforeNames = previous.anchors.map(a => a.name);
  const beforePalm = previous.palmAnchors!.length;
  const item: StageInput = { cue: armTrack.cue, previous, name: "hand_l", fraction: .5 };
  const omitted = stageAnchors({ ...item, omitPalm: true }).map(a => a.name);
  assert.ok(!omitted.includes("phone#grip"), "previous palm refs omitted");
  assert.ok(omitted.includes("desk#spot") && omitted.includes("chest"), "non-palm reads preserved");
  assert.ok(stageAnchors(item).some(a => a.name === "phone#grip"));
  const propItem: StageInput = { cue: propTrack.cue, previous: propTrack.previous, name: "phone", fraction: propTrack.fraction };
  assert.doesNotThrow(() => planRuntimeStages([item, propItem]));
  assert.equal(item.omitPalm, undefined, "planning does not mutate the caller's item");
  assert.deepEqual(previous.anchors.map(a => a.name), beforeNames);
  assert.equal(previous.palmAnchors!.length, beforePalm);
  // Rendering resolves the cycle the same way: no palm anywhere in the
  // blend ancestry, while point and the interpolated pole survive.
  engine.createMixer(h).frame(playback.eval(1.5, h, { scrub: true }).sources, { total: 1.5, dt: 0, scrub: true });
  assert.equal(arms.length, 1);
  let target: IKTarget | undefined = arms[0]!;
  for (; target; target = target.blendFrom) {
    assert.equal(target.palmIndex, undefined);
    assert.equal(target.palmLittle, undefined);
  }
  approx(arms[0]!.point, [.25, 1.15, .35]);
  approx(arms[0]!.pole, [4, 0, 0]);
});
