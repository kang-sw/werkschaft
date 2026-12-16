// composite-classify.cjs: a scheduler flush counts toward ambientRefitFlush
// only when every forced layout in it is the shell rail.js botOver refit
// ((4985)=a); a mixed or non-botOver flush stays in the strict
// schedulerReadPassFlush count.
'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const { isAmbientRefit, tallyFlushes } = require('./composite-classify.cjs');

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

test('no scheduler layouts tally to zero', () => {
  assert.deepEqual(tallyFlushes([]), { ambientFlushes: 0, schedulerFlushes: 0, schedulerMaxPerFlush: 0 });
});
