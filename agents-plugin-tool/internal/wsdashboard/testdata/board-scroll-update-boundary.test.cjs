'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { createWorld, fn } = require('./board-scroll-update-harness.cjs');

function installChoiceResetHelpers(w) {
  vm.runInContext([
    fn('dashboard.js', 'boardCanonicalItem'),
    fn('dashboard.js', 'boardChoiceResets'),
  ].join('\n'), w.c);
}

function choiceTopic(w, topic, id, pick, no = false) {
  const item = w.el('article', { cls: ['card'], attrs: { 'data-id': id } });
  if (pick) item.appendChild(w.el('button', { cls: ['opt'], attrs: { 'data-opt': pick[0], 'data-v': pick[1] } }));
  if (no) item.setAttribute('data-no', '');
  const section = w.el('section', { cls: ['topic'], attrs: { 'data-topic': topic } });
  section.appendChild(item);
  return section;
}

test('choice resets compare only exact installed items, including data-no, without selector interpolation', () => {
  const w = createWorld(1), c = w.c;
  installChoiceResetHelpers(w);
  const unsafeId = 'item"] .topic[data-topic="untouched';
  const oldTopic = choiceTopic(w, 'changed', unsafeId, ['kind', 'old']);
  const nextTopic = choiceTopic(w, 'changed', unsafeId, ['kind', 'new']);
  const pickReset = c.boardChoiceResets(oldTopic, nextTopic, { [unsafeId]: { pick: 'kind|old' } });
  assert.equal(pickReset[unsafeId], true, 'changed pick resets for the exact item');

  const sameTopic = choiceTopic(w, 'unchanged', unsafeId, ['kind', 'old']);
  assert.equal(c.boardChoiceResets(oldTopic, sameTopic, { [unsafeId]: { pick: 'kind|old' } })[unsafeId], undefined,
    'unchanged canonical pick remains restorable');
  assert.deepEqual(Object.keys(c.boardChoiceResets(oldTopic, nextTopic, { [unsafeId]: { note: 'typed', checked: true } })), [],
    'typed note and checked state are not treated as choice resets');

  const noReset = c.boardChoiceResets(
    choiceTopic(w, 'changed-no', unsafeId, null, true),
    choiceTopic(w, 'changed-no', unsafeId, null, false),
    { [unsafeId]: { no: true } },
  );
  assert.equal(noReset[unsafeId], true, 'changed data-no resets instead of resurrecting check-no');
});

test('choice reset helper does not inspect lazy topic maps outside the installed section', () => {
  const w = createWorld(1), c = w.c;
  installChoiceResetHelpers(w);
  let touched = false;
  const lazyTopics = Object.create(null);
  Object.defineProperty(lazyTopics, 'untouched', {
    enumerable: true,
    get() { touched = true; throw new Error('untouched lazy topic was read'); },
  });
  const oldTopic = choiceTopic(w, 'changed', 'item-1', ['kind', 'old']);
  const nextTopic = choiceTopic(w, 'changed', 'item-1', ['kind', 'new']);
  oldTopic.topics = lazyTopics;
  nextTopic.topics = lazyTopics;
  const saved = { 'item-1': { pick: 'kind|old' } };
  assert.equal(c.boardChoiceResets(oldTopic, nextTopic, saved)['item-1'], true);
  assert.equal(touched, false, 'reset comparison receives only canonical old/new section nodes');
});

function reading(count = 24, at = 3, options) {
  const w = createWorld(count, options), card = w.select(at), ref = card.querySelector('p');
  w.fire('wheel', { deltaY: 20 }); w.native(ref.actualY() - 20); w.drain(); w.advance(281); w.drain();
  w.resetStats();
  return Object.assign(w, { card, ref, before: w.offset(ref), org: ((options || {}).originY || 0) + ((options || {}).clientTop || 0) });
}
// Scroll `node` onto the capture's 50% line (its hit-test y, scrollport-relative): the center anchor holds it.
function centered(w, node = w.ref) {
  const d = w.c.doc, hit = d.elementsFromPoint; let y = NaN;
  d.elementsFromPoint = (x, v) => (y = v, hit.call(d, x, v));
  w.c.boardReadingCapture(w.bcol); d.elementsFromPoint = hit;
  w.fire('wheel', { deltaY: 5 }); w.native(w.top + w.offset(node) - (y - w.org) + node.actualHeight() / 2);
  w.drain(); w.advance(281); w.drain(); w.resetStats();
  w.before = w.offset(node);
  return w;
}
// The inclusive 0.5px restore tolerance (Decision 9, VP_RESIZE_EPS).
function stable(w, node = w.ref, expected = w.before) {
  assert.ok(Math.abs(w.offset(node) - expected) <= 0.5, 'reading offset ' + w.offset(node) + ' differs from ' + expected);
  assert.ok(w.writes.length <= 1, 'at most one outer scrollTop write per batch: ' + JSON.stringify(w.writes));
  assert.equal(w.stats.finalReads, 0, 'no geometry reads in the scheduler final write phase');
}
function beforeNode(w) { return w.card.querySelector('[data-before]'); }
function dirty(w, source = 'test', layout = false) { w.c.BoardScroll.applyGeometryDelta(source, { layout }); }
// Zero and nonzero scrollport origin (#bcol rect top + clientTop) and board origin.
const ORIGINS = [{}, { originY: 137, clientTop: 3, boardY: 64 }];
const at = o => (o.originY ? ' at origin ' + o.originY + '+' + o.clientTop + '/board ' + o.boardY : '');
// Cards are positioned in place: a placed card is a direct board child with a finite top.
function placedTop(w, n) {
  return n && n.parentNode === w.board ? parseFloat(n.style.top) : NaN;
}

function tailWorld() {
  const w = reading(8, 6);
  w.c.matchMedia = () => ({ matches: false });
  w.native(w.c.BoardScroll.model().maxScroll());
  w.fire('scrollend');
  w.drain();
  assert.equal(w.c.BoardScroll.ready(), true);
  w.resetStats();
  return w;
}
const glides = w => w.events.filter(e => e[0] === 'scrollTo' && e[2] === 'smooth').map(e => e[1]);

for (const gesture of ['wheel', 'drag']) {
  for (const stage of ['before capture', 'before patch', 'before scroll write']) {
    test(gesture + ' ' + stage + ' leaves scrolling to the reader while preserving unread arrivals', () => {
      const w = tailWorld(), { BoardScroll: b, wbPill: pill } = w.c;
      const target = w.top - 120;
      function interrupt() {
        if (gesture === 'wheel') {
          w.fire('wheel', { deltaY: -120 });
          w.native(target);
        } else {
          w.fire('pointerdown', { pointerId: 42 });
          assert.equal(b.drag({ on: true, id: 42, scr: w.bcol }, -120), true);
        }
      }
      if (stage === 'before capture') interrupt();
      const token = b.beginUpdate('board');
      assert.equal('follow' in token, false);
      if (stage === 'before patch') interrupt();
      w.nodes.at(-1).h += 112;
      token.arrivals = 2;
      if (stage === 'before scroll write') {
        // The first read measures the update, then the second read delivers
        // the competing input before the scheduler drains either write.
        w.c.wsReadPhase(() => b.commitUpdate(token));
        w.c.wsReadPhase(interrupt);
      } else b.commitUpdate(token);
      w.drain();
      if (gesture === 'drag') w.fire('pointerup', { pointerId: 42 });
      w.fire('scrollend');
      w.drain();
      b.commitUpdate(token);
      w.nodes.at(-1).h += 68;
      w.resize(w.nodes.at(-1));
      w.drain();
      assert.deepEqual(glides(w), []);
      assert.equal(w.top, target);
      assert.equal(pill.unread, 2);
      assert.equal(b.keeping(), null);
      assert.equal(b.active(), false);
      assert.equal(b.destination(), null);
      assert.equal(w.stats.finalReads, 0);
    });
  }
}

test('at exact bottom arrivals and late growth stay unread until explicit navigation', () => {
  const w = tailWorld(), { BoardScroll: b, wbPill: pill } = w.c;
  const token = b.beginUpdate('board'), last = w.nodes.at(-1), start = w.top;
  last.h += 125;
  token.arrivals = 3;
  b.commitUpdate(token);
  w.drain();
  assert.equal(w.top, start);
  assert.equal(pill.unread, 3);
  last.h += 80;
  w.resize(last);
  w.drain();
  assert.deepEqual(glides(w), []);
  assert.equal(w.top, start);
  assert.equal(w.writes.length, 0);
  assert.equal(pill.unread, 3);
  assert.equal(pill.tail(), true);
  w.drain();
  assert.equal(w.top, b.model().maxScroll());
  assert.equal(pill.unread, 0);
  assert.equal(b.active(), false);
  const landed = w.top;
  last.h += 60;
  w.resize(last);
  w.drain();
  assert.equal(w.top, landed, 'explicit tail landing does not follow a later resize');
  b.reset();
  assert.equal(pill.tail, null);
  assert.equal(pill.unread, 0);
});

test('explicit tail jump after an arrival uses the current board extent despite a native pill echo', () => {
  const w = createWorld(8), b = w.c.BoardScroll;
  w.select(6);
  assert.equal(w.c.wbPill.tail(), true);
  w.drain();
  const previous = w.top;
  w.native(previous);
  w.fire('scrollend');
  w.drain();
  const token = b.beginUpdate('board');
  w.nodes.at(-1).h += 128;
  token.arrivals = 2;
  b.commitUpdate(token);
  w.drain();
  assert.equal(w.top, previous);
  assert.equal(w.c.wbPill.unread, 2);
  assert.equal(w.c.wbPill.tail(), true);
  w.drain();
  assert.equal(w.top, previous + 128);
  assert.equal(w.top, b.model().maxScroll());
  w.fire('pointerdown', { pointerId: 42 });
  assert.equal(b.drag({ on: true, id: 42, scr: w.bcol }, -110), true);
  w.fire('pointerup', { pointerId: 42 });
  w.drain();
  assert.equal(w.top, previous + 18, 'drag must not clamp to the earlier native maximum');
});

test('restoring a cached topic above a reading row composes with an arrival without replay or refetch', () => {
  const w = centered(reading()), c = w.c, b = c.BoardScroll, above = w.nodes[2];
  const head = w.el('div', { cls: ['tophead'] });
  above.insertBefore(head, above.firstChild);
  // The lightweight DOM has no HTMLTemplateElement. Parse cached segments
  // with its regular fragment parser when production assigns innerHTML.
  const create = c.doc.createElement;
  c.doc.createElement = tag => tag === 'template' ? {
    set innerHTML(html) { this.content = c.frag(html); },
  } : create(tag);
  c.boardStubWant = () => assert.fail('cached restore requested the body');
  const token = b.beginUpdate('board');
  assert.equal(c.virtualCollapse(above), true);
  assert.equal(above.querySelector('#read-t2'), null);
  assert.equal(c.virtualHydrate(above), true);
  assert.ok(above.querySelector('#read-t2'));
  above.querySelector('[data-before]').h += 71;
  token.arrivals = 1;
  b.commitUpdate(token);
  w.drain();
  stable(w);
  assert.equal(c.wbPill.unread, 1);
  assert.equal(b.keeping(), null);
});

test('nested beginUpdate/commitUpdate handles close synchronously, double commit is inert', () => {
  const w = reading(), b = w.c.BoardScroll;
  const a = b.beginUpdate('outer'), z = b.beginUpdate('history');
  assert.ok(b.keeping());
  b.commitUpdate(z);
  assert.ok(b.keeping(), 'outer update still open');
  b.commitUpdate(a);
  assert.equal(b.keeping(), null, 'depth zero closes keeping');
  const count = w.writes.length;
  b.commitUpdate(a); b.commitUpdate(z); w.drain();
  assert.equal(w.writes.length, count, 'duplicate commit is inert');
});

test('shipped swap opens its batch before morph, keeps reading offset, updates aux, duplicate hash is inert', () => {
  const w = reading(), c = w.c, b = c.BoardScroll;
  const orig = c.morphBoard, began = () => w.log.findIndex(e => e.startsWith('begin:'));
  c.morphBoard = (...args) => {
    assert.ok(began() >= 0 && b.keeping(), 'the update batch is open before morphBoard');
    const k = c.kit.keep(w.ref, { scroller: w.bcol });
    const result = orig(...args); beforeNode(w).h += 45; k.apply(); k.end(); return result;
  };
  const next = w.input({ t0: w.createCard('t0', false, 'r2') });
  w.swap(next, 'batch-a'); w.swap(w.input({ t9: w.createCard('t9', false, 'r3') }), 'batch-b');
  c.swap('aux', 'aux-hash', '<p>auxiliary</p>');
  assert.equal(b.keeping(), null, 'swap closes every history handle');
  w.drain();
  assert.equal(w.board.getAttribute('data-h'), 'batch-b'); assert.equal(w.aux.getAttribute('data-h'), 'aux-hash');
  assert.ok(began() < w.log.indexOf('morph'));
  const count = w.writes.length; w.swap(w.input(), 'batch-b'); w.drain();
  assert.equal(w.writes.length, count, 'duplicate hash is inert');
});

for (const format of ['full', 'keyed']) for (const end of ['scrollend', 'quiet']) {
  test(format + ' swap admits every update during wheel momentum; settles by ' + end, () => {
    const w = reading(30, 1), c = w.c;
    w.fire('wheel', { deltaY: -60 });
    for (const rev of ['r2', 'r3']) {
      const replacement = w.createCard('t9', false, rev), next = w.input({ t9: replacement });
      const offered = format === 'full' ? next.order.map(k => next.topics[k].outerHTML).join('') : c.boardInputPatch(c.boardLatest?.html || w.input(), { hash: rev, order: next.order, topics: [{ key: 't9', hash: rev, html: replacement.outerHTML }] });
      assert.ok(offered); w.swap(offered, rev); w.drain(); w.advance(160);
      assert.equal(w.board.querySelector('[data-topic="t9"]').getAttribute('data-th'), rev, 'latest admitted bytes');
      assert.equal(w.board.getAttribute('data-h'), rev);
      const wi = c.WsBoardAnchor.windowInfo();
      for (const n of c.anchorCards().slice(wi.start, wi.end + 1)) assert.ok(Number.isFinite(placedTop(w, n)), 'mounted card positioned in place');
      w.fire('wheel', { deltaY: -10 });
    }
    if (end === 'scrollend') w.fire('scrollend'); else w.advance(281);
    w.drain();
    assert.equal(c.boardLatest.hash, 'r3'); assert.equal(c.anchorCards().length, 30);
    assert.equal(new Set(c.anchorCards().map(c.anchorId)).size, 30, 'no duplicate or dropped cards');
  });
}

test('navigation between a scheduled flush and rAF supersedes older geometry work', () => {
  const w = reading(), b = w.c.BoardScroll;
  const above = w.c.anchorCards()[1]; above.h += 75; w.resize(above);
  const destination = w.top + 400;
  b.jump(destination, { knownTop: w.top, max: 100000, pin: false });
  w.drain();
  assert.equal(w.top, destination, 'explicit navigation lands at destination');
  assert.equal(w.stats.finalReads, 0);
});

test('a new visible topic is admitted and positioned in place during momentum', () => {
  const w = reading(), c = w.c;
  w.fire('wheel', { deltaY: 20 });
  const next = w.input(), fresh = w.createCard('inserted', false, 'new');
  next.topics.inserted = fresh; next.order.splice(3, 0, 'inserted');
  w.swap(next); w.drain();
  const live = w.board.querySelector('[data-topic="inserted"]'); assert.ok(live);
  assert.ok(Number.isFinite(placedTop(w, live)), 'visible admission receives its prefix-sum top immediately');
  w.advance(281); w.drain(); stable(w);
});

test('explicit staged visible replacement gets in-place coordinates without dropping latest content', () => {
  const w = reading(), c = w.c;
  w.swap(w.input()); w.drain(); w.resetStats();
  w.fire('wheel', { deltaY: 10 });
  w.swap(w.input({ t3: w.createCard('t3', false, 'replace-visible') }));
  assert.ok(c.boardPending.t3, 'visible external update is staged first');
  c.boardFlushViewed(true); w.drain();
  const live = w.board.querySelector('[data-topic="t3"]');
  assert.equal(live.getAttribute('data-th'), 'replace-visible');
  assert.ok(Number.isFinite(placedTop(w, live)), 'admitted replacement is positioned in place');
  w.advance(281); w.drain(); stable(w, live.querySelector('p'));
});

test('smooth travel cancels cleanly on replacement navigation and retires stale tokens', () => {
  const w = reading(), b = w.c.BoardScroll;
  b.jump(w.top + 200, { behavior: 'smooth' }); w.writes.length = 0;
  assert.equal(b.state(), 'JUMPING');
  const destination = w.top + 450; b.jump(destination, { pin: false }); w.drain();
  assert.equal(w.top, destination); const count = w.writes.length;
  w.advance(2200); w.drain(); assert.equal(w.top, destination); assert.equal(w.writes.length, count);
  assert.equal(w.frames.size, 0); assert.equal(w.timers.size, 0);
});

test('reset drops the stale board, zeroes scroll, and invalidates open tokens, queued reads/writes and old observer deliveries', () => {
  const w = reading(), b = w.c.BoardScroll, token = b.beginUpdate('old-session'), old = [...w.board.children];
  const above = w.c.anchorCards()[1]; above.h += 100; w.resize(above);
  assert.ok(w.top > 0 && w.bcol.hasAttribute('data-board-free'));
  for (const pass of [1, 2]) { // Decisions 3/14; repeated reset is idempotent
    w.c.BoardViewport.reset();
    assert.equal(w.board.children.length, 0, 'the fetch gap shows no stale board content ' + pass);
    assert.ok(old.every(n => !n.parentNode && n.style.top === '' && !n.hasAttribute('data-wb-offwindow')));
    assert.equal(w.top, 0, 'native scroll returns to 0 synchronously');
    assert.equal(w.bcol.hasAttribute('data-board-free'), false); assert.equal(w.board.style.minHeight, '');
    assert.equal(w.frames.size, 0); assert.equal(w.timers.size, 0);
  }
  w.c.lpReset(); old.forEach(n => w.board.appendChild(n)); w.c.anchorCache = null;
  b.bind(w.bcol); b.measure(40, 100000); w.native(40); w.drain(); w.advance(281); w.drain(); w.resetStats();
  b.commitUpdate(token); w.advance(5000); w.drain();
  assert.equal(w.top, 40); assert.equal(w.writes.length, 0); assert.equal(b.keeping(), null);
  assert.equal(w.timers.size, 0); assert.equal(w.frames.size, 0);
});

for (const place of ['above', 'below']) {
  test('real height messages + RO ' + place + ' the reading card compensate above-ref only on rAF, duplicate RO is inert', () => {
    const w = reading(), c = w.c;
    const targetCard = place === 'above' ? c.anchorCards()[2] : c.anchorCards()[5];
    const f = w.frame(targetCard); w.resize(targetCard); w.drain(); w.resetStats();
    const beforeTop = w.top, refOff = w.offset(w.ref);
    w.height(f, 140); w.height(f, 180); assert.equal(f.style.height, '40px', 'messages batch heights');
    w.tick(); w.drain();
    assert.equal(f.style.height, '180px');
    const preRoWrites = w.writes.length;
    w.resize(targetCard);
    assert.equal(w.writes.length, preRoWrites, 'ZERO sync writes inside RO callback');
    w.drain();
    if (place === 'above') {
      assert.equal(w.top, beforeTop + 140, 'above-ref growth compensated on rAF');
      stable(w, w.ref, refOff);
    } else {
      assert.equal(w.top, beforeTop, 'below-ref growth does not shift scrollTop');
      assert.equal(w.writes.length, 0);
    }
    const count = w.writes.length; w.resize(targetCard); w.drain();
    assert.equal(w.writes.length, count, 'duplicate RO is inert');
    assert.equal(w.frames.size, 0);
  });
}

test('an RO delivery queues above-anchor compensation outside its callback, even during a live gesture', () => {
  const w = reading(), above = w.c.anchorCards()[2], top = w.top;
  w.fire('wheel', { deltaY: 35 });
  above.h += 100; w.resize(above);
  assert.equal(w.top, top, 'observer delivery does not write scrollTop');
  assert.equal(w.writes.length, 0, 'geometry is queued');
  w.drain();
  assert.equal(w.top, top + 100); assert.equal(w.writes.length, 1, 'the next animation frame composes one correction');
  const count = w.writes.length; w.resize(above); w.drain();
  assert.equal(w.writes.length, count, 'identical RO cannot loop');
});

for (const o of ORIGINS) for (const fallback of ['exact', 'id', 'data-entry', 'topic']) {
  test('the center anchor re-finds a replaced node by ' + fallback + ' through beginUpdate/commitUpdate with its captured offset, rejecting hidden and foreign matches' + at(o), () => {
    const w = reading(24, 3, o);
    if (fallback === 'data-entry') w.ref.removeAttribute('id');
    centered(w);
    const c = w.c, b = c.BoardScroll, token = b.beginUpdate('replace');
    let ref = w.ref;
    if (fallback !== 'exact') {
      ref = w.ref.cloneNode(true);
      if (fallback === 'topic') for (const attr of ['id', 'data-entry']) ref.removeAttribute(attr);
      if (fallback === 'topic') {
        const replacement = w.card.cloneNode(true); replacement.querySelector('p').remove();
        w.card.replaceWith(replacement); c.anchorCache = null; w.card = replacement; ref = replacement;
      } else {
        w.ref.replaceWith(ref);
        const hidden = ref.cloneNode(true); hidden.hidden = true; w.card.insertBefore(hidden, w.card.firstChild);
        const foreign = ref.cloneNode(true); w.body.insertBefore(foreign, w.bcol);
      }
    }
    // With no inner node left, the card holds its own place: only growth above the card moves it.
    const expected = fallback === 'topic' ? w.offset(w.card) : w.before;
    beforeNode(w).h += 45;
    if (fallback === 'topic') c.anchorCards()[2].h += 45;
    dirty(w, 'replacement', true); b.commitUpdate(token); w.drain(); stable(w, ref, expected);
    assert.equal(w.writes.length, 1, 'one composed correction for the 45px growth above the reference');
    assert.equal(b.keeping(), null);
    w.resetStats(); c.anchorCards()[1].h += 30; w.resize(c.anchorCards()[1]); w.drain(); stable(w, ref, expected);
    assert.equal(w.writes.length, 1, 'later growth holds the re-found anchor');
  });
}

test('a vanished ask falls directly to its topic even when a history row inherits its id', () => {
  const w = reading(), c = w.c, b = c.BoardScroll;
  w.ref.classList.add('card');
  w.ref.setAttribute('data-id', 'ask');
  centered(w);
  const before = w.offset(w.card), token = b.beginUpdate('board');
  const settled = w.ref.cloneNode(true);
  settled.classList.remove('card');
  settled.classList.add('timeline-ask');
  w.ref.replaceWith(settled);
  beforeNode(w).h += 97;
  w.nodes[1].h += 31;
  b.commitUpdate(token);
  w.drain();
  stable(w, w.card, before);
  assert.equal(w.offset(settled), w.before + 97);
});

test('nearest surviving topic uses pre-update order despite a simultaneous reorder', () => {
  const w = centered(reading()), b = w.c.BoardScroll;
  const before = w.offset(w.card), token = b.beginUpdate('board');
  w.card.remove();
  w.board.insertBefore(w.nodes[6], w.nodes[4]);
  w.c.anchorCache = null;
  dirty(w, 'removed-topic', true);
  b.commitUpdate(token);
  w.drain();
  stable(w, w.nodes[4], before);
});

test('shrinking the board naturally clamps the held center to the new extent', () => {
  const w = tailWorld(), b = w.c.BoardScroll;
  const token = b.beginUpdate('board'), old = w.top;
  w.nodes.at(-1).querySelector('[data-after]').h -= 100;
  b.commitUpdate(token);
  w.drain();
  assert.equal(b.model().maxScroll(), old - 100);
  assert.equal(w.top, old - 100);
  assert.ok(w.writes.length <= 1);
});

function secondaryScroller(kind) {
  const w = createWorld(5), { c, html, body, bcol, nodes } = w;
  let topic = nodes[0], scroller = html;
  if (kind === 'document') {
    body.classList.add('dgrid', 'board');
    bcol.oy = 'visible';
    c.BoardScroll.invalidate(c.VP_DIRTY.geometry, true);
    w.drain();
    assert.equal(c.BoardScroll.free(), false);
    scroller.clientHeight = 800;
  } else {
    topic = w.createCard('docked');
    body.appendChild(topic);
    scroller = topic.firstElementChild;
    scroller.classList.add('gal-pbody');
    scroller.oy = 'auto';
    scroller.clientHeight = 500;
    scroller.getBoundingClientRect = () => ({ left: -80, right: 920, top: 100, bottom: 600, height: 500 });
    c.WsCards.docked = () => [topic];
  }
  const entry = topic.querySelector('p');
  scroller.scrollHeight = 3000;
  scroller.scrollTop = 300;
  let y = 330;
  entry.getBoundingClientRect = () => ({ top: y, bottom: y + 100, height: 100 });
  c.innerWidth = 760;
  c.doc.elementsFromPoint = () => [entry];
  w.resetStats();
  return { ...w, entry, scroller, move(d) { y += d; } };
}

test('document centerline excludes the visible toolbar and bottom reply', () => {
  const w = secondaryScroller('document'), { c, entry, scroller } = w;
  const toolbar = w.el('div'), reply = w.el('div', { cls: ['reply'] });
  w.body.appendChild(toolbar);
  w.board.appendChild(reply);
  c.WsCards.toolbar = () => toolbar;
  toolbar.getBoundingClientRect = () => ({ top: 0, bottom: 60 });
  reply.getBoundingClientRect = () => ({ top: 680, bottom: 800 });
  let point;
  c.doc.elementsFromPoint = (x, y) => { point = [x, y]; return [entry]; };
  const kept = c.kit.keep(entry);
  assert.equal(kept.scroller, scroller);
  assert.deepEqual(point, [380, 370]);
  kept.end();
});

test('a board capture survives a busy read phase without running again after mutation', () => {
  const w = secondaryScroller('pane'), { c, scroller } = w;
  let now = 0;
  c.performance.now = () => now;
  c.wsReadPhase(() => { now += 100; });
  const token = c.BoardScroll.beginUpdate('board');
  w.move(35);
  c.BoardScroll.commitUpdate(token);
  w.drain();
  assert.equal(scroller.scrollTop, 335);
  assert.equal(c.kit.keeping(scroller), null);
});

for (const kind of ['document', 'pane']) {
  test(kind + ' combines the board transaction and nested history at one clipped centerline', () => {
    const w = secondaryScroller(kind), { c, entry, scroller } = w, b = c.BoardScroll;
    const band = c.boardReadingBand(scroller);
    assert.deepEqual([band.left, band.right, band.top, band.bot], kind === 'pane' ? [0, 760, 100, 600] : [0, 760, 0, 800]);
    const captures = [], capture = c.boardReadingCapture;
    c.boardReadingCapture = s => {
      if (s === scroller) captures.push(c.wsLayoutScheduler.phase());
      return capture(s);
    };
    const token = b.beginUpdate('board');
    token.arrivals = 1;
    w.move(40);
    const kept = c.kit.keep(entry);
    assert.equal(kept.scroller, scroller);
    assert.equal(c.kit.pin(entry).done, true);
    w.move(35);
    kept.apply();
    b.commitUpdate(token);
    w.drain();
    assert.deepEqual(captures, ['read']);
    assert.deepEqual(w.log.filter(v => v.startsWith('inner:')), ['inner:375']);
    assert.equal(c.kit.keeping(scroller), null);
    assert.equal(c.wbPill.unread, 1);
    const later = c.kit.keep(entry);
    w.move(54);
    later.apply();
    w.drain();
    assert.equal(scroller.scrollTop, 429);
  });

  for (const reason of ['input', 'jump', 'reset']) {
    test(kind + ' cancels a measured history correction on ' + reason, () => {
      const w = secondaryScroller(kind), { c, entry, scroller } = w;
      const kept = c.kit.keep(entry);
      w.move(70);
      const apply = kept.measure();
      assert.equal(typeof apply, 'function');
      assert.equal(c.kit.keeping(scroller), null, 'dropping this write cannot leak a range keep');
      if (reason === 'input') w.fire('wheel', { deltaY: 20 }, scroller);
      if (reason === 'jump') c.kit.jump(entry, { scroller, top: 650, behavior: 'instant' });
      if (reason === 'reset') c.BoardScroll.reset();
      apply();
      assert.equal(scroller.scrollTop, reason === 'jump' ? 650 : 300);
      c.kit.dispose();
    });
  }
}

for (const o of ORIGINS) test('a removed held topic hands the line to the card below; later growth above holds it' + at(o), () => {
  const w = centered(reading(24, 3, o)), c = w.c, b = c.BoardScroll, next = c.anchorCards()[4], top = w.top;
  const token = b.beginUpdate('removed-topic');
  w.card.remove(); c.anchorCache = null;
  dirty(w, 'removed-topic', true); b.commitUpdate(token); w.drain();
  assert.equal(w.top, top, 'no navigation: the content below closes over the removed card');
  assert.ok(w.offset(next) < w.before + 40, 'the card below reaches the line');
  const landed = w.offset(next); w.resetStats();
  const above = c.anchorCards()[0]; above.h += 45;
  w.resize(above); w.drain(); stable(w, next, landed);
  assert.equal(w.writes.length, 1, 'the new anchor holds late growth without navigation');
});

for (const o of ORIGINS) {
  test('keep() holds the reference across a mutation above it' + at(o), () => {
    const w = reading(24, 3, o), b = w.c.BoardScroll;
    for (const offset of [undefined, w.before]) {
      const before = w.offset(w.ref), k = b.keep(w.ref, offset === undefined ? {} : { offset });
      beforeNode(w).h += 45; k.apply(); w.drain(); stable(w, w.ref, before);
      assert.equal(w.writes.length, 1, 'keep compensates the growth once');
      assert.equal(b.keeping(), null); w.resetStats();
    }
  });
  test('restoreNode lands the card at its persisted scrollport offset' + at(o), () => {
    const w = reading(24, 3, o), b = w.c.BoardScroll, card = w.c.anchorCards()[7];
    assert.equal(b.restoreNode(card, 37), true); w.drain();
    assert.ok(Math.abs(w.offset(card) - 37) <= 0.5, 'restored offset ' + w.offset(card));
    assert.equal(w.writes.length, 1); assert.equal(w.stats.finalReads, 0);
  });
}

test('all old cards removed selects first eligible fresh card; an empty board becomes IDLE', () => {
  const w = reading(), c = w.c, b = c.BoardScroll, h = b.beginUpdate('replace-all');
  for (const n of [...w.board.children]) n.remove();
  const hidden = w.card.cloneNode(true); hidden.hidden = true; w.board.appendChild(hidden);
  const first = w.card.cloneNode(true); first.setAttribute('data-topic', 'fresh'); first.setAttribute('id', 'fresh'); w.board.appendChild(first); c.anchorCache = null;
  c.anchorSettle(null); b.commitUpdate(h); w.drain();
  assert.equal(c.anchorId(c.anchorCurrent()), 't:fresh');
  const empty = b.beginUpdate('empty'); for (const n of [...w.board.children]) n.remove(); c.anchorCache = null;
  c.anchorSettle(null); b.commitUpdate(empty); w.drain();
  assert.equal(b.state(), 'IDLE'); assert.equal(b.keeping(), null);
  w.advance(5000); w.drain(); assert.equal(w.frames.size, 0); assert.equal(w.timers.size, 0);
});

test('inner and docked viewKit restores remain independent of the outer transaction', () => {
  const w = reading(), c = w.c, inner = w.el('div', { cls: ['gal-pbody'], overflowY: 'auto', clientHeight: 150 });
  inner.scrollHeight = 900; w.body.appendChild(inner);
  const padding = w.el('div', { offsetHeight: 70 }), ref = w.el('p', { attrs: { id: 'docked-read' }, offsetHeight: 50 }); inner.appendChild(padding); inner.appendChild(ref);
  const dock = c.kit.keep(ref, { scroller: inner, offset: 70 });
  padding.h += 35;
  const top = w.top; dock.apply(); assert.equal(w.top, top, 'inner apply never moves #bcol');
  assert.equal(inner.ownTop, 35);
});

test('height message source/key checks and zero/oversized reports cannot corrupt board geometry', () => {
  // The inserted frame is a real geometry change: its observer delivery settles before the reports.
  const w = reading(), f = w.frame(beforeNode(w)); w.resize(w.card); w.drain(); w.resetStats();
  w.height(f, 500, { docKey: 'foreign' }); w.height(f, 100000); w.height(f, -1); w.drain();
  assert.equal(f.style.height, '40px'); assert.equal(w.writes.length, 0);
  w.height(f, 40); w.drain(); assert.equal(w.writes.length, 0, 'identical height is inert');
  w.height(f, 0); w.drain(); assert.ok(w.top >= 0); assert.ok(Number.isFinite(w.top));
});

test('ordinary scroll/idle retain read budgets and bounded 1.5*viewH mount band', () => {
  const w = reading(100, 40), c = w.c;
  const wi = c.WsBoardAnchor.windowInfo();
  assert.ok(wi.end - wi.start + 1 <= 24, 'bounded 1.5*viewH band on 100-card board');
  w.resetStats(); w.fire('wheel', { deltaY: 30 }); w.native(w.top + 30);
  assert.equal(w.stats.top, 0, 'native listeners never read top'); assert.equal(w.stats.height, 0);
  w.tick(); assert.equal(w.stats.top, 1, 'one sampled outer top per ordinary frame'); assert.equal(w.stats.height, 0, 'cached heights');
  w.advance(281); w.drain(); w.resetStats();
  for (let i = 0; i < 6; i++) { w.tick(); w.advance(1000); }
  assert.equal(w.frames.size, 0); assert.equal(w.timers.size, 0); assert.equal(w.stats.rect + w.stats.top + w.stats.height + w.stats.dimensions + w.stats.dom, 0, 'clean idle performs no DOM work');
});

test('prefix stage height shrinks directly when tail card is removed (no runway delay)', () => {
  const w = reading(30, 26), c = w.c, original = parseFloat(w.board.style.minHeight);
  const input = w.input(); input.order.pop(); delete input.topics.t29;
  w.swap(input); w.drain();
  const nextH = parseFloat(w.board.style.minHeight);
  assert.ok(nextH < original, 'removing tail lowers stage height');
  assert.equal(nextH, Math.ceil(c.BoardViewport.model().boardHeight()));
  assert.equal(w.frames.size, 0);
});

for (const warm of [false, true]) test((warm ? 'warm' : 'cold') + ' lifecycle/history boot binds before keep, uses the real scheduler and preserves one contiguous read batch', () => {
  const w = createWorld(12), c = w.c, b = c.BoardScroll;
  const history = w.el('div', { cls: ['wb-history'] }), live = w.el('div', { cls: ['history-live'], offsetHeight: 80 });
  history.appendChild(live); w.nodes[0].appendChild(history);
  let rollingQueued = 0;
  Object.assign(c, {
    histories: () => [history], gaps: () => [], syncGapAttrs() {}, trackRolling() {}, restoreUnfolded() {}, rollingSweep() {}, rollingHosts: new Map(), queueRolling() { rollingQueued++; }, panelState: null, initialOps: null, topicVisible() { return true; }, resume() {}, fillLater() {}, fill() {}, progressBatch() {}, arm() {},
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
  assert.ok(keeps >= 1, 'real navigation init performs transaction keep via BoardScroll owner');
  assert.equal(w.stats.finalReads, 0);
  assert.equal(w.bcol.listeners.get('wheel').length, 1); assert.equal(w.bcol.wbScrollOwner, true); assert.equal(w.bcol.style.overflowAnchor, 'none');
  w.resize(live);
  assert.equal(rollingQueued, 1, 'history ResizeObserver delivery reaches the rolling scheduler stub');
});

test('new unmeasured off-window shells reach off-window state cleanly', () => {
  const w = reading(), next = w.input(), fresh = w.createCard('new-far-shell');
  fresh.querySelector('.tbody').appendChild(w.el('div', { offsetHeight: 400 }));
  next.topics['new-far-shell'] = fresh; next.order.push('new-far-shell');
  w.swap(next); w.drain();
  const live = w.board.querySelector('[data-topic="new-far-shell"]'); assert.ok(live);
  assert.equal(live.hasAttribute('data-wb-offwindow'), true, 'new far shell reaches off-window state');
  assert.equal(w.stats.finalReads, 0);
});

test('frame height work visits a bounded active window on both 40-card and 1000-card boards', t => {
  const visits = [];
  for (const count of [40, 1000]) {
    const w = reading(count, 20), c = w.c, f = w.frame(beforeNode(w));
    w.resize(w.card); w.drain(); w.resetStats();
    let reads = 0;
    c.anchorCache.list = new Proxy(c.anchorCache.list, { get(target, key, receiver) { if (/^\d+$/.test(String(key))) reads++; return Reflect.get(target, key, receiver); } });
    const oldVisits = c.virtualStats.slotVisits;
    w.height(f, 160); w.drain();
    w.resize(w.card); w.drain();
    visits.push(reads + c.virtualStats.slotVisits - oldVisits);
  }
  assert.ok(visits[1] <= visits[0] + 64, 'height work must not scale with total card count: ' + visits);
  t.diagnostic('frame-height card visits: 40-card board=' + visits[0] + ', 1000-card board=' + visits[1]);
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

test('restore clamps a wholly hidden card to retain its last 120 pixels', () => {
  const w = reading(), c = w.c, b = c.BoardScroll;
  const wi = c.WsBoardAnchor.windowInfo(), height = wi.heightOf(w.card);
  assert.equal(b.restoreNode(w.card, -height - 20), true);
  w.drain();
  assert.equal(w.top, wi.posOf(w.card) + Math.max(0, height - 120));
  assert.equal(w.writes.length, 1);
  assert.equal(w.stats.finalReads, 0);
});

// Post-navigation bounce regressions: a navigation owns the place it lands.
const near = (a, b, why) => assert.ok(Math.abs(a - b) <= 0.5, why + ': ' + a + ' vs ' + b);
function navTo(w, i) { const n = w.c.anchorCards()[i]; w.c.WsBoardAnchor.select(n, { smooth: false }); w.drain(); return n; }

test('#1 navigation closes a leaked keep: later frame heights and updates never snap back', () => {
  const w = reading(), c = w.c, b = c.BoardScroll, leaked = c.kit.keep(w.ref, { scroller: w.bcol });
  assert.ok(b.keeping(), 'an unfinished keep is open');
  const target = navTo(w, 12), landed = w.offset(target);
  assert.equal(b.keeping(), null, 'select closes the open keep');
  const f = w.frame(target); w.resize(target); w.drain();
  w.height(f, 300); w.tick(); w.drain(); w.resize(target); w.drain();
  const t = b.beginUpdate('sse'); dirty(w, 'sse', true); b.commitUpdate(t); w.drain();
  leaked.apply(); leaked.end(); w.drain();
  near(w.offset(target), landed, 'target stays where navigation landed it');
  const k = c.kit.keep(target, { scroller: w.bcol }); b.jump(w.top + 30, { force: true }); w.drain();
  assert.equal(b.keeping(), null, 'jumpTo closes an open keep'); k.apply();
  c.kit.keep(target, { scroller: w.bcol }); w.fire('wheel', { deltaY: 5 });
  assert.equal(b.keeping(), null, 'user input closes an open keep');
});

test('#2 land holds the target at its landed offset, instant and smooth; the center anchor holds it after', () => {
  for (const smooth of [false, true]) {
    const w = reading(), c = w.c, card = c.anchorCards()[5], n = card.querySelector('p'), from = w.top, off = w.offset(n), t = from + off - 300;
    c.WsBoardAnchor.land(n, t, smooth, off); w.drain();
    if (smooth) { w.native(t); w.fire('scrollend'); w.drain(); }
    near(w.offset(n), 300, 'landed centered (' + (smooth ? 'smooth' : 'instant') + ')');
    card.querySelector('[data-before]').h += 120; w.resize(card); w.drain();
    near(w.offset(n), 300, 'geometry frame keeps the landed offset, never the pre-jump ' + off);
  }
});

test('#3 select leaves the left topic behind: growth in it above the view is compensated', () => {
  const w = reading(), c = w.c, b = c.BoardScroll, t0 = b.beginUpdate('prime'); b.commitUpdate(t0); w.drain();
  const target = navTo(w, 5);
  assert.equal(c.BoardViewport.reading().key, 't:t5');
  const landed = w.offset(target), t = b.beginUpdate('sse');
  w.card.querySelector('[data-after]').h += 45; dirty(w, 'sse', true); b.commitUpdate(t); w.drain();
  near(w.offset(target), landed, 'growth in the left topic above the view is compensated');
  assert.notEqual(c.boardReadingCapture(w.bcol).key, 't:t3', 'the anchor is on the line, never the left topic');
});

test('#4 a landed key jump reads at its card: the partly visible card above is compensated; a user scroll reads the view', () => {
  const w = reading(), c = w.c, target = navTo(w, 8), above = c.anchorCards()[7];
  assert.ok(w.offset(above) < 0 && w.offset(above) + above.actualHeight() > 0, 'card above is partly visible');
  assert.equal(c.BoardViewport.reading().key, 't:t8');
  const landed = w.offset(target);
  above.h += 400; w.resize(above); w.drain();
  near(w.offset(target), landed, 'lazy growth above the target is compensated');
  w.fire('wheel', { deltaY: 900 }); w.native(w.top + 1500); w.drain(); w.advance(281); w.drain();
  assert.notEqual(c.BoardViewport.reading().key, 't:t8', 'a user scroll past the selection reads the scrolled-to card');
});

test('a glide landing keeps its place through the native tail and long after; user input moves the anchor with it', () => {
  const w = reading(), c = w.c, card = c.anchorCards()[5], n = card.querySelector('p'), off = w.offset(n), t = w.top + off - 300;
  c.WsBoardAnchor.land(n, t, true, off); w.drain();
  w.native(t - 2); w.drain(); w.native(t); w.drain(); w.fire('scrollend'); w.drain();
  near(w.offset(n), 300, 'the glide\'s own last steps and still scrollend are no user motion');
  w.advance(1600); w.drain();
  card.querySelector('[data-before]').h += 120; w.resize(card); w.drain();
  near(w.offset(n), 300, 'geometry long after the landing keeps the landed offset');
  assert.equal(w.timers.size, 0, 'no timer holds the place');
  w.fire('wheel', { deltaY: 5 }); w.native(w.top + 5); w.drain(); w.advance(281); w.drain();
  card.querySelector('[data-before]').h += 60; w.resize(card); w.drain();
  near(w.offset(n), 295, 'after user input the anchor holds where the user scrolled, never the landing');
});

test('item navigation then topic navigation: later frames, observer heights and updates never drag back to the item', () => {
  const w = reading(), c = w.c, b = c.BoardScroll, item = c.anchorCards()[5].querySelector('p'), off = w.offset(item);
  c.WsBoardAnchor.land(item, w.top + off - 300, false, off); w.drain();
  const leaked = c.kit.keep(item, { scroller: w.bcol });
  const target = navTo(w, 12), landed = w.offset(target);
  assert.equal(b.keeping(), null, 'the topic navigation closes the leaked keep');
  const f = w.frame(target); w.height(f, 260); w.tick(); w.drain(); w.resize(target); w.drain();
  c.anchorCards()[11].querySelector('[data-after]').h += 300; w.resize(c.anchorCards()[11]); w.drain();
  const t = b.beginUpdate('sse'); dirty(w, 'sse', true); b.commitUpdate(t); w.drain();
  leaked.apply(); w.advance(1600); w.drain();
  near(w.offset(target), landed, 'the second navigation holds; the item never pulls back');
});

test('#5 kit.idle reads the board owner\'s navigation state; kit.pin on the board is inert', () => {
  const w = reading(), c = w.c, b = c.BoardScroll;
  assert.equal(c.kit.idle(w.bcol), true, 'a settled board is idle');
  const p = c.kit.pin(w.ref), top = w.top;
  assert.equal(p.done, true); p.apply(); p.end(); w.drain();
  assert.equal(w.top, top); assert.equal(c.kit.idle(w.bcol), true, 'no board pin exists to hold it busy');
  b.jump(top + 300, { behavior: 'smooth' }); w.drain();
  assert.equal(c.kit.idle(w.bcol), false, 'a glide holds the board busy');
  w.native(top + 300); w.fire('scrollend'); w.drain();
  assert.equal(c.kit.idle(w.bcol), true);
});

test('S88-I2: center anchor rebases named parent and card offsets with picked entry before fallback', () => {
  for (const o of ORIGINS) {
    // 1. Named parent moves inside card (+60) and grows inside itself above picked (+90),
    //    then picked is lost: fallback holds named parent with zero drift, and a shrink clamps to its bottom.
    const w = reading(24, 3, o), b = w.c.BoardScroll;
    const wrap = w.el('div', { attrs: { id: 'wrap-t3', 'data-entry': 'wrap-t3' } });
    const innerBefore = w.el('div', { offsetHeight: 80 });
    const inner = w.el('p', { offsetHeight: 40 });
    const innerAfter = w.el('div', { offsetHeight: 200 });
    wrap.appendChild(innerBefore); wrap.appendChild(inner); wrap.appendChild(innerAfter);
    w.ref.replaceWith(wrap); w.resize(w.card); w.drain();
    centered(w, inner);
    const wrapAtCapture = w.offset(wrap);
    // Frame 1: growth above wrap (+60) and inside wrap above picked (+90) keeps picked live -> rebase.
    const t1 = b.beginUpdate('rebase-parents');
    beforeNode(w).h += 60;
    innerBefore.h += 90;
    dirty(w, 'rebase-parents', true); b.commitUpdate(t1); w.drain();
    stable(w, inner, w.before);
    // Frame 2a: picked replaced by unnamed content while wrap keeps height -> fallback must not double-compensate +60.
    const t2 = b.beginUpdate('fallback-parent-steady');
    inner.replaceWith(w.el('div', { offsetHeight: 40 }));
    dirty(w, 'fallback-parent-steady', true); b.commitUpdate(t2); w.drain();
    stable(w, wrap, wrapAtCapture - 90);

    // 2. Growth inside named parent (+90), then picked removed and parent shrinks to 150
    //    (old captured offset 100 < 150 < rebased offset 190) -> must clamp to parent bottom at the reading line.
    const w2 = reading(24, 3, o), b2 = w2.c.BoardScroll;
    const wrap2 = w2.el('div', { attrs: { id: 'wrap2-t3', 'data-entry': 'wrap2-t3' } });
    const ib2 = w2.el('div', { offsetHeight: 80 }), in2 = w2.el('p', { offsetHeight: 40 }), ia2 = w2.el('div', { offsetHeight: 200 });
    wrap2.appendChild(ib2); wrap2.appendChild(in2); wrap2.appendChild(ia2);
    w2.ref.replaceWith(wrap2); w2.resize(w2.card); w2.drain();
    centered(w2, in2);
    const r1 = b2.beginUpdate('rebase-offset');
    beforeNode(w2).h += 60;
    ib2.h += 90;
    dirty(w2, 'rebase-offset', true); b2.commitUpdate(r1); w2.drain();
    stable(w2, in2, w2.before);
    const r2 = b2.beginUpdate('fallback-parent-clamp');
    in2.remove(); ib2.h = 50; ia2.h = 100; // wrap2 height is now 150 < rebased offset 190
    dirty(w2, 'fallback-parent-clamp', true); b2.commitUpdate(r2); w2.drain();
    near(w2.offset(wrap2) + 150, w2.before + 20, 'named parent clamps to bottom using rebased offset' + at(o));

    // 3. Card fallback after growth above picked inside the card: rebased card offset clamps to card bottom.
    const w3 = reading(24, 3, o), b3 = w3.c.BoardScroll;
    centered(w3); // card height = 60 + 80 + 40 + 160 = 340; card.offset = 160
    const u1 = b3.beginUpdate('rebase-card-offset');
    beforeNode(w3).h += 120; // picked shifts +120; card.offset rebases 160 -> 280
    dirty(w3, 'rebase-card-offset', true); b3.commitUpdate(u1); w3.drain();
    stable(w3, w3.ref, w3.before);
    const u2 = b3.beginUpdate('fallback-card-clamp');
    w3.ref.remove(); beforeNode(w3).h = 40; w3.card.querySelector('[data-after]').h = 120; // card height 60+40+120=220 (160 < 220 < 280)
    dirty(w3, 'fallback-card-clamp', true); b3.commitUpdate(u2); w3.drain();
    near(w3.offset(w3.card) + 220, w3.before + 20, 'card fallback clamps to bottom using rebased offset' + at(o));
  }
});

test('board-json skips section rebind, wbForm and pill redraw on metadata-only mutations while binding real insertions and lifecycle changes', () => {
  const w = createWorld(2), c = w.c;
  const resetHandlers = [];
  c.onSessionReset = f => resetHandlers.push(f);
  c.shell = false;
  c.boardHome = () => {};
  c.boardApplyPending = () => {};
  c.boardApplied = () => {};
  c.boardPending = Object.create(null);
  c.boardOffered = null;
  c.boardChanges = [];
  c.boardRendered = null;
  c.boardLatest = null;
  c.syncWbUpdateItems = () => {};
  c.anchorNode = k => w.board.querySelector('[data-topic="' + k.slice(2) + '"]');

  const calls = { bind: [], wbForm: 0, historyInit: [], historyCapture: [], ago: [], indexFrames: 0, pillUpdate: 0, replyBind: [], queued: [] };
  c.queueRegionApply = req => { calls.queued.push(req); };
  c.wbBindBoard = target => { calls.bind.push(target); if (c.wbHistory) c.wbHistory.init(target); };
  c.wbForm = () => { calls.wbForm++; };
  c.wbAgo = root => { calls.ago.push(root); };
  c.indexFrames = () => { calls.indexFrames++; };
  c.wbPill = { pending: 0, home: c.boardHome, apply: c.boardApplyPending, update() { calls.pillUpdate++; } };
  c.WsTopicReply = { isOpen: () => false, activeTopic: () => '', activeBar: () => null, bind(root) { calls.replyBind.push(root); } };
  c.wbHistory = {
    ...c.kit,
    init(root) { calls.historyInit.push(root); },
    capture(sec) { calls.historyCapture.push(sec); return []; },
  };
  c.boardPendingNames = () => Object.keys(c.boardPending);
  c.boardRecordPending = () => { c.boardChanges = Object.keys(c.boardPending).map(k => ({ names: [k] })); };
  c.boardPendingBadge = () => {
    c.wbPill.pending = c.boardPendingNames().length;
    c.wbPill.home = c.boardHome;
    c.wbPill.apply = c.boardApplyPending;
    c.wbPill.beforeNavigate = c.boardBeforeNavigate;
    c.wbPill.update();
  };

  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), c, { filename: 'dashboard-board-json.js' });

  const applied = new Map(), topics = new Map();
  let nextPatch = () => ({ status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 });
  let ctrlOpts = null;
  c.boardJsonModule = {
    ...require('../../../frontend/src/board-json.ts'),
    defaultIsProtected: () => false,
    patchBoardShell: () => true,
    appendHTML() {},
    createCompositionTracker: () => ({ isComposing: () => false, dispose() {} }),
    createBoardJson(opts) {
      ctrlOpts = opts;
      return {
        resetProjection() { applied.clear(); topics.clear(); },
        applied: name => applied.get(name),
        topic: name => topics.get(name),
        adopt: () => false,
        forgetApplied: name => applied.delete(name),
        patchTopic(sec, name) { return nextPatch(sec, name); },
        stats: () => ({}),
      };
    },
  };
  c.boardJsonComposition = c.boardJsonModule.createCompositionTracker();
  c.boardJsonCreate();
  c.boardJsonActive = true;
  c.boardJsonSlow = false;
  c.boardJsonAppliedShell = 'shell-v1';

  const sec0 = w.board.querySelector('[data-topic="t0"]');
  const sec1 = w.board.querySelector('[data-topic="t1"]');
  const hist = w.el('div', { cls: ['wb-history'] });
  hist.appendChild(w.el('div', { cls: ['history-live'] }));
  sec0.appendChild(hist);
  const asks = w.el('div', { cls: ['tbody', 'wb-asks'] });
  sec0.appendChild(asks);

  const makeTopic = (name, th, entries = ['e1'], itemsOrder = ['i1'], status = 'open') => ({
    name, th, after: '',
    entries_order: entries.slice(),
    entries: Object.fromEntries(entries.map(e => [e, { node: e, kind: 'entry' }])),
    items_order: itemsOrder.slice(),
    items: Object.fromEntries(itemsOrder.map(id => [id, { node: id, class: 'policy', status }])),
    settled_items: [],
  });
  const makeInput = (rev, t0, t1) => {
    const tMap = Object.create(null);
    tMap.t0 = sec0.cloneNode(true); tMap.t1 = sec1.cloneNode(true);
    return { boardJson: true, order: ['t0', 't1'], topics: tMap, hashes: { t0: t0.th, t1: t1.th }, rev, shellHTML: 'shell-v1', before: [], after: [] };
  };

  applied.set('t0', makeTopic('t0', 'th0-a'));
  applied.set('t1', makeTopic('t1', 'th1-a', [], []));
  topics.set('t0', makeTopic('t0', 'th0-b'));
  topics.set('t1', makeTopic('t1', 'th1-a', [], []));

  const resetCalls = () => {
    calls.bind.length = calls.historyInit.length = calls.historyCapture.length = calls.ago.length = calls.replyBind.length = 0;
    calls.wbForm = calls.indexFrames = calls.pillUpdate = 0;
  };

  // 1. Metadata/header-only mutation with unchanged history & items: zero section rebind, zero wbForm, zero pill redraw.
  nextPatch = (sec, name) => {
    if (name === 't0') {
      sec.setAttribute('data-th', 'th0-b');
      applied.set('t0', topics.get('t0'));
      return { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 2 };
    }
    return { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 };
  };
  let inp = makeInput('r2', topics.get('t0'), topics.get('t1'));
  c.boardJsonInput = inp;
  c.boardJsonPrepare('r2', inp)();
  assert.equal(calls.bind.length, 0);
  assert.equal(calls.historyInit.length, 0);
  assert.equal(calls.historyCapture.length, 0);
  assert.equal(calls.wbForm, 0);
  assert.equal(calls.indexFrames, 0);
  assert.equal(calls.pillUpdate, 0);
  assert.deepEqual(calls.ago, [sec0]);

  // 2. Non-interactive metadata node insertion (.trecap) skips vpBindSec and wbForm.
  resetCalls();
  const recap = w.el('div', { cls: ['trecap'] });
  sec0.insertBefore(recap, hist);
  applied.set('t0', topics.get('t0'));
  topics.set('t0', makeTopic('t0', 'th0-c'));
  nextPatch = (_sec, name) => name === 't0'
    ? (applied.set('t0', topics.get('t0')), { status: 'patched', deferred: [], conflicts: [], inserted: [recap], mutations: 1 })
    : { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 };
  inp = makeInput('r3', topics.get('t0'), topics.get('t1'));
  c.boardJsonInput = inp;
  c.boardJsonPrepare('r3', inp)();
  assert.equal(calls.bind.length, 0);
  assert.equal(calls.wbForm, 0);
  assert.equal(calls.historyInit.length, 0);
  assert.equal(calls.indexFrames, 1);

  // 3. Real control insertion inside .tbody.wb-asks binds .tbody.wb-asks, never section or .wb-history.
  resetCalls();
  const askCard = w.el('div', { cls: ['card', 'policy'], attrs: { 'data-id': '2' } });
  asks.appendChild(askCard);
  topics.set('t0', makeTopic('t0', 'th0-d', ['e1'], ['i1', 'i2']));
  nextPatch = (_sec, name) => name === 't0'
    ? (applied.set('t0', topics.get('t0')), { status: 'patched', deferred: [], conflicts: [], inserted: [askCard], mutations: 1 })
    : { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 };
  inp = makeInput('r4', topics.get('t0'), topics.get('t1'));
  c.boardJsonInput = inp;
  c.boardJsonPrepare('r4', inp)();
  assert.deepEqual(calls.bind, [asks]);
  assert.equal(calls.bind.includes(sec0), false);
  assert.equal(calls.wbForm, 1);
  assert.equal(calls.pillUpdate, 1);

  // 4. Direct .wb-treply insertion binds WsTopicReply without passing section to vpBindSec.
  resetCalls();
  const treply = w.el('div', { cls: ['wb-treply'], attrs: { 'data-treply-topic': 't0' } });
  sec0.appendChild(treply);
  topics.set('t0', makeTopic('t0', 'th0-e', ['e1'], ['i1', 'i2']));
  nextPatch = (_sec, name) => name === 't0'
    ? (applied.set('t0', topics.get('t0')), { status: 'patched', deferred: [], conflicts: [], inserted: [treply], mutations: 1 })
    : { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 };
  inp = makeInput('r5', topics.get('t0'), topics.get('t1'));
  c.boardJsonInput = inp;
  c.boardJsonPrepare('r5', inp)();
  assert.deepEqual(calls.replyBind, [sec0]);
  assert.equal(calls.bind.length, 0);
  assert.equal(calls.wbForm, 0);

  // 5. History membership change captures history and binds section.
  resetCalls();
  topics.set('t0', makeTopic('t0', 'th0-f', ['e1', 'e2'], ['i1', 'i2']));
  nextPatch = (_sec, name) => name === 't0'
    ? (applied.set('t0', topics.get('t0')), { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 1 })
    : { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 };
  inp = makeInput('r6', topics.get('t0'), topics.get('t1'));
  c.boardJsonInput = inp;
  c.boardJsonPrepare('r6', inp)();
  assert.deepEqual(calls.historyCapture, [sec0]);
  assert.deepEqual(calls.bind, [sec0]);
  assert.deepEqual(calls.historyInit, [sec0]);
  assert.equal(calls.pillUpdate, 1);

  // 6. Conflict dismissal binds inserted replacement safely and marks reconciliation dirty.
  resetCalls();
  const corrWrap = w.el('div', { cls: ['timeline-ask'] });
  const corrBtn = w.el('button', { attrs: { 'data-bpc-trigger': '1' } });
  corrWrap.appendChild(corrBtn);
  asks.appendChild(corrWrap);
  ctrlOpts.onConflictDismissed('t0', 'i1', { status: 'patched', deferred: [], conflicts: [], inserted: [corrBtn], mutations: 1 });
  assert.deepEqual(calls.bind, [corrWrap]);
  assert.equal(calls.bind.includes(sec0), false);

  // 7. Pending badge updates both when deferred appears and when it clears back to 0.
  resetCalls();
  topics.set('t0', makeTopic('t0', 'th0-g', ['e1', 'e2'], ['i1', 'i2']));
  nextPatch = (_sec, name) => name === 't0'
    ? { status: 'deferred', deferred: ['i1'], conflicts: [], inserted: [], mutations: 0 }
    : { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 };
  inp = makeInput('r7', topics.get('t0'), topics.get('t1'));
  c.boardJsonInput = inp;
  c.boardJsonPrepare('r7', inp)();
  assert.equal(c.wbPill.pending, 1);
  assert.equal(calls.pillUpdate, 1);

  resetCalls();
  nextPatch = (_sec, name) => name === 't0'
    ? (applied.set('t0', topics.get('t0')), { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 })
    : { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 };
  inp = makeInput('r8', topics.get('t0'), topics.get('t1'));
  c.boardJsonInput = inp;
  c.boardJsonPrepare('r8', inp)();
  assert.equal(c.wbPill.pending, 0);
  assert.equal(calls.pillUpdate, 1);

  // 8. Capture the incoming order before patching. Only rebind the form
  // when a change actually reaches the applied projection on release.
  resetCalls();
  const prior = applied.get('t0');
  const incoming = makeTopic('t0', 'th0-h', ['e2', 'e1'], ['i1', 'i2']);
  incoming.items.i1.held = true;
  topics.set('t0', incoming);
  nextPatch = (_sec, name) => {
    if (name !== 't0') return { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: 0 };
    assert.deepEqual(calls.historyCapture, [sec0]);
    applied.set(name, { ...incoming, th: prior.th, items: prior.items });
    return { status: 'deferred', deferred: ['i1'], conflicts: [], inserted: [], mutations: 1 };
  };
  inp = makeInput('r9', incoming, topics.get('t1'));
  c.boardJsonInput = inp;
  c.boardJsonPrepare('r9', inp)();
  assert.equal(calls.wbForm, 0);
  resetCalls();
  nextPatch = (_sec, name) => {
    applied.set(name, topics.get(name));
    return { status: 'patched', deferred: [], conflicts: [], inserted: [], mutations: name === 't0' ? 1 : 0 };
  };
  c.boardJsonPrepare('r9', inp)();
  assert.equal(calls.historyCapture.length, 0);
  assert.equal(calls.wbForm, 1);

  // 9. Session reset downgrades cleanly.
  resetHandlers.forEach(fn => fn());
  assert.equal(applied.size, 0);
  assert.equal(topics.size, 0);
  assert.equal(c.boardJsonPrepare('r9', inp), null);
});
