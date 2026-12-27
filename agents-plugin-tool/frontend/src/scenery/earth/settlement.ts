import type { Settlement } from './frame.ts';
import type { Path, Place, View } from './place.ts';

const degree = Math.PI / 180;
const settled: ReadonlySet<string> = new Set(['city', 'town', 'village', 'hamlet']);

/**
 * Whether the map shows that people live in the near part of the view: a named
 * kind of settlement or any residential area there. Its absence proves nothing,
 * because the map can be incomplete.
 */
export function settlementOf({ view, places, land }: Pick<Place, 'view' | 'places' | 'land'>): Settlement {
  const found = places.some(({ kind, east, north }) => settled.has(kind) && holds(view, east, north))
    || land.some(({ kind, outer, holes }) => kind === 'residential' && meets(view, [outer, ...holes]));
  return found ? 'present' : 'unknown';
}

function holds(view: View, east: number, north: number): boolean {
  const distance = Math.hypot(east, north);
  return distance <= view.nearRound || distance <= view.near && isAhead(view, east, north);
}

const isAhead = ({ bearing, halfAngle }: View, east: number, north: number) =>
  Math.abs(((Math.atan2(east, north) / degree - bearing) % 360 + 540) % 360 - 180) <= halfAngle;

/**
 * Whether an area with holes and the near part share ground. Either an edge of
 * the area runs through the near part, or the near part lies wholly inside or
 * outside the area. Then any one spot of it tells which.
 */
function meets(view: View, rings: readonly Path[]): boolean {
  const east = Math.sin(view.bearing * degree) * view.near / 2, north = Math.cos(view.bearing * degree) * view.near / 2;
  let inside = false;
  for (const ring of rings) for (let i = 0; i < ring.length - 2; i += 2) {
    const aEast = ring[i]!, aNorth = ring[i + 1]!, bEast = ring[i + 2]!, bNorth = ring[i + 3]!;
    if (crosses(view, aEast, aNorth, bEast - aEast, bNorth - aNorth)) return true;
    if (aNorth > north !== bNorth > north && east < aEast + (bEast - aEast) * (north - aNorth) / (bNorth - aNorth)) inside = !inside;
  }
  return inside;
}

/** Whether an edge, given by its start and its way to the end, runs through the near part. */
function crosses(view: View, east: number, north: number, right: number, up: number): boolean {
  if (within(view.nearRound, east, north, right, up)) return true;
  const part = within(view.near, east, north, right, up);
  if (!part) return false;
  if (part.some(at => isAhead(view, east + right * at, north + up * at))) return true;
  // Neither end is ahead, so the edge has to cross a side of the sector to get there.
  return [view.bearing - view.halfAngle, view.bearing + view.halfAngle].some(side => {
    const sideEast = Math.sin(side * degree), sideNorth = Math.cos(side * degree);
    const at = (north * sideEast - east * sideNorth) / (right * sideNorth - up * sideEast);
    return at >= part[0] && at <= part[1] && (east + right * at) * sideEast + (north + up * at) * sideNorth > 0;
  });
}

/** The stretch of an edge closer to the eye than this, as shares of its length. */
function within(radius: number, east: number, north: number, right: number, up: number): [number, number] | undefined {
  const square = right * right + up * up, half = east * right + north * up;
  const root = half * half - square * (east * east + north * north - radius * radius);
  if (!(root > 0)) return undefined;
  const from = Math.max(0, (-half - Math.sqrt(root)) / square), to = Math.min(1, (-half + Math.sqrt(root)) / square);
  return from < to ? [from, to] : undefined;
}
