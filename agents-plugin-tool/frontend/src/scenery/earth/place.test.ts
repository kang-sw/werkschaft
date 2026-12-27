import test from 'node:test';
import assert from 'node:assert/strict';
import { checkLook, checkPlace, checkSketch, limits } from './check.ts';
import { decodePlace, encodePlace } from './codec.ts';
import { heightSampler } from './heights.ts';
import type { HeightGrid, Place, Sketch, View } from './place.ts';

const none = -32768;
const box = (west: number, south: number, size: number) => [west, south, west + size, south, west + size, south + size, west, south + size, west, south];

function grid(west: number, north: number, spacing: number, rows: number[][]): HeightGrid {
  return { west, north, spacing, width: rows[0]!.length, height: rows.length, noData: none, samples: new Float32Array(rows.flat()) };
}

function view(): View {
  return { eye: { lat: -12.5, lon: 180 }, altitude: 65, bearing: 0, pitch: -5, halfAngle: 44, near: 4000, far: 30000, nearRound: 1300, farRound: 6000 };
}

function coverage() {
  const credit = { text: 'Made-up survey', retrieved: '2026-12-27T10:00:00Z', date: '2026-12-01' };
  return { version: 1 as const, generation: 3, point: { lat: -12.5, lon: -180 }, view: view(), credits: { shapes: credit, heights: { ...credit } }, grids: [grid(-10, 10, 10, [[0, -4, 2], [0, 5, 2], [none, 5, 7.5]])] };
}

function network() {
  return {
    roads: [
      { path: [-50, 0, 0, 0, 50, 0], nodes: [0, 1, 2], crossing: 'ground' as const, level: 0, kind: 'minor' as const, ramp: false },
      { path: [0, -50, 0, 0, 0, 50], nodes: [3, 4, 5], crossing: 'bridge' as const, level: 1, kind: 'primary' as const, ramp: false },
      { path: [0, 50, 9, 99], nodes: [5, 6], crossing: 'ground' as const, level: 0, kind: 'primary' as const, ramp: true },
    ],
    railways: [{ path: [0, 7, 40, 7], nodes: [0, 1], crossing: 'tunnel' as const, level: -1, kind: 'rail' as const }],
    waterLines: [{ path: [1, 1, 2, 5], nodes: [0, 1], crossing: 'ground' as const, level: 0, kind: 'stream' as const, intermittent: true }],
    waterAreas: [{ outer: box(100, 100, 50), holes: [box(110, 110, 10), box(130, 110, 10)], kind: 'lake' as const, intermittent: false }],
  };
}

function sketch(): Sketch {
  return { stage: 'sketch', ...coverage(), ...network() };
}

function place(): Place {
  return {
    stage: 'complete', ...coverage(), ...network(),
    buildings: [{ outer: box(20, 20, 8), holes: [] }, { outer: box(40, 20, 9), holes: [box(42, 22, 3)], height: 12.5, colour: '#a0B1c2' }],
    land: [{ outer: box(-90, -90, 30), holes: [], kind: 'ice' }],
    places: [{ east: 5, north: -5, kind: 'village' }, { east: 6, north: -7, kind: 'town', name: '영월 [Yeongwol]' }],
  };
}

/** A valid place with one field replaced or removed, by its path of names. */
function changed<T>(make: () => T, path: string, value: unknown): T {
  const whole = make(), names = path.split('.');
  let at = whole as Record<string, unknown>;
  for (const name of names.slice(0, -1)) at = at[name] as Record<string, unknown>;
  if (value === undefined) delete at[names.at(-1)!]; else at[names.at(-1)!] = value;
  return whole;
}

test('a sketch and a complete place pass only as their own stage', () => {
  const partial = sketch(), full = place();
  assert.equal(checkSketch(partial), partial);
  assert.equal(checkPlace(full), full);
  assert.throws(() => checkPlace(partial), /stage/);
  assert.throws(() => checkPlace({ ...partial, stage: 'complete' }), /buildings/);
  assert.throws(() => checkSketch(full), /unknown field/);
  assert.throws(() => checkSketch({ ...partial, stage: 'complete' }), /stage/);
});

test('an almost empty map is valid, missing lists are not', () => {
  const empty = { ...place(), roads: [], railways: [], waterLines: [], waterAreas: [], buildings: [], land: [], places: [] };
  assert.equal(checkPlace(empty), empty);
  for (const name of ['roads', 'railways', 'waterLines', 'waterAreas', 'buildings', 'land', 'places', 'grids', 'credits', 'view']) {
    assert.throws(() => checkPlace(changed(place, name, undefined)), Error, name);
  }
});

test('a sketch may cover only a round, a complete place needs near detail', () => {
  const round = { ...view(), near: 0, nearRound: 0, far: 6000, farRound: 6000 };
  checkSketch({ ...sketch(), view: round });
  assert.throws(() => checkPlace({ ...place(), view: round }), /near/);
});

test('a look takes a point or a supplied view, up to the poles', () => {
  checkLook({ generation: 0, point: { lat: 90, lon: -180 } });
  checkLook({ generation: 1, point: { lat: 0, lon: 0 }, view: { ...view(), eye: { lat: -90, lon: 0 } } });
  for (const bad of [null, [], {}, { generation: -1, point: { lat: 0, lon: 0 } }, { generation: 0, point: { lat: 90.1, lon: 0 } }, { generation: 0, point: { lat: 0, lon: 181 } }, { generation: 0, point: { lat: 0, lon: 0, zoom: 3 } }, { generation: 0, point: { lat: 0, lon: 0 }, url: '' }]) {
    assert.throws(() => checkLook(bad), Error, JSON.stringify(bad));
  }
});

test('bad scalar fields are refused by name', () => {
  const cases: [string, unknown, RegExp][] = [
    ['version', 2, /version/], ['generation', 1.5, /generation/], ['source', 'x', /unknown field source/],
    ['view.eye.lat', 86, /lat/], ['view.altitude', NaN, /altitude/], ['view.altitude', Infinity, /altitude/], ['view.bearing', 360, /bearing/], ['view.halfAngle', 0, /halfAngle/],
    ['view.near', 30001, /near/], ['view.nearRound', 5000, /nearRound/], ['view.farRound', 30001, /farRound/], ['view.zoom', 1, /unknown field zoom/],
    ['credits.shapes.text', ' ', /text/], ['credits.shapes.text', 'x'.repeat(limits.credit + 1), /text/],
    ['credits.heights.retrieved', '2026-02-30T10:00:00Z', /retrieved/], ['credits.heights.retrieved', '2026-12-27T10:00:00+09:00', /retrieved/], ['credits.heights.retrieved', '2026-12-27T24:00:00Z', /retrieved/],
    ['credits.shapes.date', '2026-02-29', /date/], ['credits.shapes.date', '2026-13-01', /date/], ['credits.shapes.date', '2026', /date/],
    ['roads.0.kind', 'busway', /roads\[0\]: kind/], ['roads.0.ramp', 1, /ramp/], ['roads.0.level', 0.5, /level/], ['roads.0.crossing', 'ford', /crossing/], ['roads.0.surface', 'gravel', /unknown field/],
    ['railways.0.ramp', false, /railways\[0\]: unknown field ramp/], ['waterLines.0.intermittent', undefined, /intermittent/], ['waterAreas.0.kind', 'ocean', /kind/],
    ['buildings.0.height', 0, /height/], ['buildings.0.height', NaN, /height/], ['buildings.1.colour', 'red', /colour/],
    ['land.0.kind', 'glacier', /kind/], ['places.0.name', '', /name/], ['places.0.east', '5', /east/],
  ];
  for (const [path, value, message] of cases) assert.throws(() => checkPlace(changed(place, path, value)), message, `${path} = ${String(value)}`);
  checkPlace(changed(place, 'credits.shapes.date', undefined));
  checkPlace(changed(place, 'credits.shapes.date', '2024-02-29'));
});

test('paths and rings are whole, closed and have area', () => {
  const cases: [string, unknown, RegExp][] = [
    ['roads.0.path', [0, 0, 1, 1, 2], /half a point/], ['roads.0.path', [0, 0, 0, 0, 1, 1], /repeats/], ['roads.0.path', [0, 0, 1, NaN, 2, 2], /point 1/], ['roads.0.path', [0, 0, 1, 1e9, 2, 2], /point 1/],
    ['land.0.outer', [0, 0, 5, 0, 5, 5, 0, 5], /closed/], ['land.0.outer', [0, 0, 5, 0, 0, 0], /fewer/], ['land.0.outer', [0, 0, 5, 0, 9, 0, 0, 0], /area/],
    ['waterAreas.0.holes', undefined, /holes/], ['waterAreas.0.holes', [box(300, 300, 5)], /outside/], ['waterAreas.0.holes', [box(90, 90, 70)], /larger/],
  ];
  for (const [path, value, message] of cases) assert.throws(() => checkPlace(changed(place, path, value)), message, `${path} = ${JSON.stringify(value)}`);
});

test('nodes connect lines at one spot and never two passing levels', () => {
  assert.throws(() => checkPlace(changed(place, 'roads.0.nodes', [0, 1])), /match/);
  assert.throws(() => checkPlace(changed(place, 'roads.1.nodes', [3, 1, 5])), /different levels/);
  assert.throws(() => checkPlace(changed(place, 'roads.2.nodes', [0, 6])), /two spots/);
  assert.throws(() => checkPlace(changed(place, 'roads.2.nodes', [5, 7])), /without gaps/);
  assert.throws(() => checkPlace(changed(place, 'roads.2.nodes', [5, Number.MAX_SAFE_INTEGER])), /without gaps/);
  assert.throws(() => checkPlace(changed(place, 'roads.2.nodes', [5, -1])), /node/);
  const joined = place();
  Object.assign(joined.roads[1]!, { crossing: 'ground', level: 0, nodes: [3, 1, 4] });
  joined.roads[2]!.nodes = [4, 5];
  checkPlace(joined);
});

test('grids are bounded, typed and hold the eye', () => {
  const cases: [string, unknown, RegExp][] = [
    ['grids.0.width', 0, /width/], ['grids.0.width', limits.gridSide + 1, /width/], ['grids.0.width', 2, /fill/], ['grids.0.spacing', 0, /spacing/], ['grids.0.west', -4.1e7, /west/],
    ['grids.0.noData', 0, /noData/], ['grids.0.noData', NaN, /noData/], ['grids.0.noData', -32768.1, /noData/], ['grids.0.samples', [0, 0, 0, 0, 0, 0, 0, 0, 0], /samples/],
    ['grids.0.samples', new Float32Array(9).fill(NaN), /sample 0/], ['grids.0.samples', new Float32Array(9).fill(9001), /sample 0/],
    ['grids.0.samples', new Float32Array(9).fill(none), /at the eye/], ['grids.0.west', 100, /at the eye/], ['grids', [], /at the eye/],
  ];
  for (const [path, value, message] of cases) assert.throws(() => checkPlace(changed(place, path, value)), message, `${path} = ${String(value)}`);
  const one = grid(0, 0, 10, [[1]]);
  assert.throws(() => checkPlace({ ...place(), grids: Array(limits.grids + 1).fill(one) }), /at most 60/);
  assert.throws(() => checkPlace({ ...place(), grids: Array(16).fill({ ...one, width: 1024, height: 1024 }) }), /samples/);
  // A supplied eye wins over mapped ground, which can include roofs.
  checkPlace(changed(place, 'view.altitude', -20));
});

test('too many shapes are refused before they are read', () => {
  assert.throws(() => checkPlace({ ...place(), roads: Array(limits.shapes + 1) }), /more than 250000 shapes/);
});

test('zero, negative and level ground are heights, noData is not', () => {
  const at = heightSampler([grid(0, 0, 10, [[0, 0, -430], [0, 0, none]])]);
  assert.equal(at(5, -5), 0);
  assert.equal(at(0, 0), 0);
  assert.equal(at(20, 0), -430);
  assert.equal(at(15, 0), -215);
  assert.equal(at(15, -5), undefined);
  assert.equal(at(20.1, 0), undefined);
  assert.equal(at(NaN, 0), undefined);
});

test('sampling runs across grid edges and corners', () => {
  // One slope, east + 2 * north, cut into four grids of different sizes.
  const slope = (west: number, north: number, width: number, height: number) => grid(west, north, 10, Array.from({ length: height }, (_, r) => Array.from({ length: width }, (_, c) => west + c * 10 + 2 * (north - r * 10))));
  const at = heightSampler([slope(-30, 20, 3, 2), slope(0, 20, 4, 2), slope(-30, 0, 3, 3), slope(0, 0, 4, 3)]);
  for (const [east, north] of [[-5, 15], [-5, 5], [12, 5], [-10, 10], [-3, 7.5], [30, -20], [-30, 20], [30 + 1e-9, 0]] as const) {
    assert.ok(Math.abs(at(east, north)! - (east + 2 * north)) < 1e-4, `${east}, ${north}`);
  }
  assert.equal(at(31, 0), undefined);
});

test('missing fine samples fall back to the next coarser grid', () => {
  const fine = grid(0, 0, 10, [[1, 1, 1], [1, none, 1], [1, 1, 1]]);
  const beside = grid(30, 0, 10, [[1], [1], [1]]);
  const coarse = grid(-100, 100, 100, [[50, 50, 50], [50, 50, 50], [50, 50, 50]]);
  for (const grids of [[fine, coarse, beside], [coarse, beside, fine]]) {
    const at = heightSampler(grids);
    assert.equal(at(5, -5), 50);
    assert.equal(at(20, -5), 1);
    assert.equal(at(25, -15), 1);
    assert.equal(at(35, 0), 50);
    assert.equal(at(-150, 0), undefined);
  }
});

test('grids that cannot be joined are refused', () => {
  const rows = [[1, 1], [1, 1]];
  assert.throws(() => heightSampler([grid(0, 0, 10, rows), grid(25, 0, 10, rows)]), /lattice/);
  assert.throws(() => heightSampler([grid(0, 0, 10, rows), grid(10, 0, 10, rows)]), /overlap/);
});

test('a place file gives the same place back', () => {
  const full = place();
  full.grids.push(grid(-200, 200, 100, [[1, 2, 3, 4], [5, 6, 7, 8], [9, 10, 11, none]]));
  const bytes = encodePlace(full);
  assert.deepEqual(decodePlace(bytes), full);
  const shifted = new Uint8Array(bytes.length + 3);
  shifted.set(bytes, 3);
  assert.deepEqual(decodePlace(shifted.subarray(3)), full);
  assert.throws(() => encodePlace(sketch() as unknown as Place), /stage/);
});

test('a damaged place file is refused', () => {
  const good = encodePlace(place()), headerBytes = 16;
  const word = (at: number, value: number) => { const bytes = good.slice(); new DataView(bytes.buffer).setUint32(at, value, true); return bytes; };
  assert.throws(() => decodePlace(new Uint8Array(0)), /cut short/);
  assert.throws(() => decodePlace(word(0, 1)), /not a place file/);
  assert.throws(() => decodePlace(word(4, 2)), /version/);
  assert.throws(() => decodePlace(word(8, 0xfffffffc)), /too large/);
  assert.throws(() => decodePlace(word(12, 0xffffffff)), /too large/);
  assert.throws(() => decodePlace(word(12, 8)), /length/);
  assert.throws(() => decodePlace(good.subarray(0, -1)), /length/);
  assert.throws(() => decodePlace(new Uint8Array([...good, 0])), /length/);
  const broken = good.slice();
  broken[headerBytes] = 0xff;
  assert.throws(() => decodePlace(broken));
  const lost = good.slice();
  new DataView(lost.buffer).setFloat32(good.length - 4, NaN, true);
  assert.throws(() => decodePlace(lost), /sample 8/);
});

test('hostile shapes in a place file are refused', () => {
  const file = (json: string, samples: number) => {
    const text = new TextEncoder().encode(json.padEnd(Math.ceil(json.length / 4) * 4)), bytes = new Uint8Array(16 + text.length + samples * 4), data = new DataView(bytes.buffer);
    bytes.set(encodePlace(place()).subarray(0, 8));
    data.setUint32(8, text.length, true);
    data.setUint32(12, samples, true);
    bytes.set(text, 16);
    return bytes;
  };
  assert.throws(() => decodePlace(file('null', 0)), /grids/);
  assert.throws(() => decodePlace(file('{"grids":[null]}', 0)), /grids/);
  assert.throws(() => decodePlace(file('{"grids":[{"width":1024,"height":1024}]}', 1)), /do not match/);
  assert.throws(() => decodePlace(file('{"grids":[{"width":1,"height":1,"samples":[1]}]}', 1)), /wrong part/);
  assert.throws(() => decodePlace(file(`[${'[],'.repeat(limits.shapes * 3 + 200)}[]]`, 0)), /too many shapes/);
  assert.throws(() => decodePlace(file('{"grids":[],"__proto__":{"stage":"complete"}}', 0)), /unknown field __proto__/);
});
