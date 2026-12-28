import { centre } from './land-light-heights.ts';
import { cellAt, needsGather, needsSun, todoOf } from './land-light-cells.ts';
import type { LightCells } from './land-light-cells.ts';
import { channels } from './land-light-gather.ts';
import type { LandLightResult, Levels } from './land-light-types.ts';

// The last step of the land light: cells without light of their own take that of
// the level before, and all five values become bytes. Rounds to float32 where
// the reference does.
const f = Math.fround;
const sunChannel = 4;
/** Light beyond all levels, by channel. */
const beyond: readonly number[] = [0, 0, 0, 230, 255];

/** Bytes of the short lines fillLevels() makes. */
export const fillScratchBytes = (cells: Levels<LightCells>): number => 8 * Math.max(...cells.map(own => own.nx));

/**
 * Completes `result`, which holds the four gathered bytes of the cells with
 * needsGather. `sun` is only read. Both `planes` need room for one value per
 * cell of the largest level. They hold one channel of two levels in turn, so a
 * level takes the values of the one before with their fractions.
 */
export function fillLevels(cells: Levels<LightCells>, sun: Levels<Float32Array>, planes: readonly [Float32Array, Float32Array], result: LandLightResult): void {
  const widest = Math.max(...cells.map(own => own.nx)), columns = new Int32Array(widest), parts = new Float32Array(widest);
  for (let c = 0; c < channels; c++) {
    let [before, now] = planes;
    for (let l = 1; l < 4; l++) {
      fillLevel(cells[l]!, l > 1 ? cells[l - 1]! : null, c, sun[l]!, before, now, result[l]!, columns, parts);
      [before, now] = [now, before]; // Now `before` is this level.
      if (l === 1) fillCoarsest(cells[0], cells[1], c, sun[0], before, result[0], columns);
    }
  }
}

/** Place between the cells of a level. With a single one all lies on it. */
const place = (at: number, start: number, perMetre: number, count: number): number => Math.max(Math.min(f(f(f(at - start) * perMetre) - 0.5), f(count - f(1.001))), 0);

/** One channel of a level: the mean of the four cells around in the level before, or the light beyond without one. */
function fillLevel(own: LightCells, coarse: LightCells | null, c: number, sun: Float32Array, before: Float32Array, now: Float32Array, out: Uint8Array, columns: Int32Array, parts: Float32Array): void {
  const { nx, ny } = own, bit = c === sunChannel ? needsSun : needsGather, wide = coarse ? coarse.nx : 1, step = wide > 1 ? 1 : 0, constant = beyond[c]!;
  if (coarse) for (let x = 0; x < nx; x++) {
    const at = place(centre(own.u0, own.dx, x), coarse.u0, coarse.perMetre, wide);
    columns[x] = at;
    parts[x] = at - columns[x]!;
  }
  for (let y = 0, k = 0; y < ny; y++) {
    const at = coarse ? place(centre(own.v0, own.dx, y), coarse.v0, coarse.perMetre, coarse.ny) : 0, j = at | 0, up = at - j, down = f(1 - up);
    const row = j * wide, next = coarse && j + 1 < coarse.ny ? wide : 0;
    for (let x = 0; x < nx; x++, k++) {
      let value = constant;
      if ((todoOf(own, k) & bit) !== 0) value = c === sunChannel ? f(sun[k]! * 255) : out[channels * k + c]!;
      else if (coarse) {
        const q = row + columns[x]!, part = parts[x]!, rest = f(1 - part);
        const lower = f(f(before[q]! * rest) + f(before[q + step]! * part)), upper = f(f(before[q + next]! * rest) + f(before[q + next + step]! * part));
        value = f(f(lower * down) + f(upper * up));
      }
      now[k] = value;
      out[channels * k + c] = f(value + 0.5); // The store cuts the fraction off.
    }
  }
}

/** One channel of the coarsest level. It is seen beyond the next one, so inside that the nearest cell will do. */
function fillCoarsest(own: LightCells, next: LightCells, c: number, sun: Float32Array, finer: Float32Array, out: Uint8Array, inside: Int32Array): void {
  const { nx, ny } = own, constant = beyond[c]!;
  const within = (at: number, start: number, count: number) => at > f(start + next.dx) && at < f(start + f((count - 1) * next.dx));
  for (let x = 0; x < nx; x++) inside[x] = within(centre(own.u0, own.dx, x), next.u0, next.nx) ? 1 : 0;
  for (let y = 0, k = 0; y < ny; y++) {
    const v = centre(own.v0, own.dx, y), row = within(v, next.v0, next.ny);
    for (let x = 0; x < nx; x++, k++) {
      let value = constant;
      if ((todoOf(own, k) & needsGather) !== 0) {
        if (c !== sunChannel) continue;
        value = f(sun[k]! * 255);
      } else if (row && inside[x]) value = finer[cellAt(next, centre(own.u0, own.dx, x), v)]!;
      out[channels * k + c] = f(value + 0.5);
    }
  }
}
