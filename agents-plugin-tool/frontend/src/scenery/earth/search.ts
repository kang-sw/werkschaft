import { sameView } from './frame.ts';
import type { PlaceEntry } from './frame.ts';
import type { Look, Place, Point, Sketch } from './place.ts';
import { sketchTiles } from './plan.ts';
import { readPlace } from './reader.ts';
import { settlementOf } from './settlement.ts';
import type { Adapters } from './tiles.ts';
import { PlaceRequestError } from './transport.ts';
import type { PlaceTransport } from './transport.ts';

/**
 * What the page gets. A sketch or place carries the generation it was asked for
 * with. An error takes nothing back: the picture before it still holds. Its
 * status is that of the daemon, or 0 if no usable reply came, and is absent if
 * the data or the look itself was at fault. 410 means that the search and its
 * budget have ended. Only the next look opens another one.
 */
export type PlaceMessage =
  | { type: 'sketch'; sketch: Sketch }
  | { type: 'complete'; place: Place; entry: PlaceEntry }
  | { type: 'catalog'; entries: PlaceEntry[] }
  | { type: 'error'; message: string; generation?: number; status?: number };

export type PlaceCommand =
  | { type: 'look'; look: Look }
  | { type: 'settle'; generation: number }
  | { type: 'catalog' }
  | { type: 'saved'; id: string; generation: number }
  | { type: 'abort' }
  | { type: 'close' };

/** The last reply after abort or close. The search is released then. */
export type PlaceReply = PlaceMessage | { type: 'ended' };

export type PlaceSearchParts = {
  transport: PlaceTransport;
  /** For fetched places. A saved one brings its own credits. */
  adapters: Adapters;
  /** Hands a message on. The buffers in the list may move with it. */
  post: (reply: PlaceReply, buffers: ArrayBuffer[]) => void;
};

/** One look or saved place, from the command until the next one. */
type Job = {
  generation: number;
  run: (job: Job) => Promise<void>;
  /** Aborts as soon as something newer is asked for. Nothing is posted after that. */
  stop: AbortController;
  settled: Promise<void>;
  settle: () => void;
};

const moved = new Error('something newer has been asked for');
const over = new Error('the place search has ended');
/** For requests whose outcome matters even after a move, such as the ID of a new search. */
const kept = new AbortController().signal;

/**
 * Runs the commands of one page. One job runs at a time and at most one waits,
 * so a row of quick moves costs only the first and the last. All looks share one
 * search of the daemon, which is opened when a look first needs to fetch.
 */
export function createPlaceSearch({ transport, adapters, post }: PlaceSearchParts): (command: PlaceCommand) => void {
  const listing = new AbortController();
  let last = 0, current: Job | undefined, waiting: Job | undefined, running: Promise<void> | undefined;
  let search: string | undefined, finished = true, ended = false, lists = 0;
  // Batches of the look that the daemon knows. After a move they go on until the
  // daemon has the next look, which can then take over the tiles that both need.
  let batches: AbortController | undefined;

  function cutBatches(): void {
    batches?.abort(moved);
    batches = undefined;
  }

  function report(error: unknown, generation?: number): void {
    post({
      type: 'error', message: error instanceof Error ? error.message : String(error),
      ...(generation === undefined ? {} : { generation }), ...(error instanceof PlaceRequestError ? { status: error.status } : {}),
    }, []);
  }

  function publish(job: Job, message: { type: 'sketch'; sketch: Sketch } | { type: 'complete'; place: Place; entry: PlaceEntry }): void {
    job.stop.signal.throwIfAborted();
    post(message, buffersOf(message.type === 'sketch' ? message.sketch : message.place));
  }

  function start(generation: number, run: Job['run']): void {
    if (!Number.isSafeInteger(generation) || generation <= last) {
      report(new Error('the generation is not a whole number above the last one'), generation);
      return;
    }
    last = generation;
    current?.stop.abort(moved);
    let settle!: () => void;
    const settled = new Promise<void>(resolve => { settle = resolve; });
    waiting = current = { generation, run, stop: new AbortController(), settled, settle };
    running ??= work();
  }

  async function work(): Promise<void> {
    while (waiting) {
      const job = waiting;
      waiting = undefined;
      try {
        await job.run(job);
      } catch (error) {
        if (job.stop.signal.aborted) continue;
        cutBatches();
        if (error instanceof PlaceRequestError && error.status === 410) search = undefined;
        report(error, job.generation);
      }
    }
    running = undefined;
  }

  async function look(job: Job, look: Look): Promise<void> {
    const { generation, stop: { signal } } = job, keep = sketchTiles(look);
    const there = (await transport.catalog(signal)).find(entry => shows(entry, look));
    if (there) {
      cutBatches();
      try {
        return await replay(job, there.id, look);
      } catch (error) {
        signal.throwIfAborted();
        if (!isDamaged(error)) throw error;
      }
    }

    const id = search ??= await transport.open(kept);
    signal.throwIfAborted();
    finished = false;
    try {
      await transport.look(id, look, keep, kept);
    } finally {
      cutBatches();
    }
    signal.throwIfAborted();
    const { signal: own } = batches = new AbortController();
    const place = await readPlace(look, tiles => transport.batch(id, generation, tiles, own), {
      signal, adapters, onSketch: async sketch => {
        publish(job, { type: 'sketch', sketch });
        await transport.sketchDone(id, generation, signal);
        await job.settled;
        await transport.settle(id, generation, signal);
      },
    });
    const entry = await transport.confirm(id, generation, place.view, settlementOf(place), signal);
    finished = true;
    if (entry.point.lat !== look.point.lat || entry.point.lon !== look.point.lon) throw new Error('another place was saved');
    publish(job, { type: 'complete', place, entry });
  }

  /** Reads a saved place without a search. One that answers a look waits to be settled like any other. */
  async function replay(job: Job, id: string, asked?: Look): Promise<void> {
    const { stop: { signal }, generation } = job, { look, entry, credits, read } = await transport.saved(id, signal);
    if (asked && !shows(entry, asked)) throw new Error('the saved place has been replaced');
    const place = await readPlace({ ...look, generation }, read, {
      signal, adapters: { ...adapters, credits }, onSketch: sketch => {
        publish(job, { type: 'sketch', sketch });
        return asked && job.settled;
      },
    });
    if (!sameView(place.view, entry.view)) throw new Error('the saved place does not give its view');
    publish(job, { type: 'complete', place, entry });
  }

  /** Commands that come while a list is on its way share one more, which then shows the latest state. */
  async function list(): Promise<void> {
    if (lists > 0) {
      lists = 2;
      return;
    }
    for (lists = 1; lists > 0; lists--) {
      try {
        const entries = await transport.catalog(listing.signal);
        if (!ended) post({ type: 'catalog', entries }, []);
      } catch (error) {
        if (!ended) report(error);
      }
    }
  }

  async function end(release: 'abort' | 'close'): Promise<void> {
    ended = true;
    waiting = undefined;
    listing.abort(over);
    current?.stop.abort(over);
    cutBatches();
    // A search that is just being opened has to be released as well.
    await running;
    try {
      // The daemon closes only a search without work, and may not know yet that a request was cut.
      if (search) await transport[finished ? release : 'abort'](search, kept);
    } catch {
      // Then it ends by itself once it has been idle for long enough.
    }
    post({ type: 'ended' }, []);
  }

  return command => {
    if (ended) return;
    switch (command.type) {
      case 'look': return start(command.look.generation, job => look(job, command.look));
      case 'saved': return start(command.generation, job => {
        cutBatches();
        return replay(job, command.id);
      });
      // One for an earlier look has just crossed a move and means nothing.
      case 'settle': return command.generation === current?.generation ? current.settle() : undefined;
      case 'catalog': return void list();
      default: return void end(command.type);
    }
  };
}

/** Whether the bytes or the place are at fault, so that they have to be fetched again. No reply at all looks the same. */
const isDamaged = (error: unknown) => !(error instanceof PlaceRequestError) || error.status === 0 || error.status === 404;

/**
 * Whether a saved place answers a look. Places are told apart by the eye to six
 * decimals of a degree. A look without a view takes whatever view was saved
 * there, and one with a view only the same, so a turn is fetched and replaces it.
 */
function shows({ point, view }: PlaceEntry, look: Look): boolean {
  return sameSpot(view.eye, look.view?.eye ?? look.point) && sameSpot(point, look.point)
    && (!look.view || sameView({ ...look.view, eye: view.eye }, view));
}

function sameSpot(a: Point, b: Point): boolean {
  const micro = (degrees: number) => Math.sign(degrees) * Math.round(Math.abs(degrees) * 1e6), turn = 360_000_000;
  return micro(a.lat) === micro(b.lat) && (micro(a.lon) - micro(b.lon)) % turn === 0;
}

/** Each buffer once, and only if the samples fill it, since moving it takes it away from everything else in it. */
function buffersOf({ grids }: Sketch | Place): ArrayBuffer[] {
  const buffers = new Set<ArrayBuffer>();
  for (const { samples: { buffer, byteLength } } of grids) if (buffer instanceof ArrayBuffer && buffer.byteLength === byteLength) buffers.add(buffer);
  return [...buffers];
}
