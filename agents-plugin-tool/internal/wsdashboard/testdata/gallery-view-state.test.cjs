const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const asset = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8').replace(/\r\n/g, '\n');
test('preview cache keys, frame expiry, bypass, failures and budget use the real load path', async () => {
  const shell=runtime(), preview=asset('preview.js');let now=1000,worktree=null;
  const c=vm.createContext({window:{WsShell:{memo:shell.memo}},root:{hasAttribute:()=>worktree!==null,getAttribute:()=>worktree},
    Date:{now:()=>now},rid:()=> 'session',attachmentURL:/^\/s\/.*\/attachment\//,answers:new WeakMap(),cards:{viewLive:()=>true},
    Promise,JSON,Math,regionTeardown:()=>{},resetEditState:()=>{},trackSeen:()=>{},trackReloading:()=>{},isCardEditing:()=>false,wsT:k=>k,guess:()=>'',head:()=>{},isActive:()=>true,epochOf:()=>0,epochOk:()=>true,
    draws:[],draw:(card,v)=>{c.draws.push(v);card.body.content=v;card._previewShownKey=c.previewKeyNoLine(card.data);},note:(card,text)=>{card.body.content=text;}});
  vm.runInContext(preview.slice(preview.indexOf('  function shellMemo('),preview.indexOf('  var answers ='))+
    preview.slice(preview.indexOf('  function viewState('),preview.indexOf('  function note('))+
    preview.slice(preview.indexOf('  function previewKey('),preview.indexOf('  function clearPreviewFrame('))+
    preview.slice(preview.indexOf('  function load('),preview.indexOf('  function isDocked(')),c);
  const d={path:'file.html',root:'/root'}, card={data:d,_previewFilled:true,body:{scrollTop:7,scrollLeft:3}};
  const m=shell.memo('ws.preview.answers',16,2*1024*1024),key='session\n/root\nfile.html';
  const settle=async()=>{for(let i=0;i<12;i++)await Promise.resolve();};
  const run=async(value,reload=false)=>{c.ask=()=>Promise.resolve({ok:true,json:()=>Promise.resolve(value)});c.load(card,reload);await settle();};
  assert.equal(c.answerKey(d,card),key);
  assert.equal(c.answerKey({...d,line:3},card),key+'\ntext=1');
  assert.equal(c.answerKey({...d,line:4},card),c.answerKey({...d,line:3},card),'line number changes only the client jump');
  worktree='/repo';assert.equal(c.answerKey(d,card),'wt:/repo\n/root\nfile.html');worktree=null;
  assert.equal(c.answerKey({...d,out:true},card),null);
  assert.equal(c.answerKey({path:'/s/s1/attachment/abc.png'},card),null);
  await run({kind:'frame',frame:'/cap',ttl:10});
  card.data={...d,line:3};await run({kind:'text',text:'raw source'});
  assert.ok(m.get(key).includes('/cap'));assert.ok(m.get(key+'\ntext=1').includes('raw source'));
  card.data=d;
  assert.equal(typeof m.get(key),'string');
  c.draws=[];c.ask=()=>new Promise(()=>{});now=10999;c.load(card);assert.equal(c.draws.length,1);
  c.draws=[];now=11000;c.load(card);assert.equal(c.draws.length,0);assert.equal(m.get(key),undefined);
  await run({kind:'text',text:'old'});c.draws=[];
  await run({kind:'text',text:'old'});assert.equal(c.draws.length,1,'cached draw only on identical revalidation');
  c.draws=[];await run({kind:'text',text:'new'});assert.equal(c.draws.length,2);assert.equal(card._previewScroll.scrollTop,7);
  c.draws=[];await run({kind:'text',text:'reload'},true);assert.equal(c.draws.length,1);assert.ok(m.get(key).includes('reload'));
  await run({kind:'none',reason:'binary'});assert.equal(m.get(key),undefined);
  await run({kind:'text',text:'before failure'});
  c.ask=()=>Promise.reject(404);c.load(card);await settle();assert.equal(m.get(key),undefined);
  await run({kind:'text',text:'x'.repeat(2*1024*1024)});assert.equal(m.get(key),undefined);
  await run({kind:'text',text:'outside'},true);card.data={...d,out:true};await run({kind:'text',text:'excluded'});
  assert.ok(m.get(key).includes('outside'),'outside answer never replaces inside cache entry');
});
test('changed cache revalidation keeps hidden pending scroll until reveal', async () => {
  const shell=runtime(), {makeDomEnv}=require('./html-preview-zoom-dom.cjs'), {win,doc}=makeDomEnv();
  win.WsShell={memo:shell.memo};
  const m=shell.memo('ws.preview.answers',16,2*1024*1024);
  m.set('s1\n\ncached.txt',Date.now()+'\n'+JSON.stringify({kind:'text',text:'cached'}));
  let answer;win.fetch=()=>new Promise(resolve=>{answer=resolve;});
  const el=doc.body.appendChild(doc.createElement('section')), pane=win.WsPreview.createPane(el);
  const body=el.querySelector('.file-preview-body');body.clientHeight=0;
  pane.open('cached.txt',{scrollTop:123,scrollLeft:8,zoom:1});
  assert.equal(body.querySelector('pre').textContent,'cached','cache hit draws before network response');
  assert.equal(pane.viewState().scrollTop,123,'hidden cache draw exports restore pending');
  answer({ok:true,json:()=>Promise.resolve({kind:'text',text:'changed'})});
  for(let i=0;i<12;i++)await Promise.resolve();
  assert.equal(body.querySelector('pre').textContent,'changed','changed response redraws while hidden');
  assert.equal(pane.viewState().scrollTop,123,'redraw exports restore pending');
  body.clientHeight=480;pane.resumeView();
  assert.equal(body.scrollTop,123);assert.equal(body.scrollLeft,8);
  assert.equal(pane.viewState().scrollTop,123);
});
function fakeStore() {
  const entries=new Map();
  return {maxEntries:10000, scope:rid=>rid?'s:'+encodeURIComponent(rid)+':':'g:',
    get:key=>entries.get(key), has:key=>entries.has(key),
    set:(key,text)=>{assert.equal(typeof text,'string');entries.set(key,text);}, delete:key=>entries.delete(key),
    keys:prefix=>[...entries.keys()].filter(key=>key.startsWith(prefix)), size:()=>entries.size,
    getAsync:key=>Promise.resolve(entries.get(key)), hydrated:()=>true, ready:()=>Promise.resolve(),
    flush:()=>Promise.resolve(), mode:()=> 'memory'};
}
function runtime(store = fakeStore()) {
  const shell = asset('shell.js'), start = shell.indexOf('  var memos = {}'), end = shell.indexOf('\n  }\n', shell.indexOf('  function memo(')) + 5;
  const ctx = vm.createContext({window:{WsCardScrollStore:store,addEventListener:()=>{}},doc:{querySelectorAll:()=>[]},opt:{key:'ws.dashboard.cards.wt:/project'}, cards:[], topics:{}, globalMounts:{}, zoomByKey:new Map(), wheelRawByKey:new Map(),
    child:(sec, key) => sec[key], getMockupZoom:key => ctx.zoomByKey.get(key) || 1, normZoom:Number});
  vm.runInContext(shell.slice(start, end) + '\nfunction galleryShellMemo(n,e,s) { return memo(n,e,s); }\n' + asset('cards-scroll.js')+asset('cards-scroll-storage.js')+asset('cards-view-state.js')+asset('cards-zoom.js'),ctx);
  return ctx;
}
test('gallery repaints restore views without terminal sizing, while explicit size events still fit', () => {
  const c=runtime(); let sizes=0, resumes=0, previews=0, inline=0;
  c.galCursor={scope:'session'}; c.globalMounts={};
  c.window.WsPreview={resumeView:()=>previews++};
  c.Card=function () {};
  const unit=asset('cards-unit.js');
  vm.runInContext(unit.match(/  Card\.prototype\.sized = function \(\) \{[^\n]+/)[0],c);
  const terminal=new c.Card(); terminal.k={sized:()=>sizes++};
  c.cards.push(terminal,{k:{resumeView:()=>resumes++},inlinePreview:{resumeView:()=>inline++}}, {kind:'preview',k:{}});
  for(let i=0;i<10;i++) c.viewFlush();
  assert.equal(sizes,0,'unrelated repaints must not activate, fit or focus terminals');
  assert.equal(resumes,10); assert.equal(previews,10); assert.equal(inline,10);
  terminal.sized(); assert.equal(sizes,1,'resize/unfold/maximize callers keep the real size hook');
  terminal.disposed=true;terminal.sized();assert.equal(sizes,1);
  c.galCursor={scope:'global',id:'term'};c.globalMounts.term={card:terminal};
  c.viewFlush();assert.equal(sizes,1,'global repaint also avoids sizing');
});

test('Sleep Idle registers last activity on open, ticks it, and replaces stale row registrations', () => {
  const {makeDomEnv}=require('./html-preview-zoom-dom.cjs'), {doc}=makeDomEnv();
  let now=10000000, sessions=[{id:'one'},{id:'unknown'}];
  const mk=(tag,cls,text)=>{
    const el=doc.createElement(tag);if(cls)el.className=cls;if(text)el.textContent=text;
    if(tag==='dialog'){el.showModal=()=>{el.open=true;};el.close=()=>{el.open=false;};}
    return el;
  };
  doc.createTextNode=text=>mk('span',null,text);
  const rail=doc.body.appendChild(mk('div')), row=rail.appendChild(mk('div','rs'));
  row.setAttribute('data-rid','one');row.appendChild(mk('span','rid','One'));
  const time=row.appendChild(mk('time','when'));time.setAttribute('data-ms',String(now-300000));
  const c=vm.createContext({doc,window:{},Date:{now:()=>now},Map,Set,
    mk,q:(sel,root)=>Array.from((root||doc).querySelectorAll(sel)),region:()=>rail,railEl:rail,
    rpId:()=> 'sleep-title',gIcon:()=>mk('span'),rpBtn:cls=>mk('button',cls),
    railName:r=>r?.querySelector('.rid')?.textContent || '',
    wsT:(key,n)=>key+(n===undefined?'':':'+n),wsTn:(key,n)=>key+':'+n,wsI18n:{lang:'en'},
    wsDtf:()=>({format:()=> 'date'}),docHidden:()=>false,shHidden:false,
    tkFetch:(url,opts,done)=>done(200,{sessions}),setInterval:()=>1,clearInterval:()=>{}});
  const src=asset('dashboard.js')+asset('dashboard-layout-answers.js');
  vm.runInContext(src.slice(src.indexOf('  function dur('),src.indexOf('  // A usage limit'))+asset('dashboard-ticks.js'),c);
  const actions=asset('dashboard-rail-worktree-actions.js');
  vm.runInContext(actions.slice(actions.indexOf('  function rsleepMake('),actions.indexOf('  function railSleep(')),c);
  const dialog=c.rsleepMake(),button=mk('button');dialog.open(button);
  assert.deepEqual(Array.from(dialog.el.querySelectorAll('.nm'),el=>el.textContent),['One','unknown']);
  const age=dialog.el.querySelector('time.ago');
  assert.equal(age.textContent,'js.rel.m:5');assert.equal(c.tickSets.times.has(age),true);
  assert.equal(dialog.el.querySelectorAll('time.ago').length,1,'missing activity rows have no invented age');
  now+=60000;c.tickTimes();assert.equal(age.textContent,'js.rel.m:6');
  sessions=[{id:'one'}];time.setAttribute('data-ms',String(now-120000));dialog.open(button);
  const replacement=dialog.el.querySelector('time.ago');assert.notEqual(replacement,age);
  assert.equal(replacement.textContent,'js.rel.m:2');
  now+=60000;c.tickTimes();assert.equal(replacement.textContent,'js.rel.m:3');
  assert.equal(c.tickSets.times.has(age),false,'disconnected old clocks are pruned');
});
test('real shell LRU retains 300 JSON entries and evicts sessions in touch order', () => {
  const c = runtime(), m = c.memo('ws.gallery.view',64,0);
  for(let i=0;i<64;i++) m.table('s'+i).set('c:1','{"scrollTop":5}');
  const oldest = m.get('s0'); m.table('s64');
  assert.equal(m.size(),64); assert.equal(m.get('s1'),undefined); assert.equal(m.get('s0'),oldest);
  const table=c.viewTable(false),store=c.window.WsCardScrollStore;
  for(let i=0;i<300;i++) c.viewWrite(table,'c:'+i,{scrollTop:i+1,zoom:1});
  assert.equal(store.size(),300); assert.equal(typeof store.get(table.prefix+'c:299'),'string');
  assert.equal(JSON.parse(store.get(table.prefix+'c:299')).y,300);
  c.viewWrite(table,'c:299',{scrollTop:0,scrollLeft:0,zoom:1,zoomRaw:1});
  assert.equal(store.has(table.prefix+'c:299'),false);
  c.viewWrite(table,'z:raw',{zoom:1,zoomRaw:1.001}); assert.equal(store.has(table.prefix+'z:raw'),true);
  c.viewWrite(table,'z:raw',{zoom:1,zoomRaw:1}); assert.equal(store.has(table.prefix+'z:raw'),false);
  const global=c.viewTable(true); c.viewWrite(global,'c:global',{scrollTop:9});
  for(let i=0;i<65;i++) m.table('other'+i);
  assert.equal(c.viewRead(c.viewTable(true),'c:global').scrollTop,9);
});
test('snapshot refreshes mounted cards and preserves the last capture after teardown', () => {
  const c=runtime(), table=c.viewTable(false);
  c.viewWrite(table,'c:pending',{scrollTop:70});
  c.cards.push({id:'pending',k:{viewState:()=>null}}, {id:'defaults',k:{viewState:()=>({scrollTop:0,scrollLeft:0,zoom:1})}});
  c.topics.hidden={el:{'gal-pbody':{clientHeight:0,clientWidth:80,scrollTop:0}}};
  c.viewWrite(table,'p:t:hidden',{scrollTop:90});
  c.viewSnapshot();
  c.cards[0].k.viewState=()=>({scrollTop:120}); c.viewSnapshot();
  assert.equal(c.viewRead(table,'c:pending').scrollTop,120);
  const mountedOpt=c.opt;c.opt=null;c.cards[0].k.viewState=()=>({scrollTop:0});c.viewSnapshot();
  assert.equal(c.viewRead(table,'c:pending').scrollTop,120);c.opt=mountedOpt;
  assert.equal(c.window.WsCardScrollStore.has(table.prefix+'c:defaults'),false);
  assert.equal(c.viewRead(table,'p:t:hidden').scrollTop,90);
  c.viewMount(); c.viewSnapshot(); assert.equal(c.window.WsCardScrollStore.has(table.prefix+'c:pending'),false);
});
test('mockup maps seed zoom and raw and reset defaults remove old entries', () => {
  const c=runtime(), table=c.viewTable(false);
  c.viewWrite(table,'z:mock',{zoom:1.17,zoomRaw:1.1735}); c.viewMount();
  assert.equal(c.zoomByKey.get('mock'),1.17); assert.equal(c.wheelRawByKey.get('mock'),1.1735);
  c.zoomByKey.delete('mock'); c.wheelRawByKey.delete('mock'); c.viewSnapshot();
  assert.equal(c.window.WsCardScrollStore.has(table.prefix+'z:mock'),false);
});

test('preview scroll waits for a live body, consumes once, and an explicit line wins', async () => {
  const {makeDomEnv}=require('./html-preview-zoom-dom.cjs'), {win,doc}=makeDomEnv();
  const el=doc.body.appendChild(doc.createElement('section')), pane=win.WsPreview.createPane(el);
  const body=el.querySelector('.file-preview-body'); body.clientHeight=0;
  pane.open('reading.html',{scrollTop:123,zoom:1.25,answer:{kind:'frame',frame:'/frame'}});
  for(let i=0;i<12;i++) await Promise.resolve();
  assert.equal(pane.viewState().scrollTop,123,'hidden pending target survives snapshots');
  body.clientHeight=480; pane.resumeView();
  assert.equal(body.scrollTop,123); assert.equal(pane.viewState().zoom,1.25);
  body.scrollTop=33; pane.resumeView(); assert.equal(body.scrollTop,33,'one-shot restore never replays over a reader');
  const card=win.WsPreview.open('lines.txt',{keep:true,line:20,answer:{kind:'text',text:'line\n'.repeat(100)}});
  win.WsPreview.restoreView(card,{scrollTop:999,zoom:1});
  for(let i=0;i<12;i++) await Promise.resolve();
  assert.equal(card.body.scrollTop,19*18-Math.round(card.body.clientHeight/3));
  assert.equal(card._previewScroll,null);
});

test('own skipped contents and disconnected bodies carry prior offsets forward', () => {
  const c=runtime(), table=c.viewTable(false);
  const body={isConnected:true,clientWidth:100,clientHeight:100,scrollTop:0,scrollLeft:0,
    checkVisibility:()=>true,firstElementChild:{checkVisibility:()=>false}};
  c.topics.skipped={el:{'gal-pbody':body}};
  c.viewWrite(table,'p:t:skipped',{scrollTop:321});
  c.viewSnapshot();
  assert.equal(c.viewRead(table,'p:t:skipped').scrollTop,321);
  assert.equal(c.viewLive(body),false);
  body.firstElementChild.checkVisibility=()=>true;
  assert.equal(c.viewLive(body),true);
  body.isConnected=false; assert.equal(c.viewLive(body),false);
});

test('inline restore waits until the explorer stands in its docked pane', () => {
  const c=runtime(); let docked=false,opens=0;
  c.window={WsCards:{isDocked:()=>docked}};
  const card={el:{},inlinePreview:{viewState:()=>undefined,preview:(path,state)=>{opens++;assert.equal(path,'read.html');assert.equal(state.scrollTop,234);}}};
  c.restoreExplorerView(card,{inlinePreview:{path:'read.html',scrollTop:234,zoom:1.25}});
  c.restoreInlineView(card); assert.equal(opens,0);assert.equal(c.explorerViewState(card).inlinePreview.scrollTop,234);
  docked=true;c.restoreInlineView(card);c.restoreInlineView(card);assert.equal(opens,1);assert.equal(card._inlineView,null);
});

test('docked body replay waits for stub hydration and retries on the existing wrap hook', () => {
  const c=runtime();let stub=true;
  const body={clientWidth:100,clientHeight:100,scrollWidth:100,scrollHeight:100,isConnected:true,scrollTop:0,scrollLeft:0,parentNode:{hasAttribute:key=>stub && key==='data-wb-stub'}};
  c.viewWrite(c.viewTable(false),'p:t:deep',{scrollTop:222});
  c.viewRestoreBody(body,'t:deep'); assert.equal(body.scrollTop,0);assert.equal(c.viewScrollPending.has(body),true);
  stub=false;c.viewRestoreBody(body,'t:deep');assert.equal(body.scrollTop,0);assert.equal(c.viewScrollPending.has(body),true);
  body.scrollHeight=400;c.viewRestoreBody(body,'t:deep');assert.equal(body.scrollTop,222);assert.equal(c.viewScrollPending.has(body),false);
  body.scrollTop=42;c.viewRestoreBody(body,'t:deep');assert.equal(body.scrollTop,42);
});


test('completed short history clamps once and explicit input cancels a pending topic', () => {
  const c=runtime(); let top=0, pending=true;
  const body={clientWidth:100,clientHeight:100,scrollWidth:100,scrollHeight:180,isConnected:true,parentNode:{hasAttribute:()=>false},scrollLeft:0,
    get scrollTop(){return top;},set scrollTop(value){top=Math.min(value,80);}};
  const root={closest:()=>body,querySelector:()=>null,_wbHistoryPending:[{}],_wbHistoryFilling:false,_wbFillPending:false};
  c.viewScrollPending.set(body,{scrollTop:222});c.viewFinish(root);assert.equal(top,0);assert.equal(c.viewScrollPending.has(body),true);
  root._wbHistoryPending=[];c.viewFinish(root);assert.equal(top,80);assert.equal(c.viewScrollPending.has(body),false);
  c.viewScrollPending.set(body,{scrollTop:222});c.viewCancel({closest:()=>body});c.viewFinish(root);assert.equal(top,80);assert.equal(c.viewScrollPending.has(body),false);
});


test('cold save snapshots globals independently of the guarded session snapshot', () => {
  const c=runtime();let state={scrollTop:187,zoom:1.25},unmounts=0;
  c.window.WsPreview={viewState:()=>state};
  c.globalMounts={global:{kind:'preview',handle:{unmount:()=>unmounts++},unavail:false,card:{id:'global',kind:'preview',_global:true}}};
  c.viewSave();assert.equal(c.viewRead(c.viewTable(true),'c:global').scrollTop,187);
  state=null;c.viewSave();assert.equal(c.viewRead(c.viewTable(true),'c:global'),null);
  state={scrollTop:0,zoom:1};c.viewSave();assert.equal(c.window.WsCardScrollStore.has(c.viewTable(true).prefix+'c:global'),false);
  assert.equal(unmounts,0);
});

// Hold the same hydration/local-precedence boundary the real store exposes.
function heldStore(saved) {
  const store=fakeStore(), local=new Set(), put=store.set, remove=store.delete;
  let release, hydrated=false;
  const ready=new Promise(resolve=>release=resolve);
  store.set=(key,text)=>{local.add(key);put(key,text);};
  store.delete=key=>{local.add(key);remove(key);};
  store.hydrated=()=>hydrated; store.ready=()=>ready;
  return {store,local,release:()=>{
    for(const [key,value] of Object.entries(saved))if(!local.has(key))put(key,JSON.stringify(value));
    hydrated=true; release();
  }};
}
const settleHydration=async()=>{for(let i=0;i<12;i++)await Promise.resolve();};
function topicBody() {
  const body={clientWidth:100,clientHeight:100,scrollWidth:800,scrollHeight:1000,isConnected:true,
    scrollTop:0,scrollLeft:0,parentNode:{hasAttribute:()=>false}};
  body.closest=()=>body;
  return body;
}
test('held hydration restores panel and mockup zoom after a harmless default snapshot',async()=>{
  const prefix='s:wt%3A%2Fproject:', held=heldStore({[prefix+'p:t:deep']:{x:12,y:222},[prefix+'z:mock']:{x:0,y:0,zoom:1.25,zoomRaw:1.253}});
  const c=runtime(held.store),body=topicBody(),sync=[];
  const wrap={querySelector:()=>({getAttribute:()=> 'mock'})};
  c.doc.querySelectorAll=()=>[wrap]; c.syncWrapAndChrome=(_,z)=>sync.push(z);
  c.topics.deep={el:{'gal-pbody':body}};
  c.viewMount();c.viewRestoreBody(body,'t:deep');c.viewSnapshot();
  assert.equal(held.local.size,0,'default snapshots must not populate the store local-precedence set');
  held.release();await settleHydration();
  assert.equal(body.scrollTop,222);assert.equal(body.scrollLeft,12);
  assert.equal(c.zoomByKey.get('mock'),1.25);assert.equal(c.wheelRawByKey.get('mock'),1.253);
  assert.deepEqual(sync,[1.25],'late zoom updates mounted chrome/stage');
  c.viewCancel(body);body.scrollTop=body.scrollLeft=0;c.viewSnapshot();
  assert.equal(held.store.has(prefix+'p:t:deep'),false,'explicit reset from non-default deletes');
});
test('held panel hydration rejects user input, local capture, detached, replaced and remounted targets',async()=>{
  const prefix='s:wt%3A%2Fproject:';
  for(const change of ['input','early-input','local','detached','target','mount','teardown']) {
    const held=heldStore({[prefix+'p:t:deep']:{x:0,y:222}}),c=runtime(held.store),body=topicBody();
    c.topics.deep={el:{'gal-pbody':body}};c.viewMount();
    if(change==='early-input')c.viewCancel(body);
    c.viewRestoreBody(body,'t:deep');
    if(change==='input')c.viewCancel(body);
    if(change==='local'){body.scrollTop=31;c.viewSnapshot();body.scrollTop=0;}
    if(change==='detached')body.isConnected=false;
    if(change==='target')c.viewRestoreBody(body,'t:other');
    if(change==='mount')c.viewMount();
    if(change==='teardown')c.viewSave(true);
    held.release();await settleHydration();assert.equal(body.scrollTop,0,change);
    if(change==='input')assert.equal(held.local.size,0,'cancelling an unapplied restore at default never deletes its saved entry');
  }
});
test('held mockup hydration respects local zoom input including a reset to default and a new mount',async()=>{
  const prefix='s:wt%3A%2Fproject:';
  for(const change of ['zoom','reset','raw','mount','teardown']) {
    const held=heldStore({[prefix+'z:mock']:{x:0,y:0,zoom:1.5,zoomRaw:1.503}}),c=runtime(held.store);
    c.viewMount();
    if(change==='zoom')c.setMockupZoom('mock',1.25);
    if(change==='reset')c.setMockupZoom('mock',1);
    if(change==='raw')c.wheelMockupZoom('mock',-2,0);
    if(change==='mount'){c.opt={key:'ws.dashboard.cards.other'};c.viewMount();}
    if(change==='teardown')c.viewSave(true);
    const zoom=c.getMockupZoom('mock'),raw=c.wheelRawByKey.get('mock');
    held.release();await settleHydration();
    assert.equal(c.getMockupZoom('mock'),zoom,change);assert.equal(c.wheelRawByKey.get('mock'),raw,change);
  }
});
