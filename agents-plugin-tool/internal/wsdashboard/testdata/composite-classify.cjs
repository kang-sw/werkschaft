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

module.exports = { AMBIENT_REFIT, isAmbientRefit, tallyFlushes };
