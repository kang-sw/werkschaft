package wswhiteboard

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// formPrelude is a page for answers.js and form.js under node: a mini DOM
// built by parsing rendered board HTML, whose elements answer the selectors
// the form uses (tag, classes, attributes with = or ^=, :not() of one such
// selector, descendant and child combinators, a leading :scope, selector
// lists), with
// closest(), listeners, and a fire() that runs them, under a root element and
// a body whose class is BODY_CLASS ("full" unless the script sets it first).
// It is enough for the answer form, not a browser: no layout, no default
// actions; requestAnimationFrame callbacks run on frame().
const formPrelude = `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
function E(tag, attrs) { var me = this; this.tag = tag; this.children = []; this.parent = null; this.attrs = attrs || {}; this.on = {};
  this.hidden = "hidden" in this.attrs; this.checked = "checked" in this.attrs; this.value = ""; this.textContent = ""; this.style = {}; this.scrollHeight = 20;
  this.classList = { contains: function (c) { return me.cls().indexOf(c) >= 0; },
    toggle: function (c, on) { var l = me.cls().filter(function (x) { return x !== c; }); if (on) l.push(c); me.attrs["class"] = l.join(" "); },
    add: function (c) { this.toggle(c, true); }, remove: function (c) { this.toggle(c, false); } }; }
Object.defineProperties(E.prototype, {
  className: { configurable: true, get: function () { return this.attrs["class"] || ""; }, set: function (v) { this.attrs["class"] = v; } },
  textContent: { configurable: true, get: function () { return (this._text || "") + this.children.map(function (child) { return child.textContent; }).join(""); }, set: function (v) { this._text = v; this.children = []; } },
  tagName: { configurable: true, get: function () { return this.tag.toUpperCase(); } },
  ownerDocument: { configurable: true, get: function () { return document; } },
  parentNode: { configurable: true, get: function () { return this.parent; } },
  parentElement: { configurable: true, get: function () { return this.parent; } },
  firstElementChild: { configurable: true, get: function () { return this.children[0] || null; } },
  childNodes: { configurable: true, get: function () { return this.children; } }
});
E.prototype.appendChild = function (e) { e.parent = this; this.children.push(e); return e; };
E.prototype.removeChild = function (e) { this.children.splice(this.children.indexOf(e), 1); e.parent = null; };
E.prototype.removeEventListener = function (type, fn) { this.on[type] = (this.on[type] || []).filter(function (f) { return f !== fn; }); };
E.prototype.dispatchEvent = function (ev) { fire(this, ev.type, ev); };
E.prototype.getBoundingClientRect = function () { return { top: 100, bottom: 120, left: 40, right: 60, width: 20, height: 20 }; };
E.prototype.cls = function () { return (this.attrs["class"] || "").split(/\s+/).filter(Boolean); };
E.prototype.getAttribute = function (k) { return k in this.attrs ? this.attrs[k] : null; };
E.prototype.setAttribute = function (k, v) { this.attrs[k] = String(v); };
E.prototype.removeAttribute = function (k) { delete this.attrs[k]; };
E.prototype.hasAttribute = function (k) { return k in this.attrs; };
E.prototype.toggleAttribute = function (k, on) { if (on === undefined) on = !(k in this.attrs); if (on) this.setAttribute(k, ""); else this.removeAttribute(k); return on; };
E.prototype.addEventListener = function (type, fn) { (this.on[type] = this.on[type] || []).push(fn); };
E.prototype.focus = function () {}; E.prototype.blur = function () {}; E.prototype.select = function () {};
E.prototype.contains = function (n) { for (; n; n = n.parent) if (n === this) return true; return false; };
var rafs = {}, rafSeq = 0;
function requestAnimationFrame(fn) { rafs[++rafSeq] = fn; return rafSeq; }
function cancelAnimationFrame(id) { delete rafs[id]; }
function frame() { var f = rafs; rafs = {}; Object.keys(f).forEach(function (k) { f[k](); }); }
function fire(e, type, ev) {
  ev = ev || { target: e, key: "", bubbles: true, preventDefault: function () {}, stopPropagation: function () {} };
  if (!ev.target) ev.target = e;
  (e.on[type] || []).slice().forEach(function (fn) { fn.call(e, ev); });
  if (ev.bubbles) { if (e.parent) fire(e.parent, type, ev); else if (e !== document) fire(document, type, ev); }
}
function CustomEvent(type, opts) { this.type = type; this.bubbles = opts.bubbles; this.detail = opts.detail; }
function one(e, p) { var not = /^(.*):not\((.*)\)$/.exec(p); if (not) return one(e, not[1]) && !one(e, not[2]);
  var m = /^([a-z]*)((?:\.[\w-]+|\[[\w-]+(?:\^?="[^"]*")?\])*)$/.exec(p); if (!m) throw new Error("selector " + p);
  if (m[1] && e.tag !== m[1]) return false; var ok = true, cls = e.cls();
  m[2].replace(/\.([\w-]+)|\[([\w-]+)(?:(\^?)="([^"]*)")?\]/g, function (_, c, a, pre, v) {
    if (c && cls.indexOf(c) < 0) ok = false;
    if (a && (!(a in e.attrs) || (v !== undefined && (pre ? e.attrs[a].indexOf(v) !== 0 : e.attrs[a] !== v)))) ok = false; return ""; });
  return ok; }
function desc(e, out) { e.children.forEach(function (c) { out.push(c); desc(c, out); }); return out; }
function sel(root, s) { var out = [];
  s.split(",").forEach(function (alt) { var parts = alt.trim().split(/\s+/), set = [root]; if (parts[0] === ":scope") parts.shift();
    for (var i = 0; i < parts.length; i++) { var child = parts[i] === ">"; if (child) i++; var p = parts[i], next = [];
      set.forEach(function (e) { (child ? e.children : desc(e, [])).forEach(function (c) { if (one(c, p) && next.indexOf(c) < 0) next.push(c); }); }); set = next; }
    set.forEach(function (e) { if (e !== root && out.indexOf(e) < 0) out.push(e); }); });
  var all = desc(root, []); return out.sort(function (a, b) { return all.indexOf(a) - all.indexOf(b); }); }
E.prototype.querySelectorAll = function (s) { return sel(this, s); };
E.prototype.querySelector = function (s) { return sel(this, s)[0] || null; };
function is(e, s) { return s.split(",").some(function (alt) { var parts = alt.trim().split(/\s+/);
  return (function up(n, i) { if (!n || !one(n, parts[i])) return false; if (!i) return true;
    if (parts[i - 1] === ">") return up(n.parent, i - 2);
    for (n = n.parent; n; n = n.parent) if (up(n, i - 1)) return true; return false; })(e, parts.length - 1); }); }
E.prototype.closest = function (s) { for (var e = this; e; e = e.parent) if (is(e, s)) return e; return null; };
var VOID = { input: 1, br: 1, img: 1, meta: 1, hr: 1, link: 1 };
function parse(html) { var root = new E("#root"), cur = root;
  html.replace(/<!--[\s\S]*?-->|<(\/?)([a-zA-Z][\w-]*)((?:[^>"]|"[^"]*")*?)(\/?)>|[^<]+/g, function (m, close, tag, rest, self) {
    if (!tag) { if (m[0] !== "<") cur._text = (cur._text || "") + m; return ""; }
    tag = tag.toLowerCase();
    if (close) { for (var e = cur; e && e !== root; e = e.parent) if (e.tag === tag) { cur = e.parent; break; } return ""; }
    var attrs = {}; rest.replace(/([\w:-]+)(?:="([^"]*)")?/g, function (_, k, v) { attrs[k] = v === undefined ? "" : v.replace(/&#34;/g, '"').replace(/&amp;/g, "&"); return ""; });
    var el = new E(tag, attrs); el.parent = cur; cur.children.push(el);
    if (!self && !VOID[tag]) cur = el; return ""; });
  return root; }
if (typeof BODY_CLASS === "undefined") var BODY_CLASS = "full";
var root = parse(BOARD);
var document = { getElementById: function (id) { return sel(root, "[id]").filter(function (e) { return e.attrs.id === id; })[0] || null; },
  querySelectorAll: function (s) { return sel(root, s); }, querySelector: function (s) { return sel(root, s)[0] || null; },
  on: {}, addEventListener: E.prototype.addEventListener, removeEventListener: E.prototype.removeEventListener,
  dispatchEvent: E.prototype.dispatchEvent, execCommand: function () { return true; },
  createElement: function (tag) { return new E(tag); }, createElementNS: function (_, tag) { return new E(tag); },
  createTextNode: function (text) { var n = new E("text"); n.textContent = text; return n; },
  documentElement: new E("html"), body: new E("body", BODY_CLASS ? { "class": BODY_CLASS } : {}) };
var window = { document: document, innerWidth: 1024, innerHeight: 768, requestAnimationFrame: requestAnimationFrame, cancelAnimationFrame: cancelAnimationFrame, addEventListener: function () {} };
document.body.appendChild(root);
function byId(id) { return document.getElementById(id); }
function reply() { return byId("reply-text").value.replace(/^<wb:answers>\n|\n<\/wb:answers>$/g, ""); }
function click(e) { fire(e, "click"); }
function tick(box, on) { box.checked = on; fire(box, "input"); fire(box, "change"); }
function type(note, text) { key(note, text); window.wbFlushReply(); }
function key(trigger, text) {
  var popup = window.wbOpenBoardNote(trigger);
  popup.setValue(text); fire(popup.getTextarea(), "input");
}
`

func mustPopupAsset(t *testing.T) []byte {
	t.Helper()
	data, err := readPageSource(embeddedAsset, "board-popup-composer.js")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestCheckRowsStageAnswersInTheReplyBar runs answers.js and form.js over a
// rendered dashboard board (bulk chips on) holding a policy item, an ack, an
// open check (03), and an assumed check (06), and pins the check staging:
// the box stages ok, the x stages no (clearing the box and opening the
// popup), the two release each other, an assumed check sends a note alone,
// and neither the all-ok box nor the topic bar's bulk buttons tick a check.
// The cases execute under node when it is installed.
func TestCheckRowsStageAnswersInTheReplyBar(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; check staging cases not executed")
	}
	regions, err := RenderRegions(BuildView(checkBoard(t), ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	board, _ := json.Marshal(string(regions.Board))
	answers, err := embeddedAsset("answers.js")
	if err != nil {
		t.Fatal(err)
	}
	form, err := embeddedAsset("form.js")
	if err != nil {
		t.Fatal(err)
	}
	script := "var BOARD = " + string(board) + ";\n" + formPrelude + string(mustPopupAsset(t)) + "(function () {\n" + string(answers) + string(form) + "})();\n" + `
var changes = [];
document.addEventListener("wb:note-change", function (e) { changes.push(e.detail); });
check("inline note editors are retired", document.querySelectorAll("textarea.note, textarea.tnote").length, 0);
var row = byId("item-3"), box = row.querySelector("label.ck > input"), x = row.querySelector("button.no-toggle"), note = row.querySelector("button.note-toggle");
check("nothing staged", reply(), "");
tick(box, true);
check("box stages ok", reply(), "03=ok");
check("a staged row is marked", row.classList.contains("staged"), true);
click(x);
check("x stages no", [reply(), box.checked, x.getAttribute("aria-pressed"), row.hasAttribute("data-no"), window.BoardPopupComposer.shared().isOpen()], ["03=no", false, "true", true, true]);
type(note, "not yet");
check("no with a note", reply(), "03=no^not yet");
var popup = window.BoardPopupComposer.shared();
check("rejection uses the item slot and title", [popup.currentTarget().key, popup.currentTarget().title], ["item:03", "Rejection reason"]);
check("change bubbles with target identity", changes[changes.length - 1], { key: "item:03", topic: row.closest("section.topic").getAttribute("data-topic"), itemId: "03", reason: "input" });
check("active target pill is hidden", row.querySelector(".bpc-pill-slot").children.length, 0);
popup.setVoiceInput(true);
popup.close("close-button");
check("close retains voice and renders a single pill", [window.WsBoardNotes.getVoiceInput("item:03"), row.querySelector(".bpc-pill-slot").children.length], [true, 1]);
click(row.querySelector(".bpc-pending-pill"));
check("pill reopens the same draft", [popup.getValue(), popup.getVoiceInput()], ["not yet", true]);
popup.discard();
check("trash preserves a bare rejection", [reply(), row.hasAttribute("data-no"), window.WsBoardNotes.get("item:03"), row.querySelector(".bpc-pill-slot").children.length], ["03=no", true, null, 0]);
type(note, "not yet");
tick(box, true);
check("the box releases the x", [reply(), x.getAttribute("aria-pressed"), row.hasAttribute("data-no")], ["03=ok^not yet", "false", false]);
click(x); click(x);
check("a second x press releases it", [reply(), row.hasAttribute("data-no")], ["03=^not yet", false]);
check("unpress preserves the editor and retitles it", [popup.getValue(), popup.currentTarget().title, row.querySelector(".bpc-pill-slot").getAttribute("data-bpc-kind"), window.WsBoardNotes.get("item:03").kind], ["not yet", "Check note", "check", "check"]);
popup.close();
click(x);
check("closed note changes to rejection metadata", [window.WsBoardNotes.get("item:03").kind, row.querySelector(".bpc-pill-slot").getAttribute("data-bpc-kind")], ["reject", "reject"]);
popup.close();
click(x);
check("unpress with a closed popup preserves plain note", [window.WsBoardNotes.getText("item:03"), window.WsBoardNotes.get("item:03").kind, row.querySelector(".bpc-pill-slot").getAttribute("data-bpc-kind")], ["not yet", "check", "check"]);
type(note, "");
check("nothing left staged", [reply(), row.classList.contains("staged")], ["", false]);
var all = byId("ack-all");
tick(all, true);
check("the all-ok box ticks the ack alone", [reply(), box.checked], ["02=ok", false]);
tick(all, false);
document.querySelectorAll("button[data-tbar-ask]").forEach(click);
check("status buttons preserve answers", [reply(), box.checked], ["", false]);
byId("item-2").classList.add("wb-held");
tick(all, true);
check("the all-ok box skips a held ack", [reply(), box.checked, all.checked, all.indeterminate], ["", false, false, false]);
byId("item-2").classList.remove("wb-held");
tick(all, false);
var as = byId("check-6");
check("the assumed check has a pen and no box", [!!as.querySelector("button.note-toggle"), as.querySelector("label.ck > input")], [true, null]);
click(as.querySelector("button.note-toggle"));
type(as.querySelector("button.note-toggle"), "wait, no");
check("the assumed check sends a note alone in board order", reply(), "06=^wait, no");
var kinds = document.querySelectorAll("button[data-bpc-trigger]").map(function (t) { return t.getAttribute("data-bpc-kind"); });
check("all five note kinds render triggers", ["topic", "policy", "ack", "check", "assumed"].every(function (k) { return kinds.indexOf(k) >= 0; }), true);
type(byId("item-1").querySelector("button.note-toggle"), "policy");
popup.apply();
type(byId("item-2").querySelector("button.note-toggle"), "ack");
popup.close("close-button");
var topicPen = row.closest("section.topic").querySelector("button.tnote-toggle");
type(topicPen, "topic");
popup.apply();
check("reply reads note store in board order", reply().split("\n").slice(0, 3), ["06=^wait, no", "01=^policy", "02=^ack"]);
check("topic notes reach the reply", reply().indexOf("]^topic") >= 0, true);
check("answered checks carry no answer control", [byId("item-4").getAttribute("data-id"), byId("item-5").getAttribute("data-id")], [null, null]);
process.stdout.write(bad.join("\n"));`
	out, err := nodeScript(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("check staging cases failed:\n%s", s)
	}
}

// TestCheckRowsAckAllCountsOnlyUnheldAcks runs answers.js and form.js over a
// board holding one held and one unheld ack and pins the #ack-all master: it
// tracks the unheld ack alone (checked, not indeterminate, once that ack is
// ticked) and ticks only the unheld ack, never the held one. The cases
// execute under node when it is installed.
func TestCheckRowsAckAllCountsOnlyUnheldAcks(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; ack-all cases not executed")
	}
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:add class="announced"><wb:title>held</wb:title></wb:add><wb:add class="technical"><wb:title>open</wb:title></wb:add></wb:topic>`)
	regions, err := RenderRegions(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	board, _ := json.Marshal(string(regions.Board))
	answers, err := embeddedAsset("answers.js")
	if err != nil {
		t.Fatal(err)
	}
	form, err := embeddedAsset("form.js")
	if err != nil {
		t.Fatal(err)
	}
	script := "var BOARD = " + string(board) + ";\n" + formPrelude + string(mustPopupAsset(t)) + "(function () {\n" + string(answers) + string(form) + "})();\n" + `
var all = byId("ack-all"), held = byId("item-1"), open = byId("item-2");
var hb = held.querySelector("label.ack > input"), ob = open.querySelector("label.ack > input");
held.classList.add("wb-held");
check("fixture has the master and both acks", [!!all, !!hb, !!ob], [true, true, true]);
tick(ob, true);
check("ticking the only unheld ack checks the master", [all.checked, all.indeterminate], [true, false]);
tick(ob, false);
check("unticking it clears the master", [all.checked, all.indeterminate], [false, false]);
tick(all, true);
check("the master ticks only the unheld ack", [hb.checked, ob.checked, reply()], [false, true, ob.getAttribute("data-id") + "=ok"]);
check("the master stays whole", [all.checked, all.indeterminate], [true, false]);
process.stdout.write(bad.join("\n"));`
	out, err := nodeScript(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("ack-all cases failed:\n%s", s)
	}
}

// TestFullPageOmitsCheckHideToggleUnderNode runs answers.js and form.js over
// the check board. Completed checks stay plain history rows, the open check is
// stacked after history, and the assumed check keeps its correction control.
func TestFullPageOmitsCheckHideToggleUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; check hide toggle cases not executed")
	}
	regions, err := RenderRegions(BuildView(checkBoard(t), ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	board, _ := json.Marshal(string(regions.Board))
	answers, err := embeddedAsset("answers.js")
	if err != nil {
		t.Fatal(err)
	}
	form, err := embeddedAsset("form.js")
	if err != nil {
		t.Fatal(err)
	}
	cases := func(body string) string {
		return "var BOARD = " + string(board) + ";\nvar BODY_CLASS = \"full\";\n" + formPrelude + string(mustPopupAsset(t)) + `
function run() {
` + string(answers) + string(form) + `
}
function pressed() { return document.querySelectorAll("button.ckhide").map(function (b) { return b.getAttribute("aria-pressed"); }); }
function ids(sel) { return document.querySelectorAll(sel).map(function (e) { return e.attrs.id; }); }
` + body + `
process.stdout.write(bad.join("\n"));`
	}
	// The full page has no pill and no hide button: its open check is the
	// card stacked after the history, its answered checks plain history rows.
	full := cases(`
run();
check("no hide button on the full page", pressed(), []);
check("completed checks render no live check rows", ids(".topic .checks .ckrow:not([data-id])"), []);
check("completed checks are history rows", ids(".timeline-ask .wb-hitem.check:not(.void)").filter(function (id) { return id; }), ["item-4", "item-5", "item-6"]);
check("the open check is the stacked card", ids(".wb-asks .checks .ckrow[data-id]"), ["item-3"]);
check("the assumed history check keeps its correction control", ids(".topic .ckrow[data-assumed]"), ["check-6"]);
check("the withdrawn history check stays a void row", ids(".timeline-ask .wb-hitem.check.void"), ["item-7"]);`)
	out, err := nodeScript(node, full).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("full-page check cases failed:\n%s", s)
	}
}

// TestTypingBuildsTheReplyOnceAFrame pins the typing path of form.js: an
// input event (a keystroke) builds the reply in the next frame, once however
// many keystrokes land before it, and re-marks only the edited control's
// topic's check rows; a click or change builds the whole board at once and
// covers a waiting build; and a reader of the reply sees a keystroke typed
// just before it, since the copy button and window.wbFlushReply (the
// dashboard's boardAnswers) flush the waiting build first. The cases execute
// under node when it is installed.
func TestTypingBuildsTheReplyOnceAFrame(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; typing cases not executed")
	}
	st := &State{}
	mustApply(t, st, `<wb:topic name="a"><wb:add class="check"><wb:title>first</wb:title></wb:add></wb:topic>
<wb:topic name="b"><wb:add class="check"><wb:title>second</wb:title></wb:add></wb:topic>`)
	regions, err := RenderRegions(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	board, _ := json.Marshal(string(regions.Board))
	answers, err := embeddedAsset("answers.js")
	if err != nil {
		t.Fatal(err)
	}
	form, err := embeddedAsset("form.js")
	if err != nil {
		t.Fatal(err)
	}
	script := "var BOARD = " + string(board) + ";\n" + formPrelude + string(mustPopupAsset(t)) + "(function () {\n" + string(answers) + string(form) + "})();\n" + `
var builds = 0, block = window.wbAnswers.block;
window.wbAnswers.block = function (a, b) { builds++; return block(a, b); };
var ra = byId("item-1"), rb = byId("item-2"), na = ra.querySelector("button.note-toggle"), boxA = ra.querySelector("label.ck > input");
var tb = document.querySelector('section.topic[data-topic="b"] button.tnote-toggle');
key(na, "h"); key(na, "hi");
check("a keystroke waits for its frame", [reply(), builds], ["", 0]);
frame();
check("the frame builds once for both keystrokes", [reply(), builds, ra.classList.contains("staged")], ["01=^hi", 1, true]);
// A typed build re-marks the edited topic's rows only: topic b's stale mark
// stays until a whole-board build.
rb.classList.toggle("staged", true);
key(na, "hi!"); frame();
check("a typed build leaves other topics' rows", [reply(), rb.classList.contains("staged")], ["01=^hi!", true]);
tick(boxA, true);
check("a change builds the whole board at once", [reply(), rb.classList.contains("staged")], ["01=ok^hi!", false]);
// A change covers a waiting build: the frame then builds nothing more.
key(na, "x"); var n = builds; tick(boxA, false); frame();
check("a change covers the waiting build", [reply(), builds - n], ["01=^x", 1]);
// Readers flush a keystroke typed just before them.
key(tb, "note on b");
click(byId("reply-copy"));
check("the copy button sees the keystroke", reply().indexOf("note on b") >= 0, true);
key(tb, "note on b, more");
check("wbFlushReply is the page's flush", typeof window.wbFlushReply, "function");
window.wbFlushReply();
check("boardAnswers' flush sees the keystroke", reply().indexOf("note on b, more") >= 0, true);
n = builds; frame();
check("a flushed build does not run again", builds, n);
process.stdout.write(bad.join("\n"));`
	out, err := nodeScript(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("typing cases failed:\n%s", s)
	}
}

// TestFormGrowSkipsWscBackingTextarea pins that form.js's grow() skips hidden
// .wsc-backing reply textareas while auto-growing the visible reply output.
func TestFormGrowSkipsWscBackingTextarea(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; form grow cases not executed")
	}
	st := &State{}
	mustApply(t, st, `<wb:topic name="a"><wb:add class="check"><wb:title>first</wb:title></wb:add></wb:topic>
<wb:topic name="b"><wb:add class="check"><wb:title>second</wb:title></wb:add></wb:topic>`)
	regions, err := RenderRegions(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	board, _ := json.Marshal(string(regions.Board))
	answers, err := embeddedAsset("answers.js")
	if err != nil {
		t.Fatal(err)
	}
	form, err := embeddedAsset("form.js")
	if err != nil {
		t.Fatal(err)
	}
	script := "var BOARD = " + string(board) + ";\n" + formPrelude + string(mustPopupAsset(t)) + "(function () {\n" + string(answers) + string(form) + "})();\n" + `
var replyEl = byId("reply-text"), reads = 0;
Object.defineProperty(replyEl, "scrollHeight", { get: function () { reads++; return 44; } });
var trigger = byId("item-1").querySelector("button.note-toggle");
type(trigger, "hello");
check("reply growth waits for a frame", reads, 0);
frame();
check("reply auto-grows for the answer block", [replyEl.style.height, reads > 0], ["44px", true]);
replyEl.classList.add("wsc-backing"); reads = 0;
type(trigger, "more");
frame();
check("hidden backing reply skips layout reads", reads, 0);
process.stdout.write(bad.join("\n"));`
	out, err := nodeScript(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("form grow cases failed:\n%s", s)
	}
}

// TestPillRedrawsTypingOnceAFrame pins filtered input wiring, deduplication, shared
// read phase. Retained shared callbacks must stop after teardown. Behavioral
// coverage lives in pill-layout.test.cjs and frontend-loaf-phase1.test.js.
func TestPillRedrawsTypingOnceAFrame(t *testing.T) {
	data, err := readPageSource(embeddedAsset, "pill.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	for _, want := range []string{
		`host.addEventListener("input", onAskInput);`,
		`host.removeEventListener("input", onAskInput);`,
		`if (stopped || typed) return;`,
		`var read = function () { typed = 0; if (!stopped) update(); };`,
		`typed = -1; window.wsReadPhase(read);`,
		`stopped = true;`,
		`if (typed > 0) cancelAnimationFrame(typed);`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("pill.js lacks %q", want)
		}
	}
}
