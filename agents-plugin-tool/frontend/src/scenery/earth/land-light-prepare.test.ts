import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { heightCode, metresOf, packLevel, prepareLandLight } from './land-light-prepare.ts';
import type { PreparedLandLight } from './land-light-prepare.ts';
import type { LandLightGrid, LandLightInput, Levels } from './land-light-types.ts';

const f = Math.fround, noData = -32768, levels = [0, 1, 2, 3] as const, flatEarth = 1e12;

const grid = (width: number, height: number, spacing: number, u0: number, v0: number, sample: (u: number, v: number, k: number) => number): LandLightGrid => ({
  width, height, spacing, u0, v0, noData,
  samples: Float32Array.from({ length: width * height }, (_, k) => sample(u0 + (k % width + 0.5) * spacing, v0 + (Math.floor(k / width) + 0.5) * spacing, k)),
});
const input = (grids: Levels<LandLightGrid>, rest: Partial<LandLightInput> = {}): LandLightInput =>
  ({ grids, eyeY: 100, snowy: 1e9, curve: flatEarth, yaw: 0, sun: [0, 1, 0], ...rest });
/** Four equal small grids around the eye with the given samples. */
const small = (samples: readonly number[], rest: Partial<LandLightInput> = {}): LandLightInput => {
  const one = () => grid(4, 2, 16, -32, -16, (_u, _v, k) => samples[k % samples.length]!);
  return input([one(), one(), one(), one()], rest);
};
const isValid = (words: Uint32Array, k: number): boolean => (words[k >>> 5]! >>> (k & 31) & 1) === 1;
const usedOf = (prepared: PreparedLandLight) => prepared.use.map(use => use.slice());

test('the codes of the fixture come back from its own heights', () => {
  const file = JSON.parse(readFileSync(new URL('fixtures/land-light.json', import.meta.url), 'utf8')) as { levels: { nx: number; ny: number; dx: number; u0: number; v0: number; kept: string }[] };
  const kept = file.levels.map(({ kept }) => { const bytes = Uint8Array.from(Buffer.from(kept, 'base64')); return new Uint16Array(bytes.buffer); });
  const one = (l: number) => { const { nx, ny, dx, u0, v0 } = file.levels[l]!; return grid(nx, ny, dx, u0, v0, (_u, _v, k) => kept[l]![k]! / 8 - 3000); };
  const prepared = prepareLandLight(input([one(0), one(1), one(2), one(3)]));
  assert.equal(prepared.offset, 24000);
  assert.equal(prepared.top, Math.max(...kept.map(codes => Math.max(...codes))) / 8 - 3000);
  for (const l of levels) {
    const packed = packLevel(prepared, l);
    assert.equal(packed.missing, 0);
    assert.deepEqual(packed.codes, kept[l]);
  }
});

test('curvature lowers dry ground, and water not at all', () => {
  // The first cell centre lies 7400 m ahead: 7400 * 7400 / (2 * 7.4e6) = 3.7 m.
  const one = () => ({ ...grid(2, 2, 16, -8, 7392, () => 100), water: Uint8Array.of(0, 255, 0, 255) });
  const prepared = prepareLandLight(input([one(), one(), one(), one()], { curve: 7.4e6 }));
  const { codes } = packLevel(prepared, 0);
  assert.deepEqual([...codes].slice(0, 2).map(code => metresOf(code, prepared.offset / 8)), [96.25, 100]);
  assert.equal(prepared.top, 100);
});

test('zero and negative heights are valid, and a missing sample moves nothing', () => {
  const held = [0, -0.125, -12, noData, 7, -400, 0.0625, noData], prepared = prepareLandLight(small(held));
  assert.equal(prepared.offset, 24000);
  assert.equal(prepared.top, 7);
  const { codes, valid, missing } = packLevel(prepared, 2), base = prepared.offset / 8;
  assert.equal(missing, 2);
  held.forEach((sample, k) => {
    const code = heightCode(prepared.heights[2], k % 4, k >> 2);
    assert.equal(isValid(valid, k), sample !== noData);
    assert.equal(code, sample === noData ? -1 : codes[k]);
    if (sample !== noData) assert.equal(metresOf(code, base), Math.floor(sample * 8 + 0.5) / 8);
  });
  const empty = prepareLandLight(small([noData]));
  assert.equal(empty.top, -Infinity);
  assert.equal(packLevel(empty, 3).missing, 8);
});

test('one offset holds a place the usual one does not, and too wide a span is refused', () => {
  for (const held of [[5300, 8848.25, 700.5], [-4500, 100, -3100.5], [-3000.125, 0, 0], [-1000, 7191.875, 0]]) {
    const prepared = prepareLandLight(small([...held, noData])), base = prepared.offset / 8;
    assert.notEqual(prepared.offset, 24000);
    assert.equal(prepared.top, Math.max(...held));
    const { codes } = packLevel(prepared, 1);
    for (const k of [0, 1, 2]) {
      assert.equal(codes[k], heightCode(prepared.heights[1], k, 0));
      assert.ok(Math.abs(metresOf(codes[k]!, base) - held[k]!) <= 1 / 16);
    }
  }
  assert.throws(() => prepareLandLight(small([-1000, 7192.125])), /do not fit 16 bits/);
});

type Plain = { nx: number; ny: number; dx: number; u0: number; v0: number; h: Float32Array };
const plain = (g: LandLightGrid): Plain => ({ nx: g.width, ny: g.height, dx: g.spacing, u0: g.u0, v0: g.v0, h: g.samples });
const clamp = (x: number, low: number, high: number) => Math.min(Math.max(x, low), high);
const smooth = (a: number, b: number, x: number) => { const t = clamp(f(f(x - a) / f(b - a)), 0, 1); return f(f(t * t) * f(3 - f(2 * t))); };
const at = (g: Plain, i: number, j: number): [number, number] => [f(g.u0 + f(f(i + 0.5) * g.dx)), f(g.v0 + f(f(j + 0.5) * g.dx))];
function bilinear(g: Plain, a: Float32Array, u: number, v: number): number {
  const x = clamp(f(f(f(u - g.u0) / g.dx) - 0.5), 0, f(g.nx - f(1.001))), y = clamp(f(f(f(v - g.v0) / g.dx) - 0.5), 0, f(g.ny - f(1.001)));
  const i = Math.floor(x), j = Math.floor(y), k = j * g.nx + i, fx = f(x - i), fy = f(y - j);
  const lower = f(a[k]! + f(f(a[k + 1]! - a[k]!) * fx)), upper = f(a[k + g.nx]! + f(f(a[k + g.nx + 1]! - a[k + g.nx]!) * fx));
  return f(lower + f(f(upper - lower) * fy));
}
/** The seen map of the reference, step by step. */
function referenceSeen(g: Plain, eye: number, curve: number): Float32Array {
  const ns = 2048, nr = Math.floor(f(12800 / g.dx)), turn = f(2 * Math.PI), horizon = new Float32Array(ns * nr);
  const inside = (u: number, v: number) => u > f(g.u0 + g.dx) && v > f(g.v0 + g.dx) && u < f(g.u0 + f(f(g.nx - 1) * g.dx)) && v < f(g.v0 + f(f(g.ny - 1) * g.dx));
  const drop = (d: number) => f(f(d * d) / f(2 * f(curve)));
  for (let a = 0; a < ns; a++) {
    const p = f(f(a / ns) * turn), s = f(Math.sin(p)), c = f(Math.cos(p));
    let m = -9;
    for (let q = 0; q < nr; q++) {
      const d = f(f(q + 1) * g.dx), u = f(c * d), v = f(s * d);
      horizon[a * nr + q] = m;
      if (d > 90 && inside(u, v)) m = Math.max(m, f(f(f(f(bilinear(g, g.h, u, v) - 22.5) - drop(d)) - eye) / d));
    }
  }
  let map = new Float32Array(g.nx * g.ny).map((_, k) => {
    const [u, v] = at(g, k % g.nx, Math.floor(k / g.nx)), d = f(Math.hypot(u, v));
    let angle = f(Math.atan2(v, u));
    if (angle < 0) angle = f(angle + turn);
    const a = Math.floor(f(f(angle / turn) * ns)) % ns, q = Math.min(Math.max(Math.floor(f(d / g.dx)) - (g.dx > 20 ? 2 : 3), 0), nr - 1);
    return d < 400 || f(f(f(f(g.h[k]! + 45) - drop(d)) - eye) / Math.max(d, 1)) >= horizon[a * nr + q]! ? 1 : 0;
  });
  const pass = (n: number, blur: boolean) => {
    for (const flip of [false, true]) {
      const from = map;
      map = from.map((_, k) => {
        const i = k % g.nx, j = Math.floor(k / g.nx);
        let sum = 0;
        for (let q = -n; q <= n; q++) {
          const b = from[clamp(flip ? j + q : j, 0, g.ny - 1) * g.nx + clamp(flip ? i : i + q, 0, g.nx - 1)]!;
          sum = blur ? f(sum + f(b / (2 * n + 1))) : Math.max(sum, b);
        }
        return sum;
      });
    }
  };
  pass(Math.round(11 / (g.dx / 16)), false);
  pass(Math.ceil(3 / (g.dx / 16)), true);
  return map;
}
function referenceUse(g: Plain, near: Plain, look: Float32Array, l: 0 | 1): Uint8Array {
  return new Uint8Array(g.nx * g.ny).map((_, k) => {
    const [u, v] = at(g, k % g.nx, Math.floor(k / g.nx)), r = f(Math.hypot(u, v));
    let w = smooth(0, l === 0 ? 640 : 320, f((l === 0 ? 11000 : 8500) - r));
    if (w > 0 && r > 900) w = f(w * smooth(0, f(0.05), f(f(f(0.84) + (l === 0 ? f(0.03) : 0)) - f(Math.atan2(Math.abs(u), f(v + 700))))));
    w = f(w * smooth(0, l === 0 ? 0.5 : 1, bilinear(near, look, u, v)));
    return w > 0 ? Math.max(f(w * 255), 1) : 0;
  });
}
const hills = (scale: number, high: number) => (u: number, v: number) => high * (Math.sin(u / scale) * Math.cos(v / scale * 1.3) + 0.5 * Math.sin((u + 2 * v) / scale * 2.7));

for (const [name, near, two, three, relief] of [
  ['128 m', [180, 150, 128, -11520, -7000], [180, 150, 128, -11520, -7000], [200, 180, 96, -9600, -7680], hills(900, 160)],
  ['16 m', [170, 110, 16, -1360, -300], [220, 170, 12, -1320, -300], [300, 200, 8, -1200, -290], hills(130, 60)],
] as const) test(`the use weights are those of the reference with level 1 at ${name}`, () => {
  const of = (size: readonly [number, number, number, number, number]) => grid(...size, relief);
  const place = input([of(near), of(near), of(two), of(three)], { eyeY: 90, curve: 7.4e6 }), { use } = prepareLandLight(place);
  const first = plain(place.grids[1]), look = referenceSeen(first, 90, place.curve);
  for (const l of [0, 1] as const) {
    const expected = referenceUse(plain(place.grids[l + 2]!), first, look, l);
    for (const kind of [(w: number) => w === 0, (w: number) => w === 255, (w: number) => w > 0 && w < 255]) assert.ok(expected.some(kind), 'the place shows no such weight');
    assert.deepEqual(use[l], expected);
  }
});

test('a missing sample hides no ground, whatever its value, and has no use itself', () => {
  const near = [170, 110, 16, -1360, -300] as const, fine = [170, 110, 16, -1360, -300] as const;
  const wall = (_u: number, v: number) => Math.abs(v - 500) < 40;
  const place = (at: number, hole: number, fineHole = false) => input([
    grid(...near, () => 0),
    { ...grid(...near, (u, v) => wall(u, v) ? at : 0), noData: hole },
    { ...grid(...fine, (u, v) => fineHole && wall(u, v) ? hole : 0), noData: hole },
    { ...grid(...fine, () => 0), noData: hole },
  ], { eyeY: 20 });
  const open = usedOf(prepareLandLight(place(0, noData))), hidden = usedOf(prepareLandLight(place(300, noData)));
  assert.notDeepEqual(hidden, open);
  for (const hole of [noData, 9999, -1e30]) assert.deepEqual(usedOf(prepareLandLight(place(hole, hole))), open);
  // Compared in float32, as the samples are stored.
  assert.deepEqual(usedOf(prepareLandLight(place(9999.1, 9999.1))), open);

  const holed = place(0, noData, true), [use] = prepareLandLight(holed).use;
  use.forEach((weight, k) => assert.equal(weight, holed.grids[2].samples[k] === noData ? 0 : open[0]![k]));
});

test('levels share one storage, and packing keeps the input and the use weights', () => {
  const place = small([1, 2, 3, 4]), before = place.grids.map(g => g.samples.slice()), prepared = prepareLandLight(place), use = usedOf(prepared);
  place.grids[3].samples.fill(9);
  const first = packLevel(prepared, 0), codes = first.codes.slice(), last = packLevel(prepared, 3);
  assert.equal(last.codes.buffer, prepared.storage.arena);
  assert.equal(first.codes.buffer, last.codes.buffer);
  assert.equal(first.valid.buffer, last.valid.buffer);
  assert.notDeepEqual(last.codes, codes);
  assert.deepEqual(packLevel(prepared, 0).codes, codes);
  for (const part of prepared.storage.sun) part.fill(1);
  assert.deepEqual(usedOf(prepared), use);
  for (const l of [0, 1, 2]) assert.deepEqual(place.grids[l]!.samples, before[l]);
  assert.throws(() => packLevel(prepared, 4), RangeError);
});

test('the real size stays within its working memory, and larger grids are refused', () => {
  const samples = new Float32Array(2304 * 1248), one = (spacing: number, v0: number): LandLightGrid => ({ width: 2304, height: 1248, spacing, u0: -1152 * spacing, v0, noData, samples });
  const { storage, scratchBytes } = prepareLandLight(input([one(24, -4000), one(8, -1200), one(4, -500), one(2, -300)]));
  assert.ok(storage.arena.byteLength + storage.valid.byteLength <= scratchBytes && scratchBytes < 26 * 2 ** 20, `${scratchBytes} bytes`);
  const cells = samples.length;
  assert.deepEqual(storage.sun.map(part => part.length), Array(4).fill(cells / 4));
  assert.deepEqual([storage.bounce.length, storage.codes.length, storage.valid.length], [3 * cells / 4, cells, cells / 32]);

  const large = { ...one(8, -1200), width: 3072, samples: new Float32Array(3072 * 1248) };
  assert.throws(() => prepareLandLight(input([large, large, large, large])), /working memory/);
});

test('input that makes no sense is refused', () => {
  const good = () => small([1, 2]);
  const withGrid = (change: Partial<LandLightGrid>, l = 1): LandLightInput => { const place = good(); return { ...place, grids: place.grids.map((g, i) => i === l ? { ...g, ...change } : g) as unknown as Levels<LandLightGrid> }; };
  assert.doesNotThrow(() => prepareLandLight(good()));
  for (const [bad, why] of [
    [{ ...good(), eyeY: NaN }, /height of the eye/],
    [{ ...good(), curve: 0 }, /radius of curvature/],
    [{ ...good(), grids: good().grids.slice(1) as unknown as Levels<LandLightGrid> }, /four grids/],
    [withGrid({ width: 3 }), /even number/],
    [withGrid({ height: 0 }), /even number/],
    [withGrid({ spacing: 0 }), /spacing/],
    [withGrid({ spacing: 32 }), /coarser/],
    [withGrid({ u0: Infinity }), /not finite/],
    [withGrid({ noData: NaN }), /not finite/],
    [withGrid({ samples: new Float32Array(7) }), /7 samples/],
    [withGrid({ water: new Uint8Array(9) }), /9 water/],
    [withGrid({ samples: new Float32Array(8).fill(NaN) }, 3), /not a number/],
    [withGrid({ samples: new Float32Array(8).fill(Infinity) }, 2), /infinite/],
    [withGrid({ samples: new Float32Array(8).fill(-Infinity) }, 0), /infinite/],
  ] as const) assert.throws(() => prepareLandLight(bad), (error: Error) => error instanceof RangeError && why.test(error.message));
});
