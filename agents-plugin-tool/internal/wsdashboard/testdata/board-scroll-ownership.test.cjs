'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const { readAssetSource: asset } = require('./asset-source.cjs');
const { world } = require('./board-scroll-stability.test.cjs');
function fn(source, name) {
  const found = source.match(new RegExp('^  function ' + name + '\\([^\\n]*\\{[\\s\\S]*?^  \\}', 'm'));
  assert.ok(found, name); return found[0];
}
const src = (p, n) => asset(p, n);
const dashboard = n => src('wsdashboard', n);
const view = src('wswhiteboard', 'stream-view.js');
const prelude = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/view_kit_test.go'), 'utf8').match(/const viewKitPrelude = `([\s\S]*?)\n`/)[1];
function bridge() {
  const c = vm.createContext({ assert, console });
  vm.runInContext(prelude + view + `
    var k=viewKit(win);
    var window=win, doc=document, location={pathname:'/s/test',search:''};
    var requestAnimationFrame=win.requestAnimationFrame, cancelAnimationFrame=clearTimeout;
    Date.now=function(){return now;};
    El.prototype.scrollTo=function(o){this.scrollTop=o.top;};
    El.prototype.scrollIntoView=function(){throw Error('ancestor-moving navigation');};
    var cancelled=0;
    function anchorCancelNavigation(){cancelled++;}
  `, c);
  return c;
}

test('viewKit adoption retires old keep/jump/off handles without releasing native-anchor exclusion', () => {
  const c = bridge();
  vm.runInContext(`
    var a=topic(board,'a',bcol,100), old=k.owner(bcol), stale=k.keep(a,{offset:100});
    k.jump(a,{behavior:'smooth'});
  `, c);
  vm.runInContext(['dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-gesture.js'].map(dashboard).join(''), c);
  vm.runInContext(`
    var b=window.WsBoardScroll;
    b.bind(bcol); b.measure(bcol.scrollTop,3500);
    assert.equal(bcol.wbScrollOwner,true);
    assert.equal(bcol.style.overflowAnchor,'none');
    assert.equal(bcol.wbViewOwner,undefined);
    assert.equal(k.owner(bcol),b);
    assert.equal((winOn.keydown||[]).length,1);
    assert.equal((bcol.on.wheel||[]).length,1);
    var count=writes; stale.apply(); old.off();
    assert.equal(writes,count);
    advance(32);
    count=writes; advance(2500); stale.apply();
    assert.equal(writes,count,'old follow/cap work was retired');
    b.bind(bcol); assert.equal((bcol.on.wheel||[]).length,1);
    assert.equal(bcol.wbScrollOwner,true); assert.equal(bcol.style.overflowAnchor,'none');
    var h=k.keep(a,{offset:100}); assert.ok(k.keeping(bcol)); h.end(); h.apply(); assert.equal(k.keeping(bcol),null);
  `, c);
});

test('shared outer history uses the funnel; inner history navigation moves only its resolved scroller', () => {
  const c = bridge(); vm.runInContext(['dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-gesture.js'].map(dashboard).join(''), c);
  vm.runInContext(`
    var b=window.WsBoardScroll; b.bind(bcol); b.measure(0,3500);
    var a=topic(board,'a',bcol,100), h=k.keep(a,{offset:100});
    a.y+=50; h.apply(); assert.equal(b.last,'history'); assert.equal(bcol.scrollTop,50);
    k.place(a,{offset:0}); assert.equal(b.last,'jump');
    var inner=board.add(new El('inner')); inner.oy='auto'; inner.clientHeight=100; inner.scrollHeight=1000;
    var item=topic(inner,'item',inner,500), before=bcol.scrollTop;
    k.jump(item,{behavior:'instant',block:'start'}); advance(300);
    assert.equal(inner.scrollTop,500); assert.equal(bcol.scrollTop,before);
    var keep=k.keep(item,{offset:0}); item.y+=20; keep.apply();
    assert.equal(inner.scrollTop,520); assert.equal(bcol.scrollTop,before);
    var stale=k.keep(a,{offset:0}); b.dispose(); b.bind(bcol); b.measure(bcol.scrollTop,3500);
    before=writes; stale.apply(); assert.equal(writes,before);
  `, c);
});

test('cold boot and warm swap bind before the first real history init keep', () => {
  const w = world(15), c = w.ctx;
  vm.runInContext(dashboard('dashboard-layout-phase.js'), c);
  vm.runInContext(view, c);
  c.document = c.doc;
  c.doc.scrollingElement = c.doc.documentElement;
  c.doc.querySelectorAll = () => [];
  c.doc.getElementById = c.$;
  c.kit = c.viewKit(c);
  const history = { isConnected: true, parentElement: w.board, querySelector: sel => sel.includes('history-gap') ? null : ({ getBoundingClientRect: () => ({ height: 100 }) }), addEventListener() {} };
  let calls = 0;
  const keep = c.kit.keep;
  c.kit.keep = (node, opt) => {
    calls++;
    assert.ok(c.WsBoardScroll.owns(w.bcol), 'bound before history');
    assert.equal(c.kit.owner(w.bcol), c.WsBoardScroll);
    return keep(node, { ...opt, scroller: w.bcol });
  };
  Object.assign(c, {
    histories: () => [history], gaps: () => [], syncGapAttrs() {}, panelState: null, initialOps: null, fill() {}, progressBatch() {}, arm() {},
    cardBoard: null, swapStep: (_op, f) => f(), bootingPanes: false, live: false, worktree: false, gmenu: null,
    restoreOpen() {}, q: () => [], postDoc() {}, bindCapsuleNotes() {}, boardBoxes: () => [], mountFramesPaced() {}, mountBoardOverview() {},
    boardRestoreReload() {}, applySent() {}, startDraftRecovery() {}, tlCount() {}, apScan() {}, hostedPage: false, handedPage: false,
    syncBadge() {}, fmtTimes() {}, mermaid() {}, ConvoScroll: { pinPhased() {} }, pinConvo() {}, restoreSessionView() {}, nearTop() {},
    mode: 'live', location: { hash: '', pathname: '/s/test', search: '' }, swapBoot: true,
  });
  vm.runInContext(fn(src('wswhiteboard', 'stream-navigation.js'), 'init'), c);
  c.wbForm = () => c.init(c.doc);
  vm.runInContext(fn(dashboard('dashboard-lifecycle.js'), 'bootSession'), c);
  c.WsBoardScroll.dispose();
  for (const warm of [false, true]) {
    if (warm) { c.WsBoardScroll.dispose(); history._wbHistoryBound = false; }
    c.bootSession(); c.wsLayoutFlush();
    assert.equal(w.bcol.listeners.get('wheel').length, 1);
    assert.equal(w.bcol.wbScrollOwner, true); assert.equal(w.bcol.style.overflowAnchor, 'none');
  }
  assert.equal(calls, 4);
});

test('free-canvas writer families all attribute their outer writes to BoardScroll', () => {
  const w = world(20), { ctx: c, bcol, nodes } = w;
  // Methods call their private writer; the public last reason is also asserted.
  c.WsBoardAnchor.select(nodes[6], { smooth: false }); assert.equal(c.BoardScroll.last, 'jump');
  c.freeReleasePin(); c.freeShiftScroll(bcol, 10); assert.equal(c.BoardScroll.last, 'runway-shift');
  c.WsBoardAnchor.select(nodes[6], { smooth: false }); w.flushRaf();
  const p = c.freePin;
  c.freeOffset = () => p.offset + 15;
  c.freePinSync(); assert.equal(c.BoardScroll.last, 'geometry');
  c.freePinLayout(); w.flushRaf(); assert.equal(c.BoardScroll.last, 'geometry');
  p.recheck = () => bcol.scrollTop + 10;
  c.freeStartPinWindow(true); assert.equal(c.BoardScroll.last, 'landing-recheck');
  assert.ok(bcol.scrollWrites.length > 0);
});

test('toolbar, sheet ancestor and non-free anchor aliases use the outer funnel',()=>{
  const c=bridge(); vm.runInContext(['dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-gesture.js'].map(dashboard).join(''), c);
  vm.runInContext(`
    var b=window.WsBoardScroll; b.bind(bcol); b.measure(0,3500);
    var a=topic(board,'a',bcol,100);
    window.WsBoardAnchor={settle(){},free(){return true;},windowInfo(){return {posOf(){return 300;},heightOf(){return 500;}};}};
    var doc=document;
  `+fn(dashboard('cards-toolbar.js'),'restoreFreeNode')+`
    restoreFreeNode(a,50); assert.equal(b.last,'geometry'); assert.equal(bcol.scrollTop,250);
    var shrinkNode=function(){},sheetBtn=function(){return null;};
  `+fn(dashboard('cards-sheet.js'),'shrink')+`
    var inner=board.add(new El('inner'));
    shrink({el:a,topic:false,scroll:[[bcol,400],[inner,90]]});
    assert.equal(bcol.scrollTop,400); assert.equal(inner.scrollTop,90); assert.equal(b.last,'geometry');
    var anchorPhased=false,anchorProg=null;
    function anchorScroller(){return bcol;} function anchorLandingTop(){return 0;} function anchorId(n){return n.id;}
  `+fn(dashboard('dashboard-board-anchor.js'),'anchorAlign')+`
    anchorProg={key:a.id};
    assert.equal(anchorAlign(bcol,a,false,true),true); assert.equal(b.last,'jump');
    assert.ok(anchorProg,'alignment retains its current navigation handle');
    b.jump(0); assert.equal(anchorProg,null,'generic replacement retires the old alignment');
  `,c);
});
test('host and iframe find resolve inner panes without moving the outer owner; document origin is zero',()=>{
  const c=bridge(); vm.runInContext(['dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-gesture.js'].map(dashboard).join(''), c);
  vm.runInContext(`
    var b=window.WsBoardScroll; b.bind(bcol); b.measure(0,3500);
    var inner=board.add(new El('inner')); inner.oy='auto'; inner.clientHeight=100; inner.scrollHeight=1500;
    var a=topic(inner,'a',inner,500), current={kind:'host',el:a};
    var state={hostMarks:[],frames:[],index:0}, hitMarks=function(){return [];},itemAt=function(){return current;};
    var postToFrame=function(){},getComputedStyle=win.getComputedStyle;
  `+['findScroller','focusCurrent','scrollFrameMatch'].map(n=>fn(src('wswhiteboard','card-find.js'),n)).join('')+`
    focusCurrent(true); assert.ok(inner.scrollTop>0); assert.equal(bcol.scrollTop,0);
    scrollFrameMatch(a,20,10); assert.equal(bcol.scrollTop,0);
    current.el=topic(board,'outer',bcol,600); focusCurrent(true); assert.equal(b.last,'jump');
    document.scrollingElement=document.documentElement; document.documentElement.scrollTop=1000;
    document.documentElement.clientHeight=600; document.documentElement.getBoundingClientRect=function(){return {top:-1000};};
    var outside=new El('outside'); outside.parentElement=document.body; outside.getBoundingClientRect=function(){return {top:400,height:20};};
    current.el=outside; focusCurrent(true); assert.equal(document.documentElement.scrollTop,1110);
  `,c);
});
test('history pin facade uses the controller, cancellation and stale pin ends preserve a newer target',()=>{
  const c=bridge(); vm.runInContext(['dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-gesture.js'].map(dashboard).join(''), c);
  vm.runInContext(`
    var b=window.WsBoardScroll; b.bind(bcol); b.measure(0,3500);
    var a=topic(board,'a',bcol,100), p=k.pin(a);
    a.y+=20; p.apply(); assert.equal(bcol.scrollTop,20); assert.equal(b.last,'geometry');
    var next=k.pin(a); p.end(); a.y+=10; next.apply(); assert.equal(bcol.scrollTop,30);
    bcol.on.wheel[0]({type:'wheel',target:bcol,deltaY:10}); a.y+=10; next.apply();
    assert.equal(bcol.scrollTop,30);
    var stale=k.pin(a); b.dispose(); stale.apply(); assert.equal(bcol.scrollTop,30);
  `,c);
});
test('tail navigation and native smooth cancellation stay in the funnel',()=>{
  const w=world(12), c=w.ctx;
  c.WsBoardAnchor.select(w.nodes[11],{smooth:false}); c.anchorStep(1);
  assert.equal(c.BoardScroll.last,'jump');
  c.BoardScroll.jump(0,{pin:false}); c.BoardScroll.jump(100,{behavior:'smooth',max:1000});
  w.fire('wheel',{deltaY:20}); w.flushRaf();
  assert.equal(c.BoardScroll.last,'cancel');
});

test('non-free title navigation and frame fallback instrument the actual outer setter',()=>{
  const c=bridge(); vm.runInContext(['dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-gesture.js'].map(dashboard).join(''), c);
  vm.runInContext(`
    var b=window.WsBoardScroll; b.bind(bcol); b.measure(0,3500);
    var a=topic(board,'a',bcol,100), head={classList:{contains(){return false;}},closest(){return a;}};
    a.closest=function(){return null;}; a.getAttribute=function(){return null;};
    board.querySelector=function(){return null;}; bcol.hasAttribute=function(){return false;};
    var titlePress=null,dragged=false,dg=null,overviewOn=false,maxed=null,galEl=null;
    var titleInteractive=function(){return false;},reducedMotion=function(){return true;};
    var scroller=function(){return bcol;},railInsetPx=function(){return 0;},getComputedStyle=win.getComputedStyle;
    document.getElementById=function(id){return id==='bcol'?bcol:id==='p33'?a:null;};
    var titleTarget={closest(){return head;}};
  `+fn(dashboard('cards-mount.js'),'titleClick')+`
    var before=writes;
    assert.equal(titleClick({target:titleTarget}),true);
    assert.equal(b.last,'jump'); assert.equal(writes,before+1);
    var doc=document,grid=null,tkApi=null;
    doc.body.classList={contains(){return false;}};
    function $(id){return doc.getElementById(id);}
    function inBoard(){return true;}
    a.id='p33'; a.closest=function(){return null;}; a.parentNode=null;
    a.getBoundingClientRect=function(){return {top:250,height:50};};
  `+fn(dashboard('dashboard-frames.js'),'boardJump')+`
    before=writes; boardJump('p33');
    assert.equal(b.last,'jump'); assert.equal(writes,before+1);
  `,c);
});

test('non-free pin observes siblings and the reference parent so growth above it compensates',()=>{
  const c=bridge(); vm.runInContext(['dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-gesture.js'].map(dashboard).join(''), c);
  vm.runInContext(`
    var observed=[], notify=null;
    var ResizeObserver=function(fn){notify=fn;this.observe=function(n){observed.push(n);};this.disconnect=function(){};};
    var b=window.WsBoardScroll; b.bind(bcol); b.measure(0,3500);
    var above=bcol.add(new El('above')), a=topic(board,'a',bcol,100), p=k.pin(a);
    assert.ok(observed.includes(above)); assert.ok(observed.includes(board)); assert.ok(observed.includes(a));
    bcol.scrollHeight+=800; a.y+=600; notify();
    assert.equal(bcol.scrollTop,600); assert.equal(b.last,'geometry');
    p.end();
  `,c);
});
