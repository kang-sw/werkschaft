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
const retrieved = '2026-12-27T04:00:00.000Z', side = 64, noData = -32768;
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
/** How many of the tiles there are at each zoom. */
const zooms = (tiles: readonly Tile[]) => tiles.reduce<Record<number, number>>((count, { z }) => ({ ...count, [z]: (count[z] ?? 0) + 1 }), {});
const above = (tile: Tile, by = 1): Tile => ({ ...tile, z: tile.z - by, x: tile.x >> by, y: tile.y >> by });
/** The tile and those up to so many zooms above it. */
const upTo = (tile: Tile, by: number) => Array.from({ length: by + 1 }, (_, i) => keyOf(above(tile, i)));
const heightAt = (key: string): Tile => {
  const [z, x, y] = key.split('/').map(Number) as [number, number, number];
  return { service: 'height', z, x, y };
};
/** Zoom of the made-up heights in the middle of a tile. */
const levelIn = (place: Pick<Place, 'grids'>, eye: Point, tile: Tile) => {
  const { x, y, width } = locate(eye, tile.z);
  return heightSampler(place.grids)((tile.x + 0.5 - x) * width, (y - tile.y - 0.5) * width);
};
const coarsestHeight = (keys: readonly string[]) => Math.min(...keys.filter(key => key.startsWith('height')).map(key => Number(key.split('/')[1])));
/** Tiles that would stand in for the coarse heights all round if none of these exist. */
const standIns = (heights: readonly Tile[]) => {
  const coarsest = Math.min(...heights.map(({ z }) => z));
  return new Set(heights.filter(({ z }) => z === coarsest).map(tile => keyOf(canonical(above(tile))))).size;
};
/** Finest near tile over a spot, given in metres from the eye. */
const nearAt = (near: ReadonlySet<string>, eye: Point, east: number, north: number) => [14, 13].map((z): Tile => {
  const { x, y, width } = locate(eye, z);
  return { service: 'map', z, x: Math.floor(x + east / width), y: Math.floor(y - north / width) };
}).find(tile => near.has(keyOf(tile)));
/** A promise that the test settles itself. */
function gate<T = void>(): { opened: Promise<T>; open: (value: T) => void } {
  let open!: (value: T) => void;
  const opened = new Promise<T>(resolve => { open = resolve; });
  return { opened, open };
}

test('the sector takes exactly the tiles it overlaps', () => {
  for (const [eye, bearing, halfAngle] of [[town, 0, 44], [siberia, 45, 41], [{ lat: -33.4, lon: -70.6 }, 200, 10], [town, 300, 120]] as const) {
    const look = lookAt(eye, { bearing, halfAngle }), { near } = planned(look).plan;
    const got = new Set(near.map(keyOf)), hit = new Set<string>();
    const put = (angle: number, distance: number) => {
      const tile = nearAt(got, eye, Math.sin(angle * Math.PI / 180) * distance, Math.cos(angle * Math.PI / 180) * distance);
      // Every sampled spot is planned.
      assert.ok(tile, `nothing ${distance} m towards ${angle}`);
      hit.add(keyOf(tile));
    };
    for (let i = 0; i <= 720; i++) for (let j = 1; j < 200; j++) {
      put(i / 2, trialReach.nearRound * j / 200);
      put(bearing - halfAngle + halfAngle * i / 360, trialReach.near * j / 200);
    }
    // A planned tile that no sample met is a sliver at most.
    assert.ok(got.size - hit.size <= 1, `${got.size} planned, ${hit.size} met`);
  }
});

test('zooms follow the latitude and outer near tiles get coarser first', () => {
  const stored = planned(lookAt(siberia, { halfAngle: 41, near: 3980, nearRound: 1290, far: 29_600 }));
  assert.deepEqual([stored.total, zooms(stored.plan.near), zooms(stored.plan.far)], [57, { 14: 20 }, { 11: 15 }]);
  const wide = planned(lookAt(siberia));
  assert.deepEqual([wide.total, zooms(wide.plan.near), zooms(wide.plan.far)], [57, { 13: 2, 14: 14 }, { 11: 17 }]);
  // The two lie ahead, further out than all others.
  const { x, y, width } = locate(siberia, 13), ahead = (tile: Tile) => Math.hypot(tile.x + 0.5 - x, tile.y + 0.5 - y) * width;
  assert.ok(wide.plan.near.filter(({ z }) => z === 13).every(tile => ahead(tile) > trialReach.nearRound));
  const north = planned(lookAt({ lat: 78.27743, lon: -47.19233 }, { bearing: 270 }));
  assert.deepEqual([zooms(north.plan.near), zooms(north.plan.far)], [{ 13: 28 }, { 9: 8 }]);
  // Buildings start at zoom 13, so villages this far north keep it at every heading.
  for (const eye of [{ lat: 76.4194, lon: -82.8942 }, { lat: 76.0194, lon: -65.1125 }]) for (let bearing = 0; bearing < 360; bearing += 45) {
    assert.deepEqual(Object.keys(zooms(planned(lookAt(eye, { bearing })).plan.near)), ['13']);
  }
});

test('every usual look keeps its inner circle fine and spares requests for missing heights', () => {
  const eyes: Point[] = [{ lat: -54.8, lon: -68.3 }, { lat: -16.8, lon: 179.99 }, { lat: 66, lon: -179.99 }];
  for (let lat = 0; lat <= 70; lat++) for (const lon of [0, 4.7, 4.95, 39.1234, 86.53626, 110.5, -67.491, 179.9999]) eyes.push({ lat: lat % 2 ? -lat : lat, lon });
  for (const eye of eyes) for (let bearing = 0; bearing < 360; bearing += 45) {
    const { plan, total } = planned(lookAt(eye, { bearing })), near = new Set(plan.near.map(keyOf)), at = `${eye.lat}, ${eye.lon} towards ${bearing}`;
    assert.ok(total + Math.max(1, standIns(plan.heights)) <= services.limits.lookRequests, `${total} at ${at}`);
    for (let angle = 0; angle < 360; angle += 10) {
      const east = Math.sin(angle * Math.PI / 180), north = Math.cos(angle * Math.PI / 180);
      for (const distance of [650, 1299]) assert.equal(nearAt(near, eye, east * distance, north * distance)?.z, 14, at);
      if (Math.abs((angle - bearing + 540) % 360 - 180) <= 44) for (const distance of [2000, 3000, 3999]) assert.ok(nearAt(near, eye, east * distance, north * distance), at);
    }
  }
  // The south is planned like the north, seen in a mirror.
  for (const lat of [54.8, 67, 78]) for (const bearing of [0, 45, 90]) {
    const [north, south] = [planned(lookAt({ lat, lon: 12.3456 }, { bearing })), planned(lookAt({ lat: -lat, lon: 12.3456 }, { bearing: 180 - bearing }))];
    assert.deepEqual([south.total, zooms(south.plan.near), zooms(south.plan.far)], [north.total, zooms(north.plan.near), zooms(north.plan.far)]);
  }
});

test('close to a pole only a view that nobody chose gets a shorter near sector', async () => {
  for (const lat of [82, -82, 84, 84.6, -84.6]) {
    const point = { lat, lon: 4.7 }, { read, keys } = service();
    let shown: View | undefined;
    const { view, buildings } = await readPlace({ generation: 1, point }, read, { ...options(), onSketch: sketch => { shown = sketch.view; } });
    assert.ok(view.near >= view.nearRound && view.near < trialReach.near, `${view.near} m at ${lat}`);
    assert.deepEqual({ ...view, near: 0, nearRound: 0, far: 6000, farRound: 6000 }, shown);
    assert.deepEqual({ ...view, near: trialReach.near }, { ...viewAt(point), altitude: view.altitude, bearing: view.bearing });
    assert.ok(buildings.length > 0 && 1 + keys().length <= services.limits.lookRequests);
    // The file covers what it says.
    const near = new Set(keys());
    for (let angle = view.bearing - 44; angle <= view.bearing + 44; angle += 4) {
      const east = Math.sin(angle * Math.PI / 180) * (view.near - 1), north = Math.cos(angle * Math.PI / 180) * (view.near - 1);
      assert.ok(nearAt(near, point, east, north), `${angle} at ${lat}`);
    }
    await assert.rejects(readPlace({ generation: 1, point, view: viewAt(point, { bearing: view.bearing }) }, () => assert.fail('asked'), options()), /more than 60 requests/);
  }
});

test('every look on the map fits the budgets, in small batches and without repeats', async () => {
  for (let lat = -84; lat <= 84; lat += 6) for (const [lon, bearing] of [[-179.99, 270], [12.3456, 45], [180, 100]] as const) {
    // A chosen view is kept or refused. Without one any point with a map gets a place.
    for (const look of [...Math.abs(lat) <= 78 ? [lookAt({ lat, lon }, { bearing })] : [], { generation: 7, point: { lat, lon } } as Look]) {
      const { read, batches, keys } = service();
      let atSketch = 0;
      const { view } = await readPlace(look, read, { ...options(), onSketch: () => { atSketch = keys().length; } });
      if (look.view) assert.deepEqual(view, look.view);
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
  const near = trialReach.nearRound;
  assert.ok(planSketch(lookAt({ lat: 84, lon: 0 }, { bearing: 180, halfAngle: 20, near, far: 100_000 })).map.length > 0);
  assert.throws(() => planSketch(lookAt({ lat: 84, lon: 0 }, { bearing: 0, halfAngle: 20, near, far: 200_000 })), /edge of the map/);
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
  const { read, keys } = service(missing(keyOf(lost!), keyOf(above(lost!))));
  const place = await readPlace(look, read, options()), height = heightSampler(place.grids);
  for (const by of [0, 1, 2]) assert.equal(keys().filter(key => key === keyOf(above(lost!, by))).length, 1);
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
});

test('an apron without any heights ends the grids early and leaves the view whole', async () => {
  const look = lookAt(town), gone = (tile: Tile) => tile.service === 'height' && tile.z < 11;
  const bare = service(tile => gone(tile) ? { bytes: null } : undefined), place = await readPlace(look, bare.read, options());
  assert.deepEqual(place.view, look.view);
  const height = heightSampler(place.grids);
  for (let angle = 0; angle < 360; angle += 5) {
    const reach = Math.abs(angle - 45) <= 44 ? 29_990 : 5990, at = (distance: number) => height(Math.sin(angle * Math.PI / 180) * distance, Math.cos(angle * Math.PI / 180) * distance);
    for (let i = 0; i <= 20; i++) assert.equal(at(reach * i / 20), 11);
  }
  // Nobody knows the ground out there, and 0 would be a claim.
  assert.equal(height(-44_000, 0), undefined);
  assert.deepEqual(bare.keys().filter(key => /^height\/\d\//.test(key)), upTo(heightAt('8/219/99'), 3));
  // Tiles of nothing but gaps are the same as no tiles.
  const gaps: Adapters = { ...adapters, heights: async bytes => {
    const heights = await adapters.heights(bytes, options().signal);
    if (parse(bytes)[0] < 11) heights.samples.fill(noData);
    return heights;
  } };
  const hollow = service();
  assert.deepEqual(await readPlace(look, hollow.read, { ...options(), adapters: gaps }), place);
  assert.deepEqual(hollow.batches, bare.batches);
});

test('without an apron the outermost heights reach on to the edge of their tile, but no further', async () => {
  // The view cuts the corner where four tiles meet and misses the north-west one by a few metres.
  const eye = { lat: 37.194062, lon: 128.479158 }, reach = { halfAngle: 41, near: 3980, nearRound: 1290, far: 29_600, farRound: 6000 };
  const look = lookAt(eye, { altitude: 480, bearing: 214, pitch: -12, ...reach }), { x, y, width } = locate(eye, 11);
  const east = (1754 - x) * width, north = (y - 796) * width, small = ({ grids }: Place) => grids.filter(grid => grid.width < 512 || grid.height < 512);
  const bare = service(tile => tile.service === 'height' && tile.z < 11 ? { bytes: null } : undefined);
  const place = await readPlace(look, bare.read, { ...options(), adapters: slope }), [rim, ...others] = small(place);
  assert.ok(!bare.keys().includes('height/11/1753/795'));
  // The slope is 1024 at this corner, and the samples around it are half a metre off.
  assert.ok(Math.abs(heightSampler(place.grids)(east, north)! - 1024) <= 0.5);
  assert.ok(rim && others.length === 0 && rim.width * rim.height <= 4 && !rim.samples.includes(noData));
  assert.equal(heightSampler(place.grids)(east - 2 * rim.spacing, north + 2 * rim.spacing), undefined);
  checkPlace(place);
  // Coarser heights go first, so with them nothing is added.
  assert.deepEqual(small(await readPlace(look, service().read, { ...options(), adapters: slope })), []);
  // Two samples without a height at that corner are a real gap.
  const holey: Adapters = { ...slope, heights: async bytes => {
    const heights = await slope.heights(bytes, options().signal);
    if (new TextDecoder().decode(bytes) === 'height/11/1754/795') for (const row of [510, 511]) heights.samples.fill(noData, row * 512, row * 512 + 2);
    return heights;
  } };
  await assert.rejects(readPlace(look, bare.read, { ...options(), adapters: holey }), /heights are missing in the view/);
});

test('a gap in the apron can use up the last requests without failing the place', async () => {
  const eye = { lat: 59.1943, lon: 79.2917 }, look = lookAt(eye, { bearing: 90 }), { plan, total } = planned(look), lost = heightAt('8/183/75'), chain = upTo(lost, 3);
  assert.equal(total, 57);
  assert.ok(plan.apron.some(tile => keyOf(tile) === keyOf(lost)));
  const { read, keys } = service(missing(...chain)), place = await readPlace(look, read, options());
  assert.deepEqual(keys().slice(-3), ['height/7/91/37', 'height/6/45/18', 'height/5/22/9']);
  assert.equal(1 + keys().length, services.limits.lookRequests);
  assert.deepEqual(place.view, look.view);
  assert.equal(levelIn(place, eye, lost), undefined);
  assert.equal(levelIn(place, eye, heightAt('8/184/74')), 8);
  // One zoom further down there are heights again.
  assert.equal(levelIn(await readPlace(look, service(missing(...chain.slice(0, 3))).read, options()), eye, lost), 5);

  // A gap in the view goes first. The apron gets what is left, here too little.
  const needed = heightAt('11/1476/601'), both = service(missing(keyOf(needed), ...chain)), mixed = await readPlace(look, both.read, options());
  assert.deepEqual(both.keys().slice(-3), ['height/10/738/300', 'height/7/91/37', 'height/6/45/18']);
  assert.deepEqual([levelIn(mixed, eye, needed), levelIn(mixed, eye, lost)], [10, undefined]);
  // Without heights in the view the place fails, and the apron asks for nothing more.
  const none = service(missing(...upTo(needed, 3), ...chain));
  await assert.rejects(readPlace(look, none.read, options()), /missing/);
  assert.equal(coarsestHeight(none.keys()), 8);
});

test('needed heights come from three zooms up at most, also over the date line', async () => {
  const coast = { lat: -17, lon: 179.999 };
  // In the sketch, in the far sector and beyond the date line, where the numbers start again.
  for (const [eye, bearing, key, inSketch] of [[town, 45, '11/1754/795', true], [town, 45, '11/1755/793', false], [coast, 90, '11/2047/1121', true], [coast, 90, '11/1/1123', false]] as const) {
    const look = lookAt(eye, { bearing }), lost = heightAt(key);
    assert.equal(sketchTiles(look).some(tile => keyOf(tile) === keyOf(lost)), inSketch);
    const most = inSketch ? services.limits.sketchRequests : services.limits.lookRequests;
    const some = service(missing(...upTo(lost, 2))), place = await readPlace(look, some.read, options());
    // Shown where the eye sees it: tile 1 lies east of tile 2047.
    assert.equal(levelIn(place, eye, { ...lost, x: eye === coast && lost.x < 1024 ? lost.x + 2048 : lost.x }), 8, key);
    const none = service(missing(...upTo(lost, 3)));
    let shown = false;
    await assert.rejects(readPlace(look, none.read, { ...options(), onSketch: () => { shown = true; } }), new RegExp(`${keyOf(lost)} is missing`), key);
    assert.equal(shown, !inSketch);
    assert.equal(coarsestHeight(none.keys()), 8, key);
    assert.ok(1 + none.keys().length <= most);
    for (const { keys } of [some, none]) assert.equal(new Set(keys()).size, keys().length);
  }
  // The apron over the date line may be missing.
  const lost = heightAt('8/0/140'), open = await readPlace(lookAt(coast, { bearing: 90 }), service(missing(...upTo(lost, 3), 'height/8/0/139')).read, options());
  assert.equal(levelIn(open, coast, { ...lost, x: 256 }), undefined);
});

test('a stand-in is never the source of another one', async () => {
  // Here the heights of the sketch are one zoom coarser than those of the view.
  const look = lookAt({ lat: 52.75, lon: 128.5 }), lost = heightAt('10/877/334'), finer = heightAt('11/1755/668');
  const read = (...more: string[]) => readPlace(look, service(missing(...upTo(lost, 2), ...more)).read, options());
  assert.ok(sketchTiles(look).some(tile => keyOf(tile) === keyOf(lost)));
  // From zoom 7 it is three steps to the sketch, but four to the view.
  assert.equal((await read()).stage, 'complete');
  await assert.rejects(read(keyOf(finer)), /height\/11\/1755\/668 is missing/);
});

test('a coarser tile stands in only where it has heights itself', async () => {
  const look = lookAt(town), lost = heightAt('11/1754/795'), hollow = keyOf(above(lost));
  const holey: Adapters = { ...adapters, heights: async bytes => {
    const heights = await adapters.heights(bytes, options().signal), { samples } = heights;
    // The lost tile is the south-west quarter of the next coarser one. Only the north-east has heights.
    if (new TextDecoder().decode(bytes) === hollow) for (let i = 0; i < samples.length; i++) if (i >= samples.length / 2 || i % side < side / 2) samples[i] = noData;
    return heights;
  } };
  assert.deepEqual([lost.x % 2, lost.y % 2], [0, 1]);
  assert.equal(levelIn(await readPlace(look, service(missing(keyOf(lost))).read, { ...options(), adapters: holey }), town, lost), 9);
});

test('gaps inside tiles count only where the view has no heights at all', async () => {
  // Every sample up to 2.5 km from a spot is a gap, in tiles of the zooms that match.
  const punched = (east: number, north: number, lost: (z: number) => boolean): Adapters => ({ ...adapters, heights: async bytes => {
    const heights = await adapters.heights(bytes, options().signal), [z, tx, ty] = parse(bytes), { x, y, width } = locate(town, z);
    if (lost(z)) for (let i = 0; i < heights.samples.length; i++) {
      const column = (i % side + 0.5) / side, row = (Math.floor(i / side) + 0.5) / side;
      if (Math.max(Math.abs((tx + column - x) * width - east), Math.abs((y - ty - row) * width - north)) < 2500) heights.samples[i] = noData;
    }
    return heights;
  } });
  const look = lookAt(town), { read } = service();
  const heightIn = async (east: number, north: number, lost: (z: number) => boolean) =>
    heightSampler((await readPlace(look, read, { ...options(), adapters: punched(east, north, lost) })).grids)(east, north);
  assert.equal(await heightIn(12_000, 12_000, z => z === 11), 8);
  assert.equal(await heightIn(-20_000, -20_000, () => true), undefined);
  // The sketch does not reach the gap, so it was fine to show.
  const shown: Sketch[] = [];
  await assert.rejects(readPlace(look, read, { ...options(), adapters: punched(12_000, 12_000, () => true), onSketch: sketch => { shown.push(sketch); } }), /heights are missing in the view/);
  assert.equal(shown.length, 1);
});

test('broken or refused heights of the apron still fail the place', async () => {
  const look = lookAt(town), lost = 'height/8/219/99', cut = { bytes: new Uint8Array(0) };
  await assert.rejects(readPlace(look, service(tile => keyOf(tile) === lost ? cut : undefined).read, options()), /height 8\/219\/99: .* cut short/);
  await assert.rejects(readPlace(look, service(tile => keyOf(tile) === lost ? { bytes: null } : tile.z === 7 ? cut : undefined).read, options()), /height 7\/109\/49: .* cut short/);
  const late = new Error('no answer in time'), { read } = service(missing(lost));
  await assert.rejects(readPlace(look, (tiles, signal) => tiles.some(({ z }) => z === 7) ? Promise.reject(late) : read(tiles, signal), options()), error => error === late);
});

test('a nearly full look over open sea still gets the next coarser heights', async () => {
  const eye = { lat: 59, lon: 4.7 }, look = lookAt(eye, { bearing: 270 }), { plan, total } = planned(look), { x, y, width } = locate(eye, 8);
  const lost = [75, 76].map((row): Tile => ({ service: 'height', z: 8, x: 130, y: row })), parents = lost.map(tile => keyOf(above(tile)));
  assert.equal(total, 58);
  assert.ok(lost.every(tile => plan.heights.some(other => keyOf(other) === keyOf(tile))) && parents[0] !== parents[1]);
  const levels = (place: Place) => lost.map(tile => heightSampler(place.grids)((tile.x + 0.5 - x) * width, (y - tile.y - 0.5) * width));
  const gap = service(missing(...lost.map(keyOf)));
  assert.deepEqual(levels(await readPlace(look, gap.read, options())), [7, 7]);
  assert.deepEqual(gap.keys().slice(-2).sort(), parents.sort());
  // The view needs four fine tiles over the first one. If only zoom 9 has heights for
  // them, the last requests go there and to the apron, not to both tiles of zoom 10.
  const over = (tile: Tile) => tile.service === 'height' && tile.z >= 8 && keyOf(above(tile, tile.z - 8)) === keyOf(lost[0]!);
  assert.equal(plan.heights.filter(tile => tile.z === 11 && over(tile)).length, 4);
  const thin = service(tile => over(tile) && tile.z !== 9 ? { bytes: null } : undefined), place = await readPlace(look, thin.read, options());
  assert.deepEqual(thin.keys().slice(-2), ['height/9/261/151', parents[0]]);
  assert.deepEqual([levelIn(place, eye, heightAt('11/1047/605')), levels(place)[1]], [9, 8]);
  // If zoom 9 is missing too, nothing within three zooms is left. Zoom 7 is too coarse to try.
  const sea = service(tile => over(tile) ? { bytes: null } : undefined);
  await assert.rejects(readPlace(look, sea.read, options()), /missing/);
  assert.equal(coarsestHeight(sea.keys()), 8);
  for (const { keys } of [gap, thin, sea]) {
    assert.ok(1 + keys().length <= services.limits.lookRequests);
    assert.equal(new Set(keys()).size, keys().length);
  }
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
