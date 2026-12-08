import assert from "node:assert/strict";
import { test } from "node:test";
import {
  badge,
  buildRows,
  filterCounts,
  markRead,
  parseHistory,
  relativeTime,
  retentionHint,
  rowSignature,
  triggerLabel,
  withoutArmed,
  type HistoryPayload,
} from "./alert-history-model.ts";

const t = (key: string, ...args: string[]): string => (args.length ? key + "(" + args.join(",") + ")" : key);

function payload(): HistoryPayload {
  const p = parseHistory({
    rev: 7,
    entries: [
      { alert_id: "a3", kind: "call_user", urgency: "alarm", reply_id: "r1", session_label: "Lead", worktree: "wt", branch: "main", topic: "plan", title: "Look", message: "hello", created_at: "2026-12-07T10:00:00Z", session_available: true },
      { alert_id: "a2", kind: "alarm_fired", urgency: "normal", reply_id: "r2", title: "", condition: "ci green", alarm_id: "x", created_at: "2026-12-07T09:00:00Z", read_at: "2026-12-07T09:30:00Z", session_available: false },
      { alert_id: "a1", kind: "alarm_cancelled", urgency: "normal", reply_id: "r2", session_label: "Worker", title: "Worker", condition: "deploy", reason: "session_closed", created_at: "2026-12-07T08:00:00Z", session_available: false },
    ],
    total_unread: 2,
    alarm_unread: 1,
    armed: [{ id: "al9", reply_id: "r1", condition: "tests pass", created_at: "2026-12-07T09:30:00Z", session_label: "Lead", worktree: "wt", branch: "", session_available: true }],
    max_entries: 200,
    retention_days: 30,
  });
  assert.ok(p);
  return p;
}

test("parseHistory rejects non-objects and tolerates missing fields", () => {
  assert.equal(parseHistory(null), null);
  assert.equal(parseHistory({ entries: "x" }), null);
  const p = parseHistory({ entries: [{ alert_id: "z", kind: "future_kind", read_at: "" }, { kind: "call_user" }], armed: [{ id: "only" }] });
  assert.ok(p);
  assert.equal(p.entries.length, 1);
  assert.equal(p.entries[0]?.kind, "call_user");
  assert.equal(p.entries[0]?.urgency, "normal");
  assert.equal(p.total_unread, 1);
  assert.equal(p.alarm_unread, 0);
  assert.deepEqual(p.armed, []);
  assert.equal(p.max_entries, 200);
  assert.equal(p.retention_days, 30);
});

test("badge accent follows alarm unread, then normal unread, then none", () => {
  const p = payload();
  assert.deepEqual(badge(p), { state: "alarm", count: 2, text: "2", armed: 1 });
  const normalOnly = markRead(p, "a3", "2026-12-07T11:00:00Z");
  assert.equal(badge(normalOnly).state, "normal");
  assert.equal(badge(normalOnly).count, 1);
  const none = markRead(p, null, "2026-12-07T11:00:00Z");
  assert.deepEqual(badge(none), { state: "none", count: 0, text: "", armed: 1 });
  assert.equal(badge({ ...p, total_unread: 140 }).text, "99+");
  assert.equal(badge(null).state, "none");
});

test("markRead is a no-op when nothing changes and recounts otherwise", () => {
  const p = payload();
  assert.equal(markRead(p, "a2", "now"), p);
  const r = markRead(p, "a1", "2026-12-07T11:00:00Z");
  assert.equal(r.total_unread, 1);
  assert.equal(r.alarm_unread, 1);
});

test("withoutArmed removes one armed alarm by reply and id", () => {
  const p = payload();
  assert.equal(withoutArmed(p, "r2", "al9"), p);
  assert.equal(withoutArmed(p, "r1", "al9").armed.length, 0);
});

test("filter counts and rows: armed alarms list under all and scheduled only", () => {
  const p = payload();
  assert.deepEqual(filterCounts(p), { all: 4, unread: 2, alarm: 1, scheduled: 3 });
  assert.deepEqual(filterCounts(null), { all: 0, unread: 0, alarm: 0, scheduled: 0 });
  assert.deepEqual(buildRows(p, "all", t).map((r) => r.key), ["e:a3", "a:r1:al9", "e:a2", "e:a1"]);
  assert.deepEqual(buildRows(p, "unread", t).map((r) => r.key), ["e:a3", "e:a1"]);
  assert.deepEqual(buildRows(p, "alarm", t).map((r) => r.key), ["e:a3"]);
  assert.deepEqual(buildRows(p, "scheduled", t).map((r) => r.key), ["a:r1:al9", "e:a2", "e:a1"]);
  assert.deepEqual(buildRows(null, "all", t), []);
});

test("row model labels, titles and tones", () => {
  const rows = new Map(buildRows(payload(), "all", t).map((r) => [r.key, r]));
  const call = rows.get("e:a3");
  assert.equal(call?.tone, "alarm");
  assert.equal(call?.title, "Look");
  assert.equal(call?.label, "js.alerthist.kind.urgent");
  assert.equal(call?.place, "wt / main");
  assert.equal(call?.unread, true);
  const fired = rows.get("e:a2");
  assert.equal(fired?.tone, "fired");
  assert.equal(fired?.title, "js.alerthist.title.alarm_fired");
  assert.equal(fired?.session, "r2");
  assert.equal(fired?.unread, false);
  const cancelled = rows.get("e:a1");
  assert.equal(cancelled?.tone, "cancelled");
  assert.equal(cancelled?.title, "js.alerthist.title.alarm_cancelled");
  assert.equal(cancelled?.label, "js.alerthist.kind.cancelled_session");
  const armed = rows.get("a:r1:al9");
  assert.equal(armed?.type, "armed");
  assert.equal(armed?.title, "js.alerthist.title.armed");
  assert.equal(armed?.condition, "tests pass");
  assert.equal(armed?.place, "wt");
  assert.equal(armed?.unread, false);
});

test("cancellation reason labels", () => {
  const base = { alert_id: "c", kind: "alarm_cancelled", created_at: "2026-12-07T08:00:00Z" };
  const label = (reason?: string): string | undefined =>
    buildRows(parseHistory({ entries: [{ ...base, reason }] }), "all", t)[0]?.label;
  assert.equal(label("user"), "js.alerthist.kind.cancelled_user");
  assert.equal(label(undefined), "js.alerthist.kind.cancelled");
});

test("relative time buckets", () => {
  const at = Date.parse("2026-12-07T10:00:00Z");
  const iso = "2026-12-07T10:00:00Z";
  assert.equal(relativeTime(iso, at + 30_000, t), "js.alerthist.time.now");
  assert.equal(relativeTime(iso, at - 5_000, t), "js.alerthist.time.now");
  assert.equal(relativeTime(iso, at + 5 * 60_000, t), "js.alerthist.time.min(5)");
  assert.equal(relativeTime(iso, at + 3 * 3_600_000, t), "js.alerthist.time.hour(3)");
  assert.equal(relativeTime(iso, at + 50 * 3_600_000, t), "js.alerthist.time.day(2)");
  assert.equal(relativeTime("nope", at, t), "");
});

test("trigger label and retention hint", () => {
  const p = payload();
  assert.equal(triggerLabel(null, t), "js.alerthist.title");
  assert.equal(
    triggerLabel(p, t),
    "js.alerthist.title · js.alerthist.trigger.unread(2) · js.alerthist.trigger.urgent(1) · js.alerthist.trigger.armed(1)",
  );
  assert.equal(retentionHint(p, t), "js.alerthist.retention(200,30)");
  assert.equal(retentionHint(null, t), "js.alerthist.retention(200,30)");
});

test("row signature changes with rendered content only", () => {
  const [row] = buildRows(payload(), "all", t);
  assert.ok(row);
  const sig = rowSignature(row, "1m");
  assert.equal(rowSignature({ ...row }, "1m"), sig);
  assert.notEqual(rowSignature(row, "2m"), sig);
  assert.notEqual(rowSignature({ ...row, unread: false }, "1m"), sig);
  assert.notEqual(rowSignature({ ...row, sessionAvailable: false }, "1m"), sig);
});

test("command status and availability survive history parsing and invalidate row patches", () => {
 const p=parseHistory({entries:[{alert_id:"cmd",command:{label:"Run",line:"true",status:"pending",available:true}}]})!;
 const row=buildRows(p,"all",t)[0]!;
 assert.equal(row.command?.line,"true");
 const signature=rowSignature(row,"");
 assert.notEqual(rowSignature({...row,command:{...row.command!,available:false}},""),signature);
 assert.notEqual(rowSignature({...row,command:{...row.command!,status:"running",exec_id:"job"}},""),signature);
});
