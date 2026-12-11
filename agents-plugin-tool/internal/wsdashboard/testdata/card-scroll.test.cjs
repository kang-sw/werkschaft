const test=require('node:test'), assert=require('node:assert/strict'), vm=require('node:vm'), fs=require('node:fs'), path=require('node:path');
const source=n=>fs.readFileSync(path.join(__dirname,'../assets',n),'utf8');
function fakeStore() {
  const entries=new Map();
  return {maxEntries:10000, scope:rid=>rid?'s:'+encodeURIComponent(rid)+':':'g:',
    get:key=>entries.get(key), has:key=>entries.has(key),
    set:(key,text)=>{assert.equal(typeof text,'string');entries.set(key,text);}, delete:key=>entries.delete(key),
    keys:prefix=>[...entries.keys()].filter(key=>key.startsWith(prefix)), size:()=>entries.size,
    getAsync:key=>Promise.resolve(entries.get(key)), hydrated:()=>true, ready:()=>Promise.resolve(),
    flush:()=>Promise.resolve(), mode:()=> 'memory'};
}
function runtime() {
  const listeners={}, store=fakeStore();
  const c=vm.createContext({window:{WsCardScrollStore:store,addEventListener:(n,fn)=>listeners[n]=fn},
    Map,WeakMap,Date,Number,JSON,Object,Array,opt:{key:'ws.dashboard.cards.a'}, cards:[], topics:{}, globalMounts:{},
    zoomByKey:new Map(), wheelRawByKey:new Map(), requestAnimationFrame:fn=>fn()});
  vm.runInContext(source('cards-scroll.js')+source('cards-scroll-storage.js')+source('cards-view-state.js'),c);
  c.viewLive=()=>true;c.viewResume=()=>{};
  return {c,listeners,store,tables:[c.viewTable(false),c.viewTable(true)]};
}
test('frame-only and pending snapshots round trip through the store and legacy export',()=>{
  const {c,tables,store}=runtime();
  c.viewWrite(tables[0],'c:frame',{scrollTop:0,scrollLeft:0,frame:{docPath:'index.html',x:0,y:400,targets:[]}},'r:\\nfile');
  const d=c.exportViewState();assert.equal(d.sessions.a.cards['c:frame'].frame.y,400);
  assert.equal(d.sessions.a.cards['c:frame'].k,'r:\\nfile');
  store.delete(tables[0].prefix+'c:frame');c.importViewState(d);assert.equal(c.viewRead(tables[0],'c:frame').frame.y,400);
  c.viewWrite(tables[0],'c:frame',{scrollTop:0,scrollLeft:0});assert.equal(c.exportViewState().sessions.a,undefined);
});
test('legacy export keeps all scoped entries and imports only absent valid entries',()=>{
  const {c,tables,store}=runtime();
  store.set(store.scope('other')+'c:other','{"x":0,"y":80}');
  for(let i=0;i<70;i++)c.viewWrite(tables[0],'c:'+i,{scrollTop:i+1,frame:{docPath:'한'.repeat(1000),y:40,targets:Array.from({length:10},(_,j)=>({sel:'#a'+j,y:30}))}});
  c.viewWrite(tables[1],'z:raw',{zoom:1.1,zoomRaw:1.123});
  const out=c.exportViewState();assert.deepEqual(Object.keys(out.sessions),['a']);assert.equal(Object.keys(out.sessions.a.cards).length,70);
  assert.equal(out.sessions.a.cards['c:69'].frame.targets.length,8);
  out.sessions.a.cards['c:0'].y=999;out.sessions.a.cards['c:new']={x:2,y:44,k:'file'};out.sessions.a.cards['c:bad']={x:'bad',y:1};
  c.importViewState(out);assert.equal(c.viewRead(tables[0],'c:0').scrollTop,1);
  assert.equal(c.viewRead(tables[0],'c:new','file').scrollTop,44);assert.equal(c.viewRead(tables[0],'c:bad'),null);
  assert.equal(c.viewRead(tables[1],'z:raw').zoomRaw,1.123);
  assert.equal(c.viewRead(tables[0],'c:new','different'),null);
});
test('host validates frame sources, ignores clamps, exports pending until matching done/cancel',()=>{
  const {c,listeners}=runtime(), posts=[], frame={contentWindow:{postMessage:m=>posts.push(m)}}, card={kind:'preview'};
  c.frameRestore(card,{docPath:'index.html',x:10,y:500,targets:[]});c.frameBind(card,frame);
  const send=(data,source=frame.contentWindow)=>listeners.message({data,source});
  send({wsPreviewReady:1,docPath:'index.html'},{});assert.equal(posts.length,0);
  send({wsPreviewReady:1,docPath:'index.html'});send({wsPreviewReady:1,docPath:'index.html'});assert.equal(posts.length,2);
  send({wsPreviewScroll:{docPath:'index.html',y:80,clamped:true}});assert.equal(c.frameState(card).y,500);
  const gen=card._previewFramePending.gen;
  send({wsPreviewRestoreDone:true,gen:gen-1,docPath:'index.html'});assert.equal(c.frameState(card).y,500);
  send({wsPreviewRestoreCancel:true,gen,docPath:'index.html'});send({wsPreviewReady:1,docPath:'index.html'});assert.equal(posts.length,2);
  send({wsPreviewScroll:{docPath:'index.html',y:90}});assert.equal(c.frameState(card).y,90);
  c.frameRestore(card,{docPath:'index.html',y:600});send({wsPreviewRestoreDone:true,gen:card._previewFramePending.gen,docPath:'index.html'});
  assert.equal(card._previewFramePending,null);assert.equal(c.frameState(card).y,600);
});
test('a different ready document retires unreachable restores and resumes capture',()=>{
  for(const kind of ['preview','panel']){
    const {c,listeners}=runtime(),posts=[],frame={contentWindow:{postMessage:m=>posts.push(m)}},card={kind};
    const prefix=kind==='panel'?'_panelFrame':'_previewFrame';
    c.frameRestore(card,{docPath:'index.html',x:10,y:420,targets:[]});c.frameBind(card,frame);
    const send=data=>listeners.message({source:frame.contentWindow,data});
    send({wsPreviewReady:1,docPath:'index.html'});assert.equal(posts.length,1);
    const gen=card[prefix+'Pending'].gen;
    send({wsPreviewReady:1,docPath:'sub.html'});
    assert.equal(card[prefix+'Pending'],null);assert.equal(posts.length,1);
    send({wsPreviewScroll:{docPath:'sub.html',x:30,y:250,targets:[]}});
    send({wsPreviewRestoreDone:true,gen,docPath:'index.html'});
    assert.equal(c.frameState(card).docPath,'sub.html');assert.equal(c.frameState(card).y,250);
    c.frameUnbind(card);c.frameBind(card,frame);
    send({wsPreviewReady:1,docPath:'index.html'});
    assert.equal(card[prefix+'Pending'],null);assert.equal(c.frameState(card),null);
    assert.equal(posts.length,1,'saved subpage must not replay into a remounted entry page');
    send({wsPreviewScroll:{docPath:'index.html',y:90}});assert.equal(c.frameState(card).y,90);
  }
});
test('passive body tracker ignores lifecycle clamps, retains delayed ranges and user cancels',()=>{
  const {c}=runtime(), listeners={}, body={scrollTop:80,scrollLeft:20,clientHeight:100,clientWidth:100,scrollHeight:1000,scrollWidth:1000,
    addEventListener:(n,fn)=>listeners[n]=fn}, card={kind:'panel',body,_panelMounted:true};
  c.scrollTrack(card);listeners.scroll();assert.equal(card._lastScroll.scrollTop,80);
  c.viewLive=()=>false;body.scrollTop=0;listeners.scroll();assert.equal(card._lastScroll.scrollTop,80);
  c.scrollHide(card,true);body.scrollTop=0;listeners.scroll();assert.equal(card._lastScroll.scrollTop,80);assert.equal(card._panelBodyPending.scrollTop,80);
  c.viewLive=()=>true;c.scrollHide(card,false);body.scrollHeight=100;c.scrollResume(card,'_panelBodyPending',true);assert.equal(card._panelBodyPending.scrollTop,80);
  body.scrollHeight=1000;c.scrollResume(card,'_panelBodyPending',true);assert.equal(body.scrollTop,80);assert.equal(body.scrollLeft,20);
  card._panelBodyPending={scrollTop:900};listeners.wheel();assert.equal(card._panelBodyPending,null);
});
test('image load retries an overflowing restore and disposal retires every listener',()=>{
  const {c}=runtime(), handlers=new Map();
  const body={scrollTop:0,scrollLeft:0,clientHeight:100,clientWidth:100,scrollHeight:100,scrollWidth:100,
    addEventListener:(type,fn)=>{if(!handlers.has(type))handlers.set(type,new Set());handlers.get(type).add(fn);},
    removeEventListener:(type,fn)=>handlers.get(type).delete(fn)};
  const fire=type=>handlers.get(type).forEach(fn=>fn({}));
  const card={kind:'preview',body,_previewFilled:true,_previewScroll:{scrollTop:180,scrollLeft:30}};
  c.viewResume=card=>c.scrollResume(card,'_previewScroll',card._previewFilled);
  c.scrollTrack(card);c.viewResume(card);assert.equal(card._previewScroll.scrollTop,180);
  // Only the overflowing image grows; the observed body/wrapper boxes stay fixed.
  body.scrollHeight=600;body.scrollWidth=500;fire('load');
  assert.equal(body.scrollTop,180);assert.equal(body.scrollLeft,30);assert.equal(card._previewScroll,null);
  card._previewScroll={scrollTop:400};fire('wheel');fire('load');assert.equal(body.scrollTop,180);
  c.scrollForget(card);assert.ok([...handlers.values()].every(set=>set.size===0));
  c.scrollTrack(card);c.scrollTrack(card);assert.ok([...handlers.values()].every(set=>set.size===1));
  c.scrollForget(card);assert.ok([...handlers.values()].every(set=>set.size===0));
});
test('injected child normalizes capabilities, LRU-bounds targets, and rejects non-parent restore',()=>{
  const go=fs.readFileSync(path.join(__dirname,'../fs_capability.go'),'utf8');
  const script=go.match(/const previewZoomBridgeScript = `([\s\S]*?)`/)[1].split('</script>')[1].replace(/^<script>|<\/script>\s*$/g,'');
  const listeners={}, messages=[], queue=[], root={nodeType:1,localName:'html',parentElement:null}, body={nodeType:1,localName:'body',parentElement:root}, els={};
  const parent={postMessage:m=>messages.push(m)}, document={documentElement:root,body,scrollingElement:root,readyState:'loading',querySelector:s=>els[s],addEventListener:(n,fn)=>listeners['doc:'+n]=fn};
  const c={parent,document,URLSearchParams,setTimeout,clearTimeout,location:{pathname:'/s/r/fs/mock/rotating/index.html',search:'?page=1'},
    scrollX:0,scrollY:0,addEventListener:(n,fn)=>listeners[n]=fn,requestAnimationFrame:fn=>(queue.push(fn),queue.length),cancelAnimationFrame:()=>{},scrollTo:(x,y)=>{c.scrollX=x;c.scrollY=y;}};
  c.window=c;vm.runInNewContext(script,c);
  const flush=()=>{while(queue.length)queue.shift()();};
  for(let i=0;i<10;i++) {const el={nodeType:1,localName:'div',parentElement:body,scrollTop:i+1,scrollLeft:2};for(let j=0;j<i;j++)el.previousElementSibling={localName:'div',previousElementSibling:el.previousElementSibling};
    els['html:nth-of-type(1)>body:nth-of-type(1)>div:nth-of-type('+(i+1)+')']=el;listeners['doc:scroll']({target:el});flush();}
  const s=messages.at(-1).wsPreviewScroll;assert.equal(s.docPath,'index.html?page=1');assert.equal(s.targets.length,8);assert.equal(s.targets[0].y,3);
  listeners.message({source:{},data:{wsPreviewRestoreScroll:{gen:1,docPath:s.docPath,y:500}}});assert.equal(c.scrollY,0);
  listeners.message({source:parent,data:{wsPreviewRestoreScroll:{gen:1,docPath:'sub.html',y:500}}});assert.equal(c.scrollY,0);
  listeners.message({source:parent,data:{wsPreviewRestoreScroll:{gen:1,docPath:s.docPath,y:500}}});assert.equal(c.scrollY,500);
  listeners.wheel();document.readyState='complete';listeners.load();flush();
  assert.ok(messages.some(m=>m.wsPreviewRestoreCancel));assert.ok(!messages.some(m=>m.wsPreviewRestoreDone));
});

test('detached frame release cannot unbind its remounted replacement',()=>{
 const {c}=runtime(),card={kind:'panel'},old={},live={};
 c.frameBind(card,old);c.frameRestore(card,{y:420});c.frameBind(card,live);
 c.frameUnbind(card,old);
 assert.equal(c.scrollFrames.size,1);assert.ok(c.scrollFrames.has(live));
 c.frameUnbind(card,live);assert.equal(c.scrollFrames.size,0);
 assert.equal(c.frameState(card).y,420);
});

// Exercise the actual preview helpers in their own IIFE, as in the assembled assets.
function previewRuntime() {
  const r=runtime(),{c,store}=r,preview=source('preview.js');
  c.previewCards={scrollState:c.scrollState,scrollResume:c.scrollResume,frameState:c.frameState,
    frameRestore:c.frameRestore,frameUnbind:c.frameUnbind,viewRetarget:c.viewRetarget,viewLive:()=>true};
  c.window.WsPreview=vm.runInContext('(function(){var cards=previewCards;function normPreviewZoom(z){return z>0?z:1;}'+
    preview.slice(preview.indexOf('  function viewState('),preview.indexOf('  function note('))+
    preview.slice(preview.indexOf('  function previewKey('),preview.indexOf('  function carryPreviewScroll('))+
    'return {viewState:viewState,restoreView:restoreView,resumeView:resumeView,targetKey:previewKeyNoLine,reset:resetPreviewScroll};})()',c);
  c.viewResume=c.window.WsPreview.resumeView;
  let flushes=0;store.flush=()=>{flushes++;return Promise.resolve();};
  return {...r,pv:c.window.WsPreview,flushes:()=>flushes};
}
function previewCard(r,id='one',path='A.txt') {
  return {id,kind:'preview',data:{path},k:{viewState:r.pv.viewState,restoreView:r.pv.restoreView},
    _previewFilled:true,body:{scrollTop:0,scrollLeft:0,clientWidth:100,clientHeight:100,scrollWidth:1000,scrollHeight:1000}};
}
async function settle() {for(let i=0;i<12;i++)await Promise.resolve();}
test('close persists path state, removes instance orphans, and reopen ignores stale targets',()=>{
  const r=previewRuntime(),{c,pv,store}=r,card=previewCard(r),table=c.viewTable(false),pk=pv.targetKey(card.data);
  card.body.scrollTop=312;card._previewZoom=1.25;
  c.viewBoundary(card,table,pv.viewState(card));
  assert.equal(JSON.parse(store.get(table.prefix+'c:one')).k,pk);
  c.viewClose(card);assert.equal(store.has(table.prefix+'c:one'),false);assert.equal(r.flushes(),1);
  assert.equal(c.viewReadPath(table,pk).scrollTop,312);
  const reopened=previewCard(r,'two');
  c.viewWrite(table,'c:two',{scrollTop:666},pv.targetKey({path:'other.txt'}));
  c.viewRestoreCard(reopened);assert.equal(reopened._previewScroll.scrollTop,312);
  assert.equal(reopened._previewZoom,1.25);assert.equal(reopened._viewSeen,true);
  const anchored=previewCard(r,'line');anchored.data.line=20;c.viewRestoreCard(anchored);
  assert.equal(anchored._previewScroll,null,'explicit line skips path fallback');
  const plain={id:'terminal',kind:'terminal'};c.viewWrite(table,'c:terminal',{scrollTop:9});c.viewClose(plain);
  assert.equal(store.has(table.prefix+'c:terminal'),false);
});
test('explicit top reset clears both keys while untouched sibling preserves path fallback',()=>{
  const r=previewRuntime(),{c,pv,store}=r,table=c.viewTable(false),card=previewCard(r),pk=pv.targetKey(card.data);
  c.viewWritePath(table,pk,{scrollTop:200});
  c.viewBoundary(previewCard(r,'sibling'),table,{scrollTop:0});
  assert.equal(c.viewReadPath(table,pk).scrollTop,200);
  c.viewClose(previewCard(r,'sibling-close'));
  assert.equal(c.viewReadPath(table,pk).scrollTop,200);
  const handlers={};card.body.addEventListener=(name,fn)=>handlers[name]=fn;c.scrollTrack(card);
  card.body.scrollTop=25;handlers.scroll();assert.equal(card._viewSeen,true);
  card.body.scrollTop=0;handlers.scroll();c.viewBoundary(card,table,pv.viewState(card));
  assert.equal(store.has(table.prefix+'c:one'),false);assert.equal(c.viewReadPath(table,pk),null);assert.equal(card._viewSeen,false);
  c.viewWritePath(table,pk,{scrollTop:10});card._viewSeen=true;c.viewClose(card);
  assert.equal(c.viewReadPath(table,pk),null,'close also honors an explicit reset');
});
test('retarget saves outgoing before reset and seeds A to B to A after data assignment',()=>{
  const r=previewRuntime(),{c,pv,store}=r,card=previewCard(r),table=c.viewTable(false);
  card.body.scrollTop=234;card._previewZoom=1.2;
  c.viewBoundary(card,table,pv.viewState(card));
  let seed=pv.reset(card,{path:'B.txt'});assert.equal(seed,null);
  assert.equal(c.viewReadPath(table,pv.targetKey({path:'A.txt'})).scrollTop,234);
  assert.equal(store.has(table.prefix+'c:one'),false);
  card.data={path:'B.txt'};card._previewFilled=true;card.body.scrollTop=81;
  seed=pv.reset(card,{path:'A.txt'});card.data={path:'A.txt'};pv.restoreView(card,seed);
  assert.equal(seed.scrollTop,234);assert.equal(card._previewZoomKey,pv.targetKey(card.data));assert.equal(card._viewSeen,true);
  seed=pv.reset(card,{path:'B.txt',line:12});assert.equal(seed,null,'line anchor wins over stored B');
  assert.equal(r.flushes(),3);
  const pane=previewCard(r);delete pane.data;pane._isPane=true;
  seed=pv.reset(pane,{path:'A.txt'});pane.data={path:'A.txt'};pv.restoreView(pane,seed);
  assert.equal(seed.scrollTop,234,'first pane open looks up the path without outgoing data');
});
test('late hydration preserves filled preview and rejects interaction, generation, target, close and line races',async()=>{
  const mutations=[null,card=>{card._lastScroll={scrollTop:0};},card=>{card._viewGen++;},
    card=>{card.data={path:'B.txt'};},card=>{card.disposed=true;},card=>{card._previewClosed=true;},
    card=>{card.data.line=9;},card=>{card._previewScroll={scrollTop:2};}];
  for(const mutate of mutations) {
    const r=previewRuntime(),{c,pv,store}=r,card=previewCard(r),pending=[];
    store.getAsync=key=>new Promise(resolve=>pending.push({key,resolve}));
    c.viewRestoreCard(card);assert.equal(card._previewScroll,null);card._previewFilled=true;
    if(mutate)mutate(card);
    pending[0].resolve(JSON.stringify({x:4,y:175,k:pv.targetKey({path:'A.txt'})}));await settle();
    assert.equal(card.body.scrollTop,mutate?0:175);
    assert.equal(card._previewFilled,true,'late apply retains post-fill readiness');
  }
});
test('late path lookup follows stale instance miss, obeys retarget guard and close tombstones',async()=>{
  const r=previewRuntime(),{c,pv,store}=r,card=previewCard(r),pending=[];
  store.getAsync=key=>new Promise(resolve=>pending.push({key,resolve}));
  c.viewRestoreCard(card);card._previewFilled=true;
  pending.shift().resolve(JSON.stringify({x:0,y:999,k:'wrong'}));await settle();
  assert.equal(pending[0].key,c.viewTable(false).prefix+'f:'+pv.targetKey(card.data));
  pending.shift().resolve(JSON.stringify({x:0,y:222}));await settle();assert.equal(card.body.scrollTop,222);
  card._lastScroll=null;card._previewScroll=null;
  const data={path:'B.txt'};pv.reset(card,data);card.data=data;card._previewFilled=true;
  await settle();assert.equal(pending[0].key,c.viewTable(false).prefix+'f:'+pv.targetKey(data));
  pending.shift().resolve(JSON.stringify({x:0,y:88}));await settle();assert.equal(card.body.scrollTop,88);
  const next={path:'C.txt'};pv.reset(card,next);card.data=next;card._previewFilled=true;
  await settle();c.viewClose(card);pending.shift().resolve(JSON.stringify({x:0,y:99}));await settle();
  assert.equal(card.body.scrollTop,88,'close invalidates unresolved path generation');
});
test('no store is a no-op and legacy panel, explorer and zoom shapes remain encoded',()=>{
  const {c,store}=runtime(),table=c.viewTable(false);
  const state={inlinePreview:{path:'inline.html',root:'/r',scrollTop:42,zoom:1.3,frame:{docPath:'index.html',y:30,targets:[]}}};
  c.viewWrite(table,'c:explorer',state);assert.equal(JSON.parse(store.get(table.prefix+'c:explorer')).inlinePreview.scrollTop,42);
  assert.equal(c.viewRead(table,'c:explorer').inlinePreview.frame.y,30);
  c.viewWrite(table,'p:t:topic',{scrollTop:12,scrollLeft:4});assert.equal(c.viewRead(table,'p:t:topic').scrollLeft,4);
  c.window.WsCardScrollStore=null;assert.equal(c.viewTable(false),null);
  assert.equal(c.viewRead(table,'p:t:topic'),null);c.viewWrite(table,'p:t:topic',{scrollTop:50});c.viewDelete(table,'p:t:topic');
  assert.equal(JSON.parse(store.get(table.prefix+'p:t:topic')).y,12);
});
test('late explorer restoration only applies to an empty pane or matching path',async()=>{
  for(const open of [null,'A.txt','B.txt']) {
    const {c,store}=runtime();let resolve;
    store.getAsync=()=>new Promise(r=>{resolve=r;});
    const card={id:'xp',kind:'explorer',k:{restoreView:c.restoreExplorerView},
      inlinePreview:{current:()=>open?{path:open}:null}};
    let resumes=0;c.viewResume=()=>resumes++;
    c.viewRestoreCard(card);resolve(JSON.stringify({x:0,y:0,inlinePreview:{path:'A.txt',scrollTop:42}}));
    await settle();assert.equal(card._inlineView?.path,open==='B.txt'?undefined:'A.txt');assert.equal(resumes,open==='B.txt'?0:1);
  }
});

test('late lookup never overrides iframe scroll or restore cancellation, but ignores clamps and foreign sources',async()=>{
  for(const interaction of ['scroll','cancel','clamp','foreign']) {
    const r=previewRuntime(),{c,pv,store,listeners}=r,card=previewCard(r),pending=[];
    store.getAsync=key=>new Promise(resolve=>pending.push({key,resolve}));
    c.viewRestoreCard(card);card._previewFilled=true;
    const frame={contentWindow:{postMessage:()=>{}}};c.frameBind(card,frame);
    const send=(data,source=frame.contentWindow)=>listeners.message({data,source});
    send({wsPreviewReady:1,docPath:'index.html'});
    if(interaction==='cancel') {
      c.frameRestore(card,{docPath:'index.html',y:90,targets:[]});
      send({wsPreviewRestoreCancel:true,docPath:'index.html',gen:card._previewFramePending.gen});
      assert.equal(card._previewFramePending.cancelled,true);
    } else send({wsPreviewScroll:{docPath:'index.html',y:90,targets:[],clamped:interaction==='clamp'}},interaction==='foreign'?{}:frame.contentWindow);
    pending.shift().resolve(JSON.stringify({x:0,y:175,k:pv.targetKey(card.data),frame:{docPath:'index.html',y:500,targets:[]}}));
    await settle();
    const user=interaction==='scroll'||interaction==='cancel';
    assert.equal(card.body.scrollTop,user?0:175,interaction);
    if(interaction==='scroll')assert.equal(c.frameState(card).y,90);
    if(interaction==='cancel')assert.equal(card._previewFramePending.cancelled,true,'late lookup preserves cancellation');
  }
});
test('preview zoom step and wheel input invalidate a pending view lookup, including reset',async()=>{
  const {makeDomEnv}=require('./html-preview-zoom-dom.cjs'),{win}=makeDomEnv();
  const card=win.WsPreview.open('zoom.html',{keep:true,answer:{kind:'frame',frame:'/frame'}});
  await settle();
  for(const input of [()=>card._previewZoomStep(1),()=>card._previewZoomStep(0),()=>card._previewZoomWheel(-2,0)]) {
    const r=previewRuntime(),pending=[],before=card._viewInput||0;
    // Start the real late-lookup guard against this real preview's card.
    card._lastScroll=null;card._previewScroll=null;
    r.store.getAsync=key=>new Promise(resolve=>pending.push({key,resolve}));
    r.c.viewLate(card,r.c.viewTable(false),r.pv.targetKey(card.data),card._viewGen,false);
    input();assert.ok(card._viewInput>before);
    pending.shift().resolve(JSON.stringify({x:0,y:175,k:r.pv.targetKey(card.data)}));await settle();
    assert.equal(card.body.scrollTop,0,'zoom input must survive the old lookup');
  }
});

test('accepted late frame lookup replays after ready without waiting for another ready message',async()=>{
  const r=previewRuntime(),{c,pv,store,listeners}=r,card=previewCard(r),pending=[],posts=[];
  store.getAsync=key=>new Promise(resolve=>pending.push({key,resolve}));
  c.viewRestoreCard(card);card._previewFilled=true;
  const frame={contentWindow:{postMessage:m=>posts.push(m)}};c.frameBind(card,frame);
  const send=data=>listeners.message({data,source:frame.contentWindow});
  send({wsPreviewReady:1,docPath:'index.html'});assert.equal(posts.length,0);
  pending.shift().resolve(JSON.stringify({x:0,y:175,k:pv.targetKey(card.data),frame:{docPath:'index.html',y:500,targets:[]}}));
  await settle();assert.equal(posts.length,1);assert.equal(posts[0].wsPreviewRestoreScroll.y,500);
  send({wsPreviewRestoreCancel:true,docPath:'index.html',gen:posts[0].wsPreviewRestoreScroll.gen});
  send({wsPreviewScroll:{docPath:'index.html',y:0,targets:[]}});
  assert.equal(c.frameState(card).y,0,'the sent generation can be cancelled by real iframe input');
  send({wsPreviewReady:1,docPath:'index.html'});assert.equal(posts.length,1,'cancelled generations stay cancelled');
});

test('default boundaries preserve saved instance until restore, then top reset clears it',async()=>{
  for(const tableIndex of [0,1]) {
    const {c,tables,store}=runtime(), table=tables[tableIndex];
    const card={id:'cold',kind:'panel',k:{restoreView(){}}};
    const key=table.prefix+'c:cold', saved=JSON.stringify({x:0,y:123});
    store.set(key,saved);
    store.get=()=>undefined;
    let resolve;
    store.getAsync=()=>new Promise(r=>{resolve=r;});
    c.viewRestore(card,table);
    c.viewBoundary(card,table,null);
    c.viewBoundary(card,table,{scrollTop:0});
    assert.equal(store.has(key),true);
    resolve(saved);
    for(let i=0;i<5;i++)await Promise.resolve();
    assert.equal(card._viewSeen,true);
    c.viewBoundary(card,table,{scrollTop:0});
    assert.equal(store.has(key),false);
  }
});

test('cold clamped frame completion retains target for refresh until user scroll',()=>{
  for(const kind of ['preview','panel']){
    const {c,listeners}=runtime(),frame={contentWindow:{postMessage(){}}},card={kind};
    const prefix=kind==='panel'?'_panelFrame':'_previewFrame';
    c.frameRestore(card,{docPath:'index.html',y:420,targets:[{sel:'body',y:420}]});
    c.frameBind(card,frame);
    const send=data=>listeners.message({source:frame.contentWindow,data});
    send({wsPreviewReady:1,docPath:'index.html'});
    assert.equal(card[prefix+'Scroll'],undefined,'cold card has no captured fallback');
    send({wsPreviewRestoreDone:true,gen:card[prefix+'Pending'].gen,docPath:'index.html',
      state:{docPath:'index.html',y:180,clamped:true,targets:[]}});
    assert.equal(card[prefix+'Pending'],null);
    assert.equal(c.frameState(card).y,420);
    send({wsPreviewScroll:{docPath:'index.html',y:180,clamped:true}});
    assert.equal(c.frameState(card).targets[0].y,420);
    c.frameUnbind(card);c.frameBind(card,frame);
    assert.equal(card[prefix+'Pending'].y,420,'refresh replays original target');
    send({wsPreviewReady:1,docPath:'index.html'});
    send({wsPreviewRestoreDone:true,gen:card[prefix+'Pending'].gen,docPath:'index.html',
      state:{docPath:'index.html',y:180,clamped:true}});
    send({wsPreviewScroll:{docPath:'index.html',y:90,targets:[]}});
    assert.equal(c.frameState(card).y,90,'user scroll replaces clamped target');
  }
});
