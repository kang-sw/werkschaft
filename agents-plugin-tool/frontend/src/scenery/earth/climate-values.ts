// All numbers of the climate rules. They are provisional: a review of the pictures
// corrects them here and nowhere else. The cutoffs of the climate classes are
// definitions and stay.
//
// A pair is a transition: the effect starts at the first number and is complete at
// the second, which can be the smaller one. Temperatures are °C, rain and the water
// in snow and soil are mm, heights m.

/** From where an effect starts to where it is complete. */
export type Ramp = readonly [from: number, to: number];

export const climateValues = {
  /** °C lost per metre of height. */
  lapse: 0.0065,

  /** Where the climate table has no cell for a place. */
  gaps: {
    /** The nearest cell stands in up to this far from its centre, m. A guess. */
    nearest: 200_000,
    earthRadius: 6_371_008.8,
    /**
     * Beyond that everything south of this latitude counts as land under ice. Its
     * warmest month at sea level falls evenly from the first temperature there to
     * the second at the pole. An estimate, as the table has no Antarctic values.
     */
    polar: { south: -60, warmest: [-2, -20] },
  },

  /** Climate classes after Köppen and Geiger as in Peel and others, 2007. */
  classes: {
    /** Dryness limit in mm a year: 10 * (2 * mean temperature + the number for the season of the rain). */
    limit: { rainInWinter: 0, rainAllYear: 14, rainInSummer: 28, seasonShare: 0.7 },
    desert: 0.5, steppe: 1, hotDry: 18,
    tropical: 18, polar: 10, iceCap: 0, frost: 0, severeFrost: -38,
    hotSummer: 22, mildMonth: 10, mildMonths: 4,
    rainForestMonth: 60, monsoon: { base: 100, perYear: 1 / 25 },
    drySummerMonth: 40, drySummerShare: 1 / 3, dryWinterShare: 1 / 10,
  },

  /** The same limits as transitions, for all that shows in a picture. */
  aridity: {
    /** A where the dryness limit is so low that no climate is dry. Also the highest A. */
    most: 100,
    /**
     * Share of the rain of a year in the warm half that makes the limit higher. The cool half
     * lowers it alike. Both this and the next have the exact switch in their middle.
     */
    seasonShare: [0.65, 0.75] as Ramp,
    /** Mean of April to September minus mean of October to March, by which the halves swap at the equator. */
    northernSummer: [-1, 1] as Ramp,
  },
  drySummer: {
    month: [50, 30] as Ramp, share: [0.43, 0.23] as Ramp,
    /** A dry winter outweighs a dry summer if more rain falls in the warm half. */
    dryWinterShare: [0.13, 0.07] as Ramp, warmHalf: [0.45, 0.55] as Ramp,
  },

  /**
   * Whether trees can stand by themselves. Each need is met half in the middle of its
   * transition, and trees stand where every need is met at least half: 10 °C in the warmest
   * month, 1 for A, 150 mm in the warm months and the least rain of a year.
   */
  trees: {
    warmestRamp: [8.5, 11.5] as Ramp, humidityRamp: [0.8, 1.2] as Ramp, growthRainRamp: [100, 200] as Ramp,
    /**
     * Least rain of a year in mm: the first at a biotemperature up to the first, the second
     * from the second on, and evenly between. The biotemperature is the mean of the months,
     * each held within the range. The idea is from the life zones of Holdridge, but the two
     * biotemperatures and the two amounts are provisional and not values of his that were
     * checked. No class depends on them.
     */
    leastRain: { range: [0, 30], biotemperature: [6, 8.5], rain: [150, 500] },
    /** Rain of a year over that least. */
    rainRamp: [0.85, 1.15] as Ramp,
  },
  /** Months above this count for the rain of the growing season. */
  growth: { month: 5, monthRamp: [4, 6] as Ramp },

  /** Days before the date that count for T30, for R60 and for the water in the soil. */
  meanDays: 30, rainDays: 60, soilDays: 150,
  dryMonth: 40,
  /** Days after which the water of a shower has sunk to 1/e, in the reach of trees and of grass. */
  soil: { rootDecay: 45, topDecay: 25, root: [10, 130] as Ramp },

  leaf: {
    warmth: [6, 12] as Ramp,
    /** Coldest month from which trees keep their leaves, and the same where the summer is dry. */
    evergreen: [2, 12] as Ramp, evergreenDrySummer: [-3, 5] as Ramp,
    /** Part of the evergreen leaves and of any crown that is left in a dry season. */
    evergreenLeast: 0.82, crownLeast: 0.38,
    /** Coldest month up to which conifers grow. */
    needle: [17, 10] as Ramp,
    /** Trees grow up to this much higher where it is wet and never cold. */
    tallGain: 0.8, tallRain: [900, 2300] as Ramp,
  },
  grass: { warmth: [3, 12] as Ramp, water: [8, 45] as Ramp },

  snow: {
    days: 365,
    /** Temperature of a day at which none and all of the rain falls as snow. */
    fall: [2.5, -1.5] as Ramp,
    /** mm of melt for each degree above meltFrom in a day. */
    melt: 3.5, meltFrom: -0.5,
    /** Water in the snow that makes a closed cover, about 12 cm of snow. */
    closed: 25,
    /** The search for the line starts this far below the spot and ends above every mountain. */
    below: 6000, top: 9000,
    /**
     * Water in the snow at the top. Where hardly enough falls in a year for a closed
     * cover, the line moves up to the top by this and does not jump there.
     */
    scarce: [25, 30] as Ramp,
    /** The search halves its range until it is this small, in m. */
    precision: 1,
  },
  /** Warmest month at which turf gives way to stones, 3 degrees below the tree line. A guess. */
  green: { warmest: 7 },
  /** Warmest month at which ice stays for good. */
  ice: [0, -1.5] as Ramp,

  /**
   * The accepted look of a cold and dry winter after a warm and wet summer: brown
   * grass, bare trees, high lines. It counts by the values here and not by the class.
   */
  winter: {
    coldest: [6, 4] as Ramp, range: [18, 22] as Ramp, warmest: [18, 22] as Ramp, now: [11, 7] as Ramp,
    snowLine: 3500, greenLine: 1800,
    /** Water in the snow at the spot over which the snow line returns to the calculated one. */
    snowWater: [14, 25] as Ramp,
  },

  /** How the ground and the map are measured at a spot, in m. */
  site: {
    /** The slope is taken between heights this far to each side. */
    slopeArm: 30,
    /** The wider ground is a square that reaches this far to each side, in that many steps from its middle. */
    wideReach: 240, wideSteps: 2,
    /** So close to the line of a stream or river a spot counts as on it. A guess, as lines have no width. */
    onFlow: 5,
  },

  fields: { humidity: 0.7, warmest: 12, never: [1, 2, 8, 10] as readonly number[] },
  /** The only rule by position. A window of three months, each warmer than month, with more than rain in all. */
  paddy: { month: 20, rain: 400, west: 65, east: 150, north: 46 },
} as const;
