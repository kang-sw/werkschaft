import assert from "node:assert/strict";
import test from "node:test";
import {
  transferRailLabel, type RailLabelTransferRequest, type RailLabelTransferPorts,
  type RailLabelSnapshot, type RailWriteResult,
} from "./rail-label-transfer.ts";

function deferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

const ok: RailWriteResult = { ok: true, status: 200 };
const unknown: RailWriteResult = { ok: false, status: 0 };
const refused: RailWriteResult = { ok: false, status: 409, reason: "hiring" };
const child = (): RailLabelTransferRequest => ({
  rid: "child", label: "old/leaf", destinationPath: "f", isChild: true, parentRid: "parent",
  placement: { op: "detach", rid: "child", after: "f/last" },
});
const snapshot = (label = "f/old/leaf", parentRid: string | null = "parent"): RailLabelSnapshot => ({ label, parentRid });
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
  const result = await transferRailLabel(request, f.ports);
  assert.deepEqual(result, { status: "done", label: "f/old/leaf", rollback: "none", reason: "" });
  assert.deepEqual(f.events, [
    ["label", "child", "f/old/leaf"], ["layout", request.placement],
  ]);
  assert.deepEqual(request, child());
});

test("top-level rename replaces prefix; root strips it without any layout write", async () => {
  for (const [label, destinationPath, expected] of [
    ["old/path/leaf", "f", "f/leaf"], ["old/path/leaf", "", "leaf"],
    ["bad//path", "f", "f/bad//path"], ["", "f", "f/reply"],
  ]) {
    const f = fixture();
    const result = await transferRailLabel({ rid: "reply", label: label!, destinationPath: destinationPath!, isChild: false }, f.ports);
    assert.equal(result.status, "done");
    assert.equal(result.label, expected);
    assert.deepEqual(f.events, [["label", "reply", expected]]);
  }
  for (const label of ["plain", "bad//path", ""]) {
    const f = fixture();
    assert.equal((await transferRailLabel({ rid: "r", label, destinationPath: "", isChild: false }, f.ports)).status, "noop");
    assert.deepEqual(f.events, []);
  }
});

test("preflight 64/65 supplementary codepoints, quote and destination errors cause zero writes", async () => {
  for (const length of [62, 63]) {
    const f = fixture();
    const label = "😀".repeat(length);
    const result = await transferRailLabel({ rid: "r", label, destinationPath: "f", isChild: false }, f.ports);
    assert.equal(result.status, length === 62 ? "done" : "invalid");
    if (length === 62) assert.deepEqual(f.events, [["label", "r", "f/" + label]]);
    else assert.deepEqual(f.events, []);
  }
  for (const request of [
    { ...child(), destinationPath: "f//x" }, { ...child(), label: 'bad"name' },
    { ...child(), parentRid: undefined }, { ...child(), placement: null },
    { ...child(), placement: { op: "move" as const, rid: "child", after: "parent" } },
    { ...child(), placement: { op: "detach" as const, rid: "other", after: "parent" } },
    { ...child(), placement: { op: "detach" as const, rid: "child" } },
    { ...child(), placement: { op: "detach" as const, rid: "child", after: "child" } },
    { ...child(), placement: { op: "detach" as const, rid: "child", after: "a", before: "b" } },
  ]) {
    const f = fixture();
    assert.equal((await transferRailLabel(request, f.ports)).status, "invalid");
    assert.deepEqual(f.events, []);
  }
});

test("explicit label refusal leaves original label and ownership untouched", async () => {
  const f = fixture({ writes: [refused] });
  const result = await transferRailLabel(child(), f.ports);
  assert.equal(result.status, "failed");
  assert.equal(result.label, "old/leaf");
  assert.equal(result.reason, "hiring");
  assert.equal(result.rollback, "none");
  assert.deepEqual(f.events, [["label", "child", "f/old/leaf"]]);
});

test("unknown label write only continues after confirming intended label and same ownership", async () => {
  for (const transport of [unknown, new Error("transport")]) {
    const f = fixture({ writes: [transport], reads: [snapshot()] });
    assert.equal((await transferRailLabel(child(), f.ports)).status, "done");
    assert.deepEqual(f.events, [
      ["label", "child", "f/old/leaf"], ["refresh", "child"], ["layout", child().placement],
    ]);
  }
  for (const [observed, status] of [
    [snapshot("old/leaf"), "failed"],
    [snapshot("concurrent"), "conflict"],
    [snapshot("f/old/leaf", "different"), "conflict"],
    [snapshot("f/old/leaf", null), "conflict"],
    [new Error("offline"), "unknown"],
  ] as const) {
    const f = fixture({ writes: [unknown], reads: [observed] });
    const result = await transferRailLabel(child(), f.ports);
    assert.equal(result.status, status);
    assert.equal(result.rollback, "none");
    assert.deepEqual(f.events.map(e => e[0]), ["label", "refresh"]);
  }
});

test("detach unknown applied/unapplied and competing label/ownership reconcile before restoration", async () => {
  for (const transport of [unknown, new Error("transport")]) {
    const f = fixture({ layouts: [transport], reads: [snapshot("f/old/leaf", null)] });
    const result = await transferRailLabel(child(), f.ports);
    assert.equal(result.status, "done");
    assert.equal(result.rollback, "none");
    assert.deepEqual(f.events.map(e => e[0]), ["label", "layout", "refresh"]);
  }
  const unapplied = fixture({ writes: [ok, ok], layouts: [unknown], reads: [snapshot()] });
  const result = await transferRailLabel(child(), unapplied.ports);
  assert.equal(result.status, "failed");
  assert.equal(result.rollback, "restored");
  assert.equal(result.label, "old/leaf");
  assert.deepEqual(unapplied.events, [
    ["label", "child", "f/old/leaf"], ["layout", child().placement],
    ["refresh", "child"], ["label", "child", "old/leaf"],
  ]);
  for (const observed of [snapshot("concurrent"), snapshot("concurrent", null), snapshot("f/old/leaf", "other")]) {
    const f = fixture({ layouts: [unknown], reads: [observed] });
    const result = await transferRailLabel(child(), f.ports);
    assert.equal(result.status, "conflict");
    assert.equal(result.label, observed.label);
    assert.equal(f.events.filter(e => e[0] === "label").length, 1);
  }
  const unavailable = fixture({ layouts: [unknown], reads: [new Error("offline")] });
  assert.equal((await transferRailLabel(child(), unavailable.ports)).status, "unknown");
});

test("explicit detach refusal guards restoration against competing state", async () => {
  const f = fixture({ writes: [ok, ok], layouts: [refused], reads: [snapshot()] });
  const result = await transferRailLabel(child(), f.ports);
  assert.equal(result.status, "failed");
  assert.equal(result.reason, "hiring");
  assert.equal(result.rollback, "restored");
  assert.deepEqual(f.events.map(e => e[0]), ["label", "layout", "refresh", "label"]);
  for (const [observed, status, rollback] of [
    [snapshot("old/leaf"), "failed", "restored"],
    [snapshot("competitor"), "conflict", "conflict"],
    [snapshot("f/old/leaf", "other"), "conflict", "none"],
    [new Error("offline"), "unknown", "unknown"],
  ] as const) {
    const f = fixture({ layouts: [refused], reads: [observed] });
    const result = await transferRailLabel(child(), f.ports);
    assert.equal(result.status, status);
    assert.equal(result.rollback, rollback);
    assert.deepEqual(f.events.map(e => e[0]), ["label", "layout", "refresh"]);
  }
});

test("restoration refusal and unknown outcomes are reported without blind retry", async () => {
  const refusedRestore = fixture({ writes: [ok, refused], layouts: [refused], reads: [snapshot()] });
  const refusal = await transferRailLabel(child(), refusedRestore.ports);
  assert.equal(refusal.status, "failed");
  assert.equal(refusal.rollback, "failed");
  for (const [final, status, rollback] of [
    [snapshot("old/leaf"), "failed", "restored"],
    [snapshot(), "unknown", "unknown"],
    [snapshot("competing"), "conflict", "conflict"],
    [snapshot("old/leaf", null), "conflict", "conflict"],
    [new Error("offline"), "unknown", "unknown"],
  ] as const) {
    const f = fixture({ writes: [ok, unknown], layouts: [refused], reads: [snapshot(), final] });
    const result = await transferRailLabel(child(), f.ports);
    assert.equal(result.status, status);
    assert.equal(result.rollback, rollback);
    assert.deepEqual(f.events.map(e => e[0]), ["label", "layout", "refresh", "label", "refresh"]);
  }
});

test("unchanged child label still detaches, without unnecessary label write or restoration", async () => {
  for (const layout of [ok, refused, unknown]) {
    const f = fixture({ layouts: [layout], reads: layout.status === 0 ? [snapshot("plain")] : [] });
    const request = { ...child(), label: "plain", destinationPath: "" };
    const result = await transferRailLabel(request, f.ports);
    assert.equal(result.status, layout.ok ? "done" : "failed");
    assert.equal(result.rollback, "none");
    assert.deepEqual(f.events.map(e => e[0]), layout.status === 0 ? ["layout", "refresh"] : ["layout"]);
  }
});

test("cancellation before writes leaves state intact; cancellation after rename restores before detach", async () => {
  const initial = fixture({ cancelled: () => true });
  assert.equal((await transferRailLabel(child(), initial.ports)).status, "cancelled");
  assert.deepEqual(initial.events, []);
  let checks = 0;
  const later = fixture({ writes: [ok, ok], reads: [snapshot()], cancelled: () => ++checks > 1 });
  const result = await transferRailLabel(child(), later.ports);
  assert.equal(result.status, "cancelled");
  assert.equal(result.rollback, "restored");
  assert.equal(result.label, "old/leaf");
  assert.deepEqual(later.events.map(e => e[0]), ["label", "refresh", "label"]);
  let competingChecks = 0;
  const competing = fixture({ reads: [snapshot("competitor")], cancelled: () => ++competingChecks > 1 });
  assert.equal((await transferRailLabel(child(), competing.ports)).status, "conflict");
  assert.deepEqual(competing.events.map(e => e[0]), ["label", "refresh"]);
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
  // Reaching refresh proves the competing transfer is suspended at this gate.
  await entered.promise;
  assert.equal(completed, false);
  assert.deepEqual(events, ["f/old/leaf", "detach"]);
  release.resolve(snapshot());
  await rollbackEntered.promise;
  assert.equal(completed, false);
  assert.deepEqual(events, ["f/old/leaf", "detach", "old/leaf"]);
  rollbackRelease.resolve(ok);
  const result = await promise;
  assert.equal(completed, true);
  assert.equal(result.rollback, "restored");
});
