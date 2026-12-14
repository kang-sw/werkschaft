const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource: source } = require('./asset-source.cjs');
const read = name => source('wsdashboard', name);

// virtualIsItemExempt is the board's protection predicate the freeze module
// reuses; the real function is loaded so the "docked aside" rule is tested
// against the actual vocabulary.
function exemptSource() {
  const match = read('dashboard-board-virtual.js').match(/\n  function virtualIsItemExempt\([\s\S]*?\n  \}\n/);
  assert.ok(match, 'virtualIsItemExempt');
  return 'var virtualHydrating = null;' + match[0];
}

function harness(opts = {}) {
  const listeners = {}, boots = [], resets = [], observers = [], mutations = [], errors = [];
  const reads = [], writes = [], log = { scroll: [], structure: [], display: [] };
  let phase = 'idle';
  class El {
    constructor(tag, attrs = {}) {
      this.tagName = tag.toUpperCase(); this.attrs = { ...attrs }; this.nodeType = 1; this.children = []; this._top = 0;
      const self = this;
      this.style = new Proxy({}, { set(o, k, v) { if (k === 'display') log.display.push([self, v]); o[k] = v; return true; } });
    }
    get isConnected() { return this === doc.documentElement || !!this.parentNode?.isConnected; }
    get scrollTop() { return this._top; }
    set scrollTop(v) { log.scroll.push({ el: this, value: v, phase }); this._top = v; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    getAttribute(k) { return this.attrs[k] ?? null; }
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); }
    removeAttribute(k) { delete this.attrs[k]; }
    get classList() { return { contains: c => (this.attrs.class || '').split(' ').includes(c) }; }
    // Pseudo-classes (:popover-open, :scope) never match in this fake DOM.
    matches(sel) {
      return sel.split(',').some(s => {
        s = s.trim();
        if (s.replace(/\[[^\]]*\]/g, '').includes(':')) return false;
        const tag = s.match(/^\w+/);
        return (!tag || tag[0].toUpperCase() === this.tagName) && [...s.matchAll(/\.([\w-]+)/g)].every(m => this.classList.contains(m[1])) &&
          [...s.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)].every(m => this.hasAttribute(m[1]) && (m[2] === undefined || this.getAttribute(m[1]) === m[2]));
      });
    }
    closest(sel) { for (let n = this; n && n.nodeType === 1; n = n.parentNode) if (n.matches(sel)) return n; return null; }
    contains(n) { return n === this || this.children.some(c => c.contains(n)); }
    appendChild(n) { if (opts.counting) log.structure.push(['append', n]); n.parentNode = this; this.children.push(n); return n; }
    removeChild(n) { if (opts.counting) log.structure.push(['remove', n]); const i = this.children.indexOf(n); if (i >= 0) { this.children.splice(i, 1); n.parentNode = null; } return n; }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    querySelectorAll(sel) { return this.children.flatMap(n => [...(n.matches(sel) ? [n] : []), ...n.querySelectorAll(sel)]); }
  }
  const el = (parent, tag, attrs) => parent.appendChild(new El(tag, attrs));
  const doc = {
    documentElement: new El('html'), activeElement: null, hidden: false,
    addEventListener: (n, fn) => (listeners[n] ||= []).push(fn),
    getElementById: id => doc.documentElement.querySelector('[id="' + id + '"]'),
  };
  if (opts.compact) doc.documentElement.setAttribute('data-compact', '1');
  const body = doc.body = el(doc.documentElement, 'body');

  // Real nesting: #bgal > .gal-viewport > .gal-page[data-active] > .gal-pane >
  // section.topic (> .tophead + .gal-pbody) or .bcard (> .bc-in > .bc-body).
  const gal = el(body, 'div', { id: 'bgal', class: 'bgal' }), vp = el(gal, 'div', { class: 'gal-viewport' });
  const page1 = el(vp, 'div', { class: 'gal-page', 'data-page': '0', 'data-active': '' });
  const page2 = el(vp, 'div', { class: 'gal-page', 'data-page': '1' });
  function topicPane(page, name) {
    const pane = el(page, 'div', { class: 'gal-pane', 'data-ref': name });
    const topic = el(pane, 'section', { class: 'topic', 'data-topic': name });
    el(topic, 'div', { class: 'tophead' });
    return { pane, topic, body: el(topic, 'div', { class: 'gal-pbody' }) };
  }
  function cardPane(page, name) {
    const pane = el(page, 'div', { class: 'gal-pane', 'data-ref': name });
    const card = el(pane, 'div', { class: 'bcard', 'data-docked': '' }), inner = el(card, 'div', { class: 'bc-in' });
    el(inner, 'div', { class: 'bc-hd' });
    return { pane, card, body: el(inner, 'div', { class: 'bc-body' }) };
  }
  const a = topicPane(page1, 'a'), b = cardPane(page1, 'b'), c3 = topicPane(page2, 'c');
  const conv = el(body, 'div', { id: 'conv-pages' });
  const cvPanel = el(conv, 'div', { class: 'conv-page-panel', 'data-cv-tab': 'x', 'data-cv-off': '' });
  const cv = topicPane(cvPanel, 'cv');
  const outside = el(body, 'div', { class: 'loose' });

  class IO {
    constructor(fn, options) { this.fn = fn; this.options = options; this.nodes = new Set(); observers.push(this); }
    observe(n) { this.nodes.add(n); }
    unobserve(n) { this.nodes.delete(n); }
    report(n, visible) { this.fn([{ target: n, isIntersecting: visible }]); }
  }
  class MO {
    constructor(fn) { this.fn = fn; this.targets = []; mutations.push(this); }
    observe(n, o) { this.targets.push([n, o]); }
    fire(...targets) { this.fn(targets.map(target => ({ type: 'attributes', target }))); }
  }
  const ctx = {
    console: { error: e => errors.push(e) }, document: doc, IntersectionObserver: IO, MutationObserver: MO,
    wsReadPhase: (fn, job) => { reads.push([fn, job]); }, wsWritePhase: (fn, job) => { writes.push([fn, job]); },
    onSessionBoot: fn => boots.push(fn), onSessionReset: fn => resets.push(fn),
    virtualDescribeFlags: opts.describe || (() => ({ isTopic: true, docked: true })),
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(exemptSource() + read('dashboard-panel-freeze.js'), ctx);
  function flush() {
    let left = 50;
    while (reads.length || writes.length) {
      assert.ok(left--, 'passes settle');
      const r = reads.splice(0); phase = 'read'; r.forEach(([fn]) => fn());
      const w = writes.splice(0); phase = 'write'; w.forEach(([fn]) => fn());
      phase = 'idle';
    }
  }
  flush();
  const io = observers[0], mo = mutations[0], api = ctx.WsPanelFreeze;
  return {
    ctx, api, doc, El, el, io, mo, flush, errors, log, a, b, c3, cv, page1, page2, cvPanel, outside, resets,
    phase: () => phase,
    event: (name, e = {}) => (listeners[name] || []).forEach(fn => fn(e)),
    see(x, visible) { io.report(x.pane, visible); flush(); },
  };
}
const frozenAttr = x => x.pane.hasAttribute('data-wb-frozen');

test('one shared observer and attribute-only mutation observer watch every gallery pane', () => {
  const h = harness();
  assert.equal(h.io && h.io.options.rootMargin, '200px 0px');
  assert.deepEqual([...h.io.nodes], [h.a.pane, h.b.pane, h.c3.pane, h.cv.pane]);
  assert.deepEqual(h.mo.targets.map(([n]) => n.getAttribute('id')), ['bgal', 'conv-pages']);
  h.mo.targets.forEach(([, o]) => {
    assert.equal(o.attributes, true); assert.equal(o.childList, undefined);
    assert.deepEqual([...o.attributeFilter], ['data-active', 'data-cv-off', 'hidden', 'data-max', 'data-has-panel-max']);
  });
  assert.deepEqual({ ...h.api.stats() }, { observed: 4, frozen: 2, deferred: 0, flushed: 0 });
});

test('an out-of-view pane freezes, queues the latest write per key in order, and flushes once in a write phase on intersect', () => {
  const h = harness(), calls = [];
  assert.equal(h.api.frozen(h.a.body), false);
  assert.equal(h.api.defer(h.a.body, 'k', () => calls.push('now')), false);
  h.see(h.a, false);
  assert.ok(frozenAttr(h.a));
  assert.equal(h.api.panelOf(h.a.body), h.a.pane);
  assert.equal(h.api.frozen(h.a.body), true);
  assert.equal(h.api.defer(h.a.body, 'a', () => calls.push(['a1', h.phase()])), true);
  assert.equal(h.api.defer(h.a.body, 'b', () => calls.push(['b', h.phase()])), true);
  assert.equal(h.api.defer(h.a.body, 'a', () => calls.push(['a2', h.phase()])), true);
  assert.deepEqual(calls, [], 'defer never runs fn synchronously');
  h.flush();
  assert.deepEqual(calls, [], 'a frozen pane keeps its dirty map');
  h.see(h.a, true);
  assert.ok(!frozenAttr(h.a));
  assert.deepEqual(calls, [['a2', 'write'], ['b', 'write']]);
  h.see(h.a, true); h.see(h.a, false); h.see(h.a, true);
  assert.equal(calls.length, 2, 'each key flushes once');
  assert.deepEqual({ ...h.api.stats() }, { observed: 4, frozen: 2, deferred: 3, flushed: 2 });
});

test('a throwing deferred write is isolated from the rest of the flush', () => {
  const h = harness(), calls = [];
  h.see(h.a, false);
  h.api.defer(h.a.body, 'x', () => { throw new Error('boom'); });
  h.api.defer(h.a.body, 'y', () => calls.push('y'));
  h.see(h.a, true);
  assert.deepEqual(calls, ['y']);
  assert.equal(h.errors.length, 1);
});

test('focus within, a maximized node, an open popover, or a protection lease keeps a pane awake', () => {
  const focus = harness(), input = focus.el(focus.a.body, 'input');
  focus.doc.activeElement = input;
  focus.see(focus.a, false);
  assert.ok(!frozenAttr(focus.a)); assert.equal(focus.api.defer(focus.a.body, 'k', () => {}), false);

  const max = harness();
  max.a.topic.setAttribute('data-max', '');
  max.see(max.a, false);
  assert.ok(!frozenAttr(max.a)); assert.equal(max.api.frozen(max.a.body), false);

  const pop = harness();
  pop.el(pop.a.body, 'button', { 'aria-expanded': 'true' });
  pop.see(pop.a, false);
  assert.ok(!frozenAttr(pop.a));

  const term = harness();
  term.el(term.b.body, 'div', { class: 'xterm' });
  term.see(term.b, false);
  assert.ok(!frozenAttr(term.b));
  assert.ok(term.b.pane.hasAttribute('data-wb-protected'), 'a leased away pane is marked for the stylesheet');
  term.see(term.b, true);
  assert.ok(!term.b.pane.hasAttribute('data-wb-protected'), 'an on-screen pane drops the mark');

  const edit = harness({ describe: () => ({ isTopic: true, docked: true, hasSelection: true }) });
  edit.see(edit.a, false);
  assert.ok(!frozenAttr(edit.a)); assert.ok(edit.a.pane.hasAttribute('data-wb-protected'));
});

test('docked residency alone is not a protection lease', () => {
  const h = harness({ describe: () => ({ isTopic: true, docked: true }) });
  h.see(h.a, false);
  assert.ok(frozenAttr(h.a));
  assert.ok(!h.a.pane.hasAttribute('data-wb-protected'));
});

test('focus into a frozen pane thaws it and flushes', () => {
  const h = harness(), calls = [];
  h.see(h.a, false);
  h.api.defer(h.a.body, 'k', () => calls.push(h.phase()));
  const input = h.el(h.a.body, 'input');
  h.doc.activeElement = input;
  h.event('focusin', { target: input });
  assert.equal(h.api.frozen(h.a.body), false);
  h.flush();
  assert.deepEqual(calls, ['write']);
  assert.ok(!frozenAttr(h.a));
});

test('an inactive gallery page freezes its panes and activation thaws them', () => {
  const h = harness(), calls = [];
  assert.ok(frozenAttr(h.c3)); assert.ok(!frozenAttr(h.a));
  assert.equal(h.api.defer(h.c3.body, 'k', () => calls.push(h.phase())), true);
  h.page1.removeAttribute('data-active'); h.page2.setAttribute('data-active', '');
  h.mo.fire(h.page1, h.page2); h.flush();
  assert.ok(!frozenAttr(h.c3)); assert.ok(frozenAttr(h.a)); assert.ok(frozenAttr(h.b));
  assert.deepEqual(calls, ['write']);
  h.mo.fire(h.outside);
  assert.equal(h.api.stats().frozen, 3, 'unrelated attribute records schedule nothing');
});

test('a conversation pane freezes while its page is off, except in compact layout', () => {
  const h = harness(), calls = [];
  assert.ok(frozenAttr(h.cv));
  h.api.defer(h.cv.body, 'k', () => calls.push(1));
  h.cvPanel.removeAttribute('data-cv-off'); h.mo.fire(h.cvPanel); h.flush();
  assert.ok(!frozenAttr(h.cv)); assert.deepEqual(calls, [1]);
  const compact = harness({ compact: true });
  assert.ok(!frozenAttr(compact.cv));
});

test('thaw forces a frozen pane awake now, flushes before onThaw, and holds until the next natural trigger', () => {
  const h = harness(), calls = [];
  h.api.defer(h.c3.body, 'k', () => calls.push('dirty'));
  h.api.onThaw(h.c3.body, host => calls.push(['thaw', host === h.c3.pane]));
  const off = h.api.onThaw(h.c3.body, () => calls.push('unsubscribed'));
  off();
  assert.equal(h.api.thaw(h.c3.body, 'reload'), true);
  assert.equal(h.api.frozen(h.c3.body), false, 'unfrozen before any pass');
  assert.equal(h.api.defer(h.c3.body, 'late', () => calls.push('late')), false);
  h.flush();
  assert.deepEqual(calls, ['dirty', ['thaw', true]]);
  assert.ok(!frozenAttr(h.c3), 'the hold survives the pass on an inactive page');
  h.mo.fire(h.page2); h.flush();
  assert.ok(frozenAttr(h.c3), 'the next natural trigger refreezes');
  assert.equal(h.api.thaw(h.a.body, 'reload'), false, 'thawing an awake pane reports it was not frozen');
});

test('an element outside every panel host is never frozen', () => {
  const h = harness();
  let ran = false;
  assert.equal(h.api.panelOf(h.outside), null);
  assert.equal(h.api.frozen(h.outside), false);
  assert.equal(h.api.defer(h.outside, 'k', () => { ran = true; }), false);
  assert.equal(h.api.thaw(h.outside), false);
  assert.equal(typeof h.api.onThaw(h.outside, () => {}), 'function');
  assert.equal(ran, false);
  assert.equal(h.api.stats().observed, 4);
});

test('a hidden tab freezes unprotected panes and showing it flushes them', () => {
  const h = harness(), calls = [];
  h.el(h.b.body, 'div', { class: 'xterm' });
  h.doc.hidden = true; h.event('visibilitychange');
  assert.equal(h.api.frozen(h.a.body), true);
  assert.equal(h.api.frozen(h.b.body), false, 'a live terminal keeps projecting');
  h.api.defer(h.a.body, 'k', () => calls.push(h.phase()));
  h.flush();
  assert.deepEqual(calls, []);
  h.doc.hidden = false; h.event('visibilitychange'); h.flush();
  assert.deepEqual(calls, ['write']);
  assert.equal(h.api.frozen(h.a.body), false);
});

test('a session reset drops deferred writes', () => {
  const h = harness(), calls = [];
  h.see(h.a, false);
  h.api.defer(h.a.body, 'k', () => calls.push(1));
  h.resets.forEach(fn => fn());
  h.see(h.a, true);
  assert.deepEqual(calls, []);
});

test('scroll position survives a skip/unskip cycle without structural or display writes', () => {
  const h = harness({ counting: true });
  h.log.structure.length = 0; // the fixture's own construction
  h.a.body._top = 120; h.flush(); h.mo.fire(h.page1); h.flush();
  h.see(h.a, false);
  assert.ok(frozenAttr(h.a));
  h.a.body._top = 0; // content-visibility skipping reset the scroller
  h.see(h.a, true);
  assert.deepEqual(h.log.scroll.map(w => [w.el === h.a.body, w.value, w.phase]), [[true, 120, 'write']], 'restored once in a write phase');

  h.log.scroll.length = 0;
  h.see(h.a, false); h.see(h.a, true);
  assert.deepEqual(h.log.scroll, [], 'an offset that survived is never rewritten');

  h.see(h.a, false);
  h.a.body._top = 40; // a reveal moved it while skipped
  h.see(h.a, true);
  assert.deepEqual(h.log.scroll, [], 'a non-zero offset is the user\'s or a reveal\'s, never overwritten');

  h.b.body._top = 0; h.flush(); h.see(h.b, false); h.see(h.b, true);
  assert.deepEqual(h.log.scroll, [], 'a scroller at the top needs no restore');
  assert.deepEqual(h.log.structure, [], 'the freeze never re-parents');
  assert.deepEqual(h.log.display, [], 'the freeze never toggles display');
});
