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
