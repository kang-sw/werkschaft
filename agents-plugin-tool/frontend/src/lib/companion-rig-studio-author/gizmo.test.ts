import assert from "node:assert/strict";
import { test } from "node:test";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { eulerXYZ, IDENTITY } from "../companion-clip-v2/math.ts";
import { bindGizmo, createGizmoDrag, cueIdentityOf, rebindCueStep } from "./gizmo.ts";
import type { GizmoResult } from "./gizmo.ts";
import { cueTransformCapability } from "./transform-capability.ts";

function doc(step: unknown[], loop: boolean | number[] = [0, 2]) {
  return validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "drag", dur: 2, loop,
    steps: [["at", 0], ["mark", "keep"], step] })).document;
}
function success(result: GizmoResult) {
  assert.ok(result.ok, result.ok ? "" : result.error);
  return result.document;
}
const move = (x: number, y = 0, z = 0) => ({ kind: "world-delta" as const, delta: [x, y, z] as const });
function near(value: number, expected: number) { assert.ok(Math.abs(value - expected) < 1e-10, String(value) + " != " + expected); }

test("nested anchors bind offset for IK/hips/world prop, with live engine basis semantics", () => {
  const target = ["add", ["uv_of", "phone#screen", 0.2, 0.3], [0, 0, 0]];
  for (const [step, kind, anchor] of [
    [["ik", "hand_r", target], "anchor", "phone#screen"],
    [["hips", target], "hips", "hips"],
    [["prop", "phone", ["world", target]], "world", undefined],
    [["prop", "phone", ["attach", "hand_r"]], "socket", "hand_r"],
  ] as const) {
    const base = doc([...step]);
    const binding = bindGizmo(base, 2);
    assert.equal(binding.mode, "offset");
    assert.equal(binding.basis.kind, kind);
    assert.equal(binding.basis.anchor, anchor);
    const transform = { rotation: eulerXYZ([0, 0, 90]) };
    const next = success(createGizmoDrag(base, 2, "target", transform).finish(move(1)));
    const opts = next.steps[2]!.at(-1) as { offset: number[] };
    near(opts.offset[0]!, kind === "world" ? 1 : 0);
    near(opts.offset[1]!, kind === "world" ? 0 : -1);
    assert.deepEqual(next.steps[2]!.slice(0, -1), base.steps[2]);
    assert.equal(next.loop, base.loop);
    assert.equal(next.steps[1], base.steps[1]);
    validateClipV2(JSON.stringify(next));
  }
  const firstNested = doc(["ik", "hand_l", ["add", ["rel", "chest", ["x", ["pos_of", "hand_r"]], 0, 0], [0, 0, 0]]]);
  assert.equal(bindGizmo(firstNested, 2).basis.anchor, "hand_r");
});

test("offset expression preserved across many previews and later drags; no per-frame growth", () => {
  const original = [["osc", 0.1, 1], 0, 0];
  const base = doc(["ik", "hand_r", ["pos_of", "hand_r"], { offset: original, w: 0.5, dur: 0.3 }]);
  const serialized = JSON.stringify(base);
  const drag = createGizmoDrag(base, 2, "target", { rotation: IDENTITY });
  for (let i = 1; i <= 100; i++) {
    const next = success(drag.preview(move(i / 100)));
    const opts = next.steps[2]![3] as { offset: unknown; w: number; dur: number };
    assert.deepEqual(opts.offset, ["add", original, [i / 100, 0, 0]]);
    assert.equal(opts.w, 0.5);
    assert.equal(opts.dur, 0.3);
  }
  assert.equal(success(drag.preview(move(0))), base);
  const once = success(drag.finish(move(1)));
  const twice = success(createGizmoDrag(once, 2, "target", { rotation: IDENTITY }).finish(move(1)));
  assert.deepEqual((twice.steps[2]![3] as { offset: unknown }).offset, ["add", original, [2, 0, 0]]);
  assert.equal(JSON.stringify(base), serialized);
  assert.deepEqual(success(drag.finish(move(0))).steps[2]![2], base.steps[2]![2]);
  const noOffset = doc(["hips", ["pos_of", "hips"], { dur: 0.1 }]);
  assert.ok(createGizmoDrag(noOffset, 2, "target", { rotation: IDENTITY }).finish(move(0.1)).ok);
});

test("look/pole anchor markers remain read-only even when nested; rel and dir are schema-valid", () => {
  const anchor = ["add", ["pos_of", "head"], [0, 0, 0]];
  for (const [step, slot] of [
    [["look", anchor], "target"],
    [["ik", "hand_l", ["pos_of", "head"], { pole: anchor }], "pole"],
  ] as const) {
    const base = doc([...step]);
    const drag = createGizmoDrag(base, 2, slot);
    assert.equal(drag.binding.mode, "readonly");
    const result = drag.finish(move(0.1));
    assert.equal(result.ok, false);
    assert.equal(result.document, base);
    assert.ok(!JSON.stringify(base).includes("pole_offset"));
  }
  for (const [step, slot, path] of [
    [["look", ["rel", "head", 1, 2, 3]], "target", [1]],
    [["ik", "hand_r", ["pos_of", "head"], { pole: ["rel", "chest", 1, 2, 3] }], "pole", [3, "pole"]],
    [["hips", ["rel", "hips", 1, 2, 3]], "target", [1]],
  ] as const) {
    const base = doc([...step]);
    const next = success(createGizmoDrag(base, 2, slot, { rotation: eulerXYZ([0, 0, 90]), scale: 2 }).finish(move(2)));
    let point: unknown = next.steps[2];
    for (const part of path) point = (point as Record<string | number, unknown>)[part];
    assert.equal((point as unknown[])[0], "rel");
    near((point as number[])[2]!, 1);
    near((point as number[])[3]!, 1);
    near((point as number[])[4]!, 3);
  }
  const direction = doc(["look", ["dir", 10, 20], { w: 0.7 }]);
  assert.equal(bindGizmo(direction, 2).mode, "dir");
  const dir = success(createGizmoDrag(direction, 2).finish({ kind: "direction", yaw: 15, pitch: 25 }));
  assert.deepEqual(dir.steps[2], ["look", ["dir", 15, 25], direction.steps[2]![2]]);
  assert.equal(createGizmoDrag(direction, 2).finish(move(1)).ok, false);
  assert.throws(() => doc(["look", [1, 2, 3]]), /Point/);
});

test("literal hips translation, invalid basis/deltas, and node-limit refusal retain base AST", () => {
  const literal = doc(["hips", [1, 2, 3]]);
  assert.deepEqual(success(createGizmoDrag(literal, 2).finish(move(1))).steps[2], ["hips", [2, 2, 3]]);
  const overflowing = doc(["hips", [1e308, 0, 0]]);
  assert.equal(createGizmoDrag(overflowing, 2).preview(move(1e308)).ok, false);
  const anchored = doc(["hips", ["pos_of", "hips"]]);
  for (const transform of [undefined, { rotation: [0, 0, 0, 0] as const }, { rotation: [NaN, 0, 0, 1] as const }]) {
    const result = createGizmoDrag(anchored, 2, "target", transform).finish(move(1));
    assert.equal(result.ok, false);
    assert.equal(result.document, anchored);
  }
  for (const delta of [move(NaN), move(Infinity)]) {
    const result = createGizmoDrag(literal, 2).finish(delta);
    assert.equal(result.ok, false);
    assert.equal(result.document, literal);
  }
  let expression: unknown = ["sig", "speech.amp"];
  for (let i = 0; i < 59; i++) expression = ["abs", expression];
  const offset = [expression, 0, 0]; // 63 nodes, valid before adding the delta vector.
  const bounded = doc(["ik", "hand_r", ["pos_of", "hand_r"], { offset }]);
  const result = createGizmoDrag(bounded, 2, "target", { rotation: IDENTITY }).finish(move(0.1));
  assert.equal(result.ok, false);
  assert.equal(result.document, bounded);
  if (!result.ok) assert.match(result.error, /64 nodes/);
  assert.equal(createGizmoDrag(doc(["look", ["rel", "head", 0, 0, 0]]), 2, "target", { rotation: IDENTITY, scale: 0 }).finish(move(1)).ok, false);
});

test("cueIdentityOf and rebindCueStep track (opcode, target) across duplicate collapse and index shifts", () => {
  const before = validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "pose", dur: 2,
    steps: [["at", 0], ["hips", [0, 0, 0]], ["hips", [1, 0, 0]], ["look", ["dir", 0, 0]],
      ["ik", "hand_r", ["rel", "hips", 0, 1, 0]], ["at", 1], ["look", ["dir", 10, 0]]] })).document;
  const hipsId = cueIdentityOf(before, 2, "target")!;
  const ikId = cueIdentityOf(before, 4, "pole")!;
  assert.deepEqual(hipsId, { atS: 0, opcode: "hips", target: "", slot: "target" });
  assert.deepEqual(ikId, { atS: 0, opcode: "ik", target: "hand_r", slot: "pole" });
  assert.equal(cueIdentityOf(before, 0), null);

  const after = validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "pose", dur: 2,
    steps: [["at", 0], ["hips", [1, 0, 0]], ["look", ["dir", 0, 0]],
      ["ik", "hand_r", ["rel", "hips", 0, 1, 0]], ["at", 1], ["look", ["dir", 10, 0]]] })).document;
  assert.equal(rebindCueStep(after, hipsId, 2), 1, "rebinds past look now occupying old index 2");
  assert.equal(rebindCueStep(after, ikId, 4), 3);
  assert.equal(rebindCueStep(after, cueIdentityOf(before, 6)!, 6), 5);
});

test("unknown and ignored cue steps bind read-only without reading missing operands", () => {
  for (const step of [
    ["future_move"], ["future_move", { arbitrary: true }],
    ["ik", "tail", null, { dur: "future" }],
    ["prop", "phone", ["future_placement"], { offset: "future" }],
  ]) {
    const base = doc(step);
    const before = JSON.stringify(base);
    const binding = bindGizmo(base, 2);
    assert.equal(binding.mode, "readonly");
    assert.ok(Object.isFrozen(binding));
    assert.equal(cueTransformCapability(base, 2, "target", false).translate, false);
    const result = createGizmoDrag(base, 2).finish(move(0.1));
    assert.equal(result.ok, false);
    assert.equal(result.document, base);
    assert.equal(JSON.stringify(base), before);
  }
});
