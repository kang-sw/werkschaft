package wsdashboard

import (
	"encoding/json"
	"testing"
)

// Exercise the shipped IIFE, including its shared renderer, with the cards DOM.
func TestCardsConversationRuntime(t *testing.T) {
	raw, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, err := json.Marshal(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "conversation runtime", "var CARDS = "+string(src)+";\n"+cardsDOM+cardsConvoCases)
}

const cardsConvoCases = `
CARDS = CARDS.replace(/\}\)\(\);\s*$/, 'window.cvTest = { close: cvClose, gate: gateWheelInput, dragOver: function (u, x, y) { dg = { unit: u, el: u.el }; over(x, y); var to = dg.to; dg = null; return to; } };\n})();');
function convRecord(tabs, records, active) {
  return JSON.stringify({v:2, activeTabId: active || "main", tabs:[{id:"main",main:true}].concat(tabs), cards: records || [], rev:7});
}
function legacy(records, topics) {
  return JSON.stringify({cards:records || [], topics:topics || [], cw:0, gallery:{v:1,active:null,pages:[],rev:0}});
}
function empty() { return [reply()]; }
function cvRec() { return JSON.parse(page.store[page.mountOptions.convo.key]); }
function moveConvo(c, tab, target, zone) { page.W.move(c.el || c, {convo:true, tab:tab, target:target, zone:zone}); }
function cvDot(id) { return page.cvDots.querySelector('[data-tab-id="' + id + '"]'); }
function key(b, name) { page.cvStrip.fire("keydown", {target:b, key:name, preventDefault:function(){}}); }
function setup(p) {
  p.win.WsToast = {show:function(msg){p.toasts.push(msg);}};
  p.toasts = [];
  p.W.register("panel", {unpinCloses:true, open:function(c){c.title({icon:"file-text",name:"Panel"});}, close:function(){p.closedPanels++;}});
  p.closedPanels = 0;
}
(async function () {
  var store = {cards:legacy([{id:"board",kind:"k",data:{name:"Board"}}], [{n:"t",p:0,a:25,b:10,f:true}]),
    "cards.convo":convRecord([{id:"a",root:{axis:"row",ratio:0.4,a:{card:"left"},b:{topic:"t"}}},{id:"b",root:{card:"right"}}],
      [{id:"left",kind:"panel",data:{x:1}},{id:"right",kind:"k",data:{name:"Right"}}],"a")};
  var T;
  boot(store, function(){T=topic("t",10); return [T,reply()];}, {convo:true, setup:setup});
  check("conv unpinCloses card survives mount", [page.W.list("panel").length,page.closedPanels], [1,0]);
  check("conv flags and legacy ordinal", page.W.list().map(function(c){return [c.id,c.convo,c.pinned];}), [["board",false,0],["left",true,0],["right",true,0]]);
  var rec = JSON.parse(store.cards);
  check("legacy outer record unchanged", Object.keys(rec).sort(), ["cards","cw","gallery","topics"]);
  check("conv cards absent from legacy", rec.cards.map(function(c){return c.id;}), ["board"]);
  check("conv topics stored as p0 when folded/moved", [rec.topics[0].p,rec.topics[0].f], [0,true]);
  check("legacy gallery stays v1", rec.gallery.v, 1);
  check("companion shape", Object.keys(cvRec()).sort(), ["activeTabId","cards","rev","tabs","v"]);
  check("companion cards omit pinned", cvRec().cards.some(function(c){return "pinned" in c;}), false);
  check("per-tab panels render shared split tree", [page.cvPages.children.length,page.cvPages.querySelectorAll(".gal-split").length,page.cvPages.querySelectorAll(".gal-pane").length], [2,1,3]);
  check("rendered cards and topics stay docked", [page.W.isDocked(T),page.W.convo.holds(T),page.W.convo.holds(page.W.list("panel")[0].el)], [true,true,true]);
  check("pages API is exact host", page.W.convo.pages() === page.cvPages, true);
  check("main outside split panes", page.cvShell.closest(".gal-pane"), null);
  check("selected/off attributes", [page.cvRoot.getAttribute("data-cv-active"),page.cvShell.hasAttribute("data-cv-off"),page.cvPages.children[0].hasAttribute("data-cv-off"),page.cvPages.children[1].hasAttribute("data-cv-off")], ["a",true,false,true]);
  check("strip one wrapper per user tab", [page.cvDots.children.length,page.cvDots.children.every(function(n){return n.classList.contains("conv-dot-wrap");})], [2,true]);
  check("multi capsule leaf icons and role", [cvDot("a").getAttribute("data-multi"),cvDot("a").getAttribute("data-icon"),cvDot("a").getAttribute("role")], ["1","#l-file-text/card #i-chat/plain","tab"]);
  var right = page.cvRight.firstChild, shell = page.cvShell, composer = shell.querySelector("#composer");
  var changed = [], off = page.W.convo.onChange(function(id){changed.push(id);});
  page.W.convo.activate("main");
  check("main reveal callback", page.revealed, 1);
  check("main selected, not closable or draggable", [page.cvMain.getAttribute("aria-selected"),page.cvMain.classList.contains("active"),page.cvMain.querySelector(".conv-dot-close"),page.cvMain.draggable === true], ["true",true,null,false]);
  check("main shell retained and visible", [shell === page.cvShell,composer === page.cvShell.querySelector("#composer"),shell.hasAttribute("data-cv-off"),shell.style.display === "none"], [true,true,false,false]);
  check("step clamps at main", page.W.convo.step(-1), false);
  check("invalid activate ignored", page.W.convo.activate("missing"), false);
  key(page.cvMain, "End");
  check("End focuses last user dot", [page.W.convo.active(),page.doc.activeElement === cvDot("b"),cvDot("b").tabIndex,page.cvMain.tabIndex], ["b",true,0,-1]);
  key(cvDot("b"), "ArrowLeft");
  check("ArrowLeft activates previous tab",page.W.convo.active(),"a");
  key(cvDot("a"), "ArrowRight");
  check("ArrowRight activates next tab",page.W.convo.active(),"b");
  key(cvDot("b"),"Home");
  check("Home activates main",page.W.convo.active(),"main");
  key(composer,"End");
  check("editable never navigates",page.W.convo.active(),"main");
  var prevented = 0;
  page.cvStrip.fire("wheel",{deltaY:100,deltaMode:0,preventDefault:function(){prevented++;}});
  check("strip wheel advances", [page.W.convo.active(),prevented], ["a",1]);
  // A fresh mount resets wheel accumulation; no wall-clock wait needed.
  page.W.convo.activate("main");
  page.cvMain.fire("click",{});
  cvDot("b").fire("click",{});
  page.W.convo.step(1);
  check("step clamps at last",page.W.convo.active(),"b");
  check("strip never touches right group",page.cvRight.firstChild===right,true);
  off(); var count = changed.length;
  page.W.convo.activate("main");
  check("onChange unsubscribe",changed.length,count);
  var snapshots = page.W.convo.tabs(); snapshots.pop();
  check("tabs API gives a copy",page.W.convo.tabs().length,3);

  var divider = page.cvPages.querySelector(".gal-div");
  divider.fire("keydown",{key:"ArrowRight",preventDefault:function(){}});
  check("divider persists cv ratio",cvRec().tabs[1].root.ratio,0.45);
  divider.fire("dblclick",{});
  check("divider reset uses cvSetRatio",cvRec().tabs[1].root.ratio,0.5);
  var splitNode = divider.parentNode;
  splitNode.getBoundingClientRect=function(){return {left:0,top:0,width:100,height:100};};
  divider.getBoundingClientRect=function(){return {width:0,height:0};};
  divider.fire("pointerdown",{button:0,clientX:50,clientY:50,pointerId:1,preventDefault:function(){}});
  divider.fire("pointermove",{clientX:60,clientY:50});
  divider.fire("pointerup",{});
  check("conv divider drag persists ratio",cvRec().tabs[1].root.ratio,0.6);
  var T2 = topic("t",20);
  var placement = swap([T2,reply()]);
  check("weave keeps conv topic out of board", [placement.board.indexOf(T2),page.W.isDocked(T2),page.W.convo.holds(T2),page.board.contains(T2)], [-1,true,true,false]);
  var panel = page.W.list("panel")[0], before = JSON.stringify(cvRec());
  moveConvo(panel,"main","t:t","left");
  page.win.cvTest.close("main");
  check("Page0 place/close guards toast", [JSON.stringify(cvRec())===before,page.toasts], [true,["js.convo.main.fixed","js.convo.main.fixed"]]);
  // Page 0 never participates in hit testing, even if board scroller overlaps.
  shell.getClientRects=function(){return [{}];};
  shell.getBoundingClientRect=function(){return {left:0,top:0,right:200,bottom:200};};
  check("main shell refuses a drop",page.win.cvTest.dragOver(panel,10,10),{refuse:true});
  var blocked=0;
  page.win.cvTest.gate(composer,1000,0,0,true,function(){blocked++;});
  page.win.cvTest.gate(shell.querySelector("#convo"),1000,0,0,false,function(){blocked++;});
  check("Page0 wheel bypasses gallery gate",blocked,0);

  var c = page.W.list("k")[0], pinHooks=[];
  c.k.pinned=function(unit){pinHooks.push(unit.convo || unit.pinned>0);};
  page.writes=[]; moveConvo(c);
  check("board to conv destination saved first",page.writes.filter(function(k){return k==="cards" || k==="cards.convo";}).slice(0,2),["cards.convo","cards"]);
  check("moved card absent from legacy",JSON.parse(store.cards).cards.length,0);
  page.writes=[]; c.pin(true);
  check("conv to bgal destination saved first",page.writes.filter(function(k){return k==="cards" || k==="cards.convo";}).slice(0,2),["cards","cards.convo"]);
  check("bgal return clears convo", [c.convo,c.pinned>0,page.W.convo.holds(c.el)], [false,true,false]);
  c.pin(false); page.writes=[]; moveConvo(c);
  page.writes=[]; page.W.move(c.el,{after:null,before:null});
  check("conv to board destination saved first",page.writes.filter(function(k){return k==="cards" || k==="cards.convo";}).slice(0,2),["cards","cards.convo"]);
  check("flow return clears convo", [c.convo,c.pinned,page.board.contains(c.el)], [false,0,true]);

  check("kind pin lifecycle follows docking across both zones",pinHooks,[true,false,true,false]);

  // Close uses the ordinary Card.close lifecycle and returns topic leaves.
  var aClose=page.cvDots.children[0].querySelector(".conv-dot-close");
  aClose.fire("click",{stopPropagation:function(){}});
  check("closing tab closes cards and returns topic", [page.closedPanels,page.W.list("panel").length,page.board.contains(T2),page.W.convo.tabs().some(function(t){return t.id==="a";})], [1,0,true,false]);
  var roundTrip=store["cards.convo"];
  boot(store,empty,{convo:true,setup:setup});
  check("companion round-trip retains cards and active", [page.W.list().filter(function(c){return c.convo;}).map(function(c){return c.id;}),cvRec().activeTabId], [JSON.parse(roundTrip).cards.map(function(c){return c.id;}),JSON.parse(roundTrip).activeTabId]);

  store={cards:legacy([{id:"same",kind:"k",data:{name:"Legacy"}}]),"cards.convo":convRecord([{id:"dup",root:{card:"same"}}],[{id:"same",kind:"k",data:{name:"Companion"}}],"dup")};
  boot(store,empty,{convo:true});
  check("legacy conflict wins", [page.W.list().length,page.W.list()[0].data.name,page.W.convo.tabs().length], [1,"Legacy",1]);
  store={cards:legacy([], [{n:"pinned",p:1}]),"cards.convo":convRecord([{id:"dup",root:{topic:"pinned"}}])};
  boot(store,function(){return [topic("pinned",10),reply()];},{convo:true});
  check("legacy docked topic wins",page.W.convo.tabs().length,1);

  var cterm='[ { "id": "pty-2", "num": 2 }, { "id": "pty-1", "num": 1 } ]';
  store={cterm:cterm};
  boot(store,empty,{convo:true,kinds:["terminal"]});
  check("cterm migration attaches terminal data",page.W.list("terminal").map(function(c){return c.data;}),[{tid:"pty-1",cwd:""},{tid:"pty-2",cwd:""}]);
  check("cterm migration byte-identical source",store.cterm,cterm);
  check("cterm never written/deleted",page.writes.indexOf("cterm"),-1);
  check("cterm migration one tab per PTY",page.W.convo.tabs().length,3);
  boot(store,empty,{convo:true,kinds:["terminal"]});
  check("existing companion prevents repeated migration",page.W.list("terminal").length,2);

  store={};
  var newTerms=0;
  boot(store,empty,{convo:true,kinds:["terminal","explorer","web"],setup:function(p){
    p.win.WsTerm={list:function(done){done(null,{terminals:[{id:"existing-pty",cwd:"/repo"}]});},create:function(){newTerms++;}};
    p.win.WsWeb={open:function(data){return p.W.open("web",data);}};
  }});
  var termId=await page.W.convo.focusKind("terminal",true);
  check("focusKind terminal attaches existing PTY", [typeof termId,page.W.convo.active(),page.W.list("terminal")[0].data.tid,newTerms], ["string",termId,"existing-pty",0]);
  page.W.convo.activate("main");
  var termPromise=page.W.convo.focusKind("terminal",true);
  check("focusKind activation synchronous",page.W.convo.active(),termId);
  check("focusKind reuse resolves id",await termPromise,termId);
  var fileId=await page.W.convo.focusKind("explorer",true);
  check("focusKind explorer open/reuse", [typeof fileId,await page.W.convo.focusKind("explorer",true),page.W.list("explorer").length], ["string",fileId,1]);
  check("focusKind web requires payload",await page.W.convo.focusKind("web",true),false);
  check("web no payload creates nothing",page.W.list("web").length,0);
  var webId=await page.W.convo.focusKind("web",true,{url:"https://example.com"});
  check("focusKind web payload passed through",[typeof webId,page.W.list("web")[0].data],["string",{url:"https://example.com"}]);
  check("focusKind closed or unknown kind no-op",[await page.W.convo.focusKind("unknown",true),await page.W.convo.focusKind("web",false)], [false,webId]);

  store={}; var createDone;
  boot(store,empty,{convo:true,kinds:["terminal"],setup:function(p){
    p.win.WsTerm={list:function(done){done(null,{terminals:[]});},create:function(data,done){newTerms++;createDone=function(){p.W.open("terminal",{tid:"new-pty"});done(null);};}};
  }});
  var created=page.W.convo.focusKind("terminal",true), duplicate=page.W.convo.focusKind("terminal",true);
  check("focusKind shares pending terminal creation",created===duplicate,true);
  createDone();
  var createdId=await created;
  check("new terminal path resolves docked active tab",[typeof createdId,page.W.convo.active(),page.W.list("terminal")[0].convo],["string",createdId,true]);

  var oldPages=page.cvPages, oldTab=page.W.convo.active(), oldCard=page.W.list()[0];
  store["other.convo"]=convRecord([{id:"other-tab",root:{card:"other-card"}}],[{id:"other-card",kind:"terminal",data:{tid:"other-pty"}}],"other-tab");
  page.W.unmount();
  check("unmount disposes prior cards and pages",[oldCard.disposed,oldPages.children.length,page.cvStrip.listeners.wheel.length],[true,0,0]);
  var second=Object.assign({},page.mountOptions,{key:"other",convo:Object.assign({},page.mountOptions.convo,{key:"other.convo"})});
  page.W.mount(page.board,second);
  check("remount reloads identity",[page.W.convo.active(),page.W.list()[0].data.tid,oldPages.children.length,page.cvStrip.listeners.wheel.length],["other-tab","other-pty",1,1]);
  page.cvStrip.fire("wheel",{deltaY:-100,deltaMode:0,preventDefault:function(){}});
  check("wheel up steps left",page.W.convo.active(),"main");
  check("old session companion remains",JSON.parse(store["cards.convo"]).activeTabId,oldTab);

  store={"cards.convo":convRecord([{id:"__proto__",root:{card:"first"}},{id:"constructor",root:{card:"second"}}],
    [{id:"second",kind:"explorer",data:{}},{id:"first",kind:"explorer",data:{}}],"constructor")};
  boot(store,empty,{convo:true,kinds:["explorer"]});
  check("runtime tab IDs are ordinary strings",[page.cvPages.children.length,cvDot("__proto__").getAttribute("data-tab-id"),cvDot("constructor").getAttribute("data-tab-id")],[2,"__proto__","constructor"]);
  check("focusKind chooses first tab, not first card record",await page.W.convo.focusKind("explorer",false),"__proto__");
  var returned=page.revealed;
  page.win.cvTest.close("__proto__");
  check("closing first user tab reveals Page0", [page.W.convo.active(),page.revealed],["main",returned+1]);
  check("removed named tab releases DOM and dot", [page.cvPages.children.length,page.cvDots.children.length],[1,1]);
  page.W.convo.activate("constructor");
  returned=page.revealed;
  page.W.list()[0].pin(true);
  check("moving active tab out reveals Page0", [page.W.convo.active(),page.revealed],["main",returned+1]);

  store={}; var staleList;
  boot(store,empty,{convo:true,kinds:["terminal"],setup:function(p){
    p.win.WsTerm={list:function(done){staleList=done;},create:function(){throw Error("stale terminal create");}};
  }});
  var pendingTerm=page.W.convo.focusKind("terminal",true);
  page.W.unmount();
  check("unmount resolves pending focusKind",await pendingTerm,false);
  page.W.mount(page.board,page.mountOptions);
  staleList(null,{terminals:[{id:"old-pty"}]});
  check("late old-session terminal cannot dock",page.W.list("terminal").length,0);

  // Recovered topics follow bgal's opt.closed success/exhaustion boundaries.
  store={"cards.convo":convRecord([{id:"t",root:{topic:"old"}}])};
  boot(store,function(){return [more(1),reply()];},{convo:true,closed:function(){return mk("div",{},[topic("old",0,true)]);}});
  check("closed-route recovers conv topic",[page.closedCalls,page.W.convo.tabs().length,page.cvPages.querySelectorAll("section.topic").length],[[1],2,1]);
  store={"cards.convo":convRecord([{id:"t",root:{topic:"gone"}}])};
  boot(store,function(){return [more(1),reply()];},{convo:true,closed:function(){return mk("div");}});
  check("exhausted route removes gone conv topic",page.W.convo.tabs().length,1);
  store={"cards.convo":convRecord([{id:"t",root:{topic:"pending"}}])};
  boot(store,function(){return [more(1),reply()];},{convo:true,pending:true});
  check("pending closed fetch retains topic",page.W.convo.tabs().length,2);
  if (bad.length) { console.error(bad.join("\n")); process.exitCode=1; }
})().catch(function(e){console.error(e.stack);process.exitCode=1;});
`
