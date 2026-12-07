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

test('own skipped contents and inactive pages carry prior offsets forward', () => {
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
  body.closest=()=>({hasAttribute:()=>false}); assert.equal(c.viewLive(body),false);
  delete body.closest; body.isConnected=false; assert.equal(c.viewLive(body),false);
});

test('pending scroll reveals only the selected page and restores exact inline style', () => {
  const c=runtime(); let value='',priority='',reveals=0,active=false,connected=true;
  const body={clientWidth:100,clientHeight:100,scrollTop:0,scrollLeft:0,
    get isConnected(){return connected;},closest:()=>({hasAttribute:()=>active}),checkVisibility:()=>true,
    firstElementChild:{checkVisibility:()=>value==='visible'},
    style:{getPropertyValue:()=>value,getPropertyPriority:()=>priority,
      setProperty:(k,v,p)=>{value=v;priority=p;reveals++;},removeProperty:()=>{value='';priority='';}}};
  assert.equal(c.viewApplyScroll(body,{scrollTop:321}),false); assert.equal(reveals,0);
  active=true; assert.equal(c.viewApplyScroll(body,{scrollTop:321}),true);
  assert.equal(body.scrollTop,321); assert.equal(value,''); assert.equal(priority,''); assert.equal(reveals,1);
  value='auto';priority='important'; assert.equal(c.viewApplyScroll(body,{scrollTop:42}),true);
  assert.equal(value,'auto'); assert.equal(priority,'important');
  connected=false; assert.equal(c.viewApplyScroll(body,{scrollTop:9}),false); assert.equal(body.scrollTop,42);
});

test('page navigation captures only outgoing leaves through owner lookups', () => {
  const c=runtime(),el={},body={clientWidth:100,clientHeight:100,scrollTop:222,scrollLeft:0};
  const card={id:'read',el,kind:'preview',k:{viewState:()=>({scrollTop:321,zoom:1.25})}};
  c.galCursor={scope:'session'};c.gal={pages:[{root:{}}]};c.G={leaves:()=>['c:read','t:deep']};
  c.paneEls={'c:read':{firstElementChild:el}};c.topics.deep={el:{'gal-pbody':body}};
  c.window={WsPreview:{holdView:(card,state)=>{card.pending=state;}}};
  c.viewRestoreCard(card);c.viewLeavePage(0);
  assert.equal(c.viewRead(c.viewTable(false),'c:read').scrollTop,321);
  assert.equal(card.pending.scrollTop,321); assert.equal(c.viewRead(c.viewTable(false),'p:t:deep').scrollTop,222);
  assert.equal(c.viewScrollPending.get(body).scrollTop,222);
});
