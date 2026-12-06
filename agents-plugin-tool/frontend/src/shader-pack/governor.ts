import type { PackQuality, TargetPlan } from "./targets.ts";

export const GOVERNOR_SAMPLES = 8;
export const GOVERNOR_PRESSURE_RATIO = 1.1;
export const GOVERNOR_HEALTHY_RATIO = .65;
export const GOVERNOR_HEALTHY_MS = 10000;
export const GOVERNOR_DOWN_COOLDOWN_MS = 1000;
const LEVELS: readonly PackQuality[] = ["low", "balanced", "high"];

export interface GovernorHooks {
  quality(): PackQuality;
  setQuality(level: PackQuality): TargetPlan | null;
  fits(level: PackQuality): boolean;
}

/** Eight-frame rolling pressure vs the current cadence budget; recovery needs
 * ten continuous seconds below 65%, with no sampling gap above three budgets
 * (at least 1 s). A level change starts a fresh window; no timers or GL. */
export function createQualityGovernor(hooks: GovernorHooks) {
  const samples = new Float64Array(GOVERNOR_SAMPLES);
  let cursor = 0, filled = 0, sum = 0, healthySince: number | null = null;
  let previous: number | null = null, lastDown = -Infinity;
  function reset() { samples.fill(0); cursor = filled = sum = 0; healthySince = previous = null; }
  function down(now: number, budgetPressure = false): void {
    healthySince = null;
    const index = LEVELS.indexOf(hooks.quality());
    if (index > 0 && (budgetPressure || now - lastDown >= GOVERNOR_DOWN_COOLDOWN_MS)) {
      hooks.setQuality(LEVELS[index - 1]!); lastDown = now; reset();
    }
  }
  return {
    reset() { reset(); lastDown = -Infinity; },
    plan(plan: TargetPlan, now: number) { if (plan.overBudget) down(now, true); },
    observe(milliseconds: number, budget: number, now: number) {
      const ratio = Math.max(0, milliseconds) / budget;
      sum -= samples[cursor]!; samples[cursor] = ratio; sum += ratio;
      cursor = (cursor + 1) % GOVERNOR_SAMPLES; filled = Math.min(GOVERNOR_SAMPLES, filled + 1);
      if (filled === GOVERNOR_SAMPLES && sum / filled > GOVERNOR_PRESSURE_RATIO) { down(now); return; }
      if (ratio > GOVERNOR_HEALTHY_RATIO || previous !== null && now - previous > Math.max(1000, budget * 3)) healthySince = null;
      previous = now;
      if (ratio > GOVERNOR_HEALTHY_RATIO) return;
      healthySince ??= now;
      if (now - healthySince < GOVERNOR_HEALTHY_MS) return;
      const index = LEVELS.indexOf(hooks.quality()), higher = LEVELS[index + 1];
      if (higher && hooks.fits(higher)) { hooks.setQuality(higher); reset(); }
    },
  };
}
