import test from "node:test";
import assert from "node:assert/strict";
import {
  THRESHOLD_MS, execKind, isQueued, ageMs, groupJobs, byOwner, nextCrossingMs, signature, countText,
  ariaLabel, tooltipModel, fmtElapsed, createController,
} from "./hud-exec-badges.ts";
import type { ExecJob, ExecGroup } from "./hud-exec-badges.ts";

const NOW = 1_000_000_000;
const job = (extra: Partial<ExecJob> = {}): ExecJob =>
  ({ id: "j", tool: "exec.shell", command: "make", state: "running", started_at: NOW - THRESHOLD_MS, owner_id: "lead", ...extra });
const t = (key: string, ...args: string[]) => key + (args.length ? "(" + args.join(",") + ")" : "");

test("59,999 ms stays hidden; 60,000 ms shows", () => {
  assert.equal(groupJobs([job({ started_at: NOW - 59_999 })], NOW).length, 0);
  const groups = groupJobs([job({ started_at: NOW - 60_000 })], NOW);
  assert.equal(groups.length, 1);
  assert.equal(groups[0]!.id, "x:lead|shell");
});

test("kind classification: shell, run, locked, ssh and unknown-tool fallback", () => {
  assert.equal(execKind(job({ tool: "exec.shell" })), "shell");
  assert.equal(execKind(job({ tool: "exec.run" })), "shell");
  assert.equal(execKind(job({ tool: "exec.locked" })), "locked");
  assert.equal(execKind(job({ tool: "exec.locked", lock_profile: "" })), "locked");
  assert.equal(execKind(job({ tool: "exec.locked", lock_profile: "gpu" })), "ssh");
  assert.equal(execKind(job({ tool: "exec.future" })), "shell");
  assert.equal(execKind(job({ tool: "" })), null);
  assert.equal(groupJobs([job({ tool: "exec.future" })], NOW)[0]!.kind, "shell");
});

test("only lock_state queued is queued; unknown and future states run", () => {
  assert.equal(isQueued(job({ lock_state: "queued" })), true);
  for (const lock_state of [undefined, "syncing", "running", "fetching", "held", "mystery"]) {
    assert.equal(isQueued(job({ lock_state })), false, String(lock_state));
    const g = groupJobs([job({ tool: "exec.locked", lock_state })], NOW);
    assert.equal(g[0]!.state, "running", String(lock_state));
  }
  assert.equal(groupJobs([job({ tool: "exec.locked", lock_state: "queued" })], NOW)[0]!.state, "queued");
});

test("owner grouping keeps reply ids and the lead id apart", () => {
  const groups = groupJobs([
    job({ id: "a", owner_id: "lead" }),
    job({ id: "b", owner_id: "child-1" }),
    job({ id: "c", owner_id: "child-1", tool: "exec.locked" }),
    job({ id: "d", owner_id: "child-1", tool: "exec.run" }),
    job({ id: "e", owner_id: "" }),
  ], NOW);
  const owners = byOwner(groups);
  assert.deepEqual(owners.get("lead")!.map((g) => g.id), ["x:lead|shell"]);
  assert.deepEqual(owners.get("child-1")!.map((g) => g.id), ["x:child-1|shell", "x:child-1|locked"]);
  assert.deepEqual(owners.get("child-1")![0]!.ids.sort(), ["b", "d"]);
  assert.equal(owners.has(""), false);
});

test("mixed running and queued stack renders running; primary is running-first newest-first", () => {
  const groups = groupJobs([
    job({ id: "q-new", tool: "exec.locked", lock_state: "queued", started_at: NOW - 70_000, enqueued_at: NOW - 61_000 }),
    job({ id: "r-old", tool: "exec.locked", lock_state: "running", started_at: NOW - 300_000 }),
    job({ id: "r-new", tool: "exec.locked", lock_state: "running", started_at: NOW - 90_000 }),
  ], NOW);
  assert.equal(groups.length, 1);
  assert.equal(groups[0]!.state, "running");
  assert.deepEqual(groups[0]!.ids, ["r-new", "r-old", "q-new"]);
});

test("xN formatting and aria label", () => {
  assert.equal(countText(1), "");
  assert.equal(countText(2), "×2");
  assert.equal(countText(12), "×12");
  const g = groupJobs([job({ id: "a" }), job({ id: "b" })], NOW)[0]!;
  assert.equal(ariaLabel(g, "worker", t), "js.hud.exec.aria(worker,js.hud.exec.kind.shell,2,js.hud.exec.running)");
});

test("terminal jobs drop out of every group", () => {
  for (const state of ["exited", "failed", "stopped", "lost", ""]) {
    assert.equal(groupJobs([job({ state })], NOW).length, 0, state);
  }
});

test("queued age uses enqueued_at, else started_at; running age uses started_at", () => {
  const queued = job({ lock_state: "queued", started_at: NOW - 120_000, enqueued_at: NOW - 30_000 });
  assert.equal(ageMs(queued, NOW), 30_000);
  assert.equal(groupJobs([queued], NOW).length, 0);
  assert.equal(ageMs(job({ lock_state: "queued", started_at: NOW - 61_000 }), NOW), 61_000);
  assert.equal(ageMs(job({ lock_state: "running", started_at: NOW - 5_000, enqueued_at: NOW - 90_000 }), NOW), 5_000);
  assert.equal(ageMs(job({ started_at: 0 }), NOW), -1);
  assert.equal(groupJobs([job({ started_at: 0 })], NOW).length, 0);
});

test("next crossing is the earliest sub-minute live job", () => {
  assert.equal(nextCrossingMs([], NOW), -1);
  assert.equal(nextCrossingMs([job({ started_at: NOW - 60_000 })], NOW), -1);
  assert.equal(nextCrossingMs([job({ started_at: NOW - 59_999 })], NOW), 1);
  assert.equal(nextCrossingMs([
    job({ id: "a", started_at: NOW - 10_000 }),
    job({ id: "b", started_at: NOW - 45_000 }),
    job({ id: "c", started_at: NOW - 50_000, state: "exited" }),
    job({ id: "d", lock_state: "queued", started_at: NOW - 59_000, enqueued_at: NOW - 20_000 }),
  ], NOW), 15_000);
});

test("signature tracks state and membership", () => {
  const a = groupJobs([job({ id: "a" })], NOW);
  const b = groupJobs([job({ id: "a" }), job({ id: "b" })], NOW);
  const q = groupJobs([job({ id: "a", lock_state: "queued" })], NOW);
  assert.notEqual(signature(a), signature(b));
  assert.notEqual(signature(a), signature(q));
  assert.equal(signature(a), signature(groupJobs([job({ id: "a" })], NOW + 5_000)));
});

test("tooltip model lists commands, places and the group hint", () => {
  const jobs = ["one", "two", "three", "four"].map((id, i) =>
    job({ id, tool: "exec.locked", lock_lane: "heavy", command: "cmd " + id, started_at: NOW - 61_000 - i * 1000 }));
  const g = groupJobs(jobs, NOW)[0] as ExecGroup;
  const m = tooltipModel(g, "worker", NOW, t);
  assert.equal(m.title, "worker · js.hud.exec.kind.locked ×4");
  assert.deepEqual(m.tools, ["exec.locked"]);
  assert.deepEqual(m.places, ["js.hud.exec.lane(heavy)"]);
  assert.equal(m.cmds.length, 3);
  assert.deepEqual(m.cmds[0], { text: "cmd one", elapsed: "1:01" });
  assert.equal(m.more, "js.hud.exec.more(1)");
  assert.equal(m.hint, "js.hud.exec.hint.group(4)");
  const one = tooltipModel(groupJobs([job({ lock_state: "queued", command: "x".repeat(80) })], NOW)[0]!, "lead", NOW, t);
  assert.equal(one.hint, "js.hud.exec.hint.single");
  assert.equal(one.cmds[0]!.text.length, 60);
  assert.equal(one.cmds[0]!.elapsed, "js.hud.exec.queued 1:00");
  assert.equal(fmtElapsed(3_726_000), "1:02:06");
});

test("controller schedules one precision timer, fires at the crossing and cancels when hidden", () => {
  let now = NOW, hidden = false, changes: ExecGroup[][] = [];
  const timers: { fn: () => void; ms: number; live: boolean }[] = [];
  const c = createController({
    onChange: (g) => changes.push(g), hidden: () => hidden, now: () => now,
    setTimer: (fn, ms) => { const h = { fn, ms, live: true }; timers.push(h); return h; },
    clearTimer: (h) => { (h as { live: boolean }).live = false; },
  });
  c.setJobs([job({ id: "a", started_at: NOW - 59_000 }), job({ id: "b", started_at: NOW - 30_000 })]);
  assert.equal(changes.length, 0);
  assert.equal(timers.filter((h) => h.live).length, 1);
  assert.equal(timers[0]!.ms, 1_000);
  now += 1_000;
  timers[0]!.live = false;
  timers[0]!.fn();
  assert.equal(changes.length, 1);
  assert.deepEqual(changes[0]!.map((g) => g.ids), [["a"]]);
  const live = timers.filter((h) => h.live);
  assert.equal(live.length, 1);
  assert.equal(live[0]!.ms, 29_000);
  hidden = true;
  c.sync();
  assert.equal(c.pending(), false);
  now += 40_000;
  hidden = false;
  c.sync();
  assert.equal(changes.length, 2);
  assert.deepEqual(changes[1]!.map((g) => g.ids), [["b", "a"]], "newest job is the primary");
  assert.equal(c.pending(), false);
  c.setJobs([job({ id: "a", started_at: NOW - 59_000 })]);
  assert.equal(changes.length, 3);
  c.setJobs([job({ id: "a", started_at: NOW - 59_000 })]);
  assert.equal(changes.length, 3, "unchanged groups do not re-render");
  c.setJobs([job({ id: "z", started_at: now - 10 })]);
  assert.equal(c.pending(), true);
  c.reset();
  assert.equal(c.pending(), false);
  assert.deepEqual(c.groups(), []);
  c.setJobs([]);
  assert.equal(c.pending(), false);
});
