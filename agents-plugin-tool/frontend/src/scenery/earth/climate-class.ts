import { clamp, lerp, smoothstep } from '../math-utils.ts';
import type { Climate } from './climate.ts';
import { climateValues } from './climate-values.ts';
import type { Ramp } from './climate-values.ts';

export type ClimateClass = 'Af' | 'Am' | 'Aw' | 'BWh' | 'BWk' | 'BSh' | 'BSk' | 'ET' | 'EF'
  | `C${'s' | 'w' | 'f'}${'a' | 'b' | 'c'}` | `D${'s' | 'w' | 'f'}${'a' | 'b' | 'c' | 'd'}`;

/**
 * 1 ice and tundra, 2 northern forest, 3 cold winter, 4 mild and wet, 5 warm and wet,
 * 6 dry summer, 7 steppe, 8 desert, 9 savanna, 10 rain forest.
 */
export type ClimateGroup = 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10;

export const ramp = ([from, to]: Ramp, x: number): number => smoothstep(from, to, x);
export const sum = (values: readonly number[]): number => values.reduce((total, value) => total + value, 0);

type Half = { t: number[]; rain: number[] };
const half = ({ t, rain }: Climate, months: readonly number[]): Half =>
  ({ t: months.map(month => t[month]!), rain: months.map(month => rain[month]!) });
const halves = (climate: Climate) =>
  ({ april: half(climate, [3, 4, 5, 6, 7, 8]), october: half(climate, [9, 10, 11, 0, 1, 2]) });

/**
 * Rain of a year over the dryness limit: a desert below 0.5, a steppe below 1. It
 * jumps where the season of the rain changes the limit, see humidityOf.
 */
export function aridityOf(climate: Climate): number {
  const { limit } = climateValues.classes, { summer, winter } = seasons(climate), year = sum(climate.rain);
  const season = sum(winter.rain) >= limit.seasonShare * year ? limit.rainInWinter
    : sum(summer.rain) >= limit.seasonShare * year ? limit.rainInSummer : limit.rainAllYear;
  return overLimit(climate, year, season);
}

/** The same without jumps. */
export function humidityOf(climate: Climate): number {
  const { limit } = climateValues.classes, { seasonShare } = climateValues.aridity, year = sum(climate.rain);
  const { april, october } = halves(climate), north = northernSummer(climate), first = sum(april.rain), second = sum(october.rain);
  const summer = year > 0 ? (north * first + (1 - north) * second) / year : 0.5;
  return overLimit(climate, year, limit.rainAllYear + (limit.rainInSummer - limit.rainAllYear) * ramp(seasonShare, summer)
    + (limit.rainInWinter - limit.rainAllYear) * ramp(seasonShare, 1 - summer));
}

/**
 * 0 to 1: whether trees stand the dryness. It is 0.5 exactly where A passes 1, also
 * where A jumps past it. For that each limit has its own answer, and they meet where
 * the limits switch.
 */
export function aridityFitOf(climate: Climate): number {
  const { limit } = climateValues.classes, { seasonShare, northernSummer } = climateValues.aridity, year = sum(climate.rain);
  const { april, october } = halves(climate), inApril = year > 0 ? sum(april.rain) / year : 0.5;
  const fit = (season: number) => ramp(climateValues.trees.humidityRamp, overLimit(climate, year, season));
  const dry = fit(limit.rainInSummer), even = fit(limit.rainAllYear), wet = fit(limit.rainInWinter);
  const bySummer = (share: number) => share > 0.5 ? meet(seasonShare, share, even, dry) : meet(seasonShare, 1 - share, even, wet);
  return meet(northernSummer, aprilWarmer(climate), bySummer(1 - inApril), bySummer(inApril));
}

/**
 * From one fit to another without a step. In the middle, where a switch is, both sides have
 * the value between them that is nearest to 0.5. So neither side passes 0.5 on its way there.
 */
function meet([from, to]: Ramp, x: number, before: number, after: number): number {
  const middle = (from + to) / 2, shared = clamp(0.5, Math.min(before, after), Math.max(before, after));
  return x < middle ? lerp(before, shared, ramp([from, middle], x)) : lerp(shared, after, ramp([middle, to], x));
}

/** Rain in the months warm enough for growth, mm, without jumps. */
export const growthRainOf = ({ t, rain }: Climate): number =>
  sum(rain.map((value, month) => value * ramp(climateValues.growth.monthRamp, t[month]!)));

/** 0 to 1: how well trees are supplied with rain at these temperatures, by all their needs but warmth. */
export function rainFitOf(climate: Climate, growthRain = growthRainOf(climate)): number {
  const { growthRainRamp, rainRamp } = climateValues.trees;
  return Math.min(aridityFitOf(climate), ramp(growthRainRamp, growthRain), ramp(rainRamp, rainForTreesOf(climate)));
}

/** Rain of a year over the least that trees need where it is this warm. */
export function rainForTreesOf({ t, rain }: Climate): number {
  const { range: [least, most], biotemperature: [cold, warm], rain: [low, high] } = climateValues.trees.leastRain;
  const biotemperature = sum(t.map(value => clamp(value, least, most))) / 12;
  return sum(rain) / lerp(low, high, clamp((biotemperature - cold) / (warm - cold), 0, 1));
}

function overLimit({ t }: Climate, year: number, season: number): number {
  const limit = 10 * (2 * sum(t) / 12 + season), { most } = climateValues.aridity;
  return limit > 0 ? Math.min(most, year / limit) : most;
}

export function classOf(climate: Climate): ClimateClass {
  const { t, rain } = climate, at = climateValues.classes, aridity = aridityOf(climate);
  const warmest = Math.max(...t), coldest = Math.min(...t), driest = Math.min(...rain);
  if (warmest < at.polar) return warmest > at.iceCap ? 'ET' : 'EF';
  if (aridity < at.steppe) return `B${aridity < at.desert ? 'W' : 'S'}${sum(t) / 12 >= at.hotDry ? 'h' : 'k'}`;
  if (coldest >= at.tropical) return driest >= at.rainForestMonth ? 'Af' : driest >= at.monsoon.base - sum(rain) * at.monsoon.perYear ? 'Am' : 'Aw';

  const { summer, winter } = seasons(climate), summerLow = Math.min(...summer.rain);
  const hasDrySummer = summerLow < at.drySummerMonth && summerLow < Math.max(...winter.rain) * at.drySummerShare;
  const hasDryWinter = Math.min(...winter.rain) < Math.max(...summer.rain) * at.dryWinterShare;
  const rains = hasDrySummer && !(hasDryWinter && sum(summer.rain) > sum(winter.rain)) ? 's' : hasDryWinter ? 'w' : 'f';
  const heat = warmest >= at.hotSummer ? 'a' : t.filter(value => value >= at.mildMonth).length >= at.mildMonths ? 'b' : 'c';
  if (coldest > at.frost) return `C${rains}${heat}`;
  return `D${rains}${heat === 'c' && coldest < at.severeFrost ? 'd' : heat}`;
}

/** Where trees cannot stand, all but ice, tundra and desert is steppe. */
export function groupOf(name: ClimateClass, trees: boolean): ClimateGroup {
  if (name[0] === 'E') return 1;
  if (name.startsWith('BW')) return 8;
  if (!trees || name.startsWith('BS')) return 7;
  if (name[0] === 'A') return name === 'Aw' ? 9 : 10;
  if (name[0] === 'D') return /[cd]$/.test(name) ? 2 : 3;
  if (name[1] === 's') return 6;
  return name === 'Cfb' || name === 'Cfc' ? 4 : 5;
}

/** 0 to 1: how much the summer is the dry season, without the jump between the classes. */
export function drySummerOf(climate: Climate): number {
  const { april, october } = halves(climate), north = northernSummer(climate);
  return north * drySummer(april, october) + (1 - north) * drySummer(october, april);
}

function drySummer(summer: Half, winter: Half): number {
  const { month, share, dryWinterShare, warmHalf } = climateValues.drySummer;
  const low = Math.min(...summer.rain), warm = sum(summer.rain), year = warm + sum(winter.rain);
  const over = (rain: number, most: number) => most > 0 ? rain / most : 1;
  const isDryWinter = ramp(dryWinterShare, over(Math.min(...winter.rain), Math.max(...summer.rain)));
  return ramp(month, low) * ramp(share, over(low, Math.max(...winter.rain)))
    * (1 - isDryWinter * ramp(warmHalf, year > 0 ? warm / year : 0.5));
}

/** The warmer half of the year is the summer, on either side of the equator. */
function seasons(climate: Climate): { summer: Half; winter: Half } {
  const { april, october } = halves(climate);
  return sum(april.t) > sum(october.t) ? { summer: april, winter: october } : { summer: october, winter: april };
}

const northernSummer = (climate: Climate): number => ramp(climateValues.aridity.northernSummer, aprilWarmer(climate));

/** Mean temperature of April to September over that of October to March. */
function aprilWarmer(climate: Climate): number {
  const { april, october } = halves(climate);
  return (sum(april.t) - sum(october.t)) / 6;
}
