import assert from "node:assert/strict";
import test from "node:test";
import {
  transferRailLabel, type RailLabelTransferRequest, type RailLabelTransferPorts,
  type RailLabelSnapshot, type RailWriteResult,
} from "./rail-label-transfer.ts";
import {
  planLabelPlacement, type LabelPlacement, type LabelRow, type LabelSource,
} from "./rail-label-folders.ts";

function deferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

const ok: RailWriteResult = { ok: true, status: 200 };
const unknown: RailWriteResult = { ok: false, status: 0 };
const refused: RailWriteResult = { ok: false, status: 409, reason: "hiring" };
const child = (): RailLabelTransferRequest => ({
  source: { rid: "child", label: "old/leaf", kind: "child", parentRid: "parent" },
  destination: "folder", destinationPath: "f", label: "f/leaf",
  op: { op: "detach", rid: "child", after: "f/last" },
});
const unchangedChild = (): RailLabelTransferRequest => ({
  source: { rid: "child", label: "plain", kind: "child", parentRid: "parent" },
  destination: "root", destinationPath: "", label: "plain",
  op: { op: "detach", rid: "child", after: "B" },
});
const topMove = (): RailLabelTransferRequest => ({
  source: { rid: "m", label: "plain", kind: "top" },
  destination: "root", destinationPath: "", label: "plain",
  op: { op: "move", rid: "m", after: "B" },
});
const restoreMove = (): RailLabelTransferRequest => ({
  source: { rid: "rest", label: "new/leaf", kind: "restore", storedChild: false },
  destination: "root", destinationPath: "", label: "new/leaf",
  op: { op: "move", rid: "rest", after: "B" },
});
const restoreDetach = (): RailLabelTransferRequest => ({
  source: { rid: "rest", label: "new/leaf", kind: "restore", storedChild: true },
  destination: "root", destinationPath: "", label: "new/leaf",
  op: { op: "detach", rid: "rest", after: "B" },
});
const snapshot = (label = "f/leaf", parentRid: string | null = "parent"): RailLabelSnapshot => ({ label, parentRid });
const invalidRequest = (value: unknown): RailLabelTransferRequest => value as RailLabelTransferRequest;
const effectOf = (plan: LabelPlacement): RailLabelTransferRequest => ({
  source: plan.source, destination: plan.destination,
  destinationPath: plan.destinationPath, label: plan.label, op: plan.op,
});
type Answer = RailWriteResult | Error;
function fixture(options: {
  writes?: Answer[]; layouts?: Answer[]; reads?: (RailLabelSnapshot | Error)[];
  cancelled?: () => boolean;
} = {}) {
  const events: unknown[][] = [];
  const writes = [...(options.writes ?? [ok])];
  const layouts = [...(options.layouts ?? [ok])];
  const reads = [...(options.reads ?? [])];
  const answer = (queue: Answer[]): RailWriteResult => {
    assert.ok(queue.length, "unexpected extra write");
    const next = queue.shift()!;
    if (next instanceof Error) throw next;
    return next;
  };
  const ports: RailLabelTransferPorts = {
    async writeLabel(rid, label) { events.push(["label", rid, label]); return answer(writes); },
    async layout(op) { events.push(["layout", op]); return answer(layouts); },
    async refresh(rid) {
      events.push(["refresh", rid]);
      assert.ok(reads.length, "unexpected refresh");
      const next = reads.shift()!;
      if (next instanceof Error) throw next;
      return next;
    },
    cancelled: options.cancelled,
  };
  return { ports, events };
}

test("label success precedes detach, preserves placement and never reattaches", async () => {
  const f = fixture();
  const request = child();
  const before = structuredClone(request);
  const result = await transferRailLabel(request, f.ports);
  assert.deepEqual(result, { status: "done", label: "f/leaf", rollback: "none", reason: "" });
  assert.deepEqual(f.events, [
    ["label", "child", "f/leaf"], ["layout", request.op],
  ]);
  assert.deepEqual(request, before);
});

test("top-level rename replaces prefix; root/header strips it without any layout write", async () => {
  for (const [sourceLabel, destination, destinationPath, label, expected] of [
    ["old/path/leaf", "folder", "f", "f/leaf", "f/leaf"],
    ["old/path/leaf", "root", "", "leaf", "leaf"],
    ["a/b", "header", "", "b", "b"],
    ["bad//path", "folder", "f", "f/bad//path", "f/bad//path"],
    ["", "folder", "f", "f/reply", "f/reply"],
  ] as const) {
    const f = fixture();
    const result = await transferRailLabel({
      source: { rid: "reply", label: sourceLabel, kind: "top" },
      destination, destinationPath, label, op: null,
    }, f.ports);
    assert.deepEqual(result, { status: "done", label: expected, rollback: "none", reason: "" });
    assert.deepEqual(f.events, [["label", "reply", expected]]);
  }
  for (const label of ["plain", "bad//path", ""]) {
    const f = fixture();
    const result = await transferRailLabel({
      source: { rid: "r", label, kind: "top" },
      destination: "header", destinationPath: "", label, op: null,
    }, f.ports);
    assert.deepEqual(result, { status: "noop", label, rollback: "none", reason: "" });
    assert.deepEqual(f.events, []);
  }
});

test("preflight 64/65 supplementary codepoints, legacy child candidates and errors cause zero writes", async () => {
  for (const sourceKind of ["top", "child"] as const) {
    for (const length of [62, 63]) {
      const f = fixture();
      const label = "😀".repeat(length);
      const request: RailLabelTransferRequest = {
        source: sourceKind === "top"
          ? { rid: "r", label, kind: "top" }
          : { rid: "c", label, kind: "child", parentRid: "parent" },
        destination: "folder", destinationPath: "f", label: "f/" + label,
        op: sourceKind === "top" ? null : { op: "detach", rid: "c", after: "f/last" },
      };
      const result = await transferRailLabel(request, f.ports);
      assert.equal(result.status, length === 62 ? "done" : "invalid");
      if (length === 62) {
        assert.equal(result.label, "f/" + label);
        assert.deepEqual(f.events[0], ["label", sourceKind === "top" ? "r" : "c", "f/" + label]);
        if (sourceKind === "child") assert.deepEqual(f.events[1], ["layout", request.op]);
      } else {
        assert.equal(result.reason, "label");
        assert.deepEqual(f.events, []);
      }
    }
  }
  for (const sourceKind of ["top", "child"] as const) {
    const f = fixture();
    const request: RailLabelTransferRequest = {
      source: sourceKind === "top"
        ? { rid: "r", label: 'bad"name', kind: "top" }
        : { rid: "c", label: 'bad"name', kind: "child", parentRid: "parent" },
      destination: "folder", destinationPath: "f", label: 'f/bad"name',
      op: sourceKind === "top" ? null : { op: "detach", rid: "c", after: "f/last" },
    };
    const result = await transferRailLabel(request, f.ports);
    assert.equal(result.status, "invalid");
    assert.equal(result.reason, "label");
    assert.deepEqual(f.events, []);
  }
  const malformed = fixture();
  const malformedResult = await transferRailLabel(invalidRequest({
    source: { rid: "c", label: "a//b", kind: "child", parentRid: "parent" },
    destination: "folder", destinationPath: "f", label: "f/a//b", op: null,
  }), malformed.ports);
  assert.equal(malformedResult.status, "invalid");
  assert.equal(malformedResult.reason, "label");
  assert.deepEqual(malformed.events, []);

  const cases: [RailLabelTransferRequest, string][] = [
    [invalidRequest({ ...child(), source: undefined }), "source"],
    [invalidRequest({ ...child(), source: { rid: "", label: "x", kind: "top" } }), "source"],
    [invalidRequest({ ...child(), source: { rid: "c", label: 3, kind: "top" } }), "source"],
    [invalidRequest({ ...child(), source: { rid: "c", label: "x", kind: "child" } }), "source"],
    [invalidRequest({ ...child(), source: { rid: "c", label: "x", kind: "child", parentRid: "" } }), "source"],
    [invalidRequest({ ...child(), source: { rid: "r", label: "x", kind: "restore", storedChild: "yes" } }), "source"],
    [invalidRequest({ ...child(), source: { rid: "r", label: "x", kind: "folder" } }), "source"],
    [invalidRequest({ ...child(), destinationPath: "f//x" }), "folder-path"],
    [invalidRequest({ ...child(), destinationPath: "/a" }), "folder-path"],
    [invalidRequest({ ...child(), destinationPath: 3 }), "folder-path"],
    [invalidRequest({ ...child(), destination: "workspace" }), "destination"],
    [invalidRequest({ ...child(), destination: undefined }), "destination"],
    [invalidRequest({ ...child(), label: 'bad"name' }), "label"],
    [invalidRequest({ ...child(), label: "😀".repeat(65) }), "label"],
    [invalidRequest({
      source: { rid: "r", label: "a/b", kind: "top" },
      destination: "folder", destinationPath: "f", label: "f/a//b", op: null,
    }), "label"],
    [invalidRequest({ ...child(), op: null }), "detach-position"],
    [invalidRequest({ ...child(), op: { op: "move", rid: "child", after: "parent" } }), "detach-position"],
    [invalidRequest({ ...child(), op: { op: "detach", rid: "other", after: "parent" } }), "detach-position"],
    [invalidRequest({ ...child(), op: { op: "detach", rid: "child" } }), "detach-position"],
    [invalidRequest({ ...child(), op: { op: "detach", rid: "child", after: "" } }), "detach-position"],
    [invalidRequest({ ...child(), op: { op: "detach", rid: "child", after: "child" } }), "detach-position"],
    [invalidRequest({ ...child(), op: { op: "detach", rid: "child", before: "a", after: "b" } }), "detach-position"],
    [invalidRequest({ ...child(), op: { op: "detach", rid: "child", before: 5 } }), "detach-position"],
    [invalidRequest({
      source: { rid: "r", label: "x", kind: "top" },
      destination: "root", destinationPath: "", label: "x",
      op: { op: "detach", rid: "r", after: "B" },
    }), "position"],
    [invalidRequest({
      source: { rid: "r", label: "x", kind: "top" },
      destination: "root", destinationPath: "", label: "x",
      op: { op: "move", rid: "other", after: "B" },
    }), "position"],
    [invalidRequest({
      source: { rid: "r", label: "x", kind: "top" },
      destination: "root", destinationPath: "", label: "x",
      op: { op: "move", rid: "r" },
    }), "position"],
    [invalidRequest({
      source: { rid: "r", label: "x", kind: "top" },
      destination: "root", destinationPath: "", label: "x",
      op: { op: "move", rid: "r", after: "r" },
    }), "position"],
    [invalidRequest({
      source: { rid: "r", label: "x", kind: "restore", storedChild: true },
      destination: "root", destinationPath: "", label: "x",
      op: { op: "move", rid: "r", after: "B" },
    }), "position"],
    [invalidRequest({
      source: { rid: "r", label: "x", kind: "restore", storedChild: false },
      destination: "root", destinationPath: "", label: "x",
      op: { op: "detach", rid: "r", after: "B" },
    }), "position"],
    [invalidRequest({
      source: { rid: "r", label: "x", kind: "restore", storedChild: false },
      destination: "root", destinationPath: "", label: "x", op: null,
    }), "position"],
  ];
  for (const [request, reason] of cases) {
    const f = fixture({ cancelled: () => true });
    const result = await transferRailLabel(request, f.ports);
    assert.equal(result.status, "invalid", reason);
    assert.equal(result.reason, reason);
    assert.equal(result.rollback, "none");
    assert.equal(result.snapshot, undefined);
    assert.deepEqual(f.events, []);
  }
});

test("planner effects flow intact into transfer for combined moves, leaf detach and label-only edits", async () => {
  const input: LabelRow[] = [{ rid: "a/x", label: "a/x" }, { rid: "f/y", label: "f/y" }];
  const source: LabelSource = { ...input[0]!, kind: "top" };
  const plan = planLabelPlacement(input, source, { kind: "row", rid: "f/y", after: true });
  assert.equal(plan.allowed, true);
  assert.equal(plan.label, "f/x");
  assert.deepEqual(plan.op, { op: "move", rid: "a/x", after: "f/y" });
  const request = effectOf(plan);
  assert.deepEqual(request, {
    source: plan.source, destination: "row", destinationPath: "f", label: "f/x",
    op: { op: "move", rid: "a/x", after: "f/y" },
  });
  const f = fixture();
  assert.deepEqual(await transferRailLabel(request, f.ports),
    { status: "done", label: "f/x", rollback: "none", reason: "" });
  assert.deepEqual(f.events, [
    ["label", "a/x", "f/x"], ["layout", { op: "move", rid: "a/x", after: "f/y" }],
  ]);

  const folderPlan = planLabelPlacement(
    [{ rid: "f/last", label: "f/last" }],
    { rid: "c", label: "x/y", kind: "child", parentRid: "p" },
    { kind: "folder", path: "f" },
  );
  assert.equal(folderPlan.allowed, true);
  assert.equal(folderPlan.label, "f/y");
  assert.deepEqual(folderPlan.op, { op: "detach", rid: "c", after: "f/last" });
  const leaf = fixture();
  assert.equal((await transferRailLabel(effectOf(folderPlan), leaf.ports)).status, "done");
  assert.deepEqual(leaf.events, [
    ["label", "c", "f/y"], ["layout", { op: "detach", rid: "c", after: "f/last" }],
  ]);

  const headerPlan = planLabelPlacement(
    [{ rid: "a/b", label: "a/b" }, { rid: "B", label: "B" }],
    { rid: "a/b", label: "a/b", kind: "top" },
    { kind: "header" },
  );
  assert.equal(headerPlan.allowed, true);
  assert.equal(headerPlan.op, null);
  assert.equal(headerPlan.label, "b");
  const header = fixture();
  assert.equal((await transferRailLabel(effectOf(headerPlan), header.ports)).status, "done");
  assert.deepEqual(header.events, [["label", "a/b", "b"]]);

  const malformedPlan = planLabelPlacement(
    [{ rid: "f/member", label: "f/member" }],
    { rid: "c", label: "a//b", kind: "child", parentRid: "p" },
    { kind: "folder", path: "f" },
  );
  assert.equal(malformedPlan.allowed, false);
  assert.equal(malformedPlan.reason, "label");
  assert.equal(malformedPlan.label, "f/a//b");
  const rejected = fixture();
  const rejectedResult = await transferRailLabel(effectOf(malformedPlan), rejected.ports);
  assert.equal(rejectedResult.status, "invalid");
  assert.equal(rejectedResult.reason, "label");
  assert.deepEqual(rejected.events, []);
});

test("combined label and move restores the label when layout is explicitly refused", async () => {
  const request: RailLabelTransferRequest = {
    source: { rid: "a/x", label: "a/x", kind: "top" },
    destination: "row", destinationPath: "f", label: "f/x",
    op: { op: "move", rid: "a/x", after: "f/y" },
  };
  const f = fixture({ writes: [ok, ok], layouts: [refused], reads: [snapshot("f/x", null)] });
  const result = await transferRailLabel(request, f.ports);
  assert.deepEqual(result, { status: "failed", reason: "hiring", label: "a/x", rollback: "restored" });
  assert.deepEqual(f.events, [
    ["label", "a/x", "f/x"], ["layout", request.op],
    ["refresh", "a/x"], ["label", "a/x", "a/x"],
  ]);
});

test("explicit label refusal leaves original label and ownership untouched", async () => {
  for (const [request, original] of [
    [child(), "old/leaf"],
    [{
      source: { rid: "a/x", label: "a/x", kind: "top" },
      destination: "folder", destinationPath: "f", label: "f/x", op: null,
    } as RailLabelTransferRequest, "a/x"],
  ] as const) {
    const f = fixture({ writes: [refused] });
    const result = await transferRailLabel(request, f.ports);
    assert.equal(result.status, "failed");
    assert.equal(result.label, original);
    assert.equal(result.reason, "hiring");
    assert.equal(result.rollback, "none");
    assert.deepEqual(f.events, [["label", request.source.rid, request.label]]);
  }
});

test("unknown label write only continues after confirming intended label and same ownership", async () => {
  for (const transport of [unknown, new Error("transport")]) {
    const f = fixture({ writes: [transport], reads: [snapshot()] });
    assert.equal((await transferRailLabel(child(), f.ports)).status, "done");
    assert.deepEqual(f.events, [
      ["label", "child", "f/leaf"], ["refresh", "child"], ["layout", child().op],
    ]);
  }
  for (const [observed, status, reason, label] of [
    [snapshot("old/leaf"), "failed", "label-not-confirmed", "old/leaf"],
    [snapshot("concurrent"), "conflict", "label-not-confirmed", "concurrent"],
    [snapshot("f/leaf", "different"), "conflict", "ownership-changed", "f/leaf"],
    [snapshot("f/leaf", null), "conflict", "ownership-changed", "f/leaf"],
    [new Error("offline"), "unknown", "label-refresh", "old/leaf"],
  ] as const) {
    const f = fixture({ writes: [unknown], reads: [observed] });
    const result = await transferRailLabel(child(), f.ports);
    assert.equal(result.status, status);
    assert.equal(result.reason, reason);
    assert.equal(result.label, label);
    assert.equal(result.rollback, "none");
    assert.equal(result.snapshot?.label, observed instanceof Error ? undefined : observed.label);
    assert.deepEqual(f.events.map(e => e[0]), ["label", "refresh"]);
  }
});

test("detach unknown applied/unapplied and competing label/ownership reconcile before restoration", async () => {
  for (const transport of [unknown, new Error("transport")]) {
    const f = fixture({ layouts: [transport], reads: [snapshot("f/leaf", null)] });
    const result = await transferRailLabel(child(), f.ports);
    assert.equal(result.status, "done");
    assert.equal(result.label, "f/leaf");
    assert.equal(result.rollback, "none");
    assert.deepEqual(result.snapshot, { label: "f/leaf", parentRid: null });
    assert.deepEqual(f.events.map(e => e[0]), ["label", "layout", "refresh"]);
  }
  const unapplied = fixture({ writes: [ok, ok], layouts: [unknown], reads: [snapshot()] });
  const result = await transferRailLabel(child(), unapplied.ports);
  assert.deepEqual(result, { status: "failed", reason: "detach-refused", label: "old/leaf", rollback: "restored" });
  assert.deepEqual(unapplied.events, [
    ["label", "child", "f/leaf"], ["layout", child().op],
    ["refresh", "child"], ["label", "child", "old/leaf"],
  ]);
  for (const [observed, status, reason, rollback, label] of [
    [snapshot("concurrent"), "conflict", "label-changed", "conflict", "concurrent"],
    [snapshot("concurrent", null), "conflict", "label-changed", "none", "concurrent"],
    [snapshot("f/leaf", "other"), "conflict", "ownership-changed", "none", "f/leaf"],
  ] as const) {
    const f = fixture({ layouts: [unknown], reads: [observed] });
    const conflict = await transferRailLabel(child(), f.ports);
    assert.equal(conflict.status, status);
    assert.equal(conflict.reason, reason);
    assert.equal(conflict.rollback, rollback);
    assert.equal(conflict.label, label);
    assert.deepEqual(conflict.snapshot, observed);
    assert.equal(f.events.filter(e => e[0] === "label").length, 1);
    assert.deepEqual(f.events.map(e => e[0]), ["label", "layout", "refresh"]);
  }
  const unavailable = fixture({ layouts: [unknown], reads: [new Error("offline")] });
  const unavailableResult = await transferRailLabel(child(), unavailable.ports);
  assert.equal(unavailableResult.status, "unknown");
  assert.equal(unavailableResult.reason, "ownership-refresh");
  assert.equal(unavailableResult.rollback, "none");
  assert.deepEqual(unavailable.events.map(e => e[0]), ["label", "layout", "refresh"]);
});

test("explicit detach refusal guards restoration against competing state", async () => {
  const f = fixture({ writes: [ok, ok], layouts: [refused], reads: [snapshot()] });
  const result = await transferRailLabel(child(), f.ports);
  assert.deepEqual(result, { status: "failed", reason: "hiring", label: "old/leaf", rollback: "restored" });
  assert.deepEqual(f.events.map(e => e[0]), ["label", "layout", "refresh", "label"]);
  for (const [observed, status, reason, rollback, label] of [
    [snapshot("old/leaf"), "failed", "hiring", "restored", "old/leaf"],
    [snapshot("competitor"), "conflict", "label-changed", "conflict", "competitor"],
    [snapshot("f/leaf", "other"), "conflict", "ownership-changed", "none", "f/leaf"],
    [new Error("offline"), "unknown", "hiring", "unknown", "f/leaf"],
  ] as const) {
    const conflict = fixture({ layouts: [refused], reads: [observed] });
    const conflictResult = await transferRailLabel(child(), conflict.ports);
    assert.equal(conflictResult.status, status);
    assert.equal(conflictResult.reason, reason);
    assert.equal(conflictResult.rollback, rollback);
    assert.equal(conflictResult.label, label);
    assert.equal(conflictResult.snapshot?.label, observed instanceof Error ? undefined : observed.label);
    assert.deepEqual(conflict.events.map(e => e[0]), ["label", "layout", "refresh"]);
  }
});

test("restoration refusal and unknown outcomes are reported without blind retry", async () => {
  const refusedRestore = fixture({ writes: [ok, refused], layouts: [refused], reads: [snapshot()] });
  const refusal = await transferRailLabel(child(), refusedRestore.ports);
  assert.equal(refusal.status, "failed");
  assert.equal(refusal.reason, "hiring");
  assert.equal(refusal.label, "f/leaf");
  assert.equal(refusal.rollback, "failed");
  assert.deepEqual(refusal.snapshot, snapshot());
  assert.deepEqual(refusedRestore.events.map(e => e[0]), ["label", "layout", "refresh", "label"]);
  for (const [final, status, reason, rollback, label] of [
    [snapshot("old/leaf"), "failed", "hiring", "restored", "old/leaf"],
    [snapshot(), "unknown", "hiring", "unknown", "f/leaf"],
    [snapshot("competing"), "conflict", "rollback-conflict", "conflict", "competing"],
    [snapshot("old/leaf", null), "conflict", "rollback-conflict", "conflict", "old/leaf"],
    [new Error("offline"), "unknown", "hiring", "unknown", "f/leaf"],
  ] as const) {
    const f = fixture({ writes: [ok, unknown], layouts: [refused], reads: [snapshot(), final] });
    const result = await transferRailLabel(child(), f.ports);
    assert.equal(result.status, status);
    assert.equal(result.reason, reason);
    assert.equal(result.rollback, rollback);
    assert.equal(result.label, label);
    assert.equal(result.snapshot?.label, final instanceof Error ? undefined : final.label);
    assert.deepEqual(f.events.map(e => e[0]), ["label", "layout", "refresh", "label", "refresh"]);
  }
});

test("unchanged child label still detaches, without unnecessary label write or restoration", async () => {
  const okFixture = fixture({ layouts: [ok] });
  const okResult = await transferRailLabel(unchangedChild(), okFixture.ports);
  assert.deepEqual(okResult, { status: "done", label: "plain", rollback: "none", reason: "" });
  assert.deepEqual(okFixture.events, [["layout", unchangedChild().op]]);

  const refusedFixture = fixture({ layouts: [refused] });
  const refusedResult = await transferRailLabel(unchangedChild(), refusedFixture.ports);
  assert.deepEqual(refusedResult, { status: "failed", reason: "hiring", label: "plain", rollback: "none" });
  assert.deepEqual(refusedFixture.events, [["layout", unchangedChild().op]]);

  const pending = fixture({ layouts: [unknown], reads: [snapshot("plain")] });
  const pendingResult = await transferRailLabel(unchangedChild(), pending.ports);
  assert.equal(pendingResult.status, "failed");
  assert.equal(pendingResult.reason, "detach-refused");
  assert.equal(pendingResult.label, "plain");
  assert.equal(pendingResult.rollback, "none");
  assert.deepEqual(pendingResult.snapshot, snapshot("plain"));
  assert.deepEqual(pending.events.map(e => e[0]), ["layout", "refresh"]);

  const applied = fixture({ layouts: [unknown], reads: [snapshot("plain", null)] });
  const appliedResult = await transferRailLabel(unchangedChild(), applied.ports);
  assert.deepEqual(appliedResult, {
    status: "done", reason: "", label: "plain", rollback: "none",
    snapshot: { label: "plain", parentRid: null },
  });
  assert.deepEqual(applied.events.map(e => e[0]), ["layout", "refresh"]);
});

test("cancellation before writes leaves state intact; cancellation after rename restores before detach", async () => {
  const initial = fixture({ cancelled: () => true });
  const initialResult = await transferRailLabel(child(), initial.ports);
  assert.deepEqual(initialResult, { status: "cancelled", label: "old/leaf", rollback: "none", reason: "" });
  assert.deepEqual(initial.events, []);

  const unchangedCancelled = fixture({ cancelled: () => true });
  assert.equal((await transferRailLabel(unchangedChild(), unchangedCancelled.ports)).status, "cancelled");
  assert.deepEqual(unchangedCancelled.events, []);

  let checks = 0;
  const later = fixture({ writes: [ok, ok], reads: [snapshot()], cancelled: () => ++checks > 1 });
  const result = await transferRailLabel(child(), later.ports);
  assert.equal(result.status, "cancelled");
  assert.equal(result.reason, "cancelled");
  assert.equal(result.rollback, "restored");
  assert.equal(result.label, "old/leaf");
  assert.deepEqual(later.events.map(e => e[0]), ["label", "refresh", "label"]);

  let competingChecks = 0;
  const competing = fixture({ reads: [snapshot("competitor")], cancelled: () => ++competingChecks > 1 });
  const competingResult = await transferRailLabel(child(), competing.ports);
  assert.equal(competingResult.status, "conflict");
  assert.equal(competingResult.reason, "label-changed");
  assert.equal(competingResult.rollback, "conflict");
  assert.deepEqual(competing.events.map(e => e[0]), ["label", "refresh"]);

  let layoutChecks = 0;
  const beforeLayout = fixture({ cancelled: () => ++layoutChecks > 1 });
  const beforeLayoutResult = await transferRailLabel(unchangedChild(), beforeLayout.ports);
  assert.equal(beforeLayoutResult.status, "cancelled");
  assert.deepEqual(beforeLayout.events, []);
});

test("causal gates keep transfer pending through unknown reconciliation and rollback completion", async () => {
  const entered = deferred<void>();
  const release = deferred<RailLabelSnapshot>();
  const rollbackEntered = deferred<void>();
  const rollbackRelease = deferred<RailWriteResult>();
  const events: string[] = [];
  let writes = 0, completed = false;
  const promise = transferRailLabel(child(), {
    async writeLabel(_rid, label) {
      events.push(label);
      if (++writes === 1) return ok;
      rollbackEntered.resolve();
      return rollbackRelease.promise;
    },
    async layout() { events.push("detach"); return unknown; },
    async refresh() { entered.resolve(); return release.promise; },
  }).then(result => { completed = true; return result; });
  await entered.promise;
  assert.equal(completed, false);
  assert.deepEqual(events, ["f/leaf", "detach"]);
  release.resolve(snapshot());
  await rollbackEntered.promise;
  assert.equal(completed, false);
  assert.deepEqual(events, ["f/leaf", "detach", "old/leaf"]);
  rollbackRelease.resolve(ok);
  const result = await promise;
  assert.equal(completed, true);
  assert.equal(result.status, "failed");
  assert.equal(result.rollback, "restored");
  assert.equal(result.label, "old/leaf");
});

test("top move-only and restore move cannot claim success from refreshed ownership alone", async () => {
  const moved = fixture({ layouts: [ok] });
  const movedResult = await transferRailLabel(topMove(), moved.ports);
  assert.deepEqual(movedResult, { status: "done", label: "plain", rollback: "none", reason: "" });
  assert.deepEqual(moved.events, [["layout", topMove().op]]);

  const refusedMove = fixture({ layouts: [refused] });
  const refusedResult = await transferRailLabel(topMove(), refusedMove.ports);
  assert.deepEqual(refusedResult, { status: "failed", reason: "hiring", label: "plain", rollback: "none" });
  assert.deepEqual(refusedMove.events, [["layout", topMove().op]]);

  for (const request of [topMove(), restoreMove()]) {
    const pending = fixture({ layouts: [unknown], reads: [snapshot(request.label, null)] });
    const result = await transferRailLabel(request, pending.ports);
    assert.equal(result.status, "unknown");
    assert.equal(result.reason, "layout-unconfirmed");
    assert.equal(result.label, request.label);
    assert.equal(result.rollback, "none");
    assert.deepEqual(result.snapshot, { label: request.label, parentRid: null });
    assert.deepEqual(pending.events, [["layout", request.op], ["refresh", request.source.rid]]);
  }
  for (const [observed, status, reason] of [
    [snapshot("plain", "parent"), "conflict", "ownership-changed"],
    [snapshot("other", null), "conflict", "label-changed"],
  ] as const) {
    const f = fixture({ layouts: [unknown], reads: [observed] });
    const result = await transferRailLabel(topMove(), f.ports);
    assert.equal(result.status, status);
    assert.equal(result.reason, reason);
    assert.equal(result.rollback, "none");
    assert.deepEqual(result.snapshot, observed);
  }
  const unavailable = fixture({ layouts: [unknown], reads: [new Error("offline")] });
  const unavailableResult = await transferRailLabel(topMove(), unavailable.ports);
  assert.equal(unavailableResult.status, "unknown");
  assert.equal(unavailableResult.reason, "ownership-refresh");
  assert.equal(unavailableResult.rollback, "none");

  const detached = fixture({ layouts: [unknown], reads: [snapshot("new/leaf", null)] });
  const detachedResult = await transferRailLabel(restoreDetach(), detached.ports);
  assert.deepEqual(detachedResult, {
    status: "done", reason: "", label: "new/leaf", rollback: "none",
    snapshot: { label: "new/leaf", parentRid: null },
  });
  assert.deepEqual(detached.events, [["layout", restoreDetach().op], ["refresh", "rest"]]);

  const stillAttached = fixture({ layouts: [unknown], reads: [snapshot("new/leaf", "parent")] });
  const stillAttachedResult = await transferRailLabel(restoreDetach(), stillAttached.ports);
  assert.equal(stillAttachedResult.status, "conflict");
  assert.equal(stillAttachedResult.reason, "ownership-changed");
  assert.equal(stillAttachedResult.rollback, "none");

  const renamed = fixture({ layouts: [unknown], reads: [snapshot("other", null)] });
  const renamedResult = await transferRailLabel(restoreDetach(), renamed.ports);
  assert.equal(renamedResult.status, "conflict");
  assert.equal(renamedResult.reason, "label-changed");
  assert.equal(renamedResult.label, "other");
});

test("storedChild restore ops accept legacy labels and skip new-entry grammar", async () => {
  for (const request of [
    {
      source: { rid: "rest", label: "a//b", kind: "restore", storedChild: true },
      destination: "root", destinationPath: "", label: "a//b",
      op: { op: "detach", rid: "rest", after: "B" },
    } as RailLabelTransferRequest,
    {
      source: { rid: "rest", label: "a//b", kind: "restore", storedChild: false },
      destination: "root", destinationPath: "", label: "a//b",
      op: { op: "move", rid: "rest", after: "B" },
    } as RailLabelTransferRequest,
  ]) {
    const f = fixture({ layouts: [ok] });
    const result = await transferRailLabel(request, f.ports);
    assert.deepEqual(result, { status: "done", label: "a//b", rollback: "none", reason: "" });
    assert.deepEqual(f.events, [["layout", request.op]]);
  }
});
