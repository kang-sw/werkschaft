import { cross, dot } from "./ik-geometry.ts";
import { HUMANOID_BONES } from "./bone-gizmo.ts";
import { add, inverse, normalize, rotate, scale, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";

export type Side = "left" | "right";
export type Finger = "thumb" | "index" | "middle" | "ring" | "little";
export const FINGERS: readonly Finger[] = Object.freeze(["thumb", "index", "middle", "ring", "little"]);
export interface BaselineBone {
  readonly worldPosition: Vec3;
  readonly worldRotation: Quat;
  /** Quaternion of the normalized VRM node; use vrm0 when writing clip Euler keys. */
  readonly localRotation: Quat;
  readonly parentWorldRotation: Quat;
}
/** Rest geometry of one finger chain. Normalized VRM bones rest at identity, so each
 * bone's local frame at rest coincides with its parent's frame and with the hand's frame.
 */
export interface FingerRest {
  /** Child translations: middle in the root frame, distal in the middle frame, tip in the distal frame. */
  readonly segments: readonly [Vec3, Vec3, Vec3];
}
/** Pose-invariant anatomical reference for one hand, in the hand's rest-aligned local frame. */
export interface HandRest {
  /** +1 for the left hand, -1 for the right hand. */
  readonly handedness: 1 | -1;
  /** Unit palmar normal: the direction the four fingers flex toward. */
  readonly palmNormal: Vec3;
  /** Unit index-to-little transverse axis, orthogonal to palmNormal. */
  readonly across: Vec3;
  readonly fingers: Readonly<Partial<Record<Finger, FingerRest>>>;
}
export interface BaselineSource {
  bone(name: string): {
    worldPosition(): Vec3;
    worldRotation(): Quat;
    localRotation(): Quat;
    parentWorldRotation(): Quat;
  } | undefined;
  readonly vrm0?: boolean;
  /** Cache once per avatar from rest geometry (0.65 * distal local translation).
   * Without rest data capture falls back to the current-pose runtime estimator;
   * retain the resulting offsets across later captures to keep a rigid tip.
   */
  readonly tipOffsets?: Readonly<Record<string, Vec3>>;
  /** Cache once per avatar from rest geometry; capture derives it from the posed
   * skeleton's pose-invariant local translations when absent.
   */
  readonly rest?: Readonly<Partial<Record<Side, HandRest>>>;
}
export interface BaselineSnapshot {
  readonly bones: Readonly<Record<string, BaselineBone>>;
  /** Keyed by distal bone name, in that bone's local frame. */
  readonly tipOffsets: Readonly<Record<string, Vec3>>;
  /** Absent for a hand without enough finger geometry to fix its palm frame. */
  readonly hands: Readonly<Partial<Record<Side, HandRest>>>;
  readonly vrm0: boolean;
}
export function fingerBones(side: Side, finger: Finger): readonly [string, string, string] {
  const prefix = side + finger[0]!.toUpperCase() + finger.slice(1);
  return finger === "thumb" ? [prefix + "Metacarpal", prefix + "Proximal", prefix + "Distal"]
    : [prefix + "Proximal", prefix + "Intermediate", prefix + "Distal"];
}
const captureNames = HUMANOID_BONES.filter(name =>
  ["hips", "spine", "chest", "upperChest"].includes(name) ||
  /^(left|right)(Shoulder|UpperArm|LowerArm|Hand|Thumb|Index|Middle|Ring|Little)/.test(name));
const frozenVector = (v: Vec3): Vec3 => Object.freeze([...v]) as Vec3;
const frozenQuaternion = (q: Quat): Quat => Object.freeze(normalize([...q] as unknown as Quat));

/** Construct the same anatomical frame for adapter caches and world capture. */
export function deriveHandRest(side: Side, knuckles: readonly Vec3[], fingers: HandRest["fingers"]): HandRest | undefined {
  if (knuckles.length < 2) return;
  const unit = (v: Vec3): Vec3 | undefined => {
    const n = Math.hypot(...v);
    return Number.isFinite(n) && n > 1e-12 ? scale(v, 1 / n) : undefined;
  };
  const first = knuckles[0]!, last = knuckles[knuckles.length - 1]!;
  const across = unit(sub(last, first)), direction = unit(add(first, last));
  if (!across || !direction) return;
  const normal = unit(cross(direction, across));
  if (!normal) return;
  const handedness = side === "left" ? 1 : -1;
  const palmNormal = scale(normal, -handedness);
  const transverse = unit(sub(across, scale(palmNormal, dot(across, palmNormal))));
  if (!transverse) return;
  return freezeRest({ handedness, palmNormal, across: transverse, fingers });
}
function freezeRest(rest: HandRest): HandRest {
  const fingers: Partial<Record<Finger, FingerRest>> = {};
  for (const finger of FINGERS) {
    const value = rest.fingers[finger];
    if (value) fingers[finger] = Object.freeze({ segments: Object.freeze(value.segments.map(frozenVector)) as unknown as FingerRest["segments"] });
  }
  return Object.freeze({ handedness: rest.handedness, palmNormal: frozenVector(rest.palmNormal),
    across: frozenVector(rest.across), fingers: Object.freeze(fingers) });
}

/** Detached, deeply frozen transaction state; missing normalized nodes stay absent. */
export function captureBaseline(source: BaselineSource): BaselineSnapshot {
  const bones: Record<string, BaselineBone> = Object.create(null);
  const tipOffsets: Record<string, Vec3> = Object.create(null);
  for (const name of captureNames) {
    const bone = source.bone(name);
    if (!bone) continue;
    bones[name] = Object.freeze({
      worldPosition: frozenVector(bone.worldPosition()), worldRotation: frozenQuaternion(bone.worldRotation()),
      localRotation: frozenQuaternion(bone.localRotation()), parentWorldRotation: frozenQuaternion(bone.parentWorldRotation()),
    });
  }
  for (const side of ["left", "right"] as const) for (const finger of FINGERS) {
    const [, middleName, distalName] = fingerBones(side, finger);
    const middle = bones[middleName], distal = bones[distalName];
    const cached = source.tipOffsets?.[distalName];
    if (cached && cached.every(Number.isFinite)) {
      tipOffsets[distalName] = frozenVector(cached);
    } else if (middle && distal) {
      // Runtime orientIndex extrapolates distal-intermediate by exactly 0.65.
      const tip = add(distal.worldPosition, scale(sub(distal.worldPosition, middle.worldPosition), .65));
      tipOffsets[distalName] = frozenVector(rotate(sub(tip, distal.worldPosition), inverse(distal.worldRotation)));
    }
  }
  const hands: Partial<Record<Side, HandRest>> = {};
  for (const side of ["left", "right"] as const) {
    if (source.rest?.[side]) { hands[side] = freezeRest(source.rest[side]!); continue; }
    const hand = bones[side + "Hand"];
    if (!hand) continue;
    const knuckles: Vec3[] = [], fingers: Partial<Record<Finger, FingerRest>> = {};
    for (const finger of FINGERS) {
      const [a, b, c] = fingerBones(side, finger);
      const root = bones[a], middle = bones[b], distal = bones[c], tip = tipOffsets[c];
      if (root && finger !== "thumb") knuckles.push(rotate(sub(root.worldPosition, hand.worldPosition), inverse(hand.worldRotation)));
      if (root && middle && distal && tip) fingers[finger] = { segments: [
        rotate(sub(middle.worldPosition, root.worldPosition), inverse(root.worldRotation)),
        rotate(sub(distal.worldPosition, middle.worldPosition), inverse(middle.worldRotation)), tip] };
    }
    const value = deriveHandRest(side, knuckles, fingers);
    if (value) hands[side] = value;
  }
  Object.freeze(hands);
  return Object.freeze({ bones: Object.freeze(bones), tipOffsets: Object.freeze(tipOffsets), hands, vrm0: source.vrm0 === true });
}
