import { validateClipV2, type ClipV2Document } from "../companion-clip-v2/validate.ts";
import { isRecord } from "./ast.ts";
import { groupTimeline } from "./timeline.ts";

export const V2_EASINGS = Object.freeze(["linear", "ease_in", "ease_out", "ease_in_out", "ease_out_back", "spring", "step"] as const);
export type V2Easing = typeof V2_EASINGS[number];
export interface Keyframe { readonly atS: number; readonly steps: readonly (readonly unknown[])[] }
type Frame = { atS: number; steps: unknown[][] };

export function timelineTime(atS: number): number {
  if (!Number.isFinite(atS) || atS < 0 || atS > 600 || Math.abs(atS * 1000 - Math.round(atS * 1000)) > 1e-6) {
    throw new Error("Keyframe time must be on the millisecond grid between 0 and 600 seconds");
  }
  return Math.round(atS * 1000) / 1000;
}

/** Snapshots contain only cue/mark instructions; IDs and locks never enter the AST. */
export function readKeyframes(document: ClipV2Document): readonly Keyframe[] {
  return groupTimeline(document).map(group => ({
    atS: group.atS,
    steps: [...group.marks, ...group.cues].map(cue => cue.stepIndex).sort((a, b) => a - b)
      .map(index => structuredClone(document.steps[index]!)),
  }));
}

function frames(document: ClipV2Document): Frame[] {
  return readKeyframes(document).map(frame => ({ atS: frame.atS, steps: frame.steps.map(step => structuredClone([...step])) }));
}

/** Later writes win per bone, including collisions between pose maps and bone cues. */
export function dedupeBoneWrites(steps: readonly (readonly unknown[])[]): unknown[][] {
  const seen = new Set<string>();
  const result: unknown[][] = [];
  for (let index = steps.length - 1; index >= 0; index--) {
    const step = structuredClone([...steps[index]!]);
    if (step[0] === "bone" && typeof step[1] === "string") {
      if (seen.has(step[1])) continue;
      seen.add(step[1]);
    } else if (step[0] === "pose" && isRecord(step[1])) {
      const pose = Object.create(null) as Record<string, unknown>;
      for (const [bone, value] of Object.entries(step[1])) {
        if (!seen.has(bone)) pose[bone] = value;
        seen.add(bone);
      }
      if (!Object.keys(pose).length) continue;
      step[1] = pose;
    }
    result.push(step);
  }
  return result.reverse();
}

function finish(document: ClipV2Document, next: Frame[]): ClipV2Document {
  const steps = next.sort((a, b) => a.atS - b.atS).flatMap(frame => [
    ["at", timelineTime(frame.atS)], ...dedupeBoneWrites(frame.steps),
  ]);
  // The production grammar checks headers, channels, options, loop crossings and size.
  return validateClipV2(JSON.stringify({ ...document, steps }), document.key).document;
}

function required(next: Frame[], atS: number): Frame {
  const frame = next.find(frame => frame.atS === timelineTime(atS));
  if (!frame) throw new Error("Keyframe does not exist");
  return frame;
}

export function insertKeyframe(document: ClipV2Document, atS: number, cues: readonly (readonly unknown[])[] = []): ClipV2Document {
  const next = frames(document);
  atS = timelineTime(atS);
  if (cues.some(step => step[0] === "at")) throw new Error("Keyframe cues cannot contain at instructions");
  const frame = next.find(frame => frame.atS === atS);
  if (frame) frame.steps.push(...cues.map(step => structuredClone([...step])));
  else next.push({ atS, steps: cues.map(step => structuredClone([...step])) });
  return finish(document, next);
}

export function duplicateKeyframe(document: ClipV2Document, fromS: number, toS: number): ClipV2Document {
  const next = frames(document);
  const source = required(next, fromS);
  toS = timelineTime(toS);
  if (next.some(frame => frame.atS === toS)) throw new Error("Keyframe destination is occupied");
  next.push({ atS: toS, steps: structuredClone(source.steps) });
  return finish(document, next);
}

export function deleteKeyframe(document: ClipV2Document, atS: number): ClipV2Document {
  const next = frames(document);
  const source = required(next, atS);
  return finish(document, next.filter(frame => frame !== source));
}

export function retimeKeyframe(document: ClipV2Document, fromS: number, toS: number): ClipV2Document {
  const next = frames(document);
  const source = required(next, fromS);
  toS = timelineTime(toS);
  if (source.atS !== toS && next.some(frame => frame.atS === toS)) throw new Error("Keyframe destination is occupied");
  source.atS = toS;
  return finish(document, next);
}

function checkPlayhead(atS: number): void {
  if (!Number.isFinite(atS) || atS < 0 || atS > 600) throw new Error("Playhead time must be finite between 0 and 600 seconds");
}

export function previousKeyframe(document: ClipV2Document, atS: number): number | undefined {
  checkPlayhead(atS);
  return readKeyframes(document).findLast(frame => frame.atS < atS)?.atS;
}
export function nextKeyframe(document: ClipV2Document, atS: number): number | undefined {
  checkPlayhead(atS);
  return readKeyframes(document).find(frame => frame.atS > atS)?.atS;
}

const easingOps = new Set(["bone", "pose", "hips", "ik", "ik_off", "prop", "look", "expr", "blend", "blend_off"]);
const minLengths: Record<string, number> = { bone: 5, pose: 2, hips: 2, ik: 3, ik_off: 2, prop: 3, look: 2, expr: 3, blend: 2, blend_off: 2 };
function optionsIndex(step: readonly unknown[]): number | undefined {
  const last = step.length - 1;
  return step.length > (minLengths[String(step[0])] ?? Infinity) && isRecord(step[last]) ? last : undefined;
}

export function setKeyframeEasing(document: ClipV2Document, atS: number, ease: V2Easing): ClipV2Document {
  if (!V2_EASINGS.includes(ease)) throw new Error("Invalid v2 easing");
  const next = frames(document);
  const frame = required(next, atS);
  frame.steps = frame.steps.map(step => {
    if (!easingOps.has(String(step[0]))) return step;
    const index = optionsIndex(step);
    if (index === undefined) return [...step, { ease }];
    return [...step.slice(0, index), { ...step[index] as Record<string, unknown>, ease }];
  });
  return finish(document, next);
}

const seamOps = new Set(["bone", "pose", "hips", "ik", "ik_off", "prop", "look", "expr"]);
/** Copy authored pose channels at the start onto the end, leaving other end cues intact.
 * Dynamic expressions remain expressions; evaluated world poses belong to the stage.
 */
export function matchSeam(document: ClipV2Document, fromS?: number, toS?: number): ClipV2Document {
  const loop = Array.isArray(document.loop) ? document.loop : undefined;
  const next = frames(document);
  const start = fromS ?? loop?.[0] ?? 0;
  const end = toS ?? loop?.[1] ?? document.dur ?? next.at(-1)?.atS;
  if (end === undefined) throw new Error("Seam end is unavailable");
  const source = required(next, start);
  const incoming = source.steps.filter(step => seamOps.has(String(step[0]))).map(step => {
    // A seam is a pose at the boundary, not a transition beyond that boundary.
    const index = optionsIndex(step);
    if (index === undefined) return structuredClone(step);
    const options = { ...step[index] as Record<string, unknown>, dur: 0 };
    return [...structuredClone(step.slice(0, index)), options];
  });
  const target = next.find(frame => frame.atS === timelineTime(end));
  if (target) {
    const channels = new Set(incoming.filter(step => step[0] !== "pose" && step[0] !== "bone")
      .map(step => String(step[0]) + ":" + (["ik", "ik_off", "prop", "expr"].includes(String(step[0])) ? String(step[1]) : "")));
    target.steps = target.steps.filter(step => !channels.has(String(step[0]) + ":" +
      (["ik", "ik_off", "prop", "expr"].includes(String(step[0])) ? String(step[1]) : "")));
    target.steps.push(...incoming);
  } else next.push({ atS: end, steps: incoming });
  return finish(document, next);
}
