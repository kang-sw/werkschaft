import assert from "node:assert/strict";
import test from "node:test";
import { createModel } from "./exec-hud-model.ts";
import type { Changes, ExecHudModel, Job, Scope } from "./exec-hud-model.ts";

// Each scope admits one origin: the owner strip holds user jobs, the subtree agent jobs.
const originOf = (scope: Scope) => scope === "owner" ? "user" : "agent";
function baseRow(patch: Partial<Job> = {}): Job {
  return { id: "j", state: "running", command: "cmd", tool: "exec.shell",
    cwd: "/work", origin: "agent", owner_id: "owner", started_at: 10, written: 1, ...patch };
}
function delta(rows: Job[], reset = false): Changes {
  return { cursor: "next", reset, upserts: rows, removed: [], can_control: true,
    self_running: 0, descendant_running: 0, total_running: 1, total_finished: 0 };
}
function seed(scope: Scope, legacy: boolean, job = baseRow({ origin: originOf(scope) })): ExecHudModel {
  const m = createModel({ scope, now: () => 1000 });
  if (legacy) m.applyList(m.issueList(), 404);
  m.applyList(m.issueList(), 200, legacy ? { jobs: [job] } : delta([job], true));
  return m;
}
const row = baseRow;
function full(m: ExecHudModel, job: Job) {
  return m.applyList(m.issueList(), 200, m.legacy ? { jobs: [job] } : delta([job], true));
}

for (const scope of ["owner", "subtree"] as const) {
  const row = (patch: Partial<Job> = {}): Job => baseRow({ origin: originOf(scope), ...patch });
  for (const legacy of [false, true]) {
    const label = scope + (legacy ? " legacy" : " reset");
    for (const patch of [{ command: "new" }, { cwd: "/new" }, { tool: "exec.run" },
      { owner_id: "new-owner" }]) {
      test(label + ": changed immutable " + Object.keys(patch)[0] + " retires both base and overlay even with equal clocks", () => {
        const m = seed(scope, legacy);
        const output = m.issueRead("j"), stop = m.issueRead("j", "stop");
        m.applyRead(output, { state: "exited", ended_at: 20, exit_code: 17, written: 4000 }, false);
        m.dismiss("j");
        const fresh = row(patch), u = full(m, fresh);
        assert.deepEqual(u.removed, ["j"]);
        assert.deepEqual(u.changed, ["j"]);
        assert.deepEqual(m.get("j"), fresh);
        assert.equal(m.isCurrent(output), false);
        assert.equal(m.isCurrent(stop), false);
        assert.equal(m.isDismissed("j"), false);
        assert.equal(m.isStopping("j"), false);
        assert.equal(m.applyRead(output, { written: 9000 }).accepted, false);
      });
    }
    test(label + ": a row whose origin leaves the scope is removed with its overlay, never retained", () => {
      const m = seed(scope, legacy);
      const output = m.issueRead("j");
      m.dismiss("j");
      const u = full(m, row({ origin: scope === "owner" ? "agent" : "user" }));
      assert.deepEqual(u.removed, ["j"]);
      assert.equal(m.get("j"), undefined);
      assert.equal(m.size, 0);
      assert.equal(m.isCurrent(output), false);
      assert.equal(m.isDismissed("j"), false);
    });
    test(label + ": a verified terminal lifetime can be replaced by an identical later launch", () => {
      const m = seed(scope, legacy, row({ state: "exited", ended_at: 20, written: 4000, exit_code: 17 }));
      const old = m.issueRead("j");
      const fresh = row({ started_at: 30 }), u = full(m, fresh);
      assert.deepEqual(u.removed, ["j"]);
      assert.deepEqual(m.get("j"), fresh);
      assert.equal(m.isCurrent(old), false);
    });
    for (const patch of [{ owner_label: "renamed", owner_path: ["parent", "renamed"], owner_depth: 2 },
      { started_at: 30 }, { started_at: 0 }, { lock_state: "running", lock_notice: "new", queue_position: 2 },
      { written: 20, last_output_at: 35, async: true },
      { state: "stopped", ended_at: 40, stopped_by_user: true, stop_notice: "pending" }]) {
      test(label + ": same lifetime retains identity for " + Object.keys(patch).join(","), () => {
        const m = seed(scope, legacy);
        m.setStopping("j", true); m.dismiss("j");
        const read = m.issueRead("j"), u = full(m, row(patch));
        assert.deepEqual(u.removed, []);
        assert.equal(m.isDismissed("j"), true);
        assert.equal(m.isStopping("j"), patch.state !== "stopped");
        assert.equal(m.isCurrent(read), legacy, "inline reset keeps its epoch boundary");
        assert.equal(m.get("j")?.command, "cmd");
      });
    }
    for (const kind of ["output", "stop"] as const) {
      test(label + ": a terminal " + kind + " arriving during the full list dominates its running row", () => {
        const m = seed(scope, legacy);
        const list = m.issueList(), read = m.issueRead("j", kind);
        const terminal = { state: "stopped", ended_at: 50, exit_code: 17, written: 4000,
          stopped_by_user: true, stop_notice: "pending" };
        m.applyRead(read, terminal);
        const fresh = row({ started_at: 30 }), body = legacy ? { jobs: [fresh] } : delta([fresh], true);
        const u = m.applyList(list, 200, body);
        assert.deepEqual(u.removed, []);
        assert.equal(m.get("j")?.state, "stopped");
        assert.equal(m.get("j")?.written, 4000);
        assert.equal(m.get("j")?.stop_notice, "pending");
      });
    }
    test(label + ": no-start publication and missing legacy metadata do not prove replacement", () => {
      const m = seed(scope, legacy, row({ started_at: 0 }));
      m.dismiss("j"); m.setStopping("j", true);
      const u = full(m, row({ started_at: 30 }));
      assert.deepEqual(u.removed, []);
      assert.equal(m.isDismissed("j"), true);
      assert.equal(m.isStopping("j"), true);
      const absent = row(); delete absent.started_at; delete absent.command; delete absent.cwd; delete absent.tool;
      assert.deepEqual(full(m, absent).removed, []);
      assert.equal(m.isDismissed("j"), true);
    });
    test(label + ": a timed_out output read arriving during the full list dominates its running row", () => {
      const m = seed(scope, legacy);
      const list = m.issueList(), read = m.issueRead("j");
      m.applyRead(read, { state: "timed_out", ended_at: 50, written: 4000, error: "timed out after timeout_sec=30" });
      const fresh = row({ started_at: 30 }), body = legacy ? { jobs: [fresh] } : delta([fresh], true);
      const u = m.applyList(list, 200, body);
      assert.deepEqual(u.removed, []);
      assert.equal(m.get("j")?.state, "timed_out");
      assert.equal(m.get("j")?.written, 4000);
      assert.equal(m.get("j")?.error, "timed out after timeout_sec=30");
    });
    test(label + ": a timed_out terminal lifetime dominates a same-lifetime complete snapshot and keeps its error", () => {
      const old = row({ state: "timed_out", ended_at: 40, written: 4000, async: true, error: "timed out after timeout_sec=30" });
      const m = seed(scope, legacy, old);
      m.dismiss("j");
      const u = full(m, row({ started_at: 30, owner_label: "new" }));
      assert.deepEqual(u.removed, []);
      assert.equal(m.get("j")?.state, "timed_out");
      assert.equal(m.get("j")?.written, 4000);
      assert.equal(m.get("j")?.error, "timed out after timeout_sec=30");
      assert.equal(m.isDismissed("j"), true);
    });
    test(label + ": terminal dominance survives a same-lifetime complete snapshot", () => {
      const old = row({ state: "exited", exit_code: 17, ended_at: 40, written: 4000, async: true });
      const m = seed(scope, legacy, old);
      m.dismiss("j");
      const u = full(m, row({ started_at: 30, owner_label: "new" }));
      assert.deepEqual(u.removed, []);
      assert.equal(m.get("j")?.state, "exited");
      assert.equal(m.get("j")?.written, 4000);
      assert.equal(m.get("j")?.exit_code, 17);
      assert.equal(m.isDismissed("j"), true);
    });
  }
}

test("admission matching uses known command, origin and clocks without requiring legacy fields", () => {
  const m = seed("owner", false, row({ origin: "user" }));
  assert.equal(m.getAdmission("j", "cmd", 10), m.get("j"));
  assert.equal(m.getAdmission("j", "cmd", 20), undefined);
  assert.equal(m.getAdmission("j", "other", 10), undefined);
  assert.equal(m.getAdmission("j", "cmd"), m.get("j"));
  assert.equal(m.getAdmission("absent", "cmd"), undefined);
  const old = row({ origin: "user" }); delete old.started_at; delete old.command;
  full(m, old);
  assert.equal(m.getAdmission("j", "cmd", 20), m.get("j"));
  full(m, row({ origin: "agent" }));
  assert.equal(m.getAdmission("j", "cmd", 10), undefined);
});

for (const scope of ["owner", "subtree"] as const) {
  const row = (patch: Partial<Job> = {}): Job => baseRow({ origin: originOf(scope), ...patch });
  for (const legacy of [false, true]) {
    const label = scope + (legacy ? " legacy" : " reset");
    test(label + ": missing clocks still permit immutable replacement proof", () => {
      const old = row({ started_at: undefined, state: "exited", ended_at: undefined, written: 4000, exit_code: 17 });
      const m = seed(scope, legacy, old);
      const token = m.issueRead("j");
      m.dismiss("j");
      const fresh = row({ started_at: undefined, command: "new" }), u = full(m, fresh);
      assert.deepEqual(u.removed, ["j"]);
      assert.equal(m.get("j")?.state, "running");
      assert.equal(m.get("j")?.written, 1);
      assert.equal(m.isCurrent(token), false);
      assert.equal(m.isDismissed("j"), false);
    });
    test(label + ": first publication of immutable metadata does not retire the row", () => {
      const old = row({ started_at: 0, tool: undefined, command: undefined, owner_id: undefined, cwd: undefined });
      const m = seed(scope, legacy, old);
      m.dismiss("j");
      assert.deepEqual(full(m, row()).removed, []);
      assert.equal(m.isDismissed("j"), true);
    });
    test(label + ": an unidentified terminal read arriving during reset retains irreversible progress", () => {
      const old = row({ started_at: undefined, command: undefined, cwd: undefined, tool: undefined });
      const m = seed(scope, legacy, old);
      const list = m.issueList(), read = m.issueRead("j");
      m.applyRead(read, { state: "exited", exit_code: 0, ended_at: 50, written: 4000 });
      const u = m.applyList(list, 200, legacy ? { jobs: [old] } : delta([old], true));
      assert.deepEqual(u.removed, []);
      assert.equal(m.get("j")?.state, "exited");
      assert.equal(m.get("j")?.written, 4000);
    });
  }
}

test("ordinary deltas do not infer identity or traverse retained history", () => {
  const m = createModel({ scope: "subtree", now: () => 1000 });
  const jobs = Array.from({ length: 4096 }, (_, n) => row({ id: "old_" + n, state: "exited", ended_at: 20 }));
  m.applyList(m.issueList(), 200, delta([...jobs, row()], true));
  const untouched = m.get("old_2000");
  m.stats(true);
  const u = m.applyList(m.issueList(), 200, { ...delta([row({ command: "updated" })]), reset: false });
  assert.deepEqual(u.removed, []);
  assert.ok(m.stats().visits <= 3);
  assert.equal(m.stats().sorts, 0);
  assert.equal(m.get("old_2000"), untouched);
});

for (const scope of ["owner", "subtree"] as const) {
  const row = (patch: Partial<Job> = {}): Job => baseRow({ origin: originOf(scope), ...patch });
  for (const legacy of [false, true]) {
    for (const source of ["base", "stop", "output"] as const) {
      for (const started_at of [110, 170]) {
        test(scope + (legacy ? " legacy" : " reset") + ": terminal end from " + source + ", next start=" + started_at, () => {
          const prior = row({ started_at: 100, written: 12 });
          const ended = { ...prior, state: "exited", exit_code: 17, ended_at: 140, written: 93 };
          const m = seed(scope, legacy, source === "base" ? ended : prior);
          m.dismiss("j");
          const binding = m.issueRead("j");
          if (source !== "base") m.applyRead(m.issueRead("j", source), ended);
          assert.equal(m.get("j")?.ended_at, 140);
          const fresh = row({ started_at, written: 1 }), u = full(m, fresh);
          if (started_at > 140) {
            assert.deepEqual(u.removed, ["j"]);
            assert.deepEqual(m.get("j"), fresh);
            assert.equal(m.isDismissed("j"), false);
            assert.equal(m.isCurrent(binding), false);
          } else {
            assert.deepEqual(u.removed, []);
            assert.equal(m.get("j")?.state, "exited");
            assert.equal(m.get("j")?.exit_code, 17);
            assert.equal(m.get("j")?.written, 93);
            assert.equal(m.isDismissed("j"), true);
            assert.equal(m.isCurrent(binding), legacy);
          }
        });
      }
    }
  }
}
