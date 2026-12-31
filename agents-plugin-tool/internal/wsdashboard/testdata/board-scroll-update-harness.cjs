'use strict';
// Deterministic browser adapters only. Controller, layout, swap, keyed morph,
// staging, history ownership and frame height batching execute shipped code.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource: source } = require('./asset-source.cjs');
const { makeEl } = require('./board-scroll-stability.test.cjs');

function fn(file, name, pkg = 'wsdashboard') {
  const found = source(pkg, file).match(new RegExp('^  function ' + name + '\\([^\\n]*\\{[\\s\\S]*?^  \\}', 'm'));
  assert.ok(found, 'shipped function ' + name);
  return found[0];
}

// options.originY/clientTop place #bcol's rect and border (the scrollport
// origin); options.boardY offsets the board region inside the scroll content.
function createWorld(count = 24, options = {}) {
  let c, now = 1000, next = 0, top = 0, dirty = true, phase = '', flushes = 0;
  const OY = options.originY || 0, CT = options.clientTop || 0, BY = options.boardY || 0;
  const microtasks = [], frames = new Map(), timers = new Map(), observers = [], mutations = [], events = [];
  const log = [], writes = [], stats = { rect: 0, top: 0, height: 0, dimensions: 0, dom: 0, finalReads: 0, captures: 0, layouts: 0, hydrate: 0 };
  const read = name => { if (dirty) { flushes++; dirty = false; } if (phase === 'applyWrites') stats.finalReads++; log.push('r:' + name); };
  const write = name => { dirty = true; stats.dom++; log.push('w:' + name); };
  function matches(n, selector) {
    return selector.split(',').some(s => {
      s = s.trim();
      const exclude = [...s.matchAll(/:not\(([^)]+)\)/g)].map(m => m[1]);
      s = s.replace(/:not\([^)]+\)/g, '');
      if (exclude.some(s => matches(n, s))) return false;
      if (s.includes('>')) { const p = s.split(/\s*>\s*/); return matches(n, p.pop()) && n.parentElement && matches(n.parentElement, p.join('>')); }
      if (/\s/.test(s)) { const p = s.split(/\s+/), leaf = p.pop(); return matches(n, leaf) && !!n.parentElement?.closest(p.join(' ')); }
      const tag = s.match(/^[\w-]+/);
      if (tag && n.tagName !== tag[0].toUpperCase()) return false;
      if (s === '*') return true;
      for (const m of s.matchAll(/([.#])([\w-]+)|\[([\w-]+)(?:(\^?=)["']?([^\]"']*)["']?)?\]/g)) {
        if (m[1] === '.' && !n.classList.contains(m[2])) return false;
        if (m[1] === '#' && n.id !== m[2]) return false;
        if (m[3]) {
          const v = n.getAttribute(m[3]);
          if (v === null || m[4] === '=' && v !== m[5] || m[4] === '^=' && !v.startsWith(m[5])) return false;
        }
      }
      return !!s;
    });
  }
  function el(tag, opts = {}) {
    const n = makeEl(tag, opts);
    n.h = opts.offsetHeight || 0; n.oy = opts.overflowY || 'visible'; n.ownTop = opts.scrollTop || 0; n.viewH = opts.clientHeight || 0; n.scrollH = 0;
    n.matches = s => matches(n, s);
    n.querySelectorAll = s => { const out = []; const walk = p => { for (const ch of p.children) { if (matches(ch, s)) out.push(ch); walk(ch); } }; walk(n); return out; };
    n.querySelector = s => n.querySelectorAll(s)[0] || null;
    n.focus = () => { document.activeElement = n; };
    n.remove = () => n.parentNode?.removeChild(n);
    n.replaceChildren = (...children) => {
      while (n.firstChild) n.removeChild(n.firstChild);
      for (const child of children) n.appendChild(child);
    };
    n.replaceWith = other => { const p = n.parentNode; p.insertBefore(other, n); p.removeChild(n); };
    n.replaceChild = (a, b) => { n.insertBefore(a, b); n.removeChild(b); return b; };
    n.moveBefore = (a, b) => n.insertBefore(a, b);
    n.toggleAttribute = (k, on) => { if (on ?? !n.hasAttribute(k)) n.setAttribute(k, ''); else n.removeAttribute(k); };
    for (const method of ['appendChild', 'insertBefore', 'removeChild', 'setAttribute', 'removeAttribute']) {
      const original = n[method]; n[method] = (...args) => { write((n.id || tag) + ':' + method); return original(...args); };
    }
    for (const method of ['setProperty', 'removeProperty']) {
      const original = n.style[method]; n.style[method] = (...args) => { write((n.id || tag) + ':style:' + method); return original(...args); };
    }
    n.style = new Proxy(n.style, { set(obj, k, v) { if (obj[k] !== v) write((n.id || tag) + ':style:' + k); obj[k] = v; return true; } });
    function height() {
      if (n.oy === 'auto' && n.viewH > 0) return n.viewH;
      if (n.tagName === 'IFRAME') return parseFloat(n.style.height) || n.h;
      return n.h + n.children.reduce((sum, ch) => sum + (ch.hidden || ch.classList.contains('doc-frame-next') ? 0 : ch.actualHeight()), 0);
    }
    n.actualHeight = height;
    n.actualY = () => {
      if (n === bcol || n === root || n === body || n === board) return 0;
      if (!n.parentNode) return 0;
      if (n.parentNode === board || n.style.top && n.matches('section.topic[data-topic], .bcard[data-card]')) return parseFloat(n.style.top) || 0;
      let y = n.parentNode.actualY() - n.parentNode.ownTop;
      for (const ch of n.parentNode.children) { if (ch === n) break; if (!ch.hidden && !ch.classList.contains('doc-frame-next')) y += ch.actualHeight(); }
      return y;
    };
    n.getBoundingClientRect = () => { read((n.id || tag) + ':rect'); stats.rect++; const h = n === bcol ? 800 : height(), y = n.actualY() + (board.contains(n) ? OY + CT + BY - top : 0); return { x: 0, y, top: y, bottom: y + h, left: 0, right: 1000, width: 1000, height: h }; };
    n.checkVisibility = () => { read((n.id || tag) + ':visibility'); for (let p = n; p; p = p.parentNode) if (p.hidden || p.style.display === 'none' || p !== n && p.tagName === 'DETAILS' && !p.open || p.getAttribute('data-wb-offwindow') === 'hidden' || p.getAttribute('data-wb-offwindow') === 'parked') return false; return n.isConnected; };
    n.getClientRects = () => { read((n.id || tag) + ':rects'); return n.checkVisibility() ? [n.getBoundingClientRect()] : []; };
    Object.defineProperties(n, {
      offsetHeight: { get() { read((n.id || tag) + ':height'); stats.height++; return height(); }, set(v) { n.h = v; write(tag + ':height'); } },
      clientHeight: { get() { read(tag + ':clientHeight'); stats.dimensions++; return n.viewH; }, set(v) { n.viewH = v; } },
      clientWidth: { get() { read(tag + ':clientWidth'); stats.dimensions++; return 1000; } },
      scrollHeight: { configurable: true, get() { read(tag + ':scrollHeight'); stats.dimensions++; return n.scrollH; }, set(v) { n.scrollH = v; } },
      offsetWidth: { get() { read(tag + ':width'); return 1000; } },
      offsetTop: { get() { read(tag + ':offsetTop'); return n.actualY(); } },
      scrollTop: { configurable: true, get() { read(tag + ':scrollTop'); return n.ownTop; }, set(v) { n.ownTop = v; log.push('inner:' + v); } },
      innerHTML: { get() { return n.children.map(ch => ch.outerHTML).join(''); }, set(v) { while (n.firstChild) n.removeChild(n.firstChild); const f = parse(v); while (f.firstChild) n.appendChild(f.firstChild); } },
      outerHTML: { get() { return '<' + tag + (n.h ? ' data-fixture-h="' + n.h + '"' : '') + (n.className && !n.hasAttribute('class') ? ' class="' + n.className + '"' : '') + n.attributes.map(a => ' ' + a.name + '="' + a.value + '"').join('') + '>' + n.innerHTML + '</' + tag + '>'; } },
    });
    n.scrollTo = o => { n.scrollTop = o.top; };
    n.cloneNode = deep => { const a = el(tag, { attrs: Object.fromEntries(n.attributes.map(x => [x.name, x.value])), cls: n.className.split(' ').filter(Boolean), offsetHeight: n.h, overflowY: n.oy }); Object.assign(a.style, n.style); if (deep) for (const ch of n.children) a.appendChild(ch.cloneNode(true)); return a; };
    return n;
  }
  function parse(html) {
    const f = el('fragment'), stack = [f];
    for (const m of html.matchAll(/<\/?([\w-]+)([^>]*)>/g)) {
      if (m[0][1] === '/') { stack.pop(); continue; }
      const attrs = Object.fromEntries([...m[2].matchAll(/([\w-]+)(?:="([^"]*)")?/g)].map(a => [a[1], a[2] || '']));
      const n = el(m[1], { attrs, cls: (attrs.class || '').split(' ').filter(Boolean), offsetHeight: Number(attrs['data-fixture-h']) || 0 });
      stack.at(-1).appendChild(n); if (!['img', 'input', 'br'].includes(m[1])) stack.push(n);
    }
    return f;
  }
  const root = el('root'), html = el('html'), body = el('body');
  const bcol = el('div', { attrs: { id: 'bcol' }, clientHeight: 800, overflowY: 'auto' });
  const board = el('div', { attrs: { id: 'r-board', 'data-region': 'board', 'data-h': 'initial' } });
  root.appendChild(html); html.appendChild(body); body.appendChild(bcol); bcol.appendChild(board);
  const contentH = () => BY + (parseFloat(board.style.minHeight) || 100000);
  Object.defineProperty(bcol, 'scrollTop', { get() { stats.top++; read('outer:top'); return top; }, set(v) { top = Math.max(0, Math.min(Math.max(0, contentH() - 800), v)); writes.push({ top, wanted: v, phase, why: c?.BoardScroll?.last }); log.push('outer:' + top); } });
  Object.defineProperty(bcol, 'scrollHeight', { get() { read('outer:scrollHeight'); return Math.max(800, contentH()); } });
  bcol.clientTop = CT;
  bcol.getBoundingClientRect = () => { read('outer:rect'); stats.rect++; return { top: OY, bottom: OY + 800, left: 0, right: 1000, width: 1000, height: 800 }; };
  bcol.scrollTo = o => { events.push(['scrollTo', o.top, o.behavior]); if (o.behavior !== 'smooth') bcol.scrollTop = o.top; };
  function card(key, widget = false, rev = 'r1') {
    const n = el(widget ? 'div' : 'section', { cls: [widget ? 'bcard' : 'topic'], attrs: widget ? { 'data-card': key, id: 'widget-' + key } : { 'data-topic': key, 'data-th': rev, id: 'topic-' + key }, offsetHeight: options.cardHeight ? options.cardHeight - 280 : 60 });
    const content = el('div', { cls: ['tbody'] });
    content.appendChild(el('div', { attrs: { 'data-before': key }, offsetHeight: 80 }));
    content.appendChild(el('p', { cls: ['wb-entry'], attrs: { id: 'read-' + key, 'data-entry': 'entry-' + key, 'data-key': 'panel-' + key, 'data-doc-key': 'doc-' + key, 'data-revision': rev }, offsetHeight: 40 }));
    content.appendChild(el('div', { attrs: { 'data-after': key }, offsetHeight: 160 }));
    n.appendChild(content); return n;
  }
  const nodes = Array.from({ length: count }, (_, i) => card('t' + i, options.widgets)); nodes.forEach(n => board.appendChild(n));
  const listeners = new Map();
  const listen = (type, f) => { if (!listeners.has(type)) listeners.set(type, new Set()); listeners.get(type).add(f); };
  class RO { constructor(cb) { this.cb = cb; this.targets = new Set(); observers.push(this); } observe(n) { this.targets.add(n); } unobserve(n) { this.targets.delete(n); } disconnect() { this.targets.clear(); } }
  class MO { constructor(cb) { this.cb = cb; this.targets = new Map(); mutations.push(this); } observe(n, opts) { this.targets.set(n, opts); } disconnect() { this.targets.clear(); } takeRecords() { return []; } }
  const document = { body, documentElement: html, scrollingElement: html, activeElement: body,
    createElement: el, createDocumentFragment: () => el('fragment'), getElementById: id => html.querySelector('#' + id),
    querySelector: s => html.querySelector(s), querySelectorAll: s => html.querySelectorAll(s), contains: n => html.contains(n),
    addEventListener: listen, removeEventListener(t, f) { listeners.get(t)?.delete(f); }, elementFromPoint: () => c?.anchorCurrent()?.querySelector('p'),
    // Chromium's hit test over the fixture geometry, innermost first; not a counted layout read.
    elementsFromPoint(x, y) {
      const out = [], drawn = n => !n.hidden && !['hidden', 'parked'].includes(n.getAttribute('data-wb-offwindow')) && !n.classList.contains('doc-frame-next');
      const visit = n => {
        for (const ch of n.children) if (drawn(ch)) visit(ch);
        const t = n.actualY() + OY + CT + BY - top;
        if (n !== board && t <= y && y < t + n.actualHeight()) out.push(n);
      };
      visit(board);
      return out;
    },
  };
  c = { queueMicrotask(fn) { microtasks.push(fn); }, console, document, doc: document, root: html, location: { pathname: '/s/x', search: '', hash: '' }, innerHeight: 800,
    CSS: { escape: value => String(value).replace(/[^a-zA-Z0-9_-]/g, ch => "\\" + ch) },
    Date: { now: () => now }, performance: { now: () => now }, setTimeout(f, ms = 0) { timers.set(++next, { f, at: now + ms }); return next; }, clearTimeout: id => timers.delete(id),
    requestAnimationFrame(f) { frames.set(++next, f); return next; }, cancelAnimationFrame: id => frames.delete(id),
    addEventListener: listen, removeEventListener(t, f) { listeners.get(t)?.delete(f); }, ResizeObserver: RO, MutationObserver: MO,
    getComputedStyle(n) { read((n.id || n.tagName) + ':style'); return { overflowY: n.oy, position: n.style.position || 'static', display: n.hidden ? 'none' : 'block', paddingTop: '0px', marginTop: '0px' }; },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} }, matchMedia: () => ({ matches: true, addEventListener() {} }),
    $: id => document.getElementById(id), q: (s, box = document) => [...box.querySelectorAll(s)], region: name => name === 'board' ? board : name === 'aux' ? aux : null,
    live: false, worktree: false, mode: 'live', rid: 'x', framed: false, shHidden: false, deferred: null, boardDragHeld: null, boardOverviewHeld: null,
    boardJsonActive: false, boardReturnTimer: 0, dialScrubbing: false, ctext: null, mpend: null, TAB: {}, TL_REGIONS: {},
    editing: () => false, docHidden: () => false, frag: parse, scrollState: () => [], restoreScroll() {}, readAnswers: () => ({}), writeAnswers() {}, boardChoiceResetNotice() {}, queueDraft() {}, frameHeights: () => ({}), setFrameHeights() {},
    boardRead: f => f(board), captureBoardHistory: () => [], boardBoxes: () => [board], boardReturnApply() {}, pageHidden: () => false,
    pendingRegions: new Map(), queueRegionApply(ev) { c.queueMicrotask(() => c.applyRegions([ev])); },
    canForceResyncBoard: () => true, boardResyncInFlight: () => false,
    connect(fresh) { events.push(['snapshot', fresh]); },
    boardJsonEditorTarget: n => !!n?.closest?.('section.topic[data-topic]'),
    restoreOpen() {}, fmtTimes() {}, sweepOutImgs() {}, bandBoard() {}, bindCapsuleNotes() {}, applySent() {}, syncChips() {}, syncSpinnerPhases() {}, mermaid() {}, math() {},
    convoFrameHeights() {}, routerFrameHeights() {}, convoFrame: () => false, routerFrame: () => false, inBoard: n => board.contains(n), postTheme() {}, postDoc() {}, wsT: s => s, num: Number,
  };
  c.window = c;
  c.sessionRaf = c.requestAnimationFrame;
  const aux = el('div', { attrs: { id: 'r-aux' } }); body.appendChild(aux);
  c.onSessionReset = () => {};
  c.onSessionBoot = () => {};
  vm.createContext(c);
  vm.runInContext([
    fn('dashboard.js', 'boardCanonicalItem'),
    fn('dashboard.js', 'boardChoiceResets'),
  ].join('\n'), c);
  function load(file, pkg = 'wsdashboard') { vm.runInContext(source(pkg, file), c, { filename: file }); }
  load('../../wswhiteboard/assets/layout-phase.js');
  const lpRun = c.lpRun; c.lpRun = (list, op, timed) => { const prev = phase; phase = op; try { return lpRun(list, op, timed); } finally { phase = prev; } };
  for (const file of ['dashboard-stream-input.js', 'dashboard-board-virtual.js', 'dashboard-board-gesture.js', 'dashboard-board-free-canvas.js', 'dashboard-board-scroll.js', 'dashboard-board-anchor.js', 'dashboard-board.js', 'dashboard-board-staging.js', 'dashboard-board-sheetkeep.js', 'dashboard-frame-cap.js', 'dashboard-frames.js']) load(file);
  load('stream-view.js', 'wswhiteboard');
  c.kit = c.viewKit(c);
  const history = { ...c.kit, init() {}, restore() {}, capture: () => [], prepare() {}, refreshImages() {} };
  c.wbHistory = history;
  vm.runInContext(fn('cards-toolbar.js', 'settle'), c);
  c.WsCards = { syncTopicCounts() {}, toolbar: () => null, isDocked: n => !!n?.closest('.gal-pbody'), docked: () => [], dragging: () => false, decorate() {},
    weave: want => ({ board: want, pins: [] }), settle: (n, p) => c.settle(n, p.board, node => !!p.fixed?.has(node)),
  };
  c.anchorInit();
  // Keep frame mounting out of this offline DOM adapter. Height messages and
  // frame batching remain shipped; live frame documents belong to Chromium.
  c.mountFrames = () => {}; c.mountFramesPaced = () => {}; c.unmountFrames = () => {};
  const morph = c.morphBoard; c.morphBoard = (...args) => { log.push('morph'); return morph(...args); };
  const layout = c.BoardViewport.flush; c.BoardViewport.flush = (...args) => { stats.layouts++; log.push('layout'); return layout(...args); };
  const begin = c.BoardScroll.beginUpdate; c.BoardScroll.beginUpdate = (...args) => { log.push('begin:' + args[0]); return begin(...args); };
  const capture = c.boardReadingCapture; c.boardReadingCapture = (...args) => { stats.captures++; log.push('capture'); return capture(...args); };
  const hydrate = c.virtualHydrate; c.virtualHydrate = (...args) => { stats.hydrate++; return hydrate(...args); };
  function tick() { while (microtasks.length) microtasks.shift()(); const todo = [...frames.values()]; frames.clear(); for (const f of todo) f(now); }
  function drain(limit = 12) { let n = 0; while ((frames.size || microtasks.length) && n < limit) { tick(); n++; } assert.equal(frames.size, 0, 'finite frame settlement'); return n; }
  function advance(ms) { const end = now + ms; let n = 0; for (;;) { const due = [...timers].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0]; if (!due) break; assert.ok(n++ < 100, 'finite timers'); timers.delete(due[0]); now = due[1].at; due[1].f(); } now = end; }
  function fire(type, data = {}, target = bcol) { const e = { type, target, ...data }; for (let n = target; n; n = type === 'load' ? n.parentNode : null) for (const f of [...(n.listeners?.get(type) || [])]) f(e); for (const f of [...(listeners.get(type) || [])]) f(e); }
  function resetStats() { for (const key of Object.keys(stats)) stats[key] = 0; log.length = writes.length = 0; flushes = 0; dirty = true; }
  function select(i = 3, opt = {}) { c.WsBoardAnchor.select(c.anchorCards()[i], { smooth: false, ...opt }); drain(); advance(1600); drain(); resetStats(); return c.anchorCards()[i]; }
  // A board node's offset below the scrollport origin (#bcol rect top + clientTop).
  function offset(n) { return n.actualY() + BY - top; }
  function resize(n) { const entry = { target: n, borderBoxSize: [{ blockSize: n.actualHeight() }], contentRect: { height: n.actualHeight() } }; for (const o of observers) if (o.targets.has(n)) o.cb([entry]); }
  function notify(n, kind = 'mutation') { if (kind === 'load') { fire('load', {}, n); return; } for (const o of mutations) if ([...o.targets].some(([t, opt]) => t === n || opt.subtree && t.contains(n))) o.cb([{ target: n, type: 'childList', addedNodes: [], removedNodes: [] }]); }
  function input(revs = {}, order = c.anchorCards().map(n => c.topicKey(n)).filter(k => k !== null)) {
    const topics = Object.create(null); for (const key of order) topics[key] = revs[key] || c.boardLatest?.html?.topics[key] || board.querySelector('[data-topic="' + key + '"]').cloneNode(true);
    return { topics, order: [...order], before: [], after: [] };
  }
  function swap(nextInput, hash = 'h' + (++next)) { c.swap('board', hash, nextInput); return hash; }
  function frame(n, key = 'doc:' + (++next)) { const f = el('iframe', { cls: ['doc-frame'], attrs: { 'data-doc-key': key, 'data-doc': key } }); f.style.height = '40px'; f.contentWindow = {}; n.appendChild(f); c.frameWins.set(f.contentWindow, f); return f; }
  function height(f, h, data = {}) { fire('message', { source: f.contentWindow, data: { wbDoc: 'height', docKey: f.getAttribute('data-doc-key'), height: h, ...data } }, c); }
  drain(); advance(1600); drain(); resetStats();
  return { c, board, bcol, nodes, html, body, aux, el, createCard: card, frames, timers, observers, mutations, stats, log, writes, events, tick, drain, advance, fire, resize, notify, input, swap, frame, height, select, offset, resetStats,
    native(v) { top = v; fire('scroll'); }, get top() { return top; }, get flushes() { return flushes; }, get now() { return now; },
  };
}
module.exports = { createWorld, fn };
