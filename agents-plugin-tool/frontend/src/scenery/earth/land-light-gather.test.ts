import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { levelSources, sourceAt, sourceCache } from './land-light-bounce.ts';
import { hasGround, makeCells, needsGather, needsSun, todoOf } from './land-light-cells.ts';
import type { LightCells } from './land-light-cells.ts';
import { readLandLightFixture } from './land-light-fixture.ts';
import { anchorRow, betweenRow, channels, openLevel, sampleGather, startGather, walkOf } from './land-light-gather.ts';
import type { GatherCounts } from './land-light-gather.ts';
import { prepareLandLight } from './land-light-prepare.ts';
import type { PreparedLandLight } from './land-light-prepare.ts';
import { shadeSun } from './land-light-sun.ts';
import type { ShadedSun } from './land-light-sun.ts';
import type { LandLightGrid, LandLightInput, Levels } from './land-light-types.ts';

const noData = -32768, levels = [0, 1, 2, 3] as const;
type Ready = { input: LandLightInput; prepared: PreparedLandLight; cells: Levels<LightCells>; shaded: ShadedSun };

const read = (name: string) => readFileSync(new URL(`fixtures/${name}`, import.meta.url), 'utf8');
const ready = (input: LandLightInput, use?: (prepared: PreparedLandLight, i: 0 | 1) => Uint8Array): Ready => {
  const prepared = prepareLandLight(input);
  if (use) prepared.use.forEach((part, i) => part.set(use(prepared, i as 0 | 1)));
  const cells = makeCells(prepared);
  return { input, prepared, cells, shaded: shadeSun(input, prepared, cells) };
};
const fixture = () => {
  const { input, use, expected } = readLandLightFixture(read('land-light.json'), read('land-light-t9ab.json'));
  return { ...ready(input, (_, i) => use[i]), expected };
};

type Shape = readonly [width: number, height: number, spacing: number, u0: number, v0: number];
const place = (shapes: Levels<Shape>, sample: (l: number, u: number, v: number, i: number, j: number) => number, rest: Partial<LandLightInput> = {}): LandLightInput => ({
  grids: shapes.map(([width, height, spacing, u0, v0], l): LandLightGrid => ({
    width, height, spacing, u0, v0, noData,
    samples: Float32Array.from({ length: width * height }, (_, k) => { const i = k % width, j = Math.floor(k / width); return sample(l, u0 + (i + 0.5) * spacing, v0 + (j + 0.5) * spacing, i, j); }),
  })) as unknown as Levels<LandLightGrid>,
  eyeY: 100, snowy: 60, curve: 1e12, yaw: 0, sun: [-0.5, 0.4, -0.5], ...rest,
});
const hills = (_l: number, u: number, v: number) => 160 * Math.sin(u / 310) * Math.cos(v / 270) + 60 * Math.sin((u + 2 * v) / 90) + 7 * Math.sin(u / 13 + v / 17);
// Two bands of sampled rows on every level, the finer ones sticking out of the coarser ones, with odd counts of light cells.
const crooked: Levels<Shape> = [[70, 70, 37.3, -1300.7, -900.1], [66, 74, 21.7, -1500.3, -300.9], [62, 78, 9.1, -100.1, -500.7], [98, 66, 3.3, 20.9, -170.3]];
const patches = (prepared: PreparedLandLight, i: 0 | 1) => {
  const { nx, ny } = prepared.heights[i === 0 ? 2 : 3];
  return Uint8Array.from({ length: nx * ny }, (_, k) => k % nx < nx * 0.6 ? 255 : k % nx < nx * 0.7 ? 90 : 0);
};

/** The bytes of the rows that sampleGather() takes, cell by cell. */
function sampledBytes({ input, prepared, cells, shaded }: Ready) {
  const gather = startGather(input, prepared, cells, shaded, 32768), [above, below] = gather.rows, counts: GatherCounts = { anchors: 0, fitted: 0, walked: 0 };
  const bytes = cells.map(({ nx, ny }, l) => {
    const out = new Uint8Array(channels * nx * ny);
    openLevel(gather, l);
    levelSources(gather.ground, l, prepared.storage.bounce);
    const walk = walkOf(gather, l, cells.map((_, m) => m === l ? prepared.storage.bounce : null));
    for (let y = 0; y < ny; y += 32) {
      const next = y + 2 < ny ? below : null;
      anchorRow(walk, y, above, out, counts);
      if (next) anchorRow(walk, y + 2, next, out, counts);
      betweenRow(walk, y, above, null, out, counts);
      if (y + 1 < ny) betweenRow(walk, y + 1, above, next, out, counts);
    }
    return out;
  });
  return { bytes, counts, rebuilt: gather.cache.rebuilt };
}
const isSampled = (x: number, y: number) => y % 32 < 2 || (y % 32 === 2 && x % 2 === 0);

test('the sampled rows of the small terrain are within 1 of the native bytes', t => {
  const { expected, ...small } = fixture(), { bytes, counts, rebuilt } = sampledBytes(small);
  assert.deepEqual(expected.map(part => part.length), small.cells.map(({ nx, ny }) => channels * nx * ny));
  let cells = 0, compared = 0, differing = 0, most = 0, lit = 0;
  for (const l of levels) for (let k = 0; k < small.cells[l].nx * small.cells[l].ny; k++) {
    const x = k % small.cells[l].nx, y = Math.floor(k / small.cells[l].nx);
    if (!isSampled(x, y) || !(todoOf(small.cells[l], k) & needsGather)) continue;
    cells++;
    for (let c = 0; c < 4; c++) {
      const own = bytes[l]![channels * k + c]!, off = Math.abs(own - expected[l][channels * k + c]!);
      compared++;
      if (off > 0) differing++;
      if (off > 1) t.diagnostic(`level ${l}, cell ${x}, ${y}, channel ${c}: ${own} instead of ${expected[l][channels * k + c]}`);
      if (c < 3 && own > 0) lit++;
      most = Math.max(most, off);
    }
  }
  t.diagnostic(`${differing} of ${compared} bytes differ from the native ones, by at most ${most}; ${JSON.stringify(counts)}, ${rebuilt} sources rebuilt, ${lit} bytes of bounce light`);
  assert.equal(cells, counts.anchors + counts.fitted + counts.walked);
  assert.ok(counts.anchors > 0 && counts.fitted > 0 && counts.walked > 0 && rebuilt > 0 && lit > 0);
  assert.ok(most <= 1);
});

test('the sample counts and sums those rows and leaves the sun alone', () => {
  const land = ready(place(crooked, hills), patches), sun = land.shaded.sun.map(part => part.slice());
  const { bytes, counts, rebuilt } = sampledBytes(land), sample = sampleGather(land.input, land.prepared, land.cells, land.shaded);
  const total = (pick: (part: typeof sample[number]) => number) => sample.reduce((sum, part) => sum + pick(part), 0);
  assert.deepEqual({ anchors: total(part => part.anchors), fitted: total(part => part.fitted), walked: total(part => part.walked) }, counts);
  assert.equal(total(part => part.rebuilt), rebuilt);
  sample.forEach(({ level, sums, anchors, fitted, walked }) => {
    assert.deepEqual(sums, [0, 1, 2, 3].map(c => bytes[level]!.reduce((sum, value, k) => k % channels === c ? sum + value : sum, 0)));
    const { nx, ny } = land.cells[level]!;
    let used = 0;
    for (let k = 0; k < nx * ny; k++) if (isSampled(k % nx, Math.floor(k / nx)) && todoOf(land.cells[level]!, k) & needsGather) used++;
    assert.equal(anchors + fitted + walked, used, `level ${level}`);
  });
  assert.ok(counts.fitted > 0 && counts.walked > 0 && rebuilt > 0);
  assert.deepEqual(land.shaded.sun, sun);
});

test('a direction that ends where no height can rise further finds the same light', () => {
  const land = ready(place(crooked, hills), patches), whole = { ...land, prepared: { ...land.prepared, top: Infinity } };
  assert.deepEqual(sampledBytes(land), sampledBytes(whole));
});

// Four equal grids of 24 by 24 heights. Light cell (2, 1) looks at a wall in the columns 8 and 9.
const square: Shape = [24, 24, 8, -96, -96], squares: Levels<Shape> = [square, square, square, square];
const wall = (height: (l: number) => number) => {
  const land = ready(place(squares, (l, _u, _v, i) => i === 8 || i === 9 ? height(l) : 0, { sun: [0, 1, 0] }), () => new Uint8Array(576).fill(255));
  return sampledBytes(land).bytes[3]!.subarray(channels * 14, channels * 15 - 1);
};

test('a missing height hides nothing, and a coarser level stands in for it', () => {
  const open = wall(() => 0), solid = wall(() => 40);
  assert.deepEqual([...open], [0, 0, 0, 255]);
  assert.ok(solid[3]! < 230);
  assert.deepEqual(wall(() => noData), open);
  const behind = wall(l => l === 3 ? noData : 40);
  assert.ok(behind[3]! < 230, `${behind}`);
  // The top of the wall is lit from above on the level that knows it.
  assert.ok(behind[0]! > 0, `${behind}`);
});

test('a single source is that of its whole level, with gaps and few kept ones', () => {
  for (const holes of [false, true]) {
    const land = ready(place(crooked, (l, u, v, i, j) => holes && (i * 7 + j * 11) % 37 < 3 ? noData : hills(l, u, v)), patches);
    const gather = startGather(land.input, land.prepared, land.cells, land.shaded, 1);
    let between = 0, bare = 0, lit = 0;
    for (const l of levels) {
      const { nx, ny } = land.cells[l], whole = new Float32Array(3 * nx * ny);
      openLevel(gather, l);
      levelSources(gather.ground, l, whole);
      gather.views[l] = gather.bare[l]!;
      for (const entries of [1, 64]) {
        const cache = sourceCache(gather.ground, entries);
        for (let k = 0; k < nx * ny; k++) {
          const at = sourceAt(cache, l, k);
          for (let c = 0; c < 3; c++) if (cache.light[at + c] !== whole[3 * k + c]) assert.fail(`level ${l}, cell ${k}, channel ${c}: ${cache.light[at + c]} instead of ${whole[3 * k + c]}`);
        }
      }
      for (let k = 0; k < nx * ny; k++) {
        const x = k % nx, y = Math.floor(k / nx);
        if ((x | y) & 1 && !(todoOf(land.cells[l], k) & needsSun)) between++;
        if (whole[3 * k]! > 0) lit++;
        if (hasGround(gather.bare[l]!, x, y)) continue;
        bare++;
        assert.deepEqual([...whole.subarray(3 * k, 3 * k + 3)], [0, 0, 0]);
      }
    }
    assert.ok(between > 0 && lit > 0 && bare > 0 === holes);
  }
  const { input, prepared, cells, shaded } = fixture();
  for (const entries of [0, 3, 1.5, 2 ** 25, NaN]) assert.throws(() => startGather(input, prepared, cells, shaded, entries), /power of two/);
});
