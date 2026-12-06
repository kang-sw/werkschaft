import { clamp, eulerXYZ, inverse, multiply, normalize } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { GizmoSlot } from "./gizmo.ts";
import { replaceStep, stepOptions } from "./ast.ts";

function checked(q: Quat): Quat {
  if (!q || q.length !== 4 || !q.every(Number.isFinite) || !Number.isFinite(Math.hypot(...q)) || Math.hypot(...q) < 1e-12) {
    throw new Error("Resolved orientation must be a finite nonzero quaternion");
  }
  return normalize(q);
}

/** math.ts composes Rx * Ry * Rz. Extract XYZ from that rotation matrix. */
export function quatToEulerXYZ(q: Quat): Vec3 {
  const [x, y, z, w] = checked(q);
  const m13 = clamp(2 * (x * z + w * y), -1, 1);
  const pitch = Math.asin(m13);
  const regular = Math.abs(m13) < 1 - 1e-12;
  const roll = regular ? Math.atan2(2 * (w * x - y * z), 1 - 2 * (x * x + y * y))
    : Math.atan2(2 * (y * z + w * x), 1 - 2 * (x * x + z * z));
  const yaw = regular ? Math.atan2(2 * (w * z - x * y), 1 - 2 * (y * y + z * z)) : 0;
  return [roll * 180 / Math.PI, pitch * 180 / Math.PI, yaw * 180 / Math.PI];
}

function literal(value: unknown): value is Vec3 {
  return Array.isArray(value) && value.length === 3 && value.every(v => typeof v === "number" && Number.isFinite(v));
}
export function rotationCapability(document: ClipV2Document, stepIndex: number, slot: GizmoSlot): { ok: true } | { ok: false; reason: string } {
  const step = document.steps[stepIndex];
  if (!step || (step[0] !== "prop" && step[0] !== "ik")) return { ok: false, reason: "js.companion.rig_studio.strip.reason.rotate_unsupported" };
  if (slot !== "target") return { ok: false, reason: "js.companion.rig_studio.strip.reason.rotate_pole" };
  const options = stepOptions(step)?.value;
  if (options && Object.hasOwn(options, "rot") && !literal(options.rot)) return { ok: false, reason: "js.companion.rig_studio.strip.reason.rot_expression" };
  if (options && Object.hasOwn(options, "aim") && !literal(options.aim)) return { ok: false, reason: "js.companion.rig_studio.strip.reason.aim_expression" };
  return { ok: true };
}

export function applyRotationEdit(document: ClipV2Document, stepIndex: number, slot: GizmoSlot, orientation: Quat, desired: Quat): ClipV2Document {
  const capability = rotationCapability(document, stepIndex, slot);
  if (!capability.ok) throw new Error(capability.reason);
  const step = document.steps[stepIndex]!;
  const options = stepOptions(step);
  const old = options?.value.rot;
  const base = multiply(checked(orientation), inverse(eulerXYZ(literal(old) ? old : [0, 0, 0])));
  const rot = quatToEulerXYZ(multiply(inverse(base), checked(desired))).map(angle => {
    const rounded = Math.round(angle * 1000) / 1000;
    return rounded === 0 ? 0 : rounded;
  });
  const next = step.slice();
  if (options) next[options.index] = { ...options.value, rot };
  else next.push({ rot });
  return replaceStep(document, stepIndex, next);
}
