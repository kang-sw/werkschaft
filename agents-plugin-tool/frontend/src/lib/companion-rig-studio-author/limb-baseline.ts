import { discoverHumanoidBones } from "./bone-gizmo.ts";
import type { NormalizedHumanoid } from "./bone-gizmo.ts";
import type { BaselineSource } from "./fk-baseline.ts";
import { FINGERS, fingerBones } from "./fk-baseline.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";

interface Quaternion {
  toArray(): number[];
  clone?(): Quaternion;
}
export interface LimbNode {
  quaternion: Quaternion;
  position?: { x: number; y: number; z: number };
  matrixWorld?: { elements: ArrayLike<number> };
  parent?: LimbNode | null;
  updateWorldMatrix?(parents: boolean, children: boolean): void;
  getWorldQuaternion?(target: Quaternion): Quaternion;
}
const offsets = new WeakMap<object, Readonly<Record<string, Vec3>>>();
function worldRotation(node: LimbNode): Quat {
  return node.getWorldQuaternion!(node.quaternion.clone!()).toArray() as unknown as Quat;
}
/** Local translations are rest geometry: authoring changes rotations, never finger translations. */
export function limbBaseline(humanoid: NormalizedHumanoid<LimbNode>, vrm0 = false): BaselineSource {
  const nodes = discoverHumanoidBones(humanoid);
  let tipOffsets = offsets.get(humanoid);
  if (!tipOffsets) {
    const cached: Record<string, Vec3> = Object.create(null);
    for (const side of ["left", "right"] as const) for (const finger of FINGERS) {
      const name = fingerBones(side, finger)[2], local = nodes.get(name)?.position;
      if (local) cached[name] = Object.freeze([local.x * .65, local.y * .65, local.z * .65]) as Vec3;
    }
    tipOffsets = Object.freeze(cached);
    offsets.set(humanoid, tipOffsets);
  }
  return { vrm0, tipOffsets, bone(name) {
    const node = nodes.get(name);
    if (!node?.matrixWorld || !node.getWorldQuaternion || !node.quaternion.clone) return;
    node.updateWorldMatrix?.(true, false);
    return {
      worldPosition() {
        const e = node.matrixWorld!.elements;
        return [e[12]!, e[13]!, e[14]!];
      },
      worldRotation: () => worldRotation(node),
      localRotation: () => node.quaternion.toArray() as unknown as Quat,
      parentWorldRotation: () => node.parent?.getWorldQuaternion && node.parent.quaternion.clone
        ? worldRotation(node.parent) : [0, 0, 0, 1],
    };
  } };
}
