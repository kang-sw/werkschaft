// Makes the place file of one look from map and height tiles on this disk, without
// any network. It runs in Node only and is no entry of the browser build.
import { execFile } from 'node:child_process';
import { closeSync, existsSync, fstatSync, openSync, readFileSync, readSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { parseArgs } from 'node:util';
import { gunzipSync } from 'node:zlib';
import { encodePlace } from './src/scenery/earth/codec.ts';
import type { Look, Place } from './src/scenery/earth/place.ts';
import { keyOf } from './src/scenery/earth/plan.ts';
import { readPlace } from './src/scenery/earth/reader.ts';
import { decodeShapes } from './src/scenery/earth/shapes.ts';
import { decodeHeights } from './src/scenery/earth/terrain.ts';
import type { PixelDecoder } from './src/scenery/earth/terrain.ts';
import { services } from './src/scenery/earth/tiles.ts';
import type { Tile, TileData, TileReader } from './src/scenery/earth/tiles.ts';

const usage = `node earth-place.ts --tiles <folder> --look <look.json> --out <new file> --retrieved <UTC time> [--date <YYYY-MM-DD>] [--empty <list>]

  --tiles      folder with planet.json, map/z/x/y.pbf and height/z/x/y.webp. Its sizes.json,
               if there is one, gives the bytes that came over the wire for each file.
  --look       {"generation", "point": {"lat", "lon"}} and optionally the "view"
  --retrieved  when the tiles were fetched, such as 2026-01-31T09:00:00Z
  --date       day of the map data
  --empty      file that names further map tiles known to be empty, one map/z/x/y per line

Needs dwebp on the PATH. Prints what it took as JSON.`;

export type ExportOptions = { tiles: string; look: string; out: string; retrieved: string; date?: string; empty?: string };
/** Requests are those of a live look, with one for planet.json. Bytes are those of the files read for them. */
export type ExportStats = {
  requests: number; bytes: number; sketchRequests: number; sketchSeconds: number; readSeconds: number;
  /** Part of readSeconds spent on reading and expanding local files. */
  localReadSeconds: number;
  fileBytes: number; credits: Place['credits'];
};

const { bodyBytes, metadataBytes, tileBytes, expandedBytes, requestSeconds } = services.limits;
/** A gzip file of nothing: header, one empty block and trailer. */
const emptyGzip = 20;

/** Writes the place file, or throws and leaves nothing behind. An existing file is never replaced. */
export async function exportPlace({ tiles, look, out, retrieved, date, empty }: ExportOptions, pixels: PixelDecoder = dwebpPixels): Promise<ExportStats> {
  if (existsSync(out)) throw new Error(`${out} is there already`);
  const input = readJson(look, bodyBytes) as Look, local = openTiles(tiles, { retrieved, date, empty });
  const start = performance.now(), since = () => seconds(performance.now() - start);
  let sketchRequests = 0, sketchSeconds = 0;
  const place = await readPlace(input, local.read, {
    signal: new AbortController().signal,
    adapters: {
      shapes: decodeShapes, heights: (bytes, signal) => decodeHeights(bytes, signal, pixels),
      credits: { shapes: services.map.credit, heights: services.height.credit },
    },
    onSketch: () => {
      sketchRequests = local.count.requests;
      sketchSeconds = since();
    },
  });
  const readSeconds = since(), file = encodePlace(place);
  write(out, file);
  const { requests, bytes, milliseconds } = local.count;
  return { requests, bytes, sketchRequests, sketchSeconds, readSeconds, localReadSeconds: seconds(milliseconds), fileBytes: file.length, credits: place.credits };
}

/** Reads tiles from a folder. A missing file is a missing tile, and what that means is up to the place reader. */
function openTiles(folder: string, { retrieved, date, empty }: Pick<ExportOptions, 'retrieved' | 'date' | 'empty'>): { read: TileReader; count: { requests: number; bytes: number; milliseconds: number } } {
  const sizes = readSizes(join(folder, 'sizes.json')), listed = readList(empty);
  // A live look asks for planet.json first, so it counts like a tile.
  const count = { requests: 1, bytes: readFile(join(folder, 'planet.json'), metadataBytes).length, milliseconds: 0 };

  function readTile(tile: Tile): TileData {
    const isMap = tile.service === 'map', key = keyOf(tile), name = `${key}.${isMap ? 'pbf' : 'webp'}`, path = join(folder, name);
    count.requests++;
    let file: Uint8Array;
    try {
      file = readFile(path, isMap ? expandedBytes : tileBytes);
    } catch (error) {
      if (!isAbsent(error)) throw error;
      return { bytes: null, retrieved };
    }
    count.bytes += file.length;
    if (!isMap) return { bytes: file, retrieved };
    const isGzip = file[0] === 0x1f && file[1] === 0x8b, bytes = isGzip ? expand(file, path) : file;
    // A file without content can also be the rest of a failed download, so something else has to vouch for it.
    const isEmpty = isGzip && file.length === emptyGzip || sizes.get(name) === emptyGzip || listed.has(key);
    if (bytes.length === 0 && !isEmpty) throw new Error(`${path} is empty, and nothing says that the tile is`);
    if (bytes.length > 0 && isEmpty) throw new Error(`${path} holds data, but the tile is said to be empty`);
    return { bytes, retrieved, ...(isEmpty ? { empty: true } : {}), ...(date === undefined ? {} : { date }) };
  }

  return {
    count,
    read: async asked => {
      const start = performance.now();
      try {
        return asked.map(readTile);
      } finally {
        count.milliseconds += performance.now() - start;
      }
    },
  };
}

/** Bytes on the wire by file name. Without the file nothing is known about any of them. */
function readSizes(path: string): Map<string, unknown> {
  let sizes: unknown;
  try {
    sizes = readJson(path, expandedBytes);
  } catch (error) {
    if (isAbsent(error)) return new Map();
    throw error;
  }
  if (typeof sizes !== 'object' || sizes === null || Array.isArray(sizes)) throw new Error(`${path} is not a list of sizes`);
  return new Map(Object.entries(sizes));
}

function readList(path: string | undefined): Set<string> {
  if (path === undefined) return new Set();
  const keys = decode(readFile(path, expandedBytes)).split('\n').map(line => line.trim()).filter(line => line !== '');
  const wrong = keys.find(key => !/^map(\/\d{1,8}){3}$/.test(key));
  if (wrong !== undefined) throw new Error(`${path} has a line that is not map/z/x/y: ${wrong.slice(0, 40)}`);
  return new Set(keys);
}

/** The length at the end of a gzip file is only a claim, so the content has to match it. */
function expand(file: Uint8Array, path: string): Uint8Array {
  if (file.length > tileBytes) throw new Error(`${path} is larger than ${tileBytes} bytes`);
  let bytes: Uint8Array;
  try {
    bytes = gunzipSync(file, { maxOutputLength: expandedBytes });
  } catch (error) {
    throw new Error(`${path} cannot be expanded: ${(error as Error).message}`, { cause: error });
  }
  const claimed = new DataView(file.buffer, file.byteOffset + file.length - 4, 4).getUint32(0, true);
  if (bytes.length !== claimed) throw new Error(`${path} cannot be expanded: its length does not match`);
  return bytes;
}

/**
 * Pixels of a lossless WebP image that decodeHeights has checked. dwebp writes them unchanged.
 * It runs beside this process, which feeds and drains it, and is killed if it does not finish.
 */
export const dwebpPixels: PixelDecoder = async (bytes, signal) => {
  signal.throwIfAborted();
  const head = 'P7\nWIDTH 512\nHEIGHT 512\nDEPTH 4\nMAXVAL 255\nTUPLTYPE RGB_ALPHA\nENDHDR\n', size = head.length + 512 * 512 * 4;
  return new Promise((resolve, reject) => {
    let inputError: Error | undefined;
    const options = { encoding: 'buffer', maxBuffer: size, windowsHide: true, signal, timeout: requestSeconds * 1000, killSignal: 'SIGKILL' } as const;
    const child = execFile('dwebp', ['-pam', '-quiet', '-o', '-', '--', '-'], options, (error, stdout, stderr) => {
      const fail = (message: string, cause: Error | null = error) => reject(new Error(message, { cause }));
      // An abort only asks the child to end.
      if (error) child.kill('SIGKILL');
      if (signal.aborted) reject(signal.reason);
      // A string names a failure of this process, a number is the status of dwebp.
      else if (error && isAbsent(error)) fail('dwebp is needed to read heights, but it is not on the PATH');
      else if (typeof error?.code === 'string') fail(`dwebp failed: ${error.message}`);
      else if (error?.killed) fail(`dwebp failed: it did not finish within ${requestSeconds} seconds`);
      else if (error) fail(`dwebp failed with ${error.signal ?? `status ${error.code}`}: ${stderr.toString().trim().slice(0, 200)}`);
      else if (inputError) fail(`dwebp failed: ${inputError.message}`, inputError);
      else if (stdout.length !== size || stdout.toString('latin1', 0, head.length) !== head) fail('dwebp gave another kind of image');
      else resolve(stdout.subarray(head.length));
    });
    // There is no stdin if the process could not be started. A decoder that stops early breaks the pipe.
    child.stdin?.on('error', error => { inputError = error; });
    child.stdin?.end(bytes);
  });
};

/** Reads a whole file, but refuses a larger one before anything is allocated. */
function readFile(path: string, most: number): Uint8Array {
  const file = openSync(path, 'r');
  try {
    const stat = fstatSync(file);
    if (!stat.isFile()) throw new Error(`${path} is not a file`);
    if (stat.size > most) throw new Error(`${path} is larger than ${most} bytes`);
    const bytes = new Uint8Array(stat.size);
    for (let at = 0; at < bytes.length;) {
      const read = readSync(file, bytes, at, bytes.length - at, null);
      if (read === 0) throw new Error(`${path} got shorter while it was read`);
      at += read;
    }
    return bytes;
  } finally {
    closeSync(file);
  }
}

function readJson(path: string, most: number): unknown {
  const text = decode(readFile(path, most));
  try {
    return JSON.parse(text);
  } catch (error) {
    throw new Error(`${path} is not JSON`, { cause: error });
  }
}

/** Creates the file. What a failed write leaves behind is removed, but never a file of someone else. */
function write(path: string, bytes: Uint8Array): void {
  const file = openSync(path, 'wx');
  try {
    writeFileSync(file, bytes);
  } catch (error) {
    closeSync(file);
    rmSync(path, { force: true });
    throw error;
  }
  closeSync(file);
}

const decode = (bytes: Uint8Array) => new TextDecoder().decode(bytes);
const seconds = (milliseconds: number) => Math.round(milliseconds) / 1000;
const isAbsent = (error: unknown) => (error as NodeJS.ErrnoException).code === 'ENOENT';

function parse(args: string[]): ExportOptions {
  const text = { type: 'string' } as const;
  const { tiles, look, out, retrieved, ...rest } = parseArgs({ args, options: { tiles: text, look: text, out: text, retrieved: text, date: text, empty: text } }).values;
  if (!tiles || !look || !out || !retrieved) throw new Error('--tiles, --look, --out and --retrieved are needed');
  return { tiles, look, out, retrieved, ...rest };
}

async function main(args: string[]): Promise<void> {
  let options: ExportOptions;
  try {
    options = parse(args);
  } catch (error) {
    console.error(`earth-place: ${(error as Error).message}\n\n${usage}`);
    process.exitCode = 2;
    return;
  }
  try {
    console.log(JSON.stringify(await exportPlace(options)));
  } catch (error) {
    console.error(`earth-place: ${(error as Error).message}`);
    process.exitCode = 1;
  }
}

// Tests import this file. Node resolves links in its own name, but not in the argument.
if (process.argv[1] && existsSync(process.argv[1]) && realpathSync(process.argv[1]) === import.meta.filename) await main(process.argv.slice(2));
