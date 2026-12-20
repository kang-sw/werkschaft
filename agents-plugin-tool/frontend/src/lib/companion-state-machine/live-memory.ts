// Page-scoped live ephemeral memory for the companion state machine.
//
// One instance lives for the whole dashboard page lifetime and holds the
// authoritative in-page snapshot per pack in bounded RAM. The sandbox host
// commits validated writes through `SandboxHostOptions.commitMemory`; this
// module stamps nothing new, keeps the host-stamped absolute deadline, and
// mirrors changes asynchronously to the daemon RAM route:
//
//   GET    /api/companion/packs/{id}/state-machine/memory   (bootstrap)
//   POST   /api/companion/packs/{id}/state-machine/memory   (set, throttled)
//   DELETE /api/companion/packs/{id}/state-machine/memory   (clear, throttled)
//
// Wire discipline (ticket 261221, decision 6329): POST keeps the original
// `{schema, value, ttlMs?}` body and carries the original host timestamps in
// the saved-at/expires-at headers. Retries and heartbeats reuse the original
// deadline — nothing is ever restamped here, and an expired pending write is
// dropped rather than revived. Fractional TTLs stay exact in the body and in
// the in-page deadline; the expires header is floored
// (`savedAtMs + floor(ttlMs ?? default)`, never past the effective TTL) and a
// sub-millisecond TTL skips the mirror entirely.
//
// Bootstrap is bounded to 500 ms including the body read and never rejects:
// 404 (older daemon / no slot), 503, any non-OK status, a timeout, or a
// malformed/expired payload all resolve as empty. A bootstrap only seeds a
// slot that has no local write and no local clear, compares against the
// version captured when it started, and only the latest started bootstrap
// may apply — a stale GET can neither overwrite a newer local snapshot nor
// resurrect a cleared one after reattachment/recovery.
//
// Mirrors are serialized per pack with a trailing latest value and a minimum
// 750 ms between request starts (clears included). Identical repeats are
// detected on a canonical form (sorted keys, effective TTL included): after
// a successful mirror they cost no HTTP, and after a failure the next
// identical heartbeat retries with the original timestamps. A hung fetch is
// abandoned by timeout (its late result is ignored) so the per-pack queue
// can never stall. stop()/dispose() cancels timers, aborts in-flight
// requests, and drops later commits; no timer outlives its pack slot.

import {
  MEMORY_EXPIRES_AT_HEADER, MEMORY_INVALID_WARNING, MEMORY_SAVED_AT_HEADER,
  MEMORY_TTL_DEFAULT_MS, MEMORY_TTL_MAX_MS, validateMemoryBootstrapSnapshot,
  validateMemorySnapshot, validateMemoryTimestampPair, validateMemoryWrite,
} from "./memory.ts";
import type { MemoryCommit, MemorySnapshot, MemoryWrite } from "./types.ts";

/** Bootstrap bound, fetch plus body, in milliseconds. */
export const LIVE_MEMORY_BOOTSTRAP_TIMEOUT_MS = 500;
/** Minimum interval between mirror request starts per pack, in milliseconds. */
export const LIVE_MEMORY_MIRROR_INTERVAL_MS = 750;
/** Mirror request abandonment bound, in milliseconds. */
export const LIVE_MEMORY_MIRROR_TIMEOUT_MS = 5000;
/** Maximum pack slots retained in page RAM (matches the daemon slot cap). */
export const LIVE_MEMORY_MAX_PACKS = 64;

export type LiveMemoryFetchInit = {
  method?: string;
  credentials?: string;
  headers?: Record<string, string>;
  body?: string;
  signal?: AbortSignal;
};

export type LiveMemoryResponse = {
  ok?: boolean;
  status?: number;
  headers?: { get?: (name: string) => string | null } | null;
  text?: () => Promise<string>;
  json?: () => Promise<unknown>;
};

export type LiveMemoryFetch = (url: string, init?: LiveMemoryFetchInit) => Promise<LiveMemoryResponse>;

export type LiveMemoryTimerHandle = unknown;

export type LiveMemoryOptions = {
  /** Caller-realm fetch (dashboard passes its own); defaults to globalThis.fetch. */
  fetch?: LiveMemoryFetch;
  /** Epoch-millisecond clock; defaults to Date.now. */
  now?: () => number;
  setTimeout?: (fn: () => void, ms: number) => LiveMemoryTimerHandle;
  clearTimeout?: (handle: LiveMemoryTimerHandle) => void;
  /** Initial visibility probe; setHidden() overrides it once called. */
  isHidden?: () => boolean;
  bootstrapTimeoutMs?: number;
  mirrorIntervalMs?: number;
  mirrorTimeoutMs?: number;
  maxPacks?: number;
  /** Constant diagnostics for dropped invalid commits; never carries payload data. */
  onWarning?: (message: string) => void;
};

export type LiveMemory = {
  /** Bounded daemon-snapshot fetch; seeds the slot when still current. Never rejects. */
  bootstrap(packId: string): Promise<MemorySnapshot | undefined>;
  /** Synchronous host-RAM read for ctx injection; undefined when unset/expired. */
  snapshot(packId: string): MemorySnapshot | undefined;
  getSnapshot(packId: string): MemorySnapshot | undefined;
  /** Host commit sink: a stamped MemoryCommit, or null to clear the slot. */
  commit(packId: string, change: MemoryCommit): void;
  /** A commitMemory sink bound to one pack, for SandboxHostOptions injection. */
  commitMemoryFor(packId: string): (change: MemoryCommit) => void;
  /** Hidden lifecycle: defers mirror starts until visible again. */
  setHidden(hidden: boolean): void;
  /** Arms and schedules any pending mirror, then settles with the attempt. */
  flush(packId?: string): Promise<void>;
  /** Cancels timers, aborts in-flight requests, and drops later commits. */
  stop(): void;
  dispose(): void;
};

const CLEARED_CANONICAL = "\u0000cleared";

type SlotRecord = {
  snapshot: MemorySnapshot;
  write: MemoryWrite | null;
  savedAtMs: number;
  /** Absolute deadline exactly as provided (fractional TTLs included). */
  expiresAtMs: number;
  canonical: string;
  origin: "local" | "bootstrap";
};

type PackState = {
  packId: string;
  record: SlotRecord | null;
  tombstone: boolean;
  version: number;
  bootstrapSeq: number;
  mirroredCanonical: string | null;
  armed: boolean;
  inFlight: boolean;
  generation: number;
  controller: AbortController | null;
  hasTimer: boolean;
  timer: LiveMemoryTimerHandle;
  lastStartedAt: number | null;
  waiters: Array<() => void>;
};

/** Memory route for one pack (slot key is the pack ID only). */
export function liveMemoryUrl(packId: string): string {
  return "/api/companion/packs/" + encodeURIComponent(packId) + "/state-machine/memory";
}

function canonicalJson(value: unknown): string {
  if (value === null || typeof value !== "object") return JSON.stringify(value) ?? "null";
  if (Array.isArray(value)) return "[" + value.map(canonicalJson).join(",") + "]";
  const record = value as { [key: string]: unknown };
  return "{" + Object.keys(record).sort()
    .map(key => JSON.stringify(key) + ":" + canonicalJson(record[key])).join(",") + "}";
}

function cloneJson<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function positiveMs(value: number | undefined, fallback: number): number {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : fallback;
}

export function createLiveMemory(options: LiveMemoryOptions = {}): LiveMemory {
  const fetchFn: LiveMemoryFetch | null = options.fetch
    ?? (typeof globalThis.fetch === "function"
      ? (url, init) => globalThis.fetch(url, init as RequestInit)
      : null);
  const nowFn = options.now ?? (() => Date.now());
  const setTimerFn = options.setTimeout
    ?? ((fn: () => void, ms: number) => setTimeout(fn, ms));
  const clearTimerFn = options.clearTimeout
    ?? ((handle: LiveMemoryTimerHandle) => { clearTimeout(handle as ReturnType<typeof setTimeout>); });
  const bootstrapTimeoutMs = positiveMs(options.bootstrapTimeoutMs, LIVE_MEMORY_BOOTSTRAP_TIMEOUT_MS);
  const mirrorIntervalMs = positiveMs(options.mirrorIntervalMs, LIVE_MEMORY_MIRROR_INTERVAL_MS);
  const mirrorTimeoutMs = positiveMs(options.mirrorTimeoutMs, LIVE_MEMORY_MIRROR_TIMEOUT_MS);
  const maxPacks = typeof options.maxPacks === "number" && Number.isSafeInteger(options.maxPacks) && options.maxPacks > 0
    ? options.maxPacks
    : LIVE_MEMORY_MAX_PACKS;

  let stopped = false;
  let hiddenOverride: boolean | null = null;
  const slots = new Map<string, PackState>();

  function nowMs(): number {
    try {
      const now = nowFn();
      return typeof now === "number" && Number.isFinite(now) ? now : Date.now();
    } catch {
      return Date.now();
    }
  }

  function warnInvalid(): void {
    try {
      options.onWarning?.(MEMORY_INVALID_WARNING);
    } catch {
      // A failing diagnostic sink never affects memory handling.
    }
  }

  function effectiveHidden(): boolean {
    if (hiddenOverride !== null) return hiddenOverride;
    try {
      return options.isHidden?.() === true;
    } catch {
      return false;
    }
  }

  function makeController(): AbortController | null {
    try {
      return typeof AbortController === "function" ? new AbortController() : null;
    } catch {
      return null;
    }
  }

  function desiredCanonical(state: PackState): string | null {
    if (state.record) return state.record.canonical;
    return state.tombstone ? CLEARED_CANONICAL : null;
  }

  function isDirty(state: PackState): boolean {
    return desiredCanonical(state) !== state.mirroredCanonical;
  }

  function expireRecord(state: PackState): void {
    state.record = null;
    state.mirroredCanonical = null;
  }

  function clearTimer(state: PackState): void {
    if (!state.hasTimer) return;
    state.hasTimer = false;
    const handle = state.timer;
    state.timer = null;
    try {
      clearTimerFn(handle);
    } catch {
      // A failing timer backend only loses the wakeup; scheduling state stays consistent.
    }
  }

  function notifyWaiters(state: PackState): void {
    if (state.inFlight || state.hasTimer || state.waiters.length === 0) return;
    const waiters = state.waiters.splice(0);
    for (const resolve of waiters) resolve();
  }

  function newState(packId: string): PackState {
    return {
      packId,
      record: null, tombstone: false, version: 0, bootstrapSeq: 0,
      mirroredCanonical: null, armed: false, inFlight: false, generation: 0,
      controller: null, hasTimer: false, timer: null, lastStartedAt: null, waiters: [],
    };
  }

  function peekState(packId: string): PackState | null {
    const state = slots.get(packId);
    if (state) {
      // Refresh LRU order on real use.
      slots.delete(packId);
      slots.set(packId, state);
    }
    return state ?? null;
  }

  function ensureState(packId: string): PackState | null {
    const existing = peekState(packId);
    if (existing) return existing;
    if (slots.size >= maxPacks) {
      // Bounded residency: evict the oldest idle slot, else refuse the new pack.
      for (const [id, candidate] of slots) {
        if (candidate.inFlight || candidate.hasTimer) continue;
        slots.delete(id);
        break;
      }
      if (slots.size >= maxPacks) return null;
    }
    const state = newState(packId);
    slots.set(packId, state);
    return state;
  }

  function responseOk(response: LiveMemoryResponse | null | undefined): boolean {
    if (!response) return false;
    if (typeof response.ok === "boolean") return response.ok;
    return typeof response.status === "number" && response.status >= 200 && response.status < 300;
  }

  function responseHeader(response: LiveMemoryResponse, name: string): string | null {
    try {
      const get = response.headers?.get;
      if (typeof get !== "function") return null;
      return get.call(response.headers, name) ?? get.call(response.headers, name.toLowerCase());
    } catch {
      return null;
    }
  }

  /**
   * Races one async operation against a timeout. The timer aborts the
   * controller and settles the race even when the fetch ignores the signal;
   * the operation itself never rejects into the race.
   */
  async function raceTimeout<T>(
    operation: (signal: AbortSignal | undefined) => Promise<T>,
    timeoutMs: number,
    registerController?: (controller: AbortController | null) => void,
  ): Promise<{ timedOut: true } | { timedOut: false; value: T | null }> {
    const controller = makeController();
    try {
      registerController?.(controller);
    } catch {
      // Registration is best-effort; generation guards still ignore late results.
    }
    let timerHandle: LiveMemoryTimerHandle = null;
    let hasTimer = false;
    let resolveTimeout: (() => void) | null = null;
    const timeoutPromise = new Promise<"timeout">(resolve => {
      resolveTimeout = () => resolve("timeout");
    });
    try {
      timerHandle = setTimerFn(() => {
        try {
          controller?.abort();
        } catch {
          // The race still settles below.
        }
        resolveTimeout?.();
      }, timeoutMs);
      hasTimer = true;
    } catch {
      hasTimer = false;
    }
    const run = (async (): Promise<T | null> => {
      try {
        return await operation(controller?.signal);
      } catch {
        return null;
      }
    })();
    try {
      if (!hasTimer) return { timedOut: false, value: await run };
      const winner = await Promise.race([
        run.then(value => ({ timedOut: false as const, value })),
        timeoutPromise.then(() => ({ timedOut: true as const })),
      ]);
      return winner;
    } finally {
      if (hasTimer) {
        try {
          clearTimerFn(timerHandle);
        } catch {
          // Nothing to clean up in a failing timer backend.
        }
      }
    }
  }

  async function bootstrap(packId: string): Promise<MemorySnapshot | undefined> {
    if (stopped || !fetchFn || typeof packId !== "string" || packId.length === 0) return undefined;
    const state = ensureState(packId);
    if (!state) return undefined;
    const seq = ++state.bootstrapSeq;
    const versionAtStart = state.version;
    const raced = await raceTimeout(async signal => {
      const response = await fetchFn(liveMemoryUrl(packId), { method: "GET", credentials: "same-origin", signal });
      if (!responseOk(response)) return null;
      let parsed: unknown;
      if (typeof response.text === "function") {
        const text = await response.text();
        parsed = JSON.parse(text) as unknown;
      } else if (typeof response.json === "function") {
        parsed = await response.json();
      } else {
        return null;
      }
      return { parsed, expiresHeader: responseHeader(response, MEMORY_EXPIRES_AT_HEADER) };
    }, bootstrapTimeoutMs);
    if (raced.timedOut || !raced.value || stopped) return snapshot(packId);
    const checked = validateMemoryBootstrapSnapshot(raced.value.parsed, raced.value.expiresHeader, nowMs());
    if (!checked.ok) return undefined;
    // Seed only when nothing local happened since this bootstrap started or
    // before it: a local record or a local clear always wins over a stale GET,
    // and only the latest started bootstrap may apply.
    if (state.bootstrapSeq !== seq || state.version !== versionAtStart || state.tombstone) {
      return snapshot(packId);
    }
    if (state.record && nowMs() >= state.record.expiresAtMs) expireRecord(state);
    if (state.record?.origin === "local") return snapshot(packId);
    state.record = {
      snapshot: cloneJson(checked.snapshot),
      write: null,
      savedAtMs: checked.savedAtMs,
      expiresAtMs: checked.expiresAtMs,
      canonical: canonicalJson({
        schema: 1, value: checked.snapshot.value,
        ttlMs: checked.expiresAtMs - checked.savedAtMs,
      }),
      origin: "bootstrap",
    };
    state.tombstone = false;
    state.mirroredCanonical = state.record.canonical;
    state.armed = false;
    return cloneJson(state.record.snapshot);
  }

  function snapshot(packId: string): MemorySnapshot | undefined {
    const state = typeof packId === "string" ? peekState(packId) : null;
    if (!state || !state.record) return undefined;
    if (nowMs() >= state.record.expiresAtMs) {
      expireRecord(state);
      // The pending mirror of an expired write is dropped with it.
      if (state.armed && !state.inFlight) {
        clearTimer(state);
        state.armed = false;
      }
      notifyWaiters(state);
      return undefined;
    }
    // A visible tick is a natural retry point for an armed (not yet failed) mirror.
    if (state.armed) schedule(state);
    return cloneJson(state.record.snapshot);
  }

  function commit(packId: string, change: MemoryCommit): void {
    if (stopped || typeof packId !== "string" || packId.length === 0) return;
    const state = ensureState(packId);
    if (!state) return;
    if (change === null) {
      // Clear even when the slot looks empty (e.g. bootstrap failed): the
      // DELETE is idempotent and the tombstone blocks any stale GET reseed.
      state.record = null;
      state.tombstone = true;
      state.version++;
      state.armed = true;
      schedule(state);
      return;
    }
    const write = validateMemoryWrite(change?.write);
    const stamped = validateMemorySnapshot(change?.snapshot);
    const expiresAtMs = change?.expiresAtMs;
    if (!write.ok || !stamped.ok || typeof expiresAtMs !== "number" || !Number.isFinite(expiresAtMs)
      || canonicalJson(write.value.value) !== canonicalJson(stamped.value.value)) {
      warnInvalid();
      return;
    }
    const savedAtMs = stamped.value.savedAtMs;
    if (expiresAtMs <= savedAtMs || expiresAtMs - savedAtMs > MEMORY_TTL_MAX_MS + 1) {
      warnInvalid();
      return;
    }
    const floorExpires = Math.floor(expiresAtMs);
    if (floorExpires > savedAtMs && !validateMemoryTimestampPair(savedAtMs, floorExpires).ok) {
      warnInvalid();
      return;
    }
    const effectiveTtl = write.value.ttlMs ?? MEMORY_TTL_DEFAULT_MS;
    const canonical = canonicalJson({ schema: 1, value: write.value.value, ttlMs: effectiveTtl });
    const now = nowMs();
    const existing = state.record;
    if (existing && existing.canonical === canonical && now < existing.expiresAtMs) {
      // Identical heartbeat: keep the original record and its timestamps.
      // schedule() retries a failed mirror with those times, and stays
      // silent when the identical value was already mirrored.
      state.tombstone = false;
      state.armed = true;
      schedule(state);
      return;
    }
    state.record = {
      snapshot: cloneJson(stamped.value),
      write: cloneJson(write.value),
      savedAtMs,
      expiresAtMs,
      canonical,
      origin: "local",
    };
    state.tombstone = false;
    state.version++;
    state.armed = true;
    schedule(state);
  }

  function schedule(state: PackState): void {
    if (stopped || !fetchFn || state.inFlight || state.hasTimer) return;
    if (!isDirty(state) || !state.armed || effectiveHidden()) return;
    const earliest = state.lastStartedAt === null ? null : state.lastStartedAt + mirrorIntervalMs;
    const delay = earliest === null ? 0 : earliest - nowMs();
    if (delay > 0) {
      try {
        state.timer = setTimerFn(() => {
          state.hasTimer = false;
          state.timer = null;
          if (stopped || state.inFlight || effectiveHidden()) return;
          void startNow(state);
        }, delay);
        state.hasTimer = true;
      } catch {
        void startNow(state);
      }
      return;
    }
    void startNow(state);
  }

  async function startNow(state: PackState): Promise<void> {
    if (stopped || !fetchFn || state.inFlight || !isDirty(state)) return;
    state.armed = false;
    const packId = state.packId;
    let requestCanonical = CLEARED_CANONICAL;
    let init: LiveMemoryFetchInit = { method: "DELETE", credentials: "same-origin" };
    if (!state.tombstone) {
      const record = state.record;
      if (!record) return;
      const now = nowMs();
      if (now >= record.expiresAtMs) {
        // Expired pending write: dropped, never revived or restamped.
        expireRecord(state);
        notifyWaiters(state);
        return;
      }
      const effectiveTtl = record.write?.ttlMs ?? (record.expiresAtMs - record.savedAtMs);
      const wireExpires = Math.min(Math.floor(record.expiresAtMs), record.savedAtMs + Math.floor(effectiveTtl));
      if (wireExpires <= record.savedAtMs || !validateMemoryTimestampPair(record.savedAtMs, wireExpires).ok) {
        // Sub-millisecond or malformed wire deadline: host RAM still serves
        // the value until it expires; the mirror is intentionally skipped.
        state.mirroredCanonical = record.canonical;
        notifyWaiters(state);
        return;
      }
      requestCanonical = record.canonical;
      const body: MemoryWrite = record.write ?? {
        schema: 1, value: cloneJson(record.snapshot.value), ttlMs: effectiveTtl,
      };
      init = {
        method: "POST", credentials: "same-origin", body: JSON.stringify(body),
        headers: {
          "Content-Type": "application/json",
          [MEMORY_SAVED_AT_HEADER]: String(record.savedAtMs),
          [MEMORY_EXPIRES_AT_HEADER]: String(wireExpires),
        },
      };
    }
    const generation = ++state.generation;
    state.inFlight = true;
    state.lastStartedAt = nowMs();
    const outcome = await raceTimeout(async signal => {
      const response = await fetchFn(liveMemoryUrl(packId), { ...init, signal });
      return responseOk(response);
    }, mirrorTimeoutMs, controller => { state.controller = controller; });
    if (state.controller) state.controller = null;
    if (generation !== state.generation || stopped) return;
    state.inFlight = false;
    const succeeded = !outcome.timedOut && outcome.value === true;
    if (succeeded) state.mirroredCanonical = requestCanonical;
    // Trailing latest: a commit during the flight (armed) or a successful
    // settle with newer state schedules the next attempt within the
    // interval discipline. A plain failure waits for the next commit/flush.
    if (isDirty(state) && (succeeded || state.armed)) schedule(state);
    notifyWaiters(state);
  }

  function setHidden(hidden: boolean): void {
    const next = hidden === true;
    if (hiddenOverride === next) return;
    hiddenOverride = next;
    if (next) {
      for (const state of slots.values()) clearTimer(state);
      return;
    }
    for (const state of slots.values()) schedule(state);
  }

  async function flush(packId?: string): Promise<void> {
    const targets: PackState[] = [];
    if (typeof packId === "string") {
      const state = peekState(packId);
      if (state) targets.push(state);
    } else {
      targets.push(...slots.values());
    }
    await Promise.all(targets.map(state => {
      if (stopped) return Promise.resolve();
      state.armed = true;
      schedule(state);
      if (!state.inFlight && !state.hasTimer) return Promise.resolve();
      return new Promise<void>(resolve => { state.waiters.push(resolve); });
    }));
  }

  function stop(): void {
    if (stopped) return;
    stopped = true;
    for (const state of slots.values()) {
      state.generation++;
      clearTimer(state);
      try {
        state.controller?.abort();
      } catch {
        // Already settled; the generation guard ignores any late result.
      }
      state.controller = null;
      state.inFlight = false;
      const waiters = state.waiters.splice(0);
      for (const resolve of waiters) resolve();
    }
  }

  const memory: LiveMemory = {
    bootstrap,
    snapshot,
    getSnapshot: snapshot,
    commit,
    commitMemoryFor: (packId: string) => (change: MemoryCommit) => { commit(packId, change); },
    setHidden,
    flush,
    stop,
    dispose: stop,
  };
  return memory;
}
