//go:build browser

package wsdashboard

import (
	"testing"
)

// TestTrackerAdapterRevalidates pins the page adapter's revalidation
// (dashboard-tracker.js, tkReadAll through tkReload): the first reload
// reads without a tag, the next sends each answer's ETag and, when every
// answer is a 304, keeps the cache and does not redraw; a new revision
// whose list is the same and whose view is a 304 does not redraw either
// but takes the list's revision; a changed view redraws; and a frame with
// nothing held revalidates a sibling frame's answer and takes it on a 304.
func TestTrackerAdapterRevalidates(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	block := dashboardJSBlock(t, "\n  function tkErrText(status, v) {", "\n  // tkRegistryWrite posts")
	runTrackerNode(t, "adapter revalidation", `
var tkApi = {}, tkOrder = [], tkHidden = [], tkInfo = {}, tkViews = {}, tkErrs = {}, tkSeen = {}, tkHostErr = null, tkSupport = false, tkLastRev = null;
var tkBusy = false, tkQueued = false, tkNext = [], tkNudgedRev = null;
var sent = [], answers = {}, notes = 0, bad = [];
var tkSubs = [function () { notes++; }];
function wsT(k) { return k; }
function shStage(fn) { fn(); }
function shHolding() { return false; }
function tkMount() {}
function tkUrl(id, op) { return "/tracker/stores/" + id + "/" + op; }
// Each path answers answers[path] ([status, body, etag]), or 304 to its etag.
function tkFetch(path, body, done, keepalive, signal, tag) {
  sent.push([path, tag || ""]);
  var a = answers[path];
  if (tag && tag === a[2]) { done(304, {}, a[2], ""); return; }
  done(a[0], a[1], a[2], JSON.stringify(a[1]));
}
`+block+`
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
// Pin legacy ETag/lending separately from summary cursor tests.
tkLegacy.s = true;
answers["/tracker/stores"] = [200, { rev: 1, stores: [{ id: "s" }] }, 'W/"l1"'];
answers["/tracker/stores/s/view"] = [200, { view: { v: 1 }, seen: { badge: ["b"], read: [] } }, 'W/"v1"'];
tkReload();
check("first reload sends no tag", sent, [["/tracker/stores", ""], ["/tracker/stores/s/view", ""]]);
check("first reload draws", [notes, tkViews.s, tkLastRev], [1, { v: 1 }, 1]);

sent = []; notes = 0; tkLastRev = null;
tkReload();
check("next reload revalidates", sent, [["/tracker/stores", 'W/"l1"'], ["/tracker/stores/s/view", 'W/"v1"']]);
check("every answer a 304", [notes, tkViews.s, tkLastRev, tkOrder], [0, { v: 1 }, 1, ["s"]]);

answers["/tracker/stores"] = [200, { rev: 2, stores: [{ id: "s" }] }, 'W/"l2"'];
notes = 0;
tkReload();
check("a new revision with nothing new", [notes, tkViews.s, tkLastRev], [0, { v: 1 }, 2]);

answers["/tracker/stores/s/view"] = [200, { view: { v: 2 }, seen: { badge: [], read: [] } }, 'W/"v2"'];
notes = 0;
tkReload();
check("a changed view redraws", [notes, tkViews.s, tkAnswers.s.tag], [1, { v: 2 }, 'W/"v2"']);

var window = { parent: { frames: [{ wsTrackerAnswer: function (id) {
  return id === "s" ? { tag: 'W/"v2"', text: JSON.stringify({ view: { v: 2 }, seen: { badge: ["x"], read: [] } }) } : null;
} }] } };
tkViews = {}; tkErrs = {}; tkSeen = {}; tkAnswers = {}; tkList = null; sent = []; notes = 0;
tkReload();
check("a new frame revalidates the sibling's answer", sent[1], ["/tracker/stores/s/view", 'W/"v2"']);
check("and takes it on a 304", [notes, tkViews.s, tkSeen.s.badge, tkAnswers.s.tag], [1, { v: 2 }, { x: true }, 'W/"v2"']);
process.stdout.write(bad.join("\n"));
`)
}
