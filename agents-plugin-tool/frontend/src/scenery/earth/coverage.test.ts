import test from 'node:test';
import assert from 'node:assert/strict';
import { checkHeights } from './coverage.ts';
import { heightSampler } from './heights.ts';
import type { HeightGrid, View } from './place.ts';

const noData = -32768, missing = /heights are missing/;

/** Level ground from a north-west corner. Holes are given as column and row. */
function grid(west: number, north: number, spacing: number, width: number, height: number, ...holes: [number, number][]): HeightGrid {
  const samples = new Float32Array(width * height).fill(spacing);
  for (const [column, row] of holes) samples[row * width + column] = noData;
  return { west, north, spacing, width, height, noData, samples };
}

/** All round to 100 m, and 400 m ahead in a quarter that ends due north and due east. */
const view = (more: Partial<View> = {}): View => ({
  eye: { lat: 0, lon: 180 }, altitude: 60, bearing: 45, pitch: -5, halfAngle: 45, near: 200, far: 400, nearRound: 50, farRound: 100, ...more,
});
// Samples every 10 m to 500 m each way. The eye is sample 50, 50.
const ground = (...holes: [number, number][]) => grid(-500, 500, 10, 101, 101, ...holes);

test('a gap is fine where a coarser grid has heights', () => {
  const wide = (...holes: [number, number][]) => grid(-600, 600, 100, 13, 13, ...holes);
  checkHeights([ground()], view());
  assert.throws(() => checkHeights([ground([65, 35])], view()), /around 150 m east and 150 m north/);
  checkHeights([ground([65, 35]), wide()], view());
  checkHeights([wide(), ground([65, 35])], view());
  // The coarse gap reaches 100 m from its sample, at 100 m or 300 m each way.
  assert.throws(() => checkHeights([ground([65, 35]), wide([7, 5])], view()), missing);
  checkHeights([ground([65, 35]), wide([9, 3])], view());
  // Three grids, where each closes a gap of the others.
  const middle = (...holes: [number, number][]) => grid(-510, 510, 30, 35, 35, ...holes);
  checkHeights([ground([65, 35]), middle(), wide([7, 5])], view());
  assert.throws(() => checkHeights([ground([65, 35]), middle([22, 12]), wide([7, 5])], view()), missing);
});

test('only gaps that reach into the view count', () => {
  // Behind and beside the view, and in the corner beyond its reach.
  checkHeights([ground([30, 50], [50, 70], [45, 20], [85, 15])], view());
  // In the outer circle behind, and far ahead.
  assert.throws(() => checkHeights([ground([41, 50])], view()), missing);
  assert.throws(() => checkHeights([ground([77, 23])], view()), missing);
  // A gap reaches one sample to each side. Here it ends on the edge of the view or passes it.
  checkHeights([ground([49, 20], [80, 51], [39, 50])], view());
  assert.throws(() => checkHeights([ground([50, 20])], view()), missing);
  assert.throws(() => checkHeights([ground([80, 50])], view()), missing);
  // The view ends inside the grids or not.
  checkHeights([grid(-100, 400, 10, 51, 51)], view());
  assert.throws(() => checkHeights([grid(-90, 400, 10, 50, 51)], view()), missing);
  assert.throws(() => checkHeights([grid(-100, 390, 10, 51, 50)], view()), missing);
});

test('the sector turns over north and can be a whole circle', () => {
  const north = view({ bearing: 350, halfAngle: 20 });
  // At 300 m the view runs from 330 to 10 degrees.
  assert.throws(() => checkHeights([ground([53, 20])], north), missing);
  assert.throws(() => checkHeights([ground([37, 23])], north), missing);
  checkHeights([ground([58, 20], [31, 23])], north);
  assert.throws(() => checkHeights([ground([50, 85])], view({ halfAngle: 180 })), missing);
  checkHeights([ground([50, 85])], view({ halfAngle: 179 - 45, bearing: 0 }));
  // Without a circle around the eye the view is a wedge.
  checkHeights([ground([48, 52])], view({ nearRound: 0, farRound: 0 }));
  assert.throws(() => checkHeights([ground([50, 50])], view({ nearRound: 0, farRound: 0 })), missing);
});

test('adjacent grids join and a missing neighbour leaves a strip', () => {
  // Four grids meet at 150 m each way, between the samples at 150 and 160 m.
  const west = grid(-500, 500, 10, 66, 35), east = grid(160, 500, 10, 35, 35), south = grid(-500, 150, 10, 66, 66), corner = grid(160, 150, 10, 35, 66);
  checkHeights([west, east, south, corner], view());
  for (const lost of [west, east, south, corner]) assert.throws(() => checkHeights([west, east, south, corner].filter(other => other !== lost), view()), missing);
  // Two grids that only touch at a corner leave the cell between them open.
  const wide = (...holes: [number, number][]) => grid(-600, 600, 100, 13, 13, ...holes);
  assert.throws(() => checkHeights([west, corner], view()), missing);
  checkHeights([west, corner, wide()], view());
  assert.throws(() => checkHeights([west, corner, wide([7, 5])], view()), missing);
  // One column of samples is missing between two grids.
  assert.throws(() => checkHeights([grid(-500, 500, 10, 66, 101), grid(170, 500, 10, 34, 101)], view()), missing);
  // A hole at the rim opens the seam as well.
  assert.throws(() => checkHeights([west, east, south, grid(160, 150, 10, 35, 66, [0, 0])], view()), missing);
});

test('it agrees with the sampler on scattered gaps', () => {
  let seed = 7;
  const random = () => (seed = seed * 48271 % 2147483647) / 2147483647;
  let open = 0, whole = 0;
  for (let round = 0; round < 60; round++) {
    // Lattices half a pixel apart, as in map tiles of different zooms.
    const grids = [20, 40, 160].map(spacing => {
      const reach = Math.ceil(500 / spacing), width = reach * 2;
      const holes = Array.from({ length: random() * width * width / 12 }, (): [number, number] => [Math.floor(random() * width), Math.floor(random() * width)]);
      return grid((0.5 - reach) * spacing, (reach - 0.5) * spacing, spacing, width, width, ...holes);
    });
    const look = view({ bearing: random() * 360, halfAngle: 5 + random() * 60 }), at = heightSampler(grids);
    const lacks = (more: number) => {
      for (let east = -399; east < 400; east += 2) for (let north = -399; north < 400; north += 2) {
        const distance = Math.hypot(east, north), turn = Math.abs(((Math.atan2(east, north) * 180 / Math.PI - look.bearing) % 360 + 540) % 360 - 180);
        const inside = distance < look.farRound + more || distance < look.far + more && turn < 90 && distance * Math.sin(Math.max(0, turn - look.halfAngle) * Math.PI / 180) <= more;
        if (inside && at(east, north) === undefined) return true;
      }
      return false;
    };
    let message = '';
    try { checkHeights(grids, look); } catch (error) { message = (error as Error).message; }
    if (message) {
      open++;
      assert.match(message, missing);
      // Samples can miss a sliver at the edge of the view, but not right beside it.
      assert.ok(lacks(3), `round ${round}: ${message}`);
    } else {
      whole++;
      assert.ok(!lacks(0), `round ${round}`);
    }
  }
  assert.ok(open > 5 && whole > 5, `${open} open, ${whole} whole`);
});
