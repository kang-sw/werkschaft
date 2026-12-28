//go:build browser

package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// composerFunc returns dashboard.js's top-level page-script function name,
// from its declaration to its closing brace at the same indent.
func composerFunc(t *testing.T, src, name string) string {
	t.Helper()
	src = strings.ReplaceAll(src, "\r\n", "\n")
	block := regexp.MustCompile(`(?s)\n  function ` + name + `\(.*?\n  \}\n`).FindString(src)
	if block == "" {
		t.Fatalf("dashboard.js holds no function %s", name)
	}
	// Extraction fixtures must carry the actual sibling helpers their target
	// reads, as the assembled page does; do not add production fallback guards.
	var siblings []string
	switch name {
	case "steerHeld":
		siblings = []string{"composerCanSteer"}
	case "sendMessageNow":
		siblings = []string{"composerWindowSendError", "hasWindowCapture", "windowCaptureProtectionReady", "boundedCapture", "captureBlock", "captureSingleLine", "captureSegment", "validStagedActions"}
	case "restoreHeld":
		siblings = []string{"hasWindowCapture", "restoreWindowCaptureHeld", "windowCaptureProtectionReady"}
	case "restoreHeldNow":
		siblings = []string{"returnedWindowCaptureSlots", "returnedCaptureSlots", "returnedStagedActions"}
	case "returnedStagedActions":
		siblings = []string{"validStagedActions"}
	case "validStagedActions":
		siblings = []string{"stampTopicTitle"}
	case "returnedWindowCaptureSlots":
		siblings = []string{"returnedCaptureSlots"}
	case "hasWindowCapture", "returnedCaptureSlots":
		block = mustAsset(t, "dashboard-bundles.js") + block
	}
	for _, sibling := range siblings {
		block = composerFunc(t, src, sibling) + block
	}
	return block
}

// Partial restore scripts share the production attachment codecs
// with the Node VM fixtures. Load after the fixture creates window.
const composerFilePrelude = `
var rid;
eval(require("./testdata/composer-files-harness.cjs").heldFilesSource(window));
`

// outboxDefaults stands in for the page parts the outbox reads that a send
// harness may not stub: no conversation, no composer row, no draft store. A
// harness's own declaration, before or after, wins.
const outboxDefaults = `
var doc = typeof doc !== "undefined" ? doc : { querySelector: function () { return null; }, createElement: function () { return { appendChild: function () {}, setAttribute: function () {} }; } };
var q = typeof q !== "undefined" ? q : function () { return []; };
var marker = typeof marker !== "undefined" ? marker : function (n) { return "[Image #" + n + "]"; };
var queueDraft = typeof queueDraft !== "undefined" ? queueDraft : function () {};
var draftCaptureDB = null, draftCaptureReadFailed = false;
var restoring = false, draftDetached = false, draftLoaded = true, draftStore = null;
var preRouterEligible = typeof preRouterEligible !== "undefined" ? preRouterEligible : function () { return false; };
var saveDraft = typeof saveDraft !== "undefined" ? saveDraft : function () {};
var restoreHeld = typeof restoreHeld !== "undefined" ? restoreHeld : function () {};
var stagedActions = typeof stagedActions !== "undefined" ? stagedActions : [];
var boardOwn = typeof boardOwn !== "undefined" ? boardOwn : {};
var imgTrash = typeof imgTrash !== "undefined" ? imgTrash : {};
function inlineEditor() { return null; }
function inlineRows() { return []; }
var cexecSend = typeof cexecSend !== "undefined" ? cexecSend : function () { return false; };
var cancelComposerFlush = typeof cancelComposerFlush !== "undefined" ? cancelComposerFlush : function () {};
var pumpComposerFlush = typeof pumpComposerFlush !== "undefined" ? pumpComposerFlush : function () {};
var topicNoteEntries = typeof topicNoteEntries !== "undefined" ? topicNoteEntries : function () { return []; };
`

// composerSendSource is sendMessage with the outbox section it hands each
// message send to, behind outboxDefaults.
func composerSendSource(t *testing.T, src string) string {
	t.Helper()
	src = strings.ReplaceAll(src, "\r\n", "\n")
	outbox := regexp.MustCompile(`(?s)\n  // --- outbox .*?\n  function outboxSync\(\) \{.*?\n  \}\n`).FindString(src)
	if outbox == "" {
		t.Fatal("dashboard.js holds no outbox section ending in outboxSync")
	}
	// The slash picker also exercises its plain-text prefix filter. Loading
	// the capsule editor here would switch it to fuzzy ranking.
	files := selectionActualSource(t, src, []string{"textFiles =", "binFiles ="}, []string{"textMarker", "binMarker", "outboxAttachmentSummary"}, false)
	return outboxDefaults + files + mustAsset(t, "dashboard-animation.js") + mustAsset(t, "dashboard-cancel-journal.js") + composerFunc(t, src, "wireTopicNotes") + composerFunc(t, src, "sendMessage") + composerFunc(t, src, "sendMessageNow") + composerFunc(t, src, "heldAct") + composerFunc(t, src, "outboxBubble") + outbox + `
// Most send fixtures use a detached textarea with no composer row.
if (!ctext.closest) ctext.closest = function () { return null; };
persistOutbox = function (done) { done(true); };
`
}

// composerToastPrelude stubs what the composer's send, cancel, steer and
// interrupt paths read: a recording toast stack, a post whose answer each
// case sets, and no-op composer helpers.
const composerToastPrelude = `
// This isolated send fixture has no Computer Use picker or local command.
function composerComputerUseIntercept() { return false; }
// The outbox arms real 30s wait/linger timers; unref them so a pending timer
// never keeps node alive once the script's checks have run.
var setTimeout = (function (real) { return function (fn, ms) { var h = real(fn, ms); if (h && typeof h.unref === "function") h.unref(); return h; }; })(globalThis.setTimeout);
var bad = [], toasts = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var window = { WsToast: { show: function (t, o) { toasts.push([t, (o && o.kind) || "info"]); } } };
function wsT(k, a) { return a === undefined ? k : k + ":" + a; }
var bselections = [], mpend = null;
function allNums() { var nums = {}; imgs.forEach(function (p) { nums[p.n] = true; }); return nums; }
var answer = [true, { id: "20261122T000000.000000000Z-00000001" }];
function post(route, body, done) { done(answer[0], answer[1]); }
var ctext = { value: "", focus: function () {} }, imgs = [], imgSeq = 0, bmentions = [], closeRequests = [], stagedActions = [], wpicks = [], wconsoles = [], voiceInput = false, chips = {}, interrupting = false, interruptedTurn = null, cmdSel = null;
var boardPopup = null, composerVoiceInput = false, voiceInputDismissed = false;
function commitOpenMention() {}
function recomputeVoiceInput() { voiceInput = !voiceInputDismissed && !!composerVoiceInput; }
function sendText() { return ctext.value; }
function chipList() { return []; }
function topicNotes() { return []; }
function grow() {} function clearMentions() {} function dropImg() {} function release() {} function clearTrash() {}
function renderImgs() {} function dropChip() {} function setItem() {} function closeTopicNotes() {} function renderChips() {}
function clearDraft() {} function restoreHeld() {} function syncBadge() {} function leadTurn() { return 1; }
function followConvo() {} function boardFlushViewed() {}
function btn() { return { disabled: false, getAttribute: function () { return "h1"; } }; }
`

// TestComposerOutcomesToast runs the composer's outcome paths from
// dashboard.js under node: a failure or warning shows a "warn" toast, a
// success of cancel or interrupt shows a default (info) toast, steer success
// shows none, and a successful send shows none. The cases execute under node when it is
// installed.
func TestComposerOutcomesToast(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	src := strings.ReplaceAll(string(data), "\r\n", "\n")
	notes := regexp.MustCompile(`(?s)\n  function noteWarn\(text\) \{[^\n]*\n  function noteOk\(text\) \{[^\n]*\n`).FindString(src)
	if notes == "" {
		t.Fatal("dashboard.js holds no noteWarn / noteOk pair")
	}
	var fns strings.Builder
	fns.WriteString(composerSendSource(t, src))
	for _, name := range []string{"cancelHeld", "steerHeld", "interruptTurn"} {
		fns.WriteString(composerFunc(t, src, name))
	}
	runNode(t, "composer toasts", selectionCodecSource(t)+composerToastPrelude+composerFunc(t, src, "sessionCurrent")+notes+"var sending = false, rid = 'toast-session', sessionEpoch = 0;\n"+fns.String()+`
sendMessage();
check("an empty send warns", toasts, [["js.send.empty", "warn"]]);
toasts = []; ctext.value = "hi"; answer = [false, "busy"]; sendMessage();
check("a refused send warns", toasts, [["js.send.fail:busy", "warn"]]);
toasts = []; ctext.value = "hi"; answer = [true, { id: "20261122T000000.000000000Z-00000001" }]; sendMessage();
check("a successful send shows no toast", toasts, []);
toasts = []; answer = [false, "gone"]; cancelHeld(btn()); steerHeld(btn()); interruptTurn();
check("cancel, steer and interrupt failures warn", toasts, [["js.cancel.fail:gone", "warn"], ["js.steer.fail:gone", "warn"], ["js.interrupt.fail:gone", "warn"]]);
toasts = []; interrupting = false; answer = [true, {}]; steerHeld(btn()); interruptTurn();
interrupting = false; answer = [true, { held: [{ id: "h1" }] }]; interruptTurn();
check("steer success is silent and interrupt successes are info toasts", toasts, [["js.interrupt.ok", "info"], ["js.interrupt.restored", "info"]]);
toasts = []; answer = [true, { id: "h1" }]; cancelHeld(btn());
check("a cancel success is an info toast", toasts, [["js.cancel.ok", "info"]]);
process.stdout.write(bad.join("\n"));
`)
}
