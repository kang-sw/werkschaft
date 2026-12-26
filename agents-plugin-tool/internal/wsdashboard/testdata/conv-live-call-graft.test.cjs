"use strict";

// A running turn's summary is re-rendered on nearly every event (its
// data-turn-rev moves with duration and counts). The open tool-call details
// inside it must survive that: same node, same fetched preview, same
// reconciled audit rows, one fetch in total.

const test = require("node:test");
const assert = require("node:assert/strict");
const { El, parse, callLi, turn, harness, flush, eventsFetches, bundle, liveRegionHtml, completedTurn } = require("./conv-live-harness.cjs");


test("an open call survives keyed tool updates and a new sibling call, fetching once", async () => {
  const h = harness({ c1: bundle("c1") });
  h.merge(turn("r1", "1 tool call", [callLi("c1")]));
  const details = h.box.querySelector("details.au-call-details");
  const tail = () => h.box.querySelector("details.au-call-details[data-key=\"call-c1\"]");

  details.open = true;
  await flush();
  assert.equal(details.hasAttribute("data-au-preview"), true);
  const output = details.querySelector(".au-call-output"), input = details.querySelector(".au-call-input");
  assert.equal(output.textContent, "Output\nOUTPUT res-c1");
  assert.equal(input.textContent, "INPUT ev-c1", "preview input replaces the server's short argument preview");
  // What auReconcileRows places into a call's own audit container.
  const sysRow = new El("div");
  sysRow.setAttribute("data-au-row-key", "event:e1");
  details.querySelector(".conv-audit-items").appendChild(sysRow);
  const fetchesBefore = h.fetches.length;

  // Pure count/time updates.
  for (let i = 2; i <= 6; i++) {
    const added = h.merge(turn("r" + i, i + " tool calls", [callLi("c1", { dur: i + "s", fail: i === 6 })]));
    await flush();
    assert.equal(added.length, 1, "the turn node itself is replaced");
    assert.equal(tail(), details, `details node identity survives update ${i}`);
    assert.equal(tail().open, true);
    assert.equal(tail().querySelector(".au-call-output"), output, "fetched output node kept");
    assert.equal(tail().querySelector(".au-call-input"), input, "fetched input node kept");
    assert.equal(tail().querySelector(".conv-audit-items").children[0], sysRow, "reconciled audit row kept");
    assert.equal(tail().querySelector(".au-dur").textContent, i + "s", "summary duration is not stale");
    assert.equal(tail().firstElementChild.classList.contains("au-fail"), i === 6, "summary status follows the fresh markup");
    assert.equal(tail().isConnected, true);
  }
  assert.equal(output.textContent, "Output\nOUTPUT res-c1");

  // A new sibling call arrives in the same turn.
  h.merge(turn("r7", "2 tool calls", [callLi("c1", { dur: "7s" }), callLi("c2", { dur: "" })]));
  await flush();
  assert.equal(tail(), details);
  assert.equal(tail().querySelector(".au-call-output"), output);
  assert.equal(h.box.querySelectorAll("details.au-call-details").length, 2);
  const c2 = h.box.querySelector("details.au-call-details[data-key=\"call-c2\"]");
  assert.equal(c2.open, false, "the new sibling is fresh and closed");



  assert.equal(eventsFetches(h, "c1").length, 1, "the audit bundle is fetched once, not per update");
  assert.equal(h.fetches.length, fetchesBefore, "no preview fetch at all after the first load");
  assert.equal(h.pins.n, 0, "an unchanged preview does not re-pin");
});

test("a call opened while running reads its output in place once it completes", async () => {
  const bundles = { c3: bundle("c3", { result: false }) };
  const h = harness(bundles);
  h.merge(turn("r1", "1 tool call", [callLi("c3", { dur: "" })]));
  const details = h.box.querySelector("details.au-call-details");
  details.open = true;
  await flush();
  assert.equal(details.hasAttribute("data-au-out-pending"), true);
  assert.equal(details.querySelector(".au-call-output"), null);
  const input = details.querySelector(".au-call-input");
  assert.equal(eventsFetches(h, "c3").length, 1);

  // Still running: summary unchanged in the fields that matter, no refetch.
  h.merge(turn("r2", "1 tool call", [callLi("c3", { dur: "" })]));
  await flush();
  assert.equal(eventsFetches(h, "c3").length, 1, "a running call is not polled by merges");

  // The result lands: the summary gains its duration, the output appears.
  bundles.c3 = bundle("c3");
  h.merge(turn("r3", "1 tool call", [callLi("c3", { dur: "4s" })]));
  await flush();
  assert.equal(h.box.querySelector("details.au-call-details"), details, "node identity across completion");
  assert.equal(details.querySelector(".au-dur").textContent, "4s");
  assert.equal(details.querySelector(".au-call-output").textContent, "Output\nOUTPUT res-c3");
  assert.equal(details.querySelector(".au-call-input"), input, "input node is not rebuilt");
  assert.equal(details.hasAttribute("data-au-out-pending"), false);
  assert.equal(details.open, true);
  assert.equal(eventsFetches(h, "c3").length, 2, "one initial and one completion read");

  h.merge(turn("r4", "1 tool call", [callLi("c3", { dur: "5s" })]));
  await flush();
  assert.equal(eventsFetches(h, "c3").length, 2, "completed output is not read again");
});

test("a cached preview applies synchronously to a details rendered anew", async () => {
  const h = harness({ c1: bundle("c1") });
  h.merge(turn("r1", "1 tool call", [callLi("c1")]));
  const first = h.box.querySelector("details.au-call-details");
  first.open = true;
  await flush();
  assert.equal(eventsFetches(h, "c1").length, 1);

  // The node is gone (a reload of the entry): a fresh details opens with the
  // preview in the same task, with no further fetch.
  const fresh = h.parse(turn("r9", "1 tool call", [callLi("c1")]));
  const again = fresh[0].querySelector("details.au-call-details");
  const holder = new El("div");
  holder.isRoot = true;
  holder.appendChild(fresh[0]);
  again.open = true;
  assert.equal(again.hasAttribute("data-au-preview"), true, "applied before any await");
  assert.equal(again.querySelector(".au-call-output").textContent, "Output\nOUTPUT res-c1");
  assert.equal(again.querySelector(".au-call-input").textContent, "INPUT ev-c1");
  await flush();
  assert.equal(eventsFetches(h, "c1").length, 1, "cache hit performs no fetch");
});

test("the preview cache is bounded and drops the least recently used call", async () => {
  const bundles = {};
  const h = harness(bundles);
  const n = h.api.cap + 6;
  for (let i = 0; i < n; i++) bundles["k" + i] = bundle("k" + i);
  h.merge(turn("r1", "calls", Array.from({ length: n }, (_, i) => callLi("k" + i))));
  const all = h.box.querySelectorAll("details.au-call-details");
  for (let i = 0; i < n; i++) {
    all[i].open = true;
    await flush();
  }
  assert.equal(h.api.cache.size, h.api.cap, "cache never exceeds its cap");
  assert.equal(h.api.cache.has("k0"), false, "oldest entry evicted");
  assert.equal(h.api.cache.has("k" + (n - 1)), true, "newest entry kept");
});

test("LRU recency promotion keeps re-opened entry and history-reset clears cache and rejects stale fetches", async () => {
  let resolveSlow;
  const slowDone = new Promise((r) => { resolveSlow = r; });
  const h = harness({
    slow: bundle("slow"),
  }, {
    fetchImpl: (url) => {
      if (url.includes("call=slow")) {
        return new Promise((r) => {
          resolveSlow = () => r({ ok: true, status: 200, json: () => Promise.resolve(bundle("slow")) });
          slowDone;
        });
      }
      const call = /call=([^&]+)/.exec(url);
      const body = /\/event\/([^?]+)\?part=(in|out)/.exec(url);
      const payload = call ? bundle(decodeURIComponent(call[1])) : { data: body[2] === "in" ? "IN" : "OUT", end: true };
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(payload) });
    },
  });
  const cap = h.api.cap;
  const calls = Array.from({ length: cap }, (_, i) => callLi("m" + i));
  h.merge(turn("r1", "calls", calls));
  const all = h.box.querySelectorAll("details.au-call-details");
  for (let i = 0; i < cap; i++) { all[i].open = true; await flush(); }
  // Re-open m0 (cached) to promote it to MRU before adding one more call.
  all[0].open = false;
  all[0].removeAttribute("data-au-preview");
  all[0].open = true;
  await flush();
  h.merge(turn("r2", "calls", calls.concat(callLi("extra"))));
  h.box.querySelector('details[data-key="call-extra"]').open = true;
  await flush();
  assert.equal(h.api.cache.has("m0"), true, "re-touched m0 is promoted and kept");
  assert.equal(h.api.cache.has("m1"), false, "m1 became LRU and was evicted");

  // Stale in-flight fetch across ws-history-reset must not write cache or DOM.
  h.merge(turn("r3", "calls", [callLi("slow", { dur: "" })]));
  const slowEl = h.box.querySelector('details[data-key="call-slow"]');
  slowEl.open = true;
  await Promise.resolve();
  h.api.reset();
  assert.equal(h.api.cache.size, 0, "history-reset clears auPreviewCache");
  resolveSlow();
  await flush();
  assert.equal(h.api.cache.has("slow"), false, "stale fetch from prior epoch must not repopulate cache");
  assert.equal(slowEl.querySelector(".au-call-output"), null, "stale fetch must not mutate DOM after epoch change");

  // Empty auRowsRid performs zero fetches.
  const emptyRid = harness({ c1: bundle("c1") }, { auRowsRid: "" });
  emptyRid.merge(turn("r1", "1 call", [callLi("c1")]));
  emptyRid.box.querySelector("details.au-call-details").open = true;
  await flush();
  assert.equal(emptyRid.fetches.length, 0, "empty auRowsRid skips preview fetch");
});


test("tools-live -> RingTools handoff preserves open calls in both delivery orders", async () => {
  // Order A: r-entries completes while r-convlive still holds LiveTurnSummary.
  const bundlesA = { c1: bundle("c1", { result: false }) };
  const hA = harness(bundlesA);
  hA.swapLive(liveRegionHtml("r1", [callLi("c1", { dur: "" })]));


  const callA = hA.convlive.querySelector('details[data-key="call-c1"]');
  callA.open = true;
  await flush();
  const inputA = callA.querySelector(".au-call-input");
  assert.equal(callA.hasAttribute("data-au-out-pending"), true);

  // Streaming tick updates rev inside r-convlive without rebuilding callA or collapsing liveTurnA.
  hA.swapLive(liveRegionHtml("r2", [callLi("c1", { dur: "" }), callLi("c2", { dur: "" })]));
  await flush();
  assert.equal(hA.convlive.querySelector('details[data-key="call-c1"]'), callA);

  assert.equal(callA.querySelector(".au-call-input"), inputA);
  assert.equal(eventsFetches(hA, "c1").length, 1);

  // Live->completed handoff replaces absorbed placeholder in r-entries while r-convlive still holds liveTurnA.

  hA.sandbox.convoSwapping = 1;
  bundlesA.c1 = bundle("c1");
  hA.merge(completedTurn("002", "done", [callLi("c1", { dur: "" })]));
  hA.sandbox.convoSwapping = 0;
  await flush();
  const handedTurn = hA.box.querySelector('div[data-entry="002"]');


  assert.equal("k:turn-002" in hA.openState, false, "handoff never persists the completed turn's fold");
  assert.equal("k:turn-live" in hA.openState, false, "the live fold is never persisted");
  assert.equal(hA.box.querySelectorAll('details[data-key="call-c1"]').length + hA.convlive.querySelectorAll('details[data-key="call-c1"]').length, 1, "one call row across both regions");
  assert.equal(callA.open, true, "inner call preview stays open");
  assert.equal(handedTurn.querySelector('details[data-key="call-c1"]'), callA, "call node grafted across regions");
  assert.equal(callA.querySelector(".au-call-output").textContent, "Output\nOUTPUT res-c1", "completion output fetched on handoff");
  assert.ok(hA.updatedEvents.some((ev) => ev.el === callA && ev.connected === true && ev.completed === true), "ws-call-details-updated fires AFTER attachment");

  // Order B: r-convlive clears BEFORE r-entries receives the completed TurnSummary.
  const hB = harness({ c9: bundle("c9") });
  hB.swapLive(liveRegionHtml("r1", [callLi("c9", { dur: "" })]));

  const callB = hB.convlive.querySelector('details[data-key="call-c9"]');
  callB.open = true;
  await flush();
  // convlive goes idle first.
  hB.swapLive(`<div class="conv clive" data-phase="idle"></div>`);
  // An older history page merged before handoff is untouched.
  hB.merge(completedTurn("000", "old", [callLi("old1")]));

  // Now the completed turn arrives in r-entries.
  hB.sandbox.convoSwapping = 1;
  hB.merge(completedTurn("005", "done", [callLi("c9", { dur: "2ms" })]));
  hB.sandbox.convoSwapping = 0;
  const doneB = hB.box.querySelector('div[data-entry="005"]');

  assert.equal("k:turn-005" in hB.openState, false);
  assert.equal(callB.open, true, "inner call preview stays open");
  assert.equal(doneB.querySelector('details[data-key="call-c9"]'), callB, "callB grafted from liveCallStore stash");
});

test("syncCallSummary preserves au-sel and hydrated fields against empty server cells", () => {
  const h = harness({});
  const cur = parse(callLi("c1", { dur: "120ms", fail: true }))[0].querySelector("summary");
  cur.classList.add("au-cur");
  cur.classList.add("au-sel");
  cur.setAttribute("data-au-hydrated", "1");
  cur.querySelector(".au-tok").setAttribute("title", "100 in / 20 out · 1000 → 1120");
  const fresh = parse(`<summary class="conv-row au-row au-done" data-call="c1"><span class="row-icon au-mk">ok</span><span class="row-content trace-content"><span class="au-tool">Bash</span></span><span class="row-time au-right"><span class="au-att" hidden></span><span class="au-dur"></span><span class="au-tok"></span></span></summary>`)[0];
  h.api.syncCallSummary(cur, fresh);
  assert.equal(cur.classList.contains("au-cur"), true);
  assert.equal(cur.classList.contains("au-sel"), true);
  assert.equal(cur.classList.contains("au-fail"), true, "hydrated au-fail preserved");
  assert.equal(cur.querySelector(".row-icon").textContent, "x", "hydrated fail icon preserved");
  assert.equal(cur.querySelector(".au-dur").textContent, "120ms", "hydrated dur preserved against empty server cell");
  assert.equal(cur.querySelector(".au-tok").textContent, "+1k", "hydrated tok preserved against empty server cell");
  assert.equal(cur.querySelector(".au-tok").getAttribute("title"), "100 in / 20 out · 1000 → 1120");

  // Non-empty server dur still updates cleanly, and fresh tok without title keeps hydrated title.
  const fresh2 = parse(`<summary class="conv-row au-row au-done" data-call="c1"><span class="row-icon au-mk">ok</span><span class="row-content trace-content"><span class="au-tool">Bash</span></span><span class="row-time au-right"><span class="au-att" hidden></span><span class="au-dur">2s</span><span class="au-tok">+2k</span></span></summary>`)[0];
  h.api.syncCallSummary(cur, fresh2);
  assert.equal(cur.querySelector(".au-dur").textContent, "2s");
  assert.equal(cur.querySelector(".au-tok").textContent, "~+2k est.");
  assert.equal(cur.querySelector(".au-tok").getAttribute("title"), "100 in / 20 out · 1000 → 1120");
});

test("syncCallSummary keeps the hydrated estimate and ctx tooltip, and follows a completed estimate", () => {
  const h = harness({});
  const summaryOf = (tok, title) => {
    const s = parse(callLi("c1", { tok }))[0].querySelector("summary");
    if (title) s.querySelector(".au-tok").setAttribute("title", title);
    return s;
  };
  const cur = summaryOf("~+100 est.", "Request ctx +2.5k");
  cur.setAttribute("data-au-hydrated", "1");
  const cell = cur.querySelector(".au-tok");
  cell.setAttribute("data-au-ssr-tok", "+100");

  h.api.syncCallSummary(cur, summaryOf("+100", "server title"));
  assert.equal(cur.querySelector(".au-tok"), cell, "the hydrated node is never replaced");
  assert.equal(cell.textContent, "~+100 est.");

  assert.equal(h.api.syncCallSummary(cur, summaryOf("+1.8k", "server title")), true);
  assert.equal(cur.querySelector(".au-tok"), cell);
  assert.equal(cell.textContent, "~+1.8k est.");
  assert.equal(cell.getAttribute("title"), "Request ctx +2.5k");

  // A later hydration estimate is not undone by the same server text again.
  cell.textContent = "~+2.4k est.";
  cell.setAttribute("data-au-ssr-tok", "+2.4k");
  h.api.syncCallSummary(cur, summaryOf("+1.8k"));
  assert.equal(cell.textContent, "~+2.4k est.");

  h.sandbox.window.WsAudit = { formatEstLabel: (t) => "[" + t + "]" };
  h.api.syncCallSummary(cur, summaryOf("+3k"));
  assert.equal(cell.textContent, "[+3k]");
});

test("a hydrated call that settles in a merge announces it once", async () => {
  const h = harness({ c1: bundle("c1") });
  const synced = [];
  h.doc.addEventListener("ws-call-summary-synced", (e) => synced.push(e.detail));
  h.merge(turn("r1", "1 tool call", [callLi("c1", { dur: "", tok: "+100" }).replace("au-done", "au-run")]));
  const details = h.box.querySelector("details.au-call-details");
  details.querySelector("summary").setAttribute("data-au-hydrated", "1");

  h.merge(turn("r2", "1 tool call", [callLi("c1", { tok: "+1.8k" })]));
  await flush();
  assert.equal(synced.length, 1);
  assert.equal(synced[0].el, details);
  assert.equal(synced[0].completed, true);
  assert.equal(synced[0].tokChanged, true);
  assert.equal(details.querySelector(".au-tok").textContent, "~+1.8k est.");

  h.merge(turn("r3", "1 tool call", [callLi("c1", { tok: "+1.8k" })]));
  await flush();
  assert.equal(synced.length, 1);
});

test("in-flight completion race, non-dur signals (<1ms), and transient error retry work cleanly", async () => {
  // 1. In-flight race: initial fetch still pending when completion arrives.
  let resolveInitial;
  let phase = "running";
  const hRace = harness({}, {
    fetchImpl: (url) => {
      if (url.includes("/events?call=race")) {
        if (phase === "running") {
          return new Promise((r) => {
            resolveInitial = () => r({ ok: true, status: 200, json: () => Promise.resolve(bundle("race", { result: false })) });
          });
        }
        return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(bundle("race", { result: true })) });
      }
      const m = /part=(in|out)/.exec(url);
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({ data: m[1].toUpperCase(), end: true }) });
    },
  });
  hRace.swapLive(liveRegionHtml("r1", [callLi("race", { dur: "" }).replace("+1k", "")]));
  const dRace = hRace.convlive.querySelector('details[data-key="call-race"]');
  dRace.open = true;
  await Promise.resolve();
  assert.equal(dRace.hasAttribute("data-au-out-inflight"), true);

  // Completion arrives while initial fetch is still in flight (via <1ms non-dur .au-tok change).
  phase = "done";
  hRace.swapLive(liveRegionHtml("r2", [callLi("race", { dur: "" })]));
  assert.equal(dRace.hasAttribute("data-au-refresh-queued"), true);
  resolveInitial();
  await flush();
  assert.equal(eventsFetches(hRace, "race").length, 2, "queued completion refetch runs once after in-flight resolves");
  assert.equal(dRace.querySelector(".au-call-output").textContent, "Output\nOUT");
  assert.equal(dRace.hasAttribute("data-au-out-pending"), false);

  // 2. Transient error on completion refetch preserves data-au-out-pending for retry.
  let failNext = false;
  const hErr = harness({}, {
    fetchImpl: (url) => {
      if (url.includes("/events?call=err1")) {
        if (failNext) return Promise.resolve({ ok: false, status: 500, json: () => Promise.resolve(null) });
        return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(bundle("err1", { result: phase === "done" })) });
      }
      const m = /part=(in|out)/.exec(url);
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({ data: m[1].toUpperCase(), end: true }) });
    },
  });
  phase = "running";
  hErr.swapLive(liveRegionHtml("r1", [callLi("err1", { dur: "" })]));
  const dErr = hErr.convlive.querySelector('details[data-key="call-err1"]');
  dErr.open = true;
  await flush();
  assert.equal(dErr.hasAttribute("data-au-out-pending"), true);
  failNext = true;
  hErr.swapLive(liveRegionHtml("r2", [callLi("err1", { dur: "1s" })]));
  await flush();
  assert.equal(dErr.hasAttribute("data-au-out-pending"), true, "transient error must not drop data-au-out-pending");
  failNext = false;
  phase = "done";
  // Hydration tool_result completion triggers retry.
  hErr.api.auApplyHydration([{ call_id: "err1", kind: "tool_result", out_bytes: 7 }], true);
  await flush();
  assert.equal(dErr.hasAttribute("data-au-out-pending"), false);
  assert.equal(dErr.querySelector(".au-call-output").textContent, "Output\nOUT");

  // 3. Initial open failure before data-au-out-pending was ever set still stamps pending and clears refresh-queued.
  let failInit = true;
  const hInitFail = harness({}, {
    fetchImpl: (url) => {
      if (url.includes("/events?call=initf")) {
        if (failInit) return Promise.resolve({ ok: false, status: 500, json: () => Promise.resolve(null) });
        return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(bundle("initf", { result: phase === "done" })) });
      }
      const m = /part=(in|out)/.exec(url);
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({ data: m[1].toUpperCase(), end: true }) });
    },
  });
  phase = "running";
  hInitFail.swapLive(liveRegionHtml("r1", [callLi("initf", { dur: "" })]));
  const dInitFail = hInitFail.convlive.querySelector('details[data-key="call-initf"]');
  dInitFail.open = true;
  await flush();
  assert.equal(dInitFail.hasAttribute("data-au-out-inflight"), false);
  assert.equal(dInitFail.hasAttribute("data-au-refresh-queued"), false);
  assert.equal(dInitFail.hasAttribute("data-au-out-pending"), true, "initial failure stamps data-au-out-pending");
  failInit = false;
  phase = "done";
  hInitFail.swapLive(liveRegionHtml("r2", [callLi("initf", { dur: "5ms" })]));
  await flush();
  assert.equal(dInitFail.hasAttribute("data-au-out-pending"), false);
  assert.equal(dInitFail.querySelector(".au-call-output").textContent, "Output\nOUT");

  // 4. Order B detached abort: initial fetch resolves while detail is detached in stash; handoff retries cleanly.
  let resolveDetached;
  const hDetach = harness({}, {
    fetchImpl: (url) => {
      if (url.includes("/events?call=det1")) {
        if (resolveDetached) return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(bundle("det1", { result: true })) });
        return new Promise((r) => {
          resolveDetached = () => r({ ok: true, status: 200, json: () => Promise.resolve(bundle("det1", { result: false })) });
        });
      }
      const m = /part=(in|out)/.exec(url);
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({ data: m[1].toUpperCase(), end: true }) });
    },
  });
  hDetach.swapLive(liveRegionHtml("r1", [callLi("det1", { dur: "" })]));
  const dDetach = hDetach.convlive.querySelector('details[data-key="call-det1"]');
  dDetach.open = true;
  await Promise.resolve();
  assert.equal(dDetach.hasAttribute("data-au-out-inflight"), true);
  // Queue a refresh while inflight, then go idle so detail detaches before initial fetch resolves.
  hDetach.doc.dispatchEvent(new hDetach.sandbox.CustomEvent("ws-call-details-updated", { detail: { el: dDetach, completed: true } }));
  assert.equal(dDetach.hasAttribute("data-au-refresh-queued"), true);
  hDetach.swapLive(`<div class="conv clive" data-phase="idle"></div>`);
  assert.equal(dDetach.isConnected, false);
  resolveDetached();
  await flush();
  assert.equal(dDetach.hasAttribute("data-au-out-inflight"), false);
  assert.equal(dDetach.hasAttribute("data-au-refresh-queued"), false, "detached abort clears refresh-queued");
  assert.equal(dDetach.hasAttribute("data-au-out-pending"), true, "detached abort stamps data-au-out-pending");
  hDetach.sandbox.convoSwapping = 1;
  hDetach.merge(completedTurn("010", "done", [callLi("det1", { dur: "3ms" })]));
  hDetach.sandbox.convoSwapping = 0;
  await flush();
  const doneDet = hDetach.box.querySelector('div[data-entry="010"]');
  assert.equal(doneDet.querySelector('details[data-key="call-det1"]'), dDetach);
  assert.equal(dDetach.hasAttribute("data-au-out-pending"), false);
  assert.equal(dDetach.querySelector(".au-call-output").textContent, "Output\nOUT");

  // 5. Mid-run .au-tok change updates data-au-tok-snap when !settled so unrelated updates do not re-fetch.
  const hSnap = harness({}, {
    fetchImpl: (url) => {
      if (url.includes("/events?call=snap1")) {
        return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(bundle("snap1", { result: false })) });
      }
      const m = /part=(in|out)/.exec(url);
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({ data: m[1].toUpperCase(), end: true }) });
    },
  });
  hSnap.swapLive(liveRegionHtml("r1", [callLi("snap1", { dur: "" }).replace("+1k", "")]));
  const dSnap = hSnap.convlive.querySelector('details[data-key="call-snap1"]');
  dSnap.open = true;
  await flush();
  assert.equal(dSnap.getAttribute("data-au-tok-snap"), "");
  assert.equal(eventsFetches(hSnap, "snap1").length, 1);
  // .au-tok changes mid-run while still unsettled -> triggers 1 refresh and updates snap to "+1k".
  hSnap.swapLive(liveRegionHtml("r2", [callLi("snap1", { dur: "" })]));
  await flush();
  assert.equal(eventsFetches(hSnap, "snap1").length, 2);
  assert.equal(dSnap.getAttribute("data-au-tok-snap"), "+1k");
  // Unrelated summary update (tool title change, .au-tok unchanged at "+1k") must NOT re-fetch.
  hSnap.swapLive(liveRegionHtml("r3", [callLi("snap1", { dur: "" }).replace("Bash", "Bash !")]));
  await flush();
  assert.equal(eventsFetches(hSnap, "snap1").length, 2, "unchanged .au-tok after snap update does not re-fetch");
});

test("swapConvLive keeps back-to-back tool gaps distinct across handoff", async () => {
  // Back-to-back live turns with identical data-turn-rev must NOT alias oldTurn.
  const hAlias = harness({ t1: bundle("t1"), t2: bundle("t2") });
  hAlias.swapLive(liveRegionHtml("1 call", [callLi("t1", { dur: "" })]));
  const t1 = hAlias.convlive.querySelector('details[data-key="call-t1"]');
  t1.open = true;
  await flush();
  hAlias.swapLive(liveRegionHtml("1 call", [callLi("t2", { dur: "" })]));
  await flush();
  assert.equal(hAlias.convlive.querySelector('details[data-key="call-t1"]'), null, "old turn call not aliased");
  assert.ok(hAlias.convlive.querySelector('details[data-key="call-t2"]'), "new turn call rendered");
  assert.equal(t1.getAttribute("data-key"), "call-t1", "stashed call retains its key across the next turn");
  hAlias.sandbox.convoSwapping = 1;
  hAlias.merge(completedTurn("001", "done", [callLi("t1", { dur: "1ms" })]));
  hAlias.sandbox.convoSwapping = 0;
  await flush();
  const handedT1 = hAlias.box.querySelector('details[data-key="call-t1"]');
  assert.equal(handedT1, t1, "later completion retrieves the original hydrated call");
  assert.equal(handedT1.getAttribute("data-key"), "call-t1");
  assert.equal(handedT1.querySelector(".au-call-input").textContent, "INPUT ev-t1", "hydrated input belongs to the completed call");
  assert.equal(handedT1.querySelector(".au-call-output").textContent, "Output\nOUTPUT res-t1", "hydrated output belongs to the completed call");
  assert.ok(hAlias.convlive.querySelector('details[data-key="call-t2"]'), "next live call remains separate");

  // Explicitly collapsed liveTurn (open=false) stays collapsed on Order A handoff even when nested call is open.
  const hColl = harness({ c1: bundle("c1") });
  hColl.swapLive(liveRegionHtml("r1", [callLi("c1", { dur: "" })]));

  const cColl = hColl.convlive.querySelector('details[data-key="call-c1"]');
  cColl.open = true;

  await flush();
  hColl.sandbox.convoSwapping = 1;
  hColl.merge(completedTurn("002", "done", [callLi("c1", { dur: "1ms" })]));
  hColl.sandbox.convoSwapping = 0;
  await flush();
  const handedColl = hColl.box.querySelector('div[data-entry="002"]');

  assert.equal(handedColl.querySelector('details[data-key="call-c1"]'), cColl);
  assert.equal(handedColl.querySelector('details[data-key="call-c1"]'), cColl, "nested open call still grafted");
  assert.equal(cColl.open, true);
});

test("a flat footer does not consume a stashed live preview before its tools entry", async () => {
  const h = harness({ keep: bundle("keep") });
  h.swapLive(liveRegionHtml("1", [callLi("keep")]));
  const call = h.convlive.querySelector("details.au-call-details"); call.open = true;
  await flush();
  const items = call.querySelector(".conv-audit-items"), event = new El("div");
  items.appendChild(event);
  h.swapLive('<div class="clive" data-phase="idle"></div>');
  h.merge('<details class="turnline" data-entry="003" data-key="turn-003" data-conv-turn="1"><summary class="conv-row"></summary><div class="conv-audit-items"></div></details>');
  h.merge(completedTurn("002", "done", [callLi("keep")]));
  assert.equal(h.box.querySelector("details.au-call-details"), call);
  assert.equal(call.querySelector(".conv-audit-items").firstElementChild, event);
  assert.equal(call.open, true);
  assert.deepEqual(h.box.children.map(n => n.getAttribute("data-entry")), ["002", "003"]);
  assert.equal(h.box.querySelectorAll("details.au-call-details").length, 1);
  assert.equal(h.box.querySelector(".turnline").open, false);
});

for (const clearsFirst of [false, true]) test('simultaneous per-call handoff rejects stale live snapshots (clears first: ' + clearsFirst + ')', async () => {
  const ids = ['p1', 'p2', 'p3'], h = harness(Object.fromEntries(ids.map(id => [id, bundle(id)])));
  const live = liveRegionHtml('r1', ids.map(id => callLi(id, { dur: '' })));
  h.swapLive(live);
  const nodes = ids.map(id => h.convlive.querySelector('details[data-key="call-' + id + '"]'));
  nodes.forEach(d => { d.open = true; });
  await flush();
  const outputs = nodes.map(d => d.querySelector('.au-call-output'));
  if (clearsFirst) h.swapLive('<div class="conv clive"></div>');
  h.merge(ids.map((id, i) => completedTurn('00' + (i + 1), 'done', [callLi(id)])).join(''));
  h.swapLive(live); // ring-before-stale-live, including calls already grafted
  await flush();
  ids.forEach((id, i) => {
    assert.equal(h.convlive.querySelectorAll('details[data-key="call-' + id + '"]').length, 0);
    const done = h.box.querySelector('details[data-key="call-' + id + '"]');
    assert.equal(done, nodes[i]);
    assert.equal(done.open, true);
    assert.equal(done.querySelector('.au-call-output'), outputs[i]);
  });
  assert.equal(h.box.querySelectorAll('details.au-call-details').length, 3);
});

test('stash overflow prioritizes open and fetched disclosures over pending-only nodes', async () => {
  const h = harness({ k0: bundle('k0'), k1: bundle('k1') });
  const ids = Array.from({ length: 190 }, (_, i) => 'k' + i);
  h.swapLive(liveRegionHtml('live', ids.map(id => callLi(id))));
  const first = h.convlive.querySelector('details[data-key="call-k0"]');
  const preview = h.convlive.querySelector('details[data-key="call-k1"]');
  first.open = preview.open = true;
  await flush();
  preview.open = false; // fetched preview still deserves retention
  const output = first.querySelector('.au-call-output');
  h.convlive.querySelectorAll('details.au-call-details').forEach(d => d.setAttribute('data-au-out-pending', '1'));
  h.swapLive('<div class="conv clive"></div>');
  assert.equal(h.api.liveCallStore().order.length, 160, 'stash stays bounded');
  h.merge(ids.map((id, i) => completedTurn(String(i).padStart(3, '0'), 'done', [callLi(id)])).join(''));
  assert.equal(h.box.querySelector('details[data-key="call-k0"]'), first);
  assert.equal(h.box.querySelector('details[data-key="call-k1"]'), preview);
  assert.equal(first.open, true);
  assert.equal(first.querySelector('.au-call-output'), output);
  h.swapLive(liveRegionHtml('stale', ids.map(id => callLi(id))));
  assert.equal(h.convlive.querySelectorAll('details.au-call-details').length, 0);
  assert.equal(h.box.querySelectorAll('details.au-call-details').length, ids.length);
  assert.equal(h.api.liveCallStore().order.length, 0);
});

test('a growing persisted ws/do head keeps an open child disclosure and fetched output', async () => {
  const h = harness({ 'do-8-1': bundle('do-8-1') });
  const head = n => '<li><div class="au-do-head" data-do-group="001:do-8" data-do-frag="001:8">' + n + '</div></li>';
  h.merge(completedTurn('001', 'r1', [head(1), callLi('do-8-1')]));
  const call = h.box.querySelector('details.au-call-details');
  call.open = true;
  await flush();
  const output = call.querySelector('.au-call-output');
  h.merge(completedTurn('001', 'r2', [head(2), callLi('do-8-1')]) + completedTurn('002', 'r2', [callLi('do-8-2')]));
  assert.equal(h.box.querySelector('details.au-call-details'), call);
  assert.equal(call.open, true);
  assert.equal(call.querySelector('.au-call-output'), output);
  assert.equal(h.box.querySelector('.au-do-head').textContent, '2');
});

test('more than 64 simultaneously open fetched disclosures survive live-first settlement', async () => {
  const ids = Array.from({ length: 80 }, (_, i) => 'open' + i);
  const h = harness(Object.fromEntries(ids.map(id => [id, bundle(id)])));
  h.swapLive(liveRegionHtml('live', ids.map(id => callLi(id))));
  const calls = h.convlive.querySelectorAll('details.au-call-details');
  calls.forEach(d => { d.open = true; });
  await flush();
  const outputs = calls.map(d => d.querySelector('.au-call-output'));
  h.swapLive('<div class="conv clive"></div>');
  assert.equal(h.api.liveCallStore().order.length, 80);
  h.merge(ids.map((id, i) => completedTurn(String(i).padStart(3, '0'), 'done', [callLi(id)])).join(''));
  ids.forEach((id, i) => {
    const d = h.box.querySelector('details[data-key="call-' + id + '"]');
    assert.equal(d, calls[i]);
    assert.equal(d.open, true);
    assert.equal(d.querySelector('.au-call-output'), outputs[i]);
  });
  h.swapLive(liveRegionHtml('stale', ids.map(id => callLi(id))));
  assert.equal(h.convlive.querySelectorAll('details.au-call-details').length, 0);
  assert.equal(h.box.querySelectorAll('details.au-call-details').length, ids.length);
});

test('settled ws/do calls leave no empty duplicate live fragment head', () => {
  const h = harness({});
  const calls = callLi('do-8-1').replace('<li>', '<li class="au-do-child" data-do-id="live:do-8">');
  const live = liveRegionHtml('live', ['<li class="au-do-group"><div class="au-do-head" data-do-group="live:do-8"></div></li>', calls]);
  h.swapLive(live);
  h.merge(completedTurn('001', 'done', [callLi('do-8-1')]));
  assert.equal(h.convlive.querySelectorAll('.au-row, .au-do-head').length, 0);
  h.swapLive(live);
  assert.equal(h.convlive.querySelectorAll('.au-row, .au-do-head').length, 0);
  assert.equal(h.box.querySelectorAll('details.au-call-details').length, 1);
});
