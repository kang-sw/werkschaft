import type { Cue, Effector, Reflex, ReflexState, Solver, Tip } from "./compile.ts";
import { add, clamp, ease, eulerXYZ, IDENTITY, inverse, lerp, mixVec, multiply, rotate, scale, slerp, sub, ZERO } from "./math.ts";
import type { Quat, Vec3 } from "./math.ts";
import { anchorName } from "./value.ts";
import type { ValueFrame, ValueProgram } from "./value.ts";

export interface Transform { position: Vec3; rotation: Quat }

export type Pose =
  | { kind: "bone"; name: string; rotation: Quat }
  | { kind: "hips"; position: Vec3; relative: boolean; rotation?: Quat };

export interface IKTarget {
  kind: "ik";
  effector: Effector;
  point: Vec3;
  rotation?: Quat;
  pole?: Vec3;
  split: number;
  tip: Tip;
  solver: Solver;
  avoid: boolean;
}

export interface PropTarget {
  authoredTransform?: boolean;
  kind: "prop";
  name: string;
  transform: Transform;
  visible: boolean;
  socket?: string;
}

export type EyeTarget =
  | { kind: "look"; point: Vec3 }
  | { kind: "look"; yaw: number; pitch: number };

export type Channel = (Pose | IKTarget | PropTarget | EyeTarget
  | { kind: "expr"; name: string; amount: number }
  | { kind: "reflex"; channel: Reflex; state: ReflexState }) & { weight: number };

export interface CaptureInputs {
  captureEffector?(effector: Effector, cueTime: number): Transform | undefined;
  captureProp?(name: string, cueTime: number): Transform | undefined;
  capturePropRest?(name: string, cueTime: number): Transform | null | undefined;
  camera?(): Vec3 | undefined;
}

export interface TrackMemory {
  cue?: Cue;
  last?: Channel;
  from?: Channel;
  pin?: Transform;
  propRest?: Transform;
}

export interface TrackSample {
  cue: Cue;
  previous?: Cue;
  releaseFrom?: Pick<TrackSample, "cue" | "previous" | "fraction" | "frame">;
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

function pinPoint(effector: Effector, frame: ValueFrame, host: CaptureInputs, memory: TrackMemory, time: number): Transform | undefined {
  const hips = frame.inputs.anchor("hips");
  if (!hips) return undefined;
  if (!memory.pin) {
    const captured = host.captureEffector?.(effector, time);
    if (!captured) return undefined;
    const unrotate = inverse(hips.rotation);
    memory.pin = {
      position: rotate(sub(captured.position, hips.position), unrotate),
      rotation: multiply(unrotate, captured.rotation),
    };
  }
  return {
    position: add(hips.position, rotate(memory.pin.position, hips.rotation)),
    rotation: multiply(hips.rotation, memory.pin.rotation),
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
      const pinned = cue.target === "pin" ? pinPoint(effector, frame, host, memory, time) : undefined;
      const target = cue.target === "pin" ? pinned?.position : vector(cue.target, frame);
      const split = scalar(cue.split, frame, 0.5);
      const pole = vector(cue.pole, frame);
      if (!target || split === undefined || (cue.pole && !pole)) return undefined;
      const reference = cue.target === "pin" ? undefined : cue.target.anchors[0];
      const basis = reference ? frame.inputs.anchor(anchorName(reference, frame.mirrorIK))?.rotation : pinned?.rotation;
      const point = shift(target, cue, frame, basis);
      const rotation = orientation(cue, target, frame, pinned?.rotation);
      return point && rotation !== null ? {
        kind: "ik", effector, point, rotation, pole, split: clamp(split),
        tip: cue.tip, solver: cue.solver, avoid: cue.avoid, weight,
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
        visible: cue.show ?? false, weight,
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
  if (a.kind === "bone" && b.kind === "bone") return { ...b, rotation: slerp(a.rotation, b.rotation, u) };
  if (a.kind === "hips" && b.kind === "hips") {
    if (a.relative !== b.relative) return b;
    const position = interpolatePoint(cue, a.position, b.position, u, frame);
    return position && { ...b, position, rotation: rotationBetween(a.rotation, b.rotation, u) };
  }
  if (a.kind === "expr" && b.kind === "expr") return { ...b, amount: clamp(lerp(a.amount, b.amount, u)) };
  const weight = clamp(lerp(a.weight, b.weight, u));
  if (a.kind === "ik" && b.kind === "ik") {
    const point = interpolatePoint(cue, a.point, b.point, u, frame);
    return point && {
      ...b, point, weight, rotation: rotationBetween(a.rotation, b.rotation, u),
      pole: a.pole && b.pole ? mixVec(a.pole, b.pole, u) : b.pole ?? a.pole,
      split: clamp(lerp(a.split, b.split, u)),
    };
  }
  if (a.kind === "prop" && b.kind === "prop") {
    const position = interpolatePoint(cue, a.transform.position, b.transform.position, u, frame);
    return position && {
      ...b, weight, authoredTransform: !!b.socket && !!(a.authoredTransform || b.authoredTransform),
      visible: a.visible || b.visible, transform: {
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
    case "ik": return valid(channel.point) && valid(channel.rotation) && valid(channel.pole) && Number.isFinite(channel.split);
    case "prop": return valid(channel.transform.position) && valid(channel.transform.rotation);
    case "look": return "point" in channel ? valid(channel.point) : valid([channel.yaw, channel.pitch]);
    case "expr": return Number.isFinite(channel.amount);
    case "reflex": return true;
  }
}

export function sampleTrack(track: TrackSample, host: CaptureInputs, effector?: Effector, mirrorIK?: boolean): Channel | undefined {
  const { cue, previous, memory, totalAtCue } = track;
  const frame = mirrorIK ? { ...track.frame, mirrorIK } : track.frame;
  if (memory.cue !== cue || frame.scrub) {
    const priorFrame = { ...frame, scrub: true, total: totalAtCue };
    const boundary = track.releaseFrom;
    if (boundary) {
      const prior = mirrorIK ? { ...boundary.frame, mirrorIK } : boundary.frame;
      const start = boundary.previous && evaluate(boundary.previous, prior, host, {}, prior.total, effector);
      const u = boundary.fraction >= 1 ? 1 : ease(boundary.fraction, boundary.cue.ease);
      const target = evaluate(boundary.cue, prior, host, { from: start }, prior.total, effector);
      memory.from = boundary.cue.kind === "ik_off" && start?.kind === "ik"
        ? { ...start, weight: start.weight * (1 - clamp(u)) }
        : target && transition(boundary.cue, start, target, u, prior);
      if (!finiteChannel(memory.from)) memory.from = frame.scrub ? undefined : memory.last;
    } else {
      memory.from = (frame.scrub ? undefined : memory.last)
        ?? (previous && evaluate(previous, priorFrame, host, {}, totalAtCue, effector));
    }
    memory.cue = cue;
    memory.pin = undefined;
    memory.propRest = undefined;
  }
  const u = track.fraction >= 1 ? 1 : ease(track.fraction, cue.ease);
  let next: Channel | undefined;
  if (cue.kind === "ik_off") {
    if (memory.from?.kind === "ik") next = { ...memory.from, weight: memory.from.weight * (1 - clamp(u)) };
  } else {
    const target = evaluate(cue, frame, host, memory, totalAtCue, effector);
    if (target) next = transition(cue, memory.from, target, u, frame);
  }
  const candidate = finiteChannel(next) ? next : frame.scrub ? undefined : memory.last;
  if (candidate && !frame.scrub) memory.last = candidate;
  return candidate && {
    ...candidate,
    weight: candidate.weight * track.blendWeight * track.maskWeight,
  };
}
