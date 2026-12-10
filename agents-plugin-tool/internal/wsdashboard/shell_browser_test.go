//go:build browser

package wsdashboard

import (
	"testing"
)

// shellJSCases runs shell.js under node: its message check, the URLs the
// shell frames (the index and the session pages), the frames' recency
// order, and the backdrop alpha.
const shellJSCases = `
var S = window.WsShell, O = "http://h:1";
check("rail drop booleans", !!S.message({ wsShell: "rail-drop-drag", active: true, native: false }), true);
[{}, {active:true}, {native:false}, {active:1,native:false}, {active:true,native:"false"}].forEach(function (fields) {
  check("rail drop rejects invalid fields", S.message(Object.assign({wsShell:"rail-drop-drag"},fields)), null);
});
function U(s) { return new URL(s, O); }
check("a known kind with its fields", !!S.message({ wsShell: "head", html: "<b>", qs: "", pad: 0, top: 50 }), true);
check("a nullable field takes null", !!S.message({ wsShell: "head", html: null, qs: "", pad: 0, top: 50 }), true);
check("a field of the wrong type", S.message({ wsShell: "layout", pincol: "yes", dim: 0 }), null);
check("a missing field", S.message({ wsShell: "nav" }), null);
check("an unknown kind", S.message({ wsShell: "eval", code: "x" }), null);
check("no kind", [S.message(null), S.message("head"), S.message({ wbDoc: "rail" })], [null, null, null]);
check("a field-less kind", !!S.message({ wsShell: "sync" }), true);
check("rail-open kind", !!S.message({ wsShell: "rail-open" }), true);
check("global shortcut kinds", ["overview", "git", "ticketmap", "files"].every(function (k) { return !!S.message({ wsShell: k }); }), true);
check("a frame's press", !!S.message({ wsShell: "press" }), true);
check("a session page", S.framed(U("/s/abc123#files"), O), { path: "/s/abc123", hash: "#files", rid: "abc123" });
check("a framed page's own URL", S.framed(U("/s/abc123?frame=1"), O), { path: "/s/abc123", hash: "", rid: "abc123" });
check("another origin", S.framed(new URL("http://evil:1/s/abc123"), O), null);
check("a query the shell does not pass on", S.framed(U("/s/abc123?x=1"), O), null);
check("a session's sub-route", S.framed(U("/s/abc123/file?path=a"), O), null);
check("a malformed reply-id", S.framed(U("/s/ABC"), O), null);
check("the index", [S.framed(U("/#/team"), O), S.framed(U("/?frame=1"), O)], [{ path: "/", hash: "#/team", rid: "" }, { path: "/", hash: "", rid: "" }]);
check("Unix worktree has no session identity", S.framed(U("/w/Users/me/work%20tree?frame=1"), O), { path: "/w/Users/me/work%20tree", hash: "", rid: "" });
check("Windows worktree preserves its drive", S.framed(U("/w/C:/work/repo#file"), O), { path: "/w/C:/work/repo", hash: "#file", rid: "" });
check("worktrees keep the shell origin and query guards", [S.framed(new URL("http://evil:1/w/home/me"), O), S.framed(U("/w/home/me?root=other"), O), S.framed(U("/w/"), O)], [null, null, null]);
check("the insights page", [S.framed(U("/insights"), O), S.framed(U("/insights?frame=1"), O), S.framed(U("/insights?x=1"), O), S.framed(U("/insights/x"), O)], [{ path: "/insights", hash: "", rid: "" }, { path: "/insights", hash: "", rid: "" }, null, null]);
check("a route the shell does not frame", S.framed(U("/tracker/stores/x/view"), O), null);
check("src", S.src({ path: "/s/abc123", hash: "#files" }), "/s/abc123?frame=1#files");
check("no hidden-session cache helpers", ["touch" in S, "LIMIT" in S], [false, false]);
check("alpha", [S.alpha("rgb(0, 0, 0)"), S.alpha("rgba(0, 0, 0, 0.4)"), S.alpha("rgb(0 0 0 / 50%)"), S.alpha("color(srgb 0.078 0.082 0.094 / 0.88)"), S.alpha("color(srgb 0 0 0)"), S.alpha("oklab(0.5 0.1 -0.1 / 50%)"), S.alpha("color()"), S.alpha("color(nonsense)"), S.alpha("color(srgb 0 0 0 / 88% / garbage)"), S.alpha("color(srgb 0 0 0 / 88% garbage)"), S.alpha("oklab(0.5 0.1)"), S.alpha("transparent"), S.alpha("")], [1, 0.4, 0.5, 0.88, 1, 0.5, 0, 0, 0, 0, 0, 0, 0]);
if (bad.length) console.log(bad.join("\n"));
`

func TestShellScript(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNode(t, "shell.js", "var window = {};\nvar bad = [];\nfunction check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + \": got \" + JSON.stringify(got) + \", want \" + JSON.stringify(want)); }\n"+
		mustAsset(t, "shell.js")+shellJSCases)
}

// railMarksHarness extends railJSHarness's DOM with what marks reads: tag
// names, querySelectorAll and closest over simple selectors
// (tag.class[attr]), and details' open.
const railMarksHarness = `
function matches(el, sel) {
  var m = /^([a-z]*)((?:\.[a-z-]+)*)((?:\[[a-z-]+\])*)$/.exec(sel);
  if ((m[1] && el.tag !== m[1])) return false;
  var cls = m[2].split(".").filter(Boolean), at = (m[3].match(/[a-z-]+/g) || []);
  return cls.every(function (c) { return el.classList.contains(c); }) && at.every(function (a) { return el.getAttribute(a) !== null; });
}
El.prototype.querySelectorAll = function (sel) {
  var out = [];
  (function walk(n) { n.children.forEach(function (k) { if (matches(k, sel)) out.push(k); walk(k); }); })(this);
  return out;
};
El.prototype.querySelector = function (sel) { return this.querySelectorAll(sel)[0] || null; };
El.prototype.closest = function (sel) { for (var n = this; n; n = n.parentNode) if (n.classList && matches(n, sel)) return n; return null; };
function tagged(tag, cls, attrs) { var e = new El(cls, attrs); e.tag = tag; return e; }
function ws(path, rids, ended) {
  var s = tagged("section", "rws", { "data-ws": path }), tog = tagged("button", "wstog", {});
  s.appendChild(tog);
  var box = tagged("div", "rsessions", {});
  rids.forEach(function (r) { var x = row(r); x.tag = "div"; box.appendChild(x); });
  s.appendChild(box);
  if (ended) {
    // The fold row: an archived half (no archived rows here, so disabled)
    // and an ended half over its list.
    var f = tagged("div", "rfold", { "data-key": path });
    var ha = tagged("button", "rfh", { "data-k": "arch", "aria-expanded": "false" }); ha.disabled = true;
    var hd = tagged("button", "rfh", { "data-k": "del", "aria-expanded": "false" });
    f.appendChild(ha); f.appendChild(hd); box.appendChild(f);
    var d = tagged("div", "rended", { "data-k": "del" });
    var eb = tagged("div", "rsessions", {});
    ended.forEach(function (r) { var x = row(r); x.tag = "div"; x.classList.add("ended"); eb.appendChild(x); });
    d.appendChild(eb); box.appendChild(d);
  }
  return s;
}
function rids(box) { return box.children.filter(function (k) { return k.classList.contains("rs"); }).map(function (k) { return k.getAttribute("data-rid") + (k.classList.contains("cur") ? "*" : ""); }); }
`

const railMarksCases = `
var R = window.WsRail, st = memStore();
var r = tagged("div", "r-rail", {}), list = tagged("div", "rlist", {});
r.appendChild(list);
var a = ws("/a", ["a1", "a2", "a3"], ["a9", "a8"]), b = ws("/b", ["b1"]);
list.appendChild(a); list.appendChild(b);
st.save("ws.dashboard.stars", JSON.stringify(["a3"]));
st.save("ws.dashboard.railorder", JSON.stringify(["a2", "a1", "a3", "a8", "a9"]));
st.save("ws.dashboard.wsorder", JSON.stringify(["/b", "/a"]));
st.save("ws.dashboard.railcol", JSON.stringify(["/b"]));
st.save("ws.dashboard.railended", JSON.stringify(["rended:/a"]));
st.save("ws.dashboard.railkids", JSON.stringify(["a2"]));
var abox = a.children[1], ended = abox.children[abox.children.length - 1];
var a2 = abox.children[1], kt = tagged("button", "kidtog", {});
a2.appendChild(kt);
var s = R.state(st);
R.marks(r, s, "a1");
check("the rows and workspaces keep the server's order (the retired local stars and orders move nothing); the viewed row marked", rids(abox), ["a1*", "a2", "a3"]);
check("an ended fold keeps the server's order and stays last", [rids(ended.children[0]), ended.getAttribute("data-k")], [["a9", "a8"], "del"]);
check("the workspaces in the server's order", list.children.map(function (w) { return w.getAttribute("data-ws"); }), ["/a", "/b"]);
check("the collapsed parent", [a2.classList.contains("kcol"), kt.getAttribute("aria-expanded")], [true, "false"]);
check("the collapsed workspace", [b.classList.contains("col"), b.children[0].getAttribute("aria-expanded"), a.classList.contains("col"), a.children[0].getAttribute("aria-expanded")], [true, "false", false, "true"]);
var fold = abox.children[abox.children.length - 2], halfA = fold.children[0], halfD = fold.children[1];
check("a stored open pick no longer opens the list inline: it is a popup the page script opens", [ended.classList.contains("on"), halfD.getAttribute("aria-expanded"), halfA.getAttribute("aria-expanded")], [false, "false", "false"]);
check("the fold's source lists", [R.foldSource(fold, "del") === ended, R.foldSource(fold, "arch")], [true, null]);
check("the popup filter: every word, any case, empty matches all", [R.foldMatch("Release49 claude Fix the bug", "release FIX"), R.foldMatch("release49 claude", "codex"), R.foldMatch("x", ""), R.foldMatch("x", "  ")], [true, false, true, true]);
s.ended.put("rended:/a", false);
s.collapsed.toggle("/b");
s.kids.toggle("a2");
R.marks(r, R.state(st), "b1");
check("a closed fold, an expanded workspace and parent", [ended.classList.contains("on"), b.classList.contains("col"), rids(b.children[1]), rids(abox), a2.classList.contains("kcol"), kt.getAttribute("aria-expanded")], [false, false, ["b1*"], ["a1", "a2", "a3"], false, "true"]);
check("the folds are kept by key", [st.load("ws.dashboard.railended"), R.endedOpen(st).has("rended:/a")], [null, false]);
s.ended.put("rended:/a", true);
s.ended.put("rended:/a", true);
check("put is idempotent", JSON.parse(st.load("ws.dashboard.railended")), ["rended:/a"]);
if (bad.length) console.log(bad.join("\n"));
`

// TestRailMarks runs rail.js's marks, which the page script runs after
// every rail swap and the shell before its rail first shows: the viewed
// row, collapsed workspaces and parents, and the ended folds left open
// (kept by their key). The order and stars come rendered from the daemon's
// rail layout, so the retired local keys move nothing.
func TestRailMarks(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNode(t, "rail marks", railJSHarness+railMarksHarness+mustAsset(t, "rail.js")+railMarksCases)
}
