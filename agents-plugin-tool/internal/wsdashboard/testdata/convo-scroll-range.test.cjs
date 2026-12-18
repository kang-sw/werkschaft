"use strict";
// ConvoScroll's READING anchor across conversation range spacers
// (dashboard-conversation.js): split, join and eviction move keys between
// spacers whose nodes stay connected, so a keyed reference must be re-found by
// key and measured at that key's place inside the range, not at the node's top.
const test = require("node:test");
const assert = require("node:assert/strict");
const { createHarness } = require("./convo-scroll-harness.cjs");

const key = (i) => "e" + String(i).padStart(4, "0");
const ROW = 60;

function rangeHarness() {
  const h = createHarness({ rows: 0, client: 300, atBottom: false });
  // The page's entryKeys: every key to its current holder, a row or a range.
  h.context.entryKeys = () => {
    const m = {};
    h.entries.children.forEach((c) => {
      if (c.wsRange) c.wsRange.items.forEach((it) => { m[it.k] = c; });
      else m[c.attrs["data-entry"]] = c;
    });
    return m;
  };
  return h;
}
const items = (from, to) => { const out = []; for (let i = from; i <= to; i++) out.push({ k: key(i), at: "", s: ROW, m: 0, v: 1 }); return out; };
function sync(sp) {
  const R = sp.wsRange;
  sp.attrs["data-entry"] = R.items[0].k;
  sp.h = R.items.reduce((s, it) => s + (it.v ? it.s : 0), 0);
}
function spacer(h, list, at) {
  const sp = h.addRow(list[0].k, 0, at);
  sp.wsRange = { items: list, sum: 0, vis: list.length, gap: 0 };
  sync(sp);
  return sp;
}
// The reader scrolls up into the history to scrollTop `to` and rests there.
function readAt(h, to) {
  h.settleAll();
  h.wheel(to - h.top);
  h.settleAll();
  assert.equal(h.mode, "reading");
  assert.equal(h.top, to);
}

test("a split that keeps the tail on the anchored range node does not move the reader", () => {
  const h = rangeHarness();
  const sp = spacer(h, items(1, 2850));
  for (let i = 2851; i <= 2870; i++) h.addRow(key(i), ROW);
  h.L.st = h.max; h.settleAll();
  readAt(h, 100000);
  const tok = h.cs.captureAnchor();
  // convoIsolate in its first half: a new prefix node, sp keeps e1001..e2850.
  const prefix = spacer(h, sp.wsRange.items.splice(0, 1000), 0);
  sync(sp); h.L.dirty = true;
  assert.equal(prefix.nextElementSibling, sp);
  h.cs.restoreAnchor(tok, true);
  h.frames(3);
  assert.equal(h.top, 100000, "no jump by the prefix's height");
});

test("a join that absorbs a smaller range in front of the anchored node does not move the reader", () => {
  const h = rangeHarness();
  spacer(h, items(1, 5));
  h.addRow(key(6), ROW);
  const b = spacer(h, items(7, 2000));
  for (let i = 2001; i <= 2020; i++) h.addRow(key(i), ROW);
  h.L.st = h.max; h.settleAll();
  readAt(h, 60000);
  const tok = h.cs.captureAnchor();
  // convoEvictInto(e0006): it joins the front range, which joins into b.
  const a = h.entries.children[0];
  h.remove(h.entries.children[1]);
  b.wsRange.items = a.wsRange.items.concat(items(6, 6), b.wsRange.items);
  h.remove(a); sync(b);
  h.cs.restoreAnchor(tok, true);
  h.frames(3);
  assert.equal(h.top, 60000, "no jump by the absorbed range's height");
});

test("an anchored row evicted into a range that starts earlier is measured at its own key", () => {
  const h = rangeHarness();
  const a = spacer(h, items(1, 50));
  for (let i = 51; i <= 80; i++) h.addRow(key(i), ROW);
  h.L.st = h.max; h.settleAll();
  const at = 50 * ROW + 9 * ROW; // e0060 at the viewport's top edge
  readAt(h, at);
  assert.equal(h.viewportKey(), key(60));
  const tok = h.cs.captureAnchor();
  // Rows e0051..e0062 leave for the range: e0060 now resolves to it.
  for (let i = 51; i <= 62; i++) h.remove(h.rows[key(i)]);
  a.wsRange.items = a.wsRange.items.concat(items(51, 62)); sync(a);
  assert.equal(h.context.entryKeys()[key(60)], a);
  h.cs.restoreAnchor(tok, true);
  h.frames(3);
  assert.equal(h.top, at, "measured at e0060 inside the range, not at the range's first key");
});

test("pending anchor compensation survives keyed eviction into a range and restore back to a row", () => {
  const h = rangeHarness();
  for (let i = 1; i <= 80; i++) h.addRow(key(i), ROW);
  h.L.st = h.max; h.settleAll();
  const at = 59 * ROW; // e0060 at the viewport's top edge
  readAt(h, at);
  assert.equal(h.viewportKey(), key(60));
  const tok = h.cs.captureAnchor();
  h.cs.restoreAnchor(tok, false); // queue a pending compensation read
  assert(h.context.wsLayoutInstance.pending().reads > 0, "compensation is queued");
  // Evict e0051..e0062 into one keyed range spacer; e0060 resolves inside it.
  for (let i = 51; i <= 62; i++) h.remove(h.rows[key(i)]);
  const sp = spacer(h, items(51, 62), 50);
  assert.equal(h.context.entryKeys()[key(60)], sp);
  // Restore e0060 back to a keyed row between the split range halves.
  sp.wsRange.items = items(51, 59); sync(sp);
  h.addRow(key(60), ROW, 51);
  spacer(h, items(61, 62), 52);
  assert.equal(h.context.entryKeys()[key(60)], h.rows[key(60)]);
  // The layout change lands while the compensation read is still pending.
  for (let i = 0; i < 3; i++) h.addRow("old" + i, 70, i);
  h.context.wsLayoutFlush();
  assert.equal(h.top, at + 210, "the pending compensation re-found the restored key and kept it in place");
  assert.equal(h.topOf("e0060"), 0);
  h.frames(3);
  assert.equal(h.top, at + 210, "no late drift after the keyed eviction/restore");
  assert.equal(h.topOf("e0060"), 0);
  assert.equal(h.mode, "reading");
});
