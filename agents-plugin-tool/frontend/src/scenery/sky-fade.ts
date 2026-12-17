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
  differs(unit: SkyUnit, snap: SkySnapshot): boolean;
  bakeStage(unit: SkyUnit, count: number): number;
}

export function createSkyFade(ctx: FadeContext) {
  let ambientDebt = 0, rr = 0, morphCycleCount = 0;
  let reducedMotion = false;
  const morphOrder = () => ROUND_ROBIN.filter(i => i !== 2 && ctx.profile.enabledMask[i]);
  const modeFade = () => MORPH_FADE[ctx.params.morphTickMode as keyof typeof MORPH_FADE];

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
    if (reducedMotion || ctx.params.morphTickMode === 'off') {
      for (const unit of ctx.units) if (unit?.stage && !unit.stage.burst) unit.stage = null;
    }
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
    const order = morphOrder(), mode = ctx.params.morphTickMode;
    if (reducedMotion || mode === 'off' || !order.length) { ambientDebt = Math.min(ambientDebt, profile.burstTiles); return; }
    const unit = ctx.units[order[rr % order.length]!]!;
    if (unit.pendingPromote) { ambientDebt = Math.min(ambientDebt, profile.burstTiles); return; }
    if (dt <= 0) return;
    if (!unit.stage) startStage(unit, false);
    ambientDebt += profile.ambientTilesPerSec[mode === 'slow' ? 'slow' : 'normal'] * dt;
    // Idle hosts render at 6 Hz. Spend their elapsed share in one strip,
    // bounded even on resume. At 60 Hz batch small strips to leave drift-only frames.
    const cap = Math.max(profile.burstTiles, Math.ceil(profile.ambientTilesPerSec.normal / 6));
    const batch = Math.min(profile.burstTiles, Math.ceil(profile.ambientTilesPerSec.normal / 30));
    ambientDebt = Math.min(ambientDebt, cap);
    if (ambientDebt + 1e-9 < batch) return;
    const count = Math.min(Math.floor(ambientDebt + 1e-9), dt < 1 / 12 ? batch * 2 : cap);
    const consumed = ctx.bakeStage(unit, count);
    ambientDebt -= consumed;
    if (unit.stage!.done >= unit.totalTiles) {
      finishStage(unit, modeFade());
      morphCycleCount++;
      rr = (rr + 1) % order.length;
      ambientDebt = Math.min(ambientDebt, profile.burstTiles);
    }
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

  return {startStage, scheduleChanges, runBakes, updateFades, setReducedMotion, isTransitioning, reset,
    get morphCycleCount() { return morphCycleCount; },
    get currentMorphUnit() { return morphOrder()[rr] ?? -1; }};
}
