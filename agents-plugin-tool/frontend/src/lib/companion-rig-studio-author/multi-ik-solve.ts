import { add, clamp, multiply, normalize, rotate, scale, slerp, sub, IDENTITY } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { localBoneQuaternion } from "./bone-gizmo.ts";
import { solveFingerIK } from "./finger-ik.ts";
import type { BaselineSnapshot, Finger, Side } from "./fk-baseline.ts";
import { axisAngle, dot, length, perpendicular, swing, unit } from "./ik-geometry.ts";

export type Manipulator =
  | { kind: "wrist"; side: Side; position: Vec3 }
  | { kind: "elbow"; side: Side; position: Vec3 }
  | { kind: "swivel"; side: Side; angle: number }
  | { kind: "palm"; side: Side; rotation: Quat }
  | { kind: "fingertip"; side: Side; finger: Finger; position: Vec3 };
export interface SolvedArm { readonly wrist: Vec3; readonly elbow: Vec3; readonly handRotation: Quat }
export interface SolveOptions {
  autoClavicle: boolean;
  clavicleShare?: number;
  /** Previous accepted local rotations; a finger chain missing here seeds from the baseline. */
  seed?: ReadonlyMap<string, Quat>;
}
export interface ManipulatorSolution {
  readonly rotations: ReadonlyMap<string, Quat>;
  readonly arms: Readonly<Partial<Record<Side, SolvedArm>>>;
  readonly skipped: readonly Manipulator[];
}
const near = (a: Vec3, b: Vec3) => length(sub(a, b)) < 1e-12;
const finite = (m: Manipulator) => m.kind === "swivel" ? Number.isFinite(m.angle)
  : m.kind === "palm" ? m.rotation.every(Number.isFinite) && length(m.rotation.slice(0, 3) as unknown as Vec3) + Math.abs(m.rotation[3]) > 1e-12
  : m.position.every(Number.isFinite);
const canonical = (m: Manipulator) => JSON.stringify([m.kind, m.side, m.kind === "fingertip" ? m.finger : "",
  m.kind === "swivel" ? m.angle : m.kind === "palm" ? m.rotation : m.position]);

/** Every chain reads the captured FK pose. Duplicate handles choose a stable lexical winner. */
export function solveManipulators(baseline: BaselineSnapshot, manipulators: readonly Manipulator[], options: SolveOptions): ManipulatorSolution {
  const rotations = new Map<string, Quat>(), arms: Partial<Record<Side, SolvedArm>> = {}, skipped: Manipulator[] = [];
  const ordered = [...manipulators].sort((a, b) => canonical(a).localeCompare(canonical(b), "en"));
  for (const m of ordered) if (!finite(m)) skipped.push(m);
  const valid = ordered.filter(finite);
  for (const side of ["left", "right"] as const) {
    const group = valid.filter(m => m.side === side && m.kind !== "fingertip");
    if (group.length) {
      const result = solveArm(baseline, side, group, options, rotations);
      if (result) arms[side] = result; else skipped.push(...group);
    }
    for (const finger of ["thumb", "index", "middle", "ring", "little"] as const) {
      const targets = valid.filter((m): m is Extract<Manipulator, {kind: "fingertip"}> =>
        m.side === side && m.kind === "fingertip" && m.finger === finger);
      const target = targets.at(-1);
      if (target && !solveFinger(baseline, target, rotations, options)) skipped.push(...targets);
    }
  }
  return { rotations, arms, skipped: Object.freeze(skipped) };
}

function solveArm(b: BaselineSnapshot, side: Side, group: readonly Manipulator[], options: SolveOptions, out: Map<string, Quat>): SolvedArm | undefined {
  const upper = b.bones[side + "UpperArm"], lower = b.bones[side + "LowerArm"], hand = b.bones[side + "Hand"];
  if (!upper || !lower || !hand) return;
  const a = upper.worldPosition, e = lower.worldPosition, w = hand.worldPosition;
  const l1 = length(sub(e, a)), l2 = length(sub(w, e));
  if (l1 < 1e-12 || l2 < 1e-12) return;
  let target = w, pole = e, swivel = 0, palm: Quat | undefined;
  for (const m of group) {
    if (m.kind === "wrist") target = m.position;
    if (m.kind === "elbow") pole = m.position;
    if (m.kind === "swivel") swivel = m.angle;
    if (m.kind === "palm") palm = normalize(m.rotation);
  }
  const shoulder = options.autoClavicle ? b.bones[side + "Shoulder"] : undefined;
  let origin = a, parent = upper.parentWorldRotation;
  if (shoulder) {
    const share = clamp(options.clavicleShare ?? .25, .20, .35);
    const follow = slerp(IDENTITY, swing(sub(w, a), sub(target, a)), share);
    const world = normalize(multiply(follow, shoulder.worldRotation));
    out.set(side + "Shoulder", normalize(localBoneQuaternion(world, shoulder.parentWorldRotation)));
    origin = add(shoulder.worldPosition, rotate(sub(a, shoulder.worldPosition), follow));
    parent = multiply(follow, parent);
  }
  const vector = sub(target, origin), distance = clamp(length(vector), Math.abs(l1 - l2), l1 + l2);
  const axis = unit(vector, unit(sub(w, a)));
  let bend = sub(sub(pole, origin), scale(axis, dot(sub(pole, origin), axis)));
  if (length(bend) < 1e-12) {
    bend = sub(sub(e, a), scale(axis, dot(sub(e, a), axis)));
    if (length(bend) < 1e-12) bend = perpendicular(axis);
  }
  bend = rotate(unit(bend), axisAngle(axis, swivel));
  const along = distance > 1e-12 ? (l1 * l1 - l2 * l2 + distance * distance) / (2 * distance) : 0;
  const height = Math.sqrt(Math.max(0, l1 * l1 - along * along));
  const elbow = add(origin, add(scale(axis, along), scale(bend, height)));
  const wrist = add(origin, scale(axis, distance));
  const upperWorld = normalize(multiply(swing(sub(e, a), sub(elbow, origin)), upper.worldRotation));
  const lowerWorld = normalize(multiply(swing(sub(w, e), sub(wrist, elbow)), lower.worldRotation));
  const handWorld = palm ?? normalize(multiply(lowerWorld, localBoneQuaternion(hand.worldRotation, lower.worldRotation)));
  // Preserve exact quaternions at a no-op, including the sign chosen by the source.
  out.set(side + "UpperArm", near(origin, a) && near(elbow, e) ? upper.localRotation : normalize(localBoneQuaternion(upperWorld, parent)));
  out.set(side + "LowerArm", near(elbow, e) && near(wrist, w) ? lower.localRotation : normalize(localBoneQuaternion(lowerWorld, upperWorld)));
  out.set(side + "Hand", palm ? normalize(localBoneQuaternion(handWorld, lowerWorld)) : hand.localRotation);
  return Object.freeze({ wrist, elbow, handRotation: handWorld });
}

function solveFinger(b: BaselineSnapshot, m: Extract<Manipulator, {kind: "fingertip"}>, out: Map<string, Quat>, options: SolveOptions): boolean {
  return solveFingerIK(b, m.side, m.finger, m.position, options.seed, out);
}
