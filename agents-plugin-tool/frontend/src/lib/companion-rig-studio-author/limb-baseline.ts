import { discoverHumanoidBones } from "./bone-gizmo.ts";
import type { NormalizedHumanoid } from "./bone-gizmo.ts";
import type { BaselineSource, Side, HandRest, Finger, FingerRest } from "./fk-baseline.ts";
import { FINGERS, fingerBones, deriveHandRest } from "./fk-baseline.ts";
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
const rests = new WeakMap<object, NonNullable<BaselineSource["rest"]>>();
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
  let rest = rests.get(humanoid);
  if (!rest) {
    const cached: Partial<Record<Side, HandRest>> = {};
    const vector = (node: LimbNode): Vec3 | undefined => node.position && [node.position.x, node.position.y, node.position.z];
    for (const side of ["left", "right"] as const) {
      const hand = nodes.get(side + "Hand"), knuckles: Vec3[] = [];
      const fingers: Partial<Record<Finger, FingerRest>> = {};
      let direct = !!hand;
      for (const finger of FINGERS) {
        const [a, b, c] = fingerBones(side, finger);
        const root = nodes.get(a), middle = nodes.get(b), distal = nodes.get(c);
        if ((root && root.parent !== hand) || (middle && middle.parent !== root) || (distal && distal.parent !== middle)) direct = false;
        const rp = root && vector(root), mp = middle && vector(middle), dp = distal && vector(distal);
        if (finger !== "thumb" && rp) knuckles.push(rp);
        if (root && mp && dp && tipOffsets[c]) fingers[finger] = { segments: [mp, dp, tipOffsets[c]!] };
      }
      const value = direct ? deriveHandRest(side, knuckles, fingers) : undefined;
      if (value) cached[side] = value;
    }
    rest = Object.freeze(cached);
    rests.set(humanoid, rest);
  }
  return { vrm0, tipOffsets, rest, bone(name) {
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
