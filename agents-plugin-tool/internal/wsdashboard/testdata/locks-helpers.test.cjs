'use strict';
// Pure lock-timeline helpers, the idle timer contract, and the T0 rail-event
// compatibility of a pre-change stream client. Run by TestFrontendLocksNodeSuite.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const assets = path.join(__dirname, '..', 'assets');
const modelSrc = fs.readFileSync(path.join(assets, 'dashboard-locks.js'), 'utf8');
const viewSrc = ['dashboard-locks-view.js', 'dashboard-locks-telemetry.js', 'dashboard-locks-timeline.js']
  .map(f => fs.readFileSync(path.join(assets, f), 'utf8')).join('');
const streamSrc = readAssetSource('wsdashboard', 'dashboard-stream.js');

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

test('pill label is only the local numeric count (active minus remote)', () => {
  assert.equal(ctx.lkPillLabel(null), '0');
  assert.equal(ctx.lkPillLabel({ active: 0, remote_active: 0, queued: 0 }), '0');
  assert.equal(ctx.lkPillLabel({ active: 2, remote_active: 1, queued: 3 }), '1');
  assert.equal(ctx.lkPillLabel({ active: 1, remote_active: 0, queued: 2 }), '1');
  assert.equal(ctx.lkPillLabel({ active: 2, remote_active: 2 }), '0');
  assert.equal(ctx.lkPillLabel({ active: 1, remote_active: 5 }), '0', 'never negative');
  assert.match(ctx.lkPillLabel({ active: 2, remote_active: 1, queued: 3 }), /^\d+$/);
});

test('pill split: local = active - remote, queued split by host_id, flags and state', () => {
  const idle = ctx.lkPillSplit(null);
  assert.deepEqual({ ...idle }, { local: 0, remote: 0, ql: 0, qr: 0, queued: 0, suspect: false, fencing: false, state: 'idle' });
  const mixed = ctx.lkPillSplit({
    summary: { active: 3, remote_active: 2, queued: 3, has_suspect: true },
    queued: [{ host_id: 'local' }, { host_id: 'w5090' }, { host_id: 'w5090' }],
  });
  assert.equal(mixed.local, 1);
  assert.equal(mixed.remote, 2);
  assert.equal(mixed.ql, 1);
  assert.equal(mixed.qr, 2);
  assert.equal(mixed.queued, 3);
  assert.equal(mixed.suspect, true);
  assert.equal(mixed.state, 'warn');
  // Remote can never exceed active, and the queued halves always sum to the summary count.
  const skew = ctx.lkPillSplit({ summary: { active: 1, remote_active: 4, queued: 1 }, queued: [{ host_id: 'local' }, { host_id: 'local' }] });
  assert.equal(skew.remote, 1);
  assert.equal(skew.local, 0);
  assert.equal(skew.ql + skew.qr, 1);
  const fencing = ctx.lkPillSplit({ summary: { active: 1, has_fencing: true } });
  assert.equal(fencing.fencing, true);
  assert.equal(fencing.state, 'warn');
  assert.equal(ctx.lkPillSplit({ summary: { active: 1 } }).state, 'active');
});

test('detail panel helpers: worktree path shortening and session-jump eligibility', () => {
  const viewCtx = vm.createContext({ lkT: k => k });
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  assert.equal(viewCtx.lkShortPath('D:\\Workspace\\Repos\\devenv'), '…/Repos/devenv');
  assert.equal(viewCtx.lkShortPath('/home/u/ws/repo/'), '…/ws/repo');
  assert.equal(viewCtx.lkShortPath('/srv/repo'), '/srv/repo', 'two segments or fewer stay whole');
  assert.equal(viewCtx.lkShortPath(''), '');
  assert.equal(viewCtx.lkCanJump({ owner: 'sess-1' }), true);
  assert.equal(viewCtx.lkCanJump({ owner: 'sess-1', external: true }), false);
  assert.equal(viewCtx.lkCanJump({ external: false }), false);
  assert.equal(viewCtx.lkCanJump(null), false);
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

const MIN = 60000;
const near = (a, b, eps, msg) => assert.ok(Math.abs(a - b) <= (eps == null ? 1e-6 : eps), (msg || '') + ' ' + a + ' vs ' + b);

test('a live view pins NOW at 75% with a 1/4 runway for any span', () => {
  for (const span of [2 * MIN, 15 * MIN, H, 9 * H, 24 * H, 48 * H, 168 * H]) {
    const b = ctx.lkView(NOW, span, true, 0);
    near(ctx.lkPct(NOW, b), 75, 1e-9, span + ' NOW');
    near(ctx.lkPct(b.viewStart, b), 0, 1e-9);
    assert.equal(b.viewEnd - b.viewStart, span);
    near(b.viewEnd - NOW, span / 4, 1e-6, 'runway');
    assert.equal(b.follow, true);
  }
  // A live view ignores any stale paused start.
  assert.equal(ctx.lkView(NOW, H, true, NOW - 30 * H).viewStart, NOW - 0.75 * H);
});

test('span clamps to 2 min .. 7 d and presets stay inside', () => {
  assert.equal(ctx.LK_HIST_MS, 168 * H);
  assert.equal(ctx.lkClampSpan(1), 2 * MIN);
  assert.equal(ctx.lkClampSpan(1e15), 168 * H);
  assert.equal(ctx.lkClampSpan(168 * H), 168 * H);
  assert.equal(ctx.lkClampSpan(169 * H), 168 * H);
  assert.equal(ctx.lkClampSpan(NaN), 1 * H);
  assert.equal(ctx.lkClampSpan(), 1 * H);
  assert.equal(ctx.lkView(NOW, 5, true, 0).span, 2 * MIN);
  assert.equal(ctx.lkView(NOW, 1e15, true, 0).span, 168 * H);
  assert.deepEqual(Array.from(ctx.LK_PRESETS), [0.25, 1, 3, 9, 24, 48, 168]);
  for (const h of ctx.LK_PRESETS) assert.equal(ctx.lkClampSpan(h * H), h * H);
});

test('wheel: a discrete notch is one 1.25x step, a smooth pinch is continuous and clamped', () => {
  const f = ctx.lkWheelFactor;
  // Discrete: line/page deltaMode, or >= 48 px in pixel mode.
  assert.equal(f(3, 1), 1.25);
  assert.equal(f(-3, 1), 1 / 1.25);
  assert.equal(f(-1, 2), 1 / 1.25);
  assert.equal(f(100, 0), 1.25, 'a Ctrl+wheel notch');
  assert.equal(f(-120, 0), 1 / 1.25);
  assert.equal(f(48, 0), 1.25, '48 px is already a notch');
  assert.equal(f(-48, 0), 1 / 1.25);
  assert.equal(f(1000, 0), 1.25, 'a notch never scales with the delta');
  // Continuous: exp(dy * sensitivity), clamped per event.
  near(f(5, 0), Math.exp(0.05), 1e-12);
  near(f(-5, 0), Math.exp(-0.05), 1e-12);
  near(f(47, 0), Math.exp(0.3), 1e-12, 'a spike below a notch is clamped');
  near(f(-47, 0), Math.exp(-0.3), 1e-12);
  assert.ok(f(-5, 0) < 1 && f(5, 0) > 1, 'negative deltaY zooms in (span shrinks)');
  assert.equal(f(0, 0), 1);
  assert.equal(f(NaN, 0), 1);
  assert.equal(f(undefined, 1), 1);
});

test('cursor-anchored zoom keeps the instant under the cursor fixed', () => {
  const span = 6 * H, start = NOW - 20 * H;
  for (const frac of [0, 0.1, 0.4, 0.75, 0.9, 1]) {
    for (const factor of [0.5, 0.8, 1 / 1.25, 1.25, 2, 1e-9]) {
      const z = ctx.lkZoomAt(start, span, factor, frac, NOW);
      const before = start + frac * span, after = z.start + frac * z.span;
      near(after, before, 1e-3, 'tCursor frac=' + frac + ' factor=' + factor);
      assert.ok(z.span >= 2 * MIN && z.span <= 168 * H);
    }
  }
  assert.equal(ctx.lkZoomAt(start, span, 1e-9, 0.5, NOW).span, 2 * MIN, 'zooming in bottoms out at 2 min');
  assert.equal(ctx.lkZoomAt(start, span, 1e9, 0.5, NOW).span, 168 * H, 'zooming out tops out at 7 d');
  // A cursor outside the track clamps to the edge fraction.
  assert.deepEqual({ ...ctx.lkZoomAt(start, span, 2, -3, NOW) }, { ...ctx.lkZoomAt(start, span, 2, 0, NOW) });
  assert.deepEqual({ ...ctx.lkZoomAt(start, span, 2, 9, NOW) }, { ...ctx.lkZoomAt(start, span, 2, 1, NOW) });
});

test('panning follows the drag and clamps to 7 d back and the live runway', () => {
  const span = H, live = NOW - 0.75 * span, oldest = NOW - 168 * H - 0.25 * span;
  assert.equal(ctx.lkLiveStart(NOW, span), live);
  assert.equal(ctx.lkOldestStart(NOW, span), oldest);
  // Dragging right 100 px of a 1000 px track moves back 10% of the span.
  near(ctx.lkPanTo(live - H, 100, 1000, span, NOW), live - H - 0.1 * span, 1e-6);
  near(ctx.lkPanTo(live - H, -100, 1000, span, NOW), live - H + 0.1 * span, 1e-6);
  assert.equal(ctx.lkPanTo(live - H, 1e9, 1000, span, NOW), oldest, 'back is capped at 7 d of history plus runway');
  assert.equal(ctx.lkPanTo(live - H, -1e9, 1000, span, NOW), live, 'forward is capped at the live runway');
  assert.equal(ctx.lkPanTo(live, -50, 1000, span, NOW), live, 'live cannot be dragged past NOW');
  assert.equal(ctx.lkPanTo(live, 50, 0, span, NOW), live, 'a zero-width track is inert');
  const b = ctx.lkView(NOW, span, false, NOW - 300 * H);
  assert.equal(b.viewStart, oldest);
  // A paused view 100 h back (beyond the old 48 h cap) now stays put.
  assert.equal(ctx.lkView(NOW, span, false, NOW - 100 * H).viewStart, NOW - 100 * H);
  assert.equal(b.oldest, true);
  assert.equal(b.follow, false);
  // The full 7 d span still fits.
  const wide = ctx.lkView(NOW, 168 * H, false, NOW - 1000 * H);
  assert.equal(wide.viewStart, NOW - 168 * H - 42 * H);
  assert.equal(wide.oldest, true);
  assert.equal(ctx.lkView(NOW, 168 * H, true, 0).viewEnd, NOW + 42 * H);
});

test('a paused view keeps its start while time passes; only live follow moves', () => {
  const start = NOW - 5 * H, span = 3 * H;
  const t0 = ctx.lkView(NOW, span, false, start), t1 = ctx.lkView(NOW + 90 * MIN, span, false, start);
  assert.equal(t0.viewStart, start);
  assert.equal(t1.viewStart, start, 'ticks and re-reads never yank a paused view');
  assert.equal(ctx.lkView(NOW + 90 * MIN, span, true, start).viewStart, NOW + 90 * MIN - 0.75 * span);
  assert.equal(ctx.lkIsLive(ctx.lkLiveStart(NOW, span), span, NOW), true);
  assert.equal(ctx.lkIsLive(ctx.lkLiveStart(NOW, span) - 0.001 * span, span, NOW), true, 'a sliver short of live is live');
  assert.equal(ctx.lkIsLive(ctx.lkLiveStart(NOW, span) - 0.05 * span, span, NOW), false);
});

test('span label is compact', () => {
  assert.equal(ctx.lkSpanLabel(2 * MIN), '2m');
  assert.equal(ctx.lkSpanLabel(150000), '2.5m');
  assert.equal(ctx.lkSpanLabel(15 * MIN), '15m');
  assert.equal(ctx.lkSpanLabel(42 * MIN + 20000), '42m');
  assert.equal(ctx.lkSpanLabel(H), '1h');
  assert.equal(ctx.lkSpanLabel(3.5 * H), '3.5h');
  assert.equal(ctx.lkSpanLabel(9 * H), '9h');
  assert.equal(ctx.lkSpanLabel(48 * H), '48h');
  // Past two days the span reads in days.
  assert.equal(ctx.lkSpanLabel(72 * H), '3d');
  assert.equal(ctx.lkSpanLabel(84 * H), '3.5d');
  assert.equal(ctx.lkSpanLabel(168 * H), '7d');
  assert.equal(ctx.lkSpanLabel(ctx.LK_MAX_SPAN), '7d');
});

test('nice-interval ticks give ~5-8 aligned ticks for any span and width', () => {
  const want = { [2 * MIN]: 15000, [15 * MIN]: 2 * MIN, [H]: 10 * MIN, [6 * H]: H, [48 * H]: 6 * H, [168 * H]: 24 * H };
  for (const span of [2 * MIN, 15 * MIN, H, 6 * H, 48 * H, 168 * H]) {
    const b = ctx.lkView(NOW, span, true, 0), ticks = ctx.lkTicks(b, 1200), iv = ctx.lkNiceInterval(span, 1200);
    assert.equal(iv, want[span], span + ' interval');
    assert.ok(ticks.length >= 5 && ticks.length <= 9, span + ': ' + ticks.length + ' ticks');
    ticks.forEach((t, i) => {
      assert.ok(t.pct > 0 && t.pct < 100, 'inside the track');
      if (i) assert.equal(t.ts - ticks[i - 1].ts, iv, 'even spacing');
      const d = new Date(t.ts);
      if (iv < MIN) assert.equal(d.getSeconds() % (iv / 1000), 0, 'second-aligned');
      if (iv >= MIN) assert.equal(d.getSeconds(), 0, 'minute-aligned in local time');
      if (iv >= H) assert.equal(d.getMinutes(), 0, 'hour-aligned in local time');
      assert.equal(t.start || t.end, false);
    });
    // Labels: HH:MM:SS below a minute, HH:MM otherwise.
    ticks.forEach(t => assert.match(t.label, iv < MIN ? /^\d\d:\d\d:\d\d$/ : /^\d\d:\d\d$/));
    // The day cue marks the first tick of a midnight-crossing view, and each new day.
    const cross = ctx.lkDayKey(b.viewStart) !== ctx.lkDayKey(b.viewEnd);
    assert.equal(!!ticks[0].day, cross, span + ': day cue iff the view crosses midnight');
    if (ticks[0].day) assert.match(ticks[0].day, /^\d\d\/\d\d$/);
    ticks.forEach((t, i) => { if (i && ctx.lkDayKey(t.ts) === ctx.lkDayKey(ticks[i - 1].ts)) assert.equal(t.day, '', 'no cue inside a day'); });
  }
  const long = ctx.lkTicks(ctx.lkView(NOW, 48 * H, true, 0), 1200);
  assert.ok(long.some(t => t.day) && long.filter(t => t.day).length >= 2, 'a 48 h view marks both midnights');
  // Narrow tracks and tiny spans never overlap labels.
  assert.ok(ctx.lkNiceInterval(H, 300) >= 30 * MIN);
  assert.equal(ctx.lkNiceInterval(2 * MIN, 1200), 15000);
  // A 7 d track keeps at most ~8 ticks: one a day, or one every two days when narrow.
  const week = ctx.lkTicks(ctx.lkView(NOW, 168 * H, true, 0), 1200);
  assert.ok(week.length >= 5 && week.length <= 8, '7 d: ' + week.length + ' ticks');
  assert.ok(week.every(t => t.day), 'every day-step tick starts a day and carries its MM/DD cue');
  assert.ok(week.every(t => t.rel === 'NOW' || /^[-+]\d+(\.\d)?[dh]$/.test(t.rel)), 'day-step ticks read in days');
  assert.equal(ctx.lkNiceInterval(168 * H, 600), 48 * H, 'a narrow 7 d track steps two days');
  assert.ok(168 * H / ctx.lkNiceInterval(168 * H, 300) <= 8);
  assert.equal(ctx.lkNiceInterval(1e12, 1200), 48 * H, 'the ladder tops out at 2 d');
  assert.equal(ctx.lkRel(3 * 24 * H, 24 * H), '-3d');
  assert.equal(ctx.lkRel(30 * H, 6 * H), '-30h', 'an hour-scale step keeps hours');
  assert.ok(ctx.lkTicks(ctx.lkView(NOW, 2 * MIN, true, 0), 0).length > 0, 'unknown width falls back');
  // Relative text resolves seconds only on a sub-minute step.
  assert.equal(ctx.lkRel(90000, 15000), '-1m30s');
  assert.equal(ctx.lkRel(45000, 15000), '-45s');
  assert.equal(ctx.lkRel(-20000, 15000), '+20s');
  assert.equal(ctx.lkRel(60000, 15000), '-1m');
  assert.equal(ctx.lkRel(3000, 15000), 'NOW');
  assert.equal(ctx.lkRel(10000), 'NOW');
  assert.equal(ctx.lkRel(20 * MIN, 5 * MIN), '-20m');
  const live = ctx.lkTicks(ctx.lkView(NOW, 2 * MIN, true, 0), 1200);
  assert.ok(live.filter(t => t.rel === 'NOW').length <= 1, 'at most one NOW tick');
  assert.ok(live.every(t => t.future === (t.ts > NOW + 7500)));
});

test('bars cull outside the view and clip at its edges (no edge pile-up)', () => {
  const b = ctx.lkView(NOW, H, false, NOW - 10 * H), vs = b.viewStart, ve = b.viewEnd;
  assert.equal(ctx.lkSpanGeom(vs - 10 * MIN, vs - MIN, b), null, 'fully before');
  assert.equal(ctx.lkSpanGeom(vs - 10 * MIN, vs, b), null, 'ending at the left edge');
  assert.equal(ctx.lkSpanGeom(ve, ve + MIN, b), null, 'starting at the right edge');
  assert.equal(ctx.lkSpanGeom(ve + MIN, ve + 9 * MIN, b), null, 'fully after (the old 96.5% pile-up)');
  assert.equal(ctx.lkSpanGeom(0, 5, b), null, 'no start time');
  const l = ctx.lkSpanGeom(vs - 30 * MIN, vs + 15 * MIN, b);
  assert.equal(l.left, 0);
  near(l.width, 25, 1e-9, 'left clip keeps the visible part');
  const r = ctx.lkSpanGeom(ve - 15 * MIN, ve + 30 * MIN, b);
  near(r.left + r.width, 100, 1e-9);
  near(r.width, 25, 1e-9);
  const over = ctx.lkSpanGeom(vs - H, ve + H, b);
  assert.deepEqual({ ...over }, { left: 0, width: 100 });
  // Widths stay true to durations: a 1 s job is 1/3600 of a 1 h span, no 2% floor.
  const tiny = ctx.lkSpanGeom(vs + 30 * MIN, vs + 30 * MIN + 1000, b);
  near(tiny.left, 50, 1e-9);
  near(tiny.width, 100 / 3600, 1e-9);
  // Near the right edge the CSS 4 px sliver is pulled back inside the track.
  const edge = ctx.lkSpanGeom(ve - 1000, ve - 500, b, 1000);
  near(edge.left + 0.4, 100, 1e-9, 'min 4 px of a 1000 px track');
  assert.equal(ctx.lkSpanGeom(vs + MIN, vs + 2 * MIN, b, 0).left, ctx.lkSpanGeom(vs + MIN, vs + 2 * MIN, b).left);
});

test('a running bar starts exactly at its startTime and its label runs past NOW', () => {
  for (const hours of [1, 3, 9, 24]) {
    const span = hours * H, b = ctx.lkView(NOW, span, true, 0);
    for (const ago of [0.01, 0.2, 0.6]) {
      const started = NOW - ago * span;
      const g = ctx.lkRunGeom(started, b);
      assert.equal(g.left, ctx.lkPct(started, b), hours + 'h left equals startTime position');
      assert.ok(g.tail && g.left + g.width > 75, 'label extends past NOW');
      assert.ok(g.clipped === false);
      assert.ok(Math.abs(g.split - (75 - g.left) / g.width * 100) < 1e-9, 'solid part ends at NOW');
    }
  }
  const b = ctx.lkView(NOW, H, true, 0);
  const old = ctx.lkRunGeom(NOW - 5 * H, b);
  assert.equal(old.left, 0);
  assert.equal(old.clipped, true);
  const skew = ctx.lkRunGeom(NOW + 60000, b);
  near(skew.left, 75, 1e-9, 'a start reported after NOW is held at NOW');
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

test('idle: modal text timer is gated on open and visible; a frame exists only per gesture', () => {
  for (const src of [modelSrc, viewSrc]) assert.doesNotMatch(src, /setTimeout/);
  assert.doesNotMatch(modelSrc, /requestAnimationFrame/);
  assert.doesNotMatch(viewSrc, /setInterval/);
  // The single one-shot frame lives in lkSchedule, never re-arms itself, and
  // nothing but a gesture handler calls it.
  // The only other frame is the momentum coast (lkFlingStart / lkFlingFrame), covered by the gesture tests.
  assert.equal(viewSrc.match(/requestAnimationFrame\(/g).length, 3, 'lkSchedule + the coast start + the coast re-arm');
  assert.equal(viewSrc.match(/requestAnimationFrame\(lkFling/g).length, 2);
  const sched = extractBlock(viewSrc, /  function lkSchedule\(\)/, /\n  function lkCurView\(/);
  const frames = [];
  const fenv = vm.createContext({ lk: { open: true, raf: 0 }, lkRenderTimeline() { fenv.rendered++; }, rendered: 0, requestAnimationFrame(fn) { frames.push(fn); return frames.length; } });
  vm.runInContext(sched, fenv);
  assert.deepEqual(frames, [], 'nothing is scheduled at idle');
  vm.runInContext('lkSchedule(); lkSchedule(); lkSchedule()', fenv);
  assert.equal(frames.length, 1, 'bursts coalesce into one frame');
  frames[0]();
  assert.equal(fenv.rendered, 1);
  assert.equal(frames.length, 1, 'the frame never re-arms');
  assert.equal(fenv.lk.raf, 0);
  vm.runInContext('lkSchedule()', fenv);
  assert.equal(frames.length, 2);
  vm.runInContext('lk.open = false', fenv);
  frames[1]();
  assert.equal(fenv.rendered, 1, 'a closed modal paints nothing');
  const callers = viewSrc.split('\n').filter(l => /lkSchedule\(\)/.test(l) && !/function lkSchedule/.test(l));
  assert.equal(callers.length, 2, 'only the wheel and drag handlers schedule a frame');
  assert.equal(modelSrc.match(/setInterval\(/g).length, 3, 'modal text, visible pill metrics, and visible modal metrics');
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

// The gesture handlers run against stub DOM state on a pinned clock: a 1000 px
// track at x=100, the modal open, one live view.
function gestureEnv() {
  const g = { rendered: 0, tips: 0, frames: [], cancelled: 0, captured: [], released: [], cls: new Set(), reduced: false, wl: new Map() };
  const clock = { now: NOW };
  const env = vm.createContext({
    Date: class extends Date { static now() { return clock.now; } },
    Math,
    document: { hidden: false },
    window: {
      matchMedia: () => ({ matches: g.reduced }),
      // Window listeners the gesture arms for one press, by event name.
      addEventListener(t, fn) { if (!g.wl.has(t)) g.wl.set(t, new Set()); g.wl.get(t).add(fn); },
      removeEventListener(t, fn) { if (g.wl.has(t)) g.wl.get(t).delete(fn); },
    },
    lkTipHide() { g.tips++; },
    lkRenderTimeline() { g.rendered++; },
    lkMetricsLoad() {},
    requestAnimationFrame(fn) { g.frames.push(fn); return g.frames.length; },
    cancelAnimationFrame() { g.cancelled++; },
  });
  vm.runInContext(extractBlock(modelSrc, /\/\/ --- lk pure helpers/, /\/\/ --- end lk pure helpers/), env);
  env.lk = {
    open: true, span: 9 * H, follow: true, start: 0, tw: 1000, raf: 0, drag: null, fling: null, noClick: false,
    E: {
      ticks: { getBoundingClientRect: () => ({ left: 100, right: 1100, width: 1000 }) },
      scroll: { classList: { add: c => g.cls.add(c), remove: c => g.cls.delete(c) }, setPointerCapture: id => g.captured.push(id), releasePointerCapture: id => g.released.push(id) },
    },
  };
  vm.runInContext(extractBlock(viewSrc, /  \/\/ --- view gestures/, /  \/\/ --- end view gestures/), env);
  g.env = env;
  g.lk = env.lk;
  g.clock = clock;
  return g;
}
const wheelEv = o => Object.assign({ ctrlKey: true, deltaY: 0, deltaMode: 0, clientX: 600, prevented: 0, preventDefault() { this.prevented++; } }, o);
const downEv = o => Object.assign({ button: 0, isPrimary: true, pointerId: 7, clientX: 500, clientY: 300, target: { closest: () => null } }, o);
const live9 = NOW - 0.75 * 9 * H;

test('gestures: only Ctrl+wheel zooms (at the cursor); a plain wheel stays native', () => {
  const g = gestureEnv(), lk = g.lk;
  const plain = wheelEv({ ctrlKey: false, deltaY: 100 });
  g.env.lkOnWheel(plain);
  assert.equal(plain.prevented, 0, 'a plain wheel is never prevented');
  assert.deepEqual([lk.span, lk.follow, g.frames.length], [9 * H, true, 0]);
  // Ctrl + wheel notch at 40% of the track zooms in 1.25x around that instant.
  const e = wheelEv({ deltaY: -100, clientX: 100 + 400 });
  g.env.lkOnWheel(e);
  assert.equal(e.prevented, 1);
  near(lk.span, 9 * H / 1.25, 1e-3);
  near(lk.start + 0.4 * lk.span, live9 + 0.4 * 9 * H, 1e-3, 'tCursor stays under the cursor');
  assert.equal(lk.follow, false, 'zooming away from NOW pauses live follow');
  assert.ok(g.tips >= 1, 'the tooltip hides while zooming');
  // A pinch burst coalesces into one frame and zooms continuously.
  const before = lk.span;
  g.env.lkOnWheel(wheelEv({ deltaY: 10 }));
  g.env.lkOnWheel(wheelEv({ deltaY: 10 }));
  near(lk.span, before * Math.exp(0.2), 1e-3);
  assert.equal(g.frames.length, 1, 'one frame for the whole burst');
  g.frames[0]();
  assert.equal(g.rendered, 1);
  // A no-op delta still swallows the browser zoom but changes nothing.
  const z = wheelEv({ deltaY: 0 });
  g.env.lkOnWheel(z);
  assert.equal(z.prevented, 1);
  // The cursor outside the time column (lane labels) anchors at the left edge.
  const g2 = gestureEnv();
  g2.env.lkOnWheel(wheelEv({ deltaY: -100, clientX: 20 }));
  near(g2.lk.start, live9, 1e-3, 'frac 0 keeps viewStart');
  // A zoom centred on NOW keeps the live follow.
  const g3 = gestureEnv();
  g3.env.lkOnWheel(wheelEv({ deltaY: -100, clientX: 100 + 750 }));
  assert.equal(g3.lk.follow, true);
  near(g3.lk.span, 9 * H / 1.25, 1e-3);
  // Zoom bounds hold under any number of notches.
  const g4 = gestureEnv();
  for (let i = 0; i < 60; i++) g4.env.lkOnWheel(wheelEv({ deltaY: -100 }));
  assert.equal(g4.lk.span, 2 * MIN);
  for (let i = 0; i < 80; i++) g4.env.lkOnWheel(wheelEv({ deltaY: 100 }));
  assert.equal(g4.lk.span, 168 * H);
});

test('gestures: a drag pans past 3 px, pauses live follow, and resumes at the live edge', () => {
  const g = gestureEnv(), lk = g.lk, span = 9 * H;
  g.env.lkOnDown(downEv());
  assert.ok(lk.drag && !lk.drag.on);
  g.env.lkOnMove({ pointerId: 7, clientX: 502, clientY: 301 });
  assert.deepEqual([lk.drag.on, lk.noClick, g.captured, lk.follow], [false, false, [], true], 'within 3 px is a click');
  g.env.lkOnMove({ pointerId: 7, clientX: 520, clientY: 300 });
  assert.deepEqual([lk.drag.on, lk.noClick, g.captured], [true, true, [7]], 'past 3 px pans, captures, and suppresses the click');
  assert.ok(g.cls.has('is-panning') && g.tips >= 1);
  near(lk.start, live9 - 0.02 * span, 1e-3, 'dragging right moves back in time');
  assert.equal(lk.follow, false);
  g.env.lkOnMove({ pointerId: 7, clientX: 440, clientY: 300 });
  assert.equal(lk.follow, true, 'dragging back to the live edge resumes follow');
  assert.equal(lk.start, live9, 'and the runway caps the way forward');
  g.env.lkOnMove({ pointerId: 7, clientX: 600, clientY: 300 });
  near(lk.start, live9 - 0.1 * span, 1e-3);
  assert.equal(lk.follow, false);
  g.env.lkOnMove({ pointerId: 9, clientX: 900, clientY: 300 });
  near(lk.start, live9 - 0.1 * span, 1e-3, 'another pointer is ignored');
  assert.equal(g.frames.length, 1, 'drag moves coalesce into one frame');
  g.env.lkOnUp({ pointerId: 7 });
  assert.deepEqual([lk.drag, g.released, g.rendered, g.cancelled, g.cls.size], [null, [7], 1, 1, 0], 'release paints the final state at once');
  assert.equal(lk.noClick, true, 'the click after a drag is swallowed');
  // A paused view survives a later tick's now and a second drag starts from it.
  g.clock.now = NOW + 5 * MIN;
  g.env.lkOnDown(downEv({ clientX: 800 }));
  g.env.lkOnMove({ pointerId: 7, clientX: 700, clientY: 300 });
  near(lk.start, live9 - 0.1 * span + 0.1 * span, 1e-3, 'dragging left moves forward from the paused start');
  g.env.lkOnUp({ pointerId: 7 });
  // A press-release below the threshold paints nothing and leaves the click alone.
  const c = gestureEnv();
  c.env.lkOnDown(downEv());
  c.env.lkOnMove({ pointerId: 7, clientX: 501, clientY: 300 });
  c.env.lkOnUp({ pointerId: 7 });
  assert.deepEqual([c.lk.noClick, c.lk.follow, c.rendered, c.captured, c.released], [false, true, 0, [], []]);
});

test('gestures: only the time columns pan, with the primary button', () => {
  const g = gestureEnv();
  g.env.lkOnDown(downEv({ clientX: 60 }));
  assert.equal(g.lk.drag, null, 'the lane label column is not a pan surface');
  g.env.lkOnDown(downEv({ clientX: 1200 }));
  assert.equal(g.lk.drag, null);
  g.env.lkOnDown(downEv({ target: { closest: sel => (sel === '.lk-host-hd' ? {} : null) } }));
  assert.equal(g.lk.drag, null, 'the host header (queue badge) is not a pan surface');
  g.env.lkOnDown(downEv({ button: 2 }));
  assert.equal(g.lk.drag, null);
  g.env.lkOnDown(downEv({ isPrimary: false }));
  assert.equal(g.lk.drag, null);
  g.env.lkOnDown(downEv());
  const first = g.lk.drag;
  g.env.lkOnDown(downEv({ pointerId: 8 }));
  assert.equal(g.lk.drag, first, 'a second pointer never replaces the drag');
  g.env.lkGestureEnd(true);
  assert.equal(g.lk.drag, null);
});

test('gestures: step buttons and presets sit on the continuous model', () => {
  const g = gestureEnv(), lk = g.lk;
  g.env.lkStep(-1);
  assert.equal(lk.follow, false);
  near(lk.start, live9 - 3 * H, 1e-3, 'back a third of the span');
  g.env.lkStep(1);
  assert.equal(lk.follow, true, 'stepping forward to the live edge resumes follow');
  g.env.lkStep(1);
  assert.equal(lk.follow, true, 'and cannot pass it');
  g.env.lkSetSpan(H);
  assert.deepEqual([lk.span, lk.follow], [H, true], 'a preset keeps live follow');
  g.env.lkStep(-1);
  g.env.lkStep(-1);
  g.env.lkStep(-1);
  const mid = lk.start + lk.span / 2;
  g.env.lkSetSpan(3 * H);
  near(lk.start + lk.span / 2, mid, 1e-3, 'a preset on a paused view zooms about its centre');
  assert.equal(lk.span, 3 * H);
  assert.equal(g.rendered, 8,'every button action repaints once, synchronously');
  // Presets are exactly the pressed span; zooming off a preset matches none.
  assert.equal(ctx.LK_PRESETS.some(h => Math.abs(2.5 * H - h * H) < h * H * 0.004), false);
});

test('momentum: release velocity needs a brisk, un-paused flick', () => {
  const v = ctx.lkVelocity;
  const ramp = (t0, x0, v1, n, step) => Array.from({ length: n }, (_, i) => ({ t: t0 + i * step, x: x0 + v1 * i * step }));
  near(v(ramp(1000, 500, 2, 6, 20), 1100), 2, 1e-9, 'a brisk flick');
  near(v(ramp(1000, 500, -1.5, 6, 20), 1105), -1.5, 1e-9, 'leftwards is negative');
  // Only the last ~100 ms count: a slow start does not drag a fast finish down.
  const mixed = [{ t: 0, x: 0 }, { t: 200, x: 20 }, { t: 250, x: 120 }, { t: 300, x: 220 }];
  near(v(mixed, 305), 2, 1e-9);
  assert.equal(v(ramp(1000, 500, 2, 6, 20), 1100 + 81), 0, 'paused > 80 ms before release: dead stop');
  assert.ok(v(ramp(1000, 500, 2, 6, 20), 1100 + 80) > 0, 'exactly 80 ms still counts');
  assert.equal(v(ramp(1000, 500, 0.1, 6, 20), 1100), 0, 'below 0.12 px/ms is a placement');
  assert.ok(v(ramp(1000, 500, 0.13, 6, 20), 1100) > 0);
  assert.equal(v(ramp(1000, 500, 40, 6, 20), 1100), 4.5, 'a spike is capped');
  assert.equal(v(ramp(1000, 500, -40, 6, 20), 1100), -4.5);
  assert.equal(v([], 10), 0);
  assert.equal(v([{ t: 1, x: 1 }], 5), 0, 'one sample has no velocity');
  assert.equal(v([{ t: 5, x: 1 }, { t: 5, x: 9 }], 6), 0, 'no elapsed time');
  assert.equal(v(null, 6), 0);
});

test('momentum: exponential decay is frame-rate independent and stops cleanly', () => {
  const coast = (vx, frame) => {
    let dist = 0, t = 0, n = 0;
    while (vx && n++ < 5000) { const s = ctx.lkFlingStep(vx, frame); dist += s.dx; vx = s.vx; t += frame; }
    return { dist, t, n, vx };
  };
  const a = coast(2, 8), b = coast(2, 16), c = coast(2, 33);
  for (const r of [a, b, c]) assert.equal(r.vx, 0, 'reaches the stop');
  near(a.dist, b.dist, a.dist * 0.01, 'same distance at 120 Hz and 60 Hz');
  near(b.dist, c.dist, b.dist * 0.02, 'and 30 Hz');
  near(b.dist, 2 * 240, 2 * 240 * 0.04, 'about vx * tau px in total');
  assert.ok(b.t > 800 && b.t < 1500, 'a 2 px/ms flick coasts ~1.1 s, not forever (' + b.t + ' ms)');
  const s = ctx.lkFlingStep(1, 16);
  near(s.vx, Math.exp(-16 / 240), 1e-12);
  assert.ok(s.dx > 0 && s.dx < 16);
  assert.equal(ctx.lkFlingStep(1, 1000).vx, Math.exp(-50 / 240), 'a long frame is clamped to 50 ms');
  assert.equal(ctx.lkFlingStep(0.0201, 16).vx, 0, 'a step that decays below 0.02 px/ms stops');
  assert.ok(ctx.lkFlingStep(0.03, 16).vx > 0.02, 'a slower decay keeps coasting');
  assert.equal(ctx.lkFlingStep(-0.019, 16).vx, 0, 'below 0.02 px/ms snaps to rest');
  assert.ok(ctx.lkFlingStep(-2, 16).dx < 0, 'direction is kept');
});

test('momentum: the coast clamps at the pan boundaries and names the one it hit', () => {
  const span = H, live = NOW - 0.75 * span, oldest = NOW - 168 * H - 0.25 * span;
  const m = ctx.lkFlingMove(live - H, span, 100, 1000, NOW);
  near(m.start, live - H - 0.1 * span, 1e-6);
  assert.equal(m.hit, '');
  const fwd = ctx.lkFlingMove(live - 0.01 * span, span, -100, 1000, NOW);
  assert.deepEqual({ ...fwd }, { start: live, hit: 'max' }, 'forward stops at the live edge');
  const back = ctx.lkFlingMove(oldest + 0.01 * span, span, 100, 1000, NOW);
  assert.deepEqual({ ...back }, { start: oldest, hit: 'min' }, 'back stops at 7 d');
  assert.equal(ctx.lkFlingMove(live, span, 0, 1000, NOW).hit, '');
});

const upEv = (t, id = 7) => ({ type: 'pointerup', pointerId: id, timeStamp: t });
const moveEv = (x, t) => ({ pointerId: 7, clientX: x, clientY: 300, timeStamp: t });
// A drag of 520 -> 700 px over 100 ms ending at t=1100.
function flick(g, to = 700) {
  g.env.lkOnDown(downEv());
  g.env.lkOnMove(moveEv(520, 1000));
  g.env.lkOnMove(moveEv(600, 1050));
  g.env.lkOnMove(moveEv(to, 1100));
  g.frames.length = 0;
}
function coastAll(g, ts0 = 2000, step = 16) {
  let n = 0;
  while (g.frames.length && n++ < 500) g.frames.shift()(ts0 + n * step);
  return n;
}

test('momentum: a flick coasts to a stop, then no frame stays armed', () => {
  const g = gestureEnv(), lk = g.lk;
  flick(g);
  const dragged = lk.start;
  g.env.lkOnUp(upEv(1105));
  assert.ok(lk.fling && Math.abs(lk.fling.vx - 1.8) < 1e-9, 'velocity from the last 100 ms');
  assert.equal(g.frames.length, 1, 'one frame armed');
  const r0 = g.rendered;
  const frames = coastAll(g);
  assert.ok(frames > 20 && frames < 120, 'coasted for ' + frames + ' frames');
  assert.equal(lk.fling, null);
  assert.equal(g.frames.length, 0, 'zero rAF once coasting stops');
  assert.ok(lk.start < dragged, 'a rightward flick keeps moving back in time');
  assert.equal(lk.follow, false);
  assert.ok(g.rendered - r0 === frames, 'one paint per frame');
  // The coast distance matches the decay integral: vx * tau px of a 1000 px track.
  near((dragged - lk.start) / (9 * H) * 1000, 1.8 * 240, 1.8 * 240 * 0.04, 'total travel');
  // A leftward flick is the mirror image.
  const g2 = gestureEnv();
  g2.env.lkStep(-1);
  g2.env.lkOnDown(downEv({ clientX: 700 }));
  g2.env.lkOnMove(moveEv(680, 1000));
  g2.env.lkOnMove(moveEv(620, 1050));
  g2.env.lkOnMove(moveEv(500, 1100));
  g2.frames.length = 0;
  const before = g2.lk.start;
  g2.env.lkOnUp(upEv(1100));
  assert.ok(g2.lk.fling.vx < 0);
  coastAll(g2);
  assert.ok(g2.lk.start > before, 'moves forward in time');
});

test('momentum: a pause, a slow drag, a cancel or reduced motion starts no coast', () => {
  const g = gestureEnv();
  flick(g);
  g.env.lkOnUp(upEv(1100 + 120));
  assert.deepEqual([g.lk.fling, g.frames.length], [null, 0], 'paused before release: dead stop');
  const slow = gestureEnv();
  slow.env.lkOnDown(downEv());
  slow.env.lkOnMove(moveEv(520, 1000));
  slow.env.lkOnMove(moveEv(524, 1050));
  slow.env.lkOnMove(moveEv(527, 1100));
  slow.frames.length = 0;
  slow.env.lkOnUp(upEv(1100));
  assert.deepEqual([slow.lk.fling, slow.frames.length], [null, 0], '0.08 px/ms is a placement');
  const cancel = gestureEnv();
  flick(cancel);
  cancel.env.lkOnUp({ type: 'pointercancel', pointerId: 7, timeStamp: 1100 });
  assert.equal(cancel.lk.fling, null, 'a cancelled gesture never coasts');
  const rm = gestureEnv();
  rm.reduced = true;
  flick(rm);
  rm.env.lkOnUp(upEv(1100));
  assert.deepEqual([rm.lk.fling, rm.frames.length], [null, 0], 'prefers-reduced-motion: reduce');
  const click = gestureEnv();
  click.env.lkOnDown(downEv());
  click.env.lkOnUp(upEv(1100));
  assert.equal(click.lk.fling, null, 'a click is not a flick');
});

test('momentum: the live edge stops the coast and resumes follow', () => {
  const g = gestureEnv(), lk = g.lk;
  lk.follow = false;
  lk.start = live9 - 0.05 * 9 * H;
  g.env.lkOnDown(downEv({ clientX: 700 }));
  g.env.lkOnMove(moveEv(680, 1000));
  g.env.lkOnMove(moveEv(620, 1050));
  g.env.lkOnMove(moveEv(520, 1100));
  g.frames.length = 0;
  lk.follow = false;
  lk.start = live9 - 0.001 * 9 * H;
  g.env.lkOnUp(upEv(1100));
  assert.ok(lk.fling && lk.fling.vx < 0, 'coasting forward');
  coastAll(g);
  assert.equal(lk.fling, null, 'the boundary stopped it');
  assert.equal(lk.follow, true);
  assert.equal(lk.start, live9);
  assert.equal(g.frames.length, 0);
  // Flicking forward while following is stopped by the same edge at once.
  const f = gestureEnv();
  f.env.lkOnDown(downEv({ clientX: 700 }));
  f.env.lkOnMove(moveEv(680, 1000));
  f.env.lkOnMove(moveEv(520, 1100));
  f.frames.length = 0;
  f.env.lkOnUp(upEv(1100));
  coastAll(f);
  assert.deepEqual([f.lk.fling, f.lk.follow, f.lk.start], [null, true, live9]);
});

test('momentum: pointerdown, zoom, presets, steps, NOW and close all brake it', () => {
  const stops = [
    ['pointerdown', g => g.env.lkOnDown(downEv({ clientX: 60 }))],
    ['ctrl+wheel', g => g.env.lkOnWheel(wheelEv({ deltaY: -100 }))],
    ['preset', g => g.env.lkSetSpan(3 * H)],
    ['step', g => g.env.lkStep(1)],
    ['close', g => g.env.lkGestureEnd(true)],
  ];
  for (const [name, brake] of stops) {
    const g = gestureEnv();
    flick(g);
    g.env.lkOnUp(upEv(1100));
    assert.ok(g.lk.fling, name + ': coasting first');
    const armed = g.frames.length, cancelled = g.cancelled;
    brake(g);
    assert.equal(g.lk.fling, null, name + ': stopped');
    assert.equal(g.cancelled - cancelled >= 1, true, name + ': the armed frame is cancelled');
    g.frames.length = 0;
    assert.ok(armed >= 1);
  }
  // A plain wheel never brakes (and never preventDefaults).
  const g = gestureEnv();
  flick(g);
  g.env.lkOnUp(upEv(1100));
  const plain = wheelEv({ ctrlKey: false, deltaY: 100 });
  g.env.lkOnWheel(plain);
  assert.ok(g.lk.fling && plain.prevented === 0);
  // The NOW button is wired inline: it stops the coast before resuming follow.
  assert.match(viewSrc, /E\.now\.addEventListener\("click", function \(\) \{ lkStopInertia\(\); lk\.follow = true;/);
  // A late frame after close or a stop does nothing and re-arms nothing.
  const late = gestureEnv();
  flick(late);
  late.env.lkOnUp(upEv(1100));
  const frame = late.frames[0];
  late.lk.open = false;
  const r = late.rendered;
  frame(3000);
  assert.deepEqual([late.lk.fling, late.frames.length, late.rendered], [null, 1, r], 'a closed modal paints nothing and stops');
  // lkTick skips the 30 s relayout while coasting, like during a drag.
  assert.match(modelSrc, /&& !lk\.drag && !lk\.fling &&/);
});

test('gestures: a press released outside the scroller ends on window events, never pans on hover, and leaks no listener', () => {
  const armed = g => ['pointerup', 'pointercancel', 'blur'].map(t => (g.wl.get(t) || new Set()).size);
  const mouseMove = (x, buttons) => ({ pointerId: 7, pointerType: 'mouse', buttons, clientX: x, clientY: 300, timeStamp: 1000 });
  // pointerdown arms the three window listeners; a release outside (window pointerup) clears the press.
  const g = gestureEnv(), lk = g.lk;
  g.env.lkOnDown(downEv());
  assert.deepEqual(armed(g), [1, 1, 1]);
  g.env.lkOnMove(mouseMove(501, 1));
  assert.ok(lk.drag && !lk.drag.on, 'still below the 3 px threshold');
  [...g.wl.get('pointerup')][0]({ type: 'pointerup', pointerId: 7, timeStamp: 1010 });
  assert.equal(lk.drag, null);
  assert.deepEqual([armed(g), g.frames.length, lk.fling], [[0, 0, 0], 0, null], 'no inertia, no leaked listeners');
  // Re-entering with no button held does not pan and does not need a prior release.
  const h = gestureEnv(), s0 = h.lk.span;
  h.env.lkOnDown(downEv());
  h.env.lkOnMove(mouseMove(560, 0));
  assert.equal(h.lk.drag, null, 'a buttonless mouse move aborts the press');
  assert.deepEqual([h.lk.follow, h.lk.span, h.lk.noClick, h.frames.length, h.lk.fling, armed(h)], [true, s0, false, 0, null, [0, 0, 0]]);
  h.env.lkOnDown(downEv({ pointerId: 8 }));
  assert.equal(h.lk.drag.id, 8, 'the next pointerdown starts a fresh press');
  // The same abort ends an active pan without a coast and repaints once.
  const a = gestureEnv();
  a.env.lkOnDown(downEv());
  a.env.lkOnMove(mouseMove(560, 1));
  assert.equal(a.lk.drag.on, true);
  const r0 = a.rendered, f0 = a.frames.length;
  a.env.lkOnMove(mouseMove(620, 0));
  assert.deepEqual([a.lk.drag, a.lk.fling, a.rendered, a.cls.has('is-panning'), armed(a)], [null, null, r0 + 1, false, [0, 0, 0]]);
  assert.equal(a.frames.length, f0, 'no coast frame');
  // A touch move reports buttons 1 for its contact and is never aborted by this guard.
  const t = gestureEnv();
  t.env.lkOnDown(downEv());
  t.env.lkOnMove({ pointerId: 7, pointerType: 'touch', buttons: 0, clientX: 560, clientY: 300, timeStamp: 1000 });
  assert.equal(t.lk.drag.on, true);
  // Window blur and pointercancel end the press like a release without a coast.
  for (const type of ['blur', 'pointercancel']) {
    const b = gestureEnv();
    b.env.lkOnDown(downEv());
    b.env.lkOnMove(mouseMove(560, 1));
    [...b.wl.get(type)][0]({ type, pointerId: 7, timeStamp: 1050 });
    assert.deepEqual([b.lk.drag, b.lk.fling, armed(b)], [null, null, [0, 0, 0]], type);
  }
  // Closing the modal mid-press tears the listeners down.
  const c = gestureEnv();
  c.env.lkOnDown(downEv());
  c.env.lkGestureEnd(true);
  assert.deepEqual(armed(c), [0, 0, 0]);
  // The scroller no longer owns the release; only pointerdown/move stay on it.
  assert.doesNotMatch(viewSrc, /sc\.addEventListener\("pointer(up|cancel)"/);
});

test('session icons: every kind resolves to real SVG content and never undefined', () => {
  const made = [];
  const node = html => ({ html, cls: '', style: {}, children: [], setAttribute(k, v) { if (k === 'class') this.cls = v; }, appendChild(c) { this.children.push(c); return c; } });
  const env = vm.createContext({
    lkEl: (tag, cls, text) => Object.assign(node(''), { tag, cls, text }),
    lkSvg: html => { const n = node(html); made.push(html); return n; },
  });
  vm.runInContext(extractBlock(viewSrc, /  var LK_ICO = /, /  \/\/ Literal keys keep/), env);
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), env);
  vm.runInContext(extractBlock(viewSrc, /  \/\/ The vertical session tree/, /\n  function lkAppendBadges\(/), env);
  const it = { session_path: { root_dir: 'worktree-261019-1353', branch: 'strata', lead_label: 'Main', subagents: ['Oracle', 'Build'] } };
  const tree = env.lkTreeEl(it, 'x');
  assert.deepEqual(Array.from(tree.children, r => r.cls), ['lk-tree-row is-root', 'lk-tree-row is-branch', 'lk-tree-row is-lead', 'lk-tree-row is-sub', 'lk-tree-row is-sub']);
  assert.equal(made.length, 5, 'one icon per tree row');
  const bar = env.lkBarLabel(it, 'lk-bar-lbl');
  assert.equal(made.length, 7, 'branch and root each add an icon to the bar label');
  assert.ok(made.every(h => typeof h === 'string' && h.length > 8 && h.startsWith('<') && !/undefined/.test(h)), 'every icon has real markup');
  // Each kind draws its own glyph.
  const ico = k => env.LK_ICO[env.LK_KIND_ICO[k]];
  assert.deepEqual(['root', 'branch', 'lead', 'sub'].map(k => !!ico(k)), [true, true, true, true]);
  assert.equal(new Set(['root', 'branch', 'lead', 'sub'].map(ico)).size, 4);
  assert.equal(made[0], ico('root'));
  assert.equal(bar.children.filter(c => /lk-bp-ctx/.test(c.cls)).length, 2);
  // No LK_ICO[...] read can miss a key: names passed directly or through the kind map all exist.
  for (const m of viewSrc.matchAll(/LK_ICO\.(\w+)/g)) assert.ok(env.LK_ICO[m[1]], 'LK_ICO.' + m[1]);
  for (const m of viewSrc.matchAll(/lkBtn\("[^"]*", [^,]+, "([a-z]+)"/g)) assert.ok(env.LK_ICO[m[1]], 'lkBtn icon ' + m[1]);
  for (const k of Object.values(env.LK_KIND_ICO)) assert.ok(env.LK_ICO[k], 'kind icon ' + k);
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

test('lane tone assignment: fixed semantic tones, canonicalization, determinism, and custom range', () => {
  const viewCtx = vm.createContext({ lkT: k => k });
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  const N = viewCtx.LK_LANE_TONES;
  assert.ok(Number.isInteger(N) && N >= 6, 'palette has at least 6 tones: ' + N);
  // Fixed semantic tones and empty/missing fallback.
  assert.equal(viewCtx.lkLaneTone('default'), 0);
  assert.equal(viewCtx.lkLaneTone('parallel'), 1);
  assert.equal(viewCtx.lkLaneTone('lite'), 2);
  assert.equal(viewCtx.lkLaneTone(''), 0);
  assert.equal(viewCtx.lkLaneTone('   '), 0);
  assert.equal(viewCtx.lkLaneTone(null), 0);
  assert.equal(viewCtx.lkLaneTone(undefined), 0);
  // Canonicalization matches trim + ASCII lowercase.
  assert.equal(viewCtx.lkLaneTone('  DEFAULT '), 0);
  assert.equal(viewCtx.lkLaneTone('Parallel'), 1);
  assert.equal(viewCtx.lkLaneTone('\tLiTe\n'), 2);
  assert.equal(viewCtx.lkLaneTone('Custom-Lane'), viewCtx.lkLaneTone('  custom-lane '));
  // Custom lanes (including Object.prototype property names) stay deterministic and in 3..N-1.
  const seen = new Set();
  for (const name of ['solo', 'heavy', 'multi', 'gpu', 'bench', 'nightly', 'lane-01', 'lane-02', 'lane-03', 'constructor', '__proto__', 'toString', 'valueOf']) {
    const t1 = viewCtx.lkLaneTone(name);
    const t2 = viewCtx.lkLaneTone(name);
    assert.equal(t1, t2, name + ' is deterministic');
    assert.ok(Number.isInteger(t1) && t1 >= 3 && t1 < N, `${name} tone ${t1} must stay in 3..${N - 1}`);
    seen.add(t1);
  }
  assert.ok(seen.size >= 2, 'custom lanes distribute across custom palette tones');
});

test('out-of-range shrunk-slot rows: detection, labels, placement, and exclusive coverage', () => {
  const viewCtx = vm.createContext({ lkT: k => k });
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  // lkIsOutOfRange detects slot_index >= capacity, including capacity 1.
  assert.equal(viewCtx.lkIsOutOfRange(null), false);
  assert.equal(viewCtx.lkIsOutOfRange({ key: 'solo', lane: 'solo', capacity: 1 }), false);
  assert.equal(viewCtx.lkIsOutOfRange({ key: 'solo#0', lane: 'solo', slot_index: 0, capacity: 1 }), false);
  assert.equal(viewCtx.lkIsOutOfRange({ key: 'solo#1', lane: 'solo', slot_index: 1, capacity: 1 }), true);
  assert.equal(viewCtx.lkIsOutOfRange({ key: 'solo#1', lane: 'solo', slot_index: 1 }), true, 'missing capacity defaults to 1');
  assert.equal(viewCtx.lkIsOutOfRange({ key: 'parallel#1', lane: 'parallel', slot_index: 1, capacity: 2 }), false);
  assert.equal(viewCtx.lkIsOutOfRange({ key: 'parallel#2', lane: 'parallel', slot_index: 2, capacity: 2 }), true);
  assert.equal(viewCtx.lkIsOutOfRange({ key: 'parallel#4', lane: 'parallel', slot_index: 4, capacity: 2 }), true);
  // lkSlotLabel formats out-of-range capacity-1 rows as <lane> · #<idx> while keeping active single-slot raw keys.
  assert.equal(viewCtx.lkSlotLabel({ key: 'solo#1', lane: 'solo', slot_index: 1, capacity: 1 }), 'solo · #1');
  assert.equal(viewCtx.lkSlotLabel({ key: 'parallel#4', lane: 'parallel', slot_index: 4, capacity: 2 }), 'parallel · #4');
  assert.equal(viewCtx.lkSlotLabel({ key: 'solo', lane: 'solo', capacity: 1 }), 'solo');
  assert.equal(viewCtx.lkSlotLabel({ key: 'multi#0', lane: 'multi', slot_index: 0, capacity: 3 }), 'multi · #0');
  // lkExclCovers admits out-of-range rows even when capacity == 1.
  const soloExcl = { lane: 'solo', slot: 'solo', slots: [0, 1], exclusive: true };
  assert.equal(viewCtx.lkExclCovers(soloExcl, { key: 'solo#1', lane: 'solo', slot_index: 1, capacity: 1 }), true);
  assert.equal(viewCtx.lkExclCovers(soloExcl, { key: 'solo#2', lane: 'solo', slot_index: 2, capacity: 1 }), false, 'unlisted slot index stays uncovered');
  assert.equal(viewCtx.lkExclCovers({ lane: 'solo', slot: 'solo', exclusive: true }, { key: 'solo#1', lane: 'solo', slot_index: 1, capacity: 1 }), true, 'empty slots list covers all lane rows');
  assert.equal(viewCtx.lkExclCovers(soloExcl, { key: 'solo', lane: 'solo', capacity: 1 }), false, 'active single-slot row without index is not covered');
  assert.equal(viewCtx.lkExclCovers(soloExcl, { key: 'other#1', lane: 'other', slot_index: 1, capacity: 1 }), false, 'other lane is unaffected');
  assert.equal(viewCtx.lkExclCovers({ lane: 'solo', slot: 'solo', slots: [0, 1], exclusive: false }, { key: 'solo#1', lane: 'solo', slot_index: 1, capacity: 1 }), false);
  // lkItemPlace formats out-of-range non-exclusive items as host · lane · #idx.
  assert.equal(viewCtx.lkItemPlace({ slot: 'solo#1', lane: 'solo', slot_index: 1, capacity: 1 }, 'w5090'), 'w5090 · solo · #1');
  assert.equal(viewCtx.lkItemPlace({ slot: 'parallel#4', lane: 'parallel', slot_index: 4, capacity: 2 }, 'w5090'), 'w5090 · parallel · #4');
  assert.equal(viewCtx.lkItemPlace({ slot: 'solo', lane: 'solo', slot_index: 1, capacity: 1, exclusive: true }, 'w5090'), 'w5090 · solo');
  assert.equal(viewCtx.lkItemPlace({ slot: 'solo', lane: 'solo', capacity: 1 }, 'w5090'), 'w5090 · solo');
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

test('session tree: one icon row per level, subagents a level deeper, no joined separators', () => {
  const viewCtx = vm.createContext({});
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  const rows = it => Array.from(viewCtx.lkSessionTree(it), r => ({ ...r }));
  const nested = { session_path: { root_dir: 'worktree-261019-1353', branch: 'strata', lead_label: '메인', subagents: ['Oracle', '/MP-WPO 제거 + 5개 vcxproj /MP'] } };
  assert.deepEqual(rows(nested), [
    { kind: 'root', depth: 0, text: 'worktree-261019-1353' },
    { kind: 'branch', depth: 0, text: 'strata' },
    { kind: 'lead', depth: 0, text: '메인' },
    { kind: 'sub', depth: 1, text: 'Oracle' },
    { kind: 'sub', depth: 2, text: '/MP-WPO 제거 + 5개 vcxproj /MP' },
  ], 'a slash inside a label stays inside its own row');
  // Empty fields drop out; root_name is accepted for root_dir.
  assert.deepEqual(rows({ session_path: { root_name: 'devenv', lead_label: 'L', subagents: ['', 'c'] } }), [
    { kind: 'root', depth: 0, text: 'devenv' }, { kind: 'lead', depth: 0, text: 'L' }, { kind: 'sub', depth: 1, text: 'c' },
  ]);
  // Without a session_path: the worker stem / owner, as one lead row.
  assert.deepEqual(rows({ cwd: 'D:/r/.ws-worktrees/devenv/wt-a/internal' }), [{ kind: 'lead', depth: 0, text: 'wt-a' }]);
  assert.deepEqual(rows({ owner: 'abc' }), [{ kind: 'lead', depth: 0, text: 'abc' }]);
  assert.deepEqual(rows({ session_path: {}, session_address: 's/1' }), [{ kind: 'lead', depth: 0, text: 's/1' }]);
  assert.deepEqual(rows({}), []);
  assert.deepEqual(rows(null), []);
});

test('bar parts: lead first, subagent count, branch and root as optional context', () => {
  const viewCtx = vm.createContext({});
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  const parts = it => ({ ...viewCtx.lkBarParts(it) });
  assert.deepEqual(parts({ session_path: { root_dir: 'devenv', branch: 'strata', lead_label: '메인', subagents: ['a', 'b'] } }), { lead: '메인', subN: 2, branch: 'strata', root: 'devenv' });
  assert.deepEqual(parts({ session_path: { root_dir: 'devenv', lead_label: '논의' } }), { lead: '논의', subN: 0, branch: '', root: 'devenv' });
  // No lead label: the worker stem keeps the bar legible.
  assert.deepEqual(parts({ cwd: 'D:/r/.ws-worktrees/devenv/wt-a', session_path: { root_dir: 'devenv', branch: 'b' } }), { lead: 'wt-a', subN: 0, branch: 'b', root: 'devenv' });
  assert.deepEqual(parts({ session_address: 'workspace/topic' }), { lead: 'workspace/topic', subN: 0, branch: '', root: '' });
  // The tiers live in CSS: container queries on the bar, branch before root.
  const css = fs.readFileSync(path.join(assets, 'dashboard-locks.css'), 'utf8');
  assert.match(css, /\.lk-bar \{ container-type: inline-size; \}/);
  assert.match(css, /@container \(min-width: 115px\) \{ \.lk-bp-ctx\.is-branch/);
  assert.match(css, /@container \(min-width: 210px\) \{ \.lk-bp-ctx\.is-root/);
  assert.match(css, /@container \(max-width: 44px\)/);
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

// Production telemetry runs on a pinned clock, with network and timers supplied
// by the fixture. No real timer or collector is needed by these contract tests.
function telemetryEnv() {
  let now = NOW;
  class Clock extends Date {
    constructor(...args) { super(...(args.length ? args : [now])); }
    static now() { return now; }
  }
  class Element {
    constructor(tag = 'div') {
      this.tagName = tag; this.children = []; this.attrs = {}; this.hidden = false;
      this.className = ''; this.style = {}; this.listeners = {}; this._text = '';
    }
    appendChild(child) { child.parentElement = this; this.children.push(child); return child; }
    insertBefore(child, ref) {
      if (!ref) return this.appendChild(child);
      child.parentElement = this; this.children.splice(this.children.indexOf(ref), 0, child); return child;
    }
    get firstChild() { return this.children[0]; }
    get lastChild() { return this.children.at(-1); }
    get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
    set textContent(value) { this._text = value; this.children = []; }
    getAttribute(key) { return this.attrs[key] ?? null; }
    setAttribute(key, value) { this.attrs[key] = value; if (key === 'class') this.className = value; }
    addEventListener(type, fn) { this.listeners[type] = fn; }
    querySelectorAll(selector) {
      const matches = (el, sel) => {
        if (sel.includes(' > ')) {
          const [parent, child] = sel.split(' > ');
          return matches(el, child) && el.parentElement && matches(el.parentElement, parent);
        }
        if (sel.startsWith('.')) return el.className.split(' ').includes(sel.slice(1));
        const attr = sel.match(/^\[([^=\]]+)="([^"]+)"\]$/);
        if (attr) return el.getAttribute(attr[1]) === attr[2];
        const bare = sel.match(/^\[([^=\]]+)\]$/);
        return bare ? el.getAttribute(bare[1]) !== null : el.tagName === sel;
      };
      const found = [];
      const visit = el => { for (const child of el.children) { if (matches(child, selector)) found.push(child); visit(child); } };
      visit(this); return found;
    }
    querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  }
  const english = JSON.parse(fs.readFileSync(path.join(assets, '../../wsi18n/tables/en.json'), 'utf8'));
  const timers = new Map(), requests = [];
  let nextTimer = 1;
  const env = vm.createContext({
    Date: Clock, botBarEl: null, window: { addEventListener() {} },
    document: {
      hidden: false, documentElement: { lang: 'en' },
      // lkSvg parses markup through a <template>; the fixture answers with one svg root.
      createElement: tag => {
        const el = new Element(tag);
        if (tag === 'template') Object.defineProperty(el, 'innerHTML', { set() { el.content = { firstChild: new Element('svg') }; } });
        return el;
      },
      createElementNS: (ns, tag) => new Element(tag),
    },
    wsT: (key, ...args) => {
      assert.ok(key in english, 'registered telemetry key: ' + key);
      return english[key].replace(/\{(\d+)\}/g, (_, n) => String(args[n]));
    },
    console: { log() { assert.fail('unexpected telemetry log'); }, error() { assert.fail('unexpected telemetry error'); } },
    setInterval(fn, ms) { const id = nextTimer++; timers.set(id, { fn, ms }); return id; },
    clearInterval(id) { timers.delete(id); },
  });
  const poolModule = path.join(assets, 'generated/lock-pool-classic.mjs');
  assert.ok(fs.existsSync(poolModule), 'build frontend before running the telemetry suite');
  vm.runInContext(fs.readFileSync(poolModule, 'utf8'), env);
  assert.equal(typeof env.window.WsLockPool?.groupLockView, 'function', 'real generated pool projection is installed');
  assert.equal(typeof env.window.WsLockPool.poolMetric, 'function', 'real generated alias metric lookup is installed');
  vm.runInContext(modelSrc + '\n' + viewSrc, env);
  const load = env.lkMetricsLoad;
  env.lkMetricsLoad = scope => requests.push(scope);
  return { env, load, timers, requests, Element, advance(ms) { now += ms; } };
}

test('initial lock timeline span defaults to 1h', () => {
  const { env } = telemetryEnv();
  assert.equal(env.lk.span, 1 * H);
});

test('telemetry cadence: visible closed pill at 2s, open modal at 1.5s, hidden page at zero', () => {
  const { env, timers, requests } = telemetryEnv();
  env.lkTrig = {};
  const cadence = () => [...timers.values()].map(t => t.ms);
  env.lkMetricsSync(); env.lkMetricsSync();
  assert.deepEqual(cadence(), [2000]);
  assert.deepEqual(requests, ['pill'], 'initial read coalesces with timer creation');
  env.lk.open = true; env.lkMetricsSync();
  assert.deepEqual(cadence(), [1500]);
  assert.deepEqual(requests, ['pill', 'modal']);
  env.document.hidden = true; env.lkMetricsSync();
  assert.deepEqual(cadence(), []);
  env.lk.open = false; env.lkMetricsSync();
  assert.deepEqual(cadence(), [], 'closing a hidden modal cannot restart polling');
  env.document.hidden = false; env.lkMetricsSync();
  assert.deepEqual(cadence(), [2000], 'close resumes only the visible pill contract');
  env.lkTrig = null; env.lkMetricsSync();
  assert.deepEqual(cadence(), [], 'no trigger means no metrics polling');
});

test('slot telemetry: compact middot values, existing byte-rate units, EXT and degraded reasons', () => {
  const { env, Element } = telemetryEnv();
  const item = { attempt_id: 'a', host_id: 'local', slot: 'default#0' };
  env.lk.view = { hosts: [{ id: "local", name: "local", domain: "local" }, { id: "builder", name: "builder", domain: "remote" }], active: [item], history: [], queued: [] };
  env.lk.view = env.window.WsLockPool.groupLockView(env.lk.view);
  const el = new Element();
  el.attrs = { 'data-slot': item.slot, 'data-lk-item': item.attempt_id };
  const sm = { cpu_pct: 35, mem_bytes: 2.1 * 1073741824, io_read_bps: 15.2 * 1048576, procs: 6 };
  const patch = () => env.lkTeleSlot(el, { slots: { [item.slot]: sm } });
  const values = () => ['cpu', 'mem', 'io'].map(k => el.querySelector('.lk-sm-' + k).textContent).join(' · ');
  patch();
  assert.equal(values(), '35% · 2.1G · 15M/s');
  assert.equal(el.querySelector('.lk-sm-p').textContent, '6p');
  assert.doesNotMatch(values(), /CPU|IO/);
  assert.match(el.title, /CPU · Memory · Disk IO/);
  const css = fs.readFileSync(path.join(assets, 'dashboard-locks.css'), 'utf8');
  assert.match(css, /\.lk-sm-mem::before,\s*\.lk-sm-io::before\s*\{\s*content: "·"/);
  assert.match(css, /\.lk-slot-top, \.lk-slot-m\s*\{[^}]*white-space: nowrap/);
  sm.cpu_pct = 100; sm.mem_bytes = 12.4 * 1073741824; sm.io_read_bps = 128 * 1048576;
  patch(); assert.equal(values(), '100% · 12.4G · 128M/s');
  sm.external = true; patch(); assert.equal(el.querySelector('.lk-sm-ext').hidden, false);
  for (const reason of ['access_denied', 'job_breakaway']) {
    sm.unavailable_reason = reason; patch();
    assert.equal(el.querySelector('.lk-sm-cpu').hidden, true);
    assert.equal(el.querySelector('.lk-sm-na').hidden, false);
    assert.equal(el.querySelector('.lk-sm-na').textContent, '— ' + env.lkT(env.LK_REASON[reason]));
  }
  env.lkTeleSlot(el, null); assert.equal(el.hidden, true, 'missing metrics leaves no stale readout');
});

test('telemetry series: 24h retention, shared preset slices, and modal-only remote job recording', () => {
  const { env, advance } = telemetryEnv();
  env.lk.open = true;
  const day = 24 * H, p = ts => ({ ts, cpu_pct: 30, mem_pct: 50, disk_read_bps: 1024, disk_write_bps: 2048 });
  const local = { status: 'ok', cpu_pct: 35, mem_pct: 55, sampled_at: new Date(NOW).toISOString(), series: [] };
  for (let ts = NOW - day - 15000; ts <= NOW; ts += 15000) local.series.push(p(ts));
  const remote = { status: 'ok', cpu_pct: 45, mem_pct: 60, sampled_at: local.sampled_at };
  env.lk.metrics = { hosts: { local, builder: remote } };
  env.lk.view = { hosts: [{ id: "local", name: "local", domain: "local" }, { id: "builder", name: "builder", domain: "remote" }], active: [], history: [], queued: [] };
  env.lk.view = env.window.WsLockPool.groupLockView(env.lk.view);
  env.lkSeriesCollect();
  assert.equal(env.lkSeries.local[0].ts, NOW - day);
  assert.equal(env.lkSeries.local.length, 5761);
  assert.equal(env.lkSeries.builder.length, 0, 'idle remote does not invent background measurements');
  for (const hours of [.25, 1, 6, 24]) {
    const b = { viewStart: NOW - hours * H, viewEnd: NOW, total: hours * H };
    const d = env.lkSeriesPath(env.lkSeries.local, 'cpu_pct', b, 100, false);
    assert.equal((d.match(/M/g) || []).length, 1, 'continuous local curve');
    assert.match(d, /M0\.00,/); assert.match(d, /L1000\.00,/);
  }
  delete local.series;
  env.lk.view.active.push({ host_id: 'builder' });
  env.lkSeriesCollect();
  assert.equal(env.lkSeries.builder.length, 1);
  assert.equal(env.lkSeries.local.length, 5761, 'same sample is not appended twice');
  advance(1500); local.sampled_at = new Date(NOW + 1500).toISOString();
  env.lkSeriesCollect();
  assert.equal(env.lkSeries.local[0].ts, NOW - day + 15000, 'old samples rotate away');
  assert.equal(env.lkSeries.local.at(-1).ts, NOW + 1500);
  const len = env.lkSeries.local.length;
  advance(1500); local.sampled_at = new Date(NOW + 3000).toISOString();
  env.document.hidden = true; env.lkSeriesCollect();
  assert.equal(env.lkSeries.local.length, len);
  env.document.hidden = false; env.lk.open = false; env.lkSeriesCollect();
  assert.equal(env.lkSeries.local.length, len, 'closed modal collects no host history');
});

test('telemetry SVG: remote timestamp gaps and null sentinels create independent M subpaths', () => {
  const { env } = telemetryEnv();
  const b = { viewStart: 0, viewEnd: 100000, total: 100000 };
  const p = ts => ({ ts, cpu_pct: 25 });
  for (const series of [[p(0), p(15000), p(60000), p(75000)], [p(0), p(15000), null, p(16000), p(17000)]]) {
    const line = env.lkSeriesPath(series, 'cpu_pct', b, 100, false);
    const area = env.lkSeriesPath(series, 'cpu_pct', b, 100, true);
    assert.equal((line.match(/M/g) || []).length, 2);
    assert.equal((area.match(/M/g) || []).length, 2);
    assert.equal((area.match(/Z/g) || []).length, 2, 'area closes each segment at baseline');
    assert.doesNotMatch(line, /NaN|Infinity/);
  }
  assert.equal(env.lkSeriesPath([p(0)], 'mem_pct', b, 100, false), '', 'missing fields draw no fabricated curve');
});

test('T0 telemetry: 404, network failure and malformed JSON degrade silently and release the request gate', async () => {
  for (const kind of ['404', 'network', 'malformed']) {
    const { env, Element } = telemetryEnv();
    vm.runInContext(extractBlock(modelSrc, /  function lkMetricsLoad\(scope\)/, /\n  \/\/ Polls only/), env);
    const requests = [];
    env.fetch = async url => {
      requests.push(url);
      if (kind === 'network') throw new Error('offline');
      return { ok: kind !== '404', status: kind === '404' ? 404 : 200, json: async () => ({}) };
    };
    env.lk.metrics = { local: { status: 'ok', cpu_pct: 30 } };
    const row = { hidden: false }, tele = new Element();
    const group = {
      getAttribute: () => 'local', querySelectorAll: () => [],
      querySelector: s => s === '.lk-host-graph-row' ? row : s === '.lk-host-tele' ? tele : null,
    };
    env.lk.E = { hosts: { querySelectorAll: () => [group] } };
    env.lk.open = true;
    env.lkMetricsLoad('modal');
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(env.lk.metrics, null);
    assert.equal(env.lk.mBusy, false);
    assert.equal(env.lk.mHold, NOW + (kind === '404' ? 300000 : 15000));
    assert.equal(row.hidden, true, 'missing collector hides graph without breaking lock rows');
    env.lkMetricsLoad('modal');
    assert.equal(requests.length, 1, 'backoff suppresses repeat requests');
  }
});

test('T0 telemetry rejects nested malformed payloads and JSON rejection without unhandled promises', async () => {
  const point = { ts: NOW, cpu_pct: 30, mem_pct: 50, disk_read_bps: 1024, disk_write_bps: 2048 };
  const bodies = [
    { local: null }, { local: [] }, { local: 'bad' },
    { local: {}, hosts: null }, { local: {}, hosts: [] },
    { local: {}, hosts: { local: null } }, { local: {}, hosts: { local: [] } },
    { local: {}, hosts: { local: { slots: null } } },
    { local: {}, hosts: { local: { slots: [] } } },
    { local: {}, hosts: { local: { slots: { 'default#0': null } } } },
    { local: {}, hosts: { local: { series: {} } } },
    { local: {}, hosts: { local: { series: [null] } } },
    { local: {}, hosts: { local: { series: [{ ...point, cpu_pct: NaN }] } } },
    { local: {}, hosts: { local: { series: [{ ...point, ts: Infinity }] } } },
    { local: {}, hosts: { local: { series: [{ ts: NOW }] } } },
    { local: {}, hosts: { local: { series: [point, { ...point, ts: NOW - 1 }] } } },
    { local: {}, hosts: { local: { external_active: {} } } },
    { local: { slots: null } },
  ];
  for (const body of bodies.concat(['json-rejection'])) {
    const { env, load } = telemetryEnv();
    env.lkMetricsLoad = load;
    env.lk.open = true;
    // Exercise the real collector even without constructing a modal DOM.
    env.lkMetricsApply = () => env.lkSeriesCollect();
    env.fetch = async () => ({ ok: true, json: async () => {
      if (body === 'json-rejection') throw new SyntaxError('invalid JSON');
      return body;
    } });
    await assert.doesNotReject(env.lkMetricsLoad('modal'));
    assert.equal(env.lk.metrics, null);
    assert.equal(env.lk.mHold, NOW + 15000);
    assert.equal(env.lk.mBusy, false);
    await new Promise(resolve => setImmediate(resolve)); // Node test runner also flags any unhandled rejection.
  }
});

test('telemetry application failures clear metrics, back off and release the in-flight gate', async () => {
  const { env, load } = telemetryEnv();
  env.lkMetricsLoad = load;
  env.lk.open = true;
  env.fetch = async () => ({ ok: true, json: async () => ({ local: {}, hosts: { local: { slots: {}, series: [] } } }) });
  let applied = 0;
  env.lkMetricsApply = () => { applied++; throw new Error('application failed'); };
  await assert.doesNotReject(env.lkMetricsLoad('modal'));
  assert.equal(applied, 2, 'success application and safe clearing both attempted');
  assert.equal(env.lk.metrics, null);
  assert.equal(env.lk.mHold, NOW + 15000);
  assert.equal(env.lk.mBusy, false);
});

test('modal telemetry requests each supported window and maps continuous spans to covering windows', async () => {
  const { env, load } = telemetryEnv();
  env.lkMetricsLoad = load;
  const urls = [];
  env.fetch = async url => { urls.push(url); return { ok: true, json: async () => ({ local: {} }) }; };
  for (const [hours, win] of [[.25, '15m'], [1, '1h'], [6, '6h'], [24, '24h'], [.1, '15m'], [.5, '1h'], [3, '6h'], [9, '24h']]) {
    env.lk.span = hours * H;
    await env.lkMetricsLoad('modal');
    assert.equal(urls.at(-1), '/api/locks/metrics?scope=modal&window=' + win);
  }
  await env.lkMetricsLoad('pill');
  assert.equal(urls.at(-1), '/api/locks/metrics?scope=pill');
});

test('preset switches fetch the new window immediately and coalesce behind an in-flight request', async () => {
  const { env, load } = telemetryEnv();
  env.lkMetricsLoad = load;
  env.lk.open = true;
  env.lkRenderTimeline = () => {};
  env.lkMetricsApply = () => {};
  const urls = [];
  env.fetch = async url => { urls.push(url); return { ok: true, json: async () => ({ local: {} }) }; };
  for (const [hours, win] of [[.25, '15m'], [1, '1h'], [6, '6h'], [24, '24h']]) {
    env.lkSetSpan(hours * H);
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(urls.at(-1), '/api/locks/metrics?scope=modal&window=' + win);
  }
  assert.equal(urls.length, 4);
  let release;
  env.lk.span = .25 * H;
  env.fetch = url => { urls.push(url); return new Promise(resolve => { release = resolve; }); };
  const pending = env.lkMetricsLoad('modal');
  await Promise.resolve();
  env.lkSetSpan(H); env.lkSetSpan(6 * H); env.lkSetSpan(24 * H);
  assert.equal(urls.length, 5, 'one outstanding request');
  env.fetch = async url => { urls.push(url); return { ok: true, json: async () => ({ local: {} }) }; };
  release({ ok: true, json: async () => ({ local: {} }) });
  await pending;
  assert.equal(urls.length, 6);
  assert.equal(urls.at(-1), '/api/locks/metrics?scope=modal&window=24h', 'latest requested preset wins');
  env.document.hidden = true;
  env.lkSetSpan(H);
  assert.equal(urls.length, 6, 'hidden preset changes do not restart polling');
  env.document.hidden = false; env.lk.open = false;
  env.lkSetSpan(H);
  assert.equal(urls.length, 6, 'closed preset changes do not restart modal polling');
});

function telemetryDOM() {
  const fixture = telemetryEnv(), { env, Element, load } = fixture;
  env.lkMetricsLoad = load;
  env.lkTrig = new Element();
  env.lkTeleInit();
  env.lk.open = true;
  env.lk.tw = 500;
  env.lk.view = { hosts: [{ id: "local", name: "local", domain: "local" }, { id: "builder", name: "builder", domain: "remote" }], summary: {}, active: [], history: [], queued: [] };
  env.lk.view = env.window.WsLockPool.groupLockView(env.lk.view);
  const hosts = new Element(), groups = {};
  for (const id of ['local', 'builder']) {
    const g = hosts.appendChild(new Element());
    g.className = 'lk-host-group'; g.setAttribute('data-host', id);
    env.lkGraphBuild(g, { id, domain: id === 'local' ? 'local' : 'remote' },
      { viewStart: NOW - H, viewEnd: NOW, total: H }, [], 100);
    groups[id] = g;
  }
  env.lk.E = { hosts };
  return { ...fixture, groups };
}

test('valid telemetry applies through the real pill, host and SVG renderer and patches paths on refresh', async () => {
  const { env, groups } = telemetryDOM();
  const series = Array.from({ length: 13 }, (_, i) => ({
    ts: NOW - 60000 + i * 5000, cpu_pct: 20 + i, mem_pct: 50 + i,
    disk_read_bps: 1024 * i, disk_write_bps: 2048,
  }));
  let payload = { hosts: {
    local: { cpu_pct: 32, mem_pct: 62, mem_used_bytes: 19.84 * 2 ** 30, series, slots: {} },
    builder: { cpu_pct: 42, mem_pct: 52, series, slots: {} },
  } };
  env.fetch = async () => ({ ok: true, json: async () => payload });
  await env.lkMetricsLoad('modal');
  assert.equal(env.lk.metrics, payload, 'a render exception must not silently clear a good payload');
  assert.equal(env.lk.mHold, 0);
  assert.equal(env.lk.mBusy, false);
  const paths = groups.local.querySelectorAll('path');
  assert.equal(paths.length, 4);
  for (const group of Object.values(groups)) {
    for (const key of ['area', 'cpu', 'mem', 'io']) {
      const d = group.querySelector('.lk-graph-' + key).getAttribute('d');
      assert.match(d, /M[-\d.]+,[-\d.]+.*L/, key + ' draws a real non-empty path');
      assert.doesNotMatch(d, /NaN|Infinity/);
    }
    assert.equal(group.querySelector('.lk-host-graph-row').hidden, false);
  }
  assert.equal(groups.local.querySelector('.lk-m-cpu').querySelector('.lk-m-v').textContent, '32%');
  const pill = env.lkTrig.querySelector('.lk-tele');
  assert.equal(pill.hidden, false);
  assert.equal(pill.querySelector('[data-k="cpu"]').lastChild.textContent, '32%');
  assert.equal(pill.querySelector('[data-k="mem"]').lastChild.textContent, '19.8G', 'memory is the compact used-GiB form');
  assert.equal(pill.querySelector('[data-k="mem"]').getAttribute('data-tone'), '', '62% is below the warm threshold');
  // (3087)=a: the two readings are separated by spacing alone - no divider element, no label text.
  assert.deepEqual(pill.children.map(c => c.className), ['lk-tele-it', 'lk-tele-it']);
  for (const item of pill.children) {
    assert.equal(item.querySelectorAll('[data-ico]').length, 1, 'one icon per reading, never re-added on refresh');
    assert.equal(item.children.length, 2);
    assert.equal(item.children[0].tagName, 'svg');
    assert.equal(item.children[1].className, 'lk-tele-v');
  }
  assert.doesNotMatch(env.lkTeleInit.toString() + env.lkTelePill.toString(), /lk-tele-(sep|gap|lbl)/);
  const before = paths.map(p => p.getAttribute('d')), ring = env.lkSeries.local;
  // Gesture patches reuse the collected array and its index.
  for (let i = 0; i < 3; i++) env.lkMetricsPatch();
  assert.equal(env.lkSeries.local, ring, 'no recollection or cloning on gestures');
  payload = { hosts: { local: { cpu_pct: 95, mem_pct: 85, mem_used_bytes: 27.2 * 2 ** 30,
    series: series.map(p => ({ ...p, cpu_pct: 95, mem_pct: 85, disk_read_bps: 1e8 })) } } };
  await env.lkMetricsLoad('modal');
  assert.notDeepEqual(paths.map(p => p.getAttribute('d')), before);
  assert.equal(groups.local.querySelector('.lk-graph-cpu'), paths[1], 'keyed SVG nodes survive refresh');
  assert.equal(pill.querySelector('[data-k="cpu"]').lastChild.textContent, '95%');
  assert.equal(pill.querySelector('[data-k="cpu"]').getAttribute('data-tone'), 'hot');
  assert.equal(pill.querySelector('[data-k="mem"]').lastChild.textContent, '27.2G');
  assert.equal(pill.querySelector('[data-k="mem"]').getAttribute('data-tone'), 'warm', '85% memory is warm, not hot');
  env.fetch = async () => ({ ok: false, status: 500 });
  await env.lkMetricsLoad('modal');
  assert.equal(pill.hidden, true);
  assert.equal(pill.querySelector('[data-k="cpu"]').lastChild.textContent, '', 'failure clears stale values');
  assert.equal(groups.local.querySelector('.lk-host-graph-row').hidden, true);
});

test('24h telemetry: pixel-bounded selection retains extrema, outside boundaries, exact hover and gaps', () => {
  const { env } = telemetryEnv();
  // Backend's 5s cadence: 17,280 points per day.
  const series = Array.from({ length: 17280 }, (_, i) => ({
    ts: NOW - 86400000 + i * 5000, cpu_pct: i % 99, mem_pct: (i * 7) % 97,
    disk_read_bps: i % 11 * 1048576, disk_write_bps: 1024,
  }));
  series[7777].cpu_pct = 100;
  series[7778].mem_pct = 100;
  series[7779].disk_read_bps = 1e9;
  const index = env.lkSeriesIndexed(series);
  let reads = 0;
  const points = index.points;
  index.points = new Proxy(points, { get(target, key) { if (/^\d+$/.test(String(key))) reads++; return target[key]; } });
  for (const pixels of [1, 100, 500, 1000]) {
    for (const hours of [.25, 1, 6, 24]) {
      const start = hours === 24 ? series[0].ts + 1 : series[7700].ts + 1;
      const b = { viewStart: start, viewEnd: Math.min(NOW - 1000, start + hours * H), total: 0 };
      b.total = b.viewEnd - b.viewStart;
      const selected = env.lkSeriesWindow(series, b, pixels);
      // <= 2*pixels aligned buckets plus two logarithmic boundary decompositions.
      assert.ok(selected.length <= 16 * pixels + 16 * Math.ceil(Math.log2(series.length)) + 2);
      assert.ok(selected.length < series.length);
      const first = series.findIndex(p => p.ts >= b.viewStart);
      const after = series.findIndex(p => p.ts > b.viewEnd);
      assert.equal(selected[0].ts, series[first - 1].ts, 'one immediate left boundary');
      if (after >= 0) assert.equal(selected.at(-1).ts, series[after].ts, 'one immediate right boundary');
      for (const key of ['cpu_pct', 'mem_pct', 'io']) {
        const visible = points.filter(p => p.ts >= b.viewStart && p.ts <= b.viewEnd);
        assert.equal(Math.max(...selected.filter(p => p.ts >= b.viewStart && p.ts <= b.viewEnd).map(p => p[key])),
          Math.max(...visible.map(p => p[key])), key + ' peak survives decimation');
        const d = env.lkSeriesPath(selected, key, b, key === 'io' ? 1e9 : 100, false, true);
        assert.ok(d.length > 0);
        assert.doesNotMatch(d, /NaN|Infinity/);
        assert.equal((d.match(/M/g) || []).length, 1, 'sparse vertices must not create false time gaps');
      }
    }
  }
  assert.ok(reads < 2000, 'window selection probes logarithmic raw boundaries, never scans retained points: ' + reads);
  assert.equal(env.lkSeriesNearest(series, series[7777].ts + 1).cpu_pct, 100, 'hover uses undecimated data');
  const gapSeries = series.slice(0, 7000).concat([null], series.slice(7050));
  const b = { viewStart: series[0].ts, viewEnd: NOW, total: 86400000 };
  const d = env.lkSeriesPath(env.lkSeriesWindow(gapSeries, b, 100), 'cpu_pct', b, 100, false, true);
  assert.equal((d.match(/M/g) || []).length, 2, 'decimation never bridges explicit or timestamp gaps');
});

test('24h flat telemetry retains every short segment between multiple gaps inside one bucket', () => {
  const { env } = telemetryEnv();
  const flat = Array.from({ length: 17280 }, (_, i) => ({
    ts: i * 5000, cpu_pct: 50, mem_pct: 50, disk_read_bps: 0, disk_write_bps: 0,
  }));
  const full = { viewStart: 0, viewEnd: 86400000, total: 86400000 };
  for (const lastGap of [80, 23, 22]) {
    const series = flat.slice();
    series[20] = series[lastGap] = null;
    for (const pixels of [1, 100, 500]) {
      const selected = env.lkSeriesWindow(series, full, pixels);
      for (const i of [19, 21, lastGap - 1, lastGap + 1]) {
        assert.ok(selected.some(p => p.ts === flat[i].ts),
          'keep segment endpoint ' + i + ' with gaps 20/' + lastGap + ' at ' + pixels + 'px');
      }
      const middle = selected.filter(p => p.ts >= 105000 && p.ts <= flat[lastGap - 1].ts);
      assert.ok(middle.length >= (lastGap === 22 ? 1 : 2), 'keep the flat middle interval');
      assert.equal(middle[0].ts, flat[21].ts);
      assert.equal(middle.at(-1).ts, flat[lastGap - 1].ts);
      for (const key of ['cpu_pct', 'mem_pct', 'io']) {
        const line = env.lkSeriesPath(selected, key, full, 100, false, true);
        const area = env.lkSeriesPath(selected, key, full, 100, true, true);
        assert.equal((line.match(/M/g) || []).length, 3, key + ' retains all three disconnected segments');
        assert.equal((area.match(/Z/g) || []).length, 3, key + ' closes each retained area separately');
      }
    }
  }
  // The same failure must remain covered for real timestamp gaps, not just null sentinels.
  const timestamps = flat.filter((p, i) => !(i >= 20 && i <= 25 || i >= 80 && i <= 85));
  const selected = env.lkSeriesWindow(timestamps, full, 100);
  for (const i of [19, 26, 79, 86]) assert.ok(selected.some(p => p.ts === flat[i].ts));
  assert.equal((env.lkSeriesPath(selected, 'cpu_pct', full, 100, false, true).match(/M/g) || []).length, 3);
});

test('gap-boundary index limits selection work to the visible segments and preserves viewport outside points', () => {
  const { env } = telemetryEnv();
  const series = Array.from({ length: 17280 }, (_, i) => i % 80 === 20 ? null : ({
    ts: i * 5000, cpu_pct: 50, mem_pct: 50, disk_read_bps: 0, disk_write_bps: 0,
  }));
  const index = env.lkSeriesIndexed(series);
  const edges = index.edges, points = index.points;
  assert.equal(edges.length, 432, 'both sides of all 216 gaps are indexed once');
  let rawReads = 0, edgeReads = 0;
  const count = (values, onRead) => new Proxy(values, {
    get(target, key) { if (/^\d+$/.test(String(key))) onRead(); return target[key]; },
  });
  index.points = count(points, () => rawReads++);
  index.edges = count(edges, () => edgeReads++);
  const b = { viewStart: 85800001, viewEnd: 86390001, total: 590000 };
  const selected = env.lkSeriesWindow(series, b, 1);
  const visibleEdges = edges.filter(p => p.ts >= b.viewStart && p.ts <= b.viewEnd);
  for (const edge of visibleEdges) assert.ok(selected.includes(edge), 'every visible segment boundary survives');
  assert.ok(rawReads < 100, 'binary sample boundaries, not a retained-history scan: ' + rawReads);
  assert.ok(edgeReads < 100, 'binary edge boundaries plus visible endpoints, not all 432 edges: ' + edgeReads);
  assert.ok(selected.length <= 16 + 16 * Math.ceil(Math.log2(series.length)) + visibleEdges.length + 2);
  const left = points.filter(p => p.ts < b.viewStart).at(-1);
  const right = points.find(p => p.ts > b.viewEnd);
  assert.equal(selected[0], left);
  if (right) assert.equal(selected.at(-1), right);
  assert.equal(new Set(selected).size, selected.length, 'deduplicate endpoints already retained by an envelope');
});

test('telemetry accepts hosts-only and pill-only shapes and renders local pill values from either', async () => {
  const payloads = [
    { hosts: { local: { cpu_pct: 20, mem_pct: 53.1, mem_used_bytes: 17 * 2 ** 30 }, w5090: { status: 'unavailable' } } },
    { local: { cpu_pct: 20, mem_pct: 53.1, mem_used_bytes: 17 * 2 ** 30 } },
  ];
  for (const payload of payloads) {
    const { env, load, Element } = telemetryEnv();
    env.lkMetricsLoad = load;
    env.fetch = async () => ({ ok: true, json: async () => payload });
    await env.lkMetricsLoad('pill');
    assert.equal(env.lk.metrics, payload);
    assert.equal(env.lk.mHold, 0);
    const items = { cpu: new Element(), mem: new Element() };
    for (const item of Object.values(items)) item.appendChild(new Element());
    const pill = { hidden: true, querySelector: s => items[s.includes('cpu') ? 'cpu' : 'mem'] };
    env.lkTrig = { querySelector: () => pill };
    env.lkTelePill(env.lkPillMetrics());
    assert.equal(pill.hidden, false);
    assert.equal(items.cpu.lastChild.textContent, '20%');
    assert.equal(items.mem.lastChild.textContent, '17.0G');
    assert.equal(env.lkHostM('local').cpu_pct, 20, 'modal local lookup accepts either alias');
  }
  const { env, load } = telemetryEnv();
  env.lkMetricsLoad = load;
  env.fetch = async () => ({ ok: true, json: async () => ({ hosts: { local: null } }) });
  await env.lkMetricsLoad('modal');
  assert.equal(env.lk.metrics, null);
  assert.equal(env.lk.mHold, NOW + 15000, 'hosts-only still rejects nested nulls');
  assert.equal(env.lkPillMetrics(), null);
});

test('an obsolete in-flight failure cannot block a queued different preset, but current-window failures back off', async () => {
  for (const failure of ['500', '404', 'malformed', 'json-rejection']) {
    for (const superseded of [true, false]) {
      const { env, load } = telemetryEnv();
      env.lkMetricsLoad = load;
      env.lk.open = true;
      env.lk.span = .25 * H;
      env.lkRenderTimeline = () => {};
      env.lkMetricsApply = () => {};
      const urls = [];
      let release;
      env.fetch = url => { urls.push(url); return new Promise(resolve => { release = resolve; }); };
      const pending = env.lkMetricsLoad('modal');
      await Promise.resolve();
      env.lkSetSpan((superseded ? 24 : .25) * H);
      env.fetch = async url => { urls.push(url); return { ok: true, json: async () => ({ hosts: { local: { cpu_pct: 20 } } }) }; };
      release({ ok: failure === 'malformed' || failure === 'json-rejection', status: Number(failure), json: async () => {
        if (failure === 'json-rejection') throw new SyntaxError('bad JSON');
        return {};
      } });
      await pending;
      assert.equal(urls[0], '/api/locks/metrics?scope=modal&window=15m');
      if (superseded) {
        assert.equal(urls.length, 2, failure + ' must not drop the transition');
        assert.equal(urls[1], '/api/locks/metrics?scope=modal&window=24h');
        assert.equal(env.lk.mHold, 0);
        assert.equal(env.lk.metrics.hosts.local.cpu_pct, 20);
      } else {
        assert.equal(urls.length, 1, 'same window keeps normal backoff');
        assert.equal(env.lk.mHold, NOW + (failure === '404' ? 300000 : 15000));
        assert.equal(env.lk.metrics, null);
      }
      assert.equal(env.lk.mBusy, false);
      assert.equal(env.lk.mAgain, false);
    }
  }
});

test('physical backtick guards and shell/frame toggle routing', () => {
  class Element { closest() { return this.editable; } }
  let listener, posts = 0, opens = 0, closes = 0;
  const c = vm.createContext({
    Element, document: {activeElement: null, querySelector: () => null},
    window: {addEventListener: (type, fn) => { listener = fn; }},
    framed: false, lkTrig: {}, lk: {open:false},
    lkOpen: () => { opens++; c.lk.open = true; },
    lkClose: refocus => { assert.equal(refocus, true); closes++; c.lk.open = false; },
    shPost: (kind, msg) => { assert.equal(kind, 'key'); assert.equal(msg.key, 'locks'); posts++; }
  });
  vm.runInContext(modelSrc.slice(modelSrc.indexOf('  // Match physical backtick')), c);
  const fire = opts => listener({code:'Backquote', target:new Element(), preventDefault(){}, stopImmediatePropagation(){}, ...opts});
  for (const key of ['`', '₩']) { fire({key}); fire({key}); }
  assert.equal(opens, 2); assert.equal(closes, 2);
  for (const flag of ['ctrlKey','altKey','metaKey','shiftKey','defaultPrevented','repeat','isComposing']) fire({[flag]:true});
  fire({keyCode:229});
  const target = new Element(); target.editable = true; fire({target});
  c.document.activeElement = target; fire({target:{}});
  assert.equal(opens, 2);
  c.lkTrig = null; fire({}); assert.equal(opens, 2);
  c.framed = true; fire({}); assert.equal(posts, 1);
});

test('Settings and sandbox doc frames forward only unclaimed bare backtick', () => {
  for (const [file, docName] of [
    [path.join(assets, 'dashboard-settings.js'), 'document'],
    [path.join(assets, '..', '..', 'wswhiteboard', 'assets', 'doc-frame.js'), 'd']
  ]) {
    const source = fs.readFileSync(file, 'utf8');
    const start = source.indexOf('    if (e.code !== "Backquote" || e.ctrlKey');
    const end = source.indexOf('\n  });', start);
    assert.ok(start > 0 && end > start);
    let posts = 0;
    class Element { closest(){ return this.editable; } }
    const doc = {activeElement:null};
    const c = vm.createContext({Element, [docName]:doc, send:(kind,m) => {assert.equal(m.key,'locks');posts++;}, post:m => {assert.equal(m.wbDoc,'locks');posts++;}});
    vm.runInContext('function handle(e) {\n' + source.slice(start,end) + '\n}', c);
    const fire = opts => c.handle({code:'Backquote', target:new Element(), preventDefault(){}, ...opts});
    fire({key:'`'}); fire({key:'₩'}); assert.equal(posts,2);
    for (const flag of ['ctrlKey','altKey','metaKey','shiftKey','defaultPrevented','repeat','isComposing']) fire({[flag]:true});
    fire({keyCode:229});
    const el = new Element(); el.editable = true; fire({target:el});
    doc.activeElement = el; fire({target:{}});
    assert.equal(posts,2);
  }
});

test('conversation Locks relay requires activation and routes to lkToggle', () => {
  let receive, calls = 0;
  const child = {}, frame = {getAttribute: () => 'entry:locks', getClientRects: () => [{}]};
  const c = vm.createContext({
    window:{addEventListener:(_,fn) => {receive=fn;}},
    navigator:{userActivation:{isActive:true}},
    docFrame:source => source === child ? frame : null,
    convoFrame:() => true, shHidden:false, lkToggle:() => {calls++;}
  });
  const convo = fs.readFileSync(path.join(assets,'dashboard-conversation-frames.js'),'utf8');
  vm.runInContext(extractBlock(convo,/  function convoFrameAllowed\(m\)/,/  function convoBandDrop/),c);
  const receiver = fs.readFileSync(path.join(assets,'dashboard-frames.js'),'utf8');
  const start = receiver.indexOf('  window.addEventListener("message", function (e) {\n    var f = docFrame(e.source)');
  const end = receiver.indexOf('  // A swap re-creates a changed topic',start);
  assert.ok(start >= 0 && end > start);
  vm.runInContext(receiver.slice(start,end),c);
  const message = {source:child,data:{docKey:'entry:locks',wbDoc:'locks'}};
  assert.equal(c.convoFrameAllowed(message.data),true);
  receive(message); assert.equal(calls,1);
  c.navigator.userActivation.isActive=false;
  assert.equal(c.convoFrameAllowed(message.data),false);
  receive(message); assert.equal(calls,1);
  delete c.navigator.userActivation;
  assert.equal(c.convoFrameAllowed(message.data),true);
  receive(message); assert.equal(calls,2);
});

test('poll responses reuse the pyramid and append only new points; resets rebuild', () => {
  const { env, advance } = telemetryEnv();
  env.lk.open = true;
  let samples = Array.from({ length: 100 }, (_, i) => ({ ts: NOW - (100 - i) * 1500, cpu_pct: i % 100 }));
  const poll = () => {
    env.lk.metrics = { hosts: { local: { series: samples.map(p => ({ ...p })) } } };
    env.lkSeriesCollect();
    return env.lkSeriesIndexed(env.lkSeries.local);
  };
  const index = poll(), point = index.points[0], bucket = index.levels[3][0];
  let envelopes = 0;
  const envelope = env.lkSeriesEnvelope;
  env.lkSeriesEnvelope = points => { envelopes++; return envelope(points); };
  for (let i = 0; i < 10; i++) { advance(1500); assert.equal(poll(), index); }
  assert.equal(envelopes, 0, 'unchanged polls do no pyramid work');
  samples.push({ ts: NOW + 15000, cpu_pct: 99 });
  assert.equal(poll(), index);
  assert.equal(index.points[0], point, 'append does not clone old points');
  assert.equal(index.levels[3][0], bucket, 'append preserves unaffected buckets');
  assert.ok(envelopes < 10, 'append touches only the pyramid spine');
  assert.equal(index.points.length, 101);
  const rebuilt = env.lkSeriesIndexed(samples.slice());
  assert.equal(JSON.stringify(index.points), JSON.stringify(rebuilt.points));
  assert.equal(JSON.stringify(index.levels), JSON.stringify(rebuilt.levels));
  samples = samples.slice(50);
  assert.notEqual(poll(), index, 'truncation rebuilds');
  samples = [{ ts: NOW, cpu_pct: 12 }];
  assert.equal(poll().points.length, 1, 'reset replaces history');
  samples = [];
  assert.equal(poll().points.length, 0);
  assert.equal(poll().points.length, 0);
});

test('rolling full windows retire buckets while preserving surviving clones and chart output', () => {
  const { env, advance } = telemetryEnv();
  env.lk.open = true;
  let samples = Array.from({ length: 257 }, (_, i) => ({ ts: NOW - (257 - i) * 1500, cpu_pct: i % 100, mem_pct: i % 73 === 0 ? null : i % 80 }));
  const history = samples.slice();
  const poll = () => {
    env.lk.metrics = { hosts: { local: { series: samples.map(p => ({ ...p })) } } };
    env.lkSeriesCollect();
    return env.lkSeriesIndexed(env.lkSeries.local);
  };
  const index = poll();
  for (let i = 0; i < 600; i++) {
    advance(1500);
    const survivor = index.points[1];
    const sample = { ts: NOW + i * 1500, cpu_pct: i % 100, mem_pct: i % 73 === 0 ? null : i % 80 };
    samples.shift(); samples.push(sample); history.push(sample);
    assert.equal(poll(), index);
    assert.equal(index.points[0], survivor);
    assert.equal(index.points.length, 257);
    assert.ok(index.levels.reduce((n, level) => n + level.length, 0) < 600, 'bucket count remains bounded');
    // A fresh index of the complete history provides the same bucket alignment
    // without any retirement. Boundaries cut through partially retired buckets.
    const fresh = history.slice();
    const b = { viewStart: samples[3].ts + 100, viewEnd: samples.at(-4).ts - 100 };
    b.total = b.viewEnd - b.viewStart;
    for (const pixels of [3, 11, 37]) {
      const selected = env.lkSeriesWindow(env.lkSeries.local, b, pixels);
      const expected = env.lkSeriesWindow(fresh, b, pixels);
      assert.ok(selected.length > 0, 'indexed rendering selects visible points');
      for (const key of ['cpu_pct', 'mem_pct']) {
        assert.equal(env.lkSeriesPath(selected, key, b, 100, false, true),
          env.lkSeriesPath(expected, key, b, 100, false, true), 'indexed path preserves extrema and gaps: ' + key);
      }
    }
  }
});


test('future-filtered samples recover after clock catch-up and before later appends', () => {
  const { env, advance } = telemetryEnv();
  env.lk.open = true;
  const series = [{ ts: NOW - 1000, cpu_pct: 10 }, { ts: NOW + 1000, cpu_pct: 90 }];
  const poll = () => {
    env.lk.metrics = { hosts: { local: { series: series.map(p => ({ ...p })) } } };
    env.lkSeriesCollect();
    return env.lkSeries.local;
  };
  assert.equal(poll().length, 1, 'future point is initially hidden');
  advance(2000);
  assert.equal(poll().length, 2, 'same source recovers when the clock catches up');
  series.push({ ts: NOW + 3000, cpu_pct: 75 });
  assert.equal(poll().length, 2);
  series.push({ ts: NOW + 4000, cpu_pct: 25 });
  advance(3000);
  const ring = poll();
  assert.deepEqual(Array.from(ring, p => p.ts), series.map(p => p.ts), 'append cannot skip pending future samples');
  const index = env.lkSeriesIndexed(ring), envelope = env.lkSeriesEnvelope;
  let work = 0;
  env.lkSeriesEnvelope = points => { work++; return envelope(points); };
  assert.equal(poll(), ring, 'ordinary unchanged polls retain the fast path');
  assert.equal(env.lkSeriesIndexed(ring), index);
  assert.equal(work, 0);
});

test('detached bar substitutes executing worktree and retains secondary context', () => {
  const v = vm.createContext({});
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), v);
  const it = {cwd: 'D:/r/.ws-worktrees/MyApp/cargo-growing-stinger/src', session_path: {root_dir: 'MyApp', branch: 'strata', lead_label: 'Lead', subagents: ['worker']}};
  assert.equal(v.lkBarParts(it).branch, 'strata');
  assert.equal(v.lkBarParts(it).root, 'MyApp');
  assert.equal(v.lkItemSub(it), 'cargo-growing-stinger · src · +1');
  it.session_path.branch = '';
  it.session_path.detached = true;
  assert.equal(v.lkBarParts(it).branch, 'cargo-growing-stinger');
  assert.equal(v.lkItemSub(it), 'src · +1');
  assert.match(v.lkSessionFullChain(it), /cargo-growing-stinger/);
  it.cwd = '';
  it.session_path.worktree = 'fallback-wt';
  assert.equal(v.lkBarParts(it).branch, 'fallback-wt');
  assert.equal(ctx.lkMatch('all', 'fallback-wt', 'history', it), true);
  it.session_path.detached = false;
  assert.equal(v.lkBarParts(it).branch, '');
});

test('coarse telemetry connects buckets, preserves outages, hover and isolated samples', () => {
  const { env } = telemetryEnv();
  env.lk.open = true;
  for (const [preset, step] of [['1h',5000], ['6h',30000], ['24h',120000], ['6h',30000]]) {
    env.lk.mWindow = preset;
    const p = ts => ({ts, cpu_pct: 25, mem_pct: 50});
    env.lk.metrics = {step_ms:step, hosts:{local:{series:[p(NOW-8*step),p(NOW-7*step),p(NOW-2*step),p(NOW-step)]}}};
    env.lkSeriesCollect();
    const ring = env.lkSeries.local;
    const b = {viewStart:NOW-10*step, viewEnd:NOW, total:10*step};
    const selected = env.lkSeriesWindow(ring,b,1000);
    const line = env.lkSeriesPath(selected,'cpu_pct',b,100,false,true);
    assert.equal((line.match(/M/g)||[]).length,2);
    assert.equal((line.match(/L/g)||[]).length,2);
    assert.ok(env.lkSeriesHover(ring,NOW-7.5*step));
    assert.equal(env.lkSeriesHover(ring,NOW-4.5*step),null);
    assert.match(env.lkSeriesPath([p(NOW-step)],'cpu_pct',b,100,false),/M.*L/);
    delete env.lk.metrics.step_ms;
    assert.equal(env.lkSeriesStep(),step,'old daemon fallback uses requested window');
  }
});

test('partial aggregates retain exact outage boundaries and restrict hover on gap sides', () => {
  const { env } = telemetryEnv();
  env.lk.open = true;
  for (const step of [30000,120000]) {
    const base = NOW - 4*step;
    const p = (ts,gap) => ({ts,cpu_pct:25,mem_pct:50,gap_before:gap});
    env.lk.metrics = {step_ms:step,hosts:{local:{series:[p(base+step-5000,false),p(base+2*step,true)]}}};
    env.lkSeriesCollect();
    const ring=env.lkSeries.local, b={viewStart:base,viewEnd:NOW,total:4*step};
    const line=env.lkSeriesPath(env.lkSeriesWindow(ring,b,1000),'cpu_pct',b,100,false,true);
    assert.equal((line.match(/M/g)||[]).length,2);
    for (const ts of [base+step+10000,base+step+15000]) assert.equal(env.lkSeriesHover(ring,ts),null);
    assert.ok(env.lkSeriesHover(ring,base+step-5000));
    env.lk.metrics.hosts.local.series=[p(base+step-5000,false),p(base+2*step-5000,false)];
    env.lkSeriesCollect();
    const continuous=env.lkSeries.local;
    assert.equal((env.lkSeriesPath(env.lkSeriesWindow(continuous,b,1000),'cpu_pct',b,100,false,true).match(/M/g)||[]).length,1);
    assert.ok(env.lkSeriesHover(continuous,base+1.5*step-5000));
  }
});

test('retired fold: counts retired rows and the runs recorded on them; caps count live rows', () => {
  const viewCtx = vm.createContext({ lkT: (k, ...a) => k + (a.length ? ':' + a.join(',') : '') });
  vm.runInContext(extractBlock(viewSrc, /\/\/ --- lk view pure helpers/, /\/\/ --- end lk view pure helpers/), viewCtx);
  const h = { id: 'local', slots: [
    { key: 'default', lane: 'default', capacity: 1 },
    { key: 'pool#0', lane: 'pool', capacity: 4, slot_index: 0 },
    { key: 'pool#1', lane: 'pool', capacity: 4, slot_index: 1 },
    { key: 'pool#2', lane: 'pool', capacity: 4, slot_index: 2, retired: true },
    { key: 'pool#3', lane: 'pool', capacity: 4, slot_index: 3, retired: true },
    { key: 'legacy', lane: 'legacy', capacity: 1, retired: true },
  ] };
  const hist = [
    { host_id: 'local', slot: 'pool#3' }, { host_id: 'local', slot: 'pool#3' }, { host_id: 'local', slot: 'legacy' },
    { host_id: 'local', slot: 'pool#0' }, { host_id: 'local', slot: 'default' },
    { host_id: 'w5090', slot: 'legacy' },
  ];
  const f = viewCtx.lkRetiredFold(h, hist);
  assert.deepEqual([f.n, f.m], [3, 3], 'three retired rows, three runs on them (other hosts ignored)');
  assert.deepEqual(Object.keys(f.keys).sort(), ['legacy', 'pool#2', 'pool#3']);
  assert.deepEqual([viewCtx.lkRetiredFold({ id: 'x', slots: [{ key: 'a' }] }, [{ slot: 'a' }]).n, viewCtx.lkRetiredFold(null, null).n], [0, 0]);
  // Every row of a retired host is retired, whatever its own flag says.
  const gone = viewCtx.lkRetiredFold({ id: 'oldbox', retired: true, slots: [{ key: 'heavy' }, { key: 'light' }] }, [{ host_id: 'oldbox', slot: 'heavy' }]);
  assert.deepEqual([gone.n, gone.m], [2, 1]);
  const live = h.slots.filter(sl => !f.keys[sl.key]), caps = viewCtx.lkLaneCounts(live);
  assert.deepEqual([caps.pool, caps.default, caps.legacy], [2, 1, undefined]);
  // The lane head shows the non-retired count; data-capacity keeps sl.capacity.
  assert.equal(viewCtx.lkSlotCapText(h.slots[1], null, caps.pool), 'js.lk.slot.cap:2');
  assert.equal(viewCtx.lkSlotCapText({ capacity: 6, base_capacity: 2 }, null, 4), 'js.lk.slot.cap_elastic:2,4');
  assert.equal(viewCtx.lkSlotCapText({ capacity: 6, base_capacity: 2 }), 'js.lk.slot.cap_elastic:2,6');
  // Fold copy exists in every table with both placeholders.
  for (const f2 of fs.readdirSync(path.join(assets, '../../wsi18n/tables')).filter(n => n.endsWith('.json'))) {
    const t = JSON.parse(fs.readFileSync(path.join(assets, '../../wsi18n/tables', f2), 'utf8'));
    assert.match(t['js.lk.retired.fold'], /\{0\}[^]*\{1\}|\{1\}[^]*\{0\}/, f2);
    assert.ok(t['js.lk.retired.host'] && t['js.lk.retired.slot'], f2);
    assert.equal(['js.lk.clear', 'js.lk.clear.done', 'js.lk.clear.title'].some(k => k in t), false, f2 + ': clear-history copy is gone');
  }
});

test('lock view reads: the closed pill reads history=0 into lk.pill, the open modal reads the full view', async () => {
  const { env, Element } = telemetryEnv();
  env.lkTrig = new Element('button');
  const urls = [], pending = [];
  env.fetch = url => new Promise(resolve => { urls.push(url); pending.push(resolve); });
  const flush = async () => { for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r)); };
  const reply = async (body, status = 200) => { pending.shift()({ ok: status === 200, status, json: async () => body }); await flush(); };
  const view = extra => Object.assign({ summary: { active: 1 }, hosts: [{ id: 'local', name: 'local', domain: 'local', slots: [] }], active: [{ host_id: 'local' }], queued: [], history: [] }, extra);
  const project = value => env.window.WsLockPool.groupLockView(value);
  assert.equal(env.lkLoadUrl(false), '/api/locks?history=0');
  assert.equal(env.lkLoadUrl(true), '/api/locks');
  assert.doesNotMatch(modelSrc, /history\/clear|lkClear/, 'clear history is gone');

  // Closed: the rail event reads the cheap pill view, which never becomes lk.view.
  env.lkOnRailEvent({ rev: 4 });
  assert.deepEqual(urls, ['/api/locks?history=0']);
  const pill = view();
  await reply(pill);
  const projectedPill = project(pill);
  assert.deepEqual([env.lk.view, env.lk.pill, env.lk.live], [null, projectedPill, projectedPill]);
  assert.equal(env.lk.pill, env.lk.live, 'pill and live share the same projected snapshot');
  assert.match(env.lkTrig.title, /1 local/, 'the pill reads lk.live');
  env.lkOnRailEvent({ rev: 4 });
  assert.equal(urls.length, 1, 'the same revision with the pill loaded is a no-op while closed');

  // Opening mid-flight: the in-flight pill read is followed by a full read.
  env.lkOnRailEvent({ rev: 5 });
  assert.equal(urls.at(-1), '/api/locks?history=0');
  env.lk.open = true; env.lkLoad(); // lkOpen always calls lkLoad
  assert.equal(urls.length, 2, 'coalesced behind the in-flight read');
  const late = view();
  await reply(late);
  assert.equal(env.lk.view, null, 'a history=0 response never becomes lk.view, even with the modal open');
  assert.deepEqual(env.lk.pill, project(late));
  assert.deepEqual(urls.slice(2), ['/api/locks']);
  const full = view({ history: [{ attempt_id: 'h1', host_id: 'local' }] });
  await reply(full);
  const projectedFull = project(full);
  assert.deepEqual([env.lk.view, env.lk.live, urls.length], [projectedFull, projectedFull, 3]);
  assert.equal(env.lk.view, env.lk.live, 'view and live share the same projected snapshot');
  env.lkOnRailEvent({ rev: 5 });
  assert.equal(urls.length, 3, 'the same revision with the full view loaded is a no-op while open');

  // Even without a coalesced request, a pill read landing with the modal open is followed by a full read.
  env.lk.open = false; env.lkLoad();
  assert.equal(urls.at(-1), '/api/locks?history=0');
  env.lk.open = true;
  await reply(view());
  assert.equal(urls.at(-1), '/api/locks');
  await reply(full);

  // Open after a pill read at an unchanged revision still reads the full view.
  env.lk.open = false; env.lk.view = null;
  env.lkOnRailEvent({ rev: 6 });
  await reply(view());
  const before = urls.length;
  env.lk.open = true; env.lkLoad();
  assert.deepEqual(urls.slice(before), ['/api/locks'], 'opening reads the full view whatever the revision');
  await reply(full);
  assert.deepEqual(env.lk.view, projectedFull);

  // A failed pill read errors only the pill.
  const loadedFull = env.lk.view;
  env.lk.open = false; env.lkLoad();
  await reply(null, 500);
  assert.equal(env.lk.view, loadedFull, 'lk.view is untouched');
  assert.deepEqual([env.lk.pill.error, env.lk.live.error], ['500', '500']);
  assert.equal(env.lkTrig.getAttribute('data-state'), 'error');
  assert.equal(env.lk.busy, false);
});

test('fallback label helpers, requested_lane search, fold-hidden predicate, UTF-8 base64, and reply validation', () => {
  const fbItem = { host_id: 'local', lane: 'default', slot: 'default', requested_lane: 'heavy', lane_fallback: true, command: 'go test ./...' };
  const normalItem = { host_id: 'local', lane: 'default', slot: 'default', command: 'go test ./...' };
  assert.equal(ctx.lkFallbackLane(fbItem), 'heavy');
  assert.equal(ctx.lkFallbackLane(normalItem), '');
  assert.equal(ctx.lkFallbackLane({ lane_fallback: true, requested_lane: '' }), '');
  assert.equal(ctx.lkFallbackText(fbItem, k => k === 'js.lk.lane.fallback' ? 'not in lane profile (default fallback)' : k), 'heavy · not in lane profile (default fallback)');
  assert.equal(ctx.lkFallbackText(fbItem, k => k === 'js.lk.lane.fallback' ? '프로필 미등록 (default 폴백)' : k), 'heavy · 프로필 미등록 (default 폴백)');
  assert.equal(ctx.lkFallbackText(normalItem, k => k), '');

  // lkMatch searches requested_lane so filtering by an undeclared requested lane finds fallback items.
  assert.equal(ctx.lkMatch('all', 'heavy', 'active', fbItem, 'Local'), true);
  assert.equal(ctx.lkMatch('all', 'heavy', 'active', normalItem, 'Local'), false);

  // lkIsSlotHidden matches lkHostGroup / lkRetiredFold semantics.
  const view = {
    hosts: [
      { id: 'local', slots: [{ key: 'default', lane: 'default' }, { key: 'legacy', lane: 'legacy', retired: true }] },
      { id: 'oldbox', retired: true, slots: [{ key: 'default', lane: 'default', retired: true }] },
    ],
  };
  assert.equal(ctx.lkIsSlotHidden(view, {}, 'local', 'default'), false);
  assert.equal(ctx.lkIsSlotHidden(view, {}, 'local', 'legacy'), true);
  assert.equal(ctx.lkIsSlotHidden(view, { local: true }, 'local', 'legacy'), false);
  assert.equal(ctx.lkIsSlotHidden(view, {}, 'local', null), false);
  assert.equal(ctx.lkIsSlotHidden(view, {}, 'oldbox', 'default'), true);
  assert.equal(ctx.lkIsSlotHidden(view, {}, 'oldbox', null), true);
  assert.equal(ctx.lkIsSlotHidden(view, { oldbox: true }, 'oldbox', 'default'), false);

  // UTF-8 base64 handles non-Latin1 strings without losing characters.
  const utf8Ctx = vm.createContext({ TextEncoder, btoa });
  vm.runInContext(extractBlock(modelSrc, /\/\/ --- lk pure helpers/, /\/\/ --- end lk pure helpers/), utf8Ctx);
  const sample = '# Lock Monitor Trace\n프로필 미등록 (default 폴백) — 🚀';
  const encoded = utf8Ctx.lkEncodeUtf8Base64(sample);
  assert.equal(Buffer.from(encoded, 'base64').toString('utf8'), sample);

  // Strict reply shape check mirrors POST /s/<rid>/message.
  assert.equal(ctx.lkAnalyzeValidReply({ id: '20261211T120000.123456789Z-abcdef01', textFiles: 1 }), true);
  assert.equal(ctx.lkAnalyzeValidReply({ id: '20261211T120000.123456789Z-abcdef01', textFiles: 0 }), false);
  assert.equal(ctx.lkAnalyzeValidReply({ id: 'not-an-id', textFiles: 1 }), false);
  assert.equal(ctx.lkAnalyzeValidReply(null), false);
});

test('telemetry rings keep prototype-named physical hosts isolated and ignore inherited aliases', () => {
  const { env } = telemetryEnv();
  assert.equal(typeof env.window.WsLockPool.poolMetric, 'function');
  const ids = ['constructor', '__proto__', 'toString'];
  env.lk.open = true;
  env.lk.view = env.window.WsLockPool.groupLockView({
    hosts: ids.map(id => ({ id, name: id, domain: 'remote' })),
    active: [], queued: [], history: []
  });
  env.lk.metrics = { hosts: {} };
  for (const id of ids) assert.equal(env.lkHostM(id), null, 'inherited object properties are not telemetry');
  assert.doesNotThrow(() => env.lkSeriesCollect());
  env.lk.metrics = { hosts: Object.fromEntries(ids.map((id, i) => [id, {
    status: 'ok', series: [{ ts: NOW - 5000, cpu_pct: 20 + i, mem_pct: 30, disk_read_bps: 0, disk_write_bps: 0 }]
  }])) };
  assert.doesNotThrow(() => env.lkSeriesCollect());
  ids.forEach((id, i) => {
    assert.ok(Object.hasOwn(env.lkSeries, id));
    assert.equal(env.lkSeries[id].length, 1);
    assert.equal(env.lkSeries[id][0].cpu_pct, 20 + i);
    assert.ok(Object.hasOwn(env.lkSeriesSources, id));
  });
});

test('elastic hidden rows resolve shared aliases and coexist with independent retired folds', () => {
  const view = { hosts: [{
    id: 'pool', aliases: ['a', 'b'],
    slots: [{ key: 'base' }, { key: 'elastic' }, { key: 'retired', retired: true }],
  }] };
  const idle = { pool: new Set(['elastic']) };
  for (const alias of ['pool', 'a', 'b']) {
    assert.equal(ctx.lkIsSlotHidden(view, {}, alias, 'base', {}, idle), false);
    assert.equal(ctx.lkIsSlotHidden(view, {}, alias, 'elastic', {}, idle), true);
    assert.equal(ctx.lkIsSlotHidden(view, {}, alias, 'elastic', { pool: true }, idle), false);
    assert.equal(ctx.lkIsSlotHidden(view, { pool: true }, alias, 'elastic', {}, idle), true);
    assert.equal(ctx.lkIsSlotHidden(view, {}, alias, 'retired', { pool: true }, idle), true);
    assert.equal(ctx.lkIsSlotHidden(view, { pool: true }, alias, 'retired', {}, idle), false);
    assert.equal(ctx.lkIsSlotHidden(view, {}, alias, null, {}, idle), false);
    assert.equal(ctx.lkIsSlotHidden(view, {}, alias, 'elastic', {}, { pool: new Set() }), false);
  }
  assert.equal(ctx.lkIsSlotHidden(view, {}, 'unrelated', 'elastic', {}, idle), false);
});

// The classic view also ships without the optional compiled frontend bundle.
test('idle elastic selection preserves all rows when the compiled helper is unavailable', () => {
  const selection = viewSrc.slice(viewSrc.indexOf('    var idle = '), viewSrc.indexOf('    if (idle.size) lk.elasticKeys'));
  assert.ok(selection.includes('idleElasticKeys'));
  for (const pool of [undefined, {}]) {
    const env = vm.createContext({ window: { WsLockPool: pool }, h: {}, act: [], hist: [], b: {} });
    vm.runInContext(selection, env);
    assert.equal(env.idle.size, 0);
  }
});
