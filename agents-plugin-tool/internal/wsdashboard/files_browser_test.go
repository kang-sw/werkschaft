//go:build browser

package wsdashboard

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// TestWideExplorerRouting covers page-owned split routing without a browser.
func TestWideExplorerRouting(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/wide-explorer.test.cjs locally")
	}
	if out, err := exec.Command(node, "--test", "testdata/wide-explorer.test.cjs").CombinedOutput(); err != nil {
		t.Fatalf("wide explorer routing: %v\n%s", err, out)
	}
}

func TestFilesExplorerDblclickOpen(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/files-dblclick-open.test.cjs")
}

// TestFilesExplorerInstances executes the complete production explorer with
// controlled promises; unlike helper extraction this covers closure ownership.
func TestFilesExplorerInstances(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	files, _ := json.Marshal(mustAsset(t, "files.js"))
	preview, _ := json.Marshal(mustAsset(t, "preview.js"))
	var picker strings.Builder
	for _, name := range []string{"rpWsBrowse", "rpWsMake"} {
		fn := regexp.MustCompile(`(?s)\n  function ` + name + `\(.*?\n  \}\n`).FindString(mustAsset(t, "dashboard.js"))
		if fn == "" {
			t.Fatalf("dashboard.js holds no %s", name)
		}
		picker.WriteString(fn)
	}
	pickerJSON, _ := json.Marshal(picker.String())
	pickerFixture, err := os.ReadFile("testdata/files-workspace-picker.test.cjs")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/files-explorer.fixture.cjs")
	if err != nil {
		t.Fatal(err)
	}
	// The generated sort/group bundle is optional: without a frontend build
	// only the explorer's fallback (server order, no grouping) runs.
	sortGroup, err := generatedAssetFrom(nil, filesSortGroupModule)
	if err != nil && (!errors.Is(err, fs.ErrNotExist) || os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1") {
		t.Fatal(err)
	}
	sortGroupJSON, _ := json.Marshal(string(sortGroup))
	runNode(t, "file explorer instances", "var CARDS = "+string(cards)+", FILES = "+string(files)+", PREVIEW = "+string(preview)+", PICKER = "+string(pickerJSON)+", SORTGROUP = "+string(sortGroupJSON)+";\n"+cardsDOM+string(pickerFixture)+explorerDOM+string(fixture))
}

const explorerDOM = `
Object.defineProperty(El.prototype, "innerHTML", { set: function (value) {
  this.kids.forEach(function (child) { child.parentNode = null; });
  this.kids = []; this.html = value;
  // Materialize the refresh control's classed descendants for its selectors.
  var re = /<(\w+)\b[^>]*class="([^"]+)"[^>]*>/g, match;
  while ((match = re.exec(value))) {
    var child = new El(match[1], this.ownerDocument);
    child.className = match[2]; this.appendChild(child);
  }
} });
Doc.prototype.createDocumentFragment = function () { return new El('fragment', this); };
Doc.prototype.createTextNode = function (s) { var n = new El('text', this); n.textContent = s; return n; };
Doc.prototype.removeEventListener = El.prototype.removeEventListener;
Doc.prototype.fire = El.prototype.fire;
Doc.prototype.querySelector = function (s) { return this.documentElement.querySelector(s); };
El.prototype.pause = function () { this.paused = true; };
El.prototype.load = function () {};
`

// TestFilesExplorerRows runs the explorer's pure parts (files.js) under
// node, when it is installed: which entries the View toggles show, the
// rows the tree draws and the keyboard walks (open folders flattened in
// place, a cut folder ending in a "more" row), an entry's absolute path
// from its folder's listing, and the bounded per-root View record.
func TestFilesExplorerRows(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js := mustAsset(t, "files.js")
	var parts strings.Builder
	for _, name := range []string{"showsEntry", "opens", "joinRel", "absPath", "flatRows", "rememberView", "sortState"} {
		fn := regexp.MustCompile(`(?s)\n  function ` + name + `\(.*?\n  \}\n`).FindString(js)
		if fn == "" {
			t.Fatalf("files.js holds no function %s", name)
		}
		parts.WriteString(fn)
	}
	runNode(t, "file explorer rows", `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
`+parts.String()+`
function names(list, view) { return list.filter(function (e) { return showsEntry(e, view); }).map(function (e) { return e.name; }); }
var entries = [{ name: ".git", dir: true, ign: true }, { name: "build", dir: true, ign: true }, { name: ".github", dir: true },
  { name: "src", dir: true }, { name: ".env" }, { name: "noise.log", ign: true }, { name: "main.go" }];
check("ignored and dot entries are shown by default", names(entries, {}), [".git", "build", ".github", "src", ".env", "noise.log", "main.go"]);
check("ignored and dot entries are shown when view is omitted", names(entries), [".git", "build", ".github", "src", ".env", "noise.log", "main.go"]);
check("hide ignored", names(entries, { ign: false }), [".github", "src", ".env", "main.go"]);
check("show ignored", names(entries, { ign: true }), [".git", "build", ".github", "src", ".env", "noise.log", "main.go"]);
check("hide dot entries", names(entries, { dot: true }), ["build", "src", "noise.log", "main.go"]);
check("hide both ignored and dot entries", names(entries, { ign: false, dot: true }), ["src", "main.go"]);

var lists = {
  "": { entries: [{ name: "docs", dir: true }, { name: "src", dir: true, st: "*" }, { name: "link", link: true }, { name: "old", dir: true, gone: true, st: "D" }, { name: "a.md" }] },
  "src": { entries: [{ name: "pkg", dir: true }, { name: "main.go", st: "M" }], more: true },
  "src/pkg": { entries: [{ name: "x.go" }] },
  "docs": { entries: [{ name: "guide.md" }] }
};
function walk(open, view) { return flatRows(lists, open, view || {}).map(function (r) { return (r.more ? "more:" + r.dir : r.path) + "@" + r.depth + (r.open ? "+" : ""); }); }
check("a closed tree is the root's entries", walk({}), ["docs@0", "src@0", "link@0", "old@0", "a.md@0"]);
check("open folders flatten in place, a cut folder ends in a more row",
  walk({ src: true, "src/pkg": true }), ["docs@0", "src@0+", "src/pkg@1+", "src/pkg/x.go@2", "src/main.go@1", "more:src@1", "link@0", "old@0", "a.md@0"]);
check("an open folder under a closed one stays out", walk({ "src/pkg": true }), ["docs@0", "src@0", "link@0", "old@0", "a.md@0"]);
check("an open folder not listed yet shows open with no rows",
  flatRows({ "": lists[""] }, { docs: true }, {}).slice(0, 2).map(function (r) { return r.path + (r.open ? "+" : ""); }), ["docs+", "src"]);
check("a symlink and a deleted folder never open", walk({ link: true, old: true }), ["docs@0", "src@0", "link@0", "old@0", "a.md@0"]);
check("the View toggles apply at every depth", walk({ docs: true }, { dot: false, ign: false }).length, 6);
var r = flatRows(lists, { src: true }, {})[2];
check("a row names its folder and entry", [r.path, r.dir, r.e.name, r.e.st], ["src/pkg", "src", "pkg", undefined]);

check("absolute path on a POSIX host", absPath("/home/u/proj/src", "/", "main.go"), "/home/u/proj/src/main.go");
check("absolute path on a Windows host", absPath("C:\\work\\proj", "\\", "a.txt"), "C:\\work\\proj\\a.txt");
check("absolute path under a filesystem root", [absPath("/", "/", "etc"), absPath("C:\\", "\\", "x")], ["/etc", "C:\\x"]);

var m = {};
for (var i = 0; i < 5; i++) m = rememberView(m, "/r" + i, { ign: i % 2 === 0 }, 100 + i, 3);
check("the View record keeps the newest roots", Object.keys(m).sort(), ["/r2", "/r3", "/r4"]);
m = rememberView(m, "/r2", { dot: true }, 200, 3);
m = rememberView(m, "/r5", {}, 201, 3);
check("setting a root again keeps it", Object.keys(m).sort(), ["/r2", "/r4", "/r5"]);
check("with its new toggles", [m["/r2"].ign, m["/r2"].dot], [false, true]);

var cleared = { sortCol: null, sortDir: null, groupBy: "none", nonDetailsDir: "asc" };
check("a tab record without sort state takes the defaults", sortState(undefined), cleared);
check("a valid tab record keeps its sort state", sortState({ sortCol: "mtime", sortDir: "desc", groupBy: "date", nonDetailsDir: "desc" }),
  { sortCol: "mtime", sortDir: "desc", groupBy: "date", nonDetailsDir: "desc" });
check("an unknown column, direction or grouping falls back", sortState({ sortCol: "owner", sortDir: "asc", groupBy: "kind", nonDetailsDir: "up" }), cleared);
check("a column without a direction is no sort", sortState({ sortCol: "size" }), cleared);
check("the bundle's normalizer decides when loaded",
  sortState({ sortCol: "x", sortDir: "y" }, function (c, d) { return c === "x" ? { col: "type", dir: "asc" } : null; }).sortCol, "type");
process.stdout.write(bad.join("\n"));
`)
}
