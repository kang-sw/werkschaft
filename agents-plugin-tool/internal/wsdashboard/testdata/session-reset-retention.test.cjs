'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { makeMiniDOM } = require('./rail-test-dom.cjs');

function events(target) {
  const handlers = new Map();
  target.addEventListener = (type, fn, options) => {
    if (!handlers.has(type)) handlers.set(type, []);
    const list = handlers.get(type);
    if (options?.once) {
      const once = event => { list.splice(list.indexOf(once), 1); fn(event); };
      list.push(once);
    } else list.push(fn);
  };
  target.dispatchEvent = event => handlers.get(event.type)?.slice().forEach(fn => fn(event));
  return target;
}

function boardSelection() {
  const frames = new Set();
  const disposed = [];
  let env = null;
  function selectedFrame(f) {
    for (const ref of frames) {
      const current = ref.deref();
      if (!current || current.isConnected === false) frames.delete(ref);
      else if (f === current) return ref;
    }
    return null;
  }
  function frameIn(root) {
    for (const ref of frames) {
      const current = ref.deref();
      if (!current || current.isConnected === false) frames.delete(ref);
      else if (root.contains(current)) return true;
    }
    return false;
  }
  return {
    bind(context) { env = context; },
    disposed,
    frameActive(f) { return !!selectedFrame(f); },
    frameIn,
    activeIn(root) { return frameIn(root); },
    report(f, text) {
      const previous = selectedFrame(f);
      if (!!previous === !!text) return;
      if (previous) frames.delete(previous);
      else frames.add(new WeakRef(f));
      if (env && env.WsBoardVirtual) env.WsBoardVirtual.markExemptDirty(f);
      if (env && env.frameCapSchedule) env.frameCapSchedule();
      if (previous && env && env.boardSelectionReleased) env.boardSelectionReleased(f);
    },
    dispose(f) {
      disposed.push(f);
      const ref = selectedFrame(f);
      if (ref) frames.delete(ref);
    },
  };
}

function dashboard() {
  const { doc, Element } = makeMiniDOM();
  const created = [], observers = [], trace = [], posts = [], watches = new Set();
  const unbound = [], stopped = [], timers = new Map(), frames = new Map(), writes = new Map();
  let id = 0, scheduled = 0, paced = 0;
  const queue = (map, fn) => { map.set(++id, fn); return id; };
  function run(map, key) {
    const fn = map.get(key);
    assert.ok(map.delete(key), 'expected pending work');
    fn();
  }
  function drain(map) { for (const key of [...map.keys()]) run(map, key); }
  const scheduler = {
    writePhase(fn, { owner }) {
      scheduled++;
      writes.set(fn, owner);
      return { cancel: () => writes.delete(fn) };
    },
    cancelOwner(owner) { for (const [fn, o] of writes) if (o === owner) writes.delete(fn); },
  };
  function flushWrites() {
    for (const fn of [...writes.keys()]) if (writes.delete(fn)) fn();
  }
  class Observer {
    constructor(fn) { this.fn = fn; this.targets = new Set(); this.records = []; observers.push(this); }
    observe(node) { this.targets.add(node); }
    unobserve(node) { this.targets.delete(node); }
    disconnect() { this.targets.clear(); }
    takeRecords() { return this.records.splice(0); }
  }
  events(doc);
  doc.readyState = 'loading';
  doc.createElement = tag => {
    created.push(tag);
    const el = events(new Element(tag, {}, doc));
    el.style = {};
    if (el.tagName === 'IFRAME') el.contentWindow = {};
    return el;
  };
  doc.body = doc.createElement('body');
  Object.defineProperty(Element.prototype, 'isConnected', { get() { return doc.body.contains(this); } });
  // The rail parser's mini DOM handles classes and attributes, but ignores IDs.
  const matches = Element.prototype.matches;
  Element.prototype.matches = function (sel) {
    return sel.split(',').some(s => {
      const part = s.trim();
      return part.startsWith('#') ? this.id === part.slice(1) : matches.call(this, part);
    });
  };
  doc.querySelector = sel => doc.body.querySelector(sel);
  function add(parent, tag, attrs = {}) {
    const node = doc.createElement(tag);
    Object.assign(node.attrs, attrs);
    return parent.appendChild(node);
  }
  const col = add(doc.body, 'div', { id: 'bcol' });
  const selection = boardSelection();
  const c = events({
    doc, document: doc, location: { hash: '' }, framed: true, root: doc.body,
    WsBoardSelection: selection,
    CustomEvent: class { constructor(type) { this.type = type; } },
    q: (sel, root = doc.body) => root.querySelectorAll(sel), $: id => doc.querySelector('#' + id),
    IntersectionObserver: Observer, ResizeObserver: class Resize extends Observer {},
    MutationObserver: class Mutation extends Observer {},
    requestAnimationFrame: fn => queue(frames, fn), cancelAnimationFrame: key => frames.delete(key),
    setTimeout: fn => queue(timers, fn), clearTimeout: key => timers.delete(key),
    wsLayoutScheduler: scheduler, wsWritePhase: scheduler.writePhase, performance: { now: () => 0 },
    boardSwapGen: 0, boardReleaseFrame: 0, swapDotFrame: 0, boardReleaseTimer: 0, swapDotTimer: 0, boardReturnTimer: 0,
    mountList: [], mountTask: false, shHidden: false, mpend: null, topicRO: null, topicNear: {}, NEAR: '100%', FAR: '300%',
    convoFrame: () => false, convoFrameSwap() {}, convoFramesSync() { paced++; },
    postDoc: (f, msg) => posts.push([f, msg.wbDoc, msg.paused]),
    WsCards: { frameUnbind(card, f) { assert.equal(card, f.wbScrollCard); unbound.push(f); } },
    WsNativeBrowser: { release() { trace.push('native'); } },
    wbPanelDiff: { reset() { trace.push('panel'); } },
    wbRail: { off() { trace.push('rail'); } },
    wbHistory: {
      bands: true,
      watch(t, opt) { watches.add(opt); return { unwatch: () => watches.delete(opt) }; },
      keep() { trace.push('keep'); return { apply() { trace.push('restore'); } }; },
      reset() { trace.push('history'); },
    },
    BoardViewport: { reset() { trace.push('viewport'); col.replaceChildren(); } },
  });
  c.window = c;
  selection.bind(c);
  vm.createContext(c);
  for (const file of ['dashboard-session-scope.js', 'wb/residency-ledger.js', 'dashboard-frame-cap.js',
    'dashboard-board-staging.js', 'dashboard-frames.js', 'dashboard-session-reset.js', 'rail.js']) {
    vm.runInContext(readAssetSource('wsdashboard', file), c, { filename: file });
  }
  const dispose = c.disposeDocFrames;
  c.disposeDocFrames = list => { trace.push('dispose'); dispose(list); };
  function placeholder(parent = col, mockup = false) {
    return add(parent, 'div', mockup ? { class: 'doc-frame mockup-frame', 'data-mockup-src': 'preview' }
      : { class: 'doc-frame', 'data-srcdoc': '<p>text</p>', 'data-doc': 'same-key', 'data-sandbox': 'allow-scripts' });
  }
  function mount(parent, mockup) {
    const f = c.mountFrame(placeholder(parent, mockup));
    assert.equal(f.tagName, 'IFRAME');
    f.wbSheetWatch = () => stopped.push(f);
    f.wbScrollCard = {};
    return f;
  }
  return { c, col, doc, add, mount, placeholder, observers, trace, posts, watches, unbound, stopped, selection,
    created, frames, timers, writes, run, drain, flushWrites, get scheduled() { return scheduled; }, get paced() { return paced; },
    boot: () => c.sessionBootHooks.forEach(fn => fn()) };
}

function assertDisposed(h, outgoing) {
  const { c } = h;
  for (const f of outgoing) {
    assert.equal(f.isConnected, false);
    assert.equal(c.frameWins.has(f.contentWindow), false);
    assert.equal(f.wbScrollCard, null);
    assert.equal(f.wbSheetWatch, null);
    assert.ok(!c.WsBoardSelection.frameActive(f) && !f.wbNext && !f.wbOld && !f.wbOut && !f.wbCancelReveal);
    assert.ok(h.selection.disposed.includes(f), 'selection disposed for ' + f.tagName);
    assert.equal(h.stopped.filter(n => n === f).length, 1);
    assert.equal(h.unbound.filter(n => n === f).length, 1);
  }
  for (const key of ['frameCap', 'frameCapParked', 'frameCapPaused', 'frameSizes', 'cvUnskip']) {
    assert.equal(c[key].size, 0, key);
  }
  assert.equal(c.frameNext.pending.size, 0);
  assert.equal(c.frameCapChanges, null);
  assert.equal(c.boardLandingGuard, null);
  assert.equal(c.mountList.length + c.cvPending.length + Object.keys(c.topicNear).length, 0);
  assert.ok(!c.mountTask && !c.mockupSyncPending && !c.frameCapTask && !c.frameSizeFrame && !c.cvFrame);
  assert.equal(h.watches.size + h.frames.size + h.timers.size + h.writes.size, 0);
  for (const o of h.observers) assert.equal(o.targets.size + o.records.length, 0);
  const counts = c.wsResidencyLedger.snapshot().frames;
  assert.equal(counts.mounted + counts.protected, 0);
}

test('held navigation and shell return are discarded on session reset', () => {
  const { c } = dashboard();
  c.resetSessionState();
  let holding = true;
  const callbacks = [];
  c.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn) };
  c.boardQ = () => [];
  c.boardBeforeNavigate(() => assert.fail('navigation from a previous session'), { cancel: () => {} });
  assert.equal(callbacks.length, 1);
  c.boardReturnTimer = 1;
  c.boardReturnApply();
  assert.equal(c.boardAfterApply.length, 1);
  c.resetSession();
  assert.equal(c.boardAfterApply.length, 0);
  holding = false;
  callbacks.shift()();
  c.boardApplied();
});

test('A/B/A resets release even detached, protected and staged frames before viewport clearing', () => {
  const h = dashboard(), { c, col, doc } = h;
  let late = () => {};
  for (const session of ['A', 'B', 'A']) {
    const topic = h.add(col, 'section', { class: 'topic', 'data-topic': session });
    const part = h.add(topic, 'div');
    const mockup = h.mount(part, true), focused = h.mount(part), held = h.mount(part), mentioned = h.mount(part);
    const old = h.mount(part), next = h.mount(part), card = h.mount(col);
    const outgoing = [mockup, focused, held, mentioned, old, next, card];
    doc.activeElement = focused;
    h.selection.report(held, 'selected');
    c.mpend = { frame: mentioned };
    c.frameNext(next, old);
    next.dispatchEvent({ type: 'load' });
    if (session === 'B') h.run(h.frames, next.wbRevealFrame);
    const reveal = h.frames.get(next.wbRevealFrame), fallback = [...h.timers.values()][0];
    assert.ok(reveal && fallback);
    c.mockupObserver.unobserve(mockup);
    c.frameCapUnmount(focused);
    h.boot();
    assert.ok(c.frameCapIO.targets.has(focused) && c.mockupObserver.targets.has(mockup));
    assert.ok(c.frameCapChanges.targets.has(doc.body) && c.mockupChanges.targets.has(mockup));
    c.bandBoard(topic);
    assert.ok(c.cvRO.targets.has(part) && c.topicRO.targets.has(topic));
    assert.equal(h.watches.size, 2);
    c.cvRO.fn([{ target: part, contentRect: { height: 40 } }]);
    c.topicNear[session] = topic.wbNear = true;
    doc.dispatchEvent({ type: 'contentvisibilityautostatechange', target: part });
    c.queueFrameHeight(held, 41);
    c.scheduleMockupSync();
    c.frameCapIO.records.push({ target: focused });
    c.mockupObserver.records.push({ target: mockup });
    c.boardLandingBegin([session], () => topic);
    const changes = c.frameCapChanges;
    // A superseded graft can already be outside both the document and the card snapshot.
    old.remove();
    next.remove();
    h.placeholder();
    let resume;
    let waits = 0;
    c.frameInlineWait = () => { waits++; return { then(fn) { resume = fn; } }; };
    c.mountFramesPaced(col);
    assert.ok(c.mountTask && c.mountList.length && resume);
    h.flushWrites();
    late();
    assert.equal(waits, 1, 'a stale inline completion cannot resume this mount queue');
    assert.equal(c.frameCap.size, outgoing.length);
    assert.equal(c.frameNext.pending.size, 1);
    assert.ok(c.frameWins.has(focused.contentWindow));
    c.resetBoardCards = () => { h.trace.push('snapshot'); card.remove(); };
    h.trace.length = h.created.length = 0;
    c.resetSession();
    assert.deepEqual(h.trace, [...Array(outgoing.length - 2).fill('native'), 'snapshot', 'panel', 'rail', 'dispose', 'history', 'viewport']);
    assertDisposed(h, outgoing);
    c.resetSession();
    assertDisposed(h, outgoing);
    assert.equal(c.$('bcol'), col);
    assert.deepEqual(h.created, []);
    assert.deepEqual(h.posts, []);
    late = () => {
      const before = [h.frames.size, h.timers.size, h.scheduled];
      resume(); reveal(); fallback(); next.dispatchEvent({ type: 'load' });
      changes.fn([{ type: 'attributes' }]);
      assert.deepEqual([h.frames.size, h.timers.size, h.scheduled], before);
      assert.equal(h.posts.length, 0);
    };
    late();
  }
});

for (const standalone of [false, true]) {
  test('clearing ledger exhaustion cannot restart paused frames in ' + (standalone ? 'resetSessionDoc' : 'resetSession'), () => {
    const h = dashboard(), { c, col } = h;
    h.boot();
    const mounted = h.mount(), evicted = h.mount();
    const old = h.mount(), next = h.mount();
    c.frameNext(next, old);
    if (standalone) c.frameShow(next);
    c.frameCapVisible(mounted, true);
    const ledger = c.wsResidencyLedger;
    ledger.configure({ frames: 1 });
    c.frameCapVisible(evicted, false);
    h.run(h.frames, c.frameCapTask);
    const [parked] = c.frameCapParked;
    assert.ok(!evicted.isConnected && parked.wbCapBlocked && c.frameCapIO.targets.has(parked));
    assert.equal(ledger.isProtectedExhausted('frames'), true);
    const paused = h.placeholder();
    assert.equal(c.mountFrame(paused), paused);
    h.flushWrites();
    assert.ok(paused.wbCapPauseBtn && c.frameCapPaused.has(paused));
    paused.wbCapPauseBtn.dispatchEvent({ type: 'click' });
    assert.equal(h.writes.size, 1);
    // Leave the next pause button write queued alongside the explicit load.
    c.mountFrame(h.placeholder());
    assert.equal(h.writes.size, 2);
    for (const owner of h.writes.values()) assert.equal(owner, c.frameCap);
    let now = 0;
    c.performance.now = () => (now += 10);
    c.mountFramesPaced(col);
    assert.ok(h.timers.has(c.mountTimer));
    const { scheduled, paced } = h;
    h.created.length = h.trace.length = 0;
    for (let i = 0; i < 2; i++) {
      if (standalone) c.resetSessionDoc();
      else c.resetSession();
      next.dispatchEvent({ type: 'load' });
      assertDisposed(h, [mounted, old, next]);
      assert.equal(ledger.isProtectedExhausted('frames'), false);
      assert.equal(parked.wbCapBlocked, false);
      assert.equal(h.paced, paced);
      assert.equal(h.scheduled, scheduled);
      assert.deepEqual(h.created, []);
      assert.deepEqual(h.posts, []);
      assert.ok(!h.trace.includes('keep'));
    }
  });
}

test('a page without document or rail owners still resets history before clearing the viewport', () => {
  const { c, trace } = dashboard();
  c.wbPanelDiff = c.wbRail = c.disposeDocFrames = undefined;
  c.resetSession();
  assert.deepEqual(trace, ['history', 'viewport']);
});

test('ordinary eviction keeps exemptions, height and anchor, hide promotes a graft and resumes the visible frame', () => {
  const h = dashboard(), { c, doc, col } = h;
  const old = h.mount(), next = h.mount(), focused = h.mount(), held = h.mount(), mentioned = h.mount(), normal = h.mount();
  c.frameNext(next, old);
  doc.activeElement = focused;
  h.selection.report(held, 'selected');
  c.mpend = { frame: mentioned };
  c.queueFrameHeight(normal, 52.4);
  c.unmountFrames(col);
  const p = col.querySelector('div.doc-frame');
  assert.equal(p.style.height, '53px');
  assert.equal(p.getAttribute('data-sandbox'), 'allow-scripts');
  assert.deepEqual(h.trace, ['keep', 'restore']);
  assert.ok(!normal.isConnected && !c.frameWins.has(normal.contentWindow));
  for (const f of [old, next, focused, held, mentioned]) assert.ok(f.isConnected);
  const mockup = h.mount(col, true);
  c.pauseDocFrames(true);
  assert.ok(!mockup.isConnected && c.mockupObserver.targets.has(col.querySelector('[data-mockup-src]')));
  assert.ok(!old.isConnected && next.isConnected && !next.wbNext && next.wbParked);
  assert.equal(c.frameNext.pending.size + h.timers.size, 0);
  assert.ok(h.posts.some(([f, type, paused]) => f === next && type === 'pause' && paused));
  c.pauseDocFrames(false);
  assert.ok(!next.wbParked && col.querySelector('iframe.mockup-frame'));
  assert.ok(h.posts.some(([f, type, paused]) => f === next && type === 'pause' && !paused));
});

test('shell fitting survives frame reset, cancels on replacement/pagehide and rebinds on pageshow', () => {
  const h = dashboard(), { c, doc, add } = h;
  const wrap = add(doc.body, 'div', { class: 'dwrap' });
  c.getComputedStyle = () => ({ gridColumnStart: '2', getPropertyValue: () => '' });
  function strips() {
    const top = add(wrap, 'div', { class: 'top' });
    const left = add(top, 'div', { class: 'top-left' });
    left.getBoundingClientRect = () => ({ right: 50 });
    left.scrollWidth = left.clientWidth = 50;
    const bar = add(doc.body, 'div', { id: 'shell-bottom' });
    const right = add(bar, 'div', { class: 'bot-right' });
    right.getBoundingClientRect = () => ({ width: 40 });
    right.clientWidth = 40;
    right.scrollWidth = 80;
    return { top, left, bar };
  }
  function bind({ top, bar }) {
    c.WsRail.topWatch(top, c);
    c.WsRail.botWatch(bar, c);
    c.WsRail.botWatch(bar, c);
    assert.equal(bar.querySelectorAll('.bot-usage-room').length, 1);
  }
  function resize({ top, left, bar }, compact) {
    const room = bar.querySelector('.bot-usage-room');
    const ro = node => h.observers.filter(o => o instanceof c.ResizeObserver && o.targets.has(node));
    assert.equal(ro(top).length, 1);
    assert.equal(ro(room).length, 1);
    left.scrollWidth = compact ? 100 : 40;
    ro(top)[0].fn([]);
    const size = compact ? 8 : 80;
    ro(room)[0].fn([
      { target: bar, contentBoxSize: [{ inlineSize: size + 16 }] },
      { target: room, borderBoxSize: [{ inlineSize: size }] },
    ]);
    assert.equal(h.writes.size, 1);
    assert.equal(h.frames.size, 1);
  }
  function fit(pair) {
    resize(pair, true);
    h.drain(h.frames);
    h.flushWrites();
    assert.ok(pair.top.classList.contains('tu') && pair.bar.classList.contains('bu'));
  }
  function released({ top, bar }) {
    assert.equal(h.frames.size + h.writes.size, 0);
    assert.equal(bar.querySelector('.bot-usage-room'), null);
    assert.ok(h.observers.every(o => [...o.targets].every(t => !bar.contains(t) && !top.contains(t))));
  }
  const first = strips();
  bind(first);
  c.resetSession(); c.resetSession();
  fit(first);
  first.bar.classList.remove('bu');
  assert.equal(c.WsRail.botFit(first.bar, c), 1);
  assert.ok(first.bar.classList.contains('bu'));
  resize(first, false);
  first.bar.remove(); first.top.remove();
  const second = strips();
  bind(second);
  released(first);
  fit(second);
  resize(second, false);
  second.bar.remove(); second.top.remove();
  const third = strips();
  for (const o of [...h.observers]) if (o.targets.has(doc.body)) o.fn([{ type: 'childList' }]);
  released(second);
  fit(third);
  resize(third, false);
  c.dispatchEvent({ type: 'pagehide' });
  released(third);
  assert.ok(h.observers.every(o => !o.targets.size));
  third.bar.remove(); third.top.remove();
  const restored = strips();
  c.dispatchEvent({ type: 'pageshow' });
  fit(restored);
});
