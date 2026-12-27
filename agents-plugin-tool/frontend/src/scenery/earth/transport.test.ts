import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { trialReach } from './plan.ts';
import type { Tile } from './tiles.ts';
import { createPlaceTransport, PlaceRequestError } from './transport.ts';
import type { PlaceTransport } from './transport.ts';

const origin = 'http://127.0.0.1:8080', url = `${origin}/api/scenery/place`, search = '0123456789abcdef'.repeat(2);
const sum = (text: string) => createHash('sha256').update(text).digest('hex');
const eye = { lat: 37.18, lon: 128.46 }, view = { eye, altitude: 300, bearing: 90, pitch: -5, ...trialReach };
const id = sum('37180000,128460000').slice(0, 32), completed = '2026-12-27T09:20:00.000Z';
const entry = { id, point: eye, view, completed, settlement: 'present' };
const tile: Tile = { service: 'height', z: 11, x: 1, y: 0 };
const records = [{ tile, retrieved: completed, length: 5, sha256: sum('hills') }];
const { signal } = new AbortController();

const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
function frame(header: object): Response {
  const text = Buffer.from(JSON.stringify(header)), prefix = Buffer.alloc(4);
  prefix.writeUInt32LE(text.length);
  return new Response(Buffer.concat([prefix, text, Buffer.from('hills')]), { headers: { 'Content-Type': 'application/octet-stream' } });
}

type Call = { address: string; init: RequestInit };
function fake(reply: () => Response | Promise<Response>): { transport: PlaceTransport; calls: Call[] } {
  const calls: Call[] = [];
  return { calls, transport: createPlaceTransport(origin, async (address, init) => {
    calls.push({ address: address as string, init: init! });
    return reply();
  }) };
}
const refused = (status: number, message: RegExp) => (error: unknown) => {
  assert.ok(error instanceof PlaceRequestError, String(error));
  assert.equal(error.status, status);
  assert.match(error.message, message);
  return true;
};

test('each operation sends one request of its exact shape', async () => {
  const run = async (reply: Response, act: (transport: PlaceTransport) => Promise<unknown>, command?: object, path = '') => {
    const { transport, calls } = fake(() => reply);
    assert.equal(calls.length, 0);
    const result = await act(transport);
    assert.equal(calls.length, 1);
    const { address, init: { method, body, headers, ...rest } } = calls[0]!;
    assert.equal(address, url + path);
    assert.equal(method, command ? 'POST' : 'GET');
    assert.deepEqual(body === undefined ? undefined : JSON.parse(body as string), command);
    assert.deepEqual(headers, command && { 'Content-Type': 'application/json' });
    assert.deepEqual(rest, { mode: 'same-origin', credentials: 'same-origin', redirect: 'error', cache: 'no-store', signal });
    return result;
  };
  assert.equal(await run(json({ search }), t => t.open(signal), { op: 'open' }), search);
  const look = { generation: 7, point: eye };
  await run(json({}), t => t.look(search, look, [], signal), { op: 'look', search, look, keep: [] });
  await run(json({}), t => t.look(search, { ...look, view }, [tile], signal), { op: 'look', search, look: { ...look, view }, keep: [tile] });
  assert.deepEqual(await run(frame({ version: 1, records }), t => t.batch(search, 7, [tile], signal), { op: 'batch', search, generation: 7, tiles: [tile] }),
    [{ bytes: new TextEncoder().encode('hills'), retrieved: completed }]);
  await run(json({}), t => t.sketchDone(search, 7, signal), { op: 'batch', search, generation: 7, sketchDone: true });
  await run(json({}), t => t.settle(search, 7, signal), { op: 'settle', search, generation: 7 });
  assert.deepEqual(await run(json({ entry }), t => t.confirm(search, 7, view, 'present', signal), { op: 'confirm', search, generation: 7, view, settlement: 'present', version: 1 }), entry);
  await run(json({}), t => t.abort(search, signal), { op: 'abort', search });
  await run(json({}), t => t.close(search, signal), { op: 'close', search });
  assert.deepEqual(await run(json({ entries: [entry] }), t => t.catalog(signal)), [entry]);
  const saved = await run(frame({ version: 1, records, look, entry, credits: ['shapes', 'heights'] }), t => t.saved(id, signal), undefined, `/${id}`) as Awaited<ReturnType<PlaceTransport['saved']>>;
  assert.deepEqual([saved.look, saved.entry], [look, entry]);
  assert.equal((await saved.read([tile], signal))[0]!.bytes!.length, 5);
});

test('invalid arguments send nothing', async () => {
  const { transport, calls } = fake(() => json({}));
  for (const act of [
    () => transport.look('x', { generation: 1, point: eye }, [], signal), () => transport.look(search, { generation: 0, point: eye }, [], signal),
    () => transport.look(search, { generation: 1, point: { lat: 91, lon: 0 } }, [], signal), () => transport.look(search, { generation: 1, point: eye }, [tile, tile], signal),
    () => transport.batch(search, 1, [], signal), () => transport.batch(search, 1.5, [tile], signal), () => transport.settle(search, 2 ** 53, signal),
    () => transport.confirm(search, 1, { ...view, far: NaN }, 'present', signal), () => transport.saved('../secret', signal), () => transport.close('', signal),
  ]) await assert.rejects(act(), Error);
  assert.equal(calls.length, 0);
  for (const bad of ['', 'null', '/', 'http://127.0.0.1:8080/', 'blob:http://127.0.0.1', 'file://']) assert.throws(() => createPlaceTransport(bad), JSON.stringify(bad));
});

test('a refusal keeps its status and only a short text of the daemon', async () => {
  for (const status of [400, 404, 409, 410, 429, 504]) await assert.rejects(fake(() => json({ error: 'a safe text' }, status)).transport.open(signal), refused(status, /^a safe text$/));
  // An older daemon answers with a page of its own.
  await assert.rejects(fake(() => new Response('<html>', { status: 404 })).transport.open(signal), refused(404, /^the place search is not available$/));
  for (const body of [null, '', JSON.stringify({ error: 'x'.repeat(201) }), JSON.stringify({ error: 'a\nb' }), JSON.stringify({ error: 1 }), JSON.stringify({ error: 'a', more: 1 }), ' '.repeat(5000)]) {
    await assert.rejects(fake(() => new Response(body, { status: 410 })).transport.settle(search, 1, signal), refused(410, /refused with status 410$/));
  }
});

test('a reply of another shape is refused', async () => {
  const reject = (reply: () => Response, act: (transport: PlaceTransport) => Promise<unknown>, message = /failed/) => assert.rejects(act(fake(reply).transport), refused(0, message));
  for (const value of [{}, null, { search: 'x' }, { search, more: 1 }, { Search: search }]) await reject(() => json(value), t => t.open(signal));
  await reject(() => json({ entry }), t => t.settle(search, 1, signal), /unknown field entry/);
  await reject(() => json({ entry }), t => t.confirm(search, 1, { ...view, bearing: 91 }, 'present', signal), /another place/);
  await reject(() => json({ entry }), t => t.confirm(search, 1, view, 'unknown', signal), /another place/);
  await reject(() => new Response('<html>', { headers: { 'Content-Type': 'text/html' } }), t => t.catalog(signal), /another kind/);
  await reject(() => json({ version: 1 }), t => t.batch(search, 1, [tile], signal), /another kind/);
  await reject(() => frame({ version: 1, records }), t => t.batch(search, 1, [{ ...tile, x: 2 }], signal), /other tiles/);
  await assert.rejects(fake(() => { throw new TypeError('no route'); }).transport.open(signal), refused(0, /no route/));
});

test('an endless reply is cut off', async () => {
  let sent = 0, dropped = false;
  const endless = () => new Response(new ReadableStream({ pull(c) { sent++; c.enqueue(new Uint8Array(1024).fill(32)); }, cancel() { dropped = true; } }), { headers: { 'Content-Type': 'application/json' } });
  await assert.rejects(fake(endless).transport.open(signal), refused(0, /too large/));
  assert.ok(dropped && sent < 10, `${sent} pieces`);
});

test('an abort rejects with its own reason and drops the reply', async () => {
  const reason = new Error('moved on'), before = fake(() => json({ search }));
  await assert.rejects(before.transport.open(AbortSignal.abort(reason)), error => error === reason);
  assert.equal(before.calls.length, 0);

  const stop = new AbortController();
  let dropped = false, asked!: () => void;
  const waits = new Promise<void>(resolve => { asked = resolve; });
  const { transport } = fake(() => new Response(new ReadableStream({ pull() { asked(); return new Promise(() => {}); }, cancel() { dropped = true; } }, { highWaterMark: 0 }),
    { headers: { 'Content-Type': 'application/octet-stream' } }));
  const batch = transport.batch(search, 1, [tile], stop.signal);
  await waits;
  stop.abort(reason);
  await assert.rejects(batch, error => error === reason);
  assert.ok(dropped);

  const late = new AbortController(), failing = fake(() => { late.abort(reason); throw new TypeError('network'); });
  await assert.rejects(failing.transport.open(late.signal), error => error === reason);
});
