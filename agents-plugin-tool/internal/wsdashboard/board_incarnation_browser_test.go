//go:build browser

package wsdashboard

import (
	"fmt"
	"strings"
	"testing"
)

func TestComposerBoardIncarnation(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := mustAsset(t, "dashboard.js")
	runNode(t, "assembled dashboard syntax", fmt.Sprintf("new (require('node:vm').Script)(%q);", src))
	runNode(t, "composer incarnation", selectionCodecSource(t)+composerToastPrelude+composerSendSource(t, src)+composerFunc(t, src, "boardDraft")+outboxDOM+`
var sending = false, boardIncarnation = "rendered-old", rid = "session", draftTimer = null;
function inlineEditor() { return null; }
function inlineRows(kind) { var edit = inlineEditor(); return edit ? edit.ordered().filter(function (r) { return r.kind === kind; }) : []; }
// This fixture has no popup or voice-provenance source.
function commitOpenMention() {}
function recomputeVoiceInput() {}
var saves = 0, reloads = 0, postedBody;
saveDraft = function () { saves++; return Promise.resolve(true); };
window.location = { reload: function () { reloads++; } };
function noteWarn() {}
chipList = function () { return [{ id: "01", answer: "ok" }]; };
function boardItem() { return null; }
var reply;
post = function (route, body, done) { postedBody = body; reply = done; };
ctext.value = "answer"; sendMessage();
check("send carries rendered incarnation", postedBody.boardIncarnation, "rendered-old");
reply(false, "board-replaced");
setImmediate(function () {
check("stale response reloads page", reloads, 1);
check("failed send saved before reload", saves, 2);
check("refused send never acknowledged", outbox.filter(function (m) { return m.acked; }).length, 0);
boardIncarnation = "replacement";
var restored = boardDraft({ boardIncarnation: "rendered-old", text: "keep my text", chips: [{ id: "01", answer: "ok" }] });
check("saved old-incarnation chips are not restored onto replacement", restored.chips, []);
check("free text survives replacement reload", restored.text, "keep my text");
process.stdout.write(bad.join("\n"));
});
`)
	if !strings.Contains(src, `var boardIncarnation = root.getAttribute("data-board-incarnation")`) {
		t.Fatal("incarnation must be frozen from the rendered page, not live-swapped markup")
	}
	runNode(t, "steer incarnation", composerToastPrelude+composerFunc(t, src, "post")+`
var rid = "session", boardIncarnation = "rendered-old", captured, refused = false, reloads = 0, draftTimer = null;
function saveDraft() {}
var fetch = function (url, options) {
  captured = JSON.parse(options.body);
  return Promise.resolve({ ok: false, status: 409, text: function () { return Promise.resolve("board-replaced\n"); } });
};
window.fetch = fetch;
window.location = { reload: function () { reloads++; } };
post("steer", { id: "held" }, function (ok, answer) { refused = !ok && answer === "board-replaced"; });
setTimeout(function () {
  check("steer carries rendered incarnation", captured.boardIncarnation, "rendered-old");
  check("stale steer refused", refused, true);
  check("stale steer reloads", reloads, 1);
  process.stdout.write(bad.join("\n"));
}, 0);
`)
}

func TestComposerRestoredAnswerIncarnation(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := mustAsset(t, "dashboard.js")
	runNode(t, "restored answer incarnation", composerToastPrelude+composerFilePrelude+composerFunc(t, src, "restoreHeldNow")+`
var boardIncarnation = "2026-11-18T00:00:00.000Z", MARKER = "image ([0-9]+)";
function inlineEditor() { return null; }
function inlineRows(kind) { var edit = inlineEditor(); return edit ? edit.ordered().filter(function (r) { return r.kind === kind; }) : []; }
function noteWarn() {}
function splitSelectionText(text) { return { text: text, groups: [] }; }
function markerNums() { return {}; }
function restoreTopics() { return []; }
function shiftMentions() {}
function validMentions(v) { return v || []; }
function validCloseRequests(v) { return v || []; }
function validPicks(v) { return v || []; }
function validConsoles(v) { return v || []; }
// Restored answers in this fixture carry no voice provenance.
function recomputeVoiceInput() {}
function putChip(c) { chips[c.id] = c; }
restoreHeldNow([{ sentAt: Date.parse(boardIncarnation) - 1, chips: [{ id: "01", answer: "old" }] }]);
check("cancelled pre-load answer cannot attach to reused ID", chips["01"], undefined);
restoreHeldNow([{ sentAt: Date.parse(boardIncarnation) + 1, chips: [{ id: "01", answer: "current" }] }]);
check("current cancelled answer can be restored", chips["01"].answer, "current");
process.stdout.write(bad.join("\n"));
`)
}
