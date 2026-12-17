// Typed bridge to the per-document read/write frame scheduler.
//
// Every document that runs dashboard or whiteboard scripts installs exactly
// one scheduler (the classic-script layout-phase fragment) and publishes it as
// `window.wsLayoutScheduler`. In each animation frame the scheduler runs every
// queued read job, then every queued write job: Read -> Compute -> Write.
// Read jobs only read layout and compute; they never touch DOM, style, or
// attributes. Write jobs only apply; they never read layout geometry. Work a
// write job queues runs on the next frame.
//
// TypeScript modules schedule through `LayoutScheduler` instead of calling
// `requestAnimationFrame` or reading geometry from raw listeners. Pure logic
// takes a `LayoutScheduler` parameter so tests pass a fake and never touch
// browser globals.

/** Identity of one coalescable unit of layout work. */
export interface LayoutJob {
  /** Owner that cancels the job on teardown (`cancelOwner`). Non-empty. */
  readonly owner: string;
  /** Coalescing key within the owner: one pending job per owner/key/phase. */
  readonly key: string;
  /**
   * Optional monotonic generation for this owner/key. A job whose generation
   * is lower than the newest one accepted for the same owner/key is stale and
   * is rejected (`queued: false`); a newer one replaces the pending job.
   */
  readonly gen?: number;
  /**
   * Opt-in ordering hint for a pure scroll-position correction queued through
   * `writePhase`. When `true`, the job runs at the start of the primary write
   * batch, FIFO among scroll-only jobs and after the frame's reads; ordinary
   * writes stay FIFO after them. It does not add a phase, does not prioritize
   * trailing post-write work, and writes queued from writes still run next
   * frame. Ignored by `readPhase`. A same-intent replacement keeps its queued
   * position; a changed-intent replacement moves to the tail of its destination
   * FIFO group (or defers to the next primary batch if the old step is already
   * draining).
   */
  readonly scrollOnly?: boolean;
}

/** Handle for a queued job. */
export interface LayoutTicket {
  /** False when the scheduler rejected the job as stale or cancelled. */
  readonly queued: boolean;
  /** Drop the job if it has not run yet. Safe to call more than once. */
  cancel(): void;
}

/** Scheduler phase currently executing in this document. */
export type LayoutPhase = "read" | "write" | "";

/**
 * The scheduler as TypeScript modules see it. Method names are part of the
 * static source contract: `readPhase` / `writePhase` callbacks are checked
 * for phase purity like `wsReadPhase` / `wsWritePhase`.
 */
export interface LayoutScheduler {
  /** Queue `fn` in the read phase of the next (or current draining) frame. */
  readPhase(fn: () => void, job: LayoutJob): LayoutTicket;
  /** Queue `fn` in the write phase that follows this frame's reads. */
  writePhase(fn: () => void, job: LayoutJob): LayoutTicket;
  /** Drop every pending job of `owner` and reject its older generations. */
  cancelOwner(owner: string): void;
  /** Phase currently running, or "" between flushes. */
  phase(): LayoutPhase;
}

/**
 * Shape of the classic-script singleton published as
 * `window.wsLayoutScheduler`. `job` is optional there because legacy classic
 * callers queue anonymous, uncoalesced steps.
 */
export interface WsLayoutSchedulerGlobal {
  readonly version: number;
  readPhase(fn: () => void, job?: LayoutJob): LayoutTicket;
  writePhase(fn: () => void, job?: LayoutJob): LayoutTicket;
  cancelOwner(owner: string): void;
  phase(): LayoutPhase;
  flush(timed?: boolean): void;
}

type SchedulerHost = { wsLayoutScheduler?: WsLayoutSchedulerGlobal | null } | null | undefined;

/**
 * The scheduler installed in `win`'s document, or null when that document has
 * none (cross-origin, torn down, or not a dashboard/whiteboard document).
 * Callers treat null as "no layout work here", never as "run immediately".
 */
export function layoutSchedulerFor(win: SchedulerHost | Window): LayoutScheduler | null {
  let raw: WsLayoutSchedulerGlobal | null | undefined;
  try {
    raw = (win as SchedulerHost)?.wsLayoutScheduler;
  } catch {
    return null; // cross-origin window access throws
  }
  if (!raw || typeof raw.readPhase !== "function" || typeof raw.writePhase !== "function") return null;
  const g = raw;
  return {
    readPhase: (fn, job) => g.readPhase(fn, job),
    writePhase: (fn, job) => g.writePhase(fn, job),
    cancelOwner: owner => g.cancelOwner(owner),
    phase: () => g.phase(),
  };
}
