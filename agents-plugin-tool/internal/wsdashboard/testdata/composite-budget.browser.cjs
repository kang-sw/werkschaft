// Run by TestCompositeAccumulationBudgetBrowser: the composite long-lived
// accumulation and budget gate (frontend-authoring.md section 7).
//
// One shell (/s/livesession) with its session frame (?frame=1) and doc frames
// runs, per companion profile:
//   - opted-out: companion disabled, scenery off. CYCLES full bidirectional
//     traversal cycles of the board (lazy history expanded) and the unpinned
//     conversation, with live streaming updates; pure-scroll traces; a docked
//     panel, open asks, a draft, IME composition and a text selection;
//     hide/reveal; A -> B -> A.
//   - opted-in: VRM companion visible and scenery on; pure-scroll trace, a
//     visible idle window (animation alive, bounded frame work, no forced
//     layout), hide/reveal with wake, A -> B -> A.
// Both profiles finish with a pre-baseline A check, one warmup rail-click
// B -> A roundtrip to reach the warm A baseline, and three measured
// rail-click B -> A returns on the same document and board column.
// Every number is checked against the frozen ceilings of
// composite-budget.json; nothing is derived per run. A failure prints the full
// observed report with the deployed identity (checkout HEAD, live source and
// sha256 of every served script/stylesheet) so a trace location resolves to
// exact source. WS_COMPOSITE_CALIBRATE=1 prints the report without enforcing
// (calibration only; the Go test refuses it under WS_REQUIRE_BROWSER_GATE=1).
// WS_COMPOSITE_INJECT=forced-layout|dom-leak|detached-leak|redundant-range
// or {topic-stream,history-gap}-{root,listener}|swap-retained-frame injects
// a deliberate offender.
'use strict';
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const { isDeepStrictEqual } = require('node:util');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, suiteBudgetMs, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { measureRetained, injectRetention } = require('./composite-retention.cjs');
const { assertScrollCeilings, scrollSchedulerFlushCheck, rangeVerdict, retentionChecks, loadSample, hostLoad, rafMsPerFrame, frameMsDowngrade, AMBIENT_REFIT, GESTURE_LOOP, abortVerdict, attachOutcome, isAmbientRefit, tallyFlushes, schedulerBucket, stackRoute, sumByIsolate } = require('./composite-classify.cjs');

const B = JSON.parse(fs.readFileSync(path.join(__dirname, 'composite-budget.json'), 'utf8'));
const M = B.measurement, C = B.ceilings;
const [base, control, vrmID] = process.argv.slice(2);
const CALIBRATE = process.env.WS_COMPOSITE_CALIBRATE === '1';
const INJECT = process.env.WS_COMPOSITE_INJECT || '';
const IDENTITY = JSON.parse(process.env.WS_COMPOSITE_IDENTITY || '{}');
// WS_COMPOSITE_INVALIDATIONS=1 is the diagnostics mode: invalidation
// tracking, rAF requesters, loading-state setters, per-cycle requests and
// JS-retained detached subtrees. It slows the run; ceilings never come from it.
const DIAG = process.env.WS_COMPOSITE_INVALIDATIONS === '1';
// DevTools' JS invocation events: a Layout nested in one was asked for by script.
const JS = new Set(['FunctionCall', 'EvaluateScript', 'EventDispatch', 'TimerFire', 'FireAnimationFrame', 'FireIdleCallback', 'RunMicrotasks', 'v8.run', 'v8.callFunction', 'V8.Execute', 'v8.evaluateModule', 'XHRReadyStateChange', 'XHRLoad']);
// report.warnings holds a busy-host downgraded optedInFrameMsPerWindow breach
// ((4435)=a); it never holds any other check.
const report = { identity: IDENTITY, calibrationHost: B.calibration.host, fixture: B.fixture, measurement: M, profiles: {}, gateEdges: [], warnings: [] };
const failures = [];
// The one quiescence observation window (3987), from the frozen constants.
const QUIESCENCE_WINDOW_MS = M.quiescenceWindowMs;
// Lease owners that must be idle when hidden or opted out (3987), and the
// companion stage owners exempt while an opted-in VRM is visible.
const COSMETIC_OWNERS = 'companion|vrm|scenery|gal-launch|relay|scheduler|stage|quip|tracker';
const COMPANION_OWNERS = '^companion$|vrm|stage|quip';
// Keep the original deferred and ratchets report fields for trace comparison.
// The board/rail files (3804) now have a shared zero limit. The shell rail.js
// refit is tracked separately from the whiteboard rail.
const DEFERRED = {
  'wsdashboard/assets/dashboard-board-gesture.js': path.join(__dirname, '../assets/dashboard-board-gesture.js'),
  'wsdashboard/assets/dashboard-board-gesture-frame.js': path.join(__dirname, '../assets/dashboard-board-gesture-frame.js'),
  'wsdashboard/assets/dashboard-board-scroll.js': path.join(__dirname, '../assets/dashboard-board-scroll.js'),
  'wswhiteboard/assets/rail.js': path.join(__dirname, '../../wswhiteboard/assets/rail.js'),
};
const NOT_DEFERRED = [path.join(__dirname, '../assets/rail.js')];
const DEFERRED_BY_PATH = new Map(Object.entries(DEFERRED).map(([rel, abs]) => [abs, rel]));
// Every frozen ceiling an enforced run reads (composite-budget.json).
const CEILING_KEYS = ['connectedPeak', 'plateauTolerance', 'templateNodes', 'unexplainedNodes', 'unexplainedGrowth', 'docFrames',
  'boardCacheBytes', 'boardCacheEntries', 'conversationCacheBytes', 'conversationCacheEntries', 'nonDroppableBytes', 'retraversalLoading',
  'schedulerReadPassFlush', 'bcolSchedulerFlush', 'optedOutConvoSchedulerReadPassFlush', 'ambientRefitFlush', 'boardRailForced', 'bcolNonDeferredForced', 'convoScrollForced', 'maxLayoutMs', 'scrollLayoutMs',
  'hiddenTimers', 'wakeFrames', 'optedInMinRaf', 'optedInMaxFrameMs', 'optedInFrameMsPerWindow', 'idleTimers', 'idleRaf', 'switchForced'];
// GESTURE_LOOP ((4936)=a) and stackRoute live in composite-classify.cjs.
// AMBIENT_REFIT, isAmbientRefit and tallyFlushes (composite-classify.cjs):
// a scheduler flush made only of the shell bottom-bar refit counts toward
// ambientRefitFlush ((4985)=a), every other flush toward the strict count.
// The #bcol sites (4937) have a zero limit. The #convo controller (4938) was a
// decrease-only allowance and is now hard-frozen at zero after its scheduler
// migration: an unscheduled forced layout anywhere in its asset on #convo is
// still attributed by file, after scheduler classification takes precedence.
// Each site matches on its top frame (resolved asset file, or url for srcdoc
// frames, plus the function name) and on every named caller somewhere below
// it. Outside its surface a match stays hard.
const SCROLL_SITES = {
  bcolNonDeferredForced: { surface: '#bcol', sites: [
    { name: 'stream-navigation history height', file: 'wswhiteboard/assets/stream-navigation-init.js', callers: ['init', 'virtualHydrate'] },
    { name: 'stream readyHeight', file: 'wswhiteboard/assets/stream-payload.js', top: 'readyHeight', callers: ['fillBatch'] },
    { name: 'srcdoc card init layout', url: 'about:srcdoc', top: 'layout', callers: ['initBody', 'init'] },
  ] },
  convoScrollForced: { surface: '#convo', sites: [
    // ConvoScroll ships as two ordered fragments; either one is the same owner.
    { name: 'convo dashboard-convo-scroll-core.js', file: 'wsdashboard/assets/dashboard-convo-scroll-core.js', callers: [] },
    { name: 'convo dashboard-convo-scroll.js', file: 'wsdashboard/assets/dashboard-convo-scroll.js', callers: [] },
  ] },
};

// sampleLoad reads the host load average now ((4436)=a, loadSample).
function sampleLoad() { return loadSample(process.platform, () => os.loadavg()); }

// hostDescriptor names the machine a run measured on (3989): the frozen
// layout-duration ceilings were calibrated on calibration.host. Its loadavg is
// a launch-time snapshot for context only; the busy verdict samples around
// the opted-in idle window ((8841)).
function hostDescriptor(browser) {
  const cpus = os.cpus();
  const load = sampleLoad();
  return { os: os.platform() + ' ' + os.release() + ' ' + os.arch(), cpu: (cpus[0] && cpus[0].model) || '', cores: cpus.length, chromium: browser.version(), loadavg: load.loadavg, loadSource: load.source };
}

// The served classic bundles are ordered source fragments joined without
// rewriting, so a stack frame's bundle line is a verbatim source line.
// sourceIndex maps each normalized source line of the dashboard and
// whiteboard assets to the files (and line numbers) holding it.
let sourceIndexCache = null;
function sourceIndex() {
  if (sourceIndexCache) return sourceIndexCache;
  const lines = new Map(), byFile = new Map();
  const walk = dir => {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const p = path.join(dir, ent.name);
      if (ent.isDirectory()) { walk(p); continue; }
      if (!/\.(js|mjs)$/.test(ent.name) || /\.test\./.test(ent.name)) continue;
      const ls = fs.readFileSync(p, 'utf8').split('\n').map(norm);
      byFile.set(p, ls);
      ls.forEach((l, i) => { if (!l) return; if (!lines.has(l)) lines.set(l, []); lines.get(l).push([p, i]); });
    }
  };
  walk(path.join(__dirname, '../assets'));
  walk(path.join(__dirname, '../../wswhiteboard/assets'));
  sourceIndexCache = { lines, byFile };
  return sourceIndexCache;
}
function norm(s) { return String(s).trim().replace(/\s+/g, ' '); }

// resolveFrame maps one trace stack frame to the single asset file holding
// its served source line ('' when the line is absent, ambiguous or the
// script is not fetchable, e.g. a srcdoc frame).
const servedCache = new Map();
const ASSET_ROOT = path.join(__dirname, '../..');
async function resolveFrame(tab, fr) {
  if (!fr || !/^https?:/.test(fr.url || '')) return { file: '', src: '', line: '' };
  if (!servedCache.has(fr.url)) {
    try { const res = await tab.context().request.get(fr.url); servedCache.set(fr.url, res.ok() ? (await res.text()).split('\n') : null); } catch (e) { servedCache.set(fr.url, null); }
  }
  const body = servedCache.get(fr.url);
  // Trace stack frames carry 1-based line numbers.
  const i = fr.lineNumber - 1;
  if (!body || i < 0 || i >= body.length) return { file: '', src: '', line: '' };
  const idx = sourceIndex();
  const src = norm(body[i]);
  const next = norm(body[i + 1] || '');
  let hits = (idx.lines.get(src) || []).slice();
  // A short line is ambiguous on its own: require the next line too.
  if (src.length < 24) hits = hits.filter(([p, j]) => (idx.byFile.get(p)[j + 1] || '') === next);
  const files = [...new Set(hits.map(h => h[0]))];
  return { file: files.length === 1 ? files[0] : '', line: src, src: src + (files.length === 1 ? ' [' + path.relative(ASSET_ROOT, files[0]) + ']' : ' [' + files.length + ' files]') };
}

// classify splits a trace's script-forced layouts (3986): the scheduler's
// own read pass (a stack frame inside layout-phase.js flush/run, bundled or
// not, whose flush call site is a read or post-write-read step; a write-phase
// or unidentified scheduler layout gets no read-pass allowance and is
// classified like any unscheduled layout), layouts whose top stack frame
// resolves to a board/rail file or whose stack passes through a gesture
// flush/frame, the named sites of the traced surface, and everything else
// (including unattributable layouts). Nested gestures are charged per layout.
async function classify(tab, a, surface) {
  const out = { hard: [], scheduler: [], phases: {}, schedulerFlushes: 0, schedulerMaxPerFlush: 0, ambientFlushes: 0, deferred: {}, deferredTotal: 0, deferredSites: {}, ratchets: {}, ratchetSites: {}, writers: {}, hardWriters: {} };
  for (const rel of Object.keys(DEFERRED)) out.deferred[rel] = 0;
  for (const key of Object.keys(SCROLL_SITES)) out.ratchets[key] = 0;
  const schedLayouts = [];
  for (const f of a.forced) {
    // Only flush/run/frame frames take part in routing: resolve just those.
    const frames = [];
    for (const fr of f.st) {
      const fn = fr.functionName || '';
      if (!/^(flush|run|frame)$/.test(fn)) { frames.push({ functionName: fn }); continue; }
      const rf = await resolveFrame(tab, fr);
      frames.push({ functionName: fn, rel: relOf(rf.file), line: rf.line, scheduler: /layout-phase\.js$/.test(fr.url || '') || /layout-phase\.js$/.test(rf.file) });
    }
    const route = stackRoute(frames);
    let sched = route.sched, phase = route.phase;
    // deferredSites records the top three frames of each board/rail layout.
    const deferredSite = () => { const k = f.where.split(' < ').slice(0, 3).join(' < '); out.deferredSites[k] = (out.deferredSites[k] || 0) + 1; };
    if (route.nestedGesture) {
      out.phases['gesture-nested'] = (out.phases['gesture-nested'] || 0) + 1;
      out.deferred[GESTURE_LOOP.rel]++; out.deferredTotal++; deferredSite();
      for (const w of f.writers || []) {
        const label = w.k + (w.fr ? ' :: ' + (await resolveFrame(tab, w.fr)).src.slice(0, 110) : '');
        out.writers[label] = (out.writers[label] || 0) + 1;
      }
      continue;
    }
    if (sched) {
      out.phases[phase || 'unknown'] = (out.phases[phase || 'unknown'] || 0) + 1;
      if (schedulerBucket(phase) !== 'read') sched = false;
    }
    const labels = [];
    for (const w of f.writers || []) {
      const label = w.k + (w.fr ? ' :: ' + (await resolveFrame(tab, w.fr)).src.slice(0, 110) : '');
      out.writers[label] = (out.writers[label] || 0) + 1;
      labels.push(label);
    }
    if (sched) {
      out.scheduler.push(f.where);
      const fr0 = f.st[0];
      // Resolve the served source only for a botOver candidate.
      const rel = fr0 && fr0.functionName === AMBIENT_REFIT.fn ? relOf((await resolveFrame(tab, fr0)).file) : '';
      schedLayouts.push({ task: f.task, ambient: isAmbientRefit(fr0, rel) });
      continue;
    }
    const r = await resolveFrame(tab, f.st[0]);
    if (r.file && DEFERRED_BY_PATH.has(r.file) && !NOT_DEFERRED.includes(r.file)) { out.deferred[DEFERRED_BY_PATH.get(r.file)]++; out.deferredTotal++; deferredSite(); continue; }
    if (await underGestureLoop(tab, f.st)) { out.deferred[GESTURE_LOOP.rel]++; out.deferredTotal++; deferredSite(); continue; }
    const rk = scrollSiteOf(f.st, r, surface);
    if (rk) {
      out.ratchets[rk.key]++;
      out.ratchetSites[rk.site] = (out.ratchetSites[rk.site] || 0) + 1;
      continue;
    }
    out.hard.push(f.where + (r.src ? ' :: ' + r.src.slice(0, 140) : ''));
    // Per hard site, the writes its forced layouts paid for (diagnostics).
    const site = f.where.split(' < ')[0], hw = out.hardWriters[site] = out.hardWriters[site] || {};
    for (const l of labels) hw[l] = (hw[l] || 0) + 1;
  }
  Object.assign(out, tallyFlushes(schedLayouts));
  out.ratchetTotal = Object.values(out.ratchets).reduce((s, n) => s + n, 0);
  return out;
}

// ambientIdleRafs splits an idle window's rAF callbacks into the (4939)=a
// bottom-bar refit (the scheduler's flush, requested by botWatch phasedFit in
// wsdashboard rail.js) and everything else.
async function ambientIdleRafs(tab, a) {
  const out = { refit: 0, other: 0 };
  for (const f of a.rafFires || []) {
    let refit = false;
    if (f.fr && f.fr.functionName === 'flush' && /layout-phase\.js$/.test((await resolveFrame(tab, f.fr)).file)) {
      for (const fr of f.req) {
        if (fr.functionName === AMBIENT_REFIT.requester && relOf((await resolveFrame(tab, fr)).file) === AMBIENT_REFIT.rel) { refit = true; break; }
      }
    }
    if (refit) out.refit++; else out.other++;
  }
  // A rAF the trace saw fire without a callee record still counts.
  out.other += Math.max(0, a.raf - (a.rafFires || []).length);
  return out;
}

function relOf(file) { return file ? path.relative(ASSET_ROOT, file).split(path.sep).join('/') : ''; }

// underGestureLoop reports a gesture flush/frame below the top frame (4936).
async function underGestureLoop(tab, st) {
  for (const fr of st.slice(1)) {
    if (!GESTURE_LOOP.fns.test(fr.functionName || '')) continue;
    if (relOf((await resolveFrame(tab, fr)).file) === GESTURE_LOOP.rel) return true;
  }
  return false;
}

// Match only the named sites on this surface. Unmatched layouts stay hard.
function scrollSiteOf(st, top, surface) {
  const fr0 = st[0] || {};
  const names = st.slice(1).map(fr => fr.functionName || '');
  for (const [key, rt] of Object.entries(SCROLL_SITES)) {
    if (rt.surface !== surface) continue;
    for (const s of rt.sites) {
      if (s.url ? fr0.url !== s.url : relOf(top.file) !== s.file) continue;
      if (s.top && fr0.functionName !== s.top) continue;
      if (!s.callers.every(c => names.includes(c))) continue;
      return { key, site: s.name };
    }
  }
  return null;
}

// sitesOf condenses a list of stack strings into per-site counts (the top
// frame), keeping one full example per site, so reports stay bounded.
function sitesOf(list) {
  const out = {};
  for (const w of list) {
    const k = w.split(' :: ')[0].split(' < ')[0];
    if (!out[k]) out[k] = { n: 0, example: w.slice(0, 400) };
    out[k].n++;
  }
  return out;
}
// callbackSources resolves each traced rAF/timer callback to its source line.
async function callbackSources(tab, a) {
  const out = {};
  for (const [k, n] of Object.entries(a.callbacks)) {
    const fr = a.callbackFrames && a.callbackFrames[k];
    out[k] = { n, src: fr ? (await resolveFrame(tab, fr)).src.slice(0, 160) : '' };
  }
  return out;
}
function summary(k) {
  return { hard: k.hard.length, hardSites: sitesOf(k.hard), scheduler: k.scheduler.length, phases: k.phases, schedulerFlushes: k.schedulerFlushes, schedulerMaxPerFlush: k.schedulerMaxPerFlush, ambientFlushes: k.ambientFlushes, schedulerSites: sitesOf(k.scheduler), deferred: k.deferred, deferredSites: k.deferredSites, ratchets: k.ratchets, ratchetSites: k.ratchetSites,
    writers: Object.fromEntries(Object.entries(k.writers).sort((a, b) => b[1] - a[1]).slice(0, 15)),
    hardWriters: Object.fromEntries(Object.entries(k.hardWriters).map(([s, w]) => [s, Object.fromEntries(Object.entries(w).sort((a, b) => b[1] - a[1]).slice(0, 8))])) };
}

// check records a ceiling comparison; the run fails after the report prints.
function check(profile, name, ok, observed, limit) {
  const row = { name, ok: !!ok, observed, limit };
  (report.profiles[profile].checks = report.profiles[profile].checks || []).push(row);
  if (!ok) failures.push(profile + ': ' + name + ' observed=' + JSON.stringify(observed) + ' limit=' + JSON.stringify(limit));
}

// idleWindow observes a fixed window in which nothing may happen (the
// quiescence checks: zero callbacks, zero forced layouts). It is never used
// to wait for something to happen.
function idleWindow() {
  return new Promise(resolve => {
    // testwait:allow-negative quiescence window: asserts that no cosmetic/scheduler callbacks fire while idle
    setTimeout(resolve, QUIESCENCE_WINDOW_MS);
  });
}

// probe runs in every document before its scripts: visibility emulation
// (headless Chromium never hides a page), mutation and loading-state
// counters, and the injected offenders of the mutation self-check.
const probe = inject => {
  const D = Document.prototype;
  const vis = Object.getOwnPropertyDescriptor(D, 'visibilityState');
  const hid = Object.getOwnPropertyDescriptor(D, 'hidden');
  const focus = D.hasFocus;
  // doc is this document's token: a same-document URL change (a warm
  // session swap's history.replaceState) keeps it, a new document has its own.
  const cmp = window.__cmp = { hidden: false, mut: 0, loading: 0, loadingSeen: [], watchLoading: false, leak: [], manual: { board: 0, conversation: 0 },
    doc: Math.random().toString(36).slice(2) + Date.now().toString(36) };
  // Capture the issuing revision synchronously. Looking up the topic after
  // the network event can find its replacement. Keep scalar evidence only.
  const pending = new WeakMap(), filled = cmp.filled = new Map();
  const dropped = cmp.dropped = new Set();
  const fetch = window.fetch;
  function watchFetch(input, init) {
    const u = new URL(input.url || input, location.href), q = u.searchParams;
    if (u.pathname === '/s/livesession/topic' && (q.has('before') || q.has('after'))) {
      const topic = q.get('name'), direction = q.has('before') ? 'before' : 'after';
      const sec = document.querySelector('#r-board section.topic[data-topic="' + CSS.escape(topic) + '"]');
      const gap = sec?.querySelector('.history-gap[data-' + direction + '="' + CSS.escape(q.get(direction)) + '"]');
      // Only the driver's explicit load-older clicks and their handoffs page
      // by intent. An unrecognized call site is charged as automatic.
      const explicit = /\bat (rangeLoad|rangeHandoff)\b/.test(new Error().stack);
      const page = { topic, revision: sec?.getAttribute('data-th'), incarnation: document.documentElement.getAttribute('data-board-incarnation'),
        direction, cursor: /^\d+$/.test(q.get(direction)) ? Number(q.get(direction)) : null, limit: Number(q.get('limit')), explicit, pressure: dropped.has(topic) };
      const entry = { url: u.href, page, previous: filled.get(topic) || null, matched: !!gap, admitted: false };
      cmp.ranges.push(entry);
      if (gap) pending.set(gap, entry);
    }
    return fetch.call(this, input, init);
  }
  if (location.pathname === '/s/livesession' && /[?&]frame=1/.test(location.search)) {
    cmp.ranges = [];
    window.fetch = watchFetch;
  }
  // pageInsert advances the cursor or removes a spent gap. An answer that
  // never reached the DOM (e.g. a detached flight) cannot spend a fill.
  const admission = (gap, removed) => {
    const entry = pending.get(gap);
    if (!entry) return;
    const page = entry.page;
    if (!removed && Number(gap.getAttribute('data-' + page.direction)) === page.cursor) return;
    pending.delete(gap);
    entry.admitted = true;
    filled.set(page.topic, page);
    dropped.delete(page.topic);
  };
  // Observe the cursor independently of data-loading, so a silent refetch
  // cannot evade the request check by skipping its loading UI.
  if (cmp.ranges) {
    const cursors = new MutationObserver(records => {
      for (const r of records) admission(r.target, false);
    });
    cursors.observe(document, { subtree: true, attributes: true, attributeFilter: ['data-before', 'data-after'] });
    cmp.stopRanges = () => {
      cursors.disconnect();
      if (window.fetch === watchFetch) window.fetch = fetch;
      cmp.ranges = null;
    };
  }
  // Each frame holds its own flag (setHidden writes every frame), so sandboxed
  // opaque-origin doc frames never reach across to window.top; a frame created
  // while hidden inherits a same-origin parent's flag.
  const isHidden = () => {
    if (cmp.hidden) return true;
    if (window.origin === 'null') return false;
    try { return !!(window.parent !== window && window.parent.__cmp && window.parent.__cmp.hidden); } catch (e) { return false; }
  };
  Object.defineProperty(D, 'visibilityState', { configurable: true, get() { return isHidden() ? 'hidden' : vis.get.call(this); } });
  Object.defineProperty(D, 'hidden', { configurable: true, get() { return isHidden() ? true : hid.get.call(this); } });
  D.hasFocus = function () { return isHidden() ? false : focus.call(this); };
  // (4940) loading states only; manual-load controls (3776) are counted
  // apart, per surface, and always: the board's residency button and the
  // conversation's older-history button (a button.rp right before .centries,
  // dashboard-conversation.js).
  const LOAD = '.ws-spin-blocks, [data-loading]';
  const manualKind = n => n.matches('.wb-residency-load') ? 'board'
    : n.matches('button.rp') && n.nextElementSibling && n.nextElementSibling.classList.contains('centries') ? 'conversation' : '';
  const watch = () => {
    new MutationObserver(recs => {
      cmp.mut += recs.length;
      for (const r of recs) {
        if (cmp.ranges && r.removedNodes.length) for (const node of r.removedNodes) admission(node, true);
        r.addedNodes.forEach(n => {
          if (n.nodeType !== 1) return;
          const k = manualKind(n);
          if (k) cmp.manual[k]++;
          cmp.manual.board += n.querySelectorAll('.wb-residency-load').length;
        });
      }
      if (!cmp.watchLoading) return;
      for (const r of recs) {
        const hit = n => { cmp.loading++; if (cmp.loadingSeen.length < 20) cmp.loadingSeen.push((n.className || n.nodeName) + ''); };
        if (r.type === 'attributes') { if (r.target.nodeType === 1 && r.target.matches(LOAD)) hit(r.target); continue; }
        r.addedNodes.forEach(n => { if (n.nodeType !== 1) return; if (n.matches(LOAD)) hit(n); n.querySelectorAll(LOAD).forEach(hit); });
      }
    }).observe(document, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ['data-loading', 'class'] });
  };
  if (document.documentElement) watch(); else document.addEventListener('DOMContentLoaded', watch);
  if (inject && inject !== 'swap-retained-frame' && /[?&]frame=1/.test(location.search)) {
    // Deliberate offenders (mutation self-check only).
    document.addEventListener('scroll', () => {
      if (inject === 'forced-layout') { document.body.style.setProperty('--cmp', String(Math.random())); void document.body.offsetHeight; }
      if (inject === 'dom-leak') { const d = document.createElement('div'); d.hidden = true; d.innerHTML = '<span></span>'.repeat(50); document.body.appendChild(d); }
      if (inject === 'detached-leak') { const d = document.createElement('div'); d.innerHTML = '<span></span>'.repeat(50); cmp.leak.push(d); }
    }, { capture: true, passive: true });
  }
};

// The in-page measurement helpers, evaluated per document.
function pageCount() {
  let n = 0;
  const stack = [document];
  while (stack.length) {
    const x = stack.pop();
    n++;
    if (x.shadowRoot) stack.push(x.shadowRoot);
    for (let c = x.firstChild; c; c = c.nextSibling) stack.push(c);
  }
  const L = window.wsResidencyLedger, A = window.wsActivityLease, S = window.wsLayoutScheduler;
  return {
    url: location.pathname + location.search, nodes: n,
    api: { scheduler: !!(S && typeof S.pending === 'function'), lease: !!(A && typeof A.snapshot === 'function'), ledger: !!(L && typeof L.snapshot === 'function') },
    ledger: L && typeof L.snapshot === 'function' ? L.snapshot() : null,
    lease: A && typeof A.snapshot === 'function' ? A.snapshot() : null,
    leakHeld: window.__cmp ? window.__cmp.leak.length : 0,
    manual: window.__cmp ? Object.assign({}, window.__cmp.manual) : null,
  };
}

// settleProbe is one poll of the (3987) settle predicate in one document:
// flush the frame scheduler, then report its live queue, the ledger's
// in-flight transition nodes, cosmetic lease owners still holding rAF or
// timers (companion owners exempt while opted in and visible) and the
// mutation counter.
function settleProbe(args) {
  const [cosmeticSrc, exemptSrc] = args;
  let flushError = '';
  try { if (typeof wsLayoutFlush === 'function') wsLayoutFlush(); else if (window.wsLayoutScheduler) window.wsLayoutScheduler.flush(); } catch (e) { flushError = String(e && e.message || e).slice(0, 160); }
  const S = window.wsLayoutScheduler;
  const p = S && typeof S.pending === 'function' ? S.pending() : null;
  const busy = !!(p && (p.reads || p.writes || p.postReads || p.trailingWrites || p.frame || p.holds || p.flushing));
  const L = window.wsResidencyLedger;
  const led = L && typeof L.snapshot === 'function' ? L.snapshot() : null;
  const A = window.wsActivityLease;
  const lease = A && typeof A.snapshot === 'function' ? A.snapshot() : null;
  const cos = new RegExp(cosmeticSrc), ex = exemptSrc ? new RegExp(exemptSrc) : null;
  const live = [];
  for (const [name, o] of Object.entries((lease && lease.owners) || {})) {
    if (!cos.test(name) || (ex && ex.test(name))) continue;
    if (o.raf || o.timers) live.push(name + ' raf=' + o.raf + ' timers=' + o.timers);
  }
  return { mut: window.__cmp ? window.__cmp.mut : 0, pending: busy ? p : null, transitions: led ? led.detachedNodes.transitions : 0, live, flushError,
    url: location.pathname + location.search, api: { scheduler: !!p, lease: !!lease, ledger: !!led } };
}

// Document classes (CB-05): the shell, its session frame and the sandboxed
// topic-body frames. Every one must answer every sample with its scheduler
// and lease (the session frame also its ledger); a missing API or an
// unscriptable live frame is never read as idle or 0. A topic-body frame is
// identified by its host element (iframe.doc-frame[data-srcdoc], the frame
// dashboard-frames.js mounts with the doc-frame bundle: layout-phase.js and
// activity-lease.js), not by its own scripts or URL, so a topic frame that
// lost either API cannot pass as some other document.
const docClass = url => /[?&]frame=1/.test(url) ? 'session' : /^\/s\//.test(url) ? 'shell' : /^(srcdoc|about:srcdoc)/.test(url) ? 'doc' : 'other';
const REQUIRED_API = { shell: ['scheduler', 'lease'], session: ['scheduler', 'lease', 'ledger'], doc: ['scheduler', 'lease'] };
function missingApi(kind, api) {
  return (REQUIRED_API[kind] || []).filter(k => !(api && api[k]));
}
const TOPIC_HOST = 'iframe.doc-frame[data-srcdoc]:not(.mockup-frame)';
// topicHosts caches, per frame, whether its host element is a topic-body
// frame (the host of a frame never changes; a remounted frame is a new one).
const topicHosts = new Map();
async function frameKind(tab, f, url) {
  const byUrl = docClass(url);
  if (f === tab.mainFrame() || byUrl === 'session' || byUrl === 'shell') return byUrl;
  if (!topicHosts.has(f)) {
    const h = await f.frameElement();
    try { topicHosts.set(f, await h.evaluate((el, sel) => el.matches(sel), TOPIC_HOST)); } finally { await h.dispose(); }
  }
  for (const k of [...topicHosts.keys()]) if (k.isDetached()) topicHosts.delete(k);
  return topicHosts.get(f) ? 'doc' : 'other';
}
// flushErrors collects scheduler flush steps that threw during settle polls
// (each such poll also keeps the settle predicate open); the report keeps it.
const flushErrors = [];

const twoFrames = () => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => r())));

// sha fetches through the browser context so the dashboard's session cookie
// applies; a bare Node fetch would hash the same auth rejection for every URL.
async function sha(tab, url) {
  const res = await tab.context().request.get(url);
  assert.ok(res.ok(), 'asset fetch ' + url + ' -> ' + res.status());
  return crypto.createHash('sha256').update(await res.body()).digest('hex').slice(0, 16);
}

// assets fetches every script/stylesheet the shell and session frame serve
// and stamps its sha256 into the identity (3756).
async function assets(tab, frame) {
  const urls = new Set();
  for (const f of [tab.mainFrame(), frame]) {
    for (const u of await f.evaluate(() => [...document.querySelectorAll('script[src], link[rel=stylesheet][href], link[rel=modulepreload][href]')].map(e => e.src || e.href))) urls.add(u);
  }
  const out = {};
  for (const u of [...urls].sort()) out[new URL(u).pathname] = await sha(tab, u);
  return out;
}

async function sessionFrame(tab) {
  await waitUntil('the session frame is mounted', async () => !!(await tab.$('iframe.sframe.on')));
  return (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
}

// settleMode tells the settle predicate which lease owners must be idle:
// cosmetic owners when hidden or opted out; opted in and visible, the
// companion stage owners are exempt.
const settleMode = { exempt: '' };

// settle waits (testwait budget) until in every frame the scheduler queue is
// empty, no transition nodes remain, the cosmetic lease owners are idle, and
// the summed mutation counter holds for M.settleStablePolls polls taken
// M.settlePollMs apart (3987).
async function settle(tab, frame, label) {
  let last = -1, stable = 0;
  await waitUntil(label + ': documents settle', async () => {
    let mut = 0;
    const why = [];
    for (const f of tab.frames()) {
      let s;
      try { s = await f.evaluate(settleProbe, [COSMETIC_OWNERS, settleMode.exempt]); } catch (e) {
        // A detached frame left the set; a live one that cannot answer
        // keeps the predicate open (a stable failure times out).
        if (!f.isDetached()) why.push(f.url().slice(0, 48) + ' unscriptable: ' + String(e.message || e).slice(0, 80));
        continue;
      }
      mut += s.mut;
      const u = f.url().slice(0, 48);
      if (s.flushError) {
        if (flushErrors.length < 20) flushErrors.push(label + ': ' + u + ' ' + s.flushError);
        why.push(u + ' flush threw: ' + s.flushError);
      }
      let kind;
      try { kind = await frameKind(tab, f, s.url); } catch (e) {
        if (!f.isDetached()) why.push(u + ' host unreadable: ' + String(e.message || e).slice(0, 80));
        continue;
      }
      const lack = missingApi(kind, s.api);
      if (lack.length) why.push(u + ' lacks ' + lack.join(','));
      if (s.pending) why.push(u + ' scheduler ' + JSON.stringify(s.pending));
      if (s.transitions) why.push(u + ' transitions ' + s.transitions);
      if (s.live.length) why.push(u + ' lease ' + s.live.join(','));
    }
    if (why.length) { stable = 0; last = mut; return { ok: false, detail: why.join('; ') }; }
    stable = mut === last ? stable + 1 : 0;
    last = mut;
    return stable >= M.settleStablePolls ? true : { ok: false, detail: 'mutations still changing (' + mut + ', stable ' + stable + ')' };
  }, { intervalMs: M.settlePollMs });
}

// frameSessions holds, per frame, its own CDP session (an out-of-process
// frame: the sandboxed topic frames run in their own renderer) or 'shared'
// when Playwright positively reports the frame as part of its parent's
// session (CB-05). Any other attachment failure is never cached: the sample
// retries against the refreshed frame set and a stable failure times out.
const frameSessions = new Map();
async function rendererSessions(tab, cdp, frames) {
  for (const f of [...frameSessions.keys()]) if (f.isDetached()) frameSessions.delete(f);
  const out = [{ s: cdp, f: null }], uncertain = [];
  for (const f of frames) {
    if (f === tab.mainFrame() || f.isDetached()) continue;
    if (!frameSessions.has(f)) {
      try { frameSessions.set(f, await tab.context().newCDPSession(f)); } catch (e) {
        const o = attachOutcome(e, f.isDetached());
        if (o === 'shared') frameSessions.set(f, 'shared');
        else if (o === 'retry') uncertain.push(f.url().slice(0, 48) + ': ' + String(e.message || e).slice(0, 80));
        continue;
      }
    }
    const s = frameSessions.get(f);
    if (s !== 'shared') out.push({ s, f });
  }
  return { sessions: out, uncertain };
}

// rendererCounters asks the renderer of every frame in frames for its DOM
// counters after a full GC (3761) and sums them once per renderer isolate.
// The main page sample is required (its failure throws). An attachment that
// is uncertain, or a frame session that fails mid-sample, drops that
// session and answers { ok: false } so the caller retries against a fresh
// frame set; a live frame that keeps failing times the sample out.
async function rendererCounters(tab, cdp, frames, withFrames) {
  const { sessions, uncertain } = await rendererSessions(tab, cdp, frames);
  if (uncertain.length) return { ok: false, detail: 'renderer attachment uncertain: ' + uncertain.join('; ') };
  const samples = [], frameCounts = new Map();
  for (const { s, f } of sessions) {
    try {
      await s.send('HeapProfiler.collectGarbage');
      const d = await s.send('Memory.getDOMCounters');
      const iso = await s.send('Runtime.getIsolateId');
      samples.push({ isolate: iso && iso.id, nodes: d.nodes, documents: d.documents, jsEventListeners: d.jsEventListeners });
      // Memory.getDOMCounters omits Blink's Frames counter. Read it on
      // the same post-GC target, once per isolate like sumByIsolate.
      if (withFrames && !frameCounts.has(iso.id)) {
        await s.send('Performance.enable');
        try {
          const { metrics } = await s.send('Performance.getMetrics');
          frameCounts.set(iso.id, metrics.find(m => m.name === 'Frames')?.value);
        } finally { await s.send('Performance.disable'); }
      }
    } catch (e) {
      if (!f) throw new Error('main renderer DOM counters unavailable: ' + (e.message || e));
      frameSessions.delete(f);
      s.detach().catch(() => { /* the target is already gone */ });
      return { ok: false, detail: f.url().slice(0, 48) + (f.isDetached() ? ' detached mid-sample' : ' failed: ' + String(e.message || e).slice(0, 80)) };
    }
  }
  const sum = sumByIsolate(samples);
  if (withFrames) {
    sum.frames = 0;
    for (const count of frameCounts.values()) {
      assert.ok(Number.isSafeInteger(count) && count > 0, 'missing or invalid Performance Frames counter: ' + count);
      sum.frames += count;
    }
  }
  if (!(sum.nodes > 0 && sum.documents > 0)) return { ok: false, detail: 'empty renderer counters ' + JSON.stringify(sum) };
  return { ok: true, sum };
}

// measure counts every connected node of every frame and (unless light) the
// renderers' node counts after a full GC (3761). Light samples during
// traversal only track the connected peak and the caches; they carry no
// renderer counters and so no unexplained count.
async function measure(tab, cdp, light, { withFrames = false } = {}) {
  // One frame set is counted twice over: every live document answers with
  // its connected nodes and every renderer holding one of those frames with
  // its counters (shared frames only when positively identified). A frame
  // that detached during either count leaves the set and the whole sample
  // retries; the shell, the session frame and every topic frame answer
  // with their required APIs (CB-05).
  let docs = null, dom = null;
  await waitUntil('every live document and renderer counts', async () => {
    const frames = tab.frames().filter(f => !f.isDetached());
    const got = [];
    for (const f of frames) {
      let d;
      try {
        d = await f.evaluate(pageCount);
        d.kind = await frameKind(tab, f, d.url);
      } catch (e) {
        if (f.isDetached()) return { ok: false, detail: 'frame detached mid-count; retrying with a fresh frame set' };
        return { ok: false, detail: f.url().slice(0, 48) + ' unscriptable: ' + String(e.message || e).slice(0, 80) };
      }
      got.push(d);
    }
    const why = ['shell', 'session'].filter(c => !got.some(d => d.kind === c)).map(c => 'no ' + c + ' document');
    for (const d of got) { const lack = missingApi(d.kind, d.api); if (lack.length) why.push(d.url.slice(0, 40) + ' (' + d.kind + ') lacks ' + lack.join(',')); }
    if (why.length) return { ok: false, detail: why.join('; ') };
    let counters = null;
    if (!light) {
      const r = await rendererCounters(tab, cdp, frames, withFrames);
      if (!r.ok) return r;
      counters = r.sum;
    }
    if (frames.some(f => f.isDetached())) return { ok: false, detail: 'frame detached mid-sample; retrying with a fresh frame set' };
    docs = got; dom = counters;
    return true;
  });
  const connected = docs.reduce((s, d) => s + d.nodes, 0);
  const ledgers = docs.filter(d => d.ledger);
  const detachedLedger = ledgers.reduce((s, d) => s + d.ledger.detachedNodes.total, 0);
  const transitions = ledgers.reduce((s, d) => s + d.ledger.detachedNodes.transitions, 0);
  const templates = ledgers.reduce((s, d) => s + d.ledger.detachedNodes.templates, 0);
  const sum = (k, s) => ledgers.reduce((t, d) => t + ((d.ledger.cachedBytes[k] && (s ? d.ledger.cachedBytes[k][s] : d.ledger.cachedBytes[k])) || 0), 0);
  return {
    connected, frames: docs.length, docFrames: docs.filter(d => d.url.startsWith('srcdoc') || d.url === '' || d.url.startsWith('blank')).length,
    sandboxedDocs: docs.filter(d => d.kind === 'doc' && d.nodes > 0 && d.lease).length,
    topicDocs: docs.filter(d => d.kind === 'doc').length,
    manual: docs.filter(d => d.kind === 'session').map(d => d.manual)[0] || null,
    perDoc: docs.map(d => ({ url: d.url.slice(0, 48), nodes: d.nodes })).filter(d => d.nodes > 200),
    renderer: dom ? dom.nodes : null, documents: dom ? dom.documents : null, listeners: dom ? dom.jsEventListeners : null,
    rendererTargets: dom ? dom.targets : null, renderers: dom ? dom.renderers : null,
    ...(withFrames ? { rendererFrames: dom.frames } : {}),
    unexplained: dom ? dom.nodes - connected - detachedLedger : null,
    detachedLedger, transitions, templates,
    boardBytes: sum('board'), boardEntries: sum('entries', 'board'), whiteboardBytes: sum('whiteboard'),
    conversationBytes: sum('conversation'), conversationEntries: sum('entries', 'conversation'),
    nonDroppable: sum('nonDroppable'), cacheEntries: sum('entries', 'total'),
    leases: ledgers.map(d => d.lease).filter(Boolean),
    leaseDocs: docs.filter(d => d.lease).map(d => ({ url: d.url.slice(0, 40), lease: d.lease })),
    leakHeld: docs.reduce((s, d) => s + d.leakHeld, 0),
  };
}

// cosmetic sums the activity-lease rAF/timer counts of the cosmetic and
// scheduler owners across documents (minus exempt owners).
function cosmetic(leaseDocs, exempt) {
  const out = { raf: 0, timers: 0, activeLeases: 0, owners: {} };
  const cos = new RegExp(COSMETIC_OWNERS), ex = exempt ? new RegExp(exempt) : null;
  for (const d of leaseDocs) {
    const owners = (d.lease && d.lease.owners) || {};
    for (const [name, o] of Object.entries(owners)) {
      if (!cos.test(name) || (ex && ex.test(name))) continue;
      out.raf += o.raf; out.timers += o.timers; out.activeLeases += o.activeLeases;
      out.owners[name] = (out.owners[name] || 0) + o.raf + o.timers;
    }
  }
  return out;
}

// diagProbe (diagnostics only) records who sets data-loading while the
// loading watch is on: the call sites behind a loading state.
const diagProbe = () => {
  const cmp = window.__cmp;
  if (!cmp) return;
  cmp.loadingBy = {};
  const set = Element.prototype.setAttribute;
  Element.prototype.setAttribute = function (name, value) {
    if (cmp.watchLoading && name === 'data-loading') {
      const st = String(new Error().stack || '').split('\n').slice(2, 6).map(s => s.trim().replace(/^at /, '').replace(/\(?https?:\/\/[^/]+\/[^ )]*\//g, '').replace(/\)$/, '')).join(' < ');
      const k = String(this.className || this.nodeName) + ' :: ' + st;
      cmp.loadingBy[k] = (cmp.loadingBy[k] || 0) + 1;
    }
    return set.call(this, name, value);
  };
};

// detachedRoots (diagnostics only) groups the JS-retained detached nodes of
// one document by their detached root after a GC: Runtime.queryObjects finds
// every node wrapper, each wrapped detached node names its root, and each
// root counts its subtree once.
function detachedRootsFn() {
  const roots = new Map();
  for (const n of this) {
    // queryObjects also returns the prototypes (Element.prototype, ...),
    // whose accessors throw.
    let connected;
    try { connected = n.isConnected; } catch (e) { continue; }
    if (connected) continue;
    let r = n;
    while (r.parentNode) r = r.parentNode;
    roots.set(r, (roots.get(r) || 0) + 1);
  }
  const desc = r => {
    if (r.nodeType === 9) return r === document ? 'document' : 'other document';
    if (r.nodeType === 11) return (r.host ? 'shadow root' : 'fragment') + (r.ownerDocument !== document ? ' (inert doc)' : '') + ' > ' + [...r.childNodes].slice(0, 2).map(c => c.nodeType === 1 ? c.tagName.toLowerCase() + (typeof c.className === 'string' && c.className ? '.' + c.className.trim().split(/\s+/).slice(0, 2).join('.') : '') : '#' + c.nodeType).join(',');
    if (r.nodeType !== 1) return '#' + r.nodeType + (r.ownerDocument !== document ? ' (inert doc)' : '');
    return r.tagName.toLowerCase() + (r.id ? '#' + r.id.slice(0, 24) : '') + (typeof r.className === 'string' && r.className ? '.' + r.className.trim().split(/\s+/).slice(0, 3).join('.') : '') + (r.ownerDocument !== document ? ' (inert doc)' : '');
  };
  const size = r => { let k = 1; const w = (r.ownerDocument || r).createTreeWalker(r, 0xFFFFFFFF); while (w.nextNode()) k++; return k; };
  const groups = {};
  let total = 0;
  for (const [r, wrapped] of roots) {
    if (r.nodeType === 9) continue;
    const k = desc(r), s = size(r);
    const g = groups[k] = groups[k] || { roots: 0, nodes: 0, wrapped: 0 };
    g.roots++; g.nodes += s; g.wrapped += wrapped; total += s;
  }
  return { total, roots: [...roots.keys()].filter(r => r.nodeType !== 9).length, groups: Object.fromEntries(Object.entries(groups).sort((a, b) => b[1].nodes - a[1].nodes).slice(0, 20)) };
}

async function trace(cdp, run) {
  const events = [];
  const onData = d => { for (const e of d.value) events.push(e); };
  cdp.on('Tracing.dataCollected', onData);
  // WS_COMPOSITE_INVALIDATIONS=1 (diagnostics only: it slows layout) also
  // records which writes dirtied each forced layout.
  const cats = ['devtools.timeline', 'disabled-by-default-devtools.timeline', 'disabled-by-default-devtools.timeline.stack'];
  if (process.env.WS_COMPOSITE_INVALIDATIONS === '1') cats.push('disabled-by-default-devtools.timeline.invalidationTracking');
  await cdp.send('Tracing.start', { categories: cats.join(','), transferMode: 'ReportEvents' });
  await run();
  // A renderer timeline marker proves the window recorded the page's
  // timeline: an empty or category-less trace never reads as idle (CB-05).
  await cdp.send('Runtime.evaluate', { expression: 'console.timeStamp("' + TRACE_MARK + '")' });
  const done = new Promise(r => cdp.once('Tracing.tracingComplete', r));
  await cdp.send('Tracing.end');
  await done;
  cdp.off('Tracing.dataCollected', onData);
  const marked = events.some(e => e.name === 'TimeStamp' && e.args && e.args.data && e.args.data.message === TRACE_MARK);
  if (!marked) throw new Error('trace window recorded no renderer timeline (' + events.length + ' events, marker missing)');
  return events;
}
const TRACE_MARK = 'cmp-trace-mark';

function spans(events) {
  const out = [], open = new Map();
  for (const e of events) {
    if (e.ph === 'X') out.push([e.ts, e.ts + (e.dur || 0), e]);
    else if (e.ph === 'B') { if (!open.has(e.name)) open.set(e.name, []); open.get(e.name).push(e); }
    else if (e.ph === 'E') { const s = open.get(e.name); const b = s && s.pop(); if (b) out.push([b.ts, e.ts, b]); }
  }
  return out;
}

const frameOfStack = f => (f.functionName || '(anon)') + '@' + String(f.url || '').split('/').pop().slice(0, 40) + ':' + f.lineNumber;

// analyze classifies a trace window: script-forced Layouts in any document
// (with the scheduler's own read pass told apart), Layout durations, and the
// rAF / timer callbacks that ran.
function analyze(events) {
  const threads = new Map();
  for (const e of events) { const k = e.pid + ':' + e.tid; if (!threads.has(k)) threads.set(k, []); threads.get(k).push(e); }
  const out = { forced: [], scheduler: [], layouts: 0, layoutMs: 0, maxLayoutMs: 0, raf: 0, timers: 0, maxRafMs: 0, rafMs: 0, callbacks: {} };
  for (const [key, evs] of threads) {
    evs.sort((x, y) => x.ts - y.ts);
    const all = spans(evs);
    const js = all.filter(s => JS.has(s[2].name));
    // Invalidations that dirtied layout or style, with the script that did
    // it: the writes a forced layout paid for (diagnostics).
    const inv = evs.filter(e => e.name === 'LayoutInvalidationTracking' || e.name === 'StyleRecalcInvalidationTracking' || e.name === 'StyleInvalidatorInvalidationTracking');
    const layoutEnds = all.filter(s => s[2].name === 'Layout').map(s => s[1]).sort((x, y) => x - y);
    const writersBefore = t0 => {
      let prev = -Infinity;
      for (const e of layoutEnds) { if (e <= t0) prev = e; else break; }
      const out = new Map();
      for (const e of inv) {
        if (e.ts <= prev || e.ts > t0) continue;
        const d = (e.args && e.args.data) || {};
        const st0 = (d.stackTrace && d.stackTrace[0]) || null;
        // A native write (no stack) is named by the node it dirtied.
        const k = (d.reason || e.name.replace('InvalidationTracking', '')) + ' ' + (st0 ? frameOfStack(st0) : '(no stack) ' + String(d.nodeName || '').slice(0, 60));
        if (!out.has(k)) out.set(k, { k, fr: st0 });
      }
      return [...out.values()];
    };
    for (const s of all) {
      const name = s[2].name;
      if (name === 'FireAnimationFrame' || name === 'TimerFire') {
        const ms = (s[1] - s[0]) / 1000;
        // The callee is the FunctionCall nested in it.
        const call = all.find(c => c[2].name === 'FunctionCall' && c[0] >= s[0] && c[1] <= s[1]);
        const d = call && call[2].args && call[2].args.data;
        const who = d ? (d.functionName || '(anon)') + '@' + String(d.url || '').split('/').pop().slice(0, 40) + ':' + d.lineNumber : '(native)';
        if (name === 'FireAnimationFrame') { out.raf++; out.rafMs += ms; out.maxRafMs = Math.max(out.maxRafMs, ms); } else out.timers++;
        out.callbacks[name + ' ' + who] = (out.callbacks[name + ' ' + who] || 0) + 1;
        if (d) (out.callbackFrames = out.callbackFrames || {})[name + ' ' + who] = { url: d.url, lineNumber: d.lineNumber };
        // Who asked for the frame (diagnostics): the RequestAnimationFrame
        // event with the same id in this thread, when it fell in the window.
        if (name === 'FireAnimationFrame') {
          const id = s[2].args && s[2].args.data && s[2].args.data.id;
          const req = evs.find(e => e.name === 'RequestAnimationFrame' && e.ts <= s[0] && e.args && e.args.data && e.args.data.id === id);
          const rst = req && req.args.data.stackTrace;
          const by = rst && rst.length ? rst.slice(0, 4).map(frameOfStack).join(' < ') : (req ? '(requested natively)' : '(requested before the window)');
          const rq = out.rafRequesters = out.rafRequesters || {};
          rq[who + ' <= ' + by] = (rq[who + ' <= ' + by] || 0) + 1;
          (out.rafFires = out.rafFires || []).push({ fr: d ? { url: d.url, lineNumber: d.lineNumber, functionName: d.functionName } : null, req: rst || [] });
        }
        continue;
      }
      if (name !== 'Layout') continue;
      const ms = (s[1] - s[0]) / 1000;
      out.layouts++; out.layoutMs += ms; out.maxLayoutMs = Math.max(out.maxLayoutMs, ms);
      const st = (s[2].args && s[2].args.beginData && s[2].args.beginData.stackTrace) || [];
      if (!st.length && !js.some(j => j[0] <= s[0] && j[1] >= s[1])) continue;
      const where = st.slice(0, 4).map(frameOfStack).join(' < ') || '(nested in script)';
      // Playwright's own evaluation (the harness's settle polls) is not the
      // page's script.
      if (st.some(f => /__playwright|pptr:|UtilityScript/.test(String(f.url) + ' ' + String(f.functionName)))) continue;
      // classify() tells the scheduler's read pass and the board/rail files
      // apart; task names the outermost script task holding the layout (one
      // scheduler flush).
      let task = null;
      for (const j of js) if (j[0] <= s[0] && j[1] >= s[1] && (!task || j[0] < task[0])) task = j;
      out.forced.push({ where, st, task: (task ? task[0] : s[0]) + '@' + key, writers: writersBefore(s[0]).slice(0, 10) });
    }
  }
  out.layoutMs = Math.round(out.layoutMs * 10) / 10; out.maxLayoutMs = Math.round(out.maxLayoutMs * 10) / 10;
  out.rafMs = Math.round(out.rafMs * 10) / 10; out.maxRafMs = Math.round(out.maxRafMs * 10) / 10;
  return out;
}

// scroller finds a scrolling element by selector inside the session frame and
// returns its viewport box (main-page coordinates) for wheel input.
async function scroller(frame, selector) {
  const h = await frame.waitForSelector(selector);
  const box = await h.boundingBox();
  assert.ok(box && box.width > 0 && box.height > 0, selector + ' has a box');
  return { selector, x: box.x + box.width / 2, y: box.y + Math.min(box.height / 2, 400) };
}

// wheelTo scrolls one scroller by wheel input to its end in one direction and
// reports the steps it took. Between steps two frames pass (input, then the
// scheduler's read/write flush).
// It never wheels past an edge: a wheel at the edge is the gallery's
// pull-to-page gesture (a navigation, not a scroll), so the last step is the
// remaining distance and an edge is final only after the documents settle
// (lazy history may grow there).
async function room(frame, selector, dir) {
  return frame.evaluate(([s, dir]) => {
    const e = document.querySelector(s);
    if (!e) return 0;
    return Math.floor(dir < 0 ? e.scrollTop : e.scrollHeight - e.clientHeight - e.scrollTop);
  }, [selector, dir]);
}
// aimProbe finds, inside the scroller's visible box, a point whose hit target
// scrolls that scroller natively: inside it, with no nearer overflowing
// scroller and no widget that owns its wheel (frames, canvases, media,
// terminals, maximized sheets). It returns frame coordinates and what the
// centre hits, for diagnostics.
function aimProbe(selector) {
  const sc = document.querySelector(selector);
  if (!sc) return { point: null, centre: 'missing ' + selector };
  const r = sc.getBoundingClientRect();
  const top = Math.max(r.top, 0), bottom = Math.min(r.bottom, innerHeight);
  const left = Math.max(r.left, 0), right = Math.min(r.left + sc.clientWidth, innerWidth);
  const OWN = 'iframe, canvas, video, embed, object, .xterm, [data-max], .bc-body, [contenteditable]';
  const describe = el => el ? el.tagName.toLowerCase() + (el.id ? '#' + el.id : '') + (el.className && typeof el.className === 'string' ? '.' + el.className.trim().split(/\s+/).slice(0, 2).join('.') : '') : 'none';
  const ok = el => {
    if (!el || !sc.contains(el) || el.closest(OWN)) return false;
    for (let n = el; n && n !== sc; n = n.parentElement) {
      if (n.scrollHeight - n.clientHeight > 1 && /auto|scroll/.test(getComputedStyle(n).overflowY)) return false;
    }
    return true;
  };
  const xs = [0.5, 0.15, 0.85, 0.3, 0.7, 0.03, 0.97].map(f => left + (right - left) * f);
  const ys = [0.5, 0.3, 0.7, 0.15, 0.85].map(f => top + Math.min((bottom - top) * f, 400 + f * 100));
  for (const y of ys) for (const x of xs) {
    if (ok(document.elementFromPoint(x, y))) return { point: { x, y }, origin: { x: r.left, y: r.top } };
  }
  return { point: null, centre: describe(document.elementFromPoint((left + right) / 2, (top + bottom) / 2)) };
}

// aim moves the pointer to a point that scrolls sc natively (aimProbe),
// translated from frame to page coordinates through the scroller's box.
async function aim(tab, frame, sc) {
  const p = await frame.evaluate(aimProbe, sc.selector);
  if (p.point) {
    const box = await (await frame.$(sc.selector)).boundingBox();
    sc.x = box.x + (p.point.x - p.origin.x); sc.y = box.y + (p.point.y - p.origin.y);
    sc.fx = p.point.x; sc.fy = p.point.y;
  } else { sc.fx = null; sc.fy = null; }
  await tab.mouse.move(sc.x, sc.y);
  return p;
}

// gateProbe mirrors the inputs the gallery's boundary gate
// (cards-gallery-nav.js gateWheelInput, home branch) reads for a downward
// wheel at frame point (x, y), for the page-away diagnostic.
function gateProbe([selector, x, y]) {
  const d = el => el ? el.tagName.toLowerCase() + (el.id ? '#' + el.id : '') + (typeof el.className === 'string' && el.className ? '.' + el.className.trim().split(/\s+/).slice(0, 3).join('.') : '') : 'none';
  const sc = document.querySelector(selector), board = document.querySelector('#r-board');
  let home = null;
  for (let n = board; n && n !== document.body; n = n.parentNode) if (n.nodeType === 1 && /auto|scroll/.test(getComputedStyle(n).overflowY)) { home = n; break; }
  const t = document.elementFromPoint(x, y), panel = t && t.closest('section.topic[data-topic], .bcard[data-card]');
  const A = window.WsBoardAnchor, list = A && A.cards ? A.cards() : [], last = list.length ? list[list.length - 1] : null;
  const box = e => { if (!e) return null; const r = e.getBoundingClientRect(); return [Math.round(r.top), Math.round(r.bottom)]; };
  const hs = home || document.scrollingElement;
  return { target: d(t), panel: d(panel), home: d(home), homeIsScroller: hs === sc, homeRoom: hs ? Math.round(hs.scrollHeight - hs.clientHeight - hs.scrollTop) : null,
    cards: list.length, last: d(last), lastIsPanel: !!last && last === panel, lastAttrs: last ? [...last.attributes].map(a => a.name).filter(n => n.startsWith('data-wb')).join(',') : '',
    lastBox: box(last), colBox: box(hs), free: !!(A && A.free && A.free()), bounded: !!(A && A.bounded && A.bounded()) };
}

const wheelState = (frame, selector) => frame.evaluate(s => {
  const e = document.querySelector(s);
  return { top: e ? e.scrollTop : 0, height: e ? e.scrollHeight : 0, away: document.documentElement.hasAttribute('data-gal-away') };
}, selector);

async function gateInputs(frame, sc) {
  if (sc.fx == null) return null;
  try { return await frame.evaluate(gateProbe, [sc.selector, sc.fx, sc.fy]); } catch (e) { return String(e.message || e).slice(0, 200); }
}

// boardGateEdge mirrors the edge of cards-gallery-nav.js gateWheelInput
// (home branch) for a downward wheel: the last board card is not off-window,
// no closed-topics control still extends below the column, and the last
// card's bottom is inside the column. It answers that geometry, or null.
function boardGateEdge(selector) {
  const sc = document.querySelector(selector), A = window.WsBoardAnchor;
  const list = A && A.cards ? A.cards() : [], last = list.length ? list[list.length - 1] : null;
  if (!sc || !last || last.hasAttribute('data-wb-offwindow')) return null;
  const col = sc.getBoundingClientRect();
  const more = document.querySelector('#r-board button.closed-more[data-closed-next]:not([hidden]):not([data-state-filtered])');
  if (more && !more.hasAttribute('data-wb-offwindow') && more.getBoundingClientRect().bottom > col.bottom + 1) return null;
  const bottom = last.getBoundingClientRect().bottom;
  return bottom <= col.bottom + 1 ? { lastBottom: Math.round(bottom), colBottom: Math.round(col.bottom), top: Math.round(sc.scrollTop) } : null;
}

// wheelTo fails loudly when the wheel stops moving the scroller while it
// still has room (a widget or the gallery gate took the input) or when the
// gallery paged away from the Main Board: a traversal that silently stands
// still would pass every budget without measuring anything.
async function wheelTo(tab, frame, sc, dir, onStep) {
  await aim(tab, frame, sc);
  let steps = 0, stalls = 0;
  for (; steps < M.maxWheelSteps; steps++) {
    // A fractional scroll range leaves up to 1px the wheel cannot take:
    // that is the edge.
    let left = await room(frame, sc.selector, dir);
    if (left <= 1) {
      await settle(tab, frame, sc.selector + ' edge');
      left = await room(frame, sc.selector, dir);
      if (left <= 1) break;
    }
    const before = await wheelState(frame, sc.selector);
    if (before.away) throw new Error(`the gallery is away from the Main Board before wheel step ${steps} on ${sc.selector}`);
    const gateIn = steps === 0 || stalls ? await gateInputs(frame, sc) : null;
    await tab.mouse.wheel(0, dir * Math.min(M.wheelDeltaPx, left));
    await frame.evaluate(twoFrames);
    const after = await wheelState(frame, sc.selector);
    if (after.away) throw new Error(`wheel on ${sc.selector} paged the gallery away from the Main Board (step ${steps}, dir ${dir}, room ${left}, gate ${JSON.stringify(gateIn)})`);
    if (after.top === before.top && after.height === before.height) {
      // The Main Board's wheel end is the gallery gate's: once its last card
      // is fully in view, a downward wheel belongs to the gate (it pulls
      // toward the next page) even with trailing room left below the card.
      const edge = dir > 0 && sc.selector === '#bcol' ? await frame.evaluate(boardGateEdge, sc.selector) : null;
      if (edge) { report.gateEdges.push(Object.assign({ steps, left }, edge)); break; }
      if (++stalls > M.maxWheelStalls) {
        const p = await frame.evaluate(aimProbe, sc.selector);
        throw new Error(`wheel on ${sc.selector} stopped scrolling with ${left}px of room (step ${steps}, top ${after.top}, pointer ${Math.round(sc.x)},${Math.round(sc.y)}, aim ${JSON.stringify(p)}, gate ${JSON.stringify(await gateInputs(frame, sc))})`);
      }
      await settle(tab, frame, sc.selector + ' stalled wheel');
      await aim(tab, frame, sc);
    } else stalls = 0;
    // An onStep answering true ends the walk early (expandLongTopic).
    if (onStep && await onStep(steps) === true) return steps + 1;
  }
  // Out of steps with room left is an incomplete traversal, never an edge
  // (CB-07).
  if (steps >= M.maxWheelSteps) {
    const left = await room(frame, sc.selector, dir);
    if (left > 1) throw new Error(`wheel on ${sc.selector} ran out of ${M.maxWheelSteps} steps with ${left}px of room left (dir ${dir})`);
  }
  return steps;
}

// wheelBlind scrolls n steps without reading geometry, for trace windows:
// it runs no script in the page (aim before the trace), so every forced
// layout the trace sees is the product's.
async function wheelBlind(tab, frame, sc, dir, n, delta) {
  await tab.mouse.move(sc.x, sc.y);
  for (let i = 0; i < n; i++) { await tab.mouse.wheel(0, dir * (delta || M.wheelDeltaPx)); await frame.evaluate(twoFrames); }
}

// wheelBy scrolls px (negative: upward) in wheel steps of at most
// wheelDeltaPx.
async function wheelBy(tab, frame, sc, px) {
  await aim(tab, frame, sc);
  const dir = px < 0 ? -1 : 1;
  for (let left = Math.floor(Math.abs(px)); left > 0; left -= M.wheelDeltaPx) {
    await tab.mouse.wheel(0, dir * Math.min(M.wheelDeltaPx, left));
    await frame.evaluate(twoFrames);
  }
}

// residencyGaps reports, after settle, what eviction left visible (3776):
// placeholders (history spacers, conversation spacers) and dehydrated topic
// bodies (data-wb-virtual / data-wb-stub sections, which keep their retained
// height, dashboard-board-virtual.js) overlapping their scroller's viewport,
// and the manual-load controls mounted on each surface: the board's
// residency buttons and the conversation's older-history button (CB-09).
function residencyGaps() {
  const placeholders = [], unhydrated = [];
  const inView = (sc, n) => {
    const v = sc.getBoundingClientRect(), r = n.getBoundingClientRect();
    return r.height > 1 && r.bottom > v.top + 1 && r.top < v.bottom - 1 ? Math.round(r.top - v.top) + '+' + Math.round(r.height) : '';
  };
  for (const [sel, owner] of [['.wb-history-spacer', '#bcol'], ['[data-convo-spacer]', '#convo']]) {
    const sc = document.querySelector(owner);
    if (!sc) continue;
    document.querySelectorAll(sel).forEach(n => { const at = sc.contains(n) && inView(sc, n); if (at) placeholders.push(sel + ' ' + at); });
  }
  const bcol = document.querySelector('#bcol');
  if (bcol) {
    document.querySelectorAll('#r-board section.topic[data-wb-virtual], #r-board section.topic[data-wb-stub]').forEach(s => {
      const at = inView(bcol, s);
      if (at) unhydrated.push((s.id || s.getAttribute('data-key') || 'topic') + ' ' + at);
    });
  }
  const box = document.querySelector('.centries');
  const convoManual = box && box.previousElementSibling && box.previousElementSibling.matches('button.rp') ? 1 : 0;
  return { placeholders, unhydrated, manual: { board: document.querySelectorAll('#r-board .wb-residency-load').length, conversation: convoManual } };
}

// boardEntryIds lists the board's mounted history entry ids.
function boardEntryIds() {
  return [...new Set([...document.querySelectorAll('#r-board [data-entry]')].map(e => e.getAttribute('data-entry')))];
}

// cacheHook (CB-06) wraps the session frame's two droppable caches to tell
// the ledger's eviction drops (residency-ledger.js dropOldestFromCache, run
// by set and configure) apart from the product's own removals (hydration
// restoring an entry, a discard). createByteCache with an existing name and
// no options hands back the product's own cache object unchanged.
function cacheHook() {
  const L = window.wsResidencyLedger;
  if (!L || typeof L.createByteCache !== 'function') return 'no residency ledger';
  if (window.__cmpCache) return '';
  const names = { board: ['board', 'board-body-html'], conversation: ['conversation', 'conversation-entries'] };
  const api = {}, st = {};
  for (const [k, [surface, name]] of Object.entries(names)) {
    api[k] = L.createByteCache(surface, { name });
    st[k] = { drops: 0, removals: 0, sets: 0 };
  }
  // Only a real drop excuses the next automatic read for that topic. A
  // product delete on a cache hit and a different topic's drop do not.
  const boardKeys = new Set(api.board.keys());
  const sizes = () => Object.fromEntries(Object.keys(api).map(k => [k, api[k].size()]));
  const watch = (fn, own) => function () {
    const had = !!own && api[own].has(String(arguments[0]));
    if (own === 'board') boardKeys.add(String(arguments[0]));
    const before = sizes();
    const r = fn.apply(this, arguments);
    const after = sizes();
    for (const k of Object.keys(api)) {
      const expect = before[k] + (k === own && !had ? 1 : 0);
      if (after[k] < expect) {
        st[k].drops += expect - after[k];
        if (k === 'board') for (const key of boardKeys) {
          if (!api.board.has(key)) { boardKeys.delete(key); window.__cmp.dropped.add(key); }
        }
      }
    }
    if (own) st[own].sets++;
    return r;
  };
  for (const k of Object.keys(api)) {
    const a = api[k], del = a.delete;
    a.set = watch(a.set, k);
    a.delete = function (key) {
      const r = del.call(this, key);
      if (r) st[k].removals++;
      if (k === 'board') boardKeys.delete(String(key));
      return r;
    };
  }
  L.configure = watch(L.configure, '');
  window.__cmpCache = st;
  return '';
}
const cacheStats = frame => frame.evaluate(() => JSON.parse(JSON.stringify(window.__cmpCache || null)));

async function post(what) { const res = await fetch(control + '/' + what, { method: 'POST' }); assert.ok(res.ok, 'control ' + what); }

async function setHidden(tab, hidden) {
  for (const f of tab.frames()) {
    try { await f.evaluate(h => { if (window.__cmp) window.__cmp.hidden = h; }, hidden); } catch (e) { /* detached */ }
  }
  for (const f of tab.frames()) {
    try { await f.evaluate(() => document.dispatchEvent(new Event('visibilitychange'))); } catch (e) { /* detached */ }
  }
}

async function switchTo(tab, rid) {
  const row = tab.locator(`.rs[data-rid="${rid}"] .rl`);
  if (!(await row.isVisible()) && await tab.locator('#railbtn').isVisible()) await tab.locator('#railbtn').click();
  await waitUntil('rail row ' + rid + ' is visible', async () => {
    if (await row.isVisible()) return true;
    const d = await tab.evaluate(() => ({ rows: [...document.querySelectorAll('.rs[data-rid]')].map(e => e.getAttribute('data-rid') + (e.offsetParent ? '' : '(hidden)')), railbtn: !!document.querySelector('#railbtn'), vis: document.visibilityState }));
    return { ok: false, detail: JSON.stringify(d) };
  });
  await row.click();
  await tab.waitForFunction(rid => {
    const f = document.querySelector('.sframe.on');
    return f && f.contentWindow && f.contentWindow.location.pathname === '/s/' + rid && f.contentDocument.documentElement.getAttribute('data-rid') === rid;
  }, rid);
}

// The original switch warms A. Keep its document and column identities
// weak, even if a fallback navigation or a column replacement regresses.
function swapIdentity(init) {
  const cmp = window.__cmp, col = document.getElementById('bcol');
  if (init) {
    cmp.owners = new WeakSet([document, col]);
    cmp.outgoing = [];
  }
  return {
    rid: document.documentElement.dataset.rid, doc: cmp.doc,
    sameDocument: cmp.owners?.has(document), sameColumn: cmp.owners?.has(col),
    active: window.frameElement.matches('iframe.sframe.on') && new URLSearchParams(location.search).get('frame') === '1',
    sessions: parent.document.querySelectorAll('iframe.sframe').length, cacheLimit: parent.WsShell.cacheLimit,
    rail: window.wbRail?.host === col && window.wbRail.sessionID,
  };
}

// Only live bodies leaving A or B count here. The board renderer also
// keeps inert canonical copies, so a class census alone is ambiguous.
// Do not dereference until measure() has collected every renderer.
function markOutgoing([selector, inject]) {
  const cmp = window.__cmp;
  const mark = (kind, query) => {
    for (const node of document.querySelectorAll(query)) {
      cmp.outgoing.push({ kind, rid: document.documentElement.dataset.rid, ref: new WeakRef(node) });
    }
  };
  mark('frame', 'iframe.doc-frame');
  mark('body', '#r-board .topic-stream, #r-board .history-live, .doc-body, .centries > [data-entry]');
  if (inject) {
    // One real host held solely by an observer callback is enough to
    // regress, even if Chromium discards the iframe's child document.
    const old = document.querySelector(selector);
    const observer = new ResizeObserver(() => { cmp.retainedConnected = old.isConnected; });
    observer.observe(old);
    cmp.leak.push(observer);
  }
}

function outgoingCounts() {
  const counts = { trackedFrames: 0, trackedBodies: 0, detachedFrames: 0, detachedBodies: 0, stillConnected: 0, bySession: {} };
  for (const { kind, rid, ref } of window.__cmp.outgoing) {
    if (kind === 'frame') counts.trackedFrames++;
    else counts.trackedBodies++;
    const node = ref.deref();
    if (!node) continue;
    counts.bySession[rid] = (counts.bySession[rid] || 0) + 1;
    if (node.isConnected) counts.stillConnected++;
    else if (kind === 'frame') counts.detachedFrames++;
    else counts.detachedBodies++;
  }
  return counts;
}

function activeResidency(selector) {
  const keys = (query, attr) => [...document.querySelectorAll(query)].map(n => n.getAttribute(attr)).sort();
  const mounted = [...document.querySelectorAll(selector)];
  return {
    topics: keys('#r-board section.topic[data-topic]:not([data-wb-virtual]):not([data-wb-stub])', 'data-topic'),
    board: keys('#r-board [data-entry]', 'data-entry'),
    conversation: keys('.centries > [data-entry]', 'data-entry'),
    hosts: mounted.map(n => [n.dataset.topic, n.dataset.docKey]).sort(),
    sandboxed: mounted.every(n => n.sandbox.contains('allow-scripts') && !n.sandbox.contains('allow-same-origin')),
    docked: window.WsCards.list('panel').filter(c => c.pinned && window.WsCards.isDocked(c.el)).length,
  };
}

function stickyOffsets() {
  const col = document.getElementById('bcol'), css = getComputedStyle(col);
  const head = [...col.querySelectorAll('#r-board section.topic > .tophead')].find(h =>
    !h.closest('[data-wb-offwindow]') && h.offsetHeight && getComputedStyle(h).visibility === 'visible');
  return {
    topic: head?.parentElement.dataset.topic,
    inset: parseFloat(css.getPropertyValue('--wb-rail-inset')) || 0,
    top: head && parseFloat(head.style.getPropertyValue('--wb-rail-top')),
    sticky: head && getComputedStyle(head).position === 'sticky',
    height: col.clientHeight - parseFloat(css.paddingTop) - parseFloat(css.paddingBottom),
  };
}

// The class change exercises the host MutationObserver. Changing only
// CSS rules then resizes the observed content box without another host
// mutation. Neither step manually refreshes the rail or wraps observers.
async function exerciseRail(tab, frame, label) {
  const before = await frame.evaluate(stickyOffsets);
  const offsets = { before };
  try {
    await frame.evaluate(inset => {
      const style = document.createElement('style');
      style.id = 'cmp-rail';
      style.textContent = '#bcol.cmp-rail { --wb-rail-inset: ' + inset + 'px !important }';
      document.head.appendChild(style);
      document.getElementById('bcol').classList.add('cmp-rail');
    }, before.inset + 3);
    await settle(tab, frame, label + ' rail mutation');
    offsets.mutation = await frame.evaluate(stickyOffsets);
    await frame.evaluate(inset => {
      const rule = document.getElementById('cmp-rail').sheet.cssRules[0];
      rule.style.setProperty('--wb-rail-inset', inset + 'px', 'important');
      rule.style.setProperty('padding-bottom', '7px', 'important');
    }, before.inset + 6);
    await settle(tab, frame, label + ' rail resize');
    offsets.resize = await frame.evaluate(stickyOffsets);
  } finally {
    await frame.evaluate(() => {
      document.getElementById('bcol').classList.remove('cmp-rail');
      document.getElementById('cmp-rail')?.remove();
    });
  }
  await settle(tab, frame, label + ' rail restored');
  offsets.restored = await frame.evaluate(stickyOffsets);
  return offsets;
}

async function measureRevisits(tab, frame, cdp, name, drainHistory) {
  const samples = report.profiles[name].revisits = [];
  const identify = async (label, rid, init = false) => {
    const state = await frame.evaluate(swapIdentity, init);
    check(name, label + ' same active session document and #bcol',
      state.rid === rid && state.rail === rid && state.sameDocument && state.sameColumn &&
      state.active && state.sessions === 1 && state.cacheLimit === 1,
      state, rid + ' in the original frame=1');
    return state;
  };
  const visit = async (label, rid, inject = false) => {
    await frame.evaluate(markOutgoing, [TOPIC_HOST, inject]);
    await switchTo(tab, rid);
    await settle(tab, frame, label);
    await drainHistory(label);
    return identify(label, rid);
  };
  // Start from the original A after traversal and the initial switch, keep its
  // pre-baseline rail exercise and checks, then warm up with one B -> A
  // roundtrip before recording the warm A baseline and three measured returns.
  for (let i = -1; i <= 3; i++) {
    const label = i < 0 ? 'pre-baseline A' : i ? 'revisit ' + i : 'warm A';
    const row = { cycle: i };
    if (i < 0) {
      report.profiles[name].revisitWarmup = row;
      row.identity = await identify(label, 'livesession', true);
    } else {
      samples.push(row);
      row.peer = await visit(i ? label + ' B' : 'warmup B', 'livepeer', i === 1 && INJECT === 'swap-retained-frame');
      row.identity = await visit(i ? label + ' A' : label, 'livesession');
    }
    row.rail = await exerciseRail(tab, frame, label);
    const { before, mutation, resize, restored } = row.rail;
    check(name, label + ' sticky offsets follow mutation, resize and restoration',
      Object.values(row.rail).every(r => r.sticky && r.top === r.inset) &&
      mutation.inset === before.inset + 3 && resize.inset === before.inset + 6 && resize.height !== mutation.height &&
      restored.inset === before.inset && restored.height === before.height, row.rail, 'sticky top = host inset at each step');

    await drainHistory(label);
    await settle(tab, frame, label + ' sample');
    const active = row.active = await frame.evaluate(activeResidency, TOPIC_HOST);
    active.anchor = await frame.evaluate(topAnchor);
    const m = await measure(tab, cdp, false, { withFrames: true });
    row.outgoing = await frame.evaluate(outgoingCounts);
    Object.assign(row, {
      nodes: m.renderer, documents: m.documents, frames: m.rendererFrames, liveFrames: m.frames,
      connected: m.connected, docFrames: m.docFrames, topicDocs: m.topicDocs, sandboxedDocs: m.sandboxedDocs,
      rendererTargets: m.rendererTargets, renderers: m.renderers, transitions: m.transitions,
      detachedLedger: m.detachedLedger, unexplained: m.unexplained, leakHeld: m.leakHeld,
    });
    check(name, label + ' active A with mounted sandboxed panel',
      active.topics.length && active.board.length && active.conversation.length && active.docked && active.sandboxed &&
      active.hosts.some(([topic, key]) => topic?.startsWith('livesession topic ') && key) &&
      active.hosts.length === m.sandboxedDocs && m.sandboxedDocs === m.topicDocs && m.topicDocs <= C.docFrames,
      { hosts: active.hosts, docked: active.docked, sandboxed: m.sandboxedDocs }, 'mounted A panel within doc frame cap');
    check(name, label + ' doc frames', m.docFrames <= C.docFrames, m.docFrames, C.docFrames);
    check(name, label + ' connected DOM under ceiling', m.connected <= C.connectedPeak, m.connected, C.connectedPeak);
    check(name, label + ' settled transitions', m.transitions === 0, m.transitions, 0);
    check(name, label + ' detached body DOM', m.detachedLedger === 0 && row.outgoing.detachedBodies === 0,
      { ledger: m.detachedLedger, bodies: row.outgoing.detachedBodies }, 0);
    check(name, label + ' retained outgoing doc frames', row.outgoing.detachedFrames === 0, row.outgoing.detachedFrames, 0);
    check(name, label + ' outgoing bodies and frames disconnected', row.outgoing.stillConnected === 0, row.outgoing.stillConnected, 0);
    check(name, label + ' unexplained nodes', Number.isSafeInteger(m.unexplained) && m.unexplained <= C.unexplainedNodes,
      m.unexplained, C.unexplainedNodes);
    if (i < 0) continue;
    const prev = i ? samples[i - 1] : report.profiles[name].revisitWarmup;
    check(name, label + ' outgoing frame and body coverage',
      row.outgoing.trackedFrames > prev.outgoing.trackedFrames && row.outgoing.trackedBodies > prev.outgoing.trackedBodies &&
      row.outgoing.trackedFrames >= i + 1 && row.outgoing.trackedBodies >= i + 1,
      row.outgoing, 'at least one frame and body per cycle');
    if (!i) continue;
    const first = samples[0];
    row.growth = row.unexplained - samples[i - 1].unexplained;
    row.ratio = row.nodes / first.nodes;
    const changed = Object.keys(active).filter(k => !isDeepStrictEqual(active[k], first.active[k]));
    if (row.liveFrames !== first.liveFrames) changed.push('liveFrames');
    if (row.docFrames !== first.docFrames) changed.push('docFrames');
    check(name, label + ' same active A residency', !changed.length, changed, []);
    check(name, label + ' Documents', row.documents <= first.documents, row.documents, first.documents);
    check(name, label + ' Frames', row.frames <= first.frames, row.frames, first.frames);
    check(name, label + ' Nodes vs warm A', row.ratio < 2, row.ratio, '<2');
    check(name, label + ' adjacent unexplained growth', row.growth <= C.unexplainedGrowth, row.growth, C.unexplainedGrowth);
  }
}

// topAnchor names the first topic whose box crosses the board's top edge.
function topAnchor() {
  const sc = document.querySelector('#bcol');
  if (!sc) return '';
  const top = sc.getBoundingClientRect().top;
  for (const s of document.querySelectorAll('#r-board section.topic')) { const r = s.getBoundingClientRect(); if (r.bottom > top + 1) return s.id || s.getAttribute('data-key') || ''; }
  return '';
}

// boardGeometry records the board scroller and each topic's box, residency
// state and mounted history (report diagnostics for the reading anchor).
function boardGeometry() {
  const sc = document.querySelector('#bcol');
  if (!sc) return null;
  const top = sc.getBoundingClientRect().top;
  let stored = null;
  try { stored = JSON.parse(window.sessionStorage.getItem('ws.dashboard.board-anchor.v1') || 'null'); } catch (e) { stored = String(e); }
  return {
    stored,
    scrollTop: Math.round(sc.scrollTop), scrollHeight: sc.scrollHeight, clientHeight: sc.clientHeight,
    topics: [...document.querySelectorAll('#r-board section.topic')].map(s => {
      const r = s.getBoundingClientRect(), live = s.querySelector('.history-live');
      return { topic: (s.getAttribute('data-topic') || '').slice(-8), top: Math.round(r.top - top), h: Math.round(r.height), virtual: s.hasAttribute('data-wb-virtual'), stub: s.hasAttribute('data-wb-stub'), rows: live ? live.querySelectorAll(':scope > .timeline-row').length : -1, spacers: s.querySelectorAll('.wb-history-spacer').length, gaps: [...s.querySelectorAll('.history-gap')].map(g => (g.hasAttribute('data-lazy') ? 'L' : '') + g.getAttribute('data-count')).join(',') };
    }),
  };
}

async function expandHistory(frame) {
  // Unfold collapsed runs and load lazy history gaps that are mounted.
  return frame.evaluate(() => {
    let n = 0;
    document.querySelectorAll('#r-board .history-gap button[data-load="up"], #r-board .wb-history > .mhead button.wb-fall').forEach(b => {
      // Keep already-open runs open during warmup: clicking .wb-fall unconditionally
      // toggles them closed. Only click when a collapsed .wb-lfold is present.
      if (b.matches('button.wb-fall')) {
        const history = b.closest('.wb-history');
        if (!history || !history.querySelector('.history-live details.wb-lfold:not([open])')) return;
      }
      b.click(); n++;
    });
    return n;
  });
}

// One history past the whiteboard rolling cap (fixture longTopicHistory, a
// run of replies, which never fold into one row): explicit load-older pages
// on topic 01 mount more rows than whiteboardRows, so rolling eviction fills
// the non-droppable row cache (stream.js rowHTML) the gate checks exercised.
// Topic 01 is old history and starts virtual off the initial board window;
// setting scrollTop does not hydrate it, so the driver wheels #bcol (the
// product's hydration path) until its lazy gap is mounted and idle, clicks
// load-older until the mounted rows pass the cap, waits for the eviction,
// then wheels back to the board's start, where the traversal's first leg
// begins.
async function expandLongTopic(tab, frame, bcol) {
  const TOPIC = '#r-board section.topic[data-topic$=" topic 01"]';
  const GAP = TOPIC + ' .history-gap[data-lazy]';
  const ready = () => frame.evaluate(sel => { const g = document.querySelector(sel); return !!g && !g.hasAttribute('data-loading'); }, GAP);
  let n = 0;
  const look = async () => { if (++n % 4 === 0) await expandHistory(frame); return ready(); };
  if (!(await ready())) await wheelTo(tab, frame, bcol, 1, look);
  if (!(await ready())) await wheelTo(tab, frame, bcol, -1, look);
  await waitUntil('topic 01 first page settles', () => frame.evaluate(([topic, sel]) => {
    const s = document.querySelector(topic), g = document.querySelector(sel);
    if (g && !g.hasAttribute('data-loading')) return true;
    return { ok: false, detail: JSON.stringify({ section: !!s, virtual: !!s && s.hasAttribute('data-wb-virtual'), stub: !!s && s.hasAttribute('data-wb-stub'), gap: !!g, loading: !!g && g.hasAttribute('data-loading'), gaps: s ? s.querySelectorAll('.history-gap').length : -1 }) };
  }, [TOPIC, GAP]));
  // Each click asks one page (stream-range.js RANGE_PAGE); the fixture's
  // history bounds the loop.
  for (let page = 0; ; page++) {
    const st = await frame.evaluate(([topic, sel]) => {
      const s = document.querySelector(topic), g = document.querySelector(sel), L = window.wsResidencyLedger;
      const live = s && s.querySelector('.history-live');
      const snap = L && L.snapshot ? L.snapshot() : null;
      return { rows: live ? live.querySelectorAll(':scope > .timeline-row').length : 0, cap: L && L.limits ? L.limits().whiteboardRows : 80, count: g ? +g.getAttribute('data-count') : 0, nd: snap && snap.cachedBytes ? snap.cachedBytes.nonDroppable : 0 };
    }, [TOPIC, GAP]);
    // Rolling eviction may already hold the mounted rows at the cap.
    if (st.rows > st.cap || st.nd > 0) break;
    assert.ok(st.count > 0 && page * 50 < B.fixture.longTopicHistory, `topic 01 has ${st.rows} rows of cap ${st.cap} with no lazy history left to load (fixture longTopicHistory)`);
    await frame.evaluate(sel => document.querySelector(sel).querySelector('button[data-load="up"]').click(), GAP);
    await waitUntil('topic 01 load-older page ' + page + ' lands', () => frame.evaluate(([sel, n]) => {
      const g = document.querySelector(sel);
      return !g || (!g.hasAttribute('data-loading') && +g.getAttribute('data-count') < n);
    }, [GAP, st.count]));
  }
  await waitUntil('topic 01 rolling eviction fills the non-droppable row cache', () => frame.evaluate(topic => {
    const L = window.wsResidencyLedger, snap = L && L.snapshot ? L.snapshot() : null;
    const nd = snap && snap.cachedBytes ? snap.cachedBytes.nonDroppable : -1;
    if (nd > 0) return true;
    const s = document.querySelector(topic), live = s && s.querySelector('.history-live');
    return { ok: false, detail: JSON.stringify({ nd, virtual: !!s && s.hasAttribute('data-wb-virtual'), live: !!live, rows: live ? live.querySelectorAll(':scope > .timeline-row').length : -1, allRows: s ? s.querySelectorAll('.timeline-row').length : -1, spacers: s ? s.querySelectorAll('.wb-history-spacer').length : -1, gaps: s ? [...s.querySelectorAll('.history-gap')].map(g => (g.hasAttribute('data-lazy') ? 'L' : '') + g.getAttribute('data-count')).join(',') : '' }) };
  }, TOPIC));
  await wheelTo(tab, frame, bcol, -1);
}

async function runProfile(browser, name) {
  const optedIn = name === 'optedIn';
  const R = report.profiles[name] = { cycles: [] };
  settleMode.exempt = optedIn ? COMPANION_OWNERS : '';
  frameSessions.clear();
  topicHosts.clear();
  const context = await browser.newContext({ viewport: B.fixture.viewport, reducedMotion: 'no-preference' });
  applyDefaultTimeouts(context);
  await context.addInitScript(probe, INJECT);
  // Requests per traversal cycle (diagnostics): what a re-traversal fetches.
  const requests = {};
  if (DIAG) {
    await context.addInitScript(diagProbe);
    context.on('request', r => {
      const u = new URL(r.url());
      if (/\.(m?js|css|png|svg|woff2?|vrm|glb|json)$/.test(u.pathname)) return;
      const k = r.method() + ' ' + u.pathname.replace(/[0-9a-f]{8,}/g, ':id');
      requests[k] = (requests[k] || 0) + 1;
    });
  }
  await context.addInitScript(on => {
    try {
      localStorage.setItem('ws.gallery.scenery.v1', on ? '1' : '0');
      if (!localStorage.getItem('cmp-seeded')) { localStorage.setItem('cmp-seeded', '1'); localStorage.removeItem('ws.dashboard.layout'); }
    } catch (_) { /* storage off */ }
  }, optedIn);
  // Lazy history answers (CB-01): every /s/<rid>/topic read (whole-topic
  // history and bounded range pages) must succeed, and the entry ids it
  // delivers are what the traversal must materialize and later revisit.
  const history = R.history = { responses: 0, errors: [], cancelled: 0, lazyIds: 0 };
  const lazyIds = new Set(), bodyReads = [];
  // Every topic read in flight with the frame and document token that
  // issued it, and the aborted ones with the teardown evidence taken when
  // they failed (abortVerdict): an abort is an unload cancellation only
  // when its issuing frame detached or its document was replaced; a
  // document still standing, even under another URL (a warm swap's
  // history.replaceState), or no document on record, makes it an error.
  const inflight = new Map(), aborted = [];
  let rangeURLs = [];
  const readRanges = async (frame, stop = false) => {
    const entries = await frame.evaluate(stop => {
      const entries = window.__cmp.ranges.splice(0);
      if (stop) window.__cmp.stopRanges();
      return entries;
    }, stop);
    // Compare the full multiset, including repeats, with Playwright events.
    // An uninstrumented request must never look like a clean traversal.
    assert.deepEqual(entries.map(e => e.url).sort(), rangeURLs.sort(), 'range probe covers every network request');
    rangeURLs = stop ? null : [];
    const requests = entries.map(({ page, previous, matched, admitted }) => {
      const verdict = rangeVerdict(previous, page);
      assert.ok(matched || verdict === 'redundant', 'missing issuing gap for ' + JSON.stringify(page));
      return { ...page, admitted, verdict };
    });
    return { requests, redundant: requests.filter(r => r.verdict === 'redundant') };
  };
  const docToken = f => f.evaluate(() => (window.__cmp && window.__cmp.doc) || '');
  const abortEvidence = async (origin, what) => {
    const ev = { detached: false, requestDoc: '', failureDoc: '', contextDestroyed: false };
    const f = origin && origin.f;
    if (f) {
      ev.detached = f.isDetached();
      ev.requestDoc = await origin.doc;
      if (!ev.detached) {
        try { ev.failureDoc = await docToken(f); } catch (e) {
          ev.detached = f.isDetached();
          ev.contextDestroyed = /Execution context was destroyed/.test(String((e && e.message) || e));
        }
      }
    }
    return { what, ev, verdict: abortVerdict(ev) };
  };
  const topicURL = r => { try { const u = new URL(r.url()); return /^\/s\/[^/]+\/topic$/.test(u.pathname) ? u : null; } catch (e) { return null; } };
  context.on('request', r => {
    const u = topicURL(r);
    if (!u) return;
    if (rangeURLs && u.pathname === '/s/livesession/topic' && (u.searchParams.has('before') || u.searchParams.has('after'))) rangeURLs.push(u.href);
    let f = null;
    try { f = r.frame(); } catch (e) { /* not a frame request */ }
    inflight.set(r, { f, doc: f ? docToken(f).catch(() => '') : Promise.resolve('') });
  });
  context.on('requestfinished', r => { inflight.delete(r); });
  context.on('response', r => {
    const u = topicURL(r);
    if (!u) return;
    history.responses++;
    if (r.status() >= 400) { if (history.errors.length < 20) history.errors.push(r.status() + ' ' + u.pathname + u.search.slice(0, 100)); return; }
    if (r.status() !== 200) return;
    bodyReads.push(r.json().then(j => {
      const html = (j && j.rows_html || '') + ((j && j.topics) || []).map(t => t.html || '').join('');
      for (const m of html.matchAll(/data-entry="([^"]+)"/g)) lazyIds.add(m[1]);
    }, () => { /* the frame navigated away before the body was read */ }));
  });
  context.on('requestfailed', r => {
    const origin = inflight.get(r);
    inflight.delete(r);
    const u = topicURL(r);
    if (!u) return;
    const why = (r.failure() && r.failure().errorText) || '';
    const what = why + ' ' + u.pathname + u.search.slice(0, 100);
    if (/ERR_ABORTED/.test(why)) { aborted.push(abortEvidence(origin, what)); return; }
    if (history.errors.length < 20) history.errors.push(what);
  });
  // drainHistory waits until no topic read is in flight and every answered
  // body is parsed, then classifies the aborted reads (CB-01).
  const drainHistory = async label => {
    await waitUntil(label + ': lazy history reads finish', () => inflight.size === 0 ? true
      : { ok: false, detail: inflight.size + ' topic reads in flight: ' + [...inflight.keys()].slice(0, 3).map(r => r.url().slice(-80)).join(', ') });
    await Promise.all(bodyReads.splice(0));
    for (const a of await Promise.all(aborted.splice(0))) {
      if (a.verdict === 'cancelled') history.cancelled++;
      else if (history.errors.length < 20) history.errors.push('aborted without document teardown: ' + a.what + ' ' + JSON.stringify(a.ev));
    }
  };
  const tab = await context.newPage();
  applyDefaultTimeouts(tab);
  const errors = [];
  tab.on('pageerror', e => errors.push(e.message));
  const cdp = await context.newCDPSession(tab);
  try {
    await tab.goto(base + '/s/livesession');
    let frame = await sessionFrame(tab);
    await frame.waitForSelector('#bcol');
    await frame.waitForSelector('#convo');
    const traversalDoc = await docToken(frame);
    await settle(tab, frame, name + ' boot');
    if (!report.identity.assets) report.identity.assets = await assets(tab, frame);
    if (optedIn) {
      await tab.evaluate(detail => document.dispatchEvent(new CustomEvent('ws-companion-config', { detail })), { enabled: true, director: 'rules', pack: vrmID, preset: '', stageScene: 'ocean' });
      await tab.waitForFunction(id => { const st = window.WsCompanion && window.WsCompanion.debugStage(); return st && st.renderer === 'vrm' && st.pack === id && st.vrm && st.vrm.loaded && st.vrm.framesRendered >= 3; }, vrmID);
      await frame.waitForFunction(() => !!(window.WsCards && window.WsCards.gallery && window.WsCards.gallery()));
      const dot = await frame.$('#bgal .gal-dot.empty');
      R.scenery = !!dot;
      if (dot) {
        await dot.evaluate(el => el.click());
        await tab.waitForFunction(() => window.WsSceneryManager && window.WsSceneryManager.getDiagnostics().active);
      }
      check(name, 'scenery portal mounts', R.scenery, R.scenery, true);
      // The scenery lives on the gallery's + page, which stands the board off
      // (inert); return to the Main Board for the board traversal.
      if (dot) {
        await frame.locator('#bgal .gal-dot.main').evaluate(el => el.click());
        await frame.waitForFunction(() => !document.documentElement.hasAttribute('data-gal-away') && !document.querySelector('#r-board').closest('[inert]'));
      }
    }
    // Docked panel, open asks, closed tracker drawer.
    const pin = frame.locator('#r-board .wb-entry.panel:not(.historical) div.entry-panel > .entry-panel-tools > .ppin').first();
    const pinState = await frame.evaluate(() => ({
      panels: document.querySelectorAll('#r-board .wb-entry.panel').length,
      live: document.querySelectorAll('#r-board .wb-entry.panel:not(.historical)').length,
      pins: document.querySelectorAll('#r-board .ppin').length,
      topics: document.querySelectorAll('#r-board [data-wb-offwindow]').length,
    }));
    assert.ok(pinState.pins > 0, 'served panel pin present: ' + JSON.stringify(pinState));
    await pin.click();
    await frame.waitForFunction(() => window.WsCards.list('panel').some(c => c.pinned && window.WsCards.isDocked(c.el)));
    // In the narrow layout the pin shows the docked page over the Main Board
    // (data-gal-away); the panel stays docked while the gallery returns to
    // the Main Board for the board traversal.
    R.pinPagedAway = await frame.evaluate(() => document.documentElement.hasAttribute('data-gal-away'));
    if (R.pinPagedAway) {
      await frame.locator('#bgal .gal-dot.main').evaluate(el => el.click());
      await frame.waitForFunction(() => !document.documentElement.hasAttribute('data-gal-away') && !document.querySelector('#r-board').closest('[inert]'));
      await frame.waitForFunction(() => window.WsCards.list('panel').some(c => c.pinned && window.WsCards.isDocked(c.el)));
    }
    const asks = () => frame.evaluate(() => [...document.querySelectorAll('#r-board .wb-asks [id^="item-"]')].map(e => e.id).sort().join(','));
    const asksBefore = await asks();
    check(name, 'open asks rendered', asksBefore.length > 0, asksBefore.split(',').length, '>0');
    check(name, 'tracker drawer closed', !(await frame.$('#tkdrawer[open]')), !!(await frame.$('#tkdrawer[open]')), false);
    const bootIds = new Set(await frame.evaluate(boardEntryIds));
    // (CB-09) the manual-load counters are baselined before the initial
    // history expansion: the first warm-up cycle counts every control
    // mounted from there on.
    const manualBoot = await frame.evaluate(() => Object.assign({}, window.__cmp.manual));
    await expandHistory(frame);
    await settle(tab, frame, name + ' expanded');
    const bcol = await scroller(frame, '#bcol');
    const convo = await scroller(frame, '#convo');
    await expandLongTopic(tab, frame, bcol);
    await settle(tab, frame, name + ' long topic expanded');
    const hooked = await frame.evaluate(cacheHook);
    assert.equal(hooked, '', 'cache hook installs in the session frame');

    await drainHistory(name + ' initial expansion');
    R.initialRanges = await readRanges(frame);
    // Traversal cycles: peak aggregate connected DOM per cycle (plateau rule).
    // Data caches (3778): the droppable board topic and conversation-entry
    // caches with their bytes and entry peaks, their ledger eviction drops
    // told apart from the product's own removals (cacheHook), and the
    // non-droppable row cache, exercised, bounded and flat.
    const caches = R.caches = {
      board: { bytes: 0, entries: 0, peakBytes: 0, peakEntries: 0 },
      conversation: { bytes: 0, entries: 0, peakBytes: 0, peakEntries: 0 },
      nonDroppable: { bytes: 0, peakBytes: 0 },
    };
    const cacheSample = m => {
      for (const [k, bytes, entries] of [['board', m.boardBytes, m.boardEntries], ['conversation', m.conversationBytes, m.conversationEntries]]) {
        const c = caches[k];
        c.bytes = bytes; c.entries = entries;
        c.peakBytes = Math.max(c.peakBytes, bytes); c.peakEntries = Math.max(c.peakEntries, entries);
      }
      caches.nonDroppable.bytes = m.nonDroppable;
      caches.nonDroppable.peakBytes = Math.max(caches.nonDroppable.peakBytes, m.nonDroppable);
    };
    // gapsAt checks one settled edge (CB-09): no placeholder and no
    // dehydrated topic body overlaps a viewport, and no manual-load control
    // is mounted on either surface.
    const gapsAt = async (into, label) => {
      const g = await frame.evaluate(residencyGaps);
      into.placeholders.push(...g.placeholders.map(p => label + ': ' + p));
      into.unhydrated.push(...g.unhydrated.map(p => label + ': ' + p));
      into.manualBoard = Math.max(into.manualBoard, g.manual.board);
      into.manualConvo = Math.max(into.manualConvo, g.manual.conversation);
    };
    const seenLazy = new Set();
    const noteIds = async () => { for (const id of await frame.evaluate(boardEntryIds)) if (!bootIds.has(id)) seenLazy.add(id); };
    const cycles = optedIn ? M.optedInCycles : M.cycles;
    // (3754): the plateau compares at least three full cycles per profile.
    check(name, 'traversal cycles per profile', cycles >= 3, cycles, '>=3');
    // M.warmupCycles unmeasured traversals come first: lazy history pages land
    // during the first traversal (expandHistory), so a measured cycle starts
    // from the fixture's full residency and every measured cycle compares
    // with the first measured one (3754).
    check(name, 'warm-up traversals before the measured cycles', Number.isInteger(M.warmupCycles) && M.warmupCycles >= 1, M.warmupCycles, '>=1');
    const warmups = Number.isInteger(M.warmupCycles) && M.warmupCycles >= 1 ? M.warmupCycles : 1;
    let traversalStart = Date.now();
    for (let c = -warmups; c < cycles; c++) {
      if (c === 0) {
        const admitted = await frame.evaluate(() => window.__cmp.filled.size);
        check(name, 'history range admission observed before measurement', admitted > 0, admitted, '>0');
        traversalStart = Date.now();
      }
      const cyc = { peak: 0, peakRenderer: 0, steps: 0, legs: [], loading: 0, placeholders: [], unhydrated: [], manualBoard: 0, manualConvo: 0, revisited: 0 };
      const manual0 = c === -warmups ? manualBoot : await frame.evaluate(() => Object.assign({}, window.__cmp.manual));
      await frame.evaluate(c => { window.__cmp.watchLoading = c >= 0; window.__cmp.loading = 0; window.__cmp.loadingSeen = []; window.__cmp.loadingBy = {}; }, c);
      for (const k of Object.keys(requests)) delete requests[k];
      // Exercise the request check without mounting a loading state.
      if (c === 1 && INJECT === 'redundant-range') await frame.evaluate(async () => {
        const { topic, direction, cursor, limit } = window.__cmp.filled.values().next().value;
        const query = new URLSearchParams({ name: topic, [direction]: cursor, limit });
        await window.wbHistoryRange(query.toString());
      });
      const lazyBefore = new Set(seenLazy);
      seenLazy.clear();
      const sample = async () => {
        const m = await measure(tab, cdp, true);
        cyc.peak = Math.max(cyc.peak, m.connected); cyc.peakRenderer = Math.max(cyc.peakRenderer, m.renderer);
        cacheSample(m);
        await noteIds();
      };
      const atEnd = async leg => {
        await settle(tab, frame, name + ' cycle ' + c + ' ' + leg);
        await gapsAt(cyc, leg);
        await sample();
      };
      let n = 0;
      const step = async () => { if (++n % 8 === 0) { await sample(); if (c === -warmups) await expandHistory(frame); } if (n % 5 === 0) await post('stream'); };
      for (const [sc, dir] of [[bcol, 1], [bcol, -1], [convo, -1], [convo, 1]]) {
        const steps = await wheelTo(tab, frame, sc, dir, step);
        cyc.legs.push(sc.selector + (dir > 0 ? ' down ' : ' up ') + steps);
        cyc.steps += steps;
        await atEnd(sc.selector + (dir > 0 ? ' end' : ' start'));
      }
      await post('finish');
      await settle(tab, frame, name + ' cycle ' + c + ' end');
      await drainHistory(name + ' cycle ' + c);
      if (INJECT) await frame.evaluate(injectRetention, { inject: INJECT, cycle: c });
      const m = await measure(tab, cdp);
      cyc.peak = Math.max(cyc.peak, m.connected);
      cacheSample(m);
      cyc.settled = m;
      if (c >= 0 || DIAG) {
        const session = frameSessions.get(frame);
        assert.ok(session, 'settled renderer sample includes the session frame');
        const retained = await measureRetained(session === 'shared' ? cdp : session, traversalDoc, DIAG ? detachedRootsFn : null);
        if (DIAG) { cyc.detached = { [frame.url().split('/').pop()]: retained.diagnostic }; delete retained.diagnostic; }
        if (c >= 0) m.retained = retained;
      }
      cyc.ranges = await readRanges(frame);
      cyc.lazyMaterialized = [...seenLazy].filter(id => lazyIds.has(id)).length;
      cyc.revisited = [...seenLazy].filter(id => lazyBefore.has(id) && lazyIds.has(id)).length;
      for (const id of lazyBefore) seenLazy.add(id);
      const lw = await frame.evaluate(() => ({ watching: window.__cmp.watchLoading, loading: window.__cmp.loading, seen: window.__cmp.loadingSeen, by: window.__cmp.loadingBy, manual: Object.assign({}, window.__cmp.manual) }));
      assert.equal(lw.watching, c >= 0, 'loading watch active on measured cycles');
      cyc.loading = lw.loading; cyc.loadingSeen = lw.seen;
      // Manual-load controls mounted at any point of the cycle, per surface.
      cyc.manualMounted = { board: lw.manual.board - manual0.board, conversation: lw.manual.conversation - manual0.conversation };
      if (DIAG) {
        cyc.loadingBy = lw.by;
        cyc.requests = Object.fromEntries(Object.entries(requests).sort((a, b) => b[1] - a[1]).slice(0, 15));
      }
      cyc.caches = await cacheStats(frame);
      if (c < 0) (R.warmup = R.warmup || []).push(cyc); else R.cycles.push(cyc);
    }
    R.traversalMs = Date.now() - traversalStart;
    history.lazyIds = lazyIds.size;
    check(name, 'traversal cycles within the suite budget', R.traversalMs <= suiteBudgetMs(), R.traversalMs, suiteBudgetMs());
    await drainHistory(name + ' traversal');
    check(name, 'lazy history reads answered without error', history.responses > 0 && history.errors.length === 0, JSON.parse(JSON.stringify(history)), 'responses > 0, no errors');
    check(name, 'board topic cache peak bytes', caches.board.peakBytes <= C.boardCacheBytes, caches.board, C.boardCacheBytes);
    check(name, 'board topic cache peak entries', caches.board.peakEntries <= C.boardCacheEntries, caches.board, C.boardCacheEntries);
    check(name, 'conversation-entries cache peak bytes', caches.conversation.peakBytes <= C.conversationCacheBytes, caches.conversation, C.conversationCacheBytes);
    check(name, 'conversation-entries cache peak entries', caches.conversation.peakEntries <= C.conversationCacheEntries, caches.conversation, C.conversationCacheEntries);
    check(name, 'non-droppable row cache exercised', caches.nonDroppable.peakBytes > 0, caches.nonDroppable, '> 0');
    // (3776, CB-09) the warm-up traversals, which expand history during the
    // walk, hold the same invisible-eviction contract as the measured
    // cycles: no placeholder or dehydrated body in a settled viewport and no
    // manual-load control mounted on either surface (since before the
    // initial expansion). Plateau and loading comparisons stay with the
    // measured cycles.
    (R.warmup || []).forEach((cyc, i) => {
      check(name, `warm-up ${i} no placeholder overlaps the settled viewport`, cyc.placeholders.length === 0, cyc.placeholders, []);
      check(name, `warm-up ${i} no dehydrated topic body in the settled viewport`, cyc.unhydrated.length === 0, cyc.unhydrated, []);
      check(name, `warm-up ${i} no board manual-load control`, cyc.manualBoard === 0 && cyc.manualMounted.board === 0, { settled: cyc.manualBoard, mounted: cyc.manualMounted.board }, 0);
      check(name, `warm-up ${i} no conversation manual-load control`, cyc.manualConvo === 0 && cyc.manualMounted.conversation === 0, { settled: cyc.manualConvo, mounted: cyc.manualMounted.conversation }, 0);
    });
    // (3754): every measured cycle stays within plateauTolerance of the first.
    const first = R.cycles[0];
    R.cycles.forEach((cyc, i) => {
      const s = cyc.settled;
      check(name, `cycle ${i} connected DOM peak under ceiling`, cyc.peak <= C.connectedPeak, cyc.peak, C.connectedPeak);
      if (i > 0) check(name, `cycle ${i} connected DOM plateau over cycle 0`, cyc.peak <= first.peak * (1 + C.plateauTolerance), cyc.peak, Math.round(first.peak * (1 + C.plateauTolerance)));
      check(name, `cycle ${i} settled ledger transitions = 0`, s.transitions === 0, s.transitions, 0);
      check(name, `cycle ${i} template residency`, s.templates <= C.templateNodes, s.templates, C.templateNodes);
      check(name, `cycle ${i} renderer nodes beyond connected+ledger`, Number.isSafeInteger(s.unexplained) && s.unexplained <= C.unexplainedNodes, s.unexplained, C.unexplainedNodes);
      if (i > 0) {
        const growth = s.unexplained - R.cycles[i - 1].settled.unexplained;
        check(name, `cycle ${i} unexplained node growth per cycle`, growth <= C.unexplainedGrowth, growth, C.unexplainedGrowth);
      }
      for (const row of retentionChecks(first.settled.retained, s.retained)) {
        check(name, `cycle ${i} ${row.name}`, row.ok, row.observed, row.limit);
      }
      check(name, `cycle ${i} doc frames`, s.docFrames <= C.docFrames, s.docFrames, C.docFrames);
      check(name, `cycle ${i} board cache bytes`, s.boardBytes <= C.boardCacheBytes, s.boardBytes, C.boardCacheBytes);
      check(name, `cycle ${i} board cache entries`, s.boardEntries <= C.boardCacheEntries, s.boardEntries, C.boardCacheEntries);
      check(name, `cycle ${i} non-droppable row cache bounded`, s.nonDroppable <= C.nonDroppableBytes, s.nonDroppable, C.nonDroppableBytes);
      if (i > 0) check(name, `cycle ${i} non-droppable row cache flat over cycle 0`, s.nonDroppable <= first.settled.nonDroppable * (1 + C.plateauTolerance), s.nonDroppable, Math.round(first.settled.nonDroppable * (1 + C.plateauTolerance)));
      check(name, `cycle ${i} sandboxed topic frames measured`, s.sandboxedDocs >= 1, s.sandboxedDocs, '>=1');
      check(name, `cycle ${i} every traversal leg moved its surface`, cyc.legs.every(l => +l.split(' ').pop() > 0), cyc.legs, 'steps > 0 per leg');
      check(name, `cycle ${i} lazy history rows materialized`, cyc.lazyMaterialized > 0, cyc.lazyMaterialized, '>0');
      check(name, `cycle ${i} lazily loaded rows revisited`, cyc.revisited > 0, cyc.revisited, '>0');
      check(name, `cycle ${i} no placeholder overlaps the settled viewport`, cyc.placeholders.length === 0, cyc.placeholders, []);
      check(name, `cycle ${i} no dehydrated topic body in the settled viewport`, cyc.unhydrated.length === 0, cyc.unhydrated, []);
      check(name, `cycle ${i} no board manual-load control`, cyc.manualBoard === 0 && cyc.manualMounted.board === 0, { settled: cyc.manualBoard, mounted: cyc.manualMounted.board }, 0);
      check(name, `cycle ${i} no conversation manual-load control`, cyc.manualConvo === 0 && cyc.manualMounted.conversation === 0, { settled: cyc.manualConvo, mounted: cyc.manualMounted.conversation }, 0);
      check(name, `cycle ${i} redundant automatic range requests`, cyc.ranges.redundant.length === 0, cyc.ranges.redundant, []);
      check(name, `cycle ${i} loading states during re-traversal`, cyc.loading === C.retraversalLoading, { loading: cyc.loading, seen: cyc.loadingSeen }, C.retraversalLoading);
    });

    // Cache pressure (3778, CB-06): shrink the session frame's cache budget
    // so both droppable caches must evict, traverse both surfaces, and
    // require real ledger drops on each, recovery (every settled edge
    // rehydrated: no placeholder, dehydrated body or manual-load control)
    // and droppable bytes within the pressured budget; then restore the
    // default limits.
    {
      const P = R.pressure = { cacheBytes: M.pressureCacheBytes, legs: [], placeholders: [], unhydrated: [], manualBoard: 0, manualConvo: 0, peakDroppable: 0 };
      const before = await cacheStats(frame);
      const manual0 = await frame.evaluate(() => Object.assign({}, window.__cmp.manual));
      await frame.evaluate(b => { window.wsResidencyLedger.configure({ cacheBytes: b }); }, M.pressureCacheBytes);
      const psample = async () => { const m = await measure(tab, cdp, true); P.peakDroppable = Math.max(P.peakDroppable, m.boardBytes + m.conversationBytes); };
      for (const [sc, dir] of [[bcol, 1], [bcol, -1], [convo, -1], [convo, 1]]) {
        let k = 0;
        const steps = await wheelTo(tab, frame, sc, dir, async () => { if (++k % 4 === 0) await psample(); });
        P.legs.push(sc.selector + (dir > 0 ? ' down ' : ' up ') + steps);
        await settle(tab, frame, name + ' pressure ' + sc.selector + ' ' + dir);
        await gapsAt(P, 'pressure ' + sc.selector + (dir > 0 ? ' end' : ' start'));
        await psample();
      }
      const after = await cacheStats(frame);
      const manual1 = await frame.evaluate(() => Object.assign({}, window.__cmp.manual));
      await frame.evaluate(() => { window.wsResidencyLedger.resetLimits(); });
      await settle(tab, frame, name + ' pressure released');
      await drainHistory(name + ' pressure');
      P.ranges = await readRanges(frame, true);
      P.drops = { board: after.board.drops - before.board.drops, conversation: after.conversation.drops - before.conversation.drops };
      P.removals = { board: after.board.removals - before.board.removals, conversation: after.conversation.removals - before.conversation.removals };
      P.manualMounted = { board: manual1.board - manual0.board, conversation: manual1.conversation - manual0.conversation };
      check(name, 'cache pressure: board ledger eviction drops', P.drops.board > 0, P.drops, '>0');
      check(name, 'cache pressure: conversation ledger eviction drops', P.drops.conversation > 0, P.drops, '>0');
      check(name, 'cache pressure: droppable bytes within the pressured budget', P.peakDroppable <= M.pressureCacheBytes, P.peakDroppable, M.pressureCacheBytes);
      check(name, 'cache pressure: evicted content recovers in view', P.placeholders.length + P.unhydrated.length === 0, { placeholders: P.placeholders, unhydrated: P.unhydrated }, []);
      check(name, 'cache pressure: no board manual-load control', P.manualBoard === 0 && P.manualMounted.board === 0, { settled: P.manualBoard, mounted: P.manualMounted.board }, 0);
      check(name, 'cache pressure: no conversation manual-load control', P.manualConvo === 0 && P.manualMounted.conversation === 0, { settled: P.manualConvo, mounted: P.manualMounted.conversation }, 0);
    }

    // Pure scroll enforces the scoped scheduler read-pass flush ceiling
    // (Owner5995=a: optedOut #convo 6; every other profile/surface 1) and at
    // most one layout per scheduler flush. Both surfaces require zero
    // unscheduled forced layouts.
    // The window keeps a margin at both ends so its down-then-up steps never
    // reach an edge (an edge wheel is a gallery pull, not a scroll).
    for (const sc of [bcol, convo]) {
      // Centre an n-step window of traceDeltaPx wheels in the scroller's
      // range with at least half a step of margin at both ends, then trace n
      // steps down and n back up to the start.
      const D = M.traceDeltaPx;
      await wheelTo(tab, frame, sc, -1);
      await settle(tab, frame, name + ' pre-trace');
      const span = await room(frame, sc.selector, 1);
      const want = Math.min(M.traceSteps, Math.floor((span - D) / D));
      await wheelBy(tab, frame, sc, Math.max(D / 2, Math.floor((span - want * D) / 2)));
      await settle(tab, frame, name + ' trace start');
      // Virtual topics keep estimated heights, so the range can change once
      // the scroller settles mid-board: re-centre on the settled range
      // (bounded; the room check below reports a window that still lacks it).
      let up = await room(frame, sc.selector, -1), down = await room(frame, sc.selector, 1);
      for (let k = 0; k < 3 && Math.min(want, Math.floor((down - D / 2) / D)) < want && Math.abs(down - up) >= D; k++) {
        await wheelBy(tab, frame, sc, Math.trunc((down - up) / 2));
        await settle(tab, frame, name + ' trace re-centre');
        up = await room(frame, sc.selector, -1); down = await room(frame, sc.selector, 1);
      }
      const pos = { span, up, down, n: up >= D / 2 ? Math.min(want, Math.floor((down - D / 2) / D)) : -1 };
      const n = pos.n;
      check(name, `pure scroll ${sc.selector}: trace window has room`, n >= M.minTraceSteps, pos, M.minTraceSteps);
      if (n < M.minTraceSteps) continue;
      await aim(tab, frame, sc);
      await settle(tab, frame, name + ' trace aimed');
      // One untraced pass over the same window first: a window centred on
      // estimated virtual heights still hydrates the topics it crosses, and
      // that hydration (measured by the traversal cycles) would make the
      // pure-scroll count depend on where the estimate put the window. The
      // traced passes then scroll a settled window.
      await wheelBlind(tab, frame, sc, 1, n, D);
      await settle(tab, frame, name + ' trace warm down');
      await wheelBlind(tab, frame, sc, -1, n, D);
      await settle(tab, frame, name + ' trace warm up');
      await aim(tab, frame, sc);
      await settle(tab, frame, name + ' trace re-aimed');
      // Two windows (down, then back up) with the scroll position read
      // between them, outside any window: the intended surface must really
      // move both ways (CB-07) and no harness geometry read lands in a trace.
      const top0 = await room(frame, sc.selector, -1);
      const evDown = await trace(cdp, () => wheelBlind(tab, frame, sc, 1, n, D));
      const top1 = await room(frame, sc.selector, -1);
      const evUp = await trace(cdp, () => wheelBlind(tab, frame, sc, -1, n, D));
      const top2 = await room(frame, sc.selector, -1);
      pos.moved = { down: top1 - top0, up: top1 - top2 };
      check(name, `pure scroll ${sc.selector}: the surface moved down and back up`, pos.moved.down >= D && pos.moved.up >= D, pos.moved, '>= ' + D + 'px each way');
      const a = analyze(evDown.concat(evUp));
      const k = await classify(tab, a, sc.selector);
      const sum = summary(k);
      R['scroll ' + sc.selector] = Object.assign({ pos, layouts: a.layouts, layoutMs: a.layoutMs, maxLayoutMs: a.maxLayoutMs }, sum);
      check(name, `pure scroll ${sc.selector}: hard script-forced layouts`, k.hard.length === 0, sum.hardSites, 0);
      // Count distinct read-pass flushes independently on each surface. Owner5995=a
      // calibrates only optedOut #convo to 6: base 63d29c44 recorded 0 scheduler
      // flushes there because synchronous onScroll consumed 10-14 convoScrollForced
      // native invalidations before wsReadPhase; the migration exposes 4 coalesced
      // read-pass layouts (~0.4 ms each, 1.6 ms total) from preexisting hover,
      // DIV.d-acts animation, and tickTimes invalidations while driving
      // convoScrollForced 10-14 -> 0 and hard layouts -> 0. optedIn #convo keeps 1.
      const flushCheck = scrollSchedulerFlushCheck(name, sc.selector, C, k);
      check(name, `pure scroll ${sc.selector}: scheduler read-pass flushes`, flushCheck.ok, { flushes: k.schedulerFlushes, layouts: k.scheduler.length, maxPerFlush: k.schedulerMaxPerFlush }, flushCheck.limit);
      check(name, `pure scroll ${sc.selector}: ambient bottom-bar refit flushes`, k.ambientFlushes <= C.ambientRefitFlush, k.ambientFlushes, C.ambientRefitFlush);
      for (const [key, group] of Object.entries(SCROLL_SITES)) {
        if (group.surface !== sc.selector) continue;
        const label = group.owner ? `${key} (ratchet, ${group.owner})` : key;
        check(name, `pure scroll ${sc.selector}: ${label}`, k.ratchets[key] <= C[key], k.ratchetSites, C[key]);
      }
      check(name, `pure scroll ${sc.selector}: board/rail forced layouts`, k.deferredTotal <= C.boardRailForced, k.deferred, C.boardRailForced);
      check(name, `pure scroll ${sc.selector}: max layout ms`, a.maxLayoutMs <= C.maxLayoutMs, a.maxLayoutMs, C.maxLayoutMs);
      check(name, `pure scroll ${sc.selector}: total layout ms`, a.layoutMs <= C.scrollLayoutMs, a.layoutMs, C.scrollLayoutMs);
    }

    // Interaction preservation: IME composition and a text selection survive
    // eviction-driven scrolling; drafts and asks survive hide/reveal and
    // A -> B -> A.
    const editor = frame.locator('#composer .wsc-editor');
    await editor.click();
    await tab.keyboard.type('composite draft ');
    // hideReveal hides every document, settles hidden, reveals and settles.
    const hideReveal = async label => {
      await setHidden(tab, true);
      settleMode.exempt = '';
      await settle(tab, frame, label + ' hidden');
      await setHidden(tab, false);
      settleMode.exempt = optedIn ? COMPANION_OWNERS : '';
      await settle(tab, frame, label + ' revealed');
    };
    // IME (4274, CB-08): an active composition survives eviction traversal
    // and hide/reveal, updates in place and commits exactly once; the
    // editor's composition events are counted from here.
    await frame.evaluate(() => {
      const e = document.querySelector('#composer .wsc-editor');
      const c = window.__cmpIme = { start: 0, update: 0, end: 0 };
      for (const k of Object.keys(c)) e.addEventListener('composition' + k, () => { c[k]++; }, true);
    });
    const imeState = () => frame.evaluate(() => {
      const e = document.querySelector('#composer .wsc-editor');
      return Object.assign({ text: e.textContent, focused: document.activeElement === e || e.contains(document.activeElement) }, window.__cmpIme);
    });
    const occurrences = (s, t) => s.split(t).length - 1;
    await cdp.send('Input.imeSetComposition', { text: '한', selectionStart: 1, selectionEnd: 1 });
    await wheelTo(tab, frame, bcol, 1); await wheelTo(tab, frame, bcol, -1);
    const imeTraversed = await imeState();
    check(name, 'IME composition stays active across eviction traversal', imeTraversed.focused && imeTraversed.start === 1 && imeTraversed.end === 0 && occurrences(imeTraversed.text, '한') === 1, imeTraversed, 'focused, one start, no end, one composing text');
    await cdp.send('Input.imeSetComposition', { text: '한글', selectionStart: 2, selectionEnd: 2 });
    await hideReveal(name + ' IME');
    const imeRevealed = await imeState();
    check(name, 'IME composition updated in place and active across hide/reveal', imeRevealed.focused && imeRevealed.start === 1 && imeRevealed.end === 0 && imeRevealed.update >= 2 && occurrences(imeRevealed.text, '한') === 1 && occurrences(imeRevealed.text, '한글') === 1, imeRevealed, 'focused, one start, no end, updated in place');
    await cdp.send('Input.insertText', { text: '한글' });
    const imeDone = await imeState();
    check(name, 'IME composition commits exactly once', imeDone.start === 1 && imeDone.end === 1 && occurrences(imeDone.text, '한글') === 1, imeDone, 'one start, one end, committed once');
    // A nonempty live composer selection rides eviction traversal and
    // hide/reveal unchanged (CB-08).
    const liveSel = () => frame.evaluate(() => {
      const e = document.querySelector('#composer .wsc-editor'), s = getSelection();
      const inside = s.rangeCount > 0 && e.contains(s.anchorNode) && e.contains(s.focusNode);
      return { text: inside ? s.toString() : '', focused: document.activeElement === e || e.contains(document.activeElement) };
    });
    await frame.evaluate(() => {
      const e = document.querySelector('#composer .wsc-editor');
      const t = document.createTreeWalker(e, NodeFilter.SHOW_TEXT).nextNode();
      if (!t || t.data.length < 6) return;
      const r = document.createRange(); r.setStart(t, 2); r.setEnd(t, t.data.length - 2);
      const s = getSelection(); s.removeAllRanges(); s.addRange(r);
    });
    const sel0 = await liveSel();
    await wheelTo(tab, frame, bcol, 1); await wheelTo(tab, frame, bcol, -1);
    await hideReveal(name + ' composer selection');
    const sel1 = await liveSel();
    check(name, 'live composer selection survives eviction traversal and hide/reveal', sel0.focused && sel0.text.length > 0 && sel1.focused && sel1.text === sel0.text, { before: sel0, after: sel1 }, 'nonempty, focused, unchanged');
    const selText = await frame.evaluate(() => {
      // The first visible, selectable board text node inside the viewport,
      // preferring live entries; an evictable history entry counts too (its
      // selection is what residency must protect).
      const sc = document.querySelector('#bcol');
      const v = sc.getBoundingClientRect();
      for (const skip of ['.historical, button, summary, [contenteditable]', 'button, summary, [contenteditable]']) {
        const w = document.createTreeWalker(document.querySelector('#r-board') || sc, NodeFilter.SHOW_TEXT);
        for (let t = w.nextNode(); t; t = w.nextNode()) {
          if (t.data.trim().length < 12) continue;
          const el = t.parentElement;
          if (!el || el.closest(skip) || getComputedStyle(el).userSelect === 'none') continue;
          const r = el.getBoundingClientRect();
          if (r.height <= 0 || r.bottom < v.top || r.top > v.bottom) continue;
          const range = document.createRange(); range.setStart(t, 0); range.setEnd(t, t.data.length);
          const s = getSelection(); s.removeAllRanges(); s.addRange(range);
          if (s.toString().length) return s.toString();
        }
      }
      return '';
    });
    await wheelTo(tab, frame, bcol, 1); await wheelTo(tab, frame, bcol, -1);
    const selAfter = await frame.evaluate(() => getSelection().toString());
    check(name, 'text selection survives traversal', selText.length > 0 && selAfter === selText, { before: selText.length, after: selAfter.length }, 'equal');
    await editor.click();
    await tab.keyboard.press('End');
    const draft = await frame.evaluate(() => document.querySelector('#composer .wsc-editor').textContent);

    // Hide/reveal: hidden documents settle to zero cosmetic/scheduler work.
    await setHidden(tab, true);
    settleMode.exempt = '';
    await frame.evaluate(() => new Promise(r => setTimeout(r, 0)));
    // Headless Chromium keeps running rAF under the emulated hidden state: a
    // frame callback queued before the hide (a real hidden page defers it to
    // the reveal) fires once here. Drain one frame boundary so the window
    // sees only work scheduled while hidden; in the shell and the session
    // frame only: Chromium throttles rAF in offscreen cross-origin
    // frames, so a drain there could stall.
    await tab.evaluate(twoFrames);
    await frame.evaluate(twoFrames);
    let hiddenTrace;
    const hiddenEvents = await trace(cdp, async () => { await idleWindow(); });
    hiddenTrace = analyze(hiddenEvents);
    const hiddenLease = cosmetic((await measure(tab, cdp)).leaseDocs);
    R.hidden = { raf: hiddenTrace.raf, timers: hiddenTrace.timers, callbacks: await callbackSources(tab, hiddenTrace), rafRequesters: hiddenTrace.rafRequesters, lease: hiddenLease };
    check(name, 'hidden: rAF callbacks', hiddenTrace.raf === 0, hiddenTrace.raf, 0);
    check(name, 'hidden: cosmetic/scheduler lease rAF+timers', hiddenLease.raf + hiddenLease.timers === 0, hiddenLease.owners, {});
    check(name, 'hidden: timer callbacks', hiddenTrace.timers <= C.hiddenTimers, hiddenTrace.callbacks, C.hiddenTimers);
    await setHidden(tab, false);
    settleMode.exempt = optedIn ? COMPANION_OWNERS : '';
    if (optedIn) {
      const wake = await tab.evaluate(() => new Promise(resolve => {
        const st0 = window.WsCompanion.debugStage().vrm.framesRendered;
        let n = 0;
        const step = () => { n++; if (window.WsCompanion.debugStage().vrm.framesRendered > st0 || n > 30) return resolve(n); requestAnimationFrame(step); };
        requestAnimationFrame(step);
      }));
      R.wakeFrames = wake;
      check(name, 'companion wakes within frames after reveal', wake <= C.wakeFrames, wake, C.wakeFrames);
    }
    await settle(tab, frame, name + ' revealed');
    const draftRevealed = await frame.evaluate(() => document.querySelector('#composer .wsc-editor').textContent);
    check(name, 'draft survives hide/reveal', draftRevealed === draft, draftRevealed, draft);

    // Idle quiescence while visible. The opted-in window is bracketed by host
    // load samples for the busy-host verdict ((8841)).
    const loadBefore = optedIn ? sampleLoad() : null;
    const idleEvents = await trace(cdp, async () => { await idleWindow(); });
    const loadAfter = optedIn ? sampleLoad() : null;
    const idle = analyze(idleEvents);
    const idleK = await classify(tab, idle);
    const idleLease = cosmetic((await measure(tab, cdp)).leaseDocs, optedIn ? COMPANION_OWNERS : '');
    R.idle = { raf: idle.raf, timers: idle.timers, maxRafMs: idle.maxRafMs, rafMs: idle.rafMs, rafMsPerFrame: rafMsPerFrame(idle.rafMs, idle.raf), forced: summary(idleK), callbacks: await callbackSources(tab, idle), rafRequesters: idle.rafRequesters, lease: idleLease };
    if (optedIn) R.idle.load = hostLoad(loadBefore, loadAfter, report.host.cores, M.busyLoadPerCore);
    check(name, 'visible idle: script-forced layouts', idle.forced.length === 0, summary(idleK), 0);
    if (optedIn) {
      check(name, 'opted-in visible: animation stays alive', idle.raf >= C.optedInMinRaf, idle.raf, C.optedInMinRaf);
      check(name, 'opted-in visible: max frame callback ms', idle.maxRafMs <= C.optedInMaxFrameMs, idle.maxRafMs, C.optedInMaxFrameMs);
      check(name, 'opted-in visible: frame callback ms per window', idle.rafMs <= C.optedInFrameMsPerWindow, idle.rafMs, C.optedInFrameMsPerWindow);
    } else {
      // (4939)=a: one botWatch refit flush from the periodic relative-time
      // relabel (wsdashboard rail.js) is allowed per window.
      const idleRafs = await ambientIdleRafs(tab, idle);
      check(name, 'opted-out visible idle: rAF callbacks besides the bottom-bar refit', idleRafs.other === 0, idle.rafRequesters || idle.callbacks, 0);
      check(name, 'opted-out visible idle: bottom-bar refit rAF callbacks', idleRafs.refit <= C.idleRaf, idleRafs.refit, C.idleRaf);
      check(name, 'opted-out visible idle: cosmetic lease rAF+timers', idleLease.raf + idleLease.timers === 0, idleLease.owners, {});
      check(name, 'opted-out visible idle: timer callbacks', idle.timers <= C.idleTimers, idle.callbacks, C.idleTimers);
    }

    // A -> B -> A: drafts, asks, the docked panel and the reading anchor
    // survive; the switch has its own forced-layout budget.
    await wheelTo(tab, frame, bcol, 1);
    await settle(tab, frame, name + ' pre-switch');
    const anchor = await frame.evaluate(topAnchor);
    R.anchorGeometry = { before: await frame.evaluate(boardGeometry) };
    // (4274)=a: the saved draft text and the composer caret/selection come
    // back on return.
    const caretOf = () => frame.evaluate(() => { const t = document.getElementById('ctext'); return t ? { value: t.value, start: t.selectionStart, end: t.selectionEnd } : null; });
    await frame.evaluate(() => { const t = document.getElementById('ctext'); if (t && t.value.length > 4) t.setSelectionRange(2, t.value.length - 2); });
    const caret = await caretOf();
    check(name, 'composer draft has a selection before A -> B -> A', !!caret && caret.end > caret.start, caret, 'value + range');
    const switchEvents = await trace(cdp, async () => {
      await switchTo(tab, 'livepeer');
      frame = await sessionFrame(tab);
      await settle(tab, frame, name + ' on B');
      // B's own reads are answered (or proven cancelled) while B is active:
      // the swap back to A reuses the document and proves nothing.
      await drainHistory(name + ' on B');
      await switchTo(tab, 'livesession');
      frame = await sessionFrame(tab);
      await settle(tab, frame, name + ' back on A');
    });
    const sw = analyze(switchEvents);
    const swK = await classify(tab, sw);
    R.switch = summary(swK);
    // Read-pass scheduler layouts are chargeable transition work too: the
    // swap flushes the scheduler (dashboard-session-swap.js).
    const swForced = swK.hard.length + swK.deferredTotal + swK.ratchetTotal + swK.scheduler.length;
    check(name, 'A -> B -> A forced layouts (transition budget)', swForced <= C.switchForced, swForced, C.switchForced);
    const back = await frame.evaluate(() => ({ draft: document.querySelector('#composer .wsc-editor').textContent, docked: window.WsCards.list('panel').filter(c => c.pinned && window.WsCards.isDocked(c.el)).length }));
    check(name, 'draft survives A -> B -> A', back.draft === draft, back.draft, draft);
    const caretBack = await caretOf();
    check(name, 'composer text and selection restored after A -> B -> A', !!caretBack && !!caret && caretBack.value === caret.value && caretBack.start === caret.start && caretBack.end === caret.end, caretBack, caret);
    check(name, 'docked panel survives A -> B -> A', back.docked >= 1, back.docked, '>=1');
    check(name, 'open asks survive A -> B -> A', (await asks()) === asksBefore, await asks(), asksBefore);
    const anchorBack = await frame.evaluate(topAnchor);
    R.anchorGeometry.after = await frame.evaluate(boardGeometry);
    check(name, 'reading anchor survives A -> B -> A', anchorBack === anchor, anchorBack, anchor);
    const end = await measure(tab, cdp);
    R.end = { connected: end.connected, renderer: end.renderer, unexplained: end.unexplained, transitions: end.transitions, leakHeld: end.leakHeld };
    check(name, 'after A -> B -> A connected DOM under ceiling', end.connected <= C.connectedPeak, end.connected, C.connectedPeak);
    check(name, 'after A -> B -> A settled transitions = 0', end.transitions === 0, end.transitions, 0);
    // (CB-01) the pressure pass, the traces and the visit to B read history
    // too: every read issued up to here is answered, and only an unload
    // cancellation (its document gone) is not an error.
    await drainHistory(name + ' after A -> B -> A');
    check(name, 'lazy history reads answered without error after A -> B -> A', history.errors.length === 0, JSON.parse(JSON.stringify(history)), 'no errors');
    // Leave the original switch trace, samples and history totals intact.
    R.history = { ...history, errors: history.errors.slice() };
    await measureRevisits(tab, frame, cdp, name, drainHistory);
    await drainHistory(name + ' revisits');
    check(name, 'lazy history reads answered without error through revisits', history.errors.length === 0, history.errors, []);
    check(name, 'no page errors', errors.length === 0, errors.slice(0, 5), []);
  } catch (e) {
    // A profile that throws is a failure; the other profile still runs so
    // one report covers both.
    R.error = String(e && e.stack || e).slice(0, 2000);
    check(name, 'profile completed', false, R.error.split('\n')[0], 'no exception');
    if (errors.length) R.pageErrors = errors.slice(0, 5);
  } finally {
    await context.close();
  }
}

// writeReport prints the observed report and, when WS_COMPOSITE_REPORT_FILE
// names a path, writes it there in full (go test output is truncated).
function writeReport() {
  report.flushErrors = flushErrors;
  const text = JSON.stringify(report, null, 1);
  if (process.env.WS_COMPOSITE_REPORT_FILE) fs.writeFileSync(process.env.WS_COMPOSITE_REPORT_FILE, text);
  console.log('COMPOSITE-REPORT ' + text);
}

// The Go wrapper sends SIGTERM shortly before its test deadline: keep the
// partial report (finished profiles and checks) instead of dying silently.
process.on('SIGTERM', () => {
  failures.push('stopped by SIGTERM (test deadline) before completion');
  writeReport();
  console.error('COMPOSITE-BUDGET FAIL (' + failures.length + ')\n  ' + failures.join('\n  '));
  process.exit(1);
});

(async () => {
  // An enforced run needs every frozen ceiling; a missing key would only
  // surface as an opaque `<= undefined` failure deep in the run.
  const missing = CEILING_KEYS.filter(key => typeof C[key] !== 'number');
  if (!CALIBRATE && missing.length) {
    console.error('COMPOSITE-BUDGET FAIL: composite-budget.json lacks frozen ceilings: ' + missing.join(', '));
    process.exit(1);
  }
  assertScrollCeilings(C);
  const fixed = { retraversalLoading: 0, unexplainedNodes: 12200, unexplainedGrowth: 650 };
  for (const [key, limit] of Object.entries(fixed)) assert.equal(C[key], limit, 'frozen composite ceiling ' + key);
  // Default site isolation: the sandboxed doc frames keep their own renderer
  // and measure() sums every renderer target's counters (3761).
  const browser = await chromium.launch({ headless: true, args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'] });
  report.host = hostDescriptor(browser);
  // WS_COMPOSITE_PROFILES narrows a diagnostic run (refused by the Go
  // wrapper under WS_REQUIRE_BROWSER_GATE=1, like WS_COMPOSITE_CALIBRATE).
  const only = (process.env.WS_COMPOSITE_PROFILES || '').split(',').filter(Boolean);
  try {
    for (const name of ['optedOut', 'optedIn']) if (!only.length || only.includes(name)) await runProfile(browser, name);
  } finally { await browser.close(); }
  // Busy-host downgrade ((4435)=a, (8843)): decided once over the complete
  // failure set, before the report is written so the artifact carries it.
  // Calibration and narrowed runs never downgrade.
  const optedInIdle = report.profiles.optedIn && report.profiles.optedIn.idle;
  const verdict = frameMsDowngrade({ run: CALIBRATE ? 'calibrate' : only.length ? 'narrowed' : 'enforced',
    profiles: report.profiles, failureCount: failures.length, load: optedInIdle && optedInIdle.load });
  if (verdict.downgrade) {
    verdict.row.downgraded = verdict.warning.reason;
    report.warnings.push(verdict.warning);
    failures.length = 0;
  }
  writeReport();
  // Calibration reads ceilings off complete profiles only: an aborted
  // profile measured a partial run, so it fails calibration too.
  const aborted = Object.entries(report.profiles).filter(([, p]) => p.error).map(([name]) => name);
  if (CALIBRATE && aborted.length) {
    console.error('COMPOSITE-BUDGET FAIL: calibration profile aborted: ' + aborted.join(', '));
    process.exit(1);
  }
  if (CALIBRATE) { console.log('CALIBRATE: ceilings not enforced'); return; }
  if (failures.length) {
    console.error('COMPOSITE-BUDGET FAIL (' + failures.length + ')\n  ' + failures.join('\n  '));
    console.error('identity ' + JSON.stringify({ head: IDENTITY.head, dirty: IDENTITY.dirty, liveSource: IDENTITY.liveSource }));
    process.exit(1);
  }
  for (const w of report.warnings) console.log('COMPOSITE-BUDGET WARN ' + w.profile + ': ' + w.check + ' observed=' + JSON.stringify(w.observed) + ' limit=' + JSON.stringify(w.limit) + ' (' + w.reason + ')');
  console.log('PASS composite accumulation budget (' + Object.values(report.profiles).reduce((s, p) => s + (p.checks || []).length, 0) + ' checks' + (report.warnings.length ? ', ' + report.warnings.length + ' busy-host warning' : '') + ')');
})().catch(e => { console.error(e); writeReport(); process.exit(1); });
