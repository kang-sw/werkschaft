// Explicit lazy-gap clicks over the shared classic-script DOM fixture.
const { test } = require('node:test');
const fs = require('node:fs');
const assert = require('node:assert/strict');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const wb = path.join(__dirname, '../wswhiteboard');
const prelude = fs.readFileSync(path.join(wb, 'check_form_test.go'), 'utf8').split('const formPrelude = `')[1].split('`')[0];
const region = fs.readFileSync(path.join(wb, 'stream_lazy_target_test.go'), 'utf8').split('script := `')[1].split('` + cases')[0];
const [head, rest] = region.split('` + formPrelude + `');
const [mid, tail] = rest.split('` + string(encoded) + `');
// The page's layout scheduler precedes the stream (mirrors wswhiteboard
// whiteboardTestAsset); production scheduling is unconditional.
const asset = readAssetSource('wswhiteboard', 'layout-phase.js') + '\n' + readAssetSource('wswhiteboard', 'stream.js').replace('var kit = viewKit(window);', 'var kit = window.historyKit;')
  .replace('window.wbHistory = {', `window.rangeTest = {progress:progressBatch, localLoad:load, button:gapButtonAt, load:rangeLoad, page:rangePage, fill:rangeFillGap, reset:rangeReset, entry:entryLoad, resume:resume, busy:function(g){return rangeBusy.has(g);}, stamp:function(s){imageStamp=s;}, epoch:function(){historyEpoch++;}, parked:function(){return resumeActions.length;}};
  window.wbHistory = {`);
const harness = head + prelude + ('window.setTimeout=function(fn){return setImmediate(fn);};window.clearTimeout=clearImmediate;\n' + mid).replace('window.historyKit = {', 'window.historyKit = {visible:function(){return false;},') + JSON.stringify(asset) + tail + `
// Isolate single-response intent and failure cases from automatic continuation.
const rect=E.prototype.getBoundingClientRect;
E.prototype.getBoundingClientRect=function(){
  return this.matches('.timeline-row')?{top:0,bottom:1000,height:1000}:rect.call(this);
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
function setup(after,before,count,rows){
  // Independent boards reuse topic "a". Keep admitted rows only across replacements within a case.
  window.wbHistory.reset();
  root=templates(parse(lsec('a',after,before,count,rows)));
  window.wbHistory.init(root);
  var h=root.querySelector('.wb-history');
  h._wbRangeAuto=true;h._wbHistoryFilling=false;
  return [h,h.querySelector('.history-gap')];
}
function answer(html,first,last,remaining){return {topic:'a',rows_html:html,first_seq:first,last_seq:last,remaining:remaining,incarnation:document.documentElement.getAttribute('data-board-incarnation')||''};}
function done(){scriptDone=true;if(bad.length)throw Error(bad.join('\\n'));}
`;

function runCase(name, body) {
  const r = spawnSync(process.execPath, ['-'], { input: harness + body + '\n})().catch(e=>{console.error(e);process.exitCode=1;});', encoding: 'utf8', timeout: 60000 });
  assert.equal(r.status, 0, name + '\n' + r.stdout + r.stderr);
}

test('four empty raw scans hold loading and preserve the renderable count in both directions', () => {
  runCase('empty-bound', `(async function(){
  for(const up of [true,false]){
    const [h,g]=setup(0,4001,4);await drain();ranges=[];
    g.querySelector('.gap-label').textContent='⋯ 4';
    const query=i=>'name=a&'+(up?'before='+(4001-800*i):'after='+800*i)+'&limit=50&stubs=1';
    api.load(h,g,up?'up':'down');
    for(let i=0;i<4;i++){
      check('loading through scan '+i,g.getAttribute('data-loading'),'1');
      check('exclusive raw cursor',ranges[i].query,query(i));
      const first=up?3201-i*800:1+i*800;
      ranges[i].resolve(answer('',first,first+799,3200-800*i));await drain();
    }
    check('exactly four scans',ranges.length,4);
    check('advanced cursor',g.getAttribute(up?'data-before':'data-after'),up?'801':'3200');
    check('idle lazy unchanged count',[api.busy(g),g.hasAttribute('data-loading'),g.hasAttribute('data-lazy'),g.getAttribute('data-count'),g.querySelector('.gap-label').textContent],[false,false,true,'4','⋯ 4']);
    api.load(h,g,up?'up':'down');check('next click continues',ranges[4].query,query(4));ranges[4].resolve(null);await drain();
  }
  done();`);
});

test('a stale non-advancing page leaves the original cursor available for retry', () => {
  runCase('stalled', `(async function(){
  for(const up of [true,false]){
    const [h,g]=setup(10,100,89);await drain();ranges=[];
    api.load(h,g,up?'up':'down');
    ranges[0].resolve(answer('',up?100:1,up?110:10,90));await drain();
    check('no automatic retry',[ranges.length,api.busy(g),g.getAttribute('data-after'),g.getAttribute('data-before')],[1,false,'10','100']);
    api.load(h,g,up?'up':'down');
    check('same cursor',ranges[1].query,ranges[0].query);
    ranges[1].resolve(null);await drain();
  }
  done();`);
});

test('item-only 0/0 gaps fill with non-entry rows through the complete answer', () => {
  runCase('items', `(async function(){
  var [h,g]=setup(0,0,2,'');await drain();
  check('range refuses sentinel',api.load(h,g,'up'),false);
  var fullNode=templates(parse(full('a','<div class="timeline-row" data-row="item-1" data-count="2"><div id="item-1"></div><div id="item-2"></div></div>')));
  check('fill accepted',api.fill(g,fullNode),1);
  check('filled item payload',[g.hasAttribute('data-lazy'),heldRows(g).length,!!g.querySelector('template').content.querySelector('[id="item-2"]')],[false,1,true]);
  done();`);
});

test('busy explicit intent is last-click-wins and replays from updated cursors', () => {
  runCase('intent', `(async function(){
  var [h,g]=setup(0,100,99);await drain();
  api.page(h,g,true,50);api.load(h,g,'up');api.load(h,g,'down');
  ranges[0].resolve(answer(row(80),80,99,79));await drain();
  check('queued down uses current gap',ranges.map(r=>r.query),['name=a&before=100&limit=50&stubs=1','name=a&after=0&limit=50&stubs=1']);
  ranges[1].resolve(answer(row(1),1,1,78));await drain();
  api.load(h,g,'down');api.load(h,g,'down');api.load(h,g,'up');
  ranges[2].resolve(answer(row(2),2,2,77));await drain();
  check('last up uses advanced before',ranges[3].query,'name=a&before=80&limit=50&stubs=1');
  ranges[3].resolve(null);await drain();check('idle after replay',api.busy(g),false);
  done();`);
});

test('queued intents discard gone or complete gaps and automatic callers never record', () => {
  runCase('intent-drop', `(async function(){
  for(var mode of ['gone','complete','automatic']){
    var [h,g]=setup(0,100,99);await drain();ranges=[];
    api.page(h,g,true,50);
    if(mode==='automatic')api.page(h,g,false,50);else api.load(h,g,'down');
    if(mode==='gone')g.remove();if(mode==='complete')g.removeAttribute('data-lazy');
    ranges[0].resolve(answer(row(80),80,99,79));await drain();
    check(mode+' no replay',ranges.length,1);check(mode+' released',[api.busy(g),g.hasAttribute('data-loading')],[false,false]);
  }
  done();`);
});

test('image-only stamp changes retry the identical query once; other identity changes drop', () => {
  runCase('images', `(async function(){
  var [h,g]=setup(0,100,99);await drain();api.stamp('one');api.load(h,g,'up');api.stamp('two');
  ranges[0].resolve(answer(row(80),80,99,79));await drain();
  check('fresh retry same query',ranges.map(r=>r.query),['name=a&before=100&limit=50&stubs=1','name=a&before=100&limit=50&stubs=1']);
  ranges[1].resolve(answer(row(80),80,99,79));await drain();check('retried row applies',!!root.querySelector('[id="e80"]'),true);
  ranges=[];api.load(h,g,'up');api.stamp('three');ranges[0].resolve(answer(row(70),70,79,69));await drain();
  api.stamp('four');ranges[1].resolve(answer(row(70),70,79,69));await drain();
  check('no third image ask',ranges.length,2);check('twice stale dropped',!!root.querySelector('[id="e70"]'),false);
  ranges=[];api.load(h,g,'up');api.stamp('five');g.setAttribute('data-count','77');ranges[0].resolve(answer(row(70),70,79,69));await drain();check('other mismatch no retry',ranges.length,1);
  ranges=[];api.page(h,g,true,50);api.stamp('six');ranges[0].resolve(answer(row(70),70,79,69));await drain();check('automatic no retry',ranges.length,1);
  done();`);
});
test('detached explicit pages re-query exact or containing live gaps only on the same board', () => {
  runCase('handoff', `(async function(){
  for(var mode of ['exact','containing','outside','epoch','incarnation','automatic','different-key']){
    var [h,g]=setup(10,100,89);await drain();ranges=[];
    if(mode==='automatic')api.page(h,g,true,50);else api.load(h,g,'up');
    root=templates(parse(lsec(mode==='different-key'?'b':'a',mode==='containing'?0:mode==='outside'?20:10,mode==='containing'?110:100,99)));
    if(mode==='epoch')api.epoch();if(mode==='incarnation')document.documentElement.setAttribute('data-board-incarnation','new');
    ranges[0].resolve(answer(row(80),80,99,69));await drain();
    var handed=mode==='exact'||mode==='containing';
    check(mode+' handoff count',ranges.length,handed?2:1);
    check(mode+' never applies old row',!!root.querySelector('[id="e80"]'),false);
    if(handed){
      check(mode+' current query',ranges[1].query,'name=a&before='+(mode==='containing'?110:100)+'&limit=50&stubs=1');
      ranges[1].resolve(answer(row(80),80,99,69));await drain();
      check(mode+' fresh applies',!!root.querySelector('[id="e80"]'),true);
    }
    check(mode+' old releases',[api.busy(g),g.hasAttribute('data-loading')],[false,false]);
    document.documentElement.removeAttribute('data-board-incarnation');
  }
  done();`);
});

test('a click queued on an automatic flight hands off when an equivalent gap replaces it', () => {
  runCase('queued-handoff', `(async function(){
  var [h,g]=setup(10,100,89);await drain();ranges=[];
  api.page(h,g,true,120);api.load(h,g,'down');
  root=templates(parse(lsec('a',10,100,89)));
  ranges[0].resolve(answer(row(80),80,99,69));await drain();
  check('queued click re-queries the replacement',ranges.map(r=>r.query),['name=a&before=100&limit=120&stubs=1','name=a&after=10&limit=50&stubs=1']);
  check('old answer never applies',!!root.querySelector('[id="e80"]'),false);
  ranges[1].resolve(answer(row(11),11,11,78));await drain();
  check('replacement applies',!!root.querySelector('[id="e11"]'),true);
  check('old releases',[api.busy(g),g.hasAttribute('data-loading')],[false,false]);
  done();`);
});

test('every settle path and reset releases gap loading and entry-body loading', () => {
  runCase('settle', `(async function(){
  for(var mode of ['apply','drop','null','reject','epoch','reset']){
    var [h,g]=setup(0,100,99);await drain();ranges=[];api.load(h,g,'up');
    if(mode==='drop')g.setAttribute('data-count','98');
    if(mode==='epoch')api.epoch();if(mode==='reset')api.reset();
    if(mode==='reject')ranges[0].reject(Error('fixture reject'));else ranges[0].resolve(mode==='null'?null:answer(row(80),80,99,79));
    await drain();check(mode+' released',[api.busy(g),g.hasAttribute('data-loading')],[false,false]);
  }
  var panel='<div class="timeline-row" data-row="e3"><article class="wb-entry panel" data-entry="e3" id="e3"><div class="entry-panel"><button class="entry-panel-head"></button><div class="entry-body" data-lazy hidden></div></div></article></div>';
  var [h,g]=setup(0,100,99,panel);await drain();ranges=[];var b=h.querySelector('.entry-body');api.entry(b);check('entry busy',api.busy(b),true);api.reset();check('entry reset releases',[api.busy(b),b.hasAttribute('data-loading')],[false,false]);ranges[0].resolve(null);await drain();
  done();`);
});

test('explicit and queued applies bypass a paused page, including an already parked automatic apply', () => {
  runCase('paused', `(async function(){
  var [h,g]=setup(0,100,99);await drain();document.documentElement.setAttribute('data-animation-paused','');
  // rAF is deliberately never delivered: a forced action must still settle.
  window.requestAnimationFrame=function(){return 900;};
  api.load(h,g,'up');api.load(h,g,'down');ranges[0].resolve(answer(row(80),80,99,79));await drain();
  check('first explicit applied',!!root.querySelector('[id="e80"]'),true);check('queued replay started',ranges.length,2);
  ranges[1].resolve(answer(row(1),1,1,78));await drain();check('queued explicit applied',!!root.querySelector('[id="e1"]'),true);check('explicit idle',api.busy(g),false);
  api.page(h,g,true,50);ranges[2].resolve(answer(row(70),70,79,68));await drain();
  check('automatic parked',[api.parked(),api.busy(g),!!root.querySelector('[id="e70"]')],[1,true,false]);
  api.load(h,g,'up');await drain();check('busy click unparks apply',!!root.querySelector('[id="e70"]'),true);check('busy click replay current cursor',ranges[3].query,'name=a&before=70&limit=50&stubs=1');ranges[3].resolve(null);await drain();check('busy click idle',api.busy(g),false);
  // A click before an automatic answer arrives also forces its apply.
  api.page(h,g,true,50);api.load(h,g,'down');ranges[4].resolve(answer(row(60),60,69,58));await drain();check('auto in flight click applies',!!root.querySelector('[id="e60"]'),true);ranges[5].resolve(null);await drain();
  done();`);
});

test('refused pages warn once and failed hydration leaves explicit gaps retryable', () => {
  runCase('refusal', `(async function(){
  var pair='<div class="timeline-row" data-row="e2"><article class="wb-entry agent" data-entry="e2" id="e2"></article><article class="wb-entry agent" data-entry="e3" id="e3"></article></div>';
  var [h,g]=setup(0,10,9,row(3)+row(10));await drain();api.load(h,g,'up');ranges[0].resolve(answer(pair,2,3,7));await drain();
  check('one named warning',warnings.length,1);check('warning details',warnings[0].includes('a after=0 before=10 non-fold multi-entry overlap'),true);
  check('immediate fallback',requests.map(r=>r.query),['name=a']);requests[0].resolve([]);await drain();
  check('next range click retries',api.load(h,g,'up'),true);
  ranges[1].resolve(answer(pair,2,3,7));await drain();
  check('retry hydrates again',requests.length,2);requests[1].resolve([]);await drain();
  check('retry releases loading',[api.busy(g),g.hasAttribute('data-loading')],[false,false]);
  // Automatic refusal logs only; it neither marks nor asks a whole topic.
  [h,g]=setup(0,10,9,row(3)+row(10));await drain();ranges=[];requests=[];warnings=[];
  api.page(h,g,true,50);ranges[0].resolve(answer(pair,2,3,7));await drain();
  check('automatic warning only',[warnings.length,requests.length],[1,0]);check('automatic no mark',api.load(h,g,'up'),true);ranges[1].resolve(null);await drain();
  // A system fold cut away from the first/last seam is a misplaced cut.
  [h,g]=setup(0,10,9,row(3)+row(10));await drain();warnings=[];ranges=[];
  api.page(h,g,true,50);ranges[0].resolve(answer(row(1)+fold(2,3)+row(4),1,3,7));await drain();
  check('misplaced warning',[warnings.length,warnings[0].includes('misplaced cut')],[1,true]);
  warnings=[];var f=templates(parse(full('a',row(1)+fold(2,3)+row(4))));api.fill(g,f);check('fill refusal warns once',[warnings.length,warnings[0].includes('a after=0 before=10 misplaced cut')],[1,true]);
  done();`);
});

test('one click reaches rows past hidden raw pages and a direct page call stays bounded', () => {
  runCase('hidden-follow', `(async function(){
  var [h,g]=setup(0,1602,2);await drain();api.load(h,g,'up');
  ranges[0].resolve(answer('',802,1601,801));await drain();
  ranges[1].resolve(answer(row(1),1,801,0));await drain();
  check('row reached and gap removed',[ranges.length,!!root.querySelector('[id="e1"]'),g.isConnected,api.busy(g),g.hasAttribute('data-loading')],[2,true,false,false,false]);
  [h,g]=setup(0,3000,2);await drain();ranges=[];api.page(h,g,true,50);
  ranges[0].resolve(answer('',2200,2999,2199));await drain();
  check('one direct page advances the raw cursor',[ranges.length,g.getAttribute('data-before'),g.getAttribute('data-count'),api.busy(g)],[1,'2200','2',false]);
  done();`);
});

test('a visible forced action keeps its frame and still runs if visibility pauses before that frame', () => {
  runCase('force-frame', `(async function(){
  var [h,g]=setup(0,100,99);await drain();var queued=[],ran=[],timers=[];
  window.setTimeout=function(fn){timers.push(fn);return timers.length;};
  window.requestAnimationFrame=function(fn){queued.push(fn);return 901;};
  var forced=api.resume(h,function(){ran.push('forced');},true);
  api.resume(h,function(){ran.push('automatic');});
  await drain();check('visible actions wait for frame',ran,[]);check('shared visible frame',queued.length,1);
  document.documentElement.setAttribute('data-animation-paused','');queued.shift()();await forced;await drain();
  check('paused frame drains forced only',ran,['forced']);check('automatic remains parked',api.parked(),1);
  window.wbHistory.reset();await drain();check('reset discards parked automatic',ran,['forced']);
  done();`);
});


test('disconnected progress and resume finish pending ops and release their pins', () => {
  runCase('detached-ops', `(async function(){
  var originalRaf=window.requestAnimationFrame;
  for(var mode of ['batch','resume','queued-history','queued-action','paused']){
    var [h,g]=setup(0,100,99);await drain();
    var ended=0,op={gap:g,loaded:true,pin:{end:function(){ended++;},apply:function(){throw Error('detached pin applied');}}};
    h._wbHistoryPending.push(op);h._wbFillPending=true;h._wbHistoryFilling=true;
    var frames=[];window.requestAnimationFrame=function(fn){frames.push(fn);return 1;};
    if(mode==='queued-history')api.resume(h);
    if(mode==='queued-action')api.resume(h,function(){throw Error('detached automatic action ran');});
    h.remove();
    if(mode==='paused')document.documentElement.setAttribute('data-animation-paused','');
    if(mode==='batch')api.progress([{h:h,op:op}]);
    else if(mode==='queued-history'||mode==='queued-action')frames.shift()();
    else api.resume(h);
    check(mode+' completed',[op.done,h._wbHistoryPending.length,ended,op.pin,h._wbFillPending,h._wbHistoryFilling],[true,0,1,null,false,false]);
    window.wbHistory.reset();window.requestAnimationFrame=originalRaf;document.documentElement.removeAttribute('data-animation-paused');
  }
  done();`);
});

test('releasePending covers a root history and nested histories while release keeps its row contract', () => {
  runCase('release-pending', `(async function(){
  window.wbHistory.releasePending({nodeType:3});
  var [h,g]=setup(0,100,99);await drain();var sec=h.closest('.topic');
  var other=templates(parse(fsec('b',8))).querySelector('.wb-history');sec.appendChild(other);window.wbHistory.init(other);await drain();
  var ended=0,ops=[h,other].map(function(n){
    n._wbFillPending=true;n._wbHistoryFilling=true;n.setAttribute('data-loading','1');
    var live=n.querySelector('.history-live');live.style.minHeight='900px';live.setAttribute('data-wb-reserved-h','900');
    var ph=document.createElement('div');ph.setAttribute('data-wb-history-placeholder','1');n.appendChild(ph);
    var op={pin:{end:function(){ended++;}},row:live.children[0]};n._wbHistoryPending.push(op);return op;
  });
  sec.remove();window.wbHistory.releasePending(sec);
  check('every detached history finished',ops.map(function(op){return [op.done,op.pin,op.row];}),[[true,null,null],[true,null,null]]);
  check('pins ended',ended,2);
  [h,other].forEach(function(n){check('placeholder reset',[n._wbHistoryPending.length,n._wbFillPending,n._wbHistoryFilling,n.hasAttribute('data-loading'),!!n.querySelector('[data-wb-history-placeholder]'),n.querySelector('.history-live').style.minHeight],[0,false,false,false,false,'']);});
  var op={pin:{end:function(){ended++;}}};h._wbHistoryPending.push(op);window.wbHistory.releasePending(h);check('root itself',[op.done,ended],[true,3]);
  root.appendChild(sec);
  var live=h.querySelector('.history-live'),r=live.querySelector('.timeline-row');window.wbHistory.hold(r);
  check('row held',r.hasAttribute('data-wb-held'),true);window.wbHistory.release(r);check('release still releases row',r.hasAttribute('data-wb-held'),false);
  window.wbHistory.init(h);click(g.querySelector('[data-load="up"]'));check('reattach click loads',ranges.length,1);ranges[0].resolve(null);await drain();
  done();`);
});

test('explicit clicks re-progress stale ops and admit unready frame rows at measured or zero height', () => {
  runCase('stale-click', `(async function(){
  for(var height of [240,0]){
    var [h,g]=setup(0,100,99);await drain();g.removeAttribute('data-lazy');
    g.querySelector('template').content.appendChild(templates(parse(row(1))).children[0]);
    var waiting=templates(parse('<div class="timeline-row" data-row="e2"><article class="wb-entry" data-entry="e2" id="e2"><div class="entry-panel" data-open><div class="entry-body"><div class="doc-frame"></div></div></div></article></div>')).children[0];
    h.querySelector('.history-live').insertBefore(waiting,g.nextElementSibling);waiting.getBoundingClientRect=function(){return {height:height};};
    // First click creates an op and keeps the normal frame-readiness wait.
    g.querySelector('template').content.appendChild(waiting);
    click(g.querySelector('[data-load]'));var op=h._wbHistoryPending[0];
    check('first click waits',!!op && op.row===waiting,true);
    api.resume(h);await drain();check('automatic still waits',op.row===waiting,true);
    api.localLoad(h,g,'up');check('unpinned caller leaves wait',op.done,undefined);
    // The real delegated explicit click carries pinned=true.
    click(g.querySelector('[data-load]'));await drain();
    check('explicit completes',[op.done,h._wbHistoryPending.length,op.row],[true,0,null]);check('measured height admitted',op.height>=height,true);
    window.wbHistory.reset();
  }
  done();`);
});

test('two-sided gap misses choose the containing or nearest vertical button band', () => {
  runCase('gap-bands', `(async function(){
  var [h,g]=setup(0,100,99);await drain();
  var up=g.querySelector('[data-load="up"]'),down=g.querySelector('[data-load="down"]');down.hidden=false;g.setAttribute('data-gap-dir','both');
  up.getBoundingClientRect=function(){return {top:10,bottom:30};};down.getBoundingClientRect=function(){return {top:40,bottom:60};};
  for(var c of [[9,'up'],[10,'up'],[25,'up'],[30,'up'],[34,'up'],[36,'down'],[40,'down'],[55,'down'],[60,'down'],[61,'down']])check('band '+c[0],api.button(g,c[0]).getAttribute('data-load'),c[1]);
  fire(g,'click',{target:g,clientY:61,bubbles:true});check('handler loads down',ranges[0].query,'name=a&after=0&limit=50&stubs=1');ranges[0].resolve(null);await drain();
  down.hidden=true;check('single button fallback',api.button(g,500)===up,true);up.hidden=true;check('no buttons',api.button(g,20),null);
  done();`);
});

test('clicks through stub pages count members, not sequence distance, and join both sides of a spent gap', () => {
  runCase('stub-members', `(async function(){
  function stub(ids){
    const a=ids[0],z=ids.at(-1),list=ids.map(n=>'e'+n).join(' ');
    return '<div class="timeline-row" data-row="e'+a+'" data-count="'+ids.length+'" data-from="c'+a+'" data-to="c'+z+'"><details class="system-run wb-lfold" data-stub="1" data-key="system:e'+a+'" data-history-anchor="e'+a+
      '" data-first="e'+a+'" data-last="e'+z+'" data-count="'+ids.length+'" data-log-count="0" data-from="c'+a+'" data-to="c'+z+'" data-preview="" data-items="" data-entries="'+list+'" data-routes="'+ids.map(()=>'0').join(' ')+
      '"><summary><span class="rl"></span><span class="lbl"></span></summary></details></div>';
  }
  const [h,g]=setup(10,1000,50);await drain();ranges=[];
  const gapState=()=>[g.getAttribute('data-after'),g.getAttribute('data-before'),g.getAttribute('data-count'),g.querySelector('.gap-label').textContent];
  const meta=()=>h.querySelectorAll('details').map(f=>[f.getAttribute('data-entries'),f.closest('.timeline-row').getAttribute('data-count'),f.getAttribute('data-segments')]);
  api.load(h,g,'up');
  ranges[0].resolve(answer(stub([700,810,990]),700,999,600));await drain();
  check('older click',[ranges[0].query,gapState()],['name=a&before=1000&limit=50&stubs=1',['10','700','47','⋯ 47']]);
  api.load(h,g,'down');
  ranges[1].resolve(answer(stub([11,400]),11,400,300));await drain();
  check('newer click',[ranges[1].query,gapState()],['name=a&after=10&limit=50&stubs=1',['400','700','45','⋯ 45']]);
  check('both sides wait apart',meta(),[['e11 e400','2',null],['e700 e810 e990','3',null]]);
  // Hidden records spend the rest of the count. The gap goes with its cursor.
  api.load(h,g,'up');
  ranges[2].resolve(answer(stub([500,650]),500,699,0));await drain();
  check('spent gap',[g.isConnected,ranges.length,api.busy(g),requests.length],[false,3,false,0]);
  check('one bar, three server spans',meta(),[['e11 e400 e500 e650 e700 e810 e990','7','e11:e400 e500:e650 e700:e990']]);
  check('no refusal',warnings,[]);
  done();`);
});
