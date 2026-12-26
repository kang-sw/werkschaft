import test from 'node:test';
import assert from 'node:assert/strict';
import {createSkyBase, createSkyBaseAsync} from './sky-base.ts';
import {createSkyFade, createSkyFrameClock} from './sky-fade.ts';
import {createUnitTargets, warmUpDimensions, warmUpUnit, supportsHiResTier, selectInitialTier, evaluateTierCandidate,
  TIER_PROMOTE_PIXELS, TIER_DEMOTE_PIXELS, TIER_HOLD_MS, TIER_MIN_GL_SIZE} from './sky-tier.ts';
import {resolveSkyProfile, ABOVE_CLOUD_SEA_ENABLED_LAYERS} from './sky-profile.ts';
import type {ConcreteSkyArchetypeId} from './types.ts';
import {SKY_BASE_GLSL, SNIPPET_UNIFORMS} from './sky-shaders-contract.ts';
import type {SkyLayerName} from './sky-profile.ts';
import {MORPH_FADE, QUALITY, TRANSITION_FADE, seedOffsetsFor, archetypeTraits, resolveArchetype, SWEEP_REF_M, RISE_SPEED, SHADOW_UNIT} from './sky-presets.ts';
import type {SkyParams, SkySnapshot, SkyUnit} from './sky-engine-types.ts';
import {createSkySnapshots} from './sky-bake-setup.ts';
import {phaseDelta} from './sky-draw.ts';
import {fakeGL} from './testing/sky-fixture.ts';
import type {GLCall} from './testing/sky-fixture.ts';

const uniformName = (call: GLCall) => (call.args[0] as {name: string}).name;
const draws = (calls: GLCall[]) => calls.filter(c => c.name === 'drawArrays');
const uploads = (calls: GLCall[], name: string) => calls.filter(c => c.name.startsWith('uniform') && uniformName(c) === name);

function settle(sky: ReturnType<typeof createSkyBase>) {
  for (let frame = 0; frame < 1000 && sky.isTransitioning(); frame++) sky.stepBake(0.1, frame / 10);
  assert.equal(sky.isTransitioning(), false);
}

test('viewport thresholds use uncapped physical pixels and hysteresis', () => {
  assert.deepEqual([TIER_PROMOTE_PIXELS, TIER_DEMOTE_PIXELS, TIER_HOLD_MS, TIER_MIN_GL_SIZE],
    [2_900_000, 2_400_000, 1500, 4096]);
  assert.equal(selectInitialTier(1920, 1080, 1, true), 1);
  assert.equal(selectInitialTier(2560, 1440, 1, true), 2);
  assert.equal(selectInitialTier(1280, 720, 2, true), 2);
  assert.equal(selectInitialTier(3840, 2160, 2, false), 1);
  assert.equal(selectInitialTier(2900, 1000, 1, true), 2);
  for (const [pixels, promote, demote] of [[2_399_999, 1, 1], [2_400_000, 1, 1], [2_400_001, 1, 2],
    [2_899_999, 1, 2], [2_900_000, 2, 2], [2_900_001, 2, 2]] as const) {
    assert.equal(evaluateTierCandidate(1, pixels, 1, 1, true), promote);
    assert.equal(evaluateTierCandidate(2, pixels, 1, 1, true), demote);
    assert.equal(evaluateTierCandidate(2, pixels, 1, 1, false), 1);
  }
});

test('hi-res requires texture size and both viewport dimensions, including typed arrays', () => {
  for (const [size, dims, supported] of [
    [4096, [4096, 4096], true], [8192, new Int32Array([8192, 4096]), true],
    [4095, [8192, 8192], false], [8192, [4095, 8192], false], [8192, [8192, 4095], false],
    [8192, null, false], [8192, 8192, false], [8192, [], false], [8192, {0: 4096}, false],
  ] as const) {
    const gl = {MAX_TEXTURE_SIZE: 1, MAX_VIEWPORT_DIMS: 2,
      getParameter: (key: number) => key === 1 ? size : dims} as unknown as WebGL2RenderingContext;
    assert.equal(supportsHiResTier(gl), supported);
  }
});

test('tier switches replace only A/B/S, retain noise/programs, and release each target once', () => {
  const {gl, calls} = fakeGL();
  const sky = createSkyBase(gl, {morphTickMode: 'off'});
  const noise = sky.getPackNoiseTexture();
  sky.stepBake(0, 0);
  const totalTargets: WebGLTexture[] = calls.filter(c => c.name === 'texStorage2D').map(c => c.texture!);
  for (const tier of [2, 1] as const) {
    calls.length = 0;
    sky.setTier(tier);
    assert.equal(sky.getProfile().tier, tier);
    assert.equal(sky.getPackNoiseTexture(), noise);
    for (const name of ['createProgram', 'compileShader', 'texStorage3D', 'texImage3D', 'generateMipmap', 'bufferData'])
      assert.equal(calls.filter(c => c.name === name).length, 0, name);
    assert.equal(calls.filter(c => c.name === 'texStorage2D').length, 12);
    assert.equal(calls.filter(c => c.name === 'deleteTexture').length, 12);
    assert.equal(calls.filter(c => c.name === 'deleteFramebuffer').length, 12);
    totalTargets.push(...calls.filter(c => c.name === 'texStorage2D').map(c => c.texture!));
    assert.equal(sky.isTransitioning(), true);
    assert.equal(calls.filter(c => c.name === 'blitFramebuffer').length, 4, 'the settled B of each unit is copied');
    assert.equal(draws(calls).length, 0, 'no preview or bake is drawn over the copied sky');
    calls.length = 0;
    sky.setTier(tier);
    assert.equal(calls.length, 0, 'same tier is a complete no-op');
  }
  calls.length = 0;
  sky.dispose();
  const deleted = calls.filter(c => c.name === 'deleteTexture').map(c => c.args[0]);
  assert.equal(deleted.filter(t => totalTargets.includes(t as WebGLTexture)).length, 16);
  assert.equal(new Set(deleted).size, deleted.length);

  const compact = fakeGL(), rail = createSkyBase(compact.gl, {profile: 'rail-compact'});
  compact.calls.length = 0;
  rail.setTier(2);
  assert.equal(rail.getProfile().tier, 1);
  assert.equal(compact.calls.length, 0);
  rail.dispose();
});

test('setTier never rebinds deleted sky textures and keeps unrelated bindings', () => {
  const {gl, calls} = fakeGL({trackTextures: true});
  const sky = createSkyBase(gl, {morphTickMode: 'off'});
  sky.stepBake(0, 0);
  const skyTargets = calls.filter(c => c.name === 'texStorage2D').map(c => c.texture!);
  assert.ok(skyTargets.length >= 2);
  const external = gl.createTexture()!;
  // A host that just drew the sky leaves its textures bound on units 0/1;
  // the unrelated texture stands in for any external binding on those units.
  gl.activeTexture(gl.TEXTURE0);
  gl.bindTexture(gl.TEXTURE_2D, skyTargets[0]!);
  gl.activeTexture(gl.TEXTURE1);
  gl.bindTexture(gl.TEXTURE_2D, skyTargets[1]!);
  gl.bindTexture(gl.TEXTURE_3D, external);
  // Each unit holds its OWN binding. This guards the fixture's contiguous
  // TEXTUREn constants: if TEXTURE1 collapsed onto unit 0, the bind above would
  // have overwritten unit 0's 2D slot and this assertion would fail.
  gl.activeTexture(gl.TEXTURE0);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_2D), skyTargets[0]);
  gl.activeTexture(gl.TEXTURE1);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_2D), skyTargets[1]);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_3D), external);
  assert.equal(gl.getError(), gl.NO_ERROR);
  calls.length = 0;
  sky.setTier(2);
  assert.equal(sky.getProfile().tier, 2);
  const deleted = new Set(calls.filter(c => c.name === 'deleteTexture').map(c => c.args[0] as WebGLTexture));
  assert.ok(deleted.has(skyTargets[0]!) && deleted.has(skyTargets[1]!));
  // No deleted texture is rebound, and no error is left behind for the next
  // getError() reader (a shader pack upload) to misread as its own failure.
  assert.deepEqual(calls.filter(c => c.name === 'bindTexture' && deleted.has(c.args[1] as WebGLTexture)), []);
  assert.equal(gl.getError(), gl.NO_ERROR);
  // BOTH saved units were sanitized: the deleted sky bindings are nulled on
  // unit 0 AND unit 1, while the unrelated binding survived on its unit.
  gl.activeTexture(gl.TEXTURE0);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_2D), null);
  gl.activeTexture(gl.TEXTURE1);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_2D), null);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_3D), external);
  sky.dispose();
});

test('sync and async tier-2 cold starts allocate once and warm up with baseline LOD before LINEAR upscale', async () => {
  for (const create of [createSkyBase, createSkyBaseAsync]) {
    const {gl, calls} = fakeGL();
    const sky = await create(gl, {tier: 2, morphTickMode: 'off'});
    const allocated = calls.filter(c => c.name === 'texStorage2D');
    assert.equal(allocated.length, 16);
    assert.deepEqual(allocated.map(c => c.args.slice(3)), [
      ...Array(3).fill([1024, 256]), ...Array(3).fill([4096, 1024]),
      ...Array(3).fill([2048, 512]), ...Array(3).fill([256, 256]),
      [128, 48], [32, 16], [192, 128], [192, 128],
    ]);
    const attachment = new Map(calls.filter(c => c.name === 'framebufferTexture2D').map(c => [c.args[3], c.framebuffer]));
    const fbForTarget = (i: number) => attachment.get(allocated[i]!.texture);
    calls.length = 0;
    sky.stepBake(0, 0);
    assert.equal(sky.getDebugInfo().bakePxThisFrame, 163_840);
    assert.equal(calls.filter(c => c.name === 'texStorage2D').length, 0);
    assert.deepEqual(uploads(calls, 'uRes').map(c => c.args.slice(1)),
      [[256, 64], [512, 128], [512, 128], [128, 128]]);
    assert.deepEqual(uploads(calls, 'uTexelRad').map(c => c.args[1]), [0.0124, 0.006, 0.006]);
    assert.ok(draws(calls).every(c => [2, 5, 8, 11, 12, 13, 14].map(fbForTarget).includes(c.framebuffer)));
    assert.deepEqual(calls.filter(c => c.name === 'viewport').slice(3, 7).map(c => c.args),
      [[0, 0, 257, 65], [0, 0, 513, 129], [0, 0, 513, 129], [0, 0, 129, 129]]);
    const blits = calls.filter(c => c.name === 'blitFramebuffer');
    assert.deepEqual(blits.map(c => c.args), [
      [0, 0, 256, 64, 0, 0, 1024, 256, gl.COLOR_BUFFER_BIT, gl.LINEAR],
      [0, 0, 512, 128, 0, 0, 4096, 1024, gl.COLOR_BUFFER_BIT, gl.LINEAR],
      [0, 0, 512, 128, 0, 0, 2048, 512, gl.COLOR_BUFFER_BIT, gl.LINEAR],
      [0, 0, 128, 128, 0, 0, 256, 256, gl.COLOR_BUFFER_BIT, gl.LINEAR],
    ]);
    for (const [read, draw] of [[2, 1], [5, 4], [8, 7], [11, 10]]) {
      assert.ok(calls.some(c => c.name === 'bindFramebuffer' && c.args[0] === gl.READ_FRAMEBUFFER && c.args[1] === fbForTarget(read!)));
      assert.ok(calls.some(c => c.name === 'bindFramebuffer' && c.args[0] === gl.DRAW_FRAMEBUFFER && c.args[1] === fbForTarget(draw!)));
    }
    assert.ok(calls.some(c => c.name === 'bindFramebuffer' && c.args[0] === gl.READ_FRAMEBUFFER && c.args[1] === null));
    assert.ok(calls.some(c => c.name === 'bindFramebuffer' && c.args[0] === gl.DRAW_FRAMEBUFFER && c.args[1] === null));
    assert.ok(calls.some(c => c.name === 'disable' && c.args[0] === gl.SCISSOR_TEST));
    sky.dispose();
  }
});

test('batching respects row breaks, clipped tiles and per-frame budgets', () => {
  const {gl, calls} = fakeGL();
  const layers = resolveSkyProfile().layers.map(layer => ({...layer, w: 145, h: 79}));
  const sky = createSkyBase(gl, {profile: {layers, burstTiles: 4}, enabledLayers: ['cirrus'], morphTickMode: 'off'});
  sky.setReducedMotion(true);
  sky.stepBake(0, 0);
  function bake() {
    calls.length = 0;
    sky.stepBake(0, 0);
    const strips = calls.filter(c => c.name === 'scissor').slice(0, draws(calls).length);
    return strips.map(c => c.args);
  }
  assert.deepEqual(bake(), [[0, 0, 145, 64], [0, 64, 64, 15]]);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 145 * 64 + 64 * 15);
  assert.deepEqual(bake(), [[64, 64, 81, 15]]);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 81 * 15);
  assert.equal(sky.isTransitioning(), false);
  sky.dispose();
});

test('frame-counted bursts progress at full=4 / compact=2 tiles even at zero dt, then settle in reduced motion', () => {
  for (const profile of ['full', 'rail-compact'] as const) {
    for (const dt of [0, 1 / 30, 1 / 6]) {
      const {gl, calls} = fakeGL(), sky = createSkyBase(gl, {profile, morphTickMode: 'slow'});
      sky.setReducedMotion(true);
      sky.stepBake(0, 0);
      let frames = 0;
      while (sky.isTransitioning() && frames < 500) {
        calls.length = 0;
        sky.stepBake(dt, ++frames * dt);
        const count = profile === 'full' ? 4 : 2;
        assert.equal(draws(calls).length, 1, 'aligned tiles share a horizontal strip');
        assert.equal(sky.getDebugInfo().bakePxThisFrame, count * 64 * 64);
        assert.equal(sky.getDebugInfo().compositePxThisFrame, 0);
      }
      assert.equal(frames, profile === 'full' ? 148 : 58);
      assert.equal(sky.isTransitioning(), false);
      calls.length = 0;
      sky.stepBake(0, 10);
      assert.equal(draws(calls).length, 0);
      sky.dispose();
    }
  }
});

function scheduler(profileId: 'full' | 'rail-compact' = 'full', mode = 'normal',
  enabled: readonly SkyLayerName[] = ABOVE_CLOUD_SEA_ENABLED_LAYERS, frameDt = 1 / 30,
  ambientMotionScale?: () => number) {
  const {gl, calls} = fakeGL();
  const profile = resolveSkyProfile(profileId, enabled);
  const units: (SkyUnit | null)[] = profile.enabledMask.map((on, i) => on && i !== 2 ? createUnitTargets(gl, profile, i) : null);
  const params = {quality: 'balanced', morphTickMode: mode} as SkyParams;
  let baked = 0;
  const makeSnap = (_index: number, quality: string, lead: number): SkySnapshot => ({
    preset: 'summer', weather: 'partly_cloudy', seed: 42, archetype: 'high_cirrus_scattered',
    resolvedArchetype: 'high_cirrus_scattered', seedOff: seedOffsetsFor(42),
    traits: archetypeTraits('high_cirrus_scattered', 0.4, 'partly_cloudy'), sunW: [0, 1, 0],
    coverage: 0.4, base: 1250, quality, scroll: lead, bakedPhase: 0, timestamp: 0, shadowPhases: [0,0],
    refAltitude: 0, light: [0,1,0], atmosphere: [1,0,0],
  });
  for (const unit of units) if (unit) unit.snap = makeSnap(unit.index, 'balanced', 0);
  const fadeCtx = {profile, units, params, frameDt, makeSnap, differs: () => false,
    bakeStage(unit: SkyUnit, count: number) {
      const consumed = Math.min(count, unit.totalTiles - unit.stage!.done);
      unit.stage!.done += consumed; baked += consumed;
      return consumed;
    }};
  if (ambientMotionScale) Object.defineProperty(fadeCtx, 'ambientMotionScale', {get: ambientMotionScale});
  const fade = createSkyFade(fadeCtx);
  return {profile, params, units, unit: units.find((u): u is SkyUnit => !!u)!, fade, calls,
    get baked() { return baked; }};
}

test('frame clock EMA covers 6 fps, preserves zero dt, and clamps pauses', () => {
  const clock = createSkyFrameClock();
  for (let i = 0; i < 160; i++) clock.frameDelta(1 / 6, i / 6);
  assert.ok(Math.abs(clock.frameDt - 1 / 6) < 0.000001);
  const before = clock.frameDt;
  assert.equal(clock.frameDelta(0, 30), 0);
  assert.equal(clock.frameDt, before);
  assert.equal(clock.frameDelta(10, 40), 0.25);
  assert.equal(clock.frameDelta(-1, 41), 0);
  assert.equal(clock.frameDelta(Number.NaN, 41.125), 0.125);
});

test('snapshots retain rise-speed scroll prediction after scheduler extraction', () => {
  const params = {preset: 'summer', weather: 'partly_cloudy', seed: 42, archetype: 'high_cirrus_scattered', coverage: 0.4} as SkyParams;
  const snapshots = createSkySnapshots({params, profile: resolveSkyProfile(), theta: [0, 0, 0, 0], timestamp: 10, light: [0,1,0],
    sunW: [0, 1, 0], evo: 10, effectiveCloudBase: () => 1250, resolvedArchetype: () => 'high_cirrus_scattered'});
  assert.ok(Math.abs(snapshots.makeSnap(0, 'balanced', 2).scroll - 12 * RISE_SPEED) < 1e-10);
});

test('ambient debt follows elapsed time at 30 and 6 fps with per-frame tile caps', () => {
  for (const profile of ['full', 'rail-compact'] as const) for (const mode of ['slow', 'normal']) for (const dt of [1 / 30, 1 / 6]) {
    const h = scheduler(profile, mode, ['hero'], dt);
    const frames = Math.round(1 / dt);
    const rate = h.profile.ambientTilesPerSec[mode === 'slow' ? 'slow' : 'normal'];
    for (let frame = 0; frame < frames; frame++) {
      const before = h.baked;
      h.fade.runBakes(dt);
      assert.ok(h.baked - before <= Math.ceil(h.profile.ambientTilesPerSec.normal / 6));
    }
    assert.ok(h.baked <= rate && rate - h.baked < h.profile.burstTiles);
  }
  const idle = scheduler('full', 'off', ['hero']);
  for (let i = 0; i < 30; i++) idle.fade.runBakes(1);
  idle.params.morphTickMode = 'slow';
  idle.fade.runBakes(1 / 30);
  assert.equal(idle.baked, 0, 'idle time cannot hoard ambient tile debt');
  for (let i = 0; i < 10; i++) idle.fade.runBakes(0);
  assert.equal(idle.baked, 0, 'ambient work is paused at zero dt');
});

test('lead predicts bake completion plus half fade at 30/6 fps, including cirrus waiting for a prior fade', () => {
  for (const dt of [1 / 30, 1 / 6]) for (const burst of [false, true]) for (const waiting of [false, true]) {
    const h = scheduler('full', 'normal', ABOVE_CLOUD_SEA_ENABLED_LAYERS, dt);
    if (waiting) { h.unit.fade = 0.1; h.unit.fadeDur = 5; }
    h.fade.startStage(h.unit, burst);
    const stage = h.unit.stage!, lead = stage.lead;
    const rate = h.profile.ambientTilesPerSec.normal;
    const bakeSec = burst ? Math.ceil(h.unit.totalTiles / h.profile.burstTiles) * dt : h.unit.totalTiles / rate;
    const fadeSec = burst ? TRANSITION_FADE : MORPH_FADE.normal;
    const remaining = waiting ? 0.9 * 5 : 0;
    assert.equal(lead, Math.max(bakeSec, remaining) + fadeSec / 2);
    let elapsed = 0;
    for (let frame = 0; frame < 1000; frame++) {
      h.fade.updateFades(dt);
      // Stop at this stage's half-fade before allowing any later ambient stage.
      if (h.unit.snap === stage.snap && h.unit.fade >= 0.5) break;
      h.fade.runBakes(dt);
      elapsed += dt;
    }
    assert.equal(h.unit.snap, stage.snap);
    assert.ok(Math.abs(elapsed - lead) <= dt * 2, JSON.stringify({dt, burst, waiting, elapsed, lead}));
  }
});

test('completed S waits during crossfade and promotion rotates exactly three targets without GPU draws', () => {
  const h = scheduler();
  h.unit.totalTiles = 1;
  h.unit.fade = 0.1; h.unit.fadeDur = 4;
  const {A, B, S} = h.unit;
  h.fade.startStage(h.unit, false);
  const snap = h.unit.stage!.snap;
  h.fade.runBakes(0.1);
  assert.equal(h.unit.stage, null);
  assert.equal(h.unit.pendingPromote, true);
  assert.equal(h.unit.pendingSnap, snap);
  assert.equal(h.unit.pendingFadeDur, MORPH_FADE.normal);
  assert.deepEqual([h.unit.A, h.unit.B, h.unit.S], [A, B, S]);
  h.calls.length = 0;
  h.fade.updateFades(0.1);
  assert.deepEqual([h.unit.A, h.unit.B, h.unit.S], [A, B, S]);
  h.fade.updateFades(4);
  assert.equal(h.unit.pendingPromote, false);
  assert.deepEqual([h.unit.A, h.unit.B, h.unit.S], [B, S, A]);
  assert.equal(h.unit.fade, 0);
  assert.equal(h.unit.snap, snap);
  assert.equal(h.calls.length, 0, 'fade stepping performs no GL calls');
});

test('a finished burst waits for the running fade at its own pace, and pending bursts stay transitioning', () => {
  const h = scheduler();
  h.unit.totalTiles = 1;
  h.unit.fade = 0.2; h.unit.fadeDur = 5;
  h.fade.startStage(h.unit, true);
  assert.equal(h.fade.isTransitioning(), true);
  h.fade.runBakes(0);
  h.fade.updateFades(1);
  assert.equal(h.unit.fadeDur, 5);
  assert.equal(h.unit.fade, 0.4, 'the visible crossfade is never rushed');
  assert.equal(h.unit.pendingPromote, true);
  assert.equal(h.unit.pendingBurst, true);
  assert.equal(h.fade.isTransitioning(), true);
  h.fade.setReducedMotion(true);
  assert.equal(h.unit.fade, 1);
  assert.equal(h.unit.pendingPromote, false);
  assert.equal(h.fade.isTransitioning(), false);
});

test('reduced motion cancels ambient work, snaps current fades, and preserves real zero-dt bursts', () => {
  const h = scheduler();
  h.fade.runBakes(0.1);
  assert.equal(h.unit.stage?.burst, false);
  assert.equal(h.fade.isTransitioning(), false, 'ambient stages run at idle cadence');
  h.unit.fade = 0.2; h.unit.fadeDur = 4;
  h.fade.setReducedMotion(true);
  assert.equal(h.unit.stage, null);
  assert.equal(h.unit.fade, 1);
  h.fade.runBakes(0);
  assert.equal(h.unit.stage, null);
  h.fade.startStage(h.unit, true);
  const before = h.baked;
  h.fade.runBakes(0);
  assert.equal(h.baked - before, 4);
  assert.equal(h.fade.isTransitioning(), true);
  for (let i = 0; i < 100 && h.fade.isTransitioning(); i++) h.fade.runBakes(0);
  assert.equal(h.unit.fade, 1);
  assert.equal(h.fade.isTransitioning(), false);
});

test('weather, time, seed and archetype changes all burst into S at full quality without previews', () => {
  const {gl, calls} = fakeGL();
  const initial = {seed: 42, archetype: 'high_cirrus_scattered' as const, weather: 'partly_cloudy' as const,
    coverage: 0.5, cloudBaseM: 1200, tod: 'day' as const};
  const sky = createSkyBase(gl, {...initial, profile: 'rail-compact', enabledLayers: ['cirrus'], morphTickMode: 'off'});
  settle(sky);
  for (const patch of [{coverage: 0.55}, {cloudBaseM: 1300}, {weather: 'overcast' as const, coverage: 0.51},
    {tod: 'golden' as const}, {seed: 43}, {archetype: 'mega_anvil' as const}]) {
    calls.length = 0;
    sky.applyWeatherState({...initial, ...patch});
    assert.equal(sky.isTransitioning(), true, 'queued parameter change is visible before its first bake');
    sky.stepBake(0, 0);
    assert.equal(sky.getDebugInfo().bakePxThisFrame, 2 * 64 * 64, 'updates never call previewAll');
    assert.equal(uploads(calls, 'uRes').length, 1, 'both cirrus tiles fit on one strip');
    assert.ok(uploads(calls, 'uQuality').every(c => c.args.slice(1).join() === QUALITY.balanced.join()));
    settle(sky);
  }
  // Reapplying identical weather does no work.
  sky.applyWeatherState(initial);
  settle(sky);
  calls.length = 0;
  sky.applyWeatherState(initial);
  sky.stepBake(0, 0);
  assert.equal(draws(calls).length, 0);
  sky.dispose();
});

test('weather invalidation compares resolved archetypes before resetting defaults', () => {
  const {gl, calls} = fakeGL();
  const seed = 42;
  const archetype = resolveArchetype(seed, 'auto', 'partly_cloudy') as ConcreteSkyArchetypeId;
  const sky = createSkyBase(gl, {seed, archetype, enabledLayers: ['cirrus'], morphTickMode: 'off'});
  settle(sky);
  calls.length = 0;
  sky.applyWeatherState({seed, archetype: 'auto'});
  sky.stepBake(0, 0);
  assert.equal(draws(calls).length, 0, 'raw archetype changes with the same resolution do not invalidate composition');
  const weather = (['clear', 'overcast', 'rain', 'snow'] as const).find(w => resolveArchetype(seed, 'auto', w) !== archetype)!;
  assert.ok(weather);
  calls.length = 0;
  sky.applyWeatherState({seed, archetype: 'auto', weather});
  sky.stepBake(0, 0);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 4 * 64 * 64, 'weather resolving a new archetype starts a full-quality bake');
  assert.ok(uploads(calls, 'uQuality').every(c => c.args.slice(1).join() !== '28,3,0'));
  sky.dispose();
});

const PREVIEW = '28,3,0';
const qualities = (calls: GLCall[]) => uploads(calls, 'uQuality').map(c => c.args.slice(1).join());

test('a completed sky never shows a preview or a partial bake: every change bakes fully off-screen, then crossfades', () => {
  const base = {seed: 42, archetype: 'high_cirrus_scattered' as const, weather: 'partly_cloudy' as const,
    season: 'summer' as const, tod: 'day' as const};
  const changes = {
    seed: {seed: 43}, archetype: {archetype: 'mega_anvil' as const}, tod: {tod: 'golden' as const},
    weather: {weather: 'snow' as const, season: 'winter' as const}, storm: {weather: 'thunderstorm' as const},
  };
  for (const profile of ['full', 'rail-compact'] as const) for (const [name, patch] of Object.entries(changes)) {
    const {gl, calls} = fakeGL();
    const sky = createSkyBase(gl, {...base, profile, morphTickMode: 'off'});
    let time = 0;
    const step = () => { calls.length = 0; time += 1 / 30; sky.stepBake(1 / 30, time); return sky.getDebugInfo(); };
    step();
    assert.ok(qualities(calls).includes(PREVIEW), 'the cold start paints a preview immediately');
    settle(sky);
    const shown = () => { const info = sky.getDebugInfo(); return [...info.layerTextures, info.shadowTexture]; };
    const before = shown(), light = sky.getEnvironmentFrame();
    const targets = new Map(calls.map(c => [c.texture, c.framebuffer]));
    assert.ok(targets.size > 0);
    sky.applyWeatherState({...base, ...patch});
    let tiles = 0, frames = 0;
    for (;;) {
      const info = step();
      assert.ok(!qualities(calls).includes(PREVIEW), name + ' never previews');
      assert.equal(calls.filter(c => c.name === 'blitFramebuffer' || c.name === 'clear').length, 0, name);
      tiles += info.bakePxThisFrame / (64 * 64);
      if (info.banks!.some(b => b && b.fade < 1)) break;
      assert.deepEqual(shown(), before, name + ' keeps the completed sky while baking');
      assert.deepEqual(sky.getEnvironmentFrame().sunColor, light.sunColor, name + ' keeps its light while baking');
      assert.ok(++frames < 400);
    }
    const total = profile === 'full' ? 592 : 116;
    assert.equal(tiles, total, name + ' bakes every tile of every layer before the first faded frame');
    // One shared, smooth crossfade: layers start together and never jump.
    let last = 0;
    for (let i = 0; i < 200 && sky.isTransitioning(); i++) {
      const fades = step().banks!.filter(b => !!b).map(b => b!.fade);
      assert.equal(new Set(fades).size, 1, name + ' layers fade as one scene');
      assert.ok(fades[0]! >= last && fades[0]! - last <= 1 / 30 / TRANSITION_FADE + 1e-9, name);
      last = fades[0]!;
    }
    assert.equal(last, 1);
    assert.equal(sky.isTransitioning(), false);
    sky.dispose();
  }
});

test('a newer request restarts only the off-screen bake; the visible pair and a running crossfade continue', () => {
  const {gl, calls} = fakeGL();
  const sky = createSkyBase(gl, {seed: 42, profile: 'rail-compact', morphTickMode: 'off'});
  settle(sky);
  const shown = () => sky.getDebugInfo().layerTextures.map(t => t);
  const before = shown();
  let time = 0;
  const step = () => { time += 1 / 30; sky.stepBake(1 / 30, time); return sky.getDebugInfo().banks!.filter(b => !!b).map(b => b!.fade); };
  sky.setSeed(43);
  for (let i = 0; i < 40; i++) step();
  sky.setSeed(44);
  calls.length = 0;
  for (let i = 0; i < 57; i++) { assert.ok(step().every(f => f === 1)); assert.deepEqual(shown(), before); }
  assert.ok(!qualities(calls).includes(PREVIEW));
  // Seed 43 was abandoned: the first faded frame already belongs to seed 44.
  let fades = step();
  assert.ok(fades.every(f => f < 1));
  for (let i = 0; i < 10; i++) fades = step();
  sky.setSeed(45);
  const during = shown();
  for (let i = 0; i < 60; i++) {
    const next = step();
    assert.ok(next.every((f, k) => f >= fades[k]!), 'a new request never rewinds or cuts the crossfade');
    assert.deepEqual(shown(), during);
    fades = next;
  }
  sky.dispose();
});

test('tier changes carry the visible sky over and refine it with one slow crossfade', () => {
  const {gl, calls} = fakeGL();
  const sky = createSkyBase(gl, {seed: 42, morphTickMode: 'off'});
  settle(sky);
  const phases = sky.getDebugInfo().banks!.map(b => b?.current);
  calls.length = 0;
  sky.setTier(2);
  assert.deepEqual(sky.getDebugInfo().banks!.map(b => b?.current), phases);
  assert.ok(calls.filter(c => c.name === 'blitFramebuffer').every(c => c.args[9] === gl.LINEAR));
  let faded = false;
  for (let i = 0; i < 1000 && sky.isTransitioning(); i++) {
    sky.stepBake(1 / 60, i / 60);
    faded ||= sky.getDebugInfo().banks!.some(b => b && b.fade > 0 && b.fade < 1);
  }
  assert.ok(faded);
  assert.ok(!qualities(calls).includes(PREVIEW));
  assert.equal(sky.isTransitioning(), false);
  sky.dispose();
});

test('ambient evolution bakes one complete layer off-screen before each slow crossfade', () => {
  const {gl, calls} = fakeGL();
  const sky = createSkyBase(gl, {seed: 42, profile: 'rail-compact', morphTickMode: 'slow'});
  settle(sky);
  let time = 0, baked = 0, cycles = 0;
  const debug = sky.getDebugInfo();
  let shown = [...debug.layerTextures, debug.shadowTexture];
  const start = debug.morphCycleCount;
  for (let i = 0; i < 6000 && cycles < 4; i++) {
    calls.length = 0;
    time += 1 / 6;
    sky.stepBake(1 / 6, time);
    assert.ok(!qualities(calls).includes(PREVIEW));
    const info = sky.getDebugInfo(), now = [...info.layerTextures, info.shadowTexture];
    baked += info.bakePxThisFrame / (64 * 64);
    now.forEach((tex, k) => {
      if (tex === shown[k]) return;
      assert.ok(info.banks![k]!.fade < 1, 'a promoted layer starts its crossfade from the old bank');
      cycles++;
    });
    shown = now;
    assert.equal(info.tilesDone <= info.tileCount, true);
  }
  assert.equal(cycles, 4);
  assert.ok(sky.getDebugInfo().morphCycleCount - start >= 4 && baked >= 116);
  sky.dispose();
});

test('weather-only changes inside the coverage tolerance rebake without previewing', () => {
  const {gl, calls} = fakeGL();
  const state = {seed: 42, archetype: 'high_cirrus_scattered' as const, coverage: 0.5, cloudBaseM: 1200};
  const sky = createSkyBase(gl, {...state, enabledLayers: ['cirrus'], morphTickMode: 'off', weather: 'partly_cloudy'});
  settle(sky);
  calls.length = 0;
  sky.applyWeatherState({...state, weather: 'overcast', coverage: 0.51});
  sky.stepBake(0, 0);
  assert.equal(sky.getDebugInfo().bakePxThisFrame, 4 * 64 * 64);
  assert.equal(uploads(calls, 'uRes').length, 1, 'four cirrus tiles fit on one strip');
  sky.dispose();
});

test('native and custom sampler layouts bind B/current, A/previous and per-unit fade weights', () => {
  const {gl, calls} = fakeGL();
  const sky = createSkyBase(gl, {enabledLayers: ['cirrus'], morphTickMode: 'off'});
  const allocated = calls.filter(c => c.name === 'texStorage2D').map(c => c.texture);
  const solid = calls.filter(c => c.name === 'texImage2D').map(c => c.texture);
  sky.stepBake(0, 0);
  for (const [first, previous, expectedEnd] of [[0, 5, 9], [0, 7, 11], [2, 7, 11]]) {
    calls.length = 0;
    assert.equal(sky.bindSamplers(gl, {} as WebGLProgram, first, previous), expectedEnd);
    const bindings = calls.filter(c => c.name === 'bindTexture' && c.args[0] === gl.TEXTURE_2D);
    assert.deepEqual(bindings.map(c => c.args[1]),
      [allocated[1], solid[0], allocated[5], solid[0], solid[1], allocated[0], solid[0], solid[0], solid[1]]);
    assert.deepEqual(calls.filter(c => c.name === 'activeTexture').slice(0, 9).map(c => Number(c.args[0]) - gl.TEXTURE0),
      [first!, first! + 1, first! + 2, first! + 3, first! + 4, previous!, previous! + 1, previous! + 2, previous! + 3]);
    for (const [i, name] of ['uCloudLayer0', 'uCloudLayer1', 'uCloudLayer2', 'uCloudLayer3', 'uCloudShadowMap'].entries())
      assert.equal(uploads(calls, name)[0]!.args[1], first! + i);
    for (const [i, name] of ['uCloudPrev0', 'uCloudPrev1', 'uCloudPrev3', 'uCloudShadowPrev'].entries())
      assert.equal(uploads(calls, name)[0]!.args[1], previous! + i);
    assert.deepEqual(uploads(calls, 'uCloudFade')[0]!.args.slice(1), [1, 1, 1, 1]);
  }
  // Finish the 64-tile initial burst, then start its crossfade.
  for (let i = 0; i < 16; i++) sky.stepBake(0, 0);
  calls.length = 0;
  sky.bindSamplers(gl, {} as WebGLProgram);
  assert.deepEqual(uploads(calls, 'uCloudFade')[0]!.args.slice(1), [0, 1, 1, 1]);
  const promotedBindings = calls.filter(c => c.name === 'bindTexture').map(c => c.args[1]);
  assert.equal(promotedBindings[0], allocated[2]);
  assert.equal(promotedBindings[5], allocated[1]);
  sky.setReducedMotion(true);
  calls.length = 0;
  sky.bindSamplers(gl, {} as WebGLProgram);
  assert.deepEqual(uploads(calls, 'uCloudFade')[0]!.args.slice(1), [1, 1, 1, 1]);
  assert.equal(sky.isTransitioning(), false);
  sky.dispose();
});

test('frozen-clock zero-dt frames settle completed bursts and fades without stalling isTransitioning', () => {
  const {gl} = fakeGL();
  const sky = createSkyBase(gl, {profile: 'rail-compact', enabledLayers: ['cirrus', 'hero', 'near', 'shadow']});
  for (let i = 0; i < 20; i++) sky.stepBake(1 / 30, i / 30);
  assert.equal(sky.isTransitioning(), true);
  // Freeze simulation time (e.g., ShaderPack pose capture): bursts finish and fades snap instead of wedging busy.
  for (let i = 0; i < 60 && sky.isTransitioning(); i++) sky.stepBake(0, 42);
  assert.equal(sky.isTransitioning(), false);
  sky.dispose();
});

test('single-tap shader contract exposes previous samplers and skips previous fetches at full fade', () => {
  for (const name of ['uCloudPrev0', 'uCloudPrev1', 'uCloudPrev3', 'uCloudShadowPrev', 'uCloudFade'])
    assert.ok(SNIPPET_UNIFORMS.includes(name));
  assert.match(SKY_BASE_GLSL, /if \(f >= 1\.0\) return current/);
  assert.match(SKY_BASE_GLSL, /return mix\(previous, current, f\)/);
  assert.match(SKY_BASE_GLSL, /float f = uCloudFade\.w/);
  assert.match(SKY_BASE_GLSL, /mix\(shadowBank\(uCloudShadowPrev/);
  assert.match(SKY_BASE_GLSL, /vec4 sampleBakedSkyRGBA\(vec3 dir\)/);
});

test('the same world ray reaches both banks through wind reversals and wrap during a real promotion', () => {
  const {gl, calls} = fakeGL();
  const sky = createSkyBase(gl, {enabledLayers: ['hero'], morphTickMode: 'normal', windSpeed: 30, windAngleDeg: 90});
  const layer = sky.getProfile().layers[1]!;
  sky.stepBake(0, 0);
  let displacement = 0, fading = 0, wraps = 0;
  const program = gl.createProgram()!;
  for (let i = 1; i <= 340; i++) {
    const wind = i < 115 ? 30 : -24;
    if (i === 115) sky.setParams({windAngleDeg: -90, windSpeed: 24});
    calls.length = 0;
    sky.stepBake(1/60, i/60);
    displacement -= wind * layer.sweep / (60 * SWEEP_REF_M * layer.period);
    const info = sky.getDebugInfo(), hero = info.banks![1]!;
    const delta = info.layerShifts[1]! - displacement;
    assert.ok(Math.abs(delta - Math.round(delta)) < 1e-10);
    if (info.morphCycleCount !== 1 || hero.fade >= 1) continue;
    sky.bindSamplers(gl, program);
    assert.notEqual(hero.current, hero.previous);
    assert.ok(hero.timestamp! > 0 && hero.timestamp! < i/60);
    for (const [name, phase] of [['uLayerShift', hero.current!], ['uPreviousShift', hero.previous!]] as const) {
      assert.ok(Number.isInteger(phase * layer.w));
      const offset = Number(uploads(calls, name)[0]!.args[2]);
      const error = offset + phase - displacement;
      assert.ok(Math.abs(error - Math.round(error)) < 1e-10);
      assert.ok(Math.abs(offset) < 0.01);
    }
    if (displacement > 0) wraps++;
    fading++;
  }
  assert.ok(fading > 60 && wraps > 0 && wraps < fading);
  sky.dispose();
});

test('the rail bakes a forward window that keeps following the drift instead of closing the circle', () => {
  assert.ok(Math.abs(phaseDelta(2.39, 0.01, 2.4) + 0.02) < 1e-12, 'a full turn is 2.4 atlas widths');
  assert.ok(Math.abs(phaseDelta(0.99, 0.01) + 0.02) < 1e-12);
  assert.ok(SNIPPET_UNIFORMS.includes('uLayerPeriod'));
  assert.match(SKY_BASE_GLSL, /uniform vec4 uLayerPeriod/);
  for (const profile of ['full', 'rail-compact'] as const) {
    const {gl, calls} = fakeGL();
    const sky = createSkyBase(gl, {seed: 42, profile, morphTickMode: 'normal', windSpeed: 30, windAngleDeg: 90});
    const wraps = calls.filter(c => c.name === 'texParameteri' && c.args[1] === gl.TEXTURE_WRAP_S).map(c => c.args[2]);
    assert.equal(wraps.filter(w => w === gl.MIRRORED_REPEAT).length, 9, 'three banks per cloud layer');
    if (profile === 'full') { sky.dispose(); continue; }
    const program = gl.createProgram()!, layers = sky.getProfile().layers;
    settle(sky);
    let turned = 0;
    for (let i = 1; i <= 6 * 600; i++) {
      const before = sky.getDebugInfo().layerShifts[3]!;
      sky.stepBake(1 / 6, 100 + i / 6);
      if (Math.abs(sky.getDebugInfo().layerShifts[3]! - before) > 1) turned++;
      calls.length = 0;
      sky.bindSamplers(gl, program);
      const periods = uploads(calls, 'uLayerPeriod')[0]!.args.slice(1);
      assert.deepEqual(periods, layers.map(l => l.period));
      assertCentred(sky, calls, i / 6);
    }
    assert.ok(turned > 0, 'the drift wrapped a full turn');
    sky.dispose();
  }
});

// The rail sees about 55 degrees, so 150 leave 47 on either side for drift between bakes.
function assertCentred(sky: ReturnType<typeof createSkyBase>, calls: GLCall[], sec: number) {
  const {layers} = sky.getProfile(), banks = sky.getDebugInfo().banks!;
  for (const name of ['uLayerShift', 'uPreviousShift']) {
    const shifts = uploads(calls, name)[0]!.args.slice(1).map(Number);
    // The outgoing bank is sampled only until its crossfade ends.
    shifts.forEach((shift, k) => assert.ok((name === 'uPreviousShift' && !(banks[k] && banks[k]!.fade < 1)) || Math.abs(shift) * layers[k]!.periodDeg < 47, `${name}[${k}] ${shift} at ${sec}s`));
  }
}

test('clouds never drift out of the rail window while ambient bakes are paused or off', () => {
  for (const mode of ['paused', 'off', 'reduced'] as const) for (const weather of ['partly_cloudy', 'thunderstorm'] as const) {
    const {gl, calls} = fakeGL();
    const sky = createSkyBase(gl, {seed: 42, weather, profile: 'rail-compact', morphTickMode: mode === 'off' ? 'off' : 'normal'});
    sky.applyWeatherState({seed: 42, weather});
    settle(sky);
    if (mode === 'paused') sky.setAmbientPaused(true);
    if (mode === 'reduced') sky.setReducedMotion(true);
    const program = gl.createProgram()!;
    let busy = 0, frames = 0;
    for (let i = 1; i <= 15 * 600; i++) {
      calls.length = 0;
      sky.stepBake(1 / 15, 100 + i / 15);
      frames++;
      if (sky.getDebugInfo().bakePxThisFrame) busy++;
      assert.ok(!qualities(calls).includes(PREVIEW), 'a recentred window arrives finished');
      sky.bindSamplers(gl, program);
      assertCentred(sky, calls, i / 15);
    }
    assert.ok(busy > 0 && busy < 0.12 * frames, `${mode} ${weather}: ${busy} of ${frames} frames baked`);
    sky.dispose();
  }
});

test('hasAmbientWork is pure and ambient debt advances once per tick without starving', () => {
  const h = scheduler('rail-compact', 'normal', ['cirrus'], 1 / 60);
  const dt = 1 / 60;
  for (let i = 0; i < 10; i++) assert.equal(h.fade.hasAmbientWork(dt), false);
  assert.equal(h.baked, 0, 'pure probe consumes no debt and draws nothing');
  let zeroTicks = 0, drew = false;
  for (let i = 0; i < 40; i++) {
    const before: number = h.baked;
    const work = h.fade.hasAmbientWork(dt);
    h.fade.runBakes(dt);
    if (h.baked === before) {
      assert.equal(work, false, 'zero-tile tick must report no ambient work');
      zeroTicks++;
    } else {
      assert.equal(work, true, 'draw tick must be predicted by hasAmbientWork');
      drew = true;
      break;
    }
  }
  assert.ok(zeroTicks > 0 && drew, 'debt accumulates on zero-tile ticks and eventually draws');
});

test('setAmbientPaused cancels ambient debt/work, keeps bursts and fades, and resumes without catch-up', () => {
  const h = scheduler('rail-compact', 'normal', ['hero'], 1 / 60);
  h.fade.runBakes(1 / 60);
  h.fade.setAmbientPaused(true);
  const before = h.baked;
  for (let i = 0; i < 600; i++) h.fade.runBakes(1 / 60);
  assert.equal(h.baked, before, 'paused ambient draws nothing');
  h.fade.setAmbientPaused(false);
  h.fade.runBakes(1 / 60);
  assert.equal(h.baked, before, 'resume adds no elapsed-time catch-up debt');
  // Bursts still refine while ambient is paused.
  h.fade.startStage(h.unit, true);
  h.fade.setAmbientPaused(true);
  const b = h.baked;
  h.fade.runBakes(0);
  assert.ok(h.baked > b, 'zero-dt burst runs while ambient is paused');
  while (h.unit.stage) h.fade.runBakes(0);
  // CPU fade progression continues while paused; runBakes does not step fades.
  h.unit.fade = 0; h.unit.fadeDur = 1; h.unit.pendingPromote = true; h.unit.pendingBurst = false; h.unit.burstFade = false;
  h.fade.updateFades(0.25);
  assert.equal(h.unit.fade, 0.25);
  assert.equal(h.unit.pendingPromote, true);
  h.fade.runBakes(0.25);
  assert.equal(h.unit.fade, 0.25);
  assert.equal(h.unit.pendingPromote, true);
});

test('compact ambientMotionScale defaults to 1, scales only compact rate, and freezes debt without catch-up', () => {
  const run = (profile: 'full' | 'rail-compact', scale: (() => number) | undefined, frames: number, dt = 1 / 30) => {
    const h = scheduler(profile, 'normal', ['hero'], dt, scale);
    for (let i = 0; i < frames; i++) h.fade.runBakes(dt);
    return h.baked;
  };
  const compactRate = resolveSkyProfile('rail-compact').ambientTilesPerSec.normal;
  const fullRate = resolveSkyProfile('full').ambientTilesPerSec.normal;
  const standaloneCompact = run('rail-compact', undefined, 30);
  assert.ok(standaloneCompact > 0 && standaloneCompact <= compactRate + 2, JSON.stringify({standaloneCompact}));
  const fullZero = run('full', () => 0, 30);
  assert.ok(fullZero > 0 && fullZero <= fullRate + 4, 'full cadence ignores compact motion getter');

  const nominal = run('rail-compact', () => 1, 60);
  const half = run('rail-compact', () => 0.5, 60);
  assert.ok(nominal > 0 && nominal <= compactRate * 2 + 2);
  assert.ok(half > 0 && half < nominal * 0.75, JSON.stringify({nominal, half}));
  for (const scale of [5, Number.POSITIVE_INFINITY, Number.NaN]) {
    const capped = run('rail-compact', () => scale, 60);
    assert.ok(capped > 0 && capped <= compactRate * 2 + 2, JSON.stringify({scale, capped}));
  }
  assert.equal(run('rail-compact', () => -1, 60), 0);

  let scale = 0;
  const h = scheduler('rail-compact', 'normal', ['hero'], 1 / 30, () => scale);
  for (let i = 0; i < 30; i++) h.fade.runBakes(1 / 30);
  assert.equal(h.baked, 0, 'zero motion freezes compact ambient work');
  assert.equal(h.fade.hasAmbientWork(1 / 6), false, 'frozen probe reports no work');
  scale = 1;
  for (let i = 0; i < 5; i++) h.fade.runBakes(1 / 30);
  assert.equal(h.baked, 0, 'sub-batch debt accrues without drawing');
  scale = 0;
  h.fade.runBakes(1 / 30);
  scale = 1;
  h.fade.runBakes(1 / 30);
  assert.equal(h.baked, 0, 'freeze clears accrued debt without resume catch-up');
  assert.equal(h.fade.hasAmbientWork(1 / 6), false, 'pure probe does not consume or add debt');
  let drew = false;
  for (let i = 0; i < 30; i++) {
    h.fade.runBakes(1 / 30);
    if (h.baked > 0) { drew = true; break; }
  }
  assert.ok(drew, 'ambient resumes from fresh debt after freeze');
});

test('preview resolves in four seconds; full rotation stays within ten and compact caps its 10s window', () => {
  for (const profile of ['full', 'rail-compact'] as const) for (const tier of [1, 2] as const) {
    if (profile === 'rail-compact' && tier === 2) continue;
    for (const mode of ['normal', 'slow'] as const) for (const fps of [6, 30, 60]) {
      const {gl, calls} = fakeGL();
      const sky = createSkyBase(gl, {profile, tier, morphTickMode: mode});
      const frame = (i: number, cadence: number) => {
        calls.length = 0;
        sky.stepBake(1/cadence, i/cadence);
        return sky.getDebugInfo();
      };
      sky.stepBake(0, 0);
      const preview = sky.getDebugInfo();
      assert.ok(preview.banks!.every(b => !b || b.current !== undefined));
      let burst = 0;
      while (sky.isTransitioning() && burst < 240) frame(++burst, 60);
      assert.equal(sky.isTransitioning(), false);
      const initial = sky.getDebugInfo();
      const remaining = new Set([0, 1, 3, 4]);
      const compact = profile === 'rail-compact';
      // Full profiles keep the original 10s rotation+fade budget. Compact's
      // slower 6-7 tiles/s cadence gets a 40s rotation budget but must still
      // cap tiles inside the first 10s virtual window.
      const window = compact ? 40 : 10;
      const rate: number = sky.getProfile().ambientTilesPerSec[mode];
      let tiles10 = 0, idleFrames = 0;
      for (let i = 1; i <= fps * window && remaining.size; i++) {
        const info = frame(i, fps);
        if (!info.bakePxThisFrame) idleFrames++;
        if (i <= fps * 10) tiles10 += info.bakePxThisFrame / (64 * 64);
        for (const index of remaining) {
          const bank = info.banks![index]!;
          if (bank.timestamp !== initial.banks![index]!.timestamp && bank.fade === 1) remaining.delete(index);
        }
        if (compact && i === fps * 10) {
          assert.ok(tiles10 <= rate * 10 + sky.getProfile().burstTiles + 1e-9,
            JSON.stringify({profile, tier, mode, fps, tiles10, rate}));
        }
      }
      assert.equal(remaining.size, 0, JSON.stringify({profile, tier, mode, fps, missing: [...remaining]}));
      if (fps === 60) assert.ok(idleFrames > 0);
      sky.dispose();
    }
  }
});

// Texel-level model of the warm-up: the scratch starts with garbage (NaN), draws shade
// only the covered fragments, and LINEAR blits clamp at the framebuffer edge, not at
// the source rectangle.
function texelGL(w: number, h: number) {
  interface Fb {texels: number[]}
  const make = (): Fb => ({texels: new Array<number>(w * h).fill(NaN)});
  const shade = (x: number, y: number) => x + y * 1000;
  let read: Fb | null = null, draw: Fb | null = null, scissoring = false;
  let viewport = [0, 0, 0, 0], scissor = [0, 0, 0, 0];
  const gl = {
    DRAW_FRAMEBUFFER: 'draw', READ_FRAMEBUFFER: 'read', SCISSOR_TEST: 'scissor', TRIANGLES: 'triangles',
    COLOR_BUFFER_BIT: 'color', LINEAR: 'linear', NEAREST: 'nearest',
    isContextLost: () => false,
    bindFramebuffer: (target: string, fb: Fb | null) => { if (target === 'read') read = fb; else draw = fb; },
    viewport: (...rect: number[]) => { viewport = rect; },
    scissor: (...rect: number[]) => { scissor = rect; },
    enable: () => { scissoring = true; },
    disable: () => { scissoring = false; },
    drawArrays() {
      const rects = scissoring ? [viewport, scissor] : [viewport];
      for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) {
        if (rects.every(([rx, ry, rw, rh]) => x >= rx! && x < rx! + rw! && y >= ry! && y < ry! + rh!)) draw!.texels[y * w + x] = shade(x, y);
      }
    },
    blitFramebuffer(sx0: number, sy0: number, sx1: number, sy1: number,
      dx0: number, dy0: number, dx1: number, dy1: number, _mask: string, filter: string) {
      assert.notEqual(read, draw);
      const taps = (at: number, size: number): [number, number][] => {
        if (filter === 'nearest') return [[Math.min(size - 1, Math.floor(at)), 1]];
        const base = Math.floor(at - 0.5), frac = at - 0.5 - base;
        const clamp = (i: number) => Math.max(0, Math.min(size - 1, i));
        return [[clamp(base), 1 - frac], [clamp(base + 1), frac]];
      };
      for (let y = dy0; y < dy1; y++) for (let x = dx0; x < dx1; x++) {
        const xs = taps(sx0 + (x + 0.5 - dx0) * (sx1 - sx0) / (dx1 - dx0), w);
        const ys = taps(sy0 + (y + 0.5 - dy0) * (sy1 - sy0) / (dy1 - dy0), h);
        let value = 0;
        for (const [tx, wx] of xs) for (const [ty, wy] of ys) if (wx * wy) value += read!.texels[ty * w + tx]! * wx * wy;
        draw!.texels[y * w + x] = value;
      }
    },
  };
  return {gl: gl as unknown as WebGL2RenderingContext, make, shade};
}

test('a warm-up upscale never filters an uninitialized scratch texel into the output', () => {
  const units = [{index: 0, spec: {}, w: 16, h: 8}, {index: SHADOW_UNIT, spec: undefined, w: 256, h: 256}];
  for (const size of units) {
    const {gl, make, shade} = texelGL(size.w, size.h);
    const target = () => ({fbo: make()});
    const unit = {...size, texelRad: 0, B: target(), S: target()} as unknown as SkyUnit;
    const {w, h, upscale} = warmUpDimensions(unit);
    assert.ok(upscale);
    warmUpUnit(gl, unit, {} as SkySnapshot, () => {});
    const texels = (unit.B.fbo as unknown as {texels: number[]}).texels;
    assert.deepEqual(texels.flatMap((v, i) => Number.isFinite(v) ? [] : [[i % size.w, Math.floor(i / size.w)]]).slice(0, 4), []);
    // Interior texels are still filtered between source samples.
    const x = 5, y = 3;
    assert.equal(texels[y * size.w + x], shade((x + 0.5) * w / size.w - 0.5, (y + 0.5) * h / size.h - 0.5));
  }
});
