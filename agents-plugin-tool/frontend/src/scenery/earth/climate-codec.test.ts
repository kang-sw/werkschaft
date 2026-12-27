import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { crc32, deflateSync, gzipSync } from 'node:zlib';
import { cruHeights, gridMeans } from '../../../earth-climate-elevation.ts';
import { etopoHeights, meansAboveSea, minutesAcross, tileHeights } from '../../../earth-climate-etopo.ts';
import type { HeightRows } from '../../../earth-climate-etopo.ts';
import { buildClimate, monthlyMeans } from '../../../earth-climate.ts';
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

test('a height tile is put together from its byte planes', () => {
  const side = 256, values = Float32Array.from({ length: side * side }, (_, i) => (i % 977 - 400) * 1.37 + Math.floor(i / side));
  const view = new DataView(new ArrayBuffer(4)), bytes = new Uint8Array(values.length * 4);
  for (let row = 0; row < side; row++) {
    const start = row * side * 4;
    for (let i = 0; i < side; i++) {
      view.setFloat32(0, values[row * side + i]!);
      for (let plane = 0; plane < 4; plane++) bytes[start + plane * side + i] = view.getUint8(plane);
    }
    for (let i = side * 4 - 1; i > 0; i--) bytes[start + i]! -= bytes[start + i - 1]!;
  }
  assert.deepEqual(tileHeights(deflateSync(bytes)), values);
  assert.throws(() => tileHeights(deflateSync(bytes.subarray(1))), /expands to 262143 bytes/);
});

/** Lines of the elevation grid from latitude, longitude and km. */
const gridLines = (...points: [number, number, number][]) => points.map(point => `${point.map(value => value.toFixed(3).padStart(9)).join('')}\n`).join('');
const landAt = (...chosen: number[]) => {
  const mask = new Uint8Array(cells);
  for (const cell of chosen) mask[cell] = 1;
  return mask;
};

test('a cell takes the plain mean of the grid values it has, with those at and below 0', () => {
  // Cell (200, 400) has its corner at 10 N, 20 E.
  const full = cellAt(200, 400), partial = cellAt(200, 401), below = cellAt(199, 400), first = cellAt(0, 0), last = cellAt(359, 719), empty = cellAt(200, 402), sea = cellAt(200, 403);
  const nine = [10.083, 10.25, 10.417].flatMap((latitude, row) => [20.083, 20.25, 20.417].map((longitude, i): [number, number, number] => [latitude, longitude, [0, -0.009, 0.001, 0.1, 0.2, 0.3, 1, 2, 0.003][row * 3 + i]!]));
  const { means, gaps } = gridMeans(gridLines(
    ...nine, [10.083, 20.583, -0.4], [10.417, 20.917, 0.001], [10.25, 20.75, 0], [9.917, 20.417, -0.028],
    [-89.917, -179.917, 2.5], [89.917, 179.917, 0], [10.083, 21.583, 5],
  ), landAt(full, partial, below, first, last, empty));
  assert.deepEqual([full, partial, below, first, last].map(cell => means[cell]), [3595 / 9, -399 / 3, -28, 2500, 0]);
  assert.deepEqual(gaps, [empty]);
  assert.ok(Number.isNaN(means[empty]) && Number.isNaN(means[sea]));
  assert.equal(means.filter(value => !Number.isNaN(value)).length, 5);
});

test('a damaged elevation grid is refused', () => {
  const good = gridLines([10.083, 20.083, 0.1], [10.083, 20.25, 0.2]), read = (text: string) => () => gridMeans(text, landAt(cellAt(200, 400)));
  assert.doesNotThrow(read(good));
  assert.throws(read(good.slice(0, -1)), /55 bytes, not whole lines/);
  assert.throws(read(`${good.slice(0, 27)} ${good.slice(28)}`), /no end of line at byte 27/);
  for (const wrong of ['         ', '    0.10 ', '   0.1000', '      100', '  0. 100', '      NaN', '  - 0.100', '  1 0.100']) {
    assert.throws(read(good.slice(0, 46) + wrong.padStart(9) + good.slice(55)), /no number at byte 46/, JSON.stringify(wrong));
  }
  for (const [latitude, longitude] of [[10.084, 20.083], [10.083, 20], [90.083, 20.083], [-90.083, 20.083], [10.083, 180.083], [10.083, -180.083]] as const) {
    assert.throws(read(good + gridLines([latitude, longitude, 0.1])), /line at byte 56 is not at the centre/, `${latitude}, ${longitude}`);
  }
  // Also where the cell is not wanted.
  assert.throws(read(good + gridLines([10.083, 20.25, 0.2])), /line at byte 56 repeats a place/);
  assert.throws(read(good + gridLines([50.083, 20.25, 0.2], [50.083, 20.25, 0.3])), /line at byte 84 repeats a place/);
});

test('a cell without grid values takes the mean of all its pixels, with those below 0 as 0', () => {
  // Cell (351, 0) has the pixel rows 240 to 269, so it needs two reads. The last cell is at the other end of the map.
  const split = cellAt(351, 0), last = cellAt(0, 719), sea = cellAt(351, 2), reads: number[] = [];
  const pixels: [number, number, number][] = [
    [0, 240, 900], [29, 255, 450.5], [0, 256, 0.25], [29, 269, 9], [5, 250, -5000], [21570, 10770, 90], [21599, 10799, 8],
    // Just outside of the cells.
    [30, 240, 7000], [0, 239, 7000], [0, 270, 7000], [21599, 255, 7000], [21569, 10799, 7000], [21599, 10769, 7000],
  ];
  const rows: HeightRows = {
    rowsPerRead: 256,
    read(first, end) {
      reads.push(first);
      const heights = new Float32Array((end - first) * minutesAcross).fill(-30);
      for (const [x, y, value] of pixels) if (y >= first && y < end) heights[(y - first) * minutesAcross + x] = value;
      return heights;
    },
  };
  assert.deepEqual([...meansAboveSea([last, split, sea], rows)], [98 / 900, 1359.75 / 900, 0]);
  assert.deepEqual(reads, [0, 256, 10752]);
});

test('height files with another content are refused', async t => {
  const folder = mkdtempSync(join(tmpdir(), 'earth-climate-')), path = (name: string) => join(folder, name);
  t.after(() => rmSync(folder, { recursive: true, force: true }));
  mkdirSync(path('cru-cl2-elv'));
  mkdirSync(path('etopo-60s'));
  await assert.rejects(cruHeights(folder)(landAt(0)), /ENOENT/);
  writeFileSync(path('cru-cl2-elv/grid_10min_elv.dat.gz'), gzipSync(gridLines([10.083, 20.083, 0.1])));
  await assert.rejects(cruHeights(folder)(landAt(0)), /grid_10min_elv\.dat\.gz has SHA-256/);
  writeFileSync(path('etopo-60s/ETOPO_2022_v1_60s_N90W180_surface.tif'), 'II*');
  assert.throws(() => etopoHeights(folder, [0]), /surface\.tif has SHA-256/);
});
