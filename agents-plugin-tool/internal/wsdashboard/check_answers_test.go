//go:build browser

package wsdashboard

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// boardNotesTestSource loads the production store so answer tests exercise its
// persistence contract instead of emulating the retired inline textarea state.
func boardNotesTestSource(t *testing.T) string {
	t.Helper()
	bundles, err := wswhiteboard.ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	parts, ok := bundles["answers"]
	if !ok {
		t.Fatal(`wswhiteboard.ScriptBundles()["answers"] missing`)
	}
	wantPaths, err := filepath.Glob("../wswhiteboard/assets/board-popup-composer*.js")
	if err != nil {
		t.Fatal(err)
	}
	want := make(map[string]bool, len(wantPaths))
	for _, p := range wantPaths {
		want[filepath.Base(p)] = true
	}
	var out strings.Builder
	seen := make(map[string]bool, len(want))
	for _, part := range parts {
		if strings.HasPrefix(part.File, "internal/wswhiteboard/assets/board-popup-composer") && strings.HasSuffix(part.File, ".js") {
			if part.Body == "" {
				t.Fatalf("composer fragment %q is empty", part.File)
			}
			base := filepath.Base(part.File)
			if seen[base] {
				t.Fatalf("duplicate composer fragment %q", part.File)
			}
			seen[base] = true
			out.WriteString(part.Body)
		}
	}
	if len(want) == 0 || len(seen) != len(want) {
		t.Fatalf("found %d composer fragments (%v), want %d (%v)", len(seen), seen, len(want), want)
	}
	for name := range want {
		if !seen[name] {
			t.Fatalf("missing composer fragment %q in answers bundle", name)
		}
	}
	return out.String()
}

// TestBoardSwapCarriesACheckRowsAnswer pins dashboard.js's answer carry-over
// for a check row: readAnswers records a ticked box and a staged "no" (the
// row's data-no) by item number, and writeAnswers puts both back on the new
// board's row, pressing its x. The cases execute under node when it is
// installed.
func TestBoardSwapCarriesACheckRowsAnswer(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)\n  function pickKey.*?\n  // A board swap waits while the user is typing`).FindString(string(data))
	if block == "" {
		t.Fatal("dashboard.js holds no pickKey ... writeAnswers block")
	}
	runNode(t, "check carry-over", `
var window = {};
`+boardNotesTestSource(t)+`
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
function N(attrs, sel) { this.attrs = attrs || {}; this.sel = sel || {}; this.checked = false; this.hidden = true; this.value = ""; this.style = {}; }
N.prototype.querySelectorAll = function (s) { return this.sel[s] || []; };
N.prototype.querySelector = function (s) { return (this.sel[s] || [])[0] || null; };
N.prototype.getAttribute = function (k) { return k in this.attrs ? this.attrs[k] : null; };
N.prototype.setAttribute = function (k, v) { this.attrs[k] = String(v); };
N.prototype.removeAttribute = function (k) { delete this.attrs[k]; };
N.prototype.hasAttribute = function (k) { return k in this.attrs; };
N.prototype.closest = function () { return this.section || null; };
function q(s, el) { return el.querySelectorAll(s); }
var ITEMS = ".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]", BOX = "label.ack > input, label.ck > input";
function checkRow(id) {
  var box = new N(), x = new N({ "aria-pressed": "false" }), note = new N(), s = {};
  s[BOX] = [box]; s["button.no-toggle"] = [x]; s["textarea.note"] = [note];
  var row = new N({ "data-id": id }, s); row.box = box; row.x = x; return row;
}
function board(rows) { var s = {}; s[ITEMS] = rows; s[".tnote-toggle[data-bpc-key], .tnote-toggle[data-topic]"] = [new N({"data-topic":"topic-a", "data-bpc-key":"topic:topic-a"})]; var b = new N({"data-topic":"topic-a"}, s); rows.forEach(function(r){r.section=b;}); s[".wb-entry[data-panel]"] = [new N({"data-panel":"p1"}), new N({"data-panel":"p2"})]; s[".wb-entry[data-panel]"].forEach(function(p){p.section=b;}); return b; }
`+block+`
var no = checkRow("03"), ok = checkRow("04"), idle = checkRow("05");
no.setAttribute("data-no", ""); no.x.setAttribute("aria-pressed", "true"); ok.box.checked = true;
var saved = readAnswers(board([no, ok, idle]));
check("read", saved, { "03": { no: true }, "04": { checked: true } });
var no2 = checkRow("03"), ok2 = checkRow("04"), idle2 = checkRow("05");
writeAnswers(board([no2, ok2, idle2]), saved);
check("the no carries over", [no2.hasAttribute("data-no"), no2.x.getAttribute("aria-pressed"), no2.box.checked], [true, "true", false]);
check("the tick carries over", [ok2.box.checked, ok2.hasAttribute("data-no")], [true, false]);
check("an unanswered row stays", [idle2.box.checked, idle2.hasAttribute("data-no")], [false, false]);
// Notes preserve the historical answer map while the live editor is off-DOM.
var cap = [{ start: 0, end: 4, kind: "topic", ref: "topic-a" }];
window.WsBoardNotes.set("item:03", {text:"note", capsules:cap, voiceInput:true, topic:"topic-a"});
window.WsBoardNotes.set("topic:topic-a", {text:"topic note", capsules:cap, voiceInput:true});
window.WsBoardNotes.set("panel:topic-a:p1", {text:"panel one", capsules:cap, voiceInput:true});
window.WsBoardNotes.set("panel:topic-a:p2", {text:"panel two"});
var withNotes = readAnswers(board([no, ok, idle]));
check("off-DOM item snapshot", withNotes["03"], {note:"note", capsules:cap, voiceInput:true, no:true});
check("off-DOM topic snapshot", withNotes["t:topic-a"], {note:"topic note", capsules:cap, voiceInput:true});
window.WsBoardNotes.clear();
writeAnswers(board([no2, ok2, idle2]), withNotes);
check("store round trip", readAnswers(board([no2, ok2, idle2])), withNotes);
// No bottom composer exists in this fixture. Reload its JSON answer snapshot
// into an empty store and fresh board controls alongside topic and item notes.
var persisted = JSON.parse(JSON.stringify(withNotes));
window.WsBoardNotes.clear();
writeAnswers(board([checkRow("03"),checkRow("04"),checkRow("05")]), persisted);
check("board-only panel reload", [window.WsBoardNotes.getText("panel:topic-a:p1"), window.WsBoardNotes.getText("panel:topic-a:p2"), window.WsBoardNotes.getText("topic:topic-a"), window.WsBoardNotes.getText("item:03")], ["panel one","panel two","topic note","note"]);
check("panel reload metadata", [window.WsBoardNotes.get("panel:topic-a:p1").capsules,window.WsBoardNotes.getVoiceInput("panel:topic-a:p1")], [cap,true]);
window.WsBoardNotes.clear();
writeAnswers(board([no2]), {"03":{note:"legacy",noteOpen:true}, "t:topic-a":{note:"legacy topic"}});
check("legacy note restores without new metadata", readAnswers(board([no2]))["03"], {note:"legacy",no:true});
check("legacy topic restores", window.WsBoardNotes.getText("topic:topic-a"), "legacy topic");
process.stdout.write(bad.join("\n"));`)
}
