// Settings entries (rail gears and /settings links) open with the active
// dashboard view's context. The shell host's own functions run here against a
// fake rail DOM and a fake dialog, so the extraction of the view from the rail,
// the gear URLs, and the dialog flow are checked as behavior, not as source text.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const read = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
const plain = value => JSON.parse(JSON.stringify(value));
const origin = "http://localhost:19544";

// slice returns the source from one top-level function to the next.
function slice(src, from, to) {
  const start = src.indexOf("function " + from + "(");
  const end = src.indexOf("function " + to + "(");
  assert(start >= 0 && end > start, "locate " + from + ".." + to);
  return src.slice(start, end);
}

// The fake rail is a tree of nodes answering the selectors the shell host uses
// and nothing else, so a changed selector fails the test loudly.
const matchers = {
  ".rws": n => n.kind === "rws",
  ".rwt": n => n.kind === "rwt",
  ".rs": n => n.kind === "rs",
  ".rs[data-rid]": n => n.kind === "rs",
  ".wsbar [data-scope-entry='project']": n => n.kind === "gear" && n.dataset.scopeEntry === "project",
  "[data-scope-entry='repo']": n => n.kind === "gear" && n.dataset.scopeEntry === "repo",
  "[data-scope-entry='session']": n => n.kind === "gear" && n.dataset.scopeEntry === "session"
};
function node(kind, attrs, kids) {
  const n = {kind, attrs: attrs || {}, dataset: {}, children: kids || [], parent: null};
  n.children.forEach(c => { c.parent = n; });
  const all = () => n.children.flatMap(c => [c, ...c.all()]);
  n.all = all;
  const match = sel => { assert(matchers[sel], "unexpected selector " + sel); return matchers[sel]; };
  n.getAttribute = k => (k in n.attrs ? n.attrs[k] : null);
  n.querySelectorAll = sel => all().filter(match(sel));
  n.querySelector = sel => n.querySelectorAll(sel)[0] || null;
  n.closest = sel => { for (let c = n; c; c = c.parent) if (match(sel)(c)) return c; return null; };
  return n;
}
const gearNode = (scope, target, worktree) => {
  const g = node("gear");
  g.dataset = {scopeEntry: scope, settingsTarget: target, settingsWorktree: worktree};
  return g;
};
const session = (rid, worktree, kids) => node("rs", {"data-rid": rid}, [...(worktree ? [gearNode("session", rid, worktree)] : []), ...(kids || [])]);
const worktree = (data, id, rows) => node("rwt", {"data-g": data}, [gearNode("repo", id, id), ...rows]);
const workspace = (id, wts) => node("rws", {}, [node("wsbar", {}, [gearNode("project", id)]), ...wts]);

// Project pa: worktrees wa1 (live1 with a child session kid1, archived gone1)
// and wa2 (live2); project pb: worktree wb1 (liveb).
const rail = node("rail", {}, [
  workspace("pa", [
    worktree("/work/a1", "wa1", [session("live1", "wa1", [session("kid1", "wa1")]), session("gone1", "")]),
    worktree("work\\a2", "wa2", [session("live2", "wa2")])
  ]),
  workspace("pb", [worktree("/work/b1", "wb1", [session("liveb", "wb1")])])
]);

const shellSrc = read("shell.js"), hostSrc = read("dashboard-shell-host.js"), railSrc = readAssetSource("wsdashboard", "dashboard-rail.js");

function build() {
  const frames = [], calls = [], sent = [], routes = [];
  const dialog = {
    getAttribute: () => "settings", appendChild() {}, showModal: () => calls.push("show"),
    close: () => calls.push("close")
  };
  const ctx = {
    window: {dispatchEvent() {}}, URL, URLSearchParams, Event: class {},
    CustomEvent: class { constructor(type, init) { this.type = type; this.detail = init && init.detail; } },
    rid: "", location: {origin, pathname: "/", search: "", hash: "", href: origin + "/"},
    shell: true, shFrames: [], shOn: null, shSettingsEntry: null, shSettingsDialog: dialog, railBtn: null,
    rp: {kind: ""}, root: {getAttribute: () => ""},
    history: {state: null, replaceState(state, title, href) { ctx.location.pathname = new URL(href, origin).pathname; }},
    railPopBtn: () => null, railPopClose() {}, railSettingsMark() {}, shSend(ent, kind) { sent.push([ent, kind]); },
    region: name => (name === "rail" ? rail : null),
    q: (sel, r) => Array.from(r.querySelectorAll(sel)),
    doc: {activeElement: null, dispatchEvent: e => routes.push([e.type, plain(e.detail)]), createElement: tag => {
      const f = {src: "", isConnected: false, replaced: [], addEventListener() {}, getAttribute: () => "", remove() {}};
      f.appendChild = n => { if (n.contentWindow) frames.push(n); };
      if (tag !== "iframe") return f;
      f.contentWindow = {location: {replace: url => f.replaced.push(url)}};
      return f;
    }},
    go: href => calls.push("go " + href)
  };
  vm.createContext(ctx);
  vm.runInContext(shellSrc, ctx);
  vm.runInContext(slice(hostSrc, "shSettingsView", "shEnt"), ctx);
  vm.runInContext(slice(railSrc, "railGearOpen", "admissionClick"), ctx);
  const at = (rid, pathname) => {
    ctx.rid = rid;
    ctx.location.pathname = pathname;
    ctx.location.href = origin + pathname;
  };
  const open = (href, opener) => { ctx.railOpened = ctx.shOpenSettings(new URL(href, origin), opener || null); };
  const shown = () => {
    const f = frames[frames.length - 1];
    const last = f.replaced.length ? f.replaced[f.replaced.length - 1] : f.src;
    const u = new URL(last, origin);
    return {path: u.pathname, query: u.searchParams.toString()};
  };
  return {ctx, frames, calls, sent, routes, at, open, shown, WsShell: ctx.window.WsShell};
}

test("shSettingsView reads the project, worktree and live session of the rendered rail", () => {
  const {ctx, at} = build();
  const view = () => plain(ctx.shSettingsView());
  at("", "/");
  assert.deepEqual(view(), {project: "", worktree: "", session: ""});
  at("nope", "/s/nope");
  assert.deepEqual(view(), {project: "", worktree: "", session: ""});
  at("live1", "/s/live1");
  assert.deepEqual(view(), {project: "pa", worktree: "wa1", session: "live1"});
  // A child row inside the parent's row keeps its own gear.
  at("kid1", "/s/kid1");
  assert.deepEqual(view(), {project: "pa", worktree: "wa1", session: "kid1"});
  // An archived session has no gear of its own: its worktree, no session.
  at("gone1", "/s/gone1");
  assert.deepEqual(view(), {project: "pa", worktree: "wa1", session: ""});
  at("liveb", "/s/liveb");
  assert.deepEqual(view(), {project: "pb", worktree: "wb1", session: "liveb"});
  // A worktree view matches the worktree's path with either slash and no
  // leading one.
  at("", "/w/work/a1");
  assert.deepEqual(view(), {project: "pa", worktree: "wa1", session: ""});
  at("", "/w/work/a2");
  assert.deepEqual(view(), {project: "pa", worktree: "wa2", session: ""});
  at("", "/w/work/b1");
  assert.deepEqual(view(), {project: "pb", worktree: "wb1", session: ""});
  at("", "/w/work/unknown");
  assert.deepEqual(view(), {project: "", worktree: "", session: ""});
  at("", "/w/work%2Fa1");
  assert.deepEqual(view(), {project: "pa", worktree: "wa1", session: ""});
  at("", "/w/100%");
  assert.deepEqual(view(), {project: "", worktree: "", session: ""});
});

test("a gear opens with the compatible active view context and never a foreign one", () => {
  const {ctx, at} = build();
  const gears = {
    global: () => ctx.shGearHref(gearNode("global", "")),
    project: p => ctx.shGearHref(gearNode("project", p)),
    repo: w => ctx.shGearHref(gearNode("repo", w, w)),
    session: (s, w) => ctx.shGearHref(gearNode("session", s, w))
  };

  at("", "/");
  assert.equal(gears.global(), "/settings?scope=global");
  assert.equal(gears.project("pa"), "/settings?scope=project&target=pa");
  assert.equal(gears.repo("wa1"), "/settings?scope=repo&target=wa1&worktree=wa1");

  at("", "/w/work/a1");
  assert.equal(gears.global(), "/settings?scope=global&worktree=wa1");
  assert.equal(gears.project("pa"), "/settings?scope=project&target=pa&worktree=wa1");
  assert.equal(gears.repo("wa1"), "/settings?scope=repo&target=wa1&worktree=wa1");

  at("live1", "/s/live1");
  assert.equal(gears.global(), "/settings?scope=global&worktree=wa1&session=live1");
  assert.equal(gears.project("pa"), "/settings?scope=project&target=pa&worktree=wa1&session=live1");
  assert.equal(gears.repo("wa1"), "/settings?scope=repo&target=wa1&worktree=wa1&session=live1");
  assert.equal(gears.session("live1", "wa1"), "/settings?scope=session&target=live1&worktree=wa1&session=live1");
  // Another project, worktree or session keeps only its own context.
  assert.equal(gears.project("pb"), "/settings?scope=project&target=pb");
  assert.equal(gears.repo("wa2"), "/settings?scope=repo&target=wa2&worktree=wa2");
  assert.equal(gears.repo("wb1"), "/settings?scope=repo&target=wb1&worktree=wb1");
  assert.equal(gears.session("live2", "wa2"), "/settings?scope=session&target=live2&worktree=wa2&session=live2");

  at("gone1", "/s/gone1");
  assert.equal(gears.global(), "/settings?scope=global&worktree=wa1");
  assert.equal(gears.project("pa"), "/settings?scope=project&target=pa&worktree=wa1");

  at("", "/w/work/a1");
  assert.equal(gears.repo("wa2"), "/settings?scope=repo&target=wa2&worktree=wa2");
  assert.equal(gears.project("pb"), "/settings?scope=project&target=pb");
});

test("settingsMerge gives a context-less /settings link the active view and keeps its section", () => {
  const {ctx, at, WsShell} = build();
  at("live1", "/s/live1");
  const view = ctx.shSettingsView();
  const merge = href => WsShell.settingsMerge(new URL(href, origin), view).search;
  assert.equal(merge("/settings"), "?worktree=wa1&session=live1");
  assert.equal(merge("/settings?section=companion"), "?section=companion&worktree=wa1&session=live1");
  assert.equal(merge("/settings?scope=project&target=pa"), "?scope=project&target=pa&worktree=wa1&session=live1");
  assert.equal(merge("/settings?scope=project&target=pb"), "?scope=project&target=pb");
  assert.equal(merge("/settings?scope=repo&target=wa1&worktree=wa1"), "?scope=repo&target=wa1&worktree=wa1");
  assert.equal(merge("/other?section=x"), "?section=x");
  // The viewed session's own session link takes its worktree; another
  // session's link never takes the viewed session or worktree.
  assert.equal(merge("/settings?scope=session&target=live1"), "?scope=session&target=live1&worktree=wa1&session=live1");
  const foreign = merge("/settings?scope=session&target=live2");
  assert(!/live1|wa1/.test(foreign), foreign);
  assert.equal(foreign, "?scope=session&target=live2&session=live2");
  at("", "/");
  assert.equal(WsShell.settingsMerge(new URL("/settings?section=voice", origin), ctx.shSettingsView()).search, "?section=voice");
});

test("shOpenSettings merges the view only into a new dialog and keeps an open dialog's own context", () => {
  const {ctx, frames, calls, at, open, shown} = build();
  at("live1", "/s/live1");
  open("/settings?section=companion");
  assert.equal(frames.length, 1);
  assert.deepEqual(shown(), {path: "/settings", query: "section=companion&worktree=wa1&session=live1&frame=1&modal=1"});

  // Navigating the open dialog is not overwritten by the shell's view.
  open("/settings?scope=repo&target=wa2&worktree=wa2");
  assert.equal(frames.length, 1);
  assert.deepEqual(shown(), {path: "/settings", query: "scope=repo&target=wa2&worktree=wa2&frame=1&modal=1"});
  open("/settings?section=voice");
  assert.deepEqual(shown(), {path: "/settings", query: "section=voice&frame=1&modal=1"});

  // Closing returns to the session; the next entry sees it again.
  ctx.shCloseSettings();
  assert(calls.includes("close"));
  assert.equal(ctx.shSettingsEntry, null);
  open(ctx.shGearHref(gearNode("global", "")));
  assert.equal(frames.length, 2);
  assert.deepEqual(shown(), {path: "/settings", query: "scope=global&worktree=wa1&session=live1&frame=1&modal=1"});
  ctx.shCloseSettings();

  // A link to another session names nothing of the viewed one.
  open("/settings?scope=session&target=live2");
  assert.deepEqual(shown(), {path: "/settings", query: "scope=session&target=live2&session=live2&frame=1&modal=1"});
  ctx.shCloseSettings();

  // Not a settings page: not opened.
  open("/s/live1");
  assert.equal(ctx.railOpened, false);
});

test("closing the dialog tells the shown page, and a /settings load names the Home it reveals", () => {
  const {ctx, sent, routes, at, open, WsShell} = build();
  const home = {f: {path: "/"}};
  ctx.shOn = home;
  // Opened over a session: the shown page hears the close, the route stays.
  at("live1", "/s/live1");
  open("/settings?section=account");
  ctx.shCloseSettings();
  assert.deepEqual(sent, [[home, "settings-closed"]]);
  assert.deepEqual(routes, []);
  assert.equal(ctx.location.pathname, "/s/live1");
  assert.ok(WsShell.message({wsShell: "settings-closed"}), "WsShell.message accepts settings-closed");

  // Loaded at /settings (Home framed under the dialog): the close puts / in
  // the address and names that route, so Home's docked rail applies.
  sent.length = 0;
  at("", "/settings");
  open("/settings?section=companion");
  ctx.shCloseSettings();
  assert.equal(ctx.location.pathname, "/");
  assert.deepEqual(routes, [["ws-shell-route", {rid: "", path: "/"}]]);
  assert.deepEqual(sent, [[home, "settings-closed"]]);

  // No shown page: nothing to tell.
  sent.length = 0;
  ctx.shOn = null;
  open("/settings?section=voice");
  ctx.shCloseSettings();
  assert.deepEqual(sent, []);
});

test("a rail gear click opens the settings dialog in the shell and the page without it", () => {
  const {ctx, frames, calls, at, shown} = build();
  at("live1", "/s/live1");
  ctx.railGearOpen(gearNode("project", "pa"));
  assert.equal(frames.length, 1);
  assert.deepEqual(shown(), {path: "/settings", query: "scope=project&target=pa&worktree=wa1&session=live1&frame=1&modal=1"});
  ctx.shCloseSettings();
  ctx.railGearOpen(gearNode("repo", "wa2", "wa2"));
  assert.deepEqual(shown(), {path: "/settings", query: "scope=repo&target=wa2&worktree=wa2&frame=1&modal=1"});
  ctx.shCloseSettings();
  ctx.shell = false;
  ctx.railGearOpen(gearNode("global", ""));
  assert.equal(frames.length, 2);
  assert.deepEqual(calls.filter(c => c.startsWith("go ")), ["go /settings?scope=global&worktree=wa1&session=live1"]);
});

test("the open dialog follows the framed section tab and keeps it across layer switches", () => {
  const {ctx, frames, at, open, shown} = build();
  const replaced = [];
  ctx.history.replaceState = (state, title, url) => replaced.push(url);
  at("live1", "/s/live1");
  open("/settings?scope=global");
  const base = "/settings?scope=global&worktree=wa1&session=live1";
  assert.equal(frames.length, 1);

  // The frame reports its tab: the entry follows, the address bar stays
  // (this is not the /settings page).
  ctx.shSettingsSection("voice");
  assert.equal(ctx.shSettingsEntry.href, base + "&section=voice");
  ctx.shSettingsSection("not a section");
  assert.equal(ctx.shSettingsEntry.href, base + "&section=voice");
  assert.deepEqual(replaced, []);

  // A gear on the open layer, or the frame's own scope button with no section
  // named, never reloads it off the tab.
  open(base);
  assert.equal(frames[0].replaced.length, 0);
  // A layer switch from the frame carries the tab and reloads.
  open("/settings?scope=project&target=pa&section=voice");
  assert.deepEqual(shown(), {path: "/settings", query: "scope=project&target=pa&section=voice&frame=1&modal=1"});
  // An explicit different section deep-link on the same layer reloads.
  open("/settings?scope=project&target=pa&section=prompts");
  assert.equal(frames[0].replaced.length, 2);
  assert.deepEqual(shown(), {path: "/settings", query: "scope=project&target=pa&section=prompts&frame=1&modal=1"});
  ctx.shSettingsSection("account");
  assert.equal(ctx.shSettingsEntry.href, "/settings?scope=project&target=pa");
});

test("on the /settings page the address bar follows the section tab in place", () => {
  const {ctx, at, open} = build();
  const replaced = [];
  ctx.history.replaceState = (state, title, url) => { replaced.push(url); ctx.location.search = url.split("?")[1] ? "?" + url.split("?")[1] : ""; };
  at("", "/settings");
  ctx.location.search = "?scope=global";
  open("/settings?scope=global");
  assert.deepEqual(replaced, []);
  ctx.shSettingsSection("tier_routing");
  assert.deepEqual(replaced, ["/settings?scope=global&section=tier_routing"]);
  // The same layer with no section does not rewrite the URL back.
  open("/settings?scope=global");
  assert.equal(replaced.length, 1);
});
