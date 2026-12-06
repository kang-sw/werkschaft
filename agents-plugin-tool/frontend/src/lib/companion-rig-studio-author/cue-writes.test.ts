import assert from "node:assert/strict";
import { test } from "node:test";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { writeCues } from "./cue-writes.ts";
const doc = (steps: unknown[][]) => validateClipV2(JSON.stringify({
  schema: "ws-companion-clip/v2", key: "writes", dur: 3, steps,
})).document;

// The validator intentionally parses records with null prototypes.
const equalJSON = (actual: unknown, expected: unknown) =>
  assert.deepEqual(JSON.parse(JSON.stringify(actual)), JSON.parse(JSON.stringify(expected)));
test("writeCues retains future hips options when replacing a known channel at implicit zero", () => {
  const base = doc([["hips", [0, 0, 0], { future_option: 1 }], ["mark", "retain"]]);
  const before = JSON.stringify(base);
  const next = writeCues(base, [["hips", [1, 2, 3], { dur: 0 }]], 0);
  equalJSON(next.steps[0], ["hips", [1, 2, 3], { future_option: 1, dur: 0 }]);
  equalJSON(next.steps[1], base.steps[1]);
  assert.equal(JSON.stringify(base), before);
});
test("unknown bone options remain on a separate bone even when a matching pose exists", () => {
  const base = doc([["pose", { head: [0, 0, 0] }, { dur: 0 }],
    ["bone", "leftHand", 0, 0, 0, { future_bone: { x: 1 }, ease: "linear", dur: .2 }],
    ["at", 1], ["mark", "untouched"]]);
  const next = writeCues(base, [["bone", "leftHand", 10, 20, 30, { dur: 0 }]], 0);
  equalJSON(next.steps.find(s => s[0] === "bone"),
    ["bone", "leftHand", 10, 20, 30, { future_bone: { x: 1 }, dur: 0 }]);
  equalJSON(next.steps.find(s => s[0] === "pose")?.[1], { head: [0, 0, 0] });
  equalJSON(next.steps.at(-1), base.steps.at(-1));
});
test("known rewrites preserve unknown pose options and never dedup ignored raw steps", () => {
  const unknown = ["future_move", { malformed: "opaque" }];
  const base = doc([["pose", { leftHand: [0, 0, 0], head: [1, 2, 3] }, { future_pose: true }],
    unknown, ["ik", "future_arm", null, { alien: 1 }]]);
  const next = writeCues(base, [["bone", "leftHand", 5, 6, 7, { dur: 0 }]], 0);
  const bone = next.steps.find(s => s[0] === "bone")!;
  assert.equal((bone[5] as Record<string, unknown>).future_pose, true);
  equalJSON(next.steps.find(s => s[0] === "future_move"), unknown);
  equalJSON(next.steps.find(s => s[1] === "future_arm"), base.steps[2]);
});
test("split timestamp groups coalesce known channels and retain all future names", () => {
  const base = doc([["at", 1], ["hips", [0, 0, 0], { future_a: 1 }], ["at", 1],
    ["hips", [1, 0, 0], { future_b: 2 }], ["at", 2], ["expr", "happy", .5]]);
  const next = writeCues(base, [["hips", [2, 3, 4], { dur: 0 }]], 1);
  assert.equal(next.steps.filter(s => s[0] === "hips").length, 1);
  equalJSON(next.steps.find(s => s[0] === "hips")?.[2], { future_a: 1, future_b: 2, dur: 0 });
  equalJSON(next.steps.at(-1), base.steps.at(-1));
});
test("new playhead groups use the millisecond floor and preserve raw future AST", () => {
  const base = doc([["hips", [0, 0, 0]], ["at", 2], ["future", [9, { raw: true }]]]);
  const next = writeCues(base, [["bone", "head", 1, 2, 3, { dur: 0 }]], 1.2349);
  assert.ok(next.steps.some(s => s[0] === "at" && s[1] === 1.234));
  equalJSON(next.steps.at(-1), base.steps.at(-1));
  assert.throws(() => writeCues(base, [], NaN), /finite/);
});
test("retained __proto__ names remain own JSON fields without polluting prototypes", () => {
  const base = validateClipV2('{"schema":"ws-companion-clip/v2","key":"writes","dur":3,"steps":[["hips",[0,0,0],{"__proto__":{"future":1}}]]}').document;
  const next = writeCues(base, [["hips", [1, 0, 0], { dur: 0 }]], 0);
  assert.ok(JSON.stringify(next).includes('"__proto__":{"future":1}'));
  assert.equal(({} as Record<string, unknown>).future, undefined);
});

test("repeated hips moves with bone replacements skip internal tombstones and retain future data", () => {
  const unknown = ["future_move", { opaque: [1, 2] }];
  let current = doc([["at", .5], ["bone", "hips", 0, 0, 0, { future_bone: true }],
    ["hips", [0, 0, 0], { future_hips: { raw: 1 } }], unknown, ["at", 1], ["mark", "keep"]]);
  for (const x of [.1, .2, .3]) {
    const before = JSON.stringify(current);
    const next = writeCues(current, [["bone", "hips", x, 0, 0, { dur: 0 }],
      ["hips", [x, 0, 0], { dur: 0 }]], .5);
    assert.equal(JSON.stringify(current), before, "the prior committed document stays immutable");
    equalJSON(next.steps.find(s => s[0] === "bone"), ["bone", "hips", x, 0, 0, { future_bone: true, dur: 0 }]);
    equalJSON(next.steps.find(s => s[0] === "hips"), ["hips", [x, 0, 0], { future_hips: { raw: 1 }, dur: 0 }]);
    equalJSON(next.steps.find(s => s[0] === "future_move"), unknown);
    equalJSON(next.steps.at(-1), ["mark", "keep"]);
    assert.ok(next.steps.every(s => s.length > 0), "no tombstones escape the writer");
    assert.equal(next.steps.filter(s => s[0] === "bone").length, 1);
    assert.equal(next.steps.filter(s => s[0] === "hips").length, 1);
    current = next;
  }
  const hipsOnly = writeCues(current, [["hips", [.4, 0, 0], { dur: 0 }]], .5);
  equalJSON(hipsOnly.steps.find(s => s[0] === "bone"), current.steps.find(s => s[0] === "bone"));
});
