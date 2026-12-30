"use strict";
// Unit tests for the Home tutorial hub (dashboard-onboarding*.js).
// Tour/release notes have separate suites; browser: onboarding*.browser.cjs.
require("./onboarding-weather.test.cjs");
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { h, page, flush, read, ONBOARDING_FILES } = require("./onboarding-fake-dom.cjs");

const { DONE, PACK, ENABLED, LEVEL, LANG, SEEDED, CHAPTER_IDS, routes, landing, railWorkspace, parentWin, open, NS, q, qa, plain, sets, chapter, item, badge, reads, snap } = require("./onboarding-test-helpers.cjs");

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

test("LAN Home mounts only harness cards and reads only projected status", async () => {
  const url = "/api/account/harness-auth/status";
  const lan = open({ local: false, search: "?onboarding=1", routes: {
    [url]: { providers: [{ harness: "codex", available: true, status: "unknown" }] }
  } });
  await flush();
  assert.equal(chapter(lan), "harness");
  assert.equal(q(lan, ".wob-card[data-harness=codex]").getAttribute("data-state"), "unknown");
  assert.equal(q(lan, ".wob-toc, .p0-host, .wob-pi, .wob-settings-link, [data-onboarding-tier-toggle], [data-onboarding-tour-section]"), null);
  NS(lan).open("tour");
  lan.win.dispatchEvent({ type: "storage", key: NS(lan).cacheKey });
  await flush();
  assert.equal(chapter(lan), "harness");
  assert.deepEqual(lan.log.map(c => [c.method, c.url]), [["GET", url]]);
  NS(lan).unmount();
  assert.equal(q(lan, ".wob"), null);
});

test("the local shell arms the tour runner and Home marks the rail docked", () => {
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

test("the card draws at once beside the logo with a two-group 7-chapter TOC and Release Notes slots", async () => {
  const p = open();
  const land = q(p, ".dlanding");
  assert.equal(land.getAttribute("data-onboarding"), "card");
  assert.equal(land.children[1].getAttribute("data-onboarding"), "stage");
  assert.ok(q(p, ".wob-stage .wob[data-onboarding=card]"));
  assert.equal(q(p, '[data-wob-slot="release-notes"]').hidden, true, "slot hidden before fetch");
  assert.equal(q(p, '[data-wob-slot="release-notes-badge"]').hidden, true, "badge hidden before fetch");
  assert.equal(!!q(p, ".dguide"), false);
  assert.deepEqual(qa(p, ".wob-toc-item").map((b) => b.getAttribute("data-chapter")), CHAPTER_IDS);
  assert.deepEqual(qa(p, ".wob-toc-list").map((l) => [l.getAttribute("data-group"), l.children.length]), [["basic", 3], ["advanced", 4]]);
  assert.equal(q(p, ".wob-loading").getAttribute("role"), "status");
  assert.equal(q(p, ".wob-foot").hidden, true);
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|0,3");
  await flush();
  assert.equal(q(p, '[data-wob-slot="release-notes"]').hidden, true, "side card starts collapsed on wide after fetch");
  assert.equal(q(p, '[data-wob-slot="release-notes-badge"]').hidden, false, "badge shows on wide after fetch");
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

const introManifest = "/api/onboarding/intro/manifest";

// Exercise the built player through the real controller. Keep the manifest
// pending so each disposal can be observed at its AbortSignal.
function introHome(overrides, search = "") {
  const pending = [];
  const p = page({
    search,
    files: ["workflow-mode-ui-classic.mjs", "onboarding-intro-classic.mjs", ...ONBOARDING_FILES],
    build(doc, win) {
      win.AbortController = AbortController;
      const create = doc.createElement.bind(doc);
      doc.createElement = (tag) => {
        const node = create(tag);
        node.append = (...children) => children.forEach((child) => node.appendChild(child));
        node.replaceChildren = (...children) => { node.textContent = ""; node.append(...children); };
        return node;
      };
      doc.body.appendChild(h(doc, "main#grid.dgrid", [landing(doc)]));
    },
    routes: routes({
      [introManifest]: (_url, opts) => new Promise((resolve) => pending.push({ signal: opts.signal, resolve })),
      ...overrides
    })
  });
  return { p, pending };
}

test("Intro wins over late Home initialization, stays unnumbered and starts setup at step one", async () => {
  let finish;
  const { p, pending } = introHome({
    "GET /api/config/snapshot": () => new Promise((resolve) => { finish = resolve; })
  }, "?onboarding=1");
  assert.equal(chapter(p), "harness");
  assert.equal(reads(p, introManifest), 0);
  const intro = q(p, ".wob-toc-intro");
  assert.equal(intro.shownInTree(), true);
  assert.equal(intro.nextSibling, q(p, ".wob-toc-groups"));
  assert.equal(intro.hasAttribute("data-chapter"), false);
  intro.click();
  const loading = q(p, ".wob-body .wob-intro-loading");
  assert.ok(loading);
  intro.click();
  assert.equal(pending.length, 1);
  finish({ ...snap(), modes: [{ id: "wsflow" }], global_workflow_mode: { source_scope: "builtin" } });
  await flush();
  assert.equal(q(p, ".wob-intro-loading"), loading);
  assert.equal(q(p, ".wob[data-intro]").getAttribute("data-view"), "hub");
  assert.equal(chapter(p), null);
  assert.equal(intro.getAttribute("aria-current"), "page");
  assert.equal(qa(p, ".wob-toc-item[aria-current]").length, 0);
  assert.deepEqual(qa(p, ".wob-toc-item").map((b) => b.getAttribute("data-chapter")), CHAPTER_IDS);
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|2,3");
  assert.equal(q(p, ".wob-crumb").textContent, "js.onboarding.intro.crumb");
  assert.equal(q(p, ".wob-foot").hidden, true);
  assert.equal(q(p, ".wob-intro-note").shownInTree(), true);
  q(p, ".wob-intro-foot .wob-primary").click();
  assert.equal(chapter(p), "harness");
  assert.equal(q(p, ".wob[data-intro]"), null);
  assert.equal(intro.hasAttribute("aria-current"), false);
  assert.equal(item(p, "harness").getAttribute("aria-current"), "step");
  assert.equal(q(p, ".wob-intro-foot").hidden, true);
  assert.equal(q(p, ".wob-foot").hidden, false);
  assert.equal(pending[0].signal.aborted, true);
  pending[0].resolve({ status: 503 });
  await flush();
  assert.equal(q(p, ".wob-intro"), null);
  q(p, ".wob-next").click();
  assert.equal(chapter(p), "workflow");
});

test("Intro survives mode and settings refreshes and releases its request and watcher on navigation", async () => {
  let snapshot = snap();
  const { p, pending } = introHome({ "GET /api/config/snapshot": () => snapshot });
  await flush();
  assert.equal(chapter(p), "vrm");
  assert.equal(reads(p, introManifest), 0);
  const controller = NS(p).controller();
  const intro = q(p, ".wob-toc-intro");
  intro.click();
  const root = q(p, ".wob-intro");
  assert.ok(root);
  assert.equal(controller.watchers.length, 1);
  snapshot = {
    ...snap(), modes: [{ id: "vanilla", hidden_tutorial_chapters: ["worktree", "review-gates"] }],
    global_workflow_mode: { configured_mode: "vanilla", source_scope: "global" }
  };
  await controller.revalidate();
  await controller.settingsClosed();
  assert.equal(item(p, "worktree"), null);
  assert.equal(q(p, ".wob-intro"), root);
  assert.equal(intro.getAttribute("aria-current"), "page");
  assert.equal(pending.length, 1);
  assert.equal(pending[0].signal.aborted, false);

  item(p, "workflow").click();
  assert.equal(chapter(p), "workflow");
  assert.equal(pending[0].signal.aborted, true);
  assert.equal(controller.watchers.length, 0);
  intro.click();
  NS(p).open("tour");
  assert.equal(chapter(p), "vrm");
  assert.equal(pending[1].signal.aborted, true);
  intro.click();
  q(p, ".wob-mode-switch").click();
  assert.equal(q(p, ".wob").getAttribute("data-view"), "page0");
  assert.equal(q(p, ".wob[data-intro]"), null);
  assert.equal(pending[2].signal.aborted, true);
  q(p, ".p0-back").click();
  intro.click();
  NS(p).unmount();
  assert.equal(pending[3].signal.aborted, true);
  assert.equal(q(p, ".wob-stage"), null);
  assert.equal(p.doc.observers.length, 0);
  assert.equal(p.doc.listenerCount("visibilitychange"), 0);
});

test("the Page 0 language seed completing after Intro opens cannot navigate to a setup step", async () => {
  let finishSeed;
  const snapshot = {
    ...snap([{ key: SEEDED, value: false }]),
    modes: [{ id: "wsflow" }], global_workflow_mode: { configured_mode: "wsflow", source_scope: "builtin" }
  };
  const { p, pending } = introHome({
    "GET /api/config/snapshot": () => snapshot,
    "POST /api/config/set": (_url, opts) => {
      if (JSON.parse(opts.body).key === SEEDED) return new Promise((resolve) => { finishSeed = resolve; });
      snapshot.global_workflow_mode.source_scope = "global";
      return { ok: true };
    }
  });
  await flush();
  assert.equal(q(p, ".wob").getAttribute("data-view"), "page0");
  assert.equal(q(p, ".wob-toc-intro").shownInTree(), false);
  q(p, "[data-workflow-mode-card=wsflow]").click();
  await flush();
  assert.equal(q(p, ".wob-toc-intro").shownInTree(), true);
  q(p, ".wob-toc-intro").click();
  finishSeed({ ok: true });
  await flush();
  assert.ok(q(p, ".wob-intro-loading"));
  assert.equal(pending[0].signal.aborted, false);
  NS(p).unmount();
});

test("the shell showing the frame again and a storage change reread the config without moving the user", async () => {
  let snapshot = snap();
  const parent = parentWin();
  const p = open({
    parent,
    build: (doc) => { doc.body.appendChild(railWorkspace(doc, "ws-1", "wt-1", "Alpha")); },
    routes: { "GET /api/config/snapshot": () => snapshot }
  });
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
  const p = open({
    parent,
    build: (doc) => { doc.body.appendChild(railWorkspace(doc, "ws-1", "wt-1", "Alpha")); },
    routes: { "GET /api/config/snapshot": () => snapshot, "/api/companion/packs": () => ({ packs }) }
  });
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
  assert.equal(p.doc.observers.length, 2);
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
  assert.equal(q(alreadySet, '[data-wob-config="workflow.prefer_subagent"] [data-wob-choice="on"]').getAttribute("aria-checked"), "true", "unset preference defaults to on");
  q(alreadySet, '[data-wob-config="workflow.prefer_subagent"] [data-wob-choice="off"]').click();
  await flush();
  assert.equal(q(alreadySet, '[data-wob-config="workflow.whiteboard_enabled"]'), null);
  assert.deepEqual(sets(alreadySet).slice(-1), [
    { scope: "global", key: "workflow.prefer_subagent", value: "off" }
  ]);
});

test("autoSeedLang marks unmatched locales, skips when dashboard.lang_seeded=true with empty workflow.lang, and retries after failed lang write", async () => {
  // 1) Unmatched locale sets dashboard.lang_seeded=true while leaving workflow.lang unset.
  const unmatched = open({
    navigator: { languages: ["xx-UNKNOWN"] },
    routes: {
      "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: SEEDED, value: false }, { key: LANG, value: "" }] }
    }
  });
  await flush();
  assert.deepEqual(sets(unmatched), [{ scope: "global", key: SEEDED, value: true }], "unmatched locale marks dashboard.lang_seeded=true without writing workflow.lang");

  // 2) Already seeded (dashboard.lang_seeded=true) with empty workflow.lang never re-seeds even for a matched locale.
  const alreadySeeded = open({
    navigator: { languages: ["ko-KR"] },
    routes: {
      "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: SEEDED, value: true }, { key: LANG, value: "" }] }
    }
  });
  await flush();
  assert.deepEqual(sets(alreadySeeded), [], "dashboard.lang_seeded=true suppresses auto-seed even when workflow.lang is empty");

  // 3) Failed matched workflow.lang write does NOT consume dashboard.lang_seeded=true, allowing retry.
  let failLangWrite = true;
  const failedWrite = open({
    navigator: { languages: ["ko-KR"] },
    routes: {
      "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: SEEDED, value: false }, { key: LANG, value: "" }] },
      "POST /api/config/set": (_, opts) => {
        const body = JSON.parse(opts.body);
        if (body.key === LANG && failLangWrite) return { status: 500, body: { error: "lock failed" } };
        return { ok: true };
      }
    }
  });
  await flush();
  assert.deepEqual(sets(failedWrite), [{ scope: "global", key: LANG, value: "한국어" }], "failed workflow.lang write does not write dashboard.lang_seeded=true");

  // Retrying after transient failure succeeds and writes both workflow.lang and dashboard.lang_seeded=true.
  failLangWrite = false;
  const retried = await NS(failedWrite).workflow.autoSeedLang({
    globalSnap: { entries: [{ key: SEEDED, value: false }, { key: LANG, value: "" }] },
    navigator: { languages: ["ko-KR"] },
    setConfig: (key, value) => failedWrite.win.fetch("/api/config/set", {
      method: "POST", body: JSON.stringify({ scope: "global", key, value })
    }).then((r) => ({ ok: r.ok }))
  });
  assert.deepEqual(plain(retried), { ran: true, seeded: true, value: "한국어" });
  assert.deepEqual(sets(failedWrite).slice(-2), [
    { scope: "global", key: LANG, value: "한국어" },
    { scope: "global", key: SEEDED, value: true }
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
  const scenarios = qa(p, "[data-wob-scenario]");
  assert.deepEqual(Array.from(scenarios, el => el.getAttribute("data-wob-scenario")), ["explore", "triage", "implement", "orchestrate", "review", "critique", "design", "ops"]);
  for (const pill of scenarios) {
    pill.click();
    assert.doesNotMatch(q(p, ".wob-rt-flow").text(), /@lead/);
  }
  q(p, '[data-wob-scenario="ops"]').click();
  assert.match(q(p, ".wob-rt-flow").text(), /ops-runner:small/);
  assert.match(q(p, ".wob-rt-flow").text(), /ops:\*/);
  q(p, '[data-wob-scenario="triage"]').click();
  assert.match(q(p, ".wob-rt-flow").text(), /ticket-selector:small/);
  assert.match(q(p, ".wob-rt-flow").text(), /triage:\*/);
  q(p, '[data-wob-scenario="review"]').click();
  assert.match(q(p, ".wob-rt-flow").text(), /reviewer:large/);
  assert.match(q(p, ".wob-rt-flow").text(), /review:\*/);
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

test("Chapters 6 and 7 write project-scoped worktree and review controls with workspace target and disable gracefully without 404s when unavailable", async () => {
  const p = open({
    build: (doc) => { doc.body.appendChild(railWorkspace(doc, "ws-1", "wt-1", "Alpha")); },
    routes: {
      "GET /api/config/snapshot": (url) => {
        if (url.includes("scope=project")) {
          assert.ok(url.includes("target=ws-1"), "project snapshot includes active workspace target");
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
              { key: "review.watermark_lines", type: "integer", value: 30000 }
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
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "project", target: "ws-1", key: "worktree.nudge_stale_days", value: 14 });

  NS(p).open("review-gates");
  q(p, '[data-wob-config="sage_review_design"] [data-wob-choice="ask"]').click();
  await flush();
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "project", target: "ws-1", key: "sage_review_design", value: "ask" });

  // Zero-workspace rail: skips project snapshot without issuing a 404 request.
  const noWs = open();
  await flush();
  assert.equal(noWs.log.filter((c) => c.url.includes("scope=project")).length, 0, "no scope=project request when no workspace exists");
  NS(noWs).open("worktree");
  assert.ok(q(noWs, '[data-wob-project-unavailable="1"]'));
  assert.equal(q(noWs, '[data-wob-config="worktree_pool"]').disabled, true);
  NS(noWs).open("review-gates");
  assert.ok(q(noWs, '[data-wob-project-unavailable="1"]'));
  assert.equal(q(noWs, '[data-wob-config="review.watermark_lines"]').value, "30000");

  // Workspace present but server returns 404: also disables gracefully.
  const noProj = open({
    build: (doc) => { doc.body.appendChild(railWorkspace(doc, "ws-gone", "wt-gone", "Gone")); },
    routes: {
      "GET /api/config/snapshot": (url) => (url.includes("scope=project") ? { status: 404, body: { error: "unavailable" } } : snap())
    }
  });
  await flush();
  NS(noProj).open("worktree");
  assert.ok(q(noProj, '[data-wob-project-unavailable="1"]'));
  assert.equal(q(noProj, '[data-wob-config="worktree_pool"]').disabled, true);
});

test("shown and settings-closed during initial Page 0 gate loading never strand loading and resolve to Page 0", async () => {
  const modes = [
    { id: "vanilla", display_order: 1, title_key: "js.workflow.mode.vanilla.title", summary_key: "js.workflow.mode.vanilla.summary", badge_key: "js.workflow.mode.vanilla.badge", hidden_tutorial_chapters: ["worktree", "review-gates"], non_sw_onboarding_copy: true },
    { id: "wsflow", display_order: 2, title_key: "js.workflow.mode.wsflow.title", summary_key: "js.workflow.mode.wsflow.summary", badge_key: "js.workflow.mode.wsflow.badge", hidden_tutorial_chapters: [], non_sw_onboarding_copy: false }
  ];

  // Build deferred resolvers for /api/config/snapshot so shell events arrive deterministically mid-loading.
  const deferredGlobal = [];
  const deferredProject = [];
  const { Doc } = require("./onboarding-fake-dom.cjs");
  const pdoc = new Doc();
  const title = h(pdoc, "span.nm");
  title.textContent = "Plain";
  pdoc.body.appendChild(h(pdoc, "aside.rail", [
    h(pdoc, "section.rws", [
      h(pdoc, "div.wsbar", [title, h(pdoc, 'a[data-scope-entry="project"][data-settings-target="ws-plain"]')])
    ])
  ]));
  const pwin = { location: { search: "" }, document: pdoc, postMessage() {} };

  const p = page({
    mode: "index",
    local: true,
    frame: true,
    parent: pwin,
    files: ["generated/workflow-mode-ui-classic.mjs", ...ONBOARDING_FILES],
    build: (doc) => { doc.body.appendChild(h(doc, "main#grid.dgrid", [landing(doc)])); },
    routes: {
      "GET /api/config/snapshot": (url) => {
        if (url.includes("scope=project")) {
          return new Promise((resolve) => {
            deferredProject.push((body) => resolve({ status: 200, body }));
          });
        }
        return new Promise((resolve) => {
          deferredGlobal.push((body) => resolve({ status: 200, body }));
        });
      },
      "/support/choices": { harnesses: [{ harness: "claude", available: true }] },
      "/api/account/status": { harness_auth: [{ harness: "claude", available: true }] },
      "/api/release-notes": { current: "0.56.0", items: [] }
    }
  });

  // Initial mount starts in deferred loading gate while global snapshot is pending.
  assert.equal(q(p, ".wob").getAttribute("data-view"), "loading");
  assert.equal(deferredGlobal.length, 1);

  // Fire shell "shown" and "settings-closed" while still in "loading".
  p.win.dispatchEvent({ type: "message", source: pwin, origin: p.win.location.origin, data: { wsShell: "shown", shown: true } });
  p.win.dispatchEvent({ type: "message", source: pwin, origin: p.win.location.origin, data: { wsShell: "settings-closed" } });
  assert.equal(deferredGlobal.length, 3, "revalidations during loading launch fresh gate loads");

  // Resolve stale first/second loads, then final load with builtin global + plain-folder fallback project snapshot.
  const builtinSnap = {
    entries: [{ key: DONE, value: false }, { key: LANG, value: "" }],
    global_workflow_mode: { configured_mode: "wsflow", source_scope: "builtin" },
    modes
  };
  const plainSnap = {
    entries: [{ key: LANG, value: "" }],
    workspace_workflow_mode: { configured_mode: "wsflow", effective_mode: "vanilla", source_scope: "builtin", fallback: true, fallback_reason: "non_git_workspace" },
    modes
  };
  while (deferredGlobal.length) deferredGlobal.shift()(builtinSnap);
  assert.ok(deferredProject.length >= 1, "Home loads the active workspace project snapshot");
  while (deferredProject.length) deferredProject.shift()(plainSnap);
  await flush();

  // Must NOT remain stranded in "loading"; resolves cleanly to Page 0.
  assert.equal(q(p, ".wob").getAttribute("data-view"), "page0");
  assert.ok(q(p, '[data-workflow-mode-page0="1"]'));
});

test("budgets: every onboarding source stays under 40,960 bytes and keeps literal i18n keys", () => {
  const files = [
    "dashboard-onboarding.js", "dashboard-onboarding-tiers.js", "dashboard-onboarding-harness.js",
    "dashboard-onboarding-workflow.js", "dashboard-vrm-discovery.js", "dashboard-onboarding-vrm.js",
    "dashboard-onboarding-tour.js", "dashboard-onboarding-routing.js", "dashboard-onboarding-advanced.js",
    "dashboard-onboarding.css", "dashboard-onboarding-hub.css", "dashboard-home-rail.css",
    "shell.js", "dashboard-daemon-guide-intro.js"
  ];
  const physicalFiles = files.concat("dashboard-onboarding-vrm-ui.js", "dashboard-onboarding-render.js");
  physicalFiles.forEach((f) => assert.ok(fs.statSync(path.join(__dirname, "..", "assets", f)).size < 40960, f));
  const js = files.filter((f) => /onboarding.*\.js$/.test(f)).map(read).join("\n");
  assert.doesNotMatch(js, /"js\.onboarding\.[a-z0-9_.]*"\s*\+/, "no concatenated i18n keys");
  // Home also keeps the shared Companion launch-binding labels.
  for (const key of js.match(/"js\.settings\.[^"]+"/g) || [])
    assert.match(key, /^"js\.settings\.(companion\.agents\.|key\.dashboard\.companion_(work|body)_tier\.label")/);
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
