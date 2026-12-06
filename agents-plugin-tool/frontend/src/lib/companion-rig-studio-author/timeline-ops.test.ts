import test from "node:test";
import assert from "node:assert/strict";
import { validateClipV2, type ClipV2Document } from "../companion-clip-v2/validate.ts";
import {
  V2_EASINGS, dedupeBoneWrites, readKeyframes, insertKeyframe, duplicateKeyframe,
  deleteKeyframe, retimeKeyframe, previousKeyframe, nextKeyframe, setKeyframeEasing, matchSeam,
} from "./timeline-ops.ts";

function doc(): ClipV2Document {
  return validateClipV2(JSON.stringify({
    schema: "ws-companion-clip/v2", key: "wave", dur: 5, loop: [1, 3],
    steps: [
      ["bone", "head", 0, 0, 0], ["at", 1], ["mark", "start"],
      ["pose", { head: [10, 20, 30], leftHand: [1, 2, 3] }, { dur: 0.1, ease: "linear" }],
      ["ik", "hand_l", ["pin"]], ["at", 2], ["expr", "happy", 0.5],
      ["at", 3], ["mark", "end"], ["bone", "head", 90, 0, 0],
      ["expr", "sad", 0.2], ["at", 4], ["look", "camera"],
    ],
  })).document;
}
function frame(document: ClipV2Document, atS: number): readonly (readonly unknown[])[] {
  return readKeyframes(document).find(key => key.atS === atS)!.steps;
}
function assertValid(document: ClipV2Document): void { validateClipV2(JSON.stringify(document)); }
function freeze<T>(value: T): T {
  if (value && typeof value === "object") {
    Object.freeze(value);
    Object.values(value).forEach(freeze);
  }
  return value;
}

test("insert merges repeated at groups and deduplicates pose/bone writes per bone with last-write precedence", () => {
  const original = freeze(doc());
  const result = insertKeyframe(original, 1, [
    ["bone", "head", 40, 50, 60],
    ["pose", { head: [70, 80, 90], rightHand: [4, 5, 6] }, { ease: "step" }],
    ["bone", "leftHand", 7, 8, 9],
  ]);
  assert.deepEqual(JSON.parse(JSON.stringify(frame(result, 1))), [
    ["mark", "start"], ["ik", "hand_l", ["pin"]],
    ["pose", { head: [70, 80, 90], rightHand: [4, 5, 6] }, { ease: "step" }],
    ["bone", "leftHand", 7, 8, 9],
  ]);
  assert.deepEqual(result.loop, [1, 3]);
  assert.equal(frame(original, 1)[1]![0], "pose");
  assertValid(result);
});

test("partial pose maps retain untouched bones and original cue options", () => {
  const result = dedupeBoneWrites([
    ["pose", { head: [1, 2, 3], leftHand: [4, 5, 6] }, { dur: 0.3 }],
    ["bone", "head", 7, 8, 9],
  ]);
  assert.deepEqual(JSON.parse(JSON.stringify(result)), [
    ["pose", { leftHand: [4, 5, 6] }, { dur: 0.3 }], ["bone", "head", 7, 8, 9],
  ]);
});

test("CRUD preserves partial loop, marks, ordering, and complete document headers without mutating source", () => {
  const original = freeze(doc());
  const before = JSON.stringify(original);
  let result = insertKeyframe(original, 2.5, [["bone", "jaw", 2, 3, 4]]);
  result = duplicateKeyframe(result, 1, 1.5);
  result = retimeKeyframe(result, 1.5, 1.75);
  result = deleteKeyframe(result, 2.5);
  assert.deepEqual(result.loop, [1, 3]);
  assert.equal(result.dur, 5);
  assert.deepEqual(readKeyframes(result).map(key => key.atS), [0, 1, 1.75, 2, 3, 4]);
  assert.deepEqual(frame(result, 1.75), frame(original, 1));
  assert.equal(JSON.stringify(original), before);
  assertValid(result);
});

test("empty inserted keyframe survives and deleting the last key leaves a valid empty timeline", () => {
  const empty: ClipV2Document = { schema: "ws-companion-clip/v2", key: "blank", dur: 3, loop: [1, 2], steps: [] };
  const result = insertKeyframe(empty, 1.25);
  assert.deepEqual(result.steps, [["at", 1.25]]);
  assert.deepEqual(JSON.parse(JSON.stringify(deleteKeyframe(result, 1.25))), empty);
});

test("retime/duplicate refuse collisions and operations refuse missing sources", () => {
  for (const operation of [duplicateKeyframe, retimeKeyframe]) {
    assert.throws(() => operation(doc(), 1, 2), /occupied/);
    assert.throws(() => operation(doc(), 1.5, 2.5), /exist/);
  }
  assert.throws(() => deleteKeyframe(doc(), 1.5), /exist/);
  assert.deepEqual(retimeKeyframe(doc(), 1, 1), insertKeyframe(doc(), 1));
});

test("time checks refuse NaN, infinity, negative, out-of-range, and submillisecond inputs", () => {
  for (const atS of [-1, NaN, Infinity, 600.001, 0.0001]) {
    assert.throws(() => insertKeyframe(doc(), atS), /millisecond/);
    if (atS !== 0.0001) assert.throws(() => nextKeyframe(doc(), atS), /Playhead/);
  }
  assert.equal(readKeyframes(insertKeyframe(doc(), 1.001)).some(key => key.atS === 1.001), true);
});

test("navigation is strictly previous/next, including exact keys and empty boundaries", () => {
  assert.equal(previousKeyframe(doc(), 2), 1);
  assert.equal(nextKeyframe(doc(), 2), 3);
  assert.equal(previousKeyframe(doc(), 2.5), 2);
  assert.equal(previousKeyframe(doc(), 2.0001), 2);
  assert.equal(nextKeyframe(doc(), 2.0001), 3);
  assert.equal(nextKeyframe(doc(), 2.5), 3);
  assert.equal(previousKeyframe(doc(), 0), undefined);
  assert.equal(nextKeyframe(doc(), 600), undefined);
  assert.equal(nextKeyframe({ ...doc(), steps: [] }, 0), undefined);
});

test("easing offers exactly seven production values and preserves pose operands, cue options, and loop", () => {
  assert.deepEqual(V2_EASINGS, ["linear", "ease_in", "ease_out", "ease_in_out", "ease_out_back", "spring", "step"]);
  for (const ease of V2_EASINGS) {
    const original = freeze(doc());
    const result = setKeyframeEasing(original, 1, ease);
    const pose = frame(result, 1)[1]!;
    assert.deepEqual(pose[1], frame(original, 1)[1]![1]);
    assert.deepEqual(pose[2], { dur: 0.1, ease });
    assert.deepEqual(frame(result, 1)[0], ["mark", "start"]);
    assert.deepEqual(frame(result, 1)[2], ["ik", "hand_l", ["pin"], { ease }]);
    assert.deepEqual(result.loop, [1, 3]);
    assertValid(result);
  }
  assert.throws(() => setKeyframeEasing(doc(), 1, "bounce" as typeof V2_EASINGS[number]), /Invalid v2 easing/);
});

test("easing handles optional hips rotation operands and skips reflex/mark cues", () => {
  const original = insertKeyframe(doc(), 2, [["hips", [0, 0, 0], [1, 2, 3]], ["reflex", "blink", "off"]]);
  const result = setKeyframeEasing(original, 2, "spring");
  assert.deepEqual(frame(result, 2).find(step => step[0] === "hips"), ["hips", [0, 0, 0], [1, 2, 3], { ease: "spring" }]);
  assert.deepEqual(frame(result, 2).find(step => step[0] === "reflex"), ["reflex", "blink", "off"]);
  assertValid(result);
});

test("seam uses partial loop boundaries and synchronizes pose without disturbing unrelated end cues", () => {
  const original = freeze(doc());
  const result = matchSeam(original);
  assert.deepEqual(frame(result, 3), [
    ["mark", "end"], ["expr", "sad", 0.2],
    ["pose", frame(original, 1)[1]![1], { dur: 0, ease: "linear" }], ["ik", "hand_l", ["pin"]],
  ]);
  assert.deepEqual(frame(result, 4), frame(original, 4));
  assert.deepEqual(result.loop, [1, 3]);
  assertValid(result);
});

test("explicit seam bounds create an endpoint and replace same-channel cues only", () => {
  const source = insertKeyframe(doc(), 1, [["expr", "happy", 1], ["prop", "phone", ["attach", "left_hand"]]]);
  const result = matchSeam(source, 1, 4);
  assert.equal(frame(result, 4).some(step => step[0] === "look"), true);
  assert.equal(frame(result, 4).some(step => step[0] === "prop"), true);
  assertValid(matchSeam(source, 1, 4.5));
});

test("mutations preserve unknown fields and keep malformed known syntax hard", () => {
  assert.throws(() => insertKeyframe(doc(), 2.5, [["bone", "head", 1, 2, 3, { dur: 1 }]]), /crosses loop/);
  assert.throws(() => insertKeyframe(doc(), 1, [["at", 2]]), /cannot contain at/);
  assert.throws(() => insertKeyframe(doc(), 1, [["bone", "unknown", 1, 2, 3]]), /humanoid/);
  const header = insertKeyframe({ ...doc(), locked: true } as ClipV2Document, 1);
  assert.equal(Reflect.get(header, "locked"), true);
  assert.deepEqual(validateClipV2(JSON.stringify(header)).warnings, ['unknown header field "locked"; ignored']);
  const option = insertKeyframe(doc(), 1, [["bone", "head", 1, 2, 3, { locked: true }]]);
  assert.equal(Reflect.get(frame(option, 1).at(-1)![5] as object, "locked"), true);
  const index = option.steps.findIndex(step => step[0] === "bone" && step[5] && Object.hasOwn(step[5] as object, "locked"));
  assert.deepEqual(validateClipV2(JSON.stringify(option)).warnings,
    ['steps[' + index + ']: unknown option "locked" for bone; ignored']);
  const result = insertKeyframe(doc(), 1);
  assert.deepEqual(Object.keys(result).sort(), ["dur", "key", "loop", "schema", "steps"]);
});

test("keyframe reads are detached from the source and repeated at instructions coalesce", () => {
  const original = doc();
  original.steps.splice(4, 0, ["at", 1]);
  const keys = readKeyframes(original);
  assert.equal(keys.filter(frame => frame.atS === 1).length, 1);
  const copy = keys[0]!.steps[0] as unknown[];
  copy[2] = 100;
  assert.equal(original.steps[0]![2], 0);
});
