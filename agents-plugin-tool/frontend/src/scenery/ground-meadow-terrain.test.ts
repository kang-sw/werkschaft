import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildBladeTemplate, buildGrassInstances, buildMeadowRibbonTemplate, buildRibbonInstances,
  buildShoreStones, buildSpruceTemplate, buildTerrainMesh, COLUMN_BEND, COLUMN_SCALE, createAlpineHeightfield,
  GRASS_COUNTS, MEADOW_EYE_HEIGHT, MIRROR_HEIGHT, MIRROR_SLOPE, MIRROR_WIDTH, paintMirrorTrees, RIBBON_COUNTS,
  sealMirror,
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
        pitch: 0.035 + sign * 1.8 * DEG, yaw: sign * 3 * DEG });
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

test('the middle ground clears the foreground canopy across the gallery view', () => {
  const { H } = createAlpineHeightfield();
  const eye = H(0, 0) + MEADOW_EYE_HEIGHT;
  // Compare elevation slopes along the same ray, allowing for a typical
  // blade on the near crest. A hidden middle slope makes any fade pop.
  // The lake at y = 0 covers its bed, and no blades grow below that surface.
  for (const degrees of [-36, -18, 0, 18, 36]) {
    const angle = degrees * DEG;
    const elevation = (r: number, height: number) => {
      const ground = H(r * Math.sin(angle), -r * Math.cos(angle));
      return ((ground > 0 ? ground + height : 0) - eye) / r;
    };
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

  const templates = [buildMeadowRibbonTemplate(gl), buildSpruceTemplate(gl), buildSpruceTemplate(gl, 6)] as const;
  const { crests } = buildTerrainMesh(gl, hf);
  calls.length = 0;
  const bank = buildRibbonInstances(gl, hf, RIBBON_COUNTS.balanced, ...templates, crests);
  const [positions, , kinds] = uploads();
  assert.ok(positions instanceof Float32Array && kinds instanceof Float32Array);
  assert.ok(kinds.some((kind, i) => kind === 0 && positions[i * 4 + 2]! < -375));
  assert.ok(kinds.includes(1) && kinds.includes(2) && kinds.includes(3));
  // Each batch draws a contiguous run of its own kinds.
  assert.equal(bank.batches.reduce((sum, batch) => sum + batch.count, 0), bank.count);
  const [tufts, spruces] = bank.batches.map(batch => batch.count) as [number, number, number];
  assert.ok(kinds.subarray(0, tufts).every(kind => kind < 2));
  assert.ok(kinds.subarray(tufts, tufts + spruces).every(kind => kind === 2));
  assert.ok(kinds.subarray(tufts + spruces).every(kind => kind === 3));
  const triangles = (grass.main.count * main.indexCount + grass.accent.count * accent.indexCount
    + bank.batches.reduce((sum, batch) => sum + batch.count * batch.indexCount, 0)) / 3;
  assert.ok(triangles <= 240_000, `balanced foliage uses ${triangles} triangles`);
});

test('the baked lake mirror carries the skyline and never exposes an empty texel', () => {
  const { gl } = fakeGL();
  const hf = createAlpineHeightfield();
  const { mirror, crests } = buildTerrainMesh(gl, hf);
  const bare = mirror.skyline.slice();
  sealMirror(mirror);
  for (const degrees of [-30, -11.4, 4, 18.3]) {
    const angle = degrees * DEG;
    const column = Math.floor((Math.atan(angle / COLUMN_SCALE) / COLUMN_BEND * 0.5 + 0.5) * MIRROR_WIDTH);
    let crest = 0;
    for (let r = 60; r < 10_000; r += 5) {
      crest = Math.max(crest, (hf.H(r * Math.sin(angle), -r * Math.cos(angle)) + mirror.eyeY) / r);
    }
    const top = 4 * ((MIRROR_HEIGHT - 1) * MIRROR_WIDTH + column);
    const level = (mirror.data[top]! * 256 + mirror.data[top + 1]!) / 65535 * MIRROR_SLOPE;
    assert.ok(Math.abs(level - crest) < 0.012, `skyline ${level} differs from ${crest} at ${degrees}°`);
    for (let row = 0; row < MIRROR_HEIGHT; row++) {
      assert.ok(mirror.data[4 * (row * MIRROR_WIDTH + column) + 3]! > 0, `empty row ${row} at ${degrees}°`);
    }
  }

  const trees = buildRibbonInstances(gl, hf, RIBBON_COUNTS.balanced, buildMeadowRibbonTemplate(gl), buildSpruceTemplate(gl), buildSpruceTemplate(gl, 6), crests);
  paintMirrorTrees(mirror, trees.placement);
  assert.ok(mirror.skyline.every((rise, column) => rise >= bare[column]!));
  assert.ok(mirror.skyline.some((rise, column) => rise > bare[column]! + 0.01));
});

test('every distant conifer is a single tapering tree rooted on dry land', () => {
  const { gl, calls } = fakeGL();
  const hf = createAlpineHeightfield();
  const { crests } = buildTerrainMesh(gl, hf);
  assert.ok(crests.length > 300 && crests.length % 3 === 0);
  for (const tiers of [6, 11]) {
    calls.length = 0;
    buildSpruceTemplate(gl, tiers);
    const vertices = calls.find(call => call.name === 'bufferData')!.args[1] as Float32Array;
    // One crown on the trunk line: the higher a bough, the closer it stays.
    for (let i = 0; i < vertices.length; i += 4) {
      assert.ok(Math.abs(vertices[i]!) <= 0.62 * (1.12 - vertices[i + 1]!), `bough ${vertices[i]} at ${vertices[i + 1]}`);
    }
  }
  const { placement } = buildRibbonInstances(gl, hf, RIBBON_COUNTS.balanced, buildMeadowRibbonTemplate(gl), buildSpruceTemplate(gl), buildSpruceTemplate(gl, 6), crests);
  const { posData, metaData, kindData, placed } = placement;
  let shore = 0, high = 0;
  for (let i = 0; i < placed; i++) {
    if (kindData[i]! < 2) continue;
    const x = posData[4 * i]!, y = posData[4 * i + 1]!, z = posData[4 * i + 2]!;
    assert.ok(y > 0 && y <= hf.H(x, z) + 1e-3, `tree floats at ${x}, ${z}`);
    assert.ok(metaData[4 * i + 3]! > 2 * metaData[4 * i + 2]!, 'trees stand taller than wide');
    if (kindData[i] === 3) if (y > 60) high++; else shore++;
  }
  assert.ok(shore > 500 && high > 200, `${shore} trees along the far shore, ${high} on the crests`);
});

test('beach stones stay flagged, bounded and close to the waterline', () => {
  const { gl, calls } = fakeGL();
  const hf = createAlpineHeightfield();
  const stones = buildShoreStones(gl, hf);
  const [positions, , tones, indices] = calls.filter(call => call.name === 'bufferData').map(call => call.args[1]);
  assert.ok(positions instanceof Float32Array && tones instanceof Float32Array && indices instanceof Uint32Array);
  assert.equal(indices.length, stones.count);
  assert.equal(tones.length, positions.length / 3);
  // Open ground stays at or below one, so two and up selects the stone material.
  assert.ok(tones.every(tone => tone >= 2 && tone % 2 <= 1));
  assert.ok(stones.placed > 1000 && stones.count / 3 <= 70_000, `${stones.placed} stones, ${stones.count / 3} triangles`);
  let dry = 0;
  for (let i = 0; i < positions.length; i += 3) {
    const d = hf.shoreDistance(positions[i]!, positions[i + 2]!);
    assert.ok(d > -7);
    if (d > 0) dry++;
  }
  assert.ok(dry > 0 && dry < positions.length / 3, 'stones lie on both sides of the waterline');
});
