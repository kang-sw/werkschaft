const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const asset = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8').replace(/\r\n/g, '\n');
function runtime() {
  const shell = asset('shell.js'), start = shell.indexOf('  var memos = {}'), end = shell.indexOf('\n  }\n', shell.indexOf('  function memo(')) + 5;
  const ctx = vm.createContext({opt:{key:'ws.dashboard.cards.wt:/project'}, cards:[], topics:{}, zoomByKey:new Map(), wheelRawByKey:new Map(),
    child:(sec, key) => sec[key], getMockupZoom:key => ctx.zoomByKey.get(key) || 1, normZoom:Number});
  vm.runInContext(shell.slice(start, end) + '\nfunction galleryShellMemo(n,e,s) { return memo(n,e,s); }\n' + asset('cards-view-state.js'),ctx);
  return ctx;
}
test('real shell LRU retains 300 JSON entries and evicts sessions in touch order', () => {
  const c = runtime(), m = c.memo('ws.gallery.view',64,0);
  for(let i=0;i<64;i++) m.table('s'+i).set('c:1','{"scrollTop":5}');
  const oldest = m.get('s0'); m.table('s64');
  assert.equal(m.size(),64); assert.equal(m.get('s1'),undefined); assert.equal(m.get('s0'),oldest);
  const table=m.table('s64');
  for(let i=0;i<300;i++) c.viewWrite(table,'c:'+i,{scrollTop:i+1,zoom:1});
  assert.equal(table.size,300); assert.equal(typeof table.get('c:299'),'string');
  assert.equal(JSON.parse(table.get('c:299')).scrollTop,300);
  c.viewWrite(table,'c:299',{scrollTop:0,scrollLeft:0,zoom:1,zoomRaw:1});
  assert.equal(table.has('c:299'),false);
  c.viewWrite(table,'z:raw',{zoom:1,zoomRaw:1.001}); assert.equal(table.has('z:raw'),true);
  c.viewWrite(table,'z:raw',{zoom:1,zoomRaw:1}); assert.equal(table.has('z:raw'),false);
  const global=c.viewTable(true); c.viewWrite(global,'c:global',{scrollTop:9});
  for(let i=0;i<65;i++) m.table('other'+i);
  assert.equal(c.viewRead(c.viewTable(true),'c:global').scrollTop,9);
});
test('snapshot carries pending/hidden entries forward and runs before teardown only once', () => {
  const c=runtime(), table=c.viewTable(false);
  c.viewWrite(table,'c:pending',{scrollTop:70});
  c.cards.push({id:'pending',k:{viewState:()=>null}}, {id:'defaults',k:{viewState:()=>({scrollTop:0,scrollLeft:0,zoom:1})}});
  c.topics.hidden={el:{'gal-pbody':{clientHeight:0,clientWidth:80,scrollTop:0}}};
  c.viewWrite(table,'p:t:hidden',{scrollTop:90});
  c.viewSnapshot(); c.cards[0].k.viewState=()=>({scrollTop:0}); c.viewSnapshot();
  assert.equal(c.viewRead(table,'c:pending').scrollTop,70); assert.equal(table.has('c:defaults'),false);
  assert.equal(c.viewRead(table,'p:t:hidden').scrollTop,90);
  c.viewMount(); c.viewSnapshot(); assert.equal(table.has('c:pending'),false);
});
test('mockup maps seed zoom and raw and reset defaults remove old entries', () => {
  const c=runtime(), table=c.viewTable(false);
  c.viewWrite(table,'z:mock',{zoom:1.17,zoomRaw:1.1735}); c.viewMount();
  assert.equal(c.zoomByKey.get('mock'),1.17); assert.equal(c.wheelRawByKey.get('mock'),1.1735);
  c.zoomByKey.delete('mock'); c.wheelRawByKey.delete('mock'); c.viewSnapshot();
  assert.equal(table.has('z:mock'),false);
});

test('preview scroll waits for a live body, consumes once, and an explicit line wins', async () => {
  const {makeDomEnv}=require('./html-preview-zoom-dom.cjs'), {win,doc}=makeDomEnv();
  const el=doc.body.appendChild(doc.createElement('section')), pane=win.WsPreview.createPane(el);
  const body=el.querySelector('.file-preview-body'); body.clientHeight=0;
  pane.open('reading.html',{scrollTop:123,zoom:1.25,answer:{kind:'frame',frame:'/frame'}});
  for(let i=0;i<12;i++) await Promise.resolve();
  assert.equal(pane.viewState(),null,'hidden pending state cannot overwrite a stored reading position');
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
  c.restoreInlineView(card); assert.equal(opens,0);assert.equal(c.explorerViewState(card),null);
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
  c.window={WsPreview:{viewState:()=>state}};
  c.globalMounts={global:{kind:'preview',handle:{unmount:()=>unmounts++},unavail:false,card:{}}};
  c.viewSave();assert.equal(c.viewRead(c.viewTable(true),'c:global').scrollTop,187);
  state=null;c.viewSave();assert.equal(c.viewRead(c.viewTable(true),'c:global').scrollTop,187);
  state={scrollTop:0,zoom:1};c.viewSave();assert.equal(c.viewTable(true).has('c:global'),false);
  assert.equal(unmounts,0);
});
