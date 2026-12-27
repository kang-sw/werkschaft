import { lerp } from '../math-utils.ts';
import { aridityFitOf, rainForTreesOf, ramp } from './climate-class.ts';
import { paletteOf, plantKinds } from './climate-palette.ts';
import type { Palette, PlantKind } from './climate-palette.ts';
import { climateValues } from './climate-values.ts';
import type { Season } from './season.ts';

// Which plants a climate has for each kind of stand, and how well trees stand at other
// heights than that of the season. Where the stands are is decided in climate-cover.ts.

export type Plants = Palette['plants'];

export type Stands = {
  /** A closed wood. Always trees and no shrubs, also where only the map can have a wood. */
  wood: Plants;
  /** Trees along rivers and lakes, which are palms in a warm desert. */
  riverside: Plants;
  /** Groves and single plants on open ground, as in the palette. */
  open: Plants;
  /** Part of open ground under groves if trees fit in full. */
  groves: number;
};

export function standsOf(season: Season, palette: Palette): Stands {
  // The same climate with enough water and warmth for trees. It has no steppe, desert or tundra left.
  const warmEnough = climateValues.trees.warmestRamp[1];
  const forest = paletteOf({ ...season, treeFit: 1, Tmax: Math.max(season.Tmax, warmEnough) }), wood = treesOnly(forest.plants);
  const palms = palette.weights[8] * ramp(climateValues.woods.palms, season.Tmin), palm = climateValues.groups[9].height;
  return { wood, riverside: withPalms(wood, palms, palm), open: palette.plants, groves: forest.cover.trees };
}

function treesOnly(plants: Plants): Plants {
  const trees = 1 - plants.S.share;
  return each(kind => kind === 'S' ? { share: 0, height: [0, 0] } : { ...plants[kind], share: plants[kind].share / trees });
}

/** Turns this part of all trees into palms. */
function withPalms(plants: Plants, part: number, height: readonly [number, number]): Plants {
  if (part === 0) return plants;
  return each(kind => {
    const { share, height: own } = plants[kind];
    if (kind !== 'P') return { share: share * (1 - part), height: own };
    const kept = share * (1 - part), all = kept + part;
    return { share: all, height: [lerp(own[0], height[0], part / all), lerp(own[1], height[1], part / all)] };
  });
}

const each = (plant: (kind: PlantKind) => Plants[PlantKind]): Plants =>
  Object.fromEntries(plantKinds.map(kind => [kind, plant(kind)])) as Plants;

/** 0 to 1: how well trees are supplied with rain, by all their needs but warmth. season.treeFit is the least of this and warmth. */
export function rainFitOf({ climate, growthRain }: Season): number {
  const { growthRainRamp, rainRamp } = climateValues.trees;
  return Math.min(aridityFitOf(climate), ramp(growthRainRamp, growthRain), ramp(rainRamp, rainForTreesOf(climate)));
}
