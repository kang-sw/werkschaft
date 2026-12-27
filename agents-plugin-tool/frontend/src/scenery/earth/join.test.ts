import test from 'node:test';
import assert from 'node:assert/strict';
import { checkPlace, limits } from './check.ts';
import { joinShapes } from './join.ts';
import type { Line, Outline, Path, Place, Point, Road, Shapes, WaterLine } from './place.ts';
import type { Fragments, MapTile } from './tiles.ts';

// Shapes are written in units right and down from the eye, 4096 to a tile of
// zoom 14. The eye is where four tiles meet, so tile 0/0 is right and down of it.
const origin: Point = { lat: 0, lon: 0 };
const unit = 40_075_017 / 2 ** 14 / 4096;
const buffer = 64;

type Draw = {
  path: (...corners: number[]) => Path;
  /** A rectangle, cut off where the buffer of the tile ends. */
  box: (left: number, top: number, right: number, bottom: number) => Path;
};

function tile(z: number, x: number, y: number, draw: (at: Draw) => Partial<Fragments> = () => ({})): MapTile {
  const size = 4096 * 2 ** (14 - z), spare = buffer * 2 ** (14 - z), half = 2 ** z / 2;
  const path = (...corners: number[]) => corners.map((v, i) => v / size - (i % 2 ? y : x));
  const fit = (v: number, at: number) => Math.max(at * size - spare, Math.min((at + 1) * size + spare, v));
  const box = (left: number, top: number, right: number, bottom: number) => {
    const l = fit(left, x), t = fit(top, y), r = fit(right, x), b = fit(bottom, y);
    return path(l, t, r, t, r, b, l, b, l, t);
  };
  const none: Fragments = { roads: [], railways: [], waterLines: [], waterAreas: [], land: [], buildings: [], places: [] };
  return { z, x: half + x, y: half + y, shapes: { ...none, ...draw({ path, box }) } };
}

const ground = { crossing: 'ground' as const, level: 0 }, bridge = { crossing: 'bridge' as const, level: 1 }, tunnel = { crossing: 'tunnel' as const, level: -1 };
const road = (path: Path, grade: Omit<Line, 'path' | 'nodes'> = ground) => ({ path, ...grade, kind: 'minor' as const, ramp: false });
const stream = (path: Path) => ({ path, ...ground, kind: 'stream' as const, intermittent: false });
const lake = (outer: Path, ...holes: Path[]) => ({ outer, holes, kind: 'lake' as const, intermittent: false });
const four = (draw: (at: Draw) => Partial<Fragments>) => [tile(14, -1, -1, draw), tile(14, 0, -1, draw), tile(14, -1, 0, draw), tile(14, 0, 0, draw)];

/** Joins the tiles and lets the check of a complete place look at the result. */
function join(near: readonly MapTile[], far: readonly MapTile[] = [], eye = origin): Shapes {
  const shapes = joinShapes(near, far, eye), credit = { text: 'Made-up survey', retrieved: '2026-12-27T10:00:00Z' };
  const view = { eye, altitude: 65, bearing: 0, pitch: 0, halfAngle: 44, near: 4000, far: 30000, nearRound: 1300, farRound: 6000 };
  const place: Place = {
    stage: 'complete', version: 1, generation: 0, point: eye, view, credits: { shapes: credit, heights: credit },
    grids: [{ west: -5, north: 5, spacing: 10, width: 2, height: 2, noData: -32768, samples: new Float32Array(4) }], ...shapes,
  };
  checkPlace(place);
  return shapes;
}

/** Back to units right and down, to a quarter. */
const units = (path: Path) => path.map((v, i) => Math.round((i % 2 ? -v : v) / unit * 4) / 4 + 0);
const paths = (lines: readonly Line[]) => lines.map(({ path }) => units(path));
function area(path: Path): number {
  let twice = 0;
  for (let i = 0; i + 3 < path.length; i += 2) twice += path[i]! * path[i + 3]! - path[i + 2]! * path[i + 1]!;
  return Math.abs(twice) / 2 / unit / unit;
}
/** The areas of outlines in square units, each less its holes, small ones first. */
const areas = (outlines: readonly Outline[]) => outlines.map(({ outer, holes }) => holes.reduce((left, hole) => left - area(hole), area(outer))).sort((a, b) => a - b);
function near(actual: readonly number[], expected: readonly number[]): void {
  assert.equal(actual.length, expected.length, `${actual} is not ${expected}`);
  actual.forEach((value, i) => assert.ok(Math.abs(value - expected[i]!) <= expected[i]! * 1e-3, `${actual} is not ${expected}`));
}
/** The node numbers that both lines have. */
const shared = (a: Line, b: Line) => a.nodes.filter(node => b.nodes.includes(node));

test('a road over an edge becomes one line in metres from the eye', () => {
  const { roads } = join([
    tile(14, -1, 0, ({ path }) => ({ roads: [road(path(-1000, 500, 50, 710))] })),
    tile(14, 0, 0, ({ path }) => ({ roads: [road(path(-50, 690, 1000, 900))] })),
  ]);
  assert.equal(roads.length, 1);
  assert.deepEqual(roads[0], { ...road([-597.16, -298.58, 0, -418.01, 597.16, -537.45]), nodes: [0, 1, 2] });
});

test('coordinates are scaled for the latitude and go on over the date line', () => {
  // At 60 degrees everything is half as wide. The eye lies on the edge at 180 degrees.
  const eye = { lat: 60, lon: 180 }, row = Math.floor((1 - Math.asinh(Math.tan(Math.PI / 3)) / Math.PI) / 2 * 2 ** 14);
  const make = (x: number, roads: Path) => ({ ...tile(14, 0, 0, () => ({ roads: [road(roads)] })), x, y: row });
  const { roads } = join([make(2 ** 14 - 1, [0, 0.5, 1, 0.5]), make(2 ** 14, [0, 0.5, 1, 0.5])], [], eye);
  assert.equal(roads.length, 1);
  const { path } = roads[0]!, size = Math.round(40_075_017 / 2 ** 14 / 2 * 100) / 100;
  assert.deepEqual([path[0], path[2], path[4]], [-size, 0, size]);
  assert.ok(path[1] === path[3] && Math.abs(path[1]!) < size);
});

test('zero is never negative and all numbers are whole centimetres', () => {
  const { roads } = join([tile(14, 0, 0, ({ path }) => ({ roads: [road(path(0, 0, 333, 777, 0, 1234)), road(path(10, 0, 40, 0))] }))]);
  const all = roads.flatMap(({ path }) => path);
  assert.ok(all.includes(0) && !all.some(value => Object.is(value, -0)));
  assert.ok(all.every(value => value === Math.round(value * 100) / 100));
});

test('ends that two tiles round differently meet, others stay apart', () => {
  const make = (right: number) => join([
    tile(14, -1, 0, ({ path }) => ({ roads: [road(path(-1000, 700, 0, 700))] })),
    tile(14, 0, 0, ({ path }) => ({ roads: [road(path(0, right, 1000, 700))] })),
  ]).roads;
  assert.deepEqual(paths(make(702)), [[-1000, 700, 0, 700, 1000, 700]]);
  assert.equal(make(720).length, 2);
});

test('a road on an edge or through a corner is there once', () => {
  assert.deepEqual(paths(join(four(({ path }) => ({ roads: [road(path(0, 100, 0, 900))] }))).roads), [[0, 100, 0, 900]]);
  assert.deepEqual(paths(join(four(({ path }) => ({ roads: [road(path(100, 0, 900, 0))] }))).roads), [[100, 0, 900, 0]]);
  assert.deepEqual(paths(join(four(({ path }) => ({ roads: [road(path(-500, -500, 500, 500))] }))).roads), [[-500, -500, 0, 0, 500, 500]]);
  // Without a neighbour the edge still belongs to the tile.
  assert.deepEqual(paths(join([tile(14, -1, 0, ({ path }) => ({ roads: [road(path(0, 100, 0, 900))] }))]).roads), [[0, 100, 0, 900]]);
});

test('water keeps its direction over an edge', () => {
  const make = (...right: number[]) => join([
    tile(14, -1, 0, ({ path }) => ({ waterLines: [stream(path(50, 700, -1000, 700))] })),
    tile(14, 0, 0, ({ path }) => ({ waterLines: [stream(path(...right))] })),
  ]).waterLines;
  assert.deepEqual(paths(make(1000, 700, -50, 700)), [[1000, 700, 0, 700, -1000, 700]]);
  // Two streams that both run away from the edge stay two, but touch.
  const [a, b] = make(-50, 700, 1000, 700) as [WaterLine, WaterLine];
  assert.deepEqual(units(b.path), [0, 700, 1000, 700]);
  assert.deepEqual(shared(a, b), [a.nodes[0]]);
});

test('a line that leaves out a tee or a crossing gets the point back', () => {
  const { roads } = join([tile(14, 0, 0, ({ path }) => ({
    roads: [road(path(100, 500, 1100, 500)), road(path(400, 501, 400, 900)), road(path(700, 100, 700, 900))],
  }))]);
  const [long, tee, cross] = roads as [Road, Road, Road];
  assert.deepEqual(units(long.path), [100, 500, 400, 501, 700, 500, 1100, 500]);
  assert.deepEqual(shared(long, tee), [tee.nodes[0]]);
  assert.deepEqual(shared(long, cross), [cross.nodes[1]]);
  assert.deepEqual(shared(tee, cross), []);
});

test('bridges and tunnels pass without a connection, also at a common point', () => {
  const { roads, railways } = join([tile(14, 0, 0, ({ path }) => ({
    roads: [
      road(path(100, 500, 1100, 500)),
      road(path(400, 100, 400, 900), bridge),
      road(path(700, 100, 700, 900), tunnel),
    ],
    railways: [{ path: path(100, 700, 1100, 700), ...ground, kind: 'rail' }],
  }))]);
  assert.deepEqual(roads.flatMap(({ nodes }) => nodes), [0, 1, 2, 3, 4, 5]);
  assert.deepEqual(railways[0]!.nodes, [0, 1]);
  const [below, above] = join([tile(14, 0, 0, ({ path }) => ({
    roads: [road(path(100, 500, 400, 500, 1100, 500)), road(path(400, 100, 400, 500, 400, 900), bridge)],
  }))]).roads as [Road, Road];
  assert.deepEqual(units(below.path).slice(2, 4), units(above.path).slice(2, 4));
  assert.deepEqual(shared(below, above), []);
});

test('a bridge is connected to the roads at its ends', () => {
  const [before, over, after, side] = join([tile(14, 0, 0, ({ path }) => ({
    roads: [road(path(100, 500, 400, 500)), road(path(400, 500, 600, 500), bridge), road(path(600, 500, 1100, 500)), road(path(600, 100, 600, 500, 600, 900))],
  }))]).roads as [Road, Road, Road, Road];
  assert.deepEqual(shared(before, over), [over.nodes[0]]);
  assert.deepEqual(shared(after, over), [over.nodes[1]]);
  assert.deepEqual(shared(side, over), [over.nodes[1]]);
});

/** Every node is one place, so lines without a common node never run on one another. */
const strangers = (lines: readonly Line[], others: readonly Line[]) => lines.every(a => others.every(b => shared(a, b).length === 0));

test('a track that changes its level beside another one stays off it', () => {
  // The tunnel and the tracks up to it meet end to end, two steps of the grid from a track that goes on.
  for (const deep of [bridge, tunnel]) {
    const { roads } = join([tile(14, 0, 0, ({ path }) => ({
      roads: [road(path(100, 500, 3000, 500)), road(path(100, 502, 1000, 502)), road(path(1000, 502, 1006, 502), deep), road(path(1006, 502, 3000, 502))],
    }))]);
    const [other, before, under, after] = roads as [Road, Road, Road, Road];
    assert.deepEqual(units(other.path), [100, 500, 3000, 500]);
    assert.ok(strangers([other], [before, under, after]));
    assert.deepEqual([shared(before, under), shared(under, after)], [[under.nodes[0]], [under.nodes[1]]]);
  }
});

test('tracks side by side go on from fine into coarse tiles without touching', () => {
  // The coarse grid has steps of 8 units, so that both tracks are one step apart in it.
  const { roads } = join(
    [tile(14, 0, 0, ({ path }) => ({ roads: [road(path(1000, 700, 4100, 700)), road(path(1000, 708, 4100, 708))] }))],
    [tile(11, 0, 0, ({ path }) => ({ roads: [road(path(1000, 704, 20000, 704)), road(path(1000, 712, 20000, 712))] }))],
  );
  assert.deepEqual(paths(roads), [[1000, 700, 4096, 700, 8192, 704, 16384, 704, 20000, 704], [1000, 708, 4096, 708, 8192, 712, 16384, 712, 20000, 712]]);
  assert.ok(strangers([roads[0]!], [roads[1]!]));
});

test('tracks that only cross where they are rounded do not meet, a line across them meets each', () => {
  const { roads } = join([tile(14, 0, 0, ({ path }) => ({
    roads: [
      road(path(100, 500, 400, 501, 700, 500, 1000, 501, 1300, 500)), road(path(100, 501, 400, 500, 700, 501, 1000, 500, 1300, 501)),
      road(path(100, 800, 1300, 800)), road(path(100, 802, 1300, 802)), road(path(550, 700, 550, 900)), road(path(850, 700, 850, 900)),
    ],
  }))]);
  const [a, b, upper, lower, ...across] = roads as [Road, Road, Road, Road, ...Road[]];
  assert.ok(strangers([a], [b]));
  assert.ok(strangers([upper], [lower]));
  for (const street of across) assert.deepEqual([shared(street, upper).length, shared(street, lower).length], [1, 1]);
});

test('roads that end at a road from both sides or at a flat angle are joined to it', () => {
  const { roads } = join([tile(14, 0, 0, ({ path }) => ({
    roads: [road(path(100, 500, 3000, 500)), road(path(600, 100, 800, 501)), road(path(800, 501, 1000, 900)), road(path(1500, 501, 1900, 540))],
  }))]);
  const [main, from, to, ramp] = roads as [Road, Road, Road, Road];
  assert.deepEqual(shared(main, from), [from.nodes.at(-1)]);
  assert.deepEqual(shared(main, to), [from.nodes.at(-1)]);
  assert.deepEqual(shared(main, ramp), [ramp.nodes[0]]);
});

test('a road that ends a step inside a small roundabout meets it once', () => {
  const { roads } = join([tile(14, 0, 0, ({ path }) => ({
    roads: [road(path(500, 500, 503, 503, 500, 506, 497, 503, 500, 500)), road(path(400, 400, 501, 500))],
  }))]);
  const [round, up] = roads as [Road, Road];
  assert.deepEqual(shared(up, round), [up.nodes.at(-1)]);
});

test('a lake with an island over four tiles is one outline', () => {
  const { waterAreas } = join(four(({ box }) => ({ waterAreas: [lake(box(-1000, -800, 1000, 900), box(-300, -200, 100, 400))] })));
  assert.equal(waterAreas.length, 1);
  assert.equal(waterAreas[0]!.holes.length, 1);
  near(areas(waterAreas), [2000 * 1700 - 400 * 600]);
});

test('an island away from the edges stays in its lake', () => {
  const { waterAreas } = join(four(({ box }) => ({ waterAreas: [lake(box(-1000, -800, 1000, 900), box(300, 200, 400, 500))] })));
  // Every tile was given the island, only one may add it.
  assert.deepEqual(waterAreas.map(({ holes }) => holes.length), [1]);
  near(areas(waterAreas), [2000 * 1700 - 100 * 300]);
});

test('sea that fills tiles is one outline up to the coast', () => {
  const sea = (outer: Path) => ({ ...lake(outer), kind: 'sea' as const });
  const { waterAreas } = join([
    ...four(({ box }) => ({ waterAreas: [sea(box(-9000, -9000, 9000, 9000))] })).slice(0, 3),
    tile(14, 0, 0, ({ box }) => ({ waterAreas: [sea(box(-9000, -9000, 1000, 9000))] })),
  ]);
  assert.equal(waterAreas.length, 1);
  near(areas(waterAreas), [4096 * 4096 * 3 + 1000 * 4096]);
});

test('two tiles that see a shore differently leave no gap', () => {
  const { waterAreas } = join([
    tile(14, -1, 0, ({ box }) => ({ waterAreas: [lake(box(-1000, 200, 1000, 800))] })),
    tile(14, 0, 0, ({ box }) => ({ waterAreas: [lake(box(-1000, 203, 1000, 799))] })),
  ]);
  assert.equal(waterAreas.length, 1);
  assert.ok(Math.abs(areas(waterAreas)[0]! - (600 + 596) * 1000) < 2 * 1000);
});

test('areas of one kind that overlap or touch keep their own outlines', () => {
  const land = (outer: Path) => ({ outer, holes: [], kind: 'residential' as const });
  const make = (...boxes: [number, number, number, number][]) => join(four(({ box }) => ({ land: boxes.map(corners => land(box(...corners))) }))).land;
  // They share a side, so both begin at the same place on the edge.
  near(areas(make([-500, 200, 500, 600], [-800, 200, 300, 900])), [1000 * 400, 1100 * 700]);
  near(areas(make([-500, -900, 500, 100], [-500, 100, 500, 700])), [1000 * 600, 1000 * 1000]);
  near(areas(make([-900, -900, 900, 900], [-900, -900, 900, 900])), [1800 * 1800, 1800 * 1800]);
});

test('areas that a far tile shows as one do not run over themselves', () => {
  const land = (outer: Path) => ({ outer, holes: [], kind: 'residential' as const });
  const make = (...boxes: [number, number, number, number][]) => join(
    [tile(14, 0, 0, ({ box }) => ({ land: boxes.map(corners => land(box(...corners))) }))],
    [tile(11, 0, 0, ({ box }) => ({ land: [land(box(1000, 500, 6000, 3000))] }))],
  ).land;
  const beyond = (6000 - 4096) * 2500;
  // Side by side they become one area with the far part.
  near(areas(make([1000, 500, 5000, 1200], [2000, 1200, 5000, 3000])), [3096 * 700 + 2096 * 1800 + beyond]);
  // Where they overlap, the part they share lies on top as an area of its own.
  near(areas(make([1000, 500, 5000, 1900], [2000, 1200, 5000, 3000])), [2096 * 700, 3096 * 1400 + 2096 * 1100 + beyond]);
});

test('houses at an edge are there once and keep height and colour', () => {
  const house = (outer: Path, height?: number) => ({ outer, holes: [], ...(height && { height, colour: '#aabbcc' }) });
  const { buildings } = join(four(({ box }) => ({ buildings: [house(box(-30, 100, -2, 130), 9), house(box(2, 100, 30, 130)), house(box(-20, 200, 20, 240), 12)] })));
  assert.equal(buildings.length, 3);
  near(areas(buildings), [28 * 30, 28 * 30, 40 * 40]);
  assert.deepEqual(buildings.map(({ height }) => height ?? 0).sort((a, b) => a - b), [0, 9, 12]);
  assert.equal(buildings.find(({ height }) => height === undefined)!.colour, undefined);
});

test('a near tile hides the far one under it, also where it is empty', () => {
  const far = tile(11, 0, 0, ({ path, box }) => ({
    waterAreas: [lake(box(0, 0, 32768, 32768))],
    roads: [road(path(1000, 6000, 20000, 6000))],
    places: [{ x: 0.2, y: 0.2, kind: 'town', name: 'Under' }, { x: 0.5, y: 0.5, kind: 'town', name: 'Beside' }],
  }));
  const { waterAreas, roads, places } = join([tile(14, 1, 1)], [far]);
  assert.deepEqual(waterAreas.map(({ holes }) => holes.length), [1]);
  near(areas(waterAreas), [32768 ** 2 - 4096 ** 2]);
  // What is left of the far tile is cut into squares, which adds a point at 16384.
  assert.deepEqual(paths(roads), [[1000, 6000, 4096, 6000], [8192, 6000, 16384, 6000, 20000, 6000]]);
  assert.deepEqual(places.map(({ name }) => name), ['Beside']);
  // Nothing is lost without near tiles, and nothing doubled if one comes twice.
  assert.equal(join([], [far]).places.length, 2);
  near(areas(join([tile(14, 1, 1), tile(14, 1, 1)], [far, far]).waterAreas), [32768 ** 2 - 4096 ** 2]);
});

test('finer tiles win among near ones', () => {
  const make = (z: number, x: number, y: number) => tile(z, x, y, ({ box }) => ({ waterAreas: [lake(box(0, 0, 8192, 8192))] }));
  const { waterAreas } = join([make(13, 0, 0), make(14, 1, 0)]);
  assert.equal(waterAreas.length, 1);
  near(areas(waterAreas), [8192 ** 2]);
});

test('near and far shapes meet at the place the near one gives', () => {
  const { roads, waterAreas } = join(
    [tile(14, 0, 0, ({ path, box }) => ({ roads: [road(path(1000, 700, 4100, 700))], waterAreas: [lake(box(2000, 2000, 9000, 3000))] }))],
    [tile(11, 0, 0, ({ path, box }) => ({ roads: [road(path(1000, 760, 9000, 760))], waterAreas: [lake(box(2000, 2040, 9000, 2960))] }))],
  );
  assert.deepEqual(paths(roads), [[1000, 700, 4096, 700, 8192, 760, 9000, 760]]);
  assert.equal(waterAreas.length, 1);
  const shore = units(waterAreas[0]!.outer), onEdge = new Set(shore.filter((_, i) => i % 2 === 1 && shore[i - 1] === 4096));
  assert.deepEqual(onEdge, new Set([2000, 3000]));
});

test('a far road that changes kind at the near tiles is not lost', () => {
  const { roads } = join(
    [tile(14, 0, 0, ({ path }) => ({ roads: [{ ...road(path(1000, 700, 4100, 700)), kind: 'service' }] }))],
    [tile(11, 0, 0, ({ path }) => ({ roads: [{ ...road(path(1000, 700, 9000, 700)), kind: 'primary' }] }))],
  );
  assert.deepEqual(roads.map(({ kind }) => kind), ['service', 'primary']);
});

test('a place on an edge or in a buffer is there once', () => {
  const spot = (x: number, y: number) => ({ x, y, kind: 'village' as const, name: 'Edge' });
  const { places } = join([tile(14, -1, 0, () => ({ places: [spot(1, 0.5), spot(1.01, 0.2)] })), tile(14, 0, 0, () => ({ places: [spot(0, 0.5), spot(0.01, 0.2)] }))]);
  assert.deepEqual(places.map(({ east }) => Math.round(east / unit)), [0, 41]);
});

test('tiles stay as they are and give the same again', () => {
  const freeze = <T>(value: T): T => {
    if (typeof value === 'object' && value !== null) Object.values(Object.freeze(value)).forEach(freeze);
    return value;
  };
  const draw = ({ path, box }: Draw) => ({
    roads: [road(path(-900, -700, 800, 900)), road(path(100, 170, 100, 900))],
    waterAreas: [lake(box(-1000, -800, 1000, 900), box(-300, -200, 100, 400))],
    buildings: [{ outer: box(-20, 200, 20, 240), holes: [] }],
  });
  const near = freeze(four(draw)), far = freeze([tile(11, 0, 0, draw)]), sketch = join([], far);
  assert.deepEqual(join(near, far), join(near, far));
  assert.deepEqual(join([], far), sketch);
});

test('too many tiles or shapes are refused', () => {
  assert.throws(() => joinShapes(Array.from({ length: 1025 }, (_, x) => tile(14, x, 0)), [], origin), /more than 1024 tiles/);
  const crowd = tile(14, 0, 0, ({ box }) => ({ buildings: Array(limits.shapes + 1).fill({ outer: box(10, 10, 20, 20), holes: [] }) }));
  assert.throws(() => joinShapes([crowd], [], origin), /more than 250000 shapes/);
});
