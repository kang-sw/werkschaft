import { lerp } from '../math-utils.ts';
import { ramp, sum } from './climate-class.ts';
import type { ClimateGroup } from './climate-class.ts';
import { climateValues } from './climate-values.ts';
import type { Climate } from './climate.ts';
import type { Season } from './season.ts';

export type GroupWeights = Readonly<Record<ClimateGroup, number>>;

export const climateGroups: readonly ClimateGroup[] = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];

/**
 * How much a climate belongs to each group, 1 in all. Nothing jumps where the class or
 * the group does, and the day does not count.
 *
 * A climate with the cold winter and hot summer of the accepted pictures belongs to
 * group 3 as far as trees stand, even where its class is another. So the weight of
 * group 3 is never below season.winter.
 */
export function groupWeights(season: Season): GroupWeights {
  const { climate, Tmax, Tmin, humidity, treeFit, drySummer } = season, { blend, winter, trees } = climateValues;
  // treeFit is never over warm, as warmth is one of its needs. What is warm enough and has no trees is open.
  const warm = ramp(trees.warmestRamp, Tmax), open = Math.max(0, warm - treeFit), desert = ramp(blend.desert, humidity);

  const hot = ramp(blend.hotSummer, Tmax), mild = ramp(blend.mildWinter, Tmin), tropical = ramp(blend.tropical, Tmin), wet = ramp(blend.rainForest, wetnessOf(climate));
  const north = (1 - hot) * (1 - ramp(blend.longSummer, fourthWarmest(climate)));
  const accepted = ramp(winter.coldest, Tmin) * ramp(winter.range, Tmax - Tmin) * ramp(winter.warmest, Tmax) * (1 - drySummer);
  const cold = treeFit * (1 - accepted) * (1 - mild), temperate = treeFit * (1 - accepted) * mild * (1 - tropical), hotAllYear = treeFit * (1 - accepted) * mild * tropical;
  const rainy = temperate * (1 - drySummer), cool = (1 - hot) * (1 - dryWinterOf(climate));

  return {
    1: 1 - warm,
    2: cold * north,
    3: treeFit * accepted + cold * (1 - north),
    4: rainy * cool,
    5: rainy * (1 - cool),
    6: temperate * drySummer,
    7: open * (1 - desert),
    8: open * desert,
    9: hotAllYear * (1 - wet),
    10: hotAllYear * wet,
  };
}

/** The mean of a number over the groups. */
export const blended = (weights: GroupWeights, value: (group: ClimateGroup) => number): number =>
  sum(climateGroups.map(group => weights[group] * value(group)));

const fourthWarmest = ({ t }: Climate): number => [...t].sort((a, b) => b - a)[3]!;

/** mm of the driest month over the least of a rain forest or a monsoon forest, whichever is lower. */
function wetnessOf({ rain }: Climate): number {
  const { rainForestMonth, monsoon } = climateValues.classes;
  return Math.min(...rain) - Math.min(rainForestMonth, monsoon.base - sum(rain) * monsoon.perYear);
}

/** 0 to 1: how much the winter is the dry season. The halves of the year swap gradually at the equator. */
function dryWinterOf({ t, rain }: Climate): number {
  const { drySummer: { dryWinterShare }, aridity } = climateValues;
  const april = (values: readonly number[]) => values.slice(3, 9), october = (values: readonly number[]) => [...values.slice(9), ...values.slice(0, 3)];
  const dry = (winter: readonly number[], summer: readonly number[]) => {
    const most = Math.max(...summer);
    return ramp(dryWinterShare, most > 0 ? Math.min(...winter) / most : 1);
  };
  const north = ramp(aridity.northernSummer, (sum(april(t)) - sum(october(t))) / 6);
  return lerp(dry(april(rain), october(rain)), dry(october(rain), april(rain)), north);
}
