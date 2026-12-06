import { test } from "node:test";
import assert from "node:assert/strict";
import { drawTraceTile, traceStepCount, traceTileLabel, traceIntervalText, TRACE_COLORS, TRACE_GHOST_ALPHA, TRACE_HALO } from "./skeletal-trace-render.ts";
import { selectTraceBones, projectTracePoint, TRACE_ALL_BONES } from "./skeletal-trace.ts";
import type { TraceSamples, TraceSelection, TraceVec } from "./skeletal-trace.ts";
import { recordingContext } from "./capture-fixture.test.ts";

const IDENTITY = [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1];
const camera = { matrixWorldInverse: { elements: IDENTITY }, projectionMatrix: { elements: IDENTITY } };
const BONES = ["hips", "spine", "chest", "neck", "head", "leftUpperArm", "leftLowerArm", "leftHand", "rightUpperArm", "rightLowerArm", "rightHand"];
const selection = selectTraceBones(name => BONES.includes(name), "key");
const BASE: Record<string, [number, number]> = { hips: [0, -.2], spine: [0, -.1], chest: [0, 0], neck: [0, .1], head: [0, .2],
  leftUpperArm: [.2, 0], leftLowerArm: [.35, 0], leftHand: [.5, 0], rightUpperArm: [-.2, 0], rightLowerArm: [-.35, 0], rightHand: [-.5, 0] };
function samples(path: (name: string, i: number) => TraceVec, steps = 12, sel: TraceSelection = selection): TraceSamples {
  const times = Array.from({ length: steps + 1 }, (_, i) => i / steps);
  return { selection: sel, interval: { start: 0, end: 1 }, times,
    points: Object.fromEntries(sel.bones.map(name => [name, times.map((_, i) => path(name, i))])) };
}
const arc = (name: string, i: number) => {
  const [x, y] = BASE[name]!, a = i * Math.PI / 24;
  return { x: x + .5 * Math.cos(a) - .5, y: y + .5 * Math.sin(a), z: 0 };
};
function traceCtx() {
  const texts: [string, string][] = [], dashes: number[][] = [], rects: [number, number, number, number, number?][] = [];
  const ctx = recordingContext({
    setLineDash(dash: number[]) { dashes.push([...dash]); },
    roundRect(x: number, y: number, w: number, h: number, r?: number) { rects.push([x, y, w, h, r]); },
    fillText(text: string) { texts.push([text, String(ctx.fillStyle)]); },
  });
  return { ctx, texts, dashes, rects };
}
const draw = (s: TraceSamples, options: { index?: number; x?: number; y?: number; width?: number; height?: number; light?: boolean } = {}) => {
  const { ctx, texts, dashes, rects } = traceCtx();
  const { index = 1, x = 0, y = 0, width = 512, height = 456, light } = options;
  const stat = drawTraceTile(ctx as unknown as CanvasRenderingContext2D, { image: {} as CanvasImageSource, x, y, width, height, index, aspect: 2, light, camera, samples: s });
  const legendStart = ctx.ops.findIndex(op => op.op === "fill" && op.points.length === 0 && op.alpha === .78);
  const sceneOps = legendStart >= 0 ? ctx.ops.slice(0, legendStart) : ctx.ops;
  const legendOps = legendStart >= 0 ? ctx.ops.slice(legendStart) : [];
  return { ctx, stat, texts, dashes, rects, sceneOps, legendOps,
    strokes: sceneOps.filter(op => op.op === "stroke"), fills: sceneOps.filter(op => op.op === "fill") };
};

test("ghost .22, tapered parent-child bones, socket geometry, per-step beads, rim vs trail hue, and legend keys", () => {
  const { ctx, stat, texts, dashes, rects, sceneOps, legendOps, strokes, fills } = draw(samples(arc));
  assert.equal(TRACE_GHOST_ALPHA, .22);
  assert.deepEqual(ctx.ops[0], { op: "image", alpha: .22, points: [[0, 0]] });
  assert.equal(ctx.ops[1]!.op, "clip", "trace drawing is clipped after the ghost");
  assert.equal(stat.reversals, 0);

  // Tapered parent-child bones: 2 facet fills (#f1f5f9 / #a9b6c7) widest at 20% from parent + 1 outline.
  const boneOutlines = strokes.filter(op => op.color === "rgba(6,8,12,.9)" && op.points.length === 4);
  assert.equal(boneOutlines.length, selection.edges.length);
  for (const outline of boneOutlines) {
    const at = sceneOps.indexOf(outline), f1 = sceneOps[at - 2]!, f2 = sceneOps[at - 1]!;
    assert.equal(f1.color, "#f1f5f9"); assert.equal(f2.color, "#a9b6c7");
    assert.equal(f1.points.length, 3); assert.equal(f2.points.length, 3);
    assert.equal(outline.width, 1.3);
    const [a, L, b, R] = outline.points as [number, number][];
    const [ax, ay] = a!, [bx, by] = b!, len = Math.hypot(bx - ax, by - ay);
    const mx = ax + (bx - ax) * .2, my = ay + (by - ay) * .2, expectedW = Math.min(3.9, len * .35);
    assert.ok(Math.abs(Math.hypot(L![0] - mx, L![1] - my) - expectedW) < 1e-6);
    assert.ok(Math.abs(Math.hypot(R![0] - mx, R![1] - my) - expectedW) < 1e-6);
  }
  const [childName, parentName] = selection.edges[0]!;
  const p0 = projectTracePoint(camera, arc(parentName, 12), { x: 0, y: 0, width: 512, height: 456 });
  const c0 = projectTracePoint(camera, arc(childName, 12), { x: 0, y: 0, width: 512, height: 456 });
  assert.ok(boneOutlines.some(op => Math.hypot(op.points[0]![0] - p0.x, op.points[0]![1] - p0.y) < 1e-6 &&
    Math.hypot(op.points[2]![0] - c0.x, op.points[2]![1] - c0.y) < 1e-6), "wedge runs parent -> child");

  // Per-step beads, dashed backbones, t0 rings, t1 arrows, and hue separation from socket rims.
  const DARK_TR = { left: "#34d399", right: "#fb7185", center: "#fbbf24" } as const;
  for (const side of ["left", "right", "center"] as const) {
    assert.notEqual(TRACE_COLORS[side], DARK_TR[side], side + " rim hue differs from trail hue");
    assert.ok(strokes.some(op => op.color === DARK_TR[side] && op.width === 1.5), side + " dashed trail backbone");
    assert.ok(strokes.some(op => op.color === DARK_TR[side] && op.radius === 5), side + " t0 ring");
    assert.ok(fills.some(op => op.color === DARK_TR[side] && op.points.length === 3), side + " t1 arrow");
  }
  assert.ok(dashes.some(d => d[0] === 1.5 && d[1] === 4) && dashes.some(d => d.length === 0));
  const leftHandBeads = fills.filter(op => op.color === DARK_TR.left && op.radius !== undefined && op.radius < 4);
  assert.equal(leftHandBeads.length, 24, "12 steps x 2 left ribbons (leftLowerArm, leftHand)");
  for (let i = 1; i < 12; i++) {
    assert.ok(leftHandBeads[i]!.radius! > leftHandBeads[i - 1]!.radius!, "beads grow step-by-step");
    assert.ok(leftHandBeads[i]!.alpha > leftHandBeads[i - 1]!.alpha, "beads brighten toward t1");
  }
  assert.ok(Math.abs(leftHandBeads[11]!.radius! - 3.5) < 1e-9);
  assert.ok(!strokes.some(op => op.color === TRACE_COLORS.jitter), "no jitter markers in scene");

  // Sockets: halo 7.1, fill 5.5, side-colored rim 4.5 (w=2.2), neutral pin 1.43; painted after bones & ribbons.
  const socketRims = strokes.filter(op => op.radius === 4.5 && op.width === 2.2);
  assert.equal(socketRims.length, selection.bones.length);
  const lastBoneOrRibbon = Math.max(sceneOps.indexOf(boneOutlines.at(-1)!),
    sceneOps.indexOf(fills.filter(op => op.color === DARK_TR.left && op.radius !== undefined).at(-1)!));
  for (const rim of socketRims) {
    const at = sceneOps.indexOf(rim), halo = sceneOps[at - 2]!, fill = sceneOps[at - 1]!, pin = sceneOps[at + 1]!;
    assert.ok(at > lastBoneOrRibbon, "sockets paint over bones and trails");
    assert.equal(halo.color, TRACE_HALO); assert.equal(halo.radius, 7.1);
    assert.equal(fill.color, "#0e1116"); assert.equal(fill.radius, 5.5);
    assert.equal(pin.color, "#f8fafc"); assert.ok(Math.abs(pin.radius! - 5.5 * .26) < 1e-9);
    assert.deepEqual(halo.points, rim.points); assert.deepEqual(fill.points, rim.points); assert.deepEqual(pin.points, rim.points);
  }
  const end = arc("leftHand", 12), leftHandRim = socketRims.find(op => op.color === TRACE_COLORS.left && Math.abs(op.points[0]![0] - (end.x + 1) * 256) < 1e-6);
  assert.ok(leftHandRim);

  // Compact legend keys at tile bottom.
  assert.deepEqual(texts.map(([t]) => t), ["Bone", "Socket", "Path", "t0", "t1", "Rev"]);
  assert.ok(texts.every(([, ink]) => ink === "#dfe5ec"));
  assert.deepEqual(rects, [[(512 - 354) / 2, 456 - 20 - 12, 354, 24, 12]]);
  assert.equal(legendOps[0]!.color, "#0d0f13");
  assert.ok(legendOps.some(op => op.op === "stroke" && op.color === TRACE_COLORS.jitter && op.radius === 5));
  assert.equal(ctx.globalAlpha, 1);
});

test("oscillating trajectories produce magenta reversal markers; smooth ones do not", () => {
  const zigzag = (name: string, i: number) => name === "leftHand"
    ? { x: .5 + i * .01, y: i % 2 ? .1 : -.1, z: 0 } : arc(name, i);
  const { stat, strokes } = draw(samples(zigzag));
  const markers = strokes.filter(op => op.color === TRACE_COLORS.jitter && op.radius === 6);
  const halos = strokes.filter(op => op.color === TRACE_HALO && op.radius === 6 && op.width === 4.2);
  assert.equal(stat.reversals, 11);
  assert.equal(markers.length, 11, "one magenta reversal ring per reversal vertex");
  assert.equal(halos.length, 11, "one halo ring under each reversal ring");
  assert.ok(markers.every(op => op.alpha === 1 && op.width === 2));
});

test("key excludes fingers while full uses mini edges and 0.55x sockets and ribbons", () => {
  const present = (name: string) => TRACE_ALL_BONES.includes(name);
  const keySel = selectTraceBones(present, "key"), fullSel = selectTraceBones(present, "full");
  const fingerRe = /Thumb|Index|Middle|Ring|Little/;
  assert.ok(keySel.bones.every(n => !fingerRe.test(n) && !/Eye|jaw/.test(n)));
  assert.ok(keySel.edges.every(([c]) => !fingerRe.test(c)));
  assert.equal(fullSel.ribbons.filter(n => fingerRe.test(n)).length, 30);
  assert.equal(fullSel.edges.filter(([c]) => fingerRe.test(c)).length, 30);

  const move = (name: string, i: number): TraceVec => {
    const x = name.startsWith("left") ? .3 : name.startsWith("right") ? -.3 : 0;
    return { x: x + i * .02, y: (TRACE_ALL_BONES.indexOf(name) - 27) * .03, z: 0 };
  };
  const { strokes, fills } = draw(samples(move, 6, fullSel));
  const bodyRims = strokes.filter(op => op.radius === 4.5 && op.width === 2.2);
  const fingerRims = strokes.filter(op => Math.abs((op.radius ?? 0) - (5.5 * .55 - 1)) < 1e-9 && op.width === 1.3);
  assert.equal(bodyRims.length, fullSel.bones.filter(n => !fingerRe.test(n) && !/Eye|jaw/.test(n)).length);
  assert.equal(fingerRims.length, 30);
  // Eye/jaw bones are omitted from socket drawing even in full mode.
  const eyePos = projectTracePoint(camera, move("leftEye", 6), { x: 0, y: 0, width: 512, height: 456 });
  assert.ok(![...bodyRims, ...fingerRims].some(op => op.points.some(([x, y]) => Math.hypot(x - eyePos.x, y - eyePos.y) < 1e-6)));
  // Finger sockets use 0.55x radius (3.025 vs 5.5) and smaller pin (1 vs 1.43).
  assert.equal(fills.filter(op => op.color === "#0e1116" && Math.abs((op.radius ?? 0) - 5.5 * .55) < 1e-9).length, 30);
  assert.equal(fills.filter(op => op.color === "#f8fafc" && op.radius === 1).length, 30);
  // Finger ribbons scale beads by 0.55 (max radius 3.5 * 0.55 = 1.925), alpha by 0.6, and halo strokes by 0.55.
  const fingerBeads = fills.filter(op => op.color === "#34d399" && Math.abs((op.radius ?? 0) - 3.5 * .55) < 1e-9);
  assert.equal(fingerBeads.length, 15);
  assert.ok(Math.abs(fingerBeads[0]!.alpha - .9 * .6) < 1e-9);
  assert.equal(strokes.filter(op => op.color === TRACE_HALO && Math.abs((op.radius ?? 0) - 5 * .55) < 1e-9 && Math.abs((op.width ?? 0) - 3.4 * .55) < 1e-9).length, 30);
  assert.equal(strokes.filter(op => op.color === TRACE_HALO && op.points.length === 3 && Math.abs((op.width ?? 0) - 3 * .55) < 1e-9).length, 30);
  // Finger bone edges scale half-width by 0.5 (1.95 vs 3.9).
  const outlines = strokes.filter(op => op.color === "rgba(6,8,12,.9)" && op.points.length === 4);
  const halfWidth = (op: typeof outlines[number]) => {
    const [a, L, b] = op.points as [number, number][];
    return Math.hypot(L![0] - (a![0] + (b![0] - a![0]) * .2), L![1] - (a![1] + (b![1] - a![1]) * .2));
  };
  const fingerEnd = projectTracePoint(camera, move("leftIndexProximal", 6), { x: 0, y: 0, width: 512, height: 456 });
  const fingerOutline = outlines.find(op => Math.hypot(op.points[2]![0] - fingerEnd.x, op.points[2]![1] - fingerEnd.y) < 1e-6);
  assert.ok(fingerOutline);
  assert.ok(Math.abs(halfWidth(fingerOutline) - 3.9 * .5) < 1e-6);
});

test("letterboxed current tile projects inside sub-rectangle and invisible samples keep runs split", () => {
  const edge = (name: string, i: number) => ({ x: name === "leftHand" ? 1 : -1, y: i % 2 ? 1 : -1, z: 0 });
  const { sceneOps, legendOps } = draw(samples(edge, 4), { index: 0, x: 100, y: 50 });
  const jointCenters = sceneOps.filter(op => op.op === "stroke" && op.radius === 4.5).flatMap(op => op.points);
  const boneEnds = sceneOps.filter(op => op.op === "stroke" && op.points.length === 4).flatMap(op => [op.points[0]!, op.points[2]!]);
  const ribbonPts = sceneOps.filter(op => op.op === "stroke" && op.width === 1.5).flatMap(op => op.points);
  const projected = [...jointCenters, ...boneEnds, ...ribbonPts];
  assert.ok(projected.length > 0);
  for (const [x, y] of projected) assert.ok(x >= 100 && x <= 612 && y >= 150 && y <= 406, x + "," + y);
  assert.ok(projected.some(([, y]) => y === 150) && projected.some(([, y]) => y === 406));
  assert.ok(legendOps.some(op => op.points.some(([, y]) => y > 406 && y < 506)), "legend stays anchored at tile bottom");

  // w = -z: i=2 (z=1) is behind the camera and splits [0,1] from [3,4,5].
  const perspective = { matrixWorldInverse: { elements: IDENTITY }, projectionMatrix: { elements: [1,0,0,0, 0,1,0,0, 0,0,1,-1, 0,0,0,0] } };
  const only = selectTraceBones(name => name === "head", "key");
  const s: TraceSamples = { selection: only, interval: { start: 0, end: 1 }, times: [0, .2, .4, .6, .8, 1],
    points: { head: [0, 1, 2, 3, 4, 5].map(i => ({ x: i * .1, y: 0, z: i === 2 ? 1 : -1 })) } };
  const { ctx } = traceCtx();
  drawTraceTile(ctx as unknown as CanvasRenderingContext2D, { image: {} as CanvasImageSource, x: 0, y: 0, width: 512, height: 456, index: 1, camera: perspective, samples: s });
  const legendAt = ctx.ops.findIndex(op => op.op === "fill" && op.points.length === 0 && op.alpha === .78);
  const scene = ctx.ops.slice(0, legendAt);
  const backbones = scene.filter(op => op.op === "stroke" && op.color === "#fbbf24" && op.radius === undefined);
  assert.equal(backbones.length, 2, "two visible runs stay split without bridging");
  assert.deepEqual(backbones.map(op => op.points.length), [2, 3]);
  assert.equal(scene.filter(op => op.op === "stroke" && op.color === "#fbbf24" && op.radius === 5).length, 2, "each run gets a t0 ring");
});

test("side views paint far to near so the nearer socket rim and trail win while pins stay neutral", () => {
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
  for (const [cam, nearRim, nearTrail] of [[fromPlusX, TRACE_COLORS.left, "#34d399"], [fromMinusX, TRACE_COLORS.right, "#fb7185"]] as const) {
    const { ctx } = traceCtx();
    drawTraceTile(ctx as unknown as CanvasRenderingContext2D, { image: {} as CanvasImageSource, x: 0, y: 0, width: 512, height: 456, index: 1, camera: cam, samples: s });
    const legendAt = ctx.ops.findIndex(op => op.op === "fill" && op.points.length === 0 && op.alpha === .78);
    const scene = ctx.ops.slice(0, legendAt);
    const rect = { x: 0, y: 0, width: 512, height: 456 };
    const [hx, hy, hz] = at("leftHand"), left = projectTracePoint(cam, { x: hx, y: hy, z: hz }, rect), right = projectTracePoint(cam, { x: -hx, y: hy, z: hz }, rect);
    assert.ok(Math.abs(left.x - right.x) < 1e-9 && Math.abs(left.y - right.y) < 1e-9, "mirrored hands share a pixel");
    const touching = scene.filter(op => (op.op === "stroke" || op.op === "fill") &&
      op.points.some(([x, y]) => Math.abs(x - left.x) < 1e-6 && Math.abs(y - left.y) < 1e-6));
    assert.equal(touching.at(-1)!.color, "#f8fafc", "neutral pin paints last over the socket");
    const rims = touching.filter(op => op.op === "stroke" && op.radius === 4.5);
    assert.equal(rims.at(-1)!.color, nearRim, "nearer socket rim paints after farther rim");
    const trails = scene.filter(op => op.op === "stroke" && op.radius === undefined && (op.color === "#34d399" || op.color === "#fb7185"));
    assert.equal(trails.at(-1)!.color, nearTrail, "nearer side's trail paints last");
  }
});

test("tile.light switches bone, socket, trail and legend to the light palette", () => {
  const { texts, strokes, fills, legendOps } = draw(samples(arc), { light: true });
  assert.ok(fills.some(op => op.color === "#6b7a90" && op.points.length === 3));
  assert.ok(fills.some(op => op.color === "#374457" && op.points.length === 3));
  assert.ok(strokes.some(op => op.color === "rgba(255,255,255,.95)" && op.points.length === 4));
  assert.ok(fills.some(op => op.color === "rgba(255,255,255,.85)" && op.radius === 7.1));
  assert.ok(fills.some(op => op.color === "#ffffff" && op.radius === 5.5));
  assert.ok(fills.some(op => op.color === "#1e293b" && Math.abs((op.radius ?? 0) - 5.5 * .26) < 1e-9));
  for (const [rim, tr] of [["#0284c7", "#059669"], ["#b45309", "#e11d48"], ["#334155", "#b45309"]] as const) {
    assert.notEqual(rim, tr);
    assert.ok(strokes.some(op => op.color === rim && op.radius === 4.5));
    assert.ok(strokes.some(op => op.color === tr && op.width === 1.5));
  }
  assert.deepEqual(texts.map(([t]) => t), ["Bone", "Socket", "Path", "t0", "t1", "Rev"]);
  assert.equal(legendOps[0]!.color, "#ffffff");
  assert.ok(texts.every(([, ink]) => ink === "#273142"));
});

test("wide 1024x456 tile clamps scale to height, and arrow searches outside socket exclusion disc unless overlapping t0", () => {
  const { rects, fills, strokes } = draw(samples(arc), { width: 1024, height: 456 });
  assert.deepEqual(rects, [[(1024 - 354) / 2, 456 - 20 - 12, 354, 24, 12]]);
  assert.equal(fills.filter(op => op.color === "#0e1116" && op.radius === 5.5).length, selection.bones.length);
  assert.equal(strokes.filter(op => op.radius === 4.5 && op.width === 2.2).length, selection.bones.length);

  // Curved path returning close to the end socket walks backward until anchor distance >= 13.5px.
  const only = selectTraceBones(name => name === "head", "key");
  const rect = { x: 0, y: 0, width: 512, height: 456 };
  const curved: TraceSamples = { selection: only, interval: { start: 0, end: 1 }, times: [0, .25, .5, .75, 1],
    points: { head: [{ x: -.4, y: 0, z: 0 }, { x: 0, y: .25, z: 0 }, { x: .12, y: .02, z: 0 }, { x: .01, y: .01, z: 0 }, { x: 0, y: 0, z: 0 }] } };
  const curvedDraw = draw(curved);
  const arrows = curvedDraw.fills.filter(op => op.color === "#fbbf24" && op.points.length === 3);
  assert.equal(arrows.length, 1);
  const [v0, v1, v2] = arrows[0]!.points as [number, number][];
  const anchor = { x: (v0![0] * .7 + (v1![0] + v2![0]) / 2 * .6) / 1.3, y: (v0![1] * .7 + (v1![1] + v2![1]) / 2 * .6) / 1.3 };
  const endPt = projectTracePoint(camera, curved.points.head!.at(-1)!, rect);
  const t0Pt = projectTracePoint(camera, curved.points.head![0]!, rect);
  assert.ok(Math.hypot(anchor.x - endPt.x, anchor.y - endPt.y) >= 13.5 - 1e-3, "arrow anchor respects 13.5px socket clearance");
  assert.ok(Math.hypot(anchor.x - t0Pt.x, anchor.y - t0Pt.y) > 12, "arrow anchor stays clear of t0");
  assert.ok(Math.hypot(v0![0] - endPt.x, v0![1] - endPt.y) > 5.5, "arrow tip stays outside socket disc");

  // Short path (15px travel): clearance anchor sits ~1.5px (<12px) from t0, so the arrow is omitted.
  const short: TraceSamples = { selection: only, interval: { start: 0, end: 1 }, times: [0, .5, 1],
    points: { head: [{ x: 0, y: 0, z: 0 }, { x: .03, y: 0, z: 0 }, { x: 15 / 256, y: 0, z: 0 }] } };
  const shortDraw = draw(short);
  assert.equal(shortDraw.fills.filter(op => op.color === "#fbbf24" && op.points.length === 3).length, 0);
});

test("step counts clamp to integers in range and labels show intervals", () => {
  assert.deepEqual([4, 24, 7, 3, 25, 6.5, "8", undefined, null].map(traceStepCount), [4, 24, 7, 12, 12, 12, 12, 12, 12]);
  assert.equal(traceIntervalText({ start: .5, end: 1 }), "0.50s → 1.00s");
  assert.equal(traceTileLabel(0, { start: .5, end: 1 }, "Front"), "#01  0.50s → 1.00s · Front");
});
