'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource: asset } = require('./asset-source.cjs');
const { world, landed, fakeClock } = require('./board-scroll-stability.test.cjs');
const { boardControllerSource } = require('./board-controller-source.cjs');

function clockWorld() {
  let now = 0, id = 0, actual = 0, reads = 0;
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
  const c = { window: win, doc, Date: { now: () => now }, console,
    setTimeout(f, ms) { timers.set(++id, { f, at: now + ms }); return id; },
    clearTimeout(i) { timers.delete(i); },
    requestAnimationFrame(f) { frames.set(++id, f); return id; }, cancelAnimationFrame(i) { frames.delete(i); },
  };
  vm.createContext(c); vm.runInContext(boardControllerSource(), c);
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
    get reads() { return reads; }, get cancels() { return c.anchorUserScroll; }, get actual() { return actual; } };
}

test('same-task layout flush leaves nested board batches open until the outer commit', () => {
  const w = clockWorld(), scheduler = w.win.wsLayoutScheduler;
  const outer = w.b.beginUpdate('outer'), inner = w.b.beginUpdate('inner');
  const reads = w.reads;
  assert.equal(scheduler.pending().reads, 1, 'measure is waiting on the shared queue');
  scheduler.flush();
  assert.ok(w.b.keeping());
  assert.equal(w.reads, reads);
  w.b.commitUpdate(inner);
  assert.ok(w.b.keeping());
  w.b.commitUpdate(outer);
  assert.equal(w.b.keeping(), null);
  assert.equal(w.reads, reads + 1, 'only the outer commit samples the column');
  assert.equal(w.frames.size, 0);
});

test('a batch left open after a same-task flush closes on the next frame', async () => {
  const w = clockWorld(), token = w.b.beginUpdate('leaked');
  w.win.wsLayoutScheduler.flush();
  await Promise.resolve();
  assert.ok(w.b.keeping(), 'the task boundary alone cannot commit');
  assert.equal(w.frames.size, 1);
  const reads = w.reads;
  w.tick();
  assert.equal(w.b.keeping(), null);
  assert.equal(w.reads, reads + 1);
  w.b.commitUpdate(token);
  assert.equal(w.reads, reads + 1, 'late commit cannot run another frame');
  assert.equal(w.frames.size, 0);
});

test('without animation frames the shared scheduler applies viewport changes synchronously', () => {
  const w = world(8), { ctx, bcol } = w;
  w.flushRaf();
  delete ctx.requestAnimationFrame;
  delete ctx.cancelAnimationFrame;
  bcol.clientHeight = 620;
  ctx.BoardViewport.invalidate(ctx.VP_DIRTY.viewport);
  assert.equal(bcol.style.getPropertyValue('--board-h'), '620px');
  assert.equal(ctx.wsLayoutScheduler.pending().frame, false);
  assert.equal(w.timers.size, 0, 'no timer needed to apply the resize');
});

test('zero-content ResizeObserver deliveries distinguish hidden and padded client boxes', () => {
  const w = world(8, 0), { ctx, bcol } = w;
  const ro = w.ros.find(r => r.observed.has(bcol));
  ctx.getComputedStyle = n => ({ overflowY: n.overflowY, paddingTop: '8.4px' });
  function resize(width, height) {
    bcol.clientWidth = Math.round(width);
    bcol.clientHeight = Math.round(height);
    ro.cb([{ target: bcol, contentRect: { width: 0, height: 0 },
      borderBoxSize: [{ inlineSize: width, blockSize: height }] }]);
    w.flushMicrotasks();
  }
  resize(0, 0);
  assert.equal(ctx.BoardViewport.ready(), false);
  assert.equal(bcol.style.getPropertyValue('--board-h'), '');
  resize(16.8, 16.8);
  assert.equal(ctx.BoardViewport.ready(), true);
  assert.equal(bcol.style.getPropertyValue('--board-h'), '17px');
  assert.equal(bcol.style.getPropertyValue('--board-pad-top'), '8.4px');
});

// Mount a selection in one read round and sample its geometry in the next.
function mountingSelection(clock) {
  const { ctx, board, nodes, bcol } = world(10, 800, clock);
  const viewport = ctx.BoardViewport;
  viewport.reset();
  nodes.forEach(n => board.appendChild(n));
  viewport.bind(bcol);
  ctx.swapBoot = true;
  const seen = { bcol, scheduler: ctx.wsLayoutScheduler, snapshot: undefined };
  ctx.wsReadPhase(() => {
    viewport.select(nodes[5], { force: true });
    // The pill samples geometry in the next read round of the same pass.
    ctx.wsReadPhase(() => {
      seen.snapshot = [ctx.wsLayoutScheduler.phase(), viewport.ready(), bcol.scrollTop];
    });
  });
  ctx.wsLayoutFlush();
  return seen;
}

test('swap boot places the mounting selection before the next nested geometry reader', () => {
  const { bcol, snapshot } = mountingSelection();
  assert.ok(bcol.scrollTop > 0);
  assert.deepEqual(snapshot, ['read', true, bcol.scrollTop]);
});

test('a clock past the read budget defers the mounting selection until time stops jumping', () => {
  const clock = fakeClock(9); // READ_BUDGET_MS is 8
  const seen = mountingSelection(clock), { bcol, scheduler } = seen;
  assert.ok(clock.reads > 1, 'the scheduler reads the world clock');
  assert.equal(seen.snapshot, undefined, 'the budget ends the pass before the next read round');
  assert.ok(scheduler.pending().reads > 0, 'the nested reader waits for a later pass');
  assert.equal(bcol.scrollTop, 0, 'the selection has no geometry to land on yet');
  clock.step = 0;
  scheduler.flush();
  assert.ok(bcol.scrollTop > 0);
  assert.deepEqual(seen.snapshot, ['read', true, bcol.scrollTop]);
});

test('host clock jumps cannot reach the read budget of a world', () => {
  const real = Date.now;
  let host = 0, seen;
  Date.now = () => host += 9;
  try { seen = mountingSelection(); } finally { Date.now = real; }
  assert.deepEqual(seen.snapshot, ['read', true, seen.bcol.scrollTop]);
});

test('teardown between measure and apply cancels board writes and preserves sibling jobs', () => {
  const w = clockWorld(), scheduler = w.win.wsLayoutScheduler;
  w.b.jump(900, { behavior: 'smooth' });
  w.native(400);
  w.col.fire('wheel', { deltaY: 20 });
  const writes = w.writes.length;
  let sibling = false;
  scheduler.readPhase(() => w.b.dispose());
  scheduler.writePhase(() => { sibling = true; });
  w.tick();
  assert.equal(sibling, true);
  assert.equal(w.writes.length, writes, 'cancelled smooth scroll cannot write after dispose');
  assert.equal(w.frames.size, 0);
  assert.equal(w.timers.size, 0);
});

function correctionWorld(delta = 60) {
  const w = world(10), { ctx, bcol, nodes } = w, log = [];
  ctx.WsBoardAnchor.select(nodes[4], { smooth: false });
  w.flushRaf();
  w.fire('scroll'); // Consume the selection echo before testing the resize.
  w.flushRaf();
  assert.equal(ctx.BoardScroll.state(), 'READING');
  bcol.scrollWrites.length = 0;

  const rail = ctx.doc.body.appendChild(ctx.doc.createElement('aside'));
  const applyFree = ctx.BoardViewportDOM.applyFree;
  ctx.BoardViewportDOM.applyFree = (...args) => {
    log.push('apply');
    applyFree(...args);
  };
  ctx.boardDialScroll = () => log.push('publish');
  ctx.wsWritePhase(() => {
    rail.style.top = '12px';
    log.push(['rail', ctx.BoardScroll.applying()]);
  }, { owner: 'rail', key: 'sticky' });

  const before = bcol.scrollTop, height = nodes[2].offsetHeight + delta;
  function grow(afterMeasure) {
    w.fireCardResize(nodes[2], height);
    // The observer's microtask queues the board read. A nested reader runs
    // after that measure in the same pass, before either write can run.
    ctx.wsReadPhase(() => ctx.wsReadPhase(() => {
      log.push(['measured', ctx.BoardViewport.model().heights[2]]);
      afterMeasure?.();
    }));
    assert.deepEqual(bcol.scrollWrites, []);
    w.flushMicrotasks();
  }
  return { ...w, log, grow, before, height };
}

for (const raf of [true, false]) {
  test('anchor correction precedes dirty rail writes and preserves native echo, rAF=' + raf, () => {
    const w = correctionWorld(), { ctx, bcol, before, log } = w;
    const { set } = Object.getOwnPropertyDescriptor(bcol, 'scrollTop');
    Object.defineProperty(bcol, 'scrollTop', { set(value) {
      log.push([ctx.wsLayoutScheduler.phase(), value, ctx.BoardScroll.applying()]);
      set.call(this, value);
      w.fire('scroll');
      w.fire('scrollend');
      log.push(ctx.BoardScroll.state());
    } });
    assert.ok(before + 60 <= bcol.scrollHeight - bcol.clientHeight);
    w.grow(() => ctx.wsWritePhase(() => log.push('tail')));
    assert.deepEqual(log, [
      ['measured', w.height], ['write', before + 60, true], 'READING',
      ['rail', false], 'apply', 'publish', 'tail',
    ]);
    assert.equal(bcol.scrollTop, before + 60);
    w.flushRaf();
    if (!raf) {
      delete ctx.requestAnimationFrame;
      delete ctx.cancelAnimationFrame;
    }
    // A synchronous scrollend must not have consumed the correction echo
    // during reconciliation. Without rAF the native listener flushes inline.
    log.length = 0;
    w.fire('scroll');
    if (raf) w.flushRaf();
    assert.deepEqual(log, ['apply', 'publish']);
    assert.equal(ctx.BoardScroll.state(), 'READING');
    assert.deepEqual(bcol.scrollWrites, [before + 60]);
    assert.equal(w.timers.size, 0);
  });
}

test('anchor correction waits for board apply when the old scroll extent is too short', () => {
  const delta = 3000;
  const w = correctionWorld(delta), { bcol, before, log } = w;
  const target = before + delta, expandedHeight = w.board.stageH + delta;
  assert.ok(target > bcol.scrollHeight - bcol.clientHeight);
  const { set } = Object.getOwnPropertyDescriptor(bcol, 'scrollTop');
  Object.defineProperty(bcol, 'scrollTop', { set(value) {
    log.push(['scroll', value, w.board.stageH]);
    set.call(this, value);
  } });
  w.grow();
  assert.deepEqual(log, [
    ['measured', w.height], ['rail', false], 'apply', ['scroll', target, expandedHeight], 'publish',
  ]);
  assert.ok(target <= bcol.scrollHeight - bcol.clientHeight);
  assert.deepEqual(bcol.scrollWrites, [target]);
});

for (const action of ['wheel', 'suspend', 'dispose']) {
  test('anchor correction drops both writes when a later read triggers ' + action, () => {
    const w = correctionWorld(), { ctx, bcol, log } = w;
    w.grow(() => {
      if (action === 'wheel') w.fire('wheel', { deltaY: 30 });
      else ctx.BoardScroll[action]();
    });
    assert.deepEqual(log, [['measured', w.height], ['rail', false]]);
    assert.equal(ctx.BoardScroll.state(), action === 'wheel' ? 'GESTURING' : 'IDLE');
    w.flushRaf();
    assert.deepEqual(bcol.scrollWrites, []);
    assert.equal(bcol.scrollTop, w.before);
    assert.deepEqual(log.slice(2), action === 'wheel' ? ['apply', 'publish'] : []);
    assert.equal(ctx.BoardScroll.applying(), false);
  });
}

test('anchor correction restores applying and skips its companion frame if the setter throws', () => {
  const w = correctionWorld(), { ctx, bcol, log } = w;
  const descriptor = Object.getOwnPropertyDescriptor(bcol, 'scrollTop');
  const failure = new Error('scroll setter failed');
  Object.defineProperty(bcol, 'scrollTop', { set(value) {
    log.push(['failed', value, ctx.BoardScroll.applying()]);
    throw failure;
  } });
  w.grow();
  assert.throws(() => w.fireMs(0), error => error === failure);
  assert.deepEqual(log, [['measured', w.height], ['failed', w.before + 60, true], ['rail', false]]);
  assert.equal(ctx.BoardScroll.applying(), false);
  assert.equal(bcol.scrollTop, w.before);
  Object.defineProperty(bcol, 'scrollTop', descriptor);
  ctx.BoardScroll.jump(w.before + 120);
  assert.deepEqual(bcol.scrollWrites, [w.before + 120]);
  assert.deepEqual(log.slice(3), ['apply', 'publish']);
});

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

for (const scrollend of [false, true]) {
  test('live gesture preserves displacement across anchorSettle and settles once the gesture ends, scrollend=' + scrollend, () => {
    const w = landed(10, 4), { ctx: c, bcol, nodes } = w;
    const from = bcol.scrollTop;
    w.fire('wheel', { deltaY: 10, deltaX: 0 });
    assert.equal(c.BoardScroll.active(), true);
    bcol.scrollWrites.length = 0;
    c.anchorSettle(null); w.fireMs(150);
    assert.equal(bcol.scrollTop, from); assert.deepEqual(bcol.scrollWrites, []);
    const wi = c.WsBoardAnchor.windowInfo();
    for (let i = wi.start; i <= wi.end; i++) {
      assert.equal(nodes[i].parentNode, c.region('board'), 'cards are positioned in place, never re-parented');
      assert.equal(parseFloat(nodes[i].style.top), wi.posOf(nodes[i]));
    }
    w.fire('scroll'); w.flushRaf(); w.fireMs(150);
    assert.equal(c.BoardScroll.state(), 'GESTURING', '150ms pause cannot settle momentum');
    if (scrollend) { w.fire('scrollend'); w.flushRaf(); } else w.fireMs(280);
    assert.equal(c.BoardScroll.state(), 'READING', 'the gesture settles once');
  });
}

test('ordinary native handlers have zero reads; scroll frame samples top once, measures no card height', () => {
  const w = world(30), { ctx: c, bcol, nodes } = w;
  c.WsBoardAnchor.select(nodes[10], { smooth: false }); w.flushRaf();
  // The center anchor's re-pick reads client rects of a clean layout (the fixture derives them
  // from offsetHeight and scrollTop, so they are fixed here); it never measures a card height.
  for (const node of nodes) {
    const rect = node.getBoundingClientRect(); node.getBoundingClientRect = () => rect;
    Object.defineProperty(node, 'offsetHeight', { get() { assert.fail('scroll frame measured a card height'); } });
  }
  let reads = 0, value = bcol.scrollTop;
  Object.defineProperty(bcol, 'scrollTop', { get() { reads++; return value; }, set(v) { value = v; } });
  w.fire('wheel', { deltaY: 20, deltaX: 0 }); w.fire('scroll');
  assert.equal(reads, 0); w.flushRaf(); assert.equal(reads, 1);
});

test('completed smooth jump settles at once, bottom no-op does not start a jump, suspension stays idle', () => {
  const w=clockWorld();
  w.b.jump(900,{behavior:'smooth'}); assert.equal(w.b.state(),'JUMPING');
  w.native(900); assert.equal(w.b.state(),'READING'); assert.equal(w.timers.size,0);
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
test('calm anchorSettle preserves scroll position and duplicate flush is inert', () => {
  const w = landed(10, 4), before = w.bcol.scrollTop;
  w.bcol.scrollWrites.length = 0;
  w.ctx.anchorSettle(null);
  assert.equal(w.bcol.scrollTop, before);
  const count = w.bcol.scrollWrites.length;
  w.ctx.BoardViewport.flush(); w.ctx.BoardViewport.flush();
  assert.equal(w.bcol.scrollWrites.length, count);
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
test('generic navigation cancels a smooth jump, while a new free select sets its target cleanly',()=>{
  const w=world(20),c=w.ctx;
  c.WsBoardAnchor.select(w.nodes[6],{smooth:true});
  assert.equal(c.BoardScroll.state(),'JUMPING');
  c.BoardScroll.jump(w.bcol.scrollTop,{pin:false});
  assert.notEqual(c.BoardScroll.state(),'JUMPING');
  c.WsBoardAnchor.select(w.nodes[8],{smooth:false});
  assert.equal(c.WsBoardAnchor.key(),'t:t8');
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
    $: () => w.col, BoardScroll: w.b,
  });
  assert.equal(w.reads, reads);
  assert.equal(w.b.state(), 'GESTURING');
  w.tick();
  assert.deepEqual(w.writes.at(-1), ['instant', 400]);
  w.b.dispose();
});

for (const overview of [false, true]) {
  test('bounded select avoids target rectangle reads, overview=' + overview, () => {
    const w = world(10), { ctx: c, nodes } = w;
    if (overview) c.doc.documentElement.setAttribute("data-overview", "");
    assert.equal(c.BoardViewport.free(), true, "Overview preserves the running free canvas");
    nodes[4].getBoundingClientRect = () => assert.fail('select measured a bounded target rectangle');
    assert.equal(c.WsBoardAnchor.select(nodes[4], { smooth: true }), true);
  });
}

test('a restored selection queues during mounting without probing layout', () => {
  const w = world(10), { ctx: c, nodes, bcol, board } = w;
  c.BoardViewport.reset();
  nodes.forEach(n => board.appendChild(n));
  c.BoardViewport.bind(bcol);
  assert.equal(c.BoardViewport.ready(), false);
  const tx = c.BoardViewport.beginUpdate('boot');
  const style = c.getComputedStyle, rect = nodes[4].getBoundingClientRect;
  c.getComputedStyle = () => assert.fail('mounting select read computed style');
  Object.defineProperty(bcol, 'clientHeight', { configurable: true, get() { assert.fail('mounting select read clientHeight'); } });
  nodes[4].getBoundingClientRect = () => assert.fail('mounting select read target rectangle');
  assert.equal(c.BoardViewport.select(nodes[4], { force: true }), true);
  c.getComputedStyle = style;
  Object.defineProperty(bcol, 'clientHeight', { configurable: true, value: 800 });
  nodes[4].getBoundingClientRect = rect;
  c.BoardViewport.commitUpdate(tx); w.flushRaf();
  assert.equal(c.BoardViewport.ready(), true);
  assert.equal(c.BoardViewport.selectedKey(), 't:t4');
  assert.ok(bcol.scrollTop > 0, 'queued selection lands after measuring');
});

test('boot mounting selection waits for the shared layout pass and drops stale work', () => {
  const w = world(10), { ctx: c, nodes, bcol, board } = w;
  vm.runInContext(asset('wswhiteboard', 'layout-phase.js'), c);
  c.swapBoot = true;
  function mount() {
    c.BoardViewport.reset();
    nodes.forEach(n => board.appendChild(n));
    c.BoardViewport.bind(bcol);
  }
  mount();
  let flushes = 0, queued = 0;
  const readPhase = c.wsReadPhase;
  c.wsReadPhase = (...args) => { queued++; return readPhase(...args); };
  const flush = c.BoardViewport.flush;
  c.BoardViewport.flush = () => { flushes++; return flush(); };
  c.BoardViewport.select(nodes[4], { force: true });
  c.BoardViewport.select(nodes[5], { force: true });
  assert.equal(flushes, 0, 'boot selection never flushes synchronously');
  assert.equal(queued, 1, 'two boot selections queue only one scheduler read');
  c.wsLayoutFlush();
  assert.equal(flushes, 1, 'coalesced selection executes one board flush');
  assert.equal(c.BoardViewport.selectedKey(), 't:t5', 'the latest selection wins');
  mount();
  c.BoardViewport.select(nodes[4], { force: true });
  c.BoardViewport.select(nodes[5], { force: true });
  assert.equal(queued, 2, 'the next generation also coalesces');
  mount();
  c.BoardViewport.select(nodes[6], { force: true });
  c.wsLayoutFlush();
  assert.equal(flushes, 2, 'the ended generation cannot flush the new board');
  assert.equal(c.BoardViewport.ready(), true);
  assert.equal(c.BoardViewport.selectedKey(), 't:t6');
  assert.ok(bcol.scrollTop > 0);
});

test('binding the reset column avoids a redundant scroll write after fragment changes', () => {
  const w = world(10), { ctx: c, bcol } = w;
  bcol.scrollTop = 500;
  c.BoardViewport.reset();
  assert.equal(bcol.scrollTop, 0, 'reset cancels motion and returns to the start');
  bcol.scrollWrites.length = 0;
  c.BoardViewport.bind(bcol);
  assert.deepEqual(bcol.scrollWrites, [], 'retained column needs no second zero write');
  c.BoardViewport.reset();
  const other = { ...bcol, style: {}, scrollTop: 500, scrollTo(o) { this.scrollTop = o.top; } };
  c.BoardViewport.bind(other);
  assert.equal(other.scrollTop, 0, 'a replacement column still starts at zero');
});

for (const measured of [false, true]) {
  test('flow selection uses live geometry instead of model offsets, measured=' + measured, () => {
    const w = world(10), { ctx: c, nodes, bcol, board } = w;
    bcol.overflowY = 'visible';
    vm.runInContext(asset('wswhiteboard', 'layout-phase.js'), c);
    for (let cycle = 0; cycle < 2; cycle++) {
      c.BoardViewport.reset();
      nodes.forEach(n => board.appendChild(n));
      c.BoardViewport.bind(bcol);
      if (measured) c.BoardViewport.flush();
      nodes[4].getBoundingClientRect = () => ({ top: 1234 });
      c.swapBoot = !measured;
      assert.equal(c.BoardViewport.select(nodes[4]), true);
      c.swapBoot = false; c.wsLayoutFlush();
      assert.equal(c.BoardViewport.ready(), false, 'flow stays mounting after measurement');
      assert.equal(c.BoardViewport.free(), false);
      assert.equal(bcol.scrollTop, 1234, 'live offset wins over the estimated prefix sum, cycle=' + cycle);
      assert.notEqual(c.BoardViewport.model().cardY(4), 1234, 'fixture has differing live and model coordinates');
    }
  });
}

test('destination frame follows card Y plus relative minus offset before a held anchor', () => {
  const { ctx: c, nodes } = world(12), m = c.BoardViewport.model();
  const target = m.cardY(5) + 95 - 210;
  const input = { top: target - 60, viewH: 800, inset: 0, pending: new Map(), gen: 1, heightCache: new Map(),
    dest: { key: 't:t5', relative: 95, offset: 210 }, hold: { index: 2, cardY: 0, shift: 999 },
    nextFree: true, isFree: true, mountStart: 0, mountEnd: -1, nodes, mounted: new Set() };
  const f = c.vpComputeFrame(m, input);
  assert.equal(f.top, target); assert.equal(f.write, true); assert.equal(f.force, false);
  assert.equal(f.behavior, 'instant'); assert.equal(f.why, 'geometry');
  assert.equal(c.vpComputeFrame(m, { ...input, top: target + 0.25 }).write, false, 'epsilon suppresses writes');
  assert.equal(c.vpComputeFrame(m, { ...input, dest: { ...input.dest, key: 'gone' } }).clearDest, true);
  assert.equal(c.vpComputeFrame(m, { ...input, dest: { ...input.dest, relative: NaN } }).write, false, 'unresolved first measurement holds still');
});

test('settle() keeps scrollTop, mounted-card style.top, and minHeight before paint while deferring observer/box writes to next frame', () => {
  const w = world(12), { ctx, bcol, board, nodes } = w;
  ctx.WsBoardAnchor.select(nodes[5], { smooth: false });
  w.flushRaf();
  w.fire('scroll');
  w.flushRaf();
  assert.equal(ctx.BoardScroll.state(), 'READING');

  const cardRO = w.ros.find(r => r.observed.has(nodes[5]));
  assert.ok(cardRO, 'card ResizeObserver is attached');
  const logs = { boardVars: [], roOps: [], attrWrites: [] };
  const origSetProp = bcol.style.setProperty.bind(bcol.style);
  bcol.style.setProperty = (k, v) => {
    if (k.startsWith('--board-')) logs.boardVars.push([k, v]);
    return origSetProp(k, v);
  };
  const origObserve = cardRO.observe.bind(cardRO);
  const origUnobserve = cardRO.unobserve.bind(cardRO);
  cardRO.observe = n => { logs.roOps.push(['observe', n.id]); return origObserve(n); };
  cardRO.unobserve = n => { logs.roOps.push(['unobserve', n.id]); return origUnobserve(n); };
  for (const n of nodes) {
    const origSetAttr = n.setAttribute.bind(n);
    const origRemAttr = n.removeAttribute.bind(n);
    n.setAttribute = (k, v) => {
      if (k === 'data-wb-offwindow' || k === 'inert') logs.attrWrites.push(['set', n.id, k, v]);
      return origSetAttr(k, v);
    };
    n.removeAttribute = k => {
      if (k === 'data-wb-offwindow' || k === 'inert') logs.attrWrites.push(['del', n.id, k]);
      return origRemAttr(k);
    };
  }

  const m = ctx.BoardViewport.model();
  const beforeScroll = bcol.scrollTop;
  const beforeCard5Top = parseFloat(nodes[5].style.top);
  const beforeMinH = parseFloat(board.style.minHeight);
  const newH = nodes[2].offsetHeight + 80;
  w.fireCardResize(nodes[2], newH);
  w.flushMicrotasks();

  // Before paint: scrollTop compensation, mounted-card style.top repositioning, and minHeight expansion all landed.
  assert.equal(bcol.scrollTop, beforeScroll + 80, 'scrollTop compensated before paint');
  assert.equal(parseFloat(nodes[5].style.top), beforeCard5Top + 80, 'mounted card style.top repositioned before paint');
  assert.equal(parseFloat(board.style.minHeight), beforeMinH + 80, 'board minHeight expanded before paint');
  // Deferred: no --board-* custom properties, no RO observe/unobserve churn, no offwindow/inert attribute writes during settle.
  assert.deepEqual(logs.boardVars, [], 'anchorApplySizes deferred out of settle microtask');
  assert.deepEqual(logs.roOps, [], 'vpSyncObserved deferred out of settle microtask');
  assert.deepEqual(logs.attrWrites, [], 'offwindow/inert transitions deferred out of settle microtask');

  // Step 1's settlePostJob drains on the next rAF with no invalidate().
  w.flushRaf();
  logs.boardVars.length = 0;
  logs.roOps.length = 0;
  logs.attrWrites.length = 0;

  // Step 2: resize column and a card enough to shift the mount window; verify
  // settlePostJob itself completes ALL deferred writes WITHOUT any invalidate().
  bcol.clientHeight = 820;
  const colRO = w.ros.find(r => r.observed.has(bcol));
  assert.ok(colRO, 'column ResizeObserver is attached');
  colRO.cb([{ target: bcol, borderBoxSize: [{ inlineSize: 800, blockSize: 820 }] }]);
  w.fireCardResize(nodes[2], nodes[2].offsetHeight + 1200);
  w.flushMicrotasks();
  // During settle microtask itself, all deferred writes remain untouched.
  assert.deepEqual(logs.boardVars, [], 'anchorApplySizes still deferred during settle microtask');
  assert.deepEqual(logs.roOps, [], 'vpSyncObserved still deferred during settle microtask');
  assert.deepEqual(logs.attrWrites, [], 'offwindow/inert transitions still deferred during settle microtask');

  // Flushing rAF directly runs settlePostJob with no invalidate() call.
  w.flushRaf();
  assert.ok(logs.boardVars.some(([k, v]) => k === '--board-h' && v === '820px'), 'settlePostJob applies deferred --board-* sizes');
  assert.ok(logs.attrWrites.some(([, , k]) => k === 'data-wb-offwindow'), 'settlePostJob applies deferred offwindow transitions');
  assert.ok(logs.roOps.length > 0, 'settlePostJob runs deferred vpSyncObserved updates');
});

test('settle() defers flowPending -> applyFlow into settlePostJob on next frame', () => {
  const w = world(10), { ctx, bcol, nodes } = w;
  ctx.WsBoardAnchor.select(nodes[4], { smooth: false });
  w.flushRaf();
  w.fire('scroll');
  w.flushRaf();
  assert.equal(bcol.hasAttribute('data-board-free'), true, 'starts in free mode');

  const colRO = w.ros.find(r => r.observed.has(bcol));
  assert.ok(colRO, 'column ResizeObserver is attached');
  let flowCalls = 0;
  const origApplyFlow = ctx.BoardViewportDOM.applyFlow;
  ctx.BoardViewportDOM.applyFlow = function () { flowCalls++; return origApplyFlow.apply(this, arguments); };

  bcol.overflowY = 'visible';
  colRO.cb([{ target: bcol, borderBoxSize: [{ inlineSize: 800, blockSize: 800 }] }]);
  w.flushMicrotasks();
  assert.equal(flowCalls, 0, 'applyFlow deferred out of settle microtask');
  assert.equal(bcol.hasAttribute('data-board-free'), true, 'data-board-free stays until settlePostJob');

  w.flushRaf();
  assert.equal(flowCalls, 1, 'settlePostJob executes deferred applyFlow on next frame');
  assert.equal(bcol.hasAttribute('data-board-free'), false, 'data-board-free cleared after applyFlow');
});

test('settle() near-bottom !early growth expands minHeight before paint so scrollTop clamping works', () => {
  const w = world(10), { ctx, bcol, board, nodes } = w;
  ctx.WsBoardAnchor.select(nodes[9], { alignBottom: true, smooth: false });
  w.flushRaf();
  w.fire('scroll');
  w.flushRaf();
  const beforeScroll = bcol.scrollTop;
  const beforeMinH = parseFloat(board.style.minHeight);
  assert.ok(beforeScroll + 100 > beforeMinH - bcol.clientHeight, 'fixture exercises !early path where target exceeds old max scroll');

  const writes = [];
  const mhDesc = Object.getOwnPropertyDescriptor(board.style, 'minHeight');
  Object.defineProperty(board.style, 'minHeight', {
    configurable: true,
    get: mhDesc.get,
    set(v) { writes.push(['minHeight', parseFloat(v) || 0]); mhDesc.set(v); },
  });
  // Make scrollHeight reflect board.style.minHeight and clamp scrollTop like the browser.
  Object.defineProperty(bcol, 'scrollHeight', {
    configurable: true,
    get() { return Math.max(800, parseFloat(board.style.minHeight) || 0); },
  });
  let actualTop = beforeScroll;
  Object.defineProperty(bcol, 'scrollTop', {
    configurable: true,
    get() { return actualTop; },
    set(v) {
      writes.push(['scrollTop', v]);
      actualTop = Math.max(0, Math.min(v, Math.max(0, bcol.scrollHeight - bcol.clientHeight)));
    },
  });
  w.fireCardResize(nodes[7], nodes[7].offsetHeight + 100);
  w.flushMicrotasks();
  const minHIdx = writes.findIndex(([k, v]) => k === 'minHeight' && v === beforeMinH + 100);
  const scrollIdx = writes.findIndex(([k, v]) => k === 'scrollTop' && v === beforeScroll + 100);
  assert.ok(minHIdx >= 0, 'board minHeight expanded before paint');
  assert.ok(scrollIdx > minHIdx, 'board minHeight expanded strictly before !early scrollTop write: ' + JSON.stringify(writes));
  assert.equal(parseFloat(board.style.minHeight), beforeMinH + 100, 'board minHeight expanded before !early scrollTop write');
  assert.equal(bcol.scrollTop, beforeScroll + 100, '!early scrollTop compensation lands before paint');
});

test('post-apply unchanged-delta vpCardRO and vpColRO deliveries do not re-trigger settle()', () => {
  const w = world(10), { ctx, bcol, nodes } = w;
  ctx.WsBoardAnchor.select(nodes[4], { smooth: false });
  w.flushRaf();
  w.fire('scroll');
  w.flushRaf();

  let flushes = 0;
  const origFlush = ctx.BoardViewport.flush;
  ctx.BoardViewport.flush = function () { flushes++; return origFlush.apply(this, arguments); };

  const cardRO = w.ros.find(r => r.observed.has(nodes[4]));
  const colRO = w.ros.find(r => r.observed.has(bcol));
  assert.ok(cardRO && colRO, 'card and column observers are attached');

  // Unchanged card height (and subpixel <1px jitter) does not re-trigger settle().
  const h4 = ctx.BoardViewport.model().heights[4];
  cardRO.cb([{ target: nodes[4], borderBoxSize: [{ blockSize: h4 }] }]);
  cardRO.cb([{ target: nodes[4], borderBoxSize: [{ blockSize: h4 + 0.4 }] }]);
  w.flushMicrotasks();
  assert.equal(flushes, 0, 'unchanged card RO delta skips settle');

  // Real >=1px card height change triggers one settle, and a post-apply echo at the same height is suppressed.
  nodes[4].offsetHeight = h4 + 50;
  cardRO.cb([{ target: nodes[4], borderBoxSize: [{ blockSize: h4 + 50 }] }]);
  w.flushMicrotasks();
  assert.equal(flushes, 1, 'real card resize triggers settle');
  w.flushRaf();
  flushes = 0;
  cardRO.cb([{ target: nodes[4], borderBoxSize: [{ blockSize: h4 + 50 }] }]);
  w.flushMicrotasks();
  assert.equal(flushes, 0, 'post-apply unchanged card RO echo does not re-trigger settle');

  // Column observer seeds on first delivery and suppresses identical/subpixel post-apply deliveries.
  colRO.cb([{ target: bcol, borderBoxSize: [{ inlineSize: 500, blockSize: 800 }] }]);
  w.flushMicrotasks();
  w.flushRaf();
  flushes = 0;
  colRO.cb([{ target: bcol, borderBoxSize: [{ inlineSize: 500.3, blockSize: 799.7 }] }]);
  w.flushMicrotasks();
  assert.equal(flushes, 0, 'unchanged col RO delta skips recordViewportSizes');

  bcol.clientHeight = 840;
  colRO.cb([{ target: bcol, borderBoxSize: [{ inlineSize: 500, blockSize: 840 }] }]);
  w.flushMicrotasks();
  assert.equal(flushes, 1, 'changed col RO height triggers settle');
});

test('moved scrollend retires stale land() dest while unsignalled GEOMETRY motion preserves dest', () => {
  const w = world(10), { ctx, bcol, nodes } = w;
  for (const n of nodes) n.getClientRects = () => [n.getBoundingClientRect()];
  ctx.WsBoardAnchor.select(nodes[0], { smooth: false });
  w.flushRaf();
  assert.equal(ctx.BoardScroll.land(nodes[0], 0, false), true);
  w.flushRaf();
  assert.equal(ctx.BoardScroll.destination()?.key, 't:t0', 'land() owns destination at T0');
  assert.equal(bcol.scrollTop, 0);

  // Unsignalled scrollTop drift on a GEOMETRY frame without a scroll event
  // preserves destination ownership (board-scroll-ownership contract).
  bcol.scrollTop = 8;
  ctx.BoardViewport.invalidate(ctx.VP_DIRTY.geometry);
  w.flushRaf();
  assert.equal(ctx.BoardScroll.destination()?.key, 't:t0', 'unsignalled GEOMETRY motion preserves dest');
  assert.equal(bcol.scrollTop, 0, 'dest restores target position after unsignalled drift');

  // A scrollend carrying a >1px offset change after echo expiry enters the
  // SCROLLED final branch and must retire stale dest instead of snapping back.
  w.clock.now += 500;
  bcol.scrollTop = 600;
  w.fire('scrollend');
  w.flushRaf();
  assert.equal(ctx.BoardScroll.destination(), null, 'moved scrollend retires stale dest');
  assert.equal(bcol.scrollTop, 600, 'scrollTop stays at moved offset without snap-back');

  // A scroll event after a landed smooth glide tail moves outside 1.5px also
  // enters the SCROLLED final branch and retires stale dest.
  const targetY = ctx.BoardViewport.model().cardY(5);
  assert.equal(ctx.BoardScroll.land(nodes[5], targetY, false), true);
  w.flushRaf();
  assert.equal(ctx.BoardScroll.destination()?.key, 't:t5');
  w.clock.now += 500;
  bcol.scrollTop = 100;
  w.fire('scroll');
  w.flushRaf();
  assert.equal(ctx.BoardScroll.destination(), null, 'post-echo scroll retires stale dest');
  assert.equal(bcol.scrollTop, 100);
});

function gesturingLandWorld(opts = {}) {
  const w = require('./board-scroll-update-harness.cjs').createWorld(24);
  const c = w.c;
  w.select(7);
  const card = c.anchorCards()[7];
  const target = card.querySelector('p');
  const desc = Object.getOwnPropertyDescriptor(w.bcol, 'scrollTop');
  const shDesc = Object.getOwnPropertyDescriptor(w.bcol, 'scrollHeight');
  let clampGap = 0;
  Object.defineProperty(w.bcol, 'scrollHeight', {
    configurable: true,
    get() { return Math.max(800, shDesc.get.call(this) - clampGap); },
  });
  Object.defineProperty(w.bcol, 'scrollTop', {
    configurable: true,
    get() { return desc.get.call(this); },
    set(v) {
      const next = opts.round ? Math.round(v) : v;
      const domLimit = Math.max(0, w.bcol.scrollHeight - w.bcol.clientHeight);
      desc.set.call(this, clampGap ? Math.min(next, domLimit) : next);
    },
  });
  return Object.assign(w, {
    c, card, target,
    setClampGap(px) { clampGap = px; },
    pillClickLand(rawTargetTop) {
      // Simulate clicking a pill segment: pointerdown enters GESTURING, pointerup
      // arms the idle timer while mode remains GESTURING, then click calls land().
      w.fire('pointerdown', { button: 0, pointerId: 1 });
      w.fire('pointerup', { pointerId: 1 }, c);
      assert.equal(c.BoardScroll.state(), 'GESTURING', 'mode stays GESTURING during idle window after pointerup');
      const off = w.offset(target);
      assert.equal(c.BoardScroll.land(target, rawTargetTop, false, off), true);
      return off;
    },
  });
}

for (const splitFrames of [false, true]) {
  test(`GESTURING fractional land() preserves dest on rounded echo (${splitFrames ? 'split frames' : 'coalesced'})`, () => {
    const w = gesturingLandWorld({ round: true });
    const { c, card, target } = w;
    const off = w.offset(target);
    const fractionalTop = w.top + off - 300.40625;
    assert.ok(Math.abs(fractionalTop - Math.round(fractionalTop)) > 0.3, 'fixture writes fractional scrollTop');

    w.pillClickLand(fractionalTop);
    const roundedTop = Math.round(fractionalTop);
    assert.equal(c.BoardScroll.destination()?.key, 't:t7');
    assert.equal(w.top, roundedTop, 'browser rounds scrollTop write');
    assert.equal(c.BoardScroll.state(), 'GESTURING');

    if (splitFrames) {
      // Frame 1: scroll consumes echo while mode stays GESTURING.
      w.fire('scroll');
      w.drain();
      assert.equal(c.BoardScroll.destination()?.key, 't:t7', 'scroll echo preserves dest while GESTURING');
      assert.equal(c.BoardScroll.state(), 'GESTURING', 'still GESTURING before scrollend');
      // Frame 2: subsequent no-motion scrollend after echo consumption.
      w.fire('scrollend');
      w.drain();
      assert.equal(c.BoardScroll.destination()?.key, 't:t7', 'split still scrollend preserves dest while GESTURING');
    } else {
      w.fire('scroll');
      w.fire('scrollend');
      w.drain();
      assert.equal(c.BoardScroll.destination()?.key, 't:t7', 'coalesced rounded scroll+scrollend preserves dest while GESTURING');
    }

    const landedOffset = w.offset(target);
    assert.ok(Math.abs(landedOffset - 300.40625) <= 0.6, 'landed near requested fractional offset');

    // Late height growth above the target inside the same card must keep the target anchored.
    card.querySelector('[data-before]').h += 180;
    w.resize(card);
    w.drain();
    assert.equal(c.BoardScroll.destination()?.key, 't:t7', 'dest remains active across late height growth');
    assert.equal(w.offset(target), landedOffset, 'target stays at its exact landed offset after growth above it');
    assert.equal(w.top, roundedTop + 180, 'scrollTop compensates for growth above target');
  });
}

for (const kind of ['wheel', 'pointerdown', 'keydown']) {
  test(`fresh foreign ${kind} after land() immediately cancels dest and does not snap back`, () => {
    const w = gesturingLandWorld();
    const { c, target } = w;
    const off = w.offset(target);
    const landedTop = w.top + off - 300;
    assert.equal(c.BoardScroll.land(target, landedTop, false, off), true);
    w.drain();
    assert.equal(c.BoardScroll.destination()?.key, 't:t7');
    const before = w.top;

    if (kind === 'wheel') w.fire('wheel', { deltaY: 60 });
    else if (kind === 'pointerdown') w.fire('pointerdown', { button: 0, pointerId: 2 });
    else w.fire('keydown', { key: 'ArrowDown' }, c);

    assert.equal(c.BoardScroll.destination(), null, `${kind} immediately drops dest`);
    const movedTop = before + 120;
    w.native(movedTop);
    w.drain();
    assert.equal(c.BoardScroll.destination(), null);
    assert.equal(w.top, movedTop, `no snap-back after ${kind} + scroll`);
  });
}

test('fresh echo mismatch while GESTURING drops dest and adopts foreign scrollTop', () => {
  const w = gesturingLandWorld();
  const { c, target } = w;
  const off = w.offset(target);
  const landedTop = w.top + off - 300;

  w.pillClickLand(landedTop);
  assert.equal(c.BoardScroll.destination()?.key, 't:t7');
  assert.equal(c.BoardScroll.state(), 'GESTURING');

  // Within ECHO_MS (450ms) and IDLE_MS (280ms), move outside the 1.5px echo tolerance.
  w.advance(50);
  const foreignTop = landedTop + 40;
  w.native(foreignTop);
  w.drain();
  assert.equal(c.BoardScroll.destination(), null, 'mismatched echo while GESTURING drops dest');
  assert.equal(w.top, foreignTop, 'adopts foreign scrollTop without snap-back');
  assert.equal(c.BoardScroll.state(), 'GESTURING');
});

test('native clamp echo while GESTURING preserves dest', () => {
  const w = gesturingLandWorld();
  const { c, bcol } = w;
  const lastCard = c.anchorCards()[23];
  const lastTarget = lastCard.querySelector('p');
  const maxBefore = bcol.scrollHeight - bcol.clientHeight;
  const requestedTop = maxBefore - 20;

  // Simulate browser clamping col.scrollTop below land()'s written value while
  // still reporting the clamped max as domMax().
  w.fire('pointerdown', { button: 0, pointerId: 1 });
  w.fire('pointerup', { pointerId: 1 }, c);
  assert.equal(c.BoardScroll.state(), 'GESTURING');
  assert.equal(c.BoardScroll.land(lastTarget, requestedTop, false, w.offset(lastTarget)), true);
  assert.equal(c.BoardScroll.destination()?.key, 't:t23');

  // Shrink DOM max after writeTop so echo.top exceeds domMax by >1.5px, and
  // clamp col.scrollTop to the new domMax before firing scroll + scrollend.
  w.setClampGap(120);
  const clampedMax = bcol.scrollHeight - bcol.clientHeight;
  assert.ok(requestedTop - clampedMax > 1.5, 'clamped delta exceeds 1.5px rounding tolerance');
  w.native(clampedMax);
  w.fire('scrollend');
  w.drain();
  assert.equal(c.BoardScroll.destination()?.key, 't:t23', 'native clamp echo while GESTURING preserves dest');
  assert.equal(w.top, clampedMax, 'scrollTop remains at clamped domMax');
});
