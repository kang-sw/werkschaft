import { add, IDENTITY, multiply, rotate, inverse, eulerXYZ, scale } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { captureBaseline, fingerBones, FINGERS } from "./fk-baseline.ts";
import type { BaselineSource, BaselineSnapshot } from "./fk-baseline.ts";

interface Node { parent?: string; position: Vec3; rotation: Quat }
export function skeletonFixture() {
  const nodes: Record<string, Node> = {
    hips: { position: [0, 1, 0], rotation: IDENTITY },
    spine: { parent: "hips", position: [0, .2, 0], rotation: IDENTITY },
    chest: { parent: "spine", position: [0, .2, 0], rotation: IDENTITY },
    upperChest: { parent: "chest", position: [0, .1, 0], rotation: IDENTITY },
  };
  for (const side of ["left", "right"] as const) {
    const s = side === "left" ? 1 : -1;
    nodes[side + "Shoulder"] = { parent: "upperChest", position: [.08 * s, 0, 0], rotation: IDENTITY };
    nodes[side + "UpperArm"] = { parent: side + "Shoulder", position: [.1 * s, 0, 0], rotation: IDENTITY };
    nodes[side + "LowerArm"] = { parent: side + "UpperArm", position: [.45 * s, -.12, .06], rotation: IDENTITY };
    nodes[side + "Hand"] = { parent: side + "LowerArm", position: [.4 * s, -.08, -.06], rotation: IDENTITY };
    for (const [i, finger] of FINGERS.entries()) {
      const [a, b, c] = fingerBones(side, finger);
      nodes[a] = { parent: side + "Hand", position: [.07 * s, 0, (i - 2) * .025], rotation: IDENTITY };
      nodes[b] = { parent: a, position: [.04 * s, 0, 0], rotation: IDENTITY };
      nodes[c] = { parent: b, position: [.03 * s, 0, 0], rotation: IDENTITY };
    }
  }
  function world(name: string): { position: Vec3; rotation: Quat } {
    const node = nodes[name]!;
    const parent = node.parent ? world(node.parent) : { position: [0, 0, 0] as Vec3, rotation: IDENTITY };
    return { position: add(parent.position, rotate(node.position, parent.rotation)), rotation: multiply(parent.rotation, node.rotation) };
  }
  const tipOffsets = Object.fromEntries((["left", "right"] as const).flatMap(side => FINGERS.map(finger =>
    [fingerBones(side, finger)[2], [.03 * .65 * (side === "left" ? 1 : -1), 0, 0] as Vec3])));
  const source: BaselineSource = { tipOffsets, bone(name) {
    const node = nodes[name];
    if (!node) return undefined;
    return { worldPosition: () => world(name).position, worldRotation: () => world(name).rotation,
      localRotation: () => node.rotation, parentWorldRotation: () => node.parent ? world(node.parent).rotation : IDENTITY };
  } };
  return { nodes, source, world,
    capture: () => captureBaseline(source),
    apply(rotations: ReadonlyMap<string, Quat>) { for (const [name, rotation] of rotations) nodes[name]!.rotation = rotation; },
  };
}
export function fingertip(b: BaselineSnapshot, side = "left", finger = "index"): Vec3 {
  const name = side + finger[0]!.toUpperCase() + finger.slice(1) + "Distal";
  const distal = b.bones[name]!;
  return add(distal.worldPosition, rotate(b.tipOffsets[name]!, distal.worldRotation));
}

/** Palms-down VRM geometry, including optional unnamed root-parent adapters. */
export function anatomicalFixture(options: { vrm0?: boolean; nonHandParent?: boolean } = {}) {
  const fixture = skeletonFixture(), { nodes } = fixture;
  const tipOffsets: Record<string, Vec3> = {};
  for (const side of ["left", "right"] as const) {
    const sign = side === "left" ? 1 : -1;
    for (const [i, finger] of FINGERS.entries()) {
      const [a, b, c] = fingerBones(side, finger);
      const direction: Vec3 = finger === "thumb" ? [.7 * sign, -.25, .65] : [sign, 0, (.025 - i * .01)];
      const length = Math.hypot(...direction);
      nodes[a]!.position = finger === "thumb" ? [.025 * sign, -.01, .025] : [(.088 - i * .003) * sign, 0, .05 - i * .02];
      nodes[b]!.position = scale(direction, (finger === "thumb" ? .035 : .043 - i * .002) / length);
      nodes[c]!.position = scale(direction, (finger === "thumb" ? .03 : .029 - i * .001) / length);
      tipOffsets[c] = scale(nodes[c]!.position, .65);
    }
  }
  if (options.vrm0) {
    for (const node of Object.values(nodes)) node.position = [-node.position[0], node.position[1], -node.position[2]];
    for (const [name, v] of Object.entries(tipOffsets)) tipOffsets[name] = [-v[0], v[1], -v[2]];
  }
  if (options.nonHandParent) for (const side of ["left", "right"] as const) {
    for (const finger of ["index", "thumb"] as const) {
      const a = fingerBones(side, finger)[0], parent = side + finger + "Adapter";
      const rotation = eulerXYZ([23, 19, 17]);
      nodes[parent] = { parent: side + "Hand", position: [0, 0, 0], rotation };
      nodes[a]!.parent = parent;
      // Rotate every chain translation back so the rest WORLD geometry is unchanged.
      for (const name of fingerBones(side, finger)) nodes[name]!.position = rotate(nodes[name]!.position, inverse(rotation));
      const c = fingerBones(side, finger)[2];
      tipOffsets[c] = rotate(tipOffsets[c]!, inverse(rotation));
    }
  }
  const source: BaselineSource = { ...fixture.source, vrm0: options.vrm0, tipOffsets };
  return { ...fixture, source, capture: () => captureBaseline(source) };
}
