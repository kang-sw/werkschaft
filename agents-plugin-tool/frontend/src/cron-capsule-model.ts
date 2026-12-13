// Pure state and text for the composer's scheduled-jobs (ws/cron) capsule,
// shipped to the classic dashboard as window.WsCronCapsuleModel. The adapter
// (dashboard-cron.js) owns the fetches, DOM, timers and catalog lookups; this
// module owns the job shape, the ETA/schedule text, the list order and the
// fetch/delete state machine whose generation guard drops every response a
// session switch made stale.

/** One schedule as GET /s/<reply-id>/cron lists it. */
export interface CronJob {
  id: string;
  name?: string;
  expr?: string;
  tz?: string;
  at?: string;
  once?: boolean;
  next_at?: string;
  last_at?: string;
  created_at?: string;
  prompt?: string;
  pending?: boolean;
  dropped?: number;
}

/** A catalog lookup: the key's string, with "{0}" replaced by arg. */
export type Translate = (key: string, arg?: string) => string;

/** Duration unit suffixes; `d` and `h` are followed by a space when paired. */
export interface DurationUnits {
  s: string;
  m: string;
  h: string;
  d: string;
}

const UNITS_KO: DurationUnits = { s: "초", m: "분", h: "시간", d: "일" };
const UNITS_EN: DurationUnits = { s: "s", m: "m", h: "h", d: "d" };

/** The unit suffixes for a document language: Korean for ko*, else English. */
export function durationUnits(lang: string): DurationUnits {
  return /^ko/i.test(lang) ? UNITS_KO : UNITS_EN;
}

/**
 * A time as epoch milliseconds: an RFC 3339 string, or a number of seconds
 * (below 1e12) or milliseconds. 0 when absent or unparsable.
 */
export function parseTime(v: unknown): number {
  if (typeof v === "number" && v > 0 && Number.isFinite(v)) return v < 1e12 ? v * 1000 : v;
  if (typeof v === "string" && v) {
    const t = Date.parse(v);
    return Number.isNaN(t) ? 0 : t;
  }
  return 0;
}

/** The job's next fire: next_at, else a one-shot's at; 0 when none. */
export function nextFire(job: CronJob): number {
  return parseTime(job.next_at) || parseTime(job.at);
}

/** A non-negative duration in whole seconds, minutes, hours or days+hours. */
export function formatDuration(ms: number, units: DurationUnits): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return s + units.s;
  const m = Math.floor(s / 60);
  if (m < 60) return m + units.m;
  const h = Math.floor(m / 60);
  const d = Math.floor(h / 24);
  if (d > 0) return d + units.d + " " + (h % 24) + units.h;
  return h + units.h + " " + (m % 60) + units.m;
}

/** "due now" once the next fire passed, "in <duration>" before; "" when none. */
export function etaText(job: CronJob, now: number, t: Translate, units: DurationUnits): string {
  const at = nextFire(job);
  if (!at) return "";
  const ms = at - now;
  return ms <= 0 ? t("js.cron.due") : t("js.cron.in", formatDuration(ms, units));
}

function pad(n: number): string {
  return n < 10 ? "0" + n : String(n);
}

/** Local "HH:MM" on now's day, else "M/D HH:MM". */
export function clockText(at: number, now: number): string {
  const d = new Date(at);
  const hm = pad(d.getHours()) + ":" + pad(d.getMinutes());
  return d.toDateString() === new Date(now).toDateString() ? hm : (d.getMonth() + 1) + "/" + d.getDate() + " " + hm;
}

/** A one-shot's "once · <clock>", else the expression and its zone. */
export function scheduleText(job: CronJob, now: number, t: Translate): string {
  if (job.once) {
    const at = parseTime(job.at) || parseTime(job.next_at);
    return t("js.cron.once") + (at ? " · " + clockText(at, now) : "");
  }
  return String(job.expr || "") + (job.tz ? " · " + job.tz : "");
}

/** A sorted copy: soonest next fire first, jobs with none last, then by id. */
export function sortJobs(jobs: readonly CronJob[]): CronJob[] {
  const keyed = jobs.map(job => ({ job, next: nextFire(job) || Infinity }));
  keyed.sort((a, b) => (a.next === b.next ? (a.job.id < b.job.id ? -1 : a.job.id > b.job.id ? 1 : 0) : a.next < b.next ? -1 : 1));
  return keyed.map(k => k.job);
}

/** The well-formed jobs of a list body: objects with a non-empty string id. */
export function normalizeJobs(raw: unknown): CronJob[] {
  if (!Array.isArray(raw)) return [];
  return raw.filter((j): j is CronJob => !!j && typeof j === "object" && typeof (j as { id?: unknown }).id === "string" && !!(j as { id: string }).id);
}

/** How a list fetch ended, as the adapter classifies the response. */
export type FetchOutcome =
  | { kind: "denied" }
  | { kind: "error" }
  | { kind: "ok"; body: unknown };

/** How a delete ended: ok with the response body, or failed with its HTTP status (0: network). */
export type DeleteOutcome = { ok: true; body: unknown } | { ok: false; status: number };

export interface FetchResult {
  /** The response belongs to an earlier session; nothing changed. */
  stale: boolean;
  /** A refresh was requested while the fetch ran: fetch again now. */
  refetch: boolean;
}

export type DeleteResult = "stale" | "failed" | "deleted";

/** Map a fetch's HTTP status to a denial: the capsule hides for good on these. */
export function deniedStatus(status: number): boolean {
  return status === 401 || status === 403 || status === 404 || status === 405;
}

export interface CronCapsuleState {
  /** The capsule serves this session (hosted lead, routes reachable). */
  readonly on: boolean;
  readonly jobs: readonly CronJob[];
  /** The revision the last list carried; "" before one. */
  readonly rev: string;
  /** Bumped by reset; every in-flight request carries the value it started under. */
  readonly gen: number;
  readonly fetching: boolean;
  readonly dirty: boolean;
  readonly loaded: boolean;
  setEnabled(on: boolean): void;
  /** Start a list fetch: its token, or null when off or one is in flight. */
  beginFetch(): number | null;
  finishFetch(token: number, outcome: FetchOutcome): FetchResult;
  /** A change is known: true when the caller should fetch now, false when queued or off. */
  refresh(): boolean;
  /** The stream's cron event: true when rev differs from the list's (an empty rev always differs). */
  wake(rev: unknown): boolean;
  isBusy(id: string): boolean;
  /** Start deleting id: its token, or null when id is empty or already being deleted. */
  beginDelete(id: string): number | null;
  finishDelete(token: number, id: string, outcome: DeleteOutcome): DeleteResult;
  /** A session switch: forget the jobs, revision and in-flight work. */
  reset(): void;
}

export function createState(): CronCapsuleState {
  let on = false;
  let jobs: CronJob[] = [];
  let rev = "";
  let gen = 0;
  let fetching = false;
  let dirty = false;
  let loaded = false;
  let busy = new Set<string>();
  return {
    get on() { return on; },
    get jobs() { return jobs; },
    get rev() { return rev; },
    get gen() { return gen; },
    get fetching() { return fetching; },
    get dirty() { return dirty; },
    get loaded() { return loaded; },
    setEnabled(next) { on = next; },
    beginFetch() {
      if (!on || fetching) return null;
      fetching = true;
      dirty = false;
      return gen;
    },
    finishFetch(token, outcome) {
      if (token !== gen) return { stale: true, refetch: false };
      fetching = false;
      if (outcome.kind === "denied") {
        on = false;
      } else if (outcome.kind === "ok") {
        const body = outcome.body as { jobs?: unknown; rev?: unknown } | null;
        if (body && Array.isArray(body.jobs)) {
          jobs = normalizeJobs(body.jobs);
          rev = typeof body.rev === "string" ? body.rev : "";
          loaded = true;
        }
      }
      return { stale: false, refetch: dirty && on };
    },
    refresh() {
      if (!on) return false;
      if (fetching) {
        dirty = true;
        return false;
      }
      return true;
    },
    wake(next) {
      if (!on) return false;
      return !(typeof next === "string" && next !== "" && next === rev);
    },
    isBusy(id) { return busy.has(id); },
    beginDelete(id) {
      if (!id || busy.has(id)) return null;
      busy.add(id);
      return gen;
    },
    finishDelete(token, id, outcome) {
      if (token !== gen) return "stale";
      busy.delete(id);
      if (!outcome.ok) return "failed";
      jobs = jobs.filter(j => j.id !== id);
      const body = outcome.body as { rev?: unknown } | null;
      if (body && typeof body.rev === "string") rev = body.rev;
      return "deleted";
    },
    reset() {
      gen++;
      fetching = false;
      dirty = false;
      loaded = false;
      jobs = [];
      rev = "";
      busy = new Set();
    },
  };
}
