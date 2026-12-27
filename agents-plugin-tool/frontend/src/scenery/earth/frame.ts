import { checkLook, limits } from './check.ts';
import type { Look, Point, View } from './place.ts';
import { keyOf } from './plan.ts';
import { services } from './tiles.ts';
import type { Adapters, Tile, TileData, TileReader } from './tiles.ts';

// Batches and saved places arrive in one form: the length of the header as a
// little-endian uint32, the header as JSON, then the bytes of each record in
// order, still compressed if the record says so. Nothing follows.
const maxHeaderBytes = 64 * 1024;
/** A gzip file of nothing: header, one empty block and trailer. */
const emptyBytes = 20;
// Some browsers expand a whole piece at once, up to about 1,000 times its size.
const pieceBytes = 8 * 1024;
const { batchTiles, lookRequests, sketchRequests, tileBytes, expandedBytes, wireBytes, diskEntries } = services.limits;
/** Tiles a new look can take over from the one before. One request of a sketch finds the map data. */
const keepTiles = sketchRequests - 1;

type Bytes = Uint8Array<ArrayBuffer>;
type Fields = Record<string, unknown>;
type TileRecord = {
  tile: Tile; retrieved: string; date?: string; missing?: true; empty?: true; encoding?: 'gzip'; length: number; sha256: string;
};

export type Settlement = 'present' | 'unknown';
export type PlaceEntry = { id: string; point: Point; view: View; completed: string; settlement: Settlement };
/** The credits are those the place was saved with. The reader replays it without any request. */
export type SavedPlace = { look: Look; entry: PlaceEntry; credits: Adapters['credits']; read: TileReader };

/** Reads a stream in exact pieces, so that no sender decides how much is held. */
export class ByteStream {
  private readonly reader: ReadableStreamDefaultReader<Uint8Array>;
  private readonly signal: AbortSignal;
  private readonly stop = () => void this.reader.cancel().catch(() => {});
  private chunk: Uint8Array = new Uint8Array(0);

  constructor(stream: ReadableStream<Uint8Array>, signal: AbortSignal) {
    this.reader = stream.getReader();
    this.signal = signal;
    signal.addEventListener('abort', this.stop, { once: true });
  }

  async take(length: number): Promise<Bytes> {
    const bytes = new Uint8Array(length);
    for (let at = 0; at < length;) {
      if (!await this.fill()) fail('it is cut short');
      const part = this.chunk.subarray(0, length - at);
      bytes.set(part, at);
      at += part.length;
      this.chunk = this.chunk.subarray(part.length);
    }
    return bytes;
  }

  /** Reads all that is left as text. */
  async text(most: number): Promise<string> {
    const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true });
    let text = '', size = 0;
    while (await this.fill()) {
      size += this.chunk.length;
      if (size > most) fail('it is too large');
      text += decoder.decode(this.chunk, { stream: true });
      this.chunk = this.chunk.subarray(this.chunk.length);
    }
    return text + decoder.decode();
  }

  async end(): Promise<void> {
    if (await this.fill()) fail('more follows its end');
  }

  /** Drops what has not been read. */
  close(): void {
    this.signal.removeEventListener('abort', this.stop);
    this.stop();
  }

  /** Makes sure that some bytes are at hand. False at the end of the stream. */
  private async fill(): Promise<boolean> {
    while (this.chunk.length === 0) {
      this.signal.throwIfAborted();
      const { done, value } = await this.reader.read();
      this.signal.throwIfAborted();
      if (done) return false;
      this.chunk = value;
    }
    return true;
  }
}

/** Reads the reply for those tiles, in their order. */
export async function readBatch(stream: ByteStream, tiles: readonly Tile[], signal: AbortSignal): Promise<TileData[]> {
  const records = checkRecords(await readHeader(stream, ['version', 'records'])), replies: TileData[] = [];
  if (records.length !== tiles.length || records.some(({ tile }, i) => keyOf(tile) !== keyOf(tiles[i]!))) fail('it holds other tiles than asked for');
  // Only one tile is held in both forms at a time.
  for (const record of records) replies.push(await expand(record, await readBody(stream, record), signal));
  await stream.end();
  return replies;
}

/** Reads a whole saved place. Its tiles stay compressed until the reader is asked for them. */
export async function readSaved(stream: ByteStream, id: string): Promise<SavedPlace> {
  const header = await readHeader(stream, ['version', 'records', 'look', 'entry', 'credits']);
  const records = checkRecords(header), look = checkLook(header.look), entry = await checkEntry(header.entry);
  if (entry.id !== id) fail('it is another place');
  if (!samePoint(look.point, entry.point)) fail('its look has another point');
  if (look.view ? !sameView(look.view, entry.view) : !samePoint(look.point, entry.view.eye)) fail('its look has another view');
  const { credits } = header;
  if (!Array.isArray(credits) || credits.length !== 2 || !credits.every(isCredit)) fail('it lacks its credits');
  if (records.length === 0 || records.length > lookRequests) fail('it holds no tiles or too many');
  if (records.reduce((sum, { length }) => sum + length, 0) > wireBytes) fail('it is too large');

  const kept = new Map<string, { record: TileRecord; body: Bytes }>();
  for (const record of records) kept.set(keyOf(record.tile), { record, body: await readBody(stream, record) });
  await stream.end();
  const read: TileReader = async (tiles, signal) => {
    const replies: TileData[] = [];
    for (const tile of tiles) {
      const found = kept.get(keyOf(tile));
      if (!found) fail(`the saved place lacks ${keyOf(tile)}`);
      replies.push(await expand(found.record, found.body, signal));
    }
    return replies;
  };
  return { look, entry, credits: { shapes: credits[0]!, heights: credits[1]! }, read };
}

async function readHeader(stream: ByteStream, keys: readonly string[]): Promise<Fields> {
  const prefix = await stream.take(4), length = new DataView(prefix.buffer).getUint32(0, true);
  if (length > maxHeaderBytes) fail('its header is too large');
  const text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(await stream.take(length));
  const header = fields(parseJson(text), keys);
  if (header.version !== services.version) fail('its version is not supported');
  return header;
}

/** The sum is left to the daemon where the page has no hashes, as over plain HTTP from another machine. */
async function readBody(stream: ByteStream, { tile, length, sha256 }: TileRecord): Promise<Bytes> {
  const body = await stream.take(length), sum = await hash(body);
  if (sum !== undefined && sum !== sha256) fail(`${keyOf(tile)} is damaged`);
  return body;
}

async function expand({ tile, retrieved, date, missing, empty, encoding }: TileRecord, body: Bytes, signal: AbortSignal): Promise<TileData> {
  signal.throwIfAborted();
  const origin = date === undefined ? { retrieved } : { retrieved, date };
  if (missing) return { bytes: null, ...origin };
  let bytes = body;
  if (encoding) {
    try {
      bytes = await inflate(body, tile.service === 'map' ? expandedBytes : tileBytes, signal);
    } catch (error) {
      signal.throwIfAborted();
      throw new Error(`place data: ${keyOf(tile)} cannot be expanded`, { cause: error });
    }
  }
  if (bytes.length === 0 !== (empty === true)) fail(`${keyOf(tile)} is not what its record says`);
  return empty ? { bytes, empty, ...origin } : { bytes, ...origin };
}

/** The length at the end of a gzip file is only a claim, so the content must match it exactly. */
async function inflate(body: Bytes, most: number, signal: AbortSignal): Promise<Bytes> {
  if (body.length < emptyBytes) fail('it is cut short');
  const size = new DataView(body.buffer, body.byteOffset + body.length - 4, 4).getUint32(0, true);
  if (size > most) fail('it is too large');
  const { readable, writable } = new DecompressionStream('gzip'), writer = writable.getWriter(), content = new ByteStream(readable, signal);
  const feed = async () => {
    for (let at = 0; at < body.length; at += pieceBytes) await writer.write(body.subarray(at, at + pieceBytes));
    await writer.close();
  };
  feed().catch(() => {}); // the reading side fails as well
  try {
    const bytes = await content.take(size);
    await content.end();
    return bytes;
  } finally {
    content.close();
  }
}

function checkRecords({ records }: Fields): TileRecord[] {
  if (!Array.isArray(records)) fail('its records are not a list');
  const seen = new Set<string>();
  for (const value of records) {
    const record = fields(value, ['tile', 'retrieved', 'length', 'sha256'], ['date', 'missing', 'empty', 'encoding']);
    const key = keyOf(checkTile(record.tile)), { retrieved, date, missing, empty, encoding, length, sha256 } = record;
    if (seen.has(key)) fail(`${key} is there twice`);
    seen.add(key);
    if (!isTime(retrieved) || date !== undefined && !isDay(date)) fail(`${key} has no valid date`);
    if (typeof sha256 !== 'string' || !/^[0-9a-f]{64}$/.test(sha256)) fail(`${key} has no valid sum`);
    const fits = missing !== undefined ? missing === true && empty === undefined && encoding === undefined && length === 0
      : empty !== undefined ? empty === true && key.startsWith('map/') && encoding === 'gzip' && length === emptyBytes
      : (encoding === undefined || encoding === 'gzip') && isWhole(length, 1, tileBytes);
    if (!fits) fail(`${key} has a contradictory record`);
  }
  return records as TileRecord[];
}

/** Tiles of a request: each once, as the services number them. */
export function checkTiles(tiles: readonly Tile[], use: 'batch' | 'keep'): Tile[] {
  const [least, most] = use === 'batch' ? [1, batchTiles] : [0, keepTiles];
  if (tiles.length < least || tiles.length > most) fail(`${tiles.length} tiles are not ${least} to ${most}`);
  if (new Set(tiles.map(tile => keyOf(checkTile(tile)))).size !== tiles.length) fail('a tile is there twice');
  return [...tiles];
}

function checkTile(value: unknown): Tile {
  const { service, z, x, y } = fields(value, ['service', 'z', 'x', 'y']);
  if (service !== 'map' && service !== 'height') fail('a tile has an unknown service');
  const { minZoom, maxZoom } = services[service];
  if (!isWhole(z, minZoom, maxZoom) || !isWhole(x, 0, 2 ** z - 1) || !isWhole(y, 0, 2 ** z - 1)) fail('a tile lies outside its service');
  return value as Tile;
}

export async function checkCatalog(value: unknown): Promise<PlaceEntry[]> {
  const { entries } = fields(value, ['entries']);
  if (!Array.isArray(entries) || entries.length > diskEntries) fail(`its entries are not a list of at most ${diskEntries}`);
  const checked: PlaceEntry[] = [];
  for (const entry of entries) checked.push(await checkEntry(entry));
  if (new Set(checked.map(({ id }) => id)).size !== checked.length) fail('a place is there twice');
  return checked;
}

export async function checkEntry(value: unknown): Promise<PlaceEntry> {
  const { id, point, view, completed, settlement } = fields(value, ['id', 'point', 'view', 'completed', 'settlement']);
  if (!isToken(id)) fail('a place has no valid ID');
  const { eye } = checkLook({ generation: 1, point, view }).view!, expected = await placeId(eye);
  if (expected !== undefined && expected !== id) fail('a place has the ID of another eye');
  if (!isTime(completed)) fail('a place has no valid completion time');
  if (settlement !== 'present' && settlement !== 'unknown') fail('a place has an unknown settlement mark');
  return value as PlaceEntry;
}

/** The daemon names a place by its eye to six decimals of a degree. */
async function placeId({ lat, lon }: Point): Promise<string | undefined> {
  const micro = (degrees: number) => Math.sign(degrees) * Math.round(Math.abs(degrees) * 1e6), half = 180_000_000;
  const east = ((micro(lon) + half) % (2 * half) + 2 * half) % (2 * half) - half;
  return (await hash(new TextEncoder().encode(`${micro(lat)},${east}`)))?.slice(0, 32);
}

/** SHA-256 in hex, or undefined where the page may not hash. */
async function hash(bytes: Bytes): Promise<string | undefined> {
  const subtle = crypto.subtle as SubtleCrypto | undefined;
  if (!subtle) return undefined;
  return Array.from(new Uint8Array(await subtle.digest('SHA-256', bytes)), byte => byte.toString(16).padStart(2, '0')).join('');
}

const samePoint = (a: Point, b: Point) => a.lat === b.lat && a.lon === b.lon;
export const sameView = (a: View, b: View) => samePoint(a.eye, b.eye)
  && (['altitude', 'bearing', 'pitch', 'halfAngle', 'near', 'far', 'nearRound', 'farRound'] as const).every(key => a[key] === b[key]);

/** Handles of searches and IDs of places look alike. */
export const isToken = (value: unknown): value is string => typeof value === 'string' && /^[0-9a-f]{32}$/.test(value);
const isCredit = (value: unknown): value is string => typeof value === 'string' && value.trim() !== '' && value.length <= limits.credit;
const isWhole = (value: unknown, low: number, high: number): value is number => Number.isInteger(value) && (value as number) >= low && (value as number) <= high;
const isTime = (value: unknown) => typeof value === 'string' && written(value) === value;
const isDay = (value: unknown) => typeof value === 'string' && written(value)?.slice(0, 10) === value;

function written(text: string): string | undefined {
  const time = new Date(text);
  return Number.isNaN(time.getTime()) ? undefined : time.toISOString();
}

export function parseJson(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return fail('it is not readable'); // the original message can quote the data
  }
}

/** Accepts an object with all of the first keys and any of the second, and no others. */
export function fields(value: unknown, required: readonly string[], optional: readonly string[] = []): Fields {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) fail('a part is not an object');
  for (const key of required) if (!Object.hasOwn(value, key)) fail(`${key} is missing`);
  for (const key of Object.keys(value)) if (!required.includes(key) && !optional.includes(key)) fail(`unknown field ${key.slice(0, 40)}`);
  return value as Fields;
}

function fail(message: string): never {
  throw new Error(`place data: ${message}`);
}
