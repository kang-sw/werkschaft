import test from 'node:test';
import assert from 'node:assert/strict';
import { decodeShapes } from './shapes.ts';
import { decodeHeights } from './terrain.ts';
import type { PixelDecoder } from './terrain.ts';
import { services } from './tiles.ts';
import { readTile, tileLimits } from './vector.ts';
import type { Feature } from './vector.ts';

// A small writer of map tiles, so that each case can break one thing.
type Raw = { bytes: number[] };
type Value = string | number | boolean | Raw;
type Shape = { type?: number; tags?: Record<string, Value>; geometry?: number[]; extra?: number[] };
type Layer = { name: string; features?: Shape[]; extent?: number; version?: number; extra?: number[] };

function varint(value: number | bigint): number[] {
  const bytes: number[] = [];
  let left = BigInt(value);
  for (; left > 127n; left >>= 7n) bytes.push(Number(left & 127n) | 128);
  return [...bytes, Number(left)];
}
const number = (field: number, value: number | bigint) => [...varint(field * 8), ...varint(value)];
const block = (field: number, bytes: Iterable<number>) => { const all = [...bytes]; return [...varint(field * 8 + 2), ...varint(all.length), ...all]; };
const text = (value: string) => new TextEncoder().encode(value);
const zigzag = (value: number) => value < 0 ? -value * 2 - 1 : value * 2;

function valueBytes(value: Value): number[] {
  if (typeof value === 'string') return block(1, text(value));
  if (typeof value === 'boolean') return number(7, value ? 1 : 0);
  if (typeof value === 'number') return number(6, zigzag(value));
  return value.bytes;
}

function layerBytes({ name, features = [], extent = 4096, version = 2, extra = [] }: Layer): number[] {
  const keys: string[] = [], values: number[][] = [], bytes = block(1, text(name));
  for (const { type = 2, tags = {}, geometry = line(0, 0, 9, 9), extra: more = [] } of features) {
    const pairs = Object.entries(tags).flatMap(([key, value]) => {
      if (!keys.includes(key)) keys.push(key);
      return [...varint(keys.indexOf(key)), ...varint(values.push(valueBytes(value)) - 1)];
    });
    bytes.push(...block(2, [...block(2, pairs), ...number(3, type), ...block(4, geometry.flatMap(varint)), ...more]));
  }
  for (const key of keys) bytes.push(...block(3, text(key)));
  for (const value of values) bytes.push(...block(4, value));
  return [...bytes, ...number(5, extent), ...number(15, version), ...extra];
}
const tile = (...layers: Layer[]) => new Uint8Array(layers.flatMap(layer => block(3, layerBytes(layer))));

/** Commands of one line or ring from its corners, with the pen at the origin or at a given spot. */
function line(...corners: number[]): number[] { return drawn(corners, 0, 0); }
function drawn(corners: number[], x: number, y: number): number[] {
  const steps: number[] = [];
  for (let i = 0; i < corners.length; i += 2) {
    steps.push(zigzag(corners[i]! - x), zigzag(corners[i + 1]! - y));
    x = corners[i]!;
    y = corners[i + 1]!;
  }
  return [9, steps[0]!, steps[1]!, (corners.length / 2 - 1) * 8 + 2, ...steps.slice(2)];
}
function rings(...all: number[][]): number[] {
  let x = 0, y = 0;
  return all.flatMap(corners => {
    const commands = [...drawn(corners, x, y), 15];
    [x, y] = corners.slice(-2) as [number, number];
    return commands;
  });
}
const square = (x: number, y: number, size: number) => [x, y, x + size, y, x + size, y + size, x, y + size];
const reversed = (x: number, y: number, size: number) => [x, y, x, y + size, x + size, y + size, x + size, y];
const closed = (corners: number[], unit = 4096) => [...corners, corners[0]!, corners[1]!].map(v => v / unit);

const area = (tags: Record<string, Value>, ...all: number[][]): Shape => ({ type: 3, tags, geometry: rings(...(all.length ? all : [square(0, 0, 1024)])) });
const road = (tags: Record<string, Value>): Shape => ({ tags, geometry: line(0, 0, 1024, 2048) });
const spot = (tags: Record<string, Value>, x: number, y: number): Shape => ({ type: 1, tags, geometry: [9, zigzag(x), zigzag(y)] });

function features(bytes: Uint8Array, name = 'a', tags: string[] = ['k']): Feature[] {
  const all: Feature[] = [];
  readTile(bytes, new Map([[name, tags]]), (_, feature) => all.push(feature));
  return all;
}

test('lines, points and areas come as fractions of the tile', () => {
  const shapes = [
    { type: 1, geometry: [17, zigzag(5), zigzag(-5), zigzag(3), zigzag(0)] },
    { type: 2, geometry: [...line(0, 0, 10, 0, 10, 0, 10, 20), ...drawn([-10, 5, 20, 5], 10, 20)] },
    { type: 3, geometry: rings(square(0, 0, 10), reversed(2, 2, 3), reversed(6, 6, 2), square(10, 0, 10)) },
  ];
  assert.deepEqual(features(tile({ name: 'a', extent: 10, features: shapes })), [
    { type: 'point', tags: {}, points: [0.5, -0.5, 0.8, -0.5] },
    { type: 'line', tags: {}, lines: [[0, 0, 1, 0, 1, 2], [-1, 0.5, 2, 0.5]] },
    { type: 'area', tags: {}, areas: [
      { outer: closed(square(0, 0, 10), 10), holes: [closed(reversed(2, 2, 3), 10), closed(reversed(6, 6, 2), 10)] },
      { outer: closed(square(10, 0, 10), 10), holes: [] },
    ] },
  ]);
});

test('values of every type arrive, also from the whole 64-bit range', () => {
  const most = 2n ** 64n - 1n, raw = (...bytes: number[]): Raw => ({ bytes });
  const float = new Uint8Array(new Float32Array([1.5]).buffer), double = new Uint8Array(new Float64Array([-2.25]).buffer);
  const cases: [Value, string | number | boolean][] = [
    ['영월', '영월'], [true, true], [false, false], [-6, -6], [raw(21, ...float), 1.5], [raw(25, ...double), -2.25],
    [raw(...number(4, most)), -1], [raw(...number(5, most)), 2 ** 64], [raw(...number(6, most)), -(2 ** 63)], [raw(...number(6, most - 1n)), 2 ** 63],
    [raw(...number(4, 300)), 300],
  ];
  for (const [value, expected] of cases) {
    const [feature] = features(tile({ name: 'a', features: [{ tags: { k: value, other: 'x' }, extra: number(1, most) }] }));
    assert.deepEqual(feature!.tags, { k: expected });
  }
});

test('a tile may sit inside a larger buffer and carry unknown fields', () => {
  const plain = tile({ name: 'a', features: [{ tags: { k: 1 } }], extra: [...number(20, 2n ** 63n), ...block(21, [1, 2]), ...varint(8 * 22 + 5), 0, 0, 0, 0] });
  const inner = new Uint8Array([9, 9, 9, ...number(16, 5), ...plain, 9, 9]), before = inner.slice();
  assert.deepEqual(features(inner.subarray(3, -2)), features(plain));
  assert.deepEqual(inner, before);
});

test('bytes that are no tile or are cut short are refused', () => {
  const good = tile({ name: 'a', features: [{ tags: { k: 'v' } }] });
  assert.equal(features(good).length, 1);
  for (let length = 0; length < good.length; length++) assert.throws(() => features(good.subarray(0, length)), /^Error: map tile: /, `${length} bytes`);
  for (const other of ['<html></html>', '{"error":404}', '\x1f\x8b\x08\x00', 'RIFF....WEBPVP8L']) assert.throws(() => features(text(other)), /^Error: map tile: /, other);
  assert.throws(() => features(new Uint8Array(number(16, 5))), /no layers/);
  assert.throws(() => features(new Uint8Array(tileLimits.bytes + 1)), /too large/);
});

test('broken numbers, text and tables are refused', () => {
  const wrap = (bytes: number[]) => new Uint8Array(block(3, bytes));
  const cases: [string, Uint8Array, RegExp][] = [
    ['endless number', new Uint8Array([...varint(8 * 16), ...Array(11).fill(0x80), 0]), /64 bits/],
    ['number past 64 bits', new Uint8Array([...varint(8 * 16), ...Array(9).fill(0xff), 2]), /64 bits/],
    ['length past 32 bits', new Uint8Array([26, ...varint(2n ** 40n)]), /too large/],
    ['length past the end', new Uint8Array([26, ...varint(2 ** 32 - 1)]), /cut short/],
    ['field 0', new Uint8Array([0, 0]), /field number/],
    ['old version', tile({ name: 'a', version: 1 }), /version/],
    ['later version', tile({ name: 'unused', version: 3 }), /version/],
    ['no version', wrap(block(1, text('a'))), /version/],
    ['no name', wrap(number(15, 2)), /name/],
    ['name is no text', wrap([...block(1, [0xff]), ...number(15, 2)]), /UTF-8/],
    ['value is no text', tile({ name: 'a', features: [{ tags: { k: { bytes: block(1, [0xc3]) } } }] }), /UTF-8/],
    ['value is empty', tile({ name: 'a', features: [{ tags: { k: { bytes: [] } } }] }), /value is empty/],
    ['long text', tile({ name: 'a', features: [{ tags: { k: 'x'.repeat(tileLimits.text + 1) } }] }), /too long/],
    ['layer twice', tile({ name: 'a' }, { name: 'a' }), /twice/],
    ['extent 0', tile({ name: 'a', extent: 0 }), /extent/],
    ['large extent', tile({ name: 'a', extent: tileLimits.extent + 1 }), /extent/],
    ['half a tag', tile({ name: 'a', features: [{ tags: { k: 1 } }], extra: block(2, [...block(2, [0]), ...block(4, line(0, 0, 1, 1))]) }), /cut short/],
    ['tag not in the tables', tile({ name: 'a', extra: block(2, [...block(2, [0, 0]), ...block(4, line(0, 0, 1, 1))]) }), /tables/],
    ['geometry twice', tile({ name: 'a', features: [{ extra: block(4, line(0, 0, 1, 1)) }] }), /repeats/],
    ['wrong field type', tile({ name: 'a', extra: number(2, 1) }), /wrong type/],
  ];
  for (const [name, bytes, message] of cases) assert.throws(() => features(bytes), message, name);
});

test('geometry that breaks the drawing rules is refused', () => {
  const cases: [string, number, number[], RegExp][] = [
    ['none', 2, [], /no geometry/],
    ['line without a move', 2, [10, 2, 2], /order/],
    ['move without a line', 2, [9, 2, 2], /cut short/],
    ['two moves in a line', 2, [17, 2, 2, 2, 2, 10, 2, 2], /order/],
    ['unknown command', 2, [9, 2, 2, 11, 2, 2], /order/],
    ['no steps', 2, [9, 2, 2, 2], /order/],
    ['more steps than bytes', 2, [9, 2, 2, 0xfffffffa, 2, 2], /cut short/],
    ['half a step', 2, [9, 2, 2, 10, 300], /cut short/],
    ['line that closes', 2, [...line(0, 0, 5, 5), 15], /order/],
    ['ring left open', 3, line(0, 0, 5, 0, 5, 5), /cut short/],
    ['ring of two points', 3, [...line(0, 0, 5, 0), 15], /order/],
    ['ring closed twice', 3, [...line(0, 0, 5, 0, 5, 5), 23], /order/],
    ['hole first', 3, rings(reversed(0, 0, 5)), /hole/],
    ['hole after a flat ring', 3, rings(square(0, 0, 50), [0, 0, 5, 0, 9, 0], reversed(1, 1, 5)), /hole/],
    ['points and more', 1, [9, 2, 2, 9, 2, 2], /order/],
    ['point far off', 1, [9, zigzag(8193), 0], /out of range/],
    ['point far off before', 1, [9, 0, zigzag(-4097)], /out of range/],
    ['widest step', 1, [9, 0xffffffff, 0xffffffff], /out of range/],
  ];
  for (const [name, type, geometry, message] of cases) assert.throws(() => features(tile({ name: 'a', features: [{ type, geometry }] })), message, name);
});

test('empty lines and flat rings are left out, unknown geometry is ignored', () => {
  const found = features(tile({ name: 'a', features: [
    { type: 2, geometry: [...line(5, 5, 5, 5), ...drawn([5, 5, 6, 6], 5, 5)] },
    { type: 3, geometry: rings([0, 0, 5, 0, 9, 0], square(0, 0, 8), [0, 0, 5, 0, 9, 0], square(9, 9, 8)) },
    { type: 3, geometry: rings([0, 0, 8, 0, 8, 8, 0, 0]) },
    { type: 0 }, { type: 4 },
  ] }));
  assert.deepEqual(found.map(f => f.type === 'line' ? f.lines.length : f.type === 'area' ? f.areas.map(a => a.outer.length) : 'point'), [1, [10, 10], [8]]);
});

test('counts are limited over the whole tile', () => {
  const point = varint(0), many = (count: number) => [...varint(count * 8 + 1), ...Array(count * 2).fill(point[0])];
  const half = tileLimits.points / 2 + 1;
  // Built by hand, because the small writer is slow for large tiles.
  const feature = Buffer.concat([Buffer.from([24, 1]), prefixed(34, many(half))]);
  const layer = (name: string, ...parts: Buffer[]) => prefixed(26, Buffer.concat([Buffer.from(block(1, text(name))), ...parts, Buffer.from(number(15, 2))]));
  const read = (bytes: Uint8Array) => readTile(bytes, new Map([['a', []], ['b', []]]), () => {});
  read(layer('a', prefixed(18, feature)));
  assert.throws(() => read(Buffer.concat([layer('a', prefixed(18, feature)), layer('b', prefixed(18, feature))])), /too many points/);
  const small = prefixed(18, block(4, line(0, 0, 1, 1))), empty = Buffer.from([26, 0]), blank = Buffer.from([34, 0]);
  assert.throws(() => read(layer('a', ...Array(tileLimits.features + 1).fill(small))), /too many features/);
  assert.throws(() => read(layer('a', ...Array(tileLimits.keys + 1).fill(empty))), /too many keys/);
  assert.throws(() => read(layer('a', ...Array(tileLimits.values + 1).fill(blank))), /too many values/);
  assert.throws(() => read(Buffer.concat(Array.from({ length: tileLimits.layers + 1 }, (_, i) => layer(`l${i}`)))), /too many layers/);
  const parts = Array(tileLimits.parts / 2 + 1).fill([9, 0, 0, 10, 2, 0, 9, 0, 0, 10, 1, 0]).flat() as number[];
  assert.throws(() => read(layer('a', prefixed(18, Buffer.concat([Buffer.from([24, 2]), prefixed(34, parts)])))), /too many parts/);
});

function prefixed(key: number, body: ArrayLike<number>): Buffer {
  return Buffer.concat([Buffer.from([key, ...varint(body.length)]), Buffer.from(body)]);
}

const mixed = () => tile(
  { name: 'transportation', features: [
    road({ class: 'primary', ramp: 1, brunnel: 'bridge', layer: 2, surface: 'paved' }), road({ class: 'minor' }), road({ class: 'track', brunnel: 'ford' }), road({ class: 'busway', brunnel: 'tunnel', layer: -6 }),
    road({ class: 'path', subclass: 'steps', ramp: 1 }), road({ class: 'path', subclass: 'bridleway' }), road({ class: 'path', subclass: 'platform' }), road({ class: 'ferry' }), road({ class: 'trunk_construction' }),
    road({ class: 'rail', subclass: 'narrow_gauge', brunnel: 'bridge', layer: 1 }), road({ class: 'transit', subclass: 'subway', brunnel: 'tunnel' }), road({ class: 'rail', subclass: 'funicular' }), area({ class: 'pier' }),
  ] },
  { name: 'waterway', features: [road({ class: 'stream', intermittent: 1 }), road({ class: 'river' }), road({ class: 'drain', brunnel: 'tunnel' }), road({ class: 'dam' })] },
  { name: 'water', features: [area({ class: 'ocean' }), area({ class: 'lake', intermittent: 1, id: { bytes: number(5, 2n ** 64n - 1n) } }, square(0, 0, 1024), reversed(256, 256, 256), square(2048, 0, 1024)), area({ class: 'dock' }), area({ class: 'swimming_pool' }), area({ class: 'river', brunnel: 'tunnel' })] },
  { name: 'landcover', features: ['sand', 'rock', 'ice', 'wetland', 'wood', 'grass', 'farmland', 'moss'].map(name => area({ class: name, subclass: 'x' })).concat(area({ class: 'farmland', subclass: 'orchard' })) },
  { name: 'landuse', features: ['residential', 'suburb', 'retail', 'industrial', 'cemetery'].map(name => area({ class: name })) },
  { name: 'building', features: [
    area({ render_height: 5, render_min_height: 0 }), area({ render_height: 4, colour: '#A0b1C2' }, square(0, 0, 8), square(16, 0, 8)), area({ render_height: 73, colour: 'White' }), area({}),
    area({ render_height: 0, colour: 'rad' }), area({ render_height: 3000, colour: '#abc' }), area({ render_height: 80, hide_3d: true }),
  ] },
  { name: 'place', features: [spot({ class: 'village', name: ' 영월 ', rank: 3 }, 0, 4095), spot({ class: 'suburb' }, 100, 100), spot({ class: 'town', name: 'next' }, 4096, 0), spot({ class: 'town', name: 'last' }, -1, 0), spot({ class: 'country', name: 'all' }, 5, 5), spot({ class: 'islet', name: 'x'.repeat(256) }, 2048, 0)] },
  { name: 'poi', features: [spot({ class: 'shop' }, 5, 5)] },
);

test('map classes become neutral kinds without foreign fields', () => {
  const found = decodeShapes(mixed(), true), path = [0, 0, 0.25, 0.5], box = { outer: closed(square(0, 0, 1024)), holes: [] };
  const flat = { crossing: 'ground', level: 0 };
  assert.deepEqual(found.roads, [
    { path, crossing: 'bridge', level: 2, kind: 'primary', ramp: true }, { path, ...flat, kind: 'minor', ramp: false }, { path, ...flat, kind: 'track', ramp: false },
    { path, crossing: 'tunnel', level: -6, kind: 'service', ramp: false }, { path, ...flat, kind: 'steps', ramp: false }, { path, ...flat, kind: 'path', ramp: false },
  ]);
  assert.deepEqual(found.railways, [{ path, crossing: 'bridge', level: 1, kind: 'narrow' }, { path, crossing: 'tunnel', level: 0, kind: 'subway' }, { path, ...flat, kind: 'other' }]);
  assert.deepEqual(found.waterLines, [{ path, ...flat, kind: 'stream', intermittent: true }, { path, ...flat, kind: 'river', intermittent: false }, { path, crossing: 'tunnel', level: 0, kind: 'drain', intermittent: false }]);
  assert.deepEqual(found.waterAreas, [
    { ...box, kind: 'sea', intermittent: false }, { ...box, holes: [closed(reversed(256, 256, 256))], kind: 'lake', intermittent: true },
    { outer: closed(square(2048, 0, 1024)), holes: [], kind: 'lake', intermittent: true }, { ...box, kind: 'other', intermittent: false },
  ]);
  assert.deepEqual(found.land.map(land => land.kind), ['sand', 'rock', 'ice', 'wetland', 'wood', 'grass', 'farmland', 'other', 'orchard', 'residential', 'residential', 'commercial', 'industrial', 'other']);
  assert.deepEqual(found.land[2], { ...box, kind: 'ice' });
  assert.deepEqual(found.places, [{ x: 0, y: 4095 / 4096, kind: 'village', name: '영월' }, { x: 100 / 4096, y: 100 / 4096, kind: 'district' }, { x: 0.5, y: 0, kind: 'other' }]);
});

test('a building keeps mapped height and colour, the filler is unknown', () => {
  assert.deepEqual(decodeShapes(mixed(), true).buildings.map(({ height, colour }) => [height, colour]), [
    [undefined, undefined], [4, '#a0b1c2'], [4, '#a0b1c2'], [73, '#ffffff'], [undefined, undefined], [undefined, undefined], [undefined, '#aabbcc'],
  ]);
  assert.deepEqual(Object.keys(decodeShapes(mixed(), true).buildings[0]!), ['outer', 'holes']);
});

test('without detail only the buildings are missing', () => {
  assert.deepEqual(decodeShapes(mixed(), false), { ...decodeShapes(mixed(), true), buildings: [] });
});

test('a tile without anything of use is a valid empty map', () => {
  assert.deepEqual(decodeShapes(tile({ name: 'boundary' }), true), { roads: [], railways: [], waterLines: [], waterAreas: [], land: [], buildings: [], places: [] });
  assert.throws(() => decodeShapes(new Uint8Array(0), false), /empty/);
});

/** Only the header of a lossless image: the injected decoder supplies the pixels. */
function image(width = 512, height = 512, body = 6): Uint8Array {
  const bytes = new Uint8Array(20 + body), data = new DataView(bytes.buffer);
  [0x46464952, 12 + body, 0x50424557, 0x4c385056, body].forEach((word, i) => data.setUint32(i * 4, word, true));
  data.setUint8(20, 0x2f);
  data.setUint32(21, width - 1 | height - 1 << 14, true);
  return bytes;
}
const live = () => new AbortController().signal;
const painted = (...pixels: number[][]): PixelDecoder => async () => {
  const rgba = new Uint8Array(512 * 512 * 4);
  for (let i = 0; i < rgba.length; i++) rgba[i] = pixels[Math.min(i >> 2, pixels.length - 1)]![i & 3]!;
  return rgba;
};
const sea = [128, 0, 0, 255];

test('heights keep zero, depth and fractions, and gaps stay gaps', async () => {
  const { samples, ...rest } = await decodeHeights(image(), live(), painted([128, 0, 128, 255], [126, 82, 0, 255], [0, 0, 0, 255], [0, 0, 0, 0], sea));
  assert.deepEqual(rest, { width: 512, height: 512, noData: -32768 });
  assert.equal(samples.length, 512 * 512);
  assert.deepEqual([...samples.subarray(0, 5)], [0.5, -430, -32768, -32768, 0]);
  assert.ok(samples.subarray(4).every(height => height === 0));
});

test('only a whole lossless image of the right size is decoded', async () => {
  const change = (at: number, value: number) => { const bytes = image(); bytes[at] = value; return bytes; };
  const cases: [string, Uint8Array, RegExp][] = [
    ['empty', new Uint8Array(0), /cut short/], ['cut', image().subarray(0, 25), /cut short/], ['cut later', image(512, 512, 40).subarray(0, 50), /length/], ['longer', new Uint8Array([...image(), 0]), /length/],
    ['page', text('<html><body>404 Not Found</body>'), /WebP/], ['other RIFF', change(8, 0x41), /WebP/], ['lossy', change(15, 0x20), /lossless/], ['extended', change(15, 0x58), /lossless/],
    ['inner length', change(16, 9), /length/], ['signature', change(20, 0), /lossless/], ['version', change(24, 0x20), /lossless/],
    ['narrow', image(256, 512), /512/], ['tall', image(512, 16384), /512/], ['large', new Uint8Array(services.limits.tileBytes + 1), /too large/],
  ];
  for (const [name, bytes, message] of cases) {
    await assert.rejects(decodeHeights(bytes, live(), async () => assert.fail(`${name} was decoded`)), message, name);
  }
});

test('pixels that are no heights are refused', async () => {
  await assert.rejects(decodeHeights(image(), live(), async () => new Uint8Array(12)), /fill/);
  for (const pixel of [[255, 255, 255, 255], [0, 0, 1, 255], [80, 0, 0, 255], [128, 0, 0, 128]]) {
    await assert.rejects(decodeHeights(image(), live(), painted(sea, pixel, sea)), /sample 1 is out of range/, String(pixel));
  }
  await assert.rejects(decodeHeights(image(), live(), async () => { throw new Error('broken image'); }), /broken image/);
});

test('a cancelled read never decodes or returns', async () => {
  const reason = new Error('moved on'), early = AbortSignal.abort(reason);
  await assert.rejects(decodeHeights(image(), early, async () => assert.fail('decoded')), reason);
  const later = new AbortController();
  await assert.rejects(decodeHeights(image(), later.signal, async (bytes, signal) => {
    assert.equal(signal, later.signal);
    later.abort(reason);
    return painted(sea)(bytes, signal);
  }), reason);
});
