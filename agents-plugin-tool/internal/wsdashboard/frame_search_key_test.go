//go:build browser

package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// TestSearchKeyFromDocFrame pins Ctrl+K / Cmd+K pressed inside a topic
// body frame: the frame hands the key to the host as {wbDoc: "search"}
// (wswhiteboard TestDocFrameHandsSearchKey), and the host's frame listener,
// which answers only its own body frames (docFrame), opens the palette
// through tkSearch, the shell's own path, but only while the user is acting:
// a body's script posting the message alone opens nothing.
func TestSearchKeyFromDocFrame(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js := mustAsset(t, "dashboard.js")
	listener := regexp.MustCompile(`window\.addEventListener\("message", function \(e\) \{\n    var f = docFrame\(e\.source\), m = e\.data;\n    if \(!f \|\| !m \|\| typeof m !== "object"\) return;\n[\s\S]*?\n  \}\);\n`).FindString(js)
	if !strings.Contains(listener, `m.wbDoc === "search"`) {
		t.Fatalf("the docFrame-gated listener does not take {wbDoc: \"search\"}:\n%s", listener)
	}
	matcher, err := commandShortcutScript()
	if err != nil {
		t.Fatal(err)
	}
	if len(matcher) == 0 {
		t.Skip("frontend build required")
	}
	runNode(t, "search key from a doc frame", boardFrameClientDependencies+`(function () {
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var opens = 0, shHidden = false;
var navigator = { userActivation: { isActive: true } };
var frameWin = {}, otherWin = {}, frameEl = { getClientRects:()=>[{}], getAttribute: function () { return "topic:body"; } };
function docFrame(win) { return win === frameWin ? frameEl : undefined; }
var handler = null;
var window = { addEventListener: function (t, fn) { if (t === "message") handler = fn; } };
`+string(matcher)+`
window.WsCommandModalOwner.registerHandler({open:()=>{opens++;},toggle:()=>{opens++;},close(){},isOpen:()=>false});
function shCommandMessage(m) { var match=window.WsCommandShortcut.commandMessage(m); if(match)window.WsCommandModalOwner.trigger(match.key,match.mode); }
`+listener+`
function send(src, data) { if (data.docKey === undefined) data.docKey = "topic:body"; handler({ source: src, data: data }); }
send(frameWin, { wbDoc: "search" });
check("a key in a body frame opens the palette", opens, 1);
send(otherWin, { wbDoc: "search" });
check("a window that is no doc frame is ignored", opens, 1);
send(frameWin, { wbDoc: "search", docKey: "entry:e7" });
check("the wrong document identity is ignored", opens, 1);
navigator.userActivation.isActive = false;
send(frameWin, { wbDoc: "search" });
check("a post with no user key press opens nothing", opens, 1);
navigator.userActivation.isActive = true;
frameEl.hidden = true;
send(frameWin, { wbDoc: "command-modal", mode:"toggle", shortcut:"ctrl-space" });
check("hidden frame ignored", opens, 1);
frameEl.hidden = false;
send(frameWin, { wbDoc: "command-modal", mode:"toggle", shortcut:"ctrl-space" });
check("approved command reaches the owner once", opens, 2);
process.stdout.write(bad.join("\n"));
})();
`)
}
