// Pure classification rules of the composite accumulation budget gate
// (composite-budget.browser.cjs), kept free of the browser so
// composite-classify.test.cjs can pin them.
'use strict';

const assert = require('node:assert/strict');

// Reject relaxed budgets before launching Chromium. The former #convo
// decrease-only forced-layout allowance (4938) is retired and hard-frozen at
// zero; only bcolSchedulerFlush and the Owner5995=a optedOut #convo scheduler
// read-pass ceiling retain bounded scheduler allowances.
function assertScrollCeilings(c) {
  for (const key of ['boardRailForced', 'bcolNonDeferredForced', 'ambientRefitFlush', 'convoScrollForced']) {
    assert.equal(c[key], 0, 'frozen composite ceiling ' + key);
  }
  assert.equal(c.schedulerReadPassFlush, 1, 'frozen composite ceiling schedulerReadPassFlush');
  for (const [key, max] of Object.entries({ bcolSchedulerFlush: 1, optedOutConvoSchedulerReadPassFlush: 6 })) {
    assert.ok(Number.isSafeInteger(c[key]) && c[key] >= 0 && c[key] <= max, key + ' must be between 0 and ' + max);
  }
}

// scrollSchedulerFlushCheck selects the scheduler read-pass flush ceiling for
// one pure-scroll surface. Owner5995=a calibrates only optedOut #convo to
// optedOutConvoSchedulerReadPassFlush; optedIn #convo and every other surface
// keep schedulerReadPassFlush, and #bcol keeps bcolSchedulerFlush. When result
// is supplied it also applies the strict at-most-one-layout-per-flush rule,
// which no surface is allowed to relax.
function scrollSchedulerFlushCheck(profile, selector, ceilings, result) {
  const limit = selector === '#bcol'
    ? ceilings.bcolSchedulerFlush
    : selector === '#convo' && profile === 'optedOut'
      ? ceilings.optedOutConvoSchedulerReadPassFlush
      : ceilings.schedulerReadPassFlush;
  if (!result) return { limit };
  return {
    limit,
    ok: result.schedulerFlushes <= limit && result.schedulerMaxPerFlush <= 1,
  };
}

// A pure-scroll flush made entirely of shell botOver layouts fails the
// zero ambientRefitFlush limit (4985). Mixed flushes count toward the
// surface's scheduler limit. The visible idle rAF allowance (4939) is separate.
const AMBIENT_REFIT = { rel: 'wsdashboard/assets/rail.js', fn: 'botOver', requester: 'phasedFit' };

// isAmbientRefit reports whether one scheduler forced layout is the bottom-bar
// refit: its top stack frame is botOver and resolves to the shell rail.js.
function isAmbientRefit(top, rel) {
  return !!top && top.functionName === AMBIENT_REFIT.fn && rel === AMBIENT_REFIT.rel;
}

// tallyFlushes groups scheduler forced layouts ({task, ambient}) into flushes
// by task: a flush is ambient when every layout in it is ambient.
function tallyFlushes(layouts) {
  const perFlush = new Map();
  for (const l of layouts) {
    const pf = perFlush.get(l.task) || { n: 0, ambient: true };
    pf.n++; pf.ambient = pf.ambient && !!l.ambient;
    perFlush.set(l.task, pf);
  }
  const flushes = [...perFlush.values()];
  const ambientFlushes = flushes.filter(p => p.ambient).length;
  return { ambientFlushes, schedulerFlushes: flushes.length - ambientFlushes, schedulerMaxPerFlush: Math.max(0, ...flushes.map(p => p.n)) };
}

// The layout scheduler (wswhiteboard layout-phase.js flush) runs every step
// through run(), from one call site per phase. A forced layout's stack names
// that call site in its flush frame, so the phase is read off the flush
// frame's source line: read steps and post-write reads may pay one layout per
// flush, a write step (or trailing write) that forces layout read geometry in
// the write phase and is hard. An unknown line is not a read phase.
const FLUSH_PHASE_LINES = [
  { line: 'if (batch[i].active) { count++; run(batch[i]); }', phase: 'read' },
  { line: 'batchWrites.forEach(run);', phase: 'write' },
  { line: 'batchPostReads.forEach(run);', phase: 'post-write-read' },
  { line: 'trailing.forEach(run);', phase: 'write' },
];
function norm(s) { return String(s || '').trim().replace(/\s+/g, ' '); }

// flushPhase maps a flush frame's served source line to its scheduler phase
// ('' when the line is none of the step call sites).
function flushPhase(line) {
  const l = norm(line);
  const hit = FLUSH_PHASE_LINES.find(p => p.line === l);
  return hit ? hit.phase : '';
}

// schedulerBucket classifies one scheduler forced layout: 'read' when it was
// paid in a read pass (read or post-write read), 'hard' otherwise.
function schedulerBucket(phase) {
  return phase === 'read' || phase === 'post-write-read' ? 'read' : 'hard';
}

// (4936)=a: charge each forced layout under a gesture flush/frame to
// boardRailForced even when the top frame belongs to another file.
const GESTURE_LOOP = { rel: 'wsdashboard/assets/dashboard-board-gesture.js', fns: /^(flush|frame)$/ };

// stackRoute reads one forced layout's stack (top frame first; each frame
// { functionName, rel, scheduler, line }, scheduler set when the frame
// resolves to layout-phase.js): whether it ran in a scheduler step, that
// step's phase (from the scheduler flush frame's call site), and whether a
// gesture-loop frame/flush sits above the scheduler frame. The latter is the
// board's own frame run from inside a scheduler step: (4936)=a charges each
// such layout to the gesture loop, never to the enclosing flush, so a whole
// set of board layouts cannot pass as one read-pass flush.
function stackRoute(frames) {
  let sched = -1, phase = '', gesture = -1;
  for (let i = 0; i < frames.length; i++) {
    const fr = frames[i] || {}, fn = fr.functionName || '';
    if (fr.scheduler && /^(flush|run)$/.test(fn)) {
      if (sched < 0) sched = i;
      if (fn === 'flush') { phase = flushPhase(fr.line); break; }
      continue;
    }
    if (i > 0 && gesture < 0 && GESTURE_LOOP.fns.test(fn) && fr.rel === GESTURE_LOOP.rel) gesture = i;
  }
  return { sched: sched >= 0, phase, nestedGesture: sched >= 0 && gesture > 0 && gesture < sched };
}

// Renderer coverage (CB-05). Playwright refuses a CDP session for a frame
// that shares its parent's renderer with exactly this message; only that
// positive identification lets the parent's counters cover the frame. A
// detached frame left the set; any other attachment failure is uncertain
// and the sample retries against a refreshed frame set.
const SHARED_SESSION = /does not have a separate CDP session/;
function attachOutcome(err, detached) {
  if (detached) return 'detached';
  return SHARED_SESSION.test(String((err && err.message) || err || '')) ? 'shared' : 'retry';
}

// sumByIsolate adds per-target DOM counters once per renderer isolate: the
// counters are per renderer, so targets that report the same isolate id are
// one renderer. Two renderers with equal counters still both count. A
// sample without an isolate id cannot be placed and throws.
function sumByIsolate(samples) {
  const seen = new Set();
  const acc = { nodes: 0, documents: 0, jsEventListeners: 0, targets: 0, renderers: 0 };
  for (const s of samples) {
    if (!s || !s.isolate) throw new Error('renderer sample without an isolate id');
    acc.targets++;
    if (seen.has(s.isolate)) continue;
    seen.add(s.isolate);
    acc.renderers++;
    acc.nodes += s.nodes; acc.documents += s.documents; acc.jsEventListeners += s.jsEventListeners;
  }
  return acc;
}

// abortVerdict classifies one aborted lazy history read (CB-01) from the
// evidence taken when it failed: { detached, requestDoc, failureDoc,
// contextDestroyed }. The issuing document's teardown is proven when its
// frame detached, its execution context was destroyed by the unload, or
// the frame now holds another document (another document token). A
// same-document URL change (a warm swap's history.replaceState) keeps the
// token and proves nothing; an abort without a document on record is
// unproven. Only a proven teardown is a cancellation; the rest are errors.
function abortVerdict(ev) {
  if (!ev) return 'error';
  if (ev.detached) return 'cancelled';
  if (!ev.requestDoc) return 'error';
  if (ev.contextDestroyed) return 'cancelled';
  return ev.failureDoc && ev.failureDoc !== ev.requestDoc ? 'cancelled' : 'error';
}

// An applied page spends the automatic fill for the topic revision. A
// different cursor or limit (including the next page) cannot earn a second
// automatic fill. Explicit paging still counts as admission for later visits.
function rangeVerdict(previous, request) {
  const valid = r => r && typeof r.topic === 'string' && r.topic && typeof r.revision === 'string' && r.revision &&
    ['before', 'after'].includes(r.direction) && Number.isSafeInteger(r.cursor) && r.cursor >= 0 && Number.isSafeInteger(r.limit) && r.limit > 0;
  if (!valid(request) || typeof request.explicit !== 'boolean' || typeof request.pressure !== 'boolean' ||
      (previous !== null && !valid(previous))) throw Error('incomplete range measurement ' + JSON.stringify({ previous, request }));
  if (request.explicit) return 'explicit';
  if (!previous || previous.topic !== request.topic) return 'first';
  if (previous.revision !== request.revision || previous.incarnation !== request.incarnation) return 'stale';
  return request.pressure ? 'pressure' : 'redundant';
}

function retentionChecks(first, current) {
  const valid = n => Number.isSafeInteger(n) && n >= 0;
  return ['topic-stream', 'history-gap'].flatMap(cls => ['roots', 'listeners'].map(key => {
    const limit = first?.[cls]?.[key], observed = current?.[cls]?.[key];
    return { name: 'retained detached .' + cls + ' ' + key + ' after GC vs cycle 0',
      ok: valid(limit) && valid(observed) && observed <= limit, observed, limit };
  }));
}

module.exports = { assertScrollCeilings, scrollSchedulerFlushCheck, rangeVerdict, retentionChecks, AMBIENT_REFIT, FLUSH_PHASE_LINES, GESTURE_LOOP, abortVerdict, attachOutcome, isAmbientRefit, tallyFlushes, flushPhase, schedulerBucket, stackRoute, sumByIsolate };
