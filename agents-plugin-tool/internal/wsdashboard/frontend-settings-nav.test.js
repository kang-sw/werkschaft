// The Settings sidebar is a uniform two-depth tree: six semantic groups, every section under a header.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const { readAssetSource } = require("./testdata/asset-source.cjs");
const read = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
const win = {};
vm.runInNewContext(read("dashboard-settings-nav.js"), {window: win});
const nav = win.WsSettingsNav;

function node(tag, cls, text) {
  const attrs = {};
  return {tag, cls, text: text || "", dataset: {}, children: [], attrs,
    setAttribute(k, v) { attrs[k] = v; }};
}

function readSettingsSource() {
  return ["dashboard-settings-sections.js", "dashboard-settings-render.js", "dashboard-settings.js"].map(read).join("\n;\n");
}


function render(hidden = [], active = "workflow") {
  const clicks = [];
  const ctx = {
    el: node, tr: k => k, sectionName: n => "section:" + n, active,
    button(cls, text, fn) { const b = node("button", cls, text); b.click = fn; return b; },
    append(parent, ...kids) { parent.children.push(...kids); return parent; },
    visible: n => !hidden.includes(n), select: n => clicks.push(n)
  };
  return {nodes: nav.render(ctx), clicks};
}

const groupsOf = nodes => {
  const out = [];
  for (const n of nodes) {
    if (n.cls === "snav-group-lbl") out.push({id: n.dataset.settingsNavGroup, label: n.text, items: []});
    else out[out.length - 1].items.push(n);
  }
  return out;
};

test("the sidebar renders exactly six semantic groups in the approved order", () => {
  const groups = groupsOf(render().nodes);
  assert.deepEqual(groups.map(g => [g.id, g.label, g.items.map(b => b.dataset.settingsSection)]), [
    ["account-auth", "js.settings.nav.account_auth", ["account", "http_auth", "voice"]],
    ["agents-models", "js.settings.nav.agents_models", ["tiers", "tier_routing", "agents"]],
    ["workflow", "js.settings.nav.workflow", ["workflow", "execution", "compaction", "review", "prompts"]],
    ["appearance", "js.settings.nav.appearance", ["appearance", "scenery"]],
    ["companion", "js.settings.nav.companion", ["companion", "companion_avatars", "companion_soul"]],
    ["system-adapters", "js.settings.nav.system_adapters", ["hosted", "adapters", "extensions", "about"]]
  ]);
});

test("no section is ungrouped: the first node is a header and all 20 sections are covered once", () => {
  const {nodes} = render();
  assert.equal(nodes[0].cls, "snav-group-lbl");
  assert.ok(nodes.every(n => n.cls === "snav-group-lbl" || n.cls === "snav-btn"), "no separator or loose node kinds");
  const sections = nodes.filter(n => n.cls === "snav-btn").map(b => b.dataset.settingsSection);
  assert.equal(sections.length, 20);
  assert.deepEqual([...sections].sort(), [...nav.order].sort());
  assert.equal(new Set(sections).size, 20);
  const src = readSettingsSource();
  const list = src.match(/var sections = \[([^\]]*)\]/)[1].match(/"[a-z_]+"/g).map(s => s.slice(1, -1));
  assert.deepEqual(list, [...nav.order], "the page's section list matches the sidebar order");
});

test("the companion child uses the General nav label and keeps its section and group hooks", () => {
  const {nodes} = render();
  const btn = nodes.find(n => n.dataset.settingsSection === "companion");
  assert.equal(btn.children[1].text, "js.settings.nav.companion_general");
  assert.equal(btn.dataset.settingsSection, "companion");
  assert.equal(btn.attrs["aria-label"], "section:companion \u00b7 js.settings.nav.companion_general");
  assert.equal(btn.children[2].cls, "snav-lbl-full");
  assert.equal(btn.children[2].text, "section:companion");
  assert.equal(nodes.find(n => n.dataset.settingsSection === "companion_avatars").attrs["aria-label"], undefined);
  const hdr = nodes.find(n => n.dataset.settingsNavGroup === "companion");
  assert.equal(hdr.text, "js.settings.nav.companion");
  // Other children keep their section title; the right-pane title is untouched.
  assert.equal(nodes.find(n => n.dataset.settingsSection === "companion_avatars").children[1].text, "section:companion_avatars");
  assert.match(readSettingsSource(), /el\("h2", "", sectionName\(state\.activeSection\)\)/);
});

test("hiding every account-auth section drops the whole group with no dangling header or separator", () => {
  const {nodes} = render(["account", "http_auth", "voice"]);
  assert.ok(!nodes.some(n => n.dataset.settingsNavGroup === "account-auth"));
  assert.ok(!nodes.some(n => ["account", "http_auth", "voice"].includes(n.dataset.settingsSection)));
  const groups = groupsOf(nodes);
  assert.deepEqual(groups.map(g => g.id), ["agents-models", "workflow", "appearance", "companion", "system-adapters"]);
  assert.ok(groups.every(g => g.items.length > 0), "no header without children");
  // Dividers are CSS-only: first label gets none, so nothing can double up or trail.
  const css = readAssetSource("wsdashboard", "dashboard-settings.css");
  assert.match(css, /\.snav-group-lbl:not\(:first-child\)\s*\{[^}]*border-top/);
  assert.ok(!css.includes(".snav-sep {"), "no separator element rule remains");
});

test("hiding only voice keeps the rest of the account group; active and click wire through", () => {
  const {nodes, clicks} = render(["voice"], "prompts");
  const groups = groupsOf(nodes);
  assert.deepEqual(groups.find(g => g.id === "account-auth").items.map(b => b.dataset.settingsSection), ["account", "http_auth"]);
  assert.equal(nodes.find(n => n.dataset.settingsSection === "prompts").attrs["aria-current"], "true");
  assert.equal(nodes.find(n => n.dataset.settingsSection === "workflow").attrs["aria-current"], "false");
  nodes.find(n => n.dataset.settingsSection === "adapters").click();
  assert.deepEqual(clicks, ["adapters"]);
});

test("the nav module loads before dashboard-settings.js in the bundle", () => {
  const pages = require("./testdata/pages-source.cjs").pagesSource();
  const nav = pages.indexOf('get("dashboard-settings-nav.js")');
  assert.ok(nav > 0 && nav < pages.indexOf('get("dashboard-settings.js")'));
});

test("group headers wrap instead of overflowing, and narrow layouts show the full companion title", () => {
  const css = readAssetSource("wsdashboard", "dashboard-settings.css");
  const lbl = css.match(/\n\.snav-group-lbl \{([^}]*)\}/)[1];
  assert.ok(!/white-space:\s*nowrap/.test(lbl), "long uppercase headers must be able to wrap");
  assert.match(lbl, /overflow-wrap:\s*anywhere/);
  assert.match(css, /\n\.snav-lbl-full \{ display: none; \}/);
  const narrow = css.slice(css.indexOf("@media (max-width: 820px)"));
  assert.match(narrow, /\.snav-lbl-sub \{ display: none; \}\s*\.snav-lbl-full \{ display: inline; \}/);
  assert.ok(!css.includes(".snav-group-lbl, .snav-group-lbl:not"), "no redundant narrow-hide selector");
});

test("legacy profiles routes resolve to execution and dashboard counts only panel rows", () => {
  const src = readSettingsSource();
  assert.match(src, /if \(requestedSection === "profiles"\) requestedSection = "execution";/);
  assert.match(src, /if \(name === "profiles"\) name = "execution";/);
  const catalog = JSON.parse(read("dashboard-settings-catalog.json"));
  // Voice and extension-source rows render on their own surfaces; every other dashboard row is a panel row.
  const dashboard = catalog.filter(spec => spec.section === "dashboard");
  const panel = dashboard.filter(spec => !/^dashboard\.(voice_|extension_sources$)/.test(spec.key));
  assert.ok(panel.length > 0 && panel.length < dashboard.length);
  assert.deepEqual(dashboard.filter(spec => !spec.surface).map(spec => spec.key), panel.map(spec => spec.key));
});
