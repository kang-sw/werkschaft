'use strict';

const { test, assert, vm, createHarness, readAssetSource } = require('../../wsdashboard/frontend-loaf-phase2-harness.cjs');
const asset = name => readAssetSource('wswhiteboard', name);

// Keep the form DOM and fake timer queues. Install observers before evaluating
// the assets so stream.js constructs its own viewKit, including scroll margins.
function board() {
  const h = createHarness('void 0;');
  const { ctx, window: win, document: doc } = h;
  const observers = [], jobs = new Set(), cancelled = [];
  const root = h.mount('');
  root.appendChild(doc.body);
  const col = doc.body.appendChild(h.defaultScroller);
  col.clientHeight = 600;
  col.scrollHeight = 1600;
  col.clientTop = 0;
  col.style.overflowAnchor = 'auto';
  col.scrollTo = ({ top }) => { col.scrollTop = top; };
  doc.getElementById = id => doc.querySelector('[id="' + id + '"]');
  const proto = Object.getPrototypeOf(col);
  const query = proto.querySelectorAll;
  proto.querySelectorAll = function (selector) {
    return query.call(this, selector.replaceAll(':scope > ', '> '));
  };
  proto.querySelector = function (selector) { return this.querySelectorAll(selector)[0] || null; };
  Object.defineProperty(proto, 'id', {
    get() { return this.getAttribute('id') || ''; },
    set(value) { this.setAttribute('id', value); },
  });
  proto.append = function (...nodes) { nodes.forEach(node => this.appendChild(node)); };
  win.on = {};
  win.addEventListener = proto.addEventListener;
  win.removeEventListener = proto.removeEventListener;
  win.wsT = key => key;
  win.scrollX = win.scrollY = 0;
  win.innerWidth = 800;
  win.getComputedStyle = ctx.getComputedStyle = el => ({
    overflowY: el === col ? 'auto' : 'visible', paddingTop: '0px',
    getPropertyValue: key => el.style[key] || '',
  });
  class Observer {
    constructor(fn, options) {
      this.fn = fn;
      this.options = options;
      this.targets = new Set();
      this.unobserved = [];
      observers.push(this);
    }
    observe(node) { this.targets.add(node); }
    unobserve(node) { this.targets.delete(node); this.unobserved.push(node); }
    disconnect() { this.targets.clear(); }
  }
  h.setResizeObserver(class Resize extends Observer {});
  win.IntersectionObserver = class Intersection extends Observer {
    get scrollMargin() { return this.options.scrollMargin; }
    report(target, ratio) { this.fn([{ target, intersectionRatio: ratio, boundingClientRect: target.getBoundingClientRect() }]); }
  };
  // Hold reads and writes separately so even dequeued callbacks can be
  // delivered after cancellation, including while the next session has work.
  function schedule(phase) {
    return (fn, { owner, key } = {}) => {
      for (const j of jobs) if (j.phase === phase && j.owner === owner && j.key === key) jobs.delete(j);
      const j = { phase, owner, key, fn };
      jobs.add(j);
      return { cancel: () => jobs.delete(j) };
    };
  }
  win.wsReadPhase = schedule('read');
  win.wsWritePhase = schedule('write');
  win.wsLayoutScheduler = {
    phase: () => null,
    cancelOwner(owner) {
      cancelled.push(owner);
      for (const j of jobs) if (j.owner === owner) jobs.delete(j);
    },
  };
  function flush(phase) {
    for (const j of [...jobs]) if (j.phase === phase && jobs.delete(j)) j.fn();
  }
  function frame() { flush('read'); flush('write'); }
  function append(parent, html) { return parent.appendChild(h.parse(html).firstElementChild); }
  function fire(target, type) { ctx.fire(target, type, { type, target, currentTarget: target }); }
  function load(name, src = asset(name)) { vm.runInContext(src, ctx, { filename: name }); }
  return { ...h, col, win, doc, observers, jobs, cancelled, flush, frame, append, fire, load };
}

test('panel reset revokes body aliases, overlay, observers and late input even on a connected board', () => {
  const h = board(), { win, col, doc, jobs, fire } = h;
  h.ctx.NodeFilter = { SHOW_COMMENT: 128 };
  // The form parser discards comments. Supply the two server markers to the real walker consumer.
  doc.createTreeWalker = body => {
    const comments = [{ data: 'wbpdg:0', nextElementSibling: body.firstElementChild },
      { data: 'wbpdg-data:' + JSON.stringify({ current: { Version: 2 }, changes: [{ k: 'new' }] }) }];
    return { nextNode: () => comments.shift() };
  };
  win.wbBindBoard = () => {};
  h.load('panel-diff.js');
  const diff = win.wbPanelDiff;
  const bodies = [1, 2].map(() => h.append(col, '<div class="doc-body"><p>change</p></div>'));
  let replay = () => {};
  for (const session of ['A', 'B', 'A']) {
    doc.documentElement.setAttribute('data-rid', session);
    win.wbBindBoard(col);
    const states = bodies.map(body => body.wbPanelDiff);
    const observers = states.map(s => s.observer);
    observers.forEach((o, i) => {
      assert.ok(o.targets.has(bodies[i]));
      o.fn([]);
    });
    h.frame();
    const hit = states[0].items[0].hit;
    assert.equal(hit.hidden, false);
    hit.focus = () => assert.fail('reset must not restore focus');
    fire(hit, 'pointerenter');
    const pop = doc.querySelector('.pdg-tip');
    assert.ok(pop && hit.classList.contains('hot'));
    assert.equal(hit.getAttribute('aria-controls'), pop.id);
    replay();
    assert.equal(doc.querySelector('.pdg-tip'), pop);
    assert.equal(jobs.size, 1);
    assert.equal(h.timerQueue.size, 0);
    fire(hit, 'pointerleave');
    const [timer] = h.timerQueue.values();
    assert.equal(typeof timer, 'function');
    observers.forEach(o => o.fn([]));
    const reads = [...jobs];
    h.flush('read');
    const writes = [...jobs];
    assert.equal(writes.length, 3);
    const overlay = writes.find(j => j.key === 'place').owner;
    assert.equal(overlay.pop, pop);
    diff.reset();
    diff.reset();
    assert.equal(jobs.size + h.timerQueue.size, 0);
    assert.ok(h.cancelled.includes(overlay));
    assert.ok(!pop.isConnected && !hit.classList.contains('hot'));
    assert.equal(hit.getAttribute('aria-expanded'), 'false');
    assert.ok(!hit.hasAttribute('aria-controls'));
    fire(win, 'resize');
    h.dispatchDoc('wbhistoryload', { detail: { root: col } });
    states.forEach((s, i) => {
      assert.ok(h.cancelled.includes(s));
      assert.ok(s.body.isConnected && !Object.hasOwn(s.body, 'wbPanelDiff'));
      assert.ok(!s.layer.isConnected && !s.observer && !observers[i].targets.size);
    });
    replay = () => {
      hit.style.top = 'retired';
      fire(hit, 'pointerenter'); fire(hit, 'click'); fire(hit, 'pointerleave');
      observers.forEach(o => o.fn([]));
      [...reads, ...writes].forEach(j => j.fn());
      timer();
      assert.equal(hit.style.top, 'retired');
      assert.equal(pop.style.visibility, 'hidden');
      assert.ok(observers.every(o => !o.targets.size));
    };
    replay();
    assert.equal(jobs.size + h.timerQueue.size + doc.querySelectorAll('.pdg-tip').length, 0);
  }
});

function listenerCount(target) {
  return Object.values(target.on).reduce((n, list) => n + list.length, 0);
}

test('rail off and direct session changes retire sticky rows and probes, then fit the same column again', () => {
  const h = board(), { win, doc, col, jobs } = h;
  win.MutationObserver = class Mutation extends win.ResizeObserver {};
  let binds = 0;
  win.wbBindBoard = () => binds++;
  // Capture read-only snapshots of the retiring closure while stale callbacks hold it.
  const source = asset('rail.js').replace('st.off = off;', `st.off = off;
    window.inspectRail = () => ({ rows: panelRows.length, observed: observedLayoutTargets.size,
      probes: probing.size, stuck, panelStuck });`);
  let retired = () => {};
  for (const [i, session] of ['A', 'B', 'A'].entries()) {
    const inset = 4 + i, height = 24 + i;
    doc.documentElement.setAttribute('data-rid', session);
    col.style['--wb-rail-inset'] = inset + 'px';
    const topic = h.append(col, '<section class="topic" data-topic="same"><div class="tophead"></div>' +
      '<div class="entry-panel" data-open><button type="button" class="entry-panel-head" aria-expanded="true">panel</button>' +
      '<span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true"></button></span><div class="entry-body"></div></div></section>');
    const head = topic.firstElementChild, panel = topic.querySelector('.entry-panel'), sum = panel.firstElementChild;
    const tools = sum.nextElementSibling;
    const oq = h.append(col, '<div class="oq-wrap wb-oq-top"></div>');
    for (const node of [head, panel, sum, tools, oq]) {
      node.style.setProperty = (name, value) => { node.style[name] = value; };
      node.style.getPropertyValue = name => node.style[name] || '';
      node.style.removeProperty = name => { delete node.style[name]; };
    }
    head.offsetHeight = height;
    topic._rectTop = -80;
    topic._rectHeight = panel._rectHeight = 500;
    h.load('rail.js', source);
    retired();
    const rail = win.wbRail, inspect = win.inspectRail;
    assert.equal(rail.host, col);
    assert.equal(rail.sessionID, session);
    h.load('rail.js', source);
    assert.equal(win.inspectRail, inspect, 'same-session bind reuses the installation');
    win.wbBindBoard(topic);
    assert.equal(binds, i + 1);
    function settle() {
      h.frame();
      const probes = col.querySelectorAll('[data-wb-rail-probe]');
      assert.equal(probes.length, 2);
      probes[0]._rectHeight = 32;
      probes[1]._rectHeight = 20;
      h.frame();
      assert.equal(jobs.size, 0);
      assert.equal(inspect().rows, 1);
      assert.ok(head.classList.contains('wb-stuck') && sum.classList.contains('wb-panel-stuck'));
      assert.equal(head.style['--wb-rail-top'], inset + 'px');
      for (const node of [sum, tools]) assert.equal(node.style['--wb-topic-head-h'], head.offsetHeight + 'px');
      assert.equal(panel.style['--wb-stuck-comp'], '12px');
      assert.equal(oq.style['--wb-rail-h'], (inset + head.offsetHeight + 20) + 'px');
    }
    settle();
    const observers = h.observers.filter(o => o.targets.has(col));
    assert.equal(observers.length, 2);
    const resize = observers.find(o => o.targets.has(panel));
    assert.ok(resize.targets.has(head));
    head.offsetHeight++;
    resize.fn([{ target: head }]);
    h.frame();
    for (const node of [sum, tools]) assert.equal(node.style['--wb-topic-head-h'], head.offsetHeight + 'px');
    panel._rectHeight++;
    panel.classList.add('changed');
    rail.refresh();
    h.frame();
    assert.equal(inspect().probes, 1);
    const stage = col.querySelector('[data-wb-rail-probe]').parentElement;
    const [read] = jobs;
    h.flush('read');
    const [write] = jobs;
    const { off, refresh } = rail;
    retired = () => {
      assert.notEqual(rail.off, off);
      assert.ok(h.cancelled.includes(read.owner));
      assert.ok(observers.every(o => !o.targets.size));
      assert.ok(!stage.isConnected && !head.classList.contains('wb-stuck') && !sum.classList.contains('wb-panel-stuck'));
      assert.equal(panel.style['--wb-stuck-comp'], '');
      const state = inspect();
      assert.equal(state.rows + state.probes + state.observed, 0);
      assert.equal(state.stuck, null);
      assert.equal(state.panelStuck, null);
      const pending = [...jobs];
      off(); refresh(); read.fn(); write.fn();
      observers.forEach(o => o.fn([{ target: head }]));
      assert.deepEqual([...jobs], pending);
      assert.equal(listenerCount(col) + listenerCount(win), 0);
    };
    // Leave B active to exercise the implicit off on a session ID change.
    if (session !== 'B') {
      rail.off(); rail.off();
      assert.equal(rail.refresh, null);
      assert.equal(rail.host, null);
      assert.equal(rail.sessionID, null);
      retired();
      assert.equal(jobs.size, 0);
    }
    topic.remove(); oq.remove();
  }
});

function stream() {
  const h = board();
  // Expose the private production records for the orphan and ordering checks.
  h.load('stream.js', asset('stream.js').replace('window.wbHistory = {', `
    window.streamTest = { kit, activeWatches, rollingHosts, historyNotifications,
      trackRolling, readRollingFill, fillBatch, admitted };
    window.wbHistory = {`));
  h.frame();
  return { ...h, history: h.win.wbHistory, ...h.win.streamTest };
}

test('history unobserves deferred hosts first and silently retires local navigation on the surviving column', () => {
  const h = stream(), { col, win, history, kit, activeWatches } = h;
  const ends = [], onEnd = reason => ends.push(reason);
  const dispose = kit.dispose;
  let disposals = 0;
  kit.dispose = () => {
    assert.equal(activeWatches.size, 0);
    assert.equal(col._wbDeferredWatch, null);
    assert.equal(col._wbDeferredTpls.size, 0);
    disposals++;
    dispose();
  };
  const keys = win.on.keydown?.length || 0;
  const template = h.append(col, '<template data-history-topic="topic" data-lazy></template>');
  const target = h.append(col, '<p>jump here</p>');
  let previous;
  for (const [i, session] of ['A', 'B', 'A'].entries()) {
    h.doc.documentElement.setAttribute('data-rid', session);
    history.init(col);
    assert.ok(activeWatches.has(col._wbDeferredWatch));
    assert.ok(col._wbDeferredTpls.has(template));
    const io = h.observers.find(o => o.targets.has(col));
    assert.equal(io.scrollMargin, '800px');
    assert.notEqual(io, previous);
    previous = io;
    const write = history.keep(target, { offset: -40, onEnd }).measure();
    assert.equal(typeof write, 'function');
    history.jump(target, { top: 300 + i, onEnd });
    const owner = col.wbViewOwner, [frame] = h.rafQueue.values(), [cap] = h.timerQueue.values();
    assert.ok(owner && history.keeping(col) && frame && cap);
    assert.equal(win.on.keydown.length, keys + 1);
    assert.equal(col.style.overflowAnchor, 'none');
    assert.ok(h.observers.some(o => o instanceof win.ResizeObserver && o.targets.has(target)));
    history.reset(); history.reset();
    assert.equal(disposals, 2 * (i + 1));
    assert.ok(io.unobserved.includes(col));
    assert.ok(h.observers.every(o => !o.targets.size));
    assert.equal(h.jobs.size + h.timerQueue.size + h.rafQueue.size, 0);
    assert.ok(owner.dead && !col.wbViewOwner && !col.wbScrollOwner && col.isConnected);
    assert.equal(col.style.overflowAnchor, 'auto');
    assert.equal(history.keeping(col), null);
    assert.equal(listenerCount(col), 0);
    assert.equal(win.on.keydown.length, keys);
    col.scrollTop = 10;
    write(); frame(); cap();
    assert.equal(col.scrollTop, 10);
    assert.equal(h.rafQueue.size, 0);
    assert.deepEqual(ends, []);
  }
});

test('old watch batches cannot consume new reads, install owners or overwrite reports after reset', () => {
  const h = stream(), { col, history, jobs } = h;
  const target = h.append(col, '<div></div>');
  const changes = [];
  const watch = () => history.watch(target, { onChange: r => changes.push(r.ratio) });
  const first = watch();
  target.wbWatch = first;
  target.wbViewedExposure = {};
  const old = h.observers.find(o => o.targets.has(target));
  old.report(target, 1);
  assert.ok(history.seen(target).visible);
  h.flush('read');
  const [write] = jobs;
  assert.equal(write.phase, 'write');
  watch();
  const read = [...jobs].find(j => j.phase === 'read');
  assert.ok(read.owner && read.owner === write.owner);
  history.reset();
  assert.ok(h.cancelled.includes(read.owner));
  assert.equal(jobs.size, 0);
  assert.ok(!target.wbWatch && !target.wbViewedExposure && !old.targets.size);
  assert.equal(history.seen(target), null);
  watch();
  const [fresh] = jobs;
  assert.notEqual(fresh.owner, read.owner);
  const next = h.observers.find(o => o.targets.has(target));
  assert.notEqual(next, old);
  first.unwatch();
  read.fn(); write.fn(); old.report(target, 0);
  assert.deepEqual([...jobs], [fresh]);
  assert.equal(history.seen(target), null);
  assert.ok(!col.wbViewOwner && next.targets.has(target));
  h.frame();
  assert.ok(col.wbViewOwner);
  next.report(target, 0.5);
  old.report(target, 1);
  assert.equal(history.seen(target).ratio, 0.5);
  assert.deepEqual(changes, [1, 0.5]);
  history.reset();
  assert.ok(!col.wbViewOwner && !next.targets.size);
});

test('view disposal keeps delegated WsBoardScroll ownership, even during adoption', () => {
  const { kit, history, win, col } = stream();
  const local = kit.owner(col);
  const delegated = win.WsBoardScroll = {
    owns: node => node === col, keeping: () => 'delegated',
    off: () => assert.fail('delegated owner was disposed'),
    adoptCancel: () => assert.fail('delegated navigation was cancelled'),
  };
  history.reset();
  assert.ok(local.dead && !col.wbViewOwner);
  assert.equal(col.wbScrollOwner, true);
  assert.equal(col.style.overflowAnchor, 'none');
  assert.equal(kit.owner(col), delegated);
  history.reset();
  assert.equal(history.keeping(col), 'delegated');
  assert.ok(col.wbScrollOwner && !col.wbViewOwner);
});

test('rolling reset drops interrupted measurements and rejects stale resumes on a rebound host', () => {
  const h = stream(), { doc, col, history, rollingHosts } = h;
  const unrelated = h.append(doc.body, '<div class="history-live" inert></div>');
  const host = h.append(col, '<div class="wb-history"><div class="history-live">' +
    '<div class="timeline-row"></div><div class="timeline-row"><details class="wb-lfold"></details></div></div></div>');
  const live = host.firstElementChild, row = live.children[1];
  let now = 0, stale;
  h.win.performance.now = () => now;
  doc.timeline = { currentTime: 0 };
  row.getBoundingClientRect = () => {
    assert.equal(live.querySelector('details').open, false);
    now += 5; // One read spends the frame's 4 ms budget.
    return { height: 35 };
  };
  for (const interrupt of [false, true]) {
    h.trackRolling(host);
    const rec = rollingHosts.get(host);
    rec.deferred = true;
    host._wbHistoryPending = [];
    host._wbHistoryFilling = true;
    if (stale) {
      stale();
      assert.equal(h.rafQueue.size, 0);
      assert.ok(!rec.plan);
    }
    doc.timeline.currentTime++;
    h.readRollingFill(host, live, rec);
    const job = [...h.jobs].find(j => j.key === 'fill-resume');
    assert.equal(job.owner, host._wbRollingOwner);
    assert.equal(rec.plan.interrupted.get(row), 35);
    if (interrupt) {
      h.fillBatch([host]);
      assert.equal(host._wbFillBounds.get(row), 35);
      assert.ok(h.rafQueue.size);
    }
    stale = job.fn;
    history.reset(); history.reset();
    assert.ok(h.cancelled.includes(job.owner));
    assert.equal(host._wbFillBounds, null);
    assert.equal(h.jobs.size + h.rafQueue.size + rollingHosts.size, 0);
    assert.ok(live.isConnected && unrelated.isConnected);
  }
});

test('reset cancels topic-only history publication and fences a late frame against a new admission', () => {
  const h = stream(), { history, historyNotifications, admitted } = h;
  const topic = h.append(h.col, '<section class="topic" data-topic="same"></section>');
  const events = [];
  topic.dispatchEvent = event => events.push([event.type, event.detail.root]);
  admitted(topic);
  const [old] = h.rafQueue.values();
  assert.equal(historyNotifications.size, 1);
  assert.equal(h.rollingHosts.size, 0);
  history.reset(); history.reset();
  assert.equal(historyNotifications.size + h.rafQueue.size, 0);
  admitted(topic);
  old();
  assert.equal(events.length, 0);
  assert.equal(historyNotifications.size, 1);
  h.stepFrame();
  assert.deepEqual(events, [['wbhistoryload', topic]]);
  assert.equal(historyNotifications.size, 0);
});

test('session reset releases a pending stub expansion and fences its late answer from the next session', async () => {
  const h = stream(), { col, history, win, doc } = h, asked = [];
  win.wbHistoryRange = query => new Promise(resolve => asked.push({ query, resolve }));
  // stream.js binds the fold listeners on this fake document's capture list.
  const body = n => `<article class="wb-entry system" id="e${n}" data-entry="e${n}"></article>`;
  const answer = () => ({ topic: 'same', incarnation: '', fold: { first: 'e4', last: 'e9' }, first_seq: 4, last_seq: 9, rows_html: body(4) + body(9) });
  const topic = h.append(col, '<section class="topic" data-topic="same"><div class="wb-history" data-history="same"><div class="history-live">' +
    '<div class="timeline-row" data-row="e4" data-count="2"><details class="system-run wb-lfold" data-stub="1" data-key="system:e4" data-first="e4" data-last="e9" data-count="2" data-log-count="0" data-entries="e4 e9" data-routes="0 0" data-items="" data-preview=""><summary></summary></details></div>' +
    '</div></div></section>');
  const fold = topic.querySelector('details'), state = () => [fold.hasAttribute('data-loading'), !!fold.querySelector('.wb-fold-status'), fold.querySelectorAll('.wb-entry').length];
  const toggle = open => { fold.open = open; h.dispatchDoc('toggle', { target: fold }); };
  for (const [i, session] of ['A', 'B', 'A'].entries()) {
    doc.documentElement.setAttribute('data-rid', session);
    history.init(topic);
    toggle(true);
    assert.equal(asked.length, i + 1, 'one read per session');
    assert.equal(asked[i].query, 'name=same&fold=e4&through=e9&before=10&limit=200');
    assert.deepEqual(state(), [true, true, 0]);
    history.reset(); history.reset();
    assert.deepEqual(state(), [false, false, 0], 'reset clears loading without a failure');
    assert.equal(h.jobs.size + h.rafQueue.size + h.rollingHosts.size, 0);
    toggle(false);
  }
  // The last session starts its own read while the three old ones are late.
  history.init(topic);
  toggle(true);
  for (const old of asked.slice(0, 3)) old.resolve(answer());
  await h.drainMicrotasks();
  assert.deepEqual(state(), [true, true, 0], 'old sessions never mount');
  assert.equal(asked.length, 4, 'the late answers free the read slots');
  asked[3].resolve(answer());
  await h.drainMicrotasks();
  assert.deepEqual(state(), [false, false, 2]);
  assert.deepEqual(Array.from(fold.querySelectorAll('.wb-entry'), n => n.id), ['e4', 'e9']);
  history.reset();
  assert.equal(h.jobs.size + h.rafQueue.size, 0);
});
