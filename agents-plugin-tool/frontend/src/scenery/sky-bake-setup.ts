import {clamp, mod} from './math-utils.ts';
import {updateAtmosphere} from './sky-atmosphere.ts';
import {saveGL, saveDrawGL, restoreGL, SAVE_CAPS} from './sky-gl.ts';
import {PRESET_DATA, seedOffsetsFor, archetypeTraits, RISE_SPEED, TILE_W, TILE_H, WINDOW_LEAD_SEC, isForwardWindow} from './sky-presets.ts';
import type {SkyParams, SkyResources, SkySnapshot, SkyUnit} from './sky-engine-types.ts';
import type {BakeSize} from './sky-tier.ts';
import {buildSeededComposition} from './sky-composition.ts';
import type {SeededComposition} from './sky-composition.ts';
import type {ResolvedSkyProfile} from './sky-profile.ts';
import type {ConcreteSkyArchetypeId, WeatherModeId, SkyArchetypeId, Vec3} from './types.ts';

interface SnapshotContext {
  params: SkyParams;
  readonly profile: ResolvedSkyProfile;
  readonly sunW: number[];
  readonly evo: number;
  theta: number[];
  /** Drift per layer in radians per second; only forward windows need it. */
  readonly omega?: readonly number[];
  readonly timestamp: number;
  readonly light: Vec3;
  effectiveCloudBase(): number;
  resolvedArchetype(): string;
}

export function createSkySnapshots(ctx: SnapshotContext) {
  const compCache = new Map<string, SeededComposition>();
  function compFor(snap: SkySnapshot) {
    const covBucket = Math.round(clamp(snap.coverage, 0, 1) * 12);
    const key = `${snap.seed}|${snap.resolvedArchetype}|${Math.round(snap.base / 50)}|${covBucket}|${snap.preset}`;
    let c = compCache.get(key);
    if (!c) {
      c = buildSeededComposition(snap.seed, snap.resolvedArchetype as ConcreteSkyArchetypeId, snap.base, snap.coverage, PRESET_DATA[snap.preset]! || PRESET_DATA.summer!);
      compCache.set(key, c);
      if (compCache.size > 48) {
        const oldest = compCache.keys().next().value;
        compCache.delete(oldest!);
      }
    }
    return c;
  }

  // The live frame and its arrays keep changing between preview tasks.
  function capture(profile: ResolvedSkyProfile) {
    const base = ctx.effectiveCloudBase(), archetype = ctx.resolvedArchetype();
    const params = {...ctx.params};
    const makeSnap = snapshotMaker({
      profile, params, theta: ctx.theta.slice(), omega: ctx.omega?.slice(), sunW: ctx.sunW.slice(),
      evo: ctx.evo, timestamp: ctx.timestamp, light: ctx.light,
      effectiveCloudBase: () => base, resolvedArchetype: () => archetype,
    });
    return {profile, params, makeSnap};
  }

  return {compFor, makeSnap: snapshotMaker(ctx), capture};
}

function snapshotMaker(ctx: SnapshotContext) {
  const {params, theta, effectiveCloudBase, resolvedArchetype} = ctx;
  return function makeSnap(index: number, quality: string, lead: number) {
    // Snap the atlas origin to an integer column. Only morphology is
    // extrapolated. Both banks then interpolate identical adjacent rays.
    function phase(i: number, ahead = 0) {
      const layer = ctx.profile.layers[i]!;
      return Math.round(-(theta[i]! + ahead) * layer.w / layer.period) / layer.w;
    }
    // The phase only picks which azimuths the atlas holds, so a window may lead the wind.
    const ahead = index < 4 && isForwardWindow(ctx.profile.layers[index]!) ? (ctx.omega?.[index] ?? 0) * (lead + WINDOW_LEAD_SEC) : 0;
    const rArch = resolvedArchetype();
    return {
      preset: params.preset,
      weather: params.weather as WeatherModeId,
      seed: params.seed,
      archetype: params.archetype as SkyArchetypeId,
      resolvedArchetype: rArch,
      seedOff: seedOffsetsFor(params.seed),
      traits: archetypeTraits(rArch, params.coverage, params.weather),
      sunW: ctx.sunW.slice() as Vec3,
      coverage: params.coverage,
      base: effectiveCloudBase(),
      quality,
      scroll: mod((ctx.evo + lead) * RISE_SPEED, 8000),
      bakedPhase: index < 4 ? phase(index, ahead) : 0,
      // Turns of the full circle, whatever span the layer atlas covers.
      shadowPhases: [1, 3].map(i => phase(i) * ctx.profile.layers[i]!.period / (2 * Math.PI)) as [number, number],
      timestamp: ctx.timestamp,
      light: ctx.light,
      atmosphere: [params.haze + 2 * params.fogBoost, params.overcast, params.nightFactor] as Vec3,
      refAltitude: params.refAltitudeM,
    };
  };
}

// A frame or another renderer can bind different resources between slices.
// Draw-only callbacks snapshot the draw framebuffer and skip READ_FRAMEBUFFER;
// callers that blit (warm preview upscales) request the full snapshot.
export function withSkyBake<T>(gl: WebGL2RenderingContext, res: SkyResources, draw: () => T, options?: {readFb?: boolean}): T {
  const saved = options?.readFb ? saveGL(gl) : saveDrawGL(gl);
  try {
    for (const c of SAVE_CAPS) gl.disable(gl[c]!);
    gl.colorMask(true, true, true, true);
    gl.bindVertexArray(res.vao);
    gl.activeTexture(gl.TEXTURE1);
    gl.bindTexture(gl.TEXTURE_2D, null);
    return draw();
  } finally {
    restoreGL(gl, saved);
  }
}

export function createSkyBakeSetup(gl: WebGL2RenderingContext, ctx: {
  res: SkyResources | null;
  compFor(snap: SkySnapshot): SeededComposition;
}) {
  function setupUnit(unit: SkyUnit, snap: SkySnapshot, q: number[], size?: BakeSize) {
    const res = ctx.res!;
    const i = unit.index, layer = unit.spec;
    const prog = i === 1 ? res.hero : i === 3 ? res.puff : i === 0 ? res.cirrus : res.shadow;
    const u = prog.u;
    const P = PRESET_DATA[snap.preset] ?? PRESET_DATA.summer!;
    // Host texture-unit clobbering self-heals on every real bake/preview unit,
    // not on idle ticks that skip GL entirely.
    bindNoise();
    if (i !== 4) {
      const atlas = updateAtmosphere(gl, res, snap, true);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, atlas.tex);
    }
    gl.useProgram(prog.program);
    const tr = snap.traits;
    // Optimized-out uniforms have no entry in the active-uniform cache.
    gl.uniform1i(u.uNoise ?? null, 0);
    gl.uniform1i(u.uSkyView ?? null, 1);
    gl.uniform1f(u.uEncoded ?? null, unit.B.halfFloat ? 0 : 1);
    gl.uniform1f(u.uAirEncoded ?? null, res.air.view.halfFloat ? 0 : 1);
    gl.uniform2f(u.uRes ?? null, size?.w ?? unit.w, size?.h ?? unit.h);
    gl.uniform1f(u.uScroll ?? null, snap.scroll);
    gl.uniform1f(u.uRefAltitude ?? null, snap.refAltitude);
    gl.uniform3i(u.uQuality ?? null, q[0]!, q[1]!, q[2]!);
    gl.uniform3fv(u.uSunW ?? null, snap.sunW);
    gl.uniform3fv(u.uLight ?? null, snap.light);
    gl.uniform3fv(u.uAir ?? null, snap.atmosphere);
    gl.uniform3fv(u.uSeedOffset ?? null, snap.seedOff.uv);
    gl.uniform4f(u.uMacroParams ?? null, snap.coverage, tr.deckBoost, tr.coalesce, tr.cirrusBoost);
    gl.uniform1f(u.uBase ?? null, snap.base);
    gl.uniform1f(u.uCirrus ?? null, P.cirrus);
    gl.uniform1f(u.uSculpt ?? null, clamp((snap.coverage - 0.5) / 0.45, 0, 1));
    if (layer) {
      gl.uniform1f(u.uBakedPhase!, snap.bakedPhase);
      gl.uniform1f(u.uPeriod!, layer.period);
      gl.uniform2f(u.uElRange!, layer.el[0], layer.el[1]);
      gl.uniform1f(u.uTexelRad ?? null, size?.texelRad ?? unit.texelRad);
    } else {
      gl.uniform1f(u.uShadowExtentM!, res.profile.shadowExtentM);
      gl.uniform2fv(u.uShadowPhase!, snap.shadowPhases);
    }
    if (i === 1 || i === 4) {
      const c = ctx.compFor(snap);
      gl.uniform1i(u.uHeroCount!, c.heroCount);
      gl.uniform4fv(u.uHeroA!, c.heroA);
      gl.uniform4fv(u.uHeroB!, c.heroB);
      gl.uniform4fv(u.uHeroC!, c.heroC);
      gl.uniform4fv(u.uLobes!, c.lobes);
    }
  }

  function bindNoise() {
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.bindTexture(gl.TEXTURE_3D, ctx.res!.noise);
  }

  function bakeStage(unit: SkyUnit, count: number) {
    const stage = unit.stage!;
    const n = Math.min(count, unit.totalTiles - stage.done);
    if (n <= 0) return 0;
    setupUnit(unit, stage.snap, stage.q);
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, unit.S.fbo);
    gl.viewport(0, 0, unit.w, unit.h);
    gl.enable(gl.SCISSOR_TEST);
    let pixels = 0;
    // Adjacent tiles in a row share all uniforms and the same framebuffer.
    // Keep the scheduler's tile accounting while submitting each strip once.
    const end = stage.done + n;
    for (let k = stage.done; k < end;) {
      const column = k % unit.cols;
      const run = Math.min(end - k, unit.cols - column);
      const x = column * TILE_W, y = Math.floor(k / unit.cols) * TILE_H;
      const w = Math.min(run * TILE_W, unit.w - x), h = Math.min(TILE_H, unit.h - y);
      k += run;
      gl.scissor(x, y, w, h);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      pixels += w * h;
    }
    gl.disable(gl.SCISSOR_TEST);
    stage.done += n;
    return pixels;
  }

return {setupUnit, bindNoise, bakeStage};
}
