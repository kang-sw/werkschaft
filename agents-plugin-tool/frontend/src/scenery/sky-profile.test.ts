import test from 'node:test';
import assert from 'node:assert/strict';
import { SKY_QUALITY_PROFILES, resolveSkyProfile, estimateSkyVramBytes, estimateNoise3DBytes, FULL_SKY_PROFILE_2X, FULL_SKY_PROFILE, RAIL_COMPACT_SKY_PROFILE, TARGETS_PER_UNIT } from './sky-profile.ts';

test('quality profiles preserve full dimensions; the rail spends fewer texels on a denser forward window', () => {
  const full = resolveSkyProfile('full'), rail = resolveSkyProfile('rail-compact');
  assert.deepEqual(full.layers.map(l => [l.w, l.h]), [[1024, 256], [2048, 512], [2048, 512], [2048, 512]]);
  assert.deepEqual(rail.layers.map(l => [l.w, l.h]), [[256, 192], [640, 320], [640, 320], [640, 320]]);
  rail.layers.forEach((layer, i) => {
    const original = full.layers[i]!, halfW = original.w / 2, halfH = original.h / 2;
    assert.equal(original.period, Math.PI, 'a mirrored half turn closes the circle');
    assert.ok(Math.abs(original.texelRad - original.period / original.w) < 6e-5);
    assert.equal(layer.periodDeg, 150);
    assert.ok(Math.abs(layer.period - 150 * Math.PI / 180) < 1e-12);
    assert.ok(Math.abs(layer.texelRad - layer.period / layer.w) < 1e-6);
    assert.deepEqual(layer.el, original.el);
    assert.ok(layer.w * layer.h < halfW * halfH, 'fewer texels than a half-size full atlas');
    assert.ok(layer.w / layer.period > 0.59 * halfW / original.period && layer.h >= 1.25 * halfH, 'about the density of the full atlas at the size it is shown');
    assert.equal(layer.h % 64, 0);
    assert.equal(layer.w / 64 % rail.burstTiles, 0, 'every burst stays on one strip');
  });
  assert.deepEqual([full.shadowSize, rail.shadowSize], [256, 128]);
  assert.deepEqual([full.shadowExtentM, rail.shadowExtentM], [4000, 4000]);
  assert.deepEqual([full.noiseSize, rail.noiseSize], [64, 32]);
  assert.deepEqual([full.precipCount, rail.precipCount], [2800, 900]);
  assert.equal(rail.burstTiles, 2);
  assert.equal(rail.maxFadesPerFrame, 5);
  assert.deepEqual(resolveSkyProfile().enabledMask, [true, true, true, true, true]);
});

test('VRAM includes HDR cloud banks, byte shadows, four LUTs, solid fallbacks and every 3D noise mip', () => {
  const full = estimateSkyVramBytes('full'), rail = estimateSkyVramBytes('rail-compact');
  assert.equal(estimateNoise3DBytes(64), (64 ** 3 + 32 ** 3 + 16 ** 3 + 8 ** 3 + 4 ** 3 + 2 ** 3 + 1) * 4);
  assert.equal(estimateNoise3DBytes(32), (32 ** 3 + 16 ** 3 + 8 ** 3 + 4 ** 3 + 2 ** 3 + 1) * 4);
  const air = (128*48 + 32*16 + 2*192*128)*8;
  const fallback = estimateSkyVramBytes('full', undefined, [], false);
  assert.equal(full.atmosphereBytes, air);
  assert.equal(fallback.totalBytes, 8 + air/2 + 27.75 * 1024 ** 2 + estimateNoise3DBytes(64));
  assert.deepEqual(rail.layerBytes, [256 * 192 * 24, 640 * 320 * 24, 0, 640 * 320 * 24]);
  assert.equal(rail.totalBytes, 8 + air + (256 * 192 + 2 * 640 * 320) * 24 + 128 * 128 * 12 + estimateNoise3DBytes(32));
  assert.equal(full.totalBytes, 8 + air + 54.75 * 1024 ** 2 + estimateNoise3DBytes(64));
  assert.ok(rail.totalMiB <= 15);
  assert.ok(1 - rail.totalBytes / full.totalBytes >= 0.70);
  const cirrus = resolveSkyProfile('rail-compact', ['cirrus']);
  assert.deepEqual(cirrus.vram.layerBytes, [256 * 192 * 24, 0, 0, 0]);
  assert.equal(cirrus.vram.shadowBytes, 0);
  assert.equal(cirrus.vram.noiseBytes, estimateNoise3DBytes(32));
  assert.ok(cirrus.vram.totalMiB < 2.1);
  assert.equal(resolveSkyProfile('full', []).vram.totalBytes, 8 + air + estimateNoise3DBytes(64));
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

test('full tiers keep cirrus fixed, reserve three targets, and leave compact pinned to tier 1', () => {
  const full = resolveSkyProfile('full', 1), high = resolveSkyProfile('full', 2);
  assert.equal(TARGETS_PER_UNIT, 3);
  assert.equal(full.tier, 1);
  assert.equal(high.tier, 2);
  assert.deepEqual(high.layers.map(l => [l.w, l.h]), [[1024, 256], [4096, 1024], [4096, 1024], [2048, 512]]);
  assert.deepEqual(high.layers.map(l => l.texelRad), [0.0031, 0.00075, 0.00075, 0.0015]);
  assert.deepEqual([high.maxDpr, high.maxBackingPixels], [1.5, 4_000_000]);
  assert.deepEqual([full.burstTiles, high.burstTiles], [4, 9]);
  assert.deepEqual(full.ambientTilesPerSec, {slow: 100, normal: 120});
  assert.deepEqual(high.ambientTilesPerSec, {slow: 224, normal: 272});
  assert.deepEqual(resolveSkyProfile('rail-compact').ambientTilesPerSec, {slow: 6, normal: 7});
  assert.ok(resolveSkyProfile('rail-compact').ambientTilesPerSec.normal <= 8);
  assert.equal(high.vram.totalBytes - full.vram.totalBytes, 3 * 1024 ** 2 * 8 * 3);
  assert.ok(high.vram.totalMiB < 129);
  assert.deepEqual(estimateSkyVramBytes(FULL_SKY_PROFILE_2X), high.vram);
  assert.deepEqual(resolveSkyProfile(undefined, 2), high);
  assert.deepEqual(resolveSkyProfile(FULL_SKY_PROFILE, 2), high);
  assert.deepEqual(resolveSkyProfile(FULL_SKY_PROFILE_2X, 1), full);
  assert.deepEqual(resolveSkyProfile('rail-compact', 2), resolveSkyProfile('rail-compact'));
  assert.deepEqual(resolveSkyProfile(RAIL_COMPACT_SKY_PROFILE, 2), resolveSkyProfile('rail-compact'));
});
