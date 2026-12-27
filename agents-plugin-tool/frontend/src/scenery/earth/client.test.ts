import test from 'node:test';
import assert from 'node:assert/strict';
import { createFakeWorkerHost } from '../../lib/offscreen-worker-testing.ts';
import { waitUntil } from '../../../../internal/wstestutil/js/testwait.mjs';
import { connectPlaceSearch, placeReleaseMs, startPlaceSearch } from './client.ts';
import type { PlaceEntry } from './frame.ts';
import type { Look, Place, Sketch, View } from './place.ts';
import { keyOf, trialReach } from './plan.ts';
import type { PlaceCommand, PlaceMessage, PlaceReply } from './search.ts';
import type { Adapters } from './tiles.ts';
import { PlaceRequestError } from './transport.ts';
import type { PlaceTransport } from './transport.ts';
import { servePlaceSearch } from './worker.ts';

const town = { lat: 37.2, lon: 128.5 }, retrieved = '2026-12-27T04:00:00.000Z', id = '0123456789abcdef'.repeat(2);
const lookAt = (generation: number): Look => ({ generation, point: town });
const sketch = (generation: number) => ({ type: 'sketch', sketch: { generation } as Sketch }) as const;
const complete = (generation: number) => ({ type: 'complete', place: { generation } as Place, entry: {} as PlaceEntry }) as const;

/** A page whose worker the test plays itself. Its timers run only when told to. */
function page(options = {}) {
  const host = createFakeWorkerHost(options), timers = new Map<number, { run: () => void; wait: number }>(), got: PlaceMessage[] = [];
  let count = 0;
  const win = Object.assign(host, {
    setTimeout(run: () => void, wait: number) { timers.set(++count, { run, wait }); return count; },
    clearTimeout(timer: number) { timers.delete(timer); },
  }) as unknown as Window;
  return { host, win, timers, got, connect: () => connectPlaceSearch(win, 'the worker', message => { got.push(message); }) };
}

test('loading the module starts nothing, and without a worker the start fails', async () => {
  const { startPlaceSearch: entry } = await import('../../gallery-scenery.ts');
  assert.equal(entry, startPlaceSearch);
  for (const options of [{ noWorker: true }, { workerThrows: true }]) assert.throws(() => page(options).connect(), /could not start/);
  const { host, connect, got } = page();
  connect();
  assert.deepEqual([host.workers.length, host.lastWorker().posted, host.blobs[0]!.parts, got], [1, [], ['the worker'], []]);
});

test('commands go to the worker as they are, with growing generations', () => {
  const { host, connect } = page(), search = connect();
  search.look(lookAt(1));
  search.settle(1);
  search.catalog();
  search.saved(id, 5);
  for (const generation of [5, 4, 0, -1, 6.5, NaN, 2 ** 53]) {
    assert.throws(() => search.look(lookAt(generation)), RangeError);
    assert.throws(() => search.saved(id, generation), RangeError);
  }
  assert.deepEqual(host.lastWorker().posted.map(({ message }) => message),
    [{ type: 'look', look: lookAt(1) }, { type: 'settle', generation: 1 }, { type: 'catalog' }, { type: 'saved', id, generation: 5 }]);
});

test('messages of an earlier look are dropped', () => {
  const { host, connect, got } = page(), search = connect(), worker = host.lastWorker();
  search.look(lookAt(1));
  worker.emit(sketch(1));
  search.look(lookAt(2));
  const listed = { type: 'catalog', entries: [] }, unlisted = { type: 'error', message: 'no list' }, broken = { type: 'error', message: 'broken', generation: 2 };
  for (const reply of [sketch(1), complete(1), { type: 'error', message: 'late', generation: 1 }, listed, unlisted, sketch(2), broken]) worker.emit(reply);
  assert.deepEqual(got, [sketch(1), listed, unlisted, sketch(2), broken]);
});

test('closing waits for the release, drops everything else and stops the worker once', async () => {
  for (const type of ['abort', 'close'] as const) {
    const { host, connect, got, timers } = page(), search = connect(), worker = host.lastWorker();
    search.look(lookAt(1));
    const ended = search[type]();
    assert.equal(search.close(), ended);
    search.look(lookAt(2));
    search.settle(1);
    search.catalog();
    worker.emit(sketch(1));
    assert.deepEqual(worker.posted.slice(1).map(({ message }) => message), [{ type }]);
    assert.equal(worker.terminated, false);
    worker.emit({ type: 'ended' });
    await ended;
    assert.deepEqual([worker.terminateCalls, host.revoked.length, timers.size, got], [1, 1, 0, []]);
  }
});

test('a worker that never answers is stopped after the grace period', async () => {
  const { host, connect, timers } = page(), ended = connect().close(), [timer] = timers.values();
  assert.equal(timer!.wait, placeReleaseMs);
  timer!.run();
  await ended;
  assert.equal(host.lastWorker().terminated, true);
});

test('a failed worker is reported and stopped, also for later looks and while closing', async () => {
  const { host, connect, got } = page(), search = connect(), worker = host.lastWorker();
  search.look(lookAt(1));
  worker.emit(sketch(1));
  worker.fail('out of memory');
  worker.fail('again');
  worker.emit(complete(1));
  search.look(lookAt(2));
  assert.equal(got.length, 2);
  await Promise.resolve();
  assert.deepEqual(got.slice(1).map(message => message.type === 'error' && message.generation), [1, 2]);
  assert.deepEqual([worker.terminateCalls, worker.posted.length], [1, 1]);
  await search.close();

  const other = page(), ended = other.connect().abort();
  other.host.lastWorker().fail('too late');
  await ended;
  assert.deepEqual([other.got, other.host.lastWorker().terminated], [[], true]);
});

test('page and worker together: moves, a saved place offline, and the release', async () => {
  const side = 64, asked: string[] = [], known = new Map<string, Uint8Array>();
  const adapters: Adapters = {
    shapes: () => ({ roads: [], railways: [], waterLines: [], waterAreas: [], land: [], buildings: [], places: [{ kind: 'hamlet', x: 0.5, y: 0.5 }] }),
    heights: async () => ({ samples: new Float32Array(side * side).fill(140), width: side, height: side, noData: -32768 }),
    credits: { shapes: 'Made-up survey', heights: 'Made-up levels' },
  };
  let entry: PlaceEntry | undefined, look: Look | undefined, online = true;
  const post = async <T>(name: string, result: () => T): Promise<T> => {
    asked.push(name);
    if (!online) throw new PlaceRequestError(0, 'offline');
    return result();
  };
  const transport: PlaceTransport = {
    open: () => post('open', () => id),
    look: (_, next) => post('look', () => { look = next; }),
    batch: (_, _generation, tiles) => post('batch', () => tiles.map(tile => {
      const bytes = new TextEncoder().encode(keyOf(tile));
      known.set(keyOf(tile), bytes);
      return { bytes, retrieved };
    })),
    sketchDone: () => post('sketchDone', () => {}),
    settle: () => post('settle', () => {}),
    confirm: (_, _generation, view, settlement) => post('confirm', () => entry = { id, point: look!.point, view, completed: retrieved, settlement }),
    abort: () => post('abort', () => {}),
    close: () => post('close', () => {}),
    catalog: async () => entry ? [entry] : [],
    saved: async () => ({ look: look!, entry: entry!, credits: adapters.credits, read: async tiles => tiles.map(tile => ({ bytes: known.get(keyOf(tile))!, retrieved })) }),
  };
  const { host, win, got } = page(), search = connectPlaceSearch(win, '', message => { got.push(message); }), worker = host.lastWorker();
  // Messages cross as copies, and moved buffers leave the sender.
  let receive!: (event: { data: PlaceCommand }) => void;
  servePlaceSearch({
    location: { origin: 'http://127.0.0.1' },
    postMessage: (reply: PlaceReply, buffers) => { const data = structuredClone(reply, { transfer: buffers }); queueMicrotask(() => worker.emit(data)); },
    addEventListener: (_, listener) => { receive = listener; },
  }, transport, adapters);
  worker.postMessage = message => { const data = structuredClone(message) as PlaceCommand; queueMicrotask(() => receive({ data })); };
  const last = async (type: PlaceMessage['type'], generation: number) => {
    const find = () => got.find(message => message.type === type && (message.type === 'complete' ? message.place : message.type === 'sketch' ? message.sketch : undefined)?.generation === generation);
    await waitUntil(`${type} ${generation}`, () => find() !== undefined);
    return find()!;
  };

  const turned: View = { eye: town, altitude: 200, bearing: 90, pitch: -5, ...trialReach };
  search.look(lookAt(1));
  search.look({ ...lookAt(2), view: turned });
  search.settle(2);
  const first = await last('complete', 2) as Extract<PlaceMessage, { type: 'complete' }>;
  assert.deepEqual([first.place.view, first.entry.settlement], [turned, 'present']);
  assert.ok(got.every(message => message.type !== 'sketch' || message.sketch.generation === 2));

  online = false;
  const before = asked.length;
  search.look({ ...lookAt(3), view: turned });
  search.settle(3);
  const again = await last('complete', 3) as typeof first;
  assert.deepEqual({ ...again.place, generation: 2 }, first.place);
  assert.equal(asked.length, before);
  // Somewhere new it says why, and what was received stays as it is.
  search.look({ generation: 4, point: { lat: 35.1, lon: 129.1 } });
  await waitUntil('the error', () => got.at(-1)!.type === 'error');
  assert.deepEqual(got.at(-1), { type: 'error', message: 'offline', generation: 4, status: 0 });
  assert.equal(again.place.grids[0]!.samples.length, side * side);
  online = true;
  await search.close();
  assert.equal(worker.terminated, true);
  assert.ok(['abort', 'close'].includes(asked.at(-1)!));
});
