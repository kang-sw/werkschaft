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
  const g = { rendered: 0, tips: 0, frames: [], cancelled: 0, captured: [], released: [], cls: new Set(), reduced: false, wl: new Map() };
  const clock = { now: NOW };
  const env = vm.createContext({
    Date: class extends Date { static now() { return clock.now; } },
    Math,
    window: {
      matchMedia: () => ({ matches: g.reduced }),
      // Window listeners the gesture arms for one press, by event name.
      addEventListener(t, fn) { if (!g.wl.has(t)) g.wl.set(t, new Set()); g.wl.get(t).add(fn); },
      removeEventListener(t, fn) { if (g.wl.has(t)) g.wl.get(t).delete(fn); },
    },
    lkTipHide() { g.tips++; },
    lkRenderTimeline() { g.rendered++; },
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
  const span = H, live = NOW - 0.75 * span, oldest = NOW - 48 * H - 0.25 * span;
  const m = ctx.lkFlingMove(live - H, span, 100, 1000, NOW);
  near(m.start, live - H - 0.1 * span, 1e-6);
  assert.equal(m.hit, '');
  const fwd = ctx.lkFlingMove(live - 0.01 * span, span, -100, 1000, NOW);
  assert.deepEqual({ ...fwd }, { start: live, hit: 'max' }, 'forward stops at the live edge');
  const back = ctx.lkFlingMove(oldest + 0.01 * span, span, 100, 1000, NOW);
  assert.deepEqual({ ...back }, { start: oldest, hit: 'min' }, 'back stops at 48 h');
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
