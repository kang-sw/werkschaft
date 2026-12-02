'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const vm = require('node:vm');
const { createWorld, fn } = require('./board-scroll-update-harness.cjs');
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

for (const originAfter of [47, 87]) test('production memo restores a hidden warm reading line with board origin 47 -> ' + originAfter, t => {
  const geometry = { colTop: 91, clientTop: 3, boardOriginY: 47 }, w = createWorld(1, geometry), c = w.c, node = w.nodes[0];
  c.top = c; c.memos = {};
  vm.runInContext(fn('shell.js', 'memo'), c);
  c.WsShell = { memo: c.memo };
  for (const name of ['shellMemo', 'boardOffsetSave', 'boardOffsetTake']) vm.runInContext(fn('dashboard-session-view.js', name), c);
  node.querySelector('[data-before]').h = 320; node.querySelector('[data-after]').h += 1600;
  w.select(0);
  const visualOffset = () => node.getBoundingClientRect().top - w.bcol.getBoundingClientRect().top - w.bcol.clientTop;
  c.BoardScroll.jump(w.top + visualOffset() + 138, { knownTop: w.top, max: 99200, pin: false });
  c.BoardScroll.remember(node.querySelector('p'));
  const saved = visualOffset(); w.resetStats(); c.boardOffsetSave();
  assert.equal(w.stats.rect + w.stats.height + w.stats.dimensions, 0, 'saving uses the measured origin without another geometry probe');
  assert.equal(w.stats.top, 1, 'only the existing native scroll sample is read');
  const memo = c.shellMemo('ws.board-offset', 32, 0), raw = memo.get(c.location.pathname);
  assert.equal(raw.split(String.fromCharCode(10))[0], "t:t0");
  assert.ok(Number.isFinite(Number(raw.split(String.fromCharCode(10))[1])));
  let takes = 0; const take = c.boardOffsetTake;
  c.boardOffsetTake = key => { takes++; return take(key); };
  c.BoardViewport.reset(); w.board.appendChild(node); c.sessionStorage.getItem = () => 't:t0';
  c.anchorSized.bounded = true; c.anchorSized.h = 0; w.bcol.clientHeight = 0;
  c.BoardViewport.mount(w.bcol); c.anchorSettle(); c.BoardViewport.ready();
  assert.equal(memo.get(c.location.pathname), raw, 'hidden layout retains the actual host memo');
  assert.equal(takes, 0);
  geometry.boardOriginY = originAfter; c.anchorRailInset = () => 82;
  w.bcol.clientHeight = 800; c.anchorSized.h = 800; c.BoardScroll.measure(w.top, 99200);
  const update = c.BoardScroll.beginUpdate('reveal');
  c.anchorSettle(); c.BoardViewport.ready(); c.BoardScroll.commitUpdate(update); w.drain();
  t.diagnostic(JSON.stringify({ raw, saved, restored: visualOffset(), originBefore: 47, originAfter }));
  near(visualOffset(), saved, 'production save/take visual reading line');
  assert.equal(takes, 1); assert.equal(memo.get(c.location.pathname), undefined);
  near(c.BoardViewport.geometry().boardOriginY, originAfter, 'ordinary reveal refreshes cached origin');
  const ref = node.querySelector('p'), y = ref.getBoundingClientRect().top;
  node.querySelector('[data-before]').h += 72; w.resize(node); w.drain();
  near(ref.getBoundingClientRect().top, y, 'restored inner reference after resize');
  c.anchorSettle(); w.drain(); assert.equal(takes, 1, 'repeated reveal does not take twice');
  const current = visualOffset(); c.boardOffsetSave();
  assert.equal(Number(memo.get(c.location.pathname).split(String.fromCharCode(10))[1]), Math.round(current), 'the next save uses the new measured origin');
  c.BoardViewport.reset(); w.board.appendChild(node); c.anchorSized.bounded = true; c.anchorSized.h = 800;
  c.BoardViewport.mount(w.bcol); c.anchorSettle(); c.BoardViewport.ready(); w.drain();
  near(visualOffset(), Math.round(current), 'visible mount uses the same memo conversion');
  assert.equal(memo.get(c.location.pathname), undefined, 'visible restore also deletes the memo');
});

function pendingDocumentRestore(pending = true, requested = 138) {
  const geometry = { colTop: 91, clientTop: 3, boardOriginY: 47 }, w = createWorld(1, geometry), c = w.c, node = w.nodes[0];
  node.innerHTML = ''; node.h = 32;
  const body = w.el('div', { cls: ['tdoc'] }); node.appendChild(body);
  const frame = w.frame(body); frame.setAttribute('data-srcdoc', '<p>document</p>'); frame.style.height = '1096px';
  w.select(0); c.top = c; c.memos = {};
  vm.runInContext(fn('shell.js', 'memo'), c); c.WsShell = { memo: c.memo };
  for (const name of ['shellMemo', 'boardOffsetSave', 'boardOffsetTake']) vm.runInContext(fn('dashboard-session-view.js', name), c);
  const offset = () => node.getBoundingClientRect().top - w.bcol.getBoundingClientRect().top - w.bcol.clientTop;
  c.BoardScroll.jump(w.top + offset() + requested, { knownTop: w.top, max: 99200, pin: false }); c.BoardScroll.remember(node);
  c.boardOffsetSave(); const saved = offset(), memo = c.shellMemo('ws.board-offset', 32, 0), raw = memo.get(c.location.pathname);
  c.BoardViewport.reset(); w.board.appendChild(node); c.sessionStorage.getItem = () => 't:t0';
  frame.style.height = ''; frame.wbFirst = true; if (!pending) frame.remove();
  if (typeof pending === 'function') pending(w, body, frame);
  const plans = [], withPlan = c.BoardViewport.withPlan;
  c.BoardViewport.withPlan = (plan, apply) => { if (plan.batch && plan.batch.restore) plans.push({ pending: !!plan.pendingRestore, offset: plan.restoreOffset }); return withPlan(plan, apply); };
  c.anchorSized.bounded = true; c.anchorSized.h = 0; w.bcol.clientHeight = 0;
  c.BoardViewport.mount(w.bcol); c.anchorSettle(); c.BoardViewport.ready();
  assert.equal(memo.get(c.location.pathname), raw);
  geometry.boardOriginY = 87; w.bcol.clientHeight = 800; c.anchorSized.h = 800; c.BoardScroll.measure(w.top, 99200);
  const update = c.BoardScroll.beginUpdate('reveal'); c.anchorSettle(); c.BoardViewport.ready(); c.BoardScroll.commitUpdate(update); w.drain();
  assert.equal(node.actualHeight(), 32); assert.equal(c.BoardScroll.hasReading(), true, 'the interim visible header has a baseline');
  assert.equal(memo.get(c.location.pathname), undefined, 'host memo is consumed only once');
  return { w, c, node, frame, offset, saved, geometry, plans };
}

test('a pending first document height retains the original memo intent through a 32 -> 1128 restore', () => {
  const { w, c, node, frame, offset, saved, plans } = pendingDocumentRestore();
  assert.equal(plans.at(-1).pending, true, 'restore waits for a known first height');
  w.height(frame, 1096); w.drain(); w.resize(node); w.drain();
  assert.equal(frame.wbFirst, false, 'the production frame adapter completed its first height');
  assert.equal(node.actualHeight(), 1128); near(offset(), saved, 'the first usable document restores the original reading line');
  w.height(frame, 1168); w.drain(); w.resize(node); w.drain();
  near(offset(), saved, 'ordinary later frame growth preserves the restored line');
});

test('a final short document still clamps a wholly hidden restore to the 120px visibility rule', () => {
  const { w, c, node, offset } = pendingDocumentRestore(false);
  let clamp; const withPlan = c.BoardViewport.withPlan;
  c.BoardViewport.withPlan = (plan, apply) => { if (typeof plan.restoreOffset === 'number') clamp = plan.restoreOffset; return withPlan(plan, apply); };
  c.BoardScroll.restoreNode(node, -138, true); w.drain();
  assert.equal(node.actualHeight(), 32); near(clamp, 0, 'a final 32px card clamps to its header');
  assert.ok(offset() >= 0, 'the short runway never hides that header');
  node.h = 172; c.BoardScroll.restoreNode(node, -300, true); w.drain();
  assert.equal(clamp, -52, 'a wholly hidden final card retains 120px of visible content');
  assert.ok(offset() + node.actualHeight() >= 120);
});

for (const cancel of ['user input', 'navigation', 'reset']) test(cancel + ' cancels a pending first-frame restore', () => {
  const { w, c, node, frame, offset, saved, plans } = pendingDocumentRestore();
  assert.equal(plans.at(-1).pending, true, 'cancellation starts with an armed pending restore');
  if (cancel === 'reset') {
    c.BoardViewport.reset(); w.board.appendChild(node); c.sessionStorage.getItem = () => null;
    c.BoardViewport.mount(w.bcol); c.anchorSized.bounded = true; c.anchorSized.h = 800; c.BoardScroll.measure(w.top, 99200); c.anchorSettle(); c.BoardViewport.ready(); w.drain();
  } else if (cancel === 'user input') {
    w.fire('wheel', { deltaY: 20 }); w.native(w.top + 20); w.drain(); w.advance(281); w.drain();
  } else c.BoardScroll.jump(w.top + 20, { knownTop: w.top, max: 99200, pin: false });
  w.height(frame, 1096); w.drain(); w.resize(node); w.drain();
  assert.ok(Math.abs(offset() - saved) > 0.5, 'late document height cannot resurrect the cancelled memo offset');
});

for (const condition of ['hidden frame', 'hidden ancestor', 'closed DETAILS', 'folded ancestor', 'next class', 'next graft', 'outgoing graft']) test('unmeasured ' + condition + ' cannot defer a genuine short-card clamp', () => {
  const { plans } = pendingDocumentRestore((w, body, frame) => {
    if (condition === 'hidden frame') frame.hidden = true;
    if (condition === 'hidden ancestor') body.hidden = true;
    if (condition === 'folded ancestor') body.setAttribute('data-wb-folded', '1');
    if (condition === 'closed DETAILS') { const details = w.el('details'); details.open = false; body.appendChild(details); details.appendChild(frame); }
    if (condition === 'next class') frame.classList.add('doc-frame-next');
    if (condition === 'next graft') frame.wbNext = true;
    if (condition === 'outgoing graft') frame.wbOut = true;
  });
  assert.equal(plans.at(-1).pending, false); near(plans.at(-1).offset, 0, 'final short clamp');
});

test('an already valid offset needs no deferred first-height restore', () => {
  const { plans } = pendingDocumentRestore(true, 10);
  assert.equal(plans.at(-1).pending, false); near(plans.at(-1).offset, -10, 'valid offset retained');
});

function clampedBeforeObserver() {
  const w = createWorld(24, { colTop: 91, clientTop: 3, boardOriginY: 47 }), c = w.c, n = w.select(3), ref = n.querySelector('p');
  c.BoardScroll.remember(ref);
  const saved = c.boardReadingCapture(w.bcol, w.top, ref), native = w.top, requested = native + 52;
  w.board.style.minHeight = (native + 800) + 'px';
  w.resetStats(); c.BoardScroll.set(requested, 'geometry', { knownTop: native, max: requested });
  assert.equal(w.top, native, 'the browser clamps the projected destination');
  assert.equal(c.BoardScroll.sampledTop, requested, 'the final writer retains the requested top without readback');
  assert.equal(w.stats.top, 0);
  c.BoardScroll.publishReading(c.boardProjectReading(saved, c.freePos, requested));
  w.board.style.minHeight = '100000px';
  w.resetStats(); w.fire('scroll');
  assert.equal(w.stats.top + w.stats.rect + w.stats.height + w.stats.dimensions, 0, 'native listener records without geometry');
  return { w, c, n, ref, requested, expected: saved.primary.offset - 52 };
}

test('a native clamp is reconciled in the real RO measurement before the scroll frame', () => {
  const { w, c, n, ref, requested, expected } = clampedBeforeObserver();
  const plans = [], withPlan = c.BoardViewport.withPlan;
  c.BoardViewport.withPlan = (p, apply) => { plans.push(p); return withPlan(p, apply); };
  c.BoardScroll.applyGeometryDelta('render', { layout: true });
  n.querySelector('[data-before]').h += 20;
  w.resize(n);
  assert.equal(plans.length, 1, 'the observer performs one composed MEASURE/APPLY');
  assert.equal(w.stats.top, 2, 'layout preparation requires a fresh sample after the observer entry sample');
  near(plans[0].boardOffset, 47, 'current measured board origin');
  near(ref.getBoundingClientRect().top - 94, expected, 'prepaint reading line after native clamp');
  near(w.top, requested + 20, 'one correction uses actual native top');
  assert.equal(c.BoardScroll.state(), 'READING', 'a controller clamp is not user takeover');
  assert.equal(w.writes.length, 1);
  w.drain();
  near(ref.getBoundingClientRect().top - 94, expected, 'later native attribution does not replay the correction');
  assert.equal(w.stats.finalReads, 0);
});

test('real input before the clamp observer retains user ownership and cancels automatic correction', () => {
  const { w, c, n } = clampedBeforeObserver();
  w.fire('wheel', { deltaY: 20 }); w.native(w.top + 20);
  assert.equal(w.stats.top + w.stats.rect + w.stats.height + w.stats.dimensions, 0, 'input handlers do not read geometry');
  const actual = w.top;
  n.querySelector('[data-before]').h += 20; w.resize(n);
  assert.equal(c.BoardScroll.state(), 'GESTURING');
  near(w.top, actual, 'the observer cannot overwrite real wheel motion');
  assert.equal(w.writes.length, 0);
  w.resetStats(); w.tick();
  assert.equal(w.stats.top, 1, 'ordinary native frame still samples once');
  assert.equal(w.stats.height, 0, 'ordinary native frame uses cached heights');
  near(w.top, actual, 'the recorded controller write is not misattributed to this user input');
});


test('an owned reading capture uses actual native top before attribution runs', () => {
  const { w, c, ref } = clampedBeforeObserver();
  c.BoardScroll.remember(ref);
  near(c.BoardViewport.geometry().boardOriginY, 47, 'capture caches the actual measured origin');
  assert.equal(w.stats.top, 1, 'capture samples native top only when it already measures geometry');
});

test('a clamped no-op geometry write still publishes measured owner and reading top', () => {
  const { w, c, n, ref } = clampedBeforeObserver(), actual = w.top;
  const saved = c.boardReadingCapture(w.bcol, actual, ref);
  c.BoardScroll.publishReading(saved); w.resetStats();
  c.BoardScroll.applyGeometryDelta('render', { layout: true }); w.resize(n);
  assert.equal(w.writes.length, 0, 'the destination already equals actual native top');
  near(c.BoardScroll.sampledTop, actual, 'the no-op must still reconcile measured owner state');
  near(c.BoardViewport.geometry().boardOriginY, 47, 'no-op origin');
  const line = ref.getBoundingClientRect().top;
  n.querySelector('[data-before]').h += 20; w.resize(n); w.drain();
  near(ref.getBoundingClientRect().top, line, 'published actual reading top survives the next resize');
  assert.equal(c.BoardScroll.state(), 'READING');
});

test('layout preparation invalidates the earlier observer top sample', () => {
  const w = createWorld(24, { colTop: 91, clientTop: 3, boardOriginY: 47 }), c = w.c, n = w.select(3), before = w.top;
  c.BoardScroll.remember(n.querySelector('p'));
  n.setAttribute('data-wb-virtual', '');
  const hydrate = c.virtualHydrate; let prepared = false, plan;
  c.virtualHydrate = (...args) => {
    const result = hydrate(...args);
    if (!prepared) {
      prepared = true; w.board.style.minHeight = (before - 52 + 800) + 'px'; w.bcol.scrollTop = before;
      w.board.style.minHeight = '100000px';
    }
    return result;
  };
  const withPlan = c.BoardViewport.withPlan; c.BoardViewport.withPlan = (p, apply) => { plan = p; return withPlan(p, apply); };
  c.BoardScroll.applyGeometryDelta('render', { layout: true }); w.resize(n);
  assert.equal(prepared, true);
  near(plan.top, before - 52, 'the MEASURE snapshot follows PREPARE native bounds');
  near(plan.boardOffset, 47, 'the board origin uses the same post-prepare native snapshot');
  assert.equal(w.stats.finalReads, 0);
});
