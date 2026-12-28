import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';
import { decodeClimateGrid } from './climate-codec.ts';
import { climateFormat } from './climate.ts';

const csvFile = new URL('../../../earth-climate-v1/climate.csv', import.meta.url);
const tableFile = new URL('../../../../internal/wsdashboard/earth-climate-v1.bin.gz', import.meta.url);

const months = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'oct', 'nov', 'dec'];
const header = ['lat_deg', 'lon_deg', 'elevation_m', 'elevation_filled',
  ...months.map(month => `${month}_temp_C`), ...months.map(month => `${month}_precip_mm`)];
const filledColumn = header.indexOf('elevation_filled');

// The binary table does not say which elevations were filled in from ETOPO, so the CSV
// flags are held against the gap list that the table was built with: knownGaps in
// earth-climate-elevation.ts, repeated here so that a change there cannot move this pin
// unseen. The SHA-256 is that of the cell numbers in rising order with commas between.
const gaps = { count: 958, sha256: 'f6a6359a0d69b9224c13783b4a1f3351a118b8675cdbc7b8ebf8bce6b19b25eb' };

test('the readable edition of the climate table says what the shipped file holds', () => {
  const grid = decodeClimateGrid(gunzipSync(readFileSync(tableFile)));
  assert.equal(grid.count, 67_420, 'land cells in the shipped file');

  const lines = readFileSync(csvFile, 'utf8').split('\n');
  assert.equal(lines.pop(), '', 'the last line of the CSV has no end');
  assert.equal(lines[0], header.join(), 'header');
  assert.equal(lines.length - 1, grid.count, 'rows below the header');

  const { width, height } = climateFormat, filled: number[] = [];
  let row = 0;
  for (let cell = 0; cell < width * height; cell++) {
    const offset = grid.offsets[cell]!;
    if (offset < 0) continue;
    const line = lines[++row]!, flag = line.split(',')[filledColumn];
    if (flag === '1') filled.push(cell);
    // Whole fields as text, so that no other spelling or further digit of a number passes.
    // A precipitation total is (byte / 5) squared and so a whole number of hundredths;
    // rounding to it removes what binary floating point adds.
    const expected = [
      (Math.floor(cell / width) + 0.5) / 2 - 90,
      (cell % width + 0.5) / 2 - 180,
      grid.height(offset),
      flag === '1' ? '1' : '0',
      ...months.map((_, month) => grid.temperature(offset, month)),
      ...months.map((_, month) => Math.round(grid.rain(offset, month) * 100) / 100),
    ].map(String);
    if (line !== expected.join()) {
      const found = line.split(',');
      const wrong = header.flatMap((name, i) => found[i] === expected[i] ? [] : [`${name} is ${JSON.stringify(found[i])}, not ${expected[i]}`]);
      assert.fail(`line ${row + 1} (cell ${cell}), ${found.length} of ${header.length} fields: ${wrong.join('; ') || 'fields after the last column'}\n${line}`);
    }
  }
  assert.equal(row, grid.count, 'land cells in the mask of the shipped file');

  assert.equal(filled.length, gaps.count, 'rows with a filled elevation');
  assert.equal(createHash('sha256').update(filled.join()).digest('hex'), gaps.sha256, 'which cells have a filled elevation');
});
