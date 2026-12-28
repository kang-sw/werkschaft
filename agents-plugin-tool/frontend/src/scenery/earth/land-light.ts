import { makeCells } from './land-light-cells.ts';
import { gatherLight } from './land-light-output.ts';
import type { GatherStats } from './land-light-output.ts';
import { prepareLandLight } from './land-light-prepare.ts';
import type { PreparedLandLight } from './land-light-prepare.ts';
import { shadeSun } from './land-light-sun.ts';
import type { SunStats } from './land-light-sun.ts';
import type { LandLightBackend, LandLightInput, LandLightResult } from './land-light-types.ts';

export { landLightWorkers } from './land-light-workers.ts';
export type { LandLightBackend, LandLightGrid, LandLightInput, LandLightResult, Levels } from './land-light-types.ts';

export type LandLightStats = {
  readonly prepareMs: number;
  readonly markMs: number; // What each light cell needs.
  readonly sunMs: number; // All of the sun, with the packing in `sun`.
  readonly gatherMs: number; // Sky, bounce and the finished bytes, with all parts in `gather`.
  readonly sun: SunStats;
  readonly gather: GatherStats;
  readonly scratchBytes: number; // Arrays held at the peak, without the grids of the caller and the result.
};

/**
 * The light of the land: bounce, open sky and sun shadow for four grids of
 * heights. Only reads the input and returns new arrays, each with a buffer of its
 * own. Rejects with a RangeError what it cannot work out.
 *
 * A sample equal to noData is unknown ground, never height 0. A walk asks the
 * coarser levels for the height there. If none knows it, nothing is there that
 * could hide the sun or the sky or throw light back. A light cell with such a
 * sample among its own four has no light of its own and takes that of the level
 * before, the coarsest one that of the next. Where no level has any, the bytes
 * are 0, 0, 0, 230 and 255: no bounce, an open sky and full sun.
 *
 * Another backend takes the same input and gives the same kind of result:
 * landLightWorkers() with two helpers, byte for byte, or one on the graphics card.
 */
export const landLight = async (input: LandLightInput, backend: LandLightBackend = onThisThread): Promise<LandLightResult> => backend(input);

const onThisThread: LandLightBackend = async input => workOutLandLight(input).result;

/** All of it at once on this thread, and how long the parts took. */
export function workOutLandLight(input: LandLightInput): { result: LandLightResult; stats: LandLightStats } {
  const start = performance.now(), prepared = prepareLandLight(input), prepareMs = performance.now() - start, { result, stats } = lightPrepared(input, prepared);
  return { result, stats: { prepareMs, ...stats } };
}

/** The same after prepareLandLight(). Overwrites its storage and the use weights in there. */
export function lightPrepared(input: LandLightInput, prepared: PreparedLandLight, cacheEntries?: number): { result: LandLightResult; stats: Omit<LandLightStats, 'prepareMs'> } {
  const start = performance.now(), cells = makeCells(prepared), marked = performance.now(), shaded = shadeSun(input, prepared, cells), lit = performance.now();
  const { result, stats: gather } = gatherLight(input, prepared, cells, shaded, cacheEntries), end = performance.now();
  const scratchBytes = prepared.scratchBytes + gather.scratchBytes + cells.reduce((sum, { todo }) => sum + todo.byteLength, 0);
  return { result, stats: { markMs: marked - start, sunMs: lit - marked, gatherMs: end - lit, sun: shaded.stats, gather, scratchBytes } };
}
