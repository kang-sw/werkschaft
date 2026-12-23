import { clamp, lerp, smoothstep, DEG, mulberry32 } from './math-utils.ts';
import { hashSeed, weatherSalt } from './sky-presets.ts';
import { MAX_HEROES, MAX_LOBES } from './sky-shaders.ts';
import type { ConcreteSkyArchetypeId, Vec4 } from './types.ts';

/** Highest flat base; keeps every ceiling inside the 12.5 km hero march. */
const MAX_FLOOR_M = 6800;

type Random = () => number;
type Lobe = [number, number, number, number];
interface HeroSpec {
  t: Lobe[];
  az: number;
  dist: number;
  /** Elevation of the flat base above the horizon in degrees; omitted rests on the condensation level. */
  el?: number;
  sx?: number;
  sy?: number;
  amp: number;
  veil?: boolean;
  /** Thin horizontal sheet, [altitude above the base, radius, half thickness] in km. */
  sheet?: [number, number, number];
}
export interface SeededComposition {
  heroA: Float32Array;
  heroB: Float32Array;
  heroC: Float32Array;
  lobes: Float32Array;
  heroAz: number[];
  heroCount: number;
  veil: Vec4;
  veilY: number;
}

// Procedural hero cloud lobe builders in km: [lateral, altitude above the cloud's own flat base, depth, radius].
// Every builder is wider than it is tall: no stacked columns and no overhanging caps.
function rngRange(rng: Random, a: number, b: number): number {
  return a + (b - a) * rng();
}

/** Fair-weather cumulus: one off-centre dome with trailing shoulders. */
function makePuffLobes(rng: Random): Lobe[] {
  const w = rngRange(rng, 0.88, 1.24);
  const lean = rngRange(rng, -0.55, 0.55);
  const tail = rng() < 0.5 ? -1 : 1;
  return [
    [0.0, 0.40, 0.0, rngRange(rng, 0.70, 0.88)],
    [-1.02 * w, 0.30, rngRange(rng, -0.35, 0.35), rngRange(rng, 0.50, 0.68)],
    [1.04 * w, 0.32, rngRange(rng, -0.35, 0.35), rngRange(rng, 0.52, 0.70)],
    [lean, rngRange(rng, 0.92, 1.18), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.46, 0.62)],
    [tail * rngRange(rng, 1.75, 2.1) * w, 0.22, rngRange(rng, -0.4, 0.4), rngRange(rng, 0.32, 0.44)],
  ];
}

/** Rolling cumulus bank: a long uneven ridge with two soft crests. */
function makeBankLobes(rng: Random): Lobe[] {
  const w = rngRange(rng, 0.92, 1.22);
  const peak = rngRange(rng, -1.7, 1.7);
  const lobes: Lobe[] = [];
  for (let i = 0; i < 6; i++) {
    const x = lerp(-3.7, 3.7, i / 5) + rngRange(rng, -0.3, 0.3);
    const swell = 1 - 0.42 * clamp(Math.abs(x - peak) / 4.2, 0, 1);
    lobes.push([x * w, 0.42 * swell, rngRange(rng, -0.8, 0.8), rngRange(rng, 0.98, 1.24) * swell]);
  }
  lobes.push([(peak - rngRange(rng, 0.5, 0.95)) * w, rngRange(rng, 1.05, 1.42), rngRange(rng, -0.3, 0.3), rngRange(rng, 0.68, 0.90)]);
  lobes.push([(peak + rngRange(rng, 0.6, 1.15)) * w, rngRange(rng, 0.88, 1.20), rngRange(rng, -0.3, 0.3), rngRange(rng, 0.62, 0.82)]);
  return lobes;
}

/** Low relief that breaks up the outline of a stratus sheet. */
function makeDeckLobes(rng: Random): Lobe[] {
  const lobes: Lobe[] = [];
  for (let i = 0; i < 5; i++) {
    lobes.push([lerp(-3.8, 3.8, i / 4) + rngRange(rng, -0.6, 0.6), rngRange(rng, 0.24, 0.44),
      rngRange(rng, -1.5, 1.5), rngRange(rng, 0.50, 0.78)]);
  }
  return lobes;
}

/** Altocumulus field: faint relief inside a thin sheet that the noise breaks into cloudlets. */
function makeFlockLobes(rng: Random): Lobe[] {
  const lobes: Lobe[] = [];
  const shear = rngRange(rng, -0.7, 0.7);
  for (let i = 0; i < 4; i++) {
    const x = lerp(-2.0, 2.0, i / 3) + rngRange(rng, -0.35, 0.35);
    lobes.push([x, 0.16, x * shear + (i % 2 ? 0.7 : -0.7) + rngRange(rng, -0.4, 0.4), rngRange(rng, 0.30, 0.42)]);
  }
  return lobes;
}

function makeLenticularLobes(rng: Random): Lobe[] {
  // Subtle compact crown lobes embedded inside the smooth horizontal lenticular ellipsoid (never dangling spheres!).
  return [
    [0.0, 0.52, 0.0, rngRange(rng, 0.42, 0.56)],
    [rngRange(rng, -0.9, -0.5), 0.42, 0.0, rngRange(rng, 0.34, 0.46)],
    [rngRange(rng, 0.5, 0.9), 0.42, 0.0, rngRange(rng, 0.34, 0.46)],
  ];
}

export function buildSeededComposition(seed: number, resolvedArch: ConcreteSkyArchetypeId, baseM: number, coverage: number, preset: { veil: number }): SeededComposition {
  const rng = mulberry32(hashSeed(seed, weatherSalt(resolvedArch) ^ 0x243f6a88));
  const cov = clamp(coverage, 0, 1);
  const coalesce = smoothstep(0.42, 0.96, cov);
  const lowSparse = smoothstep(0.08, 0.36, cov);
  const side = rng() < 0.5 ? -1 : 1;
  const specs: HeroSpec[] = [];
  type Range = [number, number];
  // Each formation is placed by azimuth, distance and base elevation, so one
  // sky mixes horizon banks, mid-sky puffs and upper-sky fields.
  const place = (t: Lobe[], az: Range, dist: Range, el: Range | null, sx: Range, amp: Range): HeroSpec => {
    const spec: HeroSpec = { t, az: rngRange(rng, ...az), dist: rngRange(rng, ...dist), sx: rngRange(rng, ...sx),
      sy: rngRange(rng, 0.90, 1.14), amp: rngRange(rng, ...amp) };
    if (el) spec.el = rngRange(rng, ...el);
    specs.push(spec);
    return spec;
  };
  const around = (center: number, spread: number): Range => [center - spread, center + spread];
  // A shallow sheet binds every formation's base, so the erosion noise tears a
  // ragged continuous body instead of leaving bare lobes.
  const shape = (t: Lobe[], amp: Range, alt: number, radius: Range, half: Range) =>
    (az: Range, dist: Range, el: Range | null, sx: Range = [0.95, 1.3]) => {
      const spec = place(t, az, dist, el, sx, amp);
      spec.sheet = [alt, rngRange(rng, ...radius) * spec.sx!, rngRange(rng, ...half)];
      return spec;
    };
  const puff = (...at: Parameters<ReturnType<typeof shape>>) => shape(makePuffLobes(rng), [560, 720], 0.42, [1.7, 2.2], [0.48, 0.62])(...at);
  const bank = (...at: Parameters<ReturnType<typeof shape>>) => shape(makeBankLobes(rng), [600, 760], 0.45, [3.4, 4.2], [0.50, 0.68])(...at);
  const flock = (...at: Parameters<ReturnType<typeof shape>>) => shape(makeFlockLobes(rng), [560, 680], 0.22, [2.0, 2.7], [0.24, 0.32])(...at);
  const deck = (...at: Parameters<ReturnType<typeof shape>>) => shape(makeDeckLobes(rng), [480, 600], 0.28, [3.9, 5.2], [0.32, 0.44])(...at);

  if (resolvedArch === 'close_overhang') {
    // Sculpted cumulus bank floating overhead, with looser puffs stepping down to the rim.
    bank([-20, 20], [9500, 12500], [19, 24], [0.86, 1.02]).veil = true;
    puff(around(-side * 36, 7), [8500, 12000], [9, 15]);
    bank(around(side * 52, 9), [16000, 24000], null);
    flock(around(side * 34, 8), [8000, 10500], [30, 37]);
    puff(around(-side * 64, 8), [10000, 15000], [18, 26]);
    puff(around(-side * 14, 8), [17000, 25000], [3, 7]);
  } else if (resolvedArch === 'mid_sky_towers') {
    // Detached mid-sky puffs at staggered heights, all clear of the condensation base.
    const heights: Range[] = [[15, 21], [24, 31], [23, 28], [13, 19], [25, 33]];
    for (let i = 0; i < 5; i++) {
      puff(around(-64 + i * 32, 8), i === 2 ? [7500, 8500] : [9000, 14000], heights[i]!, [0.82, 1.12]);
    }
  } else if (resolvedArch === 'mega_anvil') {
    // Grand layered cloudscape: decks and banks climb in one sweep from the rim to the upper sky.
    // Neighbouring tiers stay apart in azimuth so they never read as one rising column.
    deck(around(-side * 7, 6), [10500, 14000], [13, 17]).veil = true;
    bank(around(side * 22, 7), [15000, 21000], [2, 5], [1.05, 1.35]);
    puff(around(-side * 36, 6), [8500, 11500], [23, 30]);
    flock(around(side * 27, 5), [9000, 11500], [28, 34]);
    bank(around(-side * 50, 9), [18000, 27000], null, [1.1, 1.45]);
    puff(around(side * 50, 8), [9000, 13000], [13, 19]);
    deck(around(side * 78, 8), [11000, 16000], [18, 25]);
  } else if (resolvedArch === 'cumulus_street') {
    // Receding avenue at one altitude: near puffs ride high overhead, far ones sink toward the rim.
    const count = cov < 0.24 ? 4 : 6;
    const azStart = side * rngRange(rng, 40, 54);
    const azEnd = -side * rngRange(rng, 30, 48);
    const streetAlt = rngRange(rng, 3300, 3900);
    for (let i = 0; i < count; i++) {
      const f = i / (count - 1);
      const dist = lerp(7600, 30000, Math.pow(f, 1.35)) + rngRange(rng, -600, 600);
      const el = Math.atan2(streetAlt - 1000 * f, dist) / DEG;
      const az = around(lerp(azStart, azEnd, f), 5);
      const spec = i === 3 ? bank(az, [dist, dist], [el, el + 1], [0.9, 1.15]) : puff(az, [dist, dist], [el - 1, el + 2], [1.0, 1.35]);
      spec.veil = i === 2;
    }
    bank(around(side * 78, 9), [18000, 28000], [1, 4]);
  } else if (resolvedArch === 'billowing_wall') {
    // Rolling ramparts along the rim with a broken second tier drifting above them.
    bank([-24, -8], [13500, 19000], [2, 5], [1.05, 1.35]).veil = true;
    deck([10, 26], [9500, 13500], [17, 23]);
    bank([26, 42], [15000, 22000], [1, 4], [1.1, 1.4]);
    puff([-46, -32], [8500, 12000], [16, 24]);
    bank([-72, -56], [14000, 21000], [3, 7], [1.05, 1.35]);
    puff([52, 68], [9000, 13000], [20, 28]);
    flock([-14, 4], [8000, 10000], [30, 37]);
  } else if (resolvedArch === 'sky_sea_deck') {
    // Sweeping stratocumulus sheets stepping up from the rim to high overhead.
    deck([-20, -6], [10000, 14000], [12, 17], [1.1, 1.45]);
    deck([14, 28], [9000, 12000], [23, 29], [1.0, 1.35]);
    bank([2, 18], [17000, 25000], [1, 4], [1.2, 1.55]);
    deck([-56, -42], [9500, 13000], [21, 28], [1.0, 1.35]);
    bank([44, 58], [15000, 23000], [2, 6], [1.15, 1.5]);
    deck([64, 80], [10000, 14000], [14, 21], [1.1, 1.45]);
    bank([-86, -72], [17000, 26000], [1, 5], [1.15, 1.5]);
  } else if (resolvedArch === 'flanking_drama') {
    // One-sided cloud hills stepping upward on `side`, open sky with loose altocumulus opposite.
    bank(around(side * 22, 6), [10500, 14000], [7, 11], [0.95, 1.2]).veil = true;
    bank(around(side * 48, 7), [12000, 17000], [15, 21], [0.9, 1.15]);
    flock(around(-side * 18, 8), [8000, 10500], [27, 35]);
    puff(around(side * 6, 6), [8500, 11500], [21, 27], [0.85, 1.1]);
    bank(around(side * 72, 8), [17000, 25000], [1, 4]);
    puff(around(-side * 52, 9), [12000, 18000], [8, 14]);
    puff(around(-side * 26, 7), [20000, 28000], [2, 5], [1.1, 1.45]);
  } else if (resolvedArch === 'high_cirrus_scattered') {
    // Open airy azure sky with boosted high cirrus, one altocumulus field and a few compact puffs.
    puff(around(-side * 16, 8), [9500, 14000], [10, 16], [0.8, 1.05]);
    flock(around(side * 14, 9), [8000, 10500], [25, 33]);
    puff(around(side * 40, 8), [14000, 21000], [4, 9]);
    puff(around(-side * 54, 9), [11000, 16000], [15, 22], [0.8, 1.05]);
    if (cov >= 0.30) flock(around(side * 70, 8), [8500, 12000], [20, 28]);
  } else {
    // alpine_lenticular: sleek wind-sculpted high-altitude alpine wave/lens saucers hovering over the snow peaks!
    const slots: [Range, Range][] = [[[-46, -30], [12, 19]], [[-10, 12], [20, 28]], [[28, 48], [9, 15]], [[-80, -60], [18, 26]]];
    for (const [az, el] of slots) {
      const spec = place(makeLenticularLobes(rng), az, [10000, 19000], el, [1, 1], [230, 330]);
      spec.sy = 1;
      spec.sheet = [0.38, rngRange(rng, 3.6, 5.6), rngRange(rng, 0.40, 0.58)];
    }
    bank(around(66, 10), [20000, 30000], null);
  }

  // Coverage-responsive bridging: above 0.55, 1-2 mid-sky sheets close the gaps
  // so an overcast sky reads as one layered deck.
  if (cov > 0.55) {
    const bridgeCount = cov > 0.80 ? 2 : 1;
    for (let b = 0; b < bridgeCount && specs.length < MAX_HEROES; b++) {
      deck(b === 0 ? [-18, 18] : around(side * 34, 12), [10500, 16000], [9, 18], [1.25, 1.6]);
    }
  }

  // At very low coverage (< 0.24), trim to the first 3 primary clouds so clear days stay crisp & airy.
  const activeSpecs = cov < 0.24 ? specs.slice(0, Math.min(3, specs.length)) : specs;

  const heroA = new Float32Array(MAX_HEROES * 4);
  const heroB = new Float32Array(MAX_HEROES * 4);
  const heroC = new Float32Array(MAX_HEROES * 4);
  const lobes = new Float32Array(MAX_LOBES * 4);
  const heroAz: number[] = [];
  const veil: Vec4 = [0, 0, 1, 0];
  let veilY = 9800;
  let heroCount = 0, lobeCount = 0;

  const breadthGain = lerp(0.76, 1.0, lowSparse) * lerp(1.0, 1.46, coalesce);
  const heightGain = lerp(0.84, 1.0, lowSparse) * lerp(1.0, 1.16, coalesce);
  const radiusGain = lerp(0.82, 1.0, lowSparse) * lerp(1.0, 1.28, coalesce);

  for (const h of activeSpecs) {
    if (heroCount >= MAX_HEROES || lobeCount + h.t.length > MAX_LOBES) break;
    const az = h.az * DEG;
    const fwd: [number, number] = [Math.sin(az), -Math.cos(az)];
    const right: [number, number] = [Math.cos(az), Math.sin(az)];
    const sx = (h.sx ?? 1) * breadthGain;
    const sy = (h.sy ?? 1) * heightGain;
    const sr = ((sx + sy) * 0.5) * radiusGain / Math.max(0.5, (breadthGain + heightGain) * 0.5);
    const first = lobeCount;
    let floor = h.el === undefined ? baseM : clamp(h.dist * Math.tan(h.el * DEG), baseM, MAX_FLOOR_M);
    let bound = 0, top = floor;
    for (const [lat0, alt, depth, r0] of h.t) {
      const lat = lat0 * 1000 * sx;
      const dep = depth * 1000 * sx;
      const r = r0 * 1000 * sr;
      const y = floor + alt * 1000 * sy;
      const x = right[0] * lat - fwd[0] * dep;
      const z = right[1] * lat - fwd[1] * dep;
      lobes.set([x, y, z, r], lobeCount * 4);
      lobeCount++;
      bound = Math.max(bound, Math.hypot(x, z) + r);
      top = Math.max(top, y + r);
    }
    const push = h.amp * 0.47 + 250;
    const sheet: Vec4 = [0, 1, 1, 0];
    if (h.sheet) {
      const [alt, radius, half] = h.sheet;
      sheet[0] = floor + alt * 1000;
      sheet[1] = radius * 1000 * lerp(1.0, 1.22, coalesce);
      sheet[2] = half * 1000;
      sheet[3] = 1;
      bound = Math.max(bound, sheet[1]);
      top = Math.max(top, sheet[0] + sheet[2]);
    }
    // Keep the camera outside the padded bounds, including at full coverage.
    // Shrink horizontal geometry instead of moving close heroes back to the horizon.
    // The extra margin survives Float32 packing of centers and bounds.
    const maxBound = h.dist / 1.251;
    if (bound + push > maxBound) {
      const scale = Math.max(0, (maxBound - push) / bound);
      for (let i = first; i < lobeCount; i++) {
        lobes[i * 4]! *= scale;
        lobes[i * 4 + 2]! *= scale;
        lobes[i * 4 + 3]! *= scale;
      }
      sheet[1] *= scale;
      bound *= scale;
    }
    if (resolvedArch === 'mid_sky_towers') {
      // Detached clouds retain an absolute floor even when the condensation base is low.
      // Measure after coverage gains and wrap clamping, which both change lobe radii.
      let bottom = Infinity;
      for (let i = first; i < lobeCount; i++) {
        bottom = Math.min(bottom, lobes[i * 4 + 1]! - lobes[i * 4 + 3]!);
      }
      const lift = Math.max(0, 2800 - bottom);
      for (let i = first; i < lobeCount; i++) lobes[i * 4 + 1]! += lift;
      floor += lift;
      sheet[0] += lift;
      top += lift;
    }
    const cx = fwd[0] * h.dist, cz = fwd[1] * h.dist;
    heroA.set([cx, cz, top + push, bound + push], heroCount * 4);
    heroB.set([first, h.t.length, h.amp, floor], heroCount * 4);
    heroC.set(sheet, heroCount * 4);
    heroAz.push(Math.atan2(cx, -cz));
    if (h.veil && preset.veil > 0 && veil[3] === 0) {
      veil[0] = cx; veil[1] = cz; veil[2] = bound * 1.9; veil[3] = preset.veil;
      veilY = top + 900;
    }
    heroCount++;
  }
  return { heroA, heroB, heroC, lobes, heroAz, heroCount, veil, veilY };
}
