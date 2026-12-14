import assert from "node:assert/strict";
import test from "node:test";

import {
  buildLockTraceDump,
  LOCK_TRACE_FILE_NAME,
  utf8ByteLength,
  type LockItem,
  type LockTraceDumpInput,
  type LockViewSnapshot,
} from "./lock-trace-dump.ts";

const BASE = Date.UTC(2026, 11, 11, 12, 0, 0);
const MIN = 60_000;

function makeInput(overrides: Partial<LockTraceDumpInput> = {}): LockTraceDumpInput {
  return {
    view: { hosts: [], active: [], queued: [], history: [] },
    filter: "all",
    q: "",
    from: BASE - 60 * MIN,
    to: BASE + 15 * MIN,
    follow: true,
    sel: "",
    now: BASE,
    match: () => true,
    hidden: () => false,
    ...overrides,
  };
}

test("window overlap matches renderer rules for active, queued, and history", () => {
  const view: LockViewSnapshot = {
    hosts: [{ id: "local", name: "local", domain: "local", status: "online", slots: [{ key: "default", lane: "default", capacity: 1 }] }],
    active: [
      { attempt_id: "act-in", host_id: "local", slot: "default", lane: "default", state: "running", started_at: BASE - 10 * MIN },
      { attempt_id: "act-after", host_id: "local", slot: "default", lane: "default", state: "running", started_at: BASE + 20 * MIN },
    ],
    queued: [
      { attempt_id: "q-always", host_id: "local", slot: "default", lane: "default", state: "queued", enqueued_at: BASE - 500 * MIN, queue_position: 1 },
    ],
    history: [
      { attempt_id: "hist-before", host_id: "local", slot: "default", lane: "default", outcome: "pass", started_at: BASE - 90 * MIN, finished_at: BASE - 60 * MIN },
      { attempt_id: "hist-overlap-left", host_id: "local", slot: "default", lane: "default", outcome: "pass", started_at: BASE - 70 * MIN, finished_at: BASE - 55 * MIN },
      { attempt_id: "hist-inside", host_id: "local", slot: "default", lane: "default", outcome: "fail", started_at: BASE - 30 * MIN, finished_at: BASE - 20 * MIN, exit_code: 2 },
      { attempt_id: "hist-after", host_id: "local", slot: "default", lane: "default", outcome: "pass", started_at: BASE + 15 * MIN, finished_at: BASE + 20 * MIN },
    ],
  };

  const out = buildLockTraceDump(makeInput({ view }));
  assert.equal(out.name, LOCK_TRACE_FILE_NAME);
  assert.equal(out.rows, 4);
  assert.equal(out.excluded, 0);
  assert.match(out.text, /attempt=`act-in`/);
  assert.doesNotMatch(out.text, /attempt=`act-after`/);
  assert.match(out.text, /attempt=`q-always`/);
  assert.doesNotMatch(out.text, /attempt=`hist-before`/);
  assert.match(out.text, /attempt=`hist-overlap-left`/);
  assert.match(out.text, /attempt=`hist-inside`/);
  assert.doesNotMatch(out.text, /attempt=`hist-after`/);

  // Active bars are not drawn when now < from (panned fully into the past).
  const past = buildLockTraceDump(makeInput({
    view,
    from: BASE - 120 * MIN,
    to: BASE - 50 * MIN,
    follow: false,
  }));
  assert.doesNotMatch(past.text, /attempt=`act-in`/);
  assert.match(past.text, /attempt=`q-always`/);
  assert.match(past.text, /attempt=`hist-before`/);
  assert.match(past.text, /attempt=`hist-overlap-left`/);
  assert.equal(past.rows, 3);
});

test("match exclusion omits dimmed rows and counts them in excluded", () => {
  const view: LockViewSnapshot = {
    hosts: [{ id: "local", name: "local", domain: "local", status: "online", slots: [{ key: "default", lane: "default", capacity: 1 }] }],
    active: [
      { attempt_id: "a1", host_id: "local", slot: "default", lane: "default", command: "go test ./a", started_at: BASE - 5 * MIN },
      { attempt_id: "a2", host_id: "local", slot: "default", lane: "default", command: "npm build", started_at: BASE - 4 * MIN },
    ],
    history: [
      { attempt_id: "h1", host_id: "local", slot: "default", lane: "default", outcome: "pass", command: "go test ./b", started_at: BASE - 20 * MIN, finished_at: BASE - 15 * MIN },
      { attempt_id: "h2", host_id: "local", slot: "default", lane: "default", outcome: "fail", command: "cargo check", started_at: BASE - 25 * MIN, finished_at: BASE - 22 * MIN },
      // Outside window: must not be counted in excluded.
      { attempt_id: "h-out", host_id: "local", slot: "default", lane: "default", outcome: "fail", command: "cargo old", started_at: BASE - 120 * MIN, finished_at: BASE - 100 * MIN },
    ],
  };

  const out = buildLockTraceDump(makeInput({
    view,
    filter: "all",
    q: "go test",
    match: (_kind, item) => (item.command || "").includes("go test"),
  }));

  assert.equal(out.rows, 2);
  assert.equal(out.excluded, 2);
  assert.match(out.text, /- visible_rows: 2 \(active: 1, queued: 0, history: 1\)/);
  assert.match(out.text, /- excluded_dimmed: 2/);
  assert.match(out.text, /attempt=`a1`/);
  assert.match(out.text, /attempt=`h1`/);
  assert.doesNotMatch(out.text, /attempt=`a2`/);
  assert.doesNotMatch(out.text, /attempt=`h2`/);
});

test("fold-hidden rows are excluded and not counted as dimmed", () => {
  const view: LockViewSnapshot = {
    hosts: [
      {
        id: "w5090",
        name: "w5090",
        domain: "remote",
        status: "connected",
        slots: [
          { key: "default#0", lane: "default", slot_index: 0, capacity: 2 },
          { key: "legacy#0", lane: "legacy", slot_index: 0, capacity: 1, retired: true },
        ],
      },
      {
        id: "oldbox",
        name: "oldbox",
        domain: "remote",
        status: "idle",
        retired: true,
        slots: [{ key: "default", lane: "default", capacity: 1, retired: true }],
      },
    ],
    history: [
      { attempt_id: "live-row", host_id: "w5090", slot: "default#0", lane: "default", outcome: "pass", started_at: BASE - 15 * MIN, finished_at: BASE - 10 * MIN },
      { attempt_id: "retired-slot-row", host_id: "w5090", slot: "legacy#0", lane: "legacy", outcome: "pass", started_at: BASE - 18 * MIN, finished_at: BASE - 12 * MIN },
      { attempt_id: "retired-host-row", host_id: "oldbox", slot: "default", lane: "default", outcome: "pass", started_at: BASE - 20 * MIN, finished_at: BASE - 14 * MIN },
    ],
  };

  const out = buildLockTraceDump(makeInput({
    view,
    hidden: (hostId, slotKey) => hostId === "oldbox" || (hostId === "w5090" && slotKey === "legacy#0"),
  }));

  assert.equal(out.rows, 1);
  assert.equal(out.excluded, 0);
  assert.match(out.text, /attempt=`live-row`/);
  assert.doesNotMatch(out.text, /attempt=`retired-slot-row`/);
  assert.doesNotMatch(out.text, /attempt=`retired-host-row`/);
});

test("deterministic ordering by host, lane, start/enqueue time, attempt id", () => {
  const view: LockViewSnapshot = {
    hosts: [
      { id: "h-b", name: "beta", domain: "remote", status: "connected", slots: [] },
      { id: "h-a", name: "alpha", domain: "remote", status: "connected", slots: [] },
    ],
    history: [
      { attempt_id: "z2", host_id: "h-b", lane: "default", slot: "default", outcome: "pass", started_at: BASE - 10 * MIN, finished_at: BASE - 5 * MIN },
      { attempt_id: "a2", host_id: "h-a", lane: "gpu", slot: "gpu", outcome: "pass", started_at: BASE - 10 * MIN, finished_at: BASE - 5 * MIN },
      { attempt_id: "a1-b", host_id: "h-a", lane: "default", slot: "default", outcome: "pass", started_at: BASE - 20 * MIN, finished_at: BASE - 15 * MIN },
      { attempt_id: "a1-a", host_id: "h-a", lane: "default", slot: "default", outcome: "pass", started_at: BASE - 20 * MIN, finished_at: BASE - 15 * MIN },
      { attempt_id: "a1-early", host_id: "h-a", lane: "default", slot: "default", outcome: "pass", started_at: BASE - 30 * MIN, finished_at: BASE - 25 * MIN },
    ],
  };

  const out1 = buildLockTraceDump(makeInput({ view }));
  const out2 = buildLockTraceDump(makeInput({ view: { ...view, history: [...(view.history ?? [])].reverse() } }));
  assert.equal(out1.text, out2.text);

  const ids = [...out1.text.matchAll(/attempt=`([^`]+)`/g)].map((m) => m[1]);
  assert.deepEqual(ids, ["a1-early", "a1-a", "a1-b", "a2", "z2"]);
});

test("fallback notice, requested_lane, elastic base_capacity/capacity, and tier render accurately", () => {
  const view: LockViewSnapshot = {
    hosts: [
      {
        id: "w5090",
        name: "w5090",
        domain: "remote",
        status: "connected",
        slots: [
          { key: "default#0", lane: "default", slot_index: 0, base_capacity: 4, capacity: 6 },
          { key: "default#4", lane: "default", slot_index: 4, base_capacity: 4, capacity: 6 },
        ],
      },
    ],
    active: [
      {
        attempt_id: "fb-1",
        host_id: "w5090",
        slot: "default#4",
        lane: "default",
        requested_lane: "heavy",
        lane_fallback: true,
        tier: "elastic",
        state: "running",
        enqueued_at: BASE - 6 * MIN,
        started_at: BASE - 5 * MIN,
        command: "go test -race ./...",
        cwd: "/srv/work",
        owner: "sess-abc",
        exec_id: "exec-1",
      },
    ],
  };

  const out = buildLockTraceDump(makeInput({ view, sel: "fb-1" }));
  assert.equal(out.rows, 1);
  assert.match(out.text, /lane `default`: capacity=6, base_capacity=4 \(elastic\)/);
  assert.match(out.text, /lane=`default` \| requested_lane=`heavy` \(not in lane profile; default fallback\)/);
  assert.match(out.text, /tier=elastic/);
  assert.match(out.text, /wait=1m/);
  assert.match(out.text, /run=5m/);
  assert.match(out.text, /owner=`sess-abc`/);
  assert.match(out.text, /exec_id=`exec-1`/);
  assert.match(out.text, /- selected: `fb-1`/);
});

test("declared fallback lanes retain capacity while out-of-range history follows the retired fold", () => {
  const view: LockViewSnapshot = {
    hosts: [{
      id: "w5090", name: "w5090", domain: "remote", status: "connected",
      slots: [
        ...Array.from({ length: 6 }, (_, i) => ({
          key: `default#${i}`, lane: "default", slot_index: i, capacity: 6, base_capacity: 2,
        })),
        { key: "solo", lane: "solo", capacity: 1 },
        { key: "solo#1", lane: "solo", slot_index: 1, capacity: 1, retired: true },
      ],
    }],
    active: [{
      attempt_id: "fallback", host_id: "w5090", slot: "default#0", lane: "default",
      requested_lane: "heavy", lane_fallback: true, started_at: BASE - MIN,
    }],
    history: [{
      attempt_id: "out-of-range", host_id: "w5090", slot: "solo#1", lane: "solo",
      outcome: "pass", started_at: BASE - 10 * MIN, finished_at: BASE - 5 * MIN,
    }],
  };
  const collapsed = buildLockTraceDump(makeInput({
    view, hidden: (host, slot) => host === "w5090" && slot === "solo#1",
  }));
  assert.equal(collapsed.rows, 1);
  assert.equal(collapsed.excluded, 0);
  assert.match(collapsed.text, /attempt=`fallback`/);
  assert.match(collapsed.text, /lane=`default` \| requested_lane=`heavy` \(not in lane profile; default fallback\)/);
  assert.doesNotMatch(collapsed.text, /attempt=`out-of-range`/);
  assert.match(collapsed.text, /lane `default`: capacity=6, base_capacity=2 \(elastic\)/);
  assert.match(collapsed.text, /lane `solo`: capacity=1, retired_slots=1/);

  const expanded = buildLockTraceDump(makeInput({ view }));
  assert.equal(expanded.rows, 2);
  assert.equal(expanded.excluded, 0);
  assert.match(expanded.text, /attempt=`out-of-range`/);
  assert.match(expanded.text, /lane `solo`: capacity=1, retired_slots=1/);
});

test("zero visible rows returns rows === 0", () => {
  const view: LockViewSnapshot = {
    hosts: [{ id: "local", name: "local", domain: "local", status: "idle", slots: [{ key: "default", lane: "default", capacity: 1 }] }],
    history: [
      { attempt_id: "old", host_id: "local", slot: "default", lane: "default", outcome: "pass", started_at: BASE - 200 * MIN, finished_at: BASE - 190 * MIN },
    ],
  };

  const out = buildLockTraceDump(makeInput({ view }));
  assert.equal(out.rows, 0);
  assert.equal(out.excluded, 0);
  assert.equal(out.truncated, 0);
  assert.match(out.text, /- visible_rows: 0/);
});

test("truncates oldest history rows first when output exceeds maxBytes", () => {
  const history: LockItem[] = [];
  for (let i = 0; i < 30; i++) {
    history.push({
      attempt_id: `h-${String(i).padStart(2, "0")}`,
      host_id: "local",
      slot: "default",
      lane: "default",
      outcome: "pass",
      started_at: BASE - (50 - i) * MIN,
      finished_at: BASE - (49 - i) * MIN,
      command: `echo ${"x".repeat(120)} #${i}`,
    });
  }
  const view: LockViewSnapshot = {
    hosts: [{ id: "local", name: "local", domain: "local", status: "online", slots: [{ key: "default", lane: "default", capacity: 1 }] }],
    history,
  };

  const cap = 2000;
  const out = buildLockTraceDump(makeInput({ view, maxBytes: cap }));
  assert.equal(out.rows, 30);
  assert.ok(out.truncated > 0, "expected oldest history rows to be dropped");
  assert.ok(utf8ByteLength(out.text) <= cap, `expected <= ${cap} bytes, got ${utf8ByteLength(out.text)}`);
  assert.match(out.text, /truncated_history_rows:/);
  // Newest row survives while oldest row was dropped.
  assert.match(out.text, /attempt=`h-29`/);
  assert.doesNotMatch(out.text, /attempt=`h-00`/);
});

test("large history renders only the newest bounded suffix once", () => {
  let reads = 0;
  const history: LockItem[] = Array.from({ length: 2000 }, (_, i) => ({
    attempt_id: `large-${i}`,
    host_id: i % 2 ? "alpha" : "beta",
    started_at: BASE - 3000 + i,
    finished_at: BASE - 2999 + i,
    get command() {
      reads++;
      return "界".repeat(5461) + "x";
    },
  }));
  const maxBytes = 64 * 1024;
  const out = buildLockTraceDump(makeInput({ view: { history }, maxBytes }));
  const ids = [...out.text.matchAll(/attempt=`large-(\d+)`/g)].map(m => Number(m[1]));
  assert.ok(utf8ByteLength(out.text) <= maxBytes);
  assert.ok(out.truncated > 0);
  assert.equal(out.rows, history.length);
  assert.equal(out.truncated, history.length - ids.length);
  assert.ok(reads <= ids.length + 1, `rendered ${reads} blocks for ${ids.length} kept rows`);
  const newest = Array.from({ length: ids.length }, (_, i) => history.length - ids.length + i);
  assert.deepEqual([...ids].sort((a, b) => a - b), newest);
  assert.deepEqual(ids, [...newest.filter(i => i % 2), ...newest.filter(i => !(i % 2))]);
  assert.ok(out.text.includes(`- truncated_history_rows: ${out.truncated} `));
  assert.ok(out.text.includes(`## History (${ids.length} shown, ${out.truncated} oldest omitted)`));
});

test("exact-fit output stays byte-identical and compact fallback stays bounded", () => {
  const view: LockViewSnapshot = {
    active: [{ attempt_id: "live", host_id: "local", command: "active command", started_at: BASE - MIN }],
    queued: [{ attempt_id: "waiting", host_id: "local", command: "queued command" }],
    history: [{ attempt_id: "fit", host_id: "local", started_at: BASE - MIN, command: "hello 界" }],
  };
  const original = buildLockTraceDump(makeInput({ view }));
  const exact = buildLockTraceDump(makeInput({ view, maxBytes: utf8ByteLength(original.text) }));
  assert.equal(exact.text, original.text);
  assert.equal(exact.truncated, 0);

  let reads = 0;
  const active: LockItem = {
    attempt_id: "active", host_id: "local", started_at: BASE - MIN,
    get command() { reads++; return "😀".repeat(16000); },
  };
  for (const maxBytes of [1, 32, 512]) {
    reads = 0;
    const out = buildLockTraceDump(makeInput({ view: { active: [active] }, maxBytes }));
    assert.ok(utf8ByteLength(out.text) <= maxBytes);
    assert.ok(reads <= 2);
    assert.equal(out.truncated, 0);
    assert.equal(out.rows, 1);
  }
});

function timingLineForAttempt(text: string, attemptId: string): string {
  const lines = text.split("\n");
  const idx = lines.findIndex((line) => line.includes(`attempt=\`${attemptId}\``));
  assert.notEqual(idx, -1, `missing row for ${attemptId}`);
  const next = lines[idx + 1] ?? "";
  assert.match(next, /^\s+- timing: /, `expected timing line after ${attemptId}, got ${JSON.stringify(next)}`);
  return next;
}

test("unacquired history renders wait from enqueue to finish and omits zero run", () => {
  const view: LockViewSnapshot = {
    hosts: [{ id: "local", name: "local", domain: "local", status: "online", slots: [{ key: "default", lane: "default", capacity: 1 }] }],
    history: [
      {
        attempt_id: "cancel-absent-started",
        host_id: "local",
        slot: "default",
        lane: "default",
        outcome: "cancelled",
        enqueued_at: BASE - 5 * MIN,
        finished_at: BASE - 2 * MIN,
        duration_ms: 0,
      },
      {
        attempt_id: "cancel-zero-started",
        host_id: "local",
        slot: "default",
        lane: "default",
        outcome: "cancelled",
        enqueued_at: BASE - 4 * MIN,
        started_at: 0,
        finished_at: BASE - 3 * MIN,
      },
      {
        attempt_id: "cancel-zero-wait",
        host_id: "local",
        slot: "default",
        lane: "default",
        outcome: "cancelled",
        enqueued_at: BASE - 6 * MIN,
        started_at: 0,
        finished_at: BASE - 6 * MIN,
        duration_ms: 0,
      },
      {
        attempt_id: "cancel-no-enqueue",
        host_id: "local",
        slot: "default",
        lane: "default",
        outcome: "cancelled",
        started_at: 0,
        finished_at: BASE - MIN,
        duration_ms: 0,
      },
    ],
  };

  const out = buildLockTraceDump(makeInput({ view }));
  assert.equal(out.rows, 4);

  const absentLine = timingLineForAttempt(out.text, "cancel-absent-started");
  assert.match(absentLine, /enqueued=/);
  assert.match(absentLine, /finished=/);
  assert.match(absentLine, /\bwait=3m\b/);
  assert.doesNotMatch(absentLine, /\bstarted=/);
  assert.doesNotMatch(absentLine, /\brun=/);

  const zeroLine = timingLineForAttempt(out.text, "cancel-zero-started");
  assert.match(zeroLine, /enqueued=/);
  assert.match(zeroLine, /finished=/);
  assert.match(zeroLine, /\bwait=1m\b/);
  assert.doesNotMatch(zeroLine, /\bstarted=/);
  assert.doesNotMatch(zeroLine, /\brun=/);

  const zeroWaitLine = timingLineForAttempt(out.text, "cancel-zero-wait");
  assert.match(zeroWaitLine, /\bwait=0ms\b/);
  assert.doesNotMatch(zeroWaitLine, /\bstarted=/);
  assert.doesNotMatch(zeroWaitLine, /\brun=/);

  const noEnqueueLine = timingLineForAttempt(out.text, "cancel-no-enqueue");
  assert.match(noEnqueueLine, /finished=/);
  assert.doesNotMatch(noEnqueueLine, /\bwait=/);
  assert.doesNotMatch(noEnqueueLine, /\bstarted=/);
  assert.doesNotMatch(noEnqueueLine, /\brun=/);
});

test("history timing handles reversed clocks, zero-duration started runs, and positive fallback durations", () => {
  const view: LockViewSnapshot = {
    hosts: [{ id: "local", name: "local", domain: "local", status: "online", slots: [{ key: "default", lane: "default", capacity: 1 }] }],
    history: [
      {
        attempt_id: "reversed-unacquired",
        host_id: "local",
        slot: "default",
        lane: "default",
        outcome: "cancelled",
        enqueued_at: BASE - 2 * MIN,
        started_at: 0,
        finished_at: BASE - 5 * MIN,
        duration_ms: 0,
      },
      {
        attempt_id: "reversed-started",
        host_id: "local",
        slot: "default",
        lane: "default",
        outcome: "pass",
        enqueued_at: BASE - 2 * MIN,
        started_at: BASE - 5 * MIN,
        finished_at: BASE - MIN,
        duration_ms: 4 * MIN,
      },
      {
        attempt_id: "started-zero-dur-explicit",
        host_id: "local",
        slot: "default",
        lane: "default",
        outcome: "pass",
        enqueued_at: BASE - 10 * MIN,
        started_at: BASE - 8 * MIN,
        finished_at: BASE - 8 * MIN,
        duration_ms: 0,
      },
      {
        attempt_id: "started-zero-dur-computed",
        host_id: "local",
        slot: "default",
        lane: "default",
        outcome: "pass",
        enqueued_at: BASE - 12 * MIN,
        started_at: BASE - 11 * MIN,
        finished_at: BASE - 11 * MIN,
      },
      {
        attempt_id: "positive-fallback-dur",
        host_id: "local",
        slot: "default",
        lane: "default",
        outcome: "pass",
        enqueued_at: BASE - 20 * MIN,
        started_at: 0,
        finished_at: BASE - 17 * MIN,
        duration_ms: 250,
      },
    ],
  };

  const out = buildLockTraceDump(makeInput({ view }));
  assert.equal(out.rows, 5);

  const revUnacq = timingLineForAttempt(out.text, "reversed-unacquired");
  assert.match(revUnacq, /enqueued=/);
  assert.match(revUnacq, /finished=/);
  assert.doesNotMatch(revUnacq, /\bwait=/);
  assert.doesNotMatch(revUnacq, /\bstarted=/);
  assert.doesNotMatch(revUnacq, /\brun=/);

  const revStarted = timingLineForAttempt(out.text, "reversed-started");
  assert.match(revStarted, /started=/);
  assert.match(revStarted, /\brun=4m\b/);
  assert.doesNotMatch(revStarted, /\bwait=/);

  const zeroExplicit = timingLineForAttempt(out.text, "started-zero-dur-explicit");
  assert.match(zeroExplicit, /started=/);
  assert.match(zeroExplicit, /\bwait=2m\b/);
  assert.match(zeroExplicit, /\brun=0ms\b/);

  const zeroComputed = timingLineForAttempt(out.text, "started-zero-dur-computed");
  assert.match(zeroComputed, /started=/);
  assert.match(zeroComputed, /\bwait=1m\b/);
  assert.match(zeroComputed, /\brun=0ms\b/);

  const posFallback = timingLineForAttempt(out.text, "positive-fallback-dur");
  assert.match(posFallback, /\bwait=3m\b/);
  assert.match(posFallback, /\brun=250ms\b/);
  assert.doesNotMatch(posFallback, /\bstarted=/);
});
