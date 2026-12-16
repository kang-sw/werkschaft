const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource: source } = require('./asset-source.cjs');
const read = name => source('wsdashboard', name);

function writerSource(file, names) {
  const src = read(file);
  return names.map(name => {
    const m = src.match(new RegExp('\\n  function\\*? ?' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
    assert.ok(m, file + ': ' + name);
    return m[0];
  }).join('');
}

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

function realVirtualAndFrameSource() {
  const virtualSrc = read('dashboard-board-virtual.js');
  const vpEsc = virtualSrc.match(/  function vpEsc\([^)]*\) \{[^\n]*\}/);
  assert.ok(vpEsc, 'vpEsc');
  const anchorId = read('dashboard-board-anchor.js').match(/\nfunction anchorId\([\s\S]*?\n\}\n/);
  assert.ok(anchorId, 'anchorId');
  const revealMs = read('dashboard-board-staging.js').match(/  var frameRevealMs = .*;/);
  assert.ok(revealMs, 'frameRevealMs');
  return [
    // virtualSelectionLive starts unknown, as after a session reset, so the
    // real virtualLiveSelection reads the live Selection.
    'var virtualStats = { describes: 0 }, virtualComposing = null, virtualSelectionLive = null, virtualTargets = new Map();',
    vpEsc[0],
    writerSource('dashboard-board.js', ['topicKey']),
    anchorId[0],
    writerSource('dashboard-board-virtual.js', [
      'virtualLiveSelection',
      'virtualHasSelection',
      'virtualDocked',
      'virtualOverview',
      'virtualHasActiveEdit',
      'virtualHasHeldFrame',
      'virtualDescribeFlags',
    ]),
    revealMs[0],
    writerSource('dashboard-board-staging.js', ['frameNext', 'frameShow', 'frameReveal']),
  ].join('\n');
}

function harness(opts = {}) {
  const listeners = {}, boots = [], resets = [], observers = [], mutations = [], errors = [];
  const reads = [], writes = [], timers = [], rafs = [];
  const log = { scroll: [], structure: [], display: [], contains: 0, evaluated: [] };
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
    addEventListener(n, fn) { (this._listeners ||= {})[n] = [...(this._listeners?.[n] || []), fn]; }
    get classList() {
      const listOf = () => (this.attrs.class || '').split(/\s+/).filter(Boolean);
      const has = c => listOf().includes(c);
      return {
        contains: has,
        add: (...cs) => {
          const list = listOf();
          for (const c of cs) if (c && !list.includes(c)) list.push(c);
          this.attrs.class = list.join(' ');
        },
        remove: (...cs) => {
          const drop = new Set(cs);
          this.attrs.class = listOf().filter(x => !drop.has(x)).join(' ');
        },
        toggle: (c, on = !has(c)) => {
          const list = listOf().filter(x => x !== c);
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
    console: { error: e => errors.push(e) }, document: doc, doc, IntersectionObserver: IO, MutationObserver: MO,
    wsReadPhase: (fn, job) => { reads.push([fn, job]); }, wsWritePhase: (fn, job) => { writes.push([fn, job]); },
    onSessionBoot: fn => boots.push(fn), onSessionReset: fn => resets.push(fn),
    setTimeout(fn, ms) { timers.push({ fn, ms }); return timers.length; },
    clearTimeout(id) { if (timers[id - 1]) timers[id - 1] = null; },
    requestAnimationFrame: fn => { rafs.push(fn); return rafs.length; },
    postDoc: () => {},
    WsCards: opts.WsCards || { isDocked: n => !!(n.closest && n.closest('.gal-pane')) },
  };
  if (!opts.realVirtual || opts.describe) {
    ctx.virtualDescribeFlags = opts.describe || (() => ({ isTopic: true, docked: true }));
  }
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(
    exemptSource() + (opts.realVirtual ? '\n' + realVirtualAndFrameSource() : '') + '\n' + read('dashboard-panel-freeze.js'),
    ctx
  );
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
    ctx, api, doc, El, el, io, mo, flush, topicPane, gal, conv, errors, log, a, b, c3, cv, vp, page1, page2, cvPanel, outside, resets, boots, timers, rafs,
    phase: () => phase,
    event: (name, e = {}) => (listeners[name] || []).forEach(fn => fn(e)),
    see(x, visible) { io.report(x.pane, visible); flush(); },
  };
}

function writerHarness(opts = {}) {
  const h = harness(opts);
  h.ctx.doc = h.doc;
  h.ctx.q = (sel, root) => root.querySelectorAll(sel);
  return h;
}

const frozenAttr = x => x.pane.hasAttribute('data-wb-frozen');
const protectedAttr = x => x.pane.hasAttribute('data-wb-protected');

module.exports = { read, writerSource, harness, writerHarness, frozenAttr, protectedAttr };
