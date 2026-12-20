import { test } from 'node:test';
import assert from 'node:assert/strict';
import { captureFocus, captureSubjects, captureQuad } from './quad-capture.ts';
import type { CaptureObject, CaptureThree, QuadCaptureInputs, CaptureRenderer } from './quad-capture.ts';

import { captureFixture as fixture, captureObject as object } from "./capture-fixture.test.ts";

import { captureSequence, resolveSequenceTimes, computeSequenceLayout } from "./sequence-capture.ts";
import type { SequenceView } from "./sequence-capture.ts";
const options = { hideProps: true, labels: ['Current', 'Front', 'Side', 'Top', 'No Props'] as const };
test("uniform and explicit timestamps clamp, preserve order and avoid looping endpoints", () => {
  assert.deepEqual(resolveSequenceTimes({ frames: 3, durationSec: 2 }).frameTimesS, [0, 1, 2]);
  const explicit = resolveSequenceTimes({ timesSec: [3, -1, 1], durationSec: 2 });
  assert.deepEqual(explicit.frameTimesS, [2, 0, 1]); assert.ok(explicit.note);
  assert.deepEqual(resolveSequenceTimes({ frames: 3, durationSec: 2, loop: true }).frameTimesS, [0, 1, 1.999]);
  assert.deepEqual(resolveSequenceTimes({ frames: 3, durationSec: 10, loop: true, loopEndSec: 4 }).frameTimesS, [0, 2, 3.999]);
  assert.deepEqual(resolveSequenceTimes({ frames: 2, startSec: 6, durationSec: 10, loop: true, loopEndSec: 4 }).frameTimesS, [3.999, 3.999]);
  assert.deepEqual(resolveSequenceTimes({ timesSec: [4, 6, 1], durationSec: 10, loop: true, loopEndSec: 4 }).frameTimesS, [3.999, 3.999, 1]);
  assert.deepEqual(resolveSequenceTimes({ frames: 2, durationSec: 1.23456, loop: true }).frameTimesS, [0, 1.234]);
  assert.equal(resolveSequenceTimes({ frames: 2, durationSec: 2, loop: false }).note, undefined);
});
test("all layouts stay within image bounds and single frames retain specified sizes", () => {
  for (const view of ["quad", "front_side", "current", "front", "side", "top"] as SequenceView[]) {
    for (let n = 1; n <= (view === "quad" ? 4 : view === "front_side" ? 6 : 12); n++) {
      const layout = computeSequenceLayout(view, n);
      assert.ok(layout.width <= 2048 && layout.height <= 2048);
      if (n === 1) { assert.equal(layout.width, 1024); assert.equal(layout.height, view === "quad" ? 1024 : 528); }
    }
  }
});
for (const fail of [false, true]) test("locked framing, target reuse and workspace restoration: failure=" + fail, async () => {
  const f = fixture(); if (fail) f.fail(3);
  const draft = { dirty: true }, state = { playing: true, playTime: 7, draft, selectedBone: "hips", gizmo: true };
  const before = { ...state }; const evaluated: number[] = [];
  const evaluator = { durationSec: 2,
    begin() { state.playing = false; return () => Object.assign(state, before); },
    evaluate(t: number) { evaluated.push(t); state.playTime = t; state.selectedBone = ""; state.gizmo = false; },
  };
  const promise = captureSequence(f.input, { ...options, frames: 3, document: f.doc, evaluator });
  if (fail) await assert.rejects(promise, /render failed/);
  else { const result = await promise; assert.equal(result.mode, "sequence"); assert.equal(result.frameCount, 3); assert.deepEqual(evaluated, [0, 1, 2]); assert.equal(f.renders, 6); }
  assert.equal(f.raycasts, 1); assert.equal(f.allocated, 1); assert.equal(f.disposed, 1); f.restored(); assert.deepEqual(state, before); assert.equal(state.draft, draft);
});
for (const view of ["front_side", "front", "quad"] as SequenceView[]) test("no evaluator fallback: " + view, async () => {
  const f = fixture(); const result = await captureSequence(f.input, { ...options, frames: 3, view, document: f.doc });
  assert.equal(result.mode, "single"); assert.equal(result.frameCount, 1); assert.equal(result.view, view);
  assert.equal(result.note, "no evaluable clip selected; captured the current pose");
  assert.equal(result.height, view === "quad" ? 1024 : 528);
});

import { createCaptureEvaluator } from "./capture-evaluator.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";
test("adapter evaluates committed v2, VRMA and v1 and restores through workspace hook", () => {
  for (const kind of ["clip-v2", "vrma", "clip"]) {
    const committed = { duration: 5, loop: [1000, 4000] }, draft = { dirty: true };
    const calls: unknown[][] = []; let restored = false;
    const item = { kind, vrmaLoaded: true, v2Asset: committed, clip: { duration_s: 3, keyframes: ["key"] }, loop: true } as unknown as StudioItem;
    const bridge = { state: { playing: true, playTime: 2, v2Total: 8, selectedKfIdx: 0, vrmaPreviewLoop: true },
      getSelectedItem: () => item, setPlaying(on: boolean) { bridge.state.playing = on; },
      stage: { applyClipV2: (...args: unknown[]) => calls.push(args), seekVrma: (...args: unknown[]) => calls.push(args),
        getVrmaDuration: () => 1.23456, applyClipSample: (...args: unknown[]) => calls.push(args),
        getSelectedAuthorBone: () => "hips", selectAuthorBone: (name: string) => calls.push([name]) },
    } as unknown as StudioBridge;
    const evaluator = createCaptureEvaluator(bridge, () => { restored = true; assert.equal(draft.dirty, true); }, (_clip, time) => ({ time }))!;
    const restore = evaluator.begin(); assert.equal(bridge.state.playing, false);
    evaluator.evaluate(.5); restore(); assert.equal(restored, true); assert.equal(bridge.state.playing, true);
    assert.equal(bridge.state.playTime, 2); assert.deepEqual(calls.at(-1), ["hips"]);
    if (kind === "clip-v2") { assert.equal(calls[0]![0], committed); assert.equal(evaluator.loopEndSec, 4); }
    if (kind === "vrma") { assert.equal(evaluator.durationSec, 1.23456); assert.deepEqual(calls[0], [.5]); }
    if (kind === "clip") assert.deepEqual(calls[0], [{ time: .5 }, "key", false]);
  }
});
test("single-frame explicit view captures current pose without seeking", async () => {
  const f = fixture();
  const result = await captureSequence(f.input, { ...options, view: "front", document: f.doc, playheadS: 1.25,
    evaluator: { durationSec: 2, begin() { throw new Error("must not pause"); }, evaluate() { throw new Error("must not seek"); } } });
  assert.equal(result.width, 1024); assert.equal(result.height, 528); assert.deepEqual(result.frameTimesS, [1.25]);
});
test("props remain visible when hide_props is false and restore after sequence", async () => {
  const f = fixture(); let renders = 0;
  f.input.renderer.render = () => { renders++; assert.equal(f.prop.visible, true); assert.equal(f.input.helpers[0]!.visible, false); };
  await captureSequence(f.input, { ...options, hideProps: false, frames: 2, view: "front", document: f.doc,
    evaluator: { durationSec: 2, begin: () => () => {}, evaluate() {} } });
  assert.equal(renders, 2); f.restored();
});
for (const shown of [true, false]) test("sequence enrolls coffee first created during evaluation: shown=" + shown, async () => {
  const f = fixture();
  const coffee = object({ isMesh: true, visible: shown }), badge = object({ isMesh: true }), replayCup = object({});
  const inventory = [...f.input.props, badge];
  f.input.props = inventory; f.input.getProps = () => inventory;
  let created = false;
  const evaluator = { durationSec: 2, begin: () => () => {},
    evaluate() { if (!created) { created = true; inventory.push(coffee); } coffee.visible = shown; } };
  const seen: boolean[][] = [], render = f.input.renderer.render.bind(f.input.renderer);
  f.input.renderer.render = (scene, camera) => { seen.push([coffee.visible, badge.visible, replayCup.visible]); render(scene, camera); };
  await captureSequence(f.input, { ...options, frames: 2, view: "front", document: f.doc, evaluator });
  assert.equal(created, true);
  assert.ok(seen.length && seen.every(([coffeeVisible, badgeVisible, replayVisible]) => !coffeeVisible && !badgeVisible && replayVisible), "coffee+badge hidden, replay stand-in untouched");
  assert.equal(coffee.visible, shown, "coffee restored to its discovered visibility");
  assert.equal(badge.visible, true); f.restored();
});
test("sequence restores late-created coffee after a render failure", async () => {
  const f = fixture(); f.fail(2);
  const coffee = object({ isMesh: true }), badge = object({ isMesh: true });
  const inventory = [...f.input.props, badge];
  f.input.props = inventory; f.input.getProps = () => inventory;
  let created = false;
  const evaluator = { durationSec: 2, begin: () => () => {},
    evaluate() { if (!created) { created = true; inventory.push(coffee); } coffee.visible = true; } };
  const seen: boolean[] = [], render = f.input.renderer.render.bind(f.input.renderer);
  f.input.renderer.render = (scene, camera) => { seen.push(coffee.visible); render(scene, camera); };
  await assert.rejects(captureSequence(f.input, { ...options, frames: 2, view: "front", document: f.doc, evaluator }), /render failed/);
  assert.ok(seen.length && seen.every(visible => !visible));
  assert.equal(coffee.visible, true); assert.equal(badge.visible, true); f.restored();
});
for (const preexisting of [true, false]) test("sequence coffee enrollment: preexisting=" + preexisting, async () => {
  const f = fixture(); const coffee = object({ isMesh: true });
  const inventory = [...f.input.props, ...(preexisting ? [coffee] : [])];
  f.input.props = inventory; f.input.getProps = () => inventory;
  let created = false;
  const evaluator = { durationSec: 2, begin: () => () => {},
    evaluate() { if (!preexisting && !created) { created = true; inventory.push(coffee); } if (!preexisting) coffee.visible = true; } };
  const seen: boolean[] = [], render = f.input.renderer.render.bind(f.input.renderer);
  f.input.renderer.render = (scene, camera) => { seen.push(coffee.visible); render(scene, camera); };
  await captureSequence(f.input, { ...options, frames: 2, view: "front", document: f.doc, evaluator });
  assert.ok(seen.length && seen.every(visible => !visible));
  assert.equal(coffee.visible, true); f.restored();
});
test("late-created coffee remains visible when hide_props is false", async () => {
  const f = fixture(); const coffee = object({ isMesh: true });
  const inventory = [...f.input.props];
  f.input.props = inventory; f.input.getProps = () => inventory;
  let created = false, renders = 0;
  const evaluator = { durationSec: 2, begin: () => () => {},
    evaluate() { if (!created) { created = true; inventory.push(coffee); } coffee.visible = true; } };
  f.input.renderer.render = () => { renders++; assert.equal(coffee.visible, true); assert.equal(f.input.helpers[0]!.visible, false); };
  await captureSequence(f.input, { ...options, hideProps: false, frames: 2, view: "front", document: f.doc, evaluator });
  assert.equal(renders, 2); assert.equal(coffee.visible, true); f.restored();
});

test("adapter refuses absent, unsupported and unloaded clips", () => {
  for (const item of [null, { kind: "builtin" }, { kind: "vrma", vrmaLoaded: false }]) {
    const bridge = { getSelectedItem: () => item, stage: { seekVrma() {}, getVrmaDuration: () => 0 } } as unknown as StudioBridge;
    assert.equal(createCaptureEvaluator(bridge, () => {}), undefined);
  }
});

test("partial v2 loop milliseconds clamp capture times before the loop endpoint", async () => {
  const f = fixture(), sampled: number[] = [];
  const bridge = { state: { playing: false, playTime: 0, v2Total: 0 },
    getSelectedItem: () => ({ kind: "clip-v2", v2Asset: { duration: 10, loop: [1000, 4000] } }),
    setPlaying() {}, stage: { applyClipV2(_asset: unknown, time: number) { sampled.push(time); } },
  } as unknown as StudioBridge;
  const result = await captureSequence(f.input, { ...options, timesSec: [1, 4, 9], document: f.doc,
    evaluator: createCaptureEvaluator(bridge, () => {})! });
  assert.deepEqual(result.frameTimesS, [1, 3.999, 3.999]);
  assert.deepEqual(sampled, result.frameTimesS);
  assert.match(result.note!, /loop/i);
});

import { resolveBackdrop } from "./backdrop.ts";
test("sequence composites chosen background after transparent sRGB rendering", async () => {
  const f = fixture(), background = resolveBackdrop("mid-gray");
  const result = await captureSequence(f.input, { ...options, frames: 2, document: f.doc, background,
    evaluator: { durationSec: 2, begin: () => () => {}, evaluate() {} } });
  assert.equal(result.mode, "sequence"); assert.deepEqual(f.gradients[0], background.stops);
  f.restored();
});

test('range-only front_side cap preserves existing layouts and other view caps', () => {
  for (let n = 1; n <= 6; n++) assert.deepEqual(computeSequenceLayout('front_side', n, 9), computeSequenceLayout('front_side', n));
  for (const n of [7, 8, 9]) {
    assert.throws(() => computeSequenceLayout('front_side', n));
    assert.deepEqual(computeSequenceLayout('front_side', n, 9), { width: 3072, height: 1488, cols: 3, rows: 3, blockWidth: 1024, blockHeight: 480, tileWidth: 512 });
  }
  assert.throws(() => computeSequenceLayout('front_side', 10, 99));
  assert.throws(() => computeSequenceLayout('quad', 5, 9));
  assert.throws(() => computeSequenceLayout('current', 13, 9));
  assert.deepEqual(computeSequenceLayout('current', 12, 9), computeSequenceLayout('current', 12));
});

test("async replay is awaited before framing for every tile incl duplicates, target unbound while sampling", async () => {
  const f = fixture();
  const seen: Array<{ t: number; raycasts: number; renders: number; target: unknown }> = [];
  const replay = { durationSec: 1, async sample(t: number) {
    seen.push({ t, raycasts: f.raycasts, renders: f.renders, target: f.input.renderer.getRenderTarget() });
    await Promise.resolve();
  } };
  const result = await captureSequence(f.input, { ...options, timesSec: [0, 0.5, 0.5, 1], view: "front", document: f.doc, replay });
  assert.deepEqual(seen.map(s => s.t), [0, 0.5, 0.5, 1], "every tile including duplicates is sampled");
  assert.ok(seen.every(s => s.target === null), "capture render target is unbound before each replay yield");
  assert.equal(seen[0]!.raycasts, 0, "first sample is awaited before framing raycast");
  assert.equal(seen[0]!.renders, 0, "first sample resolves before any tile renders");
  assert.ok(seen.slice(1).every(s => s.renders > 0), "subsequent tiles sample after the prior tile rendered");
  assert.equal(result.frameCount, 4);
  assert.deepEqual(result.frameTimesS, [0, 0.5, 0.5, 1]);
  f.restored();
});

test("single-tile replay still samples before framing", async () => {
  const f = fixture(), seen: number[] = [], raycastsAtSample: number[] = [];
  const result = await captureSequence(f.input, { ...options, timesSec: [0.25], view: "front", document: f.doc,
    replay: { durationSec: 1, async sample(t: number) { seen.push(t); raycastsAtSample.push(f.raycasts); } } });
  assert.deepEqual(seen, [0.25]);
  assert.deepEqual(raycastsAtSample, [0], "the only tile samples before the framing raycast");
  assert.equal(result.frameCount, 1);
  f.restored();
});

for (const mode of ["sample", "render"] as const) test("replay failure restores renderer, render target and props: " + mode, async () => {
  const f = fixture();
  if (mode === "render") f.fail(2);
  let calls = 0;
  const replay = { durationSec: 1, async sample() { calls++; if (mode === "sample" && calls === 2) throw new Error("replay failed"); } };
  await assert.rejects(
    captureSequence(f.input, { ...options, timesSec: [0, 0.5, 1], view: "front", document: f.doc, replay }),
    mode === "sample" ? /replay failed/ : /render failed/);
  assert.ok(calls >= 2, "failure happens on a subsequent tile, after the first rendered");
  assert.equal(f.disposed, 1, "capture target disposed on failure");
  f.restored();
});
