import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { levelSources } from './land-light-bounce.ts';
import { makeCells, needsGather, todoOf, viewHeights } from './land-light-cells.ts';
import { readLandLightFixture } from './land-light-fixture.ts';
import { channels, gatherRows, openLevel, startGather, walkOf } from './land-light-gather.ts';
import type { GatherCounts } from './land-light-gather.ts';
import { gatherLight } from './land-light-output.ts';
import { prepareLandLight } from './land-light-prepare.ts';
import type { PreparedLandLight } from './land-light-prepare.ts';
import { shadeSun, shadeSunRows } from './land-light-sun.ts';
import { landLight, lightPrepared, workOutLandLight } from './land-light.ts';
import type { LandLightBackend, LandLightGrid, LandLightInput, LandLightResult, Levels } from './land-light.ts';

const noData = -32768, levels = [0, 1, 2, 3] as const, cacheEntries = 32768;
const read = (name: string) => readFileSync(new URL(`fixtures/${name}`, import.meta.url), 'utf8');
const fixture = () => readLandLightFixture(read('land-light.json'), read('land-light-t9ab.json'));

type Shape = readonly [width: number, height: number, spacing: number, u0: number, v0: number];
type Sample = (l: number, u: number, v: number, i: number, j: number) => number;
const place = (shapes: Levels<Shape>, sample: Sample, hole = noData): LandLightInput => ({
  grids: shapes.map(([width, height, spacing, u0, v0], l): LandLightGrid => ({
    width, height, spacing, u0, v0, noData: hole,
    samples: Float32Array.from({ length: width * height }, (_, k) => { const i = k % width, j = Math.floor(k / width); return sample(l, u0 + (i + 0.5) * spacing, v0 + (j + 0.5) * spacing, i, j); }),
    water: Uint8Array.from({ length: width * height }, (_, k) => k % 5 === 0 ? 255 : 0),
  })) as unknown as Levels<LandLightGrid>,
  eyeY: 100, snowy: 60, curve: 7.4e6, yaw: 0.4, sun: [-0.5, 0.3, -0.5],
});
const hills: Sample = (_l, u, v) => 160 * Math.sin(u / 310) * Math.cos(v / 270) + 60 * Math.sin((u + 2 * v) / 90) + 7 * Math.sin(u / 13 + v / 17);
// Unequal grids that stick out of each other. The first and last level have an odd number of rows of light cells, 27 and 33, the others 38 and 40.
const crooked: Levels<Shape> = [[70, 54, 37.3, -1300.7, -900.1], [66, 76, 21.7, -1500.3, -300.9], [62, 80, 9.1, -100.1, -500.7], [98, 66, 3.3, 20.9, -170.3]];
const square: Shape = [24, 24, 8, -96, -96], squares: Levels<Shape> = [square, square, square, square];
const patches = (prepared: PreparedLandLight) => prepared.use.forEach((use, i) => {
  const { nx } = prepared.heights[i === 0 ? 2 : 3];
  use.forEach((_, k) => { use[k] = k % nx < nx * 0.6 ? 255 : k % nx < nx * 0.7 ? 90 : 0; });
});

test('the sun bytes of the small terrain are the native ones and all others within 1 through the call', async t => {
  const { input, use, expected } = fixture();
  // The fixture brings its own use weights.
  const result = await landLight(input, async given => {
    const prepared = prepareLandLight(given);
    prepared.use.forEach((part, i) => part.set(use[i]!));
    return lightPrepared(given, prepared).result;
  });
  assert.deepEqual(result.map(part => part.length), expected.map(part => part.length));
  let most = 0, suns = 0;
  for (const l of levels) {
    const differing = [0, 0, 0, 0, 0];
    result[l].forEach((value, k) => {
      const off = Math.abs(value - expected[l][k]!);
      if (off > 0) differing[k % channels]!++;
      if (off > 1) t.diagnostic(`level ${l}, cell ${Math.floor(k / channels)}, channel ${k % channels}: ${value} instead of ${expected[l][k]}`);
      most = Math.max(most, off);
    });
    suns += differing[4]!;
    t.diagnostic(`level ${l}: ${differing.join(', ')} of ${result[l].length / channels} cells differ by channel`);
  }
  t.diagnostic(`at most by ${most}`);
  assert.ok(most <= 1);
  assert.equal(suns, 0);
});

test('the light does not depend on the number of kept sources', () => {
  const run = (entries?: number) => {
    const input = place(crooked, hills), prepared = prepareLandLight(input);
    patches(prepared);
    return lightPrepared(input, prepared, entries);
  };
  const usual = run(), one = run(1);
  assert.deepEqual(run(64).result, usual.result);
  assert.deepEqual(one.result, usual.result);
  assert.ok(one.stats.gather.rebuilt > usual.stats.gather.rebuilt && usual.stats.gather.rebuilt > 0);
});

/** Bands of a level: strips of 2 and 16 rows, uneven ones, and all rows at once. */
const bandsOf = (ny: number) => {
  const cut = (edges: number[]) => [...new Set([0, ...edges.filter(y => y < ny), ny])].map((y, n, all) => [y, all[n + 1] ?? y] as const).filter(([from, to]) => to > from);
  const every = (rows: number) => cut(Array.from({ length: ny }, (_, n) => rows * n));
  return [every(2), every(16), cut([4, 10, 12, 26]), cut([])];
};
/** A band is put between two edges full of marks, which have to stay. */
const edge = 64, mark = 77;
const isMarked = (room: Float32Array | Uint8Array): boolean => {
  for (let n = 0; n < edge; n++) if (room[n] !== mark || room[room.length - 1 - n] !== mark) return false;
  return true;
};

for (const holes of [false, true]) test(`bands of rows give the sun and light of whole levels${holes ? ', with missing heights' : ''}`, () => {
  const input = place(crooked, (l, u, v, i, j) => holes && (i * 7 + j * 11) % 37 < 3 ? noData : hills(l, u, v, i, j)), prepared = prepareLandLight(input);
  patches(prepared);
  const cells = makeCells(prepared), shaded = shadeSun(input, prepared, cells), whole = shaded.sun.map(part => part.slice()) as unknown as Levels<Float32Array>;
  assert.deepEqual(cells.map(({ ny }) => ny), [27, 38, 40, 33]);
  const bare = prepared.heights.map(heights => viewHeights(heights));
  for (const n of [0, 1, 2, 3]) {
    let walked = 0;
    for (const l of levels) for (const [from, to] of bandsOf(cells[l].ny)[n]!) {
      const { nx } = cells[l], room = new Float32Array((to - from) * nx + 2 * edge).fill(mark), out = room.subarray(edge, room.length - edge), next = new Float32Array(nx);
      // Of a finer level nothing is known.
      walked += shadeSunRows(bare.slice(0, l + 1), l, cells[l], shaded.direction, prepared.top, from, to, out, next);
      assert.deepEqual(out, whole[l].slice(from * nx, to * nx), `sun of level ${l}, rows ${from} to ${to}`);
      assert.ok(isMarked(room), `level ${l}, rows ${from} to ${to}`);
    }
    assert.equal(walked, shaded.stats.walked);
  }

  const { result, stats } = gatherLight(input, prepared, cells, shaded, cacheEntries);
  assert.deepEqual(shaded.sun, whole);
  const gather = startGather(input, prepared, cells, shaded, cacheEntries), { bounce } = prepared.storage;
  const sums = [0, 1, 2, 3].map((): GatherCounts => ({ anchors: 0, fitted: 0, walked: 0 }));
  for (const l of levels) {
    const { nx, ny } = cells[l];
    openLevel(gather, l);
    levelSources(gather.ground, l, bounce);
    const walk = walkOf(gather, l, cells.map((_, m) => m === l ? bounce : null));
    bandsOf(ny).forEach((bands, n) => bands.forEach(([from, to]) => {
      const room = new Uint8Array(channels * (to - from) * nx + 2 * edge).fill(mark), out = room.subarray(edge, room.length - edge), where = `level ${l}, rows ${from} to ${to}`;
      gatherRows(walk, from, to, gather.rows, out, sums[n]!);
      out.forEach((value, at) => {
        const isGathered = at % channels < 4 && (todoOf(cells[l], from * nx + Math.floor(at / channels)) & needsGather) !== 0;
        // The rest of the band stays as it was.
        const wanted = isGathered ? result[l][channels * from * nx + at] : mark;
        if (value !== wanted) assert.fail(`${where}, byte ${at}: ${value} instead of ${wanted}`);
      });
      assert.ok(isMarked(room), where);
    }));
  }
  const { anchors, fitted, walked } = stats;
  sums.forEach(sum => assert.deepEqual(sum, { anchors, fitted, walked }));
  assert.ok(anchors > 0 && fitted > 0 && walked > 0);
});

test('rows that are no band and too little room are refused', () => {
  const input = place(crooked, hills), prepared = prepareLandLight(input), cells = makeCells(prepared), shaded = shadeSun(input, prepared, cells);
  const views = prepared.heights.map(heights => viewHeights(heights)), { nx, ny } = cells[0], sun = new Float32Array(nx * ny), next = new Float32Array(nx), light = new Uint8Array(channels * nx * ny);
  const gather = startGather(input, prepared, cells, shaded, 1), walk = walkOf(gather, 0, null), counts = { anchors: 0, fitted: 0, walked: 0 };
  const shade = (from: number, to: number, out = sun, after = next) => shadeSunRows(views, 0, cells[0], shaded.direction, prepared.top, from, to, out, after);
  for (const [from, to] of [[1, 4], [0, 3], [4, 4], [6, 4], [-2, 2], [0, ny + 1], [0.5, 2], [0, NaN]] as const) {
    assert.throws(() => shade(from, to), /are no rows/);
    assert.throws(() => gatherRows(walk, from, to, gather.rows, light, counts), /are no rows/);
  }
  assert.throws(() => shade(0, 2, sun.subarray(0, 2 * nx - 1)), /lacks/);
  assert.throws(() => shade(0, 2, sun, next.subarray(1)), /lacks/);
  assert.throws(() => gatherRows(walk, 0, 2, gather.rows, light.subarray(0, 2 * channels * nx - 1), counts), /lacks/);
  assert.deepEqual(counts, { anchors: 0, fitted: 0, walked: 0 });
});

test('the call leaves its input alone and returns arrays of its own', async () => {
  const input = place(crooked, hills), before = structuredClone(input), first = await landLight(input);
  assert.deepEqual(input, before);
  const kept = first.map(part => part.slice()), second = await landLight(input);
  assert.deepEqual(second, kept);
  const buffers = new Set([...first, ...second].map(part => part.buffer));
  assert.equal(buffers.size, 8);
  first.forEach((part, l) => {
    assert.equal(part.length, channels * crooked[l]![0] * crooked[l]![1] / 4);
    // A worker can hand over the whole buffer.
    assert.equal(part.buffer.byteLength, part.length);
  });
  const { result, stats } = workOutLandLight(input);
  assert.deepEqual(result, first);
  assert.ok(stats.scratchBytes > stats.gather.scratchBytes);
});

test('a missing height is no height 0, whatever its value', async () => {
  // A plateau at 40 m with holes: heights (8, 8) and (9, 8) on level 3, (14, 14) on all levels.
  const holed = (hole: number) => place(squares, (l, _u, _v, i, j) => (l === 3 && j === 8 && (i === 8 || i === 9)) || (i === 14 && j === 14) ? hole : 40 + (i + j) % 3, hole);
  const result = await landLight(holed(noData)), at = (l: 0 | 1 | 2 | 3, x: number, y: number) => [...result[l].subarray(channels * (12 * y + x), channels * (12 * y + x + 1))];
  for (const hole of [0, 9999]) assert.deepEqual(await landLight(holed(hole)), result, `${hole}`);
  // The same with real pits of height 0 is darker there.
  const pits = await landLight({ ...holed(0), grids: holed(0).grids.map(grid => ({ ...grid, noData })) as unknown as Levels<LandLightGrid> });
  assert.notDeepEqual(pits, result);
  // Unknown on level 3 only: the light of level 2, which has the same cells here. Unknown everywhere: that beyond all levels.
  assert.deepEqual(at(3, 4, 4), at(2, 4, 4));
  assert.notDeepEqual(at(3, 4, 4), [0, 0, 0, 230, 255]);
  for (const l of levels) assert.deepEqual(at(l, 7, 7), [0, 0, 0, 230, 255], `level ${l}`);
});

test('ground at and below 0 is ground like any other', async () => {
  // The same land higher up, with the eye and the snow line moved along.
  const at = (rise: number) => ({ ...place(squares, (_l, _u, _v, i, j) => rise + (i * 5 + j * 3) % 7), eyeY: 100 + rise, snowy: 60 + rise });
  const low = await landLight(at(-3)), high = await landLight(at(512));
  // Float32 is coarser higher up.
  for (const l of levels) low[l].forEach((value, k) => assert.ok(Math.abs(value - high[l][k]!) <= 1, `level ${l}, byte ${k}: ${value} and ${high[l][k]}`));
  assert.ok(low[3].some((value, k) => k % channels === 0 && value > 0));
});

test('the smallest grids are enough', async () => {
  // Flat ground sees all of the sky and the sun.
  const result = await landLight(place([[2, 2, 40, -40, -40], [2, 2, 30, -30, -20], [2, 4, 20, -20, -40], [4, 2, 10, -20, -10]], () => 0));
  assert.deepEqual(result.map(part => [...part]), [1, 1, 2, 2].map(cells => Array.from({ length: cells }, () => [0, 0, 0, 255, 255]).flat()));
});

test('a place without any known height has the light beyond all levels', async () => {
  const result = await landLight(place(squares, () => noData));
  for (const part of result) part.forEach((value, k) => assert.equal(value, [0, 0, 0, 230, 255][k % channels]));
});

test('another backend gets the same input and its result comes back as it is', async () => {
  const input = place(squares, () => 0), given: LandLightInput[] = [], own: LandLightResult = [Uint8Array.of(1), Uint8Array.of(2), Uint8Array.of(3), Uint8Array.of(4)];
  const dummy: LandLightBackend = async asked => { given.push(asked); return own; };
  assert.equal(await landLight(input, dummy), own);
  assert.equal(given.length, 1);
  assert.equal(given[0], input);
  await assert.rejects(landLight(input, () => { throw new Error('no card'); }), /no card/);
  await assert.rejects(landLight({ ...input, curve: 0 }), RangeError);
  await assert.rejects(landLight({ ...input, sun: [0, 0, 0] }), RangeError);
  // The input is not looked at before the backend.
  assert.equal(await landLight({ ...input, curve: 0 }, dummy), own);
});
