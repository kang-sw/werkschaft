import { clamp, lerp } from '../math-utils.ts';
import { blended, climateGroups, groupWeights } from './climate-blend.ts';
import type { GroupWeights } from './climate-blend.ts';
import { ramp } from './climate-class.ts';
import type { ClimateGroup } from './climate-class.ts';
import { climateValues } from './climate-values.ts';
import type { Season } from './season.ts';

/** Linear red, green and blue, before light. */
export type Colour = readonly [red: number, green: number, blue: number];

/** Broadleaf that drops its leaves, evergreen broadleaf, conifer, palm, shrub. */
export type PlantKind = 'B' | 'E' | 'C' | 'P' | 'S';
export const plantKinds: readonly PlantKind[] = ['B', 'E', 'C', 'P', 'S'];

/**
 * What a climate looks like on one day where no map says otherwise. All of it changes
 * gradually with the climate, the height and the day.
 */
export type Palette = {
  /** How much of each group of climates is in it, 1 in all. */
  weights: GroupWeights;
  /**
   * 0 to 1: how far to keep the original look of the accepted pictures. Colours in land
   * and water, and cover.trees, hold the nearest known values for it. Where a picture has
   * its own original, draw lerp(value here, original, reference). At 1 the original is unchanged.
   */
  reference: number;

  /**
   * All kinds of plants, their shares 1 in all and never cut to the largest, with their
   * least and greatest height in m. A kind without a share has a height of 0. The heights
   * are whole, so season.tall is not to be multiplied in.
   */
  plants: Readonly<Record<PlantKind, { share: number; height: readonly [least: number, most: number] }>>;
  /** Parts of open ground under groves and under low shrubs. Steep and mapped woods are not in it. */
  cover: {
    trees: number;
    shrubs: number;
    /** The original groves stand where their noise, from 0 to 1, is over this. */
    originalCutoff: number;
  };
  /** Parts of the ground between the plants, 1 in all. */
  ground: { grass: number; bare: number };

  land: {
    /** Grass as it is today, between green and straw. */
    grass: Colour;
    green: Colour;
    straw: Colour;
    earth: Colour;
    /** Second colour of bare earth. */
    stones: Colour;
    rock: Colour;
    /** Factor for a drawn rock that has the colour of the accepted pictures, 1 there. */
    rockTint: Colour;
    /** For mapped sand, and for desert gravel and dry beds. The same in all climates. */
    sand: Colour;
    gravel: Colour;
  };
  water: {
    /** Lakes and sea. */
    shallow: Colour;
    deep: Colour;
    river: Colour;
    /** For rivers below ice. The same in all climates. */
    milky: Colour;
    /** For shallow sea over sand and away from rivers, as far as turquoiseFit. */
    turquoise: Colour;
  };
  /** 0 to 1: whether it is warm enough for turquoise water. Shore and rivers are not looked at. */
  turquoiseFit: number;
  /** 0 to 1: how much a river is a dry bed by climate, for the map to confirm. That bed is gravel. */
  dryRivers: number;
};

type Row = {
  plants: Readonly<Record<PlantKind, number>>;
  height: readonly [number, number];
  trees: number;
  shrubs: number;
  bare: readonly [number, number];
} & Readonly<Record<'green' | 'straw' | 'earth' | 'stones' | 'rock' | 'shallow' | 'deep' | 'river', string>>;

const rows: Readonly<Record<ClimateGroup, Row>> = climateValues.groups;
const { tint, sand, gravel, milky, turquoise, groveCutoff, bare: bareRamp, drySavanna, turquoiseWarmth } = climateValues.palette;

/** From sRGB, multiplied and greyed. */
function linear(hex: string, [factor, grey]: readonly [number, number] = [1, 0]): Colour {
  const part = (at: number) => {
    const value = parseInt(hex.slice(at, at + 2), 16) / 255;
    return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
  };
  const red = part(0), green = part(2), blue = part(4), light = 0.3 * red + 0.59 * green + 0.11 * blue;
  return [lerp(red, light, grey) * factor, lerp(green, light, grey) * factor, lerp(blue, light, grey) * factor];
}

const perGroup = (colour: (row: Row) => Colour) =>
  Object.fromEntries(climateGroups.map(group => [group, colour(rows[group])])) as Record<ClimateGroup, Colour>;
const originalRock = linear(rows[3].rock);
const colours = {
  green: perGroup(row => linear(row.green, tint.green)),
  straw: perGroup(row => linear(row.straw, tint.straw)),
  earth: perGroup(row => linear(row.earth, tint.earth)),
  stones: perGroup(row => linear(row.stones, tint.stones)),
  rock: perGroup(row => linear(row.rock)),
  shallow: perGroup(row => linear(row.shallow)),
  deep: perGroup(row => linear(row.deep)),
  river: perGroup(row => linear(row.river)),
};
const fixed = { sand: linear(sand, tint.sand), gravel: linear(gravel, tint.gravel), milky: linear(milky), turquoise: linear(turquoise) };

/** Needs only the season of a spot, so a sketch and a complete place get the same. */
export function paletteOf(season: Season): Palette {
  const weights = groupWeights(season), mix = (value: (row: Row) => number) => blended(weights, group => value(rows[group]));
  const colour = (from: Readonly<Record<ClimateGroup, Colour>>): Colour => {
    const part = (at: 0 | 1 | 2) => blended(weights, group => from[group][at]);
    return [part(0), part(1), part(2)];
  };
  const green = colour(colours.green), straw = colour(colours.straw), rock = colour(colours.rock);
  const bare = blended(weights, group => bareOf(group, season));
  return {
    weights,
    reference: weights[3],
    plants: plantsOf(weights, season.needle),
    cover: { trees: mix(row => row.trees), shrubs: mix(row => row.shrubs), originalCutoff: groveCutoff },
    ground: { grass: 1 - bare, bare },
    land: {
      grass: between(straw, green, season.green), green, straw,
      earth: colour(colours.earth), stones: colour(colours.stones),
      rock, rockTint: [rock[0] / originalRock[0], rock[1] / originalRock[1], rock[2] / originalRock[2]],
      sand: fixed.sand, gravel: fixed.gravel,
    },
    water: { shallow: colour(colours.shallow), deep: colour(colours.deep), river: colour(colours.river), milky: fixed.milky, turquoise: fixed.turquoise },
    turquoiseFit: ramp(turquoiseWarmth, season.Tmin),
    dryRivers: weights[8],
  };
}

export const between = (a: Colour, b: Colour, part: number): Colour => [lerp(a[0], b[0], part), lerp(a[1], b[1], part), lerp(a[2], b[2], part)];

function plantsOf(weights: GroupWeights, needle: number): Palette['plants'] {
  const plants = plantKinds.map(kind => {
    // Where it is too warm for conifers, evergreen broadleaf takes their part.
    const shareIn = ({ plants }: Row) => (kind === 'C' ? plants.C * needle : kind === 'E' ? plants.E + plants.C * (1 - needle) : plants[kind]) / 100;
    const share = blended(weights, group => shareIn(rows[group]));
    // Each kind has the height of the groups it comes from, so the shrubs of a tundra stay low beside a forest.
    const height = (at: 0 | 1) => share > 0 ? blended(weights, group => shareIn(rows[group]) * rows[group].height[at]) / share : 0;
    return [kind, { share, height: [height(0), height(1)] }];
  });
  return Object.fromEntries(plants) as Palette['plants'];
}

/** In a savanna the water in the ground stands for the months without rain, which would come and go at once. */
function bareOf(group: ClimateGroup, { humidity, topWater }: Season): number {
  const [least, most] = rows[group].bare, bare = clamp(ramp(bareRamp, humidity), least, most);
  return group === 9 ? Math.max(bare, drySavanna * (1 - ramp(climateValues.grass.water, topWater))) : bare;
}
