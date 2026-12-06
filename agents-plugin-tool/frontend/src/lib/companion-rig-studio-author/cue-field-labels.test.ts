import assert from "node:assert/strict";
import { test } from "node:test";
import { cueFieldLabel } from "./cue-field-labels.ts";
import { extractNumericLiterals, formatASTPath } from "./numbers.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { renderStudioInspector } from "./inspector.ts";
import { groupTimeline } from "./timeline.ts";
import { Element } from "./workspace-fixture.test.ts";

test("semantic labels cover points, Euler angles, look direction, parameters, and unknown paths", () => {
  const cases: [unknown[], (string | number)[], string][] = [
    ...["pos", "offset", "pole", "via"].flatMap(key => [0, 1, 2].map(axis =>
      [["ik", "hand_l", [0, 0, 0], { [key]: [1, 2, 3] }], [3, key, axis], ["X", "Y", "Z"][axis] + " (m)"] as [unknown[], (string | number)[], string])),
    ...[0, 1, 2].flatMap(axis => [
      [["ik", "hand_l", ["rel", "hips", 1, 2, 3]], [2, axis + 2], ["X", "Y", "Z"][axis] + " (m)"],
      [["prop", "phone", ["world", [1, 2, 3]]], [2, 1, axis], ["X", "Y", "Z"][axis] + " (m)"],
      [["hips", [1, 2, 3]], [1, axis], ["X", "Y", "Z"][axis] + " (m)"],
      [["look", ["rel", "head", 1, 2, 3]], [1, axis + 2], ["X", "Y", "Z"][axis] + " (m)"],
      [["bone", "head", 1, 2, 3], [axis + 2], ["Rx", "Ry", "Rz"][axis] + " (°)"],
      [["pose", { head: [1, 2, 3] }], [1, "head", axis], ["Rx", "Ry", "Rz"][axis] + " (°)"],
      [["ik", "hand_l", [0, 0, 0], { rot: [1, 2, 3] }], [3, "rot", axis], ["Rx", "Ry", "Rz"][axis] + " (°)"],
      [["hips", [0, 0, 0], [1, 2, 3]], [2, axis], ["Rx", "Ry", "Rz"][axis] + " (°)"],
    ] as [unknown[], (string | number)[], string][]),
    [["look", ["dir", 12, 34]], [1, 1], "Yaw (°)"],
    [["look", ["dir", 12, 34]], [1, 2], "Pitch (°)"],
    [["ik", "hand_l", [0, 0, 0], { dur: 1, w: .5, arc: .2, split: .4 }], [3, "dur"], "dur (s)"],
    ...["w", "arc", "split"].map(key => [["ik", "hand_l", [0, 0, 0], { [key]: .5 }], [3, key], key] as [unknown[], (string | number)[], string]),
    [["expr", "happy", ["osc", .5, 1]], [2, 1], "[2][1]"],
    [["ik", "hand_l", [0, 0, 0], { offset: [["osc", .5, 1], 0, 0] }], [3, "offset", 0, 1], "[3].offset[0][1]"],
    [["ik", "hand_l", [0, 0, 0], { unknown: [1, 2, 3] }], [3, "unknown", 0], "[3].unknown[0]"],
  ];
  for (const [step, relative, expected] of cases) {
    const doc: ClipV2Document = { schema: "ws-companion-clip/v2", key: "labels", steps: [step] };
    const path = formatASTPath(["steps", 0, ...relative]);
    const chip = extractNumericLiterals(doc).find(chip => formatASTPath(chip.path) === path)!;
    assert.ok(chip, path);
    assert.equal(cueFieldLabel(doc, chip), expected, path);
  }
});

test("rendered semantic chips keep the full AST tooltip and localize direction words", () => {
  Object.assign(globalThis, { document: { createElement: (tag: string) => new Element(tag) },
    window: { wsT: (key: string) => key.endsWith(".yaw") ? "Lacet" : key.endsWith(".pitch") ? "Tangage" : key } });
  try {
    const doc: ClipV2Document = { schema: "ws-companion-clip/v2", key: "labels",
      steps: [["ik", "hand_l", ["rel", "hips", 1, 2, 3], { rot: [4, 5, 6] }], ["look", ["dir", 12, 34]]] };
    const root = new Element();
    renderStudioInspector(root as unknown as HTMLElement, doc, groupTimeline(doc)[0], false, doc, "", false, {
      begin() {}, end() {}, number() {}, async source() {}, cue() {}, metadata() {}, error(error) { throw error; },
    }, { compact: true });
    for (const [path, label] of [
      ["steps[0][2][2]", "X (m)"], ["steps[0][3].rot[0]", "Rx (°)"],
      ["steps[1][1][1]", "Lacet (°)"], ["steps[1][1][2]", "Tangage (°)"],
    ]) {
      const chip = root.querySelectorAll(".rsa-number").find(node => node.dataset.path === path)!;
      assert.equal(chip.title, path);
      assert.equal(chip.querySelector(".rsa-number-label")!.textContent, label);
    }
  } finally { delete (globalThis as { window?: unknown }).window; }
});
