const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const { readAssetSource } = require('./asset-source.cjs');
const read = name => name === 'dashboard-composer-exec' ? readAssetSource('wsdashboard', name + '.js') : fs.readFileSync(path.join(__dirname, '../assets', name + '.js'), 'utf8');
function fixture() {
 const frames=[], idle=[], timers=[];
 const c=vm.createContext({window:{},doc:{hidden:false,addEventListener(){}},root:{hasAttribute(){return false}},
 setTimeout(fn){timers.push(fn);return timers.length},clearTimeout(){},
 requestAnimationFrame(fn){frames.push(fn);return frames.length},cancelAnimationFrame(){},
 requestIdleCallback(fn,opts){assert.equal(opts.timeout,200);idle.push(fn);return idle.length},cancelIdleCallback(){}});
 vm.runInContext(read('dashboard-session-scope'),c);
 return {c,timers,settle(){while(frames.length)frames.shift()();while(idle.length){idle.shift()();while(frames.length)frames.shift()()}},reset(){vm.runInContext('sessionEpoch++; sessionDispose(); sessionRun(sessionResetHooks)',c)}};
}
for (const [key,file] of [['tracker','dashboard-tracker-palette'],['bootstrap','dashboard-bootstrap-prompt'],['composer-exec','dashboard-composer-exec'],['user-commands','dashboard-composer-ucmd'],['background-exec','dashboard-bg-exec-monitor']]) {
 test(key+': boot/idle/open/reset admission',()=>{
  assert.ok(read(file).includes('sessionAuxiliaryReady("'+key+'"'));
  const f=fixture();let requests=0;
  const request=()=>{if(f.c.sessionAuxiliaryReady(key,request,false))requests++};
  request();request();assert.equal(requests,0);f.settle();assert.equal(requests,1);
  f.reset();request();assert.equal(requests,1);
  if(f.c.sessionAuxiliaryReady(key,request,true))requests++;
  assert.equal(requests,2);f.settle();assert.equal(requests,2);
  f.reset();request();f.reset();f.settle();assert.equal(requests,2);
 });
}
function functionSource(file,name,next) {const s=read(file);return s.slice(s.indexOf('  function '+name+'('),s.indexOf('  function '+next+'('));}
test('commands: production fetch is deferred, opening immediate, old response discarded',async()=>{
 const f=fixture();const pending=[];let applied=0;
 Object.assign(f.c,{rid:'one',ucmdEnabled:true,ucmdFetching:false,ucmdDirty:false,ucmdOpen:false,ucmdGen:0,ucmdLoadedGen:-1,
 fetch(){return new Promise(resolve=>pending.push(resolve))},ucmdApply(){applied++}});
 vm.runInContext(functionSource('dashboard-composer-ucmd','ucmdFetch','ucmdWake'),f.c);
 f.c.ucmdFetch();assert.equal(pending.length,0);
 f.c.ucmdOpen=true;f.c.ucmdFetch();assert.equal(pending.length,1);
 f.settle();assert.equal(pending.length,1);
 f.reset();f.c.ucmdGen++;f.c.ucmdFetching=false;f.c.ucmdOpen=false;
 pending.shift()({ok:true,status:200,json:async()=>({commands:[]})});
 for(let i=0;i<8;i++)await Promise.resolve();
 assert.equal(applied,0);
 f.c.ucmdFetch();f.settle();assert.equal(pending.length,1);
 pending.shift()({ok:true,status:200,json:async()=>({commands:[]})});
 for(let i=0;i<8;i++)await Promise.resolve();assert.equal(applied,1);
});
test('composer admission: idle prime skipped after explicit admission',()=>{
 const f=fixture();let requests=0;
 Object.assign(f.c,{cexecEnabled:true,cexecToken:'',cexecList(){requests++;f.c.cexecToken='token'}});
 vm.runInContext(functionSource('dashboard-composer-exec','cexecPrime','cexecList'),f.c);
 f.c.cexecPrime();assert.equal(requests,0);f.c.cexecList();f.settle();assert.equal(requests,1);
});
test('companion: actual catalog run waits for idle and stop cancels it',async()=>{
 const f=fixture();let requests=0;
 Object.assign(f.c,{AbortController,URLSearchParams,fetch:async()=>{requests++;return {ok:true,json:async()=>({packs:[]})}}});
 vm.runInContext(read('dashboard-companion-packs'),f.c);
 const loader=f.c.window.WsCompanion.packLoader(()=>{},()=>{});
 loader.load('auto',{});assert.equal(requests,0);loader.stop();f.settle();assert.equal(requests,0);
 loader.load('auto',{});f.settle();assert.equal(requests,1);loader.stop();
 loader.load('auto',{},true);assert.equal(requests,2);loader.stop();
});
test('global catalog mount: queued once and explicit catalog fetch wins idle race',()=>{
 const f=fixture();let requests=0;
 Object.assign(f.c,{globalLoaded:false,globalFetching:false,globalRevalidate:false,fetchGlobalPanels(){requests++;f.c.globalFetching=true}});
 vm.runInContext(read('cards-gallery-global').split('  var globalReadQueued = false;')[1].split('  function onCardsMountGlobal')[0].replace(/^/,'var globalReadQueued = false;'),f.c);
 f.c.deferGlobalPanels();f.c.deferGlobalPanels();assert.equal(requests,0);
 f.c.globalLoaded=true;f.settle();assert.equal(requests,0);
 f.c.globalLoaded=false;f.c.deferGlobalPanels();f.settle();assert.equal(requests,1);
});
test('global catalog cold mount: a memo-seeded catalog still revalidates after paint',()=>{
 const f=fixture();let requests=0;
 Object.assign(f.c,{globalLoaded:true,globalFetching:false,globalRevalidate:false,fetchGlobalPanels(){requests++}});
 vm.runInContext(read('cards-gallery-global').split('  var globalReadQueued = false;')[1].split('  function onCardsMountGlobal')[0].replace(/^/,'var globalReadQueued = false;'),f.c);
 assert.match(read('cards-gallery-global'),/seedGlobalSnapshot\(\);\s+globalRevalidate = true;\s+deferGlobalPanels\(\);/);
 // A server-confirmed catalog (warm swap) skips the read.
 f.c.deferGlobalPanels();f.settle();assert.equal(requests,0);
 // The cold mount marks the memo seed: queued once, read after paint.
 f.c.globalRevalidate=true;f.c.deferGlobalPanels();f.c.deferGlobalPanels();assert.equal(requests,0);
 f.settle();assert.equal(requests,1);
});
test('global catalog cold mount: a server snapshot applied before idle drops the queued read',()=>{
 const f=fixture();let requests=0;
 Object.assign(f.c,{globalLoaded:true,globalFetching:false,globalRevalidate:true,fetchGlobalPanels(){requests++}});
 vm.runInContext(read('cards-gallery-global').split('  var globalReadQueued = false;')[1].split('  function onCardsMountGlobal')[0].replace(/^/,'var globalReadQueued = false;'),f.c);
 // Only an applied server snapshot clears the mark; the memo seed never does.
 assert.match(read('cards-gallery-global'),/globalLoaded = true;\s+globalRevalidate = false;/);
 assert.doesNotMatch(read('cards-gallery-cursor'),/globalRevalidate/);
 f.c.deferGlobalPanels();assert.equal(requests,0);
 // The launcher opens before idle: its read runs and its snapshot applies.
 f.c.fetchGlobalPanels();f.c.globalRevalidate=false;
 f.settle();assert.equal(requests,1,'no second catalog GET after the explicit read applied');
});
test('global catalog cold mount: a reset before idle keeps the memo revalidation for the next mount',()=>{
 const f=fixture();let requests=0;
 Object.assign(f.c,{globalLoaded:true,globalFetching:false,globalRevalidate:true,fetchGlobalPanels(){requests++}});
 vm.runInContext(read('cards-gallery-global').split('  var globalReadQueued = false;')[1].split('  function onCardsMountGlobal')[0].replace(/^/,'var globalReadQueued = false;'),f.c);
 assert.match(read('cards-gallery-global'),/function onCardsUnmountGlobal\(\) \{\s+globalReadQueued = false;/);
 f.c.deferGlobalPanels();
 // A CSR swap resets the session (cancelling the after-paint read) and unmounts.
 f.reset();f.c.globalReadQueued=false;f.settle();assert.equal(requests,0);
 // The warm mount queues the still-unconfirmed memo read again.
 f.c.deferGlobalPanels();f.settle();assert.equal(requests,1);
 // Once a server snapshot applies, later warm mounts skip the read.
 f.c.globalRevalidate=false;f.c.deferGlobalPanels();f.settle();assert.equal(requests,1);
});
test('terminal restoration and closed dock fetch retain ownership guards',()=>{
 const term=read('terminal');
 assert.match(term,/wsSessionAfterPaint\(function/);
 assert.match(term,/sessionActive && epoch === sessionEpoch\) reconcile\(auxiliaryListRead\)/);
 assert.match(term,/if \(!current\(\)\) return;\s+auxiliaryListRead = \{ value: v, asked: wait\.asked \}/);
 assert.match(term,/sessionEpoch\+\+;\s+auxiliaryListRead = false;/);
 const closed=read('dashboard-board-mount');
 assert.match(closed,/var current = sessionCurrent\(\)/);
 assert.match(closed,/function afterSwap\(run\) \{\s+if \(!current\(\)\) return;/);
 assert.match(closed,/afterSwap\(function \(\) \{ done\(frag/);
});
test('background jobs: production fetch boot/open/idle and stale response',async()=>{
 const f=fixture(),pending=[];
 Object.assign(f.c,{rid:'one',hudXk:{},hudXkRoots:1,bgSt:{open:false},bgListRequest:null,bgListDirty:true,bgListFailed:false,
 bgPageHidden:()=>false,bgXkPull:()=>f.c.bgExecFetchList(),fetch:()=>new Promise(resolve=>pending.push(resolve))});
 // The subtree model and its list read live outside the sliced range.
 f.c.bgM={issueList:()=>1,listURL:()=>'/list',applyList:()=>({accepted:false})};
 Object.assign(f.c,{bgModel:()=>f.c.bgM,bgListGet:(url,opts)=>f.c.fetch(url,opts)});
 vm.runInContext(functionSource('dashboard-bg-exec-monitor','bgExecFetchList','bgSelectJob'),f.c);
 f.c.bgExecFetchList();assert.equal(pending.length,0);f.settle();assert.equal(pending.length,1);
 f.c.bgListRequest=null;f.reset();
 pending.shift()({ok:true,json:async()=>({jobs:[{id:'old'}]})});
 for(let i=0;i<8;i++)await Promise.resolve();assert.equal(f.c.bgSt.jobs,undefined);
 f.c.bgExecFetchList();assert.equal(pending.length,0);f.c.bgSt.open=true;f.c.bgExecFetchList();assert.equal(pending.length,1);
 f.settle();assert.equal(pending.length,1);f.c.bgListRequest=null;
 pending.shift()({ok:true,json:async()=>({jobs:[{id:'old'}]})});
 for(let i=0;i<8;i++)await Promise.resolve();assert.equal(f.c.bgSt.jobs,undefined);
});
test('bootstrap: actual response discarded after session reset',async()=>{
 const f=fixture(),pending=[];let applied=0;
 Object.assign(f.c,{rid:'one',bpCurrent:()=>f.c.sessionCurrent(),fetch:()=>new Promise(resolve=>pending.push(resolve))});
 vm.runInContext(functionSource('dashboard-bootstrap-prompt','bpFetch','bpCheck'),f.c);
 f.c.bpFetch(false,()=>applied++);f.reset();pending.shift()({ok:true,json:async()=>({show:true})});
 for(let i=0;i<8;i++)await Promise.resolve();assert.equal(applied,0);
});
test('bootstrap production schedule/check: boot, idle, open and stale response',async()=>{
 const f=fixture(),pending=[];let shown=0;
 Object.assign(f.c,{rid:'one',hostedPage:true,bpFreshGap:0,bpState:{busy:false,card:null,lastFresh:0},bpCurrent:()=>f.c.sessionCurrent(),
 bpMuted:()=>false,bpRemove(){},bpShow(){shown++},fetch:()=>new Promise(resolve=>pending.push(resolve))});
 f.c.window.fetch=f.c.fetch;
 for(const [a,b] of [['bpFetch','bpCheck'],['bpCheck','bpSchedule'],['bpSchedule','bpWatch']])
 vm.runInContext(functionSource('dashboard-bootstrap-prompt',a,b),f.c);
 const timers=()=>{while(f.timers.length)f.timers.shift()()};
 f.c.bpSchedule();timers();assert.equal(pending.length,0);f.settle();timers();assert.equal(pending.length,1);
 f.reset();f.c.bpState={busy:false,card:null,lastFresh:0};
 pending.shift()({ok:true,json:async()=>({show:true})});for(let i=0;i<8;i++)await Promise.resolve();assert.equal(shown,0);
 f.c.bpSchedule();f.c.bpState.card={};f.c.bpSchedule();timers();assert.equal(pending.length,1);
 f.settle();timers();assert.equal(pending.length,1);
 pending.shift()({ok:true,json:async()=>({show:true})});for(let i=0;i<8;i++)await Promise.resolve();assert.equal(shown,1);
});
