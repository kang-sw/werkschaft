import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';
import { decodeClimateGrid } from './climate-codec.ts';
import { surveyDates, surveySites } from './climate-survey-fixture.ts';
import type { SurveySite } from './climate-survey-fixture.ts';
import { climateTable } from './climate-table.ts';
import type { Climate } from './climate.ts';
import type { Point } from './place.ts';
import { seasonOf } from './season.ts';
import type { Season } from './season.ts';

// The table that ships, at real places. Made-up climates are in season.test.ts and
// made-up tables in climate-table.test.ts.
const packed = readFileSync(new URL('../../../../internal/wsdashboard/earth-climate-v1.bin.gz', import.meta.url));
const file = gunzipSync(packed), grid = decodeClimateGrid(file), result = climateTable(file);
assert.ok(result.status === 'available');
const { table } = result;

const [january, april, july, december] = [0, 1, 2, 3] as const;
const site = (id: string): SurveySite => surveySites.find(each => each.id === id)!;
const climateAt = (spot: SurveySite): Climate => table.at(spot, spot.height);
const seasonAt = (spot: SurveySite, date: number): Season => seasonOf(climateAt(spot), spot, surveyDates[date]!);
const near = (value: number, expected: number, tolerance: number, what: string) =>
  assert.ok(Math.abs(value - expected) <= tolerance, `${what}: ${value} is not ${expected} within ${tolerance}`);
const mix = (from: number, to: number, part: number) => from + (to - from) * part;

/**
 * How much of the accepted winter look holds on the four dates, 0 where not listed. Its
 * transitions are smooth steps: over 18 to 22 °C of the warmest month, which is 18.60 at
 * w12, and over 11 to 7 °C of T30, which is 9.41 and 10.60 at the two spots of ywtown in
 * April. At w05 it is 0.326 by the 19.53 °C of the warmest month, times the 0.296 by which
 * trees fit there.
 */
const winterShare: Readonly<Record<string, readonly [number, number, number, number]>> = {
  w05: [0.0967, 0.0967, 0, 0.0967], w12: [0.061, 0.061, 0, 0.061],
  f1t: [1, 0, 0, 1], ywtownt: [1, 0.349, 0, 1], 'ywtown-at': [1, 0.027, 0, 1], 'gwsea-at': [1, 0, 0, 1],
};

const step = (from: number, to: number, x: number) => { const part = (x - from) / (to - from); return part * part * (3 - 2 * part); };
/**
 * How far trees fit where the trial had them in full or not at all: the rain of a year over
 * the least for trees, on a smooth step from 85 to 115 %. With a biotemperature of 7.39 the
 * least is 344.6 mm at w05. At w07 it is 500 mm, and 417.68 are too little.
 */
const treeShare: Readonly<Record<string, number>> = { w05: step(0.85, 1.15, 330.2 / 344.6), w07: 0, w15: step(0.85, 1.15, 545.24 / 500) };
/** The trial had no trees at w05. Any there have leaves in July and none in the cold. */
const fullLeaf: Readonly<Record<string, readonly number[]>> = { w05: [0, 0, 1, 0] };

test('the table has the means of 1991 to 2020 for all land in at most 0.6 MB', () => {
  assert.deepEqual([grid.from, grid.to, grid.count], [1991, 2020, 67_420]);
  assert.ok(packed.length <= 600_000, `${packed.length} bytes`);
});

test('every site has its measured months, off by no more than a byte can hold', () => {
  assert.equal(surveySites.length, 19);
  for (const spot of surveySites) {
    const climate = climateAt(spot);
    assert.deepEqual([climate.source, climate.cellHeight, climate.height], ['direct', spot.cellHeight, spot.height], spot.id);
    // The expected numbers are rounded to 0.01.
    spot.t.forEach((t, month) => near(climate.t[month]!, t + (spot.cellHeight - spot.height) * 0.0065, 0.25 + 0.006, `${spot.id} t ${month}`));
    spot.rain.forEach((rain, month) => near(climate.rain[month]!, rain, 0.01 + 0.2 * Math.sqrt(rain) + 0.006, `${spot.id} rain ${month}`));
  }
});

test('every site has its season on the four dates', () => {
  for (const spot of surveySites) spot.seasons.forEach(([T30, R60, snowWater, snowLine, leaf, green, dry], date) => {
    const season = seasonAt(spot, date), what = `${spot.id} in ${surveyDates[date]!.toISOString().slice(0, 7)}`;
    assert.deepEqual([season.class, season.fields, season.dry], [spot.class, spot.fields, dry], what);
    near(season.A, spot.A, 0.0051, `${what} A`);
    near(season.Rw, spot.Rw, 0.06, `${what} Rw`);
    near(season.T30, T30, 0.051, `${what} T30`);
    near(season.R60, R60, 0.51, `${what} R60`);
    near(season.snowWater, snowWater, 0.02, `${what} snow`);

    const winter = winterShare[spot.id]?.[date] ?? 0;
    near(season.winter, winter, 0.002, `${what} winter`);
    near(season.green, green * (1 - winter), 0.007, `${what} green`);
    near(season.leaf, (fullLeaf[spot.id]?.[date] ?? leaf) * (treeShare[spot.id] ?? 1) * (1 - winter), 0.007, `${what} leaf`);
    // Over deep snow the accepted line does not count, and between 14 and 25 mm there is a test of its own.
    if (winter === 0 || snowWater >= 25) near(season.snowLine, snowLine, 1.5, `${what} snow line`);
    else if (snowWater <= 14) near(season.snowLine, mix(snowLine, 3500, winter), 6, `${what} snow line`);
  });
});

test('trees by their four limits: 10 degrees, A of 1, 150 mm in the warm months and 150 to 500 mm in a year', () => {
  const trees: Record<string, boolean> = {
    w01: true, w02: false, w03: true, w04: true, w05: false, w06: false, w07: false, w08: false, w09: false, w10: false,
    w11: true, w12: true, w13: false, w14: true, w15: true, f1t: true, ywtownt: true, 'ywtown-at': true, 'gwsea-at': true,
  };
  for (const date of surveyDates.keys()) assert.deepEqual(Object.fromEntries(surveySites.map(spot => [spot.id, seasonAt(spot, date).trees])), trees);
  // Only the rain of the year keeps them away from w07, with 417.68 of 500 mm. Its class stays and its group is steppe.
  const { class: name, group, treeFit, A, Rw, Tmax } = seasonAt(site('w07'), july);
  assert.deepEqual([name, group, treeFit, A >= 1, Rw >= 150, Tmax >= 10], ['Dsa', 7, 0, true, true, true]);
  assert.equal(seasonAt(site('w09'), july).group, 7);
});

test('sites close to a limit are on its right side', () => {
  const at = (id: string) => seasonAt(site(id), july);
  // Steppe by 2 % of rain, and forest by 21 % and by 9 % over the least rain of a year.
  const [w05, w15] = [at('w05'), at('w15')];
  assert.ok(w05.A > 0.97 && w05.A < 1 && w05.class === 'BSk' && w05.group === 7);
  assert.ok(w15.A > 1 && w15.class === 'Csa' && w15.group === 6);
  // Above the limit of the desert, but too dry for fields, which begin at 0.7.
  const [w13, w02] = [at('w13'), at('w02')];
  assert.ok(w13.A > 0.5 && w13.A < 0.7 && !w13.fields && w02.A > 0.7 && w02.A < 0.8 && w02.fields);
  // Not dry by the year, but one has enough rain in its warm months and the other has not.
  const [w07, w09] = [at('w07'), at('w09')];
  assert.ok(w07.A > 1 && w07.Rw > 150 && w07.Rw < 200);
  assert.ok(w09.A > 1 && w09.Rw < 100 && w09.treeFit === 0);
});

test('ice has a negative dryness limit and so counts as wet, all year', () => {
  for (const date of surveyDates.keys()) {
    const { A, humidity, class: name, group, ice, trees, fields, leaf, green, snowLine, climate } = seasonAt(site('w10'), date);
    assert.deepEqual({ A, humidity, name, group, ice, trees, fields, leaf, green }, { A: 100, humidity: 100, name: 'EF', group: 1, ice: 1, trees: false, fields: false, leaf: 0, green: 0 });
    assert.ok(snowLine < climate.height);
  }
  for (const spot of surveySites) if (spot.id !== 'w10') assert.equal(seasonAt(spot, january).ice, 0, spot.id);
});

test('January and July swap south of the equator', () => {
  const swing = (id: string) => seasonAt(site(id), july).T30 - seasonAt(site(id), january).T30;
  assert.ok(swing('w04') < -5 && swing('w05') > 30 && swing('f1t') > 25);
});

test('the accepted Korean winter holds in December at the spots of the pictures', () => {
  const expected: [string, number, number][] = [['f1t', 2.07, 3500], ['gwsea-at', 0, 3500], ['ywtown-at', 15.718, 3304]];
  for (const [id, snow, line] of expected) {
    const { winter, leaf, green, greenLine, snowWater, snowLine, climate } = seasonAt(site(id), december);
    assert.deepEqual({ winter, leaf, green, greenLine }, { winter: 1, leaf: 0, green: 0, greenLine: 1800 }, id);
    near(snowWater, snow, 0.02, `${id} snow`);
    near(snowLine, line, 0.5, `${id} snow line`);
    assert.ok(snowLine > climate.height + 3000, id);
  }
  // The pictures had 3500 m at ywtown-at too. The table gives it 1.7 mm more snow than the 14 mm
  // up to which that holds, and the blend to 25 mm takes 196 m off. This difference is accepted.
  const part = (15.718 - 14) / 11, back = part * part * (3 - 2 * part), raw = site('ywtown-at').seasons[december]![3];
  near(seasonAt(site('ywtown-at'), december).snowLine, mix(3500, raw, back), 1.5, 'blend at the spot');
  // Where the camera stands there is more snow, so more of the calculated line counts.
  const camera = seasonAt(site('ywtownt'), december), further = (21.484 - 14) / 11;
  near(camera.snowLine, mix(3500, site('ywtownt').seasons[december]![3], further * further * (3 - 2 * further)), 1.5, 'blend at the camera');
});

// Numbers that pictures are drawn from, each with its whole range. How much the summer is dry is left out, as it means little in a desert.
const drawn = { treeFit: 1, moisture: 1, green: 1, leaf: 1, evergreen: 1, needle: 1, thin: 1, tall: 1, floor: 1, ice: 1, winter: 1, greenLine: 3000 } as const;
function assertGradual(seasons: readonly Season[], most: number, what: string): void {
  seasons.slice(1).forEach((season, i) => {
    // In the accepted winter the line goes to 3500 m as the snow at the spot goes from 25 to 14 mm. A smooth
    // step is at most 1.5 times as steep as a straight one. A thaw takes up to 10 mm in a day, so the line can
    // go up by most of that at once.
    const { snowLine, snowWater, winter } = seasons[i]!, thaw = Math.max(winter, season.winter) * 1.5 * Math.abs(season.snowWater - snowWater) / (25 - 14);
    assert.ok(Math.abs(season.snowLine - snowLine) <= most * 9000 + thaw * 3500, `${what}, step ${i}: snowLine goes from ${snowLine} to ${season.snowLine} with ${snowWater} to ${season.snowWater} mm`);
    for (const [key, whole] of Object.entries(drawn) as [keyof typeof drawn, number][]) {
      const last = seasons[i]![key];
      assert.ok(Math.abs(season[key] - last) <= most * whole, `${what}, step ${i}: ${key} goes from ${last} to ${season[key]}`);
    }
  });
}

test('neighbouring cells differ by their values and not by their class', () => {
  // Each site with a cell beside it, by degrees north and east.
  const pairs: [string, number, number][] = [
    ['w02', 0, 0.5], ['w05', 0.5, 0], ['w06', -0.5, 0], ['w07', 0, -0.5], ['w07', 0.5, 0], ['w13', 0.5, 0], ['w13', 0, 0.5],
    ['f1t', 0, 0.5], ['gwsea-at', 0, -0.5],
  ];
  const steps = 200;
  for (const [id, north, east] of pairs) {
    const spot = site(id), here = climateAt(spot), beside: Point = { lat: spot.lat + north, lon: spot.lon + east }, there = table.at(beside, spot.height);
    assert.equal(there.source, 'direct');
    for (const date of surveyDates) {
      const [from, to] = [seasonOf(here, spot, date), seasonOf(there, beside, date)], what = `${id} to ${north} ${east} on ${date.toISOString().slice(0, 10)}`;
      assert.notEqual(from.class, to.class, what);
      const warmer = Math.max(...here.t.map((t, month) => Math.abs(t - there.t[month]!))), wetter = Math.max(...here.rain.map((rain, month) => Math.abs(rain - there.rain[month]!)));
      assert.ok(Math.abs(from.T30 - to.T30) <= warmer + 1e-9, `${what}: T30`);
      assert.ok(Math.abs(from.R60 - to.R60) <= wetter * 60 / 28.25 + 1e-9, `${what}: R60`);
      // On an even way from one climate to the other, a switch would show as one large step.
      const way = Array.from({ length: steps + 1 }, (_, i) => seasonOf({
        ...here, t: here.t.map((t, month) => mix(t, there.t[month]!, i / steps)), rain: here.rain.map((rain, month) => mix(rain, there.rain[month]!, i / steps)),
      }, spot, date));
      assertGradual(way, 0.05, what);
    }
  }
});

test('the snow line follows the snow from cell to cell in the Korean winter', () => {
  // From the camera, with 21 mm, one cell to the east, with 15 mm.
  const spot = site('ywtownt'), beside: Point = { lat: spot.lat, lon: spot.lon + 0.5 };
  const [here, there] = [seasonAt(spot, december), seasonOf(table.at(beside, spot.height), beside, surveyDates[december]!)];
  assert.ok(here.snowWater > 20 && there.snowWater > 14 && there.snowWater < 16, `${here.snowWater} and ${there.snowWater} mm`);
  assert.deepEqual([here.winter, there.winter], [1, 1]);
  assert.ok(here.snowLine < there.snowLine && there.snowLine < 3500);
});

test('nothing jumps from one day to the next at any site', () => {
  for (const spot of surveySites) {
    const climate = climateAt(spot), days = Array.from({ length: 366 }, (_, i) => seasonOf(climate, spot, new Date(Date.UTC(2026, 0, 1 + i))));
    assertGradual(days, 0.13, spot.id);
    // One day leaves the 30 as another enters, up to two months later as February is short.
    const most = Math.max(...climate.t.flatMap((t, month) => [1, 2].map(later => Math.abs(t - climate.t[(month + later) % 12]!)))) / 30;
    days.slice(1).forEach((season, i) => near(season.T30, days[i]!.T30, most + 1e-9, `${spot.id} T30 on day ${i + 1}`));
  }
});

test('open sea south of 60 S more than 200 km from a filled cell is polar', () => {
  // The answer comes from the point alone, so a sketch and its complete place agree. That it is sea does not count.
  const point = { lat: -65, lon: -120 }, climate = table.at(point, 0);
  // No cell south of 56 S has values, and that is 1000 km away.
  assert.ok(grid.offsets.subarray(0, (90 - 56) * 2 * 720).every(offset => offset < 0));
  assert.equal(climate.source, 'polar');
  // The estimate goes from -2 degrees at 60 S to -20 at the pole, in the warmest month.
  near(Math.max(...climate.t), -5, 1e-9, 'warmest month');
  assert.ok(climate.t[0]! > climate.t[6]! + 5);
  // Rain and snow of the southernmost land, an accepted estimate.
  near(climate.rain.reduce((total, rain) => total + rain, 0), 723, 1, 'rain of a year');
  for (const date of surveyDates) {
    const season = seasonOf(climate, point, date);
    assert.deepEqual([season.class, season.group, season.ice, season.trees, season.fields], ['EF', 1, 1, false, false]);
    assert.ok(season.snowWater > 25 && season.snowLine < 0);
  }
});
