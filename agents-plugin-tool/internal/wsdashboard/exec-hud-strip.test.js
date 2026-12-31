// Exec HUD strip: the owner strip follows the model between layouts. A folded
// job replaced or changed under unchanged counts retargets +N or the
// aggregate, redraws its corner mark and open tooltip; chip text and screen
// reader labels follow ETA, exit, signal and user-stop changes; output-only
// updates draw and measure nothing; the chips' enter memory stays bounded; and
// a refused list or a swap ends the page's stops in flight. Runs the real
// owner model (assets/generated/exec-hud-model-classic.mjs) and the complete
// classic strip script over a small DOM double with fixed widths, a fixed
// clock and recorded (never fired) timers.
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
const ownerSrc = readAssetSource('wsdashboard', 'dashboard-composer-exec.js');
const modelSrc = fs.readFileSync(path.join(assets, 'generated', 'exec-hud-model-classic.mjs'), 'utf8');

function fn(src, name) {
  const m = src.match(new RegExp('\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}'));
  assert.ok(m, 'production function exists: ' + name);
  return m[0];
}

// --- DOM double ----------------------------------------------------------------
// Compound selectors only (tag, .class, [attr], [attr="v"]), comma lists;
// [hidden] reads the hidden property. Widths come from the harness.
function matches(el, sel) {
  return sel.split(',').some((part) => {
    const s = part.trim(), re = /^([a-z]*)((?:\.[\w-]+)*)((?:\[[\w-]+(?:="[^"]*")?\])*)$/i, m = s.match(re);
    assert.ok(m, 'selector supported: ' + s);
    if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
    if (m[2] && !m[2].split('.').filter(Boolean).every((c) => el.cls.has(c))) return false;
    for (const a of m[3].match(/\[[^\]]+\]/g) || []) {
      const [, k, v] = a.match(/^\[([\w-]+)(?:="([^"]*)")?\]$/);
      if (k === 'hidden') { if (!el.hidden) return false; continue; }
      const got = el.getAttribute(k);
      if (got === null || (v !== undefined && got !== v)) return false;
    }
    return true;
  });
}
class El {
  constructor(doc, tag) {
    this.doc = doc; this.tagName = tag.toUpperCase(); this.children = []; this.parentNode = null;
    this.attrs = Object.create(null); this.cls = new Set(); this.style = {}; this.listeners = Object.create(null);
    this.text = ''; this.hidden = false; this.tabIndex = 0; this.type = ''; this.title = ''; this.id = '';
    const self = this;
    this.classList = { add: (c) => self.cls.add(c), remove: (c) => self.cls.delete(c), contains: (c) => self.cls.has(c) };
  }
  get className() { return [...this.cls].join(' '); }
  set className(v) { this.cls = new Set(String(v).split(/\s+/).filter(Boolean)); }
  get textContent() { return this.text + this.children.map((c) => c.textContent).join(''); }
  set textContent(v) { for (const c of this.children) c.parentNode = null; this.children = []; this.text = String(v); }
  get firstChild() { return this.children[0] || null; }
  get nextSibling() { const p = this.parentNode; return p ? p.children[p.children.indexOf(this) + 1] || null : null; }
  get offsetWidth() { return this.doc.width(this); }
  get scrollWidth() { return this.offsetWidth; }
  get isConnected() { let n = this; while (n.parentNode) n = n.parentNode; return n === this.doc.body; }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  removeAttribute(k) { delete this.attrs[k]; }
  appendChild(n) { return this.insertBefore(n, null); }
  insertBefore(n, before) {
    if (n === before) return n;
    if (n.parentNode) n.parentNode.removeChild(n);
    const i = before === null ? this.children.length : this.children.indexOf(before);
    assert.ok(i >= 0, 'insertBefore reference is a child');
    n.parentNode = this;
    this.children.splice(i, 0, n);
    this.doc.moves++;
    return n;
  }
  removeChild(n) {
    const i = this.children.indexOf(n);
    assert.ok(i >= 0, 'removeChild of a child');
    this.children.splice(i, 1);
    n.parentNode = null;
    if (this.doc.activeElement && n.contains(this.doc.activeElement)) this.doc.activeElement = this.doc.body;
    return n;
  }
  contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
  closest(sel) { for (let n = this; n; n = n.parentNode) if (matches(n, sel)) return n; return null; }
  querySelectorAll(sel) {
    const out = [];
    const walk = (n) => { for (const c of n.children) { if (matches(c, sel)) out.push(c); walk(c); } };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  addEventListener(k, f) { this.listeners[k] = f; }
  getBoundingClientRect() { return { left: 0, top: 400, width: this.offsetWidth, height: 20, right: this.offsetWidth, bottom: 420 }; }
  getClientRects() { return this.closest('[hidden]') || !this.isConnected ? [] : [this.getBoundingClientRect()]; }
  focus() { this.doc.activeElement = this; }
}
const WIDTH = { xslot: 100, xmore: 40, xagg: 120, xnode: 20 };
function makeDoc() {
  const doc = {
    created: 0, moves: 0, activeElement: null, hidden: false,
    width(el) { for (const c of el.cls) if (c in WIDTH) return WIDTH[c]; return 10; },
    createElement(tag) { doc.created++; return new El(doc, tag); },
    addEventListener() {}
  };
  doc.body = new El(doc, 'body');
  return doc;
}

// --- harness -----------------------------------------------------------------
const AGG = { self_running: 0, descendant_running: 0, total_running: 0, total_finished: 0 };
const T0 = 10_000_000;

// harness loads the strip over the real model. Without `owner`, the peek's
// entry points are recorded stubs (the strip's contract with it); with it, the
// complete peek script and the owner's settle step (xoSettle) are real too,
// with network and toast doubles.
function harness(opts = {}) {
  const doc = makeDoc(), clock = { now: T0 }, timers = [], toasts = [], opened = [], posts = [], resets = [];
  const composer = doc.createElement('div'), wrap = doc.createElement('span');
  wrap.className = 'sbwrap';
  const stamps = wrap.appendChild(doc.createElement('span'));
  stamps.id = 'rsbadges';
  stamps.hidden = true;
  composer.appendChild(wrap);
  doc.body.appendChild(composer);
  composer.clientWidth = opts.width || 2000;
  const layouts = { n: 0 }, roInstances = [];
  const docListeners = Object.create(null);
  doc.addEventListener = (k, f) => { (docListeners[k] ||= []).push(f); };
  doc.dispatch = (k) => { (docListeners[k] || []).forEach((f) => f()); };
  class FakeResizeObserver {
    constructor(cb) {
      this.cb = cb;
      this.observed = [];
      this.disconnected = 0;
      roInstances.push(this);
    }
    observe(el) { if (!this.observed.includes(el)) this.observed.push(el); }
    unobserve(el) { const i = this.observed.indexOf(el); if (i >= 0) this.observed.splice(i, 1); }
    disconnect() { this.disconnected++; this.observed.length = 0; }
  }
  const rafQueue = [];
  let nextRaf = 1;
  const win = {
    getComputedStyle() { layouts.n++; return { paddingLeft: '0', borderLeftWidth: '0', borderRightWidth: '0' }; },
    addEventListener() {},
    requestAnimationFrame(fn) { const id = nextRaf++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame(id) { const i = rafQueue.findIndex((x) => x.id === id); if (i >= 0) rafQueue.splice(i, 1); },
    WsToast: { show(text) { toasts.push(text); } },
    ResizeObserver: FakeResizeObserver,
    wsLayoutPhaseAssert: opts.phaseAssert || 'record'
  };
  if (opts.phaseAssert) {
    win.Element = El;
    win.document = doc;
  }
  class FakeDate extends Date { static now() { return clock.now; } }
  const ctx = {
    Date: FakeDate, doc, document: doc, composer, rid: 's1', cexecEnabled: true,
    window: win,
    ResizeObserver: FakeResizeObserver,
    requestAnimationFrame: (fn) => win.requestAnimationFrame(fn),
    cancelAnimationFrame: (id) => win.cancelAnimationFrame(id),
    wsT: (k, ...a) => [k, ...a].join(' '),
    $: id => id === stamps.id ? stamps : null,
    q: (sel, root) => (root ? root.querySelectorAll(sel) : []),
    animationRingSvg() {}, animationPhaseDelay() {}, ANIMATION_PERIOD_MS: { xring: 1000 },
    setInterval(f) { timers.push({ f, kind: 'interval' }); return timers.length; },
    setTimeout(f) { timers.push({ f, kind: 'timeout' }); return timers.length; },
    clearInterval() {}, clearTimeout() {},
    onSessionReset(f) { resets.push(f); },
    // The owner's composer-history hooks around xoSettle are not under test.
    histJobsAbsent: false, xoRetryMs: 0, xoRetryT: 0, xoWant: null,
    histDropPending() {}, histRetire() {}, bangHistOnModel() {}, histReschedule() {}, xoWanted: () => true
  };
  vm.createContext(ctx);
  vm.runInContext(schedulerSource(), ctx);
  vm.runInContext(modelSrc, ctx);
  ctx.XHM = ctx.window.WsExecHudModel;
  ctx.xoModel = ctx.XHM.createModel({ scope: 'owner', now: () => clock.now });
  vm.runInContext(hudSrc, ctx);
  if (opts.owner) {
    vm.runInContext(peekSrc + fn(ownerSrc, 'xoSettle'), ctx);
    ctx.xhStopRequest = (id, done) => posts.push({ id, done });
    ctx.xoRefresh = () => {};
  } else {
    Object.assign(ctx, {
      xhPeekOpen: () => false, xhPeekId: () => '', xhOpenPeek: (id) => opened.push(id), xhClosePeek() {},
      xhPeekSync() {}, xhPeekJobsChanged() {}, xhStopSettle() {}, xhPeekDestroy() {}, xhAskStop() {}
    });
    vm.runInContext(fn(ownerSrc, 'xoSettle'), ctx);
  }
  let cursor = 0;
  function flushFrames(maxRounds = 8) {
    let rounds = 0;
    while (rounds < maxRounds) {
      const p = win.wsLayoutScheduler.pending();
      if (!p.reads && !p.writes && !p.postReads && !p.trailingWrites && !p.frame) break;
      rafQueue.length = 0;
      ctx.wsLayoutFlush();
      rounds++;
    }
    return rounds;
  }
  const h = {
    ctx, doc, win, clock, layouts, timers, toasts, opened, posts, resets, roInstances, rafQueue, flushFrames,
    // list: one owner read answered and settled the way the owner does it.
    list(upserts, removed = [], reset = false, status = 200) {
      const m = ctx.xoModel, tok = m.issueList();
      const u = m.applyList(tok, status, status === 200 ? Object.assign({ cursor: 'c' + (++cursor), reset, upserts, removed, can_control: true }, AGG) : null);
      ctx.xoSettle(m, u, { hud: true });
      if (!opts.manualFlush) flushFrames();
      return u;
    },
    chips: () => ctx.xhSlots.map((s) => s.el),
    shownIds: () => ctx.xhShown.map((j) => j.id),
    chipButton: (id) => ctx.xhSlotById[id].el.firstChild,
    clickMore() { ctx.xhGroup.listeners.click({ target: ctx.xhMore, preventDefault() {} }); return opened[opened.length - 1]; },
    clickAgg() { ctx.xhGroup.listeners.click({ target: ctx.xhAgg, preventDefault() {} }); return opened[opened.length - 1]; },
    hover(el) { ctx.xhGroup.listeners.mouseover({ target: el }); },
    tip: () => ctx.xhTip.textContent,
    tick() { const t = timers.filter((x) => x.kind === 'interval').pop(); assert.ok(t, 'a clock runs'); t.f(); },
    // spend: what a step cost in created nodes and layout passes.
    spend(step) {
      const c = doc.created, l = layouts.n;
      step();
      return { created: doc.created - c, layouts: layouts.n - l };
    }
  };
  return h;
}

const fail = (i, extra = {}) => Object.assign({ id: 'job' + i, origin: 'user', command: 'cmd' + i, state: 'exited', exit_code: 1,
  started_at: T0 - 100_000, ended_at: T0 - 1000 - i }, extra);
const running = (i, extra = {}) => Object.assign({ id: 'run' + i, origin: 'user', command: 'run' + i, state: 'running', started_at: T0 - 5000 - i }, extra);

// --- folded target, mark and tooltip ---------------------------------------------
test('exec HUD strip: a folded head replaced by a lost job retargets +N, its mark and open tooltip, and keeps the chips', () => {
  const h = harness(), { ctx } = h;
  h.list(Array.from({ length: 13 }, (_, i) => fail(i)), [], true);
  assert.equal(ctx.xhSlots.length, 12, 'twelve chips at most');
  assert.equal(ctx.xhMore.hidden, false);
  const chips = h.chips();
  // Before: the folded job12 is the target, a failure marks +1.
  assert.equal(h.clickMore(), 'job12');
  assert.ok(ctx.xhMore.textContent.includes('×'));
  h.hover(ctx.xhMore);
  assert.ok(h.tip().includes('cmd12'));

  const spent = h.spend(() => h.list([fail(13, { state: 'lost', exit_code: undefined })], ['job12']));
  const all = ctx.xoModel.strip(T0, 12, 0);
  assert.equal(all.total, 13, 'overall count unchanged');
  assert.equal(all.worst, 'fail', 'overall mark unchanged');
  assert.equal(all.lead.id, 'job0', 'lead unchanged');
  assert.equal(h.clickMore(), 'job13', '+1 opens the job now folded');
  assert.ok(ctx.xhMore.textContent.includes('?') && !ctx.xhMore.textContent.includes('×'), 'the mark follows the folded rows');
  assert.ok(h.tip().includes('cmd13') && !h.tip().includes('cmd12'), 'the open tooltip follows');
  assert.deepEqual(h.chips(), chips, 'every chip keeps its node');
  assert.deepEqual(h.shownIds(), chips.map((_, i) => 'job' + i), 'the measured fold is kept');
  assert.equal(spent.layouts, 0, 'nothing is measured');
});

test('exec HUD strip: a replacement past the tooltip rows alone flips the folded mark', () => {
  const h = harness(), { ctx } = h;
  // Twelve drawn failures, six folded lost jobs, then one older folded failure:
  // the only failure among the folded rows sits past the tooltip's six.
  const rows = Array.from({ length: 12 }, (_, i) => fail(i))
    .concat(Array.from({ length: 6 }, (_, i) => fail(20 + i, { state: 'lost', exit_code: undefined })))
    .concat([fail(40)]);
  h.list(rows, [], true);
  assert.equal(ctx.xhFoldN, 7);
  assert.ok(ctx.xhMore.textContent.includes('×'), 'before: the hidden failure marks +7');
  h.hover(ctx.xhMore);
  const tipBefore = h.tip(), chips = h.chips();
  assert.ok(!tipBefore.includes('cmd40'), 'the failure is past the six rows');

  const spent = h.spend(() => h.list([fail(41, { state: 'lost', exit_code: undefined })], ['job40']));
  assert.equal(ctx.xoModel.strip(T0, 12, 0).worst, 'fail', 'the drawn failures keep the overall mark');
  assert.ok(ctx.xhMore.textContent.includes('?') && !ctx.xhMore.textContent.includes('×'), 'after: +7 is marked by the warnings');
  assert.equal(h.tip(), tipBefore, 'the six rows read the same');
  assert.equal(h.clickMore(), 'job20');
  assert.deepEqual(h.chips(), chips);
  assert.equal(spent.layouts, 0);
});

test('exec HUD strip: another folded row changing under an unchanged head redraws the open tooltip once', () => {
  const h = harness(), { ctx } = h;
  h.list(Array.from({ length: 16 }, (_, i) => fail(i)), [], true);
  h.hover(ctx.xhMore);
  assert.ok(h.tip().includes('cmd14 · js.xhud.sh.failed 1'));
  const chips = h.chips();
  const spent = h.spend(() => h.list([fail(14, { exit_code: 9 })]));
  assert.ok(h.tip().includes('cmd14 · js.xhud.sh.failed 9'), 'the third folded row follows');
  assert.equal(h.clickMore(), 'job12', 'the head is unchanged');
  assert.deepEqual(h.chips(), chips);
  assert.equal(spent.layouts, 0);

  // A clock tick with nothing changed rewrites nothing.
  const tipNodes = ctx.xhTip.children.slice();
  const tick = h.spend(() => { h.clock.now += 1000; h.tick(); });
  assert.deepEqual(tick, { created: 0, layouts: 0 });
  assert.deepEqual(ctx.xhTip.children, tipNodes, 'the tooltip is not rewritten');
});

test('exec HUD strip: normally ended jobs leave at once, with no quiet "ended N" pill', () => {
  const h = harness(), { ctx } = h;
  const done = (i, extra = {}) => Object.assign({ id: 'q' + i, origin: 'user', command: 'done' + i, state: 'exited', exit_code: 0,
    started_at: T0 - 900_000, ended_at: T0 - 100_000 - i }, extra);
  h.list(Array.from({ length: 7 }, (_, i) => done(i)), [], true);
  assert.equal(ctx.xhGroup.hidden, true, 'the strip hides with nothing running or failed');
  assert.equal(ctx.xhAgg.classList.contains('quiet'), false);

  // A running job shows alone; the ended ones stay off the strip.
  h.list([running(0)]);
  assert.equal(ctx.xhGroup.hidden, false);
  assert.ok(ctx.xhSlotById.run0, 'the running chip is drawn');
  assert.equal(Object.keys(ctx.xhSlotById).some(id => id.startsWith('q')), false);
});

// --- chip text and labels ------------------------------------------------------
test('exec HUD strip: queue ETA, exit code and signal rewrite that chip only; a stop leaves', () => {
  const h = harness(), { ctx } = h;
  const queued = running(0, { origin: 'user', command: 'cmd', lock_state: 'queued', queue_position: 2, lock_lane: 'build', lock_eta: 'ETA-OLD' });
  // A stopped job is a normal end: it never takes a chip.
  const stopped = fail(2, { state: 'stopped', exit_code: undefined, stopped_by_user: true });
  h.list([queued, fail(1), stopped, running(3)], [], true);
  assert.equal(ctx.xhSlotById.job2, undefined, 'a stopped job leaves the strip at once');
  const label = (id) => h.chipButton(id).getAttribute('aria-label');
  assert.ok(label('run0').includes('ETA-OLD'));
  const other = ctx.xhSlotById.run3.el;

  h.list([Object.assign({}, queued, { lock_eta: 'ETA-NEW' })]);
  assert.ok(label('run0').includes('ETA-NEW') && !label('run0').includes('ETA-OLD'), 'the label reads the new ETA');

  h.list([fail(1, { exit_code: 9 })]);
  assert.ok(ctx.xhSlotById.job1.el.textContent.includes('js.xhud.sh.failed 9'), 'the chip shows the new exit code');
  assert.ok(label('job1').includes('js.xhud.st.failed 9'));
  h.list([fail(1, { exit_code: 0, signal: 15 })]);
  assert.ok(ctx.xhSlotById.job1.el.textContent.includes('js.xhud.sh.sig 15'), 'a signal replaces the exit code');

  h.list([Object.assign({}, stopped, { stop_notice: 'sent' })]);
  assert.equal(ctx.xhSlotById.job2, undefined, 'a stop notice does not bring it back');
  assert.equal(ctx.xhSlotById.run3.el, other, 'an unchanged chip keeps its node');
});

test('exec HUD strip: output-only updates draw, measure and rewrite nothing', () => {
  const h = harness(), { ctx } = h;
  const rows = Array.from({ length: 14 }, (_, i) => running(i, { written: 0 }));
  h.list(rows, [], true);
  assert.equal(ctx.xhSlots.length, 12);
  h.hover(ctx.xhMore);
  const chips = h.chips(), tipNodes = ctx.xhTip.children.slice(), moreNodes = ctx.xhMore.children.slice();
  for (let k = 1; k <= 5; k++) {
    const spent = h.spend(() => h.list(rows.map((j) => Object.assign({}, j, { written: k * 4096, last_output_at: T0 + k }))));
    assert.deepEqual(spent, { created: 0, layouts: 0 }, 'update ' + k + ' rebuilt or measured nothing');
  }
  assert.deepEqual(h.chips(), chips);
  assert.deepEqual(ctx.xhTip.children, tipNodes);
  assert.deepEqual(ctx.xhMore.children, moreNodes);
  assert.equal(ctx.xoModel.get('run13').written, 5 * 4096, 'the model took every update');
});

// --- lifetimes ----------------------------------------------------------------
test('exec HUD strip: a same-ID lifetime replacement leaves no stale tooltip, click or chip', () => {
  const h = harness(), { ctx } = h;
  h.list(Array.from({ length: 13 }, (_, i) => fail(i)), [], true);
  h.hover(ctx.xhMore);
  assert.ok(h.tip().includes('cmd12'));
  // The folded job12's ID is reused by a newer job.
  h.list([fail(12, { command: 'newer', state: 'lost', exit_code: undefined, started_at: T0 - 50 })], ['job12']);
  assert.ok(h.tip().includes('newer') && !h.tip().includes('cmd12'), 'the folded tooltip reads the new lifetime');
  assert.ok(ctx.xhMore.textContent.includes('?'));
  assert.equal(h.clickMore(), 'job12');
  assert.equal(ctx.xhFolded[0].command, 'newer', 'the target is the new lifetime');

  // A drawn chip's ID is reused: its chip is the new job's, entering once.
  const first = ctx.xhSlotById.job0.el;
  h.hover(h.chipButton('job0'));
  assert.ok(h.tip().includes('cmd0'));
  h.list([fail(0, { command: 'reborn', ended_at: T0 - 1000 })], ['job0']);
  assert.notEqual(ctx.xhSlotById.job0.el, first);
  assert.ok(h.chipButton('job0').classList.contains('enter'), 'a new lifetime enters');
  assert.ok(h.tip().includes('reborn') && !h.tip().includes('cmd0'), 'the job tooltip reads the new lifetime');
  h.list([fail(0, { command: 'reborn', ended_at: T0 - 1000, exit_code: 3 })]);
  assert.ok(!h.chipButton('job0').classList.contains('enter'), 'and only once');
});

test('exec HUD strip: an ordinary reset keeps the enter memory; new jobs enter once', () => {
  const h = harness(), { ctx } = h;
  h.list([running(0), running(1)], [], true);
  assert.ok(h.chipButton('run0').classList.contains('enter'));
  h.list([running(0), running(1), running(2)], [], true);
  assert.ok(!h.chipButton('run0').classList.contains('enter'), 'a same-lifetime reset does not replay');
  assert.ok(!h.chipButton('run1').classList.contains('enter'));
  assert.ok(h.chipButton('run2').classList.contains('enter'), 'the new job enters');
  assert.equal(ctx.xoModel.size, 3);
});

test('exec HUD strip: the enter memory stays bounded by retained jobs across repeated withdrawals', () => {
  const h = harness(), { ctx } = h;
  const held = () => Object.keys(ctx.xhBuilt).length;
  h.list([running(0, { id: 'keep' })], [], true);
  for (let i = 1; i <= 150; i++) {
    // A drawn job withdrawn directly.
    h.list([running(i)]);
    h.list([], ['run' + i]);
    // A job that ends, fades out of the strip, and is evicted while not drawn.
    const done = { id: 'f' + i, origin: 'user', command: 'f', state: 'running', started_at: h.clock.now };
    h.list([done]);
    h.list([Object.assign({}, done, { state: 'exited', exit_code: 0, ended_at: h.clock.now })]);
    h.clock.now += 20_000;
    ctx.xhRender(false);
    assert.equal(ctx.xhSlotById['f' + i], undefined, 'faded out of the strip');
    h.list([], ['f' + i]);
    assert.ok(held() <= ctx.xoModel.size, 'cycle ' + i + ': ' + held() + ' held for ' + ctx.xoModel.size + ' retained');
  }
  assert.deepEqual(Object.keys(ctx.xhBuilt), ['keep']);
  // A refused list unmounts the strip and forgets every lifetime.
  h.list([], [], false, 403);
  assert.equal(held(), 0);
});

test('exec HUD strip: a session swap forgets drawn lifetimes, so a same ID enters in the next session', () => {
  const h = harness(), { ctx } = h;
  h.list([running(0)], [], true);
  assert.equal(ctx.xhBuilt.run0, true);
  ctx.xoModel.resetSession();
  h.resets.forEach((f) => f());
  assert.equal(Object.keys(ctx.xhBuilt).length, 0);
  ctx.xoModel = ctx.XHM.createModel({ scope: 'owner', now: () => h.clock.now });
  h.list([running(0, { command: 'next session' })], [], true);
  assert.ok(h.chipButton('run0').classList.contains('enter'));
});

// --- measured capacity and clocks -------------------------------------------------
test('exec HUD strip: twelve chips at most, measured folding, and clocks that tick in place', () => {
  const h = harness({ width: 5000 }), { ctx } = h;
  h.list(Array.from({ length: 20 }, (_, i) => running(i)), [], true);
  assert.equal(ctx.xhSlots.length, 12, 'only as many chips as can ever fit are built');
  assert.equal(ctx.xhShown.length, 12);
  assert.ok(ctx.xhMore.textContent.startsWith('+8'));
  const el = ctx.xhSlots[0].el.querySelector('.xel');
  const before = el.textContent, chips = h.chips();
  const spent = h.spend(() => { h.clock.now += 1000; h.tick(); });
  assert.notEqual(el.textContent, before, 'the elapsed clock moved');
  assert.deepEqual(spent, { created: 0, layouts: 0 });
  assert.deepEqual(h.chips(), chips);

  // A narrower strip folds by measurement: 100px chips with 6px gaps and +N.
  const n = harness({ width: 500 });
  n.list(Array.from({ length: 20 }, (_, i) => running(i)), [], true);
  assert.equal(n.ctx.xhShown.length, 4);
  assert.ok(n.ctx.xhMore.textContent.startsWith('+16'));
  assert.equal(n.clickMore(), n.ctx.xoModel.foldedJobs(4, 1)[0].id);
});

test('exec HUD strip: a stamp resize charges only the visible viewport and one gap', () => {
  const h = harness({ width: 500 }), { ctx } = h;
  const stamps = ctx.$('rsbadges');
  Object.defineProperties(stamps, {
    offsetWidth: { get: () => stamps.clientWidth },
    scrollWidth: { value: 1200 },
  });
  stamps.clientWidth = 0;
  h.list(Array.from({ length: 8 }, (_, i) => running(i)), [], true);
  const ro = h.roInstances[0];
  assert.ok(ro.observed.includes(stamps));
  assert.equal(ctx.xhShown.length, 4);
  function resize(width) {
    stamps.hidden = width === 0;
    stamps.clientWidth = width;
    ro.cb([{ target: stamps, borderBoxSize: [{ inlineSize: width, blockSize: width ? 24 : 0 }] }]);
    h.flushFrames();
  }
  // Three 100px slots, three 6px gaps and +N (40px) need 358px.
  resize(136);
  assert.equal(ctx.xhShown.length, 3);
  assert.ok(ctx.xhMore.textContent.startsWith('+5'));
  resize(137);
  assert.equal(ctx.xhShown.length, 2);
  assert.ok(ctx.xhMore.textContent.startsWith('+6'));
  resize(0);
  assert.equal(ctx.xhShown.length, 4);
  assert.deepEqual(Array.from(h.win.wsLayoutScheduler.violations), []);
});

// --- stops in flight across a refusal ---------------------------------------------
test('exec HUD strip: a refused list ends the page stop in flight, a late failure shows nothing', () => {
  const h = harness({ owner: true }), { ctx } = h;
  h.list([running(0, { origin: 'user', command: 'old command' })], [], true);
  ctx.xhDoStop('run0');
  assert.equal(h.posts.length, 1);
  assert.ok('run0' in ctx.xhStopReq);
  const u = h.list([], [], false, 403);
  assert.equal(u.absent, true);
  assert.equal(ctx.xhAbsent, true);
  assert.deepEqual(Object.keys(ctx.xhStopReq), [], 'the marker goes with the strip');
  h.posts[0].done({ ok: false, status: 409 }, null, 'late conflict');
  assert.deepEqual(h.toasts, [], 'the old command is not toasted');
});

test('exec HUD strip: a stop in flight holds across 304, unchanged rows, reads and a same-lifetime reset', () => {
  const h = harness({ owner: true }), { ctx } = h, m = () => ctx.xoModel;
  h.list([running(0, { origin: 'user', command: 'current command' }), running(1)], [], true);
  ctx.xhDoStop('run0');
  h.list([], [], false, 304);
  h.list([running(1, { written: 10 })]);
  const tok = m().issueRead('run0', 'output');
  ctx.xhOnRead(m().applyRead(tok, { id: 'run0', state: 'running', written: 20 }));
  h.list([running(0, { origin: 'user', command: 'current command' }), running(1)], [], true);
  assert.equal(m().isStopping('run0'), true, 'still stopping');
  assert.ok('run0' in ctx.xhStopReq, 'still in flight');
  h.posts[0].done({ ok: false, status: 409 }, null, 'actual conflict');
  assert.equal(h.toasts.length, 1, 'the current stop failure is shown');
  assert.ok(h.toasts[0].includes('current command'));
  assert.equal(m().isStopping('run0'), false);
});

// --- ResizeObserver coalescing, quiescence, no-flash, phase-purity, hidden & unmount ---
test('exec HUD strip: ResizeObserver bursts coalesce, deduplicate jitter, quiesce with zero flash and zero phase violations', () => {
  const h = harness({ width: 500, manualFlush: true, phaseAssert: 'record' }), { ctx, doc, win } = h;
  const cbadges = doc.createElement('div');
  cbadges.className = 'cbadges';
  cbadges.clientWidth = 500;
  ctx.composer.appendChild(cbadges);
  // Seed 8 running jobs; probe frame must never expose overflow slots visibly.
  h.list(Array.from({ length: 8 }, (_, i) => running(i)), [], true);
  assert.equal(ctx.xhSlots.length, 8);
  // Frame 1: probe write phase (every probed element is out-of-flow visibility:hidden).
  ctx.wsLayoutFlush();
  const visibleExposedDuringProbe = ctx.xhSlots.filter((s) => !s.el.hidden && s.el.style.visibility !== 'hidden');
  assert.equal(visibleExposedDuringProbe.length, 0, 'probe frame never exposes overflow slots visibly');
  // Frame 2: read + final apply write phase.
  ctx.wsLayoutFlush();
  assert.equal(ctx.xhShown.length, 4, 'fits 4 chips at 500px');
  assert.equal(ctx.xhSlots.filter((s) => !s.el.hidden).length, 4, 'only fitted slots remain unhidden');
  assert.deepEqual(Array.from(win.wsLayoutScheduler.violations), [], 'initial probe+layout emits zero phase violations');

  const ro = h.roInstances[0];
  assert.ok(ro, 'ResizeObserver created');
  // Seed initial observer box for cbadges.
  ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: 500, blockSize: 24 }] }]);
  h.flushFrames();

  // Identical and sub-pixel-jitter notifications schedule zero frames and zero DOM work.
  const aggChildrenBefore = ctx.xhAgg.children.slice();
  const layoutsBefore = h.layouts.n;
  ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: 500, blockSize: 24 }] }]);
  ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: 500.3, blockSize: 23.8 }] }]);
  assert.equal(win.wsLayoutScheduler.pending().reads, 0, 'sub-pixel/identical RO queues no read');
  assert.equal(win.wsLayoutScheduler.pending().writes, 0, 'sub-pixel/identical RO queues no write');
  assert.equal(h.layouts.n, layoutsBefore);

  // Single external resize burst (380px -> 370px -> 360px) coalesces to 1 read+write pass,
  // never unhides overflow slots, and quiesces with zero further observer-driven passes.
  cbadges.clientWidth = 360;
  ctx.composer.clientWidth = 360;
  ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: 380, blockSize: 24 }] }]);
  ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: 370, blockSize: 24 }] }]);
  ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: 360, blockSize: 24 }] }]);
  assert.equal(win.wsLayoutScheduler.pending().reads, 1, 'burst resizes coalesce to 1 read job');
  const rounds = h.flushFrames();
  assert.equal(rounds, 1, 'steady-state cached resize completes in 1 frame pass');
  assert.equal(ctx.xhShown.length, 3, 'narrower strip folds to 3 chips');
  assert.equal(ctx.xhSlots.filter((s) => !s.el.hidden).length, 3, 'overflow slots stay hidden');
  assert.deepEqual(ctx.xhAgg.children, aggChildrenBefore, 'steady-state resize does not rebuild xhAgg');
  // Quiescence: post-layout RO echo with same dimensions queues nothing.
  ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: 360, blockSize: 24 }] }]);
  assert.equal(win.wsLayoutScheduler.pending().reads, 0, 'quiescence: zero further observer passes');
  assert.deepEqual(Array.from(win.wsLayoutScheduler.violations), [], 'steady-state resize emits zero phase violations');

  // Hidden-tab suppression: RO while hidden does zero work and replays once on show.
  doc.hidden = true;
  cbadges.clientWidth = 500;
  ctx.composer.clientWidth = 500;
  ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: 500, blockSize: 24 }] }]);
  assert.equal(win.wsLayoutScheduler.pending().reads, 0, 'hidden tab queues zero work');
  doc.hidden = false;
  doc.dispatch('ws-page-visibility');
  assert.equal(win.wsLayoutScheduler.pending().reads, 1, 'visibility restore queues one resync pass');
  h.flushFrames();
  assert.equal(ctx.xhShown.length, 4, 'visibility restore resyncs strip width');
  assert.deepEqual(Array.from(win.wsLayoutScheduler.violations), [], 'visibility restore emits zero phase violations');

  // xhUnmount cancels pending layout work WITHOUT disconnecting xhRo or dropping external badges.
  const extBadge = doc.createElement('button');
  ctx.xhRo.observe(extBadge);
  cbadges.clientWidth = 260;
  ctx.composer.clientWidth = 260;
  ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: 260, blockSize: 24 }] }]);
  assert.equal(win.wsLayoutScheduler.pending().reads, 1);
  ctx.xhUnmount();
  assert.equal(win.wsLayoutScheduler.pending().reads, 0, 'xhUnmount cancels pending read job');
  assert.equal(win.wsLayoutScheduler.pending().writes, 0, 'xhUnmount cancels pending write job');
  assert.equal(ro.disconnected, 0, 'xhUnmount keeps xhRo connected');
  assert.ok(ro.observed.includes(extBadge), 'xhUnmount preserves external badge observation');
});

test('exec HUD strip: open tooltip follow, rebuilt-chip focus preservation, and write-driven RO settle emit zero phase violations', () => {
  const h = harness({ width: 500, manualFlush: true, phaseAssert: 'record' }), { ctx, doc, win } = h;
  const cbadges = doc.createElement('div');
  cbadges.className = 'cbadges';
  cbadges.clientWidth = 500;
  ctx.composer.appendChild(cbadges);

  // Sanity-check that our Element prototype instrumentation actually catches a write-phase geometry read.
  ctx.wsWritePhase(() => { cbadges.getBoundingClientRect(); }, { owner: {}, key: 'sanity' });
  h.flushFrames();
  assert.ok(win.wsLayoutScheduler.violations.length > 0, 'instrumented El catches write-phase geometry reads');
  win.wsLayoutScheduler.violations.length = 0;

  // 1. Open tooltip on surviving visible chip + job list update rebuilding another chip -> phase-pure follow.
  h.list([running(0, { command: 'first cmd' }), running(1, { command: 'second cmd', lock_state: 'queued', queue_position: 2, lock_lane: 'build', lock_eta: '30s' })], [], true);
  h.flushFrames();
  h.hover(h.chipButton('run0'));
  h.flushFrames();
  assert.equal(ctx.xhTip.hidden, false, 'tooltip visible after hover flush');
  assert.equal(ctx.xhTip.style.visibility, '', 'tooltip visibility restored after phase-pure placement');
  assert.ok(ctx.xhTip.style.left && ctx.xhTip.style.top, 'tooltip positioned via wsReadPhase -> wsWritePhase');
  assert.deepEqual(Array.from(win.wsLayoutScheduler.violations), [], 'hover tooltip emits zero phase violations');

  // Update run1 (rebuilding chip) while run0 tooltip is open -> xhTipFollow runs phase-purely with zero violations.
  h.list([running(1, { command: 'second cmd', lock_state: 'queued', queue_position: 1, lock_lane: 'build', lock_eta: '10s' })]);
  h.flushFrames();
  assert.equal(ctx.xhTip.hidden, false, 'tooltip remains open on surviving chip');
  assert.ok(h.tip().includes('first cmd'), 'tooltip preserves surviving chip content');
  assert.deepEqual(Array.from(win.wsLayoutScheduler.violations), [], 'open tooltip + changed job list emits zero phase violations');
  ctx.xhHideTip();

  // 2. Focus second visible chip, rebuild only that chip via queue ETA change -> focus returns to chip #2 (not chip #1).
  const btn1Before = h.chipButton('run1');
  btn1Before.focus();
  assert.equal(doc.activeElement, btn1Before);
  h.list([running(1, { command: 'second cmd', lock_state: 'queued', queue_position: 1, lock_lane: 'build', lock_eta: '5s' })]);
  assert.notEqual(h.chipButton('run1'), btn1Before, 'run1 chip rebuilt on ETA change');
  h.flushFrames();
  assert.equal(doc.activeElement, h.chipButton('run1'), 'keyboard focus returns to rebuilt second chip, not first chip');
  assert.deepEqual(Array.from(win.wsLayoutScheduler.violations), [], 'rebuilt-chip focus restoration emits zero phase violations');

  // Coalesced updates before flush: two back-to-back changed renders before xhLayoutNow flushes
  // (first drops focus to doc.body, second sees held === null) must still restore focus to chip #2.
  const btn1Coalesced = h.chipButton('run1');
  btn1Coalesced.focus();
  assert.equal(doc.activeElement, btn1Coalesced);
  h.list([running(1, { command: 'second cmd', lock_state: 'queued', queue_position: 1, lock_lane: 'build', lock_eta: '4s' })]);
  assert.equal(doc.activeElement, doc.body, 'first replacement drops focus to body before flush');
  const btn1AfterFirst = h.chipButton('run1');
  h.list([running(0, { command: 'alpha cmd' }), running(1, { command: 'second cmd', lock_state: 'queued', queue_position: 1, lock_lane: 'build', lock_eta: '3s' })]);
  assert.notEqual(h.chipButton('run1'), btn1AfterFirst, 'second coalesced render rebuilt chip #2');
  assert.equal(ctx.xhPendingHeld, 'run1', 'second coalesced render preserves pending focus target');
  h.flushFrames();
  assert.equal(doc.activeElement, h.chipButton('run1'), 'coalesced back-to-back renders restore focus to rebuilt chip #2');
  assert.deepEqual(Array.from(win.wsLayoutScheduler.violations), [], 'coalesced focus restoration emits zero phase violations');

  // Intentional focus move outside the group before a second changed render clears pending state and is not stolen back.
  const outside = doc.createElement('textarea');
  doc.body.appendChild(outside);
  h.chipButton('run1').focus();
  h.list([running(1, { command: 'second cmd', lock_state: 'queued', queue_position: 1, lock_lane: 'build', lock_eta: '2s' })]);
  outside.focus();
  const btn0BeforeMove = h.chipButton('run0');
  h.list([running(0, { command: 'renamed cmd' })]);
  assert.notEqual(h.chipButton('run0'), btn0BeforeMove, 'second render after outside focus move actually ran changed branch');
  assert.equal(ctx.xhPendingHeld, null, 'intentional focus move before second render clears xhPendingHeld');
  assert.equal(ctx.xhPendingHeldFrom, null, 'intentional focus move before second render clears xhPendingHeldFrom');
  h.flushFrames();
  assert.equal(doc.activeElement, outside, 'intentional focus move outside strip is respected');

  // 3. Layout-aware RO feedback loop: derive strip geometry from visible non-probed children after each flush
  // and deliver any size delta back into xhRo; must settle cleanly in <= 2 passes with zero oscillation.
  const ro = h.roInstances[0];
  h.list(Array.from({ length: 6 }, (_, i) => running(i)), [], true);
  h.flushFrames();
  let lastW = -1, lastH = -1;
  const deliverDerivedBox = () => {
    const visibleSlots = ctx.xhSlots.filter((s) => !s.el.hidden && s.el.style.visibility !== 'hidden').length;
    const derivedW = cbadges.clientWidth;
    const derivedH = ctx.xhGroup.hidden ? 24 : 24 + (visibleSlots > 0 ? 4 : 0);
    if (derivedW !== lastW || derivedH !== lastH) {
      lastW = derivedW; lastH = derivedH;
      ro.cb([{ target: cbadges, borderBoxSize: [{ inlineSize: derivedW, blockSize: derivedH }] }]);
      return true;
    }
    return false;
  };
  deliverDerivedBox();
  h.flushFrames();
  // Trigger an external width shrink and drive layout-aware observer feedback until quiescence.
  cbadges.clientWidth = 360;
  ctx.composer.clientWidth = 360;
  let observerPasses = 0;
  while (deliverDerivedBox() && observerPasses < 10) {
    const r = h.flushFrames();
    if (r > 0) observerPasses++;
  }
  assert.ok(observerPasses <= 2, 'write-driven ResizeObserver feedback settles within <= 2 passes (got ' + observerPasses + ')');
  assert.equal(win.wsLayoutScheduler.pending().reads, 0, 'quiesced with zero pending reads');
  assert.deepEqual(Array.from(win.wsLayoutScheduler.violations), [], 'write-driven RO settle emits zero phase violations');
});
