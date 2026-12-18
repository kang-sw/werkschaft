import test from "node:test";
import assert from "node:assert/strict";
import {
  applyRefusal,
  migrationDropTarget,
  migrationEligible,
  migrationGate,
  migrationReasonKey,
  parsePreview,
  parseRefusal,
  parseResult,
  selectTarget,
  targetRoot,
} from "./rail-session-migrate-model.ts";
import type { MigrationPreview, MigrationSourceFacts } from "./rail-session-migrate-model.ts";
import {
  clientMigrationKey,
  mergeRowSnapshot,
  noticeTransitions,
  planPlaceholder,
  readAbortState,
  readPageState,
  readRowState,
} from "./rail-session-migrate-state.ts";
import type { MigrationPageState, MigrationRailSnapshot } from "./rail-session-migrate-state.ts";

function src(over: Partial<MigrationSourceFacts> = {}): MigrationSourceFacts {
  return {
    rid: "lead-a",
    local: true,
    hosted: true,
    child: false,
    retired: false,
    section: "active",
    ws: "/w/alpha",
    wt: "/w/alpha",
    ...over,
  };
}

function previewJSON(over: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    reply_id: "lead-a",
    root: "/w/alpha",
    label: "Lead A",
    eligible: true,
    clone_ready: true,
    clone_blockers: [],
    move_ready: false,
    move_blockers: [{ kind: "exec", count: 2, items: ["job-1", "job-2"] }],
    targets: [
      {
        workspace: "/w/alpha",
        name: "alpha",
        repo: true,
        worktrees: [
          { path: "/w/alpha", branch: "main", primary: true, current: true },
          { path: "/w/alpha-feat", branch: "feat", primary: false, current: false },
        ],
        current: true,
        default: "/w/alpha-feat",
        disabled: "",
      },
      {
        workspace: "/w/beta",
        name: "beta",
        repo: true,
        worktrees: [
          { path: "/w/beta", branch: "main", primary: true, current: false },
          { path: "/w/beta-wt", branch: "wt", primary: false, current: false },
        ],
        current: false,
        default: "/w/beta",
        disabled: "",
      },
      { workspace: "/w/plain", name: "plain", repo: false, current: false, default: "/w/plain", disabled: "" },
      { workspace: "/w/gone", name: "gone", repo: false, current: false, default: "", disabled: "no_target" },
    ],
    ...over,
  };
}

function preview(over: Record<string, unknown> = {}): MigrationPreview {
  const p = parsePreview(previewJSON(over));
  assert.ok(p);
  return p;
}

test("eligibility: hosted live top-level leads on the local browser only", () => {
  assert.equal(migrationEligible(src()), true);
  assert.equal(migrationEligible(src({ hosted: false })), false, "a CLI row is refused");
  assert.equal(migrationEligible(src({ child: true })), false, "a child row is refused");
  assert.equal(migrationEligible(src({ retired: true })), false, "a retired row is refused");
  assert.equal(migrationEligible(src({ section: "arch" })), false, "an archived row is refused");
  assert.equal(migrationEligible(src({ local: false })), false, "a remote browser is refused");
  assert.equal(migrationEligible(src({ rid: "" })), false);
  assert.equal(migrationEligible(null), false);
});

test("drop target: another workspace takes the drop, with its worktree when over one", () => {
  assert.deepEqual(migrationDropTarget(src(), { ws: "/w/beta", wt: "" }), { workspace: "/w/beta", worktree: "" });
  assert.deepEqual(migrationDropTarget(src(), { ws: "/w/beta", wt: "/w/beta-wt" }), { workspace: "/w/beta", worktree: "/w/beta-wt" });
});

test("drop target: another worktree of its own workspace takes the drop", () => {
  assert.deepEqual(migrationDropTarget(src(), { ws: "/w/alpha", wt: "/w/alpha-feat" }), { workspace: "/w/alpha", worktree: "/w/alpha-feat" });
});

test("drop target: the row's own group stays the same-group layout path", () => {
  assert.equal(migrationDropTarget(src(), { ws: "/w/alpha", wt: "/w/alpha" }), null, "own worktree");
  assert.equal(migrationDropTarget(src(), { ws: "/w/alpha", wt: "" }), null, "own workspace bar");
  assert.equal(migrationDropTarget(src({ wt: "" }), { ws: "/w/alpha", wt: "" }), null, "own plain folder");
  assert.equal(migrationDropTarget(src(), { ws: "", wt: "" }), null, "outside any workspace");
});

test("drop target: non-admitted worktrees are refused", () => {
  assert.equal(migrationDropTarget(src(), { ws: "/w/beta", wt: "/w/beta-pend", wtAdmitted: false }), null, "other workspace pending/rejected");
  assert.equal(migrationDropTarget(src(), { ws: "/w/alpha", wt: "/w/alpha-pend", wtAdmitted: false }), null, "own workspace pending/rejected");
  assert.deepEqual(migrationDropTarget(src(), { ws: "/w/beta", wt: "/w/beta-wt", wtAdmitted: true }), { workspace: "/w/beta", worktree: "/w/beta-wt" });
});

test("drop target: ineligible rows keep the refused cross-group path", () => {
  const over = { ws: "/w/beta", wt: "/w/beta" };
  for (const s of [src({ hosted: false }), src({ child: true }), src({ retired: true }), src({ local: false })]) {
    assert.equal(migrationDropTarget(s, over), null);
  }
});

test("parsePreview reads the route shape, plain folders without worktrees", () => {
  const p = preview();
  assert.equal(p.replyID, "lead-a");
  assert.equal(p.moveReady, false);
  assert.equal(p.cloneReady, true);
  assert.deepEqual(p.moveBlockers, [{ kind: "exec", count: 2, items: ["job-1", "job-2"] }]);
  assert.equal(p.targets.length, 4);
  assert.equal(p.targets[2]?.repo, false);
  assert.deepEqual(p.targets[2]?.worktrees, []);
  assert.equal(p.targets[3]?.disabled, "no_target");
  assert.equal(parsePreview({}), null);
  const off = preview({ eligible: false, ineligible: "child", move_ready: true, clone_ready: true });
  assert.equal(off.moveReady, false, "an ineligible source is never ready");
  assert.equal(off.cloneReady, false);
});

test("selectTarget preselects the drop target, else the workspace default", () => {
  const p = preview();
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/beta", worktree: "/w/beta-wt" }), { workspace: "/w/beta", worktree: "/w/beta-wt" });
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/beta", worktree: "" }), { workspace: "/w/beta", worktree: "/w/beta" });
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/alpha", worktree: "/w/alpha" }), { workspace: "/w/alpha", worktree: "/w/alpha-feat" }, "the current worktree is not selectable");
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/beta", worktree: "/w/beta-unadmitted" }), { workspace: "/w/beta", worktree: "" }, "an unlisted worktree stays unselected instead of falling back to default");
  assert.deepEqual(migrationGate(p, "clone", { workspace: "/w/beta", worktree: "" }, false, false), { ok: false, reason: "no_target" }, "an unselected repo worktree hits no_target");
  assert.deepEqual(selectTarget(p.targets, {}), { workspace: "/w/alpha", worktree: "/w/alpha-feat" });
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/plain" }), { workspace: "/w/plain", worktree: "" });
  assert.equal(targetRoot(p.targets, { workspace: "/w/plain", worktree: "" }), "/w/plain");
  assert.equal(targetRoot(p.targets, { workspace: "/w/gone", worktree: "" }), "");
  assert.equal(targetRoot(p.targets, { workspace: "/w/alpha", worktree: "/w/alpha" }), "");
});

test("gate: Move stays off while move_ready is false, Clone goes when clone_ready", () => {
  const p = preview();
  const sel = { workspace: "/w/beta", worktree: "/w/beta" };
  assert.deepEqual(migrationGate(p, "move", sel, false, false), { ok: false, reason: "blocked" });
  assert.deepEqual(migrationGate(p, "clone", sel, false, false), { ok: true, reason: "" });
  assert.deepEqual(migrationGate(p, "clone", sel, true, false), { ok: false, reason: "busy" });
  assert.deepEqual(migrationGate(p, "clone", { workspace: "/w/gone", worktree: "" }, false, false), { ok: false, reason: "no_target" });
  assert.deepEqual(migrationGate(null, "clone", sel, false, false), { ok: false, reason: "loading" });
  assert.deepEqual(migrationGate(null, "clone", sel, false, true), { ok: false, reason: "error" });
  const ready = preview({ move_ready: true, move_blockers: [] });
  assert.deepEqual(migrationGate(ready, "move", sel, false, false), { ok: true, reason: "" });
});

test("refusals fold into the preview; results and reason keys read back", () => {
  const p = preview({ move_ready: true, move_blockers: [] });
  const r = parseRefusal({ error: "blocked", blockers: [{ kind: "mail", count: 1 }] });
  assert.ok(r);
  const next = applyRefusal(p, "move", r);
  assert.equal(next.moveReady, false);
  assert.deepEqual(next.moveBlockers, [{ kind: "mail", count: 1, items: [] }]);
  assert.equal(next.cloneReady, true);
  const gone = applyRefusal(p, "clone", { error: "", ineligible: "retired", blockers: [] });
  assert.equal(gone.eligible, false);
  assert.equal(gone.ineligible, "retired");
  assert.deepEqual(parseResult({ reply_id: "new-b", mode: "move", root: "/w/beta", source_retired: true, url: "/s/new-b" }), {
    replyID: "new-b",
    mode: "move",
    root: "/w/beta",
    sourceRetired: true,
    url: "/s/new-b",
    jobID: "",
    status: "",
    preparing: false,
  });
  assert.equal(parseResult({ reply_id: "x y", url: "https://elsewhere" })?.url, "/s/x%20y", "only a same-page /s/ url is followed");
  assert.equal(migrationReasonKey("exec"), "js.rail.mig.exec");
  assert.equal(migrationReasonKey("mail"), "js.rail.mig.mail");
  assert.equal(migrationReasonKey("mail_capacity"), "js.rail.mig.mail_capacity");
  assert.equal(migrationReasonKey("nonsense"), "js.rail.mig.blocked");

  const capPreview = preview({ move_ready: false, move_blockers: [{ kind: "mail_capacity", count: 201 }] });
  assert.equal(capPreview.moveReady, false);
  assert.equal(capPreview.cloneReady, true);
  assert.deepEqual(capPreview.moveBlockers, [{ kind: "mail_capacity", count: 201, items: [] }]);

  const capRefusal = parseRefusal({ error: "drain backlog", blockers: [{ kind: "mail_capacity", count: 201 }] });
  assert.ok(capRefusal);
  const afterCap = applyRefusal(p, "move", capRefusal);
  assert.equal(afterCap.moveReady, false);
  assert.equal(afterCap.cloneReady, true);
  assert.deepEqual(afterCap.moveBlockers, [{ kind: "mail_capacity", count: 201, items: [] }]);
  assert.deepEqual(migrationGate(afterCap, "move", { workspace: "/w/beta", worktree: "/w/beta" }, false, false), { ok: false, reason: "blocked" });
  assert.deepEqual(migrationGate(afterCap, "clone", { workspace: "/w/beta", worktree: "/w/beta" }, false, false), { ok: true, reason: "" });
});

function attrEl(attrs: Record<string, string>, text = "") {
  return {
    getAttribute(name: string) { return Object.prototype.hasOwnProperty.call(attrs, name) ? attrs[name] ?? null : null; },
    hasAttribute(name: string) { return Object.prototype.hasOwnProperty.call(attrs, name); },
    textContent: text,
  };
}

function railSnapshot(rows: Array<Record<string, string>> = [], aborts: Array<Record<string, string>> = []): MigrationRailSnapshot {
  return {
    rows: rows.map((attrs) => readRowState(attrEl(attrs))).filter((row): row is NonNullable<typeof row> => !!row),
    aborts: aborts.map((attrs) => readAbortState(attrEl(attrs, attrs.text ?? ""))).filter((a): a is NonNullable<typeof a> => !!a),
  };
}

function pageState(over: Partial<MigrationPageState> = {}): MigrationPageState {
  return {
    present: true,
    placeholder: true,
    status: "preparing",
    key: "rail.mig.preparing",
    fallback: false,
    active: true,
    forSource: false,
    job: "job-1",
    source: "lead-a",
    destination: "dest-a",
    mode: "clone",
    ...over,
  };
}

test("migration rail state reads row and abort attributes and status keys", () => {
  const row = readRowState(attrEl({
    "data-rid": "dest-a",
    "data-migration-status": "preparing",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "clone",
    "data-migration-key": "rail.mig.preparing",
    "data-migration-active": "1",
  }));
  assert.deepEqual(row, {
    rid: "dest-a",
    job: "job-1",
    source: "lead-a",
    destination: "dest-a",
    mode: "clone",
    status: "preparing",
    key: "rail.mig.preparing",
    fallback: false,
    forSource: false,
    active: true,
    url: "/s/dest-a",
  });
  assert.equal(readRowState(attrEl({ "data-rid": "plain" })), null);
  const abort = readAbortState(attrEl({
    "data-migration-abort": "",
    "data-migration-job": "job-fail",
    "data-migration-destination": "faildest",
    "data-migration-source": "lead-a",
    "data-migration-mode": "clone",
    "data-migration-status": "failed",
  }, "Failed"));
  assert.deepEqual(abort, {
    job: "job-fail",
    source: "lead-a",
    destination: "faildest",
    mode: "clone",
    status: "failed",
    text: "Failed",
  });
  assert.equal(readAbortState(attrEl({ "data-migration-status": "failed" })), null);
});

test("migration notices fire once on terminal transitions and keep the baseline quiet", () => {
  const baseline = noticeTransitions({}, railSnapshot([{ "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-mode": "clone", "data-migration-status": "preparing", "data-migration-key": "rail.mig.preparing" }]), true);
  assert.deepEqual(baseline.notices, []);
  const done = railSnapshot([{ "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-mode": "clone", "data-migration-status": "completed", "data-migration-key": "rail.mig.completed", "data-migration-fallback": "1" }]);
  const first = noticeTransitions(baseline.seen, done, false);
  assert.equal(first.notices.length, 1);
  assert.deepEqual(first.notices[0]?.keys, ["rail.mig.completed", "rail.mig.fallback"]);
  assert.equal(first.notices[0]?.fallback, true);
  const repeat = noticeTransitions(first.seen, done, false);
  assert.deepEqual(repeat.notices, []);
  const aborted = noticeTransitions(repeat.seen, railSnapshot([], [{ "data-migration-abort": "", "data-migration-job": "job-2", "data-migration-destination": "faildest", "data-migration-mode": "move", "data-migration-status": "failed" }]), false);
  assert.deepEqual(aborted.notices.map((n) => n.keys), [["rail.mig.failed"]]);
});

test("a Move completion notices once even when source and destination rows both change", () => {
  const snap = railSnapshot([
    { "data-rid": "dest-a", "data-migration-job": "job-move", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "move", "data-migration-status": "completed", "data-migration-key": "rail.mig.completed" },
    { "data-rid": "lead-a", "data-migration-job": "job-move", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "move", "data-migration-status": "completed", "data-migration-key": "rail.mig.moved", "data-migration-for-source": "1" },
  ]);
  const out = noticeTransitions({}, snap, false);
  assert.equal(out.notices.length, 1);
  assert.deepEqual(out.notices[0]?.keys, ["rail.mig.moved"]);
});

test("keyed rail rows merge into the full snapshot by order and keep abort notices", () => {
  const previous = railSnapshot([
    { "data-rid": "a", "data-migration-status": "preparing", "data-migration-job": "j1" },
    { "data-rid": "b" },
  ], [{ "data-migration-abort": "", "data-migration-job": "j0", "data-migration-status": "canceled" }]);
  const changed = railSnapshot([{ "data-rid": "b", "data-migration-status": "completed", "data-migration-key": "rail.mig.completed", "data-migration-job": "j2" }]);
  const next = mergeRowSnapshot(previous, ["b", "a"], changed.rows);
  assert.deepEqual(next.rows.map((r) => r.rid), ["b", "a"]);
  assert.equal(next.rows[0]?.status, "completed");
  assert.equal(next.aborts.length, 1);
  const two = railSnapshot([
    { "data-rid": "a", "data-migration-status": "preparing", "data-migration-job": "j1" },
    { "data-rid": "b", "data-migration-status": "summarizing", "data-migration-job": "j1" },
  ]);
  const dropped = mergeRowSnapshot(two, ["a"], [], ["b"]);
  assert.deepEqual(dropped.rows.map((r) => r.rid), ["a"]);
  const retired = mergeRowSnapshot(two, ["b"], [], ["a"]);
  assert.deepEqual(retired.rows.map((r) => r.rid), ["b"]);
});

test("placeholder plan updates live status and only reloads once the preparing destination is indexed", () => {
  const page = pageState();
  const active = planPlaceholder(page, railSnapshot([{ "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "clone", "data-migration-status": "summarizing", "data-migration-key": "rail.mig.summarizing", "data-migration-active": "1" }]));
  assert.equal(active.reload, false);
  assert.equal(active.status, "summarizing");
  assert.equal(active.key, "rail.mig.summarizing");
  const interim = planPlaceholder(page, railSnapshot([{ "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-mode": "clone", "data-migration-status": "completed", "data-migration-key": "rail.mig.completed", "data-migration-fallback": "1" }]));
  assert.equal(interim.reload, false);
  assert.equal(interim.status, "completed");
  assert.equal(interim.fallback, true);
  const indexed = planPlaceholder(page, railSnapshot([{ "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-mode": "clone", "data-migration-status": "completed" }]));
  assert.equal(indexed.reload, true);
  const indexedFallback = planPlaceholder(page, railSnapshot([{ "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-mode": "clone", "data-migration-status": "completed", "data-migration-fallback": "1" }]));
  assert.equal(indexedFallback.reload, true, "an indexed fallback destination hands off to the real session page");
  assert.equal(indexedFallback.status, "completed");
  assert.equal(indexedFallback.key, "rail.mig.completed");
  assert.equal(indexedFallback.fallback, true, "the fallback notice is preserved across handoff");
  const normalFallback = planPlaceholder(
    pageState({ placeholder: false }),
    railSnapshot([{ "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-mode": "clone", "data-migration-status": "completed", "data-migration-fallback": "1" }]),
  );
  assert.equal(normalFallback.reload, false, "only a placeholder page reloads on indexed completion");
  assert.equal(normalFallback.key, "rail.mig.completed");
  assert.equal(normalFallback.fallback, true);
  const failed = planPlaceholder(page, railSnapshot([], [{ "data-migration-abort": "", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-source": "lead-a", "data-migration-mode": "clone", "data-migration-status": "failed" }]));
  assert.equal(failed.reload, false);
  assert.equal(failed.status, "failed");
  assert.equal(failed.key, "rail.mig.failed");
  const canceled = planPlaceholder(page, railSnapshot([], [{ "data-migration-abort": "", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-source": "lead-a", "data-migration-mode": "move", "data-migration-status": "canceled" }]));
  assert.equal(canceled.status, "canceled");
  assert.equal(canceled.key, "rail.mig.canceled");
});

test("source placeholder plan shows the in-place destination link without navigating", () => {
  const page = pageState({ forSource: true, mode: "move", destination: "dest-a", source: "lead-a", status: "preparing" });
  const active = planPlaceholder(page, railSnapshot([{ "data-rid": "lead-a", "data-migration-job": "job-1", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "move", "data-migration-status": "summarizing", "data-migration-key": "rail.mig.summarizing", "data-migration-active": "1", "data-migration-for-source": "1" }]));
  assert.equal(active.status, "summarizing");
  assert.equal(active.showOpen, false);
  const done = planPlaceholder(page, railSnapshot([{ "data-rid": "lead-a", "data-migration-job": "job-1", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "move", "data-migration-status": "completed", "data-migration-key": "rail.mig.moved", "data-migration-for-source": "1" }]));
  assert.equal(done.reload, false);
  assert.equal(done.status, "completed");
  assert.equal(done.key, "rail.mig.moved");
  assert.equal(done.showOpen, true);
  assert.equal(done.url, "/s/dest-a");
});

test("live status keys translate through the page wsT table", () => {
  assert.equal(clientMigrationKey("rail.mig.summarizing"), "js.rail.mig.summarizing");
  assert.equal(clientMigrationKey("rail.mig.open"), "js.rail.mig.open");
  assert.equal(clientMigrationKey("js.rail.mig.done.clone"), "js.rail.mig.done.clone");
});

test("readPageState reads the placeholder marker and section attributes", () => {
  const section = attrEl({
    "data-migration-status": "preparing",
    "data-migration-key": "rail.mig.preparing",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "clone",
    "data-migration-placeholder": "1",
    "data-migration-active": "1",
  });
  const doc = {
    documentElement: attrEl({ "data-migration-placeholder": "1" }),
    querySelector(selector: string) { return selector === "#migration-state" ? section : null; },
  } as unknown as Pick<Document, "documentElement" | "querySelector">;
  const state = readPageState(doc);
  assert.equal(state.placeholder, true);
  assert.equal(state.present, true);
  assert.equal(state.status, "preparing");
  assert.equal(state.key, "rail.mig.preparing");
  assert.equal(state.destination, "dest-a");
  assert.equal(state.active, true);
});
