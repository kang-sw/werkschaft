"use strict";
// READING never rests on the bottom: every way of ending up there without a
// scroll event that re-arms FOLLOW (a tiny upward wheel, a key that moved
// nothing, a shrink that clamped the reader onto the bottom, a scrollbar press
// whose release was never reported) used to leave the pane looking pinned while
// appended and streaming content no longer followed it.
const test = require("node:test");
const assert = require("node:assert/strict");
const { createHarness } = require("./convo-scroll-harness.cjs");

function bottom() { const h = createHarness(); h.settleAll(); assert.equal(h.mode, "follow"); return h; }
function appended(h) { h.addRow("n" + Math.random(), 90); h.stream(40); h.frame(); }

test("a 1-2px upward wheel at the bottom leaves FOLLOW only briefly: appended and streaming growth follow again", () => {
  for (const dy of [-1, -2]) {
    const h = bottom();
    h.wheel(dy);
    assert.equal(h.mode, "reading", "the intent is honoured at once");
    h.frames(3);
    assert.equal(h.mode, "reading", "inside the input quiet window the reader is left alone");
    h.settleAll();
    assert.equal(h.mode, "follow", "quiet and still at the bottom: FOLLOW again");
    appended(h);
    assert.equal(h.gap, 0, "a new entry and streaming growth are followed");
    for (let i = 0; i < 6; i++) { h.stream(33); h.frame(); assert.equal(h.gap, 0); }
  }
});

test("a continuing slow upward scroll never re-arms: each input extends the quiet window", () => {
  const h = bottom();
  for (let i = 0; i < 40; i++) { h.wheel(-1); h.frame(); appended(h); }
  assert.equal(h.mode, "reading");
  assert.equal(h.gap > 40, true, "the reader moved up and the growth below did not pull it back: " + h.gap);
  h.settleAll();
  assert.equal(h.mode, "reading", "far from the bottom the timer never re-arms");
});

test("a key with body focus that moved nothing does not strand READING at the bottom", () => {
  const h = bottom();
  h.key("ArrowUp", { tagName: "BODY" });
  assert.equal(h.mode, "reading");
  h.settleAll();
  assert.equal(h.mode, "follow");
  appended(h);
  assert.equal(h.gap, 0);
});

test("a shrink that clamps the reader onto the bottom re-arms FOLLOW once settled", () => {
  const h = createHarness(); h.settleAll();
  h.wheel(-300); h.settleAll();
  assert.equal(h.mode, "reading");
  for (let i = 19; i >= 13; i--) h.setH("e" + i, 5); // content below collapses: scrollTop clamps to the new bottom
  h.settleAll();
  assert.equal(h.gap, 0);
  assert.equal(h.mode, "follow", "at the bottom the pane follows");
  appended(h);
  assert.equal(h.gap, 0);
});

test("a scrollbar press whose pointerup was never reported ends on a button-less pointermove", () => {
  const h = bottom();
  h.pointerdown(h.convo, h.convo.clientWidth - 4);
  assert.equal(h.mode, "reading");
  h.pointermove(1); // still held: the thumb belongs to the user
  h.settleAll();
  assert.equal(h.mode, "reading", "a held thumb is never re-armed under the user's hand");
  h.stream(100); h.frame();
  assert.equal(h.gap, 100, "no pin while the thumb is held");
  h.drag(h.max);
  h.pointermove(0); // the release was swallowed by the scrollbar
  h.settleAll();
  assert.equal(h.mode, "follow");
  appended(h);
  assert.equal(h.gap, 0);
});

test("scrolling up disengages and scrolling back to the bottom re-engages, for appended and streaming content", () => {
  const h = bottom();
  appended(h); assert.equal(h.gap, 0);
  h.wheel(-400); h.settleAll();
  assert.equal(h.mode, "reading");
  const held = h.top;
  appended(h); appended(h); h.settleAll();
  assert.equal(h.mode, "reading");
  assert.equal(h.btnShown, true);
  assert.equal(h.gap > 400, true, "growth below left the reader where they were");
  assert.equal(Math.abs(h.top - held) <= 1, true);
  h.wheel(100000); h.settleAll();
  assert.equal(h.mode, "follow", "back at the bottom");
  appended(h); h.stream(120); h.frame();
  assert.equal(h.gap, 0);
  assert.equal(h.btnShown, false);
});
