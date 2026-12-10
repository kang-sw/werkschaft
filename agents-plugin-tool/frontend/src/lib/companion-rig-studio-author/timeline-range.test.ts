import { test } from 'node:test';
import assert from 'node:assert/strict';
import { TIMELINE_RANGE_IDLE, timelineRangeScope, scopeTimelineRange, markTimelineRange, confirmedTimelineRange, partitionTimelineRange, formatTimelineRangeMention } from './timeline-range.ts';
import { resolveTraceIntervals } from './skeletal-trace.ts';
test('S transitions normalize, retain zero-width start, restart and reset scopes', () => {
  const scope = timelineRangeScope('p', 'c')!;
  const first = markTimelineRange(TIMELINE_RANGE_IDLE, scope, 2);
  assert.equal(first.outcome, 'started');
  assert.deepEqual(markTimelineRange(first.state, scope, 2), { state: first.state, outcome: 'zero-width' });
  const second = markTimelineRange(first.state, scope, 1);
  assert.equal(second.outcome, 'confirmed');
  assert.deepEqual(confirmedTimelineRange(second.state, scope, 3), { startSec: 1, endSec: 2 });
  assert.deepEqual(confirmedTimelineRange(second.state, scope, 1.5), { startSec: 1, endSec: 1.5 });
  for (const duration of [0, 1, NaN]) assert.equal(confirmedTimelineRange(second.state, scope, duration), undefined);
  assert.equal(markTimelineRange(second.state, scope, 3).outcome, 'restarted');
  for (const changed of [timelineRangeScope('p', 'd'), timelineRangeScope('q', 'c'), timelineRangeScope('p', undefined)]) {
    assert.deepEqual(scopeTimelineRange(second.state, changed), TIMELINE_RANGE_IDLE);
    assert.equal(confirmedTimelineRange(second.state, changed, 3), undefined);
  }
  assert.equal(confirmedTimelineRange(first.state, scope, 3), undefined);
});
test('partitions match trace intervals for every digit and clamp exactly', () => {
  for (let splits = 1; splits <= 9; splits++) {
    const parts = partitionTimelineRange(-1, 4, splits, 3);
    assert.equal(parts.length, splits); assert.equal(parts[0]!.startSec, 0); assert.equal(parts.at(-1)!.endSec, 3);
    parts.slice(1).forEach((part, i) => assert.equal(part.startSec, parts[i]!.endSec));
    const trace = resolveTraceIntervals({ frames: splits, startSec: -1, endSec: 4, durationSec: 3 }).intervals;
    parts.forEach((part, i) => { assert.ok(Math.abs(part.startSec - trace[i]!.start) < 1e-12); assert.ok(Math.abs(part.endSec - trace[i]!.end) < 1e-12); });
  }
  for (const n of [0, 10, 1.5]) assert.throws(() => partitionTimelineRange(0, 1, n, 3), RangeError);
  assert.equal(formatTimelineRangeMention(1.2, 1.91, 3), '[t 1.20s~1.91s (3분할)]');
});
