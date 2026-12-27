import test from 'node:test';
import assert from 'node:assert/strict';
import { aridityFitOf, aridityOf, humidityOf, rainForTreesOf } from './climate-class.ts';
import { climateValues } from './climate-values.ts';
import type { Climate } from './climate.ts';
import { seasonOf } from './season.ts';
import type { Season } from './season.ts';

// All climates here are made up. Places without a meaning keep the box for paddies out of play.
const nowhere = { lat: 10, lon: 20 };
const climate = (t: readonly number[], rain: readonly number[], height = 0): Climate => ({ source: 'direct', cellHeight: height, height, t, rain });
const every = (value: number) => Array<number>(12).fill(value);
const day = (month: number, date = 27) => new Date(Date.UTC(2026, month - 1, date));
const january = day(1), april = day(4), july = day(7), december = day(12);
const at = (c: Climate, date = december, point = nowhere) => seasonOf(c, point, date);
const warmer = (c: Climate, by: number): Climate => ({ ...c, t: c.t.map(value => value + by) });
const wetter = (c: Climate, by: number): Climate => ({ ...c, rain: c.rain.map(value => value * by) });
/** The same air at another height. */
const raised = (c: Climate, up: number): Climate => ({ ...warmer(c, -climateValues.lapse * up), height: c.height + up });
const halfYearLater = (c: Climate): Climate => ({ ...c, t: [...c.t.slice(6), ...c.t.slice(0, 6)], rain: [...c.rain.slice(6), ...c.rain.slice(0, 6)] });
const near = (value: number, expected: number, tolerance: number, what = '') => assert.ok(Math.abs(value - expected) <= tolerance, `${what} ${value} is not ${expected} within ${tolerance}`);

// Cold dry winter after a hot wet summer, then dry summers, even rain and no winter.
const monsoon = climate([-3, 0, 5, 11, 17, 21, 24, 25, 20, 13, 6, -1], [22, 30, 46, 80, 90, 130, 280, 240, 150, 60, 42, 22], 200);
const drySummer = climate([5, 6, 9, 13, 18, 23, 26, 26, 21, 15, 10, 6], [90, 80, 65, 50, 30, 10, 3, 5, 25, 65, 85, 95]);
const mild = climate([4, 4, 6, 9, 12, 15, 17, 17, 14, 11, 7, 5], [60, 50, 50, 50, 55, 60, 60, 65, 60, 70, 65, 65]);
const northern = climate([-20, -17, -9, 0, 8, 14, 17, 14, 8, -1, -12, -18], every(45));
const savanna = climate([24, 25, 27, 28, 28, 27, 26, 26, 26, 27, 26, 24], [1, 1, 2, 20, 70, 150, 250, 280, 210, 90, 10, 1]);
const rainForest = climate(every(26), every(200));
const desert = climate([12, 14, 19, 25, 31, 35, 37, 37, 33, 27, 19, 13], [8, 6, 5, 4, 1, 0, 0, 0, 0, 1, 5, 8]);
const iceSheet = climate([-38, -38, -36, -29, -19, -11, -9, -13, -22, -29, -34, -37], every(15), 2400);

test('mean temperature and rain count whole days of the calendar', () => {
  const { t, rain } = monsoon, march = at(monsoon, day(3, 1)), newYear = at(monsoon, day(1, 10));
  near(march.T30, (28 * t[1]! + 2 * t[0]!) / 30, 1e-9);
  near(march.R60, 28 / 28.25 * rain[1]! + rain[0]! + rain[11]! / 31, 1e-9);
  near(newYear.T30, (9 * t[0]! + 21 * t[11]!) / 30, 1e-9);
  near(newYear.R60, 9 / 31 * rain[0]! + rain[11]! + 20 / 30 * rain[10]!, 1e-9);
  assert.deepEqual([march.Tmax, march.Tmin], [25, -3]);
});

test('the hour does not matter and a date without a day is refused', () => {
  assert.deepEqual(at(monsoon, new Date('2026-04-27T23:59:59.999Z')), at(monsoon, april));
  assert.throws(() => at(monsoon, new Date(NaN)), RangeError);
});

test('dry months run back over the new year, with the present one', () => {
  const rain = [39, 40, 90, 90, 90, 90, 90, 90, 90, 90, 39, 0];
  assert.deepEqual([1, 2, 3, 11, 12].map(month => at(climate(every(20), rain), day(month)).dry), [3, 0, 0, 1, 2]);
  assert.equal(at(climate(every(20), every(0))).dry, 12);
});

test('classes and groups', () => {
  const cases: [Climate, string, number][] = [
    [monsoon, 'Dwa', 3], [drySummer, 'Csa', 6], [mild, 'Cfb', 4], [northern, 'Dfc', 2], [savanna, 'Aw', 9],
    [rainForest, 'Af', 10], [desert, 'BWh', 8], [iceSheet, 'EF', 1],
    [warmer(monsoon, 5), 'Cwa', 5], [warmer(northern, -8), 'ET', 1], [warmer(northern, -19), 'EF', 1],
    [climate(every(26), [30, ...every(250).slice(1)]), 'Am', 10],
    [climate([-45, -40, -25, -10, 4, 13, 16, 12, 3, -12, -30, -42], every(60)), 'Dfd', 2],
  ];
  for (const [c, name, group] of cases) {
    const season = at(c);
    assert.deepEqual([season.class, season.group], [name, group]);
    assert.equal(at(halfYearLater(c)).class, name, `${name} south of the equator`);
    assert.equal(season.climate, c);
  }
});

test('the limits of steppe and desert belong to the wetter side', () => {
  // 20 degrees and even rain give a dryness limit of 540 mm.
  const steppe = at(climate(every(20), every(44.9))), forest = at(climate(every(20), every(45)));
  assert.deepEqual([forest.A, forest.class, forest.trees], [1, 'Aw', true]);
  assert.deepEqual([steppe.class, steppe.group, steppe.trees], ['BSh', 7, false]);
  assert.deepEqual([at(climate(every(20), every(22.5))).class, at(climate(every(20), every(22.4))).class], ['BSh', 'BWh']);
});

test('a dryness limit of zero or less means not dry, whatever falls', () => {
  // Even rain: the limit is 0 at a mean of -7 degrees and negative below.
  const summit = [-26, -24, -16, -6, 4, 11, 12, 10, 2, -8, -19, -24], zero = climate(summit, every(1));
  assert.equal(summit.reduce((total, value) => total + value, 0), 12 * -7);
  for (const c of [zero, warmer(zero, -1), climate(summit, every(0))]) {
    const season = at(c);
    assert.equal(season.A, climateValues.aridity.most);
    assert.equal(season.humidity, climateValues.aridity.most);
    assert.equal(season.class[0], 'D');
  }
  // Just above it a small number stays finite and dry.
  assert.equal(at(climate(summit.map(value => value + 0.5), every(0.1))).class, 'BWk');
});

test('ground without enough warmth or rain for trees is steppe', () => {
  const short = wetter(climate([-5, -3, 2, 8, 13, 17, 20, 18, 13, 8, 2, -3], [35, 35, 35, 25, 9, 2, 0, 1, 0, 4, 28, 33]), 1.05), season = at(short);
  assert.ok(season.A >= 1 && season.Rw < 150);
  assert.deepEqual([season.class[0], season.group, season.trees, season.treeFit], ['D', 7, false, 0]);
  assert.equal(at(wetter(short, 4)).group, 3);
  const line = (monsoon.t[7]! - 10) / climateValues.lapse;
  assert.deepEqual([at(raised(monsoon, line - 1)).trees, at(raised(monsoon, line + 1)).trees], [true, false]);
});

// Six cold months, a biotemperature of 4.25, 7.25 and 8.5 and just the least rain for each.
const cold = [-25, -25, -25, -25], cool = climate([...cold, 0, 6, 12, 15, 12, 6, ...cold.slice(2)], [0, 0, 0, 0, 0, 30, 30, 30, 30, 30, 0, 0]);
const middling = climate([...cold, 12, 15, 18, 18, 12, 12, ...cold.slice(2)], [0, 0, 0, 0, 50, 50, 60, 60, 55, 50, 0, 0]);
const milder = climate([...cold, 12, 18, 21, 21, 18, 12, ...cold.slice(2)], [0, 0, 0, 0, 85, 85, 80, 80, 85, 85, 0, 0]);

test('the least rain for trees grows with the warmth, held to 0 to 30 degrees in each month', () => {
  const least = (t: readonly number[]) => 1200 / rainForTreesOf(climate(t, every(100)));
  [[-10, 150], [0, 150], [6, 150], [7.25, 325], [8.5, 500], [30, 500]].forEach(([t, rain]) => near(least(every(t!)), rain!, 1e-9, `at ${t}`));
  assert.deepEqual([cool, middling, milder].map(rainForTreesOf), [1, 1, 1]);
  const hot = [...every(0).slice(3), 30, 30, 30];
  assert.equal(least([...every(-40).slice(3), 45, 45, 45]), least(hot));
  near(least(hot), 150 + 350 * (7.5 - 6) / 2.5, 1e-9);
});

test('trees need that rain of a year too, and the class does not', () => {
  for (const [c, name, forest] of [[cool, 'Dwc', 2], [middling, 'Dwb', 3], [milder, 'Dwb', 3]] as const) {
    const limit = at(c), below = at(wetter(c, 0.999));
    // At 150 mm in a year the rain of the warm months is at its own limit too.
    assert.ok(below.A > 1 && below.Tmax > 10 && (c === cool || below.Rw > 200));
    assert.deepEqual([limit.class, limit.trees, limit.group], [name, true, forest]);
    assert.deepEqual([below.class, below.trees, below.group], [name, false, 7]);
    near(limit.treeFit, 0.5, 1e-9);
    assert.ok(below.treeFit < 0.5);
    near(at(wetter(c, 0.85)).treeFit, 0, 1e-9);
    near(at(wetter(c, 1.4)).treeFit, 1, 1e-9);
    assertGradual(Array.from({ length: 101 }, (_, i) => at(wetter(c, 0.8 + i * 0.004), july)), 0.03, name);
  }
});

test('the same little rain is enough for a northern forest and not for a warmer steppe', () => {
  const year = (c: Climate, rain: number) => at(wetter(c, rain / c.rain.reduce((total, value) => total + value, 0)), july);
  const [taiga, steppe] = [year(cool, 210), year(milder, 210)];
  assert.deepEqual([taiga.trees, taiga.treeFit, taiga.group], [true, 1, 2]);
  assert.ok(taiga.leaf > 0.9);
  assert.deepEqual([steppe.trees, steppe.treeFit, steppe.group, steppe.leaf], [false, 0, 7, 0]);
  // Not dry by class with 420 mm, and still grass.
  const { A, Rw, class: name, group, trees } = year(milder, 420);
  assert.ok(A > 1.5 && Rw > 400);
  assert.deepEqual([name, group, trees], ['Dwb', 7, false]);
});

test('trees have one truth: where Rw and the rain without jumps disagree, the latter counts', () => {
  // Two months beside 5 degrees, where Rw counts all or nothing and growthRain a part.
  const beside = (t: number, warm: number, edge: number) => at(climate([...cold, t, 12, 15, 14, 9, t, ...cold.slice(2)], [20, 20, 0, 0, edge, warm / 4, warm / 4, warm / 4, warm / 4, edge, 0, 0]), july);
  const over = beside(5.5, 60, 50), under = beside(4.5, 140, 40);
  assert.deepEqual([over.Rw, under.Rw], [160, 140]);
  near(over.growthRain, 60 + 100 * 0.84375, 1e-9);
  near(under.growthRain, 140 + 80 * 0.15625, 1e-9);
  assert.ok(over.treeFit < 0.5 && under.treeFit > 0.5);
  assert.deepEqual([over.trees, over.group, under.trees, under.group], [false, 7, true, 2]);
});

test('the need that is met least decides about trees, and needs do not add up', () => {
  // At the limit of warmth and at both of rain.
  const both = at({ ...cool, t: [...cold, 1, 10, 10, 10, 10, 10, ...cold.slice(2)] });
  assert.equal(both.trees, true);
  near(both.treeFit, 0.5, 1e-9);
});

/** A mean of 20 degrees, so that the limits are 400, 540 and 680 mm. swing is April to September over the rest. */
const shared = (year: number, inApril: number, swing = 10): Climate => {
  const summer = (month: number) => month >= 3 && month < 9;
  return climate(every(20).map((t, month) => t + (summer(month) ? swing : -swing) / 2), every(year / 6).map((rain, month) => rain * (summer(month) ? inApril : 1 - inApril)));
};

test('trees and their fit have the same limit of dryness, also where the season of the rain changes it', () => {
  const sameSide = (c: Climate, what: string) => {
    const A = aridityOf(c), fit = aridityFitOf(c);
    assert.ok(A >= 1 ? fit >= 0.5 - 1e-9 : fit <= 0.5 + 1e-9, `${what}: A of ${A} and a fit of ${fit}`);
  };
  for (const swing of [10, 0.5, 0, -0.5, -10]) for (let share = 0.2; share <= 0.8; share += 0.005) for (let year = 300; year <= 800; year += 10) {
    sameSide(shared(year, share, swing), `${year} mm, ${share} from April, swing ${swing}`);
  }
  // Beside both steps A passes 1 at one amount of rain, and so does the fit.
  for (const [share, limit] of [[0.29, 400], [0.31, 540], [0.69, 540], [0.71, 680]] as const) {
    near(aridityOf(shared(limit, share)), 1, 1e-9);
    near(aridityFitOf(shared(limit, share)), 0.5, 1e-9, `share of ${share}`);
    assert.ok(aridityFitOf(shared(limit - 5, share)) < 0.5 && aridityFitOf(shared(limit + 5, share)) > 0.5);
  }
  // Rain that is enough without a season and not with it, just where A jumps.
  const [even, inSummer] = [0.695, 0.705].map(share => at(shared(600, share)));
  assert.deepEqual([even!.trees, inSummer!.trees], [true, false]);
  assert.ok(even!.treeFit > 0.5 && inSummer!.treeFit < 0.5 && even!.treeFit - inSummer!.treeFit < 0.05);
  // Between them the number without jumps can be over 1 where A is not, and trees do not follow it.
  const dry = shared(500, 0.31);
  assert.ok(aridityOf(dry) < 1 && humidityOf(dry) > 1 && at(dry).treeFit < 0.5 && !at(dry).trees);
});

test('the fit of trees does not jump where the limit of dryness does', () => {
  const steady = (climates: Climate[], what: string) => climates.slice(1).forEach((c, i) => {
    const last = aridityFitOf(climates[i]!), next = aridityFitOf(c);
    assert.ok(Math.abs(next - last) < 0.03, `${what}, step ${i}: ${last} to ${next}`);
  });
  for (const year of [420, 500, 600, 660]) {
    steady(Array.from({ length: 501 }, (_, i) => shared(year, i / 500)), `${year} mm by season`);
    // The summer changes its half of the year.
    for (const share of [0.2, 0.7, 0.8]) steady(Array.from({ length: 401 }, (_, i) => shared(year, share, i / 100 - 2)), `${year} mm, ${share} by half`);
  }
});

test('without rain there are no trees, even where nothing counts as dry', () => {
  const summit = [-26, -24, -16, -6, 4, 11, 12, 10, 2, -8, -19, -24];
  for (const c of [climate(summit, every(0)), climate(summit, every(0.1)), climate(every(20), every(0)), climate(summit.map(t => t + 0.5), every(0))]) {
    const { trees, treeFit, leaf } = at(c, july);
    assert.deepEqual([trees, treeFit, leaf], [false, 0, 0]);
  }
});

test('where trees thin out for want of rain, their leaves and the winter look go with them', () => {
  const steps = Array.from({ length: 301 }, (_, i) => wetter(monsoon, 0.3 + i * 0.001)), [summer, winter] = [july, december].map(date => steps.map(c => at(c, date)));
  assertGradual(summer!, 0.02, 'summer');
  assertGradual(winter!, 0.02, 'winter');
  for (const season of summer!) near(season.leaf, season.treeFit, 1e-9);
  for (const season of winter!) near(season.winter, season.treeFit, 1e-9);
  assert.deepEqual([summer![0]!.leaf, summer!.at(-1)!.leaf, winter![0]!.winter, winter!.at(-1)!.winter], [0, 1, 0, 1]);
});

test('a dry and cold winter keeps its accepted look everywhere', () => {
  for (const point of [nowhere, { lat: 44, lon: -90 }, { lat: 37, lon: 128 }]) {
    const { winter, snowLine, greenLine, leaf, green, snowWater } = at(monsoon, december, point);
    assert.ok(snowWater > 0 && snowWater <= 14, `${snowWater} mm`);
    assert.deepEqual({ winter, snowLine, greenLine, leaf, green }, { winter: 1, snowLine: 3500, greenLine: 1800, leaf: 0, green: 0 });
  }
  const south = at(halfYearLater(monsoon), day(6));
  assert.deepEqual([south.winter, south.snowLine, south.leaf], [1, 3500, 0]);
});

test('the winter look follows the values and not the class', () => {
  const looks = new Map<string, Season>();
  for (let by = 0; by <= 7; by += 0.5) {
    const season = at(warmer(monsoon, by));
    if (!looks.has(season.class)) looks.set(season.class, season);
  }
  assert.deepEqual([...looks.keys()], ['Dwa', 'Cwa']);
  for (const { winter, snowLine, greenLine, leaf, green } of looks.values()) assert.deepEqual([winter, snowLine, greenLine, leaf, green], [1, 3500, 1800, 0, 0]);
});

test('the winter look leaves summer and other climates alone', () => {
  const summer = at(monsoon, july);
  assert.deepEqual([summer.winter, summer.leaf, summer.green, summer.snowWater], [0, 1, 1, 0]);
  assert.ok(summer.snowLine > 2500 && summer.snowLine !== 3500 && summer.greenLine > 1800);
  for (const c of [drySummer, mild, northern, savanna, rainForest, desert, iceSheet]) for (const date of [january, april, july, december]) assert.equal(at(c, date).winter, 0, at(c).class);
});

test('the snow line returns from the winter look between 14 and 25 mm', () => {
  let last = 3500, between = 0;
  for (let by = 0.5; by < 4; by += 0.01) {
    const c = { ...monsoon, rain: monsoon.rain.map((value, month) => month === 11 ? value * by : value) }, { winter, snowWater, snowLine } = at(c);
    if (winter < 1) continue;
    if (snowWater <= 14) assert.equal(snowLine, 3500);
    else if (snowWater < 25) { between++; assert.ok(snowLine <= last + 1e-9 && last - snowLine < 150, `${last} to ${snowLine} at ${snowWater} mm`); }
    else assert.ok(snowLine <= c.height + 1);
    last = snowLine;
  }
  assert.ok(between > 10 && last < monsoon.height);
});

test('snow gathers and melts day by day', () => {
  const fall = every(30.4 * 5); // 5 mm a day
  near(at(climate(every(-10), fall)).snowWater, 365 * 5, 1e-6);
  assert.equal(at(climate(every(5), fall)).snowWater, 0);
  // At 0 degrees 0.68359375 of it is snow and 1.75 mm melt.
  near(at(climate(every(0), fall)).snowWater, 365 * (5 * 0.68359375 - 1.75), 1e-6);
  const snowy = [january, april, july, december].map(date => at(northern, date).snowWater);
  assert.ok(snowy[0]! > snowy[3]! && snowy[3]! > 25 && snowy[2] === 0);
});

test('the snow line is where the cover closes, from any height', () => {
  for (const c of [drySummer, mild, northern, savanna, rainForest, monsoon]) for (const date of [january, april, july]) {
    const { snowLine, class: name, winter } = at(c, date);
    if (winter > 0) continue;
    const up = snowLine - c.height, what = `${name} at ${snowLine} m`;
    assert.ok(at(raised(c, up - 2), date).snowWater < 25 && at(raised(c, up + 2), date).snowWater > 25, what);
    near(at(raised(c, 700), date).snowLine, snowLine, 2, what);
  }
  assert.equal(at(climate(every(-30), every(0))).snowLine, climateValues.snow.top);
});

test('the snow line reaches its top without a jump as snow gets scarce', () => {
  let last = 9000;
  for (let year = 24; year < 32; year += 0.05) {
    const { snowLine } = at(climate(every(5), every(year / 12 * 366 / 365)));
    assert.ok(snowLine <= last && last - snowLine < 150, `${last} to ${snowLine} at ${year} mm`);
    last = snowLine;
  }
  assert.ok(last < 2500);
});

test('ice stays where no month thaws', () => {
  assert.deepEqual([at(iceSheet).ice, at(northern).ice], [1, 0]);
  const almost = [0.5, 0, -0.75, -1.5].map(Tmax => at(warmer(iceSheet, 9 + Tmax)).ice);
  assert.deepEqual(almost, [0, 0, 0.5, 1]);
});

test('leaves and grass follow warmth, water and a dry summer', () => {
  const months = [january, april, july].map(date => at(mild, date));
  assert.ok(months[0]!.leaf < months[1]!.leaf && months[1]!.leaf < months[2]!.leaf);
  const dry = [january, july].map(date => at(drySummer, date));
  assert.ok(dry[0]!.leaf > 0.8 && dry[1]!.leaf > 0.8 && dry[1]!.moisture < dry[0]!.moisture);
  assert.ok(dry[0]!.topWater > 45 && dry[1]!.green < 0.05);
  assert.deepEqual([dry[0]!.drySummer, at(monsoon).drySummer, at(mild).drySummer], [1, 0, 0]);
  assert.ok(dry[0]!.evergreen > at(warmer(monsoon, 8)).evergreen); // the same coldest month
  assert.ok(at(savanna, day(3)).green < 0.05 && at(savanna, day(9)).green === 1);
  const { leaf, green, evergreen, floor, needle } = at(rainForest);
  assert.deepEqual([leaf, green, evergreen, floor, needle], [1, 1, 1, 1, 0]);
  assert.ok(at(rainForest).tall > 1.7 && at(northern).tall === 1 && at(northern).needle === 1);
});

test('the same summer comes half a year later in the south', () => {
  for (const c of [monsoon, drySummer, mild, northern]) {
    const north = at(c, july), south = at(halfYearLater(c), january), winter = at(halfYearLater(c), july);
    assert.deepEqual([south.class, south.A, south.humidity, south.drySummer], [north.class, north.A, north.humidity, north.drySummer]);
    near(south.T30, north.T30, 0.5);
    near(south.leaf, north.leaf, 0.05);
    near(south.green, north.green, 0.1);
    near(south.snowLine, north.snowLine, 150);
    assert.ok(winter.T30 < south.T30 - 8);
  }
});

test('fields need warmth, rain and a group that has them', () => {
  assert.deepEqual([monsoon, drySummer, mild, savanna].map(c => at(c).fields), [true, true, true, true]);
  assert.deepEqual([iceSheet, northern, desert, rainForest].map(c => at(c).fields), [false, false, false, false]);
  assert.deepEqual([31, 32].map(rain => at(climate(every(20), every(rain))).fields), [false, true]); // A of 0.69 and 0.71
});

test('paddies need three warm wet months inside the box', () => {
  const wet = climate([15, 15, 15, 15, 15, 21, 21, 21, 15, 15, 15, 15], [50, 50, 50, 50, 50, 100, 200, 101, 50, 50, 50, 50]);
  const allows = (c: Climate, lat = 30, lon = 100) => at(c, december, { lat, lon }).paddy;
  assert.equal(allows(wet), true);
  assert.equal(allows({ ...wet, rain: wet.rain.map((value, month) => month === 7 ? 100 : value) }), false);
  assert.equal(allows({ ...wet, t: wet.t.map((value, month) => month === 5 ? 20 : value) }), false);
  assert.equal(allows(halfYearLater(wet), -30), true); // December to February
  assert.deepEqual([[45.9, 100], [46, 100], [30, 65], [30, 65.1], [30, 149.9], [30, 150]].map(([lat, lon]) => allows(wet, lat, lon)), [true, false, false, true, true, false]);
});

// Numbers that pictures are drawn from, with their whole range.
const visible = { treeFit: 1, drySummer: 1, moisture: 1, green: 1, leaf: 1, evergreen: 1, needle: 1, thin: 1, tall: 1, floor: 1, ice: 1, winter: 1, greenLine: 3000 } as const;
function assertGradual(steps: Iterable<Season>, part: number, what: string): void {
  let last: Season | undefined;
  for (const season of steps) {
    if (last) for (const [key, whole] of Object.entries(visible) as [keyof typeof visible, number][]) {
      // In a desert a fraction of a mm decides which season is the dry one.
      if (key === 'drySummer' && season.humidity < climateValues.classes.desert) continue;
      assert.ok(Math.abs(season[key] - last[key]) <= part * whole, `${what}: ${key} goes from ${last[key]} to ${season[key]} at ${last.class} to ${season.class}`);
    }
    last = season;
  }
}
function* path(from: Climate, to: Climate, steps: number, date: Date): Generator<Season> {
  const between = (a: readonly number[], b: readonly number[], part: number) => a.map((value, month) => value + (b[month]! - value) * part);
  for (let i = 0; i <= steps; i++) yield at(climate(between(from.t, to.t, i / steps), between(from.rain, to.rain, i / steps)), date);
}

test('nothing jumps on the way from one climate to another', () => {
  const ways = { monsoon: [monsoon, mild], mild: [mild, drySummer], drySummer: [drySummer, desert], desert: [desert, savanna], savanna: [savanna, rainForest], northern: [northern, monsoon], ice: [iceSheet, northern], south: [monsoon, halfYearLater(monsoon)], dry: [drySummer, halfYearLater(drySummer)] } as const;
  for (const [name, [from, to]] of Object.entries(ways)) for (const date of [january, april, july, december]) assertGradual(path(from, to, 1000, date), 0.05, name);
});

test('nothing jumps where a forest climate becomes steppe', () => {
  const steps = Array.from({ length: 201 }, (_, i) => at(climate(every(20), every(35 + i * 0.1)), july));
  assert.deepEqual([steps[0]!.group, steps.at(-1)!.group], [7, 9]);
  assertGradual(steps, 0.02, 'aridity');
});

test('nothing jumps from one day to the next', () => {
  for (const c of [monsoon, drySummer, mild, northern, savanna, desert]) {
    const days = Array.from({ length: 366 }, (_, i) => at(c, new Date(Date.UTC(2026, 0, 1 + i))));
    assertGradual(days, 0.13, days[0]!.class);
    // A day leaves the window as another enters it, up to two months later as February is short.
    const most = Math.max(...c.t.flatMap((value, month) => [1, 2].map(later => Math.abs(value - c.t[(month + later) % 12]!)))) / 30;
    days.slice(1).forEach((season, i) => near(season.T30, days[i]!.T30, most + 1e-9));
  }
});
