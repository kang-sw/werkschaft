// Explicit lazy-gap clicks over the shared classic-script DOM fixture.
const { test } = require('node:test');
const fs = require('node:fs');
const assert = require('node:assert/strict');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { readAssetSource } = require('../wsdashboard/testdata/asset-source.cjs');

const wb = __dirname;
const prelude = fs.readFileSync(path.join(wb, 'check_form_test.go'), 'utf8').split('const formPrelude = `')[1].split('`')[0];
const region = fs.readFileSync(path.join(wb, 'stream_lazy_target_test.go'), 'utf8').split('script := `')[1].split('` + cases')[0];
const [head, rest] = region.split('` + formPrelude + `');
const [mid, tail] = rest.split('` + string(encoded) + `');
const asset = readAssetSource('wswhiteboard', 'layout-phase.js') + '\n' + readAssetSource('wswhiteboard', 'stream.js').replace('var kit = viewKit(window);', 'var kit = window.historyKit;')
  .replace('window.wbHistory = {', `window.rangeTest = {progress:progressBatch, localLoad:load, button:gapButtonAt, load:rangeLoad, page:rangePage, fill:rangeFillGap, reset:rangeReset, entry:entryLoad, hydrate:enqueueHydrate, resume:resume, rangeHold:rangeHold, pageSettle:pageSettle, busy:function(g){return rangeBusy.has(g);}, stamp:function(s){imageStamp=s;}, epoch:function(){historyEpoch++;}, parked:function(){return resumeActions.length;}};
  window.wbHistory = {`);
const harness = head + prelude + ('window.setTimeout=function(fn){return setImmediate(fn);};window.clearTimeout=clearImmediate;\n' + mid).replace('window.historyKit = {', 'window.historyKit = {visible:function(){return false;},') + JSON.stringify(asset) + tail + `
var ranges=[];
window.wbHistoryRange=function(query){return new Promise((resolve,reject)=>ranges.push({query:query,resolve:resolve,reject:reject}));};
var keep=window.historyKit.keep;window.historyKit.keep=function(){var k=keep.apply(this,arguments);k.visible=function(){return false;};return k;};
function lgap(after,before,count){return '<div class="history-gap" data-lazy data-after="'+after+'" data-before="'+before+'" data-count="'+count+'" data-from="" data-to=""><span class="gap-label"></span><span class="gap-range"></span><button data-load="up"></button><button data-load="down" hidden></button><template data-history-gap></template></div>';}
function lsec(name,after,before,count,rows){return '<section class="topic" data-topic="'+name+'"><div class="wb-history" data-history="'+name+'"><div class="history-live">'+lgap(after,before,count)+(rows||row(before))+'</div></div></section>';}
function fsec(name,n){return '<section class="topic" data-topic="'+name+'"><div class="wb-history" data-history="'+name+'"><div class="history-live">'+gap(false,row(n-3)+row(n-2)+row(n-1))+row(n)+'</div></div></section>';}
function lrows(from,to){var s='';for(var i=from;i<=to;i++)s+=row(i);return s;}
function topicOf(name){return root.querySelectorAll('section.topic').find(s=>s.getAttribute('data-topic')===name);}
function fold(a,b){var s='<div class="timeline-row" data-row="e'+a+'" data-count="'+(b-a+1)+'" data-from="c'+a+'" data-to="c'+b+'"><details class="system-run" data-key="system:e'+a+'" data-history-anchor="e'+a+'"><summary><span class="rl"></span><span class="lbl"></span></summary>';for(var i=a;i<=b;i++)s+='<article class="wb-entry system" data-entry="e'+i+'" id="e'+i+'"><div class="entry-line"><time class="entry-at">c'+i+'</time></div></article>';return s+'</details></div>';}
function full(name,live){return '<section class="topic" data-topic="'+name+'"><div class="wb-history" data-history="'+name+'"><div class="history-live">'+live+'</div></div></section>';}
function entryIds(sec){var out=sec.querySelectorAll('.wb-entry[data-entry]').map(e=>e.getAttribute('data-entry'));sec.querySelectorAll('template').forEach(t=>t.content&&t.content.querySelectorAll('.wb-entry[data-entry]').forEach(e=>out.push(e.getAttribute('data-entry'))));return out;}
function notOnce(sec,a,b){var got=entryIds(sec),out=[];for(var i=a;i<=b;i++){var n=got.filter(x=>x==='e'+i).length;if(n!==1)out.push('e'+i+'x'+n);}return out;}
function foldOf(r){var f=r.querySelector('details.system-run');return [r.getAttribute('data-row'),r.getAttribute('data-count'),r.getAttribute('data-from'),r.getAttribute('data-to'),f.getAttribute('data-key'),f.getAttribute('data-history-anchor'),f.querySelector('.lbl').textContent,f.querySelectorAll('.wb-entry').length];}
function heldRows(g){var t=g.querySelector('template');return t?Array.from(t.content.children):[];}
var api=window.rangeTest, warnings=[];
console.warn=function(){warnings.push(Array.from(arguments).join(' '));};
function setup(after,before,count,rows){root=templates(parse(lsec('a',after,before,count,rows)));window.wbHistory.init(root);var h=root.querySelector('.wb-history');h._wbRangeAuto=true;h._wbHistoryFilling=false;return [h,h.querySelector('.history-gap')];}
function answer(html,first,last,remaining){return {topic:'a',rows_html:html,first_seq:first,last_seq:last,remaining:remaining,incarnation:document.documentElement.getAttribute('data-board-incarnation')||''};}
function done(){scriptDone=true;if(bad.length)throw Error(bad.join('\\n'));}
`;

function runCase(name, body) {
  const r = spawnSync(process.execPath, ['-'], { input: harness + body + '\n})().catch(e=>{console.error(e);process.exitCode=1;});', encoding: 'utf8', timeout: 60000 });
  assert.equal(r.status, 0, name + '\n' + r.stdout + r.stderr);
}

test('multi-ask turns load via a range page and a narrowed complete gap', () => {
  runCase('asks', `(async function(){
  var asks='<div class="timeline-row" data-row="e2" data-count="1"><article class="wb-entry system timeline-ask" data-entry="e2" id="e2"></article><article class="wb-entry system timeline-ask" data-entry="ask:1" id="item-1"></article><article class="wb-entry system timeline-ask" data-entry="ask:2" id="item-2"></article></div>';
  var [h,g]=setup(0,10,9);await drain();
  api.load(h,g,'up');ranges[0].resolve(answer(asks,2,2,1));await drain();
  check('page admits all siblings',entryIds(h),['e2','ask:1','ask:2','e10']);
  check('no refusal',warnings,[]);
  [h,g]=setup(0,10,9);await drain();ranges=[];
  api.page(h,g,true,50);ranges[0].resolve(answer(row(8),8,8,7));await drain();
  check('automatic narrows before',g.getAttribute('data-before'),'8');
  check('complete answer fills',api.fill(g,templates(parse(full('a',asks+row(8)+row(10))))),1);
  check('complete admits asks once',entryIds(h).filter(x=>x.startsWith('ask:')),['ask:1','ask:2']);
  // An already visible ask is not duplicated by its co-located sibling.
  [h,g]=setup(0,10,9,'<article class="wb-entry" data-entry="ask:1"></article>'+row(10));await drain();
  api.fill(g,templates(parse(full('a',asks))));
  check('existing ask retained once',entryIds(h).filter(x=>x==='ask:1').length,1);
  done();`);
});

test('failed fallback permits repeated range clicks and clears loading', () => {
  runCase('retry', `(async function(){
  var pair='<div class="timeline-row" data-row="e2"><article class="wb-entry" data-entry="e2"></article><article class="wb-entry" data-entry="e3"></article></div>';
  var [h,g]=setup(0,10,9,row(3)+row(10));await drain();
  for(var i=0;i<2;i++){
    check('retry starts range',api.load(h,g,'up'),true);
    ranges[i].resolve(answer(pair,2,3,7));await drain();
    requests[i].resolve([]);await drain();
    check('failed fallback idle',[api.busy(g),g.hasAttribute('data-loading'),g.hasAttribute('data-lazy')],[false,false,true]);
  }
  done();`);
});

test('explicit range completion survives withheld frames on a visible page', () => {
  runCase('withheld', `(async function(){
  var [h,g]=setup(0,10,9);await drain();
  var timers=[];window.requestAnimationFrame=function(){return 900;};
  window.setTimeout=function(fn){timers.push(fn);return timers.length;};
  api.load(h,g,'up');ranges[0].resolve(answer(row(2),2,2,7));await drain();
  check('timer armed',timers.length>0,true);
  timers.splice(0).forEach(fn=>fn());await drain();
  check('applied without frame',[!!root.querySelector('[id="e2"]'),api.busy(g),g.hasAttribute('data-loading')],[true,false,false]);
  done();`);
});

test('explicit complete hydration bypasses paused automatic slices', () => {
  runCase('hydrate', `(async function(){
  var [h,g]=setup(0,10,9);await drain();
  document.documentElement.setAttribute('data-animation-paused','');
  window.requestAnimationFrame=function(){return 900;};
  var completed=0;
  var result=await api.hydrate(h.closest('.topic'),[{name:'a',html:full('a',row(2)+row(10))}],null,function(){completed++;},{immediate:true});
  check('explicit settled',[result,completed,g.hasAttribute('data-lazy')],[1,1,false]);
  done();`);
});

test('pointer focus keeps the load button stationary while keyboard focus navigates', () => {
  runCase('focus', `(async function(){
  var [h,g]=setup(0,10,9);await drain();
  var b=g.querySelector('[data-load]'),moves=0;
  document.elementFromPoint=function(){return document.documentElement;};
  window.historyKit.jump=function(){moves++;};
  fire(b,'pointerdown',{target:b,bubbles:true});fire(b,'focusin',{target:b,bubbles:true});
  check('pointer focus no navigation',moves,0);
  fire(b,'keydown',{target:b,key:'Tab',bubbles:true});fire(b,'focusin',{target:b,bubbles:true});
  check('keyboard focus navigates',moves,1);
  done();`);
});

test('rangeHold uses scrolling injected scroller without getComputedStyle and falls back when non-scrolling', () => {
  runCase('rangeHold-cache', `(async function(){
  var styleCalls=0;
  globalThis.getComputedStyle=window.getComputedStyle=function(el){styleCalls++;return {overflowY:el&&el._oy||'visible'};};
  var doc=document.scrollingElement||document.documentElement;
  doc.scrollTop=15;doc.scrollHeight=2000;doc.clientHeight=800;
  var realParent={scrollHeight:900,clientHeight:400,scrollTop:10,_oy:'auto',parentElement:doc};
  var injected={scrollHeight:1000,clientHeight:400,scrollTop:50,_oy:'auto',parentElement:doc};
  var anchor={isConnected:true,parentElement:realParent,getBoundingClientRect:function(){return {top:120};}};
  // rangeHold returns the scroll move for the caller's write step (null when
  // nothing moves or the board writer took it).
  function hold(a,t,s){var w=api.rangeHold(a,t,s);if(w)w();return w;}
  hold(anchor,100,injected);
  check('cache hit skips getComputedStyle and scrolls injected',[styleCalls,injected.scrollTop,realParent.scrollTop],[0,70,10]);
  var ownerSet=null;
  window.WsBoardScroll={owns:function(el){return el===injected;},set:function(v,reason,opt){ownerSet=[v,reason,opt];}};
  hold(anchor,100,injected);
  check('WsBoardScroll owner routing preserved',[styleCalls,ownerSet],[0,[90,'geometry',{force:true}]]);
  window.WsBoardScroll=null;
  var nonScrolling={scrollHeight:400,clientHeight:400,scrollTop:50,_oy:'auto',parentElement:doc};
  styleCalls=0;
  hold(anchor,100,nonScrolling);
  check('non-scrolling injected falls back to parent walk',[styleCalls>0,nonScrolling.scrollTop,realParent.scrollTop],[true,50,30]);
  var bcol={scrollHeight:400,clientHeight:400,scrollTop:0,_oy:'auto',parentElement:doc};
  var docAnchor={isConnected:true,parentElement:bcol,getBoundingClientRect:function(){return {top:120};}};
  styleCalls=0;
  hold(docAnchor,100,bcol);
  check('board-only non-scrolling bcol falls back to document',[styleCalls,bcol.scrollTop,doc.scrollTop],[0,0,35]);
  done();`);
});

test('board pageSettle hands a board-only document hold to the caller and skips it while a landing owns the place', () => {
  runCase('board-settle-doc-hold', `(async function(){
  globalThis.getComputedStyle=window.getComputedStyle=function(el){return {overflowY:el&&el._oy||'visible'};};
  var doc=document.scrollingElement||document.documentElement;
  doc.scrollTop=0;doc.scrollHeight=2000;doc.clientHeight=800;
  // A board-only page: #bcol does not scroll, the document does.
  var bcol={scrollHeight:400,clientHeight:400,scrollTop:0,_oy:'auto',parentElement:doc};
  var anchor={isConnected:true,parentElement:bcol,getBoundingClientRect:function(){return {top:120};}};
  var dest=null,sets=0;
  window.WsBoardScroll={owns:function(el){return el===bcol;},set:function(){sets++;},destination:function(){return dest;}};
  window.historyKit.keep=function(){return {apply:function(){}};};
  function held(){return {board:true,inspect:{scroller:bcol},chain:{to:0,settled:false},anchor:anchor,top:100};}
  var w=api.pageSettle(held(),{});
  check('board settle returns the document hold unapplied',[typeof w,doc.scrollTop,sets],['function',0,0]);
  w();
  check('the returned write scrolls the document by the residual',doc.scrollTop,20);
  dest={key:'t:landed'};doc.scrollTop=0;
  check('a landing destination skips the row hold',[api.pageSettle(held(),{}),doc.scrollTop],[null,0]);
  done();`);
});
