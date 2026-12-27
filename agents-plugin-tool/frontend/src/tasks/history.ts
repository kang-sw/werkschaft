import type { LivePoint, Measurement, Snapshot, Status } from "./contract.ts";
import { POLL_INTERVAL_MS } from "./polling.ts";

/** Charts show the points of (latest - WINDOW_MS, latest]. */
export const WINDOW_MS = 60_000;
export const MAX_POINTS = 60;

// Tolerates a sample from the server's 1s cache followed by a fresh one, but
// not a missing 2s sample or 5s bucket.
const GAP_FACTOR = 1.75;

interface Placed {
  readonly ts: number;
  /** Do not connect this point to the one before it. */
  gap: boolean;
  /** Expected distance to the next point of the same source. */
  readonly step_ms: number;
  /** True for a host sample, false for a point from the server's history. */
  readonly sampled: boolean;
  /** The server reported a gap before this point. */
  readonly gap_before: boolean;
}

/** Null is unavailable and breaks the line. */
export interface AggregateSample extends Placed {
  readonly cpu_pct: Measurement;
  readonly mem_pct: Measurement;
  readonly disk_read_bps: Measurement;
  readonly disk_write_bps: Measurement;
  /** Both disk rates are zero, but the server cannot tell zero from unavailable. */
  readonly disk_unverified: boolean;
}

/** Null is unavailable. `core_pct` can be shorter in points from before a core came online. */
export interface LiveSample extends Placed, Readonly<LivePoint> {}

export type AggregateKey = "cpu_pct" | "mem_pct" | "disk_read_bps" | "disk_write_bps";

const measured = (value: Measurement, status: Status): Measurement => (status === "ok" ? value : null);

function link<T extends Placed>(series: T[], index: number): void {
  const point = series[index];
  if (!point) return;
  const before = series[index - 1];
  // Connected if the earlier point still covers this time, or if it lies in the
  // slot just before this one. The second case joins a sample to a wider bucket.
  point.gap = before !== undefined && (point.gap_before ||
    (point.ts - before.ts > before.step_ms * GAP_FACTOR && point.ts - before.ts > point.step_ms));
}

/** Inserts by time. Samples arrive in order, so the search normally ends at the tail. */
function insert<T extends Placed>(series: T[], point: T): void {
  let index = series.length;
  while (index > 0 && series[index - 1]!.ts > point.ts) index--;
  const twin = series[index - 1];
  if (twin?.ts === point.ts) {
    if (twin.sampled && !point.sampled) return;
    series[--index] = point;
  } else {
    series.splice(index, 0, point);
  }
  link(series, index);
  link(series, index + 1);
}

/** Bounded client series of one panel, placed by sample time. */
export class TaskHistory {
  private readonly aggregatePoints: AggregateSample[] = [];
  private readonly livePoints: LiveSample[] = [];
  private latest: number | null = null;

  /** CPU, memory and disk, oldest first. Starts with the server's history. */
  get aggregate(): readonly AggregateSample[] {
    return this.aggregatePoints;
  }

  /** Cores and network, oldest first. Covers only the time since open. */
  get live(): readonly LiveSample[] {
    return this.livePoints;
  }

  /** Time of the latest snapshot (epoch ms), the right edge of every chart. */
  get latestTs(): number | null {
    return this.latest;
  }

  append(snapshot: Snapshot): void {
    const { capabilities, history, host } = snapshot;
    const { status, ts } = host;
    // The wall clock was set back, so older points have no valid age any more.
    if (this.latest !== null && ts < this.latest) this.aggregatePoints.length = this.livePoints.length = 0;
    this.latest = ts;

    if (history) {
      const inWindow = (point: { ts: number }): boolean => point.ts > ts - WINDOW_MS && point.ts <= ts;
      for (const point of history.aggregate) {
        if (!inWindow(point)) continue;
        const { disk_read_bps: read, disk_write_bps: write } = point;
        insert(this.aggregatePoints, {
          ts: point.ts,
          gap: false,
          step_ms: history.aggregate_step_ms,
          sampled: false,
          gap_before: point.gap_before === true,
          cpu_pct: point.cpu_pct,
          mem_pct: point.mem_pct,
          disk_read_bps: capabilities.disk ? read : null,
          disk_write_bps: capabilities.disk ? write : null,
          disk_unverified: capabilities.disk && !history.disk_validity_known && read === 0 && write === 0,
        });
      }
      for (const point of history.live) {
        if (!inWindow(point)) continue;
        insert(this.livePoints, {
          ts: point.ts,
          gap: false,
          step_ms: POLL_INTERVAL_MS,
          sampled: false,
          gap_before: false,
          core_pct: point.core_pct,
          net_rx_bps: point.net_rx_bps,
          net_tx_bps: point.net_tx_bps,
        });
      }
    }

    const sample = { ts, gap: false, step_ms: POLL_INTERVAL_MS, sampled: true, gap_before: false };
    insert(this.aggregatePoints, {
      ...sample,
      cpu_pct: measured(host.cpu_pct, status.cpu),
      mem_pct: measured(host.mem_pct, status.memory),
      disk_read_bps: measured(host.disk_read_bps, status.disk),
      disk_write_bps: measured(host.disk_write_bps, status.disk),
      disk_unverified: false,
    });
    insert(this.livePoints, {
      ...sample,
      core_pct: status.cores === "ok" ? host.core_pct : host.core_pct.map(() => null),
      net_rx_bps: measured(host.net_rx_bps, status.network),
      net_tx_bps: measured(host.net_tx_bps, status.network),
    });
    this.trim(this.aggregatePoints);
    this.trim(this.livePoints);
  }

  /** Milliseconds from a point to the latest snapshot, never negative. */
  age(ts: number): number {
    return Math.max(0, (this.latest ?? ts) - ts);
  }

  /** Horizontal position in a chart of this width. The latest snapshot is at `width`. */
  x(ts: number, width: number): number {
    return width * (1 - this.age(ts) / WINDOW_MS);
  }

  /** Largest valid value in the window, or null if there is none. */
  peak(key: AggregateKey): Measurement {
    const disk = key === "disk_read_bps" || key === "disk_write_bps";
    let peak: Measurement = null;
    for (const point of this.aggregatePoints) {
      const value = disk && point.disk_unverified ? null : point[key];
      if (value !== null && (peak === null || value > peak)) peak = value;
    }
    return peak;
  }

  private trim(series: Placed[]): void {
    const end = this.latest! - WINDOW_MS;
    while (series.length > MAX_POINTS || (series.length > 0 && series[0]!.ts <= end)) series.shift();
    if (series[0]) series[0].gap = false;
  }
}
