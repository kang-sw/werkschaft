import type { MixerOverlay } from "../companion-state-machine/types.ts";
import { DIRECTED_OVERLAY_ID } from "../companion-state-machine/legacy-adapter.ts";
import type { PlayerSlot } from "./player-slot.ts";
import { slotLooping } from "./player-slot.ts";

/** Reused selection storage: four script slots, with the fourth yielding to directed. */
export function createDirectedSelection(maxOverlays: number) {
  const active: MixerOverlay[] = [];
  const selection: {
    active: MixerOverlay[];
    displaced?: MixerOverlay;
    excess: boolean;
    duplicateDirected: boolean;
  } = { active, excess: false, duplicateDirected: false };
  return {
    select(raw: readonly MixerOverlay[] | undefined) {
      active.length = 0;
      selection.displaced = undefined;
      selection.excess = false;
      selection.duplicateDirected = false;
      let directed: MixerOverlay | undefined;
      let scripts = 0;
      for (let i = 0; raw && i < raw.length; ++i) {
        const overlay = raw[i]!;
        if (overlay?.id === DIRECTED_OVERLAY_ID) {
          if (directed) selection.duplicateDirected = true;
          else directed = overlay;
        } else {
          if (scripts < maxOverlays) active.push(overlay);
          ++scripts;
        }
      }
      selection.excess = scripts > maxOverlays;
      if (directed) {
        if (active.length === maxOverlays) selection.displaced = active.pop();
        active.push(directed);
      }
      return selection;
    },
  };
}

/** Displacement preserves absolute clip time, including section/range offsets. */
export function displacedSlotFinished(slot: PlayerSlot): boolean {
  const end = slot.options.range?.[1] ?? slot.options.duration_s ?? slot.playback.info.duration / 1000;
  return !slotLooping(slot) && slot.elapsed >= end;
}

/** Reuse playback and its running clock, but enter again through the normal fade. */
export function resumeDisplacedSlot(slot: PlayerSlot): void {
  slot.released = undefined;
  slot.fadeOutAt = undefined;
  slot.exitWeight = undefined;
  slot.holding = false;
  slot.enterTime = 0;
}
