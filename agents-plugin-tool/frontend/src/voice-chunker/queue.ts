// Bounded, strictly head-of-line upload queue for sealed voice chunks. One
// upload is in flight at a time and it stays at pending[0] until it succeeds,
// so a failure never loses or reorders audio: retry resumes from the earliest
// failed chunk and settled transcripts are never re-uploaded. Audio stays in
// memory under a chunk-count and byte cap; nothing is written to disk.

export const MAX_PENDING_CHUNKS = 16;
export const MAX_PENDING_BYTES = 16 * 1024 * 1024;

export interface UploadItem {
  seq: number;
  blob: Blob;
}

export interface UploadResult {
  text: string;
}

export type UploadChunkFn = (
  item: UploadItem,
  signal: AbortSignal | undefined,
  onPartialDelta: (chunkPartial: string) => void,
) => Promise<UploadResult>;

export interface QueueSnapshot {
  settledText: string;
  settledCount: number;
  pendingCount: number;
  pendingBytes: number;
  saturated: boolean;
  paused: boolean;
}

export interface EnqueueResult {
  accepted: boolean;
  saturated: boolean;
}

export interface UploadQueueOptions {
  uploadChunk: UploadChunkFn;
  onPreview?: (combinedText: string) => void;
  onError?: (err: unknown, snapshot: QueueSnapshot) => void;
  onSaturated?: (snapshot: QueueSnapshot) => void;
  maxChunks?: number;
  maxBytes?: number;
  AbortController?: { new (): AbortController };
}

export interface UploadQueue {
  enqueue(item: UploadItem): EnqueueResult;
  finish(): Promise<UploadResult>;
  retry(): Promise<UploadResult>;
  keepSettled(): UploadResult;
  cancel(): void;
  getSettledText(): string;
  hasSettled(): boolean;
  hasPending(): boolean;
  isSaturated(): boolean;
  isPaused(): boolean;
  isSealed(): boolean;
  getLastError(): unknown;
  snapshot(): QueueSnapshot;
}

// composeTranscript joins settled chunk texts and the in-flight chunk's
// streamed delta with single spaces; it never rewrites the settled prefix.
export function composeTranscript(settledParts: readonly string[], activeDelta?: string): string {
  const base = settledParts
    .map((part) => part.trim())
    .filter((part) => part !== "")
    .join(" ");
  const delta = (activeDelta ?? "").trim();
  if (delta === "") return base;
  return base === "" ? delta : base + " " + delta;
}

// isQueueCancelledError tells a deliberate cancel/keep-settled rejection apart
// from an upload failure.
export function isQueueCancelledError(err: unknown): boolean {
  return err instanceof Error && (err as Error & { cancelled?: boolean }).cancelled === true;
}

function cancelledError(): Error {
  const err = new Error("voice upload queue cancelled") as Error & { cancelled: boolean };
  err.name = "AbortError";
  err.cancelled = true;
  return err;
}

function noop(): void {}

// guarded marks a promise handled so an unobserved rejection never reaches
// the unhandled-rejection hook; a caller that awaits it still sees the error.
function guarded<T>(promise: Promise<T>): Promise<T> {
  promise.catch(noop);
  return promise;
}

interface Waiter {
  resolve: (result: UploadResult) => void;
  reject: (err: unknown) => void;
}

function bound(value: number | undefined, fallback: number): number {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? Math.floor(value) : fallback;
}

export function createUploadQueue(opts: UploadQueueOptions): UploadQueue {
  const maxChunks = bound(opts.maxChunks, MAX_PENDING_CHUNKS);
  const maxBytes = bound(opts.maxBytes, MAX_PENDING_BYTES);
  const AbortCtor = opts.AbortController ?? (typeof AbortController === "function" ? AbortController : undefined);

  let pending: UploadItem[] = [];
  let pendingBytes = 0;
  let settledParts: string[] = [];
  let settledCount = 0;
  let saturated = false;
  let paused = false;
  let cancelled = false;
  let sealed = false;
  let pumping = false;
  let lastError: unknown = null;
  let generation = 0;
  let controller: AbortController | null = null;
  let waiters: Waiter[] = [];

  const getSettledText = (): string => composeTranscript(settledParts);

  function snapshot(): QueueSnapshot {
    return {
      settledText: getSettledText(),
      settledCount,
      pendingCount: pending.length,
      pendingBytes,
      saturated,
      paused,
    };
  }

  function preview(text: string): void {
    if (opts.onPreview) opts.onPreview(text);
  }

  function settleWaiters(fn: (w: Waiter) => void): void {
    const list = waiters;
    waiters = [];
    for (const w of list) fn(w);
  }

  function markSaturated(): void {
    if (saturated) return;
    saturated = true;
    if (opts.onSaturated) opts.onSaturated(snapshot());
  }

  // Invalidates the running pump and any in-flight upload's late result.
  function abortInFlight(): void {
    generation++;
    pumping = false;
    const ctrl = controller;
    controller = null;
    if (ctrl) {
      try {
        ctrl.abort();
      } catch {
        // An abort listener's failure must not escape cancel.
      }
    }
  }

  async function pump(): Promise<void> {
    if (pumping || paused || cancelled) return;
    pumping = true;
    const gen = generation;
    const live = (): boolean => !cancelled && gen === generation;
    try {
      while (live() && !paused && pending.length > 0) {
        const item = pending[0] as UploadItem;
        const ctrl = AbortCtor ? new AbortCtor() : null;
        controller = ctrl;
        let result: UploadResult;
        try {
          result = await opts.uploadChunk(item, ctrl ? ctrl.signal : undefined, (chunkPartial) => {
            if (!live() || controller !== ctrl) return;
            preview(composeTranscript(settledParts, chunkPartial));
          });
        } catch (err) {
          if (!live()) return;
          controller = null;
          paused = true;
          lastError = err;
          if (opts.onError) opts.onError(err, snapshot());
          settleWaiters((w) => w.reject(err));
          return;
        }
        if (!live()) return;
        controller = null;
        pending.shift();
        pendingBytes -= item.blob.size;
        const text = result && typeof result.text === "string" ? result.text.trim() : "";
        if (text !== "") settledParts.push(text);
        settledCount++;
        preview(getSettledText());
      }
      if (live() && !paused && pending.length === 0) {
        const text = getSettledText();
        settleWaiters((w) => w.resolve({ text }));
      }
    } finally {
      if (gen === generation) pumping = false;
    }
  }

  function drainPromise(): Promise<UploadResult> {
    if (cancelled) return guarded(Promise.reject(cancelledError()));
    if (paused) return guarded(Promise.reject(lastError));
    if (pending.length === 0) return Promise.resolve({ text: getSettledText() });
    const promise = new Promise<UploadResult>((resolve, reject) => {
      waiters.push({ resolve, reject });
    });
    guarded(promise);
    void pump();
    return promise;
  }

  const queue: UploadQueue = {
    enqueue(item: UploadItem): EnqueueResult {
      if (saturated || cancelled) return { accepted: false, saturated };
      const size = item.blob.size;
      if (pending.length >= maxChunks || (pending.length > 0 && pendingBytes + size > maxBytes)) {
        markSaturated();
        return { accepted: false, saturated: true };
      }
      pending.push(item);
      pendingBytes += size;
      if (!pumping && !paused) void pump();
      if (pending.length >= maxChunks || pendingBytes >= maxBytes) markSaturated();
      return { accepted: true, saturated };
    },

    finish(): Promise<UploadResult> {
      sealed = true;
      return drainPromise();
    },

    retry(): Promise<UploadResult> {
      if (cancelled) return guarded(Promise.reject(cancelledError()));
      paused = false;
      lastError = null;
      sealed = true;
      return drainPromise();
    },

    keepSettled(): UploadResult {
      const text = getSettledText();
      abortInFlight();
      pending = [];
      pendingBytes = 0;
      lastError = null;
      paused = false;
      settledParts = [];
      settledCount = 0;
      settleWaiters((w) => w.reject(cancelledError()));
      return { text };
    },

    cancel(): void {
      abortInFlight();
      cancelled = true;
      pending = [];
      pendingBytes = 0;
      settledParts = [];
      settledCount = 0;
      lastError = null;
      settleWaiters((w) => w.reject(cancelledError()));
    },

    getSettledText,
    hasSettled: () => settledCount > 0 && getSettledText().length > 0,
    hasPending: () => pending.length > 0,
    isSaturated: () => saturated,
    isPaused: () => paused,
    isSealed: () => sealed,
    getLastError: () => lastError,
    snapshot,
  };
  return queue;
}
