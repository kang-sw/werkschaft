import test from 'node:test';
import assert from 'node:assert/strict';
import { HERO_FRAGMENT, PUFF_FRAGMENT, CIRRUS_FRAGMENT } from './sky-shaders-bake.ts';
import { SKY_BASE_GLSL, LAYERS } from './sky-shaders-contract.ts';
import { MEADOW_BASE_FRAG } from '../companion-stage/shader-meadow.ts';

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

test('bicubic crossfade filters both banks with five wrapped premultiplied taps', () => {
  const helper = SKY_BASE_GLSL.split('vec4 cloudFetchBicubic')[1]!.split('vec4 cloudLayerFetch')[0]!;
  assert.equal((helper.match(/textureLod\(tex,/g) || []).length, 5);
  assert.match(helper, /textureSize\(tex, 0\)/);
  assert.match(helper, /w0 = f \* \(-0.5/);
  assert.match(helper, /w3 = f \* f \* \(-0.5/);
  assert.match(helper, /c = clamp\(c \/ \(center/);
  assert.match(helper, /c.rgb = min\(c.rgb, vec3\(c.a\)\)/);
  assert.equal((helper.match(/fract\(/g) || []).length, 6);
  assert.match(helper, /0.5 \/ res.y, 1.0 - 0.5 \/ res.y/);
  for (const bank of ['Layer', 'Prev']) for (const i of [0]) {
    assert.ok(SKY_BASE_GLSL.includes(`cloudFetchBicubic(uCloud${bank}${i}, uv)`));
  }
  assert.match(SKY_BASE_GLSL, /if \(i == 2\) return texture\(uCloudLayer2, uv\)/);
  assert.match(SKY_BASE_GLSL, /if \(f >= 0.999\) return current;\s*vec4 previous/);
});

test('horizon extinction and localized haze preserve clear upper sky', () => {
  assert.ok(SKY_BASE_GLSL.includes('smoothstep(0.004, mix(0.085, 0.13, clamp(uHaze * 0.5, 0.0, 1.0)), el)'));
  assert.match(SKY_BASE_GLSL, /s \*= mix\(layerFade, 1.0, sculpt\) \* horizonVis/);
  assert.match(SKY_BASE_GLSL, /0.32 \* smoothstep\(0.55, 1.0, uHaze\)/);
  assert.match(SKY_BASE_GLSL, /exp\(-max\(d.y, 0.0\) \* 32.0\)/);
  assert.match(SKY_BASE_GLSL, /float lowHaze = min\(0.96, 1.0 - \(1.0 - horizonMist\) \* \(1.0 - valleyMist\)\)/);
  assert.match(SKY_BASE_GLSL, /col = mix\(col, uGroundFog.rgb, lowHaze\)/);
  assert.ok(0.32 * Math.exp(-0.12 * 32) < 0.01);
});

test('cloud normals ramp continuously after both density captures', () => {
  for (const fragment of [HERO_FRAGMENT, PUFF_FRAGMENT]) {
    assert.doesNotMatch(fragment, /dens > 0.18/);
    assert.match(fragment, /!haveEdgeN && dens > 0.04/);
    assert.match(fragment, /!haveCoreN && dens > 0.30/);
    assert.match(fragment, /smoothstep\(0.0, 0.25, opacity - edgeOpacity\)/);
    assert.match(fragment, /smoothstep\(0.0, 0.35, opacity - coreOpacity\)/);
    assert.match(fragment, /N = haveEdgeN \? normalize\(mix\(edgeN, coreN, coreWeight\)\)/);
    assert.doesNotMatch(fragment, /mix\(vec3\(0.0, 1.0, 0.0\), edgeN/);
    assert.match(fragment, /rimF = edgeWeight \* pow\(1.0 - clamp\(dot\(N,/);
  }
  assert.ok(HERO_FRAGMENT.includes('exp(-max(hazeOD(t, dir.y), t / 18000.0))'));
  assert.match(PUFF_FRAGMENT, /float dens = clamp\(-d \/ edgeF, 0.0, 1.0\) \* wr/);
});

test('meadow sky converges to the distant ground fog target', () => {
  assert.match(MEADOW_BASE_FRAG, /vec3 horizonFog = mix\(uGroundFog.rgb, stageHaze\(rd\) \+ uGlow \* 0.06, hw\)/);
  assert.match(MEADOW_BASE_FRAG, /col = mix\(col, horizonFog, hw\)/);
  assert.match(MEADOW_BASE_FRAG, /float hw = 1.0 - smoothstep\(0.004, mix\(0.085, 0.13/);
});

test('hero and near crossfades use bilinear sampling without bicubic ringing', () => {
  for (const bank of ['Layer', 'Prev']) for (const i of [1, 3]) {
    assert.ok(SKY_BASE_GLSL.includes(`textureLod(uCloud${bank}${i}, uv, 0.0)`));
    assert.ok(!SKY_BASE_GLSL.includes(`cloudFetchBicubic(uCloud${bank}${i}`));
  }
});

test('cloud bake outputs keep normalized bounds on half-float targets', () => {
  assert.match(HERO_FRAGMENT, /outColor = clamp\(o, 0.0, 1.0\)/);
  assert.match(PUFF_FRAGMENT, /outColor = clamp\(acc \* uAlphaScale, 0.0, 1.0\)/);
  assert.match(CIRRUS_FRAGMENT, /outColor = clamp\(vec4\(0.30, 0.88, 0.45, 1.0\) \* a, 0.0, 1.0\)/);
});
