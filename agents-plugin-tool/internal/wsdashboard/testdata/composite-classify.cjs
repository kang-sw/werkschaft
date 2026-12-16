// Pure classification rules of the composite accumulation budget gate
// (composite-budget.browser.cjs), kept free of the browser so
// composite-classify.test.cjs can pin them.
'use strict';

// The shell bottom-bar refit (wsdashboard rail.js botWatch -> botOver) runs
// in its own scheduler flush whenever the bar's labels mutate (periodic
// relative-time relabels, companion status), independent of the traced
// scroll: (4939)=a allows it while idle, and (4985)=a gives such flushes their
// own decrease-only ceiling (ambientRefitFlush, 2 -> 0 when
// 261215-refactor-board-rail-scroll-scheduler-migration lands). A flush is
// ambient only when every forced layout in it is botOver; the strict #convo
// read-pass rule counts every other flush.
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

module.exports = { AMBIENT_REFIT, FLUSH_PHASE_LINES, isAmbientRefit, tallyFlushes, flushPhase, schedulerBucket };
