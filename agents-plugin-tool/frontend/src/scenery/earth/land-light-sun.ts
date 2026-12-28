import { centre, packHeights } from './land-light-heights.ts';
import { codeAt, hasGround, heightBelow, heightBetween, isInside, isWhole, needsSun, slopeAcross, slopeAhead, todoOf, viewHeights } from './land-light-cells.ts';
import type { HeightView, LightCells } from './land-light-cells.ts';
import type { PreparedLandLight } from './land-light-prepare.ts';
import type { LandLightInput, Levels } from './land-light-types.ts';

// How much of the sun each light cell sees: a walk over the ground towards the
// sun, across coarser levels, with a soft edge. Rounds to float32 at each step
// of the reference, so the steps fall on the same points.
const f = Math.fround;
const lift = f(0.35), firstStep = f(1.2), leastStep = f(0.8), stepGrowth = f(0.012), softGrowth = f(0.03), softStart = f(0.6);

/** Direction to the sun in the view plane (su right, sv ahead) and up, of length 1. */
export type LocalSun = { readonly su: number; readonly sv: number; readonly sy: number };
export type SunStats = {
  readonly packMs: number;
  readonly shadeMs: number;
  readonly walked: number; // Light cells with a walk of their own. The others took a mean or have no ground.
};
export type ShadedSun = {
  /** 0 to 1 per light cell, NaN where a cell has no ground. In the arena level 3 comes first, unlike in storage.sun. */
  readonly sun: Levels<Float32Array>;
  readonly direction: LocalSun;
  readonly stats: SunStats;
};

export function localSun({ sun, yaw, snowy }: Pick<LandLightInput, 'sun' | 'yaw' | 'snowy'>): LocalSun {
  const fail = (why: string): never => { throw new RangeError(`land light: ${why}`); };
  if (!Number.isFinite(yaw)) fail('the yaw is not finite');
  if (!Number.isFinite(f(snowy))) fail('the snow line is not finite');
  const x = f(sun[0]), y = f(sun[1]), z = f(sun[2]), length = f(Math.sqrt(f(f(f(x * x) + f(y * y)) + f(z * z))));
  if (!(length > 0 && length < Infinity)) fail('the direction to the sun has no usable length');
  // Rounding can take the ratio just past 1.
  const height = f(Math.asin(Math.min(Math.max(f(y / length), -1), 1))), azimuth = f(Math.atan2(x, -z)), level = f(Math.cos(height));
  const sx = f(level * f(Math.sin(azimuth))), sz = f(-level * f(Math.cos(azimuth))), c = f(Math.cos(yaw)), s = f(Math.sin(yaw));
  return { su: f(f(sx * c) + f(sz * s)), sv: f(f(sx * s) - f(sz * c)), sy: f(Math.sin(height)) };
}

/**
 * The sun on all levels. Needs the cells of makeCells() and destroys the use
 * weights. No memory beyond the arena: the codes of all levels fill its end,
 * the coarsest last, and the sun grows from its start, the finest level first.
 * Each level is done with its codes before the sun of the next one reaches them.
 * Afterwards packLevel() may write its codes as usual.
 */
export function shadeSun(input: LandLightInput, prepared: PreparedLandLight, cells: Levels<LightCells>): ShadedSun {
  const direction = localSun(input), start = performance.now(), { views, sun } = packForSun(prepared, cells);
  const packed = performance.now(), walked = shadeSunLevels(views, cells, direction, prepared.top, sun, 0, 3);
  return { sun, direction, stats: { packMs: packed - start, shadeMs: performance.now() - packed, walked } };
}

/**
 * Packs all levels into the arena and lays out the room for the sun, both as
 * shadeSun() needs them. `onPacked` gets the codes and bits of each level when
 * they are there, because the next level writes over the bits.
 */
export function packForSun(prepared: PreparedLandLight, cells: Levels<LightCells>, onPacked?: (level: number, codes: Uint16Array, valid: Uint32Array) => void): { views: HeightView[]; sun: Levels<Float32Array> } {
  const { arena, valid } = prepared.storage;
  let end = arena.byteLength, at = 0;
  const views = prepared.heights.map((heights, l) => {
    const count = heights.nx * heights.ny;
    end -= 2 * count;
    const codes = new Uint16Array(arena, end, count);
    packHeights(heights, codes, valid);
    onPacked?.(l, codes, valid.subarray(0, Math.ceil(count / 32)));
    // The bits hold one level only. The grid of the caller tells what is missing.
    return viewHeights(heights, codes);
  });
  const sun = views.map(() => new Float32Array(0));
  for (let l = 3; l >= 0; l--) {
    const { nx, ny } = cells[l]!;
    sun[l] = new Float32Array(arena, at, nx * ny);
    at += 4 * nx * ny;
  }
  return { views, sun: sun as unknown as Levels<Float32Array> };
}

/**
 * The sun on the levels from `first` to `last`, the finest first, into `out`.
 * All lists are indexed by level. `views` must hold every level from 0 to
 * `last`, because a walk goes on over coarser ones, `cells` and `out` only the
 * levels asked for. A view may have no codes and `out` may lie anywhere, so two
 * workers can share the levels. Returns the number of cells with a walk.
 */
export function shadeSunLevels(views: readonly HeightView[], cells: readonly (LightCells | undefined)[], sun: LocalSun, top: number, out: readonly (Float32Array | undefined)[], first: number, last: number): number {
  const ray = rayTo(sun, top);
  let walked = 0;
  for (let l = last; l >= first; l--) {
    const own = cells[l], into = out[l];
    if (!own || !into || !views[l] || into.length < own.nx * own.ny) throw new RangeError(`land light: level ${l} lacks its cells, heights or room for its sun`);
    walked += shadeCells(views, l, own, ray, into) + fillBetween(views, l, own, ray, into);
  }
  return walked;
}

/** Refuses rows that are no band of a level: the first one has to be even, the end even or that of the level. */
export function checkRows({ ny }: LightCells, from: number, to: number): void {
  const isEdge = (y: number) => Number.isInteger(y) && (y % 2 === 0 || y === ny);
  if (!(isEdge(from) && isEdge(to) && from >= 0 && from < to && to <= ny)) throw new RangeError(`land light: ${from} to ${to} are no rows of a level with ${ny}`);
}

/**
 * The sun of the rows `from` up to `to` of one level, as shadeSun() gives it.
 * `out` holds these rows only, so a part of a whole level will do as well. The
 * even cells of the row past them are walked too and put into `next`, which
 * needs room for one row. `views` must hold every level from 0 to `l`. Returns
 * the number of cells of the band with a walk.
 */
export function shadeSunRows(views: readonly HeightView[], l: number, cells: LightCells, sun: LocalSun, top: number, from: number, to: number, out: Float32Array, next: Float32Array): number {
  const { nx, ny } = cells, ray = rayTo(sun, top);
  checkRows(cells, from, to);
  if (!views[l] || out.length < (to - from) * nx || next.length < nx) throw new RangeError(`land light: level ${l} lacks its heights or room for the sun of its rows`);
  let walked = 0;
  for (let y = from, at = 0; y < to; y++) for (let x = 0; x < nx; x++, at++) walked += shadeAt(views, l, cells, x, y, ray, out, at);
  if (to < ny) for (let x = 0; x < nx; x += 2) shadeAt(views, l, cells, x, to, ray, next, x);
  for (let y = from; y < to; y++) walked += fillRow(views, l, cells, y, ray, out, (y - from) * nx, y + 1 === to ? next : null);
  return walked;
}

/** The sun and its direction over the ground. Heights along it rise by sy times the way, divided by the length across. */
type Ray = { readonly sun: LocalSun; readonly du: number; readonly dv: number; readonly perAcross: number; readonly top: number };
function rayTo(sun: LocalSun, top: number): Ray {
  const across = Math.max(f(Math.sqrt(sun.su * sun.su + sun.sv * sun.sv)), f(1e-4));
  return { sun, du: f(sun.su / across), dv: f(sun.sv / across), perAcross: 1 / across, top };
}

/** Every cell that needs its sun and, as sources of bounce, those at even column and row. */
function shadeCells(views: readonly HeightView[], l: number, cells: LightCells, ray: Ray, out: Float32Array): number {
  const { nx, ny } = cells;
  let walked = 0;
  for (let y = 0, k = 0; y < ny; y++) for (let x = 0; x < nx; x++, k++) {
    walked += shadeAt(views, l, cells, x, y, ray, out, k);
  }
  return walked;
}

/** One of those cells, into out[at]. Leaves the others alone. Returns 1 for a walk, else 0. */
function shadeAt(views: readonly HeightView[], l: number, cells: LightCells, x: number, y: number, ray: Ray, out: Float32Array, at: number): number {
  if (((x | y) & 1) !== 0 && (todoOf(cells, y * cells.nx + x) & needsSun) === 0) return 0;
  const view = views[l]!;
  if (view.gaps && !hasGround(view, x, y)) { out[at] = NaN; return 0; }
  out[at] = shadeCell(views, l, cells, x, y, ray);
  return 1;
}

/**
 * The other cells take the mean of the two or four shaded ones around them, past
 * the edge the last even one again. One without ground does not count, and
 * with none left the cell gets its own walk. Returns how many did.
 */
function fillBetween(views: readonly HeightView[], l: number, cells: LightCells, ray: Ray, out: Float32Array): number {
  const { nx, ny } = cells;
  let walked = 0;
  for (let y = 0; y < ny; y++) {
    walked += fillRow(views, l, cells, y, ray, out, y * nx, null);
  }
  return walked;
}

/** One row of them, which starts at out[row]. The row after it follows there too, unless `next` holds that one. */
function fillRow(views: readonly HeightView[], l: number, cells: LightCells, y: number, ray: Ray, out: Float32Array, row: number, next: Float32Array | null): number {
  const { nx, ny } = cells, view = views[l]!, first = y * nx, odd = y & 1, above = row - odd * nx, isBetween = odd !== 0 && y + 1 < ny;
  const after = isBetween && next !== null ? next : out, below = !isBetween ? above : next !== null ? 0 : row + nx;
  let walked = 0;
  for (let x = 1 - odd; x < nx; x += 2 - odd) {
    const k = row + x;
    if ((todoOf(cells, first + x) & needsSun) !== 0) continue;
    if (view.gaps && !hasGround(view, x, y)) { out[k] = NaN; continue; }
    const p = x & ~1, q = x & 1 && x + 1 < nx ? x + 1 : p;
    const a = out[above + p]!, b = out[above + q]!, c = after[below + p]!, d = after[below + q]!;
    const mean = odd ? f(f(f(a + b) + c) + d) * 0.25 : f(a + b) * 0.5;
    if (mean === mean) { out[k] = mean; continue; }
    let sum = 0, known = 0;
    if (a === a) { sum += a; known++; }
    if (b === b) { sum += b; known++; }
    if (c === c) { sum += c; known++; }
    if (d === d) { sum += d; known++; }
    if (known > 0) out[k] = sum / known;
    else { out[k] = shadeCell(views, l, cells, x, y, ray); walked++; }
  }
  return walked;
}

function shadeCell(views: readonly HeightView[], l: number, cells: LightCells, x: number, y: number, ray: Ray): number {
  const view = views[l]!, { su, sv, sy } = ray.sun;
  const u = centre(cells.u0, cells.dx, x), v = centre(cells.v0, cells.dx, y), p = slopeAcross(view, x, y), q = slopeAhead(view, x, y);
  const length = f(Math.sqrt(f(f(1 + f(p * p)) + f(q * q)))), facing = f(f(f(f(-p * su) - f(q * sv)) + sy) / length);
  if (!(facing > -0.5)) return 0;
  const steep = f(Math.sqrt(p * p + q * q));
  return walk(views, l, u, v, f(heightBetween(view, u, v) + f(f(lift * view.dx) * f(1 + f(steep * 0.5)))), ray);
}

/**
 * From a point above the ground towards the sun. Along one direction a level
 * that was left is never entered again, so the search starts at the finest one
 * not left yet, and a walk that stays on it needs four comparisons a step.
 */
function walk(views: readonly HeightView[], l: number, u: number, v: number, start: number, ray: Ray): number {
  const { du, dv, perAcross, top } = ray, sy = ray.sun.sy, own = views[l]!, least = f(leastStep * own.dx), soft = f(softStart * own.dx);
  let finest = l, m = l, view = own;
  let { codes, gaps, nx, u0, v0, base, perMetre, left, right, back, front } = view;
  let d = f(own.dx * firstStep), seen = 1;
  for (;;) {
    const height = f(start + f(f(d * sy) * perAcross));
    if (!(height < top)) break;
    const a = f(u + f(du * d)), b = f(v + f(dv * d));
    if (m !== finest || !(a > left && b > back && a < right && b < front)) {
      for (m = finest; m >= 0; m--) {
        view = views[m]!;
        if (isInside(view, a, b)) break;
        if (m === finest && ((du >= 0 ? a >= view.right : a <= view.left) || (dv >= 0 ? b >= view.front : b <= view.back))) finest--;
      }
      if (m < 0) break;
      ({ codes, gaps, nx, u0, v0, base, perMetre, left, right, back, front } = view);
    }
    // Inside the level the point is more than half a spacing off the rim, so nothing is clamped.
    const x = f(f(f(a - u0) * perMetre) - 0.5), y = f(f(f(b - v0) * perMetre) - 0.5), i = x | 0, j = y | 0;
    let p: number, q: number, r: number, s: number;
    if (codes !== null) {
      const k = j * nx + i;
      p = codes[k]!; q = codes[k + 1]!; r = codes[k + nx]!; s = codes[k + nx + 1]!;
    } else { p = codeAt(view, i, j); q = codeAt(view, i + 1, j); r = codeAt(view, i, j + 1); s = codeAt(view, i + 1, j + 1); }
    let ground: number;
    if (gaps && (p <= 0 || q <= 0 || r <= 0 || s <= 0) && !isWhole(view, i, j)) ground = heightBelow(views, m - 1, a, b);
    else {
      const part = x - i, rest = f(1 - part);
      const lower = f(f((p * 0.125 - base) * rest) + f((q * 0.125 - base) * part)), upper = f(f((r * 0.125 - base) * rest) + f((s * 0.125 - base) * part));
      ground = f(lower + f(f(upper - lower) * (y - j)));
    }
    // With an unknown ground the comparisons below are false: it hides nothing and the step is the least.
    const clear = f(height - ground), share = f(0.5 + f(clear / f(f(d * softGrowth) + soft)));
    if (share < seen) {
      if (share <= 0) return 0;
      seen = share;
    }
    let step = f(d * stepGrowth);
    if (step < least) step = least;
    if (clear * 0.25 > step) step = clear * 0.25;
    d = f(d + step);
  }
  return f(f(seen * seen) * f(3 - 2 * seen));
}
