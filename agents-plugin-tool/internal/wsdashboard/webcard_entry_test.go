//go:build browser

package wsdashboard

import (
	"strings"
	"testing"
)

// TestWebCardEntryPoints pins where the page opens a web card: the link
// predicates (a localhost page link, an HTML file under the session root;
// only with the web card kind, a card board, and a data-sysopen page), the
// link menu entries, a pointer click on a localhost link, a board frame's
// link report only under user activation, and the preview card's action
// on an HTML file.
func TestWebCardEntryPoints(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(src)
	script := `
var bad = [];
function check(what, got, want) { if (got !== want) bad.push(what + ": got " + got + ", want " + want); }
var sysopen = true, cardBoard = {};
var root = { hasAttribute: function (n) { return n === "data-sysopen" && sysopen; } };
var window = { WsWeb: { localLink: function (h) { return /^http:\/\/localhost:5173\//.test(h); } } };
function link(attrs) {
  return { href: attrs.href || "", getAttribute: function (n) { return n in attrs ? attrs[n] : null; }, hasAttribute: function (n) { return n in attrs; } };
}
` + composerFunc(t, js, "webLink") + composerFunc(t, js, "webFile") + `
var dev = link({ "data-wl": "url", href: "http://localhost:5173/" });
check("a localhost page link", webLink(dev), true);
check("another site's link", webLink(link({ "data-wl": "url", href: "https://example.com/" })), false);
check("a file link is no page link", webLink(link({ "data-wl": "file", href: "http://localhost:5173/", "data-rel": "a.html" })), false);
check("an HTML file under the root", webFile(link({ "data-wl": "file", "data-rel": "site/index.HTML" })), true);
check("a file outside the root", webFile(link({ "data-wl": "file", "data-rel": "a.html", "data-out": "" })), false);
check("a file that is no HTML", webFile(link({ "data-wl": "file", "data-rel": "notes.md" })), false);
check("an outside file with no root path", webFile(link({ "data-wl": "file", "data-abs": "/tmp/a.html" })), false);
sysopen = false;
check("a page that is not data-sysopen", webLink(dev), false);
sysopen = true; cardBoard = null;
check("a page with no card board", webLink(dev), false);
cardBoard = {}; window.WsWeb = null;
check("a page with no web card kind", webLink(dev), false);
if (bad.length) console.log(bad.join("\n"));
`
	runNode(t, "web card link predicate", script)

	menu := composerFunc(t, js, "openLinkMenu")
	for _, want := range []string{
		`if (webLink(a)) items.push([wsT("js.web.menu.open"), function () { window.WsWeb.open({ url: url }); }]);`,
		`if (webFile(a)) items.push([wsT("js.web.menu.open"), function () { window.WsWeb.open({ path: rel }); }]);`,
	} {
		if !strings.Contains(menu, want) {
			t.Errorf("the link menu lacks %s", want)
		}
	}
	for _, want := range []string{
		`if (e.detail !== 0 && webLink(a)) { window.WsWeb.open({ url: a.href }); return; }`,
		`if (!a || !(a.getAttribute("data-wl") === "attachment" || previews(a) || outsideOpens(a) || webLink(a))) return;`,
		`if (webLink(a) && act && act.isActive) { window.WsWeb.open({ url: a.href }); return; }`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("dashboard.js lacks the web card entry %s", want)
		}
	}
	preview, err := dashboardTestAsset("preview.js")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the assembled preview actions inside their closure. A retained
	// button must recheck the current card even if the renderer hid it.
	runNode(t, "preview web card action", `
const assert = require("node:assert/strict");
const attrs = {"data-project": "/work/app", "data-sysopen": "1"};
const document = {documentElement: {hasAttribute: n => n in attrs, getAttribute: n => attrs[n] || null}};
const opened = [];
const window = {WsCards: {register() {}}, WsWeb: {open: target => opened.push(target)}};
function wsT(key) { return key; }
`+strings.TrimSuffix(strings.TrimSpace(string(preview)), "})();")+`
  const preview = {data: {path: "site/index.HTML"}, _isPane: true};
  const action = () => actions(preview).find(a => a.icon === "globe");
  const button = action();
  assert.ok(button);
  button.run(preview);
  assert.deepEqual(opened.pop(), {path: "site/index.HTML"});
  function check(data, expected, global = false) {
    preview.data = data;
    preview._global = global;
    assert.equal(!!action(), !!expected, JSON.stringify(data));
    button.run(preview);
    assert.deepEqual(opened.splice(0), expected ? [{path: expected}] : [], JSON.stringify(data));
  }
  check({path: "index.html", out: true});
  check({path: "/tmp/index.html", out: true});
  check({path: "index.html", root: "/tmp"});
  check({path: "app/index.html", root: "/work"}, "/work/app/index.html");
  check({path: "application/index.html", root: "/work"});
  check({path: "/work/app-copy/index.html"});
  check({path: "/tmp/index.html", root: "/work/app"});
  check({path: "site/../../index.html"});
  check({path: "../index.html", root: "/work/app"});
  check({path: "~/index.html"});
  check({path: "index.html"}, undefined, true);
  check({path: "notes.md"});
  check({path: "index.htm", root: "/work/app/site/"}, "/work/app/site/index.htm");
  check({path: "/work/app/index.html"}, "/work/app/index.html");
  attrs["data-project"] = "C:\\Work\\App";
  check({path: "index.html", root: "c:/work/app"}, "c:/work/app/index.html");
  check({path: "App/index.html", root: "c:/work"}, "c:/work/App/index.html");
  check({path: "Application/index.html", root: "c:/work"});
  check({path: "C:\\Work\\App2\\index.html"});
  check({path: "D:\\Work\\App\\index.html"});
  delete attrs["data-project"];
  check({path: "/tmp/index.html"});
  preview.disposed = true;
  check({path: "site/index.html"});
  preview.disposed = false;
  preview._previewClosed = true;
  check({path: "site/index.html"});
})();
`)
}
