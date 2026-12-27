"use strict";

// Whiteboard-only mode client: capability gating, persistence, the send flag,
// hold gestures, revision/SSE reconciliation, and teardown. Runs the real
// hold-confirm.js, generated session controls bundle, and
// dashboard-whiteboard-only.js against the shared fake DOM/VM fixture.

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { createSessionHarness, loadClassic, makeResponse, makeEvent } = require("./session-controls-fixture.cjs");
const { readAssetSource } = require("./asset-source.cjs");

const assets = path.join(__dirname, "..", "assets");
const src = fs.readFileSync(path.join(assets, "dashboard-whiteboard-only.js"), "utf8");
const delivery = readAssetSource("wsdashboard", "dashboard-composer-delivery.js");

const boardPosts = (h) => h.fetchCalls.filter((c) => c.method === "POST" && /\/whiteboard-only$/.test(c.url));

function pendingBoardPost() {
  const pending = [];
  return {
    pending,
    boardPost(call) {
      return new Promise((resolve) => pending.push({ call, resolve }));
    },
    async settle(h, data, status = 200) {
      const item = pending.shift();
      assert.ok(item, "a pending whiteboard-only POST must exist");
      item.resolve(makeResponse(status, data));
      await h.flush();
      return item;
    },
  };
}

async function openRow(h, key = "whiteboardOnly") {
  if (!h.panel()) await h.openPanel();
  const panel = h.panel();
  assert.ok(panel, "session controls panel must open");
  const row = h.row(key, panel);
  assert.ok(row, key + " row must render");
  return row;
}

async function holdBoard(h, key = "whiteboardOnly") {
  const row = await openRow(h, key);
  const before = boardPosts(h).length;
  const ms = h.wbOnlyOn() ? 1500 : 500;
  h.pointer(row, "pointerdown");
  assert.equal(row.getAttribute("data-hold-state"), "holding");
  const timer = h.timers.find((t) => t.ms === ms);
  assert.ok(timer, ms + "ms hold timer must be armed");
  h.timers.splice(h.timers.indexOf(timer), 1);
  timer.fn();
  assert.equal(row.getAttribute("data-hold-state"), "ready");
  assert.equal(boardPosts(h).length, before, "readiness alone never toggles");
  h.dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
  row.click();
  await h.flush();
  assert.equal(boardPosts(h).length, before + 1, "release and trailing click toggle once");
  return row;
}

function keyDown(el, key, extra = {}) {
  el.dispatchEvent(makeEvent("keydown", Object.assign({
    key, ctrlKey: false, metaKey: false, altKey: false, repeat: false,
  }, extra)));
}

test("whiteboard-first preserves all chronological rows without clones or observers", () => {
  const h = createSessionHarness({ serverOn: false, serverRev: 1 });
  const first = h.dom.document.createElement("div");
  const last = h.dom.document.createElement("div");
  first.className = "msg"; last.className = "msg";
  h.convlive.appendChild(first); h.convlive.appendChild(last);
  const before = h.convlive.children.slice();
  assert.equal(h.wbOnlyOn(), false);
  assert.deepEqual(h.convlive.children, before);
  assert.equal(first.hidden, false); assert.equal(last.hidden, false);
  assert.doesNotMatch(src, /MutationObserver|cloneNode|entriesBox|wbFoldSync|wbMergeSync|wbClusterSync/);
  assert.doesNotMatch(src, /data-wb-folded/);
});

test("a session without a trigger is OFF despite stored posture", () => {
  const h = createSessionHarness({ trigger: false, stored: "on", serverOn: false, serverRev: 1 });
  assert.equal(h.wbOnlyOn(), false);
  assert.equal(h.wbControls, null);
  assert.equal(h.sandbox.root.hasAttribute("data-wb-only"), false);
  assert.equal(h.trigger.listenerCount(), 0);
});

test("the send path never sets whiteboard_first; only an explicit toggle changes the mode", () => {
  assert.doesNotMatch(delivery, /whiteboard_first/);
  assert.doesNotMatch(readAssetSource("wsdashboard", "dashboard-composer-send.js"), /whiteboard_first/);
});

test("init prefers server data-wbonly over localStorage and aligns storage", () => {
  const on = createSessionHarness({ serverOn: true, serverRev: 1, stored: null });
  assert.equal(on.wbOnlyOn(), true);
  assert.equal(on.trigger.getAttribute("data-wbonly"), "1");
  assert.equal(on.sandbox.root.hasAttribute("data-wb-only"), true);
  assert.equal(on.store.get("ws.dashboard.whiteboardFirst.r1"), "on");

  const off = createSessionHarness({ serverOn: false, serverRev: 1, stored: "on" });
  assert.equal(off.wbOnlyOn(), false);
  assert.equal(off.trigger.getAttribute("data-wbonly"), "0");
  assert.equal(off.sandbox.root.hasAttribute("data-wb-only"), false);
  assert.equal(off.store.has("ws.dashboard.whiteboardFirst.r1"), false);
});

test("a confirmed hold on whiteboardOnly posts whiteboard-only and reverts with warning on error", async () => {
  const deferred = pendingBoardPost();
  const h = createSessionHarness({ serverOn: false, serverRev: 0, boardPost: deferred.boardPost });

  await holdBoard(h);
  assert.equal(h.wbOnlyOn(), true);
  assert.equal(h.store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.deepEqual(boardPosts(h).map((p) => p.body), [{ whiteboard_only: true }]);
  assert.equal(deferred.pending.length, 1);

  await deferred.settle(h, "conversation closed", 500);
  assert.equal(h.wbOnlyOn(), false, "error reverts UI");
  assert.equal(h.store.has("ws.dashboard.whiteboardFirst.r1"), false, "error reverts storage");
  assert.equal(h.trigger.getAttribute("data-wbonly"), "0");
  assert.deepEqual(h.warnings, ["conversation closed"]);
  assert.equal(h.row("whiteboardOnly").getAttribute("aria-checked"), "false");

  // Rapid flip (held ON + held OFF): first fails late after second succeeds; second wins.
  await holdBoard(h);
  await holdBoard(h);
  assert.equal(boardPosts(h).length, 3);
  assert.deepEqual(boardPosts(h).slice(1).map((p) => p.body), [{ whiteboard_only: true }, { whiteboard_only: false }]);
  await deferred.settle(h, "stale failure", 500);
  assert.equal(h.wbOnlyOn(), false, "superseded request error must not revert or warn");
  assert.equal(h.warnings.length, 1);
  await deferred.settle(h, { whiteboard_only: false });
  assert.equal(h.wbOnlyOn(), false);

  // Rapid flip when BOTH requests fail: the latest failure warns once and reverts
  // to the last server-confirmed state (false).
  await holdBoard(h);
  await holdBoard(h);
  await deferred.settle(h, "conversation closed", 500);
  assert.equal(h.wbOnlyOn(), false);
  assert.equal(h.warnings.length, 1, "stale failure stays silent");
  await deferred.settle(h, "conversation closed", 500);
  assert.equal(h.wbOnlyOn(), false, "double failure must revert to server-confirmed false");
  assert.equal(h.store.has("ws.dashboard.whiteboardFirst.r1"), false);
  assert.deepEqual(h.warnings, ["conversation closed", "conversation closed"]);

  // Rapid flip when first succeeds (true) and second fails: reverts to true.
  await holdBoard(h);
  await holdBoard(h);
  await deferred.settle(h, { whiteboard_only: true });
  await deferred.settle(h, "conversation closed", 500);
  assert.equal(h.wbOnlyOn(), true, "second failure after first success reverts to confirmed true");
  assert.equal(h.store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.equal(h.warnings.length, 3);
});

test("OFF is a 1.5s hold: an early release posts nothing and a plain click while ON is swallowed", async () => {
  const h = createSessionHarness({ serverOn: false, serverRev: 1 });
  let row = await openRow(h);
  await holdBoard(h); // ON, the post settles synchronously
  assert.equal(h.wbOnlyOn(), true);
  assert.equal(boardPosts(h).length, 1);

  row = await openRow(h);
  h.pointer(row, "pointerdown");
  assert.equal(row.getAttribute("data-hold-state"), "holding");
  const offTimer = h.timers.find((t) => t.ms === 1500);
  assert.ok(offTimer, "OFF direction arms a 1.5s hold");
  h.dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
  await h.flush();
  assert.deepEqual(h.dom.window.vibrations, []);
  assert.equal(h.dom.body.querySelector(".d-hold-reject-badge"), null);
  assert.equal(row.classList.contains("d-hold-rejected"), false);
  assert.equal(h.wbOnlyOn(), true, "early release leaves the mode ON");
  assert.equal(boardPosts(h).length, 1, "an aborted hold posts nothing");
  assert.equal(row.getAttribute("data-hold-state"), null, "the aborted hold clears its visuals");

  // A plain click while ON is swallowed by the controller: only the hold turns OFF.
  row.click();
  await h.flush();
  assert.equal(boardPosts(h).length, 1, "a plain click while ON posts nothing");
  assert.equal(h.wbOnlyOn(), true);

  await holdBoard(h);
  assert.equal(h.wbOnlyOn(), false);
  assert.equal(boardPosts(h).length, 2);
  assert.equal(boardPosts(h)[1].body.whiteboard_only, false);
});

test("a mid-hold SSE flip to OFF guards the completed hold from re-enabling", async () => {
  const h = createSessionHarness({ serverOn: true, serverRev: 1 });
  const row = await openRow(h);
  h.pointer(row, "pointerdown"); // the reader is holding to turn OFF
  assert.equal(row.getAttribute("data-hold-state"), "holding");
  h.clive.setAttribute("data-wbonly", "0");
  h.clive.setAttribute("data-wbonly-rev", "2");
  h.wbSyncFromServer(); // another tab flips OFF mid-hold
  assert.equal(h.wbOnlyOn(), false, "the SSE flip applies under the pointer");
  h.dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
  row.click(); // browser click belonging to the canceled gesture
  await h.flush();
  assert.equal(h.wbOnlyOn(), false, "the completed hold must not flip a synced OFF back to ON");
  assert.equal(boardPosts(h).length, 0, "a gesture the sync already settled posts nothing");
  assert.equal(row.getAttribute("aria-checked"), "false");
  row.click();
  await h.flush();
  assert.equal(boardPosts(h).length, 0);
  await holdBoard(h);
  assert.equal(boardPosts(h).length, 1, "a fresh hold turns ON");
  assert.equal(boardPosts(h)[0].body.whiteboard_only, true);
});

test("trigger label and panel row always explain the next action", async () => {
  const h = createSessionHarness({ serverOn: false, serverRev: 1 });
  const offTitle = "js.controls.trigger · js.controls.whiteboard js.dc.off";
  const onTitle = "js.controls.trigger · js.controls.whiteboard js.dc.on";
  assert.equal(h.trigger.hasAttribute("title"), false);
  assert.equal(h.trigger.getAttribute("aria-label"), offTitle);
  let row = await openRow(h);
  assert.equal(row.hasAttribute("title"), false);
  assert.equal(row.parentNode.querySelector(".d-sc-hint").textContent, "js.wbonly.on.title");
  await holdBoard(h);
  assert.equal(h.trigger.getAttribute("aria-label"), onTitle);
  row = await openRow(h);
  assert.equal(row.hasAttribute("title"), false);
  assert.equal(row.parentNode.querySelector(".d-sc-hint").textContent, "js.wbonly.off.title");
  await holdBoard(h);
  assert.equal(h.trigger.getAttribute("aria-label"), offTitle);
});

test("Space starts a keyboard hold, an early keyup cancels, and Escape cancels a ready hold", async () => {
  const h = createSessionHarness({ serverOn: true, serverRev: 1 });
  const row = await openRow(h);
  // Space down starts the hold; an early Space up cancels it.
  keyDown(row, " ");
  assert.equal(row.getAttribute("data-hold-state"), "holding");
  h.dom.fireWindow("keyup", { key: " " });
  await h.flush();
  assert.equal(h.wbOnlyOn(), true, "early keyup must not toggle");
  assert.equal(boardPosts(h).length, 0);

  // Space down, ready, Space up confirms the OFF.
  keyDown(row, " ");
  const timer = h.timers.find((t) => t.ms === 1500);
  assert.ok(timer);
  h.timers.splice(h.timers.indexOf(timer), 1);
  timer.fn();
  assert.equal(row.getAttribute("data-hold-state"), "ready");
  h.dom.fireWindow("keyup", { key: " " });
  await h.flush();
  assert.equal(h.wbOnlyOn(), false);
  assert.equal(boardPosts(h).length, 1);
  assert.equal(boardPosts(h)[0].body.whiteboard_only, false);

  // Escape cancels a ready hold.
  await holdBoard(h); // back ON
  assert.equal(h.wbOnlyOn(), true);
  const onPosts = boardPosts(h).length;
  const onRow = await openRow(h);
  keyDown(onRow, " ");
  const onTimer = h.timers.find((t) => t.ms === 1500);
  assert.ok(onTimer);
  h.timers.splice(h.timers.indexOf(onTimer), 1);
  onTimer.fn();
  h.dom.fireWindow("keydown", { key: "Escape" });
  await h.flush();
  assert.equal(onRow.getAttribute("data-hold-state"), null);
  assert.equal(h.wbOnlyOn(), true, "Escape must not toggle");
  assert.equal(boardPosts(h).length, onPosts, "Escape must not post");
});

test("without WsHoldConfirm both directions fail closed for clicks and keyboard activation", async () => {
  for (const on of [false, true]) {
    const h = createSessionHarness({ serverOn: on, serverRev: 1, hold: false });
    const before = h.dom.storageWrites.length;
    assert.equal(h.dom.window.WsHoldConfirm, undefined);
    const row = await openRow(h);
    assert.equal(row.disabled, true, "board row is disabled without the hold controller");
    row.click();
    for (const key of ["Enter", " "]) {
      keyDown(row, key);
      h.dom.fireWindow("keyup", { key });
      row.click();
    }
    await h.flush();
    assert.equal(h.wbOnlyOn(), on);
    assert.equal(h.dom.storageWrites.length, before);
    assert.equal(boardPosts(h).length, 0);
  }
});

test("a server flip and flip-back, including one coalesced revision, retires a ready gesture in either direction", async () => {
  for (const on of [false, true]) {
    for (const coalesced of [false, true]) {
      const h = createSessionHarness({ serverOn: on, serverRev: 1 });
      const row = await openRow(h);
      h.pointer(row, "pointerdown");
      const ms = on ? 1500 : 500;
      const timer = h.timers.find((t) => t.ms === ms);
      assert.ok(timer);
      h.timers.splice(h.timers.indexOf(timer), 1);
      timer.fn();
      for (const rev of coalesced ? [3] : [2, 3]) {
        h.clive.setAttribute("data-wbonly", (rev === 3 ? on : !on) ? "1" : "0");
        h.clive.setAttribute("data-wbonly-rev", String(rev));
        h.wbSyncFromServer();
      }
      assert.equal(row.getAttribute("data-hold-state"), null);
      h.dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
      row.click();
      await h.flush();
      assert.equal(h.wbOnlyOn(), on);
      assert.equal(boardPosts(h).length, 0);
      assert.deepEqual(h.dom.window.vibrations, []);
    }
  }
});

test("newer SSE invalidates an ON hold even while optimistic OFF defers reconciliation", async () => {
  const deferred = pendingBoardPost();
  const h = createSessionHarness({ serverOn: true, serverRev: 10, boardPost: deferred.boardPost });
  await holdBoard(h);
  assert.equal(h.wbOnlyOn(), false);
  const row = await openRow(h);
  h.pointer(row, "pointerdown");
  assert.equal(row.getAttribute("data-hold-state"), "holding");
  h.clive.setAttribute("data-wbonly-rev", "12");
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), false);
  assert.equal(row.getAttribute("data-hold-state"), null);
  h.dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
  row.click();
  await h.flush();
  assert.equal(boardPosts(h).length, 1);
  assert.deepEqual(h.dom.window.vibrations, []);
  await deferred.settle(h, { whiteboard_only: false, whiteboard_only_rev: 11 });
  assert.equal(h.wbOnlyOn(), true);
});

test("session reset and boot retire feedback, ready holds and late POST callbacks", async () => {
  const h = createSessionHarness({ serverOn: false, serverRev: 1 });
  const baseline = h.listenerSnapshot();
  const row = await openRow(h);
  h.pointer(row, "pointerdown");
  h.dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
  await h.flush();
  assert.ok(h.dom.body.querySelector(".d-hold-reject-badge"), "early release shows feedback");
  assert.equal(h.panel() !== null, true);
  h.reset();
  assert.equal(h.dom.body.querySelector(".d-hold-reject-badge"), null);
  assert.equal(h.panel(), null);
  assert.equal(h.trigger.listenerCount(), 0);
  assert.equal(h.dom.document.listenerCount(), baseline.document);
  assert.equal(h.dom.window.listenerCount(), baseline.window);
  assert.equal(h.timers.length, 0);

  h.boot();
  const bootedRow = await openRow(h);
  h.pointer(bootedRow, "pointerdown");
  const timer = h.timers.find((t) => t.ms === 500);
  assert.ok(timer);
  h.timers.splice(h.timers.indexOf(timer), 1);
  timer.fn();
  assert.equal(bootedRow.getAttribute("data-hold-state"), "ready");
  h.boot();
  h.dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
  bootedRow.click();
  await h.flush();
  assert.equal(boardPosts(h).length, 0);

  // Late POST callback from a destroyed session must not mutate state/storage.
  const deferred = pendingBoardPost();
  const late = createSessionHarness({ serverOn: false, serverRev: 1, boardPost: deferred.boardPost });
  await holdBoard(late);
  assert.equal(late.wbOnlyOn(), true);
  assert.equal(deferred.pending.length, 1);
  late.reset();
  late.boot();
  await deferred.settle(late, { whiteboard_only: true, whiteboard_only_rev: 2 });
  assert.equal(late.wbOnlyOn(), false);
  assert.equal(late.store.size, 0);
});

test("wbSyncFromServer syncs idle changes, skips in-flight toggles, and ignores stale or unchanged ticks", async () => {
  const deferred = pendingBoardPost();
  const h = createSessionHarness({ serverOn: false, serverRev: 0, boardPost: deferred.boardPost });
  h.clive.removeAttribute("data-wbonly-rev");
  const triggerBefore = h.trigger.getAttribute("data-wbonly");
  const titleBefore = h.trigger.getAttribute("aria-label");

  // Unchanged server tick is write-free.
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), false);
  assert.equal(h.trigger.getAttribute("data-wbonly"), triggerBefore);
  assert.equal(h.trigger.getAttribute("aria-label"), titleBefore);

  // Another tab toggles ON -> SSE updates data-wbonly to 1 -> syncs.
  h.clive.setAttribute("data-wbonly", "1");
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), true);
  assert.equal(h.store.get("ws.dashboard.whiteboardFirst.r1"), "on");

  // While a local toggle OFF is in-flight, SSE carrying old 1 is skipped.
  await holdBoard(h);
  assert.equal(h.wbOnlyOn(), false);
  h.clive.setAttribute("data-wbonly", "1");
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), false, "in-flight toggle must not be clobbered by SSE");

  // Request completes OFF; an immediate stale SSE tick with 1 (already seen) is ignored,
  // then the real 0 tick arrives and updates wbLastServer without reverting.
  await deferred.settle(h, { whiteboard_only: false });
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), false, "unchanged stale server attribute must not flicker");
  h.clive.setAttribute("data-wbonly", "0");
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), false);
  assert.equal(h.warnings.length, 0);
});

test("monotonic data-wbonly-rev syncs coalesced multi-tab flips and ignores stale pre-POST SSE frames", async () => {
  const deferred = pendingBoardPost();
  const h = createSessionHarness({ serverOn: false, serverRev: 100, boardPost: deferred.boardPost });
  const row = await openRow(h);

  // (a) Tab A toggles ON -> POST succeeds (rev 101) -> Tab B flips OFF (rev 102)
  // before Tab A ever sees data-wbonly="1" -> Tab A receives data-wbonly="0"
  // with newer rev 102 and syncs cleanly to OFF.
  await holdBoard(h);
  assert.equal(h.wbOnlyOn(), true);
  await deferred.settle(h, { whiteboard_only: true, whiteboard_only_rev: 101 });
  assert.equal(h.wbOnlyOn(), true);
  assert.equal(h.store.get("ws.dashboard.whiteboardFirst.r1"), "on");

  // (b) Stale pre-POST SSE frame (rev 100, value 0) arriving after POST must be
  // ignored with zero DOM writes and must NOT revert Tab A.
  const snapshot = () => ({
    trigger: h.trigger.getAttribute("data-wbonly"),
    title: h.trigger.getAttribute("aria-label"),
    label: h.trigger.getAttribute("aria-label"),
    root: h.sandbox.root.hasAttribute("data-wb-only"),
    row: row.getAttribute("aria-checked"),
    rowHint: row.parentNode.querySelector(".d-sc-hint").textContent,
  });
  const beforeStale = snapshot();
  h.clive.setAttribute("data-wbonly", "0");
  h.clive.setAttribute("data-wbonly-rev", "100");
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), true, "stale pre-POST SSE rev must not revert Tab A");
  assert.deepEqual(snapshot(), beforeStale, "stale SSE tick must be write-free");

  // Same-rev SSE echo (rev 101, value 1) is also write-free.
  h.clive.setAttribute("data-wbonly", "1");
  h.clive.setAttribute("data-wbonly-rev", "101");
  h.wbSyncFromServer();
  assert.deepEqual(snapshot(), beforeStale, "same-rev SSE echo must be write-free");

  // Coalesced Tab B flip OFF (rev 102, value 0) has rev > 101 -> syncs Tab A OFF.
  h.clive.setAttribute("data-wbonly", "0");
  h.clive.setAttribute("data-wbonly-rev", "102");
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), false, "newer rev from Tab B must sync Tab A OFF");
  assert.equal(h.store.has("ws.dashboard.whiteboardFirst.r1"), false);
  assert.equal(h.warnings.length, 0);
});

test("monotonic rev handles in-flight SSE racing ahead of POST and rapid flip rollback", async () => {
  const deferred = pendingBoardPost();
  const h = createSessionHarness({ serverOn: false, serverRev: 200, boardPost: deferred.boardPost });

  // Tab A holds ON (POST 1 in flight -> server rev 201), Tab B flips OFF (rev 202),
  // and SSE rev 202 arrives BEFORE POST 1's response (rev 201).
  await holdBoard(h);
  assert.equal(h.wbOnlyOn(), true);
  h.clive.setAttribute("data-wbonly", "0");
  h.clive.setAttribute("data-wbonly-rev", "202");
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), true, "in-flight toggle waits for POST settlement");
  await deferred.settle(h, { whiteboard_only: true, whiteboard_only_rev: 201 });
  assert.equal(h.wbOnlyOn(), false, "POST settles to newer SSE rev 202 (OFF)");
  assert.equal(h.store.has("ws.dashboard.whiteboardFirst.r1"), false);

  // Rapid ON-then-held-OFF with revs: first succeeds (rev 203, true), second fails -> reverts to true.
  await holdBoard(h);
  await holdBoard(h);
  await deferred.settle(h, { whiteboard_only: true, whiteboard_only_rev: 203 });
  await deferred.settle(h, "persist error", 500);
  assert.equal(h.wbOnlyOn(), true, "second failure reverts to rev-203 confirmed true");
  assert.equal(h.store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.deepEqual(h.warnings, ["persist error"]);

  // Rapid held-OFF-then-held-ON executed out of order on server: once drained,
  // the UI reconciles to the highest server revision (ON).
  await holdBoard(h); // OFF intent
  await holdBoard(h); // ON intent
  const firstDone = deferred.pending.shift();
  const secondDone = deferred.pending.shift();
  secondDone.resolve(makeResponse(200, { whiteboard_only: false, whiteboard_only_rev: 204 }));
  await h.flush();
  assert.equal(h.wbOnlyOn(), false);
  firstDone.resolve(makeResponse(200, { whiteboard_only: true, whiteboard_only_rev: 205 }));
  await h.flush();
  assert.equal(h.wbOnlyOn(), true, "drained out-of-order responses settle to highest server rev");
  assert.equal(h.store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.deepEqual(h.warnings, ["persist error"]);
});

test("early ON release warns without changing mode or storage, then a full hold toggles exactly once", async () => {
  for (const key of [null, "Enter", " "]) {
    const h = createSessionHarness({ serverOn: false, serverRev: 1 });
    const row = await openRow(h);
    const before = h.dom.storageWrites.length;
    const down = () => {
      if (key) keyDown(row, key);
      else h.pointer(row, "pointerdown");
    };
    const up = () => {
      if (key) h.dom.fireWindow("keyup", { key });
      else h.dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
    };
    row.click();
    await h.flush();
    assert.equal(row.getAttribute("data-hold-state"), null);
    down();
    assert.equal(row.getAttribute("data-hold-state"), "holding");
    up();
    await h.flush();
    assert.equal(h.wbOnlyOn(), false);
    assert.equal(h.dom.storageWrites.length, before);
    assert.equal(boardPosts(h).length, 0);
    assert.equal(row.classList.contains("d-hold-rejected"), true);
    const badge = h.dom.body.querySelector(".d-hold-reject-badge");
    assert.ok(badge, "early release feedback badge is shown");
    assert.equal(badge.textContent, "js.wbonly.on.reject");
    assert.deepEqual(h.dom.window.vibrations, [40]);

    down();
    assert.equal(h.dom.body.querySelector(".d-hold-reject-badge"), null, "new press clears feedback");
    const timer = h.timers.find((t) => t.ms === 500);
    assert.ok(timer);
    h.timers.splice(h.timers.indexOf(timer), 1);
    timer.fn();
    if (key) keyDown(row, key, { repeat: true });
    assert.equal(row.getAttribute("data-hold-state"), "ready");
    assert.equal(boardPosts(h).length, 0);
    assert.equal(h.dom.storageWrites.length, before);
    up();
    if (!key) row.click();
    await h.flush();
    assert.deepEqual(boardPosts(h).map((p) => p.body.whiteboard_only), [true]);
    assert.equal(h.wbOnlyOn(), true);
    assert.equal(h.store.get("ws.dashboard.whiteboardFirst.r1"), "on");
    await holdBoard(h);
    assert.deepEqual(boardPosts(h).map((p) => p.body.whiteboard_only), [true, false]);
  }
});

test("hidden, Escape, outside click, and pagehide close the panel without listener or hold leaks", async () => {
  const h = createSessionHarness({ serverOn: false, serverRev: 1 });
  const baseline = h.listenerSnapshot();
  const row = await openRow(h);
  assert.equal(h.trigger.getAttribute("aria-expanded"), "true");
  assert.ok(h.trigger.getAttribute("aria-controls"));
  assert.ok(h.dom.document.listenerCount() > baseline.document);
  assert.ok(h.dom.window.listenerCount() > baseline.window);

  // Escape closes and removes every popover-scoped listener.
  h.dom.fireDocument("keydown", { key: "Escape" });
  await h.flush();
  assert.equal(h.panel(), null);
  assert.equal(h.trigger.getAttribute("aria-expanded"), "false");
  assert.equal(h.trigger.getAttribute("aria-controls"), null);
  assert.equal(h.dom.document.listenerCount(), baseline.document);
  assert.equal(h.dom.window.listenerCount(), baseline.window);
  assert.equal(h.trigger.listenerCount(), baseline.trigger);

  // Outside pointerdown closes without restoring focus.
  await h.openPanel();
  assert.ok(h.panel());
  h.dom.fireDocument("pointerdown", { target: h.dom.body });
  await h.flush();
  assert.equal(h.panel(), null);
  assert.equal(h.dom.document.listenerCount(), baseline.document);
  assert.equal(h.dom.window.listenerCount(), baseline.window);

  // Closing while a hold is armed cancels its timer; a detached row click posts nothing.
  const armed = await openRow(h);
  h.pointer(armed, "pointerdown");
  assert.ok(h.timers.some((t) => t.ms === 500));
  h.setHidden(true);
  await h.flush();
  assert.equal(h.panel(), null);
  assert.equal(h.timers.some((t) => t.ms === 500), false, "closing clears the hold timer");
  assert.equal(h.dom.document.listenerCount(), baseline.document);
  h.dom.fireWindow("pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
  armed.click();
  await h.flush();
  assert.equal(boardPosts(h).length, 0);
  h.setHidden(false);

  // Closed-panel delivery still reads the shared owner state and syncs SSE.
  await openRow(h);
  await holdBoard(h);
  assert.equal(h.wbOnlyOn(), true);
  h.dom.fireDocument("keydown", { key: "Escape" });
  await h.flush();
  assert.equal(h.panel(), null);
  assert.equal(h.wbOnlyOn(), true, "closing the panel keeps whiteboard-first ON");
  assert.doesNotMatch(delivery, /whiteboard_first/);
  h.clive.setAttribute("data-wbonly", "0");
  h.clive.setAttribute("data-wbonly-rev", "3");
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), false, "closed-panel SSE delivery updates the owner");
  assert.equal(h.trigger.getAttribute("data-wbonly"), "0");

  // pagehide destroys controls; persisted pageshow re-boots them and refreshes.
  h.pagehide();
  await h.flush();
  assert.equal(h.trigger.listenerCount(), 0);
  assert.equal(h.panel(), null);
  assert.equal(h.dom.document.listenerCount(), baseline.document);
  assert.equal(h.dom.window.listenerCount(), baseline.window);
  const fetchesBefore = h.fetchCalls.length;
  h.pageshow(true);
  await h.flush();
  assert.equal(h.trigger.listenerCount(), 1);
  assert.ok(h.fetchCalls.slice(fetchesBefore).some((c) => c.method === "GET" && c.url === "/agents/r1"));
  await openRow(h);
  assert.equal(h.dom.document.listenerCount(), baseline.document + 3);
});

test("session frame defers composer binding to the shell owner installed before parent DOMContentLoaded", async () => {
  const id = "r1";
  const parent = createSessionHarness({ id, controls: false, serverOn: true, serverRev: 6 });
  parent.dom.root.setAttribute("data-mode", "shell");
  parent.dom.document.readyState = "loading";
  const parentReady = parent.dom.document.listenerCount("DOMContentLoaded");
  const frame = createSessionHarness({ id, parent: parent.dom.window, serverOn: false, serverRev: 5 });

  assert.equal(parent.dom.document.listenerCount("DOMContentLoaded"), parentReady + 1);
  assert.equal(frame.wbControls, null, "composer waits for the shell owner");
  assert.equal(frame.trigger.hidden, true, "trigger stays hidden while binding is deferred");
  assert.equal(frame.wbOnlyOn(), false);
  assert.equal(frame.trigger.listenerCount(), 0);

  // SSE and delivery keep working through the fallback while the shell loads.
  frame.clive.setAttribute("data-wbonly", "1");
  frame.clive.setAttribute("data-wbonly-rev", "6");
  frame.clive.setAttribute("data-pre-router", "1");
  frame.clive.setAttribute("data-pre-router-rev", "7");
  frame.wbSyncFromServer();
  assert.equal(frame.wbOnlyOn(), true, "SSE updates the deferred fallback");
  assert.equal(frame.dom.root.hasAttribute("data-wb-only"), true);
  assert.equal(frame.sandbox.wbFallback.preRouter.on, true);
  assert.equal(frame.sandbox.wbFallback.preRouter.rev, 7,
    "SSE merges pre-router state into the deferred fallback");
  frame.lead.st.whiteboard_only = true;
  frame.lead.st.whiteboard_only_rev = 6;

  loadClassic(parent.sandbox, path.join(assets, "generated", "session-controls-classic.mjs"));
  assert.equal(typeof parent.sandbox.window.WsSessionControls.ownerFor, "function");
  parent.dom.document.readyState = "interactive";
  parent.dom.fireDocument("DOMContentLoaded");
  await frame.flush();
  await parent.flush();

  assert.equal(parent.dom.document.listenerCount("DOMContentLoaded"), parentReady, "ready listener is removed");
  assert.notEqual(frame.wbControls, null);
  assert.equal(frame.trigger.hidden, false);
  assert.equal(frame.wbControls.on(), true);
  assert.equal(frame.trigger.getAttribute("data-wbonly"), "1");
  assert.equal(frame.dom.root.hasAttribute("data-wb-only"), true);
  assert.equal(frame.wbOnlyOn(), true);

  const parentOwner = parent.sandbox.window.WsSessionControls.ownerFor(id);
  assert.equal(frame.sandbox.window.WsSessionControls.ownerFor(id), parentOwner,
    "frame resolves to the one shell owner without a frame-local registry");
  const railHost = parent.dom.document.createElement("div");
  parent.dom.body.appendChild(railHost);
  const railHooks = {
    id, tr: parent.tr, refresh() {}, saved() {}, warn() {}, blocked() { return false; },
    needsHold() { return false; }, markHold() {}, hidden() { return false; },
  };
  const railControl = parent.sandbox.window.WsSessionControls.rail(railHooks, railHost, () => {}, () => {});
  railControl.sync({ ...parent.agent });
  await parent.flush();
  const railRow = railHost.querySelector('[data-control="whiteboardOnly"]');
  assert.ok(railRow);
  assert.equal(railRow.getAttribute("aria-checked"), "true");
  await parent.hold(railRow, 1500);
  await frame.flush();
  assert.equal(railRow.getAttribute("aria-checked"), "false");
  assert.equal(frame.wbOnlyOn(), false, "rail toggle propagates to the frame composer");
  assert.equal(frame.trigger.getAttribute("data-wbonly"), "0");
  assert.equal(frame.dom.root.hasAttribute("data-wb-only"), false);

  assert.equal(frame.trigger.listenerCount(), 1);
  frame.reset();
  assert.equal(frame.wbControls, null);
  assert.equal(frame.trigger.listenerCount(), 0);
  assert.equal(parent.sandbox.window.WsSessionControls.ownerFor(id), parentOwner,
    "rail still holds the shell owner after the frame resets");
  railControl.destroy();
  assert.notEqual(parent.sandbox.window.WsSessionControls.ownerFor(id), parentOwner,
    "last unsubscribe releases the shell owner");
  assert.equal(frame.sandbox.window.WsSessionControls.ownerFor(id), parent.sandbox.window.WsSessionControls.ownerFor(id));
  assert.equal(parent.dom.document.listenerCount("DOMContentLoaded"), parentReady);
  assert.equal(railHost.children.length, 0);
});

test("reset and pagehide cancel the deferred shell wait and later boot binds once the shell is ready", async () => {
  const id = "r1";
  const parent = createSessionHarness({ id, controls: false, serverOn: false, serverRev: 1 });
  parent.dom.root.setAttribute("data-mode", "shell");
  parent.dom.document.readyState = "loading";
  const frame = createSessionHarness({ id, parent: parent.dom.window, serverOn: false, serverRev: 1 });
  assert.equal(parent.dom.document.listenerCount("DOMContentLoaded"), 1);
  assert.equal(frame.wbControls, null);

  frame.reset();
  assert.equal(parent.dom.document.listenerCount("DOMContentLoaded"), 0);
  assert.equal(frame.wbOnlyOn(), false);
  assert.equal(frame.wbControls, null);

  frame.boot();
  assert.equal(parent.dom.document.listenerCount("DOMContentLoaded"), 1, "boot re-arms while the shell is still loading");
  assert.equal(frame.wbControls, null);
  frame.pagehide();
  assert.equal(parent.dom.document.listenerCount("DOMContentLoaded"), 0);

  loadClassic(parent.sandbox, path.join(assets, "generated", "session-controls-classic.mjs"));
  parent.dom.document.readyState = "interactive";
  parent.dom.fireDocument("DOMContentLoaded");
  await frame.flush();
  assert.equal(frame.wbControls, null, "cancelled wait never binds late");
  assert.equal(frame.trigger.listenerCount(), 0);

  frame.pageshow(true);
  await frame.flush();
  assert.notEqual(frame.wbControls, null, "persisted pageshow binds to the ready shell owner");
  assert.equal(frame.trigger.hidden, false);
  assert.equal(parent.dom.document.listenerCount("DOMContentLoaded"), 0);
  frame.reset();
});

test("cross-origin parent never defers and keeps the frame owner", () => {
  const blocked = {};
  Object.defineProperty(blocked, "document", { get() { throw new Error("cross-origin"); } });
  const frame = createSessionHarness({ serverOn: false, serverRev: 1, parent: blocked });
  assert.notEqual(frame.wbControls, null, "cross-origin embed binds immediately");
  assert.equal(frame.trigger.hidden, false);
  const owner = frame.sandbox.window.WsSessionControls.ownerFor("r1");
  assert.equal(frame.sandbox.window.WsSessionControls.ownerFor("r1"), owner);
  frame.reset();
  assert.notEqual(frame.sandbox.window.WsSessionControls.ownerFor("r1"), owner);
});

// A reset/boot (or frame swap) rebuilds the binding from page markup that only
// carries a rev-0 fallback. The last confirmed versioned state must survive.
function stripPageState(h) {
  h.clive.removeAttribute("data-wbonly");
  h.clive.removeAttribute("data-wbonly-rev");
  h.clive.removeAttribute("data-pre-router");
  h.clive.removeAttribute("data-pre-router-rev");
  h.trigger.setAttribute("data-wbonly", "0");
  h.trigger.removeAttribute("data-pre-router-rev");
  h.localStorage.removeItem("ws.dashboard.whiteboardFirst." + h.sandbox.rid);
  h.lead.st = { ...h.lead.st, whiteboard_only: false, whiteboard_only_rev: 0 };
}

async function seedPreRouter(h, on, rev) {
  h.reset();
  h.clive.setAttribute("data-pre-router", on ? "1" : "0");
  h.clive.setAttribute("data-pre-router-rev", String(rev));
  h.trigger.setAttribute("data-pre-router", on ? "1" : "0");
  h.boot();
  await h.flush();
}

test("reset then boot with only a rev-0 page fallback keeps the confirmed state and pre-router", async () => {
  const h = createSessionHarness({ serverOn: true, serverRev: 5 });
  await seedPreRouter(h, true, 3);
  const before = h.wbControls.info();
  assert.deepEqual([before.on, before.rev, before.preRouter.on, before.preRouter.rev], [true, 5, true, 3]);
  assert.equal(h.dom.root.hasAttribute("data-wb-only"), true);

  h.reset();
  assert.equal(h.wbControls, null);
  assert.equal(h.wbOnlyOn(), true, "the null window after reset keeps the snapshot");
  assert.equal(h.dom.root.hasAttribute("data-wb-only"), true, "no stale-OFF flicker");

  stripPageState(h);
  h.boot();
  await h.flush();
  assert.notEqual(h.wbControls, null);
  assert.equal(h.wbOnlyOn(), true);
  assert.equal(h.dom.root.hasAttribute("data-wb-only"), true);
  const after = h.wbControls.info();
  assert.ok(after.rev >= 5);
  assert.deepEqual([after.on, after.preRouter.on, after.preRouter.rev], [true, true, 3], "pre-router unchanged");

  // A server snapshot newer than the restored revision still applies.
  h.clive.setAttribute("data-wbonly", "0");
  h.clive.setAttribute("data-wbonly-rev", "6");
  h.wbSyncFromServer();
  assert.equal(h.wbOnlyOn(), false);
  assert.equal(h.wbControls.info().rev, 6);
  assert.equal(h.dom.root.hasAttribute("data-wb-only"), false);
  assert.equal(h.wbControls.info().preRouter.rev, 3);
  h.reset();
});

test("a deferred rebind after reset keeps the confirmed state through the shell wait", async () => {
  const id = "r1";
  const parent = createSessionHarness({ id, controls: false, serverOn: true, serverRev: 5 });
  parent.dom.root.setAttribute("data-mode", "shell");
  parent.dom.document.readyState = "loading";
  const frame = createSessionHarness({ id, parent: parent.dom.window, serverOn: true, serverRev: 5 });
  assert.equal(frame.wbControls, null, "initial bind is deferred");
  assert.equal(frame.wbOnlyOn(), true);

  frame.reset();
  assert.equal(frame.wbOnlyOn(), true, "null window keeps the snapshot");
  stripPageState(frame);
  frame.boot();
  assert.equal(frame.wbControls, null, "still waiting for the shell");
  assert.equal(parent.dom.document.listenerCount("DOMContentLoaded"), 1);
  assert.equal(frame.wbOnlyOn(), true, "deferred fallback carries the snapshot");
  assert.equal(frame.dom.root.hasAttribute("data-wb-only"), true);

  loadClassic(parent.sandbox, path.join(assets, "generated", "session-controls-classic.mjs"));
  parent.dom.document.readyState = "interactive";
  parent.dom.fireDocument("DOMContentLoaded");
  await frame.flush();
  await parent.flush();
  assert.notEqual(frame.wbControls, null);
  assert.equal(frame.wbOnlyOn(), true);
  assert.ok(frame.wbControls.info().rev >= 5);
  assert.equal(frame.dom.root.hasAttribute("data-wb-only"), true);

  frame.clive.setAttribute("data-wbonly", "0");
  frame.clive.setAttribute("data-wbonly-rev", "6");
  frame.wbSyncFromServer();
  assert.equal(frame.wbOnlyOn(), false);
  assert.equal(frame.dom.root.hasAttribute("data-wb-only"), false);
  frame.reset();
});

test("a snapshot for one session never applies to another", async () => {
  const h = createSessionHarness({ id: "r1", serverOn: true, serverRev: 5 });
  assert.equal(h.wbOnlyOn(), true);
  h.reset();
  assert.equal(h.wbOnlyOn(), true);

  // bindSession moves rid before the boot hooks run.
  h.sandbox.rid = "r2";
  assert.equal(h.wbOnlyOn(), false, "the null window of another session reads OFF");
  stripPageState(h);
  h.boot();
  await h.flush();
  assert.equal(h.wbOnlyOn(), false);
  assert.equal(h.dom.root.hasAttribute("data-wb-only"), false, "ON never leaks into the new session");
  assert.equal(h.wbControls.info().rev, 0);
  h.reset();
});
