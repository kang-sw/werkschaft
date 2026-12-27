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

// Host load ((4436)=a, (8845)). loadSample reads one os.loadavg() sample:
// Windows has no load average (Node returns [0, 0, 0]), so it is detected by
// platform, and a throwing or non-finite reading is unavailable. Any
// unavailable source is a quiet host.
function loadSample(platform, read) {
  if (platform === 'win32') return { source: 'unavailable-win32', loadavg: null };
  let v;
  try { v = read(); } catch (e) { return { source: 'unavailable', loadavg: null }; }
  if (!Array.isArray(v) || v.length < 1 || !v.every(Number.isFinite)) return { source: 'unavailable', loadavg: null };
  return { source: 'os.loadavg', loadavg: v.slice(0, 3) };
}

// hostLoad is the busy verdict over the opted-in idle window ((8840),
// (8841)): the larger 1-minute load of the samples taken before and after
// the window exceeds cores * busyLoadPerCore. An unavailable sample, a
// non-positive or non-numeric ratio, or an unknown core count makes the host
// quiet, which keeps the strict frame-ms ceiling.
function hostLoad(before, after, cores, busyLoadPerCore) {
  const bad = [before, after].filter(s => !s || s.source !== 'os.loadavg' || !Array.isArray(s.loadavg) || !Number.isFinite(s.loadavg[0]));
  const source = bad.length ? (bad[0] && typeof bad[0].source === 'string' && bad[0].source !== 'os.loadavg' ? bad[0].source : 'unavailable') : 'os.loadavg';
  const sampled1m = bad.length ? null : Math.max(before.loadavg[0], after.loadavg[0]);
  const ratioOk = typeof busyLoadPerCore === 'number' && Number.isFinite(busyLoadPerCore) && busyLoadPerCore > 0;
  const coresOk = Number.isSafeInteger(cores) && cores > 0;
  const threshold = ratioOk && coresOk ? cores * busyLoadPerCore : null;
  return {
    source, before: (before && before.loadavg) || null, after: (after && after.loadavg) || null, sampled1m,
    cores: coresOk ? cores : null, busyLoadPerCore: ratioOk ? busyLoadPerCore : null, threshold,
    busy: sampled1m !== null && threshold !== null && sampled1m > threshold,
  };
}

// rafMsPerFrame is the normalized per-frame wall time of an idle window
// (rafMs / raf, two decimals), null when no frame ran ((8845)).
function rafMsPerFrame(rafMs, raf) {
  return Number.isSafeInteger(raf) && raf > 0 && Number.isFinite(rafMs) ? Math.round(rafMs / raf * 100) / 100 : null;
}

// The one check a busy host may downgrade ((4435)=a), and the opted-in idle
// frame checks that must still pass for it.
const FRAME_MS_CHECK = { profile: 'optedIn', name: 'opted-in visible: frame callback ms per window' };
const FRAME_GUARD_CHECKS = ['opted-in visible: animation stays alive', 'opted-in visible: max frame callback ms'];

// frameMsDowngrade decides once, at the end of an enforced run, whether an
// optedInFrameMsPerWindow breach becomes a warning ((4435)=a, (8843)). input:
// { run, profiles, failureCount, load } where run is 'enforced' for a full
// gated run (anything else: calibration, narrowed, SIGTERM-stopped), profiles
// is report.profiles (check rows { name, ok, observed, limit } and error),
// failureCount is failures.length and load is profiles.optedIn.idle.load.
// It downgrades only when both profiles completed without error, the frame-ms
// row is the sole failing row and the sole failure, the raf and maxRafMs
// rows passed, and the sampled host load is busy. The result names the row
// so the caller can annotate it.
function frameMsDowngrade(input) {
  const no = reason => ({ downgrade: false, reason });
  const { run, profiles, failureCount, load } = input || {};
  if (run !== 'enforced') return no('not an enforced full run: ' + run);
  if (!profiles || !profiles.optedOut || !profiles.optedIn) return no('a profile did not run');
  for (const [name, p] of Object.entries(profiles)) {
    if (p.error) return no(name + ' profile aborted');
    if (!Array.isArray(p.checks)) return no(name + ' profile has no checks');
  }
  const failing = Object.entries(profiles).flatMap(([profile, p]) => p.checks.filter(r => !r || r.ok !== true).map(row => ({ profile, row })));
  if (failing.length !== 1 || failureCount !== 1) return no('failures besides the frame-ms check: ' + failing.length + ' rows, ' + failureCount + ' failures');
  const { profile, row } = failing[0];
  if (profile !== FRAME_MS_CHECK.profile || !row || row.name !== FRAME_MS_CHECK.name) return no('the failing check is not ' + FRAME_MS_CHECK.profile + ': ' + FRAME_MS_CHECK.name);
  if (!Number.isFinite(row.observed) || !Number.isFinite(row.limit) || !(row.observed > row.limit)) return no('the frame-ms row is not a measured breach');
  const rows = profiles.optedIn.checks;
  for (const name of FRAME_GUARD_CHECKS) {
    if (!rows.some(r => r.name === name && r.ok === true)) return no('opted-in idle check did not pass: ' + name);
  }
  // Re-derive the verdict from the sampled fields so a malformed load object
  // stays quiet (strict).
  const busy = !!load && load.busy === true && load.source === 'os.loadavg' && Number.isFinite(load.sampled1m) &&
    Number.isFinite(load.threshold) && load.threshold > 0 && load.sampled1m > load.threshold;
  if (!busy) return no('quiet host');
  const reason = 'busy host: 1-minute loadavg ' + load.sampled1m + ' > ' + load.threshold + ' (' + load.cores + ' cores x ' + load.busyLoadPerCore +
    ', ' + load.source + ' around the opted-in idle window); raf, maxRafMs and every deterministic check passed';
  return { downgrade: true, row, warning: { profile, check: row.name, observed: row.observed, limit: row.limit, reason } };
}

module.exports = { assertScrollCeilings, scrollSchedulerFlushCheck, rangeVerdict, retentionChecks, loadSample, hostLoad, rafMsPerFrame, frameMsDowngrade, FRAME_MS_CHECK, FRAME_GUARD_CHECKS, AMBIENT_REFIT, FLUSH_PHASE_LINES, GESTURE_LOOP, abortVerdict, attachOutcome, isAmbientRefit, tallyFlushes, flushPhase, schedulerBucket, stackRoute, sumByIsolate };
