import { resolveTraceIntervals, selectTraceBones, sampleTrace, traceViewportRect, projectTracePoint,
  detectTraceReversals, traceBoneSide, TRACE_DEFAULT_STEPS, TRACE_MIN_STEPS, TRACE_MAX_STEPS } from "./skeletal-trace.ts";
import type { TraceCamera, TraceInterval, TracePlan, TraceSamples, TraceSelection } from "./skeletal-trace.ts";
import type { QuadCaptureInputs } from "./quad-capture.ts";
import type { SequenceEvaluator, SequenceRequest } from "./sequence-capture.ts";

export const TRACE_GHOST_ALPHA = .22;
export const TRACE_COLORS = { left: "#38bdf8", right: "#fb923c", center: "#e2f8f0", jitter: "#f43f5e" } as const;
/** Dark under-stroke keeps mint/cyan sticks legible on the light backdrop too. */
export const TRACE_HALO = "rgba(12,14,18,0.65)";
const RIBBON_WIDTH = [1.5, 3] as const, RIBBON_ALPHA = [.12, 1] as const;
const STICK_WIDTH = 2.75, JOINT_RADIUS = 2, HALO_PAD = 1.5, MARKER_RADIUS = 3.5;
const NON_BODY = /Thumb|Index|Middle|Ring|Little|Eye|jaw/;

export function traceStepCount(value: unknown): number {
  return typeof value === "number" && Number.isInteger(value) && value >= TRACE_MIN_STEPS && value <= TRACE_MAX_STEPS ? value : TRACE_DEFAULT_STEPS;
}
export function traceIntervalText(interval: TraceInterval) {
  return interval.start.toFixed(2) + "s → " + interval.end.toFixed(2) + "s";
}
export function traceTileLabel(frame: number, interval: TraceInterval, view: string) {
  return "#" + String(frame + 1).padStart(2, "0") + "  " + traceIntervalText(interval) + " · " + view;
}

/** One planned trace: every sample() call runs inside the caller's begin()/restore transaction. */
export interface TraceRun {
  plan: TracePlan; steps: number; selection: TraceSelection;
  begin(): () => void;
  sample(index: number): TraceSamples;
}
/** Returns the run, or the Decision 7 skip note. The daemon suppresses its own
 * "overlay not rendered" note only when the upload note contains "skeletal_trace skipped". */
export function planTraceRun(input: QuadCaptureInputs, options: SequenceRequest & { playheadS?: number; evaluator?: SequenceEvaluator },
  evaluate: (time: number) => void): TraceRun | string {
  const { evaluator } = options, humanoid = input.humanoid;
  if (!evaluator) return "skeletal_trace skipped: no evaluable clip selected";
  if (!humanoid) return "skeletal_trace skipped: humanoid unavailable";
  const selection = selectTraceBones(name => !!humanoid.getNormalizedBoneNode(name), options.traceBones === "full" ? "full" : "key");
  if (!selection.bones.length) return "skeletal_trace skipped: humanoid unavailable";
  const plan = resolveTraceIntervals({ ...options, ...evaluator, currentSec: options.playheadS ?? 0 });
  const steps = traceStepCount(options.traceSteps);
  return { plan, steps, selection, begin: () => evaluator.begin(),
    sample: index => sampleTrace({ THREE: input.THREE, humanoid, evaluate, interval: plan.intervals[index]!, steps, selection }) };
}

type Point = ReturnType<typeof projectTracePoint>;
const lerp = (range: readonly [number, number], u: number) => range[0] + (range[1] - range[0]) * u;
function line(ctx: CanvasRenderingContext2D, a: Point, b: Point, color: string, width: number, alpha: number) {
  ctx.globalAlpha = alpha; ctx.strokeStyle = color; ctx.lineWidth = width;
  ctx.beginPath(); ctx.moveTo(a.x, a.y); ctx.lineTo(b.x, b.y); ctx.stroke();
}
function disc(ctx: CanvasRenderingContext2D, p: Point, radius: number, color: string) {
  ctx.globalAlpha = 1; ctx.fillStyle = color;
  ctx.beginPath(); ctx.arc(p.x, p.y, radius, 0, Math.PI * 2); ctx.fill();
}
/** Tapered thin/faint -> bold/opaque ribbon; reversal vertices and their two segments turn magenta. */
function drawRibbon(ctx: CanvasRenderingContext2D, points: readonly Point[], color: string) {
  const S = points.length - 1, hot = new Set<number>(), marks: Point[] = [];
  let run: number[] = [];
  // Invisible samples break the polyline, so reversals are detected per visible run.
  const flush = () => {
    for (const r of detectTraceReversals(run.map(i => points[i]!))) { const v = run[r]!; marks.push(points[v]!); hot.add(v); hot.add(v + 1); }
    run = [];
  };
  for (let i = 0; i <= S; i++) { if (points[i]!.visible) run.push(i); else flush(); }
  flush();
  for (let i = 1; i <= S; i++) {
    const a = points[i - 1]!, b = points[i]!, u = i / S;
    if (!a.visible || !b.visible) continue;
    if (hot.has(i)) line(ctx, a, b, TRACE_COLORS.jitter, Math.max(2, lerp(RIBBON_WIDTH, u)), 1);
    else line(ctx, a, b, color, lerp(RIBBON_WIDTH, u), lerp(RIBBON_ALPHA, u));
  }
  for (const p of marks) {
    ctx.globalAlpha = 1; ctx.strokeStyle = TRACE_COLORS.jitter; ctx.lineWidth = 1.5;
    ctx.beginPath(); ctx.arc(p.x, p.y, MARKER_RADIUS, 0, Math.PI * 2); ctx.stroke();
  }
  return marks.length;
}

export interface TraceTile {
  /** The tile's transparent avatar render (the ghost). */
  image: CanvasImageSource;
  x: number; y: number; width: number; height: number;
  /** Capture angle: 0 is the letterboxed perspective sub-viewport. */
  index: number; aspect?: number;
  camera: TraceCamera; samples: TraceSamples;
}
/** Ghost, ribbons and the sharp t_k skeleton for one tile and angle, clipped to the tile image. */
export function drawTraceTile(ctx: CanvasRenderingContext2D, tile: TraceTile): { reversals: number } {
  const { x, y, width, height, camera, samples } = tile, { selection } = samples;
  const local = traceViewportRect(tile.index, width, height, tile.aspect);
  const rect = { x: x + local.x, y: y + local.y, width: local.width, height: local.height };
  const projected: Record<string, Point[]> = Object.fromEntries(selection.bones.map(name =>
    [name, samples.points[name]!.map(p => projectTracePoint(camera, p, rect))]));
  const end = (name: string) => projected[name]!.at(-1)!;
  ctx.globalAlpha = TRACE_GHOST_ALPHA; ctx.drawImage(tile.image, x, y); ctx.globalAlpha = 1;
  let reversals = 0;
  ctx.save();
  try {
    ctx.beginPath(); ctx.rect(x, y, width, height); ctx.clip();
    ctx.lineCap = "round"; ctx.lineJoin = "round";
    // Painter order far -> near (stable sort keeps selection order on ties): in side views of
    // symmetric poses, left/right limbs project onto the same pixels and the near side must win.
    const farFirst = <T extends { depth: number }>(items: T[]) => items.sort((a, b) => b.depth - a.depth);
    for (const { name } of farFirst(selection.ribbons.map(name => ({ name, depth: end(name).depth }))))
      reversals += drawRibbon(ctx, projected[name]!, TRACE_COLORS[traceBoneSide(name)]);
    const sticks = selection.edges.filter(([child, parent]) => end(child).visible && end(parent).visible).map(([child, parent]) => ({
      depth: (end(child).depth + end(parent).depth) / 2,
      draw(color?: string) { line(ctx, end(child), end(parent), color ?? TRACE_HALO, color ? STICK_WIDTH : STICK_WIDTH + 2 * HALO_PAD, 1); },
      color: TRACE_COLORS[traceBoneSide(child)] as string }));
    const joints = selection.bones.filter(name => !NON_BODY.test(name) && end(name).visible).map(name => ({
      depth: end(name).depth,
      draw(color?: string) { disc(ctx, end(name), color ? JOINT_RADIUS : JOINT_RADIUS + HALO_PAD, color ?? TRACE_HALO); },
      color: TRACE_COLORS[traceBoneSide(name)] as string }));
    // Each item's halo is immediately followed by its colour, so a nearer stick and halo occlude a farther one.
    for (const item of farFirst([...sticks, ...joints])) { item.draw(); item.draw(item.color); }
  } finally {
    ctx.globalAlpha = 1; ctx.restore();
  }
  return { reversals };
}
