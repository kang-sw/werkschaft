'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { createWorld, fn } = require('./board-scroll-update-harness.cjs');

function world() {
  const w = createWorld(24), c = w.c;
  c.forgetOpen = () => {};
  c.setFoldOpen = (n, v) => { n.open = v; };
  c.boardJsonSection = key => c.anchorNode('t:' + key);
  w.select(3);
  w.swap(w.input());
  w.drain();
  return w;
}

function frozenPair(json) {
  const w = createWorld(6), { c, nodes } = w;
  c.grid = null;
  c.boardQ = selector => w.board.querySelectorAll(selector);
  // Home drains child-list records before the outer viewport batch closes.
  const records = [], insert = w.board.insertBefore;
  c.anchorBoardMO.takeRecords = () => records.splice(0);
  w.board.insertBefore = (node, ref) => {
    const result = insert(node, ref);
    records.push({ type: 'childList', target: w.board });
    return result;
  };
  nodes[1].setAttribute('id', 'topic-aa');
  w.select(0);
  const first = w.input(), next = w.input();
  [next.order[0], next.order[1]] = ['t1', 't0'];
  if (json) {
    const { readAssetSource } = require('./asset-source.cjs');
    c.shell = false;
    vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), c);
    c.boardJsonActive = true;
    c.boardJsonModule = require('../../../frontend/src/board-json.ts');
    c.boardJsonAppliedShell = '';
    for (const input of [first, next]) {
      Object.assign(input, { boardJson: true, shellHTML: '', projections: {}, hashes: Object.fromEntries(input.order.map(key => [key, 'r1'])) });
    }
    c.boardRendered = first;
    c.boardLatest = { hash: 'first', html: first };
    c.boardJsonInput = next;
    c.boardJsonOrderDirty = true;
    next.rev = 'next';
  } else {
    w.swap(first); w.drain();
  }
  c.applyRegions([{ name: 'board', hash: 'next', html: next }]);
  w.drain();
  assert.ok(c.boardRendered.presentation.reorder);
  assert.ok(nodes[0].nextSibling === nodes[1]);
  return w;
}

for (const json of [false, true]) for (const home of [false, true]) {
  test((home ? 'Home' : 'topic jump') + ' reconciles a still-visible pair before lookup, JSON=' + json, () => {
    const w = frozenPair(json), { c, nodes } = w;
    c.boardApplyPending();
    w.fire('visibilitychange'); w.drain();
    assert.ok(nodes[0].nextSibling === nodes[1], 'passive return keeps the order');
    const lookup = c.$;
    let looked = false;
    c.$ = id => {
      if (id === 'topic-aa') {
        assert.ok(nodes[1].nextSibling === nodes[0], 'ordered at target lookup');
        looked = true;
      }
      return lookup(id);
    };
    w.resetStats();
    if (home) c.wbPill.home();
    else {
      assert.ok(c.boardJump('topic-aa') === nodes[1]);
      assert.ok(looked);
    }
    assert.equal(c.BoardViewport.selectedKey(), 't:t1');
    assert.equal(c.boardRendered.presentation, undefined);
    assert.ok(nodes[1].nextSibling === nodes[0]);
    const landed = w.offset(nodes[1]), writes = w.writes.length;
    w.fire('scroll'); w.drain();
    assert.equal(w.offset(nodes[1]), landed);
    assert.equal(w.writes.length, writes);
    assert.ok(writes <= 1, JSON.stringify(w.writes));
    assert.ok(c.WsBoardAnchor.captureOrder().has('t0'));
    if (json) assert.ok(!w.log.includes('morph'));
    const again = w.input();
    [again.order[0], again.order[1]] = ['t0', 't1'];
    if (json) {
      c.boardJsonInput = Object.assign({}, c.boardJsonInput, { order: again.order, rev: 'again' });
      c.boardJsonOrderDirty = true;
    }
    w.swap(json ? c.boardJsonInput : again, 'again'); w.drain();
    assert.ok(nodes[1].nextSibling === nodes[0], 'freeze resumes at the destination');
    assert.ok(c.boardRendered.presentation.reorder);
    assert.equal(w.stats.finalReads, 0);
  });
}

for (const action of ['click', 'Home', 'ArrowDown', 'wheel', 'drag']) test('dial ' + action + ' respects the order gate', () => {
  const w = frozenPair(false), { c, nodes } = w;
  const dial = w.el('div'), dot = w.el('button', { cls: ['d-board-dial-dot'], attrs: { 'data-idx': '1' } });
  const handlers = {};
  dial.addEventListener = (name, handler) => { handlers[name] = handler; };
  Object.assign(c, { dialCards: c.anchorCards(), dialActive: 0, dialSwallowClick: false, dialWheel: null,
    dialDots: [], dialWinStart: 0, dialScrub: null, dialEl: dial, DIAL_MAX: 18, DIAL_SCRUB_STEP: 16,
    boardDialMark() {}, boardDialSync() {}, dialHideTip() {}, virtualReconcile() {} });
  for (const name of ['dialBindEvents', 'dialFlushScrubFrame', 'dialEndScrub']) {
    vm.runInContext(fn('dashboard-board-dial.js', name), c);
  }
  c.dialBindEvents(dial);
  const event = { target: dot, key: action, deltaY: 120, pointerId: 7, clientY: 0, preventDefault() {} };
  if (action === 'drag') {
    handlers.pointerdown({ ...event, target: dial });
    w.fire('pointermove', { ...event, clientY: 16 });
    w.fire('pointerup', event);
    handlers.click(event);
  } else if (action === 'click' || action === 'wheel') handlers[action](event);
  else handlers.keydown(event);
  w.drain();
  assert.equal(c.BoardViewport.selectedKey(), 't:t1');
  if (action === 'wheel' || action === 'drag') assert.ok(nodes[0].nextSibling === nodes[1]);
  else assert.ok(nodes[1].nextSibling === nodes[0]);
});

for (const guard of ['selection', 'focus', 'IME']) test('Home moves around ' + guard + ' without moveBefore', () => {
  const w = frozenPair(false), { c, board, nodes } = w;
  board.moveBefore = undefined;
  const editor = w.el('textarea');
  editor.value = 'unsent'; editor.defaultValue = '';
  nodes[1].appendChild(editor);
  if (guard === 'focus') editor.focus();
  if (guard === 'IME') c.virtualComposing = new WeakRef(editor);
  if (guard === 'selection') c.WsBoardSelection = { activeIn: box => box.contains(editor), collectFrameTopics() {}, frameActive: () => false };
  const insert = board.insertBefore, moved = [];
  board.insertBefore = (n, ref) => { moved.push(n); return insert(n, ref); };
  c.wbPill.home(); w.drain();
  assert.ok(nodes[1].nextSibling === nodes[0]);
  assert.ok(!moved.includes(nodes[1]));
  assert.equal(editor.value, 'unsent');
  assert.ok(editor.isConnected);
});

for (const home of [false, true]) test((home ? 'Home' : 'topic jump') + ' skips the intermediate reading correction', () => {
  const w = world(), { c, nodes } = w;
  c.grid = null;
  c.boardQ = selector => w.board.querySelectorAll(selector);
  nodes[4].setAttribute('id', 'topic-aa');
  const next = w.input();
  [next.order[3], next.order[4]] = ['t4', 't3'];
  w.swap(next, 'next'); w.drain();
  assert.ok(w.top > 0 && c.boardRendered.presentation.reorder);
  w.resetStats();
  if (home) c.wbPill.home();
  else c.boardJump('topic-aa');
  assert.ok(nodes[4].nextSibling === nodes[3]);
  assert.equal(c.BoardViewport.selectedKey(), home ? 't:t0' : 't:t4');
  const top = w.top;
  w.fire('scroll'); w.drain();
  assert.equal(w.top, top);
  assert.ok(w.writes.length <= 1 && w.writes.every(write => write.why === 'jump'), JSON.stringify(w.writes));
});

test('order capture retries a spent read pass once and leaves no stale probe', () => {
  const w = world(), { c } = w;
  const visible = c.boardOrderVisible, phases = [];
  let now = 0;
  c.performance.now = () => now;
  c.boardOrderVisible = probes => {
    phases.push(c.wsLayoutScheduler.phase());
    return visible(probes);
  };
  c.wsReadPhase(() => { now += 100; });
  assert.ok(c.WsBoardAnchor.captureOrder().has('t3'));
  w.drain();
  assert.deepEqual(phases, ['read']);
});

test('order release coalesces in the write phase and yields to a newer board input', () => {
  const { c } = frozenPair(false);
  const phases = [];
  c.boardOrderVisible = () => {
    phases.push(c.wsLayoutScheduler.phase());
    return new Map();
  };
  c.queueRegionApply = () => phases.push(c.wsLayoutScheduler.phase());
  c.boardOrderCheck();
  c.boardOrderCheck();
  c.wsLayoutScheduler.flush();
  assert.deepEqual(phases, ['read', 'write']);
  c.wsWritePhase(() => c.pendingRegions.set('board', {}));
  c.boardOrderCheck();
  c.wsLayoutScheduler.flush();
  assert.deepEqual(phases, ['read', 'write', 'read']);
});

function leave(w) {
  w.fire('wheel', { deltaY: 800 });
  w.native(3500);
  w.drain();
  w.advance(281);
  w.drain();
}

for (const connected of [false, true]) test('visible block resists a permutation and insertion until exit, moveBefore=' + connected, () => {
  const w = world(), c = w.c, board = w.board;
  if (!connected) board.moveBefore = undefined;
  const visible = c.WsBoardAnchor.captureOrder();
  assert.ok(visible.size >= 2);
  const [a, b] = visible.keys();
  const next = w.input();
  next.order.splice(next.order.indexOf(a), 2, b, 'fresh', a);
  next.topics.fresh = w.createCard('fresh');
  const moved = [], insert = board.insertBefore;
  board.insertBefore = (node, ref) => { moved.push(node); return insert(node, ref); };
  w.swap(next); w.drain();
  assert.equal(c.boardLatest.html, next);
  assert.equal(visible.get(a).nextSibling, visible.get(b));
  assert.ok([...visible.values()].every(n => !moved.includes(n)));
  assert.ok(c.boardRendered.presentation.reorder);
  assert.equal(w.stats.finalReads, 0);
  leave(w);
  assert.equal(c.boardRendered.presentation, undefined);
  assert.equal(visible.get(b).nextSibling.getAttribute('data-topic'), 'fresh');
  assert.equal(visible.get(b).nextSibling.nextSibling, visible.get(a));
});

test('visible departure survives an intervening return, then waits for an offscreen editor', () => {
  const w = world(), c = w.c, node = w.nodes[3];
  const all = w.input(), absent = w.input({}, all.order.filter(k => k !== 't3'));
  w.swap(absent); w.drain();
  assert.ok(node.isConnected);
  assert.equal(c.boardLatest.html.topics.t3, undefined);
  assert.ok(c.boardRendered.presentation.missing.has('t3'));
  w.swap(all); w.drain();
  assert.ok(node.isConnected);
  assert.equal(c.boardRendered.presentation, undefined);
  w.swap(absent); w.drain();
  const editor = w.el('textarea');
  editor.defaultValue = '';
  node.appendChild(editor); editor.focus();
  leave(w);
  assert.ok(node.isConnected);
  assert.equal(c.boardPending.t3, 'edit');
  c.doc.activeElement = c.doc.body;
  w.fire('focusout', {}, editor); w.drain();
  assert.equal(node.isConnected, false);
});

for (const user of [false, true]) test('close retains the section and folds at admission only for a user, user=' + user, () => {
  const w = world(), c = w.c, node = w.nodes[3];
  const detail = w.el('details', { attrs: { 'data-key': 'body' } });
  node.appendChild(detail); detail.open = true;
  const next = w.createCard('t3', false, 'closed');
  next.classList.add('closed');
  next.appendChild(detail.cloneNode(true));
  if (user) {
    c.boardIncarnation = 'i';
    const attempt = {};
    for (const phase of ['start', 'confirmed']) {
      w.fire('wb-topic-close-admission', { detail: { phase, rid: c.rid, incarnation: 'i', topic: 't3', attempt } });
    }
    c.restoreOpen = n => { if (n.querySelector('details')) n.querySelector('details').open = true; };
  }
  w.swap(w.input({ t3: next })); w.drain();
  assert.ok(node.isConnected && node.classList.contains('closed'));
  assert.equal(!!node.querySelector('details').open, !user);
  assert.equal(node.hasAttribute('data-wb-delay-fold'), !user);
  leave(w);
  assert.equal(!!node.querySelector('details').open, false);
  assert.equal(node.hasAttribute('data-wb-delay-fold'), false);
});

for (const result of ['confirmed', 'cancel', 'reopened']) test('stream close before POST ' + result, () => {
  const w = world(), { c } = w, node = w.nodes[3];
  c.boardIncarnation = 'i';
  const attempt = {};
  const signal = phase => w.fire('wb-topic-close-admission', { detail: { phase, rid: c.rid, incarnation: 'i', topic: 't3', attempt } });
  const detail = w.el('details', { attrs: { 'data-key': 'body' } });
  node.appendChild(detail); detail.open = true;
  const next = w.createCard('t3', false, 'closed');
  next.classList.add('closed');
  next.appendChild(detail.cloneNode(true));
  signal('start');
  w.swap(w.input({ t3: next })); w.drain();
  assert.ok(node.classList.contains('closed') && node.querySelector('details').open);
  if (result === 'reopened') {
    const reopened = w.createCard('t3', false, 'reopened');
    reopened.appendChild(detail.cloneNode(true));
    w.swap(w.input({ t3: reopened }), 'reopened'); w.drain();
    node.querySelector('details').open = true;
  }
  if (result === 'cancel') signal('cancel');
  signal('confirmed'); w.drain();
  assert.equal(c.boardUserCloses.size, 0);
  assert.equal(node.querySelector('details').open, result !== 'confirmed');
  if (result === 'reopened') {
    w.swap(w.input({ t3: next }), 'agent'); w.drain();
    assert.ok(node.classList.contains('closed') && node.querySelector('details').open);
  }
  leave(w);
  assert.equal(node.querySelector('details').open, false);
});

for (const guard of ['selection', 'IME', 'draft']) test('offscreen fold waits through ' + guard, () => {
  const w = world(), c = w.c, node = w.nodes[3];
  const detail = w.el('details', { attrs: { 'data-key': 'body' } });
  node.appendChild(detail); detail.open = true;
  const next = w.createCard('t3', false, 'closed');
  next.classList.add('closed');
  next.appendChild(detail.cloneNode(true));
  w.swap(w.input({ t3: next })); w.drain();
  const editor = w.el('textarea');
  editor.defaultValue = '';
  node.appendChild(editor);
  if (guard === 'draft') editor.value = 'unsent';
  if (guard === 'selection') c.WsBoardSelection = { activeIn: box => box.contains(editor), collectFrameTopics() {}, frameActive: () => false };
  if (guard === 'IME') c.virtualComposing = new WeakRef(editor);
  leave(w);
  assert.ok(node.querySelector('details').open);
  assert.equal(c.boardPending.t3, guard === 'selection' ? 'selection' : 'edit');
  if (guard === 'selection') {
    c.WsBoardSelection = null;
    c.boardSelectionReleased();
  } else {
    editor.value = '';
    c.virtualComposing = null;
    w.fire(guard === 'IME' ? 'compositionend' : 'input', {}, editor);
  }
  w.drain();
  assert.equal(c.boardPending.t3, undefined);
  assert.equal(node.querySelector('details').open, false);
});

test('a fixed panel keeps its offscreen owner viewed until dismissal', () => {
  const w = world(), { c, board, nodes } = w, section = nodes[23];
  assert.ok(!c.BoardViewport.mountedSet().has(section));
  c.doc.documentElement.setAttribute('data-board-max', '');
  section.setAttribute('data-has-panel-max', '');
  section.removeAttribute('data-wb-offwindow');
  const absent = w.input({}, w.input().order.filter(k => k !== 't23'));
  w.swap(absent); w.drain();
  assert.ok(section.isConnected && c.boardRendered.presentation.missing.has('t23'));
  assert.ok(board.contains(section));
  section.removeAttribute('data-has-panel-max');
  c.doc.documentElement.removeAttribute('data-board-max');
  c.anchorRecordsChanged([{ type: 'attributes', target: section, attributeName: 'data-has-panel-max' }]);
  w.drain();
  assert.equal(section.isConnected, false);
});

test('Overview excludes the covered board, keeps only its preview live and releases before showing', () => {
  const w = world(), c = w.c;
  const order = w.input();
  [order.order[3], order.order[4]] = [order.order[4], order.order[3]];
  w.swap(order); w.drain();
  assert.ok(c.boardRendered.presentation.reorder);
  let preview = w.nodes[3];
  c.WsOverview = { holding: () => true, previewNode: () => preview };
  assert.deepEqual([...c.WsBoardAnchor.captureOrder().keys()], ['t3']);
  preview = null;
  assert.equal(c.WsBoardAnchor.captureOrder().size, 0);
  c.wbPill.beforeBoardShow();
  assert.equal(w.nodes[4].nextSibling, w.nodes[3]);
  assert.equal(c.boardRendered.presentation, undefined);
});

test('document flow and docked bodies use their own real overlap even without the free canvas', () => {
  const w = world(), c = w.c, docked = w.createCard('docked');
  w.bcol.classList.add('dgrid', 'board');
  c.BoardViewport.free = () => false;
  const pane = w.el('div', { cls: ['gal-pbody'], clientHeight: 400, offsetHeight: 400 });
  docked.appendChild(pane); w.aux.appendChild(docked);
  docked.querySelector = selector => selector === ':scope > .gal-pbody' ? pane : null;
  c.WsCards.docked = () => [docked];
  pane.getBoundingClientRect = () => ({ left: 0, top: 0, right: 300, bottom: 400 });
  docked.getBoundingClientRect = () => ({ left: 0, top: 399, right: 300, bottom: 500 });
  const band = c.WsBoardAnchor.captureOrder();
  assert.ok(band.has('t3') && band.has('t4'));
  assert.ok(band.has('docked'));
  docked.getBoundingClientRect = () => ({ left: 0, top: 400, right: 300, bottom: 500 });
  assert.ok(!c.WsBoardAnchor.captureOrder().has('docked'));
});
