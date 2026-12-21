// Bounded timeline collection for layered replay capture: the wire event
// union, the incremental 256-entry / 64 KiB UTF-8 cap collector, and the
// per-step layered-mixer snapshot diff that derives layer/fade transitions.
//
// Event timestamps are clamped non-decreasing and at most the horizon, so a
// collector fed by forward-only replay stepping always satisfies the Go
// validator (companion_studio_layered.go). seq/ttl_ms are integers by
// construction in the producers (see layered-replay-capture.ts).

export type CompanionStudioLayeredEvent =
  | { t_sec: number; type: "layer"; lane: string; clip: string; action: "enter" | "exit" | "change" }
  | { t_sec: number; type: "fade"; lane: string; clip: string; phase: "in" | "out" | "crossfade"; weight: number }
  | { t_sec: number; type: "mark"; clip: string; mark: string; lane?: string }
  | { t_sec: number; type: "spawn"; id: string; action: "spawn" | "despawn"; kind?: string; asset_id?: string; anchor?: string; seq: number; ttl_ms?: number };

export const LAYERED_EVENTS_MAX = 256;
export const LAYERED_EVENTS_MAX_BYTES = 64 * 1024;

const encoder = new TextEncoder();

/** Incremental cap collector: serialized size is tracked per event (the
 * JSON array brackets plus per-event bytes and commas), never by
 * re-serializing the whole timeline. Once a cap trips, later events are
 * dropped and `truncated` stays set (decision 6355). */
export class LayeredEventCollector {
  readonly events: CompanionStudioLayeredEvent[] = [];
  truncated = false;
  private bytes = 2; // "[]"
  private lastT = 0;
  private readonly horizonSec: number;

  constructor(horizonSec: number) { this.horizonSec = horizonSec; }

  add(event: CompanionStudioLayeredEvent): void {
    if (this.truncated) return;
    // Exact (unrounded) clamp: sub-millisecond stamps such as 0.0005s keep
    // their fractional time instead of snapping to whole milliseconds.
    const raw = Number.isFinite(event.t_sec) ? event.t_sec : this.lastT;
    const t = Math.min(Math.max(raw, this.lastT), this.horizonSec);
    const stamped = t === event.t_sec ? event : { ...event, t_sec: t };
    const json = JSON.stringify(stamped);
    const cost = encoder.encode(json).length + (this.events.length ? 1 : 0);
    if (this.events.length >= LAYERED_EVENTS_MAX || this.bytes + cost > LAYERED_EVENTS_MAX_BYTES) {
      this.truncated = true;
      return;
    }
    this.bytes += cost;
    this.lastT = t;
    this.events.push(stamped);
  }
}

/** One mixer layer in a snapshot, reduced to what the diff needs. */
export interface LayerSnap {
  id: string;
  clip: string;
  weight: number;
  fadingOut: boolean;
  finished: boolean;
}

export function clampWeight(weight: number): number {
  return Number.isFinite(weight) ? Math.min(1, Math.max(0, weight)) : 0;
}

const EPS = 0.001;

/**
 * Emits layer/fade transitions between two snapshots at time tSec.
 * Rules (deterministic, one pass per lane in snapshot order, then exits in
 * previous order): a lane appearing is `enter` (plus `fade in` when its
 * first weight is below 1); a clip change on a live lane is `change` (plus
 * `crossfade` when the previous weight was positive and the new one is
 * still fading in); reaching full weight is `fade in` at weight 1;
 * reaching zero weight (or vanishing while positive) is `fade out` at
 * weight 0, followed by `exit` when the lane is gone. A `finished` layer
 * is already gone (its tombstone snapshot lingers at weight 0), so the
 * transition into `finished` emits that fade-out/exit pair exactly once
 * and later finished snapshots stay silent; a lane reviving after a
 * finished tombstone enters afresh.
 */
export function diffLayerSnapshots(
  prev: ReadonlyMap<string, LayerSnap>,
  next: readonly LayerSnap[],
  tSec: number,
  emit: (event: CompanionStudioLayeredEvent) => void,
): void {
  const seen = new Set<string>();
  for (const layer of next) {
    seen.add(layer.id);
    const beforeSnap = prev.get(layer.id);
    const before = beforeSnap?.finished ? undefined : beforeSnap;
    const weight = clampWeight(layer.weight);
    if (layer.finished) {
      if (before) {
        if (before.weight > EPS) {
          emit({ t_sec: tSec, type: "fade", lane: layer.id, clip: before.clip, phase: "out", weight: 0 });
        }
        emit({ t_sec: tSec, type: "layer", lane: layer.id, clip: before.clip, action: "exit" });
      }
      continue;
    }
    if (!before) {
      emit({ t_sec: tSec, type: "layer", lane: layer.id, clip: layer.clip, action: "enter" });
      if (weight < 1 - EPS) emit({ t_sec: tSec, type: "fade", lane: layer.id, clip: layer.clip, phase: "in", weight });
      continue;
    }
    if (before.clip !== layer.clip) {
      emit({ t_sec: tSec, type: "layer", lane: layer.id, clip: layer.clip, action: "change" });
      if (before.weight > EPS && weight < 1 - EPS) {
        emit({ t_sec: tSec, type: "fade", lane: layer.id, clip: layer.clip, phase: "crossfade", weight });
      }
      continue;
    }
    if (before.weight < 1 - EPS && weight >= 1 - EPS) {
      emit({ t_sec: tSec, type: "fade", lane: layer.id, clip: layer.clip, phase: "in", weight });
    } else if (before.weight > EPS && weight <= EPS) {
      emit({ t_sec: tSec, type: "fade", lane: layer.id, clip: layer.clip, phase: "out", weight: 0 });
    }
  }
  for (const before of prev.values()) {
    if (seen.has(before.id) || before.finished) continue;
    if (before.weight > EPS) {
      emit({ t_sec: tSec, type: "fade", lane: before.id, clip: before.clip, phase: "out", weight: 0 });
    }
    emit({ t_sec: tSec, type: "layer", lane: before.id, clip: before.clip, action: "exit" });
  }
}
