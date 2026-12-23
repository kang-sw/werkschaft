import test from 'node:test';
import assert from 'node:assert/strict';
import { HERO_FRAGMENT, PUFF_FRAGMENT, CIRRUS_FRAGMENT, NOISE_FRAGMENT, SHADOW_FRAGMENT } from './sky-shaders-bake.ts';
import { SKY_BASE_GLSL, LAYERS } from './sky-shaders-contract.ts';
import { MEADOW_BASE_FRAG } from '../companion-stage/shader-meadow.ts';

import {TRANSMITTANCE_FRAGMENT, MULTIPLE_FRAGMENT, VIEW_FRAGMENT} from './sky-shaders-air.ts';
import {LAKE_FS} from './ground-meadow-shaders-extra.ts';

test('atmospheric passes integrate extinction, higher orders, and distance to the cloud', () => {
  assert.ok(TRANSMITTANCE_FRAGMENT.includes('rayleigh * exp(-h / 8.0)'));
  assert.ok(TRANSMITTANCE_FRAGMENT.includes('ozone * max'));
  assert.ok(MULTIPLE_FRAGMENT.includes('12.0-feedback'));
  assert.ok(VIEW_FRAGMENT.includes('textureLod(uMulti'));
  assert.ok(VIEW_FRAGMENT.includes('if (aerial)'));
  assert.ok(SKY_BASE_GLSL.includes('skyRadiance(uCloudLayer2'));
  assert.ok(LAKE_FS.includes('sampleBakedSky(up)'));
});

test('complete strata cover the ray with HDR scattering and Beer transmittance', () => {
  for (const fragment of [HERO_FRAGMENT, PUFF_FRAGMENT]) {
    assert.ok(fragment.includes('i<uQuality.x'));
    assert.ok(fragment.includes('float ds = (end-start)/count'));
    assert.ok(fragment.includes('hgLobe(mu,-0.29)'));
    assert.ok(fragment.includes('float beer = exp(-tau)'));
    assert.ok(fragment.includes('L += T*a*mix(air,scatter,tr)'));
    assert.ok(fragment.includes('T *= 1.0-a'));
    assert.ok(fragment.includes('if (T < 0.001) break'));
    assert.ok(fragment.includes('return vec4(L,T)'));
    assert.ok(fragment.includes('sqrt(max(L,vec3(0.0))/16.0)+dither'));
  }
});

test('curl-warped Perlin-Worley shapes cast their own two-channel shadows', () => {
  for (const token of ['worley(p', 'gnoise(p', 'vec2 curl']) assert.ok(NOISE_FRAGMENT.includes(token));
  for (const [source, name] of [[HERO_FRAGMENT, 'towerDensity'], [PUFF_FRAGMENT, 'lowDensity']] as const) {
    const start = source.indexOf('float ' + name);
    assert.ok(start >= 0);
    const definition = source.slice(start, source.indexOf('\n}', start)+2);
    assert.ok(SHADOW_FRAGMENT.includes(definition));
    assert.ok(SHADOW_FRAGMENT.includes(name + '(vec3('));
    assert.ok(source.includes('warp.ba'));
  }
  assert.ok(SHADOW_FRAGMENT.includes('max(uLight.y,0.035)'));
});

test('elevated formations keep their own flat base and skip the air below it', () => {
  assert.match(HERO_FRAGMENT, /float bottom = p\.y-shape\.w;\s+if \(bottom < -190\.0\) continue;/);
  assert.match(HERO_FRAGMENT, /float near = max\(mid-halfSpan,\(uHeroB\[j\]\.w-190\.0-uRefAltitude\)\/y\);/);
  assert.match(HERO_FRAGMENT, /if \(start >= end \|\| visible <= 0\.0\) \{ outColor = vec4\(0,0,0,1\); return; \}/);
});

test('all cached sky layers close a full turn and decode aligned banks before compositing', () => {
  for (const layer of LAYERS) assert.equal(layer.period, 2*Math.PI);
  for (const source of [CIRRUS_FRAGMENT, HERO_FRAGMENT, PUFF_FRAGMENT]) {
    assert.ok(source.includes('mod(pixel.x + uBakedPhase*uRes.x,uRes.x)'));
    assert.ok(source.includes('storeCloud('));
  }
  assert.ok(CIRRUS_FRAGMENT.includes('float fiber'));
  for (const shift of ['uLayerShift', 'uPreviousShift']) assert.ok(SKY_BASE_GLSL.includes('uv + vec2(' + shift));
  const mix = SKY_BASE_GLSL.indexOf('mix(previous, current, f)');
  for (const bank of ['previous', 'current']) {
    const decode = SKY_BASE_GLSL.indexOf('decodeCloud(' + bank);
    assert.ok(decode > 0 && decode < mix);
  }
  assert.ok(SKY_BASE_GLSL.includes('col = layer.rgb + layer.a*col'));
  assert.ok(SKY_BASE_GLSL.includes('return vec4(col,1.0-T)'));
});

test('meadow sky converges to the distant ground fog target', () => {
  assert.match(MEADOW_BASE_FRAG, /vec3 horizonFog = mix\(uGroundFog.rgb, stageHaze\(rd\) \+ uGlow \* 0.06, hw\)/);
  assert.match(MEADOW_BASE_FRAG, /col = mix\(col, horizonFog, hw\)/);
  assert.match(MEADOW_BASE_FRAG, /float hw = 1.0 - smoothstep\(0.004, mix\(0.085, 0.13/);
});
