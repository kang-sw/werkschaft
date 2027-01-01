// Offline unit & performance cost-counting tests for Phase 2:
// - Right-side board dial (dashboard-board-dial.js)
// - Left .gal-rail hover & title-drag-hover preview popover (gal-rail-preview.js)
'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const G = require('../assets/gallery.js');
const previewSrc = readAssetSource('wsdashboard', 'gal-rail-preview.js');
const anchorSrc = [
  'dashboard-board-virtual.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const dialSrc = readAssetSource('wsdashboard', 'dashboard-board-dial.js');
const schedulerSrc = require('./scheduler-source.cjs')();

function makeFakeDom() {
  const stats = { writes: 0, reads: 0, rafs: 0, cancels: 0, flushes: 0, selects: [] };
  const rafQueue = [];
  const focusVisible = new Set();

  function simpleMatch(el, sel) {
    sel = sel.trim();
    if (!sel) return false;
    if (sel.endsWith(':focus-visible')) return focusVisible.has(el) && simpleMatch(el, sel.slice(0, -':focus-visible'.length));
    if (sel.startsWith(':scope > ')) {
      // Handled by caller or simplified for direct child checks
      return false;
    }
    const m = sel.match(/^([a-z0-9]*)((?:[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\])*)$/i);
    if (!m) return false;
    if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
    const tokens = m[2].match(/[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\]/g) || [];
    return tokens.every(tok => {
      if (tok[0] === '.') return el.cls.has(tok.slice(1));
      if (tok[0] === '#') return el.attrs.id === tok.slice(1);
      const eq = tok.indexOf('=');
      if (eq < 0) return el.hasAttribute(tok.slice(1, -1));
      const k = tok.slice(1, eq), v = tok.slice(eq + 2, -2);
      return el.getAttribute(k) === v;
    });
  }

  class El {
    constructor(tag, cls = []) {
      this.tagName = tag.toUpperCase();
      this.nodeType = 1;
      this.children = [];
      this.parentNode = null;
      this.attrs = {};
      this.cls = new Set(cls);
      this._hidden = false;
      this._text = '';
      this.listeners = {};
      this.props = new Map();
      this._rect = { top: 40, bottom: 54, left: 20, right: 44, width: 24, height: 14 };
      this.animations = [];
      const self = this;
      this.style = new Proxy({}, {
        get(_, k) {
          if (k === 'setProperty') return (p, v) => { stats.writes++; self.props.set(p, String(v)); };
          if (k === 'getPropertyValue') return p => self.props.get(p) || '';
          if (k === 'removeProperty') return p => { stats.writes++; self.props.delete(p); };
          return self.props.get(String(k)) || '';
        },
        set(_, k, v) {
          stats.writes++;
          self.props.set(String(k), String(v));
          return true;
        }
      });
      this.classList = {
        contains: c => self.cls.has(c),
        add: c => { stats.writes++; self.cls.add(c); },
        remove: c => { stats.writes++; self.cls.delete(c); },
        toggle: (c, on) => { stats.writes++; if (on === undefined ? !self.cls.has(c) : on) self.cls.add(c); else self.cls.delete(c); }
      };
    }
    get id() { return this.attrs.id || ''; }
    set id(v) { stats.writes++; this.attrs.id = String(v); }
    get className() { return Array.from(this.cls).join(' '); }
    set className(v) { stats.writes++; this.cls = new Set(String(v).split(/\s+/).filter(Boolean)); }
    get hidden() { return this._hidden; }
    set hidden(v) { stats.writes++; this._hidden = !!v; }
    get textContent() { return this._text; }
    set textContent(v) {
      stats.writes++;
      this._text = String(v);
      if (this._text === '') {
        this.children.forEach(ch => { ch.parentNode = null; });
        this.children = [];
      }
    }
    get firstChild() { return this.children[0] || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i >= 0 ? this.parentNode.children[i + 1] || null : null;
    }
    get isConnected() {
      let n = this;
      while (n.parentNode) n = n.parentNode;
      return n === root;
    }
    hasAttribute(k) { return k in this.attrs; }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    setAttribute(k, v) { stats.writes++; this.attrs[k] = String(v); }
    removeAttribute(k) { stats.writes++; delete this.attrs[k]; }
    appendChild(n) {
      stats.writes++;
      if (n.parentNode) n.parentNode.removeChild(n);
      n.parentNode = this;
      this.children.push(n);
      return n;
    }
    insertBefore(n, ref) {
      stats.writes++;
      if (n.parentNode) n.parentNode.removeChild(n);
      n.parentNode = this;
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i < 0) this.children.push(n); else this.children.splice(i, 0, n);
      return n;
    }
    removeChild(n) {
      stats.writes++;
      const i = this.children.indexOf(n);
      if (i >= 0) this.children.splice(i, 1);
      n.parentNode = null;
      return n;
    }
    contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
    closest(sel) { for (let n = this; n; n = n.parentNode) if (simpleMatch(n, sel)) return n; return null; }
    querySelector(sel) {
      if (sel.includes(',')) {
        for (const part of sel.split(',')) {
          const hit = this.querySelector(part.trim());
          if (hit) return hit;
        }
        return null;
      }
      if (sel.startsWith(':scope > ')) {
        const rest = sel.slice(':scope > '.length);
        const parts = rest.split(' > ');
        let cur = [this];
        for (let i = 0; i < parts.length; i++) {
          const p = parts[i].trim();
          const spaceIdx = p.indexOf(' ');
          const direct = spaceIdx >= 0 ? p.slice(0, spaceIdx) : p;
          const desc = spaceIdx >= 0 ? p.slice(spaceIdx + 1).trim() : '';
          const next = [];
          for (const node of cur) {
            for (const ch of node.children) {
              if (!simpleMatch(ch, direct)) continue;
              if (desc) {
                const sub = ch.querySelector(desc);
                if (sub) next.push(sub);
              } else {
                next.push(ch);
              }
            }
          }
          cur = next;
        }
        return cur[0] || null;
      }
      if (sel.includes(' ')) {
        const idx = sel.indexOf(' ');
        const first = sel.slice(0, idx).trim();
        const rest = sel.slice(idx + 1).trim();
        const stack = [...this.children];
        while (stack.length) {
          const ch = stack.shift();
          if (simpleMatch(ch, first)) {
            const hit = ch.querySelector(rest);
            if (hit) return hit;
          }
          stack.push(...ch.children);
        }
        return null;
      }
      for (const ch of this.children) {
        if (simpleMatch(ch, sel)) return ch;
        const hit = ch.querySelector(sel);
        if (hit) return hit;
      }
      return null;
    }
    addEventListener(type, fn) { (this.listeners[type] || (this.listeners[type] = [])).push(fn); }
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); }
    dispatch(type, evt = {}) {
      const list = this.listeners[type] || [];
      evt.type = type;
      evt.target = evt.target || this;
      list.forEach(fn => fn(evt));
    }
    setPointerCapture() {}
    releasePointerCapture() {}
    focus() {}
    getBoundingClientRect() { stats.reads++; return Object.assign({}, this._rect); }
    animate(frames, opts) {
      const a = { frames, opts, cancelled: false, cancel() { this.cancelled = true; } };
      this.animations.push(a);
      return a;
    }
  }

  const root = new El('document');
  const html = new El('html');
  const body = new El('body');
  root.appendChild(html);
  html.appendChild(body);

  const doc = {
    documentElement: html,
    body,
    listeners: {},
    createElement: tag => new El(tag),
    createElementNS: (_, tag) => new El(tag),
    addEventListener(t, fn) { (this.listeners[t] || (this.listeners[t] = [])).push(fn); },
    removeEventListener(t, fn) { this.listeners[t] = (this.listeners[t] || []).filter(f => f !== fn); },
    dispatch(t, e) { (this.listeners[t] || []).forEach(fn => fn(e)); }
  };

  function requestAnimationFrame(fn) {
    stats.rafs++;
    const id = rafQueue.length + 1;
    rafQueue.push({ id, fn, cancelled: false });
    return id;
  }
  function cancelAnimationFrame(id) {
    stats.cancels++;
    const item = rafQueue.find(x => x.id === id);
    if (item) item.cancelled = true;
  }
  function flushRaf() {
    const items = rafQueue.splice(0, rafQueue.length);
    items.forEach(x => { if (!x.cancelled) x.fn(); });
  }

  return { El, root, html, body, doc, stats, requestAnimationFrame, cancelAnimationFrame, flushRaf, rafQueue, focusVisible };
}

function buildDialContext(cardSpecs, opts = {}) {
  const dom = makeFakeDom();
  const grid = new dom.El('main', ['dgrid', opts.gridClass || 'live']);
  const bcol = new dom.El('div', ['bcol']);
  bcol.attrs.id = 'bcol';
  const board = new dom.El('div', ['r-board']);
  board.attrs['data-region'] = 'board';
  dom.body.appendChild(grid);
  grid.appendChild(bcol);
  bcol.appendChild(board);

  const cards = cardSpecs.map(spec => {
    const el = new dom.El(spec.card ? 'div' : 'section', spec.card ? ['bcard'] : ['topic']);
    if (spec.card) {
      el.attrs['data-card'] = spec.card;
      if (spec.kind) el.attrs['data-kind'] = spec.kind;
      const hd = new dom.El('div', ['bc-hd']);
      const title = new dom.El('span', ['bc-nm']);
      title.attrs['data-rail-name'] = '';
      title._text = spec.title || spec.card;
      hd.appendChild(title);
      if (spec.badge) {
        const badge = new dom.El('span', ['bc-kind']);
        badge._text = spec.badge;
        hd.appendChild(badge);
      }
      el.appendChild(hd);
      if (spec.pvDiff) {
        const pv = new dom.El('div', ['pv-diff']);
        el.appendChild(pv);
      }
    } else {
      el.attrs['data-topic'] = spec.topic;
      if (spec.state) el.attrs['data-state'] = spec.state;
      if (spec.openAsks !== undefined) el.attrs['data-open-asks'] = String(spec.openAsks);
      if (spec.held) el.attrs['data-board-held'] = '';
      if (spec.closed) el.cls.add('closed');
      if (spec.title) {
        const tophead = new dom.El('div', ['tophead']);
        const tbar = new dom.El('div', ['tbar']);
        const tlead = new dom.El('div', ['tlead']);
        const tname = new dom.El('span', ['tname']);
        tname._text = spec.title;
        tlead.appendChild(tname);
        tbar.appendChild(tlead);
        tophead.appendChild(tbar);
        el.appendChild(tophead);
      }
      if (spec.bodyPolicyCard) {
        const body = new dom.El('div', ['tbody']);
        const pc = new dom.El('div', ['card', 'policy']);
        pc.attrs.id = 'item-99';
        body.appendChild(pc);
        el.appendChild(body);
      }
    }
    board.appendChild(el);
    return el;
  });

  let curCard = cards[opts.active || 0] || null;
  const boardPending = opts.pending ? { 't:1': true } : {};
  const observers = [];
  class Observer {
    constructor(cb) { this.cb = cb; this.targets = []; observers.push(this); }
    observe(el, opt) { this.targets.push({ el, opt }); }
    disconnect() { this.targets = []; }
  }

  const ctx = vm.createContext({
    console,
    Math,
    Date,
    Object,
    Array,
    String,
    Number,
    parseInt,
    isNaN,
    setTimeout: fn => { fn(); return 1; },
    clearTimeout: () => {},
    requestAnimationFrame: dom.requestAnimationFrame,
    cancelAnimationFrame: dom.cancelAnimationFrame,
    doc: dom.doc,
    window: {
      innerWidth: 1200, innerHeight: 800, WsGallery: G,
      requestAnimationFrame: dom.requestAnimationFrame, cancelAnimationFrame: dom.cancelAnimationFrame,
    },
    MutationObserver: Observer,
    ResizeObserver: Observer,
    $: id => (id === 'bcol' ? bcol : null),
    region: name => (name === 'board' ? board : null),
    wsT: k => k,
    anchorSized: { bounded: opts.bounded !== false },
    anchorRailInset: () => opts.railInset || 0,
    // Snap-deck (non-free) boards: the dial follows the anchor card, not the model.
    BoardViewport: { free: () => false },
    anchorCards: () => cards.slice(),
    anchorCurrent: () => curCard,
    anchorSelect: (n, o) => {
      dom.stats.selects.push({ card: n, opt: o });
      curCard = n;
      ctx.boardDialMark(n);
      return true;
    },
    boardPending,
    boardFlushViewed: () => { dom.stats.flushes++; },
  });

  vm.runInContext(anchorSrc.slice(anchorSrc.indexOf('function anchorPick('), anchorSrc.indexOf('function anchorSettle(')), ctx);
  vm.runInContext(schedulerSrc, ctx);
  vm.runInContext(dialSrc, ctx);
  ctx.boardDialInit();
  // The nav is centred in its pane, as the grid lays it out.
  const place = (top, height) => {
    const rect = (t, h, left, width) => ({ top: t, bottom: t + h, left, right: left + width, width, height: h });
    const navH = Math.min(292, height - 16);
    bcol._rect = rect(top, height, 200, 800);
    grid.children[1]._rect = rect(top + (height - navH) / 2, navH, 972, 28);
  };
  if (grid.children[1]) place(0, 800);
  return { dom, grid, bcol, board, cards, ctx, place, observers, setCur: c => { curCard = c; } };
}

test('dial sliding window, tier, and vernier vtier math for <=18 and >18 cards', () => {
  const { ctx } = buildDialContext([{ topic: 't1' }, { topic: 't2' }]);
  const plain = v => JSON.parse(JSON.stringify(v));
  assert.deepEqual(plain(ctx.boardDialWindow(5, 2, 18)), { start: 0, end: 5, moreUp: false, moreDown: false });
  assert.deepEqual(plain(ctx.boardDialWindow(25, 0, 18)), { start: 0, end: 18, moreUp: false, moreDown: true });
  assert.deepEqual(plain(ctx.boardDialWindow(25, 12, 18)), { start: 3, end: 21, moreUp: true, moreDown: true });
  assert.deepEqual(plain(ctx.boardDialWindow(25, 24, 18)), { start: 7, end: 25, moreUp: true, moreDown: false });
  assert.equal(ctx.boardDialTier(5, 5), 0);
  assert.equal(ctx.boardDialTier(4, 5), 1);
  assert.equal(ctx.boardDialTier(7, 5), 2);
  assert.equal(ctx.boardDialTier(1, 5), 3);
  assert.equal(ctx.boardDialVtier(0), 0);
  assert.equal(ctx.boardDialVtier(0.49), 0);
  assert.equal(ctx.boardDialVtier(0.5), 1);
  assert.equal(ctx.boardDialVtier(-1.4), 1);
  assert.equal(ctx.boardDialVtier(2), 2);
  assert.equal(ctx.boardDialVtier(3), 3);
  assert.equal(ctx.boardDialVtier(4), 4);
  assert.equal(ctx.boardDialVtier(5), 5);
  assert.equal(ctx.boardDialVtier(-9), 5);
});

test('dial rotary vernier structure, card-kind SVGs, smooth scroll, and 0-write unchanged sync', () => {
  const unbounded = buildDialContext([{ topic: 'a' }, { topic: 'b' }], { bounded: false, gridClass: 'board' });
  assert.equal(unbounded.dom.html.hasAttribute('data-board-dial'), false);
  assert.equal(unbounded.grid.children.length, 1);

  const bounded = buildDialContext([
    { topic: 'a', title: 'Alpha Human Title', state: 'discussing', openAsks: true },
    { topic: 'b', openAsks: false, bodyPolicyCard: true, held: true },
    { topic: 'c', closed: true },
    { card: 'term-1', title: 'Terminal', kind: 'terminal', badge: 'TERM' },
    { card: 'file-1', title: 'README.md', kind: 'preview', badge: 'MD' },
    { card: 'diff-1', title: 'patch.go', kind: 'preview', badge: 'CODE', pvDiff: true },
    { card: 'web-1', title: 'Docs', kind: 'web', badge: 'WEB' },
    { card: 'dir-1', title: 'Workspace', kind: 'explorer', badge: 'FILES' },
    { card: 'misc-1', title: 'Scratch', kind: 'note', badge: 'NOTE' }
  ]);
  assert.equal(bounded.dom.html.hasAttribute('data-board-dial'), true);
  const dial = bounded.grid.children[1];
  assert.equal(dial.id, 'bdial');
  assert.ok(dial.querySelector('.d-board-dial-reticle'), 'fixed center reticle mounted');
  const mask = dial.querySelector('.d-board-dial-mask');
  const track = dial.querySelector('.d-board-dial-track');
  assert.ok(mask && track && track.parentNode === mask, 'masked rotary track mounted');
  const dots = track.children;
  assert.equal(dots.length, 9);
  // GPU translate3d starts at active 0 and slots sit at idx * 22px
  assert.equal(track.style.transform, 'translate3d(0, 0.00px, 0)');
  assert.equal(dots[0].style.top, '0px');
  assert.equal(dots[3].style.top, '66px');
  // Human titles from .tname (topic) and .bc-nm (bcard)
  assert.equal(dots[0].getAttribute('aria-label'), 'Alpha Human Title');
  assert.equal(dots[1].getAttribute('aria-label'), 'b');
  assert.equal(dots[3].getAttribute('aria-label'), 'Terminal');
  // Ask ring reads data-open-asks, NEVER .card.policy inside topic body
  assert.equal(dots[0].getAttribute('data-ask'), '1');
  assert.equal(dots[1].getAttribute('data-ask'), null);
  assert.equal(dots[1].hasAttribute('data-held'), false);
  assert.equal(dots[2].getAttribute('data-closed'), '1');
  assert.equal(dots[3].getAttribute('data-kind'), 'card');
  // Distinct SVG icon classification across all board card kinds
  assert.deepEqual(
    dots.map(d => d.getAttribute('data-icon')),
    ['topic', 'topic', 'closed', 'terminal', 'file', 'diff', 'web', 'explorer', 'note']
  );
  for (const d of dots) {
    assert.ok(d.querySelector('.d-board-dial-ic svg'), 'each slot renders an inline SVG icon');
    assert.ok(d.querySelector('.d-board-dial-tick'), 'each slot carries an outer vernier tick');
  }
  assert.deepEqual(
    dots.map(d => d.getAttribute('data-vtier')),
    ['0', '1', '2', '3', '4', '5', '5', '5', '5']
  );

  // Hover tooltip renders #index + human title + state/kind badge
  dial.dispatch('pointerover', { target: dots[0] });
  const tip = bounded.dom.body.children.find(ch => ch.cls.has('d-board-dial-tip'));
  assert.ok(tip && !tip.hidden);
  assert.equal(tip.querySelector('.d-board-dial-tip-idx').textContent, '#01');
  assert.equal(tip.querySelector('.d-board-dial-tip-title').textContent, 'Alpha Human Title');
  assert.equal(tip.querySelector('.d-board-dial-tip-state').getAttribute('data-state'), 'discuss');
  dial.dispatch('pointerover', { target: dots[3] });
  assert.equal(tip.querySelector('.d-board-dial-tip-idx').textContent, '#04');
  assert.equal(tip.querySelector('.d-board-dial-tip-title').textContent, 'Terminal');
  assert.equal(tip.querySelector('.d-board-dial-tip-state').textContent, 'TERM');
  dial.dispatch('pointerleave', {});
  assert.equal(tip.hidden, true);

  // Smooth fractional scroll sync updates translate3d and vtiers with zero layout reads
  bounded.dom.stats.reads = 0;
  bounded.dom.stats.rafs = 0;
  bounded.ctx.boardDialScroll(2.5);
  assert.equal(bounded.dom.stats.reads, 0, 'boardDialScroll performs 0 layout reads');
  assert.equal(bounded.dom.stats.rafs, 0, 'boardDialScroll queues 0 idle rAF');
  assert.equal(track.style.transform, 'translate3d(0, -55.00px, 0)');
  assert.equal(dots[2].getAttribute('data-vtier'), '1');
  assert.equal(dots[3].getAttribute('data-vtier'), '1');
  assert.equal(dots[0].getAttribute('data-vtier'), '3');

  // Re-sync back to active 0, then verify unchanged boardDialSync writes 0 DOM attributes and 0 idle rAF
  bounded.ctx.boardDialSync();
  bounded.dom.stats.writes = 0;
  bounded.dom.stats.rafs = 0;
  bounded.ctx.boardDialSync();
  assert.equal(bounded.dom.stats.writes, 0);
  assert.equal(bounded.dom.stats.rafs, 0);

  // O(1) boardDialMark updates only adjacent tiers/vtiers + translate3d, zero DOM rebuild
  bounded.dom.stats.writes = 0;
  bounded.ctx.boardDialMark(bounded.cards[1]);
  assert.ok(bounded.dom.stats.writes > 0 && bounded.dom.stats.writes <= 16);
  assert.equal(dots[1].getAttribute('data-tier'), '0');
  assert.equal(dots[1].getAttribute('data-vtier'), '0');
  assert.equal(dots[1].getAttribute('aria-current'), 'true');
  assert.equal(dots[0].getAttribute('data-tier'), '1');
  assert.equal(dots[0].getAttribute('data-vtier'), '1');
  assert.equal(track.style.transform, 'translate3d(0, -22.00px, 0)');
});

test('dial scroll recenters the pooled window in both directions', () => {
  const { ctx, dom, grid, cards } = buildDialContext(
    Array.from({ length: 30 }, (_, i) => ({ topic: 't' + i })), { active: 18 });
  const track = grid.children[1].querySelector('.d-board-dial-track');
  const pool = track.children.slice();
  for (const idx of [8, 24, 0, 29]) {
    dom.stats.reads = 0;
    ctx.boardDialScroll(idx);
    const dot = track.children.find(d => d.getAttribute('data-idx') === String(idx));
    assert.ok(dot, 'centered item remains in the window');
    assert.equal(dot.getAttribute('data-icon'), 'topic');
    assert.ok(dot.querySelector('.d-board-dial-ic svg path'), 'speech bubble SVG present');
    assert.equal(dot.getAttribute('data-vtier'), '0');
    assert.equal(dot.getAttribute('aria-current'), 'true');
    assert.equal(track.style.transform, 'translate3d(0, ' + (-idx * 22).toFixed(2) + 'px, 0)');
    assert.deepEqual(track.children, pool, 'window reuses all 18 buttons');
    assert.equal(dom.stats.reads, 0);
    dom.stats.writes = 0;
    ctx.boardDialScroll(idx);
    assert.equal(dom.stats.writes, 0, 'unchanged position writes no attributes');
  }
  ctx.boardDialScroll(8.25);
  assert.equal(track.style.transform, 'translate3d(0, -181.50px, 0)');
  ctx.boardDialMark(cards[9]);
  assert.equal(track.children.find(d => d.getAttribute('data-idx') === '9').getAttribute('aria-current'), 'true');
});

test('dial scrub >18 freezes window, throttles aligns to 1 rAF/frame, never flushes pending edits', () => {
  const specs = Array.from({ length: 24 }, (_, i) => ({ topic: 't' + i }));
  const { dom, grid } = buildDialContext(specs, { active: 10, pending: true });
  const dial = grid.children[1];
  const dots = dial.querySelector('.d-board-dial-track').children;
  assert.equal(dots.length, 18);
  const initialFirstIdx = dots[0].getAttribute('data-idx');

  dom.stats.rafs = 0;
  dom.stats.flushes = 0;
  dom.stats.selects.length = 0;

  dial.dispatch('pointerdown', { pointerId: 1, button: 0, clientY: 100, target: dots[9] });
  dom.doc.dispatch('pointermove', { pointerId: 1, clientY: 116, preventDefault() {} });
  dom.doc.dispatch('pointermove', { pointerId: 1, clientY: 148, preventDefault() {} });
  assert.equal(dom.stats.rafs, 1, 'at most 1 rAF queued across multiple moves in a frame');
  assert.equal(dom.stats.flushes, 0, 'no flush while scrubbing');
  assert.equal(dots[0].getAttribute('data-idx'), initialFirstIdx, 'sliding window frozen during scrub');

  dom.flushRaf();
  assert.equal(dom.stats.selects.length, 1);
  assert.equal(dom.stats.selects[0].opt.keep, true);
  assert.equal(dom.stats.selects[0].opt.alignBottom, true);
  assert.equal(dom.stats.flushes, 0);

  dom.doc.dispatch('pointerup', { pointerId: 1 });
  assert.equal(dom.stats.selects.length, 2);
  assert.equal(dom.stats.selects[1].opt.alignBottom, true);
  assert.equal(dom.stats.flushes, 0, 'pointerup does not release drafts');
  assert.equal(dom.rafQueue.length, 0, 'zero idle rAF after pointerup');
});

test('dial click, keys, step and scrub only bottom-align topic picks', () => {
  const { ctx, dom, grid, cards, place } = buildDialContext([{ topic: 'a' }, { card: 'web', kind: 'web' }, { topic: 'b' }]);
  place(-117, 300); // the scrub below ends on the middle slot
  const dial = grid.children[1], dots = dial.querySelector('.d-board-dial-track').children;
  const focused = [];
  dots.forEach((dot, i) => {
    dot.focus = opts => focused.push([i, opts.preventScroll]);
    dot._rect = { top: i * 22, height: 22 };
  });
  dial.dispatch('click', { target: dots[2] });
  dial.dispatch('click', { target: dots[1] });
  for (const key of ['Home', 'ArrowDown', 'End']) dial.dispatch('keydown', { key, preventDefault() {} });
  ctx.anchorStep(-1);
  ctx.anchorStep(-1);
  dial.dispatch('pointerdown', { pointerId: 1, clientY: 11, target: dots[0] });
  dom.doc.dispatch('pointermove', { pointerId: 1, clientY: 33 });
  dom.flushRaf();
  dom.doc.dispatch('pointerup', { pointerId: 1 });
  assert.deepEqual(dom.stats.selects.map(({ card, opt }) => [cards.indexOf(card), opt.alignBottom === true]), [
    [2, true], [1, false], [0, true], [1, false], [2, true], [1, false], [0, true], [1, false], [1, false],
  ]);
  assert.deepEqual(focused, [[0, true], [1, true], [2, true]]);
});

test('dial wheel uses WsGallery.RailWheel and calls preventDefault', () => {
  const { dom, grid } = buildDialContext([{ topic: 'a' }, { topic: 'b' }, { topic: 'c' }]);
  const dial = grid.children[1];
  let prevented = 0;
  dom.stats.selects.length = 0;
  dial.dispatch('wheel', { deltaY: 120, deltaMode: 0, preventDefault() { prevented++; } });
  assert.equal(prevented, 1);
  assert.equal(dom.stats.selects.length, 1);
  assert.equal(dom.stats.selects[0].card.getAttribute('data-topic'), 'b');
  assert.equal(dom.stats.selects[0].opt.alignBottom, true);
});

// --- title legend -----------------------------------------------------------
const topics = (n, more = {}) => Array.from({ length: n }, (_, i) => ({ topic: 't' + i, title: 'Title ' + i, ...more[i] }));

// A dial whose pane is 800px high: centre 400, 16px slots unless placed again.
function legend(n, opts = {}) {
  const w = buildDialContext(opts.specs || topics(n), opts);
  const { dom, grid } = w, dial = grid.children[1], root = dom.html;
  const track = dial.querySelector('.d-board-dial-track');
  const count = () => track.children.length;
  let center = 400, pitch = 16;
  Object.assign(w, {
    dial,
    fly: dial.querySelector('.d-board-dial-fly'),
    dots: track.children,
    rows: dial.querySelector('.d-board-dial-fly-rows').children,
    isOpen: () => dial.hasAttribute('data-open'),
    idx: list => list.map(el => Number(el.getAttribute('data-idx'))),
    current: list => list.filter(el => el.getAttribute('aria-current') === 'true').map(el => Number(el.getAttribute('data-idx'))),
    cue: name => dial.querySelector('.d-board-dial-fly-cue.' + name).textContent,
    y: slot => center + (slot - (count() - 1) / 2) * pitch,
    slots(c, p) { center = c; pitch = p; },
    enter(slot) { dial.dispatch('pointerenter', { clientY: w.y(slot) }); },
    open(slot = 0) { w.enter(slot); dom.flushRaf(); assert.ok(w.isOpen()); },
    leave() { dial.dispatch('pointerleave', {}); },
    down(slot) { dial.dispatch('pointerdown', { pointerId: 1, button: 0, clientY: w.y(slot), target: w.dots[slot] }); },
    move(y, x = 986) { dom.doc.dispatch('pointermove', { pointerId: 1, clientX: x, clientY: y }); },
    up(y, x = 986) { dom.doc.dispatch('pointerup', { pointerId: 1, clientX: x, clientY: y }); },
    picks: () => dom.stats.selects.map(s => w.cards.indexOf(s.card)),
    live: () => w.observers.filter(o => o.targets.length),
    mutate(attr, on = '') {
      if (on === null) delete root.attrs[attr]; else root.attrs[attr] = on;
      for (const o of w.live()) if (o.targets.some(t => t.el === root && t.opt.attributeFilter.includes(attr))) o.cb([]);
    },
  });
  return w;
}
// Centre of a dot and of its row, from the nav's centre, out of the written styles.
function dotCenter(w, k) {
  return parseFloat(w.dots[k].style.top) + Number(w.dial.querySelector('.d-board-dial-track').style.transform.match(/, (-?[\d.]+)px/)[1]);
}
function rowCenter(w, k) {
  return Number(w.rows[k].style.top.match(/([-\d.]+)px/)[1]) + parseFloat(w.dial.style.getPropertyValue('--dial-pitch')) / 2;
}

test('legend opens in one scheduled frame on pointerenter and replaces the tooltip', () => {
  const w = legend(6, { specs: topics(6, { 2: { closed: true } }) }), { dom, dial } = w;
  dial.dispatch('pointerover', { target: w.dots[1] });
  const tip = dom.body.children.find(ch => ch.cls.has('d-board-dial-tip'));
  assert.equal(tip.hidden, false);
  dom.stats.reads = dom.stats.rafs = 0;
  w.enter(1);
  assert.equal(tip.hidden, true, 'hidden before the legend paints');
  dial.dispatch('pointerover', { target: w.dots[2] });
  assert.equal(tip.hidden, true, 'suppressed while opening');
  assert.equal(w.isOpen(), false);
  assert.deepEqual([dom.stats.reads, dom.stats.rafs], [0, 1], 'the listener only queues');
  dom.flushRaf();
  assert.ok(w.isOpen());
  assert.equal(dom.stats.reads, 2, 'nav and pane are read once each');
  dial.dispatch('pointerover', { target: w.dots[3] });
  assert.equal(tip.hidden, true, 'suppressed while open');
  assert.equal(w.fly.getAttribute('aria-hidden'), 'true');
  assert.deepEqual(w.rows.map(r => r.firstChild.textContent), w.dots.map(d => d.getAttribute('aria-label')));
  assert.deepEqual(w.rows.map(r => r.hasAttribute('data-closed')), [false, false, true, false, false, false]);
  assert.deepEqual([w.current(w.rows), w.current(w.dots)], [[0], [0]]);
  w.leave();
  assert.equal(w.isOpen(), false, 'closed in the listener');
  assert.equal(dom.rafQueue.length, 0);
  assert.equal(w.dots[3].style.top, '66px');
  assert.equal(dial.querySelector('.d-board-dial-track').style.transform, 'translate3d(0, 0.00px, 0)');
});

test('leaving before the opening frame cancels it', () => {
  const w = legend(4);
  w.enter(0);
  w.leave();
  w.dom.stats.reads = 0;
  w.dom.flushRaf();
  assert.equal(w.isOpen(), false);
  assert.equal(w.dom.stats.reads, 0);
});

for (const [n, height, active, railInset = 0] of [[6, 800, 2], [18, 800, 17], [30, 800, 0], [30, 800, 15], [30, 800, 29], [18, 200, 4], [30, 150, 12], [30, 400, 12, 42], [30, 240, 12, 42], [30, 160, 12, 42], [30, 100, 12, 42]]) {
  test(`every dot and its row share one slot inside the pane: ${n} items, ${height}px pane, active ${active}, ${railInset}px toolbar`, () => {
    const w = legend(n, { active, railInset });
    w.place(50, height);
    w.open();
    const px = name => parseFloat(w.dial.style.getPropertyValue(name));
    const count = Math.min(18, n), pitch = px('--dial-pitch'), shift = px('--dial-shift');
    assert.deepEqual([w.dots.length, w.rows.length], [count, count]);
    assert.deepEqual(w.idx(w.rows), w.idx(w.dots));
    for (let k = 0; k < count; k++) {
      const want = (k - (count - 1) / 2) * pitch;
      assert.ok(Math.abs(dotCenter(w, k) - shift - want) < 0.05, `dot ${k}`);
      assert.ok(Math.abs(rowCenter(w, k) - want) < 0.05, `row ${k}`);
    }
    assert.ok(Math.abs(parseFloat(w.dial.style.getPropertyValue('--dial-active')) - dotCenter(w, w.idx(w.dots).indexOf(active)) + shift) < 0.05);
    const reach = count * pitch / 2 + (w.dial.hasAttribute('data-tight') ? 0 : 28);
    assert.equal(w.dial.hasAttribute('data-tight'), height === 100, 'cues go only when they cannot fit');
    assert.ok(height / 2 + shift - reach >= railInset - 0.05, 'clear of the toolbar');
    assert.ok(height / 2 + shift + reach <= height - 8 + 0.05, 'inside the pane');
    assert.ok(count * pitch / 2 + shift <= Math.min(292, height - 16) / 2 + 0.05, 'every dot stays inside the nav');
    if (height === 800) assert.deepEqual([pitch, shift], [16, 0]);
    else assert.ok(pitch < (height === 400 ? 16 : 11));
    assert.ok(parseFloat(w.dial.style.getPropertyValue('--dial-font')) * 1.1 <= pitch + 0.01, 'a text line fits its slot');
  });
}

test('the pointer highlights its own row, without reads or repeated writes', () => {
  const w = legend(10);
  w.open(3);
  const hot = list => w.idx(list.filter(el => el.hasAttribute('data-hover')));
  assert.deepEqual([hot(w.rows), hot(w.dots)], [[3], [3]]);
  w.dom.stats.reads = 0;
  w.dial.dispatch('pointermove', { clientY: w.y(7) });
  assert.deepEqual([hot(w.rows), hot(w.dots)], [[7], [7]]);
  w.dom.stats.writes = 0;
  w.dial.dispatch('pointermove', { clientY: w.y(7) + 3 });
  assert.deepEqual([w.dom.stats.writes, w.dom.stats.reads, w.dom.rafQueue.length], [0, 0, 0]);
  w.dial.dispatch('pointermove', { clientY: w.y(9) + 30 });
  assert.deepEqual(hot(w.rows), [], 'past the last slot');
});

test('Escape closes a hover-only legend until the pointer enters again', () => {
  const w = legend(5), { dom } = w;
  const event = { key: 'Escape', preventDefault() { assert.fail(); }, stopPropagation() { assert.fail(); } };
  w.open();
  dom.doc.dispatch('keydown', event);
  assert.equal(w.isOpen(), false);
  w.dial.dispatch('pointermove', { clientY: w.y(2) });
  dom.flushRaf();
  assert.equal(w.isOpen(), false);
  w.leave();
  w.enter(1);
  dom.doc.dispatch('keydown', event);
  dom.flushRaf();
  assert.equal(w.isOpen(), false, 'also while opening');
  w.leave();
  w.open();
});

test('keyboard focus opens the legend, mouse focus does not keep it open', () => {
  const w = legend(6), { dom, dial } = w;
  const focus = k => { dom.focusVisible.clear(); dom.focusVisible.add(w.dots[k]); dial.dispatch('focusin', { target: w.dots[k] }); };
  w.dots.forEach((d, k) => { d.focus = () => focus(k); });
  focus(0);
  dom.flushRaf();
  assert.ok(w.isOpen());
  dial.dispatch('keydown', { key: 'ArrowDown', preventDefault() {} });
  assert.deepEqual(w.picks(), [1]);
  assert.deepEqual(w.idx(w.rows.filter(r => r.hasAttribute('data-hover'))), [1], 'the focused dot names the row');
  dom.focusVisible.clear();
  dial.dispatch('focusout', { relatedTarget: null });
  assert.equal(w.isOpen(), false);

  w.open(4);
  dial.dispatch('focusin', { target: w.dots[4] });
  dial.dispatch('click', { target: w.dots[4] });
  assert.ok(w.isOpen());
  w.leave();
  assert.equal(w.isOpen(), false);
});

test('a scrub shares one queued frame with opening and resize', () => {
  const w = legend(24, { active: 10 }), { dom } = w;
  dom.stats.rafs = 0;
  w.enter(9);
  w.down(9);
  w.move(w.y(12));
  w.move(w.y(14));
  const resize = () => w.live().filter(o => o.targets.some(t => t.el === w.bcol)).forEach(o => o.cb([{ contentRect: { width: 1, height: Math.random() } }]));
  assert.equal(dom.rafQueue.filter(f => !f.cancelled).length, 1);
  dom.flushRaf();
  assert.ok(w.isOpen());
  assert.deepEqual(w.picks(), [w.idx(w.dots)[14]]);
  w.move(w.y(15));
  resize();
  resize();
  assert.equal(dom.rafQueue.filter(f => !f.cancelled).length, 1);
  w.up(w.y(15));
  assert.deepEqual(w.picks().slice(1), [w.idx(w.dots)[15]], 'one commit');
  assert.equal(dom.rafQueue.filter(f => !f.cancelled).length, 0);
});

for (const height of [800, 150]) test(`a pointerup before the first frame resolves on fresh open geometry, ${height}px pane`, () => {
  const w = legend(30, { active: 15 }), { dom } = w;
  w.place(20, height);
  const pitch = height === 800 ? 16 : 4.11; // 2 * (75 - 8 - 30) / 18
  w.slots(20 + height / 2, pitch);
  const first = w.idx(w.dots)[0];
  w.down(9);
  w.move(w.y(16));
  w.up(w.y(3));
  assert.deepEqual(w.picks(), [first + 3]);
  assert.equal(dom.rafQueue.filter(f => !f.cancelled).length, 0);
  assert.equal(w.isOpen(), false, 'a scrub alone does not keep it open');
});

test('pointercancel commits nothing and drops the queued frame', () => {
  const w = legend(8);
  w.down(1);
  w.move(w.y(5));
  w.dom.doc.dispatch('pointercancel', { pointerId: 1 });
  w.dom.flushRaf();
  assert.deepEqual(w.picks(), []);
  assert.equal(w.isOpen(), false);
});

test('the scrub window stays frozen and clamps to its ends; an active item outside it is not marked', () => {
  const w = legend(40, { active: 20 }), { dom, ctx } = w;
  w.open(9);
  const window = w.idx(w.dots);
  w.down(9);
  w.move(w.y(17) + 200);
  dom.flushRaf();
  assert.deepEqual(w.idx(w.dots), window);
  assert.deepEqual(w.picks(), [window[17]]);
  w.move(w.y(0) - 200);
  dom.flushRaf();
  assert.deepEqual(w.picks(), [window[17], window[0]]);
  ctx.boardDialMark(w.cards[39]);
  assert.deepEqual(w.idx(w.dots), window);
  assert.deepEqual([w.current(w.rows), w.current(w.dots)], [[], []]);
  assert.ok(w.dial.hasAttribute('data-active-out'));
  w.move(w.y(4));
  dom.flushRaf();
  assert.deepEqual([w.current(w.rows), w.current(w.dots)], [[window[4]], [window[4]]]);
  assert.equal(w.dial.hasAttribute('data-active-out'), false);
});

test('a drag released outside the dial closes the legend, one released inside holds it', () => {
  for (const inside of [true, false]) {
    const w = legend(40, { active: 20 });
    w.open(9);
    const window = w.idx(w.dots);
    w.down(9);
    w.move(w.y(15));
    w.up(w.y(15), inside ? 986 : 600);
    assert.equal(w.isOpen(), inside);
    assert.equal(w.picks().at(-1), window[15]);
    if (inside) assert.deepEqual(w.idx(w.dots), window, 'the window stays under the pointer');
    else assert.ok(w.idx(w.dots)[0] > window[0], 'recentred');
  }
});

// After a bottom-aligned pick the reading position names an earlier card.
function held(pick = 15) {
  const w = legend(40, { active: 20 });
  w.ctx.boardDialScroll(20);
  w.open(pick);
  w.window = w.idx(w.dots);
  w.picked = w.window[pick];
  w.dial.dispatch('click', { target: w.dots[pick] });
  w.ctx.boardDialScroll(w.picked - 2.3);
  w.ctx.boardDialScroll(w.picked - 1.7);
  return w;
}

test('a picked item stays active, in place, while its own scroll settles', () => {
  const w = held();
  assert.deepEqual(w.idx(w.dots), w.window);
  assert.deepEqual([w.current(w.rows), w.current(w.dots)], [[w.picked], [w.picked]]);
  w.ctx.boardDialSync();
  assert.deepEqual(w.idx(w.dots), w.window);
  assert.deepEqual(w.current(w.dots), [w.picked]);
  // A jump from elsewhere moves the highlight, and the window only if it must.
  w.setCur(w.cards[w.window[17] + 2]);
  w.ctx.boardDialScroll(w.window[17] + 1);
  assert.deepEqual(w.current(w.rows), [w.window[17] + 2]);
  assert.equal(w.idx(w.dots)[17], w.window[17] + 2);
});

for (const [name, release] of Object.entries({
  pointerleave: w => w.leave(),
  wheel: w => w.dom.doc.dispatch('wheel', { target: w.cards[3] }),
  pointerdown: w => w.dom.doc.dispatch('pointerdown', { target: w.cards[3] }),
  touchstart: w => w.dom.doc.dispatch('touchstart', { target: w.cards[3] }),
})) test(`${name} releases the hold without a layout read and follows the reading position`, () => {
  const w = held();
  w.dom.doc.dispatch('wheel', { target: w.dom.body });
  assert.deepEqual(w.idx(w.dots), w.window, 'input outside the board keeps it');
  w.dom.stats.reads = w.dom.stats.rafs = 0;
  release(w);
  assert.deepEqual([w.dom.stats.reads, w.dom.stats.rafs], [0, 0]);
  const active = Math.round(w.picked - 1.7);
  assert.deepEqual(w.current(w.dots), [active]);
  assert.equal(w.idx(w.dots)[0], active - 9, 'recentred');
});

test('keys and the dial wheel release the hold and step from the picked item', () => {
  for (const [type, event] of [['keydown', { key: 'ArrowDown' }], ['wheel', { deltaY: 120, deltaMode: 0 }]]) {
    const w = held();
    w.dial.dispatch(type, { ...event, preventDefault() {} });
    assert.equal(w.picks().at(-1), w.picked + 1);
    const at = w.picked + 1;
    w.ctx.boardDialScroll(at);
    assert.equal(w.idx(w.dots)[0], at - 9, type + ' recentres');
    w.ctx.boardDialScroll(at - 3);
    assert.deepEqual(w.current(w.dots), [at - 3], type + ' follows again');
  }
});

test('cues count the hidden neighbours and the closed topics not loaded yet', () => {
  const w = legend(40, { active: 20 }), { dom, ctx, board } = w;
  const more = new dom.El('button', ['btn', 'closed-more']);
  more.attrs['data-closed-more'] = '7';
  board.appendChild(more);
  more.click = () => assert.fail('the cue is not a control');
  const refresh = () => {
    w.live().filter(o => o.targets.some(t => t.el === board)).forEach(o => o.cb([]));
    dom.flushRaf();
    return w.cue('more');
  };
  w.open();
  assert.deepEqual([w.cue('up'), w.cue('down'), w.cue('more')], ['▲ 11', '▼ 11', '+7']);
  ctx.wsT = k => k === 'js.board.filter.closed' ? 'Closed' : k;
  assert.equal(refresh(), '+7 Closed');
  more.attrs['data-state-filtered'] = '';
  assert.equal(refresh(), '');
  delete more.attrs['data-state-filtered'];
  more._hidden = true;
  assert.equal(refresh(), '');
  more._hidden = false;
  more.attrs['data-closed-more'] = '0';
  assert.equal(refresh(), '');
  more.attrs['data-closed-more'] = '3';
  assert.equal(refresh(), '+3 Closed');
  board.removeChild(more);
  assert.equal(refresh(), '');
  ctx.boardDialScroll(0);
  assert.deepEqual([w.cue('up'), w.cue('down')], ['', '▼ 22']);
  ctx.boardDialScroll(39);
  assert.deepEqual([w.cue('up'), w.cue('down')], ['▲ 22', '']);
});

test('an unchanged open legend writes nothing; a closed one neither reads nor schedules', () => {
  const w = legend(24, { active: 12 }), { dom, ctx } = w;
  w.open(5);
  const quiet = (...keys) => keys.forEach(k => assert.equal(dom.stats[k], 0, k));
  dom.stats.writes = dom.stats.reads = dom.stats.rafs = 0;
  ctx.boardDialSync();
  ctx.boardDialScroll(12.3);
  ctx.boardDialScroll(11.8);
  quiet('writes', 'reads', 'rafs');
  const pane = w.live().find(o => o.targets.some(t => t.el === w.bcol));
  pane.cb([{ contentRect: { width: 800, height: 800 } }]);
  pane.cb([{ contentRect: { width: 800, height: 800 } }]);
  quiet('rafs');
  pane.cb([{ contentRect: { width: 800, height: 700 } }]);
  assert.equal(dom.stats.rafs, 1);
  dom.flushRaf();
  w.leave();
  assert.equal(w.live().length, 0, 'nothing is observed while closed');
  dom.stats.reads = dom.stats.rafs = 0;
  w.dial.dispatch('pointermove', { clientY: 400 });
  ctx.boardDialScroll(14.5);
  ctx.boardDialSync();
  dom.doc.dispatch('keydown', { key: 'Escape' });
  quiet('reads', 'rafs');
});

for (const attr of ['data-overview', 'data-gal-away', 'data-file-preview', 'data-board-max', 'data-compact']) test(`${attr} closes an open legend and abandons its scrub`, () => {
  const w = legend(12);
  w.open(2);
  w.down(2);
  w.move(w.y(6));
  w.mutate(attr, '1');
  assert.equal(w.isOpen(), false);
  assert.equal(w.dial.hasAttribute('data-scrub'), false);
  w.up(w.y(6));
  w.dom.flushRaf();
  assert.deepEqual(w.picks(), []);
  w.enter(2);
  w.dom.flushRaf();
  assert.equal(w.isOpen(), false, 'and it cannot open while hidden');
});

test('hiding the dial or moving it to another parent closes the legend', () => {
  const w = legend(12), { dom, ctx } = w;
  w.open(2);
  ctx.anchorSized.bounded = false;
  ctx.boardDialSync();
  assert.ok(w.dial.hidden && !w.isOpen());
  ctx.anchorSized.bounded = true;
  ctx.boardDialSync();
  dom.flushRaf();
  assert.equal(w.isOpen(), false, 'the old hover does not reopen it');
  assert.equal(w.dots[2].style.top, '44px');
  w.open(2);
  const next = new dom.El('main', ['dgrid', 'history']);
  dom.body.appendChild(next);
  next.appendChild(w.bcol);
  ctx.boardDialSync();
  assert.equal(w.dial.parentNode, next);
  assert.equal(w.isOpen(), false);
});

test('gal-rail-preview hover, drag-hover, spring WAAPI, Escape, and 0-write unchanged dragOver', () => {
  const dom = makeFakeDom();
  const ctx = vm.createContext({
    console,
    Math,
    Object,
    Array,
    String,
    Number,
    parseInt,
    isNaN,
    document: dom.doc,
    window: { innerWidth: 1200, innerHeight: 800 }
  });
  vm.runInContext(previewSrc, ctx);
  const ctrl = ctx.window.WsGalPreview.createController();

  const railEl = new dom.El('div', ['gal-rail']);
  const dotsEl = new dom.El('div', ['gal-dots']);
  railEl.appendChild(dotsEl);
  dom.body.appendChild(railEl);

  const mkDot = (pos, top) => {
    const b = new dom.El('button', ['gal-dot']);
    b.attrs['data-pos'] = String(pos);
    b._rect = { top, bottom: top + 28, left: 6, right: 36, width: 30, height: 28 };
    dotsEl.appendChild(b);
    return b;
  };
  const dotHome = mkDot(-1, 60);
  const dotPage = mkDot(0, 96);
  const dotPlus = mkDot(1, 132);

  const gal = {
    pages: [{
      id: 'p1',
      root: { axis: 'row', ratio: 0.6, a: { ref: 't:alpha' }, b: { ref: 'c:term1' } }
    }]
  };

  let overview = false;
  ctrl.attach({
    railEl,
    dotsEl,
    t: k => ({
      'js.gal.preview.home': '홈',
      'js.gal.preview.home.drag': '홈으로 언독',
      'js.gal.preview.new': '새 페이지',
      'js.gal.preview.new.drag': '새 페이지에 도킹',
      'js.gal.preview.append': '이 페이지에 분할 추가',
      'js.gal.preview.spring': '길게 대면 페이지 열기'
    }[k] || k),
    isOverview: () => overview,
    isDragging: () => false,
    getState: () => ({ gal, narrow: true, pos: -1 }),
    getLeafInfo: ref => ref === 't:alpha'
      ? { title: 'Alpha Topic', iconHref: '#i-chat', iconState: 'plain', state: 'discussing', stateCode: 'discuss', stateLabel: '논의 중', sub: 'Summary line', asks: true, asksCount: '2', kind: 'topic' }
      : { title: 'Terminal 1', iconHref: '#l-square-terminal', iconState: 'card', state: 'card', stateCode: 'card', stateLabel: 'TERM', sub: 'npm test', asks: false, kind: 'terminal' }
  });

  // Hover Home pill
  dom.stats.reads = 0;
  dotsEl.dispatch('pointerover', { target: dotHome });
  const pop = dom.body.children.find(ch => ch.cls.has('gal-pop'));
  assert.ok(pop, 'single reused .gal-pop created');
  assert.equal(pop.hidden, false);
  assert.equal(pop.getAttribute('data-mode'), 'pill');
  // Dot rect read before writes + pop rect read once after write = 2 total getBoundingClientRect calls (<= 1 forced layout)
  assert.equal(dom.stats.reads, 2);

  // Hover docked split page: NO outer header, NO ratio metadata, topic dot + state pill rendered
  dotsEl.dispatch('pointerover', { target: dotPage });
  assert.equal(pop.getAttribute('data-mode'), 'page');
  assert.equal(pop.querySelector('.gal-pop-layout') !== null, true);
  assert.equal(pop.querySelector('.gal-pop-drop').hidden, true);
  const firstCard = pop.querySelector('.gal-pop-card');
  assert.equal(firstCard.getAttribute('data-state'), 'discuss');
  assert.ok(firstCard.querySelector('.gal-pop-card-dot'));
  assert.equal(firstCard.querySelector('.gal-pop-card-state').textContent, '논의 중');

  // Escape hides WITHOUT preventDefault or stopPropagation
  let escPrevented = false, escStopped = false;
  dom.doc.dispatch('keydown', { key: 'Escape', preventDefault() { escPrevented = true; }, stopPropagation() { escStopped = true; } });
  assert.equal(pop.hidden, true);
  assert.equal(escPrevented, false);
  assert.equal(escStopped, false);

  // Drag mode: append shows drop strip; unchanged dragOver does 0 writes & 0 reads
  ctrl.dragOver(dotPage, { gal: 'append', pos: 0 });
  assert.equal(pop.hidden, false);
  const dropEl = pop.querySelector('.gal-pop-drop');
  assert.equal(dropEl.hidden, false);
  assert.equal(dropEl.textContent, '이 페이지에 분할 추가');

  dom.stats.writes = 0;
  dom.stats.reads = 0;
  ctrl.dragOver(dotPage, { gal: 'append', pos: 0 });
  assert.equal(dom.stats.writes, 0, 'unchanged dragOver must perform 0 DOM writes');
  assert.equal(dom.stats.reads, 0, 'unchanged dragOver must perform 0 layout reads');

  // Drag over own page dot (to === null): hides drop strip
  ctrl.dragOver(dotPage, null);
  assert.equal(dropEl.hidden, true);

  // Spring progress uses WAAPI transform animation
  ctrl.springStart(dotPage, 650);
  const springBar = pop.querySelector('.gal-pop-spring-bar');
  assert.equal(pop.querySelector('.gal-pop-spring').hidden, false);
  assert.equal(springBar.animations.length, 1);
  assert.deepEqual(JSON.parse(JSON.stringify(springBar.animations[0].frames)), [{ transform: 'scaleX(0)' }, { transform: 'scaleX(1)' }]);

  // Sprung suppresses re-show on same dot until hit changes
  ctrl.sprung(dotPage);
  assert.equal(pop.hidden, true);
  ctrl.dragOver(dotPage, null);
  assert.equal(pop.hidden, true, 'popover stays hidden after sprung on same dot');
  ctrl.dragOver(dotPlus, { gal: 'dock' });
  assert.equal(pop.hidden, false, 'popover resumes when hit changes');

  // Leaving dots hides popover in drag mode
  ctrl.dragOver(null, null);
  assert.equal(pop.hidden, true);
  ctrl.dragEnd();
  assert.equal(dom.stats.rafs, 0, 'zero idle rAF in gal-rail-preview');
});

test('gal-rail-preview below placement centers under a strip dot and keeps right/left callers', () => {
  const dom = makeFakeDom();
  const ctx = vm.createContext({ console, Math, Object, Array, String, Number, JSON, parseInt, isNaN, document: dom.doc, window: { innerWidth: 1200, innerHeight: 800 } });
  vm.runInContext(previewSrc, ctx);
  const P = ctx.window.WsGalPreview;
  const dot = { top: 8, bottom: 36, left: 100, right: 128, width: 28, height: 28 };
  // Default (4 args) is unchanged: right of the dot, vertically centered.
  const right = P.computePosition(dot, { width: 200, height: 60 }, 1200, 800);
  assert.equal(right.side, 'right');
  assert.equal(right.x, 138);
  const below = P.computePosition(dot, { width: 200, height: 60 }, 1200, 800, 'below');
  assert.deepEqual(JSON.parse(JSON.stringify(below)), { x: 14, y: 44, caretX: 100, side: 'below' });
  // Clamped to the viewport's left pad; the caret still points at the dot.
  const edge = P.computePosition({ top: 8, bottom: 36, left: 4, right: 32, width: 28, height: 28 }, { width: 200, height: 60 }, 1200, 800, 'below');
  assert.equal(edge.x, 8);
  assert.equal(edge.caretX, 10);
  // Never left of the strip's own left (a frame's left lies under the shell's rail).
  const inStrip = P.computePosition({ top: 8, bottom: 36, left: 300, right: 328, width: 28, height: 28 }, { width: 260, height: 60 }, 1200, 800, 'below', 288);
  assert.deepEqual([inStrip.x, inStrip.caretX], [288, 26]);
  // Never past the viewport bottom.
  assert.equal(P.computePosition({ top: 770, bottom: 798, left: 600, right: 628, width: 28, height: 28 }, { width: 200, height: 60 }, 1200, 800, 'below').y, 732);

  // A describing host renders title, sub, and split chips below its dot.
  const ctrl = P.createController();
  const strip = new dom.El('div', ['conv-strip']);
  dom.body.appendChild(strip);
  const page = new dom.El('button', ['gal-dot', 'page']);
  page._rect = dot;
  strip.appendChild(page);
  ctrl.attach({
    railEl: strip, dotsEl: strip, placement: 'below',
    describe: el => el === page ? { iconHref: '#l-globe', iconState: 'card', title: 'Docs', sub: '2-split page',
      chips: [{ iconHref: '#l-globe', iconState: 'card', title: 'Docs' }, { iconHref: '#l-square-terminal', iconState: 'card', title: 'zsh' }] } : null
  });
  strip.dispatch('pointerover', { target: page });
  const pop = dom.body.children.find(ch => ch.cls.has('gal-pop'));
  assert.ok(pop);
  assert.equal(pop.hidden, false);
  assert.equal(pop.getAttribute('data-mode'), 'strip');
  assert.equal(pop.getAttribute('data-side'), 'below');
  assert.equal(pop.querySelector('.gal-pop-strip-t').textContent, 'Docs');
  assert.equal(pop.querySelector('.gal-pop-strip-sub').textContent, '2-split page');
  assert.equal(pop.querySelector('.gal-pop-chips').children.length, 2);
  // Unchanged hover performs no writes.
  dom.stats.writes = 0;
  strip.dispatch('pointerover', { target: page });
  assert.equal(dom.stats.writes, 0);
  ctrl.hide();
  assert.equal(pop.hidden, true);
  ctrl.detach();
  assert.equal(dom.body.children.filter(ch => ch.cls.has('gal-pop')).length, 0, 'detach releases the tooltip DOM');
  strip.dispatch('pointerover', { target: page });
  assert.equal(dom.body.children.filter(ch => ch.cls.has('gal-pop')).length, 0, 'detached strip cannot recreate a tooltip');
  for (let i = 0; i < 3; i++) {
    ctrl.attach({ railEl: strip, dotsEl: strip, placement: 'below',
      describe: () => ({ title: 'Reattached Docs', sub: 'new session' }) });
    strip.dispatch('pointerover', { target: page });
    const live = dom.body.children.filter(ch => ch.cls.has('gal-pop'));
    assert.equal(live.length, 1, 'reattaching lazily creates exactly one tooltip');
    assert.equal(live[0].hidden, false);
    assert.notEqual(live[0], pop);
    assert.equal(live[0].querySelector('.gal-pop-strip-t').textContent, 'Reattached Docs');
    ctrl.detach();
    assert.equal(dom.body.children.filter(ch => ch.cls.has('gal-pop')).length, 0);
  }
});

test('dial resting scrim is a hit-test-free tonal gradient that yields to the bloom', () => {
  const css = readAssetSource('wsdashboard', 'dashboard-gallery.css');
  const rule = (sel) => {
    const at = css.indexOf(sel + ' {');
    assert.ok(at >= 0, `missing rule ${sel}`);
    return css.slice(at, css.indexOf('}', at));
  };
  const scrim = rule('.d-board-dial::before');
  assert.match(scrim, /pointer-events:\s*none/, 'scrim passes clicks, scroll and selection through');
  assert.match(scrim, /z-index:\s*-1/, 'scrim sits behind the dots');
  assert.match(scrim, /linear-gradient\(to left,/, 'fades inward from the right edge');
  assert.match(scrim, /color-mix\(in srgb,[^;]*var\(--wb-card\)[^;]*var\(--wb-bg\)/, 'tonal tokens, no hard-coded colours');
  assert.doesNotMatch(scrim, /border:|box-shadow|will-change/, 'borderless, static, no compositing hints');
  assert.match(rule('.d-board-dial:is(:hover, :has(:focus-visible), [data-scrub])::before'), /opacity:\s*0/, 'yields on hover/focus/scrub');
  const dial = rule('.d-board-dial');
  assert.match(dial, /width:\s*18px/);
  assert.match(dial, /right:\s*-4px/);
});
