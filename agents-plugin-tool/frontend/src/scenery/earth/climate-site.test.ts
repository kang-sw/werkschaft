import test from 'node:test';
import assert from 'node:assert/strict';
import { checkPlace, checkSketch } from './check.ts';
import { pickGround, siteAt } from './climate-site.ts';
import { climateValues } from './climate-values.ts';
import type { HeightGrid, Land, Outline, Place, PlacePoint, Point, Road, Sketch, WaterArea, WaterLine } from './place.ts';
import { locate } from './plan.ts';

const none = -32768;
const { slopeArm, wideReach, onFlow } = climateValues.site;
const home: Point = { lat: 37.2, lon: 128.5 };

/** Heights every 10 m up to 500 m around a middle. Undefined makes a gap. */
function ground(height: (east: number, north: number) => number | undefined, middle: readonly [number, number] = [0, 0]): HeightGrid {
  const side = 101, spacing = 10, west = middle[0] - 500, north = middle[1] + 500, samples = new Float32Array(side * side);
  for (let row = 0; row < side; row++) for (let column = 0; column < side; column++) {
    samples[row * side + column] = height(west + column * spacing, north - row * spacing) ?? none;
  }
  return { west, north, spacing, width: side, height: side, noData: none, samples };
}

function place(parts: Partial<Place> = {}, eye = home): Place {
  const credit = { text: 'Made-up survey', retrieved: '2026-12-27T10:00:00Z' };
  return checkPlace({
    stage: 'complete', version: 1, generation: 1, point: eye,
    view: { eye, altitude: 100, bearing: 0, pitch: -5, halfAngle: 44, near: 4000, far: 30_000, nearRound: 1300, farRound: 6000 },
    credits: { shapes: credit, heights: credit }, grids: [ground(() => 50)],
    roads: [], railways: [], waterLines: [], waterAreas: [], buildings: [], land: [], places: [], ...parts,
  });
}

function sketchOf({ buildings: _buildings, land: _land, places: _places, ...rest }: Place): Sketch {
  return checkSketch({ ...rest, stage: 'sketch' });
}

const box = (west: number, south: number, size: number) => [west, south, west + size, south, west + size, south + size, west, south + size, west, south];
const square = (west: number, south: number, size: number, holes: number[][] = []): Outline => ({ outer: box(west, south, size), holes });
const line = (path: number[], crossing: Road['crossing'] = 'ground') => ({ path, nodes: path.slice(path.length / 2).map((_, i) => i), crossing, level: 0 });
const road = (kind: Road['kind'], path: number[], crossing?: Road['crossing']): Road => ({ ...line(path, crossing), kind, ramp: false });
const flow = (kind: WaterLine['kind'], path: number[], crossing?: Road['crossing'], intermittent = false): WaterLine => ({ ...line(path, crossing), kind, intermittent });
const water = (kind: WaterArea['kind'], outline: Outline, intermittent = false): WaterArea => ({ ...outline, kind, intermittent });
const land = (kind: Land['kind'], outline: Outline): Land => ({ ...outline, kind });
const spot = (kind: PlacePoint['kind'], east: number, north: number): PlacePoint => ({ kind, east, north });

const near = (actual: number | undefined, expected: number, within = 1e-3) =>
  assert.ok(actual !== undefined && Math.abs(actual - expected) <= within, `${actual} is not ${expected}`);
/** Nodes are numbered through a whole list. */
function numbered<T extends { nodes: number[] }>(lines: T[]): T[] {
  let next = 0;
  return lines.map(item => ({ ...item, nodes: item.nodes.map(() => next++) }));
}

test('the ground is read at the point asked for, the same in a sketch and the complete place', () => {
  const target = { lat: home.lat + 0.02, lon: home.lon - 0.03 }, eye = locate(home, 0), there = locate(target, 0);
  const middle = [Math.round((there.x - eye.x) * eye.width), Math.round((eye.y - there.y) * eye.width)] as const;
  assert.ok(middle[0] < -2000 && middle[1] > 2000);
  const full = place({ grids: [ground(() => 50), ground(() => 270, [Math.round(middle[0] / 10) * 10, Math.round(middle[1] / 10) * 10])] });
  const first = place({ ...full, point: target });
  for (const stage of [full, sketchOf(full)]) {
    assert.deepEqual(pickGround(stage), { east: 0, north: 0, height: 50 });
    const picked = pickGround(stage, target)!;
    near(picked.east, middle[0], 1);
    near(picked.north, middle[1], 1);
    assert.equal(picked.height, 270);
    assert.equal(siteAt(full, picked.east, picked.north)!.height, 270);
  }
  // Without an explicit point it is the one of the place, not the eye.
  assert.equal(pickGround(first)!.height, 270);
  assert.deepEqual(pickGround(sketchOf(first)), pickGround(first));
});

test('a point across the date line is near', () => {
  const eye = { lat: -12.5, lon: 180 }, here = place({ grids: [ground(east => 100 + east / 10)] }, eye);
  assert.deepEqual(pickGround(here, { lat: -12.5, lon: -180 }), { east: 0, north: 0, height: 100 });
  const east = pickGround(here, { lat: -12.5, lon: -179.998 })!, west = pickGround(here, { lat: -12.5, lon: 179.998 })!;
  assert.ok(east.east > 200 && east.east < 230);
  near(west.east, -east.east);
  near(east.height, 100 + east.east / 10);
  const other = pickGround(place({}, { lat: -12.5, lon: -179.999 }), { lat: -12.5, lon: 179.999 })!;
  assert.ok(other.east < -200 && other.east > -230);
});

test('missing ground is unknown and never 0, ground below the sea keeps its height', () => {
  const low = place({ grids: [ground((east, north) => east > 300 ? undefined : north > 300 ? 0 : -28)] });
  assert.equal(pickGround(low)!.height, -28);
  assert.equal(siteAt(low, 0, 0)!.height, -28);
  assert.equal(siteAt(low, 0, 400)!.height, 0);
  assert.equal(siteAt(low, 400, 0), undefined);
  assert.equal(siteAt(low, 5000, 0), undefined);
  assert.equal(pickGround(low, { lat: home.lat, lon: home.lon + 0.004 }), undefined);
  assert.equal(pickGround(low, { lat: 90, lon: 0 }), undefined);
  // The gap is within reach of the wider ground, then of the slope as well.
  const beside = siteAt(low, 300 - wideReach + 10, 0)!, edge = siteAt(low, 300 - slopeArm + 10, 0)!;
  assert.equal(beside.slope, 0);
  assert.equal(beside.relief, undefined);
  assert.equal(edge.height, -28);
  assert.equal(edge.slope, undefined);
  assert.equal(edge.downhillNorth, undefined);
});

test('slope is rise over run and points downhill', () => {
  const at = (height: (east: number, north: number) => number) => siteAt(place({ grids: [ground(height)] }), 0, 0)!;
  const south = at((_, north) => 200 + north * 0.24), north = at((_, up) => 200 - up * 0.1), east = at(right => 200 - right * 0.5), diagonal = at((right, up) => 200 + right * 0.3 + up * 0.4);
  near(south.slope, 0.24);
  near(south.downhillNorth, -1);
  near(north.slope, 0.1);
  near(north.downhillNorth, 1);
  near(east.slope, 0.5);
  near(east.downhillNorth, 0);
  near(diagonal.slope, 0.5);
  near(diagonal.downhillNorth, -0.8);
  for (const { relief } of [south, north, east, diagonal]) near(relief, 0);
  const level = at(() => 50);
  assert.equal(level.slope, 0);
  assert.equal(level.downhillNorth, undefined);
  assert.equal(level.relief, 0);
});

test('relief is positive on a hill and negative in a hollow', () => {
  const cone = (sign: number) => siteAt(place({ grids: [ground((east, north) => 100 - sign * Math.hypot(east, north) / 10)] }), 0, 0)!.relief!;
  assert.ok(cone(1) > 10 && cone(1) < 34);
  near(cone(-1), -cone(1));
});

test('an outline holds what lies in it but not in its holes', () => {
  const here = place({
    land: [land('wood', square(0, 0, 100, [box(40, 40, 20)])), land('grass', square(30, 30, 40)), land('wood', square(-10, -10, 50)), land('sand', square(200, 0, 50, [box(210, 10, 30)]))],
    buildings: [square(-100, -100, 60, [box(-90, -90, 40)])],
    waterAreas: [water('lake', square(-300, 0, 100, [box(-280, 20, 60)]), true)],
  });
  const at = (east: number, north: number) => siteAt(here, east, north)!;
  assert.deepEqual(at(80, 80).land, ['wood']);
  assert.deepEqual(at(50, 50).land, ['grass']);
  assert.deepEqual(at(35, 35).land, ['wood', 'grass']);
  assert.deepEqual(at(150, 0).land, []);
  assert.equal(at(-95, -70).building, true);
  assert.equal(at(-70, -70).building, false);
  assert.deepEqual(at(-290, 50).area, { kind: 'lake', intermittent: true });
  assert.equal(at(-290, 50).waterDistance, 0);
  // An island: the shore is the edge of the hole.
  assert.equal(at(-270, 50).area, undefined);
  assert.equal(at(-270, 50).waterDistance, 10);
  assert.equal(at(225, 20).sandDistance, 10);
});

test('water that stays wins over water that dries up', () => {
  const dry = water('river', square(-50, -50, 100), true), lasting = water('lake', square(-20, -20, 40));
  for (const waterAreas of [[dry, lasting], [lasting, dry]]) {
    assert.deepEqual(siteAt(place({ waterAreas }), 0, 0)!.area, { kind: 'lake', intermittent: false });
  }
});

test('lines count between their points, and tunnels do not', () => {
  const here = place({
    waterLines: numbered([flow('stream', [-300, 40, 300, 40], 'ground', true), flow('ditch', [-300, 43, 300, 43]), flow('canal', [-300, 0, 300, 0], 'tunnel')]),
    roads: numbered([road('track', [-300, -30, 300, -30]), road('minor', [-300, -5, 300, -5], 'tunnel'), road('primary', [-300, -10, 300, -10])]),
  });
  const middle = siteAt(here, 0, 0)!;
  near(middle.waterDistance, 40);
  near(middle.farmRoadDistance, 30);
  assert.equal(middle.flow, undefined);
  assert.equal(middle.settlementDistance, undefined);
  assert.deepEqual(siteAt(here, 0, 40)!.flow, { kind: 'stream', intermittent: true });
  assert.deepEqual(siteAt(here, 0, 42)!.flow, { kind: 'ditch', intermittent: false });
  assert.deepEqual(siteAt(here, 0, 40 - onFlow)!.flow, { kind: 'stream', intermittent: true });
  assert.equal(siteAt(here, 0, 40 - onFlow - 0.1)!.flow, undefined);
  // Past the end the last point is the nearest.
  near(siteAt(here, 330, 0)!.waterDistance, 50);
  near(siteAt(place({ roads: [road('minor', [30, -100, 30, 100])] }), 0, 0)!.farmRoadDistance, 30);
});

test('villages, homes and buildings each show a settlement', () => {
  const distance = (parts: Partial<Place>) => siteAt(place(parts), 0, 0)!.settlementDistance;
  near(distance({ places: [spot('village', 300, 400), spot('locality', 10, 0), spot('district', 20, 0), spot('other', 5, 0)] }), 500);
  near(distance({ land: [land('residential', square(120, -500, 1000)), land('industrial', square(50, -500, 1000))] }), 120);
  near(distance({ buildings: [square(-90, -10, 20)] }), 70);
  assert.equal(distance({ land: [land('residential', square(-10, -10, 20))] }), 0);
  assert.equal(distance({ roads: [road('minor', [-10, 5, 10, 5])], places: [spot('locality', 0, 0)] }), undefined);
});

test('the sea, sand and rivers are measured on their own', () => {
  const sea = water('sea', square(1000, -5000, 10_000)), sand = land('sand', square(900, -100, 100));
  const river = flow('river', [0, 2000, 1000, 2000]), stream = flow('stream', [0, 300, 1000, 300]);
  const coast = siteAt(place({ waterAreas: [sea], land: [sand], waterLines: numbered([river, stream]) }), 0, 0)!;
  near(coast.seaDistance, 1000);
  near(coast.sandDistance, 900);
  near(coast.waterDistance, 300);
  near(coast.mouthDistance, 2000);
  const broad = siteAt(place({ waterAreas: [sea, water('river', square(500, -50, 100))] }), 0, 0)!;
  near(broad.mouthDistance, 500);
  // A river without a sea has no mouth here, and a sea alone is no other water.
  assert.equal(siteAt(place({ waterLines: [river] }), 0, 0)!.mouthDistance, undefined);
  const alone = siteAt(place({ waterAreas: [sea], waterLines: [flow('river', [0, 100, 1000, 100], 'tunnel')] }), 0, 0)!;
  assert.equal(alone.mouthDistance, undefined);
  assert.equal(alone.waterDistance, undefined);
  assert.equal(alone.sandDistance, undefined);
});

test('a spot leaves the place as it was', () => {
  const here = place({ land: [land('wood', square(0, 0, 100))], waterAreas: [water('sea', square(0, 0, 50))] }), before = structuredClone(here);
  const site = siteAt(here, 10, 10)!;
  assert.deepEqual([site.east, site.north, site.seaDistance], [10, 10, 0]);
  assert.deepEqual(site.area, { kind: 'sea', intermittent: false });
  assert.deepEqual(here, before);
});
