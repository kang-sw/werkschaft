const {test}=require('node:test');
const assert=require('node:assert/strict');
const vm=require('node:vm');
const fs=require('node:fs');
const path=require('node:path');
const {readAssetSource}=require('./asset-source.cjs');
const src=fs.readFileSync(path.join(__dirname,'../assets/dashboard-board-anchor.js'),'utf8');
function setup(){
 const data=new Map(), raf=[];
 const col={isConnected:true,clientHeight:600}, card={stub:false};
 const listeners=new Map(), observers=[];
 const eventTarget={addEventListener:(t,f)=>listeners.set(t,f),removeEventListener:t=>listeners.delete(t)};
 const c=vm.createContext({window:{...eventTarget,sessionStorage:{getItem:k=>data.get(k),setItem:(k,v)=>data.set(k,v)}},MutationObserver:class {constructor(f){this.f=f;observers.push(this);}observe(){}disconnect(){this.off=true;}},vpHas:(n,k)=>k==='data-wb-stub'&&n.stub,location:{hash:''},Date,Number,JSON,
 anchorStoreKey:()=>c.page, $:()=>col,BoardViewport:{storeKey(){},selectedKey:()=>'t:a',generation:()=>1},anchorNode:()=>card,anchorSelect(){},anchorUserScroll:0,AF:'function',requestAnimationFrame:f=>raf.push(f),boardReadingResolve:()=>null,BoardScroll:{restoreReading:(n,offset)=>c.landed=offset}});
 vm.runInContext(src.slice(src.indexOf('var BOARD_READING_STORE'),src.indexOf('const aCls')),c);
 c.page='/a';return {c,data,raf,col,card,listeners,observers};
}
const anchor={key:'t:a',chain:[{node:{},card:{},id:'e1',offset:22,rel:100},{card:true,offset:122,rel:0}]};
test('serialization strips DOM, LRU touches reads and writes and caps 50',()=>{
 const {c,data}=setup();c.boardReadingStore(anchor);
 assert.equal(JSON.parse(data.values().next().value)[0].anchor.chain[0].node,undefined);
 for(let i=0;i<49;i++){c.page='/'+i;c.boardReadingStore(anchor);}
 c.page='/a';assert.equal(c.boardReadingStore(null).key,'t:a');
 c.page='/new';c.boardReadingStore(anchor);
 const rows=JSON.parse(data.values().next().value);assert.equal(rows.length,50);assert.equal(rows.some(r=>r.page==='/0'),false);assert.equal(rows.some(r=>r.page==='/a'),true);
});
test('corrupt and quota blocked storage are optional; hidden saves preserve state',()=>{
 const {c,data,col}=setup();data.set('ws.dashboard.board-anchor.v1','bad');assert.equal(c.boardReadingStore(null),null);
 c.boardReadingStore(anchor);col.clientHeight=0;c.boardReadingSave();assert.equal(c.boardReadingStore(null).key,'t:a');
 c.window.sessionStorage.setItem=()=>{throw Error('QuotaExceededError');};assert.doesNotThrow(()=>c.boardReadingStore(anchor));
});
test('hash and user intent yield; unresolved chain uses card offset on repeat visits',()=>{
 const {c,raf}=setup();c.boardReadingStore(anchor);c.location.hash='#item-1';assert.equal(c.boardReadingRestore(),false);
 c.location.hash='';c.boardReadingRestore();c.anchorUserScroll++;raf.shift()();assert.equal(c.landed,undefined);
 c.boardReadingRestore();raf.shift()();assert.equal(c.landed,122);c.landed=undefined;c.boardReadingRestore();raf.shift()();assert.equal(c.landed,122);
});
test('node landing is the exact inverse after content above or below changes',()=>{
 const source=readAssetSource('wsdashboard','dashboard-board-gesture.js');
 const method=source.slice(source.indexOf('  restoreReading(n, offset) {'),source.indexOf('  jump: jumpTo'));
 let top=100,nodeY=280,landed;
 const col={scrollTop:top,getBoundingClientRect:()=>({})};
 const api=vm.runInNewContext('({'+method+'})',{col,isNum:Number.isFinite,boardReadingBand:()=>({top:40,bot:640}),vpTop:()=>nodeY,land:(n,t)=>{landed=t;return true;}});
 const offset=340-nodeY;
 for(const growth of [0,173,499]){nodeY=280+growth;api.restoreReading({},offset);assert.equal(nodeY-(landed-top),340-offset);}
});
test('resolver walks a missing or folded entry to its eligible ancestor',()=>{
 const a=src.indexOf('  function boardReadingResolve'),b=src.indexOf('\n  }',a)+4;
 const hidden={},parent={getAttribute:k=>k==='id'?'parent':null};
 const card={contains:n=>n===hidden||n===parent,querySelectorAll:()=>[hidden,parent]};
 hidden.getAttribute=()=> 'primary';
 const c=vm.createContext({anchorNode:()=>card,vpHas:()=>false,boardReadingEligible:n=>n!==hidden});
 vm.runInContext(src.slice(a,b),c);
 const found=c.boardReadingResolve({key:'t:a',chain:[{id:'primary',offset:20},{id:'parent',offset:30}]},{contains:()=>true});
 assert.equal(found.node,parent);assert.equal(found.entry.offset,30);
});
test('delayed stub fill retains identity and suppresses placeholder saves until materialized',()=>{
 const {c,raf,card,observers}=setup();c.boardReadingStore(anchor);card.stub=true;c.boardReadingRestore();raf.shift()();
 assert.equal(c.landed,undefined);assert.ok(c.boardReadingCancel);assert.equal(raf.length,0,'no polling while waiting');
 c.boardReadingSave();assert.equal(c.boardReadingStore(null).chain[0].id,'e1');
 card.stub=false;c.boardReadingResolve=()=>({node:{},entry:{offset:22}});observers[0].f();raf.shift()();
 assert.equal(c.landed,22);assert.equal(c.boardReadingCancel,null);assert.equal(observers[0].off,true);
});
for(const reason of ['wheel','hashchange','generation','selection']) test('pending hydration yields to '+reason,()=>{
 const {c,raf,card,listeners,observers}=setup();c.boardReadingStore(anchor);card.stub=true;c.boardReadingRestore();raf.shift()();
 if(reason==='generation') c.BoardViewport.generation=()=>2; else if(reason==='selection') c.BoardViewport.selectedKey=()=> 't:b'; else listeners.get(reason)();
 card.stub=false;observers[0].f();if(raf.length)raf.shift()();
 assert.equal(c.landed,undefined);assert.equal(c.boardReadingCancel,null);
});
test('boardReadingResolve and boardReadingDelta share one memoized probe across eligibility, clamp, and top reads',()=>{
 const start=src.indexOf('  function boardReadingProbe()'),end=src.indexOf('\n// Tab-local reading positions',start);
 assert.ok(start>=0&&end>start);
 const calls={style:{},rect:{},rects:{}};
 const bump=(m,k)=>{m[k]=(m[k]||0)+1;};
 const makeNode=(id,top,height,parent)=>({
  id,hidden:false,isConnected:true,parentElement:parent||null,tagName:'DIV',
  hasAttribute:()=>false,getAttribute:k=>k==='id'?id:null,
  getBoundingClientRect(){bump(calls.rect,id);return {top,bottom:top+height,height};},
  getClientRects(){bump(calls.rects,id);return [1];},
  contains(n){for(let p=n;p;p=p.parentElement)if(p===this)return true;return false;},
  querySelectorAll(){return [];},
 });
 const col=makeNode('bcol',0,600,null);
 const card=makeNode('card',100,400,col);
 const child1=makeNode('e1',160,80,card);
 const child2=makeNode('e2',240,80,card);
 col.contains=n=>n===card||n===child1||n===child2;
 const styleFn=n=>{bump(calls.style,n.id);return {display:'block',visibility:'visible',position:'static'};};
 const c=vm.createContext({
  Map,Math,Array,
  anchorNode:()=>card,anchorId:()=>'t:a',vpHas:()=>false,boardReadingAsk:()=>null,
  boardReadingBand:()=>({top:0,bot:600}),
  getComputedStyle:styleFn,
  window:{getComputedStyle:styleFn},
 });
 vm.runInContext(src.slice(start,end),c);
 c.boardReadingBand=()=>({top:0,bot:600});
 const a={key:'t:a',chain:[{node:child1,card:false,id:'e1',offset:40,rel:60},{node:child2,card:false,id:'e2',offset:20,rel:140},{node:card,card:true,offset:100,rel:0}]};
 // Fallback from hidden e1 to drawn e2 triggers boardReadingEligible (style+rects),
 // boardReadingClamp(a, found, pr) (rect.height), and pr.rect(found.node).top.
 child1.hidden=true;
 const delta=c.boardReadingDelta(a,col);
 assert.equal(Number.isFinite(delta),true);
 assert.equal(calls.rect.e2,1,'fallback node rect read once across clamp and delta top');
 assert.equal(calls.style.e2,1,'fallback node computed style read once across eligibility');
 assert.equal(calls.style.card,1,'ancestor card computed style read once across eligibility');
 assert.equal(calls.rects.e2,1,'fallback node getClientRects read once across eligibility');
});
test('boardReadingRestore hydrates virtual target then defers resolve to wsReadPhase and re-checks validity',()=>{
 const readJobs=[];
 let hydrated=0,resolved=0,cancelled=0;
 const {c,raf,card,listeners}=setup();
 card.virtual=true;
 c.vpHas=(n,k)=>(k==='data-wb-stub'&&n.stub)||(k==='data-wb-virtual'&&n.virtual);
 c.virtualHydrate=(n,opts)=>{assert.equal(opts.immediate,true);hydrated++;n.virtual=false;};
 c.wsReadPhase=fn=>{const job={cancel(){cancelled++;job.cancelled=true;}};readJobs.push(fn);return job;};
 c.boardReadingResolve=()=>{resolved++;return {node:card,entry:{offset:33}};};
 c.boardReadingStore(anchor);
 c.boardReadingRestore();
 raf.shift()();
 assert.equal(hydrated,1,'virtual target hydrates immediately');
 assert.equal(resolved,0,'resolve is deferred out of the write turn');
 assert.equal(c.landed,undefined);
 assert.equal(readJobs.length,1);
 readJobs.shift()();
 assert.equal(resolved,1);
 assert.equal(c.landed,33);
 assert.equal(c.boardReadingCancel,null);
 // Cancellation while wsReadPhase is pending cancels the job and prevents landing.
 card.virtual=true;c.landed=undefined;resolved=0;
 c.boardReadingRestore();
 raf.shift()();
 assert.equal(readJobs.length,1);
 listeners.get('wheel')();
 assert.equal(cancelled,1);
 readJobs.shift()();
 assert.equal(resolved,0);
 assert.equal(c.landed,undefined);
});
