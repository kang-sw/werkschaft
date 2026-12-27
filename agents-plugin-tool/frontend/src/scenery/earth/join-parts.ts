import { limits } from './check.ts';
import type { Path, Point } from './place.ts';
import type { Fragments, MapTile } from './tiles.ts';

// Metres east and north of the eye, rounded to centimetres. Equal places in
// different tiles therefore get equal numbers and can be compared directly.
export type Box = { west: number; south: number; east: number; north: number };

/** A square whose content comes from one tile. unit is 1/4096 of that tile, the usual step of its points. */
export type Piece = Box & { unit: number };
export type Part = { shapes: Fragments; pieces: Piece[]; project: (path: Path, box: Box) => Path };

const equator = 40_075_017;
const mostTiles = 1024;
const mostWork = 400_000_000;

export const round = (metres: number): number => Math.round(metres * 100) / 100 + 0; // + 0 turns -0 into 0

/** Counts what a join keeps and tries, and stops it before it grows too large. */
export class Budget {
  shapes = 0;
  ordinates = 0;
  steps = 0;

  keep(shapes: number, ordinates: number): void {
    this.shapes += shapes;
    this.ordinates += ordinates;
    if (this.shapes > limits.shapes) throw new Error(`map join: more than ${limits.shapes} shapes`);
    if (this.ordinates > limits.ordinates) throw new Error(`map join: more than ${limits.ordinates} ordinates`);
  }

  work(steps: number): void {
    this.steps += steps;
    if (this.steps > mostWork) throw new Error('map join: shapes are too complex');
  }
}

/**
 * Gives every spot to one tile: near before far, fine before coarse, first
 * before later. What is left of a covered tile is cut into the fewest squares.
 */
export function layOut(near: readonly MapTile[], far: readonly MapTile[], eye: Point): Part[] {
  if (near.length + far.length > mostTiles) throw new Error(`map join: more than ${mostTiles} tiles`);
  const tiles = [...near].sort((a, b) => b.z - a.z).concat([...far].sort((a, b) => b.z - a.z));
  const top = tiles.reduce((z, tile) => Math.max(z, tile.z), 0), turn = 2 ** top;
  const eyeX = (eye.lon + 180) / 360 * turn, latitude = eye.lat * Math.PI / 180;
  const eyeY = (1 - Math.asinh(Math.tan(latitude)) / Math.PI) / 2 * turn, size = equator * Math.cos(latitude) / turn;
  // x + fraction has no rounding error at any zoom, so neighbours agree exactly.
  const east = (x: number, z: number) => round((x * 2 ** (top - z) - eyeX) * size);
  const north = (y: number, z: number) => round((eyeY - y * 2 ** (top - z)) * size);
  const whole = new Set<string>(), split = new Set<string>();
  const name = (z: number, x: number, y: number) => `${z}/${x}/${y}`;
  return tiles.map(({ z, x, y, shapes }) => {
    const pieces: Piece[] = [], unit = size * 2 ** (top - z) / 4096, scale = 2 ** (top - z);
    const cut = (z: number, x: number, y: number): void => {
      if (whole.has(name(z, x, y))) return;
      if (!split.has(name(z, x, y))) pieces.push({ west: east(x, z), south: north(y + 1, z), east: east(x + 1, z), north: north(y, z), unit });
      else for (let i = 0; i < 4; i++) cut(z + 1, x * 2 + i % 2, y * 2 + (i >> 1));
    };
    let covered = false;
    for (let up = z, a = x, b = y; up >= 0; up--, a = Math.floor(a / 2), b = Math.floor(b / 2)) covered ||= whole.has(name(up, a, b));
    if (!covered) {
      cut(z, x, y);
      whole.add(name(z, x, y));
      for (let up = z - 1, a = Math.floor(x / 2), b = Math.floor(y / 2); up >= 0; up--, a = Math.floor(a / 2), b = Math.floor(b / 2)) split.add(name(up, a, b));
    }
    const project = (path: Path, box: Box): Path => {
      const out: Path = [];
      let west = Infinity, south = Infinity, right = -Infinity, up = -Infinity, lastEast = NaN, lastNorth = NaN;
      for (let i = 0; i < path.length; i += 2) {
        const e = round(((x + path[i]!) * scale - eyeX) * size), n = round((eyeY - (y + path[i + 1]!) * scale) * size);
        if (e === lastEast && n === lastNorth) continue;
        out.push(lastEast = e, lastNorth = n);
        if (e < west) west = e;
        if (e > right) right = e;
        if (n < south) south = n;
        if (n > up) up = n;
      }
      box.west = west;
      box.south = south;
      box.east = right;
      box.north = up;
      return out;
    };
    return { shapes, pieces, project };
  });
}

export const newBox = (): Box => ({ west: 0, south: 0, east: 0, north: 0 });
export const within = (a: Box, b: Box): boolean => a.west > b.west && a.east < b.east && a.south > b.south && a.north < b.north;
export const apart = (a: Box, b: Box): boolean => a.west > b.east || a.east < b.west || a.south > b.north || a.north < b.south;
