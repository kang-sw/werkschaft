import test from "node:test";
import assert from "node:assert/strict";
import {
  VIRTUAL_GROUP_DELETE_HOLD_MS,
  VIRTUAL_GROUP_NAME_MAX,
  VIRTUAL_HOLD_MS,
  VIRTUAL_VIEW_STORAGE_KEY,
  VirtualHoldModel,
  classifyAssignmentEligibility,
  groupOrderAfterMove,
  groupRowsByGroup,
  moveBeforeAfter,
  orderGroups,
  orderMembers,
  originParts,
  parseVirtualViewMode,
  serializeVirtualViewMode,
  trimGroupName,
  validateGroupName,
  validGroupName,
} from "./rail-virtual-groups-model.ts";

test("virtual view mode defaults OFF and round-trips per-browser storage", () => {
  assert.equal(VIRTUAL_VIEW_STORAGE_KEY, "ws.dashboard.railVirtualView");
  assert.equal(parseVirtualViewMode(null), false);
  assert.equal(parseVirtualViewMode(undefined), false);
  assert.equal(parseVirtualViewMode("off"), false);
  assert.equal(parseVirtualViewMode("garbage"), false);
  assert.equal(parseVirtualViewMode(serializeVirtualViewMode(true)), true);
  assert.equal(parseVirtualViewMode(serializeVirtualViewMode(false)), false);
  assert.equal(serializeVirtualViewMode(true), "on");
  assert.equal(serializeVirtualViewMode(false), "off");
});

test("group names trim, enforce 1-28 runes and unique case-insensitive names", () => {
  assert.equal(VIRTUAL_GROUP_NAME_MAX, 28);
  assert.equal(trimGroupName("  Alpha  "), "Alpha");
  assert.equal(validGroupName("   "), false);
  assert.equal(validGroupName("a".repeat(28)), true);
  assert.equal(validGroupName("a".repeat(29)), false);
  assert.equal(validGroupName("가".repeat(28)), true);
  assert.equal(validGroupName("bad\u0007name"), false);
  assert.equal(validateGroupName("Alpha", ["alpha"]), "duplicate");
  assert.equal(validateGroupName("Alpha", ["beta"], "Alpha"), "");
  assert.equal(validateGroupName("", []), "name");
  assert.equal(validateGroupName("  Good  ", ["Other"]), "");
});

test("origin parts use short folder, full path tooltip, and omit detached branches", () => {
  assert.deepEqual(originParts("repo", "/w/repo", "main"), {
    folder: "repo",
    branch: "main",
    tooltip: "/w/repo | main",
  });
  assert.deepEqual(originParts("", "/w/plain/notes", ""), {
    folder: "notes",
    branch: "",
    tooltip: "/w/plain/notes",
  });
  assert.deepEqual(originParts("repo", "/w/repo", "  "), {
    folder: "repo",
    branch: "",
    tooltip: "/w/repo",
  });
});

test("root eligibility refuses unknown, child, ended/archived and unadmitted rows", () => {
  const base = { known: true, live: true, archived: false, child: false, workspaceAdmitted: true, worktreeAdmitted: true };
  assert.equal(classifyAssignmentEligibility(base), "");
  assert.equal(classifyAssignmentEligibility({ ...base, known: false }), "unknown");
  assert.equal(classifyAssignmentEligibility({ ...base, child: true }), "child");
  assert.equal(classifyAssignmentEligibility({ ...base, live: false }), "ended");
  assert.equal(classifyAssignmentEligibility({ ...base, archived: true }), "ended");
  assert.equal(classifyAssignmentEligibility({ ...base, workspaceAdmitted: false }), "unadmitted");
  assert.equal(classifyAssignmentEligibility({ ...base, worktreeAdmitted: false }), "unadmitted");
});

test("group and member ordering helpers keep stored positions and stable moves", () => {
  assert.deepEqual(moveBeforeAfter(["a", "b", "c"], "c", "a", false), ["c", "a", "b"]);
  assert.deepEqual(moveBeforeAfter(["a", "b", "c"], "a", "b", true), ["b", "a", "c"]);
  assert.deepEqual(moveBeforeAfter(["a", "b"], "a", "a", false), ["a", "b"]);
  assert.deepEqual(groupOrderAfterMove(["a", "b"], "a", "missing", false), ["a", "b"]);
  const groups = orderGroups([
    { id: "b", name: "B", position: 1 },
    { id: "a", name: "A", position: 0 },
  ]);
  assert.deepEqual(groups.map((g) => g.id), ["a", "b"]);
  const rows = orderMembers([
    { rid: "r2", groupId: "a", position: 1 },
    { rid: "r1", groupId: "a", position: 0 },
    { rid: "r3", groupId: "ghost", position: 0 },
  ]);
  assert.deepEqual(rows.map((r) => r.rid), ["r1", "r3", "r2"]);
  const map = groupRowsByGroup(groups, rows);
  assert.deepEqual([...map.keys()], ["a", "b"]);
  assert.deepEqual(map.get("a"), ["r1", "r2"]);
  assert.deepEqual(map.get("b"), []);
});

function fakeTimers() {
  let now = 0;
  let next = 1;
  const pending = new Map<number, { fn: () => void; at: number }>();
  return {
    timers: {
      now: () => now,
      setTimeout(fn: () => void, ms: number): number {
        const id = next++;
        pending.set(id, { fn, at: now + ms });
        return id;
      },
      clearTimeout(id: number): void {
        pending.delete(id);
      },
    },
    advance(ms: number): void {
      now += ms;
      for (const [id, entry] of [...pending.entries()]) {
        if (entry.at <= now) {
          pending.delete(id);
          entry.fn();
        }
      }
    },
    pendingCount: () => pending.size,
  };
}

test("600ms radial hold confirms only after ready, cancels early release and resets", () => {
  const clock = fakeTimers();
  const hold = new VirtualHoldModel(clock.timers);
  assert.equal(hold.duration, 600);
  assert.equal(VIRTUAL_HOLD_MS, 600);
  assert.equal(VIRTUAL_GROUP_DELETE_HOLD_MS, 1000);
  assert.equal(hold.snapshot().state, "idle");
  assert.equal(hold.start(), true);
  assert.equal(hold.start(), false);
  clock.advance(300);
  assert.deepEqual(hold.snapshot(), { state: "holding", elapsed: 300, progress: 0.5 });
  assert.equal(hold.release(), false);
  assert.equal(hold.snapshot().state, "cancelled");
  assert.equal(clock.pendingCount(), 0);
  hold.reset();
  hold.start();
  clock.advance(599);
  assert.equal(hold.snapshot().state, "holding");
  assert.equal(hold.snapshot().progress, 599 / 600);
  clock.advance(1);
  assert.deepEqual(hold.snapshot(), { state: "ready", elapsed: 600, progress: 1 });
  assert.equal(hold.release(), true);
  assert.equal(hold.snapshot().state, "confirmed");
  // Escape/blur/hidden cancel a ready hold without confirming.
  hold.reset();
  hold.start();
  clock.advance(600);
  hold.cancel();
  assert.equal(hold.snapshot().state, "cancelled");
  assert.equal(hold.release(), false);
  assert.equal(hold.snapshot().state, "cancelled");
});
