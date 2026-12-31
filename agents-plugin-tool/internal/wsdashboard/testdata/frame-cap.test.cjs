const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource: source } = require('./asset-source.cjs');
const read = name => source('wsdashboard', name);
function func(name) {
  const match = read('dashboard-frames.js').match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
  assert.ok(match, name);
  return match[0];
}
function boardSelection(env) {
  const frames = new Set();
  function selected(f) {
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
    frameActive(f) { return !!selected(f); },
    frameIn,
    activeIn(root) { return frameIn(root); },
    report(f, text) {
      const previous = selected(f);
      if (!!previous === !!text) return;
      if (previous) frames.delete(previous);
      else frames.add(new WeakRef(f));
      if (env) {
        if (env.WsBoardVirtual) env.WsBoardVirtual.markExemptDirty(f);
        if (env.frameCapSchedule) env.frameCapSchedule();
        if (previous && env.boardSelectionReleased) env.boardSelectionReleased(f);
      }
    },
    dispose(f) {
      const ref = selected(f);
      if (ref) frames.delete(ref);
    },
  };
}
function harness(noIO = false, opts = {}) {
  const listeners = {}, boots = [], resets = [], raf = [], observers = [], mutations = [], lifecycle = [];
  class El {
    constructor(tag, attrs = {}) { this.tagName = tag.toUpperCase(); this.attrs = { ...attrs }; this.nodeType = 1; this.children = []; this.style = {}; this.open = true; this.contentWindow = {}; }
    addEventListener(name, fn, options) { (this.events ||= new Map()).set(name, { fn, once: options?.once }); }
    fire(name) { const event = this.events?.get(name); if (event?.once) this.events.delete(name); event?.fn(); }
    getBoundingClientRect() { return this.rect || { width: 100, height: 100, left: 0, right: 100, top: 2000, bottom: 2100 }; }
    get isConnected() { return this === body || !!this.parentNode?.isConnected; }
    get attributes() { return Object.entries(this.attrs).map(([name, value]) => ({ name, value })); }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    getAttribute(k) { return this.attrs[k] ?? null; }
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); }
    removeAttribute(k) { delete this.attrs[k]; }
    get classList() { return { contains: c => (this.attrs.class || '').split(' ').includes(c) }; }
    matches(sel) { return sel.split(',').some(s => { s = s.trim(); const tag = s.match(/^\w+/); return (!tag || tag[0].toUpperCase() === this.tagName) && [...s.matchAll(/\.([\w-]+)/g)].every(m => this.classList.contains(m[1])) && [...s.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)].every(m => this.hasAttribute(m[1]) && (m[2] === undefined || this.getAttribute(m[1]) === m[2])); }); }
    closest(sel) { for (let n = this; n; n = n.parentNode) if (n.matches(sel)) return n; return null; }
    contains(n) { return n === this || this.children.some(c => c.contains(n)); }
    appendChild(n) { n.parentNode = this; this.children.push(n); return n; }
    removeChild(n) { const i = this.children.indexOf(n); if (i >= 0) { this.children.splice(i, 1); n.parentNode = null; } return n; }
    replaceChild(n, old) { this.children[this.children.indexOf(old)] = n; n.parentNode = this; old.parentNode = null; }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    querySelectorAll(sel) { return this.children.flatMap(n => [...(n.matches(sel) ? [n] : []), ...n.querySelectorAll(sel)]); }
  }
  const body = new El('body');
  const box = body.appendChild(new El('div')), scroller = body;
  scroller.clientHeight = 200;
  const doc = { body, activeElement: null, createElement: t => new El(t), addEventListener: (n, fn) => (listeners[n] ||= []).push(fn) };
  class IO {
    constructor(fn, options = {}) { this.fn = fn; this.options = options; this.nodes = new Set(); observers.push(this); }
    observe(n) { this.nodes.add(n); }
    unobserve(n) { this.nodes.delete(n); }
    disconnect() { this.nodes.clear(); }
    takeRecords() { return []; }
    report(n, visible) { this.fn([{ target: n, isIntersecting: visible }]); }
  }
  class MO { constructor(fn) { this.fn = fn; mutations.push(this); } observe(target, options) { this.options = options; } disconnect() { this.disconnected = true; } }
  const c = { console, doc, document: doc, IntersectionObserver: noIO ? null : IO, MutationObserver: MO,
    requestAnimationFrame: fn => { raf.push(fn); return raf.length; }, cancelAnimationFrame: () => {},
    wsWritePhase: fn => fn(),
    onSessionBoot: fn => boots.push(fn), onSessionReset: fn => resets.push(fn),
    addEventListener: doc.addEventListener, innerHeight: 800, innerWidth: 1000,
    q: (s, n = body) => n.querySelectorAll(s), $: id => id === 'convo' ? scroller : null,
    entriesBox: () => box, swapBoot: false, shHidden: false, frameWins: new Map(), frameSizes: new Map(),
    ConvoScroll: { captureAnchor: () => ({}), restoreAnchor() {} }, setTimeout, clearTimeout,
    WsPanelCard: { frameLifecycle(f, unmount) { lifecycle.push([f, unmount]); } },
    anchorOwner: f => f?.closest('section[data-topic]'), anchorId: n => n ? 't:' + n.getAttribute('data-topic') : null,
    isMockupFrame: f => f.hasAttribute('data-mockup-src'), mockupObserver: null,
    trackMockup() {}, wakeFrames() {}, frameNear: () => true, mountFramesPaced: n => n.querySelectorAll('div.doc-frame').forEach(p => c.mountFrame(p)),
  };
  c.window = c;
  const selection = boardSelection(c);
  c.WsBoardSelection = selection;
  vm.createContext(c);
  const ledgerSrc = opts.ledger ? read('wb/residency-ledger.js') : '';
  vm.runInContext(ledgerSrc + read('dashboard-frame-cap.js') + read('dashboard-conversation-frames.js') + ['frameShown', 'frameUnband', 'mountFrame', 'unmountFrame'].map(func).join(''), c);
  function flush() { let left = 100; while (raf.length) { assert.ok(left--, 'no recurring idle frame'); raf.shift()(); } }
  function frame(parent = body, frameOpts) { return c.mountFrame(parent.appendChild(new El('div', { class: 'doc-frame', 'data-srcdoc': '<p>hello</p>', 'data-doc': 'd', 'data-sandbox': '' })), frameOpts); }
  const viewport = observers[0];
  return { c, El, body, box, frame, flush, raf, viewport, lifecycle, mutations, observers, boots, selection,
    reset: () => resets.slice().forEach(fn => fn()),
    event: name => (listeners[name] || []).forEach(fn => fn()),
    report(f, visible) { viewport.report(f, visible); flush(); },
    mounted: () => body.querySelectorAll('iframe.doc-frame'),
    group(attrs) { return body.appendChild(new El('section', attrs)); },
  };
}

test('cap evicts least recently visible across board and conversation through the real lifecycle', () => {
  const h = harness(), frames = Array.from({ length: 15 }, (_, i) => h.frame(i % 2 ? h.box : h.body));
  frames.forEach(f => h.viewport.report(f, false));
  h.viewport.report(frames[0], true); h.viewport.report(frames[0], false);
  h.c.frameSizes.set(frames[1], 321.2);
  h.flush();
  assert.equal(h.mounted().length, 12);
  assert.deepEqual(h.lifecycle.filter(x => x[1]).map(x => frames.indexOf(x[0])), [1, 2, 3]);
  const p = [...h.c.frameCapParked][0];
  assert.equal(p.style.height, '322px');
  assert.equal(p.wbUnmounted, true);
  assert.equal(h.c.frameWins.has(frames[1].contentWindow), false);
  assert.equal(h.c.mountFrame(p), p, 'ordinary paced scans cannot undo a cap eviction');
  h.report(p, false);
  assert.equal(h.mounted().length, 12, 'initial replacement observer report does not remount');
  h.report(p, true);
  assert.equal(h.mounted().length, 12, 'viewport entry remounts and reclaims another old frame');
  assert.equal(h.lifecycle.filter(x => !x[1]).length, 16);
});

for (const kind of ['viewport', 'focus', 'selection', 'active', 'docked', 'overview', 'preview', 'max', 'panel-max', 'pinned', 'graft']) {
  test('protected overflow and transition reclaim: ' + kind, () => {
    const h = harness(), attrs = { active: { class: 'bcard', 'data-active': '' }, docked: { 'data-docked': '' }, overview: { 'data-overview-live': '' }, preview: { class: 'overview-preview-stage' }, max: { 'data-max': '' }, 'panel-max': { 'data-has-panel-max': '' }, pinned: { class: 'bcard', 'data-kind': 'panel' } };
    const group = h.group(attrs[kind] || {}), fs = Array.from({ length: 13 }, () => h.frame(group));
    if (kind === 'pinned') h.c.WsCards = { list: () => [{ el: group, pinned: 1 }] };
    // Focus is unique; the other twelve remain viewport-protected.
    fs.forEach((f, i) => h.viewport.report(f, kind === 'viewport' || kind === 'focus' && i > 0));
    if (kind === 'focus') h.c.doc.activeElement = fs[0];
    if (kind === 'selection') fs.forEach(f => h.selection.report(f, 'selected'));
    if (kind === 'graft') fs.forEach(f => f.wbNext = {});
    h.flush();
    assert.equal(h.mounted().length, 13);
    assert.equal(h.lifecycle.filter(x => x[1]).length, 0);
    if (kind === 'viewport') h.viewport.report(fs[0], false);
    else if (kind === 'focus') { h.c.doc.activeElement = null; h.event('focusout'); }
    else if (kind === 'selection') h.selection.report(fs[0], '');
    else if (kind === 'graft') { fs[0].wbNext = null; h.event('pointerup'); }
    else {
      group.attrs = {}; if (kind === 'pinned') h.c.WsCards = { list: () => [] };
      h.boots[0](); h.mutations[0].fn([{ type: 'attributes', target: group }]);
    }
    h.flush();
    assert.equal(h.mounted().length, 12);
    assert.equal(h.lifecycle.filter(x => x[1]).length, 1);
  });
}

test('near re-observation keeps eviction blocked until a real band transition', () => {
  const h = harness(); h.c.convoFramesSync();
  const fs = Array.from({ length: 13 }, () => h.frame(h.box));
  const near = h.observers.find(o => o.options.rootMargin === '200px 0px');
  fs.forEach(f => { h.c.convoBandWatch(f, true); h.viewport.report(f, false); });
  h.flush();
  const p = [...h.c.frameCapParked][0];
  assert.equal(h.c.convoBand.nodes.get(p).near, true, 'swap carries near state');
  near.report(p, true); h.flush();
  assert.equal(h.mounted().length, 12);
  near.report(p, false); near.report(p, true); h.flush();
  assert.equal(h.lifecycle.filter(x => !x[1]).length, 14, 'genuine re-entry mounts through the existing band path');
});

test('conversation FAR is three scroller heights and NEAR and board FAR stay unchanged', () => {
  const h = harness(); h.c.convoFramesSync();
  const f = h.frame(h.box); h.c.convoBandWatch(f, true);
  const near = h.observers.find(o => o.options.rootMargin === '200px 0px');
  const far = h.observers.find(o => o.options.rootMargin === '600px 0px');
  assert.ok(near); assert.ok(far);
  // A box 601px beyond the scroller bottom is outside 3h, inside the old 8h.
  const gap = 601, margin = parseInt(far.options.rootMargin);
  far.report(f, gap <= margin);
  assert.equal(h.mounted().length, 0);
  assert.equal(h.lifecycle.filter(x => x[1]).length, 1);
  assert.match(read('dashboard.js'), /FAR = "300% 0px"/);
});

const watched = ['data-docked', 'data-active', 'data-overview-live', 'data-max', 'data-has-panel-max', 'hidden', 'open', 'aria-pressed'];

test('settled frames ignore clock text replacements, unrelated subtrees and sibling controls', () => {
  const h = harness(false, { ledger: true }), card = h.group({ class: 'bcard' });
  const control = card.appendChild(new h.El('button'));
  h.report(h.frame(card), false);
  for (const attributeName of watched) {
    h.mutations[0].fn([{ type: 'childList', target: control, addedNodes: [{ nodeType: 3 }], removedNodes: [{ nodeType: 3 }] }]);
    assert.equal(h.raf.length, 0, 'clock text');
    h.mutations[0].fn([{ type: 'childList', target: card, addedNodes: [], removedNodes: [new h.El('span')] }]);
    assert.equal(h.raf.length, 0, 'unrelated element');
    control.setAttribute(attributeName, 'true');
    h.mutations[0].fn([{ type: 'attributes', target: control, attributeName }]);
    assert.equal(h.raf.length, 0, attributeName);
  }
});

test('watched changes on the owner or frame coalesce and reconcile protection leases', () => {
  const h = harness(false, { ledger: true }), card = h.group({ class: 'bcard' }), f = h.frame(card);
  h.report(f, false);
  const reasons = { 'data-docked': 'docked', 'data-active': 'selection', 'data-overview-live': 'nav-transaction',
    'data-max': 'docked', 'data-has-panel-max': 'docked' };
  for (const attributeName of watched) {
    assert.ok(h.mutations[0].options.attributeFilter.includes(attributeName), attributeName);
    const target = attributeName === 'hidden' ? f : card;
    const record = { type: 'attributes', target, attributeName };
    target.setAttribute(attributeName, 'true');
    h.mutations[0].fn([record]);
    h.mutations[0].fn([record]);
    assert.equal(h.raf.length, 1, attributeName);
    h.flush();
    const ledger = h.c.wsResidencyLedger;
    if (reasons[attributeName]) assert.ok(ledger.hasLease(h.c.frameCapOwner(f), reasons[attributeName]), attributeName);
    else assert.equal(ledger.snapshot().frames.protected, 0, attributeName);
    target.removeAttribute(attributeName);
    h.mutations[0].fn([record]);
    assert.equal(h.raf.length, 1, attributeName);
    h.flush();
    assert.equal(ledger.snapshot().frames.protected, 0, attributeName);
  }
});

for (const nested of [false, true]) test('observer tracks insertion and drops hidden orphan before reclaim, nested=' + nested, () => {
  const h = harness(false, { ledger: true });
  h.boots[0]();
  const f = new h.El('iframe', { class: 'doc-frame' });
  const root = nested ? new h.El('div', { 'data-docked': '' }) : f;
  if (nested) root.appendChild(f);
  h.body.appendChild(root);
  h.mutations[0].fn([{ type: 'childList', addedNodes: [root], removedNodes: [] }]);
  assert.ok(h.c.frameCap.has(f));
  assert.equal(h.raf.length, 1);
  h.flush();

  h.c.doc.hidden = true;
  const dropped = [];
  f.wbRelay = { drop(frame) { dropped.push(frame); } };
  h.body.removeChild(root);
  h.mutations[0].fn([{ type: 'childList', addedNodes: [], removedNodes: [root] }]);
  assert.deepEqual(dropped, [f]);
  assert.equal(h.raf.length, 1);
  h.flush();
  assert.equal(h.c.frameCap.size, 0);
  assert.equal(h.viewport.nodes.size, 0);
  assert.equal(h.c.wsResidencyLedger.snapshot().protectedResidency.leaseCount, 0);
});

test('moving a connected subtree changes leases without dropping its relay', () => {
  const h = harness(false, { ledger: true });
  const from = h.group({ 'data-docked': '' }), to = h.group({ class: 'topic', 'data-active': '' });
  const row = from.appendChild(new h.El('div')), f = h.frame(row);
  h.report(f, false);
  const ledger = h.c.wsResidencyLedger, owner = h.c.frameCapOwner(f);
  assert.ok(ledger.hasLease(owner, 'docked'));
  f.wbRelay = { drop() { assert.fail('moved frame is still connected'); } };
  to.appendChild(from.removeChild(row));
  h.mutations[0].fn([
    { type: 'childList', target: from, addedNodes: [], removedNodes: [row] },
    { type: 'childList', target: to, addedNodes: [row], removedNodes: [] },
  ]);
  assert.equal(h.raf.length, 1);
  h.flush();
  assert.equal(ledger.hasLease(owner, 'docked'), false);
  assert.ok(ledger.hasLease(owner, 'selection'));

  // A frame moved back from outside the observed body has only an addition.
  from.appendChild(to.removeChild(row));
  h.mutations[0].fn([{ type: 'childList', target: from, addedNodes: [row], removedNodes: [] }]);
  h.flush();
  assert.ok(ledger.hasLease(owner, 'docked'));
  assert.equal(ledger.hasLease(owner, 'selection'), false);
});

for (const paused of [false, true]) test('placeholder alone keeps observer cleanup active, paused=' + paused, () => {
  const h = harness(false, { ledger: true }), group = h.group({});
  h.boots[0]();
  h.c.wsResidencyLedger.configure({ frames: 0 });
  const node = h.frame(group, { manual: !paused });
  if (!paused) h.report(node, false);
  const collection = paused ? h.c.frameCapPaused : h.c.frameCapParked;
  const [p] = collection.keys();
  assert.ok(p && group.contains(p));
  assert.equal(h.c.frameCap.size, 0);
  h.mutations[0].fn([{ type: 'attributes', target: group, attributeName: 'open' }]);
  assert.equal(h.raf.length, 1);
  h.flush();
  h.body.removeChild(group);
  h.mutations[0].fn([{ type: 'childList', addedNodes: [], removedNodes: [group] }]);
  assert.equal(h.raf.length, 1);
  h.flush();
  assert.equal(collection.size, 0);
  assert.equal(h.viewport.nodes.size, 0);
  assert.ok(!p.wbCapPauseBtn);
});

test('session boots reuse the page observer', () => {
  const h = harness();
  h.boots[0](); h.boots[0]();
  assert.equal(h.mutations.length, 1);
});

test('the first mount installs the observer without a boot, and again after reset', () => {
  const h = harness();
  assert.equal(h.mutations.length, 0, 'no mounted frame, no observer');
  h.frame(); h.frame();
  assert.equal(h.mutations.length, 1);
  h.reset();
  assert.equal(h.mutations[0].disconnected, true);
  assert.equal(h.c.frameCapChanges, null);
  h.frame(); h.boots[0]();
  assert.equal(h.mutations.length, 2);
  assert.equal(h.mutations[1].disconnected, undefined);
});

test('without IO, a real viewport entry remounts while ordinary scans stay blocked', () => {
  const h = harness(true);
  Array.from({ length: 13 }, () => h.frame());
  h.flush();
  assert.equal(h.mounted().length, 12);
  const p = [...h.c.frameCapParked][0];
  assert.equal(h.c.mountFrame(p), p);
  p.rect = { width: 100, height: 100, left: 0, right: 100, top: 10, bottom: 110 };
  h.event('scroll'); h.flush();
  assert.equal(h.lifecycle.filter(x => !x[1]).length, 14);
  assert.equal(h.mounted().length, 12);
});

test('landing guard holds bounded keys through placeholder mounts and retires after the height commit', () => {
  const h = harness(), c = h.c, topic = h.group({ 'data-topic': 'landing' });
  const p = c.doc.createElement('div'); p.setAttribute('class', 'doc-frame'); p.setAttribute('data-srcdoc', '<p>x</p>'); topic.appendChild(p);
  c.boardLandingBegin(['t:landing'], () => topic);
  assert.equal(c.boardLandingState().pending, 1); assert.equal(c.boardLandingHoldsKey('t:other'), false);
  const f = c.mountFrame(p);
  assert.equal(c.boardLandingState().pending, 1); assert.equal(c.boardLandingHolds(f), true);
  assert.ok(f.wbMeasureGen > 0); assert.equal(f.wbMeasured, undefined);
  h.viewport.report(f, false);
  assert.equal(c.frameCapProtected(f, c.frameCap.get(f)), true, 'stale offscreen IO cannot evict the landing');
  let committed = false;
  c.BoardScroll = { beginUpdate: () => ({}), applyGeometryDelta() {}, commitUpdate() { assert.equal(c.boardLandingState().pending, 1); committed = true; } };
  c.convoFrameHeights = () => {}; c.boardKeep = () => null; c.postTheme = () => {};
  const measured = c.boardLandingMeasured;
  c.boardLandingMeasured = f => { assert.equal(committed, true, 'retirement follows commitUpdate'); measured(f); };
  c.frameSizes.set(f, 350);
  vm.runInContext(func('applyFrameHeights'), c); c.applyFrameHeights();
  assert.equal(f.wbMeasured, f.wbMeasureGen); assert.equal(c.boardLandingState(), null);
  const p2 = c.unmountFrame(f), next = c.mountFrame(p2);
  assert.ok(next.wbMeasureGen > f.wbMeasureGen, 'each remount owns a fresh generation');
  c.boardLandingBegin(['t:landing'], () => topic);
  assert.equal(c.boardLandingState().pending, 1, 'an old committed height cannot release a remount');
  c.boardLandingEnd(); assert.equal(c.boardLandingState(), null);
});

for (const retire of ['error', 'unmount', 'skip', 'end']) test('landing guard retires a never-measured frame on ' + retire, () => {
  const h = harness(), c = h.c, topic = h.group({ 'data-topic': 'landing' }), f = h.frame(topic);
  c.boardLandingBegin(['t:landing'], () => topic);
  assert.equal(c.boardLandingState().pending, 1);
  if (retire === 'error') f.fire('error');
  if (retire === 'unmount') c.unmountFrame(f);
  if (retire === 'skip') {
    const p = c.unmountFrame(f);
    c.boardLandingBegin(['t:landing'], () => topic);
    topic.hidden = true;
    Object.assign(c, { mountList: [p], mountTask: true, mountTimer: 0, performance: { now: () => 0 } });
    vm.runInContext(func('mountSlice'), c); c.mountSlice();
  }
  if (retire === 'end') c.boardLandingEnd();
  assert.equal(c.boardLandingState(), null); assert.equal(c.boardLandingHoldsKey('t:landing'), false);
});

test('landing sync follows stub hydration and card identity changes and drains disconnected entries', () => {
  const h = harness(), c = h.c, stub = h.group({ 'data-topic': 'landing', 'data-wb-stub': '1' });
  let current = stub;
  c.boardLandingBegin(['t:landing'], () => current);
  assert.equal(c.boardLandingState().pending, 1);
  const f = h.frame(stub); stub.removeAttribute('data-wb-stub');
  c.boardLandingSync(() => current);
  assert.equal(c.boardLandingState().pending, 1, 'hydration transfers readiness to the mount');
  const replacement = h.group({ 'data-topic': 'landing' }), next = h.frame(replacement);
  stub.parentNode.children = stub.parentNode.children.filter(n => n !== stub); stub.parentNode = null;
  current = replacement; c.boardLandingSync(() => current);
  assert.equal(c.boardLandingState().pending, 1); assert.equal(c.boardLandingHolds(next), true);
  c.boardLandingMeasured(f); assert.equal(c.boardLandingState().pending, 1, 'an obsolete generation cannot release the replacement');
  c.boardLandingMeasured(next); assert.equal(c.boardLandingState(), null);
  c.boardLandingBegin(['t:landing'], () => current);
  assert.equal(c.boardLandingState(), null, 'already measured frames require no protection');
});

for (const beforeLand of [true, false]) test('failed generation stays retired across navigation: before land=' + beforeLand, () => {
  const h = harness(), c = h.c, topic = h.group({ 'data-topic': 'landing' }), f = h.frame(topic);
  if (!beforeLand) c.boardLandingBegin(['t:landing'], () => topic);
  f.fire('error');
  assert.equal(c.boardLandingState(), null);
  c.boardLandingBegin(['t:landing'], () => topic);
  assert.equal(c.boardLandingState(), null, 'failed iframe cannot re-enroll');
  const next = c.mountFrame(c.unmountFrame(f));
  assert.ok(next.wbMeasureGen > f.wbMeasureGen);
  c.boardLandingBegin(['t:landing'], () => topic);
  assert.equal(c.boardLandingState().pending, 1, 'fresh mount must enroll');
  c.boardLandingMeasured(next);
  assert.equal(c.boardLandingState(), null);
});

for (const release of ['error', 'measured', 'end']) test('landing release resumes deferred cap reclaim: ' + release, () => {
  const h = harness(), c = h.c, topic = h.group({ 'data-topic': 'landing' });
  const frames = Array.from({ length: 15 }, () => h.frame(topic));
  c.boardLandingBegin(['t:landing'], () => topic);
  frames.forEach(f => h.viewport.report(f, false)); h.flush();
  assert.equal(h.mounted().length, 15, 'guard protects offscreen mounts');
  if (release === 'end') c.boardLandingEnd();
  else frames.forEach(f => release === 'error' ? f.fire('error') : c.boardLandingMeasured(f));
  assert.equal(c.boardLandingState(), null);
  assert.equal(h.mounted().length, 15, 'release does not reclaim synchronously');
  h.flush();
  assert.equal(h.mounted().length, 12, 'queued reclaim needs no further input or IO event');
});

test('ledger counts mounted frames, respects configured ceiling, and clears on unmount and session reset', () => {
  const h = harness(false, { ledger: true });
  const ledger = h.c.wsResidencyLedger;
  ledger.configure({ frames: 3 });
  const fs = Array.from({ length: 5 }, () => h.frame());
  assert.equal(ledger.snapshot().frames.mounted, 5);
  assert.equal(ledger.snapshot().frames.limit, 3);
  fs.forEach(f => h.viewport.report(f, false));
  h.flush();
  assert.equal(h.mounted().length, 3);
  assert.equal(ledger.snapshot().frames.mounted, 3);
  h.c.unmountFrame(fs[2]);
  assert.equal(ledger.snapshot().frames.mounted, 2);
  h.reset();
  assert.equal(ledger.snapshot().frames.mounted, 0);
  assert.equal(ledger.snapshot().protectedResidency.leaseCount, 0);
});

test('ledger syncs reasoned protection leases and releases them on unpin/unmount', () => {
  const h = harness(false, { ledger: true });
  h.boots[0]();
  const ledger = h.c.wsResidencyLedger;
  const dockedGroup = h.group({ 'data-docked': '' });
  const panelGroup = h.group({ class: 'bcard', 'data-kind': 'panel' });
  const activeGroup = h.group({ class: 'bcard', 'data-active': '' });
  h.c.WsCards = { list: () => [{ el: panelGroup, pinned: 1 }] };

  const fDocked = h.frame(dockedGroup);
  const fPinned = h.frame(panelGroup);
  const fActive = h.frame(activeGroup);
  const fSel = h.frame();
  h.selection.report(fSel, 'selected');
  const fFocus = h.frame();
  h.c.doc.activeElement = fFocus;
  const fVis = h.frame();
  [fDocked, fPinned, fActive, fSel, fFocus].forEach(f => h.viewport.report(f, false));
  h.viewport.report(fVis, true);
  h.flush();

  let snap = ledger.snapshot();
  assert.equal(snap.frames.mounted, 6);
  assert.equal(snap.frames.protected, 6);
  assert.equal(snap.protectedResidency.byReason.docked.leases, 2);
  assert.equal(snap.protectedResidency.byReason.selection.leases, 2);
  assert.equal(snap.protectedResidency.byReason['focus-ime'].leases, 1);
  assert.equal(snap.protectedResidency.byReason['nav-transaction'].leases, 1);

  panelGroup.attrs = {};
  h.c.WsCards = { list: () => [] };
  h.mutations[0].fn([{ type: 'attributes', target: panelGroup }]);
  h.selection.report(fSel, '');
  h.c.doc.activeElement = null;
  h.event('focusout');
  h.viewport.report(fVis, false);
  h.flush();

  snap = ledger.snapshot();
  assert.equal(snap.frames.protected, 2, 'only docked and active remain protected');
  assert.equal(snap.protectedResidency.byReason.docked.leases, 1);
  assert.equal(snap.protectedResidency.byReason.selection.leases, 1);
  assert.equal(snap.protectedResidency.byReason['focus-ime'], undefined);
  assert.equal(snap.protectedResidency.byReason['nav-transaction'], undefined);

  h.c.unmountFrame(fDocked);
  h.c.unmountFrame(fActive);
  snap = ledger.snapshot();
  assert.equal(snap.frames.protected, 0);
  assert.equal(snap.protectedResidency.leaseCount, 0);
});

test('protected exhaustion pauses optional mounts while allowing explicit user mount and resuming on release', () => {
  const h = harness(false, { ledger: true });
  h.boots[0]();
  const ledger = h.c.wsResidencyLedger;
  ledger.configure({ frames: 2 });

  const docked = h.group({ 'data-docked': '' });
  const f1 = h.frame(docked);
  const f2 = h.frame(docked);
  [f1, f2].forEach(f => h.viewport.report(f, false));
  h.flush();
  assert.equal(ledger.isProtectedExhausted('frames'), true);

  const optHolder = h.body.appendChild(new h.El('div', { class: 'doc-frame', 'data-srcdoc': '<p>opt</p>', 'data-doc': 'opt', 'data-sandbox': '' }));
  const res = h.c.mountFrame(optHolder);
  assert.equal(res, optHolder, 'optional mount is paused when protected frames exhaust ceiling');
  assert.equal(optHolder.getAttribute('data-wb-residency-paused'), '1');
  assert.equal(h.mounted().length, 2);

  const explicitHolder = h.body.appendChild(new h.El('div', { class: 'doc-frame', 'data-srcdoc': '<p>exp</p>', 'data-doc': 'exp', 'data-sandbox': '' }));
  const explicitFrame = h.c.mountFrame(explicitHolder, { manual: true });
  assert.equal(explicitFrame.tagName, 'IFRAME', 'explicit manual mount stays allowed under exhaustion');
  h.viewport.report(explicitFrame, false);
  h.flush();
  // Explicit frame is unprotected while docked frames are protected, so docked frames stay mounted.
  assert.ok(f1.isConnected && f2.isConnected, 'protected docked frames are never evicted');

  // Unmount or undock a protected frame -> exhaustion clears and paused optional placeholder auto-mounts.
  docked.attrs = {};
  h.mutations[0].fn([{ type: 'attributes', target: docked }]);
  h.flush();
  assert.equal(ledger.isProtectedExhausted('frames'), false);
  assert.equal(optHolder.isConnected, false, 'paused optional placeholder replaced by mounted iframe on exhaustion release');
  assert.equal(h.mounted().length, 2);
});
