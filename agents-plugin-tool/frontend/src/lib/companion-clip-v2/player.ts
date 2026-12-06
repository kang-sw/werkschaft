import type { Program } from "./compile.ts";
import type { EvaluateOptions, FrameSource } from "./playback.ts";
import { createSlot, releaseSlot, slotContinuity, slotLooping, slotState, stepSlot } from "./player-slot.ts";
import type { PlayerSlot, PlayOptions } from "./player-slot.ts";
import type { ValueInputs } from "./value.ts";

export type { PlayOptions } from "./player-slot.ts";

const EMPTY_HOOKS: EvaluateOptions = {};

export function createPlayer() {
  let active: PlayerSlot | undefined;
  let outgoing: PlayerSlot | undefined;
  let completed: { program: Program; token: unknown } | undefined;

  return {
    continuity() { return slotContinuity(active); },
    play(program: Program, options: PlayOptions = {}): boolean {
      if (active?.program === program && active.options.token === options.token && active.released === undefined) return true;
      if (completed?.program === program && completed.token === options.token) return false;
      if (active) {
        releaseSlot(active);
        outgoing = active;
      }
      if (outgoing && outgoing.program.expandedInstances + program.expandedInstances > 32) outgoing = undefined;
      completed = undefined;
      active = createSlot(program, options);
      return true;
    },
    stop(immediate = false): void {
      if (immediate) {
        active = undefined;
        outgoing = undefined;
      } else if (active) releaseSlot(active);
      completed = undefined;
    },
    frame(dt: number, inputs: ValueInputs, hooks: EvaluateOptions = EMPTY_HOOKS): FrameSource[] {
      const safeDt = Number.isFinite(dt) && dt > 0 ? Math.min(dt, 0.2) : 0.016;
      const sources: FrameSource[] = [];
      if (outgoing && stepSlot(outgoing, safeDt, inputs, hooks, sources)) outgoing = undefined;
      if (active && stepSlot(active, safeDt, inputs, hooks, sources)) {
        completed = { program: active.program, token: active.options.token };
        active = undefined;
      }
      return sources;
    },
    oneShot(): boolean {
      return active !== undefined && !slotLooping(active) && !active.holding && active.fadeOutAt === undefined;
    },
    state() { return active ? slotState(active) : null; },
  };
}
