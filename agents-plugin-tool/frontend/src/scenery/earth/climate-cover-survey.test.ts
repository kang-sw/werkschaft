import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';
import { checkPlace, checkSketch } from './check.ts';
import { climateOfPlace, coverAt, coverOf, groundKinds } from './climate-cover.ts';
import type { Cover, Ground, PlaceClimate } from './climate-cover.ts';
import { plantKinds } from './climate-palette.ts';
import type { Colour } from './climate-palette.ts';
import { surveyDates, surveySites } from './climate-survey-fixture.ts';
import type { SurveySite } from './climate-survey-fixture.ts';
import { climateTable } from './climate-table.ts';
import type { Climate, ClimateTable } from './climate.ts';
import type { Site } from './cover.ts';
import type { HeightGrid, Land, Outline, Place, Point, Sketch, WaterArea } from './place.ts';
import { seasonOf } from './season.ts';

// The whole way from the table that ships and a map to the cover, at the places of the
// survey on its four dates. The maps are made up, with the slope, the relief, the kinds
// of land and the distances that were measured once at the real spots, rounded. What is
// expected comes from the ticket and from the numbers of the fixture, worked out by hand.

const result = climateTable(gunzipSync(readFileSync(new URL('../../../../internal/wsdashboard/earth-climate-v1.bin.gz', import.meta.url))));
assert.ok(result.status === 'available');
const { table } = result;

const [january, april, july, december] = surveyDates as readonly [Date, Date, Date, Date];
const survey = (id: string): SurveySite => surveySites.find(site => site.id === id)!;
const near = (value: number, expected: number, within: number, what = '') => assert.ok(Math.abs(value - expected) <= within, `${what}: ${value} is not ${expected} within ${within}`);
const nearColour = (value: Colour, expected: readonly number[], what: string) => value.forEach((part, i) => near(part, expected[i]!, 1e-4, `${what} ${i}`));
const step = (from: number, to: number, x: number) => { const part = Math.min(1, Math.max(0, (x - from) / (to - from))); return part * part * (3 - 2 * part); };
const mix = (from: number, to: number, part: number) => from + (to - from) * part;

type Spot = {
  id: string;
  /** Where the camera stands and how high, if not at the spot, and the metres from there to the spot. */
  eye?: Point & { height: number };
  offset?: readonly [east: number, north: number];
  slope: number; downhillNorth: number; relief: number;
  land?: Land['kind']; area?: WaterArea['kind']; building?: true;
  /** Metres to a village, a track, a river and the sea. */
  village?: number; track?: number; river?: number; sea?: number;

  surface: Cover['surface']['value'];
  /** 'wood' where the map alone brings the trees. */
  trees: boolean | 'wood';
  treeFit: number;
  wood: number;
  /** Shares of B, E, C, P and S in a wood, where trees can stand. */
  kinds?: readonly number[];
  /** Parts of open ground under groves and under shrubs. */
  groves: readonly [trees: number, shrubs: number];
  ground?: Partial<Ground>;
  field: boolean;
  /** On the ground around, on each date. Open water has none on it. */
  snow: readonly number[];
};

const never = [0, 0, 0, 0], frosty = [1, 0, 0, 1];
const rainForest = [0, 0.85, 0, 0.15, 0], coldWinter = [0.65, 0, 0.35, 0, 0], savanna = [0.6 / 0.9, 0.25 / 0.9, 0, 0.05 / 0.9, 0];
/** At w12 the fourth month has 8.3 °C, on a smooth step from 8 to 12, and the warmest gives 0.061 of the winter look. */
const northern = 1 - (0.061 + 0.939 * step(8, 12, 8.28));
/** Loose stones on a slope from 0.24 to 0.46 without trees. Between them is a steppe, 45 % of it grass. */
const scree = (slope: number): Partial<Ground> => { const part = step(0.24, 0.46, slope); return { stones: part, grass: 0.45 * (1 - part), earth: 0.55 * (1 - part) }; };
/** At w13 fall 297 mm at a mean of 19.77 °C, so A is 0.555. The desert comes between 0.6 and 0.4, and bare ground between 1.2 and 0.35. */
const dryness = 297 / (20 * 19.77 + 140), arid = step(0.6, 0.4, dryness), aridBare = mix(step(1.2, 0.35, dryness), 1, arid);

const spots: readonly Spot[] = [
  { id: 'w01', slope: 0.025, downhillNorth: 0.79, relief: -3.5, village: 4440, river: 122, sea: 15_294,
    surface: 'grass', trees: true, treeFit: 1, wood: 0, kinds: rainForest, groves: [0.6, 0], ground: { grass: 1 }, field: false, snow: never },
  { id: 'w02', slope: 0.019, downhillNorth: 0.71, relief: 0, village: 1, track: 33, river: 1929,
    surface: 'earth', trees: false, treeFit: 0, wood: 0, groves: [0, 0.03], ground: { grass: 0.45, earth: 0.55 }, field: true, snow: never },
  { id: 'w03', slope: 0.216, downhillNorth: 0.68, relief: 6.1, village: 1, track: 2095, river: 1870, sea: 3229,
    surface: 'grass', trees: true, treeFit: 1, wood: step(0.19, 0.29, 0.216), kinds: rainForest, groves: [0.6, 0], ground: { grass: 1 }, field: false, snow: never },
  { id: 'w04', slope: 0.007, downhillNorth: 0.66, relief: -0.8, land: 'residential', track: 7, river: 173,
    surface: 'settled', trees: true, treeFit: 1, wood: 0, kinds: savanna, groves: [0, 0], field: false, snow: never },
  { id: 'w05', slope: 0.017, downhillNorth: 0.84, relief: -0.7, land: 'residential', track: 260, river: 3895,
    surface: 'settled', trees: false, treeFit: 0.296, wood: 0, groves: [0, 0], field: false, snow: frosty },
  { id: 'w06', slope: 0.016, downhillNorth: -1, relief: -0.8, village: 1, track: 112, river: 733,
    surface: 'earth', trees: false, treeFit: 0, wood: 0, groves: [0, 0.03], ground: { grass: 0.45, earth: 0.55 }, field: true, snow: never },
  { id: 'w07', slope: 0.395, downhillNorth: -0.49, relief: 14.5, village: 2526, track: 663, river: 9585,
    surface: 'stones', trees: false, treeFit: 0, wood: 0, groves: [0, 0.03], ground: scree(0.395), field: false, snow: frosty },
  { id: 'w08', slope: 0.014, downhillNorth: 0.08, relief: -0.4, village: 34_691, track: 1719,
    surface: 'gravel', trees: false, treeFit: 0, wood: 0, groves: [0, 0.008], ground: { gravel: 1 }, field: false, snow: never },
  { id: 'w09', slope: 0.4, downhillNorth: 0.31, relief: 27.1, village: 5531, track: 607, river: 3486,
    surface: 'stones', trees: false, treeFit: 0, wood: 0, groves: [0, 0.03], ground: scree(0.4), field: false, snow: frosty },
  { id: 'w10', slope: 0, downhillNorth: 0, relief: 0, land: 'ice',
    surface: 'ice', trees: false, treeFit: 0, wood: 0, groves: [0, 0], field: false, snow: [1, 1, 1, 1] },
  { id: 'w11', slope: 0.487, downhillNorth: -1, relief: 23, land: 'wood', village: 1489, track: 2629, river: 7067,
    surface: 'wood', trees: 'wood', treeFit: 1, wood: 1, kinds: [0.25, 0.5, 0.2, 0.05, 0], groves: [0, 0], ground: { grass: 1 }, field: false, snow: never },
  { id: 'w12', slope: 0.006, downhillNorth: -1, relief: 0.2, river: 15_558,
    surface: 'grass', trees: true, treeFit: 1, wood: 0, kinds: [mix(0.65, 0.2, northern), 0, mix(0.35, 0.8, northern), 0, 0], groves: [mix(0.067, 0.4, northern), 0], ground: { grass: 1 }, field: false, snow: [1, 1, 0, 1] },
  { id: 'w13', slope: 0.004, downhillNorth: 0.96, relief: -1.1, village: 59, track: 41, river: 488,
    surface: 'earth', trees: false, treeFit: 0, wood: 0, groves: [0, mix(0.03, 0.008, arid)], ground: { grass: 1 - aridBare, gravel: aridBare * arid, earth: aridBare * (1 - arid) }, field: false, snow: never },
  // The grass of a savanna thins by up to 16 % as it dries, see below.
  { id: 'w14', slope: 0.063, downhillNorth: -0.97, relief: 0.8, village: 60, track: 123, river: 77, sea: 2020,
    surface: 'grass', trees: true, treeFit: 1, wood: 0, kinds: savanna, groves: [0.12, 0], field: true, snow: never },
  { id: 'w15', slope: 0.053, downhillNorth: -0.39, relief: 2.4, land: 'residential', track: 32, river: 225,
    surface: 'settled', trees: true, treeFit: 0.8975, wood: 0, kinds: [0, 0.6, 0.4, 0, 0], groves: [0, 0], field: false, snow: never },
  { id: 'f1t', slope: 0.089, downhillNorth: -0.93, relief: -26.4, area: 'river', village: 1466, track: 155,
    surface: 'water', trees: true, treeFit: 1, wood: 0, kinds: coldWinter, groves: [0, 0], field: false, snow: [1, 0, 0, 0] },
  { id: 'ywtown-at', eye: { lat: 37.194062, lon: 128.479158, height: 407.5 }, offset: [-1548.1, -1153.4],
    slope: 0.084, downhillNorth: 0.19, relief: 4.4, building: true, track: 97, river: 266,
    surface: 'building', trees: true, treeFit: 1, wood: 0, kinds: coldWinter, groves: [0, 0], field: false, snow: [1, 0, 0, 0] },
  { id: 'gwsea-at', eye: { lat: 35.14884, lon: 129.13341, height: 0 }, offset: [40, -755.8],
    slope: 0, downhillNorth: 0, relief: 0, area: 'sea', village: 670, track: 1412, river: 1307,
    surface: 'water', trees: true, treeFit: 1, wood: 0, kinds: coldWinter, groves: [0, 0], field: false, snow: never },
];
const korean = ['f1t', 'ywtown-at', 'gwsea-at'] as const;

/** A slope through the spot, bent so that the spot lies above the ground around it. The squares of the 25 distances there have a mean of 57,600. */
function groundAt({ slope, downhillNorth, relief }: Spot, height: number, east: number, north: number): HeightGrid {
  const side = 21, spacing = 30, samples = new Float32Array(side * side), toEast = slope * Math.sqrt(1 - downhillNorth ** 2), toNorth = -slope * downhillNorth;
  for (let row = 0; row < side; row++) for (let column = 0; column < side; column++) {
    const x = column * spacing - 300, y = 300 - row * spacing;
    samples[row * side + column] = height + x * toEast + y * toNorth - relief * (x * x + y * y) / 57_600;
  }
  return { west: east - 300, north: north + 300, spacing, width: side, height: side, noData: -32768, samples };
}

function placeOf(spot: Spot): Place {
  const { lat, lon, height } = survey(spot.id), { eye = { lat, lon }, offset: [east, north] = [0, 0] } = spot;
  const square = (west: number, south: number, size: number): Outline =>
    ({ outer: [west, south, west + size, south, west + size, south + size, west, south + size, west, south], holes: [] });
  const around = square(east - 60, north - 60, 120), credit = { text: 'Made-up survey', retrieved: '2026-12-27T10:00:00Z' };
  const line = (side: number) => ({ path: [east - 100, north + side, east + 100, north + side], nodes: [0, 1], crossing: 'ground' as const, level: 0 });
  const grids = [groundAt(spot, height, east, north)];
  if (spot.eye) grids.push({ west: -50, north: 50, spacing: 100, width: 2, height: 2, noData: -32768, samples: new Float32Array(4).fill(spot.eye.height) });
  const waterAreas: WaterArea[] = [];
  if (spot.area) waterAreas.push({ ...around, kind: spot.area, intermittent: false });
  if (spot.sea) waterAreas.push({ ...square(east + spot.sea, north - 5000, 10_000), kind: 'sea', intermittent: false });
  return checkPlace({
    stage: 'complete', version: 1, generation: 1, point: { lat, lon },
    view: { eye: { lat: eye.lat, lon: eye.lon }, altitude: height + 100, bearing: 0, pitch: -5, halfAngle: 44, near: 4000, far: 30_000, nearRound: 1300, farRound: 6000 },
    credits: { shapes: credit, heights: credit }, grids, railways: [], waterAreas,
    roads: spot.track ? [{ ...line(spot.track), kind: 'track', ramp: false }] : [],
    waterLines: spot.river ? [{ ...line(-spot.river), kind: 'river', intermittent: false }] : [],
    buildings: spot.building ? [around] : [],
    land: spot.land ? [{ ...around, kind: spot.land }] : [],
    places: spot.village ? [{ east: east + spot.village, north, kind: 'village' }] : [],
  });
}
const sketchOf = ({ buildings: _buildings, land: _land, places: _places, ...rest }: Place): Sketch => checkSketch({ ...rest, stage: 'sketch' });

const places = new Map(spots.map(spot => [spot.id, placeOf(spot)]));
const climateAt = (id: string, date: Date): PlaceClimate => climateOfPlace(table, places.get(id)!, date)!;
/** Unmapped level ground beside a village, at the height of the season. */
const levelAt = (climate: PlaceClimate, parts: Partial<Site> = {}): Cover =>
  coverOf(climate, { east: 0, north: 0, height: climate.ground.height, slope: 0, relief: 0, land: [], building: false, settlementDistance: 300, ...parts });
const sharesOf = (plants: Cover['plants']['value']['wood']) => plantKinds.map(kind => plants[kind].share);

/** The accepted winter has no green grass. It is whole at the Korean spots in January and December, and 0.027 of it is left in April at ywtown-at. */
const winterAt = (id: string, date: number): number => !korean.some(each => each === id) || date === 2 ? 0 : date !== 1 ? 1 : id === 'ywtown-at' ? 0.027 : 0;
const greenAt = (id: string, date: number): number => survey(id).seasons[date]![5] * (1 - winterAt(id, date));

test('the made-up maps show what was measured at the real spots', () => {
  assert.deepEqual(spots.map(spot => spot.id), surveySites.map(site => site.id).filter(id => id !== 'ywtownt'));
  for (const spot of spots) {
    const climate = climateAt(spot.id, july), { site } = coverAt(places.get(spot.id)!, climate)!, [east, north] = spot.offset ?? [0, 0];
    near(climate.ground.east, east, 0.1, `${spot.id} east`);
    near(climate.ground.north, north, 0.1, `${spot.id} north`);
    near(site.height, survey(spot.id).height, 0.01, `${spot.id} height`);
    near(site.slope!, spot.slope, 1e-4, `${spot.id} slope`);
    near(site.downhillNorth ?? 0, spot.downhillNorth, 0.01, `${spot.id} downhill`);
    near(site.relief!, spot.relief, 0.02, `${spot.id} relief`);
    assert.deepEqual([site.land, site.area?.kind, site.building], [spot.land ? [spot.land] : [], spot.area, spot.building ?? false], spot.id);
    if (spot.village) near(site.settlementDistance!, spot.village, 0.1, `${spot.id} village`);
    if (spot.track) near(site.farmRoadDistance!, spot.track, 0.1, `${spot.id} track`);
  }
});

test('every site has its cover on the four dates', () => {
  for (const spot of spots) surveyDates.forEach((date, i) => {
    const what = `${spot.id} in ${date.toISOString().slice(0, 7)}`, cover = coverAt(places.get(spot.id)!, climateAt(spot.id, date))!, { id, trees, land, area, building } = spot;
    assert.equal(cover.climate, 'direct', what);
    assert.deepEqual([cover.surface.value, cover.surface.source], [spot.surface, land || area || building ? 'map' : 'rule'], what);
    assert.deepEqual([cover.trees.value, cover.trees.source], trees === 'wood' ? [true, 'map'] : [trees, 'rule'], what);
    near(cover.treeFit.value, spot.treeFit, 0.001, `${what} treeFit`);
    near(cover.wood.value, spot.wood, 0.002, `${what} wood`);
    assert.equal(cover.riverside.value, 0, what);
    near(cover.groves.value.trees, spot.groves[0], 0.006, `${what} groves`);
    near(cover.groves.value.shrubs, spot.groves[1], 0.001, `${what} shrubs`);
    // The 3 % of rain forest at w04 and the rounded warmth at w12 are within this.
    if (spot.kinds) sharesOf(cover.plants.value.wood).forEach((share, kind) => near(share, spot.kinds![kind]!, 0.025, `${what} share of ${plantKinds[kind]}`));

    const green = greenAt(id, i), savannaGrass = 1 - 0.16 * (1 - green);
    const ground = id === 'w14' ? { grass: savannaGrass, earth: 1 - savannaGrass } : spot.ground;
    if (ground) for (const kind of groundKinds) near(cover.ground.value[kind], ground[kind] ?? 0, 0.012, `${what} ${kind}`);
    const { grass, green: fresh, straw } = cover.colours.value;
    grass.forEach((part, at) => near(part, mix(straw[at]!, fresh[at]!, green), 0.001, `${what} grass`));

    assert.deepEqual([cover.field.value, cover.paddy.value], [spot.field, false], what);
    assert.equal(cover.ice.value, land === 'ice' ? 1 : 0, what);
    assert.equal(cover.building.ice.value, land === 'ice' ? 1 : 0, what);
    near(cover.building.snow.value, spot.snow[i]!, 1e-9, `${what} snow around`);
    near(cover.snow.value, area ? 0 : spot.snow[i]!, 1e-9, `${what} snow`);
    if (area) assert.deepEqual([cover.water!.kind.value, cover.water!.wet.value, cover.water!.frozen.value], [area, 1, 0], what);
    else assert.equal(cover.water, undefined, what);
  });
});

test('evergreens at w01 and w03, whether the map has the wood or not', () => {
  for (const id of ['w01', 'w03']) for (const date of surveyDates) {
    const climate = climateAt(id, date);
    for (const cover of [levelAt(climate, { slope: 0.35 }), levelAt(climate, { land: ['wood'] })]) {
      assert.equal(cover.wood.value, 1, id);
      near(cover.plants.value.wood.E.share, 0.85, 0.01, id);
      near(cover.plants.value.wood.P.share, 0.15, 0.01, id);
    }
    assert.equal(climate.season.leaf, 1, id);
  }
});

test('no fields and no forest at w07 to w10, for the map and the climate together', () => {
  const classes = { w07: 'Dsa', w08: 'BWh', w09: 'Dsb', w10: 'EF' };
  for (const [id, name] of Object.entries(classes)) for (const date of surveyDates) {
    const climate = climateAt(id, date), here = coverAt(places.get(id)!, climate)!;
    assert.deepEqual([climate.season.class, here.field.value, here.wood.value, here.trees.value], [name, false, 0, false], id);
    // On no slope either, and not by a place that has more room.
    for (const slope of [0.2, 0.3, 0.6]) assert.equal(levelAt(climate, { slope }).wood.value, 0, id);
    // At w07 and w09 the climate allows fields, on level ground beside a village.
    const allowed = id === 'w07' || id === 'w09';
    assert.deepEqual([climate.season.fields, levelAt(climate).field.value], [allowed, allowed], id);
  }
  // There each finding of the map is enough to rule them out. A farm road is near, but shows nobody where no trees stand.
  for (const id of ['w07', 'w09']) {
    const climate = climateAt(id, july), { slope, relief, settlementDistance, farmRoadDistance } = coverAt(places.get(id)!, climate)!.site;
    assert.ok(farmRoadDistance! < 1500);
    for (const parts of [{ slope }, { relief }, { settlementDistance, farmRoadDistance }]) assert.equal(levelAt(climate, parts).field.value, false, `${id} ${JSON.stringify(parts)}`);
  }
});

test('fields and paddies are two answers, by climate and part of the world', () => {
  // On level ground beside a village: a field by rule, and a paddy where the map has a field.
  const paddies = ['w01', 'w03', 'w11', ...korean];
  for (const { id } of spots) {
    const climate = climateAt(id, july), open = levelAt(climate), mapped = levelAt(climate, { land: ['farmland'] });
    assert.deepEqual([open.field.value, open.field.source], [survey(id).fields, 'rule'], id);
    assert.equal(open.paddy.value, survey(id).fields && paddies.includes(id), id);
    assert.deepEqual([mapped.field.value, mapped.field.source, mapped.paddy.value, mapped.paddy.source], [true, 'map', paddies.includes(id), 'rule'], id);
  }
  // Too steep for water to stand, but not for a field.
  const steeper = levelAt(climateAt('f1t', july), { slope: 0.08 });
  assert.deepEqual([steeper.field.value, steeper.paddy.value], [true, false]);
});

test('the Korean spots have the accepted look in December', () => {
  // Linear from the sRGB of the ticket. Grass and earth with the tints of the trial, rock and water as they are.
  const straw = [0.08996, 0.0746, 0.04413], earth = [0.03831, 0.03004, 0.0232], rock = [0.21586, 0.1912, 0.15896], shallow = [0.10702, 0.17789, 0.13843], deep = [0.01444, 0.03955, 0.04817];
  // ywtown-at has 15.72 mm of snow and not at most 14, which is the accepted difference to the 3500 m of the pictures.
  const lines = { f1t: 3500, 'ywtown-at': 3304, 'gwsea-at': 3500 };
  for (const id of korean) {
    const climate = climateAt(id, december), { season, palette } = climate, cover = coverAt(places.get(id)!, climate)!;
    assert.deepEqual([palette.reference, season.winter, season.leaf, season.green, season.greenLine], [1, 1, 0, 0, 1800], id);
    near(season.snowLine, lines[id], 1, `${id} snow line`);
    nearColour(cover.colours.value.grass, straw, `${id} grass`);
    nearColour(cover.colours.value.earth, earth, `${id} earth`);
    nearColour(cover.colours.value.rock, rock, `${id} rock`);
    palette.land.rockTint.forEach(factor => near(factor, 1, 1e-12, `${id} rock tint`));
    near(levelAt(climate).groves.value.trees, 0.067, 1e-9, `${id} groves`);
    nearColour(palette.water.shallow, shallow, `${id} shallow`);
    nearColour(palette.water.deep, deep, `${id} deep`);
  }
  const waterOf = (id: string) => coverAt(places.get(id)!, climateAt(id, december))!.water!.colour.value;
  nearColour(waterOf('f1t').shallow, shallow, 'river');
  nearColour(waterOf('gwsea-at').shallow, shallow, 'shallow sea');
  nearColour(waterOf('gwsea-at').deep, deep, 'deep sea');
  near(climateAt('ywtown-at', december).season.snowWater, 15.718, 0.02, 'snow at ywtown-at');
});

test('the climate is that of the spot looked at and not of the camera', () => {
  const place = places.get('ywtown-at')!, spot = climateAt('ywtown-at', december), camera = climateOfPlace(table, place, december, place.view.eye)!;
  assert.deepEqual([Math.round(spot.season.climate.height), camera.season.climate.height], [224, 407.5]);
  // 184 m higher there is more snow, which is no value to expect of the picture.
  assert.ok(camera.season.snowWater > spot.season.snowWater + 3 && camera.season.snowLine < spot.season.snowLine - 1000);
});

test('a sketch has the climate of its complete place at every site', () => {
  for (const { id } of spots) {
    const place = places.get(id)!, sketch = sketchOf(place);
    for (const date of surveyDates) assert.deepEqual(climateOfPlace(table, sketch, date), climateOfPlace(table, place, date), id);
  }
});

/** One climate everywhere, by the months of a site and the height. */
const everywhere = ({ t, rain, cellHeight }: SurveySite, monthsLater = 0): ClimateTable => {
  const turned = (values: readonly number[]) => values.map((_, month) => values[(month + monthsLater) % 12]!);
  return { at: (_, height): Climate => ({ source: 'direct', cellHeight, height, t: turned(t).map(value => value + (cellHeight - height) * 0.0065), rain: turned(rain) }) };
};
const elsewhere = ({ lat, lon }: Point, height: number): Place => {
  const place = places.get('f1t')!, point = { lat, lon };
  return checkPlace({ ...place, point, view: { ...place.view, eye: point }, grids: [groundAt({ ...spots[0]!, slope: 0, relief: 0 }, height, 0, 0)] });
};

test('the accepted winter needs its climate and not its place', () => {
  const site = survey('ywtown-at'), dakota: Point = { lat: 45, lon: -100 }, patagonia: Point = { lat: -38, lon: -65 };
  for (const date of surveyDates) {
    const [home, away] = [site, dakota].map(point => climateOfPlace(everywhere(site), elsewhere(point, site.height), date)!) as [PlaceClimate, PlaceClimate];
    assert.deepEqual([away.season.winter, away.palette, away.plants, away.colours], [home.season.winter, home.palette, home.plants, home.colours]);
    for (const parts of [{}, { slope: 0.35, downhillNorth: 1 }, { land: ['residential'] }, { building: true }] as Partial<Site>[]) {
      // Only the paddies ask where on the globe this is.
      const { paddy: _here, ...expected } = levelAt(home, parts), { paddy: _there, ...cover } = levelAt(away, parts);
      assert.deepEqual(cover, expected);
    }
    assert.deepEqual([levelAt(home).paddy.value, levelAt(away).paddy.value], [true, false]);
  }

  // Half a year later in the south, where December is the summer.
  const at = (date: Date) => climateOfPlace(everywhere(site, 6), elsewhere(patagonia, site.height), date)!, home = climateOfPlace(everywhere(site), elsewhere(site, site.height), december)!;
  const winter = at(new Date(Date.UTC(2026, 5, 27))), summer = at(december);
  assert.deepEqual([winter.season.winter, winter.season.leaf, winter.palette.reference, summer.season.winter, summer.season.leaf], [1, 0, 1, 0, 1]);
  winter.colours.grass.forEach((part, i) => near(part, home.colours.grass[i]!, 1e-12, 'southern straw'));
  assert.ok(winter.season.snowLine > 3000 && levelAt(winter).snow.value === 0);
  assert.equal(levelAt(at(july)).snow.value, 1);
  assert.equal(levelAt(at(january)).snow.value, 0);
  // Snow stays longer on the side that faces the pole, which is the south there.
  const halfway = at(july), height = halfway.season.snowLine - 100, side = (downhillNorth: number) => levelAt(halfway, { height, slope: 0.35, downhillNorth }).snow.value;
  assert.deepEqual([Math.round(side(-1)), Math.round(side(1))], [1, 0]);
});

test('January and July differ, each the other way round south of the equator', () => {
  const look = (id: string, date: Date) => { const climate = climateAt(id, date); return { snow: levelAt(climate).snow.value, red: climate.colours.grass[0], leaf: climate.season.leaf }; };
  const [cold, warm] = [look('w05', january), look('w05', july)];
  assert.ok(cold.snow === 1 && warm.snow === 0 && cold.leaf === 0 && warm.leaf > 0.25 && cold.red > warm.red);
  // At w04 July is the dry and cooler time, with 5 % of the straw. Straw is redder than green grass.
  const [wet, dry] = [look('w04', january), look('w04', july)];
  assert.ok(wet.leaf > dry.leaf && wet.red < dry.red && wet.snow === 0 && dry.snow === 0);
});

test('all four kinds of groups 5 and 9 come through', () => {
  const present = (id: string) => plantKinds.filter(kind => levelAt(climateAt(id, july)).plants.value.open[kind].share > 0.04);
  assert.deepEqual([present('w11'), present('w14')], [['B', 'E', 'C', 'P'], ['B', 'E', 'P', 'S']]);
});

test('nothing in the answers belongs to the style of a town', () => {
  const keysOf = (value: unknown, found = new Set<string>()): Set<string> => {
    if (typeof value === 'object' && value !== null) for (const [key, each] of Object.entries(value)) { found.add(key); keysOf(each, found); }
    return found;
  };
  for (const { id } of spots) {
    const climate = climateAt(id, december), cover = coverAt(places.get(id)!, climate)!;
    assert.deepEqual(Object.keys(cover.building), ['snow', 'ice'], id);
    const style = [...keysOf(climate), ...keysOf(cover)].filter(key => /roof|wall|facade|store?y|floors|yard|fence|paint|marking|traffic|drive|region|country|style|architect/i.test(key));
    assert.deepEqual(style, [], id);
  }
});

/**
 * The calculated snow line, without the winter look. It is an elevation, so the same climate
 * seen from 3 km higher has it too, and there lie more than the 25 mm from which it counts alone.
 */
function calculatedLine(climate: Climate, point: Point, date: Date): number {
  const up = 3000, season = seasonOf({ ...climate, height: climate.height + up, t: climate.t.map(t => t - up * 0.0065) }, point, date);
  assert.ok(season.snowWater >= 25);
  return season.snowLine;
}
/** 3500 m up to 14 mm of snow at the spot, the calculated line from 25 mm, and a smooth step between. */
function assertLine({ season, point }: PlaceClimate, date: Date, what: string): 'low' | 'between' | 'high' {
  const { snowWater, snowLine, winter, climate } = season;
  assert.equal(winter, 1, what);
  if (snowWater <= 14) assert.equal(snowLine, 3500, what);
  else near(snowLine, mix(3500, calculatedLine(climate, point, date), step(14, 25, snowWater)), 1.5, `${what} with ${snowWater} mm`);
  return snowWater <= 14 ? 'low' : snowWater < 25 ? 'between' : 'high';
}
/** What the snow does not change. */
function withoutSnow(cover: Cover): unknown {
  const { snow: _snow, building: _building, site: _site, ...rest } = cover;
  return rest;
}

test('through 14 and 25 mm of snow only the snow changes, from day to day', () => {
  for (const id of ['f1t', 'ywtown-at']) {
    const place = places.get(id)!, seen: string[] = [], first = levelAt(climateAt(id, december));
    // From 1 December to the thaw at the end of February.
    for (let i = 0; i < 90; i++) {
      const date = new Date(Date.UTC(2026, 11, 1 + i)), what = `${id} on ${date.toISOString().slice(0, 10)}`, climate = climateOfPlace(table, place, date)!;
      const part = assertLine(climate, date, what);
      if (seen.at(-1) !== part) seen.push(part);
      assert.deepEqual(withoutSnow(levelAt(climate)), withoutSnow(first), what);
      // Patches begin 200 m below the line. Warmth and turf at other heights do not hang on the day either.
      for (const height of [600, 1500, 3400]) near(levelAt(climate, { height }).snow.value, step(-200, 0, height - climate.season.snowLine), 1e-9, `${what} at ${height} m`);
    }
    // It gathers and thaws again.
    assert.deepEqual(seen, ['low', 'between', 'high', 'between', 'low'], id);
  }
});

/** All numbers that can be drawn. The heights of a kind of plant count as far as there is any of it. */
function numbersOf(cover: Cover): Map<string, number> {
  const numbers = new Map<string, number>();
  const add = (path: string, value: unknown, part: number): void => {
    if (typeof value === 'number') numbers.set(path, value * part);
    else if (typeof value === 'object' && value !== null) for (const [key, each] of Object.entries(value)) {
      add(`${path}.${key}`, each, key === 'height' ? (value as { share: number }).share / 40 : part);
    }
  };
  const { site: _site, ...answers } = cover;
  add('', answers, 1);
  return numbers;
}
/** On an even way from the climate of a site to that of the cell beside it. */
function* cellsBetween(id: string, north: number, east: number, height: number, date: Date, steps: number): Generator<PlaceClimate> {
  const { lat, lon } = survey(id), here = table.at({ lat, lon }, height), there = table.at({ lat: lat + north, lon: lon + east }, height), place = elsewhere({ lat, lon }, height);
  assert.deepEqual([here.source, there.source], ['direct', 'direct']);
  for (let i = 0; i <= steps; i++) {
    const between = (a: readonly number[], b: readonly number[]) => a.map((value, month) => mix(value, b[month]!, i / steps));
    yield climateOfPlace({ at: () => ({ ...here, t: between(here.t, there.t), rain: between(here.rain, there.rain) }) }, place, date)!;
  }
}
/** No jumps in what is drawn, and whole shares of the ground and the plants. Snow follows its line, over 200 m and at most 1.5 times as steep as evenly. */
function assertGradual(climates: Iterable<PlaceClimate>, parts: Partial<Site>, most: number, what: string, leafMost?: (before: PlaceClimate, after: PlaceClimate) => number): void {
  let last: Map<string, number> | undefined, before: PlaceClimate | undefined, line = NaN;
  for (const climate of climates) {
    const cover = levelAt(climate, parts), next = numbersOf(cover);
    near(groundKinds.reduce((sum, kind) => sum + cover.ground.value[kind], 0), 1, 1e-12, `${what} ground`);
    for (const stand of ['wood', 'riverside', 'open'] as const) near(sharesOf(cover.plants.value[stand]).reduce((sum, share) => sum + share, 0), 1, 1e-12, `${what} ${stand}`);
    const { snowLine } = climate.season, snowMost = 1.5 * Math.abs(snowLine - line) / 200 + 1e-9;
    if (last) for (const [path, value] of next) {
      const bound = path.endsWith('.snow.value') ? snowMost : path === '.leaf.value' && leafMost ? leafMost(before!, climate) : most;
      near(value, last.get(path)!, bound, `${what} ${path}`);
    }
    last = next;
    before = climate;
    line = snowLine;
  }
}

test('through 14 and 25 mm of snow only the snow changes fast, from cell to cell', () => {
  // The cell south of Yeongwol has less snow. The first day leads over 14 mm and the second over 25.
  const height = survey('ywtownt').height, days = [[december, ['between', 'low']], [new Date(Date.UTC(2027, 0, 3)), ['high', 'between']]] as const;
  for (const [date, expected] of days) {
    const way = [...cellsBetween('ywtownt', -0.5, 0, height, date, 300)], what = date.toISOString().slice(0, 10);
    assert.deepEqual([...new Set(way.map(climate => assertLine(climate, date, what)))], expected, what);
    way.slice(1).forEach(({ season }, i) => {
      // A smooth step is at most 1.5 times as steep as a straight one. The calculated line adds its own few metres.
      const before = way[i]!.season, most = 3500 * 1.5 * Math.abs(season.snowWater - before.snowWater) / 11 + 10;
      near(season.snowLine, before.snowLine, most, `${what} line at step ${i}`);
    });
    assertGradual(way, { slope: 0.35 }, 0.01, what);
  }
});

test('real neighbours of another class look alike on the way between them', () => {
  // The first goes over A = 1, from steppe to forest. The others change the heat of the summer, the rain or the winter.
  const pairs: readonly [string, number, number][] = [['w05', 0.5, 0], ['w02', 0, 0.5], ['w07', 0, -0.5], ['w13', 0.5, 0], ['f1t', 0, 0.5], ['gwsea-at', 0, -0.5]];
  for (const [id, north, east] of pairs) for (const date of [january, july]) {
    const way = [...cellsBetween(id, north, east, survey(id).height, date, 200)], what = `${id} to ${north} ${east}`, ends = [way[0]!.season, way.at(-1)!.season] as const;
    assert.notEqual(ends[0].class, ends[1].class, what);
    if (id === 'w05') assert.ok(ends[0].A < 1 && ends[1].A > 1 && !ends[0].trees && ends[1].trees, what);
    for (const parts of [{ slope: 0.35, waterDistance: 30 }, { land: ['wood'] }] as Partial<Site>[]) assertGradual(way, parts, 0.05, what);
  }
});

/**
 * Leaves come on a smooth step over 6 degrees, which treeFit does not thin out, so a warming day moves them
 * further than other numbers. moisture and winter move them by no more than they change themselves.
 */
const leafStep = ({ season: before }: PlaceClimate, { season }: PlaceClimate) =>
  1.5 * Math.abs(season.T30 - before.T30) / 6 + Math.abs(season.moisture - before.moisture) + Math.abs(season.winter - before.winter) + 1e-9;

test('the year has no jump in what stands and lies at a site', () => {
  for (const { id } of spots) {
    const place = places.get(id)!, year = Array.from({ length: 366 }, (_, i) => climateOfPlace(table, place, new Date(Date.UTC(2026, 0, 1 + i)))!);
    assertGradual(year, { slope: 0.35, waterDistance: 30 }, 0.06, id, leafStep);
    const [first] = year, still = ({ plants, palette }: PlaceClimate) => [plants, palette.weights, palette.cover, palette.land.earth, palette.water];
    for (const climate of year) assert.deepEqual(still(climate), still(first!), id);
  }
});
