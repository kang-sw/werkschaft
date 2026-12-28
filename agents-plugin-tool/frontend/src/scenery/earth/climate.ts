import type { Point } from './place.ts';

/** January first. Temperatures in °C at the requested elevation, monthly totals in mm. */
export type Climate = {
  source: 'direct' | 'nearest' | 'latitude' | 'polar';
  cellHeight: number;
  height: number;
  t: readonly number[];
  rain: readonly number[];
};

export type ClimateTable = {
  at(point: Point, height: number): Climate;
};

export type ClimateResult =
  | { status: 'available'; table: ClimateTable }
  | { status: 'unavailable'; reason: string };

// The builder and the offline reader share these bounds. Each land cell has
// twelve temperatures, twelve precipitation totals and one mean elevation.
export const climateFormat = {
  version: 1, width: 720, height: 360, columns: 25,
  maxBytes: 600_000, path: '/s/earth-climate-v1.bin',
} as const;
