//go:build browser

package wsdashboard

import (
	"testing"
)

func TestSessionHoverScriptLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNode(t, "session hover lifecycle", railJSHarness+mustAsset(t, "rail.js")+`
var R = window.WsRail;
check("normal placement", R.hoverPlace({left:30,top:80},340,320,200,{width:1280,height:800}), {left:348,top:80});
check("viewport clamp", R.hoverPlace({left:900,top:780},980,320,200,{width:1000,height:800}), {left:572,top:592});
var events = {}, wins = {}, mutate, hit, popup, owner;
function src(text) { var s = new El("shp-source"); s.tagName = "TEMPLATE"; s.innerHTML = text; return s; }
function anchor(id, text) {
 var n = row(id); n.appendChild(src(text)); n.isConnected = true;
 n.getClientRects = function () { return [1]; };
 n.getBoundingClientRect = function () { return {left:10,right:330,top:50}; };
 n.closest = function (sel) { return sel === ".rail" ? null : n; }; return n;
}
var doc = {documentElement: {className: ""}, body: {appendChild:function (p) { popup=p; }}, addEventListener:function (k,f) { events[k]=f; },
 elementFromPoint:function () { return hit; }, createElement:function () { var p=new El(); p.style={}; p.offsetWidth=320;p.offsetHeight=200;p.contains=function(n){return n===p;};return p; }};
var win = {innerWidth:1280,innerHeight:800,addEventListener:function(k,f){wins[k]=f;},MutationObserver:function(f){mutate=f;this.observe=function(){};}};
var ctl=R.hover(doc,win), a=anchor("a","own A"), b=anchor("b","own B");
hit=a; events.mouseover({target:a,clientX:40,clientY:60});
check("row A opens own source", [popup.hidden,popup.innerHTML], [false,"own A"]);
a.isConnected=false; hit=b; mutate([{target:{}}]);
check("SSE refinds current pointer instead of detached evidence", popup.innerHTML,"own B");
b.children[b.children.length-1].innerHTML="updated B"; mutate([{target:{}}]);
check("SSE refreshes source",popup.innerHTML,"updated B");
mutate([{target:popup}]); check("own popup mutation ignored",popup.innerHTML,"updated B");
hit=null; mutate([{target:{}}]);check("removed row hides",popup.hidden,true);
hit=a; a.isConnected=true; events.mouseover({target:a,clientX:40,clientY:60}); events.pointerdown({});check("pointer down hides without capturing navigation",popup.hidden,true);
events.mouseover({target:a,clientX:40,clientY:60}); events.keydown({key:"Escape"});check("Escape hides",popup.hidden,true);
events.mouseover({target:a,clientX:40,clientY:60}); events.scroll({});check("scroll hides stale position",popup.hidden,true);
events.mouseover({target:a,clientX:40,clientY:60}); wins.resize();check("resize hides",popup.hidden,true);
doc.activeElement=b; events.pointerdown({}); events.focusin({target:b});check("focusin after pointerdown does not open",popup.hidden,true);
events.keydown({key:"Tab"}); doc.activeElement=b; events.focusin({target:b});check("keyboard Tab focus opens",[popup.hidden,popup.innerHTML],[false,"updated B"]);
doc.activeElement=null;mutate([{target:{}}]);check("lost focus after SSE hides",popup.hidden,true);
events.keydown({key:"Tab"}); doc.activeElement=b; events.focusin({target:b});check("Tab opens before blur",popup.hidden,false);
wins.blur();check("win blur hides",popup.hidden,true);
events.focusin({target:b});check("window reactivation focusin does not reopen",popup.hidden,true);
var focused = true, hovered = true, focusVis = false;
doc.hidden = false;
doc.hasFocus = function () { return focused; };
b.matches = function (sel) { return sel === ":focus-visible" ? focusVis : sel === ":hover" ? hovered : false; };
events.keydown({key:"Tab"}); events.focusin({target:b});check("non-focus-visible focusin does not open",popup.hidden,true);
events.keydown({key:"Tab"}); focusVis = true; events.focusin({target:b});check("focus-visible Tab focusin opens",popup.hidden,false);
events.pointerdown({}); focusVis = false; events.focusin({target:b});check("pointer click focusin stays closed",popup.hidden,true);
hit=b; hovered=true; events.mouseover({target:b,clientX:40,clientY:60});check("hovered mouseover opens",popup.hidden,false);
hovered=false; mutate([{target:{}}]);check("MutationObserver hides when !matches(:hover)",popup.hidden,true);
hovered=true; events.mouseover({target:b,clientX:40,clientY:60});check("reopens while hovered",popup.hidden,false);
focused=false; mutate([{target:{}}]);check("MutationObserver hides when !hasFocus()",popup.hidden,true);
events.mouseover({target:b,clientX:40,clientY:60});check("mouseover ignored when !hasFocus()",popup.hidden,true);
focused=true; hovered=false; events.mouseover({target:b,clientX:40,clientY:60});check("mouseover ignored when !matches(:hover)",popup.hidden,true);
hovered=true; events.mouseover({target:b,clientX:40,clientY:60});check("hovered opens before visibility hide",popup.hidden,false);
doc.hidden=true; events.visibilitychange();check("visibilitychange hides when doc.hidden",popup.hidden,true);
doc.hidden=false; delete b.matches; delete doc.hasFocus;
	// An agent with no direct source must not borrow its child's/parent's template.
	var orphan=anchor("orphan","nested");orphan.children=[];hit=orphan;events.mouseover({target:orphan,clientX:40,clientY:60});check("no direct source stays closed",popup.hidden,true);
	if(bad.length) console.log(bad.join("\n"));
	`)
}
