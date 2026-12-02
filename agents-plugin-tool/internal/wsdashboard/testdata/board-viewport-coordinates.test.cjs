'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const { createWorld } = require('./board-scroll-update-harness.cjs');
const near = (actual, expected, why) => assert.ok(Math.abs(actual - expected) <= 0.5, why + ': ' + actual + ' vs ' + expected);

test('first boot baseline survives a late resize at nonzero column and board origins', () => {
  const w = createWorld(24, { colTop: 91, clientTop: 3, boardOriginY: 47, phasedBoot: true, anchorKey: 't:t3', anchorOffset: -75 });
  const c = w.c, n = c.anchorNode('t:t3'), before = n.querySelector('p').getBoundingClientRect().top;
  n.querySelector('[data-before]').h += 64;
  w.resize(n); w.drain();
  near(n.querySelector('p').getBoundingClientRect().top, before, 'first reading reference');
});

test('snapshots are immutable and project every card by its own designated coordinate delta', () => {
  const w = createWorld(24, { colTop: 91, clientTop: 3, boardOriginY: 47 });
  const n = w.select(3), c = w.c, saved = c.boardReadingCapture(w.bcol, w.top, n.querySelector('p'));
  assert.ok(Object.isFrozen(saved), 'captured transaction snapshot is immutable');
  assert.ok(Object.isFrozen(saved.primary));
  assert.ok(Object.isFrozen(saved.primary.refs));
  const old = JSON.stringify(saved, (k, v) => ['node', 'inner'].includes(k) ? undefined : v);
  const ys = new Map(), refs = [saved.primary, ...saved.next, ...saved.previous];
  refs.forEach((r, i) => ys.set(r.node, r.y + 21 * (i + 1)));
  const projected = c.boardProjectReading(saved, ys, w.top + 17);
  refs.forEach((r, i) => {
    const next = [projected.primary, ...projected.next, ...projected.previous][i];
    near(next.offset, r.offset + 21 * (i + 1) - 17, 'own reference ' + r.key);
  });
  assert.equal(JSON.stringify(saved, (k, v) => ['node', 'inner'].includes(k) ? undefined : v), old);
  near(saved.primary.cardOffset, n.getBoundingClientRect().top - 94, 'scrollport relative offset');
  near(saved.boardOriginY, 47, 'explicit board origin');
});

test('phased boot applies measured window heights before its first observer delivery', () => {
  const w = createWorld(24, { phasedBoot: true });
  for (const n of w.c.anchorCards().slice(w.c.freeWinStart, w.c.freeWinEnd + 1)) {
    near(w.c.freeLaidH.get(n), n.actualHeight(), 'boot height');
  }
});

test('the first unchanged measured boot delivery never probes layout again', () => {
  const w = createWorld(24, { phasedBoot: true }), n = w.c.anchorCards()[0];
  w.c.freeHeightCache.clear();
  w.c.freeOnCardResize([{ target: n, borderBoxSize: [{ blockSize: w.c.freeLaidH.get(n) }] }]);
  assert.equal(w.c.freeHeightCache.get(w.c.anchorId(n)), w.c.freeLaidH.get(n), 'unchanged delivery still fills an absent memo entry');
  assert.equal(w.flushes, 0);
  assert.equal(w.stats.rect, 0);
  assert.equal(w.writes.length, 0);
  assert.equal(w.frames.size, 0);
});

for (const mode of ['ordinary', 'Overview return', 'pending transaction']) test('unchanged sizes still synchronize ' + mode + ' reading geometry', () => {
  const w = createWorld(), c = w.c, n = w.select(3), p = n.querySelector('p');
  if (mode === 'Overview return') {
    w.html.setAttribute('data-overview', ''); c.freeSuspendForOverview();
    w.html.removeAttribute('data-overview'); c.freeResumeFromOverview(); c.anchorSettle(null); w.drain();
  }
  c.BoardScroll.remember(p);
  const before = p.getBoundingClientRect().top, h = n.actualHeight();
  n.querySelector('[data-before]').h += 40;
  n.querySelector('[data-after]').h -= 40;
  if (mode === 'pending transaction') c.BoardScroll.applyGeometryDelta('render');
  c.freeOnCardResize([{ target: n, borderBoxSize: [{ blockSize: h }] }]);
  near(p.getBoundingClientRect().top, before, 'synchronous inner reading reference');
  assert.equal(c.BoardScroll.transaction(), false, 'observer settles the pending geometry before returning');
});

test('a pending transaction prevents suppression of an unchanged boot delivery', () => {
  const w = createWorld(24, { phasedBoot: true }), c = w.c, n = c.anchorCards()[0], p = n.querySelector('p');
  c.BoardScroll.remember(p);
  const before = p.getBoundingClientRect().top, h = n.actualHeight();
  n.querySelector('[data-before]').h += 40; n.querySelector('[data-after]').h -= 40;
  c.BoardScroll.applyGeometryDelta('render');
  c.freeOnCardResize([{ target: n, borderBoxSize: [{ blockSize: h }] }]);
  near(p.getBoundingClientRect().top, before, 'pending boot reference');
  assert.equal(c.BoardScroll.transaction(), false);
});

test('smooth landing keeps its projected reference through an in-flight frame transaction', () => {
  const w = createWorld(12), c = w.c; w.select(0); c.matchMedia = () => ({ matches: false });
  const n = c.anchorCards()[1]; c.anchorSelect(n, { smooth: true });
  const destination = c.freeJump.top, offset = c.freePin.offset;
  assert.equal(c.BoardScroll.state(), 'JUMPING');
  w.native(destination / 2); w.tick();
  const handle = c.BoardScroll.beginUpdate('frames');
  c.anchorCards()[0].querySelector('[data-before]').h += 180;
  w.resize(c.anchorCards()[0]); c.BoardScroll.commitUpdate(handle);
  near(w.top, destination / 2, 'native animation retains its destination until settlement');
  w.native(destination - 1); w.tick();
  assert.equal(c.BoardScroll.state(), 'JUMPING', 'the final pixel still belongs to native motion');
  w.native(destination); w.tick();
  assert.equal(c.BoardScroll.state(), 'JUMPING', 'free landing waits for the native settlement signal');
  near(w.top, destination, 'no correction before native scrollend observers run');
  w.fire('scrollend'); w.drain();
  near(w.offset(n), offset, 'projected landing reference');
  near(w.top, destination + 180, 'post-animation growth correction');
});

for (const overview of [false, true]) test('a centered requested card survives settle and geometry' + (overview ? ' after Overview' : ''), () => {
  const w = createWorld(12), c = w.c, n = c.anchorCards()[4];
  if (overview) { w.html.setAttribute('data-overview', ''); c.freeSuspendForOverview(); w.html.removeAttribute('data-overview'); c.freeResumeFromOverview(); }
  c.anchorSelect(n, { smooth: false }); w.drain(); c.BoardScroll.remember(); c.anchorSettle(null);
  const offset = w.offset(n);
  c.BoardScroll.applyGeometryDelta('render', { layout: true }); w.drain();
  assert.equal(c.anchorKey, c.anchorId(n), 'requested card retains selection while its pin is live');
  near(w.offset(n), offset, 'requested landing offset');
});

test('a hidden warm mount consumes its saved offset once at measurable reveal and keeps it through resize', () => {
  const w = createWorld(1), c = w.c, node = w.nodes[0];
  node.querySelector("[data-before]").h = 320;
  node.querySelector("[data-after]").h += 1600;
  c.BoardViewport.reset(); w.board.appendChild(node);
  c.sessionStorage.getItem = () => 't:t0';
  let takes = 0;
  c.boardOffsetTake = () => { takes++; return -138; };
  c.anchorSized.bounded = true; c.anchorSized.h = 0;
  w.bcol.clientHeight = 0; c.BoardViewport.mount(w.bcol);
  c.anchorSettle(); c.BoardViewport.ready();
  assert.equal(c.anchorKey, 't:t0', 'hidden mount retains its key');
  assert.equal(takes, 0, 'zero-height layout cannot consume the one-shot reading offset');
  w.bcol.clientHeight = 800; c.anchorSized.h = 800;
  c.BoardScroll.measure(w.top, 99200);
  const update = c.BoardScroll.beginUpdate('reveal');
  c.anchorSettle(); c.BoardViewport.ready(); c.BoardScroll.commitUpdate(update); w.drain();
  near(node.getBoundingClientRect().top - w.bcol.getBoundingClientRect().top, -138, 'revealed saved reading line');
  assert.equal(takes, 1);
  const ref = node.querySelector('p'), y = ref.getBoundingClientRect().top;
  node.querySelector('[data-before]').h += 72; w.resize(node); w.drain();
  near(ref.getBoundingClientRect().top, y, 'late size correction preserves the revealed reading line');
  c.anchorSettle(); w.drain();
  assert.equal(takes, 1, 'repeated reveal cannot consume the offset again');
});
