import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';
import { checkPlace, checkSketch } from './check.ts';
import { climateOfPlace, coverAt, coverOf, groundKinds } from './climate-cover.ts';
import type { Cover, PlaceClimate } from './climate-cover.ts';
import { plantKinds } from './climate-palette.ts';
import type { Plants } from './climate-plants.ts';
import { surveyDates, surveySites } from './climate-survey-fixture.ts';
import { climateTable } from './climate-table.ts';
import { climateValues } from './climate-values.ts';
import type { Climate, ClimateTable } from './climate.ts';
import type { Answer, Site } from './cover.ts';
import { landKinds } from './place.ts';
import type { HeightGrid, Land, Outline, Place, Point, Road, Sketch, WaterArea, WaterLine } from './place.ts';

// Small made-up places and spots. Only the last test reads the table that ships.

const home: Point = { lat: 37.2, lon: 128.5 }, south: Point = { lat: -37.2, lon: 128.5 };
const every = (value: number) => Array<number>(12).fill(value);
const day = (month: number) => new Date(Date.UTC(2026, month - 1, 27));
const january = day(1), july = day(7), december = day(12), days = [january, day(4), july, december];

type Weather = { t: readonly number[]; rain: readonly number[] };
const monsoon: Weather = { t: [-3, 0, 5, 11, 17, 21, 24, 25, 20, 13, 6, -1], rain: [22, 30, 46, 80, 90, 130, 280, 240, 150, 60, 42, 22] };
const tundra: Weather = { t: [-28, -27, -24, -15, -4, 4, 7, 6, 1, -8, -18, -25], rain: every(30) };
const northern: Weather = { t: [-20, -17, -9, 0, 8, 14, 17, 14, 7, -1, -12, -18], rain: every(45) };
const mild: Weather = { t: [4, 4, 6, 9, 12, 15, 17, 17, 14, 11, 7, 5], rain: [60, 50, 50, 50, 55, 60, 60, 65, 60, 70, 65, 65] };
const warmWet: Weather = { t: [8, 9, 13, 18, 22, 25, 28, 28, 24, 19, 14, 9], rain: [60, 90, 150, 180, 220, 260, 180, 180, 110, 60, 60, 50] };
const drySummer: Weather = { t: [5, 6, 9, 13, 18, 23, 26, 26, 21, 15, 10, 6], rain: [90, 80, 65, 50, 30, 10, 3, 5, 25, 65, 85, 95] };
const steppe: Weather = { t: [0, 2, 7, 13, 18, 23, 26, 25, 19, 13, 6, 2], rain: every(28) };
const desert: Weather = { t: [12, 14, 19, 25, 31, 35, 37, 37, 33, 27, 19, 13], rain: [8, 6, 5, 4, 1, 0, 0, 0, 0, 1, 5, 8] };
const savanna: Weather = { t: [24, 25, 27, 28, 28, 27, 26, 26, 26, 27, 26, 24], rain: [1, 1, 2, 20, 70, 150, 250, 280, 210, 90, 10, 1] };
const rainForest: Weather = { t: every(26), rain: every(200) };
const iceSheet: Weather = { t: [-40, -38, -35, -28, -18, -11, -8, -11, -20, -28, -34, -38], rain: every(20) };
const weathers = { tundra, northern, monsoon, mild, warmWet, drySummer, steppe, desert, savanna, rainForest, iceSheet };

/** This weather at 100 m, moved to other heights as the table does. */
const tableOf = ({ t, rain }: Weather): ClimateTable => ({
  at: (_, height): Climate => ({ source: 'nearest', cellHeight: 100, height, t: t.map(value => value - (height - 100) * climateValues.lapse), rain }),
});

function grid(height: (east: number, north: number) => number | undefined): HeightGrid {
  const side = 101, spacing = 10, samples = new Float32Array(side * side), noData = -32768;
  for (let row = 0; row < side; row++) for (let column = 0; column < side; column++) samples[row * side + column] = height(column * spacing - 500, 500 - row * spacing) ?? noData;
  return { west: -500, north: 500, spacing, width: side, height: side, noData, samples };
}

function place(parts: Partial<Place> = {}, eye = home, height: Parameters<typeof grid>[0] = () => 100): Place {
  const credit = { text: 'Made-up survey', retrieved: '2026-12-27T10:00:00Z' };
  return checkPlace({
    stage: 'complete', version: 1, generation: 1, point: eye,
    view: { eye, altitude: 200, bearing: 0, pitch: -5, halfAngle: 44, near: 4000, far: 30_000, nearRound: 1300, farRound: 6000 },
    credits: { shapes: credit, heights: credit }, grids: [grid(height)],
    roads: [], railways: [], waterLines: [], waterAreas: [], buildings: [], land: [], places: [], ...parts,
  });
}
const sketchOf = ({ buildings: _buildings, land: _land, places: _places, ...rest }: Place): Sketch => checkSketch({ ...rest, stage: 'sketch' });

const square = (west: number, southEdge: number, size: number): Outline =>
  ({ outer: [west, southEdge, west + size, southEdge, west + size, southEdge + size, west, southEdge + size, west, southEdge], holes: [] });
const line = (path: number[]) => ({ path, nodes: path.slice(path.length / 2).map((_, i) => i), crossing: 'ground' as const, level: 0 });
const road = (kind: Road['kind'], path: number[]): Road => ({ ...line(path), kind, ramp: false });
const flow = (kind: WaterLine['kind'], path: number[], intermittent = false): WaterLine => ({ ...line(path), kind, intermittent });
const water = (kind: WaterArea['kind'], outline: Outline, intermittent = false): WaterArea => ({ ...outline, kind, intermittent });
const land = (kind: Land['kind'], outline: Outline): Land => ({ ...outline, kind });

function base(weather: Weather, date = july, point = home, height = 100): PlaceClimate {
  const found = climateOfPlace(tableOf(weather), place({}, point, () => height), date);
  assert.ok(found);
  return found;
}
/** Level open ground at the height of the season, with nothing on the map. */
const spot = (parts: Partial<Site> = {}): Site => ({ east: 0, north: 0, height: 100, slope: 0, relief: 0, land: [], building: false, ...parts });
const village: Partial<Site> = { settlementDistance: 400 };

const near = (value: number, expected: number, within = 1e-9, what = '') => assert.ok(Math.abs(value - expected) <= within, `${what} ${value} is not ${expected} within ${within}`);
const total = (values: readonly number[]) => values.reduce((sum, value) => sum + value, 0);
const sharesOf = (plants: Plants) => plantKinds.map(kind => plants[kind].share);

function* answersOf(value: unknown, path = ''): Generator<[string, Answer<unknown>]> {
  if (typeof value !== 'object' || value === null) return;
  if ('reason' in value && 'source' in value) yield [path, value as Answer<unknown>];
  else for (const [key, each] of Object.entries(value)) if (key !== 'site') yield* answersOf(each, `${path}.${key}`);
}
/** All that can be drawn. A height counts as far as there is any of its kind. */
function numbersOf(cover: Cover): Map<string, number> {
  const numbers = new Map<string, number>();
  const add = (path: string, value: unknown): void => {
    if (typeof value === 'number') numbers.set(path, value);
    else if (typeof value === 'object' && value !== null) for (const [key, each] of Object.entries(value)) {
      if (key === 'height') (each as number[]).forEach((height, i) => numbers.set(`${path}.height.${i}`, height * (value as { share: number }).share / 40));
      else add(`${path}.${key}`, each);
    }
  };
  for (const [path, { value }] of answersOf(cover)) add(path, value);
  return numbers;
}
function assertWhole(cover: Cover, what: string): void {
  near(total(groundKinds.map(kind => cover.ground.value[kind])), 1, 1e-12, `${what}: ground`);
  for (const stand of ['wood', 'riverside', 'open'] as const) near(total(sharesOf(cover.plants.value[stand])), 1, 1e-12, `${what}: ${stand}`);
  for (const [path, value] of numbersOf(cover)) assert.ok(value >= 0 && (value <= 1 || path.includes('rockTint')), `${what}: ${path} is ${value}`);
  for (const [path, { source, reason }] of answersOf(cover)) assert.ok((source === 'map' || source === 'rule') && reason.length > 3, `${what}: ${path}`);
}
function assertGradual(covers: Iterable<Cover>, most: number, what: string, except?: RegExp): void {
  let last: Map<string, number> | undefined, step = 0;
  for (const cover of covers) {
    const next = numbersOf(cover);
    if (last) for (const [path, value] of next) {
      if (except?.test(path)) continue;
      const before: number = last.get(path)!;
      if (!(Math.abs(value - before) <= most)) assert.fail(`${what}, ${path} goes from ${before} to ${value} at step ${step}`);
    }
    last = next;
    step++;
  }
}
const sweep = function* (from: number, to: number, count: number, cover: (value: number) => Cover): Generator<Cover> {
  for (let i = 0; i <= count; i++) yield cover(from + (to - from) * i / count);
};

test('a sketch and the complete place get the same climate, at the point asked for', () => {
  const full = place({ land: [land('ice', square(-500, -500, 1000))] }, home, east => 100 + east), target = { lat: home.lat, lon: home.lon + 0.003 };
  for (const point of [undefined, target]) {
    const whole = climateOfPlace(tableOf(monsoon), full, january, point)!, sketch = climateOfPlace(tableOf(monsoon), sketchOf(full), january, point)!;
    assert.deepEqual(sketch, whole);
    assert.equal(whole.season.climate.height, whole.ground.height);
    assert.deepEqual(whole.point, point ?? home);
    // Without a spot the cover is that of the point, not of the eye.
    assert.deepEqual(coverAt(full, sketch), coverAt(full, whole, whole.ground.east, whole.ground.north));
    assert.equal(coverAt(full, whole)!.site.height, whole.ground.height);
  }
  assert.ok(climateOfPlace(tableOf(monsoon), full, january, target)!.ground.height > 300);
});

test('the season is asked for once, and unknown heights give nothing', () => {
  const here = place({}, home, east => east > 300 ? undefined : 100), table = tableOf(mild), asked: number[] = [];
  const found = climateOfPlace({ at: (point, height) => { asked.push(height); return table.at(point, height); } }, here, july)!;
  for (const east of [-200, 0, 200]) assert.equal(coverAt(here, found, east, 0)!.climate, 'nearest');
  assert.deepEqual(asked, [100]);
  assert.equal(coverAt(here, found, 400, 0), undefined);
  assert.equal(climateOfPlace(table, here, july, { lat: home.lat, lon: home.lon + 0.005 }), undefined);
  assert.throws(() => climateOfPlace(table, here, new Date(NaN)), RangeError);
});

test('every climate gives whole answers with a source and a reason, for every kind on the map', () => {
  for (const [name, weather] of Object.entries(weathers)) for (const date of days) {
    const climate = base(weather, date);
    for (const kind of [undefined, ...landKinds]) for (const parts of [{}, { building: true }, { slope: 0.6 }, { slope: undefined, relief: undefined }, { area: { kind: 'lake', intermittent: false } }, { flow: { kind: 'river', intermittent: true } }] as Partial<Site>[]) {
      assertWhole(coverOf(climate, spot({ land: kind ? [kind] : [], ...parts })), `${name} with ${kind}`);
    }
  }
});

test('the map comes before every rule', () => {
  const surfaces = { sand: 'sand', rock: 'rock', ice: 'ice', wetland: 'wetland', wood: 'wood', grass: 'grass', farmland: 'farmland', orchard: 'orchard', residential: 'settled', commercial: 'settled', industrial: 'settled' } as const;
  for (const weather of [desert, rainForest, iceSheet, monsoon]) for (const slope of [0, 0.6]) for (const [kind, surface] of Object.entries(surfaces)) {
    const cover = coverOf(base(weather), spot({ land: [kind as Land['kind']], slope, waterDistance: 10 }));
    assert.deepEqual([cover.surface.value, cover.surface.source], [surface, 'map'], kind);
    assert.equal(cover.wood.value, kind === 'wood' ? 1 : 0, kind);
    assert.equal(cover.wood.source, 'map');
    if (kind !== 'grass') assert.deepEqual([cover.riverside.value, cover.groves.value.trees, cover.groves.value.shrubs], [0, 0, 0], kind);
    if (kind === 'sand' || kind === 'rock' || kind === 'wetland') assert.deepEqual([cover.ground.value[kind], cover.ground.source, cover.ice.value], [1, 'map', 0], kind);
    // Only woods and glaciers can have a rock wall by rule.
    else if (kind !== 'wood' && kind !== 'ice') assert.equal(cover.ground.value.rock, 0, kind);
    if (kind === 'ice') assert.deepEqual([cover.ice.value, cover.ice.source, cover.building.ice.value], [1, 'map', 1]);
    if (surface === 'settled') assert.equal(cover.ice.value, 0);
  }
  // A kind that says nothing leaves the ground to the rules.
  const open = coverOf(base(monsoon), spot()), other = coverOf(base(monsoon), spot({ land: ['other'] }));
  assert.deepEqual({ ...other, site: open.site }, open);
});

test('where the map has more than one kind', () => {
  const at = (parts: Partial<Site>) => coverOf(base(mild), spot(parts));
  assert.equal(at({ land: ['residential', 'farmland'] }).surface.value, 'farmland');
  assert.equal(at({ land: ['wood', 'ice'] }).wood.value, 0);
  const swamp = at({ land: ['wood', 'wetland', 'grass'] });
  assert.deepEqual([swamp.surface.value, swamp.ground.value.wetland, swamp.wood.value], ['wetland', 1, 1]);
  const pier = at({ building: true, area: { kind: 'sea', intermittent: false } });
  assert.deepEqual([pier.surface.value, pier.water!.kind.value], ['building', 'sea']);
  assert.equal(at({ land: ['ice'], area: { kind: 'sea', intermittent: false } }).water, undefined);
  assert.equal(at({ land: ['ice'], area: { kind: 'sea', intermittent: false } }).ice.value, 1);
  const lake = at({ land: ['wood', 'farmland'], area: { kind: 'lake', intermittent: false } });
  assert.deepEqual([lake.surface.value, lake.wood.value, lake.field.value], ['water', 0, false]);
  // Water that stays counts before a bed that dries up.
  assert.equal(at({ area: { kind: 'river', intermittent: true }, flow: { kind: 'stream', intermittent: false } }).water!.kind.value, 'stream');
  assert.equal(at({ area: { kind: 'river', intermittent: true }, flow: { kind: 'stream', intermittent: true } }).water!.kind.value, 'river');
  assert.equal(at({ area: { kind: 'lake', intermittent: false }, flow: { kind: 'river', intermittent: false } }).water!.kind.value, 'lake');
});

test('a mapped wood has trees in every climate, and no shrubs', () => {
  for (const [name, weather] of Object.entries(weathers)) {
    const climate = base(weather), { wood, trees, plants, treeFit } = coverOf(climate, spot({ land: ['wood'] }));
    assert.deepEqual([wood.value, trees.value, trees.source], [1, true, 'map'], name);
    near(plants.value.wood.S.share, 0, 0, name);
    near(total(sharesOf(plants.value.wood)), 1, 1e-12, name);
    for (const kind of plantKinds) if (plants.value.wood[kind].share > 0) assert.ok(plants.value.wood[kind].height[1] >= 12, `${name} ${kind}`);
    // The map adds nothing to what the climate says.
    assert.equal(treeFit.source, 'rule');
  }
  // Where trees stand by climate they are its own trees.
  for (const weather of [monsoon, mild, warmWet, northern, rainForest]) {
    const { palette, plants } = base(weather);
    sharesOf(plants.wood).forEach((share, i) => near(share, sharesOf(palette.plants)[i]!));
  }
  // The same cold and warm woods as in wet climates.
  assert.ok(base(tundra).plants.wood.C.share > 0.7 && base(savanna).plants.wood.B.share > 0.6);
  assert.equal(base(tundra).palette.plants.S.share, 1);
});

test('steep ground is wood where trees stand, else rock and stones', () => {
  const at = (weather: Weather, slope: number, parts: Partial<Site> = {}) => coverOf(base(weather), spot({ slope, ...parts }));
  assert.equal(at(monsoon, 0.15).wood.value, 0);
  near(at(monsoon, 0.24).wood.value, 0.5);
  assert.deepEqual([at(monsoon, 0.35).wood.value, at(monsoon, 0.35).surface.value, at(monsoon, 0.35).surface.source], [1, 'wood', 'rule']);
  assert.equal(at(monsoon, 0.9).ground.value.rock, 0);
  assert.deepEqual([at(monsoon, 1.6).ground.value.rock, at(monsoon, 1.6).wood.value, at(monsoon, 1.6).surface.value], [1, 0, 'rock']);
  for (const dry of [steppe, desert, tundra]) {
    assert.equal(at(dry, 0.35).wood.value, 0);
    near(at(dry, 0.62).ground.value.rock, 0.5);
    assert.ok(at(dry, 0.45).ground.value.stones > 0.6 && at(dry, 0.45).surface.value === 'stones');
    assert.equal(at(dry, 0.9).surface.value, 'rock');
    assert.equal(at(dry, 0.2).ground.value.rock, 0);
  }
  // Open ground on the map stays open on a slope.
  assert.equal(at(monsoon, 0.35, { land: ['grass'] }).wood.value, 0);
  const unknown = coverOf(base(monsoon), spot({ slope: undefined }));
  assert.deepEqual([unknown.wood.value, unknown.ground.value.rock], [0, 0]);
});

test('trees end at their line above the point of the season, and begin again below it', () => {
  // The warmest month has 25 degrees at 100 m, so 10 degrees are 2308 m higher.
  const climate = base(monsoon), at = (height: number) => coverOf(climate, spot({ height, slope: 0.35 })), edge = 100 + 15 / climateValues.lapse;
  near(at(edge).treeFit.value, 0.5);
  assert.deepEqual([at(edge - 10).trees.value, at(edge + 10).trees.value], [true, false]);
  assert.deepEqual([at(1500).wood.value, at(3000).wood.value, at(3000).groves.value.trees], [1, 0, 0]);
  // Turf ends below the trees of a dry winter only in the accepted look. In July it is 3 degrees over them.
  assert.ok(at(2500).ground.value.grass > 0.4 && at(3200).ground.value.grass === 0);
  // Chosen on a cold top, the valley has its wood too.
  const top = base(monsoon, july, home, 2600);
  assert.equal(top.season.trees, false);
  assert.equal(coverOf(top, spot({ height: 1300, slope: 0.35 })).wood.value, 1);
  assert.equal(coverOf(top, spot({ height: 2600 })).treeFit.value, top.season.treeFit);
});

test('trees that stand have the leaves of the temperature there, however badly trees fit', () => {
  // No tree of a desert stands by climate, but those of the map and at water are green in summer.
  const climate = base(desert);
  for (const parts of [{ land: ['wood'] }, { waterDistance: 10 }] as Partial<Site>[]) {
    const { treeFit, leaf, wood, riverside } = coverOf(climate, spot(parts));
    assert.ok(treeFit.value === 0 && wood.value + riverside.value > 0);
    assert.ok(leaf.value > 0.5, `${leaf.value}`);
    assert.equal(leaf.source, 'rule');
  }
  assert.equal(climate.season.leaf, 0);
  // Bare in a cold month, and where the height makes it as cold.
  assert.equal(coverOf(base(northern, january), spot({ land: ['wood'] })).leaf.value, 0);
  assert.equal(coverOf(base(northern), spot({ land: ['wood'], height: 4000 })).leaf.value, 0);
  // Where trees fit, the season has these leaves by as far as they do.
  for (const weather of [monsoon, mild, warmWet]) for (const date of days) {
    const { season } = base(weather, date);
    near(season.treeFit * coverOf(base(weather, date), spot()).leaf.value, season.leaf, 1e-12);
  }
});

const slopeAt = (climate: PlaceClimate, height: number) => coverOf(climate, spot({ height, slope: 0.35 }));

test('a valley below a cold top has the rain for its trees', () => {
  // No month of the cold top has rain for growth, the valley below it has.
  const top = base(monsoon, july, home, 3400), valley = base(monsoon, july, home, 1300);
  near(top.season.Tmax, 3.55);
  assert.equal(top.season.growthRain, 0);
  assert.equal(slopeAt(top, 1300).wood.value, 1);
  near(slopeAt(top, 1300).treeFit.value, slopeAt(valley, 1300).treeFit.value);
});

test('low ground below a cool height can be too dry for trees', () => {
  // The same rain is enough on a cool height and far too little in the warm low ground.
  const semiDry: Weather = { ...steppe, rain: every(31) };
  const cool = base(semiDry, july, home, 1600), low = base(semiDry);
  near(cool.rainFit, 0.575, 0.001);
  for (const { treeFit, wood, trees, groves } of [slopeAt(cool, 100), slopeAt(low, 100)]) assert.deepEqual([treeFit.value, wood.value, trees.value, groves.value.trees], [0, 0, false, 0]);
});

test('at the point of the season the cover has its values', () => {
  for (const [name, weather] of Object.entries(weathers)) for (const date of days) {
    const climate = base(weather, date), { season, palette } = climate, cover = coverOf(climate, spot());
    near(cover.treeFit.value, season.treeFit, 1e-12, name);
    assert.equal(cover.trees.value, season.trees, name);
    near(cover.groves.value.trees, palette.cover.trees, 1e-12, name);
    assert.equal(cover.groves.value.shrubs, palette.cover.shrubs, name);
    assert.equal(cover.ice.value, season.ice, name);
    assert.equal(cover.plants.value.open, palette.plants);
  }
});

test('trees stand at water also where it is too dry, and as palms in a warm desert', () => {
  const at = (weather: Weather, waterDistance?: number, parts: Partial<Site> = {}) => coverOf(base(weather), spot({ waterDistance, ...parts })).riverside.value;
  for (const weather of [monsoon, steppe, desert, savanna]) {
    near(at(weather, 34), 0.271 / 2);
    near(at(weather, 10), 0.271);
    assert.deepEqual([at(weather, 60), at(weather)], [0, 0]);
  }
  assert.equal(at(tundra, 10), 0);
  assert.equal(at(desert, 10, { land: ['farmland'] }), 0);
  assert.equal(at(desert, 0, { flow: { kind: 'stream', intermittent: true } }), 0);
  const palms = (weather: Weather) => base(weather).plants.riverside.P;
  assert.deepEqual(palms(desert), { share: 1, height: [6, 14] });
  const cooler = (coldest: number): Weather => ({ ...desert, t: desert.t.map(value => value - 12 + coldest) });
  near(palms(cooler(5)).share, 0.5, 1e-6);
  assert.deepEqual([palms(cooler(4)).share, palms(cooler(6)).share, palms(steppe).share], [0, 1, 0]);
  near(base(desert).plants.wood.P.share, 0, 0.05);
});

test('fields by rule need level low ground, a climate and somebody near', () => {
  const field = (parts: Partial<Site>, weather = monsoon) => coverOf(base(weather), spot({ ...village, ...parts })).field;
  assert.deepEqual([field({}).value, field({}).source], [true, 'rule']);
  assert.deepEqual([field({ slope: 0.099 }).value, field({ slope: 0.1 }).value], [true, false]);
  assert.deepEqual([field({ relief: 1.9 }).value, field({ relief: 2 }).value, field({ relief: -20 }).value], [true, false, true]);
  assert.deepEqual([field({ settlementDistance: 1499 }).value, field({ settlementDistance: 1500 }).value, field({ settlementDistance: undefined }).value], [true, false, false]);
  assert.deepEqual([field({ slope: undefined }).value, field({ relief: undefined }).value], [false, false]);
  // A farm road shows people only where trees can stand.
  const byRoad = { settlementDistance: undefined, farmRoadDistance: 300 };
  const semiDry: Weather = { ...steppe, rain: every(33) };
  assert.equal(field(byRoad).value, true);
  assert.equal(field({ ...byRoad, farmRoadDistance: 1500 }).value, false);
  assert.deepEqual([field({}, semiDry).value, field(byRoad, semiDry).value, base(semiDry).season.group], [true, false, 7]);
  for (const weather of [tundra, northern, desert, rainForest, iceSheet]) assert.equal(field({}, weather).value, false);
  // 25 degrees at 100 m are 12 at 2100 m.
  assert.deepEqual([field({ height: 2050 }).value, field({ height: 2150 }).value], [true, false]);
});

test('chosen on a cold top, the valley gets no field by rule', () => {
  const flat = spot(village), direct = coverOf(base(monsoon), flat), fromTop = coverOf(base(monsoon, july, home, 3400), flat);
  assert.deepEqual([direct.field.value, direct.paddy.value], [true, true]);
  assert.deepEqual([fromTop.field.value, fromTop.field.source, fromTop.paddy.value], [false, 'rule', false]);
});

test('mapped farmland is a field anywhere, and nothing else on the map is', () => {
  for (const weather of [desert, rainForest, northern]) {
    const { field } = coverOf(base(weather), spot({ land: ['farmland'], slope: 0.4, relief: 30 }));
    assert.deepEqual([field.value, field.source], [true, 'map']);
  }
  const taken: Partial<Site>[] = [{ building: true, land: ['farmland'] }, { area: { kind: 'pond', intermittent: false }, land: ['farmland'] }, { flow: { kind: 'ditch', intermittent: true } }, { area: { kind: 'sea', intermittent: false } }];
  for (const kind of landKinds) if (kind !== 'farmland' && kind !== 'other') taken.push({ land: [kind] });
  for (const parts of taken) {
    const { field, paddy } = coverOf(base(monsoon), spot({ ...village, ...parts }));
    assert.deepEqual([field.value, field.source, paddy.value, paddy.source], [false, 'map', false, 'map'], JSON.stringify(parts));
  }
  assert.equal(coverOf(base(monsoon), spot({ ...village, land: ['other'] })).field.value, true);
});

test('paddies are a guess of their own, on fields of the map or by rule', () => {
  const paddy = (parts: Partial<Site>, weather = monsoon, point = home) => coverOf(base(weather, july, point), spot({ ...village, ...parts })).paddy;
  assert.deepEqual([paddy({}).value, paddy({}).source], [true, 'rule']);
  assert.deepEqual([paddy({ slope: 0.054 }).value, paddy({ slope: 0.055 }).value, paddy({ slope: undefined, land: ['farmland'] }).value], [true, false, false]);
  assert.equal(paddy({ settlementDistance: undefined }).value, false);
  assert.equal(paddy({ settlementDistance: undefined, land: ['farmland'] }).value, true);
  // No field by rule in a rain forest, but a mapped one can be a paddy.
  assert.deepEqual([paddy({}, rainForest).value, paddy({ land: ['farmland'] }, rainForest).value], [false, true]);
  assert.deepEqual([paddy({ land: ['farmland'] }, steppe).value, paddy({ land: ['farmland'] }, monsoon, { lat: 37, lon: 20 }).value], [false, false]);
  const { field, paddy: none } = coverOf(base(monsoon, july, { lat: 37, lon: 20 }), spot(village));
  assert.deepEqual([field.value, none.value], [true, false]);
});

test('a bed that dries up is ground up to 150 mm of rain in 60 days', () => {
  // All months have the same rain for each day, so 60 days have 60 / 30.4 of a month.
  const lengths = [31, 28.25, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];
  const at = (rain: number, kind: 'river' | 'lake', intermittent = true) => coverOf(base({ t: mild.t, rain: lengths.map(length => length * rain / 60) }), spot({ area: { kind, intermittent } }));
  near(at(150, 'river').water!.wet.value, 0.5, 1e-6);
  assert.deepEqual([at(149, 'river').surface.value, at(151, 'river').surface.value], ['bed', 'water']);
  assert.deepEqual([at(100, 'river').ground.value.gravel, at(100, 'lake').ground.value.earth, at(100, 'river').ground.source], [1, 1, 'map']);
  assert.deepEqual([at(100, 'river').water!.wet.value, at(200, 'river').water!.wet.value, at(10, 'river', false).water!.wet.value], [0, 1, 1]);
  assert.equal(at(100, 'river').water!.wet.source, 'rule');
  // The map says that this river of the desert has water.
  assert.equal(coverOf(base(desert), spot({ flow: { kind: 'river', intermittent: false } })).surface.value, 'water');
  // Water lies between the trees of a mapped wood, and a dry bed below them.
  const wood = (intermittent: boolean) => coverOf(base(steppe), spot({ land: ['wood'], flow: { kind: 'stream', intermittent } })).wood.value;
  assert.deepEqual([wood(false), wood(true)], [0, 1]);
});

test('lakes and slow rivers freeze under snow, away from the sea', () => {
  const frozen = (kind: WaterArea['kind'] | 'stream', parts: Partial<Site> = {}, weather = northern, date = january) =>
    coverOf(base(weather, date), spot({ ...(kind === 'stream' ? { flow: { kind, intermittent: false } } : { area: { kind, intermittent: false } }), ...parts })).water!.frozen.value;
  assert.deepEqual([frozen('lake'), frozen('river'), frozen('canal'), frozen('stream')], [1, 1, 1, 1]);
  assert.deepEqual([frozen('sea'), frozen('lake', { seaDistance: 9000 }), frozen('lake', {}, northern, july)], [0, 0, 0]);
  near(frozen('river', { slope: 0.015 }), 0.5);
  assert.deepEqual([frozen('river', { slope: 0.03 }), frozen('river', { slope: undefined }), frozen('lake', { slope: 0.03 }), frozen('canal', { slope: 0.03 })], [0, 0, 1, 1]);
  // Cold and dry, so without a closed cover.
  assert.equal(frozen('lake', {}, { ...northern, rain: every(3) }), 0);
  // Higher up it is colder than -6 degrees and above the line, here it is not.
  const cool: Weather = { t: northern.t.map(value => value + 16), rain: every(90) };
  assert.equal(frozen('lake', {}, cool), 0);
  assert.equal(frozen('lake', { height: 1000 }, cool), 1);
  // Snow lies on the ice and not on open water.
  const snowOn = (parts: Partial<Site>) => coverOf(base(northern, january), spot(parts));
  assert.equal(snowOn({ area: { kind: 'lake', intermittent: false } }).snow.value, 1);
  const sea = snowOn({ area: { kind: 'sea', intermittent: false }, seaDistance: 0 });
  assert.deepEqual([sea.snow.value, sea.building.snow.value], [0, 1]);
});

test('a warm sea is turquoise only over 18 degrees, at sand and away from rivers', () => {
  const sea = water('sea', square(-3000, -6000, 5900)), beach = land('sand', square(-500, -100, 600));
  const shallow = (coldest: number, parts: Partial<Place> = {}) => {
    const here = place({ waterAreas: [sea], land: [beach], ...parts }), climate = climateOfPlace(tableOf({ t: every(coldest), rain: every(200) }), here, january)!, cover = coverAt(here, climate, 0, -150)!;
    assert.deepEqual([cover.surface.value, climate.season.Tmin], ['water', coldest]);
    return { colour: cover.water!.colour.value.shallow, usual: climate.palette.water.shallow, turquoise: climate.palette.water.turquoise };
  };
  for (const coldest of [10, 17.5, 18]) { const { colour, usual } = shallow(coldest); assert.deepEqual(colour, usual, `${coldest}`); }
  assert.ok(shallow(18.5).colour[2] > shallow(18.5).usual[2]);
  const warm = shallow(26);
  warm.colour.forEach((part, i) => near(part, warm.turquoise[i]!, 1e-12));
  const river = (east: number) => ({ waterLines: [flow('river', [east, 400, east, 5000])] });
  for (const parts of [{ land: [] }, river(0), river(2900)]) { const { colour, usual } = shallow(26, parts); assert.deepEqual(colour, usual); }
  assert.deepEqual(shallow(26, river(3600)).colour, warm.colour);
  // A lake at the same sand is none.
  const lake = coverOf(base(rainForest), spot({ area: { kind: 'lake', intermittent: false }, sandDistance: 0 }));
  assert.deepEqual(lake.water!.colour.value.shallow, base(rainForest).palette.water.shallow);
});

test('rivers are milky near mapped ice', () => {
  const river = water('river', square(-50, -50, 100)), climate = base(tundra), at = (parts: Partial<Place>) => coverAt(place({ waterAreas: [river], ...parts }), climate)!.water!.colour;
  assert.deepEqual([at({}).value.shallow, at({}).source], [climate.palette.water.river, 'rule']);
  const near5 = at({ land: [land('ice', square(3000, 0, 1000))] }), far = at({ land: [land('ice', square(12_000, 0, 1000))] });
  assert.deepEqual([near5.value.shallow, near5.source], [climate.palette.water.milky, 'map']);
  assert.deepEqual(far, at({}));
});

test('snow lies lower on the shaded side and slides off steep ground', () => {
  const at = (point: Point, parts: Partial<Site>) => {
    const climate = base(northern, day(4), point);
    return coverOf(climate, spot({ height: climate.season.snowLine - 100, ...parts })).snow.value;
  };
  // Trees and roofs do not matter here, only which way the slope of 0.4 falls.
  const shaded = { slope: 0.4, downhillNorth: 1 }, sunny = { slope: 0.4, downhillNorth: -1 };
  near(at(home, { slope: 0 }), 0.5);
  near(at(home, shaded), 1);
  near(at(home, sunny), 0);
  // South of the equator the sides swap, and on it there are none.
  near(at(south, shaded), 0);
  near(at(south, sunny), 1);
  near(at({ lat: 0, lon: 30 }, shaded), 0.5);
  near(at(home, { slope: 0.4, downhillNorth: 0 }), 0.5);
  const deep = (slope?: number) => coverOf(base(northern, january), spot({ slope })).snow.value;
  assert.deepEqual([deep(0), deep(0.8), deep(1.2), deep(undefined)], [1, 1, 0, 1]);
  near(deep(1), 0.5);
  assert.equal(coverOf(base(northern, july), spot()).snow.value, 0);
});

test('ice stays where no month thaws, by the height of the spot', () => {
  // The warmest month has 7 degrees at 100 m, so 0 at 1177 m and -1.5 at 1408 m.
  const climate = base(tundra), at = (parts: Partial<Site>) => coverOf(climate, spot(parts));
  near(at({ height: 100 + 7.75 / climateValues.lapse }).ice.value, 0.5);
  assert.deepEqual([at({ height: 1170 }).ice.value, at({ height: 1420 }).ice.value, at({ height: 1420 }).surface.value], [0, 1, 'ice']);
  assert.deepEqual([at({ height: 1420, slope: 1.1 }).ice.value, at({ height: 1420, slope: 1.1, land: ['ice'] }).ice.value], [0, 1]);
  assert.equal(at({ height: 1420, area: { kind: 'lake', intermittent: false } }).ice.value, 0);
  const station = at({ height: 1420, building: true });
  assert.deepEqual([station.surface.value, station.ice.value, station.building.ice.value], ['building', 0, 1]);
});

test('flat desert is gravel, and mapped sand is sand', () => {
  const flat = coverOf(base(desert), spot()), dunes = coverOf(base(desert), spot({ land: ['sand'] }));
  near(flat.ground.value.gravel, 1);
  assert.deepEqual([flat.surface.value, dunes.surface.value, dunes.ground.value.sand], ['gravel', 'sand', 1]);
  assert.ok(flat.groves.value.trees === 0 && flat.groves.value.shrubs < 0.01);
  assert.equal(coverOf(base(desert), spot({ land: ['grass'] })).ground.value.grass, 0.5);
  assert.equal(coverOf(base(mild), spot({ land: ['grass'] })).ground.value.grass, base(mild).palette.ground.grass);
});

test('a whole place is measured before it is judged', () => {
  // Level in the west, and from 100 m east on a slope of 0.4 that falls to the west.
  const here = place({
    land: [land('farmland', square(-450, 300, 100)), land('residential', square(-400, -400, 100))],
    buildings: [square(-250, -250, 40)], waterLines: [flow('stream', [-150, -400, -150, 400])], roads: [road('track', [-100, 0, 0, 0])],
  }, home, east => 100 + Math.max(0, east - 100) * 0.4), climate = climateOfPlace(tableOf(monsoon), here, july)!;
  const at = (east: number, north: number) => coverAt(here, climate, east, north)!;
  assert.deepEqual([at(-400, 350), at(-350, -350), at(-230, -230), at(-150, 0), at(300, 0)].map(({ surface }) => surface.value), ['farmland', 'settled', 'building', 'water', 'wood']);
  assert.deepEqual([at(-230, 0), at(-150, 0), at(-230, -230), at(200, 0), at(-400, 350)].map(({ field }) => [field.value, field.source]), [[true, 'rule'], [false, 'map'], [false, 'map'], [false, 'rule'], [true, 'map']]);
  near(at(-140, 0).riverside.value, 0.271);
  const before = structuredClone(here);
  at(0, 0);
  assert.deepEqual(here, before);
});

test('nothing jumps along a slope, up a mountain, away from water or from day to day', () => {
  for (const [name, weather] of Object.entries(weathers)) for (const date of [january, july]) {
    const climate = base(weather, date), at = (parts: Partial<Site>) => coverOf(climate, spot(parts));
    assertGradual(sweep(0, 1.8, 600, slope => at({ slope, downhillNorth: -1, height: Math.min(8000, Math.max(0, climate.season.snowLine)) })), 0.05, `${name}, slope`);
    assertGradual(sweep(0, 1.8, 600, slope => at({ slope, land: ['wood'] })), 0.05, `${name}, slope in a wood`);
    for (const parts of [{ slope: 0.3 }, { land: ['grass'] }, { area: { kind: 'lake', intermittent: false } }] as Partial<Site>[]) {
      assertGradual(sweep(-400, 8800, 1840, height => at({ height, ...parts })), 0.05, `${name}, height`);
    }
    assertGradual(sweep(0, 80, 160, waterDistance => at({ waterDistance })), 0.05, `${name}, water`);
    assertGradual(sweep(0, 12_000, 600, far => coverOf(climate, spot({ area: { kind: 'sea', intermittent: false }, seaDistance: 0, sandDistance: far, mouthDistance: far / 2 }))), 0.05, `${name}, sea`);
    assertGradual(sweep(0, 12_000, 600, far => coverOf(climate, spot({ area: { kind: 'river', intermittent: false } }), far)), 0.05, `${name}, ice`);
  }
  for (const weather of [monsoon, savanna, northern]) {
    const year = Array.from({ length: 366 }, (_, i) => new Date(Date.UTC(2026, 0, 1 + i)));
    const covers = function* (parts: Partial<Site>) { for (const date of year) yield coverOf(base(weather, date), spot(parts)); };
    // Snow closes and melts within a few days, and still water freezes below it.
    assertGradual(covers({ slope: 0.22 }), 0.07, 'days on land', /snow|^\.leaf$/);
    // Leaves come and go over 6 degrees, so a warming spring moves them a little faster.
    const leaves = [...covers({})].map(cover => cover.leaf.value);
    leaves.slice(1).forEach((value, i) => near(value, leaves[i]!, 0.1, `${i} leaves`));
    // A bed fills and dries no faster than the rain of a day enters or leaves the 60 days. A ramp is 1.5 times as steep in its middle.
    const [empty, full] = climateValues.water.intermittent, bed = 1.5 * Math.max(...weather.rain) / 28.25 / (full - empty);
    assertGradual(covers({ flow: { kind: 'river', intermittent: true } }), bed, 'days in a bed', /snow|frozen|^\.leaf$/);
    // Snow comes once a year at most.
    const snow = [...covers({})].map(cover => cover.snow.value), before = (i: number) => snow[(i + 365) % 366]!;
    assert.ok(snow.filter((value, i) => value > 0 && before(i) === 0).length <= 1);
  }
});

const between = (from: Weather, to: Weather, part: number): Weather => {
  const mix = (a: readonly number[], b: readonly number[]) => a.map((value, month) => value + (b[month]! - value) * part);
  return { t: mix(from.t, to.t), rain: mix(from.rain, to.rain) };
};

test('nothing jumps on the way from one climate to another', () => {
  const order = [iceSheet, tundra, northern, monsoon, steppe, desert, savanna, rainForest, warmWet, mild, drySummer, steppe];
  order.slice(1).forEach((to, i) => {
    const from = order[i]!, farthest = (a: readonly number[], b: readonly number[]) => Math.max(...a.map((value, month) => Math.abs(value - b[month]!)));
    const steps = Math.ceil(Math.max(farthest(from.t, to.t) / 0.04, farthest(from.rain, to.rain) / 0.25)), classes = new Set<string>();
    for (const parts of [{ slope: 0.45, waterDistance: 30 }, { land: ['wood'] }] as Partial<Site>[]) assertGradual(sweep(0, 1, steps, part => {
      const climate = base(between(from, to, part));
      classes.add(climate.season.class);
      return coverOf(climate, spot(parts));
    }), 0.06, `way ${i}`);
    assert.ok(classes.size > 1, `way ${i}`);
  });
  // Across A = 1 the flag changes at once and the picture does not.
  const even = (rain: number) => coverOf(base({ t: every(20), rain: every(rain) }), spot({ slope: 0.35 })), below = even(45 - 1e-7), above = even(45 + 1e-7);
  assert.deepEqual([below.trees.value, above.trees.value], [false, true]);
  const after = numbersOf(above);
  for (const [path, value] of numbersOf(below)) near(after.get(path)!, value, 1e-5, path);
  near(above.wood.value, 0.5, 1e-5);
});

test('all shares of the groups with four kinds come through', () => {
  for (const weather of [warmWet, savanna]) {
    const { open } = coverOf(base(weather), spot()).plants.value;
    assert.equal(sharesOf(open).filter(share => share > 0.01).length, 4);
  }
});

test('the same place differs between January and July, on both sides of the equator', () => {
  const southern: Weather = { t: [...northern.t.slice(6), ...northern.t.slice(0, 6)], rain: northern.rain };
  const snow = (weather: Weather, date: Date, point: Point) => coverOf(base(weather, date, point), spot()).snow.value;
  assert.deepEqual([snow(northern, january, home), snow(northern, july, home), snow(southern, january, south), snow(southern, july, south)], [1, 0, 0, 1]);
});

test('real climates of the table that ships, on level ground and on a slope', () => {
  const result = climateTable(gunzipSync(readFileSync(new URL('../../../../internal/wsdashboard/earth-climate-v1.bin.gz', import.meta.url))));
  assert.ok(result.status === 'available');
  const { table } = result, bare = ['w07', 'w08', 'w09', 'w10'], korean = ['f1t', 'ywtown-at', 'gwsea-at'];
  for (const site of surveySites) for (const date of surveyDates) {
    const climate = climateOfPlace(table, place({}, { lat: site.lat, lon: site.lon }, () => site.height), date)!, at = (parts: Partial<Site>) => coverOf(climate, spot({ height: site.height, ...parts }));
    const level = at({}), slope = at({ slope: 0.35 });
    assertWhole(level, site.id);
    assertWhole(slope, site.id);
    // Nobody near, so no fields. At w07 the climate alone allows them.
    assert.equal(level.field.value, false, site.id);
    if (bare.includes(site.id)) assert.ok(slope.wood.value === 0 && !slope.trees.value, site.id);
    if (site.id === 'w08' || site.id === 'w10') assert.equal(at(village).field.value, false);
    if (site.id === 'w10') assert.deepEqual([level.surface.value, level.ice.value], ['ice', 1]);
    if (site.id === 'w01' || site.id === 'w03') assert.ok(slope.wood.value === 1 && slope.plants.value.wood.E.share > 0.8, site.id);
    if (!korean.includes(site.id)) continue;
    assert.equal(climate.palette.reference, 1, site.id);
    near(slope.plants.value.wood.B.share, 0.65);
    if (date !== surveyDates[3]) continue;
    assert.deepEqual([climate.season.leaf, climate.season.greenLine, level.snow.value], [0, 1800, 0], site.id);
    assert.deepEqual(level.colours.value.grass, level.colours.value.straw);
  }
});
