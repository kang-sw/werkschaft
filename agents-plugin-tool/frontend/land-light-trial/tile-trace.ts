// Counts the ground tiles that workers of the land light would fetch if each did a band of rows and had no grid
// of its own. A diagnosis by hand, run by tile-trace.mjs, which bundles this file three times: once as it is for the
// reference without a split, once with calls of `landTiles` put into the loops of land-light-{cells,sun,gather}.ts,
// and once more with a queue that gathers direction by direction (tile-direction.ts).
// No solver is copied here, only the order of the blocks and a pool of tiles.
import { levelSources } from '../src/scenery/earth/land-light-bounce.ts';
import { makeCells, needsGather, needsSun, viewHeights } from '../src/scenery/earth/land-light-cells.ts';
import type { HeightView, LightCells } from '../src/scenery/earth/land-light-cells.ts';
import { anchorRow, betweenRow, channels, openLevel, startGather, walkOf } from '../src/scenery/earth/land-light-gather.ts';
import type { AnchorRow, GatherCounts } from '../src/scenery/earth/land-light-gather.ts';
import { heightCode, packHeights } from '../src/scenery/earth/land-light-heights.ts';
import type { LandLightHeights } from '../src/scenery/earth/land-light-heights.ts';
import { prepareLandLight } from '../src/scenery/earth/land-light-prepare.ts';
import type { PreparedLandLight } from '../src/scenery/earth/land-light-prepare.ts';
import { shadeSun, shadeSunLevels } from '../src/scenery/earth/land-light-sun.ts';
import type { ShadedSun } from '../src/scenery/earth/land-light-sun.ts';
import type { LandLightInput, Levels } from '../src/scenery/earth/land-light-types.ts';
import { batchReceivers, nextDirection, receiverBytes, ReceiverQueue } from './tile-direction.ts';

const f = Math.fround;
/** Light cells of a tile, without and with the rim of two cells, and the same in heights. */
const core = 64, rim = 2, side = core + 2 * rim, heightCore = 2 * core, heightRim = 2 * rim, heightSide = 2 * side;
// Bytes of a payload: heights, one valid bit per height, two work bits per light cell and, to gather, its sun.
const validAt = 2 * heightSide ** 2, flagsAt = validAt + heightSide ** 2 / 8, sunAt = flagsAt + side ** 2 / 4;
export const payloadBytes = { sun: sunAt, gather: sunAt + 4 * side ** 2 } as const;
export const slotBytes = 65536, capacities = [24, 48, 64, 96, 130] as const;
const cacheEntries = 32768;
/** Rows of light cells in a strip of the counts by the row of the cell that is worked on. */
export const stripRows = 16;

export type Phase = keyof typeof payloadBytes;
/** Half-open rows of light cells, the first one even. */
export type Band = readonly [from: number, to: number];
type Window = { readonly x0: number; readonly x1: number; readonly y0: number; readonly y1: number; readonly by: number };
const nowhere: Window = { x0: 0, x1: 0, y0: 0, y1: 0, by: 1 };
const flagsOf = (cells: LightCells, k: number): number => cells.todo[k >>> 2]! >>> 2 * (k & 3) & 3;
const zeros = (): number[] => [0, 0, 0, 0];

/** The tiles a worker really holds, for the small cuts. Every read has to lie in the tile of the last sample there. */
class TilePool {
  readonly reads = { heights: 0, heightsInRim: 0, validBits: 0, validBitsInRim: 0, missing: 0, flags: 0, flagsInRim: 0, sun: 0, sunInRim: 0 };
  fetched = 0;
  bytes = 0;
  readonly views: HeightView[];
  readonly cells: LightCells[];
  readonly sun: Float32Array[];
  private readonly slots: ArrayBuffer;
  private readonly half: Uint16Array;
  private readonly words: Uint32Array;
  private readonly floats: Float32Array;
  private readonly held: Int32Array;
  private readonly order = new Map<number, number>(); // Tile to slot, the last used at the end.
  private readonly current = [0, 1, 2, 3].map(() => ({ id: -1, slot: 0, x: 0, y: 0 }));
  private readonly job: Job;
  private readonly phase: Phase;
  private readonly capacity: number;

  constructor(job: Job, phase: Phase, capacity: number) {
    this.job = job;
    this.phase = phase;
    this.capacity = capacity;
    this.slots = new ArrayBuffer(capacity * slotBytes);
    this.half = new Uint16Array(this.slots);
    this.words = new Uint32Array(this.slots);
    this.floats = new Float32Array(this.slots);
    this.held = new Int32Array(capacity).fill(-1);
    const refuse = <T extends object>(what: string): T => new Proxy({} as T, { get: () => { throw new Error(`a helper read ${what} of the caller`); } });
    const indexed = <T extends object>(read: (k: number) => number): T => new Proxy({} as T, { get: (_, key) => {
      const k = Number(key);
      if (!Number.isInteger(k)) throw new Error(`a helper asked for ${String(key)}`);
      return read(k);
    } });
    this.views = job.prepared.heights.map((heights, l) => viewHeights(
      { ...heights, samples: refuse('samples'), water: refuse('water'), acrossSquared: refuse('squares'), aheadSquared: refuse('squares') },
      indexed<Uint16Array>(k => this.height(l, k)), refuse('valid')));
    this.cells = job.cells.map(cells => ({ ...cells, todo: refuse<Uint8Array>('work bits') }));
    this.sun = job.cells.map((_, l) => indexed<Float32Array>(k => this.sunOf(l, k)));
  }

  /** Makes a tile the one that is read on its level. Fetches it into the slot used longest ago if it is not held. */
  open(id: number, level: number, x: number, y: number): void {
    let slot = this.order.get(id);
    if (slot === undefined) {
      slot = this.order.size;
      if (slot === this.capacity) {
        const [oldest, itsSlot] = this.order.entries().next().value!;
        this.order.delete(oldest);
        slot = itsSlot;
      }
      const payload = this.serve(level, x, y), room = new Uint8Array(this.slots, slot * slotBytes, slotBytes);
      room.fill(0xa5);
      room.set(new Uint8Array(payload));
      this.held[slot] = id;
      this.fetched++;
      this.bytes += payload.byteLength;
    } else this.order.delete(id);
    this.order.set(id, slot);
    Object.assign(this.current[level]!, { id, slot, x, y });
  }

  /** What the primary answers from the grid of the caller, the work bits and the finished sun. */
  private serve(level: number, tileX: number, tileY: number): ArrayBuffer {
    const { prepared, cells, shaded } = this.job, heights = prepared.heights[level]!, own = cells[level]!, sun = shaded.sun[level]!;
    const payload = new ArrayBuffer(payloadBytes[this.phase]), codes = new Uint16Array(payload, 0, heightSide ** 2), valid = new Uint32Array(payload, validAt, heightSide ** 2 / 32);
    const flags = new Uint8Array(payload, flagsAt, side ** 2 / 4), light = this.phase === 'gather' ? new Float32Array(payload, sunAt).fill(NaN) : null;
    for (let j = 0, n = 0; j < heightSide; j++) for (let i = 0; i < heightSide; i++, n++) {
      const x = heightCore * tileX - heightRim + i, y = heightCore * tileY - heightRim + j;
      const code = x < 0 || y < 0 || x >= heights.nx || y >= heights.ny ? -1 : heightCode(heights, x, y);
      if (code < 0) continue;
      codes[n] = code;
      valid[n >>> 5]! |= 1 << (n & 31);
    }
    for (let j = 0, n = 0; j < side; j++) for (let i = 0; i < side; i++, n++) {
      const x = core * tileX - rim + i, y = core * tileY - rim + j, k = y * own.nx + x;
      if (x < 0 || y < 0 || x >= own.nx || y >= own.ny) continue;
      flags[n >>> 2]! |= flagsOf(own, k) << 2 * (n & 3);
      if (light) light[n] = sun[k]!;
    }
    return payload;
  }

  /** Place in the tile of a value of the level, by its index in the whole grid. */
  private find(level: number, k: number, nx: number, scale: 1 | 2): { slot: number; n: number; inRim: boolean } {
    const { id, slot, x, y } = this.current[level]!, column = k % nx, wide = scale * side, edge = scale * rim;
    const i = column - scale * core * x + edge, j = (k - column) / nx - scale * core * y + edge;
    if (id < 0 || this.held[slot] !== id) throw new Error(`level ${level}: the tile of the last sample is gone`);
    if (!(i >= 0 && j >= 0 && i < wide && j < wide)) throw new Error(`level ${level}: value ${k} lies ${i}, ${j} in tile ${x}, ${y}, outside its rim`);
    return { slot, n: j * wide + i, inRim: Math.min(i, j) < edge || Math.max(i, j) >= wide - edge };
  }
  private height(level: number, k: number): number {
    const { slot, n, inRim } = this.find(level, k, this.job.prepared.heights[level]!.nx, 2);
    this.reads.heights++;
    if (inRim) this.reads.heightsInRim++;
    return this.half[slot * slotBytes / 2 + n]!;
  }
  isMissing(view: HeightView, k: number): boolean {
    const { slot, n, inRim } = this.find(this.views.indexOf(view), k, view.nx, 2), missing = (this.words[(slot * slotBytes + validAt) / 4 + (n >>> 5)]! >>> (n & 31) & 1) === 0;
    this.reads.validBits++;
    if (inRim) this.reads.validBitsInRim++;
    if (missing) this.reads.missing++;
    return missing;
  }
  flags(cells: LightCells, k: number): number {
    const { slot, n, inRim } = this.find(this.cells.indexOf(cells), k, cells.nx, 1), word = this.words[(slot * slotBytes + flagsAt) / 4 + (n >>> 4)]!;
    this.reads.flags++;
    if (inRim) this.reads.flagsInRim++;
    return word >>> 2 * (n & 15) & 3;
  }
  private sunOf(level: number, k: number): number {
    if (this.phase !== 'gather') throw new Error('the sun was read before it was there');
    const { slot, n, inRim } = this.find(level, k, this.job.cells[level]!.nx, 1);
    this.reads.sun++;
    if (inRim) this.reads.sunInRim++;
    return this.floats[(slot * slotBytes + sunAt) / 4 + n]!;
  }
}

/**
 * What the changed loops call. A list of tiles, the last used first, tells for each use how many other tiles were
 * used since the last use of the same one. With fewer than the slots of a pool it is still held, so one run counts
 * all sizes at once.
 */
class LandTiles {
  pool: TilePool | null = null;
  queue: ReceiverQueue | null = null; // Only in the bundle that gathers direction by direction.
  readonly nextDirection = nextDirection;
  shade = nowhere; // Cells of shadeCells() and anchorRow().
  fill = nowhere; // Cells of fillBetween() and betweenRow().
  extra = false; // In the row past the band.
  strip = 0; // Of the cell in work.
  watch: ((where: string, isNew: boolean) => void) | null = null; // Looks at the memory of the process. Ends it if that is too much.
  homeX = 0; // The tile of the block in work.
  homeY = 0;
  // By level in work, then by level of the sample.
  steps = [zeros(), zeros(), zeros(), zeros()];
  fallbacks = [zeros(), zeros(), zeros(), zeros()];
  extraSteps = zeros();
  homes = zeros();
  switches = zeros();
  touched = zeros();
  cold = zeros();
  depths: Uint32Array[] = [];
  private stripSteps: number[][] = [];
  private stripTiles: Uint8Array[] = []; // By level in work: strip after strip, 1 for each tile used.
  private reached = new Set<number>(); // Strips by level in work that the watch was told of.
  private phase: Phase = 'sun';
  private level = 0;
  private last = -1;
  private size = 0;
  private grids: readonly LightCells[] = [];
  private firstTile: number[] = [];
  private columns: number[] = [];
  private recent = new Int32Array(0);
  private lastLevel = new Int8Array(0);

  start(phase: Phase, grids: readonly LightCells[], pool: TilePool | null): void {
    let tiles = 0;
    this.phase = phase;
    this.reached.clear();
    this.pool = pool;
    this.grids = grids;
    this.columns = grids.map(({ nx }) => Math.ceil(nx / core));
    this.firstTile = grids.map(({ ny }, l) => { const first = tiles; tiles += this.columns[l]! * Math.ceil(ny / core); return first; });
    this.recent = new Int32Array(tiles);
    this.lastLevel = new Int8Array(tiles).fill(-1);
    this.depths = grids.map(() => new Uint32Array(tiles));
    const strips = Math.ceil(Math.max(...grids.map(({ ny }) => ny)) / stripRows);
    this.stripSteps = grids.map(() => new Array<number>(strips).fill(0));
    this.stripTiles = grids.map(() => new Uint8Array(strips * tiles));
    this.steps = grids.map(zeros);
    this.fallbacks = grids.map(zeros);
    [this.extraSteps, this.homes, this.switches, this.touched, this.cold] = [zeros(), zeros(), zeros(), zeros(), zeros()];
    this.size = 0;
  }
  startLevel(level: number): void { this.level = level; this.last = -1; this.strip = -1; }
  /** At each change of the strip, and in the queue before each direction of a batch. */
  look(): void {
    const { phase, level, strip, reached } = this, key = strip * 4 + level, isNew = !reached.has(key);
    if (isNew) reached.add(key);
    this.watch?.(`${phase} level ${level} rows ${strip * stripRows}-${(strip + 1) * stripRows}`, isNew);
  }

  /** A cell of the block in work begins, in row y. */
  home(y: number): void {
    const strip = Math.floor(y / stripRows);
    if (strip !== this.strip) { this.strip = strip; this.look(); }
    this.homes[this.level]!++;
    this.use(this.level, this.homeX, this.homeY);
  }
  /** A walk reads the ground at a point of level m. */
  step(m: number, u: number, v: number): void {
    this.steps[this.level]![m]!++;
    this.stripSteps[this.level]![this.strip]!++;
    if (this.extra) this.extraSteps[this.level]!++;
    this.useAt(m, u, v);
  }
  /** A level before is asked because a height was missing. */
  fallback(m: number, u: number, v: number): void {
    this.fallbacks[this.level]![m]!++;
    this.stripSteps[this.level]![this.strip]!++;
    if (this.extra) this.extraSteps[this.level]!++;
    this.useAt(m, u, v);
  }
  /** By level in work, then by strip: steps, different tiles, and those of them that the strip before used too. */
  strips(): { steps: number[][]; tiles: number[][]; tilesSharedWithStripBefore: number[][] } {
    const count = this.recent.length, of = (pick: (tiles: Uint8Array, at: number) => number) => this.stripTiles.map((tiles, l) => this.stripSteps[l]!.map((_, strip) => {
      let sum = 0;
      for (let id = 0; id < count; id++) sum += pick(tiles, strip * count + id);
      return sum;
    }));
    return { steps: this.stripSteps, tiles: of((tiles, at) => tiles[at]!), tilesSharedWithStripBefore: of((tiles, at) => at < count ? 0 : tiles[at]! & tiles[at - count]!) };
  }
  /** Tiles that a pool of so many slots did not hold, by level in work. */
  misses(slots: number): number[] { return this.cold.map((cold, l) => this.depths[l]!.reduce((sum, count, depth) => depth >= slots ? sum + count : sum, cold)); }

  /** The tile that step() will use at a point, without a use of it. */
  tileAt(m: number, u: number, v: number): number { return this.idOf(m, this.columnAt(m, u), this.rowAt(m, v)); }

  /** The tile is that of the light cell around the point, as in cellAt(). */
  private columnAt(m: number, u: number): number { const { u0, perMetre } = this.grids[m]!; return (f(f(u - u0) * perMetre) | 0) >> 6; }
  private rowAt(m: number, v: number): number { const { v0, perMetre } = this.grids[m]!; return (f(f(v - v0) * perMetre) | 0) >> 6; }
  private idOf(m: number, x: number, y: number): number { return this.firstTile[m]! + y * this.columns[m]! + x; }
  private useAt(m: number, u: number, v: number): void { this.use(m, this.columnAt(m, u), this.rowAt(m, v)); }
  private use(m: number, x: number, y: number): void {
    const id = this.idOf(m, x, y);
    this.stripTiles[this.level]![this.strip * this.recent.length + id] = 1;
    if (id !== this.last) { this.last = id; this.note(id); }
    if (this.pool !== null) this.pool.open(id, m, x, y);
  }
  private note(id: number): void {
    const { recent, level, size } = this;
    let depth = 0;
    while (depth < size && recent[depth] !== id) depth++;
    if (depth === size) { this.cold[level]!++; this.size++; } else this.depths[level]![depth]!++;
    for (let n = depth; n > 0; n--) recent[n] = recent[n - 1]!;
    recent[0] = id;
    this.switches[level]!++;
    if (this.lastLevel[id] !== level) { this.lastLevel[id] = level; this.touched[level]!++; }
  }
}
export const landTiles = new LandTiles();

/** Only in the bundle whose trace() pauses. */
export function gatherByDirection(): { batchReceivers: number; receiverBytes: number } {
  landTiles.queue = new ReceiverQueue(landTiles);
  return { batchReceivers, receiverBytes };
}

/** A finished place without a split, as the committed code does it. */
export type Job = { readonly input: LandLightInput; readonly prepared: PreparedLandLight; readonly cells: Levels<LightCells>; readonly shaded: ShadedSun; readonly bytes: Uint8Array[] };

/** Only in the bundle without calls. The sun of all levels, then the rows of `band` on `levels`, row after row, from the grid of the caller. */
export function unsplit(input: LandLightInput, levels: readonly number[], band?: Band): Job {
  const look = (where: string) => landTiles.watch?.(where, true);
  look('before the preparation');
  const prepared = prepareLandLight(input), cells = makeCells(prepared);
  look('before the sun');
  const shaded = shadeSun(input, prepared, cells), { bounce } = prepared.storage;
  const gather = startGather(input, prepared, cells, shaded, cacheEntries), counts = { anchors: 0, fitted: 0, walked: 0 }, bytes = cells.map(({ nx, ny }) => new Uint8Array(channels * nx * ny));
  for (const l of levels) {
    openLevel(gather, l);
    levelSources(gather.ground, l, bounce);
    const walk = walkOf(gather, l, cells.map((_, m) => m === l ? bounce : null)), { ny } = cells[l]!, [from, to] = band ?? [0, ny], out = bytes[l]!;
    let [above, below] = gather.rows;
    for (let y = from; y < ny && y <= to; y += 2) {
      if (y % stripRows === 0) look(`gather level ${l} from row ${y}`);
      [above, below] = [below, above];
      anchorRow(walk, y, below, out, counts);
      if (y > from) betweenRow(walk, y - 1, above, below, out, counts);
      if (y < to) betweenRow(walk, y, below, null, out, counts);
    }
    if (to === ny && ny % 2 === 0) betweenRow(walk, ny - 1, below, null, out, counts);
  }
  return { input, prepared, cells, shaded, bytes };
}

/** One column of blocks per tile, a row of tiles after the other. The rows of the last block hold the one past the band. */
function eachBlock({ nx, ny }: LightCells, [from, to]: Band, work: (block: { shade: Window; fill: Window; extra: Window | null }) => void): void {
  const past = to < ny ? to + 1 : ny;
  for (let y = from >> 6; y * core < past; y++) for (let x = 0; x * core < nx; x++) {
    const x0 = x * core, x1 = Math.min(x0 + core, nx), y0 = Math.max(y * core, from), last = (y + 1) * core >= past;
    landTiles.homeX = x;
    landTiles.homeY = y;
    work({
      shade: { x0, x1, y0, y1: Math.min((y + 1) * core, to), by: 1 },
      // One cell back, so that all anchors around are done. The rim of the same tile has what these cells need.
      fill: { x0: Math.max(x0 - 1, 0), x1: x1 === nx ? nx : x1 - 1, y0: Math.max(y * core - 1, from), y1: last ? to : (y + 1) * core - 1, by: 1 },
      extra: last && to < ny ? { x0, x1, y0: to, y1: to + 1, by: 2 } : null,
    });
  }
}

export type PhaseCounts = {
  steps: number[]; // Ground samples of the walks by level in work, those of the extra row and of gaps included.
  extraRowSteps: number[]; // Of them on the row past the band.
  coarserSteps: number[]; // Of them on a level before the one in work.
  gapSteps: number[]; // Of them on a level before because a height was missing.
  stepsByLevelRead: number[][];
  cellVisits: number[]; // Cells looked at. Each uses the tile of its block once.
  tileSwitches: number[]; // Uses of another tile than just before.
  tilesUsed: number[]; // Different tiles, each level in work for itself.
  unique: number[]; // Of them never used before in the phase.
  misses: Record<string, number[]>; // Tiles to fetch by slots, first and repeated.
  work: Record<string, number>;
};
function countsOf(work: Record<string, number>): PhaseCounts {
  const { steps, fallbacks, extraSteps, homes, switches, touched, cold } = landTiles, all = steps.map((row, l) => row.map((count, m) => count + fallbacks[l]![m]!)), sum = (row: number[]) => row.reduce((a, b) => a + b, 0);
  return { steps: all.map(sum), extraRowSteps: extraSteps, coarserSteps: all.map((row, l) => sum(row.slice(0, l))), gapSteps: fallbacks.map(sum), stepsByLevelRead: all, cellVisits: homes, tileSwitches: switches, tilesUsed: touched, unique: cold,
    misses: Object.fromEntries(capacities.map(slots => [slots, landTiles.misses(slots)])), work };
}

/** What a worker reads: tiles, or whole packed levels with only the addresses noted. */
type Source = { readonly pool: TilePool | null; readonly views: readonly HeightView[]; readonly cells: readonly LightCells[]; readonly sun: readonly Float32Array[] };

function sunOfBand({ prepared, cells: whole, shaded }: Job, { pool, views, cells }: Source, band: Band, levels: readonly number[]): { counts: PhaseCounts; out: Float32Array[] } {
  const out = whole.map(({ nx, ny }) => new Float32Array(nx * ny));
  let walked = 0, extraWalked = 0;
  landTiles.start('sun', whole, pool);
  for (const l of levels) {
    landTiles.startLevel(l);
    const run = (shade: Window, fill: Window) => { landTiles.shade = shade; landTiles.fill = fill; return shadeSunLevels(views, cells, shaded.direction, prepared.top, out, l, l); };
    eachBlock(whole[l]!, band, ({ shade, fill, extra }) => {
      walked += run(shade, nowhere);
      if (extra) { landTiles.extra = true; extraWalked += run(extra, nowhere); landTiles.extra = false; }
      walked += run(nowhere, fill);
    });
  }
  landTiles.pool = null;
  return { counts: countsOf({ walked, extraRowWalked: extraWalked }), out };
}

function gatherOfBand({ input, prepared, cells: whole, shaded }: Job, { pool, views, cells, sun }: Source, band: Band, levels: readonly number[], entries: number): { counts: PhaseCounts; out: Uint8Array[] } {
  const out = whole.map(({ nx, ny }) => new Uint8Array(channels * nx * ny)), counts: GatherCounts = { anchors: 0, fitted: 0, walked: 0 }, extraCounts: GatherCounts = { ...counts };
  const gather = startGather(input, prepared, cells as Levels<LightCells>, { ...shaded, sun: sun as Levels<Float32Array> }, entries);
  views.forEach((view, l) => { gather.views[l] = view; });
  // Anchors of one row of blocks and the row before.
  const rows = Array.from({ length: core / 2 + 1 }, (): AnchorRow => ({ values: gather.rows[0].values.slice(), used: gather.rows[0].used.slice() })), rowOf = (y: number) => rows[(y >> 1) % rows.length]!;
  const { queue } = landTiles;
  let emptyBlocks = 0;
  landTiles.start('gather', whole, pool);
  queue?.start();
  for (const l of levels) {
    const own = whole[l]!, { nx, ny } = own, walk = walkOf(gather, l, cells.map(() => null)), into = out[l]!, [from, to] = band;
    landTiles.startLevel(l);
    eachBlock(own, band, ({ shade, fill, extra }) => {
      const end = extra ? extra.y1 : shade.y1;
      landTiles.shade = shade;
      landTiles.fill = fill;
      let needed = false;
      for (let y = fill.y0; y < end && !needed; y++) for (let x = fill.x0; x < shade.x1 && !needed; x++) needed = (flagsOf(own, y * nx + x) & needsGather) !== 0;
      if (!needed) {
        for (let y = shade.y0; y < end; y += 2) rowOf(y).used.fill(0, shade.x0 >> 1, shade.x1 + 1 >> 1);
        emptyBlocks++;
        return;
      }
      const anchors = (y: number) => {
        landTiles.extra = y === to;
        anchorRow(walk, y, rowOf(y), into, y === to ? extraCounts : counts);
        landTiles.extra = false;
      }, between = (y: number) => {
        if (y > from) betweenRow(walk, y - 1, rowOf(y - 2), rowOf(y), into, counts);
        if (y < to) betweenRow(walk, y, rowOf(y), null, into, counts);
      };
      if (queue === null) for (let y = shade.y0; y < end; y += 2) { anchors(y); between(y); }
      else {
        // The cells between need the light of the anchors around them, so all anchors of the block go first.
        for (let y = shade.y0; y < end; y += 2) anchors(y);
        queue.flush();
        for (let y = shade.y0; y < end; y += 2) between(y);
      }
      if (fill.y1 === ny && ny % 2 === 0) betweenRow(walk, ny - 1, rowOf(ny - 2), null, into, counts);
      queue?.flush();
    });
  }
  landTiles.pool = null;
  return { counts: countsOf({ ...counts, extraRowAnchors: extraCounts.anchors, emptyBlocks, sourcesRebuilt: gather.cache.rebuilt, ...queue?.counts }), out };
}

const byteOf = (sun: number): number => f(f(sun * 255) + 0.5) | 0;
/** Compares the float32 sun bit by bit and all five bytes of the cells of a band. A cell without work of its own has 0 for it. Throws after the band if anything differs. */
function compare(job: Job, l: number, [from, to]: Band, sun: Float32Array, bytes: Uint8Array) {
  const cells = job.cells[l]!, { nx } = cells, expected = job.shaded.sun[l]!, own = new Uint32Array(1), other = new Uint32Array(1), a = new Float32Array(own.buffer), b = new Float32Array(other.buffer);
  const result = { cells: 0, sunValues: 0, bytes: 0, gatheredCells: 0, sunCells: 0, nonZeroBytes: 0, differing: 0 }, byChannel = new Array<number>(channels).fill(0);
  let suns = 0, most = 0, firstDifference = '';
  for (let k = from * nx; k < to * nx; k++) {
    const flags = flagsOf(cells, k), where = `level ${l}, light cell ${k % nx}, ${Math.floor(k / nx)}`;
    a[0] = sun[k]!;
    b[0] = expected[k]!;
    if (own[0] !== other[0]) { suns++; firstDifference ||= `${where}: sun ${sun[k]} instead of ${expected[k]}`; }
    result.cells++;
    result.sunValues++;
    if (flags & needsGather) result.gatheredCells++;
    if (flags & needsSun) result.sunCells++;
    for (let c = 0; c < channels; c++) {
      const isSun = c === channels - 1, at = channels * k + c;
      const mine = isSun ? flags & needsSun ? byteOf(sun[k]!) : 0 : bytes[at]!, theirs = isSun ? flags & needsSun ? byteOf(expected[k]!) : 0 : job.bytes[l]![at]!;
      if (mine !== theirs) {
        result.differing++;
        byChannel[c]!++;
        most = Math.max(most, Math.abs(mine - theirs));
        firstDifference ||= `${where}, channel ${c}: ${mine} instead of ${theirs}`;
      }
      result.bytes++;
      if (mine > 0) result.nonZeroBytes++;
    }
  }
  if (firstDifference) throw new Error(`DIFFERENT level ${l}, rows ${from}-${to}: ${result.differing} of ${result.bytes} bytes (by channel ${byChannel.join(', ')}), at most by ${most}, and ${suns} sun values. First at ${firstDifference}`);
  return result;
}

/** Bands on both sides of row 312, the second one past the edge of a tile at row 320, on the finest level. */
export const cut = { level: 3, bands: [[304, 312], [312, 320]] as const, slots: 24, cacheEntries: 1 } as const;

/** The cut with real tiles in few slots, compared with the reference. */
export function gate(job: Job, name: string, gaps: boolean) {
  const levels = [cut.level];
  const bands = cut.bands.map(band => {
    const run = (phase: Phase) => {
      const pool = new TilePool(job, phase, cut.slots), source = { pool, views: pool.views, cells: pool.cells, sun: pool.sun };
      const done = phase === 'sun' ? sunOfBand(job, source, band, levels) : gatherOfBand(job, source, band, levels, cut.cacheEntries), { steps, extraRowSteps, coarserSteps, gapSteps, stepsByLevelRead, unique, misses, work } = done.counts;
      const counted = misses[cut.slots]![cut.level]!;
      if (pool.fetched !== counted || pool.bytes !== counted * payloadBytes[phase]) throw new Error(`the pool fetched ${pool.fetched} tiles and ${pool.bytes} bytes, but ${counted} tiles were counted`);
      const l = cut.level;
      return { out: done.out, brief: { steps: steps[l]!, extraRowSteps: extraRowSteps[l]!, coarserSteps: coarserSteps[l]!, gapSteps: gapSteps[l]!, stepsByLevelRead: stepsByLevelRead[l]!, gapStepsByLevelRead: landTiles.fallbacks[l]!, unique: unique[l]!, fetched: pool.fetched, bytes: pool.bytes, reads: pool.reads, work } };
    };
    const sun = run('sun'), gathered = run('gather');
    return { rows: band, compared: compare(job, cut.level, band, sun.out[cut.level] as Float32Array, gathered.out[cut.level] as Uint8Array), sun: sun.brief, gather: gathered.brief };
  });
  const total = (pick: (band: typeof bands[number]) => number) => bands.reduce((sum, band) => sum + pick(band), 0);
  const must = { 'gathered cells': total(b => b.compared.gatheredCells), 'extra anchors': total(b => b.gather.work['extraRowAnchors']!), 'fitted cells': total(b => b.gather.work['fitted']!), 'walked cells': total(b => b.gather.work['walked']!),
    'repeated tiles of the sun': total(b => b.sun.fetched - b.sun.unique), 'repeated tiles of the gather': total(b => b.gather.fetched - b.gather.unique), 'coarser samples of the gather': total(b => b.gather.coarserSteps),
    'heights in a rim': total(b => b.gather.reads.heightsInRim), 'sun in a rim': total(b => b.gather.reads.sunInRim), 'work bits in a rim': total(b => b.gather.reads.flagsInRim),
    ...gaps && { 'missing heights of the sun': total(b => b.sun.reads.missing), 'missing heights of the gather': total(b => b.gather.reads.missing), 'valid bits in a rim': total(b => b.gather.reads.validBitsInRim), 'gap samples of the sun': total(b => b.sun.gapSteps),
      'gap samples of the gather on level 2': total(b => b.gather.gapStepsByLevelRead[2]!), 'gap samples of the gather on level 1': total(b => b.gather.gapStepsByLevelRead[1]!) } };
  for (const [what, count] of Object.entries(must)) if (!(count > 0)) throw new Error(`${name}: the cut has no ${what}`);
  return { name, bands };
}

/** The place with holes on the edges of tiles and bands where the cut has work, on level 3 and in part on level 2 below. */
export function withGaps(job: Job): { input: LandLightInput; holes: { column: number; missing: number[] } } {
  const { input, cells } = job, own = cells[3], grids = input.grids.map(grid => ({ ...grid, samples: grid.samples.slice() }));
  let column = core, most = -1;
  for (let x = core; x < own.nx; x += core) {
    let busy = 0;
    for (let y = 304; y < 320; y++) for (let i = x - 8; i < x + 8; i++) if (flagsOf(own, y * own.nx + i) & needsGather) busy++;
    if (busy > most) { most = busy; column = x; }
  }
  const missing = zeros(), fine = grids[3]!, half = grids[2]!;
  const hole = (grid: typeof fine, l: number, x: number, y: number, wide: number) => {
    for (let j = y; j < y + wide; j++) for (let i = x; i < x + wide; i++) { grid.samples[j * grid.width + i] = grid.noData; missing[l]!++; }
  };
  // Heights: 2 * column is the edge of a tile, 624 that of the bands and 640 again that of a tile.
  for (const [x, y, wide, deep] of [[-1, 623, 3, true], [6, 630, 1, false], [-5, 617, 1, false], [-1, 639, 2, true], [11, 612, 2, false], [-14, 634, 2, true]] as const) {
    const i = 2 * column + x, k = y;
    hole(fine, 3, i, k, wide);
    if (deep) hole(half, 2, Math.floor((fine.u0 + (i + 0.5) * fine.spacing - half.u0) / half.spacing) - 1, Math.floor((fine.v0 + (k + 0.5) * fine.spacing - half.v0) / half.spacing) - 1, 4);
  }
  return { input: { ...input, grids: grids as unknown as LandLightInput['grids'] }, holes: { column, missing } };
}

/** All levels of one band, from whole packed levels, with the addresses noted. The results are compared as well. */
export function countBand(job: Job, band: Band) {
  const { prepared, cells, shaded } = job, views = prepared.heights.map((heights: LandLightHeights) => {
    const count = heights.nx * heights.ny, codes = new Uint16Array(count), valid = new Uint32Array(Math.ceil(count / 32));
    packHeights(heights, codes, valid);
    return viewHeights(heights, codes, valid);
  });
  const source: Source = { pool: null, views, cells, sun: shaded.sun };
  const sun = sunOfBand(job, source, band, [3, 2, 1, 0]), sunStrips = landTiles.strips();
  const gathered = gatherOfBand(job, source, band, [0, 1, 2, 3], cacheEntries), strips = { sun: sunStrips, gather: landTiles.strips() };
  const compared = cells.map((_, l) => compare(job, l, band, sun.out[l]!, gathered.out[l]!));
  return { rows: band, compared: { sunValues: compared.map(c => c.sunValues), bytes: compared.map(c => c.bytes), gatheredCells: compared.map(c => c.gatheredCells), differing: compared.map(c => c.differing) }, sun: sun.counts, gather: gathered.counts, strips };
}

/** How far the reference is from native bytes, for the cells with work of their own. */
export function againstNative(job: Job, native: readonly Uint8Array[]) {
  return job.cells.map((cells, l) => {
    let compared = 0, differing = 0, most = 0;
    for (let k = 0; k < cells.nx * cells.ny; k++) for (let c = 0; c < channels; c++) {
      const isSun = c === channels - 1;
      if (!(flagsOf(cells, k) & (isSun ? needsSun : needsGather))) continue;
      const off = Math.abs((isSun ? byteOf(job.shaded.sun[l]![k]!) : job.bytes[l]![channels * k + c]!) - native[l]![channels * k + c]!);
      compared++;
      if (off > 0) differing++;
      most = Math.max(most, off);
    }
    return { level: l, compared, differing, most };
  });
}
