import { RemoteRelayHostAdapter } from "./adapters.ts";
import { browserTimers } from "./adapters-base.ts";
import type { AdapterTimers } from "./adapters-base.ts";
import type { RemoteChatBroker } from "./broker.ts";
import type { HostRecord } from "./types.ts";

export async function connectAccountHost(broker: RemoteChatBroker, host: HostRecord): Promise<void> {
  const adapter = new RemoteRelayHostAdapter(host, { persistHost: (record, expected, current) => broker.store.putHostProgress(record, expected, current) });
  await broker.addAdapter(adapter);
  if (host.status === "paired") adapter.connect();
}

/** Spacing of the post-enrollment retries: remote hosts publish slot grants asynchronously. Sums to 22.5 s (<= 30 s). */
export const DISCOVERY_BURST_DELAYS_MS: readonly number[] = [1500, 3000, 6000, 12000];
/** A drawer opened again within this window reuses the previous sync. */
export const DISCOVERY_REFRESH_MIN_MS = 5000;

export interface AccountDiscoveryOptions {
  timers?: AdapterTimers;
  now?: () => number;
}

export interface AccountDiscovery {
  /** Throttled, deduplicated sync of every pinned account (drawer open). */
  refresh(): void;
  /** Sync one account now, then retry on the finite burst schedule; a new burst replaces the previous one. */
  burst(accountId: string): Promise<void>;
  /** Cancel pending burst retries (drawer hidden); the next refresh resumes discovery. */
  pause(): void;
  stop(): void;
}

/** Account discovery for a mounted shell: mount, foreground, drawer open, and post-enrollment bursts. */
export function createAccountDiscovery(broker: RemoteChatBroker, doc: Document, report: (error: unknown) => void, options: AccountDiscoveryOptions = {}): AccountDiscovery {
  const timers = options.timers ?? browserTimers; const now = options.now ?? Date.now;
  let stopped = false; let inflight: Promise<void> | undefined; let lastSync = -Infinity;
  let pending: unknown; let generation = 0;
  const sync = () => {
    if (stopped || inflight) return;
    lastSync = now();
    inflight = broker.accounts.sync().catch(error => { if (!stopped) report(error); }).finally(() => { inflight = undefined; });
  };
  const visible = () => { if (doc.visibilityState === "visible") sync(); };
  function pause() {
    generation++;
    if (pending !== undefined) { timers.clearTimeout(pending); pending = undefined; }
  }
  function schedule(accountId: string, step: number, current: number) {
    const delay = DISCOVERY_BURST_DELAYS_MS[step];
    if (delay === undefined) return;
    pending = timers.setTimeout(() => {
      pending = undefined;
      if (stopped || current !== generation) return;
      // Late grants are retried, not reported: the next step or the next drawer open picks them up.
      void broker.accounts.sync(accountId).catch(() => undefined).finally(() => { if (!stopped && current === generation) schedule(accountId, step + 1, current); });
    }, delay);
  }
  doc.addEventListener("visibilitychange", visible);
  sync();
  return {
    refresh() { if (now() - lastSync >= DISCOVERY_REFRESH_MIN_MS) sync(); },
    async burst(accountId) {
      pause();
      if (stopped) return;
      const current = generation;
      lastSync = now();
      try { await broker.accounts.sync(accountId); }
      finally { if (!stopped && current === generation) schedule(accountId, 0, current); }
    },
    pause,
    stop() { stopped = true; pause(); doc.removeEventListener("visibilitychange", visible); },
  };
}

export function watchAccountDiscovery(broker: RemoteChatBroker, doc: Document, report: (error: unknown) => void): () => void {
  const discovery = createAccountDiscovery(broker, doc, report);
  return () => discovery.stop();
}
