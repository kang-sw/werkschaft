import { add, inverse, multiply, rotate, scale, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { fingerBones } from "./fk-baseline.ts";
import type { BaselineSnapshot, Finger, Side } from "./fk-baseline.ts";
import { axisAngle, cross, dot, unit } from "./ik-geometry.ts";

export const radians = Math.PI / 180;
/** Independent test oracle: explicit anatomical axes and direct serial-chain FK. */
export function fingerOracle(b: BaselineSnapshot, side: Side, finger: Finger) {
  const names = fingerBones(side, finger), root = b.bones[names[0]]!, hand = b.bones[side + "Hand"]!;
  const rest = b.hands[side]!, segments = rest.fingers[finger]!.segments;
  const transform = multiply(inverse(root.parentWorldRotation), hand.worldRotation);
  const n = rotate(rest.palmNormal, transform), a = rotate(rest.across, transform), d0 = unit(segments[0]);
  const np = unit(sub(n, scale(d0, dot(n, d0)))), x = unit(cross(d0, np));
  const sigma = dot(x, a) >= 0 ? 1 : -1, u = scale(x, sigma);
  const rho = dot(cross(d0, u), scale(np, -1)) >= 0 ? 1 : -1;
  const hingeToward = finger === "thumb" ? add(scale(u, Math.sqrt(3) / 2), scale(np, .5)) : n;
  const frames = segments.map((s, i) => {
    const d = unit(s), t = i === 0 ? n : hingeToward, f = unit(cross(d, t));
    return [f, cross(d, f), d] as const;
  });
  const quats = (theta: readonly number[]): Quat[] => frames.map((f, i) => {
    let [bend, splay, roll] = theta.slice(i * 3, i * 3 + 3) as [number, number, number];
    if (finger === "thumb" && i === 0) {
      splay *= sigma;
      roll += rho * (.4 * bend + .3 * Math.max(0, theta[1]!));
    }
    return multiply(multiply(axisAngle(f[0], bend), axisAngle(f[1], splay)), axisAngle(f[2], roll));
  });
  const decode = (q: readonly Quat[]) => {
    const theta = frames.flatMap((f, i) => {
      const rotatedZ = rotate(f[2], q[i]!), rotatedY = rotate(f[1], q[i]!), rotatedX = rotate(f[0], q[i]!);
      return [Math.atan2(-dot(f[1], rotatedZ), dot(f[2], rotatedZ)),
        Math.asin(Math.max(-1, Math.min(1, dot(f[0], rotatedZ)))),
        Math.atan2(-dot(f[0], rotatedY), dot(f[0], rotatedX))];
    });
    if (finger === "thumb") {
      theta[1] = theta[1]! * sigma;
      theta[2] = theta[2]! - rho * (.4 * theta[0]! + .3 * Math.max(0, theta[1]!));
    }
    return theta;
  };
  const localTip = (q: readonly Quat[]): Vec3 => {
    let p: Vec3 = [0, 0, 0];
    let world: Quat = [0, 0, 0, 1];
    for (let i = 0; i < 3; i++) { world = multiply(world, q[i]!); p = add(p, rotate(segments[i]!, world)); }
    return p;
  };
  const worldTip = (q: readonly Quat[]) => add(root.worldPosition, rotate(localTip(q), root.parentWorldRotation));
  const rotations = (theta: readonly number[]) => new Map(names.map((name, i) => [name, quats(theta)[i]!]));
  return { names, n, np, u, rho, sigma, frames, quats, decode, localTip, worldTip, rotations };
}
