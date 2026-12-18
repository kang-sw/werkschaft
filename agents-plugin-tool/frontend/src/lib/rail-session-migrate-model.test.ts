import test from "node:test";
import assert from "node:assert/strict";
import {
  applyRefusal,
  blockersFor,
  currentSelection,
  isCurrentSelection,
  migrationDropTarget,
  migrationEligible,
  migrationGate,
  migrationReasonKey,
  parsePreview,
  parseRefusal,
  parseResult,
  readyFor,
  reselectWorkspace,
  selectTarget,
  targetDisabledReason,
  targetFailureReason,
  targetRoot,
  worktreeLabel,
  worktreeSelectable,
} from "./rail-session-migrate-model.ts";
import type { MigrationPreview, MigrationSourceFacts, MigrationTarget } from "./rail-session-migrate-model.ts";
import {
  MIGRATION_NOTICE_SEEN_CAP,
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

function currentTargets(): MigrationTarget[] {
  return [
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
    { workspace: "/w/plain", name: "plain", repo: false, worktrees: [], current: true, default: "", disabled: "no_target" },
    { workspace: "/w/otherplain", name: "otherplain", repo: false, worktrees: [], current: false, default: "/w/otherplain", disabled: "" },
  ];
}

test("old preview without current_clone keeps the current worktree and plain root locked", () => {
  const old = preview();
  assert.equal(old.currentClone, false);
  assert.equal(old.jobID, "");
  assert.equal(old.status, "");
  assert.equal(old.preparing, false);
  assert.equal(worktreeSelectable(old.targets[0]!, "/w/alpha", "clone"), false);
  assert.deepEqual(selectTarget(old.targets, {}, "clone"), { workspace: "/w/alpha", worktree: "/w/alpha-feat" });
  assert.equal(targetRoot(old.targets, { workspace: "/w/alpha", worktree: "/w/alpha" }, "clone"), "");
  assert.equal(targetFailureReason(old.targets, { workspace: "/w/alpha", worktree: "/w/alpha" }, "clone"), "no_target");

  const oldPlain = preview({ targets: currentTargets() });
  assert.equal(oldPlain.currentClone, false);
  assert.equal(oldPlain.targets[2]?.current, true);
  assert.equal(targetDisabledReason(oldPlain.targets[2]!, "clone", oldPlain.currentClone), "no_target");
  assert.equal(selectTarget(oldPlain.targets, {}, "clone").workspace, "/w/alpha");
  assert.equal(selectTarget(oldPlain.targets, {}, "clone").worktree, "/w/alpha-feat");
  assert.equal(targetRoot(oldPlain.targets, { workspace: "/w/plain", worktree: "" }, "clone"), "");
  assert.equal(targetFailureReason(oldPlain.targets, { workspace: "/w/plain", worktree: "" }, "clone"), "no_target");
  assert.deepEqual(migrationGate(oldPlain, "clone", { workspace: "/w/plain", worktree: "" }, false, false), { ok: false, reason: "no_target" });
});

test("current_clone unlocks the current repo worktree and plain root for Clone only", () => {
  const targets = currentTargets();
  const p = preview({ current_clone: true, targets });
  assert.equal(p.currentClone, true);
  assert.equal(worktreeSelectable(targets[0]!, "/w/alpha", "clone", true), true);
  assert.equal(worktreeSelectable(targets[0]!, "/w/alpha", "move", true), false);
  assert.equal(targetDisabledReason(targets[0]!, "clone", true), "");
  assert.equal(targetDisabledReason(targets[0]!, "move", true), "");
  assert.equal(targetDisabledReason(targets[2]!, "clone", true), "");
  assert.equal(targetDisabledReason(targets[2]!, "move", true), "same_root");

  assert.deepEqual(currentSelection(p.targets), { workspace: "/w/alpha", worktree: "/w/alpha" });
  assert.equal(isCurrentSelection(p.targets, { workspace: "/w/alpha", worktree: "/w/alpha" }), true);
  assert.deepEqual(selectTarget(p.targets, {}, "clone", p.currentClone), { workspace: "/w/alpha", worktree: "/w/alpha" });
  assert.equal(targetRoot(p.targets, { workspace: "/w/alpha", worktree: "/w/alpha" }, "clone", true), "/w/alpha");
  assert.deepEqual(migrationGate(p, "clone", { workspace: "/w/alpha", worktree: "/w/alpha" }, false, false), { ok: true, reason: "" });

  const plainTargets = targets.filter((t) => t.workspace !== "/w/alpha");
  const plainPreview = preview({ current_clone: true, targets: plainTargets, move_ready: true, move_blockers: [] });
  assert.deepEqual(currentSelection(plainPreview.targets), { workspace: "/w/plain", worktree: "" });
  assert.deepEqual(selectTarget(plainPreview.targets, {}, "clone", true), { workspace: "/w/plain", worktree: "" });
  assert.equal(targetRoot(plainPreview.targets, { workspace: "/w/plain", worktree: "" }, "clone", true), "/w/plain");
  assert.deepEqual(migrationGate(plainPreview, "clone", { workspace: "/w/plain", worktree: "" }, false, false), { ok: true, reason: "" });
  assert.deepEqual(selectTarget(plainPreview.targets, {}, "move", true), { workspace: "/w/beta", worktree: "/w/beta" });

  const ready = preview({ current_clone: true, targets, move_ready: true, move_blockers: [] });
  for (const sel of [
    { workspace: "/w/alpha", worktree: "/w/alpha" },
    { workspace: "/w/plain", worktree: "" },
  ]) {
    assert.equal(targetRoot(ready.targets, sel, "move", true), "");
    assert.equal(targetFailureReason(ready.targets, sel, "move", true), "same_root");
    assert.deepEqual(migrationGate(ready, "move", sel, false, false), { ok: false, reason: "same_root" });
  }
  assert.equal(migrationReasonKey("same_root"), "js.rail.mig.same_root");
  assert.deepEqual(reselectWorkspace(targets, "/w/alpha", "move", true), { workspace: "/w/alpha", worktree: "/w/alpha-feat" });
  assert.deepEqual(reselectWorkspace(targets, "/w/alpha", "clone", true), { workspace: "/w/alpha", worktree: "/w/alpha" });
  assert.deepEqual(reselectWorkspace(targets, "/w/plain", "move", true), { workspace: "/w/plain", worktree: "" });
  assert.equal(targetRoot(targets, { workspace: "/w/plain", worktree: "" }, "move", true), "");
});

test("repo with only the current worktree reports same_root for Move and stays selectable for Clone", () => {
  const solo: MigrationTarget[] = [
    {
      workspace: "/w/solo",
      name: "solo",
      repo: true,
      worktrees: [{ path: "/w/solo", branch: "main", primary: true, current: true }],
      current: true,
      default: "",
      disabled: "no_target",
    },
  ];
  assert.equal(targetDisabledReason(solo[0]!, "clone", true), "");
  assert.equal(targetDisabledReason(solo[0]!, "move", true), "same_root");
  assert.equal(worktreeSelectable(solo[0]!, "/w/solo", "clone", true), true);
  assert.equal(worktreeSelectable(solo[0]!, "/w/solo", "move", true), false);
  assert.equal(targetRoot(solo, { workspace: "/w/solo", worktree: "/w/solo" }, "clone", true), "/w/solo");
  const ready = preview({ current_clone: true, targets: solo, move_ready: true, move_blockers: [] });
  assert.deepEqual(migrationGate(ready, "move", { workspace: "/w/solo", worktree: "/w/solo" }, false, false), { ok: false, reason: "same_root" });
  assert.equal(blockersFor(ready, "move").length, 0);
  assert.equal(readyFor(ready, "clone"), true);
});

test("explicit drop selections override in-place defaults and keep unadmitted targets unresolved", () => {
  const targets = currentTargets();
  const p = preview({ current_clone: true, targets, move_ready: true, move_blockers: [] });
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/beta", worktree: "/w/beta-wt" }, "clone", true), { workspace: "/w/beta", worktree: "/w/beta-wt" });
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/beta", worktree: "" }, "clone", true), { workspace: "/w/beta", worktree: "/w/beta" });
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/alpha", worktree: "/w/alpha-feat" }, "clone", true), { workspace: "/w/alpha", worktree: "/w/alpha-feat" });
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/alpha", worktree: "/w/alpha" }, "clone", true), { workspace: "/w/alpha", worktree: "/w/alpha" });
  assert.equal(targetRoot(p.targets, { workspace: "/w/alpha", worktree: "/w/alpha-feat" }, "clone", true), "/w/alpha-feat");
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/alpha", worktree: "/w/alpha" }, "move", true), { workspace: "/w/alpha", worktree: "/w/alpha-feat" });

  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/plain" }, "clone", true), { workspace: "/w/plain", worktree: "" });
  assert.equal(targetRoot(p.targets, { workspace: "/w/plain", worktree: "" }, "clone", true), "/w/plain");
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/plain" }, "move", true), { workspace: "/w/plain", worktree: "" });
  assert.equal(targetRoot(p.targets, { workspace: "/w/plain", worktree: "" }, "move", true), "");
  assert.deepEqual(migrationGate(p, "move", { workspace: "/w/plain", worktree: "" }, false, false), { ok: false, reason: "same_root" });
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/plain", worktree: "/w/plain/sub" }, "clone", true), { workspace: "", worktree: "" });
  assert.deepEqual(selectTarget(p.targets, { worktree: "/w/beta-wt" }, "clone", true), { workspace: "", worktree: "" });
  assert.deepEqual(selectTarget(p.targets, { workspace: "/w/missing" }, "clone", true), { workspace: "", worktree: "" });

  const unadmitted = selectTarget(p.targets, { workspace: "/w/beta", worktree: "/w/beta-unadmitted" }, "clone", true);
  assert.deepEqual(unadmitted, { workspace: "/w/beta", worktree: "" });
  assert.equal(targetRoot(p.targets, unadmitted, "clone", true), "");
  assert.equal(targetFailureReason(p.targets, unadmitted, "clone", true), "no_target");

  assert.deepEqual(migrationDropTarget(src(), { ws: "/w/plain", wt: "" }), { workspace: "/w/plain", worktree: "" });
  assert.deepEqual(migrationDropTarget(src({ ws: "/w/plain", wt: "" }), { ws: "/w/alpha", wt: "/w/alpha-feat" }), { workspace: "/w/alpha", worktree: "/w/alpha-feat" });
  assert.equal(migrationDropTarget(src(), { ws: "/w/alpha", wt: "/w/alpha" }), null);
  assert.equal(worktreeLabel({ path: "/w/beta-wt", branch: "", primary: false, current: false }), "beta-wt");
});

test("preview and result additive preparing fields stay backward compatible", () => {
  for (const status of ["preparing", "summarizing", "publishing"]) {
    const p = preview({ job_id: "job-1", status });
    assert.equal(p.jobID, "job-1");
    assert.equal(p.status, status);
    assert.equal(p.preparing, true);
  }
  assert.equal(preview({ job_id: "job-1" }).preparing, true, "job_id alone marks an active preparing job");
  assert.equal(preview({ job_id: "job-1", status: "completed" }).preparing, false);
  assert.equal(preview({ job_id: "job-1", status: "failed" }).preparing, false);
  assert.equal(preview({ job_id: "job-1", status: "canceled" }).preparing, false);
  assert.equal(preview().preparing, false);

  const asyncResult = parseResult({
    reply_id: "dest-a",
    mode: "clone",
    root: "/w/alpha",
    source_retired: false,
    url: "/s/dest-a",
    job_id: "job-1",
    status: "preparing",
  });
  assert.deepEqual(asyncResult, {
    replyID: "dest-a",
    mode: "clone",
    root: "/w/alpha",
    sourceRetired: false,
    url: "/s/dest-a",
    jobID: "job-1",
    status: "preparing",
    preparing: true,
  });
  assert.equal(parseResult({ reply_id: "dest-a", mode: "move", url: "/s/dest-a", job_id: "job-1", status: "completed" })?.preparing, false);
  const legacy = parseResult({ reply_id: "old-dest", mode: "clone", root: "/w/beta", source_retired: false, url: "/s/old-dest" });
  assert.equal(legacy?.preparing, false);
  assert.equal(legacy?.jobID, "");
  assert.equal(legacy?.status, "");
  assert.equal(legacy?.url, "/s/old-dest");

  const ineligible = parseRefusal({ error: "session is not ready", ineligible: "retired", blockers: [] });
  assert.deepEqual(ineligible, { error: "session is not ready", ineligible: "retired", blockers: [] });
  const legacyBlockers = parseRefusal({ error: "blocked", blockers: [{ kind: "children", count: 1, items: ["kid"] }] });
  assert.ok(legacyBlockers);
  const moved = applyRefusal(preview({ move_ready: true, move_blockers: [] }), "move", legacyBlockers);
  assert.equal(moved.moveReady, false);
  assert.deepEqual(moved.moveBlockers, [{ kind: "children", count: 1, items: ["kid"] }]);
  assert.equal(moved.cloneReady, true, "a clone-mode preview stays clone-ready after a Move refusal");
  assert.equal(parseRefusal({}), null);
  assert.equal(parseRefusal(null), null);
});

test("terminal notices cover fallback, failure, cancellation and stay quiet when baselined", () => {
  const preparing = railSnapshot([
    { "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-mode": "clone", "data-migration-status": "preparing", "data-migration-key": "rail.mig.preparing" },
  ]);
  const base = noticeTransitions({}, preparing, true);
  assert.deepEqual(base.notices, []);
  assert.deepEqual(base.seen, {}, "only terminal states are recorded");

  const fallbackDone = railSnapshot([
    { "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-destination": "dest-a", "data-migration-mode": "clone", "data-migration-status": "completed", "data-migration-key": "rail.mig.completed", "data-migration-fallback": "1" },
  ]);
  const done = noticeTransitions(base.seen, fallbackDone, false);
  assert.deepEqual(done.notices.map((n) => ({ status: n.status, fallback: n.fallback, keys: n.keys })), [
    { status: "completed", fallback: true, keys: ["rail.mig.completed", "rail.mig.fallback"] },
  ]);
  assert.deepEqual(noticeTransitions(done.seen, fallbackDone, false).notices, []);

  const failed = railSnapshot([], [
    { "data-migration-abort": "", "data-migration-job": "job-2", "data-migration-destination": "dest-b", "data-migration-mode": "move", "data-migration-status": "failed", text: "Failed" },
  ]);
  const failure = noticeTransitions(done.seen, failed, false);
  assert.deepEqual(failure.notices.map((n) => n.keys), [["rail.mig.failed"]]);
  assert.deepEqual(noticeTransitions(failure.seen, failed, false).notices, []);

  const canceled = railSnapshot([], [
    { "data-migration-abort": "", "data-migration-job": "job-3", "data-migration-destination": "dest-c", "data-migration-mode": "clone", "data-migration-status": "canceled", text: "Canceled" },
  ]);
  const cancel = noticeTransitions(failure.seen, canceled, false);
  assert.deepEqual(cancel.notices.map((n) => n.keys), [["rail.mig.canceled"]]);
  const baselineTerminal = noticeTransitions({}, fallbackDone, true);
  assert.deepEqual(baselineTerminal.notices, [], "opening a terminal page does not replay old notices");
  assert.equal(baselineTerminal.seen["job-1"], "completed|1");
});

test("notice bookkeeping stays bounded and keeps recently hidden terminal rows quiet", () => {
  let seen: Record<string, string> = {};
  const total = MIGRATION_NOTICE_SEEN_CAP + 20;
  for (let i = 0; i < total; i++) {
    const snap = railSnapshot([{
      "data-rid": "dest-" + i,
      "data-migration-job": "job-" + i,
      "data-migration-destination": "dest-" + i,
      "data-migration-mode": "clone",
      "data-migration-status": "completed",
      "data-migration-key": "rail.mig.completed",
    }]);
    const out = noticeTransitions(seen, snap, false);
    assert.equal(out.notices.length, 1, "a new terminal job still notifies");
    seen = out.seen;
  }
  assert.equal(Object.keys(seen).length, MIGRATION_NOTICE_SEEN_CAP, "seen signatures stay capped over a long-lived page");
  const latest = "job-" + (total - 1);
  assert.ok(seen[latest], "the most recent terminal job stays recorded");

  const hidden = noticeTransitions(seen, railSnapshot([]), false);
  assert.deepEqual(hidden.notices, []);
  assert.equal(Object.keys(hidden.seen).length, MIGRATION_NOTICE_SEEN_CAP);
  const reappeared = noticeTransitions(hidden.seen, railSnapshot([{
    "data-rid": "dest-" + (total - 1),
    "data-migration-job": latest,
    "data-migration-destination": "dest-" + (total - 1),
    "data-migration-mode": "clone",
    "data-migration-status": "completed",
    "data-migration-key": "rail.mig.completed",
  }]), false);
  assert.deepEqual(reappeared.notices, [], "a temporarily hidden row does not notify twice");
});

test("completed Move source keeps its destination link when a later snapshot lacks a matching row", () => {
  const page = pageState({
    forSource: true,
    mode: "move",
    source: "lead-a",
    destination: "dest-a",
    job: "job-1",
    status: "completed",
    key: "rail.mig.moved",
    active: false,
  });
  const unrelated = planPlaceholder(page, railSnapshot([{
    "data-rid": "lead-b",
    "data-migration-job": "job-9",
    "data-migration-destination": "dest-b",
    "data-migration-mode": "clone",
    "data-migration-status": "summarizing",
    "data-migration-key": "rail.mig.summarizing",
    "data-migration-active": "1",
  }]));
  assert.equal(unrelated.reload, false);
  assert.equal(unrelated.status, "completed");
  assert.equal(unrelated.key, "rail.mig.moved");
  assert.equal(unrelated.forSource, true);
  assert.equal(unrelated.destination, "dest-a");
  assert.equal(unrelated.showOpen, true);
  assert.equal(unrelated.url, "/s/dest-a");

  const empty = planPlaceholder(page, railSnapshot([]));
  assert.equal(empty.showOpen, true);
  assert.equal(empty.url, "/s/dest-a");

  const failed = planPlaceholder(
    pageState({ ...page, status: "failed", key: "rail.mig.failed", active: false }),
    railSnapshot([]),
  );
  assert.equal(failed.showOpen, false, "only completed source views keep the destination link");
});

test("retried Move on the same source does not bind a new job to the stale view or old abort", () => {
  const oldPage = pageState({
    forSource: true,
    mode: "move",
    source: "lead-a",
    destination: "dest-a",
    job: "job-1",
    status: "preparing",
  });
  const oldAbort = {
    "data-migration-abort": "",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "move",
    "data-migration-status": "canceled",
    text: "Canceled",
  };
  const newActiveRow = {
    "data-rid": "lead-a",
    "data-migration-job": "job-2",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-b",
    "data-migration-mode": "move",
    "data-migration-status": "summarizing",
    "data-migration-key": "rail.mig.summarizing",
    "data-migration-active": "1",
    "data-migration-for-source": "1",
  };

  const staleView = planPlaceholder(oldPage, railSnapshot([newActiveRow]));
  assert.equal(staleView.status, "preparing", "a new job row does not overwrite the old view job");
  assert.equal(staleView.job, "job-1");
  assert.equal(staleView.destination, "dest-a");
  assert.equal(staleView.showOpen, false);

  const oldCanceled = planPlaceholder(oldPage, railSnapshot([newActiveRow], [oldAbort]));
  assert.equal(oldCanceled.status, "canceled", "old abort stays on the old job view");
  assert.equal(oldCanceled.job, "job-1");
  assert.equal(oldCanceled.destination, "dest-a");
  assert.equal(oldCanceled.showOpen, false);

  const newPage = pageState({
    forSource: true,
    mode: "move",
    source: "lead-a",
    destination: "dest-b",
    job: "job-2",
    status: "preparing",
  });
  const newActive = planPlaceholder(newPage, railSnapshot([newActiveRow], [oldAbort]));
  assert.equal(newActive.status, "summarizing", "the old abort is not presented in the new job");
  assert.equal(newActive.key, "rail.mig.summarizing");
  assert.equal(newActive.job, "job-2");
  assert.equal(newActive.destination, "dest-b");
  assert.equal(newActive.showOpen, false);

  const sameDestinationAbort = planPlaceholder(newPage, railSnapshot([], [{
    ...oldAbort,
    "data-migration-destination": "dest-b",
    "data-migration-status": "failed",
    text: "Failed",
  }]));
  assert.equal(sameDestinationAbort.status, "preparing", "a different job id is not a match even at the same destination");

  const newCompletedRow = {
    ...newActiveRow,
    "data-migration-status": "completed",
    "data-migration-key": "rail.mig.moved",
  };
  const done = planPlaceholder(newPage, railSnapshot([newCompletedRow], [oldAbort]));
  assert.equal(done.status, "completed");
  assert.equal(done.key, "rail.mig.moved");
  assert.equal(done.job, "job-2");
  assert.equal(done.destination, "dest-b");
  assert.equal(done.showOpen, true);
  assert.equal(done.url, "/s/dest-b");
});

test("viewed Move source plans follow active, moved fallback and aborted states in place", () => {
  const page = pageState({ forSource: true, mode: "move", destination: "dest-a", source: "lead-a" });
  const active = planPlaceholder(page, railSnapshot([
    { "data-rid": "lead-a", "data-migration-job": "job-1", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "move", "data-migration-status": "summarizing", "data-migration-key": "rail.mig.summarizing", "data-migration-active": "1", "data-migration-for-source": "1" },
  ]));
  assert.equal(active.reload, false);
  assert.equal(active.status, "summarizing");
  assert.equal(active.key, "rail.mig.summarizing");
  assert.equal(active.forSource, true);
  assert.equal(active.showOpen, false);
  assert.equal(active.url, "");

  const moved = planPlaceholder(page, railSnapshot([
    { "data-rid": "lead-a", "data-migration-job": "job-1", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "move", "data-migration-status": "completed", "data-migration-key": "rail.mig.moved", "data-migration-fallback": "1", "data-migration-for-source": "1" },
  ]));
  assert.equal(moved.reload, false);
  assert.equal(moved.status, "completed");
  assert.equal(moved.key, "rail.mig.moved");
  assert.equal(moved.fallback, true);
  assert.equal(moved.showOpen, true);
  assert.equal(moved.url, "/s/dest-a");

  const viaDestination = planPlaceholder(page, railSnapshot([
    { "data-rid": "dest-a", "data-migration-job": "job-1", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "move", "data-migration-status": "completed", "data-migration-key": "rail.mig.completed", "data-migration-fallback": "1" },
  ]));
  assert.equal(viaDestination.reload, false);
  assert.equal(viaDestination.key, "rail.mig.moved");
  assert.equal(viaDestination.fallback, true);
  assert.equal(viaDestination.showOpen, true);
  assert.equal(viaDestination.url, "/s/dest-a");

  const failed = planPlaceholder(page, railSnapshot([], [
    { "data-migration-abort": "", "data-migration-job": "job-1", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "move", "data-migration-status": "failed", text: "Failed" },
  ]));
  assert.equal(failed.reload, false);
  assert.equal(failed.status, "failed");
  assert.equal(failed.key, "rail.mig.failed");
  assert.equal(failed.showOpen, false);
  assert.equal(failed.forSource, true);

  const canceled = planPlaceholder(page, railSnapshot([], [
    { "data-migration-abort": "", "data-migration-job": "job-1", "data-migration-source": "lead-a", "data-migration-destination": "dest-a", "data-migration-mode": "move", "data-migration-status": "canceled", text: "Canceled" },
  ]));
  assert.equal(canceled.status, "canceled");
  assert.equal(canceled.key, "rail.mig.canceled");
  assert.equal(canceled.showOpen, false);
});

test("readPageState reads source/fallback flags and empty pages, and client keys include moved/fallback", () => {
  const section = attrEl({
    "data-migration-status": "completed",
    "data-migration-key": "rail.mig.moved",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "move",
    "data-migration-fallback": "1",
    "data-migration-for-source": "1",
  });
  const doc = {
    documentElement: attrEl({}),
    querySelector(selector: string) { return selector === "#migration-state" ? section : null; },
  } as unknown as Pick<Document, "documentElement" | "querySelector">;
  const state = readPageState(doc);
  assert.equal(state.present, true);
  assert.equal(state.placeholder, false);
  assert.equal(state.status, "completed");
  assert.equal(state.fallback, true);
  assert.equal(state.forSource, true);
  assert.equal(state.mode, "move");
  const empty = readPageState({
    documentElement: attrEl({ "data-migration-placeholder": "1" }),
    querySelector() { return null; },
  } as unknown as Pick<Document, "documentElement" | "querySelector">);
  assert.equal(empty.present, false);
  assert.equal(empty.placeholder, true);
  assert.equal(empty.status, "");
  assert.equal(clientMigrationKey("rail.mig.fallback"), "js.rail.mig.fallback");
  assert.equal(clientMigrationKey("rail.mig.moved"), "js.rail.mig.moved");
  assert.equal(clientMigrationKey("rail.mig.completed"), "js.rail.mig.completed");
});
