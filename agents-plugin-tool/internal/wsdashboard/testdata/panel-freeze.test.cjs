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
  const asks = read('dashboard-board-virtual.js').match(/  var VIRTUAL_ASK_SEL = .*;/);
  assert.ok(asks);
  return 'var virtualHydrating = null;' + match[0] + asks[0] + writerSource('dashboard-board-virtual.js', ['virtualHasAskItem']);
}

function harness(opts = {}) {
  const listeners = {}, boots = [], resets = [], observers = [], mutations = [], errors = [];
  const reads = [], writes = [], log = { scroll: [], structure: [], display: [], contains: 0, evaluated: [] };
  let phase = 'idle', record;
  class El {
    constructor(tag, attrs = {}) {
      this.tagName = tag.toUpperCase(); this.attrs = { ...attrs }; this.nodeType = 1; this.children = []; this._top = 0;
      const self = this;
      this.style = new Proxy({
        setProperty(k, v) { this[k] = v; },
        removeProperty(k) { delete this[k]; },
      }, { set(o, k, v) { if (k === 'display') log.display.push([self, v]); o[k] = v; return true; } });
    }
    get isConnected() { return this === doc.documentElement || !!this.parentNode?.isConnected; }
    get scrollTop() { return this._top; }
    set scrollTop(v) { log.scroll.push({ el: this, value: v, phase }); this._top = v; }
    get textContent() { return this._text || ''; }
    set textContent(value) {
      const removed = this.children.splice(0);
      for (const child of removed) child.parentNode = null;
      if (this._text) removed.push({ nodeType: 3, data: this._text });
      this._text = String(value);
      if (removed.length || this._text) record?.(this, null, this._text ? [{ nodeType: 3, data: this._text }] : [], removed);
    }
    get hidden() { return this.hasAttribute('hidden'); }
    set hidden(v) { if (v) this.setAttribute('hidden', ''); else this.removeAttribute('hidden'); }
    setAttribute(k, v) { this.attrs[k] = String(v); record?.(this, k); }
    getAttribute(k) { return this.attrs[k] ?? null; }
    hasAttribute(k) {
      if (phase === 'write' && k === 'data-wb-frozen') log.evaluated.push(this);
      return Object.hasOwn(this.attrs, k);
    }
    removeAttribute(k) { if (Object.hasOwn(this.attrs, k)) { delete this.attrs[k]; record?.(this, k); } }
    get classList() {
      const has = c => (this.attrs.class || '').split(' ').includes(c);
      return {
        contains: has,
        toggle: (c, on = !has(c)) => {
          const list = (this.attrs.class || '').split(' ').filter(x => x && x !== c);
          this.attrs.class = (on ? list.concat(c) : list).join(' ');
          return on;
        },
      };
    }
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
    contains(n) {
      log.contains++;
      for (; n; n = n.parentNode) if (n === this) return true;
      return false;
    }
    appendChild(n) { return this.insertBefore(n, null); }
    insertBefore(n, ref) {
      if (opts.counting) log.structure.push(['append', n]);
      n.parentNode?.removeChild(n);
      n.parentNode = this;
      this.children.splice(ref ? this.children.indexOf(ref) : this.children.length, 0, n);
      record?.(this, null, [n], []);
      return n;
    }
    removeChild(n) {
      if (opts.counting) log.structure.push(['remove', n]);
      assert.equal(n.parentNode, this);
      this.children.splice(this.children.indexOf(n), 1);
      n.parentNode = null;
      record?.(this, null, [], [n]);
      return n;
    }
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
    disconnect() { this.targets.length = 0; }
    // Deliver one observer batch against the final tree. A same-value set
    // (including hidden=true) still queues an attribute record.
    capture(change) {
      const batch = [];
      record = (target, attributeName, addedNodes, removedNodes) => {
        for (const [root, o] of this.targets) {
          let n = target;
          while (o.subtree && n && n !== root) n = n.parentNode;
          if (n !== root) continue;
          if (!attributeName && o.childList) batch.push({ type: 'childList', target, addedNodes, removedNodes });
          if (attributeName && o.attributes && o.attributeFilter.includes(attributeName))
            batch.push({ type: 'attributes', target, attributeName });
        }
      };
      try { change(); } finally { record = null; }
      if (batch.length) this.fn(batch);
      flush();
      return batch;
    }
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
    ctx, api, doc, El, el, io, mo, flush, topicPane, gal, conv, errors, log, a, b, c3, cv, vp, page1, page2, cvPanel, outside, resets,
    phase: () => phase,
    event: (name, e = {}) => (listeners[name] || []).forEach(fn => fn(e)),
    see(x, visible) { io.report(x.pane, visible); flush(); },
  };
}
const frozenAttr = x => x.pane.hasAttribute('data-wb-frozen');

test('one shared intersection observer and scoped mutation observer watch every gallery pane', () => {
  const h = harness();
  assert.equal(h.io && h.io.options.rootMargin, '200px 0px');
  assert.deepEqual([...h.io.nodes], [h.a.pane, h.b.pane, h.c3.pane, h.cv.pane]);
  assert.deepEqual(h.mo.targets.map(([n]) => n), [h.gal, h.vp, h.conv]);
  const [galObs, vpObs, convObs] = h.mo.targets.map(([, o]) => o);
  assert.equal(galObs.attributes, true);
  assert.ok(!galObs.childList && !galObs.subtree);
  assert.deepEqual([...galObs.attributeFilter], ['hidden']);
  [vpObs, convObs].forEach(o => {
    assert.equal(o.attributes, true); assert.equal(o.childList, true); assert.equal(o.subtree, true);
    assert.deepEqual([...o.attributeFilter], ['data-active', 'data-cv-off', 'hidden', 'data-max', 'data-has-panel-max',
      'data-open-asks', 'data-overview-live', 'data-treply-open', 'data-no', 'aria-expanded', 'aria-pressed', 'open']);
  });
  assert.deepEqual({ ...h.api.stats() }, { observed: 4, frozen: 2, deferred: 0, flushed: 0, discovers: 1, passes: 1 });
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
  assert.deepEqual({ ...h.api.stats() }, { observed: 4, frozen: 2, deferred: 3, flushed: 2, discovers: 1, passes: 6 });
});

test('removed panes release observation and deferred callbacks without a visibility change', () => {
  const h = harness(), calls = [];
  for (let i = 0; i < 8; i++) {
    h.see(h.a, false);
    assert.equal(h.api.defer(h.a.body, 'gone', () => calls.push('dirty')), true);
    h.api.onThaw(h.a.body, () => calls.push('thaw'));
    h.mo.capture(() => {
      h.page1.removeChild(h.a.pane);
      h.page2.hidden = !h.page2.hidden;
    });
    assert.equal(h.api.stats().observed, 3);
    assert.equal(h.io.nodes.has(h.a.pane), false);
    h.mo.capture(() => h.page1.appendChild(h.a.pane));
    assert.equal(h.api.stats().observed, 4);
    assert.ok(h.io.nodes.has(h.a.pane));
    assert.ok(!frozenAttr(h.a));
    assert.deepEqual(calls, [], 'reattaching the node cannot revive discarded work');
  }
});

test('moving a live pane reindexes it and keeps its pending write until its new page activates', () => {
  const h = harness(), calls = [];
  assert.ok(h.api.defer(h.c3.body, 'project', () => calls.push(h.phase())));
  h.mo.capture(() => h.cvPanel.appendChild(h.c3.pane));
  assert.ok(h.io.nodes.has(h.c3.pane));
  assert.ok(frozenAttr(h.c3));
  const before = h.api.stats().passes;
  h.mo.capture(() => h.page2.setAttribute('data-active', ''));
  assert.equal(h.api.stats().passes, before, 'empty source page no longer owns the pane');
  assert.deepEqual(calls, []);
  h.mo.capture(() => h.cvPanel.removeAttribute('data-cv-off'));
  assert.deepEqual(calls, ['write']);
  assert.ok(!frozenAttr(h.c3));
});

test('a deferred write follows live content to a different host across the source sweep', () => {
  const h = harness(), calls = [];
  h.see(h.a, false);
  assert.ok(h.api.defer(h.a.body, 'band', () => calls.push([h.phase(), h.a.topic.parentNode])));
  let dest;
  h.mo.capture(() => {
    dest = h.el(h.page2, 'div', { class: 'gal-pane' });
    dest.appendChild(h.a.topic);
    h.page1.removeChild(h.a.pane);
  });
  assert.ok(!h.io.nodes.has(h.a.pane) && h.io.nodes.has(dest));
  assert.ok(dest.hasAttribute('data-wb-frozen'));
  assert.deepEqual(calls, []);
  h.mo.capture(() => h.page2.setAttribute('data-active', ''));
  assert.deepEqual(calls, [['write', dest]]);
});

test('a live terminal thaws the off-screen card and fits once without an intersection', () => {
  const h = harness(), calls = [];
  h.see(h.b, false);
  for (const i of [1, 2]) assert.ok(h.api.defer(h.b.body, 'term-fit', () => calls.push([i, h.phase()])));
  let term;
  h.mo.capture(() => { term = h.el(h.b.body, 'div', { class: 'tm-host' }); });
  assert.ok(!frozenAttr(h.b) && h.b.pane.hasAttribute('data-wb-protected'));
  assert.deepEqual(calls, [[2, 'write']]);
  h.mo.capture(() => h.el(term, 'div', { class: 'xterm' }));
  h.mo.capture(() => h.b.body.removeChild(term));
  assert.ok(frozenAttr(h.b) && !h.b.pane.hasAttribute('data-wb-protected'));
  assert.deepEqual(calls, [[2, 'write']]);
});

test('grafting and removing the last open ask changes protection on an off-screen docked topic', () => {
  const h = harness();
  h.see(h.a, false);
  let asks;
  h.mo.capture(() => { asks = h.el(h.a.body, 'div', { class: 'wb-asks' }); });
  assert.ok(!h.api.frozen(h.a.body) && h.a.pane.hasAttribute('data-wb-protected'));
  h.mo.capture(() => h.a.body.removeChild(asks));
  assert.ok(frozenAttr(h.a) && !h.a.pane.hasAttribute('data-wb-protected'));
  h.mo.capture(() => h.a.topic.setAttribute('data-open-asks', 'true'));
  assert.ok(!frozenAttr(h.a));
  h.mo.capture(() => h.a.topic.removeAttribute('data-open-asks'));
  assert.ok(h.api.frozen(h.a.body));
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

  const fold = harness();
  fold.el(fold.a.topic, 'button', { class: 'topic-state wb-topic-fold', 'aria-expanded': 'true' });
  fold.el(fold.b.card, 'button', { class: 'bc-fold', 'aria-expanded': 'true' });
  fold.see(fold.a, false);
  fold.see(fold.b, false);
  assert.ok(frozenAttr(fold.a), 'unfolded topic fold toggle does not block freeze');
  assert.ok(frozenAttr(fold.b), 'unfolded card fold toggle does not block freeze');

  const pop = harness();
  pop.el(pop.a.body, 'button', { 'aria-haspopup': 'menu', 'aria-expanded': 'true' });
  pop.see(pop.a, false);
  assert.ok(!frozenAttr(pop.a), 'open menu/popover trigger keeps pane awake');

  const treply = harness();
  treply.el(treply.a.topic, 'div', { class: 'wb-treply', 'data-treply-open': '1' });
  treply.see(treply.a, false);
  assert.ok(!frozenAttr(treply.a), 'open inline reply keeps pane awake');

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

test('selectionchange outside tracked hosts triggers zero discover sweeps or writePasses, and attributes skip discover', () => {
  const h = harness();
  h.el(h.b.body, 'div', { class: 'xterm' });
  h.see(h.b, false);
  assert.ok(!frozenAttr(h.b));
  assert.ok(h.b.pane.hasAttribute('data-wb-protected'));

  let selState = { isCollapsed: true, anchorNode: h.outside, focusNode: h.outside };
  h.ctx.getSelection = () => selState;
  const before = h.api.stats();
  for (let i = 0; i < 10; i++) {
    h.event('selectionchange');
    h.event('compositionend', { target: h.outside });
  }
  h.flush();
  assert.equal(h.api.stats().discovers, before.discovers, 'non-host selectionchange causes 0 discover sweeps');
  assert.equal(h.api.stats().passes, before.passes, 'non-host selectionchange causes 0 writePasses');

  // Attribute mutation re-evaluates affected hosts without running discover().
  h.page1.removeAttribute('data-active');
  h.mo.fire(h.page1);
  h.flush();
  assert.equal(h.api.stats().discovers, before.discovers, 'attribute pass skips discover()');
  assert.equal(h.api.stats().passes, before.passes + 1);

  // A selection inside a tracked host that moves out triggers one re-evaluation, then 0 after.
  selState = { isCollapsed: false, anchorNode: h.a.body, focusNode: h.a.body };
  h.event('selectionchange');
  h.flush();
  const mid = h.api.stats();
  assert.equal(mid.discovers, before.discovers);
  assert.equal(mid.passes, before.passes + 2);
  selState = { isCollapsed: true, anchorNode: h.outside, focusNode: h.outside };
  h.event('selectionchange');
  h.flush();
  const afterLeave = h.api.stats();
  assert.equal(afterLeave.passes, mid.passes + 1, 'leaving a tracked host evaluates once');
  for (let i = 0; i < 5; i++) h.event('selectionchange');
  h.flush();
  assert.equal(h.api.stats().passes, afterLeave.passes, 'subsequent non-host selectionchange causes 0 passes');
});

test('thaw refrozen by natural trigger in the same writePass does not flush or fire onThaw while frozen', () => {
  const h = harness(), calls = [];
  h.api.defer(h.c3.body, 'k', () => calls.push('dirty'));
  h.api.onThaw(h.c3.body, () => calls.push('thaw'));
  assert.equal(h.api.thaw(h.c3.body, 'reload'), true);
  // Natural trigger advances epoch before writePass runs.
  h.mo.fire(h.page2);
  h.flush();
  assert.ok(frozenAttr(h.c3), 'pane refreezes in the pass');
  assert.deepEqual(calls, [], 'neither dirty write nor onThaw runs while frozen');
  assert.equal(h.api.stats().flushed, 0);
  h.page2.setAttribute('data-active', '');
  h.mo.fire(h.page2);
  h.flush();
  assert.deepEqual(calls, ['dirty', 'thaw'], 'deferred write survives and flushes on real thaw');
});

test('hidden tab re-evaluates protection changes instead of serving a stale rec.dark memo', () => {
  const h = harness();
  h.doc.hidden = true;
  h.event('visibilitychange');
  assert.equal(h.api.frozen(h.b.body), true);
  // Protection appears while the tab stays hidden.
  const term = h.el(h.b.body, 'div', { class: 'xterm' });
  assert.equal(h.api.frozen(h.b.body), false, 'new protection unfreezes while tab stays hidden');
  // Protection disappears while the tab stays hidden.
  h.b.body.removeChild(term);
  assert.equal(h.api.frozen(h.b.body), true, 'removed protection refreezes while tab stays hidden');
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

// --- panel-body writers (decision 3995) --------------------------------------
// Each writer runs from its own asset against the real controller: while its
// pane is frozen it writes nothing and marks the pane dirty, and the thaw
// writes once per key from the state current then.
function writerSource(file, names) {
  const src = read(file);
  return names.map(name => {
    const m = src.match(new RegExp('\\n  function\\*? ?' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
    assert.ok(m, file + ': ' + name);
    return m[0];
  }).join('');
}
function writerHarness() {
  const h = harness();
  h.ctx.doc = h.doc;
  h.ctx.q = (sel, root) => root.querySelectorAll(sel);
  return h;
}

test('settling 101 conversation tabs and the gallery only invalidates changed pages', () => {
  const h = writerHarness(), c = h.ctx, noop = () => {};
  const cvViews = { x: { pageEls: { x: h.cvPanel } } };
  const tabs = [];
  h.mo.capture(() => {
    for (let i = 0; i < 100; i++) {
      const id = 'tab' + i;
      const page = h.el(h.conv, 'div', { class: 'conv-page-panel', 'data-cv-tab': id });
      cvViews[id] = { pageEls: { [id]: page } };
      tabs.push(h.topicPane(page, id));
    }
  });
  assert.equal(h.api.stats().observed, 104);
  const railEl = h.el(h.gal, 'div', { class: 'gal-rail' });
  const mk = (tag, cls) => new h.El(tag, { class: cls });
  // Paint real rail capsules as well as the pages. Rail childList churn
  // must not cause panel work, even when the observer receives it.
  h.doc.createElementNS = (_, tag) => mk(tag);
  Object.assign(c, {
    G: { CV_MAIN: 'main', PLUS: '+', SYS: [], leaves: root => [root], sysAt: noop, globalAt: () => -1 },
    cv: { active: 'x' }, cvViews, cvRoot: h.doc.body, cvShell: h.el(h.doc.body, 'div'),
    cvPlus: h.el(h.conv, 'div', { class: 'conv-page-panel gal-plus', 'data-cv-off': '' }),
    cvPaintStrip: noop, galEl: h.gal, lay: { rail: true }, gal: { pages: [{ id: '0', root: 't:a' }, { id: '1', root: 't:c' }] },
    pageEls: { 0: h.page1, 1: h.page2 }, plusEl: h.el(h.vp, 'div', { class: 'gal-plus' }),
    globalCount: () => 0, curPos: () => 0, collectUnheldAsks: () => ({}), pageHasUnheldAsks: noop,
    mk, dotEls: {}, dotWrapEls: {}, railEl, dotsEl: h.el(railEl, 'div'), sepEl: null, sysGroupEl: null,
    globalGroupEl: mk('div'), sepSysEl: mk('span'), wsT: k => k, topics: {},
    applyUnheldDotState: noop, paintGlobalRail: noop, launchUI: null, slideGlobalPages: noop,
    dotKey: noop, boardRailNav: null, away: noop, homeWheel: noop, viewFlush: noop,
  });
  vm.runInContext(writerSource('cards-convo.js', ['cvPaint']) +
    writerSource('cards-gallery.js', ['paintGallery', 'slide', 'pageCapsule', 'pageIcon', 'refName']), c);
  function settle() {
    h.log.contains = 0;
    h.log.evaluated.length = 0;
    const records = h.mo.capture(() => { c.cvPaint(); c.paintGallery(); });
    return records.map(r => (r.type === 'attributes' ? r.attributeName : r.type));
  }
  function unchanged() {
    const before = h.api.stats();
    assert.deepEqual(settle(), [], 'no observed visibility or protection mutations');
    assert.equal(h.log.contains, 0);
    assert.deepEqual(h.api.stats(), before);
    assert.deepEqual(h.log.evaluated, []);
  }
  assert.deepEqual(settle(), Array(101).fill('data-cv-off'));
  assert.ok(h.log.contains <= 202, 'no page-by-host containment sweep');
  assert.ok(tabs.every(frozenAttr) && !frozenAttr(h.cv));
  unchanged();
  c.cv.active = 'tab73';
  assert.deepEqual(settle(), ['data-cv-off', 'data-cv-off']);
  assert.ok(h.log.contains <= 4);
  assert.deepEqual(new Set(h.log.evaluated), new Set([h.cv.pane, tabs[73].pane]));
  assert.ok(frozenAttr(h.cv) && !frozenAttr(tabs[73]));
  c.curPos = () => 1;
  assert.deepEqual(settle(), ['data-active', 'data-active']);
  assert.ok(frozenAttr(h.a) && !frozenAttr(h.c3));
  unchanged();
  c.lay.rail = false;
  assert.deepEqual(settle(), ['hidden']);
  assert.ok(frozenAttr(h.c3));
  unchanged();
});

test('wbupdate chip patches into a frozen pane coalesce per item and flush the latest state once', () => {
  const h = writerHarness(), store = {}, writes = [], metaTargets = [];
  Object.assign(h.ctx, {
    region: name => h.doc.getElementById('r-' + name), wbUpdateQueryBoard: () => null,
    wbUpdateNormID: id => String(id || ''), wbUpdateItemID: chip => chip.getAttribute('data-wb-item-id'),
    wbUpdateChipMeta: chip => { metaTargets.push(chip); return null; },
    readBoardQuestionState: id => (store[id] ? { v: store[id] } : null),
    hydrateWbUpdateChip: (chip, id, state) => { writes.push([chip, state && state.v, h.phase()]); return !!state; },
  });
  vm.runInContext(writerSource('dashboard-wbupdate-cards.js', ['wbUpdateHeld', 'wbUpdateGroupHeld', 'hydrateWbUpdateGroup', 'hydrateWbUpdateItems', 'wbUpdateSyncSteps', 'syncWbUpdateItems']), h.ctx);
  const chipIn = parent => h.el(h.el(parent, 'div', { class: 'wbupdate-items' }), 'span', { class: 'wbupdate-item-id', 'data-wb-item-id': '7' });
  const entries = h.el(h.el(h.doc.body, 'div', { id: 'r-entries' }), 'div', { class: 'centries' });
  vm.runInContext(read('dashboard-conversation.js').match(/  function entriesBox\(\).*$/m)[0], h.ctx);
  // Synthetic panel inside the entries scope exercises per-ID deferral.
  // Production entriesBox() does not reach panels under #bgal.
  const synthetic = h.topicPane(entries, 'synthetic');
  const reachable = chipIn(synthetic.body), loose = chipIn(entries), outside = chipIn(h.a.body);
  assert.equal(h.ctx.entriesBox(), entries);
  assert.deepEqual(h.ctx.entriesBox().querySelectorAll('.wbupdate-item-id'), [reachable, loose]);
  assert.ok(h.gal.contains(outside) && !entries.contains(outside));
  assert.equal(h.api.panelOf(reachable), synthetic.pane);
  const on = chip => writes.filter(w => w[0] === chip).map(w => w[1]);

  h.see(synthetic, false);
  const before = h.api.stats().deferred;
  for (let i = 1; i <= 5; i++) { store['7'] = i; h.ctx.syncWbUpdateItems(['7']); }
  assert.deepEqual(on(reachable), [], 'no chip write into a frozen pane');
  assert.deepEqual(on(loose), [1, 2, 3, 4, 5], 'a chip outside every panel writes now');
  assert.ok(metaTargets.length > 0 && metaTargets.every(t => t === loose), 'wbUpdateChipMeta reads the hydrated target, not a skipped frozen targets[0]');
  assert.equal(h.api.stats().deferred - before, 5, 'each held patch marks the pane dirty');
  h.see(synthetic, true);
  assert.deepEqual(writes.filter(w => w[0] === reachable), [[reachable, 5, 'write']], 'one write per item, the latest state, in a write phase');

  assert.deepEqual(on(outside), [], 'per-ID refresh stays inside entries even on thaw');
  writes.length = 0;
  h.ctx.syncWbUpdateItems();
  for (const _ of h.ctx.wbUpdateSyncSteps()) { /* default entries scope */ }
  assert.deepEqual(on(loose), [5, 5]);
  assert.deepEqual(on(outside), [], 'default full passes stay inside entries');

  const docked = chipIn(h.b.body);
  writes.length = 0;
  h.see(h.b, false);
  for (let i = 6; i <= 8; i++) { store['7'] = i; h.ctx.hydrateWbUpdateItems(h.b.pane); }
  assert.deepEqual(on(docked), [], 'a full pass skips a frozen pane');
  assert.deepEqual(on(loose), []);
  h.see(h.b, true);
  assert.deepEqual(on(docked), [8], 'the pane hydrates once on thaw');
  assert.ok(docked.parentNode.classList.contains('wbupdate-hydrated'));
  assert.deepEqual(on(outside), [], 'scoped hydration leaves sibling panes untouched');

  writes.length = 0;
  h.see(h.b, false);
  store['7'] = 9;
  for (const _ of h.ctx.wbUpdateSyncSteps(h.b.pane)) { /* the stub settlement cursor */ }
  assert.deepEqual(on(docked), [], 'the settlement steps skip a frozen pane');
  assert.deepEqual(on(loose), []);
  h.see(h.b, true);
  assert.deepEqual(on(docked), [9]);
  assert.deepEqual(on(outside), [], 'explicit group scope leaves sibling panes untouched');
});

test('topicBand projection and cvRO measurements wait for a frozen docked pane while band state follows every report', () => {
  const h = writerHarness(), calls = [], ros = [], rafs = [];
  class RO {
    constructor(fn) { this.fn = fn; this.nodes = new Set(); this.log = []; ros.push(this); }
    observe(n) { this.log.push(['observe', n]); this.nodes.add(n); }
    unobserve(n) { this.log.push(['unobserve', n]); this.nodes.delete(n); }
    report(n, height) { this.fn([{ target: n, contentRect: { height } }]); }
  }
  Object.assign(h.ctx, {
    ResizeObserver: RO, requestAnimationFrame: fn => rafs.push(fn),
    root: h.doc.documentElement, topicNear: {}, WsCards: { isDocked: () => true },
    frameCapBand: (t, near) => calls.push(['cap', near]),
    wakeFrames: () => calls.push(['wake', h.phase()]), mountFramesPaced: () => calls.push(['mount', h.phase()]),
    unmountFrames: () => calls.push(['unmount']),
    shHidden: false, inBoard: () => false, region: () => null, topicSettling: () => false, topicRO: null,
  });
  const cv = read('dashboard-frames.js').match(/\n  var cvPending = [\s\S]*?\n  \}\) : null;\n/);
  assert.ok(cv, 'cvRO block');
  vm.runInContext(cv[0] + writerSource('dashboard-frames.js', ['cvWatch', 'cvHeld', 'cvRewatch', 'topicBand', 'topicProject', 'topicResized']), h.ctx);
  const t = h.a.topic, part = h.a.body, ro = ros[0];
  const band = (visible, near = true) => h.ctx.topicBand(t, { rect: { width: 1, height: 1 }, visible }, near);
  const projected = () => calls.filter(c => c[0] !== 'cap');

  h.see(h.a, false);
  band(true); band(false); band(true);
  assert.deepEqual(projected(), [], 'no frame projection into a frozen pane');
  assert.deepEqual(calls.map(c => c[1]), [true, false, true], 'frame-cap bands follow every report');
  assert.equal(t.wbNear, true); assert.equal(h.ctx.topicNear.a, true);
  h.see(h.a, true);
  assert.deepEqual(projected(), [['wake', 'write'], ['mount', 'write']], 'the thaw projects once for the current band state');

  calls.length = 0;
  h.see(h.a, false); band(true); band(false); h.see(h.a, true);
  assert.deepEqual(projected(), [], 'a topic gone far before the thaw projects nothing');
  band(true);
  assert.deepEqual(projected(), [['wake', 'idle'], ['mount', 'idle']], 'an awake pane projects now');
  band(false, false);
  assert.ok(!calls.some(c => c[0] === 'unmount'), 'a docked topic keeps its frames');

  h.ctx.cvWatch(t);
  assert.ok(ro.nodes.has(part) && !ro.nodes.has(t.children[0]), 'the parts, not the head, are watched');
  h.see(h.a, false);
  ro.log.length = 0;
  ro.report(part, 480); ro.report(part, 480); ro.report(part, 500);
  assert.deepEqual(ro.log, [], 'a frozen part\'s sizes are ignored');
  assert.ok(ro.nodes.has(part)); assert.equal(rafs.length, 0); assert.ok(!part.hasAttribute('data-wbcv'));
  h.see(h.a, true);
  assert.deepEqual(ro.log.filter(([, n]) => n === part).map(([k]) => k), ['unobserve', 'observe'], 'the thaw watches the parts afresh once');
  ro.report(part, 300);
  assert.equal(rafs.length, 1);
  rafs.shift()();
  assert.ok(part.hasAttribute('data-wbcv'), 'an awake part takes its measured size');

  h.see(h.a, false);
  t.wbSize = 400;
  h.ctx.topicResized([{ target: t, contentRect: { height: 480 } }]);
  assert.equal(t.wbSize, 400, 'a frozen topic keeps its last real size');
  h.see(h.a, true);
  h.ctx.topicResized([{ target: t, contentRect: { height: 420 } }]);
  assert.equal(t.wbSize, 420);
});

test('wpSync into a frozen .gal-sys-wppage host runs once on thaw over the rows as they stand then', () => {
  const h = writerHarness(), texts = [];
  let count = '';
  const panel = { tagName: 'DETAILS', open: true, querySelector: () => ({ textContent: count }) };
  const mkRoot = parent => {
    const r = h.el(parent, 'div', { id: 'wproot' }), c = h.el(r, 'span', { 'data-wp-count': 'todo' });
    Object.defineProperty(c, 'textContent', { set: v => texts.push([r, v, h.phase()]) });
    return r;
  };
  Object.assign(h.ctx, { wpPanel: id => (id === 'todo' ? panel : null), $: () => null });
  h.doc.querySelector = () => null;
  vm.runInContext(writerSource('dashboard-workpanel.js', ['wpSync']), h.ctx);
  const wpPage = h.el(h.vp, 'div', { class: 'gal-page gal-sys-page gal-sys-wppage', 'data-page': 'workpanel' });
  const wpDock = h.el(wpPage, 'div', { id: 'wpdock', class: 'wp-dock' });
  const loose = mkRoot(h.outside), docked = mkRoot(wpDock);
  const on = r => texts.filter(x => x[0] === r).map(x => x[1]);

  assert.equal(h.api.panelOf(docked), wpPage, '.gal-sys-wppage is the panel host');
  h.flush();
  assert.ok(wpPage.hasAttribute('data-wb-frozen'), 'inactive .gal-sys-wppage freezes without card/body');

  h.ctx.wproot = loose; count = '1/3'; h.ctx.wpSync();
  assert.deepEqual(on(loose), ['1/3']);
  h.ctx.wproot = docked;
  count = '1/3'; h.ctx.wpSync(); count = '2/3'; h.ctx.wpSync();
  assert.deepEqual(on(docked), [], 'no write into frozen .gal-sys-wppage');
  count = '3/3';
  h.page1.removeAttribute('data-active'); wpPage.setAttribute('data-active', '');
  h.mo.fire(h.page1, wpPage); h.flush();
  assert.ok(!wpPage.hasAttribute('data-wb-frozen'));
  assert.deepEqual(texts.filter(x => x[0] === docked).map(x => x.slice(1)), [['3/3', 'write']], 'one sync, reading the rows at thaw');
});
