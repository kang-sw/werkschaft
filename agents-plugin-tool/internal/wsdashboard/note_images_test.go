//go:build browser

package wsdashboard

import (
	"regexp"
	"testing"
)

// noteImagesDOM is a minimal DOM for dashboard.js's composer images section
// with keyed off-DOM notes and one popup text field. Store writes and popup
// input run the same chip/marker/image synchronization as wb:note-change.
const noteImagesDOM = `
var window = { WsTextFile: require(require("node:path").resolve("../../frontend/src/textfile.ts")) };
eval(require(require("node:path").resolve("testdata/asset-source.cjs")).readAssetSource("wswhiteboard", "board-popup-composer.js"));
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
function El(tag, cls) {
  this.tag = tag; this.className = cls || ""; this.children = []; this.attrs = {}; this.parentNode = null; this.hidden = false; this.value = ""; this.style = {}; this.title = ""; this._text = "";
  var self = this;
  this.classList = { contains: function (c) { return self.className.split(" ").indexOf(c) >= 0; } };
}
El.prototype.setAttribute = function (k, v) { this.attrs[k] = String(v); };
El.prototype.getAttribute = function (k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; };
El.prototype.appendChild = function (c) { c.parentNode = this; this.children.push(c); return c; };
El.prototype.insertBefore = function (c, ref) { var i = ref ? this.children.indexOf(ref) : -1; c.parentNode = this; if (i < 0) this.children.push(c); else this.children.splice(i, 0, c); return c; };
El.prototype.removeChild = function (c) { this.children = this.children.filter(function (x) { return x !== c; }); c.parentNode = null; };
Object.defineProperty(El.prototype, "nextSibling", { get: function () { var p = this.parentNode; return p ? p.children[p.children.indexOf(this) + 1] || null : null; } });
Object.defineProperty(El.prototype, "textContent", {
  get: function () { return this.children.length ? this.children.map(function (c) { return c.textContent; }).join("") : this._text; },
  set: function (v) { this.children = []; this._text = String(v); }
});
El.prototype.setSelectionRange = function (a, b) { this.selectionStart = a; this.selectionEnd = b; };
El.prototype.setRangeText = function (s, a, b) { this.value = this.value.slice(0, a) + s + this.value.slice(b); this.selectionStart = this.selectionEnd = a + s.length; };
El.prototype.focus = function () { if (!this.hidden) document.activeElement = this; };
El.prototype.addEventListener = function () {};
El.prototype.dispatchEvent = function (e) {
  if (this === ctext) syncMarkers();
  else {
    if (this === popupField && popupKey) window.WsBoardNotes.set(popupKey, { note: this.value });
    boardInput();
  }
};
function Event(type) { this.type = type; }
function walk(n, fn) { n.children.forEach(function (c) { fn(c); walk(c, fn); }); }
var document = { activeElement: null, createElement: function (tag) { return new El(tag); }, execCommand: function () { return false; } }, doc = document;
// The real marker codecs share modules with DOM listeners and rail hover.
// Match capsules.test.cjs's inert observer; this fixture never fires hover.
document.body = new El("body");
document.addEventListener = window.addEventListener = window.removeEventListener = function () {};
window.MutationObserver = function () {};
window.MutationObserver.prototype.observe = window.MutationObserver.prototype.disconnect = function () {};
eval(require(require("node:path").resolve("testdata/asset-source.cjs")).readAssetSource("wsdashboard", "rail.js"));
var WsRail = window.WsRail;
eval(require(require("node:path").resolve("testdata/asset-source.cjs")).readAssetSource("wsdashboard", "capsules.js"));
var URL = { createObjectURL: function (f) { return "blob:" + f.name; }, revokeObjectURL: function () {} };
function FileReader() {}
FileReader.prototype.readAsDataURL = function (f) { this.result = "data:" + f.type + ";base64,QUJD"; this.onload(); };
function file(name) { return { name: name, type: "image/png", size: 3 }; }
function wsT(k, a) { return a === undefined ? k : k + ":" + a; }
var warns = [];
function noteWarn(t) { warns.push(t); }
var rid = "s1";
function inlineEditor() { return null; }
function inlineRows(kind) { var edit = inlineEditor(); return edit ? edit.ordered().filter(function (r) { return r.kind === kind; }) : []; }

var ctext = new El("textarea"), cimgs = new El("div", "cimgs"), board = new El("div");
ctext.selectionStart = ctext.selectionEnd = 0;
var card = new El("div", "card policy"), cbody = new El("div", "cbody");
card.setAttribute("data-id", "3"); card.appendChild(cbody);
var topic = new El("section", "topic"); topic.setAttribute("data-topic", "plan");
board.appendChild(topic); board.appendChild(card);
function $(id) { return id === "cimgs" ? cimgs : null; }
function boardQ() { return []; }
function inBoard(n) { for (; n; n = n.parentNode) if (n === board) return true; return false; }
var chips = {}, chipOrder = [];
function chipList() { return chipOrder.map(function (id) { return chips[id]; }); }
function putChip(c) { if (!chips[c.id]) chipOrder.push(c.id); chips[c.id] = c; }
function dropChip(id) { delete chips[id]; chipOrder = chipOrder.filter(function (x) { return x !== id; }); }
function boardItem(id) { var f = null; walk(board, function (c) { if (c.getAttribute("data-id") === id) f = c; }); return f; }
function syncChips() {
  walk(board, function (c) {
    var id = c.getAttribute("data-id"); if (!id) return;
    var note = window.WsBoardNotes.getText("item:" + id).trim();
    if (note) putChip({ id: id, answer: "", note: note });
    else if (chips[id] && !chips[id].answer) dropChip(id);
  });
}
function renderChips() {}
function boardInput() { syncChips(); syncMarkers(); followImgs(); }
function setItem(id, c) {
  if (!boardItem(id)) return;
  window.WsBoardNotes.set("item:" + id, { note: c && c.note || "" }); boardInput();
}
function restoreTopics(list) {
  var stray = [];
  list.forEach(function (tn) {
    if (tn.topic !== "plan") { stray.push("[" + tn.topic + "] " + tn.note); return; }
    window.WsBoardNotes.set("topic:" + tn.topic, { note: tn.note }); boardInput();
  });
  return stray;
}
var cmdSel = null, bmentions = [], closeRequests = [], stagedActions = [], wpicks = [], wconsoles = [], voiceInput = false;
var bselections = [], mpend = null, mnote = null, mimgs = null;
var popupField = new El("textarea", "bpc-input"), popupImages = new El("div", "bpc-imgs"), popupEl = new El("div", "bpc-pop"), popupKey = "";
var boardPopup = {
  syncContent: function () {},
  isOpen: function () { return !!popupKey; },
  currentTarget: function () { return { key: popupKey }; },
  getValue: function () { return popupField.value; },
  getTextarea: function () { return popupField; },
  getElement: function () { return popupEl; }
};
function openNote(key) {
  popupKey = key; popupField.value = window.WsBoardNotes.getText(key);
  popupField.selectionStart = popupField.selectionEnd = popupField.value.length;
  mimgs = popupImages; renderImgs(); return popupField;
}
function closeNote() { popupKey = ""; mimgs = null; renderImgs(); }
function text(key) { return window.WsBoardNotes.getText(key); }
function validCloseRequests(list) { return Array.isArray(list) ? list : []; }
function queueDraft() {}
function recomputeVoiceInput() {}
function grow() {} function shiftMentions() {} function clearMentions() {} function setCommand() {}
function validMentions() { return []; }
function validPicks() { return []; } function validConsoles() { return []; }
function attachSrc(n) { return "/a/" + n; }
// rowNums is the image numbers shown in a chip row.
function rowNums(row) { return row ? row.children.map(function (c) { return c.children[1].textContent; }) : null; }
`

// TestBoardNoteImages covers the shared image sequence, popup ownership,
// closed-note visibility, marker deletion/undo, board replacement, and held
// message restoration against the real keyed note store.
func TestBoardNoteImages(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	section := regexp.MustCompile(`(?s)\n  // --- composer images -.*?\n  // --- composer file mentions`).FindString(js)
	if section == "" {
		t.Fatal("dashboard.js holds no composer images section before the file mentions one")
	}
	restore := composerFunc(t, js, "restoreHeld") + composerFunc(t, js, "restoreHeldNow")
	runNode(t, "board note images", selectionCodecSource(t)+noteImagesDOM+section+restore+`
// One sequence spans main text, item notes, and topic notes.
ctext.value = "see "; ctext.selectionStart = ctext.selectionEnd = 4;
addFiles([file("a.png")]);
var field = openNote("item:3"); field.value = "why"; field.selectionStart = field.selectionEnd = 3;
addFiles([file("b.png"), file("c.png")], field);
check("open note chips", [rowNums(cimgs), rowNums(popupImages)], [["#1"], ["#2", "#3"]]);
check("popup image controls index the shared list", popupImages.children.map(function (c) { return c.children[2].getAttribute("data-unimg"); }), ["1", "2"]);
closeNote();
field = openNote("topic:plan"); addFiles([file("d.png")], field);
check("one sequence and keyed notes", [ctext.value, text("item:3"), text("topic:plan"), imgs.map(function (p) { return [p.n,p.name,p.data !== null]; })],
 ["see [Image #1] ", "why [Image #2] [Image #3] ", "[Image #4] ", [[1,"a.png",true],[2,"b.png",true],[3,"c.png",true],[4,"d.png",true]]]);
check("closed notes stay visible and removable", [rowNums(cimgs),rowNums(popupImages)], [["#1","#2","#3"],["#4"]]);
closeNote(); ctext.value = "see [Image #1] now"; ctext.dispatchEvent(new Event("input"));
check("composer edit keeps note images", imgs.map(function (p) { return p.n; }), [1,2,3,4]);

field = openNote("item:3");
field.value = "why [Image #2] "; field.dispatchEvent(new Event("input"));
check("deleted marker drops image", [imgs.map(function (p) { return p.n; }),rowNums(popupImages)], [[1,2,4],["#2"]]);
field.value = "why [Image #2] [Image #3] "; field.dispatchEvent(new Event("input"));
check("undo restores image", [imgs.map(function (p) { return p.n; }),rowNums(popupImages)], [[1,2,3,4],["#2","#3"]]);
addFiles([file("e.png")]); check("next number follows all notes", imgs.map(function (p) { return p.n; }), [1,2,3,4,5]);
unattach(imgs[4]); unattach(imgs[2]);
check("remove strips active popup and persisted marker", [field.value,text("item:3"),imgs.map(function (p) { return p.n; })], ["why [Image #2] ","why [Image #2] ",[1,2,4]]);
closeNote(); document.activeElement = ctext; unattach(imgs[2]);
check("remove closed note leaves focus intact", [text("topic:plan"),document.activeElement === ctext,rowNums(cimgs)], ["",true,["#1","#2"]]);

// Replacing board nodes leaves keyed drafts and image homes intact.
board.removeChild(card); card = new El("div","card policy"); card.setAttribute("data-id","3"); board.appendChild(card);
syncMarkers(); renderImgs();
check("board morph preserves closed note images", [text("item:3"),rowNums(cimgs)], ["why [Image #2] ",["#1","#2"]]);
board.removeChild(card); unattach(imgs[1]);
check("stray chip and stored note lose removed marker", [chips["3"].note,text("item:3"),imgs.map(function (p) { return p.n; })], ["why","why ",[1]]);
board.appendChild(card);

imgs = []; imgTrash = {}; imgSeq = 0; chips = {}; chipOrder = []; window.WsBoardNotes.clear();
var card5 = new El("div","arow"); card5.setAttribute("data-id","5"); board.appendChild(card5);
imgs.push({name:"x.png",url:"u1",data:"QQ",ref:"",n:1},{name:"y.png",url:"u2",data:"QQ",ref:"",n:2});
ctext.value = "draft [Image #1]";
window.WsBoardNotes.set("item:3",{note:"mine [Image #2]"}); syncChips();
restoreHeld([{text:"held [Image #1]",images:["h1.png","h2.png","h3.png"],nums:[1,2,3],
 chips:[{id:"5",answer:"",note:"see [Image #2]"}],topics:[{topic:"plan",note:"look [Image #3]"}]}]);
check("restore renumbers all notes once", [ctext.value,text("item:5"),text("topic:plan")], ["held [Image #3]\n\ndraft [Image #1]","see [Image #4]","look [Image #5]"]);
check("restored image refs", imgs.map(function (p) { return [p.n,p.ref]; }), [[1,""],[2,""],[3,"h1.png"],[4,"h2.png"],[5,"h3.png"]]);
check("restored closed-note images visible", rowNums(cimgs), ["#1","#2","#3","#4","#5"]);
openNote("item:5"); check("restored note reopens its images", rowNums(popupImages), ["#4"]); closeNote();
check("next number follows restore", imgSeq, 5);
window.WsBoardNotes.set("topic:plan",{note:"keep"}); window.WsBoardNotes.set("item:5",{note:"newer"}); boardInput();
check("rewritten notes drop their images", imgs.map(function (p) { return p.n; }), [1,2,3]);
restoreHeld([{text:"",images:["h9.png"],nums:[1],chips:[{id:"5",answer:"",note:"old [Image #1]"}]}]);
check("replaced note's image gets composer marker", [ctext.value,text("item:5"),imgs.map(function (p) { return p.n; })], ["[Image #6]\n\nheld [Image #3]\n\ndraft [Image #1]","newer",[1,2,3,6]]);
// Trash removes only unreferenced board-note images.
window.WsBoardNotes.delete("item:3"); boardInput();
check("discard drops unreferenced image", imgs.map(function (p) { return p.n; }), [1,3,6]);
var rich = "[Image #7] [topic] @file.txt";
var image7 = {name:"rich.png",url:"u7",data:"QQ",ref:"",n:7}; imgs.push(image7);
window.WsBoardNotes.set("item:3", {note:rich,voiceInput:true,
  capsules:[{start:rich.indexOf("[topic]"),end:rich.indexOf("[topic]")+7,kind:"topic",id:"topic",label:"topic"}],
  mentions:[{start:rich.indexOf("@file.txt"),end:rich.length,text:"@file.txt"}]});
syncChips(); unattach(image7);
var richEntry = window.WsBoardNotes.get("item:3");
check("closed-note image removal preserves shifted references and voice",
 [richEntry.text,richEntry.capsules.map(function (r) { return [r.start,r.end,r.id]; }),richEntry.mentions,richEntry.voiceInput],
 ["[topic] @file.txt",[[0,7,"topic"]],[{start:8,end:17,text:"@file.txt"}],true]);

process.stdout.write(bad.join("\n"));
`)
}

// TestRestoreHeldKeepsTheNewestSendsAnswer: an interrupt answers its held
// messages in queue order, a promoted older send first; when two of them
// answer one board item, the restore keeps the newest send's answer (by
// sentAt), a later message winning a tie, while the texts keep queue order.
func TestRestoreHeldKeepsTheNewestSendsAnswer(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	section := regexp.MustCompile(`(?s)\n  // --- composer images -.*?\n  // --- composer file mentions`).FindString(js)
	if section == "" {
		t.Fatal("dashboard.js holds no composer images section before the file mentions one")
	}
	restore := composerFunc(t, js, "restoreHeld") + composerFunc(t, js, "restoreHeldNow")
	runNode(t, "restore keeps the newest answer", selectionCodecSource(t)+noteImagesDOM+section+restore+`
restoreHeld([
  { text: "promoted", sentAt: 100, chips: [{ id: "7", answer: "a" }, { id: "8", answer: "x" }] },
  { text: "newer", sentAt: 200, chips: [{ id: "7", answer: "b" }] },
  { text: "tie", sentAt: 200, chips: [{ id: "8", answer: "y" }] },
  { text: "oldest", sentAt: 50, chips: [{ id: "8", answer: "z" }] }
]);
check("texts in queue order", ctext.value, "promoted\n\nnewer\n\ntie\n\noldest");
check("newest answers", [chips["7"].answer, chips["8"].answer], ["b", "y"]);
process.stdout.write(bad.join("\n"));
`)
}
