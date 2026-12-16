// composite-classify.cjs: a scheduler flush counts toward ambientRefitFlush
// only when every forced layout in it is the shell rail.js botOver refit
// ((4985)=a); a mixed or non-botOver flush stays in the strict
// schedulerReadPassFlush count.
'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');
const path = require('node:path');
const { FLUSH_PHASE_LINES, GESTURE_LOOP, abortVerdict, attachOutcome, isAmbientRefit, tallyFlushes, flushPhase, schedulerBucket, stackRoute, sumByIsolate } = require('./composite-classify.cjs');

const RAIL = 'wsdashboard/assets/rail.js';
const botOver = { functionName: 'botOver' };

test('botOver in the shell rail.js is the ambient refit', () => {
  assert.equal(isAmbientRefit(botOver, RAIL), true);
});

test('botOver elsewhere, another rail.js function, or no frame is not ambient', () => {
  assert.equal(isAmbientRefit(botOver, 'wswhiteboard/assets/rail.js'), false);
  assert.equal(isAmbientRefit(botOver, ''), false);
  assert.equal(isAmbientRefit({ functionName: 'phasedFit' }, RAIL), false);
  assert.equal(isAmbientRefit({ functionName: 'readMetrics' }, RAIL), false);
  assert.equal(isAmbientRefit(undefined, RAIL), false);
});

test('a flush made only of botOver layouts is ambient', () => {
  const t = tallyFlushes([{ task: 1, ambient: true }, { task: 1, ambient: true }]);
  assert.deepEqual(t, { ambientFlushes: 1, schedulerFlushes: 0, schedulerMaxPerFlush: 2 });
});

test('a mixed flush stays a strict scheduler read pass', () => {
  for (const order of [[true, false], [false, true]]) {
    const t = tallyFlushes(order.map(ambient => ({ task: 7, ambient })));
    assert.deepEqual(t, { ambientFlushes: 0, schedulerFlushes: 1, schedulerMaxPerFlush: 2 });
  }
});

test('a non-botOver flush stays a strict scheduler read pass', () => {
  const t = tallyFlushes([{ task: 3, ambient: false }]);
  assert.deepEqual(t, { ambientFlushes: 0, schedulerFlushes: 1, schedulerMaxPerFlush: 1 });
});

test('flushes are split per task', () => {
  const t = tallyFlushes([
    { task: 1, ambient: true }, { task: 2, ambient: false }, { task: 2, ambient: false }, { task: 3, ambient: true }, { task: 4, ambient: false }, { task: 4, ambient: true },
  ]);
  assert.deepEqual(t, { ambientFlushes: 2, schedulerFlushes: 2, schedulerMaxPerFlush: 2 });
});

test('the flush call site names the scheduler phase', () => {
  assert.equal(flushPhase('  if (batch[i].active) { count++; run(batch[i]); }'), 'read');
  assert.equal(flushPhase('batchWrites.forEach(run);'), 'write');
  assert.equal(flushPhase('      batchPostReads.forEach(run);'), 'post-write-read');
  assert.equal(flushPhase('trailing.forEach(run);'), 'write');
  assert.equal(flushPhase('if (tok) { jank.end(tok); tok = null; }'), '');
  assert.equal(flushPhase(''), '');
});

test('a write-phase forced layout gets no read-pass allowance', () => {
  assert.equal(schedulerBucket(flushPhase('batchWrites.forEach(run);')), 'hard');
  assert.equal(schedulerBucket(flushPhase('trailing.forEach(run);')), 'hard');
  assert.equal(schedulerBucket(''), 'hard');
  assert.equal(schedulerBucket('read'), 'read');
  assert.equal(schedulerBucket('post-write-read'), 'read');
});

test('every phase call site exists exactly once in layout-phase.js flush', () => {
  const src = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/layout-phase.js'), 'utf8').split('\n').map(l => l.trim().replace(/\s+/g, ' '));
  for (const p of FLUSH_PHASE_LINES) assert.equal(src.filter(l => l === p.line).length, 1, p.line);
});

test('no scheduler layouts tally to zero', () => {
  assert.deepEqual(tallyFlushes([]), { ambientFlushes: 0, schedulerFlushes: 0, schedulerMaxPerFlush: 0 });
});

// Stacks for stackRoute, top frame first: a layout under the board's gesture
// frame that a lazy page's settle ran from inside a scheduler post-write read.
const G = GESTURE_LOOP.rel, RANGE = 'wswhiteboard/assets/stream-range.js', LP = 'wswhiteboard/assets/layout-phase.js';
const post = { functionName: 'flush', rel: LP, scheduler: true, line: 'batchPostReads.forEach(run);' };
const nested = [
  { functionName: 'measureMounted', rel: 'wsdashboard/assets/dashboard-board-viewport-dom.js' },
  { functionName: 'frame', rel: G }, { functionName: 'flush', rel: G },
  { functionName: 'pageSettle', rel: RANGE },
  { functionName: 'run', rel: LP, scheduler: true }, post,
];

test('a gesture frame nested in a scheduler step is charged per layout to the gesture loop', () => {
  assert.deepEqual(stackRoute(nested), { sched: true, phase: 'post-write-read', nestedGesture: true });
  // 27 such layouts in one task stay 27 gesture-loop charges: none of them
  // reaches the scheduler's per-flush tally.
  const layouts = Array.from({ length: 27 }, () => stackRoute(nested));
  assert.equal(layouts.filter(r => r.nestedGesture).length, 27);
  assert.deepEqual(tallyFlushes(layouts.filter(r => !r.nestedGesture).map(() => ({ task: 1, ambient: false }))),
    { ambientFlushes: 0, schedulerFlushes: 0, schedulerMaxPerFlush: 0 });
});

test('a plain scheduler read, a gesture frame below the scheduler or elsewhere is not nested', () => {
  assert.deepEqual(stackRoute([{ functionName: 'measure', rel: RANGE }, { functionName: 'run', rel: LP, scheduler: true }, post]),
    { sched: true, phase: 'post-write-read', nestedGesture: false });
  // The board frame calling a scheduler flush keeps the scheduler's accounting.
  assert.deepEqual(stackRoute([{ functionName: 'read', rel: RANGE }, { functionName: 'run', rel: LP, scheduler: true }, post, { functionName: 'frame', rel: G }]),
    { sched: true, phase: 'post-write-read', nestedGesture: false });
  // Another file's frame/flush, or the gesture file as the top frame, is no gesture loop.
  assert.equal(stackRoute([{ functionName: 'x' }, { functionName: 'frame', rel: RANGE }, { functionName: 'run', rel: LP, scheduler: true }, post]).nestedGesture, false);
  assert.equal(stackRoute([{ functionName: 'frame', rel: G }, { functionName: 'run', rel: LP, scheduler: true }, post]).nestedGesture, false);
  // A gesture stack outside any scheduler step is the driver's underGestureLoop case.
  assert.deepEqual(stackRoute([{ functionName: 'x' }, { functionName: 'frame', rel: G }, { functionName: 'flush', rel: G }]),
    { sched: false, phase: '', nestedGesture: false });
});

test('a mixed flush keeps its strict count once nested gesture layouts leave it', () => {
  const plain = [{ functionName: 'measure', rel: RANGE }, { functionName: 'run', rel: LP, scheduler: true }, post];
  const layouts = [nested, plain, nested, plain].map(st => stackRoute(st)).filter(r => !r.nestedGesture).map(() => ({ task: 5, ambient: false }));
  assert.deepEqual(tallyFlushes(layouts), { ambientFlushes: 0, schedulerFlushes: 1, schedulerMaxPerFlush: 2 });
});

// Renderer coverage (CB-05): only Playwright's in-process refusal is a shared
// frame; a failed attachment to a live frame is uncertain and retries.
const IN_PROCESS = new Error("This frame does not have a separate CDP session, it is a part of the parent frame's session");
test('an in-process frame is positively shared with its parent renderer', () => {
  assert.equal(attachOutcome(IN_PROCESS, false), 'shared');
});

test('a failed attachment to a live frame is uncertain, a detached frame left the set', () => {
  assert.equal(attachOutcome(new Error('Target closed'), false), 'retry');
  assert.equal(attachOutcome(new Error('Protocol error (Target.attachToTarget): No target with given id found'), false), 'retry');
  assert.equal(attachOutcome(undefined, false), 'retry');
  assert.equal(attachOutcome(new Error('Target closed'), true), 'detached');
  assert.equal(attachOutcome(IN_PROCESS, true), 'detached');
});

test('renderer counters sum once per isolate, not per counter tuple', () => {
  const a = { isolate: 'a', nodes: 1000, documents: 4, jsEventListeners: 50 };
  const b = { isolate: 'b', nodes: 1000, documents: 4, jsEventListeners: 50 };
  // Two renderers with identical counters both count.
  assert.deepEqual(sumByIsolate([a, b]), { nodes: 2000, documents: 8, jsEventListeners: 100, targets: 2, renderers: 2 });
  // Two targets of one renderer count once.
  assert.deepEqual(sumByIsolate([a, Object.assign({}, a)]), { nodes: 1000, documents: 4, jsEventListeners: 50, targets: 2, renderers: 1 });
  assert.throws(() => sumByIsolate([a, { nodes: 1, documents: 1, jsEventListeners: 0 }]), /isolate/);
});

// Aborted lazy history reads (CB-01): only a proven teardown of the issuing
// document excuses an abort.
test('a live abort on B followed by a warm swap back to A fails loud', () => {
  // The warm swap reuses the document (history.replaceState): its token stays.
  assert.equal(abortVerdict({ detached: false, requestDoc: 'b1', failureDoc: 'b1', contextDestroyed: false }), 'error');
  // No document on record, or no evidence at all, proves nothing.
  assert.equal(abortVerdict({ detached: false, requestDoc: '', failureDoc: 'x', contextDestroyed: false }), 'error');
  assert.equal(abortVerdict({ detached: false, requestDoc: '', failureDoc: '', contextDestroyed: true }), 'error');
  assert.equal(abortVerdict(null), 'error');
});

test('a genuine document unload excuses its aborted reads', () => {
  assert.equal(abortVerdict({ detached: true, requestDoc: '', failureDoc: '', contextDestroyed: false }), 'cancelled');
  assert.equal(abortVerdict({ detached: false, requestDoc: 'b1', failureDoc: 'b2', contextDestroyed: false }), 'cancelled');
  assert.equal(abortVerdict({ detached: false, requestDoc: 'b1', failureDoc: '', contextDestroyed: true }), 'cancelled');
});
