import { climateFormat } from './climate.ts';

// Little endian: magic, version, width, height, land cells, first and last year
// as uint32, one bit per cell that is set on land (lowest bit first), then the
// columns, and the CRC-32 of all that as uint32. Nothing follows.
//
// Cells run from 180 degrees west eastwards and from the south pole northwards:
// cell = row * width + column. The columns are 12 temperatures, 12 precipitation
// totals and the mean elevation, each with one byte per land cell in that order.
// A byte is the difference from what its neighbours suggest, modulo 256.
const magic = 0x54434557; // 'WECT'
const headerBytes = 28;
const { version, width, height, columns } = climateFormat;
const cells = width * height;
const maskBytes = cells / 8;
const rainColumn = 12, heightColumn = 24;

/**
 * What one byte means. Temperature and elevation are low + step * byte. A
 * precipitation total is (byte / root) squared, so that it is finest where little falls.
 */
export const climateScale = {
  t: { low: -65, step: 0.5 }, // °C, to 62.5, off by at most 0.25
  rain: { root: 5 }, // mm, to 2601, off by at most 0.01 + 0.2 * the square root of the total
  height: { low: -400, step: 25 }, // m, to 5975, off by at most 12.5
} as const;

/** Means over whole years, one value per cell in the order of the file and NaN on cells without land. */
export type ClimateCells = {
  from: number; to: number;
  /** January first, °C at the mean elevation of the cell. */
  t: readonly Float64Array[];
  /** January first, mm in a month. */
  rain: readonly Float64Array[];
  /** Mean elevation, m. */
  height: Float64Array;
};

export type ClimateGrid = {
  /** First and last year of the means. */
  from: number; to: number;
  /** Number of land cells. */
  count: number;
  /**
   * Number of a cell among the land cells, or -1 if it has no values. Indexed by
   * row * 720 + column: row 0 has its centre at 89.75 S, column 0 at 179.75 W.
   */
  offsets: Int32Array;
  /** Month 0 is January. °C at the mean elevation of the cell. */
  temperature(offset: number, month: number): number;
  /** Month 0 is January. mm in that month. */
  rain(offset: number, month: number): number;
  /** Mean elevation of the cell in m. */
  height(offset: number): number;
};

/** Throws on a value that the scale cannot hold, and on a cell that has only some of its values. */
export function encodeClimateGrid({ from, to, t, rain, height: heights }: ClimateCells): Uint8Array {
  if (t.length !== 12 || rain.length !== 12) fail('not twelve months');
  checkYears(from, to);
  const source = [...t, ...rain, heights], mask = new Uint8Array(maskBytes), land: number[] = [];
  if (source.some(column => column.length !== cells)) fail('a column does not fill the grid');
  for (let cell = 0; cell < cells; cell++) {
    const known = source.reduce((n, column) => n + (Number.isNaN(column[cell]!) ? 0 : 1), 0);
    if (known === 0) continue;
    if (known !== columns) fail(`cell ${cell} has ${known} of ${columns} values`);
    mask[cell >> 3]! |= 1 << (cell & 7);
    land.push(cell);
  }
  const count = land.length;
  if (count === 0) fail('no land');

  const values = new Uint8Array(columns * count);
  source.forEach((column, k) => land.forEach((cell, i) => { values[k * count + i] = quantize(column[cell]!, k, cell); }));

  const bytes = new Uint8Array(sizeOf(count)), data = new DataView(bytes.buffer);
  [magic, version, width, height, count, from, to].forEach((word, i) => data.setUint32(i * 4, word, true));
  bytes.set(mask, headerBytes);
  const packed = bytes.subarray(headerBytes + maskBytes, bytes.length - 4);
  eachValue(values, numberCells(mask).offsets, count, (at, suggested) => { packed[at] = values[at]! - suggested; });
  data.setUint32(bytes.length - 4, crc32(bytes.subarray(0, bytes.length - 4)), true);
  return bytes;
}

/** Reads the expanded file. Throws unless every byte is as it was written. */
export function decodeClimateGrid(bytes: Uint8Array): ClimateGrid {
  return climateGrid(unpackClimateGrid(bytes));
}

type UnpackedClimateGrid = Pick<ClimateGrid, 'from' | 'to' | 'count' | 'offsets'> & { values: Uint8Array };

function unpackClimateGrid(bytes: Uint8Array): UnpackedClimateGrid {
  if (bytes.length < headerBytes) fail('cut short');
  const data = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength), word = (i: number) => data.getUint32(i * 4, true);
  if (word(0) !== magic) fail('not a climate table');
  if (word(1) !== version) fail('version is not supported');
  if (word(2) !== width || word(3) !== height) fail('another grid');
  const count = word(4), from = word(5), to = word(6);
  if (count === 0 || count > cells) fail('number of land cells is out of range');
  if (bytes.length !== sizeOf(count)) fail('length does not match');
  if (data.getUint32(bytes.length - 4, true) !== crc32(bytes.subarray(0, bytes.length - 4))) fail('checksum does not match');
  checkYears(from, to);
  const { offsets, land } = numberCells(bytes.subarray(headerBytes, headerBytes + maskBytes));
  if (land !== count) fail('mask does not match the number of land cells');

  const packed = bytes.subarray(headerBytes + maskBytes, bytes.length - 4), values = new Uint8Array(packed.length);
  eachValue(values, offsets, count, (at, suggested) => { values[at] = packed[at]! + suggested; });

  return { from, to, count, offsets, values };
}

function climateGrid({ from, to, count, offsets, values }: UnpackedClimateGrid): ClimateGrid {
  const value = (offset: number, column: number) => {
    if (!Number.isInteger(offset) || offset < 0 || offset >= count) throw new RangeError(`climate table: no land cell ${offset}`);
    return values[column * count + offset]!;
  };
  const { t, rain, height: elevation } = climateScale;
  return {
    from, to, count, offsets,
    temperature: (offset, month) => t.low + t.step * value(offset, checkMonth(month)),
    rain: (offset, month) => (value(offset, rainColumn + checkMonth(month)) / rain.root) ** 2,
    height: offset => elevation.low + elevation.step * value(offset, heightColumn),
  };
}

const sizeOf = (count: number) => headerBytes + maskBytes + columns * count + 4;

function numberCells(mask: Uint8Array): { offsets: Int32Array; land: number } {
  const offsets = new Int32Array(cells).fill(-1);
  let land = 0;
  for (let cell = 0; cell < cells; cell++) if (mask[cell >> 3]! >> (cell & 7) & 1) offsets[cell] = land++;
  return { offsets, land };
}

/**
 * Visits all values in the order of the file, each with what the values before it
 * suggest: the change since last month that a neighbouring cell shows or, in the
 * first column of a kind, the neighbours themselves. Neighbours lie west and south.
 */
function eachValue(values: Uint8Array, offsets: Int32Array, count: number, visit: (at: number, suggested: number) => void): void {
  for (let k = 0; k < columns; k++) {
    const start = k * count, hasMonthBefore = k % 12 > 0;
    for (let cell = 0; cell < cells; cell++) {
      const offset = offsets[cell]!;
      if (offset < 0) continue;
      const west = cell % width > 0 ? offsets[cell - 1]! : -1, south = cell >= width ? offsets[cell - width]! : -1;
      const at = start + offset, beside = west < 0 ? south : west, next = start + beside;
      let suggested = 128;
      if (hasMonthBefore) suggested = values[at - count]! + (beside < 0 ? 0 : values[next]! - values[next - count]!);
      else if (west >= 0 && south >= 0) suggested = values[start + west]! + values[start + south]! >> 1;
      else if (beside >= 0) suggested = values[next]!;
      visit(at, suggested);
    }
  }
}

function quantize(value: number, column: number, cell: number): number {
  const { t, rain, height: elevation } = climateScale;
  let byte: number;
  if (column < rainColumn) byte = Math.round((value - t.low) / t.step);
  else if (column < heightColumn) byte = Math.round(Math.sqrt(value) * rain.root);
  else byte = Math.round((value - elevation.low) / elevation.step);
  // The root of a negative total is not a number and fails here too.
  if (!(byte >= 0 && byte <= 255)) fail(`${value} in column ${column} of cell ${cell} is out of range`);
  return byte;
}

function checkYears(from: number, to: number): void {
  if (!Number.isInteger(from) || !Number.isInteger(to) || from < 1901 || to < from || to > 2100) fail('years are out of range');
}

function checkMonth(month: number): number {
  if (!Number.isInteger(month) || month < 0 || month > 11) throw new RangeError(`climate table: no month ${month}`);
  return month;
}

const crcTable = Uint32Array.from({ length: 256 }, (_, byte) => {
  for (let bit = 0; bit < 8; bit++) byte = byte & 1 ? byte >>> 1 ^ 0xedb88320 : byte >>> 1;
  return byte;
});

/** The checksum of gzip and PNG files. */
function crc32(bytes: Uint8Array): number {
  let crc = 0xffffffff;
  for (let i = 0; i < bytes.length; i++) crc = crcTable[(crc ^ bytes[i]!) & 255]! ^ crc >>> 8;
  return (crc ^ 0xffffffff) >>> 0;
}

function fail(message: string): never {
  throw new Error(`climate table: ${message}`);
}
