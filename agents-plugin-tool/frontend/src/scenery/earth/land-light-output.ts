import { levelSources } from './land-light-bounce.ts';
import type { LightCells } from './land-light-cells.ts';
import { fillLevels, fillScratchBytes } from './land-light-fill.ts';
import { channels, gatherRows, openLevel, roomArrays, startGather, walkOf } from './land-light-gather.ts';
import type { GatherCounts } from './land-light-gather.ts';
import type { PreparedLandLight } from './land-light-prepare.ts';
import type { ShadedSun } from './land-light-sun.ts';
import type { LandLightInput, LandLightResult, Levels } from './land-light-types.ts';

/** Sources of coarser levels that are kept, 16 bytes each. The light does not depend on it. */
export const usualCacheEntries = 32768;

export type GatherStats = GatherCounts & {
  readonly packMs: number;
  readonly sourceMs: number; // Sources of whole levels. Those of the cache are part of walkMs.
  readonly walkMs: number;
  readonly fillMs: number;
  readonly rebuilt: number; // Sources worked out for the cache.
  readonly scratchBytes: number; // Arrays allocated here, without the result.
};

/**
 * Sky and bounce of all levels, then the finished bytes in new arrays. Needs the
 * cells of makeCells() and the return of shadeSun(), whose sun is only read.
 * Uses the bounce and codes of the storage again for each level, and the codes
 * once more at the end.
 */
export function gatherLight(input: LandLightInput, prepared: PreparedLandLight, cells: Levels<LightCells>, shaded: ShadedSun, cacheEntries = usualCacheEntries): { result: LandLightResult; stats: GatherStats } {
  let packMs = 0, sourceMs = 0, walkMs = 0, now = performance.now();
  const lap = () => { const last = now; now = performance.now(); return now - last; };
  const gather = startGather(input, prepared, cells, shaded, cacheEntries), { ground, cache, rows } = gather, { bounce } = prepared.storage;
  const result = emptyResult(cells), counts = { anchors: 0, fitted: 0, walked: 0 };
  cells.forEach(({ ny }, l) => {
    openLevel(gather, l);
    packMs += lap();
    levelSources(ground, l, bounce);
    sourceMs += lap();
    gatherRows(walkOf(gather, l, cells.map((_, m) => m === l ? bounce : null)), 0, ny, rows, result[l]!, counts);
    walkMs += lap();
  });
  finishLight(prepared, cells, shaded.sun, result);
  const fillMs = lap(), scratchBytes = roomArrays(gather).reduce((sum, part) => sum + part.byteLength, fillScratchBytes(cells));
  return { result, stats: { packMs, sourceMs, walkMs, fillMs, ...counts, rebuilt: cache.rebuilt, scratchBytes } };
}

/** New arrays for the light of all levels, each with a buffer of its own. */
export const emptyResult = (cells: Levels<LightCells>): LandLightResult => cells.map(({ nx, ny }) => new Uint8Array(channels * nx * ny)) as unknown as LandLightResult;

/** The last step, once all walks are done. The room of the codes is free then and holds both planes. */
export function finishLight({ storage: { codes } }: PreparedLandLight, cells: Levels<LightCells>, sun: Levels<Float32Array>, result: LandLightResult): void {
  const { buffer, byteOffset, length } = codes, largest = length / 4;
  fillLevels(cells, sun, [new Float32Array(buffer, byteOffset, largest), new Float32Array(buffer, byteOffset + 4 * largest, largest)], result);
}
