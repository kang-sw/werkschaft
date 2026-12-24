// The Settings section tab survives a layer (scope) switch: WsShell builds
// the hrefs and records the tab in the page URL, and dashboard-settings.js
// seeds both from ?section= with a fallback to account.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { createFakeDOM } = require("./frontend-fake-dom.testutil.js");

const read = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
const origin = "http://localhost:19544";

function loadShell(location, history) {
  const win = {};
  vm.runInNewContext(read("shell.js"), {window: win, URL, URLSearchParams, location, history});
  return win.WsShell;
}

function readSettingsSource() {
  return ["dashboard-settings-sections.js", "dashboard-settings-render.js", "dashboard-settings.js"].map(read).join("\n;\n");
}


test("the Tier Routing graph row precedes every other tier_routing row in the catalog", () => {
  const keys = JSON.parse(read("dashboard-settings-catalog.json")).filter(spec => spec.section === "tier_routing").map(spec => spec.key);
  assert.equal(keys[0], "agent.tier_routing");
  for (const key of ["agent.tier_routing_expose", "agent.tier_routing_guidance", "agent.reject_bare_spawn_tier", "agent.tier_routing_dynamic", "agent.tier_routing_dynamic_classifier"]) {
    assert.ok(keys.indexOf(key) > 0, key);
  }
});

test("the Tier Routing page renders the sgroup tr-card graph editor first, then one knob group", async () => {
  const { doc } = createFakeDOM();
  const make = (tag, attr) => { const node = doc.createElement(tag); if (attr) node.setAttribute(attr, "1"); return node; };
  const view = make("div", "data-settings-view"), sectionsNav = make("nav", "data-settings-sections"), content = make("div", "data-settings-content");
  const target = make("span", "data-settings-target-display");
  target.append(doc.createElement("span"), doc.createElement("code"));
  view.append(make("input", "data-settings-search"), make("span", "data-settings-count"), target, make("div", "data-settings-precedence"), sectionsNav, make("div", "data-settings-filters"), content);
  doc.body.appendChild(view);
  doc.querySelector = selector => (selector === "[data-settings-view]" ? view : null);
  view.hasAttribute = () => false;
  const entry =(key, value, extra = {}) => Object.assign({
    key, value, default: value, type: "string", editable: true, selectors: {},
    layers: [{scope: "builtin", value}, {scope: "global"}]
  }, extra);
  const entries = [
    entry("agent.tier_routing_expose", "off", {enum: ["on", "off"]}),
    entry("agent.tier_routing_guidance", ""),
    entry("agent.reject_bare_spawn_tier", false, {type: "boolean"}),
    entry("agent.tier_routing_dynamic", false, {type: "boolean"}),
    entry("agent.tier_routing_dynamic_classifier", ""),
    entry("agent.tier_routing", {}, {type: "object"})
  ];
  const url = new URL(origin + "/settings?scope=global&frame=1");
  const win = {
    parent: {location: {hash: ""}, document: doc, postMessage() {}},
    WsSettingsCatalog: JSON.parse(read("dashboard-settings-catalog.json")),
    WsSettingsExtension: {},
    wsT: key => key,
    // Production render() returns section.sgroup.tr-card with data-tier-routing (dashboard-settings-tiers.js).
    WsSettingsTierRouting: {render() {
      const card = doc.createElement("section");
      card.className = "sgroup tr-card";
      card.dataset.tierRouting = "1";
      return card;
    }},
    addEventListener() {}
  };
  win.window = win;
  win.WsShell = loadShell(url, {state: null, replaceState() {}});
  const ctx = {
    window: win, document: doc, location: url, URL, URLSearchParams, Map, Set, Event: class {},
    fetch: async reqUrl => {
      if (!String(reqUrl).startsWith("/api/config/snapshot")) throw new Error("unexpected fetch " + reqUrl);
      return {ok: true, status: 200, json: async () => ({scope: "global", target: "", context: {worktree: "", session: ""}, entries})};
    }
  };
  vm.createContext(ctx);
  for (const name of ["dashboard-settings-rows-controls.js", "dashboard-settings-rows.js", "dashboard-settings-tier-matrix.js", "dashboard-settings-nav.js", "dashboard-settings-search.js", "dashboard-settings-sections.js", "dashboard-settings-render.js", "dashboard-settings.js"]) {
    vm.runInContext(read(name), ctx);
  }
  await new Promise(resolve => setImmediate(resolve));
  sectionsNav.querySelectorAll("[data-settings-section]").find(b => b.dataset.settingsSection === "tier_routing").click();

  const klist = content.querySelector(".klist");
  assert.equal(klist.children.length, 2, "one graph card and one knob group, with no empty group before the card");
  const [card, knobs] = klist.children;
  assert.ok(card.classList.contains("sgroup") && card.classList.contains("tr-card"), "the graph editor is klist's first child");
  assert.ok(knobs.classList.contains("sgroup"), "the knob rows follow in an sgroup");
  assert.deepEqual(knobs.querySelectorAll(".krow").map(row => row.dataset.configKey),
    ["agent.tier_routing_expose", "agent.tier_routing_guidance", "agent.reject_bare_spawn_tier"]);
});

test("settingsHref names the section tab only when it is not the account default", () => {
  const shell = loadShell({});
  assert.equal(shell.settingsHref("global", "", "", ""), "/settings?scope=global");
  assert.equal(shell.settingsHref("global", "", "", "", "account"), "/settings?scope=global");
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
  selection.section = "account";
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
  assert.equal(shell.settingsSame(cur, "/settings?scope=global&worktree=wt&section=account"), false);
  assert.equal(shell.settingsSame("/settings?scope=global", "/settings?scope=global&section=account"), true);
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

  shell.settingsSelect(selection, "account", post);
  assert.equal(replaced[1].url, "/settings?scope=repo&target=t&frame=1&modal=1#project=p");
  shell.settingsSelect(selection, "account", post);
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

// mount runs the settings boot before renderer initialization against fake DOM, with
// search the page URL and hasVoice/hasAccount deciding which tabs exist.
function mount(search, hasAccount = false) {
  const messages = [], replaced = [];
  const location = new URL(origin + "/settings" + search);
  const history = {state: null, replaceState(state, title, url) { replaced.push(url); }};
  const win = {
    parent: {location: {hash: ""}, document: {querySelectorAll: () => []}, postMessage: m => messages.push(m)},
    WsSettingsCatalog: hasAccount ? [{key: "agent.werk_endpoints", control: "werk_endpoints"}] : [],
    WsSettingsAccount: {create: () => ({})}, addEventListener() {}
  };
  const view = {hasAttribute: () => hasAccount, querySelector: () => ({addEventListener() {}})};
  const doc = {
    documentElement: {setAttribute() {}},
    querySelector: sel => (sel === "[data-settings-view]" ? view : null),
    addEventListener() {}
  };
  vm.runInNewContext(read("shell.js"), {window: win, URL, URLSearchParams, location, history});
  const source = readSettingsSource().split("  var renderer = window.WsSettingsRender.create(shared, sectionsUI);")[0] +
    "window.testScopeHref = sectionsUI.scopeHref; window.testSelection = selection; })();";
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

test("an unknown or unavailable section falls back to account and fixes the URL", () => {
  for (const section of ["voice", "extensions", "nonsense"]) {
    const m = mount("?scope=global&section=" + section + "&frame=1", true);
    assert.equal(m.win.testSelection.section, "account", section);
    assert.equal(new URL(m.win.testScopeHref("global"), origin).searchParams.has("section"), false, section);
    assert.equal(m.replaced.length, 1, section);
    assert.equal(new URL(m.replaced[0], origin).searchParams.has("section"), false, section);
    assert.deepEqual(m.messages.map(x => [x.wsShell, x.section]), [["settings-section", "account"]], section);
  }
  const bare = mount("?scope=global&frame=1", true);
  assert.equal(bare.win.testSelection.section, "account");
  assert.deepEqual(bare.messages, []);
});

test("missing Account falls back to the first visible tab", () => {
  for (const section of ["", "account", "voice", "nonsense"]) {
    const m = mount("?scope=global&frame=1&section=" + section);
    assert.equal(m.win.testSelection.section, "tiers");
    assert.equal(new URL(m.win.testScopeHref("global"), origin).searchParams.get("section"), "tiers");
  }
});

test("supervisor shortcut opens Tier Routing with search and filters cleared", () => {
  const source = readSettingsSource();
  const action = source.match(/    function showTierRouting\(\) \{([\s\S]*?)\n    \}/);
  assert.ok(action);
  const pressed = [], sections = [];
  const state = {
    search: {value: "supervisor"}, filter: "overridden",
    view: {querySelector: () => ({querySelectorAll: () => [0, 1, 2].map(i => ({
      setAttribute: (key, value) => pressed.push([i, key, value])
    }))})},
    selectSection: section => sections.push(section)
  };
  vm.runInNewContext(action[1], Object.assign({state}, state));
  assert.equal(state.search.value, "");
  assert.equal(state.filter, "all");
  assert.deepEqual(sections, ["tier_routing"]);
  assert.deepEqual(pressed.map(item => item[2]), ["true", "false", "false"]);
  assert.match(source, /key === "agent.worker_supervisor"/);
  assert.match(source, /accountLink\("js.settings.supervisor.tier_routing", showTierRouting\)/);
});

test("legacy profiles URL opens execution and carries the canonical section into layer links", () => {
  const m = mount("?scope=global&section=profiles&frame=1");
  assert.equal(m.win.testSelection.section, "execution");
  assert.equal(new URL(m.win.testScopeHref("global"), origin).searchParams.get("section"), "execution");
});

for (const section of ["workflow", "tiers", "agents", "tier_routing"]) {
  test(`settings deep link preserves ${section}`, () => {
    const shell = loadShell({}, {});
    assert.equal(shell.settingsHref("global", "", "", "", section), `/settings?scope=global&section=${section}`);
  });
}
test("only the tier matrix belongs to tiers and every locale names both sections", () => {
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  assert.deepEqual(catalog.filter(s => s.section === "tiers").map(s => s.key), ["agents.tier"]);
  for (const locale of fs.readdirSync(path.join(__dirname, "..", "wsi18n", "tables"))) {
    if (!locale.endsWith(".json")) continue;
    const table = JSON.parse(fs.readFileSync(path.join(__dirname, "..", "wsi18n", "tables", locale), "utf8"));
    for (const section of ["tiers", "agents"]) {
      assert.ok(table[`js.settings.section.${section}`], locale);
      assert.ok(table[`js.settings.section_note.${section}`], locale);
    }
  }
});

for (const provider of ["openai", "openrouter", "local"]) {
  test(`Account ${provider} model link retains provider highlighting and focuses its tier row`, () => {
    const source = readSettingsSource();
    const select = source.match(/    function selectSection\(name, provider\) \{[\s\S]*?\n    \}/)[0];
    const show = source.match(/    function showTiers\(provider\) \{[\s\S]*?\n    \}/)[0];
    const link = read("dashboard-settings-account-runtime.js").match(new RegExp('onModelLink: (\\(\\) => showTiers\\("' + provider + '"\\))'))[1];
    const sync = read("dashboard-settings-tier-matrix.js").match(/        function syncProvider\(\) \{([\s\S]*?)\n        \}/)[1];
    const {doc} = createFakeDOM();
    const row = doc.createElement("tr"), tab = doc.createElement("button");
    let focused = null;
    row.focus = () => { focused = row; };
    tab.focus = () => { focused = tab; };
    row.scrollIntoView = tab.scrollIntoView = () => {};
    const modelProvider = provider === "local" ? "local/test-endpoint" : provider;
    const state = {
      activeSection: "account", focusedTierProvider: "", filter: "overridden",
      search: {value: "old search"}, buckets: new Map(), selection: {},
      view: {classList: {toggle() {}}, querySelector: () => ({querySelectorAll: () => []}), querySelectorAll: () => []},
      content: {querySelector: selector => selector === "tr.account-focus" ? (row.classList.contains("account-focus") ? row : null) : tab},
      account: {closeEditors() {}}, voice: null, appearancePanel: null,
      sectionVisible: () => true, searchUI: {query: () => ""}, isMachineSection: () => false,
      window: {WsShell: {settingsSelect() {}}}, send() {}, renderHeader() {}, probeCompanionAttention() {},
      row, remedy: {dataset: {}}, ctx: {syncAccountRemedy() {}}, value: {provider: modelProvider},
      inputs: [{value: "werk"}, {value: "test-model"}],
      cb: {modelSelection: () => ({model: "test-model", provider: modelProvider})}
    };
    state.state = state;
    const sandbox = vm.createContext(state);
    state.backend = () => state.inputs[0].value.trim().toLowerCase() || "werk";
    state.getFocusedTierProvider = () => state.focusedTierProvider;
    state.renderContent = () => vm.runInContext(sync, sandbox);
    vm.runInContext(select + "\n" + show + "\n(" + link + ")()", sandbox);
    assert.equal(state.activeSection, "tiers");
    assert.equal(state.focusedTierProvider, provider);
    assert.equal(state.buckets.get("agents.tier"), "werk");
    assert.ok(row.classList.contains("account-focus"));
    assert.equal(focused, row, "focus lands on matching provider row rather than bucket tab");
    vm.runInContext('selectSection("agents")', sandbox);
    assert.equal(state.focusedTierProvider, "", "leaving tiers clears provider focus");
  });
}
