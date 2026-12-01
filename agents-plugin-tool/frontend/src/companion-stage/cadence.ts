// Returns the advanced frame slot when a draw is due, else null. The slot keeps
// the cadence phase: rounded rAF timestamps (33.3 vs 33.333ms) otherwise discard
// a fraction each draw and repeatedly skip a whole frame (30 FPS became ~20).
// Missed slots advance the slot without a catch-up rendering burst.
export function dueSlot(slot: number, now: number, interval: number): number | null {
  if (!Number.isFinite(now) || !(interval > 0) || !Number.isFinite(interval)) return null;
  if (!Number.isFinite(slot)) return now;
  if (now - slot + 0.01 < interval) return null;
  return slot + Math.max(1, Math.floor((now - slot + 0.01) / interval)) * interval;
}
