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
    get previousSibling() {
      if (!this.parentNode) return null;
      const idx = this.parentNode.childNodes.indexOf(this);
      return idx > 0 ? this.parentNode.childNodes[idx - 1] : null;
    },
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
      if (sel === '.opt[data-opt]') return el.classList.contains('opt') && el.hasAttribute('data-opt');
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
        if (sel === 'section.topic' && p.tagName === 'SECTION' && p.classList.contains('topic')) return p;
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
          else if (sel === 'section.topic[data-wb-virtual]') hit = c.matches(sel) && c.hasAttribute('data-wb-virtual');
          else if (sel === 'details.entry-panel, div.entry-panel') hit = ['DETAILS', 'DIV'].includes(c.tagName) && c.classList.contains('entry-panel');
          else if (sel.includes('.opt[data-opt][aria-pressed="true"]')) hit = c.classList.contains('opt') && c.hasAttribute('data-opt') && c.getAttribute('aria-pressed') === 'true';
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
    boardChoiceResetNotice: () => {},
    queueDraft: () => {},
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
  // Preserve explicit delivery probes for individual ledger tests.
  if (extra.ctx?.wsWritePhase) ctx.wsWritePhase = extra.ctx.wsWritePhase;
  ctx.anchorSized.bounded = true;
  return { ctx, board, bcol, calls };
}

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

function savedCardsFilter(board) {
  // Run the Cards bootstrap and toolbar fragments in their own closure before
  // installing the board anchor, as on a cold mount.
  const src = ['cards.js', 'cards-toolbar.js', 'cards-toolbar-swap.js'].map(f =>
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

function observedBoard(topics) {
  const listeners = new Map();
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
    doc: {
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, new Set());
        listeners.get(type).add(fn);
      },
    },
    ctx: {
      MutationObserver,
      requestAnimationFrame(fn) { frames.set(++id, fn); return id; },
      cancelAnimationFrame(key) { frames.delete(key); },
    },
  });
  const { ctx } = world;
  function fire(type, target = ctx.doc) {
    for (const fn of listeners.get(type) || []) fn({ type, target });
  }
  function deliver(records) {
    const changes = records.map(r => ({ type: 'childList', addedNodes: [], removedNodes: [], ...r }));
    for (const observer of observers) {
      const batch = changes.filter(({ target, type, attributeName }) => {
        for (let n = target; n; n = n.parentNode) {
          const options = observer.roots.get(n);
          if (!options || (n !== target && !options.subtree)) continue;
          if (type === 'childList' && options.childList) return true;
          if (type === 'attributes' && (options.attributes || options.attributeFilter) &&
              (!options.attributeFilter || options.attributeFilter.includes(attributeName))) return true;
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
  return { ...world, fire, deliver, drain, ledger: ctx.wsResidencyLedger, virtual: ctx.WsBoardVirtual };
}

function loadStream(ctx) {
  delete ctx.wbHistory;
  Object.assign(ctx.doc, { querySelectorAll: sel => ctx.doc.body.querySelectorAll(sel) });
  Object.assign(ctx, {
    document: ctx.doc, innerHeight: 800, getComputedStyle: () => ({ overflowY: 'visible' }),
    addEventListener() {}, removeEventListener() {}, CustomEvent: class {},
  });
  vm.runInContext(readAssetSource('wswhiteboard', 'stream.js'), ctx);
}

function appendHistory(topic, size) {
  const host = topic.appendChild(makeEl('div', { class: 'wb-history', 'data-history': topic.getAttribute('data-topic') }));
  host.addEventListener = host.dispatchEvent = () => {};
  const live = host.appendChild(makeEl('div', { class: 'history-live' }));
  for (let i = 0; i < size; i++) {
    const row = live.appendChild(makeEl('article', { class: 'timeline-row', 'data-row': 'e' + (i + 1) },
      [makeEl('div', {}, [makeEl('span')])]));
    row.getBoundingClientRect = () => ({ top: i * 10 - 10, bottom: i * 10, height: 10 });
  }
  return { host, live };
}

// Count both production paths, including recursive structural row walks.
// The test oracle keeps the original countDomNodes and never charges its reads.
function observeWalks(ctx) {
  const ledger = ctx.wsResidencyLedger;
  let sections = 0, rows = 0;
  function watch(original) {
    return function (node, ...args) {
      if (ctx.topicKey(node) !== null &&
          (!node.hasAttribute('data-wb-virtual') || node.children.some(child => !child.matches('.tophead')))) sections++;
      if (node?.matches?.('.timeline-row, .wb-history-spacer')) rows++;
      return original.call(this, node, ...args);
    };
  }
  ledger.countDomNodes = watch(ledger.countDomNodes);
  ctx.virtualRetainedNodes = watch(ctx.virtualRetainedNodes);
  return function take() {
    const sample = { sections, rows };
    sections = rows = 0;
    return sample;
  };
}

module.exports = {
  makeEl, makeTopic, makeCard, loadVirtualWorld, createElement, retainedTopic,
  savedCardsFilter, observedBoard, loadStream, appendHistory, observeWalks,
};
