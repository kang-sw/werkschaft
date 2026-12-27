package wswhiteboard

import (
	"os/exec"
	"strings"
	"testing"
)

func TestPanelIdentityFoldAndUnreadBadgeUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	asset, err := whiteboardTestAsset("stream.js")
	if err != nil {
		t.Fatal(err)
	}
	source := string(asset)
	start, end := strings.Index(source, "  function panelStateKit(win)"), strings.Index(source, "\n  var kit = viewKit(window);")
	if start < 0 || end <= start {
		t.Fatal("shared panel state factory missing")
	}
	// The factory reads disclosure state through the shared panel helpers.
	helpersStart, helpersEnd := strings.Index(source, "  function isPanelOpen(p)"), strings.Index(source, "  window.wbPanel = ")
	if helpersStart < 0 || helpersEnd <= helpersStart {
		t.Fatal("shared panel disclosure helpers missing")
	}
	script := `var BOARD = '';` + formPrelude + `
E.prototype.matches=function(s){var self=this;return s.split(',').some(function(p){return one(self,p.trim());});};
Object.defineProperty(E.prototype,'parentElement',{get:function(){return this.parent;}});
Object.defineProperty(E.prototype,'tagName',{get:function(){return this.tag.toUpperCase();}});
Object.defineProperty(E.prototype,'open',{get:function(){return this.hasAttribute('open');},set:function(v){if(v)this.setAttribute('open','');else this.removeAttribute('open');}});
var storage={};
window.document=document;
window.localStorage={getItem:function(k){return Object.prototype.hasOwnProperty.call(storage,k)?storage[k]:null;},setItem:function(k,v){storage[k]=v;},removeItem:function(k){delete storage[k];}};
document.documentElement.setAttribute('data-wb-reply','session-a');
document.on={};document.addEventListener=function(k,fn){(document.on[k]||(document.on[k]=[])).push(fn);};
function fixture(panel,entry,older){
  // An earlier version is a sibling row written before the latest one.
  root=parse('<div class="wb-history">'+(older?'<article class="wb-entry panel historical" data-panel="'+panel+'" data-entry="'+older+'"><details class="entry-panel" data-key="entry:'+older+':history"><summary>old recap</summary></details></article><div class="wb-entry system" data-entry="e99"></div>':'')+'<article class="wb-entry panel" data-panel="'+panel+'" data-entry="'+entry+'"><details class="entry-panel" id="'+panel+'" data-key="entry:'+entry+'" open><summary><span class="pmark" role="button" tabindex="0">mail</span>recap<span class="wb-panel-updated" hidden>UPDATED</span><span class="pchev" role="button" tabindex="0">fold</span></summary></details></article></div>');
  return root.querySelector('.entry-panel[id]');
}
function pending(p){return !p.querySelector('.wb-panel-updated').hidden;}
function click(p,control){document.on.click.at(-1)({type:'click',target:p.querySelector(control||'.pchev'),preventDefault:function(){}});}
function userOpen(kit,p){click(p);return kit.toggle(p);}
function userFold(kit,p){click(p);return kit.toggle(p);}
function saved(){return JSON.parse(storage['ws.whiteboard.panels.v2']||'[]');}
` + source[helpersStart:helpersEnd] + source[start:end] + `
// Pre-v2 records mixed auto-captured server defaults with reader folds.
storage['ws.whiteboard.panels']=JSON.stringify([{key:'session-a/p1',folded:true,read:'e1',seen:'e1'}]);
storage['ws.dashboard.panelshut']=JSON.stringify(['session-a/entry:e1']);
var kit=panelStateKit(window), p=fixture('p1','e1');
check('legacy v1 records are dropped once',storage['ws.whiteboard.panels'],undefined);
check('legacy auto-captured fold is ignored; default open stands',[kit.restore(p),p.open,pending(p)],[true,true,false]);
check('first sight writes no record',saved().length,0);
p.open=false;check('a programmatic fold is not a reader choice',kit.toggle(p),false);
check('programmatic fold writes nothing',saved().length,0);
p=fixture('p1','e1');p.open=false;kit.restore(p);
check('a server-closed panel stays as served and unrecorded',[p.open,saved().length],[false,0]);
check('capture never records a server-closed panel',[kit.capture(root).length,saved().length],[0,0]);
p=fixture('p1','e1');kit.restore(p);
check('explicit fold control fold is accepted',userFold(kit,p),true);
check('explicit fold persists',saved().map(function(r){return [r.key,r.folded];}),[['session-a/p1',true]]);
for(var i=0;i<5;i++){
  p=fixture('p1','e1');kit.restore(p);
  check('stable entry unrelated update '+i+' stays folded without false update',[p.open,pending(p)],[false,false]);
}
p=fixture('p1','e2','e1');kit.restore(p);
check('same pN new eN stays folded and visibly updated',[p.open,pending(p)],[false,true]);
p.open=true;check('transient graft open is not reader acknowledgement',kit.toggle(p),false);
kit.restore(p);check('transient graft toggle cannot clear unread mark',[p.open,pending(p)],[false,true]);
var snapshot=kit.capture(root);
check('capture carries the reader choice',snapshot.map(function(r){return [r.key,r.folded];}),[['session-a/p1',true]]);
kit=panelStateKit(window);p=fixture('p1','e2','e1');kit.restore(p);
check('reload preserves pending fold and badge',[p.open,pending(p)],[false,true]);
p=fixture('p1','e3','e2');kit.restore(p);
check('repeated republish remains pending until actual open',[p.open,pending(p)],[false,true]);
check('dedicated fold control open is accepted',userOpen(kit,p),true);
check('actual open clears badge exactly once',[p.open,pending(p)],[true,false]);
kit=panelStateKit(window);p=fixture('p1','e3','e2');kit.restore(p);
check('acknowledgement survives reload',[p.open,pending(p)],[true,false]);
var fresh=fixture('p2','e4');kit.restore(fresh);
check('unrelated new pN keeps default, not another panel fold',[fresh.open,pending(fresh)],[true,false]);

// An explicit unfold of a server-folded panel persists too.
var shut=fixture('p3','e6','e5');shut.open=false;kit.restore(shut);
check('explicit unfold of a server-folded panel is accepted',userOpen(kit,shut),true);
kit=panelStateKit(window);shut=fixture('p3','e6','e5');shut.open=false;kit.restore(shut);
check('explicit unfold survives reload over the server fold',shut.open,true);
var historical=root.querySelector('.historical .entry-panel');historical.open=true;
check('historical-version fold is not the current identity record',kit.restore(historical),false);
check('historical manual choice remains independent',historical.open,true);
// Navigation opens acknowledge an existing choice but never create one.
var nav=fixture('p6','e12');nav.open=false;kit.restore(nav);kit.opened(nav);
check('deep-link open of an unrecorded panel writes no record',[nav.open,saved().some(function(r){return r.key==='session-a/p6';})],[true,false]);
p=fixture('p1','e3');kit.restore(p);userFold(kit,p);p=fixture('p1','e7','e3');kit.restore(p);
check('folded panel republished is pending',[p.open,pending(p)],[false,true]);
kit.opened(p);
check('explicit deep-link open acknowledges the actual current panel',[p.open,pending(p),saved().find(function(r){return r.key==='session-a/p1';}).folded],[true,false,false]);

// The mail mark is header body: it opens a closed panel as a reader choice.
var marked=fixture('p7','e13');marked.open=false;kit.restore(marked);click(marked,'.pmark');
check('mail mark opens a closed panel and records it unfolded',[marked.open,kit.toggle(marked),saved().find(function(r){return r.key==='session-a/p7';}).folded],[true,true,false]);
// On an open panel it only scrolls: no fold, no new choice.
var scrolled=0;globalThis.getComputedStyle=function(){return {overflowY:'auto',paddingTop:'0',getPropertyValue:function(){return '';}};};
E.prototype.getBoundingClientRect=function(){return {top:0};};E.prototype.scrollTo=function(){scrolled++;};
var records7=JSON.stringify(saved());click(marked,'.pmark');
check('mail mark on an open panel scrolls without folding',[marked.open,scrolled,JSON.stringify(saved())===records7],[true,1,true]);

// Old entry-key-only snapshots were whole-DOM states, not reader choices.
var oldSnapshotPanel=fixture('p4','e9','e8');
kit.snapshot(root,{folds:[['entry:e8',false]]});kit.restore(oldSnapshotPanel);
check('legacy entry-key snapshot is ignored',[oldSnapshotPanel.open,pending(oldSnapshotPanel)],[true,false]);
// A newer persisted acknowledgement outranks an older captured snapshot.
p=fixture('p1','e3','e2');kit=panelStateKit(window);kit.snapshot(root,{panels:snapshot});kit.restore(p);
check('stale snapshot cannot resurrect an acknowledged badge',pending(p),false);
if(bad.length)throw Error(bad.join('\n'));
`
	if out, err := nodeScript(node, script).CombinedOutput(); err != nil {
		t.Fatalf("panel identity: %v\n%s", err, out)
	}
}

func TestPanelUpdatedMarkIsProminentAndLatestOnly(t *testing.T) {
	st := streamFixture()
	for _, layout := range []Layout{LayoutFull} {
		out := markup(render(t, BuildView(st, ViewInput{Layout: layout, ReplyID: "r"})))
		if layout == LayoutFull {
			if strings.Count(out, `class="wb-panel-updated" hidden`) != 4 {
				t.Fatal("one initially hidden update mark per latest panel required")
			}
		} else {
			wantNone(t, out, `class="wb-panel-updated"`)
		}
	}
	css, err := whiteboardTestAsset("page.css")
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, string(css), `.wb-panel-updated {`, `border: 2px solid var(--wb-primary)`, `background: var(--wb-primary)`, `.wb-panel-pending > .entry-panel`)
}
