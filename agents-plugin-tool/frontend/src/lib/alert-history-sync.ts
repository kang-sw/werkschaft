// Revision-driven loader for the alarm-history bell. The page stream sends
// `alert-history {rev}` on connect and on every change; a wake refetches the
// RAM-served GET only when the revision differs from the applied one, and a
// burst arriving during a fetch coalesces into at most one follow-up fetch.
// No timers: an idle page performs no work.

import { parseHistory, type HistoryPayload } from "./alert-history-model.ts";

export type LoadResult = { ok: boolean; status: number; body: unknown };

export type HistorySyncOptions = {
  load: () => Promise<LoadResult>;
  apply: (payload: HistoryPayload) => void;
  fail?: (status: number) => void;
};

export type HistorySync = {
  wake: (rev?: number) => Promise<void>;
  applied: () => number;
  stop: () => void;
};

export function createHistorySync(opts: HistorySyncOptions): HistorySync {
  let applied = -1;
  let wanted: number | null = null;
  let inflight: Promise<void> | null = null;
  let again = false;
  let stopped = false;

  const run = (): Promise<void> => {
    const p = (async () => {
      do {
        again = false;
        let res: LoadResult;
        try {
          res = await opts.load();
        } catch {
          res = { ok: false, status: 0, body: null };
        }
        if (stopped) return;
        const payload = res.ok ? parseHistory(res.body) : null;
        if (payload) {
          applied = payload.rev;
          opts.apply(payload);
        } else {
          opts.fail?.(res.ok ? 0 : res.status);
          // Honor a wake received during a failed startup request. Without a
          // new wake, failure still stops here and never starts a retry timer.
          if (!again) return;
        }
      } while (again && wanted !== null && wanted !== applied && !stopped);
    })();
    inflight = p;
    const settle = (): void => {
      if (inflight === p) inflight = null;
    };
    p.then(settle, settle);
    return p;
  };

  return {
    // wake(rev) refetches when rev differs from the applied revision; wake()
    // without a revision always refetches (after a local write fails, say).
    wake(rev?: number): Promise<void> {
      if (stopped) return Promise.resolve();
      if (typeof rev === "number") {
        wanted = rev;
        if (!inflight && rev === applied) return Promise.resolve();
      } else {
        wanted = null;
      }
      if (inflight) {
        again = true;
        if (wanted === null) wanted = Number.NaN; // NaN never equals applied
        return inflight;
      }
      return run();
    },
    applied: () => applied,
    stop() {
      stopped = true;
    },
  };
}
