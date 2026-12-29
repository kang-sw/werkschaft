import { mergeHostProgress, sameHostCredentials } from "./host-persistence.ts";
import type { HostRecord } from "./types.ts";
import type { RemoteChatStore } from "./storage.ts";

/** Successful host mutations publish synchronously, before their caller resumes. */
export class HostInvalidations {
  private readonly hostInvalidations = new Set<(hostId: string) => void>();

  subscribeHostInvalidation(listener: (hostId: string) => void): () => void {
    this.hostInvalidations.add(listener);
    return () => { this.hostInvalidations.delete(listener); };
  }
  protected hostWritten(host: HostRecord): void {
    if (!host.is_local && host.status !== "paired") this.hostDeleted(host.host_id);
  }
  protected hostDeleted(hostId: string): void {
    for (const listener of this.hostInvalidations) {
      try { listener(hostId); } catch { /* A cache observer cannot roll back a committed host mutation. */ }
    }
  }
}

/** An adapter may already have persisted this revoke; never write or purge it twice. */
export async function revokeStoredHost(store: RemoteChatStore, expected: HostRecord, timestamp: string): Promise<HostRecord | undefined> {
  const matches = (host: HostRecord | undefined): host is HostRecord => !!host &&
    (host.status === "paired" || host.status === "revoked") &&
    sameHostCredentials(host, { ...expected, status: host.status });
  const current = await store.getHost(expected.host_id);
  if (!matches(current)) return;
  if (current.status === "revoked") return current;
  const next: HostRecord = { ...current, status: "revoked", updated_at: timestamp };
  if (await store.putHostProgress(next, current)) return next;
  // A concurrent relay revoke changes status, which participates in the CAS guard.
  const committed = await store.getHost(expected.host_id);
  if (matches(committed) && committed.status === "revoked") return committed;
  return;
}

/** The conditional read/write and its notification share the durable commit boundary. */
export async function putIndexedHostProgress(database: Promise<IDBDatabase>, host: HostRecord, expected: HostRecord,
  active: () => boolean, committed: (host: HostRecord) => void): Promise<boolean> {
  const db = await database;
  return new Promise((resolve, reject) => {
    const tx = db.transaction("hosts", "readwrite"), hosts = tx.objectStore("hosts");
    const request = hosts.get(host.host_id);
    let applied: HostRecord | undefined;
    request.onsuccess = () => {
      if (!active() || !sameHostCredentials(request.result, expected)) return;
      applied = mergeHostProgress(request.result, host);
      hosts.put(applied);
    };
    tx.oncomplete = () => { if (applied) committed(applied); resolve(!!applied); };
    tx.onabort = () => reject(tx.error ?? new Error("Host progress update aborted"));
    tx.onerror = () => reject(tx.error);
  });
}
