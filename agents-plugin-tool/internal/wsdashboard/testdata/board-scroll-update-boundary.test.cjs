'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { createWorld, fn } = require('./board-scroll-update-harness.cjs');

function reading(count = 24, at = 3, options) {
  const w = createWorld(count, options), card = w.select(at), ref = card.querySelector('p');
  w.fire('wheel', { deltaY: 20 }); w.native(ref.actualY() - 20); w.drain(); w.advance(281); w.drain();
  w.resetStats(); w.c.BoardScroll.remember(ref);
  return Object.assign(w, { card, ref, before: w.offset(ref) });
}
function stable(w, node = w.ref, expected = w.before) {
  assert.ok(Math.abs(w.offset(node) - expected) <= 1, 'reading offset ' + w.offset(node) + ' differs from ' + expected);
  assert.ok(w.writes.length <= 1, 'one composed correction per frame batch: ' + JSON.stringify(w.writes));
  assert.equal(w.stats.finalReads, 0, 'no geometry reads in the scheduler final write phase');
}
function beforeNode(w) { return w.card.querySelector('[data-before]'); }
function dirty(w, source = 'test', layout = false) { w.c.BoardScroll.applyGeometryDelta(source, { layout }); }

test('nested handles close synchronously, frame settlement waits for depth zero, sequential handles retain the first capture', () => {
  const w = reading(), b = w.c.BoardScroll;
  const a = b.beginUpdate('outer', w.ref, w.before), z = b.beginUpdate('history');
  beforeNode(w).h += 30; dirty(w);
  b.commitUpdate(z); w.tick();
  assert.equal(b.keeping(), b); assert.equal(w.writes.length, 0);
  b.commitUpdate(a); assert.equal(b.keeping(), null); assert.equal(w.writes.length, 0, 'depth close does not settle');
  const sequential = b.beginUpdate('second'); beforeNode(w).h += 25; dirty(w); b.commitUpdate(sequential);
  assert.equal(w.stats.captures, 1, 'nested and sequential updates share the pre-mutation capture');
  w.tick(); stable(w); assert.equal(w.writes.length, 1); assert.equal(w.frames.size, 0);
  const count = w.writes.length; b.commitUpdate(a); b.commitUpdate(z); w.drain(); assert.equal(w.writes.length, count);
});

test('shipped swap captures before morph and joins nested history and multiple regions into one layout/correction', () => {
  const w = reading(), c = w.c, b = c.BoardScroll;
  const orig = c.morphBoard;
  c.morphBoard = (...args) => {
    assert.ok(w.log.includes('capture'), 'capture precedes all mutation');
    const k = c.kit.keep(w.ref, { scroller: w.bcol });
    const result = orig(...args); beforeNode(w).h += 45; k.apply(); k.end(); return result;
  };
  const next = w.input({ t0: w.createCard('t0', false, 'r2') });
  w.swap(next, 'batch-a'); w.swap(w.input({ t9: w.createCard('t9', false, 'r3') }), 'batch-b');
  c.swap('aux', 'aux-hash', '<p>auxiliary</p>');
  assert.equal(b.keeping(), null, 'swap closes every history handle');
  assert.equal(w.writes.length, 0, 'outer restore waits for layout');
  w.tick(); stable(w); assert.equal(w.writes.length, 1); assert.equal(w.stats.layouts, 1);
  assert.ok(w.log.indexOf('capture') < w.log.indexOf('morph'));
  assert.ok(w.log.indexOf('layout') < w.log.findIndex(x => x.startsWith('outer:')));
  assert.equal(w.board.getAttribute('data-h'), 'batch-b'); assert.equal(w.aux.getAttribute('data-h'), 'aux-hash');
  const count = w.writes.length; w.swap(w.input(), 'batch-b'); w.drain(); assert.equal(w.writes.length, count, 'duplicate hash is inert');
});

for (const format of ['full', 'keyed']) for (const end of ['scrollend', 'quiet']) {
  test(format + ' swap admits every update during wheel momentum at the first-card boundary; settles by ' + end, () => {
    const w = reading(30, 1), c = w.c;
    w.fire('wheel', { deltaY: -60 });
    const top = w.top, runway = w.board.style.minHeight;
    for (const rev of ['r2', 'r3']) {
      const replacement = w.createCard('t9', false, rev), next = w.input({ t9: replacement });
      const offered = format === 'full' ? next.order.map(k => next.topics[k].outerHTML).join('') : c.boardInputPatch(c.boardLatest?.html || w.input(), { hash: rev, order: next.order, topics: [{ key: 't9', hash: rev, html: replacement.outerHTML }] });
      assert.ok(offered); w.swap(offered, rev); w.drain(); w.advance(160);
      assert.equal(w.board.querySelector('[data-topic="t9"]').getAttribute('data-th'), rev, 'latest admitted bytes');
      assert.equal(w.board.getAttribute('data-h'), rev); assert.equal(w.top, top); assert.equal(w.writes.length, 0);
      assert.equal(w.board.style.minHeight, runway, 'no momentum runway shrink');
      for (const n of c.anchorCards().slice(c.freeWinStart, c.freeWinEnd + 1)) assert.ok(Number.isFinite(parseFloat(n.style.top)), 'visible card positioned');
      w.fire('wheel', { deltaY: -10 });
    }
    beforeNode(w).h += 37; dirty(w, 'late-content'); w.drain();
    if (end === 'scrollend') w.fire('scrollend'); else w.advance(281);
    w.drain(); stable(w); assert.equal(w.writes.length, 1);
    assert.equal(c.boardLatest.hash, 'r3'); assert.equal(c.anchorCards().length, 30);
    assert.equal(new Set(c.anchorCards().map(c.anchorId)).size, 30, 'no duplicate or dropped cards');
  });
}

test('user movement between begin and commit keeps displacement and compensates only residual content drift', () => {
  const w = reading(), b = w.c.BoardScroll, top = w.top, h = b.beginUpdate('takeover');
  beforeNode(w).h += 80; dirty(w);
  w.fire('wheel', { deltaY: 60 }); w.native(top + 60); w.tick(); b.commitUpdate(h); w.drain();
  assert.equal(w.top, top + 60); assert.equal(w.writes.length, 0);
  w.advance(281); w.drain(); stable(w, w.ref, w.before - 60); assert.equal(w.top, top + 140);
});

test('navigation between a scheduled read and final write invalidates the older geometry plan', () => {
  const w = reading(), b = w.c.BoardScroll, h = b.beginUpdate('stale-plan');
  beforeNode(w).h += 75; dirty(w); b.commitUpdate(h);
  const destination = w.top + 400;
  w.c.wsWritePhase(() => b.jump(destination, { knownTop: w.top, max: 100000, pin: false }));
  w.drain(); assert.equal(w.top, destination, 'a measured old batch cannot overwrite newer navigation');
  assert.equal(w.writes.length, 1, 'only the explicit destination is written');
  assert.equal(w.stats.finalReads, 0);
});

test('a new visible topic is admitted and positioned during momentum while correction waits', () => {
  const w = reading(), c = w.c;
  w.fire('wheel', { deltaY: 20 });
  const next = w.input(), fresh = w.createCard('inserted', false, 'new');
  next.topics.inserted = fresh; next.order.splice(3, 0, 'inserted');
  const top = w.top; w.swap(next); w.drain();
  const live = w.board.querySelector('[data-topic="inserted"]'); assert.ok(live);
  assert.ok(Number.isFinite(parseFloat(live.style.top)), 'visible admission receives designated Y before gesture settle');
  assert.ok(c.freePos.has(live)); assert.equal(w.top, top); assert.equal(w.writes.length, 0);
  w.advance(281); w.drain(); stable(w);
});

test('explicit staged visible replacement gets coordinates during momentum without dropping latest content', () => {
  const w = reading(), c = w.c;
  w.swap(w.input()); w.drain(); w.resetStats();
  w.fire('wheel', { deltaY: 10 });
  w.swap(w.input({ t3: w.createCard('t3', false, 'replace-visible') }));
  assert.ok(c.boardPending.t3, 'visible external update is staged first');
  c.boardFlushViewed(true); w.drain();
  const live = w.board.querySelector('[data-topic="t3"]');
  assert.equal(live.getAttribute('data-th'), 'replace-visible');
  assert.ok(Number.isFinite(parseFloat(live.style.top)), 'admitted replacement is positioned while gesturing');
  assert.ok(c.freePos.has(live)); assert.equal(w.writes.length, 0);
  w.advance(281); w.drain(); stable(w, live.querySelector('p'));
});

test('smooth travel retains admitted height work; replacement navigation retires stale destinations', () => {
  const w = reading(), b = w.c.BoardScroll;
  b.jump(w.top + 200, { behavior: 'smooth' }); w.writes.length = 0;
  const h = b.beginUpdate('during-jump'); beforeNode(w).h += 90; dirty(w); b.commitUpdate(h); w.drain();
  assert.equal(w.writes.length, 0); assert.equal(b.state(), 'JUMPING');
  const destination = w.top + 450; b.jump(destination, { pin: false }); w.drain();
  assert.equal(w.top, destination); const count = w.writes.length;
  b.commitUpdate(h); w.advance(2200); w.drain(); assert.equal(w.top, destination); assert.equal(w.writes.length, count);
  assert.equal(w.frames.size, 0); assert.equal(w.timers.size, 0);
});

test('reset invalidates open tokens, queued reads/writes and old observer deliveries', () => {
  const w = reading(), b = w.c.BoardScroll, token = b.beginUpdate('old-session');
  beforeNode(w).h += 100; dirty(w); b.commitUpdate(token);
  b.dispose(); w.c.lpReset(); b.bind(w.bcol); b.measure(40, 100000); w.native(40); w.drain(); w.advance(281); w.drain(); w.resetStats();
  b.commitUpdate(token); w.advance(5000); w.drain();
  assert.equal(w.top, 40); assert.equal(w.writes.length, 0); assert.equal(b.keeping(), null);
  assert.equal(w.timers.size, 0); assert.equal(w.frames.size, 0);
});

for (const age of [0, 1801]) for (const place of ['above', 'inside', 'below']) {
  test('real height messages at age ' + age + 'ms, ' + place + ' the reading point, duplicate card RO is inert', () => {
    const w = reading(), c = w.c;
    const container = place === 'above' ? c.anchorCards()[2] : place === 'inside' ? beforeNode(w) : w.card.querySelector('[data-after]');
    const f = w.frame(container); c.freeOnCardResize([{ target: place === 'above' ? container : w.card, borderBoxSize: [{ blockSize: (place === 'above' ? container : w.card).actualHeight() }] }]); w.drain();
    // Establish the pre-change baseline after inserting the frame.
    c.BoardScroll.remember(w.ref); const offset = w.offset(w.ref); w.advance(age); w.drain(); w.resetStats();
    w.height(f, 140); w.height(f, 180); assert.equal(f.style.height, '40px', 'messages batch heights');
    w.tick(); w.drain();
    assert.equal(f.style.height, '180px'); stable(w, w.ref, offset);
    assert.equal(w.writes.length, place === 'below' ? 0 : 1);
    const count = w.writes.length; w.resize(place === 'above' ? container : w.card); w.drain();
    assert.equal(w.writes.length, count, 'frame report plus card observer never doubles the drift');
    assert.equal(w.frames.size, 0);
  });
}

test('RO-only correction finishes before callback return and its scheduled rAF is inert', () => {
  const w = reading(), above = w.c.anchorCards()[2], top = w.top;
  above.h += 100; w.resize(above);
  assert.equal(w.top, top + 100, 'no painted frame can precede compensation'); stable(w);
  const count = w.writes.length; w.drain(); assert.equal(w.writes.length, count);
  w.resize(above); w.drain(); assert.equal(w.writes.length, count, 'identical RO cannot loop');
});

for (const notification of ['mutation', 'load']) test('post-TTL ' + notification + ' preserves internal reading offset without card-height change', () => {
  const w = reading(); w.advance(1801); w.resetStats();
  const before = beforeNode(w), after = w.card.querySelector('[data-after]'), height = w.card.actualHeight();
  before.h += 70; after.h -= 70;
  assert.equal(w.card.actualHeight(), height, 'card RO cannot observe this rearrangement');
  w.notify(w.ref, notification); w.drain(); stable(w); assert.equal(w.writes.length, 1);
  w.notify(w.ref, notification); w.drain(); assert.equal(w.writes.length, 1);
});

test('late notifications defer during gestures and preserve user displacement on quiet settlement', () => {
  const w = reading(), top = w.top;
  w.advance(1801); w.fire('wheel', { deltaY: 35 }); w.native(top + 35); w.drain();
  beforeNode(w).h += 55; w.notify(w.ref); w.drain();
  assert.equal(w.writes.length, 0); w.advance(281); w.drain(); stable(w, w.ref, w.before - 35);
  assert.equal(w.top, top + 90);
});

for (const fallback of ['exact', 'id', 'data-entry', 'data-key', 'data-doc-key', 'topic']) {
  test('replaced reading anchor resolves ' + fallback + ' with its captured offset, rejecting hidden and foreign matches', () => {
    const w = reading(), c = w.c, b = c.BoardScroll, token = b.beginUpdate('replace', w.ref, w.before);
    let ref = w.ref;
    if (fallback !== 'exact') {
      ref = w.ref.cloneNode(true);
      const attrs = ['id', 'data-entry', 'data-key', 'data-doc-key'];
      for (const attr of attrs.slice(0, fallback === 'topic' ? attrs.length : attrs.indexOf(fallback))) ref.removeAttribute(attr);
      if (fallback === 'topic') {
        const replacement = w.card.cloneNode(true); replacement.querySelector('p').remove();
        w.card.replaceWith(replacement); c.anchorCache = null; w.card = replacement; ref = replacement;
      } else {
        w.ref.replaceWith(ref);
        const hidden = ref.cloneNode(true); hidden.hidden = true; w.card.insertBefore(hidden, w.card.firstChild);
        const foreign = ref.cloneNode(true); w.body.insertBefore(foreign, w.bcol);
      }
    }
    const expected = fallback === 'topic' ? w.offset(w.card) : w.before;
    beforeNode(w).h += 45;
    // Topic fallback preserves the captured card position after an upstream resize.
    if (fallback === 'topic') c.anchorCards()[2].h += 45;
    dirty(w, 'replacement', true); b.commitUpdate(token); w.drain(); stable(w, ref, expected);
    assert.equal(b.keeping(), null);
  });
}

for (const side of ['next', 'previous']) test('removed topic uses ' + side + ' surviving keyed neighbor and that neighbor\'s own offset', () => {
  const w = reading(), c = w.c, b = c.BoardScroll, saved = c.boardReadingCapture(w.bcol, w.top, w.ref, w.before);
  const neighbor = side === 'next' ? saved.next[0] : saved.previous[0]; assert.ok(neighbor);
  const token = b.beginUpdate('neighbor', w.ref, w.before);
  w.card.remove();
  if (side === 'previous') for (const n of saved.next) n.node.remove();
  const replacement = neighbor.node.cloneNode(true); neighbor.node.replaceWith(replacement); c.anchorCache = null;
  dirty(w, 'removed-topic', true); b.commitUpdate(token); w.drain(); stable(w, replacement, neighbor.offset);
  assert.equal(c.anchorId(replacement), neighbor.key);
  assert.equal(b.hasReading(), true, 'fallback publishes a durable reading baseline');
  w.advance(1801); w.resetStats();
  const above = c.anchorCards()[0]; assert.notEqual(above, replacement); above.h += 45;
  w.resize(above); w.drain(); stable(w, replacement, neighbor.offset);
  assert.equal(w.writes.length, 1, 'late growth retains fallback baseline without remember/navigation');
});

for (const widgets of [false, true]) for (const gesture of [false, true]) {
  test((widgets ? 'widget-only .bcard[data-card]' : 'topic') + ' fresh fallback with distant old evicted survivors, gesture=' + gesture, () => {
    const w = reading(100, 40, { widgets }), c = w.c, b = c.BoardScroll;
    const saved = c.boardReadingCapture(w.bcol, w.top, w.ref, w.before), old = c.anchorCards().at(-1);
    assert.equal(c.freePos.has(old), false, 'distant survivor has no live coordinate');
    const token = b.beginUpdate('evict-neighborhood', w.ref, w.before);
    if (gesture) w.fire('wheel', { deltaY: 10 });
    for (const ref of [saved.primary, ...saved.next, ...saved.previous]) ref.node.remove();
    const fresh = w.card.cloneNode(true); fresh.setAttribute(widgets ? 'data-card' : 'data-topic', 'fresh'); fresh.setAttribute('id', 'fresh');
    // Remove remaining uncaptured cards before the deterministic first target.
    for (const n of [...w.board.children]) if (n !== old) n.remove();
    w.board.insertBefore(fresh, old); c.anchorCache = null;
    dirty(w, 'fresh', true); b.commitUpdate(token); w.drain();
    if (gesture) { assert.equal(w.writes.length, 0); w.advance(281); w.drain(); }
    const inset = c.anchorSized.padTop + c.anchorRailInset(w.bcol);
    stable(w, fresh, inset); assert.equal(c.anchorCurrent(), fresh);
    assert.equal(b.hasReading(), true, 'fresh fallback retains its durable baseline');
    assert.ok(c.freeWinEnd - c.freeWinStart + 1 <= 17); assert.ok(w.stats.hydrate <= 17, 'bounded fresh hydration');
    const count = w.writes.length; dirty(w, 'duplicate', true); w.drain(); assert.equal(w.writes.length, count, 'fresh landing occurs once');
  });
}

test('all old cards removed selects first eligible fresh card; an empty board becomes idle', () => {
  const w = reading(), c = w.c, b = c.BoardScroll, h = b.beginUpdate('replace-all');
  for (const n of [...w.board.children]) n.remove();
  const hidden = w.card.cloneNode(true); hidden.hidden = true; w.board.appendChild(hidden);
  const first = w.card.cloneNode(true); first.setAttribute('data-topic', 'fresh'); first.setAttribute('id', 'fresh'); w.board.appendChild(first); c.anchorCache = null;
  dirty(w, 'all-new', true); b.commitUpdate(h); w.drain(); stable(w, first, c.anchorSized.padTop + c.anchorRailInset(w.bcol));
  const empty = b.beginUpdate('empty'); for (const n of [...w.board.children]) n.remove(); c.anchorCache = null;
  dirty(w, 'empty', true); b.commitUpdate(empty); w.drain();
  assert.equal(b.state(), 'IDLE'); assert.equal(c.freePin, null); assert.equal(b.keeping(), null);
  w.advance(5000); w.drain(); assert.equal(w.frames.size, 0); assert.equal(w.timers.size, 0);
});

test('inner and docked viewKit restores remain independent of the outer transaction', () => {
  const w = reading(), c = w.c, inner = w.el('div', { cls: ['gal-pbody'], overflowY: 'auto', clientHeight: 150 });
  inner.scrollHeight = 900; w.body.appendChild(inner);
  const padding = w.el('div', { offsetHeight: 70 }), ref = w.el('p', { attrs: { id: 'docked-read' }, offsetHeight: 50 }); inner.appendChild(padding); inner.appendChild(ref);
  const outer = c.kit.keep(w.ref, { scroller: w.bcol }), dock = c.kit.keep(ref, { scroller: inner, offset: 70 });
  padding.h += 35; beforeNode(w).h += 50; dirty(w);
  const top = w.top; dock.apply(); assert.equal(w.top, top, 'inner apply never moves #bcol');
  assert.equal(inner.ownTop, 35); outer.apply(); outer.end(); w.drain(); stable(w);
});

test('height message source/key checks and zero/oversized reports cannot corrupt board geometry', () => {
  const w = reading(), f = w.frame(beforeNode(w)); w.c.BoardScroll.remember(w.ref); w.resetStats();
  w.height(f, 500, { docKey: 'foreign' }); w.height(f, 100000); w.height(f, -1); w.drain();
  assert.equal(f.style.height, '40px'); assert.equal(w.writes.length, 0);
  w.height(f, 40); w.drain(); assert.equal(w.writes.length, 0, 'identical height is inert');
  w.height(f, 0); w.drain(); assert.ok(w.top >= 0); assert.ok(Number.isFinite(w.top));
});

test('ordinary scroll/idle retain read budgets and bounded hydration after update settlement', () => {
  const w = reading(100, 40), c = w.c;
  const h = c.BoardScroll.beginUpdate('bounded'); beforeNode(w).h += 30; dirty(w); c.BoardScroll.commitUpdate(h); w.drain();
  assert.ok(c.freeWinEnd - c.freeWinStart + 1 <= 17);
  w.resetStats(); w.fire('wheel', { deltaY: 30 }); w.native(w.top + 30);
  assert.equal(w.stats.top, 0, 'native listeners never read top'); assert.equal(w.stats.height, 0);
  w.tick(); assert.equal(w.stats.top, 1, 'one sampled outer top per ordinary frame'); assert.equal(w.stats.height, 0, 'cached heights');
  w.advance(281); w.drain(); w.resetStats();
  for (let i = 0; i < 6; i++) { w.tick(); w.advance(1000); }
  assert.equal(w.frames.size, 0); assert.equal(w.timers.size, 0); assert.equal(w.stats.rect + w.stats.top + w.stats.height + w.stats.dimensions + w.stats.dom, 0, 'clean idle performs no DOM work');
  assert.ok(w.log.every(x => !x.startsWith('r:') && !x.startsWith('w:')), 'idle has no uncounted geometry reads');
});

test('update-driven eviction and hydration measure before final writes', () => {
  const w = reading(80, 30), c = w.c, replacement = w.createCard('t28', false, 'very-tall');
  replacement.h += 5000;
  w.swap(w.input({ t28: replacement })); w.drain(); stable(w);
  assert.ok(c.freeWinEnd - c.freeWinStart + 1 <= 17);
  assert.ok(w.stats.hydrate <= 17, 'one bounded window is hydrated');
  assert.equal(w.stats.finalReads, 0, 'eviction snapshots and history hydration cannot read after final writes');
});

test('cached runway shrink completes after the composed write without relying on another RO delivery', () => {
  const w = reading(30, 26), c = w.c, original = parseFloat(w.board.style.minHeight);
  const input = w.input(); input.order.pop(); delete input.topics.t29;
  w.swap(input); w.drain(); stable(w);
  assert.ok(c.freeStageWant < original, 'removing the tail lowers the cached runway demand');
  assert.ok(Math.abs(parseFloat(w.board.style.minHeight) - c.freeStageWant) <= 1, 'stage shrink finishes in the update, before any RO');
  assert.equal(w.frames.size, 0);
});

for (const warm of [false, true]) test((warm ? 'warm' : 'cold') + ' lifecycle/history boot binds before keep, uses the real scheduler and preserves one contiguous read batch', () => {
  const w = createWorld(12), c = w.c, b = c.BoardScroll;
  const history = w.el('div', { cls: ['wb-history'] }), live = w.el('div', { cls: ['history-live'], offsetHeight: 80 });
  history.appendChild(live); w.nodes[0].appendChild(history);
  Object.assign(c, {
    histories: () => [history], gaps: () => [], syncGapAttrs() {}, panelState: null, initialOps: null, fill() {}, progressBatch() {}, arm() {},
    cardBoard: null, swapStep: (_op, f) => f(), bootingPanes: false, live: false, worktree: false, gmenu: null,
    boardRestoreReload: c.anchorInit, startDraftRecovery() {}, tlCount() {}, apScan() {}, hostedPage: false, handedPage: false,
    syncBadge() {}, ConvoScroll: { pinPhased() {} }, pinConvo() {}, restoreSessionView() {}, nearTop() {}, swapBoot: true,
  });
  vm.runInContext(fn('stream-navigation.js', 'init', 'wswhiteboard'), c);
  let keeps = 0;
  const keep = c.kit.keep;
  c.kit.keep = (node, opt) => { assert.ok(b.owns(w.bcol)); assert.equal(c.kit.owner(w.bcol), b); keeps++; return keep(node, { ...opt, scroller: w.bcol }); };
  c.wbForm = () => c.init(c.doc);
  vm.runInContext(fn('dashboard-lifecycle.js', 'bootSession'), c);
  b.dispose(); c.lpReset();
  if (warm) { c.bootSession(); c.swapBoot = false; c.wsLayoutFlush(); w.drain(); b.dispose(); c.lpReset(); history._wbHistoryBound = false; c.swapBoot = true; }
  w.resetStats(); c.bootSession(); c.swapBoot = false; c.wsLayoutFlush();
  assert.ok(keeps >= 2, 'real navigation init performs outer exposure and transaction keep');
  assert.equal(w.flushes, 1, 'one forced layout for lifecycle boot and history');
  assert.equal(w.stats.finalReads, 0);
  const first = w.log.findIndex(x => x.startsWith('r:')), last = w.log.findLastIndex(x => x.startsWith('r:'));
  assert.ok(w.log.slice(first, last + 1).every(x => x.startsWith('r:') || x === 'capture'), 'geometry reads remain contiguous');
  assert.equal(w.bcol.listeners.get('wheel').length, 1); assert.equal(w.bcol.wbScrollOwner, true); assert.equal(w.bcol.style.overflowAnchor, 'none');
});

test('fresh fallback rejects hidden ancestors while admitting a previously virtualized eligible card', () => {
  const w = reading(60, 25), c = w.c, b = c.BoardScroll, token = b.beginUpdate('fresh-visibility');
  for (const n of [...w.board.children]) n.remove();
  const hidden = w.el('div', { cls: ['closed-page'] }); hidden.style.display = 'none';
  const invalid = w.createCard('hidden-descendant'); hidden.appendChild(invalid); w.board.appendChild(hidden);
  const fresh = w.createCard('visible-fresh'); fresh.setAttribute('data-wb-offwindow', 'hidden'); w.board.appendChild(fresh);
  c.anchorCache = null; dirty(w, 'replace-neighborhood', true); b.commitUpdate(token); w.drain();
  assert.equal(c.anchorCurrent(), fresh, 'hidden ancestor is never an eligible fresh landing');
  assert.equal(fresh.hasAttribute('data-wb-offwindow'), false); assert.equal(b.hasReading(), true);
  stable(w, fresh, c.anchorSized.padTop + c.anchorRailInset(w.bcol));
});

test('new unmeasured off-window shells prepare collapse snapshots before the final write', () => {
  const w = reading(), next = w.input(), fresh = w.createCard('new-far-shell');
  fresh.querySelector('.tbody').appendChild(w.el('div', { offsetHeight: 400 }));
  next.topics['new-far-shell'] = fresh; next.order.push('new-far-shell');
  w.swap(next); w.drain(); stable(w);
  const live = w.board.querySelector('[data-topic="new-far-shell"]'); assert.ok(live);
  assert.equal(live.hasAttribute('data-wb-offwindow'), true, 'new shell reaches its off-window state');
  assert.equal(w.stats.finalReads, 0, 'a brand-new shell cannot capture inner scroll during final writes');
});

test('nonzero fresh landing publishes actual projected offsets and duplicate notifications remain inert', () => {
  const w = reading(60, 25), c = w.c, b = c.BoardScroll, token = b.beginUpdate('fresh-nonzero');
  for (const n of [...w.board.children]) n.remove();
  const excluded = w.createCard('maximized'); excluded.setAttribute('data-max', ''); w.board.appendChild(excluded);
  const fresh = w.createCard('fresh-away-from-zero'); w.board.appendChild(fresh);
  for (let i = 0; i < 12; i++) w.board.appendChild(w.createCard('tail-' + i));
  c.anchorCache = null;
  dirty(w, 'replace-all', true); b.commitUpdate(token); w.drain();
  assert.equal(c.anchorCurrent(), fresh); assert.ok(w.top > 0, 'fresh target requires a nonzero destination');
  stable(w, fresh, c.anchorSized.padTop + c.anchorRailInset(w.bcol));
  w.advance(1801); w.resetStats(); dirty(w, 'duplicate-render'); w.drain();
  stable(w, fresh, c.anchorSized.padTop + c.anchorRailInset(w.bcol)); assert.equal(w.writes.length, 0);
});

test('frame height work visits a bounded active window on both 40-card and 1000-card boards', t => {
  const visits = [];
  for (const count of [40, 1000]) {
    const w = reading(count, 20), c = w.c, f = w.frame(beforeNode(w));
    w.resize(w.card); w.drain(); c.BoardScroll.remember(w.ref); w.resetStats();
    let reads = 0;
    c.anchorCache.list = new Proxy(c.anchorCache.list, { get(target, key, receiver) { if (/^\d+$/.test(String(key))) reads++; return Reflect.get(target, key, receiver); } });
    const oldVisits = c.virtualStats.slotVisits;
    const offset = w.offset(w.ref);
    w.height(f, 160); w.drain(); stable(w, w.ref, offset);
    visits.push(reads + c.virtualStats.slotVisits - oldVisits);
  }
  assert.ok(visits[1] <= visits[0] + 64, 'height work must not scale with total card count: ' + visits);
  t.diagnostic('frame-height card visits: 40-card board=' + visits[0] + ', 1000-card board=' + visits[1]);
});

test('suspend/reveal invalidates old scheduled batch callbacks instead of measuring the new batch twice', () => {
  const w = reading(), c = w.c, b = c.BoardScroll;
  const first = b.beginUpdate('old-layout'); beforeNode(w).h += 20; dirty(w); b.commitUpdate(first);
  b.suspend(); b.measure(w.top, 100000); b.remember(w.ref);
  const next = b.beginUpdate('revealed-layout'); beforeNode(w).h += 30; dirty(w); b.commitUpdate(next);
  let resolves = 0;
  const resolve = c.boardReadingResolve; c.boardReadingResolve = (...args) => { resolves++; return resolve(...args); };
  w.drain(); assert.equal(resolves, 1, 'one read callback belongs to the current batch');
  assert.equal(b.keeping(), null); assert.equal(w.writes.length, 1); assert.equal(w.stats.finalReads, 0);
});

test('synchronous RO retirement leaves the next unchanged-height mutation schedulable', () => {
  const w = reading(), c = w.c, above = c.anchorCards()[2];
  above.h += 50; w.resize(above); stable(w); w.drain(); w.resetStats();
  beforeNode(w).h += 35; w.card.querySelector('[data-after]').h -= 35;
  w.notify(w.ref); w.drain(); stable(w); assert.equal(w.writes.length, 1, 'the retired RO callback cannot strand later work');
});

test('shrinking mounted cards prepares entering stashed history before the final write without waiting for RO', () => {
  const w = reading(60, 25, { cardHeight: 1400 }), c = w.c, b = c.BoardScroll;
  for (const n of c.anchorCards().slice(c.freeWinStart, c.freeWinEnd + 1)) w.resize(n);
  c.freeLayout({ anchorIdx: c.freeAnchorIdx, anchorY: c.freePos.get(w.card), forceFull: true });
  w.drain(); b.remember(w.ref); w.before = w.offset(w.ref);
  const start = c.freeWinStart, end = c.freeWinEnd;
  assert.equal(end - start + 1, 7, 'tall cards initially use the base radius');
  Object.assign(c, { histories: n => [...n.querySelectorAll('.wb-history')], gaps: () => [], syncGapAttrs() {}, panelState: null, initialOps: null, fill() {}, progressBatch() {}, arm() {} });
  vm.runInContext(fn('stream-navigation.js', 'init', 'wswhiteboard'), c);
  let historyReads = 0;
  c.wbHistory.init = n => { historyReads += n.querySelectorAll('.wb-history').length; c.init(n); };
  for (let i = 17; i <= 33; i++) {
    if (i >= start && i <= end) continue;
    const live = c.anchorCards()[i], stashed = w.createCard(c.topicKey(live));
    const history = w.el('div', { cls: ['wb-history'] }); history.appendChild(w.el('div', { cls: ['history-live'], offsetHeight: 10 })); stashed.appendChild(history);
    while (live.firstChild) live.removeChild(live.firstChild);
    live.setAttribute('data-wb-virtual', '1');
    c.virtualStore.set(c.topicKey(live), { stashed, children: null, scrollTop: 0, history: [], openDetails: null });
  }
  w.resetStats();
  const token = b.beginUpdate('shrink-mounted');
  for (let i = start; i <= end; i++) {
    const card = c.anchorCards()[i]; card.h = 0;
    for (const n of card.querySelectorAll('div, p')) n.h = n.tagName === 'P' ? 4 : 2;
  }
  dirty(w, 'shrink-mounted', true); b.commitUpdate(token); w.drain();
  assert.ok(c.freeWinStart < start || c.freeWinEnd > end, 'shrinking heights expand the mounted window');
  assert.ok(historyReads > 0, 'an entering stashed topic executes real history initialization');
  stable(w); assert.equal(w.stats.finalReads, 0, 'all entering history measurement precedes final writes');
});

for (const widgets of [false, true]) test((widgets ? 'widget' : 'topic') + ' preparation-only cards return off-window after the final bounded window is selected', () => {
  const w = reading(80, 40, { widgets, cardHeight: 1400 }), c = w.c, b = c.BoardScroll;
  for (const n of c.anchorCards().slice(c.freeWinStart, c.freeWinEnd + 1)) w.resize(n);
  c.freeLayout({ anchorIdx: c.freeAnchorIdx, anchorY: c.freePos.get(w.card), forceFull: true });
  w.drain(); b.remember(w.ref); w.before = w.offset(w.ref); w.resetStats();
  assert.equal(c.freeWinEnd - c.freeWinStart + 1, 7, 'actual tall cards need only the base window');
  const prepared = new Set();
  for (const n of c.anchorCards().slice(c.freeAnchorIdx - 8, c.freeAnchorIdx + 9)) {
    const remove = n.removeAttribute;
    n.removeAttribute = key => { if (key === 'data-wb-offwindow') prepared.add(n); return remove(key); };
  }
  const token = b.beginUpdate('prepare-departures'); beforeNode(w).h += 60;
  dirty(w, 'late-layout', true); b.commitUpdate(token); w.drain(); stable(w);
  const list = c.anchorCards(), selected = list.slice(c.freeWinStart, c.freeWinEnd + 1);
  const unparked = list.filter(n => !n.hasAttribute('data-wb-offwindow'));
  assert.equal(selected.length, 7, 'the final window is smaller than maximum preparation');
  assert.ok([...prepared].some(n => !selected.includes(n)), 'the read pass actually unparks preparation-only candidates');
  assert.deepEqual(unparked.map(c.anchorId), selected.map(c.anchorId), 'every preparation-only departure is parked even without .tophead');
  assert.ok(w.stats.hydrate <= 17, 'preparation remains bounded to the maximum active window');
  assert.equal(w.stats.finalReads, 0);
  const count = w.writes.length; w.resize(w.card); w.drain();
  assert.equal(w.writes.length, count, 'duplicate late RO remains inert');
  assert.deepEqual(c.anchorCards().filter(n => !n.hasAttribute('data-wb-offwindow')).map(c.anchorId), c.anchorCards().slice(c.freeWinStart, c.freeWinEnd + 1).map(c.anchorId));
});

test('half-pixel rounding residuals stay inert while larger corrections write', () => {
  const w = reading(), b = w.c.BoardScroll, top = w.top;
  assert.equal(b.set(top + 0.49, 'geometry'), false);
  assert.equal(b.set(top + 0.5, 'geometry'), false);
  assert.equal(b.set(top + 0.51, 'geometry'), true);
  assert.equal(w.top, top + 0.51);
});

test('restore rejects non-card targets and invalid offsets without scheduling a write', () => {
  const w = reading(), b = w.c.BoardScroll;
  assert.equal(b.restoreNode(w.ref, 0), false);
  assert.equal(b.restoreNode(w.card, NaN), false);
  assert.equal(b.restoreNode(w.card, Infinity), false);
  w.drain();
  assert.equal(w.writes.length, 0);
});

test('restore clamps a wholly hidden card to retain its last 120 pixels in one deferred write', () => {
  const w = reading(), c = w.c, b = c.BoardScroll;
  const height = c.freeLaidHeight(w.card);
  assert.equal(b.restoreNode(w.card, -height - 20), true);
  assert.equal(w.writes.length, 0);
  w.drain();
  assert.equal(w.top, c.freePos.get(w.card) + Math.max(0, c.freeLaidHeight(w.card) - 120));
  assert.equal(w.writes.length, 1);
  assert.equal(w.stats.finalReads, 0);
});
