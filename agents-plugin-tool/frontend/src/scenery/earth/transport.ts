import { checkLook } from './check.ts';
import { ByteStream, checkCatalog, checkEntry, checkTiles, fields, isToken, parseJson, readBatch, readSaved, sameView } from './frame.ts';
import type { PlaceEntry, SavedPlace, Settlement } from './frame.ts';
import type { Look, View } from './place.ts';
import { services } from './tiles.ts';
import type { Tile, TileData } from './tiles.ts';

const route = '/api/scenery/place';
const maxReplyBytes = 4 * 1024;
const maxCatalogBytes = services.limits.diskEntries * 1024 + maxReplyBytes;

/**
 * A request that brought nothing usable. The status is that of the daemon's
 * refusal, or 0 if no reply came or it was damaged. 404 means that the daemon has
 * no place search, or not this saved place. 410 means that the search has ended
 * and its budget with it. 429 means that a limit is reached.
 */
export class PlaceRequestError extends Error {
  readonly status: number;

  constructor(status: number, message: string, cause?: unknown) {
    super(message, { cause });
    this.name = 'PlaceRequestError';
    this.status = status;
  }
}

/**
 * One request per call, without retries. A call rejects with the reason of its
 * signal once that aborts, and otherwise with a PlaceRequestError. Invalid
 * arguments reject before anything is sent.
 */
export type PlaceTransport = {
  open(signal: AbortSignal): Promise<string>;
  look(search: string, look: Look, keep: readonly Tile[], signal: AbortSignal): Promise<void>;
  batch(search: string, generation: number, tiles: readonly Tile[], signal: AbortSignal): Promise<TileData[]>;
  sketchDone(search: string, generation: number, signal: AbortSignal): Promise<void>;
  settle(search: string, generation: number, signal: AbortSignal): Promise<void>;
  confirm(search: string, generation: number, view: View, settlement: Settlement, signal: AbortSignal): Promise<PlaceEntry>;
  /** Ends a search and its work. Needs a signal of its own if that of the work has aborted. */
  abort(search: string, signal: AbortSignal): Promise<void>;
  close(search: string, signal: AbortSignal): Promise<void>;
  catalog(signal: AbortSignal): Promise<PlaceEntry[]>;
  saved(id: string, signal: AbortSignal): Promise<SavedPlace>;
};

/** The origin is needed because a worker started from a blob cannot resolve a relative address. */
export function createPlaceTransport(origin: string, request: typeof fetch = fetch): PlaceTransport {
  if (!/^https?:\/\//.test(origin) || new URL(origin).origin !== origin) throw new Error('the place search needs the origin of the page');

  async function send<T>(path: string, command: object | undefined, type: string, signal: AbortSignal, read: (reply: ByteStream) => Promise<T>): Promise<T> {
    signal.throwIfAborted();
    try {
      const reply = await request(origin + route + path, {
        ...(command ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(command) } : { method: 'GET' }),
        mode: 'same-origin', credentials: 'same-origin', redirect: 'error', cache: 'no-store', signal,
      });
      const stream = reply.body && new ByteStream(reply.body, signal);
      try {
        if (reply.status !== 200) throw new PlaceRequestError(reply.status, await refusal(reply.status, stream));
        if (!stream || reply.redirected || reply.headers.get('Content-Type') !== type) throw new Error('the reply is of another kind');
        const result = await read(stream);
        signal.throwIfAborted();
        return result;
      } finally {
        stream?.close();
      }
    } catch (error) {
      signal.throwIfAborted();
      if (error instanceof PlaceRequestError) throw error;
      throw new PlaceRequestError(0, `the place request failed: ${(error as Error).message}`, error);
    }
  }
  const json = <T>(command: object | undefined, signal: AbortSignal, check: (reply: unknown) => T | Promise<T>, most = maxReplyBytes) =>
    send('', command, 'application/json', signal, async reply => check(parseJson(await reply.text(most))));
  const done = (command: object, signal: AbortSignal) => json(command, signal, reply => void fields(reply, []));

  return {
    open: async signal => json({ op: 'open' }, signal, reply => {
      const { search } = fields(reply, ['search']);
      return checkToken(search);
    }),
    look: async (search, look, keep, signal) => {
      checkGeneration(checkLook(look).generation);
      return done({ op: 'look', search: checkToken(search), look, keep: checkTiles(keep, 'keep') }, signal);
    },
    batch: async (search, generation, tiles, signal) => {
      const asked = checkTiles(tiles, 'batch');
      return send('', { op: 'batch', ...at(search, generation), tiles: asked }, 'application/octet-stream', signal, reply => readBatch(reply, asked, signal));
    },
    sketchDone: async (search, generation, signal) => done({ op: 'batch', ...at(search, generation), sketchDone: true }, signal),
    settle: async (search, generation, signal) => done({ op: 'settle', ...at(search, generation) }, signal),
    confirm: async (search, generation, view, settlement, signal) => {
      checkLook({ generation, point: view.eye, view });
      return json({ op: 'confirm', ...at(search, generation), view, settlement, version: services.version }, signal, async reply => {
        const entry = await checkEntry(fields(reply, ['entry']).entry);
        if (!sameView(entry.view, view) || entry.settlement !== settlement) throw new Error('another place was saved');
        return entry;
      });
    },
    abort: async (search, signal) => done({ op: 'abort', search: checkToken(search) }, signal),
    close: async (search, signal) => done({ op: 'close', search: checkToken(search) }, signal),
    catalog: async signal => json(undefined, signal, checkCatalog, maxCatalogBytes),
    saved: async (id, signal) => send(`/${checkToken(id)}`, undefined, 'application/octet-stream', signal, reply => readSaved(reply, id)),
  };
}

const at = (search: string, generation: number) => ({ search: checkToken(search), generation: checkGeneration(generation) });

function checkToken(value: unknown): string {
  if (!isToken(value)) throw new Error('not the ID of a search or place');
  return value;
}

function checkGeneration(generation: number): number {
  if (!Number.isSafeInteger(generation) || generation < 1) throw new Error('generation is not a whole number from 1');
  return generation;
}

/** The daemon's own short text. Anything else, like the page of an older daemon, is not shown. */
async function refusal(status: number, reply: ByteStream | null): Promise<string> {
  try {
    const { error } = fields(parseJson(await reply!.text(maxReplyBytes)), ['error']);
    if (typeof error === 'string' && /^\P{Cc}{1,200}$/u.test(error)) return error;
  } catch {
    // The status says enough.
  }
  return status === 404 ? 'the place search is not available' : `the place request was refused with status ${status}`;
}
