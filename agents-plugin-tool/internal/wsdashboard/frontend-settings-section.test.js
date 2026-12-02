// The Settings section tab survives a layer (scope) switch: WsShell builds
// the hrefs and records the tab in the page URL, and dashboard-settings.js
// seeds both from ?section= with a fallback to workflow.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const read = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
const origin = "http://localhost:19544";

function loadShell(location, history) {
  const win = {};
  vm.runInNewContext(read("shell.js"), {window: win, URL, URLSearchParams, location, history});
  return win.WsShell;
}

test("the Tier Routing graph row precedes every other tier_routing row in the catalog", () => {
  const keys = JSON.parse(read("dashboard-settings-catalog.json")).filter(spec => spec.section === "tier_routing").map(spec => spec.key);
  assert.equal(keys[0], "agent.tier_routing");
  for (const key of ["agent.tier_routing_expose", "agent.tier_routing_guidance", "agent.tier_routing_dynamic", "agent.tier_routing_dynamic_classifier"]) {
    assert.ok(keys.indexOf(key) > 0, key);
  }
});

test("settingsHref names the section tab only when it is not the workflow default", () => {
  const shell = loadShell({});
  assert.equal(shell.settingsHref("global", "", "", ""), "/settings?scope=global");
  assert.equal(shell.settingsHref("global", "", "", "", "workflow"), "/settings?scope=global");
  assert.equal(shell.settingsHref("session", "s1", "wt", "s1", "tier_routing"),
    "/settings?scope=session&target=s1&worktree=wt&session=s1&section=tier_routing");
});

test("settingsScopeHref carries the selected section across global, project and session", () => {
  const shell = loadShell({});
  const selection = {scope: "global", target: "", context: {worktree: "wt", session: "s1"}, section: "voice"};
  const projectFor = () => "proj";
  assert.equal(shell.settingsScopeHref("global", selection, projectFor),
    "/settings?scope=global&worktree=wt&session=s1&section=voice");
  assert.equal(shell.settingsScopeHref("project", selection, projectFor),
    "/settings?scope=project&target=proj&worktree=wt&session=s1&section=voice");
  assert.equal(shell.settingsScopeHref("session", selection, projectFor),
    "/settings?scope=session&target=s1&worktree=wt&session=s1&section=voice");
  selection.section = "workflow";
  assert.equal(shell.settingsScopeHref("project", selection, projectFor),
    "/settings?scope=project&target=proj&worktree=wt&session=s1");
  delete selection.section;
  assert.equal(shell.settingsScopeHref("project", selection, projectFor),
    "/settings?scope=project&target=proj&worktree=wt&session=s1");
});

test("settingsSame ignores the section unless the destination names one", () => {
  const shell = loadShell({});
  const cur = "/settings?scope=global&worktree=wt&section=voice";
  assert.equal(shell.settingsSame(cur, "/settings?scope=global&worktree=wt"), true);
  assert.equal(shell.settingsSame(cur, "/settings?scope=global&worktree=wt&section=voice"), true);
  assert.equal(shell.settingsSame(cur, "/settings?scope=global&worktree=wt&section=prompts"), false);
  assert.equal(shell.settingsSame(cur, "/settings?scope=global&worktree=wt&section=workflow"), false);
  assert.equal(shell.settingsSame("/settings?scope=global", "/settings?scope=global&section=workflow"), true);
  assert.equal(shell.settingsSame(cur, "/settings?scope=project&target=p&worktree=wt"), false);
  assert.equal(shell.settingsSame(cur, "/settings?scope=global&worktree=wt#project=p"), false);
});

test("settingsSelect replaces the page URL in place and tells the host once per change", () => {
  const replaced = [], posts = [];
  const location = new URL(origin + "/settings?scope=repo&target=t&frame=1&modal=1#project=p");
  const history = {state: {k: 1}, replaceState(state, title, url) {
    replaced.push({state, title, url});
    location.href = origin + url;
  }};
  const shell = loadShell(location, history);
  const selection = {};
  const post = (kind, fields) => posts.push({kind, ...fields});

  shell.settingsSelect(selection, "tier_routing", post);
  assert.equal(selection.section, "tier_routing");
  assert.equal(replaced.length, 1);
  assert.equal(replaced[0].url, "/settings?scope=repo&target=t&frame=1&modal=1&section=tier_routing#project=p");
  assert.deepEqual(replaced[0].state, {k: 1});
  assert.deepEqual(posts, [{kind: "settings-section", section: "tier_routing"}]);

  shell.settingsSelect(selection, "tier_routing", post);
  assert.equal(replaced.length, 1);
  assert.equal(posts.length, 1);

  shell.settingsSelect(selection, "workflow", post);
  assert.equal(replaced[1].url, "/settings?scope=repo&target=t&frame=1&modal=1#project=p");
  shell.settingsSelect(selection, "workflow", post);
  assert.equal(replaced.length, 2);
  assert.equal(posts.length, 2);
});

test("settingsSelect still records the section when the page has no history API", () => {
  const posts = [];
  const shell = loadShell(new URL(origin + "/settings?section=voice"), undefined);
  const selection = {};
  shell.settingsSelect(selection, "prompts", (kind, fields) => posts.push([kind, fields.section]));
  assert.equal(selection.section, "prompts");
  assert.deepEqual(posts, [["settings-section", "prompts"]]);
});

test("the settings-section message is a known shell message with a string section", () => {
  const shell = loadShell({});
  assert(shell.message({wsShell: "settings-section", section: "voice"}));
  assert.equal(shell.message({wsShell: "settings-section"}), null);
  assert.equal(shell.message({wsShell: "settings-section", section: 3}), null);
});

// mount runs dashboard-settings.js up to scopeName against fake DOM, with
// search the page URL and hasVoice/hasAccount deciding which tabs exist.
function mount(search) {
  const messages = [], replaced = [];
  const location = new URL(origin + "/settings" + search);
  const history = {state: null, replaceState(state, title, url) { replaced.push(url); }};
  const win = {
    parent: {location: {hash: ""}, document: {querySelectorAll: () => []}, postMessage: m => messages.push(m)},
    WsSettingsCatalog: [], addEventListener() {}
  };
  const view = {hasAttribute: () => false, querySelector: () => ({addEventListener() {}})};
  const doc = {
    documentElement: {setAttribute() {}},
    querySelector: sel => (sel === "[data-settings-view]" ? view : null),
    addEventListener() {}
  };
  vm.runInNewContext(read("shell.js"), {window: win, URL, URLSearchParams, location, history});
  const source = read("dashboard-settings.js").split("  function scopeName(name)")[0] +
    "window.testScopeHref = scopeHref; window.testSelection = selection; })();";
  vm.runInNewContext(source, {window: win, document: doc, location, history, URLSearchParams, Map, Set, Event: class {}});
  return {win, messages, replaced};
}

test("dashboard-settings seeds the section from ?section= and carries it in layer hrefs", () => {
  const m = mount("?scope=global&worktree=wt&section=tier_routing&frame=1&modal=1");
  assert.equal(m.win.testSelection.section, "tier_routing");
  for (const scope of ["global", "repo"]) {
    const href = new URL(m.win.testScopeHref(scope), origin);
    assert.equal(href.searchParams.get("section"), "tier_routing", scope);
    assert.equal(href.searchParams.get("scope"), scope);
  }
  assert.deepEqual(m.messages, []);
});

test("an unknown or unavailable section falls back to workflow and fixes the URL", () => {
  for (const section of ["voice", "account", "nonsense"]) {
    const m = mount("?scope=global&section=" + section + "&frame=1");
    assert.equal(m.win.testSelection.section, "workflow", section);
    assert.equal(new URL(m.win.testScopeHref("global"), origin).searchParams.has("section"), false, section);
    assert.equal(m.replaced.length, 1, section);
    assert.equal(new URL(m.replaced[0], origin).searchParams.has("section"), false, section);
    assert.deepEqual(m.messages.map(x => [x.wsShell, x.section]), [["settings-section", "workflow"]], section);
  }
  const bare = mount("?scope=global&frame=1");
  assert.equal(bare.win.testSelection.section, "workflow");
  assert.deepEqual(bare.messages, []);
});

test("supervisor shortcut opens Tier Routing with search and filters cleared", () => {
  const source = read("dashboard-settings.js");
  const action = source.match(/  function showTierRouting\(\) \{([\s\S]*?)\n  \}/);
  assert.ok(action);
  const pressed = [], sections = [];
  const state = {
    search: {value: "supervisor"}, filter: "overridden",
    view: {querySelector: () => ({querySelectorAll: () => [0, 1, 2].map(i => ({
      setAttribute: (key, value) => pressed.push([i, key, value])
    }))})},
    selectSection: section => sections.push(section)
  };
  vm.runInNewContext(action[1], state);
  assert.equal(state.search.value, "");
  assert.equal(state.filter, "all");
  assert.deepEqual(sections, ["tier_routing"]);
  assert.deepEqual(pressed.map(item => item[2]), ["true", "false", "false"]);
  assert.match(source, /key === "agent.worker_supervisor"/);
  assert.match(source, /accountLink\("js.settings.supervisor.tier_routing", showTierRouting\)/);
});
