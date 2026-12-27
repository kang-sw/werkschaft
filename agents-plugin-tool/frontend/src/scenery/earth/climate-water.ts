import { lerp } from '../math-utils.ts';
import { ramp } from './climate-class.ts';
import type { Colour, Palette } from './climate-palette.ts';
import { climateValues } from './climate-values.ts';
import type { Answer, Site } from './cover.ts';
import type { WaterArea, WaterLine } from './place.ts';
import type { Season } from './season.ts';

export type Water = {
  kind: Answer<WaterArea['kind'] | WaterLine['kind']>;
  /** 0 a dry bed to 1 water. From over 0.5 on the spot counts as water. */
  wet: Answer<number>;
  /** 0 open to 1 ice on the water. */
  frozen: Answer<number>;
  /** Linear, before light and without ice. A river has one colour for both. */
  colour: Answer<{ shallow: Colour; deep: Colour }>;
};

const rivers: ReadonlySet<string> = new Set(['river', 'stream', 'canal', 'drain', 'ditch']);

export const isRiver = (kind: string): boolean => rivers.has(kind);

/** The mapped water at a spot. Water that stays counts before a bed that dries up, and then an area before a line. */
export function waterAt({ area, flow }: Site): Site['area'] | Site['flow'] {
  return area && (!area.intermittent || !flow || flow.intermittent) ? area : flow;
}

/**
 * T30 is that at the height of the spot, and closed how far level ground has a closed
 * snow cover there, half at the line. iceDistance is that to the nearest mapped ice.
 */
export function waterOf(water: NonNullable<Site['area'] | Site['flow']>, site: Site, season: Season, { water: colours, turquoiseFit }: Palette, T30: number, closed: number, iceDistance?: number): Water {
  const { kind, intermittent } = water, values = climateValues.water;
  return {
    kind: { value: kind, source: 'map', reason: `mapped ${kind}` },
    wet: intermittent
      ? { value: ramp(values.intermittent, season.R60), source: 'rule', reason: `dries up, with ${Math.round(season.R60)} mm of rain in 60 days` }
      : { value: 1, source: 'map', reason: 'mapped as water that stays' },
    frozen: frozenOf(kind, site, T30, closed),
    colour: isRiver(kind) ? riverColour() : kind === 'sea' ? seaColour() : { value: { shallow: colours.shallow, deep: colours.deep }, source: 'rule', reason: 'lakes of this climate' },
  };

  function riverColour(): Water['colour'] {
    const milky = iceDistance === undefined ? 0 : ramp(values.milky, iceDistance), colour = mixed(colours.river, colours.milky, milky);
    return milky > 0
      ? { value: { shallow: colour, deep: colour }, source: 'map', reason: `milky, as mapped ice is ${Math.round(iceDistance!)} m away` }
      : { value: { shallow: colour, deep: colour }, source: 'rule', reason: 'rivers of this climate' };
  }

  function seaColour(): Water['colour'] {
    const { sandDistance, mouthDistance } = site;
    const shore = sandDistance === undefined ? 0 : ramp(values.sand, sandDistance), clear = mouthDistance === undefined ? 1 : ramp(values.mouth, mouthDistance);
    const reason = turquoiseFit === 0 ? 'sea of this climate, too cool for turquoise'
      : shore === 0 ? 'sea of this climate, with no mapped sand at the shore'
        : clear === 0 ? 'sea of this climate, with a river near' : 'warm sea at mapped sand, away from rivers';
    return { value: { shallow: mixed(colours.shallow, colours.turquoise, turquoiseFit * shore * clear), deep: colours.deep }, source: 'rule', reason };
  }
}

function frozenOf(kind: Water['kind']['value'], { slope, seaDistance }: Site, T30: number, closed: number): Water['frozen'] {
  const { freeze, slow } = climateValues.water, no = (reason: string): Water['frozen'] => ({ value: 0, source: 'rule', reason });
  if (kind === 'sea') return no('the sea stays open');
  if (seaDistance !== undefined) return no('a place at the sea');
  const cold = ramp(freeze, T30), still = !isRiver(kind) || kind === 'canal' ? 1 : slope === undefined ? 0 : ramp(slow, slope);
  if (cold === 0) return no(`${T30.toFixed(1)} °C over 30 days`);
  if (closed === 0) return no('below the closed snow cover');
  if (still === 0) return no(slope === undefined ? 'a river of unknown slope' : 'a fast river');
  return { value: Math.min(cold, closed, still), source: 'rule', reason: `${T30.toFixed(1)} °C over 30 days with snow` };
}

const mixed = (a: Colour, b: Colour, part: number): Colour => [lerp(a[0], b[0], part), lerp(a[1], b[1], part), lerp(a[2], b[2], part)];
