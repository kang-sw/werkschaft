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
E.prototype.matches=function(s){return is(this,s);};
Object.defineProperty(E.prototype,'parentElement',{get:function(){return this.parent;}});
Object.defineProperty(E.prototype,'tagName',{get:function(){return this.tag.toUpperCase();}});
var storage={};
window.document=document;
// The cases call the kit's toggle themselves; the queued synthetic event is inert.
window.setTimeout=function(){};
window.localStorage={getItem:function(k){return Object.prototype.hasOwnProperty.call(storage,k)?storage[k]:null;},setItem:function(k,v){storage[k]=v;},removeItem:function(k){delete storage[k];}};
document.documentElement.setAttribute('data-wb-reply','session-a');
document.on={};document.addEventListener=function(k,fn){(document.on[k]||(document.on[k]=[])).push(fn);};
function fixture(panel,entry,older){
  // An earlier version is a sibling row written before the latest one.
  root=parse('<div class="wb-history">'+(older?'<article class="wb-entry panel historical" data-panel="'+panel+'" data-entry="'+older+'"><div class="entry-panel" data-key="entry:'+older+':history"><button type="button" class="entry-panel-head" aria-expanded="false">old recap</button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="false">fold</button></span><div class="entry-body" hidden>old body</div></div></article><div class="wb-entry system" data-entry="e99"></div>':'')+'<article class="wb-entry panel" data-panel="'+panel+'" data-entry="'+entry+'"><div class="entry-panel" id="'+panel+'" data-key="entry:'+entry+'" data-open><button type="button" class="entry-panel-head" aria-expanded="true"><span class="pmark">mail</span>recap<span class="wb-panel-updated" hidden>UPDATED</span></button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true">fold</button></span><div class="entry-body">body</div></div></article></div>');
  return root.querySelector('.entry-panel[id]');
}
function pending(p){return !p.querySelector('.wb-panel-updated').hidden;}
function click(p,control){document.on.click.at(-1)({type:'click',target:p.querySelector(control||'.pchev'),preventDefault:function(){}});}
function userOpen(kit,p){click(p);return kit.toggle(p);}
function userFold(kit,p){click(p);return kit.toggle(p);}
// The head and the chevron announce one shared state, and the body follows it.
function disclosure(p){return [isPanelOpen(p),p.querySelector('.entry-panel-head').getAttribute('aria-expanded'),p.querySelector('.pchev').getAttribute('aria-expanded'),p.querySelector('.entry-body').hidden];}
function saved(){return JSON.parse(storage['ws.whiteboard.panels.v2']||'[]');}
` + source[helpersStart:helpersEnd] + source[start:end] + `
// Pre-v2 records mixed auto-captured server defaults with reader folds.
storage['ws.whiteboard.panels']=JSON.stringify([{key:'session-a/p1',folded:true,read:'e1',seen:'e1'}]);
storage['ws.dashboard.panelshut']=JSON.stringify(['session-a/entry:e1']);
var kit=panelStateKit(window), p=fixture('p1','e1');
check('legacy v1 records are dropped once',storage['ws.whiteboard.panels'],undefined);
check('legacy auto-captured fold is ignored; default open stands',[kit.restore(p),isPanelOpen(p),pending(p)],[true,true,false]);
check('first sight writes no record',saved().length,0);
setPanelOpen(p,false);check('a programmatic fold is not a reader choice',kit.toggle(p),false);
check('programmatic fold writes nothing',saved().length,0);
p=fixture('p1','e1');setPanelOpen(p,false);kit.restore(p);
check('a server-closed panel stays as served and unrecorded',[isPanelOpen(p),saved().length],[false,0]);
check('capture never records a server-closed panel',[kit.capture(root).length,saved().length],[0,0]);
p=fixture('p1','e1');kit.restore(p);
check('explicit fold control fold is accepted',userFold(kit,p),true);
check('a fold syncs head, chevron and body',disclosure(p),[false,'false','false',true]);
check('explicit fold persists',saved().map(function(r){return [r.key,r.folded];}),[['session-a/p1',true]]);
for(var i=0;i<5;i++){
  p=fixture('p1','e1');kit.restore(p);
  check('stable entry unrelated update '+i+' stays folded without false update',[isPanelOpen(p),pending(p)],[false,false]);
}
p=fixture('p1','e2','e1');kit.restore(p);
check('same pN new eN stays folded and visibly updated',[isPanelOpen(p),pending(p)],[false,true]);
setPanelOpen(p,true);check('transient graft open is not reader acknowledgement',kit.toggle(p),false);
kit.restore(p);check('transient graft toggle cannot clear unread mark',[isPanelOpen(p),pending(p)],[false,true]);
var snapshot=kit.capture(root);
check('capture carries the reader choice',snapshot.map(function(r){return [r.key,r.folded];}),[['session-a/p1',true]]);
kit=panelStateKit(window);p=fixture('p1','e2','e1');kit.restore(p);
check('reload preserves pending fold and badge',[isPanelOpen(p),pending(p)],[false,true]);
p=fixture('p1','e3','e2');kit.restore(p);
check('repeated republish remains pending until actual open',[isPanelOpen(p),pending(p)],[false,true]);
check('dedicated fold control open is accepted',userOpen(kit,p),true);
check('an open syncs head, chevron and body',disclosure(p),[true,'true','true',false]);
check('actual open clears badge exactly once',[isPanelOpen(p),pending(p)],[true,false]);
kit=panelStateKit(window);p=fixture('p1','e3','e2');kit.restore(p);
check('acknowledgement survives reload',[isPanelOpen(p),pending(p)],[true,false]);
var fresh=fixture('p2','e4');kit.restore(fresh);
check('unrelated new pN keeps default, not another panel fold',[isPanelOpen(fresh),pending(fresh)],[true,false]);

// An explicit unfold of a server-folded panel persists too.
var shut=fixture('p3','e6','e5');setPanelOpen(shut,false);kit.restore(shut);
check('explicit unfold of a server-folded panel is accepted',userOpen(kit,shut),true);
kit=panelStateKit(window);shut=fixture('p3','e6','e5');setPanelOpen(shut,false);kit.restore(shut);
check('explicit unfold survives reload over the server fold',isPanelOpen(shut),true);
var historical=root.querySelector('.historical .entry-panel');setPanelOpen(historical,true);
check('historical-version fold is not the current identity record',kit.restore(historical),false);
check('historical manual choice remains independent',isPanelOpen(historical),true);
// Navigation opens acknowledge an existing choice but never create one.
var nav=fixture('p6','e12');setPanelOpen(nav,false);kit.restore(nav);kit.opened(nav);
check('deep-link open of an unrecorded panel writes no record',[isPanelOpen(nav),saved().some(function(r){return r.key==='session-a/p6';})],[true,false]);
p=fixture('p1','e3');kit.restore(p);userFold(kit,p);p=fixture('p1','e7','e3');kit.restore(p);
check('folded panel republished is pending',[isPanelOpen(p),pending(p)],[false,true]);
kit.opened(p);
check('explicit deep-link open acknowledges the actual current panel',[isPanelOpen(p),pending(p),saved().find(function(r){return r.key==='session-a/p1';}).folded],[true,false,false]);

// The mail mark is header body: it opens a closed panel as a reader choice.
var marked=fixture('p7','e13');setPanelOpen(marked,false);kit.restore(marked);click(marked,'.pmark');
check('mail mark opens a closed panel and records it unfolded',[isPanelOpen(marked),kit.toggle(marked),saved().find(function(r){return r.key==='session-a/p7';}).folded],[true,true,false]);
// On an open panel it only scrolls: no fold, no new choice.
var scrolled=0;globalThis.getComputedStyle=function(){return {overflowY:'auto',paddingTop:'0',getPropertyValue:function(){return '';}};};
E.prototype.getBoundingClientRect=function(){return {top:0};};E.prototype.scrollTo=function(){scrolled++;};
var records7=JSON.stringify(saved());click(marked,'.pmark');
check('mail mark on an open panel scrolls without folding',[isPanelOpen(marked),scrolled,JSON.stringify(saved())===records7],[true,1,true]);

// Old entry-key-only snapshots were whole-DOM states, not reader choices.
var oldSnapshotPanel=fixture('p4','e9','e8');
kit.snapshot(root,{folds:[['entry:e8',false]]});kit.restore(oldSnapshotPanel);
check('legacy entry-key snapshot is ignored',[isPanelOpen(oldSnapshotPanel),pending(oldSnapshotPanel)],[true,false]);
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
