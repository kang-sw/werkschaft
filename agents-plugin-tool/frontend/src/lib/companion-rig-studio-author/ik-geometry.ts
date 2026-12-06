import { clamp, normalize, scale } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";

export const length = (v: Vec3): number => Math.hypot(...v);
export const dot = (a: Vec3, b: Vec3): number => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
export const cross = (a: Vec3, b: Vec3): Vec3 =>
  [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
export const unit = (v: Vec3, fallback: Vec3 = [1, 0, 0]): Vec3 => length(v) > 1e-12 ? scale(v, 1 / length(v)) : fallback;
export function perpendicular(v: Vec3): Vec3 {
  return unit(cross(v, Math.abs(v[1]) < .8 ? [0, 1, 0] : [0, 0, 1]));
}
export function axisAngle(axis: Vec3, angle: number): Quat {
  const s = Math.sin(angle / 2), n = unit(axis);
  return [n[0] * s, n[1] * s, n[2] * s, Math.cos(angle / 2)];
}
export function swing(from: Vec3, to: Vec3): Quat {
  const a = unit(from), b = unit(to), d = clamp(dot(a, b), -1, 1);
  if (d > 1 - 1e-15) return [0, 0, 0, 1];
  if (d < -1 + 1e-12) return axisAngle(perpendicular(a), Math.PI);
  const c = cross(a, b);
  return normalize([c[0], c[1], c[2], 1 + d]);
}
