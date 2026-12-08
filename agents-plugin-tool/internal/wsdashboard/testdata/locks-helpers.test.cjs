'use strict';
// Pure lock-timeline helpers, the idle timer contract, and the T0 rail-event
// compatibility of a pre-change stream client. Run by TestFrontendLocksNodeSuite.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const assets = path.join(__dirname, '..', 'assets');
const modelSrc = fs.readFileSync(path.join(assets, 'dashboard-locks.js'), 'utf8');
const viewSrc = fs.readFileSync(path.join(assets, 'dashboard-locks-view.js'), 'utf8');
const streamSrc = fs.readFileSync(path.join(assets, 'dashboard-stream.js'), 'utf8');

function extractBlock(src, startRe, endRe) {
  const start = src.search(startRe);
  assert.ok(start >= 0, 'start not found: ' + startRe);
  const rest = src.slice(start);
  const end = rest.search(endRe);
  assert.ok(end >= 0, 'end not found: ' + endRe);
  return rest.slice(0, end);
}

const ctx = vm.createContext({});
vm.runInContext(extractBlock(modelSrc, /\/\/ --- lk pure helpers/, /\/\/ --- end lk pure helpers/), ctx);
const H = 3600000;
const NOW = Date.UTC(2026, 11, 7, 12, 0, 0);

test('pill label is only the active numeric count', () => {
  assert.equal(ctx.lkPillLabel(null), '0');
  assert.equal(ctx.lkPillLabel({ active: 0, remote_active: 0, queued: 0 }), '0');
  assert.equal(ctx.lkPillLabel({ active: 2, remote_active: 1, queued: 3 }), '2');
  assert.equal(ctx.lkPillLabel({ active: 1, remote_active: 0, queued: 2 }), '1');
  assert.match(ctx.lkPillLabel({ active: 2, remote_active: 1, queued: 3 }), /^\d+$/);
});

test('pill state ranks error, warn, active, idle', () => {
  assert.equal(ctx.lkPillState(null), 'idle');
  assert.equal(ctx.lkPillState({ error: 'x', summary: { active: 1 } }), 'error');
  assert.equal(ctx.lkPillState({ summary: { active: 1, queued: 1 } }), 'warn');
  assert.equal(ctx.lkPillState({ summary: { active: 1, has_suspect: true } }), 'warn');
  assert.equal(ctx.lkPillState({ summary: { active: 1, has_fencing: true } }), 'warn');
  assert.equal(ctx.lkPillState({ summary: { active: 1 } }), 'active');
  assert.equal(ctx.lkPillState({ summary: { active: 0 } }), 'idle');
});

test('NOW sits at 75% for every window and the last tick closes the 1/4 runway', () => {
  for (const hours of ctx.LK_HOURS) {
    const b = ctx.lkBounds(NOW, hours, 0);
    assert.equal(ctx.lkPct(NOW, b), 75, hours + 'h NOW');
    assert.equal(ctx.lkPct(b.viewStart, b), 0);
    assert.equal(b.trackEnd - b.viewEnd, hours * H / 3, hours + 'h runway is a third of the window');
    const ticks = ctx.lkTicks(b, hours);
    assert.equal(ticks[ticks.length - 1].pct, 100);
    assert.ok(ticks[0].start && ticks[ticks.length - 1].end);
    const now = ticks.filter(t => t.rel === 'NOW');
    assert.equal(now.length, 1, hours + 'h single NOW tick');
    assert.equal(now[0].pct, 75);
  }
  const b9 = ctx.lkBounds(NOW, 9, 0);
  assert.deepEqual(Array.from(ctx.lkTicks(b9, 9), t => t.rel), ['-9h', '-6h', '-3h', 'NOW', '+1h', '+2h', '+3h']);
  assert.deepEqual(Array.from(ctx.lkTicks(b9, 9), t => t.future), [false, false, false, false, true, true, true]);
});

test('panning steps a third of the window and clamps to 0..24h', () => {
  assert.equal(ctx.lkPan(0, 9, 1), 3 * H);
  assert.equal(ctx.lkPan(0, 9, -1), 0);
  assert.equal(ctx.lkPan(23 * H, 9, 1), 24 * H);
  const b = ctx.lkBounds(NOW, 9, 3 * H);
  assert.equal(b.viewEnd, NOW - 3 * H);
  assert.ok(ctx.lkPct(NOW, b) > 75);
});

test('a running bar starts exactly at its startTime and its label runs past NOW', () => {
  for (const hours of ctx.LK_HOURS) {
    const b = ctx.lkBounds(NOW, hours, 0);
    for (const ago of [0.01, 0.2, 0.6]) {
      const started = NOW - ago * hours * H;
      const g = ctx.lkRunGeom(started, b);
      assert.equal(g.left, ctx.lkPct(started, b), hours + 'h left equals startTime position');
      assert.ok(g.tail && g.left + g.width > 75, 'label extends past NOW');
      assert.ok(g.clipped === false);
      assert.ok(Math.abs(g.split - (75 - g.left) / g.width * 100) < 1e-9, 'solid part ends at NOW');
    }
  }
  const b = ctx.lkBounds(NOW, 1, 0);
  const old = ctx.lkRunGeom(NOW - 5 * H, b);
  assert.equal(old.left, 0);
  assert.equal(old.clipped, true);
  const skew = ctx.lkRunGeom(NOW + 60000, b);
  assert.equal(skew.left, 75, 'a start reported after NOW is held at NOW');
});

test('clock and duration formatting', () => {
  assert.equal(ctx.lkHMS(3725), '1:02:05');
  assert.equal(ctx.lkHMS(-4), '0:00:00');
  assert.equal(ctx.lkMMSS(65), '01:05');
  assert.equal(ctx.lkMMSS(3725), '1:02:05');
  assert.equal(ctx.lkDur(500), '1s');
  assert.equal(ctx.lkDur(90000), '1m30s');
  assert.equal(ctx.lkDur(120000), '2m');
  assert.equal(ctx.lkDur(2 * H + 5 * 60000), '2h05m');
  assert.equal(ctx.lkSec(2999), 2);
  assert.equal(ctx.lkRel(10000), 'NOW');
  assert.equal(ctx.lkRel(-90 * 60000), '+1.5h');
  assert.equal(ctx.lkRel(20 * 60000), '-20m');
});

test('filters and search', () => {
  const run = { host_id: 'builder', command: 'go test ./...', slot: 'heavy', session_address: 'proj/main/impl' };
  const pass = { host_id: 'local', command: 'make', outcome: 'pass', exit_code: 0 };
  const tmo = { host_id: 'local', command: 'make', outcome: 'timeout', exit_code: 124, session_address: 'proj/main/impl' };
  assert.equal(ctx.lkMatch('all', '', 'active', run), true);
  assert.equal(ctx.lkMatch('running', '', 'active', run), true);
  assert.equal(ctx.lkMatch('running', '', 'history', pass), false);
  assert.equal(ctx.lkMatch('queued', '', 'queued', run), true);
  assert.equal(ctx.lkMatch('pass', '', 'history', pass), true);
  assert.equal(ctx.lkMatch('fail', '', 'history', tmo), true, 'fail includes timeout');
  assert.equal(ctx.lkMatch('fail', '', 'history', pass), false);
  assert.equal(ctx.lkMatch('fenced', '', 'history', pass), false);
  assert.equal(ctx.lkMatch('all', 'BUILDER', 'active', run, 'builder'), true);
  assert.equal(ctx.lkMatch('all', 'exit 124', 'history', tmo), true);
  assert.equal(ctx.lkMatch('all', 'proj/main', 'active', run), true);
  assert.equal(ctx.lkMatch('all', 'proj/main', 'history', tmo), false, 'history never matches a session address');
  const w2 = { host_id: 'builder', command: 'go test', slot: 'multi#0', lane: 'multi', priority: 'user', exclusive: true, job_breakaway: true, notice: 'QoS fallback applied' };
  assert.equal(ctx.lkMatch('all', 'multi', 'active', w2), true);
  assert.equal(ctx.lkMatch('all', 'user', 'active', w2), true);
  assert.equal(ctx.lkMatch('all', 'exclusive', 'active', w2), true);
  assert.equal(ctx.lkMatch('all', 'breakaway', 'active', w2), true);
  assert.equal(ctx.lkMatch('all', 'qos fallback', 'active', w2), true);
  assert.equal(ctx.lkMatch('all', 'exclusive', 'active', run), false);
});

test('status, exit and queue helpers', () => {
  assert.equal(ctx.lkStatusCls('history', { outcome: 'fenced' }), 'fenced');
  assert.equal(ctx.lkStatusCls('queued', {}), 'queued');
  assert.equal(ctx.lkStatusCls('active', { suspected: true, state: 'running' }), 'suspect');
  assert.equal(ctx.lkStatusCls('active', { state: 'fetching' }), 'fetching');
  const v = { queued: [
    { attempt_id: 'b', host_id: 'builder', queue_position: 2, enqueued_at: 5 },
    { attempt_id: 'a', host_id: 'builder', queue_position: 1, enqueued_at: 9 },
    { attempt_id: 'c', host_id: 'local', queue_position: 1, enqueued_at: 1 },
  ] };
  const q = ctx.lkHostQueued(v, 'builder');
  assert.deepEqual(Array.from(q, x => x.attempt_id), ['a', 'b']);
  assert.equal(ctx.lkOldest(q), 5);
  assert.equal(ctx.lkOldest([]), 0);
});

test('idle: the only timer is the 1s interval gated on open and visible', () => {
  for (const src of [modelSrc, viewSrc]) {
    assert.doesNotMatch(src, /requestAnimationFrame/);
    assert.doesNotMatch(src, /setTimeout/);
  }
  assert.doesNotMatch(viewSrc, /setInterval/);
  assert.equal(modelSrc.match(/setInterval\(/g).length, 1);
  const sync = extractBlock(modelSrc, /  function lkTimerSync\(\)/, /\n  function lkTick\(/);
  assert.match(sync, /setInterval\(/);
  const calls = [];
  const env = vm.createContext({
    lk: { open: false, timer: 0 }, lkTick() {}, document: { hidden: false },
    setInterval(fn, ms) { calls.push(['set', ms]); return 7; },
    clearInterval(id) { calls.push(['clear', id]); },
  });
  vm.runInContext(sync, env);
  vm.runInContext('lkTimerSync()', env);
  assert.deepEqual(calls, [], 'closed modal starts no timer');
  vm.runInContext('lk.open = true; document.hidden = true; lkTimerSync()', env);
  assert.deepEqual(calls, [], 'hidden page starts no timer');
  vm.runInContext('document.hidden = false; lkTimerSync(); lkTimerSync()', env);
  assert.deepEqual(calls, [['set', 1000]]);
  vm.runInContext('document.hidden = true; lkTimerSync()', env);
  assert.deepEqual(calls, [['set', 1000], ['clear', 7]]);
  vm.runInContext('document.hidden = false; lkTimerSync(); lk.open = false; lkTimerSync()', env);
  assert.deepEqual(calls.slice(2), [['set', 1000], ['clear', 7]]);
  assert.equal(env.lk.timer, 0);
});

test('history timeout badge and exit chip follow outcome rather than exit 124', () => {
  const viewCtx = vm.createContext({ lkT: k => k });
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  const tr = k => (k === 'js.lk.exit124' ? 'exit 124 (timeout)' : k);
  assert.equal(viewCtx.lkIsTimeout({ outcome: 'timeout', exit_code: 124 }), true);
  assert.equal(viewCtx.lkIsTimeout({ outcome: 'fail', exit_code: 124 }), false);
  assert.deepEqual({ ...viewCtx.lkInspExit({ outcome: 'timeout', exit_code: 124 }, tr) }, { text: 'exit 124 (timeout)', cls: 'lk-exit-chip is-124' });
  assert.deepEqual({ ...viewCtx.lkInspExit({ outcome: 'fail', exit_code: 124 }, tr) }, { text: 'exit 124', cls: 'lk-exit-chip is-fail' });
  assert.deepEqual({ ...viewCtx.lkInspExit({ outcome: 'pass', exit_code: 0 }, tr) }, { text: 'exit 0', cls: 'lk-exit-chip is-ok' });
  assert.deepEqual({ ...viewCtx.lkInspExit({ outcome: 'fenced', exit_code: null, signal: 'SIGKILL' }, tr) }, { text: 'exit - · SIGKILL', cls: 'lk-exit-chip is-fail' });
});

test('multi-slot labels, placement strings, and exclusive sibling coverage', () => {
  const viewCtx = vm.createContext({ lkT: k => k });
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  // Capacity 1 preserves exact Wave 1 labels and placement.
  assert.equal(viewCtx.lkSlotLabel({ key: 'heavy', lane: 'heavy', capacity: 1 }), 'heavy');
  assert.equal(viewCtx.lkItemPlace({ slot: 'heavy', lane: 'heavy', capacity: 1 }, 'builder'), 'builder · heavy');
  // Multi-slot formats lane · #N and exclusive spans #0–#(N-1).
  assert.equal(viewCtx.lkSlotLabel({ key: 'multi#0', lane: 'multi', slot_index: 0, capacity: 3 }), 'multi · #0');
  assert.equal(viewCtx.lkItemPlace({ slot: 'multi#1', lane: 'multi', slot_index: 1, capacity: 3 }, 'builder'), 'builder · multi · #1');
  assert.equal(viewCtx.lkItemPlace({ slot: 'excl#0', lane: 'excl', slot_index: 0, slots: [0, 1], capacity: 2, exclusive: true }, 'builder'), 'builder · excl · #0–#1');
  // Exclusive coverage applies only to sibling multi-slot rows of the same lane.
  const excl = { lane: 'excl', slot: 'excl#0', slots: [0, 1], exclusive: true };
  assert.equal(viewCtx.lkExclCovers(excl, { key: 'excl#0', lane: 'excl', slot_index: 0, capacity: 2 }), false, 'primary row renders the main bar');
  assert.equal(viewCtx.lkExclCovers(excl, { key: 'excl#1', lane: 'excl', slot_index: 1, capacity: 2 }), true, 'sibling row renders the exclusive span');
  assert.equal(viewCtx.lkExclCovers(excl, { key: 'other#1', lane: 'other', slot_index: 1, capacity: 2 }), false, 'other lane is unaffected');
  assert.equal(viewCtx.lkExclCovers({ lane: 'excl', slot: 'excl#0', slots: [0], exclusive: false }, { key: 'excl#1', lane: 'excl', slot_index: 1, capacity: 2 }), false);
});

test('worker path stem labels replace commands on collapsed surfaces', () => {
  const viewCtx = vm.createContext({});
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  const ctxOf = c => ({ ...viewCtx.lkCwdContext(c) });
  assert.deepEqual(ctxOf('D:\\Workspace\\Repos\\.ws-worktrees\\devenv\\chowder-pectin-wince\\'), { stem: 'chowder-pectin-wince', repo: 'devenv', subdir: '' });
  assert.deepEqual(ctxOf('D:/Workspace/Repos/.ws-worktrees/devenv/chowder-pectin-wince/agents-plugin-tool/internal'), { stem: 'chowder-pectin-wince', repo: 'devenv', subdir: 'agents-plugin-tool/internal' });
  assert.equal(viewCtx.lkCwdStem('D:\\Workspace\\Repos\\devenv'), 'devenv');
  assert.deepEqual(ctxOf('/home/u/devenv/src'), { stem: 'devenv', repo: '', subdir: 'src' });
  assert.equal(viewCtx.lkCwdStem(''), '');
  const tr = k => (k === 'js.lk.external' ? 'external' : k);
  assert.equal(viewCtx.lkItemStem({ cwd: 'C:\\w\\proj' }, tr), 'proj');
  assert.equal(viewCtx.lkItemStem({ session_address: 's/1', owner: 'o' }, tr), 's/1');
  assert.equal(viewCtx.lkItemStem({ external: true, owner: 'o' }, tr), 'external');
  assert.equal(viewCtx.lkItemStem({ owner: 'o', lane: 'heavy' }, tr), 'o');
  assert.equal(viewCtx.lkItemStem({ lane: 'heavy' }, tr), 'heavy');
  assert.equal(viewCtx.lkItemSub({ cwd: 'D:/r/.ws-worktrees/devenv/wt/sub', session_address: 'claude-1' }, tr), 'claude-1 · devenv · sub');
  assert.equal(viewCtx.lkItemSub({ cwd: 'D:/r/devenv', owner: 'abc', lane: 'heavy' }, tr), 'heavy');
  assert.equal(viewCtx.lkItemSub({ session_address: 's/1', owner: 'o' }, tr), 'o');
});

test('session_path drives compact lead labels and the full hover/inspector chain', () => {
  const viewCtx = vm.createContext({});
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  const tr = k => (k === 'js.lk.external' ? 'external' : k);
  const cwd = 'D:/r/.ws-worktrees/devenv/wt-a/internal';
  const lead = { cwd, session_path: { root_dir: 'devenv', branch: 'impl/x', lead_label: 'Lead A' } };
  const deep = { cwd, session_path: { root_dir: 'devenv', branch: 'impl/x', lead_label: 'Lead A', subagents: ['child', 'grand'] } };
  assert.equal(viewCtx.lkSessionLeadLabel(lead, tr), 'devenv / impl/x / Lead A');
  assert.equal(viewCtx.lkSessionFullChain(lead, tr), 'devenv / impl/x / Lead A');
  assert.equal(viewCtx.lkSessionLeadLabel(deep, tr), 'devenv / impl/x / Lead A', 'compact stops at the lead');
  assert.equal(viewCtx.lkSessionFullChain(deep, tr), 'devenv / impl/x / Lead A / child / grand');
  // Empty segments (detached HEAD, unlabeled) are omitted without stray separators.
  const detached = { session_path: { root_dir: 'devenv', lead_label: 'Lead D', subagents: ['', 'c'] } };
  assert.equal(viewCtx.lkSessionLeadLabel(detached, tr), 'devenv / Lead D');
  assert.equal(viewCtx.lkSessionFullChain(detached, tr), 'devenv / Lead D / c');
  // Without session_path (external, evicted history, older payloads) the stem is used.
  assert.equal(viewCtx.lkSessionLeadLabel({ cwd }, tr), 'wt-a');
  assert.equal(viewCtx.lkSessionFullChain({ cwd }, tr), 'wt-a');
  assert.equal(viewCtx.lkSessionLeadLabel({ external: true }, tr), 'external');
  assert.equal(viewCtx.lkSessionLeadLabel({ cwd, session_path: {} }, tr), 'wt-a');
  // The sub line only adds what the identity line lacks.
  assert.equal(viewCtx.lkItemSub(lead, tr), 'wt-a · internal');
  assert.equal(viewCtx.lkItemSub(deep, tr), 'wt-a · internal · +2');
  assert.equal(viewCtx.lkItemSub({ cwd: 'D:/r/devenv', session_path: { root_dir: 'devenv', lead_label: 'L' } }, tr), '');
});

test('lkMatch searches session_path on every list', () => {
  const it = { host_id: 'local', command: 'make', session_path: { root_dir: 'devenv', branch: 'impl/feature-x', lead_label: 'Lead A', subagents: ['reviewer-1'] } };
  ['active', 'queued', 'history'].forEach(kind => {
    ['devenv', 'feature-x', 'lead a', 'reviewer-1'].forEach(q => assert.equal(ctx.lkMatch('all', q, kind, it), true, kind + ' ' + q));
    assert.equal(ctx.lkMatch('all', 'nope', kind, it), false);
  });
  assert.equal(ctx.lkMatch('all', 'zzz', 'active', { host_id: 'local', command: 'x' }), false, 'absent session_path is harmless');
});

test('inspector strips shell wrappers from the displayed command only', () => {
  const viewCtx = vm.createContext({});
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  assert.equal(viewCtx.lkCmdDisplay('C:\\Program Files\\Git\\usr\\bin\\bash.exe -c export _=1; go test ./...'), 'export _=1; go test ./...');
  assert.equal(viewCtx.lkCmdDisplay('"C:\\Program Files\\Git\\bin\\bash.exe" -lc "make test"'), 'make test');
  assert.equal(viewCtx.lkCmdDisplay("/usr/bin/bash -c 'echo hi'"), 'echo hi');
  assert.equal(viewCtx.lkCmdDisplay('bash -c ls'), 'ls');
  assert.equal(viewCtx.lkCmdDisplay('go test ./...'), 'go test ./...');
  assert.equal(viewCtx.lkCmdDisplay('cd /x && /bin/bash -c y'), 'cd /x && /bin/bash -c y');
  assert.equal(viewCtx.lkCmdDisplay(''), '');
});

// T0: a client built before the locks event existed has no events.locks entry.
// The dispatch guard must drop the frame without calling or throwing.
test('T0: a pre-change stream client ignores the locks event', () => {
  const dispatch = extractBlock(streamSrc, /        var fn = on\.events && Object\.prototype\.hasOwnProperty\.call/, /\n      \} finally \{/);
  const events = extractBlock(streamSrc, /      events: \{ assets: onAssets/, /\n/);
  assert.match(events, /\blocks: onLocks\b/);
  const calls = [];
  // The pre-change map: every handler except locks.
  const preEvents = {};
  for (const m of events.matchAll(/(?:"([a-z-]+)"|([a-zA-Z]+)): (on[A-Za-z]+)/g)) {
    const name = m[1] || m[2];
    if (name !== 'locks') preEvents[name] = d => calls.push([name, d]);
  }
  assert.ok(!('locks' in preEvents) && 'execjobs' in preEvents);
  const run = vm.compileFunction(dispatch, ['on', 'm', 'flushRegionApplies']);
  const frame = JSON.parse('{"event":"locks","data":{"rev":4,"held":1,"live":1,"queued":0,"remote":0}}');
  assert.doesNotThrow(() => run({ events: preEvents }, frame, () => {}));
  assert.deepEqual(calls, []);
  // Inherited names are not handlers either.
  assert.doesNotThrow(() => run({ events: preEvents }, { event: 'toString', data: {} }, () => {}));
  assert.deepEqual(calls, []);
  run({ events: preEvents }, { event: 'execjobs', data: 1 }, () => {});
  assert.deepEqual(calls, [['execjobs', 1]]);
});
