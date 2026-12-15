const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const anchorSrc = [
  'dashboard-board-virtual.js',
  'dashboard-board-gesture.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => fs.readFileSync(path.join(__dirname, '..', 'assets', f), 'utf8')).join('');

function makeEl(tag, attrs = {}, children = []) {
  const map = new Map(Object.entries(attrs));
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    className: map.get('class') || '',
    id: map.get('id') || '',
    childNodes: [],
    parentNode: null,
    isConnected: true,
    hidden: false,
    open: map.has('open'),
    scrollTop: 0,
    value: '',
    style: {
      setProperty() {},
      removeProperty() {},
      getPropertyValue() { return ''; },
    },
    get outerHTML() {
      const attrs = Array.from(map, ([k,v]) => ` ${k}="${String(v).replace(/&/g, '&amp;').replace(/"/g, '&quot;')}"`).join('');
      return `<${tag}${attrs}>${el.childNodes.map(n => n.outerHTML).join('')}</${tag}>`;
    },
    insertBefore(child, before) {
      if (!before) return el.appendChild(child);
      if (child.parentNode) child.parentNode.removeChild(child);
      el.childNodes.splice(el.childNodes.indexOf(before), 0, child); child.parentNode = el; return child;
    },
    get parentElement() { return el.parentNode?.nodeType === 1 ? el.parentNode : null; },
    get previousElementSibling() {
      const siblings = el.parentElement?.children;
      return siblings?.[siblings.indexOf(el) - 1] || null;
    },
    get nextElementSibling() {
      const siblings = el.parentElement?.children;
      return siblings?.[siblings.indexOf(el) + 1] || null;
    },
    remove() { el.parentNode?.removeChild(el); },
    get firstElementChild() { return el.children[0] || null; },
    get attributes() {
      const out = [];
      for (const [name, value] of map.entries()) out.push({ name, value: String(value) });
      return out;
    },
    get children() { return this.childNodes.filter(c => c.nodeType === 1); },
    get firstChild() { return this.childNodes[0] || null; },
    get nextSibling() {
      if (!this.parentNode) return null;
      const idx = this.parentNode.childNodes.indexOf(this);
      return idx >= 0 ? this.parentNode.childNodes[idx + 1] || null : null;
    },
    classList: {
      contains(c) { return (el.className || '').split(/\s+/).includes(c); },
      add(c) {
        const parts = (el.className || '').split(/\s+/).filter(Boolean);
        if (!parts.includes(c)) parts.push(c);
        el.className = parts.join(' ');
      },
      remove(c) {
        el.className = (el.className || '').split(/\s+/).filter(x => x && x !== c).join(' ');
      },
    },
    hasAttribute(k) { return map.has(k); },
    getAttribute(k) { return map.has(k) ? String(map.get(k)) : null; },
    setAttribute(k, v) {
      map.set(k, String(v));
      if (k === 'class') el.className = String(v);
      if (k === 'id') el.id = String(v);
    },
    removeAttribute(k) { map.delete(k); },
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = el;
      el.childNodes.push(child);
      return child;
    },
    removeChild(child) {
      const idx = el.childNodes.indexOf(child);
      if (idx >= 0) el.childNodes.splice(idx, 1);
      child.parentNode = null;
      return child;
    },
    replaceChild(next, old) {
      if (next.parentNode) next.parentNode.removeChild(next);
      const idx = el.childNodes.indexOf(old);
      if (idx >= 0) {
        el.childNodes[idx] = next;
        next.parentNode = el;
        old.parentNode = null;
      }
      return old;
    },
    contains(other) {
      for (let p = other; p; p = p.parentNode) if (p === el) return true;
      return false;
    },
    matches(sel) {
      if (sel.includes(',')) return sel.split(',').some(s => el.matches(s.trim()));
      if (/^\.[\w-]+$/.test(sel)) return el.classList.contains(sel.slice(1));
      if (sel.includes('section.topic') && el.tagName === 'SECTION' && el.classList.contains('topic')) return true;
      if (sel.includes('.card.policy') && el.classList.contains('policy') && el.id.startsWith('item-')) return true;
      if (sel.includes('.tophead') && el.classList.contains('tophead')) return true;
      if (sel === 'details' && el.tagName === 'DETAILS') return true;
      return false;
    },
    closest(sel) {
      for (let p = el; p; p = p.parentNode) {
        if (/^\.[\w-]+$/.test(sel) && p.classList?.contains(sel.slice(1))) return p;
        if (sel === 'section.topic[data-topic]' && p.tagName === 'SECTION' && p.classList && p.classList.contains('topic') && p.hasAttribute('data-topic')) return p;
      }
      return null;
    },
    querySelector(sel) {
      if (sel === ':scope > .tophead') return el.children.find(c => c.classList.contains('tophead')) || null;
      return el.querySelectorAll(sel)[0] || null;
    },
    querySelectorAll(sel) {
      const out = [];
      (function walk(node) {
        for (const c of node.children) {
          let hit = false;
          if (sel === 'section.topic[data-topic]') hit = c.matches(sel) && c.hasAttribute('data-topic');
          else if (sel === 'details') hit = c.tagName === 'DETAILS';
          else if (sel === 'details, div.entry-panel[data-key]') hit = c.tagName === 'DETAILS' || (c.tagName === 'DIV' && c.classList.contains('entry-panel') && c.hasAttribute('data-key'));
          else if (/^\.[\w-]+$/.test(sel)) hit = c.matches(sel);
          else if (sel.startsWith('[data-id="')) hit = sel === `[data-id="${c.getAttribute('data-id')}"]`;
          else if (sel === '[data-max]') hit = c.hasAttribute('data-max');
          else if (sel === '.xterm, .tm-host') hit = c.classList.contains('xterm') || c.classList.contains('tm-host');
          else if (sel === 'iframe.doc-frame') hit = c.tagName === 'IFRAME' && c.classList.contains('doc-frame');
          else if (sel.includes('textarea')) hit = c.tagName === 'TEXTAREA' || c.tagName === 'INPUT';
          else if (sel.includes('.card.policy')) hit = c.classList.contains('policy') && c.id.startsWith('item-');
          else if (sel.startsWith('#')) hit = c.id === sel.slice(1);
          if (hit) out.push(c);
          walk(c);
        }
      })(el);
      return out;
    },
    cloneNode(deep) {
      const copyAttrs = {};
      for (const [k, v] of map.entries()) copyAttrs[k] = v;
      const clone = makeEl(tag, copyAttrs);
      clone.open = el.open;
      clone.value = el.value;
      if (deep) {
        for (const c of el.childNodes) clone.appendChild(c.cloneNode(true));
      }
      return clone;
    },
  };
  for (const c of children) el.appendChild(c);
  return el;
}

function createElement(tag) {
  if (tag !== 'template') return makeEl(tag);
  const tpl = {nodeType: 1, childNodes: [], content: makeEl('fragment')};
  tpl.content.nodeType = 11;
  Object.defineProperty(tpl, 'innerHTML', {set(html) {
    tpl.content = makeEl('fragment'); tpl.content.nodeType = 11;
    const stack = [tpl.content];
    for (const token of html.match(/<[^>]+>/g) || []) {
      if (token.startsWith('</')) { stack.pop(); continue; }
      const tag = /^<([\w-]+)/.exec(token)[1], attrs = {};
      for (const m of token.matchAll(/([\w-]+)="([^"]*)"/g)) attrs[m[1]] = m[2].replace(/&quot;/g, '"').replace(/&amp;/g, '&');
      const el = makeEl(tag, attrs); stack[stack.length-1].appendChild(el); stack.push(el);
    }
  }});
  return tpl;
}

function makeTopic(name, opts = {}) {
  const head = makeEl('div', { class: 'tophead', 'data-rev': opts.rev || 'v1' });
  const body = makeEl('div', { class: 'tdoc', 'data-rev': opts.rev || 'v1' });
  const det = makeEl('details', { 'data-key': `fold-${name}` });
  det.open = !!opts.detailOpen;
  body.appendChild(det);
  const children = [head, body];
  if (opts.withTerm) children.push(makeEl('div', { class: 'xterm' }));
  if (opts.withAsk) children.push(makeEl('div', { class: 'tbody wb-asks' }, [makeEl('div', { class: 'card policy', id: `item-${name}` })]));
  return makeEl('section', {
    class: 'topic',
    id: `topic-${name}`,
    'data-topic': name,
    'data-th': opts.rev || 'v1',
  }, children);
}

function makeCard(id, kind = 'terminal') {
  return makeEl('article', { class: 'bcard', 'data-card': id, 'data-kind': kind }, [
    makeEl('div', { class: 'bc-in' }, [makeEl('div', { class: 'bc-hd' }), makeEl('div', { class: 'bc-body' })]),
  ]);
}

function loadVirtualWorld(nodes = [], ledger = false, extra = {}) {
  const board = makeEl('div', { id: 'r-board', class: 'r-board' }, nodes);
  const bcol = makeEl('div', { id: 'bcol' }, [board]);
  const calls = { unmounted: [], restoredHistory: [], restoredOpen: [], mountedFrames: [], answersWritten: [] };
  const ctx = {
    window: null,
    location: { pathname: '/s/test/', search: '' },
    doc: {
      createElement,
      activeElement: null,
      documentElement: makeEl('html'),
      body: makeEl('body', {}, [bcol]),
      querySelector: () => null,
    },
    $: id => {
      if (id === 'bcol') return bcol;
      if (id === 'r-board') return board;
      return board.querySelector(`#${id}`);
    },
    region: name => (name === 'board' ? board : null),
    topicKey: n => (n && n.nodeType === 1 && n.tagName === 'SECTION' && n.classList.contains('topic') && n.hasAttribute('data-topic') ? n.getAttribute('data-topic') : null),
    reducedMotion: () => true,
    boardPending: {},
    boardFlushViewed: () => {},
    boardSnap: null,
    unmountFrames: sec => calls.unmounted.push(sec.getAttribute('data-topic')),
    mountFrames: sec => calls.mountedFrames.push({ topic: sec.getAttribute('data-topic'), immediate: true }),
    mountFramesPaced: sec => calls.mountedFrames.push({ topic: sec.getAttribute('data-topic'), immediate: false }),
    readAnswers: sec => ({ [`ans-${sec.getAttribute('data-topic')}`]: 'draft-1' }),
    writeAnswers: (sec, a) => calls.answersWritten.push({ topic: sec.getAttribute('data-topic'), answers: a }),
    frameHeights: sec => ({ [`doc-${sec.getAttribute('data-topic')}`]: '320px' }),
    setFrameHeights: () => {},
    restoreOpen: sec => calls.restoredOpen.push(sec.getAttribute('data-topic')),
    watchBoard: () => {},
    bandBoard: () => {},
    fmtTimes: () => {},
    sweepOutImgs: () => {},
    indexFrames: () => {},
    mermaid: () => {},
    applySent: () => {},
    getComputedStyle: () => ({ overflowY: 'auto', paddingTop: '0' }),
    Date,
    Math,
    Set,
    Map,
    Array,
    Object,
    String,
    Number,
    Infinity,
    isNaN,
    parseFloat,
  };
  ctx.window = ctx;
  ctx.wbHistory = {
    capture: sec => [{ key: sec.getAttribute('data-topic'), rows: ['r1', 'r2'] }],
    init: () => {},
    restore: (sec, hist) => calls.restoredHistory.push({ topic: sec.getAttribute('data-topic'), hist }),
  };
  ctx.WsCards = {
    isDocked: n => n.hasAttribute('data-test-docked'),
    decorate: () => {},
  };
  Object.assign(ctx, extra.ctx || {});
  Object.assign(ctx.doc, extra.doc || {});
  vm.createContext(ctx);
  if (ledger) vm.runInContext(fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/residency-ledger.js'), 'utf8'), ctx);
  vm.runInContext(anchorSrc, ctx);
  ctx.anchorSized.bounded = true;
  return { ctx, board, bcol, calls };
}

test('BoardViewport model computes visibleRange and mountRange from scrollTop and viewH without selection input', () => {
  const { ctx } = loadVirtualWorld();
  const m = ctx.createBoardViewportModel();
  const keys = Array.from({ length: 12 }, (_, i) => `t:t${i}`);
  m.setItems(keys, () => 300);
  m.setLayout({ boardOriginY: 0, topPadding: 0, bottomPadding: 48, moreHeight: 0, moreVisible: false, railInset: 0, viewH: 600 });

  const v0 = m.visibleRange(0, 600, 0);
  assert.equal(v0.start, 0);
  assert.ok(v0.end >= 1 && v0.end <= 2);
  const m0 = m.mountRange(0, 600, 0, -1);
  assert.equal(m0.start, 0);
  assert.ok(m0.end >= v0.end && m0.end < 11, 'mounted range covers viewport + overscan band without mounting all 12');

  const top6 = m.cardY(6);
  const v6 = m.visibleRange(top6, 600, 0);
  assert.equal(v6.start, 6);
  const m6 = m.mountRange(top6, 600, m0.start, m0.end);
  assert.ok(m6.start <= 6 && m6.end >= 7, 'mounted range shifts to cover scrolled viewport');
  assert.ok(m6.start > 0, 'far above slots leave mounted range');
});

test('WsBoardVirtual.reconcile strictly exempts bcards, docked, overview-live, maximized, terminals, active edits, and held selections', () => {
  const nodes = [
    makeTopic('active'),
    makeTopic('near1'),
    makeTopic('near2'),
    makeCard('term-1', 'terminal'),
    (() => { const n = makeTopic('docked'); n.setAttribute('data-test-docked', '1'); return n; })(),
    (() => { const n = makeTopic('ov'); n.setAttribute('data-overview-live', '1'); return n; })(),
    (() => { const n = makeTopic('max'); n.setAttribute('data-max', '1'); return n; })(),
    makeTopic('pty', { withTerm: true }),
    (() => { const n = makeTopic('edit'); const ta = makeEl('textarea'); ta.value = 'draft'; n.appendChild(ta); return n; })(),
    (() => { const n = makeTopic('sel'); const f = makeEl('iframe', { class: 'doc-frame' }); f.wbHoldSelection = true; n.appendChild(f); return n; })(),
    makeTopic('far-normal'),
  ];
  const { ctx } = loadVirtualWorld(nodes);
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(0, 3)), full: true });
  for (let i = 0; i < 10; i++) assert.equal(nodes[i].hasAttribute('data-wb-virtual'), false, `exempt or near slot ${i} stays hydrated`);
  assert.equal(nodes[10].hasAttribute('data-wb-virtual'), true, 'far normal topic collapses');
});

test('WsBoardVirtual.reconcile defers during scrubbing and hydrates all when unbounded', () => {
  const nodes = Array.from({ length: 6 }, (_, i) => makeTopic(`t${i}`));
  const { ctx } = loadVirtualWorld(nodes);
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(0, 2)), full: true });
  assert.equal(nodes[5].hasAttribute('data-wb-virtual'), true);

  ctx.dialScrubbing = true;
  assert.equal(ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(4, 6)), full: true }), false);
  assert.equal(nodes[5].hasAttribute('data-wb-virtual'), true, 'reconcile deferred while dialScrubbing');
  ctx.dialScrubbing = false;

  ctx.anchorSized.bounded = false;
  ctx.WsBoardVirtual.reconcile({ full: true });
  for (const n of nodes) assert.equal(n.hasAttribute('data-wb-virtual'), false, 'unbounded hydrates all topics');
});

test('virtualCollapse, virtualStashUpdate, and virtualHydrate preserve details[open], history, scrollTop, and reconcile stashed revisions', () => {
  const nodes = [
    makeCard('term-1', 'terminal'),
    ...Array.from({ length: 8 }, (_, i) => makeTopic(`t${i}`, { detailOpen: i === 6 })),
  ];
  const { ctx, calls } = loadVirtualWorld(nodes);
  const near = idx => new Set(nodes.slice(Math.max(0, idx - 2), Math.min(nodes.length, idx + 3)));
  ctx.anchorMark(nodes[0]);
  ctx.WsBoardVirtual.reconcile({ nearSet: near(0), full: true }); // slots 0..2 near, slots 3..8 far

  // .bcard at slot 0 is never collapsed; topics t0, t1 (slots 1, 2) stay hydrated; t2..t7 (slots 3..8) collapse.
  assert.equal(nodes[0].hasAttribute('data-wb-virtual'), false);
  assert.equal(nodes[1].hasAttribute('data-wb-virtual'), false);
  assert.equal(nodes[2].hasAttribute('data-wb-virtual'), false);
  assert.equal(nodes[3].hasAttribute('data-wb-virtual'), true);
  assert.equal(nodes[7].hasAttribute('data-wb-virtual'), true); // t6
  assert.equal(nodes[7].children.length, 1, 'collapsed far topic keeps only .tophead');
  assert.equal(nodes[7].children[0].className, 'tophead');

  // Stash an incoming server revision v2 for collapsed far topic t6.
  const incomingV2 = makeTopic('t6', { rev: 'v2', detailOpen: false });
  const stashed = ctx.virtualStashUpdate(nodes[7], incomingV2);
  assert.equal(stashed, true);
  assert.equal(ctx.WsBoardVirtual.hasStashed('t6'), true);
  assert.equal(nodes[7].children.length, 1, 'stashed update does not mount body while collapsed');
  assert.equal(nodes[7].children[0].getAttribute('data-rev'), 'v2', '.tophead updated in place');
  assert.equal(nodes[7].getAttribute('data-th'), 'v2', 'data-th updated in place');

  // Re-entering window (t6) hydrates stashed revision v2 and restores details[open] + history + answers.
  ctx.anchorMark(nodes[7]);
  ctx.WsBoardVirtual.reconcile({ nearSet: near(7), leaving: near(0) });
  assert.equal(nodes[7].hasAttribute('data-wb-virtual'), false);
  assert.equal(ctx.WsBoardVirtual.hasStashed('t6'), false);
  assert.equal(nodes[7].children.length, 2, 'body mounted on hydrate');
  assert.equal(nodes[7].children[1].getAttribute('data-rev'), 'v2', 'hydrated body is latest stashed revision v2');
  const det = nodes[7].querySelector('details');
  assert.equal(det.open, true, 'details[open] preserved across collapse -> stashed revision -> hydrate');
  assert.ok(calls.restoredHistory.some(x => x.topic === 't6' && x.hist[0].rows.length === 2), 'wbHistory.restore called with captured rows');
  assert.ok(calls.answersWritten.some(x => x.topic === 't6' && x.answers['ans-t6'] === 'draft-1'), 'answers restored');

  // Now t0 and t1 (slots 1, 2) are far from slot 7 and should be collapsed, while .bcard at slot 0 remains exempt!
  assert.equal(nodes[0].hasAttribute('data-wb-virtual'), false, '.bcard remains strictly exempt when far');
  assert.equal(nodes[1].hasAttribute('data-wb-virtual'), true, 'far topic t0 collapsed after moving to t6');
  assert.equal(nodes[2].hasAttribute('data-wb-virtual'), true, 'far topic t1 collapsed after moving to t6');
});

test('virtualCollapse releases only removed children before storing and tolerates older history hosts', () => {
  for (const hook of ['present', 'missing-method', 'missing-host']) {
    const sec = makeTopic('pending', { withAsk: true });
    const { ctx } = loadVirtualWorld([sec]);
    const [head, body, ask] = sec.children;
    const released = [];
    if (hook === 'present') ctx.wbHistory.releasePending = child => {
      assert.equal(child.parentNode, null, 'hook sees the removed child');
      assert.equal(ctx.virtualStore.has('pending'), false, 'cleanup precedes storage');
      released.push(child);
    };
    if (hook === 'missing-host') delete ctx.wbHistory;
    assert.equal(ctx.virtualCollapse(sec), true);
    assert.deepEqual(sec.children, [head, ask], 'ask-item child stays attached');
    assert.deepEqual(released, hook === 'present' ? [body] : []);
    assert.equal(ctx.virtualStore.get('pending').children, null);
    assert.equal(ctx.virtualStore.get('pending').stashed, null);
    assert.equal(ctx.virtualHydrate(sec), true);
    assert.equal(body.parentNode, null, 'removed DOM is discarded');
    assert.equal(sec.children[1].className, 'tdoc');
    assert.equal(sec.children[2], ask, 'kept ask stays in exact order');
  }
});

test('virtualStore LRU evicts scalar state, routes stubs and restores through the install path', () => {
  const nodes = Array.from({length: 23}, (_, i) => makeTopic('lru' + i));
  const {ctx, calls} = loadVirtualWorld(nodes);
  ctx.virtualIsNearNode = () => false; // This test exercises the idle LRU only.
  for (let i=0; i<20; i++) ctx.virtualCollapse(nodes[i], null, {preScrollTop: 77});
  // Refresh the oldest record with a stream stash.
  ctx.virtualStashUpdate(nodes[0], makeTopic('lru0'));
  const old = ctx.virtualStore.get('lru1');
  old.history = [{node: nodes[1]}];
  ctx.virtualCollapse(nodes[20]);
  assert.equal(ctx.virtualStore.size, 20);
  assert.equal(ctx.virtualStore.has('lru1'), false);
  const meta = ctx.virtualEvictedMeta.get('lru1');
  assert.equal(meta.scrollTop, 77);
  assert.equal(meta.hash, 'v1');
  assert.equal(meta.history, null, 'node-bearing history is discarded');
  assert.equal(old.children, null);
  assert.equal(old.stashed, null);
  assert.equal(nodes[1].childNodes.length, 1);
  let wanted = null;
  ctx.boardStubWant = s => { wanted = s; };
  ctx.virtualHydrate(nodes[1]);
  assert.equal(wanted, nodes[1]);
  ctx.virtualInstallStub('lru1', makeTopic('lru1'));
  assert.equal(ctx.virtualEvictedMeta.has('lru1'), false);
  const rec = ctx.virtualStore.get('lru1');
  for (const key of ['answers','scrollTop','openDetails','frameH']) assert.deepEqual(rec[key], meta[key]);
  ctx.virtualHydrate(nodes[1], {immediate:true});
  assert.equal(nodes[1].scrollTop, 77);
  assert.ok(calls.answersWritten.some(x => x.topic === 'lru1'));
  ctx.virtualReset();
  assert.equal(ctx.virtualStore.size, 0);
  assert.equal(ctx.virtualEvictedMeta.size, 0);
});

test('virtualStore LRU preserves ask and item-exempt records, including protected overflow', () => {
  const nodes = Array.from({length: 22}, (_, i) => makeTopic('safe' + i, {withAsk: i === 0}));
  const {ctx} = loadVirtualWorld(nodes);
  for (const n of nodes) ctx.virtualCollapse(n);
  assert.ok(ctx.virtualStore.has('safe0'));
  nodes[1].setAttribute('data-test-docked', '1');
  // Install records as protected to exercise the soft cap.
  for (const n of nodes) {
    n.setAttribute('data-test-docked', '1');
    ctx.virtualInstallStub(n.getAttribute('data-topic'), makeTopic(n.getAttribute('data-topic')));
  }
  assert.equal(ctx.virtualStore.size, 22);
  assert.ok(ctx.virtualStore.has('safe1'));
});

test('palette close reclaims oldest unprotected records and preserves protected overflow', () => {
  const nodes = Array.from({length: 24}, (_, i) => makeTopic('search' + i, {withAsk: i === 0}));
  const {ctx} = loadVirtualWorld(nodes);
  ctx.virtualIsNearNode = () => false;
  ctx.WsBoardVirtual.beginSearch();
  for (const n of nodes) ctx.virtualCollapse(n);
  nodes[1].setAttribute('data-test-docked', '1');
  assert.equal(ctx.virtualStore.size, 24);
  ctx.WsBoardVirtual.endSearch();
  assert.equal(ctx.virtualStore.size, 22, '20 idle records plus two protected records');
  assert.ok(ctx.virtualStore.has('search0'), 'ask-held body survives close');
  assert.ok(ctx.virtualStore.has('search1'), 'item-exempt body survives close');
  assert.ok(ctx.virtualEvictedMeta.has('search2'), 'oldest eligible body is reclaimed');

  ctx.WsBoardVirtual.beginSearch();
  for (const n of nodes) {
    n.setAttribute('data-test-docked', '1');
    ctx.virtualInstallStub(n.getAttribute('data-topic'), makeTopic(n.getAttribute('data-topic')));
  }
  ctx.WsBoardVirtual.endSearch();
  assert.equal(ctx.virtualStore.size, 24, 'close never evicts protected overflow');
});


test('idle LRU excludes protected, wanted, hydrating, mounted and newly inserted records', () => {
  const nodes = Array.from({length: 48}, (_, i) => makeTopic('protected' + i, {withAsk: i < 21}));
  const {ctx} = loadVirtualWorld(nodes);
  ctx.virtualIsNearNode = () => false;
  for (const n of nodes.slice(0, 21)) ctx.virtualCollapse(n);
  // A wanted topic can fill despite more protected bodies than the old cap.
  const wanted = nodes[21], key = 'protected21';
  wanted.setAttribute('data-wb-virtual', '1');
  ctx.stubState = {want: new Set([key]), mount: []};
  ctx.virtualInstallStub(key, makeTopic(key));
  assert.equal(ctx.virtualStore.has(key), true);
  assert.equal(ctx.virtualHydrate(wanted), true);
  assert.equal(wanted.hasAttribute('data-wb-virtual'), false);
  assert.equal(wanted.children.length, 2);
  assert.equal(ctx.stubState.want.has(key), false);
  for (const n of nodes.slice(22, 45)) ctx.virtualCollapse(n);
  // Keep older bodies via each independent working-set owner.
  ctx.stubState.want.add('protected25');
  ctx.stubState.mount.push(nodes[26]);
  ctx.virtualHydrating = nodes[27];
  ctx.virtualIsNearNode = n => n === nodes[28];
  // A retained record must also survive when its section is already mounted.
  nodes[29].removeAttribute('data-wb-virtual');
  ctx.virtualCollapse(nodes[45]);
  ctx.virtualCollapse(nodes[46]);
  ctx.virtualCollapse(nodes[47]);
  for (const i of [25, 26, 27, 28, 29, 47]) assert.ok(ctx.virtualStore.has('protected' + i), 'protected record ' + i);
  for (let i = 0; i < 21; i++) assert.ok(ctx.virtualStore.has('protected' + i));
  assert.ok(ctx.virtualEvictedMeta.size > 0, 'idle bodies still reclaim');
});

test('historical answer rows do not protect idle bodies forever; live ask stacks and metadata do', () => {
  const nodes = Array.from({length: 25}, (_, i) => makeTopic('history' + i));
  nodes[0].appendChild(makeEl('div', {class:'card policy', id:'item-100'}));
  nodes[1].setAttribute('data-open-asks', 'true');
  nodes[2].appendChild(makeEl('div', {class:'wb-asks'}));
  const {ctx} = loadVirtualWorld(nodes);
  ctx.virtualIsNearNode = () => false;
  for (const n of nodes) ctx.virtualCollapse(n);
  assert.equal(ctx.virtualEvictedMeta.has('history0'), true, 'history-only body is evictable');
  assert.equal(ctx.virtualStore.has('history1'), true, 'open ask metadata protects even an empty stack');
  assert.equal(ctx.virtualStore.has('history2'), true, 'live controls protect their detached body');
  assert.equal(ctx.virtualStore.size, 22);
});

module.exports = { makeEl, makeTopic, loadVirtualWorld, createElement };

test('typing inside a focus-ime leased topic skips lease rescans; focus moves still refresh', () => {
  const ta = makeEl('textarea');
  const edit = makeTopic('edit');
  edit.appendChild(ta);
  const nodes = [makeTopic('near'), edit, makeTopic('pty', { withTerm: true }), makeTopic('far')];
  const listeners = {};
  const { ctx } = loadVirtualWorld(nodes, true, {
    ctx: { wsWritePhase: fn => fn() },
    doc: { addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); } },
  });
  const fire = (type, target) => (listeners[type] || []).forEach(fn => fn({ type, target }));
  ctx.doc.activeElement = ta;
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set([nodes[0]]), full: true });
  assert.equal(edit.hasAttribute('data-wb-virtual'), false, 'focused topic stays exempt');
  const ledger = ctx.wsResidencyLedger;
  const sync = ledger.syncOwnerLeases;
  const synced = [];
  ledger.syncOwnerLeases = (owner, surface, specs) => { synced.push(owner); return sync(owner, surface, specs); };

  for (let i = 0; i < 3; i++) {
    fire('input', ta);
    fire('selectionchange', ctx.doc);
  }
  assert.deepEqual(synced, [], 'keystrokes in the leased editor rescan nothing');

  fire('compositionstart', ta);
  assert.deepEqual(synced, ['topic:edit'], 'composition boundaries still refresh');
  fire('compositionend', ta);
  synced.length = 0;

  ctx.doc.activeElement = null;
  fire('focusout', ta);
  assert.ok(synced.includes('topic:edit'), 'leaving the editor refreshes the lease');
  synced.length = 0;
  fire('selectionchange', ctx.doc);
  assert.ok(synced.length > 0, 'unfocused selection changes rescan exempt topics again');
});

function retainedTopic(name, stub = false) {
  const topic = makeTopic(name);
  const head = topic.firstElementChild;
  const label = makeEl('span', {}, [{ nodeType: 3, textContent: name }]);
  head.appendChild(makeEl('button', {}, [label]));
  const template = makeEl('template');
  template.content = makeEl('fragment', {}, [makeEl('strong', {}, [{ nodeType: 3, textContent: 'title' }])]);
  template.content.nodeType = 11;
  head.appendChild(template);
  if (stub) {
    topic.removeChild(topic.children[1]);
    topic.setAttribute('data-wb-virtual', '1');
    topic.setAttribute('data-wb-stub', '1');
  }
  return topic;
}

test('500-topic full reconcile counts retained heads and protected bodies with bounded full traversals', () => {
  const nodes = Array.from({ length: 500 }, (_, i) => retainedTopic(`t${i}`, i === 490 || i === 491));
  nodes[50].setAttribute('data-test-docked', '1');
  nodes[300].setAttribute('data-test-docked', '1');
  const { ctx, board } = loadVirtualWorld(nodes, true);
  // Keep the fixture's repeated LRU lookups independent of fake DOM traversal cost.
  const byName = new Map(nodes.map(n => [ctx.topicKey(n), n]));
  const query = board.querySelector;
  board.querySelector = sel => {
    const match = /^section\.topic\[data-topic="([^"]+)"\]$/.exec(sel);
    return match ? byName.get(match[1]) || null : query(sel);
  };
  const ledger = ctx.wsResidencyLedger;
  const origCount = ledger.countDomNodes;
  let countCalls = 0;
  ledger.countDomNodes = n => { countCalls++; return origCount(n); };

  const nearSet = new Set(nodes.slice(0, 3));
  ctx.WsBoardVirtual.reconcile({ nearSet, full: true, cold: true });

  assert.ok(countCalls <= nearSet.size + 2, `countDomNodes bounded during 500-topic reconcile, got ${countCalls}`);
  assert.equal(nodes[0].hasAttribute('data-wb-virtual'), false, 'near topic stays hydrated');
  assert.equal(nodes[10].hasAttribute('data-wb-virtual'), true, 'ordinary off-screen topic collapses');
  assert.equal(nodes[499].hasAttribute('data-wb-virtual'), true, 'far off-screen topic collapses');
  assert.equal(nodes[50].hasAttribute('data-wb-virtual'), false, 'docked off-screen topic stays hydrated');
  assert.equal(nodes[300].hasAttribute('data-wb-virtual'), false, 'second docked off-screen topic stays hydrated');
  assert.equal(ledger.hasLease('topic:t50', 'docked'), true, 'docked off-screen topic holds ledger lease');
  assert.equal(ledger.hasLease('topic:t300', 'docked'), true, 'second docked off-screen topic holds ledger lease');

  assert.equal(origCount(nodes[10]), 8, 'retained text and template children count, the fragment does not');
  assert.equal(origCount(nodes[50]), 10, 'protected body adds the document and details');
  for (const n of nodes) {
    const key = ctx.topicKey(n);
    assert.equal(ledger.surfaceItemNodes('board', key), origCount(n), key);
  }
  for (const i of [490, 491]) assert.equal(nodes[i].hasAttribute('data-wb-stub'), true);
  const snapshot = ledger.snapshot();
  assert.equal(snapshot.connectedNodes.board, origCount(nodes));
  assert.equal(snapshot.protectedResidency.nodes, origCount([nodes[50], nodes[300]]));
  assert.equal(snapshot.protectedResidency.leases.find(l => l.owner === 'topic:t50').nodes, origCount(nodes[50]));

  // Delta reconcile must not unconditionally invalidate memoized counts on hydrated near cards.
  ctx.virtualDescribeNode(nodes[2]);
  const afterNearDescribe = countCalls;
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(1, 4)), leaving: new Set([nodes[0]]) });
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(2, 5)), leaving: new Set([nodes[1]]) });
  const beforeMemoCheck = countCalls;
  ctx.virtualDescribeNode(nodes[2]);
  assert.equal(countCalls, beforeMemoCheck, 'delta reconcile preserves the keyed count for a hydrated near card');
  assert.ok(afterNearDescribe >= 1);

  assert.equal(ledger.canAutoExpand('board'), true);
  ledger.configure({ connectedNodes: origCount(nodes) - 1 });
  assert.equal(ledger.canAutoExpand('board'), false, 'retained heads exhaust the connected node budget');
});

test('prune and reset release server stubs even when no body ever entered the store', () => {
  const removed = retainedTopic('removed', true), kept = retainedTopic('kept', true);
  for (const n of [removed, kept]) n.setAttribute('data-open-asks', 'true');
  const { ctx, board } = loadVirtualWorld([removed, kept], true);
  const ledger = ctx.wsResidencyLedger;
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(), full: true });
  assert.equal(ctx.virtualStore.size, 0);
  assert.equal(ctx.virtualEvictedMeta.size, 0);
  for (const n of [removed, kept]) {
    assert.equal(ledger.surfaceItemNodes('board', ctx.topicKey(n)), ledger.countDomNodes(n));
    assert.equal(ledger.hasLease('topic:' + ctx.topicKey(n), 'open-ask'), true);
  }

  board.removeChild(removed);
  removed.isConnected = false;
  ctx.WsBoardVirtual.prune();
  assert.equal(ledger.surfaceItemNodes('board', 'removed'), 0);
  assert.equal(ledger.hasLease('topic:removed', 'open-ask'), false);
  assert.equal(ledger.snapshot().connectedNodes.board, ledger.countDomNodes(kept));
  assert.equal(ledger.hasLease('topic:kept', 'open-ask'), true);
  ctx.virtualReset();
  assert.equal(ledger.snapshot().connectedNodes.board, 0);
  assert.equal(ledger.snapshot().protectedResidency.leaseCount, 0);
});

test('full reconcile counts newly inserted stubs and same-key replacements at the same revision', () => {
  const original = retainedTopic('one', true);
  const { ctx, board } = loadVirtualWorld([original], true);
  const ledger = ctx.wsResidencyLedger;
  const reconcile = () => ctx.WsBoardVirtual.reconcile({ nearSet: new Set(), full: true });
  reconcile();
  assert.equal(ledger.surfaceItemNodes('board', 'one'), ledger.countDomNodes(original));
  const replacement = retainedTopic('one', true), inserted = retainedTopic('two', true);
  replacement.firstElementChild.appendChild(makeEl('i'));
  board.replaceChild(replacement, original);
  original.isConnected = false;
  board.appendChild(inserted);
  reconcile();
  assert.equal(ledger.surfaceItemNodes('board', 'one'), ledger.countDomNodes(replacement));
  assert.equal(ledger.surfaceItemNodes('board', 'two'), ledger.countDomNodes(inserted));
  assert.equal(ledger.snapshot().connectedNodes.board, ledger.countDomNodes([replacement, inserted]));
});

test('prune keeps a counted topic and its lease after it moves into a docked pane', () => {
  const topic = retainedTopic('moved');
  const { ctx, board } = loadVirtualWorld([topic], true);
  const ledger = ctx.wsResidencyLedger;
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set([topic]), full: true });
  const nodes = ledger.countDomNodes(topic);
  assert.equal(ledger.surfaceItemNodes('board', 'moved'), nodes);
  const pane = ctx.doc.body.appendChild(makeEl('div', { class: 'gal-pane' }));
  pane.appendChild(topic);
  assert.equal(board.contains(topic), false);
  ctx.WsCards.isDocked = n => pane.contains(n);
  ctx.WsCards.docked = () => pane.children;
  ctx.virtualDescribeNode(topic);
  assert.equal(ledger.hasLease('topic:moved', 'docked'), true);
  ctx.WsBoardVirtual.prune();
  assert.equal(ledger.surfaceItemNodes('board', 'moved'), nodes);
  assert.equal(ledger.hasLease('topic:moved', 'docked'), true);
  assert.equal(ledger.snapshot().protectedResidency.nodes, nodes);
});

test('stashing and removing a live ask updates counts and leases while the topic stays collapsed', () => {
  const nodes = Array.from({ length: 20 }, (_, i) => makeTopic('t' + i));
  const { ctx } = loadVirtualWorld(nodes, true);
  const ledger = ctx.wsResidencyLedger, topic = nodes[15];
  const nearSet = new Set(nodes.slice(0, 3));
  const reconcile = () => ctx.WsBoardVirtual.reconcile({ nearSet, full: true });
  function check(asked) {
    assert.equal(topic.hasAttribute('data-wb-virtual'), true);
    assert.equal(ctx.virtualHasAskItem(topic), asked);
    assert.equal(ledger.hasLease('topic:t15', 'open-ask'), asked);
    const count = ledger.countDomNodes(topic);
    assert.equal(count, asked ? 5 : 2);
    assert.equal(ledger.surfaceItemNodes('board', 't15'), count);
    assert.equal(ledger.snapshot().protectedResidency.nodes, asked ? count : 0);
  }
  reconcile();
  check(false);
  const incoming = makeTopic('t15', { rev: 'v2', withAsk: true });
  incoming.querySelector('.wb-asks').firstElementChild.appendChild(makeEl('button'));
  assert.equal(ctx.virtualStashUpdate(topic, incoming), true);
  check(true);
  reconcile();
  check(true);
  assert.equal(ctx.virtualStashUpdate(topic, makeTopic('t15', { rev: 'v3' })), true);
  check(false);
  reconcile();
  check(false);
});

test('retained subtree mutations coalesce into one recount and pending writes cannot outlive reset', async () => {
  const observed = new Map(), writes = [];
  class MutationObserver {
    constructor(callback) { this.callback = callback; }
    observe(node, options) { observed.set(node, { callback: this.callback, options }); }
    takeRecords() { return []; }
    disconnect() { observed.clear(); }
  }
  const topic = retainedTopic('late', true);
  const { ctx } = loadVirtualWorld([topic], true, {
    ctx: { MutationObserver, wsWritePhase: fn => writes.push(fn) },
  });
  const ledger = ctx.wsResidencyLedger, retained = ctx.virtualRetainedNodes;
  let counts = 0;
  ctx.virtualRetainedNodes = n => {
    if (n === topic) counts++;
    return retained(n);
  };
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(), full: true });
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(), full: true });
  assert.equal(counts, 1, 'unchanged heads reuse the cached count');
  const initial = ledger.countDomNodes(topic);
  const { callback, options } = observed.get(topic);
  assert.ok(options.subtree && options.childList);
  const button = topic.firstElementChild.firstElementChild;
  async function decorate() {
    const added = button.appendChild(makeEl('i'));
    await Promise.resolve();
    callback([{ type: 'childList', target: button, addedNodes: [added], removedNodes: [] }]);
  }
  await decorate();
  await decorate();
  assert.equal(writes.length, 1);
  assert.equal(ledger.surfaceItemNodes('board', 'late'), initial, 'observer defers ledger writes');
  writes.shift()();
  assert.equal(counts, 2, 'two deliveries require one recount');
  assert.equal(ledger.surfaceItemNodes('board', 'late'), initial + 2);

  await decorate();
  assert.equal(writes.length, 1);
  ctx.virtualReset();
  assert.equal(observed.has(topic), false);
  writes.shift()();
  assert.equal(counts, 2, 'stale write does not traverse the old subtree');
  assert.equal(ledger.snapshot().connectedNodes.board, 0);
});

function savedCardsFilter(board) {
  // Run the Cards bootstrap and toolbar fragments in their own closure before
  // installing the board anchor, as on a cold mount.
  const src = ['cards.js', 'cards-toolbar.js'].map(f =>
    fs.readFileSync(path.join(__dirname, '../assets', f), 'utf8')).join('');
  return vm.runInNewContext(src + `
    board = root; galEl = mk("div");
    opt = { key: "board", load: key => saved[key], save: (key, value) => saved[key] = value };
    buildStateFilter();
    countTopics();
    return selectFilter;
  })();`, {
    root: board, saved: { 'board.state-filter': 'cards' }, window: {}, wsT: key => key,
    document: { addEventListener() {}, createElement: tag => Object.assign(makeEl(tag), { addEventListener() {} }) },
  });
}

for (const entry of ['anchorInit', 'full without prune', 'full with prune']) {
  test(`saved Cards filter counts hidden stubs and open asks on ${entry}`, () => {
    const { ctx, board, bcol } = loadVirtualWorld([], true, { doc: { addEventListener() {} } });
    bcol.clientHeight = 600;
    const ledger = ctx.wsResidencyLedger, virtual = ctx.WsBoardVirtual;
    ledger.configure({ connectedNodes: 10 });
    for (const mount of ['cold', 'remount']) {
      const stub = board.appendChild(retainedTopic('stub', true));
      const ask = board.appendChild(makeTopic('ask', { withAsk: true }));
      ask.setAttribute('data-open-asks', 'true');
      const select = savedCardsFilter(board);
      assert.ok([stub, ask].every(n => n.hasAttribute('data-state-filtered')));
      assert.equal(ctx.anchorCards(true).length, 0);
      let requests = 0;
      ctx.boardStubWant = () => { requests++; };
      if (entry === 'anchorInit') ctx.anchorInit();
      else virtual.reconcile({ full: true, prune: entry === 'full with prune', nearSet: new Set() });

      function check(phase) {
        const snap = ledger.snapshot();
        assert.equal(ledger.surfaceItemNodes('board', 'stub'), ledger.countDomNodes(stub), phase + ' stub');
        assert.equal(ledger.surfaceItemNodes('board', 'ask'), ledger.countDomNodes(ask), phase + ' ask');
        assert.equal(snap.connectedNodes.board, ledger.countDomNodes([stub, ask]));
        assert.equal(ledger.hasLease('topic:ask', 'open-ask'), true);
        assert.equal(snap.protectedResidency.nodes, ledger.countDomNodes(ask));
        assert.equal(ledger.canAutoExpand('board'), false);
      }
      assert.equal(requests, 0, 'filtered stub never requested');
      assert.ok(stub.hasAttribute('data-wb-stub') && !ask.hasAttribute('data-wb-virtual'));
      check(mount);
      if (mount === 'cold') {
        select('all');
        assert.equal(ctx.anchorCards(true).length, 2);
        virtual.reconcile({ full: true, nearSet: new Set([ask]) });
        check('visible');
      } else {
        board.removeChild(ask);
        ask.isConnected = false;
        virtual.prune();
        assert.equal(ledger.hasLease('topic:ask', 'open-ask'), false);
        assert.equal(ledger.snapshot().connectedNodes.board, ledger.countDomNodes(stub));
      }
      ctx.BoardViewport.reset();
      assert.equal(ledger.snapshot().connectedNodes.board, 0);
      assert.equal(ledger.snapshot().protectedResidency.leaseCount, 0);
    }
  });
}

function observedBoard(topics) {
  const observers = new Set(), frames = new Map();
  let id = 0;
  class MutationObserver {
    constructor(callback) { this.callback = callback; this.roots = new Map(); }
    observe(node, options) {
      this.roots.set(node, options);
      observers.add(this);
    }
    takeRecords() { return []; }
    disconnect() { this.roots.clear(); observers.delete(this); }
  }
  const world = loadVirtualWorld(topics, true, {
    ctx: {
      MutationObserver,
      requestAnimationFrame(fn) { frames.set(++id, fn); return id; },
      cancelAnimationFrame(key) { frames.delete(key); },
    },
  });
  const { ctx } = world;
  vm.runInContext(readAssetSource('wswhiteboard', 'layout-phase.js'), ctx);
  function deliver(records) {
    const changes = records.map(r => ({ type: 'childList', addedNodes: [], removedNodes: [], ...r }));
    for (const observer of observers) {
      const batch = changes.filter(({ target }) => {
        for (let n = target; n; n = n.parentNode) {
          const options = observer.roots.get(n);
          if (options?.childList && (n === target || options.subtree)) return true;
        }
        return false;
      });
      if (batch.length) observer.callback(batch, observer);
    }
  }
  function drain(afterFrame = () => {}) {
    let count = 0;
    while (frames.size) {
      assert.ok(++count <= 100, 'layout queue converges');
      const batch = [...frames.values()];
      frames.clear();
      batch.forEach(fn => fn());
      afterFrame(count);
    }
  }
  return { ...world, deliver, drain, ledger: ctx.wsResidencyLedger, virtual: ctx.WsBoardVirtual };
}

test('retained header burst blocks expansion from the first write through bounded convergence and reset', () => {
  const topics = Array.from({ length: 49 }, (_, i) => retainedTopic('burst' + i, true));
  const { ctx, ledger, virtual, deliver, drain } = observedBoard(topics);
  virtual.reconcile({ full: true, nearSet: new Set() });
  drain();
  // Count distinct heads traversed, including retained-only walks that bypass countDomNodes.
  const visited = new Set();
  for (const topic of topics) {
    const head = topic.firstElementChild, children = head.childNodes;
    Object.defineProperty(head, 'childNodes', { get() { visited.add(head); return children; } });
  }
  function burst() {
    const initial = ledger.countDomNodes(topics);
    assert.equal(ledger.snapshot().connectedNodes.board, initial);
    ledger.configure({ connectedNodes: initial + 40 });
    drain();
    assert.equal(ledger.canAutoExpand('board'), true);
    const records = topics.map(topic => {
      const target = topic.firstElementChild;
      return { target, addedNodes: [target.appendChild(makeEl('i'))] };
    });
    visited.clear();
    virtual.resetStats();
    deliver(records);
  }
  function checkSlice() {
    assert.ok(visited.size <= 16, `walked ${visited.size} heads in one slice`);
    assert.ok(virtual.stats().describes <= 16, 'bounded topic descriptions per slice');
    visited.clear();
    virtual.resetStats();
  }
  burst();
  ctx.wsLayoutScheduler.flush();
  checkSlice();
  const allowed = [ledger.canAutoExpand('board')];
  drain(() => { checkSlice(); allowed.push(ledger.canAutoExpand('board')); });
  assert.equal(ledger.snapshot().connectedNodes.total, ledger.countDomNodes(topics));
  for (const n of topics) assert.equal(ledger.surfaceItemNodes('board', ctx.topicKey(n)), ledger.countDomNodes(n));

  burst();
  ctx.wsLayoutScheduler.flush();
  checkSlice();
  ctx.BoardViewport.reset();
  assert.equal(ledger.snapshot().connectedNodes.total, 0, 'reset releases any pending reservation');
  assert.equal(ledger.canAutoExpand('board'), true);
  drain();
  assert.equal(ledger.snapshot().connectedNodes.total, 0);
  assert.equal(ledger.canAutoExpand('board'), true);
  assert.ok(!allowed.includes(true), `canAutoExpand after each write: ${allowed}`);
});

test('prune skips unchanged docked bodies and refreshes the one changed owner among 100 drafts', () => {
  const topics = Array.from({ length: 100 }, (_, i) => makeTopic('dock' + i));
  const { ctx, ledger, virtual, deliver, drain } = observedBoard([topics[0]]);
  virtual.reconcile({ full: true, nearSet: new Set([topics[0]]) });
  const pane = ctx.doc.body.appendChild(makeEl('div', { class: 'gal-pane' }, topics));
  ctx.WsCards.docked = () => pane.children;
  ctx.WsCards.isDocked = n => pane.contains(n);
  const drafts = topics.map((_, i) => ({ id: String(i + 1), topic: 'other', text: 'draft' }));
  ctx.WsBoardNotes = { has: () => false, entries: prefix => prefix === 'item:' ? drafts : [] };
  const changed = topics[42];
  let queries = 0, unrelated = 0;
  for (const n of topics) {
    const query = n.querySelector;
    n.querySelector = selector => {
      if (selector.startsWith('[data-id=')) {
        queries++;
        if (n !== changed) unrelated++;
      }
      return query(selector);
    };
  }
  virtual.prune();
  drain();
  for (const n of topics) assert.ok(ledger.hasLease('topic:' + ctx.topicKey(n), 'docked'));
  assert.equal(ledger.snapshot().connectedNodes.board, ledger.countDomNodes(topics));

  function measure(update) {
    virtual.resetStats();
    queries = unrelated = 0;
    if (update) update();
    virtual.prune();
    drain();
    return { describes: virtual.stats().describes, queries, unrelated };
  }
  const before = measure();
  const reconciled = [false, true].map(prune =>
    measure(() => virtual.reconcile({ full: true, prune, nearSet: new Set() })));
  const during = measure(() => {
    const ask = changed.appendChild(makeEl('div', { class: 'wb-asks' }));
    deliver([{ target: changed, addedNodes: [ask] }]);
  });
  assert.equal(ledger.hasLease('topic:dock42', 'open-ask'), true);
  assert.equal(ledger.surfaceItemNodes('board', 'dock42'), ledger.countDomNodes(changed));
  assert.equal(ledger.snapshot().protectedResidency.nodes, ledger.countDomNodes(topics));
  const after = measure();
  assert.ok(during.describes <= 2 && during.queries <= 2 * drafts.length && !during.unrelated,
    `single update: ${JSON.stringify(during)}`);
  for (const sample of [before, ...reconciled, after]) {
    assert.deepEqual(sample, { describes: 0, queries: 0, unrelated: 0 });
  }
});

test('rolling history exchanges one of 80 rows without recounting the topic or untouched rows', () => {
  const { ctx, board, virtual, ledger, deliver, drain } = observedBoard([]);
  delete ctx.wbHistory;
  Object.assign(ctx.doc, { addEventListener() {}, querySelectorAll: sel => board.querySelectorAll(sel) });
  Object.assign(ctx, {
    document: ctx.doc, innerHeight: 800, getComputedStyle: () => ({ overflowY: 'visible' }),
    addEventListener() {}, CustomEvent: class {},
  });
  vm.runInContext(readAssetSource('wswhiteboard', 'stream.js'), ctx);
  const topic = board.appendChild(makeTopic('rolling'));
  topic.setAttribute('data-test-docked', '1');
  const host = topic.appendChild(makeEl('div', { class: 'wb-history', 'data-history': 'rolling' }));
  host.dispatchEvent = () => {};
  const live = host.appendChild(makeEl('div', { class: 'history-live' }));
  for (let i = 0; i < 80; i++) {
    const row = live.appendChild(makeEl('article', { class: 'timeline-row', 'data-row': 'e' + (i + 1) },
      [makeEl('div', {}, [makeEl('span')])]));
    row.getBoundingClientRect = () => ({ top: i * 10 - 10, bottom: i * 10 });
  }
  const count = ledger.countDomNodes;
  function roll(cap) {
    ledger.configure({ whiteboardRows: cap });
    ctx.wbHistory.evictOffscreen(topic);
    ctx.wsLayoutScheduler.flush();
    assert.ok(host._wbRollingOwner);
    assert.equal(ledger.surfaceItemNodes('whiteboard', host._wbRollingOwner), count(live.children),
      'the history owner publishes the new row total in its write');
  }
  function check() {
    const snap = ledger.snapshot(), total = count(topic);
    assert.equal(snap.connectedNodes.total, total);
    assert.equal(snap.connectedNodes.whiteboard, count(live.children.filter(n => n.matches('.timeline-row, .wb-history-spacer'))));
    assert.equal(ledger.surfaceItemNodes('board', 'rolling'), total - snap.connectedNodes.whiteboard);
    assert.equal(ledger.hasLease('topic:rolling', 'docked'), true);
    assert.equal(snap.protectedResidency.nodes, total);
  }
  roll(80);
  virtual.reconcile({ full: true, nearSet: new Set([topic]) });
  drain();
  check();

  let sections = 0, rows = 0;
  ledger.countDomNodes = n => {
    if (n === topic) sections++;
    if (n.matches?.('.timeline-row, .wb-history-spacer')) rows++;
    return count(n);
  };
  const samples = [];
  for (const cap of [79, 80]) {
    const old = live.firstElementChild;
    sections = rows = 0;
    roll(cap);
    const current = live.firstElementChild;
    assert.notEqual(current, old);
    assert.equal(current.getAttribute('data-row'), 'e1');
    assert.equal(current.matches('.wb-history-spacer'), cap === 79);
    assert.equal(live.querySelectorAll('.timeline-row').length, cap);
    current.getBoundingClientRect = () => ({ top: 0, bottom: 10 });
    deliver([{ target: live, addedNodes: [current] }, { target: live, removedNodes: [old] }]);
    drain();
    check();
    samples.push({ cap, sections, rows });
  }

  // A gap and its controls belong to the board even inside the tracked live list.
  const gap = live.appendChild(makeEl('div', { class: 'history-gap' }, [makeEl('button')]));
  deliver([{ target: live, addedNodes: [gap] }]);
  drain();
  check();
  for (const sample of samples) assert.ok(!sample.sections && sample.rows <= 2, JSON.stringify(samples));
});
