// Exec HUD strip: the owner strip follows the model between layouts. A folded
// job replaced or changed under unchanged counts retargets +N or the quiet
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

const assets = path.join(__dirname, 'assets');
const hudSrc = fs.readFileSync(path.join(assets, 'dashboard-exec-hud.js'), 'utf8');
const peekSrc = fs.readFileSync(path.join(assets, 'dashboard-exec-hud-peek.js'), 'utf8');
const ownerSrc = fs.readFileSync(path.join(assets, 'dashboard-composer-exec.js'), 'utf8');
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
  composer.appendChild(wrap);
  doc.body.appendChild(composer);
  composer.clientWidth = opts.width || 2000;
  const layouts = { n: 0 };
  class FakeDate extends Date { static now() { return clock.now; } }
  const ctx = {
    Date: FakeDate, doc, composer, rid: 's1', cexecEnabled: true,
    window: {
      getComputedStyle() { layouts.n++; return {}; },
      addEventListener() {},
      WsToast: { show(text) { toasts.push(text); } }
    },
    wsT: (k, ...a) => [k, ...a].join(' '),
    $: () => null,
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
  const h = {
    ctx, doc, clock, layouts, timers, toasts, opened, posts, resets,
    // list: one owner read answered and settled the way the owner does it.
    list(upserts, removed = [], reset = false, status = 200) {
      const m = ctx.xoModel, tok = m.issueList();
      const u = m.applyList(tok, status, status === 200 ? Object.assign({ cursor: 'c' + (++cursor), reset, upserts, removed, can_control: true }, AGG) : null);
      ctx.xoSettle(m, u, { hud: true });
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

test('exec HUD strip: the quiet aggregate follows its head and its other preview rows', () => {
  const h = harness(), { ctx } = h;
  // Ended user jobs long past their fade: only the quiet "ended N" chip shows.
  const quiet = (i, extra = {}) => Object.assign({ id: 'q' + i, origin: 'user', command: 'quiet' + i, state: 'exited', exit_code: 0,
    started_at: T0 - 900_000, ended_at: T0 - 100_000 - i }, extra);
  h.list(Array.from({ length: 7 }, (_, i) => quiet(i)), [], true);
  assert.equal(ctx.xhAgg.classList.contains('quiet'), true);
  assert.equal(ctx.xhAgg.hidden, false);
  assert.equal(h.clickAgg(), 'q0');
  h.hover(ctx.xhAgg);
  assert.ok(h.tip().includes('quiet2'));

  // A preview row under the same head is replaced: the open tooltip follows.
  let spent = h.spend(() => h.list([quiet(2, { id: 'q2b', command: 'fresh2' })], ['q2']));
  assert.ok(h.tip().includes('fresh2') && !h.tip().includes('quiet2'));
  assert.equal(h.clickAgg(), 'q0');
  assert.equal(spent.layouts, 0, 'the same head and count measure nothing');

  // The head itself is replaced: the click target and the tooltip follow.
  h.list([quiet(0, { id: 'q0b', command: 'fresh0' })], ['q0']);
  assert.equal(h.clickAgg(), 'q0b');
  assert.ok(h.tip().includes('fresh0') && !h.tip().includes('quiet0 '));
  assert.ok(ctx.xhAgg.textContent.includes('js.xhud.agg.ended 7'));
});

// --- chip text and labels ------------------------------------------------------
test('exec HUD strip: queue ETA, exit code, signal and user stop rewrite that chip only', () => {
  const h = harness(), { ctx } = h;
  const queued = running(0, { origin: 'agent', command: 'cmd', lock_state: 'queued', queue_position: 2, lock_lane: 'build', lock_eta: 'ETA-OLD' });
  const stopped = fail(2, { state: 'stopped', exit_code: undefined, stopped_by_user: false });
  h.list([queued, fail(1), stopped, running(3)], [], true);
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

  h.list([Object.assign({}, stopped, { stopped_by_user: true })]);
  assert.ok(label('job2').includes('js.xhud.st.stopped.user'), 'a user stop is read out');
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

// --- stops in flight across a refusal ---------------------------------------------
test('exec HUD strip: a refused list ends the page stop in flight, a late failure shows nothing', () => {
  const h = harness({ owner: true }), { ctx } = h;
  h.list([running(0, { origin: 'agent', command: 'old command' })], [], true);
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
  h.list([running(0, { origin: 'agent', command: 'current command' }), running(1)], [], true);
  ctx.xhDoStop('run0');
  h.list([], [], false, 304);
  h.list([running(1, { written: 10 })]);
  const tok = m().issueRead('run0', 'output');
  ctx.xhOnRead(m().applyRead(tok, { id: 'run0', state: 'running', written: 20 }));
  h.list([running(0, { origin: 'agent', command: 'current command' }), running(1)], [], true);
  assert.equal(m().isStopping('run0'), true, 'still stopping');
  assert.ok('run0' in ctx.xhStopReq, 'still in flight');
  h.posts[0].done({ ok: false, status: 409 }, null, 'actual conflict');
  assert.equal(h.toasts.length, 1, 'the current stop failure is shown');
  assert.ok(h.toasts[0].includes('current command'));
  assert.equal(m().isStopping('run0'), false);
});
