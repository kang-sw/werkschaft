import type { FrameSource } from "./playback.ts";
import { add, clamp, lerp, mixVec, rotate, scale, sub } from "./math.ts";
import type { Quat, Vec3 } from "./math.ts";
import { isHumanoidBone } from "./validate.ts";

export interface AnchorFrame {
  position: Vec3;
  rotation: Quat;
  relativeRotation?: Quat;
  relativeScale?: number;
  surface?: readonly [width: number, height: number];
}

export interface ValueInputs {
  anchor(name: string): AnchorFrame | undefined;
  signal?(name: string): number | undefined;
  clock?(name: string): number | undefined;
}

export type Value = number | Vec3;

export interface AnchorReference {
  name: string;
  surface?: boolean;
}

export function anchorName({ name, surface }: AnchorReference, mirrored?: boolean): string {
  if (!mirrored || surface) return name;
  const base = name.split("#", 1)[0]!;
  const suffix = name.slice(base.length);
  const alias = /^(hand|palm|shoulder)_([lr])$/.exec(base);
  if (alias) return alias[1] + (alias[2] === "l" ? "_r" : "_l") + suffix;
  if (!isHumanoidBone(base)) return name;
  if (base.startsWith("left")) return "right" + base.slice(4) + suffix;
  if (base.startsWith("right")) return "left" + base.slice(5) + suffix;
  return name;
}

export type ValueProgram = {
  anchors: readonly AnchorReference[];
  dynamic: boolean;
  /** Temporal metadata for authoring views; playback reactive scheduling still uses dynamic. */
  readonly timeVarying?: boolean;
  eval(frame: ValueFrame): Value | undefined;
};

export interface ValueFrame {
  timelineKey?: object;
  timelineReplay?(total: number, inputs: ValueInputs): FrameSource[];
  timelineRate?: number;
  timelineOffset?: number;
  total: number;
  scrub: boolean;
  inputs: ValueInputs;
  mirrorIK?: boolean;
  phases: Map<ValueProgram, { total: number; phase: number }>;
}

export function finite(value: Value | undefined): value is Value {
  return Array.isArray(value) ? value.every(Number.isFinite) : Number.isFinite(value);
}

const TAU = 2 * Math.PI;
const anchorOps = new Set(["pos_of", "uv_of", "rel", "local"]);
const namedOps = new Set([...anchorOps, "clock", "sig"]);

function fract(value: number): number {
  return value - Math.floor(value);
}

function noise(tick: number, seed: number): number {
  let bits = (tick | 0) ^ Math.imul(seed | 0, 0x9e3779b9);
  bits = Math.imul(bits ^ (bits >>> 16), 0x21f0aaad);
  bits = Math.imul(bits ^ (bits >>> 15), 0x735a2d97);
  return ((bits ^ (bits >>> 15)) >>> 0) / 0x80000000 - 1;
}

export function compileValue(raw: unknown): ValueProgram {
  if (typeof raw === "number") return { anchors: [], dynamic: false, eval: () => raw };
  const items = raw as readonly unknown[];
  const op = typeof items[0] === "string" ? items[0] : "vec";
  const named = namedOps.has(op);
  const name = named ? (items[1] as string) : "";
  const args = (op === "vec" && typeof items[0] !== "string" ? items : items.slice(named ? 2 : 1)).map(compileValue);
  const reference = { name, surface: op === "uv_of" };
  const anchors = args.flatMap(arg => arg.anchors);
  if (anchorOps.has(op)) anchors.push(reference);

  function invoke(values: Value[], frame: ValueFrame): Value | undefined {
    const a = values[0]!;
    const b = values[1]!;
    const c = values[2]!;
    const [x, y, z, fourth, fifth] = values as [number, number, number, number?, number?];
    switch (op) {
      case "vec": return [x, y, z];
      case "x": return (a as Vec3)[0];
      case "y": return (a as Vec3)[1];
      case "z": return (a as Vec3)[2];
      case "add": return typeof a === "number" ? a + (b as number) : add(a, b as Vec3);
      case "sub": return typeof a === "number" ? a - (b as number) : sub(a, b as Vec3);
      case "mul": return typeof a === "number"
        ? (typeof b === "number" ? a * b : scale(b, a))
        : scale(a, b as number);
      case "lerp": return typeof a === "number" ? lerp(a, b as number, c as number) : mixVec(a, b as Vec3, c as number);
      case "abs": return Math.abs(x);
      case "min": return Math.min(x, y);
      case "max": return Math.max(x, y);
      case "clamp": return clamp(x, y, z);
      case "remap": return lerp(fourth!, fifth!, clamp((x - y) / (z - y)));
      case "sig": return frame.inputs.signal?.(name) ?? 0;
      case "clock": return (frame.inputs.clock?.(name) ?? frame.total) * (x ?? 1) + (y ?? 0);
      case "pulse": {
        const cycles = frame.total * y + clamp(fourth ?? 0);
        if (!Number.isFinite(cycles)) return undefined;
        return fract(cycles) < clamp(z ?? 0.5) ? x : 0;
      }
      case "noise": {
        const t = frame.total * y;
        if (!Number.isFinite(t)) return undefined;
        return x * noise(Math.floor(t), z ?? 0);
      }
      case "osc": {
        const last = frame.phases.get(program);
        const phase = frame.scrub || !last || frame.total < last.total
          ? frame.total * y
          : last.phase + (frame.total - last.total) * y;
        if (!Number.isFinite(phase)) return undefined;
        if (!frame.scrub) frame.phases.set(program, { total: frame.total, phase: fract(phase) });
        return x * Math.sin(TAU * (fract(phase) + clamp(z ?? 0)));
      }
      case "pos_of":
      case "uv_of":
      case "rel":
      case "local": {
        const anchor = frame.inputs.anchor(anchorName(reference, frame.mirrorIK));
        if (!anchor) return undefined;
        if (op === "pos_of") return anchor.position;
        if (op === "local") return rotate([x, y, z], anchor.rotation);
        if (op === "rel") {
          const offset = scale([x, y, z], anchor.relativeScale ?? 1);
          return add(anchor.position, rotate(offset, anchor.relativeRotation ?? anchor.rotation));
        }
        if (!anchor.surface) return undefined;
        const [width, height] = anchor.surface;
        const uv: Vec3 = [(x - 0.5) * width, (y - 0.5) * height, z ?? 0];
        return add(anchor.position, rotate(uv, anchor.rotation));
      }
    }
    return undefined;
  }

  const program: ValueProgram = {
    anchors,
    dynamic: op === "sig" || op === "clock" || args.some(arg => arg.dynamic),
    timeVarying: ["osc", "pulse", "noise", "clock", "sig"].includes(op) || args.some(arg => arg.timeVarying),
    eval(frame) {
      const values: Value[] = [];
      for (const arg of args) {
        const value = arg.eval(frame);
        if (!finite(value)) return undefined;
        values.push(value);
      }
      const value = invoke(values, frame);
      return finite(value) ? value : undefined;
    },
  };
  return program;
}
