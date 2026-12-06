import { test } from "node:test";
import assert from "node:assert/strict";
import { resolveTraceIntervals, selectTraceBones, TRACE_KEY_BONES, TRACE_ALL_BONES, traceBoneSide,
  traceViewportRect, projectTracePoint, detectTraceReversals, sampleTrace } from "./skeletal-trace.ts";
import { CaptureVector } from "./capture-fixture.test.ts";
import type { CaptureThree, CaptureHumanoid } from "./quad-capture.ts";

test("frame partitions use N+1 boundaries, range, clamp and pre-wrap notes", () => {
  const plan = resolveTraceIntervals({ frames: 3, durationSec: 3 });
  assert.deepEqual(plan.intervals, [{ start: 0, end: 1 }, { start: 1, end: 2 }, { start: 2, end: 3 }]);
  assert.deepEqual(plan.frameTimesS, [1, 2, 3]);
  assert.deepEqual(resolveTraceIntervals({ frames: 2, durationSec: 5, startSec: 1, endSec: 3 }).intervals,
    [{ start: 1, end: 2 }, { start: 2, end: 3 }]);
  for (const timing of [{ durationSec: 2 }, { durationSec: 10, loopEndSec: 4 }]) {
    const p = resolveTraceIntervals({ ...timing, frames: 3, loop: true });
    assert.equal(p.intervals.at(-1)!.end, (timing.loopEndSec ?? timing.durationSec) - .001);
    assert.match(p.note!, /loop-end/);
    assert.deepEqual(p.frameTimesS, p.intervals.map(i => Math.round(i.end * 1000) / 1000));
  }
  const clamped = resolveTraceIntervals({ frames: 2, durationSec: 2, startSec: -1, endSec: 4 });
  assert.match(clamped.note!, /clamped/);
  assert.deepEqual(clamped.intervals, [{ start: 0, end: 1 }, { start: 1, end: 2 }]);
});
test("explicit times preserve order and replace duplicate or backward predecessors", () => {
  assert.deepEqual(resolveTraceIntervals({ timesSec: [.2, 1, 2], durationSec: 3 }).intervals,
    [{ start: 0, end: .2 }, { start: .2, end: 1 }, { start: 1, end: 2 }]);
  const p = resolveTraceIntervals({ timesSec: [.8, .4, .4, .9], durationSec: 1 });
  assert.deepEqual(p.intervals, [{ start: .65, end: .8 }, { start: .25, end: .4 },
    { start: .25, end: .4 }, { start: .4, end: .9 }]);
  assert.deepEqual(p.frameTimesS, [.8, .4, .4, .9]);
  assert.ok(p.intervals.every(i => i.start <= i.end));
  assert.deepEqual(resolveTraceIntervals({ timesSec: [2, 1, 1], durationSec: 3 }).intervals,
    [{ start: 1.75, end: 2 }, { start: .75, end: 1 }, { start: .75, end: 1 }]);
  assert.match(resolveTraceIntervals({ timesSec: [4, -1], durationSec: 2, loop: true }).note!, /clamped.*loop/);
});
test("single capture end pose follows the resolved interval including forward time-zero preview", () => {
  for (const [currentSec, start, end] of [[1, .75, 1], [.1, 0, .1], [0, 0, .25]]) {
    const p = resolveTraceIntervals({ durationSec: 2, currentSec });
    assert.deepEqual(p.intervals, [{ start, end }]); assert.deepEqual(p.frameTimesS, [end]);
  }
  assert.deepEqual(resolveTraceIntervals({ durationSec: .1 }).intervals, [{ start: 0, end: .1 }]);
  assert.deepEqual(resolveTraceIntervals({ durationSec: 0 }).intervals, [{ start: 0, end: 0 }]);
  assert.equal(resolveTraceIntervals({ durationSec: 2, loopEndSec: .1, loop: true }).intervals[0]!.end, .099);
  const loop = resolveTraceIntervals({ durationSec: 2, currentSec: 2, loop: true });
  assert.equal(loop.intervals[0]!.end, 1.999); assert.match(loop.note!, /loop-end/);
});
test("selection keeps key or full ribbons and reconnects optional missing body ancestors", () => {
  const missing = new Set(["upperChest", "neck", "leftShoulder", "rightShoulder", "leftToes", "rightToes"]);
  const present = (name: string) => !missing.has(name);
  const key = selectTraceBones(present, "key"), full = selectTraceBones(present, "full");
  assert.deepEqual(key.ribbons, TRACE_KEY_BONES.filter(present));
  assert.deepEqual(full.ribbons, TRACE_ALL_BONES.filter(present));
  assert.equal(TRACE_ALL_BONES.length, 55);
  for (const s of [key, full]) {
    assert.ok(s.edges.some(([a,b]) => a === "head" && b === "chest"));
    assert.ok(s.edges.some(([a,b]) => a === "leftUpperArm" && b === "chest"));
    assert.ok(s.edges.every(([a,b]) => present(a) && present(b) && !/Thumb|Index|Middle|Ring|Little/.test(a)));
    assert.ok([...s.ribbons, ...s.edges.flat()].every(n => s.bones.includes(n) && present(n)));
  }
  const sparse = selectTraceBones(n => ["hips", "spine", "leftHand"].includes(n), "key");
  assert.deepEqual(sparse.edges, [["spine", "hips"], ["leftHand", "spine"]]);
  assert.deepEqual(selectTraceBones(() => false, "full"), { bones: [], ribbons: [], edges: [] });
});
test("bone sides separate left, right and center", () => {
  assert.equal(traceBoneSide("leftHand"), "left"); assert.equal(traceBoneSide("rightEye"), "right");
  assert.equal(traceBoneSide("hips"), "center");
});
const identity = [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1];
test("column-major ortho and translated perspective agree with top-left letterboxed pixels", () => {
  const rect = traceViewportRect(0, 512, 456, 2);
  assert.deepEqual(rect, { x: 0, y: 100, width: 512, height: 256 });
  assert.deepEqual(traceViewportRect(1, 512, 456, 2), { x: 0, y: 0, width: 512, height: 456 });
  assert.deepEqual(traceViewportRect(0, 512, 456, undefined), { x: 0, y: 0, width: 512, height: 456 });
  const ortho = { matrixWorldInverse: { elements: identity },
    projectionMatrix: { elements: [.5,0,0,0, 0,1,0,0, 0,0,-.2,0, 0,0,0,1] } };
  assert.deepEqual(projectTracePoint(ortho, { x: 2, y: 1, z: 0 }, rect), { x: 512, y: 100, visible: true, depth: 0 });
  assert.deepEqual(projectTracePoint(ortho, { x: -2, y: -1, z: 0 }, rect), { x: 0, y: 356, visible: true, depth: 0 });
  // Ortho depth: the camera looks down -Z, so a more negative z is farther.
  assert.ok(projectTracePoint(ortho, { x: 0, y: 0, z: .5 }, rect).depth < projectTracePoint(ortho, { x: 0, y: 0, z: -.5 }, rect).depth);
  const perspective = { matrixWorldInverse: { elements: [...identity.slice(0,12), 0,0,-5,1] },
    projectionMatrix: { elements: [.5,0,0,0, 0,1,0,0, 0,0,-11/9,-1, 0,0,-20/9,0] } };
  assert.deepEqual(projectTracePoint(perspective, { x: 0, y: 0, z: 0 }, rect), { x: 256, y: 228, visible: true, depth: 5 });
  assert.deepEqual(projectTracePoint(perspective, { x: 5, y: 2.5, z: 0 }, rect), { x: 384, y: 164, visible: true, depth: 5 });
  assert.equal(projectTracePoint(perspective, { x: 0, y: 0, z: 1 }, rect).depth, 4, "near");
  assert.equal(projectTracePoint(perspective, { x: 0, y: 0, z: -2 }, rect).depth, 7, "far");
  assert.equal(projectTracePoint(perspective, { x: 0, y: 0, z: 6 }, rect).visible, false);
  assert.equal(projectTracePoint({}, { x: 0, y: 0, z: 0 }, rect).visible, false);
});
test("reversals distinguish smooth arcs, straight motion, zigzag and sub-floor wobble", () => {
  assert.deepEqual(detectTraceReversals(Array.from({ length: 13 }, (_, i) =>
    ({ x: 100 * Math.cos(i * Math.PI / 24), y: 100 * Math.sin(i * Math.PI / 24) }))), []);
  assert.deepEqual(detectTraceReversals([0,10,20,30].map(x => ({ x, y: 0 }))), []);
  assert.deepEqual(detectTraceReversals(Array.from({ length: 6 }, (_, i) => ({ x: i, y: i % 2 ? 10 : -10 }))), [1,2,3,4]);
  assert.deepEqual(detectTraceReversals([0,.5,0,.5,0].map(x => ({ x, y: 0 }))), []);
  assert.deepEqual(detectTraceReversals([0,10,20,10,0].map(x => ({ x, y: 0 }))), [2]);
  assert.deepEqual(detectTraceReversals([0,10,10.5,10,-1].map(x => ({ x, y: 0 }))), [3]);
});
test("pose-only sampler evaluates every substep and copies world positions through the exact end", () => {
  let time = 0;
  const evaluated: number[] = [];
  const humanoid: CaptureHumanoid = { getNormalizedBoneNode(name) {
    return { getWorldPosition(out) { return out.set(time, name === "hips" ? 1 : 2, -time); } };
  } };
  const selection = { bones: ["hips", "head"], ribbons: ["head"], edges: [["head", "hips"] as [string,string]] };
  for (const interval of [{ start: 1, end: 2 }, { start: 2, end: 2 }]) {
    evaluated.length = 0;
    const samples = sampleTrace({ THREE: { Vector3: CaptureVector } as CaptureThree, humanoid,
      evaluate(t) { time = t; evaluated.push(t); }, interval, steps: 4, selection });
    assert.deepEqual(evaluated, interval.start === 1 ? [1,1.25,1.5,1.75,2] : [2,2,2,2,2]);
    assert.deepEqual(samples.times, evaluated); assert.equal(time, interval.end);
    for (const [name, y] of [["hips", 1], ["head", 2]] as const)
      assert.deepEqual(samples.points[name], evaluated.map(x => ({ x, y, z: -x })));
  }
});
