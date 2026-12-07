import assert from "node:assert/strict";
import { test } from "node:test";
import { compileClip } from "./compile.ts";
import type { ResolvedClip } from "./closure.ts";
import { validateClipV2 } from "./validate.ts";

function compile(steps: unknown[], refs: readonly string[] = []) {
  const { document } = validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "root", dur: 2, steps }));
  const child = validateClipV2('{"schema":"ws-companion-clip/v2","key":"child","dur":0.5,"steps":[]}').document;
  const assets = new Map<string, ResolvedClip>(refs.map(ref => [ref, { source: "v2", document: child, refs: [] }]));
  return compileClip(document, assets);
}

test("track cues carry their authored step index and exact authored time", () => {
  const clip = compile([
    ["future_op", 1], ["at", 0.35], ["ik", "hand_r", ["rel", "hips", 0.3, 0.4, 0.2], { dur: 0.2 }],
    ["at", 1.2], ["ik_off", "hand_r"], ["look", "camera"],
  ]);
  const [ik, off] = clip.tracks.get("ik:hand_r")!;
  assert.deepEqual(ik!.source, { step: 2, atS: 0.35 });
  assert.equal(ik!.tick, 350);
  assert.deepEqual(off!.source, { step: 4, atS: 1.2 });
  assert.deepEqual(clip.tracks.get("look")![0]!.source, { step: 5, atS: 1.2 });
});

test("a pose step expands into bone cues that share one step provenance", () => {
  const clip = compile([["pose", { head: [0, 10, 0], leftUpperArm: [0, 0, 30] }]]);
  const head = clip.tracks.get("bone:head")![0]!, arm = clip.tracks.get("bone:leftUpperArm")![0]!;
  assert.deepEqual(head.source, { step: 0, atS: 0 });
  assert.equal(head.source, arm.source);
});

test("marks, blend instances and blend stops carry provenance", () => {
  const clip = compile([["at", 0.1], ["mark", "touch"], ["blend", "child", { id: "a" }], ["at", 0.9], ["blend_off", "child", { id: "a" }]], ["child"]);
  assert.deepEqual(clip.marks[0]!.source, { step: 1, atS: 0.1 });
  assert.deepEqual(clip.blends[0]!.source, { step: 2, atS: 0.1 });
  assert.deepEqual(clip.blends[0]!.stop!.source, { step: 4, atS: 0.9 });
});

test("provenance is never serialized and does not change value equality", () => {
  const clip = compile([["at", 0.5], ["mark", "m"], ["expr", "happy", 0.8], ["blend", "child"]], ["child"]);
  const cue = clip.tracks.get("expr:happy")![0]!;
  for (const entry of [cue, clip.marks[0]!, clip.blends[0]!]) {
    assert.equal(Object.keys(entry).includes("source"), false);
    assert.equal(JSON.stringify(entry).includes("source"), false);
  }
  assert.deepStrictEqual(clip.marks, [{ tick: 500, name: "m" }]);
  assert.deepStrictEqual({ ...cue }.source, undefined);
});
