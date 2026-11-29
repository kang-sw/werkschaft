"use strict";

// The running turn's fold is transient: never stored in openState or a draft
// (every live turn shares data-key="turn-live"), kept open across live
// refreshes while the reader wants it, folded when a finished
// whiteboard_update leaves nothing running, and folded again when the turn
// hands off into #r-entries. A completed turn's fold is the reader's choice.

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { callLi, harness, flush, bundle, liveRegionHtml, completedTurn } = require("./conv-live-harness.cjs");

const WB = "mcp__ws__whiteboard_update";
const liveOf = (h) => h.convlive.querySelector("details.d-turn-live");
const draftSrc = fs.readFileSync(path.join(__dirname, "..", "assets", "dashboard-drafts.js"), "utf8");
const navSrc = fs.readFileSync(path.join(__dirname, "..", "assets", "dashboard-conv-navigation.js"), "utf8");
const draftApi =vm.runInNewContext(
  draftSrc.slice(draftSrc.indexOf("  function draftOpenKeep(k)"), draftSrc.indexOf("  function readDraft()")) +
  ";({ draftOpenKeep, draftOpenOut, draftOpenIn })"
);

test("k:turn-live is never persisted and a stale one never opens a new live turn", () => {
  const h = harness({});
  h.swapLive(liveRegionHtml("r1", [callLi("a")]));
  liveOf(h).open = true;
  assert.equal("k:turn-live" in h.openState, false, "opening the live turn does not write openState");
  liveOf(h).open = false;
  assert.equal("k:turn-live" in h.openState, false, "closing it does not either");

  // A session polluted before the fix: the stale key must not expand new turns.
  const stale = harness({});
  stale.openState["k:turn-live"] = true;
  stale.swapLive(liveRegionHtml("r1", [callLi("a")]));
  assert.equal(liveOf(stale).open, false, "stale k:turn-live does not auto-expand a new live turn");
  stale.swapLive(liveRegionHtml("r2", [callLi("a"), callLi("b")]));
  assert.equal(liveOf(stale).open, false);
});

test("draft open state drops k:turn-live on save and on load, keeping the other keys", () => {
  const out = draftApi.draftOpenOut({ "k:turn-live": true, "k:turn-007": true, "k:doc:a": true, "k:doc:b": false, "k:history:x": true });
  assert.deepEqual(Object.keys(out).sort(), ["k:doc:a", "k:turn-007"]);

  const state = { "k:turn-live": true, "k:kept": false };
  draftApi.draftOpenIn(state, { "k:turn-live": true, "k:turn-007": true, "k:kept": true, "k:panel:p1": true, "k:history:x": true }, (k) => k === "k:panel:p1");
  assert.equal("k:turn-live" in state, false, "a stale live key in memory is purged");
  assert.equal(state["k:turn-007"], true, "a completed turn's saved fold is restored");
  assert.equal(state["k:kept"], false, "a fold made by hand outranks the draft");
  assert.equal("k:panel:p1" in state, false, "a hand-folded panel stays folded");
  assert.equal("k:history:x" in state, false);

  const purged = { "k:turn-live": true };
  draftApi.draftOpenIn(purged, {}, () => false);
  assert.deepEqual(purged, {}, "the purge needs no saved open map");
});

test("a live turn the reader opened stays open across refreshes without touching openState", () => {
  const h = harness({});
  h.swapLive(liveRegionHtml("r1", [callLi("a")]));
  liveOf(h).open = true;
  for (let i = 2; i <= 5; i++) {
    h.swapLive(liveRegionHtml("r" + i, [callLi("a"), callLi("b" + i)]));
    assert.equal(liveOf(h).open, true, "refresh " + i);
    assert.equal(liveOf(h).querySelector("[data-conv-turn-summary]").getAttribute("aria-expanded"), "true");
  }
  assert.equal("k:turn-live" in h.openState, false);
  // Never opened: the next live turn is closed.
  h.swapLive(`<div class="conv clive" data-phase="idle"></div>`);
  h.swapLive(liveRegionHtml("r1", [callLi("z")]));
  assert.equal(liveOf(h).open, false, "a fresh live turn starts folded");
});

test("a finished whiteboard_update folds the live turn once, unless a tool is executing", () => {
  const h = harness({});
  h.swapLive(liveRegionHtml("r1", [callLi("a")]));
  liveOf(h).open = true;

  // Ordinary calls finishing do not fold it.
  h.swapLive(liveRegionHtml("r2", [callLi("a"), callLi("b")], "tool"));
  assert.equal(liveOf(h).open, true);

  // The whiteboard call finished while a parallel sibling still executes
  // (data-phase="tool"): the fold waits, across several refreshes.
  h.swapLive(liveRegionHtml("r3", [callLi("a"), callLi("w", { tool: WB })], "tool"));
  assert.equal(liveOf(h).open, true, "deferred while a tool executes");
  h.swapLive(liveRegionHtml("r4", [callLi("a"), callLi("w", { tool: WB }), callLi("c")], "tool"));
  assert.equal(liveOf(h).open, true, "still deferred");

  // The phase leaves "tool": folds once, without writing openState.
  h.swapLive(liveRegionHtml("r5", [callLi("a"), callLi("w", { tool: WB }), callLi("c")], "thinking"));
  assert.equal(liveOf(h).open, false, "folded once no tool executes");
  assert.equal(liveOf(h).querySelector("[data-conv-turn-summary]").getAttribute("aria-expanded"), "false");
  assert.equal("k:turn-live" in h.openState, false);
  assert.equal(Object.keys(h.openState).some((k) => k.startsWith("k:turn-")), false, "no turn key is stored");

  // The reader reopens it: later refreshes leave it open, even in the tool
  // phase and after it (that call is answered).
  liveOf(h).open = true;
  h.swapLive(liveRegionHtml("r6", [callLi("a"), callLi("w", { tool: WB }), callLi("c"), callLi("d")], "tool"));
  assert.equal(liveOf(h).open, true, "a reopened live turn is not folded again for the same call");
  h.swapLive(liveRegionHtml("r6b", [callLi("a"), callLi("w", { tool: WB }), callLi("c"), callLi("d")], "replying"));
  assert.equal(liveOf(h).open, true, "nor once the phase leaves tool");

  // A second whiteboard_update folds it again.
  h.swapLive(liveRegionHtml("r7", [callLi("a"), callLi("w", { tool: WB }), callLi("c"), callLi("w2", { tool: "mcp__ws__whiteboard.update" })]));
  assert.equal(liveOf(h).open, false, "a new finished whiteboard_update folds again");
});

test("a finished call without duration or tokens never holds the fold back", () => {
  const h = harness({});
  h.swapLive(liveRegionHtml("r1", [callLi("a")]));
  liveOf(h).open = true;
  // A denied or aborted sibling in the batch renders neither .au-dur nor .au-tok text.
  const bare = { dur: "", tok: "" };
  h.swapLive(liveRegionHtml("r2", [callLi("x", { ...bare, fail: true }), callLi("w", { tool: WB }), callLi("y", bare)], "replying"));
  assert.equal(liveOf(h).open, false, "empty-duration siblings do not suppress the fold");
  liveOf(h).open = true;
  h.swapLive(liveRegionHtml("r3", [callLi("x", { ...bare, fail: true }), callLi("w", { tool: WB }), callLi("y", bare), callLi("w2", { tool: WB })]));
  assert.equal(liveOf(h).open, false, "and the next whiteboard_update still folds");
});

test("a reader-reopened live turn stays open across a history reset", () => {
  const h = harness({});
  h.swapLive(liveRegionHtml("r1", [callLi("a"), callLi("w", { tool: WB })]));
  assert.equal(liveOf(h).open, false, "the finished whiteboard_update folded it");
  liveOf(h).open = true; // the reader reopens
  // The production histReset (entry eviction, a gap, a re-render).
  const histReset = vm.runInNewContext(
    navSrc.slice(navSrc.indexOf("  var histBefore = null"), navSrc.indexOf("  function fetchHistoryPage(")) + ";histReset",
    { liveCallStore: h.api.liveCallStore, emitAuditEvent() {}, Object }
  );
  histReset();
  h.swapLive(liveRegionHtml("r2", [callLi("a"), callLi("w", { tool: WB })]));
  assert.equal(liveOf(h).open, true, "the answered call is not collapsed again");
});

test("the live turn folds on handoff in both delivery orders while the inner preview is grafted", async () => {
  // Order A: the completed turn lands while r-convlive still holds the live turn.
  const hA = harness({ c1: bundle("c1", { result: false }) });
  hA.swapLive(liveRegionHtml("r1", [callLi("c1")], "tool"));
  liveOf(hA).open = true;
  const callA = hA.convlive.querySelector('details[data-key="call-c1"]');
  callA.open = true;
  await flush();
  hA.merge(`<span hidden data-entry="002" data-turn-live-absorbed="1"></span>`);
  hA.sandbox.convoSwapping = 1;
  hA.merge(completedTurn("002", "done", [callLi("c1")]));
  hA.sandbox.convoSwapping = 0;
  const doneA = hA.box.querySelector('details[data-entry="002"]');
  assert.equal(doneA.open, false);
  assert.equal(doneA.querySelector('details[data-key="call-c1"]'), callA, "preview call grafted");
  assert.equal(callA.open, true);
  assert.equal(Object.keys(hA.openState).some((k) => k.startsWith("k:turn-")), false);

  // Order B: r-convlive clears first, the completed turn arrives later.
  const hB = harness({ c9: bundle("c9") });
  hB.swapLive(liveRegionHtml("r1", [callLi("c9")], "tool"));
  liveOf(hB).open = true;
  const callB = hB.convlive.querySelector('details[data-key="call-c9"]');
  callB.open = true;
  await flush();
  hB.swapLive(`<div class="conv clive" data-phase="idle"></div>`);
  hB.sandbox.convoSwapping = 1;
  hB.merge(completedTurn("005", "done", [callLi("c9")]));
  hB.sandbox.convoSwapping = 0;
  const doneB = hB.box.querySelector('details[data-entry="005"]');
  assert.equal(doneB.open, false);
  assert.equal(doneB.querySelector('details[data-key="call-c9"]'), callB);
  assert.equal(callB.open, true);
  assert.equal(Object.keys(hB.openState).some((k) => k.startsWith("k:turn-")), false);

  // Further revisions of the completed turn keep it folded.
  hB.merge(completedTurn("005", "done2", [callLi("c9")]));
  assert.equal(hB.box.querySelector('details[data-entry="005"]').open, false);
});

test("a completed turn the reader opens stays open across updates and a reload", () => {
  const h = harness({});
  h.merge(completedTurn("003", "r1", [callLi("a")]));
  const first = h.box.querySelector('details[data-entry="003"]');
  assert.equal(first.open, false);
  first.open = true; // the reader's click
  assert.equal(h.openState["k:turn-003"], true, "a deliberate open of a completed turn is stored");

  h.merge(completedTurn("003", "r2", [callLi("a"), callLi("b")]));
  const second = h.box.querySelector('details[data-entry="003"]');
  assert.notEqual(second, first);
  assert.equal(second.open, true, "kept across a data-turn-rev update");

  // Closing it by hand is remembered too.
  const saved = Object.assign({}, h.openState);
  second.open = false;
  assert.equal(h.openState["k:turn-003"], false);
  h.merge(completedTurn("003", "r3", [callLi("a")]));
  assert.equal(h.box.querySelector('details[data-entry="003"]').open, false);

  // Reload: a new page rebuilds the entry from server markup and gets the
  // saved fold back through its restored openState.
  const page = harness({});
  Object.assign(page.openState, saved);
  page.merge(completedTurn("003", "r2", [callLi("a"), callLi("b")]));
  assert.equal(page.box.querySelector('details[data-entry="003"]').open, true, "restored after a reload");
});
