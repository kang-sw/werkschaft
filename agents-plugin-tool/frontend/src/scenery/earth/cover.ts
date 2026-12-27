import type { Land, WaterArea, WaterLine } from './place.ts';

/** Evidence at a spot on the complete map. All distances and elevations are metres.
 * Undefined distances mean no such feature was found. Missing samples give no slope or relief.
 */
export type Site = {
  east: number;
  north: number;
  height: number;
  slope?: number;
  /** Height above the wider ground. Negative in a hollow. */
  relief?: number;
  /** North component of the direction downhill, from -1 to 1. */
  downhillNorth?: number;
  land: readonly Land['kind'][];
  building: boolean;
  area?: Pick<WaterArea, 'kind' | 'intermittent'>;
  flow?: Pick<WaterLine, 'kind' | 'intermittent'>;
  settlementDistance?: number;
  farmRoadDistance?: number;
  waterDistance?: number;
  seaDistance?: number;
  sandDistance?: number;
  mouthDistance?: number;
};

/** The source of an answer at a spot. The climate cell has its own source. */
export type Answer<T> = { value: T; source: 'map' | 'rule'; reason: string };
