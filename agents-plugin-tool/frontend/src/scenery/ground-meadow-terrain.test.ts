import assert from 'node:assert/strict';
import test from 'node:test';
import { buildTerrainMesh, createAlpineHeightfield } from './ground-meadow-terrain.ts';
import { buildCamera, DEG } from './math-utils.ts';
import { fakeGL } from './testing/sky-fixture.ts';

test('meadow draw range contains the frustum at both pointer limits and skips hidden slopes', () => {
  const { gl } = fakeGL();
  const terrain = buildTerrainMesh(gl, { ...createAlpineHeightfield(), H: () => 0 });
  const { sn, cs } = terrain.skyline;
  const stride = terrain.count / (sn.length - 1);
  const azimuth = (index: number) => Math.atan2(sn[index]!, cs[index]!);
  for (const width of [420, 1440, 3840]) {
    for (const sign of [-1, 1]) {
      const camera = buildCamera({ width, height: 820, eye: [0, 2, 0], fovYDeg: 52,
        pitch: 0.122 + sign * 1.8 * DEG, yaw: sign * 3 * DEG });
      const { count, offset } = terrain.visibleRange(camera);
      const first = offset / Uint32Array.BYTES_PER_ELEMENT / stride;
      const last = first + count / stride;
      assert.ok(first >= 0 && last < sn.length && first < last);
      assert.ok(count < terrain.count);
      for (const x of [-camera.tanHalfX, camera.tanHalfX]) {
        for (const y of [-camera.tanHalfY, camera.tanHalfY]) {
          const { forward, right, up } = camera;
          const angle = Math.atan2(forward[0] + x * right[0] + y * up[0], -(forward[2] + x * right[2] + y * up[2]));
          assert.ok(azimuth(first) <= angle && angle <= azimuth(last));
        }
      }
    }
  }
});
