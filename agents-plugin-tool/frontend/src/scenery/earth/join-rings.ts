import { round } from './join-parts.ts';
import type { Budget } from './join-parts.ts';
import type { Path } from './place.ts';

// The parts of a ring along an edge cancel out against those of the neighbour,
// and what is left closes into rings again. Edges that only one side has stay
// as they are, so that nothing opens or gets lost where two tiles disagree.

// How far apart two tiles may see the same edge of an area, in units.
const sameReach = 8;
const mixedReach = 16;
const mostTried = 256;

// Where the cover of one side of an edge line changes, and by how much.
type Change = { at: number; by: number; fixed: boolean; unit: number };
type Shared = { changes: Change[]; moved: Map<number, number> };
/** The part of a cut along one edge of its piece, which runs from low to high. */
export type Side = Shared & { upright: boolean; at: number; first: boolean; low: number; high: number };
/** An open path between two spots on edges. */
export type Chain = { path: Path; from: Side; to: Side };
/** What a piece holds of one outline that reaches its edge. */
export type Cut = { chains: Chain[]; rings: Path[]; sides: Map<string, Side> };
// A stretch of an edge that a cut covers.
type Run = { cut: number; first: boolean; from: number; to: number; unit: number };

/**
 * Sorts cuts by area. Areas of one kind can overlap, so a cut goes first with
 * the one across the edge that covers the same stretch. Where tiles divide an
 * area differently, those left over go with all that they meet.
 */
export function matchCuts<T extends Cut>(cuts: readonly T[], budget: Budget): T[][] {
  const other = cuts.map((_, i) => i);
  const find = (i: number): number => {
    while (other[i] !== i) i = other[i] = other[other[i]!]!;
    return i;
  };
  for (const runs of findRuns(cuts, budget)) {
    const pairs: [number, Run, Run][] = [], matched = new Set<Run>();
    runs.forEach((a, i) => {
      let k = i + 1;
      for (; k < runs.length && k <= i + mostTried; k++) {
        const b = runs[k]!, unit = Math.max(a.unit, b.unit), reach = unit * (Math.abs(a.unit - b.unit) < unit / 4 ? sameReach : mixedReach);
        if (b.from - a.from > unit * mixedReach) break;
        if (a.first === b.first || b.from - a.from > reach || Math.abs(a.to - b.to) > reach) continue;
        budget.work(100); // for its memory
        pairs.push([b.from - a.from + Math.abs(a.to - b.to), a, b]);
      }
      budget.work(k - i);
    });
    for (const [, a, b] of pairs.sort((a, b) => a[0] - b[0])) {
      if (matched.has(a) || matched.has(b)) continue;
      matched.add(a).add(b);
      other[find(a.cut)] = find(b.cut);
    }
    let open: Run[] = [];
    for (const run of runs) {
      if (matched.has(run)) continue;
      open = open.filter(({ to }) => to > run.from);
      const met = open.filter(({ first }) => first !== run.first);
      budget.work(open.length + 1);
      for (const { cut } of met) other[find(cut)] = find(run.cut);
      // They are one area now, so the longest stands for all.
      if (met.length > 1) open = open.filter(({ first }) => first === run.first).concat(met.reduce((a, b) => a.to > b.to ? a : b));
      open.push(run);
    }
  }
  const areas = new Map<number, T[]>();
  cuts.forEach((cut, i) => {
    const area = areas.get(find(i));
    if (area) area.push(cut); else areas.set(find(i), [cut]);
  });
  return [...areas.values()];
}

/** The runs on each edge line in order, divided at the corners of all pieces there. */
function findRuns(cuts: readonly Cut[], budget: Budget): Run[][] {
  const lines = new Map<string, { corners: Set<number>; runs: Run[] }>();
  cuts.forEach(({ sides }, cut) => {
    for (const [name, { first, low, high, changes }] of sides) {
      let line = lines.get(name), cover = 0;
      if (!line) lines.set(name, line = { corners: new Set(), runs: [] });
      line.corners.add(low).add(high);
      merge(changes).forEach(({ at, by, unit }, i, all) => {
        cover += by;
        if (cover !== 0 && i + 1 < all.length) line.runs.push({ cut, first, from: at, to: all[i + 1]!.at, unit });
      });
    }
  });
  return [...lines.values()].map(({ corners, runs }) => {
    const sorted = [...corners].sort((a, b) => a - b), out: Run[] = [];
    budget.work(sorted.length * runs.length);
    for (const run of runs) {
      let from = run.from;
      for (const at of sorted) {
        if (at <= from || at >= run.to) continue;
        out.push({ ...run, from, to: at });
        from = at;
      }
      out.push({ ...run, from });
    }
    return out.sort((a, b) => a.from - b.from);
  });
}

/** Closes the open paths of one area into rings, with the edges only one side has. */
export function sew(cuts: readonly Cut[], budget: Budget): Path[] {
  const links: Path[] = [], edges = new Map<string, { upright: boolean; at: number; first: Shared; second: Shared }>();
  for (const { sides } of cuts) {
    for (const [name, side] of sides) {
      let edge = edges.get(name);
      if (!edge) edges.set(name, edge = { upright: side.upright, at: side.at, first: { changes: [], moved: new Map() }, second: { changes: [], moved: new Map() } });
      const shared = side.first ? edge.first : edge.second;
      for (const change of side.changes) shared.changes.push(change);
      side.moved = shared.moved;
    }
  }
  for (const { upright, at, first, second } of edges.values()) {
    const a = merge(first.changes), b = merge(second.changes);
    align(a, b, first, second);
    const changes = merge([...a, ...b.map(change => ({ ...change, by: -change.by }))]);
    let cover = 0;
    for (let i = 0; i + 1 < changes.length; i++) {
      cover += changes[i]!.by;
      if (cover === 0) continue;
      const low = changes[i]!.at, high = changes[i + 1]!.at, down = upright === cover > 0;
      const [from, to] = down ? [high, low] : [low, high];
      for (let copies = Math.abs(cover); copies > 0; copies--) links.push(upright ? [at, from, at, to] : [from, at, to, at]);
    }
  }
  for (const { path, from, to } of cuts.flatMap(({ chains }) => chains)) {
    move(path, 0, from);
    move(path, path.length - 2, to);
    if (path.length > 4 || path[0] !== path[2] || path[1] !== path[3]) links.push(path);
  }
  budget.work(links.length * 8);
  const next = connect(links), done = new Uint8Array(links.length), rings = cuts.flatMap(cut => cut.rings);
  for (let i = 0; i < links.length; i++) {
    if (done[i]) continue;
    const ring: Path = [];
    for (let k = i; !done[k]; k = next[k]!) {
      done[k] = 1;
      const path = links[k]!;
      for (let j = 0; j < path.length; j += 2) if (ring[ring.length - 2] !== path[j] || ring[ring.length - 1] !== path[j + 1]) ring.push(path[j]!, path[j + 1]!);
    }
    for (const one of untangle(ring, budget)) rings.push(one);
  }
  return rings;
}

/**
 * Divides a ring wherever it meets or crosses itself, each part running the
 * same way round as before. Overlapping areas can have become one ring that
 * runs round twice, and would no longer cover what they share.
 */
function untangle(ring: Path, budget: Budget): Path[] {
  const count = ring.length / 2 - 1, added = new Map<number, [number, number, number][]>();
  const add = (side: number, along: number, east: number, north: number) => {
    const list = added.get(side);
    if (list) list.push([along, east, north]); else added.set(side, [[along, east, north]]);
  };
  const low = (i: number) => Math.min(ring[i * 2 + 1]!, ring[i * 2 + 3]!), high = (i: number) => Math.max(ring[i * 2 + 1]!, ring[i * 2 + 3]!);
  const order = Array.from({ length: Math.max(0, count) }, (_, i) => i).sort((a, b) => low(a) - low(b)), open: number[] = [];
  for (const i of order) {
    const ae = ring[i * 2]!, an = ring[i * 2 + 1]!, ue = ring[i * 2 + 2]! - ae, un = ring[i * 2 + 3]! - an, from = low(i);
    let kept = 0;
    budget.work(open.length + 1);
    for (const k of open) {
      if (high(k) < from) continue;
      open[kept++] = k;
      const ce = ring[k * 2]!, cn = ring[k * 2 + 1]!, ve = ring[k * 2 + 2]! - ce, vn = ring[k * 2 + 3]! - cn, turn = ue * vn - un * ve;
      if (turn === 0) continue;
      // Up to the end of a side but without it, so neighbours do not count.
      const t = ((ce - ae) * vn - (cn - an) * ve) / turn, s = ((ce - ae) * un - (cn - an) * ue) / turn;
      if (!(t >= 0 && t < 1 && s >= 0 && s < 1)) continue;
      const east = round(ae + ue * t), north = round(an + un * t);
      budget.keep(0, 4);
      add(i, t, east, north);
      add(k, s, east, north);
    }
    open.length = kept;
    open.push(i);
  }
  const out: Path[] = [], way: Path = [], seen = new Map<string, number>();
  const pass = (east: number, north: number) => {
    const name = `${east} ${north}`, since = seen.get(name);
    if (since === undefined) {
      seen.set(name, way.length);
      way.push(east, north);
      return;
    }
    if (since === way.length - 2) return;
    out.push([...way.slice(since), east, north]);
    for (let i = since + 2; i < way.length; i += 2) seen.delete(`${way[i]} ${way[i + 1]}`);
    way.length = since + 2;
  };
  for (let i = 0; i <= count; i++) {
    pass(ring[i * 2]!, ring[i * 2 + 1]!);
    for (const [, east, north] of added.get(i)?.sort((a, b) => a[0] - b[0]) ?? []) pass(east, north);
  }
  return out;
}

/** Sorted changes with one entry for each spot, without those that change nothing. */
function merge(changes: Change[]): Change[] {
  const out: Change[] = [];
  for (const change of changes.sort((a, b) => a.at - b.at)) {
    const last = out[out.length - 1];
    if (last?.at !== change.at) out.push({ ...change });
    else {
      last.by += change.by;
      last.fixed ||= change.fixed;
      last.unit = Math.max(last.unit, change.unit);
    }
  }
  return out.filter(change => change.by !== 0);
}

/** Moves the changes that two sides see at slightly different spots to one of them. */
function align(a: Change[], b: Change[], first: Shared, second: Shared): void {
  // Whether the next change of the same sort in the list fits better.
  const better = (list: Change[], i: number, to: Change) => {
    for (let k = i + 1; k < list.length && k < i + 4; k++) if (list[k]!.by === to.by) return Math.abs(list[k]!.at - to.at) < Math.abs(list[i]!.at - to.at);
    return false;
  };
  for (let i = 0, j = 0; i < a.length && j < b.length;) {
    const p = a[i]!, q = b[j]!, gap = Math.abs(p.at - q.at), unit = Math.max(p.unit, q.unit);
    const reach = Math.abs(p.unit - q.unit) < unit / 4 ? sameReach : mixedReach;
    if (gap > reach * unit || p.by !== q.by || p.fixed && q.fixed && gap > 0 || better(a, i, q) || better(b, j, p)) {
      // At equal spots, both steps are taken in turn.
      if (p.at < q.at || p.at === q.at && i <= j) i++; else j++;
      continue;
    }
    if (gap > 0) {
      const toA = p.fixed || !q.fixed && p.unit <= q.unit, at = toA ? p.at : q.at;
      (toA ? second : first).moved.set(toA ? q.at : p.at, at);
      (toA ? q : p).at = at;
    }
    i++;
    j++;
  }
}

function move(path: Path, end: number, { upright, moved }: Side): void {
  const i = upright ? end + 1 : end;
  path[i] = moved.get(path[i]!) ?? path[i]!;
}

/** For each path the one that goes on where it ends. As many start in a spot as end there. */
function connect(links: readonly Path[]): Int32Array {
  const next = new Int32Array(links.length), spots = new Map<string, { ends: number[]; starts: number[] }>();
  const spot = (east: number, north: number) => {
    const name = `${east} ${north}`;
    let found = spots.get(name);
    if (!found) spots.set(name, found = { ends: [], starts: [] });
    return found;
  };
  links.forEach((path, i) => {
    spot(path[0]!, path[1]!).starts.push(i);
    spot(path[path.length - 2]!, path[path.length - 1]!).ends.push(i);
  });
  for (const { ends, starts } of spots.values()) {
    // Areas that touch in a spot stay apart if each path turns to its inner side first.
    const pairs: [number, number, number][] = [];
    if (ends.length > 1 && ends.length <= 32) {
      for (const end of ends) {
        const path = links[end]!, k = path.length - 2, back = Math.atan2(path[k - 1]! - path[k + 1]!, path[k - 2]! - path[k]!);
        for (const start of starts) {
          const [e, n, toE, toN] = links[start] as [number, number, number, number], turn = Math.atan2(toN - n, toE - e) - back;
          const angle = turn < 1e-3 ? turn + Math.PI * 2 : turn;
          pairs.push([angle < 1e-3 ? angle + Math.PI * 2 : angle, end, start]);
        }
      }
      pairs.sort((a, b) => a[0] - b[0]);
    } else ends.forEach((end, i) => pairs.push([0, end, starts[i]!]));
    const used = new Set<number>(), gone = new Set<number>();
    for (const [, end, start] of pairs) {
      if (used.has(start) || gone.has(end)) continue;
      used.add(start);
      gone.add(end);
      next[end] = start;
    }
  }
  return next;
}
