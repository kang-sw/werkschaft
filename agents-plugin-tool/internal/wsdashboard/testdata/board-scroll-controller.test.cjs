'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource: asset } = require('./asset-source.cjs');
const { world, driftedTop } = require('./board-scroll-stability.test.cjs');

function clockWorld() {
  let now = 0, id = 0, actual = 0, reads = 0, cancels = 0;
  const timers = new Map(), frames = new Map(), writes = [], hooks = new Map();
  function eventTarget(name) {
    const on = new Map();
    hooks.set(name, on);
    return {
      id: name, style: {}, isConnected: true,
      contains(n) { return n === this || n === child; },
      addEventListener(t, f) { if (!on.has(t)) on.set(t, new Set()); on.get(t).add(f); },
      removeEventListener(t, f) { on.get(t)?.delete(f); },
      fire(t, e = {}) { for (const f of [...(on.get(t) || [])]) f({ type: t, target: this, ...e }); },
    };
  }
  const win = eventTarget('window'), col = eventTarget('bcol'), child = { parentElement: col };
  Object.defineProperty(col, 'scrollTop', {
    get() { reads++; return actual; },
    set(v) { writes.push(['set', v]); actual = Math.max(0, Math.min(1000, v)); },
  });
  col.scrollHeight=1500; col.clientHeight=500;
  col.scrollTo = o => { writes.push([o.behavior, o.top]); if (o.behavior !== 'smooth') actual = Math.max(0, Math.min(1000, o.top)); };
  const body = {}, doc = { body, documentElement: {}, activeElement: body };
  const c = { window: win, doc, location: { pathname: '/s/test', search: '' }, Date: { now: () => now }, console,
    setTimeout(f, ms) { timers.set(++id, { f, at: now + ms }); return id; },
    clearTimeout(i) { timers.delete(i); },
    requestAnimationFrame(f) { frames.set(++id, f); return id; }, cancelAnimationFrame(i) { frames.delete(i); },
    anchorCancelNavigation() { cancels++; },
  };
  vm.createContext(c); vm.runInContext(['dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-gesture.js'].map(n => asset('wsdashboard', n)).join(''), c);
  const b = win.WsBoardScroll;
  b.bind(col); b.measure(0, 1000);
  function tick() { const fs = [...frames.values()]; frames.clear(); fs.forEach(f => f()); }
  function advance(ms) {
    const end = now + ms;
    for (;;) {
      const due = [...timers].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
      if (!due) break;
      timers.delete(due[0]); now = due[1].at; due[1].f();
    }
    now = end;
  }
  return { b, col, win, child, doc, writes, hooks, frames, timers, tick, advance,
    native(t) { actual = t; col.fire('scroll'); tick(); },
    get reads() { return reads; }, get cancels() { return cancels; }, get actual() { return actual; } };
}

test('one owner clamps/skips writes and consumes coalesced and delayed native attribution', () => {
  const w = clockWorld(), { b } = w;
  assert.equal(b.set(0, 'geometry'), false);
  b.set(2000, 'history'); assert.deepEqual(w.writes, [['set', 1000]]);
  b.set(800, 'reveal'); w.native(800);
  assert.equal(w.cancels, 0);
  assert.equal(b.state(), 'READING');
  const count = w.hooks.get('bcol').get('wheel').size;
  b.bind(w.col);
  assert.equal(w.hooks.get('bcol').get('wheel').size, count);
  b.set(700, 'geometry'); w.col.fire('wheel', { deltaY: 10 });
  assert.equal(b.state(), 'GESTURING', 'real input owns even at an expected offset');
  w.native(700); assert.equal(w.cancels, 1);
  w.advance(281); assert.equal(b.state(), 'READING');
  w.advance(801); w.native(800); assert.equal(b.state(), 'GESTURING', 'expired attribution cannot eat native movement');
});

test('clamp reconciliation uses measured bounds without a final-write readback', () => {
  const w = clockWorld(), start = w.reads;
  w.b.bounds(2000); w.b.set(1500, 'geometry');
  assert.equal(w.reads, start);
  w.b.bounds(1000); w.native(1000);
  assert.equal(w.cancels, 0);
});

test('smooth samples belong to the jump; genuine input cancels in a sampled frame', () => {
  const w = clockWorld();
  w.b.jump(900, { behavior: 'smooth' });
  w.native(200); w.native(400);
  assert.equal(w.b.state(), 'JUMPING');
  const reads = w.reads;
  w.col.fire('wheel', { deltaY: 20 });
  assert.equal(w.reads, reads, 'native input has zero geometry reads');
  assert.equal(w.b.state(), 'GESTURING');
  w.tick();
  assert.deepEqual(w.writes.at(-1), ['instant', 400]);
  w.advance(281); w.b.jump(600, { behavior: 'smooth', pin: false });
  w.native(600); assert.equal(w.b.state(), 'READING');
  w.b.jump(900, { behavior: 'smooth' }); w.advance(2001);
  assert.equal(w.b.state(), 'READING', 'finite jump deadline');
});

test('body keyboard filtering, held contacts, zero-motion quiet and lost-release recovery', () => {
  const w = clockWorld();
  for (const key of ['ArrowUp', 'ArrowDown', 'PageUp', 'PageDown', 'Home', 'End', ' ', 'Spacebar']) {
    const reads = w.reads;
    w.win.fire('keydown', { key, target: w.doc.body });
    assert.equal(w.reads, reads); assert.equal(w.b.state(), 'GESTURING');
    w.col.fire('scrollend'); w.tick(); assert.equal(w.b.state(), 'GESTURING', 'held key blocks scrollend');
    w.win.fire('keyup', { key }); w.advance(281); assert.equal(w.b.state(), 'READING');
  }
  w.col.fire('wheel', { deltaY: 0, deltaX: 40 }); assert.equal(w.b.state(), 'READING');
  w.col.fire('wheel', { deltaY: 40, ctrlKey: true }); assert.equal(w.b.state(), 'READING');
  w.win.fire('keydown', { key: ' ', target: { isContentEditable: true } }); assert.equal(w.b.state(), 'READING');
  w.doc.activeElement = {}; w.win.fire('keydown', { key: 'PageDown', target: w.doc.body }); assert.equal(w.b.state(), 'READING');
  w.doc.activeElement = w.doc.body;
  const inner = { wbScrollOwner: true, parentElement: w.col };
  w.col.fire('wheel', { target: inner, deltaY: 20 }); assert.equal(w.b.state(), 'READING');
  w.col.fire('pointerdown', { pointerId: 5 });
  w.col.fire('scrollend'); w.tick(); assert.equal(w.b.state(), 'GESTURING');
  w.advance(2001); assert.equal(w.b.state(), 'READING', 'lost release is finite even with no scroll');
  w.col.fire('touchstart'); w.win.fire('touchcancel'); w.advance(281); assert.equal(w.b.state(), 'READING');
  w.col.fire('pointerdown'); w.win.fire('blur'); w.advance(281); assert.equal(w.b.state(), 'READING');
  assert.equal(w.timers.size, 0); assert.equal(w.frames.size, 0);
});

test('drag autoscroll is held-input authorized once per frame, while compensation remains deferred', () => {
  const w = clockWorld();
  const drag={id:2,on:true,edge:1,scr:w.col};
  assert.equal(w.b.drag(drag, 8), false);
  w.col.fire('pointerdown', { pointerId: 2 });
  assert.equal(w.b.drag(drag, 8), true);
  assert.equal(w.b.drag(drag, 8), false);
  w.b.set(100, 'geometry'); assert.equal(w.actual, 8);
  w.tick(); assert.equal(w.b.drag(drag, 8), true);
  w.win.fire('pointercancel'); assert.equal(w.b.drag(drag, 8), false);
});

test('history tokens close once, reset invalidates handles, and old callbacks cannot write another board', () => {
  const w = clockWorld(), ref = { isConnected: true, getBoundingClientRect: () => ({ top: 100 }) };
  const a = w.b.keep(ref, {}, {}, ref, 20), z = w.b.beginUpdate('nested');
  assert.ok(w.b.keeping()); a.end(); a.apply(); w.b.commitUpdate(z); assert.equal(w.b.keeping(), null);
  const stale = w.b.keep(ref, {}, {}, ref, 20);
  w.col.fire('wheel', { deltaY: 30 }); w.b.dispose(); w.b.bind(w.col); w.b.measure(0, 1000);
  stale.apply(); assert.equal(w.writes.length, 0); assert.equal(w.timers.size, 0);
  assert.equal(w.col.wbScrollOwner, true); assert.equal(w.col.style.overflowAnchor, 'none');
});

for (const delta of [-50, 50]) for (const scrollend of [false, true]) {
  test('forceFull mutation keeps hydration/coordinates while rebase waits, sign=' + delta + ', scrollend=' + scrollend, () => {
    const w = driftedTop(delta), { ctx: c, bcol, nodes } = w;
    const from = bcol.scrollTop;
    w.fire('wheel', { deltaY: 10, deltaX: 0 });
    c.anchorSettle(null); w.fireMs(150);
    c.freeLayout({ anchorIdx: c.freeAnchorIdx, anchorY: c.freePos.get(nodes[c.freeAnchorIdx]), forceFull: true });
    assert.equal(bcol.scrollTop, from); assert.deepEqual(bcol.scrollWrites, []);
    for (let i = c.freeWinStart; i <= c.freeWinEnd; i++) assert.equal(parseFloat(nodes[i].style.top), Math.round(c.freePos.get(nodes[i])));
    assert.equal(c.freeTopRebasePending, true);
    w.fire('scroll'); w.flushRaf(); w.fireMs(150);
    assert.deepEqual(bcol.scrollWrites, [], '150ms pause cannot settle momentum');
    if (scrollend) { w.fire('scrollend'); w.flushRaf(); } else w.fireMs(280);
    assert.equal(bcol.scrollTop, from - delta, 'one residual correction preserves user displacement');
    assert.equal(bcol.scrollWrites.filter(t => t === from - delta).length, 1);
    const n = bcol.scrollWrites.length; c.freeIdleRecenter(); assert.equal(bcol.scrollWrites.length, n);
  });
}

test('ordinary native handlers have zero reads; scroll frame samples top once, measures no card height', () => {
  const w = world(30), { ctx: c, bcol, nodes } = w;
  c.WsBoardAnchor.select(nodes[10], { smooth: false }); c.freeReleasePin(); w.flushRaf();
  let reads = 0, value = bcol.scrollTop;
  Object.defineProperty(bcol, 'scrollTop', { get() { reads++; return value; }, set(v) { value = v; } });
  for (const node of nodes) Object.defineProperty(node, 'offsetHeight', { get() { assert.fail('scroll frame measured a card height'); } });
  w.fire('wheel', { deltaY: 20, deltaX: 0 }); w.fire('scroll');
  assert.equal(reads, 0); w.flushRaf(); assert.equal(reads, 1);
});

test('completed smooth jump flushes retained work, bottom no-op does not start a jump, suspension stays idle', () => {
  const w=clockWorld(); let settled=0;
  w.b.jump(900,{behavior:'smooth'}); w.b.hold('after',()=>settled++);
  w.native(900); assert.equal(settled,1); assert.equal(w.timers.size,0);
  w.b.jump(2000,{behavior:'smooth',knownTop:1000,max:1000});
  assert.notEqual(w.b.state(),'JUMPING'); assert.equal(w.timers.size,0);
  w.b.suspend(); w.native(100); w.advance(2500);
  assert.equal(w.b.state(),'IDLE'); assert.equal(w.timers.size,0);
});
test('stale projected max reconciles actual native clamping in the next read phase', () => {
  const w=clockWorld(); w.b.bounds(2000); w.b.set(1500,'geometry');
  w.native(1000); assert.equal(w.cancels,0); assert.equal(w.b.state(),'READING');
});
test('docked drag adopts the live pointer including id zero, refreshes edge holds and rejects foreign release', () => {
  const w=clockWorld(), d={id:0,on:true,edge:1,scr:w.col};
  w.win.fire('pointerdown',{pointerId:0,target:{}});
  assert.equal(w.b.drag(d,8),true);
  w.win.fire('pointerup',{pointerId:7}); w.tick();
  for(let i=0;i<12;i++){w.advance(250); assert.equal(w.b.drag(d,8),true); w.tick();}
  assert.equal(w.b.state(),'GESTURING');
  w.win.fire('pointerup',{pointerId:0}); assert.equal(w.b.drag(d,8),false);
});
for(const delta of [-50,50]) test('calm forceFull geometry settles immediately and duplicate idle is inert '+delta,()=>{
  const w=driftedTop(delta), before=w.bcol.scrollTop;
  w.ctx.anchorSettle(null);
  assert.equal(w.bcol.scrollTop,before-delta);
  const count=w.bcol.scrollWrites.length;
  w.ctx.freeIdleRecenter(); w.ctx.freeIdleRecenter();
  assert.equal(w.bcol.scrollWrites.length,count);
});

test('navigation refreshes a grown bound and replacement at the sampled top cancels native smooth motion',()=>{
  const w=clockWorld();
  w.b.bounds(100); w.b.jump(900);
  assert.deepEqual(w.writes.at(-1),['set',900]);
  w.b.jump(200,{behavior:'smooth'}); w.native(700);
  const n=w.writes.length; w.b.jump(700);
  assert.equal(w.writes.length,n+1);
  assert.deepEqual(w.writes.at(-1),['instant',700]);
  assert.notEqual(w.b.state(),'JUMPING');
});
test('a second pointer outside the board cannot strand the primary release',()=>{
  const w=clockWorld();
  w.win.fire('pointerdown',{pointerId:1,target:w.col});
  w.col.fire('pointerdown',{pointerId:1});
  w.win.fire('pointerdown',{pointerId:2,target:{}});
  w.win.fire('pointerup',{pointerId:2}); w.advance(300);
  assert.equal(w.b.state(),'GESTURING');
  w.win.fire('pointerup',{pointerId:1}); w.advance(281);
  assert.equal(w.b.state(),'READING');
});
test('generic navigation retires a free landing, while a new free landing retains its own pin',()=>{
  const w=world(20),c=w.ctx;
  c.WsBoardAnchor.select(w.nodes[6],{smooth:true});
  assert.ok(c.freePin);
  c.BoardScroll.jump(w.bcol.scrollTop,{pin:false});
  assert.equal(c.freePin,null); assert.equal(c.freeJump,null);
  c.freeIdleRecenter(); assert.equal(c.freePin,null);
  c.WsBoardAnchor.select(w.nodes[8],{smooth:false});
  assert.equal(c.freePin.card,w.nodes[8]);
});


test('forwarded card iframe wheel cancels smooth jump through the board owner', () => {
  const w = clockWorld();
  const body = { parentElement: w.col, classList: { contains: n => n === 'bc-body' } };
  const f = { parentElement: body };
  w.col.contains = n => n === f || n === w.col;
  const source = asset('wsdashboard', 'dashboard-frames.js');
  const start = source.indexOf('      var wdy = num(m.dy)');
  const end = source.indexOf('      var gal =', start);
  assert.ok(start > 0 && end > start);
  w.b.jump(900, { behavior: 'smooth' }); w.native(400);
  assert.equal(w.b.input({ type: 'wheel', target: f, deltaY: 20 }), false, 'native inner scroll stays isolated');
  const reads = w.reads;
  vm.runInNewContext(source.slice(start, end), {
    m: { dy: 20, dx: 0, mode: 0 }, num: Number, f,
    $: () => w.col, anchorCancelProg: e => w.b.input(e),
  });
  assert.equal(w.reads, reads);
  assert.equal(w.b.state(), 'GESTURING');
  w.tick();
  assert.deepEqual(w.writes.at(-1), ['instant', 400]);
  w.b.dispose();
});
