import test from 'node:test';
import assert from 'node:assert/strict';
import { PUFF_FRAGMENT } from './sky-shaders-bake.ts';
import { resolveSkyProfile } from './sky-profile.ts';

test('puff extinction dissolves per sample without masking the entire entry ray', () => {
  assert.match(PUFF_FRAGMENT, /float dens = clamp\(-d \/ edgeF, 0\.0, 1\.0\) \* wr;/);
  assert.doesNotMatch(PUFF_FRAGMENT, /entryWr/);
  assert.doesNotMatch(PUFF_FRAGMENT, /gLocalScale = wr/);
});

test('step exhaustion weights residual contribution by the last cloudy sample fade', () => {
  assert.match(PUFF_FRAGMENT, /lastS = S;\s+lastWr = wr;/);
  assert.match(PUFF_FRAGMENT, /acc \+= T \* lastS \* lastWr;/);
  assert.match(PUFF_FRAGMENT, /T \*= 1\.0 - lastWr;/);
  assert.doesNotMatch(PUFF_FRAGMENT, /acc \+= T \* lastS;/);
});

test('seam fix retains full bake target dimensions', () => {
  assert.deepEqual(resolveSkyProfile('full').layers.map(l => [l.w, l.h]),
    [[1024, 256], [2048, 512], [2048, 512], [1024, 256]]);
});
