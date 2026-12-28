import type { HeightGrid } from './place.ts';

// Grids are in the view plane. Columns run right (u), rows forward (v).
// (u0, v0) is the outer corner in metres, half a spacing before the first
// sample centre on both axes. Each dimension is even. Water is 0..255.
export type LandLightGrid = Omit<HeightGrid, 'west' | 'north'> & {
  u0: number;
  v0: number;
  water?: Uint8Array;
};

export type Levels<T> = readonly [T, T, T, T];

export type LandLightInput = {
  grids: Levels<LandLightGrid>; // Coarsest to finest. The caller retains all input buffers.
  eyeY: number; // Heights, eye and snow line share one vertical datum in metres.
  snowy: number;
  curve: number; // Effective curvature radius in metres, after any prior correction.
  yaw: number; // View yaw in radians.
  sun: readonly [number, number, number]; // Direction towards the sun in world x, y (up), z.
};

// Each grid retains its outer corner at half the width and height, twice
// the spacing. Five bytes per cell in row order: square-root encoded bounce
// RGB (255 * sqrt(4 * value)), open sky and sun visibility (0..255).
export type LandLightResult = Levels<Uint8Array>;
export type LandLightBackend = (input: LandLightInput) => Promise<LandLightResult>;
