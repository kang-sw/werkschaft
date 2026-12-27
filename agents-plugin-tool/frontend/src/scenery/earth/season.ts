import { lerp } from '../math-utils.ts';
import { aridityOf, classOf, drySummerOf, groupOf, growthRainOf, humidityOf, rainFitOf, ramp, sum } from './climate-class.ts';
import type { ClimateClass, ClimateGroup } from './climate-class.ts';
import { climateValues } from './climate-values.ts';
import type { Climate } from './climate.ts';
import type { Point } from './place.ts';

/**
 * What the climate makes of one spot on one day. class, group, dry, trees, fields and
 * paddy change at once. A and Rw follow their definitions and can jump too. All other
 * numbers change gradually with the climate, the height and the day, so that pictures
 * should be drawn from those.
 */
export type Season = {
  /** The values behind the answer, with their source. */
  climate: Climate;
  class: ClimateClass;
  group: ClimateGroup;

  /** Mean temperature of the 30 days before, °C. */
  T30: number;
  /** Rain of the 60 days before, mm. */
  R60: number;
  /** Warmest and coldest month, °C. */
  Tmax: number;
  Tmin: number;
  /** Rain of a year over the dryness limit, at most 100. Below 0.5 is desert, below 1 steppe. */
  A: number;
  /** A without jumps. */
  humidity: number;
  /** Rain in the months warmer than 5 °C, mm. */
  Rw: number;
  /** Rw without jumps. */
  growthRain: number;
  /** Months in a row with less than 40 mm, up to and with this one. */
  dry: number;
  /** 0 to 1: how much the summer is the dry season. It means little in a desert, where it changes within a mm of rain. */
  drySummer: number;
  /** mm of rain still in the ground, in the reach of grass and of trees. */
  topWater: number;
  rootWater: number;
  /** 0 to 1: how well trees are supplied by rootWater. */
  moisture: number;

  /** 0 to 1: how well trees can stand without help, by the need that is met least. */
  treeFit: number;
  /** Whether they can, which is a treeFit of 0.5 or more and nothing else. */
  trees: boolean;
  /** Whether the climate allows fields where the map has none. Slope and settlement are not looked at. */
  fields: boolean;
  /** Whether rice can stand in water, by climate and part of the world. It does not include fields, as mapped farmland needs no guess. */
  paddy: boolean;

  /** 0 straw to 1 green grass. */
  green: number;
  /** 0 bare to 1 full leaves, over all trees that the climate brings. */
  leaf: number;
  /** 0 to 1: trees that keep their leaves. */
  evergreen: number;
  /** 0 to 1: trees that can be conifers. */
  needle: number;
  /** Density of the crowns that have leaves, 0.38 to 1. */
  thin: number;
  /** Height of the trees over their usual height, 1 to 1.8. */
  tall: number;
  /** 0 to 1: green plants below the trees. */
  floor: number;

  /** Water in the snow at the spot, mm. 25 is a closed cover. */
  snowWater: number;
  /** Elevation from which the snow cover is closed, m. 9000 where it is nowhere. */
  snowLine: number;
  /** Elevation up to which turf grows, m. */
  greenLine: number;
  /** 0 to 1: ice that stays all year. */
  ice: number;
  /** 0 to 1: how much the accepted look of a dry and cold winter holds today. */
  winter: number;
};

/** Weather of the days up to this one, which has index 0. Rain is mm in a day. */
type Days = { month: number[]; t: number[]; rain: number[] };

const dayLength = 864e5;
const monthLength = [31, 28.25, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31], meanMonth = 30.4;

/** The hour of the date does not count, only its day in UTC. Throws if it has none. */
export function seasonOf(climate: Climate, point: Point, date: Date): Season {
  const { t, rain, height } = climate, values = climateValues, days = daysBefore(climate, date);
  const Tmax = Math.max(...t), Tmin = Math.min(...t);
  const T30 = sumBefore(values.meanDays, i => t[days.month[i]!]!) / values.meanDays;
  const R60 = sumBefore(values.rainDays, i => rain[days.month[i]!]! / monthLength[days.month[i]!]!);

  const A = aridityOf(climate), humidity = humidityOf(climate), name = classOf(climate), drySummer = drySummerOf(climate);
  const Rw = sum(rain.filter((_, month) => t[month]! > values.growth.month));
  const growthRain = growthRainOf(climate);
  const treeFit = Math.min(ramp(values.trees.warmestRamp, Tmax), rainFitOf(climate, growthRain));
  const trees = treeFit >= 0.5;
  const group = groupOf(name, trees);

  const stored = (decay: number) => sumBefore(values.soilDays, i => days.rain[i]! * Math.exp(-(i - 1) / decay));
  const rootWater = stored(values.soil.rootDecay), topWater = stored(values.soil.topDecay), moisture = ramp(values.soil.root, rootWater);

  const winter = ramp(values.winter.coldest, Tmin) * ramp(values.winter.range, Tmax - Tmin) * ramp(values.winter.warmest, Tmax)
    * treeFit * (1 - drySummer) * ramp(values.winter.now, T30);
  const evergreen = lerp(ramp(values.leaf.evergreen, Tmin), ramp(values.leaf.evergreenDrySummer, Tmin), drySummer);
  const snowWater = snowAt(days, 0);

  return {
    climate, class: name, group,
    T30, R60, Tmax, Tmin, A, humidity, Rw, growthRain, dry: dryMonths(rain, days.month[0]!), drySummer, topWater, rootWater, moisture,
    treeFit, trees,
    fields: !values.fields.never.includes(group) && A > values.fields.humidity && Tmax > values.fields.warmest,
    paddy: canFlood(climate, point),
    green: ramp(values.grass.warmth, T30) * ramp(values.grass.water, topWater) * (1 - winter),
    leaf: treeFit * leavesOf(T30, evergreen, moisture) * (1 - winter),
    evergreen,
    needle: ramp(values.leaf.needle, Tmin),
    thin: lerp(values.leaf.crownLeast, 1, moisture),
    tall: 1 + values.leaf.tallGain * ramp(values.leaf.tallRain, growthRain) * evergreen,
    floor: evergreen * moisture,
    snowWater,
    snowLine: lerp(snowLineOf(days, height), values.winter.snowLine, winter * (1 - ramp(values.winter.snowWater, snowWater))),
    greenLine: lerp(height + (Tmax - values.green.warmest) / values.lapse, values.winter.greenLine, winter),
    ice: ramp(values.ice, Tmax),
    winter,
  };
}

/** 0 bare to 1 full leaves of trees that stand, whatever lets them, before the winter of the accepted pictures. */
export function leavesOf(T30: number, evergreen: number, moisture: number): number {
  const { warmth, evergreenLeast } = climateValues.leaf;
  return lerp(ramp(warmth, T30), lerp(evergreenLeast, 1, moisture), evergreen);
}

function daysBefore({ t, rain }: Climate, date: Date): Days {
  const today = Date.UTC(date.getUTCFullYear(), date.getUTCMonth(), date.getUTCDate());
  if (Number.isNaN(today)) throw new RangeError('season: the date is not valid');
  const days: Days = { month: [], t: [], rain: [] };
  for (let i = 0; i < climateValues.snow.days; i++) {
    const day = new Date(today - i * dayLength), month = day.getUTCMonth();
    // The mean of a month holds in its middle, and a straight line leads to the next one.
    const off = (day.getUTCDate() - 15.5) / 30.5, beside = (month + (off < 0 ? 11 : 1)) % 12, part = Math.abs(off);
    days.month.push(month);
    days.t.push(lerp(t[month]!, t[beside]!, part));
    days.rain.push(lerp(rain[month]!, rain[beside]!, part) / meanMonth);
  }
  return days;
}

/** Over the whole days before this one. */
function sumBefore(count: number, value: (day: number) => number): number {
  let total = 0;
  for (let i = 1; i <= count; i++) total += value(i);
  return total;
}

function dryMonths(rain: readonly number[], month: number): number {
  let count = 0;
  while (count < 12 && rain[(month - count + 12) % 12]! < climateValues.dryMonth) count++;
  return count;
}

function canFlood({ t, rain }: Climate, { lat, lon }: Point): boolean {
  const { month: warm, rain: least, west, east, north } = climateValues.paddy;
  if (!(lon > west && lon < east && lat < north)) return false;
  return t.some((_, first) => {
    const window = [first, (first + 1) % 12, (first + 2) % 12];
    return window.every(month => t[month]! > warm) && sum(window.map(month => rain[month]!)) > least;
  });
}

/** Water in the snow this many metres above the spot, after a year of snowfall and melt. It never falls with the height. */
function snowAt({ t, rain }: Days, up: number): number {
  const { fall, melt, meltFrom } = climateValues.snow, colder = up * climateValues.lapse;
  let water = 0;
  for (let i = t.length - 1; i >= 0; i--) {
    const warmth = t[i]! - colder;
    water = Math.max(0, water + rain[i]! * ramp(fall, warmth) - melt * Math.max(0, warmth - meltFrom));
  }
  return water;
}

/** Elevation at which the snow cover closes. As snowAt rises with the height, there is one such place. */
function snowLineOf(days: Days, height: number): number {
  const { closed, below, top, scarce, precision } = climateValues.snow;
  let low = -below, high = top - height, lowWater = snowAt(days, low), highWater = snowAt(days, high);
  if (highWater <= closed) return top;
  if (lowWater >= closed) return height + low;
  const most = highWater;
  while (high - low > precision) {
    const middle = (low + high) / 2, water = snowAt(days, middle);
    if (water < closed) { low = middle; lowWater = water; } else { high = middle; highWater = water; }
  }
  const line = height + lerp(low, high, (closed - lowWater) / (highWater - lowWater));
  return lerp(top, line, ramp(scarce, most));
}
