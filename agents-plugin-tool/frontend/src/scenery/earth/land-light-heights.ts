import type { LandLightGrid } from './land-light-types.ts';

// Heights are kept as whole eighths of a metre above one base for the place,
// with the curvature of the Earth taken off dry ground. Every step rounds to
// float32 as the reference does, so its codes come out bit for bit.
const f = Math.fround;
const codesPerMetre = 8, lastCode = 65535;
/** The base of the reference, in eighths. Used whenever the place fits it. */
const usualOffset = 3000 * codesPerMetre;
/** Share of the curvature a cell takes, by its water byte. */
const dryness = Float32Array.from({ length: 256 }, (_, water) => f(1 - f(water / 255)));
const noWater = new Uint8Array(0), noValues = new Float32Array(0);
/** Bytes of the tables that this module keeps. */
export const heightTableBytes = dryness.byteLength;

/** One grid of the caller with what turns its samples into codes. */
export type LandLightHeights = {
  readonly nx: number;
  readonly ny: number;
  readonly dx: number;
  readonly u0: number;
  readonly v0: number;
  readonly samples: Float32Array;
  readonly noData: number;
  readonly water: Uint8Array; // Empty if the grid has none.
  readonly acrossSquared: Float32Array; // u * u by column.
  readonly aheadSquared: Float32Array; // v * v by row.
  readonly diameter: number; // Twice the radius of curvature.
  readonly missing: number; // Samples equal to noData.
  readonly base: number; // Metres added before coding.
};
export type HeightRange = { low: number; high: number; missing: number };
export type PackedLevel = {
  readonly codes: Uint16Array; // 0 where the sample is missing.
  readonly valid: Uint32Array; // Bit k & 31 of word k >>> 5 is set if sample k is present.
  readonly missing: number; // With 0, valid needs no look.
};

/** The grid in float32, before the range of the place is known. */
export function landLightHeights(grid: LandLightGrid, curve: number): LandLightHeights {
  const dx = f(grid.spacing), u0 = f(grid.u0), v0 = f(grid.v0);
  const squares = (length: number, start: number) => Float32Array.from({ length }, (_, i) => { const at = centre(start, dx, i); return f(at * at); });
  return {
    nx: grid.width, ny: grid.height, dx, u0, v0, samples: grid.samples, noData: f(grid.noData), water: grid.water ?? noWater,
    acrossSquared: squares(grid.width, u0), aheadSquared: squares(grid.height, v0), diameter: f(2 * f(curve)), missing: 0, base: 0,
  };
}

/** The same level without the grid of the caller, for a reader that has the codes and, where samples are missing, the bits. */
export const withoutSamples = (heights: LandLightHeights): LandLightHeights => ({ ...heights, samples: noValues, water: noWater, acrossSquared: noValues, aheadSquared: noValues });

/** The middle of a cell on one axis, in metres. */
export const centre = (start: number, dx: number, i: number): number => f(start + f(f(i + 0.5) * dx));

/** Lowest and highest corrected height. Without any valid sample low is Infinity and high -Infinity. */
export function heightRange(heights: LandLightHeights): HeightRange {
  const { nx, ny, samples, noData, water, acrossSquared, aheadSquared, diameter } = heights;
  const wet = water.length > 0, widest = Math.max(acrossSquared[0]!, acrossSquared[nx - 1]!);
  let low = Infinity, high = -Infinity, missing = 0;
  for (let y = 0, k = 0; y < ny; y++) {
    const ahead = aheadSquared[y]!;
    // The correction only lowers, by less than this. It is worked out just where it could move a limit.
    const most = (widest + ahead) / diameter * 1.000001;
    for (let x = 0; x < nx; x++, k++) {
      const sample = samples[k]!;
      if (sample === noData) { missing++; continue; }
      if (sample !== sample) throw new RangeError(`land light: sample ${k} is not a number`);
      if (sample <= high && sample - most >= low) continue;
      const height = f(sample - f(f(dryness[wet ? water[k]! : 0]! * f(acrossSquared[x]! + ahead)) / diameter));
      if (height > high) high = height;
      if (height < low) low = height;
    }
  }
  if (high === Infinity || low === -Infinity) throw new RangeError('land light: a sample is infinite');
  return { low, high, missing };
}

const unrounded = (height: number, base: number): number => f(f(f(height + base) * codesPerMetre) + 0.5);
const fits = (low: number, high: number, base: number): boolean => unrounded(low, base) >= 0 && unrounded(high, base) < lastCode + 1;

/** Eighths of a metre added to every height of the place. Throws if no offset holds them all. */
export function storageOffset(low: number, high: number): number {
  if (low > high || fits(low, high, usualOffset / codesPerMetre)) return usualOffset;
  const first = Math.floor(low * codesPerMetre + 0.5), last = Math.floor(high * codesPerMetre + 0.5);
  const offset = Math.floor((lastCode - first - last) / 2);
  if (last - first > lastCode || !fits(low, high, offset / codesPerMetre)) {
    throw new RangeError(`land light: heights from ${low} to ${high} m do not fit 16 bits in steps of 1/8 m`);
  }
  return offset;
}

/** The height a code stands for, in the metres of the input. */
export const metresOf = (code: number, base: number): number => code / codesPerMetre - base;

/** The code of one corrected height that is known to fit. */
export const codeOf = (height: number, base: number): number => unrounded(height, base) | 0;

/** The code of one sample, read from the caller's grid, or -1 if it is missing. */
export function heightCode(heights: LandLightHeights, x: number, y: number): number {
  const k = y * heights.nx + x, sample = heights.samples[k]!;
  if (sample === heights.noData) return -1;
  const water = heights.water, dry = dryness[water.length > 0 ? water[k]! : 0]!;
  const drop = f(f(dry * f(heights.acrossSquared[x]! + heights.aheadSquared[y]!)) / heights.diameter);
  return f(f(f(f(sample - drop) + heights.base) * codesPerMetre) + 0.5) | 0;
}

/** Codes of a whole grid into the given storage. The range was checked for the place. */
export function packHeights(heights: LandLightHeights, codes: Uint16Array, valid: Uint32Array): void {
  const { nx, ny, samples, noData, water, acrossSquared, aheadSquared, diameter, base, missing } = heights, wet = water.length > 0;
  valid.fill(0xffffffff);
  for (let y = 0, k = 0; y < ny; y++) {
    const ahead = aheadSquared[y]!;
    for (let x = 0; x < nx; x++, k++) {
      const sample = samples[k]!;
      if (missing > 0 && sample === noData) {
        codes[k] = 0;
        valid[k >>> 5]! &= ~(1 << (k & 31));
        continue;
      }
      const drop = f(f(dryness[wet ? water[k]! : 0]! * f(acrossSquared[x]! + ahead)) / diameter);
      codes[k] = f(f(f(f(sample - drop) + base) * codesPerMetre) + 0.5);
    }
  }
}
