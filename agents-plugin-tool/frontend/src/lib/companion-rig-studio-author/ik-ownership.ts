import { milliseconds } from "../companion-clip-v2/clock.ts";
import type { CompiledClip, Effector, Tip } from "../companion-clip-v2/compile.ts";
import type { FrameSource } from "../companion-clip-v2/playback.ts";
import { sampleTrack } from "../companion-clip-v2/track.ts";
import type { CaptureInputs, TrackSample } from "../companion-clip-v2/track.ts";
import { interpretClipStep } from "../companion-clip-v2/validate.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { CueIdentity } from "./gizmo.ts";

export interface OwnIKSource {
  readonly source: FrameSource;
  readonly clip: CompiledClip;
  readonly document: ClipV2Document;
}
export interface IKOwner {
  readonly stepIndex: number;
  readonly identity: CueIdentity;
  readonly tip: Tip;
  /** The effective (possibly mirrored) destination. */
  readonly effector: Effector;
  readonly weight: number;
}
export interface IKOwnership {
  readonly owner: IKOwner | null;
  readonly weight: number;
  readonly suspendedBones: ReadonlySet<string>;
}

function destination(source: FrameSource, effector: Effector): Effector {
  return source.mirror && effector !== "head" ? effector === "hand_l" ? "hand_r" : "hand_l" : effector;
}
function accepts(source: FrameSource, effector: Effector): boolean {
  if (source.mode === "add") return false;
  const side = effector === "hand_l" ? "left" : effector === "hand_r" ? "right" : undefined;
  if (source.side && side && source.side !== side) return false;
  if (source.mask === "full" || source.mask === "touched") return true;
  const group = (mask: string) => mask === "upper" ||
    (effector === "head" ? mask === "head" : mask === "arms" || mask === "hands");
  return Array.isArray(source.mask) ? source.mask.includes("ik") || source.mask.some(group) : group(source.mask);
}
function samples(sources: readonly FrameSource[], host: CaptureInputs) {
  const result: { source: FrameSource; track: TrackSample; effector: Effector; weight: number; tip: Tip }[] = [];
  for (const source of sources) for (const track of source.tracks) {
    const cue = track.cue;
    if (cue.kind !== "ik" && cue.kind !== "ik_off") continue;
    const effector = destination(source, cue.effector);
    if (!accepts(source, effector) || track.blendWeight <= 0 ||
        cue.kind === "ik_off" && track.fraction >= 1) continue;
    // Sampling captures transitions in TrackMemory. Keep observation from changing playback state.
    const channel = sampleTrack({ ...track, memory: { ...track.memory } }, host, effector, source.mirror);
    if (channel?.kind === "ik" && channel.weight > 0) {
      result.push({ source, track, effector, weight: channel.weight, tip: channel.tip });
    }
  }
  return result;
}

/** Maximum positive applied IK weight per effector (not a sum of sequential solves).
 * Supply the playback capture host for pin and boundary-capture parity.
 * FrameSource.weight is already folded into track.blendWeight by playback.
 */
export function ikWeights(sources: readonly FrameSource[], host: CaptureInputs = {}): ReadonlyMap<Effector, number> {
  const weights = new Map<Effector, number>();
  for (const sample of samples(sources, host)) {
    weights.set(sample.effector, Math.max(weights.get(sample.effector) ?? 0, sample.weight));
  }
  return weights;
}

/** Bones whose authored FK can be overwritten by positive arm IK. Shoulders stay outside the chain. */
export function suspendedBones(weights: ReadonlyMap<Effector, number>): ReadonlySet<string> {
  const bones = new Set<string>();
  for (const [effector, weight] of weights) {
    const side = effector === "hand_l" ? "left" : effector === "hand_r" ? "right" : null;
    if (weight > 0 && side) for (const bone of ["UpperArm", "LowerArm", "Hand"]) bones.add(side + bone);
  }
  return bones;
}

/** Bind by reference in the compiled root track, then by per-effector ordinal in
 * interpreted own steps. Never infer an AST index from a flattened cue index:
 * poses expand, unknown steps disappear, and same-time cues can repeat.
 */
function ownStep(own: OwnIKSource, track: TrackSample): { stepIndex: number; identity: CueIdentity } | null {
  const cue = track.cue;
  if (cue.kind !== "ik") return null;
  const ordinal = own.clip.tracks.get("ik:" + cue.effector)?.indexOf(cue) ?? -1;
  if (ordinal < 0) return null;
  let atS = 0, index = 0;
  for (let stepIndex = 0; stepIndex < own.document.steps.length; stepIndex++) {
    const step = interpretClipStep(own.document.steps[stepIndex]!);
    if (!step) continue;
    if (step.op === "at") { atS = step.args[0] as number; continue; }
    if ((step.op === "ik" || step.op === "ik_off") && step.args[0] === cue.effector) {
      if (index++ !== ordinal) continue;
      if (step.op !== "ik" || milliseconds(atS) !== cue.tick) return null;
      return { stepIndex, identity: { atS, opcode: "ik", target: cue.effector, slot: "target" } };
    }
  }
  return null;
}

export function resolveIKOwner(
  sources: readonly FrameSource[], own: OwnIKSource, effector: Effector,
  active: CueIdentity | null = null, host: CaptureInputs = {},
): IKOwnership {
  let owner: IKOwner | null = null, preferred: IKOwner | null = null, weight = 0;
  for (const sample of samples(sources, host)) {
    if (sample.effector !== effector) continue;
    weight = Math.max(weight, sample.weight);
    if (sample.source !== own.source) continue;
    const mapped = ownStep(own, sample.track);
    if (!mapped) continue;
    owner = { ...mapped, effector, tip: sample.tip, weight: sample.weight };
    if (active && active.opcode === mapped.identity.opcode && active.target === mapped.identity.target &&
        Math.abs(active.atS - mapped.identity.atS) <= 1e-6) preferred = owner;
  }
  return { owner: preferred ?? owner, weight, suspendedBones: suspendedBones(new Map([[effector, weight]])) };
}

export type IKGesture = "ik-handle" | "fk-edit" | "index-fingertip" | "fingertip";
export type IKRoute =
  | { readonly kind: "retarget"; readonly owner: IKOwner }
  | { readonly kind: "fk"; readonly badge: boolean }
  | { readonly kind: "transient"; readonly badge: boolean };

/** FK edits remain writable. A badge indicates IK makes their result non-authoritative. */
export function routeIKGesture(ownership: IKOwnership, gesture: IKGesture): IKRoute {
  if (gesture === "fk-edit") return { kind: "fk", badge: ownership.weight > 0 };
  if (ownership.owner && (gesture === "ik-handle" ||
      gesture === "index-fingertip" && ownership.owner.tip === "index")) {
    return { kind: "retarget", owner: ownership.owner };
  }
  return { kind: "transient", badge: ownership.weight > 0 };
}
