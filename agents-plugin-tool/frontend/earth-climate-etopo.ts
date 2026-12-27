// Mean height of climate cells from the ETOPO 2022 file on this disk. It has one sample per
// minute of arc and gives land and sea floor alike, so a sample below 0 counts as sea at 0.
import { createHash } from 'node:crypto';
import { closeSync, openSync, readSync } from 'node:fs';
import { join } from 'node:path';
import { inflateSync } from 'node:zlib';
import { climateFormat } from './src/scenery/earth/climate.ts';

// Pixel columns run from 180 W eastwards, rows from 90 N southwards.
export const minutesAcross = 21600, minutesDown = 10800;
const { width, height } = climateFormat, perCell = minutesAcross / width;

/** A file under the input folder that may only have the one known content. */
export type Source = { path: string; sha256: string };
const heightSource: Source = {
  path: 'etopo-60s/ETOPO_2022_v1_60s_N90W180_surface.tif',
  sha256: '9d27d4b8ea8e76977e2988bca667d7c8fa68b927355feffcddd6b4875a7fd08e',
};

/** Mean height in m of each of the wanted cells, in their order. */
export function etopoHeights(folder: string, wanted: readonly number[]): Float64Array {
  const file = openSync(join(folder, heightSource.path), 'r');
  try {
    checkFile(file, heightSource);
    return meansAboveSea(wanted, heightRows(file));
  } finally {
    closeSync(file);
  }
}

/** Gives whole pixel rows from the north, each from west to east. A read begins at a multiple of rowsPerRead and is no longer than that. */
export type HeightRows = { rowsPerRead: number; read(first: number, end: number): Float32Array };

/** The plain mean of all pixels in each wanted cell, with those below 0 as 0. Holds one read at a time. */
export function meansAboveSea(wanted: readonly number[], rows: HeightRows): Float64Array {
  const sums = new Float64Array(wanted.length), topOf = (cell: number) => (height - 1 - Math.floor(cell / width)) * perCell;
  for (let first = 0; first < minutesDown; first += rows.rowsPerRead) {
    const end = Math.min(first + rows.rowsPerRead, minutesDown);
    if (!wanted.some(cell => topOf(cell) < end && topOf(cell) + perCell > first)) continue;
    const heights = rows.read(first, end);
    wanted.forEach((cell, i) => {
      const top = topOf(cell), west = cell % width * perCell;
      for (let row = Math.max(top, first); row < Math.min(top + perCell, end); row++) {
        const start = (row - first) * minutesAcross + west;
        for (let at = start; at < start + perCell; at++) sums[i]! += Math.max(0, heights[at]!);
      }
    });
  }
  return sums.map(sum => sum / perCell ** 2);
}

const side = 256, tilesAcross = Math.ceil(minutesAcross / side), tilesDown = Math.ceil(minutesDown / side);

/** Reads the heights of the ETOPO file, a TIFF of deflated tiles. Throws on a pixel without data. */
function heightRows(file: number): HeightRows {
  const fields = fieldsOf(file), offsets = fields.get(324), lengths = fields.get(325);
  // Width, height, bits, compression, samples per pixel, predictor, tile width and height, floating point.
  const expected = [[256, minutesAcross], [257, minutesDown], [258, 32], [259, 8], [277, 1], [317, 3], [322, side], [323, side], [339, 3]] as const;
  for (const [tag, value] of expected) if (fields.get(tag)?.[0] !== value) throw new Error(`TIFF field ${tag} is ${fields.get(tag)}, not ${value}`);
  if (offsets?.length !== tilesAcross * tilesDown || lengths?.length !== offsets.length) throw new Error('the TIFF has another number of tiles');
  return {
    rowsPerRead: side,
    read(first, end) {
      const rows = new Float32Array((end - first) * minutesAcross);
      for (let x = 0; x < tilesAcross; x++) {
        const tile = first / side * tilesAcross + x, from = x * side, count = Math.min(side, minutesAcross - from);
        const samples = tileHeights(readAt(file, offsets[tile]!, lengths[tile]!));
        for (let row = 0; row < end - first; row++) rows.set(samples.subarray(row * side, row * side + count), row * minutesAcross + from);
      }
      if (rows.some(value => !(value > -12000 && value < 9000))) throw new Error(`a pixel in the rows from ${first} to ${end} has no height`);
      return rows;
    },
  };
}

/**
 * The samples of one compressed tile. Each row holds the highest bytes of all its samples,
 * then the next lower ones and so on, and every byte is the difference from the one before.
 */
export function tileHeights(packed: Uint8Array): Float32Array {
  const rowBytes = side * 4, bytes = inflateSync(packed, { maxOutputLength: side * rowBytes }), samples = new DataView(new ArrayBuffer(side * rowBytes));
  if (bytes.length !== side * rowBytes) throw new Error(`a height tile expands to ${bytes.length} bytes`);
  const heights = new Float32Array(side * side);
  for (let row = 0; row < side; row++) {
    const start = row * rowBytes;
    for (let i = 1; i < rowBytes; i++) bytes[start + i]! += bytes[start + i - 1]!;
    for (let i = 0; i < side; i++) {
      for (let plane = 0; plane < 4; plane++) samples.setUint8(plane, bytes[start + plane * side + i]!);
      heights[row * side + i] = samples.getFloat32(0);
    }
  }
  return heights;
}

/** The whole numbers in the first directory of a little endian TIFF, by tag. */
function fieldsOf(file: number): Map<number, number[]> {
  const header = readAt(file, 0, 8), start = header.readUInt32LE(4), fields = new Map<number, number[]>();
  if (header.readUInt32LE(0) !== 0x002a4949) throw new Error('not a little endian TIFF');
  const count = readAt(file, start, 2).readUInt16LE(), entries = readAt(file, start + 2, count * 12);
  for (let at = 0; at < entries.length; at += 12) {
    const size = { 3: 2, 4: 4 }[entries.readUInt16LE(at + 2)], bytes = entries.readUInt32LE(at + 4) * (size ?? 0);
    if (!size) continue;
    const values = bytes <= 4 ? entries.subarray(at + 8, at + 8 + bytes) : readAt(file, entries.readUInt32LE(at + 8), bytes);
    fields.set(entries.readUInt16LE(at), Array.from({ length: bytes / size }, (_, i) => values.readUIntLE(i * size, size)));
  }
  return fields;
}

function readAt(file: number, offset: number, length: number): Buffer {
  const bytes = Buffer.alloc(length);
  if (readSync(file, bytes, 0, length, offset) !== length) throw new Error(`the file ends before byte ${offset + length}`);
  return bytes;
}

/** Reads the file in parts, as it is large. */
function checkFile(file: number, source: Source): void {
  const hash = createHash('sha256'), part = Buffer.alloc(1 << 22);
  for (let at = 0, length; (length = readSync(file, part, 0, part.length, at)) > 0; at += length) hash.update(part.subarray(0, length));
  checkSum(hash.digest('hex'), source);
}

export function checkSum(sha256: string, source: Source): void {
  if (sha256 !== source.sha256) throw new Error(`${source.path} has SHA-256 ${sha256}, not ${source.sha256}`);
}
