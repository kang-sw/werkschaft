import assert from "node:assert/strict";
import test from "node:test";
import { attention as attentionOf, createModel, displayState } from "./exec-hud-model.ts";
import type { Changes, ExecHudModel, Job, Scope } from "./exec-hud-model.ts";
import { groupJobs, nextCrossingMs } from "./hud-exec-badges.ts";

const NOW = 1_000_000_000;
const ids = (jobs: readonly Job[]) => jobs.map(j => j.id);
// Each scope admits one origin: the owner strip holds user jobs, the subtree agent jobs.
const originOf = (scope: Scope) => scope === "owner" ? "user" : "agent";
function row(id: string, patch: Partial<Job> = {}): Job {
  return { id, state: "running", origin: "agent", async: true, started_at: NOW - 90_000,
    owner_id: "lead", owner_depth: 0, written: 0, ...patch };
}
function totals(jobs: readonly Job[]) {
  const live = jobs.filter(j => j.state === "running");
  const self = live.filter(j => !(j.owner_depth! > 0)).length;
  return { self_running: self, descendant_running: live.length - self,
    total_running: live.length, total_finished: jobs.length - live.length };
}
function delta(cursor: string, upserts: Job[] = [], patch: Partial<Changes> = {}): Changes {
  return { cursor, reset: false, upserts, removed: [], can_control: true, ...totals(upserts), ...patch };
}
function seed(scope: Scope, jobs: Job[], now: () => number = () => NOW) {
  const m = createModel({ scope, now });
  assert.equal(m.applyList(m.issueList(), 200, delta("seed", jobs, { reset: true })).accepted, true);
  return m;
}
function push(m: ExecHudModel, jobs: Job[], patch: Partial<Changes> = {}) {
  return m.applyList(m.issueList(), 200, delta(m.cursor + "x", jobs, patch));
}

// Deliberately simple full-scan oracle: no production eligibility or ordering helpers.
function reference(rows: readonly Job[], scope: Scope, now: number, dismissed: Set<string>, stopping: Set<string>) {
  const all = rows.filter(j => j.origin === originOf(scope));
  const attention = (j: Job) => j.state === "lost" || j.state === "failed" || j.state === "timed_out" ||
    (j.state === "exited" && (j.exit_code !== 0 || j.signal != null)) ||
    (j.state === "running" && stopping.has(j.id)) ||
    (j.state === "stopped" && j.stopped_by_user && j.origin !== "user" && ["failed", "closed"].includes(j.stop_notice ?? ""));
  const eligible = all.filter(j => !dismissed.has(j.id) &&
    (j.state === "running" || attention(j) || j.origin === "user" || j.async));
  const tie = (a: Job, b: Job) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  const list = [...all].sort((a, b) => Number(a.state !== "running") - Number(b.state !== "running") ||
    (b.state === "running" ? b.started_at! - a.started_at! : (b.ended_at ?? 0) - (a.ended_at ?? 0)) || tie(a, b));
  const peek = [...eligible].sort((a, b) => a.started_at! - b.started_at! || tie(a, b));
  // Running first (oldest start first), then ended attention (newest end
  // first); a normal end leaves the strip at once, so there is no quiet history.
  const visible = eligible.filter(j => j.state === "running" || attention(j));
  const rank = (j: Job) => j.state === "running" ? 0 : 1;
  const strip = visible.sort((a, b) => rank(a) - rank(b) ||
    (rank(a) === 0 ? a.started_at! - b.started_at! : (b.ended_at ?? 0) - (a.ended_at ?? 0)) || tie(a, b));
  const quiet: Job[] = [];
  return { all, list, peek, strip, quiet, attention };
}

const baseRow = row;
for (const scope of ["owner", "subtree"] as const) {
  const row = (id: string, patch: Partial<Job> = {}): Job => baseRow(id, { origin: originOf(scope), ...patch });
  test(`${scope}: independent cursor URLs, scope counts and depth/control-only projection`, () => {
    const owner = createModel({ scope: "owner" }), tree = createModel({ scope: "subtree" });
    for (const m of [owner, tree]) {
      const token = m.issueList();
      assert.equal(m.listURL("a/b", token), "/s/a%2Fb/exec/" + (m.scope === "subtree" ? "bg/" : "") + "changes");
      m.applyList(token, 200, delta(m.scope + " /?", [], { reset: true }));
    }
    const untouched = scope === "owner" ? tree : owner;
    const m = scope === "owner" ? owner : tree;
    const otherCursor = untouched.cursor;
    const jobs = [row("self"), row("child", { owner_depth: 2, owner_label: "child", owner_path: ["parent", "child"] }),
      row("done", { state: "exited", exit_code: 0, ended_at: NOW - 100_000 })];
    const u = push(m, jobs);
    assert.deepEqual(u.changed, ["self", "child", "done"]);
    assert.deepEqual(m.aggregates, { self_running: 1, descendant_running: 1, total_running: 2, total_finished: 1 });
    assert.equal(untouched.cursor, otherCursor);
    assert.ok(m.listURL("s", m.issueList()).endsWith("?cursor=" + encodeURIComponent(m.cursor)));
    const projected = { ...jobs[1]!, owner_depth: 0, owner_label: "renamed", owner_path: [] };
    push(m, [projected], { ...totals([jobs[0]!, projected, jobs[2]!]), can_control: false });
    assert.deepEqual(m.get("child"), projected);
    assert.equal(m.aggregates.self_running, 2);
    assert.equal(m.aggregates.descendant_running, 0);
    assert.equal(m.canControl, false);
    const control = push(m, [], { ...m.aggregates, can_control: true });
    assert.equal(control.stable, true);
    assert.deepEqual(control.changed, []);
    assert.equal(m.canControl, true);
    assert.deepEqual(m.keys(), ["child", "self", "done"]);
  });

  test(`${scope}: unchanged coalescing and 304 retain pending stop/read and stable lookup`, () => {
    const a = row("a"), b = row("b");
    const m = seed(scope, [a, b]), lookup = m.byId, before = m.get("a");
    const read = m.issueRead("a", "output");
    m.setStopping("b", true);
    const same = push(m, [{ ...a }, { ...a }], { ...m.aggregates });
    assert.equal(same.stable, true);
    assert.deepEqual(same.changed, []);
    assert.equal(m.get("a"), before);
    m.stats(true);
    const stable = m.applyList(m.issueList(), 304);
    assert.equal(stable.accepted, true);
    assert.equal(stable.stable, true);
    assert.deepEqual(m.stats(), { visits: 0, indexVisits: 0, sorts: 0 });
    assert.equal(m.byId, lookup);
    assert.equal(m.isStopping("b"), true);
    assert.equal(m.isCurrent(read), true);
    assert.equal(m.applyRead(read, { written: 8 }).accepted, true);
    assert.equal(m.get("a")!.written, 8);
    const changed = push(m, [{ ...a, written: 8 }, { ...a, written: 8 }]);
    assert.deepEqual(changed.changed, []);
    const removed = push(m, [], { removed: ["a"], ...totals([b]) });
    assert.deepEqual(removed.removed, ["a"]);
    assert.equal(m.get("a"), undefined);
    assert.equal(m.isStopping("b"), true);
    assert.deepEqual(m.keys(), ["b"]);
  });

  test(`${scope}: reset fences stale failures and 404, then legacy fallback and terminal refusal`, () => {
    const m = seed(scope, [row("a")]);
    const obsolete = m.issueList();
    m.resetCursor();
    push(m, [row("a")], { reset: true });
    const cursor = m.cursor;
    for (const status of [500, 404, 403]) {
      const u = m.applyList(obsolete, status);
      assert.equal(u.retry || u.fallback || u.absent || u.accepted, false);
      assert.equal(m.cursor, cursor);
      assert.equal(m.size, 1);
    }
    assert.equal(m.applyList(m.issueList(), 503).retry, true);
    assert.equal(m.cursor, cursor);
    assert.equal(m.applyList(m.issueList(), 404).fallback, true);
    const legacy = m.issueList(), read = m.issueRead("a", "output");
    assert.equal(legacy.legacy, true);
    assert.equal(m.listURL("s", legacy), "/s/s/exec/" + (scope === "subtree" ? "bg/" : "") + "jobs");
    assert.equal(m.applyList(legacy, 200, { jobs: [row("a")], can_control: true }).accepted, true);
    assert.equal(m.isCurrent(read), true, "ordinary legacy refresh must leave pending reads current");
    assert.equal(m.applyRead(read, { written: 9 }).accepted, true);
    for (const status of [401, 403, 404]) {
      const refused = seed(scope, [row("a")]);
      refused.applyList(refused.issueList(), 404);
      const token = refused.issueRead("a", "stop");
      const u = refused.applyList(refused.issueList(), status);
      assert.equal(u.absent, true);
      assert.deepEqual(u.removed, ["a"]);
      assert.equal(refused.size, 0);
      assert.equal(refused.cursor, "");
      assert.equal(refused.canControl, false);
      assert.equal(refused.isCurrent(token), false);
    }
  });

  test(`${scope}: running jobs lead the strip, attention follows, normal ends leave at once`, () => {
    const m = seed(scope, [
      row("late", { started_at: NOW - 10_000 }),
      row("early", { started_at: NOW - 50_000 }),
      row("recent", { state: "exited", exit_code: 0, ended_at: NOW - 1 }),
      row("cold", { state: "exited", exit_code: 0, ended_at: NOW - 100_000 }),
      row("failure", { state: "exited", exit_code: 1, ended_at: NOW - 200_000 }),
      row("lost", { state: "lost", ended_at: NOW - 5 }),
    ]);
    const first = m.strip();
    assert.deepEqual(ids(first.jobs), ["early", "late", "lost", "failure"]);
    assert.equal(first.total, 4);
    assert.equal(first.quiet, 0);
    assert.equal(first.attention, 2);
    assert.equal(first.ticking, true);
    assert.equal(m.nextDeadline(), 0);
    // A fold after one chip still starts at the second running job.
    assert.equal(m.strip(NOW, 0, 1).first!.id, "late");
    push(m, [row("late", { started_at: NOW - 10_000, state: "exited", exit_code: 0, ended_at: NOW })]);
    assert.deepEqual(ids(m.strip().jobs), ["early", "lost", "failure"]);
    assert.equal(m.strip().quiet, 0);
    // A stop in flight is attention, yet the job is still running and leads.
    m.setStopping("early", true);
    assert.deepEqual(ids(m.strip().jobs), ["early", "lost", "failure"]);
    assert.equal(m.strip().ticking, false);
    assert.equal(m.strip().attention, 3);
    m.dismiss("early"); m.dismiss("lost"); m.dismiss("failure");
    assert.equal(m.isDismissed("failure"), true);
    const empty = m.strip();
    assert.equal(empty.total, 0);
    assert.equal(empty.quiet, 0);
    assert.equal(empty.first, undefined);
    assert.deepEqual(ids(m.foldedJobs()), []);
    m.dismiss("failure", false);
    assert.deepEqual(ids(m.strip().jobs), ["failure"]);
    assert.equal(m.strip().nextDeadline, 0);
  });

  test(`${scope}: a dozen ended attention jobs never fold a running job away`, () => {
    const failures = Array.from({ length: 14 }, (_, i) => row("f" + String(i).padStart(2, "0"), {
      state: "exited", exit_code: 1, ended_at: NOW - i, started_at: NOW - 60_000 }));
    const m = seed(scope, [...failures, row("live", { started_at: NOW - 1_000 })]);
    const strip = m.strip(NOW, 12, 0);
    assert.equal(strip.total, 15);
    assert.equal(strip.jobs[0]!.id, "live");
    assert.equal(strip.jobs.length, 12);
    // Measured down to one chip, the drawn chip is the live one.
    assert.equal(m.strip(NOW, 1, 0).jobs[0]!.id, "live");
    assert.equal(m.strip(NOW, 0, 1).first!.id, "f00");
  });

  test(`${scope}: full live badge subset includes subminute jobs and mixed lock/owner groups`, () => {
    const jobs = [
      baseRow("young", { started_at: NOW - 59_999, tool: "exec.shell" }),
      baseRow("old", { started_at: NOW - 90_000, tool: "exec.run" }),
      baseRow("queued", { owner_id: "child", owner_depth: 1, tool: "exec.locked", lock_state: "queued" }),
      baseRow("remote", { owner_id: "child", owner_depth: 1, tool: "exec.locked", lock_profile: "gpu" }),
      baseRow("user", { origin: "user", tool: "exec.shell" }),
      baseRow("done", { state: "exited", exit_code: 0, ended_at: NOW - 20_000, tool: "exec.shell" }),
    ];
    const m = seed(scope, jobs);
    if (scope === "owner") {
      // Agent jobs never enter the owner scope; only the user's own job does.
      assert.deepEqual(m.keys(), ["user"]);
      assert.deepEqual(m.liveAgentJobs(), []);
      return;
    }
    assert.deepEqual(ids(m.liveAgentJobs()), ["young", "old", "queued", "remote"]);
    assert.equal(nextCrossingMs(m.liveAgentJobs(), NOW), 1);
    assert.deepEqual(groupJobs(m.liveAgentJobs(), NOW).map(g => [g.id, g.ids, g.state]), [
      ["x:child|locked", ["queued"], "queued"], ["x:child|ssh", ["remote"], "running"],
      ["x:lead|shell", ["old"], "running"],
    ]);
    assert.deepEqual(groupJobs(m.liveAgentJobs(), NOW + 1).find(g => g.id === "x:lead|shell")!.ids, ["young", "old"]);
    assert.equal(m.applyList(m.issueList(), 304).stable, true);
    assert.deepEqual(ids(m.liveAgentJobs()), ["young", "old", "queued", "remote"]);
    assert.equal(m.size, 5);
  });

  test(`${scope}: deterministic delta transitions match a full-scan reference`, () => {
    let now = NOW, random = 0x12345678;
    const next = () => { random = (Math.imul(random, 1664525) + 1013904223) >>> 0; return random; };
    const rows = new Map<string, Job>(), dismissed = new Set<string>(), stopping = new Set<string>();
    const m = seed(scope, [], () => now);
    for (let step = 0; step < 100; step++) {
      const id = "j" + (next() % 24), action = next() % 6;
      let changed: Job[] = [], removed: string[] = [];
      const old = rows.get(id);
      if (!old || action === 0) {
        // Fresh IDs avoid conflating presentation coverage with lifetime tests.
        const key = old ? "new" + step : id;
        const j = row(key, { origin: next() % 4 === 0 ? "user" : "agent", owner_depth: next() % 3,
          started_at: NOW - (next() % 100_000) - 50_000 });
        rows.set(key, j); changed = [j];
      } else if (action === 1) {
        rows.delete(id); dismissed.delete(id); stopping.delete(id); removed = [id];
      } else if (action === 2) {
        const j = { ...old, state: "exited", exit_code: next() % 2, ended_at: now - next() % 20_000 };
        rows.set(id, j); stopping.delete(id); changed = [j];
      } else if (action === 3) {
        if (old.origin === originOf(scope)) { dismissed.add(id); m.dismiss(id); }
      } else if (action === 4) {
        if (old.state === "running" && old.origin === originOf(scope)) { stopping.add(id); m.setStopping(id, true); }
      } else {
        const j = { ...old, written: (old.written ?? 0) + 1, owner_depth: next() % 3, owner_path: ["renamed", id] };
        rows.set(id, j); changed = [j];
      }
      const scoped = [...rows.values()].filter(j => j.origin === originOf(scope));
      push(m, changed, { removed, ...totals(scoped), can_control: step % 2 === 0 });
      now += 379;
      m.advance(now);
      const ref = reference([...rows.values()], scope, now, dismissed, stopping);
      const label = scope + " step " + step;
      assert.deepEqual(m.keys(), ids(ref.list), label + " list");
      assert.deepEqual(ids(m.peekJobs()), ids(ref.peek), label + " peek");
      assert.deepEqual(m.aggregates, totals(ref.all), label + " counts");
      const strip = m.strip(now);
      assert.deepEqual(ids(strip.jobs), ids(ref.strip.slice(0, 12)), label + " strip");
      assert.equal(strip.total, ref.strip.length, label);
      assert.equal(strip.quiet, ref.quiet.length, label);
      assert.equal(strip.attention, ref.strip.filter(ref.attention).length, label);
      assert.equal(m.canControl, step % 2 === 0, label);
    }
  });

  for (const history of ["quiet", "attention"] as const) {
    test(`${scope}: sparse 4096 ${history} plus 8 active bounds actual strip/neighbor/placement consumers`, t => {
      const cold = Array.from({ length: 4096 }, (_, i) => row("cold" + i.toString().padStart(4, "0"), {
        state: "exited", exit_code: history === "quiet" ? 0 : 1, ended_at: NOW - 600_000 - i,
        started_at: NOW - 700_000 - i,
      }));
      const active = Array.from({ length: 8 }, (_, i) => row("active" + i, { started_at: NOW - 90_000 + i * 100 }));
      const m = seed(scope, [...cold, ...active]), lookup = m.byId;
      // Whole-history observations are confined to bootstrap, outside the counted intervals.
      assert.equal(m.size, 4104);
      assert.equal(m.keys().length, 4104);
      assert.equal(m.peekJobs().length, 4104);
      assert.deepEqual(m.keys("list", 0, 8), ids([...active].reverse()));
      assert.deepEqual(m.keys("peek", 4096, 8), ids(active));
      const height = Math.ceil(Math.log2(m.size + 1));
      let peakVisits = 0, peakIndex = 0, stableVisits = 0, stableIndex = 0;
      const consume = (changed: string[]) => {
        m.placements(changed, "list");
        m.placements(changed, "peek");
        assert.equal(m.neighbor("active3", 1, "list"), "active2");
        assert.equal(m.neighbor("active3", 1, "peek"), "active4");
        assert.equal(m.get("active3")!.written! > 0, true);
        assert.deepEqual(ids(m.liveAgentJobs()), scope === "owner" ? [] : ids([...active].reverse()));
        const first = m.strip(NOW, 12, 0);
        assert.equal(first.total, history === "quiet" ? 8 : 4104);
        assert.equal(first.quiet, 0);
        assert.equal(first.jobs.length, history === "quiet" ? 8 : 12);
        assert.deepEqual(ids(first.jobs.slice(0, 8)), ids(active));
        // xhVisible -> xhRefold: exact current second summary and lazy tooltip paths.
        const folded = m.strip(NOW, 0, 5);
        assert.equal(folded.folded, first.total - 5);
        assert.equal(folded.worst, history === "quiet" ? null : "fail");
        assert.equal(folded.attention, history === "quiet" ? 0 : 4096);
        assert.equal(folded.first!.id, "active5");
        assert.equal(folded.lead!.id, history === "quiet" ? "active5" : "cold0000");
        assert.deepEqual(ids(m.foldedJobs(5, 6)), history === "quiet" ?
          ["active5", "active6", "active7"] : ["active5", "active6", "active7", "cold0000", "cold0001", "cold0002"]);
      };
      for (let n = 1; n <= 10; n++) {
        m.stats(true);
        const sort = Array.prototype.sort;
        Array.prototype.sort = function () { throw new Error("single-row churn sorted history"); };
        try {
          const u = push(m, [{ ...active[3]!, written: n }], { ...m.aggregates });
          assert.deepEqual(u.changed, ["active3"]);
          consume(u.changed);
          const cost = m.stats();
          peakVisits = Math.max(peakVisits, cost.visits);
          peakIndex = Math.max(peakIndex, cost.indexVisits);
          assert.equal(cost.sorts, 0);
          // Prefixes are fixed; AVL operations may grow only logarithmically.
          assert.ok(cost.visits <= 96, JSON.stringify(cost));
          assert.ok(cost.indexVisits <= 64 * height, JSON.stringify(cost));
          m.stats(true);
          const stable = m.applyList(m.issueList(), 304);
          assert.equal(stable.stable, true);
          assert.deepEqual(m.stats(), { visits: 0, indexVisits: 0, sorts: 0 });
          consume([]);
          const stableCost = m.stats();
          stableVisits = Math.max(stableVisits, stableCost.visits);
          stableIndex = Math.max(stableIndex, stableCost.indexVisits);
          assert.ok(stableCost.visits <= 96 && stableCost.indexVisits <= 64 * height, JSON.stringify(stableCost));
          assert.equal(stableCost.sorts, 0);
        } finally { Array.prototype.sort = sort; }
      }
      assert.equal(m.byId, lookup);
      t.diagnostic(JSON.stringify({ rows: 4104, writtenUpdates: 10, unchanged304: 10, history,
        peakVisits, peakIndex, stableConsumerVisits: stableVisits, stableConsumerIndex: stableIndex,
        apply304Visits: 0, sorts: 0, oldListCallbacksPerUpdate: 20520, oldTabsSortedPerUpdate: 4104 }));
    });
  }
}

test("folded severity excludes drawn failures and prefers attention over the first click row", () => {
  const m = seed("owner", [
    row("fail", { origin: "user", state: "exited", exit_code: 1, ended_at: NOW - 1 }),
    row("warn", { origin: "user", state: "lost", ended_at: NOW - 2 }),
    row("done", { origin: "user", state: "exited", exit_code: 0, ended_at: NOW - 3 }),
    row("liveA", { origin: "user", started_at: NOW - 9_000 }),
    row("liveB", { origin: "user", started_at: NOW - 8_000 }),
  ]);
  assert.deepEqual(ids(m.strip().jobs), ["liveA", "liveB", "fail", "warn"]);
  const pastOne = m.strip(NOW, 0, 1);
  assert.equal(pastOne.first!.id, "liveB");
  assert.equal(pastOne.lead!.id, "fail");
  assert.equal(pastOne.worst, "fail");
  const pastFail = m.strip(NOW, 0, 3);
  assert.equal(pastFail.worst, "warn");
  assert.equal(pastFail.first!.id, "warn");
  assert.equal(pastFail.lead!.id, "warn");
});

test("owner scope admits only user jobs; agent jobs, sync or async, stay in the subtree", () => {
  const jobs = [row("u", { origin: "user" }), row("a", { origin: "agent", async: true }), row("s", { origin: "agent", async: false })];
  const owner = seed("owner", jobs), tree = seed("subtree", jobs);
  assert.deepEqual(owner.keys(), ["u"]);
  assert.deepEqual(ids(owner.strip().jobs), ["u"]);
  assert.deepEqual([...tree.keys()].sort(), ["a", "s"]);
  const flipped = push(owner, [row("u", { origin: "agent" })]);
  assert.deepEqual(flipped.removed, ["u"]);
  assert.equal(owner.size, 0);
});

test("timed_out is its own attention-worthy display state and folds as a failure, not a warning", () => {
  const timedOut = row("t", { origin: "user", state: "timed_out", ended_at: NOW - 1, error: "timed out after timeout_sec=30" });
  assert.equal(displayState(timedOut), "timed_out");
  assert.equal(attentionOf(timedOut), true);
  assert.equal(seed("owner", [timedOut]).strip(NOW, 0, 0).worst, "fail");
  const lost = row("l", { origin: "user", state: "lost", ended_at: NOW - 1 });
  assert.equal(seed("owner", [lost]).strip(NOW, 0, 0).worst, "warn");
});

test("peek exposes selected sync completion without admitting it to ordinary order or strip", () => {
  const m = seed("subtree", [
    row("before", { started_at: 1 }),
    row("sync", { started_at: 2, async: false, state: "exited", exit_code: 0, ended_at: NOW - 1 }),
    row("after", { started_at: 3 }),
  ]);
  assert.deepEqual(ids(m.peekJobs()), ["before", "after"]);
  assert.deepEqual(ids(m.peekJobs("sync")), ["before", "sync", "after"]);
  assert.deepEqual(ids(m.strip().jobs), ["before", "after"]);
  assert.deepEqual(m.keys(), ["after", "before", "sync"]);
});
