import type { HeightGrid } from './place.ts';

// Grids of one spacing form a level on a shared sample lattice. Columns and
// rows are lattice numbers counted from the first grid of the level.
type Tile = { column: number; row: number; endColumn: number; endRow: number; width: number; noData: number; samples: Float32Array };
type Level = {
  west: number; north: number; spacing: number;
  column: number; row: number; endColumn: number; endRow: number;
  tiles: Tile[]; last: Tile;
};

const sameSpacing = 1e-7;
const offLattice = 1e-3;
const snap = 1e-6;

/**
 * Reads heights at metres east and north of the eye: bilinear, across the edges
 * of adjacent grids, at the finest spacing whose samples are all present, or
 * undefined. Expects checked grids. Throws if grids of one spacing overlap or
 * sit off the shared lattice, because their edges could not be joined.
 */
export function heightSampler(grids: readonly HeightGrid[]): (east: number, north: number) => number | undefined {
  const levels: Level[] = [];
  for (const grid of grids) place(levels, grid);
  levels.sort((a, b) => a.spacing - b.spacing);
  return (east, north) => {
    for (let i = 0; i < levels.length; i++) {
      const height = sample(levels[i]!, east, north);
      if (height === height) return height;
    }
    return undefined;
  };
}

function place(levels: Level[], grid: HeightGrid): void {
  const { west, north, spacing, width, height, noData, samples } = grid;
  let level = levels.find(l => Math.abs(l.spacing - spacing) <= sameSpacing * spacing);
  const x = level ? (west - level.west) / level.spacing : 0, y = level ? (level.north - north) / level.spacing : 0;
  const column = Math.round(x), row = Math.round(y);
  if (Math.abs(x - column) > offLattice || Math.abs(y - row) > offLattice) throw new Error('height grids of one spacing do not share a lattice');
  const tile: Tile = { column, row, endColumn: column + width, endRow: row + height, width, noData, samples };
  if (!level) {
    level = { west, north, spacing, column, row, endColumn: tile.endColumn, endRow: tile.endRow, tiles: [], last: tile };
    levels.push(level);
  }
  for (const other of level.tiles) {
    if (column < other.endColumn && other.column < tile.endColumn && row < other.endRow && other.row < tile.endRow) throw new Error('height grids of one spacing overlap');
  }
  level.tiles.push(tile);
  level.column = Math.min(level.column, column);
  level.row = Math.min(level.row, row);
  level.endColumn = Math.max(level.endColumn, tile.endColumn);
  level.endRow = Math.max(level.endRow, tile.endRow);
}

/** Bilinear height in one level, or NaN if a sample that counts is missing. */
function sample(level: Level, east: number, north: number): number {
  const x = (east - level.west) / level.spacing, y = (level.north - north) / level.spacing;
  let column = Math.round(x), row = Math.round(y), right = x - column, down = y - row;
  // A point on a sample line needs no neighbour beyond it, also after rounding.
  if (Math.abs(right) < snap) right = 0; else if (right < 0) { column--; right++; }
  if (Math.abs(down) < snap) down = 0; else if (down < 0) { row--; down++; }
  if (!(column >= level.column && column < level.endColumn && row >= level.row && row < level.endRow)) return NaN;
  const top = across(level, column, row, right);
  return down === 0 ? top : top + (across(level, column, row + 1, right) - top) * down;
}

function across(level: Level, column: number, row: number, right: number): number {
  const left = stored(level, column, row);
  return right === 0 ? left : left + (stored(level, column + 1, row) - left) * right;
}

function stored(level: Level, column: number, row: number): number {
  let tile = level.last;
  if (!holds(tile, column, row)) {
    let i = 0;
    while (i < level.tiles.length && !holds(level.tiles[i]!, column, row)) i++;
    if (i === level.tiles.length) return NaN;
    tile = level.last = level.tiles[i]!;
  }
  const height = tile.samples[(row - tile.row) * tile.width + column - tile.column]!;
  return height === tile.noData ? NaN : height;
}

function holds(tile: Tile, column: number, row: number): boolean {
  return column >= tile.column && column < tile.endColumn && row >= tile.row && row < tile.endRow;
}
