const {test}=require('node:test');
const assert=require('node:assert/strict');
const vm=require('node:vm');
const fs=require('node:fs');
const path=require('node:path');
const src=fs.readFileSync(path.join(__dirname,'../assets/dashboard-board-anchor.js'),'utf8');
function setup(){
 const data=new Map(), raf=[];
 const col={isConnected:true,clientHeight:600}, card={};
 const c=vm.createContext({window:{sessionStorage:{getItem:k=>data.get(k),setItem:(k,v)=>data.set(k,v)}},location:{hash:''},Date,Number,JSON,
 anchorStoreKey:()=>c.page, $:()=>col,BoardViewport:{storeKey(){},generation:()=>1},anchorNode:()=>card,anchorSelect(){},anchorUserScroll:0,AF:'function',requestAnimationFrame:f=>raf.push(f),boardReadingResolve:()=>null,BoardScroll:{restoreReading:(n,offset)=>c.landed=offset}});
 vm.runInContext(src.slice(src.indexOf('var BOARD_READING_STORE'),src.indexOf('const aCls')),c);
 c.page='/a';return {c,data,raf,col};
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
 const source=fs.readFileSync(path.join(__dirname,'../assets/dashboard-board-gesture.js'),'utf8');
 const method=source.slice(source.indexOf('  restoreReading(n, offset) {'),source.indexOf('  jump: jumpTo'));
 let top=100,nodeY=280,landed;
 const col={scrollTop:top,getBoundingClientRect:()=>({})};
 const api=vm.runInNewContext('({'+method+'})',{col,isNum:Number.isFinite,anchorBand:()=>({top:40,bot:640}),vpTop:()=>nodeY,land:(n,t)=>{landed=t;return true;}});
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
