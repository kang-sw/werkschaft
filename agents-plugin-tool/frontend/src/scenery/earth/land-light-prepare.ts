import { centre, codeOf, heightRange, landLightHeights, metresOf, packHeights, storageOffset } from './land-light-heights.ts';
import type { LandLightHeights, PackedLevel } from './land-light-heights.ts';
import type { LandLightGrid, LandLightInput, Levels } from './land-light-types.ts';

export { heightCode, metresOf } from './land-light-heights.ts';
export type { LandLightHeights, PackedLevel } from './land-light-heights.ts';

// Which cells of the two fine levels the picture uses: a horizon around the eye
// on level 1, the cells above it widened and blurred, then faded by distance
// and angle. Rounds to float32 at each step of the reference.
const f = Math.fround;
const turn = f(2 * Math.PI), directions = 2048;
const horizonReach = 12800, alwaysSeen = 400, nearHorizon = 90;
/** Metres the ground may lie below the line of sight and still count as seen. */
const spare = 45;
const widenBy = 11 * 16, blurBy = 3 * 16;
const fineLevels = [
  { level: 2, reach: 11000, band: 640, angle: f(f(0.84) + f(0.03)), soft: 0.5 },
  { level: 3, reach: 8500, band: 320, angle: f(0.84), soft: 1 },
] as const;
const angleBand = f(0.05), allAround = 900, behindEye = 700;
const maxScratchBytes = 30 * 2 ** 20;

/**
 * One allocation serves all steps, so its parts overlap. `sun` is free once
 * preparation returns. `use` lies in `bounce`: read it before the first write
 * there. `packLevel` writes `codes` and `valid` only.
 */
export type LandLightStorage = {
  readonly arena: ArrayBuffer;
  readonly sun: Levels<Float32Array>; // One value per light cell of each level.
  readonly bounce: Float32Array; // Three values per light cell of the largest level.
  readonly codes: Uint16Array; // One value per height of the largest level.
  readonly valid: Uint32Array; // One bit per height of the largest level.
};
export type PreparedLandLight = {
  readonly heights: Levels<LandLightHeights>;
  readonly use: readonly [Uint8Array, Uint8Array]; // Levels 2 and 3 by height cell: 0 unused, 255 full.
  readonly top: number; // Highest coded height in metres, -Infinity without any.
  readonly offset: number; // Eighths of a metre added to every height before coding.
  readonly storage: LandLightStorage;
  readonly scratchBytes: number; // All that preparation held at its peak.
};

/** Checks the grids, finds the range of the place and works out the use weights. Leaves the input as it is. */
export function prepareLandLight(input: LandLightInput): PreparedLandLight {
  const { grids, curve } = input, eye = f(input.eyeY);
  checkInput(input);
  const plain = eachLevel(l => landLightHeights(grids[l], curve)), ranges = plain.map(heightRange);
  const low = Math.min(...ranges.map(r => r.low)), high = Math.max(...ranges.map(r => r.high));
  const offset = storageOffset(low, high), base = offset / 8;
  const heights = eachLevel(l => ({ ...plain[l], missing: ranges[l]!.missing, base }));

  const near = heights[1], cells = near.nx * near.ny, all = heights.map(h => h.nx * h.ny), largest = Math.max(...all);
  const steps = horizonSteps(near), window = Math.ceil(f(3 / f(near.dx / 16)));
  // Sun of all levels or the seen map, then bounce and codes of one level or the horizon.
  const front = Math.max(all.reduce((a, b) => a + b), 4 * cells);
  const arenaBytes = front + Math.max(5 * largest, 4 * directions * steps);
  const validWords = Math.ceil(largest / 32), tableBytes = heights.reduce((sum, h) => sum + 4 * (h.nx + h.ny), 0);
  // Short lines: distances and drops, limits of the directions, counts and runs by column, columns of the fine levels.
  const lineBytes = Math.max(8 * steps + 8 * (directions + 2), 6 * near.nx + 12 * (2 * window + 2), 12 * Math.max(heights[2].nx, heights[3].nx));
  const scratchBytes = arenaBytes + 4 * validWords + tableBytes + lineBytes;
  if (scratchBytes > maxScratchBytes) throw new RangeError(`land light: these grids need ${scratchBytes} bytes of working memory, more than ${maxScratchBytes}`);

  const arena = new ArrayBuffer(arenaBytes);
  const horizon = new Float32Array(arena, front, directions * steps), counts = new Uint16Array(arena, front, cells);
  const seen = new Uint8Array(arena, 0, cells), wide = new Uint8Array(arena, cells, cells), look = new Float32Array(arena, 0, cells);
  traceHorizon(near, eye, curve, steps, horizon);
  markSeen(near, eye, curve, steps, horizon, seen);
  widen(seen, wide, near.nx, near.ny, Math.round(f(11 / f(near.dx / 16))));
  const full = blur(seen, counts, look, near.nx, near.ny, window);
  const use = [new Uint8Array(arena, front, all[2]), new Uint8Array(arena, front + all[2]!, all[3])] as const;
  for (const [i, fine] of fineLevels.entries()) weigh(heights[fine.level], fine, near, look, full, use[i]!);

  let at = 0;
  const sun = eachLevel(l => { const part = new Float32Array(arena, at, all[l]! / 4); at += all[l]!; return part; });
  const storage = { arena, sun, bounce: new Float32Array(arena, front, 3 * largest / 4), codes: new Uint16Array(arena, front + 3 * largest, largest), valid: new Uint32Array(validWords) };
  return { heights, use, top: high === -Infinity ? high : metresOf(codeOf(high, base), base), offset, storage, scratchBytes };
}

/** Codes one level into the shared storage. The level packed before is gone. */
export function packLevel(prepared: PreparedLandLight, level: number): PackedLevel {
  const heights = prepared.heights[level];
  if (!heights) throw new RangeError(`land light: there is no level ${level}`);
  const cells = heights.nx * heights.ny;
  const codes = prepared.storage.codes.subarray(0, cells), valid = prepared.storage.valid.subarray(0, Math.ceil(cells / 32));
  packHeights(heights, codes, valid);
  return { codes, valid, missing: heights.missing };
}

const eachLevel = <T>(make: (level: 0 | 1 | 2 | 3) => T): Levels<T> => [make(0), make(1), make(2), make(3)];

function checkInput({ grids, eyeY, curve }: LandLightInput): void {
  const fail = (why: string): never => { throw new RangeError(`land light: ${why}`); };
  if (!Number.isFinite(f(eyeY))) fail('the height of the eye is not finite');
  if (!(f(curve) > 0)) fail('the radius of curvature is not positive');
  if (grids.length !== 4) fail('four grids are needed');
  grids.forEach((grid: LandLightGrid, l) => {
    const { width, height, spacing, u0, v0, noData, samples, water } = grid;
    for (const size of [width, height]) if (!Number.isInteger(size) || size < 2 || size % 2) fail(`grid ${l} needs an even number of columns and rows`);
    if (!(spacing >= 0.01 && spacing <= horizonReach)) fail(`the spacing of grid ${l} is not between 0.01 and ${horizonReach} m`);
    if (l > 0 && spacing > grids[l - 1]!.spacing) fail(`grid ${l} is coarser than the one before`);
    if (![u0, v0, noData].every(value => Number.isFinite(f(value)))) fail(`grid ${l} has an origin or noData that is not finite`);
    if (samples.length !== width * height) fail(`grid ${l} has ${samples.length} samples instead of ${width * height}`);
    if (water && water.length !== width * height) fail(`grid ${l} has ${water.length} water bytes instead of ${width * height}`);
  });
}

/** Steps of the horizon any cell can ask for. Beyond the farthest cell no more are needed. */
function horizonSteps(near: LandLightHeights): number {
  const { nx, ny, dx, u0, v0 } = near, last = (start: number, n: number) => Math.max(Math.abs(start), Math.abs(start + n * dx));
  return Math.min(Math.floor(f(horizonReach / dx)), Math.ceil(Math.hypot(last(u0, nx), last(v0, ny)) / dx) + 1);
}

/** For each direction and step, the steepest line of sight to the ground before that step. */
function traceHorizon(near: LandLightHeights, eye: number, curve: number, steps: number, horizon: Float32Array): void {
  const { nx, ny, dx, u0, v0, samples, noData } = near, gaps = near.missing > 0, diameter = f(2 * f(curve));
  const left = f(u0 + dx), back = f(v0 + dx), right = f(u0 + f(f(nx - 1) * dx)), front = f(v0 + f(f(ny - 1) * dx));
  const distances = new Float32Array(steps), drops = new Float32Array(steps);
  for (let q = 0; q < steps; q++) {
    const d = distances[q] = f(f(q + 1) * dx);
    drops[q] = f(f(d * d) / diameter);
  }
  for (let a = 0; a < directions; a++) {
    const angle = f(f(a / directions) * turn), du = f(Math.cos(angle)), dv = f(Math.sin(angle)), row = a * steps;
    let steepest = -9, entered = false;
    for (let q = 0; q < steps; q++) {
      horizon[row + q] = steepest;
      const d = distances[q]!;
      if (d <= nearHorizon) continue;
      const u = f(du * d), v = f(dv * d);
      if (!(u > left && v > back && u < right && v < front)) {
        if (!entered) continue;
        // A line leaves the grid only once.
        horizon.fill(steepest, row + q + 1, row + steps);
        break;
      }
      entered = true;
      const x = f(f(f(u - u0) / dx) - 0.5), y = f(f(f(v - v0) / dx) - 0.5), i = x | 0, j = y | 0, across = x - i, k = j * nx + i;
      const p = samples[k]!, r = samples[k + 1]!, s = samples[k + nx]!, t = samples[k + nx + 1]!;
      // A missing sample hides nothing.
      if (gaps && (p === noData || r === noData || s === noData || t === noData)) continue;
      const lower = f(p + f(f(r - p) * across)), upper = f(s + f(f(t - s) * across)), height = f(lower + f(f(upper - lower) * (y - j)));
      const line = f(f(f(f(height - 0.5 * spare) - drops[q]!) - eye) / d);
      if (line > steepest) steepest = line;
    }
  }
}

/** 1 where the ground reaches the horizon before it, or is near or unknown. */
function markSeen(near: LandLightHeights, eye: number, curve: number, steps: number, horizon: Float32Array, seen: Uint8Array): void {
  const { nx, ny, dx, u0, v0, samples, noData } = near, gaps = near.missing > 0, diameter = f(2 * f(curve));
  const limits = directionLimits(), back = dx > 20 ? 2 : 3;
  for (let j = 0, k = 0; j < ny; j++) {
    const v = centre(v0, dx, j);
    // Along a row the direction only falls ahead of the eye and only rises behind it.
    let a = v < 0 ? behind(Math.atan2(v, centre(u0, dx, 0))) : ahead(Math.atan2(v, centre(u0, dx, 0)));
    for (let i = 0; i < nx; i++, k++) {
      const u = centre(u0, dx, i);
      if (v < 0) while (u >= v * limits[a + 1]!) a++;
      else while (u > v * limits[a]!) a--;
      const d = f(Math.sqrt(u * u + v * v)), sample = samples[k]!;
      // Unknown ground counts as seen: a finer level may know it.
      if (d < alwaysSeen || (gaps && sample === noData)) { seen[k] = 1; continue; }
      const q = Math.min(Math.max((f(d / dx) | 0) - back, 0), steps - 1);
      const line = f(f(f(f(sample + spare) - f(f(d * d) / diameter)) - eye) / d);
      seen[k] = line >= horizon[(a & (directions - 1)) * steps + q]! ? 1 : 0;
    }
  }
}

const ahead = (angle: number): number => f(f(f(angle) / turn) * directions) | 0;
const behind = (angle: number): number => f(f(f(f(angle) + turn) / turn) * directions) | 0;

/**
 * The cotangent at which each direction begins, so that a row of cells needs
 * no arc tangent. The two halves are searched in the rounded formulas above.
 */
function directionLimits(): Float64Array {
  const limits = new Float64Array(directions + 2), half = directions / 2;
  limits[0] = Infinity;
  limits[directions + 1] = -Infinity;
  for (let a = 1; a <= directions; a++) {
    const index = a <= half ? ahead : behind;
    let low = a <= half ? 0 : -Math.PI, high = low + Math.PI;
    if (index(high) < a) { limits[a] = -Infinity; continue; }
    for (let n = 0; n < 52; n++) { const middle = (low + high) / 2; if (index(middle) >= a) high = middle; else low = middle; }
    limits[a] = Math.cos(high) / Math.sin(high);
  }
  return limits;
}

/** Spreads every 1 by n cells along both axes. Each cell is touched a fixed number of times. */
function widen(map: Uint8Array, spare: Uint8Array, nx: number, ny: number, n: number): void {
  spare.fill(0);
  for (let j = 0; j < ny; j++) {
    const row = j * nx;
    for (let i = 0, done = 0; i < nx; i++) {
      if (!map[row + i]) continue;
      const end = Math.min(i + n + 1, nx);
      for (done = Math.max(done, i - n); done < end; done++) spare[row + done] = 1;
    }
  }
  const hits = new Uint16Array(nx), add = (j: number) => { for (let i = 0, k = j * nx; i < nx; i++, k++) hits[i]! += spare[k]!; };
  for (let j = 0; j < Math.min(n, ny); j++) add(j);
  for (let j = 0; j < ny; j++) {
    if (j + n < ny) add(j + n);
    if (j > n) for (let i = 0, k = (j - n - 1) * nx; i < nx; i++, k++) hits[i]! -= spare[k]!;
    for (let i = 0, k = j * nx; i < nx; i++, k++) map[k] = hits[i]! > 0 ? 1 : 0;
  }
}

/**
 * Mean over 2n + 1 cells along both axes, the rim repeated. The reference adds
 * equal shares one after the other, so a count along the row gives its exact
 * sum, and a column of equal counts its exact mean. Returns that of all ones.
 */
function blur(map: Uint8Array, counts: Uint16Array, look: Float32Array, nx: number, ny: number, n: number): number {
  const size = 2 * n + 1, sums = new Float32Array(size + 1), shares = new Float32Array(size + 1), even = new Float32Array(size + 1);
  for (let c = 1; c <= size; c++) sums[c] = f(sums[c - 1]! + f(1 / size));
  for (let c = 0; c <= size; c++) {
    const share = shares[c] = f(sums[c]! / size);
    let mean = 0;
    for (let q = 0; q < size; q++) mean = f(mean + share);
    even[c] = mean;
  }
  for (let j = 0; j < ny; j++) {
    const row = j * nx, end = row + nx - 1;
    let count = (n + 1) * map[row]!;
    for (let q = 1; q <= n; q++) count += map[Math.min(row + q, end)]!;
    for (let k = row; k <= end; k++) {
      counts[k] = count;
      count += map[Math.min(k + n + 1, end)]! - map[Math.max(k - n, row)]!;
    }
  }
  // Rows of equal count that end at row j + n.
  const equal = new Uint32Array(nx).fill(n);
  for (let r = 0; r < ny + n; r++) {
    const row = Math.min(r, ny - 1) * nx, before = r > 0 && r < ny ? row - nx : row, j = r - n;
    for (let i = 0; i < nx; i++) {
      const count = counts[row + i]!, run = equal[i] = count === counts[before + i] ? equal[i]! + 1 : 1;
      if (j < 0) continue;
      if (run >= size) { look[j * nx + i] = even[count]!; continue; }
      let mean = 0;
      for (let q = j - n; q <= r; q++) mean = f(mean + shares[counts[Math.min(Math.max(q, 0), ny - 1) * nx + i]!]!);
      look[j * nx + i] = mean;
    }
  }
  return even[size]!;
}

/** Smooth step from 0 to 1 over 0..band. */
function fade(band: number, x: number): number {
  const t = f(x / band);
  if (t <= 0) return 0;
  return t >= 1 ? 1 : f(f(t * t) * f(3 - f(2 * t)));
}

/** Use of one fine level: near and ahead enough, and seen on level 1. */
function weigh(fine: LandLightHeights, { reach, band, angle, soft }: typeof fineLevels[number], near: LandLightHeights, look: Float32Array, full: number, use: Uint8Array): void {
  const { nx, ny, dx, u0, v0, samples, noData } = fine, gaps = fine.missing > 0, width = near.nx;
  const lastX = f(near.nx - f(1.001)), lastY = f(near.ny - f(1.001)), fullUse = fade(soft, full);
  const inner = Math.tan(angle - angleBand - 1e-5), outer = Math.tan(angle + 1e-5);
  const place = (at: number, start: number, last: number) => Math.min(Math.max(f(f(f(at - start) / near.dx) - 0.5), 0), last);
  const us = new Float32Array(nx), columns = new Uint32Array(nx), parts = new Float32Array(nx);
  for (let i = 0; i < nx; i++) {
    const u = us[i] = centre(u0, dx, i), x = place(u, near.u0, lastX);
    columns[i] = x;
    parts[i] = x - columns[i]!;
  }
  for (let j = 0, k = 0; j < ny; j++) {
    const v = centre(v0, dx, j), y = place(v, near.v0, lastY), row = (y | 0) * width, up = y - (y | 0), depth = f(v + behindEye);
    // Outside the band between these two the angle settles the fade without an arc tangent.
    const open = depth > 0 ? depth * inner : -1, shut = depth > 0 ? depth * outer : 0;
    for (let i = 0; i < nx; i++, k++) {
      use[k] = 0;
      const at = row + columns[i]!, p = look[at]!, q = look[at + 1]!, r = look[at + width]!, s = look[at + width + 1]!;
      if (p === 0 && q === 0 && r === 0 && s === 0) continue;
      // A cell without a height of its own must not hide the coarser ground.
      if (gaps && samples[k] === noData) continue;
      const u = us[i]!, d = f(Math.sqrt(u * u + v * v));
      let weight = fade(band, f(reach - d));
      if (weight === 0) continue;
      if (d > allAround) {
        const side = Math.abs(u);
        if (side >= shut) continue;
        if (side > open) weight = f(weight * fade(angleBand, f(angle - f(Math.atan2(side, depth)))));
      }
      if (p === full && q === full && r === full && s === full) weight = f(weight * fullUse);
      else {
        const lower = f(p + f(f(q - p) * parts[i]!)), upper = f(r + f(f(s - r) * parts[i]!));
        weight = f(weight * fade(soft, f(lower + f(f(upper - lower) * up))));
      }
      // The least use still counts as used.
      if (weight > 0) use[k] = Math.max(f(weight * 255), 1);
    }
  }
}
