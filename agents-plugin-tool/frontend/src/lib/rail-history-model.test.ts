import assert from "node:assert/strict";
import { test } from "node:test";
import { RailHistoryModel, type Gap, type Segment } from "./rail-history-model.ts";
import type { RailHistoryPage, RailHistoryRow } from "./rail-history-contract.ts";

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
