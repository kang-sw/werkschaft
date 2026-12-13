import assert from "node:assert/strict";
import test from "node:test";
import { createModel } from "./exec-hud-model.ts";
import type { Changes, ExecHudModel, Job, Scope } from "./exec-hud-model.ts";

// Each scope admits one origin: the owner strip holds user jobs, the subtree agent jobs.
const originOf = (scope: Scope) => scope === "owner" ? "user" : "agent";
function baseRow(patch: Partial<Job> = {}): Job {
  return { id: "exec_a", state: "running", origin: "agent", written: 0, ...patch };
}
function delta(cursor: string, upserts: Job[], reset = false, removed: string[] = []): Changes {
  const running = upserts.filter(j => j.state === "running").length;
  return { cursor, reset, upserts, removed, can_control: true,
    self_running: running, descendant_running: 0, total_running: running,
    total_finished: upserts.length - running };
}
function seeded(scope: Scope, patch: Partial<Job> = {}): ExecHudModel {
  const m = createModel({ scope, now: () => 5000 });
  assert.equal(m.applyList(m.issueList(), 200, delta("c1", [baseRow({ origin: originOf(scope), ...patch })], true)).accepted, true);
  return m;
}
function stable304(m: ExecHudModel): void {
  const before = m.get("exec_a"), cursor = m.cursor;
  const token = m.issueList();
  m.stats(true);
  const result = m.applyList(token, 304);
  assert.equal(result.accepted, true);
  assert.equal(result.stable, true);
  assert.deepEqual(result.changed, []);
  assert.deepEqual(result.removed, []);
  assert.deepEqual(m.stats(), { visits: 0, indexVisits: 0, sorts: 0 });
  assert.equal(m.get("exec_a"), before);
  assert.equal(m.cursor, cursor);
}

for (const scope of ["owner", "subtree"] as const satisfies readonly Scope[]) {
  const row = (patch: Partial<Job> = {}): Job => baseRow({ origin: originOf(scope), ...patch });
  test(`${scope}: earlier-issued terminal list supersedes a running output snapshot`, () => {
    const m = createModel({ scope, now: () => 5000 });
    m.applyList(m.issueList(), 200, delta("c1", [row({ lock_state: "queued", queue_position: 5 })], true));
    const list = m.issueList(), output = m.issueRead("exec_a");
    m.applyRead(output, row({ written: 5, last_output_at: 1234, lock_state: "queued", queue_position: 4 }));
    const terminal = row({ state: "exited", exit_code: 0, ended_at: 4321,
      written: 42, last_output_at: 4321, lock_outcome: "fenced" });
    assert.equal(m.applyList(list, 200, delta("c2", [terminal])).accepted, true);
    assert.deepEqual(m.get("exec_a"), terminal);
    const before = m.get("exec_a");
    assert.equal(m.applyList(m.issueList(), 304).stable, true);
    assert.equal(m.get("exec_a"), before);
    assert.equal(m.cursor, "c2");
  });

  for (const kind of ["output", "stop"] as const) {
    for (const listFirst of [true, false]) {
      for (const readArrivesFirst of [true, false]) {
        for (const state of ["running", "exited"] as const) {
          test(`${scope}: ${kind}, list issued ${listFirst ? "first" : "last"}, read arrives ${readArrivesFirst ? "first" : "last"}, list ${state}`, () => {
            const m = seeded(scope, { command: "before", cwd: "/before", lock_state: "queued", queue_position: 5 });
            const list = listFirst ? m.issueList() : undefined;
            const read = m.issueRead("exec_a", kind);
            const listToken = list ?? m.issueList();
            const authoritative = row({ state, written: 42, last_output_at: 4321, async: true,
              command: "after", cwd: "/after", tool: "exec", owner_id: "child", owner_label: "new label",
              owner_path: ["new ancestor", "new label"], owner_depth: 2,
              ...(state === "running" ? { lock_state: "running", queue_position: 1, lock_notice: "moved" } :
                { ended_at: 4321, exit_code: 0, lock_outcome: "fenced" }) });
            const applyRead = () => m.applyRead(read, row({ written: 5, last_output_at: 1234, async: false,
              command: "before", cwd: "/before", lock_state: "queued", queue_position: 4,
              lock_notice: "old", owner_label: "old label", owner_path: ["old ancestor"] }));
            if (readArrivesFirst) applyRead();
            assert.equal(m.applyList(listToken, 200, delta("c2", [authoritative])).accepted, true);
            if (!readArrivesFirst) applyRead();
            assert.deepEqual(m.get("exec_a"), authoritative);
            stable304(m);
            // A later list can remove every optional live lock field too.
            const unlocked = { ...authoritative };
            delete unlocked.lock_state; delete unlocked.queue_position; delete unlocked.lock_notice;
            m.applyList(m.issueList(), 200, delta("c3", [unlocked]));
            assert.deepEqual(m.get("exec_a"), unlocked);
            stable304(m);
          });
        }
      }
    }

    for (const listFirst of [true, false]) {
      for (const readArrivesFirst of [true, false]) {
        test(`${scope}: fresh ${kind} terminal beats running list, issued list ${listFirst ? "first" : "last"}, read arrives ${readArrivesFirst ? "first" : "last"}`, () => {
          const m = seeded(scope, { lock_state: "queued", queue_position: 5 });
          m.setStopping("exec_a", true);
          const list = listFirst ? m.issueList() : undefined;
          const read = m.issueRead("exec_a", kind);
          const listToken = list ?? m.issueList();
          const terminal: Partial<Job> = { state: "stopped", stopped_by_user: true,
            stop_notice: "pending", exit_code: null, signal: 15, ended_at: 4900, written: 60 };
          const applyRead = () => m.applyRead(read, terminal);
          if (readArrivesFirst) applyRead();
          const authoritative = row({ written: 42, last_output_at: 4321, async: true,
            owner_label: "current", owner_path: ["current"], lock_state: "running", queue_position: 1 });
          m.applyList(listToken, 200, delta("c2", [authoritative]));
          if (!readArrivesFirst) applyRead();
          assert.deepEqual(m.get("exec_a"), { ...authoritative, ...terminal });
          assert.equal(m.isStopping("exec_a"), false);
          assert.deepEqual(m.liveAgentJobs(), []);
          stable304(m);
          // Notice progress and lock removal are authoritative even though the
          // terminal read was issued later than the previous list.
          const settled = row({ ...terminal, stop_notice: "sent", written: 70,
            last_output_at: 4950, async: true, lock_outcome: "fenced" });
          m.applyList(m.issueList(), 200, delta("c3", [settled]));
          assert.deepEqual(m.get("exec_a"), settled);
          stable304(m);
        });
      }
    }
  }

  for (const reverse of [true, false]) {
    for (const terminal of [true, false]) {
      test(`${scope}: output replies merge partial counters${terminal ? " and terminal state" : ""}, reverse=${reverse}`, () => {
        const metadata = { tool: "exec", command: "keep", cwd: "/keep", async: true,
          owner_id: "child", owner_label: "keep", owner_path: ["keep"], lock_state: "running" };
        const m = seeded(scope, metadata);
        const first = m.issueRead("exec_a"), second = m.issueRead("exec_a");
        const end: Partial<Job> = terminal ? { state: "stopped", ended_at: 4900, stopped_by_user: true,
          stop_notice: "pending", signal: 15 } : {};
        const applyFirst = () => m.applyRead(first, { written: 60, last_output_at: 4600, evicted: 10, ...end });
        const applySecond = () => m.applyRead(second, { state: "running", written: 5,
          last_output_at: 1234, evicted: 3, async: false, owner_label: "stale" });
        if (reverse) { applySecond(); applyFirst(); } else { applyFirst(); applySecond(); }
        assert.deepEqual(m.get("exec_a"), row({ ...metadata, written: 60, last_output_at: 4600, evicted: 10, ...end }));
        stable304(m);
      });
    }
  }

  test(`${scope}: stream frames crossing upserts keep terminal progress and monotonic counters`, () => {
    const m = seeded(scope, { written: 30, last_output_at: 3000, async: true, owner_label: "keep" });
    const stream = m.issueRead("exec_a");
    m.applyRead(stream, { written: 10, last_output_at: 1000, async: false }, false);
    assert.equal(m.get("exec_a")?.written, 30);
    m.applyList(m.issueList(), 200, delta("c2", [row({ written: 20, last_output_at: 2000,
      lock_state: "running", owner_label: "new" })]));
    m.applyRead(stream, { state: "running", written: 40, last_output_at: 4000,
      lock_state: "queued", owner_label: "old" }, false);
    assert.deepEqual(m.get("exec_a"), row({ written: 40, last_output_at: 4000, async: true,
      lock_state: "running", owner_label: "new" }));
    assert.equal(m.isCurrent(stream), true);
    m.applyRead(stream, { state: "exited", exit_code: 0, ended_at: 4900, written: 42 }, false);
    assert.equal(m.get("exec_a")?.state, "exited");
    assert.equal(m.get("exec_a")?.written, 42);
    m.finishRead(stream);
    assert.equal(m.isCurrent(stream), false);
    assert.equal(m.applyRead(stream, { state: "running", written: 100 }).accepted, false);
    stable304(m);
  });

  test(`${scope}: list counters never roll back a fresh read and pending stops survive unchanged deltas`, () => {
    const m = seeded(scope);
    m.setStopping("exec_a", true);
    const list = m.issueList(), read = m.issueRead("exec_a");
    m.applyRead(read, { written: 60, last_output_at: 4600, evicted: 10 });
    m.applyList(list, 200, delta("c2", [row({ written: 42, last_output_at: 4300 })]));
    assert.equal(m.get("exec_a")?.written, 60);
    assert.equal(m.get("exec_a")?.last_output_at, 4600);
    assert.equal(m.get("exec_a")?.evicted, 10);
    m.applyList(m.issueList(), 200, delta("c3", []));
    assert.equal(m.isStopping("exec_a"), true);
    stable304(m);
  });

  test(`${scope}: unchanged list rows retain partial read metadata without touching retained history`, t => {
    const m = createModel({ scope, now: () => 5000 });
    const history = Array.from({ length: 4096 }, (_, n) => row({ id: `old_${n}`,
      state: "exited", exit_code: 0, ended_at: n + 1 }));
    m.applyList(m.issueList(), 200, delta("c1", [...history, row({ command: "keep",
      cwd: "/keep", lock_state: "queued", queue_position: 4 })], true));
    const untouched = m.get("old_2000"), stream = m.issueRead("exec_a");
    // A list acceptance alone is not a per-row metadata boundary.
    m.applyList(m.issueList(), 200, delta("c2", []));
    m.stats(true);
    m.applyRead(stream, { lock_state: "running", queue_position: 1, written: 5 }, false);
    assert.deepEqual(m.get("exec_a"), row({ command: "keep", cwd: "/keep", lock_state: "running",
      queue_position: 1, written: 5 }));
    m.applyList(m.issueList(), 200, delta("c3", [row({ command: "keep", cwd: "/keep", written: 42 })]));
    const cost = m.stats();
    t.diagnostic(`4096 retained rows, one read + one upsert: ${JSON.stringify(cost)}`);
    assert.ok(cost.visits <= 4, JSON.stringify(cost));
    assert.ok(cost.indexVisits < 1000, JSON.stringify(cost));
    assert.equal(cost.sorts, 0);
    assert.equal(m.get("old_2000"), untouched);
    assert.deepEqual(m.get("exec_a"), row({ command: "keep", cwd: "/keep", written: 42 }));
    stable304(m);
  });

  for (const boundary of ["reset", "cursor", "session", "removed", "replaced"] as const) {
    test(`${scope}: ${boundary} invalidates old output and stop tokens`, () => {
      const m = seeded(scope, { state: "stopped", written: 100, last_output_at: 4500,
        evicted: 20, async: true });
      m.dismiss("exec_a");
      const output = m.issueRead("exec_a"), stop = m.issueRead("exec_a", "stop");
      const pendingList = m.issueList();
      if (boundary === "reset") m.applyList(pendingList, 200, delta("new", [row()], true));
      else if (boundary === "cursor") m.resetCursor();
      else if (boundary === "session") m.resetSession();
      else m.applyList(pendingList, 200, delta("new", boundary === "replaced" ? [row()] : [], false, ["exec_a"]));
      for (const token of [output, stop]) {
        assert.equal(m.isCurrent(token), false);
        assert.equal(m.applyRead(token, { state: "stopped", written: 9999 }).accepted, false);
      }
      assert.equal(m.applyList(pendingList, 200, delta("old", [row({ written: 9999 })])).accepted, false);
      if (boundary === "replaced" || boundary === "reset") {
        assert.deepEqual(m.get("exec_a"), row());
        assert.equal(m.isDismissed("exec_a"), boundary === "reset");
        assert.equal(m.aggregates.total_running, 1);
        assert.equal(m.aggregates.total_finished, 0);
        stable304(m);
      } else if (boundary === "removed") {
        assert.equal(m.get("exec_a"), undefined);
        // Reuse in a later delta is also a new lifetime.
        m.applyList(m.issueList(), 200, delta("reused", [row({ written: 1 })]));
        assert.deepEqual(m.get("exec_a"), row({ written: 1 }));
        assert.equal(m.isDismissed("exec_a"), false);
      }
    });
  }

  for (const legacy of [true, false]) {
    test(`${scope}: ${legacy ? "legacy snapshot" : "upsert without tombstone"} retains terminal dominance`, () => {
      const m = seeded(scope, { state: "exited", exit_code: 0, ended_at: 4500, written: 100 });
      const oldRead = m.issueRead("exec_a");
      if (legacy) {
        assert.equal(m.applyList(m.issueList(), 404).fallback, true);
        m.applyList(m.issueList(), 200, { jobs: [row({ written: 1, command: "updated" })] });
      } else m.applyList(m.issueList(), 200, delta("c2", [row({ written: 1, command: "updated" })]));
      assert.equal(m.isCurrent(oldRead), true);
      assert.deepEqual(m.get("exec_a"), row({ state: "exited", exit_code: 0, ended_at: 4500,
        written: 100, command: "updated" }));
      stable304(m);
    });
  }
}
