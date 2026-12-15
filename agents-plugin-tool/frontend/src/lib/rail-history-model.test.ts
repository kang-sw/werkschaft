import assert from "node:assert/strict";
import { test } from "node:test";
import { RailHistoryModel, type Gap, type Segment } from "./rail-history-model.ts";
import type { RailHistoryBoundary, RailHistoryPage, RailHistoryRow } from "./rail-history-contract.ts";

const hot = new Set<string>();
function row(id: string, activity = 100, bucket = "20261201"): RailHistoryRow {
  return { id, bucket, activity_ms: activity, seq: 1, location: "archive", html: "<div></div>" };
}
function page(next: string, ...ids: string[]): RailHistoryPage {
  return { state: "ok", rows: ids.map(id => row(id)), next, exhausted: !next, seq: 10 };
}
function ids(segment: Segment): string[] {
  return segment.rows.map(item => item.id);
}
// Raw catalog boundary of a page whose trailing (or all) rows were filtered.
function bound(id: string, activity = 100, bucket = "20261201"): RailHistoryBoundary {
  return { id, bucket, activity_ms: activity, seq: 1 };
}
function filtered(next: string, end: string): RailHistoryPage {
  return { ...page(next), end: bound(end) };
}
function archived(id: string, seq = 11): RailHistoryRow {
  return { ...row(id), seq };
}

test("append preserves resident segments, deduplicates by ID and seeds seq exactly once", () => {
  const model = new RailHistoryModel();
  const first = model.page(page("opaque", "a", "b", "b"), hot, {})!;
  const second = model.page({ ...page("", "b", "c", "d"), seq: 20 }, new Set(["d"]), {})!;
  assert.deepEqual(ids(first), ["a", "b"]);
  assert.deepEqual(ids(second), ["c"]);
  assert.equal(second.cursor, "opaque");
  assert.equal(model.slots[0], first);
  assert.equal(model.seq, 10);
  assert.equal(model.exhausted, true);
  assert.equal(model.byId.size, 3);
});

test("since orders by bucket, activity and ID, inserting newer rows into a resident head segment", () => {
  const model = new RailHistoryModel();
  const segment = model.page({ ...page("next"), rows: [row("a", 200), row("z", 1, "20261130")] }, hot, {})!;
  const patch = model.since([
    row("before", 300), row("past", 0, "20261130"), row("c"), row("b"), row("b"),
    { ...row("d", 150), location: "conflict" }, { ...row("e", 300, "20261130"), location: "pending-hot" },
    row("active"),
  ], new Set(["active"]), {});
  assert.deepEqual(ids(segment), ["before", "a", "d", "b", "c", "e", "z"]);
  assert.equal(patch.inserted.length, 5);
  const promoted = model.since([{ id: "b", location: "hot", seq: 12 }], hot, {});
  assert.deepEqual(promoted.removed, ["b"]);
  assert.equal(model.byId.has("b"), false);
  assert.deepEqual(ids(segment), ["before", "a", "d", "c", "e", "z"]);
});

test("since drops newer-than-head rows when the head segment was evicted into a gap", () => {
  const model = new RailHistoryModel(4);
  model.page(page("ab", "a", "b"), hot, {});
  const middle = model.page(page("cd", "c", "d"), hot, {})!;
  model.page(page("", "e", "f"), hot, { anchor: middle });
  assert.equal("rows" in model.slots[0]!, false);
  const patch = model.since([row("before", 300)], hot, {});
  assert.equal(patch.inserted.length, 0);
  assert.equal(model.byId.has("before"), false);
});

test("since creates a head segment when empty and exhausted, but drops when not exhausted", () => {
  const emptyUnloaded = new RailHistoryModel();
  assert.equal(emptyUnloaded.since([row("a", 200)], hot, {}).inserted.length, 0);
  assert.equal(emptyUnloaded.slots.length, 0);

  const emptyExhausted = new RailHistoryModel(2);
  emptyExhausted.page(page(""), hot, {});
  assert.equal(emptyExhausted.exhausted, true);
  assert.equal(emptyExhausted.slots.length, 0);

  const first = emptyExhausted.since([row("mid", 200)], hot, {});
  assert.equal(first.inserted.length, 1);
  assert.equal(emptyExhausted.slots.length, 1);
  assert.deepEqual(ids(emptyExhausted.slots[0] as Segment), ["mid"]);

  const second = emptyExhausted.since([row("top", 300), row("old", 100)], hot, { selected: "mid" });
  assert.equal(second.paused, true);
  assert.deepEqual(ids(emptyExhausted.slots[0] as Segment), ["top", "mid"]);
  assert.equal(emptyExhausted.byId.size, 2);

  const larger = new RailHistoryModel(4);
  larger.page(page(""), hot, {});
  larger.since([row("top", 300), row("old", 100)], hot, {});
  assert.deepEqual(ids(larger.slots[0] as Segment), ["top", "old"]);
});

test("conflict rows stay resident in page and since even when their ID is in hot", () => {
  const model = new RailHistoryModel();
  const hotWithConflict = new Set(["conf1", "arch1"]);
  const seg = model.page({
    ...page(""),
    rows: [
      { ...row("conf1", 200), location: "conflict" },
      row("arch1", 150),
      row("arch2", 100),
    ],
  }, hotWithConflict, {})!;
  assert.deepEqual(ids(seg), ["conf1", "arch2"]);
  const sinceConflict = model.since([
    { ...row("conf2", 180), location: "conflict", seq: 11 },
  ], new Set(["conf1", "conf2", "arch1"]), {});
  assert.equal(sinceConflict.inserted.length, 1);
  assert.deepEqual(ids(seg), ["conf1", "conf2", "arch2"]);
  const resolved = model.since([{ id: "conf1", location: "hot", seq: 12 }], hotWithConflict, {});
  assert.deepEqual(resolved.removed, ["conf1"]);
  assert.deepEqual(ids(seg), ["conf2", "arch2"]);
});

test("evicts farthest unprotected page, skips holes on catch-up and refills from start cursor", () => {
  const model = new RailHistoryModel(8);
  model.page(page("ab", "a", "b"), hot, {});
  model.page(page("cd", "c", "d"), hot, {});
  model.page(page("ef", "e", "f"), hot, {});
  const anchor = model.page(page("gh", "g", "h"), hot, {})!;
  const reading = { anchor, selected: "b", focused: "d" };
  model.page(page("", "i", "j"), hot, reading);
  const gap = model.slots[2]!;
  assert.deepEqual([..."abcdefghij"].filter(id => model.byId.has(id)), [..."abcdghij"]);
  assert.equal("rows" in gap, false);
  assert.equal(gap.cursor, "cd");
  assert.equal(model.since([row("ee")], hot, reading).inserted.length, 0);
  const reloaded = model.page(page("ef", "e", "f"), hot, { anchor }, gap)!;
  assert.equal(reloaded.cursor, "cd");
  assert.deepEqual(ids(reloaded), ["e", "f"]);
  assert.equal(model.byId.size, 8);
  assert.equal(model.byId.has("a"), false);
});

test("reload at the head evicts the tail and resets next even after exhaustion", () => {
  const model = new RailHistoryModel(4);
  model.page(page("ab", "a", "b"), hot, {});
  const middle = model.page(page("cd", "c", "d"), hot, {})!;
  model.page(page("", "e", "f"), hot, { anchor: middle });
  const gap = model.slots[0]!;
  assert.equal(gap.cursor, "");
  assert.ok(!("rows" in gap));
  model.page(page("ab", "a", "b"), hot, { anchor: middle, focused: "c" }, gap);
  assert.equal(model.exhausted, false);
  assert.equal(model.next, "cd");
  assert.equal(model.byId.has("e"), false);
  assert.equal(model.byId.size, 4);
});

test("repeated head eviction coalesces gaps and advances the remaining reload cursor", () => {
  const model = new RailHistoryModel(4);
  for (const id of "abcdefghij") model.page(page(id, id), hot, {});
  assert.equal(model.slots.length, 5);
  const gap: Gap = model.slots[0]!;
  assert.equal(gap.cursor, "");
  assert.equal(gap.end.id, "f");
  const first = model.page(page("a", "a"), hot, { anchor: model.byId.get("g") }, gap);
  assert.deepEqual(ids(first!), ["a"]);
  assert.equal(model.slots[1]?.cursor, "a");
  assert.equal(model.next, "i");
});

test("protected segments pause automatic growth at the cap", () => {
  const model = new RailHistoryModel(2);
  model.page(page("c", "a", "c"), hot, {});
  assert.ok(model.since([row("b")], hot, { selected: "c" }).paused);
  assert.deepEqual([...model.byId.keys()], ["a", "c"]);
});

test("filtered empty pages advance the cursor and a 400 restart clears all state", () => {
  const model = new RailHistoryModel(1);
  model.page(page("filtered"), hot, {});
  assert.equal(model.next, "filtered");
  model.page(page("a", "a"), hot, {});
  model.page(page("", "b"), hot, {});
  model.restart();
  assert.equal(model.next, "");
  assert.equal(model.exhausted, false);
  assert.equal(model.byId.size, 0);
  assert.equal(model.slots.length, 0);
  assert.equal(model.seq, undefined);
  assert.equal(model.page(page("a", "a"), hot, {})?.cursor, "");
});

test("a large pinned page does not consume the cursor of a deferred load", () => {
  const model = new RailHistoryModel(3);
  model.page(page("ab", "a", "b"), hot, {});
  assert.equal(model.page(page("", "c", "d"), hot, { selected: "a" }), undefined);
  assert.equal(model.next, "ab");
  assert.equal(model.exhausted, false);
  assert.equal(model.byId.size, 2);
  assert.deepEqual(ids(model.page(page("", "c", "d"), hot, {})!), ["c", "d"]);
});

test("a filtered tail row later archived via since routes into the loaded segment", () => {
  const model = new RailHistoryModel();
  const first = model.page({ ...page("c", "a"), end: bound("c") }, hot, {})!;
  assert.equal(first.end.id, "c");
  const patch = model.since([archived("b")], hot, {});
  assert.equal(patch.inserted.length, 1);
  assert.equal(model.byId.get("b"), first);
  assert.deepEqual(ids(first), ["a", "b"]);
  const second = model.page(page("", "d"), hot, {})!;
  assert.equal(second.cursor, "c");
  assert.deepEqual(model.slots, [first, second]);
});

test("a fully filtered first page covers its range until a since row or the next page claims it", () => {
  const viaSince = new RailHistoryModel();
  assert.equal(viaSince.page(filtered("p1", "c"), hot, {}), undefined);
  assert.equal(viaSince.slots.length, 0);
  assert.equal(viaSince.next, "p1");
  assert.equal(viaSince.since([archived("d")], hot, {}).inserted.length, 0);
  assert.equal(viaSince.since([archived("b")], hot, {}).inserted.length, 1);
  const head = viaSince.slots[0] as Segment;
  assert.equal(viaSince.slots.length, 1);
  assert.equal(head.cursor, "");
  assert.equal(head.end.id, "c");
  assert.deepEqual(ids(head), ["b"]);
  const later = viaSince.page(page("", "d", "e"), hot, {})!;
  assert.equal(later.cursor, "p1");
  assert.deepEqual(viaSince.slots, [head, later]);

  const viaPage = new RailHistoryModel(2);
  viaPage.page(filtered("p1", "c"), hot, {});
  const second = viaPage.page(page("p2", "d", "e"), hot, {})!;
  assert.equal(second.cursor, "");
  assert.equal(viaPage.since([archived("b")], hot, { selected: "d" }).paused, true);
  assert.equal(viaPage.byId.has("b"), false);
  const third = viaPage.page(page("", "f", "g"), hot, {});
  assert.ok(third);
  const gap = viaPage.slots[0]!;
  assert.ok(!("rows" in gap));
  assert.equal(gap.cursor, "");
  assert.equal(gap.end.id, "e");
});

test("a fully filtered later page extends the previous segment so since rows route into it", () => {
  const model = new RailHistoryModel();
  const first = model.page(page("p1", "a"), hot, {})!;
  assert.equal(model.page(filtered("p2", "c"), hot, {}), undefined);
  assert.deepEqual(model.slots, [first]);
  assert.equal(first.end.id, "c");
  assert.equal(model.next, "p2");
  assert.equal(model.since([archived("b")], hot, {}).inserted.length, 1);
  assert.equal(model.byId.get("b"), first);
  assert.equal(model.since([archived("d")], hot, {}).inserted.length, 0);
  assert.equal(model.page(page("", "d"), hot, {})?.cursor, "p2");
});

test("fully filtered gap refills keep boundaries contiguous and cursor ranges intact", () => {
  // [a b] [gap ab..d] [e f]
  const middle = new RailHistoryModel(5);
  const head = middle.page(page("ab", "a", "b"), hot, {})!;
  middle.page(page("cd", "c", "d"), hot, {});
  const tail = middle.page(page("ef", "e", "f"), hot, { anchor: head })!;
  const gap = middle.slots[1]!;
  assert.ok(!("rows" in gap));
  assert.equal(gap.cursor, "ab");
  assert.equal(middle.page(filtered("c", "c"), hot, { anchor: head }, gap), undefined);
  const partial = middle.slots[1]!;
  assert.equal(middle.slots[0], head);
  assert.equal(head.end.id, "c");
  assert.ok(!("rows" in partial));
  assert.equal(partial.cursor, "c");
  assert.equal(partial.end.id, "d");
  assert.equal(middle.since([archived("bb")], hot, { anchor: head }).inserted.length, 1);
  assert.equal(middle.byId.get("bb"), head);
  assert.equal(middle.page(filtered("dd", "d"), hot, { anchor: head }, partial), undefined);
  assert.deepEqual(middle.slots, [head, tail]);
  assert.equal(head.end.id, "d");
  assert.equal(tail.cursor, "cd");
  assert.equal(middle.next, "ef");
  assert.equal(middle.since([archived("cc")], hot, { anchor: head }).inserted.length, 1);
  assert.equal(middle.byId.get("cc"), head);

  // [gap ""..b] [c d] [e f]
  const leading = new RailHistoryModel(4);
  leading.page(page("ab", "a", "b"), hot, {});
  const anchor = leading.page(page("cd", "c", "d"), hot, {})!;
  leading.page(page("ef", "e", "f"), hot, { anchor });
  const first = leading.slots[0]!;
  assert.ok(!("rows" in first));
  assert.equal(first.cursor, "");
  assert.equal(leading.page(filtered("a", "a"), hot, { anchor }, first), undefined);
  const rest = leading.slots[0]!;
  assert.ok(!("rows" in rest));
  assert.equal(rest.cursor, "a");
  assert.equal(rest.end.id, "b");
  // A row inside the covered range ["" .. a] materializes a head before the
  // partially refilled gap, which keeps its identity.
  assert.equal(leading.since([archived("0")], hot, { anchor, selected: "0" }).inserted.length, 1);
  const materialized = leading.slots[0] as Segment;
  assert.deepEqual(ids(materialized), ["0"]);
  assert.equal(materialized.cursor, "");
  assert.equal(materialized.end.id, "a");
  assert.equal(leading.slots[1], rest);
  assert.equal(leading.page(filtered("b", "b"), hot, { anchor }, rest), undefined);
  assert.deepEqual(leading.slots.slice(0, 2), [materialized, anchor]);
  assert.equal(materialized.end.id, "b");
  assert.equal(anchor.cursor, "ab");

  // A complete filtered refill of a leading gap hands its start cursor to the
  // next segment, so evicting that segment reloads the whole range.
  const absorbed = new RailHistoryModel(4);
  absorbed.page(page("ab", "a", "b"), hot, {});
  const second = absorbed.page(page("cd", "c", "d"), hot, {})!;
  absorbed.page(page("ef", "e", "f"), hot, { anchor: second });
  const lead = absorbed.slots[0]!;
  absorbed.page(filtered("a", "a"), hot, { anchor: second }, lead);
  absorbed.page(filtered("b", "b"), hot, { anchor: second }, absorbed.slots[0]);
  assert.equal(absorbed.slots[0], second);
  assert.equal(second.cursor, "");
  assert.equal(absorbed.since([archived("0")], hot, { anchor: second }).inserted.length, 1);
  assert.equal(absorbed.byId.get("0"), second);
});

test("a leading gap refill with surviving rows adopts the covered start cursor", () => {
  const model = new RailHistoryModel(4);
  model.page(page("ab", "a", "b"), hot, {});
  const anchor = model.page(page("cd", "c", "d"), hot, {})!;
  model.page(page("ef", "e", "f"), hot, { anchor });
  model.page(filtered("0", "0"), hot, { anchor }, model.slots[0]);
  const refill = model.page(page("a", "a"), hot, { anchor }, model.slots[0])!;
  assert.equal(refill.cursor, "");
  assert.equal(model.slots[0], refill);
  assert.equal(model.slots[1]?.cursor, "a");
});

test("a complete leading gap refill with surviving rows adopts and clears the covered prefix", () => {
  // slots: [Gap("" .. b), anchor(c, d), (e, f)] with covered ["" .. 0] after a
  // partial all-filtered refill, then a complete refill with surviving rows.
  function refilled() {
    const model = new RailHistoryModel(4);
    model.page(page("ab", "a", "b"), hot, {});
    const anchor = model.page(page("cd", "c", "d"), hot, {})!;
    model.page(page("ef", "e", "f"), hot, { anchor });
    model.page(filtered("0", "0"), hot, { anchor }, model.slots[0]);
    const refill = model.page(page("b", "a", "b"), hot, { anchor }, model.slots[0])!;
    assert.deepEqual(ids(refill), ["a", "b"]);
    assert.equal(model.slots[0], refill);
    assert.equal(refill.cursor, "");
    return { model, refill };
  }

  // The covered prefix is absorbed: a row inside it routes into the refill
  // segment instead of materializing a separate head.
  const routed = refilled();
  assert.equal(routed.model.since([archived("0")], hot, { selected: "0" }).inserted.length, 1);
  assert.equal(routed.model.byId.get("0"), routed.refill);
  assert.equal(routed.model.slots[0], routed.refill);

  // Evicting the refill segment leaves a gap that reloads from the true start.
  const evicted = refilled();
  assert.ok(evicted.model.page(page("ef", "e", "f"), hot, {}));
  const gap = evicted.model.slots[0]!;
  assert.ok(!("rows" in gap));
  assert.equal(gap.cursor, "");
  assert.equal(gap.end.id, "b");
});

test("older servers without end keep prior boundaries and an empty exhausted page has no slots", () => {
  const model = new RailHistoryModel();
  const first = model.page(page("c", "a"), hot, {})!;
  assert.equal(first.end.id, "a");
  assert.equal(model.since([archived("b")], hot, {}).inserted.length, 0);
  assert.equal(model.page(page("d"), hot, {}), undefined);
  assert.equal(first.end.id, "a");
  assert.equal(model.next, "d");

  const unknown = new RailHistoryModel();
  unknown.page(page("p1"), hot, {});
  assert.equal(unknown.slots.length, 0);
  assert.equal(unknown.since([archived("b")], hot, {}).inserted.length, 0);
  assert.equal(unknown.page(page("", "c"), hot, {})?.cursor, "p1");

  const empty = new RailHistoryModel();
  empty.page(page(""), hot, {});
  assert.equal(empty.exhausted, true);
  assert.equal(empty.slots.length, 0);

  const exhaustedFiltered = new RailHistoryModel();
  exhaustedFiltered.page(filtered("", "c"), hot, {});
  assert.equal(exhaustedFiltered.slots.length, 0);
  assert.equal(exhaustedFiltered.since([archived("b")], hot, {}).inserted.length, 1);
  assert.equal((exhaustedFiltered.slots[0] as Segment).end.id, "c");
});

test("remove emptying a segment keeps its range so a re-archived row is not lost", () => {
  // Trailing segment: the previous segment absorbs the removed range.
  const trailing = new RailHistoryModel();
  const first = trailing.page(page("a", "a"), hot, {})!;
  trailing.page(page("b", "b"), hot, {});
  assert.deepEqual(trailing.since([{ id: "b", location: "hot", seq: 11 }], hot, {}).removed, ["b"]);
  assert.deepEqual(trailing.slots, [first]);
  assert.equal(first.end.id, "b");
  assert.equal(trailing.since([archived("b", 12)], hot, {}).inserted.length, 1);
  assert.equal(trailing.byId.get("b"), first);

  // Leading segment: the next segment adopts the removed start cursor.
  const leading = new RailHistoryModel();
  leading.page(page("a", "a"), hot, {});
  const next = leading.page(page("b", "b"), hot, {})!;
  assert.equal(leading.remove("a"), true);
  assert.deepEqual(leading.slots, [next]);
  assert.equal(next.cursor, "");
  assert.equal(leading.since([archived("a", 12)], hot, {}).inserted.length, 1);
  assert.equal(leading.byId.get("a"), next);

  // Only segment: the range is kept as covered and materializes on re-archive.
  const only = new RailHistoryModel();
  only.page(page("a", "a"), hot, {});
  assert.equal(only.remove("a"), true);
  assert.equal(only.slots.length, 0);
  assert.equal(only.since([archived("a", 12)], hot, {}).inserted.length, 1);
  assert.equal((only.slots[0] as Segment).cursor, "");

  // Trailing segment after a gap: the gap is extended in place. Known
  // limitation (out of scope): once exhausted, rows past a trailing gap are not
  // absorbed by range(), so re-archived rows here are recovered by reloading
  // the gap rather than via since.
  const gapped = new RailHistoryModel(4);
  const head = gapped.page(page("ab", "a", "b"), hot, {})!;
  gapped.page(page("cd", "c", "d"), hot, {});
  gapped.page(page("", "e", "f"), hot, { anchor: head });
  const gap = gapped.slots[1]!;
  assert.ok(!("rows" in gap));
  gapped.remove("e");
  gapped.remove("f");
  assert.deepEqual(gapped.slots, [head, gap]);
  assert.equal(gap.end.id, "f");
});

test("gap reload tolerates a removed boundary and does not overlap the surviving neighbor", () => {
  const model = new RailHistoryModel(4);
  model.page(page("ab", "a", "b"), hot, {});
  const anchor = model.page(page("cd", "c", "d"), hot, {})!;
  model.page(page("ef", "e", "f"), hot, {});
  const gap = model.slots[0]!;
  assert.ok(!("rows" in gap));
  const reloaded = model.page(page("ac", "a", "c"), hot, { anchor }, gap)!;
  assert.deepEqual(ids(reloaded), ["a"]);
  assert.equal(model.byId.get("c"), anchor);
  assert.equal(model.next, "cd");
});
