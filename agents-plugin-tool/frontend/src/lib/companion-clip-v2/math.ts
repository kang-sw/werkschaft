export type Vec3 = readonly [number, number, number];
export type Quat = readonly [number, number, number, number];

export const ZERO: Vec3 = [0, 0, 0];
export const IDENTITY: Quat = [0, 0, 0, 1];
const HALF_RAD = Math.PI / 360;

export function clamp(value: number, lo = 0, hi = 1): number {
  return Math.min(Math.max(value, lo), hi);
}

export function lerp(a: number, b: number, weight: number): number {
  return a + (b - a) * weight;
}

export function mixVec(a: Vec3, b: Vec3, weight: number): Vec3 {
  return [lerp(a[0], b[0], weight), lerp(a[1], b[1], weight), lerp(a[2], b[2], weight)];
}

export function add(a: Vec3, b: Vec3): Vec3 {
  return [a[0] + b[0], a[1] + b[1], a[2] + b[2]];
}

export function sub(a: Vec3, b: Vec3): Vec3 {
  return [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
}

export function scale(v: Vec3, amount: number): Vec3 {
  return [v[0] * amount, v[1] * amount, v[2] * amount];
}

export function multiply(a: Quat, b: Quat): Quat {
  const [x, y, z, w] = a;
  const [u, v, s, t] = b;
  return [
    w * u + x * t + y * s - z * v,
    w * v - x * s + y * t + z * u,
    w * s + x * v - y * u + z * t,
    w * t - x * u - y * v - z * s,
  ];
}

export function inverse([x, y, z, w]: Quat): Quat {
  return [-x, -y, -z, w];
}

export function rotate([x, y, z]: Vec3, rotation: Quat): Vec3 {
  const result = multiply(multiply(rotation, [x, y, z, 0]), inverse(rotation));
  return [result[0], result[1], result[2]];
}

export function normalize(q: Quat): Quat {
  const length = Math.hypot(...q);
  return [q[0] / length, q[1] / length, q[2] / length, q[3] / length];
}

export function eulerXYZ([x, y, z]: Vec3): Quat {
  const sx = Math.sin(x * HALF_RAD);
  const sy = Math.sin(y * HALF_RAD);
  const sz = Math.sin(z * HALF_RAD);
  const cx = Math.cos(x * HALF_RAD);
  const cy = Math.cos(y * HALF_RAD);
  const cz = Math.cos(z * HALF_RAD);
  return [
    sx * cy * cz + cx * sy * sz,
    cx * sy * cz - sx * cy * sz,
    cx * cy * sz + sx * sy * cz,
    cx * cy * cz - sx * sy * sz,
  ];
}

export function slerp(a: Quat, b: Quat, weight: number): Quat {
  let dot = a[0] * b[0] + a[1] * b[1] + a[2] * b[2] + a[3] * b[3];
  const sign = dot < 0 ? -1 : 1;
  dot *= sign;
  if (dot > 0.9995) {
    return normalize([
      lerp(a[0], sign * b[0], weight),
      lerp(a[1], sign * b[1], weight),
      lerp(a[2], sign * b[2], weight),
      lerp(a[3], sign * b[3], weight),
    ]);
  }
  const angle = Math.acos(clamp(dot, -1, 1));
  const denom = Math.sin(angle);
  const from = Math.sin((1 - weight) * angle) / denom;
  const to = sign * Math.sin(weight * angle) / denom;
  return [
    from * a[0] + to * b[0],
    from * a[1] + to * b[1],
    from * a[2] + to * b[2],
    from * a[3] + to * b[3],
  ];
}

export function mirrorRotation([x, y, z, w]: Quat): Quat {
  return [x, -y, -z, w];
}

export function toVrm0([x, y, z, w]: Quat): Quat {
  return [-x, y, -z, w];
}

export function ease(fraction: number, name = "ease_in_out"): number {
  const u = clamp(fraction);
  switch (name) {
    case "ease_in": return u ** 3;
    case "ease_out": return 1 - (1 - u) ** 3;
    case "ease_in_out": return u < 0.5 ? 4 * u ** 3 : 1 - (-2 * u + 2) ** 3 / 2;
    case "ease_out_back": return 1 + 2.70158 * (u - 1) ** 3 + 1.70158 * (u - 1) ** 2;
    case "spring": return 1 - Math.cos(u * Math.PI * 4.5) * Math.exp(-u * 6);
    case "step": return u === 1 ? 1 : 0;
    default: return u;
  }
}
