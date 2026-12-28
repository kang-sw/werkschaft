import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { cellAt, codeAt, hasGround, heightBelow, heightBetween, makeCells, needsGather, needsSun, slopeAcross, slopeAhead, todoOf, viewHeights } from './land-light-cells.ts';
import type { HeightView, LightCells } from './land-light-cells.ts';
import { readLandLightFixture } from './land-light-fixture.ts';
import { packLevel, prepareLandLight } from './land-light-prepare.ts';
import type { PreparedLandLight } from './land-light-prepare.ts';
import { localSun, shadeSun, shadeSunLevels } from './land-light-sun.ts';
import type { LandLightGrid, LandLightInput, Levels } from './land-light-types.ts';

const f = Math.fround, noData = -32768, levels = [0, 1, 2, 3] as const, flatEarth = 1e12;

const read = (name: string) => readFileSync(new URL(`fixtures/${name}`, import.meta.url), 'utf8');
const fixture = () => readLandLightFixture(read('land-light.json'), read('land-light-t9ab.json'));
const made = (input: LandLightInput, use?: readonly [Uint8Array, Uint8Array]) => {
  const prepared = prepareLandLight(input);
  if (use) prepared.use.forEach((part, i) => part.set(use[i]!));
  return { prepared, cells: makeCells(prepared) };
};

type Shape = readonly [width: number, height: number, spacing: number, u0: number, v0: number];
const grid = ([width, height, spacing, u0, v0]: Shape, sample: (u: number, v: number, i: number, j: number) => number): LandLightGrid => ({
  width, height, spacing, u0, v0, noData,
  samples: Float32Array.from({ length: width * height }, (_, k) => { const i = k % width, j = Math.floor(k / width); return sample(u0 + (i + 0.5) * spacing, v0 + (j + 0.5) * spacing, i, j); }),
});
const place = (shapes: Levels<Shape>, sample: (u: number, v: number, i: number, j: number) => number, rest: Partial<LandLightInput> = {}): LandLightInput =>
  ({ grids: shapes.map(shape => grid(shape, sample)) as unknown as Levels<LandLightGrid>, eyeY: 100, snowy: 1e9, curve: flatEarth, yaw: 0, sun: [0, 1, 0], ...rest });
const hills = (u: number, v: number) => 160 * Math.sin(u / 310) * Math.cos(v / 270) + 60 * Math.sin((u + 2 * v) / 90) + 7 * Math.sin(u / 13 + v / 17);

/** The native method written down step by step, with none of the short cuts of the port. */
type Plain = { nx: number; ny: number; dx: number; u0: number; v0: number };
const at = (g: Plain, i: number, j: number): [number, number] => [f(g.u0 + f(f(i + 0.5) * g.dx)), f(g.v0 + f(f(j + 0.5) * g.dx))];
const inside = (g: Plain, u: number, v: number) => u > f(g.u0 + g.dx) && v > f(g.v0 + g.dx) && u < f(g.u0 + f(f(g.nx - 1) * g.dx)) && v < f(g.v0 + f(f(g.ny - 1) * g.dx));
const nearest = (g: Plain, u: number, v: number) => Math.floor(f(f(v - g.v0) / g.dx)) * g.nx + Math.floor(f(f(u - g.u0) / g.dx));
const clamp = (x: number, low: number, high: number) => Math.min(Math.max(x, low), high);
const hypot = (a: number, b: number) => f(Math.sqrt(a * a + b * b));
function reference(prepared: PreparedLandLight, use: readonly [Uint8Array, Uint8Array], { su, sv, sy }: { su: number; sv: number; sy: number }) {
  const grids: Plain[] = prepared.heights.map(({ nx, ny, dx, u0, v0 }) => ({ nx, ny, dx, u0, v0 }));
  const heights = levels.map(l => Float32Array.from(packLevelCopy(prepared, l), code => code / 8 - prepared.offset / 8));
  const light = grids.map(g => ({ ...g, nx: g.nx / 2, ny: g.ny / 2, dx: 2 * g.dx }));
  const between = (l: number, u: number, v: number) => {
    const g = grids[l]!, h = heights[l]!, x = clamp(f(f(f(u - g.u0) / g.dx) - 0.5), 0, f(g.nx - f(1.001))), y = clamp(f(f(f(v - g.v0) / g.dx) - 0.5), 0, f(g.ny - f(1.001)));
    const i = Math.floor(x), j = Math.floor(y), k = j * g.nx + i, fx = f(x - i), fy = f(y - j);
    const a = f(f(h[k]! * f(1 - fx)) + f(h[k + 1]! * fx)), b = f(f(h[k + g.nx]! * f(1 - fx)) + f(h[k + g.nx + 1]! * fx));
    return f(a + f(f(b - a) * fy));
  };
  const slope = (l: number, x: number, y: number): [number, number] => {
    const g = grids[l]!, h = (i: number, j: number) => heights[l]![clamp(2 * y + j, 0, g.ny - 1) * g.nx + clamp(2 * x + i, 0, g.nx - 1)]!, d = f(6 * g.dx);
    return [f(f(f(f(h(2, 0) + h(2, 1)) - h(-1, 0)) - h(-1, 1)) / d), f(f(f(f(h(0, 2) + h(1, 2)) - h(0, -1)) - h(1, -1)) / d)];
  };
  const full = (l: number, u: number, v: number) => l < 4 && inside(grids[l]!, u, v) && use[l - 2]![nearest(grids[l]!, u, v)] === 255;
  const todo = light.map((c, l) => Uint8Array.from({ length: c.nx * c.ny }, (_, k) => {
    const x = k % c.nx, y = Math.floor(k / c.nx), [u, v] = at(c, x, y), r = hypot(u, v), g = grids[l]!;
    const angle = r < 900 || f(Math.atan2(Math.abs(u), f(v + 700))) <= f(1.3963);
    const rim = (e: Plain) => Math.min(f(u - e.u0), f(v - e.v0), f(f(e.u0 + f(e.nx * e.dx)) - u), f(f(e.v0 + f(e.ny * e.dx)) - v));
    const around = () => [0, 1, 2, 3].some(b => [0, 1, 2, 3].some(a => use[l - 2]![Math.min(Math.max(2 * y + b - 1, 0), g.ny - 1) * g.nx + Math.min(Math.max(2 * x + a - 1, 0), g.nx - 1)]! > 0));
    if (!(l === 0 ? angle && r < 18800 && rim(light[1]!) < 400 : l === 1 ? angle : around())) return 0;
    const d = f(1.5 * c.dx);
    return l > 0 && [[0, 0], [d, d], [-d, d], [d, -d], [-d, -d]].every(([a, b]) => full(l + 1, f(u + a!), f(v + b!))) ? 1 : 3;
  }));
  const across = Math.max(hypot(su, sv), f(1e-4));
  const sun = light.map((c, l) => {
    const out = new Float32Array(c.nx * c.ny), dx = grids[l]!.dx;
    for (let k = 0; k < out.length; k++) {
      const x = k % c.nx, y = Math.floor(k / c.nx), [u, v] = at(c, x, y);
      if (((x | y) & 1) !== 0 && (todo[l]![k]! & 1) === 0) continue;
      const [p, q] = slope(l, x, y), length = f(Math.sqrt(f(f(1 + f(p * p)) + f(q * q))));
      if (!(f(f(f(f(-p * su) - f(q * sv)) + sy) / length) > -0.5)) continue;
      const start = f(between(l, u, v) + f(f(f(0.35) * dx) * f(1 + f(hypot(p, q) * 0.5))));
      let seen = 1, d = f(dx * f(1.2));
      while (f(start + f(f(d * sy) / across)) < prepared.top) {
        const a = f(u + f(f(su / across) * d)), b = f(v + f(f(sv / across) * d));
        let m = l;
        while (m > 0 && !inside(grids[m]!, a, b)) m--;
        if (!inside(grids[m]!, a, b)) break;
        const clear = f(f(start + f(f(d * sy) / across)) - between(m, a, b));
        seen = Math.min(seen, f(0.5 + f(clear / f(f(d * f(0.03)) + f(f(0.6) * dx)))));
        if (seen <= 0) break;
        d = f(d + Math.max(f(dx * f(0.8)), f(d * f(0.012)), f(clear * 0.25)));
      }
      const t = clamp(seen, 0, 1);
      out[k] = f(f(t * t) * f(3 - f(2 * t)));
    }
    const sides = (i: number, n: number): [number, number] => [i & ~1, i % 2 === 1 && i + 1 < n ? i + 1 : i & ~1];
    for (let y = 0; y < c.ny; y++) for (let x = 0; x < c.nx; x++) {
      if (((x | y) & 1) === 0 || (todo[l]![y * c.nx + x]! & 1) !== 0) continue;
      const [p, q] = sides(x, c.nx), [n, s] = sides(y, c.ny), value = (i: number, j: number) => out[j * c.nx + i]!;
      out[y * c.nx + x] = y % 2 === 0 ? f(f(value(p, y) + value(q, y)) * 0.5) : f(f(f(f(value(p, n) + value(q, n)) + value(p, s)) + value(q, s)) * 0.25);
    }
    return out;
  });
  return { todo, sun };
}
/** Codes read one by one, so that the arena stays as it is. */
const packLevelCopy = (prepared: PreparedLandLight, l: 0 | 1 | 2 | 3) => { const view = viewHeights(prepared.heights[l]); return Float64Array.from({ length: view.nx * view.ny }, (_, k) => codeAt(view, k % view.nx, Math.floor(k / view.nx))); };
const todos = (cells: Levels<LightCells>) => cells.map(own => Uint8Array.from({ length: own.nx * own.ny }, (_, k) => todoOf(own, k)));

test('the sun on the small terrain is that of the native reference', t => {
  const { input, use, expected } = fixture(), { prepared, cells } = made(input, use), plain = reference(prepared, use, localSun(input));
  assert.deepEqual(todos(cells), plain.todo);
  const { sun, stats } = shadeSun(input, prepared, cells);
  let compared = 0, differing = 0, most = 0;
  for (const l of levels) {
    assert.deepEqual(sun[l], plain.sun[l], `level ${l}`);
    sun[l].forEach((value, k) => {
      if ((todoOf(cells[l], k) & needsSun) === 0) return;
      const off = Math.abs(Math.floor(f(f(value * 255) + 0.5)) - expected[l][5 * k + 4]!);
      compared++;
      if (off > 0) differing++;
      most = Math.max(most, off);
    });
  }
  t.diagnostic(`${differing} of ${compared} sun bytes differ from the native ones, by at most ${most}; ${stats.walked} walks`);
  assert.ok(compared > 0);
  assert.equal(differing, 0);
});

const equal: Levels<Shape> = [[90, 64, 24, -1080, -400], [90, 64, 8, -360, -130], [90, 64, 4, -180, -60], [90, 64, 2, -90, -30]];
// Finer levels that stick out of the coarser ones, spacings that are no power of two, odd counts of light cells.
const crooked: Levels<Shape> = [[70, 54, 37.3, -1300.7, -900.1], [66, 50, 21.7, -1500.3, -300.9], [62, 58, 9.1, -100.1, -500.7], [98, 46, 3.3, 20.9, -170.3]];
const wide: Levels<Shape> = [[120, 70, 320, -19200, -9000], [90, 64, 90, -4050, -1700], [90, 64, 30, -1350, -600], [90, 64, 10, -450, -200]];
const suns: readonly (readonly [number, number, number])[] = [[-0.53457, 0.69466, -0.48133], [0.73, 0.12, 0.2], [0, 0.3, -1], [1, 0.2, 0], [0, 1, 0], [-0.4, -0.1, 0.9], [-1, 0, 0.3]];
/** Weights with full, partial and unused areas and single cells between them. */
const patches = (prepared: PreparedLandLight) => [2, 3].map(l => {
  const { nx, ny } = prepared.heights[l as 2 | 3];
  return Uint8Array.from({ length: nx * ny }, (_, k) => { const i = k % nx, j = Math.floor(k / nx); return (i * 7 + j * 13) % 211 === 0 ? 1 : i < nx * 0.6 && j > ny * 0.2 ? 255 : i < nx * 0.7 ? 90 : 0; });
}) as unknown as [Uint8Array, Uint8Array];

/** The least arena that preparation gives a place of the real size: sun, then bounce and codes of the largest level. */
function tight(prepared: PreparedLandLight): PreparedLandLight {
  const counts = prepared.heights.map(({ nx, ny }) => nx * ny);
  return { ...prepared, storage: { ...prepared.storage, arena: new ArrayBuffer(counts.reduce((a, b) => a + b) + 5 * Math.max(...counts)) } };
}

for (const [name, shapes] of [['equal sizes', equal], ['crooked grids', crooked], ['a wide place', wide]] as const) test(`mask and sun equal the plain form bit for bit: ${name}`, () => {
  // A high sun throws no shadow on these hills, a low one does on every level.
  let walks = 0;
  const soft = [0, 0, 0, 0];
  for (const [i, sun] of suns.entries()) {
    const input = place(shapes, hills, { sun, yaw: i * 0.9 }), prepared = prepareLandLight(input), use = patches(prepared);
    prepared.use.forEach((part, n) => part.set(use[n]!));
    const cells = makeCells(prepared), plain = reference(prepared, use, localSun(input));
    assert.deepEqual(todos(cells), plain.todo);
    const shaded = shadeSun(input, tight(prepared), cells);
    levels.forEach(l => assert.deepEqual(shaded.sun[l], plain.sun[l], `sun ${sun}, level ${l}`));
    shaded.sun.forEach((part, l) => part.forEach(value => { if (value > 0 && value < 1) soft[l]!++; }));
    walks += shaded.stats.walked;
  }
  assert.ok(walks > 0 && soft.every(count => count > 0), `soft edges per level: ${soft}`);
});

test('a product with the inverse rounds like the division', () => {
  let state = 1;
  const word = () => { state = Math.imul(state ^ state >>> 15, 0x2c1b3c6d) + 0x6d2b79f5 | 0; return state >>> 0; };
  const bits = new Uint32Array(1), value = new Float32Array(bits.buffer);
  const next = (exponents: number) => { bits[0] = (word() & 0x807fffff | 127 - exponents / 2 + word() % exponents << 23) >>> 0; return value[0]!; };
  for (let n = 0; n < 200000; n++) {
    const a = next(40), b = next(20);
    if (f(a * (1 / b)) !== f(a / b)) assert.fail(`${a} / ${b}`);
  }
});

test('two parts with their own room give the same sun, with packed heights or without', () => {
  const { input, use } = fixture(), { prepared, cells } = made(input, use), sun = localSun(input);
  const packed = prepared.heights.map((heights, l) => { const { codes, valid } = packLevel(prepared, l); return viewHeights(heights, codes.slice(), valid.slice()); });
  const bare = prepared.heights.map(heights => viewHeights(heights)), whole = shadeSun(input, prepared, cells).sun.map(part => part.slice());
  const room = () => cells.map(({ nx, ny }) => new Float32Array(nx * ny));
  for (const views of [packed, bare]) {
    const near = room(), far = room();
    shadeSunLevels(views, cells, sun, prepared.top, [undefined, undefined, near[2], near[3]], 2, 3);
    // The other part needs neither the fine levels nor the grids of the caller.
    const alone = views.slice(0, 2).map(view => view.codes ? { ...view, heights: { ...view.heights, samples: new Float32Array(0) } } : view);
    shadeSunLevels(alone, cells.slice(0, 2), sun, prepared.top, far.slice(0, 2), 0, 1);
    assert.deepEqual([far[0], far[1], near[2], near[3]], whole);
  }
  assert.throws(() => shadeSunLevels(bare, cells, sun, prepared.top, room().slice(0, 3), 2, 3), /level 3 lacks/);
});

test('the sun stays inside the arena, and packing goes on after it', () => {
  const { input, use } = fixture(), { prepared, cells } = made(input, use), { sun, direction } = shadeSun(input, prepared, cells);
  const ranges = sun.map(part => { assert.equal(part.buffer, prepared.storage.arena); return [part.byteOffset, part.byteOffset + part.byteLength] as const; });
  assert.ok(ranges[3]![1] <= ranges[2]![0] && ranges[2]![1] <= ranges[1]![0] && ranges[1]![1] <= ranges[0]![0]);
  assert.ok(ranges[0]![1] <= prepared.storage.bounce.byteOffset);
  const before = sun.map(part => part.slice());
  for (const l of levels) packLevel(prepared, l);
  prepared.storage.bounce.fill(5);
  assert.deepEqual(sun, before);
  assert.ok(Math.abs(Math.hypot(direction.su, direction.sv, direction.sy) - 1) < 1e-6);
});

// Four equal grids of 24 by 24 heights with the sun low in the west (-u).
const square: Shape = [24, 24, 8, -96, -96], squares: Levels<Shape> = [square, square, square, square], west = [-1, 0.2, 0] as const;
const lay = (sample: (l: number, i: number, j: number) => number, hole = noData, sun: LandLightInput['sun'] = west) => {
  const input = place(squares, () => 0, { sun });
  input.grids.forEach((g, l) => { (g as { noData: number }).noData = hole; g.samples.forEach((_, k) => { g.samples[k] = sample(l, k % 24, Math.floor(k / 24)); }); });
  const { prepared, cells } = made(input, [new Uint8Array(576).fill(255), new Uint8Array(576).fill(255)]);
  return { input, prepared, cells, views: prepared.heights.map(heights => viewHeights(heights)) as HeightView[] };
};
const sunOf = (laid: ReturnType<typeof lay>) => shadeSun(laid.input, laid.prepared, laid.cells).sun.map(part => part.slice());

test('a cell with a gap in its own ground has no light, and the level it hid shows', () => {
  // Heights (9, 8) of level 3 are in light cell (4, 4).
  const whole = lay(() => 0), holed = lay((l, i, j) => l === 3 && i === 9 && j === 8 ? noData : 0), k = 4 * 12 + 4;
  assert.equal(todoOf(whole.cells[3], k), needsSun | needsGather);
  assert.equal(todoOf(holed.cells[3], k), 0);
  assert.equal(hasGround(holed.views[3]!, 4, 4), false);
  assert.equal(todoOf(whole.cells[2], k), needsSun);
  assert.equal(todoOf(holed.cells[2], k), needsSun | needsGather);
  const sun = sunOf(holed);
  assert.ok(Number.isNaN(sun[3]![k]!));
  sun.forEach((part, l) => part.forEach((value, n) => assert.equal(value, l === 3 && n === k ? NaN : 1)));
});

test('a missing sample casts no shadow, whatever its value, and a coarser level casts it instead', () => {
  const wall = (i: number) => i === 4 || i === 5, at = 6 * 12 + 4, west4 = (l: number, i: number, hidden: (l: number) => boolean, hole: number) => wall(i) && hidden(l) ? hole : wall(i) && l < 3 ? 40 : 0;
  const open = sunOf(lay(() => 0)), solid = sunOf(lay((_l, i) => wall(i) ? 40 : 0));
  assert.equal(open[3]![at], 1);
  assert.equal(solid[3]![at], 0);
  for (const hole of [noData, 9999, 40]) {
    // Unknown on level 3 only: levels 0 to 2 still know the wall.
    assert.equal(sunOf(lay((l, i) => wall(i) ? l === 3 ? hole : 40.5 : 0, hole))[3]![at], 0, `${hole}`);
    // Unknown on level 3 and 2: level 1 knows it.
    assert.equal(sunOf(lay((l, i) => wall(i) ? l > 1 ? hole : 40.5 : 0, hole))[3]![at], 0, `${hole}`);
    // Unknown everywhere: nothing there.
    assert.equal(sunOf(lay((_l, i) => wall(i) ? hole : 0, hole))[3]![at], 1, `${hole}`);
  }
  // The coarser heights are used as they are, not the hole.
  const { views } = lay((l, i) => west4(l, i, level => level === 3, noData));
  assert.ok(Number.isNaN(heightBetween(views[3]!, -56, 0)));
  assert.equal(heightBelow(views, 3, -56, 0), 40);
  assert.ok(Number.isNaN(heightBelow(views, 3, 1000, 0)));
});

test('a missing sample beside a cell counts like the rim, as the height of the cell next to it', () => {
  // Ground that rises by 1 m a sample along u and 2 m along v.
  const { views } = lay((l, i, j) => l === 3 && i === 10 && j === 8 ? noData : i + 2 * j), [, , whole, holed] = views as [HeightView, HeightView, HeightView, HeightView];
  assert.equal(slopeAcross(whole, 4, 4), 1 / 8);
  assert.equal(slopeAhead(whole, 4, 4), 2 / 8);
  assert.equal(slopeAcross(holed, 4, 4), f(5 / 48)); // 10 of the row above is there, 9 stands in for the missing 10.
  assert.equal(slopeAhead(holed, 4, 4), 2 / 8);
  assert.equal(slopeAcross(whole, 11, 4), f(4 / 48));
  assert.equal(slopeAcross(whole, 0, 4), f(4 / 48));
});

test('zero, negative and lowest heights are ground beside a gap', () => {
  const heights = [0, -12.5, -3000], { prepared, views } = lay((_l, i, j) => j === 0 && i === 7 ? noData : heights[i % 3]!);
  const { codes } = packLevel(prepared, 3), packed = viewHeights(prepared.heights[3], codes);
  for (const view of [views[3]!, packed]) {
    assert.deepEqual([0, 1, 2, 7].map(i => codeAt(view, i, 0)), [24000, 23900, 0, -1]);
    assert.equal(hasGround(view, 1, 0), true);
    assert.equal(hasGround(view, 3, 0), false);
    assert.equal(cellAt(view, -96 + 8 * 7.5, -92), 7);
  }
  // Ground at the lowest code still carries light in the packed walk.
  assert.ok(sunOf(lay((_l, i, j) => j === 0 && i === 7 ? noData : -3000))[3]!.every((value, k) => k === 3 ? Number.isNaN(value) : value === 1));
});

test('a source without shaded neighbours takes the known ones, or its own walk', () => {
  // Nothing is used, so on level 3 only even columns and rows are walked. The shadow of the wall ends in light cell 6.
  const run = (holes: readonly (readonly [number, number])[]) => {
    const laid = lay((_l, i, j) => holes.some(([x, y]) => i >> 1 === x && j >> 1 === y) ? noData : i === 4 || i === 5 ? 15 : 0);
    laid.prepared.use.forEach(part => part.fill(0));
    const cells = makeCells(laid.prepared);
    assert.ok(todos(cells)[3]!.every(bits => bits === 0));
    return shadeSun(laid.input, laid.prepared, cells).sun[3].slice();
  };
  const whole = run([]), value = (part: Float32Array, x: number, y: number) => part[y * 12 + x]!;
  assert.equal(value(whole, 7, 4), f(f(value(whole, 6, 4) + value(whole, 8, 4)) * 0.5));
  assert.notEqual(value(whole, 6, 4), value(whole, 8, 4));
  assert.equal(value(run([[6, 4]]), 7, 4), value(whole, 8, 4));
  assert.ok(Number.isNaN(value(run([[6, 4]]), 6, 4)));
  const alone = value(run([[6, 4], [8, 4]]), 7, 4);
  assert.ok(alone >= 0 && alone <= 1);
});

test('a sun or view that makes no sense is refused', () => {
  const good = { sun: [0.1, 0.5, 0.2] as const, yaw: 0, snowy: 1e9 };
  assert.doesNotThrow(() => localSun(good));
  for (const [bad, why] of [
    [{ ...good, yaw: NaN }, /yaw/], [{ ...good, yaw: Infinity }, /yaw/], [{ ...good, snowy: NaN }, /snow line/], [{ ...good, snowy: Infinity }, /snow line/],
    [{ ...good, sun: [0, 0, 0] as const }, /length/], [{ ...good, sun: [NaN, 1, 0] as const }, /length/], [{ ...good, sun: [1, Infinity, 0] as const }, /length/], [{ ...good, sun: [1e30, 1, 0] as const }, /length/],
  ] as const) assert.throws(() => localSun(bad), (error: Error) => error instanceof RangeError && why.test(error.message));
  // Straight up and not of length 1.
  const up = localSun({ ...good, sun: [0, 3, 0] });
  assert.equal(up.sy, 1);
  assert.ok(Math.abs(up.su) < 1e-7 && Math.abs(up.sv) < 1e-7);
});
