import assert from "node:assert/strict";
import test from "node:test";
import {
  parseLabel, moveLabel, projectLabelFolders, labelFolderDisclosure, folderDisclosureKey,
  planLabelPlacement, planLabelKeyMove, planLabelDestination,
  type LabelRow, type LabelEntry,
} from "./rail-label-folders.ts";

const rows = (...labels: string[]): LabelRow[] => labels.map(label => ({ rid: label, label }));
const keys = (entries: LabelEntry[]) => entries.map(e => e.kind === "folder" ? "[" + e.path + "]" : e.rid);
const ids = (entries: readonly LabelRow[]) => entries.map(e => e.rid);

test("valid paths keep exact full labels and Unicode leaves; malformed paths remain flat", () => {
  for (const label of ["a/b/c", "프로젝트/😀", "a b/c d"]) {
    const parsed = parseLabel(label);
    assert.equal(parsed.foldered, true);
    assert.equal(parsed.label, label);
    assert.equal(parsed.leaf, label.split("/").at(-1));
    assert.equal(parsed.path, label.slice(0, label.lastIndexOf("/")));
    assert.deepEqual(parsed.segments, label.split("/"));
  }
  for (const label of ["", "plain", "/a", "a/", "a//b", "FE / BE", "a/ b", " a/b", "a/\tb", "a/b\n"]) {
    assert.deepEqual(parseLabel(label), { label, path: "", leaf: label, segments: [label], foldered: false });
  }
});

test("folder moves replace valid top-level prefixes and preserve malformed and legacy-child text", () => {
  for (const [label, path, child, expected] of [
    ["다른/세션/123", "폴더", false, "폴더/123"],
    ["plain", "a/b", false, "a/b/plain"],
    ["a//b", "dest", false, "dest/a//b"],
    ["FE / BE", "dest", false, "dest/FE / BE"],
    ["자식/123", "폴더", true, "폴더/자식/123"],
    ["a/b/c", "", false, "c"],
    ["a/b/c", "", true, "c"],
    ["a//b", "", true, "a//b"],
    ["plain", "", false, "plain"],
  ] as const) assert.equal(moveLabel(label, path, child), expected);
  for (const path of ["/a", "a/", "a//b", " a", "a/ b"]) {
    assert.throws(() => moveLabel("x", path, false), /Invalid folder path/);
  }
});

test("nested noncontiguous projection anchors folders at first members without sorting or mutating server order", () => {
  const input = rows("z/a/x", "B", "z/b/y", "C", "z/a/q", "a/root", "bad//path");
  const original = structuredClone(input);
  const out = projectLabelFolders(input);
  assert.deepEqual(keys(out), ["[z]", "[z/a]", "z/a/x", "z/a/q", "[z/b]", "z/b/y", "B", "C", "[a]", "a/root", "bad//path"]);
  const folders = out.filter(e => e.kind === "folder");
  assert.deepEqual(folders.map(e => [e.path, e.depth, e.members]), [
    ["z", 0, ["z/a/x", "z/b/y", "z/a/q"]],
    ["z/a", 1, ["z/a/x", "z/a/q"]], ["z/b", 1, ["z/b/y"]], ["a", 0, ["a/root"]],
  ]);
  assert.deepEqual(out.filter(e => e.kind === "row").map(e => [e.name, e.depth]), [
    ["x", 2], ["q", 2], ["y", 2], ["B", 0], ["C", 0], ["root", 1], ["bad//path", 0],
  ]);
  assert.deepEqual(input, original);
});

test("collapse preserves all ownership-unit IDs and independent nested disclosure", () => {
  const input = rows("a/b/x", "outside", "a/c/y", "a/b/z");
  const closed = projectLabelFolders(input, new Set(["a"]));
  assert.deepEqual(keys(closed.filter(e => !e.hidden)), ["[a]", "outside"]);
  assert.deepEqual(closed.filter(e => e.kind === "row").map(e => e.rid), ["a/b/x", "a/b/z", "a/c/y", "outside"]);
  const folder = closed.find(e => e.kind === "folder" && e.path === "a");
  assert.ok(folder?.kind === "folder");
  assert.deepEqual(folder.members, ["a/b/x", "a/c/y", "a/b/z"]);
  assert.deepEqual(keys(projectLabelFolders(input, new Set(["a/b"])).filter(e => !e.hidden)),
    ["[a]", "[a/b]", "[a/c]", "a/c/y", "outside"]);
  assert.deepEqual(projectLabelFolders([]), []);
});

test("disclosure reload, section isolation, idempotent writes and section-local pruning", () => {
  const data = new Map<string, string>();
  const writes: unknown[] = [];
  const store = {
    load: (key: string) => data.get(key),
    save: (key: string, value: string | null) => { writes.push([key, value]); if (value === null) data.delete(key); else data.set(key, value); },
  };
  const a = labelFolderDisclosure(store, "workspace/worktree");
  const b = labelFolderDisclosure(store, "workspace");
  assert.notEqual(folderDisclosureKey("workspace/worktree"), folderDisclosureKey("workspace"));
  a.put("f", true); a.put("f/sub", true); b.put("f", true);
  assert.deepEqual(labelFolderDisclosure(store, "workspace/worktree").list(), ["f", "f/sub"]);
  const count = writes.length;
  a.put("f", true); a.put("", true); a.put("bad//path", true); a.put("f ", true);
  assert.equal(writes.length, count);
  a.prune(["f/sub"]);
  assert.deepEqual(a.list(), ["f/sub"]);
  assert.deepEqual(b.list(), ["f"]);
  a.prune([]);
  assert.equal(data.has(folderDisclosureKey("workspace/worktree")), false);
  assert.equal(a.toggle("f"), true);
  assert.equal(a.toggle("f"), false);
  assert.deepEqual(a.list(), []);
  assert.equal(b.has("f"), true);
});

test("disclosure ignores corrupt values and sanitizes valid stored arrays", () => {
  for (const raw of ["{", "null", "42", "{}", '"f"']) {
    assert.deepEqual(labelFolderDisclosure({ load: () => raw, save() {} }, "g").list(), []);
  }
  const raw = JSON.stringify(["f", "f", 4, null, "", "/a", "a/", "a//b", " a", "f/sub"]);
  assert.deepEqual(labelFolderDisclosure({ load: () => raw, save() {} }, "g").list(), ["f", "f/sub"]);
  assert.deepEqual(labelFolderDisclosure({ load() { throw Error("blocked"); }, save() {} }, "g").list(), []);
});

test("64 Unicode code points accepted and 65 rejected before folder rename without truncation", () => {
  for (const isChild of [false, true]) {
    for (const length of [62, 63]) {
      const source = { rid: "source", label: "😀".repeat(length), isChild };
      const input = isChild ? rows("f/member") : [source, ...rows("f/member")];
      const plan = planLabelDestination(input, source, "f");
      assert.equal(Array.from(plan.label).length, length + 2);
      assert.equal(plan.allowed, length === 62);
      assert.equal(plan.label, "f/" + source.label);
      if (length === 63) assert.equal(plan.reason, "label");
    }
  }
  const source = { rid: "source", label: 'bad"name' };
  assert.equal(planLabelDestination([source], source, "f").reason, "label");
});

test("destination rename keeps top-level server position; root stripping and same-folder noops", () => {
  const input = rows("f/x", "B", "f/y");
  const root = planLabelDestination(input, input[0]!, "");
  assert.equal(root.label, "x");
  assert.equal(root.op, null);
  assert.deepEqual(ids(root.rows), ids(input));
  const noop = planLabelDestination(input, input[0]!, "f");
  assert.equal(noop.noop, true);
  const fallback = { rid: "reply-id", label: "" };
  assert.equal(planLabelDestination([fallback], fallback, "f").label, "f/reply-id");
  const collapsed = planLabelDestination(input, input[1]!, "f", {}, new Set(["f"]));
  assert.equal(collapsed.boundary?.container?.path, "f");
  assert.equal(collapsed.boundary?.after, null);
});

test("child folder detach follows last server-order descendant and root header follows old parent", () => {
  const input = rows("parent", "f/x", "B", "f/nested/y", "C");
  const source = { rid: "child", label: "old/leaf", isChild: true };
  const folder = planLabelDestination(input, source, "f");
  assert.equal(folder.label, "f/old/leaf");
  assert.deepEqual(folder.op, { op: "detach", rid: "child", after: "f/nested/y" });
  assert.deepEqual(ids(folder.rows), ["parent", "f/x", "B", "f/nested/y", "child", "C"]);
  const root = planLabelDestination(input, source, "", { parentRid: "parent" });
  assert.equal(root.label, "leaf");
  assert.deepEqual(root.op, { op: "detach", rid: "child", after: "parent" });
  assert.deepEqual(ids(root.rows), ["parent", "child", "f/x", "B", "f/nested/y", "C"]);
  assert.deepEqual(planLabelDestination(input, source, "", { beforeRid: "parent" }).op,
    { op: "detach", rid: "child", before: "parent" });
  assert.equal(planLabelDestination(input, source, "").allowed, false);
  assert.equal(planLabelDestination(input, source, "missing").reason, "missing-folder");
});

test("f/x,B,f/y placement after f is a projection noop, with no misleading insertion op", () => {
  const input = rows("f/x", "B", "f/y");
  for (const collapsed of [new Set<string>(), new Set(["f"])]) {
    const plan = planLabelPlacement(input, input[1]!, { kind: "folder", path: "f", after: true }, collapsed);
    assert.equal(plan.allowed, true);
    assert.equal(plan.noop, true);
    assert.equal(plan.op, null);
    assert.deepEqual(plan.rows, input);
  }
});

test("B,f/x,C,f/y keyboard down steps B over the full noncontiguous folder", () => {
  const input = rows("B", "f/x", "C", "f/y");
  for (const collapsed of [new Set<string>(), new Set(["f"])]) {
    const plan = planLabelKeyMove(input, "B", 1, collapsed);
    assert.equal(plan.allowed, true);
    assert.equal(plan.noop, false);
    assert.deepEqual(plan.op, { op: "move", rid: "B", after: "f/x" });
    assert.deepEqual(keys(projectLabelFolders(plan.rows, collapsed).filter(e => !e.hidden)),
      collapsed.size ? ["[f]", "B", "C"] : ["[f]", "f/x", "f/y", "B", "C"]);
    assert.equal(plan.boundary?.before?.kind, collapsed.size ? "folder" : "row");
    assert.equal(plan.boundary?.after?.kind === "row" && plan.boundary.after.rid, "C");
    assert.deepEqual(planLabelPlacement(input, input[0]!, { kind: "folder", path: "f", after: true }, collapsed), plan);
  }
});

test("keyboard up, sibling reordering, edges and hidden rows share truthful planner", () => {
  const input = rows("f/x", "B", "f/y", "C");
  const up = planLabelKeyMove(input, "B", -1);
  assert.deepEqual(up.op, { op: "move", rid: "B", before: "f/x" });
  assert.deepEqual(keys(projectLabelFolders(up.rows)), ["B", "[f]", "f/x", "f/y", "C"]);
  const siblings = planLabelKeyMove(input, "f/y", -1);
  assert.deepEqual(siblings.op, { op: "move", rid: "f/y", before: "f/x" });
  assert.equal(planLabelKeyMove(input, "C", 1).reason, "edge");
  assert.equal(planLabelKeyMove(input, "f/x", 1, new Set(["f"])).reason, "edge");
  assert.equal(planLabelKeyMove(input, "missing", 1).reason, "edge");
});

test("unrepresentable cross-folder row lines refuse; row targets never rename", () => {
  const input = rows("f/x", "B", "f/y");
  const bad = planLabelPlacement(input, input[1]!, { kind: "row", rid: "f/y", after: false });
  assert.equal(bad.allowed, false);
  assert.equal(bad.reason, "unrepresentable");
  assert.equal(bad.op, null);
  assert.equal(bad.boundary, null);
  assert.deepEqual(bad.rows, input);
  assert.equal(planLabelPlacement(input, input[1]!, { kind: "row", rid: "f/x", after: true }, new Set(["f"])).reason, "hidden-target");
  assert.equal(planLabelPlacement(input, input[0]!, { kind: "row", rid: "f/x", after: false }).noop, true);
  const root = planLabelPlacement(input, input[0]!, { kind: "root" });
  assert.equal(root.noop, true);
  assert.deepEqual(root.rows, input);
});

test("restore uses faithful explicit position, new folder boundary and collapsed parent containers", () => {
  const input = rows("f/parent", "B");
  const source = { rid: "restored", label: "new/leaf", isChild: true };
  const restored = planLabelPlacement(input, source, { kind: "root", parentRid: "B" });
  assert.deepEqual(restored.op, { op: "detach", rid: "restored", after: "B" });
  assert.deepEqual(keys(projectLabelFolders(restored.rows)), ["[f]", "f/parent", "B", "[new]", "restored"]);
  assert.equal(restored.boundary?.before?.path, "new");
  const hidden = planLabelPlacement(input, { ...source, label: "f/child" },
    { kind: "root", parentRid: "f/parent" }, new Set(["f"]));
  assert.equal(hidden.allowed, true);
  assert.equal(hidden.boundary?.container?.path, "f");
  assert.equal(planLabelPlacement(input, source, { kind: "root" }).reason, "root-position-required");
  assert.equal(planLabelPlacement(input, source, { kind: "root", parentRid: "missing" }).reason, "missing-reference");
  assert.equal(planLabelPlacement(input, { ...source, isChild: false }, { kind: "root" }).reason, "missing-source");
  assert.equal(planLabelPlacement(input, { ...input[0]!, isChild: true }, { kind: "root" }).reason, "not-detached");
});
