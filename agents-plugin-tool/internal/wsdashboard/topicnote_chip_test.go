//go:build browser

package wsdashboard

import (
	"strings"
	"testing"
)

// Topic drafts outlive their editor and retain the existing chip and delivery shape.
func TestComposerShowsTopicNoteChips(t *testing.T) {
	runSelectionRuntime(t, "stored topic notes", `
function topic(name) {
  var el = element("section", null, document.getElementById("r-board"));
  el.className = "topic"; el.setAttribute("data-topic", name);
  var pen = element("button", null, el); pen.className = "tnote-toggle";
  pen.click = function(){ focused.push(name); };
  el.addEventListener("wb:note-change", function(e){
    changed++;
    check("topic event identity",[e.detail.key,e.detail.topic,e.detail.itemId],["topic:"+name,name,""]);
  });
  return el;
}
var focused = [], changed = 0, builds = 0;
live = false;
window.wbBuildReply = function(){ builds++; };
var board = document.getElementById("r-board");
topic('Plan "x"'); topic("Empty"); topic("Later"); topic("Keep");
window.WsBoardNotes.set('topic:Plan "x"', {note:"  first note  ",voiceInput:true});
window.WsBoardNotes.set("topic:Later", {note:"closed text"});
putChip({id:"03",answer:"A",note:""}); renderChips();
check("store projection preserves text and voice", topicNotes(), [
  {topic:'Plan "x"',value:"  first note  ",voiceInput:true},
  {topic:"Later",value:"closed text",voiceInput:false}
]);
var tchips = document.querySelectorAll("[data-tchip]");
check("one chip per nonempty topic", tchips.map(function(el){return el.getAttribute("data-tchip");}), ['Plan "x"',"Later"]);
check("topic chip carries wb navigation target", [tchips[0].getAttribute("data-wb-topic"), tchips[0].getAttribute("data-wb-nav")], ["topic-506c616e20227822", "topic-506c616e20227822"]);
window.WsBoardNotes.set('topic:Plan "x"', {note:"edited"}); renderChips();
check("render reads the current stored note", document.querySelectorAll("[data-tchip]")[0].querySelector(".anote").textContent,"edited");
clearTopicNote('Plan "x"'); renderChips();
check("clear removes note and chip", [topicNote('Plan "x"'),document.querySelectorAll("[data-tchip]").length,changed,builds], [null,1,1,1]);
focusTopicNote("Later"); focusTopicNote("Gone");
window.wsLayoutScheduler.flush();
check("focus uses the topic pen and ignores missing topics", focused,["Later"]);
window.WsBoardNotes.set("topic:Keep", {note:"mine"});
var stray=restoreTopics([{topic:"Empty",note:"back",voiceInput:true},{topic:"Keep",note:"theirs"},{topic:"Keep",note:"mine"},{topic:"Gone",note:"lost?"}]);
check("restoration appends without duplicates", [topicNote("Empty").text,topicNote("Empty").voiceInput,topicNote("Keep").text,stray], ["back",true,"mine\ntheirs",["[Gone] lost?"]]);
var popup=ensureBoardPopup();
popup.open({key:"topic:Keep",kind:"topic",value:"mine"});
closeTopicNotes();
check("close releases the popup and preserves stored text", [popup.isOpen(),topicNote("Keep").text], [false,"mine\ntheirs"]);
popup.open({key:"topic:Keep",kind:"topic",value:"pending",onClose:function(state){window.WsBoardNotes.set("topic:Keep",{note:state.text});}});
clearTopicNote("Keep");
check("clear closes before deleting so close cannot resurrect a draft", [popup.isOpen(),topicNote("Keep")],[false,null]);
inlineEditor=function(){return ctext.wsc;};
syncInlineTopics();
check("inline topics reflect stored notes", inlineRows("topic-note").map(function(r){return r.key;}),["Later","Empty"]);
window.WsBoardNotes.delete("topic:Later"); syncInlineTopics();
check("store deletion removes an existing capsule",inlineRows("topic-note").map(function(r){return r.key;}),["Empty"]);
process.stdout.write(bad.join("\n"));
`)
}

func TestComposerSendCommitsPopupBeforeReadingTopics(t *testing.T) {
	for _, send := range []string{"sendMessageNow();", "sendAndSteerAll();"} {
		t.Run(send, func(t *testing.T) {
			runSelectionRuntime(t, "send commits popup topic", `
liveMode = false;
var popup=ensureBoardPopup(), applied=0;
popup.open({key:"topic:Plan",kind:"topic",value:"dictated",voiceInput:true,onApply:function(state){
 applied++; window.WsBoardNotes.set("topic:Plan",{note:state.text,voiceInput:state.voiceInput});
}});
popup.getTextarea().value="unsynced note";
`+send+`
check("popup commits before payload and clears after send",[applied,popup.isOpen(),bodies.length,bodies[0].topics,bodies[0].voiceInput,topicNotes()], [1,false,1,[{topic:"Plan",note:"unsynced note"}],true,[]]);
process.stdout.write(bad.join("\n"));
`)
		})
	}
}

func TestComposerPanelNotesSendWithoutProse(t *testing.T) {
	runSelectionRuntime(t, "panel notes", `
liveMode = false;
window.WsBoardNotes.set("topic:review", {note:"topic"});
window.WsBoardNotes.set("panel:review:p1", {note:"first"});
window.WsBoardNotes.set("panel:review:p2", {note:"second"});
check("independent panel projections", topicNotes().map(function(n){return n.topic;}), ["review","review#p1","review#p2"]);
clearTopicNote("review#p1");
check("clear only one panel", topicNotes().map(function(n){return n.topic;}), ["review","review#p2"]);
sendMessageNow();
check("empty composer sends notes and clears store", [bodies.length,bodies[0].topics,topicNotes()], [1,[{topic:"review",note:"topic"},{topic:"review#p2",note:"second"}],[]]);
process.stdout.write(bad.join("\n"));
`)
}

func TestComposerHashPSuffixTopicStaysSeparateFromPanel(t *testing.T) {
	runSelectionRuntime(t, "hash-p topic vs panel collision", `
liveMode = false;
setTab = function (t) { document.getElementById("grid").setAttribute("data-tab", t); };
var boardEl = document.getElementById("r-board");
var clicks = [];
function makeSection(topic, hasPanel) {
  var sec = element("section", "", boardEl);
  sec.className = "topic";
  sec.setAttribute("data-topic", topic);
  var btn = element("button", "", sec);
  btn.className = "tnote-toggle";
  btn.click = function () { clicks.push("topic:" + topic); };
  if (hasPanel) {
    var pbtn = element("button", "", sec);
    pbtn.className = "ibtn pfmention";
    pbtn.setAttribute("data-panel", "p1");
    pbtn.setAttribute("data-bpc-key", "panel:" + topic + ":p1");
    pbtn.click = function () { clicks.push("panel:" + topic + ":p1"); };
  }
}
makeSection("review#p1", false);
makeSection("review", true);

// 1. Stemless topic ending in #p1 alone resolves and focuses as a topic, not a panel.
window.WsBoardNotes.set("topic:review#p1", { note: "stemless only" });
syncChips();
check("stemless #p1 boardNoteKey", boardNoteKey("review#p1"), "topic:review#p1");
check("stemless #p1 single chip attr", [cchips.querySelectorAll("[data-tchip]").length, cchips.querySelector("[data-tchip]").getAttribute("data-bpc-key"), cchips.querySelector("[data-tchip]").getAttribute("data-wb-topic")], [1, "topic:review#p1", wbTopicTarget("review#p1")]);
focusTopicNote("review#p1");
window.wsLayoutScheduler.flush();
check("stemless #p1 focus hits topic toggle", clicks, ["topic:review#p1"]);

// 2. Colliding topic:review#p1 + panel:review:p1 stay distinct locally across entries, chips, capsules, focus, and clear.
clicks = [];
window.WsBoardNotes.set("panel:review:p1", { note: "panel memo" });
syncChips();
var entries = topicNoteEntries();
check("colliding typed entries stay separate", entries.map(function (e) { return [e.key, e.kind, e.topic, e.boardTopic, e.id, e.value]; }), [
  ["topic:review#p1", "topic", "review#p1", "review#p1", "", "stemless only"],
  ["panel:review:p1", "panel", "review#p1", "review", "p1", "panel memo"]
]);
check("colliding capsule keys do not coalesce", entries.map(topicNoteCapsuleKey), ["review#p1", "panel:review:p1"]);
check("colliding capsule payloads preserve target and typed key", entries.map(function (e) { var p = topicNoteCapsule(e); return [p.topic, p.boardTopic, p.noteKey, p.noteKind, p.wbTopic]; }), [
  ["review#p1", "review#p1", "topic:review#p1", "topic", wbTopicTarget("review#p1")],
  ["review#p1", "review", "panel:review:p1", "panel", wbTopicTarget("review")]
]);
check("colliding chips render two distinct nodes", cchips.querySelectorAll("[data-tchip]").map(function (el) { return [el.getAttribute("data-tchip"), el.getAttribute("data-bpc-key"), el.getAttribute("data-wb-topic")]; }), [
  ["review#p1", "topic:review#p1", wbTopicTarget("review#p1")],
  ["review#p1", "panel:review:p1", wbTopicTarget("review")]
]);
focusTopicNote("topic:review#p1");
window.wsLayoutScheduler.flush();
focusTopicNote("panel:review:p1");
window.wsLayoutScheduler.flush();
check("focus routes each typed key to its own board control", clicks, ["topic:review#p1", "panel:review:p1"]);

clearTopicNote("panel:review:p1");
check("clear panel by typed key leaves stemless #p1 intact", topicNoteEntries().map(function (e) { return [e.key, e.value]; }), [["topic:review#p1", "stemless only"]]);
window.WsBoardNotes.set("panel:review:p1", { note: "panel memo" });

// 3. Wire send preserves T0 shape while merging colliding notes losslessly, marks boardOwn for both board topics, and outbox return restores both typed keys.
sendMessageNow();
check("wire format merges colliding notes without loss", [bodies.length, bodies[0].topics, topicNoteEntries()], [1, [{ topic: "review#p1", note: "stemless only\npanel memo" }], []]);
check("boardOwn covers both stemless topic and panel host topic", [!!boardOwn["review#p1"], !!boardOwn["review"]], [true, true]);
check("pending outbox retains typed noteEntries for restore", [pendingFetch.length, outbox.length, outbox[0].back.noteEntries.map(function (e) { return [e.key, e.note]; })], [1, 1, [["topic:review#p1", "stemless only"], ["panel:review:p1", "panel memo"]]]);
await respond(false, "network down");
check("failed response returns outbox item and restores both separate typed keys", [outbox.length, !!boardOwn["review#p1"], !!boardOwn["review"], topicNoteEntries().map(function (e) { return [e.key, e.value]; })], [
  0, false, false,
  [["topic:review#p1", "stemless only"], ["panel:review:p1", "panel memo"]]
]);
process.stdout.write(bad.join("\n"));
`)
}

func TestComposerInlineHashPSuffixTopicStaysSeparateFromPanel(t *testing.T) {
	composerSrc := mustAsset(t, "dashboard-composer.js")
	wscStart := strings.Index(composerSrc, `  if (ctext) ctext.addEventListener("wsc:change"`)
	wscEnd := -1
	if wscStart >= 0 {
		wscEnd = strings.Index(composerSrc[wscStart:], "\n  function chipList()")
	}
	if wscStart < 0 || wscEnd < 0 {
		t.Fatal("missing production wsc:change listener in dashboard-composer.js")
	}
	wscListener := composerSrc[wscStart : wscStart+wscEnd]
	runSelectionRuntime(t, "inline editor hash-p topic vs panel collision", `
liveMode = false;
inlineEditor = function () { return ctext && ctext.wsc && ctext.wsc.insertCapsule ? ctext.wsc : null; };
`+wscListener+`
var boardEl = document.getElementById("r-board");
["review#p1", "review"].forEach(function (topic) {
  var sec = element("section", "", boardEl);
  sec.className = "topic";
  sec.setAttribute("data-topic", topic);
});

window.WsBoardNotes.set("topic:review#p1", { note: "stemless only" });
window.WsBoardNotes.set("panel:review:p1", { note: "panel memo" });
syncInlineTopics();
check("inline editor inserts both colliding capsules without coalescing", inlineRows("topic-note").map(function (r) {
  return [r.key, r.payload.noteKey, r.payload.topic, r.payload.boardTopic, r.payload.panel || "", r.payload.wbTopic, r.payload.note];
}), [
  ["review#p1", "topic:review#p1", "review#p1", "review#p1", "", wbTopicTarget("review#p1"), "stemless only"],
  ["panel:review:p1", "panel:review:p1", "review#p1", "review", "p1", wbTopicTarget("review"), "panel memo"]
]);

// Updating one note and re-running syncInlineTopics keeps both capsules intact.
window.WsBoardNotes.set("topic:review#p1", { note: "stemless edited" });
syncInlineTopics();
check("second syncInlineTopics preserves both inline capsules", inlineRows("topic-note").map(function (r) {
  return [r.key, r.payload.noteKey, r.payload.note];
}), [
  ["review#p1", "topic:review#p1", "stemless edited"],
  ["panel:review:p1", "panel:review:p1", "panel memo"]
]);

// inlineSend returns both distinct typed refs, and sendMessageNow merges them on wire while keeping separate typed outbox state.
var inline = inlineSend();
check("inlineSend returns both distinct typed refs", inline.notes.map(function (n) {
  return [n.key, n.kind, n.topic, n.boardTopic, n.id, n.value];
}), [
  ["topic:review#p1", "topic", "review#p1", "review#p1", "", "stemless edited"],
  ["panel:review:p1", "panel", "review#p1", "review", "p1", "panel memo"]
]);
sendMessageNow();
check("inline send merges wire topics and clears store + capsules", [bodies.length, bodies[0].topics, topicNoteEntries(), inlineRows("topic-note")], [
  1, [{ topic: "review#p1", note: "stemless edited\npanel memo" }], [], []
]);
await respond(false, "offline");
check("inline failed send restores both distinct inline capsules via syncInlineTopics", inlineRows("topic-note").map(function (r) {
  return [r.key, r.payload.noteKey, r.payload.note];
}), [
  ["review#p1", "topic:review#p1", "stemless edited"],
  ["panel:review:p1", "panel:review:p1", "panel memo"]
]);

// Deleting the stemless #p1 capsule via wsc:change removes only topic:review#p1, leaving panel:review:p1 intact.
ctext.wsc.remove("topic-note", "review#p1");
var panelRow = inlineRows("topic-note")[0];
ctext.dispatchEvent(new CustomEvent("wsc:change", { bubbles: true, detail: { added: [], removed: [{ kind: "topic-note", key: "review#p1", payload: { topic: "review#p1", boardTopic: "review#p1", noteKey: "topic:review#p1", noteKind: "topic", note: "stemless edited" } }] } }));
check("deleting #p1 capsule removes only topic:review#p1 and leaves panel:review:p1", [panelRow.key, topicNoteEntries().map(function (e) { return [e.key, e.value]; }), inlineRows("topic-note").map(function (r) { return [r.key, r.payload.noteKey]; })], [
  "panel:review:p1", [["panel:review:p1", "panel memo"]], [["panel:review:p1", "panel:review:p1"]]
]);
process.stdout.write(bad.join("\n"));
`)
}
