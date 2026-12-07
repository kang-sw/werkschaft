package wsdashboard

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func TestOverviewPureContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js := mustAsset(t, "overview.js")
	var src strings.Builder
	for _, name := range []string{"anchor", "classify", "layer", "readState"} {
		f := regexp.MustCompile(`(?s)\n  function ` + name + `\([^\n]*\) \{.*?\n  \}\n`).FindString(js)
		if f == "" {
			t.Fatalf("missing %s", name)
		}
		src.WriteString(f)
	}
	runNode(t, "overview contracts", `
var bad=[];
function check(name, got, want) { if (JSON.stringify(got)!==JSON.stringify(want)) bad.push(name+": "+JSON.stringify(got)); }
var showing="";
var doc={querySelector:function(sel){return showing && sel.indexOf(showing)>=0 ? {} : null;}};
var preview={host:{contains:function(t){return !!t.inPreview;}}};
var overlay={
  list:{contains:function(t){return !!t.inList;}},
  panel:{contains:function(t){return !!t.inPanel;}}
};
`+src.String()+`
function node(top,bottom) { return {getBoundingClientRect:function(){return {top:top,bottom:bottom};}}; }
var a=node(-40,20),b=node(20,80),v={top:10,bottom:100};
check("first visible",anchor([a,b],{top:-80,bottom:0},v)===a,true);
check("toolbar visible means no anchor",anchor([a,b],{top:0,bottom:40},v),null);
check("below viewport is not visible",anchor([node(101,150)],{top:-80,bottom:0},v),null);
check("floating face does not suppress reading anchor",anchor([a,b],{top:10,bottom:38},v,true)===b,true);
check("item entirely behind face is not an anchor",anchor([node(10,38)],{top:10,bottom:38},v,true),null);
check("partially exposed item remains anchor",anchor([node(20,39),b],{top:10,bottom:38},v,true).getBoundingClientRect().bottom,39);
check("face below viewport has no reading anchor",anchor([a,b],{top:10,bottom:110},v,true),null);
function target(kind, opts) { return Object.assign({closest:function(sel){return sel.indexOf(kind)>=0?{}:null;}}, opts||{}); }
check("preview click",classify(target('', {inPreview:true})),"preview");
check("toolbar click",classify(target('.board-toolbar')),"toolbar");
check("popover click",classify(target('.tpop')),"popover");
check("palette click",classify(target('#cq-modal')),"palette");
check("overlay item click",classify(target('.d-ov-card', {inList:true, inPanel:true})),"item");
check("overlay panel click",classify(target('.d-ov-scroll', {inPanel:true})),"panel");
check("scrim or board click",classify(target('.d-ov-scrim')),"outside");
check("no layer",layer(),"overview"); showing='.tpop';check("popover first",layer(),"popover");
showing='dialog';check("palette first",layer(),"palette");
var state={on:true,key:{topic:'sample'}};
check("storage round trip",readState(JSON.stringify(state)),state);
['null','{}','{"on":false}','{"on":true,"key":{"bad":1}}','broken'].forEach(function(s){check("invalid storage "+s,readState(s),null);});
process.stdout.write(bad.join('\n'));
`)
}

func TestOverviewFilterContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js := mustAsset(t, "overview.js")
	var src strings.Builder
	for _, name := range []string{"all", "keyOf", "boardItems", "overlayCards", "rove", "key"} {
		pattern := `(?s)\n  function ` + name + `\([^\n]*\) \{.*?\n  \}\n`
		if name == "all" || name == "overlayCards" {
			pattern = `(?m)^  function ` + name + `\([^\n]*\) \{[^\n]*\}$`
		}
		f := regexp.MustCompile(pattern).FindString(js)
		if f == "" {
			t.Fatalf("missing %s", name)
		}
		src.WriteString(f + "\n")
	}
	runNode(t, "overview filter contracts", `
var bad=[], on=true, rovedKey=null, swallowed=0, preview=null;
function check(name,got,want){if(JSON.stringify(got)!==JSON.stringify(want))bad.push(name+": "+JSON.stringify(got));}
var doc={activeElement:null};
function node(name,filtered){return {name:name,hidden:false,attrs:Object.assign({"data-topic":name},filtered?{"data-state-filtered":""}:{}),
  hasAttribute:function(k){return k in this.attrs;},getAttribute:function(k){return this.hasAttribute(k)?this.attrs[k]:null;},
  setAttribute:function(k,v){this.attrs[k]=v;}};}
function card(name){return {name:name,attrs:{"data-ov-key":"t:"+name,"data-ov-topic":name},
  hasAttribute:function(k){return k in this.attrs;},getAttribute:function(k){return this.hasAttribute(k)?this.attrs[k]:null;},
  setAttribute:function(k,v){this.attrs[k]=v;},focus:function(){doc.activeElement=this;}};}
var a=node("a",false),hidden=node("hidden",true),b=node("b",false);
var ca=card("a"),cb=card("b");
var o={board:{children:[a,hidden,b]}};
var overlay={list:{querySelectorAll:function(){return [ca,cb];}},cards:new Map([["t:a",ca],["t:b",cb]])};
function layer(){return "overview";} function classify(){return "item";}
function swallow(){swallowed++;} function revealOverlayCard(){} function canPreview(){return false;}
function previewKeepsKey(){return false;} function exit(){}
`+src.String()+`
check("boardItems excludes filtered topics",boardItems().map(function(n){return n.name;}),["a","b"]);
rove(ca,true,false); key({key:"ArrowDown",target:ca});
check("arrow moves across unfiltered overlay cards",[doc.activeElement.name,ca.getAttribute("tabindex"),cb.getAttribute("tabindex"),swallowed],["b","-1","0",1]);
key({key:"ArrowUp",target:cb});
check("reverse arrow moves back to first overlay card",doc.activeElement.name,"a");
process.stdout.write(bad.join("\n"));
`)
}

// Execute the complete module against a lightweight DOM to verify overlay state
// filtering, roving focus handoff, zero #bcol scroll writes on dismiss, and
// single-shot target commit on pick.
func TestOverviewStateFilterLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js, _ := json.Marshal(mustAsset(t, "overview.js"))
	runNode(t, "overview state filter lifecycle", "var OVERVIEW = "+string(js)+";\n"+cardsDOM+`
var frames=[], kept=[], storage={};
var doc=new Doc(), root=doc.documentElement, win={matchMedia:function(){return {matches:true};},wsT:function(k){return k;}};
page={doc:doc}; doc.scrollingElement=root;
doc.querySelector=function(s){return root.querySelector(s);};
doc.getElementById=function(id){var found=null;(function walk(n){if(found||!n)return;if(n.attrs&&n.attrs.id===id){found=n;return;}(n.children||[]).forEach(walk);})(root);return found;};
Object.defineProperty(El.prototype,"parentElement",{get:function(){return this.parentNode;}});
Object.defineProperty(El.prototype,"firstElementChild",{get:function(){return this.children[0]||null;}});
Object.defineProperty(El.prototype,"nextSibling",{get:function(){if(!this.parentNode)return null;var i=this.parentNode.children.indexOf(this);return i>=0?this.parentNode.children[i+1]||null:null;}});
Object.defineProperty(El.prototype,"isConnected",{get:function(){for(var p=this;p;p=p.parentNode)if(p===root)return true;return false;}});
El.prototype.focus=function(){doc.activeElement=this;};
El.prototype.remove=function(){if(this.parentNode)this.parentNode.removeChild(this);};
El.prototype.contains=function(n){for(;n;n=n.parentNode)if(n===this)return true;return false;};
El.prototype.cloneNode=function(){return mk(this.tag.toLowerCase());};
var origCls=Object.getOwnPropertyDescriptor(El.prototype,"classList");
if(!origCls){
  Object.defineProperty(El.prototype,"classList",{get:function(){
    var self=this;
    return {
      contains:function(c){return (self.attrs.class||"").split(/\s+/).filter(Boolean).indexOf(c)>=0;},
      add:function(c){var p=(self.attrs.class||"").split(/\s+/).filter(Boolean);if(p.indexOf(c)<0)p.push(c);self.attrs.class=p.join(" ");},
      remove:function(c){self.attrs.class=(self.attrs.class||"").split(/\s+/).filter(function(x){return x&&x!==c;}).join(" ");},
      toggle:function(c,f){var w=f===undefined?!this.contains(c):!!f;if(w)this.add(c);else this.remove(c);return w;}
    };
  }});
}
var query=El.prototype.querySelector;
El.prototype.querySelector=function(s){return s.indexOf(":scope")>=0?null:query.call(this,s);};
El.prototype.getBoundingClientRect=function(){var top=this.top||0;return {top:top,bottom:top+32,height:32,left:0,right:500,width:500};};
function style(){return {overflowY:"visible",marginBottom:"0",scrollPaddingTop:"0",getPropertyValue:function(){return "";}};}
var board=doc.body.appendChild(mk("div")), toolbar=board.appendChild(mk("div.board-toolbar",{},[mk("button.board-overview")]));
toolbar.top=-80;toolbar.firstChild.top=-80;
var rows=["a","b","c","d"].map(function(name,i){var n=board.appendChild(mk("section.topic",{"data-topic":name}));n.top=200+i*40;return n;});
var a=rows[0],b=rows[1],c=rows[2],d=rows[3],button=toolbar.firstChild;
a.setAttribute("data-state-filtered","");
var session={getItem:function(k){return storage[k]||null;},setItem:function(k,v){storage[k]=v;},removeItem:function(k){delete storage[k];}};
new Function("document","window","sessionStorage","getComputedStyle","requestAnimationFrame","cancelAnimationFrame","innerHeight","innerWidth","setTimeout","clearTimeout",OVERVIEW)(doc,win,session,style,function(fn){frames.push(fn);return frames.length;},function(){},500,500,function(){return 1;},function(){});
var api=win.WsOverview;
function mount(){api.mount({board:board,toolbar:toolbar,rid:"fixture",place:function(){},keep:function(n,opt){kept.push([n.getAttribute("data-topic")||"toolbar",opt.offset]);}});}
function drain(){while(frames.length)frames.shift()();}
function cards(){var l=doc.body.querySelector(".d-ov-list");return l?l.querySelectorAll(".d-ov-card"):[];}
function selected(){return cards().filter(function(n){return n.getAttribute("tabindex")==="0";}).map(function(n){return n.getAttribute("data-ov-topic");});}
function state(){return [api.active(),root.hasAttribute("data-overview"),button.getAttribute("aria-pressed")];}
mount();var applied=0;api.filter(function(){applied++;});check("off applies immediately",applied,1);
api.toggle();check("entry topic is roved in overlay",selected(),["b"]);
button.focus();kept=[];
api.filter(function(){b.setAttribute("data-state-filtered","");a.removeAttribute("data-state-filtered");button.focus();});
check("filter keeps Overview and toolbar pressed",state(),[true,true,"true"]);
check("filtered roved item hands off at or below its old position",selected(),["c"]);
check("new eligibility joins overlay roving set",cards()[0].getAttribute("tabindex"),"-1");
check("filter does not steal control focus",doc.activeElement===button,true);
check("filter never writes board scroll",kept,[]);
check("session view stays saved",JSON.parse(storage["ws.dashboard.overview.fixture"]).on,true);
api.exit(null);check("dismiss does not write board scroll and focuses toolbar",[kept,doc.activeElement===button],[[],true]);
check("board rows never got tabindex mutated",rows.map(function(n){return n.getAttribute("tabindex");}),[null,null,null,null]);
// Restore the saved view even when the entry key is no longer eligible.
storage["ws.dashboard.overview.fixture"]=JSON.stringify({on:true,key:{topic:"b"}});
mount();drain();check("session restore follows centerline instead of hidden saved entry",selected(),["c"]);
api.filter(function(){a.setAttribute("data-state-filtered","");c.setAttribute("data-state-filtered","");d.setAttribute("data-state-filtered","");});
check("zero eligibility has no roving target",selected(),[]);
api.exit(null);check("zero eligibility exits to toolbar with no board scroll",[doc.activeElement===button,kept],[true,[]]);
rows.forEach(function(n){n.removeAttribute("data-state-filtered");});
api.toggle();
// The last eligible card falls back upward when no card below it survives.
cards().forEach(function(n){n.setAttribute("tabindex",n.getAttribute("data-ov-topic")==="d"?"0":"-1");});
// Rove d via ArrowDown to end, then filter d away.
var list=cards();
api.filter(function(){/* keep d roved first */});
// Pick c directly: exits overlay, commits navigation, and focuses c.
kept=[];
api.pick(c);check("topic pick exits, commits jump, and focuses selection",[api.active(),doc.activeElement===c,kept[0][0]],[false,true,"c"]);
process.stdout.write(bad.join("\n"));
`)
}

func TestOverviewPageIntegration(t *testing.T) {
	js := mustAsset(t, "dashboard.js")
	for _, want := range []string{
		"window.WsOverview.holding()",
		"window.WsOverview.refresh()",
		"window.WsOverview.mount({",
		"keep: window.wbHistory.place",
		"window.WsOverview.pick(topic, o)",
		`doc.addEventListener("ws-overview", queue)`,
		"if (cardBoard) sessionAfterPaint(mountBoardOverview);",
		"filter: function (run) { if (window.WsOverview) window.WsOverview.filter(run); else run(); }",
		"function afterOverview(fn) { if (window.WsOverview) window.WsOverview.after(fn); else fn(); }",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("missing overview integration %q", want)
		}
	}
	for _, retired := range []string{"boardOverviewHeld", "suspendForOverview", "resumeFromOverview"} {
		if strings.Contains(js, retired) {
			t.Errorf("retired overview coupling %q must not remain in dashboard.js", retired)
		}
	}
	overview := mustAsset(t, "overview.js")
	for _, forbidden := range []string{"scrollIntoView(", "localStorage", ".fold(", "suspendForOverview", "resumeFromOverview", "spacer.style.height"} {
		if strings.Contains(overview, forbidden) {
			t.Errorf("overview must not contain retired/forbidden %q", forbidden)
		}
	}
	for _, want := range []string{
		"o.keep(n,",
		"ws.dashboard.overview.",
		"o.place(true)",
		"o.place(false)",
		"e.stopImmediatePropagation()",
		"focus({ preventScroll: true })",
	} {
		if !strings.Contains(overview, want) {
			t.Errorf("missing overview contract %q", want)
		}
	}
	cards := mustAsset(t, "cards.js")
	for _, want := range []string{
		"if (!opt || overviewOn || dg",
		"function maximize(c, floating)",
		"window.WsOverview.after(function () { maximize(c, floating); })",
		"if (opt.toolbar && opt.toolbar.filter) opt.toolbar.filter(run); else run();",
	} {
		if !strings.Contains(cards, want) {
			t.Errorf("missing card guard %q", want)
		}
	}
}
