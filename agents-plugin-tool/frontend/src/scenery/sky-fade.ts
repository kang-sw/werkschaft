import {clamp} from './math-utils.ts';
import {BURST_FADE, BURST_ORDER, MORPH_FADE, QUALITY, ROUND_ROBIN} from './sky-presets.ts';
import type {ResolvedSkyProfile} from './sky-profile.ts';
import type {SkyParams, SkySnapshot, SkyUnit} from './sky-engine-types.ts';

export function createSkyFrameClock() {
  let lastNow: number | null = null;
  let frameDt = 1 / 60;
  function frameDelta(dtSec: number, nowSec: number) {
    const n = Number(nowSec);
    let dt = Number(dtSec);
    if (!Number.isFinite(dt)) dt = Number.isFinite(n) && lastNow !== null ? n - lastNow : 1 / 60;
    if (Number.isFinite(n)) lastNow = n;
    dt = clamp(Number.isFinite(dt) ? dt : 0, 0, 0.25);
    if (dt > 0) frameDt += (clamp(dt, 1 / 144, 0.25) - frameDt) * 0.08;
    return dt;
  }

  return {frameDelta, get frameDt() { return frameDt; }};
}

export function stageLead(unit: SkyUnit, profile: ResolvedSkyProfile, mode: string, frameDt: number, burst: boolean): number {
  const fade = burst ? BURST_FADE : MORPH_FADE[mode as keyof typeof MORPH_FADE];
  const rate = profile.ambientTilesPerSec[mode === 'slow' ? 'slow' : 'normal'];
  const bakeSec = burst ? Math.ceil(unit.totalTiles / profile.burstTiles) * frameDt
    : unit.totalTiles / rate;
  const remainingFade = unit.fade < 1 ? (1 - unit.fade) * (burst ? Math.min(unit.fadeDur, BURST_FADE) : unit.fadeDur) : 0;
  return Math.max(bakeSec, remainingFade) + fade / 2;
}

export interface SkyStageContext {
  readonly profile: ResolvedSkyProfile;
  readonly params: SkyParams;
  readonly frameDt: number;
  makeSnap(index: number, quality: string, lead: number): SkySnapshot;
}

interface FadeContext extends SkyStageContext {
  readonly units: readonly (SkyUnit | null)[];
  /** Compact ambient motion multiplier from effective wind/phase evolution. */
  readonly ambientMotionScale?: number;
  differs(unit: SkyUnit, snap: SkySnapshot): boolean;
  bakeStage(unit: SkyUnit, count: number): number;
}

export function createSkyFade(ctx: FadeContext) {
  let ambientDebt = 0, rr = 0, morphCycleCount = 0;
  let reducedMotion = false, ambientPaused = false;
  const morphOrder = () => ROUND_ROBIN.filter(i => i !== 2 && ctx.profile.enabledMask[i]);
  const modeFade = () => MORPH_FADE[ctx.params.morphTickMode as keyof typeof MORPH_FADE];
  // Full profile keeps its fixed cadence. Compact scales its ambient rate by
  // the CPU-only wind/phase motion getter (default 1 for standalone contexts),
  // clamped to a finite 0..1 multiplier.
  const ambientMotion = () => {
    if (ctx.profile.id !== 'rail-compact') return 1;
    const raw = Number(ctx.ambientMotionScale ?? 1);
    return Number.isFinite(raw) ? clamp(raw, 0, 1) : 1;
  };
  const ambientRate = (mode: string) => ctx.profile.ambientTilesPerSec[mode === 'slow' ? 'slow' : 'normal'] * ambientMotion();
  const ambientCap = () => Math.max(ctx.profile.burstTiles, Math.ceil(ctx.profile.ambientTilesPerSec.normal / 6));
  // Full profile keeps its 4-tile batch; compact's slower rate coalesces into
  // 2-tile strips (ceil(7 / 4) = 2, clamped by burstTiles = 2).
  const ambientBatch = () => Math.min(ctx.profile.burstTiles, Math.max(1, Math.ceil(ctx.profile.ambientTilesPerSec.normal / 4)));
  const cancelAmbientStages = () => {
    for (const unit of ctx.units) if (unit?.stage && !unit.stage.burst) unit.stage = null;
  };
  const hasBurstWork = () => BURST_ORDER.some(index => !!ctx.units[index]?.stage?.burst);
  function ambientDecision(dt: number, order: readonly number[] = morphOrder()) {
    const mode = ctx.params.morphTickMode;
    if (ambientPaused || reducedMotion || mode === 'off' || ctx.params.cloudsEnabled === false
      || !order.length || ambientMotion() <= 0) return {kind: 'blocked' as const};
    const unit = ctx.units[order[rr % order.length]!];
    if (!unit) return {kind: 'blocked' as const};
    if (unit.pendingPromote) return {kind: 'clamp' as const};
    if (dt <= 0) return {kind: 'zero' as const};
    const cap = ambientCap(), batch = ambientBatch();
    const debt = Math.min(ambientDebt + ambientRate(mode) * dt, cap);
    const count = debt + 1e-9 < batch ? 0 : Math.min(Math.floor(debt + 1e-9), dt < 1 / 12 ? batch * 2 : cap);
    const remaining = unit.stage ? Math.max(0, unit.totalTiles - unit.stage.done) : unit.totalTiles;
    return {kind: 'run' as const, unit, cap, batch, debt, count, remaining};
  }

  function startStage(unit: SkyUnit, burst: boolean, source: SkyStageContext = ctx) {
    if (burst && unit.fade < 1) unit.fadeDur = Math.min(unit.fadeDur, BURST_FADE);
    unit.pendingPromote = false;
    unit.pendingBurst = false;
    unit.pendingSnap = null;
    const lead = stageLead(unit, source.profile, source.params.morphTickMode, source.frameDt, burst);
    const q = QUALITY[source.params.quality as keyof typeof QUALITY] || QUALITY.balanced;
    const snap = source.makeSnap(unit.index, source.params.quality, lead);
    unit.S.snapshot = snap;
    unit.stage = {snap, q, done: 0, burst, lead};
  }

  function promote(unit: SkyUnit, snap = reducedMotion) {
    const oldA = unit.A;
    unit.A = unit.B; unit.B = unit.S; unit.S = oldA;
    unit.snap = unit.pendingSnap;
    unit.fadeDur = unit.pendingFadeDur;
    unit.fade = snap ? 1 : 0;
    unit.burstFade = !snap && unit.pendingBurst;
    unit.pendingBurst = false;
    unit.pendingPromote = false;
    unit.pendingSnap = null;
  }

  function finishStage(unit: SkyUnit, dur: number) {
    if (unit.stage!.burst && unit.fade < 1) unit.fadeDur = Math.min(unit.fadeDur, BURST_FADE);
    unit.pendingBurst = unit.stage!.burst;
    unit.pendingSnap = unit.stage!.snap;
    unit.pendingFadeDur = dur;
    unit.pendingPromote = true;
    unit.stage = null;
    if (unit.fade >= 1) promote(unit);
  }

  function scheduleChanges() {
    for (const unit of ctx.units) {
      if (!unit) continue;
      const ref = unit.stage?.snap ?? unit.pendingSnap ?? unit.snap;
      if (!ref || !ctx.differs(unit, ref)) continue;
      if (!unit.stage?.burst) startStage(unit, true);
    }
  }

  function hasChanges() {
    return ctx.units.some(unit => {
      if (!unit) return false;
      const ref = unit.stage?.snap ?? unit.pendingSnap ?? unit.snap;
      return !!ref && ctx.differs(unit, ref);
    });
  }

  function runBakes(dt: number) {
    const profile = ctx.profile;
    const ambientFrozen = ambientMotion() <= 0;
    if (ambientPaused || ambientFrozen || reducedMotion || ctx.params.morphTickMode === 'off') cancelAmbientStages();
    if (ambientFrozen) ambientDebt = 0;
    let budget = profile.burstTiles;
    if (profile.tier === 2 && dt > 1 / 60) {
      budget = Math.min(2 * budget, Math.round(budget * dt * 60));
    }
    let bursting = false;
    for (const index of BURST_ORDER) {
      const unit = ctx.units[index];
      if (!unit || !unit.stage?.burst) continue;
      bursting = true;
      if (budget <= 0) continue;
      budget -= ctx.bakeStage(unit, budget);
      if (unit.stage!.done >= unit.totalTiles) finishStage(unit, BURST_FADE);
    }
    if (bursting) { ambientDebt = Math.min(ambientDebt, profile.burstTiles); return; }
    if (ambientPaused || ambientFrozen) { ambientDebt = 0; return; }
    const order = morphOrder(), mode = ctx.params.morphTickMode;
    if (reducedMotion || mode === 'off' || ctx.params.cloudsEnabled === false || !order.length) {
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
      return;
    }
    const decision = ambientDecision(dt, order);
    if (decision.kind !== 'run') {
      if (decision.kind === 'clamp' || decision.kind === 'blocked') ambientDebt = Math.min(ambientDebt, profile.burstTiles);
      return;
    }
    if (!decision.unit.stage) startStage(decision.unit, false);
    ambientDebt = decision.debt;
    if (decision.count <= 0) return;
    const consumed = ctx.bakeStage(decision.unit, decision.count);
    ambientDebt -= consumed;
    if (decision.unit.stage!.done >= decision.unit.totalTiles) {
      finishStage(decision.unit, modeFade());
      morphCycleCount++;
      rr = (rr + 1) % order.length;
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
    }
  }

  /** Cheap pure ambient-work probe: predicts whether runBakes(dt) would issue
   *  GL draws, without consuming debt or starting a stage. */
  function hasAmbientWork(dt: number) {
    if (hasBurstWork()) return false;
    const decision = ambientDecision(dt);
    return decision.kind === 'run' && decision.count > 0 && decision.remaining > 0;
  }

  /** CPU-only ambient pause: cancels debt/in-flight ambient stages while
   *  leaving bursts, parameter changes and CPU fades untouched. Resume adds
   *  no elapsed-time catch-up because debt is zeroed and never accrued while paused. */
  function setAmbientPaused(paused: boolean) {
    ambientPaused = !!paused;
    if (!ambientPaused) return;
    ambientDebt = 0;
    cancelAmbientStages();
  }

  /** Fades are scalar state only; consumers mix A/B directly in their shader. */
  function updateFades(dt: number) {
    for (const unit of ctx.units) {
      if (!unit) continue;
      const snap = reducedMotion || (dt <= 0 && (unit.burstFade || unit.pendingBurst));
      if (unit.fade < 1) unit.fade = snap ? 1 : Math.min(1, unit.fade + dt / unit.fadeDur);
      if (unit.fade >= 1) unit.burstFade = false;
      if (unit.fade >= 1 && unit.pendingPromote) promote(unit, snap);
    }
  }

  function setReducedMotion(enabled: boolean) {
    reducedMotion = enabled;
    if (enabled) {
      for (const unit of ctx.units) {
        if (!unit) continue;
        unit.fade = 1;
        if (unit.pendingPromote) promote(unit);
        if (unit.stage && !unit.stage.burst) unit.stage = null;
      }
    }
  }

  function reset() { ambientDebt = 0; rr = 0; }
  function isTransitioning() {
    // Ambient evolution runs at idle cadence; only requested changes keep hosts active.
    return hasChanges() || ctx.units.some(unit => unit && (unit.stage?.burst
      || (unit.pendingPromote && unit.pendingBurst) || (unit.burstFade && unit.fade < 1)));
  }

  return {startStage, scheduleChanges, runBakes, hasAmbientWork, hasBurstWork, setAmbientPaused,
    updateFades, setReducedMotion, isTransitioning, reset,
    get morphCycleCount() { return morphCycleCount; },
    get currentMorphUnit() { return morphOrder()[rr] ?? -1; }};
}
