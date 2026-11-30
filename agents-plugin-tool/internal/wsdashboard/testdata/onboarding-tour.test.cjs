"use strict";
// Behavior tests for the onboarding live tour (dashboard-onboarding-tour.js):
// the visible-target filter, the shell-side runner's WsDaemonGuide call, state
// relay, and single save of the guide's finish ("saved" back to a live frame),
// and the framed Live tour chapter (live tour, inline fallback, the closing
// card) with clean teardown. See onboarding.test.cjs for the rest.
const test = require("node:test");
const assert = require("node:assert/strict");
const { Doc, h, page, flush, ONBOARDING_FILES } = require("./onboarding-fake-dom.cjs");

const plain = (v) => JSON.parse(JSON.stringify(v));
const MSGS = { sessions: "S", rail: "R", workspace: "W", new: "N", search: "Q", companion: "C", settings: "G", home: "H" };

function rail(doc, opts) {
  opts = opts || {};
  const companion = h(doc, "div#rail-companion-slot");
  if (opts.zeroCompanion) companion.rect = { left: 0, top: 0, width: 0, height: 0 };
  // The Messenger host floats its entry icon while the rail slot is undocked.
  if (opts.floating) companion.style.display = "none";
  const search = h(doc, "input#tkqs");
  search.style.display = "none";
  const nodes = [
    h(doc, "header.top", [h(doc, "a.back#railbtn")]),
    h(doc, "aside#rail", [
      h(doc, "div.rail-session-panel", [h(doc, "div#rlist")]),
      h(doc, "button.radd[data-add=ws]"),
      h(doc, "button.rnew"),
      companion
    ]),
    h(doc, "div#qsslot", [search]),
    h(doc, "div#shell-bottom", [h(doc, "button.r-config-global"), h(doc, "a.rail-home")]),
    h(doc, "div[data-daemon-confirm]", [h(doc, "button.rnew")])
  ];
  if (opts.floating) nodes.push(h(doc, "button#companion-narrow-entry"));
  if (opts.hideAll) nodes.forEach((n) => { n.hidden = true; });
  if (opts.collapsed) nodes[1].hidden = true;
  nodes.forEach((n) => doc.body.appendChild(n));
}

function guideStub(opts) {
  opts = opts || {};
  const calls = [], plays = [], intro = { card: "", cancels: 0 };
  return {
    calls, plays, intro,
    G: {
      hooks: { script() {} },
      highlight(p) { calls.push(p); return opts.error ? { error: opts.error } : { ok: true }; },
      // card: "" none, "local" the tour's title card, "live" a monitor's card.
      intro: {
        play(info) { plays.push(info); intro.card = "local"; return true; },
        cancel() { intro.cancels++; intro.card = ""; },
        stats() { return { active: !!intro.card, local: intro.card === "local" }; }
      },
      internals: { scopes: () => [{ doc: opts.doc }] }
    }
  };
}

function shell(opts) {
  opts = opts || {};
  const frameWin = { sent: [], closed: false, postMessage(m, origin) { this.sent.push({ m, origin }); } };
  let stub = null;
  const p = page({
    mode: "shell",
    routes: { "POST /api/config/set": opts.saveStatus ? { status: opts.saveStatus, body: { error: "no" } } : { ok: true } },
    build: (doc, win) => {
      rail(doc, opts);
      const frame = h(doc, "iframe.sframe");
      frame.contentWindow = frameWin;
      doc.body.appendChild(h(doc, "div#frames", [frame]));
      if (!opts.noGuide) { stub = guideStub({ doc, error: opts.error }); win.WsDaemonGuide = stub.G; }
    },
    files: ONBOARDING_FILES
  });
  const start = (src) => p.message({ wsShell: "onboarding", op: "tour-start", params: { title: "Welcome", subtitle: "Look", messages: MSGS, finish_label: "Done" } }, src || frameWin);
  return { p, frameWin, stub, start, replies: () => frameWin.sent.map((s) => plain(s.m)) };
}

test("filterSteps keeps visible targets in tour order and labels the last", () => {
  const p = page({ mode: "session", files: ONBOARDING_FILES, build: (doc) => rail(doc, { zeroCompanion: true }) });
  const T = p.win.WsOnboarding.tour;
  const steps = plain(T.filterSteps(MSGS, [p.doc], "Done"));
  assert.deepEqual(steps.map((s) => s.target.selector), [
    "#rail .rail-session-panel", "#rail .radd[data-add=\"ws\"]", "#rail .rnew", "#qsslot",
    "#shell-bottom .r-config-global", "#shell-bottom .rail-home"
  ], "the hidden #tkqs falls back to #qsslot and the zero-area companion slot is skipped");
  assert.ok(steps.every((s) => s.style === "spotlight" && s.target.kind === "selector"));
  assert.equal(steps[0].message, "S");
  assert.equal(steps[5].finish_label, "Done");
  assert.equal(steps.filter((s) => s.finish_label).length, 1);
  assert.deepEqual(plain(T.filterSteps({}, [p.doc], "Done")), [], "a step without text is dropped");
  const keys = plain(T.messages((k) => k));
  assert.equal(keys.sessions, "js.onboarding.tour.s.sessions");
  assert.equal(keys.rail, "js.onboarding.tour.s.rail");
  assert.equal(Object.keys(keys).length, 8);
  const confirm = p.doc.querySelector("[data-daemon-confirm] .rnew");
  assert.equal(T.shown(confirm), false, "a daemon confirmation is excluded like the guide does");
});

test("a collapsed rail swaps the session-list step for the header button that opens it", () => {
  const p = page({ mode: "session", files: ONBOARDING_FILES, build: (doc) => rail(doc, { collapsed: true }) });
  const T = p.win.WsOnboarding.tour;
  const steps = plain(T.filterSteps(MSGS, [p.doc], "Done"));
  assert.deepEqual(steps.map((s) => s.target.selector), [
    "#railbtn", "#qsslot", "#shell-bottom .r-config-global", "#shell-bottom .rail-home"
  ]);
  assert.equal(steps[0].message, "R");
  assert.equal(steps[3].finish_label, "Done");
  const noAlt = Object.assign({}, MSGS, { rail: "" });
  assert.deepEqual(plain(T.filterSteps(noAlt, [p.doc], "Done")).map((s) => s.target.selector)[0], "#qsslot",
    "an alt step without text is dropped too");
});

test("the companion step spotlights the rail slot or the floating Messenger icon, worded by the level", () => {
  const T = (p) => p.win.WsOnboarding.tour;
  const docked = page({ mode: "session", files: ONBOARDING_FILES, build: (doc) => rail(doc) });
  const floating = page({ mode: "session", files: ONBOARDING_FILES, build: (doc) => rail(doc, { floating: true }) });
  const target = (p, msgs) => plain(T(p).filterSteps(msgs, [p.doc], "Done")).find((s) => s.target.selector.includes("companion"));
  for (const level of ["messenger", "avatar"]) {
    const msgs = plain(T(docked).messages((k) => k, level));
    const want = level === "messenger" ? "js.onboarding.tour.s.messenger" : "js.onboarding.tour.s.companion";
    assert.equal(msgs.companion, want, level + " words the companion step");
    const d = target(docked, msgs);
    assert.equal(d.target.selector, "#rail-companion-slot", level + ": the docked rail slot");
    assert.equal(d.message, want);
    const f = target(floating, msgs);
    assert.equal(f.target.selector, "#companion-narrow-entry", level + ": the floating Messenger icon while the slot is hidden");
    assert.equal(f.message, want);
  }
  const off = plain(T(docked).messages((k) => k, "off"));
  assert.equal(Object.hasOwn(off, "companion"), false, "an off companion has no step");
  assert.equal(target(docked, off), undefined);
  assert.equal(plain(T(docked).messages((k) => k)).companion, "js.onboarding.tour.s.companion", "an unknown level keeps the avatar text");
});

test("the shell opens the Companion Messenger for the frame, retrying until its host mounts", () => {
  const r = shell();
  let calls = 0, mounted = false;
  r.p.win.WsCompanionMessenger = { open() { calls++; return mounted; } };
  r.p.message({ wsShell: "onboarding", op: "open-messenger", params: {} }, { postMessage() {} });
  assert.equal(calls, 0, "a stranger cannot open it");
  r.p.message({ wsShell: "onboarding", op: "open-messenger", params: {} }, r.frameWin);
  assert.equal(calls, 1);
  r.p.clock.advance(250);
  assert.equal(calls, 2, "a missing host is tried again");
  mounted = true;
  r.p.clock.advance(250);
  assert.equal(calls, 3);
  r.p.clock.advance(5000);
  assert.equal(calls, 3, "an open host stops the retries");
  assert.equal(r.p.clock.count(), 0);
  const none = shell();
  none.p.message({ wsShell: "onboarding", op: "open-messenger", params: {} }, none.frameWin);
  none.p.clock.advance(5000);
  assert.equal(none.p.clock.count(), 0, "without a Messenger the retries give up");
});

test("the shell runner starts a WsDaemonGuide script, plays the title card, relays guide states, and saves the finish once", async () => {
  const r = shell();
  r.start();
  assert.equal(r.stub.calls.length, 1, "nothing to clear on the first start");
  const show = plain(r.stub.calls[0]);
  assert.equal(show.action, "show");
  assert.equal(show.id, "onboarding-tour");
  assert.equal(show.title, "Welcome");
  assert.equal(show.subtitle, "Look");
  assert.equal(show.steps.length, 7);
  assert.equal(show.steps[6].finish_label, "Done");
  assert.deepEqual(plain(r.stub.plays), [{ title: "Welcome", subtitle: "Look" }], "the Game Intro title card plays");
  assert.deepEqual(r.replies().pop(), { wsShell: "onboarding-state", state: "started", id: "onboarding-tour", step: 1, total: 7 });
  assert.equal(r.frameWin.sent[0].origin, r.p.win.location.origin);
  r.p.doc.dispatchEvent({ type: "ws:guide-state", detail: { state: "advance", id: "onboarding-tour", step: 2, total: 7 } });
  r.p.doc.dispatchEvent({ type: "ws:guide-state", detail: { state: "advance", id: "other", step: 9 } });
  assert.deepEqual(r.replies().pop(), { wsShell: "onboarding-state", state: "advance", id: "onboarding-tour", step: 2, total: 7, reason: "" });
  assert.equal(r.p.doc.listenerCount("ws:guide-state"), 1);
  r.p.doc.dispatchEvent({ type: "ws:guide-state", detail: { state: "finish", id: "onboarding-tour", step: 7, total: 7 } });
  r.p.doc.dispatchEvent({ type: "ws:guide-state", detail: { state: "finish", id: "onboarding-tour", step: 7, total: 7 } });
  assert.equal(r.replies().pop().state, "finish");
  assert.equal(r.p.doc.listenerCount("ws:guide-state"), 0, "the relay drops itself on finish");
  assert.equal(r.p.win.WsOnboarding.tour._shell.running(), false);
  await flush();
  assert.deepEqual(r.p.log.map((c) => c.body), [{ scope: "global", key: "dashboard.onboarding_completed", value: true }], "the shell is the finish's only writer, once");
  assert.equal(r.p.storage.get("ws.onboarding.done"), "1");
  assert.deepEqual(r.replies().pop(), { wsShell: "onboarding-state", state: "saved", id: "onboarding-tour", ok: true }, "the frame hears the outcome");
  r.start();
  r.start();
  assert.deepEqual(r.stub.calls.slice(-3).map((c) => c.action), ["show", "clear", "show"], "a restart clears the running tour first");
  assert.equal(r.p.doc.listenerCount("ws:guide-state"), 1);
});

test("the shell runner ignores foreign senders and answers unavailable without a guide or targets", () => {
  const r = shell();
  const stranger = { sent: [], postMessage(m) { this.sent.push(m); } };
  r.start(stranger);
  r.p.message({ wsShell: "onboarding", op: "tour-start", params: {} }, r.frameWin, "http://evil.example");
  r.p.message({ wsShell: "onboarding", op: "tour-start", params: [] }, r.frameWin);
  assert.equal(r.stub.calls.length, 0);
  assert.equal(stranger.sent.length, 0);

  const none = shell({ noGuide: true });
  none.start();
  assert.deepEqual(none.replies(), [{ wsShell: "onboarding-state", state: "unavailable", id: "onboarding-tour", reason: "no_guide" }]);
  const hidden = shell({ hideAll: true });
  hidden.start();
  assert.equal(hidden.replies()[0].reason, "no_targets");
  assert.equal(hidden.stub.calls.filter((c) => c.action === "show").length, 0);
  const refused = shell({ error: "busy" });
  refused.start();
  assert.equal(refused.replies().pop().state, "unavailable");
  assert.equal(refused.p.doc.listenerCount("ws:guide-state"), 0);
});

test("tour-stop clears the guide, new-session clicks the rail, and a finish after the frame left still persists without a reply", async () => {
  const r = shell();
  r.start();
  r.p.message({ wsShell: "onboarding", op: "tour-stop", params: {} }, r.frameWin);
  assert.deepEqual(plain(r.stub.calls.pop()), { action: "clear", id: "onboarding-tour" });
  assert.equal(r.p.doc.listenerCount("ws:guide-state"), 0);
  let clicked = 0;
  r.p.doc.querySelector("#rail .rnew").addEventListener("click", () => clicked++);
  r.p.message({ wsShell: "onboarding", op: "new-session", params: {} }, r.frameWin);
  assert.equal(clicked, 1);

  r.start();
  r.frameWin.closed = true;
  r.p.doc.dispatchEvent({ type: "ws:guide-state", detail: { state: "finish", id: "onboarding-tour", step: 7, total: 7 } });
  await flush();
  assert.deepEqual(r.p.log.map((c) => c.body), [{ scope: "global", key: "dashboard.onboarding_completed", value: true }]);
  assert.equal(r.p.storage.get("ws.onboarding.done"), "1");
  assert.equal(r.replies().some((m) => m.state === "saved"), false, "a closed frame gets no reply");

  const gone = shell();
  gone.start();
  gone.p.doc.querySelector("#frames").remove();
  assert.equal(gone.p.win.WsOnboarding.tour._shell.alive(gone.frameWin), false, "a frame the shell dropped is not alive");
  gone.p.doc.dispatchEvent({ type: "ws:guide-state", detail: { state: "finish", id: "onboarding-tour", step: 7, total: 7 } });
  await flush();
  assert.equal(gone.p.log.length, 1, "the finish still persists");
  assert.equal(gone.replies().some((m) => m.state === "saved"), false);
});

test("tour-stop cancels the title card the tour played, never a live monitor's card, and nothing without a tour", () => {
  const r = shell();
  const stop = () => r.p.message({ wsShell: "onboarding", op: "tour-stop", params: {} }, r.frameWin);
  stop();
  assert.equal(r.stub.intro.cancels, 0, "no tour, nothing to cancel");
  r.start();
  assert.equal(r.stub.intro.card, "local");
  stop();
  assert.equal(r.stub.intro.cancels, 1, "the tour's own title card goes with it");
  assert.equal(r.stub.intro.card, "");
  r.start();
  r.stub.intro.card = "live";
  stop();
  assert.equal(r.stub.intro.cancels, 1, "a monitor's card that replaced it stays");
  assert.equal(r.stub.intro.card, "live");
});

test("a refused save answers saved with ok false and leaves the cache empty", async () => {
  const r = shell({ saveStatus: 500 });
  r.start();
  r.p.doc.dispatchEvent({ type: "ws:guide-state", detail: { state: "finish", id: "onboarding-tour", step: 7, total: 7 } });
  await flush();
  assert.deepEqual(r.replies().pop(), { wsShell: "onboarding-state", state: "saved", id: "onboarding-tour", ok: false });
  assert.equal(r.p.storage.has("ws.onboarding.done"), false);
});

function framed(opts) {
  opts = opts || {};
  const parentDoc = new Doc();
  parentDoc.body.appendChild(h(parentDoc, "aside#rail", [h(parentDoc, "div#rlist")]));
  const parent = { posted: [], WsShell: {}, location: { search: "" }, document: parentDoc, postMessage(m) { this.posted.push(plain(m)); } };
  const p = page({
    mode: "index", frame: true, parent: opts.noShell ? undefined : parent,
    routes: {
      "GET /api/config/snapshot": { entries: opts.entries || [] },
      "/support/choices": { harnesses: [{ harness: "claude", available: true }] },
      "/api/account/status": { harness_auth: [], pi_runtime: null },
      "/api/companion/packs": { packs: [] },
      "POST /api/config/set": { ok: true }
    },
    build: (doc) => doc.body.appendChild(h(doc, "main#grid.dgrid", [h(doc, "div#guide.dlanding", [h(doc, "div.dlogo"), h(doc, "article.dguide")])])),
    files: ONBOARDING_FILES
  });
  const state = (m) => p.message(Object.assign({ wsShell: "onboarding-state", id: "onboarding-tour" }, m), parent);
  return { p, parent, state, q: (sel) => p.doc.querySelector(sel), toTour: async () => { await flush(); p.win.WsOnboarding.controller().go(2, true); } };
}

test("the Live tour chapter runs the tour through the shell, which saves the finish and reports it", async () => {
  const f = framed();
  await f.toTour();
  assert.equal(f.q(".wob").getAttribute("data-chapter"), "tour");
  assert.equal(f.q(".wob-next").hidden, true, "the tour is the last step");
  f.q("[data-onboarding-tour-start]").click();
  const ask = f.parent.posted.pop();
  assert.equal(ask.wsShell, "onboarding");
  assert.equal(ask.op, "tour-start");
  assert.equal(ask.params.title, "js.onboarding.tour.intro_title");
  assert.equal(ask.params.messages.home, "js.onboarding.tour.s.home");
  assert.equal(ask.params.finish_label, "js.onboarding.tour.done_label");
  assert.equal(f.q(".wob-tour").getAttribute("data-phase"), "starting");
  f.state({ state: "started", step: 1, total: 5 });
  assert.equal(f.q(".wob-tour").getAttribute("data-phase"), "running");
  assert.match(f.q(".wob-tour-status").text(), /card_counter\|1,5/);
  f.p.message({ wsShell: "onboarding-state", id: "onboarding-tour", state: "finish" }, {});
  assert.equal(f.q(".wob-tour").getAttribute("data-phase"), "running", "a message from anything but the shell is ignored");
  f.state({ state: "advance", step: 3, total: 5 });
  assert.match(f.q(".wob-tour-status").text(), /card_counter\|3,5/);
  f.p.clock.advance(5000);
  assert.equal(f.q(".wob-tour").getAttribute("data-phase"), "running", "the start timeout is cleared once running");
  f.state({ state: "finish", step: 5, total: 5 });
  assert.ok(f.q("[data-onboarding-done]"));
  await flush();
  assert.deepEqual(f.p.log.filter((c) => c.method === "POST").map((c) => c.body), [], "the shell, not the frame, saves a guide finish");
  assert.equal(f.q("[data-onboarding-badge]").getAttribute("data-state"), "progress");
  f.state({ state: "saved", ok: true });
  assert.equal(f.p.storage.get("ws.onboarding.done"), "1");
  assert.equal(f.q("[data-onboarding-badge]").getAttribute("data-state"), "done", "the badge turns at the shell's word");
  assert.equal(f.q(".wob-toc-item[data-chapter=tour]").getAttribute("data-status"), "done");
  assert.equal(f.q("[data-onboarding-done] .wob-feedback"), null);
  f.q("[data-onboarding-start-session]").click();
  assert.equal(f.parent.posted.pop().op, "new-session");
  assert.equal(f.p.clock.count(), 0);
});

test("the Live tour asks for the companion step by the card's companion level", async () => {
  const words = {};
  for (const level of ["off", "messenger", "avatar"]) {
    const f = framed({ entries: [{ key: "dashboard.companion_level", value: level }] });
    await f.toTour();
    f.q("[data-onboarding-tour-start]").click();
    const ask = f.parent.posted.filter((m) => m.op === "tour-start").pop();
    words[level] = ask.params.messages.companion || "";
  }
  assert.deepEqual(words, { off: "", messenger: "js.onboarding.tour.s.messenger", avatar: "js.onboarding.tour.s.companion" });
});

test("a shell save the daemon refused shows on the closing card and keeps the setup unfinished", async () => {
  const f = framed();
  await f.toTour();
  f.q("[data-onboarding-tour-start]").click();
  f.state({ state: "started", step: 1, total: 3 });
  f.state({ state: "finish", step: 3, total: 3 });
  f.state({ state: "saved", ok: false });
  assert.match(f.q("[data-onboarding-done] .wob-feedback").text(), /js\.onboarding\.save_failed/);
  assert.equal(f.p.storage.has("ws.onboarding.done"), false);
  assert.equal(f.q("[data-onboarding-badge]").getAttribute("data-state"), "progress");
});

test("Step 3 falls back to inline cards when the shell answers unavailable or never answers", async () => {
  const f = framed();
  await f.toTour();
  f.q("[data-onboarding-tour-start]").click();
  f.state({ state: "unavailable", reason: "no_guide" });
  assert.equal(f.q(".wob-tour").getAttribute("data-phase"), "fallback");
  assert.equal(f.q("[data-onboarding-card]").getAttribute("data-onboarding-card"), "1");
  assert.equal(f.q("[data-onboarding-card-prev]").disabled, true);
  f.q("[data-onboarding-card-next]").click();
  f.q("[data-onboarding-card-next]").click();
  assert.equal(f.q("[data-onboarding-card]").getAttribute("data-onboarding-card"), "3");
  f.q("[data-onboarding-card-prev]").click();
  f.q("[data-onboarding-card-next]").click();
  f.q("[data-onboarding-card-finish]").click();
  assert.ok(f.q("[data-onboarding-done]"));
  await flush();
  assert.equal(f.p.storage.get("ws.onboarding.done"), "1");

  const silent = framed();
  await silent.toTour();
  silent.q("[data-onboarding-tour-start]").click();
  silent.p.clock.advance(2499);
  assert.equal(silent.q(".wob-tour").getAttribute("data-phase"), "starting");
  silent.p.clock.advance(1);
  assert.equal(silent.q(".wob-tour").getAttribute("data-phase"), "fallback");

  const alone = framed({ noShell: true });
  await alone.toTour();
  alone.q("[data-onboarding-tour-start]").click();
  assert.equal(alone.q(".wob-tour").getAttribute("data-phase"), "fallback", "an unframed Home goes straight to the cards");
});

test("Stop, a guide end, Finish now, and unmount leave the tour clean", async () => {
  const f = framed();
  await f.toTour();
  f.q("[data-onboarding-tour-start]").click();
  f.state({ state: "started", step: 1, total: 4 });
  f.q("[data-onboarding-tour-stop]").click();
  assert.equal(f.parent.posted.pop().op, "tour-stop");
  assert.equal(f.q(".wob-tour").getAttribute("data-phase"), "intro");
  assert.match(f.q("[data-onboarding-tour-start]").text(), /tour\.restart/);
  f.q("[data-onboarding-tour-start]").click();
  f.state({ state: "start", step: 1, total: 4 });
  f.state({ state: "end", reason: "dismissed" });
  assert.equal(f.q(".wob-tour").getAttribute("data-phase"), "intro");
  f.q("[data-onboarding-tour-start]").click();
  f.state({ state: "started", step: 1, total: 4 });
  f.q("[data-onboarding-finish-now]").click();
  assert.equal(f.parent.posted.pop().op, "tour-stop", "Finish now stops the live guide");
  assert.ok(f.q("[data-onboarding-done]"));
  await flush();
  assert.deepEqual(f.p.log.filter((c) => c.method === "POST").map((c) => c.body), [{ scope: "global", key: "dashboard.onboarding_completed", value: true }], "Finish now is saved by the frame");
  assert.equal(f.q("[data-onboarding-badge]").getAttribute("data-state"), "done");

  const g = framed();
  await g.toTour();
  g.q("[data-onboarding-tour-start]").click();
  assert.ok(g.p.clock.count() > 0);
  g.p.win.WsOnboarding.unmount();
  assert.equal(g.parent.posted.pop().op, "tour-stop");
  assert.equal(g.p.clock.count(), 0, "the start timeout is cleared");
  assert.equal(g.p.win.listenerCount("message"), 0);
  assert.equal(g.p.doc.observers.length, 0);
});
