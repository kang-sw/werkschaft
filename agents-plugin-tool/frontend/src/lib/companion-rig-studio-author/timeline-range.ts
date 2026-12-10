/** Timeline `S` range marking: pure state transitions shared by the keyboard controller,
 * the overlay renderer, and the range capture request. No DOM or bridge access here. */

/** Spans narrower than this never confirm; the start pin stays active instead. */
export const TIMELINE_RANGE_MIN_SPAN_SEC = 1e-4;
/** Digit shortcuts `1`..`9` choose the number of equal sub-intervals. */
export const TIMELINE_RANGE_MAX_SPLITS = 9;

/** `scope` names the pack + clip the marks belong to; any other scope reads as idle. */
export type TimelineRangeState =
  | { readonly kind: "idle" }
  | { readonly kind: "start-marked"; readonly scope: string; readonly startSec: number }
  | { readonly kind: "range-confirmed"; readonly scope: string; readonly startSec: number; readonly endSec: number };

/** started: first mark; confirmed: second mark closed a non-empty range;
 * zero-width: second mark too close to the first, start kept; restarted: a mark after a confirmed range. */
export type TimelineRangeMarkOutcome = "started" | "confirmed" | "zero-width" | "restarted";

export const TIMELINE_RANGE_IDLE: TimelineRangeState = Object.freeze({ kind: "idle" as const });

export interface TimelineRangeInterval { readonly startSec: number; readonly endSec: number }

/** Scope key for the selected clip of a pack; undefined when no clip is selected (marking is a no-op). */
export function timelineRangeScope(packId: string | undefined, clipKey: string | undefined): string | undefined {
  if (typeof clipKey !== "string" || !clipKey) return undefined;
  return (packId ?? "") + "\u0000" + clipKey;
}

/** Drops marks that belong to a different (or no) clip so stale times can never be captured. */
export function scopeTimelineRange(state: TimelineRangeState, scope: string | undefined): TimelineRangeState {
  return state.kind !== "idle" && state.scope !== scope ? TIMELINE_RANGE_IDLE : state;
}

/** One `S` press at `atSec` (the playhead). Reverse-order marks normalize to [min, max]. */
export function markTimelineRange(state: TimelineRangeState, scope: string, atSec: number): { state: TimelineRangeState; outcome: TimelineRangeMarkOutcome } {
  const current = scopeTimelineRange(state, scope);
  if (current.kind === "start-marked") {
    if (Math.abs(atSec - current.startSec) < TIMELINE_RANGE_MIN_SPAN_SEC) return { state: current, outcome: "zero-width" };
    return { state: { kind: "range-confirmed", scope, startSec: Math.min(current.startSec, atSec), endSec: Math.max(current.startSec, atSec) }, outcome: "confirmed" };
  }
  return { state: { kind: "start-marked", scope, startSec: atSec }, outcome: current.kind === "range-confirmed" ? "restarted" : "started" };
}

/** The confirmed range clamped to [0, durationSec], or undefined when nothing non-empty remains
 * (not confirmed, other scope, or the clip shrank under the marks). */
export function confirmedTimelineRange(state: TimelineRangeState, scope: string | undefined, durationSec: number): TimelineRangeInterval | undefined {
  const current = scopeTimelineRange(state, scope);
  if (current.kind !== "range-confirmed") return undefined;
  const limit = Math.max(0, Number.isFinite(durationSec) ? durationSec : 0);
  const startSec = Math.max(0, Math.min(limit, current.startSec)), endSec = Math.max(0, Math.min(limit, current.endSec));
  return endSec - startSec < TIMELINE_RANGE_MIN_SPAN_SEC ? undefined : { startSec, endSec };
}

/** `splits` equal contiguous sub-intervals `[t_i, t_{i+1}]` of the range clamped to [0, durationSec];
 * the last interval ends exactly at the clamped end. Throws RangeError outside 1..TIMELINE_RANGE_MAX_SPLITS. */
export function partitionTimelineRange(startSec: number, endSec: number, splits: number, durationSec: number): TimelineRangeInterval[] {
  if (!Number.isInteger(splits) || splits < 1 || splits > TIMELINE_RANGE_MAX_SPLITS) throw new RangeError("Invalid timeline range split count");
  const limit = Math.max(0, Number.isFinite(durationSec) ? durationSec : 0);
  const lo = Math.max(0, Math.min(limit, Math.min(startSec, endSec))), hi = Math.max(0, Math.min(limit, Math.max(startSec, endSec)));
  const at = (i: number) => i === splits ? hi : lo + (hi - lo) * i / splits;
  return Array.from({ length: splits }, (_, i) => ({ startSec: at(i), endSec: at(i + 1) }));
}

/** Composer citation for a split range, e.g. `[t 1.20s~1.91s (3분할)]`. */
export function formatTimelineRangeMention(startSec: number, endSec: number, splits: number): string {
  return `[t ${startSec.toFixed(2)}s~${endSec.toFixed(2)}s (${splits}분할)]`;
}
