// composite-classify.cjs: a scheduler flush counts toward ambientRefitFlush
// only when every forced layout in it is the shell rail.js botOver refit
// ((4985)=a); a mixed or non-botOver flush stays in the strict
// schedulerReadPassFlush count.
'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');
const path = require('node:path');
const { FLUSH_PHASE_LINES, isAmbientRefit, tallyFlushes, flushPhase, schedulerBucket } = require('./composite-classify.cjs');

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
