import { heightSampler, levelsOf, snap, stored, tileAt } from './heights.ts';
import type { Level, Tile } from './heights.ts';
import type { HeightGrid, View } from './place.ts';
import { farSector, overlaps } from './plan.ts';

/**
 * Throws unless the sampler has a height at every point of the view. Expects
 * checked grids. Heights beyond the view may be missing.
 *
 * Between four neighbouring samples a level has heights everywhere or nowhere.
 * So each level, coarsest first, hands only its gaps inside the view on to the
 * next finer one, one at a time. The gaps do not overlap, so a level looks at
 * each of its cells about once however many gaps there are, and nothing piles up.
 */
export function checkHeights(grids: readonly HeightGrid[], view: View): void {
  const levels = levelsOf(grids), sector = farSector(view), holes = new Map<Tile, Uint8Array>();
  const search = (at: number, west: number, north: number, east: number, south: number): void => {
    if (!(west < east && south < north) || !overlaps(sector, west, -north, east - west, north - south)) return;
    const level = levels[at];
    if (!level) throw new Error(`heights are missing in the view, around ${Math.round((west + east) / 2)} m east and ${Math.round((north + south) / 2)} m north of the eye`);
    const { spacing } = level, first = Math.floor((west - level.west) / spacing), last = Math.ceil((east - level.west) / spacing);
    const end = Math.ceil((level.north - south) / spacing);
    // The gap found last, in cells. It grows while the rows below repeat it.
    let left = 0, right = 0, top = 0, bottom = 0;
    // On the lines around a gap there are heights, so it starts just inside them.
    const pass = () => search(at - 1,
      Math.max(west, level.west + (left + snap) * spacing), Math.min(north, level.north - (top + snap) * spacing),
      Math.min(east, level.west + (right - snap) * spacing), Math.max(south, level.north - (bottom - snap) * spacing));
    for (let row = Math.floor((level.north - north) / spacing); row < end; row++) {
      for (let column = first, start = first, gap = isGap(level, first, row); column < last;) {
        column = Math.min(last, alike(level, column, row, holes));
        const next = column < last && isGap(level, column, row);
        if (next && gap) continue;
        if (gap) {
          if (left !== start || right !== column || bottom !== row) {
            pass();
            left = start;
            right = column;
            top = row;
          }
          bottom = row + 1;
        }
        start = column;
        gap = next;
      }
    }
    pass();
  };
  search(levels.length - 1, -view.far, view.far, view.far, -view.far);
}

// Beside a sample first, then across a corner.
const around = [[1, 0], [-1, 0], [0, 1], [0, -1], [1, 1], [1, -1], [-1, 1], [-1, -1]] as const;

/**
 * Small grids that go on from the outermost samples of `ground`, by one sample
 * and only where the view has no other heights. Each new sample takes the height
 * of its nearest neighbour. Gaps inside a grid stay. Expects checked grids, and
 * all of the ground in one spacing.
 */
export function rimOf(grids: readonly HeightGrid[], ground: readonly HeightGrid[], view: View): HeightGrid[] {
  const level = levelsOf(ground)[0], at = heightSampler(grids), sector = farSector(view), added = new Map<string, { column: number; row: number; height: number }>();
  if (!level) return [];
  const { west, north, spacing } = level, name = (column: number, row: number) => `${column}/${row}`;
  const visit = (column: number, row: number): void => {
    const corners = [[column, row], [column + 1, row], [column, row + 1], [column + 1, row + 1]] as const;
    const lost = corners.filter(([c, r]) => !tileAt(level, c, r));
    if (lost.length === 0 || !overlaps(sector, west + column * spacing, row * spacing - north, spacing, spacing)) return;
    // A cell crosses at most one sample line of a coarser grid each way, so its corners tell for all of it.
    const covered = [1e-3, 1 - 1e-3].every(x => [1e-3, 1 - 1e-3].every(y => at(west + (column + x) * spacing, north - (row + y) * spacing) !== undefined));
    if (covered || corners.some(([c, r]) => tileAt(level, c, r) && Number.isNaN(stored(level, c, r)))) return;
    for (const [c, r] of lost) {
      const height = around.map(([x, y]) => stored(level, c + x, r + y)).find(near => !Number.isNaN(near));
      if (height !== undefined) added.set(name(c, r), { column: c, row: r, height });
    }
  };
  for (const tile of level.tiles) {
    for (let column = tile.column - 1; column < tile.endColumn; column++) for (const row of [tile.row - 1, tile.endRow - 1]) visit(column, row);
    for (let row = tile.row; row < tile.endRow - 1; row++) for (const column of [tile.column - 1, tile.endColumn - 1]) visit(column, row);
  }
  // Straight strips, along a row or else down a column.
  const strips: HeightGrid[] = [];
  for (const { column, row } of [...added.values()].sort((a, b) => a.row - b.row || a.column - b.column)) {
    if (!added.has(name(column, row))) continue;
    const [right, down] = added.has(name(column + 1, row)) ? [1, 0] : [0, 1], heights: number[] = [];
    for (let i = 0; ; i++) {
      const key = name(column + i * right, row + i * down), next = added.get(key);
      if (!next) break;
      heights.push(next.height);
      added.delete(key);
    }
    strips.push({
      west: west + column * spacing, north: north - row * spacing, spacing, width: right ? heights.length : 1, height: right ? 1 : heights.length,
      noData: ground[0]!.noData, samples: Float32Array.from(heights),
    });
  }
  return strips;
}

/** Whether a sample is missing at a corner of the cell south-east of this one. */
function isGap(level: Level, column: number, row: number): boolean {
  const sum = stored(level, column, row) + stored(level, column + 1, row) + stored(level, column, row + 1) + stored(level, column + 1, row + 1);
  return sum !== sum;
}

/** Column up to which the cells of a row are surely like this one, so that whole grids are crossed in one step. */
function alike(level: Level, column: number, row: number, holes: Map<Tile, Uint8Array>): number {
  const tile = tileAt(level, column, row), below = tileAt(level, column, row + 1);
  if (tile && below) {
    const end = Math.min(tile.endColumn, below.endColumn) - 1;
    return column < end && isWhole(tile, row, holes) && isWhole(below, row + 1, holes) ? end : column + 1;
  }
  const bare = tile ? row + 1 : row;
  let end = Infinity;
  for (const other of level.tiles) if (other.column > column && bare >= other.row && bare < other.endRow) end = Math.min(end, other.column);
  return end;
}

/** Whether a grid has all samples of a row. Its rows are searched together on first use. */
function isWhole(tile: Tile, row: number, holes: Map<Tile, Uint8Array>): boolean {
  let rows = holes.get(tile);
  if (!rows) {
    const { samples, noData, width } = tile;
    holes.set(tile, rows = new Uint8Array(tile.endRow - tile.row));
    for (let at = samples.indexOf(noData); at !== -1;) {
      const hole = Math.floor(at / width);
      rows[hole] = 1;
      at = samples.indexOf(noData, (hole + 1) * width);
    }
  }
  return rows[row - tile.row] === 0;
}
