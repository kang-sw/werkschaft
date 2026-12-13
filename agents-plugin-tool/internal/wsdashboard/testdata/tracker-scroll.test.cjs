'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs'), vm = require('node:vm'), path = require('node:path');
const root = path.resolve(__dirname, '..');
function fn(file, name) {
  const s = fs.readFileSync(path.join(root, 'assets', file), 'utf8');
  const a = s.indexOf('  function ' + name + '(');
  assert(a >= 0, name);
  const b = s.indexOf('\n  }', a);
  return s.slice(a, b + 5);
}
const scheduler = fs.readFileSync(path.resolve(root, '../wswhiteboard/assets/layout-phase.js'), 'utf8');
function harness(negativeControl = false) {
  const frames = new Map(), log = [], errors = [], thrown = []; let id = 0;
  class Element { getBoundingClientRect() { return {left:0, top:0, width:1, height:1}; } }
  const c = { console:{error:(...args)=>errors.push(args)}, setTimeout:negativeControl ? f=>{thrown.push(f);} : setTimeout, clearTimeout, performance, Element,
    wsLayoutPhaseAssert:'throw', ui: {}, MP: null, MN: null, HV: null, tipFor: null,
    trackerScrollTargets: new Set(), lastTkhw: '', lastTktop: '', innerWidth: 800, innerHeight: 600 };
  c.window = c;
  c.requestAnimationFrame = f => { frames.set(++id, f); return id; };
  c.cancelAnimationFrame = i => frames.delete(i);
  vm.createContext(c); vm.runInContext(scheduler, c);
  const read = () => { assert.equal(c.wsLayoutScheduler.phase(), 'read'); log.push('read'); };
  const write = () => { assert.equal(c.wsLayoutScheduler.phase(), 'write'); log.push('write'); };
  const style = new Proxy({ getPropertyValue: () => '0', setProperty: write }, {set(o,k,v) { write(); o[k]=v; return true; }});
  const preview = { style, get offsetHeight() { read(); return 100; } };
  const row = { style, querySelector() { read(); return preview; }, getBoundingClientRect() { read(); return {left:10,right:410,top:200,bottom:230}; } };
  const clip = {getBoundingClientRect() { read(); return {top:30,bottom:500}; }};
  c.document = {hidden:false, body:{}, querySelectorAll() { read(); return [row]; }, documentElement:{style} };
  c.$ = key => key === 'tkclip' ? clip : {style};
  c.openerMoved = () => { read(); return !!c.moved; };
  c.closeMenu = () => { write(); c.MN = null; };
  c.insHide = () => { if (c.HV) { write(); c.HV = null; } };
  c.hideTip = () => { write(); c.tipFor = null; };
  c.mentionScroll = () => { read(); };
  for (const [file,names] of [['tracker-mount.js',['trackerScroll','trackerScrollRead']],['tracker-search.js',['placeMoreOnScroll','placeShownMore']]]) {
    vm.runInContext(names.map(n=>fn(file,n)).join('\n'),c);
  }
  function flush() { const batch=[...frames.values()]; frames.clear(); batch.forEach(f=>f(0)); }
  return {c,frames,log,flush,preview,errors,thrown};
}
test('tracker harness enables scheduler assertions before installation', () => {
  const h=harness(true);
  h.c.wsWritePhase(()=>new h.c.Element().getBoundingClientRect()); h.flush();
  assert.equal(h.c.wsLayoutScheduler.violations.length,1);
  assert.equal(h.c.wsLayoutScheduler.violations[0].kind,'geometry');
  assert.equal(h.errors.length,1); assert.equal(h.thrown.length,1);
  assert.throws(h.thrown[0],/Layout phase violation/);
});
test('closed scroll does no queries, geometry, writes or frames', () => {
  const h=harness(); for(let i=0;i<100;i++) h.c.trackerScroll({target:{}});
  assert.equal(h.frames.size,0); assert.deepEqual(h.log,[]);
});
test('closed drawer still cleans up a lingering tooltip and insertion hover', () => {
  const h=harness(); h.c.tipFor={}; h.c.HV={};
  h.c.trackerScroll({target:{}}); assert.deepEqual(h.log,[]); h.flush();
  assert.equal(h.c.tipFor,null); assert.equal(h.c.HV,null);
  assert(!h.log.includes('read')); assert.equal(h.c.wsLayoutScheduler.violations.length,0);
});
test('open scroll coalesces reads then writes, preserving preview placement', () => {
  const h=harness(); h.c.ui.open='A';
  for(let i=0;i<100;i++) h.c.trackerScroll({target:{}});
  assert.deepEqual(h.log,[]); assert.equal(h.frames.size,1); h.flush();
  assert.deepEqual([h.preview.style.left,h.preview.style.width,h.preview.style.top],['38px','366px','227px']);
  assert.equal(h.log.filter(x=>x==='read').length,5);
  assert(h.log.lastIndexOf('read') < h.log.indexOf('write'));
  assert.equal(h.c.wsLayoutScheduler.violations.length,0);
});
test('menu closes only for an outside scroll that moves its opener', () => {
  const h=harness(), inside={nodeType:1}, outside={nodeType:1};
  h.c.$=()=>({contains:t=>t===inside}); h.c.MN={kind:'item'};
  h.c.trackerScroll({target:outside}); h.flush(); assert(h.c.MN);
  h.c.moved=true; h.c.trackerScroll({target:inside}); h.flush(); assert(h.c.MN);
  h.c.trackerScroll({target:inside}); h.c.trackerScroll({target:outside}); h.flush(); assert.equal(h.c.MN,null);
});
test('owner cancellation prevents queued scroll work after page teardown', () => {
  const h=harness(); h.c.ui.open='A'; h.c.trackerScroll({target:{}});
  h.c.wsLayoutScheduler.cancelOwner('tracker'); h.flush(); assert.deepEqual(h.log,[]);
});
module.exports={fn};

test('hidden tracker skips placement reads but retains scroll cleanup', () => {
  const h=harness(); h.c.document.hidden=true; h.c.ui.open='A'; h.c.MN={kind:'item'}; h.c.HV={};
  h.c.trackerScroll({target:{}}); h.flush();
  assert(!h.log.includes('read')); assert.equal(h.c.HV,null); assert(h.c.MN);
});
test('mention scroll translates the measured caret without inserting probes', () => {
  const h=harness(),{c}=h;
  const box={value:'@ab',selectionStart:3,selectionEnd:3,scrollLeft:4,scrollTop:10,
    getBoundingClientRect(){assert.equal(c.wsLayoutScheduler.phase(),'read');return {left:100,top:200};}};
  const pop={style:{},offsetWidth:80,offsetHeight:30};
  c.MP={box:'box',start:0,ch:'@',q:'ab',anchor:{x:20,y:40,height:18}};
  c.$=id=>id==='box'?box:pop; c.document.activeElement=box;
  vm.runInContext(fn('tracker-forms.js','mentionToken')+fn('tracker-forms.js','mentionScroll'),c);
  c.trackerScroll({target:box});h.flush();
  assert.deepEqual(pop.style,{left:'112px',top:'196px'});
  assert.equal(c.wsLayoutScheduler.violations.length,0);
});
test('hidden-time wiki frame placement waits for visibility and applies its snapshot', () => {
  const h=harness(),{c}=h;
  const layer={hidden:false,style:{}},parent={parentElement:c.document.body,
    getBoundingClientRect(){assert.equal(c.wsLayoutScheduler.phase(),'read');return {left:20,top:30,right:260,bottom:180};}};
  const slot={parentElement:parent,getBoundingClientRect(){assert.equal(c.wsLayoutScheduler.phase(),'read');return {left:10,top:20,right:310,bottom:220,width:300,height:200};}};
  c.WKF={slot};c.ui.open='A';c.$=()=>layer;
  c.getComputedStyle=()=>({overflowX:'hidden',overflowY:'hidden'});
  const wiki=fs.readFileSync(path.join(root,'assets/tracker-wiki.js'),'utf8');
  const clips=wiki.match(/  function wkClips[^\n]+/)[0];
  vm.runInContext(clips+fn('tracker-wiki.js','wkFramePlace')+fn('tracker-wiki.js','wkFrameRead'),c);
  c.document.hidden=true;c.wkFramePlace();assert.deepEqual(layer.style,{});
  assert.equal(h.frames.size,1,'hidden-time placement remains queued');
  c.document.hidden=false;h.flush();
  assert.deepEqual(layer.style,{left:'10px',top:'20px',width:'300px',height:'200px',clipPath:'inset(10px 50px 40px 10px)'});
});
