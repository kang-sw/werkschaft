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
    /** Height over the snow line where patches begin and where the cover is closed, m. A guess. */
    patches: [-200, 0] as Ramp,
    /** The same for level ground where only the closed cover counts, with its middle on the line. */
    level: [-100, 100] as Ramp,
    /**
     * The line lies this much higher on a slope that faces the equator and lower on one that
     * faces away. The slope counts over the first pair, the distance from the equator in
     * degrees over the second.
     */
    aspect: 100, aspectSlope: [0.05, 0.3] as Ramp, aspectLatitude: [0, 15] as Ramp,
    /** Slope from which snow slides off, 45 degrees in the middle. */
    rest: [1.2, 0.8] as Ramp,
  },
  /** Warmest month at which turf gives way to stones, 3 degrees below the tree line. A guess. */
  green: { warmest: 7 },
  /** Warmest month at which ice stays for good. */
  ice: [0, -1.5] as Ramp,
  /** Slope from which ice by rule leaves the rock bare. */
  iceSlope: [1.05, 0.75] as Ramp,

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

  /**
   * How one group of climates passes into the next, for all that is mixed from the rows
   * below. The middle of each transition is the limit of the classes. The widths are
   * guesses. Trees, the dry summer and the dry winter pass as given above.
   */
  blend: {
    /** Humidity from steppe to desert. */
    desert: [0.6, 0.4] as Ramp,
    /** Coldest month: from cold to mild winters, and on to the tropics. */
    mildWinter: [-2, 2] as Ramp, tropical: [16, 20] as Ramp,
    /** Warmest month from cool to hot summers. */
    hotSummer: [20, 24] as Ramp,
    /** The fourth warmest month, from the northern forest to summers that last. */
    longSummer: [8, 12] as Ramp,
    /** mm of the driest month over what a rain forest needs, from savanna to rain forest. */
    rainForest: [-15, 15] as Ramp,
  },

  /**
   * What each group of climates looks like: the middle of the group, before blending.
   *
   * plants: shares in % of broadleaf that drops its leaves (B), evergreen broadleaf (E),
   * conifers (C), palms (P) and shrubs (S). height: of all of them, m.
   * trees and shrubs: part of the open ground they cover where the map has nothing.
   * bare: least and most part of the ground without grass, the most where it is dry.
   * Colours are sRGB, before light. stones is the second colour of bare earth.
   *
   * Group 3 stands for the accepted pictures, which keep their own colours, river and
   * groves. Its row is only the nearest to them that is known.
   */
  groups: {
    1: { plants: { B: 0, E: 0, C: 0, P: 0, S: 100 }, height: [0.3, 1], trees: 0, shrubs: 0, bare: [0.35, 0.35],
      green: '6B7048', straw: '8A8060', earth: '6A6258', stones: '7C766C', rock: '77767A', shallow: '5E7F86', deep: '1E3A48', river: '5E7F86' },
    2: { plants: { B: 20, E: 0, C: 80, P: 0, S: 0 }, height: [10, 18], trees: 0.4, shrubs: 0, bare: [0, 1],
      green: '5C6A3A', straw: '8C8258', earth: '5A4C3C', stones: '6A5F50', rock: '7A7672', shallow: '4A5A50', deep: '1B2A2E', river: '3E3A2C' },
    // 0.067 is the part that the noise of the trial leaves above groveCutoff.
    3: { plants: { B: 65, E: 0, C: 35, P: 0, S: 0 }, height: [14, 22], trees: 0.067, shrubs: 0, bare: [0, 1],
      green: '5F7338', straw: 'A08F62', earth: '6E5A44', stones: '80796F', rock: '80796F', shallow: '5C7568', deep: '20383E', river: '5C7568' },
    4: { plants: { B: 65, E: 10, C: 25, P: 0, S: 0 }, height: [15, 25], trees: 0.08, shrubs: 0, bare: [0, 1],
      green: '5E7F38', straw: '8E9258', earth: '5E4A38', stones: '6E6050', rock: '77746C', shallow: '5A746A', deep: '1F3840', river: '4C5A4C' },
    5: { plants: { B: 25, E: 50, C: 20, P: 5, S: 0 }, height: [12, 22], trees: 0.1, shrubs: 0, bare: [0, 1],
      green: '5F7C34', straw: '9A9058', earth: '8A5E40', stones: '8E7258', rock: '857868', shallow: '5E8878', deep: '1E4650', river: '66684A' },
    6: { plants: { B: 0, E: 45, C: 30, P: 0, S: 25 }, height: [5, 12], trees: 0.04, shrubs: 0, bare: [0, 1],
      green: '74803F', straw: 'B8A269', earth: '9A7452', stones: 'A08C70', rock: 'A79A84', shallow: '6FB0AE', deep: '1A4C66', river: '6FB0AE' },
    7: { plants: { B: 10, E: 0, C: 0, P: 0, S: 90 }, height: [0.5, 5], trees: 0, shrubs: 0.03, bare: [0.55, 1],
      green: '8A8650', straw: 'B6A070', earth: 'A08460', stones: '958064', rock: '94826C', shallow: '7E9E90', deep: '2C5058', river: '7C6C50' },
    // Hardly any grass shows its colours here, as the ground is bare. A river that does run has the brown of group 7.
    8: { plants: { B: 0, E: 0, C: 0, P: 0, S: 100 }, height: [0.3, 1.5], trees: 0, shrubs: 0.008, bare: [1, 1],
      green: '8A8650', straw: 'B6A070', earth: 'C4A274', stones: 'A88E6E', rock: '9A7A5C', shallow: '7CB8B0', deep: '1C5468', river: '7C6C50' },
    9: { plants: { B: 60, E: 25, C: 0, P: 5, S: 10 }, height: [6, 14], trees: 0.12, shrubs: 0, bare: [0, 1],
      green: '6F8036', straw: 'BFA25E', earth: 'A4623C', stones: 'A07850', rock: '8C7058', shallow: '6E8E70', deep: '2A4C48', river: '84683E' },
    // Its own shallow water is the turquoise below, which needs sand. Without it that of group 9 is a guess.
    10: { plants: { B: 0, E: 85, C: 0, P: 15, S: 0 }, height: [20, 40], trees: 0.6, shrubs: 0, bare: [0, 0],
      green: '3F6428', straw: '6E7A3A', earth: '9A5434', stones: '8A6248', rock: '6E665A', shallow: '6E8E70', deep: '14506A', river: '7E6440' },
  },
  palette: {
    /** Groves of the accepted pictures stand where their noise is over this. */
    groveCutoff: 0.74,
    /** Humidity from the least to the most bare ground, and the bare part of a savanna in its dry season. */
    bare: [1.2, 0.35] as Ramp, drySavanna: 0.16,
    /** Ground for the map or a dry bed: desert sand and gravel. */
    sand: 'D0AE7C', gravel: 'A88E6E',
    /** Water of rivers below ice, and of a warm sea over sand. */
    milky: '8FA6A6', turquoise: '6CC0B0',
    /** Coldest month above which a sea can be turquoise. At 18 there is none of it yet. */
    turquoiseWarmth: [18, 20] as Ramp,
    /** What the ground colours are multiplied by, and how far they are greyed. Rock and water stay as they are. */
    tint: { green: [0.28, 0.34], straw: [0.27, 0.26], earth: [0.28, 0.45], stones: [0.28, 0.3], gravel: [0.28, 0.3], sand: [0.27, 0.2] },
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

  /** Where the map has no wood. Slopes are rise over run. */
  woods: {
    slope: [0.19, 0.29] as Ramp,
    /** Distance to water, m, and the part that the noise of the trial leaves over its cutoff of 0.6 there. */
    riverside: [42, 26] as Ramp, riversideShare: 0.271,
    /** Coldest month from which the trees at water in a desert are palms. */
    palms: [4, 6] as Ramp,
  },
  /** Where the ground shows. */
  slopes: {
    /** Rock where no trees stand and where they do, and the loose stones below it. */
    rock: [0.42, 0.82] as Ramp, woodedRock: [1.1, 1.45] as Ramp, scree: [0.24, 0.46] as Ramp,
    /** Height over the green line at which turf ends, m. A guess. */
    turf: [100, -100] as Ramp,
  },
  /** Least part of mapped grass that is grass in any climate. A guess, as the kind also holds heath and scrub. */
  mappedGrass: 0.5,
  /** A bog between the grass: linear colour of its wet parts, their share, and how dark the grass is. */
  wetland: { dark: [0.04, 0.041, 0.022], share: 0.5, grass: 0.75 },

  water: {
    /** R60 over which a bed that dries up has water. */
    intermittent: [120, 180] as Ramp,
    /** T30 below which still water freezes, and the slope at which a river is slow enough. The slopes are guesses. */
    freeze: [-5, -7] as Ramp, slow: [0.02, 0.01] as Ramp,
    /** m from mapped ice within which rivers are milky. A guess. */
    milky: [10_000, 5000] as Ramp,
    /** m to mapped sand and to the nearest river for a turquoise sea. The widths are guesses. */
    sand: [1000, 300] as Ramp, mouth: [3000, 3500] as Ramp,
  },

  /** By rule only on level ground, up to relief m over the wider ground and with a settlement or a farm road within reach. */
  fields: { humidity: 0.7, warmest: 12, never: [1, 2, 8, 10] as readonly number[], slope: 0.1, relief: 2, reach: 1500 },
  /** The only rule by position. A window of three months, each warmer than month, with more than rain in all. */
  paddy: { month: 20, rain: 400, west: 65, east: 150, north: 46, slope: 0.055 },
} as const;
