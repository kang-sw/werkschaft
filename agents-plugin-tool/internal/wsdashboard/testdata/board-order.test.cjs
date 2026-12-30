'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { createWorld } = require('./board-scroll-update-harness.cjs');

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
    w.fire('wb-topic-close-admission', { detail: { phase: 'start', rid: c.rid, incarnation: 'i', topic: 't3' } });
  }
  w.swap(w.input({ t3: next })); w.drain();
  assert.ok(node.isConnected && node.classList.contains('closed'));
  assert.equal(!!node.querySelector('details').open, !user);
  assert.equal(node.hasAttribute('data-wb-delay-fold'), !user);
  leave(w);
  assert.equal(!!node.querySelector('details').open, false);
  assert.equal(node.hasAttribute('data-wb-delay-fold'), false);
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
