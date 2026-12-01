"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../assets/dashboard-settings.js"), "utf8");
const refresh = source.slice(source.indexOf("  async function refreshAfterTransfer()"), source.indexOf("  async function openTransfer("));

function fixture({inputDraft = false, graphDraft = false, queuedDraft = false, failScope = ""} = {}) {
  const input = {};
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
    content: {querySelectorAll(selector) {
      if (selector === "[data-tier-routing]") return [{querySelectorAll: () => [], async wsRefreshAfterTransfer() { graphScopes.push("global", "project"); return graphDraft; }}];
      return inputDraft ? [input] : [];
    }},
    view: {querySelector: () => notice},
    transferDraftInputs: new WeakSet(inputDraft ? [input] : []),
    extension: {operations: () => queuedDraft ? [{}] : []},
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
  vm.runInContext(refresh + ";this.runRefresh = refreshAfterTransfer;", sandbox);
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

for (const kind of ["inputDraft", "graphDraft", "queuedDraft"]) {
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

test("failed snapshot refresh keeps existing editor state", async () => {
  const f = fixture({failScope: "project"});
  await assert.rejects(f.run(), /injected snapshot failure/);
  assert.equal(f.renders(), 0);
  assert.equal(f.sandbox.snapshot.entries[0], "old");
});
