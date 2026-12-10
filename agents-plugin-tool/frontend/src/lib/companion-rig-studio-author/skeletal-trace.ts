import { resolveSequenceTimes } from "./sequence-capture.ts";
import type { SequenceTiming, TraceBones } from "./sequence-capture.ts";
import type { CaptureHumanoid, CaptureThree } from "./quad-capture.ts";

export const TRACE_DEFAULT_STEPS = 12, TRACE_MIN_STEPS = 4, TRACE_MAX_STEPS = 24;
export interface TraceInterval { start: number; end: number }
export interface TracePlan { intervals: TraceInterval[]; frameTimesS: number[]; note?: string }
export function resolveTraceIntervals(timing: SequenceTiming & { currentSec?: number }): TracePlan {
  if (((timing.frames ?? 0) > 1 || (timing.frames === 1 && timing.startSec !== undefined && timing.endSec !== undefined)) && !timing.timesSec) {
    const resolved = resolveSequenceTimes({ ...timing, frames: timing.frames! + 1 });
    return { intervals: resolved.times.slice(1).map((end, i) => ({ start: resolved.times[i]!, end })),
      frameTimesS: resolved.frameTimesS.slice(1), note: resolved.note };
  }
  if (timing.timesSec) {
    const resolved = resolveSequenceTimes(timing), times = resolved.times;
    const fallback = Math.min(.25, Math.max(0, timing.durationSec) * .15);
    return { intervals: times.map((end, i) => {
      const previous = i === 0 ? end - ((times[1] ?? end) - end) : times[i - 1]!;
      const forward = i === 0 ? (times[1] ?? end) > end : previous < end;
      return { start: Math.max(0, forward ? previous : end - fallback), end };
    }), frameTimesS: resolved.frameTimesS, note: resolved.note };
  }
  const resolved = resolveSequenceTimes({ ...timing, timesSec: [timing.currentSec ?? 0] });
  const t = resolved.times[0]!;
  // The tile's end pose is always the interval end, including the forward preview at time zero.
  const end = t > 0 ? t : Math.min(.25, Math.max(0, timing.durationSec),
    timing.loop ? Math.max(0, Math.min(timing.durationSec, timing.loopEndSec ?? timing.durationSec) - .001) : Infinity);
  return { intervals: [{ start: t > 0 ? Math.max(0, t - .25) : 0, end }],
    frameTimesS: [Math.round(end * 1000) / 1000], note: resolved.note };
}

export const TRACE_KEY_BONES: readonly string[] = [
  "hips", "chest", "head", "leftShoulder", "leftLowerArm", "leftHand",
  "rightShoulder", "rightLowerArm", "rightHand", "leftLowerLeg", "leftFoot", "rightLowerLeg", "rightFoot",
];
export const TRACE_ALL_BONES: readonly string[] = [
  "hips", "spine", "chest", "upperChest", "neck", "head", "leftEye", "rightEye", "jaw",
  ...["left", "right"].flatMap(side => [
    "UpperLeg", "LowerLeg", "Foot", "Toes", "Shoulder", "UpperArm", "LowerArm", "Hand",
    "ThumbMetacarpal", "ThumbProximal", "ThumbDistal",
    ...["Index", "Middle", "Ring", "Little"].flatMap(finger =>
      ["Proximal", "Intermediate", "Distal"].map(segment => finger + segment)),
  ].map(part => side + part)),
];
export type TraceSide = "left" | "right" | "center";
export function traceBoneSide(name: string): TraceSide {
  return name.startsWith("left") ? "left" : name.startsWith("right") ? "right" : "center";
}
export interface TraceSelection { bones: string[]; ribbons: string[]; edges: [string, string][] }
const BODY_PARENT: Record<string, string> = {
  spine: "hips", chest: "spine", upperChest: "chest", neck: "upperChest", head: "neck",
};
const FINGER_PARENT: Record<string, string> = {};
for (const side of ["left", "right"]) {
  for (const [child, parent] of [
    ["Shoulder", "upperChest"], ["UpperArm", side + "Shoulder"], ["LowerArm", side + "UpperArm"],
    ["Hand", side + "LowerArm"], ["UpperLeg", "hips"], ["LowerLeg", side + "UpperLeg"],
    ["Foot", side + "LowerLeg"], ["Toes", side + "Foot"],
  ]) BODY_PARENT[side + child] = parent!;
  for (const [child, parent] of [
    ["ThumbMetacarpal", side + "Hand"],
    ["ThumbProximal", side + "ThumbMetacarpal"],
    ["ThumbDistal", side + "ThumbProximal"],
    ...["Index", "Middle", "Ring", "Little"].flatMap(finger => [
      [finger + "Proximal", side + "Hand"],
      [finger + "Intermediate", side + finger + "Proximal"],
      [finger + "Distal", side + finger + "Intermediate"],
    ]),
  ]) FINGER_PARENT[side + child] = parent!;
}
export function selectTraceBones(present: (name: string) => boolean, mode: TraceBones): TraceSelection {
  const available = new Set(TRACE_ALL_BONES.filter(present));
  const ribbons = (mode === "full" ? TRACE_ALL_BONES : TRACE_KEY_BONES).filter(name => available.has(name));
  const parents = mode === "full" ? { ...BODY_PARENT, ...FINGER_PARENT } : BODY_PARENT;
  const edges: [string, string][] = [];
  for (const child of Object.keys(parents)) {
    if (!available.has(child)) continue;
    // Walk the anatomical chain so optional missing joints never create dangling sticks.
    let parent = parents[child];
    while (parent && !available.has(parent)) parent = parents[parent];
    if (parent) edges.push([child, parent]);
  }
  return { bones: [...new Set([...ribbons, ...edges.flat()])], ribbons, edges };
}
export interface TraceVec { x: number; y: number; z: number }
export interface TraceSamples { selection: TraceSelection; interval: TraceInterval; times: number[]; points: Record<string, TraceVec[]> }
export function sampleTrace(args: { THREE: CaptureThree; humanoid: CaptureHumanoid; evaluate(t: number): void; interval: TraceInterval; steps: number; selection: TraceSelection }): TraceSamples {
  const { THREE, humanoid, evaluate, interval, steps, selection } = args;
  const times = Array.from({ length: steps + 1 }, (_, i) => i === steps ? interval.end : interval.start + (interval.end - interval.start) * i / steps);
  const points: Record<string, TraceVec[]> = Object.fromEntries(selection.bones.map(name => [name, []]));
  const vector = new THREE.Vector3();
  for (const time of times) {
    evaluate(time);
    for (const name of selection.bones) {
      const node = humanoid.getNormalizedBoneNode(name);
      if (!node) throw new Error("Selected trace bone is missing: " + name);
      const { x, y, z } = node.getWorldPosition(vector);
      points[name]!.push({ x, y, z });
    }
  }
  return { selection, interval, times, points };
}
export interface TraceCamera { matrixWorldInverse?: { elements: ArrayLike<number> }; projectionMatrix?: { elements: ArrayLike<number> } }
export interface TraceRect { x: number; y: number; width: number; height: number }
export function traceViewportRect(index: number, tile: number, height: number, aspect: number | undefined): TraceRect {
  if (index !== 0) return { x: 0, y: 0, width: tile, height };
  const ratio = aspect ?? tile / height;
  const w = Math.min(tile, height * ratio), h = Math.min(height, tile / ratio);
  return { x: (tile - w) / 2, y: (height - h) / 2, width: w, height: h };
}
/** depth is the distance along the view direction (-viewZ; larger = farther) for far-to-near painting. */
export function projectTracePoint(camera: TraceCamera, p: TraceVec, rect: TraceRect): { x: number; y: number; visible: boolean; depth: number } {
  if (!camera.matrixWorldInverse || !camera.projectionMatrix) return { x: 0, y: 0, visible: false, depth: 0 };
  const multiply = (m: ArrayLike<number>, v: number[]) => [0, 1, 2, 3].map(row =>
    m[row]! * v[0]! + m[row + 4]! * v[1]! + m[row + 8]! * v[2]! + m[row + 12]! * v[3]!);
  const view = multiply(camera.matrixWorldInverse.elements, [p.x, p.y, p.z, 1]), depth = -view[2]! || 0; // no -0
  const clip = multiply(camera.projectionMatrix.elements, view);
  const w = clip[3]!;
  if (w <= 0) return { x: 0, y: 0, visible: false, depth };
  const x = rect.x + (clip[0]! / w + 1) / 2 * rect.width, y = rect.y + (1 - clip[1]! / w) / 2 * rect.height;
  return { x, y, visible: Number.isFinite(x) && Number.isFinite(y), depth };
}
function maxSpanFrom(points: readonly { x: number; y: number }[], from: number, to: number) {
  const p = points[to]!;
  let dist = 0, dx = 0, dy = 0;
  for (let j = from; j < to; j++) {
    const sx = p.x - points[j]!.x, sy = p.y - points[j]!.y, d = Math.hypot(sx, sy);
    if (d > dist) { dist = d; dx = sx; dy = sy; }
  }
  return { dist, dx, dy };
}
/** Returns apex indices where cumulative net travel >= minSwingPx reverses (dot < dotLimit) against the prior swing. */
export function detectTraceReversals(points: readonly { x: number; y: number }[], tileSize = 512, dotLimit = -.25): number[] {
  const minSwingPx = Math.max(7, (Number.isFinite(tileSize) ? tileSize : 0) * .014);
  const reversals: number[] = [];
  let dir: { x: number; y: number } | undefined;
  let apex = 0;
  for (let i = 1; i < points.length; i++) {
    const p = points[i]!;
    if (!dir) {
      const span = maxSpanFrom(points, 0, i);
      if (span.dist < minSwingPx || span.dist === 0) continue;
      dir = { x: span.dx / span.dist, y: span.dy / span.dist };
      apex = i;
      continue;
    }
    const dx = p.x - points[apex]!.x, dy = p.y - points[apex]!.y, dist = Math.hypot(dx, dy);
    if (dx * dir.x + dy * dir.y > 0) {
      // Advance the true apex through sub-threshold wobble; re-aim only once net travel reaches minSwingPx.
      if (dist >= minSwingPx) dir = { x: dx / dist, y: dy / dist };
      apex = i;
      continue;
    }
    const swing = dist >= minSwingPx ? { dist, dx, dy } : maxSpanFrom(points, apex + 1, i);
    if (swing.dist < minSwingPx || swing.dist === 0) continue;
    const next = { x: swing.dx / swing.dist, y: swing.dy / swing.dist };
    if (dir.x * next.x + dir.y * next.y < dotLimit) reversals.push(apex);
    dir = next;
    apex = i;
  }
  return reversals;
}
