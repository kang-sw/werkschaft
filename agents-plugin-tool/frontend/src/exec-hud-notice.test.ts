import assert from "node:assert/strict";
import test from "node:test";
import { createModel } from "./exec-hud-model.ts";
import type { Changes, Issue, Job, Scope } from "./exec-hud-model.ts";

type Mode = "legacy" | "delta" | "reset";
// Each scope admits one origin: the owner strip holds user jobs, the subtree agent jobs.
const originOf = (scope: Scope) => scope === "owner" ? "user" : "agent";
function baseRow(patch: Partial<Job> = {}): Job {
  return { id: "exec_o1", origin: "agent", command: "deploy --prod", state: "stopped",
    stopped_by_user: true, stop_notice: "failed", started_at: 1000, ended_at: 1700,
    written: 8, last_output_at: 1570, lock_state: "queued", queue_position: 5, ...patch };
}
const baseSibling: Job = { id: "exec_o9", origin: "agent", command: "late sibling",
  state: "running", started_at: 1100 };
function baseSetup(scope: Scope, mode: Mode, initial: Job) {
  const m = createModel({ scope, now: () => 2300 });
  let revision = 0;
  function list(token: Issue, rows: Job[], removed: string[] = [], bootstrap = false) {
    const running = rows.filter(j => j.state === "running").length;
    const cursor = "c" + ++revision;
    const body: Changes = { cursor, reset: bootstrap || mode === "reset", upserts: rows,
      removed, can_control: true, self_running: running, descendant_running: 0,
      total_running: running, total_finished: rows.length - running };
    const out = m.applyList(token, 200, mode === "legacy" ? { jobs: rows, can_control: true } : body);
    assert.equal(out.accepted, true);
    if (mode !== "legacy") assert.equal(m.cursor, cursor);
    return out;
  }
  if (mode === "legacy") assert.equal(m.applyList(m.issueList(), 404).fallback, true);
  list(m.issueList(), [initial], [], true);
  return { m, list };
}
function stable304(m: ReturnType<typeof createModel>): void {
  const before = m.get("exec_o1"), cursor = m.cursor, token = m.issueList();
  m.stats(true);
  const out = m.applyList(token, 304);
  assert.equal(out.accepted, true);
  assert.equal(out.stable, true);
  assert.deepEqual(out.changed, []);
  assert.deepEqual(out.removed, []);
  assert.deepEqual(m.stats(), { visits: 0, indexVisits: 0, sorts: 0 });
  assert.equal(m.get("exec_o1"), before);
  assert.equal(m.cursor, cursor);
}
function baseListMetadata(origin: string, notice = "failed"): Job {
  const j = baseRow({ origin, stop_notice: notice, written: 19, last_output_at: 1680, async: true,
    owner_label: "updated", owner_path: ["updated"], lock_outcome: "fenced" });
  delete j.lock_state; delete j.queue_position;
  return j;
}

for (const scope of ["owner", "subtree"] as const) {
  const origin = originOf(scope);
  const row = (patch: Partial<Job> = {}): Job => baseRow({ origin, ...patch });
  const sibling: Job = { ...baseSibling, origin };
  const listMetadata = (notice = "failed"): Job => baseListMetadata(origin, notice);
  const setup = (s: Scope, mode: Mode, initial = row()) => baseSetup(s, mode, initial);
  for (const mode of ["legacy", "delta", "reset"] as const) {
    const label = scope + " " + mode;
    for (const kind of ["stop", "output"] as const) {
      for (const answer of ["pending", "sent", "closed"]) {
        for (const readFirst of mode === "reset" ? [true] : [true, false]) {
          test(`${label}: older list and newer ${kind} ${answer}, read arrives ${readFirst ? "first" : "last"}`, () => {
            const { m, list } = setup(scope, mode);
            const held = m.issueList(), retry = m.issueRead("exec_o1", kind);
            assert.ok(retry && held.serial < retry.serial);
            const applyRead = () => m.applyRead(retry, row({ stop_notice: answer }));
            if (readFirst) assert.equal(applyRead().accepted, true);
            const authoritative = listMetadata(), out = list(held, [authoritative, sibling]);
            if (!readFirst) assert.equal(applyRead().accepted, true);
            assert.ok(out.changed.includes(sibling.id));
            assert.deepEqual(m.get(sibling.id), sibling);
            assert.deepEqual(m.get("exec_o1"), { ...authoritative, stop_notice: answer });
            stable304(m);
            // A later authoritative snapshot still owns the mutable notice,
            // even after a definitive read. No permanent outcome ranking.
            for (const stop_notice of ["failed", "pending", "closed", "sent", undefined]) {
              const next = listMetadata();
              if (stop_notice === undefined) delete next.stop_notice;
              else next.stop_notice = stop_notice;
              list(m.issueList(), [next, sibling]);
              assert.deepEqual(m.get("exec_o1"), next);
              stable304(m);
            }
          });
        }
      }
    }
    for (const readFirst of mode === "reset" ? [true] : [true, false]) {
      for (const answer of ["sent", "closed"]) {
        test(`${label}: earlier GET definitive ${answer} survives newer pending, read arrives ${readFirst ? "first" : "last"}`, () => {
          const { m, list } = setup(scope, mode);
          const held = m.issueList(), retry = m.issueRead("exec_o1", "stop");
          if (readFirst) m.applyRead(retry, { stop_notice: "pending" });
          const out = list(held, [listMetadata(answer), sibling]);
          if (!readFirst) m.applyRead(retry, { stop_notice: "pending" });
          assert.ok(out.changed.includes(sibling.id));
          assert.equal(m.get("exec_o1")?.stop_notice, answer);
          stable304(m); // The definitive cursor was consumed; no later wake is needed.
        });
      }
    }
    for (const kind of ["stop", "output"] as const) {
      for (const readFirst of [true, false]) {
        test(`${label}: newer list supersedes ${kind} pending, read arrives ${readFirst ? "first" : "last"}`, () => {
          const { m, list } = setup(scope, mode);
          const read = m.issueRead("exec_o1", kind), token = m.issueList();
          if (readFirst) m.applyRead(read, row({ stop_notice: "pending" }));
          list(token, [listMetadata("failed"), sibling]);
          if (!readFirst) m.applyRead(read, row({ stop_notice: "pending" }));
          assert.deepEqual(m.get("exec_o1"), listMetadata("failed"));
          stable304(m);
        });
        for (const answer of ["sent", "closed"]) {
          test(`${label}: newer list ${answer} rejects old ${kind}, read arrives ${readFirst ? "first" : "last"}`, () => {
            const { m, list } = setup(scope, mode);
            const read = m.issueRead("exec_o1", kind), token = m.issueList();
            if (readFirst) m.applyRead(read, row({ stop_notice: "pending" }));
            list(token, [listMetadata(answer)]);
            if (!readFirst) m.applyRead(read, row({ stop_notice: "pending", written: 30 }));
            assert.equal(m.get("exec_o1")?.stop_notice, answer);
            assert.equal(m.get("exec_o1")?.lock_state, undefined);
            stable304(m);
          });
        }
      }
    }
    test(label + ": held output can add bytes without reviving a pre-retry notice or lock", () => {
      const { m, list } = setup(scope, mode);
      const output = m.issueRead("exec_o1"), held = m.issueList(), retry = m.issueRead("exec_o1", "stop");
      m.applyRead(retry, row({ stop_notice: "closed" }));
      list(held, [listMetadata(), sibling]);
      m.applyRead(output, row({ stop_notice: "failed", written: 40, last_output_at: 1690 }));
      const j = m.get("exec_o1")!;
      assert.equal(j.stop_notice, "closed");
      assert.equal(j.written, mode === "reset" ? 19 : 40);
      assert.equal(j.lock_state, undefined);
      assert.equal(j.owner_label, "updated");
      stable304(m);
    });
    test(label + ": 304 crossing a retry preserves notice and pending read binding", () => {
      const { m } = setup(scope, mode);
      const held = m.issueList(), retry = m.issueRead("exec_o1", "stop");
      m.applyRead(retry, { stop_notice: "closed" }, false);
      const before = m.get("exec_o1");
      assert.equal(m.applyList(held, 304).stable, true);
      assert.equal(m.get("exec_o1"), before);
      assert.equal(m.isCurrent(retry), true);
      m.finishRead(retry);
      stable304(m);
    });
    for (const boundary of ["cursor", "session", "denied", "removal", "reuse"] as const) {
      test(`${label}: ${boundary} invalidates notice evidence from the old scope or lifetime`, () => {
        const { m, list } = setup(scope, mode);
        const stale = m.issueRead("exec_o1", "stop");
        m.applyRead(m.issueRead("exec_o1", "stop"), { stop_notice: "closed" });
        if (boundary === "cursor") m.resetCursor();
        else if (boundary === "session") m.resetSession();
        else if (boundary === "denied") m.applyList(m.issueList(), 403);
        else if (boundary === "removal") list(m.issueList(), [], ["exec_o1"]);
        else {
          const replacement = row({ command: "new launch", started_at: 2000, ended_at: 2200 });
          list(m.issueList(), [replacement], mode === "delta" ? ["exec_o1"] : []);
          assert.deepEqual(m.get("exec_o1"), replacement);
        }
        assert.equal(m.isCurrent(stale), false);
        assert.equal(m.applyRead(stale, { stop_notice: "pending" }).accepted, false);
        if (boundary === "session" || boundary === "denied" || boundary === "removal") {
          assert.equal(m.get("exec_o1"), undefined);
        }
        if (boundary === "removal") {
          list(m.issueList(), [row()]);
          assert.equal(m.get("exec_o1")?.stop_notice, "failed");
        }
      });
    }
    if (mode === "reset") {
      test(label + ": reset delivered before a retry reply keeps epoch invalidation", () => {
        const { m, list } = setup(scope, mode);
        const held = m.issueList(), retry = m.issueRead("exec_o1", "stop");
        list(held, [listMetadata()]);
        assert.equal(m.isCurrent(retry), false);
        assert.equal(m.applyRead(retry, { stop_notice: "closed" }).accepted, false);
        assert.equal(m.get("exec_o1")?.stop_notice, "failed");
      });
    }
  }
  test(scope + ": earlier terminal output never weakens a newer closed stop", () => {
    const { m } = setup(scope, "delta", row({ state: "running", stopped_by_user: false, stop_notice: undefined }));
    const output = m.issueRead("exec_o1"), stop = m.issueRead("exec_o1", "stop");
    m.applyRead(stop, { state: "stopped", stopped_by_user: true, stop_notice: "closed" });
    m.applyRead(output, { state: "stopped", stopped_by_user: true, stop_notice: "pending", written: 40 });
    assert.equal(m.get("exec_o1")?.stop_notice, "closed");
    assert.equal(m.get("exec_o1")?.written, 40);
    stable304(m);
  });
}
