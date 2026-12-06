import { test } from "node:test";
import assert from "node:assert/strict";
import { captureSequence } from "./sequence-capture.ts";
import type { SequenceRequest } from "./sequence-capture.ts";
import { captureFixture, traceHumanoid } from "./capture-fixture.test.ts";
import { TRACE_COLORS, TRACE_GHOST_ALPHA } from "./skeletal-trace-render.ts";

const labels = ["Current", "Front", "Side", "Top", "No Props"] as const;
const BONES = ["hips", "spine", "chest", "neck", "head", "leftUpperArm", "leftLowerArm", "leftHand", "rightUpperArm", "rightLowerArm", "rightHand"];
/** Workspace stand-in: begin() pauses, restore() resets; evaluate() moves the humanoid. */
function traced(durationSec = 3) {
  const f = captureFixture(), evaluated: number[] = [];
  const state = { playing: true, playTime: 7, begun: 0 }, before = { ...state, begun: 1 };
  let time = 0;
  f.input.humanoid = traceHumanoid(BONES, name => {
    const side = name.startsWith("left") ? 1 : name.startsWith("right") ? -1 : 0;
    return [side * .3 + .1 * Math.sin(time), (BONES.indexOf(name) - 5) * .05, 0];
  });
  const evaluator = { durationSec,
    begin() { state.begun++; state.playing = false; return () => Object.assign(state, { playing: true, playTime: 7 }); },
    evaluate(t: number) { time = t; evaluated.push(t); state.playTime = t; f.input.helpers[0]!.visible = true; } };
  return { f, evaluated, state, before, evaluator };
}
const steps = (start: number, end: number, n: number) => Array.from({ length: n + 1 }, (_, i) => i === n ? end : start + (end - start) * i / n);

for (const fail of [false, true]) test("frames trace: one transaction, tiles x angles renders, evaluation order, restore: failure=" + fail, async () => {
  const { f, evaluated, state, before, evaluator } = traced();
  if (fail) f.fail(3);
  const request: SequenceRequest = { frames: 3, overlay: "skeletal_trace", traceSteps: 4 };
  const promise = captureSequence(f.input, { labels, hideProps: true, document: f.doc, evaluator, ...request });
  if (fail) await assert.rejects(promise, /render failed/);
  else {
    const result = await promise;
    assert.equal(f.renders, 6, "3 tiles x front_side angles; sub-steps never render");
    assert.deepEqual(evaluated, [1, ...steps(0, 1, 4), ...steps(1, 2, 4), ...steps(2, 3, 4)]);
    assert.deepEqual(result.frameTimesS, [1, 2, 3]); assert.equal(result.overlay, "skeletal_trace");
    assert.equal(result.mode, "sequence"); assert.equal(result.view, "front_side"); assert.equal(result.note, undefined);
    assert.ok(f.labels[0]!.includes("skeletal_trace · 4 steps"));
    assert.ok(f.labels.includes("#01  0.00s → 1.00s · Front") && f.labels.includes("#03  2.00s → 3.00s · Side"));
    assert.equal(f.ops.filter(op => op.op === "image" && op.alpha === TRACE_GHOST_ALPHA).length, 6);
    for (const color of [TRACE_COLORS.left, TRACE_COLORS.right, TRACE_COLORS.center]) assert.ok(f.ops.some(op => op.color === color));
  }
  f.restored(); assert.equal(f.disposed, 1); assert.deepEqual(state, before);
});

const restoredBeforeEncode = (f: ReturnType<typeof captureFixture>, check: () => void) => ({ createElement(tag: string) {
  const canvas = f.doc.createElement(tag as "canvas"), toBlob = canvas.toBlob.bind(canvas);
  canvas.toBlob = (cb, mime) => { check(); toBlob(cb, mime); };
  return canvas;
} }) as Pick<Document, "createElement">;
for (const [playheadS, start, end] of [[1, .75, 1], [0, 0, .25]] as const) test("single-frame quad trace evaluates inside begin()/restore at " + playheadS, async () => {
  const { f, evaluated, state, before, evaluator } = traced(2);
  let firstRenderEval: number | undefined, encoded = false;
  const render = f.input.renderer.render.bind(f.input.renderer);
  f.input.renderer.render = (scene, camera) => { firstRenderEval ??= evaluated.at(-1); render(scene, camera); };
  const document = restoredBeforeEncode(f, () => { assert.deepEqual(state, before, "workspace restored before PNG encoding"); encoded = true; });
  const result = await captureSequence(f.input, { labels, hideProps: true, document, evaluator, playheadS, overlay: "skeletal_trace" });
  assert.equal(state.begun, 1); assert.equal(encoded, true); assert.equal(f.renders, 4);
  assert.deepEqual(evaluated, steps(start, end, 12)); assert.equal(firstRenderEval, end);
  assert.equal(result.mode, "single"); assert.equal(result.view, "quad"); assert.equal(result.height, 1024);
  assert.deepEqual(result.frameTimesS, [end]); assert.equal(result.overlay, "skeletal_trace");
  assert.match(result.captions![0]!.text, new RegExp(start.toFixed(2) + "s → " + end.toFixed(2) + "s · skeletal_trace · 12 steps"));
  assert.equal(f.ops.filter(op => op.op === "image" && op.alpha === TRACE_GHOST_ALPHA).length, 4);
  f.restored();
});

test("single-frame explicit view trace uses the sequence layout inside the transaction", async () => {
  const { f, evaluated, state, before, evaluator } = traced(2);
  const result = await captureSequence(f.input, { labels, hideProps: true, document: f.doc, evaluator, playheadS: 1, view: "front", overlay: "skeletal_trace", traceSteps: 4, traceBones: "full" });
  assert.equal(f.renders, 1); assert.equal(result.height, 528); assert.equal(result.overlay, "skeletal_trace");
  assert.deepEqual(evaluated, [1, ...steps(.75, 1, 4)]); assert.deepEqual(state, before);
  assert.ok(f.labels.includes("#01  0.75s → 1.00s · Front")); f.restored();
});

test("trace degrades to ordinary capture with the exact skip note", async () => {
  const none = captureFixture();
  const quad = await captureSequence(none.input, { labels, hideProps: true, document: none.doc, overlay: "skeletal_trace" });
  assert.equal(quad.note, "skeletal_trace skipped: no evaluable clip selected"); assert.equal(quad.overlay, undefined);
  const other = captureFixture();
  const multi = await captureSequence(other.input, { labels, hideProps: true, document: other.doc, frames: 3, overlay: "skeletal_trace" });
  assert.equal(multi.note, "no evaluable clip selected; captured the current pose; skeletal_trace skipped: no evaluable clip selected");
  assert.equal(multi.mode, "single"); assert.equal(multi.overlay, undefined);
  const { f, evaluated, evaluator } = traced(2);
  f.input.humanoid = undefined;
  const plain = await captureSequence(f.input, { labels, hideProps: true, document: f.doc, evaluator, frames: 2, overlay: "skeletal_trace" });
  assert.equal(plain.note, "skeletal_trace skipped: humanoid unavailable"); assert.equal(plain.overlay, undefined);
  assert.equal(plain.mode, "sequence"); assert.deepEqual(evaluated, [0, 2]); assert.equal(f.renders, 4);
  assert.ok(!f.ops.some(op => op.alpha === TRACE_GHOST_ALPHA)); f.restored();
});
