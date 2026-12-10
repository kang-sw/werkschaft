//go:build browser

package wsdashboard

import "testing"

// Selection notes stay local until the unified popup stages or closes them.
func TestSelectionAutoTagFollowsMemoInput(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	runSelectionRuntime(t, "selection popup staging", `
function typeMemo(v){ mnote.value = v; mnote.dispatchEvent(new Event("input")); }
var src = function(){ return {ms:[{topic:"plan",entry:"e7",text:"picked"}],x:1,y:1}; };
placeMention(src());
check("selection opens the two-action chip without an editor", [bselections.length,cchips.children.length,mbtn.hidden,!!mbtn.querySelector("[data-wbsel-memo]")], [0,0,false,true]);
openSelectionMemo();
check("memo opens the popup and hides the chip", [boardPopup.isOpen(),mbtn.hidden], [true,true]);
typeMemo("memo");
check("typing stays local until staged", [bselections.length,cchips.children.length], [0,0]);
boardPopup.apply();
check("apply stages one memo and closes", [bselections.length,bselections[0].comment,mpend,boardPopup.isOpen()], [1,"memo",null,false]);
var key = bselections[0].key;
editSelection(0); typeMemo("changed");
boardPopup.close("escape");
check("close saves edits to the same bundle", [bselections.length,bselections[0].key,bselections[0].comment,mpend], [1,key,"changed",null]);
editSelection(0); typeMemo(""); boardPopup.close("close-button");
check("clearing an existing comment preserves the quote", [bselections.length,bselections[0].comment], [1,""]);
dropSelection(0);
placeMention(src()); openSelectionMemo(); boardPopup.close("close-button");
check("untouched new popup closes without staging", [bselections.length,mpend], [0,null]);
placeMention(src()); openSelectionMemo(); typeMemo("kept on close"); boardPopup.close("escape");
check("closing a nonempty new note retains its draft", [bselections.length,bselections[0].comment], [1,"kept on close"]);
dropSelection(0);
placeMention(src()); addMention();
check("quote action stages a memo-less highlight directly", [bselections.length,bselections[0].comment,mpend], [1,"",null]);
process.stdout.write(bad.join("\n"));
`)
}

// Session chords submit only Mod+Shift+Enter; popup Mod+Enter stages locally.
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
  e.target = target;
  if (boardPopup && boardPopup.isOpen()) boardPopup._onDocKeyDown(e);
  chord(e); return e;
}
ctext.value = "hello";

var e = press(radio, {shiftKey:true});
check("Mod+Shift+Enter from a #bcol radio steers", [steered,e.defaultPrevented], [1,true]);
press(tnote, {shiftKey:true, ctrlKey:false, metaKey:true});
press(note, {shiftKey:true});
press(convo, {shiftKey:true});
press(document.body, {shiftKey:true});
check("topic note, answer note, #convo and body steer too", [steered,plain], [5,0]);

placeMention({ms:[{topic:"plan",entry:"e7",text:"picked"}],x:1,y:1}); openSelectionMemo();
mnote.value = "live memo"; mnote.dispatchEvent(new Event("input"));
press(mnote.wsc.editor, {shiftKey:true});
check("mention note chord commits the bundle and closes", [steered,bselections.length,bselections[0].comment,mpend], [6,1,"live memo",null]);
dropSelection(0);
placeMention({ms:[{topic:"plan",entry:"e8",text:"unsynced"}],x:1,y:1}); openSelectionMemo();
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
press(tnote, {shiftKey:true});
check("an aria-hidden aria-modal element does not block", steered, 8);
overlay.removeAttribute("aria-hidden");
overlay.style.display = "none";
getComputedStyle = function(el){ return {display: el.style.display || "block", visibility: "visible"}; };
press(tnote, {shiftKey:true});
check("a CSS-hidden aria-modal element does not block", steered, 9);
overlay.style.display = "block";
press(tnote, {shiftKey:true});
check("the same element shown blocks again", steered, 9);
overlay.parentNode.removeChild(overlay);
plain = 0;

placeMention({ms:[{topic:"plan",entry:"e5",text:"edited"}],x:1,y:1}); openSelectionMemo();
mnote.value = "to clear"; mnote.dispatchEvent(new Event("input"));
addMention(); editSelection(0);
mnote.value = "";
steered = 7;
press(mnote, {shiftKey:true});
check("clearing an edited bundle's memo commits it and closes before the send", [steered,bselections.length,bselections[0].comment,mpend,mbtn.hidden], [8,1,"",null,true]);
dropSelection(0);
steered = 7;

e = press(tnote, {});
check("Mod+Enter from a topic field does not submit", [plain,steered,e.defaultPrevented], [0,7,false]);
press(note, {ctrlKey:false, metaKey:true});
placeMention({ms:[{topic:"plan",entry:"e9",text:"third"}],x:1,y:1}); openSelectionMemo();
mnote.value = "memo three"; mnote.dispatchEvent(new Event("input"));
press(mnote.wsc.editor, {});
check("Mod+Enter leaves board fields alone and stages the popup memo", [plain,bselections.length,mpend], [0,1,null]);
dropSelection(0);
e = press(radio, {});
press(ctext, {});
check("Mod+Enter elsewhere, including #ctext, is not handled", [plain,e.defaultPrevented], [0,false]);
e = press(note, {ctrlKey:false});
var s = press(note, {shiftKey:true, ctrlKey:false});
check("plain and Shift+Enter keep their newline", [plain,e.defaultPrevented,s.defaultPrevented], [0,false,false]);
e = press(tnote, {isComposing:true});
check("IME confirmation never sends", [plain,e.defaultPrevented], [0,false]);
process.stdout.write(bad.join("\n"));
`)
}
