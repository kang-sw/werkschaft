import assert from "node:assert/strict";
import test from "node:test";
import { createModel, RelativeAgeSchedule, nextRelativeAgeDeadline } from "./exec-hud-model.ts";
import type { Changes, ExecHudModel, Job, Placements } from "./exec-hud-model.ts";
import { OrderIndex } from "./lib/exec-hud-order.ts";

// Sync-completion and peek mechanics are agent-job concerns, so these run on the
// subtree scope (the owner scope admits user jobs only).
function row(id: string, started_at = 1000, patch: Partial<Job> = {}): Job {
  return { id, started_at, origin: "agent", state: "running", written: 0, ...patch };
}
function apply(m: ExecHudModel, upserts: Job[], removed: string[] = [], can_control = true) {
  const body: Changes = { cursor: m.cursor + "x", reset: !m.cursor, upserts, removed, can_control,
    self_running: 0, descendant_running: 0, total_running: 0, total_finished: 0 };
  const u = m.applyList(m.issueList(), 200, body);
  assert.equal(u.accepted, true);
  return u;
}
function drop(nodes: string[], ids: readonly string[]): void {
  for (const id of ids) { const at = nodes.indexOf(id); if (at >= 0) nodes.splice(at, 1); }
}
function replay(nodes: string[], plan: Placements): void {
  drop(nodes, plan.drop);
  const pending = new Set(plan.place.map(p => p.id));
  for (const { id, before } of plan.place) {
    pending.delete(id);
    assert.ok(before === null || !pending.has(before), "changed successor must be placed first");
    drop(nodes, [id]);
    const at = before === null ? nodes.length : nodes.indexOf(before);
    assert.ok(at >= 0, `successor ${before} must already be mounted for ${id}`);
    nodes.splice(at, 0, id);
  }
}
function planned(m: ExecHudModel, ids: string[], order: "list" | "peek", selected = ""): Placements {
  // Catch full-history sorting even if a new implementation forgets cost.sorts.
  const sort = Array.prototype.sort;
  Array.prototype.sort = function () { throw new Error("placement sorted an array"); };
  try { return m.placements(ids, order, selected); } finally { Array.prototype.sort = sort; }
}

test("batch exits place mounted successors first regardless of input order", () => {
  for (const changed of [["b", "c"], ["c", "b"]]) {
    const m = createModel({ scope: "subtree" }), jobs = [row("a", 4), row("b", 3), row("c", 2), row("d", 1)];
    apply(m, jobs);
    const nodes = m.keys();
    assert.deepEqual(nodes, ["a", "b", "c", "d"]);
    apply(m, jobs.filter(j => changed.includes(j.id)).map(j => ({ ...j, state: "exited", exit_code: 0, ended_at: 9 })));
    const plan = planned(m, changed, "list");
    assert.deepEqual(plan.place, [{ id: "c", before: null }, { id: "b", before: "c" }]);
    replay(nodes, plan);
    assert.deepEqual(nodes, ["a", "d", "b", "c"]);
    // The adapter's divider is then placed before b, independently of rows.
    assert.equal(m.neighbor("d", 1), "b");
  }
});

test("peek selected sync completion anchors adjacent updates and its own insertion", () => {
  const m = createModel({ scope: "subtree" }), jobs = [row("d", 1), row("c", 2), row("b", 3), row("a", 4)];
  apply(m, jobs);
  const nodes = m.peekJobs("c").map(j => j.id);
  const u = apply(m, [{ ...jobs[1]!, state: "exited", exit_code: 0, ended_at: 5 }]);
  replay(nodes, planned(m, u.changed, "peek", "c"));
  assert.deepEqual(nodes, ["d", "c", "b", "a"]);
  assert.deepEqual(m.keys("peek"), ["d", "b", "a"]);
  apply(m, [{ ...jobs[0]!, written: 1 }]);
  assert.deepEqual(planned(m, ["d"], "peek", "c").place, [{ id: "d", before: "c" }]);
  replay(nodes, planned(m, ["d"], "peek", "c"));
  assert.deepEqual(nodes, ["d", "c", "b", "a"]);
  drop(nodes, ["c"]);
  replay(nodes, planned(m, ["c"], "peek", "c"));
  assert.deepEqual(nodes, m.peekJobs("c").map(j => j.id));
  // Dismissal has the same selected exception; switching selection drops it.
  m.dismiss("c");
  assert.deepEqual(planned(m, ["c", "missing", "c"], "peek").drop, ["c", "missing"]);
  replay(nodes, planned(m, ["c", "a"], "peek", "a"));
  assert.deepEqual(nodes, ["d", "b", "a"]);
});

test("selected exception merges exact ID ties, either end and an empty peek index", () => {
  for (const id of ["a", "b", "z"]) {
    const m = createModel({ scope: "subtree" });
    apply(m, [row("aa"), row("c"), row(id, 1000, { state: "exited", exit_code: 0, ended_at: 2000 })]);
    const nodes: string[] = [];
    replay(nodes, planned(m, ["aa", id, "c"], "peek", id));
    assert.deepEqual(nodes, m.peekJobs(id).map(j => j.id));
    replay(nodes, planned(m, ["aa", "c"], "peek", id));
    assert.deepEqual(nodes, m.peekJobs(id).map(j => j.id));
  }
  const m = createModel({ scope: "subtree" });
  apply(m, [row("solo", 1, { state: "exited", exit_code: 0, ended_at: 2 })]);
  assert.deepEqual(planned(m, ["absent", "solo"], "peek", "solo"), {
    drop: ["absent"], place: [{ id: "solo", before: null }],
  });
});

test("control-only updates, inserts, deletes and same-batch reused keys", () => {
  const m = createModel({ scope: "subtree" });
  apply(m, [row("a", 3), row("b", 2), row("c", 1)]);
  const nodes = m.keys();
  const control = apply(m, [], [], false);
  assert.equal(m.canControl, false);
  assert.deepEqual(control.changed, []);
  assert.deepEqual(planned(m, control.changed, "list"), { drop: [], place: [] });
  const u = apply(m, [row("b", 0), row("d", 4)], ["b", "c"]);
  assert.deepEqual(u.removed, ["b", "c"]);
  drop(nodes, u.removed);
  replay(nodes, planned(m, [...u.changed, ...u.removed], "list"));
  assert.deepEqual(nodes, ["d", "a", "b"]);
  apply(m, [], ["b"]);
  const plan = planned(m, ["b", "no-such-id", "b"], "list");
  assert.deepEqual(plan, { drop: ["b", "no-such-id"], place: [] });
  replay(nodes, plan);
  assert.deepEqual(nodes, ["d", "a"]);
});

function oracle(jobs: Map<string, Job>, dismissed: Set<string>, order: "list" | "peek", selected: string): string[] {
  // The subtree scope admits agent rows only; user rows never enter it.
  const rows = [...jobs.values()].filter(j => j.origin === "agent" && (order === "list" || j.id === selected ||
    (!dismissed.has(j.id) && (j.state === "running" || j.exit_code !== 0 || j.async))));
  rows.sort((a, b) => {
    if (order === "peek") return (a.started_at ?? 0) - (b.started_at ?? 0) || (a.id < b.id ? -1 : 1);
    const endedA = a.state !== "running", endedB = b.state !== "running";
    return Number(endedA) - Number(endedB) ||
      (endedB ? b.ended_at ?? 0 : b.started_at ?? 0) - (endedA ? a.ended_at ?? 0 : a.started_at ?? 0) ||
      (a.id < b.id ? -1 : 1);
  });
  return rows.map(j => j.id);
}

test("deterministic varied delta replay agrees with full list and selected peek", t => {
  const m = createModel({ scope: "subtree", now: () => 100_000 }), jobs = new Map<string, Job>(), dismissed = new Set<string>();
  const list: string[] = [], peek: string[] = [];
  let random = 4281, selected = "", maxVisits = 0, maxIndexVisits = 0;
  function rand(n: number): number { random = (Math.imul(random, 1664525) + 1013904223) >>> 0; return random % n; }
  for (let step = 0; step < 600; step++) {
    const rows: Job[] = [], removed: string[] = [], touched: string[] = [];
    const previous = selected;
    for (let k = 0; k < 1 + rand(6); k++) {
      const id = "j" + rand(48), old = jobs.get(id), op = rand(5);
      if (op === 0 || !old) {
        if (old) removed.push(id);
        dismissed.delete(id);
        const j = row(id, rand(8), { async: rand(3) === 0, origin: rand(4) === 0 ? "user" : "agent" });
        jobs.set(id, j); rows.push(j);
      } else if (op === 1) { removed.push(id); jobs.delete(id); dismissed.delete(id); }
      else if (op === 2) {
        const j = { ...old, state: "exited", ended_at: 2000 + rand(5), exit_code: rand(3) === 0 ? 1 : 0 };
        jobs.set(id, j); rows.push(j);
      } else if (op === 3) {
        const j = { ...old, started_at: rand(8), written: (old.written ?? 0) + 1 };
        jobs.set(id, j); rows.push(j);
      } else touched.push(id);
    }
    // The wire applies removals before upserts. Collapse this batch to its final
    // independent reference state, including delete+recreate under one ID.
    const upserts = [...new Set(rows.map(j => j.id))].flatMap(id => jobs.has(id) ? [jobs.get(id)!] : []);
    m.stats(true);
    const u = apply(m, upserts, [...new Set(removed)]);
    for (const id of touched) if (jobs.has(id)) {
      const value = !dismissed.has(id);
      if (value) dismissed.add(id); else dismissed.delete(id);
      m.dismiss(id, value);
    }
    if (step % 4 === 0) selected = "j" + rand(48);
    drop(list, u.removed); drop(peek, u.removed);
    const ids = [...u.changed, ...touched, previous, selected, ...u.removed].reverse();
    replay(list, planned(m, ids, "list"));
    replay(peek, planned(m, ids, "peek", selected));
    const cost = m.stats(); maxVisits = Math.max(maxVisits, cost.visits); maxIndexVisits = Math.max(maxIndexVisits, cost.indexVisits);
    assert.equal(cost.sorts, 0);
    assert.deepEqual(list, oracle(jobs, dismissed, "list", selected), `list step ${step}`);
    assert.deepEqual(peek, oracle(jobs, dismissed, "peek", selected), `peek step ${step}`);
    assert.deepEqual(peek, m.peekJobs(selected).map(j => j.id));
  }
  t.diagnostic(`600 varied batches: max visits=${maxVisits}, indexVisits=${maxIndexVisits}, sorts=0`);
});

test("4104-row iterative chains and sparse churn stay bounded without history sorts", t => {
  const m = createModel({ scope: "subtree", now: () => 500_000 });
  const jobs = Array.from({ length: 4104 }, (_, i) => row("j" + String(i).padStart(4, "0"), i,
    i < 4096 ? { state: "exited", exit_code: 0, ended_at: 100_000 - i, async: true } : {}));
  const selected = jobs[2048]!;
  selected.async = false;
  apply(m, jobs);
  const nodes: string[] = [], peek: string[] = [];
  const ids = jobs.map(j => j.id).reverse();
  replay(nodes, planned(m, ids, "list"));
  replay(peek, planned(m, ids, "peek", selected.id));
  assert.deepEqual(nodes, m.keys()); assert.deepEqual(peek, m.peekJobs(selected.id).map(j => j.id));
  let maxVisits = 0, maxIndexVisits = 0;
  for (let i = 0; i < 200; i++) {
    const old = jobs[(i * 197) % jobs.length]!;
    const j = { ...old, started_at: (old.started_at ?? 0) + i, written: i + 1,
      ...(old.ended_at ? { ended_at: old.ended_at + i } : {}) };
    m.stats(true);
    const u = apply(m, [j]);
    replay(nodes, planned(m, u.changed, "list"));
    replay(peek, planned(m, u.changed, "peek", selected.id));
    const cost = m.stats();
    maxVisits = Math.max(maxVisits, cost.visits); maxIndexVisits = Math.max(maxIndexVisits, cost.indexVisits);
    assert.ok(cost.visits <= 4, JSON.stringify(cost));
    assert.ok(cost.indexVisits < 240, JSON.stringify(cost));
    assert.equal(cost.sorts, 0);
  }
  assert.deepEqual(nodes, m.keys()); assert.deepEqual(peek, m.peekJobs(selected.id).map(j => j.id));
  // A 4104-member changed successor chain cannot use recursive placement.
  assert.equal(planned(m, peek, "peek", selected.id).place.length, 4104);
  t.diagnostic(`4104 rows, 200 sparse updates: max visits=${maxVisits}, indexVisits=${maxIndexVisits}, sorts=0`);
});

test("OrderIndex upper bounds use group, time and exact ID ties without wrapping", () => {
  const cost = { visits: 0, indexVisits: 0, sorts: 0 }, index = new OrderIndex(cost);
  for (const id of ["a", "c", "e"]) index.set({ id, group: 0, time: 10, attention: 0, failures: 0, warnings: 0, live: 0, ticking: 0 });
  assert.equal(index.upperBound({ id: "b", group: 0, time: 10 }), "c");
  assert.equal(index.upperBound({ id: "c", group: 0, time: 10 }), "e");
  assert.equal(index.upperBound({ id: "z", group: -1, time: 10 }), "a");
  assert.equal(index.upperBound({ id: "", group: 1, time: 0 }), undefined);
  assert.equal(index.successor("e"), undefined);
  assert.equal(index.successor("missing"), undefined);
});

const SECOND = 1000, MINUTE = 60 * SECOND, HOUR = 60 * MINUTE, DAY = 24 * HOUR, YEAR = 365 * DAY;
function label(age: number): string {
  const s = Math.max(0, Math.floor(age / SECOND));
  if (s < 60) return "now";
  if (s < 3600) return Math.floor(s / 60) + "m";
  if (s < 86400) return Math.floor(s / 3600) + "h";
  const d = Math.floor(s / 86400);
  if (d < 30) return d + "d";
  if (d < 365) return Math.floor(d / 30) + "mo";
  return Math.floor(d / 365) + "y";
}

test("relative ages follow every relAgo boundary including the 360..365-day month", () => {
  const since = 123_456;
  const cases = [
    [-10 * SECOND, MINUTE], [0, MINUTE], [SECOND, MINUTE], [59 * SECOND, MINUTE],
    [MINUTE - 1, MINUTE], [MINUTE, 2 * MINUTE], [HOUR - 1, HOUR], [HOUR, 2 * HOUR],
    [DAY - 1, DAY], [DAY, 2 * DAY], [29 * DAY, 30 * DAY], [30 * DAY, 60 * DAY],
    [359 * DAY, 360 * DAY], [360 * DAY, YEAR], [364 * DAY, YEAR],
    [YEAR - 1, YEAR], [YEAR, 2 * YEAR], [2 * YEAR - 1, 2 * YEAR], [2 * YEAR, 3 * YEAR],
  ];
  for (const [age, next] of cases) assert.equal(nextRelativeAgeDeadline(since, since + age!), since + next!);
  const boundaries = [
    ...Array.from({ length: 60 }, (_, i) => (i + 1) * MINUTE),
    ...Array.from({ length: 24 }, (_, i) => (i + 1) * HOUR),
    ...Array.from({ length: 30 }, (_, i) => (i + 1) * DAY),
    ...Array.from({ length: 12 }, (_, i) => (i + 1) * 30 * DAY),
    YEAR, 2 * YEAR, 3 * YEAR,
  ];
  for (const age of boundaries) {
    assert.equal(nextRelativeAgeDeadline(since, since + age - 1), since + age);
    assert.ok(nextRelativeAgeDeadline(since, since + age) > since + age);
    const ages = new RelativeAgeSchedule();
    ages.set("boundary", since, since + age - 1);
    assert.deepEqual(ages.advance(since + age - 1), []);
    assert.deepEqual(ages.advance(since + age), ["boundary"]);
    assert.deepEqual(ages.advance(since + age), []);
  }
  // Independent formatter comparison at both sides of every computed boundary.
  for (let age = -MINUTE; age < 3 * YEAR; age += 71_111_123) {
    const deadline = nextRelativeAgeDeadline(since, since + age);
    assert.ok(deadline > since + age);
    assert.equal(label(age), label(deadline - since - 1));
    assert.notEqual(label(age), label(deadline - since));
  }
});

test("keyed age timers re-key, delete, coalesce catchup and release on clear", () => {
  const ages = new RelativeAgeSchedule();
  assert.equal(ages.nextDeadline(), 0);
  ages.set("a", 1000, 1000); ages.set("b", 1000, 1000);
  assert.equal(ages.nextDeadline(), 61_000);
  ages.set("a", 2000, 2000);
  assert.equal(ages.size, 2);
  assert.deepEqual(ages.advance(60_999), []);
  assert.deepEqual(ages.advance(61_000), ["b"]);
  assert.deepEqual(ages.advance(61_000), []);
  ages.delete("a");
  assert.equal(ages.nextDeadline(), 121_000);
  assert.deepEqual(ages.advance(4 * YEAR), ["b"]);
  assert.equal(ages.nextDeadline(), 1000 + 4 * YEAR);
  ages.set("b", 9000, 9000);
  assert.equal(ages.nextDeadline(), 69_000);
  ages.set("b", NaN, 9000);
  assert.equal(ages.size, 0); assert.equal(ages.nextDeadline(), 0);
  ages.set("a", 0, 0); ages.clear();
  assert.equal(ages.size, 0); assert.equal(ages.stats().pending, 0);
  assert.deepEqual(ages.advance(10 * YEAR), []);
});

test("age schedule retains one record per key under churn and sparse due work", t => {
  const ages = new RelativeAgeSchedule(), now = 10 * YEAR;
  for (let i = 0; i < 4104; i++) ages.set("old" + i, now - YEAR, now);
  ages.set("hot", now - MINUTE + 1, now);
  ages.stats(true);
  for (let i = 0; i < 20_000; i++) {
    ages.set("churn", now + i, now + i); ages.delete("churn");
    ages.set("hot", now - MINUTE + 1, now);
  }
  assert.equal(ages.size, 4105); assert.equal(ages.stats().pending, 4105);
  ages.stats(true);
  assert.deepEqual(ages.advance(now + 1), ["hot"]);
  const cost = ages.stats();
  assert.ok(cost.indexVisits < 110, JSON.stringify(cost));
  assert.equal(cost.visits, 1); assert.equal(cost.sorts, 0);
  t.diagnostic(`20000 re-key/delete cycles: size=${cost.size}, pending=${cost.pending}; sparse due indexVisits=${cost.indexVisits}, sorts=0`);
  ages.clear(); assert.equal(ages.stats().pending, 0); assert.equal(ages.size, 0);
});
