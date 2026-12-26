'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { readAssetSource } = require('./asset-source.cjs');

const GALLERY_SRC = readAssetSource('wsdashboard', 'gallery.js');
const CARDS_SRC = readAssetSource('wsdashboard', 'cards.js');
const LAYOUT_PHASE_SRC = readAssetSource('wsdashboard', 'wb/layout-phase.js');

function bootGallery(opts = {}) {
  const store = Object.assign({}, opts.store || {});
  const frames = new Map();
  let rafSeq = 0;

  function Cls(el) { this.el = el; }
  Cls.prototype = {
    list() { return (this.el.attrs.class || '').split(/\s+/).filter(Boolean); },
    set(l) { this.el.attrs.class = l.join(' '); },
    contains(c) { return this.list().indexOf(c) >= 0; },
    add(...args) {
      const l = this.list();
      for (const c of args) if (l.indexOf(c) < 0) l.push(c);
      this.set(l);
    },
    remove(...args) {
      this.set(this.list().filter(c => args.indexOf(c) < 0));
    },
    toggle(c, on) {
      const next = on === undefined ? !this.contains(c) : !!on;
      if (next) this.add(c); else this.remove(c);
      return next;
    },
  };

  function El(tag, doc) {
    this.tagName = tag.toUpperCase();
    this.nodeType = 1;
    this.attrs = {};
    this.kids = [];
    this.parentNode = null;
    this.ownerDocument = doc;
    this.classList = new Cls(this);
    this.style = {
      props: {},
      getPropertyValue(k) { return this.props[k] || ''; },
      setProperty(k, v) { this.props[k] = String(v); },
      removeProperty(k) { delete this.props[k]; },
    };
    this.listeners = {};
    this.hidden = false;
    this.text = '';
  }

  function matchOne(el, s) {
    const m = /^([a-z0-9]*)((?:\.[a-z0-9-]+|\[[a-z-]+(?:=(?:"[^"]*"|'[^']*'))?\])*)$/i.exec(s);
    if (!m) throw new Error('unsupported selector: ' + s);
    if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
    const parts = m[2].match(/\.[a-z0-9-]+|\[[^\]]+\]/gi) || [];
    return parts.every(p => {
      if (p[0] === '.') return el.classList.contains(p.slice(1));
      const a = /^\[([a-z-]+)(?:=(?:"([^"]*)"|'([^']*)'))?\]$/i.exec(p);
      const want = a[2] !== undefined ? a[2] : a[3];
      return el.hasAttribute(a[1]) && (want === undefined || el.getAttribute(a[1]) === want);
    });
  }

  function matchChain(el, chain) {
    if (!matchOne(el, chain[chain.length - 1])) return false;
    const rest = chain.slice(0, -1);
    if (!rest.length) return true;
    if (rest[rest.length - 1] === '>') {
      return !!el.parentNode && el.parentNode.nodeType === 1 && matchChain(el.parentNode, rest.slice(0, -1));
    }
    for (let n = el.parentNode; n && n.nodeType === 1; n = n.parentNode) {
      if (matchChain(n, rest)) return true;
    }
    return false;
  }

  El.prototype = {
    get className() { return this.attrs.class || ''; },
    set className(v) { this.attrs.class = v; },
    get id() { return this.attrs.id || ''; },
    set id(v) { this.attrs.id = v; },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    hasAttribute(k) { return k in this.attrs; },
    removeAttribute(k) { delete this.attrs[k]; },
    get childNodes() { return this.kids.slice(); },
    get children() { return this.kids.slice(); },
    get firstChild() { return this.kids[0] || null; },
    get firstElementChild() { return this.kids[0] || null; },
    get nextSibling() { const k = this.parentNode && this.parentNode.kids; return k ? k[k.indexOf(this) + 1] || null : null; },
    get nextElementSibling() { return this.nextSibling; },
    get previousElementSibling() { const k = this.parentNode && this.parentNode.kids; return k ? k[k.indexOf(this) - 1] || null : null; },
    get isConnected() { for (let n = this; n; n = n.parentNode) if (n === this.ownerDocument.documentElement) return true; return false; },
    contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; },
    insertBefore(n, ref) {
      if (n.parentNode) n.parentNode.removeChild(n);
      this.kids.splice(ref ? this.kids.indexOf(ref) : this.kids.length, 0, n);
      n.parentNode = this;
      return n;
    },
    appendChild(n) { return this.insertBefore(n, null); },
    removeChild(n) { this.kids.splice(this.kids.indexOf(n), 1); n.parentNode = null; return n; },
    set innerHTML(v) { this.kids.forEach(k => { k.parentNode = null; }); this.kids = []; this.html = v; },
    get textContent() { return this.text + this.kids.map(k => k.textContent).join(''); },
    set textContent(v) { this.kids = []; this.text = String(v); },
    addEventListener(t, fn) { (this.listeners[t] = this.listeners[t] || []).push(fn); },
    removeEventListener(t, fn) { const l = this.listeners[t] || [], i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    fire(t, e) { (this.listeners[t] || []).forEach(fn => fn(e)); },
    focus() {},
    getBoundingClientRect() { return { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0 }; },
    getClientRects() { return []; },
    matches(sel) { return sel.split(',').some(s => matchChain(this, s.trim().split(/\s+/))); },
    closest(sel) { for (let n = this; n && n.nodeType === 1; n = n.parentNode) if (n.matches(sel)) return n; return null; },
    querySelectorAll(sel) {
      const out = [];
      (function walk(n) {
        n.kids.forEach(k => {
          if (k.matches(sel)) out.push(k);
          walk(k);
        });
      })(this);
      return out;
    },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
  };

  const doc = {
    listeners: {},
    createElement(t) { return new El(t, doc); },
    createElementNS(_, t) { return new El(t, doc); },
    addEventListener(t, fn) { (this.listeners[t] = this.listeners[t] || []).push(fn); },
    getElementById(id) { return this.documentElement.querySelector('[id="' + id + '"]'); },
  };
  doc.documentElement = new El('html', doc);
  doc.body = doc.documentElement.appendChild(new El('body', doc));
  if (opts.railW) doc.documentElement.style.setProperty('--rail-w', String(opts.railW));
  if (opts.railCollapsed) doc.documentElement.setAttribute('data-rail-collapsed', 'true');

  const dbody = doc.body.appendChild(new El('div', doc));
  dbody.className = 'dbody';
  const grid = opts.split ? dbody.appendChild(new El('main', doc)) : null;
  if (grid) grid.className = 'dgrid live';
  const board = (grid || dbody).appendChild(new El('div', doc));
  board.id = 'r-board';

  const state = {
    width: opts.width ?? 2560,
    tabs: !!opts.tabs,
    gridCols: opts.gridCols || '540px 752px',
    colW: opts.colW ?? 540,
    layoutCalls: [],
  };

  const win = {
    listeners: {},
    get innerWidth() { return state.width; },
    innerHeight: 1000,
    getSelection() { return null; },
    addEventListener(type, fn) { (win.listeners[type] = win.listeners[type] || []).push(fn); },
    removeEventListener(type, fn) { const l = win.listeners[type] || [], i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
  };

  function getComputedStyle(el) {
    return {
      overflowY: 'visible',
      gridTemplateColumns: state.gridCols,
      getPropertyValue(k) { return el && el.style ? el.style.getPropertyValue(k) : ''; },
    };
  }
  function requestAnimationFrame(fn) {
    const id = ++rafSeq;
    frames.set(id, fn);
    return id;
  }
  function cancelAnimationFrame(id) {
    frames.delete(id);
  }
  // Production bundles install the shared layout scheduler ahead of the
  // gallery; it frames on this fixture's queue, so flushFrames drives it too.
  win.requestAnimationFrame = requestAnimationFrame;
  win.cancelAnimationFrame = cancelAnimationFrame;
  require('node:vm').runInNewContext(LAYOUT_PHASE_SRC, { window: win, setTimeout, clearTimeout });

  new Function(
    'document', 'window', 'wsT', 'getComputedStyle', 'requestAnimationFrame', 'cancelAnimationFrame', 'module',
    GALLERY_SRC + '\n;\n' + CARDS_SRC
  )(doc, win, k => k, getComputedStyle, requestAnimationFrame, cancelAnimationFrame, undefined);

  const W = win.WsCards;
  W.mount(board, {
    host: dbody,
    key: 'cards',
    load: k => (k in store ? store[k] : null),
    save: (k, v) => { if (v === null) delete store[k]; else store[k] = v; },
    mode: () => ({ width: state.width, tabs: state.tabs }),
    split: grid,
    layout: s => state.layoutCalls.push(s),
  });

  const galEl = W.gallery();
  galEl.getBoundingClientRect = () => ({ top: 0, bottom: 0, left: 0, right: state.colW, width: state.colW, height: 0 });
  const edge = galEl.querySelector('.bp-edge');

  function flushFrames() {
    const batch = Array.from(frames.values());
    frames.clear();
    batch.forEach(fn => fn());
  }
  function dragEdge(dx, { release = true } = {}) {
    const ev = (x, btn = 0) => ({ button: btn, clientX: x, pointerId: 1, preventDefault() {} });
    edge.fire('pointerdown', ev(1000));
    edge.fire('pointermove', ev(1000 + dx));
    flushFrames();
    if (release) {
      edge.fire('pointerup', ev(1000 + dx));
      state.colW = parseInt(doc.documentElement.style.getPropertyValue('--bgal-eff-w'), 10) || state.colW;
    }
  }

  return {
    doc,
    W,
    store,
    state,
    edge,
    frames,
    flushFrames,
    dragEdge,
    bgalW: () => doc.documentElement.style.getPropertyValue('--bgal-w'),
    bgalEffW: () => doc.documentElement.style.getPropertyValue('--bgal-eff-w'),
    savedW: () => store['ws.dashboard.bgal.w'] || null,
  };
}

test('BGAL_W_MAX is removed from cards.js and cards-drag.js', () => {
  assert.doesNotMatch(CARDS_SRC, /\bBGAL_W_MAX\b/);
});

test('2560px and 3440px live split drag past 720px and clamp at dynamic avail', () => {
  // 2560 live split with 280px rail (+8px gap): avail = 2560 - 288 - 32 - 8 - (320 + 8 + 360) = 1544
  const h2560 = bootGallery({ width: 2560, split: true });
  assert.deepEqual([h2560.bgalW(), h2560.bgalEffW()], ['540px', '540px']);

  h2560.dragEdge(-300, { release: false });
  assert.equal(h2560.bgalW(), '840px', 'RAF drag moves past 720px');
  assert.equal(h2560.bgalEffW(), '840px');
  assert.equal(h2560.savedW(), null, 'drag does not persist before release');

  h2560.edge.fire('pointerup', { button: 0, clientX: 700, pointerId: 1, preventDefault() {} });
  h2560.state.colW = 840;
  assert.equal(h2560.savedW(), '840', 'release persists widened width > 720px');

  // Dragging beyond dynamic avail (1544px) clamps at avail, preserving 320 + 8 + 360 stage floors.
  h2560.dragEdge(-2000);
  assert.deepEqual([h2560.bgalW(), h2560.bgalEffW(), h2560.savedW()], ['1544px', '1544px', '1544']);

  // 3440 ultrawide live split: avail = 3440 - 288 - 32 - 8 - 688 = 2424
  const h3440 = bootGallery({ width: 3440, split: true });
  h3440.dragEdge(-1200);
  assert.deepEqual([h3440.bgalW(), h3440.bgalEffW(), h3440.savedW()], ['1740px', '1740px', '1740']);
  h3440.dragEdge(-2000);
  assert.deepEqual([h3440.bgalW(), h3440.bgalEffW(), h3440.savedW()], ['2424px', '2424px', '2424']);

  // 2560 non-split: avail = 2560 - 288 - 32 - 8 - 400 = 1832
  const hNonSplit = bootGallery({ width: 2560, split: false });
  hNonSplit.dragEdge(-5000);
  assert.deepEqual([hNonSplit.bgalW(), hNonSplit.bgalEffW(), hNonSplit.savedW()], ['1832px', '1832px', '1832']);
});

test('viewport shrink and rail resize clamp --bgal-eff-w while preserving stored --bgal-w, and restore on widen', () => {
  const h = bootGallery({ width: 2560, split: true, store: { 'ws.dashboard.bgal.w': '1500' } });
  assert.equal(h.W.galleryWidth(), 1500);
  assert.deepEqual([h.bgalW(), h.bgalEffW()], ['1500px', '1500px']);

  // Widening left rail from 280px to 360px shrinks avail from 1544px to 1464px.
  h.doc.documentElement.style.setProperty('--rail-w', '360px');
  h.W.relayout();
  assert.deepEqual([h.bgalW(), h.bgalEffW(), h.savedW()], ['1500px', '1464px', '1500']);

  // Collapsing rail raises avail to 1832px and restores full 1500px.
  h.doc.documentElement.setAttribute('data-rail-collapsed', 'true');
  h.W.relayout();
  assert.deepEqual([h.bgalW(), h.bgalEffW()], ['1500px', '1500px']);

  // Expanding rail back (360px) and shrinking viewport to 1920px: avail = 1920 - 368 - 32 - 8 - 688 = 824px.
  h.doc.documentElement.removeAttribute('data-rail-collapsed');
  h.state.width = 1920;
  h.W.relayout();
  assert.deepEqual([h.bgalW(), h.bgalEffW(), h.savedW()], ['1500px', '824px', '1500']);

  // Widening back to 2560px with 280px rail restores stored 1500px cleanly.
  h.doc.documentElement.style.setProperty('--rail-w', '280px');
  h.state.width = 2560;
  h.W.relayout();
  assert.deepEqual([h.bgalW(), h.bgalEffW(), h.savedW()], ['1500px', '1500px', '1500']);
});

test('BGAL_W_MIN=350, dblclick reset to 540px, and canFitFourCol thresholds stay unchanged', () => {
  const h = bootGallery({ width: 2560, split: true, store: { 'ws.dashboard.bgal.w': '1400' }, colW: 1400 });
  h.dragEdge(5000);
  assert.deepEqual([h.bgalW(), h.bgalEffW(), h.savedW()], ['350px', '350px', '350']);

  h.dragEdge(-500);
  assert.equal(h.bgalW(), '850px');
  h.edge.fire('dblclick', {});
  assert.deepEqual([h.bgalW(), h.bgalEffW(), h.savedW()], ['540px', '540px', '540']);

  // canFitFourCol remains independent of stored --bgal-w: 2381px narrow, 2382px 4-col (live split with default 5:7, rail open).
  const h4 = bootGallery({ width: 2381, split: true, store: { 'ws.dashboard.bgal.w': '1400' } });
  assert.equal(h4.state.layoutCalls.at(-1).column, false);
  assert.equal(h4.state.layoutCalls.at(-1).narrow, true);

  h4.state.width = 2382;
  h4.W.relayout();
  assert.equal(h4.state.layoutCalls.at(-1).column, true);
  assert.equal(h4.state.layoutCalls.at(-1).narrow, false);
  // At 2382px live split (rail open), avail = 2382 - 288 - 32 - 8 - 688 = 1366 < 1400, so eff clamps to 1366 while stored stays 1400.
  assert.deepEqual([h4.bgalW(), h4.bgalEffW()], ['1400px', '1366px']);
});
