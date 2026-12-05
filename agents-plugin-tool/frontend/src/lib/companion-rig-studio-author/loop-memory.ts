import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

export type StudioLoopRange = [number, number];

/** A finite, ordered `[start, end]` loop; `true`/`false`/malformed ranges yield undefined. */
export function partialLoop(loop: ClipV2Document["loop"]): StudioLoopRange | undefined {
  if (!Array.isArray(loop)) return undefined;
  const [start, end] = loop;
  return Number.isFinite(start) && Number.isFinite(end) && start < end ? [start, end] : undefined;
}

/** Clamp a remembered range into `[0, duration]`; an empty result is dropped. */
export function loopForDuration(range: StudioLoopRange | undefined, duration: number): StudioLoopRange | undefined {
  if (!range || !range.every(Number.isFinite)) return undefined;
  const start = Math.max(0, Math.min(range[0], duration));
  const end = Math.max(0, Math.min(range[1], duration));
  return start < end ? [start, end] : undefined;
}

/** Per-clip memory of partial loop ranges, so toggling the loop off and on restores the
 * authored range instead of collapsing to the full clip. */
export function createStudioLoopMemory() {
  const ranges = new Map<string, StudioLoopRange>();
  return {
    /** Remember a document's partial range; otherwise forget it unless `keep` is set. */
    observe(key: string, loop: ClipV2Document["loop"], keep = false) {
      const range = partialLoop(loop);
      if (range) ranges.set(key, range); else if (!keep) ranges.delete(key);
    },
    /** The loop value after toggling: off when looping, else the remembered range or the full duration. */
    toggle(key: string, loop: ClipV2Document["loop"], duration: number): ClipV2Document["loop"] {
      if (loop) { this.observe(key, loop, loop === true); return false; }
      const range = loopForDuration(ranges.get(key), duration);
      if (range) { ranges.set(key, range); return range; }
      ranges.delete(key);
      return [0, Number(duration.toFixed(3))];
    },
    forget(key: string) { ranges.delete(key); },
    prune(has: (key: string) => boolean) { for (const key of ranges.keys()) if (!has(key)) ranges.delete(key); },
    clear() { ranges.clear(); },
  };
}
