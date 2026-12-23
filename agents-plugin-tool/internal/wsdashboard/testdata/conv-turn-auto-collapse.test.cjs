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
const { readAssetSource } = require("./asset-source.cjs");
const { callLi, harness, flush, bundle, liveRegionHtml, completedTurn } = require("./conv-live-harness.cjs");

const WB = "mcp__ws__whiteboard_update";
const liveOf = (h) => h.convlive.querySelector("details.d-turn-live");
const draftSrc = readAssetSource("wsdashboard", "dashboard-drafts.js");
const navSrc = fs.readFileSync(path.join(__dirname, "..", "assets", "dashboard-conv-navigation.js"), "utf8");
const draftApi =vm.runInNewContext(
  draftSrc.slice(draftSrc.indexOf("  function draftOpenKeep(k)"), draftSrc.indexOf("  function readDraft()")) +
  ";({ draftOpenKeep, draftOpenOut, draftOpenIn })"
);

test("the live gap has no outer disclosure or fold persistence", () => {
  const h = harness({}); h.openState["k:turn-live"] = true;
  h.swapLive(liveRegionHtml("r1", [callLi("a")]));
  assert.equal(h.convlive.querySelector("details[data-conv-turn]"), null);
  assert.equal(h.convlive.querySelectorAll("div.au-tools").length, 1);
  assert.equal(h.convlive.querySelector("details.au-call-details").open, false);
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

test("whiteboard updates never collapse another call preview", async () => {
  const h = harness({ a: bundle("a") });
  h.swapLive(liveRegionHtml("1", [callLi("a")]));
  const call = h.convlive.querySelector("details.au-call-details"); call.open = true;
  await flush();
  h.swapLive(liveRegionHtml("2", [callLi("a"), callLi("wb", { tool: WB })]));
  assert.equal(h.convlive.querySelector("details.au-call-details"), call);
  assert.equal(call.open, true);
  assert.equal(h.convlive.querySelector("details[data-conv-turn]"), null);
});
