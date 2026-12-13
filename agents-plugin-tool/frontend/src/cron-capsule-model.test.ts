import assert from "node:assert/strict";
import test from "node:test";
import {
  clockText, createState, deniedStatus, durationUnits, etaText, formatDuration, nextFire,
  normalizeJobs, parseTime, scheduleText, sortJobs,
} from "./cron-capsule-model.ts";
import type { CronJob, Translate } from "./cron-capsule-model.ts";

// Echoes the key and its argument so every assertion names the catalog key used.
const t: Translate = (key, arg) => (arg === undefined ? key : key + "(" + arg + ")");
const EN = durationUnits("en");
const KO = durationUnits("ko-KR");
// A fixed local noon keeps "same day" checks independent of the host zone.
const NOW = new Date(2026, 5, 15, 12, 0, 0).getTime();

test("parseTime accepts RFC 3339, seconds and milliseconds, and rejects the rest", () => {
  assert.equal(parseTime("2026-06-15T03:00:00Z"), Date.UTC(2026, 5, 15, 3));
  assert.equal(parseTime(1_800_000_000), 1_800_000_000_000, "seconds below 1e12 scale to ms");
  assert.equal(parseTime(1_800_000_000_000), 1_800_000_000_000);
  for (const bad of [undefined, null, "", "not a time", 0, -5, Number.NaN, Number.POSITIVE_INFINITY, {}]) {
    assert.equal(parseTime(bad), 0, String(bad));
  }
});

test("nextFire prefers next_at and falls back to a one-shot's at", () => {
  assert.equal(nextFire({ id: "a", next_at: "2026-06-15T03:00:00Z", at: "2027-01-01T00:00:00Z" }), Date.UTC(2026, 5, 15, 3));
  assert.equal(nextFire({ id: "a", at: "2027-01-01T00:00:00Z" }), Date.UTC(2027, 0, 1));
  assert.equal(nextFire({ id: "a" }), 0);
});

test("formatDuration picks the largest unit pair and never goes negative", () => {
  assert.equal(formatDuration(-5000, EN), "0s");
  assert.equal(formatDuration(59_400, EN), "59s");
  assert.equal(formatDuration(59_600, EN), "1m", "rounds to the nearest second first");
  assert.equal(formatDuration(59 * 60_000, EN), "59m");
  assert.equal(formatDuration(3 * 3_600_000 + 7 * 60_000, EN), "3h 7m");
  assert.equal(formatDuration(26 * 3_600_000 + 59 * 60_000, EN), "1d 2h");
  assert.equal(formatDuration(26 * 3_600_000, KO), "1일 2시간");
  assert.equal(formatDuration(90_000, KO), "1분");
  assert.equal(durationUnits("fr"), EN, "other locales keep the English suffixes");
});

test("etaText says due once the fire passed and counts down before it", () => {
  const job: CronJob = { id: "a", next_at: new Date(NOW + 90 * 60_000).toISOString() };
  assert.equal(etaText(job, NOW, t, EN), "js.cron.in(1h 30m)");
  assert.equal(etaText(job, NOW + 90 * 60_000, t, EN), "js.cron.due");
  assert.equal(etaText(job, NOW + 91 * 60_000, t, EN), "js.cron.due");
  assert.equal(etaText({ id: "none" }, NOW, t, EN), "");
});

test("clockText shows the time today and the date otherwise", () => {
  assert.equal(clockText(new Date(2026, 5, 15, 9, 5).getTime(), NOW), "09:05");
  assert.equal(clockText(new Date(2026, 5, 16, 0, 0).getTime(), NOW), "6/16 00:00");
});

test("scheduleText renders one-shots with their time and recurring jobs with expr and zone", () => {
  const at = new Date(2026, 5, 15, 18, 30).toISOString();
  assert.equal(scheduleText({ id: "a", once: true, at }, NOW, t), "js.cron.once · 18:30");
  assert.equal(scheduleText({ id: "a", once: true, next_at: at }, NOW, t), "js.cron.once · 18:30");
  assert.equal(scheduleText({ id: "a", once: true }, NOW, t), "js.cron.once");
  assert.equal(scheduleText({ id: "a", expr: "@hourly", tz: "Asia/Seoul" }, NOW, t), "@hourly · Asia/Seoul");
  assert.equal(scheduleText({ id: "a", expr: "0 9 * * 1" }, NOW, t), "0 9 * * 1");
  assert.equal(scheduleText({ id: "a" }, NOW, t), "");
});

test("sortJobs orders soonest first, unscheduled last, ties by id, without mutating", () => {
  const soon = new Date(NOW + 60_000).toISOString();
  const later = new Date(NOW + 3_600_000).toISOString();
  const input: CronJob[] = [
    { id: "z-none" }, { id: "b", next_at: later }, { id: "a-none" }, { id: "c", next_at: soon }, { id: "a", next_at: later },
  ];
  const before = input.map(j => j.id);
  assert.deepEqual(sortJobs(input).map(j => j.id), ["c", "a", "b", "a-none", "z-none"]);
  assert.deepEqual(input.map(j => j.id), before);
});

test("normalizeJobs keeps objects with a non-empty string id", () => {
  assert.deepEqual(normalizeJobs([{ id: "a" }, null, { id: "" }, { id: 5 }, "x", { name: "no id" }, { id: "b" }]).map(j => j.id), ["a", "b"]);
  assert.deepEqual(normalizeJobs({ id: "a" }), []);
});

test("deniedStatus hides the capsule on auth and missing-route answers only", () => {
  for (const s of [401, 403, 404, 405]) assert.equal(deniedStatus(s), true, String(s));
  for (const s of [200, 500, 503, 0]) assert.equal(deniedStatus(s), false, String(s));
});

test("fetch state: single flight, a refresh while in flight refetches once", () => {
  const s = createState();
  assert.equal(s.beginFetch(), null, "off: no fetch");
  assert.equal(s.refresh(), false);
  s.setEnabled(true);
  const tok = s.beginFetch();
  assert.equal(tok, 0);
  assert.equal(s.beginFetch(), null, "one fetch at a time");
  assert.equal(s.refresh(), false, "queued behind the running fetch");
  assert.equal(s.dirty, true);
  const r = s.finishFetch(tok!, { kind: "ok", body: { rev: "7", jobs: [{ id: "a" }, { bad: 1 }] } });
  assert.deepEqual(r, { stale: false, refetch: true });
  assert.deepEqual(s.jobs.map(j => j.id), ["a"]);
  assert.equal(s.rev, "7");
  assert.equal(s.loaded, true);
  const again = s.beginFetch();
  assert.equal(s.dirty, false, "a new fetch consumes the queued refresh");
  assert.deepEqual(s.finishFetch(again!, { kind: "error" }), { stale: false, refetch: false });
  assert.deepEqual(s.jobs.map(j => j.id), ["a"], "an error keeps the last list");
  assert.equal(s.refresh(), true, "idle: the caller fetches now");
});

test("fetch state: a malformed ok body changes nothing, a denial turns the capsule off", () => {
  const s = createState();
  s.setEnabled(true);
  s.finishFetch(s.beginFetch()!, { kind: "ok", body: { rev: "3", jobs: "nope" } });
  assert.equal(s.loaded, false);
  assert.equal(s.rev, "");
  const tok = s.beginFetch()!;
  s.refresh();
  assert.deepEqual(s.finishFetch(tok, { kind: "denied" }), { stale: false, refetch: false }, "no refetch once off");
  assert.equal(s.on, false);
  assert.equal(s.wake("9"), false);
});

test("wake refreshes on a different or empty revision only", () => {
  const s = createState();
  s.setEnabled(true);
  s.finishFetch(s.beginFetch()!, { kind: "ok", body: { rev: "4", jobs: [] } });
  assert.equal(s.wake("4"), false);
  assert.equal(s.wake("5"), true);
  assert.equal(s.wake(""), true);
  assert.equal(s.wake(undefined), true);
});

test("reset drops late fetch and delete answers from the previous session", () => {
  const s = createState();
  s.setEnabled(true);
  s.finishFetch(s.beginFetch()!, { kind: "ok", body: { rev: "2", jobs: [{ id: "a" }, { id: "b" }] } });
  const oldFetch = s.beginFetch()!;
  const oldDelete = s.beginDelete("a")!;
  s.reset();
  assert.equal(s.gen, 1);
  assert.deepEqual(s.jobs, []);
  assert.equal(s.rev, "");
  assert.equal(s.loaded, false);
  assert.equal(s.fetching, false);
  assert.equal(s.isBusy("a"), false);
  const fresh = s.beginFetch();
  assert.equal(fresh, 1, "the new session can fetch at once");
  assert.deepEqual(s.finishFetch(oldFetch, { kind: "ok", body: { rev: "9", jobs: [{ id: "leak" }] } }), { stale: true, refetch: false });
  assert.equal(s.finishDelete(oldDelete, "a", { ok: true, body: { rev: "10" } }), "stale");
  assert.deepEqual(s.jobs, []);
  assert.equal(s.rev, "");
  assert.equal(s.fetching, true, "the stale answer does not end the new fetch");
});

test("delete state: busy guard, success drops the job and takes the revision, failure clears busy", () => {
  const s = createState();
  s.setEnabled(true);
  s.finishFetch(s.beginFetch()!, { kind: "ok", body: { rev: "2", jobs: [{ id: "a" }, { id: "b" }] } });
  assert.equal(s.beginDelete(""), null);
  const tok = s.beginDelete("a")!;
  assert.equal(s.isBusy("a"), true);
  assert.equal(s.beginDelete("a"), null, "one delete per job");
  assert.equal(s.finishDelete(tok, "a", { ok: true, body: { ok: true, rev: "3" } }), "deleted");
  assert.deepEqual(s.jobs.map(j => j.id), ["b"]);
  assert.equal(s.rev, "3");
  const bad = s.beginDelete("b")!;
  assert.equal(s.finishDelete(bad, "b", { ok: false, status: 404 }), "failed");
  assert.equal(s.isBusy("b"), false);
  assert.deepEqual(s.jobs.map(j => j.id), ["b"], "a failed delete keeps the row until the refresh");
  const noRev = s.beginDelete("b")!;
  assert.equal(s.finishDelete(noRev, "b", { ok: true, body: null }), "deleted");
  assert.equal(s.rev, "3", "a body without a revision keeps the last one");
});
