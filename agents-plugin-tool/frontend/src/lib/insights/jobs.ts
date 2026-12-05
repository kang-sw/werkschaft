// Polling one generation job (GET /api/insights/jobs/{id}). The poll is
// bounded and event-shaped: one timer at a time, none while the document is
// hidden (it resumes on the next visible), and it ends for good on done,
// failed, or after its answer budget (POLL_MAX for a static report,
// LLM_POLL_MAX for an LLM one, whose single call may take the daemon's whole
// worst-case estimate plus its one-minute margin). Timers and fetch are injected so tests drive it
// without a clock.

import type { Job } from "./types.ts";

export const POLL_MAX = 120;
export const LLM_POLL_MAX = 420;
const FAST_TRIES = 5;
const FAST_MS = 400;
const SLOW_MS = 1000;

export type PollStep =
  | { kind: "done"; reportId: string }
  | { kind: "failed"; reason: string }
  | { kind: "timeout" }
  | { kind: "pause" }
  | { kind: "wait"; delay: number };

// pollDelay: static reports finish in well under a second, so the first few
// polls are quick; a slower generation settles to one poll a second.
export function pollDelay(tries: number): number {
  return tries < FAST_TRIES ? FAST_MS : SLOW_MS;
}

// nextPoll decides what follows an answer. job is null when the daemon no
// longer knows the id (a restart drops RAM-only jobs): that is a failure.
export function nextPoll(job: Job | null, tries: number, visible: boolean, max = POLL_MAX): PollStep {
  if (job === null) return { kind: "failed", reason: "" };
  if (job.status === "done" && job.report_id) return { kind: "done", reportId: job.report_id };
  if (job.status === "failed" || job.status === "done") return { kind: "failed", reason: job.reason ?? "" };
  if (tries >= max) return { kind: "timeout" };
  if (!visible) return { kind: "pause" };
  return { kind: "wait", delay: pollDelay(tries) };
}

export interface PollDeps {
  // fetchJob answers the job, null for 404, and throws on a network error.
  fetchJob(id: string): Promise<Job | null>;
  setTimer(fn: () => void, ms: number): number;
  clearTimer(id: number): void;
  visible(): boolean;
}

export type PollEnd = Extract<PollStep, { kind: "done" | "failed" | "timeout" }>;

export interface Poller {
  resume(): void; // call on visibilitychange to visible
  stop(): void;
  readonly active: boolean;
}

export function startPoll(id: string, deps: PollDeps, onEnd: (end: PollEnd) => void, max = POLL_MAX): Poller {
  let tries = 0;
  let timer = 0;
  let paused = false;
  let stopped = false;
  let inflight = false;

  const schedule = (delay: number): void => {
    if (!deps.visible()) {
      paused = true;
      return;
    }
    timer = deps.setTimer(() => {
      timer = 0;
      void tick();
    }, delay);
  };

  const tick = async (): Promise<void> => {
    if (stopped) return;
    if (!deps.visible()) {
      paused = true;
      return;
    }
    inflight = true;
    let job: Job | null;
    try {
      job = await deps.fetchJob(id);
    } catch {
      // A dropped request counts as a try and polls again.
      inflight = false;
      if (stopped) return;
      tries++;
      if (tries >= max) finish({ kind: "timeout" });
      else schedule(pollDelay(tries));
      return;
    }
    inflight = false;
    if (stopped) return;
    tries++;
    const step = nextPoll(job, tries, deps.visible(), max);
    if (step.kind === "wait") schedule(step.delay);
    else if (step.kind === "pause") paused = true;
    else finish(step);
  };

  const finish = (end: PollEnd): void => {
    stopped = true;
    onEnd(end);
  };

  schedule(pollDelay(0));

  return {
    resume(): void {
      if (stopped || !paused || inflight || timer) return;
      paused = false;
      void tick();
    },
    stop(): void {
      stopped = true;
      if (timer) deps.clearTimer(timer);
      timer = 0;
    },
    get active(): boolean {
      return !stopped;
    },
  };
}
