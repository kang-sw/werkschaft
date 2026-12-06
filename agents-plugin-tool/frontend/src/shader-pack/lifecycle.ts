import type { CompiledExpression } from "./expr.ts";
import type { LifecycleMode, LifecycleSpec, PassType } from "./manifest-types.ts";
import type { SignalBank } from "./signals.ts";

export interface LifecycleSnapshot {
  ran: boolean; dirty: boolean; lastRunMs: number; baseline: Float64Array;
}

/** Pure gate: the engine must call shouldRun BEFORE any GL bind, clear or draw.
 * markRan commits the last-run watch baseline only after successful work (for a
 * tiled bake, after the completed bake). invalidate keeps host events pending
 * while when is false or cooldown has not elapsed.
 */
export class PassLifecycle {
  readonly mode: LifecycleMode;
  private readonly bank: SignalBank;
  private readonly when: CompiledExpression | null;
  private readonly watchSlots: number[];
  private readonly epsilons: Float64Array;
  private readonly baseline: Float64Array;
  private readonly invalidators: number[];
  private readonly intervalMs: number;
  private readonly cooldownMs: number;
  private ran = false;
  private dirty = true;
  private lastRunMs = 0;

  constructor(bank: SignalBank, passType: PassType, spec: LifecycleSpec = {}) {
    this.bank = bank;
    this.mode = spec.mode ?? (passType === "init" || passType === "bake" || passType === "tiled" ? "once" : "always");
    this.when = spec.when === undefined ? null : bank.compile(spec.when);
    this.watchSlots = (spec.watch ?? []).map(w => bank.slot(w.var));
    this.epsilons = new Float64Array((spec.watch ?? []).map(w => w.epsilon ?? 0));
    this.baseline = new Float64Array(this.watchSlots.length);
    this.invalidators = (spec.invalidateOn ?? []).map(name => bank.slot(name));
    this.intervalMs = spec.intervalMs ?? 0;
    this.cooldownMs = spec.cooldownMs ?? 0;
  }

  shouldRun(nowMs: number): boolean {
    if (!Number.isFinite(nowMs)) return false;
    // Capture a pulse even when when/cooldown suppresses this frame's run.
    for (const slot of this.invalidators) if (this.bank.values[slot] !== 0) this.dirty = true;
    if (this.when && this.bank.evaluate(this.when) === 0) return false;
    if (this.mode === "always") return true;
    if (!this.ran) return true;
    if ((this.mode === "on-change" || this.mode === "interval") && nowMs - this.lastRunMs < this.cooldownMs) return false;
    if (this.dirty) return true;
    if (this.mode === "once") return false;
    if (this.mode === "interval") return nowMs - this.lastRunMs >= this.intervalMs;
    for (let i = 0; i < this.watchSlots.length; i++) {
      if (Math.abs(this.bank.values[this.watchSlots[i]!]! - this.baseline[i]!) > this.epsilons[i]!) return true;
    }
    return false;
  }

  markRan(nowMs: number): void {
    this.ran = true; this.dirty = false; this.lastRunMs = nowMs;
    for (let i = 0; i < this.watchSlots.length; i++) this.baseline[i] = this.bank.values[this.watchSlots[i]!]!;
  }

  /** Host chooses affected passes: resize only viewport-relative writers;
   * context restore / hot reload every rebuilt once or on-change pass. */
  invalidate(): void { this.dirty = true; }

  snapshot(): LifecycleSnapshot {
    return { ran: this.ran, dirty: this.dirty, lastRunMs: this.lastRunMs, baseline: this.baseline.slice() };
  }

  /** Only restore when pass configuration and watched identifier order match. */
  restore(state: LifecycleSnapshot): void {
    if (state.baseline.length !== this.baseline.length) throw new Error("Lifecycle watch shape changed");
    this.ran = state.ran; this.dirty = state.dirty; this.lastRunMs = state.lastRunMs;
    this.baseline.set(state.baseline);
  }
}
