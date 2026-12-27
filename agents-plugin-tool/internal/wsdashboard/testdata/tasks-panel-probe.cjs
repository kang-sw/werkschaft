'use strict';

const assert = require('node:assert/strict');
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { measurement: M } = require('./composite-budget.json');

// Installed before the shell scripts, including in new frames and after reload.
// The shared scheduler, activity lease implementation and other owners still
// run on native browser time. Only calls from the lazy Tasks module use ticks.
function install() {
  const p = window.tasksProbe = {
    now: 0, starts: [], active: 0, overlap: 0, aborted: 0, frames: 0, fired: 0,
    scheduled: 0, streams: 0, draws: 0, sparks: 0, mutations: 0, peak: 0, rows: 0,
  };
  const owned = () => /\/tasks-panel-[\da-f]+\.mjs/.test(new Error().stack);
  const now = performance.now.bind(performance);
  performance.now = () => owned() ? p.now : now();
  const timers = new Map(), raf = new Set();
  let next = -1;
  for (const kind of ['Timeout', 'Interval']) {
    const set = window['set' + kind], clear = window['clear' + kind];
    window['set' + kind] = function(fn, delay = 0, ...args) {
      if (!owned()) return set(fn, delay, ...args);
      p.scheduled++;
      const id = next--;
      timers.set(id, { at: p.now + delay, fn, args, period: kind === 'Interval' ? Math.max(1, delay) : 0 });
      return id;
    };
    window['clear' + kind] = id => { if (!timers.delete(id)) clear(id); };
  }
  p.advance = ms => {
    const end = p.now + ms;
    for (let i = 0; i < 100; i++) {
      const first = [...timers].sort((a, b) => a[1].at - b[1].at)[0];
      if (!first || first[1].at > end) { p.now = end; return; }
      const [id, task] = first;
      p.now = task.at;
      if (task.period) task.at += task.period;
      else timers.delete(id);
      p.fired++;
      task.fn(...task.args);
    }
    throw new Error('Tasks timer loop');
  };
  const request = window.requestAnimationFrame, cancel = window.cancelAnimationFrame;
  window.requestAnimationFrame = fn => {
    if (!owned()) return request(fn);
    p.frames++;
    const id = request(t => { raf.delete(id); fn(t); });
    raf.add(id);
    return id;
  };
  window.cancelAnimationFrame = id => { raf.delete(id); cancel(id); };
  window.EventSource = new Proxy(EventSource, {
    construct(target, args) {
      if (owned() || /\/api\/tasks\//.test(args[0])) p.streams++;
      return Reflect.construct(target, args);
    },
  });
  const fetch = window.fetch;
  window.fetch = function(input, init) {
    const url = new URL(input.url || input, location.href);
    if (url.pathname !== '/api/tasks/snapshot') return fetch(input, init);
    p.starts.push({ at: p.now, query: url.search });
    p.overlap = Math.max(p.overlap, ++p.active);
    let done = false;
    const finish = () => { if (!done) p.active--; done = true; };
    init.signal.addEventListener('abort', () => { p.aborted++; finish(); }, { once: true });
    return fetch(input, init).then(response => {
      if (!response.ok) finish();
      else {
        const read = response.json.bind(response);
        response.json = () => read().finally(finish);
      }
      return response;
    }, error => { finish(); throw error; });
  };

  const ctx = CanvasRenderingContext2D.prototype;
  const clear = ctx.clearRect;
  ctx.clearRect = function(...args) {
    if (this.canvas.classList.contains('tasks-chart')) p.draws++;
    if (this.canvas.classList.contains('tasks-spark')) p.sparks++;
    return clear.apply(this, args);
  };
  const selector = '.tasks-host,.tasks-panel,.tasks-controls,.tasks-drawer,.tasks-process-row';
  const seen = new WeakSet(), refs = new Set();
  function watch(node) {
    if (!seen.has(node)) {
      seen.add(node);
      refs.add(new WeakRef(node));
    }
    for (const child of node.childNodes) watch(child);
  }
  p.detached = () => {
    const counts = {};
    for (const ref of refs) {
      const n = ref.deref();
      if (!n) refs.delete(ref);
      else if (!n.isConnected) {
        const key = n.nodeName + '.' + (n.getAttribute?.('class') || '');
        counts[key] = (counts[key] || 0) + 1;
      }
    }
    return counts;
  };
  function connected() {
    const walk = document.createTreeWalker(document, NodeFilter.SHOW_ALL);
    let count = 1;
    while (walk.nextNode()) count++;
    return count;
  }
  p.startPeak = () => {
    p.peak = connected();
    document.querySelectorAll(selector).forEach(watch);
  };
  new MutationObserver(records => {
    p.mutations += records.length;
    let changed = false;
    for (const r of records) {
      if (r.type !== 'childList') continue;
      changed = true;
      const inside = seen.has(r.target) || r.target.closest?.(selector);
      for (const node of [...r.removedNodes, ...r.addedNodes]) {
        if (inside || node.matches?.(selector)) watch(node);
        else node.querySelectorAll?.(selector).forEach(watch);
      }
    }
    if (changed) {
      if (p.peak) p.peak = Math.max(p.peak, connected());
      p.rows = Math.max(p.rows, document.querySelectorAll('.tasks-process-row').length);
    }
  }).observe(document, { attributes: true, childList: true, attributeFilter: ['data-loading', 'class'], characterData: true, subtree: true });

  // A closed sheet can already be disconnected by the time we observe the
  // release. Hold these six canvases only through the direct release check.
  p.remember = () => { p.canvases = [...document.querySelectorAll('.tasks-panel canvas')]; };
  p.read = () => {
    const o = window.wsActivityLease?.snapshot().owners['tasks-panel'];
    return {
      starts: p.starts, active: p.active, overlap: p.overlap, aborted: p.aborted,
      frames: p.frames, pending: raf.size, streams: p.streams, draws: p.draws, sparks: p.sparks,
      timers: timers.size, fired: p.fired, scheduled: p.scheduled, due: [...timers.values()].map(x => x.at - p.now),
      leases: o?.activeLeases || 0, listeners: o?.listeners || 0, observers: o?.observers || 0,
      leaseRaf: o?.raf || 0, leaseTimers: o?.timers || 0, rows: p.rows,
      sizes: (p.canvases || [...document.querySelectorAll('.tasks-panel canvas')]).map(c => [c.width, c.height]),
    };
  };
}

const read = frame => frame.evaluate(() => window.tasksProbe.read());
const advance = (frame, ms) => frame.evaluate(ms => window.tasksProbe.advance(ms), ms);
async function until(frame, label, ready) {
  await waitUntil(label, async () => {
    const s = await read(frame);
    return { ok: ready(s), detail: JSON.stringify(s) };
  });
}

function settled(session) {
  const scheduler = window.wsLayoutScheduler;
  scheduler?.flush();
  const q = scheduler?.pending();
  const ledger = window.wsResidencyLedger?.snapshot();
  const lease = window.wsActivityLease?.snapshot();
  const cosmetic = /companion|vrm|scenery|gal-launch|relay|scheduler|stage|quip|tracker/;
  const live = Object.entries(lease?.owners || {}).filter(([name, o]) => cosmetic.test(name) && (o.timers || o.raf));
  const busy = q && (q.reads || q.writes || q.postReads || q.trailingWrites || q.frame || q.holds || q.flushing);
  const transitions = ledger?.detachedNodes.transitions;
  const missing = (session && !ledger) || (!location.href.startsWith('about:blank') && (!q || !lease));
  return { busy, transitions, missing, live: live.map(([name]) => name), mut: window.tasksProbe.mutations };
}

async function settle(frame, label) {
  let last, stable = 0;
  await waitUntil(label + ' settled', async () => {
    const states = await Promise.all(frame.page().frames().map(f => f.evaluate(settled, f === frame)));
    const sum = states.reduce((v, s) => v + s.mut, 0);
    const busy = states.some(s => s.busy || s.transitions || s.missing || s.live.length);
    stable = !busy && last === sum ? stable + 1 : 0;
    last = sum;
    return { ok: stable >= M.settleStablePolls, detail: JSON.stringify({ stable, states }) };
  }, { intervalMs: M.settlePollMs });
}

function idle(s, label) {
  assert.equal(s.streams, 0, label + ' Task EventSource');
  assert.equal(s.pending + s.leaseRaf, 0, label + ' pending frames');
  assert.equal(s.active, 0, label + ' in flight');
  assert.equal(s.timers, s.leaseTimers, label + ' managed timers');
  assert.ok(s.rows <= 200, label + ' row cap');
}
function released(s, label) {
  idle(s, label);
  assert.equal(s.leases + s.listeners + s.observers + s.timers, 0, label + ' unreleased resources');
  assert.ok(s.sizes.every(([w, h]) => w === 0 && h === 0), label + ' canvas backing ' + JSON.stringify(s.sizes));
}

async function quiet(frame, label, visible = false) {
  console.log('quiescence', label);
  if (!visible) await until(frame, label + ' lease ended', s => s.leases === 0);
  const before = await read(frame);
  if (!visible) released(before, label);
  await settle(frame, label);
  const baseline = await read(frame);
  idle(baseline, label);
  if (!visible) assert.deepEqual(baseline, before, label + ' work during settle');
  const start = performance.now();
  await waitUntil(label + ' quiescence window', async () => {
    assert.deepEqual(await read(frame), baseline, label + ' idle work');
    return performance.now() - start >= M.quiescenceWindowMs;
  }, { intervalMs: M.settlePollMs });
  if (!visible) {
    await advance(frame, 5000);
    assert.deepEqual(await read(frame), before, label + ' past both deadlines');
    await frame.evaluate(() => { delete window.tasksProbe.canvases; });
  }
}

async function remember(frame) {
  await frame.evaluate(() => window.tasksProbe.remember());
  const s = await read(frame);
  assert.equal(s.sizes.length, 6);
  assert.ok(s.sizes.some(([w, h]) => w && h));
  assert.equal(s.leases, 1);
  assert.ok(s.listeners && s.observers);
}

module.exports = { install, read, advance, until, settle, quiet, remember, released };
