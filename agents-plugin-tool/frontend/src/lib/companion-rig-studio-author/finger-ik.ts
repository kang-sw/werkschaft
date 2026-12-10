import { add, clamp, IDENTITY, inverse, multiply, rotate, scale, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { fingerBones } from "./fk-baseline.ts";
import type { BaselineSnapshot, Finger, Side } from "./fk-baseline.ts";
import { axisAngle, cross, dot, length } from "./ik-geometry.ts";

type Frame = readonly [Vec3, Vec3, Vec3];
const rad = Math.PI / 180, lambda = 1e-9, kappa = 2;
const clean = (v: number) => Math.abs(v) < 1e-14 ? 0 : v;
function direction(v: Vec3): Vec3 | undefined {
  const n = length(v);
  return Number.isFinite(n) && n > 1e-12 ? scale(v, 1 / n) : undefined;
}
function frame(segment: Vec3, toward: Vec3): Frame | undefined {
  const d = direction(segment);
  if (!d) return;
  const p = direction(sub(toward, scale(d, dot(d, toward))));
  if (!p) return;
  const f = cross(d, p);
  return [f, cross(d, f), d];
}
function compose(f: Frame, b: number, a: number, c: number): Quat {
  return multiply(multiply(axisAngle(f[0], b), axisAngle(f[1], a)), axisAngle(f[2], c));
}
/** Decode the joint's F/S/D product, whose nonsingular middle angle is splay.
 * This is a joint coordinate decomposition, independent of clip XYZ serialization.
 */
function decompose(q: Quat, f: Frame): number[] {
  const y = rotate(f[1], q), z = rotate(f[2], q), x = rotate(f[0], q);
  const a = Math.asin(clamp(dot(f[0], z), -1, 1));
  const b = Math.atan2(-dot(f[1], z), dot(f[2], z));
  const c = Math.atan2(-dot(f[0], y), dot(f[0], x));
  return [clean(b), clean(a), clean(c)];
}
interface Model {
  readonly names: readonly [string, string, string];
  readonly segments: readonly [Vec3, Vec3, Vec3];
  readonly frames: readonly [Frame, Frame, Frame];
  readonly thumb: boolean;
  readonly sigma: number;
  readonly rho: number;
  readonly length: number;
}
function model(b: BaselineSnapshot, side: Side, finger: Finger): Model | undefined {
  const names = fingerBones(side, finger), root = b.bones[names[0]], hand = b.bones[side + "Hand"];
  const rest = b.hands[side], geometry = rest?.fingers[finger];
  if (!root || !hand || !geometry || !rest || !b.tipOffsets[names[2]] || names.some(n => !b.bones[n])) return;
  const toParent = multiply(inverse(root.parentWorldRotation), hand.worldRotation);
  const n = rotate(rest.palmNormal, toParent), a = rotate(rest.across, toParent);
  const segments = geometry.segments, thumb = finger === "thumb";
  let toward = n, sigma = 1, rho = 1;
  const first = frame(segments[0], n);
  if (!first) return;
  if (thumb) {
    const d = first[2], np = cross(first[0], d);
    const u = scale(first[0], dot(first[0], a) >= 0 ? 1 : -1);
    // (Y x D) = X, so sigma selects the ulnar flexion direction.
    sigma = dot(first[0], u) >= 0 ? 1 : -1;
    // A positive axial roll carries u toward -n': (D x u).(-n').
    rho = dot(cross(d, u), scale(np, -1)) >= 0 ? 1 : -1;
    toward = add(scale(u, Math.cos(Math.PI / 6)), scale(np, .5));
  }
  const middle = frame(segments[1], toward), distal = frame(segments[2], toward);
  if (!middle || !distal) return;
  const size = segments.reduce((sum, v) => sum + length(v), 0);
  return { names, segments, frames: [first, middle, distal], thumb, sigma, rho, length: size };
}

/** The same rest-frame validity gate drives both solving and handle disclosure. */
export function fingerIKAvailable(b: BaselineSnapshot, side: Side, finger: Finger): boolean {
  return !!model(b, side, finger);
}
function angles(m: Model, q: readonly Quat[]): number[] {
  const t = m.frames.flatMap((f, i) => decompose(q[i]!, f));
  if (m.thumb) {
    t[1] = clean(t[1]! * m.sigma);
    t[2] = clean(t[2]! - m.rho * (.4 * t[0]! + .3 * Math.max(0, t[1]!)));
  }
  return t;
}
function rotations(m: Model, t: readonly number[]): [Quat, Quat, Quat] {
  return [
    compose(m.frames[0], t[0]!, m.thumb ? m.sigma * t[1]! : t[1]!,
      m.thumb ? m.rho * (.4 * t[0]! + .3 * Math.max(0, t[1]!)) + t[2]! : t[2]!),
    compose(m.frames[1], t[3]!, t[4]!, t[5]!),
    compose(m.frames[2], t[6]!, t[7]!, t[8]!),
  ];
}
function tip(m: Model, q: readonly Quat[]): Vec3 {
  return rotate(add(m.segments[0], rotate(add(m.segments[1], rotate(m.segments[2], q[2]!)), q[1]!)), q[0]!);
}

/** Small dense SPD solve; scratch storage belongs to this solve, never avatar/global state. */
function cholesky(a: Float64Array, rhs: Float64Array, n: number): Float64Array {
  for (let i = 0; i < n; i++) for (let j = 0; j <= i; j++) {
    let value = a[i * n + j]!;
    for (let k = 0; k < j; k++) value -= a[i * n + k]! * a[j * n + k]!;
    a[i * n + j] = i === j ? Math.sqrt(Math.max(1e-30, value)) : value / a[j * n + j]!;
  }
  for (let i = 0; i < n; i++) {
    for (let j = 0; j < i; j++) rhs[i] = rhs[i]! - a[i * n + j]! * rhs[j]!;
    rhs[i] = rhs[i]! / a[i * n + i]!;
  }
  for (let i = n - 1; i >= 0; i--) {
    for (let j = i + 1; j < n; j++) rhs[i] = rhs[i]! - a[j * n + i]! * rhs[j]!;
    rhs[i] = rhs[i]! / a[i * n + i]!;
  }
  return rhs;
}

/** Bounded joint-space LM. No scene writes, file I/O, or clip Euler conversions. */
export function solveFingerIK(b: BaselineSnapshot, side: Side, finger: Finger, goal: Vec3,
  previous: ReadonlyMap<string, Quat> | undefined, out: Map<string, Quat>): boolean {
  const m = model(b, side, finger);
  if (!m) return false;
  const root = b.bones[m.names[0]]!;
  const goalP = rotate(sub(goal, root.worldPosition), inverse(root.parentWorldRotation));
  const seed = m.names.every(n => previous?.has(n))
    ? m.names.map(n => previous!.get(n)!) : m.names.map(n => b.bones[n]!.localRotation);
  const seedTip = tip(m, seed);
  const keepSeed = () => { m.names.forEach((n, i) => out.set(n, seed[i]!)); return true; };
  if (length(sub(seedTip, goalP)) <= 1e-12) return keepSeed();
  // Decompose exactly once, including normally fixed DOFs for authored FK continuity.
  const ts = angles(m, seed);
  const lower = (m.thumb ? [0, -15, 0, -5, 0, 0, -10, 0, 0] : [-15, -15, 0, 0, 0, 0, 0, 0, 0]).map(v => v * rad);
  const upper = (m.thumb ? [60, 55, 0, 55, 0, 0, 75, 0, 0] : [90, 15, 0, 105, 0, 0, 75, 0, 0]).map(v => v * rad);
  for (let i = 0; i < 9; i++) { lower[i] = Math.min(lower[i]!, ts[i]!); upper[i] = Math.max(upper[i]!, ts[i]!); }
  // Represent the curved MCP splay interval by [-1,1]. The residual and damping
  // still use anatomical angles, so reparameterization does not change the metric.
  const seedLimit = 15 * rad * Math.max(0, Math.cos(Math.max(0, ts[0]!)));
  const below = Math.max(0, -seedLimit - ts[1]!), above = Math.max(0, ts[1]! - seedLimit);
  const splayBounds = (b: number) => {
    const limit = 15 * rad * Math.max(0, Math.cos(Math.max(0, b)));
    // Widen by seed EXCESS, not absolute splay. An in-range seed always keeps
    // the strict envelope; out-of-range excess can only shrink between frames.
    return [-limit - below, limit + above];
  };
  const decode = (x: readonly number[]): number[] => {
    const t = [...x];
    if (!m.thumb) {
      const [lo, hi] = splayBounds(x[0]!);
      t[1] = lo! + (x[1]! + 1) * .5 * (hi! - lo!);
    }
    return t;
  };
  const initial = [...ts];
  if (!m.thumb) {
    const [lo, hi] = splayBounds(ts[0]!);
    initial[1] = hi! > lo! ? 2 * (ts[1]! - lo!) / (hi! - lo!) - 1 : 0;
    lower[1] = -1; upper[1] = 1;
  }
  const active = lower.flatMap((lo, i) => upper[i]! - lo > 1e-14 ? [i] : []);
  const n = active.length, nr = m.thumb ? 12 : 13, damping = Math.sqrt(lambda);
  const residual = (x: readonly number[], r: Float64Array, regularize = 1): number => {
    const t = decode(x), p = tip(m, rotations(m, t));
    for (let i = 0; i < 3; i++) r[i] = (p[i]! - goalP[i]!) / m.length;
    for (let i = 0; i < 9; i++) r[i + 3] = regularize * damping * (t[i]! - ts[i]!);
    if (!m.thumb) r[12] = regularize * damping * Math.sqrt(kappa) * ((t[6]! - ts[6]!) - .65 * (t[3]! - ts[3]!));
    let value = 0;
    for (const v of r) value += v * v * .5;
    return value;
  };
  const r = new Float64Array(nr), rp = new Float64Array(nr);
  const jac = new Float64Array(n * nr), h = new Float64Array(n * n), rhs = new Float64Array(n);
  const trial = [...initial], candidateR = new Float64Array(nr);
  const differentiate = (x: readonly number[], regularize: number) => {
    const t = decode(x), q = rotations(m, t), axes: Frame[] = [], origins: Vec3[] = [];
    let parent: Quat = IDENTITY, p: Vec3 = [0, 0, 0];
    for (let i = 0; i < 3; i++) {
      const f = m.frames[i]!, j = i * 3;
      const afterB = multiply(parent, axisAngle(f[0], t[j]!));
      const afterA = multiply(afterB, axisAngle(f[1], m.thumb && i === 0 ? m.sigma * t[1]! : t[j + 1]!));
      axes.push([rotate(f[0], parent), rotate(f[1], afterB), rotate(f[2], afterA)]);
      origins.push(p);
      parent = multiply(parent, q[i]!);
      p = add(p, rotate(m.segments[i]!, parent));
    }
    const derivatives = axes.flatMap((f, i) => f.map(axis => cross(axis, sub(p, origins[i]!))));
    if (m.thumb) {
      derivatives[0] = add(derivatives[0]!, scale(derivatives[2]!, .4 * m.rho));
      derivatives[1] = add(scale(derivatives[1]!, m.sigma), scale(derivatives[2]!, t[1]! > 0 ? .3 * m.rho : 0));
    }
    const [splayLo, splayHi] = splayBounds(t[0]!);
    const splayScale = (splayHi! - splayLo!) * .5;
    const splaySlope = t[0]! > 0 && t[0]! < Math.PI / 2 ? -15 * rad * Math.sin(t[0]!) * x[1]! : 0;
    jac.fill(0);
    for (let j = 0; j < n; j++) {
      const i = active[j]!, base = j * nr;
      let v = derivatives[i]!;
      if (!m.thumb && i === 0) v = add(v, scale(derivatives[1]!, splaySlope));
      if (!m.thumb && i === 1) v = scale(v, splayScale);
      for (let k = 0; k < 3; k++) jac[base + k] = v[k]! / m.length;
      jac[base + i + 3] = regularize * damping * (!m.thumb && i === 1 ? splayScale : 1);
      if (!m.thumb) {
        if (i === 0) jac[base + 4] = regularize * damping * splaySlope;
        jac[base + 12] = regularize * damping * Math.sqrt(kappa) * (i === 6 ? 1 : i === 3 ? -.65 : 0);
      }
    }
  };
  const optimize = (start: number[], regularize = 1, cap = 160): { x: number[]; value: number } => {
    const x = [...start];
    let value = residual(x, r, regularize), mu = 1e-5;
    for (let iteration = 0; iteration < cap; iteration++) {
      differentiate(x, regularize);
      h.fill(0); rhs.fill(0);
      for (let j = 0; j < n; j++) {
        for (let k = 0; k < nr; k++) rhs[j] = rhs[j]! - jac[j * nr + k]! * r[k]!;
        const index = active[j]!;
        // Freeze a box-active coordinate only when its descent points outwards.
        if ((x[index]! <= lower[index]! && rhs[j]! < 0) || (x[index]! >= upper[index]! && rhs[j]! > 0)) {
          rhs[j] = 0;
          for (let k = 0; k < nr; k++) jac[j * nr + k] = 0;
        }
      }
      for (let j = 0; j < n; j++) for (let k = 0; k <= j; k++) {
        let v = 0;
        for (let z = 0; z < nr; z++) v += jac[j * nr + z]! * jac[k * nr + z]!;
        h[j * n + k] = h[k * n + j] = v;
      }
      for (let j = 0; j < n; j++) h[j * n + j] = h[j * n + j]! + mu;
      const step = cholesky(h, rhs, n);
      let accepted = false, decrease = 0, movement = 0;
      for (let backtrack = 0; backtrack < 16; backtrack++) {
        for (let i = 0; i < 9; i++) trial[i] = x[i]!;
        movement = 0;
        const fraction = 2 ** -backtrack;
        for (let j = 0; j < n; j++) {
          const i = active[j]!;
          trial[i] = clamp(x[i]! + fraction * clamp(step[j]!, -.4, .4), lower[i]!, upper[i]!);
          movement = Math.max(movement, Math.abs(trial[i]! - x[i]!));
        }
        const next = residual(trial, candidateR, regularize);
        if (next < value) {
          decrease = value - next; value = next;
          for (let i = 0; i < 9; i++) x[i] = trial[i]!;
          r.set(candidateR); accepted = true; break;
        }
      }
      if (!accepted) { mu *= 10; if (mu > 1e8) break; continue; }
      mu = Math.max(1e-12, mu * .3);
      if (decrease < 1e-22 || movement < 1e-11) break;
    }
    return { x, value };
  };
  const initialValue = residual(initial, r);
  let best = optimize(initial);
  // Straight chains can be stationary at a far rearward goal. A bounded coarse
  // search supplies escape candidates only for substantial, still-unreached moves.
  // Tiny activation/drag steps stay on the nearest seed branch.
  if (length(sub(seedTip, goalP)) > .03 * m.length && best.value > 1e-8) {
    const choices = [0, 1, 3, 6];
    const coarse = Array.from({ length: 5 }, () => ({ x: [...initial], value: Infinity }));
    for (let i = 0; i < 5 ** 4; i++) {
      const x = [...initial];
      let code = i;
      for (const j of choices) { x[j] = lower[j]! + (upper[j]! - lower[j]!) * (code % 5) / 4; code = Math.floor(code / 5); }
      const value = residual(x, rp);
      const bucket = i % 5;
      if (value < coarse[bucket]!.value) coarse[bucket] = { x, value };
    }
    for (const start of coarse) {
      const escaped = optimize(start.x);
      if (escaped.value < best.value) best = escaped;
    }
  }
  // Null-space damping can leave a second-order tip residual near a redundant
  // solution. Retract onto the tip manifold, accepting only a decrease of the
  // ORIGINAL regularized objective (not the position-only refinement score).
  const polished = optimize(best.x, 0, 24);
  polished.value = residual(polished.x, r);
  if (polished.value < best.value) best = polished;
  // A fresh seed resets the tiny regularizer. Its possible extra descent and
  // 1e-16 decomposition noise must not restart a stationary accepted solution.
  // This first-step tolerance is deliberately looser than the iteration stop.
  if (initialValue - best.value < 1e-14 * Math.max(1, initialValue)) return keepSeed();
  const result = rotations(m, decode(best.x));
  m.names.forEach((name, i) => out.set(name, result[i]!));
  return true;
}
