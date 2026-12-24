const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const src = [
  'wb/layout-phase.js',
  'dashboard-board-virtual.js',
  'dashboard-board-stub.js',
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
    listeners: {},
    addEventListener(type, fn) { (el.listeners[type] ||= []).push(fn); },
    open: false,
    scrollTop: 0,
    style: { setProperty() {}, removeProperty() {}, getPropertyValue() { return ''; } },
    get textContent() { return (map.get('data-fixture-text') || '') + el.children.map(c => c.textContent).join(''); },
    get outerHTML() {
      const attrs = new Map(map); attrs.set('class', el.className); if (el.id) attrs.set('id', el.id);
      return '<' + tag + Array.from(attrs, ([k,v]) => ' ' + k + '="' + String(v).replace(/&/g, '&amp;').replace(/"/g, '&quot;') + '"').join('') + '>' + el.childNodes.map(n => n.outerHTML).join('') + '</' + tag + '>';
    },
    get firstElementChild() { return el.children[0] || null; },
    insertBefore(child, before) {
      if (!before) return el.appendChild(child);
      if (child.parentNode) child.parentNode.removeChild(child);
      el.childNodes.splice(el.childNodes.indexOf(before), 0, child); child.parentNode = el; return child;
    },
    get attributes() { return Array.from(map.entries(), ([name, value]) => ({ name, value: String(value) })); },
    get children() { return this.childNodes.filter(c => c.nodeType === 1); },
    get firstChild() { return this.childNodes[0] || null; },
    get nextSibling() {
      if (!this.parentNode) return null;
      const idx = this.parentNode.childNodes.indexOf(this);
      return idx >= 0 ? this.parentNode.childNodes[idx + 1] || null : null;
    },
    classList: {
      contains(c) { return (el.className || '').split(/\s+/).includes(c); },
      add(c) { const p = (el.className || '').split(/\s+/).filter(Boolean); if (!p.includes(c)) p.push(c); el.className = p.join(' '); },
      remove(c) { el.className = (el.className || '').split(/\s+/).filter(x => x && x !== c).join(' '); },
    },
    hasAttribute(k) { return map.has(k); },
    getAttribute(k) { return map.has(k) ? String(map.get(k)) : null; },
    setAttribute(k, v) { map.set(k, String(v)); if (k === 'class') el.className = String(v); if (k === 'id') el.id = String(v); },
    removeAttribute(k) { map.delete(k); },
    appendChild(child) { if (child.parentNode) child.parentNode.removeChild(child); child.parentNode = el; el.childNodes.push(child); return child; },
    removeChild(child) { const i = el.childNodes.indexOf(child); if (i >= 0) el.childNodes.splice(i, 1); child.parentNode = null; return child; },
    replaceChild(next, old) {
      if (next.parentNode) next.parentNode.removeChild(next);
      const i = el.childNodes.indexOf(old);
      if (i >= 0) { el.childNodes[i] = next; next.parentNode = el; old.parentNode = null; }
      return old;
    },
    contains(other) { for (let p = other; p; p = p.parentNode) if (p === el) return true; return false; },
    matches(sel) {
      if (sel.includes('section.topic') && el.tagName === 'SECTION' && el.classList.contains('topic')) return true;
      if (sel.includes('.tophead') && el.classList.contains('tophead')) return true;
      return false;
    },
    closest(sel) {
      for (let n = el; n; n = n.parentNode) {
        if ((sel === '.wb-entry' || sel === '.wb-entry[data-panel]') && n.classList.contains('wb-entry')) return n;
        if ((sel === 'section.topic[data-topic]' || sel === 'section.topic' || sel === '.topic') && n.classList.contains('topic')) return n;
      }
      return null;
    },
    querySelector(sel) {
      // Inserted-node binding uses a selector list as an existence check.
      if (sel.includes(', ')) {
        for (const part of sel.split(', ')) {
          const match = el.querySelector(part);
          if (match) return match;
        }
        return null;
      }
      if (sel === ':scope > .tophead') return el.children.find(c => c.classList.contains('tophead')) || null;
      return el.querySelectorAll(sel)[0] || null;
    },
    querySelectorAll(sel) {
      if (sel.startsWith(':scope > ')) {
        let nodes = [el];
        for (const part of sel.slice(9).split(' > ')) nodes = nodes.flatMap(n => n.children.filter(c => c.classList.contains(part.slice(1))));
        return nodes;
      }
      const out = [];
      const topic = /^section\.topic\[data-topic="([^"]*)"\]$/.exec(sel);
      (function walk(node) {
        for (const c of node.children) {
          const isTopic = c.tagName === 'SECTION' && c.classList.contains('topic');
          let hit = false;
          if (topic) hit = isTopic && c.getAttribute('data-topic') === topic[1];
          else if (sel === 'section.topic[data-wb-stub]') hit = isTopic && c.hasAttribute('data-wb-stub');
          else if (sel === 'section.topic[data-topic]') hit = isTopic && c.hasAttribute('data-topic');
          else if (sel === 'button.pfmention') hit = c.tagName === 'BUTTON' && c.classList.contains('pfmention');
          else if (sel === 'button[data-bpc-trigger]') hit = c.tagName === 'BUTTON' && c.hasAttribute('data-bpc-trigger');
          else if (sel === '.bpc-pill-slot[data-bpc-key]') hit = c.classList.contains('bpc-pill-slot') && c.hasAttribute('data-bpc-key');
          else if (sel === '[data-panel-note-slot]') hit = c.hasAttribute('data-panel-note-slot');
          else if (/^\.[\w-]+$/.test(sel)) hit = c.classList.contains(sel.slice(1));
          else if (sel === 'article.wb-entry') hit = c.tagName === 'ARTICLE' && c.classList.contains('wb-entry');
          else if (sel === 'details') hit = c.tagName === 'DETAILS';
          else if (sel.startsWith('#')) hit = c.id === sel.slice(1);
          if (hit) out.push(c);
          walk(c);
        }
      })(el);
      return out;
    },
    cloneNode(deep) {
      const clone = makeEl(tag, Object.fromEntries(map.entries()));
      clone.id = el.id; clone.className = el.className; clone.open = el.open;
      if (deep) for (const c of el.childNodes) clone.appendChild(c.cloneNode(true));
      return clone;
    },
  };
  for (const c of children) el.appendChild(c);
  return el;
}

function fullTopic(name, rev = 'v1') {
  return makeEl('section', { class: 'topic', id: `topic-${name}`, 'data-topic': name, 'data-th': rev }, [
    makeEl('div', { class: 'tophead', 'data-rev': rev }),
    makeEl('div', { class: 'tdoc', 'data-rev': rev }, [makeEl('div', { id: `item-${name}` })]),
  ]);
}

function stubTopic(name, rev = 'v1') {
  return makeEl('section', { class: 'topic', id: `topic-${name}`, 'data-topic': name, 'data-th': rev, 'data-wb-virtual': '1', 'data-wb-stub': '1' }, [
    makeEl('div', { class: 'tophead', 'data-rev': rev }),
  ]);
}

const taskQueue = [];
async function flush() {
  await new Promise(r => setImmediate(r));
  while (taskQueue.length) {
    taskQueue.shift()();
    await Promise.resolve();
  }
}

// world serves a board of names: the first `whole` drawn in full, the rest
// as stubs; the fetch answers each stub's full section from `server`.
function world(names, whole, opts = {}) {
  function paletteTerms(n) {
    if (opts.panelNotes) {
      n.appendChild(makeEl('div', {class:'topic-stream'}, [
        makeEl('article', {class:'wb-entry', 'data-panel':'547'}, [
          makeEl('span', {class:'entry-recap', 'data-fixture-text':'Panel recap'}),
          makeEl('button', {class:'ibtn pfmention', 'data-bpc-trigger':'', 'data-bpc-kind':'panel'}),
          makeEl('span', {class:'bpc-pill-slot', 'data-panel-note-slot':''}),
        ]),
      ]));
    }
    if (opts.entryIds) {
      const item = n.querySelector('#item-' + n.getAttribute('data-topic'));
      if (item) item.id = 'e' + (Number(n.getAttribute('data-topic')) + 1);
    }
    if (!opts.paletteTerms) return n;
    const name = n.getAttribute('data-topic'), doc = n.querySelector('.tdoc');
    if (doc) {
      doc.appendChild(makeEl('div', {class:'doc-body', 'data-fixture-text': `body-${name}`}));
      n.appendChild(makeEl('div', {class:'topic-stream'}, [
        makeEl('article', {class:'wb-entry', id:`entry-${name}`}, [
          makeEl('div', {class:'entry-text', 'data-fixture-text': `entry-${name}`}),
        ]),
      ]));
    }
    return n;
  }
  const nodes = names.map((n, i) => (i < whole ? paletteTerms(fullTopic(n)) : stubTopic(n)));
  // opts.docked: stubs the board placed outside its region (a docked card).
  const docked = (opts.docked || []).map(n => stubTopic(n));
  const board = makeEl('div', { id: 'r-board', class: 'r-board' }, nodes);
  const bcol = makeEl('div', { id: 'bcol' }, [board]);
  const dock = makeEl('div', { id: 'dock' }, docked);
  const body = makeEl('body', {}, [bcol, dock]);
  const server = Object.assign({}, ...names.concat(opts.docked || []).map(n => ({ [n]: 'v1' })), opts.server || {});
  const parsed = new Map();
  const calls = { fetches: [], timers: [], mounted: [], connected: [], frames: [], parsed: [] };
  // opts.raf: frames run by hand (runFrame); opts.parseMs: each parse advances the clock.
  const clock = { t: 0 };
  const canon = () => ({ topics: Object.fromEntries(nodes.map(n => [n.getAttribute('data-topic'), n.cloneNode(true)])) });
  const ctx = {
    window: null,
    rid: 'sess',
    location: { pathname: '/s/sess/', search: opts.search || '' },
    performance: { now: () => clock.t },
    doc: {
      activeElement: null,
      documentElement: makeEl('html'),
      body,
      querySelector: () => null,
      querySelectorAll: sel => body.querySelectorAll(sel),
      createElement(tag) {
        if (tag !== 'template') return makeEl(tag);
        const tpl = { content: { firstElementChild: null, childNodes: [] } };
        Object.defineProperty(tpl, 'innerHTML', { set(html) {
          clock.t += opts.parseMs || 0;
          const fixture = parsed.get(html);
          const fragment = makeEl('fragment'); fragment.nodeType = 11;
          if (fixture) fragment.appendChild(fixture.cloneNode(true));
          else {
            const stack = [fragment];
            for (const token of html.match(/<[^>]+>/g) || []) {
              if (token.startsWith('</')) { if (stack.length > 1) stack.pop(); continue; }
              const tag = /^<([\w-]+)/.exec(token)[1], attrs = {};
              for (const m of token.matchAll(/([\w-]+)="([^"]*)"/g)) attrs[m[1]] = m[2].replace(/&quot;/g, '"').replace(/&amp;/g, '&');
              const el = makeEl(tag, attrs); stack[stack.length-1].appendChild(el); stack.push(el);
            }
          }
          const node = fragment.firstElementChild;
          if (node && node.tagName === 'SECTION') calls.parsed.push(node.getAttribute('data-topic'));
          tpl.content = fragment;
        } });
        return tpl;
      },
    },
    fetch(url) {
      calls.fetches.push(url);
      const fail = opts.failures && opts.failures-- > 0;
      const names = new URL(url, 'http://x').searchParams.getAll('name');
      const topics = names.filter(n => n in server).map(n => {
        const html = `<section data-topic="${n}" data-th="${server[n]}">`;
        parsed.set(html, paletteTerms(fullTopic(n, server[n])));
        return { name: n, hash: server[n], html };
      });
      return Promise.resolve({ ok: !fail, status: fail ? 503 : 200, json: () => Promise.resolve({ topics }) });
    },
    setTimeout(fn, ms) { calls.timers.push({ fn, ms }); return calls.timers.length; },
    clearTimeout() {},
    $: id => (id === 'bcol' ? bcol : id === 'r-board' ? board : board.querySelector(`#${id}`)),
    region: name => (name === 'board' ? board : null),
    topicKey: n => (n && n.nodeType === 1 && n.tagName === 'SECTION' && n.classList.contains('topic') && n.hasAttribute('data-topic') ? n.getAttribute('data-topic') : null),
    topicSeen: n => n.getAttribute('data-th'),
    reducedMotion: () => true,
    boardPending: {},
    boardFlushViewed: () => {},
    boardSnap: null,
    unmountFrames: () => {},
    mountFrames: sec => calls.mounted.push(sec.getAttribute('data-topic')),
    mountFramesPaced: sec => calls.mounted.push(sec.getAttribute('data-topic')),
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
    getComputedStyle: () => ({ overflowY: 'auto', paddingTop: '0' }),
    // dashboard-stream.js's connected(on), which the stub module chains onto.
    connected: on => calls.connected.push(on),
    encodeURIComponent, URL, Promise, Date, Math, Set, Map, Array, Object, String, Number, Infinity, isNaN, parseFloat, Error,
  };
  ctx.window = ctx;
  ctx.MessageChannel = class {
    constructor() {
      this.port1 = { close() {} };
      this.port2 = { close() {}, postMessage: () => taskQueue.push(() => this.port1.onmessage()) };
    }
  };
  if (opts.raf) {
    ctx.requestAnimationFrame = fn => { calls.frames.push(fn); return fn; };
    ctx.cancelAnimationFrame = fn => { const i = calls.frames.indexOf(fn); if (i >= 0) calls.frames.splice(i, 1); };
  }
  if (opts.store) ctx.sessionStorage = { getItem: k => (k in opts.store ? opts.store[k] : null), setItem: (k, v) => { opts.store[k] = String(v); }, removeItem: k => { delete opts.store[k]; } };
  ctx.wbHistory = { capture: () => [], init: () => {}, restore: () => {} };
  ctx.WsCards = { isDocked: () => false, decorate: () => {} };
  vm.createContext(ctx);
  if (opts.ledger) vm.runInContext(fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/residency-ledger.js'), 'utf8'), ctx);
  vm.runInContext(src, ctx);
  // This clock counts stub pacing callbacks and retries. Drive layout at
  // each tick separately so rich-content writes don't count as stub slices.
  const layout = ctx.wsLayoutScheduler;
  layout.holdFrames();
  ctx.anchorSized.bounded = true;
  ctx.boardRendered = canon();
  ctx.boardLatest = { hash: 'h', html: canon() };
  return {
    ctx, nodes, docked, board, server, calls, clock,
    markNear(idx) {
      ctx.anchorMark(nodes[idx]);
      const nearSet = new Set(nodes.slice(Math.max(0, idx - 2), Math.min(nodes.length, idx + 3)));
      ctx.virtualReconcile({ nearSet });
    },
    runTimers() { const t = calls.timers.splice(0); t.forEach(x => x.fn()); layout.flush(); return t; },
    runFrame() { const f = calls.frames.splice(0); f.forEach(fn => fn()); layout.flush(); return f.length; },
  };
}

module.exports = { makeEl, fullTopic, stubTopic, flush, world };
