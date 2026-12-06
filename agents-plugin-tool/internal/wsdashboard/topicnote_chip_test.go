package wsdashboard

import "testing"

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
