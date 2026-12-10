// Card scroll store: the shell-hosted, bounded (10,000-entry) O(1) LRU of
// encoded card view state, with per-key async delta persistence in the
// dedicated IndexedDB database `ws.dashboard.card-scroll` (version 1).
//
// Classic dashboard scripts reach it through the single classic global
// `window.WsCardScrollStore` (bundle `card-scroll-store-classic.mjs`). The
// classic fragments own view-state semantics (what to store, when a state is
// default, explicit top resets, restore guards); this module owns only key
// recency, capacity, persistence, hydration and legacy migration.
//
// Contract:
//
// Keys (strings only). `scope(rid)` returns the prefix:
//   session scope  `s:<encodeURIComponent(rid)>:`  (rid = classic session key,
//                  `opt.key.slice("ws.dashboard.cards.".length)`)
//   global scope   `g:`                             (rid null/undefined/"")
// followed by a classic table key:
//   `c:<cardId>`             per-card instance state (EncodedEntry + `k`)
//   `f:<previewKeyNoLine>`   path fallback for preview targets
//   `p:<ref>`                gallery panel body scroll
//   `z:<key>`                mockup zoom
//
// Values: the RAM tier stores JSON text of an EncodedEntry exactly as the
// classic caller passed it (`set(key, text)`); `get` returns that text. The
// IndexedDB record is `{ key, v: EncodedEntry, ts }` where `v` is the parsed
// text, parsed and re-stringified only in this (shell) realm. Only strings and
// primitives cross from framed pages; nothing frame-realm is retained.
//
// RAM tier: one `Map<string, string>` in insertion order = LRU order (oldest
// first). `get` promotes to MRU and marks the key touched; `set` promotes and
// marks dirty only when the text changed; when `size > maxEntries` the oldest
// key (`map.keys().next().value`) is evicted from RAM only (RAM eviction never
// deletes from IndexedDB). `delete` removes from RAM and queues a tombstone.
// Every operation is O(1) except `keys(prefix)` (O(n), mount-time only).
//
// Persistent tier: one connection per owning (shell) window; object store
// `entries` (keyPath `key`) with index `by_ts` on `ts`. `flush()` opens one
// short `readwrite` transaction holding only queued puts, tombstone deletes,
// and ts rewrites for read-touched keys, then calls `IDBTransaction.commit()`
// when available (so pagehide/visibilitychange-hidden deltas never depend on
// auto-commit after unload). `ts` is strictly monotonic per store. When the
// persisted count exceeds `maxEntries + slack`, a separate bounded prune
// transaction (never during a final flush) deletes the oldest `by_ts` keys
// down to `maxEntries`, without scanning the whole store.
//
// Hydration: the owner opens IndexedDB at creation and bulk-loads records in
// newest-first `ts` order (at most maxEntries) without blocking callers; keys
// set or deleted locally before hydration completes win over hydrated records. `getAsync(key)` serves
// a single key from RAM or one IndexedDB `get` (inserting a hit into RAM) and
// never rejects. If IndexedDB opens cleanly and is empty, the legacy
// `sessionStorage` doc `ws.dashboard.card-scroll.v1` (`{v:1, global:{ts,
// cards}, sessions:{<rid>:{ts,cards}}}`) seeds the store once (global cards ->
// `g:` + key, session cards -> scope(rid) + key) and the legacy key is removed
// after the seed commits. If IndexedDB is missing, errors, or is blocked, the
// store runs in `session` mode: it hydrates from the legacy doc and `flush()`
// writes a bounded legacy-format doc (MRU first, <= LEGACY_BYTE_CAP UTF-8
// bytes, one stringify). Without sessionStorage it runs in `memory` mode. No
// operation throws to classic callers.
//
// Ownership and load placement: the bundle is evaluated in the shell document
// head, in framed session pages, and in standalone pages (it rides the cards
// lead parts). `installCardScrollStore(win)` is idempotent: an existing
// `win.WsCardScrollStore` is returned unchanged; otherwise a same-origin
// `win.top.WsCardScrollStore` is adopted; otherwise a new owning store is
// created for `win`. Only an owning store opens IndexedDB and registers its
// own `pagehide` and `visibilitychange`(hidden) final flushes.

/** Dedicated IndexedDB database; never `ws.dashboard.recovery`. */
export const DB_NAME = "ws.dashboard.card-scroll";
export const DB_VERSION = 1;
export const STORE_NAME = "entries";
export const TS_INDEX = "by_ts";
/** Strict RAM ceiling and IndexedDB retention target. */
export const MAX_ENTRIES = 10000;
/** IndexedDB hysteresis slack above MAX_ENTRIES before a prune pass. */
export const PRUNE_SLACK = 256;
/** Legacy whole-document sessionStorage mirror (read once; degraded writes). */
export const LEGACY_SESSION_KEY = "ws.dashboard.card-scroll.v1";
export const LEGACY_BYTE_CAP = 262144;

/** HTML preview iframe sub-target position (classic `cleanFrame` shape). */
export interface FrameTarget {
  sel: string;
  x: number;
  y: number;
}

/** HTML preview iframe scroll (classic `cleanFrame` shape). */
export interface FrameState {
  docPath: string;
  x: number;
  y: number;
  targets: FrameTarget[];
}

/**
 * Encoded view state as produced by classic `scrollEncode`
 * (cards-scroll-storage.js). `k` is set on `c:` entries only: the
 * `previewKeyNoLine` target the state was captured for.
 */
export interface EncodedEntry {
  x: number;
  y: number;
  frame?: FrameState;
  inlinePreview?: Record<string, unknown>;
  zoom?: number;
  zoomRaw?: number;
  k?: string;
}

/** IndexedDB record in object store `entries` (keyPath `key`). */
export interface StoredRecord {
  key: string;
  v: EncodedEntry;
  ts: number;
}

/** Legacy `ws.dashboard.card-scroll.v1` sessionStorage document. */
export interface LegacyDoc {
  v: 1;
  global: { ts: number; cards: Record<string, EncodedEntry> };
  sessions: Record<string, { ts: number; cards: Record<string, EncodedEntry> }>;
}

/** pending: IndexedDB open/hydration in flight; idb / session / memory: active tier. */
export type StoreMode = "pending" | "idb" | "session" | "memory";

export interface CardScrollStore {
  readonly maxEntries: number;
  /** `g:` for null/undefined/"" rid, else `s:<encodeURIComponent(rid)>:`. */
  scope(rid?: string | null): string;
  /** RAM read; promotes to MRU and marks the key touched. */
  get(key: string): string | undefined;
  /** RAM membership without promotion. */
  has(key: string): boolean;
  /** Promote to MRU; queue a put when the text changed; evict oldest beyond maxEntries. */
  set(key: string, text: string): void;
  /** Remove from RAM and queue a tombstone delete. */
  delete(key: string): void;
  /** RAM keys starting with prefix, oldest first (mount-time scans only). */
  keys(prefix: string): string[];
  /** RAM entry count (<= maxEntries). */
  size(): number;
  /** RAM hit, else one IndexedDB get (inserted into RAM on hit); never rejects. */
  getAsync(key: string): Promise<string | undefined>;
  /** True once bulk hydration (or degraded fallback load) has finished. */
  hydrated(): boolean;
  /** Resolves when hydration finishes; never rejects. */
  ready(): Promise<void>;
  /** Persist queued deltas; `final` skips pruning. Resolves on completion; never rejects. */
  flush(final?: boolean): Promise<void>;
  mode(): StoreMode;
}

/** Injectable environment (tests pass fakes; the classic bundle passes `window`). */
export interface StoreEnv {
  indexedDB?: IDBFactory | null;
  sessionStorage?: Storage | null;
  now?: () => number;
  /** Owner lifecycle target for pagehide / visibilitychange final flushes. */
  lifecycle?: {
    addEventListener(type: string, fn: () => void): void;
    visibilityState?: () => string;
  } | null;
}

export interface StoreOptions {
  maxEntries?: number;
  slack?: number;
}

const scope = (rid?: string | null): string => rid ? "s:" + encodeURIComponent(rid) + ":" : "g:";
const object = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);

function legacyEntries(storage?: Storage | null): Map<string, string> {
  const entries = new Map<string, string>();
  try {
    const doc: unknown = JSON.parse(storage?.getItem(LEGACY_SESSION_KEY) || "null");
    if (!object(doc) || doc.v !== 1 || !object(doc.global) || !object(doc.global.cards) || !object(doc.sessions)) return entries;
    const rows = [[null, doc.global], ...Object.entries(doc.sessions)] as [string | null, unknown][];
    for (const [rid, row] of rows) {
      if (!object(row) || !object(row.cards)) continue;
      for (const [key, value] of Object.entries(row.cards)) {
        if (object(value) && Number.isFinite(value.x) && Number.isFinite(value.y)) {
          entries.set(scope(rid) + key, JSON.stringify(value));
        }
      }
    }
  } catch { /* Storage and malformed legacy documents are best effort. */ }
  return entries;
}

/** Create an owning store; opens IndexedDB and starts hydration immediately. */
export function createCardScrollStore(env: StoreEnv, opts?: StoreOptions): CardScrollStore {
  const maxEntries = Math.max(0, Math.floor(opts?.maxEntries ?? MAX_ENTRIES));
  const slack = Math.max(0, Math.floor(opts?.slack ?? PRUNE_SLACK));
  const now = env.now ?? Date.now;
  let ram = new Map<string, string>();
  // Pending values survive RAM eviction: eviction is never a durable delete.
  let dirty = new Map<string, string>();
  // Latest local values remain readable while a flush owns the dirty batch.
  const unsaved = new Map<string, string>();
  let touched = new Set<string>();
  let tombstones = new Set<string>();
  const local = new Set<string>();
  const reads = new Map<string, Set<() => void>>();
  // Only in-flight keys need supersession tracking, including across overlapping flushes.
  const writing = new Map<string, Set<() => void>>();
  let db: IDBDatabase | undefined;
  let mode: StoreMode = "pending";
  let hydrated = false;
  let lastTs = 0;
  let seedPending = false;
  let finishReady!: () => void;
  const ready = new Promise<void>((resolve) => { finishReady = resolve; });
  const timestamp = (): number => lastTs = Math.max(lastTs + 1, now());
  function trim(): void {
    while (ram.size > maxEntries) ram.delete(ram.keys().next().value!);
  }
  function insert(key: string, text: string): void {
    ram.delete(key);
    ram.set(key, text);
    trim();
  }
  function invalidateRead(key: string): void {
    reads.get(key)?.forEach((invalidate) => invalidate());
  }
  function merge(entries: Map<string, string>): void {
    const next = new Map<string, string>();
    for (const [key, text] of entries) if (!local.has(key)) next.set(key, text);
    for (const [key, text] of ram) { next.delete(key); next.set(key, text); }
    ram = next;
    trim();
  }
  function finish(): void {
    hydrated = true;
    local.clear();
    finishReady();
  }
  function degrade(memoryOnly = false): void {
    db?.close();
    db = undefined;
    mode = !memoryOnly && env.sessionStorage ? "session" : "memory";
    if (!hydrated) {
      if (mode === "session") merge(legacyEntries(env.sessionStorage));
      finish();
    }
  }

  // Upper bounds include JSON escaping and UTF-8, including lone surrogates.
  const encoder = new TextEncoder();
  function jsonStringBytes(text: string): number {
    let extra = 2;
    for (let i = 0; i < text.length; i++) {
      const c = text.charCodeAt(i);
      if (c < 32) extra += 5;
      else if (c === 34 || c === 92) extra++;
      else if (c >= 0xd800 && c <= 0xdfff) {
        if (c <= 0xdbff && text.charCodeAt(i + 1) >= 0xdc00 && text.charCodeAt(i + 1) <= 0xdfff) i++;
        else extra += 3;
      }
    }
    return encoder.encode(text).length + extra;
  }
  function flushSession(): void {
    const ts = timestamp();
    const doc: LegacyDoc = { v: 1, global: { ts, cards: Object.create(null) }, sessions: Object.create(null) };
    let bytes = 80 + String(ts).length;
    for (const [key, text] of Array.from(ram).reverse()) {
      let cards = doc.global.cards, name: string, rid: string | undefined;
      if (key.startsWith("g:")) name = key.slice(2);
      else {
        const match = /^s:([^:]*):(.*)$/s.exec(key);
        if (!match) continue;
        try { rid = decodeURIComponent(match[1]!); } catch { continue; }
        name = match[2]!;
      }
      let value: EncodedEntry;
      try { value = JSON.parse(text) as EncodedEntry; } catch { continue; }
      // The parsed value may canonicalize escaping; six bytes per code unit
      // bounds that expansion without serializing every candidate.
      const cost = jsonStringBytes(name) + text.length * 6 + 2 +
        (rid !== undefined && !doc.sessions[rid] ? jsonStringBytes(rid) + 40 + String(ts).length : 0);
      if (bytes + cost > LEGACY_BYTE_CAP) break;
      bytes += cost;
      if (rid !== undefined) {
        const row = doc.sessions[rid] ??= { ts, cards: Object.create(null) };
        cards = row.cards;
      }
      cards[name] = value;
    }
    try { env.sessionStorage?.setItem(LEGACY_SESSION_KEY, JSON.stringify(doc)); } catch { /* Quota/privacy mode. */ }
  }

  const PRUNE_BATCH = 256;
  function prune(draining = false): Promise<void> {
    if (!db) return Promise.resolve();
    return new Promise((resolve) => {
      try {
        const tx = db!.transaction(STORE_NAME, "readwrite");
        const store = tx.objectStore(STORE_NAME);
        // Each window shares this store, so only a count in the serialized
        // transaction can decide retention. Never retain a full-history key set.
        const count = store.count();
        let more = false;
        tx.oncomplete = () => { if (more) void prune(true).then(resolve); else resolve(); };
        tx.onabort = tx.onerror = () => resolve();
        count.onsuccess = () => {
          const excess = count.result - maxEntries;
          if (count.result <= maxEntries + (draining ? 0 : slack)) { tx.commit?.(); return; }
          const request = store.index(TS_INDEX).getAllKeys(null, Math.min(excess, PRUNE_BATCH));
          request.onsuccess = () => {
            for (const key of request.result) store.delete(key);
            more = request.result.length > 0 && excess > request.result.length;
            tx.commit?.();
          };
        };
      } catch { resolve(); }
    });
  }

  function flush(final = false): Promise<void> {
    if (!dirty.size && !touched.size && !tombstones.size) return Promise.resolve();
    if (!hydrated) return ready.then(() => flush(final));
    if (mode !== "idb" || !db) {
      if (mode === "session") flushSession();
      dirty.clear(); unsaved.clear(); touched.clear(); tombstones.clear();
      return Promise.resolve();
    }
    return new Promise((resolve) => {
      const puts = dirty, deletes = tombstones, touches = touched, seeded = seedPending;
      dirty = new Map(); tombstones = new Set(); touched = new Set(); seedPending = false;
      const superseded = new Set<string>(), watchers = new Map<string, () => void>();
      for (const key of new Set([...puts.keys(), ...deletes, ...touches])) {
        const invalidate = (): void => { superseded.add(key); };
        const pending = writing.get(key) ?? new Set<() => void>();
        writing.set(key, pending); pending.add(invalidate); watchers.set(key, invalidate);
      }
      let settled = false;
      function finish(failed: boolean): void {
        if (settled) return;
        settled = true;
        for (const [key, invalidate] of watchers) {
          const pending = writing.get(key)!;
          pending.delete(invalidate);
          if (!pending.size) writing.delete(key);
        }
        if (failed) {
          // A newer set/delete wins even if another flush already consumed it.
          // Untouched failures retry only at the next caller's boundary flush.
          for (const [key, text] of puts) if (!superseded.has(key) && !dirty.has(key) && !tombstones.has(key)) dirty.set(key, ram.get(key) ?? text);
          for (const key of deletes) if (!superseded.has(key) && !dirty.has(key) && !tombstones.has(key)) tombstones.add(key);
          for (const key of touches) if (!superseded.has(key) && !tombstones.has(key)) touched.add(key);
          seedPending ||= seeded;
          resolve();
        } else {
          for (const key of puts.keys()) if (!superseded.has(key)) unsaved.delete(key);
          if (seeded) {
            try { env.sessionStorage?.removeItem(LEGACY_SESSION_KEY); } catch { /* Best effort migration. */ }
          }
          if (final) resolve();
          else void prune().then(resolve);
        }
      }
      let tx: IDBTransaction | undefined;
      try {
        tx = db!.transaction(STORE_NAME, "readwrite");
        const store = tx.objectStore(STORE_NAME);
        tx.oncomplete = () => finish(false);
        // onerror can precede abort; finish is deliberately idempotent.
        tx.onabort = tx.onerror = () => finish(true);
        for (const key of touches) if (!puts.has(key) && ram.has(key)) puts.set(key, ram.get(key)!);
        for (const [key, text] of puts) {
          let v: EncodedEntry;
          try { v = JSON.parse(text) as EncodedEntry; } catch { continue; }
          store.put({ key, v, ts: timestamp() } satisfies StoredRecord);
        }
        for (const key of deletes) store.delete(key);
        tx.commit?.();
      } catch {
        // Request issuance may throw after some requests were queued: prevent
        // a partial commit before returning the entire batch to pending state.
        try { tx?.abort(); } catch { /* Already inactive. */ }
        finish(true);
      }
    });
  }

  const store: CardScrollStore = {
    maxEntries, scope,
    get(key) {
      const text = ram.get(key);
      if (text !== undefined) { insert(key, text); touched.add(key); }
      return text;
    },
    has: (key) => ram.has(key),
    set(key, text) {
      if (typeof key !== "string" || typeof text !== "string") return;
      invalidateRead(key);
      if (!hydrated) local.add(key);
      if (ram.get(key) !== text || tombstones.has(key) || writing.has(key)) {
        dirty.set(key, text); unsaved.set(key, text);
      }
      writing.get(key)?.forEach((invalidate) => invalidate());
      tombstones.delete(key);
      insert(key, text);
    },
    delete(key) {
      invalidateRead(key);
      writing.get(key)?.forEach((invalidate) => invalidate());
      if (!hydrated) local.add(key);
      ram.delete(key); unsaved.delete(key); dirty.delete(key); touched.delete(key); tombstones.add(key);
    },
    keys: (prefix) => Array.from(ram.keys()).filter((key) => key.startsWith(prefix)),
    size: () => ram.size,
    async getAsync(key) {
      const hit = store.get(key);
      if (hit !== undefined || tombstones.has(key)) return hit;
      const pendingValue = unsaved.get(key) ?? dirty.get(key);
      if (pendingValue !== undefined) { insert(key, pendingValue); return pendingValue; }
      if (!hydrated) { await ready; return store.getAsync(key); }
      if (mode !== "idb" || !db) return undefined;
      return new Promise((resolve) => {
        let stale = false;
        const invalidate = (): void => { stale = true; };
        const pending = reads.get(key) ?? new Set<() => void>();
        reads.set(key, pending); pending.add(invalidate);
        const done = (text?: string): void => {
          pending.delete(invalidate);
          if (!pending.size) reads.delete(key);
          resolve(stale ? unsaved.get(key) ?? ram.get(key) : text);
        };
        try {
          const tx = db!.transaction(STORE_NAME, "readonly");
          const request = tx.objectStore(STORE_NAME).get(key);
          tx.onabort = tx.onerror = () => done();
          request.onerror = () => done();
          request.onsuccess = () => {
            try {
              const record = request.result as StoredRecord | undefined;
              const text = record && JSON.stringify(record.v);
              if (text !== undefined && !stale) { insert(key, text); touched.add(key); }
              done(text);
            } catch { done(); }
          };
        } catch { done(); }
      });
    },
    hydrated: () => hydrated,
    ready: () => ready,
    flush,
    mode: () => mode,
  };

  if (!env.indexedDB) degrade();
  else {
    try {
      const request = env.indexedDB.open(DB_NAME, DB_VERSION);
      request.onerror = request.onblocked = () => { if (mode === "pending") degrade(); };
      request.onupgradeneeded = () => {
        if (!request.result.objectStoreNames.contains(STORE_NAME)) {
          request.result.createObjectStore(STORE_NAME, { keyPath: "key" }).createIndex(TS_INDEX, "ts");
        }
      };
      request.onsuccess = () => {
        if (mode !== "pending") { request.result.close(); return; }
        db = request.result;
        db.onversionchange = () => degrade(true);
        try {
          const tx = db.transaction(STORE_NAME, "readonly");
          const entriesStore = tx.objectStore(STORE_NAME);
          const count = entriesStore.count();
          tx.onabort = tx.onerror = () => { if (!hydrated) degrade(); };
          const records: StoredRecord[] = [];
          function load(): void {
            if (mode !== "pending") return;
            const entries = new Map<string, string>();
            for (const record of records.reverse()) {
              lastTs = Math.max(lastTs, record.ts);
              entries.set(record.key, JSON.stringify(record.v));
            }
            if (!count.result) {
              for (const [key, text] of legacyEntries(env.sessionStorage)) {
                if (!local.has(key)) { entries.set(key, text); dirty.set(key, text); seedPending = true; }
              }
            }
            merge(entries);
            mode = "idb";
            finish();
            if (seedPending) void flush();
          }
          count.onsuccess = () => {
            if (!count.result || !maxEntries) { load(); return; }
            const cursor = entriesStore.index(TS_INDEX).openCursor(null, "prev");
            cursor.onsuccess = () => {
              if (cursor.result) records.push(cursor.result.value as StoredRecord);
              if (cursor.result && records.length < maxEntries) cursor.result.continue();
              else load();
            };
          };
        } catch { degrade(); }
      };
    } catch { degrade(); }
  }
  env.lifecycle?.addEventListener("pagehide", () => { void flush(true); });
  env.lifecycle?.addEventListener("visibilitychange", () => {
    if (env.lifecycle?.visibilityState?.() === "hidden") void flush(true);
  });
  return store;
}

declare global {
  interface Window { WsCardScrollStore?: CardScrollStore; }
}

/** Idempotently resolve (own -> same-origin top -> new owner) and publish `win.WsCardScrollStore`. */
export function installCardScrollStore(win: Window): CardScrollStore {
  if (win.WsCardScrollStore) return win.WsCardScrollStore;
  try {
    if (win.top !== win && win.top?.WsCardScrollStore) {
      win.WsCardScrollStore = win.top.WsCardScrollStore;
      return win.WsCardScrollStore;
    }
  } catch { /* Cross-origin tops cannot own this window's store. */ }
  let sessionStorage: Storage | undefined;
  try { sessionStorage = win.sessionStorage; } catch { /* Privacy settings may deny the getter. */ }
  const store = createCardScrollStore({
    indexedDB: win.indexedDB, sessionStorage, now: Date.now,
    lifecycle: {
      addEventListener: (type, fn) => (type === "visibilitychange" ? win.document : win).addEventListener(type, fn),
      visibilityState: () => win.document.visibilityState,
    },
  });
  win.WsCardScrollStore = store;
  return store;
}

// The source installs itself: esbuild globalName would replace the instance
// with module exports when a SysOpen shell evaluates its cards bundle again.
if (typeof window !== "undefined") window.WsCardScrollStore = installCardScrollStore(window);
