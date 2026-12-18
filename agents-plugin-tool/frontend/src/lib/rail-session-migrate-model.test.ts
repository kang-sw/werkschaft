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
