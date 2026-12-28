import { climateValues } from './climate-values.ts';
import type { Site } from './cover.ts';
import { heightSampler } from './heights.ts';
import type { Outline, Path, Place, Point, Sketch } from './place.ts';
import { locate } from './plan.ts';

// What the map and the heights show at one spot. It decides nothing: the rules
// for cover read it. Each call goes once through the whole place, so it is meant
// for single spots and not for every frame.

const { slopeArm, wideReach, wideSteps, onFlow } = climateValues.site;
/** The kinds that also mark a place as settled. A locality has no people, a district can be a label far from any house. */
const settled: ReadonlySet<string> = new Set(['city', 'town', 'village', 'hamlet']);

type Heights = ReturnType<typeof heightSampler>;

/**
 * Where a point lies on the plane of the place, and the ground there. The point
 * asked for can differ from the eye. Undefined where no height is known.
 */
export function pickGround(place: Sketch | Place, point: Point = place.point): { east: number; north: number; height: number } | undefined {
  const eye = locate(place.view.eye, 0), target = locate(point, 0), turns = target.x - eye.x;
  // The shorter way round, so that 180 east and 180 west are one place.
  const east = (turns - Math.round(turns)) * eye.width, north = (eye.y - target.y) * eye.width;
  const height = heightSampler(place.grids)(east, north);
  return height === undefined ? undefined : { east, north, height };
}

/**
 * The evidence at a spot in metres east and north of the eye, or undefined where
 * no height is known. The edge of an outline belongs to it, and in a hole the
 * distance is that to the edge of the hole.
 *
 * waterDistance leaves the sea out, which has its own distance, and counts water
 * that dries up. mouthDistance is that to the nearest river of any kind if the
 * place has a sea at all. It is never more than that to a mapped mouth, so it can
 * rule out clear water too often but not too seldom.
 */
export function siteAt(place: Place, east: number, north: number): Site | undefined {
  const at = heightSampler(place.grids), height = at(east, north);
  if (height === undefined) return undefined;
  const { slope, downhillNorth } = slopeAt(at, east, north);
  const site: Site = { east, north, height, slope, downhillNorth, relief: reliefAt(at, east, north, height), land: [], building: false };

  // Squares of distances. Infinity stands for nothing found.
  let settlement = Infinity, farmRoad = Infinity, water = Infinity, sea = Infinity, sand = Infinity, river = Infinity;

  const land = new Set<Site['land'][number]>();
  for (const area of place.land) {
    const square = toOutline(area, east, north);
    if (square === 0) land.add(area.kind);
    if (area.kind === 'sand') sand = Math.min(sand, square);
    else if (area.kind === 'residential') settlement = Math.min(settlement, square);
  }
  site.land = [...land];

  for (const building of place.buildings) {
    const square = toOutline(building, east, north);
    if (square === 0) site.building = true;
    settlement = Math.min(settlement, square);
  }
  for (const spot of place.places) {
    if (settled.has(spot.kind)) settlement = Math.min(settlement, (spot.east - east) ** 2 + (spot.north - north) ** 2);
  }
  for (const { kind, crossing, path } of place.roads) {
    if ((kind === 'minor' || kind === 'track') && crossing !== 'tunnel') farmRoad = Math.min(farmRoad, toPath(path, east, north));
  }

  for (const area of place.waterAreas) {
    const { kind, intermittent } = area, square = toOutline(area, east, north);
    // Where areas overlap, water that stays counts before water that dries up.
    if (square === 0 && (!site.area || site.area.intermittent && !intermittent)) site.area = { kind, intermittent };
    if (kind === 'sea') sea = Math.min(sea, square);
    else water = Math.min(water, square);
    if (kind === 'river') river = Math.min(river, square);
  }
  let flow = onFlow ** 2;
  for (const { kind, intermittent, crossing, path } of place.waterLines) {
    if (crossing === 'tunnel') continue;
    const square = toPath(path, east, north);
    water = Math.min(water, square);
    if (kind === 'river') river = Math.min(river, square);
    if (square > flow || square === flow && site.flow) continue;
    flow = square;
    site.flow = { kind, intermittent };
  }

  site.settlementDistance = metres(settlement);
  site.farmRoadDistance = metres(farmRoad);
  site.waterDistance = metres(water);
  site.seaDistance = metres(sea);
  site.sandDistance = metres(sand);
  site.mouthDistance = sea === Infinity ? undefined : metres(river);
  return site;
}

const metres = (square: number) => square === Infinity ? undefined : Math.sqrt(square);

/** Rise over run between the ground on both sides, and which way it falls. Level ground falls nowhere. */
function slopeAt(at: Heights, east: number, north: number): Pick<Site, 'slope' | 'downhillNorth'> {
  const right = at(east + slopeArm, north), left = at(east - slopeArm, north), up = at(east, north + slopeArm), down = at(east, north - slopeArm);
  if (right === undefined || left === undefined || up === undefined || down === undefined) return {};
  const toEast = (right - left) / (2 * slopeArm), toNorth = (up - down) / (2 * slopeArm), slope = Math.hypot(toEast, toNorth);
  return slope === 0 ? { slope } : { slope, downhillNorth: -toNorth / slope };
}

/** Height over the mean of a square of ground around the spot. One gap in it leaves the mean unknown. */
function reliefAt(at: Heights, east: number, north: number, height: number): number | undefined {
  const step = wideReach / wideSteps;
  let sum = 0;
  for (let y = -wideSteps; y <= wideSteps; y++) for (let x = -wideSteps; x <= wideSteps; x++) {
    const ground = at(east + x * step, north + y * step);
    if (ground === undefined) return undefined;
    sum += ground;
  }
  return height - sum / (2 * wideSteps + 1) ** 2;
}

/** Square of the distance to an area without its holes, 0 in it and on its edge. */
function toOutline({ outer, holes }: Outline, east: number, north: number): number {
  if (!encloses(outer, east, north)) return toPath(outer, east, north);
  const hole = holes.find(ring => encloses(ring, east, north));
  return hole ? toPath(hole, east, north) : 0;
}

function encloses(ring: Path, east: number, north: number): boolean {
  let inside = false;
  for (let i = 0; i < ring.length - 2; i += 2) {
    const aEast = ring[i]!, aNorth = ring[i + 1]!, bEast = ring[i + 2]!, bNorth = ring[i + 3]!;
    if (aNorth > north !== bNorth > north && east < aEast + (bEast - aEast) * (north - aNorth) / (bNorth - aNorth)) inside = !inside;
  }
  return inside;
}

/** Square of the distance to the nearest spot of a path, which can lie between two of its points. */
function toPath(path: Path, east: number, north: number): number {
  let least = Infinity;
  for (let i = 0; i < path.length - 2; i += 2) {
    const aEast = path[i]! - east, aNorth = path[i + 1]! - north, right = path[i + 2]! - path[i]!, up = path[i + 3]! - path[i + 1]!;
    const square = right * right + up * up, along = square > 0 ? Math.max(0, Math.min(1, -(aEast * right + aNorth * up) / square)) : 0;
    least = Math.min(least, (aEast + right * along) ** 2 + (aNorth + up * along) ** 2);
  }
  return least;
}
