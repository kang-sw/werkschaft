import { apart, newBox, round, within } from './join-parts.ts';
import type { Box, Budget, Part, Piece } from './join-parts.ts';
import type { Line, Path } from './place.ts';
import type { Fragments } from './tiles.ts';

// Lines are cut to the piece of their tile, ends that meet across an edge
// become one point, and lines cut in two are put together again. Tiles leave
// out points that do not show, also where another line meets. Those come back
// from the shape, for lines of one grade only. All reaches are in tile units.

const sameReach = 4;
const mixedReach = 16;
const teeReach = 2.4;
const besideWay = 16; // How far two lines are followed to see whether they run side by side.
const crossings = ['ground', 'bridge', 'tunnel'] as const;
const stored = 100; // Steps for a thing that takes memory until the end of the join.
const none = -1;
const several = -2;

type Cut = Omit<Line, 'nodes'> & { kind: string };
// ids are points. before and after are the strands that go on across an edge.
type Strand<T> = { item: T; key: string; grade: number; ids: number[]; piece: number; unit: number; cutStart: boolean; cutEnd: boolean; before: number; after: number };

/** Joins the lines of one network and numbers its nodes from 0. */
export function joinLines<T extends Cut>(parts: readonly Part[], pick: (shapes: Fragments) => readonly T[], mark: (item: T) => boolean, budget: Budget): (T & { nodes: number[] })[] {
  const points = new Points(), strands = cutLines(parts, pick, mark, points, budget);
  joinEnds(strands, points, budget);
  joinCrossings(strands, points, budget);
  return numberNodes(joinStrands(strands, points), points, budget);
}

/** Points by their place in centimetres. A point can become another one, which keeps its place. */
class Points {
  readonly east: number[] = [];
  readonly north: number[] = [];
  private readonly other: number[] = [];
  private table = new Int32Array(1024).fill(none);

  add(east: number, north: number): number {
    let slot = this.slot(east, north);
    if (this.table[slot] !== none) return this.find(this.table[slot]!);
    const id = this.east.length;
    if (id * 2 > this.table.length) {
      this.table = new Int32Array(this.table.length * 4).fill(none);
      for (let i = 0; i < id; i++) this.table[this.slot(this.east[i]!, this.north[i]!)] = i;
      slot = this.slot(east, north);
    }
    this.table[slot] = id;
    this.east.push(east);
    this.north.push(north);
    this.other.push(id);
    return id;
  }

  find(id: number): number {
    const { other } = this;
    while (other[id] !== id) id = other[id] = other[other[id]!]!;
    return id;
  }

  /** Turns one point into another. */
  merge(from: number, to: number): void {
    this.other[this.find(from)] = this.find(to);
  }

  apart(a: number, b: number): number {
    return Math.hypot(this.east[a]! - this.east[b]!, this.north[a]! - this.north[b]!);
  }

  private slot(east: number, north: number): number {
    const mask = this.table.length - 1;
    let hash = Math.imul(Math.round(east * 100), 0x9e3779b1) ^ Math.imul(Math.round(north * 100), 0x85ebca6b);
    hash = Math.imul(hash ^ hash >>> 15, 0x2c1b3c6d);
    for (let slot = (hash ^ hash >>> 13) & mask; ; slot = slot + 1 & mask) {
      const id = this.table[slot]!;
      if (id === none || this.east[id] === east && this.north[id] === north) return slot;
    }
  }
}

function cutLines<T extends Cut>(parts: readonly Part[], pick: (shapes: Fragments) => readonly T[], mark: (item: T) => boolean, points: Points, budget: Budget): Strand<T>[] {
  const strands: Strand<T>[] = [], box = newBox(), all = parts.flatMap(part => part.pieces);
  let first = 0;
  for (const { shapes, pieces, project } of parts) {
    for (const item of pick(shapes)) {
      const path = project(item.path, box), grade = item.level * 3 + crossings.indexOf(item.crossing);
      const key = `${item.kind} ${mark(item)} ${grade}`;
      const add = (piece: number, path: Path, cutStart: boolean, cutEnd: boolean) => {
        const ids: number[] = [];
        budget.keep(1, path.length);
        for (let i = 0; i < path.length; i += 2) ids.push(points.add(path[i]!, path[i + 1]!));
        strands.push({ item, key, grade, ids, piece: first + piece, unit: pieces[piece]!.unit, cutStart, cutEnd, before: none, after: none });
      };
      if (path.length < 4) continue;
      budget.work(pieces.length);
      for (let i = 0; i < pieces.length; i++) {
        const piece = pieces[i]!;
        if (within(box, piece)) {
          add(i, path, false, false);
          break;
        }
        if (apart(box, piece)) continue;
        budget.work(path.length);
        clip(path, piece, (path, start, end) => add(i, path, start, end), (east, north) => {
          budget.work(all.length);
          return all.some(other => east >= other.west && east <= other.east && north >= other.south && north <= other.north && other !== piece);
        });
      }
    }
    first += pieces.length;
  }
  return strands;
}

/** Hands on each stretch inside the piece, and whether the line goes on beyond its ends. */
function clip(path: Path, box: Box, add: (path: Path, cutStart: boolean, cutEnd: boolean) => void, taken: (east: number, north: number) => boolean): void {
  let out: Path = [], cutStart = false;
  const end = (cutEnd: boolean) => {
    if (out.length > 2) add(out, cutStart, cutEnd);
    out = [];
  };
  const push = (east: number, north: number) => {
    if (out[out.length - 2] !== east || out[out.length - 1] !== north) out.push(east, north);
  };
  const onEdge = (east: number, north: number) => east === box.west || east === box.east || north === box.south || north === box.north;
  for (let i = 0; i + 3 < path.length; i += 2) {
    const ae = path[i]!, an = path[i + 1]!, be = path[i + 2]!, bn = path[i + 3]!;
    let from = 0, to = 1, fromSide = 0, toSide = 0;
    // Each side: how far the start lies inside it, and the way towards it.
    for (let side = 1; side <= 4; side++) {
      const inside = side === 1 ? ae - box.west : side === 2 ? box.east - ae : side === 3 ? an - box.south : box.north - an;
      const step = side === 1 ? ae - be : side === 2 ? be - ae : side === 3 ? an - bn : bn - an;
      if (step === 0) {
        if (inside < 0) to = -1;
      } else if (step < 0 && inside / step > from) {
        from = inside / step;
        fromSide = side;
      } else if (step > 0 && inside / step < to) {
        to = inside / step;
        toSide = side;
      }
    }
    // A line that runs along an edge lies in the tiles on both sides. It belongs
    // to the one east or north of it, if there is one.
    const along = ae === be && ae === box.east ? taken(ae + 0.02, (an + bn) / 2) : an === bn && an === box.north && taken((ae + be) / 2, an + 0.02);
    if (from >= to || along) {
      end(true);
      continue;
    }
    const at = (t: number, side: number): [number, number] => {
      const east = side === 1 ? box.west : side === 2 ? box.east : round(ae + (be - ae) * t);
      const north = side === 3 ? box.south : side === 4 ? box.north : round(an + (bn - an) * t);
      return [Math.max(box.west, Math.min(box.east, east)), Math.max(box.south, Math.min(box.north, north))];
    };
    if (out.length === 0) cutStart = i > 0 || fromSide > 0 || onEdge(ae, an);
    if (fromSide > 0) push(...at(from, fromSide)); else push(ae, an);
    if (toSide === 0) push(be, bn);
    else {
      push(...at(to, toSide));
      end(true);
    }
  }
  // A tile without a buffer ends its lines on the edge itself.
  end(onEdge(path[path.length - 2]!, path[path.length - 1]!));
}

type End<T> = { strand: Strand<T>; index: number; last: boolean; point: number; along: number };

/** Makes one point of the ends that two pieces have of the same line. */
function joinEnds<T extends Cut>(strands: Strand<T>[], points: Points, budget: Budget): void {
  const ends: End<T>[] = [];
  // On this slanted axis, ends on one upright or level edge stand apart.
  const place = (id: number) => points.east[id]! + points.north[id]! * 0.7;
  let widest = 0;
  strands.forEach((strand, index) => {
    const { ids } = strand, a = ids[0]!, b = ids[ids.length - 1]!;
    if (strand.cutStart) ends.push({ strand, index, last: false, point: a, along: place(a) });
    if (strand.cutEnd) ends.push({ strand, index, last: true, point: b, along: place(b) });
    widest = Math.max(widest, strand.unit);
  });
  ends.sort((a, b) => a.along - b.along);
  const pairs: { a: number; b: number; order: number }[] = [];
  for (let i = 0; i < ends.length; i++) {
    const a = ends[i]!;
    let tried = 0;
    for (let k = i + 1; k < ends.length && tried < 256; k++, tried++) {
      const b = ends[k]!, unit = Math.max(a.strand.unit, b.strand.unit);
      if (b.along - a.along > widest * mixedReach * 1.3) break;
      if (a.strand.piece === b.strand.piece || a.strand.item.kind !== b.strand.item.kind) continue;
      const gap = points.apart(a.point, b.point) / unit, same = Math.abs(a.strand.unit - b.strand.unit) < unit / 4;
      if (gap > (same ? sameReach : mixedReach)) continue;
      budget.work(stored);
      // Lines that agree in everything come first, then those that go on in the same direction.
      pairs.push({ a: i, b: k, order: (a.strand.key === b.strand.key ? 0 : 200) + (a.last === b.last ? 100 : 0) + gap });
    }
    budget.work(tried + 1);
  }
  pairs.sort((a, b) => a.order - b.order);
  const used = new Uint8Array(ends.length);
  for (const { a: i, b: k } of pairs) {
    if (used[i] || used[k]) continue;
    used[i] = used[k] = 1;
    const a = ends[i]!, b = ends[k]!, from = points.find(a.point), to = points.find(b.point);
    // The finer tile knows the place better.
    if (from !== to) if (a.strand.unit < b.strand.unit) points.merge(to, from); else points.merge(from, to);
    if (a.strand.key === b.strand.key && a.last !== b.last) {
      const [head, tail] = a.last ? [a, b] : [b, a];
      head.strand.after = tail.index;
      tail.strand.before = head.index;
    }
    for (const end of [a, b]) if (end.last) end.strand.cutEnd = false; else end.strand.cutStart = false;
  }
}

/** The ends of lines at each point, over all zooms. index counts the strands of one zoom. */
type Spots<T> = Map<number, { strand: Strand<T>; index: number; last: boolean }[]>;

/** Sides of the lines of one zoom in a grid of cells, numbered through all lines. */
type Grid = { line: Int32Array; first: Int32Array; sides: Float64Array; starts: Int32Array; cells: Int32Array; cellOf: (east: number, north: number) => number };

/** Puts back the points where a line ends at or crosses another of its grade. */
function joinCrossings<T extends Cut>(all: Strand<T>[], points: Points, budget: Budget): void {
  const zooms = new Map<number, Strand<T>[]>(), spots: Spots<T> = new Map();
  for (const strand of all) {
    const { ids, unit } = strand, list = zooms.get(unit) ?? [], index = list.length;
    if (index === 0) zooms.set(unit, list);
    list.push(strand);
    for (const last of [false, true]) {
      const point = points.find(last ? ids[ids.length - 1]! : ids[0]!), ends = spots.get(point);
      if (ends) ends.push({ strand, index, last }); else spots.set(point, [{ strand, index, last }]);
    }
  }
  for (const [unit, strands] of zooms) {
    const grid = layGrid(strands, unit, points, budget);
    const added = new Added(grid.line.length, budget);
    joinTees(strands, unit, spots, grid, added, points, budget);
    joinCrosses(strands, unit, grid, added, points, budget);
    strands.forEach((strand, i) => added.fill(strand, grid.first[i]!, points));
  }
}

function layGrid<T>(strands: readonly Strand<T>[], unit: number, points: Points, budget: Budget): Grid {
  const count = strands.reduce((sum, { ids }) => sum + ids.length - 1, 0), { east, north } = points;
  const line = new Int32Array(count), first = new Int32Array(strands.length), sides = new Float64Array(count * 4);
  let side = 0, west = Infinity, south = Infinity, right = -Infinity, up = -Infinity;
  strands.forEach(({ ids }, i) => {
    first[i] = side;
    for (let k = 0; k + 1 < ids.length; k++, side++) {
      const a = points.find(ids[k]!), b = points.find(ids[k + 1]!);
      line[side] = i;
      sides.set([east[a]!, north[a]!, east[b]!, north[b]!], side * 4);
      west = Math.min(west, east[a]!, east[b]!);
      right = Math.max(right, east[a]!, east[b]!);
      south = Math.min(south, north[a]!, north[b]!);
      up = Math.max(up, north[a]!, north[b]!);
    }
  });
  // Points can still move a little, so the cells are taken wider than the sides.
  const spare = unit * teeReach * 2;
  let size = unit * 128;
  while (((right - west) / size + 1) * ((up - south) / size + 1) > 1 << 20) size *= 2;
  const columns = Math.floor((right - west) / size) + 1, rows = Math.floor((up - south) / size) + 1;
  const column = (east: number) => Math.max(0, Math.min(columns - 1, Math.floor((east - west) / size)));
  const row = (north: number) => Math.max(0, Math.min(rows - 1, Math.floor((north - south) / size)));
  const starts = new Int32Array(columns * rows + 1);
  const each = (visit: (cell: number, side: number) => void) => {
    for (let i = 0; i < count; i++) {
      const ae = sides[i * 4]!, an = sides[i * 4 + 1]!, be = sides[i * 4 + 2]!, bn = sides[i * 4 + 3]!;
      const low = row(Math.min(an, bn) - spare), high = row(Math.max(an, bn) + spare);
      for (let r = low; r <= high; r++) {
        let from = 0, to = 1;
        if (low !== high && an !== bn) {
          const a = (south + r * size - spare - an) / (bn - an), b = (south + (r + 1) * size + spare - an) / (bn - an);
          from = Math.max(0, Math.min(1, a, b));
          to = Math.min(1, Math.max(0, a, b));
        }
        const a = ae + (be - ae) * from, b = ae + (be - ae) * to, start = column(Math.min(a, b) - spare), end = column(Math.max(a, b) + spare);
        budget.work((end - start + 1) * 4);
        for (let c = start; c <= end; c++) visit(r * columns + c, i);
      }
    }
  };
  let entries = 0;
  each(cell => {
    entries++;
    starts[cell + 1]!++;
  });
  for (let i = 0; i < columns * rows; i++) starts[i + 1]! += starts[i]!;
  const cells = new Int32Array(entries), at = starts.slice();
  each((cell, side) => { cells[at[cell]!++] = side; });
  return { line, first, sides, starts, cells, cellOf: (east, north) => row(north) * columns + column(east) };
}

/** Points to put into sides of lines, as a chained list for each side. */
class Added {
  private readonly head: Int32Array;
  private readonly next: number[] = [];
  private readonly point: number[] = [];
  private readonly along: number[] = [];

  private readonly budget: Budget;

  constructor(sides: number, budget: Budget) {
    this.head = new Int32Array(sides).fill(none);
    this.budget = budget;
  }

  put(side: number, along: number, point: number): void {
    this.budget.keep(0, 2);
    this.next.push(this.head[side]!);
    this.head[side] = this.next.length - 1;
    this.point.push(point);
    this.along.push(along);
  }

  visit(side: number, visit: (point: number, along: number) => void): void {
    for (let i = this.head[side]!; i !== none; i = this.next[i]!) visit(this.point[i]!, this.along[i]!);
  }

  /** Writes the points into the line. */
  fill<T>(strand: Strand<T>, first: number, points: Points): void {
    const { ids } = strand, out: number[] = [];
    const push = (id: number) => {
      const point = points.find(id);
      if (out[out.length - 1] !== point) out.push(point);
    };
    for (let i = 0; i < ids.length; i++) {
      push(ids[i]!);
      if (i === ids.length - 1 || this.head[first + i] === none) continue;
      const more: [number, number][] = [];
      this.visit(first + i, (point, along) => more.push([along, point]));
      more.sort((a, b) => a[0] - b[0]);
      for (const [, point] of more) push(point);
    }
    strand.ids = out;
  }
}

function joinTees<T extends Cut>(strands: readonly Strand<T>[], unit: number, spots: Spots<T>, grid: Grid, added: Added, points: Points, budget: Budget): void {
  const { east, north } = points, reach = teeReach * unit, passing = new Map<number, number>();
  for (const { ids, grade } of strands) {
    for (let i = 1; i < ids.length - 1; i++) {
      const point = points.find(ids[i]!);
      if (spots.has(point)) passing.set(point, passing.has(point) && passing.get(point) !== grade ? several : grade);
    }
  }
  for (const [point, ends] of spots) {
    if (points.find(point) !== point || !ends.some(({ strand }) => strand.unit === unit)) continue;
    const pass = passing.get(point);
    if (pass === several || ends.some(({ strand }) => strand.grade === pass)) continue;
    // Where a line was cut and nothing goes on, the end is not a real one.
    if (ends.every(({ strand, last }) => last ? strand.cutEnd : strand.cutStart)) continue;
    // A round begins somewhere, but does not end there.
    if (ends.length === 2 && ends[0]!.strand === ends[1]!.strand) continue;
    // A bridge or tunnel that ends alone comes down to the ground there.
    const down = ends.length === 1 && pass === undefined && ends[0]!.strand.grade !== 0;
    const e = east[point]!, n = north[point]!, cell = grid.cellOf(e, n);
    // The next points on the lines that end here, and those a short way off.
    const nexts = ends.map(({ strand, last }) => points.find(strand.ids.at(last ? -2 : 1)!)), close = new Set<number>();
    const keep = (id: number) => {
      budget.work(1);
      const next = points.find(id);
      if (next !== point && points.apart(next, point) < reach * 4) close.add(next);
    };
    nexts.forEach(keep);
    for (const { strand, index, last } of ends) if (strand.unit === unit) added.visit(grid.first[index]! + (last ? strand.ids.length - 2 : 0), keep);
    let best = reach, side = none, along = 0;
    budget.work(grid.starts[cell + 1]! - grid.starts[cell]!);
    for (let k = grid.starts[cell]!; k < grid.starts[cell + 1]!; k++) {
      const i = grid.cells[k]!, strand = strands[grid.line[i]!]!;
      if (!(down && strand.grade === 0) && !ends.some(end => end.strand.grade === strand.grade)) continue;
      const at = i - grid.first[grid.line[i]!]!, a = points.find(strand.ids[at]!), b = points.find(strand.ids[at + 1]!);
      const ue = east[b]! - east[a]!, un = north[b]! - north[a]!, length = ue * ue + un * un;
      const t = length > 0 ? Math.max(0, Math.min(1, ((e - east[a]!) * ue + (n - north[a]!) * un) / length)) : 0;
      const spot = { ids: strand.ids, at, east: east[a]! + ue * t, north: north[a]! + un * t }, gap = Math.hypot(spot.east - e, spot.north - n);
      if (gap >= best || holdsNear(strand.ids, at, point, reach * 4, points)) continue;
      // Straight sides meet only once.
      let met = close.has(a) || close.has(b);
      added.visit(i, id => {
        budget.work(1);
        met ||= close.has(points.find(id));
      });
      if (met) continue;
      // Lines that meet end to end next to another one go past it, like two tracks. So do two that stop side by side.
      if (goPast(ends.map(({ strand: { ids }, last }) => ({ ids, at: last ? ids.length - 2 : 0, east: e, north: n, step: last ? -1 : 1 })), spot, unit, points, budget)) continue;
      best = gap;
      side = i;
      along = t;
    }
    if (side === none) continue;
    const { ids } = strands[grid.line[side]!]!, at = side - grid.first[grid.line[side]!]!;
    if (along > 0 && along < 1) {
      added.put(side, along, point);
      continue;
    }
    // The nearest place is a point of the other line.
    const other = points.find(ids[along === 0 ? at : at + 1]!);
    if (nexts.includes(other)) continue;
    points.merge(point, other);
    spots.get(other)?.push(...ends);
  }
}

/** A place on side `at` of a line. */
type Spot = { ids: readonly number[]; at: number; east: number; north: number };

/** Whether the ways that lead off from one spot run beside a line both back and on. */
function goPast(ways: readonly (Spot & { step: number })[], line: Spot, unit: number, points: Points, budget: Budget): boolean {
  let back = false, on = false;
  for (const way of ways) {
    back ||= runsBeside(way, way.step, line, -1, unit, points, budget);
    on ||= runsBeside(way, way.step, line, 1, unit, points, budget);
  }
  return back && on;
}

/** Whether two lines keep their distance from here on, as far as both go. */
function runsBeside(a: Spot, stepA: number, b: Spot, stepB: number, unit: number, points: Points, budget: Budget): boolean {
  let p = follow(a, stepA, besideWay * unit, points, budget), q = follow(b, stepB, besideWay * unit, points, budget);
  if (p.way > q.way) p = follow(a, stepA, q.way, points, budget); else if (q.way > p.way) q = follow(b, stepB, p.way, points, budget);
  return Math.hypot(p.east - q.east, p.north - q.north) <= Math.max(p.way / 2, unit);
}

/** How far a line leads from a spot in the way it takes, and that way. */
function follow({ ids, at, east, north }: Spot, step: number, most: number, points: Points, budget: Budget): { east: number; north: number; way: number } {
  let left = most, e = east, n = north;
  for (let i = step < 0 ? at : at + 1; i >= 0 && i < ids.length; i += step) {
    budget.work(1);
    const id = points.find(ids[i]!), ue = points.east[id]! - e, un = points.north[id]! - n, length = Math.hypot(ue, un);
    if (length >= left) {
      const t = length > 0 ? left / length : 0;
      return { east: e + ue * t - east, north: n + un * t - north, way: most };
    }
    left -= length;
    e += ue;
    n += un;
  }
  return { east: e - east, north: n - north, way: most - left };
}

/** Whether the line has the point within a short way of one of its sides. */
function holdsNear(ids: readonly number[], side: number, point: number, way: number, points: Points): boolean {
  for (const step of [-1, 1]) {
    let left = way;
    for (let i = step < 0 ? side : side + 1; i >= 0 && i < ids.length && left > 0; i += step) {
      const id = points.find(ids[i]!), next = ids[i + step];
      if (id === point) return true;
      if (next !== undefined) left -= points.apart(id, points.find(next));
    }
  }
  return false;
}

function joinCrosses<T extends Cut>(strands: readonly Strand<T>[], unit: number, grid: Grid, added: Added, points: Points, budget: Budget): void {
  const { line, first, sides, starts, cells } = grid, { east, north } = points, reach = teeReach * unit;
  const ends = new Int32Array(line.length * 2), grades = new Int32Array(line.length);
  for (let i = 0; i < line.length; i++) {
    const { ids, grade } = strands[line[i]!]!, at = i - first[line[i]!]!, a = points.find(ids[at]!), b = points.find(ids[at + 1]!);
    ends[i * 2] = a;
    ends[i * 2 + 1] = b;
    grades[i] = grade;
    sides.set([east[a]!, north[a]!, east[b]!, north[b]!], i * 4);
  }
  const spotOf = (side: number, east: number, north: number): Spot => ({ ids: strands[line[side]!]!.ids, at: side - first[line[side]!]!, east, north });
  const crosses = (a: Spot, b: Spot) => !goPast([{ ...a, step: -1 }, { ...a, step: 1 }], b, unit, points, budget);
  const holds = (side: number, point: number): boolean => {
    let found = ends[side * 2] === point || ends[side * 2 + 1] === point;
    if (!found) added.visit(side, id => {
      budget.work(1);
      found ||= points.find(id) === point;
    });
    return found;
  };
  // Whether the line of this side comes to the point within a short way.
  const reaches = (side: number, other: number): boolean => {
    let left = reach * 4;
    for (let i = Math.min(side, other) + 1; i < Math.max(side, other) && left > 0; i++) left -= points.apart(ends[i * 2]!, ends[i * 2 + 1]!);
    return left > 0;
  };
  // What a point near a crossing is to this side: free to be put in, on its line already, or on a third
  // line beside it. That one and this would be drawn onto one another.
  const standing = (point: number, side: number, from: number, to: number): 'free' | 'met' | 'beside' => {
    const e = east[point]!, n = north[point]!;
    let found: 'free' | 'beside' = 'free';
    budget.work(to - from);
    for (let k = from; k < to; k++) {
      const other = cells[k]!;
      if (grades[other] !== grades[side] || !holds(other, point)) continue;
      if (line[other] === line[side] && reaches(side, other)) return 'met';
      if (found === 'free' && !crosses(spotOf(side, e, n), spotOf(other, e, n))) found = 'beside';
    }
    return found;
  };
  // The point of a side that is nearest to a crossing, or none.
  const nearest = (side: number, e: number, n: number): number => {
    let best = reach, found = none;
    const check = (id: number) => {
      const gap = Math.hypot(east[id]! - e, north[id]! - n);
      if (gap >= best) return;
      best = gap;
      found = id;
    };
    check(ends[side * 2]!);
    check(ends[side * 2 + 1]!);
    added.visit(side, id => {
      budget.work(1);
      check(points.find(id));
    });
    return found;
  };
  for (let cell = 0; cell + 1 < starts.length; cell++) {
    const from = starts[cell]!, to = starts[cell + 1]!;
    budget.work((to - from) * (to - from) / 2);
    for (let k = from; k < to; k++) {
      const i = cells[k]!, grade = grades[i]!, ae = sides[i * 4]!, an = sides[i * 4 + 1]!, ue = sides[i * 4 + 2]! - ae, un = sides[i * 4 + 3]! - an;
      const a = ends[i * 2]!, b = ends[i * 2 + 1]!;
      for (let m = from; m < k; m++) {
        const j = cells[m]!;
        if (grades[j] !== grade) continue;
        const ce = sides[j * 4]!, cn = sides[j * 4 + 1]!, ve = sides[j * 4 + 2]! - ce, vn = sides[j * 4 + 3]! - cn, turn = ue * vn - un * ve;
        if (turn === 0) continue;
        const t = ((ce - ae) * vn - (cn - an) * ve) / turn, s = ((ce - ae) * un - (cn - an) * ue) / turn;
        if (!(t >= 0 && t <= 1 && s >= 0 && s <= 1)) continue;
        const c = ends[j * 2]!, d = ends[j * 2 + 1]!;
        // Straight sides meet only once.
        let met = holds(j, a) || holds(j, b) || holds(i, c) || holds(i, d);
        if (!met) added.visit(i, id => { met ||= holds(j, points.find(id)); });
        if (met) continue;
        const e = round(ae + ue * t), n = round(an + un * t);
        // Both sides can share more cells. The one of the crossing counts.
        if (grid.cellOf(e, n) !== cell) continue;
        // Tracks a step of the grid apart touch where they are rounded, but do not meet.
        if (!crosses(spotOf(i, e, n), spotOf(j, e, n))) continue;
        let p = nearest(i, e, n), q = nearest(j, e, n);
        const forP = p === none ? 'free' : standing(p, j, from, to), forQ = q === none ? 'free' : standing(q, i, from, to);
        if (forP === 'met' || forQ === 'met') continue;
        if (forP === 'beside') p = none;
        if (forQ === 'beside') q = none;
        const point = p === none ? q === none ? points.add(e, n) : q : q === none || Math.hypot(east[p]! - e, north[p]! - n) <= Math.hypot(east[q]! - e, north[q]! - n) ? p : q;
        if (point !== p) added.put(i, t, point);
        if (point !== q) added.put(j, s, point);
      }
    }
  }
}

/** Puts strands together that are one line across an edge. */
function joinStrands<T>(strands: readonly Strand<T>[], points: Points): Strand<T>[] {
  const out: Strand<T>[] = [], done = new Uint8Array(strands.length);
  const follow = (start: number) => {
    const ids: number[] = [];
    for (let i = start; i !== none && !done[i]; i = strands[i]!.after) {
      done[i] = 1;
      for (const id of strands[i]!.ids) {
        const point = points.find(id);
        if (ids[ids.length - 1] !== point) ids.push(point);
      }
    }
    if (ids.length > 1) out.push({ ...strands[start]!, ids });
  };
  strands.forEach(({ before }, i) => { if (before === none) follow(i); });
  // Only closed rounds are left.
  strands.forEach((_, i) => { if (!done[i]) follow(i); });
  return out;
}

/**
 * One node for each point, except where lines pass over each other. There each
 * grade has its own, and lines that end join the one of their grade.
 */
function numberNodes<T extends Cut>(strands: readonly Strand<T>[], points: Points, budget: Budget): (T & { nodes: number[] })[] {
  const size = points.east.length, passing = new Int32Array(size).fill(0x7fff), mixed = new Map<number, { pass: Set<number>; ends: Map<number, number> }>();
  for (const { ids, grade } of strands) {
    for (let i = 1; i < ids.length - 1; i++) {
      const id = ids[i]!;
      if (passing[id] === 0x7fff) passing[id] = grade;
      else if (passing[id] !== grade && !mixed.has(id)) mixed.set(id, { pass: new Set(), ends: new Map() });
    }
  }
  for (const { ids, grade } of strands) {
    for (const id of [ids[0]!, ids[ids.length - 1]!]) if (passing[id] !== 0x7fff && passing[id] !== grade && !mixed.has(id)) mixed.set(id, { pass: new Set(), ends: new Map() });
  }
  if (mixed.size > 0) {
    for (const { ids, grade } of strands) {
      ids.forEach((id, i) => {
        const spot = mixed.get(id);
        if (!spot) return;
        if (i > 0 && i < ids.length - 1) spot.pass.add(grade); else spot.ends.set(grade, (spot.ends.get(grade) ?? 0) + 1);
      });
    }
  }
  // For each mixed point: the node by grade. Grades that only end there share one.
  const levels = new Map<number, (grade: number) => number>();
  for (const [id, { pass, ends }] of mixed) {
    const loose = [...ends.keys()].filter(grade => !pass.has(grade)), grades = [...pass].sort((a, b) => Math.abs(a) - Math.abs(b));
    // Two ends of a grade go on over the point. A single one meets what passes there.
    const meets = loose.some(grade => ends.get(grade) === 1) ? grades[0]! : 0x7fff;
    levels.set(id, grade => pass.has(grade) ? grade : meets);
  }
  const nodes = new Int32Array(size).fill(none), mixedNodes = new Map<string, number>();
  let count = 0;
  const nodeOf = (id: number, grade: number): number => {
    const level = levels.get(id);
    if (!level) return nodes[id] === none ? nodes[id] = count++ : nodes[id]!;
    const name = `${id} ${level(grade)}`, known = mixedNodes.get(name);
    if (known !== undefined) return known;
    mixedNodes.set(name, count);
    return count++;
  };
  budget.work(size);
  return strands.map(({ item, ids, grade }) => {
    const path: Path = [];
    for (const id of ids) path.push(points.east[id]!, points.north[id]!);
    return { ...item, path, nodes: ids.map(id => nodeOf(id, grade)) };
  });
}
