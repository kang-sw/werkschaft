import { provisionalView } from './bearing.ts';
import { checkLook, checkPlace, checkSketch, countSamples, limits } from './check.ts';
import { checkHeights, rimOf } from './coverage.ts';
import { heightSampler } from './heights.ts';
import { joinShapes } from './join.ts';
import type { Credit, HeightGrid, Look, Place, Point, Sketch, View } from './place.ts';
import { canonical, keyOf, locate, planPlace, planSketch, sketchRadius, unasked, unique } from './plan.ts';
import { decodeShapes } from './shapes.ts';
import { decodeHeights } from './terrain.ts';
import { services } from './tiles.ts';
import type { Adapters, Fragments, MapTile, Samples, Tile, TileData, TileReader } from './tiles.ts';

/** A coarser tile stands in for a missing one from at most this many zooms up. */
const standInSteps = 3;

export type ReadOptions = {
  signal: AbortSignal;
  adapters?: Adapters;
  /** Gets the checked sketch. Nothing more is asked for until it settles. */
  onSketch?: (sketch: Sketch) => Promise<void> | void;
};

const serviceAdapters: Adapters = {
  shapes: decodeShapes,
  heights: (bytes, signal) => decodeHeights(bytes, signal),
  credits: { shapes: services.map.credit, heights: services.height.credit },
};

/**
 * Reads one look: first the sketch around the eye, then the rest of the view.
 * With and without onSketch the same tiles are asked for in the same order, so
 * the places are equal. Missing or broken data rejects and is never made up.
 * Only missing heights beyond the view are left out, so there the grids end early
 * or have gaps. Without them the outermost heights of the view also stand for the
 * half pixel up to the edge of their tile.
 * Once the signal aborts, the read rejects at once and drops what arrives late.
 */
export async function readPlace(input: Look, read: TileReader, { signal, adapters = serviceAdapters, onSketch }: ReadOptions): Promise<Place> {
  signal.throwIfAborted();
  const look = structuredClone(checkLook(input)), { generation, point } = look, eye = look.view?.eye ?? point;
  const first = planSketch(look), tiles = new Loader(read, adapters, signal);
  await tiles.load([...first.map, ...first.heights], services.limits.sketchRequests);

  const height = heightSampler(tiles.grids(eye));
  if (height(0, 0) === undefined) throw new Error('no height at the eye');
  const view = look.view ?? provisionalView(eye, height);
  if (onSketch) {
    const { roads, railways, waterLines, waterAreas } = joinShapes([], tiles.shapes(first.map), eye);
    const sketch: Sketch = {
      stage: 'sketch', version: 1, generation, point: { ...point }, view: sketchView(view), credits: tiles.credits(),
      // The caller may hand these on to another thread, so they are its own.
      grids: tiles.grids(eye).map(grid => ({ ...grid, samples: grid.samples.slice() })), roads, railways, waterLines, waterAreas,
    };
    checkSketch(sketch);
    await held(signal, () => onSketch(sketch));
  }

  const plan = planPlace(view, tiles.known, services.limits.lookRequests - tiles.spent, !look.view);
  await tiles.load([...plan.far, ...plan.heights, ...plan.near], services.limits.lookRequests, plan.near, plan.apron);
  const place = checkPlace({
    stage: 'complete', version: 1, generation, point, view: plan.view, credits: tiles.credits(),
    grids: tiles.grids(eye), ...joinShapes(tiles.shapes(plan.near), tiles.shapes(plan.far), eye),
  } satisfies Place);
  try {
    checkHeights(place.grids, place.view);
  } catch {
    // The view can end in the outer half pixel of a tile whose neighbour nobody
    // asked for. The apron covers that. Without it the rim does, or the place fails.
    place.grids.push(...rimOf(place.grids, tiles.grids(eye, plan.heights[0]!.z), place.view));
    countSamples(place.grids);
    checkHeights(place.grids, place.view);
  }
  return place;
}

/** What a sketch covers: coarse shapes and heights all round, no details. */
const sketchView = (view: View): View => ({ ...view, eye: { ...view.eye }, near: 0, nearRound: 0, far: sketchRadius, farRound: sketchRadius });

/** Asks for each tile once in a look, decodes it and keeps the result, also that a height tile is missing. */
class Loader {
  /** Canonical keys of all tiles asked for. */
  readonly known = new Set<string>();
  /** Requests so far. The first one finds the current map data. */
  spent = 1;
  private readonly read: TileReader;
  private readonly adapters: Adapters;
  private readonly signal: AbortSignal;
  private readonly maps = new Map<string, Fragments>();
  private readonly heights = new Map<string, Samples>();
  /** Keys of heights that come from a coarser tile. They never stand in for others. */
  private readonly borrowed = new Set<string>();
  private readonly ground = new Map<string, Tile>();
  private readonly origins: Record<Tile['service'], Origin[]> = { map: [], height: [] };
  private readonly count = { shapes: 0, ordinates: 0, samples: 0 };

  constructor(read: TileReader, adapters: Adapters, signal: AbortSignal) {
    this.read = read;
    this.adapters = adapters;
    this.signal = signal;
  }

  /**
   * Loads tiles without passing `most` requests in total. Coarser heights stand
   * in for missing ones, first where they are needed and then in the apron. An
   * apron tile that nothing can stand in for stays away.
   */
  async load(tiles: readonly Tile[], most: number, detailed: readonly Tile[] = [], apron: readonly Tile[] = []): Promise<void> {
    await this.request(tiles, most, new Set(detailed.map(tile => keyOf(canonical(tile)))));
    const spared = new Set(apron.map(keyOf));
    await this.fill(tiles.filter(tile => !spared.has(keyOf(tile))), most, true);
    await this.fill(apron, most, false);
  }

  /** Lets coarser heights stand in for missing ones. If none can, it throws or leaves the gap. */
  private async fill(tiles: readonly Tile[], most: number, needed: boolean): Promise<void> {
    let gaps = tiles.filter(tile => this.isMissing(tile));
    while (gaps.length > 0) {
      const open = gaps.map(gap => ({ gap, choices: this.coarser(gap) })).filter(({ gap, choices }) => {
        if (choices.length === 0 && needed) fail(`${keyOf(canonical(gap))} is missing, also up to ${standInSteps} zooms coarser`);
        return choices.length > 0;
      });
      // Gaps that nothing fetched so far can fill go first. The others only get finer heights by a request.
      const bare = open.filter(({ choices }) => !this.isKnown(choices.at(-1)!)), turn = bare.length > 0 ? bare : open, room = most - this.spent;
      const picksAt = (step: number) => turn.map(({ choices }) => choices[Math.min(step, choices.length - 1)]!);
      // With few requests left, one tile further up can stand in for several. Where
      // heights are needed, the coarsest choice has to stay within reach as well.
      const last = standInSteps - 1, reserve = needed ? unasked(picksAt(last), this.known).length : 0;
      let step = 0;
      while (step < last && unasked(picksAt(step), this.known).length + reserve > room) step++;
      let picks = picksAt(step);
      const fresh = unasked(picks, this.known);
      if (fresh.length > room) {
        if (needed) fail(`missing heights need more than ${most} requests`);
        const affordable = new Set(fresh.slice(0, room).map(keyOf));
        picks = picks.filter(tile => affordable.has(keyOf(canonical(tile))));
        if (picks.length === 0) {
          // Nothing is left to ask with, so the bare gaps stay.
          gaps = open.filter(entry => !bare.includes(entry)).map(({ gap }) => gap);
          continue;
        }
      }
      await this.request(unique(picks), most);
      const picked = new Set(picks.map(keyOf));
      for (const { gap } of turn) {
        const choices = this.coarser(gap), from = choices.at(-1);
        if (!this.isMissing(gap) || !from || !this.isKnown(from)) continue;
        // Something finer can still be asked for, unless requests were too few for it.
        if (choices.length > 1 && !picked.has(keyOf(from))) continue;
        // A coarser grid ends half a pixel inside its tile. Beside finer ones that
        // would leave a strip without heights, so each gap gets a grid of its own.
        this.keepHeights(gap, this.part(gap, from));
        this.borrowed.add(keyOf(canonical(gap)));
      }
      gaps = open.map(({ gap }) => gap).filter(gap => this.isMissing(gap));
    }
  }

  /** Tiles that can stand in for a missing one, finest first: those not asked for yet, up to the first known one with heights there. */
  private coarser(gap: Tile): Tile[] {
    const choices: Tile[] = [];
    for (let by = 1; by <= standInSteps && gap.z - by >= services.height.minZoom; by++) {
      const tile = above(gap, by), key = keyOf(canonical(tile));
      if (!this.known.has(key)) choices.push(tile);
      else if (!this.borrowed.has(key) && this.heights.has(key) && hasHeights(this.part(gap, tile))) return [...choices, tile];
    }
    return choices;
  }

  /** The heights of a known coarser tile under a gap. */
  private part(gap: Tile, from: Tile): Samples {
    return enlarge(this.heights.get(keyOf(canonical(from)))!, from, gap);
  }

  shapes(tiles: readonly Tile[]): MapTile[] {
    return tiles.map(tile => ({ z: tile.z, x: tile.x, y: tile.y, shapes: this.maps.get(keyOf(canonical(tile)))! }));
  }

  /** All heights so far around the eye, or those of one zoom. Samples lie in the middle of their pixels. */
  grids(eye: Point, z?: number): HeightGrid[] {
    return [...this.ground.values()].flatMap(tile => {
      if (z !== undefined && tile.z !== z) return [];
      const samples = this.heights.get(keyOf(canonical(tile)));
      if (!samples) return [];
      const { x, y, width } = locate(eye, tile.z), spacing = width / samples.width;
      return [{ west: (tile.x - x) * width + spacing / 2, north: (y - tile.y) * width - spacing / 2, spacing, ...samples }];
    });
  }

  credits(): Place['credits'] {
    const { shapes, heights } = this.adapters.credits;
    return { shapes: credit(shapes, this.origins.map), heights: credit(heights, this.origins.height) };
  }

  private isKnown(tile: Tile): boolean {
    return this.known.has(keyOf(canonical(tile)));
  }

  private isMissing(tile: Tile): boolean {
    return tile.service === 'height' && this.isKnown(tile) && !this.heights.has(keyOf(canonical(tile)));
  }

  private async request(tiles: readonly Tile[], most: number, detailed: ReadonlySet<string> = new Set()): Promise<void> {
    const fresh = unasked(tiles, this.known), { batchTiles } = services.limits;
    if (this.spent + fresh.length > most) fail(`more than ${most} requests`);
    for (const tile of tiles) if (tile.service === 'height') this.ground.set(keyOf(tile), tile);
    for (let i = 0; i < fresh.length; i += batchTiles) {
      const batch = fresh.slice(i, i + batchTiles);
      this.spent += batch.length;
      const replies = await held(this.signal, () => this.read(batch, this.signal));
      if (!Array.isArray(replies) || replies.length !== batch.length) fail('the reply does not match the request');
      for (let j = 0; j < batch.length; j++) {
        const tile = batch[j]!;
        try {
          await this.keep(tile, replies[j]!, detailed.has(keyOf(tile)));
        } catch (error) {
          this.signal.throwIfAborted();
          fail(`${tile.service} ${tile.z}/${tile.x}/${tile.y}: ${(error as Error).message}`);
        }
        this.known.add(keyOf(tile));
      }
    }
  }

  /** Decodes one reply and counts it before the next one is touched. */
  private async keep(tile: Tile, reply: TileData, detail: boolean): Promise<void> {
    const { bytes, empty } = reply, { count, adapters, signal } = this, isMap = tile.service === 'map';
    if (bytes === null) {
      if (isMap || empty !== undefined) fail('the tile is missing');
      return;
    }
    if (!(bytes instanceof Uint8Array)) fail('the reply holds no bytes');
    if (bytes.length > (isMap ? services.limits.expandedBytes : services.limits.tileBytes)) fail('the tile is too large');
    // Only the transport can tell an empty map from a reply that was cut off.
    if (empty === undefined ? bytes.length === 0 : empty !== true || !isMap || bytes.length > 0) fail('the reply is cut short');
    const from = origin(reply);
    if (isMap) {
      const shapes = empty ? { roads: [], railways: [], waterLines: [], waterAreas: [], land: [], buildings: [], places: [] } : adapters.shapes(bytes, detail);
      weigh(shapes, count);
      if (count.shapes > limits.shapes || count.ordinates > limits.ordinates) fail('the look holds too many shapes');
      this.maps.set(keyOf(tile), shapes);
    } else {
      const { samples, width, height, noData } = await held(signal, () => adapters.heights(bytes, signal));
      if (width !== height || samples.length !== width * height) fail('samples do not fill a square');
      // A tile of nothing but gaps is as good as none.
      if (!hasHeights({ samples, width, height, noData })) return;
      this.keepHeights(tile, { samples, width, height, noData });
    }
    this.origins[tile.service].push(from);
  }

  private keepHeights(tile: Tile, heights: Samples): void {
    this.count.samples += heights.samples.length;
    if (this.count.samples > limits.samples) fail('the look holds too many heights');
    this.heights.set(keyOf(canonical(tile)), heights);
  }
}

const hasHeights = ({ samples, noData }: Samples) => samples.some(sample => sample !== noData);

const above = ({ service, z, x, y }: Tile, by: number): Tile => ({ service, z: z - by, x: Math.floor(x / 2 ** by), y: Math.floor(y / 2 ** by) });

/** The part of a coarser tile under a finer one, straight between its samples and level beyond the outermost. */
function enlarge({ samples, width, height, noData }: Samples, from: Tile, to: Tile): Samples {
  const scale = 2 ** (from.z - to.z), out = new Float32Array(width * height);
  const place = (i: number, start: number, end: number) => Math.max(0, Math.min(width - 1, ((start + (i + 0.5) / width) * scale - end) * width - 0.5));
  for (let row = 0, at = 0; row < height; row++) {
    const y = place(row, to.y, from.y), top = Math.floor(y), down = y - top, below = Math.min(height - 1, top + 1);
    for (let column = 0; column < width; column++, at++) {
      const x = place(column, to.x, from.x), left = Math.floor(x), across = x - left, right = Math.min(width - 1, left + 1);
      const a = samples[top * width + left]!, b = samples[top * width + right]!, c = samples[below * width + left]!, d = samples[below * width + right]!;
      out[at] = a === noData || b === noData || c === noData || d === noData ? noData : (a + (b - a) * across) * (1 - down) + (c + (d - c) * across) * down;
    }
  }
  return { samples: out, width, height, noData };
}

/** Adds up shapes, holes and ordinates as the check of a place counts them. */
function weigh({ roads, railways, waterLines, waterAreas, land, buildings, places }: Fragments, count: { shapes: number; ordinates: number }): void {
  for (const lines of [roads, railways, waterLines]) for (const { path } of lines) {
    count.shapes++;
    count.ordinates += path.length;
  }
  for (const outlines of [waterAreas, land, buildings]) for (const { outer, holes } of outlines) {
    count.shapes += 1 + holes.length;
    count.ordinates += outer.length;
    for (const hole of holes) count.ordinates += hole.length;
  }
  count.shapes += places.length;
}

type Origin = { retrieved: string; time: number; date?: string };

function origin({ retrieved, date }: TileData): Origin {
  const time = Date.parse(retrieved), written = Number.isNaN(time) ? '' : new Date(time).toISOString();
  if (retrieved !== written && retrieved !== written.replace('.000Z', 'Z')) fail('the retrieval time is not a UTC time');
  if (date === undefined) return { retrieved, time };
  const day = Date.parse(date);
  if (Number.isNaN(day) || new Date(day).toISOString().slice(0, 10) !== date) fail('the date is not a day');
  return { retrieved, time, date };
}

/** The oldest tile speaks for all. A date stands only if every tile has one. */
function credit(text: string, origins: readonly Origin[]): Credit {
  const { retrieved } = origins.reduce((a, b) => b.time < a.time ? b : a), dates = origins.map(({ date }) => date);
  return { text, retrieved, ...(dates.includes(undefined) ? {} : { date: dates.sort()[0]! }) };
}

/** Waits for work, but no longer than the signal allows. A late result is dropped. */
async function held<T>(signal: AbortSignal, work: () => Promise<T> | T): Promise<T> {
  signal.throwIfAborted();
  let stop!: () => void;
  const aborted = new Promise<never>((_, reject) => signal.addEventListener('abort', stop = () => reject(signal.reason), { once: true }));
  try {
    const result = await Promise.race([work(), aborted]);
    signal.throwIfAborted();
    return result;
  } finally {
    signal.removeEventListener('abort', stop);
  }
}

function fail(message: string): never {
  throw new Error(message);
}
