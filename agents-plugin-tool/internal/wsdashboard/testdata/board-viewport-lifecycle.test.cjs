'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const vm = require('node:vm');
const { createWorld, fn } = require('./board-scroll-update-harness.cjs');

function reset(w) {
  const c = w.c;
  Object.assign(c, {
    resetSessionDoc() {}, resetSessionComposer() {}, resetSessionCommands() {}, resetSessionState() {},
    resetBoardCards() {
      assert.ok(w.board.contains(w.nodes[0]), 'unmount sees the old card nodes');
      w.board.inert = true;
    },
  });
  vm.runInContext(fn('dashboard-session-reset.js', 'resetSession'), c);
  c.resetSession();
}

test('reset atomically tears down free outputs after unmount and retains the toolbar', () => {
  const w = createWorld(), c = w.c;
  w.select(3);
  const bar = w.el('div', { cls: ['board-toolbar'] });
  w.board.insertBefore(bar, w.board.firstChild);
  c.WsCards.toolbar = () => bar;
  const cards = c.anchorCards().slice(), handle = c.BoardScroll.beginUpdate('board');
  assert.ok(w.bcol.hasAttribute('data-board-free'));
  reset(w);
  assert.equal(w.bcol.hasAttribute('data-board-free'), false);
  assert.equal(w.board.style.minHeight, '');
  assert.equal(w.top, 0);
  assert.deepEqual(w.board.children, [bar]);
  assert.ok(bar.isConnected, 'toolbar never detaches during reset');
  for (const n of cards) {
    assert.equal(n.style.top, '');
    assert.equal(n.hasAttribute('data-wb-offwindow'), false);
    assert.equal(n.hasAttribute('inert'), false);
  }
  assert.equal(c.virtualStore.size, 0);
  const count = w.writes.length;
  c.BoardScroll.commitUpdate(handle);
  c.BoardViewport.reset();
  w.drain(); w.advance(3000); w.drain();
  assert.equal(w.writes.length, count, 'stale handle and repeated reset are no-ops');
  assert.equal(c.BoardViewport.phase(), 'RESET');
  assert.ok(w.observers.every(o => o.targets.size === 0));
  assert.ok(w.mutations.every(o => o.targets.size === 0));
});

test('mount binds the new anchor key and height cache before synchronous history', () => {
  const w = createWorld(), c = w.c, cache = new Map([['t:t0', 701]]);
  c.location.pathname = '/s/B';
  c.boardHeightCache = () => cache;
  let keep = false;
  Object.assign(c, { cardBoard: null, swapStep: (op, f) => op === 'bootBoard' ? f() : undefined,
    wbForm() {
      assert.equal(c.ANCHOR_STORE, 'ws.dashboard.board-card./s/B');
      assert.equal(c.freeHeightCache, cache);
      assert.equal(c.BoardViewport.phase(), 'MOUNTING');
      assert.equal(w.bcol.wbScrollOwner, true);
      c.kit.keep(w.nodes[0]); keep = true;
    }, boardRestoreReload() {},
  });
  vm.runInContext(fn('dashboard-lifecycle.js', 'bootSession'), c);
  c.bootSession();
  assert.equal(keep, true);
});

test('generation guards reject callbacks queued by an ended mount', () => {
  const w = createWorld(), ctl = w.c.BoardViewport;
  assert.ok(ctl, 'session viewport controller exists');
  let fired = 0;
  const stale = ctl.guard(() => fired++), generation = ctl.generation();
  reset(w);
  stale();
  assert.equal(fired, 0);
  assert.ok(ctl.generation() > generation);
  ctl.mount(w.bcol);
  stale(); ctl.guard(() => fired++)();
  assert.equal(fired, 1);
});

test('reset cancels tracked callbacks and old observer deliveries cannot affect the next mount', () => {
  const w = createWorld(), c = w.c, oldResize = w.observers.map(o => o.cb), oldMutate = w.mutations.map(o => o.cb);
  c.BoardViewport.raf(() => assert.fail('ended frame'));
  c.BoardViewport.timeout(() => assert.fail('ended timer'), 7);
  reset(w);
  c.BoardViewport.mount(w.bcol);
  const writes = w.writes.length;
  oldResize.forEach(cb => cb([{ target: w.nodes[0], borderBoxSize: [{ blockSize: 900 }], contentRect: { width: 800, height: 900 } }]));
  oldMutate.forEach(cb => cb([{ target: w.nodes[0], type: 'childList' }]));
  w.drain(); w.advance(3000); w.drain();
  assert.equal(w.writes.length, writes);
  assert.equal(c.freeHeightCache.size, 0);
});

test('a bounded cold mount remains suspended until it has a real viewport', () => {
  const w = createWorld(), c = w.c;
  c.anchorSized.bounded = true; c.anchorSized.h = 0;
  c.BoardViewport.ready();
  assert.equal(c.BoardViewport.phase(), 'SUSPENDED');
  c.anchorSized.h = 844;
  c.BoardViewport.ready();
  assert.equal(c.BoardViewport.phase(), 'READY');
});

test('swap restore omits unchanged document scroll writes but still restores displacement', () => {
  for (const initial of [0, 17]) {
    const w = createWorld(), c = w.c;
    let top = initial, writes = 0;
    c.doc.scrollingElement = { get scrollTop() { return top; }, set scrollTop(v) { top = v; writes++; } };
    Object.assign(c, { shell: false, swapBoot: true, PANES: [], paneScroll: {},
      sessionViews: () => [{ page: c.location.pathname, panes: {}, top: 0, board: [] }],
      restoreSessionConversation() {}, sessionBoardReloadPending: () => false,
    });
    for (const n of ['placeSessionScroll', 'restoreSessionView']) vm.runInContext(fn('dashboard-session-view.js', n), c);
    c.restoreSessionView(); c.wsLayoutFlush();
    assert.equal(top, 0);
    assert.equal(writes, initial ? 1 : 0, 'only a displaced document needs a native write');
  }
});
