import assert from "node:assert/strict";
import { test } from "node:test";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { extractNumericLiterals, patchNumericLiteral, formatASTPath } from "./numbers.ts";
import { groupTimeline, selectTimelineGroup } from "./timeline.ts";

const raw = {
  schema: "ws-companion-clip/v2", key: "author", dur: 5, loop: [1, 4], fade: [0.2, "hold"],
  steps: [
    ["mark", "intro"], ["at", 1], ["mark", "reach"],
    ["bone", "head", 1, ["osc", 2, 3, 0.5], 4, { dur: 0.5 }],
    ["pose", { spine: [5, 6, 7], chest: [["clamp", ["noise", 0.2, 0.3, 42], -1, 1], 8, 9] }],
    ["ik", "hand_r", ["add", ["uv_of", "phone#screen", ["remap", ["pulse", 0.2, 2, 0.5, 0.1], 0, 1, 0.1, 0.9], 0.7, 0.01],
      [0, ["x", ["sub", ["pos_of", "hand_r"], ["pos_of", "hips"]]], 0]],
      { w: 0.9, split: 0.5, offset: [["osc", 0.1, 2], 0, 0], rot: ["vec", 10, 11, 12] }],
    ["hips", [0, 0.1, 0], [13, 14, 15], { arc: [0, 0.2, 0], dur: 0.5 }],
    ["expr", "happy", 0.6], ["blend", "other", { loop: [0, 1], speed: 1.5 }],
    ["at", 1], ["mark", "same"], ["at", 3], ["look", ["dir", 16, 17]],
  ],
};
function document() { return validateClipV2(JSON.stringify(raw)).document; }

test("extract every numeric leaf recursively, with immutable paths and field units", () => {
  const doc = document();
  const literals = extractNumericLiterals(doc);
  function count(node: unknown): number {
    if (typeof node === "number") return 1;
    if (node && typeof node === "object") return Object.values(node).reduce<number>((n, value) => n + count(value), 0);
    return 0;
  }
  assert.equal(literals.length, count(doc.steps));
  assert.ok(Object.isFrozen(literals));
  for (const item of literals) {
    assert.ok(Object.isFrozen(item));
    assert.ok(Object.isFrozen(item.path));
    assert.equal(item.path[0], "steps");
  }
  const byPath = (path: string) => literals.find(item => formatASTPath(item.path) === path)!;
  assert.equal(byPath("steps[1][1]").unit, "time");
  assert.equal(byPath("steps[1][1]").step, 0.05);
  assert.equal(byPath("steps[3][2]").step, 1);
  assert.equal(byPath("steps[4][1].spine[0]").unit, "angle");
  assert.equal(byPath("steps[3][3][1]").unit, "scalar");
  assert.equal(byPath("steps[5][2][1][3]").unit, "uv");
  assert.equal(byPath("steps[5][3].rot[1]").unit, "angle");
  assert.equal(byPath("steps[6][1][1]").step, 0.01);
  assert.equal(byPath("steps[6][2][0]").step, 1);
  assert.equal(byPath("steps[6][3].dur").unit, "time");
  assert.equal(byPath("steps[7][2]").step, 0.05);
  assert.equal(byPath("steps[12][1][1]").step, 1);
  assert.equal(byPath("steps[5][2][1][2][1][4]").atS, 1);
  assert.equal(byPath("steps[5][2][1][2][1][4]").stepIndex, 5);
  assert.equal(byPath("steps[5][2][1][2][1][4]").cueIndex, 2);
  assert.equal(formatASTPath(["steps", 0, 1, "odd.key"]), 'steps[0][1]["odd.key"]');
});

test("patch a deeply nested leaf with full-document equality except that leaf", () => {
  const doc = document();
  const before = JSON.stringify(doc);
  const path = ["steps", 5, 2, 1, 2, 1, 4] as const;
  const patched = patchNumericLiteral(doc, path, 0.3);
  const expected = JSON.parse(before);
  expected.steps[5][2][1][2][1][4] = 0.3;
  assert.equal(JSON.stringify(patched), JSON.stringify(expected));
  assert.equal(JSON.stringify(doc), before);
  assert.equal(patched.steps[4], doc.steps[4]);
  assert.equal(patched.loop, doc.loop);
  validateClipV2(JSON.stringify(patched));
  for (const invalid of [
    ["dur"], ["steps", 999, 0], ["steps", -1, 1], ["steps", 3, 0], ["steps", 3, "length"],
    ["steps", 3, 99], ["steps", 3, 1], ["steps", 4, 1, "constructor"], ["steps", 3, 2, "x"],
  ]) assert.throws(() => patchNumericLiteral(doc, invalid, 2));
  for (const value of [NaN, Infinity, -Infinity]) assert.throws(() => patchNumericLiteral(doc, ["steps", 3, 2], value), /finite/);
});

test("at/mark groups merge equal timestamps; selection chooses latest at, including implicit zero", () => {
  const groups = groupTimeline(document());
  assert.deepEqual(groups.map(group => group.atS), [0, 1, 3]);
  assert.deepEqual(groups[1]!.atStepIndices, [1, 9]);
  assert.deepEqual(groups[1]!.marks.map(mark => mark.name), ["reach", "same"]);
  assert.deepEqual(groups[1]!.cues.map(cue => cue.stepIndex), [3, 4, 5, 6, 7, 8]);
  assert.equal(selectTimelineGroup(groups, 0.5), groups[0]);
  assert.equal(selectTimelineGroup(groups, 1), groups[1]);
  assert.equal(selectTimelineGroup(groups, 2.999), groups[1]);
  assert.equal(selectTimelineGroup(groups, 30), groups[2]);
  assert.equal(selectTimelineGroup(groupTimeline(validateClipV2('{"schema":"ws-companion-clip/v2","key":"x","steps":[["at",2]]}').document), 1), undefined);
  assert.equal(selectTimelineGroup([], 0), undefined);
  assert.ok(Object.isFrozen(groups[1]!.cues));
  assert.throws(() => selectTimelineGroup(groups, NaN));
  assert.throws(() => selectTimelineGroup(groups, -1));
});
