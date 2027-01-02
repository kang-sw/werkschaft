'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const { readAssetSource: asset } = require('./asset-source.cjs');
const { world } = require('./board-scroll-stability.test.cjs');
const { boardControllerSource } = require('./board-controller-source.cjs');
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
    var window=win, doc=document;
    var requestAnimationFrame=win.requestAnimationFrame, cancelAnimationFrame=clearTimeout;
    Date.now=function(){return now;};
    El.prototype.scrollTo=function(o){this.scrollTop=o.top;};
    El.prototype.scrollIntoView=function(){throw Error('ancestor-moving navigation');};
    var cancelled=0;
    function anchorCancelNavigation(){cancelled++;}
  `, c);
  return c;
}

test('watch defers skipped streams until visible and installs the nested owner in the write phase', () => {
  const c = bridge();
  vm.runInContext(require('./scheduler-source.cjs')(), c);
  vm.runInContext(`
    var inner=board.add(new El('inner')), item=topic(inner,'item',inner,60);
    inner.oy='auto'; inner.clientHeight=100; inner.scrollHeight=1000; inner.scrollTop=30;
    var skipped=true, probes=[], phases=[];
    item.checkVisibility=function(opt){
      probes.push([opt.visibilityProperty, opt.contentVisibilityAuto]);
      return !skipped || !opt.contentVisibilityAuto;
    };
    Object.defineProperty(document,'scrollingElement',{get:function(){
      phases.push(win.wsLayoutScheduler.phase()); return html;
    }});
    var first=k.watch(item), second=k.watch(item,{margin:'800px'});
    wsLayoutFlush();
    assert.deepEqual(probes,[[true,true]]);
    assert.equal(inner.wbViewOwner,undefined);
    assert.equal(bcol.wbViewOwner,undefined);
    assert.equal(k.rendered(item),true,'explicit navigation still sees skipped targets');
    ios[0].report(item,0);
    assert.equal(win.wsLayoutScheduler.pending().reads,0);
    skipped=false;
    ios[0].report(item,1); first.unwatch();
    assert.equal(inner.wbViewOwner,undefined);
    assert.equal(win.wsLayoutScheduler.pending().reads,1);
    wsLayoutFlush();
    assert.equal(inner.wbViewOwner.wrote,30);
    assert.equal(inner.style.overflowAnchor,'none');
    assert.equal(bcol.wbViewOwner,undefined);
    assert.deepEqual(phases,['read']);
    ios[1].report(item,1);
    assert.equal(win.wsLayoutScheduler.pending().reads,0,'ownership already installed');
    second.unwatch(); inner.connected=false; k.sweep();
    assert.equal(inner.wbViewOwner,undefined);
    assert.equal(winOn.keydown.length,0);
  `, c);
});

test('unwatch cancels deferred ownership before the visible report is measured', () => {
  const c = bridge();
  vm.runInContext(require('./scheduler-source.cjs')(), c);
  vm.runInContext(`
    var item=topic(plain,'item',html,90), shown=false;
    item.checkVisibility=function(){return shown;};
    var sub=k.watch(item);
    wsLayoutFlush();
    shown=true; ios[0].report(item,1);
    assert.equal(win.wsLayoutScheduler.pending().reads,1);
    sub.unwatch(); wsLayoutFlush();
    assert.equal(html.wbViewOwner,undefined);
    k.watch(item); wsLayoutFlush();
    assert.ok(html.wbViewOwner);
    assert.equal(winOn.scroll.length,1);
  `, c);
});

test('viewKit adoption retires old keep/jump/off handles without releasing native-anchor exclusion', () => {
  const c = bridge();
  vm.runInContext(`
    var a=topic(board,'a',bcol,100), old=k.owner(bcol), stale=k.keep(a,{offset:100});
    k.jump(a,{behavior:'smooth'});
  `, c);
  vm.runInContext(boardControllerSource(), c);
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
  const c = bridge(); vm.runInContext(boardControllerSource(), c);
  vm.runInContext(`
    var b=window.WsBoardScroll; b.bind(bcol); b.measure(0,3500);
    // A board keep is an update batch: it holds no place of its own and writes nothing off the free canvas.
    var a=topic(board,'a',bcol,100), h=k.keep(a,{offset:100}), w0=writes;
    assert.ok(k.keeping(bcol)); a.y+=50; h.apply(); assert.equal(k.keeping(bcol),null); assert.equal(writes,w0); assert.equal(bcol.scrollTop,0);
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
  vm.runInContext(dashboard('../../wswhiteboard/assets/layout-phase.js'), c);
  vm.runInContext(view, c);
  c.document = c.doc;
  c.doc.scrollingElement = c.doc.documentElement;
  c.doc.querySelectorAll = () => [];
  c.doc.getElementById = c.$;
  c.kit = c.viewKit(c);
  const history = { isConnected: true, parentElement: w.board, querySelector: sel => sel.includes('history-gap') ? null : ({ getBoundingClientRect: () => ({ height: 100 }) }), querySelectorAll: () => [], addEventListener() {} };
  let calls = 0;
  const keep = c.kit.keep;
  c.kit.keep = (node, opt) => {
    calls++;
    assert.ok(c.WsBoardScroll.owns(w.bcol), 'bound before history');
    assert.equal(c.kit.owner(w.bcol), c.WsBoardScroll);
    return keep(node, { ...opt, scroller: w.bcol });
  };
  Object.assign(c, {
    histories: () => [history], gaps: () => [], syncGapAttrs() {}, trackRolling() {}, restoreUnfolded() {}, pagePaused() { return false; }, rollingSweep() {}, panelState: null, initialOps: null, topicVisible() { return true; }, resume() {}, fillLater() {}, fill() {}, progressBatch() {}, arm() {},
    cardBoard: null, swapStep: (_op, f) => f(), bootingPanes: false, live: false, worktree: false, gmenu: null,
    restoreOpen() {}, q: () => [], postDoc() {}, bindCapsuleNotes() {}, boardBoxes: () => [], mountFramesPaced() {}, mountBoardOverview() {},
    boardRestoreReload() {}, applySent() {}, startDraftRecovery() {}, tlCount() {}, apScan() {}, hostedPage: false, handedPage: false,
    syncBadge() {}, fmtTimes() {}, mermaid() {}, math() {}, ConvoScroll: { pinPhased() {} }, pinConvo() {}, restoreSessionView() {}, nearTop() {},
    mode: 'live', location: { hash: '', pathname: '/s/x/', search: '' }, swapBoot: true,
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
  // snapshot.scroller resolves ownership without a throwaway keep handle.
  assert.equal(calls, 2);
});

test('free-canvas writer families all attribute their outer writes to BoardScroll', () => {
  const w = world(20), { ctx: c, bcol, nodes } = w;
  c.WsBoardAnchor.select(nodes[6], { smooth: false }); assert.equal(c.BoardScroll.last, 'jump');
  w.fireCardResize(nodes[4], nodes[4].offsetHeight + 40); w.flushRaf();
  assert.equal(c.BoardScroll.last, 'geometry');
  // A keep batch's correction is the center anchor's geometry write.
  const h = c.BoardScroll.keep(nodes[6]), top = bcol.scrollTop;
  nodes[3].offsetHeight += 30; c.BoardViewport.recordCardSizes([{ target: nodes[3], borderBoxSize: [{ blockSize: nodes[3].offsetHeight }] }], c.BoardViewport.generation());
  h.apply(); assert.equal(c.BoardScroll.last, 'geometry'); assert.equal(bcol.scrollTop, top + 30);
  const saved = bcol.scrollTop; bcol.scrollTop = 0;
  c.WsBoardAnchor.restore(); assert.equal(c.BoardScroll.last, 'restore');
  assert.equal(bcol.scrollTop, saved);
  assert.ok(bcol.scrollWrites.length > 0);
});

test('toolbar, sheet ancestor and non-free anchor aliases use the outer funnel',()=>{
  const c=bridge(); vm.runInContext(boardControllerSource(),c);
  vm.runInContext(`
    var b=window.WsBoardScroll; b.bind(bcol); b.measure(0,3500);
    var a=topic(board,'a',bcol,100);
    var doc=document;
  `+fn(dashboard('cards-toolbar.js'),'restoreFreeNode')+`
    // Outside a board region the card's live top (100 below the column) is the
    // only geometry: it lands 50 below the column top.
    restoreFreeNode(a,50); assert.equal(b.last,'geometry'); assert.equal(bcol.scrollTop,50);
    var shrinkNode=function(){},sheetBtn=function(){return null;};
  `+fn(dashboard('cards-sheet.js'),'shrink')+`
    var inner=board.add(new El('inner'));
    shrink({el:a,topic:false,scroll:[[bcol,400],[inner,90]]});
    assert.equal(bcol.scrollTop,400); assert.equal(inner.scrollTop,90); assert.equal(b.last,'geometry');
    var anchorSized={bounded:false,padTop:0,bar:0,inset:0};
    function anchorId(n){return n.id;} function anchorRailInset(){return 0;}
    assert.equal(window.WsBoardViewport.select(a,{smooth:false}),true); assert.equal(b.last,'jump');
    b.jump(0); assert.equal(b.last,'jump');
  `,c);
});
test('host and iframe find resolve inner panes without moving the outer owner; document origin is zero',()=>{
  const c=bridge(); vm.runInContext(boardControllerSource(),c);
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
test('history pin facade on the board owner is inert: no observer, timer or write; the center anchor owns the place',()=>{
  const c=bridge(); vm.runInContext(boardControllerSource(),c);
  vm.runInContext(`
    var observed=[];
    var ResizeObserver=function(){this.observe=function(n){observed.push(n);};this.disconnect=function(){};};
    var b=window.WsBoardScroll; b.bind(bcol); b.measure(0,3500);
    var a=topic(board,'a',bcol,100), w0=writes, p=k.pin(a);
    assert.equal(p.done,true); a.y+=20; p.apply(); advance(2000); p.end();
    assert.equal(writes,w0); assert.equal(bcol.scrollTop,0); assert.deepEqual(observed,[]);
    assert.equal(k.idle(bcol),k.owner(bcol).ready());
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
  const c=bridge(); vm.runInContext(boardControllerSource(),c);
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
    var BoardViewport = { beginUpdate: function () { return {}; }, commitUpdate: function () {} };
    var doc=document,grid=null,tkApi=null;
    doc.body.classList={contains(){return false;}};
    function $(id){return doc.getElementById(id);}
    function inBoard(){return true;}
    a.id='p33'; a.closest=function(){return null;}; a.parentNode=null;
    a.getBoundingClientRect=function(){return {top:250,height:50};};
  `+fn(dashboard('dashboard-frames.js'),'cancelBoardJump')+fn(dashboard('dashboard-frames.js'),'boardJump')+`
    before=writes; boardJump('p33'); wsLayoutFlush();
    assert.equal(b.last,'jump'); assert.equal(writes,before+1);
  `,c);
});

function destinationWorld(smooth = false) {
  const w = require('./board-scroll-update-harness.cjs').createWorld(24), c = w.c;
  w.select(7);
  const card = c.anchorCards()[7], target = card.querySelector('p'), off = w.offset(target);
  c.BoardViewport.land(target, w.top + off - 300, smooth, off); w.drain();
  return Object.assign(w, { card, target });
}

test('instant destination stays sticky, suppresses center capture and follows late geometry without timers', () => {
  const w = destinationWorld(), c = w.c;
  assert.equal(c.BoardViewport.destination().key, 't:t7');
  assert.equal(c.BoardViewport.destination().targetId, 'read-t7');
  assert.equal(c.BoardViewport.destination().selector, '[data-entry="entry-t7"]');
  w.resetStats();
  c.boardReadingCapture = () => assert.fail('destination must suppress center-line held capture');
  const tx = c.BoardViewport.beginUpdate('late-geometry');
  w.card.querySelector('[data-before]').h += 130;
  c.BoardViewport.commitUpdate(tx); w.drain();
  assert.equal(w.offset(w.target), 300);
  w.advance(10000); w.drain();
  w.card.querySelector('[data-before]').h += 60; w.resize(w.card); w.drain();
  assert.equal(w.offset(w.target), 300); assert.equal(w.timers.size, 0);
  assert.equal(c.BoardViewport.reading().key, 't:t7');
});

for (const by of ['targetId', 'selector', 'visible-selector']) test('destination re-resolves by ' + by + ' after its fallback node is replaced', () => {
  const w = destinationWorld(), c = w.c, replacement = w.createCard('t7');
  if (by !== 'targetId') replacement.querySelector('p').removeAttribute('id');
  if (by === 'visible-selector') {
    const live = replacement.querySelector('p');
    const hidden = live.cloneNode(true); hidden.hidden = true; live.parentNode.insertBefore(hidden, live);
    const cssHidden = live.cloneNode(true); cssHidden.style.display = 'none'; live.parentNode.insertBefore(cssHidden, live);
    const details = w.el('details'); details.appendChild(live.cloneNode(true)); live.parentNode.insertBefore(details, live);
    const foreign = w.el('p', { attrs: { id: 'read-t7' } }); w.body.appendChild(foreign);
  }
  replacement.querySelector('[data-before]').h += 125;
  const nextTarget = by === 'visible-selector' ? replacement.querySelectorAll('p').find(n => !n.hidden && n.style.display !== 'none' && n.parentNode.tagName !== 'DETAILS') : replacement.querySelector('p'), tx = c.BoardViewport.beginUpdate('morph');
  w.card.replaceWith(replacement);
  c.BoardViewport.invalidate(c.VP_DIRTY.order | c.VP_DIRTY.geometry, false);
  c.BoardViewport.commitUpdate(tx); w.drain();
  assert.equal(w.target.isConnected, false); assert.equal(w.offset(nextTarget), 300);
  replacement.querySelector('[data-before]').h += 45; w.resize(replacement); w.drain();
  assert.equal(w.offset(nextTarget), 300, 'the resolved fallback stays live');
});

test('filtered input, still select, hidden state, unsignalled motion and a no-op jump preserve destination', () => {
  const w = destinationWorld(), c = w.c, b = c.BoardScroll;
  for (const event of [
    { type: 'wheel', ctrlKey: true, deltaY: 20 }, { type: 'wheel', deltaX: 30, deltaY: 0 },
    { type: 'keydown', key: 'ArrowDown', target: { tagName: 'INPUT' } },
    { type: 'keydown', key: ' ', target: { isContentEditable: true } },
    { type: 'wheel', deltaY: 20, target: { wbScrollOwner: true } },
  ]) { assert.equal(b.input(event), false); assert.ok(c.BoardViewport.destination()); }
  assert.equal(b.jump(w.top, { knownTop: w.top }), false);
  c.BoardViewport.select(w.card, { still: true });
  c.doc.hidden = true; c.BoardViewport.flush(); c.doc.hidden = false;
  w.bcol.scrollTop += 8; c.BoardViewport.flush();
  assert.ok(c.BoardViewport.destination()); assert.equal(w.offset(w.target), 300);
});

for (const end of ['wheel', 'pointer', 'key', 'foreign-scroll', 'echo-mismatch', 'goTop', 'setTop', 'select', 'new-land', 'reset', 'suspend', 'dispose', 'card-removed', 'flow']) {
  test('destination ownership ends on ' + end, () => {
    const w = destinationWorld(), c = w.c, b = c.BoardScroll;
    const old = c.BoardViewport.destination();
    let ends = 0;
    const endGuard = c.boardLandingEnd; c.boardLandingEnd = () => { ends++; endGuard(); };
    if (end === 'wheel') b.input({ type: 'wheel', deltaY: 20 });
    if (end === 'pointer') b.input({ type: 'pointerdown', button: 0 });
    if (end === 'key') b.input({ type: 'keydown', key: 'ArrowDown', target: w.bcol });
    if (end === 'foreign-scroll') { w.advance(451); w.native(w.top + 35); w.drain(); }
    if (end === 'echo-mismatch') { w.native(w.top + 35); w.drain(); }
    if (end === 'goTop') b.jump(0);
    if (end === 'setTop') b.set(0, 'geometry');
    if (end === 'select') c.BoardViewport.select(c.anchorCards()[10]);
    if (end === 'new-land') { const n = c.anchorCards()[10].querySelector('p'); c.BoardViewport.land(n, w.top + w.offset(n) - 250, false, w.offset(n)); }
    if (end === 'reset') b.reset();
    if (end === 'suspend') b.suspend();
    if (end === 'dispose') b.dispose();
    if (end === 'card-removed') { w.card.remove(); c.BoardViewport.invalidate(c.VP_DIRTY.order, true); }
    if (end === 'flow') { w.bcol.oy = 'visible'; c.BoardViewport.invalidate(c.VP_DIRTY.viewport, true); }
    assert.ok(ends > 0, 'ownership explicitly releases its guard');
    if (end === 'new-land') { assert.notEqual(c.BoardViewport.destination().key, old.key); assert.equal(c.BoardViewport.destination().offset, 250); }
    else assert.equal(c.BoardViewport.destination(), null);
  });
}

test('smooth jump deadman hands off to the sticky destination before later heights', () => {
  const w = destinationWorld(true), c = w.c;
  assert.equal(c.BoardScroll.state(), 'JUMPING');
  w.advance(2000); w.drain();
  assert.equal(c.BoardScroll.state(), 'READING'); assert.ok(c.BoardViewport.destination());
  assert.equal(w.offset(w.target), 300);
  w.card.querySelector('[data-before]').h += 90; w.resize(w.card); w.drain();
  assert.equal(w.offset(w.target), 300); assert.equal(w.timers.size, 0);
});

test('destination starts a viewport-bounded guard and user ownership releases never-height frames', () => {
  const w = destinationWorld(), c = w.c;
  const f = w.frame(w.card); f.setAttribute('data-srcdoc', '<p>never reports</p>');
  const off = w.offset(w.target);
  c.BoardViewport.land(w.target, w.top, false, off); w.drain();
  const state = c.boardLandingState(), visible = c.BoardViewport.visibleNodes().map(c.anchorId);
  assert.ok(state.pending > 0); assert.deepEqual([...state.keys].sort(), [...new Set(['t:t7', ...visible])].sort());
  c.BoardScroll.input({ type: 'wheel', ctrlKey: true, deltaY: 30 });
  assert.ok(c.boardLandingState(), 'filtered input keeps a pending landing protected');
  c.BoardScroll.input({ type: 'wheel', deltaY: 30 });
  assert.equal(c.BoardViewport.destination(), null); assert.equal(c.boardLandingState(), null);
});
