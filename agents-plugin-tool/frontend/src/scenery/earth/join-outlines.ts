import { apart, newBox, round, within } from './join-parts.ts';
import type { Box, Budget, Part, Piece } from './join-parts.ts';
import { matchCuts, sew } from './join-rings.ts';
import type { Chain, Cut, Side } from './join-rings.ts';
import type { Outline, Path } from './place.ts';
import type { Fragments } from './tiles.ts';

// An outline that reaches the edge of its piece is cut there. Cuts that belong
// to one area are found by the stretch of the edge they cover and sewn together
// again. Rings run clockwise seen from above meanwhile, holes the other way.

const leastArea = 1e-4;

type Ring = { path: Path; area: number; box: Box };

/** Joins outlines whose key is the same and leaves the others as they are. */
export function joinOutlines<T extends Outline>(parts: readonly Part[], pick: (shapes: Fragments) => readonly T[], key: (item: T) => string, budget: Budget): T[] {
  const out: T[] = [], groups = new Map<string, (Cut & { item: T })[]>(), box = newBox(), holeBox = newBox();
  const finish = (item: T, ring: Ring, holes: Path[]) => {
    budget.keep(1 + holes.length, ring.path.length + holes.reduce((sum, hole) => sum + hole.length, 0));
    out.push({ ...item, outer: ring.path, holes });
  };
  for (const { shapes, pieces, project } of parts) {
    for (const item of pick(shapes)) {
      const outer = project(item.outer, box);
      let holes: Path[] | undefined;
      budget.work(pieces.length);
      for (const piece of pieces) {
        if (apart(box, piece)) continue;
        holes ??= item.holes.map(hole => project(hole, holeBox));
        if (within(box, piece)) {
          const ring = measure(outer);
          if (ring) finish(item, ring, holdHoles(ring, holes, budget));
          break;
        }
        const name = key(item);
        const group = groups.get(name), one = { item, chains: [], rings: [], sides: new Map() };
        if (group) group.push(one); else groups.set(name, [one]);
        budget.work((outer.length + holes.reduce((sum, hole) => sum + hole.length, 0)) * 2);
        cut(one, outer, piece, true);
        for (const hole of holes) cut(one, hole, piece, false);
      }
    }
  }
  for (const group of groups.values()) for (const cuts of matchCuts(group, budget)) {
    const rings = sew(cuts, budget).map(measure).filter(ring => ring !== undefined);
    const outers = rings.filter(ring => ring.area < 0).sort((a, b) => b.area - a.area), held = outers.map((): Path[] => []);
    const tests = outers.map((): Inside | undefined => undefined);
    for (const hole of rings) {
      if (hole.area < 0) continue;
      budget.work(outers.length);
      for (let i = 0; i < outers.length; i++) {
        const outer = outers[i]!;
        if (-outer.area <= hole.area || apart(hole.box, outer.box)) continue;
        if (!holds(tests[i] ??= insideTest(outer, 64), hole.path, budget)) continue;
        held[i]!.push(hole.path);
        break;
      }
    }
    outers.forEach((outer, i) => finish(cuts[0]!.item, outer, held[i]!));
  }
  return out;
}

/** Closes a ring if needed. Undefined if it covers nothing. Clockwise area is negative. */
function measure(path: Path): Ring | undefined {
  const end = path.length - 2, east = path[0]!, north = path[1]!;
  if (end < 4) return undefined;
  if (path[end] !== east || path[end + 1] !== north) path.push(east, north);
  const box = { west: east, south: north, east, north };
  let twice = 0;
  for (let i = 2; i < path.length - 2; i += 2) {
    const e = path[i]!, n = path[i + 1]!;
    twice += (e - east) * (path[i + 3]! - north) - (path[i + 2]! - east) * (n - north);
    if (e < box.west) box.west = e; else if (e > box.east) box.east = e;
    if (n < box.south) box.south = n; else if (n > box.north) box.north = n;
  }
  return Math.abs(twice) / 2 > leastArea ? { path, area: twice / 2, box } : undefined;
}

/** The holes that have an area and lie in the outline. */
function holdHoles(outer: Ring, holes: Path[], budget: Budget): Path[] {
  if (holes.length === 0) return holes;
  const inside = insideTest(outer, holes.length);
  return holes.filter(path => {
    const hole = measure(path);
    return hole && Math.abs(hole.area) < Math.abs(outer.area) && holds(inside, path, budget);
  });
}

/** Cuts one ring to the piece and files its open paths and its parts along the edges. */
function cut(to: Cut, ring: Path, piece: Piece, outer: boolean): void {
  let path = ring;
  if (path[0] === path[path.length - 2] && path[1] === path[path.length - 1]) path = path.slice(0, -2);
  path = clip(clip(clip(clip(path, 0, piece.west, 1), 0, piece.east, -1), 1, piece.south, 1), 1, piece.north, -1);
  const count = path.length / 2;
  if (count < 3) return;
  const e = (i: number) => path[i % count * 2]!, n = (i: number) => path[i % count * 2 + 1]!;
  let twice = 0;
  for (let i = 0; i < ring.length - 2; i += 2) twice += (ring[i]! - ring[0]!) * (ring[i + 3]! - ring[1]!) - (ring[i + 2]! - ring[0]!) * (ring[i + 1]! - ring[1]!);
  if (twice === 0) return;
  if (twice > 0 === outer) {
    const back: Path = [];
    for (let i = path.length - 2; i >= 0; i -= 2) back.push(path[i]!, path[i + 1]!);
    path = back;
  }
  const edgeOf = (i: number): Side | undefined => {
    if (e(i) === e(i + 1)) {
      if (e(i) === piece.east) return sideOf(to, piece, true, piece.east, true);
      if (e(i) === piece.west) return sideOf(to, piece, true, piece.west, false);
    } else if (n(i) === n(i + 1)) {
      if (n(i) === piece.north) return sideOf(to, piece, false, piece.north, true);
      if (n(i) === piece.south) return sideOf(to, piece, false, piece.south, false);
    }
    return undefined;
  };
  let start = 0;
  while (start < count && !edgeOf(start)) start++;
  if (start === count) {
    to.rings.push(path);
    return;
  }
  // Starts and ends on an edge, so each open path has a side at both ends.
  let chain: Chain | undefined, last = edgeOf(start)!;
  for (let k = 0; k <= count; k++) {
    const i = (start + k) % count, side = edgeOf(i);
    if (!side) {
      if (!chain) to.chains.push(chain = { path: [e(i), n(i)], from: last, to: last });
      chain.path.push(e(i + 1), n(i + 1));
      continue;
    }
    if (chain) chain.to = side;
    chain = undefined;
    last = side;
    if (k === count) break;
    const { upright, first, low, high } = side, a = upright ? n(i) : e(i), b = upright ? n(i + 1) : e(i + 1);
    // Clockwise, the west piece runs south along its edge and the east piece north,
    // the south piece east and the north piece west. The other way takes cover back.
    const cover = (upright === first ? a > b : b > a) ? 1 : -1;
    // Two lines of edges meet in a corner, so it cannot move along one of them.
    for (const at of [a, b]) side.changes.push({ at, by: at === Math.min(a, b) ? cover : -cover, fixed: at === low || at === high, unit: piece.unit });
  }
}

/** The first side lies west of an upright line or south of a level one. */
function sideOf({ sides }: Cut, piece: Piece, upright: boolean, at: number, first: boolean): Side {
  const name = `${upright} ${at}`;
  let side = sides.get(name);
  if (!side) {
    const low = upright ? piece.south : piece.west, high = upright ? piece.north : piece.east;
    sides.set(name, side = { upright, at, first, low, high, changes: [], moved: new Map() });
  }
  return side;
}

/** Keeps the part of an open ring on one side of a line. Points on the line stay. */
function clip(path: Path, axis: 0 | 1, at: number, sign: 1 | -1): Path {
  const out: Path = [], length = path.length;
  let i = axis;
  while (i < length && (path[i]! - at) * sign >= 0) i += 2;
  if (i >= length) return path;
  const push = (east: number, north: number) => {
    if (out[out.length - 2] !== east || out[out.length - 1] !== north) out.push(east, north);
  };
  for (let i = 0; i < length; i += 2) {
    const next = i + 2 === length ? 0 : i + 2, a = (path[i + axis]! - at) * sign, b = (path[next + axis]! - at) * sign;
    if (a >= 0) push(path[i]!, path[i + 1]!);
    if (a > 0 && b < 0 || a < 0 && b > 0) {
      const other = round(path[i + 1 - axis]! + (path[next + 1 - axis]! - path[i + 1 - axis]!) * (a / (a - b)));
      if (axis === 0) push(at, other); else push(other, at);
    }
  }
  if (out.length > 2 && out[0] === out[out.length - 2] && out[1] === out[out.length - 1]) out.length -= 2;
  return out;
}

type Inside = (east: number, north: number, budget: Budget) => boolean;

/** Most points of a hole lie inside. Single ones may touch the outline. */
function holds(inside: Inside, hole: Path, budget: Budget): boolean {
  const count = hole.length / 2 - 1, step = Math.max(1, Math.floor(count / 5));
  let yes = 0, no = 0;
  for (let i = 0; i < count; i += step) if (inside(hole[i * 2]!, hole[i * 2 + 1]!, budget)) yes++; else no++;
  return yes > no;
}

/** Even-odd test. For many questions the sides of the ring are sorted into bands first. */
function insideTest({ path, box }: Ring, questions: number): Inside {
  const crosses = (i: number, east: number, north: number) => {
    const aNorth = path[i + 1]!, bNorth = path[i + 3]!;
    return aNorth > north !== bNorth > north && east < path[i]! + (path[i + 2]! - path[i]!) * (north - aNorth) / (bNorth - aNorth);
  };
  const count = path.length / 2 - 1;
  const size = Math.min(1024, count >> 3), bands: number[][] = [];
  const band = (north: number) => Math.max(0, Math.min(size - 1, Math.floor((north - box.south) / (box.north - box.south) * size)));
  let entries = 0;
  if (questions >= 8) for (let i = 1; i < count * 2; i += 2) entries += Math.abs(band(path[i]!) - band(path[i + 2]!)) + 1;
  if (questions < 8 || count < 64 || entries > count * 8) {
    return (east, north, budget) => {
      budget.work(count);
      let inside = false;
      for (let i = 0; i < count * 2; i += 2) if (crosses(i, east, north)) inside = !inside;
      return inside;
    };
  }
  for (let i = 0; i < size; i++) bands.push([]);
  for (let i = 0; i < count * 2; i += 2) {
    const a = band(path[i + 1]!), b = band(path[i + 3]!);
    for (let k = Math.min(a, b); k <= Math.max(a, b); k++) bands[k]!.push(i);
  }
  return (east, north, budget) => {
    const sides = bands[band(north)]!;
    budget.work(sides.length);
    let inside = false;
    for (const i of sides) if (crosses(i, east, north)) inside = !inside;
    return inside;
  };
}
