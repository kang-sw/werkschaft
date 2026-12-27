import test from 'node:test';
import assert from 'node:assert/strict';
import { provisionalView } from './bearing.ts';
import { checkPlace, checkSketch, limits } from './check.ts';
import { heightSampler } from './heights.ts';
import type { Look, Place, Point, Sketch, View } from './place.ts';
import { canonical, keyOf, locate, planPlace, planSketch, sketchTiles, trialReach, unasked } from './plan.ts';
import { readPlace } from './reader.ts';
import { services } from './tiles.ts';
import type { Adapters, Fragments, Tile, TileData, TileReader } from './tiles.ts';

// A made-up service: each tile is its own numbers as text, so the adapter can
// draw a road, a lake and level heights without knowing any real format.
const retrieved = '2026-12-27T04:00:00.000Z', side = 4, noData = -32768;
const bytesOf = (tile: Tile) => new TextEncoder().encode(keyOf(tile));
const parse = (bytes: Uint8Array) => new TextDecoder().decode(bytes).split('/').slice(1).map(Number) as [number, number, number];
const none = (): Fragments => ({ roads: [], railways: [], waterLines: [], waterAreas: [], land: [], buildings: [], places: [] });
const square = (at: number, size: number) => [at, at, at + size, at, at + size, at + size, at, at + size, at, at];
const drawn = (detail: boolean): Fragments => ({
  ...none(),
  roads: [{ path: [0, 0.5, 1, 0.5], crossing: 'ground', level: 0, kind: 'minor', ramp: false }],
  waterAreas: [{ outer: square(0.1, 0.2), holes: [], kind: 'lake', intermittent: false }],
  buildings: detail ? [{ outer: square(0.6, 0.1), holes: [] }] : [],
});
const adapters: Adapters = {
  shapes: (bytes, detail) => { parse(bytes); return drawn(detail); },
  heights: async bytes => ({ samples: new Float32Array(side * side).fill(parse(bytes)[0]), width: side, height: side, noData }),
  credits: { shapes: 'Made-up survey', heights: 'Made-up levels' },
};

/** Tiles as fine as real ones, whose heights rise by one metre per pixel of zoom 11 to the east. */
const slope: Adapters = { ...adapters, heights: async bytes => {
  const [z, x] = parse(bytes), wide = 512, samples = new Float32Array(wide * wide), start = 1752;
  for (let i = 0; i < samples.length; i++) samples[i] = ((x + (i % wide + 0.5) / wide) * 2 ** (11 - z) - start) * wide;
  return { samples, width: wide, height: wide, noData };
} };

type Answer = (tile: Tile) => Partial<TileData> | undefined;
/** Answers every tile unless told otherwise, and notes what was asked. */
function service(answer: Answer = () => undefined): { read: TileReader; batches: string[][]; keys: () => string[] } {
  const batches: string[][] = [];
  const read: TileReader = async tiles => {
    batches.push(tiles.map(keyOf));
    return tiles.map(tile => ({ bytes: bytesOf(tile), retrieved, ...answer(tile) }));
  };
  return { read, batches, keys: () => batches.flat() };
}
const missing = (...keys: string[]): Answer => tile => keys.includes(keyOf(tile)) ? { bytes: null } : undefined;

const viewAt = (eye: Point, more: Partial<View> = {}): View => ({ eye, altitude: 200, bearing: 45, pitch: -5, ...trialReach, ...more });
const lookAt = (eye: Point, more: Partial<View> = {}): Look => ({ generation: 7, point: eye, view: viewAt(eye, more) });
const siberia = { lat: 59.61872, lon: 86.53626 }, town = { lat: 37.2, lon: 128.5 };
const options = () => ({ signal: new AbortController().signal, adapters });
const planned = (look: Look) => {
  const first = sketchTiles(look), known = new Set(first.map(keyOf)), plan = planPlace(look.view!, known, services.limits.lookRequests - 1 - first.length);
  return { first, plan, total: 1 + first.length + unasked([...plan.near, ...plan.far, ...plan.heights], known).length };
};
/** A promise that the test settles itself. */
function gate<T = void>(): { opened: Promise<T>; open: (value: T) => void } {
  let open!: (value: T) => void;
  const opened = new Promise<T>(resolve => { open = resolve; });
  return { opened, open };
}

test('the sector takes exactly the tiles it overlaps', () => {
  for (const [eye, bearing, halfAngle] of [[town, 0, 44], [siberia, 45, 41], [{ lat: -33.4, lon: -70.6 }, 200, 10], [town, 300, 120]] as const) {
    const look = lookAt(eye, { bearing, halfAngle }), { near } = planned(look).plan, { z } = near[0]!, { x, y, width } = locate(eye, z);
    const got = new Set(near.map(keyOf)), hit = new Set<string>();
    const put = (angle: number, distance: number) => {
      const east = Math.sin(angle * Math.PI / 180) * distance / width, south = -Math.cos(angle * Math.PI / 180) * distance / width;
      hit.add(keyOf({ service: 'map', z, x: Math.floor(x + east), y: Math.floor(y + south) }));
    };
    for (let i = 0; i <= 720; i++) for (let j = 1; j < 200; j++) {
      put(i / 2, trialReach.nearRound * j / 200);
      put(bearing - halfAngle + halfAngle * i / 360, trialReach.near * j / 200);
    }
    // Every sampled tile is planned. A planned tile that no sample met is a sliver at most.
    for (const key of hit) assert.ok(got.has(key), key);
    assert.ok(got.size - hit.size <= 1, `${got.size} planned, ${hit.size} met`);
  }
});

test('zooms follow the latitude and near tiles get coarser first', () => {
  const stored = planned(lookAt(siberia, { halfAngle: 41, near: 3980, nearRound: 1290, far: 29_600 }));
  assert.deepEqual([stored.total, stored.plan.near[0]!.z, stored.plan.far[0]!.z], [57, 14, 11]);
  const wide = planned(lookAt(siberia));
  assert.deepEqual([wide.plan.near[0]!.z, wide.plan.far[0]!.z], [13, 11]);
  const north = planned(lookAt({ lat: 78.27743, lon: -47.19233 }));
  assert.deepEqual([north.plan.near[0]!.z, north.plan.far[0]!.z], [13, 9]);
});

test('every look on the map fits the budgets, in small batches and without repeats', async () => {
  for (let lat = -84; lat <= 84; lat += 6) for (const [lon, bearing] of [[-179.99, 270], [12.3456, 45], [180, 100]] as const) {
    const look = lookAt({ lat, lon }, { bearing }), { read, batches, keys } = service();
    let atSketch = 0;
    await readPlace(look, read, { ...options(), onSketch: () => { atSketch = keys().length; } });
    assert.ok(1 + atSketch <= services.limits.sketchRequests, `${atSketch} for the sketch at ${lat}`);
    assert.ok(1 + keys().length <= services.limits.lookRequests, `${keys().length} at ${lat}`);
    assert.ok(batches.every(batch => batch.length >= 1 && batch.length <= services.limits.batchTiles));
    assert.equal(new Set(keys()).size, keys().length);
    assert.deepEqual(keys().slice(0, atSketch), sketchTiles(look).map(keyOf));
    for (const key of keys()) {
      const [z, x, y] = key.split('/').slice(1).map(Number) as [number, number, number];
      assert.ok(x >= 0 && x < 2 ** z && y >= 0 && y < 2 ** z, key);
    }
  }
});

test('a view that cannot fit or leaves the map is refused before any request', async () => {
  const cases: [Look, RegExp][] = [
    [lookAt({ lat: 85, lon: 0 }), /edge of the map/],
    [{ generation: 0, point: { lat: 90, lon: 0 } }, /edge of the map/],
    [{ generation: 0, point: { lat: -90, lon: 0 } }, /edge of the map/],
    [lookAt({ lat: -84.9, lon: 0 }), /edge of the map/],
    [lookAt(town, { near: 200_000, far: 200_000 }), /more than 60 requests/],
    [lookAt(town, { near: 0, nearRound: 0 }), /near is 0/],
  ];
  for (const [look, message] of cases) {
    const { read, batches } = service();
    await assert.rejects(readPlace(look, read, options()), message);
    assert.throws(() => sketchTiles(look), message);
    assert.equal(batches.length, 0);
  }
  // Far ahead counts only where the view looks: 100 km south of here is still map.
  assert.ok(planSketch(lookAt({ lat: 84, lon: 0 }, { bearing: 180, halfAngle: 20, far: 100_000 })).map.length > 0);
  assert.throws(() => planSketch(lookAt({ lat: 84, lon: 0 }, { bearing: 0, halfAngle: 20, far: 200_000 })), /edge of the map/);
});

test('the date line changes the numbers asked for, not the ground', async () => {
  const eye = { lat: -17, lon: 179.999 }, { read, keys } = service();
  const place = await readPlace(lookAt(eye, { bearing: 90 }), read, options());
  assert.ok(keys().some(key => /^map\/14\/[0-3]\//.test(key)));
  assert.ok(keys().some(key => /^map\/14\/1638[0-3]\//.test(key)));
  const height = heightSampler(place.grids);
  for (let east = -6000; east <= 29_000; east += 500) assert.equal(height(east, 0), 11);
  assert.equal(height(-40_000, 0), 8);
  // The road runs through all tiles of a row, so the crossing leaves no gap.
  assert.ok(place.roads.some(({ path }) => path.some((v, i) => i % 2 === 0 && v < 0) && path.some((v, i) => i % 2 === 0 && v > 1000)));
  assert.deepEqual(canonical({ service: 'map', z: 3, x: -1, y: 2 }), { service: 'map', z: 3, x: 7, y: 2 });
});

test('the sketch stands alone while the details wait behind it', async () => {
  const look = lookAt(siberia), { read, batches } = service(), shown = gate<Sketch>(), settled = gate();
  const fine: Adapters = { ...adapters, heights: async bytes => ({ samples: new Float32Array(512 * 512).fill(parse(bytes)[0]), width: 512, height: 512, noData }) };
  const reading = readPlace(look, read, { ...options(), adapters: fine, onSketch: sketch => { shown.open(sketch); return settled.opened; } });
  const sketch = await shown.opened, before = batches.length;
  checkSketch(sketch);
  assert.deepEqual([sketch.generation, sketch.view], [7, { ...look.view, near: 0, nearRound: 0, far: 6000, farRound: 6000 }]);
  assert.ok(sketch.roads.length > 0 && sketch.waterAreas.length > 0);
  const height = heightSampler(sketch.grids);
  for (let angle = 0; angle < 360; angle += 5) assert.equal(height(5999 * Math.sin(angle), 5999 * Math.cos(angle)), 11);
  // The whole task queue runs dry and still nothing more was asked for.
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(batches.length, before);
  // Whoever got the sketch may take its memory away.
  for (const grid of sketch.grids) structuredClone(grid.samples, { transfer: [grid.samples.buffer as ArrayBuffer] });
  settled.open();
  const staged = await reading, direct = service();
  checkPlace(staged);
  assert.deepEqual(staged, await readPlace(look, direct.read, { ...options(), adapters: fine }));
  assert.deepEqual(direct.batches, batches);
  assert.ok(staged.buildings.length > 0);
  assert.deepEqual(staged.view, look.view);
});

test('a move ends the read at once and its late results are dropped', async () => {
  const gone = new Error('moved on');
  // While heights are being decoded.
  const decoding = gate(), late = gate<never>(), first = new AbortController(), slow = service();
  const stuck = readPlace(lookAt(town), slow.read, { signal: first.signal, adapters: { ...adapters, heights: () => { decoding.open(); return late.opened; } } });
  await decoding.opened;
  const asked = slow.batches.length;
  first.abort(gone);
  await assert.rejects(stuck, error => error === gone);
  assert.equal(slow.batches.length, asked);
  // While the sketch waits for the user to stay.
  const shown = gate(), second = new AbortController(), waiting = service();
  const idle = readPlace(lookAt(town), waiting.read, { signal: second.signal, adapters, onSketch: () => { shown.open(); return new Promise(() => {}); } });
  await shown.opened;
  second.abort(gone);
  await assert.rejects(idle, error => error === gone);
  // While a reader that ignores the signal never answers, and before the start.
  const called = gate(), third = new AbortController();
  const deaf = readPlace(lookAt(town), () => { called.open(); return new Promise(() => {}); }, { signal: third.signal, adapters });
  await called.opened;
  third.abort(gone);
  await assert.rejects(deaf, error => error === gone);
  await assert.rejects(readPlace(lookAt(town), () => assert.fail('asked'), { signal: third.signal, adapters }), error => error === gone);
});

test('missing maps, cut replies and false empties are refused', async () => {
  const [map] = sketchTiles(lookAt(town)), ground = sketchTiles(lookAt(town)).find(tile => tile.service === 'height')!;
  const only = (tile: Tile, reply: object): Answer => other => keyOf(other) === keyOf(tile) ? reply as Partial<TileData> : undefined;
  const nothing = new Uint8Array(0), cases: [Answer, RegExp][] = [
    [only(map!, { bytes: null }), /map .* missing/],
    [only(map!, { bytes: nothing }), /cut short/],
    [only(map!, { empty: true }), /cut short/],
    [only(ground, { bytes: nothing, empty: true }), /height .* cut short/],
    [only(ground, { bytes: nothing }), /cut short/],
    [only(map!, { bytes: 'text' }), /no bytes/],
    [only(map!, { bytes: new Uint8Array(services.limits.expandedBytes + 1) }), /too large/],
    [only(map!, { retrieved: '2026-12-27T04:00:00+09:00' }), /not a UTC time/],
    [only(map!, { retrieved: '2026-02-30T04:00:00Z' }), /not a UTC time/],
    [only(map!, { date: '2026-02-30' }), /not a day/],
  ];
  for (const [answer, message] of cases) await assert.rejects(readPlace(lookAt(town), service(answer).read, options()), message);
  const { read } = service();
  await assert.rejects(readPlace(lookAt(town), async (tiles, signal) => (await read(tiles, signal)).slice(1), options()), /does not match/);
  // The real adapters refuse bytes that are no tile as well.
  await assert.rejects(readPlace(lookAt(town), read, { signal: options().signal }), /map tile/);
});

test('a map that is really empty gives a place without shapes', async () => {
  const { read } = service(tile => tile.service === 'map' ? { bytes: new Uint8Array(0), empty: true } : undefined);
  let sketch: Sketch | undefined;
  const place = await readPlace(lookAt(town), read, { ...options(), onSketch: value => { sketch = value; } });
  assert.deepEqual([sketch!.roads, sketch!.waterAreas, place.roads, place.buildings, place.land], [[], [], [], [], []]);
  assert.equal(place.credits.shapes.text, 'Made-up survey');
});

test('missing heights come from the next coarser tile and are asked for once', async () => {
  const look = lookAt(town), ground = sketchTiles(look).filter(tile => tile.service === 'height'), [lost] = ground;
  const up = (tile: Tile, by: number): Tile => ({ ...tile, z: tile.z - by, x: tile.x >> by, y: tile.y >> by });
  const { read, keys } = service(missing(keyOf(lost!), keyOf(up(lost!, 1))));
  const place = await readPlace(look, read, options()), height = heightSampler(place.grids);
  for (const by of [0, 1, 2]) assert.equal(keys().filter(key => key === keyOf(up(lost!, by))).length, 1);
  const { x, y, width } = locate(town, 11), east = (lost!.x + 0.5 - x) * width, north = (y - lost!.y - 0.5) * width;
  assert.equal(height(east, north), 9);
  // A tile with nothing but gaps is as good as none.
  const gaps: Adapters = { ...adapters, heights: async bytes => {
    const samples = await adapters.heights(bytes, options().signal);
    if (new TextDecoder().decode(bytes) === keyOf(lost!)) samples.samples.fill(noData);
    return samples;
  } };
  assert.equal(heightSampler((await readPlace(look, service().read, { ...options(), adapters: gaps })).grids)(east, north), 10);
});

test('a stand-in for a missing tile leaves no strip without heights', async () => {
  const { x, width } = locate(town, 11), exact = (east: number) => (x + east / width - 1752) * 512;
  const ground = sketchTiles(lookAt(town)).filter(tile => tile.service === 'height');
  for (const lost of ground) {
    const seen: number[] = [];
    await readPlace(lookAt(town), service(missing(keyOf(lost))).read, { ...options(), adapters: slope, onSketch: ({ grids }) => {
      const height = heightSampler(grids);
      for (let east = -5990; east <= 5990; east += 3) for (const north of [-900, 0, 900]) {
        const got = height(east, north);
        assert.ok(got !== undefined, `no height at ${east}, ${north}`);
        seen.push(Math.abs(got - exact(east)));
      }
    } });
    // Half a pixel of the coarser tile at its rim, and otherwise the slope itself.
    assert.ok(Math.max(...seen) <= 0.51, `${Math.max(...seen)}`);
  }
});

test('fallbacks stay in the budget and end with an error, never with 0', async () => {
  const lost = service(tile => tile.service === 'height' ? { bytes: null } : undefined);
  await assert.rejects(readPlace(lookAt(town), lost.read, options()), /missing/);
  assert.ok(1 + lost.keys().length <= services.limits.sketchRequests);
  // The apron is gone, as over open sea: the coarser tiles below it stand in.
  const sea = service(tile => tile.service === 'height' && tile.z === 8 ? { bytes: null } : undefined);
  const place = await readPlace(lookAt(siberia), sea.read, options());
  assert.ok(1 + sea.keys().length <= services.limits.lookRequests);
  assert.ok(heightSampler(place.grids)(-44_000, 0)! < 8);
  // Everything below the finest zoom is gone, so the edge of the apron has no height.
  const bare = service(tile => tile.service === 'height' && tile.z < 11 ? { bytes: null } : undefined);
  await assert.rejects(readPlace(lookAt(town), bare.read, options()), /missing/);
  assert.ok(1 + bare.keys().length <= services.limits.lookRequests);
});

test('without a view the open heading wins, with one it stays', async () => {
  const look: Look = { generation: 1, point: town }, eye = town;
  const wall = (open: number) => (east: number, north: number) => {
    const heading = (Math.atan2(east, north) * 180 / Math.PI + 360) % 360, off = Math.abs((heading - open + 540) % 360 - 180);
    return Math.hypot(east, north) > 200 && off > 40 ? 500 : 0;
  };
  assert.equal(provisionalView(eye, wall(135)).bearing, 135);
  assert.equal(provisionalView(eye, wall(270)).bearing, 270);
  assert.deepEqual(provisionalView(eye, () => -20), { eye, altitude: 40, bearing: 0, pitch: -5, ...trialReach });
  assert.throws(() => provisionalView(eye, () => undefined), /no height/);

  const views: View[] = [], one = await readPlace(look, service().read, { ...options(), onSketch: ({ view }) => { views.push(view); } });
  assert.deepEqual(one.view, { eye, altitude: 71, bearing: 0, pitch: -5, ...trialReach });
  assert.equal(views[0]!.bearing, 0);
  assert.deepEqual(one, await readPlace(look, service().read, options()));
  const away = lookAt({ lat: 37.25, lon: 128.55 }, { bearing: 222, altitude: 5 });
  assert.deepEqual((await readPlace({ ...away, point: town }, service().read, options())).view, away.view);
});

test('sketch keys ignore the heading and need no reader', () => {
  const at = (bearing: number) => sketchTiles(lookAt(siberia, { bearing }));
  assert.deepEqual(at(0), at(213));
  assert.deepEqual(sketchTiles({ generation: 3, point: siberia }), at(0));
  assert.deepEqual(Object.keys(at(0)[0]!), ['service', 'z', 'x', 'y']);
});

test('credits name the oldest tile, and a date only if all tiles have one', async () => {
  const [old] = sketchTiles(lookAt(town)), oldest = '2026-12-01T00:00:00Z';
  const dated = service(tile => tile.service === 'map' ? { date: '2026-12-20', ...(keyOf(tile) === keyOf(old!) ? { retrieved: oldest, date: '2026-12-13' } : {}) } : undefined);
  const { credits }: Place = await readPlace(lookAt(town), dated.read, options());
  assert.deepEqual(credits, { shapes: { text: 'Made-up survey', retrieved: oldest, date: '2026-12-13' }, heights: { text: 'Made-up levels', retrieved } });
  const mixed = service(tile => keyOf(tile) === keyOf(old!) ? { date: '2026-12-13' } : undefined);
  assert.equal((await readPlace(lookAt(town), mixed.read, options())).credits.shapes.date, undefined);
});

test('all tiles together stay under the ceilings of a place', async () => {
  const heavy = drawn(false), path = Array.from({ length: limits.ordinates / 4 }, (_, i) => i / limits.ordinates);
  heavy.roads[0]!.path = path;
  const crowded = service();
  await assert.rejects(readPlace(lookAt(siberia), crowded.read, { ...options(), adapters: { ...adapters, shapes: () => heavy } }), /too many shapes/);
  // Four tiles pass the ceiling, so the second batch never goes out.
  assert.equal(crowded.batches.length, 1);
  const samples = new Float32Array(2048 * 2048);
  await assert.rejects(readPlace(lookAt(siberia), service().read, { ...options(), adapters: { ...adapters, heights: async () => ({ samples, width: 2048, height: 2048, noData }) } }), /too many heights/);
  await assert.rejects(readPlace(lookAt(siberia), service().read, { ...options(), adapters: { ...adapters, heights: async () => ({ samples, width: 2048, height: 1024, noData }) } }), /fill a square/);
});
