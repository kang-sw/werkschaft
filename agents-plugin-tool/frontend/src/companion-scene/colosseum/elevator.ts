import type { Three } from "../three-types.ts";

// Kinematic lift rig for the Colosseum companion. The rig is only the Object3D chain that carries
// the companion anchor up and down the shaft axis. It allocates no geometry, materials or canvases,
// and callers keep it out of the scene graph, so no lift mesh is ever drawn.

export interface LiftRigOptions {
  x: number; z: number; heading: number;
  levels: readonly [number, number, number];
}

export function createLiftRig(THREE: Three, { x, z, heading, levels }: LiftRigOptions) {
  const group = new THREE.Group();
  group.name = "elevator";
  group.position.set(x, 0, z);
  group.rotation.y = heading;

  const cabin = new THREE.Group();
  cabin.name = "cabin";
  group.add(cabin);

  // Avatar anchor: front-left of the cabin, turned to face the cabin eye.
  const anchor = new THREE.Object3D();
  anchor.name = "companion-anchor";
  anchor.position.set(-0.55, 0, -0.55);
  anchor.rotation.y = 0.58;
  cabin.add(anchor);

  const yMin = levels[0], yMax = levels[2];
  function update(elevY: number) {
    cabin.position.y = Math.min(yMax, Math.max(yMin, elevY));
  }

  update(yMin);
  return { group, cabin, anchor, update };
}
