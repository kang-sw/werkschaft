import { resolveSequenceTimes } from "./sequence-capture.ts";
import type { SequenceTiming, TraceBones } from "./sequence-capture.ts";
import type { CaptureHumanoid, CaptureThree } from "./quad-capture.ts";

export const TRACE_DEFAULT_STEPS = 12, TRACE_MIN_STEPS = 4, TRACE_MAX_STEPS = 24;
export interface TraceInterval { start: number; end: number }
export interface TracePlan { intervals: TraceInterval[]; frameTimesS: number[]; note?: string }
export function resolveTraceIntervals(timing: SequenceTiming & { currentSec?: number }): TracePlan {
  if ((timing.frames ?? 0) > 1 && !timing.timesSec) {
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
for (const side of ["left", "right"]) {
  for (const [child, parent] of [
    ["Shoulder", "upperChest"], ["UpperArm", side + "Shoulder"], ["LowerArm", side + "UpperArm"],
    ["Hand", side + "LowerArm"], ["UpperLeg", "hips"], ["LowerLeg", side + "UpperLeg"],
    ["Foot", side + "LowerLeg"], ["Toes", side + "Foot"],
  ]) BODY_PARENT[side + child] = parent!;
}
export function selectTraceBones(present: (name: string) => boolean, mode: TraceBones): TraceSelection {
  const available = new Set(TRACE_ALL_BONES.filter(present));
  const ribbons = (mode === "full" ? TRACE_ALL_BONES : TRACE_KEY_BONES).filter(name => available.has(name));
  const edges: [string, string][] = [];
  for (const child of Object.keys(BODY_PARENT)) {
    if (!available.has(child)) continue;
    // Walk the anatomical chain so optional missing joints never create dangling sticks.
    let parent = BODY_PARENT[child];
    while (parent && !available.has(parent)) parent = BODY_PARENT[parent];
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
export function detectTraceReversals(points: readonly { x: number; y: number }[], floorPx = 1.5, dotLimit = -.25): number[] {
  const reversals: number[] = [];
  let previous: { x: number; y: number } | undefined;
  for (let i = 1; i < points.length; i++) {
    const x = points[i]!.x - points[i - 1]!.x, y = points[i]!.y - points[i - 1]!.y, length = Math.hypot(x, y);
    // Sub-floor displacements do not reset the previous kept direction.
    if (length < floorPx || length === 0) continue;
    const next = { x: x / length, y: y / length };
    if (previous && previous.x * next.x + previous.y * next.y < dotLimit) reversals.push(i - 1);
    previous = next;
  }
  return reversals;
}
