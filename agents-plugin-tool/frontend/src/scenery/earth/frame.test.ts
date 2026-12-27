import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { gzipSync } from 'node:zlib';
import { ByteStream, checkCatalog, checkEntry, checkTiles, readBatch, readSaved } from './frame.ts';
import { trialReach } from './plan.ts';
import { services } from './tiles.ts';
import type { Tile } from './tiles.ts';

type Json = Record<string, unknown>;
type Part = { record: Json; body: Uint8Array };

const sum = (bytes: Uint8Array | string) => createHash('sha256').update(bytes).digest('hex');
const text = (value: string) => new TextEncoder().encode(value);
const retrieved = '2026-12-27T09:20:00.000Z', date = '2026-12-20';
const { signal } = new AbortController();

const mapTile: Tile = { service: 'map', z: 12, x: 1, y: 0 }, emptyTile: Tile = { service: 'map', z: 12, x: 2, y: 0 };
const heightTile: Tile = { service: 'height', z: 11, x: 1, y: 0 }, missingTile: Tile = { service: 'height', z: 11, x: 2, y: 0 };
const tiles = [mapTile, heightTile, emptyTile, missingTile];

const part = (tile: Tile, body: Uint8Array, more: Json = {}): Part => ({ record: { tile, retrieved, ...more, length: body.length, sha256: sum(body) }, body });
const zipped = (tile: Tile, content: Uint8Array, more: Json = {}) => part(tile, new Uint8Array(gzipSync(content)), { encoding: 'gzip', ...more });
const parts = (): Part[] => [
  zipped(mapTile, text('roads and rivers'), { date }), part(heightTile, text('raw heights')),
  zipped(emptyTile, text(''), { date, empty: true }), part(missingTile, text(''), { missing: true }),
];

function frame(header: Json | string, bodies: readonly Uint8Array[] = []): Uint8Array {
  const json = text(typeof header === 'string' ? header : JSON.stringify(header)), prefix = new Uint8Array(4);
  new DataView(prefix.buffer).setUint32(0, json.length, true);
  return new Uint8Array(Buffer.concat([prefix, json, ...bodies]));
}
const batchFrame = (list: readonly Part[], more: Json = {}) => frame({ version: 1, records: list.map(({ record }) => record), ...more }, list.map(({ body }) => body));

/** A stream in pieces of one size, that notes whether it was dropped. */
function source(bytes: Uint8Array, size = 7): { stream: ReadableStream<Uint8Array>; dropped: () => boolean } {
  let at = 0, dropped = false;
  const stream = new ReadableStream<Uint8Array>({
    pull(controller) {
      if (at >= bytes.length) return controller.close();
      controller.enqueue(bytes.slice(at, at += size));
    },
    cancel() { dropped = true; },
  });
  return { stream, dropped: () => dropped };
}
const batch = (bytes: Uint8Array, asked: readonly Tile[] = tiles, size?: number) => readBatch(new ByteStream(source(bytes, size).stream, signal), asked, signal);

const eye = { lat: 37.18, lon: 128.46 }, view = { eye, altitude: 300, bearing: 90, pitch: -5, ...trialReach };
const id = sum('37180000,128460000').slice(0, 32);
const entry = (): Json => ({ id, point: eye, view, completed: retrieved, settlement: 'present' });
const savedFrame = (more: Json = {}, list = parts()) => batchFrame(list, { look: { generation: 3, point: eye }, entry: entry(), credits: ['shapes by some', 'heights by others'], ...more });
const saved = (bytes: Uint8Array, asked = id) => readSaved(new ByteStream(source(bytes, 100).stream, signal), asked);

test('a batch keeps content, an empty map and a missing tile apart', async () => {
  for (const size of [1, 7, 1 << 20]) {
    assert.deepEqual(await batch(batchFrame(parts()), tiles, size), [
      { bytes: text('roads and rivers'), retrieved, date }, { bytes: text('raw heights'), retrieved },
      { bytes: text(''), empty: true, retrieved, date }, { bytes: null, retrieved },
    ]);
  }
});

test('a batch has to answer exactly what was asked', async () => {
  const list = parts(), whole = batchFrame(list);
  await assert.rejects(batch(whole, [heightTile, mapTile, emptyTile, missingTile]), /other tiles/);
  await assert.rejects(batch(whole, tiles.slice(0, 3)), /other tiles/);
  await assert.rejects(batch(batchFrame([list[0]!, list[0]!]), [mapTile, heightTile]), /twice/);
  await assert.rejects(batch(new Uint8Array(Buffer.concat([whole, text('x')]))), /follows its end/);
  for (const length of [0, 3, 40, whole.length - 1]) await assert.rejects(batch(whole.subarray(0, length)), /cut short/);
});

test('a malformed header is refused', async () => {
  const records = [parts()[1]!.record];
  for (const [header, reason] of [
    ['{', /not readable/], ['null', /not an object/], ['[]', /not an object/], [{ records }, /version is missing/],
    [{ version: 2, records }, /version is not supported/], [{ version: 1, records: null }, /not a list/],
    [{ version: 1, Records: records }, /missing/], [{ version: 1, records, look: null }, /unknown field look/],
  ] as const) await assert.rejects(batch(frame(header as Json | string), [heightTile]), reason);
  await assert.rejects(batch(frame(' '.repeat(64 * 1024 + 1))), /header is too large/);
  await assert.rejects(batch(new Uint8Array([2, 0, 0, 0, 0xff, 0xff])), /./);
});

test('a contradictory record is refused', async () => {
  const reject = async (tile: Tile, change: Json, reason: RegExp) => {
    const { record, body } = parts()[tiles.indexOf(tile)]!;
    await assert.rejects(batch(batchFrame([{ record: { ...record, ...change }, body }]), [tile]), reason, JSON.stringify(change));
  };
  for (const change of [{ missing: true }, { missing: false }, { empty: true }, { empty: null }, { encoding: 'br' }, { length: 0 }, { length: 1.5 },
    { length: '11' }, { length: -1 }, { length: services.limits.tileBytes + 1 }]) await reject(heightTile, change, /contradictory/);
  await reject(missingTile, { empty: true }, /contradictory/);
  await reject(emptyTile, { length: 21 }, /contradictory/);
  await reject(emptyTile, { empty: undefined }, /not what its record says/);
  await reject(mapTile, { empty: true }, /contradictory/);
  for (const change of [{ retrieved: '2026-12-27T09:20:00Z' }, { retrieved: '2026-02-30T09:20:00.000Z' }, { retrieved: 1 }, { date: '2026-02-30' }, { date: null }, { date: '2026' }]) {
    await reject(heightTile, change, /no valid date/);
  }
  await reject(heightTile, { sha256: 'x' }, /no valid sum/);
  await reject(heightTile, { url: 'x' }, /unknown field url/);
  await reject(heightTile, { tile: { ...heightTile, x: 1.5 } }, /outside its service/);
});

test('damaged bytes are refused, by the sum or by the decompression', async t => {
  const [zip, raw] = parts() as [Part, Part, Part, Part], broken = raw.body.slice();
  broken[3]! ^= 1;
  await assert.rejects(batch(batchFrame([{ ...raw, body: broken }]), [heightTile]), /damaged/);
  // Plain HTTP from another machine offers no hashes.
  t.mock.getter(crypto, 'subtle', () => undefined);
  assert.equal((await batch(batchFrame([{ ...raw, body: broken }]), [heightTile]))[0]!.bytes!.length, broken.length);
  assert.equal((await saved(savedFrame())).entry.id, id);
  const inside = zip.body.slice();
  inside[12]! ^= 0xff;
  await assert.rejects(batch(batchFrame([{ ...zip, body: inside }]), [mapTile]), /cannot be expanded/);
});

test('gzip content has to have the length it claims, within the limit of its service', async () => {
  const content = text('some land'), zip = new Uint8Array(gzipSync(content)), claim = (size: number, body = zip) => {
    const changed = body.slice();
    new DataView(changed.buffer).setUint32(changed.length - 4, size, true);
    return changed;
  };
  const read = (body: Uint8Array, tile = mapTile) => batch(batchFrame([part(tile, body, { encoding: 'gzip' })]), [tile], 1 << 16);
  for (const body of [claim(3), claim(400), claim(0), claim(2 ** 32 - 1), zip.subarray(0, -1), new Uint8Array(Buffer.concat([zip, zip])),
    new Uint8Array(Buffer.concat([zip, text('more')])), content]) await assert.rejects(read(body), /cannot be expanded/);
  // Heights are images already and may not grow past the limit on the wire.
  const large = new Uint8Array(gzipSync(new Uint8Array(services.limits.tileBytes + 1)));
  assert.equal((await read(large))[0]!.bytes!.length, services.limits.tileBytes + 1);
  await assert.rejects(read(large, heightTile), /cannot be expanded/);
  await assert.rejects(read(new Uint8Array(gzipSync(new Uint8Array(services.limits.expandedBytes + 1)))), /cannot be expanded/);
  await assert.rejects(read(claim(5, new Uint8Array(gzipSync(new Uint8Array(1 << 26))))), /cannot be expanded/);
});

test('a saved place replays its tiles again and again without its stream', async () => {
  const place = await saved(savedFrame());
  assert.deepEqual(place.look, { generation: 3, point: eye });
  assert.deepEqual(place.entry, entry());
  assert.deepEqual(place.credits, { shapes: 'shapes by some', heights: 'heights by others' });
  const all = await batch(batchFrame(parts()));
  assert.deepEqual(await place.read(tiles, signal), all);
  assert.deepEqual(await place.read([missingTile, mapTile], signal), [all[3], all[0]]);
  await assert.rejects(place.read([{ ...mapTile, x: 9 }], signal), /lacks map\/12\/9\/0/);
  await assert.rejects(place.read(tiles, AbortSignal.abort(new Error('moved on'))), /moved on/);
});

test('a saved place has to be whole and the one asked for', async () => {
  const other = { ...view, bearing: 91 }, away = { ...eye, lat: 1 }, withView = savedFrame({ look: { generation: 3, point: eye, view } });
  assert.deepEqual((await saved(withView)).look.view, view);
  await assert.rejects(saved(savedFrame(), sum('other').slice(0, 32)), /another place/);
  for (const [change, reason] of [
    [{ look: undefined }, /look is missing/], [{ look: null }, /not an object/], [{ look: { generation: 3, point: eye, view: other } }, /another view/],
    [{ look: { generation: 3, point: away } }, /another point/], [{ look: { generation: 3, point: away }, entry: { ...entry(), point: away } }, /another view/],
    [{ entry: undefined }, /entry is missing/], [{ entry: { ...entry(), view: { ...view, eye: away } } }, /another eye/],
    [{ credits: undefined }, /credits is missing/], [{ credits: ['one'] }, /lacks its credits/], [{ credits: ['one', ' '] }, /lacks its credits/],
    [{ credits: ['one', 'x'.repeat(2001)] }, /lacks its credits/], [{ version: 2 }, /version/],
  ] as const) await assert.rejects(saved(savedFrame(change)), reason, JSON.stringify(change));
  await assert.rejects(saved(savedFrame({}, [])), /no tiles/);
  await assert.rejects(saved(savedFrame({}, [parts()[0]!, parts()[0]!])), /twice/);
  await assert.rejects(saved(savedFrame().subarray(0, -1)), /cut short/);
});

test('a saved place cannot announce more than a search may fetch', async () => {
  const length = services.limits.tileBytes, records = (count: number) => Array.from({ length: count }, (_, x) => ({ record: { ...part({ ...heightTile, x }, text('')).record, length }, body: text('') }));
  await assert.rejects(saved(savedFrame({}, records(24))), /too large/);
  await assert.rejects(saved(savedFrame({}, records(61))), /too many/);
});

test('entries are checked like places, and the catalog is bounded', async () => {
  const reject = (change: Json, reason: RegExp) => assert.rejects(checkEntry({ ...entry(), ...change }), reason);
  await reject({ id: 'x' }, /no valid ID/);
  await reject({ id: 'a'.repeat(32) }, /another eye/);
  await reject({ view: null }, /view/);
  await reject({ view: { ...view, far: -1 } }, /far/);
  await reject({ completed: 'today' }, /completion time/);
  await reject({ settlement: 'maybe' }, /settlement/);
  await reject({ path: '/' }, /unknown field path/);
  // Halves round away from 0, and the date line has one name.
  for (const [lat, lon, named] of [[-0.0000005, 180, '-1,-180000000'], [0.0000005, -180, '1,-180000000'], [-0, -0, '0,0']] as const) {
    const spot = { lat, lon };
    await checkEntry({ ...entry(), id: sum(named).slice(0, 32), point: spot, view: { ...view, eye: spot } });
  }
  const many = (count: number) => Array.from({ length: count }, (_, i) => {
    const spot = { lat: i, lon: 0 };
    return { ...entry(), id: sum(`${i * 1e6},0`).slice(0, 32), point: spot, view: { ...view, eye: spot } };
  });
  assert.equal((await checkCatalog({ entries: many(80) })).length, 80);
  assert.deepEqual(await checkCatalog({ entries: [] }), []);
  await assert.rejects(checkCatalog({ entries: null }), /list/);
  await assert.rejects(checkCatalog({ entries: [entry(), entry()] }), /twice/);
  await assert.rejects(checkCatalog({ entries: new Array(129).fill(entry()) }), /at most 128/);
});

test('tiles are checked before they are asked for', () => {
  assert.deepEqual(checkTiles(tiles, 'batch'), tiles);
  assert.deepEqual(checkTiles([], 'keep'), []);
  const row = (count: number) => Array.from({ length: count }, (_, x) => ({ ...mapTile, x }));
  assert.equal(checkTiles(row(11), 'keep').length, 11);
  for (const [list, use] of [[[], 'batch'], [row(5), 'batch'], [row(12), 'keep'], [[mapTile, { ...mapTile }], 'keep']] as const) assert.throws(() => checkTiles(list, use));
  for (const change of [{ x: -1 }, { x: 4096 }, { y: NaN }, { z: 15 }, { z: 1.5 }, { service: 'other' }, { url: 'x' }]) {
    assert.throws(() => checkTiles([{ ...mapTile, ...change } as Tile], 'batch'), JSON.stringify(change));
  }
});

test('an abort ends a stream that waits, and drops it', async () => {
  const stop = new AbortController(), reason = new Error('moved on');
  let dropped = false, asked!: () => void;
  const waits = new Promise<void>(resolve => { asked = resolve; });
  const stream = new ByteStream(new ReadableStream<Uint8Array>({ pull() { asked(); return new Promise(() => {}); }, cancel() { dropped = true; } }, { highWaterMark: 0 }), stop.signal);
  const taken = stream.take(4);
  await waits;
  stop.abort(reason);
  await assert.rejects(taken, error => error === reason);
  assert.ok(dropped);
});
