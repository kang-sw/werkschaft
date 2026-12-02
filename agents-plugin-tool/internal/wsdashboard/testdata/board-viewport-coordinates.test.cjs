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
