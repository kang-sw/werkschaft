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
// Contract (spine; implementation fills the bodies):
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
// ascending `ts` order without blocking callers; keys set or deleted locally
// before hydration completes win over hydrated records. `getAsync(key)` serves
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

/** Create an owning store; opens IndexedDB and starts hydration immediately. */
export function createCardScrollStore(_env: StoreEnv, _opts?: StoreOptions): CardScrollStore {
  throw new Error("card-scroll-store: not implemented");
}

/** Idempotently resolve (own -> same-origin top -> new owner) and publish `win.WsCardScrollStore`. */
export function installCardScrollStore(_win: Window): CardScrollStore {
  throw new Error("card-scroll-store: not implemented");
}
