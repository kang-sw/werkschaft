import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildBladeTemplate, buildGrassInstances, buildMeadowRibbonTemplate, buildRibbonInstances,
  buildTerrainMesh, createAlpineHeightfield, GRASS_COUNTS, MEADOW_EYE_HEIGHT, RIBBON_COUNTS,
} from './ground-meadow-terrain.ts';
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

test('the middle meadow clears the foreground canopy across the gallery view', () => {
  const { H } = createAlpineHeightfield();
  const eye = H(0, 0) + MEADOW_EYE_HEIGHT;
  // Compare elevation slopes along the same ray, allowing for a typical
  // blade on the near crest. A hidden middle slope makes any fade pop.
  for (const degrees of [-36, -18, 0, 18, 36]) {
    const angle = degrees * DEG;
    const elevation = (r: number, height: number) =>
      (H(r * Math.sin(angle), -r * Math.cos(angle)) + height - eye) / r;
    const middle = elevation(88, 0);
    for (let r = 15; r <= 45; r++) {
      assert.ok(middle > elevation(r, 0.55), `occluded at ${degrees}° by grass ${r} m away`);
    }
  }
});

test('balanced blades overlap the middle meadow and share a bounded foliage budget with bank tufts', () => {
  const { gl, calls } = fakeGL();
  const hf = createAlpineHeightfield();
  const uploads = () => calls.filter(call => call.name === 'bufferData').map(call => call.args[1]);
  function checkedBlade(count: number) {
    calls.length = 0;
    const blade = buildBladeTemplate(gl, count);
    const [vertices, subs, indices] = uploads();
    assert.ok(vertices instanceof Float32Array && subs instanceof Float32Array && indices instanceof Uint16Array);
    assert.equal(subs.length / 2, vertices.length / 4);
    assert.equal(indices.length, blade.indexCount);
    assert.ok(Math.max(...indices) < vertices.length / 4);
    return blade;
  }
  const main = checkedBlade(3);
  const accent = checkedBlade(1);
  calls.length = 0;
  const grass = buildGrassInstances(gl, hf, GRASS_COUNTS.balanced, main, accent);
  const roots = uploads()[0] as Float32Array;
  let previous = Math.hypot(roots[0]!, roots[2]!);
  assert.ok(previous < 8);
  for (let i = 1; i < grass.main.count; ++i) {
    const r = Math.hypot(roots[4 * i]!, roots[4 * i + 2]!);
    assert.ok(r >= previous && r - previous < 1, `gap or reversal at ${r} m`);
    previous = r;
  }
  assert.ok(previous > 88);

  const ribbon = buildMeadowRibbonTemplate(gl);
  calls.length = 0;
  const bank = buildRibbonInstances(gl, hf, RIBBON_COUNTS.balanced, ribbon);
  const [positions, , kinds] = uploads();
  assert.ok(positions instanceof Float32Array && kinds instanceof Float32Array);
  assert.ok(kinds.some((kind, i) => kind === 0 && positions[i * 4 + 2]! < -375));
  assert.ok(kinds.includes(1) && kinds.includes(2));
  const triangles = (grass.main.count * main.indexCount + grass.accent.count * accent.indexCount
    + bank.count * ribbon.indexCount) / 3;
  assert.ok(triangles <= 240_000, `balanced foliage uses ${triangles} triangles`);
});
