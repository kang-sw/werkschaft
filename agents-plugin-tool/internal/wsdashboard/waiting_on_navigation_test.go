//go:build browser

package wsdashboard

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWaitingOnTopicFilterReveal(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	runNode(t, "waiting-on topic filter reveal", "var CARDS = "+string(cards)+";\n"+cardsDOM+`
var A,B,deferred,landed=0;
boot({},function(){
 A=topic('a',100);A.setAttribute('data-state','waiting');A.setAttribute('data-waiting-ready','true');
 B=topic('b',90);B.setAttribute('data-state','discussing');return [A,B];
},{toolbar:{filter:function(run){deferred=run;}}});
var radio=function(v){return page.W.toolbar().querySelector('.board-state-inline [data-filter="'+v+'"]');};
radio('waiting').fire('click',{});deferred();
check('ready remains in waiting filter',[A.hasAttribute('data-state-filtered'),radio('waiting').querySelector('.board-state-count').textContent],[false,'1']);
radio('discussing').fire('click',{});deferred();
page.board.fire('click',{target:A.querySelector('.topic-state'),preventDefault:function(){}});
page.W.revealTopic(A,function(){landed++;check('visible and unfolded before geometry',[A.hasAttribute('data-state-filtered'),A.getAttribute('data-size')],[false,'base']);});
check('overview restores before reveal callback',[landed,A.hasAttribute('data-state-filtered')],[0,true]);
deferred();
check('hidden target resets filter to all',[landed,radio('all').getAttribute('aria-checked'),page.store['cards.state-filter']],[1,'true','all']);
page.W.revealTopic(A,function(){landed++;});
check('already visible target reveals synchronously',landed,2);
var saved=page.store['cards.state-filter'];
page.W.revealTopic(topic('outside',1),function(){landed++;});
check('foreign target cannot reset filter or call geometry',[landed,page.store['cards.state-filter']],[2,saved]);
process.stdout.write(bad.join('\n'));
`)
}

func TestBoardJumpHoldsFilteredTopicAcrossReveal(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := whiteboardBridgeFunctions(t, string(mustAsset(t, "dashboard.js")), "boardJump", "topicKey")
	dashboard := string(mustAsset(t, "dashboard.js"))
	wiringStart := strings.Index(dashboard, "onSessionReset(cancelBoardJump);")
	if wiringStart < 0 {
		t.Fatal("dashboard.js has no cancelBoardJump session-reset registration")
	}
	visibilityRel := strings.Index(dashboard[wiringStart:], "doc.addEventListener(\"visibilitychange\", function () {")
	if visibilityRel < 0 {
		t.Fatal("dashboard.js has no cancelBoardJump visibilitychange registration")
	}
	visibilityStart := wiringStart + visibilityRel
	lineEndRel := strings.IndexByte(dashboard[visibilityStart:], '\n')
	if lineEndRel < 0 {
		lineEndRel = len(dashboard) - visibilityStart
	}
	cancelWiring := dashboard[wiringStart : visibilityStart+lineEndRel]
	runNode(t, "board jump reveal hold", `
var BoardViewport = { beginUpdate: function () { return {}; }, commitUpdate: function () {} };
var bad=[],log=[],pending=[],held=0,fail=null,selectFail=null,syncReveal=false,skipReveal=false,throwSelect=false,targets={},lookups=0;
var doc={body:{classList:{contains:function(){return false;}},},hidden:false,listeners:{}};
doc.addEventListener=function(name,fn){(this.listeners[name]||(this.listeners[name]=[])).push(fn);};
var windowListeners={};
var window={addEventListener:function(name,fn){(windowListeners[name]||(windowListeners[name]=[])).push(fn);},WsCards:{revealTopic:function(n,after){
  if(fail)throw fail;log.push('reveal:'+n.name);
  if(skipReveal)return;
  if(syncReveal){after();return;}
  pending.push(after);
}},
  WsBoardAnchor:{owner:function(){return {};},select:function(){log.push('select:held='+held);if(throwSelect)throw selectFail;}}};
function onSessionReset(fn){(window.sessionResets||(window.sessionResets=[])).push(fn);}
function onSessionBoot(){}
function watchMockupFrames(){}
function fire(list,name,event){(list[name]||[]).slice().forEach(function(fn){fn(event||{});});}
function fireWindow(name){fire(windowListeners,name,{});}
function fireDoc(name){fire(doc.listeners,name,{});}
var grid=null,tkApi=null;
function check(label,got,want){if(JSON.stringify(got)!==JSON.stringify(want))bad.push(label+': '+JSON.stringify(got));}
var topic={nodeType:1,tagName:'SECTION',classList:{contains:function(c){return c==='topic';}},
  hasAttribute:function(k){return k==='data-topic'||k==='data-state-filtered';},getAttribute:function(){return 'dest';}};
function entry(name){return {id:'e1',name:name,owned:true,isConnected:true,parentNode:null,
  closest:function(s){return s==='section.topic[data-topic]'?topic:null;},
  scrollIntoView:function(){log.push('scroll:'+name);}};}
function $(id){lookups++;return targets[id];}
function inBoard(n){return !!n&&n.owned;}
function boardBoxes(){return [];}
function boardQ(){return [];}
// Mirrors the real release: repeated calls are no-ops.
function virtualHoldTarget(k){
  held++;log.push('hold:'+k);var done=false;
  return function(){if(done)return;done=true;held--;log.push('release:'+k);};
}
`+src+`
`+cancelWiring+`
function start(){log=[];pending=[];lookups=0;targets.e1=entry('a');boardJump('e1');}

start();
check('hold precedes reveal and outlasts a deferred callback',[log,held],[['hold:dest','reveal:a'],1]);
pending[0]();
check('release follows navigation',[log.slice(2),held],[['select:held=1','scroll:a','release:dest'],0]);

start();
cancelBoardJump();
check('cancel releases at once',[log,held],[['hold:dest','reveal:a','release:dest'],0]);
pending[0]();
check('cancelled callback is inert',[log.length,held],[3,0]);

start();
var stale=pending[0];
targets.e1=entry('b');boardJump('e1');
check('a new jump releases the old hold first',[log,held],[['hold:dest','reveal:a','release:dest','hold:dest','reveal:b'],1]);
stale();
check('stale callback leaves the new hold',[log.length,held],[5,1]);
pending[1]();
check('new jump lands and releases',[log.slice(5),held],[['select:held=1','scroll:b','release:dest'],0]);

log=[];fail=new Error('boom');var thrown=null;
try{boardJump('e1');}catch(e){thrown=e;}
check('synchronous throw propagates and releases',[thrown===fail,log,held],[true,['hold:dest','release:dest'],0]);
fail=null;

start();
targets.e1.isConnected=false;targets.e1=entry('b');
pending[0]();
check('detached target is looked up once more',[log,held],[['hold:dest','reveal:a','release:dest','hold:dest','reveal:b'],1]);
pending[1]();
check('retry lands on the connected target',[log.slice(5),held],[['select:held=1','scroll:b','release:dest'],0]);

start();
targets.e1.isConnected=false;targets.e1=entry('b');
pending[0]();
targets.e1.isConnected=false;
pending[1]();
check('a second detach ends the jump without recursion',[pending.length,log,held],[2,['hold:dest','reveal:a','release:dest','hold:dest','reveal:b','release:dest'],0]);

syncReveal=true;start();log.push('returned');
check('synchronous reveal releases before boardJump returns',[log,held],[['hold:dest','reveal:a','select:held=1','scroll:a','release:dest','returned'],0]);
syncReveal=false;

syncReveal=true;throwSelect=true;selectFail=new Error('select boom');log=[];pending=[];lookups=0;targets.e1=entry('a');var selectThrown=null;
try{boardJump('e1');}catch(e){selectThrown=e;}
check('callback throw propagates and finally releases',[selectThrown===selectFail,log,held],[true,['hold:dest','reveal:a','select:held=1','release:dest'],0]);
syncReveal=false;throwSelect=false;selectFail=null;

start();var beforeRetry=lookups;targets.e1.isConnected=false;delete targets.e1;pending[0]();
check('removed target retry does not acquire a second hold',[lookups,beforeRetry,log,held],[beforeRetry+1,beforeRetry,['hold:dest','reveal:a','release:dest'],0]);

skipReveal=true;start();
check('skipped callback leaves its hold active',[log,held],[['hold:dest','reveal:a'],1]);
cancelBoardJump();
check('cancel releases a skipped callback hold',[log,held],[['hold:dest','reveal:a','release:dest'],0]);
skipReveal=false;

start();
fireDoc('visibilitychange');
check('visible page keeps an active hold',held,1);
doc.hidden=true;fireDoc('visibilitychange');
check('hidden page cancels an active hold',held,0);doc.hidden=false;

start();fireWindow('pagehide');check('pagehide cancels an active hold',held,0);
start();fireWindow('popstate');check('popstate cancels an active hold',held,0);
start();fireDoc('close');check('close cancels an active hold',held,0);
start();window.sessionResets.slice().forEach(function(fn){fn();});check('session reset cancels an active hold',held,0);
process.stdout.write(bad.join('\\n'));
`)
}

func TestWaitingOnTopicFragmentBridge(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := whiteboardBridgeFunctions(t, string(mustAsset(t, "dashboard.js")), "boardJump")
	runNode(t, "waiting-on fragment bridge", `
var BoardViewport = { beginUpdate: function () { return {}; }, commitUpdate: function () {} };
var bad=[],loaded=[],scrolled=[],revealed=[],after;
var doc={body:{classList:{contains:function(){return false;}}}},grid=null,tkApi=null;
function check(label,got,want){if(JSON.stringify(got)!==JSON.stringify(want))bad.push(label+': '+JSON.stringify(got));}
var target={id:'topic-6162',tagName:'SECTION',owned:true,hasAttribute:function(k){return k==='data-topic';},closest:function(){return null;},scrollIntoView:function(){scrolled.push(this.id);}};
var targets={'topic-6162':target,'topic-6163':{id:'topic-6163',tagName:'DIV',owned:true},'topic-6164':{id:'topic-6164',tagName:'SECTION',owned:false}};
function $(id){return targets[id];}function inBoard(n){return !!n&&n.owned;}function boardBoxes(){return [{}];}
var window={WsCards:{unfoldTopic:function(n){revealed.push(n.id);},revealTopic:function(n,done){after=done;}},wbHistory:{loadTarget:function(root,id){loaded.push(id);return null;}}};
`+src+`
check('topic returns owned loaded section',boardJump('topic-6162')===target,true);
check('topic skips history materialization and waits for filter owner',[loaded,scrolled],[[],[]]);
after();check('filter owner precedes scroll',[revealed,scrolled],[['topic-6162'],['topic-6162']]);
['topic-6163','topic-6164','topic-ffff','topic-a','topic-61[x]','topic-61,body','topic-61/../','topic-zz'].forEach(boardJump);
check('invalid/missing/off-board/topic-shaped body anchors cannot scroll',[scrolled,loaded],[['topic-6162'],[]]);
process.stdout.write(bad.join('\n'));
`)
}
