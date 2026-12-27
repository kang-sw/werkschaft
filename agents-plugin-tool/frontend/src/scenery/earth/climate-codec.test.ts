import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { crc32, gzipSync } from 'node:zlib';
import { buildClimate, mapterhornHeights, meanHeights, monthlyMeans } from '../../../earth-climate.ts';
import { climateScale, decodeClimateGrid, encodeClimateGrid } from './climate-codec.ts';
import type { ClimateCells } from './climate-codec.ts';
import { climateFormat } from './climate.ts';

const { width, height, columns } = climateFormat, cells = width * height;
const cellAt = (row: number, column: number) => row * width + column;
// Both poles, both sides of the date line, an island and a block with neighbours on every side.
const land = [cellAt(0, 0), cellAt(0, 719), cellAt(359, 0), cellAt(359, 719), cellAt(200, 0), cellAt(200, 719), cellAt(90, 300)];
for (let row = 240; row < 260; row++) for (let column = 100; column < 130; column++) if ((row + column) % 7 > 0) land.push(cellAt(row, column));
land.sort((a, b) => a - b);

const column = (value: (cell: number, i: number) => number) => {
  const values = new Float64Array(cells).fill(NaN);
  land.forEach((cell, i) => { values[cell] = value(cell, i); });
  return values;
};
const wave = (cell: number, month: number) => Math.sin(cell * 0.7 + month) ** 2; // 0 to 1, rough between neighbours
const months = Array.from({ length: 12 }, (_, month) => month);
const sample = (): ClimateCells => ({
  from: 1991, to: 2020,
  t: months.map(month => column(cell => -65 + 127.5 * wave(cell, month))),
  rain: months.map(month => column(cell => 2601 * wave(cell, month + 20) ** 4)),
  height: column((cell, i) => i === 0 ? -400 : i === 1 ? 5975 : -30 + 3000 * wave(cell, 40)),
});

test('a climate table gives every value back within its step', () => {
  const source = sample(), file = encodeClimateGrid(source), shifted = new Uint8Array(file.length + 3);
  shifted.set(file, 3);
  const grid = decodeClimateGrid(shifted.subarray(3));
  assert.deepEqual([grid.from, grid.to, grid.count, grid.offsets.length], [1991, 2020, land.length, cells]);
  assert.deepEqual([...grid.offsets.keys()].filter(cell => grid.offsets[cell]! >= 0), land);
  land.forEach((cell, i) => {
    assert.equal(grid.offsets[cell], i);
    for (const month of months) {
      assert.ok(Math.abs(grid.temperature(i, month) - source.t[month]![cell]!) <= climateScale.t.step / 2 + 1e-9);
      const rain = source.rain[month]![cell]!;
      assert.ok(Math.abs(grid.rain(i, month) - rain) <= 0.01 + 0.2 * Math.sqrt(rain) + 1e-9);
    }
    assert.ok(Math.abs(grid.height(i) - source.height[cell]!) <= climateScale.height.step / 2 + 1e-9);
  });
  assert.deepEqual([grid.height(0), grid.height(1)], [-400, 5975]);
  for (const offset of [-1, land.length, 0.5, NaN]) assert.throws(() => grid.height(offset), RangeError);
  for (const month of [-1, 12, 0.5]) {
    assert.throws(() => grid.temperature(0, month), RangeError);
    assert.throws(() => grid.rain(0, month), RangeError);
  }
});

test('a climate table refuses values it cannot hold and cells with gaps', () => {
  const cell = land[3]!, sea = cellAt(100, 5);
  const encode = (change: (source: ClimateCells) => void) => () => {
    const source = sample();
    change(source);
    return encodeClimateGrid(source);
  };
  for (const value of [-65.3, 62.8, Infinity]) assert.throws(encode(({ t }) => { t[4]![cell] = value; }), /out of range/, String(value));
  for (const value of [-0.1, 2612, Infinity]) assert.throws(encode(({ rain }) => { rain[4]![cell] = value; }), /out of range/, String(value));
  for (const value of [-413, 5988]) assert.throws(encode(source => { source.height[cell] = value; }), /out of range/, String(value));
  assert.throws(encode(source => { source.height[cell] = NaN; }), /24 of 25 values/);
  assert.throws(encode(({ rain }) => { rain[0]![sea] = 0; }), /1 of 25 values/);
  assert.throws(encode(source => { source.t = source.t.slice(1); }), /twelve months/);
  assert.throws(encode(source => { source.height = new Float64Array(4); }), /fill the grid/);
  assert.throws(encode(source => { source.to = 1990; }), /years/);
  assert.throws(encode(source => [...source.t, ...source.rain, source.height].forEach(values => values.fill(NaN))), /no land/);
});

test('a damaged climate table is refused', () => {
  const file = encodeClimateGrid(sample()), crcAt = file.length - 4, headerBytes = 28;
  const damaged = (change: (bytes: Buffer) => void, seal = false) => () => {
    const bytes = Buffer.from(file);
    change(bytes);
    if (seal) bytes.writeUInt32LE(crc32(bytes.subarray(0, crcAt)), crcAt);
    return decodeClimateGrid(bytes);
  };
  assert.equal(Buffer.from(file).readUInt32LE(crcAt), crc32(file.subarray(0, crcAt)));
  for (let at = 0; at < file.length; at = at < headerBytes ? at + 1 : at + 997) {
    for (const bit of [0, 7]) assert.throws(damaged(bytes => { bytes[at]! ^= 1 << bit; }), /^Error: climate table:/, `byte ${at}, bit ${bit}`);
  }
  assert.throws(damaged(bytes => { bytes[crcAt - 1]! ^= 1; }), /checksum/);
  assert.throws(damaged(bytes => { bytes[crcAt + 3]! ^= 1; }), /checksum/);
  for (const length of [0, headerBytes - 1, headerBytes, crcAt, file.length - 1]) assert.throws(() => decodeClimateGrid(file.subarray(0, length)), /cut short|length/, String(length));
  assert.throws(() => decodeClimateGrid(new Uint8Array([...file, 0])), /length/);

  // With a checksum that fits, the other checks have to find it.
  const word = (i: number, value: number) => damaged(bytes => { bytes.writeUInt32LE(value, i * 4); }, true);
  assert.throws(word(0, 0), /not a climate table/);
  assert.throws(word(1, 2), /version/);
  assert.throws(word(2, 360), /another grid/);
  assert.throws(word(3, 720), /another grid/);
  assert.throws(word(4, 0), /number of land cells/);
  assert.throws(word(4, cells + 1), /number of land cells/);
  assert.throws(word(4, land.length + 1), /length/);
  assert.throws(word(5, 2021), /years/);
  assert.throws(damaged(bytes => { bytes[headerBytes + (cellAt(100, 8) >> 3)] = 1; }, true), /mask/);
  assert.equal(file.length, headerBytes + cells / 8 + columns * land.length + 4);
});

const field = (value: number) => String(value).padStart(8);
/** One month of text. All cells are missing except those given. */
function monthText(values: Record<number, number>): Buffer {
  const text = Buffer.from(`${field(-999).repeat(width)}\n`.repeat(height));
  for (const [cell, value] of Object.entries(values)) text.write(field(value), Number(cell) * 8 + Math.floor(Number(cell) / width));
  return text;
}

test('monthly means run over the years and keep zero apart from missing', () => {
  const first = cellAt(0, 0), last = cellAt(359, 719), next = cellAt(1, 0);
  const texts = Array.from({ length: 24 }, (_, i) => monthText({ [first]: i, [last]: -10 * i, [next]: 0 }));
  const means = monthlyMeans(texts);
  assert.equal(means.length, 12);
  means.forEach((mean, month) => {
    assert.equal(mean[first], (month + month + 12) / 20);
    assert.equal(mean[last], -(month + month + 12) / 2);
    assert.equal(mean[next], 0);
    assert.ok(Number.isNaN(mean[1]));
  });
  assert.throws(() => monthlyMeans(texts.slice(1)), /23 months are not whole years/);
  assert.throws(() => monthlyMeans([]), /whole years/);
  assert.throws(() => monthlyMeans([...texts.slice(1), monthText({ [first]: 1, [last]: 1 })]), /cell 720 has no value in 1 of 24 months/);
});

test('damaged monthly text is refused', () => {
  for (const wrong of ['        ', '       -', '     1 2', '     1.5', '    1-99', '\n      1']) {
    const text = monthText({});
    text.write(wrong, 16);
    assert.throws(() => monthlyMeans([text]), /no number at byte 16/, JSON.stringify(wrong));
  }
  const joined = monthText({});
  joined[width * 8] = 0x20;
  assert.throws(() => monthlyMeans([joined]), /no end of line at byte 5760/);
  assert.throws(() => monthlyMeans([monthText({}).subarray(1)]), /a month has/);
});

test('cut or short input files stop the build', async t => {
  const folder = mkdtempSync(join(tmpdir(), 'earth-climate-')), path = join(folder, 'cru_ts4.09.2011.2020.tmp.dat.gz');
  t.after(() => rmSync(folder, { recursive: true, force: true }));
  const build = () => buildClimate(folder, async () => assert.fail('heights were read'), [2011]), whole = gzipSync(monthText({ 0: 1 }));
  await assert.rejects(build(), /tmp\.dat\.gz cannot be read: ENOENT/);
  writeFileSync(path, whole.subarray(0, whole.length - 20));
  await assert.rejects(build(), /tmp\.dat\.gz cannot be read: unexpected end of file/);
  writeFileSync(path, whole);
  await assert.rejects(build(), /tmp\.dat\.gz expands to 2073960 bytes/);
});

const side = 512, across = 8 * side, noData = -32768;
const latitudeOf = (sampleRow: number) => Math.atan(Math.sinh(Math.PI * (1 - 2 * sampleRow / across))) * 180 / Math.PI;
const sampleRowOf = (latitude: number) => (1 - Math.asinh(Math.tan(latitude * Math.PI / 180)) / Math.PI) / 2 * across;
/** Mean heights of a world whose samples come from their column and row on the whole map. */
function heightsOf(wanted: number[], value: (column: number, row: number) => number): Promise<Float64Array> {
  const mask = new Uint8Array(cells);
  for (const cell of wanted) mask[cell] = 1;
  return meanHeights(mask, async (x, y) => ({ samples: Float32Array.from({ length: side * side }, (_, i) => value(x * side + i % side, y * side + Math.floor(i / side))), width: side, height: side, noData }));
}

test('mean heights weigh samples by the area of the cell they cover', async () => {
  const wanted = [cellAt(60, 0), cellAt(180, 719), cellAt(347, 300), cellAt(275, 613)];
  const slope = (column: number, row: number) => column / 4 + row - 1500, heights = await heightsOf(wanted, slope);
  for (const cell of wanted) {
    // The same mean from a fine lattice over the cell, weighted by the cosine of the latitude.
    const steps = 1500, west = cell % width, south = Math.floor(cell / width) / 2 - 90;
    let across0 = 0, down = 0, weights = 0;
    for (let i = 0; i < steps; i++) {
      const part = (i + 0.5) / steps, latitude = south + part / 2, weight = Math.cos(latitude * Math.PI / 180);
      across0 += Math.floor((west + part) / width * across) / steps;
      down += Math.floor(sampleRowOf(latitude)) * weight;
      weights += weight;
    }
    const expected = across0 / 4 + down / weights - 1500;
    assert.ok(Math.abs(heights[cell]! - expected) < 0.02, `cell ${cell}: ${heights[cell]} is not ${expected}`);
  }
  assert.equal(heights.filter(value => !Number.isNaN(value)).length, wanted.length);
});

test('samples without data are left out of a mean height, and a cell with no others is an error', async () => {
  const cell = cellAt(200, 400), sea = cellAt(200, 401), top = Math.floor(sampleRowOf(10.5)) + 2;
  assert.ok(latitudeOf(top) < 10.5 && latitudeOf(top) > 10);
  const partly = await heightsOf([cell], (_, row) => row < top ? noData : -7);
  assert.ok(Math.abs(partly[cell]! + 7) < 1e-9);
  const zero = await heightsOf([cell], () => 0);
  assert.equal(zero[cell], 0);
  const gone = (column: number) => column >= Math.floor(400 / width * across) ? noData : 50;
  await assert.rejects(heightsOf([cell, sea], gone), new RegExp(`2 land cells have no height: ${cell}, ${sea}`));
  await assert.rejects(heightsOf([cellAt(5, 5)], () => 0), /1 land cells have no height/);
});

test('a mean height is that of the land, and 0 only where nothing else is known', async () => {
  const cell = cellAt(200, 400), next = cellAt(200, 401);
  // The cell begins 5/9 into this column, so 4/9 of the sample lie in it.
  const first = Math.floor(400 / width * across), part = 4 / 9;
  const heights = (others: number) => heightsOf([cell, next], column => column === first ? 100 : column === first + 1 ? -50 : others);
  const mixed = await heights(0), sparse = await heightsOf([cell], column => column === first ? 100 : column === first + 1 ? -50 : column % 2 ? noData : 0);
  const expected = (100 * part - 50) / (part + 1);
  assert.ok(Math.abs(mixed[cell]! - expected) < 1e-9, `${mixed[cell]} is not ${expected}`);
  assert.ok(Math.abs(sparse[cell]! - expected) < 1e-9, `${sparse[cell]} is not ${expected}`);
  assert.equal(mixed[next], 0);
  const below = await heightsOf([cell], (_, row) => row % 2 ? -3 : 0);
  assert.ok(Math.abs(below[cell]! + 3) < 1e-9);
  const water = await heightsOf([cell], column => column % 2 ? noData : 0);
  assert.equal(water[cell], 0);
  await assert.rejects(heights(noData), new RegExp(`1 land cells have no height: ${next}`));
});

test('a height tile may only be missing if its marker says so', async t => {
  const folder = mkdtempSync(join(tmpdir(), 'earth-climate-')), land = new Uint8Array(cells);
  t.after(() => rmSync(folder, { recursive: true, force: true }));
  land[cellAt(200, 400)] = 1;
  for (let x = 0; x < 8; x++) {
    mkdirSync(join(folder, `3/${x}`), { recursive: true });
    for (let y = 0; y < 6; y++) writeFileSync(join(folder, `3/${x}/${y}.webp.none`), '');
  }
  await assert.rejects(mapterhornHeights(folder)(land), /1 land cells have no height/);
  rmSync(join(folder, '3/7/5.webp.none'));
  await assert.rejects(mapterhornHeights(folder)(land), { code: 'ENOENT' });
});
