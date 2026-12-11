import {clamp, lerp, mod, smoothstep} from './math-utils.ts';
import {MAX_HEROES, LAYER_COUNT} from './sky-shaders.ts';

import {PRESET_DATA, PUFF_LAYERS, seedOffsetsFor, archetypeTraits, RISE_SPEED, TILE_W, TILE_H} from './sky-presets.ts';



import type {SkyParams, SkyResources, SkySnapshot, SkyUnit, SkyProgram} from './sky-engine-types.ts';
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
  omega: number[];
  effectiveCloudBase(): number;
  resolvedArchetype(): string;
}

export function createSkySnapshots(ctx: SnapshotContext) {
  const {params, theta, omega, effectiveCloudBase, resolvedArchetype} = ctx;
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

  function makeSnap(index: number, quality: string, lead: number) {
    const thetaAt = index < LAYER_COUNT ? mod(theta[index]! + omega[index]! * lead, ctx.profile.layers[index]!.period) : 0;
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
      theta: thetaAt,
    };
  }


  return {compFor, makeSnap};
}


export function createSkyBakeSetup(gl: WebGL2RenderingContext, ctx: {res:SkyResources|null;params:SkyParams;compFor(snap:SkySnapshot):SeededComposition}) {
const rotAz = (v:number[],a:number) => {const c=Math.cos(a),s=Math.sin(a);return [v[0]!*c-v[2]!*s,v[1]!,v[2]!*c+v[0]!*s];};
  function setCommon(prog: SkyProgram, unit: SkyUnit, snap: SkySnapshot, q: number[], size?: BakeSize) {
    const u = prog.u, P = PRESET_DATA[snap.preset]! || PRESET_DATA.summer!;
    const L = unit.spec;
    gl.useProgram(prog.program);
    if (u.uNoise!) gl.uniform1i(u.uNoise!, 0);
    if (u.uRes!) gl.uniform2f(u.uRes!, size?.w ?? unit.w, size?.h ?? unit.h);
    if (u.uScroll!) gl.uniform1f(u.uScroll!, snap.scroll);
    if (u.uRefAltitude!) gl.uniform1f(u.uRefAltitude!, ctx.params.refAltitudeM);
    if (u.uOptics!) gl.uniform4f(u.uOptics!, P.heroAmp, P.localAmp, P.viewSigma, P.lightSigma);
    if (u.uQuality!) gl.uniform3i(u.uQuality!, q[0]!, q[1]!, q[2]!);
    if (u.uHazePerM!) gl.uniform1f(u.uHazePerM!, P.hazePerM);
    if (u.uSeedOffset!) {
      const sOff = snap.seedOff;
      gl.uniform4f(u.uSeedOffset!, sOff.uv[0]!, sOff.uv[1]!, sOff.uv[2]!, sOff.azPhase);
    }
    if (u.uMacroParams!) {
      const tr = snap.traits;
      gl.uniform4f(u.uMacroParams!, snap.coverage, tr.deckBoost, tr.coalesce, tr.cirrusBoost);
    }
    if (L) {
      if (u.uPeriod!) gl.uniform1f(u.uPeriod!, L.period);
      if (u.uElRange!) gl.uniform2f(u.uElRange!, L.el[0]!, L.el[1]!);
      if (u.uTexelRad!) gl.uniform1f(u.uTexelRad!, size?.texelRad ?? unit.texelRad);
    }
    return P;
  }

  function setupUnit(unit: SkyUnit, snap: SkySnapshot, q: number[], size?: BakeSize) {
    const i = unit.index;
    const sOff = snap.seedOff;
    const tr = snap.traits;
    if (i === 1) {
      const prog = ctx.res!.hero, u = prog.u;
      const P = setCommon(prog, unit, snap, q, size);
      const c = ctx.compFor(snap);
      if (u.uLocal!) gl.uniform4f(u.uLocal!, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uAlphaScale!) gl.uniform1f(u.uAlphaScale!, smoothstep(0.0, 0.12, snap.coverage));
      if (u.uHeroCount!) gl.uniform1i(u.uHeroCount!, c.heroCount);
      if (u.uHeroA!) gl.uniform4fv(u.uHeroA!, c.heroA);
      if (u.uHeroB!) gl.uniform4fv(u.uHeroB!, c.heroB);
      if (u.uHeroC!) gl.uniform4fv(u.uHeroC!, c.heroC);
      if (u.uLobes!) gl.uniform4fv(u.uLobes!, c.lobes);
      const period = unit.spec!.period;
      const suns = new Float32Array(MAX_HEROES * 3);
      for (let h = 0; h < c.heroCount; h++) {
        const k = Math.round(-(c.heroAz[h]! + snap.theta) / period);
        suns.set(rotAz(snap.sunW, -(snap.theta + k * period)), h * 3);
      }
      if (u.uHeroSun!) gl.uniform3fv(u.uHeroSun!, suns);
      if (u.uVeil!) gl.uniform4fv(u.uVeil!, c.veil);
      if (u.uVeilY!) gl.uniform1f(u.uVeilY!, c.veilY);
      if (u.uBank!) gl.uniform1f(u.uBank!, P.bank * tr.bankScale * lerp(0.55, 1.35, smoothstep(0.15, 0.90, snap.coverage)));
    } else if (i === 3) {
      const cfg = PUFF_LAYERS[i]!;
      const prog = ctx.res!.puff, u = prog.u;
      const P = setCommon(prog, unit, snap, q, size);
      const pOff = sOff.puff3;
      const effCov = clamp(snap.coverage * cfg.cov * lerp(0.88, 1.30, tr.coalesce), 0, 1);
      if (u.uLocal!) gl.uniform4f(u.uLocal!, snap.base, P.puffRadius, P.aspect, effCov);
      if (u.uAlphaScale!) gl.uniform1f(u.uAlphaScale!, 1);
      if (u.uField!) gl.uniform4f(u.uField!, cfg.fs, cfg.seed[0]! + pOff[0]!, cfg.seed[1]! + pOff[1]!, cfg.slice);
      if (u.uSunW!) gl.uniform3fv(u.uSunW!, snap.sunW);
      if (u.uSculpt) gl.uniform1f(u.uSculpt, smoothstep(0.50, 0.95, snap.coverage));
    } else if (i === 0) {
      const prog = ctx.res!.cirrus, u = prog.u;
      const P = setCommon(prog, unit, snap, q, size);
      if (u.uLocal!) gl.uniform4f(u.uLocal!, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uAlphaScale!) gl.uniform1f(u.uAlphaScale!, lerp(0.58, 1.15, clamp(snap.coverage / 0.6, 0, 1)));
      if (u.uCirrus!) gl.uniform4f(u.uCirrus!, P.cirrus, 0.13, 0.71, 0);
    } else {
      const prog = ctx.res!.shadow, u = prog.u;
      const P = setCommon(prog, unit, snap, q, size);
      if (u.uLocal!) gl.uniform4f(u.uLocal!, snap.base, P.puffRadius, P.aspect, snap.coverage);
      if (u.uSunW!) gl.uniform3fv(u.uSunW!, snap.sunW);
      if (u.uShadowExtentM!) gl.uniform1f(u.uShadowExtentM!, ctx.res!.profile.shadowExtentM);
      if (u.uShadowK!) gl.uniform4f(u.uShadowK!, clamp(snap.coverage * 2.2, 0, 1), P.shadowSigma, P.shadowSigma, 0);
      if (u.uSeedG!) gl.uniform4f(u.uSeedG!, PUFF_LAYERS[2]!.seed[0]! + sOff.puff2[0]!, PUFF_LAYERS[2]!.seed[1]! + sOff.puff2[1]!, PUFF_LAYERS[2]!.fs, 0);
      if (u.uSeedB!) gl.uniform4f(u.uSeedB!, PUFF_LAYERS[3]!.seed[0]! + sOff.puff3[0]!, PUFF_LAYERS[3]!.seed[1]! + sOff.puff3[1]!, PUFF_LAYERS[3]!.fs, 0);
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
    gl.bindFramebuffer(gl.FRAMEBUFFER, unit.S.fbo);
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
