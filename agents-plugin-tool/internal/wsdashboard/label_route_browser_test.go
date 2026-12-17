//go:build browser

package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// labelJSPrelude is a minimal DOM (class selectors, closest, insertBefore,
// removeChild, hidden, listeners) and the page helpers the head's rename
// block calls, recorded: copyText, post (held until the test answers it),
// toast, wsT, swap, and tlRebase.
const labelJSPrelude = `
var railFolders = require(require("node:path").resolve("../../frontend/src/lib/rail-label-folders.ts"));
var railDrag = require(require("node:path").resolve("../../frontend/src/lib/rail-label-drag.ts"));
var window = { WsLabelFolders: { labelViolation: railFolders.labelViolation, labelViolationText: railDrag.labelViolationText } };
var framed = false, parentDoc = null, railRow = null;
function shParentDoc() { return parentDoc; }
var CSS = { escape: function (s) { return s; } };
var railLabelUpdates = [];
function railSetLabel(r, l) { railLabelUpdates.push([r, l]); }
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
function El(tag, cls, attrs) {
  this.tagName = tag.toUpperCase(); this.className = cls || ""; this.attrs = attrs || {}; this.children = []; this.parentNode = null;
  this.hidden = false; this.textContent = ""; this.value = ""; this.on = {}; this.focused = 0;
  var self = this;
  this.classList = { toggle: function (c, on) { var l = self.className.split(" ").filter(function (x) { return x && x !== c; }); if (on) l.push(c); self.className = l.join(" "); } };
}
El.prototype.has = function (c) { return (" " + this.className + " ").indexOf(" " + c + " ") >= 0; };
El.prototype.getAttribute = function (k) { return k in this.attrs ? this.attrs[k] : null; };
El.prototype.setAttribute = function (k, v) { this.attrs[k] = String(v); };
El.prototype.querySelector = function (sel) {
  var c = sel.replace(/\[.*\]$/, "").slice(1), attr = (sel.match(/\[(.*)\]$/) || [])[1];
  for (var i = 0; i < this.children.length; i++) {
    var k = this.children[i];
    if (k.has(c) && (!attr || k.getAttribute(attr) !== null)) return k;
    var deep = k.querySelector(sel); if (deep) return deep;
  }
  return null;
};
El.prototype.closest = function (sel) { for (var n = this; n; n = n.parentNode) if (n.has && n.has(sel.slice(1))) return n; return null; };
El.prototype.contains = function (n) { for (; n; n = n.parentNode) if (n === this) return true; return false; };
El.prototype.appendChild = function (c) { return this.insertBefore(c, null); };
El.prototype.insertBefore = function (c, ref) { var i = ref ? this.children.indexOf(ref) : -1; if (i < 0) this.children.push(c); else this.children.splice(i, 0, c); c.parentNode = this; return c; };
// Removing the focused element fires its blur first, as a browser does,
// while it is still in place; a second removal of it throws.
El.prototype.removeChild = function (c) {
  var i = this.children.indexOf(c);
  if (i < 0) throw new Error("removeChild: not a child");
  if (c.hasFocus) { c.hasFocus = false; c.fire("blur"); i = this.children.indexOf(c); if (i < 0) throw new Error("removeChild: not a child"); }
  this.children.splice(i, 1); c.parentNode = null; return c;
};
Object.defineProperty(El.prototype, "isConnected", { get: function () { for (var n = this; n; n = n.parentNode) if (n === H) return true; return false; } });
El.prototype.addEventListener = function (t, fn) { (this.on[t] = this.on[t] || []).push(fn); };
El.prototype.fire = function (t, e) { e = e || {}; e.type = t; e.preventDefault = function () { e.prevented = true; }; e.stopPropagation = function () {}; (this.on[t] || []).slice().forEach(function (fn) { fn(e); }); return e; };
El.prototype.focus = function () { this.focused++; this.hasFocus = true; };
El.prototype.select = function () {};
var doc = {
  createElement: function (t) { return new El(t); },
  querySelector: function (sel) { return sel.indexOf('#rail .rs[data-rid="') === 0 ? railRow : null; }
};
var root = new El("html", "", { "data-rid": "sess" });
var H = new El("span", "r-head");
var sn = H.appendChild(new El("span", "meta sname", { "data-label": "", "data-max": "64", "data-title": "sess - Werkschaft (alpha)" }));
var nm = sn.appendChild(new El("button", "snm", { "data-copy": '<mailbox id="id:sess" dir="/p"/>', "data-mailbox-open": '<mailbox id="id:sess" dir="/p"' }));
nm.textContent = "sess";
var pen = sn.appendChild(new El("button", "sren", { "aria-label": "Rename" }));
var penIcon = pen.appendChild(new El("svg", "i"));
function region(name) { return name === "head" ? H : null; }
var copied = [], posts = [], toasts = [], swaps = [], titles = [], answer = null;
function copyText(s) { copied.push(s); }
function post(route, body, done) { posts.push([route, body]); answer = done; }
function toast(t) { toasts.push(t); }
function wsT(k) {
  var args = Array.prototype.slice.call(arguments, 1);
  return args.length ? k + ":" + args.join(",") : k;
}
function swap(name, hash) { swaps.push([name, hash]); }
function tlRebase(b) { titles.push(b); }
var headHeld = null;
function inp() { return sn.querySelector(".sinp"); }
function key(k) { return inp().fire("keydown", { key: k }); }
`

const labelJSCases = `
// The name copies the mailbox address the server built.
labelClick(nm);
check("a click on the name copies the address", copied, ['<mailbox id="id:sess" dir="/p"/>']);
check("and opens no input", inp(), null);

// The pencil (or its icon) opens the input in place of the name.
labelClick(penIcon);
var i1 = inp();
check("the pencil opens the input", [!!i1, labelEditing(), nm.hidden, pen.hidden], [true, true, true, true]);
check("the input's value, placeholder, no maxLength truncation, and name", [i1.value, i1.placeholder, i1.maxLength, i1.getAttribute("autocomplete"), i1.spellcheck, i1.getAttribute("aria-label"), i1.focused > 0, labelHead(sn).max], ["", "sess", undefined, "off", false, "Rename", true, 64]);
check("it stands where the name was", sn.children.indexOf(i1), 0);
labelClick(penIcon);
check("a second click opens no second input", sn.children.filter(function (c) { return c.has("sinp"); }).length, 1);

// Enter saves the trimmed value; a blur while it saves does not cancel.
i1.value = "  Build bot  ";
check("Enter is taken", key("Enter").prevented, true);
check("Enter posts the trimmed label", posts, [["label", { label: "Build bot" }]]);
i1.fire("blur");
check("a blur while saving keeps the input", inp() === i1, true);
key("Enter");
check("a second Enter while saving posts nothing", posts.length, 1);
answer(true, { label: "Build bot" });
check("saved: the name shows the label", [nm.textContent, sn.getAttribute("data-label"), inp(), nm.hidden, pen.hidden, labelEditing()], ["Build bot", "Build bot", null, false, false, false]);
check("saved: the name takes the label's body face", nm.has("lbl"), true);
check("saved: the name copies the address naming the label", nm.getAttribute("data-copy"), '<mailbox id="id:sess" dir="/p">Build bot</mailbox>');

// Escape cancels: nothing posted, the name kept.
labelClick(pen);
check("the input opens on the current label", inp().value, "Build bot");
inp().value = "something else";
check("Escape is taken", key("Escape").prevented, true);
check("Escape cancels", [posts.length, inp(), nm.textContent], [1, null, "Build bot"]);

// Leaving the input cancels as well.
labelClick(pen);
inp().value = "typed";
inp().hasFocus = false;
inp().fire("blur");
check("a blur cancels", [posts.length, inp(), nm.textContent], [1, null, "Build bot"]);

// An unchanged value closes without a post.
labelClick(pen);
key("Enter");
check("an unchanged label posts nothing", [posts.length, inp()], [1, null]);

// A refusal toasts why and keeps the input open.
labelClick(pen);
inp().value = "refused";
key("Enter");
answer(false, "a label holds at most 64 characters");
check("a refusal toasts", toasts, ["js.label.fail:a label holds at most 64 characters"]);
check("and keeps the input", [!!inp(), inp().value, nm.textContent], [true, "refused", "Build bot"]);
key("Escape");

// An empty value resets to the reply-id.
labelClick(pen);
inp().value = "   ";
key("Enter");
check("empty posts an empty label", posts[posts.length - 1], ["label", { label: "" }]);
answer(true, { label: "" });
check("reset: the name shows the reply-id", [nm.textContent, sn.getAttribute("data-label"), inp()], ["sess", "", null]);
check("reset: the reply-id keeps the mono face", nm.has("lbl"), false);
check("reset: the name copies the bare address", nm.getAttribute("data-copy"), '<mailbox id="id:sess" dir="/p"/>');

labelClick(pen);
inp().value = 'a" & <b>';
key("Enter");
check("double quotes are refused without a post", [posts.length, !!inp(), inp().value, inp().getAttribute("aria-invalid"), toasts[toasts.length - 1]], [3, true, 'a" & <b>', "true", "js.session.label.no_double_quotes"]);
inp().value = 'a & <b>';
key("Enter");
answer(true, { label: 'a & <b>' });
check("saved: label body is escaped", nm.getAttribute("data-copy"), '<mailbox id="id:sess" dir="/p">a &amp; &lt;b&gt;</mailbox>');

// A head swap held while the input was open lands when it closes.
labelClick(pen);
headHeld = { hash: "h2", html: "<b>new head</b>" };
key("Escape");
check("the held head swap lands on close", [swaps, headHeld], [[["head", "h2"]], null]);

// IME composition defers Enter, live validation, and blur until compositionend.
labelClick(pen);
inp().fire("keydown", { key: "Enter", isComposing: true });
inp().fire("keydown", { key: "Enter", keyCode: 229 });
check("an IME Enter neither saves nor closes", [posts.length, !!inp()], [4, true]);
toasts = [];
inp().fire("compositionstart");
inp().value = 'bad"ime';
inp().fire("input");
check("input during IME composition does not validate or toast", [toasts.length, inp().getAttribute("aria-invalid")], [0, null]);
inp().hasFocus = false;
inp().fire("blur");
check("blur during IME composition keeps the input open", !!inp(), true);
var focusBeforeEnd = inp().focused;
inp().fire("compositionend");
check("compositionend validates and restores focus", [toasts, inp().getAttribute("aria-invalid"), inp().focused > focusBeforeEnd, !!inp()], [["js.session.label.no_double_quotes"], "true", true, true]);
key("Escape");

// labelClean trims plain names only, leaving slash paths, control characters,
// and long Unicode strings intact for strict TS validation without truncation.
check("labelClean trims plain labels", labelClean("  x  "), "x");
check("labelClean keeps slash path whitespace verbatim for validation", labelClean("  a/b  "), "  a/b  ");
check("labelClean keeps control characters for validation", labelClean("a\nb\tc\u2028d"), "a\nb\tc\u2028d");
var over65 = "\ud83d\ude00".repeat(65);
check("labelClean never truncates long Unicode labels", labelClean(over65), over65);

// 64 vs 65 Unicode code points: refused without truncation at 65, accepted at 64.
var ok64 = "\ud83d\ude00".repeat(64);
labelClick(pen);
toasts = [];
inp().value = over65;
inp().fire("input");
check("65 Unicode code points refused on input without truncating", [posts.length, !!inp(), inp().value, inp().getAttribute("aria-invalid"), toasts], [4, true, over65, "true", ["js.label.too-long:65,64"]]);
key("Enter");
check("65 Unicode code points refused on Enter without posting", [posts.length, !!inp(), inp().value, toasts[toasts.length - 1]], [4, true, over65, "js.label.too-long:65,64"]);
toasts = [];
inp().value = ok64;
inp().fire("input");
check("64 Unicode code points clears error on input", [toasts, inp().getAttribute("aria-invalid")], [[], "false"]);
key("Enter");
check("64 Unicode code points posts verbatim", posts[posts.length - 1], ["label", { label: ok64 }]);
answer(true, { label: ok64 });
check("64 Unicode code points saves", [nm.textContent, sn.getAttribute("data-label"), inp()], [ok64, ok64, null]);

// Empty/padded slash segments and control characters are refused; valid slash saves verbatim.
labelClick(pen);
["/a", "a/", "a//b"].forEach(function (badSlash) {
  toasts = [];
  inp().value = badSlash;
  key("Enter");
  check("empty slash segment refused (" + badSlash + ")", [posts.length, !!inp(), inp().value, inp().getAttribute("aria-invalid"), toasts], [5, true, badSlash, "true", ["js.label.empty-segment"]]);
});
[" a/b", "a/b ", "a/ b", "a /b"].forEach(function (padSlash) {
  toasts = [];
  inp().value = padSlash;
  key("Enter");
  check("padded slash segment refused (" + padSlash + ")", [posts.length, !!inp(), inp().value, inp().getAttribute("aria-invalid"), toasts], [5, true, padSlash, "true", ["js.label.padded-segment"]]);
});
toasts = [];
inp().value = "a\nb\tc\u2028d";
key("Enter");
check("control characters refused without silent normalization", [posts.length, !!inp(), inp().value, inp().getAttribute("aria-invalid"), toasts], [5, true, "a\nb\tc\u2028d", "true", ["js.label.malformed"]]);
toasts = [];
inp().value = "team/sub";
key("Enter");
check("valid slash label posts verbatim", posts[posts.length - 1], ["label", { label: "team/sub" }]);
answer(true, { label: "team/sub" });
check("valid slash label saves", [nm.textContent, sn.getAttribute("data-label"), inp()], ["team/sub", "team/sub", null]);

// Child sessions refuse new slashes while leaving an unchanged legacy slash as a no-op.
var kidsBox = new El("div", "rkids");
railRow = kidsBox.appendChild(new El("div", "rs", { "data-rid": "sess" }));
labelShow(sn, "legacy/slash");
labelClick(pen);
toasts = [];
key("Enter");
check("unchanged legacy child slash is a no-op", [posts.length, toasts, inp()], [6, [], null]);
labelClick(pen);
toasts = [];
inp().value = "new/slash";
key("Enter");
check("child slash is refused without posting", [posts.length, !!inp(), inp().value, inp().getAttribute("aria-invalid"), toasts], [6, true, "new/slash", "true", ["js.label.child-slash"]]);
toasts = [];
inp().value = "child-ok";
key("Enter");
answer(true, { label: "child-ok" });
check("child plain rename updates unframed railSetLabel", [nm.textContent, railLabelUpdates.length, railLabelUpdates[0][0] === railRow, railLabelUpdates[0][1]], ["child-ok", 1, true, "child-ok"]);
railRow = null;

// Framed head rename resolves WsLabelFolders.labelViolation and WsRail.setLabel via host.defaultView.
var parentKids = new El("div", "rkids");
var parentRow = parentKids.appendChild(new El("div", "rs", { "data-rid": "sess" }));
var parentSaved = [], parentCheckCalls = [];
var origChildViolation = window.WsLabelFolders.labelViolation;
window.WsLabelFolders.labelViolation = function () { throw new Error("framed head must use parent defaultView"); };
parentDoc = {
  querySelector: function (sel) { return sel === '#rail .rs[data-rid="sess"]' ? parentRow : null; },
  defaultView: {
    WsLabelFolders: { labelViolation: function (v, child, max) { parentCheckCalls.push([v, child, max]); return origChildViolation(v, child, max); }, labelViolationText: railDrag.labelViolationText },
    WsRail: { setLabel: function (r, l) { parentSaved.push([r, l]); } }
  }
};
framed = true;
labelShow(sn, "legacy/framed");
labelClick(pen);
toasts = [];
inp().value = "bad/framed";
key("Enter");
check("framed child slash uses parent defaultView validator", [posts.length, parentCheckCalls, toasts], [7, [["bad/framed", true, 64]], ["js.label.child-slash"]]);
toasts = [];
inp().value = "framed-ok";
key("Enter");
answer(true, { label: "framed-ok" });
check("framed save updates parent defaultView WsRail.setLabel", [nm.textContent, parentSaved.length, parentSaved[0][0] === parentRow, parentSaved[0][1]], ["framed-ok", 1, true, "framed-ok"]);
parentDoc.defaultView.WsLabelFolders = undefined;
labelClick(pen);
toasts = [];
inp().value = "waiting";
key("Enter");
check("missing parent bridge refuses with loading retry", [posts.length, !!inp(), inp().getAttribute("aria-invalid"), toasts], [8, true, "true", ["js.rail.layout.retry"]]);
key("Escape");
framed = false;
window.WsLabelFolders.labelViolation = origChildViolation;

// A head swap retitles the tab from the head's name.
labelSwapped();
check("the tab title follows the head", titles, ["sess - Werkschaft (alpha)"]);
process.stdout.write(bad.join("\n"));
`

// TestHeadRenameScript pins the head's rename (dashboard.js labelClick,
// labelStart, labelKey, labelSave, labelEnd): the name copies the mailbox
// tag, which a save or reset completes from the server's opening attributes;
// the pencil opens a one-line input; Enter saves the trimmed value
// through the label route, Escape and a blur cancel, an empty value resets
// to the reply-id, the name carries lbl (the label's body face) exactly
// while it shows a label, a refusal keeps the input open, and a head swap held
// while it was open lands when it closes. The cases execute under node when
// it is installed.
func TestHeadRenameScript(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js := mustAsset(t, "dashboard.js")
	var src string
	for _, name := range []string{"labelEditing", "labelClean", "labelClick", "labelHead", "labelShow", "labelCopy", "labelStart", "labelKey", "labelSave", "labelEnd", "labelSwapped"} {
		f := regexp.MustCompile(`(?s)\n  function ` + name + `\(.*?\n  \}\n`).FindString(js)
		if f == "" {
			t.Fatalf("dashboard.js holds no %s", name)
		}
		src += f
	}
	for _, hook := range []string{
		`if (labelEditing()) { headHeld = { hash: hash, html: html }; return; }`,
		`if (name === "head") labelSwapped();`,
	} {
		if !strings.Contains(js, hook) {
			t.Errorf("dashboard.js swap lacks %q", hook)
		}
	}
	runNode(t, "head rename", labelJSPrelude+src+labelJSCases)
}
