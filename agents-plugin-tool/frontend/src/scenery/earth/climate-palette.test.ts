import test from 'node:test';
import assert from 'node:assert/strict';
import { climateGroups } from './climate-blend.ts';
import type { ClimateGroup } from './climate-class.ts';
import { paletteOf, plantKinds } from './climate-palette.ts';
import type { Colour, Palette } from './climate-palette.ts';
import { surveyDates, surveySites } from './climate-survey-fixture.ts';
import type { Climate } from './climate.ts';
import { seasonOf } from './season.ts';
import type { Season } from './season.ts';

const nowhere = { lat: 10, lon: 20 };
const climate = (t: readonly number[], rain: readonly number[], height = 0): Climate => ({ source: 'direct', cellHeight: height, height, t, rain });
const every = (value: number) => Array<number>(12).fill(value);
const day = (month: number, date = 27) => new Date(Date.UTC(2026, month - 1, date));
const january = day(1), march = day(3), april = day(4), july = day(7), december = day(12), days = [january, april, july, december];
const at = (c: Climate, date = july) => seasonOf(c, nowhere, date);
const look = (c: Climate, date = july) => paletteOf(at(c, date));
const warmer = (c: Climate, by: number): Climate => ({ ...c, t: c.t.map(value => value + by) });
const wetter = (c: Climate, by: number): Climate => ({ ...c, rain: c.rain.map(value => value * by) });
const halfYearLater = (c: Climate): Climate => ({ ...c, t: [...c.t.slice(6), ...c.t.slice(0, 6)], rain: [...c.rain.slice(6), ...c.rain.slice(0, 6)] });
const near = (value: number, expected: number, tolerance: number, what = '') => assert.ok(Math.abs(value - expected) <= tolerance, `${what} ${value} is not ${expected} within ${tolerance}`);
const nearColour = (value: Colour, expected: readonly number[], what = '') => value.forEach((part, i) => near(part, expected[i]!, 1e-4, what));

// One climate in the middle of each group.
const monsoon = climate([-3, 0, 5, 11, 17, 21, 24, 25, 20, 13, 6, -1], [22, 30, 46, 80, 90, 130, 280, 240, 150, 60, 42, 22], 200);
const tundra = climate([-28, -27, -24, -15, -4, 4, 7, 6, 1, -8, -18, -25], every(30));
const northern = climate([-20, -17, -9, 0, 8, 14, 17, 14, 7, -1, -12, -18], every(45));
const mild = climate([4, 4, 6, 9, 12, 15, 17, 17, 14, 11, 7, 5], [60, 50, 50, 50, 55, 60, 60, 65, 60, 70, 65, 65]);
const warmWet = climate([8, 9, 13, 18, 22, 25, 28, 28, 24, 19, 14, 9], [60, 90, 150, 180, 220, 260, 180, 180, 110, 60, 60, 50]);
const drySummer = climate([5, 6, 9, 13, 18, 23, 26, 26, 21, 15, 10, 6], [90, 80, 65, 50, 30, 10, 3, 5, 25, 65, 85, 95]);
const steppe = climate([0, 2, 7, 13, 18, 23, 26, 25, 19, 13, 6, 2], every(28));
const desert = climate([12, 14, 19, 25, 31, 35, 37, 37, 33, 27, 19, 13], [8, 6, 5, 4, 1, 0, 0, 0, 0, 1, 5, 8]);
const savanna = climate([24, 25, 27, 28, 28, 27, 26, 26, 26, 27, 26, 24], [1, 1, 2, 20, 70, 150, 250, 280, 210, 90, 10, 1]);
const rainForest = climate(every(26), every(200));
const centres: Readonly<Record<ClimateGroup, Climate>> = { 1: tundra, 2: northern, 3: monsoon, 4: mild, 5: warmWet, 6: drySummer, 7: steppe, 8: desert, 9: savanna, 10: rainForest };

const total = (values: readonly number[]) => values.reduce((sum, value) => sum + value, 0);
const sharesOf = ({ plants }: Palette) => plantKinds.map(kind => plants[kind].share);
const heaviest = ({ weights }: Palette) => climateGroups.reduce((best, group) => weights[group] > weights[best] ? group : best);

/** All numbers of a palette that can be drawn. The height of a kind counts as far as there is any of it. */
function numbersOf(palette: Palette): Map<string, number> {
  const numbers = new Map<string, number>(climateGroups.map(group => [`weight ${group}`, palette.weights[group]]));
  for (const kind of plantKinds) {
    const { share, height } = palette.plants[kind];
    numbers.set(`${kind} share`, share).set(`${kind} least height`, share * height[0] / 40).set(`${kind} most height`, share * height[1] / 40);
  }
  for (const part of ['cover', 'ground', 'land', 'water'] as const) for (const [name, value] of Object.entries(palette[part]) as [string, number | Colour][]) {
    (typeof value === 'number' ? [value] : value).forEach((each, i) => numbers.set(`${part} ${name} ${i}`, each));
  }
  return numbers.set('reference', palette.reference).set('turquoise', palette.turquoiseFit).set('dry rivers', palette.dryRivers);
}
function assertGradual(seasons: Iterable<Season>, most: number, what: string): void {
  let last: Map<string, number> | undefined, name = '';
  for (const season of seasons) {
    const next = numbersOf(paletteOf(season));
    if (last) for (const [key, value] of next) {
      const before: number = last.get(key)!;
      if (!(Math.abs(value - before) <= most)) assert.fail(`${what}, ${key} goes from ${before} to ${value} at ${name} to ${season.class}`);
    }
    last = next;
    name = season.class;
  }
}

function assertWhole(palette: Palette, what: string): void {
  near(total(climateGroups.map(group => palette.weights[group])), 1, 1e-12, `${what}: weights`);
  near(total(sharesOf(palette)), 1, 1e-12, `${what}: plants`);
  near(palette.ground.grass + palette.ground.bare, 1, 1e-12, `${what}: ground`);
  for (const [key, value] of numbersOf(palette)) assert.ok(value >= 0 && (value <= 1 || key.startsWith('land rockTint')), `${what}: ${key} is ${value}`);
  for (const kind of plantKinds) assert.ok(palette.plants[kind].height[0] <= palette.plants[kind].height[1], `${what}: ${kind}`);
}

test('in the middle of a group only that group counts, on either side of the equator', () => {
  for (const group of climateGroups) for (const c of [centres[group], halfYearLater(centres[group])]) for (const date of days) {
    const season = at(c, date), palette = paletteOf(season);
    assert.equal(season.group, group);
    near(palette.weights[group], 1, 1e-9, `group ${group}`);
    assertWhole(palette, `group ${group}`);
  }
});

test('plants of each group, with all four kinds of groups 5 and 9', () => {
  const expected: Readonly<Record<ClimateGroup, readonly number[]>> = {
    1: [0, 0, 0, 0, 1], 2: [0.2, 0, 0.8, 0, 0], 3: [0.65, 0, 0.35, 0, 0], 4: [0.65, 0.1, 0.25, 0, 0], 5: [0.25, 0.5, 0.2, 0.05, 0],
    6: [0, 0.45, 0.3, 0, 0.25], 7: [0.1, 0, 0, 0, 0.9], 8: [0, 0, 0, 0, 1], 9: [0.6, 0.25, 0, 0.05, 0.1], 10: [0, 0.85, 0, 0.15, 0],
  };
  for (const group of climateGroups) sharesOf(look(centres[group])).forEach((share, i) => near(share, expected[group][i]!, 1e-9, `${plantKinds[i]} in group ${group}`));
  const { E, S } = look(rainForest).plants;
  near(E.height[0], 20, 1e-9);
  near(E.height[1], 40, 1e-9);
  assert.deepEqual([S.share, S.height], [0, [0, 0]]);
});

test('evergreen broadleaf takes the part of conifers where no month is cool', () => {
  const warm = look(warmer(warmWet, 7)), cool = look(warmWet);
  assert.equal(at(warmer(warmWet, 7)).group, 5);
  assert.ok(warm.plants.C.share < 0.05 && warm.plants.E.share > 0.6);
  near(warm.plants.C.share + warm.plants.E.share, cool.plants.C.share + cool.plants.E.share, 0.1);
});

test('groves, shrubs and bare ground', () => {
  const trees = climateGroups.map(group => look(centres[group]).cover.trees);
  [0, 0.4, 0.067, 0.08, 0.1, 0.04, 0, 0, 0.12, 0.6].forEach((share, i) => near(trees[i]!, share, 1e-9, `group ${i + 1}`));
  assert.ok(look(steppe).cover.shrubs > 0.02 && look(desert).cover.shrubs < 0.01);
  const bare = (c: Climate, date = july) => look(c, date).ground.bare;
  near(bare(tundra), 0.35, 1e-9);
  near(bare(desert), 1, 1e-9);
  near(bare(rainForest), 0, 1e-9);
  assert.ok(bare(steppe) >= 0.55);
  near(bare(savanna, march), 0.16, 1e-3);
  near(bare(savanna, day(9)), 0, 1e-9);
});

test('colours are linear, with the tints of the trial', () => {
  // By hand from B6A070: 0.4678, 0.3515, 0.1620 linear with a light of 0.3655, then 26 % grey and 0.27 of it.
  nearColour(look(steppe).land.straw, [0.1191, 0.0959, 0.0580], 'straw');
  nearColour(look(steppe).land.rock, [0.2961, 0.2232, 0.1500], 'rock');
  const { land, water } = look(rainForest);
  nearColour(land.grass, land.green, 'wet grass');
  nearColour(look(steppe, january).land.grass, look(steppe, january).land.straw, 'winter grass');
  assert.deepEqual([land.sand, land.gravel, water.milky, water.turquoise], [look(tundra).land.sand, look(desert).land.gravel, look(mild).water.milky, look(steppe).water.turquoise]);
  nearColour(look(desert).land.stones, land.gravel, 'desert gravel');
  assert.ok(water.deep[2] < water.shallow[2] && water.turquoise[2] > water.shallow[2]);
  assert.deepEqual([rainForest, savanna, warmWet, mild].map(c => look(c).turquoiseFit), [1, 1, 0, 0]);
  assert.deepEqual([look(desert).dryRivers, look(rainForest).dryRivers], [1, 0]);
});

test('the accepted winter keeps its original look, whatever its class', () => {
  const classes = new Set<string>();
  for (let by = 0; by <= 7; by += 0.5) for (const date of days) {
    const season = at(warmer(monsoon, by), date), { reference, plants, land } = paletteOf(season);
    assert.equal(reference, 1, `${season.class} by ${by}`);
    near(plants.B.share, 0.65, 1e-12);
    land.rockTint.forEach(factor => near(factor, 1, 1e-12));
    classes.add(season.class);
  }
  assert.deepEqual([...classes], ['Dwa', 'Cwa']);
});

test('the original look is kept at least as far as the accepted winter holds', () => {
  for (const spot of surveySites) for (const date of surveyDates) {
    const season = seasonOf(climate(spot.t, spot.rain, spot.cellHeight), spot, date), { reference } = paletteOf(season);
    assert.ok(reference >= season.winter, `${spot.id}: ${reference} under ${season.winter}`);
    if (['f1t', 'ywtownt', 'ywtown-at', 'gwsea-at'].includes(spot.id)) assert.equal(reference, 1, spot.id);
  }
  for (const group of climateGroups) if (group !== 3) near(look(centres[group], december).reference, 0, 1e-9, `group ${group}`);
});

test('real climates are whole and led by their own group', () => {
  for (const spot of surveySites) for (const date of surveyDates) {
    const season = seasonOf(climate(spot.t, spot.rain, spot.cellHeight), spot, date), palette = paletteOf(season);
    assertWhole(palette, spot.id);
    // The sea near Busan has the class of group 5 and the accepted winter.
    assert.equal(heaviest(palette), spot.id === 'gwsea-at' ? 3 : season.group, `${spot.id} of class ${season.class}`);
  }
});

const between = (from: Climate, to: Climate, part: number): Climate => climate(from.t.map((value, month) => value + (to.t[month]! - value) * part), from.rain.map((value, month) => value + (to.rain[month]! - value) * part));
/** In steps of at most 0.04 °C and 0.25 mm in any month. */
function* path(from: Climate, to: Climate, date: Date): Generator<Season> {
  const farthest = (a: readonly number[], b: readonly number[]) => Math.max(...a.map((value, month) => Math.abs(value - b[month]!)));
  const steps = Math.ceil(Math.max(farthest(from.t, to.t) / 0.04, farthest(from.rain, to.rain) / 0.25));
  for (let i = 0; i <= steps; i++) yield at(between(from, to, i / steps), date);
}

test('nothing jumps on the way from any group to any other', () => {
  for (const from of climateGroups) for (const to of climateGroups) {
    if (to > from) assertGradual(path(centres[from], centres[to], july), 0.05, `${from} to ${to}`);
  }
  for (const c of [monsoon, mild, drySummer, warmWet, savanna]) assertGradual(path(c, halfYearLater(c), july), 0.05, 'to the south');
});

/** The classes just before and after the first change along a path, and the palettes there. */
function border(what: string, step: (part: number) => Climate, classes: readonly [string, string]): readonly [Palette, Palette] {
  let low = 0, high = 1;
  assert.deepEqual([at(step(0)).class, at(step(1)).class], classes, what);
  while (high - low > 1e-9) {
    const middle = (low + high) / 2;
    if (at(step(middle)).class === classes[0]) low = middle; else high = middle;
  }
  const sides = [look(step(low)), look(step(high))] as const, after = numbersOf(sides[1]);
  assert.equal(at(step(high)).class, classes[1], what);
  for (const [key, value] of numbersOf(sides[0])) near(after.get(key)!, value, 1e-5, `${what}: ${key}`);
  return sides;
}
const along = (from: Climate, to: Climate) => (part: number) => between(from, to, part);

test('both sides of a border look the same, halfway between the groups', () => {
  // Even warmth and rain: the dryness limit is 540 mm at 20 degrees.
  const [arid] = border('A of 0.5', part => climate(every(20), every(20 + 5 * part)), ['BWh', 'BSh']);
  near(arid.weights[7], 0.5, 1e-4);
  near(arid.weights[8], 0.5, 1e-4);
  const [dry] = border('A of 1', part => climate(every(20), every(44 + 2 * part)), ['BSh', 'Aw']);
  near(dry.weights[7], 0.5, 1e-4);
  near(dry.weights[9], 0.5, 1e-4);
  near(dry.plants.S.share, (0.9 + 0.1) / 2, 1e-4);
  const [polar] = border('warmest month of 10', along(wetter(tundra, 3), wetter(northern, 3)), ['ET', 'Dfc']);
  near(polar.weights[1], 0.5, 1e-4);
  // No steppe comes between a wet tundra and its forest, and its shrubs stay low.
  near(polar.weights[7], 0, 1e-9);
  near(polar.weights[2], 0.5, 1e-4);
  near(polar.plants.S.height[1], 1, 1e-9);
  near(polar.plants.C.height[1], 18, 1e-9);
  const [winter] = border('coldest month of 0', part => climate(mild.t.map((value, month) => month < 2 ? value - 3 - 2 * part : value), mild.rain), ['Cfb', 'Dfb']);
  near(winter.weights[3], 0.5, 1e-4);
  near(winter.weights[4], 0.5, 1e-4);
  const [summer] = border('warmest month of 22', part => climate(mild.t.map(value => value + 4 + 2 * part), wetter(mild, 1.5).rain), ['Cfb', 'Cfa']);
  near(summer.weights[4], 0.5, 1e-4);
  near(summer.weights[5], 0.5, 1e-4);
  const [tropical] = border('coldest month of 18', part => climate([17, 17, 18, 20, 22, 24, 25, 25, 24, 22, 20, 18].map(value => value + 2 * part), every(150)), ['Cfa', 'Af']);
  near(tropical.weights[5], 0.5, 1e-4);
  near(tropical.weights[10], 0.5, 1e-4);
  const [rain] = border('driest month of 60', part => climate(every(26), [55 + 10 * part, 55 + 10 * part, 55 + 10 * part, ...every(85).slice(3)]), ['Aw', 'Af']);
  near(rain.weights[9], 0.5, 1e-4);
  const [long] = border('fourth month of 10', part => climate([-20, -17, -9, 0, 9 + 2 * part, 14, 17, 14, 7, -1, -12, -18], every(45)), ['Dfc', 'Dfb']);
  near(long.weights[2], 0.5, 1e-4);
  near(long.weights[3], 0.5, 1e-4);
  border('dry summer', along(mild, { ...mild, rain: drySummer.rain }), ['Cfb', 'Csb']);
  border('dry winter', part => climate(mild.t, [12 - 6 * part, ...every(90).slice(1)]), ['Cfb', 'Cwb']);
});

test('a dry winter moves a mild climate from group 4 to 5, on both sides of the equator', () => {
  const north = (part: number) => climate(mild.t, [12 - 6 * part, ...every(90).slice(1)]);
  for (const [side, step] of [['north', north], ['south', (part: number) => halfYearLater(north(part))]] as const) {
    const [edge] = border(`dry winter in the ${side}`, step, ['Cfb', 'Cwb']), wet = look(step(0)), dry = look(step(1));
    near(edge.weights[4], 0.5, 1e-4, side);
    near(edge.weights[5], 0.5, 1e-4, side);
    assert.deepEqual([wet.weights[4], wet.weights[5], dry.weights[4], dry.weights[5]], [1, 0, 0, 1], side);
  }
});

test('all kinds of groups 5 and 9 come through where they meet a neighbour', () => {
  for (const [c, beside, part, groups] of [[warmWet, savanna, 0.6, [5, 9]], [savanna, rainForest, 0.25, [9, 10]], [warmWet, mild, 0.5, [5, 4]]] as const) {
    const palette = look(between(c, beside, part)), shares = sharesOf(palette);
    for (const group of groups) assert.ok(palette.weights[group] > 0.1, `${palette.weights[group]} of group ${group}`);
    near(total(shares), 1, 1e-12);
    assert.ok(shares.filter(share => share > 0).length >= 4, shares.join(' '));
  }
});

test('plants and earth stay through the year while grass turns, without a jump', () => {
  for (const group of climateGroups) {
    const c = centres[group], seasons = Array.from({ length: 366 }, (_, i) => at(c, new Date(Date.UTC(2026, 0, 1 + i)))), first = paletteOf(seasons[0]!);
    for (const season of seasons) {
      const { weights, plants, cover, land } = paletteOf(season);
      assert.deepEqual({ weights, plants, cover, earth: land.earth }, { weights: first.weights, plants: first.plants, cover: first.cover, earth: first.land.earth });
    }
    assertGradual(seasons, 0.03, `days in group ${group}`);
  }
  assert.ok(look(savanna, day(9)).land.grass[0] < look(savanna, march).land.grass[0]);
});
