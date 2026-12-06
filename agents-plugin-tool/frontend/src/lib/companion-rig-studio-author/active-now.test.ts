import assert from "node:assert/strict";
import { test } from "node:test";
import { compileClip } from "../companion-clip-v2/compile.ts";
import type { ResolvedClip } from "../companion-clip-v2/closure.ts";
import { createPlayback } from "../companion-clip-v2/playback.ts";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { activeAt } from "./active-now.ts";
import type { ActiveNowInput, ActiveItem } from "./active-now.ts";
import type { LimbContext } from "./limb-context.ts";
import { skeletonFixture } from "./multi-ik-fixture.ts";

function fixture(steps: unknown[][]) {
  const document = validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "root", dur: 3, steps })).document;
  const child = validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "child", dur: .1, steps: [] })).document;
  const assets = new Map<string, ResolvedClip>([
    ["root", { source: "v2", document, refs: [] }], ["child", { source: "v2", document: child, refs: [] }],
  ]);
  const clip = compileClip(document, assets);
  const input: ActiveNowInput = { clip, document, tS: 0, readOnly: false, isLocked: () => false };
  function limb(tS: number): LimbContext {
    const skeleton = skeletonFixture();
    const host = { anchor: (name: string) => skeleton.nodes[name] ? skeleton.world(name) : undefined };
    const playback = createPlayback({ closure: { root: "root", clips: assets }, reactive: clip.reactive,
      clips: new Map([["root", clip], ["child", compileClip(child, assets)]]), expandedInstances: 0 });
    const sources = playback.eval(tS, host, { scrub: true, loop: false }).sources;
    return { baseline: skeleton.source, host, sources, own: { source: sources[0]!, clip, document } };
  }
  return { input, limb, at: (tS: number, changes: Partial<ActiveNowInput> = {}) => activeAt({ ...input, tS, ...changes }) };
}
const ik = (effector = "hand_l", options = {}) => ["ik", effector, ["rel", "hips", .3, .4, .2], options];
function only(items: readonly ActiveItem[]): ActiveItem {
  assert.equal(items.length, 1);
  return items[0]!;
}

/** Preserve functions by identity while snapshotting Maps, non-enumerable provenance and memory. */
function snapshot(value: unknown): unknown {
  if (value instanceof Map) return [...value].map(([key, child]) => [snapshot(key), snapshot(child)]);
  if (value instanceof Set) return [...value].map(snapshot);
  if (Array.isArray(value)) return value.map(snapshot);
  if (value && typeof value === "object") return Object.fromEntries(Object.getOwnPropertyNames(value)
    .map(key => [key, snapshot((value as Record<string, unknown>)[key])]));
  return value;
}

test("empty root reports empty summary and five fixed owners", () => {
  const result = fixture([]).at(.5);
  assert.deepEqual(result.items, []);
  assert.deepEqual(result.summary, { kind: "empty" });
  assert.deepEqual(result.owners, ["hand_r", "hand_l", "head", "look", "hips"].map(handle => ({ handle, item: null })));
});

test("holds use the last cue at or before tick; exact provenance is never frame-snapped", () => {
  const f = fixture([["at", .35], ik(), ["at", 1], ik()]);
  assert.equal(f.at(.34).items.length, 0);
  assert.equal(only(f.at(.35).items).reason, "authored");
  assert.equal(f.at(.35).summary.kind, "editable");
  const held = only(f.at(.7).items);
  assert.equal(held.reason, "inherited"); assert.equal(held.atS, .35); assert.equal(held.step, 1);
  assert.deepEqual(f.at(.7).summary, { kind: "held", item: held });
  assert.equal(only(f.at(1).items).step, 3);
  assert.equal(only(f.at(.35000000000000003).items).reason, "authored");
});

test("duration starts authored, interpolates strictly inside, then holds", () => {
  const f = fixture([["at", .35], ik("hand_r", { dur: .4 })]);
  assert.equal(only(f.at(.35).items).reason, "authored");
  const inside = only(f.at(.55).items);
  assert.equal(inside.reason, "interpolating"); assert.equal(inside.fraction, .5);
  assert.equal(f.at(.55).summary.kind, "held");
  const end = only(f.at(.75).items);
  assert.equal(end.reason, "inherited"); assert.equal(end.fraction, undefined);
});

test("ik_off interpolates its release then removes the effector", () => {
  const f = fixture([ik(), ["at", .5], ["ik_off", "hand_l", { dur: .4 }]]);
  assert.equal(only(f.at(.4).items).opcode, "ik");
  assert.equal(only(f.at(.5).items).reason, "authored");
  const releasing = only(f.at(.7).items);
  assert.equal(releasing.opcode, "ik_off"); assert.equal(releasing.reason, "interpolating");
  assert.equal(releasing.fraction, .5); assert.equal(releasing.atS, .5); assert.equal(releasing.focus, undefined);
  assert.equal(f.at(.9).items.length, 0); assert.equal(f.at(.9).summary.kind, "empty");
  const instant = fixture([ik(), ["at", .5], ["ik_off", "hand_l"]]);
  assert.equal(instant.at(.5).items.length, 0);
});

test("overlapping channels sort by lane, authored time and step, with actual focus targets only", () => {
  const f = fixture([
    ["at", .35], ["pose", { spine: [0, 0, 0], head: [0, 0, 0] }],
    ik("hand_r", { pole: ["rel", "hips", 0, 0, 1] }), ik("head"),
    ["look", ["dir", 0, 0]], ["expr", "happy", .5], ["reflex", "lipsync", "on"],
    ["hips", [0, 0, 0]], ["prop", "phone", ["world", ["rel", "hips", 0, 1, 0]], { show: true }], ["mark", "m"],
  ]);
  const active = f.at(.35);
  assert.deepEqual(active.items.map(item => item.lane), ["pose", "ik", "look", "head", "head", "face", "voice", "motion", "props", "props"]);
  for (const item of active.items) {
    if (item.opcode === "bone") assert.deepEqual(item.focus, { kind: "bone", bone: item.detail });
    else if (["ik", "look", "hips", "prop"].includes(item.opcode)) assert.deepEqual(item.focus, { kind: "cue", step: item.step, slot: "target" });
    else assert.equal(item.focus, undefined);
  }
  assert.deepEqual(active.owners.map(owner => owner.item?.opcode ?? null), ["ik", null, "ik", "look", "hips"]);
  assert.equal(f.at(.351).items.some(item => item.opcode === "mark"), false);
  const detach = only(fixture([["prop", "phone", ["detach"]]]).at(.5).items);
  assert.equal(detach.focus, undefined);
});

test("same-tick cues use engine latestAt ordering; provenance-free held entries are skipped", () => {
  const f = fixture([ik("hand_l"), ik("hand_l"), ["bone", "spine", 0, 0, 0]]);
  assert.equal(f.at(0).items.find(item => item.opcode === "ik")!.step, 1);
  const old = { ...f.input.clip, tracks: new Map([...f.input.clip.tracks].map(([key, track]) =>
    [key, track.map(cue => ({ ...cue }))])) };
  assert.deepEqual(f.at(0, { clip: old }).items, []);
});

test("locks and read-only precede temporal reasons, intrinsic capabilities apply to transform channels", () => {
  const f = fixture([["at", .35], ik()]);
  assert.equal(only(f.at(.55, { isLocked: t => t === .35 }).items).reason, "locked");
  assert.equal(f.at(.35, { isLocked: () => true }).summary.kind, "locked");
  assert.equal(only(f.at(.55, { readOnly: true, isLocked: () => true }).items).reason, "read-only");
  assert.equal(f.at(.35, { readOnly: true }).summary.kind, "read-only");
  const look = fixture([["look", ["pos_of", "head"]]]);
  assert.equal(only(look.at(.5).items).reason, "read-only");
  assert.equal(only(look.at(.5).items).focus?.kind, "cue");
  for (const step of [["expr", "happy", .5], ["reflex", "blink", "on"], ["mark", "m"]]) {
    const other = fixture([step]);
    assert.equal(only(other.at(0).items).reason, "authored");
    assert.equal(only(other.at(0, { isLocked: () => true }).items).reason, "locked");
    assert.equal(only(other.at(0, { readOnly: true, isLocked: () => true }).items).reason, "read-only");
  }
});

test("dynamic programs interpolate for their entire hold, stay authored at start, and don't infect successors", () => {
  const f = fixture([
    ["at", .35], ["bone", "spine", ["osc", 10, 1], 0, 0, { dur: .2 }], ["expr", "happy", ["osc", .5, 1]],
    ["at", 2], ["bone", "spine", 0, 0, 0],
  ]);
  assert.ok(f.at(.35).items.every(item => item.reason === "authored" && item.dynamic));
  assert.ok(f.at(.45).items.every(item => item.reason === "interpolating" && item.dynamic));
  assert.ok(f.at(1).items.every(item => item.reason === "interpolating" && item.fraction === undefined));
  const staticBone = f.at(2.5).items.find(item => item.opcode === "bone")!;
  assert.equal(staticBone.dynamic, false); assert.equal(staticBone.reason, "inherited");
});

test("blocked FK agrees with current arm ownership, keeps shoulders writable, and takes priority", () => {
  const f = fixture([
    ["at", .35], ["pose", { leftUpperArm: [0, 0, 0], leftLowerArm: [0, 0, 0], leftHand: [0, 0, 0], leftShoulder: [0, 0, 0] }], ik(),
  ]);
  const limb = f.limb(.7);
  const observed = f.at(.7, { limb, readOnly: true, isLocked: () => true });
  for (const item of observed.items.filter(item => item.opcode === "bone")) {
    if (item.detail === "leftShoulder") { assert.equal(item.reason, "read-only"); continue; }
    assert.equal(item.reason, "blocked");
    assert.deepEqual(item.blockedBy, { step: 2, atS: .35, effector: "hand_l" });
  }
  assert.equal(f.at(.7).items.some(item => item.reason === "blocked"), false);
  const zero = fixture([["bone", "leftHand", 0, 0, 0], ik("hand_l", { w: 0 })]);
  assert.equal(zero.at(.5, { limb: zero.limb(.5) }).items.some(item => item.reason === "blocked"), false);
});

test("an IK cue owned by a different root step is blocked and summary identifies its owner", () => {
  const f = fixture([ik(), ["at", .5], ik()]);
  // The displayed root cue is early while the supplied current stage context has the later owner.
  const result = f.at(0, { limb: f.limb(.7), readOnly: true, isLocked: () => true });
  assert.equal(result.summary.kind, "blocked");
  assert.deepEqual(only(result.items).blockedBy, { step: 2, atS: .5, effector: "hand_l" });
});

test("summary prefers any editable authored IK over other blocked or inherited handles", () => {
  const f = fixture([ik("hand_r"), ["at", .5], ik("hand_l")]);
  const active = f.at(.5);
  assert.equal(active.summary.kind, "editable"); assert.equal(active.summary.item?.detail, "hand_l");
  const latest = f.at(1);
  assert.equal(latest.summary.kind, "held"); assert.equal(latest.summary.item?.detail, "hand_l");
});

test("blends live until stop plus fade, controls link to their own authored time, marks are exact only", () => {
  const f = fixture([
    ["at", .35], ["blend", "child", { id: "a", dur: .2 }],
    ["at", 1], ["blend_off", "child", { id: "a", dur: .4 }], ["mark", "release"],
  ]);
  assert.equal(f.at(.3).items.length, 0);
  assert.equal(only(f.at(.35).items).reason, "authored");
  assert.equal(only(f.at(.45).items).reason, "interpolating");
  assert.equal(only(f.at(.8).items).reason, "inherited"); // child duration .1 does not retire its held state
  assert.deepEqual(f.at(1).items.map(item => item.opcode), ["blend_off", "mark"]);
  const fade = only(f.at(1.2).items);
  assert.equal(fade.atS, 1); assert.equal(fade.step, 3); assert.equal(fade.reason, "interpolating"); assert.equal(fade.fraction, .5);
  assert.equal(fade.focus, undefined);
  assert.equal(f.at(1.4).items.length, 0);
  const replacement = fixture([["blend", "child"], ["at", .5], ["blend", "child", { dur: .3 }]]);
  assert.deepEqual(replacement.at(.6).items.map(item => [item.opcode, item.step]), [["blend", 2], ["blend", 2]]);
  assert.equal(replacement.at(.8).items.length, 1);
});

test("observing leaves document, clip including provenance, sources, track memory and limb context unchanged", () => {
  const f = fixture([
    ["bone", "leftUpperArm", 0, 0, 0], ik("hand_l", { dur: 1 }),
    ["expr", "happy", ["osc", .5, 1]], ["mark", "m"],
  ]);
  const input = { ...f.input, tS: .5, limb: f.limb(.5) };
  const before = snapshot(input);
  activeAt(input); activeAt(input);
  assert.deepStrictEqual(snapshot(input), before);
});
