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

const MIN = 60000;
const near = (a, b, eps, msg) => assert.ok(Math.abs(a - b) <= (eps == null ? 1e-6 : eps), (msg || '') + ' ' + a + ' vs ' + b);

test('a live view pins NOW at 75% with a 1/4 runway for any span', () => {
  for (const span of [2 * MIN, 15 * MIN, H, 9 * H, 24 * H, 48 * H]) {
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

test('span clamps to 2 min .. 48 h and presets stay inside', () => {
  assert.equal(ctx.lkClampSpan(1), 2 * MIN);
  assert.equal(ctx.lkClampSpan(1e15), 48 * H);
  assert.equal(ctx.lkClampSpan(NaN), 9 * H);
  assert.equal(ctx.lkView(NOW, 5, true, 0).span, 2 * MIN);
  assert.equal(ctx.lkView(NOW, 1e15, true, 0).span, 48 * H);
  assert.deepEqual(Array.from(ctx.LK_PRESETS), [0.25, 1, 3, 9, 24]);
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
      assert.ok(z.span >= 2 * MIN && z.span <= 48 * H);
    }
  }
  assert.equal(ctx.lkZoomAt(start, span, 1e-9, 0.5, NOW).span, 2 * MIN, 'zooming in bottoms out at 2 min');
  assert.equal(ctx.lkZoomAt(start, span, 1e9, 0.5, NOW).span, 48 * H, 'zooming out tops out at 48 h');
  // A cursor outside the track clamps to the edge fraction.
  assert.deepEqual({ ...ctx.lkZoomAt(start, span, 2, -3, NOW) }, { ...ctx.lkZoomAt(start, span, 2, 0, NOW) });
  assert.deepEqual({ ...ctx.lkZoomAt(start, span, 2, 9, NOW) }, { ...ctx.lkZoomAt(start, span, 2, 1, NOW) });
});

test('panning follows the drag and clamps to 48 h back and the live runway', () => {
  const span = H, live = NOW - 0.75 * span, oldest = NOW - 48 * H - 0.25 * span;
  assert.equal(ctx.lkLiveStart(NOW, span), live);
  assert.equal(ctx.lkOldestStart(NOW, span), oldest);
  // Dragging right 100 px of a 1000 px track moves back 10% of the span.
  near(ctx.lkPanTo(live - H, 100, 1000, span, NOW), live - H - 0.1 * span, 1e-6);
  near(ctx.lkPanTo(live - H, -100, 1000, span, NOW), live - H + 0.1 * span, 1e-6);
  assert.equal(ctx.lkPanTo(live - H, 1e9, 1000, span, NOW), oldest, 'back is capped at 48 h of history plus runway');
  assert.equal(ctx.lkPanTo(live - H, -1e9, 1000, span, NOW), live, 'forward is capped at the live runway');
  assert.equal(ctx.lkPanTo(live, -50, 1000, span, NOW), live, 'live cannot be dragged past NOW');
  assert.equal(ctx.lkPanTo(live, 50, 0, span, NOW), live, 'a zero-width track is inert');
  const b = ctx.lkView(NOW, span, false, NOW - 100 * H);
  assert.equal(b.viewStart, oldest);
  assert.equal(b.oldest, true);
  assert.equal(b.follow, false);
  // The full 48 h span still fits.
  const wide = ctx.lkView(NOW, 48 * H, false, NOW - 1000 * H);
  assert.equal(wide.viewStart, NOW - 48 * H - 12 * H);
  assert.equal(ctx.lkView(NOW, 48 * H, true, 0).viewEnd, NOW + 12 * H);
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
});

test('nice-interval ticks give ~5-8 aligned ticks for any span and width', () => {
  const want = { [2 * MIN]: 15000, [15 * MIN]: 2 * MIN, [H]: 10 * MIN, [6 * H]: H, [48 * H]: 6 * H };
  for (const span of [2 * MIN, 15 * MIN, H, 6 * H, 48 * H]) {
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
  assert.equal(ctx.lkNiceInterval(1e12, 1200), 12 * H, 'the ladder tops out at 12 h');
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

test('idle: the only timer is the 1s interval gated on open and visible; a frame exists only per gesture', () => {
  for (const src of [modelSrc, viewSrc]) assert.doesNotMatch(src, /setTimeout/);
  assert.doesNotMatch(modelSrc, /requestAnimationFrame/);
  assert.doesNotMatch(viewSrc, /setInterval/);
  // The single one-shot frame lives in lkSchedule, never re-arms itself, and
  // nothing but a gesture handler calls it.
  assert.equal(viewSrc.match(/requestAnimationFrame\(/g).length, 1);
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

// The gesture handlers run against stub DOM state on a pinned clock: a 1000 px
// track at x=100, the modal open, one live view.
function gestureEnv() {
  const g = { rendered: 0, tips: 0, frames: [], cancelled: 0, captured: [], released: [], cls: new Set() };
  const clock = { now: NOW };
  const env = vm.createContext({
    Date: class extends Date { static now() { return clock.now; } },
    Math,
    lkTipHide() { g.tips++; },
    lkRenderTimeline() { g.rendered++; },
    requestAnimationFrame(fn) { g.frames.push(fn); return g.frames.length; },
    cancelAnimationFrame() { g.cancelled++; },
  });
  vm.runInContext(extractBlock(modelSrc, /\/\/ --- lk pure helpers/, /\/\/ --- end lk pure helpers/), env);
  env.lk = {
    open: true, span: 9 * H, follow: true, start: 0, tw: 1000, raf: 0, drag: null, noClick: false,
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
  assert.equal(g4.lk.span, 48 * H);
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

// The preview demo lives in one marked block and stays deterministic for a given anchor.
test('demo fixture: 2 running, 1 queued, a 48 h spread of history, valid lanes', () => {
  const demoSrc = extractBlock(modelSrc, /  \/\/ --- lk demo/, /  \/\/ --- end lk demo/);
  assert.match(modelSrc, /LIVE-SOURCE PREVIEW DEMO — remove before final merge/);
  const dctx = vm.createContext({ window: { localStorage: { getItem: () => '0' } }, Date, lk: {} });
  vm.runInContext(demoSrc, dctx);
  assert.equal(dctx.lk.demo, false, 'a stored "0" turns the demo off');
  const d = dctx.lkDemoView(NOW);
  assert.deepEqual(JSON.parse(JSON.stringify(dctx.lkDemoView(NOW))), JSON.parse(JSON.stringify(d)), 'deterministic');
  assert.equal(d.active.length, 2);
  assert.equal(d.queued.length, 1);
  assert.ok(d.history.length >= 10 && d.history.length <= 12, 'history ' + d.history.length);
  const slotsOf = id => d.hosts.find(h => h.id === id).slots.map(s => s.key);
  for (const x of [...d.active, ...d.queued, ...d.history]) assert.ok(slotsOf(x.host_id).includes(x.slot), x.attempt_id + ' sits on a real slot');
  const ids = [...d.active, ...d.queued, ...d.history].map(x => x.attempt_id);
  assert.equal(new Set(ids).size, ids.length, 'unique ids');
  const ago = x => NOW - x.finished_at;
  for (const [lo, hi] of [[3.5 * MIN, 4.5 * MIN], [17 * MIN, 19 * MIN], [49 * MIN, 51 * MIN], [2.1 * H, 2.3 * H], [6.4 * H, 6.6 * H], [15.9 * H, 16.1 * H], [33.9 * H, 34.1 * H]]) {
    assert.ok(d.history.some(x => ago(x) >= lo && ago(x) <= hi), 'history around ' + lo / MIN + 'm ago');
  }
  assert.ok(d.history.every(x => ago(x) < 48 * H && x.started_at < x.finished_at && x.duration_ms === x.finished_at - x.started_at && x.duration_ms >= 45000 && x.duration_ms <= 28 * MIN));
  assert.ok(d.history.some(x => x.outcome === 'timeout') && d.history.some(x => x.outcome === 'fail') && d.history.some(x => x.outcome === 'fenced'));
  // One exclusive job on w5090 covers its sibling slot; the local job carries a
  // two-level subagent chain whose label holds real slashes.
  const excl = d.active.find(a => a.exclusive);
  assert.equal(excl.host_id, 'demo-w5090');
  assert.deepEqual(Array.from(excl.slots), [0, 1]);
  assert.equal(excl.session_path.lead_label, '논의');
  const local = d.active.find(a => a.host_id === 'demo-local');
  assert.equal(local.session_path.lead_label, '메인');
  assert.equal(local.session_path.subagents.length, 2);
  assert.ok(local.session_path.subagents[0].includes('/MP-WPO') && local.session_path.subagents[0].includes('/MP '));
  assert.deepEqual({ ...d.queued[0].session_path, subagents: Array.from(d.queued[0].session_path.subagents) }, { root_dir: 'devenv', branch: 'develop', lead_label: '확장', subagents: ['Playwright E2E 스모크'] });
  assert.ok(d.active.every(a => NOW - a.started_at > 0 && !a.can_fence), 'demo jobs are running and never fenceable');
  // No running job overlaps another bar on the same slot.
  for (const a of d.active) for (const x of d.history) if (x.host_id === a.host_id && x.slot === a.slot) assert.ok(x.finished_at <= a.started_at, 'history precedes the running job on ' + a.slot);
  // Merge keeps the real view behind the demo lanes and leaves it untouched.
  const real = { rev: 3, can_fence: true, summary: { active: 1 }, hosts: [{ id: 'local' }], active: [{ attempt_id: 'r' }], queued: [], history: [{ attempt_id: 'rh' }] };
  const m = dctx.lkDemoMerge(real, NOW);
  assert.deepEqual(Array.from(m.hosts, h => h.id), ['demo-w5090', 'demo-local', 'local']);
  assert.equal(m.active.length, 3);
  assert.equal(m.history.length, d.history.length + 1);
  assert.equal(m.can_fence, true);
  assert.equal(real.history.length, 1);
  assert.equal(dctx.lkDemoMerge(null, NOW).hosts.length, 2);
  // lkData serves the real view when off, a cached merge when on.
  dctx.lk.view = real;
  assert.equal(dctx.lkData(), real);
  dctx.lk.demo = true;
  dctx.lk.demoT0 = NOW;
  const first = dctx.lkData();
  assert.equal(dctx.lkData(), first, 'cached while the real view is unchanged');
  dctx.lk.view = { ...real };
  assert.notEqual(dctx.lkData(), first);
  const on = vm.createContext({ window: { localStorage: { getItem: () => null } }, Date, lk: {} });
  vm.runInContext(demoSrc, on);
  assert.equal(on.lk.demo, true, 'default ON for the preview');
  const guarded = vm.createContext({ window: { __WS_LOCKS_NO_DEMO__: true, localStorage: { getItem: () => null } }, Date, lk: {} });
  vm.runInContext(demoSrc, guarded);
  assert.equal(guarded.lk.demo, false, 'the harness guard keeps the demo off');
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
