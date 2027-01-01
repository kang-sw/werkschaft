'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const enTable = JSON.parse(fs.readFileSync(path.join(__dirname, '..', '..', 'wsi18n', 'tables', 'en.json'), 'utf8'));
const galleryLibSource = fs.readFileSync(path.join(__dirname, '..', 'assets', 'gallery.js'), 'utf8');
const cardsSource = readAssetSource('wsdashboard', 'cards.js');
const glueSource = readAssetSource('wsdashboard', 'dashboard-convo-glue.js');
const boardSource = readAssetSource('wsdashboard', 'dashboard-board.js');
const boardMountSource = readAssetSource('wsdashboard', 'dashboard-board-mount.js');
const convoGalleryCSS = fs.readFileSync(path.join(__dirname, '..', 'assets', 'dashboard-convo-gallery.css'), 'utf8');
const galleryCSS = readAssetSource('wsdashboard', 'dashboard-gallery.css');

function makeEnv() {
  let layoutReads = 0;
  let unheldToggleWrites = 0;
  let ariaWrites = 0;
  let classNameWrites = 0;

  function matchSingle(el, sel) {
    sel = sel.trim();
    if (!sel) return false;
    if (sel.startsWith(':scope > ')) sel = sel.slice(9).trim();
    const m = sel.match(/^([a-z0-9]*)((?:[.#][\w-]+|\[[\w-]+(?:\^?="[^"]*")?\]|:not\(\[[\w-]+\]\))*)$/i);
    if (!m) return false;
    if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
    const tokens = m[2].match(/[.#][\w-]+|\[[\w-]+(?:\^?="[^"]*")?\]|:not\(\[[\w-]+\]\)/g) || [];
    return tokens.every((tok) => {
      if (tok[0] === '.') return el.classList.contains(tok.slice(1));
      if (tok[0] === '#') return el.getAttribute('id') === tok.slice(1);
      if (tok.startsWith(':not([')) return !el.hasAttribute(tok.slice(6, -2));
      const pfx = tok.indexOf('^=');
      if (pfx >= 0) return String(el.getAttribute(tok.slice(1, pfx)) || '').startsWith(tok.slice(pfx + 3, -2));
      const eq = tok.indexOf('=');
      if (eq < 0) return el.hasAttribute(tok.slice(1, -1));
      return el.getAttribute(tok.slice(1, eq)) === tok.slice(eq + 2, -2);
    });
  }

  class El {
    constructor(tag, attrs = {}, children = []) {
      this.nodeType = 1;
      this.tagName = String(tag).toUpperCase();
      this.attrs = {};
      this.children = [];
      this.parentNode = null;
      this.listeners = {};
      this.captureListeners = {};
      this.hidden = !!attrs._hidden;
      if (this.hidden) this.attrs.hidden = '';
      this.disabled = false;
      this.tabIndex = 0;
      this._text = attrs._text || '';
      this._html = '';
      this.style = {
        props: {},
        setProperty(k, v) { this.props[k] = v; },
        getPropertyValue(k) { return this.props[k] || ''; },
        removeProperty(k) { delete this.props[k]; }
      };
      for (const [k, v] of Object.entries(attrs)) {
        if (!k.startsWith('_')) this.attrs[k] = String(v);
      }
      const me = this;
      this.classList = {
        contains: (c) => (me.attrs.class || '').split(/\s+/).filter(Boolean).includes(c),
        add: (...cs) => {
          const s = new Set((me.attrs.class || '').split(/\s+/).filter(Boolean));
          cs.forEach((c) => {
            if (c) {
              if (c === 'has-unheld-asks' && !s.has(c)) unheldToggleWrites++;
              s.add(c);
            }
          });
          me.attrs.class = Array.from(s).join(' ');
        },
        remove: (...cs) => {
          const drop = new Set(cs);
          if (drop.has('has-unheld-asks') && me.classList.contains('has-unheld-asks')) unheldToggleWrites++;
          me.attrs.class = (me.attrs.class || '').split(/\s+/).filter((x) => x && !drop.has(x)).join(' ');
        },
        toggle: (c, on) => {
          const want = on === undefined ? !me.classList.contains(c) : !!on;
          if (c === 'has-unheld-asks') unheldToggleWrites++;
          if (want) me.classList.add(c); else me.classList.remove(c);
          return want;
        }
      };
      for (const ch of children) this.appendChild(ch);
    }
    get parentElement() { return this.parentNode; }
    get firstChild() { return this.children[0] || null; }
    get firstElementChild() { return this.children.find((c) => c.nodeType === 1) || null; }
    get lastChild() { return this.children[this.children.length - 1] || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i >= 0 ? this.parentNode.children[i + 1] || null : null;
    }
    get nextElementSibling() { return this.nextSibling; }
    get childNodes() { return this.children; }
    get className() { return this.attrs.class || ''; }
    set className(v) {
      classNameWrites++;
      const prevUnheld = this.classList.contains('has-unheld-asks');
      const next = String(v);
      const nextUnheld = next.split(/\s+/).filter(Boolean).includes('has-unheld-asks');
      if (prevUnheld !== nextUnheld) unheldToggleWrites++;
      this.attrs.class = next;
    }
    get id() { return this.attrs.id || ''; }
    set id(v) { this.attrs.id = String(v); }
    get title() { return this.attrs.title || ''; }
    set title(v) { this.attrs.title = String(v); }
    get innerHTML() { return this._html; }
    set innerHTML(v) { this._html = String(v); }
    get textContent() {
      if (!this.children.length) return this._text;
      return this._text + this.children.map((c) => c.textContent).join('');
    }
    set textContent(v) {
      this._text = String(v);
      this.children.forEach((c) => { c.parentNode = null; });
      this.children = [];
    }
    get offsetParent() { layoutReads++; return this; }
    get offsetWidth() { layoutReads++; return 200; }
    get offsetHeight() { layoutReads++; return 40; }
    get scrollWidth() { layoutReads++; return 200; }
    get clientWidth() { layoutReads++; return 200; }
    getBoundingClientRect() { layoutReads++; return { top: 0, bottom: 200, left: 0, right: 400, width: 400, height: 200 }; }
    hasAttribute(k) { return k in this.attrs; }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    setAttribute(k, v) {
      if (k === 'aria-label') ariaWrites++;
      this.attrs[k] = String(v);
      if (k === 'hidden') this.hidden = true;
    }
    removeAttribute(k) {
      delete this.attrs[k];
      if (k === 'hidden') this.hidden = false;
    }
    toggleAttribute(k, on) { if (on) this.setAttribute(k, ''); else this.removeAttribute(k); }
    matches(sel) { return sel.split(',').some((p) => matchSingle(this, p)); }
    appendChild(n) {
      if (!n) return n;
      if (n.parentNode) n.parentNode.removeChild(n);
      n.parentNode = this;
      this.children.push(n);
      return n;
    }
    insertBefore(n, ref) {
      if (n.parentNode) n.parentNode.removeChild(n);
      n.parentNode = this;
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i < 0) this.children.push(n); else this.children.splice(i, 0, n);
      return n;
    }
    removeChild(n) {
      const i = this.children.indexOf(n);
      if (i >= 0) this.children.splice(i, 1);
      n.parentNode = null;
      return n;
    }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    contains(n) { for (let p = n; p; p = p.parentNode) if (p === this) return true; return false; }
    closest(sel) {
      const parts = sel.split(',').map((s) => s.trim());
      for (let p = this; p; p = p.parentNode) {
        if (parts.some((part) => matchSingle(p, part))) return p;
      }
      return null;
    }
    querySelectorAll(sel) {
      const parts = sel.split(',').map((s) => s.trim()).filter(Boolean);
      const out = [];
      for (const s of parts) {
        if (s.includes(' > ')) {
          const fromScope = s.startsWith(':scope > ');
          const chain = (fromScope ? s.slice(9) : s).split(' > ').map((x) => x.trim());
          let cur = fromScope ? [this] : this.querySelectorAll(chain.shift());
          for (const seg of chain) {
            const next = [];
            for (const node of cur) for (const ch of node.children) if (matchSingle(ch, seg)) next.push(ch);
            cur = next;
          }
          for (const node of cur) if (!out.includes(node)) out.push(node);
          continue;
        }
        const sp = s.split(/\s+/);
        if (sp.length > 1) {
          let cur = [this];
          for (const seg of sp) {
            const next = [];
            for (const rootNode of cur) {
              const walk = (n) => {
                for (const c of n.children) {
                  if (matchSingle(c, seg) && !next.includes(c)) next.push(c);
                  walk(c);
                }
              };
              walk(rootNode);
            }
            cur = next;
          }
          for (const node of cur) if (!out.includes(node)) out.push(node);
          continue;
        }
        const walk = (n) => {
          for (const c of n.children) {
            if (matchSingle(c, s) && !out.includes(c)) out.push(c);
            walk(c);
          }
        };
        walk(this);
      }
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    addEventListener(t, fn, c) {
      const map = c ? this.captureListeners : this.listeners;
      (map[t] ||= []).push(fn);
    }
    removeEventListener(t, fn, c) {
      const map = c ? this.captureListeners : this.listeners;
      if (map[t]) map[t] = map[t].filter((x) => x !== fn);
    }
    dispatchEvent() { return true; }
  }

  function makeTopic(name, unheldCount, { openAsksAttr = true, closed = false } = {}) {
    const tname = new El('span', { class: 'tname', _text: name });
    const pinBtn = new El('button', { class: 'btn mini tpin', 'aria-pressed': 'false' });
    const foldBtn = new El('button', { class: 'btn mini topic-state wb-topic-fold', 'aria-expanded': 'true', 'aria-label': 'Fold' });
    const maxBtn = new El('button', { class: 'btn mini d-max' });
    const askChip = new El('button', {
      type: 'button',
      class: 'chip policy',
      'data-tbar-ask': 'open',
      'data-status-count': String(unheldCount),
      _hidden: unheldCount <= 0
    });
    const tbar = new El('div', { class: 'tbar' }, [tname, askChip, pinBtn, foldBtn, maxBtn]);
    const attrs = { class: 'topic' + (closed ? ' closed' : ''), id: 'topic-' + name, 'data-topic': name, 'data-state': 'awaiting-confirmation', 'data-size': 'base' };
    if (openAsksAttr) attrs['data-open-asks'] = 'true';
    const sec = new El('section', attrs, [new El('div', { class: 'tophead' }, [tbar]), new El('div', { class: 'tbody' })]);
    return { sec, askChip };
  }

  const html = new El('html', { 'data-rid': 'sess-unheld' });
  const body = new El('body');
  const grid = new El('main', { id: 'grid', class: 'dgrid live', 'data-cv-unified': '1', 'data-tab': 'main' });
  const bcol = new El('div', { id: 'bcol' });
  const board = new El('div', { id: 'r-board', class: 'r-board' });
  bcol.appendChild(board);

  // Conversation gallery strip + right group mirrors dashboard.tmpl:56
  const convGal = new El('div', { id: 'conv-gal', class: 'conv-gal', 'data-cv-active': 'main' });
  const convSysGroup = new El('div', { id: 'conv-sys-group', class: 'conv-sys-group' });
  const mainSysBtn = new El('button', {
    type: 'button', class: 'gal-dot main active', role: 'tab', 'data-tab-id': 'main',
    'aria-selected': 'true', 'aria-label': 'Conversation', title: 'Conversation'
  }, [new El('span', { class: 'tdot on' })]);
  convSysGroup.appendChild(mainSysBtn);

  const convUserDots = new El('div', { id: 'conv-user-dots', class: 'conv-user-dots' });
  const convRightGroup = new El('div', { id: 'conv-right-group', class: 'conv-right-group' });
  const boardRightBtn = new El('button', {
    type: 'button', class: 'gal-dot main', 'data-cv-right': 'board',
    'aria-selected': 'false', 'aria-label': 'Board', title: 'Board'
  }, [new El('span', { class: 'tdot on' })]);
  convRightGroup.appendChild(boardRightBtn);

  const convAddBtn = new El('button', {
    type: 'button', id: 'conv-tab-add', class: 'gal-dot empty conv-dot-add',
    'aria-label': 'Add', title: 'Add'
  });
  const convStrip = new El('header', { id: 'conv-strip', class: 'conv-strip' }, [convSysGroup, convUserDots, convRightGroup, convAddBtn]);
  const convPages = new El('div', { id: 'conv-pages', class: 'conv-pages' });
  const convoShell = new El('div', { id: 'convo-shell', class: 'convo-shell' });
  convGal.appendChild(convStrip);
  convGal.appendChild(convPages);
  convGal.appendChild(convoShell);
  grid.appendChild(convGal);
  grid.appendChild(bcol);
  body.appendChild(grid);
  html.appendChild(body);

  const doc = {
    documentElement: html,
    scrollingElement: html,
    body,
    activeElement: body,
    createElement: (tag) => new El(tag),
    createElementNS: (_ns, tag) => new El(tag),
    getElementById: (id) => html.querySelector('#' + id),
    querySelector: (sel) => html.querySelector(sel),
    querySelectorAll: (sel) => html.querySelectorAll(sel),
    addEventListener: (t, fn, c) => html.addEventListener(t, fn, c),
    removeEventListener: (t, fn, c) => html.removeEventListener(t, fn, c),
    dispatchEvent: (e) => html.dispatchEvent(e),
    fonts: null
  };

  const holdSubscribers = [];
  const wsT = (k, ...args) => String(enTable[k] || k).replace(/\{(\d+)\}/g, (_, i) => args[i]);
  const store = new Map();
  const win = {
    innerWidth: 1440,
    innerHeight: 900,
    location: { search: '' },
    addEventListener: (t, fn, c) => html.addEventListener(t, fn, c),
    removeEventListener: (t, fn, c) => html.removeEventListener(t, fn, c),
    requestAnimationFrame: () => 1,
    cancelAnimationFrame: () => {},
    wsReadPhase: (fn) => { if (typeof fn === 'function') fn(); },
    wsWritePhase: (fn) => { if (typeof fn === 'function') fn(); },
    matchMedia: () => ({ matches: true }),
    IntersectionObserver: function () { return { observe() {}, disconnect() {} }; },
    ResizeObserver: function () { return { observe() {}, disconnect() {} }; },
    MutationObserver: function () { return { observe() {}, disconnect() {} }; },
    WsStorage: { get: (k) => store.get(k) || null, set: (k, v) => { store.set(k, v); }, remove: (k) => { store.delete(k); } },
    fetch: (url) => url === '/api/gallery/global-panels'
      ? Promise.resolve({
          ok: true,
          json: () => Promise.resolve({
            rev: 1,
            writable: true,
            panels: [{ id: 'gp1', kind: 'scratchpad', title: 'Pad', data: { text: 'hi' } }],
            presets: []
          })
        })
      : Promise.resolve({ ok: true, json: () => Promise.resolve({}) }),
    wbPill: {
      visibleOpenAsks: () => 0,
      onBulkHoldState: (fn) => { holdSubscribers.push(fn); }
    },
    wsT
  };

  return {
    El, html, grid, bcol, board, convGal, convSysGroup, mainSysBtn, convUserDots, convRightGroup, boardRightBtn, convAddBtn, convStrip, convPages, convoShell, doc, win, wsT,
    holdSubscribers, makeTopic, store,
    metrics: () => ({ layoutReads, unheldToggleWrites, ariaWrites, classNameWrites }),
    resetMetrics: () => { layoutReads = 0; unheldToggleWrites = 0; ariaWrites = 0; classNameWrites = 0; }
  };
}

function mountCards(env, initialData, initialCv) {
  if (initialData) env.store.set('k1', JSON.stringify(initialData));
  if (initialCv) env.store.set('cv:k1', JSON.stringify(initialCv));
  const ctx = {
    window: env.win,
    document: env.doc,
    setTimeout: () => 1,
    clearTimeout: () => {},
    requestAnimationFrame: env.win.requestAnimationFrame,
    cancelAnimationFrame: env.win.cancelAnimationFrame,
    Event: function (t, o) { return Object.assign({ type: t }, o || {}); },
    CustomEvent: function (t, o) { return Object.assign({ type: t }, o || {}); },
    getComputedStyle: () => ({ overflowY: 'visible', scrollPaddingTop: '0', getPropertyValue: () => '' }),
    fetch: env.win.fetch,
    MutationObserver: env.win.MutationObserver,
    ResizeObserver: env.win.ResizeObserver,
    IntersectionObserver: env.win.IntersectionObserver,
    localStorage: { getItem: (k) => env.store.get(k) || null, setItem: (k, v) => env.store.set(k, v), removeItem: (k) => env.store.delete(k) },
    wsT: env.wsT,
    toast() {},
    console,
    encodeURIComponent,
    parseInt, isNaN, Math, JSON, Object, Array, Set, Map, String, Number, Boolean, Error, Promise
  };
  ctx.self = ctx;
  ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(galleryLibSource, ctx);
  ctx.window.WsGal = ctx.WsGal;
  vm.runInContext(cardsSource, ctx);
  for (const kind of ['terminal', 'explorer', 'web']) {
    ctx.window.WsCards.register(kind, {
      open: (c) => { c.title({ icon: 'file', name: c.id }); },
      close: () => {}
    });
  }
  ctx.window.WsCards.mount(env.board, {
    key: 'k1',
    load: (k) => env.store.get(k) || null,
    save: (k, v) => { if (v === null) env.store.delete(k); else env.store.set(k, v); },
    host: env.bcol,
    mode: () => ({ width: 1440, tabs: false }),
    layout: () => {},
    convo: { root: env.convGal, key: 'cv:k1', ctermKey: 'ct:k1' }
  });
  return ctx;
}

test('CSS defines static 5-6px amber indicator strictly for the 5 targets and moves board tdot bottom-right', () => {
  assert(convoGalleryCSS.length < 40960, `dashboard-convo-gallery.css size ${convoGalleryCSS.length} >= 40960`);
  // galleryCSS joins two shipped files; the ceiling is per file.
  for (const name of ['dashboard-gallery.css', 'dashboard-gallery-dock.css']) {
    const { size } = fs.statSync(path.join(__dirname, '..', 'assets', name));
    assert(size < 40960, `${name} size ${size} >= 40960`);
  }
  assert.doesNotMatch(convoGalleryCSS, /--wb-amber/);
  assert.match(convoGalleryCSS, /\.conv-strip\s+\.gal-dot\[data-cv-right="board"\]\s*>\s*\.tdot\s*\{\s*top:\s*auto;\s*bottom:\s*-2px;\s*\}/);
  assert.match(galleryCSS, /#bgal\s+\.gal-dots\s+\.gal-dot\.page,\s*\n#bgal\s+\.gal-dot\.main\s*\{\s*position:\s*relative;\s*\}/);

  const ruleMatch = convoGalleryCSS.match(/#bgal\s+\.gal-dots\s+\.gal-dot\.page\.has-unheld-asks::after[\s\S]*?\}/);
  assert(ruleMatch, 'strict 5-target .has-unheld-asks::after rule present');
  const rule = ruleMatch[0];
  assert.match(rule, /#bgal\s+\.gal-dot\.main\.has-unheld-asks::after/);
  assert.match(rule, /#conv-user-dots\s+\.conv-dot-wrap\s*>\s*\.gal-dot\.page\.has-unheld-asks::after/);
  assert.match(rule, /#conv-right-group\s+\[data-cv-right="page"\]\.has-unheld-asks::after/);
  assert.match(rule, /#conv-right-group\s+\[data-cv-right="board"\]\.has-unheld-asks::after/);
  assert.match(rule, /width:\s*6px;\s*\n\s*height:\s*6px;/);
  assert.match(rule, /top:\s*-2px;\s*\n\s*right:\s*-2px;/);
  assert.match(rule, /background:\s*var\(--wb-warn\);/);
  assert.match(rule, /box-shadow:\s*0\s+0\s+0\s+1\.5px\s+var\(--wb-card\);/);
  assert.doesNotMatch(rule, /animation/i);
  assert.doesNotMatch(rule, /#conv-sys-group|\.gal-dot\.global|\.gal-dot\.sys/);
});

test('all 5 targets show unheld asks, held-only hidden even with data-open-asks/session open_asks, multi-topic OR, non-topic false, exclusions untouched', async () => {
  const env = makeEnv();
  // Even if session metadata counts held asks, DOM data-tbar-ask="open" is the sole source.
  env.win.conv = { sessions: { 'sess-unheld': { open_asks: 99 } } };

  const tUnheldGal = env.makeTopic('t-unheld-gal', 2, { openAsksAttr: true });
  const tHeldGal = env.makeTopic('t-held-gal', 0, { openAsksAttr: true });
  const tHeldGal2 = env.makeTopic('t-held-gal2', 0, { openAsksAttr: true });
  const tUnheldCv = env.makeTopic('t-unheld-cv', 1, { openAsksAttr: true });
  const tHeldCv = env.makeTopic('t-held-cv', 0, { openAsksAttr: true });
  const tHeldCv2 = env.makeTopic('t-held-cv2', 0, { openAsksAttr: true });
  const tClosed = env.makeTopic('t-closed', 3, { openAsksAttr: true, closed: true });
  for (const t of [tUnheldGal, tHeldGal, tHeldGal2, tUnheldCv, tHeldCv, tHeldCv2, tClosed]) {
    env.board.appendChild(t.sec);
  }

  const G = require('../assets/gallery.js');
  const initCv = {
    v: 2,
    active: 'main',
    rev: 1,
    tabs: [
      { id: 'main', main: true },
      { id: 'cv-multi', root: { axis: 'row', ratio: 0.5, a: G.leaf('t:t-held-cv'), b: G.leaf('t:t-unheld-cv') } },
      { id: 'cv-held', root: G.leaf('t:t-held-cv2') },
      { id: 'cv-file', root: G.leaf('c:file1') },
      { id: 'cv-web', root: G.leaf('c:web1') }
    ],
    cards: [
      { id: 'file1', kind: 'explorer', data: { path: '' } },
      { id: 'web1', kind: 'web', data: { url: 'https://example.org' } }
    ]
  };
  const init = {
    v: 1,
    gallery: {
      v: 1,
      active: -1,
      rev: 1,
      pages: [
        { id: 'p-multi', root: { axis: 'row', ratio: 0.5, a: G.leaf('t:t-held-gal'), b: G.leaf('t:t-unheld-gal') } },
        { id: 'p-held', root: G.leaf('t:t-held-gal2') },
        { id: 'p-term', root: G.leaf('c:term1') },
        { id: 'p-closed', root: G.leaf('t:t-closed') }
      ]
    },
    cards: [
      { id: 'term1', kind: 'terminal', data: { tid: 'term1', cwd: '' }, pinned: 1 }
    ],
    topics: [
      { n: 't-held-gal', p: 1 },
      { n: 't-unheld-gal', p: 1 },
      { n: 't-held-gal2', p: 2 },
      { n: 't-closed', p: 3 }
    ]
  };

  const ctx = mountCards(env, init, initCv);
  await new Promise((r) => setImmediate(r));
  const bgal = env.doc.getElementById('bgal');
  assert(bgal, '#bgal mounted');

  // Verify global panel dot (cards-gallery-global.js:507) preserves transient classes and is excluded from .has-unheld-asks.
  const globalDot = bgal.querySelector('.gal-dot.global[data-global="gp1"]');
  assert(globalDot, 'global dot mounted');
  globalDot.classList.add('wait');
  ctx.window.WsCards.convo.mirror();
  bgal.querySelector('.gal-dots .gal-dot.page[data-page-id="p-multi"]').dispatchEvent({ type: 'click', target: globalDot, preventDefault() {}, stopPropagation() {} });
  ctx.window.WsCards.decorate();
  assert.equal(globalDot.classList.contains('wait'), true, 'global507 preserves non-unheld class across rewrite');
  assert.equal(globalDot.classList.contains('has-unheld-asks'), false, 'global dot excluded');

  // Target 1: #bgal .gal-dots .gal-dot.page[data-page-id]
  const bgalMulti = bgal.querySelector('.gal-dots .gal-dot.page[data-page-id="p-multi"]');
  const bgalHeld = bgal.querySelector('.gal-dots .gal-dot.page[data-page-id="p-held"]');
  const bgalTerm = bgal.querySelector('.gal-dots .gal-dot.page[data-page-id="p-term"]');
  const bgalClosed = bgal.querySelector('.gal-dots .gal-dot.page[data-page-id="p-closed"]');
  assert.equal(bgalMulti.classList.contains('has-unheld-asks'), true, 'Target 1 multi-topic OR visible');
  assert.match(bgalMulti.getAttribute('aria-label'), /Open asks$/);
  assert.match(bgalMulti.title, /Open asks$/);
  assert.equal(bgalHeld.classList.contains('has-unheld-asks'), false, 'held-only page hidden despite data-open-asks');
  assert.equal(bgalTerm.classList.contains('has-unheld-asks'), false, 'terminal card page false');
  assert.equal(bgalClosed.classList.contains('has-unheld-asks'), false, 'closed topic page false');

  // Target 2: #conv-user-dots .conv-dot-wrap > .gal-dot.page[data-tab-id]
  const stripMulti = env.doc.querySelector('#conv-user-dots .conv-dot-wrap > .gal-dot.page[data-tab-id="cv-multi"]');
  const stripHeld = env.doc.querySelector('#conv-user-dots .conv-dot-wrap > .gal-dot.page[data-tab-id="cv-held"]');
  const stripFile = env.doc.querySelector('#conv-user-dots .conv-dot-wrap > .gal-dot.page[data-tab-id="cv-file"]');
  const stripWeb = env.doc.querySelector('#conv-user-dots .conv-dot-wrap > .gal-dot.page[data-tab-id="cv-web"]');
  assert.equal(stripMulti.classList.contains('has-unheld-asks'), true, 'Target 2 strip multi-topic OR visible');
  assert.match(stripMulti.getAttribute('aria-label'), /Open asks$/);
  assert.equal(stripHeld.classList.contains('has-unheld-asks'), false, 'strip held-only hidden');
  assert.equal(stripFile.classList.contains('has-unheld-asks'), false, 'strip explorer/file false');
  assert.equal(stripWeb.classList.contains('has-unheld-asks'), false, 'strip web false');

  // Target 3: #conv-right-group [data-cv-right="page"]
  const rightMulti = env.convRightGroup.querySelector('[data-cv-right="page"][data-pos="0"]');
  const rightHeld = env.convRightGroup.querySelector('[data-cv-right="page"][data-pos="1"]');
  const rightTerm = env.convRightGroup.querySelector('[data-cv-right="page"][data-pos="2"]');
  assert.equal(rightMulti.classList.contains('has-unheld-asks'), true, 'Target 3 right mirrored multi-topic page visible');
  assert.match(rightMulti.getAttribute('aria-label'), /Open asks$/);
  assert.equal(rightHeld.classList.contains('has-unheld-asks'), false, 'right mirrored held-only hidden');
  assert.equal(rightTerm.classList.contains('has-unheld-asks'), false, 'right mirrored terminal hidden');

  // Target 4: #conv-right-group [data-cv-right="board"] (and tdot preserved simultaneously)
  assert.equal(env.boardRightBtn.classList.contains('has-unheld-asks'), true, 'Target 4 right board button visible');
  assert.equal(env.boardRightBtn.getAttribute('aria-label'), 'Board · Open asks');
  assert.equal(env.boardRightBtn.title, 'Board · Open asks');
  const boardTdot = env.boardRightBtn.querySelector('.tdot');
  assert.equal(boardTdot.classList.contains('on'), true, 'board tdot preserved alongside amber dot');
  assert.equal(boardTdot.classList.contains('has-unheld-asks'), false, 'tdot itself untouched');

  // Target 5: #bgal .gal-dot.main
  const bgalMain = bgal.querySelector('.gal-dot.main');
  assert.equal(bgalMain.classList.contains('has-unheld-asks'), true, 'Target 5 #bgal .gal-dot.main visible');
  assert.equal(bgalMain.getAttribute('aria-label'), 'Board · Open asks');
  assert.equal(bgalMain.title, 'Board · Open asks');

  // Strict Exclusions untouched
  assert.equal(env.mainSysBtn.classList.contains('has-unheld-asks'), false, '#conv-sys-group [data-tab-id="main"] untouched');
  assert.equal(env.mainSysBtn.getAttribute('aria-label'), 'Conversation');
  assert.equal(env.convAddBtn.classList.contains('has-unheld-asks'), false, 'conv add slot untouched');
  for (const emptyDot of bgal.querySelectorAll('.gal-dot.empty')) {
    assert.equal(emptyDot.classList.contains('has-unheld-asks'), false, 'empty add/drop slot untouched');
  }
  for (const sysDot of htmlSysAndRightSysDots(bgal, env.convRightGroup)) {
    assert.equal(sysDot.classList.contains('has-unheld-asks'), false, '.gal-dot.sys untouched');
  }

  // Boolean-change-only writes + class preservation across re-render (cards-gallery:364, convo-strip:78) + zero layout reads
  env.resetMetrics();
  ctx.window.WsCards.syncHoldAll();
  ctx.window.WsCards.syncUnheldAsks();
  ctx.window.WsCards.decorate();
  ctx.window.WsCards.convo.mirror();
  const idleMetrics = env.metrics();
  assert.equal(idleMetrics.unheldToggleWrites, 0, 'zero has-unheld-asks class writes when boolean unchanged');
  assert.equal(idleMetrics.ariaWrites, 0, 'zero aria-label writes when label unchanged');
  assert.equal(idleMetrics.classNameWrites, 0, 'zero redundant className writes on gallery364/convo78 when unchanged');
  assert.equal(idleMetrics.layoutReads, 0, 'zero layout reads during syncUnheldAsks');

  // Transition open asks -> held-only via wbPill.onBulkHoldState callback (leaving data-open-asks="true")
  for (const t of [tUnheldGal, tUnheldCv]) {
    t.askChip.hidden = true;
    t.askChip.setAttribute('hidden', '');
    t.askChip.setAttribute('data-status-count', '0');
  }
  assert(env.holdSubscribers.length >= 1, 'hold state listener registered');
  env.holdSubscribers.forEach((fn) => fn());

  for (const el of [bgalMulti, stripMulti, rightMulti, env.boardRightBtn, bgalMain]) {
    assert.equal(el.classList.contains('has-unheld-asks'), false, 'all 5 targets hidden once all asks held');
    assert.doesNotMatch(el.getAttribute('aria-label'), /Open asks/);
  }
  assert.equal(env.boardRightBtn.title, 'Board');
  assert.equal(bgalMain.title, 'Board');

  // Re-opening unheld asks restores all 5 targets
  for (const t of [tUnheldGal, tUnheldCv]) {
    t.askChip.hidden = false;
    t.askChip.removeAttribute('hidden');
    t.askChip.setAttribute('data-status-count', '1');
  }
  ctx.window.WsCards.syncUnheldAsks();
  for (const el of [bgalMulti, stripMulti, rightMulti, env.boardRightBtn, bgalMain]) {
    assert.equal(el.classList.contains('has-unheld-asks'), true, 'all 5 targets restored when unheld > 0');
    assert.match(el.getAttribute('aria-label'), /Open asks$/);
  }
});

function htmlSysAndRightSysDots(bgal, rightGroup) {
  return [...bgal.querySelectorAll('.gal-dot.sys'), ...rightGroup.querySelectorAll('[data-cv-right="sys"]')];
}

test('dashboard-convo-glue cvSyncDots updates board button cleanly without clobbering main and board SSE hooks invoke syncUnheldAsks', () => {
  const env = makeEnv();
  const tOpen = env.makeTopic('t-glue', 1);
  env.board.appendChild(tOpen.sec);

  const gctx = {
    window: {
      matchMedia: () => ({ matches: true }),
      addEventListener() {},
      MutationObserver: env.win.MutationObserver,
      WsCards: {},
      wsT: env.wsT
    },
    doc: env.doc,
    $: (id) => env.doc.getElementById(id),
    q: (sel) => env.doc.querySelectorAll(sel),
    grid: env.grid,
    revealPanes() {},
    modelHistorySync() {},
    runGlobalShortcut: () => true,
    MutationObserver: env.win.MutationObserver
  };
  vm.createContext(gctx);
  vm.runInContext(glueSource, gctx);

  env.grid.setAttribute('data-tab', 'board');
  gctx.cvSyncDots();
  assert.equal(env.boardRightBtn.classList.contains('has-unheld-asks'), true, 'glue fallback sets board unheld class');
  assert.equal(env.boardRightBtn.getAttribute('aria-label'), 'Board · Open asks');
  assert.equal(env.boardRightBtn.title, 'Board · Open asks');
  assert.equal(env.mainSysBtn.classList.contains('has-unheld-asks'), false, 'glue keeps #conv-sys-group main untouched');

  tOpen.askChip.setAttribute('data-status-count', '0');
  tOpen.askChip.setAttribute('hidden', '');
  gctx.cvSyncDots();
  assert.equal(env.boardRightBtn.classList.contains('has-unheld-asks'), false, 'glue clears board unheld class when held/0');
  assert.equal(env.boardRightBtn.getAttribute('aria-label'), 'Board');
  assert.equal(env.boardRightBtn.title, 'Board');

  // Repeat with unchanged state: zero writes
  env.resetMetrics();
  gctx.cvSyncDots();
  const m = env.metrics();
  assert.equal(m.unheldToggleWrites, 0);
  assert.equal(m.ariaWrites, 0);

  // Verify actual SSE / preview board hooks call WsCards.syncUnheldAsks
  assert.match(boardSource, /window\.wbPill\?\.update\?\.\(\);\s*\n\s*if \(window\.WsCards && window\.WsCards\.syncUnheldAsks\) window\.WsCards\.syncUnheldAsks\(\);/);
  assert.match(boardMountSource, /if \(window\.wbPill && window\.wbPill\.syncTopicBars\) window\.wbPill\.syncTopicBars\(\);\s*\n\s*if \(window\.WsCards && window\.WsCards\.syncUnheldAsks\) window\.WsCards\.syncUnheldAsks\(\);/);
});
