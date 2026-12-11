import { add, multiply, normalize, rotate, scale, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { axisAngle, cross, dot, length, perpendicular, unit } from "./ik-geometry.ts";
import type { LimbState } from "./limb-transaction.ts";
import type { Side } from "./fk-baseline.ts";

/**
 * Extension (pole) handle distance as a fraction of the limb's reach (upper + lower length).
 * 0.35 keeps the handle clear of the elbow mesh on adult and chibi rigs without leaving the frame.
 */
export const EXTENSION_FACTOR = 0.35;
/** Pointer travel (px) before a press becomes a drag transaction; below it a press is a click. */
export const DRAG_THRESHOLD_PX = 3;

export interface Ray { readonly origin: Vec3; readonly direction: Vec3 }
export type AxisIndex = 0 | 1 | 2;
export type DragLock = { readonly kind: "free" } | { readonly kind: "axis" | "plane"; readonly axis: AxisIndex };
export interface SwivelBasis { readonly center: Vec3; readonly axis: Vec3; readonly u: Vec3; readonly v: Vec3 }
export interface DragSession { readonly anchor: Vec3; readonly press: Ray; readonly forward: Vec3 }
export type Disclosure = "hidden" | "dot" | "full";
export interface SideDisclosure { readonly arm: Disclosure; readonly tips: boolean }

const AXES: readonly Vec3[] = [[1, 0, 0], [0, 1, 0], [0, 0, 1]];
const finite = (v: readonly number[]) => v.every(Number.isFinite);
const finiteOr = (v: Vec3, fallback: Vec3): Vec3 => finite(v) ? v : fallback;

/** Unit direction from the shoulder–wrist line toward the elbow; finite even for a straight arm. */
export function bendDirection(shoulder: Vec3, wrist: Vec3, elbow: Vec3): Vec3 {
  const axis = unit(sub(wrist, shoulder), [0, -1, 0]), rel = sub(elbow, shoulder);
  const off = sub(rel, scale(axis, dot(rel, axis)));
  return finiteOr(length(off) > 1e-9 ? unit(off) : perpendicular(axis), [0, 0, 1]);
}

/** H = P + d·normalize(P − elbow), d = factor · (|shoulder−elbow| + |elbow−wrist|). */
export function extensionHandle(pole: Vec3, elbow: Vec3, shoulder: Vec3, wrist: Vec3, factor = EXTENSION_FACTOR): Vec3 {
  const reach = length(sub(elbow, shoulder)) + length(sub(wrist, elbow)), away = sub(pole, elbow);
  const direction = length(away) > 1e-6 ? unit(away) : bendDirection(shoulder, wrist, elbow);
  return finiteOr(add(pole, scale(direction, factor * reach)), pole);
}

/** Ring frame about `axis` through `center`; u is `toward` flattened onto the ring plane. */
export function ringBasis(center: Vec3, axis: Vec3, toward: Vec3): SwivelBasis {
  const a = finiteOr(unit(axis, [0, -1, 0]), [0, -1, 0]), off = sub(toward, scale(a, dot(toward, a)));
  const u = finiteOr(length(off) > 1e-9 ? unit(off) : perpendicular(a), [0, 0, 1]);
  const v = finiteOr(unit(cross(a, u), perpendicular(u)), [1, 0, 0]);
  return { center: finiteOr(center, [0, 0, 0]), axis: a, u, v };
}

/** Ring frame for the elbow swivel: +angle rotates u toward v about axis, matching the solver. */
export function swivelBasis(shoulder: Vec3, wrist: Vec3, elbow: Vec3): SwivelBasis {
  return ringBasis(elbow, sub(wrist, shoulder), sub(elbow, shoulder));
}

export function rayPlane(ray: Ray, point: Vec3, normal: Vec3, minCos = 1e-6): Vec3 | undefined {
  const d = unit(ray.direction), denom = dot(d, normal);
  if (Math.abs(denom) < minCos) return;
  const hit = add(ray.origin, scale(d, dot(sub(point, ray.origin), normal) / denom));
  return finite(hit) ? hit : undefined;
}

/** Projection for one ring gesture, chosen once at press: the ring plane seen from the side
 * the press ray faced, or the screen plane when the press was near grazing. */
export type RingMode = { readonly plane: "ring"; readonly facing: 1 | -1 } | { readonly plane: "screen" };
export function ringMode(basis: SwivelBasis, ray: Ray): RingMode {
  const facing = dot(unit(ray.direction), basis.axis);
  return Math.abs(facing) >= .05 ? { plane: "ring", facing: facing > 0 ? 1 : -1 } : { plane: "screen" };
}

/** Signed pointer angle in a fixed projection; never switch planes during a gesture. */
export function ringAngle(basis: SwivelBasis, ray: Ray, forward: Vec3, mode: RingMode = ringMode(basis, ray)): number | undefined {
  // A ray past grazing incidence meets the ring plane from the other side, where the hit
  // jumps through infinity and the angle flips by pi; skipping it holds the last angle.
  if (mode.plane === "ring" && dot(unit(ray.direction), basis.axis) * mode.facing <= 0) return;
  const hit = rayPlane(ray, basis.center, mode.plane === "ring" ? basis.axis : unit(forward, [0, 0, -1]));
  if (!hit) return;
  const rel = sub(hit, basis.center), flat = sub(rel, scale(basis.axis, dot(rel, basis.axis)));
  if (length(flat) < 1e-9) return;
  return Math.atan2(dot(flat, basis.v), dot(flat, basis.u));
}

/** Fixed screen tangent: displacement stays continuous even when the ring is edge-on.
 * Use the physical knob offset for handedness, and a finite world radius for sensitivity. */
export function screenRingDrag(basis: SwivelBasis, press: Ray, forward: Vec3, radius: number,
  toward: Vec3 = basis.u): (ray: Ray) => number | undefined {
  const normal = unit(forward, [0, 0, -1]);
  const origin = rayPlane(press, basis.center, normal);
  const projected = (v: Vec3) => sub(v, scale(normal, dot(v, normal)));
  const velocity = projected(cross(basis.axis, toward));
  const radial = origin ? sub(origin, basis.center) : projected(toward);
  const fallback = cross(normal, projected(basis.axis));
  const tangent = unit(length(velocity) > 1e-9 ? velocity
    : length(radial) > 1e-9 ? cross(normal, radial) : fallback, perpendicular(normal));
  const size = Math.max(1e-6, radius);
  return ray => {
    const hit = rayPlane(ray, basis.center, normal);
    return origin && hit ? dot(sub(hit, origin), tangent) / size : undefined;
  };
}

/** Nearest equivalent of `next` to `previous`, so a ring drag accumulates past ±π. */
export function unwrapAngle(previous: number, next: number): number {
  return next + 2 * Math.PI * Math.round((previous - next) / (2 * Math.PI));
}

/** Blender convention: X/Y/Z locks to that world axis; Shift+X/Y/Z locks to the plane excluding it. */
export function dragLock(axisKey: string | null | undefined, shift: boolean): DragLock {
  const axis = axisKey === "x" ? 0 : axisKey === "y" ? 1 : axisKey === "z" ? 2 : -1;
  if (axis < 0) return { kind: "free" };
  return { kind: shift ? "plane" : "axis", axis: axis as AxisIndex };
}

export function beginDrag(anchor: Vec3, press: Ray, forward: Vec3): DragSession {
  return { anchor, press, forward: finiteOr(unit(forward, [0, 0, -1]), [0, 0, -1]) };
}

function freeDelta(s: DragSession, ray: Ray): Vec3 {
  const from = rayPlane(s.press, s.anchor, s.forward), to = rayPlane(ray, s.anchor, s.forward);
  return from && to ? sub(to, from) : [0, 0, 0];
}

function lineParameter(anchor: Vec3, axis: Vec3, ray: Ray): number | undefined {
  const d = unit(ray.direction), w = sub(anchor, ray.origin), b = dot(axis, d);
  const denom = 1 - b * b;
  if (denom < 1e-4) return;
  return (b * dot(d, w) - dot(axis, w)) / denom;
}

/**
 * Cascadeur-style direct drag. The delta is always measured from the press under the current
 * lock, so changing the held axis key mid-drag never jumps. Degenerate views fall back to the
 * camera-plane delta projected onto the lock.
 */
export function dragPosition(s: DragSession, ray: Ray, lock: DragLock = { kind: "free" }): Vec3 {
  let delta: Vec3;
  if (lock.kind === "free") delta = freeDelta(s, ray);
  else {
    const axis = AXES[lock.axis]!;
    if (lock.kind === "axis") {
      const t0 = lineParameter(s.anchor, axis, s.press), t1 = lineParameter(s.anchor, axis, ray);
      delta = t0 !== undefined && t1 !== undefined ? scale(axis, t1 - t0) : scale(axis, dot(freeDelta(s, ray), axis));
    } else {
      const from = rayPlane(s.press, s.anchor, axis, .02), to = rayPlane(ray, s.anchor, axis, .02);
      const free = freeDelta(s, ray);
      delta = from && to ? sub(to, from) : sub(free, scale(axis, dot(free, axis)));
    }
  }
  return finiteOr(add(s.anchor, delta), s.anchor);
}

/** World size of one pixel at `depth` along the view; used for screen-constant handle scale. */
export function worldPerPixel(camera: { isOrthographicCamera?: boolean; fov?: number; zoom?: number; top?: number; bottom?: number },
  depth: number, heightPx: number): number {
  const zoom = camera.zoom && camera.zoom > 0 ? camera.zoom : 1, h = heightPx > 0 ? heightPx : 1;
  const span = camera.isOrthographicCamera ? Math.abs((camera.top ?? 1) - (camera.bottom ?? -1))
    : 2 * Math.max(1e-4, depth) * Math.tan(((camera.fov ?? 50) * Math.PI / 180) / 2);
  const out = span / zoom / h;
  return Number.isFinite(out) && out > 0 ? out : 1e-3;
}

/** Focus-driven disclosure: the focused limb shows its full set; others collapse to one dot. */
export function limbDisclosure(state: Pick<LimbState, "focus" | "handFocus" | "fingers" | "handles">, visible: boolean): Record<Side, SideDisclosure> {
  const one = (side: Side): SideDisclosure => {
    const wrist = state.handles.find(h => h.id === `wrist:${side}`);
    if (!visible || !wrist?.available) return { arm: "hidden", tips: false };
    const arm: Disclosure = state.focus === side ? "full" : "dot";
    return { arm, tips: arm === "full" && state.handFocus === side && state.fingers };
  };
  return { left: one("left"), right: one("right") };
}

/** Handlebar frame: stem along the back of the hand (+Y), crossbar across the palm (+Z). */
export function palmStem(rotation: Quat): Vec3 { return rotate([0, 1, 0], rotation); }
export function palmCrossbar(rotation: Quat): Vec3 { return rotate([0, 0, 1], rotation); }

/** Camera-plane trackball displacement, premultiplied in world space. */
export function palmTilt(start: Quat, delta: Vec3, forward: Vec3, radius: number): Quat {
  if (!finite(delta) || !Number.isFinite(radius) || radius <= 0) return start;
  const f = unit(forward, [0, 0, -1]), screen = sub(delta, scale(f, dot(delta, f))), distance = length(screen);
  if (distance === 0) return start;
  const q = normalize(multiply(axisAngle(unit(cross(screen, f)), Math.min(Math.PI, distance / radius)), start));
  return finite(q) ? q : start;
}

/** Forearm direction, falling back through the hand direction to its stem. */
export function rollAxis(wrist: Vec3, elbow: Vec3 | undefined, palm: Vec3, stem: Vec3): Vec3 {
  const forearm = elbow && sub(wrist, elbow);
  if (forearm && length(forearm) >= 1e-9) return unit(forearm);
  const hand = sub(palm, wrist);
  return length(hand) >= 1e-9 ? unit(hand) : unit(stem);
}

/** Roll: twist the hand about the forearm axis by the ring angle swept by the roll knob. */
export function palmRoll(start: Quat, forearm: Vec3, angle: number): Quat {
  const q = normalize(multiply(axisAngle(forearm, angle), start));
  return finite(q) ? q : start;
}
