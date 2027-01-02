const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const assetsDir = path.join(__dirname, "assets");
const tablesDir = path.join(__dirname, "../wsi18n/tables");
const readAsset = name => fs.readFileSync(path.join(assetsDir, name), "utf8");
const readLocale = code => JSON.parse(fs.readFileSync(path.join(tablesDir, `${code}.json`), "utf8"));
const catalog = JSON.parse(readAsset("dashboard-settings-catalog.json"));
const enTable = readLocale("en");
function fmtT(table) {
return (key, ...args) => {
let out = Object.prototype.hasOwnProperty.call(table, key) ? table[key] : key;
args.forEach((arg, idx) => { out = out.replaceAll(`{${idx}}`, String(arg)); });
return out;
};
}
function createFakeDOM() {
class FakeClassList {
constructor(el) { this.el = el; this.set = new Set(); }
add(...cls) { cls.filter(Boolean).forEach(c => this.set.add(c)); this.sync(); }
remove(...cls) { cls.forEach(c => this.set.delete(c)); this.sync(); }
toggle(c, force) {
const on = force === undefined ? !this.set.has(c) : !!force;
if (on) this.set.add(c); else this.set.delete(c);
this.sync();
return on;
}
contains(c) { return this.set.has(c); }
sync() { this.el._className = [...this.set].join(" "); }
setFrom(s) { this.set = new Set(String(s || "").split(/\s+/).filter(Boolean)); this.sync(); }
}
class FakeText {
constructor(text) { this.nodeType = 3; this.textContent = String(text); this.parentNode = null; }
}
class FakeElement {
constructor(tag) {
this.nodeType = 1;
this.tagName = String(tag).toUpperCase();
this.children = [];
this.childNodes = [];
this.attrs = new Map();
this.listeners = new Map();
this.style = {
_props: new Map(),
setProperty(k, v) { this._props.set(k, String(v)); },
removeProperty(k) { this._props.delete(k); },
getPropertyValue(k) { return this._props.get(k) || ""; }
};
this.parentNode = null;
this.hidden = false;
this.disabled = false;
this.value = "";
this.scrollTop = 0;
this.scrolledIntoView = 0;
this.focused = 0;
this._text = "";
this._className = "";
this.classList = new FakeClassList(this);
this.dataset = new Proxy({}, {
get: (_, p) => this.attrs.get("data-" + String(p).replace(/[A-Z]/g, m => "-" + m.toLowerCase())),
set: (_, p, v) => {
this.attrs.set("data-" + String(p).replace(/[A-Z]/g, m => "-" + m.toLowerCase()), String(v));
return true;
},
deleteProperty: (_, p) => {
this.attrs.delete("data-" + String(p).replace(/[A-Z]/g, m => "-" + m.toLowerCase()));
return true;
}
});
}
get parentElement() { return this.parentNode && this.parentNode.nodeType === 1 ? this.parentNode : null; }
get isConnected() {
let cur = this;
while (cur) { if (cur === doc.body || cur === doc.documentElement) return true; cur = cur.parentNode; }
return false;
}
get firstElementChild() { return this.children[0] || null; }
get nextElementSibling() {
if (!this.parentNode) return null;
const i = this.parentNode.children.indexOf(this);
return i >= 0 ? this.parentNode.children[i + 1] || null : null;
}
contains(node) {
let cur = node;
while (cur) { if (cur === this) return true; cur = cur.parentNode; }
return false;
}
replaceWith(next) {
if (!this.parentNode) return;
this.parentNode.insertBefore(next, this);
this.remove();
}
get firstChild() { return this.childNodes[0] || null; }
get lastChild() { return this.childNodes[this.childNodes.length - 1] || null; }
get className() { return this._className; }
set className(v) { this.classList.setFrom(v); }
get textContent() {
if (!this.childNodes.length) return this._text;
return this.childNodes.map(c => c.textContent).join("");
}
set textContent(v) {
this.childNodes.forEach(c => { c.parentNode = null; });
this.children = [];
this.childNodes = [];
this._text = String(v == null ? "" : v);
}
setAttribute(k, v) {
if (k === "class") this.className = v;
else this.attrs.set(k, String(v));
}
getAttribute(k) { return k === "class" ? this.className : (this.attrs.has(k) ? this.attrs.get(k) : null); }
hasAttribute(k) { return k === "class" ? !!this.className : this.attrs.has(k); }
removeAttribute(k) { this.attrs.delete(k); }
toggleAttribute(k, force) {
const on = force === undefined ? !this.attrs.has(k) : !!force;
if (on) this.attrs.set(k, ""); else this.attrs.delete(k);
return on;
}
_detach(node) {
if (node.parentNode) {
const p = node.parentNode;
p.childNodes = p.childNodes.filter(x => x !== node);
p.children = p.children.filter(x => x !== node);
}
}
append(...nodes) {
for (const n of nodes) {
if (n === null || n === undefined) continue;
const item = typeof n === "string" || typeof n === "number" ? new FakeText(n) : n;
this._detach(item);
item.parentNode = this;
this.childNodes.push(item);
if (item.nodeType === 1) this.children.push(item);
}
}
prepend(...nodes) {
const items = nodes.filter(n => n !== null && n !== undefined)
.map(n => (typeof n === "string" || typeof n === "number" ? new FakeText(n) : n));
items.forEach(item => { this._detach(item); item.parentNode = this; });
this.childNodes.unshift(...items);
this.children = this.childNodes.filter(c => c.nodeType === 1);
}
insertBefore(node, ref) {
this._detach(node);
node.parentNode = this;
const idx = ref ? this.childNodes.indexOf(ref) : -1;
if (idx < 0) this.childNodes.push(node);
else this.childNodes.splice(idx, 0, node);
this.children = this.childNodes.filter(c => c.nodeType === 1);
return node;
}
replaceChildren(...nodes) {
this.childNodes.forEach(c => { c.parentNode = null; });
this.childNodes = [];
this.children = [];
this._text = "";
this.append(...nodes);
}
remove() { this._detach(this); this.parentNode = null; }
addEventListener(type, fn) {
if (!this.listeners.has(type)) this.listeners.set(type, []);
this.listeners.get(type).push(fn);
}
dispatchEvent(ev) {
ev.target = ev.target || this;
for (const fn of this.listeners.get(ev.type) || []) fn(ev);
}
click() {
if (!this.disabled) this.dispatchEvent({type: "click", target: this, preventDefault() {}, stopPropagation() {}});
}
focus() { this.focused += 1; }
scrollIntoView() { this.scrolledIntoView += 1; }
matches(sel) {
return sel.split(",").map(s => s.trim()).filter(Boolean).some(part => matchesSimple(this, part));
}
closest(sel) {
let cur = this;
while (cur && cur.nodeType === 1) { if (cur.matches(sel)) return cur; cur = cur.parentNode; }
return null;
}
querySelectorAll(sel) {
const out = [];
const walk = node => {
for (const c of node.children) {
if (matchesSelector(c, sel)) out.push(c);
walk(c);
}
};
walk(this);
return out;
}
querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}
function matchesSimple(el, part) {
let rem = part;
const tagMatch = rem.match(/^[a-zA-Z0-9_-]+/);
if (tagMatch) {
if (el.tagName !== tagMatch[0].toUpperCase()) return false;
rem = rem.slice(tagMatch[0].length);
}
const attrParts = [];
rem = rem.replace(/\[([^\]=]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]]*)))?\]/g, (_, k, v1, v2, v3) => {
attrParts.push([k, v1 ?? v2 ?? v3]);
return "";
});
for (const m of rem.matchAll(/\.([a-zA-Z0-9_-]+)/g)) {
if (!el.classList.contains(m[1])) return false;
}
for (const [k, expected] of attrParts) {
if (!el.attrs.has(k)) return false;
if (expected !== undefined && el.attrs.get(k) !== expected) return false;
}
return true;
}
function matchesSelector(el, sel) {
return sel.split(",").map(s => s.trim()).filter(Boolean).some(chain => {
const parts = chain.split(/\s+/).filter(Boolean);
if (!matchesSimple(el, parts[parts.length - 1])) return false;
let cur = el.parentElement;
for (let i = parts.length - 2; i >= 0; i--) {
while (cur && !matchesSimple(cur, parts[i])) cur = cur.parentElement;
if (!cur) return false;
cur = cur.parentElement;
}
return true;
});
}
const docListeners = [];
const doc = {
documentElement: new FakeElement("html"),
body: new FakeElement("body"),
title: "Settings",
createElement: tag => new FakeElement(tag),
createElementNS: (_, tag) => new FakeElement(tag),
createTextNode: text => new FakeText(text),
addEventListener(type, fn, capture) { docListeners.push({type, fn, capture: !!capture}); },
removeEventListener() {},
querySelector: sel => doc.body.querySelector(sel),
querySelectorAll: sel => doc.body.querySelectorAll(sel)
};
doc.documentElement.append(doc.body);
return {doc, docListeners, FakeElement};
}
function makeEntries() {
const entries = [];
for (const spec of catalog) {
if (spec.key === "worktree.profile.*") {
for (const name of ["full", "housekeeping"]) {
entries.push({
key: `worktree.profile.${name}`, type: "object", selectors: {}, editable: false,
disabled_reason: "profile_read_only", value: {hooks: {}}, default: {hooks: {}},
layers: [{scope: "builtin", status: "set", value: {hooks: {}}}]
});
}
continue;
}
if (spec.key === "agent.profile.*") {
entries.push({
key: "agent.profile.explorer", type: "object", selectors: {}, editable: false,
disabled_reason: "profile_read_only", value: {tier: "small"}, default: {tier: "small"},
layers: [{scope: "builtin", status: "set", value: {tier: "small"}}]
});
continue;
}
if (spec.key === "agents.tier") {
for (const h of ["claude", "codex"]) {
const layers = [{scope: "builtin", status: "set", value: {backend: h, model: "haiku"}}];
if (h === "codex") layers.push({scope: "global", status: "set", selected: {backend: h, model: "gpt-5"}, value: {backend: h, model: "gpt-5"}});
entries.push({
key: "agents.tier", type: "object", selectors: {harness: h, tier: "small"}, editable: true,
value: h === "codex" ? {backend: h, model: "gpt-5"} : {backend: h, model: "haiku"},
default: {backend: h, model: "haiku"}, layers
});
}
continue;
}
if (spec.key === "prompt.*") {
entries.push({
key: "prompt.implement", type: "string", selectors: {}, editable: true,
value: "seed", default: "seed", layers: [{scope: "builtin", status: "set", value: "seed"}]
});
continue;
}
if (spec.key === "preference.*") continue;
const isHarnessScoped = Array.isArray(spec.selectors) && spec.selectors.includes("harness");
const overridden = spec.key === "review.watermark_mode" || spec.key === "claude.compaction_summary";
const baseVal = spec.type === "boolean" ? false : spec.type === "integer" ? 100 : (spec.choices ? spec.choices[0] : "val");
const layers = [{scope: "builtin", status: "set", value: baseVal}];
if (overridden) layers.push({scope: "global", status: "set", selected: baseVal, value: baseVal});
entries.push({
key: spec.key, type: spec.type, selectors: isHarnessScoped ? {harness: "*"} : {},
editable: spec.control !== "werk_endpoints", value: baseVal, default: baseVal, layers
});
if (spec.key === "compaction.idle_nudge_seconds" || spec.key === "workflow.whiteboard_enabled") {
const ovVal = spec.type === "boolean" ? true : 900;
entries.push({
key: spec.key, type: spec.type, selectors: {harness: "codex"},
editable: true, value: ovVal, default: baseVal,
layers: [
{scope: "builtin", status: "set", value: baseVal},
{scope: "global", status: "set", selected: ovVal, value: ovVal}
]
});
}
}
return entries;
}
async function mountSettings(opts = {}) {
const {
modal = false,
withAccount = true,
withVoice = true,
withExtensions = true,
withAbout = true,
withCompanion = false,
withCompactionWidget = true,
withExtras = true,
extraQuery = "",
locale = enTable
} = opts;
const {doc, docListeners} = createFakeDOM();
const view = doc.createElement("main");
view.setAttribute("data-settings-view", "1");
if (withAccount) view.setAttribute("data-settings-account", "1");
const shd = doc.createElement("div");
shd.className = "shd";
const targetDisplay = doc.createElement("span");
targetDisplay.setAttribute("data-settings-target-display", "1");
targetDisplay.append(doc.createElement("span"), doc.createElement("code"));
shd.append(targetDisplay);
const prec = doc.createElement("div");
prec.setAttribute("data-settings-precedence", "1");
const filterBar = doc.createElement("div");
filterBar.className = "filter-bar";
const searchWrap = doc.createElement("div");
searchWrap.className = "search-wrap";
const search = doc.createElement("input");
search.className = "search-input";
search.setAttribute("data-settings-search", "1");
searchWrap.append(search);
const filters = doc.createElement("div");
filters.setAttribute("data-settings-filters", "1");
const count = doc.createElement("span");
count.setAttribute("data-settings-count", "1");
filterBar.append(searchWrap, filters, count);
const sectionsNav = doc.createElement("nav");
sectionsNav.setAttribute("data-settings-sections", "1");
const content = doc.createElement("div");
content.setAttribute("data-settings-content", "1");
view.append(shd, prec, filterBar, sectionsNav, content);
doc.body.append(view);
const messages = [];
const winListeners = [];
const timers = [];
const url = new URL("http://localhost:4123/settings?scope=global&frame=1" + (modal ? "&modal=1" : "") + extraQuery);
const store = new Map();
const win = {
localStorage: {
getItem: k => (store.has(k) ? store.get(k) : null),
setItem: (k, v) => { store.set(k, String(v)); },
removeItem: k => { store.delete(k); }
},
parent: {
location: {hash: ""},
document: {querySelectorAll: () => [], addEventListener() {}, removeEventListener() {}},
addEventListener() {},
removeEventListener() {},
postMessage: msg => messages.push(msg)
},
WsSettingsCatalog: catalog,
WsSettingsExtension: {},
WsSettingsCombobox: {
attach: inp => ({node: inp, refresh() {}, setValue() {}, setOptions() {}, dispose() {}}),
modelKey: m => m || "",
backendOptions: () => [],
modelOptions: () => [],
effortOptions: () => [],
closeActive: () => false
},
wsT: fmtT(locale),
WsSettingsTierRouting: {
render() {
const card = doc.createElement("section");
card.className = "sgroup tr-card";
card.dataset.tierRouting = "1";
return card;
}
},
addEventListener(type, fn, capture) { winListeners.push({type, fn, capture: !!capture}); },
removeEventListener() {}
};
if (withAccount) {
const accPanel = doc.createElement("div");
accPanel.className = "account-panel";
win.WsSettingsAccount = {
create: () => ({
panel: accPanel,
attention: () => 0,
ensureEndpoints() {},
refreshStatus() {},
closeEditors() {},
focus() {},
providerIssue: () => "",
voiceDeps: () => ({})
})
};
}
if (withAccount && withVoice) {
const vEl = doc.createElement("div");
vEl.className = "voice-inner";
win.WsSettingsVoice = {
create: () => ({element: vEl, render() {}, closeEditors() {}, focus() {}, applyConfigSnapshot() {}})
};
}
if (withExtensions) {
const eEl = doc.createElement("div");
eEl.className = "extensions-inner";
win.WsSettingsExtensions = {
create: () => ({element: eEl, refresh() {}, teardownPanels() {}})
};
}
const aboutCalls = {open: 0, teardown: 0, destroy: 0};
if (withAbout) {
const aEl = doc.createElement("div");
aEl.className = "about-inner";
win.WsSettingsAbout = {
create: () => ({
element: aEl,
open() { aboutCalls.open++; },
teardown() { aboutCalls.teardown++; },
destroy() { aboutCalls.destroy++; }
})
};
}
if (withCompanion) {
let memTab = "soul";
let lastCompanionRerender = null;
win.WsSettingsCompanion = {
triggerRerender() { if (lastCompanionRerender) lastCompanionRerender(); },
render(cfg) {
lastCompanionRerender = cfg.rerender;
const panel = doc.createElement("div");
panel.className = "cs-panel";
panel.dataset.companionSettingsPanel = "1";
panel.dataset.subpage = cfg.section;
if (cfg.section === "scenery") {
// The real module hosts the Weather card inside the Scenery section.
const weather = win.WsSettingsAppearanceWeather.create(cfg);
if (typeof weather.sync === "function") weather.sync();
panel.append(weather.element);
} else if (cfg.section === "companion_avatars") {
const hero = doc.createElement("section");
hero.dataset.companionAvatarHero = "1";
const srcGroup = doc.createElement("section");
srcGroup.dataset.companionGroup = "sources";
panel.append(hero, srcGroup);
} else if (cfg.section === "companion_soul") {
const soulEntry = cfg.entries.find(e => e.key === "dashboard.companion_soul");
const soulSpec = cfg.specFor("dashboard.companion_soul");
if (soulEntry && soulSpec) panel.append(cfg.renderRow(soulEntry, soulSpec));
const syncBtn = doc.createElement("button");
syncBtn.dataset.companionMemoryTab = "sync";
syncBtn.setAttribute("aria-selected", String(memTab === "sync"));
syncBtn.addEventListener("click", () => {
memTab = "sync";
cfg.rerender();
});
panel.append(syncBtn);
if (memTab === "sync") {
const dirEntry = cfg.entries.find(e => e.key === "dashboard.companion_soul_dir");
const dirSpec = cfg.specFor("dashboard.companion_soul_dir");
if (dirEntry && dirSpec) panel.append(cfg.renderRow(dirEntry, dirSpec));
}
}
return panel;
}
};
}
if (withCompactionWidget) {
win.WsCompactionWidget = {
render(cfg) {
let activeRole = cfg.initialRole || "lead";
const root = doc.createElement("section");
root.className = "sgroup cmp-widget";
root.dataset.cmpWidget = "1";
const renderFields = () => {
root.replaceChildren();
const slots = activeRole === "worker"
? ["worker_advisory", "worker_hard"]
: ["lead_advisory", "lead_hard"];
slots.forEach(slot => {
const item = cfg.values[slot];
if (!item) return;
const field = doc.createElement("div");
field.className = "cmp-field";
field.dataset.configKey = item.key;
root.append(field);
});
};
root.getRole = () => activeRole;
root.setRole = next => {
activeRole = next;
if (cfg.onRoleChange) cfg.onRoleChange(next);
renderFields();
};
renderFields();
return root;
}
};
}
win.window = win;
const shellCtx = {window: win, URL, URLSearchParams, location: url, history: {state: null, replaceState() {}}};
vm.runInNewContext(readAsset("shell.js"), shellCtx);
const entries = opts.entries ?? makeEntries();
const ctx = {
window: win,
document: doc,
location: url,
URL,
URLSearchParams,
Map,
Set,
WeakSet,
Event: class { constructor(type) { this.type = type; } },
setTimeout(fn, ms) {
const id = timers.length + 1;
timers.push({id, fn, ms, cleared: false});
return id;
},
clearTimeout(id) {
const item = timers.find(t => t.id === id);
if (item) item.cleared = true;
},
fetch: async reqUrl => {
if (String(reqUrl).startsWith("/api/weather/")) return {ok: false, status: 404, json: async () => ({})};
if (!String(reqUrl).startsWith("/api/config/snapshot")) throw new Error("unexpected fetch " + reqUrl);
return {ok: true, status: 200, json: async () => ({scope: "global", target: "", context: {worktree: "", session: ""}, entries})};
}
};
vm.createContext(ctx);
if (withExtras) vm.runInContext(readAsset("dashboard-settings-extras.js"), ctx);
for (const name of [
"dashboard-settings-weather.js",
"dashboard-settings-appearance-messenger.js",
"dashboard-settings-appearance-controls.js",
"dashboard-settings-appearance.js",
"dashboard-settings-rows-controls.js",
"dashboard-settings-rows.js",
"dashboard-settings-tier-matrix.js",
"dashboard-settings-nav.js",
"dashboard-settings-preferences.js",
"dashboard-settings-search.js",
"dashboard-settings-adapters.js",
"dashboard-settings-sections.js", "dashboard-settings-render.js", "dashboard-settings.js"
]) {
vm.runInContext(readAsset(name), ctx);
}
for (let i = 0; i < 4; i++) await new Promise(resolve => setImmediate(resolve));
function typeSearch(value) {
search.value = value;
search.dispatchEvent({type: "input", target: search});
}
function dispatchKey(key, fields = {}) {
const ev = Object.assign({
key,
defaultPrevented: false,
stopped: false,
preventDefault() { this.defaultPrevented = true; },
stopPropagation() { this.stopped = true; }
}, fields);
for (const l of winListeners.filter(x => x.type === "keydown" && x.capture)) {
if (ev.stopped) break;
l.fn(ev);
}
if (!ev.stopped) {
for (const l of docListeners.filter(x => x.type === "keydown" && x.capture)) {
if (ev.stopped) break;
l.fn(ev);
}
}
if (!ev.stopped) {
for (const l of docListeners.filter(x => x.type === "keydown" && !x.capture)) {
if (ev.stopped) break;
l.fn(ev);
}
}
return ev;
}
function clickSection(secId) {
const btn = sectionsNav.querySelectorAll("[data-settings-section]").find(b => b.dataset.settingsSection === secId);
assert.ok(btn, `left-rail button for ${secId} must exist`);
btn.click();
}
return {view, doc, win, search, searchWrap, filters, sectionsNav, content, messages, timers, aboutCalls, typeSearch, dispatchKey, clickSection};
}
test("pages.go registers dashboard-settings-search.js before dashboard-settings.js and dashboard-settings-search.css after dashboard-settings.css", () => {
const pages = require("./testdata/pages-source.cjs").pagesSource();
const searchJS = pages.indexOf('get("dashboard-settings-search.js")');
const mainJS = pages.indexOf('get("dashboard-settings.js")');
assert.ok(searchJS > 0 && searchJS < mainJS, "search JS must load before dashboard-settings.js");
const baseCSS = pages.indexOf('get("dashboard-settings.css")');
const sectionsCSS = pages.indexOf('get("dashboard-settings-sections.css")');
const searchCSS = pages.indexOf('get("dashboard-settings-search.css")');
assert.ok(baseCSS > 0 && sectionsCSS > baseCSS && searchCSS > sectionsCSS, "settings-sections CSS must load between dashboard-settings.css and search CSS");
});
test("in-section .sgroup-head headers render for multi-subgroup sections and omit single-subgroup sections", async () => {
const h = await mountSettings();
h.clickSection("workflow");
// workflow: basic, whiteboard
assert.deepEqual(
h.content.querySelectorAll(".subgroup-block").map(n => n.dataset.subgroup),
["basic", "whiteboard"]
);
assert.deepEqual(
h.content.querySelectorAll(".sgroup-title").map(n => n.textContent),
[enTable["js.settings.subgroup.basic"], enTable["js.settings.subgroup.whiteboard"]]
);
// execution: worktree (with worktree.profile.* mounted in-place) + merge-guard
h.clickSection("execution");
const execBlocks = h.content.querySelectorAll(".subgroup-block");
assert.deepEqual(execBlocks.map(n => n.dataset.subgroup), ["worktree", "merge-guard"]);
const wtFamily = execBlocks[0].querySelector(".settings-profile-family");
assert.ok(wtFamily, "worktree.profile.* family renders in-place inside the worktree subgroup block");
assert.deepEqual(
wtFamily.querySelectorAll("[data-config-key]").map(n => n.dataset.configKey),
["worktree.profile.full", "worktree.profile.housekeeping"]
);
assert.equal(execBlocks[1].querySelector(".settings-profile-family"), null, "merge-guard does not contain profile cards");
// compaction, tier_routing, hosted: omit .sgroup-head
for (const sec of ["compaction", "tier_routing", "hosted"]) {
h.clickSection(sec);
assert.equal(h.content.querySelectorAll(".sgroup-head").length, 0, `${sec} omits .sgroup-head`);
}
// agents: delegation has a header; delegation (with agent.profile.*), supervisor, werk-search have headers
h.clickSection("tiers");
assert.ok(h.content.querySelector(".tier-group"), "tiers contains the matrix");
assert.equal(h.content.querySelectorAll(".subgroup-block").length, 0);
h.clickSection("agents");
assert.equal(h.content.querySelector(".tier-group"), null, "agents excludes the matrix");
const agentBlocks = h.content.querySelectorAll(".subgroup-block");
assert.deepEqual(agentBlocks.map(n => n.dataset.subgroup), ["delegation", "supervisor", "werk-search"]);
assert.ok(agentBlocks[0].querySelector(".settings-profile-family"), "agent.profile.* renders in-place inside delegation");
// adapters: claude -> 3 subgroups, agy -> 2 subgroups, dashboard -> 3 subgroups
h.clickSection("adapters");
assert.deepEqual(
h.content.querySelectorAll(".subgroup-block").map(n => n.dataset.subgroup),
["claude-compaction", "claude-terminal", "claude-conn"]
);
h.content.querySelectorAll(".subtab")[1].click();
assert.deepEqual(
h.content.querySelectorAll(".subgroup-block").map(n => n.dataset.subgroup),
["agy-wait", "agy-subagent"]
);
h.content.querySelectorAll(".subtab")[2].click();
assert.deepEqual(
h.content.querySelectorAll(".subgroup-block").map(n => n.dataset.subgroup),
["dash-net", "dash-notify", "dash-audit", "dash-harness"]
);
// Obsolete section === "profiles" branch is removed from dashboard-settings-extras.js
assert.doesNotMatch(readAsset("dashboard-settings-extras.js"), /section === "profiles"/);
});
test("search excludes configured hidden file settings while indexing other execution settings", async () => {
const entries = makeEntries();
const keys = ["fs.read_confinement", "fs.pipe.enabled"];
for (const key of keys) {
const hidden = entries.find(entry => entry.key === key);
assert.ok(hidden);
const pipe = key === "fs.pipe.enabled";
const builtin = pipe ? false : "off";
const value = pipe ? true : "enforce";
Object.assign(hidden, {
type: pipe ? "boolean" : "enum", enum: pipe ? undefined : ["off", "warn", "enforce"], default: builtin, value,
layers: [{scope: "builtin", status: "set", value: builtin}, {scope: "global", status: "set", selected: value, value}]
});
}
const h = await mountSettings({entries});
h.typeSearch("code_index.enabled");
assert.ok(h.content.querySelector("[data-search-hit-key='code_index.enabled']"));
for (const key of keys) {
h.typeSearch(key);
assert.equal(h.content.querySelectorAll(".search-hit").length, 0);
assert.ok(h.content.querySelector(".search-empty"));
}
});
test("cross-section search groups results in nav order, highlights matches, excludes deprecated keys, and gates voice/extensions by visibility", async () => {
const h = await mountSettings({withVoice: false, withExtensions: true});
// Deprecated keys never appear in search
h.typeSearch("workflow.profile");
assert.equal(h.content.querySelectorAll(".search-hit").length, 0, "workflow.profile is excluded");
assert.ok(h.content.querySelector(".search-empty"), "empty state renders when 0 matches");
h.typeSearch("git.merge_size_soft_lines");
assert.equal(h.content.querySelectorAll(".search-hit").length, 0, "deprecated merge_size_soft_lines is excluded");
// Unimplemented keys never appear in search; the deprecated dynamic
// classifier (6187) is excluded with them.
h.typeSearch("agent.tier_routing_dynamic");
assert.equal(h.content.querySelectorAll(".search-hit").length, 0, "unimplemented agent.tier_routing_dynamic and deprecated agent.tier_routing_dynamic_classifier are excluded");
// Positive sentinel first: a visible key must hit before asserting the
// deprecated agent.tiny absence below.
h.typeSearch("agent.child_waiting_days");
assert.equal(h.content.querySelectorAll("[data-search-hit-key='agent.child_waiting_days']").length, 1, "visible agent.child_waiting_days is searchable (sentinel)");
h.typeSearch("agent.tiny");
assert.equal(h.content.querySelectorAll(".search-hit").length, 0, "deprecated agent.tiny is excluded from search");
assert.equal(h.content.querySelectorAll("[data-search-hit-key='agent.tiny']").length, 0, "no agent.tiny search hit");
// Voice panel absent -> voice section & dashboard.voice_* omitted
h.typeSearch("voice");
assert.equal(
h.content.querySelectorAll("[data-search-section='voice']").length,
0,
"voice results omitted when voice panel is absent"
);
assert.equal(
h.content.querySelectorAll("[data-search-hit-key^='dashboard.voice_']").length,
0,
"dashboard.voice_* hits omitted when voice panel is absent"
);
// Extensions panel present -> marketplace/extensions hits appear
h.typeSearch("marketplace");
assert.equal(h.content.querySelectorAll("[data-search-section='extensions']").length, 1);
// About panel present -> license/notices keywords reach the About section
h.typeSearch("license");
assert.equal(h.content.querySelectorAll("[data-search-section='about']").length, 1, "license search hits the About section");
assert.equal(h.aboutCalls.open, 0, "search never opens the About panel (no /api/about fetch while searching)");
// Cross-section match across multiple sections with <mark class="qhit"> and nav sync
h.typeSearch("compaction");
const secs = h.content.querySelectorAll(".search-sec").map(s => s.dataset.searchSection);
assert.ok(secs.includes("compaction"), "matches compaction section");
assert.ok(secs.includes("adapters:claude"), "matches claude adapter compaction subgroup");
assert.ok(secs.indexOf("compaction") < secs.indexOf("adapters:claude"), "results preserve six-group nav order");
assert.ok(h.content.querySelectorAll("mark.qhit").length > 0, "highlights matched query tokens");
// Left-rail match-count sync
const cmpNav = h.sectionsNav.querySelector("[data-settings-section='compaction']");
const reviewNav = h.sectionsNav.querySelector("[data-settings-section='review']");
assert.ok(cmpNav.classList.contains("is-match"));
assert.ok(Number(cmpNav.querySelector(".cnt").textContent) > 0);
assert.ok(reviewNav.classList.contains("is-dimmed"));
assert.equal(reviewNav.querySelector(".cnt").textContent, "0");
// With voice enabled, searching voice finds both voice panel and dashboard.voice_* keys
const hVoice = await mountSettings({withVoice: true});
hVoice.typeSearch("dashboard.voice_backend");
assert.equal(hVoice.content.querySelectorAll("[data-search-section='voice']").length, 1);
assert.equal(hVoice.content.querySelectorAll("[data-search-hit-key='dashboard.voice_backend']").length, 1);
});
test("filter chips filter cross-section search results and custom panel metadata entries", async () => {
const h = await mountSettings();
// With filter === all, custom panel keyword "openrouter" matches account & voice
h.typeSearch("openrouter");
const panelSecs = h.content.querySelectorAll(".search-sec").map(s => s.dataset.searchSection);
assert.ok(panelSecs.includes("account"), "account panel matches openrouter");
assert.ok(panelSecs.includes("voice"), "voice panel matches openrouter");
// Activate "overridden" filter chip (index 1) -> only overridden snapshot keys match
h.typeSearch("review");
const allCount = h.content.querySelectorAll(".search-hit").length;
h.filters.children[1].click();
const overriddenKeys = h.content.querySelectorAll(".search-hit").map(n => n.dataset.searchHitKey);
assert.ok(allCount > overriddenKeys.length);
assert.deepEqual(overriddenKeys, ["review.watermark_mode"]);
});
test("clicking search hit or jump button navigates, switches adapter/compaction role tab, scrolls, and applies transient .krow-jump", async () => {
const h = await mountSettings();
// Jump to an AgY adapter key
h.typeSearch("agy.model_wait_timeout_seconds");
const agyHit = h.content.querySelector("[data-search-hit-key='agy.model_wait_timeout_seconds']");
assert.ok(agyHit, "finds agy.model_wait_timeout_seconds hit");
agyHit.click();
assert.equal(h.search.value, "", "clears search on jump");
const agyRow = h.content.querySelector("[data-config-key='agy.model_wait_timeout_seconds']");
assert.ok(agyRow, "switched to adapters -> agy and rendered target row");
assert.ok(agyRow.scrolledIntoView > 0, "scrolled target row into view");
assert.ok(agyRow.classList.contains("krow-jump"), "applied transient .krow-jump highlight");
// Timer clears transient .krow-jump
const lastTimer = h.timers[h.timers.length - 1];
lastTimer.fn();
assert.equal(agyRow.classList.contains("krow-jump"), false, "cleared .krow-jump after timeout");
// Jump to worker compaction threshold key via Enter key -> switches widget role tab to worker
h.typeSearch("compaction.worker_hard");
const cmpHit = h.content.querySelector("[data-search-hit-key='compaction.worker_hard']");
assert.ok(cmpHit);
cmpHit.dispatchEvent({type: "keydown", key: "Enter", preventDefault() {}, stopPropagation() {}});
const widget = h.content.querySelector("[data-cmp-widget='1']");
assert.ok(widget, "mounted compaction widget");
assert.equal(widget.getRole(), "worker", "switched compaction widget role tab to worker");
const field = h.content.querySelector("[data-config-key='compaction.worker_hard']");
assert.ok(field && field.classList.contains("krow-jump"), "highlighted compaction worker_hard field");
// Clicking .search-sec-jump clears search and opens the section directly
h.typeSearch("dash");
const dashJump = h.content.querySelector("[data-search-section='adapters:dashboard'] .search-sec-jump");
assert.ok(dashJump);
dashJump.click();
assert.equal(h.search.value, "");
assert.ok(h.content.querySelector("[data-subgroup='dash-net']"), "opened Dashboard adapter tab");
});
test("agent.disabled_harnesses routes to the adapters section-level bucket and chip-bar target", async () => {
const h = await mountSettings();
h.typeSearch("agent.disabled_harnesses");
const hit = h.content.querySelector("[data-search-hit-key='agent.disabled_harnesses']");
assert.ok(hit, "finds the retained catalog row in search");
assert.equal(hit.dataset.searchHitSection, "adapters", "hit is routed to adapters");
assert.equal(hit.dataset.searchHitTarget, "adapters-harness-policy", "hit targets the relocated chip bar");
const bucket = h.content.querySelector("[data-search-section='adapters']");
assert.ok(bucket, "section-level adapters result bucket exists");
assert.equal(h.content.querySelector("[data-search-section='adapters:claude']"), null, "no subtab bucket for the section-level row");
hit.click();
assert.equal(h.search.value, "", "clears search on jump");
const active = h.sectionsNav.querySelector("[aria-current='true']");
assert.equal(active && active.dataset.settingsSection, "adapters", "opened adapters section");
const policy = h.content.querySelector("[data-settings-search-target='adapters-harness-policy']");
assert.ok(policy, "relocated chip bar mounted at top of adapters");
assert.ok(policy.classList.contains("krow-jump"), "chip bar highlighted by search jump");
assert.ok(policy.scrolledIntoView > 0, "chip bar scrolled into view");
assert.ok(policy.focused > 0, "chip bar focused by search jump");
const subtabs = h.content.querySelector(".subtabs");
assert.ok(subtabs && h.content.children.indexOf(policy) < h.content.children.indexOf(subtabs), "chip bar sits above adapter subtabs");
});
test("?section=about deep-links to the About panel, opens it once, and tears it down on leave and on search", async () => {
const h = await mountSettings({extraQuery: "&section=about"});
const active = h.sectionsNav.querySelector("[aria-current='true']");
assert.equal(active && active.dataset.settingsSection, "about", "deep link selects the about section");
assert.ok(h.content.querySelector(".about-inner"), "about panel element is mounted");
assert.equal(h.aboutCalls.open, 1, "opening the section opens the panel once");
const teardownBefore = h.aboutCalls.teardown;
h.typeSearch("license");
assert.ok(h.aboutCalls.teardown > teardownBefore, "active search tears the About panel down");
h.typeSearch("");
const opensAfterSearch = h.aboutCalls.open;
assert.ok(opensAfterSearch >= 2, "clearing search re-opens the About panel");
const teardownBeforeLeave = h.aboutCalls.teardown;
h.clickSection("adapters");
assert.ok(h.aboutCalls.teardown > teardownBeforeLeave, "leaving the section tears the About panel down");
assert.equal(h.content.querySelector(".about-inner"), null, "about panel is unmounted after leave");
});
test("About section is hidden from the rail when the About panel script is absent", async () => {
const h = await mountSettings({withAbout: false});
assert.equal(h.sectionsNav.querySelector("[data-settings-section='about']"), null);
});

test("clear button, left-rail click, and capture-phase Escape clear search without closing settings modal", async () => {
const h = await mountSettings({modal: true});
const clearBtn = h.searchWrap.querySelector("[data-search-clear='1']");
assert.ok(clearBtn, ".search-clear button mounted dynamically in .search-wrap");
assert.equal(clearBtn.hidden, true, "hidden when search is empty");
// Typing reveals clear button
h.typeSearch("merge");
assert.equal(clearBtn.hidden, false);
// Escape from outside search input clears search and stops modal close
h.messages.length = 0;
const ev1 = h.dispatchKey("Escape", {target: h.content});
assert.equal(ev1.defaultPrevented, true);
assert.equal(ev1.stopped, true);
assert.equal(h.search.value, "");
assert.equal(clearBtn.hidden, true);
assert.equal(h.messages.filter(m => m.wsShell === "settings-close").length, 0, "modal did not close on search-clearing Escape");
assert.equal(h.sectionsNav.querySelectorAll(".is-match, .is-dimmed").length, 0, "restored nav classes");
// Second Escape when search is empty closes modal
h.dispatchKey("Escape", {target: h.content});
assert.equal(h.messages.filter(m => m.wsShell === "settings-close").length, 1, "second Escape closes modal");
// Clear button click clears search and focuses input
h.typeSearch("merge");
const prevFocus = h.search.focused;
clearBtn.click();
assert.equal(h.search.value, "");
assert.equal(clearBtn.hidden, true);
assert.equal(h.search.focused, prevFocus + 1);
// Clicking left-rail section while searching clears search and opens clicked section
h.typeSearch("compaction");
h.clickSection("review");
assert.equal(h.search.value, "");
assert.ok(h.content.querySelector("[data-subgroup='review-policy']"), "navigated to clicked section cleanly");
});
test("companion subpage keys route to companion_soul and companion_avatars instead of General", async () => {
const h = await mountSettings({withCompanion: true});
const cases = [
["dashboard.companion_soul", "companion_soul", "[data-config-key='dashboard.companion_soul']"],
["dashboard.companion_soul_dir", "companion_soul", "[data-config-key='dashboard.companion_soul_dir']"],
["dashboard.companion_sources", "companion_avatars", "[data-companion-group='sources']"],
["dashboard.companion_pack", "companion_avatars", "[data-companion-avatar-hero='1']"]
];
for (const [key, expectedSection, targetSelector] of cases) {
h.typeSearch(key);
const hit = h.content.querySelector(`[data-search-hit-key='${key}']`);
assert.ok(hit, `${key} appears in search results`);
assert.equal(hit.dataset.searchHitSection, expectedSection, `${key} routes to ${expectedSection}`);
hit.click();
assert.equal(h.search.value, "");
const active = h.sectionsNav.querySelector("[aria-current='true']");
assert.equal(active && active.dataset.settingsSection, expectedSection, `${key} activates ${expectedSection}`);
const panel = h.content.querySelector(`[data-companion-settings-panel][data-subpage='${expectedSection}']`);
assert.ok(panel, `${expectedSection} companion panel renders`);
const target = h.content.querySelector(targetSelector);
assert.ok(target && target.classList.contains("krow-jump"), `${key} highlights ${targetSelector}`);
h.win.WsSettingsCompanion.triggerRerender();
const afterRerender = h.content.querySelector(targetSelector);
assert.ok(afterRerender && afterRerender.classList.contains("krow-jump"), `${key} preserves highlight across async companion rerender`);
}
});
test("the private Companion Brain binding is never a search hit", async () => {
assert.ok(catalog.some(spec => spec.key === "dashboard.companion_work_binding"), "the catalog serves the binding");
const h = await mountSettings({withCompanion: true});
for (const query of ["dashboard.companion_work_binding", "companion_work", "binding"]) {
h.typeSearch(query);
assert.equal(h.content.querySelectorAll("[data-search-hit-key='dashboard.companion_work_binding']").length, 0, `${query} finds no binding hit`);
const hits = Array.from(h.content.querySelectorAll(".search-hit"), el => el.textContent).join("\n");
assert.doesNotMatch(hits, /companion_work_binding/, `${query} hits never show the raw key`);
}
h.typeSearch("dashboard.companion_work_tier");
assert.ok(h.content.querySelector("[data-search-hit-key='dashboard.companion_work_tier']"), "the work tier stays searchable");
});
test("all 11 locales provide every Phase 2 subgroup and search i18n key", () => {
const locales = ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"];
const keys = [
"js.settings.subgroup.basic",
"js.settings.subgroup.whiteboard",
"js.settings.subgroup.worktree",
"js.settings.subgroup.merge_guard",
"js.settings.subgroup.review_policy",
"js.settings.subgroup.ticket_policy",
"js.settings.subgroup.delegation",
"js.settings.subgroup.supervisor",
"js.settings.subgroup.werk_search",
"js.settings.subgroup.claude_compaction",
"js.settings.subgroup.claude_terminal",
"js.settings.subgroup.claude_conn",
"js.settings.subgroup.agy_wait",
"js.settings.subgroup.agy_subagent",
"js.settings.subgroup.dash_net",
"js.settings.subgroup.dash_notify",
"js.settings.subgroup.dash_audit",
"js.settings.search.clear",
"js.settings.search.clear_esc",
"js.settings.search.summary",
"js.settings.search.hit_count",
"js.settings.search.open_section",
"js.settings.search.empty",
"js.settings.search.panel.account",
"js.settings.search.panel.voice",
"js.settings.search.panel.extensions",
"js.settings.search.panel.about",
"js.settings.search.panel.companion_avatars",
"js.settings.search.panel.companion_soul"
];
for (const locale of locales) {
const table = readLocale(locale);
for (const key of keys) {
assert.equal(typeof table[key], "string", `${locale} missing ${key}`);
assert.notEqual(table[key].trim(), "", `${locale} empty ${key}`);
}
assert.match(table["js.settings.search.summary"], /\{0\}/, `${locale} summary keeps {0}`);
assert.match(table["js.settings.search.summary"], /\{1\}/, `${locale} summary keeps {1}`);
assert.match(table["js.settings.search.hit_count"], /\{0\}/, `${locale} hit_count keeps {0}`);
}
});
test("filtered search jump activates matching harness bucket for compaction, harness-scoped keys, and agents.tier (F-03 & M-01)", async () => {
const h = await mountSettings();
// M-01: unfiltered jump to catalog key agents.tier highlights .tier-group, not .sec-head
h.typeSearch("agents.tier");
const tierHit = h.content.querySelector("[data-search-hit-key='agents.tier']");
assert.ok(tierHit, "finds agents.tier catalog hit");
tierHit.click();
const tierCard = h.content.querySelector(".tier-group");
const secHead = h.content.querySelector(".sec-head");
assert.ok(tierCard && tierCard.classList.contains("krow-jump"), "agents.tier jump highlights tier matrix card");
assert.equal(secHead && secHead.classList.contains("krow-jump"), false, "agents.tier jump does not fall back to .sec-head");
// F-03: activate Overridden filter chip (index 1); active bucket is * while override is only on codex
h.filters.children[1].click();
// Shared compaction key overridden only on codex
h.typeSearch("compaction.idle_nudge_seconds");
const cmpHit = h.content.querySelector("[data-search-hit-key='compaction.idle_nudge_seconds']");
assert.ok(cmpHit, "overridden filter includes compaction.idle_nudge_seconds");
cmpHit.click();
const cmpRow = h.content.querySelector("[data-config-key='compaction.idle_nudge_seconds']");
assert.ok(cmpRow && cmpRow.classList.contains("krow-jump"), "activates codex compaction bucket and highlights target row");
const cmpCodexBtn = h.content.querySelector("[data-bucket-key='compaction'][data-settings-bucket='codex']");
assert.equal(cmpCodexBtn && cmpCodexBtn.getAttribute("aria-pressed"), "true", "compaction bucket switched to codex");
// Ordinary harness-scoped key overridden only on codex
h.typeSearch("workflow.whiteboard_enabled");
const wbHit = h.content.querySelector("[data-search-hit-key='workflow.whiteboard_enabled']");
assert.ok(wbHit, "overridden filter includes workflow.whiteboard_enabled");
wbHit.click();
const wbRow = h.content.querySelector("[data-config-key='workflow.whiteboard_enabled']");
assert.ok(wbRow && wbRow.classList.contains("krow-jump"), "activates codex harness bucket and highlights workflow.whiteboard_enabled");
const wbCodexBtn = h.content.querySelector("[data-bucket-key='workflow.whiteboard_enabled'][data-settings-bucket='codex']");
assert.equal(wbCodexBtn && wbCodexBtn.getAttribute("aria-pressed"), "true", "row bucket switched to codex");
// Tier matrix overridden only on codex
h.typeSearch("agents.tier");
const filteredTierHit = h.content.querySelector("[data-search-hit-key='agents.tier']");
assert.ok(filteredTierHit, "overridden filter includes agents.tier");
filteredTierHit.click();
const filteredTierCard = h.content.querySelector(".tier-group");
assert.ok(filteredTierCard && filteredTierCard.classList.contains("krow-jump"), "filtered agents.tier jump highlights tier card");
const codexTierTab = h.content.querySelector("[data-bucket-key='agents.tier'][data-settings-bucket='codex']");
assert.equal(codexTierTab && codexTierTab.getAttribute("aria-selected"), "true", "tier matrix bucket switched to codex");
});
test("appearance cards are searchable by font, terminal, theme, and Korean 글꼴 and jumping opens, scrolls, focuses, and highlights the card", async () => {
const h = await mountSettings();
h.typeSearch("font");
const fontHits = h.content.querySelectorAll("[data-search-hit-section='appearance']");
assert.equal(fontHits.length, 5, "font query matches all five font area cards");
assert.deepEqual(
fontHits.map(n => n.dataset.searchHitTarget),
["appearance-font-ui", "appearance-font-chat", "appearance-font-code", "appearance-font-term", "appearance-font-messenger"]
);
for (const query of ["companion_messenger_theme", "messenger theme"]) {
h.typeSearch(query);
assert.equal(h.content.querySelector("[data-search-hit-key='dashboard.companion_messenger_theme']"), null,
"Appearance catalog rows use dedicated renderer search entries");
}
h.typeSearch("terminal");
const termHit = h.content.querySelector("[data-search-hit-target='appearance-font-term']");
assert.ok(termHit, "terminal query finds Terminal font card");
termHit.click();
assert.equal(h.search.value, "", "clears search on jump");
const active = h.sectionsNav.querySelector("[aria-current='true']");
assert.equal(active && active.dataset.settingsSection, "appearance", "opened Appearance section");
const termCard = h.content.querySelector("[data-settings-search-target='appearance-font-term']");
assert.ok(termCard, "rendered Terminal font card");
assert.ok(termCard.classList.contains("krow-jump"), "highlighted Terminal font card");
assert.ok(termCard.scrolledIntoView > 0, "scrolled Terminal font card into view");
assert.ok(termCard.focused > 0, "focused Terminal font card");
h.typeSearch("theme");
const themeHit = h.content.querySelector("[data-search-hit-target='appearance-theme']");
assert.ok(themeHit, "theme query finds Dashboard theme card");
themeHit.click();
const themeCard = h.content.querySelector("[data-settings-search-target='appearance-theme']");
assert.ok(themeCard && themeCard.classList.contains("krow-jump") && themeCard.focused > 0, "jumped to and focused Dashboard theme card");
const hKo = await mountSettings({locale: readLocale("ko")});
hKo.typeSearch("글꼴");
const koHits = hKo.content.querySelectorAll("[data-search-hit-section='appearance']");
assert.equal(koHits.length, 5, "Korean 글꼴 query finds all five font area cards");
for (const query of ["messenger theme", "preset", "skin", "companion_messenger_theme"]) {
h.typeSearch(query);
assert.equal(h.content.querySelector("[data-search-hit-key='dashboard.companion_messenger_theme']"), null,
`no generic catalog hit for ${query}`);
const galleryHit = h.content.querySelector("[data-search-hit-target='appearance-messenger-theme']");
assert.ok(galleryHit, `${query} finds messenger theme gallery static entry`);
}
const galleryHit = h.content.querySelector("[data-search-hit-target='appearance-messenger-theme']");
galleryHit.click();
assert.equal(h.search.value, "", "clears search on gallery jump");
const galleryCard = h.content.querySelector("[data-settings-search-target='appearance-messenger-theme']");
assert.ok(galleryCard, "rendered messenger theme gallery card");
assert.ok(galleryCard.classList.contains("krow-jump"), "highlighted messenger theme gallery");
assert.ok(galleryCard.scrolledIntoView > 0, "scrolled messenger theme gallery into view");
assert.ok(galleryCard.focused > 0, "focused messenger theme gallery");
for (const koQuery of ["테마", "메신저"]) {
hKo.typeSearch(koQuery);
const koGalleryHit = hKo.content.querySelector("[data-search-hit-target='appearance-messenger-theme']");
assert.ok(koGalleryHit, `Korean query ${koQuery} finds messenger theme gallery`);
}
});

test("weather search opens and focuses the Scenery card with graceful missing API", async () => {
const h = await mountSettings({withCompanion: true});
h.typeSearch("weather");
const hit = h.content.querySelector("[data-search-hit-target='scenery-weather']");
assert.ok(hit);
hit.click();
// The Scenery section builds the card on this click, so its load settles after.
for (let i = 0; i < 4; i++) await new Promise(resolve => setImmediate(resolve));
const card = h.content.querySelector("[data-settings-search-target='scenery-weather']");
assert.ok(card);
assert.ok(card.focused > 0);
assert.equal(card.querySelector(".weather-status").textContent, readLocale("en")["js.settings.weather.unavailable"]);
});

test("review.rules.* search matches wildcard key, slot key, and slot text and jumps cleanly to the review card", async () => {
const entries = makeEntries().filter(entry => !entry.key.startsWith("review.rules."));
entries.push(
{
key: "review.rules.default_posture", type: "string", selectors: {}, editable: true,
default: "Trivial edits skip", seed: "Trivial edits skip", value: "Trivial edits skip",
layers: [{scope: "builtin", present: true, value: "Trivial edits skip"}]
},
{
key: "review.rules.custom-slot", type: "string", selectors: {}, editable: true,
default: "", value: "UniqueTokenSentinel",
layers: [{scope: "global", present: true, selected: "UniqueTokenSentinel", value: "UniqueTokenSentinel"}]
}
);
const h = await mountSettings({entries});
// Search by slot text.
h.typeSearch("UniqueTokenSentinel");
const textHit = h.content.querySelector("[data-search-hit-key='review.rules.custom-slot']");
assert.ok(textHit, "search finds review.rules slot by rule text");
assert.equal(textHit.dataset.searchHitSection, "review");
// Search by built-in slot key and jump.
h.typeSearch("review.rules.default_posture");
const slotHit = h.content.querySelector("[data-search-hit-key='review.rules.default_posture']");
assert.ok(slotHit, "search finds review.rules.default_posture");
slotHit.click();
assert.equal(h.search.value, "", "clears search on jump");
const card = h.content.querySelector("[data-config-key='review.rules.*']");
assert.ok(card, "mounted review.rules.* editor card inside review section");
assert.ok(card.classList.contains("krow-jump"), "highlighted review.rules.* card");
assert.ok(card.closest("[data-subgroup='review-policy']"), "card sits inside review-policy subgroup");
});
