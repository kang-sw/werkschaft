import { InitCancelled } from './init-tasks.ts';
import { createSkyBakeSetup, withSkyBake } from './sky-bake-setup.ts';
import { clamp } from './math-utils.ts';
import { createSkyDisplayEase, matchesAtmosphere, updateAtmosphere } from './sky-atmosphere.ts';
import type { SkyDisplay } from './sky-atmosphere.ts';
import { SUN_REBAKE_RAD, WINDOW_DRIFT_RAD, isForwardWindow, STATS_WINDOW, TRANSITION_FADE } from './sky-presets.ts';
import { saveGL, restoreGL, dropDeletedTextureBindings } from './sky-gl.ts';
import { phaseDelta } from './sky-draw.ts';
import type { SkyOptions, SkyParams, SkyResources, SkySnapshot, SkyUnit } from './sky-engine-types.ts';
import { resolveSkyProfile } from './sky-profile.ts';
import type { ResolvedSkyProfile, SkyTier } from './sky-profile.ts';
import { allocatedProfile, carryUnit, createTierBank, deleteUnitTargets, reallocateUnitTargets, warmUpUnit, warmUpUpscales } from './sky-tier.ts';
import { createSkyFade, createSkyFrameClock } from './sky-fade.ts';
import type { SkyStageContext } from './sky-fade.ts';
import type { SeededComposition } from './sky-composition.ts';

const nowMs = () => performance.now();
function angleBetween(a: readonly number[], b: readonly number[]) {
  return Math.acos(clamp(a[0]! * b[0]! + a[1]! * b[1]! + a[2]! * b[2]!, -1, 1));
}

export interface SkyBaseBakeContext {
  res: SkyResources | null;
  profile: ResolvedSkyProfile;
  readonly options: SkyOptions;
  contextDirty: boolean;
  readonly disposed: boolean;
  cold: boolean;
  ready: boolean;
  readonly params: SkyParams;
  readonly omega: readonly number[];
  readonly sunW: readonly number[];
  ambientMotionScale(): number;
  effectiveCloudBase(): number;
  resolvedArchetype(): string;
  updateWind(): void;
  advanceClocks(dt: number): void;
  layerShift(i: number): number;
  compFor(snap: SkySnapshot): SeededComposition;
  makeSnap(index: number, quality: string, lead: number): SkySnapshot;
  capture(profile: ResolvedSkyProfile): { profile: ResolvedSkyProfile; params: SkyParams; makeSnap(index: number, quality: string, lead: number): SkySnapshot };
  targetDisplay(): SkyDisplay;
  destroyResources(): void;
  rebuildResources(): void;
}

export function createSkyBaseBake(gl: WebGL2RenderingContext, ctx: SkyBaseBakeContext) {
  let pendingTier: SkyResources | null = null;
  const frameClock = createSkyFrameClock();

  let activeBakeLayer = -1;
  let bakePxThisFrame = 0;
  let compositePxThisFrame = 0;
  let bakeMs = 0;
  const pxHistory = new Float64Array(STATS_WINDOW);
  let pxHead = 0, pxFilled = 0, pxSum = 0;

  function discardTier() {
    if (pendingTier) deleteUnitTargets(gl, pendingTier.targets);
    pendingTier = null;
  }

  function build() {
    ctx.rebuildResources();
    fades.reset();
    ease.reset();
  }

  const bake = createSkyBakeSetup(gl, { get res() { return ctx.res; }, compFor: ctx.compFor });
  const { setupUnit } = bake;
  function bakeStage(unit: SkyUnit, count: number) {
    const before = unit.stage!.done;
    bakePxThisFrame += bake.bakeStage(unit, count);
    if (unit.stage!.done > before) activeBakeLayer = unit.index;
    return unit.stage!.done - before;
  }

  const liveFrame = {
    get profile() { return ctx.profile; },
    get frameDt() { return frameClock.frameDt; },
    get ambientMotionScale() { return ctx.ambientMotionScale(); },
    get units() { return ctx.res?.units ?? []; },
    params: ctx.params, makeSnap: ctx.makeSnap, differs, supersedes, bakeStage,
  };

  function warmPreview(unit: SkyUnit, source: SkyStageContext = liveFrame, setup = setupUnit) {
    const snap = source.makeSnap(unit.index, source.params.quality, 0);
    const pixels = warmUpUnit(gl, unit, snap, setup);
    unit.snap = { ...snap, quality: 'preview' };
    unit.fade = 1;
    unit.burstFade = false;
    fades.startStage(unit, true, source);
    return pixels;
  }

  function previewUnit(unit: SkyUnit) {
    bakePxThisFrame += warmPreview(unit);
    activeBakeLayer = unit.index;
  }

  // Cold start only: there is no completed sky to protect yet. Every later
  // change bakes at full quality into S while the visible pair stays put.
  function previewAll() {
    for (const unit of ctx.res!.units) if (unit) previewUnit(unit);
    markPreviewReady();
  }

  function markPreviewReady() {
    ctx.ready = true;
    ctx.cold = false;
  }

  /** The drift goes on while ambient bakes are paused, so a forward window can fall behind. */
  function outran(i: number, snap: SkySnapshot) {
    const layer = ctx.profile.layers[i];
    if (!layer || !isForwardWindow(layer)) return false;
    const period = layer.period;
    const behind = -phaseDelta(ctx.layerShift(i), snap.bakedPhase, 2 * Math.PI / period) * period * Math.sign(ctx.omega[i]!);
    return behind > WINDOW_DRIFT_RAD;
  }

  function differs(unit: SkyUnit, snap: SkySnapshot) {
    const { params } = ctx;
    if (outran(unit.index, snap)) return true;
    if (snap.preset !== params.preset || snap.quality !== params.quality || snap.weather !== params.weather) return true;
    if (snap.seed !== params.seed || snap.resolvedArchetype !== ctx.resolvedArchetype()) return true;
    if (Math.abs(snap.coverage - params.coverage) > 0.02) return true;
    // The runtime blend drifts the base through a 36 m range by design.
    if (Math.abs(snap.base - ctx.effectiveCloudBase()) > 45) return true;
    return angleBetween(snap.sunW, ctx.sunW) > SUN_REBAKE_RAD || snap.refAltitude !== params.refAltitudeM
      || Math.abs(snap.atmosphere[2] - params.nightFactor) > 0.03
      || Math.abs(snap.atmosphere[1] - params.overcast) > 0.02
      || Math.abs(snap.atmosphere[0] - (params.haze + 2 * params.fogBoost)) > 0.02;
  }

  /** A bake this far from the request would only show a scene nobody asked for. */
  function supersedes(snap: SkySnapshot) {
    const { params } = ctx;
    return snap.preset !== params.preset || snap.weather !== params.weather || snap.seed !== params.seed
      || snap.resolvedArchetype !== ctx.resolvedArchetype() || Math.abs(snap.coverage - params.coverage) > 0.05
      || Math.abs(snap.base - ctx.effectiveCloudBase()) > 90 || angleBetween(snap.sunW, ctx.sunW) > 1.5 * SUN_REBAKE_RAD
      || Math.abs(snap.atmosphere[2] - params.nightFactor) > 0.06
      || Math.abs(snap.atmosphere[1] - params.overcast) > 0.04
      || Math.abs(snap.atmosphere[0] - (params.haze + 2 * params.fogBoost)) > 0.06;
  }

  const fades = createSkyFade(liveFrame);
  const ease = createSkyDisplayEase(TRANSITION_FADE);
  const shownDisplay = () => ease.shown ?? ctx.targetDisplay();

  function checkBank(bank: SkyResources) {
    if (ctx.disposed || ctx.contextDirty || (bank !== ctx.res && bank !== pendingTier) || gl.isContextLost()) {
      throw new InitCancelled();
    }
  }

  function* previewBank(bank: SkyResources) {
    checkBank(bank);
    const source = { ...ctx.capture(bank.profile), frameDt: frameClock.frameDt };
    const setup = createSkyBakeSetup(gl, { res: bank, compFor: ctx.compFor });
    let pixels = 0, lastLayer = -1, ms = 0;
    const air = source.makeSnap(0, source.params.quality, 0);
    {
      const start = nowMs();
      // A replacement can use the scratch LUT without changing the displayed sky.
      withSkyBake(gl, bank, () => updateAtmosphere(gl, bank, air, bank !== ctx.res && ctx.ready));
      ms += nowMs() - start;
    }
    yield 'sky preview atmosphere';
    for (const unit of bank.units) {
      if (!unit) continue;
      checkBank(bank);
      const start = nowMs();
      // setupUnit's updateAtmosphere(..., true) refreshes a displaced scratch LUT atomically before drawing.
      pixels += withSkyBake(gl, bank, () => warmPreview(unit, source, setup.setupUnit), { readFb: warmUpUpscales(unit) });
      ms += nowMs() - start;
      lastLayer = unit.index;
      yield 'sky preview unit ' + unit.index;
    }
    // The final resume is a separate task, after the last warm-up and GL restore.
    checkBank(bank);
    return { pixels, lastLayer, ms };
  }

  function finishPreview(stats: { pixels: number; lastLayer: number; ms: number }) {
    fades.reset();
    ease.reset();
    ease.step(ctx.targetDisplay(), 0, false, fades.sceneCount, true);
    markPreviewReady();
    activeBakeLayer = stats.lastLayer;
    bakePxThisFrame = stats.pixels;
    compositePxThisFrame = 0;
    bakeMs = stats.ms;
    recordStats();
  }

  function* previewSteps(): Generator<string, void, void> {
    if (!ctx.res) throw new InitCancelled();
    ctx.ready = false;
    ctx.cold = true;
    ctx.updateWind();
    ctx.advanceClocks(frameClock.frameDelta(0, 0));
    finishPreview(yield* previewBank(ctx.res));
  }

  function* tierSteps(tier: SkyTier): Generator<string, void, void> {
    if (!ctx.res || ctx.disposed) return;
    const next = resolveSkyProfile(ctx.options.profile, tier, ctx.options.enabledLayers);
    discardTier();
    if (next.tier === ctx.profile.tier) return;
    const live = ctx.res;
    checkBank(live);
    const { bank, allocate } = createTierBank(gl, live, next);
    pendingTier = bank;
    try {
      for (const unit of live.units) {
        if (!unit) continue;
        checkBank(bank);
        allocate(unit.index, true);
        yield 'sky tier targets ' + unit.index;
      }
      bank.profile = allocatedProfile(next, bank);
      checkBank(live);
      const first = ctx.cold;
      if (first) finishPreview(yield* previewBank(bank));
      // Live frames kept promoting banks between tasks, so copy and publish in one task.
      else withSkyBake(gl, bank, () => carryBank(live, bank), { readFb: true });
      ctx.res = bank;
      ctx.profile = bank.profile;
      pendingTier = null;
      ctx.updateWind();
      if (!first) fades.rebakeAll();
      // No saved bindings cross publication. Deleting a bound target unbinds it.
      deleteUnitTargets(gl, live.targets);
    } finally {
      if (pendingTier === bank) discardTier();
    }
  }

  /** Keep showing the same sky at the new resolution; the sharper bake follows off-screen. */
  function carryBank(live: SkyResources, bank: SkyResources) {
    for (const unit of live.units) {
      const next = unit && bank.units[unit.index];
      if (!next || carryUnit(gl, unit, next)) continue;
      // Half-float allocation failed, so the old texels cannot be copied verbatim.
      const setup = createSkyBakeSetup(gl, { res: bank, compFor: ctx.compFor });
      warmPreview(next, { ...ctx.capture(bank.profile), frameDt: frameClock.frameDt }, setup.setupUnit);
    }
  }

  function setTier(tier: SkyTier) {
    if (ctx.disposed) return;
    const next = resolveSkyProfile(ctx.options.profile, tier, ctx.options.enabledLayers);
    discardTier();
    if (next.tier === ctx.profile.tier) return;
    const res = ctx.res;
    if (res && !ctx.contextDirty && !gl.isContextLost()) {
      const saved = saveGL(gl);
      // Only a successful replacement invalidates saved bindings.
      const retired = res.targets;
      try {
        gl.activeTexture(gl.TEXTURE0);
        const live = res;
        reallocateUnitTargets(gl, res, next, bank => { if (!ctx.cold) carryBank(live, bank); });
        dropDeletedTextureBindings(saved, new Set(retired.map(t => t.tex)));
        for (const target of retired) {
          if (saved.drawFb === target.fbo) saved.drawFb = null;
          if (saved.readFb === target.fbo) saved.readFb = null;
        }
      } finally { restoreGL(gl, saved); }
    }
    ctx.profile = next;
    ctx.updateWind();
    if (ctx.cold) stepBake(0, Number.NaN);
    else fades.rebakeAll();
  }

  function recordStats() {
    pxSum -= pxHistory[pxHead]!;
    pxHistory[pxHead]! = bakePxThisFrame;
    pxSum += bakePxThisFrame;
    pxHead = (pxHead + 1) % STATS_WINDOW;
    pxFilled = Math.min(pxFilled + 1, STATS_WINDOW);
  }

  function stepBake(dtSec: number, nowSec: number) {
    const started = nowMs();
    bakePxThisFrame = 0;
    compositePxThisFrame = 0;
    activeBakeLayer = -1;
    if (ctx.disposed) return;
    if (gl.isContextLost()) {
      ctx.contextDirty = true;
      return;
    }
    if (ctx.contextDirty || !ctx.res) {
      ctx.destroyResources();
      try {
        build();
      } catch (error) {
        if (gl.isContextLost()) { ctx.contextDirty = true; return; }
        throw error;
      }
    }
    const res = ctx.res!;
    const dt = frameClock.frameDelta(dtSec, nowSec);
    ctx.advanceClocks(dt);

    const previewing = ctx.cold;
    if (!previewing) {
      // CPU-only fade progression and change scheduling stay outside the GL gate.
      fades.updateFades(dt);
      fades.scheduleChanges();
    }
    // Light follows the clouds: it holds until they are baked, then eases with their crossfade.
    ease.step(ctx.targetDisplay(), dt, !previewing && fades.isBaking(), fades.sceneCount,
      previewing || fades.reducedMotion || !res.units.some(Boolean));
    const lit = ease.lut!, litHaze = lit.haze + 2 * lit.fogBoost;
    const atmosphereDirty = !matchesAtmosphere(res.air.view, lit.sunW[1], litHaze, lit.overcast, lit.nightFactor);
    const burstWork = !previewing && fades.hasBurstWork();
    const ambientWork = !previewing && fades.hasAmbientWork(dt);
    const hasWork = previewing || atmosphereDirty || burstWork || ambientWork;
    if (hasWork) {
      const readFb = previewing && res.units.some(unit => !!unit && warmUpUpscales(unit));
      withSkyBake(gl, res, () => {
        if (atmosphereDirty) {
          updateAtmosphere(gl, res, { ...ctx.makeSnap(0, ctx.params.quality, 0), sunW: lit.sunW,
            atmosphere: [litHaze, lit.overcast, lit.nightFactor] }, false);
        }
        if (previewing) previewAll();
        else fades.runBakes(dt);
      }, { readFb });
    } else if (!previewing) {
      // Zero-GL tick: still advance ambient debt/stage exactly once so future work
      // is not starved while runBakes stays draw-free under the same predicates.
      fades.runBakes(dt);
    }
    recordStats();
    bakeMs = nowMs() - started;
  }

  return {
    fades,
    ease,
    shownDisplay,
    previewSteps,
    tierSteps,
    setTier,
    stepBake,
    discardTier,
    get activeBakeLayer() { return activeBakeLayer; },
    get bakePxThisFrame() { return bakePxThisFrame; },
    get avgBakePxPerFrame() { return pxFilled ? pxSum / pxFilled : 0; },
    get compositePxThisFrame() { return compositePxThisFrame; },
    get bakeMs() { return bakeMs; },
  };
}
