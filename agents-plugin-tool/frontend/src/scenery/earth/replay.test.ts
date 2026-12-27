import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { inflateSync } from 'node:zlib';
import { heightSampler } from './heights.ts';
import { joinShapes } from './join.ts';
import type { Line, Look, Outline, Path, Place, Point, Sketch, View } from './place.ts';
import { keyOf, trialReach } from './plan.ts';
import { readPlace } from './reader.ts';
import { decodeShapes } from './shapes.ts';
import { decodeHeights } from './terrain.ts';
import type { PixelDecoder } from './terrain.ts';
import { services } from './tiles.ts';
import type { MapTile, Tile, TileData, TileReader } from './tiles.ts';

// Two kinds of data go through the real decoders here: a small real cut-out of
// Yeongwol, held against the raw survey it was made from, and made-up worlds
// at random points of the Earth, held against the formulas that drew them.

const file = (name: string) => new Uint8Array(readFileSync(new URL(`fixtures/${name}`, import.meta.url)));
const json = <T>(name: string) => JSON.parse(new TextDecoder().decode(file(name))) as T;
const retrieved = '2026-12-27T09:20:00Z', noData = -32768, side = 512;

// ---- the real cut-out

type RawWay = { id: number; tags: Partial<Record<'highway' | 'railway' | 'bridge' | 'tunnel' | 'layer' | 'area', string>>; nodes: number[] };
type Raw = { nodes: [number, number][]; ways: RawWay[]; islands: { id: number; ring: [number, number][] }[] };
type Spot = [east: number, north: number];
type Way = { id: number; family: 'roads' | 'railways'; kind: string; grade: string; nodes: number[]; at: Spot[] };

// Four tiles of zoom 14 meet at the eye. They fill the south-east corner of one of zoom 11.
const middle = { x: 14039, y: 6367 }, corners = [[14038, 6366], [14039, 6366], [14038, 6367], [14039, 6367]] as const;
const eye: Point = { lat: Math.atan(Math.sinh(Math.PI * (1 - 2 * middle.y / 2 ** 14))) * 180 / Math.PI, lon: middle.x / 2 ** 14 * 360 - 180 };
const turn = 40_075_017 * Math.cos(eye.lat * Math.PI / 180), width = turn / 2 ** 14;
/** Raw degrees to metres around the eye, written out again so that it does not lean on the code under test. */
const plane = ([lat, lon]: readonly [number, number]): Spot => {
  const down = (1 - Math.asinh(Math.tan(lat * Math.PI / 180)) / Math.PI) / 2;
  return [((lon + 180) / 360 - middle.x / 2 ** 14) * turn, (middle.y / 2 ** 14 - down) * turn];
};
const inTown = ([east, north]: Spot) => Math.abs(east) < width && Math.abs(north) < width;

const nearTiles = (): MapTile[] => corners.map(([x, y]) => ({ z: 14, x, y, shapes: decodeShapes(file(`map-14-${x}-${y}.pbf`), true) }));
const farTile = (): MapTile => ({ z: 11, x: 1754, y: 795, shapes: decodeShapes(file('map-11-1754-795.pbf'), false) });

const kinds: Record<string, string> = {
  trunk: 'trunk', primary: 'primary', secondary: 'secondary', tertiary: 'tertiary', residential: 'minor', unclassified: 'minor', living_street: 'minor',
  service: 'service', track: 'track', path: 'path', footway: 'footway', pedestrian: 'pedestrian', cycleway: 'cycleway', steps: 'steps',
};
function rawWays(): { raw: Raw; ways: Way[] } {
  const raw = json<Raw>('raw-roads.json'), yes = (tag?: string) => tag !== undefined && tag !== 'no';
  const ways = raw.ways.flatMap(({ id, nodes, tags }): Way[] => {
    const kind = tags.highway ? kinds[tags.highway.replace(/_link$/, '')] : tags.railway === 'rail' ? 'rail' : undefined;
    if (!kind || tags.area === 'yes') return [];
    const grade = `${yes(tags.bridge) ? 'bridge' : yes(tags.tunnel) ? 'tunnel' : 'ground'} ${tags.layer ?? 0}`;
    return [{ id, family: tags.highway ? 'roads' : 'railways', kind, grade, nodes, at: nodes.map(node => plane(raw.nodes[node]!)) }];
  });
  return { raw, ways };
}

type Joined = { roads: (Line & { kind: string })[]; railways: (Line & { kind: string })[] };
const spots = (path: Path): Spot[] => Array.from({ length: path.length / 2 }, (_, i) => [path[i * 2]!, path[i * 2 + 1]!]);
const gradeOf = ({ crossing, level }: Line) => `${crossing} ${level}`;

/** Middles of steps of at most `step` metres along a line, with their lengths. */
function* along(line: readonly Spot[], step: number): Generator<[Spot, number]> {
  for (let i = 1; i < line.length; i++) {
    const [ae, an] = line[i - 1]!, [be, bn] = line[i]!, length = Math.hypot(be - ae, bn - an), count = Math.ceil(length / step);
    for (let k = 0; k < count; k++) yield [[ae + (be - ae) * (k + 0.5) / count, an + (bn - an) * (k + 0.5) / count], length / count];
  }
}
function gapTo([e, n]: Spot, [ae, an]: Spot, [be, bn]: Spot): number {
  const ue = be - ae, un = bn - an, square = ue * ue + un * un;
  const t = square > 0 ? Math.max(0, Math.min(1, ((e - ae) * ue + (n - an) * un) / square)) : 0;
  return Math.hypot(ae + ue * t - e, an + un * t - n);
}
const nearest = (at: Spot, lines: readonly (readonly Spot[])[]) => {
  let best = Infinity;
  for (const line of lines) for (let i = 1; i < line.length; i++) best = Math.min(best, gapTo(at, line[i - 1]!, line[i]!));
  return best;
};
function groups<T>(items: Iterable<T>, key: (item: T) => string): Map<string, T[]> {
  const found = new Map<string, T[]>();
  for (const item of items) found.set(key(item), [...found.get(key(item)) ?? [], item]);
  return found;
}
/** Rail or road of a joined network that passes a spot, with its nearest side. */
function passing(lines: readonly (Line & { kind: string })[], kind: string, grade: string, at: Spot, reach: number): { a: number; b: number } | undefined {
  let best = reach, found: { a: number; b: number } | undefined;
  for (const line of lines) {
    if (line.kind !== kind || gradeOf(line) !== grade) continue;
    const points = spots(line.path);
    for (let i = 1; i < points.length; i++) {
      const gap = gapTo(at, points[i - 1]!, points[i]!);
      if (gap < best) [best, found] = [gap, { a: line.nodes[i - 1]!, b: line.nodes[i]! }];
    }
  }
  return found;
}

test('every road and railway of the survey is there once and in its place', () => {
  const { ways } = rawWays(), joined: Joined = joinShapes(nearTiles(), [], eye);
  for (const family of ['roads', 'railways'] as const) {
    const survey = groups(ways.filter(way => way.family === family), way => way.kind), ours = groups(joined[family], line => line.kind);
    assert.deepEqual([...ours.keys()].sort(), [...survey.keys()].sort());
    for (const [kind, list] of survey) {
      const raw = list.map(way => way.at), lines = ours.get(kind)!.map(line => spots(line.path));
      let surveyed = 0, joinedLength = 0;
      for (const way of raw) for (const [at, length] of along(way, 5)) {
        if (!inTown(at)) continue;
        surveyed += length;
        assert.ok(nearest(at, lines) < 0.8, `${kind} is missing at ${at}`);
      }
      for (const line of lines) for (const [at, length] of along(line, 5)) {
        joinedLength += length;
        assert.ok(nearest(at, raw) < 0.8, `${kind} is made up at ${at}`);
      }
      // A stretch left out or laid twice shows in the length. The grid of a tile is 0.5 m wide.
      assert.ok(Math.abs(joinedLength / surveyed - 1) < 0.002, `${kind}: ${joinedLength} m of ${surveyed} m`);
    }
  }
});

/** Where raw ways cross a line of constant east (0) or north (1), away from the corners of the tiles. */
function* edgeCrossings(ways: readonly Way[], axis: 0 | 1, edge: number): Generator<{ way: Way; at: Spot }> {
  for (const way of ways) for (let i = 1; i < way.at.length; i++) {
    const a = way.at[i - 1]!, b = way.at[i]!;
    if (a[axis] > edge === b[axis] > edge) continue;
    const t = (edge - a[axis]) / (b[axis] - a[axis]), at: Spot = [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t];
    if (Math.abs(at[1 - axis]!) < width - 5) yield { way, at };
  }
}
/** Node on the edge from which lines of this kind and grade lead to both sides. */
function nodeAcross(joined: Joined, { family, kind, grade }: Way, at: Spot, axis: 0 | 1, edge: number, reach = 1): number | undefined {
  const sides = new Map<number, Set<number>>();
  for (const line of joined[family]) {
    if (line.kind !== kind || gradeOf(line) !== grade) continue;
    const points = spots(line.path);
    points.forEach((point, i) => {
      if (Math.abs(point[axis] - edge) > 0.02 || Math.hypot(point[0] - at[0], point[1] - at[1]) > reach) return;
      const node = line.nodes[i]!, found = sides.get(node) ?? new Set();
      for (const next of [points[i - 1], points[i + 1]]) if (next) found.add(Math.sign(next[axis] - edge));
      sides.set(node, found);
    });
  }
  return [...sides].find(([, found]) => found.has(1) && found.has(-1))?.[0];
}

test('raw ways over the real edges between tiles go on through one node', () => {
  const { ways } = rawWays(), joined: Joined = joinShapes(nearTiles(), [], eye);
  let count = 0;
  for (const axis of [0, 1] as const) for (const { way, at } of edgeCrossings(ways, axis, 0)) {
    count++;
    assert.ok(nodeAcross(joined, way, at, axis, 0) !== undefined, `${way.kind} ${way.id} is cut at ${at}`);
  }
  assert.ok(count > 40, `${count} crossings`);
});

test('a real way goes on from fine into coarse tiles and is not laid twice', () => {
  const { ways } = rawWays(), alone: Joined = joinShapes(nearTiles(), [], eye), joined: Joined = joinShapes(nearTiles(), [farTile()], eye);
  // The coarse tile holds main roads and railways only. It ends where the four fine ones do to the east and south.
  const main = ways.filter(({ kind }) => ['trunk', 'primary', 'secondary', 'tertiary', 'rail'].includes(kind));
  let count = 0;
  for (const [axis, edge] of [[0, -width], [1, width]] as const) for (const { way, at } of edgeCrossings(main, axis, edge)) {
    count++;
    assert.ok(nodeAcross(joined, way, at, axis, edge) !== undefined, `${way.kind} ${way.id} is cut at ${at}`);
  }
  assert.ok(count >= 10, `${count} crossings`);
  for (const family of ['roads', 'railways'] as const) {
    const inside = (lines: Joined['roads']) => lines.reduce((sum, { path }) => { for (const [at, length] of along(spots(path), 5)) if (inTown(at)) sum += length; return sum; }, 0);
    assert.ok(Math.abs(inside(joined[family]) - inside(alone[family])) < 10, `${family}: ${inside(joined[family])} m, ${inside(alone[family])} m without the coarse tile`);
    assert.ok(joined[family].some(({ path }) => path.some(v => Math.abs(v) > 3 * width)));
  }
});

test('real tracks and carriageways side by side are never drawn onto one another', () => {
  const joined: Joined = joinShapes(nearTiles(), [farTile()], eye);
  for (const family of ['roads', 'railways'] as const) {
    const seen = new Set<string>();
    for (const line of joined[family]) line.nodes.slice(1).forEach((b, i) => {
      const a = line.nodes[i]!, name = `${Math.min(a, b)} ${Math.max(a, b)} ${line.kind} ${gradeOf(line)}`;
      assert.ok(!seen.has(name), `${line.kind} twice from ${line.path.slice(i * 2, i * 2 + 4)}`);
      seen.add(name);
    });
    assert.ok(seen.size > 30);
  }
});

test('real ways that pass over each other share no node, and their bridges meet the ground', () => {
  const { ways } = rawWays(), joined: Joined = joinShapes(nearTiles(), [], eye);
  let roads = 0, railBridges = 0;
  for (const v of ways) for (const w of ways) {
    if (v.id >= w.id || v.grade === w.grade) continue;
    for (let i = 1; i < v.at.length; i++) for (let k = 1; k < w.at.length; k++) {
      if ([v.nodes[i - 1], v.nodes[i]].some(node => node === w.nodes[k - 1] || node === w.nodes[k])) continue;
      const [ae, an] = v.at[i - 1]!, [be, bn] = v.at[i]!, [ce, cn] = w.at[k - 1]!, [de, dn] = w.at[k]!;
      const ue = be - ae, un = bn - an, ve = de - ce, vn = dn - cn, cross = ue * vn - un * ve;
      const t = ((ce - ae) * vn - (cn - an) * ve) / cross, s = ((ce - ae) * un - (cn - an) * ue) / cross, at: Spot = [ae + ue * t, an + un * t];
      if (!(t > 0 && t < 1 && s > 0 && s < 1 && inTown(at))) continue;
      const over = passing(joined[v.family], v.kind, v.grade, at, 1.5), under = passing(joined[w.family], w.kind, w.grade, at, 1.5);
      assert.ok(over && under, `${v.id} or ${w.id} lost its level at ${at}`);
      if (v.family !== w.family) {
        if ([v, w].some(({ family, grade }) => family === 'railways' && grade === 'bridge 1')) railBridges++;
        continue;
      }
      roads++;
      assert.ok(![over.a, over.b].some(node => node === under.a || node === under.b), `${v.id} and ${w.id} meet at ${at}`);
    }
  }
  assert.ok(roads >= 8 && railBridges >= 5, `${roads} over roads, ${railBridges} railway bridges`);
  // The ends of each railway bridge lie on the track that leads up to it.
  const ground = new Set(joined.railways.filter(line => line.crossing === 'ground').flatMap(line => line.nodes));
  const inner = joined.railways.filter(({ crossing, path }) => crossing === 'bridge' && spots(path).every(([east, north]) => Math.max(Math.abs(east), Math.abs(north)) < width - 1));
  assert.ok(inner.length >= 3);
  for (const { nodes } of inner) for (const node of [nodes[0]!, nodes.at(-1)!]) assert.ok(ground.has(node), `bridge ends in the air at node ${node}`);
});

function holds(ring: Path, [east, north]: Spot): boolean {
  let inside = false;
  for (let i = 0; i + 3 < ring.length; i += 2) {
    const ae = ring[i]!, an = ring[i + 1]!, be = ring[i + 2]!, bn = ring[i + 3]!;
    if (an > north !== bn > north && east < ae + (be - ae) * (north - an) / (bn - an)) inside = !inside;
  }
  return inside;
}
const covers = (areas: readonly Outline[], at: Spot) => areas.filter(({ outer, holes }) => holds(outer, at) && !holes.some(hole => holds(hole, at))).length;

test('real river islands stay dry and the river around them is covered once', () => {
  const { raw } = rawWays(), { waterAreas } = joinShapes(nearTiles(), [farTile()], eye);
  let dry = 0, wet = 0;
  for (const { id, ring } of raw.islands) {
    const path = ring.map(plane).flat();
    for (let i = 0; i < ring.length - 1; i++) {
      const [ae, an] = plane(ring[i]!), [be, bn] = plane(ring[i + 1]!), length = Math.hypot(be - ae, bn - an);
      if (length < 1) continue;
      // Three metres to each side of the shore.
      for (const by of [-3, 3]) {
        const at: Spot = [(ae + be) / 2 - (bn - an) / length * by, (an + bn) / 2 + (be - ae) / length * by], shore = nearest(at, [spots(path)]);
        if (shore < 2.5 || !inTown(at)) continue;
        if (holds(path, at)) {
          dry++;
          assert.equal(covers(waterAreas, at), 0, `island ${id} is under water at ${at}`);
        } else if (covers(waterAreas, at) > 0) wet++;
        assert.ok(covers(waterAreas, at) <= 1, `water twice at ${at}`);
      }
    }
  }
  assert.ok(dry > 300 && wet > 300, `${dry} dry, ${wet} wet`);
});

type Window = { left: number; top: number; size: number; rgb: string };
/** Stands in for the browser: the part of the image that was decoded beforehand, and clear pixels around it. */
const windowPixels = (): PixelDecoder => async () => {
  const { left, top, size, rgb } = json<Window>('height-window.json'), bytes = inflateSync(Buffer.from(rgb, 'base64')), rgba = new Uint8Array(side * side * 4);
  assert.equal(bytes.length, size * size * 3);
  for (let i = 0; i < size * size; i++) rgba.set([bytes[i * 3]!, bytes[i * 3 + 1]!, bytes[i * 3 + 2]!, 255], ((top + Math.floor(i / size)) * side + left + i % size) * 4);
  return rgba;
};

test('the credits beside the real data are those that a place shows', () => {
  const heights = json<{ credit: string; files: string[] }>('height-credits.json');
  assert.equal(heights.credit, services.height.credit);
  for (const name of heights.files) assert.ok(file(name).length > 0);
});

test('real map and height bytes give a place whose river lies in the valley', async () => {
  const real = nearTiles().map(({ x, y }) => `map/14/${x}/${y}`).concat('map/11/1754/795', 'height/11/1754/795'), used = new Set<string>();
  const read: TileReader = async tiles => tiles.map(tile => {
    const key = keyOf(tile);
    if (real.includes(key)) {
      used.add(key);
      return { bytes: file(`${key.replaceAll('/', '-')}.${tile.service === 'map' ? 'pbf' : 'webp'}`), retrieved };
    }
    return tile.service === 'map' ? { bytes: new Uint8Array(0), empty: true, retrieved } : { bytes: picture(tile), retrieved };
  });
  const view: View = { eye, altitude: 480, bearing: 315, pitch: -10, halfAngle: 30, near: 1500, nearRound: 500, far: 9000, farRound: 6000 };
  const window = windowPixels(), level = painter(() => 1000);
  const place = await readPlace({ generation: 1, point: eye, view }, read, {
    signal: new AbortController().signal,
    adapters: { shapes: decodeShapes, heights: (bytes, signal) => decodeHeights(bytes, signal, keyIn(bytes) ? level : window), credits: { shapes: services.map.credit, heights: services.height.credit } },
  });
  assert.deepEqual([...used].sort(), real.sort());
  assert.ok(place.roads.length > 100 && place.railways.length > 5 && place.buildings.length > 10 && place.places.some(({ name }) => name));
  assert.deepEqual(place.credits.heights, { text: services.height.credit, retrieved });

  const height = heightSampler(place.grids), river: Spot[] = [], all: number[] = [];
  for (let east = -1800; east <= 1800; east += 25) for (let north = -1800; north <= 1800; north += 25) {
    const here = height(east, north)!;
    all.push(here);
    assert.ok(Math.abs(here - height(east + 25, north)!) < 30, `a jump at ${east}, ${north}`);
    if (covers(place.waterAreas, [east, north]) > 0) river.push([east, north]);
  }
  all.sort((a, b) => a - b);
  // The town lies near 200 m between hills of some 600 m.
  assert.ok(all[0]! > 150 && all[0]! < 200 && all.at(-1)! > 500 && all.at(-1)! < 800, `${all[0]} to ${all.at(-1)} m`);
  const mean = (east: number, north: number) => river.reduce((sum, at) => sum + height(at[0] + east, at[1] + north)!, 0) / river.length;
  // Two sources agree on the place: the mapped river is lowest where the heights have their valley.
  for (const [east, north] of [[120, 0], [-120, 0], [0, 120], [0, -120]] as const) assert.ok(mean(0, 0) + 1 < mean(east, north), `${mean(0, 0)} m, ${mean(east, north)} m beside it`);
  // Clear pixels are gaps. Beyond the window the coarser tile speaks, not sea level.
  assert.deepEqual([height(-3000, 0), height(0, 3000)], [1000, 1000]);
});

// ---- made-up worlds at random points of the Earth

type Tags = Record<string, string | number>;
/** A line, a spot or a box, drawn in metres around the eye. Boxes are given by two corners. */
type Drawing = { layer: string; type: 1 | 2 | 3; tags: Tags; at: number[]; least?: number };
const buffer = 64, grid = 4096;

function varint(value: number): number[] {
  const bytes: number[] = [];
  for (; value > 127; value = Math.floor(value / 128)) bytes.push(value % 128 + 128);
  return [...bytes, value];
}
const number = (field: number, value: number) => [...varint(field * 8), ...varint(value)];
const block = (field: number, bytes: readonly number[]) => [...varint(field * 8 + 2), ...varint(bytes.length), ...bytes];
const text = (value: string) => [...new TextEncoder().encode(value)];
const zigzag = (value: number) => value < 0 ? -value * 2 - 1 : value * 2;

/** One map tile of a drawing, cut to the tile and its buffer as the service does it. Empty if nothing lies in it. */
function mapTile({ z, x, y }: Tile, around: Point, drawings: readonly Drawing[]): Uint8Array {
  const eyeAt = place(around, z), layers = new Map<string, { features: number[]; keys: string[]; values: number[][] }>();
  const limit = (v: number) => Math.max(-buffer, Math.min(grid + buffer, v));
  for (const { layer, type, tags, at, least = 0 } of drawings) {
    if (z < least) continue;
    const corners = at.map((v, i) => Math.round((i % 2 ? eyeAt.y - v / eyeAt.width - y : eyeAt.x + v / eyeAt.width - x) * grid));
    const [ax, ay, bx = ax, by = ay] = corners as [number, number, number?, number?];
    const [west, east, north, south] = [Math.min(ax, bx), Math.max(ax, bx), Math.min(ay, by), Math.max(ay, by)];
    if (west > grid + buffer || east < -buffer || north > grid + buffer || south < -buffer) continue;
    // Lines run along the grid here, so that cutting them is the same as limiting them.
    const box = [limit(west), limit(north), limit(east), limit(south)] as const;
    const path = type === 1 ? [ax, ay] : type === 2 ? [limit(ax), limit(ay), limit(bx), limit(by)] : [box[0], box[1], box[2], box[1], box[2], box[3], box[0], box[3]];
    if (type === 2 && path[0] === path[2] && path[1] === path[3] || type === 3 && (box[0] === box[2] || box[1] === box[3])) continue;
    const steps = path.map((v, i) => zigzag(v - (path[i - 2] ?? 0))), geometry = [9, ...steps.slice(0, 2), ...(type === 1 ? [] : [(path.length / 2 - 1) * 8 + 2, ...steps.slice(2)]), ...(type === 3 ? [15] : [])];
    const found = layers.get(layer) ?? { features: [], keys: [], values: [] };
    layers.set(layer, found);
    const pairs = Object.entries(tags).flatMap(([key, value]) => {
      if (!found.keys.includes(key)) found.keys.push(key);
      return [found.keys.indexOf(key), found.values.push(typeof value === 'string' ? block(1, text(value)) : number(6, zigzag(value))) - 1];
    });
    found.features.push(...block(2, [...block(2, pairs.flatMap(varint)), ...number(3, type), ...block(4, geometry.flatMap(varint))]));
  }
  return new Uint8Array([...layers].flatMap(([name, { features, keys, values }]) => block(3, [
    ...block(1, text(name)), ...features, ...keys.flatMap(key => block(3, text(key))), ...values.flatMap(value => block(4, value)), ...number(5, grid), ...number(15, 2),
  ])));
}

/** The eye in tiles of a zoom and the width of one, written out again so that it does not lean on the code under test. */
function place({ lat, lon }: Point, z: number): { x: number; y: number; width: number } {
  const count = 2 ** z, angle = lat * Math.PI / 180;
  return { x: (lon + 180) / 360 * count, y: (1 - Math.asinh(Math.tan(angle)) / Math.PI) / 2 * count, width: 40_075_017 * Math.cos(angle) / count };
}

/** The header of a lossless image, which is checked, and the key of its tile, from which the painter makes the pixels. */
function picture(tile: Tile): Uint8Array {
  const key = text(keyOf(tile).padEnd(40)), bytes = new Uint8Array(26 + key.length), data = new DataView(bytes.buffer);
  [0x46464952, bytes.length - 8, 0x50424557, 0x4c385056, bytes.length - 20].forEach((word, i) => data.setUint32(i * 4, word, true));
  data.setUint8(20, 0x2f);
  data.setUint32(21, side - 1 | side - 1 << 14, true);
  bytes.set(key, 26);
  return bytes;
}
function keyIn(bytes: Uint8Array): Tile | undefined {
  const [service, z, x, y] = new TextDecoder().decode(bytes.subarray(26, 66)).trim().split('/');
  return service === 'height' ? { service, z: Number(z), x: Number(x), y: Number(y) } : undefined;
}
/** Pixels of heights that a formula gives for tile coordinates of zoom 0. */
const painter = (height: (x: number, y: number) => number): PixelDecoder => async bytes => {
  const { z, x, y } = keyIn(bytes)!, rgba = new Uint8Array(side * side * 4);
  for (let i = 0; i < side * side; i++) {
    const value = Math.round((height((x + (i % side + 0.5) / side) / 2 ** z, (y + (Math.floor(i / side) + 0.5) / side) / 2 ** z) - noData) * 256);
    rgba.set([value >> 16, value >> 8 & 255, value & 255, 255], i * 4);
  }
  return rgba;
};

/** Reads a made-up world around a point. Heights rise by 4 m per kilometre to the east. */
async function visit({ lat, lon, bearing, ground }: Spotted, drawings: readonly Drawing[], missing: (tile: Tile) => boolean = () => false): Promise<{ place: Place; sketch: Sketch; asked: Tile[] }> {
  const around = { lat, lon }, start = place(around, 0), asked: Tile[] = [], pixels = painter(x => ground + (x - start.x) * start.width * rise);
  const read: TileReader = async tiles => tiles.map((tile): TileData => {
    asked.push(tile);
    if (tile.service === 'height') return { bytes: missing(tile) ? null : picture(tile), retrieved };
    const bytes = mapTile(tile, around, drawings);
    return bytes.length > 0 ? { bytes, retrieved } : { bytes, empty: true, retrieved };
  });
  const look: Look = { generation: 1, point: around, view: { eye: around, altitude: ground + 120, bearing, pitch: -5, ...trialReach, halfAngle: 41, near: 3980, nearRound: 1290, far: 29_600 } };
  let sketch: Sketch | undefined;
  const found = await readPlace(look, read, {
    signal: new AbortController().signal,
    adapters: { shapes: decodeShapes, heights: (bytes, signal) => decodeHeights(bytes, signal, pixels), credits: { shapes: 'Made-up survey', heights: 'Made-up levels' } },
    onSketch: value => { sketch = value; },
  });
  return { place: found, sketch: sketch!, asked };
}
const rise = 0.004;

type Spotted = { id: string; lat: number; lon: number; bearing: number; ground: number };
/** Twelve random points on land, with the heading of their picture and the height of the ground. */
const points: Spotted[] = ([
  ['w01', -6.09441, 138.50509, 90, 2], ['w02', 36.83641, 65.06645, 45, 330], ['w03', -0.15539, 119.84103, 225, 254], ['w04', -22.29765, -53.26176, 270, 321],
  ['w05', 53.35991, 69.49947, 225, 271], ['w06', 34.3536, 62.21094, 135, 931], ['w07', 44.11169, -116.78835, 0, 897], ['w08', 28.97762, 46.95344, 225, 271],
  ['w09', 33.36305, 64.68335, 225, 2769], ['w10', 78.27743, -47.19233, 180, 2422], ['w11', 24.63878, 114.72713, 90, 651], ['w12', 59.61872, 86.53626, 45, 136],
] as const).map(([id, lat, lon, bearing, ground]) => ({ id, lat, lon, bearing, ground }));
const line = (tags: Tags, ...at: number[]): Drawing => ({ layer: 'transportation', type: 2, tags, at });

/** A main road to the east under a road bridge and a railway bridge. Coarse tiles leave out the small road. */
const crossing: Drawing[] = [
  line({ class: 'primary' }, -60_000, 300, 60_000, 300),
  ...[[-900, 260, 'ground'], [260, 340, 'bridge'], [340, 900, 'ground']].map(([from, to, how]) => ({ ...line({ class: 'track', ...(how === 'bridge' ? { brunnel: 'bridge', layer: 1 } : {}) }, 250, from as number, 250, to as number), least: 12 })),
  ...[[-60_000, 260, 'ground'], [260, 340, 'bridge'], [340, 60_000, 'ground']].map(([from, to, how]) => line({ class: 'rail', subclass: 'rail', ...(how === 'bridge' ? { brunnel: 'bridge', layer: 1 } : {}) }, -250, from as number, -250, to as number)),
];

for (const spot of points) {
  test(`${spot.id}: heights, a road through all zooms and bridges come out as drawn`, async () => {
    const { place: found, sketch, asked } = await visit(spot, crossing);
    assert.ok(1 + asked.length <= services.limits.lookRequests);
    const zooms = [...new Set(asked.filter(tile => tile.service === 'map').map(tile => tile.z))];
    assert.equal(zooms.length, 2);
    // The grid of the coarse tiles is the widest that a line can be off.
    const step = place(spot, Math.min(...zooms)).width / grid;
    for (const { grids } of [sketch, found]) {
      const height = heightSampler(grids);
      for (let angle = 0; angle < 360; angle += 15) for (const distance of [0, 700, 3000, 5990]) {
        const east = Math.sin(angle * Math.PI / 180) * distance, got = height(east, Math.cos(angle * Math.PI / 180) * distance);
        assert.ok(got !== undefined && Math.abs(got - spot.ground - east * rise) < 0.01, `${got} at ${east}`);
      }
    }
    const height = heightSampler(found.grids), ahead = (distance: number): Spot => [Math.sin(spot.bearing * Math.PI / 180) * distance, Math.cos(spot.bearing * Math.PI / 180) * distance];
    for (const distance of [12_000, 29_000, 44_000]) assert.ok(Math.abs(height(...ahead(distance))! - spot.ground - ahead(distance)[0] * rise) < 0.01);

    const main = found.roads.filter(({ kind }) => kind === 'primary');
    assert.equal(main.length, 1);
    const ends = spots(main[0]!.path), length = ends.slice(1).reduce((sum, [east, north], i) => sum + Math.hypot(east - ends[i]![0], north - ends[i]![1]), 0);
    assert.ok(ends[0]![0] < -5900 && ends.at(-1)![0] > 5900 && ends.every(([, north]) => Math.abs(north - 300) <= step));
    assert.ok(length < ends.at(-1)![0] - ends[0]![0] + 5, `${length} m of road`);

    // The small road passes over the main one: three parts in one piece, without a common node.
    const track = found.roads.filter(({ kind }) => kind === 'track'), deck = track.filter(({ crossing }) => crossing === 'bridge');
    assert.equal(deck.length, 1);
    assert.equal(deck[0]!.level, 1);
    assert.ok(track.every(({ nodes }) => !nodes.some(node => main[0]!.nodes.includes(node))));
    for (const node of [deck[0]!.nodes[0]!, deck[0]!.nodes.at(-1)!]) assert.ok(track.some(({ crossing, nodes }) => crossing === 'ground' && nodes.includes(node)));

    const rail = found.railways, bridge = rail.filter(({ crossing }) => crossing === 'bridge');
    assert.deepEqual([bridge.length, bridge[0]!.level, bridge[0]!.kind], [1, 1, 'rail']);
    for (const node of [bridge[0]!.nodes[0]!, bridge[0]!.nodes.at(-1)!]) assert.ok(rail.some(({ crossing, nodes }) => crossing === 'ground' && nodes.includes(node)));
    const north = rail.flatMap(({ path }) => spots(path).map(([, value]) => value));
    assert.ok(Math.min(...north) < -5900 && Math.max(...north) > 5900);
  });
}

test('w10: ice without a map of anything else covers the ground once, at its height', async () => {
  const spot = points[9]!, km = 1000, ice: Drawing = { layer: 'landcover', type: 3, tags: { class: 'ice', subclass: 'glacier' }, at: [-90 * km, -90 * km, 4 * km, 90 * km] };
  const { place: found, sketch, asked } = await visit(spot, [ice]);
  // Bare rock begins 4 km to the east. Tiles beyond hold nothing at all and are real answers.
  assert.ok(asked.some(tile => tile.service === 'map' && mapTile(tile, spot, [ice]).length === 0));
  assert.deepEqual([found.roads, found.railways, found.waterLines, found.waterAreas, found.buildings, found.places, sketch.roads], [[], [], [], [], [], [], []]);
  assert.deepEqual([...new Set(found.land.map(({ kind }) => kind))], ['ice']);
  const height = heightSampler(found.grids);
  for (let east = -5000; east <= 5000; east += 310) for (let north = -28_000; north <= 3000; north += 310) {
    const inView = Math.hypot(east, north) < 5900 || Math.abs(east) < -north * Math.tan(40 * Math.PI / 180);
    if (!inView || Math.abs(east - 4 * km) < 30) continue;
    assert.equal(covers(found.land, [east, north]), east < 4 * km ? 1 : 0, `at ${east}, ${north}`);
    assert.ok(Math.abs(height(east, north)! - 2422 - east * rise) < 0.01);
  }
});

test('w05: what nobody mapped stays unknown, on both sides of an edge', async () => {
  const spot = points[4]!, { width: wide, x } = place(spot, 14), seam = (Math.ceil(x) - x) * wide;
  const house = (north: number, tags: Tags): Drawing => ({ layer: 'building', type: 3, tags, at: [seam - 8, north, seam + 8, north + 10], least: 13 });
  const { place: found } = await visit(spot, [
    house(0, { render_height: 5 }), house(30, {}), house(60, { render_height: 12 }), house(90, { render_height: 0 }),
    { layer: 'place', type: 1, tags: { class: 'hamlet' }, at: [seam + 3, 200] }, { layer: 'place', type: 1, tags: { class: 'town', name: 'Станционный' }, at: [seam - 3, 220] },
    { layer: 'water', type: 3, tags: { class: 'lake', intermittent: 1 }, at: [seam - 9000, -700, seam + 9000, -400] }, { layer: 'water', type: 3, tags: { class: 'lake' }, at: [seam - 200, -1000, seam + 200, -800] },
    { layer: 'waterway', type: 2, tags: { class: 'stream', intermittent: 1 }, at: [-20_000, -1100, 20_000, -1100] },
  ]);
  const north = ({ outer }: Outline) => Math.min(...spots(outer).map(([, value]) => value));
  const houses = [...found.buildings].sort((a, b) => north(a) - north(b));
  assert.deepEqual(houses.map(({ height }) => height), [undefined, undefined, 12, undefined]);
  assert.ok(houses.every(building => !('colour' in building)));
  assert.deepEqual(found.places.map(({ kind, name }) => [kind, name]).sort(), [['hamlet', undefined], ['town', 'Станционный']]);
  assert.ok(found.places.every(({ kind, ...rest }) => 'name' in rest === (kind === 'town')));
  // The dry lake reaches from the near tiles into the far ones and stays one that dries up.
  assert.deepEqual(found.waterAreas.map(({ intermittent }) => intermittent).sort(), [false, true]);
  for (let east = -5800; east <= 5800; east += 97) assert.equal(covers(found.waterAreas, [east, -550]), 1, `at ${east}`);
  assert.deepEqual(found.waterLines.map(({ kind, intermittent }) => [kind, intermittent]), [['stream', true]]);
});

test('w01: a coast at sea level keeps depths and zero, also where a tile is missing', async () => {
  const spot = points[0]!, own = place(spot, 11);
  // The tile under the eye has no heights. The ground falls below the sea to the west of it.
  const { place: found, asked } = await visit(spot, crossing, ({ z, x, y }) => z === 11 && x === Math.floor(own.x) && y === Math.floor(own.y));
  assert.ok(asked.some(({ service, z }) => service === 'height' && z === 10));
  const height = heightSampler(found.grids), pixel = place(spot, 10).width / side;
  let below = 0;
  for (let east = -5900; east <= 5900; east += 50) for (const north of [-900, 0, 900]) {
    const got = height(east, north), exact = 2 + east * rise;
    assert.ok(got !== undefined && Math.abs(got - exact) <= pixel * rise, `${got} for ${exact}`);
    if (got < 0) below++;
  }
  assert.ok(below > 200);
  assert.ok(Math.abs(height(-2 / rise, 0)!) < 0.2);
});
