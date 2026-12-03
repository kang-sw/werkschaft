package wsdashboard

import "testing"

// The mention popover tags its selection live once the memo has text.
func TestSelectionAutoTagFollowsMemoInput(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runSelectionRuntime(t, "selection auto tag", `
function typeMemo(v){ mnote.value = v; mnote.dispatchEvent(new Event("input")); }
var src = function(){ return {ms:[{topic:"plan",entry:"e7",text:"picked"}],x:1,y:1}; };
placeMention(src());
check("opening the popover tags nothing", [bselections.length,cchips.children.length,mbtn.hidden], [0,0,false]);
typeMemo("   ");
check("blank memo tags nothing", bselections.length, 0);
typeMemo("memo");
check("first memo text tags once", [bselections.length,bselections[0].comment,cchips.children.length,!!mpend.auto,mbtn.hidden,mbtn.querySelector("[data-wbmention]").hidden], [1,"memo",1,true,false,false]);
var chip = cchips.children[0], key = bselections[0].key;
typeMemo("memo two");
check("later edits update the same bundle and chip", [bselections.length,bselections[0].key,bselections[0].comment,cchips.children.length,cchips.children[0]===chip,chip.querySelector(".selection-note").title], [1,key,"memo two",1,true,"memo two"]);
typeMemo("");
check("clearing an automatic bundle removes it and closes", [bselections.length,cchips.children.length,mpend,mbtn.hidden], [0,0,null,true]);

placeMention(src()); typeMemo("again");
mbtn.dispatchEvent(new Event("keydown",{key:"Escape"}));
check("Escape removes an automatic bundle and closes", [bselections.length,cchips.children.length,mpend,mbtn.hidden], [0,0,null,true]);

placeMention(src()); typeMemo("outside");
var board = element("p", "board-text"), outside = leaveMention;
var press0 = {target: mbtn};
outside(press0);
check("a press inside the popover keeps it open", [!!mpend, mbtn.hidden], [true, false]);
outside({target: board});
check("a press on non-focusable page text commits the chip and closes", [bselections.length,bselections[0].comment,cchips.children.length,mpend,mbtn.hidden], [1,"outside",1,null,true]);
dropSelection(0);
placeMention(src());
check("a fresh popover opens right after the outside press", [!!mpend,mbtn.hidden], [true,false]);
hideMention();

placeMention(src()); typeMemo("kept");
addMention();
check("the tag button on an automatic bundle commits without a duplicate", [bselections.length,bselections[0].comment,cchips.children.length,mpend,mbtn.hidden], [1,"kept",1,null,true]);
dropSelection(0);

placeMention(src()); addMention();
check("the tag button still tags a memo-less highlight", [bselections.length,bselections[0].comment], [1,""]);

var first = bselections[0];
editSelection(0);
typeMemo("changed"); typeMemo("");
check("editing an existing bundle saves nothing until it is left", [bselections[0]===first,bselections.length,!!mpend.auto,mbtn.querySelector("[data-wbmention]").hidden], [true,1,false,true]);
typeMemo("saved");
mbtn.dispatchEvent(new Event("keydown",{key:"Escape"}));
check("Escape on an existing bundle saves it", [bselections.length,bselections[0].comment,mpend], [1,"saved",null]);

placeMention(src()); mcomposing = true; typeMemo("composing");
check("IME composition tags nothing yet", bselections.length, 1);
mcomposing = false; mbtn.dispatchEvent(new Event("compositionend"));
check("composition end tags the settled memo", [bselections.length,bselections[1].comment], [2,"composing"]);
process.stdout.write(bad.join("\n"));
`)
}

// Session chords: Mod+Shift+Enter anywhere in the session, Mod+Enter in board fields.
func TestSelectionSessionSendChords(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runSelectionRuntime(t, "session send chords", `
var chord = sessionChord;
var steered = 0, plain = 0;
sendAndSteerAll = function(){ steered++; };
sendMessage = function(){ plain++; };
function field(tag, cls, parent, topic){ var el = element(tag, null, parent); el.className = cls; if (topic) el.setAttribute("data-topic", topic); return el; }
var bcol = element("div", "bcol"), convo = element("div", "convo");
var radio = element("input", null, bcol); radio.setAttribute("type", "radio");
var tnote = field("textarea", "tnote", bcol, "plan"), note = field("textarea", "note", bcol);
var messenger = element("div", "companion-messenger"), chat = element("input", null, messenger);
function press(target, props){
  var e = new Event("keydown", Object.assign({key:"Enter",ctrlKey:true}, props));
  e.target = target; chord(e); return e;
}
ctext.value = "hello";

var e = press(radio, {shiftKey:true});
check("Mod+Shift+Enter from a #bcol radio steers", [steered,e.defaultPrevented], [1,true]);
press(tnote, {shiftKey:true, ctrlKey:false, metaKey:true});
press(note, {shiftKey:true});
press(convo, {shiftKey:true});
press(document.body, {shiftKey:true});
check("topic note, answer note, #convo and body steer too", [steered,plain], [5,0]);

placeMention({ms:[{topic:"plan",entry:"e7",text:"picked"}],x:1,y:1});
mnote.value = "live memo"; mnote.dispatchEvent(new Event("input"));
press(mnote.wsc.editor, {shiftKey:true});
check("mention note chord commits the bundle and closes", [steered,bselections.length,bselections[0].comment,mpend], [6,1,"live memo",null]);
dropSelection(0);
placeMention({ms:[{topic:"plan",entry:"e8",text:"unsynced"}],x:1,y:1});
mnote.value = "no input event";
press(mnote, {shiftKey:true});
check("an unsynced memo is committed before the send", [steered,bselections[0].comment,mpend], [7,"no input event",null]);
dropSelection(0);

ctext.value = "";
e = press(radio, {shiftKey:true});
check("nothing sendable is not sent", [steered,e.defaultPrevented], [7,true]);
ctext.value = "hello";
e = press(radio, {shiftKey:true, repeat:true});
check("auto-repeat is swallowed, not sent", [steered,e.defaultPrevented], [7,true]);

press(chat, {shiftKey:true});
press(ctext, {shiftKey:true});
press(ctext.wsc.editor, {shiftKey:true});
e = press(radio, {shiftKey:true, isComposing:true});
press(radio, {shiftKey:true, keyCode:229});
press(radio, {shiftKey:true, altKey:true});
check("messenger, composer, IME and Alt chords are left alone", [steered,e.defaultPrevented], [7,false]);
var modal = element("dialog", "settings"); modal.setAttribute("open", "");
press(radio, {shiftKey:true}); press(tnote, {});
check("an open dialog blocks both chords", [steered,plain], [7,0]);
modal.parentNode.removeChild(modal);
var overlay = element("div", "prompt"); overlay.setAttribute("aria-modal", "true");
press(radio, {shiftKey:true});
check("an aria-modal overlay blocks the chord", steered, 7);
overlay.setAttribute("aria-hidden", "true");
press(tnote, {});
check("an aria-hidden aria-modal element does not block", plain, 1);
overlay.removeAttribute("aria-hidden");
overlay.style.display = "none";
getComputedStyle = function(el){ return {display: el.style.display || "block", visibility: "visible"}; };
press(tnote, {});
check("a CSS-hidden aria-modal element does not block", plain, 2);
overlay.style.display = "block";
press(tnote, {});
check("the same element shown blocks again", plain, 2);
overlay.parentNode.removeChild(overlay);
plain = 0;

placeMention({ms:[{topic:"plan",entry:"e5",text:"edited"}],x:1,y:1});
mnote.value = "to clear"; mnote.dispatchEvent(new Event("input"));
addMention(); editSelection(0);
mnote.value = "";
steered = 7;
press(mnote, {shiftKey:true});
check("clearing an edited bundle's memo commits it and closes before the send", [steered,bselections.length,bselections[0].comment,mpend,mbtn.hidden], [8,1,"",null,true]);
dropSelection(0);
steered = 7;

e = press(tnote, {});
check("Mod+Enter from a topic note sends normally", [plain,steered,e.defaultPrevented], [1,7,true]);
press(note, {ctrlKey:false, metaKey:true});
placeMention({ms:[{topic:"plan",entry:"e9",text:"third"}],x:1,y:1});
mnote.value = "memo three"; mnote.dispatchEvent(new Event("input"));
press(mnote.wsc.editor, {});
check("Mod+Enter from answer note and mention note sends, committing the memo", [plain,bselections.length,mpend], [3,1,null]);
dropSelection(0);
e = press(radio, {});
press(ctext, {});
check("Mod+Enter elsewhere, including #ctext, is not handled", [plain,e.defaultPrevented], [3,false]);
e = press(note, {ctrlKey:false});
var s = press(note, {shiftKey:true, ctrlKey:false});
check("plain and Shift+Enter keep their newline", [plain,e.defaultPrevented,s.defaultPrevented], [3,false,false]);
e = press(tnote, {isComposing:true});
check("IME confirmation never sends", [plain,e.defaultPrevented], [3,false]);
process.stdout.write(bad.join("\n"));
`)
}
