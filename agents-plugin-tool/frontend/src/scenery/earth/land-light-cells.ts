import { centre, heightCode } from './land-light-heights.ts';
import type { LandLightHeights } from './land-light-heights.ts';
import type { PreparedLandLight } from './land-light-prepare.ts';
import type { Levels } from './land-light-types.ts';

// The light cells of each level with what has to be worked out for them, and
// the reading of heights that sun and gather share. Rounds to float32 where the
// reference does. A division by a constant is a product with its float64
// inverse: once rounded to float32 both are the same number, because a quotient
// of two float32 values is never within 2^-49 of the middle between two others.
const f = Math.fround;

/** Bits of a light cell: its own sun is needed, and its own sky and bounce. */
export const needsSun = 1, needsGather = 2;

/** Light cells of one level, each over 2 by 2 heights. */
export type LightCells = {
  readonly nx: number;
  readonly ny: number;
  readonly dx: number; // Twice the spacing of the heights.
  readonly u0: number; // The outer corner is that of the heights.
  readonly v0: number;
  readonly perMetre: number; // 1 / dx in float64.
  readonly todo: Uint8Array; // Two bits per cell, four cells to a byte. Read with todoOf().
};

/**
 * Heights of one level, read from packed codes or, without them, from the grid
 * of the caller. A packed 0 can mean a missing sample. Then `valid` decides, or
 * the grid of the caller if there is none, so packed levels need no bits here.
 */
export type HeightView = {
  readonly heights: LandLightHeights;
  readonly codes: Uint16Array | null;
  readonly valid: Uint32Array | null;
  readonly gaps: boolean;
  readonly nx: number;
  readonly ny: number;
  readonly dx: number;
  readonly u0: number;
  readonly v0: number;
  readonly base: number;
  readonly perMetre: number; // 1 / dx in float64.
  readonly perSlope: number; // Metres per code over the 6 spacings of a slope, in float64.
  readonly left: number; // Points strictly between these four may use the level.
  readonly right: number;
  readonly back: number;
  readonly front: number;
  readonly lastX: number;
  readonly lastY: number;
};

/** A reader of heights that a helper without the grid of the caller can use too, if it has codes and valid. */
export function viewHeights(heights: LandLightHeights, codes: Uint16Array | null = null, valid: Uint32Array | null = null): HeightView {
  const { nx, ny, dx, u0, v0, base } = heights;
  return {
    heights, codes, valid, gaps: heights.missing > 0, nx, ny, dx, u0, v0, base, perMetre: 1 / dx, perSlope: 0.125 / f(6 * dx),
    left: f(u0 + dx), right: f(u0 + f(f(nx - 1) * dx)), back: f(v0 + dx), front: f(v0 + f(f(ny - 1) * dx)),
    lastX: f(nx - f(1.001)), lastY: f(ny - f(1.001)),
  };
}

export const isInside = (view: HeightView, u: number, v: number): boolean => u > view.left && v > view.back && u < view.right && v < view.front;

/** Index of the cell that holds a point inside the grid, for heights and light cells alike. */
export const cellAt = (grid: { nx: number; u0: number; v0: number; perMetre: number }, u: number, v: number): number =>
  (f(f(v - grid.v0) * grid.perMetre) | 0) * grid.nx + (f(f(u - grid.u0) * grid.perMetre) | 0);

export const isMissing = (view: HeightView, k: number): boolean =>
  view.gaps && (view.valid ? (view.valid[k >>> 5]! >>> (k & 31) & 1) === 0 : view.heights.samples[k] === view.heights.noData);

/** The code of one height, or -1 if it is missing. */
export function codeAt(view: HeightView, x: number, y: number): number {
  if (view.codes === null) return heightCode(view.heights, x, y);
  const k = y * view.nx + x, code = view.codes[k]!;
  return code === 0 && isMissing(view, k) ? -1 : code;
}

/** Whether the four heights from (x, y) on are all there. */
export function isWhole(view: HeightView, x: number, y: number): boolean {
  if (!view.gaps) return true;
  const k = y * view.nx + x;
  return !(isMissing(view, k) || isMissing(view, k + 1) || isMissing(view, k + view.nx) || isMissing(view, k + view.nx + 1));
}

/** Whether a light cell has ground of its own. Without it the cell gets no light and is no source. */
export const hasGround = (view: HeightView, x: number, y: number): boolean => isWhole(view, 2 * x, 2 * y);

/** Height between the four samples around a point, NaN if one of them is missing. */
export function heightBetween(view: HeightView, u: number, v: number): number {
  const { u0, v0, perMetre, lastX, lastY, base } = view;
  const x = Math.min(Math.max(f(f(f(u - u0) * perMetre) - 0.5), 0), lastX), y = Math.min(Math.max(f(f(f(v - v0) * perMetre) - 0.5), 0), lastY);
  const i = x | 0, j = y | 0, across = x - i, up = y - j, rest = f(1 - across);
  const p = codeAt(view, i, j), q = codeAt(view, i + 1, j), r = codeAt(view, i, j + 1), s = codeAt(view, i + 1, j + 1);
  if (p < 0 || q < 0 || r < 0 || s < 0) return NaN;
  const lower = f(f((p * 0.125 - base) * rest) + f((q * 0.125 - base) * across)), upper = f(f((r * 0.125 - base) * rest) + f((s * 0.125 - base) * across));
  return f(lower + f(f(upper - lower) * up));
}

/**
 * That height on the finest of the levels up to `level` that has all four
 * samples there. NaN if none has: such a point is neither a blocker nor a source.
 */
export function heightBelow(views: readonly HeightView[], level: number, u: number, v: number): number {
  for (let m = level; m >= 0; m--) {
    const view = views[m]!;
    if (!isInside(view, u, v)) continue;
    const height = heightBetween(view, u, v);
    if (height === height) return height;
  }
  return NaN;
}

// A slope takes the difference of whole codes, which is exact. A sample beyond
// the rim or a missing one is replaced by the height of the cell beside it.
const outer = (view: HeightView, x: number, y: number, ownX: number, ownY: number): number => {
  const code = x < 0 || y < 0 || x >= view.nx || y >= view.ny ? -1 : codeAt(view, x, y);
  return code < 0 ? codeAt(view, ownX, ownY) : code;
};
/** Rise per metre along u at a light cell with ground. */
export function slopeAcross(view: HeightView, x: number, y: number): number {
  const i = 2 * x, j = 2 * y;
  return f((outer(view, i + 2, j, i + 1, j) + outer(view, i + 2, j + 1, i + 1, j + 1) - outer(view, i - 1, j, i, j) - outer(view, i - 1, j + 1, i, j + 1)) * view.perSlope);
}
/** Rise per metre along v at a light cell with ground. */
export function slopeAhead(view: HeightView, x: number, y: number): number {
  const i = 2 * x, j = 2 * y;
  return f((outer(view, i, j + 2, i, j + 1) + outer(view, i + 1, j + 2, i + 1, j + 1) - outer(view, i, j - 1, i, j) - outer(view, i + 1, j - 1, i + 1, j)) * view.perSlope);
}

/** The bits of light cell k: 0, needsSun, or needsSun with needsGather. */
export const todoOf = (cells: LightCells, k: number): number => cells.todo[k >>> 2]! >>> 2 * (k & 3) & 3;

const allAround = 900, behindEye = 700, widest = f(1.3963);
const inner = Math.tan(widest - 1e-5), beyond = Math.tan(widest + 1e-5);
const farthest = 18800, overlap = 400;

/**
 * What each light cell needs. Call it before shadeSun(), which writes over the
 * use weights. A cell without ground needs nothing, the last pass gives it the
 * light of the level before. The sources of bounce that thin out the sun are
 * not marked: they follow from an even column and row.
 */
export function makeCells(prepared: PreparedLandLight): Levels<LightCells> {
  const views = prepared.heights.map(heights => viewHeights(heights)), use = [null, null, ...prepared.use];
  const cells = views.map(({ nx, ny, dx, u0, v0 }): LightCells => ({
    nx: nx / 2, ny: ny / 2, dx: f(2 * dx), u0, v0, perMetre: 1 / f(2 * dx), todo: new Uint8Array(Math.ceil(nx * ny / 16)),
  }));
  cells.forEach((own, l) => {
    const finer = l > 0 ? views[l + 1] : undefined, covering = use[l + 1];
    mark(own, views[l]!, use[l] ?? null, l === 0 ? cells[1]! : null, covering ? finer! : null, covering ?? null);
    if (covering && finer!.gaps) uncover(own, finer!);
  });
  return cells as unknown as Levels<LightCells>;
}

function mark(cells: LightCells, view: HeightView, use: Uint8Array | null, next: LightCells | null, finer: HeightView | null, covering: Uint8Array | null): void {
  const { nx, ny, dx, u0, v0, todo } = cells, wide = view.nx, used = new Uint8Array(use ? wide : 0), reach = f(1.5 * dx);
  const right = next ? f(next.u0 + f(next.nx * next.dx)) : 0, front = next ? f(next.v0 + f(next.ny * next.dx)) : 0;
  for (let y = 0, k = 0; y < ny; y++) {
    const v = centre(v0, dx, y), depth = f(v + behindEye);
    // Outside the band between these two the angle is settled without an arc tangent.
    const open = depth > 0 ? depth * inner : -1, shut = depth > 0 ? depth * beyond : 0;
    if (use) {
      const a = Math.max(2 * y - 1, 0) * wide, b = 2 * y * wide, c = b + wide, d = Math.min(2 * y + 2, view.ny - 1) * wide;
      for (let i = 0; i < wide; i++) used[i] = use[a + i]! | use[b + i]! | use[c + i]! | use[d + i]!;
    }
    for (let x = 0; x < nx; x++, k++) {
      const u = centre(u0, dx, x);
      if (use) {
        const i = 2 * x;
        if ((used[i > 0 ? i - 1 : 0]! | used[i]! | used[i + 1]! | used[i + 2 < wide ? i + 2 : i + 1]!) === 0) continue;
      } else {
        const r = f(Math.sqrt(u * u + v * v)), side = Math.abs(u);
        if (!(r < allAround || side <= open || (side < shut && f(Math.atan2(side, depth)) <= widest))) continue;
        // The coarsest level is seen only beyond the next one and along its rim.
        if (next && !(r < farthest && Math.min(f(u - next.u0), f(v - next.v0), f(right - u), f(front - v)) < overlap)) continue;
      }
      if (view.gaps && !hasGround(view, x, y)) continue;
      const hidden = finer && covering && covers(finer, covering, u, v) && covers(finer, covering, f(u + reach), f(v + reach)) && covers(finer, covering, f(u - reach), f(v + reach))
        && covers(finer, covering, f(u + reach), f(v - reach)) && covers(finer, covering, f(u - reach), f(v - reach));
      todo[k >>> 2]! |= (hidden ? needsSun : needsSun | needsGather) << 2 * (k & 3);
    }
  }
}

const covers = (finer: HeightView, use: Uint8Array, u: number, v: number): boolean => isInside(finer, u, v) && use[cellAt(finer, u, v)] === 255;

/**
 * A gap of the finer level between the five points above shows this level, so
 * the cells within their reach need all their light. Only samples at the edge
 * of a gap are looked at: a hidden cell lies on ground, and from there on its
 * square meets the edge first.
 */
function uncover(cells: LightCells, finer: HeightView): void {
  const { nx, ny, todo } = cells, wide = finer.nx, high = finer.ny;
  const first = (at: number, start: number) => Math.max(Math.ceil((at - start) * cells.perMetre - 2), 0);
  const last = (at: number, start: number, n: number) => Math.min(Math.floor((at - start) * cells.perMetre + 1), n - 1);
  for (let j = 0, k = 0; j < high; j++) {
    for (let i = 0; i < wide; i++, k++) {
      if (!isMissing(finer, k)) continue;
      if ((i === 0 || isMissing(finer, k - 1)) && (i === wide - 1 || isMissing(finer, k + 1)) && (j === 0 || isMissing(finer, k - wide)) && (j === high - 1 || isMissing(finer, k + wide))) continue;
      const u = centre(finer.u0, finer.dx, i), v = centre(finer.v0, finer.dx, j), endX = last(u, cells.u0, nx), endY = last(v, cells.v0, ny);
      for (let y = first(v, cells.v0); y <= endY; y++) for (let x = first(u, cells.u0); x <= endX; x++) {
        const at = y * nx + x;
        if (todoOf(cells, at) === needsSun) todo[at >>> 2]! |= needsGather << 2 * (at & 3);
      }
    }
  }
}
