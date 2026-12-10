import type { Quat } from "../companion-clip-v2/math.ts";

export type BoneRotation = [number, number, number];
/** Standard clip-v2 XYZ Euler degrees, independent of the VRM version. */
export type HumanoidPose = Record<string, BoneRotation>;
export interface BoneGizmoEdit {
  bone: string;
  rotation: BoneRotation;
  /** Standard clip-v2 hips offset: (world - base.hips) / hipsHeightRatio; translation edits only. */
  position?: BoneRotation;
}
export interface NormalizedHumanoid<Node> {
  getNormalizedBoneNode(name: string): Node | null | undefined;
}

export const HUMANOID_BONES: readonly string[] = Object.freeze([
  "hips", "spine", "chest", "upperChest", "neck", "head", "leftEye", "rightEye", "jaw",
  ...["left", "right"].flatMap(side => [
    "UpperLeg", "LowerLeg", "Foot", "Toes", "Shoulder", "UpperArm", "LowerArm", "Hand",
    "ThumbMetacarpal", "ThumbProximal", "ThumbDistal",
    ...["Index", "Middle", "Ring", "Little"].flatMap(finger =>
      ["Proximal", "Intermediate", "Distal"].map(segment => finger + segment)),
  ].map(part => side + part)),
]);
const names = new Set(HUMANOID_BONES);

/** Raw humanBones entries can exist without normalized nodes; only normalized nodes are editable. */
export function discoverHumanoidBones<Node>(humanoid: NormalizedHumanoid<Node> | null | undefined): Map<string, Node> {
  const found = new Map<string, Node>();
  if (humanoid) for (const name of HUMANOID_BONES) {
    const node = humanoid.getNormalizedBoneNode(name);
    if (node) found.set(name, node);
  }
  return found;
}

export function mirrorBone(name: string): string {
  if (name.startsWith("left")) return "right" + name.slice(4);
  if (name.startsWith("right")) return "left" + name.slice(5);
  return name;
}

export function copyPose(pose: Readonly<HumanoidPose>): HumanoidPose {
  const copy: HumanoidPose = {};
  for (const name of HUMANOID_BONES) {
    const value = pose[name];
    if (value && value.length === 3 && value.every(Number.isFinite)) copy[name] = [...value];
  }
  return copy;
}

/** Reflect across the sagittal plane: swap sides and reverse yaw/roll handedness. */
export function mirrorPose(pose: Readonly<HumanoidPose>): HumanoidPose {
  const mirrored: HumanoidPose = {};
  for (const [name, [x, y, z]] of Object.entries(copyPose(pose))) {
    mirrored[mirrorBone(name)] = [x, -y || 0, -z || 0];
  }
  return mirrored;
}

export function resetPose(pose: Readonly<HumanoidPose>, bone?: string | null): HumanoidPose {
  const reset = copyPose(pose);
  if (bone) {
    if (names.has(bone) && Object.hasOwn(reset, bone)) reset[bone] = [0, 0, 0];
  } else for (const name of Object.keys(reset)) reset[name] = [0, 0, 0];
  return reset;
}

/** Merge a detached clipboard into the bones the current rig actually has. */
export function pastePose(pose: Readonly<HumanoidPose>, clipboard: Readonly<HumanoidPose>, available: Iterable<string> = Object.keys(pose)): HumanoidPose {
  const pasted = copyPose(pose), allowed = new Set(available);
  for (const [name, value] of Object.entries(copyPose(clipboard))) if (allowed.has(name)) pasted[name] = value;
  return pasted;
}

/** Inverse of the playback engine's VRM0 quaternion conjugation, then XYZ Euler extraction. */
export function normalizedBoneRotation(quaternion: readonly number[], vrm0 = false): BoneRotation {
  const sign = vrm0 ? -1 : 1;
  let [x = 0, y = 0, z = 0, w = 1] = quaternion;
  const length = Math.hypot(x, y, z, w);
  if (!Number.isFinite(length) || length < 1e-12) return [0, 0, 0];
  x = x * sign / length; y /= length; z = z * sign / length; w /= length;
  return quaternionEulerXYZ([x, y, z, w]);
}

/** XYZ extraction for normalized quaternions, shared by both serializers. */
export function quaternionEulerXYZ([x, y, z, w]: Quat): BoneRotation {
  const m13 = Math.max(-1, Math.min(1, 2 * (x * z + w * y)));
  const pitch = Math.asin(Math.max(-1, Math.min(1, m13)));
  const locked = Math.abs(m13) >= 1 - 1e-12;
  const roll = locked ? Math.atan2(2 * (y * z + w * x), 1 - 2 * (x * x + z * z))
    : Math.atan2(2 * (w * x - y * z), 1 - 2 * (x * x + y * y));
  const yaw = locked ? 0 : Math.atan2(2 * (w * z - x * y), 1 - 2 * (y * y + z * z));
  const degrees = 180 / Math.PI;
  return [roll * degrees, pitch * degrees, yaw * degrees];
}

/** Convert a world-space proxy quaternion to the selected normalized node's local quaternion. */
export function localBoneQuaternion(world: Quat, parent: Quat): Quat {
  const [x, y, z, w] = parent;
  const norm = x * x + y * y + z * z + w * w;
  if (!Number.isFinite(norm) || norm < 1e-12) throw new Error("Invalid bone parent rotation");
  const [a, b, c, d] = world;
  return [(-x * d + w * a - y * c + z * b) / norm,
    (-y * d + w * b - z * a + x * c) / norm,
    (-z * d + w * c - x * b + y * a) / norm,
    (w * d + x * a + y * b + z * c) / norm];
}
