//go:build browser

package wsdashboard

import (
	"testing"
)

func TestBoardKeepUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := dashboardFuncs(t, "boardKeep", "watchBoard") + dashboardJSBlock(t, "\n  var scrollRestore =", "\n  [\"wheel\"")
	runNode(t, "board owner captures", animationFrameHarness+`
var bad = [], log = [], owned = null, convo = null, stick = false;
function check(what, ok) { if (!ok) bad.push(what); }
var main = {scrollTop:400, wbScrollOwner:true}, pins = {scrollTop:500, wbScrollOwner:true};
var a = {name:"a", scroller:main}, b = {name:"b", scroller:pins}, c = {name:"c", scroller:main};
var window = {wbHistory:{
 keep:function(n,opt) {
   if (opt && opt.capture === false) return {scroller:n.scroller};
   log.push("capture:"+n.name);
   return {apply:function(){log.push("apply:"+n.name);},end:function(){log.push("end:"+n.name);}};
 },
 watch:function(n){log.push("watch:"+n.name);return {};},
 keeping:function(n){return n===owned ? {} : null;}
}};
var inner = {name:"card", scroller:{scrollTop:1, wbScrollOwner:true}}, cardEl = {firstElementChild:inner}, mainBox = {contains:function(n){return n===inner || n===other2;}};
var other2 = {name:"other-card"}, cur = cardEl;
function region(){return mainBox;}
function anchorCurrent(){return cur;}
function anchorOwner(n){return n===inner ? cardEl : null;}
function boardBoxes(){return [mainBox,{firstElementChild:a},{firstElementChild:b}];}
function q(sel,root){return root.kids || [];}
`+src+`
var kept = boardKeep([a,b,c]);
check("pre-capture every actual scroller once",log.join() === "capture:a,capture:b");
kept.h.apply();
check("both independent captures apply once",log.join() === "capture:a,capture:b,apply:a,apply:b");
log=[]; boardKeep().h.end();
check("docked panes and the current card participate; the main board does not",log.join() === "capture:a,capture:b,capture:card,end:a,end:b,end:card");
log=[]; boardKeep([other2]);
check("a node of another board card is not captured",log.length === 0);
var bcol = {id:"bcol", scrollTop:0, wbScrollOwner:true}, outer = {name:"outer", scroller:bcol};
inner.scroller = bcol; log=[]; kept = boardKeep([outer, inner, b]);
check("the board's own #bcol scroll is never captured (its center anchor holds it)", log.join() === "capture:b" && kept.scroller(inner) === bcol);
inner.scroller = {scrollTop:1, wbScrollOwner:true};
var section={name:"topic",nodeType:1,matches:function(){return true;}};
log=[];watchBoard(section);watchBoard(section);
check("legacy watch hook leaves card ownership alone",log.length === 0);
var other={scrollTop:5}, transient={scrollTop:60}; owned=transient;
restoreScroll([[main,100],[pins,100],[other,50],[transient,0]]);
check("scroll restoration waits for the frame", other.scrollTop===5 && transient.scrollTop===60);
restoreScroll([[other,99]]);
check("multiple restores share one callback", animationFrames.size===1);
flushAnimationFrames();
check("permanent owner and active jump are not numerically restored",main.scrollTop===400 && pins.scrollTop===500 && other.scrollTop===50 && transient.scrollTop===60);
owned=null;restoreScroll([[main,0],[transient,0]]);
flushAnimationFrames();
check("ownership persists between transactions",main.scrollTop===400 && transient.scrollTop===0);
process.stdout.write(bad.join("\n"));`)
}
