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
test("selection keeps key or full ribbons, adds full finger edges, and reconnects optional missing ancestors", () => {
  const missing = new Set(["upperChest", "neck", "leftShoulder", "rightShoulder", "leftToes", "rightToes"]);
  const present = (name: string) => !missing.has(name);
  const key = selectTraceBones(present, "key"), full = selectTraceBones(present, "full");
  const fingerPattern = /Thumb|Index|Middle|Ring|Little/;
  assert.deepEqual(key.ribbons, TRACE_KEY_BONES.filter(present));
  assert.deepEqual(full.ribbons, TRACE_ALL_BONES.filter(present));
  assert.equal(TRACE_ALL_BONES.length, 55);
  for (const s of [key, full]) {
    assert.ok(s.edges.some(([a,b]) => a === "head" && b === "chest"));
    assert.ok(s.edges.some(([a,b]) => a === "leftUpperArm" && b === "chest"));
    assert.ok(s.edges.every(([a,b]) => present(a) && present(b)));
    assert.ok([...s.ribbons, ...s.edges.flat()].every(n => s.bones.includes(n) && present(n)));
  }
  assert.ok(key.bones.every(n => !fingerPattern.test(n)));
  assert.ok(key.edges.every(([a,b]) => !fingerPattern.test(a) && !fingerPattern.test(b)));
  const allFull = selectTraceBones(() => true, "full");
  for (const side of ["left", "right"]) {
    const expectedChains = [
      ["Hand", "ThumbMetacarpal", "ThumbProximal", "ThumbDistal"],
      ...["Index", "Middle", "Ring", "Little"].map(f => ["Hand", f + "Proximal", f + "Intermediate", f + "Distal"]),
    ];
    for (const chain of expectedChains) {
      for (let i = 1; i < chain.length; i++) {
        const child = side + chain[i]!, parent = side + chain[i - 1]!;
        assert.ok(allFull.edges.some(([a, b]) => a === child && b === parent), `missing edge ${child}->${parent}`);
      }
    }
  }
  assert.equal(allFull.edges.length, 51);
  const noMetaOrMid = selectTraceBones(n => n !== "leftThumbMetacarpal" && n !== "leftIndexIntermediate", "full");
  assert.ok(noMetaOrMid.edges.some(([a, b]) => a === "leftThumbProximal" && b === "leftHand"));
  assert.ok(noMetaOrMid.edges.some(([a, b]) => a === "leftIndexDistal" && b === "leftIndexProximal"));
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
test("reversals suppress <7px jitter, scale with tileSize, accumulate slow swings, and mark the true apex", () => {
  const pt = (xs: number[]) => xs.map(x => ({ x, y: 0 }));
  assert.deepEqual(detectTraceReversals(Array.from({ length: 13 }, (_, i) =>
    ({ x: 100 * Math.cos(i * Math.PI / 24), y: 100 * Math.sin(i * Math.PI / 24) }))), []);
  assert.deepEqual(detectTraceReversals(pt([0, 10, 20, 30])), []);
  assert.deepEqual(detectTraceReversals(Array.from({ length: 6 }, (_, i) => ({ x: i, y: i % 2 ? 10 : -10 }))), [1, 2, 3, 4]);
  // Microjitter <7px (initial, mid-swing, and 2D lateral) is suppressed.
  assert.deepEqual(detectTraceReversals(pt([0, .5, 0, .5, 0])), []);
  assert.deepEqual(detectTraceReversals(pt([0, 6.5, 0, 6.5, 0])), []);
  assert.deepEqual(detectTraceReversals(pt([0, 3, -3, 3, -3])), []);
  assert.deepEqual(detectTraceReversals(pt([0, 15, 9, 15, 9, 20])), []);
  assert.deepEqual(detectTraceReversals([{ x: 0, y: 0 }, { x: 10, y: 0 }, { x: 10, y: 3 }, { x: 10, y: -3 }, { x: 10, y: 3 }]), []);
  // Noisy forward drift with <7px backsteps stays clean; true apex is reported on real reversals.
  assert.deepEqual(detectTraceReversals(pt([0, 5, 4, 9, 8, 13, 12, 17, 16])), []);
  assert.deepEqual(detectTraceReversals(pt([0, 10, 20, 10, 0])), [2]);
  assert.deepEqual(detectTraceReversals(pt([0, 10, 10.5, 10, -1])), [2]);
  // Slow cumulative real reversals (every substep < 7px) detect the true apex.
  assert.deepEqual(detectTraceReversals(pt([0, 2, 4, 6, 8, 10, 8, 6, 4, 2, 0])), [5]);
  assert.deepEqual(detectTraceReversals(pt([0, 3, 6, 9, 10, 10.5, 10, 7, 4, 1])), [5]);
  assert.deepEqual(detectTraceReversals(pt([0, 4, 8, 12, 9, 6, 3, 6, 9, 12])), [3, 6]);
  assert.deepEqual(detectTraceReversals(pt([0, 4, 8, 12, 9, 6, 3, 12, 3])), [3, 6, 7]);
  // Threshold minSwingPx = Math.max(7, tileSize * 0.014).
  assert.deepEqual(detectTraceReversals(pt([0, 6.9, 0, 6.9]), 256), []);
  assert.deepEqual(detectTraceReversals(pt([0, 7, 0, 7]), 256), [1, 2]);
  assert.deepEqual(detectTraceReversals(pt([0, 12, 0, 12]), 1024), []);
  assert.deepEqual(detectTraceReversals(pt([0, 15, 0, 15]), 1024), [1, 2]);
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

test('one explicit range uses both boundaries; incomplete bounds retain lookback', () => {
  assert.deepEqual(resolveTraceIntervals({ frames: 1, startSec: 1, endSec: 2, durationSec: 3 }).intervals, [{ start: 1, end: 2 }]);
  for (const bounds of [{}, { startSec: 0 }, { endSec: 3 }])
    assert.deepEqual(resolveTraceIntervals({ frames: 1, currentSec: 2, durationSec: 3, ...bounds }).intervals, [{ start: 1.75, end: 2 }]);
});
