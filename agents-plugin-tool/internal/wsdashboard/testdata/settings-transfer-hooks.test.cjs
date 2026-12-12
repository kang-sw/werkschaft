"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../assets/dashboard-settings.js"), "utf8");
const capture = source.slice(source.indexOf("  var transferDraftSelector"), source.indexOf("  async function refreshAfterTransfer()"));
const refresh = source.slice(source.indexOf("  async function refreshAfterTransfer()"), source.indexOf("  async function openTransfer("));
// refreshAfterTransfer reads harness instruction drafts through this helper.
const instructionHelper = source.slice(source.indexOf("  function instructionDrafts()"), source.indexOf("  function renderInstructions("));
assert.match(instructionHelper, /^  function instructionDrafts\(\) \{[\s\S]*hasInstructionDrafts\(\)/, "instruction draft helper slice");

function fixture({inputDraft = false, graphDraft = false, queuedDraft = false, instructionDraft = false, failScope = "", draftControl = ""} = {}) {
  const input = {matches: selector => selector.split(", ").includes(draftControl)};
  let inputListener;
  const notice = {hidden: true, textContent: ""};
  const calls = [];
  const graphScopes = [];
  let renders = 0, counts = 0;
  const sandbox = {
    URLSearchParams,
    selection: {scope: "global", context: {worktree: "wt", session: "session"}},
    scope: "global",
    snapshot: {scope: "global", entries: ["old"]},
    query: new URLSearchParams(),
    content: {addEventListener(type, listener) { assert.equal(type, "input"); inputListener = listener; }, querySelectorAll(selector) {
      if (selector === "[data-tier-routing]") return [{querySelectorAll: () => [], async wsRefreshAfterTransfer() { graphScopes.push("global", "project"); return graphDraft; }}];
      return inputDraft || (draftControl && selector.split(", ").includes(draftControl)) ? [input] : [];
    }},
    view: {querySelector: () => notice},
    extension: {operations: () => queuedDraft ? [{}] : []},
    // The lazily loaded instruction card module; null until it first loads.
    instructionsModule: instructionDraft ? {hasInstructionDrafts: () => true} : null,
    request: async url => {
      const params = new URL("http://local" + url).searchParams;
      const scope = params.get("scope");
      assert.equal(params.get("worktree"), "wt");
      assert.equal(params.get("session"), "session");
      calls.push(scope);
      if (scope === failScope) throw new Error("injected snapshot failure");
      return {scope, entries: [scope + "-new"]};
    },
    renderContent() { renders++; },
    renderCounts() { counts++; },
    tr: key => key,
    el() { throw new Error("existing notice expected"); }
  };
  vm.createContext(sandbox);
  vm.runInContext(capture + instructionHelper + refresh + ";this.runRefresh = refreshAfterTransfer;", sandbox);
  if (inputDraft) sandbox.transferDraftInputs.add(input);
  if (draftControl) inputListener({target: input});
  return {sandbox, calls, graphScopes, notice, run: () => sandbox.runRefresh(), renders: () => renders, counts: () => counts};
}

test("successful transfer refreshes both general and graph scopes and renders fresh state", async () => {
  const f = fixture();
  assert.equal(await f.run(), false);
  assert.deepEqual(f.calls.sort(), ["global", "project"]);
  assert.deepEqual(f.graphScopes, ["global", "project"]);
  assert.equal(f.sandbox.snapshot.entries[0], "global-new");
  assert.equal(f.renders(), 1);
  assert.equal(f.counts(), 1);
  assert.equal(f.notice.hidden, true);
});

for (const kind of ["inputDraft", "graphDraft", "queuedDraft", "instructionDraft"]) {
  test("transfer refresh preserves " + kind + " and displays conflict", async () => {
    const f = fixture({[kind]: true});
    assert.equal(await f.run(), true);
    assert.deepEqual(f.calls.sort(), ["global", "project"]);
    assert.equal(f.sandbox.snapshot.entries[0], "global-new");
    assert.equal(f.renders(), 0, "draft DOM must remain mounted");
    assert.equal(f.notice.hidden, false);
    assert.equal(f.notice.textContent, "js.settings.transfer.draft_conflict");
  });
}

test("a loaded instruction module without drafts does not block the refresh render", async () => {
  const f = fixture();
  f.sandbox.instructionsModule = {hasInstructionDrafts: () => false};
  assert.equal(await f.run(), false);
  assert.equal(f.renders(), 1);
  assert.equal(f.notice.hidden, true);
});

test("failed snapshot refresh keeps existing editor state", async () => {
  const f = fixture({failScope: "project"});
  await assert.rejects(f.run(), /injected snapshot failure/);
  assert.equal(f.renders(), 0);
  assert.equal(f.sandbox.snapshot.entries[0], "old");
});

for (const draftControl of [".tg", ".settings-choice"]) {
  test("transfer refresh preserves synthetic input from " + draftControl, async () => {
    const f = fixture({draftControl});
    assert.equal(await f.run(), true);
    assert.equal(f.renders(), 0, "unsaved scalar control must remain mounted");
    assert.equal(f.notice.hidden, false);
    assert.equal(f.notice.textContent, "js.settings.transfer.draft_conflict");
    assert.deepEqual(f.calls.sort(), ["global", "project"]);
  });
}

test("transfer refresh skips project snapshot without workspace context and passes target when available", async () => {
  const f = fixture();
  f.sandbox.selection = {scope: "global", context: {}};
  const urls = [];
  f.sandbox.request = async url => { urls.push(url); return {scope: "global", entries: ["g"]}; };
  assert.equal(await f.run(), false);
  assert.deepEqual(urls, ["/api/config/snapshot?scope=global"], "no target-less project snapshot request");

  urls.length = 0;
  f.sandbox.transferProjectInfo = () => ({target: "ws-2", worktree: "wt-2"});
  f.sandbox.request = async url => {
    urls.push(url);
    const sc = new URL("http://local" + url).searchParams.get("scope");
    return {scope: sc, entries: [sc]};
  };
  assert.equal(await f.run(), false);
  assert.ok(urls.some(u => u === "/api/config/snapshot?scope=global"));
  assert.ok(urls.some(u => u.includes("scope=project") && u.includes("target=ws-2") && u.includes("worktree=wt-2")));
});
