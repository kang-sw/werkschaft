// Offline contracts for the Main Board card anchor: shipped dashboard-board-anchor.js,
// dashboard-board.js and dashboard-frames.js functions in node:vm over a fake DOM.
// The fake swap models only DOM replacement; staging, settling, apply and home are shipped.
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const G = require('../assets/gallery.js');
const anchorSrc = [
  'wb/layout-phase.js',
  'dashboard-board-virtual.js',
  'dashboard-board-gesture.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const cssSrc = readAssetSource('wsdashboard', 'dashboard-board.css');
const railSrc = readAssetSource('wswhiteboard', 'rail.js');
const boardSrc = [
  'dashboard-board.js',
  'dashboard-board-mount.js',
  'dashboard-board-export.js',
  'dashboard-board-staging.js', 'dashboard-board-sheetkeep.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const framesSrc = readAssetSource('wsdashboard', 'dashboard-frames.js');
function funcs(source, names) {
  return names.map(name => {
    const found = source.match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
    assert.ok(found, 'missing shipped function ' + name);
    return found[0];
  }).join('');
}
function vars(source, names) {
  return names.map(name => {
    const found = source.match(new RegExp('\\n  var ' + name + '\\b[^\\n]*\\n'));
    assert.ok(found, 'missing shipped var ' + name);
    return found[0];
  }).join('');
}
const shipped = anchorSrc + '\n' +
  vars(boardSrc, ['boardSeen', 'boardOwn', 'boardChanges', 'boardPaged', 'boardUserCloses']) +
  funcs(boardSrc, ['topicKey', 'topicSeen', 'boardKeep', 'boardWithSnap', 'boardExposed', 'boardLivePanels', 'boardPanelNodes', 'boardPanelKey', 'boardPanelMap',
    'boardFullscreenPanel', 'boardRenderBlockers', 'boardRecordPending', 'boardOwnerSnapshot', 'boardClosePrune', 'boardAdmitUserCloses', 'boardStageInput', 'boardGuards', 'boardStageSnap', 'boardPendingNames', 'boardPendingBadge',
    'boardSwapIsolated', 'boardApplyPending', 'boardBeforeNavigate', 'boardApplied', 'boardFlash', 'boardHome', 'boardFlushViewed', 'boardScheduleFlushViewed', 'boardSelectionReleased']) +
  vars(readAssetSource('wsdashboard', 'dashboard-frame-cap.js'), ['boardLandingGuard']) +
  funcs(readAssetSource('wsdashboard', 'dashboard-frame-cap.js'), ['boardLandingRelease', 'boardLandingDrain', 'boardLandingRetire', 'boardLandingMeasured']) +
  vars(framesSrc, ['frameSizes']) + funcs(framesSrc, ['queueFrameHeight', 'applyFrameHeights']);

function simple(n, s) {
  s = s.trim();
  if (!s || /[\s>+~:]/.test(s) || s === '*') return false;
  const m = s.match(/^([a-z0-9]*)((?:[.#][\w-]+|\[[\w-]+\])*)$/i);
  if (!m) return false;
  if (m[1] && n.tagName !== m[1].toUpperCase()) return false;
  return (m[2].match(/[.#][\w-]+|\[[\w-]+\]/g) || []).every(t => t[0] === '.' ? n.cls.has(t.slice(1)) : t[0] === '#' ? n.attrs.id === t.slice(1) : n.hasAttribute(t.slice(1, -1)));
}
const matches = (n, sel) => sel.split(',').some(s => simple(n, s));

// world builds a fake board, loads the shipped functions and counts reads.
function world(spec, opt = {}) {
  const D = { rect: { outer: 0, cur: 0, other: 0 }, top: { outer: 0, cur: 0, other: 0 }, vis: 0, style: 0, ops: 0, into: 0, scrollTo: 0, keep: [], rendered: [] };
  const clone = () => ({ rect: Object.assign({}, D.rect), top: Object.assign({}, D.top), vis: 0, style: 0, ops: 0, into: 0, scrollTo: 0, keep: [], rendered: [] });
  const C = { d: clone(), reset() { this.d = clone(); } };
  let c, bcol, html;
  const kind = n => (n === bcol || n === html) ? 'outer' : (c.anchorLast && (n === c.anchorLast || c.anchorLast.contains(n))) ? 'cur' : 'other';
  class El {
    constructor(tag, o = {}) {
      this.tagName = tag.toUpperCase(); this.nodeType = 1; this.children = []; this.parentNode = null; this.attrs = Object.assign({}, o.attrs);
      this.cls = new Set(o.cls || []); this.hidden = !!o.hidden; this.name = o.name || tag; this.listeners = {}; this.st = 0;
      this.scrollHeight = 0; this.clientHeight = 0; this.clientWidth = 800; this.clientTop = 0; this.disabled = false;
      this.props = new Map();
      this.style = {
        setProperty: (k, v) => { C.d.ops++; this.props.set(k, String(v)); },
        getPropertyValue: k => this.props.get(k) || '',
      };
      const self = this;
      this.classList = { contains: k => self.cls.has(k), add: k => self.cls.add(k), remove: k => self.cls.delete(k), toggle() {} };
    }
    get isConnected() { let n = this; while (n.parentNode) n = n.parentNode; return n === c.root; }
    get id() { return this.attrs.id; }
    get firstChild() { return this.children[0] || null; }
    get firstElementChild() { return this.children[0] || null; }
    get scrollTop() { C.d.top[kind(this)]++; return this.st; }
    set scrollTop(v) { this.st = v; }
    get outerHTML() { return this.attrs['data-th'] || this.name; }
    hasAttribute(k) { return k in this.attrs; }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    setAttribute(k, v) { C.d.ops++; this.attrs[k] = String(v); }
    removeAttribute(k) { C.d.ops++; delete this.attrs[k]; }
    detach() { if (this.parentNode) { this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); this.parentNode = null; } }
    appendChild(n) { C.d.ops++; n.detach(); n.parentNode = this; this.children.push(n); return n; }
    insertBefore(n, ref) { C.d.ops++; n.detach(); n.parentNode = this; const i = ref ? this.children.indexOf(ref) : -1; if (i < 0) this.children.push(n); else this.children.splice(i, 0, n); return n; }
    remove() { C.d.ops++; this.detach(); }
    replaceWith(n) { C.d.ops++; const p = this.parentNode, i = p.children.indexOf(this); n.detach(); this.detach(); n.parentNode = p; p.children.splice(i, 0, n); }
    contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
    closest(sel) { for (let n = this; n; n = n.parentNode) if (matches(n, sel)) return n; return null; }
    querySelector(sel) { for (const ch of this.children) { if (matches(ch, sel)) return ch; const r = ch.querySelector(sel); if (r) return r; } return null; }
    addEventListener(t, fn) { this.listeners[t] = fn; }
    scrollIntoView() { C.d.into++; }
    scrollTo(o) { C.d.scrollTo++; if (o && typeof o.top === 'number') this.st = o.top; }
    getBoundingClientRect() { C.d.rect[kind(this)]++; return { top: 0, bottom: 600, left: 0, right: 800, height: 600, width: 800 }; }
    getClientRects() { return [this.getBoundingClientRect()]; }
    checkVisibility() { C.d.vis++; return true; }
    get nextSibling() { const p = this.parentNode; if (!p) return null; const i = p.children.indexOf(this); return i >= 0 ? p.children[i + 1] || null : null; }
  }
    const topic = (k, rev) => {
    const n = new El('section', { cls: ['topic'], attrs: { 'data-topic': k, 'data-th': rev || 'r1', 'data-rail': '1' }, name: 't:' + k });
    const body = new El('div', { cls: ['tbody'], name: 'body:' + k }), f = new El('iframe', { name: 'frame:' + k });
    f.style.height = '40px'; body.appendChild(f); n.appendChild(body);
    n.appendChild(new El('div', { cls: ['entry-panel'], attrs: { id: 'p-' + k, 'data-th': rev || 'r1' }, name: 'panel:' + k }));
    return n;
  };
  const card = id => new El('div', { cls: ['bcard'], attrs: { 'data-card': id }, name: 'c:' + id });
  const root = new El('root'); html = new El('html', { name: 'html' });
  bcol = new El('div', { name: 'bcol' });
  const board = new El('div', { attrs: { id: 'r-board' }, name: 'board' });
  const bar = new El('div', { name: 'bar' }), tools = new El('div', { cls: ['board-tools'] });
  const gallery = new El('div', { name: 'gallery' });
  bar.appendChild(tools); root.appendChild(html); root.appendChild(bcol); bcol.appendChild(board); root.appendChild(gallery);
  function build(list, parent) {
    list.forEach(s => {
      let n;
      if (s.t) n = topic(s.t, s.rev);
      else if (s.c) n = card(s.c);
      else { n = new El('div', { cls: ['closed-page'], name: 'closed' }); build(s.closed, n); }
      if (s.filtered) n.attrs['data-state-filtered'] = '';
      if (s.hidden) n.hidden = true;
      (s.docked ? gallery : parent).appendChild(n);
    });
  }
  build(spec, board);
  const store = new Map(Object.entries(opt.store || {}));
  const clock = { now: 1000 };
  function walk(box, f) { box.children.forEach(n => { if (n.cls.has('closed-page')) walk(n, f); else f(n); }); }
  const spy = {
    snapshot: () => ({ rendered: n => { C.d.rendered.push(n); return true; }, scroller: n => n.closest('.tbody') || n, visible: () => true }),
    own() {}, rendered: n => { C.d.rendered.push(n); return true; },
    keep: (n, o) => { C.d.keep.push(n); return { scroller: (o && o.scroller) || n, apply() {}, end() {} }; },
  };
  const g = {
    console, Map, Set, WeakMap, WeakSet, location: { pathname: '/s/x', search: '' }, Date: { now: () => clock.now },
    window: { sessionStorage: { getItem: k => store.has(k) ? store.get(k) : null, setItem: (k, v) => store.set(k, v), removeItem: k => store.delete(k) },
      WsGallery: G, WsCards: { toolbar: () => bar }, wbPill: { update() {} }, wbHistory: opt.history ? spy : undefined },
    doc: { body: new El('body'), elementsFromPoint: () => [], documentElement: html, scrollingElement: html, activeElement: null, createElement: t => new El(t), addEventListener() {} },
    region: n => n === 'board' ? board : null, $: id => id === 'bcol' ? bcol : null,
    q: (s, box) => {
      const parts = s.split(',').map(p => p.trim().replace(/:not([^)]*)/, '')), out = [];
      (function w(n) { n.children.forEach(ch => { if (parts.some(p => simple(ch, p))) out.push(ch); w(ch); }); })(box);
      return out;
    },
    boardQ: () => [],
    boardBoxes: () => [board], editing: () => false, reducedMotion: () => true, wsT: s => s, setTimeout() { return 1; }, clearTimeout() {}, postTheme() {}, convoFrameHeights() {}, routerFrameHeights() {}, shHidden: false, deferred: null, boardDragHeld: null, boardOverviewHeld: null, heldSwap: null, raf: [],
    queueMicrotask(fn) { g.raf.push(fn); },
    requestAnimationFrame(fn) { g.raf.push(fn); return fn; },
    cancelAnimationFrame(fn) { const i = g.raf.indexOf(fn); if (i >= 0) g.raf.splice(i, 1); },
    getComputedStyle: n => { C.d.style++; return { overflowY: n.overflowY || 'visible', paddingTop: '0px' }; },
    applyBoard(staged) {
      staged.order.forEach(k => {
        let live = null; walk(board, n => { if (n.attrs['data-topic'] === k) live = n; });
        const src = staged.topics[k];
        if (live && src && live.attrs['data-th'] !== src.attrs['data-th']) { live.replaceWith(topic(k, src.attrs['data-th'])); }
      });
    },
    boardJsonActive: false,
    prepareSwap(...args) {
      const apply = () => { c.swap(...args); return true; };
      apply.dispose = () => {};
      return apply;
    },
    swap(name, hash, h) {
      if (g.boardDragHeld) { g.heldSwap = { hash, html: h }; return; }
      c.boardOffered = !c.boardLatest || c.boardLatest.hash !== hash ? { hash, previous: c.boardLatest ? c.boardLatest.html : c.boardRendered, input: h } : null;
      c.boardLatest = { hash, html: h };
      const staged = c.boardStageInput(h), before = c.anchorCards(), kept = c.boardKeep();
      g.applyBoard(staged);
      c.anchorSettle(before);
      if (kept) { kept.h.apply(); kept.h.end(); }
      c.boardRecordPending(); c.boardPendingBadge(); c.boardApplied();
    },
  };
  Object.assign(g.window, { requestAnimationFrame: g.requestAnimationFrame, cancelAnimationFrame: g.cancelAnimationFrame });
  c = vm.createContext(g);
  c.root = root;
  vm.runInContext(shipped, c);
  c.BoardViewport.bind(bcol);
  const srcs = {};
  walk(board, n => { if (n.attrs['data-topic'] !== undefined) srcs[n.attrs['data-topic']] = topic(n.attrs['data-topic'], n.attrs['data-th']); });
  c.boardRendered = { topics: srcs, order: Object.keys(srcs) }; c.boardLatest = { hash: 'h0', html: c.boardRendered };
  C.reset();
  let seq = 0;
  const w = {
    c, g, C, topic, card, board, bcol, bar, store, clock,
    node: key => { let r = null; walk(board, n => { if ((n.attrs['data-topic'] !== undefined ? 't:' + n.attrs['data-topic'] : n.attrs['data-card'] !== undefined ? 'c:' + n.attrs['data-card'] : null) === key) r = n; }); return r; },
    keys: () => Array.from(c.anchorCards(), c.anchorId),
    cur: () => c.BoardViewport.selectedKey() || (c.BoardViewport.reading() && c.BoardViewport.reading().key) || null,
    // update a set of topic revisions; the result has the shape the stream hands swap
    update(revs) {
      const topics = Object.assign({}, c.boardLatest.html.topics);
      Object.keys(revs).forEach(k => { topics[k] = topic(k, revs[k]); });
      c.swap('board', 'h' + (++seq), { topics, order: c.boardLatest.html.order.slice() });
    },
    select: key => c.anchorSelect(w.node(key), { still: true }),
  };
  return w;
}
const T = n => ({ t: n }), Cd = n => ({ c: n });

test('order: stacked cards across topics and unpinned cards, closed pages in place, filtered ones out', () => {
  const w = world([T('A'), Cd('u1'), T('B'), { closed: [T('C'), { closed: [Cd('u2'), T('D')] }] }, { t: 'E', filtered: true }, { t: 'F', hidden: true }, { c: 'u3', filtered: true }, { t: 'G', docked: true }, Cd('u4')]);
  assert.deepEqual(w.keys(), ['t:A', 'c:u1', 't:B', 't:C', 'c:u2', 't:D', 'c:u4']);
});

test('key retention across insertion and reorder; replaced node keeps the key', () => {
  const w = world([T('A'), T('B'), T('C')]);
  w.select('t:B');
  const b = w.node('t:B');
  w.board.insertBefore(w.card('new'), b); w.c.anchorSettle(null);
  assert.equal(w.cur(), 't:B'); assert.ok(b.hasAttribute('data-current'));
  w.board.appendChild(b); w.c.anchorSettle(null);
  assert.equal(w.cur(), 't:B'); assert.equal(w.c.anchorCurrent(), b);
  const nb = w.topic('B', 'r2'); b.replaceWith(nb); w.c.anchorSettle(null);
  assert.equal(w.cur(), 't:B'); assert.ok(nb.hasAttribute('data-current')); assert.ok(!b.hasAttribute('data-current'));
});

test('removal of the current card falls back to the next card, else the previous', () => {
  let w = world([T('A'), T('B'), Cd('u'), T('C')]);
  w.select('t:B');
  let before = w.c.anchorCards(); w.node('t:B').remove(); w.c.anchorSettle(before);
  assert.equal(w.cur(), 'c:u');
  before = w.c.anchorCards(); w.node('c:u').remove(); w.node('t:C').remove(); w.c.anchorSettle(before);
  assert.equal(w.cur(), 't:A', 'no next card left: the previous one');
  w = world([T('A'), T('B'), T('C')]); w.select('t:B');
  before = w.c.anchorCards(); w.node('t:B').hidden = true; w.c.anchorSettle(before);
  assert.equal(w.cur(), 't:C', 'a card that leaves the order (hidden) hands over too');
});

test('Designated-Y free-canvas board: no snap-deck slot height caps or wheel interception, split off-window CSS, Overview overrides, and no .board-step buttons or i18n keys', () => {
  assert.doesNotMatch(cssSrc, /scroll-snap-type\s*:/);
  assert.doesNotMatch(cssSrc, /scroll-snap-align\s*:/);
  assert.doesNotMatch(cssSrc, /scroll-snap-stop\s*:/);
  assert.doesNotMatch(cssSrc, /--board-slot-h/);
  assert.doesNotMatch(cssSrc, /overscroll-behavior-y:\s*contain/);
  assert.doesNotMatch(cssSrc, /:not\(\[data-max\]\)[^>]*>\s*\.bc-in\s*>\s*\.bc-body[^}]*height:\s*auto\s*!important/);
  assert.doesNotMatch(cssSrc, /:has\([^)]*\.entry-panel\[data-max\]\)/);
  assert.match(cssSrc, /#bcol\[data-board-free\]/);
  assert.match(cssSrc, /#bcol\[data-board-free\] \.r-board :is\([^{}]+\):not\(\[data-max\]\)\s*\{[^}]*contain:\s*style;/);
  assert.match(cssSrc, /\[data-has-panel-max\]/);
  assert.match(cssSrc, /\[data-wb-offwindow="hidden"\]:not\(\[data-max\]\)/);
  assert.match(cssSrc, /\[data-wb-offwindow="parked"\]:not\(\[data-max\]\)/);
  assert.doesNotMatch(cssSrc, /:root\[data-overview\]\s+\.r-board/);
  const ovCssSrc = readAssetSource('wsdashboard', 'dashboard-overview.css');
  assert.match(ovCssSrc, /\.d-ov-layer/);
  assert.match(ovCssSrc, /\.overview-preview-stage/);
  assert.doesNotMatch(cssSrc, /scroll-padding-top:/);
  assert.doesNotMatch(cssSrc, /\.board-step\b/);
  assert.match(anchorSrc, /addEventListener\(ev, fn, \{ passive: true \}\)/);
  assert.doesNotMatch(anchorSrc, /WsBoardWheel/);
  const w = world([T('A'), T('B')]);
  w.c.anchorInit();
  assert.equal(w.bar.children[0].children.length, 0, 'anchorInit mounts no .board-step toolbar buttons');
  const i18nDir = path.join(__dirname, '..', '..', 'wsi18n', 'tables');
  const tables = fs.readdirSync(i18nDir).filter(f => f.endsWith('.json'));
  assert.equal(tables.length, 11);
  for (const f of tables) {
    const data = JSON.parse(fs.readFileSync(path.join(i18nDir, f), 'utf8'));
    assert.equal('js.board.step.prev' in data, false, f + ' must omit js.board.step.prev');
    assert.equal('js.board.step.next' in data, false, f + ' must omit js.board.step.next');
  }
});

test('WsBoardAnchor.step navigates both ways across an interleaved sequence and past the tail', () => {
  const w = world([T('A'), Cd('term'), T('B'), Cd('web'), Cd('preview'), T('C')]);
  w.c.anchorInit();
  assert.equal(w.cur(), 't:A', 'first card taken');
  const seen = [];
  for (let i = 0; i < 5; i++) { w.c.anchorStep(1); seen.push(w.cur()); }
  assert.deepEqual(seen, ['c:term', 't:B', 'c:web', 'c:preview', 't:C']);
  w.bcol.scrollHeight = 1234;
  const before = w.C.d.scrollTo;
  assert.equal(w.c.anchorStep(1), false);
  assert.equal(w.cur(), 't:C', 'past the last card only the board tail is reached');
  assert.equal(w.C.d.scrollTo, before + 1);
  const back = [];
  for (let i = 0; i < 5; i++) { w.c.anchorStep(-1); back.push(w.cur()); }
  assert.deepEqual(back, ['c:preview', 'c:web', 't:B', 'c:term', 't:A']);
  assert.equal(w.c.anchorStep(-1), false);
  assert.equal(w.cur(), 't:A');
  assert.equal(w.node('t:A').hasAttribute('data-current'), true);
  assert.equal(w.node('t:C').hasAttribute('data-current'), false);
});

test('board-usable clears the toolbar inset and the bottom reserve; unbounded clears data-board-bounded and free presentation', () => {
  const w = world([T('A'), T('B'), T('C')]);
  w.bcol.overflowY = 'auto';
  w.c.anchorSized.bar = 28; // inset = bar + 6 = 34
  w.c.anchorSized.padTop = 2;
  w.bcol.clientHeight = 800; // MEASURE reads the column itself (the one viewH source)
  w.c.BoardViewport.recordViewportSizes({ bar: 28 });
  w.c.BoardViewport.flush();
  // topSpace = inset 34; bottom reserve 6 => usable = 800 - 34 - 6 = 760
  assert.equal(w.bcol.props.get('--board-usable'), '760px');
  assert.equal(w.bcol.props.get('--board-h'), '800px');
  assert.equal(w.bcol.hasAttribute('data-board-bounded'), true);
  assert.equal(w.bcol.hasAttribute('data-board-free'), true);
  assert.equal(w.bcol.props.has('--board-runway'), false);
  // Unbounded document-scrolled board must clear --board-usable and data-board-free
  w.bcol.overflowY = 'visible';
  w.bcol.style.removeProperty = k => w.bcol.props.delete(k);
  w.bcol.clientHeight = 5000;
  w.c.BoardViewport.recordViewportSizes({});
  w.c.BoardViewport.flush();
  assert.equal(w.bcol.hasAttribute('data-board-bounded'), false);
  assert.equal(w.bcol.hasAttribute('data-board-free'), false);
  assert.equal(w.bcol.props.has('--board-usable'), false);
  assert.equal(w.bcol.props.has('--board-runway'), false);
});

test('anchorSelect aligns target card in prefix coordinates and keeps selection across scrollend', () => {
  const w = world([T('A'), T('B'), T('C')]);
  w.bcol.overflowY = 'auto';
  w.bcol.clientHeight = 800; w.bcol.scrollHeight = 2000;
  w.c.anchorSized.bar = 28; // inset = 34
  w.node('t:A').offsetHeight = 500;
  w.node('t:B').offsetHeight = 500;
  w.node('t:C').offsetHeight = 900;
  w.c.anchorInit();
  w.c.anchorSelect(w.node('t:C'), { smooth: false, alignTop: true });
  const expectedY = w.c.BoardViewport.windowInfo().posOf(w.node('t:C'));
  assert.equal(w.cur(), 't:C');
  assert.equal(w.bcol.st, expectedY - 34);
  w.bcol.listeners.scrollend({ target: w.bcol });
  while (w.g.raf.length) w.g.raf.shift()();
  assert.equal(w.cur(), 't:C');
});

test('rail.js has no capsule jump; it rails data-rail items and reads the free-canvas window from WsBoardAnchor.windowInfo', () => {
  assert.doesNotMatch(railSrc, /resolveTopic|WsBoardAnchor\.select|wb-cap/);
  assert.match(railSrc, /data-rail/);
  assert.match(railSrc, /window\.WsBoardAnchor\.windowInfo/);
});

test('restore: key-only sessionStorage for a topic and an unpinned card; first card when the key is gone', () => {
  const key = 'ws.dashboard.board-card./s/x';
  for (const saved of ['t:C', 'c:u2']) {
    const w = world([T('A'), Cd('u1'), T('C'), Cd('u2')], { store: { [key]: saved } });
    w.node(saved).getBoundingClientRect = () => ({ top: 800, bottom: 1200, left: 0, right: 800, height: 400, width: 800 });
    w.c.anchorInit();
    assert.equal(w.cur(), saved); assert.equal(w.C.d.scrollTo, 1, 'aligned once');
  }
  const w = world([T('A'), T('B')], { store: { [key]: 't:gone' } });
  w.c.anchorInit();
  assert.equal(w.cur(), 't:A', 'first card');
  assert.equal(w.store.get(key), 't:A'); assert.equal(w.C.d.scrollTo, 0, 'fallback does not scroll the board');
  w.select('t:B'); assert.equal(w.store.get(key), 't:B', 'selection persists the key only');
});

test('staging: other card admitted, current card staged, leaving applies the newest revision', () => {
  const w = world([T('A'), T('B'), T('C')]);
  w.select('t:B');
  w.update({ A: 'a2' });
  assert.equal(w.node('t:A').attrs['data-th'], 'a2', 'update to another card is admitted');
  assert.equal(Object.keys(w.c.boardPending).length, 0); assert.equal(w.g.window.wbPill.pending, 0);
  w.update({ B: 'b2' });
  assert.equal(w.node('t:B').attrs['data-th'], 'r1', 'update to the current card stages');
  assert.deepEqual(Object.keys(w.c.boardPending), ['B']); assert.equal(w.g.window.wbPill.pending, 1);
  w.update({ B: 'b3' });
  assert.equal(w.g.window.wbPill.pending, 1, 'repeated revisions count once'); assert.equal(w.node('t:B').attrs['data-th'], 'r1');
  w.c.anchorSelect(w.node('t:C'), { still: true });
  assert.equal(w.cur(), 't:C'); assert.equal(w.node('t:B').attrs['data-th'], 'b3', 'newest revision applied on leaving');
  assert.equal(w.g.window.wbPill.pending, 0); assert.equal(Object.keys(w.c.boardPending).length, 0);
});

test('selection release flushes a held topic after its frame loses ownership', () => {
  const w = world([T('A'), T('B')]);
  w.c.boardJsonActive = false;
  const held = w.node('t:A');
  w.g.window.WsBoardSelection = { activeIn: root => root === held || (root.contains && root.contains(held)) };
  w.update({ A: 'a2', B: 'b2' });
  assert.equal(w.node('t:A').attrs['data-th'], 'r1', 'selected topic stays staged');
  assert.equal(w.node('t:B').attrs['data-th'], 'b2', 'safe sibling applies live');
  assert.equal(w.c.boardPending.A, 'selection');
  w.c.boardSelectionReleased(w.node('t:B'));
  assert.equal(w.c.boardReleaseFrame, 0, 'releasing an unrelated frame keeps the selection hold');
  assert.equal(w.node('t:A').attrs['data-th'], 'r1');
  w.g.window.WsBoardSelection = { activeIn: () => false };
  w.c.boardSelectionReleased(held);
  assert.ok(w.c.boardReleaseFrame, 'release schedules the deferred flush');
  while (w.g.raf.length) w.g.raf.shift()();
  assert.equal(w.node('t:A').attrs['data-th'], 'a2', 'deferred newest revision lands after release');
  assert.equal(w.c.boardReleaseFrame, 0);
  assert.equal(Object.keys(w.c.boardPending).length, 0);
});

test('home: apply then select the first eligible topic; skips filtered and docked, keeps the card when none', () => {
  let w = world([{ t: 'D', docked: true }, { t: 'X', filtered: true }, T('A'), T('B')]);
  w.select('t:B'); w.update({ B: 'b2' });
  assert.equal(w.g.window.wbPill.pending, 1);
  w.g.window.wbPill.home();
  assert.equal(w.node('t:B').attrs['data-th'], 'b2'); assert.equal(w.g.window.wbPill.pending, 0); assert.equal(w.cur(), 't:A');
  w = world([Cd('u1'), Cd('u2'), T('A')]); w.select('c:u2'); w.c.boardHome();
  assert.equal(w.cur(), 't:A', 'earlier unpinned cards do not stop the climb to the first topic');
  w = world([Cd('u1'), Cd('u2'), { t: 'A', filtered: true }]); w.select('c:u2'); w.c.boardHome();
  assert.equal(w.cur(), 'c:u2', 'no eligible topic keeps the card');
});

test('home selects immediately while a deferred swap is held', () => {
  const w = world([T('A'), T('B')]);
  w.select('t:B'); w.update({ B: 'b2' });
  const warnings = [];
  w.c.console = { ...console, warn: (...args) => warnings.push(args) };
  w.g.boardDragHeld = {};
  w.c.boardHome();
  assert.deepEqual(warnings.map(args => args[1]), ['read', 'drag']);
  assert.ok(w.g.heldSwap, 'the background swap remains deferred');
  assert.equal(w.cur(), 't:A', 'user home navigation is not held by the swap');
  assert.equal(w.c.boardAfterApply.length, 0);
  w.g.boardDragHeld = null;
  const h = w.g.heldSwap; w.g.heldSwap = null;
  w.c.swap('board', h.hash, h.html);
  assert.equal(w.node('t:B').attrs['data-th'], 'b2', 'the applied revision is on the board');
  assert.equal(w.cur(), 't:A', 'selected after the revision landed'); assert.equal(w.c.boardAfterApply.length, 0); assert.equal(w.g.window.wbPill.pending, 0);
});

test('counts: board updates read nothing outside the current card', () => {
  const spec = [];
  for (let i = 1; i <= 40; i++) { const k = 'T' + String(i).padStart(2, '0'); spec.push(T(k)); if (i === 10) spec.push(Cd('term')); if (i === 25) spec.push(Cd('web')); }
  spec.push(Cd('preview'));
  const w = world(spec, { history: true });
  const frame = k => w.node(k).children[0].children[0];
  w.select('t:T20'); w.C.reset();
  const rows = [];
  function row(label) {
    const d = w.C.d;
    rows.push([label, d.rect.outer, d.top.outer, d.vis, d.style, d.rect.other, d.rect.cur, d.keep.length, d.rendered.length, d.ops]);
    w.C.reset();
  }
  // (a) content update to a non-current topic
  w.update({ T05: 'r2' });
  assert.equal(w.node('t:T05').attrs['data-th'], 'r2'); assert.equal(w.cur(), 't:T20');
  assert.deepEqual([w.C.d.rect.outer, w.C.d.top.outer, w.C.d.vis, w.C.d.rect.other, w.C.d.rect.cur], [0, 0, 0, 0, 0]);
  const inCur = n => w.node('t:T20').contains(n);
  assert.ok(w.C.d.rendered.every(inCur) && w.C.d.keep.every(inCur), 'the swap captures only the current card inner scroller (rendered/keep: ' + w.C.d.rendered.length + '/' + w.C.d.keep.length + ')');
  row('(a) content, non-current');
  // (b) size-only changes of non-current cards above and below: late frame heights
  const last = w.node('c:preview');
  [frame('t:T05'), frame('t:T35'), frame('t:T01')].forEach(f => w.c.queueFrameHeight(f, 300));
  assert.equal(w.g.raf.length, 1, 'one frame callback for the batch');
  w.g.raf.shift()();
  assert.equal(frame('t:T05').style.height, '300px'); assert.equal(frame('t:T35').style.height, '300px');
  w.c.BoardViewport.recordCardSizes([{ target: last, borderBoxSize: [{ blockSize: 250 }], contentRect: { height: 250 } }], w.c.BoardViewport.generation());
  while (w.g.raf.length) w.g.raf.shift()();
  assert.equal(w.cur(), 't:T20');
  assert.deepEqual([w.C.d.rect.outer, w.C.d.top.outer, w.C.d.vis, w.C.d.rect.other, w.C.d.rect.cur], [0, 0, 0, 0, 0]);
  assert.equal(w.C.d.keep.length, 0, 'frames of other cards are never captured'); assert.equal(w.C.d.rendered.length, 0);
  row('(b) size-only, above/below');
  // (c) update to the current topic: staged, reads bounded to the current card
  w.update({ T20: 'r2' });
  assert.equal(w.cur(), 't:T20'); assert.equal(w.node('t:T20').attrs['data-th'], 'r1', 'staged');
  assert.equal(w.C.d.rect.other, 0); assert.equal(w.C.d.vis, 0); assert.ok(w.C.d.rect.outer <= 1, 'one board rect for the usable view');
  assert.ok(w.C.d.rect.cur <= 2); assert.ok(w.C.d.rendered.every(n => w.node('t:T20').contains(n)));
  row('(c) content, current (staged)');
  // (d) late frame height inside the current card
  w.c.queueFrameHeight(frame('t:T20'), 500); w.g.raf.shift()();
  assert.equal(w.C.d.rect.other, 0); assert.equal(w.C.d.rect.outer, 0); assert.equal(w.C.d.vis, 0);
  assert.ok(w.C.d.keep.length === 1 && w.C.d.keep.every(n => w.node('t:T20').contains(n)));
  row('(d) frame height, current');
  const head = ['update', 'outerRect', 'outerTop', 'chkVis', 'cmpStyle', 'otherRect', 'curRect', 'keeps', 'rendered', 'domOps'];
  console.log('board anchor counts (40 topics + 3 cards, current = T20)\n' + [head].concat(rows).map(r => r.map((x, i) => String(x).padEnd(i ? 10 : 32)).join('')).join('\n'));
});

test('step past the last card scrolls #bcol to its end, key unchanged', () => {
  const w = world([T('A'), T('B')]);
  w.select('t:B');
  w.bcol.scrollHeight = 1234; let to = null; w.bcol.scrollTo = o => { to = o; };
  assert.equal(w.c.anchorStep(1), false); assert.equal(w.cur(), 't:B');
  assert.equal(to.top, 1234, 'the tail (Show more) is reachable');
  to = null; w.select('t:A');
  assert.equal(w.c.anchorStep(-1), false); assert.equal(to, null, 'past the first card nothing scrolls');
});

test('native scroll updates reading card via BoardViewport flush', () => {
  const w = world([T('A'), T('B'), T('C')]);
  w.bcol.overflowY = 'auto'; w.bcol.clientHeight = 600;
  w.node('t:A').offsetHeight = 500; w.node('t:B').offsetHeight = 500; w.node('t:C').offsetHeight = 500;
  w.c.anchorInit();
  w.select('t:A');
  const yB = w.c.BoardViewport.windowInfo().posOf(w.node('t:B'));
  w.bcol.st = yB + 10;
  w.bcol.listeners.scroll({ target: w.bcol });
  while (w.g.raf.length) w.g.raf.shift()();
  assert.equal(w.cur(), 't:B'); assert.ok(w.node('t:B').hasAttribute('data-current')); assert.ok(!w.node('t:A').hasAttribute('data-current'));
});

test('staging: an exposed row the incoming window folds into a history gap blocks; a row that stays shown admits', () => {
  const w = world([T('A')]);
  const El = w.board.constructor;
  const row = (id, th) => new El('div', { cls: ['entry-panel'], attrs: { id, 'data-th': th || id } });
  const card = (folded, shown) => {
    const t = new El('section', { cls: ['topic'] }), tpl = new El('template'), gap = new El('div', { cls: ['history-gap'] });
    tpl.content = new El('fragment'); folded.forEach(r => tpl.content.appendChild(r)); gap.appendChild(tpl); t.appendChild(gap);
    shown.forEach(r => t.appendChild(r));
    return t;
  };
  const old = card([], [row('e1'), row('e2')]), incoming = card([row('e1')], [row('e2'), row('e3')]);
  let seen = 'e1';
  w.c.boardExposed = n => n.id === seen;
  assert.deepEqual(w.c.boardRenderBlockers(old, old, incoming).map(n => n.id), ['e1'], 'the read row leaving the shown rows is a change');
  seen = 'e2';
  assert.deepEqual(w.c.boardRenderBlockers(old, old, incoming).length, 0, 'an append below a shown row admits; the center anchor holds the fold above it');
  assert.equal(w.c.boardPanelNodes(incoming).length, 3, 'owner snapshots still read the folded bytes');
});

test('boardKeep without a current card keeps nothing of the main board (its #bcol center anchor holds it); with one it keeps that card', () => {
  const w = world([T('A'), T('B')], { history: true });
  assert.equal(w.cur(), null);
  w.c.boardKeep();
  assert.deepEqual(w.C.d.keep, [], 'no main-board fallback capture');
  w.C.reset(); w.select('t:B');
  w.c.boardKeep();
  assert.ok(w.C.d.keep.length === 1 && w.node('t:B').contains(w.C.d.keep[0]), 'only the current card inside the main board');
});

test('anchorSlotCaps stamps rail0 on first railed card when slot 0 is a non-rail .bcard', () => {
  const w = world([Cd('u1'), T('A'), T('B'), T('C')]);
  w.c.anchorSettle(null);
  assert.equal(w.node('c:u1').getAttribute('data-anchor-cap'), '0');
  assert.equal(w.node('t:A').getAttribute('data-anchor-cap'), 'rail0');
  assert.equal(w.node('t:B').getAttribute('data-anchor-cap'), '1');
  assert.equal(w.node('t:C').getAttribute('data-anchor-cap'), null);
  // Removing non-rail slot 0 promotes t:A to slot 0 and clears stale caps cleanly.
  const u1 = w.node('c:u1');
  u1.remove();
  w.c.anchorSettle(null);
  assert.equal(u1.getAttribute('data-anchor-cap'), null);
  assert.equal(w.node('t:A').getAttribute('data-anchor-cap'), '0');
  assert.equal(w.node('t:B').getAttribute('data-anchor-cap'), '1');
  assert.equal(w.node('t:C').getAttribute('data-anchor-cap'), null);
  assert.equal(w.node('t:A').getAttribute('data-anchor-bot'), null);
  assert.equal(w.node('t:B').getAttribute('data-anchor-bot'), '1');
  assert.equal(w.node('t:C').getAttribute('data-anchor-bot'), '0');
  assert.equal(w.node('t:C').getAttribute('data-anchor-last'), '1');
  assert.equal(w.node('t:B').getAttribute('data-anchor-last'), null);
});

test('anchorSlotCaps isolates data-anchor-last to the trailing non-rail .bcard', () => {
  const w = world([T('A'), T('B'), Cd('u1')]);
  w.c.anchorSettle(null);
  // Both t:B and trailing non-rail c:u1 have 0 bottom rail capsules (data-anchor-bot="0"),
  // but only c:u1 is the actual last visible card (data-anchor-last="1") so t:B keeps its inter-card gap.
  assert.equal(w.node('t:B').getAttribute('data-anchor-bot'), '0');
  assert.equal(w.node('t:B').getAttribute('data-anchor-last'), null);
  assert.equal(w.node('c:u1').getAttribute('data-anchor-bot'), '0');
  assert.equal(w.node('c:u1').getAttribute('data-anchor-last'), '1');
  // Removing trailing card moves data-anchor-last cleanly onto t:B.
  const u1 = w.node('c:u1');
  u1.remove();
  w.c.anchorSettle(null);
  assert.equal(u1.getAttribute('data-anchor-last'), null);
  assert.equal(w.node('t:B').getAttribute('data-anchor-last'), '1');
});

test('free-canvas viewport-wide boardGuards and anchorExposed hold updates for all visible cards and flush on scroll-out', () => {
  const w = world([T('A'), T('B'), T('C'), T('D'), T('E'), T('F')]);
  w.bcol.overflowY = 'auto';
  w.bcol.clientHeight = 700;
  w.bcol.getBoundingClientRect = () => ({ top: 0, bottom: 700, left: 0, right: 800, height: 700, width: 800 });
  const heights = { 't:A': 250, 't:B': 250, 't:C': 250, 't:D': 250, 't:E': 250, 't:F': 250 };
  for (const [k, h] of Object.entries(heights)) {
    const node = w.node(k);
    node.offsetHeight = h;
    node.getBoundingClientRect = () => {
      const y = w.c.BoardViewport.windowInfo().posOf(node) || 0;
      return { top: y - w.bcol.st, bottom: y + h - w.bcol.st, left: 0, right: 800, height: h, width: 800 };
    };
  }
  w.c.anchorInit();
  w.bcol.st = 0;
  // At scrollTop=0 with 700px viewport: A (0..250), B (266..516), C (532..782) all intersect viewport; D (798..1048) is below.
  assert.deepEqual(Array.from(w.c.boardGuards()), ['A', 'B', 'C']);
  assert.equal(w.c.anchorExposed(w.node('t:B')), true, 'non-anchor visible card B is exposed');
  assert.equal(w.c.anchorExposed(w.node('t:D')), false, 'below-viewport buffer card D is not exposed');

  // Updates to visible non-anchor card B are staged, while off-viewport buffer card D applies immediately.
  w.update({ B: 'b2', D: 'd2' });
  assert.equal(w.node('t:B').attrs['data-th'], 'r1', 'visible card B held');
  assert.equal(w.node('t:D').attrs['data-th'], 'd2', 'below-viewport buffer card D admitted immediately');
  assert.deepEqual(Object.keys(w.c.boardPending), ['B']);

  // Scrolling past B so B leaves the visible viewport triggers freeFlushScrolledOutHeld -> boardFlushViewed(false).
  w.bcol.st = 600;
  w.c.BoardViewport.flush();
  w.c.freeFlushScrolledOutHeld();
  assert.equal(w.node('t:B').attrs['data-th'], 'b2', 'held update on B flushed once B scrolled out of viewport');
  assert.equal(Object.keys(w.c.boardPending).length, 0);
});


test('off-DOM popup and stored notes guard their topic while preserving independent updates', () => {
  const w = world([T('A'), T('B'), T('C')]);
  w.select('t:A');
  vm.runInContext(readAssetSource('wswhiteboard', 'board-popup-composer.js'), w.c);
  const popup = { isOpen: () => true, currentTarget: () => ({topic:'B', key:'item:02'}) };
  w.g.window.BoardPopupComposer = { shared: () => popup };
  w.g.doc.activeElement = { tagName:'TEXTAREA' };
  const b = w.node('t:B');
  b.querySelectorAll = () => [];
  assert.equal(w.c.virtualHasActiveEdit(b), true, 'body popup protects its topic from collapse');
  assert.ok(w.c.boardGuards().includes('B'));
  w.update({ B:'popup-held', C:'independent' });
  assert.equal(w.node('t:B').attrs['data-th'], 'r1');
  assert.equal(w.node('t:C').attrs['data-th'], 'independent');
  popup.isOpen = () => false;
  w.g.window.WsBoardNotes.set('item:02', {text:'kept draft', topic:'B'});
  assert.equal(w.c.virtualHasActiveEdit(b), true, 'stored item draft protects its topic');
  w.update({ B:'stored-held' });
  assert.equal(w.node('t:B').attrs['data-th'], 'r1');
  w.g.window.WsBoardNotes.delete('item:02');
  w.g.window.WsBoardNotes.set('topic:B', {text:'topic draft'});
  assert.equal(w.c.virtualHasActiveEdit(b), true, 'stored topic draft protects its topic');
  w.g.window.WsBoardNotes.clear();
  w.g.doc.activeElement = null;
  assert.equal(w.c.virtualHasActiveEdit(b), false);
  w.update({ B:'released' });
  assert.equal(w.node('t:B').attrs['data-th'], 'released');
});
