import test from 'node:test';
import assert from 'node:assert/strict';
import { climateValues } from './climate-values.ts';
import { encodeClimateGrid } from './climate-codec.ts';
import { climateFormat } from './climate.ts';
import type { Climate, ClimateResult, ClimateTable } from './climate.ts';
import { heightSampler } from './heights.ts';
import type { Place, Point, Sketch } from './place.ts';
import { seasonOf } from './season.ts';

// The modules under test come after this, so that a request while they load would show.
const asked: unknown[][] = [];
let answer: () => Promise<Response> = () => Promise.reject(new TypeError('no request was expected'));
globalThis.fetch = (...request) => { asked.push(request); return answer(); };
const { climateTable, loadClimate } = await import('./climate-table.ts');
const scenery = await import('../../gallery-scenery.ts');
const askedWhileLoading = asked.length;

const { width, height: rows } = climateFormat;
/** Values that the file holds exactly: steps of 0.5 °C and 25 m, and rain of (n / 5)² mm. */
type Cell = Point & { t: readonly number[]; rain: readonly number[]; height: number };
const every = (value: number) => Array<number>(12).fill(value);
const cell = (lat: number, lon: number, t: readonly number[], rain: readonly number[] = every(100), height = 0): Cell => ({ lat, lon, t, rain, height });

function fileOf(land: readonly Cell[], from = 1991, to = 2020): Uint8Array {
  const empty = () => new Float64Array(width * rows).fill(NaN), t = every(0).map(empty), rain = every(0).map(empty), height = empty();
  for (const each of land) {
    const at = (each.lat + 89.75) * 2 * width + (each.lon + 179.75) * 2;
    assert.ok(Number.isInteger(at), 'not the centre of a cell');
    each.t.forEach((value, month) => { t[month]![at] = value; });
    each.rain.forEach((value, month) => { rain[month]![at] = value; });
    height[at] = each.height;
  }
  return encodeClimateGrid({ from, to, t, rain, height });
}
function available(result: ClimateResult): ClimateTable {
  assert.equal(result.status, 'available');
  return (result as Extract<ClimateResult, { status: 'available' }>).table;
}
const tableOf = (...land: Cell[]) => available(climateTable(fileOf(land)));
function assertClimate(climate: Climate, source: Climate['source'], cellHeight: number, t: readonly number[], rain: readonly number[]): void {
  assert.equal(climate.source, source);
  const near = (value: number, expected: number, what: string) => assert.ok(Math.abs(value - expected) < 1e-9, `${what}: ${value} is not ${expected}`);
  near(climate.cellHeight, cellHeight, 'cell height');
  assert.deepEqual([climate.t.length, climate.rain.length], [12, 12]);
  t.forEach((value, month) => near(climate.t[month]!, value, `t ${month}`));
  rain.forEach((value, month) => near(climate.rain[month]!, value, `rain ${month}`));
}

const course = [-3, 0, 5, 11, 17, 21, 24, 25, 20, 13, 6, -1], showers = [1, 4, 9, 16, 25, 36, 49, 64, 81, 100, 121, 144];
const southern = [9, 8.5, 7.5, 5.5, 3.5, 2, 1.5, 2, 3.5, 5, 6.5, 8];

test('loading the modules asks for nothing', () => {
  assert.equal(askedWhileLoading, 0);
  assert.deepEqual([scenery.loadClimate, scenery.seasonOf], [loadClimate, seasonOf]);
});

test('a cell answers for its whole square, moved to the height of the spot', () => {
  const table = tableOf(cell(37.25, 128.25, course, showers, 500), cell(37.25, 128.75, every(40)), cell(37.75, 128.25, every(41)));
  assertClimate(table.at({ lat: 37.25, lon: 128.25 }, 500), 'direct', 500, course, showers);
  for (const [lat, lon] of [[37, 128], [37.4999, 128.4999], [37.1, 128.4]] as const) {
    const climate = table.at({ lat, lon }, 1500);
    assert.equal(climate.height, 1500);
    assertClimate(climate, 'direct', 500, course.map(value => value - 6.5), showers);
  }
  // Below the sea it gets warmer still.
  assertClimate(table.at({ lat: 37, lon: 128 }, -300), 'direct', 500, course.map(value => value + 5.2), showers);
  // Edges belong to the cell north or east of them.
  assert.deepEqual([table.at({ lat: 37.2, lon: 128.5 }, 0).t[0], table.at({ lat: 37.5, lon: 128.2 }, 0).t[0]], [40, 41]);
});

test('an island lends its climate to the sea up to 200 km around', () => {
  const table = tableOf(cell(-27.25, -109.25, course, showers, 100), cell(50.25, 10.25, every(5)));
  const step = 6371.0088 * Math.PI / 180; // km for one degree of latitude
  for (const side of [-1, 1]) {
    const { source } = table.at({ lat: -27.25 + side * 199.9 / step, lon: -109.25 }, 0);
    assert.equal(source, 'nearest');
    assert.equal(table.at({ lat: -27.25 + side * 200.1 / step, lon: -109.25 }, 0).source, 'latitude');
  }
  assertClimate(table.at({ lat: -27.6, lon: -109.7 }, 300), 'nearest', 100, course.map(value => value - 1.3), showers);
});

test('the nearest cell is found on the globe and not on the grid', () => {
  // 57 km to the east against 111 km to the north, though more degrees away.
  const far = tableOf(cell(70.25, 11.75, every(1)), cell(71.25, 10.25, every(2)));
  assert.equal(far.at({ lat: 70.25, lon: 10.25 }, 0).t[0], 1);
  // 167 km over the pole.
  const across = tableOf(cell(89.25, 179.75, every(3)));
  assert.deepEqual([across.at({ lat: 89.25, lon: -0.25 }, 0).source, across.at({ lat: 88.9, lon: -0.25 }, 0).source], ['nearest', 'latitude']);
});

test('the nearest cell is the one that measuring all of them gives', () => {
  let seed = 7;
  const random = () => (seed = seed * 48271 % 2147483647) / 2147483647;
  const spots = new Map<string, Point>();
  while (spots.size < 4000) {
    // Even over the globe, with more of them near the poles.
    const lat = Math.asin(2 * random() - 1) * 180 / Math.PI, high = spots.size % 4 === 0 ? Math.sign(lat) * (80 + 10 * random()) : lat;
    const spot = { lat: Math.floor(high * 2) / 2 + 0.25, lon: Math.floor(random() * 720) / 2 - 179.75 };
    spots.set(`${spot.lat} ${spot.lon}`, spot);
  }
  // The number of a cell is written in two of its months.
  const land = [...spots.values()], table = tableOf(...land.map(({ lat, lon }, i) => cell(lat, lon, [-65 + i % 200 / 2, -65 + Math.floor(i / 200) / 2, ...every(0).slice(2)])));
  const vector = ({ lat, lon }: Point) => {
    const north = lat * Math.PI / 180, east = lon * Math.PI / 180;
    return [Math.cos(north) * Math.cos(east), Math.cos(north) * Math.sin(east), Math.sin(north)] as const;
  };
  const vectors = land.map(vector), sources = new Set<string>();
  for (let i = 0; i < 600; i++) {
    const lat = i % 3 === 0 ? (i % 2 ? -1 : 1) * (82 + 8 * random()) : Math.asin(2 * random() - 1) * 180 / Math.PI;
    const point = { lat, lon: i % 5 === 0 ? (i % 2 ? -1 : 1) * (179 + random()) : random() * 360 - 180 }, from = vector(point);
    const climate = table.at(point, 0), found = (climate.t[0]! + 65) * 2 + (climate.t[1]! + 65) * 400;
    sources.add(climate.source);
    const distances = vectors.map(to => 2 * 6371.0088 * Math.asin(Math.hypot(from[0] - to[0], from[1] - to[1], from[2] - to[2]) / 2));
    const least = distances.reduce((a, b) => Math.min(a, b));
    if (climate.source === 'nearest') assert.ok(distances[found]! <= least + 1e-6 && least <= 200, `${distances[found]} km is not ${least} km`);
    else if (climate.source === 'direct') assert.ok(Math.abs(land[found]!.lat - lat) <= 0.25 && least < 40);
    else assert.ok(least > 200, `${climate.source} at ${least} km`);
  }
  assert.deepEqual([...sources].sort(), ['direct', 'latitude', 'nearest', 'polar']);
});

test('the date line is no border', () => {
  const table = tableOf(cell(-16.75, 179.75, every(25), showers), cell(-16.75, -178.25, every(20)), cell(10.25, -179.75, every(15)));
  for (const lon of [-180, 180, -179.6, -179.3]) assertClimate(table.at({ lat: -16.75, lon }, 0), 'nearest', 0, every(25), showers);
  assert.deepEqual(table.at({ lat: 10.1, lon: 180 }, 40), table.at({ lat: 10.1, lon: -180 }, 40));
  assert.equal(table.at({ lat: 10.1, lon: 180 }, 0).source, 'direct');
  // The last number before 180. Its distance from the line is below that of any sum.
  assert.equal(table.at({ lat: 10.1, lon: 180 - 2 ** -45 }, 0).t[0], 15);
});

test('far from land the means of the latitude count, without steps', () => {
  const table = tableOf(cell(10.25, 0.25, every(10), every(100), 200), cell(10.25, 40.25, every(20), every(400), 1000), cell(20.25, 0.25, every(0), every(0), 100));
  const at = (lat: number, height = 0) => table.at({ lat, lon: -120 }, height);
  assertClimate(at(10.25, 600), 'latitude', 600, every(15), every(250));
  assertClimate(at(20.25, 1100), 'latitude', 100, every(-6.5), every(0));
  // A quarter of the way, at 475 m.
  assertClimate(at(12.75, 475), 'latitude', 475, every(11.25), every(187.5));
  assertClimate(at(12.75, 1475), 'latitude', 475, every(4.75), every(187.5));
  // Outside of all rows the outermost one holds, up to the pole.
  for (const lat of [20.5, 55, 90]) assertClimate(at(lat, 100), 'latitude', 100, every(0), every(0));
  for (const lat of [10, -30, -60]) assertClimate(at(lat, 600), 'latitude', 600, every(15), every(250));
  let last = at(9).t[0]!;
  for (let lat = 9; lat < 22; lat += 0.01) {
    const next = at(lat).t[0]!;
    assert.ok(Math.abs(next - last) < 0.02, `${last} to ${next} at ${lat}`);
    last = next;
  }
});

test('Antarctica is ice all year, colder towards the pole and uphill', () => {
  const table = tableOf(cell(-55.75, -67.25, southern, every(64), 300), cell(60.25, 10.25, course));
  const pole = table.at({ lat: -90, lon: 0 }, 2835), coast = table.at({ lat: -75, lon: 100 }, 20);
  assertClimate(pole, 'polar', 0, southern.map(value => value - 9 - 20 - 0.0065 * 2835), every(64));
  assertClimate(coast, 'polar', 0, southern.map(value => value - 9 - 11 - 0.13), every(64));
  assert.deepEqual([pole.height, coast.height], [2835, 20]);
  const edge = table.at({ lat: -60.001, lon: 100 }, 0);
  assert.equal(edge.source, 'polar');
  assert.ok(Math.abs(Math.max(...edge.t) + 2) < 0.001);
  assert.equal(table.at({ lat: -60, lon: 100 }, 0).source, 'latitude');
  for (const [climate, lat] of [[pole, -90], [coast, -75], [edge, -60.001]] as const) for (const month of [0, 3, 6, 11]) {
    const season = seasonOf(climate, { lat, lon: 100 }, new Date(Date.UTC(2026, month, 27)));
    assert.deepEqual([season.class, season.group, season.ice, season.trees, season.fields], ['EF', 1, 1, false, false]);
    assert.ok(season.T30 < -1.9 && season.snowWater > climateValues.snow.closed && season.snowLine < climate.height);
  }
  const [january, july] = [0, 6].map(month => seasonOf(coast, { lat: -75, lon: 100 }, new Date(Date.UTC(2026, month, 27))).T30);
  assert.ok(january! > july! + 5);
});

test('a real cell counts before the estimate for the far south', () => {
  const table = tableOf(cell(-60.75, -45.25, southern, showers, 100));
  assert.deepEqual([table.at({ lat: -60.7, lon: -45.3 }, 100).source, table.at({ lat: -61.5, lon: -45.3 }, 0).source], ['direct', 'nearest']);
});

test('a pole is one spot whatever its longitude', () => {
  const table = tableOf(cell(89.75, 30.25, every(-20)), cell(89.75, -100.25, every(-30)), cell(-89.75, 0.25, every(-40)), cell(-89.75, 90.25, every(-50)));
  for (const lat of [-90, 90]) {
    const all = [-180, -100, 0, 30.1, 90.1, 180].map(lon => table.at({ lat, lon }, 10));
    for (const climate of all) assert.deepEqual(climate, all[0]);
    assert.equal(all[0]!.source, 'nearest');
  }
});

test('a point off the globe and a height that is no number are refused', () => {
  const table = tableOf(cell(0.25, 0.25, every(20)));
  for (const lat of [-90.001, 90.001, NaN, Infinity]) assert.throws(() => table.at({ lat, lon: 0 }, 0), /^RangeError: climate table: no latitude/);
  for (const lon of [-180.001, 180.001, NaN, -Infinity]) assert.throws(() => table.at({ lat: 0, lon }, 0), /^RangeError: climate table: no longitude/);
  for (const height of [NaN, Infinity]) assert.throws(() => table.at({ lat: 0, lon: 0 }, height), /^RangeError: climate table: no height/);
});

test('a sketch and its complete place have the same season', () => {
  const table = tableOf(cell(37.25, 128.25, course, showers, 500)), point = { lat: 37.2, lon: 128.4 }, date = new Date(Date.UTC(2026, 11, 27));
  const grids = [{ west: -100, north: 100, spacing: 100, width: 3, height: 3, noData: -32768, samples: new Float32Array(9).fill(640) }];
  const sketch = { stage: 'sketch', point, grids } as unknown as Sketch;
  const place = { ...sketch, stage: 'complete', land: [{ kind: 'ice', outer: [], holes: [] }], buildings: [], places: [] } as unknown as Place;
  const [early, late] = [sketch, place].map(stage => seasonOf(table.at(stage.point, heightSampler(stage.grids)(0, 0)!), stage.point, date));
  assert.deepEqual(early, late);
  assert.equal(early!.climate.height, 640);
});

test('damaged tables and other years are unavailable, with the reason', () => {
  const land = [cell(0.25, 0.25, every(20))], file = fileOf(land), damaged = file.slice();
  damaged[5000]! ^= 1;
  const cases: [Uint8Array, RegExp][] = [
    [new Uint8Array(0), /cut short/], [new TextEncoder().encode('<!doctype html><title>Sign in</title>'), /not a climate table/],
    [file.subarray(0, -1), /length/], [damaged, /checksum/],
    [fileOf(land, 1981, 2010), /1981 to 2010 are not supported/], [fileOf(land, 1991, 2019), /not supported/], [fileOf(land, 1990, 2020), /not supported/],
  ];
  for (const [bytes, reason] of cases) {
    const result = climateTable(bytes);
    assert.ok(result.status === 'unavailable' && reason.test(result.reason) && result.reason.startsWith('climate table: '), JSON.stringify(result));
  }
});

/** A body in parts that tells how much was taken and whether it was given up. */
function body(part: (i: number) => Uint8Array | undefined) {
  const seen = { parts: 0, cancelled: false };
  const stream = new ReadableStream<Uint8Array>({
    pull(controller) {
      const bytes = part(seen.parts);
      if (!bytes) return controller.close();
      seen.parts++;
      controller.enqueue(bytes);
    },
    cancel() { seen.cancelled = true; },
  }, { highWaterMark: 0 });
  return { seen, stream };
}
const signal = () => new AbortController().signal;

test('the table is asked for once, from the own daemon only', async () => {
  const file = fileOf([cell(37.25, 128.25, course, showers, 500)]), { signal: mine } = new AbortController(), before = asked.length;
  const { stream } = body(i => i * 10_007 < file.length ? file.slice(i * 10_007, (i + 1) * 10_007) : undefined);
  answer = async () => new Response(stream);
  const table = available(await loadClimate(mine));
  assertClimate(table.at({ lat: 37.25, lon: 128.25 }, 500), 'direct', 500, course, showers);
  assert.deepEqual(asked.slice(before), [['/s/earth-climate-v1.bin', { mode: 'same-origin', credentials: 'same-origin', redirect: 'error', signal: mine }]]);
});

test('a failed load is unavailable and never an estimate', async () => {
  const load = async (reply: () => Response) => {
    const result = await loadClimate(signal(), async () => reply());
    assert.equal(result.status, 'unavailable');
    return (result as Extract<ClimateResult, { status: 'unavailable' }>).reason;
  };
  for (const status of [206, 401, 404, 500]) {
    const { seen, stream } = body(() => new Uint8Array(1000));
    assert.equal(await load(() => new Response(stream, { status })), `climate table: the reply has status ${status}`);
    assert.deepEqual(seen, { parts: 0, cancelled: true });
  }
  assert.match(await load(() => new Response(null)), /is empty/);
  assert.match(await load(() => new Response('')), /cut short/);
  assert.match(await load(() => new Response('<!doctype html><title>Sign in</title>')), /not a climate table/);
  assert.match(await load(() => { throw new TypeError('offline'); }), /^climate table: offline$/);
  assert.match(await load(() => new Response(body(i => { if (i === 2) throw new Error('connection lost'); return new Uint8Array(10); }).stream)), /connection lost/);
});

test('a reply without an end is given up', async () => {
  const part = new Uint8Array(64 * 1024), { seen, stream } = body(() => part);
  assert.deepEqual(await loadClimate(signal(), async () => new Response(stream)), { status: 'unavailable', reason: 'climate table: the reply is too large' });
  assert.equal(seen.cancelled, true);
  assert.ok(seen.parts * part.length < 7e6, `${seen.parts} parts`);
});

test('a cancelled load rejects with its reason and stops reading', async () => {
  const reason = new Error('the scenery was closed');
  let requests = 0;
  await assert.rejects(loadClimate(AbortSignal.abort(reason), async () => { requests++; return new Response(''); }), error => error === reason);
  assert.equal(requests, 0);

  const early = new AbortController(), waiting = loadClimate(early.signal, (_, init) => new Promise((_resolve, reject) => {
    init!.signal!.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')));
  }));
  early.abort(reason);
  await assert.rejects(waiting, error => error === reason);

  // The body does not follow the signal by itself and has nothing more to give.
  const late = new AbortController();
  let cancelled = false;
  const stream = new ReadableStream<Uint8Array>({
    pull: () => { queueMicrotask(() => late.abort(reason)); return new Promise<void>(() => {}); },
    cancel: () => { cancelled = true; },
  }, { highWaterMark: 0 });
  await assert.rejects(loadClimate(late.signal, async () => new Response(stream)), error => error === reason);
  assert.equal(cancelled, true);
});
