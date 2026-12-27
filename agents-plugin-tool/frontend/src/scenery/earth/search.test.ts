import test from 'node:test';
import assert from 'node:assert/strict';
import type { PlaceEntry, SavedPlace } from './frame.ts';
import type { Land, Look, Path, Place, View } from './place.ts';
import { keyOf, sketchTiles, trialReach } from './plan.ts';
import { createPlaceSearch } from './search.ts';
import type { PlaceCommand, PlaceReply } from './search.ts';
import { settlementOf } from './settlement.ts';
import type { Adapters, Tile, TileData, TileReader } from './tiles.ts';
import { PlaceRequestError } from './transport.ts';
import type { PlaceTransport } from './transport.ts';

const retrieved = '2026-12-27T04:00:00.000Z', side = 64, id = '0123456789abcdef'.repeat(2);
const town = { lat: 37.2, lon: 128.5 }, coast = { lat: 35.1, lon: 129.1 };
const viewAt = (eye = town, more: Partial<View> = {}): View => ({ eye, altitude: 200, bearing: 45, pitch: -5, ...trialReach, ...more });
const entryOf = (view: View, more: Partial<PlaceEntry> = {}): PlaceEntry => ({ id, point: view.eye, view, completed: retrieved, settlement: 'unknown', ...more });

// A made-up service without any map feature, whose ground is level.
const adapters: Adapters = {
  shapes: () => ({ roads: [], railways: [], waterLines: [], waterAreas: [], land: [], buildings: [], places: [] }),
  heights: async () => ({ samples: new Float32Array(side * side).fill(140), width: side, height: side, noData: -32768 }),
  credits: { shapes: 'Live survey', heights: 'Live levels' },
};
const answer = (tiles: readonly Tile[]): TileData[] => tiles.map(tile => ({ bytes: new TextEncoder().encode(keyOf(tile)), retrieved }));
const savedAt = (entry: PlaceEntry, look: Look, read: TileReader = async tiles => answer(tiles)): SavedPlace =>
  ({ look, entry, credits: { shapes: 'Old survey', heights: 'Old levels' }, read });

/** Notes what happens, and lets a test wait until something has. */
class Log {
  readonly lines: string[] = [];
  private waits: { line: string; count: number; done: () => void }[] = [];

  add(line: string): void {
    this.lines.push(line);
    this.waits = this.waits.filter(wait => this.count(wait.line) < wait.count || void wait.done());
  }
  count(line: string): number {
    return this.lines.filter(other => other === line).length;
  }
  async saw(line: string, count = 1): Promise<void> {
    if (this.count(line) < count) await new Promise<void>(done => { this.waits.push({ line, count, done }); });
  }
}

/** Controller beside a made-up daemon. A held operation waits until the test lets it go or its signal aborts. */
function setup(own: Partial<PlaceTransport> = {}) {
  const log = new Log(), replies: PlaceReply[] = [], holds = new Map<string, Promise<void>>(), saves: View[] = [], keeps: string[][] = [];
  let entries: PlaceEntry[] = [];
  const at = async <T>(name: string, signal: AbortSignal, result: () => T | Promise<T>): Promise<T> => {
    signal.throwIfAborted();
    log.add(name);
    let stop!: () => void;
    const cut = new Promise<never>((_, reject) => signal.addEventListener('abort', stop = () => { log.add(`cut ${name}`); reject(signal.reason); }, { once: true }));
    try {
      await Promise.race([holds.get(name), cut]);
    } finally {
      signal.removeEventListener('abort', stop);
    }
    return result();
  };
  const transport: PlaceTransport = {
    open: signal => at('open', signal, () => id),
    look: (_, look, keep, signal) => { keeps.push(keep.map(keyOf)); return at(`look ${look.generation}`, signal, () => {}); },
    batch: (_, generation, tiles, signal) => at(`batch ${generation}`, signal, () => answer(tiles)),
    sketchDone: (_, generation, signal) => at(`sketched ${generation}`, signal, () => {}),
    settle: (_, generation, signal) => at(`settle ${generation}`, signal, () => {}),
    confirm: (_, generation, view, settlement, signal) => at(`confirm ${generation}`, signal, () => { saves.push(view); return entryOf(view, { settlement }); }),
    abort: (_, signal) => at('abort', signal, () => {}),
    close: (_, signal) => at('close', signal, () => {}),
    catalog: signal => at('catalog', signal, () => entries),
    saved: (_, signal) => at('saved', signal, () => { throw new PlaceRequestError(404, 'there is no such place'); }),
    ...own,
  };
  const receive = createPlaceSearch({ transport, adapters, post(reply, buffers) {
    // As between threads: what is moved is gone here.
    const got = structuredClone(reply, { transfer: buffers });
    replies.push(got);
    log.add(name(got));
  } });
  return {
    log, replies, saves, keeps, receive, at,
    list: (...places: PlaceEntry[]) => { entries = places; },
    hold(name: string): () => void {
      let open!: () => void;
      holds.set(name, new Promise<void>(resolve => { open = () => { holds.delete(name); resolve(); }; }));
      return open;
    },
    /** What the page got, in short. */
    got: () => replies.map(name),
    errors: () => replies.filter(reply => reply.type === 'error'),
  };
}
function name(reply: PlaceReply): string {
  switch (reply.type) {
    case 'sketch': return `sketch! ${reply.sketch.generation}`;
    case 'complete': return `complete! ${reply.place.generation}`;
    case 'error': return `error! ${reply.generation}`;
    default: return `${reply.type}!`;
  }
}
const look = (generation: number, view?: View, point = view?.eye ?? town): PlaceCommand => ({ type: 'look', look: { generation, point, ...(view && { view }) } });
const settle = (generation: number): PlaceCommand => ({ type: 'settle', generation });
const complete = (replies: PlaceReply[]) => {
  const last = replies.at(-1)!;
  assert.equal(last.type, 'complete');
  return last as Extract<PlaceReply, { type: 'complete' }>;
};

test('a look sends its sketch, waits to be settled, and is saved before it is complete', async () => {
  const { log, replies, receive, got, saves, keeps } = setup();
  receive(look(1));
  await log.saw('sketched 1');
  assert.deepEqual(got(), ['sketch! 1']);
  // Another request gets its answer while the look still waits.
  receive({ type: 'catalog' });
  await log.saw('catalog!');
  receive(settle(2));
  assert.equal(log.count('settle 1'), 0);
  receive(settle(1));
  await log.saw('complete! 1');
  const { place, entry } = complete(replies), order = log.lines.filter(line => !line.startsWith('batch') && line !== 'catalog' && line !== 'catalog!');
  assert.deepEqual(order, ['open', 'look 1', 'sketch! 1', 'sketched 1', 'settle 1', 'confirm 1', 'complete! 1']);
  assert.deepEqual([entry.view, saves], [place.view, [place.view]]);
  assert.deepEqual(keeps, [sketchTiles({ generation: 1, point: town }).map(keyOf)]);
  assert.equal(place.credits.shapes.text, 'Live survey');
  for (const { samples } of place.grids) assert.equal(samples.length, side * side);
});

test('an early settle completes the look without another word, and the next look keeps the search', async () => {
  const { log, receive, got } = setup();
  receive(look(1));
  receive(settle(1));
  await log.saw('complete! 1');
  receive(look(2, viewAt(coast)));
  receive(settle(2));
  await log.saw('complete! 2');
  assert.deepEqual(got(), ['sketch! 1', 'complete! 1', 'sketch! 2', 'complete! 2']);
  assert.equal(log.count('open'), 1);
  receive({ type: 'close' });
  await log.saw('ended!');
  assert.deepEqual([log.count('close'), log.count('abort')], [1, 0]);
});

test('a move cuts the running batch only after the daemon has the next look', async () => {
  const { log, receive, got, hold } = setup();
  hold('batch 1');
  receive(look(1));
  await log.saw('batch 1');
  const listed = hold('catalog'), taken = hold('look 2');
  receive(look(2, viewAt(town, { bearing: 90 })));
  await log.saw('catalog', 2);
  assert.equal(log.count('cut batch 1'), 0);
  listed();
  await log.saw('look 2');
  assert.equal(log.count('cut batch 1'), 0);
  taken();
  receive(settle(1));
  receive(settle(2));
  await log.saw('complete! 2');
  assert.equal(log.count('batch 1'), 1);
  assert.ok(log.lines.indexOf('cut batch 1') > log.lines.indexOf('look 2'));
  assert.deepEqual(got(), ['sketch! 2', 'complete! 2']);
});

test('a move stops a confirm at once, and moves in a row cost only the last', async () => {
  const { log, receive, got, hold, saves } = setup();
  hold('confirm 1');
  receive(look(1));
  receive(settle(1));
  await log.saw('confirm 1');
  const listed = hold('catalog');
  for (let generation = 2; generation <= 20; generation++) receive(look(generation, viewAt(town, { bearing: generation })));
  receive(settle(20));
  assert.equal(log.count('cut confirm 1'), 1);
  listed();
  await log.saw('complete! 20');
  assert.deepEqual(got(), ['sketch! 1', 'sketch! 20', 'complete! 20']);
  assert.deepEqual(log.lines.filter(line => line.startsWith('look')), ['look 1', 'look 20']);
  assert.deepEqual(saves.map(({ bearing }) => bearing), [20]);
});

test('a move while the search is being opened still uses that search', async () => {
  const { log, receive, got, hold } = setup(), opened = hold('open');
  receive(look(1));
  await log.saw('open');
  receive(look(2, viewAt(coast)));
  opened();
  await log.saw('sketch! 2');
  assert.deepEqual(got(), ['sketch! 2']);
  assert.deepEqual([log.count('open'), log.count('look 1')], [1, 0]);
});

test('a known place opens again without any search, with what was recorded', async () => {
  const view = viewAt(), entry = entryOf(view), recorded: Look = { generation: 4, point: town, view };
  const { log, replies, receive, got, list } = setup({ saved: async () => savedAt(entry, recorded) });
  list(entryOf(viewAt(coast), { id: 'f'.repeat(32) }), entry);
  // The same place to six decimals, picked without a view.
  receive(look(8, undefined, { lat: town.lat + 1e-8, lon: town.lon }));
  await log.saw('sketch! 8');
  receive(settle(8));
  await log.saw('complete! 8');
  let done = complete(replies);
  assert.deepEqual([done.entry, done.place.view, done.place.point], [entry, view, town]);
  assert.deepEqual([done.place.credits.shapes.text, done.place.credits.heights.text], ['Old survey', 'Old levels']);
  // Asked for by its ID it needs no settling.
  receive({ type: 'saved', id, generation: 9 });
  await log.saw('complete! 9');
  done = complete(replies);
  assert.equal(done.place.generation, 9);
  receive({ type: 'close' });
  await log.saw('ended!');
  assert.deepEqual(got(), ['sketch! 8', 'complete! 8', 'sketch! 9', 'complete! 9', 'ended!']);
  assert.deepEqual(log.lines.filter(line => !line.endsWith('!') && !/! \d+$/.test(line)), ['catalog']);
});

test('the date line has one place, not two', async () => {
  const eye = { lat: -16.8, lon: 180 }, entry = entryOf(viewAt({ lat: -16.8, lon: -180 }));
  const { log, receive, list } = setup({ saved: async () => savedAt(entry, { generation: 1, point: entry.point, view: entry.view }) });
  list(entry);
  receive(look(1, viewAt(eye)));
  await log.saw('sketch! 1');
  assert.equal(log.count('open'), 0);
});

test('a turn at a known place is fetched and saved anew', async () => {
  const { log, receive, list, saves } = setup();
  list(entryOf(viewAt()));
  receive(look(1, viewAt(town, { bearing: 46 })));
  receive(settle(1));
  await log.saw('complete! 1');
  assert.deepEqual([log.count('saved'), saves[0]!.bearing], [0, 46]);
});

test('a damaged place is only an error by its ID, and is fetched again for a look', async () => {
  const view = viewAt(), entry = entryOf(view), recorded: Look = { generation: 1, point: town, view };
  const broken: [string, () => Promise<SavedPlace>][] = [
    ['gone', async () => { throw new PlaceRequestError(404, 'there is no such place'); }],
    ['cut short', async () => { throw new PlaceRequestError(0, 'it is cut short'); }],
    ['without a tile', async () => savedAt(entry, recorded, async () => { throw new Error('the saved place lacks a tile'); })],
    ['of another view', async () => savedAt(entry, { ...recorded, view: { ...view, bearing: 46 } })],
  ];
  for (const [what, saved] of broken) {
    const { log, errors, receive, list } = setup({ saved });
    list(entry);
    receive({ type: 'saved', id, generation: 1 });
    await log.saw('error! 1');
    assert.deepEqual([errors().length, log.count('open'), log.count('catalog')], [1, 0, 0], what);
    receive(look(2, view));
    receive(settle(2));
    await log.saw('complete! 2');
    assert.deepEqual([errors().length, log.count('open'), log.count('confirm 2')], [1, 1, 1], what);
  }
  // A busy daemon says nothing about the place.
  const { log, receive, list, errors } = setup({ saved: async () => { throw new PlaceRequestError(503, 'too many places are being read'); } });
  list(entry);
  receive(look(1, view));
  await log.saw('error! 1');
  assert.deepEqual([errors()[0]!.status, log.count('open')], [503, 0]);
});

test('a daemon without places ends the look before any search', async () => {
  const { log, receive, errors } = setup({ catalog: async () => { throw new PlaceRequestError(404, 'the place search is not available'); } });
  receive(look(1));
  await log.saw('error! 1');
  assert.deepEqual(errors(), [{ type: 'error', message: 'the place search is not available', generation: 1, status: 404 }]);
  receive({ type: 'catalog' });
  await log.saw('error! undefined');
  assert.equal(log.count('open'), 0);
});

test('an ended search is reported once and only the next look opens another', async () => {
  let gone = true;
  const fake = setup({ settle: (_, generation, signal) => fake.at(`settle ${generation}`, signal, () => { if (gone) throw new PlaceRequestError(410, 'the search has ended'); }) });
  const { log, receive, got, errors } = fake;
  receive(look(1));
  receive(settle(1));
  await log.saw('error! 1');
  receive({ type: 'catalog' });
  await log.saw('catalog!');
  assert.equal(errors()[0]!.status, 410);
  assert.deepEqual([log.count('open'), log.count('settle 1')], [1, 1]);
  gone = false;
  receive(look(2));
  receive(settle(2));
  await log.saw('complete! 2');
  assert.equal(log.count('open'), 2);
  assert.deepEqual(got(), ['sketch! 1', 'error! 1', 'catalog!', 'sketch! 2', 'complete! 2']);
});

test('looks that cannot be read and old generations request nothing', async () => {
  const { log, receive, errors } = setup();
  receive(look(3, undefined, { lat: 89, lon: 0 }));
  await log.saw('error! 3');
  for (const generation of [3, 2, 0, -1, 4.5, 2 ** 53]) receive(look(generation));
  assert.equal(errors().length, 7);
  assert.match(errors()[0]!.message, /edge of the map/);
  assert.deepEqual(log.lines.filter(line => !line.startsWith('error!')), []);
});

test('another point in the answer is no success', async () => {
  const { log, receive, errors } = setup({ confirm: async (_, _generation, view) => entryOf(view, { point: coast }) });
  receive(look(1));
  receive(settle(1));
  await log.saw('error! 1');
  assert.match(errors()[0]!.message, /another place/);
});

test('an abort releases the search at every stage and nothing follows', async () => {
  for (const stage of ['catalog', 'open', 'look 1', 'batch 1', 'sketched 1', 'settle 1', 'confirm 1']) {
    const { log, receive, replies, hold } = setup(), go = hold(stage);
    receive(look(1));
    receive(settle(1));
    await log.saw(stage);
    receive({ type: 'abort' });
    // What only the daemon can end is waited for.
    if (stage === 'open' || stage === 'look 1') go();
    else assert.equal(log.count(`cut ${stage}`), 1, stage);
    await log.saw('ended!');
    assert.equal(log.count('abort'), stage === 'catalog' ? 0 : 1, stage);
    receive(look(2));
    receive({ type: 'catalog' });
    assert.equal(log.lines.at(-1), 'ended!', stage);
    assert.ok(replies.every(({ type }) => type === 'sketch' || type === 'ended'), stage);
  }
});

test('a failed release still ends, and an unused search has nothing to release', async () => {
  const failing = setup({ abort: async () => { throw new PlaceRequestError(0, 'no reply'); } });
  failing.receive(look(1));
  await failing.log.saw('sketch! 1');
  failing.receive({ type: 'close' });
  await failing.log.saw('ended!');
  assert.equal(failing.errors().length, 0);
  const unused = setup();
  unused.receive({ type: 'close' });
  await unused.log.saw('ended!');
  assert.deepEqual(unused.log.lines, ['ended!']);
});

test('catalog requests in a row share one more read', async () => {
  const { log, receive, got, hold } = setup(), listed = hold('catalog');
  for (let i = 0; i < 9; i++) receive({ type: 'catalog' });
  listed();
  await log.saw('catalog!', 2);
  receive({ type: 'close' });
  await log.saw('ended!');
  assert.deepEqual([log.count('catalog'), got()], [2, ['catalog!', 'catalog!', 'ended!']]);
});

test('settlement counts only in the near part of the view', () => {
  const north = viewAt(town, { bearing: 0, halfAngle: 40, near: 4000, nearRound: 1000 });
  const box = (west: number, south: number, size: number): Path => [west, south, west + size, south, west + size, south + size, west, south + size, west, south];
  const at = (places: Place['places'], land: Land[] = [], view = north) => settlementOf({ view, places, land });
  const home = (outer: Path, ...holes: Path[]): Land[] => [{ kind: 'residential', outer, holes }];
  for (const kind of ['city', 'town', 'village', 'hamlet'] as const) assert.equal(at([{ kind, east: 0, north: 3900 }]), 'present');
  for (const kind of ['district', 'locality', 'other'] as const) assert.equal(at([{ kind, east: 0, north: 100 }]), 'unknown');
  for (const [east, north, found] of [[0, -900, true], [0, -1100, false], [0, 4100, false], [3000, 500, false], [1900, 3000, true]] as const) {
    assert.equal(at([{ kind: 'village', east, north }]), found ? 'present' : 'unknown', `${east}, ${north}`);
  }
  assert.equal(at([], [{ kind: 'industrial', outer: box(-100, -100, 200), holes: [] }]), 'unknown');
  assert.equal(at([], home(box(-100, 2000, 50))), 'present');
  assert.equal(at([], home(box(-100, -2000, 50))), 'unknown');
  // All corners lie outside, but an edge runs through.
  assert.equal(at([], home(box(-9000, 3000, 9000 * 2))), 'present');
  assert.equal(at([], home([-9000, 3000, 9000, 3000, 9000, 3010, -9000, 3010, -9000, 3000])), 'present');
  assert.equal(at([], home(box(-9000, -9000, 18_000))), 'present');
  // A hole around the whole near part leaves nobody there. A smaller one does.
  assert.equal(at([], home(box(-9000, -9000, 18_000), box(-5000, -5000, 10_000))), 'unknown');
  assert.equal(at([], home(box(-9000, -9000, 18_000), box(-2000, -2000, 4000))), 'present');
  // Behind a narrow view, also across north and with a wide angle.
  const wide = { ...north, bearing: 350, halfAngle: 170, nearRound: 0 };
  assert.equal(at([], home(box(-50, -2000, 100)), { ...wide, halfAngle: 20 }), 'unknown');
  assert.equal(at([], home(box(-2000, -2000, 100)), wide), 'present');
  assert.equal(at([], home(box(-50, -2000, 100)), { ...wide, halfAngle: 180 }), 'present');
});
