"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { createHarness } = require("./convo-scroll-harness.cjs");
const { readAssetSource } = require("./asset-source.cjs");

const assetsDir = path.join(__dirname, "..", "assets");
const dashSrc = ["dashboard.js", "dashboard-layout-answers.js"].map(f => fs.readFileSync(path.join(assetsDir, f), "utf8")).join("");
const layoutCss = readAssetSource("wsdashboard", "dashboard-layout.css");
const convoCss = readAssetSource("wsdashboard", "dashboard-composer.css");
const tmplSrc = fs.readFileSync(path.join(assetsDir, "dashboard.tmpl"), "utf8");

// A reading position in the middle of the content, controller already READING.
function reading(opts) {
  const h = createHarness(opts);
  h.wheel(-300);
  h.frames(3);
  assert.equal(h.mode, "reading");
  return h;
}

test("FOLLOW pins in the ResizeObserver callback: streaming growth never shows a cut-off frame", () => {
  const h = createHarness();
  h.settleAll();
  assert.equal(h.mode, "follow");
  assert.equal(h.attr, "follow");
  for (let i = 0; i < 12; i++) {
    h.stream(37);
    h.frame();
    assert.equal(h.gap, 0, "bottom is pinned within the same frame the content grew");
  }
  assert.equal(h.mode, "follow", "own pins and their async scroll events never leave FOLLOW");
  assert.equal(h.btnShown, false);
});

test("composer growth in FOLLOW keeps the bottom pinned with zero cut-off", () => {
  const h = createHarness();
  h.settleAll();
  for (const px of [260, 210, 150, 90, 300]) {
    h.setClient(px); // qcbox/apbox grew or shrank: #convo's box changed
    h.frame();
    assert.equal(h.gap, 0, "client " + px + " keeps the last pixel visible");
  }
  assert.equal(h.mode, "follow");
});

test("an upward wheel leaves FOLLOW at once, even a slow -10px one, and the stream cannot pull it back", () => {
  const h = createHarness();
  h.settleAll();
  h.stream(40); h.frame();
  h.convo.dispatch("wheel", { deltaY: -10, target: h.convo }); // before any scroll event exists
  assert.equal(h.mode, "reading", "the intent alone is enough");
  h.drag(h.top - 10);
  const held = h.top;
  for (let i = 0; i < 10; i++) { h.stream(55); h.frame(); }
  assert.equal(h.mode, "reading");
  assert.equal(h.top, held, "growth below the reader moves nothing");
  assert.equal(h.btnShown, true, "the jump capsule is offered");
});

test("a pin queued before the wheel is cancelled by it", () => {
  const h = createHarness();
  h.settleAll();
  h.cs.queuePin(); // a swap queued its pin frame
  h.wheel(-12);
  h.stream(100);
  h.frames(3);
  assert.equal(h.mode, "reading");
  assert.equal(h.gap > 12, true, "the queued pin did not drag the reader back down");
});

test("a one-pixel wheel or a key that does not move the pane recovers after live growth", () => {
  for (const input of [h => h.wheel(-1), h => h.key("ArrowUp", { tagName: "BODY" })]) {
    const h = createHarness();
    h.settleAll();
    input(h);
    h.frame();
    assert.equal(h.mode, "reading");
    const before = h.top;
    h.stream(100);
    h.frames(2);
    assert.equal(h.top, before);
    assert(h.gap >= 100);
    assert.equal(h.btnShown, false);
    h.settleAll();
    assert.equal(h.mode, "follow");
    assert.equal(h.gap, 0);
    assert.equal(h.btnShown, false);
  }
});

test("successive one-pixel wheel moves keep reading once the reader travels past the bottom tolerance", () => {
  const h = createHarness();
  h.settleAll();
  for (let i = 0; i < 2; i++) { h.wheel(-1); h.frames(2); }
  assert.equal(h.gap, 2);
  assert.equal(h.btnShown, false);
  h.wheel(-1);
  h.frames(2);
  assert.equal(h.gap, 3);
  assert.equal(h.btnShown, true);
  const held = h.top;
  h.stream(100);
  h.settleAll();
  assert.equal(h.mode, "reading");
  assert.equal(h.top, held);
  assert.equal(h.btnShown, true);
});

test("a prepend shifts the starting offset for a pending small wheel move", () => {
  const h = createHarness();
  h.settleAll();
  h.wheel(-1);
  h.frames(2);
  const top = h.top;
  const tok = h.cs.captureAnchor();
  h.addRow("old", 70, 0);
  h.cs.restoreAnchor(tok, true);
  assert.equal(h.top, top + 70);
  h.frames(2);
  h.stream(100);
  h.frames(2);
  h.wheel(-1);
  h.frames(2);
  assert.equal(h.gap, 102);
  assert.equal(h.btnShown, false, "the prepend did not count as scrolling up");
  h.wheel(-1);
  h.settleAll();
  assert.equal(h.gap, 103);
  assert.equal(h.mode, "reading");
  assert.equal(h.btnShown, true, "the next pixel crossed the shifted threshold");
});

test("a clamp during pending reading does not count as the reader moving up", () => {
  for (const clamp of [h => h.clearStream(), h => h.setClient(h.L.client + 40)]) {
    const h = createHarness();
    h.stream(200);
    h.settleAll();
    h.wheel(-1);
    h.frame();
    const before = h.top;
    clamp(h);
    assert(h.top < before - 2);
    assert.equal(h.gap, 0);
    h.frame();
    h.stream(100);
    h.frames(2);
    assert.equal(h.mode, "reading");
    assert(h.gap > 2);
    assert.equal(h.btnShown, false);
    h.settleAll();
    assert.equal(h.mode, "follow");
    assert.equal(h.gap, 0);
  }
});

test("a viewport clamp and live growth before the same scroll event preserve pending reading", () => {
  const h = createHarness();
  h.settleAll();
  h.wheel(-1);
  h.frame();
  const before = h.top;
  h.setClient(h.L.client + 40);
  assert(h.top < before - 2);
  h.stream(100);
  h.frames(2);
  assert.equal(h.mode, "reading");
  assert.equal(h.gap, 100);
  assert.equal(h.btnShown, false);
  h.settleAll();
  assert.equal(h.mode, "follow");
  assert.equal(h.gap, 0);
});

test("release or reveal re-arms pending reading after the quiet timer has given up", () => {
  const holds = [
    [h => h.pointerdown(h.rows.e19, 40), h => h.pointerup()],
    [h => h.hide(), h => h.show()],
  ];
  for (const [hold, resume] of holds) {
    const h = createHarness();
    h.settleAll();
    h.wheel(-1);
    h.frame();
    h.stream(100);
    h.frames(2);
    hold(h);
    h.settleAll();
    assert.equal(h.L.timers.length, 0, "the quiet timer ran while the pane was held");
    assert.equal(h.mode, "reading");
    assert(h.gap > 2);
    assert.equal(h.btnShown, false);
    resume(h);
    assert.equal(h.mode, "reading", "recovery should run via the re-armed timer");
    h.settleAll();
    assert.equal(h.mode, "follow");
    assert.equal(h.gap, 0);
  }
});

test("touch drag down, ArrowUp, PageUp and Home all leave FOLLOW; typing in a field does not", () => {
  for (const key of ["ArrowUp", "PageUp", "Home"]) {
    for (const target of [null, { tagName: "BODY" }, { tagName: "HTML" }]) {
      const h = createHarness(); h.settleAll();
      h.key(key, target);
      assert.equal(h.mode, "reading", key + " " + (target ? target.tagName : "#convo"));
    }
  }
  const typing = createHarness(); typing.settleAll();
  typing.key("ArrowUp", { tagName: "TEXTAREA" });
  typing.key("PageUp", { tagName: "DIV", isContentEditable: true });
  typing.key("ArrowUp", { tagName: "DIV" }); // focus somewhere else on the page
  assert.equal(typing.mode, "follow");
  const touch = createHarness(); touch.settleAll();
  touch.convo.dispatch("touchstart", { touches: [{ clientY: 200 }] });
  touch.convo.dispatch("touchmove", { touches: [{ clientY: 230 }] });
  assert.equal(touch.mode, "reading");
});

test("a click or press inside the conversation during a stream stays in FOLLOW", () => {
  const h = createHarness();
  h.settleAll();
  h.pointerdown(h.rows.e19, 40);
  h.stream(50); h.frame();
  h.pointerup();
  h.click(h.rows.e19);
  for (let i = 0; i < 5; i++) { h.stream(30); h.frame(); }
  assert.equal(h.mode, "follow");
  assert.equal(h.gap, 0);
});

test("a scrollbar press leaves FOLLOW; released at the bottom it follows again", () => {
  const h = createHarness();
  h.settleAll();
  h.pointerdown(h.convo, h.convo.clientWidth - 4);
  assert.equal(h.mode, "reading");
  h.stream(200); h.frame();
  assert.equal(h.gap, 200, "no pin while the thumb is held");
  h.drag(h.max);
  h.pointerup();
  assert.equal(h.mode, "follow", "release at the bottom re-arms");
  h.stream(80); h.frame();
  assert.equal(h.gap, 0);
});

test("a shrink clamp's late scroll event does not unstick FOLLOW", () => {
  const h = createHarness();
  h.settleAll();
  h.stream(300); h.frame();
  h.clearStream(); // the swap that removes the live block clamps scrollTop
  h.frames(3); // the clamp's async scroll event arrives after the swap
  assert.equal(h.mode, "follow");
  assert.equal(h.gap, 0);
  // Same through a captured swap with entries replaced and shrunk.
  const tok = h.cs.captureAnchor();
  h.replaceRow("e19", 5);
  h.cs.restoreAnchor(tok);
  h.frames(3);
  assert.equal(h.mode, "follow");
  assert.equal(h.gap, 0);
});

test("the open observer queues a pin when a disclosure clamps and regrows before scroll dispatch", () => {
  const h = createHarness();
  h.stream(100);
  h.settleAll();
  const bottom = h.max;
  h.clearStream();
  h.stream(100);
  assert.equal(h.max, bottom);
  assert.equal(h.gap, 100);
  h.notifyMutation(h.live, { type: "attributes", attributeName: "class" });
  assert.equal(h.L.raf.length, 0);
  h.notifyMutation(h.live, { type: "attributes", attributeName: "open" });
  assert.equal(h.L.raf.length, 1);
  h.frame();
  assert.equal(h.mode, "follow");
  assert.equal(h.gap, 0);
  assert.equal(h.btnShown, false);
});

test("READING keeps its anchor still when a row above it changes height", () => {
  const h = reading();
  const key = h.viewportKey(), before = h.topOf(key);
  h.setH("e0", 60 + 140); // a turn summary above grew
  h.frame();
  assert.equal(h.topOf(key), before, "the row at the viewport top did not move");
  h.setH("e1", 20); // and one shrank
  h.frame();
  assert.equal(h.topOf(key), before);
  assert.equal(h.mode, "reading");
});

test("a shrink above that clamps scrollTop is the layout's move, not the reader's: the anchor still holds", () => {
  const h = createHarness();
  h.settleAll();
  h.wheel(-100); h.frames(3); // 100px above the bottom: a shrink of 900 must clamp
  assert.equal(h.mode, "reading");
  const key = h.viewportKey(), before = h.topOf(key);
  h.setH("e0", 60 + 900); h.frame();
  assert.equal(h.topOf(key), before, "expand above");
  h.setH("e0", 60); h.frame(); // content shrinks under the reader, the browser clamps first
  assert.equal(h.topOf(key), before, "collapse above, through a clamp");
  h.frames(3);
  assert.equal(h.topOf(key), before, "and after the clamp's late scroll event");
  assert.equal(h.mode, "reading");
});

test("an upward scroll with no input event (scrollbar, key with body focus) leaves FOLLOW even while the stream keeps changing layout", () => {
  const h = createHarness(); h.settleAll();
  for (let i = 0; i < 5; i++) { h.stream(12); h.frame(); } // layout changes every frame
  h.drag(h.top - 40); h.stream(12); h.frame(); // the user's move, not a clamp: the bottom did not move up
  assert.equal(h.mode, "reading");
  h.frames(10);
  assert.equal(h.mode, "reading", "the stream never pulls it back");
  assert.equal(h.gap > 20, true);
});

test("a browser-moved scrollTop while #convo's own box resizes (composer growth) is the layout's: FOLLOW stays and re-pins", () => {
  const h = createHarness(); h.settleAll();
  h.setClient(h.L.client - 120); // the composer grew
  h.drag(h.top - 17);            // and the browser nudged scrollTop with it, no input event
  h.frames(3);
  assert.equal(h.mode, "follow");
  assert.equal(h.gap, 0);
});

test("a removal-only mutation (no observed node resizes) still compensates in READING and re-pins in FOLLOW", () => {
  const h = createHarness(); h.settleAll();
  h.wheel(-200); h.frames(3);
  assert.equal(h.mode, "reading");
  const key = h.viewportKey(), before = h.topOf(key);
  const gone = h.entries.children[0];
  h.entries.children.splice(0, 1); gone.parentNode = null; // no clamp(), no layout flag: only the mutation tells
  h.notifyMutation(h.entries.parentNode, { type: "childList", removedNodes: [gone] });
  h.frames(2);
  assert.equal(h.topOf(key), before, "the reader's row did not move");
  const f = createHarness(); f.settleAll();
  f.entries.children.splice(0, 1);
  f.notifyMutation(f.entries.parentNode, { type: "childList", removedNodes: [{}] });
  f.frames(2);
  assert.equal(f.gap, 0);
  assert.equal(f.mode, "follow");
});

test("a node replaced by a same-key node (merge) keeps the reading anchor", () => {
  const h = reading();
  const key = h.viewportKey(), before = h.topOf(key);
  const tok = h.cs.captureAnchor();
  h.replaceRow("e1", 200);
  h.replaceRow(key, h.rows[key].h);
  h.cs.restoreAnchor(tok, true);
  assert.equal(h.topOf(key), before, "re-found by data-entry key after replacement");
  h.frames(3);
  assert.equal(h.topOf(key), before);
});

test("history prepended above the reader leaves what they read where it was", () => {
  const h = reading();
  const key = h.viewportKey(), before = h.topOf(key);
  const tok = h.cs.captureAnchor();
  for (let i = 0; i < 5; i++) h.addRow("old" + i, 70, i);
  h.cs.restoreAnchor(tok, true);
  assert.equal(h.topOf(key), before);
});

// A box pinned to the pane's top whatever the scroll (the history .thead, the
// zero-height .d-jump-wrap that is #convo's first child) never moves when
// history lands above the reader, so it must never be the reading anchor.
for (const [position, height] of [["sticky", 30], ["sticky", 0], ["fixed", 30], ["absolute", 30]]) {
  test(`history prepended above a ${position} ${height}px first child still holds the reader's place`, () => {
    const h = createHarness();
    h.overlay(position, height);
    h.wheel(-300);
    h.frames(3);
    assert.equal(h.mode, "reading");
    const key = h.viewportKey(), before = h.topOf(key);
    const tok = h.cs.captureAnchor();
    for (let i = 0; i < 5; i++) h.addRow("old" + i, 70, i);
    h.cs.restoreAnchor(tok, true);
    assert.equal(h.topOf(key), before);
    assert.equal(h.viewportKey(), key);
  });
}

// 261129-1735 (Safari timeline): momentum pinned #convo at scrollTop 0 (wheel
// events ran to 3.87 s, the last scroll event was at 2.84 s), then 21 history
// pages landed back to back, 18 of them with no scroll event at all: every
// restoreAnchor wrote nothing and fetchHistoryPage's nearTop() found the pane
// still under 160px each time. olderPage mirrors fetchHistoryPage: capture,
// merge 50 older rows (optionally superseding the top turn summary), restore,
// then nearTop, which chains the next page while scrollTop stays under 160.
function olderPage(h, tag, absorb) {
  const tok = h.cs.captureAnchor();
  if (absorb) h.absorbRow(absorb);
  for (let i = 0; i < 50; i++) h.addRow(tag + String(i).padStart(2, "0"), 60, i);
  h.cs.restoreAnchor(tok, true);
}
function landPages(h, tag, absorbFirst) {
  let pages = 0;
  do { olderPage(h, tag + pages + "-", pages === 0 ? absorbFirst : ""); pages++; } while (h.top < 160 && pages < 12);
  return pages;
}
function wheelToTop(h) {
  while (h.top > 0) { h.wheel(-90); h.frame(); }
  h.wheel(-90); h.frames(3); // momentum at the edge: wheel events, no scroll
  assert.equal(h.top, 0);
  assert.equal(h.mode, "reading");
}
for (const absorb of [false, true]) {
  test(`history at scrollTop 0${absorb ? " superseding the top turn summary" : ""} holds the reader's row and lands one page`, () => {
    const h = createHarness();
    h.settleAll();
    for (let cycle = 0; cycle < 3; cycle++) {
      wheelToTop(h);
      const top = h.entries.children[0].attrs["data-entry"], next = h.entries.children[1].attrs["data-entry"];
      const watch = absorb ? next : top, before = h.topOf(watch);
      const pages = landPages(h, "c" + cycle + "p", absorb ? top : "");
      assert.equal(pages, 1, `cycle ${cycle}: one page, not a chain (scrollTop ${h.top})`);
      assert.equal(h.topOf(watch), before, `cycle ${cycle}: ${watch} stayed where the reader left it`);
      assert.equal(h.top >= 50 * 60 - 60, true, `cycle ${cycle}: the prepended page went above the view: ${h.top}`);
      h.frames(5);
      assert.equal(h.topOf(watch), before, `cycle ${cycle}: no late drift`);
      assert.equal(h.mode, "reading");
    }
  });
}

test("a superseded top turn summary just below the pane's edge falls back to the next row, not the entries box", () => {
  const h = createHarness();
  h.settleAll();
  wheelToTop(h);
  h.wheel(30); h.frames(3); // the summary straddles the edge
  h.wheel(-1); h.frames(3);
  assert.equal(h.mode, "reading");
  const before = h.topOf("e1");
  assert.equal(landPages(h, "s", "e0"), 1);
  assert.equal(h.topOf("e1"), before);
});

// Whiteboard-only mode keeps every row in place but hides folded replies and
// clustered turns, so the next laid-out row can sit far below the top one.
const HIDES = ["data-wb-folded", "data-wb-clustered", "hidden", "data-turn-absorbed"];
test("whiteboard-only: a superseded top summary over 60 hidden rows falls back past them, reading none of their layout", () => {
  const h = createHarness({ rows: 90 });
  for (let i = 1; i <= 60; i++) h.hideRow("e" + i, HIDES[i % HIDES.length]);
  h.settleAll();
  for (let cycle = 0; cycle < 2; cycle++) {
    wheelToTop(h);
    const top = h.entries.children[0].attrs["data-entry"];
    const before = h.topOf("e61"), reads = h.L.hiddenReads;
    assert.equal(landPages(h, "w" + cycle + "p", top), 1, `cycle ${cycle}: one page, not a chain (scrollTop ${h.top})`);
    assert.equal(h.topOf("e61"), before, `cycle ${cycle}: the first laid-out row stayed put`);
    assert.equal(h.L.hiddenReads, reads, `cycle ${cycle}: hidden rows were skipped by attribute`);
    h.frames(5);
    assert.equal(h.topOf("e61"), before, `cycle ${cycle}: no late drift`);
  }
});

test("whiteboard-only: a cluster header at the top over 40 clustered rows, rebuilt by the page, falls back to the next row", () => {
  const h = createHarness({ rows: 70 });
  for (let i = 0; i < 40; i++) h.hideRow("e" + i, "data-wb-clustered");
  const header = h.addHeader(0, 40);
  h.settleAll();
  wheelToTop(h);
  const before = h.topOf("e40");
  const tok = h.cs.captureAnchor();
  h.remove(header); // the run grew upward: its old header goes, a new one heads the page
  for (let i = 0; i < 50; i++) h.addRow("k" + String(i).padStart(2, "0"), 60, i);
  h.addHeader(0, 40);
  h.cs.restoreAnchor(tok, true);
  assert.equal(h.topOf("e40"), before);
  assert.equal(h.top >= 50 * 60, true, `the page went above the view: ${h.top}`);
});

test("toggle stationarity: the clicked summary stays put while the block around it resizes", () => {
  const h = reading();
  const key = h.viewportKey(), s = h.summaryOf(key);
  const before = s.getBoundingClientRect().top;
  h.click(s); // capture phase, before the toggle
  h.setH("e0", 60 + 180); // the toggle re-rendered a block above
  h.frame();
  assert.equal(s.getBoundingClientRect().top, before);
  assert.equal(h.mode, "reading");
});

test("a late async scroll event from our own anchor write does not change the mode", () => {
  const h = reading();
  h.setH("e0", 300);
  h.frame();
  h.frames(3);
  assert.equal(h.mode, "reading");
  assert.equal(h.L.controllerWrites > 0, true, "the compensation was written");
});

test("an unrelated swap during READING writes nothing", () => {
  const h = reading();
  h.frames(3);
  const w = h.L.controllerWrites, top = h.top;
  for (let i = 0; i < 6; i++) {
    const tok = h.cs.captureAnchor();
    h.stream(10);
    h.cs.restoreAnchor(tok);
    h.frame();
  }
  assert.equal(h.top, top);
  assert.equal(h.L.controllerWrites, w, "no scrollTop write-back for a swap that moved nothing above");
});

for (const variant of ["flush", "frames"]) {
  test(`compensation rebases a freshly published anchor before reveal (${variant})`, () => {
    const h = reading();
    assert.equal(h.top, 600);
    const tok = h.cs.captureAnchor();
    h.cs.restoreAnchor(tok, false);
    h.addRow("older", 100, 0);
    h.convo.dispatch("scroll");
    if (variant === "flush") h.context.wsLayoutFlush(); else h.frames(3);
    assert.equal(h.top, 700, "the compensation moved the reader by the inserted row");
    h.cs.revealed();
    assert.equal(h.top, 700, "reveal does not undo the compensation");
    if (variant === "flush") { h.context.wsLayoutFlush(); h.frames(3); } else { h.frames(3); h.context.wsLayoutFlush(); }
    assert.equal(h.top, 700, "the correction stays through later flushes and frames");
    assert.equal(h.mode, "reading");
  });
}

test("JUMPING: swaps and observers write nothing until scrollend, then READING (FOLLOW at the bottom)", () => {
  const h = createHarness();
  h.settleAll();
  assert.equal(h.cs.jump(h.rows.e3), true);
  assert.equal(h.mode, "jumping");
  assert.equal(h.attr, "jumping");
  const w = h.L.controllerWrites;
  for (let i = 0; i < 3; i++) {
    const tok = h.cs.captureAnchor();
    h.stream(25); h.setH("e0", 100 + i * 10);
    h.cs.restoreAnchor(tok, true);
    h.cs.pin(); h.cs.queuePin();
    h.frame();
    assert.equal(h.mode, "jumping");
  }
  assert.equal(h.L.controllerWrites, w, "the smooth scroll is not fought");
  h.settleAll();
  assert.equal(h.mode, "reading");
  assert.equal(h.L.controllerWrites, w);
  // A jump that lands on the bottom re-arms FOLLOW.
  h.cs.jump(h.rows.e19, "end");
  h.settleAll();
  assert.equal(h.gap <= 2, true, "the jump reached the bottom");
  assert.equal(h.mode, "follow");
});

test("jump(target, { instant: true }) lands now: no smooth scroll, no JUMPING window", () => {
  const h = createHarness();
  h.settleAll();
  h.wheel(-300); h.frames(3);
  assert.equal(h.cs.jump(h.rows.e3, { instant: true }), true);
  assert.equal(h.L.smooth, null, "the browser is not asked to animate");
  assert.notEqual(h.mode, "jumping");
  assert.equal(h.attr === "jumping", false);
  const w = h.L.controllerWrites;
  h.frames(3);
  assert.equal(Math.abs(h.topOf("e3") - (h.L.client - 60) / 2) < 1, true, "e3 is centered immediately");
  const at = h.topOf("e3");
  h.L.clock += 3000; h.frames(3);
  assert.notEqual(h.mode, "follow", "the landed jump is a reading position, not a pin to the bottom");
  assert.equal(h.topOf("e3"), at, "nothing moves it after the old JUMPING window would have ended");
  assert.equal(h.L.controllerWrites, w, "no controller write follows the instant jump");
  // The same call without instant keeps the interactive smooth jump, and a
  // block string stays accepted.
  const s = createHarness(); s.settleAll();
  s.cs.jump(s.rows.e3);
  assert.equal(s.mode, "jumping");
  const b = createHarness(); b.settleAll();
  b.cs.jump(b.rows.e19, "end");
  assert.equal(b.mode, "jumping");
});

test("the companion messenger never requests smooth scrolling", () => {
  const css = fs.readFileSync(path.join(assetsDir, "dashboard-companion-messenger.css"), "utf8");
  assert.doesNotMatch(css, /scroll-behavior\s*:\s*smooth/);
  const js = fs.readFileSync(path.join(assetsDir, "dashboard-companion-messenger.js"), "utf8");
  assert.doesNotMatch(js, /behavior:\s*["']smooth["']/);
});

test("shows run the deferred #entry= jump", () => {
  const bridge = readAssetSource("wsdashboard", "dashboard-shell-bridge.js");
  assert.match(bridge, /entryJumpRunPending\(\)/);
});

test("JUMPING: the user taking over (wheel) cancels it into READING; a missing scrollend times out", () => {
  const h = createHarness();
  h.settleAll();
  h.cs.jump(h.rows.e2);
  h.frames(2);
  h.wheel(25);
  assert.equal(h.mode, "reading");
  const t = createHarness();
  t.settleAll();
  t.cs.jump(t.rows.e2);
  t.frames(1);
  t.L.smooth = null; // the browser drops it without a scrollend
  t.L.clock += 3000;
  t.frames(3);
  assert.notEqual(t.mode, "jumping");
});

test("re-reaching the bottom re-arms FOLLOW and hides the capsule: wheel, settle, drag, End, button, send", () => {
  const h = reading();
  assert.equal(h.btnShown, true);
  h.wheel(100000); // wheel down to the end
  h.frames(2);
  assert.equal(h.mode, "follow");
  assert.equal(h.btnShown, false);

  const slow = createHarness(); slow.settleAll();
  slow.wheel(-10); slow.frame();
  assert.equal(slow.mode, "reading");
  slow.wheel(10); slow.frames(2);
  assert.equal(slow.mode, "follow", "never stuck in READING at the bottom with the capsule hidden");
  assert.equal(slow.btnShown, false);

  const near = reading();
  near.drag(near.max - 20); near.frame(); // within 24px but still going up in effect
  near.wheel(14); near.frames(2);
  assert.equal(near.mode, "follow", "moving down inside the re-arm band follows");

  const end = reading();
  end.drag(end.max); end.frames(2);
  assert.equal(end.mode, "follow");

  const click = reading();
  click.btnClick();
  assert.equal(click.mode, "follow");
  assert.equal(click.gap, 0);
  assert.equal(click.btnShown, false);

  const send = reading();
  send.cs.follow();
  assert.equal(send.mode, "follow");
  assert.equal(send.gap, 0);
});

test("capsule: shown only while reading with overflow and distance, and with no redundant writes", () => {
  const h = createHarness({ rows: 3, rowH: 60 }); // no overflow
  h.settleAll();
  h.wheel(-5); h.frames(2);
  assert.equal(h.btnShown, false, "nothing to scroll: no capsule");
  const r = reading();
  assert.equal(r.btnShown, true);
  r.resetBtnWrites();
  r.cs.syncBtn(); r.cs.syncBtn(); r.frames(3);
  assert.equal(r.btnWrites, 0, "an unchanged state writes no DOM");
  const f = createHarness(); f.settleAll();
  f.L.layoutReads = 0;
  assert.equal(f.cs.following(), true);
  f.cs.syncBtn();
  assert.equal(f.L.layoutReads, 0, "following() and a FOLLOW capsule sync read no layout");
});

test("the pane being hidden and shown again re-places the reader by anchor, not by a stale pixel", () => {
  const h = reading();
  const key = h.viewportKey(), before = h.topOf(key);
  h.setH("e0", 260);
  h.cs.revealed();
  assert.equal(h.topOf(key), before);
  const f = createHarness(); f.settleAll();
  f.stream(90);
  f.cs.revealed();
  assert.equal(f.gap, 0);
});

test("place() lands an entry at a saved viewport offset and reads from there", () => {
  const h = createHarness();
  h.settleAll();
  assert.equal(h.cs.place(h.rows.e7, 12), true);
  assert.equal(h.mode, "reading");
  assert.equal(h.topOf("e7"), 12);
  h.setH("e2", 150);
  h.frame();
  assert.equal(h.topOf("e7"), 12);
});

test("the resize observer watches the boxes inside the display:contents regions and follows swaps", () => {
  assert.match(['dashboard.css', 'dashboard-status.css', 'dashboard-user-alert.css'].map(f => fs.readFileSync(path.join(assetsDir, f), 'utf8')).join(''), /\.r-entries, \.r-convlive \{ display: contents; \}/,
    "the regions have no box of their own: observing only them would never fire");
  const h = createHarness();
  const seen = h.L.observed;
  assert.equal(seen.has(h.convo) && seen.has(h.entries) && seen.has(h.live), true, "the .centries and .clive boxes are observed");
  const box2 = h.entries.parentNode.appendChild(Object.assign(Object.create(Object.getPrototypeOf(h.entries)), h.entries, { children: [], parentNode: h.entries.parentNode }));
  h.notifyMutation(h.entries.parentNode, { type: "childList" });
  assert.equal(seen.has(box2), true, "a child added by a swap is observed");
  h.entries.parentNode.children.splice(h.entries.parentNode.children.indexOf(box2), 1);
  h.notifyMutation(h.entries.parentNode, { type: "childList" });
  assert.equal(seen.has(box2), false, "a removed child is no longer observed");
});

test("#convo is out of scrollState/restoreScroll: its position has one owner", () => {
  assert.match(dashSrc, /id !== "convo" && el && !el\.wbScrollOwner/);
  assert.match(dashSrc, /var ConvoScroll = createConvoScroll\(function/);
  const restore = dashSrc.slice(dashSrc.indexOf("function restoreScroll("), dashSrc.indexOf('["wheel", "touchstart"'));
  assert.doesNotMatch(restore, /convo|stick|pinConvo/, "restoreScroll never special-cases #convo");
  assert.doesNotMatch(dashSrc, /pinConvoProgrammatic|setConvoScrollTop/);
});

test("CSS and template contract for overflow-anchor and floating bottom-center capsule", () => {
  assert.match(layoutCss, /\.dgrid\.history\s*>\s*\.convo\s*\{[^}]*overflow-anchor:\s*none;/);
  assert.match(layoutCss, /\.dgrid \.convo-shell\s*>\s*\.convo\s*\{[^}]*overflow-anchor:\s*none;/);
  assert.match(convoCss, /\.dgrid \.convo-shell\s*>\s*\.d-convo-bottom\s*\{[^}]*grid-area:\s*convo;[^}]*align-self:\s*end;[^}]*justify-self:\s*center;/);
  assert.match(convoCss, /\.dgrid \.convo-shell\s*>\s*\.d-convo-bottom\.is-shown\s*\{[^}]*cubic-bezier\(\.34,\s*1\.56,\s*\.64,\s*1\)/);
  assert.match(convoCss, /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{[^}]*\.d-convo-bottom/);
  assert.match(tmplSrc, /id="convo-bottom-btn"[^>]*aria-label="\{\{t "js\.convo\.jump\.bottom"\}\}"[^>]*title="\{\{t "js\.convo\.jump\.bottom"\}\}"/);
});

// shStart on a cached frame whose hash is unchanged: a pushed open (rail link,
// focus_session, conv.reveal) is a request and must jump even to an
// already-visited entry; Back/Forward and returns (no push) only replay.
test("shStart passes replay only for a non-push return to a cached #entry= frame", () => {
  const host = fs.readFileSync(path.join(assetsDir, "dashboard-shell-host.js"), "utf8");
  const src = host.slice(host.indexOf("function shStart("), host.indexOf("// shRid marks"));
  function run(push) {
    const calls = [];
    const cached = { loaded: true, f: { rid: "A", path: "/s/A", hash: "#entry=X" },
      el: { contentWindow: { location: {}, wsEntryJumpFromHash: (h, o) => calls.push([h, !!(o && o.replay)]) } } };
    const ctx = { rid: "B", doc: { dispatchEvent() {} },
      CustomEvent: class { constructor(type, options) { this.type = type; this.detail = options.detail; } },
      window: { WsShell: { cacheLimit: 3, pagePath: () => "/s/B" } }, location: { hash: "" },
      shFrames: [cached], shIndex: 0, shWant: null, shHistoryIndex: () => 0, shPush() {}, shShow() {} };
    require("node:vm").createContext(ctx);
    require("node:vm").runInContext(src + "\nthis.shStart = shStart;", ctx);
    ctx.shStart({ rid: "A", path: "/s/A", hash: "#entry=X" }, push);
    return calls;
  }
  assert.deepEqual(run(true), [["#entry=X", false]], "a pushed open re-jumps");
  assert.deepEqual(run(false), [["#entry=X", true]], "a history return replays");
});

// Scheduler phase regressions: passive scroll only queues a read pass, the read
// pass takes one snapshot, and writes stay in the write phase (offset first).
test("a passive scroll event queues its read pass without synchronous geometry or visibility reads", () => {
  const h = createHarness();
  h.settleAll();
  assert.equal(h.context.paneObserver, null, "the harness exercises the visible() fallback");
  let visibleCalls = 0;
  const visible = h.context.visible;
  h.context.visible = (...args) => { visibleCalls++; return visible(...args); };
  h.L.layoutReads = 0;
  h.convo.dispatch("scroll");
  assert.equal(h.L.layoutReads, 0, "the passive listener performs no synchronous layout reads");
  assert.equal(visibleCalls, 0, "the passive listener does not call the visibility fallback synchronously");
  assert.equal(h.context.wsLayoutInstance.pending().reads, 1, "one read pass is queued");
  h.context.wsLayoutFlush();
  assert.equal(h.L.layoutReads > 0, true, "geometry is read in the scheduled read pass");
  assert.equal(visibleCalls, 1, "the visibility fallback runs in the read pass");
});

test("a burst of passive scroll events coalesces into a single read-pass snapshot", () => {
  const h = createHarness();
  h.settleAll();
  let visibleCalls = 0;
  const visible = h.context.visible;
  h.context.visible = (...args) => { visibleCalls++; return visible(...args); };
  h.L.layoutReads = 0;
  for (let i = 0; i < 5; i++) h.convo.dispatch("scroll");
  assert.equal(h.context.wsLayoutInstance.pending().reads, 1, "the burst keeps one queued scroll read");
  assert.equal(h.L.layoutReads, 0);
  h.context.wsLayoutFlush();
  assert.equal(h.L.layoutReads, 3, "one snapshot reads scrollHeight, clientHeight and scrollTop once each");
  assert.equal(visibleCalls, 1, "visibility is checked once for the burst");
  assert.equal(h.context.wsLayoutInstance.pending().reads, 0);
});

test("a scroll-driven mode change writes the offset in the write phase before DOM and reads nothing after", () => {
  const h = createHarness();
  h.settleAll();
  h.wheel(-300); h.frames(3);
  assert.equal(h.mode, "reading");
  h.drag(h.max - 10);
  h.L.layoutReads = 0; h.L.writeReads = 0; h.L.writeLog.length = 0;
  h.convo.dispatch("scroll");
  assert.equal(h.L.layoutReads, 0, "dispatch reads nothing synchronously");
  assert.equal(h.L.writeLog.length, 0, "dispatch writes nothing synchronously");
  h.context.wsLayoutFlush();
  assert.equal(h.mode, "follow");
  assert.equal(h.gap, 0);
  const writes = h.L.writeLog.slice();
  const offset = writes.findIndex((w) => w.kind === "offset");
  const dom = writes.findIndex((w) => w.kind === "dom");
  assert.ok(offset >= 0, "the planned scroll offset was written");
  assert.ok(dom > offset, "the scroll offset precedes the mode and capsule DOM writes");
  assert.equal(writes.every((w) => w.phase === "write"), true, "every mutation runs in the write phase");
  assert.equal(writes.some((w) => w.kind === "dom" && w.name === "data-scroll" && w.value === "follow"), true, "the mode attribute write is present");
  assert.equal(h.L.writeReads, 0, "no geometry read runs in the write phase");
  assert.equal(h.L.layoutReads, 3, "the read pass took one geometry snapshot");
});

test("reset cancels a pending passive scroll read so it never runs against the discarded layout", () => {
  const h = createHarness();
  h.settleAll();
  h.wheel(-300); h.frames(3);
  assert.equal(h.mode, "reading");
  h.L.layoutReads = 0; h.L.controllerWrites = 0;
  h.convo.dispatch("scroll");
  assert.equal(h.context.wsLayoutInstance.pending().reads, 1);
  h.cs.reset();
  const pending = h.context.wsLayoutInstance.pending();
  assert.deepEqual([pending.reads, pending.writes, pending.postReads, pending.trailingWrites, pending.frame], [0, 0, 0, 0, false],
    "reset cancels the controller owner's queued work");
  h.context.wsLayoutFlush();
  assert.equal(h.L.layoutReads, 0, "the cancelled read never touches the discarded layout");
  assert.equal(h.L.controllerWrites, 0);
  assert.equal(h.mode, "follow");
  assert.equal(h.attr, "follow");
});

test("a scrollend queued for an older jump cannot end a newer jump", () => {
  const h = createHarness();
  h.settleAll();
  assert.equal(h.cs.jump(h.rows.e5), true);
  h.convo.dispatch("scrollend");
  assert(h.context.wsLayoutInstance.pending().reads > 0, "the old scrollend queued a jump-end read");
  assert.equal(h.cs.jump(h.rows.e14), true);
  const newer = h.L.smooth.to;
  h.context.wsLayoutFlush();
  assert.equal(h.mode, "jumping", "the stale scrollend read must not end the newer jump");
  assert.equal(h.L.smooth.to, newer, "the newer smooth scroll target stays active");
  h.settleAll();
  assert.equal(Math.abs(h.topOf("e14") - (h.L.client - 60) / 2) < 1, true, "the newer jump landed on e14");
});

test("a jump fallback canceled or already queued for an earlier jump cannot end a later jump after reset", () => {
  const h = createHarness();
  h.settleAll();
  assert.equal(h.cs.jump(h.rows.e5), true);
  let beforeLanding = null, guard = 0;
  while (h.L.smooth !== null && guard++ < 60) { beforeLanding = h.L.timers.slice(); h.frame(); }
  assert.equal(h.L.smooth, null, "jump A landed");
  assert.equal(h.mode, "reading", "native scrollend and its scheduler flush ended jump A");
  assert.equal(beforeLanding.length, 1, "jump A had one pending idle fallback before landing");
  const staleFallback = beforeLanding[0].fn, staleAt = beforeLanding[0].at;
  assert.equal(h.L.timers.length, 0, "landing canceled jump A's owned fallback timer");
  h.cs.reset();
  assert.equal(h.mode, "follow");
  assert.equal(h.cs.jump(h.rows.e14), true);
  assert.equal(h.mode, "jumping");
  const bTarget = h.L.smooth.to;
  let steps = 0;
  while (h.L.clock < staleAt && steps++ < 60) h.frame();
  assert.ok(h.L.clock >= staleAt, "advanced through jump A's old fallback deadline");
  assert.equal(h.mode, "jumping", "jump A's old deadline does not end jump B");
  assert.deepEqual(h.L.smooth, { to: bTarget }, "jump B's smooth target stays active");
  staleFallback();
  h.context.wsLayoutFlush();
  assert.equal(h.mode, "jumping", "an already-queued jump A fallback callback is fenced by its arm");
  assert.deepEqual(h.L.smooth, { to: bTarget }, "jump B's smooth target survives the stale callback");
  let settle = 0;
  while (h.L.smooth !== null && settle++ < 60) h.frame();
  h.context.wsLayoutFlush();
  assert.equal(h.L.smooth, null, "jump B completed");
  assert.equal(h.mode, "reading", "jump B's own completion ended its jump");
  assert.equal(Math.abs(h.topOf("e14") - (h.L.client - 60) / 2) < 1, true, "jump B landed on e14");
});

test("scrollTop reads are counted as geometry and counted in the write phase", () => {
  const h = createHarness();
  h.settleAll();
  h.L.layoutReads = 0; h.L.writeReads = 0;
  assert.equal(h.top, h.L.st, "harness top observation reads the raw state");
  assert.equal(h.L.layoutReads, 0, "test observations through h.top are uncounted");
  assert.equal(h.convo.scrollTop, h.L.st);
  assert.equal(h.L.layoutReads, 1, "a production scrollTop read counts as one layout read");
  assert.equal(h.L.writeReads, 0, "a read outside the write phase is not a write-phase read");
  h.L.layoutReads = 0; h.L.writeReads = 0;
  h.context.wsWritePhase(() => { void h.convo.scrollTop; });
  h.context.wsLayoutFlush();
  assert.equal(h.L.layoutReads, 1);
  assert.equal(h.L.writeReads, 1, "scrollTop inside wsWritePhase increments writeReads");
});

test("a phased boot pin and a queued pin do not collide and leave the next phased pin working", () => {
  const h = createHarness();
  h.settleAll();
  h.cs.pinPhased();
  h.cs.queuePin();
  assert.equal(h.context.wsLayoutInstance.pending().reads, 1, "queuePin skips while the phased pin is pending");
  h.context.wsLayoutFlush();
  assert.equal(h.gap, 0);
  assert.equal(h.context.wsLayoutInstance.pending().reads, 0);
  h.stream(50);
  h.cs.pinPhased();
  h.context.wsLayoutFlush();
  assert.equal(h.gap, 0, "the phased pin still writes after the earlier collision");
  assert.equal(h.context.wsLayoutInstance.pending().reads, 0);
});
