// Offline unit tests for the Designated-Y free-canvas virtual scroll engine
// and its cross-module integrations (stream-view.js, rail.js, pill.js,
// overview.js, cards.js, dashboard-conversation.js).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const anchorSrc = [
  'dashboard-board-virtual.js',
  'dashboard-board-gesture.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const boardCssSrc = readAssetSource('wsdashboard', 'dashboard-board.css');
const selectionsSrc = readAssetSource('wsdashboard', 'dashboard-composer-selections.js');
const overviewSrc = readAssetSource('wsdashboard', 'overview.js');
const convSrc = readAssetSource('wsdashboard', 'dashboard-conv-navigation.js') + readAssetSource('wsdashboard', 'dashboard-conv-closed.js');
const cardsSrc = readAssetSource('wsdashboard', 'cards.js');
const layoutPhaseSrc = readAssetSource('wswhiteboard', 'layout-phase.js');
const streamViewSrc = readAssetSource('wswhiteboard', 'stream-view.js');
const railSrc = readAssetSource('wswhiteboard', 'rail.js');
const pillSrc = readAssetSource('wswhiteboard', 'pill.js');

function makeEl(tag, opts = {}) {
  const attrs = new Map(Object.entries(opts.attrs || {}));
  const props = new Map();
  const cls = new Set(opts.cls || []);
  const listeners = new Map();
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    childNodes: [],
    parentNode: null,
    hidden: !!opts.hidden,
    inert: false,
    open: !!opts.open,
    value: opts.value || '',
    textContent: opts.text || '',
    _innerHTML: '',
    get innerHTML() { return el._innerHTML; },
    set innerHTML(html) {
      el._innerHTML = String(html || '');
      while (el.childNodes.length) el.removeChild(el.childNodes[0]);
      const re = /<([a-z0-9]+)(?:\s+class="([^"]*)")?[^>]*>([^<]*)<\/\1>/gi;
      let m;
      while ((m = re.exec(el._innerHTML))) {
        el.appendChild(makeEl(m[1], {
          cls: m[2] ? m[2].split(/\s+/).filter(Boolean) : [],
          text: m[3] || '',
        }));
      }
    },
    scrollTop: opts.scrollTop || 0,
    scrollLeft: 0,
    clientTop: 0,
    clientHeight: opts.clientHeight || 0,
    scrollHeight: opts.scrollHeight || 0,
    offsetHeight: opts.offsetHeight || 0,
    offsetTop: opts.offsetTop || 0,
    overflowY: opts.overflowY || 'visible',
    listeners,
    style: {
      top: '',
      minHeight: '',
      cssText: '',
      setProperty(k, v) { props.set(k, String(v)); },
      removeProperty(k) { props.delete(k); },
      getPropertyValue(k) { return props.get(k) || ''; },
    },
    get id() { return attrs.get('id') || ''; },
    set id(v) { attrs.set('id', String(v)); },
    get parentElement() { return el.parentNode; },
    get className() { return Array.from(cls).join(' '); },
    set className(v) {
      cls.clear();
      String(v || '').split(/\s+/).filter(Boolean).forEach(c => cls.add(c));
    },
    get isConnected() {
      let p = el;
      while (p.parentNode) p = p.parentNode;
      return p.tagName === 'ROOT' || p.tagName === 'HTML';
    },
    get children() { return el.childNodes.filter(c => c.nodeType === 1); },
    get firstChild() { return el.childNodes[0] || null; },
    get firstElementChild() { return el.children[0] || null; },
    get nextSibling() {
      if (!el.parentNode) return null;
      const i = el.parentNode.childNodes.indexOf(el);
      return i >= 0 ? el.parentNode.childNodes[i + 1] || null : null;
    },
    // The board body cache stores collapsed bodies as HTML (c35767713a).
    get outerHTML() {
      const tag = el.tagName.toLowerCase();
      const esc = v => String(v).replace(/&/g, '&amp;').replace(/"/g, '&quot;');
      let a = cls.size ? ` class="${esc(el.className)}"` : '';
      for (const [name, value] of attrs.entries()) if (name !== 'class') a += ` ${name}="${esc(value)}"`;
      const body = el.childNodes.length ? el.childNodes.map(c => c.outerHTML || '').join('') : String(el.textContent || '');
      return `<${tag}${a}>${body}</${tag}>`;
    },
    get attributes() {
      const out = [];
      for (const [name, value] of attrs.entries()) out.push({ name, value: String(value) });
      return out;
    },
    classList: {
      contains: c => cls.has(c),
      add: (...cs) => cs.forEach(c => cls.add(c)),
      remove: (...cs) => cs.forEach(c => cls.delete(c)),
      toggle: (c, force) => {
        const on = force === undefined ? !cls.has(c) : !!force;
        if (on) cls.add(c); else cls.delete(c);
        return on;
      },
    },
    hasAttribute: k => attrs.has(k),
    getAttribute: k => attrs.has(k) ? String(attrs.get(k)) : null,
    setAttribute(k, v) {
      attrs.set(k, String(v));
      if (k === 'class') el.className = String(v);
      if (k === 'inert') el.inert = true;
    },
    removeAttribute(k) {
      attrs.delete(k);
      if (k === 'inert') el.inert = false;
    },
    appendChild(ch) {
      if (ch.parentNode) ch.parentNode.removeChild(ch);
      ch.parentNode = el;
      el.childNodes.push(ch);
      return ch;
    },
    insertBefore(ch, ref) {
      if (ch.parentNode) ch.parentNode.removeChild(ch);
      ch.parentNode = el;
      const i = ref ? el.childNodes.indexOf(ref) : -1;
      if (i < 0) el.childNodes.push(ch); else el.childNodes.splice(i, 0, ch);
      return ch;
    },
    removeChild(ch) {
      const i = el.childNodes.indexOf(ch);
      if (i >= 0) el.childNodes.splice(i, 1);
      ch.parentNode = null;
      return ch;
    },
    remove() {
      if (el.parentNode) el.parentNode.removeChild(el);
    },
    replaceChild(next, old) {
      if (next.parentNode) next.parentNode.removeChild(next);
      const i = el.childNodes.indexOf(old);
      if (i >= 0) {
        el.childNodes[i] = next;
        next.parentNode = el;
        old.parentNode = null;
      }
      return old;
    },
    contains(other) {
      for (let p = other; p; p = p.parentNode) if (p === el) return true;
      return false;
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = listeners.get(type);
      if (!list) return;
      const i = list.indexOf(fn);
      if (i >= 0) list.splice(i, 1);
    },
    scrollTo(o) {
      if (o && typeof o.top === 'number') el.scrollTop = o.top;
    },
    getBoundingClientRect() {
      if (opts.rect) return opts.rect(el);
      // Client y: own top or flowed siblings, less ancestor scroll.
      let y = 0;
      for (let n = el, p; n; n = p) {
        p = n.parentNode;
        if (n.style && n.style.top !== '') y += parseFloat(n.style.top) || 0;
        else if (p) for (const s of p.children) { if (s === n) break; if (s.style.top === '' && s.getAttribute('data-wb-offwindow') !== 'hidden') y += s.offsetHeight || 0; }
        if (p) y -= p.scrollTop || 0;
      }
      const h = el.getAttribute('data-wb-offwindow') === 'hidden' ? 0 : (el.offsetHeight || el.clientHeight || 0);
      return { top: y, bottom: y + h, left: 0, right: 800, width: h ? 800 : 0, height: h };
    },
    getClientRects() { const r = el.getBoundingClientRect(); return r.height ? [r] : []; },
    matches(sel) {
      return sel.split(',').some(part => {
        part = part.trim();
        if (!part) return false;
        if (part.includes('section.topic[data-topic]') || part === 'section.topic') {
          return el.tagName === 'SECTION' && cls.has('topic') && attrs.has('data-topic');
        }
        if (part.startsWith('button.closed-more')) {
          if (el.tagName !== 'BUTTON' || !cls.has('closed-more')) return false;
          if (part.includes('[data-closed-next]') && !attrs.has('data-closed-next')) return false;
          if (part.includes(':not([hidden])') && el.hidden) return false;
          if (part.includes(':not([data-state-filtered])') && attrs.has('data-state-filtered')) return false;
          return true;
        }
        if (/[\s>+~:]/.test(part)) return false;
        const m = part.match(/^([a-z0-9]*)((?:[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\])*)$/i);
        if (!m) return false;
        if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
        const tokens = m[2].match(/[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\]/g) || [];
        return tokens.every(t => {
          if (t[0] === '.') return cls.has(t.slice(1));
          if (t[0] === '#') return attrs.get('id') === t.slice(1);
          const eq = t.indexOf('=');
          if (eq > 0) return attrs.get(t.slice(1, eq)) === t.slice(eq + 2, -2);
          return attrs.has(t.slice(1, -1));
        });
      });
    },
    closest(sel) {
      for (let p = el; p && p.nodeType === 1; p = p.parentNode) {
        if (p.matches && p.matches(sel)) return p;
      }
      return null;
    },
    querySelector(sel) {
      if (sel.startsWith(':scope > ')) {
        const rest = sel.slice(9).trim();
        if (!/[\s>+~]/.test(rest)) return el.children.find(c => c.matches(rest)) || null;
        return null;
      }
      return el.querySelectorAll(sel)[0] || null;
    },
    querySelectorAll(sel) {
      const out = [];
      (function walk(node) {
        for (const c of node.children) {
          let hit = false;
          if (sel === '.xterm, .tm-host') hit = c.classList.contains('xterm') || c.classList.contains('tm-host');
          else if (sel === 'details') hit = c.tagName === 'DETAILS';
          else if (sel === '[data-max]') hit = c.hasAttribute('data-max');
          else if (sel === 'iframe.doc-frame') hit = c.tagName === 'IFRAME' && c.classList.contains('doc-frame');
          else if (sel.includes('textarea')) hit = c.tagName === 'TEXTAREA' || c.tagName === 'INPUT';
          else if (sel.includes('.card.policy')) hit = c.classList.contains('policy') && c.id.startsWith('item-');
          else if (sel.startsWith('#')) hit = c.id === sel.slice(1);
          else hit = c.matches(sel);
          if (hit) out.push(c);
          walk(c);
        }
      })(el);
      return out;
    },
  };
  if (el.tagName === 'TEMPLATE') {
    // Board hydration parses cached body HTML through template.content.
    el.content = makeEl('#fragment');
    Object.defineProperty(el, 'innerHTML', {
      get() { return el.content.childNodes.map(c => c.outerHTML || '').join(''); },
      set(html) {
        el.content = makeEl('#fragment');
        parseHarnessHTML(String(html || '')).forEach(n => el.content.appendChild(n));
      },
    });
  }
  return el;
}

// Minimal nested parser for the outerHTML produced above (tags, quoted
// attributes, text); enough for collapse/hydrate round trips.
function parseHarnessHTML(html) {
  const root = makeEl('#fragment'), stack = [root];
  const re = /<\/([a-zA-Z0-9-]+)\s*>|<([a-zA-Z0-9-]+)((?:\s+[^\s=>"/]+(?:="[^"]*")?)*)\s*(\/?)>|([^<]+)/g;
  const unesc = v => v.replace(/&quot;/g, '"').replace(/&lt;/g, '<').replace(/&amp;/g, '&');
  let m;
  while ((m = re.exec(html))) {
    const top = stack[stack.length - 1];
    if (m[1]) { if (stack.length > 1) stack.pop(); continue; }
    if (m[5] !== undefined) { if (top.childNodes.length === 0) top.textContent += unesc(m[5]); continue; }
    const attrs = {}, ar = /([^\s=>"/]+)(?:="([^"]*)")?/g;
    let a, cls = [];
    while ((a = ar.exec(m[3] || ''))) {
      if (a[1] === 'class') cls = unesc(a[2] || '').split(/\s+/).filter(Boolean);
      else attrs[a[1]] = unesc(a[2] || '');
    }
    const n = makeEl(m[2], { attrs, cls });
    if ('inert' in attrs) n.inert = true;
    top.appendChild(n);
    if (!m[4] && !/^(input|br|img|hr|meta|link)$/i.test(m[2])) stack.push(n);
  }
  return root.childNodes.slice();
}

function makeTopic(name, opts = {}) {
  const sec = makeEl('section', {
    cls: ['topic'],
    attrs: { id: 'topic-' + name, 'data-topic': name, 'data-th': opts.rev || 'v1' },
    offsetHeight: opts.height || 300,
  });
  const head = makeEl('div', { cls: ['tophead'], offsetHeight: 36 });
  const body = makeEl('div', { cls: ['tdoc'] });
  const stream = makeEl('div', { cls: ['topic-stream'] });
  sec.appendChild(head);
  sec.appendChild(body);
  sec.appendChild(stream);
  if (opts.withTerm) sec.appendChild(makeEl('div', { cls: ['xterm'] }));
  if (opts.withDraft) {
    const ta = makeEl('textarea', { cls: ['note'], value: 'unsaved draft' });
    sec.appendChild(ta);
  }
  return sec;
}

function makeBcard(id, opts = {}) {
  const c = makeEl('div', {
    cls: ['bcard'],
    attrs: { 'data-card': id, ...(opts.rail ? { 'data-rail': '' } : {}) },
    offsetHeight: opts.height || 360,
  });
  const inner = makeEl('div', { cls: ['bc-in'] });
  const hd = makeEl('div', { cls: ['bc-hd'], offsetHeight: 32 });
  const body = makeEl('div', { cls: ['bc-body'], offsetHeight: (opts.height || 360) - 32 });
  inner.appendChild(hd);
  inner.appendChild(body);
  c.appendChild(inner);
  return c;
}

function makeFreeCanvasWorld(spec, opts = {}) {
  const root = makeEl('root');
  const html = makeEl('html');
  const body = makeEl('body');
  const bcol = makeEl('div', {
    attrs: { id: 'bcol' },
    overflowY: 'auto',
    clientHeight: opts.viewH || 800,
  });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  let toolbar = null;
  if (opts.toolbarH) {
    toolbar = makeEl('div', { cls: ['board-toolbar'], offsetHeight: opts.toolbarH });
    board.appendChild(toolbar);
  }
  const nodes = [];
  for (const s of spec) {
    const n = s.card ? makeBcard(s.card, s) : makeTopic(s.topic, s);
    board.appendChild(n);
    nodes.push(n);
  }
  let moreBtn = null;
  if (opts.closedMore) {
    moreBtn = makeEl('button', {
      cls: ['closed-more'],
      attrs: { 'data-closed-next': '20' },
      offsetHeight: opts.closedMoreH || 40,
    });
    board.appendChild(moreBtn);
  }
  bcol.appendChild(board);
  body.appendChild(bcol);
  html.appendChild(body);
  root.appendChild(html);

  // Track ResizeObserver instances created by dashboard-board-anchor.js.
  const ros = [];
  class FakeRO {
    constructor(cb) {
      this.cb = cb;
      this.observed = new Set();
      ros.push(this);
    }
    observe(n) { this.observed.add(n); }
    unobserve(n) { this.observed.delete(n); }
    disconnect() { this.observed.clear(); }
    fire(entries) { this.cb(entries); }
  }

  let nextTimer = 1;
  const timers = new Map();
  const rafs = [], microtasks = [];
  const flushes = [];
  const store = new Map(Object.entries(opts.store || {}));

  const ctx = {
    window: null,
    location: { pathname: '/s/free/', search: '' },
    doc: {
      activeElement: null,
      elementsFromPoint: () => [], documentElement: html,
      body,
      createElement: tag => makeEl(tag),
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener: () => {},
      dispatchEvent: () => {},
    },
    $: id => (id === 'bcol' ? bcol : id === 'r-board' ? board : null),
    region: name => (name === 'board' ? board : null),
    topicKey: n => (n && n.nodeType === 1 && n.tagName === 'SECTION' && n.classList.contains('topic') ? n.getAttribute('data-topic') : null),
    reducedMotion: () => true,
    boardPending: {},
    boardGuards: () => ctx.anchorVisibleCards().map(c => ctx.topicKey(c)).filter(Boolean),
    boardFlushViewed: force => { flushes.push(!!force); },
    boardSnap: null,
    dialScrubbing: false,
    ResizeObserver: FakeRO,
    MutationObserver: null,
    sessionStorage: {
      getItem: k => (store.has(k) ? store.get(k) : null),
      setItem: (k, v) => store.set(k, String(v)),
      removeItem: k => store.delete(k),
    },
    setTimeout(fn, ms) {
      const id = nextTimer++;
      timers.set(id, { fn, ms });
      return id;
    },
    clearTimeout(id) { timers.delete(id); },
    queueMicrotask(fn) { microtasks.push(fn); },
    requestAnimationFrame(fn) { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame() {},
    getComputedStyle: n => ({ overflowY: n.overflowY || 'visible', paddingTop: '0px' }),
    unmountFrames: () => {},
    mountFrames: () => {},
    mountFramesPaced: () => {},
    readAnswers: () => ({}),
    writeAnswers: () => {},
    frameHeights: () => ({}),
    setFrameHeights: () => {},
    restoreOpen: () => {},
    watchBoard: () => {},
    bandBoard: () => {},
    fmtTimes: () => {},
    sweepOutImgs: () => {},
    indexFrames: () => {},
    mermaid: () => {},
    applySent: () => {},
    wbBindBoard: () => {},
    bindCapsuleNotes: () => {},
    WsCards: {
      toolbar: () => toolbar,
      isDocked: () => false,
      decorate: () => {},
    },
    wbHistory: { capture: () => [], init: () => {}, restore: () => {} },
    Date, Math, Set, Map, Array, Object, String, Number, Infinity, isNaN, parseFloat,
  };
  Object.assign(ctx, opts.extra || {});
  ctx.window = ctx;
  ctx.innerHeight = opts.viewH || 800;
  vm.createContext(ctx);
  vm.runInContext(layoutPhaseSrc + anchorSrc, ctx);
  if (opts.beforeInit) opts.beforeInit(ctx);
  ctx.anchorInit();

  const cardRO = () => ros.find(r => r.observed.size && Array.from(r.observed).some(n => n.classList && (n.classList.contains('topic') || n.classList.contains('bcard')))) || ros[ros.length - 1];
  return {
    ctx, bcol, board, html, nodes, moreBtn, ros, cardRO, timers, rafs, flushes,
    fireIdle() {
      const entries = Array.from(timers.entries());
      timers.clear();
      for (const [, t] of entries) t.fn();
    },
    flushMicrotasks() { while (microtasks.length) microtasks.shift()(); },
    flushRaf() {
      while (microtasks.length) microtasks.shift()();
      while (rafs.length) rafs.shift()();
    },
  };
}


module.exports = { test, assert, vm, readAssetSource, anchorSrc, boardCssSrc, selectionsSrc, overviewSrc, convSrc, cardsSrc, layoutPhaseSrc, streamViewSrc, railSrc, pillSrc, makeEl, makeTopic, makeBcard, makeFreeCanvasWorld };
