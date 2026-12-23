"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { readAssetSource } = require("./asset-source.cjs");

const source = fs.readFileSync(path.join(__dirname, "../assets/dashboard-settings.js"), "utf8");
const wfUiSource = readAssetSource("wsdashboard", "workflow-mode-ui-classic.mjs");
const wfStart = source.indexOf("  function hasPrimaryWorkspaceContext()");
const wfEnd = source.indexOf("  async function refreshWorkflowModeSnapshot()");
assert.ok(wfStart >= 0 && wfEnd > wfStart, "workflow-mode sibling slice markers must match dashboard-settings.js");
const workflowHelpers = source.slice(wfStart, wfEnd);
const renderSource = fs.readFileSync(path.join(__dirname, "../assets/dashboard-settings-render.js"), "utf8");
const capStart = renderSource.indexOf("    var transferDraftSelector");
const refStart = renderSource.indexOf("    async function refreshAfterTransfer()");
const refEnd = renderSource.indexOf("    async function openTransfer(");
const inputStart = renderSource.indexOf('      content.addEventListener("input",');
const inputEnd = renderSource.indexOf('      view.querySelectorAll("[data-settings-transfer]")');
assert.ok(capStart >= 0 && refStart > capStart && refEnd > refStart, "transfer slice markers must match dashboard-settings-render.js");
assert.ok(inputStart > refEnd && inputEnd > inputStart, "transfer draft capture markers must match the renderer start function");
const capture = renderSource.slice(capStart, refStart) + renderSource.slice(inputStart, inputEnd);
const refresh = renderSource.slice(refStart, refEnd);

function fixture({inputDraft = false, graphDraft = false, queuedDraft = false, failScope = "", draftControl = "", parentDocument = null} = {}) {
  const input = {matches: selector => selector.split(", ").includes(draftControl)};
  let inputListener;
  const notice = {hidden: true, textContent: ""};
  const calls = [];
  const graphScopes = [];
  const posted = [];
  const siblingSpies = {loadProjectWorkflowSnapshot: 0, publishWorkflowModeState: 0};
  let renders = 0, counts = 0;
  const sandbox = {
    URLSearchParams,
    location: {origin: "http://127.0.0.1:7777"},
    parent: {
      document: parentDocument,
      postMessage(msg, origin) { posted.push({msg, origin}); }
    },
    selection: {scope: "global", context: {worktree: "wt", session: "session"}},
    scope: "global",
    snapshot: {scope: "global", entries: ["old"]},
    projectWorkflowSnapshot: null,
    projectWorkflowInfo: null,
    query: new URLSearchParams(),
    content: {addEventListener(type, listener) { assert.equal(type, "input"); inputListener = listener; }, querySelectorAll(selector) {
      if (selector === "[data-tier-routing]") return [{querySelectorAll: () => [], async wsRefreshAfterTransfer() { graphScopes.push("global", "project"); return graphDraft; }}];
      return inputDraft || (draftControl && selector.split(", ").includes(draftControl)) ? [input] : [];
    }},
    view: {querySelector: () => notice},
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
    el() { throw new Error("existing notice expected"); },
    __recordSibling(name) { siblingSpies[name]++; }
  };
  sandbox.state = sandbox;
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  assert.ok(wfUiSource, "workflow-mode-ui-classic.mjs must be built for transfer workflow-mode checks");
  vm.runInContext(wfUiSource, sandbox);
  vm.runInContext(
    workflowHelpers + capture + refresh +
    `;var __origLoadProjectWorkflowSnapshot = loadProjectWorkflowSnapshot;
      loadProjectWorkflowSnapshot = function () { __recordSibling("loadProjectWorkflowSnapshot"); return __origLoadProjectWorkflowSnapshot.apply(this, arguments); };
      var __origPublishWorkflowModeState = publishWorkflowModeState;
      publishWorkflowModeState = function () { __recordSibling("publishWorkflowModeState"); return __origPublishWorkflowModeState.apply(this, arguments); };
      this.runRefresh = refreshAfterTransfer;
      this.getEffectiveWorkflowSnapshot = effectiveWorkflowSnapshot;`,
    sandbox
  );
  if (inputDraft) sandbox.transferDraftInputs.add(input);
  if (draftControl) inputListener({target: input});
  return {sandbox, calls, graphScopes, notice, posted, siblingSpies, run: () => sandbox.runRefresh(), renders: () => renders, counts: () => counts};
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
  assert.equal(f.siblingSpies.loadProjectWorkflowSnapshot, 1);
  assert.equal(f.siblingSpies.publishWorkflowModeState, 1);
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
  assert.equal(f.siblingSpies.loadProjectWorkflowSnapshot, 0);
  assert.equal(f.siblingSpies.publishWorkflowModeState, 0);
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
  assert.equal(f.sandbox.projectWorkflowSnapshot, null);

  urls.length = 0;
  f.sandbox.transferProjectInfo = () => ({target: "", worktree: "wt-only"});
  assert.equal(await f.run(), false);
  assert.deepEqual(urls, ["/api/config/snapshot?scope=global"], "no target-less project read when only worktree is present");
  assert.equal(f.sandbox.projectWorkflowSnapshot, null);

  urls.length = 0;
  f.sandbox.transferProjectInfo = () => ({target: "ws-2", worktree: "wt-2"});
  f.sandbox.request = async url => {
    urls.push(url);
    const sc = new URL("http://local" + url).searchParams.get("scope");
    return {scope: sc, entries: [sc]};
  };
  assert.equal(await f.run(), false);
  assert.equal(urls.length, 2, "matching loaded project snapshot is reused without a duplicate request");
  assert.ok(urls.some(u => u === "/api/config/snapshot?scope=global"));
  assert.ok(urls.some(u => u.includes("scope=project") && u.includes("target=ws-2") && u.includes("worktree=wt-2")));
});

test("transfer refresh reuses matching project snapshot for mode metadata without caching full entries and publishes state", async () => {
  const f = fixture();
  f.sandbox.selection = {scope: "global", context: {}};
  f.sandbox.transferProjectInfo = () => ({target: "ws-plain", worktree: ""});
  const urls = [];
  const modes = [{id: "vanilla", display_order: 1}, {id: "wsflow", display_order: 2}];
  f.sandbox.request = async url => {
    urls.push(url);
    const sc = new URL("http://local" + url).searchParams.get("scope");
    if (sc === "project") {
      return {
        scope: "project",
        target: "ws-plain",
        entries: [{key: "workflow.lang", value: "English"}],
        workspace_workflow_mode: {
          configured_mode: "wsflow",
          effective_mode: "vanilla",
          source_scope: "builtin",
          fallback: true,
          fallback_reason: "non_git_workspace"
        },
        modes
      };
    }
    return {
      scope: "global",
      entries: [{key: "workflow.mode", value: "wsflow"}],
      global_workflow_mode: {configured_mode: "wsflow", source_scope: "builtin"},
      modes
    };
  };

  assert.equal(await f.run(), false);
  assert.deepEqual(urls, [
    "/api/config/snapshot?scope=global",
    "/api/config/snapshot?scope=project&target=ws-plain"
  ], "no duplicate project snapshot fetch when transfer already loaded the matching workspace");
  assert.equal(f.siblingSpies.loadProjectWorkflowSnapshot, 1);
  assert.equal(f.siblingSpies.publishWorkflowModeState, 1);
  assert.ok(f.sandbox.projectWorkflowSnapshot, "mode metadata retained for merged view");
  assert.equal("entries" in f.sandbox.projectWorkflowSnapshot, false, "full project entries must not be cached in projectWorkflowSnapshot");
  assert.equal(f.sandbox.projectWorkflowSnapshot.workspace_workflow_mode.effective_mode, "vanilla");
  assert.equal(f.sandbox.getEffectiveWorkflowSnapshot().workspace_workflow_mode.fallback, true);
  assert.equal(f.posted.length, 1);
  assert.deepEqual({...f.posted[0].msg}, {
    wsShell: "workflow-mode-state",
    target: "ws-plain",
    worktree: "",
    session: "",
    effectiveMode: "vanilla",
    configuredMode: "wsflow",
    sourceScope: "builtin",
    fallback: true,
    fallbackReason: "non_git_workspace"
  });
  assert.equal(f.posted[0].origin, "http://127.0.0.1:7777");
});

test("transfer refresh fetches session-qualified project snapshot when parent rail resolves an active session", async () => {
  const projGear = {dataset: {settingsTarget: "ws-1"}};
  const repoGear = {dataset: {settingsTarget: "wt-1"}};
  const sessGear = {dataset: {settingsTarget: "r1", settingsWorktree: "wt-1"}};
  const rws = {
    querySelector(sel) {
      if (sel === '.wsbar [data-scope-entry="project"]') return projGear;
      if (sel === ".wsbar .nm") return {textContent: "Repo"};
      return null;
    }
  };
  const rwt = {
    querySelector(sel) {
      if (sel === '[data-scope-entry="repo"][data-settings-target]') return repoGear;
      return null;
    }
  };
  const row = {
    closest(sel) {
      if (sel === ".rws") return rws;
      if (sel === ".rwt") return rwt;
      return null;
    },
    querySelectorAll(sel) {
      if (sel === '[data-scope-entry="session"]') return [sessGear];
      return [];
    }
  };
  sessGear.closest = sel => (sel === ".rs" ? row : null);
  const parentDocument = {
    querySelector(sel) {
      if (sel === '.rail .rws .rs.cur, .rail .rws .rs[data-active="1"]') return row;
      return null;
    }
  };

  const f = fixture({parentDocument});
  f.sandbox.selection = {scope: "global", context: {}};
  f.sandbox.transferProjectInfo = () => ({target: "ws-1", worktree: "wt-1"});
  const urls = [];
  f.sandbox.request = async url => {
    urls.push(url);
    const params = new URL("http://local" + url).searchParams;
    const sc = params.get("scope");
    if (sc === "project") {
      const hasSession = params.get("session") === "r1";
      return {
        scope: "project",
        target: "ws-1",
        entries: [{key: "workflow.lang", value: "English"}],
        workspace_workflow_mode: {
          configured_mode: hasSession ? "vanilla" : "wsflow",
          effective_mode: hasSession ? "vanilla" : "wsflow",
          source_scope: hasSession ? "session" : "builtin",
          fallback: false,
          fallback_reason: ""
        }
      };
    }
    return {scope: "global", entries: []};
  };

  assert.equal(await f.run(), false);
  assert.deepEqual(urls, [
    "/api/config/snapshot?scope=global",
    "/api/config/snapshot?scope=project&target=ws-1&worktree=wt-1",
    "/api/config/snapshot?scope=project&target=ws-1&worktree=wt-1&session=r1"
  ]);
  assert.equal("entries" in f.sandbox.projectWorkflowSnapshot, false, "fetched project snapshot must not cache full entries");
  assert.equal(f.posted.length, 1);
  assert.equal(f.posted[0].msg.target, "ws-1");
  assert.equal(f.posted[0].msg.worktree, "wt-1");
  assert.equal(f.posted[0].msg.session, "r1");
  assert.equal(f.posted[0].msg.effectiveMode, "vanilla");
  assert.equal(f.posted[0].msg.sourceScope, "session");
});

test("transfer refresh delegates to harness instructions editor and preserves its draft conflict", async () => {
  const f = fixture();
  let calls = 0;
  f.sandbox.refreshHarnessInstructionsAfterTransfer = async () => { calls++; return false; };
  assert.equal(await f.run(), false);
  assert.equal(calls, 1);
  assert.equal(f.renders(), 1);
  assert.equal(f.notice.hidden, true);

  const conflict = fixture();
  let conflictCalls = 0;
  conflict.sandbox.refreshHarnessInstructionsAfterTransfer = async () => { conflictCalls++; return true; };
  assert.equal(await conflict.run(), true);
  assert.equal(conflictCalls, 1);
  assert.equal(conflict.renders(), 0, "harness instructions draft DOM must remain mounted");
  assert.equal(conflict.notice.hidden, false);
  assert.equal(conflict.notice.textContent, "js.settings.transfer.draft_conflict");
});
