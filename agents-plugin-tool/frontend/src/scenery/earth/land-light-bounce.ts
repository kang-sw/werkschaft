import { centre } from './land-light-heights.ts';
import { heightBetween, needsSun, slopeAcross, slopeAhead, todoOf } from './land-light-cells.ts';
import type { HeightView, LightCells } from './land-light-cells.ts';
import type { LocalSun } from './land-light-sun.ts';

// The light that sunlit ground throws back, as red, green and blue per light
// cell. One level is worked out whole. Of the others only the cells that a walk
// hits are, and a small cache keeps the last of them. Rounds to float32 at each
// step of the reference.
const f = Math.fround;
const grass = Float32Array.of(0.075, 0.092, 0.045), rock = Float32Array.of(0.21, 0.19, 0.165), snow = Float32Array.of(0.7, 0.74, 0.8);
const toRock = rock.map((value, c) => value - grass[c]!);
/** Bytes of the tables that this module keeps. */
export const sourceTableBytes = grass.byteLength + rock.byteLength + snow.byteLength + toRock.byteLength;
const steepFrom = f(0.6), steepSpan = f(1 - steepFrom), snowBand = 150, slideOff = f(0.7);

/** Smooth step from 0 at `from` to 1 at `from + span`. */
export function smooth(from: number, span: number, x: number): number {
  const t = Math.min(Math.max(f(f(x - from) / span), 0), 1);
  return f(f(t * t) * f(3 - 2 * t));
}

/** What the sources are made of, by level. A view with codes is read faster and gives the same light. */
export type SunlitGround = {
  readonly views: readonly HeightView[];
  readonly cells: readonly LightCells[];
  readonly sun: readonly Float32Array[]; // Of shadeSun(): NaN without ground.
  readonly direction: LocalSun;
  readonly snowFrom: number;
  readonly snowSpan: number;
};

export function sunlitGround(views: readonly HeightView[], cells: readonly LightCells[], sun: readonly Float32Array[], direction: LocalSun, snowy: number): SunlitGround {
  const snowFrom = f(f(snowy) - snowBand);
  return { views, cells, sun, direction, snowFrom, snowSpan: f(f(f(snowy) + snowBand) - snowFrom) };
}

/** The light of a cell from its own ground and sun. */
function ownSource(ground: SunlitGround, l: number, x: number, y: number, out: Float32Array, at: number): void {
  const view = ground.views[l]!, { nx, dx, u0, v0 } = ground.cells[l]!, { su, sv, sy } = ground.direction, sunlight = ground.sun[l]![y * nx + x]!;
  let light = 0;
  // Neither a shaded cell nor one without ground, where the sun is NaN, is a source.
  if (sunlight > 0) {
    const p = slopeAcross(view, x, y), q = slopeAhead(view, x, y), length = f(Math.sqrt(f(f(1 + f(p * p)) + f(q * q))));
    light = f(Math.max(f(f(f(f(-p * su) - f(q * sv)) + sy) / length), 0) * sunlight);
    if (light > 0) {
      const steep = smooth(steepFrom, steepSpan, f(Math.sqrt(p * p + q * q)));
      const white = f(smooth(ground.snowFrom, ground.snowSpan, heightBetween(view, centre(u0, dx, x), centre(v0, dx, y))) * f(1 - f(slideOff * steep)));
      for (let c = 0; c < 3; c++) {
        const bare = f(grass[c]! + f(toRock[c]! * steep));
        out[at + c] = f(f(bare + f(f(snow[c]! - bare) * white)) * light);
      }
      return;
    }
  }
  out[at] = out[at + 1] = out[at + 2] = 0;
}

/** Cells whose sun was walked. The others took the mean of those at even column and row. */
const isWalked = (cells: LightCells, x: number, y: number, k: number): boolean => ((x | y) & 1) === 0 || (todoOf(cells, k) & needsSun) !== 0;

/**
 * The sources of a whole level, three values per cell. A cell between the walked
 * ones takes the mean of their light, not the light of its own slope under
 * their mean sun. Like for the sun, a neighbour without ground does not count.
 */
export function levelSources(ground: SunlitGround, l: number, out: Float32Array): void {
  const cells = ground.cells[l]!, { nx, ny } = cells, { gaps } = ground.views[l]!, sun = ground.sun[l]!;
  for (let y = 0, k = 0; y < ny; y++) for (let x = 0; x < nx; x++, k++) if (isWalked(cells, x, y, k)) ownSource(ground, l, x, y, out, 3 * k);
  for (let y = 0; y < ny; y++) {
    const odd = y & 1, row = y * nx, above = row - odd * nx, below = odd && y + 1 < ny ? row + nx : above;
    for (let x = 1 - odd; x < nx; x += 2 - odd) {
      const k = row + x, at = 3 * k;
      if (isWalked(cells, x, y, k)) continue;
      const p = x & ~1, q = x & 1 && x + 1 < nx ? x + 1 : p, a = above + p, b = above + q, c = below + p, d = below + q;
      if (gaps) {
        if (Number.isNaN(sun[k])) { out[at] = out[at + 1] = out[at + 2] = 0; continue; }
        const ha = Number.isNaN(sun[a]) ? 0 : 1, hb = Number.isNaN(sun[b]) ? 0 : 1, hc = Number.isNaN(sun[c]) ? 0 : 1, hd = Number.isNaN(sun[d]) ? 0 : 1;
        const known = ha + hb + (odd ? hc + hd : 0);
        if (known === 0) { ownSource(ground, l, x, y, out, at); continue; }
        // Without ground the source is 0 and adds nothing.
        for (let n = 0; n < 3; n++) out[at + n] = (odd ? f(f(f(out[3 * a + n]! + out[3 * b + n]!) + out[3 * c + n]!) + out[3 * d + n]!) : f(out[3 * a + n]! + out[3 * b + n]!)) / known;
      } else if (odd) for (let n = 0; n < 3; n++) out[at + n] = f(f(f(out[3 * a + n]! + out[3 * b + n]!) + out[3 * c + n]!) + out[3 * d + n]!) * 0.25;
      else for (let n = 0; n < 3; n++) out[at + n] = f(out[3 * a + n]! + out[3 * b + n]!) * 0.5;
    }
  }
}

/** Single sources of any level, 16 bytes each. A cell has one slot, so a newer one there replaces it. */
export type SourceCache = {
  readonly ground: SunlitGround;
  readonly light: Float32Array; // Three values per slot.
  readonly keys: Uint32Array; // 0 for an empty slot.
  readonly firstKey: readonly number[]; // By level, so that no two cells share a key.
  readonly mask: number;
  readonly shift: number;
  rebuilt: number; // Sources worked out so far.
};

export function sourceCache(ground: SunlitGround, entries: number): SourceCache {
  if (!Number.isInteger(entries) || entries < 1 || entries > 2 ** 24 || (entries & entries - 1) !== 0) throw new RangeError('land light: the number of kept sources is not a power of two up to 2^24');
  let next = 1;
  const firstKey = ground.cells.map(({ nx, ny }) => { const first = next; next += nx * ny; return first; });
  return { ground, light: new Float32Array(3 * entries), keys: new Uint32Array(entries), firstKey, mask: entries - 1, shift: Math.clz32(entries - 1) & 31, rebuilt: 0 };
}

/** Where in `light` the source of cell k of level l is. Good until the next call. */
export function sourceAt(cache: SourceCache, l: number, k: number): number {
  const key = cache.firstKey[l]! + k, slot = Math.imul(key, 0x9e3779b1) >>> cache.shift & cache.mask;
  if (cache.keys[slot] !== key) rebuild(cache, l, k, key, slot);
  return 3 * slot;
}

function rebuild(cache: SourceCache, l: number, k: number, key: number, slot: number): void {
  const { ground, light, keys } = cache, cells = ground.cells[l]!, sun = ground.sun[l]!, { nx, ny } = cells, x = k % nx, y = (k - x) / nx;
  let red = 0, green = 0, blue = 0, known = 0;
  cache.rebuilt++;
  // A mean of 0 has no light in it.
  if (sun[k]! > 0 && !isWalked(cells, x, y, k)) {
    const p = x & ~1, q = x & 1 && x + 1 < nx ? x + 1 : p, above = y & ~1, below = y & 1 && y + 1 < ny ? y + 1 : above, count = y & 1 ? 4 : 2;
    for (let n = 0; n < count; n++) {
      const beside = (n < 2 ? above : below) * nx + (n & 1 ? q : p);
      if (Number.isNaN(sun[beside])) continue;
      // Its slot may be the one asked for. The key is written last, so that is no harm.
      const at = sourceAt(cache, l, beside);
      red = f(red + light[at]!);
      green = f(green + light[at + 1]!);
      blue = f(blue + light[at + 2]!);
      known++;
    }
  }
  if (known === 0) ownSource(ground, l, x, y, light, 3 * slot);
  else {
    light[3 * slot] = red / known;
    light[3 * slot + 1] = green / known;
    light[3 * slot + 2] = blue / known;
  }
  keys[slot] = key;
}
