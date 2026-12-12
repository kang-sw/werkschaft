import { IDENTITY, inverse, multiply, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { normalizedBoneRotation } from "./bone-gizmo.ts";
import { replaceStep, stepOptions } from "./ast.ts";
import { createGizmoDrag } from "./gizmo.ts";
import type { GizmoTransform } from "./gizmo.ts";
import { applyRotationEdit, quatToEulerXYZ } from "./rotation-writeback.ts";
import { writeCues } from "./cue-writes.ts";
import type { BaselineSnapshot, Side } from "./fk-baseline.ts";
import type { ManipulatorSolution, SolvedArm } from "./multi-ik-solve.ts";

function validated(document: ClipV2Document): ClipV2Document {
  return validateClipV2(JSON.stringify(document), document.key).document;
}
function changed(a: Quat, b: Quat): boolean {
  return Math.min(Math.hypot(...a.map((v, i) => v - b[i]!)), Math.hypot(...a.map((v, i) => v + b[i]!))) > 1e-9;
}

/** Write only changed normalized FK rotations, including optional shoulder follow. */
export function commitFK(document: ClipV2Document, time: number, baseline: BaselineSnapshot,
  rotations: ReadonlyMap<string, Quat>): ClipV2Document {
  const cues: unknown[][] = [];
  for (const [bone, rotation] of [...rotations].sort(([a], [b]) => a.localeCompare(b, "en"))) {
    const prior = baseline.bones[bone];
    if (prior && changed(rotation, prior.localRotation)) {
      cues.push(["bone", bone, ...normalizedBoneRotation(rotation, baseline.vrm0), { dur: 0 }]);
    }
  }
  return cues.length ? writeCues(document, cues, time) : validated(document);
}
export interface PalmBinding { readonly index: unknown; readonly little: unknown }
export interface PointBasis {
  readonly anchor: string;
  readonly position: Vec3;
  /** Use the anchor's relativeRotation ?? rotation, exactly as the gizmo adapter does. */
  readonly rotation: Quat;
  readonly scale?: number;
}
/** Encode through the existing rel-target gizmo conversion; no synthetic world anchor. */
export function pointInBasis(position: Vec3, basis: PointBasis): unknown {
  const temporary = { schema: "ws-companion-clip/v2", key: "point", dur: 1,
    steps: [["ik", "hand_l", ["rel", basis.anchor, 0, 0, 0]]] } as ClipV2Document;
  const result = createGizmoDrag(temporary, 0, "target", basis)
    .finish({ kind: "world-delta", delta: sub(position, basis.position) });
  if (!result.ok) throw new Error(result.error);
  return result.document.steps[0]![2];
}
export interface IKCommitOptions {
  /** Encode a world position as a Point in the adapter's resolved coordinate basis. */
  point(position: Vec3): unknown;
  readonly palm?: PalmBinding;
}

/** The explicit semantic commit replaces only this transaction's side's arm FK
 * deltas. Finger deltas and the other side retain their normal FK commit path.
 * rot is world Euler XYZ, matching track.orientation without rot_of or aim.
 */
export function commitAsIKCue(document: ClipV2Document, time: number, baseline: BaselineSnapshot,
  solution: ManipulatorSolution, side: Side, options: IKCommitOptions): ClipV2Document {
  const arm = solution.arms[side];
  if (!arm) throw new Error("No solved arm for IK commit");
  const armBones = new Set(["Shoulder", "UpperArm", "LowerArm", "Hand"].map(part => side + part));
  const fk = new Map([...solution.rotations].filter(([bone]) => !armBones.has(bone)));
  const base = commitFK(document, time, baseline, fk);
  const cue = canonicalIKCue(side, arm, options, baseline.vrm0);
  return writeCues(base, [cue], time);
}
/** The runtime multiplies sampled IK rotation by its VRM0 boneBasis on the
 * right. Remove that basis from physical hand world rotations before writing rot
 * or feeding a desired orientation to the existing cue rotation gizmo.
 */
export function cueHandRotation(handWorld: Quat, vrm0 = false): Quat {
  return multiply(handWorld, inverse(vrm0 ? [0, 1, 0, 0] : IDENTITY));
}
export function canonicalIKCue(side: Side, arm: SolvedArm, options: IKCommitOptions, vrm0 = false): unknown[] {
  return ["ik", side === "left" ? "hand_l" : "hand_r", options.point(arm.wrist), {
    dur: 0, tip: "wrist", solver: "two_bone", pole: options.point(arm.elbow),
    rot: [...quatToEulerXYZ(cueHandRotation(arm.handRotation, vrm0))],
    ...(options.palm ? { palm_index: structuredClone(options.palm.index), palm_little: structuredClone(options.palm.little) } : {}),
  }];
}
export interface PointEdit {
  /** Cumulative world displacement from the original sampled point. */
  readonly delta: Vec3;
  readonly transform?: GizmoTransform;
}
export interface IKRetarget {
  readonly target?: PointEdit;
  readonly pole?: PointEdit;
  readonly palmIndex?: PointEdit;
  readonly palmLittle?: PointEdit;
  /** Both quaternions are in sampled cue space (physical world with boneBasis removed). */
  readonly rotation?: { readonly desired: Quat; readonly orientation: Quat; readonly twistRef?: Quat };
}

function movedPoint(point: unknown, edit: PointEdit, key: string): unknown {
  // Reuse the existing target binding/relative-scale conversion for option Points.
  const temporary = { schema: "ws-companion-clip/v2", key, dur: 1,
    steps: [["ik", "hand_l", point]] } as ClipV2Document;
  const drag = createGizmoDrag(temporary, 0, "target", edit.transform);
  const result = drag.finish({ kind: "world-delta", delta: edit.delta });
  if (!result.ok) throw new Error(result.error);
  const step = result.document.steps[0]!;
  if (drag.binding.mode !== "offset") return step[2];
  const offset = stepOptions(step)?.value.offset;
  if (!offset) return point;
  const vector = offset as Vec3;
  const anchor = drag.binding.basis.anchor;
  return ["add", point, anchor ? ["local", anchor, ...vector] : vector];
}

/** Retarget an own-steps cue without adding any FK keys. The caller routes an
 * index-fingertip gesture here when its owner has tip:index, using target.delta.
 */
export function retargetIKCue(document: ClipV2Document, stepIndex: number, edits: IKRetarget): ClipV2Document {
  if (document.steps[stepIndex]?.[0] !== "ik") throw new Error("IK owner must be an own-steps ik cue");
  let next = document;
  if (edits.target) {
    const drag = createGizmoDrag(next, stepIndex, "target", edits.target.transform);
    const result = drag.finish({ kind: "world-delta", delta: edits.target.delta });
    if (!result.ok) throw new Error(result.error);
    next = result.document;
  }
  if (edits.rotation) {
    const raw = next.steps[stepIndex]!.slice(), opts = stepOptions(raw);
    // The sampled orientation already includes aim. UI capability checks cannot
    // inspect an anchor-driven aim, but the rotation writer needs only that
    // sampled frame and the original literal rot to recover its basis.
    const proxyOptions = { ...opts?.value };
    delete proxyOptions.aim;
    if (opts) raw[opts.index] = proxyOptions; else raw.push(proxyOptions);
    const proxy = replaceStep(next, stepIndex, raw);
    const rotated = applyRotationEdit(proxy, stepIndex, "target", edits.rotation.orientation, edits.rotation.desired);
    const updated = stepOptions(rotated.steps[stepIndex]!)!.value.rot;
    const restored = next.steps[stepIndex]!.slice();
    const value = { ...opts?.value,
      // Preserve the captured reference and full precision at first touch.
      rot: edits.rotation.twistRef ? [...quatToEulerXYZ(edits.rotation.desired)] : updated,
      ...(edits.rotation.twistRef ? { twist_ref: [...quatToEulerXYZ(edits.rotation.twistRef)] } : {}),
    };
    if (opts) restored[opts.index] = value; else restored.push(value);
    next = replaceStep(next, stepIndex, restored);
  }
  const step = next.steps[stepIndex]!.slice(), options = stepOptions(step);
  const value = { ...options?.value };
  for (const [name, edit] of [["pole", edits.pole], ["palm_index", edits.palmIndex], ["palm_little", edits.palmLittle]] as const) {
    if (!edit) continue;
    if (!Object.hasOwn(value, name)) throw new Error("IK owner has no " + name + " Point");
    value[name] = movedPoint(value[name], edit, document.key);
  }
  if (options) step[options.index] = value; else if (Object.keys(value).length) step.push(value);
  return validated(replaceStep(next, stepIndex, step));
}
