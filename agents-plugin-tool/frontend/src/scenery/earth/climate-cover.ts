import { lerp } from '../math-utils.ts';
import { rainFitOf, ramp } from './climate-class.ts';
import { paletteOf } from './climate-palette.ts';
import type { Colour, Palette } from './climate-palette.ts';
import { standsOf } from './climate-plants.ts';
import type { Stands } from './climate-plants.ts';
import { pickGround, siteAt } from './climate-site.ts';
import { climateValues } from './climate-values.ts';
import { isRiver, waterAt, waterOf } from './climate-water.ts';
import type { Water } from './climate-water.ts';
import type { Climate, ClimateTable } from './climate.ts';
import type { Answer, Site } from './cover.ts';
import type { Land, Place, Point, Sketch } from './place.ts';
import { leavesOf, seasonOf } from './season.ts';
import type { Season } from './season.ts';

// What covers a spot: the map where it says something, else the climate, the height
// and the slope. The season is that of one point of the place. Other spots move its
// temperatures by the lapse rate, ask with them how much rain trees need, and compare
// their height with its lines.

/** The climate of a place on one day. A sketch and the complete place get the same. */
export type PlaceClimate = {
  point: Point;
  /** Where the point lies on the plane of the place, and the height that the season is for. */
  ground: { east: number; north: number; height: number };
  season: Season;
  palette: Palette;
  /** Kinds and heights of the plants for each kind of stand. */
  plants: Stands;
  colours: LandColours;
  /** How well trees stand at the height of the season if it is warm enough, 0 to 1. */
  rainFit: number;
};

/** Linear, before light. wetland is the ground between open water. */
export type LandColours = Palette['land'] & { wetland: Colour };

export const groundKinds = ['grass', 'earth', 'stones', 'gravel', 'sand', 'rock', 'wetland'] as const;
export type Ground = Readonly<Record<typeof groundKinds[number], number>>;

export type Surface = 'building' | 'water' | 'ice' | 'bed' | 'settled' | 'wood' | 'farmland' | 'orchard' | typeof groundKinds[number];

/** Numbers from 0 to 1 change gradually with the climate, the height and the slope. Draw from those. */
export type Cover = {
  site: Site;
  /** Where the climate values come from, which is no map or rule of this spot. */
  climate: Climate['source'];
  /** What there is most of. A name for explanations that changes at once. */
  surface: Answer<Surface>;
  /** What lies between the plants, below snow, ice and water, 1 in all. */
  ground: Answer<Ground>;
  colours: Answer<LandColours>;

  /** Whether a tree can stand here, by climate and height or because a wood is mapped. */
  trees: Answer<boolean>;
  treeFit: Answer<number>;
  /** Part of the spot under a closed wood. */
  wood: Answer<number>;
  /** Parts of the ground outside of the wood: trees at water, and groves and shrubs on open ground. */
  riverside: Answer<number>;
  groves: Answer<{ trees: number; shrubs: number }>;
  /**
   * 0 bare to 1 full leaves of any trees that stand here: in the wood, at water or in groves.
   * By the temperature at this height, and not by treeFit. It does not say that any stand here.
   */
  leaf: Answer<number>;
  /** What grows in each of the three. It does not say that anything stands here. */
  plants: Answer<Pick<Stands, 'wood' | 'riverside' | 'open'>>;

  /** Part of the ground under snow, and under ice that stays all year. */
  snow: Answer<number>;
  ice: Answer<number>;
  /** The snow and ice of the ground around, for what is built here. */
  building: { snow: Answer<number>; ice: Answer<number> };

  /** Only where water or its bed is mapped. */
  water?: Water;
  /** Whether there can be a field, and whether it can be a paddy. */
  field: Answer<boolean>;
  paddy: Answer<boolean>;
};

/** The climate of the point asked for, which need not be the eye. Undefined where no height is known. Throws if the date is not valid. */
export function climateOfPlace(table: ClimateTable, place: Sketch | Place, date: Date, point: Point = place.point): PlaceClimate | undefined {
  const ground = pickGround(place, point);
  if (!ground) return undefined;
  const season = seasonOf(table.at(point, ground.height), point, date), palette = paletteOf(season);
  return { point, ground, season, palette, plants: standsOf(season, palette), colours: { ...palette.land, wetland: wetlandOf(palette.land.grass) }, rainFit: rainFitOf(season.climate, season.growthRain) };
}

/**
 * What covers a spot of the complete place, in metres east and north of the eye.
 * Without a spot it is the point of the climate. Undefined where no height is known.
 * It goes through the whole place, so it is not for every frame.
 */
export function coverAt(place: Place, base: PlaceClimate, east = base.ground.east, north = base.ground.north): Cover | undefined {
  const site = siteAt(place, east, north);
  return site && coverOf(base, site, iceDistanceOf(place.land, east, north));
}

/** The rules alone. iceDistance is that to the nearest mapped ice of the place, if there is any. */
export function coverOf(base: PlaceClimate, site: Site, iceDistance?: number): Cover {
  const { season, palette, plants, colours } = base, { height, slope } = site;
  const colder = (height - season.climate.height) * climateValues.lapse, Tmax = season.Tmax - colder, warmth = ramp(climateValues.trees.warmestRamp, Tmax);
  const mapped = mappedKind(site.land), found = mapped === 'ice' ? undefined : waterAt(site);
  const closed = ramp(climateValues.snow.level, height - season.snowLine);
  const T30 = season.T30 - colder;
  const water = found && waterOf(found, site, season, palette, T30, closed, iceDistance);
  const spot: Spot = { base, site, mapped, water, wet: water?.wet.value ?? 0, T30, Tmax, warmth, treeFit: Math.min(warmth, rainFitAt(base, height, colder)), hasWood: site.land.includes('wood') && mapped !== 'ice' };

  const wood = woodOf(spot), ground = groundOf(spot), aroundIce = iceOf(spot), aroundSnow = snowOf(spot);
  const ice = iceHere(spot, aroundIce), field = fieldOf(spot);
  const treeReason = `trees fit by ${percent(spot.treeFit)}, with ${Tmax.toFixed(1)} °C in the warmest month here`;
  return {
    site, climate: season.climate.source,
    surface: surfaceOf(spot, ground, wood, ice), ground,
    colours: rule(colours, palette.reference > 0 ? `this climate, ${percent(palette.reference)} of it with the original colours` : 'this climate'),
    trees: spot.hasWood ? map(true, 'mapped wood') : rule(spot.treeFit >= 0.5, treeReason), treeFit: rule(spot.treeFit, treeReason),
    wood, riverside: riversideOf(spot), groves: grovesOf(spot), leaf: leafOf(spot),
    plants: rule({ wood: plants.wood, riverside: plants.riverside, open: plants.open }, 'the kinds of this climate'),
    // Open water has no snow on it, frozen water has.
    snow: spot.wet > 0 ? { ...aroundSnow, value: aroundSnow.value * lerp(1, water!.frozen.value, spot.wet) } : aroundSnow,
    ice, building: { snow: aroundSnow, ice: aroundIce },
    water, field, paddy: paddyOf(spot, field),
  };
}

/** The rain stays that of the season, and what trees need of it follows the temperatures at this height. */
function rainFitAt({ season: { climate }, rainFit }: PlaceClimate, height: number, colder: number): number {
  return height === climate.height ? rainFit : rainFitOf({ ...climate, height, t: climate.t.map(value => value - colder) });
}

type Mapped = Exclude<Land['kind'], 'other'>;
type Spot = {
  base: PlaceClimate; site: Site;
  /** The kind that counts where some overlap. A wood can stand on any of them. */
  mapped?: Mapped;
  hasWood: boolean;
  water?: Water; wet: number;
  /** At the height of the spot. */
  T30: number; Tmax: number; warmth: number; treeFit: number;
};

const map = <T>(value: T, reason: string): Answer<T> => ({ value, source: 'map', reason });
const rule = <T>(value: T, reason: string): Answer<T> => ({ value, source: 'rule', reason });
const percent = (part: number) => `${Math.round(part * 100)} %`;

// Bare surfaces beat what grows on them, and what lies in a village beats the village.
const order: readonly Mapped[] = ['ice', 'rock', 'sand', 'wetland', 'wood', 'orchard', 'farmland', 'grass', 'residential', 'commercial', 'industrial'];
const settledKinds: ReadonlySet<string> = new Set(['residential', 'commercial', 'industrial']);
const mappedKind = (land: Site['land']): Mapped | undefined => order.find(kind => land.includes(kind));

function surfaceOf({ site, mapped, water, wet, base }: Spot, ground: Answer<Ground>, wood: Answer<number>, ice: Answer<number>): Answer<Surface> {
  if (site.building) return map('building', 'mapped building');
  if (mapped === 'ice') return map('ice', 'mapped ice');
  if (water && wet > 0.5) return { value: 'water', source: water.wet.source, reason: `mapped ${water.kind.value}, ${water.wet.reason}` };
  if (mapped === 'rock' || mapped === 'sand' || mapped === 'wetland') return map(mapped, `mapped ${mapped}`);
  if (water) return map('bed', `mapped ${water.kind.value}, ${water.wet.reason}`);
  if (mapped) return map(settledKinds.has(mapped) ? 'settled' : mapped as Surface, `mapped ${mapped}`);
  if (ice.value > 0.5) return rule('ice', ice.reason);
  if (wood.value > 0.5) return rule('wood', wood.reason);
  const most = groundKinds.reduce((best, kind) => ground.value[kind] > ground.value[best] ? kind : best);
  return rule(most, `${ground.reason}, climate group ${base.season.group}`);
}

function groundOf({ base, site, mapped, hasWood, water, treeFit }: Spot): Answer<Ground> {
  const none: Ground = { grass: 0, earth: 0, stones: 0, gravel: 0, sand: 0, rock: 0, wetland: 0 }, { slopes, mappedGrass } = climateValues;
  if (mapped === 'rock' || mapped === 'sand' || mapped === 'wetland') return map({ ...none, [mapped]: 1 }, `mapped ${mapped}`);
  if (water) return isRiver(water.kind.value) ? map({ ...none, gravel: 1 }, 'bed of a river') : map({ ...none, earth: 1 }, 'bed of still water');

  // By climate. Turf gives way to stones over the green line, and the bare ground of a desert is gravel.
  const { palette, season } = base, turf = ramp(slopes.turf, site.height - season.greenLine), desert = palette.weights[8];
  const { grass, bare } = palette.ground, flat: Ground = { ...none, grass: grass * turf, stones: grass * (1 - turf), gravel: bare * desert, earth: bare * (1 - desert) };
  if (mapped === 'grass') {
    const part = Math.max(flat.grass, mappedGrass), rest = flat.grass < 1 ? (1 - part) / (1 - flat.grass) : 0;
    return map({ ...none, grass: part, stones: flat.stones * rest, gravel: flat.gravel * rest, earth: flat.earth * rest }, 'mapped grass, as thick as the climate allows');
  }
  if (mapped && !hasWood && mapped !== 'ice') return rule(flat, `ground of this climate below mapped ${mapped}`);
  if (site.slope === undefined) return rule(flat, 'ground of this climate, slope unknown');

  const wooded = hasWood ? 1 : treeFit, rock = lerp(ramp(slopes.rock, site.slope), ramp(slopes.woodedRock, site.slope), wooded);
  const scree = ramp(slopes.scree, site.slope) * (1 - wooded) * (1 - rock), rest = 1 - rock - scree;
  return rule({ ...none, grass: flat.grass * rest, stones: flat.stones * rest + scree, gravel: flat.gravel * rest, earth: flat.earth * rest, rock },
    rock + scree > 0.5 ? `too steep for soil with a slope of ${site.slope.toFixed(2)}` : 'ground of this climate');
}

function woodOf({ site, mapped, hasWood, water, wet, treeFit }: Spot): Answer<number> {
  if (site.building) return map(0, 'mapped building');
  if (hasWood) return map(1 - wet, wet > 0 ? 'mapped wood at water' : 'mapped wood');
  if (water) return map(0, `mapped ${water.kind.value}`);
  if (mapped) return map(0, `mapped ${mapped}`);
  if (site.slope === undefined) return rule(0, 'slope unknown');
  // Where even trees leave the rock bare, the wood ends with them.
  const steep = ramp(climateValues.woods.slope, site.slope) * (1 - ramp(climateValues.slopes.woodedRock, site.slope));
  return rule(treeFit * steep, `slope of ${site.slope.toFixed(2)}, and trees fit by ${percent(treeFit)}`);
}

/** Why no plants stand on open ground here by rule, if so. */
function taken({ site, mapped, water }: Spot): string | undefined {
  return site.building ? 'mapped building' : water ? `mapped ${water.kind.value}` : mapped && mapped !== 'grass' ? `mapped ${mapped}` : undefined;
}

function riversideOf(spot: Spot): Answer<number> {
  const reason = taken(spot), { waterDistance } = spot.site, { riverside, riversideShare } = climateValues.woods;
  if (reason) return map(0, reason);
  if (waterDistance === undefined) return rule(0, 'no mapped water but the sea');
  // Water replaces the rain that trees need, but not the warmth.
  return rule(riversideShare * spot.warmth * ramp(riverside, waterDistance), `${Math.round(waterDistance)} m from water, and warm enough by ${percent(spot.warmth)}`);
}

function grovesOf(spot: Spot): Cover['groves'] {
  const reason = taken(spot), { plants, palette } = spot.base;
  if (reason) return map({ trees: 0, shrubs: 0 }, reason);
  return rule({ trees: plants.groves * spot.treeFit, shrubs: palette.cover.shrubs }, `open ground, and trees fit by ${percent(spot.treeFit)}`);
}

/** Map and water can hold trees where treeFit is none, so only the season counts. */
function leafOf({ base: { season }, T30 }: Spot): Answer<number> {
  const value = leavesOf(T30, season.evergreen, season.moisture) * (1 - season.winter);
  // No temperature in the words, which would change them from day to day where the leaves stay.
  return rule(value, season.winter > 0 ? `the temperature here, and a dry and cold winter by ${percent(season.winter)}` : 'the temperature here');
}

/** By height, slope and side, as if there were no water. */
function snowOf({ base, site }: Spot): Answer<number> {
  const { patches, aspect, aspectSlope, aspectLatitude, rest } = climateValues.snow, { slope, downhillNorth = 0, height } = site, { lat } = base.point;
  const sunny = -downhillNorth * Math.sign(lat) * ramp(aspectLatitude, Math.abs(lat)) * (slope === undefined ? 0 : ramp(aspectSlope, slope));
  const line = base.season.snowLine + aspect * sunny, share = ramp(patches, height - line) * (slope === undefined ? 1 : ramp(rest, slope));
  return rule(share, `${Math.round(Math.abs(height - line))} m ${height < line ? 'below' : 'over'} the snow line of ${Math.round(line)} m${slope === undefined ? ', slope unknown' : ''}`);
}

/** As if nothing were built here. */
function iceOf({ site, mapped, water, wet, Tmax }: Spot): Answer<number> {
  if (mapped === 'ice') return map(1, 'mapped ice');
  if (mapped && !settledKinds.has(mapped)) return map(0, `mapped ${mapped}`);
  const { ice, iceSlope } = climateValues, share = ramp(ice, Tmax) * (1 - wet) * (site.slope === undefined ? 1 : ramp(iceSlope, site.slope));
  return rule(share, `${Tmax.toFixed(1)} °C in the warmest month${water ? ` at mapped ${water.kind.value}` : ''}`);
}

function iceHere({ site, mapped }: Spot, around: Answer<number>): Answer<number> {
  if (site.building) return map(0, 'mapped building');
  return mapped && settledKinds.has(mapped) ? map(0, `mapped ${mapped}`) : around;
}

function fieldOf({ base, site, mapped, water, Tmax }: Spot): Answer<boolean> {
  const { slope: steepest, relief: highest, reach, warmest } = climateValues.fields, { slope, relief, settlementDistance, farmRoadDistance } = site, { season } = base;
  if (site.building) return map(false, 'mapped building');
  if (water) return map(false, `mapped ${water.kind.value}`);
  if (mapped) return map(mapped === 'farmland', `mapped ${mapped}`);
  if (!season.fields) return rule(false, `no fields in climate group ${season.group} with an aridity of ${season.A.toFixed(2)}`);
  if (!(Tmax > warmest)) return rule(false, `only ${Tmax.toFixed(1)} °C in the warmest month here`);
  if (slope === undefined || relief === undefined) return rule(false, 'slope or relief unknown');
  if (!(slope < steepest)) return rule(false, `too steep with a slope of ${slope.toFixed(2)}`);
  if (!(relief < highest)) return rule(false, `${relief.toFixed(1)} m over the wider ground`);
  if (settlementDistance !== undefined && settlementDistance < reach) return rule(true, `level ground ${Math.round(settlementDistance)} m from a settlement`);
  if (season.trees && farmRoadDistance !== undefined && farmRoadDistance < reach) return rule(true, `level ground ${Math.round(farmRoadDistance)} m from a farm road`);
  return rule(false, `no settlement within ${reach} m`);
}

/** A paddy is a field first, by map or by rule. That it holds water is always a guess. */
function paddyOf({ base, site: { slope } }: Spot, field: Answer<boolean>): Answer<boolean> {
  if (!field.value) return { ...field, reason: `no field: ${field.reason}` };
  if (!base.season.paddy) return rule(false, 'no hot and wet season in a part of the world with paddies');
  if (slope === undefined) return rule(false, 'slope unknown');
  return rule(slope < climateValues.paddy.slope, `hot and wet season, and a slope of ${slope.toFixed(3)}`);
}

function wetlandOf(grass: Colour): Colour {
  const { dark, share, grass: factor } = climateValues.wetland, part = (at: 0 | 1 | 2) => lerp(grass[at] * factor, dark[at], share);
  return [part(0), part(1), part(2)];
}

/** To the nearest corner of mapped ice, which is close enough for the colour of a river. */
function iceDistanceOf(land: readonly Land[], east: number, north: number): number | undefined {
  let least = Infinity;
  for (const { kind, outer } of land) if (kind === 'ice') {
    for (let i = 0; i < outer.length; i += 2) least = Math.min(least, (outer[i]! - east) ** 2 + (outer[i + 1]! - north) ** 2);
  }
  return least === Infinity ? undefined : Math.sqrt(least);
}
