// composite-classify.cjs: a scheduler flush counts toward ambientRefitFlush
// only when every forced layout in it is the shell rail.js botOver refit
// ((4985)=a); a mixed or non-botOver flush stays in the strict
// scheduler count for the traced surface.
'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');
const path = require('node:path');
const { assertScrollCeilings, scrollSchedulerFlushCheck, FLUSH_PHASE_LINES, GESTURE_LOOP, FRAME_MS_CHECK, FRAME_GUARD_CHECKS, frameMsDowngrade, hostLoad, loadSample, rafMsPerFrame, abortVerdict, attachOutcome, isAmbientRefit, rangeVerdict, retentionChecks, tallyFlushes, flushPhase, schedulerBucket, stackRoute, sumByIsolate } = require('./composite-classify.cjs');

test('the frozen scroll ceilings keep the visible idle callback separate', () => {
  const { ceilings } = require('./composite-budget.json');
  assertScrollCeilings(ceilings);
  assert.equal(ceilings.idleRaf, 1);
  assert.equal(ceilings.ambientRefitFlush, 0);
  assert.equal(ceilings.convoScrollForced, 0);
  assert.equal(ceilings.schedulerReadPassFlush, 1);
  assert.equal(ceilings.optedOutConvoSchedulerReadPassFlush, 6);
});

test('the retired #convo forced-layout ratchet rejects even one layout', () => {
  const { ceilings } = require('./composite-budget.json');
  for (const invalid of [1, 2, 14, undefined, '0', -1, 0.5]) {
    assert.throws(() => assertScrollCeilings({ ...ceilings, convoScrollForced: invalid }), /convoScrollForced/);
  }
  assertScrollCeilings({ ...ceilings, convoScrollForced: 0 });
});

test('a relaxed or missing scroll ceiling fails before traces are measured', () => {
  const { ceilings } = require('./composite-budget.json');
  const relaxed = {
    boardRailForced: 1, bcolNonDeferredForced: 1, ambientRefitFlush: 1,
    bcolSchedulerFlush: 2, schedulerReadPassFlush: 2, convoScrollForced: 15,
  };
  for (const [key, value] of Object.entries(relaxed)) {
    for (const invalid of [value, undefined, '0', -1, 0.5]) {
      assert.throws(() => assertScrollCeilings({ ...ceilings, [key]: invalid }), new RegExp(key));
    }
  }
  assertScrollCeilings({ ...ceilings, bcolSchedulerFlush: 0, convoScrollForced: 0 });
});

test('the optedOut #convo scheduler ceiling rejects missing or invalid values', () => {
  const { ceilings } = require('./composite-budget.json');
  assertScrollCeilings(ceilings);
  const missing = { ...ceilings };
  delete missing.optedOutConvoSchedulerReadPassFlush;
  const invalid = [
    ['missing', missing],
    ['undefined', { ...ceilings, optedOutConvoSchedulerReadPassFlush: undefined }],
    ['string', { ...ceilings, optedOutConvoSchedulerReadPassFlush: '6' }],
    ['fraction', { ...ceilings, optedOutConvoSchedulerReadPassFlush: 5.5 }],
    ['negative', { ...ceilings, optedOutConvoSchedulerReadPassFlush: -1 }],
    ['over 6', { ...ceilings, optedOutConvoSchedulerReadPassFlush: 7 }],
  ];
  for (const [label, candidate] of invalid) {
    assert.throws(() => assertScrollCeilings(candidate), /optedOutConvoSchedulerReadPassFlush/, label);
  }
  assertScrollCeilings({ ...ceilings, optedOutConvoSchedulerReadPassFlush: 0 });
});

test('scroll scheduler flush check scopes the allowance to optedOut #convo only', () => {
  const { ceilings } = require('./composite-budget.json');
  const cases = [
    { profile: 'optedOut', selector: '#convo', flushes: 6, maxPerFlush: 1, limit: 6, ok: true },
    { profile: 'optedOut', selector: '#convo', flushes: 7, maxPerFlush: 1, limit: 6, ok: false },
    { profile: 'optedIn', selector: '#convo', flushes: 1, maxPerFlush: 1, limit: 1, ok: true },
    { profile: 'optedIn', selector: '#convo', flushes: 2, maxPerFlush: 1, limit: 1, ok: false },
    { profile: 'optedOut', selector: '#bcol', flushes: 1, maxPerFlush: 1, limit: 1, ok: true },
    { profile: 'optedOut', selector: '#bcol', flushes: 2, maxPerFlush: 1, limit: 1, ok: false },
    { profile: 'optedIn', selector: '#bcol', flushes: 1, maxPerFlush: 1, limit: 1, ok: true },
    { profile: 'optedIn', selector: '#bcol', flushes: 2, maxPerFlush: 1, limit: 1, ok: false },
    { profile: 'optedOut', selector: '#other', flushes: 1, maxPerFlush: 1, limit: 1, ok: true },
    { profile: 'optedOut', selector: '#other', flushes: 2, maxPerFlush: 1, limit: 1, ok: false },
    { profile: 'optedIn', selector: '#other', flushes: 1, maxPerFlush: 1, limit: 1, ok: true },
    { profile: 'optedIn', selector: '#other', flushes: 2, maxPerFlush: 1, limit: 1, ok: false },
  ];
  for (const c of cases) {
    const verdict = scrollSchedulerFlushCheck(c.profile, c.selector, ceilings, { schedulerFlushes: c.flushes, schedulerMaxPerFlush: c.maxPerFlush });
    assert.deepEqual(verdict, { limit: c.limit, ok: c.ok }, `${c.profile} ${c.selector} flushes=${c.flushes}`);
  }
  assert.equal(scrollSchedulerFlushCheck('optedOut', '#convo', ceilings).limit, 6);
  assert.equal(scrollSchedulerFlushCheck('optedIn', '#convo', ceilings).limit, 1);
});

test('the strict one-layout-per-flush rule holds under the optedOut #convo allowance', () => {
  const { ceilings } = require('./composite-budget.json');
  const verdict = scrollSchedulerFlushCheck('optedOut', '#convo', ceilings, { schedulerFlushes: 4, schedulerMaxPerFlush: 2 });
  assert.equal(verdict.limit, 6);
  assert.equal(verdict.ok, false);
  const atLimit = scrollSchedulerFlushCheck('optedOut', '#convo', ceilings, { schedulerFlushes: 6, schedulerMaxPerFlush: 1 });
  assert.equal(atLimit.ok, true);
});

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

// Range admission (D1): an applied page spends the automatic fill for that
// topic revision and board incarnation. Only a first visit, an explicit
// request, a stale revision/incarnation or a pressure miss may fetch again.
const rangePage = overrides => ({
  topic: 'livesession topic 00', revision: 'rev-1', incarnation: 'inc-1',
  direction: 'before', cursor: 60, limit: 50, explicit: false, pressure: false,
  ...overrides,
});

test('a first automatic page and a new topic are first loads', () => {
  assert.equal(rangeVerdict(null, rangePage()), 'first');
  assert.equal(rangeVerdict(null, rangePage({ pressure: true })), 'first');
  assert.equal(rangeVerdict(rangePage(), rangePage({ topic: 'livesession topic 01' })), 'first');
  assert.equal(rangeVerdict(rangePage(), rangePage({ topic: 'livesession topic 01', revision: 'rev-2', pressure: true })), 'first');
});

test('the same range page and the next page are redundant automatic refetches', () => {
  const previous = rangePage({ cursor: 60, limit: 50 });
  assert.equal(rangeVerdict(previous, rangePage({ cursor: 60, limit: 50 })), 'redundant');
  assert.equal(rangeVerdict(previous, rangePage({ cursor: 110, limit: 50 })), 'redundant');
  assert.equal(rangeVerdict(previous, rangePage({ cursor: 60, limit: 25 })), 'redundant');
  assert.equal(rangeVerdict(previous, rangePage({ direction: 'after', cursor: 0, limit: 50 })), 'redundant');
});

test('a stale revision or board incarnation is stale, even under pressure', () => {
  const previous = rangePage();
  assert.equal(rangeVerdict(previous, rangePage({ revision: 'rev-2' })), 'stale');
  assert.equal(rangeVerdict(previous, rangePage({ incarnation: 'inc-2' })), 'stale');
  assert.equal(rangeVerdict(previous, rangePage({ revision: 'rev-2', pressure: true })), 'stale');
  assert.equal(rangeVerdict(previous, rangePage({ incarnation: 'inc-2', pressure: true })), 'stale');
});

test('a pressure miss on the same revision is pressure, not redundant', () => {
  assert.equal(rangeVerdict(rangePage(), rangePage({ pressure: true })), 'pressure');
  assert.equal(rangeVerdict(rangePage(), rangePage({ pressure: true, cursor: 110 })), 'pressure');
});

test('explicit paging is explicit and admits later automatic visits', () => {
  const explicit = rangePage({ explicit: true, cursor: 110 });
  assert.equal(rangeVerdict(null, explicit), 'explicit');
  assert.equal(rangeVerdict(rangePage(), explicit), 'explicit');
  assert.equal(rangeVerdict(rangePage(), rangePage({ explicit: true, pressure: true })), 'explicit');
  // The applied explicit page is the new baseline for that topic revision.
  assert.equal(rangeVerdict(explicit, rangePage({ cursor: 160 })), 'redundant');
  assert.equal(rangeVerdict(explicit, rangePage({ revision: 'rev-2', cursor: 160 })), 'stale');
});

test('incomplete range measurements throw instead of classifying', () => {
  const bad = [
    () => rangeVerdict(rangePage(), null),
    () => rangeVerdict(rangePage(), { ...rangePage(), explicit: undefined }),
    () => rangeVerdict(rangePage(), { ...rangePage(), pressure: 'no' }),
    () => rangeVerdict(rangePage(), { ...rangePage(), topic: '' }),
    () => rangeVerdict(rangePage(), { ...rangePage(), revision: '' }),
    () => rangeVerdict(rangePage(), { ...rangePage(), direction: 'up' }),
    () => rangeVerdict(rangePage(), { ...rangePage(), cursor: -1 }),
    () => rangeVerdict(rangePage(), { ...rangePage(), cursor: 1.5 }),
    () => rangeVerdict(rangePage(), { ...rangePage(), cursor: undefined }),
    () => rangeVerdict(rangePage(), { ...rangePage(), limit: 0 }),
    () => rangeVerdict(rangePage(), { ...rangePage(), limit: '50' }),
    () => rangeVerdict({}, rangePage()),
    () => rangeVerdict(undefined, rangePage()),
    () => rangeVerdict(rangePage({ cursor: null }), rangePage()),
  ];
  for (const fn of bad) assert.throws(fn, /incomplete range measurement/);
});

// Direct post-GC retention (D2): each affected class's retained roots and
// listeners are checked separately against the first measured cycle after
// warm-up, independent of the aggregate renderer ceilings.
const retained = (topicRoots = 0, topicListeners = 0, historyRoots = 0, historyListeners = 0) => ({
  'topic-stream': { roots: topicRoots, listeners: topicListeners },
  'history-gap': { roots: historyRoots, listeners: historyListeners },
});
const retentionRow = (cls, key) => 'retained detached .' + cls + ' ' + key + ' after GC vs cycle 0';
const failedRows = rows => rows.filter(r => !r.ok).map(r => r.name).sort();
const ALL_RETENTION_ROWS = [
  retentionRow('topic-stream', 'roots'), retentionRow('topic-stream', 'listeners'),
  retentionRow('history-gap', 'roots'), retentionRow('history-gap', 'listeners'),
];

test('clean post-GC retention controls pass for both classes', () => {
  const zero = retentionChecks(retained(), retained());
  assert.deepEqual(zero.map(r => r.name), ALL_RETENTION_ROWS);
  for (const row of zero) {
    assert.equal(row.ok, true, row.name);
    assert.equal(row.observed, 0, row.name);
    assert.equal(row.limit, 0, row.name);
  }
  const first = retained(2, 3, 1, 0);
  const equal = retentionChecks(first, retained(2, 3, 1, 0));
  assert.deepEqual(failedRows(equal), []);
  for (const row of equal) assert.equal(row.ok, true, row.name);
});

test('listenerless root growth fails each affected class root row on its own', () => {
  for (const cls of ['topic-stream', 'history-gap']) {
    const first = retained();
    const current = retained();
    current[cls] = { roots: 1, listeners: 0 };
    const rows = retentionChecks(first, current);
    assert.deepEqual(failedRows(rows), [retentionRow(cls, 'roots')]);
    const row = rows.find(r => r.name === retentionRow(cls, 'roots'));
    assert.equal(row.ok, false);
    assert.equal(row.observed, 1);
    assert.equal(row.limit, 0);
    // Growth against a non-zero first cycle still fails.
    const grown = retained();
    grown[cls] = { roots: 1, listeners: 0 };
    const next = retained();
    next[cls] = { roots: 2, listeners: 0 };
    assert.deepEqual(failedRows(retentionChecks(grown, next)), [retentionRow(cls, 'roots')]);
  }
});

test('fixed-root listener growth fails each affected class listener row on its own', () => {
  for (const cls of ['topic-stream', 'history-gap']) {
    const first = retained();
    first[cls] = { roots: 1, listeners: 0 };
    const current = retained();
    current[cls] = { roots: 1, listeners: 1 };
    const rows = retentionChecks(first, current);
    assert.deepEqual(failedRows(rows), [retentionRow(cls, 'listeners')]);
    const row = rows.find(r => r.name === retentionRow(cls, 'listeners'));
    assert.equal(row.ok, false);
    assert.equal(row.observed, 1);
    assert.equal(row.limit, 0);
  }
});

test('retention growth fails below the aggregate renderer ceilings', () => {
  const ceilings = JSON.parse(fs.readFileSync(path.join(__dirname, 'composite-budget.json'), 'utf8')).ceilings;
  const current = retained(1, 1, 0, 0);
  assert.ok(current['topic-stream'].roots + current['topic-stream'].listeners < ceilings.unexplainedNodes);
  assert.ok(1 < ceilings.unexplainedGrowth);
  assert.deepEqual(failedRows(retentionChecks(retained(), current)),
    [retentionRow('topic-stream', 'roots'), retentionRow('topic-stream', 'listeners')].sort());
  // A one-node adjacent-cycle delta is also below the aggregate growth ceiling.
  const first = retained(1, 0, 1, 0);
  const grown = retained(2, 0, 1, 1);
  assert.ok(1 < ceilings.unexplainedGrowth);
  assert.deepEqual(failedRows(retentionChecks(first, grown)),
    [retentionRow('topic-stream', 'roots'), retentionRow('history-gap', 'listeners')].sort());
});

test('missing or invalid retention measurements fail closed per row', () => {
  const missingListener = retained();
  delete missingListener['history-gap'].listeners;
  assert.deepEqual(failedRows(retentionChecks(retained(), missingListener)), [retentionRow('history-gap', 'listeners')]);

  const missingRoot = retained();
  delete missingRoot['topic-stream'].roots;
  assert.deepEqual(failedRows(retentionChecks(missingRoot, retained())), [retentionRow('topic-stream', 'roots')]);

  assert.deepEqual(failedRows(retentionChecks(retained(), { 'topic-stream': { roots: 0, listeners: 0 } })),
    [retentionRow('history-gap', 'roots'), retentionRow('history-gap', 'listeners')].sort());
  assert.deepEqual(failedRows(retentionChecks(undefined, retained())), ALL_RETENTION_ROWS.slice().sort());
  assert.deepEqual(failedRows(retentionChecks(retained(), undefined)), ALL_RETENTION_ROWS.slice().sort());
  assert.deepEqual(failedRows(retentionChecks(null, null)), ALL_RETENTION_ROWS.slice().sort());

  for (const bad of [-1, 1.5, NaN, Infinity, '1', null]) {
    const current = retained();
    current['topic-stream'].roots = bad;
    assert.deepEqual(failedRows(retentionChecks(retained(), current)), [retentionRow('topic-stream', 'roots')], String(bad));
    const first = retained();
    first['history-gap'].listeners = bad;
    assert.deepEqual(failedRows(retentionChecks(first, retained())), [retentionRow('history-gap', 'listeners')], String(bad));
  }
});

// Busy-host optedInFrameMsPerWindow handling ((4435)=a, (4436)=a,
// (8840)-(8845)). gateRun mirrors the browser script's check(): every row is
// recorded per profile and every failing row adds one failure.
const LOAD_C = require('./composite-budget.json').ceilings;
const LOAD_M = require('./composite-budget.json').measurement;
function gateRun({ frameMs = 360, raf = 136, maxRafMs = 21, deterministic = null, error = null, extraFailure = null } = {}) {
  const profiles = { optedOut: { checks: [] }, optedIn: { checks: [] } };
  const failures = [];
  const check = (profile, name, ok, observed, limit) => {
    profiles[profile].checks.push({ name, ok: !!ok, observed, limit });
    if (!ok) failures.push(profile + ': ' + name);
  };
  check('optedOut', 'visible idle: script-forced layouts', true, 0, 0);
  check('optedOut', 'opted-out visible idle: bottom-bar refit rAF callbacks', true, 1, LOAD_C.idleRaf);
  check('optedIn', 'visible idle: script-forced layouts', true, 0, 0);
  check('optedIn', FRAME_GUARD_CHECKS[0], raf >= LOAD_C.optedInMinRaf, raf, LOAD_C.optedInMinRaf);
  check('optedIn', FRAME_GUARD_CHECKS[1], maxRafMs <= LOAD_C.optedInMaxFrameMs, maxRafMs, LOAD_C.optedInMaxFrameMs);
  check('optedIn', FRAME_MS_CHECK.name, frameMs <= LOAD_C.optedInFrameMsPerWindow, frameMs, LOAD_C.optedInFrameMsPerWindow);
  if (deterministic) check(deterministic, 'switch: forced layouts', false, 3, 0);
  if (error) {
    profiles[error].error = 'Error: boom';
    check(error, 'profile completed', false, 'Error: boom', 'no exception');
  }
  if (extraFailure) failures.push(extraFailure);
  return { profiles, failures };
}
const unixLoad = (...v) => loadSample('linux', () => v);
const BUSY = hostLoad(unixLoad(12, 10, 9), unixLoad(11.5, 10, 9), 16, 0.5);
const QUIET = hostLoad(unixLoad(4, 4, 4), unixLoad(5, 4, 4), 16, 0.5);
function verdict(run, load, mode = 'enforced') {
  return frameMsDowngrade({ run: mode, profiles: run.profiles, failureCount: run.failures.length, load });
}

test('the busy-host ratio is frozen in measurement, not ceilings', () => {
  const B = require('./composite-budget.json');
  assert.equal(LOAD_M.busyLoadPerCore, 0.5);
  assert.equal('busyLoadPerCore' in B.ceilings, false);
  assert.equal(LOAD_C.optedInFrameMsPerWindow, 300);
});

test('loadSample tags the load source and fails closed', () => {
  assert.deepEqual(loadSample('darwin', () => [9.5, 8, 7]), { source: 'os.loadavg', loadavg: [9.5, 8, 7] });
  assert.deepEqual(loadSample('linux', () => [1, 2, 3, 4]), { source: 'os.loadavg', loadavg: [1, 2, 3] });
  // Windows is detected by platform, never by a [0, 0, 0] reading alone.
  assert.deepEqual(loadSample('win32', () => [20, 20, 20]), { source: 'unavailable-win32', loadavg: null });
  assert.deepEqual(loadSample('linux', () => [0, 0, 0]), { source: 'os.loadavg', loadavg: [0, 0, 0] });
  for (const read of [() => { throw new Error('no loadavg'); }, () => [NaN, 1, 1], () => [Infinity, 1, 1], () => [], () => 'x', () => null]) {
    assert.deepEqual(loadSample('linux', read), { source: 'unavailable', loadavg: null });
  }
});

test('hostLoad records the sampled window and uses the larger 1-minute value', () => {
  assert.deepEqual(BUSY, { source: 'os.loadavg', before: [12, 10, 9], after: [11.5, 10, 9], sampled1m: 12, cores: 16, busyLoadPerCore: 0.5, threshold: 8, busy: true });
  assert.equal(QUIET.busy, false);
  // Load that rises during the window counts (the after sample).
  assert.equal(hostLoad(unixLoad(3, 3, 3), unixLoad(9, 4, 4), 16, 0.5).busy, true);
  // The threshold itself is not busy.
  assert.equal(hostLoad(unixLoad(8, 8, 8), unixLoad(8, 8, 8), 16, 0.5).busy, false);
});

test('an unavailable load source or ratio keeps the host quiet', () => {
  const high = unixLoad(30, 30, 30);
  const win = loadSample('win32', () => [30, 30, 30]);
  const gone = loadSample('linux', () => { throw new Error('x'); });
  for (const [before, after, source] of [[win, high, 'unavailable-win32'], [high, win, 'unavailable-win32'], [gone, high, 'unavailable'], [high, gone, 'unavailable'], [null, high, 'unavailable'], [high, undefined, 'unavailable']]) {
    const load = hostLoad(before, after, 16, 0.5);
    assert.equal(load.source, source);
    assert.equal(load.sampled1m, null);
    assert.equal(load.busy, false);
  }
  for (const ratio of [undefined, null, '0.5', NaN, Infinity, 0, -0.5]) {
    const load = hostLoad(high, high, 16, ratio);
    assert.equal(load.threshold, null, String(ratio));
    assert.equal(load.busy, false, String(ratio));
  }
  for (const cores of [undefined, 0, -4, 2.5, '16']) assert.equal(hostLoad(high, high, cores, 0.5).busy, false, String(cores));
});

test('rafMsPerFrame normalizes the idle window and is null without frames', () => {
  assert.equal(rafMsPerFrame(360, 132), 2.73);
  assert.equal(rafMsPerFrame(145.9, 136), 1.07);
  assert.equal(rafMsPerFrame(0, 0), null);
  assert.equal(rafMsPerFrame(10, undefined), null);
  assert.equal(rafMsPerFrame(NaN, 10), null);
});

test('(a) a quiet-host frame-ms breach fails strictly', () => {
  const run = gateRun();
  assert.equal(verdict(run, QUIET).downgrade, false);
  const high = unixLoad(30, 30, 30);
  for (const load of [hostLoad(loadSample('win32', () => [30, 30, 30]), high, 16, 0.5), hostLoad(loadSample('linux', () => NaN), high, 16, 0.5),
    hostLoad(high, high, 16, undefined), hostLoad(high, high, 16, 'x'), undefined, null]) {
    assert.equal(verdict(run, load).downgrade, false, JSON.stringify(load));
  }
  // A hand-built load object claiming busy without a sampled breach of the
  // threshold stays quiet.
  for (const forged of [{ ...BUSY, sampled1m: 7 }, { ...BUSY, source: 'unavailable-win32' }, { ...BUSY, threshold: null }, { ...BUSY, busy: false }, { busy: true }]) {
    assert.equal(verdict(run, forged).downgrade, false, JSON.stringify(forged));
  }
});

test('(b) a busy-host frame-ms breach that is the only failure becomes a warning', () => {
  const run = gateRun({ frameMs: 412.6 });
  const v = verdict(run, BUSY);
  assert.equal(v.downgrade, true);
  assert.equal(v.row, run.profiles.optedIn.checks.find(r => r.name === FRAME_MS_CHECK.name));
  assert.deepEqual({ ...v.warning, reason: typeof v.warning.reason }, { profile: 'optedIn', check: FRAME_MS_CHECK.name, observed: 412.6, limit: 300, reason: 'string' });
  assert.ok(v.warning.reason.includes(String(BUSY.sampled1m)) && v.warning.reason.includes(String(BUSY.threshold)));
  // No breach, nothing to downgrade.
  assert.equal(verdict(gateRun({ frameMs: 200 }), BUSY).downgrade, false);
});

test('(c) every other failure still fails on a busy host, alone or with a frame-ms breach', () => {
  const cases = {
    'deterministic optedOut': { deterministic: 'optedOut' },
    'deterministic optedIn': { deterministic: 'optedIn' },
    'raf below the minimum': { raf: LOAD_C.optedInMinRaf - 1 },
    'maxRafMs above the cap': { maxRafMs: LOAD_C.optedInMaxFrameMs + 1 },
    'aborted optedOut': { error: 'optedOut' },
    'aborted optedIn': { error: 'optedIn' },
    'a failure without a row': { extraFailure: 'stopped by SIGTERM (test deadline) before completion' },
  };
  for (const [label, opts] of Object.entries(cases)) {
    for (const frameMs of [360, 200]) {
      const run = gateRun({ ...opts, frameMs });
      assert.ok(run.failures.length >= 1, label);
      assert.equal(verdict(run, BUSY).downgrade, false, label + ' frameMs=' + frameMs);
    }
  }
  // An error recorded without its failing row still blocks the downgrade.
  const errored = gateRun();
  errored.profiles.optedOut.error = 'Error: boom';
  assert.equal(verdict(errored, BUSY).downgrade, false);
  // Missing raf or maxRafMs rows block it too.
  for (const name of FRAME_GUARD_CHECKS) {
    const run = gateRun();
    run.profiles.optedIn.checks = run.profiles.optedIn.checks.filter(r => r.name !== name);
    assert.equal(verdict(run, BUSY).downgrade, false, name);
  }
});

test('calibration, narrowed, stopped and partial runs never downgrade', () => {
  for (const mode of ['calibrate', 'narrowed', 'stopped', '', null]) {
    assert.equal(verdict(gateRun(), BUSY, mode).downgrade, false, String(mode));
  }
  const partial = gateRun();
  delete partial.profiles.optedOut;
  assert.equal(verdict(partial, BUSY).downgrade, false);
  assert.equal(frameMsDowngrade(undefined).downgrade, false);
});
