import { levelSources, smooth, sourceAt, sourceCache, sunlitGround } from './land-light-bounce.ts';
import type { SourceCache, SunlitGround } from './land-light-bounce.ts';
import { cellAt, codeAt, heightBetween, isInside, isMissing, needsGather, slopeAcross, slopeAhead, todoOf, viewHeights } from './land-light-cells.ts';
import type { HeightView, LightCells } from './land-light-cells.ts';
import { centre, heightCode } from './land-light-heights.ts';
import { packLevel } from './land-light-prepare.ts';
import type { PreparedLandLight } from './land-light-prepare.ts';
import { checkRows } from './land-light-sun.ts';
import type { ShadedSun } from './land-light-sun.ts';
import type { LandLightInput, Levels } from './land-light-types.ts';

// Open sky and bounce light: from every light cell at even column and row (an
// anchor) a walk in 8 directions finds how far the ground rises and how bright
// it is. The cells between take the anchors around them where the ground fits
// and are walked themselves where it does not. Rounds to float32 at each step
// of the reference.
const f = Math.fround;
const directions = 8, turn = f(2 * Math.PI), quarter = f(Math.PI / 2);
const farthest = 5000, stepGrowth = f(1.33), firstStep = f(0.9), lift = f(0.05);
/** All that a direction can see from its horizon up, but for the part of the slope. */
const openTop = f(f(quarter * 0.5) + f(f(Math.sin(f(2 * quarter))) * 0.25));
/** The sum over the directions as a share of the whole. */
const perDirection = f(f(turn / directions) / f(Math.PI));
const codeStep = 0.125, enough = 0.5;
/** Values of a light cell in the result. Those of the walk come first, the sun is the last. */
export const channels = 5;

/** Height, two slopes, three parts of the normal, then the walked light: red, green, blue, open sky. */
const siteValues = 6, anchorValues = siteValues + 4;
export type AnchorRow = { readonly values: Float32Array; readonly used: Uint8Array };

/** What the walks of one level share. */
export type Walk = {
  readonly level: number;
  readonly views: readonly HeightView[];
  readonly cells: readonly LightCells[];
  readonly top: number;
  readonly fits: FitLimits;
  readonly sources: readonly (Float32Array | null)[] | null; // By level. The cache stands in for a missing one. Null for the sky alone.
  readonly cache: SourceCache | null;
  readonly across: Float32Array; // Directions of the anchors, two sets half a step apart.
  readonly ahead: Float32Array;
  readonly site: Float32Array;
  readonly light: Float32Array;
};
/** What the walks of all levels share. */
export type WalkRoom = {
  readonly top: number;
  readonly ground: SunlitGround;
  readonly views: HeightView[]; // Those of `ground`, so a change shows in both.
  readonly cache: SourceCache;
  readonly rows: readonly [AnchorRow, AnchorRow];
  readonly across: Float32Array;
  readonly ahead: Float32Array;
  readonly site: Float32Array;
  readonly light: Float32Array;
};
/** The room of one worker for all levels: the packed heights and the sources of one level at a time, bare heights and the cache for the others. */
export type Gather = WalkRoom & { readonly prepared: PreparedLandLight; readonly bare: readonly HeightView[] };
/** Light cells by the way they got their light. */
export type GatherCounts = { anchors: number; fitted: number; walked: number };

export function startGather(input: Pick<LandLightInput, 'snowy'>, prepared: PreparedLandLight, cells: Levels<LightCells>, shaded: Pick<ShadedSun, 'sun' | 'direction'>, cacheEntries: number): Gather {
  const bare = prepared.heights.map(heights => viewHeights(heights));
  return { prepared, bare, ...walkRoom(bare.slice(), cells, shaded, prepared.top, input.snowy, cacheEntries) };
}

/** The same without the storage of a preparation, for a helper whose views all have codes. */
export function walkRoom(views: HeightView[], cells: readonly LightCells[], { sun, direction }: Pick<ShadedSun, 'sun' | 'direction'>, top: number, snowy: number, cacheEntries: number): WalkRoom {
  const ground = sunlitGround(views, cells, sun, direction, snowy);
  const across = new Float32Array(2 * directions), ahead = new Float32Array(2 * directions), columns = Math.ceil(Math.max(...cells.map(own => own.nx)) / 2);
  for (let n = 0; n < 2 * directions; n++) {
    const angle = f(f(f(n % directions + (n < directions ? 0.25 : 0.75)) / directions) * turn);
    across[n] = Math.cos(angle);
    ahead[n] = Math.sin(angle);
  }
  const row = (): AnchorRow => ({ values: new Float32Array(anchorValues * columns), used: new Uint8Array(columns) });
  return { top, ground, views, cache: sourceCache(ground, cacheEntries), rows: [row(), row()], across, ahead, site: new Float32Array(siteValues), light: new Float32Array(4) };
}

/** The arrays that walkRoom() makes. */
export const roomArrays = ({ cache, rows, across, ahead, site, light }: WalkRoom): ArrayBufferView[] =>
  [across, ahead, site, light, cache.light, cache.keys, ...rows.flatMap(({ values, used }) => [values, used])];

/** Packs the heights of a level into the storage. The level opened before goes back to its bare heights. */
export function openLevel({ prepared, bare, views }: Gather, l: number): void {
  bare.forEach((view, m) => { views[m] = view; });
  const { codes, valid } = packLevel(prepared, l);
  views[l] = viewHeights(prepared.heights[l]!, codes, valid);
}

/** The walks of the open level. */
export function walkOf(room: WalkRoom, l: number, sources: Walk['sources']): Walk {
  const { top, views, ground, cache, across, ahead, site, light } = room, { cells } = ground;
  return { level: l, views, cells, top, fits: fitLimits(views[l]!, cells[l]!), sources, cache, across, ahead, site, light };
}

export type GatherSample = GatherCounts & {
  readonly level: number;
  readonly packMs: number; // Of the whole level, like sourceMs.
  readonly sourceMs: number;
  readonly anchorMs: number; // Of the sampled rows, with the sources of coarser levels that they hit.
  readonly betweenMs: number;
  readonly rebuilt: number; // Those sources, as far as they were not kept.
  readonly sums: readonly [number, number, number, number]; // Red, green, blue and sky bytes of all sampled cells.
};
/** Of every so many rows the sample has the first two, and the anchors of the third that they need. */
const sampleEvery = 32;

/**
 * Gathers a few rows of every level, to time the walks without working out a
 * whole place. Changes what gathering all would: bounce, codes and valid.
 */
export function sampleGather(input: LandLightInput, prepared: PreparedLandLight, cells: Levels<LightCells>, shaded: ShadedSun, cacheEntries = 32768): GatherSample[] {
  const gather = startGather(input, prepared, cells, shaded, cacheEntries), { cache, ground, rows: [above, below] } = gather, { bounce } = prepared.storage;
  return cells.map(({ nx, ny }, level) => {
    const out = new Uint8Array(channels * nx * ny), counts = { anchors: 0, fitted: 0, walked: 0 }, before = cache.rebuilt;
    let now = performance.now(), anchorMs = 0, betweenMs = 0;
    const lap = () => { const last = now; now = performance.now(); return now - last; };
    openLevel(gather, level);
    const packMs = lap();
    levelSources(ground, level, bounce);
    const sourceMs = lap(), walk = walkOf(gather, level, cells.map((_, m) => m === level ? bounce : null));
    for (let y = 0; y < ny; y += sampleEvery) {
      const more = y + 2 < ny;
      anchorRow(walk, y, above, out, counts);
      if (more) anchorRow(walk, y + 2, below, out, counts);
      anchorMs += lap();
      betweenRow(walk, y, above, null, out, counts);
      if (y + 1 < ny) betweenRow(walk, y + 1, above, more ? below : null, out, counts);
      betweenMs += lap();
    }
    const sums: [number, number, number, number] = [0, 0, 0, 0];
    out.forEach((value, k) => { if (k % channels < 4) sums[k % channels]! += value; });
    return { level, packMs, sourceMs, anchorMs, betweenMs, ...counts, rebuilt: cache.rebuilt - before, sums };
  });
}

/**
 * The four gathered bytes of the rows `from` up to `to` of the level, of every
 * cell that needs them. `out` holds these rows only, so a part of a whole level
 * will do as well. The anchors of the row past them are walked too, but neither
 * written nor counted. `rows` is overwritten.
 */
export function gatherRows(walk: Walk, from: number, to: number, rows: readonly [AnchorRow, AnchorRow], out: Uint8Array, counts: GatherCounts): void {
  const cells = walk.cells[walk.level]!, { nx, ny } = cells, first = from * nx;
  checkRows(cells, from, to);
  if (out.length < channels * (to - from) * nx) throw new RangeError(`land light: level ${walk.level} lacks room for the light of its rows`);
  let [above, below] = rows;
  for (let y = from; y < to; y += 2) {
    [above, below] = [below, above];
    anchorRow(walk, y, below, out, counts, first);
    if (y > from) betweenRow(walk, y - 1, above, below, out, counts, first);
    betweenRow(walk, y, below, null, out, counts, first);
  }
  if ((to & 1) !== 0) return;
  if (to < ny) anchorRow(walk, to, above, null, counts);
  betweenRow(walk, to - 1, below, to < ny ? above : null, out, counts, first);
}

/** Walks the anchors of an even row, into the row and as bytes. `out` begins with light cell `first`. Null for anchors that others only look at. */
export function anchorRow(walk: Walk, y: number, row: AnchorRow, out: Uint8Array | null, counts: GatherCounts, first = 0): void {
  const cells = walk.cells[walk.level]!, { nx } = cells, { values, used } = row;
  for (let x = 0; x < nx; x += 2) {
    const cell = y * nx + x, k = cell - first, own = (todoOf(cells, cell) & needsGather) !== 0, at = anchorValues * (x >> 1);
    used[x >> 1] = own ? 1 : 0;
    if (!own) continue;
    readSite(walk, x, y, values, at);
    trace(walk, x, y, values, at, values, at + siteValues);
    encode(out, channels * k, values[at + 6]!, values[at + 7]!, values[at + 8]!, values[at + 9]!);
    if (out !== null) counts.anchors++;
  }
}

/** The cells of a row that are no anchors. `below` is null in an even row and past the last anchors. `out` begins with light cell `first`. */
export function betweenRow(walk: Walk, y: number, above: AnchorRow, below: AnchorRow | null, out: Uint8Array, counts: GatherCounts, first = 0): void {
  const { site, light, fits } = walk, cells = walk.cells[walk.level]!, { nx, dx } = cells, odd = y & 1, v = centre(cells.v0, dx, y);
  for (let x = 1 - odd; x < nx; x += 2 - odd) {
    const cell = y * nx + x, k = cell - first;
    if ((todoOf(cells, cell) & needsGather) === 0) continue;
    readSite(walk, x, y, site, 0);
    const u = centre(cells.u0, dx, x), side = x & 1;
    let sum = 0, red = 0, green = 0, blue = 0, sky = 0;
    for (let j = -odd; j <= odd; j += 2) {
      const row = j > 0 ? below : above;
      if (row === null) continue;
      for (let i = -side; i <= side; i += 2) {
        const n = x + i >> 1;
        if (x + i >= nx || row.used[n] === 0) continue;
        const { values } = row, at = anchorValues * n, weight = fit(walk, fits, u, v, site, values, at, i * dx, j * dx);
        if (weight === 0) continue;
        sum = f(sum + weight);
        red = f(red + f(weight * values[at + 6]!));
        green = f(green + f(weight * values[at + 7]!));
        blue = f(blue + f(weight * values[at + 8]!));
        sky = f(sky + f(weight * values[at + 9]!));
      }
    }
    // One neighbour close to its limits is not enough.
    if (sum >= enough) {
      encode(out, channels * k, f(red / sum), f(green / sum), f(blue / sum), f(sky / sum));
      counts.fitted++;
    } else {
      trace(walk, x, y, site, 0, light, 0);
      encode(out, channels * k, light[0]!, light[1]!, light[2]!, light[3]!);
      counts.walked++;
    }
  }
}

const byteOf = (value: number): number => f(f(Math.min(Math.max(value, 0), 1) * 255) + 0.5) | 0;
function encode(out: Uint8Array | null, at: number, red: number, green: number, blue: number, sky: number): void {
  if (out === null) return;
  out[at] = byteOf(f(Math.sqrt(red)));
  out[at + 1] = byteOf(f(Math.sqrt(green)));
  out[at + 2] = byteOf(f(Math.sqrt(blue)));
  out[at + 3] = byteOf(sky);
}

/** The ground at the centre of a light cell. */
function readSite(walk: Walk, x: number, y: number, out: Float32Array, at: number): void {
  const view = walk.views[walk.level]!, { u0, v0, dx } = walk.cells[walk.level]!, p = slopeAcross(view, x, y), q = slopeAhead(view, x, y);
  const length = f(Math.sqrt(f(f(1 + f(p * p)) + f(q * q))));
  out[at] = heightBetween(view, centre(u0, dx, x), centre(v0, dx, y));
  out[at + 1] = p;
  out[at + 2] = q;
  out[at + 3] = -p / length;
  out[at + 4] = 1 / length;
  out[at + 5] = -q / length;
}

/** How far the ground of an anchor may be off: by the plane and between, straight and across a corner, in metres, and by the normal. */
type FitLimits = { readonly plane: number; readonly bump: number; readonly cornerPlane: number; readonly cornerBump: number; readonly turn: number };
function fitLimits(view: HeightView, { dx }: LightCells): FitLimits {
  const corner = f(Math.sqrt(2 * dx * dx)), limit = (share: number, way: number) => f(2 * codeStep + f(f(share) * way));
  return { plane: limit(0.06, dx), bump: limit(0.03, dx), cornerPlane: limit(0.06, corner), cornerBump: limit(0.03, corner), turn: f(f(0.16) + f(f(2 * codeStep / 3) / view.dx)) };
}

/** 1 up to half of the limit, 0 from the limit on. */
const fade = (miss: number, limit: number): number => { const half = 0.5 * limit; return f(1 - smooth(half, f(limit - half), miss)); };

/** How well the ground of the anchor (du, dv) away fits that of a cell, 0 to 1. */
function fit(walk: Walk, limits: FitLimits, u: number, v: number, site: Float32Array, anchor: Float32Array, at: number, du: number, dv: number): number {
  const height = site[0]!, rise = f(anchor[at]! - height), corner = du !== 0 && dv !== 0;
  // Each plane has to meet the other centre.
  const own = Math.abs(f(f(rise - f(site[1]! * du)) - f(site[2]! * dv))), other = Math.abs(f(f(rise - f(anchor[at + 1]! * du)) - f(anchor[at + 2]! * dv)));
  let weight = fade(Math.max(own, other), corner ? limits.cornerPlane : limits.plane);
  if (weight <= 0) return 0;
  const a = f(site[3]! - anchor[at + 3]!), b = f(site[4]! - anchor[at + 4]!), c = f(site[5]! - anchor[at + 5]!);
  weight = f(weight * fade(f(Math.sqrt(f(f(f(a * a) + f(b * b)) + f(c * c)))), limits.turn));
  if (weight <= 0) return 0;
  // No crest or gully between them. The quarters are samples of the grid, and straight on their mean is the middle.
  let bump = Math.max(bumpAt(walk, u, v, du, dv, 0.25, height, rise), bumpAt(walk, u, v, du, dv, 0.75, height, rise));
  if (corner) bump = Math.max(bump, bumpAt(walk, u, v, du, dv, 0.5, height, rise));
  // Past a corner a sample can be missing. What is not known does not fit.
  return Number.isNaN(bump) ? 0 : f(weight * fade(bump, corner ? limits.cornerBump : limits.bump));
}
const bumpAt = (walk: Walk, u: number, v: number, du: number, dv: number, part: number, height: number, rise: number): number =>
  Math.abs(f(f(heightBetween(walk.views[walk.level]!, f(u + f(du * part)), f(v + f(dv * part))) - height) - f(rise * part)));

/** The hash of the reference for a cell, 0 to 1. */
function hashOf(x: number, y: number): number {
  let h = Math.imul(x, 0x27d4eb2d) ^ Math.imul(y, 0x165667b1) ^ Math.imul(9, 0x9e3779b9);
  h = Math.imul(h ^ h >>> 16, 0x85ebca6b);
  h = Math.imul(h ^ h >>> 13, 0xc2b2ae35);
  return f((h ^ h >>> 16) >>> 0) / 4294967296;
}

/** The light a direction gets from below the angle: `lean` = part of the normal along it, `up` = part that points up. */
function lightBelow(lean: number, up: number, angle: number): number {
  const s = f(Math.sin(angle));
  return f(f(lean * f(f(angle * 0.5) + f(f(Math.sin(f(2 * angle))) * 0.25))) + f(f(f(up * s) * s) * 0.5));
}

/**
 * Up to here a height can still rise above the horizon. From `near` on the walk
 * reads single samples, and none is higher than `room` above the start, so
 * beyond room / tangent none is steeper. Rounding keeps that order.
 */
const lastReach = (room: number, tangent: number, near: number): number => tangent > 0 ? Math.min(farthest, Math.max(near, room / tangent)) : farthest;

/** Height at a point inside the level: between four samples or that of the nearest. NaN if it is missing. */
function groundAt(view: HeightView, u: number, v: number, between: boolean): number {
  if (between) return heightBetween(view, u, v);
  const code = codeAt(view, f(f(u - view.u0) * view.perMetre) | 0, f(f(v - view.v0) * view.perMetre) | 0);
  return code < 0 ? NaN : code * 0.125 - view.base;
}
/** The finest level up to `level` that has the height at a point, -1 if none has. */
function levelWith(views: readonly HeightView[], level: number, u: number, v: number, between: boolean): number {
  for (let m = level; m >= 0; m--) if (isInside(views[m]!, u, v) && !Number.isNaN(groundAt(views[m]!, u, v, between))) return m;
  return -1;
}

/**
 * The walk from one cell: four times the bounce light and the open sky into
 * `out`. The start of each direction and the first step come from the cell, so
 * that neighbours do not look at the same ground. Along a direction a level that
 * was left is never entered again, as in the walk to the sun.
 */
function trace(walk: Walk, x: number, y: number, site: Float32Array, from: number, out: Float32Array, at: number): void {
  const { level, views, cells, sources, cache, across, ahead } = walk, own = views[level]!, grid = cells[level]!, hash = hashOf(x, y);
  const u = centre(grid.u0, grid.dx, x), v = centre(grid.v0, grid.dx, y), nu = site[from + 3]!, up = site[from + 4]!, nv = site[from + 5]!;
  const start = f(site[from]! + f(lift * own.dx)), first = f(own.dx * f(firstStep + f(0.5 * hash))), near = f(6 * own.dx), room = f(walk.top - start);
  const anchor = ((x | y) & 1) === 0, set = ((x >> 1) + (y >> 1) & 1) * directions;
  let sky = 0, red = 0, green = 0, blue = 0;
  for (let n = 0; n < directions; n++) {
    let du: number, dv: number;
    if (anchor) { du = across[set + n]!; dv = ahead[set + n]!; }
    else { const angle = f(f(f(n + hash) / directions) * turn); du = f(Math.cos(angle)); dv = f(Math.sin(angle)); }
    // The horizon begins at the plane of the cell itself.
    const lean = f(f(nu * du) + f(nv * dv)), slope = f(Math.atan2(-lean, up));
    let tangent = f(Math.tan(slope)), hidden = lightBelow(lean, up, slope), reach = lastReach(room, tangent, near);
    let finest = level, m = level, view = own;
    let { codes, gaps, nx, u0, v0, base, perMetre, left, right, back, front } = view;
    for (let d = first; d < reach; d = f(d * stepGrowth)) {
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
      let ground: number, hit = m;
      if (d >= near) {
        const i = f(f(a - u0) * perMetre) | 0, j = f(f(b - v0) * perMetre) | 0;
        let code: number;
        if (codes !== null) {
          const k = j * nx + i;
          code = codes[k]!;
          if (code === 0 && gaps && isMissing(view, k)) code = -1;
        } else code = heightCode(view.heights, i, j);
        ground = code < 0 ? NaN : code * 0.125 - base;
      } else if (codes !== null && !gaps) {
        // Inside the level the point is more than half a spacing off the rim, so nothing is clamped.
        const s = f(f(f(a - u0) * perMetre) - 0.5), t = f(f(f(b - v0) * perMetre) - 0.5), i = s | 0, j = t | 0, k = j * nx + i, part = s - i, rest = f(1 - part);
        const lower = f(f((codes[k]! * 0.125 - base) * rest) + f((codes[k + 1]! * 0.125 - base) * part));
        const upper = f(f((codes[k + nx]! * 0.125 - base) * rest) + f((codes[k + nx + 1]! * 0.125 - base) * part));
        ground = f(lower + f(f(upper - lower) * (t - j)));
      } else ground = heightBetween(view, a, b);
      if (ground !== ground) {
        // A coarser level may know the height. If none does, nothing is there.
        hit = levelWith(views, m - 1, a, b, d < near);
        if (hit < 0) continue;
        ground = groundAt(views[hit]!, a, b, d < near);
      }
      const steepness = f(f(ground - start) / d);
      if (!(steepness > tangent)) continue;
      const covered = lightBelow(lean, up, f(Math.atan(steepness)));
      if (sources !== null) {
        const share = f(covered - hidden), k = cellAt(cells[hit]!, a, b);
        let light = sources[hit]!, p = 3 * k;
        if (light === null) { p = sourceAt(cache!, hit, k); light = cache!.light; }
        red = f(red + f(share * light[p]!));
        green = f(green + f(share * light[p + 1]!));
        blue = f(blue + f(share * light[p + 2]!));
      }
      tangent = steepness;
      hidden = covered;
      reach = lastReach(room, tangent, near);
    }
    sky = f(sky + f(f(f(lean * openTop) + f(up * 0.5)) - hidden));
  }
  out[at] = f(red * perDirection) * 4;
  out[at + 1] = f(green * perDirection) * 4;
  out[at + 2] = f(blue * perDirection) * 4;
  out[at + 3] = sky * perDirection;
}
