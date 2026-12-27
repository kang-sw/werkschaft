// Mean elevation of each climate cell, from files on this disk. The CRU CL 2.0 grid has one
// value per ten minutes of arc for nearly the same land as the climate values, so no coastline or
// sea level is needed: every value counts as it is, also at or below 0. A few cells on
// coasts and small islands have no value there and take theirs from ETOPO.
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { gunzipSync } from 'node:zlib';
import { checkSum, etopoHeights } from './earth-climate-etopo.ts';
import type { Source } from './earth-climate-etopo.ts';
import type { CellHeights } from './earth-climate.ts';
import { climateFormat } from './src/scenery/earth/climate.ts';

const { width, height } = climateFormat, cells = width * height;

const gridSource: Source = {
  path: 'cru-cl2-elv/grid_10min_elv.dat.gz',
  sha256: '9618229d30952ba2fd2e2dcc741e57b86ed2c83d7a37c328005792d0a2d0ed82',
};
// The land cells without a value in the grid. The SHA-256 is that of their numbers in rising order with commas between.
const knownGaps = { count: 958, sha256: 'f6a6359a0d69b9224c13783b4a1f3351a118b8675cdbc7b8ebf8bce6b19b25eb' };

// A line has latitude and longitude in degrees and the elevation in km, nine characters
// each with three decimals. Only land has lines.
const fieldLength = 9, lineLength = 3 * fieldLength + 1, gridLength = 566268 * lineLength;
const perCell = 3, across = width * perCell, down = height * perCell;

/** Mean elevation of each cell. Throws if other cells than the known ones have no value in the grid. */
export function cruHeights(folder: string): CellHeights {
  return async land => {
    const { means, gaps } = gridMeans(gridText(folder), land), sha256 = createHash('sha256').update(gaps.join()).digest('hex');
    if (gaps.length !== knownGaps.count || sha256 !== knownGaps.sha256) {
      throw new Error(`${gaps.length} land cells with SHA-256 ${sha256} have no elevation in ${gridSource.path}, not ${knownGaps.count} with ${knownGaps.sha256}`);
    }
    const others = etopoHeights(folder, gaps);
    gaps.forEach((cell, i) => { means[cell] = others[i]!; });
    return means;
  };
}

function gridText(folder: string): string {
  const file = readFileSync(join(folder, gridSource.path));
  checkSum(createHash('sha256').update(file).digest('hex'), gridSource);
  return gunzipSync(file, { maxOutputLength: gridLength }).toString('latin1');
}

/**
 * The plain mean in m of the one to nine values in each cell that is set in land, NaN for
 * all other cells. Gaps are the land cells without a value, in rising order.
 */
export function gridMeans(text: string, land: Uint8Array): { means: Float64Array; gaps: number[] } {
  if (text.length % lineLength !== 0) throw new Error(`the elevation grid has ${text.length} bytes, not whole lines of ${lineLength}`);
  const sums = new Float64Array(cells), counts = new Uint8Array(cells), seen = new Uint8Array(across * down);
  for (let at = 0; at < text.length; at += lineLength) {
    if (text[at + lineLength - 1] !== '\n') throw new Error(`no end of line at byte ${at + lineLength - 1}`);
    const row = centreIndex(thousandths(text, at), 90, down), column = centreIndex(thousandths(text, at + fieldLength), 180, across);
    const metres = thousandths(text, at + 2 * fieldLength), point = row * across + column;
    if (Number.isNaN(point)) throw new Error(`the line at byte ${at} is not at the centre of ten minutes`);
    if (seen[point]) throw new Error(`the line at byte ${at} repeats a place`);
    seen[point] = 1;
    const cell = Math.floor(row / perCell) * width + Math.floor(column / perCell);
    if (!land[cell]) continue;
    sums[cell]! += metres;
    counts[cell]!++;
  }
  const gaps: number[] = [];
  const means = sums.map((sum, cell) => {
    if (land[cell] && counts[cell] === 0) gaps.push(cell);
    return counts[cell]! > 0 ? sum / counts[cell]! : NaN;
  });
  return { means, gaps };
}

/** The number in a field times 1000, which is whole: so km become m. */
function thousandths(text: string, start: number): number {
  const field = text.slice(start, start + fieldLength);
  if (!/^ *-?\d+\.\d{3}$/.test(field)) throw new Error(`no number at byte ${start}`);
  return Number(field.replace('.', ''));
}

/** Which ten minutes, counted from -limit degrees, have their centre at this thousandth of a degree. NaN if none has. */
function centreIndex(value: number, limit: number, count: number): number {
  const index = Math.floor((value + limit * 1000) * 6 / 1000), centre = Math.round((index + 0.5) * 1000 / 6) - limit * 1000;
  return index >= 0 && index < count && centre === value ? index : NaN;
}
