import { checkLook } from './check.ts';
import type { Look, Point, View } from './place.ts';
import { services } from './tiles.ts';
import type { Tile } from './tiles.ts';

// Decides which tiles a look needs before anything is asked for. Distances are
// metres on the plane of a place file. x stays continuous over the date line.

/** Reach of a new pick. The heading comes from the heights around it. */
export const trialReach = { halfAngle: 44, near: 4000, far: 30_000, nearRound: 1300, farRound: 6000 } as const;
/** The sketch reaches this far all round, whatever the view, so a turn can reuse it. */
export const sketchRadius = 6000;

// Coarse heights all round, for hills and shadows outside the view.
const apronRadius = 45_000;
const apronStep = 3;
const farWidth = 9000;
// The map has no buildings below this zoom.
const nearFloor = 13;
// Far tiles get at most this many zooms coarser than usual while near ones can
// still give way. Close to the poles a new pick loses near metres in these steps.
const farSteps = 3;
const nearStep = 100;
const equator = 40_075_017;
const degree = Math.PI / 180;
const { lookRequests, sketchRequests } = services.limits;

/** Sector of a view: all round to one distance, ahead within the half angle to another. */
export type Sector = { round: number; ahead: number; bearing: number; halfAngle: number };
export type SketchPlan = { map: Tile[]; heights: Tile[] };
/**
 * The view is the one asked for, unless its near sector had to shrink. Near tiles
 * can overlap coarser near ones. The apron is the part of the heights that the
 * view itself can do without.
 */
export type PlacePlan = { view: View; near: Tile[]; far: Tile[]; heights: Tile[]; apron: Tile[] };

/** Eye in tiles from the north-west corner of a zoom, and metres per tile there. */
export function locate({ lat, lon }: Point, z: number): { x: number; y: number; width: number } {
  const turn = 2 ** z, latitude = lat * degree;
  return { x: (lon + 180) / 360 * turn, y: (1 - Math.asinh(Math.tan(latitude)) / Math.PI) / 2 * turn, width: equator * Math.cos(latitude) / turn };
}

/** The tile as a service numbers it. Two continuous tiles can share one at the lowest zooms. */
export function canonical({ service, z, x, y }: Tile): Tile {
  const turn = 2 ** z;
  return { service, z, x: (x % turn + turn) % turn, y };
}

export const keyOf = ({ service, z, x, y }: Tile): string => `${service}/${z}/${x}/${y}`;

/** Tiles of the sketch as requests, the same for every heading at one eye. Throws if the look cannot be read. */
export function sketchTiles(look: Look): Tile[] {
  const { map, heights } = planSketch(look);
  return unique([...map, ...heights].map(canonical));
}

/** Throws before any request if the sketch or the place behind it cannot be covered. */
export function planSketch(look: Look): SketchPlan {
  const { point, view } = checkLook(look), eye = view?.eye ?? point;
  if (view?.near === 0) throw new Error('view: near is 0, which only a sketch can have');
  // The apron reaches further than a new pick does at any heading.
  checkCovered(eye, disc(Math.max(apronRadius, sketchRadius, view?.farRound ?? 0)));
  if (view) checkCovered(eye, farSector(view));
  const plan = fitSketch(eye);
  if (view) planPlace(view, new Set([...plan.map, ...plan.heights].map(tile => keyOf(canonical(tile)))), lookRequests - 1 - plan.map.length - plan.heights.length);
  return plan;
}

function fitSketch(eye: Point): SketchPlan {
  // One request finds the current map data, one stays free for a missing height.
  const area = disc(sketchRadius), most = sketchRequests - 2;
  for (let z = farZoom(eye.lat); z >= 0; z--) {
    const map = tilesIn('map', eye, z, area);
    // Coarser heights cost the sketch less than coarser roads.
    for (let step = 0; step < 2 && step <= z; step++) {
      const heights = tilesIn('height', eye, z - step, area);
      if (map && heights && map.length + heights.length <= most) return { map, heights };
    }
  }
  return fail(`the sketch needs more than ${sketchRequests} requests`);
}

/**
 * Finest plan of a whole place that asks for at most `left` tiles besides the
 * known ones. If they are too many, near tiles beyond the inner circle get
 * coarser first, then the far ones, then the inner circle. Near tiles stay finer
 * than any sketch tile, so no tile is needed both with and without its details.
 * Only a view that nobody chose may shrink, and only its near sector. Very
 * coarse far tiles are the last resort.
 */
export function planPlace(view: View, known: ReadonlySet<string>, left: number, shrink = false): PlacePlan {
  const { eye } = view, top = farZoom(eye.lat), finest = zoomFor(eye.lat, services.map.maxZoom, services.map.nearTileMetres, nearFloor);
  const grounds: { z: number; far: Tile[]; heights: Tile[]; apron: Tile[]; free: number; spare: number }[] = [];
  for (let z = top; z >= 0; z--) {
    const far = tilesIn('map', eye, z, farSector(view)), ground = tilesIn('height', eye, z, farSector(view));
    const around = tilesIn('height', eye, Math.max(0, z - apronStep), disc(Math.max(apronRadius, view.farRound)));
    if (!far || !ground || !around) continue;
    const heights = unique([...ground, ...around]), above = around.filter(tile => tile.z > 0).map(upper);
    // Close to zoom 0 both can be of one zoom. What the view needs is no apron then.
    const inView = new Set(ground.map(keyOf)), apron = around.filter(tile => !inView.has(keyOf(tile)));
    // Over open sea the apron can be missing. Each tile above it then costs a request.
    grounds.push({ z, far, heights, apron, free: left - unasked([...far, ...heights], known).length, spare: Math.max(1, unasked(above, known).length) });
  }
  for (let ahead = view.near; ; ahead = Math.max(view.nearRound, ahead - nearStep)) {
    const actual = { ...view, near: ahead }, last = !shrink || ahead <= view.nearRound;
    for (let fine = finest; fine >= nearFloor; fine--) {
      const usable = last && fine === nearFloor ? grounds : grounds.filter(({ z }) => z >= top - farSteps);
      // One spare request is enough to go on with a much coarser tile.
      for (const least of [false, true]) for (const { far, heights, apron, free, spare } of usable) {
        const near = nearTiles(actual, fine, free - (least ? 1 : spare));
        if (near) return { view: actual, near, far, heights, apron };
      }
    }
    if (last) return fail(`the view needs more than ${lookRequests} requests`);
  }
}

/** Near tiles of a zoom, at most `most`. Outside the inner circle coarser ones replace them, the furthest first, until they fit. */
function nearTiles({ eye, near, nearRound, bearing, halfAngle }: View, z: number, most: number): Tile[] | undefined {
  const tiles = tilesIn('map', eye, z, { round: nearRound, ahead: near, bearing, halfAngle }, 4 * lookRequests);
  if (!tiles || tiles.length <= most) return tiles;
  if (z === nearFloor) return undefined;
  const { x, y } = locate(eye, z - 1), inner = new Set(tilesIn('map', eye, z, disc(nearRound), 4 * lookRequests)?.map(keyOf));
  const groups = new Map<string, { tile: Tile; parts: Tile[] }>();
  for (const part of tiles) {
    if (inner.has(keyOf(part))) continue;
    const tile = upper(part), group = groups.get(keyOf(tile));
    if (group) group.parts.push(part);
    else groups.set(keyOf(tile), { tile, parts: [part] });
  }
  const distance = ({ tile }: { tile: Tile }) => Math.hypot(tile.x + 0.5 - x, tile.y + 0.5 - y), kept = new Set(tiles);
  for (const { tile, parts } of [...groups.values()].sort((a, b) => distance(b) - distance(a))) {
    if (parts.length === 1) continue;
    for (const part of parts) kept.delete(part);
    // The coarse tile may also lie under finer ones of the inner circle.
    if (kept.add(tile).size <= most) return [...kept];
  }
  return undefined;
}

/** The tile one zoom coarser that holds this one. */
const upper = ({ service, z, x, y }: Tile): Tile => ({ service, z: z - 1, x: Math.floor(x / 2), y: Math.floor(y / 2) });

/** Requests for those tiles that are not known, each once. */
export function unasked(tiles: readonly Tile[], known: { has(key: string): boolean }): Tile[] {
  return unique(tiles.map(canonical)).filter(tile => !known.has(keyOf(tile)));
}

export function unique(tiles: readonly Tile[]): Tile[] {
  return [...new Map(tiles.map(tile => [keyOf(tile), tile])).values()];
}

const disc = (radius: number): Sector => ({ round: radius, ahead: 0, bearing: 0, halfAngle: 180 });
/** All of a view that needs heights. The near sector lies within it. */
export const farSector = ({ farRound, far, bearing, halfAngle }: View): Sector => ({ round: farRound, ahead: far, bearing, halfAngle });
const farZoom = (lat: number) => zoomFor(lat, services.height.maxZoom, farWidth, 0);

/** Finest zoom from most to least with tiles of at least this width. */
function zoomFor(lat: number, most: number, width: number, least: number): number {
  let z = most;
  while (z > least && equator * Math.cos(lat * degree) / 2 ** z < width) z--;
  return z;
}

const turnBetween = (a: number, b: number) => Math.abs(((a - b) % 360 + 540) % 360 - 180);

/** How far the sector gets towards a bearing. */
function extent({ round, ahead, bearing, halfAngle }: Sector, towards: number): number {
  const beside = turnBetween(bearing, towards) - halfAngle;
  return Math.max(round, beside <= 0 ? ahead : ahead * Math.cos(beside * degree));
}

/** The map ends at 85.05 degrees. Nothing is moved or left out to stay on it. */
function checkCovered(eye: Point, sector: Sector): void {
  const { y, width } = locate(eye, 0);
  if (!(y * width >= extent(sector, 0) && (1 - y) * width >= extent(sector, 180))) fail('it reaches past the edge of the map near a pole');
}

/** All tiles the sector overlaps, by rows, or undefined if they are more than `most`. */
function tilesIn(service: Tile['service'], eye: Point, z: number, sector: Sector, most = lookRequests): Tile[] | undefined {
  const { x, y, width } = locate(eye, z), tiles: Tile[] = [];
  // Height samples lie in the middle of their pixel. At the rim of a tile the
  // sampler needs the neighbour too, half a pixel before the sector gets there.
  const spare = service === 'height' ? 1 / 1024 : 0;
  const reach = { ...sector, round: sector.round / width + spare, ahead: sector.ahead / width };
  const west = Math.floor(x - extent(reach, 270)), east = Math.ceil(x + extent(reach, 90));
  const north = Math.max(0, Math.floor(y - extent(reach, 0))), south = Math.min(2 ** z, Math.ceil(y + extent(reach, 180)));
  // The sector is in one piece, so it overlaps at least one tile per row and column.
  if (!(Math.max(east - west, south - north) <= most)) return undefined;
  for (let row = north; row < south; row++) {
    for (let column = west; column < east; column++) {
      if (!overlaps(reach, column - x, row - y)) continue;
      if (tiles.length === most) return undefined;
      tiles.push({ service, z, x: column, y: row });
    }
  }
  return tiles;
}

/**
 * Whether the sector overlaps the box with this north-west corner, seen from the
 * eye. The nearest point they share is the nearest one of the box, or else lies
 * on one of the two edges of the sector.
 */
export function overlaps({ round, ahead, bearing, halfAngle }: Sector, left: number, top: number, width = 1, height = 1): boolean {
  const right = Math.max(left, Math.min(0, left + width)), down = Math.max(top, Math.min(0, top + height)), distance = Math.hypot(right, down);
  if (distance < round) return true;
  if (distance >= ahead) return false;
  if (distance === 0 || turnBetween(Math.atan2(right, -down) / degree, bearing) <= halfAngle) return true;
  return [bearing - halfAngle, bearing + halfAngle].some(edge => {
    const [fromX, toX] = crossing(left, width, Math.sin(edge * degree)), [fromY, toY] = crossing(top, height, -Math.cos(edge * degree));
    const from = Math.max(0, fromX, fromY);
    return from < Math.min(toX, toY) && from < ahead;
  });
}

/** Distances at which a ray from the eye enters and leaves a strip. */
function crossing(start: number, width: number, speed: number): [number, number] {
  if (speed === 0) return start < 0 && start + width > 0 ? [-Infinity, Infinity] : [Infinity, -Infinity];
  const a = start / speed, b = (start + width) / speed;
  return a < b ? [a, b] : [b, a];
}

function fail(message: string): never {
  throw new Error(`coverage is not supported: ${message}`);
}
