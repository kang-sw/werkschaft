// Mean height of the land in each climate cell, from ETOPO 2022 and Natural Earth files on
// this disk. ETOPO has one sample per minute of arc and gives land and sea floor alike, so
// the coastlines say what is land. A height never does: land may lie at or below 0. Where
// the two disagree and a pixel of the open sea lies on land, its height counts as 0.
import { createHash } from 'node:crypto';
import { closeSync, openSync, readFileSync, readSync } from 'node:fs';
import { join } from 'node:path';
import { inflateRawSync, inflateSync } from 'node:zlib';
import type { CellHeights } from './earth-climate.ts';
import { centresInside, landRings, landShares, minutesAcross, minutesDown, sineSpan } from './earth-climate-land.ts';
import type { Ring } from './earth-climate-land.ts';
import { climateFormat } from './src/scenery/earth/climate.ts';

const { width, height } = climateFormat, cells = width * height, perCell = minutesAcross / width;

type Source = { path: string; sha256: string };
const heightSource: Source = {
  path: 'etopo-60s/ETOPO_2022_v1_60s_N90W180_surface.tif',
  sha256: '9d27d4b8ea8e76977e2988bca667d7c8fa68b927355feffcddd6b4875a7fd08e',
};
// Has the minor islands too. Their own file repeats them and would count their area twice.
const landSource: Source = { path: 'ne-land/ne_10m_land.zip', sha256: 'e547d749445eaa0964aba76738090ec88f5e63c4585122170f98c67a7ea922dc' };

// Cells of the CRU land without any Natural Earth land, by the step that gave their height.
// The SHA-256 is that of their numbers in rising order with commas between.
const fallbacks = {
  positive: { count: 52, sha256: '25e000cb7ffeeea99ef91e21421a23e1119b359897526f08dad03bb35781292f' },
  zero: { count: 135, sha256: '95b36ad498406a4cbe5cb5a381d34e6f68cab6c6db89e464ff541f6fe6946486' },
};

/** Mean elevation of the land in each cell. Throws if other cells than the known ones have no Natural Earth land. */
export function etopoHeights(folder: string): CellHeights {
  return async land => {
    const heights = etopoCells(folder, land);
    for (const step of ['positive', 'zero'] as const) {
      const found = heights[step], sha256 = createHash('sha256').update(found.join()).digest('hex'), known = fallbacks[step];
      if (found.length !== known.count || sha256 !== known.sha256) {
        throw new Error(`${found.length} cells with SHA-256 ${sha256} take the fallback "${step}", not ${known.count} with ${known.sha256} (cell: latitude, longitude of the centre):\n${found.map(cell => `${cell}: ${centreOf(cell)}`).join('\n')}`);
      }
    }
    return heights.means;
  };
}

const centreOf = (cell: number) => `${(Math.floor(cell / width) + 0.5) / 2 - 90}, ${(cell % width + 0.5) / 2 - 180}`;

/** Values per cell of the table, and the wanted cells that no polygon reaches, by where their height is from. */
export type LandHeights = {
  /** Mean height in m, NaN if the cell is not wanted. */
  means: Float64Array;
  /** The part of the cell that is land by the polygons. */
  shares: Float64Array;
  /** Cells with the mean of their samples above 0, and cells at 0 as they have none. */
  positive: number[]; zero: number[];
};

export function etopoCells(folder: string, wanted: Uint8Array): LandHeights {
  return withSources(folder, (rings, rows) => landHeights(wanted, rings, rows, inlandBelowZero(rings, rows)));
}

/** Checks and opens the input files for as long as use runs. */
export function withSources<T>(folder: string, use: (rings: Ring[], rows: HeightRows) => T): T {
  const archive = readFileSync(join(folder, landSource.path));
  checkSum(createHash('sha256').update(archive).digest('hex'), landSource);
  const rings = landRings(shapesOf(archive)), file = openSync(join(folder, heightSource.path), 'r');
  try {
    checkFile(file, heightSource);
    return use(rings, heightRows(file));
  } finally {
    closeSync(file);
  }
}

/** Gives whole pixel rows from the north, each from west to east. A read begins at a multiple of rowsPerRead and is no longer than that. */
export type HeightRows = { rowsPerRead: number; read(first: number, end: number): Float32Array };

/**
 * One bit per pixel, lowest first, for heights below 0 that are not the sea. The sea is every
 * pixel below 0 with its centre off the coast, and all that a path from there reaches over
 * pixels below 0, side by side, also across 180 W. A hole in the land is no sea: the only
 * one is the Caspian. Seas behind a strait narrower than a pixel need no path.
 */
export function inlandBelowZero(rings: readonly Ring[], rows: HeightRows): Uint8Array {
  const below = new Uint8Array(minutesAcross * minutesDown / 8), holes = rings.filter(ring => ring.isHole), open: number[] = [];
  for (let first = 0; first < minutesDown; first += rows.rowsPerRead) {
    const end = Math.min(first + rows.rowsPerRead, minutesDown), offset = first * minutesAcross;
    const heights = rows.read(first, end), ashore = centresInside(rings, first, end), inHole = centresInside(holes, first, end);
    for (let i = 0, wasSea = false; i < heights.length; i++) {
      const isBelow = heights[i]! < 0, isSea = isBelow && !ashore[i] && !inHole[i];
      if (isBelow) below[offset + i >> 3]! |= 1 << (offset + i & 7);
      // The first pixel of a run is enough to reach the others.
      if (isSea && (!wasSea || i % minutesAcross === 0)) open.push(offset + i);
      wasSea = isSea;
    }
  }
  // Takes the sea out run by run. Every run looks for others in the rows beside it.
  while (open.length > 0) {
    const pixel = open.pop()!;
    if (!hasBit(below, pixel)) continue;
    const row = Math.floor(pixel / minutesAcross), column = pixel % minutesAcross;
    let west = column, east = column + 1; // may pass the ends of the row
    while (west > column - minutesAcross + 1 && hasBit(below, pixelAt(row, west - 1))) west--;
    while (east < west + minutesAcross && hasBit(below, pixelAt(row, east))) east++;
    for (let x = west; x < east; x++) below[pixelAt(row, x) >> 3]! &= ~(1 << (pixelAt(row, x) & 7));
    for (const beside of [row - 1, row + 1]) {
      if (beside < 0 || beside >= minutesDown) continue;
      for (let x = west, wasBelow = false; x < east; x++) {
        const isBelow = hasBit(below, pixelAt(beside, x));
        if (isBelow && !wasBelow) open.push(pixelAt(beside, x));
        wasBelow = isBelow;
      }
    }
  }
  return below;
}

const hasBit = (bits: Uint8Array, at: number) => (bits[at >> 3]! >> (at & 7) & 1) === 1;
const pixelAt = (row: number, column: number) => row * minutesAcross + (column + minutesAcross) % minutesAcross;

/** Weighs each pixel by its land area. A height below 0 counts as 0 unless its bit is set in inland. */
export function landHeights(wanted: Uint8Array, rings: readonly Ring[], rows: HeightRows, inland: Uint8Array): LandHeights {
  const means = new Float64Array(cells).fill(NaN), shares = new Float64Array(cells), positive: number[] = [], zero: number[] = [];
  const sums = new Float64Array(cells), areas = new Float64Array(cells), highSums = new Float64Array(cells), highAreas = new Float64Array(cells);
  for (let first = 0; first < minutesDown; first += rows.rowsPerRead) {
    const end = Math.min(first + rows.rowsPerRead, minutesDown);
    if (!wanted.subarray(cellAt(end - 1, 0), cellAt(first, 0) + width).includes(1)) continue;
    const land = landShares(rings, first, end), heights = rows.read(first, end);
    for (let row = first, at = 0; row < end; row++) {
      const whole = sineSpan(row, row + 1);
      for (let column = 0; column < minutesAcross; column++, at++) {
        const cell = cellAt(row, column), sample = heights[at]!, area = land[at]! * whole;
        if (!wanted[cell]) continue;
        if (sample > 0) {
          highSums[cell]! += sample * whole;
          highAreas[cell]! += whole;
        }
        if (area === 0) continue;
        if (sample > 0 || hasBit(inland, pixelAt(row, column))) sums[cell]! += sample * area;
        areas[cell]! += area;
      }
    }
  }
  for (let cell = 0; cell < cells; cell++) {
    if (!wanted[cell]) continue;
    const top = (height - 1 - Math.floor(cell / width)) * perCell;
    shares[cell] = areas[cell]! / (perCell * sineSpan(top, top + perCell));
    if (areas[cell]! > 0) means[cell] = sums[cell]! / areas[cell]!;
    else if (highAreas[cell]! > 0) means[cell] = highSums[cell]! / highAreas[cell]!, positive.push(cell);
    else means[cell] = 0, zero.push(cell);
  }
  return { means, shares, positive, zero };
}

const cellAt = (row: number, column: number) => (height - 1 - Math.floor(row / perCell)) * width + Math.floor(column / perCell);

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

/** The only .shp file in a ZIP archive. */
function shapesOf(archive: Buffer): Buffer {
  const end = archive.lastIndexOf('PK\x05\x06', undefined, 'latin1'), entries = archive.readUInt16LE(end + 10);
  for (let i = 0, at = archive.readUInt32LE(end + 16); i < entries; i++) {
    const nameEnd = at + 46 + archive.readUInt16LE(at + 28);
    if (archive.toString('latin1', at + 46, nameEnd).endsWith('.shp')) {
      const local = archive.readUInt32LE(at + 42), start = local + 30 + archive.readUInt16LE(local + 26) + archive.readUInt16LE(local + 28);
      return inflateRawSync(archive.subarray(start, start + archive.readUInt32LE(at + 20)), { maxOutputLength: archive.readUInt32LE(at + 24) });
    }
    at = nameEnd + archive.readUInt16LE(at + 30) + archive.readUInt16LE(at + 32);
  }
  throw new Error('no .shp file in the archive');
}

/** Reads the file in parts, as it is large. */
function checkFile(file: number, source: Source): void {
  const hash = createHash('sha256'), part = Buffer.alloc(1 << 22);
  for (let at = 0, length; (length = readSync(file, part, 0, part.length, at)) > 0; at += length) hash.update(part.subarray(0, length));
  checkSum(hash.digest('hex'), source);
}

function checkSum(sha256: string, source: Source): void {
  if (sha256 !== source.sha256) throw new Error(`${source.path} has SHA-256 ${sha256}, not ${source.sha256}`);
}
