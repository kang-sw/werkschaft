// Explicit lazy-gap clicks over the shared classic-script DOM fixture.
const { test } = require('node:test');
const fs = require('node:fs');
const assert = require('node:assert/strict');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { suiteBudgetMs } = require('../wstestutil/js/testwait.cjs');
const { readAssetSource } = require('../wsdashboard/testdata/asset-source.cjs');

const wb = __dirname;
const prelude = fs.readFileSync(path.join(wb, 'check_form_test.go'), 'utf8').split('const formPrelude = `')[1].split('`')[0];
const region = fs.readFileSync(path.join(wb, 'stream_lazy_target_test.go'), 'utf8').split('script := `')[1].split('` + cases')[0];
const [head, rest] = region.split('` + formPrelude + `');
const [mid, tail] = rest.split('` + string(encoded) + `');
const asset = readAssetSource('wswhiteboard', 'layout-phase.js') + '\n' + readAssetSource('wswhiteboard', 'stream.js').replace('var kit = viewKit(window);', 'var kit = window.historyKit;')
  .replace('window.wbHistory = {', `window.rangeTest = {tracked:function(){return activeWatches.size;},seeks:function(){return seeks.size;},protected:seekProtected,progress:progressBatch, localLoad:load, button:gapButtonAt, load:rangeLoad, page:rangePage, fill:rangeFillGap, reset:rangeReset, entry:entryLoad, hydrate:enqueueHydrate, resume:resume, rangeHold:rangeHold, pageSettle:pageSettle, busy:function(g){return rangeBusy.has(g);}, stamp:function(s){imageStamp=s;}, epoch:function(){historyEpoch++;}, parked:function(){return resumeActions.length;}, expand:expandFold, spacer:makeSpacer, unroll:restoreTokens, evicted:evictedEntries, cachedRow:function(token){return rowHTML.get(token);}, slots:function(){return [foldRunning,foldQueue.size];}};
  window.wbHistory = {`);
const harness = head + prelude + ('window.setTimeout=function(fn){return setImmediate(fn);};window.clearTimeout=clearImmediate;\n' + mid).replace('window.historyKit = {', 'window.historyKit = {visible:function(){return false;},') + JSON.stringify(asset) + tail + `
// One fixture row fills the window in single-page scheduler and hold cases.
const baseRect=E.prototype.getBoundingClientRect;
E.prototype.getBoundingClientRect=function(){
  return this.matches('.timeline-row')?{top:0,bottom:1000,height:1000}:baseRect.call(this);
};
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
// Each independent click fixture starts a session. Otherwise the last
// fixture's admitted IDs can start a restore before this click.
function freshHistory(html){
  window.wbHistory.reset();
  root=templates(parse(html));
  window.wbHistory.init(root);
  var h=root.querySelector('.wb-history');
  h._wbRangeAuto=true;h._wbHistoryFilling=false;
  return [h,h.querySelector('.history-gap')];
}
function setup(after,before,count,rows){return freshHistory(lsec('a',after,before,count,rows));}
function answer(html,first,last,remaining){return {topic:'a',rows_html:html,first_seq:first,last_seq:last,remaining:remaining,incarnation:document.documentElement.getAttribute('data-board-incarnation')||''};}
function done(){scriptDone=true;if(bad.length)throw Error(bad.join('\\n'));}
`;

function runCase(name, body) {
  const r = spawnSync(process.execPath, ['-'], { input: harness + body + '\n})().catch(e=>{console.error(e);process.exitCode=1;});', encoding: 'utf8', cwd: __dirname, timeout: suiteBudgetMs() });
  assert.equal(r.status, 0, name + '\n' + r.stdout + r.stderr);
}

// Eager system folds whose events also asked: CreatedRows ask siblings sit
// behind their durable entry and share its time.
const bundlePrelude = `
const BASE=Date.UTC(2026,11,28,4,0);
function mm(n){return (n<10?'0':'')+n;}
function timeOf(n){return '<time class="entry-at" data-at="'+(BASE+n*60000)+'" data-stamp="2026-12-28 04:'+mm(n)+'">04:'+mm(n)+'</time>';}
function askOf(n,i){return '<article class="wb-entry system timeline-ask" data-entry="ask:'+i+'" id="item-'+i+'">'+timeOf(n)+'</article>';}
function bfold(a,b,asks,orphan){var s='<div class="timeline-row" data-row="e'+a+'" data-count="'+(b-a+1)+'" data-from="04:'+mm(a)+'" data-to="04:'+mm(b)+'"><details class="system-run" data-key="system:e'+a+'" data-history-anchor="e'+a+'"><summary><span class="rl"></span><span class="lbl"></span></summary>'+(orphan?askOf(a,orphan):'');for(var i=a;i<=b;i++){s+='<article class="wb-entry system" data-entry="e'+i+'" id="e'+i+'">'+timeOf(i)+'</article>';((asks||{})[i]||[]).forEach(function(n){s+=askOf(i,n);});}return s+'</details></div>';}
function liveFolds(h){return h.querySelectorAll('.history-live > .timeline-row').filter(r=>r.querySelector('details.system-run'));}
function members(r){return r.querySelectorAll('.wb-entry').map(e=>e.getAttribute('data-entry'));}
function summaryOf(r){var at=r.querySelector('.wb-range-at');return [r.getAttribute('data-row'),r.getAttribute('data-count'),r.getAttribute('data-from'),r.getAttribute('data-to'),r.querySelector('.lbl').textContent,at.getAttribute('data-from-at'),at.getAttribute('data-to-at'),at.title];}
function expected(a,b){return ['e'+a,String(b-a+1),'04:'+mm(a),'04:'+mm(b),(b-a+1)+' · 04:'+mm(a)+'–04:'+mm(b),String(BASE+a*60000),String(BASE+b*60000),'2026-12-28 04:'+mm(a)+' – 04:'+mm(b)];}
function same(label,got,want){require('node:assert/strict').deepEqual(got,want,label);}
`;
function bundleCase(name, body) { runCase(name, '(async function(){' + bundlePrelude + body + '\ndone();'); }

test('a mid-fold bundled ask is admitted by a range click and by the gap hydration fallback', () => {
  bundleCase('mid-fold', `
  var rows=bfold(2,4,{3:[1,2]});
  var [h,g]=setup(0,10,9);await drain();
  api.load(h,g,'up');ranges[0].resolve(answer(rows,2,4,1));await drain();
  same('click keeps the bundle',members(liveFolds(h)[0]),['e2','e3','ask:1','ask:2','e4']);
  same('click counts events',[liveFolds(h)[0].getAttribute('data-count'),g.getAttribute('data-count'),requests.length,warnings],['3','6',0,[]]);
  [h,g]=setup(0,10,9);await drain();
  await api.hydrate(h.closest('.topic'),[{name:'a',html:full('a',rows+row(10))}],null,function(){},{immediate:true});await drain();
  same('hydration fills the gap',[entryIds(h),g.hasAttribute('data-lazy'),warnings],[['e10','e2','e3','ask:1','ask:2','e4'],false,[]]);
  `);
});

test('an end-of-fold bundled ask stays with its entry', () => {
  bundleCase('end-of-fold', `
  var [h,g]=setup(0,10,9);await drain();
  api.load(h,g,'up');ranges[0].resolve(answer(bfold(2,4,{4:[1]}),2,4,1));await drain();
  same('retained',[members(liveFolds(h)[0]),liveFolds(h)[0].getAttribute('data-count'),warnings],[['e2','e3','e4','ask:1'],'3',[]]);
  `);
});

test('seam cuts move each bundled ask with its entry and count only events', () => {
  bundleCase('seam cuts', `
  var rows=bfold(2,6,{3:[1],4:[2],5:[3]});
  // The older end is held: the cut keeps the newer part.
  var [h,g]=setup(0,10,9,row(2)+row(3)+row(10));await drain();
  api.load(h,g,'up');ranges[0].resolve(answer(rows,2,6,4));await drain();
  var f=liveFolds(h)[0];
  same('older boundary',[members(f),summaryOf(f),g.getAttribute('data-count'),warnings],[['e4','ask:2','e5','ask:3','e6'],expected(4,6),'6',[]]);
  // The newer end is held: the cut keeps the older part.
  ranges=[];
  [h,g]=setup(0,10,9,row(5)+row(6)+row(10));await drain();
  api.load(h,g,'up');ranges[0].resolve(answer(rows,2,6,4));await drain();
  f=liveFolds(h)[0];
  same('newer boundary',[members(f),summaryOf(f),g.getAttribute('data-count'),warnings],[['e2','e3','ask:1','e4','ask:2'],expected(2,4),'6',[]]);
  `);
});

test('merged bundled folds label events and end at the last entry time', () => {
  bundleCase('merge', `
  var [h,g]=setup(0,10,9);await drain();
  api.load(h,g,'up');ranges[0].resolve(answer(bfold(6,8,{8:[1]}),6,8,5));await drain();
  api.load(h,g,'up');ranges[1].resolve(answer(bfold(3,5,{4:[2]}),3,5,2));await drain();
  var folds=liveFolds(h);
  same('merged',[folds.length,members(folds[0]),summaryOf(folds[0]),g.getAttribute('data-count'),warnings],[1,['e3','e4','ask:2','e5','e6','e7','e8','ask:1'],expected(3,8),'3',[]]);
  `);
});

test('a bundled ask already on the page is not repeated by a multi-entry fold', () => {
  bundleCase('dedup', `
  var held='<article class="wb-entry" data-entry="ask:1"></article>';
  var [h,g]=setup(0,10,9,held+row(10));await drain();
  api.load(h,g,'up');ranges[0].resolve(answer(bfold(2,4,{3:[1,2]}),2,4,1));await drain();
  same('uncut',[members(liveFolds(h)[0]),liveFolds(h)[0].getAttribute('data-count'),entryIds(h).filter(x=>x==='ask:1').length,warnings],[['e2','e3','ask:2','e4'],'3',1,[]]);
  ranges=[];
  [h,g]=setup(0,10,9,held+row(2)+row(10));await drain();
  api.load(h,g,'up');ranges[0].resolve(answer(bfold(2,4,{3:[1,2]}),2,4,1));await drain();
  same('cut',[members(liveFolds(h)[0]),liveFolds(h)[0].getAttribute('data-count'),entryIds(h).filter(x=>x==='ask:1').length,warnings],[['e3','ask:2','e4'],'2',1,[]]);
  `);
});

test('an orphan leading ask refuses only a fold that would fill the gap', () => {
  bundleCase('orphan', `
  var [h,g]=setup(0,10,9);await drain();
  api.page(h,g,true,50,null,true);ranges[0].resolve(answer(bfold(2,4,null,1),2,4,1));await drain();
  same('refused',[warnings,entryIds(h),g.hasAttribute('data-lazy'),g.getAttribute('data-count')],[['History range refused a after=0 before=10 orphan ask'],['e10'],true,'9']);
  warnings.length=0;
  [h,g]=setup(0,5,4,row(10));await drain();
  same('outside the gap',[api.fill(g,templates(parse(full('a',bfold(2,4,{3:[2]})+bfold(7,8,null,1)+row(10))))),entryIds(h),warnings],[1,['e10','e2','e3','ask:2','e4'],[]]);
  `);
});

test('a palette seek cuts into a fold with a mid-fold bundled ask', () => {
  paletteCase('bundled seek', bundlePrelude + `
  var [h]=setup(0,10,9);
  var pending=pick({kind:'board-entry',entry:'e3',visibleAfter:7});
  await reply(0,answer(bfold(1,3,{2:[1]}),1,3,0));await pending;
  must('bundle placed once',entryIds(h),['e1','e2','ask:1','e3','e10']);
  must('newer side keeps the event count',[bounds(h),warnings],[[[3,10,6]],[]]);
  `);
});

test('multi-ask turns load via a range page and a narrowed complete gap', () => {
  runCase('asks', `(async function(){
  var asks='<div class="timeline-row" data-row="e2" data-count="1"><article class="wb-entry system timeline-ask" data-entry="e2" id="e2"></article><article class="wb-entry system timeline-ask" data-entry="ask:1" id="item-1"></article><article class="wb-entry system timeline-ask" data-entry="ask:2" id="item-2"></article></div>';
  var [h,g]=setup(0,10,9);await drain();
  api.load(h,g,'up');ranges[0].resolve(answer(asks,2,2,1));await drain();
  check('page admits all siblings',entryIds(h),['e2','ask:1','ask:2','e10']);
  check('no refusal',warnings,[]);
  [h,g]=setup(0,10,9);await drain();ranges=[];
  api.page(h,g,true,50,null,true);ranges[0].resolve(answer(row(8),8,8,7));await drain();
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
  check('dashboard has no residual row writer',[styleCalls,ownerSet,injected.scrollTop],[0,null,70]);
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

test('board pageSettle closes only the captured batch and never opens a second keep', () => {
  runCase('board-settle-single-owner', `(async function(){
  var frames=0;
  window.historyKit.keep=function(){throw Error('unexpected second keep');};
  var held={board:true,kept:{apply:function(){frames++;}}};
  var write=api.pageSettle(held);
  check('no write during measurement',[typeof write,frames],['function',0]);
  write();
  check('one board frame',frames,1);
  done();`);
});

// Phase probes on the real scheduler: a geometry read in a write step or a
// write in a read step is recorded; board writers must run outside phases.
const phasePrelude = `
var lp=window.wsLayoutScheduler, phaseBad=[];
function rec(kind,what){var p=lp.phase();if(kind==='read'&&p==='write'||kind==='write'&&(p==='read'||p==='post-write-read')||kind==='board'&&p!=='')phaseBad.push(kind+' '+what+' in '+p);}
function probeScroller(o,top,height,client){o._top=top;
  Object.defineProperty(o,'scrollTop',{configurable:true,get(){rec('read','scrollTop');return o._top;},set(v){rec('write','scrollTop');o._top=v;}});
  Object.defineProperty(o,'scrollHeight',{configurable:true,get(){rec('read','scrollHeight');return height;}});
  Object.defineProperty(o,'clientHeight',{configurable:true,get(){rec('read','clientHeight');return client;}});return o;}
function growingAnchor(h){var a=h.querySelector('[data-row="e10"]');
  a.getBoundingClientRect=function(){rec('read','rect');return {top:50+(h.querySelector('[id="e2"]')?30:0),bottom:70,height:20};};return a;}
`;

test('a click counts only post-insert growth across merged folds on an already full card', () => {
  runCase('visible-growth', `(async function(){` + phasePrelude + `
  const [h,g]=setup(0,201,200);await drain();
  const reads=[],rect=E.prototype.getBoundingClientRect;
  E.prototype.getBoundingClientRect=function(){
    if(!this.matches('.timeline-row')||this.getAttribute('data-row')==='e201')return rect.call(this);
    reads.push([this.getAttribute('data-row'),this.isConnected,lp.phase()]);
    const height=this.querySelector('details')?35:965;
    return {top:0,bottom:height,height};
  };
  const binding=h._wbRangeSettled;
  api.load(h,g,'up');
  // Raw seams include hidden entries. The second page adds no visible
  // height when it merges into the first page's summary.
  ranges[0].resolve(answer(fold(161,200),151,200,150));await drain();
  ranges[1].resolve(answer(fold(111,150),101,150,100));await drain();
  ranges[2].resolve(answer(row(100),51,100,50));await drain();
  check('stop at 35 + 965',ranges.map(r=>r.query),[201,151,101].map(n=>'name=a&before='+n+'&limit=50&stubs=1'));
  check('merged once',h.querySelectorAll('details').map(f=>f.querySelectorAll('.wb-entry').length),[80]);
  check('measured connected rows only',reads.every(r=>r[1]),true);
  check('post-insertion height reads',reads.filter(r=>r[2]==='post-write-read').map(r=>r[0]),['e161','e111','e100','e111']);
  check('click leaves automatic latch alone',[h._wbRangeSettled,api.busy(g),g.getAttribute('data-before')],[binding,false,'51']);
  done();`);
});

test('a growing mounted page settles keep, pin and row hold through scheduler phases', () => {
  runCase('phased-settle', `(async function(){` + phasePrelude + `
  var [h,g]=setup(0,10,9);await drain();
  var S=probeScroller({},100,2000,500), anchor=growingAnchor(h), owed=[];
  window.historyKit.keep=function(n,opt){if(opt&&opt.capture===false)return {scroller:S,visible:function(x){return x===anchor;}};
    var k={measure:function(){var from=S.scrollTop;return function(){owed.push('keep');S.scrollTop=from+7;};},end:function(){}};k.apply=function(){k.measure()();};return k;};
  window.historyKit.pin=function(){var p={measure:function(){var from=S.scrollTop;return function(){owed.push('pin');S.scrollTop=from+9;};},end:function(){}};p.apply=function(){p.measure()();};return p;};
  api.load(h,g,'up');ranges[0].resolve(answer(row(2),2,2,7));await drain();
  check('page inserted and settled',[!!root.querySelector('[id="e2"]'),api.busy(g),g.hasAttribute('data-loading')],[true,false,false]);
  check('measured writes land in order, the row hold last',[owed,S._top],[['keep','pin'],130]);
  check('no read in a write step and no write in a read step',phaseBad,[]);
  done();`);
});

test('only the completed gap press releases document input suppression', () => {
  const source = fs.readFileSync(path.join(wb, 'view_kit_test.go'), 'utf8').split('const viewKitPrelude = `')[1].split('`')[0];
  const view = readAssetSource('wswhiteboard', 'stream-view.js');
  require('node:vm').runInNewContext(source + view + `
    win.WsBoardScroll = { owns: () => false, readingOwner: s => s === html };
    const kit = viewKit(win), owner = kit.owner(html);
    const gap = { closest: selector => selector === '.history-gap' ? gap : bcol };
    const press = type => winFire(type, { type, target: gap });
    press('pointerdown');
    assert.equal(owner.ready(), false);
    press('click');
    assert.equal(owner.ready(), true);
    for (const event of ['wheel', 'touchmove', 'scroll', 'keydown']) {
      press('pointerdown');
      winFire(event, { type: event, target: gap, key: 'PageDown' });
      press('click');
      advance(199);
      assert.equal(owner.ready(), false, event);
      advance(1);
      assert.equal(owner.ready(), true, event);
    }
    owner.off();
    assert.equal(winOn.click.length, 0);
  `, { assert });
});

test('a growing dashboard page runs one board frame or one split document keep', () => {
  runCase('phased-board-settle', `(async function(){` + phasePrelude + `
  var [h,g]=setup(0,10,9);await drain();
  var S=probeScroller({},100,2000,500), anchor=growingAnchor(h), sets=[], frames=0;
  window.WsBoardScroll={owns:function(el){return el===S;},set:function(v,why,opt){rec('board','set');sets.push([v,why,opt]);},destination:function(){return null;}};
  window.historyKit.keep=function(n,opt){if(opt&&opt.capture===false)return {scroller:S,visible:function(x){return x===anchor;}};
    return {apply:function(){rec('board','frame');frames++;},end:function(){}};};
  window.historyKit.pin=function(){return {measure:function(){return null;},end:function(){}};};
  api.load(h,g,'up');ranges[0].resolve(answer(row(2),2,2,7));await drain();
  check('page inserted and settled',[!!root.querySelector('[id="e2"]'),api.busy(g),g.hasAttribute('data-loading')],[true,false,false]);
  check('one board frame without a residual set',[frames,sets],[1,[]]);
  check('phases clean',phaseBad,[]);
  // A document-flow board discovers the document, with no row writer.
  [h,g]=setup(0,10,9);await drain();ranges=[];phaseBad=[];sets=[];frames=0;
  var doc=document.scrollingElement||document.documentElement;
  probeScroller(doc,15,2000,800);
  window.WsBoardScroll.readingOwner=function(el){return el===doc;};
  window.historyKit.keep=function(n,opt){if(opt&&opt.capture===false)return {scroller:doc};
    rec('read','capture');
    return {measure:function(){rec('read','measure');var top=doc.scrollTop+70;
      return function(){frames++;doc.scrollTop=top;};},end:function(){}};};
  window.historyKit.pin=function(){throw Error('unexpected document pin');};
  api.load(h,g,'up');ranges[0].resolve(answer(row(2),2,2,7));await drain();
  check('document center shift only',[!!root.querySelector('[id="e2"]'),frames,sets.length,doc._top],[true,1,0,85]);
  check('document hold phases clean',phaseBad,[]);
  done();`);
});

test('a middle-gap page follows the center entry even when the first visible row stays put', () => {
  runCase('middle-gap-board-hold', `(async function(){` + phasePrelude + `
  function middle(rowShift,centerShift){
    var [h,g]=freshHistory(full('a',row(1)+lgap(1,10,8)+row(10)));
    var S=probeScroller({},500,4000,600), sampled=500, top0=50, st={frames:0,calls:[],writes:[]};
    var first=h.querySelector('[data-row="e1"]');
    // The first visible row sits above the gap: it moves by rowShift only
    // once the page lands, and with the board's scroll.
    first.getBoundingClientRect=function(){rec('read','rect');return {top:top0+(h.querySelector('[id="e2"]')?rowShift:0)-(S._top-500),bottom:0,height:20};};
    window.WsBoardScroll={owns:function(el){return el===S;},destination:function(){return null;},
      set:function(v,why,opt){rec('board','set');st.calls.push([v,why,opt]);if(!(opt&&opt.force)&&Math.abs(v-sampled)<=1)return false;S._top=sampled=v;st.writes.push(v);return true;}};
    window.historyKit.keep=function(n,opt){if(opt&&opt.capture===false)return {scroller:S,visible:function(x){return x===first;}};
      return {apply:function(){rec('board','frame');st.frames++;S._top=sampled=S._top+centerShift;},end:function(){}};};
    window.historyKit.pin=function(){return {measure:function(){return null;},end:function(){}};};
    st.h=h;st.g=g;st.S=S;st.first=first;return st;
  }
  // Rows land below the first row: it stays, the center moves 120 px.
  var st=middle(0,120);ranges=[];
  api.load(st.h,st.g,'down');ranges[0].resolve(answer(row(2),2,2,7));await drain();
  check('middle page inserted and settled',[!!root.querySelector('[id="e2"]'),api.busy(st.g)],[true,false]);
  check('only the frame follows the center',[st.frames,st.calls,st.S._top],[1,[],620]);
  check('the first visible row moved with the scroller',st.first.getBoundingClientRect().top,-70);
  check('middle-gap phases clean',phaseBad,[]);
  // The center moved exactly as far as the row: the frame holds both and
  // the board writer writes nothing more.
  phaseBad=[];st=middle(120,120);ranges=[];
  api.load(st.h,st.g,'down');ranges[0].resolve(answer(row(2),2,2,7));await drain();
  check('matching shifts still use only the frame',[st.frames,st.calls,st.S._top],[1,[],620]);
  check('matching shifts keep the row in place',st.first.getBoundingClientRect().top,50);
  check('matching-shift phases clean',phaseBad,[]);
  done();`);
});

test('forced input settles a page whose read an earlier read left over the frame budget', () => {
  runCase('forced-budget', `(async function(){
  var [h,g]=setup(0,10,9);await drain();
  var timers=[], clock=1000, realNow=Date.now;
  window.requestAnimationFrame=function(){return 900;};
  window.setTimeout=function(fn){timers.push(fn);return timers.length;};
  Date.now=function(){return clock;};
  try {
    // An earlier queued read spends the scheduler's 8 ms read budget.
    window.wsLayoutScheduler.readPhase(function(){clock+=9;});
    api.load(h,g,'up');ranges[0].resolve(answer(row(2),2,2,7));await drain();
    for(var i=0;i<20&&timers.length;i++){timers.splice(0).forEach(fn=>fn());await drain();}
  } finally { Date.now=realNow; }
  check('applied without frames',[!!root.querySelector('[id="e2"]'),api.busy(g),g.hasAttribute('data-loading')],[true,false,false]);
  done();`);
});

test('a click after an automatic answer queued its layout steps settles them without frames', () => {
  runCase('promoted-queued', `(async function(){
  var [h,g]=setup(0,10,9);await drain();
  var frames=[], timers=[];
  window.requestAnimationFrame=function(fn){frames.push(fn);return frames.length;};
  window.setTimeout=function(fn){timers.push(fn);return timers.length;};
  check('automatic page starts',api.page(h,g,true,50,null,false),true);
  ranges[0].resolve(answer(row(2),2,2,7));await drain();
  // The automatic resume frame runs the action, which queues layout steps
  // for a frame that never comes.
  frames.splice(0).forEach(fn=>fn());await drain();
  check('queued for a layout frame',[!!root.querySelector('[id="e2"]'),window.wsLayoutScheduler.pending().reads],[false,1]);
  check('click joins the busy flight',api.load(h,g,'up'),true);
  for(var i=0;i<20&&timers.length;i++){timers.splice(0).forEach(fn=>fn());await drain();}
  check('applied without frames and the click asks its own page',[!!root.querySelector('[id="e2"]'),ranges.length],[true,2]);
  done();`);
});

// Exercise real assembled navigation and range code, controlling only transport.
const palettePrelude = `
const {waitUntil}=require('../wstestutil/js/testwait.cjs');

// Complete the mini DOM's serialization contract for real rolling eviction.
function htmlOf(n){return '<'+n.tag+Object.keys(n.attrs).map(k=>' '+k+'="'+n.attrs[k].replace(/&/g,'&amp;').replace(/"/g,'&#34;')+'"').join('')+'>'+(n._text||'')+n.children.map(htmlOf).join('')+'</'+n.tag+'>';}
Object.defineProperty(E.prototype,'outerHTML',{get:function(){return htmlOf(this);}});
Object.defineProperty(E.prototype,'innerHTML',{get:function(){return (this._text||'')+this.children.map(htmlOf).join('');},set:function(html){this._text='';this.children.slice().forEach(c=>c.remove());templates(parse(html)).children.slice().forEach(c=>this.appendChild(c));}});
async function idle(g){await waitUntil('range page completed',()=>!api.busy(g));}

function must(label,got,want){require('node:assert/strict').deepEqual(got,want,label);}
async function reply(index,res){await waitUntil('range request '+index,()=>ranges.length>index);ranges[index].resolve(res);}
function pick(row,options){return window.wbHistory.seekPalette(topicOf('a'),row,options||{origin:'keyboard'});}
function itemRow(n,id){return row(n).replace('id="e'+n+'"','id="item-'+id+'"');}
function panelRow(n,p,lazy){return '<div class="timeline-row" data-row="e'+n+'"><article class="wb-entry panel" data-panel="'+p+'" data-entry="e'+n+'" id="e'+n+'"><div class="entry-panel" id="'+p+'"><button type="button" class="entry-panel-head" aria-expanded="false">version '+n+'</button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="false"></button></span><div class="entry-body" '+(lazy?'data-lazy ':'')+'hidden>version '+n+'</div></div></article></div>';}
function bounds(h){return h.querySelectorAll('.history-gap[data-lazy]').map(g=>[+g.getAttribute('data-after'),+g.getAttribute('data-before'),+g.getAttribute('data-count')]);}
function noFull(){must('no full history',requests.map(r=>r.query),[]);}
`;
function paletteCase(name,body){runCase(name,'(async function(){'+palettePrelude+body+'\nnoFull();done();');}

// Keep the real dashboard body cache, ledger, serializer and GET adapter.
// Share the mini DOM with stream.js so collapse drops JS-only node state.
const restorePrelude = palettePrelude + `
await drain();
const history=window.wbHistory;
const {loadVirtualWorld}=require('../wsdashboard/testdata/board-virtualize-harness.cjs');
const {readAssetSource}=require('../wsdashboard/testdata/asset-source.cjs');
const originalOne=one;
one=function(n,p){
  return originalOne(n,p.replaceAll("'",'"').replace(':checked','[checked]'));
};
const query=E.prototype.querySelector;
E.prototype.querySelector=function(s){
  if(s===':scope > .tophead')return this.children.find(c=>c.matches('.tophead'))||null;
  return query.call(this,s);
};
// The served tail stays short. Each fetched plain row covers a window.
E.prototype.getBoundingClientRect=function(){
  const height=this.matches('.timeline-row') && this.getAttribute('data-row')!=='e10' && !this.querySelector('details')?1000:24;
  return {top:0,bottom:height,height};
};
const loading=[],setAttr=E.prototype.setAttribute;
E.prototype.setAttribute=function(k,v){
  if(k==='data-loading'&&this.matches('.history-gap,.wb-history'))loading.push(this.className);
  setAttr.call(this,k,v);
};
const subs=new Set();
let visible=true;
window.historyKit.seen=()=>({visible});
window.historyKit.watch=(node,opt)=>{
  const handle={node,opt,unwatch(){subs.delete(handle);}};
  subs.add(handle);
  return handle;
};
window.historyKit.unwatch=handle=>handle.unwatch();
const {ctx}=loadVirtualWorld([],true,{
  ctx:{wbHistory:history,region:name=>name==='board'?root:null},
  doc:{createElement:document.createElement}
});
ctx.virtualIsNearNode=()=>false;
const demand=[];
ctx.boardStubWant=s=>demand.push(s.getAttribute('data-topic'));
const rid='livesession';
document.documentElement.setAttribute('data-rid',rid);
window.fetch=(url,opt)=>new Promise(resolve=>ranges.push({
  get:(opt?.method||'GET')+' '+url, rev:sec.getAttribute('data-th'),
  resolve:body=>resolve({ok:!!body,status:body?200:503,json:async()=>body})
}));
require('node:vm').runInNewContext(readAssetSource('wsdashboard','dashboard-board.js'),
  {window,rid,fetch:window.fetch,region:()=>null});
function reads(){return ranges.map(r=>r.rev+' '+r.get);}
function before(n,rev='v1'){return rev+' GET /s/livesession/topic?name=a&before='+n+'&limit=50&stubs=1';}
function section(rev){
  const html='<section class="topic" data-topic="a" data-th="'+rev+'"><div class="tophead"></div>'+
    '<div class="topic-stream"><div class="wb-history" data-history="a"><div class="history-live">'+
    lgap(0,10,9)+row(10)+'</div></div></div></section>';
  return templates(parse(html)).firstElementChild;
}
function replaceStream(next){
  sec.querySelector('.topic-stream').remove();
  sec.appendChild(next||section('v1').querySelector('.topic-stream'));
  history.init(sec);
  history.sweep();
  return host();
}
function flightState(h,g){
  return [api.busy(g),g.hasAttribute('data-loading'),h.hasAttribute('data-loading'),
    !!h.querySelector('[data-wb-history-placeholder]')];
}
const sec=section('v1');
root.appendChild(sec);
function host(){return sec.querySelector('.wb-history');}
function gapOf(h){return h.querySelector('.history-gap[data-lazy]');}
function older(h){click(gapOf(h).querySelector('[data-load="up"]'));}
function collapse(){
  must('cache body',ctx.virtualCollapse(sec),true);
  must('scalar cache admitted',ctx.boardBodyCache.has('a'),true);
  must('stream removed',host(),null);
}
function hydrateNow(){
  must('hydrate scalar body',ctx.virtualHydrate(sec,{fromReconcile:true}),true);
  return host();
}
async function hydrate(){
  hydrateNow();
  await settle();
  return host();
}
async function admit(){
  history.init(sec);await settle();
  must('one automatic GET',reads(),[before(10)]);
  must('both loading signals observed',loading.slice().sort(),['history-gap','wb-history']);
  ranges[0].resolve(answer(lrows(8,9),8,9,7));await settle();
  must('admitted short page',[entryIds(sec),bounds(sec)],[['e8','e9','e10'],[[0,8,7]]]);
  must('first fill settled',[api.busy(gapOf(host())),sec.querySelectorAll('[data-loading]').length],[false,0]);
  loading.length=0;
}
// Drain promise continuations before advancing each queued frame or input watchdog.
let seq=0;
const frames=new Map(), timers=new Map();
window.requestAnimationFrame=fn=>{frames.set(++seq,fn);return seq;};
window.cancelAnimationFrame=id=>frames.delete(id);
window.setTimeout=fn=>{timers.set(++seq,fn);return seq;};
window.clearTimeout=id=>timers.delete(id);
async function settle(){
  await new Promise(setImmediate);
  while(frames.size||timers.size){
    for(const queue of [frames,timers])for(const [id,fn] of [...queue])if(queue.delete(id))fn();
    await new Promise(setImmediate);
  }
}
`;
function restoreCase(name,body){runCase(name,'(async function(){'+restorePrelude+body+'\nmust("no warnings",warnings,[]);done();');}

test('serialized history measures once in the rolling read and cancels on collapse',()=>{
  restoreCase('cached live height',`
    const phases=[],rect=E.prototype.getBoundingClientRect;
    let height=80;
    E.prototype.getBoundingClientRect=function(){
      if(!this.matches('.history-live'))return rect.call(this);
      phases.push(window.wsLayoutScheduler.phase());
      return {top:0,bottom:height,height};
    };
    gapOf(host()).remove();
    history.init(sec);
    must('cold boot measures synchronously',[phases.splice(0),host()._wbHistoryHeight],[[''],80]);
    await settle();
    for(const pixels of [125,177]){
      collapse();
      const h=hydrateNow(),row=h.querySelector('.timeline-row');
      must('row restored without reading the live rect',[row?.getAttribute('data-row'),phases],['e10',[]]);
      height=pixels-0.25;
      window.wsLayoutScheduler.flush();
      must('fresh rounded sample',[phases.splice(0),h._wbHistoryHeight],[['read'],pixels]);
      history.init(sec);
      await settle();
      must('no repeat measure or row replacement',[phases,h.querySelector('.timeline-row')===row],[[],true]);
    }
    const lazy=replaceStream();
    await settle();
    must('next placeholder reserves the last complete height',lazy.querySelector('.history-live').style.minHeight,'177px');
    ranges[0].resolve(answer(lrows(8,9),8,9,7));await settle();
    phases.length=0;
    collapse();
    const partial=hydrateNow();
    must('no synchronous read on a partial hit',phases,[]);
    height=211;
    await settle();
    must('partial page measured once',[phases.splice(0),partial._wbHistoryHeight,reads()],[['read'],211,[before(10)]]);
    collapse();
    hydrateNow();
    must('one rolling read and one membership check',window.wsLayoutScheduler.pending().reads,2);
    collapse();
    must('collapse cancels both host reads',window.wsLayoutScheduler.pending().reads,0);
    await settle();
    must('no detached measurement',phases,[]);
    await hydrate();
    const next=replaceStream();
    await settle();
    must('partial height leaves the complete reservation intact',next.querySelector('.history-live').style.minHeight,'177px');
    ranges[1].resolve(null);await settle();
  `);
});

test('cached partial history restores without another GET or loading until the next click',()=>{
  restoreCase('cached partial',`
    await admit();
    for(let visit=0;visit<2;visit++){
      const old=host();
      collapse();
      const live=await hydrate();
      must('new history on the same topic',[old.isConnected,live!==old,sec.isConnected],[false,true,true]);
      must('admitted rows and exclusive cursor',[entryIds(live),bounds(live)],[['e8','e9','e10'],[[0,8,7]]]);
      must('silent cache hit',[reads(),loading,demand,sec.querySelectorAll('[data-loading]').length],
        [[before(10)],[],[],0]);
    }
    older(host());await settle();
    must('only the click pages the remaining gap',reads(),[before(10),before(8)]);
    ranges[1].resolve(answer(lrows(1,7),1,7,0));await settle();
    must('complete and in order',entryIds(sec),Array.from({length:10},(_,i)=>'e'+(i+1)));
    must('finished',[bounds(sec),sec.querySelectorAll('[data-loading]').length],[[],0]);
  `);
});

test('a live gap and a restored fold both merge adjacent folds across page seams',()=>{
  restoreCase('restored fold seam',`
    const foldsOf=()=>sec.querySelectorAll('.history-live > .timeline-row')
      .filter(r=>r.querySelector('.system-run')).map(foldOf);
    history.init(sec);await settle();
    must('initial automatic page',reads(),[before(10)]);
    ranges[0].resolve(answer(fold(8,9),8,9,7));await settle();
    must('gap admits the first fold',[bounds(host()),foldsOf()],
      [[[0,8,7]],[['e8','2','c8','c9','system:e8','e8','',2]]]);
    must('automatic continuation uses the narrowed cursor',reads(),[before(10),before(8)]);
    ranges[1].resolve(answer(fold(6,7),6,7,5));await settle();
    must('same live gap merges adjacent admitted folds',foldsOf(),
      [['e6','4','c6','c9','system:e6','e6','4 · c6–c9',4]]);
    must('third page pending',reads(),[before(10),before(8),before(6)]);
    collapse();
    ranges[2].resolve(answer(fold(4,5),4,5,3));await settle();
    const restored=await hydrate();
    must('restored fold and gap cursors',[bounds(restored),foldsOf(),reads()],
      [[[0,6,5]],[['e6','4','c6','c9','system:e6','e6','4 · c6–c9',4]],[before(10),before(8),before(6)]]);
    older(restored);await settle();
    must('explicit page after restore',reads(),[before(10),before(8),before(6),before(6)]);
    ranges[3].resolve(answer(fold(4,5),4,5,3));await settle();
    must('click continues past the short fold',reads().at(-1),before(4));
    ranges[4].resolve(null);await settle();
    must('restored fold merges across the next page seam',foldsOf(),
      [['e4','6','c4','c9','system:e4','e4','6 · c4–c9',6]]);
  `);
});

for(const miss of ['stale revision','byte pressure']){
  test(miss+' permits a fresh range GET when the cached page is unavailable',()=>{
    restoreCase(miss,`
      await admit();collapse();
      const rev='${miss==='stale revision'?'v2':'v1'}';
      if(rev==='v2')sec.setAttribute('data-th',rev);
      else{
        ctx.wsResidencyLedger.configure({cacheBytes:1});
        ctx.boardBodyCache.set('pressure',{html:'trim'});
        must('body really evicted',ctx.boardBodyCache.has('a'),false);
        ctx.wsResidencyLedger.configure({cacheBytes:1<<20});
      }
      must('miss',ctx.virtualHydrate(sec,{fromReconcile:true}),false);
      must('demand fresh section',demand,['a']);
      must('install current stub',ctx.virtualInstallStub('a',section(rev),{revision:rev}),true);
      await hydrate();
      must('request missing rows once',reads(),[before(10),before(10,rev)]);
      ranges[1].resolve(answer(lrows(7,9),7,9,6));await settle();
      must('fresh answer installed',[entryIds(sec),bounds(sec)],[['e7','e8','e9','e10'],[[0,7,6]]]);
    `);
  });
}

for(const state of ['failed','in-flight']){
  test(state+' automatic fill remains retryable on same revision restore',()=>{
    restoreCase(state,`
      history.init(sec);await settle();
      const h=host(),g=gapOf(h);
      must('initial GET',reads(),[before(10)]);
      if(${state==='failed'}){ranges[0].resolve(null);await settle();}
      collapse();
      if(${state==='in-flight'}){ranges[0].resolve(answer(row(9),9,9,8));await settle();}
      must('retired old flight',flightState(h,g),[false,false,false,false]);
      const live=await hydrate();
      must('no prior admission',entryIds(live),['e10']);
      must('restored history retries',reads(),[before(10),before(10)]);
      ranges[1].resolve(answer(row(9),9,9,8));await settle();
      must('retry admitted once',[entryIds(live),bounds(live),sec.querySelectorAll('[data-loading]').length],
        [['e9','e10'],[[0,9,8]],0]);
    `);
  });
}

test('collapse releases topic watches while the observed topic stays connected',()=>{
  restoreCase('watch teardown',`
    await admit();
    must('live topic fold watch',[...subs].filter(w=>w.node===sec&&w.opt.onOut).length,1);
    collapse();history.sweep();await settle();
    must('detached stream no longer subscribed',[sec.isConnected,subs.size,api.tracked()],[true,0,0]);
  `);
});

test('stream replacement removes old watches and preserves the live topic subscriptions',()=>{
  restoreCase('watch replacement',`
    visible=false;
    history.init(sec);await settle();
    const old=[...subs],live=replaceStream();await settle();
    must('observe fold and deferred fill',old.filter(w=>w.node===sec).map(w=>w.opt.margin||'0px').sort(),
      ['0px','800px']);
    must('only replacement watches survive',[old.filter(w=>subs.has(w)).length,subs.size,api.tracked()],
      [0,old.length,old.length]);
    visible=true;
    [...subs].find(w=>w.opt.margin==='800px').opt.onChange({visible:true});
    await settle();
    must('replacement can fill',reads(),[before(10)]);
    ranges[0].resolve(answer(row(9),9,9,8));await settle();
    must('replacement admitted',entryIds(live),['e9','e10']);
  `);
});

for(const stale of [false,true]){
  test('detached automatic restore releases pending snapshot and loading on '+(stale?'board change':'paused page'),()=>{
    restoreCase('detached restore',`
      await admit();
      const saved=history.capture(sec),h=replaceStream(),g=gapOf(h);
      history.restore(sec,saved);await settle();
      must('restore requests missing rows',reads(),[before(10),before(10)]);
      must('pending snapshot carried',history.capture(sec)[0].rows,['e8','e9','e10']);
      const response=answer(lrows(8,9),8,9,7);
      if(${stale})document.documentElement.setAttribute('data-board-incarnation','other');
      else document.documentElement.setAttribute('data-animation-paused','');
      visible=!${stale};
      const rect=E.prototype.getBoundingClientRect;
      let measurements=0;
      E.prototype.getBoundingClientRect=function(){measurements++;return rect.call(this);};
      const live=replaceStream();
      ranges[1].resolve(response);await settle();
      must('retired without a reveal',[flightState(h,g),api.parked(),history.capture(sec)[0].rows],
        [[false,false,false,false],0,['e10']]);
      must('neither stream receives the stale page',[entryIds(h),entryIds(live),reads()],
        [['e10'],['e10'],[before(10),before(10)]]);
      if(!${stale}){
        must('paused replacement reads no geometry',measurements,0);
        document.documentElement.removeAttribute('data-animation-paused');
        document.on['ws-page-visibility'].forEach(fn=>fn());
        document.on.visibilitychange.forEach(fn=>fn());
        await settle();
        must('one replacement request after reveal',reads(),[before(10),before(10),before(10)]);
        // One row fills the viewport, but e8 was also previously admitted.
        ranges[2].resolve(answer(row(9),9,9,8));await settle();
        must('resumed membership goes beyond the initial fill',reads().slice(3),[before(9)]);
        ranges[3].resolve(answer(row(8),8,8,7));await settle();
        must('only the replacement restores',[entryIds(h),entryIds(live),api.parked(),reads().length],
          [['e10'],['e8','e9','e10'],0,4]);
      }
    `);
  });
}

test('a board change retires a paused membership restore before reveal',()=>{
  restoreCase('paused board change',`
    await admit();
    visible=false;
    document.documentElement.setAttribute('data-animation-paused','');
    const live=replaceStream();await settle();
    document.documentElement.setAttribute('data-board-incarnation','other');
    document.documentElement.removeAttribute('data-animation-paused');
    document.on.visibilitychange.forEach(fn=>fn());
    await settle();
    must('no restore on another board',[entryIds(live),reads(),api.parked()],[['e10'],[before(10)],0]);
  `);
});

test('visibility resumes only the current history and leaves paused clicks independent',()=>{
  restoreCase('paused membership',`
    await admit();
    visible=false;
    const old=replaceStream();
    // Pause after the restore read was queued, then retire its host.
    document.documentElement.setAttribute('data-animation-paused','');
    await settle();
    const live=replaceStream();
    await settle();
    must('no automatic page while paused',[reads(),api.parked()],[[before(10)],0]);
    older(live);
    must('explicit input asks immediately',reads(),[before(10),before(10)]);
    ranges[1].resolve(answer(lrows(8,9),8,9,7));await settle();
    must('explicit input completed while paused',entryIds(live),['e8','e9','e10']);
    document.documentElement.removeAttribute('data-animation-paused');
    document.on.visibilitychange.forEach(fn=>fn());
    await settle();
    must('no stale or duplicate read',[entryIds(old),reads(),api.parked()],[['e10'],[before(10),before(10)],0]);
  `);
});

for(const mode of ['explicit','queued click','stale board']){
  test('detached '+mode+' hands off only live user input on the same board',()=>{
    restoreCase(mode,`
      const queued=${mode==='queued click'},stale=${mode==='stale board'};
      let replacement;
      if(queued){
        const g=gapOf(host());
        g.parentElement.insertBefore(templates(parse(row(1))).firstElementChild,g);
        g.setAttribute('data-after',1);g.setAttribute('data-count',8);
        g.querySelector('[data-load="down"]').removeAttribute('hidden');
        g.querySelector('[data-load="down"]').hidden=false;
        replacement=sec.querySelector('.topic-stream').cloneNode(true);
        history.init(sec);await settle();
        must('automatic GET',reads(),[before(10)]);
        older(host());
        click(g.querySelector('[data-load="down"]'));
      }else{
        visible=false;
        history.init(sec);await settle();
        older(host());
      }
      const h=host(),g=gapOf(h),response=answer(row(9),9,9,8);
      must('one busy request',[reads(),api.busy(g)],[[before(10)],true]);
      if(stale)document.documentElement.setAttribute('data-rid','next');
      visible=false;
      const live=replaceStream(replacement);
      ranges[0].resolve(response);await settle();
      must('old flight released',flightState(h,g),[false,false,false,false]);
      must('old answer discarded',[entryIds(h).includes('e9'),entryIds(live)],[false,queued?['e1','e10']:['e10']]);
      const next=queued?'v1 GET /s/livesession/topic?name=a&after=1&limit=50&stubs=1':before(10);
      must('only last user direction on same board',reads(),stale?[before(10)]:[before(10),next]);
      if(!stale){
        const n=queued?2:8;
        ranges[1].resolve(answer(row(n),n,n,7));await settle();
        must('fresh answer lands once',[entryIds(live),flightState(live,gapOf(live)),ranges.length],
          [queued?['e1','e2','e10']:['e8','e10'],[false,false,false,false],2]);
      }
    `);
  });
}

// Run the dashboard's draft collector and pick against the real history host.
const draftBridge = `
const {readAssetSource}=require('../wsdashboard/testdata/asset-source.cjs');
const lookups=[], notices=[], holds=new Set(), focused=[];
E.prototype.focus=function(){focused.push(this.id);};
window.WsBoardVirtual={holdTarget(name){holds.add(name);return ()=>holds.delete(name);}};
require('node:vm').runInNewContext(readAssetSource('wsdashboard','dashboard-tracker-palette.js'),{
  window, doc:document, rid:'session', framed:false, live:false, effectJumpEpoch:0, AbortController,
  region:()=>root, q:()=>[], boardTopicSection:topicOf, boardItem:()=>null,
  chipList:()=>[{topic:'a',id:42,answer:'private answer'}],
  topicNoteEntries:()=>[{kind:'panel',boardTopic:'a',id:'p1',value:'private panel note'}],
  sessionCurrent:()=>()=>true, onSessionReset(){}, cancelBoardJump(){},
  loadClosedTopic:async()=>true, boardStubTarget:async name=>topicOf(name),
  toast:key=>notices.push(key), wsT:key=>key,
  fetch:(url,opts)=>new Promise(resolve=>lookups.push({url,signal:opts.signal,
    reply:(results,complete=true)=>resolve({ok:true,json:async()=>({complete,results})})}))
});
const bridge=window.WsBoardPaletteBridge;
const anchor={topic:'a',entry:'e70',visibleAfter:30};
const panelHit={...anchor,kind:'board-panel',panel:'p1'};
const itemHit={...anchor,kind:'board-item',id:'42',settled:true};
async function lookup(){
  await waitUntil('draft anchor lookup',()=>lookups.length>0);
  must('selected topic held',Array.from(holds),['a']);
  return lookups[0];
}
`;

for(const panel of [true,false]) test('off-tail private '+(panel?'panel note':'answer')+' resolves only its exact jump ID',()=>{
  paletteCase('draft anchor',draftBridge+`
    const [h]=setup(0,100,99);
    const panel=${panel};
    const draft=bridge.rows().find(r=>r.title===(panel?'private panel note':'private answer'));
    must('no lookup on collection',lookups.length,0);
    const hit=panel?panelHit:itemHit;
    const pending=bridge.pick(draft,{origin:'keyboard'});
    const request=await lookup();
    must('only the public ID',request.url,'/s/session/board/search?mode=jump&q='+(panel?'p1':'42'));
    request.reply([{...hit,topic:'other',entry:'e6'},{...hit,panel:'p11',id:'421',entry:'e7'},
      {...hit,kind:'board-entry',entry:'e8'},hit]);
    await reply(0,answer(panel?panelRow(70,'p1',false):itemRow(70,42),70,70,69));
    await pending;
    must('one lookup',lookups.length,1);
    must('bounded cursor',ranges.map(r=>r.query),['name=a&before=71&limit=50&stubs=1']);
    must('visibleAfter',bounds(h),[[0,70,69],[70,100,29]]);
    must('focus',focused,[panel?'p1':'item-42']);
    must('released',[holds.size,api.seeks(),notices],[0,0,[]]);
  `);
});

test('mounted drafts and unanchored daemon answers need no lookup',()=>{
  paletteCase('local first',draftBridge+`
    setup(0,100,99,panelRow(100,'p1',false));
    await bridge.pick(bridge.rows().find(r=>r.panel));
    await bridge.pick({kind:'board-answer',topic:'a',id:'42',settled:true,score:1});
    must('local target focused',focused,['p1']);
    must('no extra requests',[lookups.length,ranges.length],[0,0]);
    must('unanchored keyboard result',notices,['js.whiteboard.jump.itemmissing']);
  `);
});

test('superseding a draft lookup aborts it and drops late hits',()=>{
  paletteCase('superseded',draftBridge+`
    setup(0,100,99,panelRow(100,'p1',false));
    const rows=bridge.rows();
    const pending=bridge.pick(rows.find(r=>r.id),{origin:'click'});
    const request=await lookup();
    await bridge.pick(rows.find(r=>r.panel));
    must('cancelled',[request.signal.aborted,holds.size],[true,0]);
    request.reply([itemHit]);
    await pending;
    must('only newer pick lands',[focused,ranges.length,notices,api.seeks()],[['p1'],0,[],0]);
  `);
});

test('incomplete draft lookup cannot authorize a historical click',()=>{
  paletteCase('incomplete',draftBridge+`
    setup(0,100,99);
    const pending=bridge.pick(bridge.rows().find(r=>r.id),{origin:'click'});
    (await lookup()).reply([itemHit],false);
    await pending;
    must('unavailable',[focused,ranges.length,notices],[[],0,['js.whiteboard.jump.itemmissing']]);
  `);
});

test('settled draft answer without a transition permits one explicit click fallback',()=>{
  runCase('draft fallback','(async function(){'+palettePrelude+draftBridge+`
    setup(0,10,9);
    const pending=bridge.pick(bridge.rows().find(r=>r.id),{origin:'click'});
    (await lookup()).reply([{kind:'board-item',topic:'a',id:'42',settled:true}]);
    await waitUntil('settled draft fallback',()=>requests.length>0);
    requests[0].resolve([{name:'a',html:full('a',itemRow(2,42)+row(10))}]);
    await pending;
    must('only one owner read',requests.map(r=>r.query),['name=a']);
    must('settled target',[focused,ranges.length,notices],[['item-42'],0,[]]);
    done();`);
});

for(const kind of ['board-item','board-answer']){
  test('palette Enter seeks settled '+kind+' beyond tail',()=>{
    paletteCase(kind,`
      var [h]=setup(0,100,99);
      var pending=pick({kind:'`+kind+`',id:'42',entry:'e70',settled:true,visibleAfter:30});
      await reply(0,answer(itemRow(70,42),70,70,69));
      must('transition target',(await pending).id,'item-42');
      must('transition cursor',ranges.map(r=>r.query),['name=a&before=71&limit=50&stubs=1']);
      must('land once',jumps,['item-42']);
      must('exclusive gaps',bounds(h),[[0,70,69],[70,100,29]]);
    `);
  });
}

test('palette undated legacy click alone gets a single owning fallback',()=>{
  runCase('legacy','(async function(){'+palettePrelude+`
    for(var origin of ['keyboard','click']){
      setup(0,10,9);requests=[];ranges=[];jumps=[];
      var pending=pick({kind:'board-item',id:'42',settled:true},{origin:origin});
      if(origin==='click'){
        await waitUntil('eligible fallback',()=>requests.length===1);
        must('owning topic',requests[0].query,'name=a');
        requests[0].resolve([{name:'a',html:full('a',itemRow(2,42)+row(10))}]);
      }
      var node=await pending;
      must('origin outcome',node&&node.id,origin==='click'?'item-42':null);
      must('no fabricated cursor',ranges.length,0);
      must('single fallback',requests.length,origin==='click'?1:0);
    }
    done();`);
});

test('palette open unmounted item never fetches history',()=>{
  paletteCase('open',`
    setup(0,10,9);
    for(var origin of ['keyboard','click'])must('open unavailable',await pick({kind:'board-item',id:'42'},{origin:origin}),null);
    must('no ranges',ranges.length,0);
  `);
});

test('palette failed bounded click uses exactly one eligible full fallback',()=>{
  runCase('fallback','(async function(){'+palettePrelude+`
    setup(0,100,99);
    var pending=pick({kind:'board-entry',entry:'e70',visibleAfter:30},{origin:'click'});
    await reply(0,null);
    await waitUntil('owning fallback',()=>requests.length===1);
    must('only owner',requests[0].query,'name=a');
    requests[0].resolve([{name:'a',html:full('a',row(70)+row(100))}]);
    must('fallback target',(await pending).id,'e70');
    must('single attempts',[ranges.length,requests.length],[1,1]);
    done();`);
});

test('palette visible panel failed body chunk never falls back',()=>{
  paletteCase('visible failure',`
    setup(0,10,9,panelRow(10,'p2',true));
    var pending=pick({kind:'board-entry',entry:'e10'},{origin:'click'});
    await reply(0,null);
    must('visible target',(await pending).id,'e10');
    must('body only',ranges.map(r=>r.query),['name=a&entry=e10']);
    must('failed body still lazy',!!root.querySelector('.entry-body[data-lazy]'),true);
    must('cleanup',api.seeks(),0);
  `);
});

for(const kind of ['board-entry','board-panel']){
  test('palette body chunk preserves exact '+kind+' version',()=>{
    paletteCase(kind,`
      var [h]=setup(0,100,99,panelRow(100,'p2',false));
      var pending=pick({kind:'`+kind+`',entry:'e70',panel:'p1',visibleAfter:30});
      await reply(0,answer(panelRow(70,'p1',true),70,70,69));
      await reply(1,{topic:'a',entry:'e70',body_html:'<strong>historical exact version</strong>',incarnation:''});
      var node=await pending;
      must('identity',node.id,'`+(kind==='board-panel'?'p1':'e70')+`');
      must('exact reads',ranges.map(r=>r.query),['name=a&before=71&limit=50&stubs=1','name=a&entry=e70']);
      must('body installed',!!h.querySelector('[id="e70"] .entry-body[data-lazy]'),false);
      must('exact body content',h.querySelector('[id="e70"] .entry-body').textContent,'historical exact version');
      must('other version unchanged',h.querySelector('[id="e100"] .entry-body').textContent,'version 100');
      must('one navigation',jumps,['`+(kind==='board-panel'?'p1':'e70')+`']);
      must('cleanup',api.seeks(),0);
    `);
  });
}

test('palette mid-gap seek pages both sides with every exact row once',()=>{
  paletteCase('mid-gap',`
    var [h]=setup(0,10,9);
    var pending=pick({kind:'board-entry',entry:'e5',visibleAfter:5});
    await reply(0,answer(lrows(4,5),4,5,3));await pending;
    must('split',bounds(h),[[0,4,3],[5,10,4]]);
    var sides=h.querySelectorAll('.history-gap[data-lazy]');
    var older=api.page(h,sides[0],true,50,null,true);
    await reply(1,answer(lrows(1,3),1,3,0));await idle(sides[0]);
    var newer=api.page(h,sides[1],false,50,null,true);
    await reply(2,answer(lrows(6,9),6,9,0));await idle(sides[1]);
    must('exclusive page cursors',ranges.slice(1).map(r=>r.query),['name=a&before=4&limit=50&stubs=1','name=a&after=5&limit=50&stubs=1']);
    must('exact rows',entryIds(h),Array.from({length:10},(_,i)=>'e'+(i+1)));
    must('no empty gaps',bounds(h),[]);
  `);
});

test('palette stale counts reaching zero probe both sides before removal',()=>{
  paletteCase('stale counts',`
    var [h]=setup(0,10,2);
    var pending=pick({kind:'board-entry',entry:'e5',visibleAfter:1});
    await reply(0,answer(row(5),5,5,4));
    await reply(1,answer(row(6),6,6,3));
    await reply(2,answer(row(4),4,4,3));await pending;
    must('zero estimates retain both sides',bounds(h),[[0,5,1],[5,10,1]]);
    var sides=h.querySelectorAll('.history-gap[data-lazy]');
    var nextSide=1,next=api.page(h,sides[1],false,50,null,true);
    await reply(3,answer(row(6),6,6,3));
    await reply(4,answer(row(7),7,7,2));await idle(sides[nextSide]);
    must('page zero still retains room',bounds(h),[[0,5,1],[6,10,1]]);
    next=api.page(h,sides[1],false,50,null,true);
    await reply(5,answer(lrows(7,9),7,9,0));await idle(sides[nextSide]);
    nextSide=0;next=api.page(h,sides[0],true,50,null,true);
    await reply(6,answer(lrows(1,4),1,4,0));await idle(sides[nextSide]);
    must('all rows',entryIds(h),Array.from({length:10},(_,i)=>'e'+(i+1)));
    must('no empty placeholders',bounds(h),[]);
  `);
});

for(const guard of ['abort','current','epoch']){
  test('palette '+guard+' guard rejects stale installs',()=>{
    paletteCase(guard,`
      var [h]=setup(0,100,99),controller=new AbortController(),current=true;
      var pending=pick({kind:'board-entry',entry:'e70',visibleAfter:30},{origin:'click',signal:controller.signal,current:()=>current});
      await waitUntil('transport boundary',()=>ranges.length===1);
      `+(guard==='abort'?'controller.abort();':guard==='current'?'current=false;':'api.epoch();')+`
      ranges[0].resolve(answer(row(70),70,70,69));
      must('stale result',await pending,null);
      must('no row installed',!!h.querySelector('[id="e70"]'),false);
      must('no navigation',jumps,[]);
      must('cleanup',api.seeks(),0);
    `);
  });
}

for(const outcome of ['success','failure','abort']){
  test('palette '+outcome+' cleans target protection with unrelated eviction active',()=>{
    paletteCase('protection '+outcome,`
      var [h]=setup(0,10,9,panelRow(10,'p1',true)+row(11)),controller=new AbortController();
      var target=h.querySelector('[data-row="e10"]');
      var pending=pick({kind:'board-entry',entry:'e10'},{origin:'click',signal:controller.signal});
      await waitUntil('pinned body request',()=>ranges.length===1);
      must('target alone protected',[api.protected(target),api.protected(h.querySelector('[data-row="e11"]'))],[true,false]);
      window.wbHistory.evictOffscreen(h,{offscreenTopic:true,force:true});
      await waitUntil('unrelated eviction',()=>!h.querySelector('[id="e11"]'));
      must('target retained',target.isConnected,true);
      `+(outcome==='abort'?'controller.abort();':'')+`
      ranges[0].resolve(`+(outcome==='success'?"{topic:'a',entry:'e10',body_html:'<strong>loaded</strong>',incarnation:''}":'null')+`);
      await pending;
      must('pin and registry cleared',[api.seeks(),api.protected(target)],[0,false]);
      // Seek opened e10's panel in this on-screen fixture; mark the topic off-window so
      // rollingRead's viewport-visible open-panel guard does not retain it after unpin.
      h.closest('.topic').setAttribute('data-wb-offwindow','parked');
      window.wbHistory.evictOffscreen(h,{offscreenTopic:true,force:true});
      await waitUntil('released target eviction',()=>!h.querySelector('[id="e10"]'));
    `);
  });
}

// Fold stubs: the served bar without members (page-fold.tmpl node-fold), its
// eager twin, and the bounded expansion answer. IDs are sparse on purpose:
// cursors are board-wide, so no count may come from a sequence distance.
const stubPrelude = palettePrelude + `
const BASE=Date.UTC(2026,11,28,4,0,33,357), MINUTE=60000, OFFSET=540;
window.wsT=(key,n)=>n===undefined?key:key+' '+n;
window.historyKit.seen=()=>({visible:true});
E.prototype.replaceWith=function(node){this.parent.insertBefore(node,this);this.remove();};
function stampOf(n){return new Date(BASE+(n+OFFSET)*MINUTE).toISOString().slice(0,16).replace('T',' ');}
function clockOf(n){return stampOf(n).slice(11);}
function isLog(n,o){return (o.logs||[]).includes(n);}
function itemsOf(n,o){return (o.items||{})[n]||[];}
function routeOf(n,o){const items=itemsOf(n,o);return (BASE+n*MINUTE)+'@'+OFFSET+(isLog(n,o)?'l':'')+(items.length?':'+items.join(','):'');}
function routesOf(ids,o){return ids.map(n=>routeOf(n,o||{})).join(' ');}
function eids(ids){return ids.map(n=>'e'+n);}
// The members of a fold, CreatedRows siblings behind their durable entry.
function members(ids,o){o=o||{};return ids.map(n=>
  '<article class="wb-entry '+(isLog(n,o)?'agent':'system')+'" data-entry="e'+n+'" id="e'+n+'"><time class="entry-at" data-at="'+(BASE+n*MINUTE)+'" data-stamp="'+stampOf(n)+'"></time>'+
  (isLog(n,o)?'<div class="entry-text">log '+n+'</div>':'')+'</article>'+
  itemsOf(n,o).map(i=>'<article class="wb-entry system timeline-ask" data-entry="ask:'+i+'" id="item-'+i+'"></article>').join('')).join('');}
function bar(ids,o,stub){
  o=o||{};
  const a=ids[0],z=ids.at(-1),logs=ids.filter(n=>isLog(n,o)),from=clockOf(a),to=clockOf(z),preview=logs.length?'log '+logs.at(-1):'';
  return '<div class="timeline-row" data-row="e'+a+'" data-count="'+ids.length+'" data-from="'+from+'" data-to="'+to+'">'+(o.owner?'<div class="owner-input"></div>':'')+
    '<details class="system-run wb-lfold'+(o.show?' wb-show-sys':'')+'" data-key="system:e'+a+'" data-history-anchor="e'+a+'"'+
    (stub?' data-stub="1" data-first="e'+a+'" data-last="e'+z+'" data-count="'+ids.length+'" data-log-count="'+logs.length+'" data-from="'+from+'" data-to="'+to+'" data-preview="'+preview+
      '" data-items="'+ids.flatMap(n=>itemsOf(n,o)).map(i=>'item-'+i).join(' ')+'" data-entries="'+eids(ids).join(' ')+'" data-routes="'+routesOf(ids,o)+'"':'')+(o.open?' open':'')+'>'+
    '<summary aria-expanded="false"><span class="wb-fbar"><span class="lbl">'+ids.length+'<span class="wb-range-at"></span></span><span class="wb-fl2"><span class="wb-fpv">'+preview+'</span></span></span></summary>'+
    (logs.length&&logs.length<ids.length?'<div class="wb-ftools"><button type="button" class="wb-fsys" aria-expanded="false">js.wb.fold.system '+(ids.length-logs.length)+'</button></div>':'')+
    (stub?'':members(ids,o))+'</details></div>';
}
function stub(ids,o){return bar(ids,o,true);}
function eager(ids,o){return bar(ids,o,false);}
function spread(first,count,step){return Array.from({length:count},(_,i)=>first+i*step);}
function expansion(ids,o){return {...answer(members(ids,o),ids[0],ids.at(-1),0),fold:{first:'e'+ids[0],last:'e'+ids.at(-1)}};}
function foldQuery(a,z){return 'name=a&fold=e'+a+'&through=e'+z+'&before='+(z+1)+'&limit=200';}
function pageQuery(n,limit){return 'name=a&before='+n+'&limit='+(limit||50)+'&stubs=1';}
function asked(from){return ranges.slice(from||0).map(r=>r.query);}
function folds(h){return h.querySelectorAll('.history-live details.wb-lfold');}
function foldRows(h){return h.querySelectorAll('.history-live > .timeline-row').filter(r=>r.querySelector('details.wb-lfold'));}
function mounted(node){return node.querySelectorAll('.wb-entry').map(n=>n.getAttribute('data-entry'));}
function toggled(f){document.on.toggle.forEach(fn=>fn({target:f}));}
function disclose(f,open){f.open=open!==false;toggled(f);}
function loadingOf(f){return [api.busy(f),f.hasAttribute('data-loading'),!!f.querySelector('.wb-fold-status')];}
function attrs(f,names){return names.map(k=>f.getAttribute('data-'+k));}
async function send(i,res){await reply(i,res);await drain();}
async function mount(rows){root=templates(parse(full('a',rows)));window.wbHistory.init(root);await drain();ranges=[];return root.querySelector('.wb-history');}
async function page(h,g,html,first,last,remaining,down){
  const i=ranges.length;
  must('page starts',api.page(h,g,!down,50),true);
  ranges[i].resolve(answer(html,first,last,remaining));
  await idle(g);await drain();
}
`;
function stubCase(name, body) { runCase(name, '(async function(){' + stubPrelude + body + '\nnoFull();must("no warnings",warnings,[]);done();'); }

test('sparse stub seams merge metadata only and expand each server span on its own', () => {
  stubCase('stub-seam', `
  const older={logs:[35],items:{31:[3]}},newer={logs:[64],items:{70:[7,8]}},both={logs:[35,64],items:{31:[3],70:[7,8]}},ids=[31,35,58,61,64,70];
  let [h,g]=setup(0,100,40);await drain();
  await page(h,g,stub([61,64,70],newer),61,99,60);
  must('members leave the gap, not the sequence distance',bounds(h),[[0,61,37]]);
  await page(h,g,stub([31,35,58],older),31,60,30);
  must('gap after the merge',bounds(h),[[0,31,34]]);
  const rows=foldRows(h),f=folds(h)[0];
  must('one bar without members',[rows.length,mounted(f)],[1,[]]);
  must('row metadata',attrs(rows[0],['row','count','from','to']),['e31','6',clockOf(31),clockOf(70)]);
  must('fold metadata',attrs(f,['key','history-anchor','stub','first','last','count','log-count','from','to','preview','items']),
    ['system:e31','e31','1','e31','e70','6','2',clockOf(31),clockOf(70),'log 64','item-3 item-7 item-8']);
  must('exact sparse members and routes',attrs(f,['entries','routes','segments']),[eids(ids).join(' '),routesOf(ids,both),'e31:e58 e61:e70']);
  must('summary',[f.querySelector('.lbl').textContent,f.querySelector('.wb-fpv').textContent,f.querySelector('.wb-fsys').textContent],
    ['js.wb.fold.count 6'+clockOf(31)+'–'+clockOf(70),'log 64','js.wb.fold.system 4']);
  const at=f.querySelector('.wb-range-at');
  must('range hover',[at.getAttribute('data-from-at'),at.getAttribute('data-to-at'),at.title],[String(BASE+31*MINUTE),String(BASE+70*MINUTE),stampOf(31)+' – '+clockOf(70)]);
  disclose(f);
  must('only the older span first',asked(2),[foldQuery(31,58)]);
  must('loading is visible and labelled',[loadingOf(f),f.querySelector('.wb-fold-status').getAttribute('role')],[[true,true,true],'status']);
  await send(2,expansion([31,35,58],older));
  must('then the newer span',asked(3),[foldQuery(61,70)]);
  must('older members in place',mounted(f),['e31','ask:3','e35','e58']);
  await send(3,expansion([61,64,70],newer));
  must('every member once and in order',mounted(f),['e31','ask:3','e35','e58','e61','e64','e70','ask:7','ask:8']);
  must('settled',[loadingOf(f),f.open,asked().length,attrs(rows[0],['count'])],[[false,false,false],true,4,['6']]);
  disclose(f,false);disclose(f);await drain();
  must('a mounted fold never asks again',asked().length,4);
  `);
});

test('a page merging into an open stub below keeps its node and fetches only the new span', () => {
  stubCase('stub-seam-down', `
  root=templates(parse(full('a',row(1)+lgap(1,100,40)+row(100))));window.wbHistory.init(root);
  const h=root.querySelector('.wb-history'),g=h.querySelector('.history-gap');h._wbRangeAuto=true;h._wbHistoryFilling=false;await drain();ranges=[];
  await page(h,g,stub([2,9]),2,20,60,true);
  const f=folds(h)[0];
  disclose(f);await send(1,expansion([2,9]));
  await page(h,g,stub([30,41]),21,45,30,true);
  must('older node survives open',[folds(h).length,folds(h)[0]===f,f.open],[1,true,true]);
  must('separate spans',attrs(f,['key','entries','segments']),['system:e2','e2 e9 e30 e41','e2:e9 e30:e41']);
  must('gap keeps member units',bounds(h),[[45,100,36]]);
  must('only the new span is asked',asked(3),[foldQuery(30,41)]);
  await send(3,expansion([30,41]));
  must('new members follow the mounted ones',mounted(f),['e2','e9','e30','e41']);
  `);
});

test('stub and eager members merge in both orders and only the stub span is fetched', () => {
  for (const order of ['eager older', 'stub older']) stubCase('mixed-' + order, `
  const older={logs:[35],items:{31:[3]}},newer={logs:[64],items:{70:[7]}},ids=[31,35,61,64,70],stubOlder=${order === 'stub older'};
  const [h,g]=setup(0,100,40);await drain();
  await page(h,g,(stubOlder?eager:stub)([61,64,70],newer),61,99,60);
  const kept=mounted(h).length;
  await page(h,g,(stubOlder?stub:eager)([31,35],older),31,60,30);
  const f=folds(h)[0],eagerIds=stubOlder?['e61','e64','e70','ask:7']:['e31','ask:3','e35'];
  must('one mixed fold keeps the eager members mounted',[folds(h).length,mounted(f)],[1,eagerIds]);
  must('all five are routed, asks are not members',attrs(f,['count','log-count','entries','items','preview']),['5','2',eids(ids).join(' '),'item-3 item-7','log 64']);
  must('eager routes equal the server tokens',f.getAttribute('data-routes'),routesOf(ids,{logs:[35,64],items:{31:[3],70:[7]}}));
  must('only the stub part has a span',f.getAttribute('data-segments'),stubOlder?'e31:e35':'e61:e70');
  must('gap count',bounds(h),[[0,31,35]]);
  disclose(f);
  must('one bounded request',asked(2),[stubOlder?foldQuery(31,35):foldQuery(61,70)]);
  await send(2,stubOlder?expansion([31,35],older):expansion([61,64,70],newer));
  must('members interleave in order',mounted(f),['e31','ask:3','e35','e61','e64','e70','ask:7']);
  must('no request for eager members',[asked().length,loadingOf(f)],[3,[false,false,false]]);
  `);
});

test('a stub seam merges up to 200 members and stays split past them', () => {
  stubCase('stub-cap', `
  const a=spread(1701,150,2),b=spread(1301,51,3),c=spread(701,149,4);
  const [h,g]=setup(0,2001,900);await drain();
  await page(h,g,stub(a),1701,2000,1700);
  await page(h,g,stub(b),1301,1700,1300);
  must('201 members stay two rows',foldRows(h).map(r=>attrs(r,['row','count'])),[['e1301','51'],['e1701','150']]);
  must('the refused seam leaves both spans alone',folds(h).map(f=>attrs(f,['entries','segments'])),[[eids(b).join(' '),null],[eids(a).join(' '),null]]);
  await page(h,g,stub(c),701,1300,700);
  must('exactly 200 join',foldRows(h).map(r=>attrs(r,['row','count'])),[['e701','200'],['e1701','150']]);
  must('its spans stay apart',folds(h)[0].getAttribute('data-segments'),'e701:e'+c.at(-1)+' e1301:e'+b.at(-1));
  must('gap count',bounds(h),[[0,701,550]]);
  // The 200-member cap is enforced unconditionally for stub, mixed and eager seams.
  const d=spread(1301,50,3);
  for(const [older,newer,wantOver,wantAt] of [
    [stub,eager,['51','150'],['200']],
    [eager,stub,['51','150'],['200']],
    [eager,eager,['51','150'],['200']]
  ]){
    const [h,g]=setup(0,2001,900);await drain();
    await page(h,g,newer(a),1701,2000,1700);await page(h,g,older(b),1301,1700,1300);
    must('201 stays split',foldRows(h).map(r=>r.getAttribute('data-count')),wantOver);
    const [h2,g2]=setup(0,2001,900);await drain();
    await page(h2,g2,newer(a),1701,2000,1700);await page(h2,g2,older(d),1301,1700,1300);
    must('200 merges',foldRows(h2).map(r=>r.getAttribute('data-count')),wantAt);
  }
  `);
});

test('a cut stub keeps exact sparse members, item routes and span, and never repeats held entries', () => {
  stubCase('stub-cut', `
  // Separate the mounted stub with an owner-input header so the cut stub
  // stays standalone for exact cut-only assertions; then verify the adjacent
  // SSR seam merge without an owner-input header right after.
  root=templates(parse(full('a',row(10)+lgap(10,90,20)+stub([83,90],{owner:true}))));window.wbHistory.init(root);
  const h=root.querySelector('.wb-history'),g=h.querySelector('.history-gap');h._wbRangeAuto=true;h._wbHistoryFilling=false;await drain();ranges.splice(0).forEach(r=>r.resolve(null));await drain();
  // e5 and e8 lie before the gap, e83 is a member of the mounted stub.
  const o={logs:[12,83],items:{8:[2],12:[4],77:[9],83:[11]}};
  await page(h,g,stub([5,8,12,40,77,83],o),12,89,3);
  const [f,served]=folds(h),part=[12,40,77];
  must('cut row',attrs(foldRows(h)[0],['row','count','from','to']),['e12','3',clockOf(12),clockOf(77)]);
  must('cut fold',attrs(f,['key','history-anchor','first','last','count','log-count','entries','items','segments']),
    ['system:e12','e12','e12','e77','3','1','e12 e40 e77','item-4 item-9','e12:e77']);
  must('cut routes',f.getAttribute('data-routes'),routesOf(part,o));
  must('three members left the gap',bounds(h),[[10,12,17]]);
  must('served stub with owner-input stays split',attrs(served,['entries','segments']),['e83 e90',null]);
  must('the preview left with its log',[f.getAttribute('data-preview'),f.querySelector('.wb-fpv').textContent],['','…']);
  disclose(f);
  must('the cut is asked by its own bounds',asked(1),[foldQuery(12,77)]);
  await send(1,expansion(part,o));
  must('members and recovered preview',[mounted(f),f.getAttribute('data-preview'),f.querySelector('.wb-fpv').textContent],[['e12','ask:4','e40','e77','ask:9'],'log 12','log 12']);
  // Without an owner-input header on the SSR stub, the cut stub merges into it.
  root=templates(parse(full('a',row(10)+lgap(10,90,20)+stub([83,90]))));window.wbHistory.init(root);
  const hm=root.querySelector('.wb-history'),gm=hm.querySelector('.history-gap');hm._wbRangeAuto=true;hm._wbHistoryFilling=false;await drain();ranges.splice(0).forEach(r=>r.resolve(null));await drain();
  await page(hm,gm,stub([5,8,12,40,77,83],o),12,89,3);
  must('cut stub merges into adjacent SSR stub',[folds(hm).length,attrs(foldRows(hm)[0],['row','count','from','to']),attrs(folds(hm)[0],['entries','segments'])],
    [1,['e12','5',clockOf(12),clockOf(90)],['e12 e40 e77 e83 e90','e12:e77 e83:e90']]);
  // A fully held stub adds nothing and takes nothing from the gap.
  const [h2,g2]=setup(0,200,9,stub([20,50,90])+row(200));await drain();ranges=[];
  await page(h2,g2,stub([50,90]),50,199,49);
  must('fully held page',[folds(h2).length,bounds(h2)],[1,[[0,50,9]]]);
  // A held entry between two missing ones cannot become one contiguous cut.
  const [h3,g3]=setup(0,200,9,stub([50])+row(200));await drain();ranges=[];
  await page(h3,g3,stub([40,50,60]),40,199,39);
  must('middle overlap refused whole',[folds(h3).length,bounds(h3),warnings.length,warnings[0].includes('misplaced cut')],[1,[[0,200,9]],1,true]);
  warnings=[];
  `);
});

test('an expansion mounts nothing without its exact markers and members, and only a retry asks again', () => {
  stubCase('stub-markers', `
  const ids=[20,30,40],bad={
    'missing fold':r=>{delete r.fold;}, 'null fold':r=>{r.fold=null;}, 'empty fold':r=>{r.fold={};},
    'wrong first':r=>{r.fold.first='e30';}, 'wrong last':r=>{r.fold.last='e30';}, 'numeric markers':r=>{r.fold={first:20,last:40};},
    'text first_seq':r=>{r.first_seq='20';}, 'narrow last_seq':r=>{r.last_seq=39;}, 'missing first_seq':r=>{delete r.first_seq;},
    'other topic':r=>{r.topic='b';}, 'other incarnation':r=>{r.incarnation='other';}, 'missing incarnation':r=>{delete r.incarnation;},
    'no html':r=>{delete r.rows_html;}, 'member short':r=>{r.rows_html=members([20,40]);}, 'member replaced':r=>{r.rows_html=members([20,31,40]);},
    'members reordered':r=>{r.rows_html=members([30,20,40]);}, 'member repeated':r=>{r.rows_html=members([20,30,30,40]);},
    'owner wrapper':r=>{r.rows_html='<div class="owner-input"></div>'+r.rows_html;}, 'row wrapper':r=>{r.rows_html=eager(ids);}
  };
  for(const [mode,spoil] of [...Object.entries(bad),['404',null]]){
    api.reset();
    const h=await mount(stub(ids)+row(100)),f=folds(h)[0];
    disclose(f);
    const res=expansion(ids);if(spoil)spoil(res);
    await send(0,spoil?res:null);
    const button=f.querySelector('.wb-fold-retry');
    must(mode+' leaves the closed state recoverable',[mounted(f),api.busy(f),f.hasAttribute('data-loading'),!!button&&button.textContent,api.slots()],[[],false,false,'js.audit.err.retry',[0,0]]);
    must(mode+' does not retry alone',[await api.expand(f),asked().length],[false,1]);
    click(button);
    must(mode+' retries the same span',asked(),[foldQuery(20,40),foldQuery(20,40)]);
    await send(1,expansion(ids));
    must(mode+' recovers',[mounted(f),loadingOf(f),f.open],[eids(ids),[false,false,false],true]);
  }
  // Closing drops the failure, so the next open is a fresh attempt.
  api.reset();
  const h=await mount(stub(ids)+row(100)),f=folds(h)[0];
  disclose(f);await send(0,null);disclose(f,false);
  must('closing clears the failure',f.querySelector('.wb-fold-status'),null);
  disclose(f);must('reopening asks',asked().length,2);await send(1,expansion(ids));
  must('reopened members',mounted(f),eids(ids));
  `);
});

test('expand-all queues at most three reads, joins one flight per fold and keeps cancelled slots', () => {
  stubCase('stub-queue', `
  const spans=[[1,3],[11,14],[21,25],[31,36],[41,47]];
  const h=await mount(spans.map(s=>stub(s)).join('')+row(100)),list=folds(h);
  const all=document.createElement('button');all.className='wb-fall';h.appendChild(all);click(all);
  must('expand-all opens every stub',list.map(f=>f.open),[true,true,true,true,true]);
  list.forEach(toggled);
  must('three run, two wait',[asked(),api.slots()],[spans.slice(0,3).map(s=>foldQuery(...s)),[3,2]]);
  must('waiting folds show loading too',list.map(f=>f.getAttribute('data-loading')),['1','1','1','1','1']);
  const first=api.expand(list[1]),second=api.expand(list[1]);toggled(list[1]);
  must('one flight per fold',[first===second,asked().length],[true,3]);
  disclose(list[0],false);disclose(list[4],false);
  must('closing releases the nodes, not the running slot',[loadingOf(list[0]),loadingOf(list[4]),asked().length,api.slots()],[[false,false,false],[false,false,false],3,[3,1]]);
  await send(0,expansion(spans[0]));
  must('a late answer frees its slot and mounts nothing',[mounted(list[0]),asked(3),api.slots()],[[],[foldQuery(31,36)],[3,0]]);
  await send(1,expansion(spans[1]));
  must('joined callers share the result',[await first,mounted(list[1]),api.slots()],[true,['e11','e14'],[2,0]]);
  // Reopening before the cancelled read settles asks anew.
  disclose(list[3],false);disclose(list[3]);
  must('a reopened fold owns a new read',[asked(4),api.slots()],[[foldQuery(31,36)],[3,0]]);
  await send(3,expansion(spans[3]));
  must('the cancelled answer is ignored',[mounted(list[3]),loadingOf(list[3])],[[],[true,true,true]]);
  await send(4,expansion(spans[3]));
  must('the live answer mounts',mounted(list[3]),['e31','e36']);
  ranges[2].reject(Error('fixture reject'));await drain();
  must('a rejected read frees its slot and offers a retry',[!!list[2].querySelector('.wb-fold-retry'),mounted(list[2]),api.slots()],[true,[],[0,0]]);
  disclose(list[4]);await send(5,expansion(spans[4]));
  must('the never-started fold still loads',[asked().length,mounted(list[4])],[6,['e41','e47']]);
  `);
});

test('reset, release, detach, closing, moves and owner, topic or board changes drop pending expansions silently', () => {
  for (const mode of ['reset', 'release', 'detach', 'closed', 'moved', 'owner', 'topic', 'board']) stubCase('stub-cancel-' + mode, `
  const mode=${JSON.stringify(mode)},spans=[[1,3],[11,14],[21,25],[31,36]];
  const h=await mount(spans.map(s=>stub(s)).join('')+row(100)),list=folds(h),answers=spans.map(s=>expansion(s));
  list.forEach(f=>disclose(f));
  must('three reads and one waiting',[asked().length,api.slots()],[3,[3,1]]);
  // A new hash at the same time must not turn any of these into a retry.
  topicOf('a').setAttribute('data-th','v2');
  if(mode==='reset')window.wbHistory.reset();
  if(mode==='release')window.wbHistory.releasePending(h);
  if(mode==='detach')h.remove();
  // The toggle event trails the property, so the answer can land first.
  if(mode==='closed')list.forEach(f=>{f.open=false;});
  if(mode==='moved')list.forEach(f=>h.querySelector('.history-live').appendChild(f));
  if(mode==='owner')h._wbRollingOwner='other';
  if(mode==='topic')topicOf('a').setAttribute('data-topic','other');
  if(mode==='board')document.documentElement.setAttribute('data-board-incarnation','next');
  if(mode==='reset'||mode==='release')must('released at once',[list.map(f=>loadingOf(f)[0]),api.slots()],[[false,false,false,false],[3,0]]);
  for(let i=0;i<3;i++)await send(i,answers[i]);
  must('late answers mount nothing, fail nothing and start nothing',[list.map(mounted),list.map(loadingOf),asked().length,api.slots()],
    [[[],[],[],[]],[[false,false,false],[false,false,false],[false,false,false],[false,false,false]],3,[0,0]]);
  if(mode==='reset'||mode==='release'||mode==='board'){
    toggled(list[0]);
    must('the live fold asks again',asked(3),[foldQuery(1,3)]);
    await send(3,expansion(spans[0]));
    must('and mounts',mounted(list[0]),['e1','e3']);
  }
  `);
});

test('a topic hash or image stamp change under open stubs ends running and queued reads in a retry', () => {
  for (const mode of ['topic hash', 'image stamp']) stubCase('stub-outdated-' + mode, `
  const mode=${JSON.stringify(mode)},spans=[[1,3],[11,14],[21,25],[31,36]];
  const h=await mount(spans.map(s=>stub(s)).join('')+row(100)),list=folds(h);
  const images=document.createElement('template');images.setAttribute('data-history-images','one');root.appendChild(images);
  list.forEach(f=>disclose(f));
  must('three reads and one waiting',[asked().length,api.slots()],[3,[3,1]]);
  if(mode==='topic hash')topicOf('a').setAttribute('data-th','v2');
  else images.setAttribute('data-history-images','two');
  await send(0,expansion(spans[0]));
  await send(1,null);
  ranges[2].reject(Error('fixture reject'));await drain();
  must('stale members are rejected and every open stub offers a retry',[list.map(mounted),list.map(f=>f.open),list.map(loadingOf),list.map(f=>!!f.querySelector('.wb-fold-retry'))],
    [[[],[],[],[]],[true,true,true,true],[[false,false,true],[false,false,true],[false,false,true],[false,false,true]],[true,true,true,true]]);
  must('the queued read never starts and nothing asks alone',[asked().length,api.slots(),await api.expand(list[0]),await api.expand(list[3]),asked().length],[3,[0,0],false,false,3]);
  // The once running and the once queued fold both recover without closing.
  for(const [n,i] of [[3,0],[4,3]]){
    click(list[i].querySelector('.wb-fold-retry'));
    must('retry asks the same span',asked(n),[foldQuery(...spans[i])]);
    await send(n,expansion(spans[i]));
    must('and mounts under the new binding',[mounted(list[i]),loadingOf(list[i]),list[i].open],[eids(spans[i]),[false,false,false],true]);
  }
  `);
});

test('the system toggle survives stub merges and matches mounted eager folds', () => {
  stubCase('stub-show-sys', `
  const o={logs:[35,64],items:{31:[3]}},ids=[31,35,61,64,70];
  const button=f=>{const b=f.querySelector('.wb-fsys');return [f.classList.contains('wb-show-sys'),b.getAttribute('aria-expanded'),b.textContent];};
  const [h,g]=setup(0,100,40);await drain();
  await page(h,g,stub([61,64,70],o),61,99,60);
  click(folds(h)[0].querySelector('.wb-fsys'));
  must('stub toggle',button(folds(h)[0]),[true,'true','js.wb.fold.system.hide']);
  await page(h,g,eager([31,35],o),31,60,30);
  const f=folds(h)[0];
  must('merge keeps the toggle',button(f),[true,'true','js.wb.fold.system.hide']);
  click(f.querySelector('.wb-fsys'));
  must('system count spans unmounted members, never asks',button(f),[false,'false','js.wb.fold.system 3']);
  click(f.querySelector('.wb-fsys'));
  disclose(f);await send(2,expansion([61,64,70],o));
  must('expansion keeps the toggle',button(f),[true,'true','js.wb.fold.system.hide']);
  const saved=window.wbHistory.capture(root);
  must('one keyed state',saved[0].folds.find(v=>v[0]==='system:e31'),['system:e31',{first:31,last:70,stub:true,open:true,show:true}]);
  // The live render serves the same run eagerly.
  const twin=await mount(eager(ids,o)+row(100)),e=folds(twin)[0];
  window.wbHistory.restore(root,saved);await drain();
  must('eager twin takes the state without a read',[e.open,button(e),asked()],[true,[true,'true','js.wb.fold.system.hide'],[]]);
  click(e.querySelector('.wb-fsys'));
  must('eager and stub count the same system members',button(e),[false,'false','js.wb.fold.system 3']);
  const back=window.wbHistory.capture(root);
  must('eager state has the same span',back[0].folds.find(v=>v[0]==='system:e31'),['system:e31',{first:31,last:70,stub:false,open:true,show:false}]);
  const next=await mount(stub(ids,o)+row(100)),s=folds(next)[0];
  window.wbHistory.restore(root,back);
  must('a stub twin opens and asks what the cache lacks',[s.open,button(s),asked()],[true,[false,'false','js.wb.fold.system 3'],[foldQuery(31,70)]]);
  await send(0,expansion(ids,o));
  must('members match the eager twin',mounted(s),mounted(e));
  // An unchanged topic remounts them from its cache before the frame settles.
  const again=await mount(stub(ids,o)+row(100));
  window.wbHistory.restore(root,window.wbHistory.capture(root).map(v=>({...v,folds:back[0].folds})));
  must('cached members need no read',[mounted(folds(again)[0]),asked()],[mounted(e),[]]);
  const changed=await mount(stub(ids,o)+row(100));topicOf('a').setAttribute('data-th','v2');
  disclose(folds(changed)[0]);
  must('a changed topic never reuses them',[mounted(folds(changed)[0]),asked()],[[],[foldQuery(31,70)]]);
  await send(0,null);
  `);
});

test('eviction drops fetched members but keeps routes, eager members and a cache or bounded way back', () => {
  stubCase('stub-evict', `
  const o={logs:[64],items:{70:[7]}},order=['e31','e35','e61','e64','e70','ask:7'];
  const [h,g]=setup(0,100,40);await drain();
  await page(h,g,stub([61,64,70],o),61,99,60);await page(h,g,eager([31,35]),31,60,30);
  const f=folds(h)[0],r=foldRows(h)[0];
  disclose(f);await send(2,expansion([61,64,70],o));
  must('expanded',mounted(f),order);
  let sp=api.spacer(h,r,35);
  must('spacer counts members',[!!sp,sp.getAttribute('data-count'),sp.getAttribute('data-row')],[true,'5','e31']);
  const html=api.cachedRow(sp.getAttribute('data-wb-history-cache'));
  must('only the eager part is serialized',eids([31,35,61,64,70]).concat('item-7').map(id=>html.includes('id="'+id+'"')),[true,true,false,false,false,false]);
  must('every member stays known',api.evicted(h),['e31','e31','e35','e61','e64','e70']);
  must('an item jump restores the row from its cache',[window.wbHistory.loadTarget(root,'item-7')?.id,mounted(folds(h)[0]),asked().length],['item-7',order,3]);
  sp=api.spacer(h,foldRows(h)[0],35);api.reset();
  api.unroll(h,sp);
  must('without the cache it asks only the stub span',[mounted(folds(h)[0]),asked(3)],[['e31','e35'],[foldQuery(61,70)]]);
  await send(3,expansion([61,64,70],o));
  must('restored',mounted(folds(h)[0]),order);
  // Evicting mid-flight cancels the read and stores no loading state.
  api.reset();
  const live=await mount(stub([20,30])+row(100)),pending=folds(live)[0];
  disclose(pending);
  sp=api.spacer(live,foldRows(live)[0],35);
  must('pending read released',[loadingOf(pending),api.cachedRow(sp.getAttribute('data-wb-history-cache')).includes('data-loading')],[[false,false,false],false]);
  await send(0,expansion([20,30]));
  must('late answer stays out',[mounted(pending),mounted(live)],[[],['e100']]);
  `);
});

test('held and sought stubs refuse eviction, and a held stub yields to its authoritative copy once', () => {
  stubCase('stub-hold', `
  const [h,g]=setup(0,100,40,stub([20,30])+row(100));await drain();ranges=[];
  const r=foldRows(h)[0],f=folds(h)[0];
  must('hold',[window.wbHistory.hold(r),api.spacer(h,r,35)],[true,null]);
  await page(h,g,eager([20,30]),20,99,19);
  must('the copy replaces the held stub in place',[folds(h).length,folds(h)[0]===f,mounted(h),bounds(h)],[1,false,['e20','e30','e100'],[[0,20,40]]]);
  const live=await mount(stub([40,50])+row(100)),s=folds(live)[0];
  must('a jump into a stub waits',window.wbHistory.loadTarget(root,'e50'),null);
  must('the sought row cannot roll away',api.spacer(live,foldRows(live)[0],35),null);
  await send(0,expansion([40,50]));
  must('landed',[jumps.at(-1),s.open],['e50',true]);
  must('released after landing',!!api.spacer(live,foldRows(live)[0],35),true);
  `);
});

test('item, check and entry jumps expand the stub that routes them and never read the whole topic', () => {
  stubCase('stub-jump', `
  const o={logs:[64],items:{31:[3],70:[7]}};
  for(const [id,member] of [['item-7','item-7'],['check-7','item-7'],['e64','e64'],['e70','e70']]){
    jumps.length=0;
    const [h,g]=setup(0,100,40);await drain();ranges=[];
    await page(h,g,stub([61,64,70],o),61,99,60);await page(h,g,stub([31,35],o),31,60,30);
    must(id+' starts from the bar',[window.wbHistory.loadTarget(root,id),jumps],[null,[]]);
    must(id+' asks bounded spans',asked(2),[foldQuery(31,35)]);
    await send(2,expansion([31,35],o));await send(3,expansion([61,64,70],o));
    must(id+' lands on the member',[jumps,folds(h)[0].open,folds(h)[0].classList.contains('wb-show-sys')],[[member],true,id!=='e64']);
  }
  // A failed expansion never lands. Its claimed outcome stays unknown.
  api.reset();jumps.length=0;
  const h=await mount(stub([61,64,70],o)+row(100)),f=folds(h)[0];
  must('first try waits',window.wbHistory.loadTarget(root,'item-7'),null);
  const outcome=window.wbHistory.target('item-7');
  await send(0,null);
  must('unknown, not absent',[await outcome,jumps,!!f.querySelector('.wb-fold-retry')],['unknown',[],true]);
  must('an explicit second jump retries',[window.wbHistory.loadTarget(root,'item-7'),asked().length],[null,2]);
  await send(1,expansion([61,64,70],o));
  must('and lands',jumps,['item-7']);
  `);
});

test('a restored page reopens cut and split stubs once, the oldest overlapping range deciding', () => {
  stubCase('stub-restore', `
  const state=(first,last,open,show)=>['system:e'+first,{first,last,stub:true,open,show}];
  const shown=f=>[f.getAttribute('data-key'),f.open,f.classList.contains('wb-show-sys')];
  async function restored(ids,states,html,first){
    api.reset();
    root=templates(parse(lsec('a',0,100,40,row(100))));ranges=[];
    const entries=eids(ids.concat(100));
    window.wbHistory.restore(root,[{key:'a',shown:true,rows:['e'+ids[0],'e100'],entries,entryCount:entries.length,loaded:[],folds:states,pending:[],panels:[]}]);
    must('one bounded restore page',asked(),[pageQuery(100)]);
    await send(0,answer(html,first,99,first-1));
    return folds(root.querySelector('.wb-history'));
  }
  const ids=[31,35,58,61,64,70],o={logs:[35,64]};
  // The page cut the older end: neither the key nor the first row matches.
  let list=await restored(ids,[state(31,70,true,true)],stub([58,61,64,70],o),58);
  must('older end cut',[list.map(shown),asked(1)],[[['system:e58',true,true]],[foldQuery(58,70),pageQuery(58)]]);
  await send(1,expansion([58,61,64,70],o));
  await send(2,answer(row(31)+row(35),31,57,30));
  must('restore stops at the oldest admitted entry',[mounted(list[0]),entryIds(root),asked().length],
    [eids([58,61,64,70]),eids(ids.concat(100)),3]);
  list=await restored(ids,[state(31,70,true,true)],stub([31,35],o)+row(58)+stub([61,64,70],o),31);
  must('every split part reopens',[list.map(shown),asked(1)],[[['system:e31',true,true],['system:e61',true,true]],[foldQuery(31,35),foldQuery(61,70)]]);
  await send(1,expansion([31,35],o));await send(2,expansion([61,64,70],o));
  must('split members once',[list.map(mounted),asked().length],[[eids([31,35]),eids([61,64,70])],3]);
  // Swap order put the newer range first in the snapshot.
  list=await restored(ids,[state(61,70,true,true),state(31,58,false,false)],stub(ids,o),31);
  must('oldest range wins a merge',[list.map(shown),asked().length],[[['system:e31',false,false]],1]);
  list=await restored(ids,[state(61,70,true,true),state(31,58,false,false)],stub([58,61,64,70],o),58);
  must('oldest range wins a cut merge',[list.map(shown),asked(1)],[[['system:e58',false,false]],[pageQuery(58)]]);
  await send(1,answer(row(31)+row(35),31,57,30));
  must('closed fold stays closed',[list.map(shown),asked().length],[[['system:e58',false,false]],2]);
  list=await restored(ids,[state(61,70,false,false),state(31,58,true,true)],stub(ids,o),31);
  must('oldest open range wins too',[list.map(shown),asked(1)],[[['system:e31',true,true]],[foldQuery(31,70)]]);
  await send(1,null);
  // An eager page over the same range takes the state without a read.
  list=await restored(ids,[state(31,70,true,true)],eager(ids,o),31);
  must('eager page',[list.map(shown),asked().length],[[['system:e31',true,true]],1]);
  // A second swap before the page lands carries the saved range on.
  root=templates(parse(lsec('a',0,100,40,row(100))));ranges=[];api.reset();
  window.wbHistory.restore(root,[{key:'a',shown:true,rows:['e31','e100'],entries:eids(ids.concat(100)),entryCount:7,loaded:[],folds:[state(31,70,true,true)],pending:[],panels:[]}]);
  const carried=window.wbHistory.capture(root);
  root=templates(parse(lsec('a',0,100,40,row(100))));
  window.wbHistory.restore(root,carried);
  must('interrupted restore asks for the new host',asked(),[pageQuery(100),pageQuery(100)]);
  await send(0,answer(stub(ids,o),31,99,30));await send(1,answer(stub(ids,o),31,99,30));
  list=folds(root.querySelector('.wb-history'));
  must('carried state reopens once',[list.map(shown),asked(2)],[[['system:e31',true,true]],[foldQuery(31,70)]]);
  await send(2,expansion(ids,o));
  must('carried members',[mounted(list[0]),asked().length],[eids(ids),3]);
  `);
});

test('SSR seam merges cover stub+eager, eager+stub, eager+eager, and respect owner-input and non-foldable boundaries', () => {
  stubCase('ssr-seam-merge', `
  // 1. SSR eager fold + incoming page stub fold -> merges into mixed fold, keeping SSR eager entries mounted.
  let [h,g]=setup(0,100,40,eager([70,80],{logs:[80]})+row(100));await drain();ranges=[];
  await page(h,g,stub([40,50]),40,69,39);
  let f=folds(h)[0];
  must('stub merges into SSR eager',[folds(h).length,mounted(f),attrs(f,['stub','entries','segments','preview'])],
    [1,['e70','e80'],['1','e40 e50 e70 e80','e40:e50','log 80']]);
  disclose(f);
  must('only incoming stub span fetched',asked(1),[foldQuery(40,50)]);
  await send(1,expansion([40,50]));
  must('mixed SSR+stub members in order',mounted(f),['e40','e50','e70','e80']);

  // 2. SSR stub fold + incoming page eager fold -> merges into mixed fold.
  [h,g]=setup(0,100,40,stub([70,80],{logs:[80]})+row(100));await drain();ranges=[];
  await page(h,g,eager([40,50]),40,69,39);
  f=folds(h)[0];
  must('eager merges into SSR stub',[folds(h).length,mounted(f),attrs(f,['stub','entries','segments','preview'])],
    [1,['e40','e50'],['1','e40 e50 e70 e80','e70:e80','log 80']]);
  disclose(f);
  must('only SSR stub span fetched',asked(1),[foldQuery(70,80)]);
  await send(1,expansion([70,80],{logs:[80]}));
  must('mixed eager+SSR stub members in order',mounted(f),['e40','e50','e70','e80']);

  // 3. SSR eager fold + incoming page eager fold -> merges into single eager fold (no stub).
  [h,g]=setup(0,100,40,eager([70,80])+row(100));await drain();ranges=[];
  await page(h,g,eager([40,50]),40,69,39);
  f=folds(h)[0];
  must('eager merges into SSR eager',[folds(h).length,mounted(f),attrs(f,['stub','key'])],[1,['e40','e50','e70','e80'],[null,'system:e40']]);

  // 4. Newer SSR fold carrying .owner-input blocks merge for both eager and stub pages.
  for(const kind of [eager,stub]){
    [h,g]=setup(0,100,40,eager([70,80],{owner:true})+row(100));await drain();ranges=[];
    await page(h,g,kind([40,50]),40,69,39);
    must('owner-input on newer blocks merge',foldRows(h).map(r=>attrs(r,['row','count'])),[['e40','2'],['e70','2']]);
  }

  // 5. Older incoming fold carrying .owner-input DOES merge into newer SSR fold without .owner-input, preserving .owner-input before <details>.
  [h,g]=setup(0,100,40,eager([70,80])+row(100));await drain();ranges=[];
  await page(h,g,eager([40,50],{owner:true}),40,69,39);
  must('owner-input on older merges and preserves header',[foldRows(h).length,foldRows(h)[0].firstElementChild.matches('.owner-input'),mounted(folds(h)[0])],
    [1,true,['e40','e50','e70','e80']]);

  // 6. Non-foldable row between folds blocks merge.
  [h,g]=setup(0,100,40,row(65)+eager([70,80])+row(100));await drain();ranges=[];
  await page(h,g,eager([40,50]),40,64,39);
  must('non-foldable row blocks merge',foldRows(h).map(r=>attrs(r,['row','count'])),[['e40','2'],['e70','2']]);

  // 7. rangeFillGap calls kit.keep(h) when merging into an adjacent SSR fold.
  [h,g]=setup(0,100,40,eager([70,80])+row(100));await drain();ranges=[];
  let keepApplied=0;
  const origKeep=window.historyKit.keep;
  window.historyKit.keep=function(node,opt){const k=origKeep.apply(this,arguments);if(!opt||opt.capture!==false){const ap=k.apply;k.apply=function(){keepApplied++;return ap&&ap.apply(this,arguments);};}return k;};
  try{
    const fullDoc=templates(parse(full('a',gap(false,row(10)+eager([40,70,80]))+row(100))));
    must('rangeFillGap fills and merges into SSR fold',api.fill(g,fullDoc),1);
    must('kit.keep applied across SSR seam merge',[keepApplied,folds(h).length,mounted(folds(h)[0])],[1,1,['e40','e70','e80']]);
  }finally{window.historyKit.keep=origKeep;}
  `);
});

test('pageCapture measures adjacent SSR fold edges before merge so click budget counts net growth only', () => {
  runCase('ssr-edge-growth', `(async function(){` + phasePrelude + `
  const [h,g]=setup(0,201,200,fold(201,210));await drain();
  const reads=[],rect=E.prototype.getBoundingClientRect;
  E.prototype.getBoundingClientRect=function(){
    if(!this.matches('.timeline-row'))return rect.call(this);
    reads.push([this.getAttribute('data-row'),lp.phase()]);
    // SSR fold starts tall (965px) and stays 965px when a closed fold merges into it;
    // a standalone row adds 1000px.
    const height=this.querySelector('details')?965:1000;
    return {top:0,bottom:height,height};
  };
  api.load(h,g,'up');
  // Page 1 merges into SSR fold e201..e210 with 0 net growth -> click MUST request page 2.
  ranges[0].resolve(answer(fold(161,200),151,200,150));await drain();
  check('merged into SSR fold with 0 net growth so second page is requested',ranges.map(r=>r.query),
    ['name=a&before=201&limit=50&stubs=1','name=a&before=151&limit=50&stubs=1']);
  check('SSR edge was measured in pre-write read phase',reads.some(r=>r[0]==='e201'&&r[1]==='read'),true);
  ranges[1].resolve(answer(row(100),51,100,50));await drain();
  check('stopped after standalone 1000px row',ranges.length,2);
  check('SSR fold holds merged entries',h.querySelectorAll('details').map(f=>f.querySelectorAll('.wb-entry').length),[50]);
  done();`);
});

test('rangeLabel and labelFold render 1-event system-only inline summaries with SSR parity and 7cce9bd7 time attributes', () => {
  stubCase('single-sys-label', `
  window.wsT=(key,n,range)=>key==='js.wb.fold.count'?(n+' events · '+(range||'')):key==='js.wb.fold.empty'?'System events only':key;
  function makeFold(inner,attrsExtra){
    const div=parse('<div class="timeline-row" data-row="e10" data-count="1" data-from="12:00" data-to="12:00"><details class="system-run wb-lfold" data-key="system:e10" data-history-anchor="e10"'+(attrsExtra||'')+'><summary aria-expanded="false"><span class="wb-fbar"><span class="lbl">1 events · <span class="wb-range-at">12:00</span></span><span class="wb-fl2"><span class="wb-fpv wb-fpv-none">System events only</span></span></span></summary>'+inner+'</details></div>');
    return div.querySelector('details.wb-lfold');
  }

  // 1. Mounted .entry-text system event: omits count prefix, strips chrome, clamps to 120 runes + ellipsis, escapes HTML via textContent.
  const longText='Plain <script>&"quote" '+('雪'.repeat(120));
  const fText=makeFold('<article class="wb-entry system" id="e10" data-entry="e10"><div class="entry-line"><span class="entry-text"><time class="entry-at" data-at="1000" data-stamp="2026-12-08 12:00">12:00</time><span class="sep"> — </span><span class="body"></span><span class="ptag">current</span><span class="entry-imported">imported</span></span></div></article>');
  fText.querySelector('.body').textContent=longText;
  window.wbHistory.labelFold(fText,'12:00','12:00');
  const pvText=fText.querySelector('.wb-fpv');
  must('entry-text omits count prefix',fText.querySelector('.lbl').textContent,'12:00');
  must('entry-text preview clamped & safe',[Array.from(pvText.textContent).length,pvText.textContent.startsWith('Plain <script>&"quote" '),pvText.textContent.endsWith('…'),pvText.children.length,pvText.classList.contains('wb-fpv-none')],[121,true,true,0,false]);
  const rt=fText.querySelector('.wb-range-at');
  must('entry-text range attrs',[rt.getAttribute('data-from-at'),rt.getAttribute('data-to-at'),rt.title],['1000','1000','2026-12-08 12:00 – 12:00']);

  // 2. Non-.entry-text system rows using data-fold-preview: node-answer, node-timelineask (with bundled ask), item history card.
  const cases=[
    ['node-answer','<article class="wb-entry system owner" id="e10" data-entry="e10" data-fold-preview="Item (02) answered [policy]: a"><details class="timeline-answer"><summary><time class="entry-at" data-at="1000" data-stamp="2026-12-08 12:00">12:00</time></summary></details></article>','Item (02) answered [policy]: a','1000'],
    ['node-timelineask-bundled','<article class="wb-entry system timeline-ask" id="e10" data-entry="e10" data-fold-preview="Item (01) added [policy]."><time class="entry-at" data-at="1000" data-stamp="2026-12-08 12:00">12:00</time></article><article class="wb-entry system timeline-ask" data-entry="ask:11"><time class="entry-at" data-at="2000" data-stamp="2026-12-08 12:05">12:05</time></article>','Item (01) added [policy].','2000'],
    ['item-history-card','<article class="wb-entry system" id="e10" data-entry="e10" data-history-item="5" data-fold-preview="(05) · Commented: needs &amp; detail"><div class="srow wb-hitem"><time class="entry-at" data-at="1000" data-stamp="2026-12-08 12:00">12:00</time></div></article>','(05) · Commented: needs & detail','1000']
  ];
  for(const [name,html,wantPv,wantToAt] of cases){
    const f=makeFold(html);
    window.wbHistory.labelFold(f,'12:00',wantToAt==='2000'?'12:05':'12:00');
    const pv=f.querySelector('.wb-fpv'), at=f.querySelector('.wb-range-at');
    must(name+' omits count prefix',f.querySelector('.lbl').textContent,wantToAt==='2000'?'12:00–12:05':'12:00');
    must(name+' uses data-fold-preview',[pv.textContent,pv.classList.contains('wb-fpv-none'),at.getAttribute('data-to-at')],[wantPv,false,wantToAt]);
  }

  // 3. Empty preview on 1-event system-only fold: omits count prefix, falls back to js.wb.fold.empty with wb-fpv-none.
  const fEmpty=makeFold('<article class="wb-entry system" id="e10" data-entry="e10"><div class="entry-line"><span class="entry-text"><time class="entry-at" data-at="1000" data-stamp="2026-12-08 12:00">12:00</time><span class="sep"> — </span></span></div></article>');
  window.wbHistory.labelFold(fEmpty,'12:00','12:00');
  must('empty single-sys omits count and sets wb-fpv-none',[fEmpty.querySelector('.lbl').textContent,fEmpty.querySelector('.wb-fpv').textContent,fEmpty.querySelector('.wb-fpv').classList.contains('wb-fpv-none')],
    ['12:00','System events only',true]);

  // 4. 1-event log fold keeps count prefix and log preview (no wb-fpv-none).
  const fLog=makeFold('<article class="wb-entry agent" id="e10" data-entry="e10"><div class="entry-line"><span class="entry-text"><time class="entry-at" data-at="1000" data-stamp="2026-12-08 12:00">12:00</time><span class="sep"> — </span>solo agent log</span></div></article>');
  window.wbHistory.labelFold(fLog,'12:00','12:00');
  must('single log keeps count prefix',[fLog.querySelector('.lbl').textContent,fLog.querySelector('.wb-fpv').textContent,fLog.querySelector('.wb-fpv').classList.contains('wb-fpv-none')],
    ['1 events · 12:00','solo agent log',false]);

  // 5. 2-event system-only fold keeps count prefix and empty-log note with wb-fpv-none.
  const fTwo=makeFold(
    '<article class="wb-entry system" id="e10" data-entry="e10"><div class="entry-line"><span class="entry-text"><time class="entry-at" data-at="1000" data-stamp="2026-12-08 12:00">12:00</time>a</span></div></article>'+
    '<article class="wb-entry system" id="e11" data-entry="e11"><div class="entry-line"><span class="entry-text"><time class="entry-at" data-at="2000" data-stamp="2026-12-08 12:05">12:05</time>b</span></div></article>');
  window.wbHistory.labelFold(fTwo,'12:00','12:05');
  must('two-sys keeps count prefix',[fTwo.querySelector('.lbl').textContent,fTwo.querySelector('.wb-fpv').textContent,fTwo.querySelector('.wb-fpv').classList.contains('wb-fpv-none')],
    ['2 events · 12:00–12:05','System events only',true]);

  // 6. 7cce9bd7 invariant: data-entry-less articles still populate range time attributes.
  const fNoId=makeFold(
    '<article class="wb-entry"><time class="entry-at" data-at="1000" data-stamp="2026-12-08 12:00">12:00</time></article>'+
    '<article class="wb-entry"><time class="entry-at" data-at="2000" data-stamp="2026-12-08 13:00">13:00</time></article>');
  window.wbHistory.labelFold(fNoId,'12:00','13:00');
  const noIdAt=fNoId.querySelector('.wb-range-at');
  must('7cce9bd7 time attrs preserved without data-entry',[noIdAt.getAttribute('data-from-at'),noIdAt.getAttribute('data-to-at'),noIdAt.title],
    ['1000','2000','2026-12-08 12:00 – 13:00']);
  `);
});

test('1-event system-only stub carries data-preview through writeStub, foldMembers, cut, mountPart recovery, and 2-event merge upgrade', () => {
  stubCase('single-sys-stub', `
  window.wsT=(key,n,range)=>key==='js.wb.fold.count'?(n+' events · '+(range||'')):key==='js.wb.fold.empty'?'System events only':key;
  function singleSysStub(n,preview){
    const c=clockOf(n), pv=preview||'';
    return '<div class="timeline-row" data-row="e'+n+'" data-count="1" data-from="'+c+'" data-to="'+c+'">'+
      '<details class="system-run wb-lfold" data-stub="1" data-key="system:e'+n+'" data-history-anchor="e'+n+'" data-first="e'+n+'" data-last="e'+n+'" data-count="1" data-log-count="0" data-from="'+c+'" data-to="'+c+'" data-preview="'+pv+'" data-items="" data-entries="e'+n+'" data-routes="'+routeOf(n,{})+'">'+
      '<summary aria-expanded="false"><span class="wb-fbar"><span class="lbl"><span class="wb-range-at">'+c+'</span></span><span class="wb-fl2"><span class="wb-fpv'+(pv?'':' wb-fpv-none')+'">'+(pv||'System events only')+'</span></span></span></summary></details></div>';
  }
  function singleSysEager(n,html){
    const c=clockOf(n);
    return '<div class="timeline-row" data-row="e'+n+'" data-count="1" data-from="'+c+'" data-to="'+c+'">'+
      '<details class="system-run wb-lfold" data-key="system:e'+n+'" data-history-anchor="e'+n+'">'+
      '<summary aria-expanded="false"><span class="wb-fbar"><span class="lbl"><span class="wb-range-at">'+c+'</span></span><span class="wb-fl2"><span class="wb-fpv"></span></span></span></summary>'+html+'</details></div>';
  }

  // 1. Server-emitted 1-event system-only stub preserves data-preview through foldMembers + rangeLabel.
  let h=await mount(singleSysStub(20,'State -> researching')+row(100));
  let f=folds(h)[0];
  window.wbHistory.labelFold(f,clockOf(20),clockOf(20));
  must('single-sys stub label & preview',[f.querySelector('.lbl').textContent,f.querySelector('.wb-fpv').textContent,f.querySelector('.wb-fpv').classList.contains('wb-fpv-none')],
    [clockOf(20),'State -> researching',false]);

  // 2. Cutting a multi-event stub [e12 (sys), e83 (log)] down to [e12] clears data-preview, renders empty-note with wb-fpv-none,
  //    then mountPart recovers data-preview from mounted data-fold-preview AND removes wb-fpv-none!
  root=templates(parse(full('a',row(10)+lgap(10,90,20)+stub([83,90],{owner:true}))));window.wbHistory.init(root);
  h=root.querySelector('.wb-history');let g=h.querySelector('.history-gap');h._wbRangeAuto=true;h._wbHistoryFilling=false;await drain();ranges.splice(0).forEach(r=>r.resolve(null));await drain();
  await page(h,g,stub([12,83],{logs:[83]}),12,89,3);
  f=folds(h)[0];
  must('cut to 1-event system stub omits count & clears preview',[f.getAttribute('data-preview'),f.querySelector('.lbl').textContent,f.querySelector('.wb-fpv').textContent,f.querySelector('.wb-fpv').classList.contains('wb-fpv-none')],
    ['',clockOf(12),'System events only',true]);
  disclose(f);
  await send(1,{...answer('<article class="wb-entry system owner" id="e12" data-entry="e12" data-fold-preview="Item (02) answered [policy]: a"><time class="entry-at" data-at="'+(BASE+12*MINUTE)+'" data-stamp="'+stampOf(12)+'"></time></article>',12,12,0),fold:{first:'e12',last:'e12'}});
  must('mountPart recovers 1-event system data-fold-preview and clears wb-fpv-none',[f.getAttribute('data-preview'),f.querySelector('.wb-fpv').textContent,f.querySelector('.wb-fpv').classList.contains('wb-fpv-none')],
    ['Item (02) answered [policy]: a','Item (02) answered [policy]: a',false]);

  // 3. Same mountPart recovery for an .entry-text 1-event system stub with cleared data-preview.
  h=await mount(singleSysStub(30,'')+row(100));
  f=folds(h)[0];
  disclose(f);
  await send(0,{...answer('<article class="wb-entry system" id="e30" data-entry="e30"><div class="entry-line"><span class="entry-text"><time class="entry-at" data-at="'+(BASE+30*MINUTE)+'" data-stamp="'+stampOf(30)+'"></time><span class="sep"> — </span>Waiting on: owner</span></div></article>',30,30,0),fold:{first:'e30',last:'e30'}});
  must('mountPart recovers 1-event system .entry-text preview',[f.getAttribute('data-preview'),f.querySelector('.wb-fpv').textContent,f.querySelector('.wb-fpv').classList.contains('wb-fpv-none')],
    ['Waiting on: owner','Waiting on: owner',false]);

  // 4. Merging two 1-event system-only folds upgrades from inline summary to 2-event fold (with js.wb.fold.count + wb-fpv-none).
  [h,g]=setup(0,100,40,singleSysEager(70,'<article class="wb-entry system owner" id="e70" data-entry="e70" data-fold-preview="Item (02) answered"><time class="entry-at" data-at="'+(BASE+70*MINUTE)+'" data-stamp="'+stampOf(70)+'"></time></article>')+row(100));
  await drain();ranges=[];
  window.wbHistory.labelFold(folds(h)[0],clockOf(70),clockOf(70));
  must('before merge: 1-event system inline summary',[folds(h)[0].querySelector('.lbl').textContent,folds(h)[0].querySelector('.wb-fpv').textContent,folds(h)[0].querySelector('.wb-fpv').classList.contains('wb-fpv-none')],
    [clockOf(70),'Item (02) answered',false]);
  await page(h,g,singleSysStub(40,'State -> researching'),40,69,39);
  f=folds(h)[0];
  must('after merge: upgraded to 2-event fold with count prefix and cleared stub preview',[folds(h).length,f.getAttribute('data-preview'),f.querySelector('.lbl').textContent,f.querySelector('.wb-fpv').textContent,f.querySelector('.wb-fpv').classList.contains('wb-fpv-none')],
    [1,'','2 events · '+clockOf(40)+'–'+clockOf(70),'System events only',true]);

  // 5. Merging a 1-event log fold into a 1-event system-only SSR fold upgrades to 2-event log fold with .wb-fsys toggle.
  [h,g]=setup(0,100,40,singleSysEager(70,'<article class="wb-entry system" id="e70" data-entry="e70"><div class="entry-line"><span class="entry-text"><time class="entry-at" data-at="'+(BASE+70*MINUTE)+'" data-stamp="'+stampOf(70)+'"></time>State -&gt; researching</span></div></article>')+row(100));
  await drain();ranges=[];
  await page(h,g,eager([40],{logs:[40]}),40,69,39);
  f=folds(h)[0];
  must('log + single-sys merge keeps log preview and adds system toggle',[folds(h).length,f.querySelector('.lbl').textContent,f.querySelector('.wb-fpv').textContent,f.querySelector('.wb-fpv').classList.contains('wb-fpv-none'),!!f.querySelector('.wb-fsys')],
    [1,'2 events · '+clockOf(40)+'–'+clockOf(70),'log 40',false,true]);
  `);
});

test('rangeMerge refuses to merge when either the older or newer fold row carries data-wb-held', () => {
  stubCase('range-merge-held-refusal', `
  // 1. Newer fold carries data-wb-held -> upward page merge refuses (both eager and stub).
  for(const [olderKind,newerKind] of [[eager,eager],[stub,stub]]){
    const [h,g]=setup(0,100,40,newerKind([70,80])+row(100));await drain();ranges=[];
    foldRows(h)[0].setAttribute('data-wb-held','1');
    await page(h,g,olderKind([40,50]),40,69,39);
    must('held newer blocks merge',foldRows(h).map(r=>attrs(r,['row','count'])),[['e40','2'],['e70','2']]);
  }

  // 2. Older fold carries data-wb-held -> downward page merge refuses.
  let [h,g]=freshHistory(full('a',eager([10,20])+lgap(20,100,40)+row(100)));await drain();ranges=[];
  foldRows(h)[0].setAttribute('data-wb-held','1');
  await page(h,g,eager([40,50]),40,69,39,true);
  must('held older blocks downward merge',foldRows(h).map(r=>attrs(r,['row','count'])),[['e10','2'],['e40','2']]);

  // 3. Older fold carries data-wb-held -> empty gap drop (rangeDrop) refuses merge.
  [h,g]=freshHistory(full('a',eager([10,20])+lgap(20,70,5)+eager([70,80])+row(100)));await drain();ranges=[];
  foldRows(h)[0].setAttribute('data-wb-held','1');
  await page(h,g,'',21,69,0);
  must('held older blocks rangeDrop merge',[bounds(h),foldRows(h).map(r=>attrs(r,['row','count']))],[[],[['e10','2'],['e70','2']]]);
  `);
});

test('in-flight expandFold is cancelled via cancelFold when rangeDrop or a seam merge removes the expanding fold', () => {
  stubCase('cancel-fold-on-seam-and-drop', `
  // 1. rangeDrop removes the expanding newer stub fold and transfers expansion to the merged survivor.
  let [h,g]=freshHistory(full('a',eager([10,20])+lgap(20,70,5)+stub([70,80])+row(100)));await drain();ranges=[];
  let expanding=folds(h)[1];
  disclose(expanding);
  const dropExpand=api.expand(expanding);
  must('expanding stub is busy before rangeDrop',[asked(),loadingOf(expanding),api.slots()],[[foldQuery(70,80)],[true,true,true],[1,0]]);
  await page(h,g,'',21,69,0);
  must('cancelled expandFold resolves false and clears detached loading',[await dropExpand,loadingOf(expanding),folds(h).length],[false,[false,false,false],1]);
  let survivor=folds(h)[0];
  must('merged survivor opens and re-requests stub span',[survivor.open,mounted(survivor),survivor.getAttribute('data-segments'),asked(2)],
    [true,['e10','e20'],'e70:e80',[foldQuery(70,80)]]);
  // Late resolution of the cancelled read must not mount onto the detached fold.
  await send(0,expansion([70,80]));
  must('late cancelled response ignored on detached fold',mounted(expanding),[]);
  await send(2,expansion([70,80]));
  must('survivor finishes expanding cleanly',[mounted(survivor),loadingOf(survivor),api.slots()],[['e10','e20','e70','e80'],[false,false,false],[0,0]]);

  // 2. rangeFillGap seam merge removes the expanding newer stub fold via cancelFold.
  api.reset();ranges=[];
  [h,g]=freshHistory(full('a',eager([10,20])+lgap(20,70,2)+stub([70,80])+row(100)));await drain();ranges=[];
  expanding=folds(h)[1];
  disclose(expanding);
  const fillExpand=api.expand(expanding);
  must('expanding stub is busy before rangeFillGap',[asked(),loadingOf(expanding),api.slots()],[[foldQuery(70,80)],[true,true,true],[1,0]]);
  const fullDoc=templates(parse(full('a',eager([10,20])+eager([40,50])+stub([70,80])+row(100))));
  must('rangeFillGap fills gap and merges seams',api.fill(g,fullDoc),1);
  must('seam merge cancels expanding fold',[await fillExpand,loadingOf(expanding),folds(h).length],[false,[false,false,false],1]);
  survivor=folds(h)[0];
  must('survivor holds eager rows and asks stub span',[survivor.open,mounted(survivor),survivor.getAttribute('data-segments'),asked(1)],
    [true,['e10','e20','e40','e50'],'e70:e80',[foldQuery(70,80)]]);
  await send(0,expansion([70,80]));
  must('late cancelled response ignored after seam merge',mounted(expanding),[]);
  await send(1,expansion([70,80]));
  must('survivor completes expansion after seam merge',[mounted(survivor),loadingOf(survivor),api.slots()],[['e10','e20','e40','e50','e70','e80'],[false,false,false],[0,0]]);
  `);
});

test('rangeDrop calls admitted once on empty gap drop and skips duplicate admitted when pageInsert already admits', () => {
  stubCase('range-drop-skip-admit', `
  let admits=0;
  const origBind=window.wbBindBoard;
  window.wbBindBoard=function(node){admits++;if(origBind)return origBind.apply(this,arguments);};
  try{
    // 1. Empty gap drop (rows.length === 0) merging two folds calls admitted(h) once.
    let [h,g]=freshHistory(full('a',eager([10,20])+lgap(20,70,5)+eager([70,80])+row(100)));await drain();ranges=[];
    admits=0;
    await page(h,g,'',21,69,0);
    must('empty gap drop admits once after merge',[admits,bounds(h),folds(h).length,mounted(folds(h)[0])],[1,[],1,['e10','e20','e70','e80']]);

    // 2. Non-empty exhausting page (rows.length > 0) merging across gap drop calls admitted(h) once, not twice.
    [h,g]=freshHistory(full('a',eager([10,20])+lgap(20,70,2)+eager([70,80])+row(100)));await drain();ranges=[];
    admits=0;
    await page(h,g,eager([40,50]),40,50,0);
    must('non-empty pageInsert skips duplicate admitted on rangeDrop',[admits,bounds(h),folds(h).length,mounted(folds(h)[0])],[1,[],1,['e10','e20','e40','e50','e70','e80']]);

    // 3. Empty gap drop without mergeable neighbors does not call admitted(h).
    [h,g]=freshHistory(full('a',row(10)+lgap(10,70,5)+row(70)+row(100)));await drain();ranges=[];
    admits=0;
    await page(h,g,'',11,69,0);
    must('empty gap drop without merge does not admit',[admits,bounds(h)],[0,[]]);
  }finally{window.wbBindBoard=origBind;}
  `);
});

test('remount restore with Row-164 eager foldable tail omits present tail entries and clamps shrunk tails by eager-fold units', () => {
  stubCase('row164-eager-tail-restore', `
  const seq = (from, to) => Array.from({ length: to - from + 1 }, (_, i) => from + i);
  // Mirror long-a: 6 stubs (e2101..e3250) + Row-164 eager foldable tail (e3251..e3300, 50 entries, stub=false).
  const beforeHtml = stub(seq(2101, 2250)) + stub(seq(2251, 2450)) + stub(seq(2451, 2650)) +
    stub(seq(2651, 2850)) + stub(seq(2851, 3050)) + stub(seq(3051, 3250)) + eager(seq(3251, 3300));
  freshHistory(full('a', beforeHtml));
  await drain();
  const saved = window.wbHistory.capture(root);
  must('captured 6 stubs plus 1 eager fold', saved[0].folds.map(f => [f[0], f[1].stub, f[1].first, f[1].last]), [
    ['system:e2101', true, 2101, 2250], ['system:e2251', true, 2251, 2450], ['system:e2451', true, 2451, 2650],
    ['system:e2651', true, 2651, 2850], ['system:e2851', true, 2851, 3050], ['system:e3051', true, 3051, 3250],
    ['system:e3251', false, 3251, 3300]
  ]);
  // 1. When the remounted tail preserves the Row-164 eager foldable tail
  // (before=3251), none of e3251..e3300 are missing and restore asks only
  // the 6 saved stubs at the 50-unit floor.
  ranges = [];
  root = templates(parse(lsec('a', 0, 3251, 1150, eager(seq(3251, 3300)))));
  saved[0].shown = true;
  window.wbHistory.restore(root, saved);
  await drain();
  must('preserved eager tail stays at floor', asked(), ['name=a&before=3251&limit=50&stubs=1']);

  // 2. After a trailing panel import (e7246), the remounted tail shrinks to
  // [e3300, e7246] with lazy gap before=3300; e3251..e3299 (49 eager members)
  // are genuinely missing and keep member units (6 stubs + 49 = 55, one clamped page).
  ranges = [];
  root = templates(parse(lsec('a', 0, 3300, 1199, row(3300) + row(7246))));
  window.wbHistory.restore(root, saved);
  await drain();
  must('shrunk eager tail issues one clamped restore page', asked(), ['name=a&before=3300&limit=55&stubs=1']);
  `);
});
