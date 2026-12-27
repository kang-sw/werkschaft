import type { ActivityLeaseHandle } from "../lib/activity-lease.ts";
import type { Snapshot } from "./contract.ts";

/** Least time between two request starts, also across hide, pause and transfer. */
export const POLL_INTERVAL_MS = 2_000;
/** Limit for one request, including its body. */
export const REQUEST_TIMEOUT_MS = 10_000;

const ENDPOINT = "/api/tasks/snapshot";

/** "denied" and "unsupported" end polling for the lifetime of the poller. */
export type PollFailure = "denied" | "unsupported" | "transient";

export interface TaskPollerOptions {
  onSample(snapshot: Snapshot): void;
  onError(reason: PollFailure): void;
  fetch?: (url: string, init: RequestInit) => Promise<Response>;
  /** Monotonic milliseconds. */
  clock?: () => number;
}

/** One resumed stretch of polling. Its identity rejects callbacks of earlier ones. */
interface Interval {
  readonly lease: ActivityLeaseHandle;
  ticks: number;
  hydrated: boolean;
  request: AbortController | null;
  /** The only managed timer: the next pull, or the timeout of the open request. */
  cancelTimer: () => void;
}

function failureFor(status: number): PollFailure {
  if (status === 401 || status === 403) return "denied";
  return status === 404 ? "unsupported" : "transient";
}

async function decode(response: Response): Promise<Snapshot> {
  const body = (await response.json()) as Snapshot | null;
  if (!Number.isFinite(body?.host?.ts)) throw new TypeError("not a task snapshot");
  return body!;
}

/**
 * Pulls snapshots while resumed. Keep one instance for each live panel handle:
 * it carries the request spacing and a terminal failure over hide/show, pause
 * and Dock/Float.
 *
 * The caller owns the lease and must run the cleanup from `resume` when that
 * lease suspends. A lease clears its timers by itself but cannot abort a request.
 */
export class TaskPoller {
  private readonly options: TaskPollerOptions;
  private readonly fetch: NonNullable<TaskPollerOptions["fetch"]>;
  private readonly clock: () => number;
  private current: Interval | null = null;
  private lastStart = -Infinity;
  private ended = false;

  constructor(options: TaskPollerOptions) {
    this.options = options;
    this.fetch = options.fetch ?? ((url, init) => fetch(url, init));
    this.clock = options.clock ?? (() => performance.now());
  }

  /** Starts polling on an active lease and returns the idempotent cleanup. */
  resume(lease: ActivityLeaseHandle): () => void {
    if (this.current) this.stop(this.current);
    if (this.ended) return () => {};
    const interval: Interval = { lease, ticks: 0, hydrated: false, request: null, cancelTimer: () => {} };
    this.current = interval;
    this.arm(interval);
    return () => this.stop(interval);
  }

  private stop(interval: Interval): void {
    if (this.current !== interval) return;
    this.current = null;
    interval.cancelTimer();
    interval.request?.abort();
  }

  private wait(): number {
    return Math.max(0, Math.ceil(this.lastStart + POLL_INTERVAL_MS - this.clock()));
  }

  private arm(interval: Interval): void {
    interval.cancelTimer = interval.lease.setTimeout(() => this.pull(interval), this.wait());
  }

  private pull(interval: Interval): void {
    if (this.current !== interval) return;
    // Browser timers can fire slightly before the monotonic clock gets there.
    if (this.wait() > 0) return this.arm(interval);

    const request = new AbortController();
    const query: string[] = [];
    if (interval.ticks++ % 2 === 1) query.push("processes=0");
    if (!interval.hydrated) query.push("history=1");
    this.lastStart = this.clock();
    interval.request = request;
    interval.cancelTimer = interval.lease.setTimeout(() => {
      request.abort();
      this.settle(interval, request, "transient");
    }, REQUEST_TIMEOUT_MS);
    void this.load(interval, request, query.length ? `${ENDPOINT}?${query.join("&")}` : ENDPOINT);
  }

  private async load(interval: Interval, request: AbortController, url: string): Promise<void> {
    let result: Snapshot | PollFailure;
    try {
      const response = await this.fetch(url, { credentials: "same-origin", cache: "no-store", signal: request.signal });
      result = response.ok ? await decode(response) : failureFor(response.status);
    } catch {
      result = "transient";
    }
    this.settle(interval, request, result);
  }

  private settle(interval: Interval, request: AbortController, result: Snapshot | PollFailure): void {
    if (this.current !== interval || interval.request !== request) return;
    interval.cancelTimer();
    interval.request = null;
    // Suspended without cleanup: this result belongs to a hidden interval.
    if (!interval.lease.isActive()) return this.stop(interval);

    if (result === "denied" || result === "unsupported") {
      this.ended = true;
      this.stop(interval);
    } else {
      if (result !== "transient") interval.hydrated = true;
      // Before the callback, so that it can stop polling and cannot break it.
      this.arm(interval);
    }
    if (typeof result === "string") this.options.onError(result);
    else this.options.onSample(result);
  }
}
