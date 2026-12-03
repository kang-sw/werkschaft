"use strict";
// Behavior tests for the permanent Home three-step Setup card
// (dashboard-onboarding*.js): the chapter math, the local-only boot gate and
// the Home rail mark, the card with its table of contents and live marks,
// revalidation, the Harnesses chapter with the in-card agy sign-in poll (and
// its pause while the card cannot be seen), the Companion tiers, and teardown. The tour and the shell runner live in
// onboarding-tour.test.cjs; the live page runs in onboarding.browser.cjs.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { h, page, flush, read, ONBOARDING_FILES } = require("./onboarding-fake-dom.cjs");

const DONE = "dashboard.onboarding_completed";
const PACK = "dashboard.companion_pack";
const ENABLED = "dashboard.companion_enabled";
const LEVEL = "dashboard.companion_level";
const LANG = "workflow.lang";
const SEEDED = "dashboard.lang_seeded";
const CHAPTER_IDS = ["harness", "workflow", "vrm", "tier-routing", "compaction", "worktree", "review-gates"];

function routes(over) {
  return Object.assign({
    "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: LANG, value: "English" }] },
    "/support/choices": { harnesses: [{ harness: "claude", available: true }, { harness: "codex", available: false, error: "codex: not found" }, { harness: "agy", available: true }] },
    "/api/account/status": { harness_auth: [{ harness: "agy", available: true, auth_required: true, sign_in: { state: "idle" } }], pi_runtime: { installed: false } },
    "POST /api/config/set": { ok: true },
    "POST /api/config/reset": { ok: true },
    "/api/companion/packs": { packs: [] }
  }, over || {});
}
function landing(doc) { return h(doc, "div.dlanding", [h(doc, "div.dlogo")]); }
// A parent window apart from the page (the vm hands the page its own global
// proxy for the sandbox, so the sandbox itself never equals window.parent);
// without WsShell the page still counts as unframed.
const parentWin = () => ({ location: { search: "" }, postMessage() {} });
function open(opts) {
  opts = opts || {};
  return page({
    mode: opts.mode || "index", local: opts.local, frame: opts.frame, pathname: opts.pathname, search: opts.search,
    navigator: opts.navigator, languages: opts.languages, tierRoutingAssets: opts.tierRoutingAssets,
    routes: routes(opts.routes), parent: opts.parent,
    build: (doc, win) => {
      if (opts.home !== false) doc.body.appendChild(h(doc, "main#grid.dgrid", [landing(doc)]));
      if (opts.build) opts.build(doc, win);
    },
    files: ONBOARDING_FILES
  });
}
const NS = (p) => p.win.WsOnboarding;
const q = (p, sel) => p.doc.querySelector(sel);
const qa = (p, sel) => p.doc.querySelectorAll(sel);
const plain = (v) => JSON.parse(JSON.stringify(v));
const sets = (p) => p.log.filter((c) => c.method === "POST" && c.url === "/api/config/set").map((c) => c.body);
const chapter = (p) => q(p, ".wob").getAttribute("data-chapter");
const item = (p, id) => q(p, `.wob-toc-item[data-chapter=${id}]`);
const badge = (p) => q(p, "[data-onboarding-badge]");
const reads = (p, url) => p.log.filter((c) => c.url.split("?")[0] === url).length;
const snap = (extra) => ({
  entries: [{ key: DONE, value: false }, { key: LANG, value: "English" }]
    .filter((e) => !(extra || []).some((x) => x.key === e.key))
    .concat(extra || [])
});

test("chapters, status, and initialChapter pick the first unfinished setup step, then the first", () => {
  const p = open({ mode: "session", home: false });
  const { chapters, status, initialChapter, forcedQuery } = NS(p);
  assert.deepEqual(plain(chapters().map((c) => [c.id, c.group, c.kind])), [
    ["harness", "basic", "setup"],
    ["workflow", "basic", "setup"],
    ["vrm", "basic", "setup"],
    ["tier-routing", "advanced", "advanced"],
    ["compaction", "advanced", "advanced"],
    ["worktree", "advanced", "advanced"],
    ["review-gates", "advanced", "advanced"]
  ]);
  assert.deepEqual(plain(status({ readyCount: 1, workflowLang: "English", companionLevel: "avatar", companionPack: "a" })), { harness: true, workflow: true, vrm: true, tour: false });
  assert.equal(status({ readyCount: 1, companionLevel: "messenger" }).vrm, true, "messenger finishes the step without an avatar");
  assert.equal(status({ readyCount: 2, companionLevel: "avatar" }).vrm, false, "avatar needs a pack picked too");
  assert.equal(status({ readyCount: 0, companionLevel: "off", companionPack: "a" }).vrm, false, "off leaves the step unfinished");
  assert.equal(status({ readyCount: 0, companionPack: "a" }).vrm, false, "no level is off");
  assert.equal(status({ readyCount: 1, companionOn: true, companionPack: "a" }).vrm, true, "an older daemon's enabled flag reads as avatar");
  assert.equal(status({ companionLevel: "off", companionOn: true, companionPack: "a" }).vrm, false, "the stored level wins over the legacy flag");
  assert.deepEqual(["messenger", "avatar", "off", "bogus", ""].map((l) => NS(p).levelOf({ companionLevel: l })), ["messenger", "avatar", "off", "off", "off"]);
  assert.equal(initialChapter({ readyCount: 0 }), 0);
  assert.equal(initialChapter({ readyCount: 1 }), 1);
  assert.equal(initialChapter({ readyCount: 1, workflowLang: "한국어" }), 2);
  assert.equal(initialChapter({ readyCount: 1, workflowLang: "한국어", companionLevel: "avatar", companionPack: "a" }), 2);
  assert.equal(initialChapter({ readyCount: 1, workflowLang: "한국어", companionLevel: "messenger" }), 2);
  assert.equal(initialChapter({ completed: true, readyCount: 0 }), 0, "a finished setup opens the first step");
  assert.equal(initialChapter({ completed: true, forced: true }), 0, "?onboarding=1 opens Setup");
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
  assert.equal(a.harnesses[2].canSignIn, true);
  assert.equal(a.harnesses[2].attempt.attempt, "a1");
  assert.deepEqual(plain(a.pi), { known: true, installed: true, version: "0.4.1", installing: false });
  const none = NS(p).harness.aggregate(null, null);
  assert.equal(none.readyCount, 0);
  assert.equal(none.choicesOk, false);
});

test("boot mounts only on a local Home, the shell arms the tour runner, and Home marks the rail docked", () => {
  const lan = open({ local: false });
  assert.equal(NS(lan).controller(), null);
  assert.equal(lan.log.length, 0, "a LAN viewer makes no request");
  assert.equal(NS(open({ home: false })).controller(), null);
  const shell = open({ mode: "shell", home: false });
  assert.equal(shell.win.listenerCount("message"), 1, "the local shell listens for the card");
  assert.equal(open({ mode: "shell", local: false, home: false }).win.listenerCount("message"), 0);

  const root = shell.doc.documentElement;
  assert.equal(root.hasAttribute("data-home-rail"), true, "the shell opened on Home");
  shell.doc.dispatchEvent({ type: "ws-shell-route", detail: { rid: "r1", path: "/s/r1" } });
  assert.equal(root.hasAttribute("data-home-rail"), false, "a session page keeps the user's rail");
  shell.doc.dispatchEvent({ type: "ws-shell-route", detail: { rid: "", path: "/" } });
  assert.equal(root.hasAttribute("data-home-rail"), true);
  assert.equal(open({ mode: "shell", home: false, pathname: "/s/r2" }).doc.documentElement.hasAttribute("data-home-rail"), false);
  assert.equal(open({ frame: true }).doc.documentElement.hasAttribute("data-home-rail"), true, "a framed Home marks itself");
  assert.equal(open({ frame: true, pathname: "/s/r1" }).doc.documentElement.hasAttribute("data-home-rail"), false);
  assert.equal(open({}).doc.documentElement.hasAttribute("data-home-rail"), false, "an unframed Home keeps its own rail rules");
});

test("the card draws at once beside the logo with a two-group 7-chapter TOC and hidden Release Notes slots", async () => {
  const p = open();
  const land = q(p, ".dlanding");
  assert.equal(land.getAttribute("data-onboarding"), "card", "the card mounts at once");
  assert.equal(land.children[1].getAttribute("data-onboarding"), "stage", "the stage sits right under the logo");
  assert.ok(q(p, ".wob-stage .wob[data-onboarding=card]"), "the card lives inside .wob-stage");
  assert.equal(q(p, '[data-wob-slot="release-notes"]').hidden, true, "Release Notes slot starts hidden");
  assert.equal(q(p, '[data-wob-slot="release-notes-badge"]').hidden, true, "Release Notes badge slot starts hidden");
  assert.equal(!!q(p, ".dguide"), false, "no legacy landing guide");
  assert.deepEqual(qa(p, ".wob-toc-item").map((b) => b.getAttribute("data-chapter")), CHAPTER_IDS);
  assert.deepEqual(qa(p, ".wob-toc-list").map((l) => [l.getAttribute("data-group"), l.children.length]), [["basic", 3], ["advanced", 4]]);
  assert.equal(q(p, ".wob-loading").getAttribute("role"), "status", "the chapter waits for the reads");
  assert.equal(q(p, ".wob-foot").hidden, true);
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|0,3");
  await flush();
  assert.equal(chapter(p), "vrm", "ready harness + set language opens Companion & Tour");
  assert.equal(item(p, "vrm").getAttribute("aria-current"), "step");
  assert.equal(item(p, "harness").getAttribute("aria-current"), null);
  assert.equal(item(p, "harness").getAttribute("data-status"), "done");
  assert.equal(item(p, "workflow").getAttribute("data-status"), "done");
  assert.equal(item(p, "harness").querySelector(".wob-toc-sr").textContent, " js.onboarding.toc.done");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo");
  assert.equal(badge(p).getAttribute("data-state"), "progress");
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|2,3");
  assert.equal(q(p, ".wob-crumb").textContent, "js.onboarding.toc.basic · js.onboarding.step_label|3,7");
  assert.equal(q(p, ".wob-back").hidden, false);
  assert.equal(q(p, ".wob-next").hidden, false);
  assert.equal(q(p, "[data-onboarding-settings-link]").getAttribute("data-href"), "/settings?section=companion");
  assert.doesNotMatch(q(p, ".wob-foot").text(), /\/settings\?section=/, "raw settings query never appears in visible text");
  assert.equal(q(p, "[data-onboarding-skip]"), null, "there is no Skip");
  assert.equal(q(p, "[data-onboarding-replay]"), null, "there is no Replay");
  assert.doesNotMatch(q(p, ".wob").text(), /skip|replay|dismiss/i);
});

test("no ready harness opens on Harnesses with readiness cards; Next always moves on", async () => {
  const p = open({ routes: { "/support/choices": { harnesses: [{ harness: "codex", available: false, error: "codex: not found" }, { harness: "agy", available: true }] } } });
  await flush();
  assert.equal(chapter(p), "harness");
  assert.equal(q(p, ".wob-back").hidden, true);
  const card = (id) => q(p, `.wob-card[data-harness=${id}]`);
  assert.equal(card("claude").getAttribute("data-state"), "missing");
  assert.equal(card("codex").getAttribute("data-state"), "missing");
  assert.match(card("codex").text(), /js\.onboarding\.harness\.missing_hint/);
  assert.equal(card("agy").getAttribute("data-state"), "signin");
  assert.match(card("agy").text(), /js\.onboarding\.harness\.sign_in/);
  assert.equal(q(p, "[data-onboarding-pi]").getAttribute("data-onboarding-pi"), "missing");
  assert.match(q(p, ".wob-harness").text(), /js\.onboarding\.harness\.none_ready/);
  assert.equal(q(p, ".wob-next").disabled, false);
  q(p, ".wob-next").click();
  assert.equal(chapter(p), "workflow");
  assert.equal(p.doc.activeElement, q(p, ".wob-workflow .wob-step-title"), "the new chapter's title takes focus");
});

test("a finished setup opens on the first step; a cached one at once, revalidated on mount", async () => {
  const done = open({ routes: { "GET /api/config/snapshot": snap([{ key: DONE, value: true }]) } });
  await flush();
  assert.equal(chapter(done), "harness");
  assert.equal(badge(done).getAttribute("data-state"), "done");
  assert.equal(badge(done).textContent, "js.onboarding.badge.done");
  assert.equal(done.storage.get("ws.onboarding.done"), "1");
  assert.equal(q(done, ".wob-crumb").textContent, "js.onboarding.toc.basic · js.onboarding.step_label|1,7");

  const cached = open({ build: (doc, win) => win.localStorage.setItem("ws.onboarding.done", "1") });
  assert.equal(chapter(cached), "harness", "the cache opens the first step synchronously");
  assert.equal(q(cached, ".wob-foot").hidden, false);
  assert.ok(reads(cached, "/api/config/snapshot") > 0, "the server value is read on every mount");
  await flush();
  assert.equal(cached.storage.has("ws.onboarding.done"), false, "a reset in Settings clears the cache");
  assert.equal(chapter(cached), "vrm", "the reset setup opens on its first unfinished step");

  const forced = open({ search: "?frame=1&onboarding=1", build: (doc, win) => win.localStorage.setItem("ws.onboarding.done", "1") });
  assert.equal(chapter(forced), "harness", "?onboarding=1 opens Setup");
  await flush();
  assert.equal(chapter(forced), "harness");
});

test("any chapter opens from the TOC at any time and the user's pick wins over the computed one", async () => {
  const p = open();
  item(p, "vrm").click();
  assert.equal(chapter(p), "vrm", "a click before the reads settle opens the chapter");
  await flush();
  assert.equal(chapter(p), "vrm", "the late reads do not move the user");
  assert.equal(q(p, ".wob-crumb").textContent, "js.onboarding.toc.basic · js.onboarding.step_label|3,7");
  q(p, ".wob-next").click();
  assert.equal(chapter(p), "tier-routing");
  assert.equal(q(p, ".wob-crumb").textContent, "js.onboarding.toc.advanced · js.onboarding.step_label|4,7");
  q(p, ".wob-back").click();
  assert.equal(chapter(p), "vrm");
  NS(p).open("review-gates");
  assert.equal(chapter(p), "review-gates");
  assert.equal(q(p, ".wob-next").hidden, true, "the last chapter has no Next");
  NS(p).open("unknown-chapter");
  assert.equal(chapter(p), "harness", "an unknown chapter id falls back to the first step");
  item(p, "harness").click();
  assert.equal(chapter(p), "harness");
  assert.equal(q(p, ".wob-back").hidden, true);
  NS(p).open("tour");
  assert.equal(chapter(p), "vrm", "NS.open('tour') aliases to Companion & Tour");
  assert.equal(qa(p, ".wob-toc-item[aria-current]").length, 1);
});

test("the shell showing the frame again and a storage change reread the config without moving the user", async () => {
  let snapshot = snap();
  const parent = parentWin();
  const p = open({ parent, routes: { "GET /api/config/snapshot": () => snapshot } });
  await flush();
  assert.equal(chapter(p), "vrm");
  snapshot = snap([{ key: DONE, value: true }, { key: PACK, value: "a" }, { key: LEVEL, value: "avatar" }]);
  const before = reads(p, "/api/config/snapshot");
  p.message({ wsShell: "shown", shown: false }, parent);
  assert.equal(reads(p, "/api/config/snapshot"), before, "hiding does not read");
  p.message({ wsShell: "shown", shown: true }, parent);
  await flush();
  assert.equal(reads(p, "/api/config/snapshot"), before + 2, "both global and project snapshots refresh");
  assert.equal(badge(p).getAttribute("data-state"), "done");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done");
  assert.equal(chapter(p), "vrm", "revalidation only redraws the marks");
  assert.equal(p.storage.get("ws.onboarding.done"), "1");

  snapshot = snap();
  p.win.dispatchEvent({ type: "storage", key: "unrelated" });
  assert.equal(reads(p, "/api/config/snapshot"), before + 2, "an unrelated key is ignored");
  p.win.dispatchEvent({ type: "storage", key: "ws.onboarding.done" });
  await flush();
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|2,3");
  p.message({ wsShell: "shown", shown: true }, {}, p.win.location.origin);
  p.message({ wsShell: "shown", shown: true }, parent, "http://evil.example");
  assert.equal(reads(p, "/api/config/snapshot"), before + 4, "a message from anything but the parent is ignored");
});

test("the shell closing Settings rereads the config and harnesses and redraws an open Companion chapter", async () => {
  let snapshot = snap();
  let packs = [{ id: "a", name: "Aria", renderer: "vrm" }];
  const parent = parentWin();
  const p = open({ parent, routes: { "GET /api/config/snapshot": () => snapshot, "/api/companion/packs": () => ({ packs }) } });
  await flush();
  assert.equal(chapter(p), "vrm");
  assert.equal(q(p, `[data-onboarding-level=avatar]`).getAttribute("aria-checked"), "false");
  const cfg = reads(p, "/api/config/snapshot"), status = reads(p, "/api/account/status");
  snapshot = snap([{ key: PACK, value: "a" }, { key: LEVEL, value: "avatar" }]);
  p.message({ wsShell: "settings-closed" }, parent);
  await flush();
  assert.equal(reads(p, "/api/config/snapshot"), cfg + 2, "the config is read again");
  assert.equal(reads(p, "/api/account/status"), status + 1, "and the harness readiness with it");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done");
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|3,3");
  assert.equal(chapter(p), "vrm", "the user stays where they were");
  assert.equal(q(p, `[data-onboarding-level=avatar]`).getAttribute("aria-checked"), "true", "the open chapter shows the new value");
  assert.equal(q(p, ".wob-pack[data-pack=a]").getAttribute("data-active"), "1");
  snapshot = snap([{ key: DONE, value: true }, { key: PACK, value: "a" }, { key: LEVEL, value: "avatar" }]);
  p.message({ wsShell: "settings-closed" }, {});
  await flush();
  assert.equal(reads(p, "/api/config/snapshot"), cfg + 2, "only the parent shell is heard");
});

test("a Home opened in a background tab starts unseen: a sign-in polls only once the tab is shown", async () => {
  const state = { sign: { state: "idle" } };
  const p = open({
    routes: {
      "/api/account/status": () => ({ harness_auth: [{ harness: "agy", available: true, auth_required: true, sign_in: state.sign }] }),
      "POST /api/account/harness-auth/start": () => { state.sign = { state: "starting", attempt: "a1" }; return { attempt: "a1", state: "starting" }; }
    },
    build: (doc) => { doc.visibilityState = "hidden"; }
  });
  await flush();
  assert.equal(NS(p).controller().seen, false);
  NS(p).open("harness");
  q(p, ".wob-card[data-harness=agy] .wob-primary").click();
  await flush();
  assert.deepEqual(p.clock.intervals(), [], "no poll while the tab was never shown");
  p.doc.visibilityState = "visible";
  p.doc.dispatchEvent({ type: "visibilitychange" });
  await flush();
  assert.equal(NS(p).controller().seen, true);
  assert.deepEqual(p.clock.intervals(), [900], "the pending attempt polls once the tab is shown");
});

test("a Companion write still checks Companion when the config snapshot could not be read", async () => {
  const p = open({ routes: {
    "GET /api/config/snapshot": { status: 500, body: { error: "down" } },
    "/api/companion/packs": { packs: [{ id: "a", name: "Aria", renderer: "vrm" }] }
  } });
  await flush();
  NS(p).open("vrm");
  await flush();
  assert.equal(chapter(p), "vrm");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo");
  q(p, "[data-onboarding-level=avatar]").click();
  await flush();
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo", "avatar without a pack is not done");
  q(p, "[data-onboarding-use=a]").click();
  await flush();
  assert.deepEqual(sets(p).slice(-2), [{ scope: "global", key: PACK, value: "a" }, { scope: "global", key: LEVEL, value: "avatar" }]);
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done", "the facts follow the write");
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|2,3");
});

function signInRig() {
  const state = { sign: { state: "idle" }, required: true };
  const parent = parentWin();
  const p = open({
    parent,
    routes: {
      "/api/account/status": () => ({ harness_auth: [{ harness: "agy", available: true, auth_required: state.required, sign_in: state.sign }], pi_runtime: { installed: true, version: "1.2.0" } }),
      "POST /api/account/harness-auth/start": () => { state.sign = { state: "starting", attempt: "a1" }; return { attempt: "a1", state: "starting" }; },
      "POST /api/account/harness-auth/complete": { ok: true },
      "POST /api/account/harness-auth/cancel": { ok: true }
    }
  });
  const signIn = async () => { await flush(); NS(p).open("harness"); q(p, ".wob-card[data-harness=agy] .wob-primary").click(); await flush(); };
  return { p, state, signIn, parent };
}

test("agy signs in inside the card, polling every 900ms only while the attempt is pending", async () => {
  const { p, state, signIn } = signInRig();
  await flush();
  NS(p).open("harness");
  assert.deepEqual(p.clock.intervals(), [], "no poll before a sign-in");
  assert.match(q(p, "[data-onboarding-pi]").text(), /pi_installed\|1\.2\.0/);
  await signIn();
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
  p.clock.advance(900);
  await flush();
  assert.equal(q(p, ".wob-paste"), form, "an unchanged attempt keeps the paste field");
  form.dispatchEvent({ type: "submit" });
  await flush();
  assert.deepEqual(p.log.find((c) => c.url === "/api/account/harness-auth/complete").body, { harness: "agy", attempt: "a1", input: "code-42" });
  state.sign = { state: "succeeded", attempt: "a1" };
  state.required = false;
  p.clock.advance(900);
  await flush();
  assert.deepEqual(p.clock.intervals(), [], "the poll stops on a terminal state");
  assert.equal(q(p, ".wob-card[data-harness=agy]").getAttribute("data-state"), "ready");
  assert.match(q(p, ".wob-card[data-harness=agy] .wob-feedback").text(), /signin_done/);
  const polls = reads(p, "/api/account/status");
  p.clock.advance(9000);
  await flush();
  assert.equal(reads(p, "/api/account/status"), polls, "no request after the attempt");
});

test("a failed sign-in stops polling and shows the reason; Cancel stops it too", async () => {
  const { p, state, signIn } = signInRig();
  await signIn();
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

test("the sign-in poll pauses while the tab is hidden or the shell hides the frame, and resumes only when pending", async () => {
  const { p, state, signIn, parent } = signInRig();
  await signIn();
  assert.deepEqual(p.clock.intervals(), [900]);
  const hide = (v) => { p.doc.visibilityState = v; p.doc.dispatchEvent({ type: "visibilitychange" }); };
  hide("hidden");
  assert.deepEqual(p.clock.intervals(), [], "a hidden tab clears the poll");
  const polls = reads(p, "/api/account/status");
  p.clock.advance(9000);
  await flush();
  assert.equal(reads(p, "/api/account/status"), polls, "nothing is read while hidden");
  hide("visible");
  await flush();
  assert.deepEqual(p.clock.intervals(), [900], "the pending attempt resumes");
  assert.equal(reads(p, "/api/account/status"), polls + 1, "with an immediate read");
  p.message({ wsShell: "shown", shown: false }, parent);
  assert.deepEqual(p.clock.intervals(), [], "the shell hiding the frame clears it too");
  p.message({ wsShell: "shown", shown: true }, parent);
  await flush();
  assert.deepEqual(p.clock.intervals(), [900]);
  state.sign = { state: "succeeded", attempt: "a1" };
  state.required = false;
  p.clock.advance(900);
  await flush();
  assert.deepEqual(p.clock.intervals(), []);
  hide("hidden");
  hide("visible");
  await flush();
  assert.deepEqual(p.clock.intervals(), [], "a finished attempt does not poll again");
});

test("leaving Harnesses or unmounting mid sign-in clears the poll, observer, and listeners", async () => {
  const { p, signIn } = signInRig();
  await signIn();
  p.clock.advance(900);
  await flush();
  assert.deepEqual(p.clock.intervals(), [900]);
  q(p, ".wob-next").click();
  assert.deepEqual(p.clock.intervals(), [], "a chapter change clears the timer");
  q(p, ".wob-back").click();
  await flush();
  assert.deepEqual(p.clock.intervals(), [900], "back on Harnesses the pending attempt resumes polling");
  assert.equal(p.doc.observers.length, 1);
  ["pagehide", "message", "storage"].forEach((ev) => assert.equal(p.win.listenerCount(ev), 1, ev));
  assert.equal(p.doc.listenerCount("visibilitychange"), 1);
  NS(p).unmount();
  assert.equal(p.clock.count(), 0, "no timer survives");
  assert.equal(p.doc.observers.length, 0);
  ["pagehide", "message", "storage"].forEach((ev) => assert.equal(p.win.listenerCount(ev), 0, ev));
  assert.equal(p.doc.listenerCount("visibilitychange"), 0);
  assert.equal(q(p, ".wob"), null);
  assert.equal(q(p, ".dlanding").getAttribute("data-onboarding"), null);
});

test("the landing re-rendering remounts through the grid observer", async () => {
  const p = open();
  await flush();
  const grid = q(p, "#grid");
  q(p, ".dlanding").remove();
  p.observe();
  assert.equal(q(p, ".wob"), null);
  grid.appendChild(landing(p.doc));
  p.observe();
  await flush();
  assert.equal(q(p, ".dlanding").getAttribute("data-onboarding"), "card");
  assert.equal(chapter(p), "vrm");
});

test("Companion explains itself and offers off/messenger/avatar; below avatar the cast stays one dimmed, inert note", async () => {
  const p = open();
  await flush();
  assert.equal(chapter(p), "vrm");
  assert.deepEqual(qa(p, ".wob-feat").map((f) => f.getAttribute("data-feature")), ["chat", "avatar", "guide"]);
  const seg = (v) => q(p, `[data-onboarding-level=${v}]`);
  assert.deepEqual(qa(p, "[data-onboarding-level]").map((b) => b.getAttribute("data-onboarding-level")), ["off", "messenger", "avatar"]);
  assert.equal(seg("messenger").getAttribute("role"), "radio");
  assert.equal(seg("off").getAttribute("aria-checked"), "true");
  assert.equal(seg("messenger").getAttribute("aria-checked"), "false");
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "off");
  assert.match(q(p, ".wob-tier[data-tier=enable]").text(), /vrm\.off_note/);
  const optIn = q(p, ".wob-tier[data-tier=avatar]");
  assert.equal(optIn.getAttribute("data-dim"), "1");
  assert.equal(optIn.hasAttribute("inert"), true);
  assert.equal(optIn.getAttribute("aria-disabled"), "true");
  assert.match(optIn.text(), /vrm\.off_cast_note/);
  assert.equal(!!q(p, ".wob-tier[data-tier=official]"), false, "the cast stays collapsed");
  assert.equal(!!q(p, ".wob-tier[data-tier=byo]"), false, "the upload stays collapsed");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo", "off leaves the step unfinished");

  seg("messenger").click();
  await flush();
  assert.deepEqual(sets(p), [{ scope: "global", key: LEVEL, value: "messenger" }]);
  assert.equal(seg("messenger").getAttribute("aria-checked"), "true");
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "messenger");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done", "messenger finishes the step at once");
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|3,3");
  const ready = q(p, "[data-onboarding-ready=messenger]");
  assert.ok(ready, "messenger confirms with quick links");
  assert.equal(!!q(p, "[data-onboarding-open-messenger]"), false, "an unframed Home has no shell to open the Messenger in");
  assert.ok(q(p, "[data-onboarding-persona]"));
  assert.match(q(p, ".wob-tier[data-tier=avatar]").text(), /vrm\.messenger_cast_note/);
  assert.equal(q(p, ".wob-tier[data-tier=avatar]").hasAttribute("inert"), true, "the cast stays muted at the messenger level");
  assert.deepEqual(plain(p.channels.map((c) => c.sent[0])), [{ type: "companion-packs-changed", pack: "" }]);

  seg("avatar").click();
  await flush();
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "global", key: LEVEL, value: "avatar" });
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "avatar");
  assert.equal(!!q(p, ".wob-tier[data-tier=avatar]"), false);
  assert.equal(q(p, ".wob-tier[data-tier=official]").hasAttribute("inert"), false, "avatar expands the official cast");
  assert.ok(q(p, ".wob-tier[data-tier=official]").querySelector(".wob-castcard[data-cast=byo]"), "and the upload beside it");
  assert.match(q(p, ".wob-tier[data-tier=enable]").text(), /vrm\.avatar_note/);
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo", "avatar without a pack is not done yet");

  seg("off").click();
  await flush();
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "global", key: LEVEL, value: "off" });
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo");
  assert.equal(sets(p).some((b) => b.key === ENABLED), false, "the step never writes the legacy enabled flag");
  assert.equal(p.log.some((c) => /brain|warm/.test(c.url)), false, "the chapter never wakes the companion brain");
});

test("an older daemon's enabled flag opens the chapter at the avatar level", async () => {
  const p = open({ routes: { "GET /api/config/snapshot": snap([{ key: ENABLED, value: true }]) } });
  await flush();
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "avatar");
  assert.equal(q(p, "[data-onboarding-level=avatar]").getAttribute("aria-checked"), "true");
  assert.equal(NS(p).vrm.readLevel("messenger", true), "messenger", "a stored level wins");
  assert.equal(NS(p).vrm.readLevel(undefined, "true"), "avatar");
  assert.equal(NS(p).vrm.readLevel(undefined, false), "off");
});

test("a framed Home's messenger confirmation asks the shell to open the Messenger", async () => {
  const parent = { posted: [], WsShell: {}, location: { search: "" }, postMessage(m) { this.posted.push(plain(m)); } };
  let opened = "";
  const p = open({ frame: true, parent, routes: { "GET /api/config/snapshot": snap([{ key: LEVEL, value: "messenger" }]) }, build: (doc, win) => { win.wsOpenSettings = (href) => { opened = href; }; } });
  await flush();
  NS(p).open("vrm");
  await flush();
  q(p, "[data-onboarding-open-messenger]").click();
  assert.deepEqual(parent.posted.filter((m) => m.op === "open-messenger").map((m) => [m.wsShell, m.op]), [["onboarding", "open-messenger"]]);
  q(p, "[data-onboarding-persona]").click();
  assert.equal(opened, "/settings?section=companion_soul");
});

const ON = { "GET /api/config/snapshot": snap([{ key: LEVEL, value: "avatar" }]) };
const fetches = (p, url) => p.log.filter((c) => c.method === "POST" && c.url === url).map((c) => c.body);

test("Official cast: an empty catalog gets an honest note beside the bring-your-own card", async () => {
  const p = open({ routes: Object.assign({ "POST /api/companion/sources/fetch": { listing: { source: "official", kind: "remote", official: true, packs: [], errors: [] } } }, ON) });
  await flush();
  const get = q(p, "[data-onboarding-official]");
  assert.equal(get.disabled, false);
  assert.equal(fetches(p, "/api/companion/sources/fetch").length, 0, "the source is checked only on a click");
  get.click();
  assert.equal(q(p, "[data-onboarding-official-note]").getAttribute("data-onboarding-official-note"), "checking");
  await flush();
  assert.deepEqual(fetches(p, "/api/companion/sources/fetch"), [{ source: "official" }]);
  assert.equal(fetches(p, "/api/companion/sources/install").length, 0);
  const note = q(p, "[data-onboarding-official-note]");
  assert.equal(note.getAttribute("data-onboarding-official-note"), "empty");
  assert.equal(note.className, "wob-note", "not an error");
  assert.equal(note.textContent, "js.onboarding.vrm.official_empty");
  assert.equal(q(p, "[data-onboarding-official]").disabled, true);
  assert.deepEqual(qa(p, ".wob-castcard").map((c) => c.getAttribute("data-cast")), ["official", "byo"], "two cards, no placeholder");
  assert.equal(q(p, "[data-onboarding-byo]").disabled, false, "your own .vrm still works");
});

test("Official cast installs the first official pack and turns the companion on with it", async () => {
  let packs = [];
  const p = open({ routes: Object.assign({
    "/api/companion/packs": () => ({ packs }),
    "POST /api/companion/sources/fetch": { listing: { packs: [{ id: "x", status: "manual" }, { id: "wren", name: "Wren", status: "available" }] } },
    "POST /api/companion/sources/install": () => { packs = [{ id: "wren", name: "Wren", renderer: "vrm" }]; return { listing: { packs: [{ id: "wren", status: "installed", installed: true }] } }; }
  }, ON) });
  await flush();
  q(p, "[data-onboarding-official]").click();
  await flush();
  assert.deepEqual(fetches(p, "/api/companion/sources/install"), [{ source: "official", ids: ["wren"] }], "a hand-made directory is passed over");
  assert.deepEqual(sets(p), [{ scope: "global", key: PACK, value: "wren" }, { scope: "global", key: LEVEL, value: "avatar" }]);
  assert.equal(q(p, ".wob-castcard[data-cast=official]").getAttribute("data-state"), "done");
  assert.equal(q(p, "[data-onboarding-official]").textContent, "js.onboarding.vrm.in_use");
  assert.equal(q(p, "[data-onboarding-official]").disabled, true);
  assert.equal(q(p, "[data-onboarding-byo]").textContent, "js.onboarding.vrm.byo_apply");
  assert.match(q(p, "[data-onboarding-ready=avatar]").text(), /ready\|Wren/);
  assert.equal(q(p, ".wob-pack[data-pack=wren]").getAttribute("data-active"), "1");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done");
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|3,3");
  assert.deepEqual(plain(p.channels.map((c) => [c.name, c.sent[0], c.closed])), [["ws-companion-packs", { type: "companion-packs-changed", pack: "wren" }, true]]);
  q(p, "[data-onboarding-level=messenger]").click();
  await flush();
  // (a boolean: a failing assert would otherwise inspect the whole fake tree)
  assert.equal(!!q(p, "[data-onboarding-ready=avatar]"), false, "leaving the avatar level retracts \"Wren is your companion now\"");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done", "messenger is still done");
  q(p, "[data-onboarding-level=avatar]").click();
  await flush();
  assert.match(q(p, "[data-onboarding-ready=avatar]").text(), /ready\|Wren/, "back at the avatar level the picked pack still answers");
});

test("an official source failure shows its reason and leaves the button usable", async () => {
  const p = open({ routes: Object.assign({ "POST /api/companion/sources/fetch": { status: 502, body: { error: "offline" } } }, ON) });
  await flush();
  q(p, "[data-onboarding-official]").click();
  await flush();
  const note = q(p, "[data-onboarding-official-note]");
  assert.equal(note.getAttribute("data-onboarding-official-note"), "error");
  assert.equal(note.getAttribute("role"), "alert");
  assert.equal(note.textContent, "offline");
  assert.equal(q(p, "[data-onboarding-official]").disabled, false);
  const NSv = NS(p).vrm;
  assert.equal(NSv.officialPick({ packs: [{ id: "a", status: "manual" }] }), null);
  assert.equal(NSv.installedPack({ listing: { packs: [{ id: "a", installed: true, error: "disk" }] } }, "a"), false);
});

test("Bring your own .vrm validates, imports a file dropped on its card, keeps the highlight over children, and links Settings", async () => {
  let packs = [], opened = "";
  const p = open({
    routes: Object.assign({
      "/api/companion/packs": () => ({ packs }),
      "POST /api/companion/packs/import-vrm": () => { packs = [{ id: "alice", name: "Alice", renderer: "vrm" }, { id: "dot", renderer: "sprite" }]; return { id: "alice", name: "Alice" }; }
    }, ON),
    build: (doc, win) => { win.wsOpenSettings = (href) => { opened = href; }; }
  });
  await flush();
  assert.equal(q(p, ".wob-vrm").getAttribute("data-state"), "empty");
  assert.equal(q(p, "[data-onboarding-file]").accept, ".vrm");
  const api = NS(p).controller().stepApi;
  api.handleFile({ name: "notes.txt", size: 10 });
  assert.match(q(p, ".wob-feedback").text(), /invalid_ext/);
  api.handleFile({ name: "big.vrm", size: (32 << 20) + 1 });
  assert.match(q(p, ".wob-feedback").text(), /too_large/);
  const zone = q(p, "[data-onboarding-drop]");
  assert.equal(zone.getAttribute("data-cast"), "byo", "the bring-your-own card takes the drop");
  zone.dispatchEvent({ type: "dragover", dataTransfer: {} });
  assert.equal(zone.getAttribute("data-over"), "1");
  zone.dispatchEvent({ type: "dragleave", relatedTarget: zone.querySelector(".wob-cast-title") });
  assert.equal(zone.getAttribute("data-over"), "1", "moving onto a child keeps the highlight");
  zone.dispatchEvent({ type: "dragleave", relatedTarget: null });
  assert.equal(zone.getAttribute("data-over"), null, "leaving the zone clears it");
  const file = { name: "Alice.vrm", size: 2048 };
  zone.dispatchEvent({ type: "drop", dataTransfer: { files: [file] } });
  assert.match(q(p, ".wob-feedback").text(), /importing\|Alice\.vrm/);
  await flush();
  const imp = p.log.find((c) => c.method === "POST" && c.url.startsWith("/api/companion/packs/import-vrm"));
  assert.equal(imp.url, "/api/companion/packs/import-vrm?name=Alice&filename=Alice.vrm");
  assert.equal(imp.opts.headers["Content-Type"], "model/gltf-binary");
  assert.equal(imp.opts.body, file, "the raw file is the body");
  assert.deepEqual(sets(p), [{ scope: "global", key: PACK, value: "alice" }, { scope: "global", key: LEVEL, value: "avatar" }]);
  assert.match(q(p, "[data-onboarding-ready]").text(), /ready\|Alice/);
  assert.equal(q(p, ".wob-vrm").getAttribute("data-state"), "populated");
  assert.equal(qa(p, ".wob-pack").length, 1, "only VRM packs are listed");
  assert.equal(q(p, "[data-onboarding-byo]").textContent, "js.onboarding.vrm.in_use", "the card that put the pack in place says so");
  q(p, "[data-onboarding-settings=companion]").click();
  assert.equal(opened, "/settings?section=companion_avatars");
});

test("the bring-your-own card shows only at the avatar level and its picker finishes Companion", async () => {
  let packs = [];
  const p = open({ routes: {
    "/api/companion/packs": () => ({ packs }),
    "POST /api/companion/packs/import-vrm": () => { packs = [{ id: "mine", name: "Mine", renderer: "vrm" }]; return { id: "mine", name: "Mine" }; }
  } });
  await flush();
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "off");
  assert.equal(!!q(p, "[data-onboarding-byo]"), false, "off: no upload card");
  assert.equal(q(p, ".wob-tier[data-tier=avatar]").getAttribute("data-dim"), "1", "off: the avatar tier is one muted note");
  q(p, "[data-onboarding-level=messenger]").click();
  await flush();
  assert.equal(!!q(p, "[data-onboarding-byo]"), false, "messenger: no upload card");
  assert.equal(q(p, ".wob-tier[data-tier=avatar]").getAttribute("inert"), "");
  q(p, "[data-onboarding-level=avatar]").click();
  await flush();
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo", "the avatar level waits for a pack");
  assert.equal(!!q(p, ".wob-installed"), false, "no installed packs, no quick-pick list");
  const input = q(p, "[data-onboarding-file]");
  assert.equal(input.accept, ".vrm");
  let picks = 0;
  input.addEventListener("click", () => { picks++; });
  const apply = q(p, "[data-onboarding-byo]");
  assert.equal(apply.textContent, "js.onboarding.vrm.byo_apply");
  apply.click();
  assert.equal(picks, 1, "the pill opens the file picker");
  const file = { name: "Mine.vrm", size: 4096 };
  input.files = [file];
  input.dispatchEvent({ type: "change", target: input });
  await flush();
  const imp = p.log.find((c) => c.method === "POST" && c.url.startsWith("/api/companion/packs/import-vrm"));
  assert.equal(imp.url, "/api/companion/packs/import-vrm?name=Mine&filename=Mine.vrm");
  assert.equal(imp.opts.body, file);
  assert.deepEqual(sets(p).slice(-2), [{ scope: "global", key: PACK, value: "mine" }, { scope: "global", key: LEVEL, value: "avatar" }], "the imported pack is activated");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done");
  assert.equal(q(p, "[data-onboarding-byo]").textContent, "js.onboarding.vrm.in_use");
  assert.equal(q(p, "[data-onboarding-official]").textContent, "js.onboarding.vrm.official_get", "the official card is not the one in use");
});

test("installed packs offer a quick pick", async () => {
  const p = open({ routes: {
    "/api/companion/packs": { packs: [{ id: "a", name: "Aria", renderer: "vrm" }, { id: "b", name: "Bea", renderer: "vrm" }] },
    "GET /api/config/snapshot": snap([{ key: PACK, value: "a" }, { key: LEVEL, value: "avatar" }])
  } });
  await flush();
  assert.equal(chapter(p), "vrm", "all basic items set stays on Companion & Tour until finished");
  assert.equal(q(p, ".wob-pack[data-pack=a]").getAttribute("data-active"), "1");
  assert.equal(q(p, "[data-onboarding-use=a]").disabled, true);
  q(p, "[data-onboarding-use=b]").click();
  await flush();
  assert.equal(q(p, ".wob-pack[data-pack=b]").getAttribute("data-active"), "1");
  assert.deepEqual(sets(p), [{ scope: "global", key: PACK, value: "b" }, { scope: "global", key: LEVEL, value: "avatar" }]);
});

test("a failed completion save keeps the setup unfinished", async () => {
  const p = open({ routes: { "POST /api/config/set": { status: 500, body: { error: "boom" } } } });
  await flush();
  NS(p).open("tour");
  q(p, "[data-onboarding-finish-now]").click();
  await flush();
  assert.equal(p.storage.has("ws.onboarding.done"), false);
  assert.match(q(p, "[data-onboarding-done]").text(), /js\.onboarding\.save_failed/);
  assert.equal(badge(p).getAttribute("data-state"), "progress");
});

test("Chapter 2 workflow controls and one-time browser-locale auto-seed preserve free-form values and never touch cookies", async () => {
  const seeded = open({
    navigator: { languages: ["ko-KR", "en-US"] },
    routes: {
      "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: SEEDED, value: false }, { key: LANG, value: "" }] }
    }
  });
  await flush();
  assert.deepEqual(sets(seeded), [
    { scope: "global", key: LANG, value: "한국어" },
    { scope: "global", key: SEEDED, value: true }
  ], "auto-seed writes autonym from live wsi18n.Languages() and sets dashboard.lang_seeded=true");

  const alreadySet = open({
    navigator: { languages: ["ja-JP"] },
    routes: {
      "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: SEEDED, value: false }, { key: LANG, value: "Korean" }] }
    }
  });
  await flush();
  assert.deepEqual(sets(alreadySet), [{ scope: "global", key: SEEDED, value: true }], "existing free-form workflow.lang is never overwritten");
  NS(alreadySet).open("workflow");
  const langSel = q(alreadySet, '[data-wob-config="workflow.lang"]');
  assert.equal(langSel.value, "Korean", "existing free-form value is preserved in picker");
  assert.equal(qa(alreadySet, '[data-wob-config="workflow.lang"] option[data-lang-code]').length, 11, "all 11 live wsi18n locales are listed");
  q(alreadySet, '[data-wob-config="workflow.prefer_subagent"] [data-wob-choice="off"]').click();
  await flush();
  q(alreadySet, '[data-wob-config="workflow.whiteboard_enabled"] [data-wob-choice="off"]').click();
  await flush();
  assert.deepEqual(sets(alreadySet).slice(-2), [
    { scope: "global", key: "workflow.prefer_subagent", value: "off" },
    { scope: "global", key: "workflow.whiteboard_enabled", value: "off", selectors: { harness: "*" } }
  ]);
});

test("Chapter 4 interactive diagram and lazy tier-routing renderer mount cleanly without duplicating agents.tier", async () => {
  let renderedCtx = null;
  const p = open({
    build: (doc, win) => {
      win.WsSettingsTierRouting = {
        render(ctx) {
          renderedCtx = ctx;
          return h(doc, "section.sgroup.tr-card[data-mock-tr=1]");
        }
      };
    }
  });
  await flush();
  NS(p).open("tier-routing");
  await flush();
  assert.ok(q(p, '[data-wob-rt-diagram="1"]'));
  q(p, '[data-wob-scenario="review"]').click();
  assert.match(q(p, ".wob-rt-flow").text(), /review:medium/);
  assert.ok(q(p, '[data-mock-tr="1"]'), "single-source WsSettingsTierRouting.render mounted");
  assert.equal(renderedCtx.scope, "global");
  assert.equal(renderedCtx.entry.key, "agent.tier_routing");
  q(p, '[data-wob-goto-harness="1"]').click();
  assert.equal(chapter(p), "harness");
});

test("Chapter 5 compaction modes and shared WsCompactionWidget preserve untouched legacy siblings", async () => {
  const p = open({
    routes: {
      "GET /api/config/snapshot": {
        entries: [
          { key: DONE, value: false },
          { key: LANG, value: "English" },
          { key: "compaction.lead_mode", value: "ws", selectors: { harness: "*" } },
          { key: "compaction.worker_mode", value: "ws", selectors: { harness: "*" } },
          { key: "compaction.summary_mode", value: "self", selectors: { harness: "*" } },
          { key: "compaction.lead_advisory", value: "70%|180k", selectors: { harness: "*" } },
          { key: "compaction.lead_hard", value: "85%|300k", selectors: { harness: "*" } },
          { key: "compaction.worker_advisory", value: "70%|200k", selectors: { harness: "*" } },
          { key: "compaction.worker_hard", value: "80%|500k", selectors: { harness: "*" } }
        ]
      }
    }
  });
  await flush();
  NS(p).open("compaction");
  await flush();
  assert.ok(q(p, '[data-cmp-widget="1"]'), "shared WsCompactionWidget renders inside Ch. 5");
  q(p, '[data-wob-config="compaction.lead_mode"] [data-wob-choice="native"]').click();
  await flush();
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "global", key: "compaction.lead_mode", value: "native", selectors: { harness: "*" } });
  const softInput = q(p, '[data-cmp-kind="soft"] .cmp-num-input');
  softInput.value = "160";
  softInput.dispatchEvent({ type: "blur" });
  await flush();
  const writes = sets(p).slice(-1);
  assert.deepEqual(writes, [{ scope: "global", key: "compaction.lead_advisory", value: "70%|160k", selectors: { harness: "*" } }], "only the edited threshold key is saved, leaving legacy lead_hard untouched");
});

test("Chapters 6 and 7 write project-scoped worktree and review controls and disable gracefully when unavailable", async () => {
  const p = open({
    routes: {
      "GET /api/config/snapshot": (url) => {
        if (url.includes("scope=project")) {
          return {
            entries: [
              { key: "worktree_pool", value: "$(GitRoot)/../pool" },
              { key: "worktree.nudge_stale_days", type: "integer", value: 7 },
              { key: "worktree.nudge_preserved_gb", type: "integer", value: 2 },
              { key: "worktree.profile.build", value: {} },
              { key: "sage_review_design", value: "off" },
              { key: "sage_review", value: "auto" },
              { key: "ticket_review_auto_ack", value: "off" },
              { key: "review_phase", value: "lite" },
              { key: "review.watermark_mode", value: "require" },
              { key: "review.watermark_merges", type: "integer", value: 10 },
              { key: "review.watermark_lines", type: "integer", value: 5000 }
            ]
          };
        }
        return snap();
      }
    }
  });
  await flush();
  NS(p).open("worktree");
  assert.match(q(p, ".wob-profile-chips").text(), /build/);
  const stale = q(p, '[data-wob-config="worktree.nudge_stale_days"]');
  stale.value = "14";
  stale.dispatchEvent({ type: "blur" });
  await flush();
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "project", key: "worktree.nudge_stale_days", value: 14 });

  NS(p).open("review-gates");
  q(p, '[data-wob-config="sage_review_design"] [data-wob-choice="ask"]').click();
  await flush();
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "project", key: "sage_review_design", value: "ask" });

  const noProj = open({
    routes: {
      "GET /api/config/snapshot": (url) => (url.includes("scope=project") ? { status: 404, body: { error: "unavailable" } } : snap())
    }
  });
  await flush();
  NS(noProj).open("worktree");
  assert.ok(q(noProj, '[data-wob-project-unavailable="1"]'));
  assert.equal(q(noProj, '[data-wob-config="worktree_pool"]').disabled, true);
});

test("budgets: every onboarding source stays under 40,960 bytes and keeps literal i18n keys", () => {
  const files = [
    "dashboard-onboarding.js", "dashboard-onboarding-tiers.js", "dashboard-onboarding-harness.js",
    "dashboard-onboarding-workflow.js", "dashboard-vrm-discovery.js", "dashboard-onboarding-vrm.js",
    "dashboard-onboarding-tour.js", "dashboard-onboarding-routing.js", "dashboard-onboarding-advanced.js",
    "dashboard-onboarding.css", "dashboard-onboarding-hub.css", "dashboard-home-rail.css",
    "shell.js", "dashboard-daemon-guide-intro.js"
  ];
  files.forEach((f) => assert.ok(Buffer.byteLength(read(f)) < 40960, f));
  const js = files.filter((f) => /onboarding.*\.js$/.test(f)).map(read).join("\n");
  assert.doesNotMatch(js, /"js\.onboarding\.[a-z0-9_.]*"\s*\+/, "no concatenated i18n keys");
  // Home frames ship every js.* key except js.settings.* (frame_assets.go), so
  // the card speaks only its own keys.
  assert.doesNotMatch(js, /"js\.settings\./, "no js.settings.* key reaches the Home card");
  assert.doesNotMatch(js, /js\.onboarding\.(skip|replay|banner)/, "no Skip, Replay, or banner");
  assert.doesNotMatch(js, /\bsleep\(/, "no sleep helper");
  assert.equal((js.match(/setInterval\(/g) || []).length, 1, "the only interval is the sign-in poll");
  const order = fs.readFileSync(path.join(__dirname, "..", "pages.go"), "utf8");
  const at = (n) => order.indexOf("\"" + n + "\"");
  ["tiers", "harness", "workflow", "vrm", "tour", "routing", "advanced"].forEach((m) =>
    assert.ok(at("dashboard-onboarding-" + m + ".js") > 0 && at("dashboard-onboarding-" + m + ".js") < at("dashboard-onboarding.js"), m + " loads before the orchestrator")
  );
  assert.ok(at("dashboard-onboarding.css") < at("dashboard-onboarding-hub.css"), "hub CSS loads after base onboarding CSS");
  assert.ok(at("dashboard-onboarding-hub.css") < at("dashboard-home-rail.css"), "the Home rail rules load after the hub's");
});
