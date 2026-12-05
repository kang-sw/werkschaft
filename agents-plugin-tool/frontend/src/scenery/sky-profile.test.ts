import test from 'node:test';
import assert from 'node:assert/strict';
import { SKY_QUALITY_PROFILES, resolveSkyProfile, estimateSkyVramBytes, estimateNoise3DBytes } from './sky-profile.ts';

test('quality profiles preserve full dimensions and halve compact cloud resolution', () => {
  const full = resolveSkyProfile('full'), rail = resolveSkyProfile('rail-compact');
  assert.deepEqual(full.layers.map(l => [l.w, l.h]), [[1024, 256], [2048, 512], [2048, 512], [1024, 256]]);
  rail.layers.forEach((layer, i) => {
    const original = full.layers[i]!;
    assert.equal(layer.w, original.w / 2);
    assert.equal(layer.h, original.h / 2);
    assert.equal(layer.texelRad, original.texelRad * 2);
    assert.equal(layer.period, original.period);
    assert.deepEqual(layer.el, original.el);
  });
  assert.deepEqual([full.shadowSize, rail.shadowSize], [256, 128]);
  assert.deepEqual([full.shadowExtentM, rail.shadowExtentM], [4000, 4000]);
  assert.deepEqual([full.noiseSize, rail.noiseSize], [64, 32]);
  assert.deepEqual([full.precipCount, rail.precipCount], [2800, 900]);
  assert.equal(rail.burstTiles, 1);
  assert.equal(rail.maxFadesPerFrame, 2);
  assert.equal(rail.amortizePreview, true);
  assert.deepEqual(resolveSkyProfile().enabledMask, [true, true, true, true, true]);
});

test('VRAM includes four RGBA8 targets per enabled unit and every 3D noise mip', () => {
  const full = estimateSkyVramBytes('full'), rail = estimateSkyVramBytes('rail-compact');
  assert.equal(estimateNoise3DBytes(64), (64 ** 3 + 32 ** 3 + 16 ** 3 + 8 ** 3 + 4 ** 3 + 2 ** 3 + 1) * 4);
  assert.equal(estimateNoise3DBytes(32), (32 ** 3 + 16 ** 3 + 8 ** 3 + 4 ** 3 + 2 ** 3 + 1) * 4);
  assert.equal(full.totalBytes, 41 * 1024 ** 2 + estimateNoise3DBytes(64));
  assert.equal(rail.totalBytes, 41 * 1024 ** 2 / 4 + estimateNoise3DBytes(32));
  assert.ok(full.totalMiB > 42 && full.totalMiB < 43);
  assert.ok(rail.totalMiB <= 12);
  assert.ok(1 - rail.totalBytes / full.totalBytes >= 0.70);
  const cirrus = resolveSkyProfile('rail-compact', ['cirrus']);
  assert.deepEqual(cirrus.vram.layerBytes, [512 * 128 * 16, 0, 0, 0]);
  assert.equal(cirrus.vram.shadowBytes, 0);
  assert.equal(cirrus.vram.noiseBytes, estimateNoise3DBytes(32));
  assert.ok(cirrus.vram.totalMiB < 2);
  assert.equal(resolveSkyProfile('full', []).vram.totalBytes, estimateNoise3DBytes(64));
});

test('profile overrides and layer descriptors resolve without mutating shared defaults', () => {
  const profile = resolveSkyProfile({ id: 'rail-compact', shadowExtentM: 6000, precipCount: 0, burstTiles: 3 }, ['shadow', 'cirrus', 'cirrus']);
  assert.deepEqual(profile.enabledLayers, ['cirrus', 'shadow']);
  assert.deepEqual(profile.enabledMask, [true, false, false, false, true]);
  assert.equal(profile.shadowExtentM, 6000);
  assert.equal(profile.precipCount, 0);
  assert.equal(profile.burstTiles, 3);
  profile.layers[0]!.el[0] = 9;
  assert.equal(SKY_QUALITY_PROFILES['rail-compact'].layers[0]!.el[0], 0);
});
