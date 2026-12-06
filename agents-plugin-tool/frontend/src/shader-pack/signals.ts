import { compileExpression, evaluateExpression } from "./expr.ts";
import type { CompiledExpression } from "./expr.ts";
import { ENGINE_IDENTIFIERS, SIM_PRESETS } from "./manifest-types.ts";
import type { ShaderPackManifest, SignalSpec } from "./manifest-types.ts";

interface SignalState {
  spec: SignalSpec;
  slot: number;
  epochSlot: number;
  program: CompiledExpression;
  previous: number;
  primed: boolean;
  remaining: number;
  velocity: number;
}

export interface SignalSnapshot {
  signals: Array<{
    name: string; type: SignalSpec["type"]; value: number; epoch: number;
    previous: number; primed: boolean; remaining: number; velocity: number;
  }>;
}

/** One bank per mounted pack. Construct only after manifest validation.
 * Engine slots keep ENGINE_IDENTIFIERS order; params, sim outputs, then declared
 * signals follow. Cache slot(name) during setup and set(index, value) per frame.
 * Host owns time/frame; step writes dt and advances only declared signals.
 */
export class SignalBank {
  readonly slots: ReadonlyMap<string, number>;
  readonly values: Float64Array;
  private readonly states: SignalState[] = [];
  private readonly dtSlot: number;

  constructor(manifest: ShaderPackManifest, extraSimSignalNames: readonly string[] = []) {
    const slots = new Map<string, number>();
    const defaults: number[] = [];
    const add = (name: string, value = 0): number => {
      const existing = slots.get(name);
      if (existing !== undefined) return existing;
      const index = slots.size;
      slots.set(name, index); defaults.push(value);
      return index;
    };
    for (const name of ENGINE_IDENTIFIERS) add(name);
    for (const [name, param] of Object.entries(manifest.params ?? {})) {
      if (param.type === "float" || param.type === "int" || param.type === "bool") {
        add(name, Number(param.default));
      }
    }
    for (const pass of manifest.passes) {
      if (pass.type === "sim") for (const name of SIM_PRESETS[pass.preset].signals) add(name);
    }
    for (const name of extraSimSignalNames) add(name);
    for (const spec of manifest.signals ?? []) {
      const source = spec.type === "edge" ? spec.input : spec.type === "latch" ? spec.trigger :
        spec.type === "spring" ? spec.target : spec.expr;
      // Compile before adding this signal: only earlier declarations are visible.
      const program = compileExpression(source, slots);
      const slot = add(spec.name);
      const epochSlot = spec.type === "edge" ? add(spec.name + "_epoch") : -1;
      this.states.push({ spec, slot, epochSlot, program, previous: 0, primed: false, remaining: 0, velocity: 0 });
    }
    this.slots = slots;
    this.values = new Float64Array(defaults);
    this.dtSlot = this.slot("dt");
  }

  slot(name: string): number {
    const slot = this.slots.get(name);
    if (slot === undefined) throw new RangeError("unknown signal identifier: " + name);
    return slot;
  }

  get(nameOrSlot: string | number): number {
    return this.values[typeof nameOrSlot === "string" ? this.slot(nameOrSlot) : nameOrSlot]!;
  }

  /** Host inputs: engine identifiers, scalar params and sim-published values. */
  set(nameOrSlot: string | number, value: number): void {
    const slot = typeof nameOrSlot === "string" ? this.slot(nameOrSlot) : nameOrSlot;
    if (!Number.isInteger(slot) || slot < 0 || slot >= this.values.length) throw new RangeError("invalid signal slot");
    this.values[slot] = Number.isFinite(value) ? value : 0;
  }

  compile(source: string): CompiledExpression { return compileExpression(source, this.slots); }
  evaluate(program: CompiledExpression): number { return evaluateExpression(program, this.values); }

  step(dtSeconds: number): void {
    const dt = Number.isFinite(dtSeconds) ? Math.max(0, dtSeconds) : 0;
    this.values[this.dtSlot] = dt;
    for (const state of this.states) {
      const spec = state.spec, input = this.evaluate(state.program);
      let value = input;
      if (spec.type === "edge") {
        // Prime without a synthetic crossing at mount. Equality belongs to
        // arrival at the threshold; remaining exactly there does not retrigger.
        const rising = state.primed && state.previous < spec.threshold && input >= spec.threshold;
        const falling = state.primed && state.previous > spec.threshold && input <= spec.threshold;
        const direction = spec.direction ?? "rising";
        value = Number(direction === "both" ? rising || falling : direction === "rising" ? rising : falling);
        if (value) this.values[state.epochSlot] = this.values[state.epochSlot]! + 1;
      } else if (spec.type === "latch") {
        // A trigger sampled this frame starts a full window at this frame's time.
        if (input !== 0 && state.previous === 0) state.remaining = spec.durationMs / 1000;
        else state.remaining = Math.max(0, state.remaining - dt);
        value = Number(state.remaining > 1e-12);
      } else if (spec.type === "spring" && dt === 0) {
        value = this.values[state.slot]!;
      } else if (spec.type === "spring") {
        const w = 2 * Math.PI * spec.frequencyHz, z = spec.damping ?? 1;
        const x = this.values[state.slot]! - input, v = state.velocity;
        // Exact constant-target solution of x'' + 2*z*w*x' + w*w*x = 0.
        // Splitting a held-target interval changes only floating point rounding.
        let next: number, velocity: number;
        if (z === 1) {
          const e = Math.exp(-w * dt), b = v + w * x;
          next = (x + b * dt) * e;
          velocity = (v - w * b * dt) * e;
        } else if (z < 1) {
          const a = z * w, b = w * Math.sqrt(1 - z * z);
          const e = Math.exp(-a * dt), c = Math.cos(b * dt), s = Math.sin(b * dt);
          next = e * (x * c + (v + a * x) * s / b);
          velocity = e * (v * c - (a * v + w * w * x) * s / b);
        } else {
          const root = Math.sqrt(z * z - 1), r1 = -w / (z + root), r2 = -w * (z + root);
          const c1 = (v - r2 * x) / (r1 - r2), c2 = x - c1;
          const e1 = Math.exp(r1 * dt), e2 = Math.exp(r2 * dt);
          next = c1 * e1 + c2 * e2;
          velocity = r1 * c1 * e1 + r2 * c2 * e2;
        }
        value = input + next;
        state.velocity = velocity;
      }
      this.values[state.slot] = value;
      state.previous = input;
      state.primed = true;
    }
  }

  /** Hot-reload operations allocate off the frame path. Engine/sim inputs stay host-owned. */
  snapshot(): SignalSnapshot {
    return { signals: this.states.map(s => ({
      name: s.spec.name, type: s.spec.type, value: this.values[s.slot]!,
      epoch: s.epochSlot < 0 ? 0 : this.values[s.epochSlot]!,
      previous: s.previous, primed: s.primed, remaining: s.remaining, velocity: s.velocity,
    })) };
  }

  restore(snapshot: SignalSnapshot): void {
    for (const state of this.states) {
      const old = snapshot.signals.find(s => s.name === state.spec.name && s.type === state.spec.type);
      if (!old) continue;
      this.values[state.slot] = old.value;
      if (state.epochSlot >= 0) this.values[state.epochSlot] = old.epoch;
      state.previous = old.previous; state.primed = old.primed;
      state.remaining = old.remaining; state.velocity = old.velocity;
    }
  }
}
