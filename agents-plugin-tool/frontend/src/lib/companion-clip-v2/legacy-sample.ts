import { lowerBound } from "./clock.ts";
import type { LegacyClip, LegacyKeyframe } from "./legacy.ts";
import { ease, lerp, mixVec, ZERO } from "./math.ts";
import type { Vec3 } from "./math.ts";

const ATTACH_SLOTS = ["gaze", "head", "hand_l", "hand_r"] as const;

export interface LegacyHeadSample {
  yaw_deg: number;
  pitch_deg: number;
  roll_deg: number;
  lean_deg: number;
  turn_deg: number;
}

export interface LegacyFingerSample {
  curl: number[];
  thumb_opp: number;
  spread: number;
}

export interface LegacyHandSample {
  ik: Vec3 | null;
  pole: Vec3 | null;
  fingers: LegacyFingerSample | null;
}

export interface LegacyAttachment {
  space: string;
  offset?: Vec3 | null;
  weight?: number;
}

export interface LegacySample {
  time: number;
  duration: number;
  done: boolean;
  head: LegacyHeadSample | null;
  hands: { left: LegacyHandSample | null; right: LegacyHandSample | null };
  expression: Record<string, number> | null;
  target_attach: Partial<Record<(typeof ATTACH_SLOTS)[number], LegacyAttachment>> | null;
}

export interface LegacySampleOptions {
  duration_s?: number;
  loop?: boolean;
  resolveFingers?: (spec: unknown) => LegacyFingerSample;
}

export interface CompiledLegacyClip {
  key: string;
  duration: number;
  loop: boolean;
  fade: [220, 220];
  sample(timeSeconds: number, opts?: LegacySampleOptions): LegacySample;
}

function own(value: unknown, key: string): unknown {
  return value != null && Object.hasOwn(value, key) ? (value as Record<string, unknown>)[key] : undefined;
}

function finite(value: unknown, fallback: number): number {
  return typeof value === "number" && Number.isFinite(value) ? value : fallback;
}

function clamp(value: number, min: number, max: number): number {
  return value < min ? min : value > max ? max : value;
}

function easing(value: unknown): (fraction: number) => number {
  const name = typeof value === "string" ? value.trim().toLowerCase().replace(/-/g, "_") : "";
  switch (name) {
    // The v1 cubic multiplication order preserves the classic sampler's rounding.
    case "":
    case "ease_in_out":
      return t => t < 0.5 ? 4 * t * t * t : 1 - (-2 * t + 2) ** 3 / 2;
    case "ease_in":
      return t => t * t * t;
    case "ease_out":
      return t => {
        const remaining = 1 - t;
        return 1 - remaining * remaining * remaining;
      };
    case "ease_out_back":
    case "spring":
      return t => ease(t, name);
    default:
      return t => t;
  }
}

function vector(value: unknown): Vec3 | null {
  return Array.isArray(value) ? value as unknown as Vec3 : null;
}

function mixOptionalVector(a: Vec3 | null, b: Vec3 | null, weight: number): Vec3 | null {
  const from = a ?? b;
  const to = b ?? a;
  return from && to ? mixVec(from, to, weight) : null;
}

function mixHead(a: unknown, b: unknown, weight: number): LegacyHeadSample | null {
  if (!a && !b) return null;
  const angle = (key: string) => lerp(finite(own(a, key), 0), finite(own(b, key), 0), weight);
  return {
    yaw_deg: angle("yaw_deg"),
    pitch_deg: angle("pitch_deg"),
    roll_deg: angle("roll_deg"),
    lean_deg: angle("lean_deg"),
    turn_deg: angle("turn_deg"),
  };
}

function mixFingers(a: unknown, b: unknown, weight: number, resolve: LegacySampleOptions["resolveFingers"]): LegacyFingerSample | null {
  if ((!a && !b) || !resolve) return null;
  const from = resolve(a || b);
  const to = resolve(b || a);
  const curl = Array.from({ length: 15 }, (_, i) => lerp(from.curl[i]!, to.curl[i]!, weight));
  return { curl, thumb_opp: lerp(from.thumb_opp, to.thumb_opp, weight), spread: lerp(from.spread, to.spread, weight) };
}

function mixHand(a: unknown, b: unknown, weight: number, resolve: LegacySampleOptions["resolveFingers"]): LegacyHandSample | null {
  if (!a && !b) return null;
  const channel = (key: string) => mixOptionalVector(vector(own(a, key)), vector(own(b, key)), weight);
  return {
    ik: channel("ik"),
    pole: channel("pole"),
    fingers: mixFingers(own(a, "fingers"), own(b, "fingers"), weight, resolve),
  };
}

function mixExpression(a: unknown, b: unknown, weight: number): LegacySample["expression"] {
  if (!a && !b) return null;
  const out: Record<string, number> = Object.create(null);
  let any = false;
  const write = (key: string) => {
    const value = clamp(lerp(finite(own(a, key), 0), finite(own(b, key), 0), weight), 0, 1);
    if (value > 0.001) {
      out[key] = value;
      any = true;
    }
  };
  if (a) for (const key of Object.keys(a)) write(key);
  if (b) for (const key of Object.keys(b)) if (!a || !Object.hasOwn(a, key)) write(key);
  return any ? out : null;
}

function mixAttachments(a: unknown, b: unknown, weight: number): LegacySample["target_attach"] {
  if (!a && !b) return null;
  const out: NonNullable<LegacySample["target_attach"]> = {};
  let any = false;
  for (const slot of ATTACH_SLOTS) {
    const from = own(a, slot) as LegacyAttachment | undefined;
    const to = own(b, slot) as LegacyAttachment | undefined;
    const fromSpace = own(from, "space");
    const toSpace = own(to, "space");
    const value = from && to && fromSpace === toSpace
      ? {
        space: fromSpace as string,
        offset: mixVec(vector(own(from, "offset")) ?? ZERO, vector(own(to, "offset")) ?? ZERO, weight),
        weight: clamp(lerp(finite(own(from, "weight"), 1), finite(own(to, "weight"), 1), weight), 0, 1),
      }
      : (weight < 0.5 ? from : to);
    const space = own(value, "space");
    if (value && space && space !== "free") {
      out[slot] = value;
      any = true;
    }
  }
  return any ? out : null;
}

export function compileLegacyClip(clip: LegacyClip): CompiledLegacyClip {
  const clipDuration = clamp(finite(own(clip, "duration_s"), 1), 0.1, 30);
  const defaultLoop = Boolean(own(clip, "loop"));
  const clipEase = own(clip, "easing") || own(clip, "ease");
  const frames = clip.keyframes;
  const first = frames[0];
  const last = frames[frames.length - 1];
  if (!first || !last) throw new Error("legacy clips require at least one keyframe");

  const segments = frames.map((from, i) => {
    const to = frames[i + 1] ?? first;
    const span = i + 1 < frames.length ? to.t - from.t : clipDuration - from.t + to.t;
    return {
      from,
      to,
      span: Math.max(1e-4, span),
      curve: easing(own(from, "easing") || own(from, "ease") || clipEase),
    };
  });

  return {
    key: clip.key,
    duration: clipDuration * 1000,
    loop: defaultLoop,
    fade: [220, 220],
    sample(timeSeconds, opts) {
      const duration = clamp(finite(opts?.duration_s, clipDuration), 0.1, 30);
      const loop = opts?.loop === undefined ? defaultLoop : Boolean(opts.loop);
      const rawTime = finite(timeSeconds, 0);
      const scaledTime = rawTime * (clipDuration / duration);
      const time = loop ? ((scaledTime % clipDuration) + clipDuration) % clipDuration : clamp(scaledTime, 0, clipDuration);
      let from: LegacyKeyframe = first;
      let to: LegacyKeyframe = last;
      let weight = 0;
      if (first === last || time <= first.t) {
        to = first;
      } else if (time >= last.t && !(loop && clipDuration > last.t + 1e-4)) {
        from = last;
      } else if (!Number.isNaN(time)) {
        // An exact interior key belongs to the incoming segment. Spring can
        // evaluate away from 1 even at that segment's endpoint.
        const index = time >= last.t ? segments.length - 1 : lowerBound(frames, time, frame => frame.t) - 1;
        const segment = segments[index]!;
        from = segment.from;
        to = segment.to;
        weight = segment.curve(clamp((time - from.t) / segment.span, 0, 1));
      }

      const fromHands = own(from, "hands");
      const toHands = own(to, "hands");
      return {
        time,
        duration,
        done: !loop && rawTime >= duration,
        head: mixHead(own(from, "head"), own(to, "head"), weight),
        hands: {
          left: mixHand(own(fromHands, "left"), own(toHands, "left"), weight, opts?.resolveFingers),
          right: mixHand(own(fromHands, "right"), own(toHands, "right"), weight, opts?.resolveFingers),
        },
        expression: mixExpression(own(from, "expression"), own(to, "expression"), weight),
        target_attach: mixAttachments(own(from, "target_attach"), own(to, "target_attach"), weight),
      };
    },
  };
}
