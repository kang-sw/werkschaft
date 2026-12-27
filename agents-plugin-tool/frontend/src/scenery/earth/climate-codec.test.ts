import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { crc32, deflateSync, gzipSync } from 'node:zlib';
import { inlandBelowZero, landHeights, tileHeights } from '../../../earth-climate-etopo.ts';
import type { HeightRows } from '../../../earth-climate-etopo.ts';
import { centresInside, landRings, landShares, minutesAcross, ringOf, sineSpan } from '../../../earth-climate-land.ts';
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

// One pixel of the height source is a minute of arc. Cell (200, 400) begins at pixel column 12000 and row 4770.
const degrees = (points: number[]) => points.map((value, i) => i % 2 ? 90 - value / 60 : value / 60 - 180);
/** A ring through pixel corners given as x, y. It closes itself. */
const ring = (...points: number[]) => ringOf(degrees([...points, points[0]!, points[1]!]));
const box = (west: number, north: number, east: number, south: number) => ring(west, north, east, north, east, south, west, south);
const near = (actual: number | undefined, expected: number, error = 1e-6) => assert.ok(Math.abs(actual! - expected) < error, `${actual} is not ${expected}`);

test('land shares are the exact parts of pixels, with holes and islands smaller than a pixel', () => {
  const shares = (...rings: ReturnType<typeof ring>[]) => {
    const all = landShares(rings, 4770, 4773);
    return (x: number, y: number) => all[(y - 4770) * minutesAcross + x];
  };
  const hole = ring(12001.25, 4771.25, 12001.25, 4771.75, 12001.75, 4771.75, 12001.75, 4771.25);
  const block = shares(box(12000, 4770, 12003, 4773), hole, box(12001.4, 4771.4, 12001.6, 4771.6), box(20000.25, 4771, 20000.35, 4771.1));
  for (const [x, y] of [[12000, 4770], [12002, 4771], [12001, 4772]] as const) assert.equal(block(x, y), 1);
  for (const [x, y] of [[11999, 4771], [12003, 4771], [19999, 4771], [20001, 4771], [21599, 4772]] as const) assert.equal(block(x, y), 0);
  near(block(12001, 4771), 1 - 0.25 + 0.04);
  near(block(20000, 4771), 0.01);
  // A slope through several pixels of a row, and both ends of the map.
  const slope = shares(box(0, 4771, 0.5, 4772), box(21599.5, 4771, 21600, 4772));
  near(slope(0, 4771), 0.5);
  near(slope(21599, 4771), 0.5);
  // Pixels are narrower towards the poles, so a triangle fills more or less of them than on a plane.
  for (const y of [600, 4770, 10200]) for (const [ends, widthAt] of [[[104, 100], (t: number) => 4 - 4 * t], [[100, 104], (t: number) => 4 * t]] as const) {
    const found = landShares([ring(100, y, ...(ends[0] > 100 ? [ends[0], y] : []), ...(ends[1] > 100 ? [ends[1], y + 1] : []), 100, y + 1)], y, y + 1), steps = 20000;
    for (let column = 0; column < 5; column++) {
      let part = 0, all = 0;
      for (let i = 0; i < steps; i++) {
        const t = (i + 0.5) / steps, weight = Math.sin((y + t) / 10800 * Math.PI);
        part += Math.min(Math.max(widthAt(t) - column, 0), 1) * weight;
        all += weight;
      }
      near(found[100 + column], part / all, 1e-8);
    }
  }
  assert.throws(() => shares(box(100, 4770, 102, 4772), box(101, 4770, 103, 4772)), /of pixel 101, 4770/);
});

test('rings come from the shapes of a file, and damage is refused', () => {
  const first = degrees([10, 10, 20, 10, 20, 20, 10, 10]), second = degrees([12, 12, 13, 13, 14, 12, 12, 12]);
  const file = Buffer.alloc(100 + 8 + 52 + 128), points = [...first, ...second];
  file.writeUInt32BE(9994, 0);
  file.writeUInt32BE(file.length / 2, 24);
  file.writeUInt32LE(5, 32);
  file.writeUInt32BE((52 + 128) / 2, 104);
  [5, 2, 8, 0, 4].forEach((word, i) => file.writeUInt32LE(word, [108, 144, 148, 152, 156][i]!));
  points.forEach((value, i) => file.writeDoubleLE(value, 160 + i * 8));
  assert.deepEqual(landRings(file), [ringOf(first), ringOf(second)]);
  assert.throws(() => landRings(file.subarray(0, -8)), /not a whole shapefile/);
  file.writeUInt32LE(3, 108);
  assert.throws(() => landRings(file), /no polygon/);
  assert.throws(() => ringOf(first.slice(0, 6)), /not closed/);
  assert.throws(() => ringOf([181, 0, 0, 0, 0, 1, 181, 0]), /leaves the map/);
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

/** A world with one height, changed in some pixels given as x, y, height. */
const world = (base: number, ...changes: [number, number, number][]): HeightRows => ({
  rowsPerRead: 300,
  read(first, end) {
    const heights = new Float32Array((end - first) * minutesAcross).fill(base);
    for (const [x, y, value] of changes) if (y >= first && y < end) heights[(y - first) * minutesAcross + x] = value;
    return heights;
  },
});
const isSet = (bits: Uint8Array, x: number, y: number) => (bits[(y * minutesAcross + x) >> 3]! >> ((y * minutesAcross + x) & 7) & 1) === 1;

test('a pixel is inside by its centre, with holes left out', () => {
  // The slope passes x 103 and 101 at the centres of its two rows, and the hole takes one pixel out.
  const slope = ring(100, 4770, 104, 4770, 100, 4772), hole = ring(200, 4771, 200, 4772, 201, 4772, 201, 4771), around = box(198.4, 4770, 202.4, 4773);
  const inside = centresInside([slope, around, hole, box(21598.6, 4770, 21600, 4771)], 4770, 4773);
  const columns = (row: number) => [...inside.subarray(row * minutesAcross, (row + 1) * minutesAcross).entries()].filter(([, value]) => value).map(([column]) => column);
  assert.deepEqual([slope.isHole, around.isHole, hole.isHole], [false, false, true]);
  assert.deepEqual([0, 1, 2].map(columns), [[100, 101, 102, 198, 199, 200, 201, 21599], [100, 198, 199, 201], [198, 199, 200, 201]]);
  assert.deepEqual(centresInside([slope, around, hole], 4771, 4772), inside.subarray(minutesAcross, 2 * minutesAcross));
});

test('the sea is what lies off the coast and what it reaches side by side, also across the date line', () => {
  const closed = (x: number, y: number): [number, number, number][] => [[x, y - 1, 5], [x, y + 1, 5], [x - 1, y, 5], [x + 1, y, 5]];
  const lake = ring(300, 90, 300, 110, 310, 110, 310, 90), land = [box(0, 50, 600, 150), lake, box(307, 95, 309, 97)];
  // Closed on four sides: a pixel ashore, one in the hole of the land, one on an island in that hole and one off the coast.
  // The pixel at the west end is open to the west.
  const inland = inlandBelowZero(land, world(-10, ...closed(500, 100), ...closed(305, 100), ...closed(308, 96), ...closed(800, 100), ...closed(0, 100).filter(([x]) => x >= 0)));
  assert.deepEqual([500, 305, 800, 0].map(x => isSet(inland, x, 100)), [true, true, false, false]);
  assert.equal(isSet(inland, 308, 96), true);
  assert.equal(inland.reduce((n, byte) => n + (byte ? 1 : 0), 0), 3);
});

test('a mean height weighs land by its area, with the sea at 0 and other ground at its height', () => {
  const cell = cellAt(200, 400), empty = cellAt(200, 402), sea = cellAt(200, 404), wanted = new Uint8Array(cells);
  for (const one of [cell, empty, sea]) wanted[one] = 1;
  const inland = new Uint8Array(minutesAcross * 10800 / 8), below = 4770 * minutesAcross + 12001;
  inland[below >> 3] = 1 << (below & 7);
  const rows = world(-3000, [12000, 4770, 300], [12001, 4770, -20], [12003, 4770, 0], [12060, 4770, 40], [12061, 4799, 70]);
  // Half a pixel at 300, one at -20 inland, one in the sea and one at exactly 0.
  const heights = landHeights(wanted, [box(12000.5, 4770, 12004, 4771)], rows, inland);
  near(heights.means[cell], (150 - 20) / 3.5);
  near(heights.shares[cell], 3.5 * sineSpan(4770, 4771) / (30 * sineSpan(4770, 4800)));
  const top = sineSpan(4770, 4771), bottom = sineSpan(4799, 4800);
  near(heights.means[empty], (40 * top + 70 * bottom) / (top + bottom));
  assert.deepEqual([heights.means[sea], heights.shares[sea], heights.positive, heights.zero], [0, 0, [empty], [sea]]);
  assert.equal(heights.means.filter(value => !Number.isNaN(value)).length, 3);
});
