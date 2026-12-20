import { isPin } from "./compile.ts";
import type { Cue, Effector, Reflex, ReflexState, Solver, Tip } from "./compile.ts";
import { add, clamp, ease, eulerXYZ, IDENTITY, inverse, lerp, mixVec, multiply, rotate, scale, slerp, sub, ZERO } from "./math.ts";
import type { Quat, Vec3 } from "./math.ts";
import { anchorName } from "./value.ts";
import { poseBoundary } from "./stage-plan.ts";
import type { AnchorFrame, ValueFrame, ValueProgram } from "./value.ts";

export interface Transform { position: Vec3; rotation: Quat }

export type Pose =
  | { kind: "bone"; name: string; rotation: Quat }
  | { kind: "hips"; position: Vec3; relative: boolean; rotation?: Quat };

export interface IKTarget {
  kind: "ik";
  effector: Effector;
  point: Vec3;
  rotation?: Quat;
  /** Cue-world reference orientation; absent retains absolute sharing. */
  twistRef?: Quat;
  pole?: Vec3;
  palmIndex?: Vec3;
  palmLittle?: Vec3;
  split: number;
  tip: Tip;
  solver: Solver;
  avoid: boolean;
  pinned?: boolean;
  blendFrom?: IKTarget;
  blendAlpha?: number;
}

export interface PropTarget {
  authoredTransform?: boolean;
  kind: "prop";
  name: string;
  transform: Transform;
  visible: boolean;
  phoneGazeWeight: number;
  socket?: string;
}

export type EyeTarget =
  | { kind: "look"; point: Vec3 }
  | { kind: "look"; yaw: number; pitch: number };

export type Channel = (Pose | IKTarget | PropTarget | EyeTarget
  | { kind: "expr"; name: string; amount: number }
  | { kind: "reflex"; channel: Reflex; state: ReflexState }) & { weight: number };

export interface CaptureInputs {
  captureRevision?(): number;
  captureIK?(effector: Effector, cueTime: number, frame?: ValueFrame): (IKTarget & { weight: number }) | undefined;
  capturePin?(effector: Effector, cueTime: number, anchor: string, tip: Tip, frame?: ValueFrame): { effector: Transform; anchor: AnchorFrame } | undefined;
  captureEffector?(effector: Effector, cueTime: number): Transform | undefined;
  captureProp?(name: string, cueTime: number): Transform | undefined;
  capturePropRest?(name: string, cueTime: number): Transform | null | undefined;
  camera?(): Vec3 | undefined;
}

export interface TrackMemory {
  captureRevision?: number;
  captureTime?: number;
  cue?: Cue;
  last?: Channel;
  from?: Channel;
  fromIKPoint?: Vec3;
  fromIKPalmIndex?: Vec3;
  fromIKPalmLittle?: Vec3;
  fromIKPole?: Vec3;
  pin?: Transform;
  propRest?: Transform;
  propFade?: PropFade;
}

export interface TrackSample {
  cue: Cue;
  previous?: Cue;
  releaseFrom?: Pick<TrackSample, "cue" | "previous" | "fraction" | "frame" | "totalAtCue">;
  fraction: number;
  totalAtCue: number;
  blendWeight: number;
  maskWeight: number;
  frame: ValueFrame;
  memory: TrackMemory;
}

function scalar(program: ValueProgram | undefined, frame: ValueFrame, fallback: number): number | undefined {
  return program ? program.eval(frame) as number | undefined : fallback;
}

function vector(program: ValueProgram | undefined, frame: ValueFrame, fallback?: Vec3): Vec3 | undefined {
  return program ? program.eval(frame) as Vec3 | undefined : fallback;
}

function aimRotation(origin: Vec3, target: Vec3): Quat {
  const [x, y, z] = sub(target, origin);
  const degree = 180 / Math.PI;
  const yaw = Math.atan2(x, z) * degree;
  const pitch = -Math.atan2(y, Math.hypot(x, z)) * degree;
  return multiply(eulerXYZ([0, yaw, 0]), eulerXYZ([pitch, 0, 0]));
}

function orientation(
  cue: Cue,
  point: Vec3,
  frame: ValueFrame,
  base?: Quat,
): Quat | undefined | null {
  const aimed = vector(cue.aim, frame);
  const angles = vector(cue.rotation, frame);
  if ((cue.aim && !aimed) || (cue.rotation && !angles)) return null;
  if (cue.rotOf) {
    const anchor = frame.inputs.anchor(anchorName({ name: cue.rotOf }, frame.mirrorIK));
    if (!anchor) return null;
    base = anchor.rotation;
  }
  if (aimed) base = aimRotation(point, aimed);
  return angles ? multiply(base ?? IDENTITY, eulerXYZ(angles)) : base;
}

function shift(point: Vec3, cue: Cue, frame: ValueFrame, rotation = IDENTITY): Vec3 | undefined {
  const offset = vector(cue.offset, frame, ZERO);
  return offset && add(point, rotate(offset, rotation));
}

function pinPoint(cue: Extract<Cue, { kind: "ik" }>, effector: Effector, frame: ValueFrame, host: CaptureInputs, memory: TrackMemory, time: number): Transform | undefined {
  const name = cue.target === "pin" ? "hips" : isPin(cue.target) ? anchorName({ name: cue.target.anchor }, frame.mirrorIK) : "";
  const anchor = frame.inputs.anchor(name);
  if (!anchor) return undefined;
  if (!memory.pin) {
    const entry = host.capturePin?.(effector, (frame.timelineOffset ?? 0) + time / (frame.timelineRate ?? 1), name, cue.tip, frame);
    const captured = entry?.effector ?? host.captureEffector?.(effector, time);
    const at = entry?.anchor ?? anchor;
    const size = at.relativeScale ?? 1;
    if (!captured || !(size > 0)) return undefined;
    const unrotate = inverse(at.rotation);
    memory.pin = {
      position: scale(rotate(sub(captured.position, at.position), unrotate), 1 / size),
      rotation: multiply(unrotate, captured.rotation),
    };
  }
  return {
    position: add(anchor.position, rotate(scale(memory.pin.position, anchor.relativeScale ?? 1), anchor.rotation)),
    rotation: multiply(anchor.rotation, memory.pin.rotation),
  };
}

function evaluate(
  cue: Cue,
  frame: ValueFrame,
  host: CaptureInputs,
  memory: TrackMemory,
  time: number,
  effectiveEffector?: Effector,
): Channel | undefined {
  const rawWeight = scalar(cue.weight, frame, 1);
  if (rawWeight === undefined) return undefined;
  const weight = clamp(rawWeight);
  switch (cue.kind) {
    case "bone": {
      const angles = vector(cue.angles, frame);
      return angles && { kind: "bone", name: cue.name, rotation: eulerXYZ(angles), weight };
    }
    case "hips": {
      const target = vector(cue.position, frame);
      if (!target) return undefined;
      const position = shift(target, cue, frame, frame.inputs.anchor("hips")?.rotation);
      const rotation = orientation(cue, target, frame);
      return position && rotation !== null
        ? { kind: "hips", position, relative: cue.relative, rotation, weight } : undefined;
    }
    case "ik": {
      const effector = effectiveEffector ?? cue.effector;
      const pin = isPin(cue.target);
      const pinned = pin ? pinPoint(cue, effector, frame, host, memory, time) : undefined;
      const target = pin ? pinned?.position : vector(cue.target as ValueProgram, frame);
      const split = scalar(cue.split, frame, 0.5);
      const pole = vector(cue.pole, frame);
      const palmIndex = vector(cue.palmIndex, frame);
      const palmLittle = vector(cue.palmLittle, frame);
      if (!target || split === undefined || (cue.pole && !pole)) return undefined;
      const reference = isPin(cue.target) ? undefined : cue.target.anchors[0];
      const basis = reference ? frame.inputs.anchor(anchorName(reference, frame.mirrorIK))?.rotation : pinned?.rotation;
      const point = shift(target, cue, frame, basis);
      const rotation = orientation(cue, target, frame, pinned?.rotation);
      const twistAngles = vector(cue.twistRef, frame);
      return point && rotation !== null && (!cue.twistRef || twistAngles) ? {
        kind: "ik", effector, point, rotation, twistRef: twistAngles && eulerXYZ(twistAngles), pole, split: clamp(split),
        palmIndex: palmIndex && palmLittle ? palmIndex : undefined,
        palmLittle: palmIndex && palmLittle ? palmLittle : undefined,
        tip: cue.tip, solver: cue.solver, avoid: cue.avoid, pinned: pin || undefined, weight,
      } : undefined;
    }
    case "ik_off": return undefined;
    case "prop": {
      let transform: Transform | undefined;
      let socket: string | undefined;
      const placement = cue.placement;
      if (placement.kind === "attach") {
        socket = placement.socket;
        const anchor = frame.inputs.anchor(socket);
        const local = vector(placement.position, frame, ZERO);
        if (anchor && local) transform = { position: add(anchor.position, rotate(local, anchor.rotation)), rotation: anchor.rotation };
      } else if (placement.kind === "world") {
        const point = vector(placement.point, frame);
        if (point) transform = { position: point, rotation: IDENTITY };
      } else {
        transform = memory.from?.kind === "prop" ? memory.from.transform
          : (memory.propRest ??= host.capturePropRest?.(cue.name, time) ?? host.captureProp?.(cue.name, time));
      }
      if (!transform) return undefined;
      const position = shift(transform.position, cue, frame, transform.rotation);
      const rotation = orientation(cue, transform.position, frame, transform.rotation);
      return position && rotation ? {
        kind: "prop", name: cue.name, socket, authoredTransform: cue.authoredTransform ?? false, transform: { position, rotation },
        visible: cue.show ?? false, phoneGazeWeight: cue.show ? 1 : 0, weight,
      } : undefined;
    }
    case "look": {
      if (cue.target !== "camera" && "yaw" in cue.target) {
        const yaw = scalar(cue.target.yaw, frame, 0);
        const pitch = scalar(cue.target.pitch, frame, 0);
        return yaw !== undefined && pitch !== undefined ? { kind: "look", yaw, pitch, weight } : undefined;
      }
      const point = cue.target === "camera" ? host.camera?.() : vector(cue.target, frame);
      return point && { kind: "look", point, weight };
    }
    case "expr": {
      const amount = scalar(cue.amount, frame, 0);
      return amount === undefined ? undefined : { kind: "expr", name: cue.name, amount: clamp(amount), weight };
    }
    case "reflex": return { kind: "reflex", channel: cue.channel, state: cue.state, weight };
  }
}

export function samplePreviousProp(track: TrackSample, host: CaptureInputs): PropTarget | undefined {
  if (track.previous?.kind !== "prop") return undefined;
  const frame = { ...track.frame, total: track.totalAtCue, scrub: true };
  const sample = evaluate(track.previous, frame, host, {}, track.totalAtCue);
  return sample?.kind === "prop" && finiteChannel(sample) ? sample : undefined;
}

function interpolatePoint(cue: Cue, a: Vec3, b: Vec3, u: number, frame: ValueFrame): Vec3 | undefined {
  const arc = vector(cue.arc, frame);
  const via = vector(cue.via, frame);
  if (cue.arc && !arc || cue.via && !via) return undefined;
  if (via) return mixVec(mixVec(a, via, u), mixVec(via, b, u), u);
  const point = mixVec(a, b, u);
  return arc ? add(point, scale(arc, 4 * u * (1 - u))) : point;
}

function rotationBetween(a: Quat | undefined, b: Quat | undefined, u: number): Quat | undefined {
  return a && b ? slerp(a, b, u) : b ?? a;
}

function transition(cue: Cue, a: Channel | undefined, b: Channel, u: number, frame: ValueFrame): Channel | undefined {
  if (u === 1 || !a) return b;
  // This also covers priorIK reconstruction and IK-off release sampling.
  if (cue.kind === "ik" && (cue.palmIndex || cue.palmLittle) && a.kind === "ik" && b.kind === "ik"
      && (!b.palmIndex || !b.palmLittle)) a = withoutPalm(a);
  if (a.kind === "bone" && b.kind === "bone") return { ...b, rotation: slerp(a.rotation, b.rotation, u) };
  if (a.kind === "hips" && b.kind === "hips") {
    if (a.relative !== b.relative) return b;
    const position = interpolatePoint(cue, a.position, b.position, u, frame);
    return position && { ...b, position, rotation: rotationBetween(a.rotation, b.rotation, u) };
  }
  if (a.kind === "expr" && b.kind === "expr") return { ...b, amount: clamp(lerp(a.amount, b.amount, u)) };
  const weight = clamp(lerp(a.weight, b.weight, u));
  if (a.kind === "ik" && b.kind === "ik") {
    if (b.effector !== "head" && (a.solver !== b.solver || a.tip !== b.tip || a.twistRef || b.twistRef || a.blendFrom)) {
      if (u <= 0) return { ...a, weight };
      if (u < 1) return { ...b, weight, blendFrom: a, blendAlpha: clamp(u) };
      return { ...b, weight };
    }
    const point = interpolatePoint(cue, a.point, b.point, u, frame);
    return point && {
      ...b, point, weight, rotation: rotationBetween(a.rotation, b.rotation, u),
      pole: a.pole && b.pole ? mixVec(a.pole, b.pole, u) : b.pole ?? a.pole,
      palmIndex: a.palmIndex && b.palmIndex ? mixVec(a.palmIndex, b.palmIndex, u) : b.palmIndex ?? a.palmIndex,
      palmLittle: a.palmLittle && b.palmLittle ? mixVec(a.palmLittle, b.palmLittle, u) : b.palmLittle ?? a.palmLittle,
      split: clamp(lerp(a.split, b.split, u)),
    };
  }
  if (a.kind === "prop" && b.kind === "prop") {
    const position = interpolatePoint(cue, a.transform.position, b.transform.position, u, frame);
    return position && {
      ...b, weight, authoredTransform: !!b.socket && !!(a.authoredTransform || b.authoredTransform),
      visible: a.visible || b.visible, phoneGazeWeight: clamp(lerp(a.phoneGazeWeight, b.phoneGazeWeight, u)), transform: {
        position, rotation: slerp(a.transform.rotation, b.transform.rotation, u),
      },
    };
  }
  if (a.kind === "look" && b.kind === "look") {
    if ("point" in a && "point" in b) return { ...b, weight, point: mixVec(a.point, b.point, u) };
    if ("yaw" in a && "yaw" in b) return { ...b, weight, yaw: lerp(a.yaw, b.yaw, u), pitch: lerp(a.pitch, b.pitch, u) };
  }
  return { ...b, weight };
}

function finiteChannel(channel: Channel | undefined): channel is Channel {
  if (!channel || !Number.isFinite(channel.weight)) return false;
  const valid = (values?: readonly number[]) => !values || values.every(Number.isFinite);
  switch (channel.kind) {
    case "bone": return valid(channel.rotation);
    case "hips": return valid(channel.position) && valid(channel.rotation);
    case "ik": return valid(channel.point) && valid(channel.rotation) && valid(channel.twistRef) && valid(channel.pole)
      && valid(channel.palmIndex) && valid(channel.palmLittle) && Number.isFinite(channel.split);
    case "prop": return valid(channel.transform.position) && valid(channel.transform.rotation)
      && Number.isFinite(channel.phoneGazeWeight);
    case "look": return "point" in channel ? valid(channel.point) : valid([channel.yaw, channel.pitch]);
    case "expr": return Number.isFinite(channel.amount);
    case "reflex": return true;
  }
}

function priorIK(cue: Cue, frame: ValueFrame, host: CaptureInputs, time: number, effector?: Effector): Channel | undefined {
  const b = evaluate(cue, frame, host, {}, time, effector);
  const fraction = cue.duration > 0 ? clamp((frame.total - time) * 1000 / cue.duration) : 1;
  if (fraction >= 1) return b;
  const priorTime = time - (cue.tick - (cue.prior?.tick ?? cue.tick)) / 1000;
  const a = cue.prior && priorIK(cue.prior, { ...frame, total: time }, host, priorTime, effector);
  const u = ease(fraction, cue.ease);
  if (cue.kind === "ik_off") return a?.kind === "ik" ? { ...a, weight: a.weight * (1 - clamp(u)) } : undefined;
  return b && transition(cue, a, b, u, frame);
}

interface PropFade { phoneGazeWeight: number; visible: boolean }

// Eased gaze weight and visibility of a prop cue interrupted at atTick.
// The fold is purely numeric over show flags along the interrupted chain:
// each still-running link lerps (clamped, like transition()) toward its
// own endpoint at ease(elapsed/dur), and visibility ORs along the chain
// like transition(). The walk stops at the first completed link, so cold
// scrub folds only the interrupted segment -- never full clip history and
// never by re-evaluating ancestors, whose transforms a detach link may
// not even have without a rest host, while its numeric contribution
// still counts.
function propFadeAt(head: Cue, atTick: number): PropFade {
  const chain: { show: boolean; u: number }[] = [];
  let cue: Cue | undefined = head;
  let tick = atTick;
  let base = false;
  while (cue?.kind === "prop") {
    if (!cue.prior || cue.prior.kind !== "prop" || cue.duration <= 0 || tick - cue.tick >= cue.duration) {
      base = cue.show ?? false;
      break;
    }
    chain.push({ show: cue.show ?? false, u: ease(clamp((tick - cue.tick) / cue.duration), cue.ease) });
    tick = cue.tick;
    cue = cue.prior;
  }
  let phoneGazeWeight = base ? 1 : 0;
  let visible = base;
  for (let i = chain.length - 1; i >= 0; --i) {
    const link = chain[i]!;
    phoneGazeWeight = clamp(lerp(phoneGazeWeight, link.show ? 1 : 0, link.u));
    visible = visible || link.show;
  }
  return { phoneGazeWeight, visible };
}

function withoutPalm<T extends IKTarget>(target: T): T {
  if (!target.palmIndex && !target.palmLittle && !target.blendFrom) return target;
  return { ...target, palmIndex: undefined, palmLittle: undefined,
    ...(target.blendFrom ? { blendFrom: withoutPalm(target.blendFrom) } : {}) };
}

function sharedAnchor(a: ValueProgram | undefined, b: ValueProgram | undefined, frame: ValueFrame): boolean {
  return !!a?.anchors.some(first => b?.anchors.some(second =>
    anchorName(first, frame.mirrorIK) === anchorName(second, frame.mirrorIK)));
}

function displacedPoint(point: Vec3 | undefined, program: ValueProgram | undefined, start: Vec3 | undefined, frame: ValueFrame): Vec3 | undefined {
  if (!point || !start) return point;
  const live = vector(program, frame);
  return live ? add(point, sub(live, start)) : point;
}

export function sampleTrack(track: TrackSample, host: CaptureInputs, effector?: Effector, mirrorIK?: boolean, omitPalm = false): Channel | undefined {
  const { cue, previous, memory, totalAtCue } = track;
  const frame = mirrorIK ? { ...track.frame, mirrorIK } : track.frame;
  const revision = host.captureRevision?.();
  let propFade: PropFade | undefined;
  if (memory.cue !== cue) memory.propFade = undefined;
  if (memory.cue !== cue || frame.scrub || (cue.kind === "ik" || cue.kind === "ik_off") &&
      (memory.captureRevision !== revision || memory.captureTime !== totalAtCue)) {
    memory.captureRevision = revision;
    // The same cue can enter again after a loop with no intervening IK write.
    // Each live entry captures its actual boundary rather than a prior cycle.
    memory.captureTime = totalAtCue;
    const priorFrame = { ...frame, scrub: true, total: totalAtCue };
    const boundary = track.releaseFrom;
    if (boundary) {
      const prior = mirrorIK ? { ...boundary.frame, mirrorIK } : boundary.frame;
      if (boundary.cue.kind === "ik" || boundary.cue.kind === "ik_off") {
        memory.from = priorIK(boundary.cue, prior, host, boundary.totalAtCue, effector);
      } else {
        const start = boundary.previous && evaluate(boundary.previous, prior, host, {}, prior.total, effector);
        const u = boundary.fraction >= 1 ? 1 : ease(boundary.fraction, boundary.cue.ease);
        const target = evaluate(boundary.cue, prior, host, { from: start }, prior.total, effector);
        memory.from = target && transition(boundary.cue, start, target, u, prior);
      }
      if (!finiteChannel(memory.from)) memory.from = frame.scrub ? undefined : memory.last;
      if (boundary.cue.kind === "prop") {
        propFade = propFadeAt(boundary.cue, boundary.cue.tick + boundary.fraction * boundary.cue.duration);
        if (memory.from?.kind !== "prop") memory.propFade = propFade;
        if (memory.from?.kind === "prop") memory.from = { ...memory.from, phoneGazeWeight: propFade.phoneGazeWeight, visible: propFade.visible };
      }
    } else {
      memory.from = (cue.kind === "ik" || cue.kind === "ik_off") && previous && poseBoundary(cue, previous)
        ? host.captureIK?.(effector ?? cue.effector,
          (frame.timelineOffset ?? 0) + totalAtCue / (frame.timelineRate ?? 1), frame)
          ?? priorIK(previous, priorFrame, host, totalAtCue - (cue.tick - previous.tick) / 1000, effector)
        : (frame.scrub ? undefined : memory.last)
          ?? (previous && evaluate(previous, priorFrame, host, {}, totalAtCue, effector));
      if (cue.kind === "prop" && previous?.kind === "prop") {
        propFade = propFadeAt(previous, cue.tick);
        if (memory.from?.kind !== "prop") memory.propFade = propFade;
        if (memory.from?.kind === "prop") memory.from = { ...memory.from, phoneGazeWeight: propFade.phoneGazeWeight, visible: propFade.visible };
      }
    }
    memory.cue = cue;
    memory.pin = undefined;
    memory.propRest = undefined;
    // Keep the captured interruption pose, but move its origin with a shared
    // live target anchor. Freezing the world point makes a long overlap lag
    // behind a moving prop. Unrelated anchors retain ordinary pose blending.
    memory.fromIKPoint = cue.kind === "ik" && previous?.kind === "ik" && !track.releaseFrom
      && cue.solver === previous.solver && cue.tip === previous.tip
      && !isPin(cue.target) && !isPin(previous.target)
      && sharedAnchor(cue.target, previous.target, frame)
      // A changed palm reference keeps the entire captured frame on ordinary
      // interpolation; compensating only the wrist would shear the palm.
      && (!(cue.palmIndex || previous.palmIndex) || sharedAnchor(cue.palmIndex, previous.palmIndex, frame))
      && (!(cue.palmLittle || previous.palmLittle) || sharedAnchor(cue.palmLittle, previous.palmLittle, frame))
      ? vector(cue.target, frame) : undefined;
    memory.fromIKPalmIndex = memory.fromIKPoint && cue.kind === "ik" ? vector(cue.palmIndex, frame) : undefined;
    memory.fromIKPalmLittle = memory.fromIKPoint && cue.kind === "ik" ? vector(cue.palmLittle, frame) : undefined;
    memory.fromIKPole = memory.fromIKPoint && cue.kind === "ik" && previous?.kind === "ik"
      && sharedAnchor(cue.pole, previous.pole, frame) ? vector(cue.pole, frame) : undefined;
  }
  const u = track.fraction >= 1 ? 1 : ease(track.fraction, cue.ease);
  let next: Channel | undefined;
  if (cue.kind === "ik_off") {
    if (memory.from?.kind === "ik") next = { ...memory.from, weight: memory.from.weight * (1 - clamp(u)) };
  } else {
    const target = evaluate(cue, frame, host, memory, totalAtCue, effector);
    let from = memory.from;
    // A detach predecessor without a rest host evaluates to nothing on a
    // cold entry; start from the target transform carrying the folded
    // numeric fade instead of snapping to the target endpoint.
    const fallbackPropFade = propFade ?? memory.propFade;
    if (target?.kind === "prop" && from?.kind !== "prop" && fallbackPropFade) {
      from = { ...target, phoneGazeWeight: fallbackPropFade.phoneGazeWeight, visible: fallbackPropFade.visible };
    }
    if (target?.kind === "ik" && from?.kind === "ik" && memory.fromIKPoint && !from.blendFrom) {
      if (cue.kind === "ik" && !isPin(cue.target)) from = {
        ...from,
        point: displacedPoint(from.point, cue.target, memory.fromIKPoint, frame)!,
        palmIndex: displacedPoint(from.palmIndex, cue.palmIndex, memory.fromIKPalmIndex, frame),
        palmLittle: displacedPoint(from.palmLittle, cue.palmLittle, memory.fromIKPalmLittle, frame),
        pole: displacedPoint(from.pole, cue.pole, memory.fromIKPole, frame),
      };
    }
    if (target) next = transition(cue, from, target, u, frame);
  }
  let candidate = finiteChannel(next) ? next : frame.scrub ? undefined : memory.last;
  if (omitPalm && candidate?.kind === "ik") candidate = withoutPalm(candidate);
  if (candidate && !frame.scrub) memory.last = candidate;
  return candidate && {
    ...candidate,
    weight: candidate.weight * track.blendWeight * track.maskWeight,
  };
}
