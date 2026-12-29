import type { AttachmentCacheSlot, AttachmentDiskCache } from "./attachments-disk.ts";
import type { RemoteChatStore } from "./storage.ts";

const DB_NAME = "ws-remote-blob-cache";
const STATE_KEY = "state";
const MAX_COUNT = 1000;
const MAX_BYTES = 256 * 1024 * 1024;
const FALLBACK_BYTES = 64 * 1024 * 1024;
type Key = [string, string];
interface Metadata { hostId: string; blobId: string; usedAt: number; bytes: number }
interface State { epoch: string; bytes: number; count: number; tick: number }
interface CacheOptions {
  indexedDB?: IDBFactory;
  storage?: Pick<StorageManager, "estimate" | "persist">;
}
type FailureKind = "open" | "blocked" | "quota" | "storage" | "corrupt" | "purge" | "persistence";

/** Type 5 opaque ciphertext cache with a bounded, queried metadata index.
 * The chat database remains separate. No attachment descriptors or keys go here. */
export function createAttachmentDiskCache(
  store: Pick<RemoteChatStore, "listHosts" | "getHost">, options: CacheOptions = {},
): AttachmentDiskCache {
  let closed = false;
  let connection: IDBDatabase | undefined;
  let cancelOpen: (() => void) | undefined;
  let budget = FALLBACK_BYTES;
  // One scalar, rather than an unbounded map of purged host IDs.
  let generation = 0;
  const active = new Set<IDBTransaction>();
  const puts = new Set<IDBTransaction>();
  const maintenance = new Set<IDBTransaction>();
  let pendingPurges = 0;
  const warnings = new Set<FailureKind>();
  const warn = (kind: FailureKind): void => {
    if ((closed && !pendingPurges) || warnings.has(kind)) return;
    warnings.add(kind);
    console.warn("Attachment disk cache: " + kind);
  };
  const failure = (error: unknown, kind: FailureKind = "storage"): void => {
    const quota = typeof error === "object" && error !== null && "name" in error && error.name === "QuotaExceededError";
    warn(quota ? "quota" : kind);
  };
  const epoch = (): string => globalThis.crypto.randomUUID();
  const fresh = (): State => ({ epoch: epoch(), bytes: 0, count: 0, tick: 0 });
  const validState = (v: unknown): v is State => {
    const s = v as State | undefined;
    return !!s && typeof s.epoch === "string" && s.epoch.length > 0 && s.epoch.length <= 64 &&
      Number.isSafeInteger(s.bytes) && s.bytes >= 0 && Number.isSafeInteger(s.count) && s.count >= 0 && s.count <= MAX_COUNT &&
      Number.isSafeInteger(s.tick) && s.tick >= 0;
  };
  const validMeta = (v: unknown, key: IDBValidKey): v is Metadata => {
    const m = v as Metadata | undefined;
    return !!m && typeof m.hostId === "string" && typeof m.blobId === "string" &&
      Array.isArray(key) && key.length === 2 && key[0] === m.hostId && key[1] === m.blobId &&
      Number.isSafeInteger(m.bytes) && m.bytes > 0 && m.bytes <= MAX_BYTES &&
      Number.isSafeInteger(m.usedAt) && m.usedAt >= 0;
  };
  const paired = async (hostId: string): Promise<boolean> => {
    if (closed) return false;
    try { return (await store.getHost(hostId))?.status === "paired" && !closed; }
    catch (error) { failure(error); return false; }
  };

  /** Every continuation is a request event, never an await inside an IDB tx. */
  function transaction<T>(
    db: IDBDatabase, start: (tx: IDBTransaction, result: (value: T) => void,
      request: <V>(req: IDBRequest<V>, next: (value: V) => void) => void) => void,
    isPut = false, isMaintenance = false,
  ): Promise<T | undefined> {
    return new Promise((resolve, reject) => {
      if (closed && !(isMaintenance && pendingPurges)) { resolve(undefined); return; }
      let tx: IDBTransaction;
      try { tx = db.transaction(["blobs", "meta"], "readwrite"); }
      catch (error) { reject(error); return; }
      active.add(tx);
      if (isPut) puts.add(tx);
      if (isMaintenance) maintenance.add(tx);
      let value: T | undefined;
      let cause: unknown;
      const cleanup = (): void => { active.delete(tx); puts.delete(tx); maintenance.delete(tx); };
      const abort = (error: unknown): void => {
        cause = error;
        try { tx.abort(); } catch { cleanup(); reject(error); }
      };
      tx.oncomplete = () => { cleanup(); resolve(value); };
      tx.onabort = () => { cleanup(); reject(cause ?? tx.error ?? new Error("cache_aborted")); };
      tx.onerror = () => { /* Default IDB error handling aborts and rolls back. */ };
      const request = <V>(req: IDBRequest<V>, next: (value: V) => void): void => {
        req.onsuccess = () => { try { next(req.result); } catch (error) { abort(error); } };
      };
      try { start(tx, (v) => { value = v; }, request); } catch (error) { abort(error); }
    });
  }
  function reset(tx: IDBTransaction): State {
    warn("corrupt");
    tx.objectStore("blobs").clear();
    tx.objectStore("meta").clear();
    const state = fresh();
    tx.objectStore("meta").put(state, STATE_KEY);
    return state;
  }
  function save(tx: IDBTransaction, state: State): void { tx.objectStore("meta").put(state, STATE_KEY); }
  function touch(tx: IDBTransaction, state: State): number | undefined {
    // Logical time orders every access, including multiple hits in one millisecond.
    // Exhaustion discards this regenerable cache rather than allowing an ABA.
    if (state.tick === Number.MAX_SAFE_INTEGER) { reset(tx); return; }
    return ++state.tick;
  }
  function remove(tx: IDBTransaction, state: State, key: IDBValidKey, m: Metadata): void {
    tx.objectStore("blobs").delete(key);
    tx.objectStore("meta").delete(key);
    state.bytes -= m.bytes; state.count--;
  }
  function trim(tx: IDBTransaction, state: State): void {
    if (state.bytes < 0 || state.count < 0) { reset(tx); return; }
    if (state.bytes <= budget && state.count <= MAX_COUNT) { save(tx, state); return; }
    // IndexedDB orders duplicate index keys by primary key: deterministic ties.
    const req = tx.objectStore("meta").index("usedAt").openCursor();
    req.onsuccess = () => {
      try {
        const cursor = req.result;
        if (!cursor || !validMeta(cursor.value, cursor.primaryKey)) { reset(tx); return; }
        remove(tx, state, cursor.primaryKey, cursor.value);
        if (state.bytes > budget || state.count > MAX_COUNT) cursor.continue();
        else save(tx, state);
      } catch { try { tx.abort(); } catch { /* Already aborted. */ } }
    };
  }
  async function open(): Promise<IDBDatabase | undefined> {
    let factory: IDBFactory | undefined;
    let storage: Pick<StorageManager, "estimate" | "persist"> | undefined;
    try {
      factory = options.indexedDB ?? globalThis.indexedDB;
      storage = options.storage ?? globalThis.navigator?.storage;
    } catch (error) { failure(error, "open"); return; }
    if (storage) {
      // Persistence is advisory and must never hold up opening or viewing.
      try { void storage.persist().catch(() => warn("persistence")); }
      catch { warn("persistence"); }
      try {
        const quota = (await storage.estimate()).quota;
        if (typeof quota === "number" && Number.isFinite(quota) && quota >= 0) budget = Math.min(MAX_BYTES, Math.floor(quota * 0.20));
      } catch { /* The documented fallback is independent of storage access. */ }
    }
    if (closed && !pendingPurges) return;
    if (!factory) { warn("open"); return; }
    return new Promise((resolve) => {
      let settled = false;
      const finish = (db?: IDBDatabase): void => { settled = true; cancelOpen = undefined; resolve(db); };
      cancelOpen = () => finish();
      try {
        const req = factory.open(DB_NAME, 1);
        req.onblocked = () => { warn("blocked"); finish(); };
        req.onerror = () => { failure(req.error, "open"); finish(); };
        req.onupgradeneeded = () => {
          if ((closed && !pendingPurges) || settled) { req.transaction?.abort(); return; }
          const db = req.result;
          db.createObjectStore("blobs");
          const meta = db.createObjectStore("meta");
          meta.createIndex("usedAt", "usedAt");
          meta.createIndex("hostId", "hostId");
        };
        req.onsuccess = () => {
          const db = req.result;
          if ((closed && !pendingPurges) || settled) { db.close(); return; }
          connection = db;
          db.onversionchange = () => { close(); };
          db.onclose = () => { close(); };
          finish(db);
        };
      } catch (error) { failure(error, "open"); finish(); }
    });
  }
  async function initialize(): Promise<IDBDatabase | undefined> {
    const db = await open();
    if (!db || (closed && !pendingPurges)) return;
    try {
      const hosts = await store.listHosts();
      const allowed = new Set(hosts.filter((h) => h.status === "paired").map((h) => h.host_id));
      await transaction(db, (tx, _result, request) => {
        const meta = tx.objectStore("meta");
        request(meta.get(STATE_KEY), (raw: unknown) => {
          if (!validState(raw)) {
            // An empty database is normal; malformed existing state is not.
            if (raw === undefined) {
              request(meta.count(), (count) => {
                request(tx.objectStore("blobs").count(), (payloadCount) => {
                  if (count || payloadCount) reset(tx);
                  else save(tx, fresh());
                });
              });
            } else reset(tx);
            return;
          }
          const state = { ...raw };
          let count = 0, bytes = 0;
          const removals: Array<{ key: IDBValidKey; meta: Metadata }> = [];
          const scan = meta.openCursor();
          scan.onsuccess = () => {
            try {
              const cursor = scan.result;
              if (cursor) {
                if (cursor.primaryKey !== STATE_KEY) {
                  if (++count > MAX_COUNT || !validMeta(cursor.value, cursor.primaryKey)) { reset(tx); return; }
                  const m = cursor.value;
                  if (m.usedAt > state.tick) { reset(tx); return; }
                  bytes += m.bytes;
                  if (!allowed.has(m.hostId)) removals.push({ key: cursor.primaryKey, meta: m });
                }
                cursor.continue();
                return;
              }
              // count() checks payload orphans without materializing any ciphertext.
              request(tx.objectStore("blobs").count(), (payloadCount) => {
                if (count !== state.count || bytes !== state.bytes || payloadCount !== count) { reset(tx); return; }
                if (removals.length) state.epoch = epoch();
                for (const entry of removals) remove(tx, state, entry.key, entry.meta);
                trim(tx, state);
              });
            } catch { try { tx.abort(); } catch { /* Already aborted. */ } }
          };
        });
      }, false, true);
      return closed && !pendingPurges ? undefined : db;
    } catch (error) {
      failure(error, "open");
      db.close();
      return;
    }
  }
  const ready = initialize();
  async function lookup(hostId: string, blobId: string): Promise<AttachmentCacheSlot | undefined> {
    const fence = generation;
    const db = await ready;
    if (!db || !await paired(hostId) || closed || fence !== generation) return;
    const key: Key = [hostId, blobId];
    try {
      const hit = await transaction<{ epoch: string; sealed?: ArrayBuffer }>(db, (tx, result, request) => {
        const meta = tx.objectStore("meta");
        request(meta.get(STATE_KEY), (state: unknown) => {
          if (!validState(state)) { reset(tx); return; }
          request(meta.get(key), (raw: unknown) => {
            if (raw === undefined) { result({ epoch: state.epoch }); return; }
            if (!validMeta(raw, key)) { reset(tx); return; }
            const m = raw;
            request(tx.objectStore("blobs").get(key), (payload: unknown) => {
              if (!(payload instanceof ArrayBuffer) || payload.byteLength !== m.bytes) {
                warn("corrupt"); remove(tx, state, key, m); save(tx, state);
                result({ epoch: state.epoch }); return;
              }
              const usedAt = touch(tx, state);
              if (usedAt === undefined) return;
              meta.put({ ...m, usedAt }, key); save(tx, state);
              result({ epoch: state.epoch, sealed: payload });
            });
          });
        });
      });
      if (!hit || closed || fence !== generation) return;
      return {
        sealed: hit.sealed,
        corrupt: () => mutateSlot(db, key, hit.epoch, fence),
        put: (sealed) => mutateSlot(db, key, hit.epoch, fence, sealed),
      };
    } catch (error) { if (!closed && fence === generation) failure(error); return; }
  }
  async function mutateSlot(db: IDBDatabase, key: Key, expected: string, fence: number, sealed?: ArrayBuffer): Promise<void> {
    if (closed || fence !== generation) return;
    if (sealed !== undefined && (!(sealed instanceof ArrayBuffer) || sealed.byteLength === 0 || sealed.byteLength > budget)) return;
    if (sealed !== undefined && !await paired(key[0])) return;
    if (closed || fence !== generation) return;
    try {
      await transaction(db, (tx, _result, request) => {
        const meta = tx.objectStore("meta");
        request(meta.get(STATE_KEY), (state: unknown) => {
          if (!validState(state)) { reset(tx); return; }
          if (state.epoch !== expected || fence !== generation || closed) return;
          if (sealed === undefined) warn("corrupt");
          request(meta.get(key), (old: unknown) => {
            if (old !== undefined) {
              if (!validMeta(old, key)) { reset(tx); return; }
              remove(tx, state, key, old);
            }
            if (sealed !== undefined) {
              const bytes = sealed.byteLength;
              const usedAt = touch(tx, state);
              if (usedAt === undefined) return;
              tx.objectStore("blobs").put(sealed, key);
              meta.put({ hostId: key[0], blobId: key[1], usedAt, bytes } satisfies Metadata, key);
              state.bytes += bytes; state.count++;
            }
            trim(tx, state);
          });
        });
      }, true);
    } catch (error) { if (!closed && fence === generation) failure(error); }
  }
  function invalidate(): void {
    generation++;
    for (const tx of puts) { try { tx.abort(); } catch { /* Commit has already finished. */ } }
  }
  async function purge(hostId?: string): Promise<void> {
    if (closed) return;
    invalidate();
    pendingPurges++;
    try {
      const db = await ready;
      if (!db) return;
      await transaction(db, (tx, _result, request) => {
        const meta = tx.objectStore("meta");
        request(meta.get(STATE_KEY), (state: unknown) => {
          if (!validState(state)) { reset(tx); return; }
          state.epoch = epoch();
          if (hostId === undefined) {
            tx.objectStore("blobs").clear(); meta.clear();
            state.bytes = 0; state.count = 0; save(tx, state);
            return;
          }
          const req = meta.index("hostId").openCursor(hostId);
          let visited = 0;
          req.onsuccess = () => {
            try {
              const cursor = req.result;
              if (!cursor) { save(tx, state); return; }
              if (++visited > MAX_COUNT || !validMeta(cursor.value, cursor.primaryKey)) { reset(tx); return; }
              remove(tx, state, cursor.primaryKey, cursor.value);
              cursor.continue();
            } catch { try { tx.abort(); } catch { /* Already aborted. */ } }
          };
        });
      }, false, true);
    } catch (error) { failure(error, "purge"); }
    finally {
      pendingPurges--;
      if (closed && !pendingPurges) disconnect();
    }
  }
  function disconnect(): void {
    if (connection) {
      connection.onversionchange = null; connection.onclose = null;
      connection.close(); connection = undefined;
    }
  }
  function close(): void {
    if (closed) return;
    closed = true; generation++;
    // Pending invalidations must finish opening before their maintenance tx can
    // erase ciphertext. Normal reads and puts remain fenced by closed above.
    if (!pendingPurges) cancelOpen?.();
    for (const tx of active) {
      if (pendingPurges && maintenance.has(tx)) continue;
      try { tx.abort(); } catch { /* Already completed. */ }
    }
    puts.clear();
    // Do not undo an invalidation just because its owning mount is unmounting.
    if (!pendingPurges) disconnect();
  }
  return { lookup, purgeHost: (hostId) => purge(hostId), clearAll: () => purge(), close };
}
