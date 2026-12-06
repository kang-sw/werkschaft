import { test } from "node:test";
import assert from "node:assert/strict";
import { drawTraceTile, traceStepCount, traceTileLabel, traceIntervalText, TRACE_COLORS, TRACE_GHOST_ALPHA, TRACE_HALO } from "./skeletal-trace-render.ts";
import { selectTraceBones, projectTracePoint } from "./skeletal-trace.ts";
import type { TraceSamples, TraceVec } from "./skeletal-trace.ts";
import { recordingContext } from "./capture-fixture.test.ts";

const IDENTITY = [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1];
const camera = { matrixWorldInverse: { elements: IDENTITY }, projectionMatrix: { elements: IDENTITY } };
const BONES = ["hips", "spine", "chest", "neck", "head", "leftUpperArm", "leftLowerArm", "leftHand", "rightUpperArm", "rightLowerArm", "rightHand"];
const selection = selectTraceBones(name => BONES.includes(name), "key");
const BASE: Record<string, [number, number]> = { hips: [0, -.2], spine: [0, -.1], chest: [0, 0], neck: [0, .1], head: [0, .2],
  leftUpperArm: [.2, 0], leftLowerArm: [.35, 0], leftHand: [.5, 0], rightUpperArm: [-.2, 0], rightLowerArm: [-.35, 0], rightHand: [-.5, 0] };
function samples(path: (name: string, i: number) => TraceVec, steps = 12): TraceSamples {
  const times = Array.from({ length: steps + 1 }, (_, i) => i / steps);
  return { selection, interval: { start: 0, end: 1 }, times,
    points: Object.fromEntries(selection.bones.map(name => [name, times.map((_, i) => path(name, i))])) };
}
// Smooth quarter-circle arcs: every ribbon turns gradually without any reversal.
const arc = (name: string, i: number) => {
  const [x, y] = BASE[name]!, a = i * Math.PI / 24;
  return { x: x + .3 * Math.cos(a) - .3, y: y + .3 * Math.sin(a), z: 0 };
};
const draw = (s: TraceSamples, index = 1, x = 0, y = 0) => {
  const ctx = recordingContext({});
  const stat = drawTraceTile(ctx as unknown as CanvasRenderingContext2D, { image: {} as CanvasImageSource, x, y, width: 512, height: 456, index, aspect: 2, camera, samples: s });
  return { ctx, stat, strokes: ctx.ops.filter(op => op.op === "stroke"), fills: ctx.ops.filter(op => op.op === "fill") };
};

test("ghost, side colours, tapered ribbons and haloed end skeleton draw in order", () => {
  const { ctx, stat, strokes, fills } = draw(samples(arc));
  assert.deepEqual(ctx.ops[0], { op: "image", alpha: TRACE_GHOST_ALPHA, points: [[0, 0]] });
  assert.ok(TRACE_GHOST_ALPHA >= .2 && TRACE_GHOST_ALPHA <= .25);
  assert.equal(ctx.ops[1]!.op, "clip", "trace drawing is clipped after the ghost");
  for (const color of [TRACE_COLORS.left, TRACE_COLORS.right, TRACE_COLORS.center]) assert.ok(strokes.some(op => op.color === color), color);
  assert.equal(stat.reversals, 0); assert.ok(!strokes.some(op => op.color === TRACE_COLORS.jitter));
  // The left hand ribbon tapers from thin/faint to bold/opaque.
  const hand = strokes.filter(op => op.color === TRACE_COLORS.left && op.width! <= 3);
  assert.ok(Math.abs(hand[0]!.alpha - (.12 + .88 / 12)) < 1e-9 && hand[0]!.width! < 1.7);
  assert.ok(strokes.some(op => op.alpha > .999 && op.width === 3));
  const halos = strokes.filter(op => op.color === TRACE_HALO), sticks = strokes.filter(op => op.width === 2.75 && op.alpha === 1);
  assert.equal(halos.length, selection.edges.length); assert.equal(sticks.length, selection.edges.length);
  const lastRibbon = ctx.ops.indexOf(strokes.filter(op => op.color !== TRACE_HALO && !(op.width === 2.75 && op.alpha === 1)).at(-1)!);
  for (const op of [...sticks, ...fills.filter(op => op.color !== TRACE_HALO)]) {
    const at = ctx.ops.indexOf(op), halo = ctx.ops[at - 1]!;
    assert.ok(at > lastRibbon, "ribbons stay under the skeleton");
    assert.equal(halo.color, TRACE_HALO, "each item's halo sits directly under it"); assert.deepEqual(halo.points, op.points);
  }
  assert.ok(halos.every(op => op.width === 2.75 + 3 && op.alpha === 1));
  const dots = fills.filter(op => op.color !== TRACE_HALO);
  assert.equal(dots.length, selection.bones.length); assert.ok(dots.every(op => op.radius === 2));
  assert.equal(fills.filter(op => op.color === TRACE_HALO).length, dots.length);
  // The end skeleton uses the last sample: left hand dot at the arc end.
  const end = arc("leftHand", 12), leftHand = dots.find(op => op.color === TRACE_COLORS.left && Math.abs(op.points[0]![0] - (end.x + 1) * 256) < 1e-6);
  assert.ok(leftHand); assert.equal(ctx.globalAlpha, 1);
});

test("oscillating trajectories produce magenta reversal segments and markers; smooth ones do not", () => {
  const zigzag = (name: string, i: number) => name === "leftHand"
    ? { x: .5 + i * .01, y: i % 2 ? .1 : -.1, z: 0 } : arc(name, i);
  const { stat, strokes } = draw(samples(zigzag));
  const hot = strokes.filter(op => op.color === TRACE_COLORS.jitter);
  assert.equal(stat.reversals, 11);
  assert.equal(hot.filter(op => op.radius === 3.5).length, 11, "one ring marker per reversal vertex");
  assert.equal(hot.filter(op => op.radius === undefined).length, 12, "every segment touches a reversal vertex");
  assert.ok(hot.every(op => op.alpha === 1));
});

test("letterboxed current tile projects inside its offset sub-rectangle and invisible samples break ribbons", () => {
  const edge = (name: string, i: number) => ({ x: name === "leftHand" ? 1 : -1, y: i % 2 ? 1 : -1, z: 0 });
  const { ctx } = draw(samples(edge, 4), 0, 100, 50);
  const points = ctx.ops.filter(op => op.op !== "image" && op.op !== "clip").flatMap(op => op.points);
  assert.ok(points.length > 0);
  for (const [x, y] of points) assert.ok(x >= 100 && x <= 612 && y >= 150 && y <= 406, x + "," + y);
  assert.ok(points.some(([, y]) => y === 150) && points.some(([, y]) => y === 406));
  // w = -z: samples with z > 0 are behind the camera.
  const perspective = { matrixWorldInverse: { elements: IDENTITY }, projectionMatrix: { elements: [1,0,0,0, 0,1,0,0, 0,0,1,-1, 0,0,0,0] } };
  const only = selectTraceBones(name => name === "head", "key");
  const s: TraceSamples = { selection: only, interval: { start: 0, end: 1 }, times: [0, .25, .5, .75, 1],
    points: { head: [0, 1, 2, 3, 4].map(i => ({ x: i * .1, y: 0, z: i === 2 ? 1 : -1 })) } };
  const c = recordingContext({});
  drawTraceTile(c as unknown as CanvasRenderingContext2D, { image: {} as CanvasImageSource, x: 0, y: 0, width: 512, height: 456, index: 1, camera: perspective, samples: s });
  assert.equal(c.ops.filter(op => op.op === "stroke").length, 2, "segments touching the hidden sample are skipped");
});

test("side views paint far to near so the nearer of two overlapping mirrored limbs wins", () => {
  // Side cameras at x = +3 / x = -3 looking at the origin (column-major view matrices); depth = 3 -/+ x.
  const ortho = { elements: [1,0,0,0, 0,1,0,0, 0,0,-.1,0, 0,0,0,1] };
  const fromPlusX = { matrixWorldInverse: { elements: [0,0,1,0, 0,1,0,0, -1,0,0,0, 0,0,-3,1] }, projectionMatrix: ortho };
  const fromMinusX = { matrixWorldInverse: { elements: [0,0,-1,0, 0,1,0,0, 1,0,0,0, 0,0,-3,1] }, projectionMatrix: ortho };
  const mirrored = ["hips", "spine", "chest", ...["UpperArm", "LowerArm", "Hand"].flatMap(part => ["left" + part, "right" + part])];
  const sel = selectTraceBones(name => mirrored.includes(name), "key");
  const base: Record<string, [number, number, number]> = { hips: [0, -.4, 0], spine: [0, -.3, 0], chest: [0, -.2, 0],
    UpperArm: [.2, 0, .1], LowerArm: [.35, .2, .2], Hand: [.5, .4, .3] };
  const at = (name: string): [number, number, number] => {
    const part = name.replace(/^(left|right)/, ""), [x, y, z] = base[part]!;
    return [name.startsWith("right") ? -x : x, y, z];
  };
  const s: TraceSamples = { selection: sel, interval: { start: 0, end: 1 }, times: Array.from({ length: 13 }, (_, i) => i / 12),
    points: Object.fromEntries(sel.bones.map(name => [name, Array.from({ length: 13 }, (_, i) => {
      const [x, y, z] = at(name); return { x, y: y + .01 * (i - 12), z: z + .01 * (i - 12) };
    })])) };
  for (const [cam, near] of [[fromPlusX, TRACE_COLORS.left], [fromMinusX, TRACE_COLORS.right]] as const) {
    const ctx = recordingContext({});
    drawTraceTile(ctx as unknown as CanvasRenderingContext2D, { image: {} as CanvasImageSource, x: 0, y: 0, width: 512, height: 456, index: 1, camera: cam, samples: s });
    const rect = { x: 0, y: 0, width: 512, height: 456 };
    const [hx, hy, hz] = at("leftHand"), left = projectTracePoint(cam, { x: hx, y: hy, z: hz }, rect), right = projectTracePoint(cam, { x: -hx, y: hy, z: hz }, rect);
    assert.ok(Math.abs(left.x - right.x) < 1e-9 && Math.abs(left.y - right.y) < 1e-9, "mirrored hands share a pixel");
    const touching = ctx.ops.filter(op => (op.op === "stroke" || op.op === "fill") && op.color !== TRACE_HALO &&
      op.points.some(([x, y]) => Math.abs(x - left.x) < 1e-6 && Math.abs(y - left.y) < 1e-6));
    assert.equal(touching.at(-1)!.color, near, "nearer side paints last at the shared pixel");
    const ribbons = ctx.ops.filter(op => op.op === "stroke" && op.radius === undefined && (op.color === TRACE_COLORS.left || op.color === TRACE_COLORS.right) && !(op.width === 2.75 && op.alpha === 1));
    assert.equal(ribbons.at(-1)!.color, near, "nearer side's ribbon paints last");
  }
});

test("step counts clamp to integers in range and labels show intervals", () => {
  assert.deepEqual([4, 24, 7, 3, 25, 6.5, "8", undefined, null].map(traceStepCount), [4, 24, 7, 12, 12, 12, 12, 12, 12]);
  assert.equal(traceIntervalText({ start: .5, end: 1 }), "0.50s → 1.00s");
  assert.equal(traceTileLabel(0, { start: .5, end: 1 }, "Front"), "#01  0.50s → 1.00s · Front");
});
