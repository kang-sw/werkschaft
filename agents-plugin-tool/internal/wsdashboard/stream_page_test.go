package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// streamPageHarness is a fake WebSocket, a fake connection indicator, and a
// virtual clock for running dashboard.js's stream code under node.
func streamPageHarness(t *testing.T) string {
	t.Helper()
	return `
var now = 0, timers = [], tid = 0;
var assetsSkewed = false;
function onSessionReset() {}
function sessionRaf(fn) { fn(); }
function queueRegionApply(ev) { swap(ev.name, ev.hash, streamInputResolve(ev.name, ev.hash, ev.html)); }
function flushRegionApplies() {}
function holdPendingRegions() {}
function applyRegions(updates) { updates.forEach(function(ev) { swap(ev.name, ev.hash, ev.html); }); }
function setTimeout(fn, ms) { var id = ++tid; timers.push({ id: id, at: now + (ms || 0), fn: fn }); return id; }
function clearTimeout(id) { timers = timers.filter(function (t) { return t.id !== id; }); }
function advance(ms) {
  var end = now + ms;
  for (;;) {
    timers.sort(function (a, b) { return a.at - b.at || a.id - b.id; });
    var t = timers[0];
    if (!t || t.at > end) break;
    timers.shift(); now = t.at; t.fn();
  }
  now = end;
}
var sockets = [];
function WebSocket(url) { this.url = url; this.sent = []; this.closed = false; this.readyState = WebSocket.OPEN; sockets.push(this); }
WebSocket.OPEN = 1;
WebSocket.prototype.send = function (d) { this.sent.push(d); };
WebSocket.prototype.close = function () { this.closed = true; this.readyState = 3; };
WebSocket.prototype.msg = function (event, data) { this.onmessage({ data: JSON.stringify(data === undefined ? { event: event } : { event: event, data: data }) }); };
WebSocket.prototype.fail = function () { this.onerror({}); this.onclose({}); };
var window = { WebSocket: WebSocket };
var location = { protocol: "http:", host: "localhost:1234" };
var bad = [], log = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
function wsT(k) { return k; }
var indicator = { title: "", off: false, classList: { toggle: function (c, on) { indicator.off = on; } } };
function q() { return [indicator]; }
var doc = { hidden: false, listeners: {} };
doc.addEventListener = function (type, fn) { (doc.listeners[type] = doc.listeners[type] || []).push(fn); };
doc.removeEventListener = function (type, fn) { doc.listeners[type] = (doc.listeners[type] || []).filter(function (f) { return f !== fn; }); };
doc.dispatchEvent = function (e) { (doc.listeners[e.type] || []).slice().forEach(function (fn) { fn(e); }); };
// The page stands alone: no shell around it, no shell above it.
var shell = false, framed = false, shHidden = false, shTrackerRev = null;
var boardLatest = null, railAttention = null;
// No shell session return is open (dashboard-board.js boardReturnShown);
// receiveRegion reads this window on every board update.
var boardReturnTimer = 0, boardReturnFresh = false;
function shDrafts() { return false; }
` + dashboardFuncs(t, "docHidden", "pageHidden") + mustAsset(t, "dashboard-stream-input.js")
}

// Include the real stream lifecycle state as well as the requested functions.
// A bare connect slice misses the epoch, cancellation and cached-frame owner.
func streamClientFuncs(t *testing.T, names ...string) string {
	t.Helper()
	return dashboardJSBlock(t, "\n  var mainStream =", "\n  function connect(") + dashboardFuncs(t, names...)
}

// TestPageStreamsRideWebSocket pins the page side of the stream transport
// (dashboard.js openStream, connect, supOpen): the page opens no
// EventSource; the page stream opens a WebSocket with the held hashes,
// answers pings, applies regions (holding them on a hidden tab while the
// tracker event still acts), shows a drop and a recovery on the connection
// indicator, forgets the tracker revision and reconnects once per drop with
// the hashes held then, and confirms "gone" by a delayed HTTP probe. The
// support chat's stream treats its first entries region after each connect
// as history and acts on the ui lines of later ones, a hidden tab included, retries a drop,
// and closes on "gone". The cases execute under node when it is installed.
func TestPageStreamsRideWebSocket(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	if strings.Contains(js, "EventSource") {
		t.Fatal("dashboard.js still opens an EventSource")
	}
	block := func(what, pattern string) string {
		t.Helper()
		got := regexp.MustCompile(pattern).FindString(js)
		if got == "" {
			t.Fatalf("dashboard.js holds no %s", what)
		}
		return got
	}
	open := block("openStream", `(?s)\n  function openStream\(path, on\) \{.*?\n  \}\n`)
	connect := block("connected ... connect", `(?s)\n  var sseOn = true;\n.*?\n  // showRegions applies`)
	sup := block("supOpen ... supClose", `(?s)\n  function supOpen\(c\) \{.*?\n  function supClose\(c\) \{.*?\n  \}\n`)
	act := block("supActUI", `(?s)\n  function supActUI\(c, added, st\) \{.*?\n  \}\n`)

	runNode(t, "page stream", "(async function () {\n"+streamPageHarness(t)+`
function fetch() { return Promise.resolve({ status: 404 }); }
var mode = "session", rid = "rid1", worktree = "", heldNow = "board.1,head.2", hiddenRegions = {}, modeHash = "", liveMode = false;
function held() { return heldNow; }
function boardInputFull() { return null; }
function trackerLost() { log.push("lost"); }
function trackerNudge(rev) { log.push("nudge:" + rev); }
function swap(name, hash, html) { log.push("swap:" + name + "." + hash); }
function tlHold(name) { log.push("hold:" + name); }
function modeChanged(m) { log.push("mode:" + m); }
function syncBadge() {}
function banner(text) { log.push("banner:" + text); }
function CustomEvent(type, options) { this.type = type; this.detail = options.detail; }
`+open+connect+`
connect();
check("one socket with the held hashes", sockets.map(function (s) { return s.url; }), ["ws://localhost:1234/s/rid1/events?h=" + encodeURIComponent("board.1,head.2") + "&topics=1&itemstates=1&railrows=1&treerows=1&entryrows=1&panelrows=1&rowdelta=2&display=1"]);
var s = sockets[0];
s.onopen({});
check("open lights the indicator", indicator.off, false);
s.msg("region", { name: "board", hash: "3", html: "<p>b</p>" });
s.msg("tracker", { rev: 0 });
check("region and tracker act", log, ["swap:board.3", "nudge:0"]);
var auditStates = [], audit = {rid: "rid1", status: "running", topic: "work", proposals: []};
doc.addEventListener("ws-board-audit", function (e) { auditStates.push(e.detail); });
s.msg("board-audit", audit);
s.msg("board-audit", {rid: "other-session", status: "clean"});
check("audit push is scoped to the current session", auditStates, [audit]);

// The exec job revision event of a newer daemon (execjobs): a page that does
// not list the name ignores it, and the frames after it still act.
s.msg("execjobs", { rev: 5 });
check("an event name the page does not list is ignored", log, ["swap:board.3", "nudge:0"]);
s.msg("ping");
check("open reports visibility and ping is answered", s.sent, ['{"event":"visibility","visible":true}', '{"event":"pong"}']);
log = [];
doc.hidden = true;
s.msg("region", { name: "head", hash: "4", html: "<p>h</p>" });
s.msg("tracker", { rev: 1 });
check("a hidden tab holds regions, the tracker still acts", [log, Object.keys(hiddenRegions)], [["hold:head", "nudge:1"], ["head"]]);
doc.hidden = false;
log = [];
heldNow = "board.3,head.4";
s.fail();
check("a drop shows on the indicator and forgets the revision", [indicator.off, log], [true, ["lost"]]);
advance(2999);
check("no reconnect before 3 s", sockets.length, 1);
advance(1);
check("one reconnect per drop, with the hashes held now", sockets.map(function (x) { return x.url; }).slice(1), ["ws://localhost:1234/s/rid1/events?h=" + encodeURIComponent("board.3,head.4") + "&topics=1&itemstates=1&railrows=1&treerows=1&entryrows=1&panelrows=1&rowdelta=2&display=1"]);
var r = sockets[1];
r.onopen({});
check("recovery shows on the indicator", indicator.off, false);
s.msg("region", { name: "board", hash: "9", html: "" });
check("the dropped socket is ignored", log, ["lost"]);
s.msg("board-audit", {rid: "rid1", status: "clean"});
check("dropped sockets cannot replace audit state", auditStates, [audit]);

log = [];
r.msg("gone", {});
r.onclose({});
check("gone does not banner immediately", log, ["lost"]);
advance(3000);
await Promise.resolve();
advance(10000);
check("confirmed gone is final", [log, indicator.off, r.closed, sockets.length], [["lost", "banner:js.banner.gone"], true, true, 2]);
mode = "index";
connect();
check("the index stream", sockets[2].url, "ws://localhost:1234/events?h=" + encodeURIComponent("board.3,head.4") + "&rowdelta=2&display=1");
shell = true;
connect();
check("the shell opts into rail rows", sockets[3].url, "ws://localhost:1234/rail/events?h=" + encodeURIComponent("board.3,head.4") + "&railrows=1&rowdelta=2&display=1");
var companionUpdates = [], companion = {enabled: true, director: "rules", pack: "auto", preset: "werkschaft-d1", agentCooldownSeconds: 30, agentHourlyCap: 20};
doc.addEventListener("ws-companion-config", function (e) { companionUpdates.push(e.detail); });
sockets[3].msg("companion", companion);
check("the shell publishes the live companion settings", [window.wsCompanionConfig, companionUpdates], [companion, [companion]]);
sockets[3].msg("companion", Object.fromEntries(Object.entries(companion).reverse()));
check("reordered duplicate companion config is ignored", companionUpdates.length, 1);
sockets[3].msg("companion", Object.assign({}, companion, {pack: "changed"}));
check("changed companion config dispatches", companionUpdates.length, 2);
sockets[3].msg("companion", companion);
check("returning to previous config dispatches", companionUpdates.length, 3);
companionUpdates = [companion];
var companionCommands = [], directed = {sessionId: "rid1", expression: "happy", quip: "hi", ttl_ms: 3000};
doc.addEventListener("ws-companion-command", function (e) { companionCommands.push(e.detail); });
sockets[3].msg("companion-command", directed);
check("the shell hands companion commands to its companion", companionCommands, [directed]);
var companionFocus = [];
doc.addEventListener("ws-companion-focus", function (e) { companionFocus.push(e.detail); });
sockets[3].msg("companion-focus", {token: "abc123"});
check("the shell hands its focus token to the companion", [window.wsCompanionFocusToken, companionFocus], ["abc123", ["abc123"]]);
shell = false; framed = true; mode = "session";
connect();
check("the frame requests tree but not absent rail rows", sockets[4].url, "ws://localhost:1234/s/rid1/events?h=" + encodeURIComponent("board.3,head.4") + "&frame=1&topics=1&itemstates=1&treerows=1&entryrows=1&panelrows=1&rowdelta=2&display=1");
sockets[4].msg("companion", {enabled: false});
check("a frame leaves the shell companion settings alone", [window.wsCompanionConfig, companionUpdates], [companion, [companion]]);
sockets[4].msg("companion-command", {sessionId: "rid1", quip: "frame"});
check("a frame ignores companion commands", companionCommands, [directed]);
sockets[4].msg("companion-focus", {token: "frame"});
check("a frame ignores the focus token", [window.wsCompanionFocusToken, companionFocus], ["abc123", ["abc123"]]);
var companionReads = [];
// The empty panel region establishes the last keyed baseline on reconnect.
doc.createElement = function () { return { childNodes: [], children: [], innerHTML: "" }; };
companionRelay = { board: function (html) { companionReads.push(html); }, reconcile: function (ready) { companionReads.push(ready); } };
sockets[4].msg("region", {name: "board", hash: "catch-up", html: "<p>reconciled board</p>"});
sockets[4].msg("region", {name: "panels", hash: "held", html: ""});
sockets[4].msg("region", {name: "panels", hash: "live", html: ""});
check("companion baselines the canonical board at the first panel render", companionReads, ["<p>reconciled board</p>", true]);
companionRelay = null;
worktree = "/fixture";
connect();
check("worktree excludes tree rows", sockets[5].url, "ws://localhost:1234/events?h=" + encodeURIComponent("board.3,head.4") + "&frame=1&topics=1&itemstates=1&rowdelta=2&display=1");
// Reopening the shell stream must dedupe config while delivering a fresh focus token.
shell = true; framed = false;
connect();
var reconnectSocket = sockets[sockets.length - 1];
reconnectSocket.msg("companion", companion);
reconnectSocket.msg("companion-focus", {token: "reconnected"});
check("reconnect dedupes config", companionUpdates, [companion]);
check("reconnect still delivers focus", companionFocus, ["abc123", "reconnected"]);
process.stdout.write(bad.join("\n"));
})();
`)

	runNode(t, "support chat stream", "(function () {\n"+streamPageHarness(t)+`
var regions = [], acted = [];
function supShown() { return true; }
var supH = { uiCommand: function (id, cmd) { acted.push(id + ":" + cmd.op + ":" + cmd.arg); } };
function uiLine(op, arg) { return { matches: function () { return true; }, getAttribute: function (k) { return { "data-ui-op": op, "data-ui-arg": arg }[k] || null; } }; }
// supRegion stands in for the DOM merge: an entries region adds one ui line.
function supRegion(c, name, html, st) {
  regions.push(name + (st ? ":live" : ":history"));
  if (st && name === "entries") supActUI(c, [uiLine("view", html)], st);
}
`+open+act+sup+`
var c = { id: "store1", conv: { id: "conv1", page: "/s/conv1" }, root: { parentNode: {} }, st: null, stFor: null, retry: null };
supOpen(c);
supOpen(c);
check("one socket for the conversation", sockets.map(function (s) { return s.url; }), ["ws://localhost:1234/s/conv1/events?regions=entries,convlive&display=1"]);
var s = sockets[0];
s.onopen({});
s.msg("region", { name: "convlive", html: "" });
s.msg("region", { name: "entries", html: "kanban" });
doc.hidden = true;
s.msg("region", { name: "entries", html: "list" });
s.msg("ping");
check("the first entries region is history, later ones act, hidden or not", [regions, acted, s.sent], [["convlive:history", "entries:history", "entries:live"], ["store1:view:list"], ['{"event":"visibility","visible":true}', '{"event":"pong"}']]);
regions = []; acted = [];
s.fail();
check("a drop closes the stream", [c.st, s.closed], [null, true]);
advance(2000);
check("one retry after 2 s", sockets.length, 2);
var r = sockets[1];
s.msg("region", { name: "entries", html: "late" });
r.msg("region", { name: "entries", html: "again" });
r.msg("region", { name: "entries", html: "table" });
check("a reconnect's first entries region is history again; the old socket is ignored", [regions, acted], [["entries:history", "entries:live"], ["store1:view:table"]]);
r.msg("gone", {});
r.onclose({});
advance(10000);
check("gone closes for good", [c.st, r.closed, sockets.length], [null, true, 2]);
process.stdout.write(bad.join("\n"));
})();
`)
}

// TestPageReloadsOnOtherAssets pins the page side of the assets identity
// (dashboard.js connect's onAssets): the same identity, none from the
// daemon, or none on the page does nothing; another one reloads, or banners
// while a draft is held; and a second reload for the same identity in one
// tab banners instead, so a page never reloads in a loop. The cases execute
// under node when it is installed.
func TestPageReloadsOnOtherAssets(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	block := func(what, pattern string) string {
		t.Helper()
		got := regexp.MustCompile(pattern).FindString(js)
		if got == "" {
			t.Fatalf("dashboard.js holds no %s", what)
		}
		return got
	}
	open := block("openStream", `(?s)\n  function openStream\(path, on\) \{.*?\n  \}\n`)
	connect := block("connected ... connect", `(?s)\n  var sseOn = true;\n.*?\n  // showRegions applies`)
	draft := block("holdsDraft", `\n  function holdsDraft\(\) \{[^\n]+\n`)
	modeChanged := block("modeChanged", `(?s)\n  function modeChanged\(next\) \{.*?\n  \}\n`)

	runNode(t, "assets identity", "(function () {\n"+streamPageHarness(t)+`
var mode = "session", rid = "rid1", worktree = "", hiddenRegions = {}, modeHash = "", liveMode = false;
function held() { return ""; }
function trackerLost() {}
function trackerNudge() {}
function boardSaveReload() { log.push("save-board"); }
function swap() {}
function tlHold() {}
function syncBadge() {}
function banner(text) { log.push("banner:" + text); }
var ctext = { value: "" }, cmdSel = null, imgs = [], closeRequests = [], voiceInput = false, pendingDelivery = false;
function outboxUnsent() { return pendingDelivery; }
function boardAnswers() { return false; }
function topicNotes() { return []; }
var mine = "aaa";
var root = { getAttribute: function (k) { return k === "data-assets" ? mine : null; } };
var stored = {};
window.sessionStorage = {
  getItem: function (k) { return Object.prototype.hasOwnProperty.call(stored, k) ? stored[k] : null; },
  setItem: function (k, v) { stored[k] = String(v); }
};
location.reload = function () { log.push("reload"); };
`+open+draft+modeChanged+connect+`
connect();
var s = sockets[0];
s.msg("assets", { id: "aaa" });
check("the same assets do nothing", log, []);
s.msg("assets", {});
check("a daemon naming none does nothing", log, []);
s.msg("assets", { id: "bbb" });
check("other assets save before reloading", log, ["save-board", "reload"]);
log = [];
s.msg("assets", { id: "bbb" });
check("a second reload for the same assets banners instead", log, ["banner:js.banner.updated"]);
log = [];
s.msg("assets", { id: "ccc" });
check("newer assets reload again", log, ["save-board", "reload"]);
log = [];
ctext.value = "draft";
s.msg("assets", { id: "ddd" });
check("a held draft banners", log, ["banner:js.banner.updated"]);
log = [];
ctext.value = "";
closeRequests = [{ topic: "close-only", reason: "" }];
check("an empty-reason close-only draft is held", holdsDraft(), true);
s.msg("assets", { id: "close-assets" });
check("a close-only draft prevents an assets reload", log, ["banner:js.banner.updated"]);
log = [];
modeChanged("live");
modeChanged("session");
check("a close-only draft prevents mode reloads", log, ["banner:js.banner.appeared", "banner:js.banner.wentaway"]);
log = [];
closeRequests = [];
check("removing the last close request releases the draft guard", holdsDraft(), false);
window.WsBoardNotes = { entries: function () { return [{text:"stored off-DOM note"}]; } };
check("stored board notes hold a session", holdsDraft(), true);
window.WsBoardNotes = null;
window.BoardPopupComposer = { shared: function () { return {isOpen:function(){return true;}}; } };
check("an open unsaved popup holds a session", holdsDraft(), true);
window.BoardPopupComposer = null;
s.msg("assets", { id: "close-assets" });
modeChanged("live");
check("assets and modes can reload after removing the request", log, ["save-board", "reload", "reload"]);
log = [];
pendingDelivery = true;
s.msg("assets", { id: "delivery-assets" });
modeChanged("live");
check("pending delivery keeps the composer across automatic reload attempts", log, ["banner:js.banner.updated", "banner:js.banner.appeared"]);
pendingDelivery = false;
log = [];
mine = null;
s.msg("assets", { id: "eee" });
check("a page rendered without an identity does nothing", log, []);
log = [];
mine = "aaa";
shell = true;
var shFrames = [{ el: { contentWindow: { wsSaveBoardReload: function () { log.push("save-frame"); } } } }, { el: { contentWindow: { wsSaveBoardReload: function () { log.push("save-inactive"); } } } }];
var shOn = shFrames[0];
s.msg("assets", { id: "fff" });
check("shell saves only its active frame before reload", log, ["save-board", "save-frame", "reload"]);
log = [];
shOn = { el: {} };
s.msg("assets", { id: "ggg" });
check("shell tolerates an unavailable active frame", log, ["save-board", "reload"]);
log = [];
shOn = null;
s.msg("assets", { id: "hhh" });
check("shell tolerates no active frame", log, ["save-board", "reload"]);
process.stdout.write(bad.join("\n"));
})();
`)
}

// TestPageAssetsSwapSkewGuardAndDeferredReload pins the daemon hot-swap
// auto-reload contract:
//   - same-asset bootId change reloads when clean and defers when dirty;
//   - assetsSkewed blocks post-swap onRegion, onRailRows, onTreeRows,
//     onEntryRows, onPanelRows, onBoardTopics, and mode updates;
//   - clearing the held draft triggers the deferred reload automatically
//     (event-driven on input and via bounded fallback when cleared without DOM events)
//     and tears down all watchers/timers;
//   - the loop guard is keyed by (id, bootId) so a fresh bootId is never
//     suppressed by an older entry while the exact same (id, bootId) never loops;
//   - a framed session delegates swaps to its same-origin parent shell rather
//     than reloading only the iframe.
func TestPageAssetsSwapSkewGuardAndDeferredReload(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	block := func(what, pattern string) string {
		t.Helper()
		got := regexp.MustCompile(pattern).FindString(js)
		if got == "" {
			t.Fatalf("dashboard.js holds no %s", what)
		}
		return got
	}
	open := block("openStream", `(?s)\n  function openStream\(path, on\) \{.*?\n  \}\n`)
	connect := block("connected ... connect", `(?s)\n  var sseOn = true;\n.*?\n  // showRegions applies`)
	draft := block("holdsDraft", `\n  function holdsDraft\(\) \{[^\n]+\n`)

	runNode(t, "assets swap skew guard and deferred reload", "(function () {\n"+streamPageHarness(t)+`
var mode = "session", rid = "rid1", worktree = "", hiddenRegions = {}, modeHash = "", liveMode = false;
function held() { return ""; }
function trackerLost() {}
function trackerNudge() {}
function apScan() {}
function boardSaveReload() { log.push("save-board"); }
function swap(name, hash) { log.push("swap:" + name + "." + hash); }
function tlHold() {}
function syncBadge() {}
function modeChanged(m) { log.push("mode:" + m); }
function banner(text) { log.push("banner:" + text); }
var WsRail = {
  // Transport-only fixture: notification DOM scans have no rows.
  rowInputFull: function (html) { return { html: html, parsed: {} }; },
  rowInputPatch: function (base, ev) { return base ? { html: ev.hash, parsed: {} } : null; },
  rowInputAttentionRows: function () { return []; }
};
function boardInputFull(html) { return { html: html }; }
function boardInputPatch(base, ev) { return base ? { html: ev.hash } : null; }
function entryInputFull(html) { return { html: html }; }
function entryInputPatch(base, ev) { return base ? { html: ev.hash } : null; }
var ctext = { value: "" }, cmdSel = null, imgs = [], closeRequests = [], pendingDelivery = false;
function outboxUnsent() { return pendingDelivery; }
function boardAnswers() { return false; }
function topicNotes() { return []; }
var mine = "aaa";
var root = { getAttribute: function (k) { return k === "data-assets" ? mine : null; } };
var stored = {};
window.sessionStorage = {
  getItem: function (k) { return Object.prototype.hasOwnProperty.call(stored, k) ? stored[k] : null; },
  setItem: function (k, v) { stored[k] = String(v); },
  removeItem: function (k) { delete stored[k]; }
};
location.reload = function () { log.push("reload"); };
`+open+draft+connect+`
connect();
var s = sockets[0];

// Initial boot and pre-swap region/row updates flow normally.
s.msg("assets", { id: "aaa", bootId: "b1", version: "0.55.0" });
s.msg("region", { name: "rail", hash: "r1", html: "ok" });
s.msg("rail-rows", { hash: "r2", rows: [] });
s.msg("region", { name: "board", hash: "bd1", html: "ok" });
s.msg("region", { name: "entries", hash: "e1", html: "ok" });
check("pre-swap updates apply", log, ["swap:rail.r1", "swap:rail.r2", "swap:board.bd1", "swap:entries.e1"]);
check("no idle timers before swap", timers.length, 0);

// (b) Same-asset bootId change triggers clean reload and persists reload toast marker.
log = [];
s.msg("assets", { id: "aaa", bootId: "b2", version: "0.55.1" });
check("same-asset bootId change reloads when clean", log, ["save-board", "reload"]);
check("attempt key stores id:bootId", stored[ASSETS_TRIED], "aaa:b2");
check("reload toast marker records version", JSON.parse(stored[RELOADED_TOAST]).version, "0.55.1");

// (d) Loop guard blocks exact (id, bootId) repeat, but allows a newer bootId with the same id.
assetsSkewed = false; lastBootId = "b1"; log = [];
s.msg("assets", { id: "aaa", bootId: "b2", version: "0.55.1" });
check("exact (id, bootId) repeat is loop-guarded", log, ["banner:js.banner.updated"]);
check("loop-guarded state does not arm deferred reload timer", timers.length, 0);
assetsSkewed = false; lastBootId = "b2"; log = [];
s.msg("assets", { id: "aaa", bootId: "b3", version: "0.55.2" });
check("fresh bootId with same id reloads despite older ASSETS_TRIED", log, ["save-board", "reload"]);
check("attempt key advances to newer bootId", stored[ASSETS_TRIED], "aaa:b3");

// (a)+(b) Dirty same-asset bootId change defers reload and blocks ALL post-swap DOM injection.
assetsSkewed = false; lastBootId = "b3"; log = [];
ctext.value = "unsent draft";
s.msg("assets", { id: "aaa", bootId: "b4", version: "0.55.3" });
check("dirty same-asset bootId change banners and defers", log, ["banner:js.banner.updated"]);
check("assetsSkewed set on dirty swap", assetsSkewed, true);
log = [];
s.msg("region", { name: "rail", hash: "r-skew", html: "<svg><use href='#i-rail-exec'/></svg>" });
s.msg("rail-rows", { hash: "r-skew-2", rows: [] });
s.msg("region", { name: "mode", hash: "m-skew", html: "history" });
s.msg("region", { name: "board", hash: "b-skew", html: "skew" });
s.msg("board-topics", { hash: "b-skew-2", topics: [] });
s.msg("tree-rows", { hash: "t-skew", rows: [] });
s.msg("entry-rows", { hash: "e-skew", rows: [] });
s.msg("panel-rows", { hash: "p-skew", rows: [] });
check("assetsSkewed blocks all post-swap region and delta row handlers", log, []);

// (c) Deferred reload does not fire while draft remains, then fires immediately on input clear.
advance(500);
check("still held while draft remains", log, []);
ctext.value = "";
doc.dispatchEvent({ type: "input" });
advance(0);
check("clearing draft triggers deferred reload immediately", log, ["save-board", "reload"]);
check("deferred reload writes attempt key", stored[ASSETS_TRIED], "aaa:b4");
check("deferred reload clears all pending timers", timers.length, 0);
check("deferred reload detaches input listener", (doc.listeners["input"] || []).length, 0);

// (c-2) Programmatic draft clear (no DOM event) is caught by the bounded fallback timer.
assetsSkewed = false; lastBootId = "b4"; log = [];
pendingDelivery = true;
s.msg("assets", { id: "aaa", bootId: "b5", version: "0.55.4" });
check("pending delivery defers reload", log, ["banner:js.banner.updated"]);
log = [];
pendingDelivery = false;
advance(500);
check("fallback timer triggers deferred reload once delivery clears", log, ["save-board", "reload"]);
check("fallback reload clears all pending timers", timers.length, 0);

// (e) Framed page delegates to same-origin parent shell rather than reloading only the iframe.
framed = true; assetsSkewed = false; lastBootId = "b5"; log = [];
window.parent = {
  wsShellAssetsSwap: function (ev) { log.push("parent:" + ev.id + ":" + ev.bootId + ":" + ev.restarted); }
};
s.msg("assets", { id: "bbb", bootId: "b6", version: "0.55.5" });
check("framed page delegates swap to parent shell", log, ["parent:bbb:b6:true"]);
check("framed page freezes its own skewed DOM immediately", assetsSkewed, true);
log = [];
s.msg("region", { name: "entries", hash: "e-skew-frame", html: "skew" });
check("framed page drops post-swap regions after delegating", log, []);

process.stdout.write(bad.join("\n"));
})();
`)
}

// TestPageAssetsSwapSkewGuardAndDeferredReloadSessionResetAndRepoDrafts pins
// two closely related reload-lifecycle contracts:
//   - invoking the registered onSessionReset callback after arming a dirty
//     assets reload clears pendingAssetsReload, listeners, and fallback timers;
//   - shell-owned window.wsSettingsRepoDrafts (via shDrafts and
//     hasRepoSettingsDrafts) defers daemon-swap reload with #dash-banner and
//     auto-reloads when the staged repo drafts clear.
func TestPageAssetsSwapSkewGuardAndDeferredReloadSessionResetAndRepoDrafts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	block := func(what, pattern string) string {
		t.Helper()
		got := regexp.MustCompile(pattern).FindString(js)
		if got == "" {
			t.Fatalf("dashboard.js holds no %s", what)
		}
		return got
	}
	open := block("openStream", `(?s)\n  function openStream\(path, on\) \{.*?\n  \}\n`)
	connect := block("connected ... connect", `(?s)\n  var sseOn = true;\n.*?\n  // showRegions applies`)
	draft := block("holdsDraft", `\n  function holdsDraft\(\) \{[^\n]+\n`)
	shDrafts := block("shDrafts", `(?s)\n  function shHolds\(x\) \{.*?\n  function shDrafts\(\) \{[^\n]+\n`)

	runNode(t, "onSessionReset cleanup and wsSettingsRepoDrafts deferral", "(function () {\n"+streamPageHarness(t)+`
var resetCallbacks = [];
function onSessionReset(fn) { resetCallbacks.push(fn); }
var shFrames = [], shSettingsEntry = null;
var mode = "session", rid = "rid1", worktree = "", hiddenRegions = {}, modeHash = "", liveMode = false;
function held() { return ""; }
function trackerLost() {}
function trackerNudge() {}
function boardSaveReload() { log.push("save-board"); }
function swap(name, hash) { log.push("swap:" + name + "." + hash); }
function tlHold() {}
function syncBadge() {}
function modeChanged(m) { log.push("mode:" + m); }
function banner(text) { log.push("banner:" + text); }
var ctext = { value: "" }, cmdSel = null, imgs = [], closeRequests = [], pendingDelivery = false;
function outboxUnsent() { return pendingDelivery; }
function boardAnswers() { return false; }
function topicNotes() { return []; }
var mine = "aaa";
var root = { getAttribute: function (k) { return k === "data-assets" ? mine : null; } };
var stored = {};
window.sessionStorage = {
  getItem: function (k) { return Object.prototype.hasOwnProperty.call(stored, k) ? stored[k] : null; },
  setItem: function (k, v) { stored[k] = String(v); },
  removeItem: function (k) { delete stored[k]; }
};
location.reload = function () { log.push("reload"); };
`+open+draft+connect+shDrafts+`
connect();
var s = sockets[0];
s.msg("assets", { id: "aaa", bootId: "b1", version: "0.55.0" });

// 1. Registered onSessionReset callback cleans up an armed pending reload.
check("onSessionReset registered", resetCallbacks.length > 0, true);
ctext.value = "unsent draft";
log = [];
s.msg("assets", { id: "aaa", bootId: "b2", version: "0.55.1" });
check("dirty reload armed", log, ["banner:js.banner.updated"]);
check("pending reload fallback timer armed", timers.length, 1);
check("input watcher attached", (doc.listeners["input"] || []).length, 1);
check("ws-draft-changed watcher attached", (doc.listeners["ws-draft-changed"] || []).length, 1);

resetCallbacks.forEach(function (fn) { fn(); });
check("onSessionReset clears fallback timer", timers.length, 0);
check("onSessionReset detaches input listener", (doc.listeners["input"] || []).length, 0);
check("onSessionReset detaches ws-draft-changed listener", (doc.listeners["ws-draft-changed"] || []).length, 0);
log = [];
ctext.value = "";
doc.dispatchEvent({ type: "input" });
advance(500);
check("clearing draft after onSessionReset does not reload", log, []);

// 2. Shell-owned window.wsSettingsRepoDrafts defers reload and auto-reloads on clear.
assetsSkewed = false; lastBootId = "b2"; log = [];
var repoDrafts = new Map();
repoDrafts.set("wt-1", new Map([['["workflow.lang",[]]', { action: "set", key: "workflow.lang", value: "ko" }]]));
window.wsSettingsRepoDrafts = repoDrafts;
check("shDrafts sees active wsSettingsRepoDrafts", shDrafts(), true);
check("hasRepoSettingsDrafts sees active wsSettingsRepoDrafts", hasRepoSettingsDrafts(), true);

s.msg("assets", { id: "aaa", bootId: "b3", version: "0.55.2" });
check("wsSettingsRepoDrafts defers reload with banner", log, ["banner:js.banner.updated"]);
check("assetsSkewed set while repo draft is held", assetsSkewed, true);
check("deferred timer armed for repo draft", timers.length, 1);

log = [];
advance(500);
check("reload stays deferred while wsSettingsRepoDrafts is non-empty", log, []);

repoDrafts.get("wt-1").clear();
doc.dispatchEvent({ type: "ws-draft-changed" });
advance(0);
check("clearing wsSettingsRepoDrafts triggers deferred reload via ws-draft-changed", log, ["save-board", "reload"]);
check("deferred reload clears timer", timers.length, 0);
check("deferred reload detaches ws-draft-changed listener", (doc.listeners["ws-draft-changed"] || []).length, 0);

// 3. Fallback timer also catches programmatic repo draft clearance without DOM event.
assetsSkewed = false; lastBootId = "b3"; log = [];
repoDrafts.get("wt-1").set("k", { action: "reset", key: "k" });
s.msg("assets", { id: "aaa", bootId: "b4", version: "0.55.3" });
check("second repo draft swap defers with banner", log, ["banner:js.banner.updated"]);
log = [];
repoDrafts.clear();
advance(500);
check("fallback timer reloads once wsSettingsRepoDrafts clears", log, ["save-board", "reload"]);
check("fallback reload clears all timers", timers.length, 0);

// 4. shSettingsEntry.wsHoldsDraft is also included in shDrafts.
shSettingsEntry = { el: { contentWindow: { wsHoldsDraft: function () { return true; } } } };
check("shDrafts checks shSettingsEntry.wsHoldsDraft", shDrafts(), true);
shSettingsEntry = null;
check("shDrafts returns false when clean", shDrafts(), false);

process.stdout.write(bad.join("\n"));
})();
`)
}

// TestShellAndIndexTemplatesIncludeDashBanner pins that both shell and index
// templates render #dash-banner so top-level daemon-swap banners never no-op.
func TestShellAndIndexTemplatesIncludeDashBanner(t *testing.T) {
	shellHTML, err := renderShellPage(shellPageData{Lang: "en", Src: "/?frame=1", Title: "Shell"}, nil)
	if err != nil {
		t.Fatalf("renderShellPage: %v", err)
	}
	if !strings.Contains(shellHTML, `id="dash-banner"`) {
		t.Errorf("shell template output lacks #dash-banner")
	}
	indexHTML, err := renderIndexPage(IndexView{Lang: "en"}, regionSet{}, nil, true, false)
	if err != nil {
		t.Fatalf("renderIndexPage: %v", err)
	}
	if !strings.Contains(indexHTML, `id="dash-banner"`) {
		t.Errorf("index template output lacks #dash-banner")
	}
}
