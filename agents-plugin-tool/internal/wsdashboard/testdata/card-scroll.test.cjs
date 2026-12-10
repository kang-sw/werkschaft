const test=require('node:test'), assert=require('node:assert/strict'), vm=require('node:vm'), fs=require('node:fs'), path=require('node:path');
const source=n=>fs.readFileSync(path.join(__dirname,'../assets',n),'utf8');
function runtime() {
  const listeners={}, saved=new Map(), tables=[new Map(),new Map()];
  const c=vm.createContext({window:{addEventListener:(n,fn)=>listeners[n]=fn, sessionStorage:{getItem:k=>saved.get(k),removeItem:k=>saved.delete(k)}},
    Map,WeakMap,TextEncoder,Date,Number,JSON,Object,Array,opt:{key:'ws.dashboard.cards.a'},viewLive:()=>true,viewResume:()=>{},
    requestAnimationFrame:fn=>fn(),viewTable:global=>tables[+!!global]});
  vm.runInContext(source('cards-scroll.js')+source('cards-scroll-storage.js')+source('cards-view-state.js').slice(source('cards-view-state.js').indexOf('  function viewRead('),source('cards-view-state.js').indexOf('  function viewLive(')),c);
  return {c,listeners,saved,tables};
}
test('frame-only and pending snapshots round trip through bounded tab mirror',()=>{
  const {c,tables}=runtime();
  c.viewWrite(tables[0],'c:frame',{scrollTop:0,scrollLeft:0,frame:{docPath:'index.html',x:0,y:400,targets:[]}});
  const d=c.exportViewState();assert.equal(d.sessions.a.cards['c:frame'].frame.y,400);
  tables[0].clear();c.importViewState(d);assert.equal(c.viewRead(tables[0],'c:frame').frame.y,400);
  c.viewWrite(tables[0],'c:frame',{scrollTop:0,scrollLeft:0});assert.equal(c.exportViewState().sessions.a,undefined);
});
test('tab mirror caps sessions/cards/targets/UTF8 bytes and rejects corrupt records',()=>{
  const {c,tables,saved}=runtime();
  const d={v:1,global:{ts:1,cards:{}},sessions:{}};
  for(let i=0;i<70;i++) d.sessions['s'+i]={ts:i,cards:{'c:old':{x:0,y:20}}};
  saved.set('ws.dashboard.card-scroll.v1',JSON.stringify(d));
  for(let i=0;i<40;i++)c.viewWrite(tables[0],'c:'+i,{scrollTop:i+1,frame:{docPath:'한'.repeat(1000),y:40,targets:Array.from({length:10},(_,j)=>({sel:'#a'+j,y:30}))}});
  const out=c.exportViewState();assert.ok(Object.keys(out.sessions).length<=50);assert.equal(Object.keys(out.sessions.a.cards).length,32);
  assert.equal(out.sessions.a.cards['c:39'].frame.targets.length,8);assert.ok(new TextEncoder().encode(JSON.stringify(out)).length<=262144);
  saved.set('ws.dashboard.card-scroll.v1','broken');assert.equal(Object.keys(c.scrollDoc().sessions).length,0);assert.equal(saved.size,0);
  saved.set('ws.dashboard.card-scroll.v1','{"v":2}');assert.equal(c.scrollDoc().v,1);assert.equal(saved.size,0);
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
