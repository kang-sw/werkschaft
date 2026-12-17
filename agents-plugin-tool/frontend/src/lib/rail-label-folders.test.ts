import assert from "node:assert/strict";
import test from "node:test";
import {
  parseLabel, moveLabel, validPath, labelViolation, limitedViolation, malformedTopLabel,
  candidateViolation, sourceOp, projectLabelFolders, labelFolderDisclosure, folderDisclosureKey,
  planLabelPlacement, planLabelKeyMove,
  type LabelRow, type LabelEntry, type LabelSource, type LabelTarget, type LabelPlacement,
  type PlacementRefusal, type LabelEffect,
} from "./rail-label-folders.ts";

const rows = (...labels: string[]): LabelRow[] => labels.map(label => ({ rid: label, label }));
const top = (row: LabelRow): LabelSource => ({ ...row, kind: "top" });
const child = (rid: string, label: string, parentRid: string): LabelSource =>
  ({ rid, label, kind: "child", parentRid });
const restore = (rid: string, label: string, storedChild: boolean): LabelSource =>
  ({ rid, label, kind: "restore", storedChild });
const keys = (entries: LabelEntry[]) => entries.map(e => e.kind === "folder" ? "[" + e.path + "]" : e.rid);
const ids = (entries: readonly LabelRow[]) => entries.map(e => e.rid);
const effectOf = (plan: LabelPlacement): LabelEffect => ({
  source: plan.source, destination: plan.destination,
  destinationPath: plan.destinationPath, label: plan.label, op: plan.op,
});
const DO_NOTHING = (): void => undefined;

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

test("moveLabel keeps the leaf for valid labels and preserves malformed flat text", () => {
  for (const [label, path, expected] of [
    ["다른/세션/123", "폴더", "폴더/123"],
    ["plain", "a/b", "a/b/plain"],
    ["a//b", "dest", "dest/a//b"],
    ["FE / BE", "dest", "dest/FE / BE"],
    ["자식/123", "폴더", "폴더/123"],
    ["a/b/c", "", "c"],
    ["a//b", "", "a//b"],
    ["plain", "", "plain"],
  ] as const) assert.equal(moveLabel(label, path), expected);
  for (const path of ["/a", "a/", "a//b", " a", "a/ b"]) {
    assert.equal(validPath(path), false);
    assert.throws(() => moveLabel("x", path), /Invalid folder path/);
  }
  assert.equal(validPath(""), true);
  assert.equal(validPath("a/b"), true);
});

test("new-entry validation reports exact violated rules while limited legacy checks only length and quote", () => {
  assert.equal(labelViolation("", false), "");
  assert.equal(labelViolation("", true), "");
  assert.equal(labelViolation("a/b", false), "");
  assert.equal(labelViolation("a/b", true), "child-slash");
  for (const label of ["/a", "a/", "a//b"]) assert.equal(labelViolation(label, false), "empty-segment");
  for (const label of [" a", "a ", "a/ b", "a /b"]) assert.equal(labelViolation(label, false), "padded-segment");
  assert.equal(labelViolation('bad"name', false), "quote");
  assert.equal(labelViolation("a".repeat(64), false), "");
  assert.equal(labelViolation("a".repeat(65), false), "too-long");
  assert.equal(labelViolation("😀".repeat(64), false), "");
  assert.equal(labelViolation("😀".repeat(65), false), "too-long");
  for (const label of ["a\u0001b", "a\u007fb", "a\u0085b", "a\u2028b", "a\u2029b", "\ud800a"]) {
    assert.equal(labelViolation(label, false), "malformed");
  }
  assert.equal(limitedViolation("a//b"), "");
  assert.equal(limitedViolation("a".repeat(65)), "too-long");
  assert.equal(limitedViolation('bad"name'), "quote");
  assert.equal(malformedTopLabel(""), false);
  assert.equal(malformedTopLabel("plain"), false);
  assert.equal(malformedTopLabel("a/b"), false);
  for (const label of ["/a", "a/", "a//b", "a/ b", " a", 'bad"name', "a\u0085b"]) {
    assert.equal(malformedTopLabel(label), true);
  }
  assert.equal(candidateViolation(restore("r", "x", true), "f", 'f/bad"name'), "");
  assert.equal(candidateViolation(child("c", "x/y", "p"), "f", "f/a//b"), "empty-segment");
  assert.equal(candidateViolation(child("c", "a//b", "p"), "", "a//b"), "");
  assert.equal(candidateViolation(child("c", "x", "p"), "", 'bad"name'), "quote");
  assert.equal(candidateViolation(top({ rid: "t", label: "a//b" }), "f", "f/a//b"), "");
  assert.equal(candidateViolation(top({ rid: "t", label: "a//b" }), "f", "f/" + "a".repeat(65)), "too-long");
  assert.equal(candidateViolation(top({ rid: "t", label: "a/b" }), "f", "f/a//b"), "empty-segment");
  assert.equal(sourceOp({ rid: "t", label: "x", kind: "top" }), "move");
  assert.equal(sourceOp({ rid: "c", label: "x", kind: "child", parentRid: "p" }), "detach");
  assert.equal(sourceOp({ rid: "r", label: "x", kind: "restore", storedChild: true }), "detach");
  assert.equal(sourceOp({ rid: "r", label: "x", kind: "restore", storedChild: false }), "move");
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
    assert.deepEqual(labelFolderDisclosure({ load: () => raw, save: DO_NOTHING }, "g").list(), []);
  }
  const raw = JSON.stringify(["f", "f", 4, null, "", "/a", "a/", "a//b", " a", "f/sub"]);
  assert.deepEqual(labelFolderDisclosure({ load: () => raw, save: DO_NOTHING }, "g").list(), ["f", "f/sub"]);
  assert.deepEqual(labelFolderDisclosure({ load() { throw Error("blocked"); }, save: DO_NOTHING }, "g").list(), []);
});

test("64 Unicode code points accepted and 65 rejected before folder rename without truncation", () => {
  for (const sourceKind of ["top", "child"] as const) {
    for (const length of [62, 63]) {
      const label = "😀".repeat(length);
      const source: LabelSource = sourceKind === "top"
        ? { rid: "source", label, kind: "top" }
        : { rid: "source", label, kind: "child", parentRid: "parent" };
      const input = sourceKind === "top"
        ? [{ rid: source.rid, label: source.label }, ...rows("f/member")]
        : rows("f/member");
      const plan = planLabelPlacement(input, source, { kind: "folder", path: "f" });
      assert.equal(plan.label, "f/" + label);
      assert.equal(Array.from(plan.label).length, length + 2);
      assert.equal(plan.allowed, length === 62);
      assert.equal(plan.reason, length === 62 ? "" : "label");
      if (length === 63) {
        assert.equal(plan.noop, false);
        assert.equal(plan.op, null);
        assert.equal(plan.violation, "too-long");
        assert.deepEqual(plan.rows, input);
      } else {
        assert.equal(plan.noop, false);
        assert.equal(bufferPlan(plan), true);
      }
    }
  }
  const topSource: LabelSource = { rid: "source", label: 'bad"name', kind: "top" };
  const topInput = [{ rid: "source", label: 'bad"name' }];
  const topPlan = planLabelPlacement(topInput, topSource, { kind: "folder", path: "f" });
  assert.equal(topPlan.reason, "label");
  assert.equal(topPlan.violation, "quote");
  assert.equal(topPlan.label, 'f/bad"name');
  const childSource: LabelSource = { rid: "source", label: 'bad"name', kind: "child", parentRid: "p" };
  const childPlan = planLabelPlacement(rows("f/member"), childSource, { kind: "folder", path: "f" });
  assert.equal(childPlan.reason, "label");
  assert.equal(childPlan.violation, "quote");
  assert.equal(childPlan.label, 'f/bad"name');
});

function bufferPlan(plan: LabelPlacement): boolean {
  return plan.allowed && plan.reason === "" && plan.boundary !== null && effectOf(plan).label === plan.label;
}

test("planner maps row, folder, header, background and explicit root targets to exact destinations", () => {
  const input = rows("f/x", "B", "C");
  const folderedRow = planLabelPlacement(input, top(input[2]!), { kind: "row", rid: "f/x", after: false });
  assert.equal(folderedRow.allowed, true);
  assert.equal(folderedRow.destination, "row");
  assert.equal(folderedRow.destinationPath, "f");
  assert.equal(folderedRow.label, "f/C");
  assert.deepEqual(folderedRow.op, { op: "move", rid: "C", before: "f/x" });
  assert.deepEqual(folderedRow.rows, [{ rid: "C", label: "f/C" }, { rid: "f/x", label: "f/x" }, { rid: "B", label: "B" }]);

  const rootRow = planLabelPlacement(input, top(input[0]!), { kind: "row", rid: "B", after: true });
  assert.equal(rootRow.allowed, true);
  assert.equal(rootRow.destination, "row");
  assert.equal(rootRow.destinationPath, "");
  assert.equal(rootRow.label, "x");
  assert.deepEqual(rootRow.op, { op: "move", rid: "f/x", after: "B" });

  const header = planLabelPlacement(input, top(input[0]!), { kind: "header" });
  assert.equal(header.allowed, true);
  assert.equal(header.destination, "header");
  assert.equal(header.destinationPath, "");
  assert.equal(header.label, "x");
  assert.equal(header.op, null);
  const background = planLabelPlacement(input, top(input[0]!), { kind: "background" });
  assert.equal(background.allowed, true);
  assert.equal(background.destination, "background");
  assert.equal(background.destinationPath, "");
  assert.equal(background.label, "x");
  assert.equal(background.op, null);

  const folderHeader = planLabelPlacement(input, top(input[1]!), { kind: "folder", path: "f" });
  assert.equal(folderHeader.allowed, true);
  assert.equal(folderHeader.destination, "folder");
  assert.equal(folderHeader.destinationPath, "f");
  assert.equal(folderHeader.label, "f/B");
  assert.equal(folderHeader.op, null);
  assert.equal(folderHeader.noop, false);

  const explicitRoot = planLabelPlacement(input, top(input[0]!), { kind: "root", afterRid: "B" });
  assert.equal(explicitRoot.allowed, true);
  assert.equal(explicitRoot.destination, "root");
  assert.equal(explicitRoot.destinationPath, "");
  assert.equal(explicitRoot.label, "x");
  assert.deepEqual(explicitRoot.op, { op: "move", rid: "f/x", after: "B" });
});

test("malformed legacy top flat stays prefixed while child folder candidates expose exact invalid text", () => {
  const malformedInput = rows("a//b", "f/member");
  const flat = planLabelPlacement(malformedInput, top(malformedInput[0]!), { kind: "folder", path: "f" });
  assert.equal(flat.allowed, true);
  assert.equal(flat.destinationPath, "f");
  assert.equal(flat.label, "f/a//b");
  assert.equal(flat.op, null);
  assert.equal(flat.noop, false);
  assert.equal(flat.violation, undefined);
  assert.deepEqual(flat.rows, [{ rid: "a//b", label: "f/a//b" }, { rid: "f/member", label: "f/member" }]);

  for (const [label, expectedLabel, violation] of [
    ["a//b", "f/a//b", "empty-segment"],
    ["a /b", "f/a /b", "padded-segment"],
    ['bad"name', 'f/bad"name', "quote"],
  ] as const) {
    const source = child("c", label, "parent");
    const input = rows("f/member");
    const plan = planLabelPlacement(input, source, { kind: "folder", path: "f" });
    assert.equal(plan.allowed, false);
    assert.equal(plan.reason, "label");
    assert.equal(plan.label, expectedLabel);
    assert.equal(plan.violation, violation);
    assert.equal(plan.destination, "folder");
    assert.equal(plan.destinationPath, "f");
    assert.equal(plan.op, null);
    assert.equal(plan.boundary, null);
    assert.deepEqual(plan.rows, input);
  }

  const rootInput = rows("parent", "B");
  const legacyRoot = planLabelPlacement(rootInput, child("c", "a//b", "parent"), { kind: "root", afterRid: "parent" });
  assert.equal(legacyRoot.allowed, true);
  assert.equal(legacyRoot.label, "a//b");
  assert.equal(legacyRoot.op?.op, "detach");
  assert.deepEqual(legacyRoot.rows, [
    { rid: "parent", label: "parent" }, { rid: "c", label: "a//b" }, { rid: "B", label: "B" },
  ]);
});

test("child leaf rename and root extraction use explicit source kinds and detach ops", () => {
  const input = rows("f/last");
  const folderPlan = planLabelPlacement(input, child("c", "x/y", "parent"), { kind: "folder", path: "f" });
  assert.equal(folderPlan.allowed, true);
  assert.equal(folderPlan.destination, "folder");
  assert.equal(folderPlan.destinationPath, "f");
  assert.equal(folderPlan.label, "f/y");
  assert.deepEqual(folderPlan.op, { op: "detach", rid: "c", after: "f/last" });
  assert.deepEqual(folderPlan.rows, [{ rid: "f/last", label: "f/last" }, { rid: "c", label: "f/y" }]);

  const rootInput = rows("parent", "B");
  const rootPlan = planLabelPlacement(rootInput, child("c", "x/y", "parent"), { kind: "root", afterRid: "parent" });
  assert.equal(rootPlan.allowed, true);
  assert.equal(rootPlan.destination, "root");
  assert.equal(rootPlan.destinationPath, "");
  assert.equal(rootPlan.label, "y");
  assert.deepEqual(rootPlan.op, { op: "detach", rid: "c", after: "parent" });
  assert.deepEqual(rootPlan.rows, [
    { rid: "parent", label: "parent" }, { rid: "c", label: "y" }, { rid: "B", label: "B" },
  ]);

  const headerPlan = planLabelPlacement(rows("parent", "f/member"), child("c", "x/y", "parent"), { kind: "header" });
  assert.equal(headerPlan.allowed, true);
  assert.equal(headerPlan.destinationPath, "");
  assert.equal(headerPlan.label, "y");
  assert.deepEqual(headerPlan.op, { op: "detach", rid: "c", after: "parent" });
});

test("restore source preserves labels, storedChild selects detach or move and supports collapsed containers", () => {
  const input = rows("f/parent", "B");
  const expectedProjection = ["[f]", "f/parent", "B", "[new]", "restored"];
  for (const storedChild of [true, false]) {
    const plan = planLabelPlacement(input, restore("restored", "new/leaf", storedChild), { kind: "root", afterRid: "B" });
    assert.equal(plan.allowed, true);
    assert.equal(plan.destination, "root");
    assert.equal(plan.destinationPath, "");
    assert.equal(plan.label, "new/leaf");
    assert.deepEqual(plan.op, { op: storedChild ? "detach" : "move", rid: "restored", after: "B" });
    assert.deepEqual(keys(projectLabelFolders(plan.rows)), expectedProjection);
    assert.equal(plan.boundary?.before?.kind, "folder");
    assert.equal(plan.boundary?.before?.path, "new");
  }
  const hidden = planLabelPlacement(
    input, restore("restored", "f/child", true), { kind: "root", afterRid: "f/parent" }, new Set(["f"]),
  );
  assert.equal(hidden.allowed, true);
  assert.equal(hidden.boundary?.container?.path, "f");
  assert.equal(hidden.label, "f/child");
  assert.deepEqual(hidden.op, { op: "detach", rid: "restored", after: "f/parent" });
  assert.equal(hidden.boundary?.before, null);

  const legacy = planLabelPlacement(input, restore("restored", "a//b", false), { kind: "root", afterRid: "B" });
  assert.equal(legacy.allowed, true);
  assert.equal(legacy.label, "a//b");
  assert.equal(legacy.violation, undefined);
  assert.equal(legacy.op?.op, "move");

  const missingRef = planLabelPlacement(input, restore("restored", "new/leaf", true), { kind: "root", afterRid: "missing" });
  assert.equal(missingRef.reason, "missing-reference");
});

test("explicit root before the first ownership unit works with open and collapsed folders", () => {
  const input = rows("f/x", "B");
  for (const collapsed of [new Set<string>(), new Set(["f"])]) {
    const plan = planLabelPlacement(input, top(input[1]!), { kind: "root", beforeRid: "f/x" }, collapsed);
    assert.equal(plan.allowed, true);
    assert.equal(plan.noop, false);
    assert.equal(plan.destination, "root");
    assert.equal(plan.destinationPath, "");
    assert.equal(plan.label, "B");
    assert.deepEqual(plan.op, { op: "move", rid: "B", before: "f/x" });
    assert.deepEqual(plan.rows, [{ rid: "B", label: "B" }, { rid: "f/x", label: "f/x" }]);
    assert.equal(plan.boundary?.before, null);
    assert.equal(plan.boundary?.after?.kind, "folder");
    assert.equal(plan.boundary?.after?.path, "f");
    assert.equal(plan.boundary?.container, null);

    const detached = planLabelPlacement(input, child("c", "x/y", "B"), { kind: "root", beforeRid: "f/x" }, collapsed);
    assert.equal(detached.allowed, true);
    assert.equal(detached.label, "y");
    assert.deepEqual(detached.op, { op: "detach", rid: "c", before: "f/x" });
    assert.deepEqual(ids(detached.rows), ["c", "f/x", "B"]);
    assert.equal(detached.boundary?.before, null);
    assert.equal(detached.boundary?.after?.kind, "folder");
    assert.equal(detached.boundary?.after?.path, "f");
  }
  const plain = rows("A", "B");
  const slotZero = planLabelPlacement(plain, top(plain[1]!), { kind: "root", beforeRid: "A" });
  assert.equal(slotZero.allowed, true);
  assert.deepEqual(slotZero.op, { op: "move", rid: "B", before: "A" });
  assert.equal(slotZero.boundary?.before, null);
  assert.equal(slotZero.boundary?.after?.kind, "row");
  assert.equal(slotZero.boundary?.after?.rid, "A");
});

test("unchanged header/background targets stay label-only and never reorder flat or malformed leaders", () => {
  const input = rows("A", "plain", "a//b", "B");
  for (const target of [{ kind: "header" }, { kind: "background" }] as LabelTarget[]) {
    for (const sourceRow of [input[1]!, input[2]!]) {
      const plan = planLabelPlacement(input, top(sourceRow), target);
      assert.equal(plan.allowed, true);
      assert.equal(plan.noop, true);
      assert.equal(plan.reason, "");
      assert.equal(plan.op, null);
      assert.equal(plan.label, sourceRow.label);
      assert.equal(plan.destinationPath, "");
      assert.deepEqual(plan.rows, input);
      assert.deepEqual(keys(projectLabelFolders(plan.rows)), ["A", "plain", "a//b", "B"]);
    }
  }
  const foldered = rows("A", "f/x", "B");
  for (const target of [{ kind: "header" }, { kind: "background" }] as LabelTarget[]) {
    const plan = planLabelPlacement(foldered, top(foldered[1]!), target);
    assert.equal(plan.allowed, true);
    assert.equal(plan.noop, false);
    assert.equal(plan.op, null);
    assert.equal(plan.label, "x");
    assert.deepEqual(plan.rows, [{ rid: "A", label: "A" }, { rid: "f/x", label: "x" }, { rid: "B", label: "B" }]);
  }
});

test("truthful no-op, label-only root placement and pointer folder ordering expose exact effects", () => {
  const input = rows("f/x", "B", "f/y");
  for (const collapsed of [new Set<string>(), new Set(["f"])]) {
    const self = planLabelPlacement(input, top(input[1]!), { kind: "folder", path: "f", after: true, reorderOnly: true }, collapsed);
    assert.equal(self.allowed, true);
    assert.equal(self.noop, true);
    assert.equal(self.op, null);
    assert.equal(self.label, "B");
    assert.deepEqual(self.rows, input);

    const pointer = planLabelPlacement(input, top(input[1]!), { kind: "folder", path: "f", after: true }, collapsed);
    assert.equal(pointer.allowed, true);
    assert.equal(pointer.noop, false);
    assert.equal(pointer.label, "f/B");
    if (collapsed.size) {
      assert.equal(pointer.op, null);
      assert.equal(pointer.boundary?.container?.path, "f");
    } else {
      assert.deepEqual(pointer.op, { op: "move", rid: "B", after: "f/y" });
      assert.deepEqual(pointer.rows, [{ rid: "f/x", label: "f/x" }, { rid: "f/y", label: "f/y" }, { rid: "B", label: "f/B" }]);
    }
  }
  const sameFolder = planLabelPlacement(input, top(input[0]!), { kind: "folder", path: "f" });
  assert.equal(sameFolder.allowed, true);
  assert.equal(sameFolder.noop, true);
  assert.equal(sameFolder.op, null);
  const selfRow = planLabelPlacement(input, top(input[0]!), { kind: "row", rid: "f/x", after: false });
  assert.equal(selfRow.allowed, true);
  assert.equal(selfRow.noop, true);
  assert.equal(selfRow.op, null);

  const rootBefore = rows("f/x", "B");
  const labelOnly = planLabelPlacement(rootBefore, top(rootBefore[0]!), { kind: "root", beforeRid: "B" });
  assert.equal(labelOnly.allowed, true);
  assert.equal(labelOnly.noop, false);
  assert.equal(labelOnly.op, null);
  assert.equal(labelOnly.label, "x");
  assert.deepEqual(labelOnly.rows, [{ rid: "f/x", label: "x" }, { rid: "B", label: "B" }]);
  assert.equal(labelOnly.boundary?.before, null);
  assert.equal(labelOnly.boundary?.after?.kind, "row");
  assert.equal(labelOnly.boundary?.after?.rid, "B");

  const selfRoot = planLabelPlacement(rows("f/x", "B"), top({ rid: "f/x", label: "f/x" }), { kind: "root", beforeRid: "f/x" });
  assert.equal(selfRoot.allowed, true);
  assert.equal(selfRoot.noop, false);
  assert.equal(selfRoot.op, null);
  assert.equal(selfRoot.label, "x");
});

test("combined label and order changes yield a move op; reorderOnly keeps labels", () => {
  const input = rows("a/x", "f/y");
  const moved = planLabelPlacement(input, top(input[0]!), { kind: "row", rid: "f/y", after: true });
  assert.equal(moved.allowed, true);
  assert.equal(moved.noop, false);
  assert.equal(moved.destination, "row");
  assert.equal(moved.destinationPath, "f");
  assert.equal(moved.label, "f/x");
  assert.deepEqual(moved.op, { op: "move", rid: "a/x", after: "f/y" });
  assert.deepEqual(moved.rows, [{ rid: "f/y", label: "f/y" }, { rid: "a/x", label: "f/x" }]);

  const before = planLabelPlacement(input, top(input[0]!), { kind: "row", rid: "f/y", after: false });
  assert.equal(before.allowed, true);
  assert.equal(before.noop, false);
  assert.equal(before.label, "f/x");
  assert.equal(before.op, null);
  assert.deepEqual(before.rows, [{ rid: "a/x", label: "f/x" }, { rid: "f/y", label: "f/y" }]);

  const rowInput = rows("f/x", "B", "f/y");
  const retained = planLabelPlacement(rowInput, top(rowInput[1]!),
    { kind: "row", rid: "f/x", after: false, reorderOnly: true });
  assert.equal(retained.allowed, true);
  assert.equal(retained.label, "B");
  assert.deepEqual(retained.op, { op: "move", rid: "B", before: "f/x" });
  const relabeled = planLabelPlacement(rowInput, top(rowInput[1]!),
    { kind: "row", rid: "f/x", after: false });
  assert.equal(relabeled.allowed, true);
  assert.equal(relabeled.label, "f/B");
  assert.deepEqual(relabeled.op, { op: "move", rid: "B", before: "f/x" });
});

test("every planner refusal reason is specific and leaves rows and effect fields truthful", () => {
  const expectRefusal = (input: readonly LabelRow[], source: LabelSource, target: LabelTarget,
    collapsed: ReadonlySet<string>, reason: PlacementRefusal) => {
    const plan = planLabelPlacement(input, source, target, collapsed);
    assert.equal(plan.allowed, false, reason);
    assert.equal(plan.noop, false, reason);
    assert.equal(plan.reason, reason);
    assert.equal(plan.op, null, reason);
    assert.equal(plan.boundary, null, reason);
    assert.deepEqual(plan.rows, input, reason);
    assert.equal(effectOf(plan).destination, target.kind);
    return plan;
  };

  {
    const input = rows("A", "B");
    expectRefusal(input, top({ rid: "ghost", label: "g" }), { kind: "root", afterRid: "A" }, new Set(), "missing-source");
    expectRefusal(input, { rid: "A", label: "x/y", kind: "child", parentRid: "p" }, { kind: "root", afterRid: "B" }, new Set(), "not-detached");
    expectRefusal(input, restore("A", "x/y", true), { kind: "root", afterRid: "B" }, new Set(), "not-detached");
    expectRefusal(input, top(input[0]!), { kind: "root" }, new Set(), "root-position-required");
    expectRefusal(input, restore("r", "old/leaf", true), { kind: "row", rid: "A", after: true }, new Set(), "root-position-required");
  }
  {
    const input = rows("f/x", "B", "f/y");
    expectRefusal(input, top(input[1]!), { kind: "row", rid: "f/y", after: true }, new Set(["f"]), "hidden-target");
    expectRefusal(input, top(input[0]!), { kind: "row", rid: "f/x", after: false }, new Set(["f"]), "hidden-target");
    const nested = rows("a/b/x", "out");
    expectRefusal(nested, top(nested[1]!), { kind: "folder", path: "a/b" }, new Set(["a"]), "hidden-target");
  }
  {
    const input = rows("f/x", "B");
    const missingFolder = expectRefusal(input, top(input[1]!), { kind: "folder", path: "missing" }, new Set(), "missing-folder");
    assert.equal(missingFolder.label, "missing/B");
    assert.equal(missingFolder.destinationPath, "missing");
    expectRefusal(input, top(input[1]!), { kind: "folder", path: "missing", after: true }, new Set(), "missing-folder");
    expectRefusal(input, top(input[1]!), { kind: "row", rid: "ghost", after: true }, new Set(), "missing-reference");
    expectRefusal(input, top(input[1]!), { kind: "root", beforeRid: "ghost" }, new Set(), "missing-reference");
    expectRefusal(input, child("c", "x/y", "ghost"), { kind: "header" }, new Set(), "missing-reference");
  }
  {
    const input = rows("f/x", "B", "f/y");
    const plan = expectRefusal(input, top(input[0]!), { kind: "row", rid: "B", after: false, reorderOnly: true }, new Set(), "unrepresentable");
    assert.equal(plan.label, "f/x");
  }
  for (const path of ["a//b", "/a", "a/", " a"]) {
    const input = rows("A");
    const plan = expectRefusal(input, top(input[0]!), { kind: "folder", path }, new Set(), "folder-path");
    assert.equal(plan.destinationPath, path);
  }
  {
    const label = "😀".repeat(65);
    const input = rows(label);
    const plan = expectRefusal(input, top(input[0]!), { kind: "header" }, new Set(), "label");
    assert.equal(plan.label, label);
    assert.equal(plan.violation, "too-long");
    assert.equal(plan.destinationPath, "");
  }

  const edgeInput = rows("A", "B");
  for (const [rid, direction] of [["A", -1], ["B", 1], ["missing", 1]] as const) {
    const plan = planLabelKeyMove(edgeInput, rid, direction);
    assert.equal(plan.allowed, false);
    assert.equal(plan.noop, true);
    assert.equal(plan.reason, "edge");
    assert.equal(plan.op, null);
    assert.equal(plan.boundary, null);
    assert.deepEqual(plan.rows, edgeInput);
  }
});

test("f/x,B,f/y placement after f is a projection noop for reorderOnly", () => {
  const input = rows("f/x", "B", "f/y");
  for (const collapsed of [new Set<string>(), new Set(["f"])]) {
    const plan = planLabelPlacement(input, top(input[1]!), { kind: "folder", path: "f", after: true, reorderOnly: true }, collapsed);
    assert.equal(plan.allowed, true);
    assert.equal(plan.noop, true);
    assert.equal(plan.op, null);
    assert.deepEqual(plan.rows, input);
  }
});

test("B,f/x,C,f/y keyboard down steps B over the full noncontiguous folder through the planner", () => {
  const input = rows("B", "f/x", "C", "f/y");
  for (const collapsed of [new Set<string>(), new Set(["f"])]) {
    const plan = planLabelKeyMove(input, "B", 1, collapsed);
    assert.equal(plan.allowed, true);
    assert.equal(plan.noop, false);
    assert.equal(plan.destination, "folder");
    assert.equal(plan.destinationPath, "f");
    assert.equal(plan.label, "B");
    assert.deepEqual(plan.op, { op: "move", rid: "B", after: "f/x" });
    assert.deepEqual(keys(projectLabelFolders(plan.rows, collapsed).filter(e => !e.hidden)),
      collapsed.size ? ["[f]", "B", "C"] : ["[f]", "f/x", "f/y", "B", "C"]);
    assert.equal(plan.boundary?.before?.kind, collapsed.size ? "folder" : "row");
    assert.equal(plan.boundary?.after?.kind === "row" && plan.boundary.after.rid, "C");
    const pointerWithReorderOnly = planLabelPlacement(
      input, top(input[0]!), { kind: "folder", path: "f", after: true, reorderOnly: true }, collapsed,
    );
    assert.deepEqual(plan, pointerWithReorderOnly);
  }
});

test("keyboard up, sibling reordering, edges and hidden rows share the truthful planner", () => {
  const input = rows("f/x", "B", "f/y", "C");
  const up = planLabelKeyMove(input, "B", -1);
  assert.deepEqual(up.op, { op: "move", rid: "B", before: "f/x" });
  assert.equal(up.label, "B");
  assert.deepEqual(keys(projectLabelFolders(up.rows)), ["B", "[f]", "f/x", "f/y", "C"]);
  const siblings = planLabelKeyMove(input, "f/y", -1);
  assert.deepEqual(siblings.op, { op: "move", rid: "f/y", before: "f/x" });
  assert.equal(siblings.label, "f/y");
  assert.deepEqual(keys(projectLabelFolders(siblings.rows)), ["[f]", "f/y", "f/x", "B", "C"]);
  assert.equal(planLabelKeyMove(input, "C", 1).reason, "edge");
  assert.equal(planLabelKeyMove(input, "f/x", 1, new Set(["f"])).reason, "edge");
  assert.equal(planLabelKeyMove(input, "missing", 1).reason, "edge");
});

test("planner effects carry complete fields and leave input rows and source untouched", () => {
  const input = rows("f/x", "B");
  const original = structuredClone(input);
  const source = top(input[0]!);
  const sourceCopy = structuredClone(source);
  const plan = planLabelPlacement(input, source, { kind: "row", rid: "B", after: true });
  assert.equal(plan.allowed, true);
  assert.deepEqual(effectOf(plan), {
    source: { rid: "f/x", label: "f/x", kind: "top" },
    destination: "row", destinationPath: "", label: "x",
    op: { op: "move", rid: "f/x", after: "B" },
  });
  assert.deepEqual(plan.source, sourceCopy);
  assert.deepEqual(input, original);
  assert.deepEqual(plan.rows, [{ rid: "B", label: "B" }, { rid: "f/x", label: "x" }]);
});
