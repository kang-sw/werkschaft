const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const anchorSrc = [
  'wb/layout-phase.js',
  'dashboard-board-virtual.js',
  'dashboard-board-gesture.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => readAssetSource('wsdashboard', f)).join('');

function makeEl(tag, attrs = {}, children = []) {
  const map = new Map(Object.entries(attrs));
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    className: map.get('class') || '',
    id: map.get('id') || '',
    textContent: attrs._text || '',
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
    // The board body cache stores collapsed bodies as HTML (c35767713a).
    get outerHTML() {
      const t = tag.toLowerCase();
      const esc = v => String(v).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;');
      let a = '';
      for (const [name, value] of map.entries()) if (name !== '_text') a += ` ${name}="${esc(value)}"`;
      return `<${t}${a}>${esc(el.textContent || '')}${el.childNodes.map(c => c.outerHTML || '').join('')}</${t}>`;
    },
    get attributes() {
      const out = [];
      for (const [name, value] of map.entries()) {
        if (name === '_text') continue;
        out.push({ name, value: String(value) });
      }
      return out;
    },
    get children() { return this.childNodes.filter(c => c.nodeType === 1); },
    get firstChild() { return this.childNodes[0] || null; },
    get firstElementChild() { return this.children[0] || null; },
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
    insertBefore(child, ref) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = el;
      const idx = ref ? el.childNodes.indexOf(ref) : -1;
      if (idx < 0) el.childNodes.push(child); else el.childNodes.splice(idx, 0, child);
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
      if (sel.includes('section.topic') && el.tagName === 'SECTION' && el.classList.contains('topic')) return true;
      if (sel.includes('.card.policy') && el.classList.contains('policy') && el.id.startsWith('item-')) return true;
      if (sel.includes('.tophead') && el.classList.contains('tophead')) return true;
      if (sel === 'details' && el.tagName === 'DETAILS') return true;
      if (sel === '.tdoc' && el.classList.contains('tdoc')) return true;
      if (sel === '.topic-stream' && el.classList.contains('topic-stream')) return true;
      return false;
    },
    closest(sel) {
      for (let p = el; p; p = p.parentNode) {
        if (sel === '.tophead' && p.classList && p.classList.contains('tophead')) return p;
        if (sel === '.overview-preview-stage' && p.classList && p.classList.contains('overview-preview-stage')) return p;
        if (sel === 'section.topic[data-topic]' && p.tagName === 'SECTION' && p.classList && p.classList.contains('topic') && p.hasAttribute && p.hasAttribute('data-topic')) return p;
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
          if (sel === 'details') hit = c.tagName === 'DETAILS';
          else if (sel === '[data-max]') hit = c.hasAttribute('data-max');
          else if (sel === '.xterm, .tm-host') hit = c.classList.contains('xterm') || c.classList.contains('tm-host');
          else if (sel === 'iframe.doc-frame') hit = c.tagName === 'IFRAME' && c.classList.contains('doc-frame');
          else if (sel === 'section.topic[data-topic]') hit = c.tagName === 'SECTION' && c.classList.contains('topic') && c.hasAttribute('data-topic');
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
      clone.textContent = el.textContent;
      if (deep) {
        for (const c of el.childNodes) clone.appendChild(c.cloneNode(true));
      }
      return clone;
    },
  };
  for (const c of children) el.appendChild(c);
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

// Minimal nested parser for the outerHTML produced above.
function parseHarnessHTML(html) {
  const root = makeEl('#fragment'), stack = [root];
  const re = /<\/([a-zA-Z0-9-]+)\s*>|<([a-zA-Z0-9-]+)((?:\s+[^\s=>"/]+(?:="[^"]*")?)*)\s*(\/?)>|([^<]+)/g;
  const unesc = v => v.replace(/&quot;/g, '"').replace(/&lt;/g, '<').replace(/&amp;/g, '&');
  let m;
  while ((m = re.exec(html))) {
    const top = stack[stack.length - 1];
    if (m[1]) { if (stack.length > 1) stack.pop(); continue; }
    if (m[5] !== undefined) { top.textContent += unesc(m[5]); continue; }
    const attrs = {}, ar = /([^\s=>"/]+)(?:="([^"]*)")?/g;
    let a;
    while ((a = ar.exec(m[3] || ''))) attrs[a[1]] = unesc(a[2] || '');
    const n = makeEl(m[2], attrs);
    top.appendChild(n);
    if (!m[4] && !/^(input|br|img|hr|meta|link)$/i.test(m[2])) stack.push(n);
  }
  return root.childNodes.slice();
}

function makeTopic(name, opts = {}) {
  const head = makeEl('div', { class: 'tophead', 'data-rev': opts.rev || 'v1' });
  const body = makeEl('div', { class: 'tdoc', 'data-rev': opts.rev || 'v1' }, [
    makeEl('div', { class: 'doc-body', _text: opts.bodyText || `Body of ${name}` }, [
      makeEl('iframe', { class: 'doc-frame', 'data-doc-key': `topic:${name}` }),
    ]),
  ]);
  const stream = makeEl('div', { class: 'topic-stream' }, [
    makeEl('article', { class: 'wb-entry', id: `e-${name}`, _text: opts.entryText || `Entry of ${name}` }),
  ]);
  const children = [head, body, stream];
  if (opts.withTerm) children.push(makeEl('div', { class: 'xterm' }));
  if (opts.withDraft) {
    const ta = makeEl('textarea', { class: 'note' });
    ta.value = opts.withDraft === true ? `Draft on ${name}` : String(opts.withDraft);
    children.push(ta);
  }
  return makeEl('section', {
    class: 'topic',
    id: `topic-${name}`,
    'data-topic': name,
    'data-th': opts.rev || 'v1',
  }, children);
}

function loadVirtualWorld(nodes = []) {
  const board = makeEl('div', { id: 'r-board', class: 'r-board' }, nodes);
  const bcol = makeEl('div', { id: 'bcol' }, [board]);
  const ctx = {
    window: null,
    location: { pathname: '/s/test/', search: '' },
    doc: {
      activeElement: null,
      documentElement: makeEl('html'),
      body: makeEl('body', {}, [bcol]),
      createElement: tag => makeEl(tag),
      querySelector: () => null,
      querySelectorAll: () => [],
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
    indexFrames: (scope) => {
      const root = scope && scope.querySelectorAll ? scope : board;
      const frames = root.querySelectorAll('iframe.doc-frame');
      if (ctx.virtualStats) ctx.virtualStats.frameIndexes += frames.length;
    },
    mermaid: () => {},
    applySent: () => {},
    getComputedStyle: () => ({ overflowY: 'auto', paddingTop: '0' }),
    Date, Math, Set, Map, Array, Object, String, Number, Infinity, isNaN, parseFloat,
  };
  const calls = { decorate: [], wbBindBoard: [], wbForm: 0, bindCapsuleNotes: [], applySent: [] };
  ctx.bindCapsuleNotes = scope => { calls.bindCapsuleNotes.push(scope || null); };
  ctx.applySent = (force, scope) => { calls.applySent.push({ force: !!force, scope: scope || null }); };
  ctx.wbBindBoard = scope => { calls.wbBindBoard.push(scope || null); };
  ctx.wbForm = () => { calls.wbForm++; };
  ctx.window = ctx;
  ctx.wbHistory = { capture: () => [], init: () => {}, restore: () => {} };
  ctx.WsCards = { isDocked: n => n.hasAttribute('data-test-docked'), decorate: scope => { calls.decorate.push(scope || null); } };
  vm.createContext(ctx);
  vm.runInContext(anchorSrc, ctx);
  ctx.anchorSized.bounded = true;
  return { ctx, board, bcol, calls };
}

test('Finding #12: steady-state delta reconcile navigation is strictly O(1) across N=12 and N=60 with zero prunes', () => {
  function measureSingleSteps(n) {
    const nodes = Array.from({ length: n }, (_, i) => makeTopic(`t${i}`));
    const { ctx } = loadVirtualWorld(nodes);
    const win = idx => new Set(nodes.slice(Math.max(0, idx - 2), Math.min(n, idx + 3)));
    // Initial full reconcile at slot 0.
    let prev = win(0);
    ctx.anchorMark(nodes[0]);
    ctx.WsBoardVirtual.reconcile({ nearSet: prev, full: true });
    assert.equal(ctx.WsBoardVirtual.collapsedCount(), Math.min(20, n - 3), `initial collapse leaves ±2 near window for N=${n}`);

    ctx.boardStubWant = sec => {
      const key = sec.getAttribute('data-topic');
      ctx.virtualInstallStub(key, makeTopic(key));
      sec.removeAttribute('data-wb-stub');
      ctx.virtualHydrate(sec, {fromReconcile:true});
    };
    // Measure 5 consecutive single-slot steps in steady state (slots 1..5).
    ctx.WsBoardVirtual.resetStats();
    for (let step = 1; step <= 5; step++) {
      const next = win(step);
      const leaving = new Set([...prev].filter(x => !next.has(x)));
      ctx.anchorMark(nodes[step]);
      ctx.WsBoardVirtual.reconcile({ nearSet: next, leaving });
      prev = next;
    }
    const stats = ctx.WsBoardVirtual.stats();
    // Verify window invariants still hold at slot 5 (slots 3..7 mounted, all others collapsed).
    for (let i = 0; i < n; i++) {
      const wantCollapsed = Math.abs(i - 5) > 2;
      assert.equal(nodes[i].hasAttribute('data-wb-virtual'), wantCollapsed, `slot ${i} collapsed=${wantCollapsed} at N=${n}`);
    }
    return stats;
  }

  const s12 = measureSingleSteps(12);
  const s60 = measureSingleSteps(60);

  assert.equal(s12.prunes, 0, 'steady-state navigation must never run virtualStore prune');
  assert.equal(s60.prunes, 0, 'steady-state navigation must never run virtualStore prune at N=60');
  assert.equal(s12.fullReconciles, 0, 'steady-state navigation uses delta path, not full reconcile');
  assert.equal(s60.fullReconciles, 0, 'steady-state navigation uses delta path at N=60');
  assert.equal(s12.deltaReconciles, 5);
  assert.equal(s60.deltaReconciles, 5);
  // Stepping from 0 -> 1 -> 2 -> 3 -> 4 -> 5:
  // steps 1, 2 have 0 leaving slots (near window grows from [0..2] -> [0..3] -> [0..4]);
  // steps 3, 4, 5 each have exactly 1 leaving slot (slot 0, slot 1, slot 2) => 3 total describes!
  assert.equal(s12.describes, 3, 'N=12 should inspect only the 3 leaving slots across 5 steps');
  // Every store put (3 leaving collapses + 5 entering stub installs, since
  // bodies are cached as HTML) runs one reclaim pass over the <=21-record LRU,
  // describing each candidate for near-window and exemption checks.
  assert.ok(s60.describes <= 3 + (3 + 5) * 2 * 21, `LRU candidate checks stay bounded by cache size per store put, got ${s60.describes}`);
  assert.equal(s12.slotVisits, s60.slotVisits, `slotVisits must be O(1) invariant across N=12 (${s12.slotVisits}) and N=60 (${s60.slotVisits})`);
  assert.ok(s60.slotVisits > 0 && s60.slotVisits <= 60, `slotVisits must stay O(1)-bounded across 5 steps, got ${s60.slotVisits}`);
  assert.equal(s12.frameIndexes, s60.frameIndexes, `frameIndexes must be O(1) invariant across N=12 (${s12.frameIndexes}) and N=60 (${s60.frameIndexes})`);
  assert.ok(s60.frameIndexes <= 5, `frameIndexes must only touch entering slots (<= 5), got ${s60.frameIndexes}`);
});

test('Finding #12: anchorDrainMutations invalidates synchronously on hide/filter/closed-page mutations, but ignores inner virtualCollapse/virtualHydrate', () => {
  const closedTopic = makeTopic('closed1');
  const closedPage = makeEl('div', { class: 'closed-page' }, [closedTopic]);
  const nodes = [makeTopic('t0'), makeTopic('t1'), makeTopic('t2'), makeTopic('t3'), makeTopic('t4'), closedPage];
  const { ctx, board } = loadVirtualWorld(nodes);
  const pending = [];
  ctx.anchorBoardMO = { takeRecords: () => pending.splice(0, pending.length) };

  ctx.anchorMark(nodes[0]);
  assert.equal(ctx.anchorCurrent(), nodes[0]);
  const cacheBefore = ctx.anchorCache;

  // Inner childList mutation inside section.topic (virtualCollapse / virtualHydrate) must NOT invalidate anchorCache.
  pending.push({ type: 'childList', target: nodes[4] });
  assert.equal(ctx.anchorCards(), cacheBefore.list, 'inner topic childList does not invalidate anchorCache');
  assert.equal(ctx.anchorCache, cacheBefore, 'anchorCache identity preserved across inner topic mutations');

  // Records carry the attributeName a real MutationObserver reports. An
  // exemption attribute on a descendant inside section.topic must NOT invalidate anchorCache.
  pending.push({ type: 'attributes', target: nodes[0].children[0], attributeName: 'aria-pressed' });
  assert.equal(ctx.anchorCurrent(), nodes[0]);
  assert.equal(ctx.anchorCache, cacheBefore, 'descendant attribute mutation does not invalidate anchorCache');

  // Hiding or filtering anchorLast invalidates synchronously so anchorCurrent() returns null.
  nodes[0].setAttribute('data-state-filtered', '');
  pending.push({ type: 'attributes', target: nodes[0], attributeName: 'data-state-filtered' });
  assert.equal(ctx.anchorCurrent(), null, 'filtered anchorLast is synchronously dropped from anchorCurrent()');
  assert.notEqual(ctx.anchorCache, cacheBefore, 'board-child attribute mutation invalidates anchorCache');

  // Removing a topic inside .closed-page invalidates synchronously.
  const cacheAfterFilter = ctx.anchorCache;
  closedPage.removeChild(closedTopic);
  pending.push({ type: 'childList', target: closedPage });
  assert.equal(ctx.anchorCards().includes(closedTopic), false, 'removed .closed-page child dropped synchronously');
  assert.notEqual(ctx.anchorCache, cacheAfterFilter, '.closed-page childList invalidates anchorCache');
});

test('Finding #12: virtualExemptSet tracks far exempt topics and collapses them once exemption clears, and virtualPrune removes dead keys', () => {
  const nodes = Array.from({ length: 12 }, (_, i) => makeTopic(`t${i}`, { withTerm: i === 1 }));
  const { ctx, board } = loadVirtualWorld(nodes);
  const win = idx => new Set(nodes.slice(Math.max(0, idx - 2), Math.min(nodes.length, idx + 3)));
  let prev = win(0);
  ctx.anchorMark(nodes[0]);
  ctx.WsBoardVirtual.reconcile({ nearSet: prev, full: true });
  // Step to slot 5: t1 leaves near window but has .xterm so it stays exempt and mounted.
  let next = win(5);
  ctx.anchorMark(nodes[5]);
  ctx.WsBoardVirtual.reconcile({ nearSet: next, leaving: new Set([...prev].filter(x => !next.has(x))) });
  prev = next;
  assert.equal(nodes[1].hasAttribute('data-wb-virtual'), false, 'far topic with .xterm remains mounted');

  // Remove the .xterm from t1 and mark it dirty (as anchorBoardMO does on childList mutation),
  // then step to slot 6: delta reconcile re-checks only the dirtied exempt topic and collapses t1!
  const term = nodes[1].querySelector('.xterm, .tm-host');
  term.parentNode.removeChild(term);
  ctx.WsBoardVirtual.markExemptDirty(nodes[1]);
  ctx.WsBoardVirtual.resetStats();
  next = win(6);
  ctx.anchorMark(nodes[6]);
  ctx.WsBoardVirtual.reconcile({ nearSet: next, leaving: new Set([...prev].filter(x => !next.has(x))) });
  assert.equal(nodes[1].hasAttribute('data-wb-virtual'), true, 'previously exempt far topic collapses once exemption clears');
  assert.equal(ctx.WsBoardVirtual.stats().describes, 2, 'only leaving slot + 1 dirtied previously exempt slot described');

  // Remove collapsed topic t11 from board and run keyed virtualPrune.
  board.removeChild(nodes[11]);
  nodes[11].isConnected = false;
  const beforeCount = ctx.WsBoardVirtual.collapsedCount();
  const pruned = ctx.WsBoardVirtual.prune();
  assert.equal(pruned, 1, 'virtualPrune drops removed topic t11');
  assert.equal(ctx.WsBoardVirtual.collapsedCount(), beforeCount - 1);
  assert.equal(ctx.WsBoardVirtual.stats().prunes, 1);
});

test('Finding #10: WsBoardVirtual.searchRoots / detachedNodes returns detached children and stashed revisions read-only without mutating live DOM', () => {
  const nodes = Array.from({ length: 10 }, (_, i) => makeTopic(`t${i}`, {
    bodyText: `UniqueBodyPhrase-${i}`,
    entryText: `UniqueEntryPhrase-${i}`,
  }));
  const { ctx } = loadVirtualWorld(nodes);
  ctx.anchorMark(nodes[0]);
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(0, 3)), full: true });

  // Near topic t0 is mounted => searchRoots returns empty array.
  assert.equal(ctx.WsBoardVirtual.searchRoots('t0').length, 0);

  // Collapsed far topic t8 => searchRoots returns detached children without re-attaching them to live DOM.
  assert.equal(nodes[8].hasAttribute('data-wb-virtual'), true);
  assert.equal(nodes[8].children.length, 1, 'only .tophead connected');
  const roots = ctx.WsBoardVirtual.searchRoots('t8');
  assert.equal(roots.length, 2, 'returns detached .tdoc and .topic-stream');
  assert.equal(nodes[8].children.length, 1, 'live DOM remains untouched after searchRoots');
  assert.equal(roots[0].children[0].textContent, 'UniqueBodyPhrase-8');

  // After a stashed SSE update on collapsed topic t8, searchRoots returns the stashed section with latest text.
  const incomingV2 = makeTopic('t8', {
    rev: 'v2',
    bodyText: 'StashedV2BodyPhrase-8',
    entryText: 'StashedV2EntryPhrase-8',
  });
  assert.equal(ctx.virtualStashUpdate(nodes[8], incomingV2), true);
  const stashedRoots = ctx.WsBoardVirtual.searchRoots('t8');
  assert.equal(stashedRoots.length, 1);
  assert.equal(stashedRoots[0].tagName, 'SECTION');
  assert.equal(stashedRoots[0].getAttribute('data-th'), 'v2');
  assert.equal(nodes[8].hasAttribute('data-wb-virtual'), true, 'topic stays collapsed after stashed search read');
});

test('Important #4: entering SSE-updated stashed topic stays O(1) across board sizes (N=12 vs N=60) and far exempt draft counts (2 vs 20)', () => {
  function runScenario(totalTopics, farExemptCount) {
    const targetIdx = 6;
    // Place far exempt topics strictly outside both slot 0's near window [0..2]
    // and targetIdx's near window [4..8], so the entering window is identical
    // while far exempt count grows from 2 to 20.
    const exemptIndices = new Set();
    for (let i = 9; i < totalTopics && exemptIndices.size < farExemptCount; i++) {
      exemptIndices.add(i);
    }
    const nodes = Array.from({ length: totalTopics }, (_, i) =>
      makeTopic(`t${i}`, { withDraft: exemptIndices.has(i) })
    );
    const { ctx, calls } = loadVirtualWorld(nodes);
    const win = idx => new Set(nodes.slice(Math.max(0, idx - 2), Math.min(totalTopics, idx + 3)));
    const w0 = win(0);
    ctx.anchorMark(nodes[0]);
    ctx.WsBoardVirtual.reconcile({ nearSet: w0, full: true });

    // Verify target topic is collapsed and stash an SSE update onto it.
    assert.equal(nodes[targetIdx].hasAttribute('data-wb-virtual'), true);
    const incoming = makeTopic(`t${targetIdx}`, { rev: 'v2', bodyText: 'Stashed SSE v2' });
    assert.equal(ctx.virtualStashUpdate(nodes[targetIdx], incoming), true);
    assert.equal(ctx.WsBoardVirtual.hasStashed(`t${targetIdx}`), true);

    // Reset counters and navigate into the SSE-updated stashed topic.
    calls.decorate.length = 0;
    calls.wbBindBoard.length = 0;
    calls.wbForm = 0;
    calls.bindCapsuleNotes.length = 0;
    calls.applySent.length = 0;
    ctx.WsBoardVirtual.resetStats();

    const wt = win(targetIdx);
    ctx.anchorMark(nodes[targetIdx]);
    ctx.WsBoardVirtual.reconcile({ nearSet: wt, leaving: new Set([...w0].filter(x => !wt.has(x))) });
    const stats = ctx.WsBoardVirtual.stats();
    // Evicted neighbours have no resident frames to index.
    for (const node of nodes) {
      const key = node.getAttribute('data-topic');
      if (ctx.virtualEvictedMeta.has(key)) {
        assert.equal(ctx.virtualStore.has(key), false);
        assert.equal(node.hasAttribute('data-wb-stub'), true);
        assert.equal(node.childNodes.length, 1);
      }
    }

    assert.equal(nodes[targetIdx].hasAttribute('data-wb-virtual'), false, 'stashed target hydrated on navigation');
    assert.equal(calls.wbForm, 0, 'hydrating one stashed topic must never call whole-board wbForm()');
    // Cached bodies rehydrate from HTML, so each entering topic is rebound;
    // every binding stays scoped to one entering topic, never the board.
    const scoped = (list, label) => {
      assert.ok(list.includes(nodes[targetIdx]), label + ' reaches the stashed target');
      assert.ok(list.every(n => n !== null && wt.has(n)), label + ' must be scoped to hydrated entering topics only');
      assert.equal(new Set(list).size, list.length, label + ' runs once per hydrated topic');
    };
    scoped(calls.decorate, 'WsCards.decorate');
    scoped(calls.wbBindBoard, 'wbBindBoard');
    scoped(calls.bindCapsuleNotes, 'bindCapsuleNotes');
    assert.ok(calls.applySent.every(c => c.force === true), 'applySent forces its scoped refresh');
    scoped(calls.applySent.map(c => c.scope), 'applySent');
    return stats;
  }

  const s12_2 = runScenario(12, 2);
  const s60_2 = runScenario(60, 2);
  const s60_20 = runScenario(60, 20);

  for (const [label, s] of [['N=12,exempt=2', s12_2], ['N=60,exempt=2', s60_2], ['N=60,exempt=20', s60_20]]) {
    assert.equal(s.prunes, 0, `${label}: zero prunes on navigation`);
    assert.equal(s.fullReconciles, 0, `${label}: zero full reconciles on navigation`);
    assert.equal(s.deltaReconciles, 1, `${label}: single delta reconcile`);
  }
  assert.equal(s12_2.slotVisits, s60_2.slotVisits, `slotVisits flat across board sizes N=12 (${s12_2.slotVisits}) vs N=60 (${s60_2.slotVisits})`);
  assert.equal(s60_2.slotVisits, s60_20.slotVisits, `slotVisits flat across far exempt counts 2 (${s60_2.slotVisits}) vs 20 (${s60_20.slotVisits})`);
  // One reclaim pass over the <=21-record LRU per store put (3 leaving
  // collapses + up to 5 entering stub installs), two describes per candidate.
  const lruBound = s12_2.describes + (3 + 5) * 2 * 21;
  assert.ok(s60_2.describes <= lruBound, `LRU work is bounded by cache size, got ${s60_2.describes}`);
  assert.ok(s60_20.describes <= lruBound, `far exemptions do not cause a board-wide scan, got ${s60_20.describes}`);
  assert.ok(s60_2.frameIndexes <= s12_2.frameIndexes, `resident frameIndexes bounded across board sizes N=12 (${s12_2.frameIndexes}) vs N=60 (${s60_2.frameIndexes})`);
  assert.ok(s60_20.frameIndexes <= s12_2.frameIndexes, `resident frameIndexes bounded across far exempt counts 2 (${s60_2.frameIndexes}) vs 20 (${s60_20.frameIndexes})`);
});
