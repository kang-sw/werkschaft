import test from 'node:test';
import assert from 'node:assert/strict';
import { PUFF_FRAGMENT, CIRRUS_FRAGMENT } from './sky-shaders-bake.ts';
import { SKY_BASE_GLSL, LAYERS } from './sky-shaders-contract.ts';

test('unified puff marches a continuous nonlinear world-space volume', () => {
  assert.match(PUFF_FRAGMENT, /float rStart = 0.0/);
  assert.match(PUFF_FRAGMENT, /min\(50000.0, tAtAltitude/);
  assert.match(PUFF_FRAGMENT, /exp\(3.0\*a\)/);
  assert.match(PUFF_FRAGMENT, /vec2 pXZ = dir.xz \* t/);
  assert.match(PUFF_FRAGMENT, /exp\(-t \/ 18000.0\)/);
  assert.doesNotMatch(PUFF_FRAGMENT, /uRings|jitter|lastS|rFade|uSunScale/);
  assert.doesNotMatch(SKY_BASE_GLSL, /textureLod\(uCloudLayer2|deckPresence|deckAlpha/);
  assert.match(SKY_BASE_GLSL, /if \(i == 2\) continue/);
});

test('overhead spread keeps the zenith continuous and sculpts high coverage', () => {
  assert.match(PUFF_FRAGMENT, /uOverheadSpread = 0.95/);
  assert.match(PUFF_FRAGMENT, /smoothstep\(0.16, 0.68, dir.y\)/);
  assert.match(PUFF_FRAGMENT, /smoothstep\(0.84, 0.99, dir.y\)/);
  assert.match(PUFF_FRAGMENT, /bigMask = mix\(bigMask/);
  assert.match(PUFF_FRAGMENT, /min\(uMacroParams.z, 0.35\), uSculpt/);
  assert.equal(LAYERS[3]!.el[1], Math.PI / 2);
  assert.equal(LAYERS[3]!.period, Math.PI * 2);
  assert.doesNotMatch(SKY_BASE_GLSL, /abs\(d.y\) > 0.9995/);
  assert.match(SKY_BASE_GLSL, /textureSize\(uCloudLayer3/);
});

test('cirrus warps both macro axes with a wide organic cluster threshold', () => {
  assert.match(CIRRUS_FRAGMENT, /vec2 mw = vec2/);
  assert.match(CIRRUS_FRAGMENT, /mw.x \* 0.95/);
  assert.match(CIRRUS_FRAGMENT, /mw.y \* 0.95/);
  assert.match(CIRRUS_FRAGMENT, /mw.x \* 0.7/);
  assert.match(CIRRUS_FRAGMENT, /mw.y \* 0.7/);
  assert.match(CIRRUS_FRAGMENT, /smoothstep\(0.22,0.76,cluster\)/);
  assert.doesNotMatch(CIRRUS_FRAGMENT, /r\/9000|X \* 12.0|uV5/);
});
