"use strict";
// Behavior tests for the Home onboarding wizard (dashboard-onboarding*.js):
// the view decision, the local-only boot gate, Step 1 harness readiness with
// the in-wizard agy sign-in poll, Step 2 VRM import and config persistence,
// completion persistence, and teardown. The tour step and the shell runner
// live in onboarding-tour.test.cjs; the live page runs in
// onboarding.browser.cjs.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { h, page, flush, read, ONBOARDING_FILES } = require("./onboarding-fake-dom.cjs");

const DONE = "dashboard.onboarding_completed";

function routes(over) {
  return Object.assign({
    "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }] },
    "/support/choices": { harnesses: [{ harness: "claude", available: true }, { harness: "codex", available: false, error: "codex: not found" }, { harness: "agy", available: true }] },
    "/api/account/status": { harness_auth: [{ harness: "agy", available: true, auth_required: true, sign_in: { state: "idle" } }], pi_runtime: { installed: false } },
    "POST /api/config/set": { ok: true },
    "/api/companion/packs": { packs: [] }
  }, over || {});
}
function home(doc, sessions) {
  const kids = [h(doc, "main#grid.dgrid", [h(doc, "div#guide.dlanding", [h(doc, "div.dlogo"), h(doc, "article.dguide")])])];
  if (sessions != null) {
    const rows = [];
    for (let i = 0; i < sessions; i++) rows.push(h(doc, `div.rs[data-rid=r${i}]`));
    kids.unshift(h(doc, "aside#rail", [h(doc, "div#rlist", rows)]));
  }
  kids.forEach((k) => doc.body.appendChild(k));
}
function open(opts) {
  opts = opts || {};
  return page({
    mode: opts.mode || "index", local: opts.local, search: opts.search, routes: routes(opts.routes),
    build: (doc, win) => { if (opts.home !== false) home(doc, opts.sessions); if (opts.build) opts.build(doc, win); },
    files: ONBOARDING_FILES
  });
}
const NS = (p) => p.win.WsOnboarding;
const q = (p, sel) => p.doc.querySelector(sel);
const plain = (v) => JSON.parse(JSON.stringify(v));
const sets = (p) => p.log.filter((c) => c.method === "POST" && c.url === "/api/config/set").map((c) => c.body);

test("decide maps the facts to one view and ?onboarding=1 forces the wizard", () => {
  const p = open({ mode: "session", home: false });
  const { decide, forcedQuery } = NS(p);
  assert.equal(decide({ local: false, forced: true }), "none", "a LAN viewer keeps the plain Home");
  assert.equal(decide({ local: true, forced: true, completed: true }), "wizard");
  assert.equal(decide({ local: true, completed: true, readyCount: 0, sessionCount: 0 }), "replay");
  assert.equal(decide({ local: true, readyCount: 0, sessionCount: 3 }), "wizard", "no ready harness");
  assert.equal(decide({ local: true, readyCount: 2, sessionCount: 0 }), "wizard", "no session yet");
  assert.equal(decide({ local: true, readyCount: 1, sessionCount: 1 }), "banner");
  assert.equal(forcedQuery("?frame=1&onboarding=1"), true);
  assert.equal(forcedQuery("?onboarding=10"), false);
  assert.equal(NS(p).controller(), null, "a session page never mounts");
});

test("aggregate classifies each primary harness and keeps Pi optional", () => {
  const p = open({ mode: "session", home: false });
  const a = NS(p).harness.aggregate(
    { harnesses: [{ harness: "claude", available: true, lead: true }, { harness: "codex", available: false, error: "missing" }, { harness: "agy", available: true }, { harness: "pi", available: true }] },
    { harness_auth: [{ harness: "agy", available: true, auth_required: true, sign_in: { state: "waiting", attempt: "a1" } }], pi_runtime: { installed: true, version: "0.4.1" } }
  );
  assert.deepEqual(plain(a.harnesses.map((x) => [x.id, x.state])), [["claude", "ready"], ["codex", "missing"], ["agy", "signin"]]);
  assert.equal(a.readyCount, 1, "Pi never counts as a primary harness");
  assert.equal(a.harnesses[1].error, "missing");
  assert.equal(a.harnesses[2].canSignIn, true);
  assert.equal(a.harnesses[2].attempt.attempt, "a1");
  assert.deepEqual(plain(a.pi), { known: true, installed: true, version: "0.4.1", installing: false });
  const none = NS(p).harness.aggregate(null, null);
  assert.equal(none.readyCount, 0);
  assert.equal(none.choicesOk, false);
  assert.ok(none.harnesses.every((x) => x.state === "missing"));
});

test("boot mounts only on a local Home with a grid, and the shell only arms the tour runner", () => {
  const lan = open({ local: false });
  assert.equal(NS(lan).controller(), null);
  assert.equal(lan.log.length, 0, "a LAN viewer makes no request");
  const bare = open({ home: false });
  assert.equal(NS(bare).controller(), null);
  const shell = open({ mode: "shell", home: false });
  assert.equal(shell.win.listenerCount("message"), 1, "the local shell listens for the wizard");
  const lanShell = open({ mode: "shell", local: false, home: false });
  assert.equal(lanShell.win.listenerCount("message"), 0);
});

test("first launch opens the wizard over the guide with Step 1 readiness cards", async () => {
  const p = open();
  assert.equal(q(p, ".dlanding").getAttribute("data-onboarding"), null, "nothing draws before the reads settle");
  await flush();
  const landing = q(p, ".dlanding");
  assert.equal(landing.getAttribute("data-onboarding"), "wizard");
  assert.ok(q(p, "#guide .dguide"), "the guide stays in the DOM, only hidden by CSS");
  assert.equal(landing.children[1].getAttribute("data-onboarding"), "wizard", "the wizard sits right under the logo");
  assert.ok(q(p, "[data-onboarding-skip]"), "Skip is always offered");
  const card = (id) => q(p, `.wob-card[data-harness=${id}]`);
  assert.equal(card("claude").getAttribute("data-state"), "ready");
  assert.equal(card("claude").querySelector(".wob-chip").getAttribute("data-tone"), "ok");
  assert.equal(card("codex").getAttribute("data-state"), "missing");
  assert.match(card("codex").text(), /js\.onboarding\.harness\.missing_hint/);
  assert.equal(card("agy").getAttribute("data-state"), "signin");
  assert.match(card("agy").text(), /js\.onboarding\.harness\.sign_in/);
  assert.equal(q(p, "[data-onboarding-pi]").getAttribute("data-onboarding-pi"), "missing");
  assert.equal(q(p, ".wob-next").disabled, false, "one ready harness enables Next");
  assert.ok(q(p, "[data-onboarding-continue]"), "Continue without harness is always there");
  assert.equal(q(p, ".wob-back").hidden, true);
});

test("no ready harness keeps Next disabled; Continue without harness still moves on", async () => {
  const p = open({ routes: { "/support/choices": { harnesses: [] } } });
  await flush();
  assert.equal(q(p, ".wob-next").disabled, true);
  assert.match(q(p, ".wob-harness").text(), /js\.onboarding\.harness\.none_ready/);
  q(p, "[data-onboarding-continue]").click();
  await flush();
  assert.equal(q(p, ".wob").getAttribute("data-step"), "vrm");
});

test("a returning user with sessions sees the banner; Dismiss persists and shows Replay", async () => {
  const p = open({ sessions: 2, routes: { "/api/account/status": { harness_auth: [], pi_runtime: null } } });
  await flush();
  assert.equal(NS(p).sessionCount(), 2);
  const banner = q(p, ".wob-banner");
  assert.ok(banner, "the compact banner shows");
  assert.equal(q(p, ".dlanding").getAttribute("data-onboarding"), null, "the guide keeps its steps");
  banner.querySelectorAll("button")[1].click();
  await flush();
  assert.deepEqual(sets(p), [{ scope: "global", key: DONE, value: true }]);
  assert.equal(p.storage.get(NS(p).cacheKey), "1");
  assert.ok(q(p, "[data-onboarding-replay]"));
  q(p, "[data-onboarding-replay]").click();
  assert.equal(q(p, ".dlanding").getAttribute("data-onboarding"), "wizard", "Replay reopens the wizard");
});

test("completed config shows Replay; a cached completion answers at once and revalidates when idle", async () => {
  const done = open({ routes: { "GET /api/config/snapshot": { entries: [{ key: DONE, value: true }] } } });
  await flush();
  assert.ok(q(done, "[data-onboarding-replay]"));
  assert.equal(done.storage.get("ws.onboarding.done"), "1");

  let snapshot = { entries: [{ key: DONE, value: false }] };
  const cached = open({
    routes: { "GET /api/config/snapshot": () => snapshot },
    build: (doc, win) => win.localStorage.setItem("ws.onboarding.done", "1")
  });
  assert.ok(q(cached, "[data-onboarding-replay]"), "Replay shows synchronously");
  assert.equal(cached.log.length, 0, "no request before idle");
  assert.equal(cached.idle.length, 1);
  cached.idle[0]();
  await flush();
  assert.equal(cached.storage.has("ws.onboarding.done"), false, "a reset in Settings clears the cache");
  assert.equal(q(cached, ".dlanding").getAttribute("data-onboarding"), "wizard");
  snapshot = null;

  const forced = open({ search: "?frame=1&onboarding=1", build: (doc, win) => win.localStorage.setItem("ws.onboarding.done", "1") });
  assert.equal(q(forced, ".dlanding").getAttribute("data-onboarding"), "wizard", "?onboarding=1 opens the wizard");
});

test("Skip persists completion and leaves the Replay button", async () => {
  const p = open();
  await flush();
  q(p, "[data-onboarding-skip]").click();
  await flush();
  assert.deepEqual(sets(p), [{ scope: "global", key: DONE, value: true }]);
  assert.ok(q(p, "[data-onboarding-replay]"));
  assert.equal(q(p, ".wob"), null);
  assert.equal(q(p, ".dlanding").getAttribute("data-onboarding"), null);
});

test("a failed save keeps the cache empty so the wizard returns", async () => {
  const p = open({ routes: { "POST /api/config/set": { status: 500, body: { error: "boom" } } } });
  await flush();
  q(p, "[data-onboarding-skip]").click();
  await flush();
  assert.equal(p.storage.has("ws.onboarding.done"), false);
});

function signInRig() {
  const state = { sign: { state: "idle" }, required: true };
  const p = open({
    routes: {
      "/api/account/status": () => ({ harness_auth: [{ harness: "agy", available: true, auth_required: state.required, sign_in: state.sign }], pi_runtime: { installed: true, version: "1.2.0" } }),
      "POST /api/account/harness-auth/start": () => { state.sign = { state: "starting", attempt: "a1" }; return { attempt: "a1", state: "starting" }; },
      "POST /api/account/harness-auth/complete": { ok: true },
      "POST /api/account/harness-auth/cancel": { ok: true }
    }
  });
  return { p, state };
}

test("agy signs in inside the wizard, polling every 900ms only while the attempt is pending", async () => {
  const { p, state } = signInRig();
  await flush();
  assert.deepEqual(p.clock.intervals(), [], "no poll before a sign-in");
  assert.match(q(p, "[data-onboarding-pi]").text(), /pi_installed\|1\.2\.0/);
  q(p, ".wob-card[data-harness=agy] .wob-primary").click();
  await flush();
  assert.deepEqual(p.clock.intervals(), [900]);
  assert.ok(q(p, "[data-onboarding-attempt=agy]"));
  state.sign = { state: "waiting", attempt: "a1", authorize_url: "javascript:alert(1)" };
  p.clock.advance(900);
  await flush();
  assert.equal(q(p, "[data-onboarding-attempt] a"), null, "only an https sign-in link is offered");
  state.sign = { state: "waiting", attempt: "a1", authorize_url: "https://accounts.example/auth", stdin_ready: true };
  p.clock.advance(900);
  await flush();
  const link = q(p, "[data-onboarding-attempt] a");
  assert.equal(link.href, "https://accounts.example/auth");
  assert.equal(link.rel, "noopener noreferrer");
  const form = q(p, ".wob-paste"), input = form.querySelector("input");
  input.value = "  code-42 ";
  input.focus();
  p.clock.advance(900);
  await flush();
  assert.equal(q(p, ".wob-paste"), form, "an unchanged attempt keeps the paste field");
  form.dispatchEvent({ type: "submit" });
  await flush();
  const complete = p.log.find((c) => c.url === "/api/account/harness-auth/complete");
  assert.deepEqual(complete.body, { harness: "agy", attempt: "a1", input: "code-42" });
  state.sign = { state: "succeeded", attempt: "a1" };
  state.required = false;
  p.clock.advance(900);
  await flush();
  assert.deepEqual(p.clock.intervals(), [], "the poll stops on a terminal state");
  assert.equal(q(p, ".wob-card[data-harness=agy]").getAttribute("data-state"), "ready");
  assert.match(q(p, ".wob-card[data-harness=agy] .wob-feedback").text(), /signin_done/);
  const polls = p.log.filter((c) => c.url === "/api/account/status").length;
  p.clock.advance(9000);
  await flush();
  assert.equal(p.log.filter((c) => c.url === "/api/account/status").length, polls, "no request after the attempt");
});

test("a failed sign-in stops polling and shows the reason; Cancel stops it too", async () => {
  const { p, state } = signInRig();
  await flush();
  q(p, ".wob-card[data-harness=agy] .wob-primary").click();
  await flush();
  state.sign = { state: "failed", attempt: "a1", reason: "denied" };
  p.clock.advance(900);
  await flush();
  assert.deepEqual(p.clock.intervals(), []);
  assert.match(q(p, ".wob-card[data-harness=agy] .wob-feedback").text(), /signin_failed\|denied/);
  state.sign = { state: "idle" };
  q(p, ".wob-card[data-harness=agy] .wob-primary").click();
  await flush();
  assert.deepEqual(p.clock.intervals(), [900]);
  q(p, ".wob-cancel").click();
  await flush();
  assert.deepEqual(p.clock.intervals(), []);
  assert.deepEqual(p.log.find((c) => c.url === "/api/account/harness-auth/cancel").body, { harness: "agy", attempt: "a1" });
});

test("leaving Step 1 or unmounting mid sign-in clears the poll, observer, and listeners", async () => {
  const { p } = signInRig();
  await flush();
  q(p, ".wob-card[data-harness=agy] .wob-primary").click();
  await flush();
  assert.deepEqual(p.clock.intervals(), [900]);
  q(p, ".wob-next").click();
  assert.deepEqual(p.clock.intervals(), [], "a step change clears the timer");
  q(p, ".wob-back").click();
  await flush();
  assert.deepEqual(p.clock.intervals(), [900], "back on Step 1 the pending attempt resumes polling");
  assert.equal(p.doc.observers.length, 1);
  assert.equal(p.win.listenerCount("pagehide"), 1);
  assert.equal(p.win.listenerCount("message"), 1, "the wizard listens for the shell while open");
  NS(p).unmount();
  assert.equal(p.clock.count(), 0, "no timer survives");
  assert.equal(p.doc.observers.length, 0);
  assert.equal(p.win.listenerCount("pagehide"), 0);
  assert.equal(p.win.listenerCount("message"), 0);
  assert.equal(q(p, ".wob"), null);
});

test("the landing re-rendering remounts through the grid observer", async () => {
  const p = open();
  await flush();
  const grid = q(p, "#grid");
  q(p, ".dlanding").remove();
  p.observe();
  assert.equal(q(p, ".wob"), null);
  grid.appendChild(h(p.doc, "div#guide.dlanding", [h(p.doc, "div.dlogo"), h(p.doc, "article.dguide")]));
  p.observe();
  await flush();
  assert.equal(q(p, ".dlanding").getAttribute("data-onboarding"), "wizard");
});

async function toVrm(over) {
  const p = open({ routes: over });
  await flush();
  q(p, ".wob-next").click();
  await flush();
  return p;
}

test("Step 2 with no packs shows the dropzone; Skip moves to the tour", async () => {
  const p = await toVrm();
  const step = q(p, ".wob-vrm");
  assert.equal(step.getAttribute("data-state"), "empty");
  assert.equal(q(p, "[data-onboarding-drop]").getAttribute("data-onboarding-drop"), "empty");
  assert.equal(q(p, "[data-onboarding-file]").accept, ".vrm");
  assert.equal(q(p, ".wob-next").disabled, false);
  assert.equal(p.log.some((c) => /brain|warm/.test(c.url)), false, "the step never wakes the companion brain");
  q(p, "[data-onboarding-vrm-skip]").click();
  assert.equal(q(p, ".wob").getAttribute("data-step"), "tour");
});

test("Step 2 validates, imports a dropped .vrm, turns the companion on, and notifies pages", async () => {
  let packs = [];
  const p = await toVrm({
    "/api/companion/packs": () => ({ packs }),
    "POST /api/companion/packs/import-vrm": () => { packs = [{ id: "alice", name: "Alice", renderer: "vrm" }, { id: "dot", renderer: "sprite" }]; return { id: "alice", name: "Alice" }; }
  });
  const api = NS(p).controller().stepApi;
  api.handleFile({ name: "notes.txt", size: 10 });
  assert.match(q(p, ".wob-feedback").text(), /invalid_ext/);
  api.handleFile({ name: "big.vrm", size: (32 << 20) + 1 });
  assert.match(q(p, ".wob-feedback").text(), /too_large/);
  const file = { name: "Alice.vrm", size: 2048 };
  const zone = q(p, "[data-onboarding-drop]");
  zone.dispatchEvent({ type: "dragover", dataTransfer: {} });
  assert.equal(zone.getAttribute("data-over"), "1");
  zone.dispatchEvent({ type: "drop", dataTransfer: { files: [file] } });
  assert.match(q(p, ".wob-feedback").text(), /importing\|Alice\.vrm/);
  await flush();
  const imp = p.log.find((c) => c.method === "POST" && c.url.startsWith("/api/companion/packs/import-vrm"));
  assert.equal(imp.url, "/api/companion/packs/import-vrm?name=Alice&filename=Alice.vrm");
  assert.equal(imp.opts.headers["Content-Type"], "model/gltf-binary");
  assert.equal(imp.opts.body, file, "the raw file is the body");
  assert.deepEqual(sets(p), [
    { scope: "global", key: "dashboard.companion_pack", value: "alice" },
    { scope: "global", key: "dashboard.companion_enabled", value: true }
  ]);
  assert.deepEqual(plain(p.channels.map((c) => [c.name, c.sent[0], c.closed])), [["ws-companion-packs", { type: "companion-packs-changed", pack: "alice" }, true]]);
  assert.match(q(p, "[data-onboarding-ready]").text(), /ready\|Alice/);
  assert.equal(q(p, ".wob-vrm").getAttribute("data-state"), "populated");
  assert.equal(p.doc.querySelectorAll(".wob-pack").length, 1, "only VRM packs are listed");
  assert.equal(q(p, ".wob-pack[data-pack=alice]").getAttribute("data-active"), "1");
  assert.equal(q(p, "[data-onboarding-enabled]").checked, true);
  assert.equal(q(p, "[data-onboarding-drop]").getAttribute("data-onboarding-drop"), "compact");
  assert.equal(q(p, "[data-onboarding-vrm-skip]"), null, "Next carries on once a companion is set");
});

test("Step 2 with packs offers a quick pick and the enabled toggle", async () => {
  const p = await toVrm({
    "/api/companion/packs": { packs: [{ id: "a", name: "Aria", renderer: "vrm" }, { id: "b", name: "Bea", renderer: "vrm" }] },
    "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: "dashboard.companion_pack", value: "a" }, { key: "dashboard.companion_enabled", value: "true" }] }
  });
  assert.equal(q(p, ".wob-pack[data-pack=a]").getAttribute("data-active"), "1");
  assert.equal(q(p, "[data-onboarding-use=a]").disabled, true);
  q(p, "[data-onboarding-use=b]").click();
  await flush();
  assert.equal(q(p, ".wob-pack[data-pack=b]").getAttribute("data-active"), "1");
  const box = q(p, "[data-onboarding-enabled]");
  box.checked = false;
  box.dispatchEvent({ type: "change" });
  await flush();
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "global", key: "dashboard.companion_enabled", value: false });
  assert.equal(q(p, "[data-onboarding-enabled]").checked, false);
});

test("budgets: every onboarding source stays under 40,960 bytes and keeps literal i18n keys", () => {
  const files = ["dashboard-onboarding.js", "dashboard-onboarding-harness.js", "dashboard-onboarding-vrm.js", "dashboard-onboarding-tour.js", "dashboard-onboarding.css", "shell.js", "dashboard-daemon-guide-intro.js"];
  files.forEach((f) => assert.ok(Buffer.byteLength(read(f)) < 40960, f));
  const js = files.filter((f) => /onboarding.*\.js$/.test(f)).map(read).join("\n");
  assert.doesNotMatch(js, /"js\.onboarding\.[a-z0-9_.]*"\s*\+/, "no concatenated i18n keys");
  assert.doesNotMatch(js, /\bsleep\(/, "no sleep helper");
  assert.equal((js.match(/setInterval\(/g) || []).length, 1, "the only interval is the sign-in poll");
  const order = fs.readFileSync(path.join(__dirname, "..", "pages.go"), "utf8");
  const at = (n) => order.indexOf("\"" + n + "\"");
  assert.ok(at("dashboard-onboarding-harness.js") < at("dashboard-onboarding.js"), "step modules load before the orchestrator");
});
