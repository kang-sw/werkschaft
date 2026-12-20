// Page-scoped live ephemeral memory for the companion state machine.
//
// One instance lives for the whole dashboard page lifetime and holds the
// authoritative in-page snapshot per pack in bounded RAM. The sandbox host
// commits writes already stamped by the update host (see memory.ts); this
// module trusts that MemoryCommit, keeps its absolute deadline, and mirrors
// changes asynchronously to the daemon RAM route:
//
//   GET    /api/companion/packs/{id}/state-machine/memory   (bootstrap)
//   POST   /api/companion/packs/{id}/state-machine/memory   (set, throttled)
//   DELETE /api/companion/packs/{id}/state-machine/memory   (clear, throttled)
//
// The slot key is the pack ID only: no session IDs, no conversation content,
// and no persistent browser identifier ever enter keys, payloads, or logs.
//
// Wire discipline: POST keeps the original `{schema, value, ttlMs?}` body
// (a positive fractional ttlMs stays exact) and carries the original host
// timestamps in the saved-at/expires-at headers, with
// `wireExpiresAtMs = savedAtMs + Math.floor(ttlMs ?? default)`. Nothing is
// ever restamped here: retries and heartbeats reuse the original record,
// an expired pending write is dropped rather than revived, and a POST is
// never started at or after its wire expiry even when the exact fractional
// host deadline is still in the future.
//
// Bootstrap is bounded to 500 ms including the body read and never rejects:
// 204 (known pack, empty slot), 404, 503, any non-OK status, a timeout, or
// a malformed/expired payload all resolve as empty. A bootstrap seeds only
// a slot with no local write or clear ever, only when no local change (or
// expiry) happened since it started, only as the latest started bootstrap,
// and never with a snapshot older than the page record it would replace.
//
// Mirrors are serialized per pack with a trailing latest value and a
// minimum 750 ms between request starts (clears included), so an in-flight
// completion can never mark a newer desired record as mirrored. Identical
// repeats keep the first record's stamps: after a successful mirror they
// cost no HTTP, and after a failure the next identical heartbeat (or tick
// read) retries with the original timestamps. While hidden, no mirror
// timers run; going visible resumes whatever is still pending, and the
// page RAM record is kept throughout.

import {
  MEMORY_EXPIRES_AT_HEADER, MEMORY_SAVED_AT_HEADER, MEMORY_TTL_DEFAULT_MS,
  validateMemoryBootstrapSnapshot,
} from "./memory.ts";
import type { MemoryCommit, MemorySnapshot, MemoryWrite } from "./types.ts";

const BOOTSTRAP_TIMEOUT_MS = 500;
const MIRROR_INTERVAL_MS = 750;
const MIRROR_TIMEOUT_MS = 5000;
const MAX_PACKS = 64;

export type LiveMemoryOptions = {
  /** Defaults to the module realm's fetch; the dashboard injects its own. */
  fetch?: (input: string, init?: RequestInit) => Promise<Response>;
  /** Epoch-millisecond clock; defaults to Date.now. */
  now?: () => number;
  setTimeout?: (fn: () => void, ms: number) => unknown;
  clearTimeout?: (handle: unknown) => void;
};

export type LiveMemory = {
  /** Bounded daemon-snapshot fetch; seeds the slot when still current. Never rejects. */
  bootstrap(packId: string): Promise<MemorySnapshot | undefined>;
  /** Synchronous host-RAM read for ctx injection; undefined when unset/expired. */
  snapshot(packId: string): MemorySnapshot | undefined;
  /** Host commit sink: a stamped MemoryCommit, or null to clear the slot. */
  commit(packId: string, change: MemoryCommit): void;
  /** Hidden lifecycle: defers mirror starts (and their timers) until visible again. */
  setHidden(hidden: boolean): void;
};

type SlotRecord = {
  snapshot: MemorySnapshot;
  write: MemoryWrite | null;
  savedAtMs: number;
  /** Absolute deadline exactly as stamped (fractional TTLs included). */
  expiresAtMs: number;
  canonical: string;
};

type PackState = {
  packId: string;
  record: SlotRecord | null;
  /** Identity of the current desired state: the record, a clear token, or null. */
  desired: object | null;
  clearToken: object | null;
  /** Identity last known to be on the daemon; dirty while desired !== mirrored. */
  mirrored: object | null;
  /** Any local commit or clear ever: bootstrap may then never seed over it. */
  seenLocal: boolean;
  version: number;
  bootstrapSeq: number;
  armed: boolean;
  inFlight: boolean;
  hasTimer: boolean;
  timer: unknown;
  lastStartedAt: number | null;
};

function canonicalJson(value: unknown): string {
  if (value === null || typeof value !== "object") return JSON.stringify(value) ?? "null";
  if (Array.isArray(value)) return "[" + value.map(canonicalJson).join(",") + "]";
  const record = value as { [key: string]: unknown };
  return "{" + Object.keys(record).sort()
    .map(key => JSON.stringify(key) + ":" + canonicalJson(record[key])).join(",") + "}";
}

function canonicalOf(value: Record<string, unknown>, ttlMs: number): string {
  return canonicalJson({ schema: 1, value, ttlMs });
}

export function createLiveMemory(options: LiveMemoryOptions = {}): LiveMemory {
  const fetchFn = options.fetch ?? ((input: string, init?: RequestInit) => fetch(input, init));
  const nowFn = options.now ?? (() => Date.now());
  const setTimerFn = options.setTimeout ?? ((fn: () => void, ms: number) => setTimeout(fn, ms));
  const clearTimerFn = options.clearTimeout ?? ((handle: unknown) => clearTimeout(handle as ReturnType<typeof setTimeout>));

  let hidden = false;
  const slots = new Map<string, PackState>();

  function memoryUrl(packId: string): string {
    return "/api/companion/packs/" + encodeURIComponent(packId) + "/state-machine/memory";
  }

  /**
   * Races one operation against a timeout. The timer aborts the controller
   * and settles the race even when the fetch ignores the signal; the
   * operation itself never rejects into the race (errors resolve null).
   */
  async function bounded<T>(
    run: (signal: AbortSignal) => Promise<T>,
    timeoutMs: number,
  ): Promise<T | null> {
    const controller = new AbortController();
    let timer: unknown = null;
    const timeout = new Promise<null>(resolve => {
      timer = setTimerFn(() => {
        controller.abort();
        resolve(null);
      }, timeoutMs);
    });
    const result = (async (): Promise<T | null> => {
      try {
        return await run(controller.signal);
      } catch {
        return null;
      }
    })();
    const winner = await Promise.race([result, timeout]);
    clearTimerFn(timer);
    return winner;
  }

  function newState(packId: string): PackState {
    return {
      packId,
      record: null, desired: null, clearToken: null, mirrored: null,
      seenLocal: false, version: 0, bootstrapSeq: 0, armed: false,
      inFlight: false, hasTimer: false, timer: null, lastStartedAt: null,
    };
  }

  function ensureState(packId: string): PackState | null {
    const existing = slots.get(packId);
    if (existing) return existing;
    if (slots.size >= MAX_PACKS) {
      // Bounded residency: evict the oldest idle slot, else refuse the pack.
      // Reads never reorder the map, so eviction stays off the tick path.
      for (const [id, candidate] of slots) {
        if (candidate.inFlight || candidate.hasTimer) continue;
        slots.delete(id);
        break;
      }
      if (slots.size >= MAX_PACKS) return null;
    }
    const state = newState(packId);
    slots.set(packId, state);
    return state;
  }

  function clearTimer(state: PackState): void {
    if (!state.hasTimer) return;
    state.hasTimer = false;
    const handle = state.timer;
    state.timer = null;
    clearTimerFn(handle);
  }

  function expireRecord(state: PackState): void {
    state.record = null;
    state.desired = null;
    state.clearToken = null;
    state.mirrored = null;
    state.armed = false;
    state.version++;
    if (!state.inFlight) clearTimer(state);
  }

  function isDirty(state: PackState): boolean {
    return state.desired !== null && state.desired !== state.mirrored;
  }

  function schedule(state: PackState): void {
    if (hidden || state.inFlight || state.hasTimer || !state.armed || !isDirty(state)) return;
    const delay = state.lastStartedAt === null ? 0 : state.lastStartedAt + MIRROR_INTERVAL_MS - nowFn();
    if (delay > 0) {
      state.timer = setTimerFn(() => {
        state.hasTimer = false;
        state.timer = null;
        void start(state);
      }, delay);
      state.hasTimer = true;
      return;
    }
    void start(state);
  }

  async function start(state: PackState): Promise<void> {
    if (hidden || state.inFlight || !isDirty(state)) return;
    const packId = state.packId;

    let token: object;
    let init: RequestInit;
    if (state.record) {
      const record = state.record;
      const now = nowFn();
      if (now >= record.expiresAtMs) {
        expireRecord(state);
        return;
      }
      const effectiveTtl = record.write
        ? record.write.ttlMs ?? MEMORY_TTL_DEFAULT_MS
        : record.expiresAtMs - record.savedAtMs;
      const wireExpiresAtMs = record.savedAtMs + Math.floor(effectiveTtl);
      if (now >= wireExpiresAtMs || wireExpiresAtMs <= record.savedAtMs) {
        // Never start a stale (or sub-millisecond) wire POST; host RAM
        // still serves the value until its exact deadline. Marking the
        // record mirrored keeps later heartbeats from retrying it.
        state.mirrored = record;
        state.armed = false;
        return;
      }
      token = record;
      const body: MemoryWrite = record.write ?? {
        schema: 1, value: record.snapshot.value, ttlMs: effectiveTtl,
      };
      init = {
        method: "POST", credentials: "same-origin", body: JSON.stringify(body),
        headers: {
          "Content-Type": "application/json",
          [MEMORY_SAVED_AT_HEADER]: String(record.savedAtMs),
          [MEMORY_EXPIRES_AT_HEADER]: String(wireExpiresAtMs),
        },
      };
    } else {
      token = state.desired as object;
      init = { method: "DELETE", credentials: "same-origin" };
    }

    state.armed = false;
    state.inFlight = true;
    state.lastStartedAt = nowFn();
    const succeeded = await bounded(async signal => {
      const response = await fetchFn(memoryUrl(packId), { ...init, signal });
      return response.ok;
    }, MIRROR_TIMEOUT_MS) === true;
    state.inFlight = false;
    // Only the exact record/clear this request carried may become the
    // mirrored identity. A newer desired value committed during the flight
    // keeps its own stamps and trails below; it is never overwritten by
    // this completion.
    if (succeeded && token === state.desired) state.mirrored = token;
    if (isDirty(state) && (succeeded || state.armed)) schedule(state);
  }

  async function bootstrap(packId: string): Promise<MemorySnapshot | undefined> {
    if (!packId) return undefined;
    const state = ensureState(packId);
    if (!state) return undefined;
    const seq = ++state.bootstrapSeq;
    const versionAtStart = state.version;
    const fetched = await bounded(async signal => {
      const response = await fetchFn(memoryUrl(packId), { method: "GET", credentials: "same-origin", signal });
      // 204 is the known-pack empty slot; treat it as empty explicitly
      // rather than trying to parse a body it never carries.
      if (response.status === 204 || !response.ok) return null;
      return {
        parsed: JSON.parse(await response.text()) as unknown,
        expiresHeader: response.headers.get(MEMORY_EXPIRES_AT_HEADER),
      };
    }, BOOTSTRAP_TIMEOUT_MS);
    if (!fetched) return snapshot(packId);
    const checked = validateMemoryBootstrapSnapshot(fetched.parsed, fetched.expiresHeader, nowFn());
    if (!checked.ok) return undefined;
    // Seed only when nothing local happened before or during this GET, no
    // newer bootstrap superseded it, and the daemon snapshot is not older
    // than the page record already held (including an expired local one,
    // which expireRecord leaves seenLocal behind).
    if (seq !== state.bootstrapSeq || state.version !== versionAtStart || state.seenLocal) {
      return snapshot(packId);
    }
    if (state.record && nowFn() >= state.record.expiresAtMs) expireRecord(state);
    if (state.record && checked.savedAtMs <= state.record.savedAtMs) return snapshot(packId);
    const record: SlotRecord = {
      snapshot: checked.snapshot,
      write: null,
      savedAtMs: checked.savedAtMs,
      expiresAtMs: checked.expiresAtMs,
      canonical: canonicalOf(checked.snapshot.value, checked.expiresAtMs - checked.savedAtMs),
    };
    state.record = record;
    state.clearToken = null;
    state.desired = record;
    state.mirrored = record;
    state.armed = false;
    state.version++;
    return record.snapshot;
  }

  function snapshot(packId: string): MemorySnapshot | undefined {
    const state = slots.get(packId);
    if (!state?.record) return undefined;
    if (nowFn() >= state.record.expiresAtMs) {
      expireRecord(state);
      return undefined;
    }
    // A visible tick is a natural retry point for an armed mirror.
    if (state.armed) schedule(state);
    return state.record.snapshot;
  }

  function commit(packId: string, change: MemoryCommit): void {
    if (!packId) return;
    const state = ensureState(packId);
    if (!state) return;
    if (change === null) {
      // Clear even when the slot looks empty: the DELETE is idempotent and
      // the clear token blocks any stale GET from reseeding the slot.
      if (state.desired !== state.clearToken || state.clearToken === null) {
        state.record = null;
        state.clearToken = {};
        state.desired = state.clearToken;
        state.seenLocal = true;
        state.version++;
      }
      state.armed = true;
      schedule(state);
      return;
    }
    // The commit is already stamped and validated by the update host; the
    // shared snapshot it carries is cloned by buildContext on every read
    // into a pack script, so the record can be kept as handed over.
    const canonical = canonicalOf(change.write.value, change.write.ttlMs ?? MEMORY_TTL_DEFAULT_MS);
    const existing = state.record;
    if (existing && existing.canonical === canonical && nowFn() < existing.expiresAtMs) {
      // Identical heartbeat: keep the first record and its original
      // timestamps. schedule() retries a failed mirror with those stamps
      // and stays silent once the identical value is already mirrored.
      state.armed = true;
      schedule(state);
      return;
    }
    const record: SlotRecord = {
      snapshot: change.snapshot,
      write: change.write,
      savedAtMs: change.snapshot.savedAtMs,
      expiresAtMs: change.expiresAtMs,
      canonical,
    };
    state.record = record;
    state.clearToken = null;
    state.desired = record;
    state.seenLocal = true;
    state.version++;
    state.armed = true;
    schedule(state);
  }

  function setHidden(next: boolean): void {
    if (hidden === next) return;
    hidden = next;
    if (next) {
      // Stop every mirror timer; page RAM records and pending desired
      // values are kept and resume on the next visible schedule.
      for (const state of slots.values()) clearTimer(state);
      return;
    }
    for (const state of slots.values()) schedule(state);
  }

  return { bootstrap, snapshot, commit, setHidden };
}
