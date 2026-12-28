import test from 'node:test';
import type { TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync, inflateSync } from 'node:zlib';
import { dwebpPixels, exportPlace } from '../../../earth-place.ts';
import { decodePlace } from './codec.ts';
import type { Look, Place } from './place.ts';
import { keyOf, trialReach } from './plan.ts';
import { readPlace } from './reader.ts';
import { decodeShapes } from './shapes.ts';
import { decodeHeights } from './terrain.ts';
import type { PixelDecoder } from './terrain.ts';
import { services } from './tiles.ts';
import type { Tile } from './tiles.ts';

// Small archives in a temporary folder: a few real map tiles, empty ones around
// them and level ground. Nothing here needs the network or a larger archive.

const program = fileURLToPath(new URL('../../../earth-place.ts', import.meta.url));
const fixture = (name: string) => readFileSync(new URL(`fixtures/${name}`, import.meta.url));
const retrieved = '2026-12-27T09:20:00.000Z', date = '2026-12-20', side = 512, ground = 300;
const hasDwebp = spawnSync('dwebp', ['-version']).status === 0;

// Four real tiles of zoom 14 meet at this eye.
const eye = { lat: Math.atan(Math.sinh(Math.PI * (1 - 2 * 6367 / 2 ** 14))) * 180 / Math.PI, lon: 14039 / 2 ** 14 * 360 - 180 };
const real = ['map/14/14038/6366', 'map/14/14039/6366', 'map/14/14038/6367', 'map/14/14039/6367', 'map/11/1754/795'];
const pointOnly: Look = { generation: 1, point: eye };
const withView: Look = { generation: 4, point: eye, view: { eye, altitude: 480, bearing: 315, pitch: -10, ...trialReach } };

/** A lossless image of one colour. Every code has a single symbol, so the pixels themselves take no bits. */
function levelImage(metres: number): Uint8Array {
  const bits: number[] = [], put = (value: number, count: number) => { for (let i = 0; i < count; i++) bits.push(value >>> i & 1); };
  put(side - 1, 14);
  put(side - 1, 14);
  put(0, 4 + 3); // no alpha hint, version 0, then no transform, no colour cache and one set of codes
  const value = metres + 32768;
  for (const symbol of [value & 255, value >> 8, 0, 255, 0]) { // green, red, blue, alpha, distance
    put(0b101, 3); // a simple code with one symbol of eight bits
    put(symbol, 8);
  }
  const data = Buffer.alloc(1 + Math.ceil(bits.length / 8));
  data[0] = 0x2f;
  bits.forEach((bit, i) => { data[1 + (i >> 3)]! |= bit << (i & 7); });
  const body = data.length + data.length % 2, image = Buffer.alloc(20 + body);
  image.write('RIFF', 0);
  image.writeUInt32LE(12 + body, 4);
  image.write('WEBPVP8L', 8);
  image.writeUInt32LE(data.length, 16);
  data.copy(image, 20);
  return image;
}
const levelPixels: PixelDecoder = async () => {
  const value = ground + 32768, rgba = new Uint8Array(side * side * 4);
  for (let at = 0; at < rgba.length; at += 4) rgba.set([value >> 8, value & 255, 0, 255], at);
  return rgba;
};

type Archive = { home: string; tiles: string; look: string; out: string; asked: Tile[]; place: Place; path: (tile: Tile) => string };

/** Reads a look from memory and lays the tiles it asked for down as files. Empty map tiles are gzip files of nothing. */
async function archive(t: TestContext, look: Look): Promise<Archive> {
  const home = mkdtempSync(join(tmpdir(), 'earth-place-')), tiles = join(home, 'tiles'), asked: Tile[] = [], image = levelImage(ground);
  t.after(() => rmSync(home, { recursive: true, force: true }));
  const mapOf = (tile: Tile) => real.includes(keyOf(tile)) ? fixture(`${keyOf(tile).replaceAll('/', '-')}.pbf`) : undefined;
  const place = await readPlace(look, async batch => batch.map(tile => {
    asked.push(tile);
    if (tile.service === 'height') return { bytes: image, retrieved };
    const bytes = mapOf(tile);
    return bytes ? { bytes, retrieved, date } : { bytes: new Uint8Array(0), empty: true, retrieved, date };
  }), {
    signal: new AbortController().signal,
    adapters: { shapes: decodeShapes, heights: (bytes, signal) => decodeHeights(bytes, signal, levelPixels), credits: { shapes: services.map.credit, heights: services.height.credit } },
  });
  const path = (tile: Tile) => join(tiles, `${keyOf(tile)}.${tile.service === 'map' ? 'pbf' : 'webp'}`);
  for (const tile of asked) {
    mkdirSync(dirname(path(tile)), { recursive: true });
    writeFileSync(path(tile), tile.service === 'height' ? image : mapOf(tile) ?? gzipSync(''));
  }
  writeFileSync(join(tiles, 'planet.json'), '{}');
  writeFileSync(join(home, 'look.json'), JSON.stringify(look));
  return { home, tiles, look: join(home, 'look.json'), out: join(home, 'new.place'), asked, place, path };
}
const options = ({ tiles, look, out }: Archive) => ({ tiles, look, out, retrieved, date });
const isEmpty = (tile: Tile) => tile.service === 'map' && !real.includes(keyOf(tile));
const run = (args: string[], env = process.env) => spawnSync(process.execPath, [program, ...args], { encoding: 'utf8', env });
const argsOf = (from: Archive) => ['--tiles', from.tiles, '--look', from.look, '--out', from.out, '--retrieved', retrieved, '--date', date];

test('a file holds the place that the shared reader makes of the same tiles', async t => {
  for (const look of [pointOnly, withView]) {
    const from = await archive(t, look), { asked, place, out, tiles } = from;
    const stats = await exportPlace(options(from), levelPixels), file = readFileSync(out);
    assert.deepEqual(decodePlace(file), place);
    assert.ok(place.buildings.length > 10 && place.roads.length > 100);
    assert.equal(stats.requests, asked.length + 1);
    assert.ok(stats.sketchRequests > 1 && stats.sketchRequests <= services.limits.sketchRequests && stats.sketchRequests < stats.requests);
    assert.equal(stats.bytes, 2 + asked.reduce((sum, tile) => sum + readFileSync(from.path(tile)).length, 0));
    assert.equal(stats.fileBytes, file.length);
    assert.ok(stats.localReadSeconds >= 0 && stats.localReadSeconds <= stats.readSeconds && stats.sketchSeconds <= stats.readSeconds);
    assert.deepEqual(stats.credits, { shapes: { text: services.map.credit, retrieved, date }, heights: { text: services.height.credit, retrieved } });
    assert.ok(!readdirSync(tiles).includes('sizes.json'));
  }
});

test('map tiles can lie there compressed or expanded', async t => {
  const from = await archive(t, withView);
  for (const tile of from.asked.filter(tile => real.includes(keyOf(tile)))) writeFileSync(from.path(tile), gzipSync(readFileSync(from.path(tile))));
  await exportPlace(options(from), levelPixels);
  assert.deepEqual(decodePlace(readFileSync(from.out)), from.place);
});

test('a file without content is an empty tile only if its size on the wire or the list says so', async t => {
  const from = await archive(t, withView), [first, second] = from.asked.filter(isEmpty) as [Tile, Tile], sizes = join(from.tiles, 'sizes.json'), empty = join(from.home, 'empty.txt');
  for (const tile of [first, second]) writeFileSync(from.path(tile), '');
  const refused = (tile: Tile) => assert.rejects(exportPlace({ ...options(from), empty }, levelPixels), new RegExp(`${keyOf(tile)}\\.pbf is empty, and nothing says`));
  writeFileSync(empty, '');
  await refused(first);
  writeFileSync(sizes, JSON.stringify({ [`${keyOf(first)}.pbf`]: 20 }));
  await refused(second);
  // A size of nothing is what a broken download leaves behind.
  writeFileSync(sizes, JSON.stringify({ [`${keyOf(first)}.pbf`]: 20, [`${keyOf(second)}.pbf`]: 0 }));
  await refused(second);
  assert.ok(!existsSync(from.out));
  writeFileSync(empty, `\n${keyOf(second)}\r\n`);
  await exportPlace({ ...options(from), empty }, levelPixels);
  assert.deepEqual(decodePlace(readFileSync(from.out)), from.place);
});

test('a missing height gets a coarser one, a missing map tile fails', async t => {
  const from = await archive(t, withView), height = from.asked.find(tile => tile.service === 'height' && tile.z === 11)!, map = from.asked.find(isEmpty)!;
  rmSync(from.path(height));
  const above = join(from.tiles, `height/10/${height.x >> 1}/${height.y >> 1}.webp`);
  mkdirSync(dirname(above), { recursive: true });
  writeFileSync(above, levelImage(ground));
  const stats = await exportPlace(options(from), levelPixels);
  assert.equal(stats.requests, from.asked.length + 2);
  // The coarser tile is a grid of its own besides the part of it that fills the gap.
  assert.equal(decodePlace(readFileSync(from.out)).grids.length, from.place.grids.length + 1);
  rmSync(from.out);
  rmSync(from.path(map));
  await assert.rejects(exportPlace(options(from), levelPixels), new RegExp(`map ${map.z}/${map.x}/${map.y}: the tile is missing`));
  assert.ok(!existsSync(from.out));
});

test('damaged, oversized and contradictory files are refused and leave no place', async t => {
  const from = await archive(t, withView), known = from.asked.find(tile => real.includes(keyOf(tile)))!, height = from.asked.find(tile => tile.service === 'height')!;
  const { tileBytes, expandedBytes, bodyBytes, metadataBytes } = services.limits, good = readFileSync(from.path(known)), zip = gzipSync(good);
  const cases: [string, Uint8Array | string, RegExp][] = [
    [from.path(known), zip.subarray(0, -9), /cannot be expanded/],
    [from.path(known), Buffer.concat([zip, zip]), /length does not match/],
    [from.path(known), gzipSync(new Uint8Array(expandedBytes + 1)), /cannot be expanded/],
    [from.path(known), new Uint8Array(expandedBytes + 1), /larger than/],
    [from.path(known), good.subarray(0, -5), /map tile: /],
    [from.path(height), '', /cut short/],
    [from.path(height), new Uint8Array(tileBytes + 1), /larger than/],
    [from.look, ' '.repeat(bodyBytes) + readFileSync(from.look, 'utf8'), /larger than/],
    [from.look, '{', /not JSON/],
    [from.look, JSON.stringify({ ...withView, url: '' }), /unknown field url/],
    [join(from.tiles, 'planet.json'), new Uint8Array(metadataBytes + 1), /larger than/],
    [join(from.tiles, 'sizes.json'), '[]', /not a list of sizes/],
    [join(from.tiles, 'sizes.json'), JSON.stringify({ [`${keyOf(known)}.pbf`]: 20 }), /holds data/],
  ];
  for (const [path, bytes, message] of cases) {
    const before = existsSync(path) ? readFileSync(path) : undefined;
    writeFileSync(path, bytes);
    await assert.rejects(exportPlace(options(from), levelPixels), message, `${path}: ${message}`);
    assert.ok(!existsSync(from.out));
    if (before) writeFileSync(path, before); else rmSync(path);
  }
  const list = join(from.home, 'empty.txt');
  writeFileSync(list, '../map/1/2/3');
  await assert.rejects(exportPlace({ ...options(from), empty: list }, levelPixels), /not map\/z\/x\/y/);
  await assert.rejects(exportPlace({ ...options(from), retrieved: '2026-12-27' }, levelPixels), /not a UTC time/);
  await assert.rejects(exportPlace({ ...options(from), date: '2026-02-30' }, levelPixels), /not a day/);
  await exportPlace(options(from), levelPixels);
});

test('a file that is there already stays as it is', async t => {
  const from = await archive(t, withView);
  writeFileSync(from.out, 'mine');
  await assert.rejects(exportPlace(options(from), levelPixels), /is there already/);
  assert.equal(readFileSync(from.out, 'utf8'), 'mine');
});

test('the command says what is wrong and exits with an error', async t => {
  const from = await archive(t, withView);
  for (const args of [[], argsOf(from).slice(2), [...argsOf(from), '--url', 'x'], [...argsOf(from), 'x']]) {
    const { status, stdout, stderr } = run(args);
    assert.equal(status, 2, stderr);
    assert.equal(stdout, '');
    assert.match(stderr, /^earth-place: [^]*--retrieved/);
  }
  // Without a decoder on the PATH.
  const { status, stdout, stderr } = run(argsOf(from), { SystemRoot: process.env.SystemRoot, PATH: from.home });
  assert.equal(status, 1, stderr);
  assert.equal(stdout, '');
  assert.match(stderr, /^earth-place: .*dwebp is needed/);
  assert.ok(!existsSync(from.out));
});

test('the command writes the place and prints its numbers', { skip: hasDwebp ? false : 'dwebp is not installed' }, async t => {
  const from = await archive(t, pointOnly), { status, stdout, stderr } = run(argsOf(from));
  assert.equal(status, 0, stderr);
  assert.equal(stderr, '');
  const stats = JSON.parse(stdout) as Awaited<ReturnType<typeof exportPlace>>;
  assert.equal(stats.requests, from.asked.length + 1);
  assert.equal(stats.fileBytes, readFileSync(from.out).length);
  assert.deepEqual(decodePlace(readFileSync(from.out)), from.place);
});

test('dwebp gives the pixels of a real tile unchanged and fails on a broken one', { skip: hasDwebp ? false : 'dwebp is not installed' }, async () => {
  const { signal } = new AbortController(), image = fixture('height-11-1754-795.webp'), pixels = await dwebpPixels(image, signal);
  const { left, top, size, rgb } = JSON.parse(fixture('height-window.json').toString()) as { left: number; top: number; size: number; rgb: string };
  const expected = inflateSync(Buffer.from(rgb, 'base64')), found = Buffer.alloc(expected.length);
  for (let i = 0; i < size * size; i++) found.set(pixels.subarray(((top + Math.floor(i / size)) * side + left + i % size) * 4).subarray(0, 3), i * 3);
  assert.ok(found.equals(expected));
  await assert.rejects(dwebpPixels(image.subarray(0, 5000), signal), /^Error: dwebp failed/);
});

test('an abort ends a decode that has started', async () => {
  const stop = new AbortController(), reason = new Error('enough');
  const decoding = dwebpPixels(fixture('height-11-1754-795.webp'), stop.signal);
  stop.abort(reason);
  await assert.rejects(decoding, error => error === reason);
});
