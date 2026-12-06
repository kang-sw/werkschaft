import assert from "node:assert/strict";
import { test } from "node:test";
import { compileClip } from "../companion-clip-v2/compile.ts";
import type { ResolvedClip } from "../companion-clip-v2/closure.ts";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { activeLaneIds, entryIsDynamic, LANE_ORDER, laneOfCue, projectLanes, stepSourceOf } from "./lanes.ts";
import type { LaneId } from "./lanes.ts";
import { activeAt } from "./active-now.ts";

function fixture(steps: unknown[][]) {
  const document = validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "root", dur: 3, steps })).document;
  const child = validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "child", dur: .2, steps: [] })).document;
  const assets = new Map<string, ResolvedClip>([["child", { source: "v2", document: child, refs: [] }]]);
  return { document, clip: compileClip(document, assets) };
}

test("all compiled opcodes map to the eight lanes, grouping pose expansion per source step", () => {
  const { clip } = fixture([
    ["at", .35],
    ["pose", { spine: [0, 0, 0], chest: [0, 0, 0], head: [0, 0, 0], neck: [0, 0, 0] }, { dur: .2 }],
    ["bone", "leftEye", 0, 0, 0], ["bone", "rightEye", 0, 0, 0], ["bone", "jaw", 0, 0, 0],
    ["ik", "hand_l", ["rel", "hips", 0, 1, 0]], ["ik", "hand_r", ["rel", "hips", 0, 1, 0]],
    ["ik", "head", ["rel", "hips", 0, 1, 0]], ["look", ["dir", 0, 0]], ["expr", "happy", .5],
    ["reflex", "blink", "on"], ["reflex", "saccade", "off"], ["reflex", "lipsync", "on"], ["reflex", "spring", "auto"],
    ["hips", [0, 0, 0]], ["prop", "phone", ["world", ["rel", "hips", 0, 1, 0]], { show: true }],
    ["mark", "start"], ["blend", "child", { id: "one", dur: .4 }],
    ["at", 1], ["ik_off", "hand_l"], ["ik_off", "head"], ["blend_off", "child", { id: "one", dur: .3 }],
  ]);
  const rows = projectLanes(clip, atS => atS === .35);
  assert.deepEqual(rows.map(row => row.id), ["pose", "ik", "look", "head", "face", "voice", "motion", "props"]);
  const steps: Record<LaneId, number[]> = {
    pose: [1, 4], ik: [5, 6, 19], look: [8], head: [1, 2, 3, 7, 20],
    face: [9, 10, 11], voice: [12], motion: [13, 14, 17, 21], props: [15, 16],
  };
  for (const row of rows) {
    assert.deepEqual(row.diamonds.map(d => d.step), steps[row.id]);
    for (const diamond of row.diamonds) {
      assert.equal(diamond.atS, diamond.step >= 19 ? 1 : .35);
      assert.equal(diamond.locked, diamond.atS === .35);
      assert.equal(diamond.dynamic, false);
    }
  }
  assert.equal(rows[0]!.diamonds[0]!.durS, .2);
  assert.deepEqual(rows[0]!.diamonds[0]!.opcodes, ["bone"]);
  assert.equal(rows[6]!.diamonds[2]!.durS, .4);
  assert.equal(rows[6]!.diamonds[3]!.durS, .3);
  assert.deepEqual(rows[6]!.diamonds[3]!.opcodes, ["blend_off"]);
  for (const track of clip.tracks.values()) for (const cue of track) {
    assert.ok(steps[laneOfCue(cue)].includes(stepSourceOf(cue)!.step));
  }
});

test("oscillating programs stay in their opcode lane and don't mark subsequent static cues dynamic", () => {
  const { clip } = fixture([
    ["at", .35], ["bone", "spine", ["osc", 10, 1], 0, 0, { dur: .2 }],
    ["expr", "happy", ["osc", .5, 1]],
    ["at", 1], ["bone", "spine", 0, 0, 0],
  ]);
  const rows = projectLanes(clip, () => false);
  assert.equal(rows[0]!.diamonds[0]!.dynamic, true);
  assert.equal(rows[0]!.diamonds[1]!.dynamic, false);
  assert.equal(rows[4]!.diamonds[0]!.dynamic, true);
  assert.equal(rows[6]!.diamonds.length, 0);
  assert.equal(entryIsDynamic(clip.tracks.get("bone:spine")![1]!), false);
});

test("replacement stops remain blend opcodes and repeated stops group once per source step", () => {
  const { clip } = fixture([
    ["blend", "child", { id: "one" }], ["blend", "child", { id: "two" }],
    ["at", .5], ["blend_off", "child", { dur: .2 }],
    ["at", 1], ["blend", "child"], ["at", 1.5], ["blend", "child", { dur: .3 }],
  ]);
  const diamonds = projectLanes(clip, () => false)[6]!.diamonds;
  assert.deepEqual(diamonds.map(d => [d.step, d.opcodes]), [[0, ["blend"]], [1, ["blend"]], [3, ["blend_off"]], [5, ["blend"]], [7, ["blend"]]]);
  assert.equal(diamonds.at(-1)!.durS, .3);
});

test("each grouped diamond takes maximum duration and distinct first-seen opcodes", () => {
  const { clip } = fixture([["pose", { spine: [0, 0, 0], chest: [0, 0, 0] }]]);
  const a = clip.tracks.get("bone:spine")![0]!, b = clip.tracks.get("bone:chest")![0]!;
  const later = Object.defineProperty({ ...b, duration: 600 }, "source", { value: b.source });
  const synthetic = { ...clip, tracks: new Map([["a", [{ ...a, source: a.source, duration: 200 }]], ["b", [later]]]) };
  const diamond = projectLanes(synthetic, () => false)[0]!.diamonds[0]!;
  assert.equal(diamond.durS, .6);
  assert.deepEqual(diamond.opcodes, ["bone"]);
});

test("eight rows always exist; entries without provenance are skipped", () => {
  const { clip } = fixture([]);
  assert.deepEqual(projectLanes(clip, () => false), LANE_ORDER.map(id => ({ id, diamonds: [] })));
  const populated = fixture([["bone", "head", 0, 0, 0], ["mark", "m"], ["blend", "child"]]).clip;
  const old = { ...populated,
    tracks: new Map([...populated.tracks].map(([key, track]) => [key, track.map(cue => ({ ...cue }))])),
    blends: populated.blends.map(blend => ({ ...blend })), marks: populated.marks.map(mark => ({ ...mark })),
  };
  assert.ok(projectLanes(old, () => false).every(row => row.diamonds.length === 0));
});

test("active only uses the same lane ids, including dynamic values in their own lane", () => {
  const { clip, document } = fixture([["bone", "head", ["osc", 2, 1], 0, 0], ["reflex", "lipsync", "on"]]);
  const active = activeAt({ clip, document, tS: .5, readOnly: false, isLocked: () => false });
  assert.deepEqual([...activeLaneIds(active)], ["head", "voice"]);
});
