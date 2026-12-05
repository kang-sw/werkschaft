const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const G = require('../assets/gallery.js');
const source = fs.readFileSync(require.resolve('../assets/cards-gallery-nav.js'), 'utf8');

function runtime(cards = []) {
  const reads = [], writes = [];
  const ctx = { G, cards, mountEpoch: 1, opt: {}, clock: () => ctx.now,
    now: 0, refOf: c => c.ref,
    window: { wsReadPhase: f => reads.push(f), wsWritePhase: f => writes.push(f) } };
  vm.createContext(ctx);
  vm.runInContext(source, ctx);
  return { ctx, flush() { while (reads.length) reads.shift()(); while (writes.length) writes.shift()(); } };
}

for (const axis of ['horizontal', 'vertical']) {
  function fixture(wheelDuringBlock = false) {
    const rt = runtime(), listeners = {}, calls = [];
    const dots = [0, 1, 2].map(i => ({ i, isConnected: true,
      closest: () => null, focus: opts => calls.push(['focus', i, opts.preventScroll]),
      getBoundingClientRect: () => ({ left: i * 60, right: i * 60 + 30, top: i * 60, bottom: i * 60 + 30, width: 30, height: 30 }) }));
    const rail = { scrollWidth: 180, scrollHeight: 180, clientWidth: 100, clientHeight: 100,
      scrollLeft: 0, scrollTop: 0, contains: d => dots.includes(d),
      getBoundingClientRect: () => ({ left: 0, right: 100, top: 0, bottom: 100 }),
      addEventListener: (k, f) => { listeners[k] = f; },
      removeEventListener: k => { delete listeners[k]; } };
    let active = 0, blocked = false, wheelBlocked = false;
    const nav = rt.ctx.createStripNav({ axis, railEl: rail, scrollEl: rail,
      getSlots: () => dots, getActiveIndex: () => active,
      getDotIndex: (slots, dot) => slots.indexOf(dot), getDotEl: d => d,
      matchDot: d => dots.includes(d) ? d : null,
      onActivate: d => { active = d.i; calls.push(['activate', active]); },
      onEnter: d => calls.push(['enter', d.i]), hidePreview: () => calls.push(['hide']),
      isBlocked: () => blocked,
      isWheelBlocked: wheelDuringBlock ? () => wheelBlocked : undefined });
    nav.bind();
    const event = (kind, props) => {
      let prevented = false;
      listeners[kind]({ target: dots[active], preventDefault: () => { prevented = true; }, ...props });
      return prevented;
    };
    return { ...rt, nav, rail, dots, calls, listeners, event,
      active: () => active, block: () => { blocked = true; }, blockWheel: () => { wheelBlocked = true; } };
  }

  test(`${axis}: dominant wheel direction wins over an opposite minor axis`, () => {
    const f = fixture();
    assert.equal(f.event('wheel', { deltaX: 3, deltaY: -1, deltaMode: 1 }), true);
    assert.equal(f.active(), 1);
    f.ctx.now = 200;
    f.event('wheel', { deltaX: 1, deltaY: -3, deltaMode: 1 });
    assert.equal(f.active(), 0);
    f.block();
    f.ctx.now = 400;
    assert.equal(f.event('wheel', { deltaY: 3, deltaMode: 1 }), false);
    assert.equal(f.active(), 0);
  });

  test(`${axis}: a drag can keep wheel paging while keyboard navigation remains blocked`, () => {
    const f = fixture(true);
    f.block();
    assert.equal(f.event('keydown', { key: 'End' }), false);
    assert.equal(f.active(), 0);
    assert.equal(f.event('wheel', { deltaY: 3, deltaMode: 1 }), true);
    assert.equal(f.active(), 1, 'wheel crosses pages while dragging');
    assert.equal(f.event('keydown', { key: 'Home' }), false);
    assert.equal(f.active(), 1, 'keyboard remains guarded during the drag');
    f.blockWheel();
    f.ctx.now = 200;
    assert.equal(f.event('wheel', { deltaY: 3, deltaMode: 1 }), false);
    assert.equal(f.active(), 1, 'overview or rail-pan wheel guard still wins');
  });

  test(`${axis}: orientation keys, Home/End and Enter preserve focus and reveal only the active axis`, () => {
    const f = fixture(), horizontal = axis === 'horizontal';
    assert.equal(f.event('keydown', { key: horizontal ? 'ArrowDown' : 'ArrowRight' }), false);
    assert.equal(f.active(), 0);
    assert.equal(f.event('keydown', { key: horizontal ? 'ArrowRight' : 'ArrowDown' }), true);
    assert.equal(f.active(), 1);
    f.event('keydown', { key: 'End' });
    f.flush();
    assert.equal(f.active(), 2);
    assert.equal(f.rail[horizontal ? 'scrollLeft' : 'scrollTop'], 50);
    assert.equal(f.rail[horizontal ? 'scrollTop' : 'scrollLeft'], 0);
    assert.ok(f.calls.some(c => c[0] === 'focus' && c[1] === 2 && c[2]));
    f.event('keydown', { key: 'Enter' });
    assert.ok(f.calls.some(c => c[0] === 'enter' && c[1] === 2));
    f.event('keydown', { key: 'Home' });
    assert.equal(f.active(), 0);
    assert.equal(f.event('keydown', { key: 'End', target: { closest: () => ({}), isContentEditable: true } }), false);
    assert.equal(f.active(), 0, 'editing does not navigate');
  });

  test(`${axis}: unmount invalidates a queued reveal and removes event handlers`, () => {
    const f = fixture();
    f.nav.reveal(f.dots[2]);
    f.nav.unbind();
    f.flush();
    assert.equal(f.rail.scrollLeft, 0);
    assert.equal(f.rail.scrollTop, 0);
    assert.deepEqual(Object.keys(f.listeners), []);
  });
}

function deferred() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}

test('whole-page close serializes async confirmations and preserves remaining leaves after cancellation', async () => {
  const first = deferred(), second = deferred(), enteredSecond = deferred(), calls = [];
  const cards = [
    { ref: 'c:a', k: { closing() { calls.push('ask a'); return first.promise; } }, close() { calls.push('close a'); } },
    { ref: 'c:b', k: { closing() { calls.push('ask b'); enteredSecond.resolve(); return second.promise; } }, close() { calls.push('close b'); } }
  ];
  const { ctx } = runtime(cards);
  const closing = ctx.closePageWithConfirm(['c:a', 'c:b', 't:topic'], {}, () => calls.push('immediate'), () => calls.push('remainder'));
  await Promise.resolve();
  assert.deepEqual(calls, ['ask a'], 'second prompt waits for the first answer');
  first.resolve(true);
  await enteredSecond.promise;
  assert.deepEqual(calls, ['ask a', 'close a', 'ask b']);
  second.resolve(false);
  await closing;
  assert.deepEqual(calls, ['ask a', 'close a', 'ask b'], 'cancel leaves b and the topic untouched');
});

test('pending terminal close runs once and whole-page remainder waits for all approvals', async () => {
  const answer = deferred(), completed = deferred(), calls = [];
  const { ctx } = runtime([{ ref: 'c:term', k: { closing: () => answer.promise }, close: () => calls.push('duplicate close') }]);
  ctx.closePageWithConfirm(['c:term', 't:topic'], {}, () => calls.push('immediate'), refs => { calls.push(Array.from(refs)); completed.resolve(); });
  await Promise.resolve();
  assert.deepEqual(calls, []);
  answer.resolve('pending');
  await completed.promise;
  assert.deepEqual(calls, [['t:topic']]);
});

test('a session swap during terminal confirmation cannot close matching refs in the new session', async () => {
  const answer = deferred(), entered = deferred(), calls = [];
  const { ctx } = runtime([
    { ref: 'c:term', k: { closing() { entered.resolve(); return answer.promise; } }, close: () => calls.push('old terminal') },
    { ref: 'c:next', k: { closing() { calls.push('second prompt'); } }, close: () => calls.push('second card') }
  ]);
  const closing = ctx.closePageWithConfirm(['c:term', 'c:next', 't:shared'], {}, () => calls.push('immediate'), () => calls.push('new session topic'));
  await entered.promise;
  ctx.mountEpoch++;
  ctx.cards = [{ ref: 'c:term', k: {}, close: () => calls.push('new session terminal') }];
  answer.resolve(true);
  await closing;
  assert.deepEqual(calls, [], 'stale answer cannot close cards, ask again or remove an overlapping topic');
});

test('preview controller reattachment releases old strip listeners and detach releases document Escape', () => {
  function target() {
    const listeners = new Map();
    return { listeners,
      addEventListener(k, f) { if (!listeners.has(k)) listeners.set(k, new Set()); listeners.get(k).add(f); },
      removeEventListener(k, f) { listeners.get(k)?.delete(f); },
      count() { return [...listeners.values()].reduce((n, set) => n + set.size, 0); } };
  }
  const document = target(), ctx = { document, window: {} };
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync(require.resolve('../assets/gal-rail-preview.js'), 'utf8'), ctx);
  const preview = ctx.window.WsGalPreview.createController();
  const oldRail = target(), oldDots = target(), rail = target(), dots = target();
  preview.attach({ railEl: oldRail, dotsEl: oldDots });
  assert.deepEqual([oldRail.count(), oldDots.count(), document.count()], [1, 4, 1]);
  preview.attach({ railEl: rail, dotsEl: dots });
  preview.attach({ railEl: rail, dotsEl: dots });
  assert.deepEqual([oldRail.count(), oldDots.count(), rail.count(), dots.count(), document.count()], [0, 0, 1, 4, 1], 'reattach cannot multiply hover, focus or Escape handlers');
  preview.detach();
  preview.detach();
  assert.deepEqual([rail.count(), dots.count(), document.count()], [0, 0, 0]);
});
