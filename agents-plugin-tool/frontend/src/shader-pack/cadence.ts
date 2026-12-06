import type { CompiledExpression } from "./expr.ts";
import type { CadenceSpec } from "./manifest-types.ts";
import type { SignalBank } from "./signals.ts";

export interface CadenceDecision { active: boolean; fps: number }

/** Reports desired pacing; scheduling and the no-cadence default belong to the host. */
export class PackCadence {
  private readonly bank: SignalBank;
  private readonly spec: CadenceSpec | undefined;
  private readonly program: CompiledExpression | null;
  private readonly decision: CadenceDecision = { active: false, fps: 0 };

  constructor(bank: SignalBank, spec?: CadenceSpec) {
    this.bank = bank; this.spec = spec;
    this.program = spec ? bank.compile(spec.activeWhen) : null;
  }

  /** Reuses its result object. null means the host chooses its usual cadence. */
  evaluate(): CadenceDecision | null {
    if (!this.spec || !this.program) return null;
    const active = this.bank.evaluate(this.program) !== 0;
    this.decision.active = active;
    this.decision.fps = active ? this.spec.activeFps : this.spec.idleFps;
    return this.decision;
  }
}
