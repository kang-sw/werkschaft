import { lerp } from '../math-utils.ts';
import { decodeClimateGrid } from './climate-codec.ts';
import type { ClimateGrid } from './climate-codec.ts';
import { climateValues } from './climate-values.ts';
import { climateFormat } from './climate.ts';
import type { Climate, ClimateResult, ClimateTable } from './climate.ts';

/** The only means that the rules are made for. */
const years = { from: 1991, to: 2020 } as const;

const { width, height: rowCount, columns } = climateFormat;
const cellsPerDegree = width / 360, radian = Math.PI / 180;
/** More than a table with land everywhere: one byte a cell is ample for its mask and frame. */
const maxExpandedBytes = width * rowCount * (columns + 1);

/** Values at the elevation that they hold for. */
type Values = { t: readonly number[]; rain: readonly number[]; height: number };
type Row = Values & { lat: number };

/**
 * Loads the climate table from the daemon, with one request per call and none before.
 * Rejects with the reason of the signal once that aborts. Every other failure is an
 * unavailable result, never an estimate.
 */
export async function loadClimate(signal: AbortSignal, request: typeof fetch = fetch): Promise<ClimateResult> {
  signal.throwIfAborted();
  let bytes: Uint8Array;
  try {
    const reply = await request(climateFormat.path, { mode: 'same-origin', credentials: 'same-origin', redirect: 'error', signal });
    bytes = await readAll(reply, signal);
  } catch (error) {
    signal.throwIfAborted();
    return unavailable(`climate table: ${(error as Error).message}`);
  }
  return climateTable(bytes);
}

/** Reads the expanded file. */
export function climateTable(bytes: Uint8Array): ClimateResult {
  let grid: ClimateGrid;
  try {
    grid = decodeClimateGrid(bytes);
  } catch (error) {
    return unavailable((error as Error).message);
  }
  if (grid.from !== years.from || grid.to !== years.to) return unavailable(`climate table: means of ${grid.from} to ${grid.to} are not supported`);
  return { status: 'available', table: tableOf(grid) };
}

const unavailable = (reason: string): ClimateResult => ({ status: 'unavailable', reason });

/** The length header counts packed bytes, so only the stream itself can tell when it gets too long. */
async function readAll(reply: Response, signal: AbortSignal): Promise<Uint8Array> {
  const reader = reply.body?.getReader();
  const stop = () => void reader?.cancel().catch(() => {});
  signal.addEventListener('abort', stop, { once: true });
  try {
    if (reply.status !== 200) throw new Error(`the reply has status ${reply.status}`);
    if (!reader) throw new Error('the reply is empty');
    const chunks: Uint8Array[] = [];
    let size = 0;
    for (;;) {
      signal.throwIfAborted();
      const { done, value } = await reader.read();
      signal.throwIfAborted();
      if (done) break;
      size += value.length;
      if (size > maxExpandedBytes) throw new Error('the reply is too large');
      chunks.push(value);
    }
    const bytes = new Uint8Array(size);
    let at = 0;
    for (const chunk of chunks) {
      bytes.set(chunk, at);
      at += chunk.length;
    }
    return bytes;
  } finally {
    signal.removeEventListener('abort', stop);
    stop();
  }
}

function tableOf(grid: ClimateGrid): ClimateTable {
  let rows: Row[] | undefined;
  return {
    at({ lat, lon }, height) {
      if (!(lat >= -90 && lat <= 90)) throw new RangeError(`climate table: no latitude ${lat}`);
      if (!(lon >= -180 && lon <= 180)) throw new RangeError(`climate table: no longitude ${lon}`);
      if (!Number.isFinite(height)) throw new RangeError(`climate table: no height ${height}`);
      // The date line has two names, and a pole lies on every meridian.
      const east = lon === 180 || Math.abs(lat) === 90 ? -180 : lon;

      const direct = grid.offsets[cellOf(lat, east)]!;
      if (direct >= 0) return moved('direct', cellValues(grid, direct), height);
      const nearest = nearestTo(grid, lat, east);
      if (nearest >= 0) return moved('nearest', cellValues(grid, nearest), height);
      rows ??= rowMeans(grid);
      if (lat < climateValues.gaps.polar.south) return moved('polar', polarValues(rows[0]!, lat), height);
      return moved('latitude', valuesBetween(rows, lat), height);
    },
  };
}

function moved(source: Climate['source'], { t, rain, height: cellHeight }: Values, height: number): Climate {
  const colder = (height - cellHeight) * climateValues.lapse;
  return { source, cellHeight, height, t: t.map(value => value - colder), rain };
}

const centreOf = (index: number, first: number) => first + (index + 0.5) / cellsPerDegree;

function cellOf(lat: number, lon: number): number {
  // The north pole ends the last row. Just west of the date line the sum can round up to a full turn.
  const row = Math.min(Math.floor((lat + 90) * cellsPerDegree), rowCount - 1);
  return row * width + Math.floor((lon + 180) * cellsPerDegree) % width;
}

/** The land cell whose centre is nearest on the globe, or -1 if none is near enough. The first one wins a tie. */
function nearestTo({ offsets }: ClimateGrid, lat: number, lon: number): number {
  const { nearest, earthRadius } = climateValues.gaps, reach = nearest / earthRadius;
  // Haversines grow with the distance, so they are compared without the way back to metres.
  let found = -1, least = haversine(reach);
  for (let row = 0; row < rowCount; row++) {
    const centre = centreOf(row, -90), north = (centre - lat) * radian;
    if (Math.abs(north) > reach) continue;
    const narrowing = Math.cos(lat * radian) * Math.cos(centre * radian);
    // Near a pole any column can be in reach, and looking at a whole row is cheap.
    for (let column = 0; column < width; column++) {
      const offset = offsets[row * width + column]!;
      if (offset < 0) continue;
      const turn = Math.abs(centreOf(column, -180) - lon), apart = haversine(north) + narrowing * haversine(Math.min(turn, 360 - turn) * radian);
      if (found < 0 ? apart > least : apart >= least) continue;
      found = offset;
      least = apart;
    }
  }
  return found;
}

const haversine = (angle: number) => Math.sin(angle / 2) ** 2;

function cellValues(grid: ClimateGrid, offset: number): Values {
  return {
    t: Array.from({ length: 12 }, (_, month) => grid.temperature(offset, month)),
    rain: Array.from({ length: 12 }, (_, month) => grid.rain(offset, month)),
    height: grid.height(offset),
  };
}

/** Means over the land cells of each row that has some, from south to north. */
function rowMeans(grid: ClimateGrid): Row[] {
  const rows: Row[] = [];
  for (let row = 0; row < rowCount; row++) {
    const land = grid.offsets.subarray(row * width, (row + 1) * width).filter(offset => offset >= 0);
    if (land.length === 0) continue;
    const mean = (value: (offset: number) => number) => land.reduce((total, offset) => total + value(offset), 0) / land.length;
    rows.push({
      lat: centreOf(row, -90),
      t: Array.from({ length: 12 }, (_, month) => mean(offset => grid.temperature(offset, month))),
      rain: Array.from({ length: 12 }, (_, month) => mean(offset => grid.rain(offset, month))),
      height: mean(grid.height),
    });
  }
  return rows;
}

/** Beyond the first and the last row their values stay the same. */
function valuesBetween(rows: readonly Row[], lat: number): Values {
  const next = rows.findIndex(row => row.lat >= lat);
  if (next <= 0) return rows.at(next)!;
  const south = rows[next - 1]!, north = rows[next]!, part = (lat - south.lat) / (north.lat - south.lat);
  const between = (a: readonly number[], b: readonly number[]) => a.map((value, month) => lerp(value, b[month]!, part));
  return { t: between(south.t, north.t), rain: between(south.rain, north.rain), height: lerp(south.height, north.height, part) };
}

/** Values at sea level. The southernmost row gives the course of the year and the precipitation. */
function polarValues({ t, rain }: Row, lat: number): Values {
  const { south, warmest: [edge, pole] } = climateValues.gaps.polar;
  const colder = Math.max(...t) - lerp(edge, pole, (lat - south) / (-90 - south));
  return { t: t.map(value => value - colder), rain, height: 0 };
}
