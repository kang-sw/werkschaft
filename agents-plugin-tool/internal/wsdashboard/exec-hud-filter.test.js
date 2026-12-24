const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const assets = path.join(__dirname, 'assets');
const schedulerSource = require('./testdata/scheduler-source.cjs');
const hudSrc = readAssetSource('wsdashboard', 'dashboard-exec-hud.js');
const peekSrc = readAssetSource('wsdashboard', 'dashboard-exec-hud-peek.js');
// The adapters read the job list through the owner model (WsExecHudModel, the
// generated classic bundle of frontend/src/exec-hud-model.ts): the harness
// loads the real one.
const modelSrc = fs.readFileSync(path.join(assets, 'generated', 'exec-hud-model-classic.mjs'), 'utf8');

function extractBlock(src, startRe, endRe) {
  const start = src.search(startRe);
  assert.ok(start >= 0, 'start not found: ' + startRe);
  const rest = src.slice(start);
  const end = rest.search(endRe);
  assert.ok(end >= 0, 'end not found: ' + endRe);
  return rest.slice(0, end);
}

const helpersBlock = extractBlock(hudSrc, /  function xhStopFlag\(j\)/, /\n  function xhOwnerLabel\(/);
const scheduleBlock = extractBlock(hudSrc, /  function xhSchedule\(vis, now\)/, /\n  \/\/ layout decides/);
const layoutNowBlock = extractBlock(hudSrc, /  function xhLayoutNow\(\)/, /\n  \/\/ The group is a toolbar/);
const peekJobsBlock = extractBlock(peekSrc, /  function xhPeekJobs\(\)/, /\n  function xhOpenPeek\(/);

function makeNode(tag, cls) {
  const classes = new Set((cls || '').split(/\s+/).filter(Boolean));
  const attrs = Object.create(null);
  return {
    tag,
    hidden: false,
    textContent: '',
    offsetWidth: 40,
    clientWidth: 600,
    scrollWidth: 40,
    children: [],
    get firstChild() { return this.children[0] || null; },
    get className() { return [...classes].join(' '); },
    set className(v) { classes.clear(); String(v || '').split(/\s+/).filter(Boolean).forEach(c => classes.add(c)); },
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      contains(c) { return classes.has(c); }
    },
    appendChild(child) { this.children.push(child); return child; },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return attrs[k] || null; }
  };
}

function createHarness(initial = {}) {
  const timers = { intervals: new Map(), timeouts: new Map(), nextId: 1 };
  const xhGroup = makeNode('span', 'xgroup');
  const xhMore = makeNode('button', 'xmore');
  const xhAgg = makeNode('button', 'xchip xagg');
  const composer = makeNode('div', 'composer');
  composer.querySelector = () => ({ clientWidth: 600 });
  const ctx = {
    XH_PIN_MS: 10000,
    XH_FADE_MS: 12000,
    XH_NARROW_PX: 320,
    XH_GAP: 6,
    xhJobs: initial.jobs || [],
    xhStopping: initial.stopping || Object.create(null),
    xhDismissed: initial.dismissed || Object.create(null),
    xhHidden: 0,
    xhVis: [],
    xhSlots: [],
    xhShown: [],
    xhFolded: [],
    xhGroup,
    xhMore,
    xhAgg,
    xhTip: null,
    xhTick: 0,
    xhFadeTimer: 0,
    xhPk: Object.assign({ open: false, id: '' }, initial.pk || {}),
    composer,
    doc: { hidden: false },
    window: {
      getComputedStyle: () => ({ paddingLeft: '0', borderLeftWidth: '0', borderRightWidth: '0' }),
      requestAnimationFrame: () => 1,
      cancelAnimationFrame: () => {}
    },
    requestAnimationFrame: () => 1,
    cancelAnimationFrame: () => {},
    $: () => null,
    wsT: (k, a) => (a === undefined ? k : k + ':' + a),
    xhEl: (tag, cls, text) => { const n = makeNode(tag, cls); if (text != null) n.textContent = text; return n; },
    xhWorst: () => null,
    xhNode: () => makeNode('span', 'xnode'),
    xhRove: () => {},
    xhRender: () => {},
    setInterval(fn, ms) { const id = timers.nextId++; timers.intervals.set(id, { fn, ms }); return id; },
    clearInterval(id) { timers.intervals.delete(id); },
    setTimeout(fn, ms) { const id = timers.nextId++; timers.timeouts.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.timeouts.delete(id); }
  };
  vm.createContext(ctx);
  vm.runInContext(schedulerSource(), ctx);
  vm.runInContext(modelSrc, ctx);
  ctx.XHM = ctx.window.WsExecHudModel;
  ctx.xoModel = seedModel(ctx.XHM, initial);
  ctx.xhStrip = null;
  ctx.xhNow = 0;
  ctx.xhFoldN = 0;
  ctx.xhMoreW = 0;
  ctx.xhMoreWKey = '';
  ctx.xhAggW = 0;
  ctx.xhCompactW = 0;
  ctx.xhAggWKey = '';
  ctx.xhAggBuiltKey = '';
  ctx.xhLastDecision = '';
  ctx.xhPendingHeld = null;
  ctx.xhPendingHeldFrom = null;
  ctx.xhTipFollowPending = false;
  ctx.XH_MAX_CHIPS = 12;
  vm.runInContext(helpersBlock + '\n' + scheduleBlock + '\n' + layoutNowBlock + '\n' + peekJobsBlock, ctx);
  return { ctx, timers };
}

// seedModel builds the owner model the fixtures describe: their jobs as one
// reset list, their stops in flight (a stop is marked on a running job, so a
// stopping ID without a job gets a running row), and their dismissals.
function seedModel(XHM, initial) {
  const jobs = (initial.jobs || []).slice();
  const stopping = initial.stopping || {};
  for (const id of Object.keys(stopping)) {
    if (!jobs.some(j => j.id === id)) jobs.push({ id, state: 'running', origin: 'user', started_at: 0 });
  }
  const m = XHM.createModel({ scope: 'owner', now: () => 200000, dismissed: Object.keys(initial.dismissed || {}) });
  const tok = m.issueList();
  const u = m.applyList(tok, 200, {
    cursor: 'c1', reset: true, upserts: jobs, removed: [], can_control: true,
    self_running: 0, descendant_running: 0, total_running: 0, total_finished: 0
  });
  assert.equal(u.accepted, true, 'seed list accepted');
  for (const id of Object.keys(stopping)) if (stopping[id]) m.setStopping(id, true);
  return m;
}

test('xhSkipSyncAgent filters only ended non-attention synchronous agent jobs', () => {
  const { ctx } = createHarness({ stopping: { stopping_sync: true } });
  const cases = [
    // Skipped (ended, non-attention, agent, not async)
    [{ id: 's_ok', state: 'exited', exit_code: 0, origin: 'agent' }, true],
    [{ id: 's_ok_false', state: 'exited', exit_code: 0, origin: 'agent', async: false }, true],
    [{ id: 's_stop', state: 'stopped', origin: 'agent' }, true],
    [{ id: 's_stop_user_sent', state: 'stopped', origin: 'agent', stopped_by_user: true, stop_notice: 'sent' }, true],

    // Kept: running / stopping
    [{ id: 'r_sync', state: 'running', origin: 'agent' }, false],
    [{ id: 'stopping_sync', state: 'running', origin: 'agent' }, false],

    // Kept: attention states even when sync agent
    [{ id: 'f_exit', state: 'exited', exit_code: 1, origin: 'agent' }, false],
    [{ id: 'f_sig', state: 'exited', exit_code: 0, signal: 9, origin: 'agent' }, false],
    [{ id: 'f_nostart', state: 'failed', origin: 'agent' }, false],
    [{ id: 'f_lost', state: 'lost', origin: 'agent' }, false],
    [{ id: 'f_notice_fail', state: 'stopped', origin: 'agent', stopped_by_user: true, stop_notice: 'failed' }, false],
    [{ id: 'f_notice_closed', state: 'stopped', origin: 'agent', stopped_by_user: true, stop_notice: 'closed' }, false],

    // Kept: async agent jobs
    [{ id: 'a_ok', state: 'exited', exit_code: 0, origin: 'agent', async: true }, false],
    [{ id: 'a_stop', state: 'stopped', origin: 'agent', async: true }, false],

    // Kept: all user `!` jobs
    [{ id: 'u_ok', state: 'exited', exit_code: 0, origin: 'user' }, false],
    [{ id: 'u_stop', state: 'stopped', origin: 'user' }, false],
    [{ id: 'u_run', state: 'running', origin: 'user' }, false]
  ];
  for (const [job, want] of cases) {
    assert.equal(ctx.xhSkipSyncAgent(job), want, 'job ' + job.id);
  }
});

// The owner strip lists only the user's own `!` jobs: agent execs of any kind
// live in the background popover (subtree scope) and never reach these readers.
test('xhVisible lists only user jobs: running first, then ended attention; a normal end leaves at once', () => {
  const now = 200000;
  const { ctx } = createHarness({
    jobs: [
      { id: 'sync_ok_recent', state: 'exited', exit_code: 0, origin: 'agent', started_at: now - 3000, ended_at: now - 1000 },
      { id: 'sync_run', state: 'running', origin: 'agent', started_at: now - 5000 },
      { id: 'sync_fail', state: 'exited', exit_code: 2, origin: 'agent', started_at: now - 50000, ended_at: now - 40000 },
      { id: 'async_ok_recent', state: 'exited', exit_code: 0, origin: 'agent', async: true, started_at: now - 3000, ended_at: now - 1000 },
      { id: 'user_fail', state: 'exited', exit_code: 1, origin: 'user', started_at: now - 2000, ended_at: now - 100 },
      { id: 'user_run_new', state: 'running', origin: 'user', started_at: now - 1000 },
      { id: 'user_run_old', state: 'running', origin: 'user', started_at: now - 9000 },
      { id: 'user_ok_recent', state: 'exited', exit_code: 0, origin: 'user', started_at: now - 2500, ended_at: now - 500 },
      { id: 'user_ok_old', state: 'exited', exit_code: 0, origin: 'user', started_at: now - 50000, ended_at: now - 40000 }
    ]
  });

  const vis = Array.from(ctx.xhVisible(now), j => j.id);
  assert.deepEqual(vis, ['user_run_old', 'user_run_new', 'user_fail']);
  assert.equal(ctx.xhHidden, 0, 'no quiet "ended N" history');
});

test('xhSchedule sets no fade timer for normally ended jobs', () => {
  const now = 200000;
  const { ctx, timers } = createHarness({
    jobs: [
      { id: 'user_ok', state: 'exited', exit_code: 0, origin: 'user', started_at: now - 2000, ended_at: now - 500 },
      { id: 'async_ok', state: 'exited', exit_code: 0, origin: 'agent', async: true, started_at: now - 2000, ended_at: now - 500 }
    ]
  });
  ctx.xhSchedule(ctx.xhVisible(now), now);
  assert.equal(timers.timeouts.size, 0, 'no pin/fade retention');
  assert.equal(timers.intervals.size, 0);
});

test('xhLayoutNow hides the strip when no user job is running or needs attention', () => {
  const now = 200000;
  const { ctx, timers } = createHarness({
    jobs: [
      { id: 'sync_ok', state: 'exited', exit_code: 0, origin: 'agent', started_at: now - 50000, ended_at: now - 40000 },
      { id: 'agent_run', state: 'running', origin: 'agent', started_at: now - 5000 },
      { id: 'user_ok', state: 'exited', exit_code: 0, origin: 'user', started_at: now - 50000, ended_at: now - 40000 }
    ]
  });
  ctx.xhVis = ctx.xhVisible(now);
  ctx.xhLayoutNow();
  ctx.wsLayoutFlush();
  assert.equal(timers.timeouts.size, 0, 'scheduled layout write emits no uncaught scheduler exceptions');
  assert.equal(ctx.xhGroup.hidden, true, 'no quiet pill');
  assert.equal(ctx.xhFolded.length, 0);
});

test('xhPeekJobs lists only user jobs', () => {
  const jobs = [
    { id: 'sync_ok', state: 'exited', exit_code: 0, origin: 'agent', started_at: 10 },
    { id: 'sync_run', state: 'running', origin: 'agent', started_at: 20 },
    { id: 'async_ok', state: 'exited', exit_code: 0, origin: 'agent', async: true, started_at: 40 },
    { id: 'user_ok', state: 'exited', exit_code: 0, origin: 'user', started_at: 50 },
    { id: 'user_run', state: 'running', origin: 'user', started_at: 60 }
  ];
  const { ctx } = createHarness({ jobs });
  assert.deepEqual(Array.from(ctx.xhPeekJobs(), j => j.id), ['user_ok', 'user_run']);
});
