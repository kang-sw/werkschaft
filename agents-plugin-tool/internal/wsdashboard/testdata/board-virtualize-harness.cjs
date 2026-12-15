const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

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

module.exports = { makeEl, makeTopic, makeCard, loadVirtualWorld, createElement };
