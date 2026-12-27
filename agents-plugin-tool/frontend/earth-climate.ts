// Makes the climate table of the scenery from CRU TS, CRU CL and ETOPO files on this
// disk, without any network. It runs in Node only and is no entry of the browser build.
import { existsSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { parseArgs } from 'node:util';
import { gunzipSync, gzipSync } from 'node:zlib';
import { cruHeights } from './earth-climate-elevation.ts';
import { climateFormat } from './src/scenery/earth/climate.ts';
import { encodeClimateGrid } from './src/scenery/earth/climate-codec.ts';

const usage = `node earth-climate.ts --input <folder> --out <new file>

  --input  folder with cru_ts4.09.<years>.tmp.dat.gz and .pre.dat.gz for 1991.2000,
           2001.2010 and 2011.2020, cru-cl2-elv/grid_10min_elv.dat.gz and
           etopo-60s/ETOPO_2022_v1_60s_N90W180_surface.tif
  --out    the packed table, compressed with gzip

Prints what it made as JSON.`;

const { width, height, maxBytes } = climateFormat;
const cells = width * height;
const decades = [1991, 2001, 2011];

// A line has one row of cells from west to east, eight characters each. Rows run
// from south to north, then come the months. Values are tenths of a unit.
const fieldBytes = 8, lineBytes = width * fieldBytes + 1, monthBytes = lineBytes * height, missing = -999;
const decadeBytes = monthBytes * 120;

/**
 * Gives the mean elevation in metres of every cell that is set in land, in the cell
 * order of the table. Throws if it does not know one. The only step that knows
 * where heights come from: another source needs another function and nothing else.
 */
export type CellHeights = (land: Uint8Array) => Promise<Float64Array>;
export type ClimateStats = { from: number; to: number; cells: number; expandedBytes: number; bytes: number };

/** Packs the means over the given decades, or throws. */
export async function buildClimate(input: string, cellHeights: CellHeights, starts: readonly number[] = decades): Promise<{ file: Uint8Array; stats: ClimateStats }> {
  const from = starts[0]!, to = starts.at(-1)! + 9;
  const read = (kind: string) => monthlyMeans(monthsOf(starts.map(start => join(input, `cru_ts4.09.${start}.${start + 9}.${kind}.dat.gz`))));
  const t = read('tmp'), rain = read('pre');
  const land = Uint8Array.from(t[0]!, value => Number.isNaN(value) ? 0 : 1);
  const table = encodeClimateGrid({ from, to, t, rain, height: await cellHeights(land) });
  const file = gzipSync(table, { level: 9 });
  if (file.length > maxBytes) throw new Error(`the table takes ${file.length} bytes, more than ${maxBytes}`);
  return { file, stats: { from, to, cells: land.reduce((n, value) => n + value, 0), expandedBytes: table.length, bytes: file.length } };
}

/** Twelve means per cell from the texts of whole years, month by month. NaN where there is no land. */
export function monthlyMeans(texts: Iterable<Uint8Array>): Float64Array[] {
  const sums = Array.from({ length: 12 }, () => new Float64Array(cells)), gaps = new Uint16Array(cells);
  let months = 0;
  for (const text of texts) addMonth(text, sums[months++ % 12]!, gaps);
  if (months === 0 || months % 12 !== 0) throw new Error(`${months} months are not whole years`);
  const tenths = months / 12 * 10;
  gaps.forEach((gap, cell) => {
    if (gap > 0 && gap < months) throw new Error(`cell ${cell} has no value in ${gap} of ${months} months`);
    for (const sum of sums) sum[cell] = gap > 0 ? NaN : sum[cell]! / tenths;
  });
  return sums;
}

function addMonth(text: Uint8Array, sum: Float64Array, gaps: Uint16Array): void {
  if (text.length !== monthBytes) throw new Error(`a month has ${text.length} bytes, not ${monthBytes}`);
  let at = 0;
  for (let cell = 0; cell < cells; cell++) {
    const value = readField(text, at);
    at += fieldBytes;
    if (value === missing) gaps[cell]!++;
    else sum[cell]! += value;
    if (cell % width === width - 1 && text[at++] !== 0x0a) throw new Error(`no end of line at byte ${at - 1}`);
  }
}

/** A whole number, right-aligned in its field. */
function readField(text: Uint8Array, start: number): number {
  const end = start + fieldBytes;
  let at = start, value = 0;
  while (at < end - 1 && text[at] === 0x20) at++;
  const isNegative = text[at] === 0x2d;
  if (isNegative) at++;
  if (at === end) throw new Error(`no number at byte ${start}`);
  for (; at < end; at++) {
    const digit = text[at]! - 0x30;
    if (!(digit >= 0 && digit <= 9)) throw new Error(`no number at byte ${start}`);
    value = value * 10 + digit;
  }
  return isNegative ? -value : value;
}

/** Holds one expanded file at a time, as each takes 250 MB. A file that was cut short does not expand. */
function* monthsOf(paths: readonly string[]): Generator<Uint8Array> {
  for (const path of paths) {
    let text: Uint8Array;
    try {
      text = gunzipSync(readFileSync(path), { maxOutputLength: decadeBytes });
    } catch (error) {
      throw new Error(`${path} cannot be read: ${(error as Error).message}`, { cause: error });
    }
    if (text.length !== decadeBytes) throw new Error(`${path} expands to ${text.length} bytes, not ${decadeBytes}`);
    for (let at = 0; at < decadeBytes; at += monthBytes) yield text.subarray(at, at + monthBytes);
  }
}

async function main(args: string[]): Promise<void> {
  let input: string, out: string;
  try {
    const text = { type: 'string' } as const, { values } = parseArgs({ args, options: { input: text, out: text } });
    if (!values.input || !values.out) throw new Error('--input and --out are needed');
    ({ input, out } = values as { input: string; out: string });
  } catch (error) {
    console.error(`earth-climate: ${(error as Error).message}\n\n${usage}`);
    process.exitCode = 2;
    return;
  }
  try {
    if (existsSync(out)) throw new Error(`${out} is there already`);
    const { file, stats } = await buildClimate(input, cruHeights(input));
    writeFileSync(out, file, { flag: 'wx' });
    console.log(JSON.stringify(stats));
  } catch (error) {
    console.error(`earth-climate: ${(error as Error).message}`);
    process.exitCode = 1;
  }
}

// Tests import this file. Node resolves links in its own name, but not in the argument.
if (process.argv[1] && existsSync(process.argv[1]) && realpathSync(process.argv[1]) === import.meta.filename) await main(process.argv.slice(2));
