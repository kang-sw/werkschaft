import type { Outline, Path } from './place.ts';
import { services } from './tiles.ts';

// Mapbox Vector Tile 2.1, layer version 2. Lengths and counts are checked
// against the bytes that are left before anything is read or allocated.
// Text and values are only decoded for the layers and tags asked for.

// The densest of 342 sampled tiles held 15 layers, 4,214 features, 83 keys and
// 2,133 values in a layer, 69,140 points and about 14,000 parts.
export const tileLimits = {
  bytes: services.limits.expandedBytes,
  layers: 64,
  features: 65_536,
  keys: 1024,
  values: 65_536,
  text: 4096,
  points: 500_000,
  parts: 100_000,
  extent: 65_536,
} as const;

export type Tags = Record<string, string | number | boolean>;

/** Geometry in fractions of the tile, right and down, up to one tile outside it. */
export type Feature =
  | { type: 'point'; tags: Tags; points: Path }
  | { type: 'line'; tags: Tags; lines: Path[] }
  | { type: 'area'; tags: Tags; areas: Outline[] };

type Count = { features: number; points: number; parts: number };
type Layer = {
  body: Cursor;
  extent: number;
  // Per key: the tag to keep it under, if asked for.
  keys: (string | undefined)[];
  // Start and end of each value, and those decoded so far.
  spans: number[];
  values: Tags[string][];
};

/**
 * Passes each feature of the asked layers to visit, in the order of the tile.
 * wanted maps a layer to the tags to keep. Throws on bytes that are no tile,
 * are cut short or break a rule in an asked layer. A cut exactly between two
 * layers leaves a valid tile, so only the transport can notice that.
 */
export function readTile(bytes: Uint8Array, wanted: ReadonlyMap<string, readonly string[]>, visit: (layer: string, feature: Feature) => void): void {
  if (bytes.length === 0) fail('empty');
  if (bytes.length > tileLimits.bytes) fail('too large');
  const tile = new Cursor(bytes, 0, bytes.length), names = new Set<string>(), count = { features: 0, points: 0, parts: 0 };
  while (tile.more()) {
    if (tile.field() !== 3) {
      tile.skip();
      continue;
    }
    const body = tile.block(), name = layerName(body);
    if (names.has(name)) fail('a layer appears twice');
    names.add(name);
    if (names.size > tileLimits.layers) fail('too many layers');
    const tags = wanted.get(name);
    if (tags) readFeatures(readTables(body, tags), count, feature => visit(name, feature));
  }
  if (names.size === 0) fail('no layers');
}

/** Walks the whole layer, so its framing is checked even if it is not used. */
function layerName(body: Cursor): string {
  const layer = body.copy();
  let name: string | undefined, version = 1;
  while (layer.more()) {
    const field = layer.field();
    if (field === 1) name = layer.block().text();
    else if (field === 15) version = layer.word();
    else layer.skip();
  }
  if (!name) fail('a layer has no name');
  if (version !== 2) fail('layer version is not supported');
  return name;
}

/** Keys, values and extent follow the features in a tile, so they come first here. */
function readTables(body: Cursor, tags: readonly string[]): Layer {
  const layer = body.copy(), keys: Layer['keys'] = [], spans: number[] = [];
  let extent = 4096;
  while (layer.more()) {
    const field = layer.field();
    if (field === 3) {
      if (keys.length === tileLimits.keys) fail('too many keys');
      const key = layer.block().text();
      keys.push(tags.includes(key) ? key : undefined);
    } else if (field === 4) {
      if (spans.length === tileLimits.values * 2) fail('too many values');
      const value = layer.block();
      spans.push(value.at, value.end);
    } else if (field === 5) extent = layer.word();
    else layer.skip();
  }
  if (extent < 1 || extent > tileLimits.extent) fail('extent is out of range');
  return { body, extent, keys, spans, values: [] };
}

function readFeatures(layer: Layer, count: Count, visit: (feature: Feature) => void): void {
  const body = layer.body.copy();
  while (body.more()) {
    if (body.field() !== 2) {
      body.skip();
      continue;
    }
    if (++count.features > tileLimits.features) fail('too many features');
    const feature = body.block();
    let type = 0, tags: Cursor | undefined, geometry: Cursor | undefined;
    while (feature.more()) {
      const field = feature.field();
      if (field === 2 && !tags) tags = feature.block();
      else if (field === 3) type = feature.word();
      else if (field === 4 && !geometry) geometry = feature.block();
      else if (field === 2 || field === 4) fail('a feature repeats a field');
      else feature.skip(); // Also the id, which can take all 64 bits.
    }
    const kept = readTags(layer, tags);
    if (!geometry) fail('a feature has no geometry');
    if (type === 1) visit({ type: 'point', tags: kept, points: readPoints(geometry, layer.extent, count) });
    else if (type === 2) visit({ type: 'line', tags: kept, lines: readLines(geometry, layer.extent, count) });
    else if (type === 3) visit({ type: 'area', tags: kept, areas: readAreas(geometry, layer.extent, count) });
    // The format allows an unknown type, which has no meaning to a reader.
  }
}

function readTags(layer: Layer, tags: Cursor | undefined): Tags {
  const kept: Tags = {}, { keys, spans, values } = layer;
  while (tags?.more()) {
    const key = tags.word(), value = tags.word();
    if (key >= keys.length || value * 2 >= spans.length) fail('a tag is not in the tables');
    const name = keys[key];
    if (name !== undefined) kept[name] = values[value] ??= new Cursor(layer.body.bytes, spans[value * 2]!, spans[value * 2 + 1]!).value();
  }
  return kept;
}

/** Follows the pen of one feature. Commands: 1 moves, 2 draws, 7 closes. */
class Pen {
  readonly body: Cursor;
  readonly extent: number;
  readonly count: Count;
  x = 0;
  y = 0;

  constructor(body: Cursor, extent: number, count: Count) {
    this.body = body;
    this.extent = extent;
    this.count = count;
    if (!body.more()) fail('a feature has no geometry');
  }

  /** Reads the asked command and returns how often it runs. */
  command(id: number, least: number, most = Infinity): number {
    const word = this.body.word(), times = word >>> 3;
    if ((word & 7) !== id || times < least || times > most) fail('geometry commands are out of order');
    // Each step takes two bytes or more.
    if (id !== 7 && times * 2 > this.body.end - this.body.at) fail('cut short');
    return times;
  }

  step(): void {
    if (++this.count.points > tileLimits.points) fail('too many points');
    const { body, extent } = this, right = body.word(), down = body.word();
    this.x += (right >>> 1) ^ -(right & 1);
    this.y += (down >>> 1) ^ -(down & 1);
    if (this.x < -extent || this.x > extent * 2 || this.y < -extent || this.y > extent * 2) fail('a point is out of range');
  }

  /** One part from its move to its last draw, without points that repeat. */
  path(least: number): Path {
    if (++this.count.parts > tileLimits.parts) fail('too many parts');
    this.command(1, 1, 1);
    this.step();
    const path = [this.x, this.y];
    for (let left = this.command(2, least); left > 0; left--) {
      this.step();
      if (this.x !== path[path.length - 2] || this.y !== path[path.length - 1]) path.push(this.x, this.y);
    }
    return path;
  }
}

function readPoints(body: Cursor, extent: number, count: Count): Path {
  const pen = new Pen(body, extent, count), points: Path = [];
  for (let left = pen.command(1, 1); left > 0; left--) {
    pen.step();
    points.push(pen.x, pen.y);
  }
  if (body.more()) fail('geometry commands are out of order');
  return scale(points, extent);
}

function readLines(body: Cursor, extent: number, count: Count): Path[] {
  const pen = new Pen(body, extent, count), lines: Path[] = [];
  while (body.more()) {
    const line = pen.path(1);
    if (line.length > 2) lines.push(scale(line, extent));
  }
  return lines;
}

/**
 * A ring that runs clockwise on the screen starts an area, the others are holes
 * of the area before them. A ring without area covers nothing and is left out.
 * It could be of either sort, so no hole can follow it.
 */
function readAreas(body: Cursor, extent: number, count: Count): Outline[] {
  const pen = new Pen(body, extent, count), areas: Outline[] = [];
  let holes: Path[] | undefined;
  while (body.more()) {
    const ring = pen.path(2);
    pen.command(7, 1, 1);
    if (ring[0] !== ring[ring.length - 2] || ring[1] !== ring[ring.length - 1]) ring.push(ring[0]!, ring[1]!);
    const turn = twiceArea(ring);
    if (turn > 0) areas.push({ outer: scale(ring, extent), holes: holes = [] });
    else if (turn === 0) holes = undefined;
    else if (holes) holes.push(scale(ring, extent));
    else fail('a hole has no area around it');
  }
  return areas;
}

function twiceArea(ring: Path): number {
  const x = ring[0]!, y = ring[1]!;
  let sum = 0;
  for (let i = 2; i < ring.length - 2; i += 2) sum += (ring[i]! - x) * (ring[i + 3]! - y) - (ring[i + 2]! - x) * (ring[i + 1]! - y);
  return sum;
}

function scale(path: Path, extent: number): Path {
  for (let i = 0; i < path.length; i++) path[i] = path[i]! / extent;
  return path;
}

/** Reads protobuf fields from a part of the bytes and never past its end. */
class Cursor {
  readonly bytes: Uint8Array;
  at: number;
  readonly end: number;
  private wire = 0;
  // The last long integer, as two unsigned halves.
  private low = 0;
  private high = 0;

  constructor(bytes: Uint8Array, at: number, end: number) {
    this.bytes = bytes;
    this.at = at;
    this.end = end;
  }

  copy(): Cursor {
    return new Cursor(this.bytes, this.at, this.end);
  }

  more(): boolean {
    return this.at < this.end;
  }

  /** Number of the next field. Its content must be read or skipped next. */
  field(): number {
    const key = this.varint(), number = key >>> 3;
    this.wire = key & 7;
    if (number === 0) fail('field number is 0');
    return number;
  }

  skip(): void {
    if (this.wire === 0) this.long();
    else if (this.wire === 1) this.take(8);
    else if (this.wire === 2) this.take(this.varint());
    else if (this.wire === 5) this.take(4);
    else fail('field type is not supported');
  }

  /** Content of a field that holds bytes. */
  block(): Cursor {
    this.expect(2);
    const at = this.take(this.varint());
    return new Cursor(this.bytes, at, this.at);
  }

  /** The whole part as text. */
  text(): string {
    if (this.end - this.at > tileLimits.text) fail('text is too long');
    try {
      return utf8.decode(this.bytes.subarray(this.at, this.end));
    } catch {
      return fail('text is not UTF-8');
    }
  }

  /** A field, or an entry of a packed list, of at most 32 bits. */
  word(): number {
    this.expect(0);
    return this.varint();
  }

  /** The one typed value in this part. Integers past 2^53 are rounded. */
  value(): Tags[string] {
    let value: Tags[string] | undefined;
    while (this.more()) {
      const field = this.field();
      if (field === 1) value = this.block().text();
      else if (field === 2) value = this.float(5, 4);
      else if (field === 3) value = this.float(1, 8);
      else if (field >= 4 && field <= 7) {
        this.expect(0);
        this.long();
        const { low, high } = this;
        if (field === 4) value = (high | 0) * 2 ** 32 + low;
        else if (field === 5) value = high * 2 ** 32 + low;
        else if (field === 6) value = low & 1 ? -((high * 2 ** 32 + low + 1) / 2) : (high * 2 ** 32 + low) / 2;
        else value = low !== 0 || high !== 0;
      } else this.skip();
    }
    return value ?? fail('a value is empty');
  }

  private expect(wire: number): void {
    if (this.wire !== wire) fail('a field has the wrong type');
  }

  private take(length: number): number {
    const at = this.at;
    if (length > this.end - at) fail('cut short');
    this.at += length;
    return at;
  }

  private float(wire: number, size: 4 | 8): number {
    this.expect(wire);
    const data = new DataView(this.bytes.buffer, this.bytes.byteOffset + this.take(size), size);
    return size === 4 ? data.getFloat32(0, true) : data.getFloat64(0, true);
  }

  private varint(): number {
    // Most are one byte long.
    if (this.at < this.end && this.bytes[this.at]! < 128) return this.bytes[this.at++]!;
    this.long();
    if (this.high !== 0) fail('a number is too large');
    return this.low;
  }

  private long(): void {
    let low = 0, high = 0;
    for (let i = 0; i < 10; i++) {
      const byte = this.bytes[this.take(1)]!, bits = byte & 127;
      if (i < 4) low |= bits << i * 7;
      else if (i === 4) {
        low |= bits << 28;
        high = bits >>> 4;
      } else high |= bits << i * 7 - 32;
      if (byte > 127) continue;
      if (i === 9 && byte > 1) break;
      this.low = low >>> 0;
      this.high = high >>> 0;
      return;
    }
    fail('a number is longer than 64 bits');
  }
}

const utf8 = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true });

function fail(message: string): never {
  throw new Error(`map tile: ${message}`);
}
