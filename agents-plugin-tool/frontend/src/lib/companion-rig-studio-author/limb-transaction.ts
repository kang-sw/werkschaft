import { fingerIKAvailable } from "./finger-ik.ts";
import { IDENTITY, add, inverse, multiply, rotate, scale, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { captureBaseline, FINGERS, fingerBones } from "./fk-baseline.ts";
import type { BaselineSnapshot, Finger, Side } from "./fk-baseline.ts";
import { solveManipulators } from "./multi-ik-solve.ts";
import type { Manipulator, ManipulatorSolution } from "./multi-ik-solve.ts";
import { ikWeights, resolveIKOwner, routeIKGesture, suspendedBones } from "./ik-ownership.ts";
import type { IKRoute, IKOwnership } from "./ik-ownership.ts";
import { commitFK, commitAsIKCue, cueHandRotation, pointInBasis, retargetIKCue } from "./ik-commit.ts";
import type { IKRetarget, PointEdit } from "./ik-commit.ts";
import { ownerSample, pointTransform, resolvedPointBasis } from "./limb-context.ts";
import type { LimbContext } from "./limb-context.ts";
import type { CueIdentity } from "./gizmo.ts";
import type { IKTarget } from "../companion-clip-v2/track.ts";
import type { GizmoTransform } from "./gizmo.ts";
import type { PointBasis } from "./ik-commit.ts";
import { stepOptions, replaceStep } from "./ast.ts";
import { axisAngle, unit } from "./ik-geometry.ts";

export type LimbHandleId = `wrist:${Side}` | `elbow:${Side}` | `swivel:${Side}` | `palm:${Side}` | `tip:${Side}:${Finger}`;
export interface LimbHandle {
  readonly id: LimbHandleId;
  readonly kind: "wrist" | "elbow" | "swivel" | "palm" | "fingertip";
  readonly side: Side;
  readonly finger?: Finger;
  readonly position: Vec3;
  readonly rotation?: Quat;
  readonly physicalWrist?: Vec3;
  readonly elbow?: Vec3;
  readonly shoulder?: Vec3;
  readonly owner: "cue" | "transient";
  readonly ownerLabel?: string;
  readonly suspended: boolean;
  readonly available: boolean;
}
export interface LimbState {
  readonly focus: Side | null;
  readonly handFocus: Side | null;
  readonly fingers: boolean;
  readonly autoClavicle: boolean;
  readonly autoClavicleApplicable: boolean;
  readonly handles: readonly LimbHandle[];
  readonly suspendedBones: ReadonlySet<string>;
}
export interface LimbTarget { readonly position?: Vec3; readonly rotation?: Quat; readonly angle?: number }
export interface LimbTransactionHost {
  context(): LimbContext | undefined;
  document(): ClipV2Document | null;
  snapshot(): ClipV2Document | null;
  activeCue(): CueIdentity | null;
  time(): number;
  scope(): string;
  writable(): boolean;
  beginEdit(): void;
  endEdit(commit?: boolean): void;
  preview(document: ClipV2Document): boolean;
  restore(snapshot: ClipV2Document | null): boolean;
  /** Localized projection of the chosen own cue identity. */
  ownerLabel(owner: NonNullable<IKOwnership["owner"]>): string;
}
interface Transaction {
  readonly context: LimbContext;
  readonly baseline: BaselineSnapshot;
  readonly document: ClipV2Document;
  readonly snapshot: ClipV2Document | null;
  readonly scope: string;
  readonly time: number;
  readonly handles: readonly LimbHandle[];
  readonly owners: Record<Side, IKOwnership>;
  readonly samples: Partial<Record<Side, IKTarget>>;
  readonly transforms: Record<Side, Record<string, GizmoTransform | undefined>>;
  readonly basis: PointBasis | undefined;
  readonly routes: Map<LimbHandleId, IKRoute>;
  readonly targets: Map<LimbHandleId, LimbTarget>;
  solution: ManipulatorSolution;
  /** Accepted cue edits before inserting generated FK keys. */
  retargeted: ClipV2Document;
  preview: ClipV2Document;
}
export interface LimbTransactionController {
  state(): LimbState;
  focus(side: Side | null): void;
  handFocus(side: Side | null): void;
  setFingers(on: boolean): void;
  setAutoClavicle(on: boolean): void;
  subscribe(listener: () => void): () => void;
  begin(handleId: LimbHandleId): boolean;
  move(handleId: LimbHandleId, target: LimbTarget): void;
  end(commit: boolean): void;
  commitAsIKCue(side: Side, options?: { palmBinding?: boolean; basisAnchor?: string }): boolean;
}
const sides = ["left", "right"] as const;
const effector = (side: Side) => side === "left" ? "hand_l" : "hand_r";
const noOwner = (): IKOwnership => ({ owner: null, weight: 0, suspendedBones: new Set() });

/** One immutable FK snapshot and ownership decision for all manipulators in a gesture. */
export function createLimbTransactionController(host: LimbTransactionHost): LimbTransactionController {
  let focus: Side | null = null, handFocus: Side | null = null, fingers = false;
  // decisions: Auto-Clavicle defaults OFF; authoring must explicitly opt into shoulder FK.
  let autoClavicle = false, creating = false, transaction: Transaction | undefined;
  const recent = new Map<Side, Transaction>(), listeners = new Set<() => void>();
  const notify = () => { for (const listener of listeners) listener(); };
  function owners(context: LimbContext): Record<Side, IKOwnership> {
    return Object.fromEntries(sides.map(side => [side,
      resolveIKOwner(context.sources, context.own, effector(side), host.activeCue(), context.host)])) as Record<Side, IKOwnership>;
  }
  function handles(b: BaselineSnapshot, context: LimbContext | undefined, ownership: Record<Side, IKOwnership>, allFingers = false): LimbHandle[] {
    const out: LimbHandle[] = [];
    for (const side of sides) {
      const upper = b.bones[side + "UpperArm"], lower = b.bones[side + "LowerArm"], hand = b.bones[side + "Hand"];
      const owner = ownership[side].owner, sample = context && owner ? ownerSample(context, owner) : undefined;
      const wrist = sample?.point ?? hand?.worldPosition ?? [0, 0, 0];
      const elbow = sample?.pole ?? lower?.worldPosition;
      const index = sample?.palmIndex ?? b.bones[side + "IndexProximal"]?.worldPosition;
      const little = sample?.palmLittle ?? b.bones[side + "LittleProximal"]?.worldPosition;
      const palm = index && little ? scale(add(index, little), .5) : wrist;
      // Palm Points can override the sampled fallback rot; display and gesture deltas
      // share the evaluated physical hand frame. Cue-space rotation stays in tx.samples.
      const rotation = hand?.worldRotation;
      const base = { side, owner: owner ? "cue" as const : "transient" as const,
        ...(owner ? { ownerLabel: host.ownerLabel(owner) } : {}),
        physicalWrist: hand?.worldPosition, suspended: ownership[side].weight > 0, available: !!(upper && lower && hand), elbow: lower?.worldPosition, shoulder: upper?.worldPosition };
      for (const kind of ["wrist", "elbow", "swivel", "palm"] as const) {
        out.push({ ...base, id: `${kind}:${side}`, kind, position: kind === "elbow" ? elbow ?? wrist : kind === "palm" ? palm : wrist, rotation });
      }
      if (!allFingers && (handFocus !== side || !fingers)) continue;
      for (const finger of FINGERS) {
        const names = fingerBones(side, finger), distal = b.bones[names[2]], offset = b.tipOffsets[names[2]];
        const retarget = finger === "index" && owner?.tip === "index";
        const available = fingerIKAvailable(b, side, finger);
        out.push({ id: `tip:${side}:${finger}`, kind: "fingertip", side, finger,
          position: retarget && sample ? sample.point : distal && offset
            ? add(distal.worldPosition, rotate(offset, distal.worldRotation)) : hand?.worldPosition ?? [0, 0, 0],
          owner: retarget ? "cue" : "transient", ...(retarget && owner ? { ownerLabel: host.ownerLabel(owner) } : {}),
          available, suspended: retarget && ownership[side].weight > 0 });
      }
    }
    return out;
  }
  function state(): LimbState {
    const context = host.context(), ownership = context ? owners(context) : { left: noOwner(), right: noOwner() };
    const baseline = context ? captureBaseline(context.baseline) : { bones: {}, tipOffsets: {}, hands: {}, vrm0: false };
    const retargeting = transaction && [...transaction.routes.values()].some(route => route.kind === "retarget");
    return { focus, handFocus, fingers, autoClavicle,
      autoClavicleApplicable: !creating && !retargeting && host.activeCue()?.opcode !== "ik",
      handles: handles(baseline, context, ownership),
      suspendedBones: context ? suspendedBones(ikWeights(context.sources, context.host)) : new Set() };
  }
  function begin(id: LimbHandleId): boolean {
    if (!host.writable()) return false;
    if (id.startsWith("tip:") && (!fingers || id.split(":")[1] !== handFocus)) return false;
    if (!transaction) {
      const context = host.context(), document = host.document();
      if (!context || !document) return false;
      const baseline = captureBaseline(context.baseline), ownership = owners(context);
      const initial = handles(baseline, context, ownership, true);
      if (!initial.some(h => h.id === id && h.available)) return false;
      const samples: Partial<Record<Side, IKTarget>> = {}, transforms = {} as Transaction["transforms"];
      for (const side of sides) {
        const owner = ownership[side].owner;
        const step = owner ? document.steps[owner.stepIndex] : undefined;
        const opts = step ? stepOptions(step)?.value : undefined;
        samples[side] = owner ? structuredClone(ownerSample(context, owner)) : undefined;
        transforms[side] = Object.fromEntries(Object.entries({ target: step?.[2], pole: opts?.pole,
          palmIndex: opts?.palm_index, palmLittle: opts?.palm_little }).map(([name, point]) =>
          [name, point === undefined ? undefined : structuredClone(pointTransform(context, point))]));
      }
      transaction = { context, baseline, document, retargeted: document, preview: document, snapshot: host.snapshot(), samples, transforms,
        basis: structuredClone(resolvedPointBasis(context)),
        scope: host.scope(), time: host.time(), handles: initial, owners: ownership,
        routes: new Map(), targets: new Map(), solution: solveManipulators(baseline, [], { autoClavicle }) };
      host.beginEdit();
    }
    const handle = transaction.handles.find(h => h.id === id && h.available);
    if (!handle || transaction.scope !== host.scope() || transaction.time !== host.time()) return false;
    if (!transaction.routes.has(id)) transaction.routes.set(id, routeIKGesture(transaction.owners[handle.side],
      handle.kind === "fingertip" ? handle.finger === "index" ? "index-fingertip" : "fingertip" : "ik-handle"));
    focus = handle.side;
    if (handle.kind === "palm" || handle.kind === "fingertip") handFocus = handle.side;
    notify(); return true;
  }
  function move(id: LimbHandleId, target: LimbTarget) {
    const tx = transaction;
    if (!tx || !tx.routes.has(id)) return;
    if (tx.scope !== host.scope() || tx.time !== host.time() || !host.writable()) { end(false); return; }
    if (target.position && (target.position.length !== 3 || !target.position.every(Number.isFinite)) ||
        target.rotation && (target.rotation.length !== 4 || !target.rotation.every(Number.isFinite) || Math.hypot(...target.rotation) < 1e-12) ||
        target.angle !== undefined && !Number.isFinite(target.angle)) return;
    tx.targets.set(id, { ...tx.targets.get(id), ...structuredClone(target) });
    const manipulators: Manipulator[] = [];
    for (const [key, value] of tx.targets) {
      const handle = tx.handles.find(h => h.id === key)!;
      if (tx.routes.get(key)?.kind === "retarget") continue;
      const side = handle.side;
      if (handle.kind === "wrist" && value.position) manipulators.push({ kind: "wrist", side, position: value.position });
      if (handle.kind === "elbow" && value.position) manipulators.push({ kind: "elbow", side, position: value.position });
      if (handle.kind === "swivel" && value.angle !== undefined) manipulators.push({ kind: "swivel", side, angle: value.angle });
      if (handle.kind === "palm") {
        if (value.rotation) manipulators.push({ kind: "palm", side, rotation: value.rotation });
        if (value.position) manipulators.push({ kind: "wrist", side,
          position: add(tx.baseline.bones[side + "Hand"]!.worldPosition, sub(value.position, handle.position)) });
      }
      if (handle.kind === "fingertip" && value.position) manipulators.push({ kind: "fingertip", side, finger: handle.finger!, position: value.position });
    }
    // Seeding from the last accepted frame keeps redundant finger DOFs on one branch.
    const solution = solveManipulators(tx.baseline, manipulators, { autoClavicle, seed: tx.solution.rotations });
    try {
      // Retarget first: FK insertion may shift the captured owner step indices.
      let next = tx.document;
      for (const side of sides) next = retarget(tx, side, next);
      const retargeted = next;
      next = commitFK(retargeted, tx.time, tx.baseline, solution.rotations);
      if (host.preview(next)) { tx.retargeted = retargeted; tx.preview = next; tx.solution = solution; }
    } catch { /* A readonly expression or an unresolved Point keeps the last valid preview. */ }
    notify();
  }
  function retarget(tx: Transaction, side: Side, document: ClipV2Document): ClipV2Document {
    const owner = tx.owners[side].owner;
    if (!owner) return document;
    const sample = tx.samples[side];
    if (!sample) return document;
    const edits: { -readonly [K in keyof IKRetarget]: IKRetarget[K] } = {};
    const original = tx.document.steps[owner.stepIndex]!, options = stepOptions(original)?.value ?? {};
    const pointEdit = (field: string, from: Vec3, to: Vec3): PointEdit => ({ delta: sub(to, from), transform: tx.transforms[side][field] });
    const hand = tx.baseline.bones[side + "Hand"]!, upper = tx.baseline.bones[side + "UpperArm"]!;
    const pole = sample.pole ?? tx.baseline.bones[side + "LowerArm"]!.worldPosition;
    let desiredPole: Vec3 | undefined;
    for (const [id, target] of [...tx.targets].sort(([a], [b]) => a.localeCompare(b, "en"))) {
      if (tx.routes.get(id)?.kind !== "retarget") continue;
      const handle = tx.handles.find(h => h.id === id)!;
      if (handle.side !== side) continue;
      if ((handle.kind === "wrist" || handle.kind === "fingertip" || handle.kind === "palm") && target.position) {
        edits.target = pointEdit("target", sample.point, handle.kind === "palm"
          ? add(sample.point, sub(target.position, handle.position)) : target.position);
      }
      if (handle.kind === "elbow" && target.position) desiredPole = target.position;
      if (handle.kind === "swivel" && target.angle !== undefined) {
        desiredPole = add(upper.worldPosition, rotate(sub(pole, upper.worldPosition),
          axisAngle(unit(sub(sample.point, upper.worldPosition)), target.angle)));
      }
      if (handle.kind === "palm" && target.rotation) {
        // Without a sampled rotation playback has no cue base; introducing rot is absolute.
        const orientation = sample.rotation ?? IDENTITY;
        edits.rotation = { desired: cueHandRotation(target.rotation, tx.baseline.vrm0), orientation,
          ...(!sample.rotation && !sample.palmIndex && !sample.palmLittle &&
            (options.solver === undefined || options.solver === "two_bone") && options.tip !== "index"
            ? { twistRef: cueHandRotation(hand.worldRotation, tx.baseline.vrm0) } : {}),
        };
        if (sample.palmIndex && sample.palmLittle) {
          const delta = multiply(target.rotation, inverse(handle.rotation ?? hand.worldRotation));
          edits.palmIndex = pointEdit("palmIndex", sample.palmIndex, add(sample.point, rotate(sub(sample.palmIndex, sample.point), delta)));
          edits.palmLittle = pointEdit("palmLittle", sample.palmLittle, add(sample.point, rotate(sub(sample.palmLittle, sample.point), delta)));
        }
      }
    }
    if (edits.target && sample.palmIndex && sample.palmLittle) {
      for (const [field, from] of [["palmIndex", sample.palmIndex], ["palmLittle", sample.palmLittle]] as const) {
        const prior = edits[field]?.delta ?? [0, 0, 0];
        edits[field] = pointEdit(field, from, add(from, add(prior, edits.target.delta)));
      }
    }
    if (desiredPole) {
      let authoredPole = options.pole;
      if (!authoredPole) {
        const basis = tx.basis;
        if (!basis) return document;
        authoredPole = pointInBasis(pole, basis);
        const step = document.steps[owner.stepIndex]!.slice(), opts = stepOptions(step);
        if (opts) step[opts.index] = { ...opts.value, pole: authoredPole }; else step.push({ pole: authoredPole });
        document = replaceStep(document, owner.stepIndex, step);
      }
      edits.pole = { delta: sub(desiredPole, pole), transform: options.pole ? tx.transforms[side].pole : tx.basis };
    }
    return Object.keys(edits).length ? retargetIKCue(document, owner.stepIndex, edits) : document;
  }
  function end(commit: boolean) {
    const tx = transaction;
    if (!tx) return;
    transaction = undefined;
    const sameScope = tx.scope === host.scope() && tx.time === host.time();
    if ((!commit || !sameScope) && sameScope) host.restore(tx.snapshot);
    host.endEdit(commit && sameScope && JSON.stringify(tx.preview) !== JSON.stringify(tx.document));
    if (commit && sameScope) for (const side of sides) {
      if (tx.solution.arms[side]) recent.set(side, tx);
    }
    notify();
  }
  function semanticCommit(side: Side, options: { palmBinding?: boolean; basisAnchor?: string } = {}): boolean {
    if (transaction || !host.writable()) return false;
    const context = host.context(), current = host.document();
    if (!context || !current) return false;
    const previous = recent.get(side);
    const valid = previous && previous.scope === host.scope() && previous.time === host.time()
      && JSON.stringify(previous.preview) === JSON.stringify(current);
    const baseline = valid ? previous.baseline : captureBaseline(context.baseline);
    const hand = baseline.bones[side + "Hand"];
    if (!hand) return false;
    const solution = valid ? previous.solution : solveManipulators(baseline, [{ kind: "wrist", side, position: hand.worldPosition }], { autoClavicle: false });
    const arm = solution.arms[side], basis = resolvedPointBasis(context, options.basisAnchor);
    if (!arm || !basis) return false;
    const encode = (position: Vec3) => pointInBasis(position, basis);
    const palmPoint = (finger: "Index" | "Little") => {
      const bone = baseline.bones[side + finger + "Proximal"];
      return bone && encode(add(arm.wrist, rotate(rotate(sub(bone.worldPosition, hand.worldPosition), inverse(hand.worldRotation)), arm.handRotation)));
    };
    const index = options.palmBinding ? palmPoint("Index") : undefined;
    const little = options.palmBinding ? palmPoint("Little") : undefined;
    if (options.palmBinding && (!index || !little)) return false;
    let next: ClipV2Document;
    try {
      next = commitAsIKCue(valid ? previous.retargeted : current, host.time(), baseline, solution, side,
        { point: encode, ...(options.palmBinding ? { palm: { index, little } } : {}) });
    } catch { return false; }
    creating = true; notify();
    host.beginEdit();
    let ok = false;
    try { ok = host.preview(next); } finally { host.endEdit(ok); creating = false; }
    if (ok) recent.delete(side);
    notify(); return ok;
  }
  return {
    state, begin, move, end, commitAsIKCue: semanticCommit,
    focus(side) { focus = side; notify(); },
    handFocus(side) { handFocus = side; focus = side; notify(); },
    setFingers(on) { fingers = on; notify(); },
    setAutoClavicle(on) { autoClavicle = on; notify(); },
    subscribe(listener) { listeners.add(listener); return () => { listeners.delete(listener); }; },
  };
}
