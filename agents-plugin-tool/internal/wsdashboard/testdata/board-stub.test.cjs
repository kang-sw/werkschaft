// Viewport-first board stubs (dashboard-board-stub.js): the framed page's far
// topics arrive as stubs whose bodies one batched fetch fills, mounting
// through the board's virtualization; production sources only.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const src = [
  'dashboard-board-virtual.js',
  'dashboard-board-stub.js',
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
  if (opts.raf) ctx.requestAnimationFrame = fn => { calls.frames.push(fn); return calls.frames.length; };
  if (opts.store) ctx.sessionStorage = { getItem: k => (k in opts.store ? opts.store[k] : null), setItem: (k, v) => { opts.store[k] = String(v); }, removeItem: k => { delete opts.store[k]; } };
  ctx.wbHistory = { capture: () => [], init: () => {}, restore: () => {} };
  ctx.WsCards = { isDocked: () => false, decorate: () => {} };
  vm.createContext(ctx);
  if (opts.ledger) vm.runInContext(fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/residency-ledger.js'), 'utf8'), ctx);
  vm.runInContext(src, ctx);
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
    runTimers() { const t = calls.timers.splice(0); t.forEach(x => x.fn()); return t; },
    runFrame() { const f = calls.frames.splice(0); f.forEach(fn => fn()); return f.length; },
  };
}

const names = Array.from({ length: 10 }, (_, i) => `t${i}`);
const stub = n => n.hasAttribute('data-wb-stub');
const collapsed = n => n.hasAttribute('data-wb-virtual');
const body = n => n.children.length > 1;

test('the idle fill installs every stub body in one request: near stubs mount, far ones hydrate at once on scroll-near', async () => {
  const w = world(names, 4);
  // Loading the page schedules the fill; its timer runs at idle.
  assert.equal(w.calls.timers.length, 1);
  w.markNear(1); // t0..t3 near: no stub near
  assert.equal(w.calls.fetches.length, 0, 'no stub near: nothing fetched before idle');
  w.runTimers();
  assert.equal(w.calls.fetches.length, 1);
  assert.deepEqual(new URL(w.calls.fetches[0], 'http://x').searchParams.getAll('name'), names.slice(4));
  assert.ok(w.calls.fetches[0].startsWith('/s/sess/board/topics?'));
  await flush();
  for (const n of w.nodes.slice(4)) {
    assert.equal(stub(n), false, 'filled stub loses data-wb-stub');
    assert.equal(collapsed(n), true, 'far filled stub stays a collapsed card');
    assert.equal(w.ctx.WsBoardVirtual.hasStashed(n.getAttribute('data-topic')), true, 'its body waits as the stashed body');
    const k = n.getAttribute('data-topic');
    assert.equal(stub(w.ctx.boardRendered.topics[k]), false, 'canonical input takes the full topic');
    assert.equal(w.ctx.boardRendered.topics[k].children.length, 2);
    assert.equal(stub(w.ctx.boardLatest.html.topics[k]), false);
  }
  assert.equal(w.calls.timers.length, 0, 'no stub left: no further fill');
  // Scrolling near a filled stub mounts its body synchronously: no fetch,
  // no frame between the head and the body (zero visual jump).
  w.markNear(8);
  assert.equal(collapsed(w.nodes[8]), false);
  assert.equal(body(w.nodes[8]), true);
  assert.equal(w.nodes[8].children[1].getAttribute('data-rev'), 'v1');
  assert.equal(w.calls.fetches.length, 1);
});

test('a stub wanted before the fill (scrolled near) fetches at once, shares one request, and mounts on arrival', async () => {
  const w = world(names, 3);
  w.markNear(2); // t3, t4 near and still stubs
  assert.equal(w.calls.fetches.length, 1, 'near stubs fetch at once');
  assert.equal(w.ctx.virtualHydrate(w.nodes[3]), false, 'a stub without its body stays collapsed');
  w.runTimers(); // the idle fill shares the request in flight
  assert.equal(w.calls.fetches.length, 1);
  assert.equal(stub(w.nodes[3]) && collapsed(w.nodes[3]) && !body(w.nodes[3]), true, 'stub keeps its head until the body arrives');
  await flush();
  for (const i of [3, 4]) {
    assert.equal(stub(w.nodes[i]), false);
    assert.equal(collapsed(w.nodes[i]), false, 'wanted stub mounts on arrival');
    assert.equal(body(w.nodes[i]), true);
  }
  assert.ok(w.calls.mounted.includes('t3') && w.calls.mounted.includes('t4'));
  assert.equal(collapsed(w.nodes[9]) && !stub(w.nodes[9]), true, 'far stub filled, still collapsed');
});

test('a failed fill retries with backoff and keeps the stubs intact', async () => {
  const w = world(names, 8, { failures: 1 });
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 1);
  assert.equal(stub(w.nodes[8]), true);
  assert.equal(w.calls.timers.length, 1);
  assert.equal(w.calls.timers[0].ms, 2000);
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 2);
  assert.equal(stub(w.nodes[8]) || stub(w.nodes[9]), false);
});

test('after four failures in a row the fill stops (an older daemon 404s) until the stream opens again', async () => {
  const opts = { failures: 99 };
  const w = world(names, 8, opts);
  for (let i = 0; i < 4; i++) { w.runTimers(); await flush(); }
  assert.equal(w.calls.fetches.length, 4);
  assert.equal(w.calls.timers.length, 0, 'the fourth failure schedules no retry');
  assert.equal(await w.ctx.boardStubLoadAll(), 0);
  w.ctx.virtualHydrate(w.nodes[9]); // a wanted stub asks again
  await flush();
  assert.equal(w.calls.fetches.length, 4, 'a stopped fill sends nothing, wanted or not');
  assert.equal(stub(w.nodes[9]), true);
  // A drop is no reopen; the stream's reopen resets the count and refills.
  w.ctx.connected(false);
  assert.equal(w.calls.timers.length, 0);
  opts.failures = 0;
  w.ctx.connected(true);
  assert.deepEqual(w.calls.connected, [false, true], 'the stream\'s own connected still runs');
  assert.equal(w.calls.timers.length, 1, 'the reopen schedules the fill');
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 5);
  assert.equal(stub(w.nodes[8]) || stub(w.nodes[9]), false);
  // A reopen with nothing stopped schedules nothing.
  w.ctx.connected(true);
  assert.equal(w.calls.timers.length, 0);
});

test('an answer from a newer render than the stub is left for the stream; a matching one fills', async () => {
  const w = world(names, 8, { server: { t9: 'v2' } });
  w.runTimers();
  await flush();
  assert.equal(stub(w.nodes[8]), false, 'the matching answer fills');
  assert.equal(stub(w.nodes[9]), true, 'the t9 answer (v2) does not match the stub (v1)');
  assert.equal(w.ctx.WsBoardVirtual.hasStashed('t9'), false);
  assert.equal(w.ctx.boardRendered.topics.t9.hasAttribute('data-wb-stub'), true, 'the canonical input keeps the stub');
  assert.equal(w.calls.timers.length, 0, 'a mismatch does not schedule a refill');
  assert.equal(w.calls.fetches.length, 1);
  // The stream then brings v2: it lands on the stub as any collapsed card update.
  assert.equal(w.ctx.virtualStashUpdate(w.nodes[9], fullTopic('t9', 'v2')), true);
  assert.equal(stub(w.nodes[9]), false);
  assert.equal(w.nodes[9].getAttribute('data-th'), 'v2');
});

test('a stub the board placed outside its region (docked) fills in place, its node kept', async () => {
  const w = world(names, 10, { docked: ['d0'] });
  const wrapped = [];
  w.ctx.WsCards.wrap = n => wrapped.push(n.getAttribute('data-topic'));
  const sec = w.docked[0];
  assert.equal(w.ctx.virtualFindTopic('d0'), null, 'the board region does not hold it');
  w.runTimers();
  await flush();
  assert.deepEqual(new URL(w.calls.fetches[0], 'http://x').searchParams.getAll('name'), ['d0']);
  assert.equal(w.docked[0], sec);
  assert.equal(sec.parentNode.id, 'dock', 'the gallery keeps the same node');
  assert.equal(stub(sec) || collapsed(sec), false, 'the docked stub is a whole card');
  assert.equal(body(sec), true);
  assert.equal(sec.children[1].getAttribute('data-rev'), 'v1');
  assert.deepEqual(wrapped, ['d0'], 'wrapped as morphBoard wraps a docked topic');
  assert.ok(w.calls.mounted.includes('d0'), 'its frames mount');
  assert.equal(w.ctx.WsBoardVirtual.hasStashed('d0'), false, 'the virtualization leaves a docked card alone');
  assert.equal(w.calls.timers.length, 0);
});

test('a stream update to a stub is never dropped: far stubs stash it, and the fill never overwrites it', async () => {
  const w = world(names, 4, { server: { t9: 'v1' } });
  w.markNear(0);
  // The stream brings t9 v2 before the fill: morphBoard stashes it on the far
  // collapsed card, which stops being a stub.
  assert.equal(w.ctx.virtualStashUpdate(w.nodes[9], fullTopic('t9', 'v2')), true);
  assert.equal(stub(w.nodes[9]), false, 'the stashed update strips data-wb-stub');
  assert.equal(w.nodes[9].getAttribute('data-th'), 'v2');
  // A near stub is not stashed: morphBoard replaces it with the full topic.
  w.markNear(5);
  const near = w.nodes[4];
  assert.equal(w.ctx.virtualStashUpdate(near, fullTopic('t4', 'v2')), false);
  w.runTimers();
  await flush();
  assert.ok(!new URL(w.calls.fetches[0], 'http://x').searchParams.getAll('name').includes('t9'), 'a stashed update is no stub to fill');
  w.markNear(9);
  assert.equal(w.nodes[9].children[1].getAttribute('data-rev'), 'v2', 'the stream revision mounts, not the fill');
  // An answer naming a topic that is no longer a stub is ignored.
  assert.equal(w.ctx.boardStubInstall([{ name: 't9', hash: 'v1', html: '<x>' }]), 0);
});

test('search fills stubs first so their bodies are searchable; jumps wait on the fill', async () => {
  const w = world(names, 6);
  assert.equal(w.ctx.WsBoardVirtual.searchRoots('t7').length, 0, 'a stub has no body to search');
  const wait = w.ctx.boardStubWait();
  assert.ok(wait && typeof wait.then === 'function');
  const searched = w.ctx.WsBoardVirtual.hydrateLazySearch();
  assert.equal(w.calls.fetches.length, 1, 'search and jump share one fill');
  assert.equal(await searched, 4);
  assert.equal(await wait, 4);
  assert.equal(w.ctx.WsBoardVirtual.searchRoots('t7').length, 1, 'filled stub body is a search root');
  assert.equal(w.ctx.boardStubWait(), null, 'no stub left: jumps do not wait');
  assert.equal(await w.ctx.WsBoardVirtual.hydrateLazySearch(), 0);
  // An id inside a filled far stub's body hydrates it for a jump.
  assert.equal(w.ctx.virtualHydrateForTarget('item-t9'), true);
  assert.equal(collapsed(w.nodes[9]), false);
});

// boardJump (dashboard-frames.js) against stubs: production function only.
function func(source, name, indent = '  ') {
  const found = source.match(new RegExp('\\n' + indent + 'function ' + name + '\\([\\s\\S]*?\\n' + indent + '\\}\\n'));
  assert.ok(found, 'missing production function ' + name);
  return found[0];
}

test('boardJump to a target inside a stub body waits for the fill, then jumps', async () => {
  const nodes = {}, events = [];
  let resolveFill;
  const target = id => ({ id, tagName: 'DIV', classList: { contains: () => false }, hasAttribute: () => false, closest: () => null, scrollIntoView() { events.push('scroll:' + id); } });
  const context = vm.createContext({
    BoardViewport: { beginUpdate() { return {}; }, commitUpdate() {} },
    window: {}, doc: { body: { classList: { contains: () => false } } }, grid: null, tkApi: null,
    $: id => nodes[id] || null, boardBoxes: () => [], inBoard: n => !!n && Object.values(nodes).includes(n),
    virtualHydrateForTarget: id => { events.push('hydrate:' + id); return false; },
    boardStubWait: () => (Object.keys(nodes).length ? null : new Promise(r => { resolveFill = r; })),
  });
  vm.runInContext(func(readAssetSource('wsdashboard', 'dashboard.js'), 'cancelBoardJump') + func(readAssetSource('wsdashboard', 'dashboard.js'), 'boardJump'), context);
  assert.equal(context.boardJump('item-44'), true, 'the jump is handled while the stubs fill');
  assert.deepEqual(events.filter(e => e.startsWith('scroll')), []);
  nodes['item-44'] = target('item-44');
  resolveFill(3);
  await flush();
  assert.ok(events.includes('scroll:item-44'), 'jumps once the stub bodies arrive');
  assert.equal(events.filter(e => e === 'hydrate:item-44').length, 2, 'the second pass hydrates the filled stub');
  // Nothing filled: no second pass, no loop.
  delete nodes['item-44'];
  events.length = 0;
  assert.equal(context.boardJump('item-55'), true);
  resolveFill(0);
  await flush();
  assert.deepEqual(events, ['hydrate:item-55', 'hydrate:check-55']);
});

// --- paced install and anchor-first fetch order ------------------------------
const many = n => Array.from({ length: n }, (_, i) => `t${i}`);
const fetched = w => new URL(w.calls.fetches[w.calls.fetches.length - 1], 'http://x').searchParams.getAll('name');
const stubsLeft = w => w.nodes.filter(stub).length;
// revOf mounts sec's body (stashed or evicted) and reads its revision.
const revOf = (w, sec) => {
  w.ctx.virtualHydrate(sec, { immediate: true });
  return sec.children[1] && sec.children[1].getAttribute('data-rev');
};

test('stub fetches go nearest the saved anchor first, wanted and docked ahead', async () => {
  const store = { 'ws.dashboard.board-card./s/sess/': 't:t12' };
  const w = world(many(20), 0, { store, docked: ['d0'] });
  // Before the anchor restores, the saved key orders the fetch in bounded batches (<= 12).
  w.ctx.anchorKey = null;
  w.ctx.boardStubLoadAll();
  const got = fetched(w);
  assert.equal(got.length, 12, 'first batch stays within STUB_BATCH=12');
  assert.equal(got[0], 'd0', 'a docked stub goes ahead of the board');
  assert.deepEqual(got.slice(1, 6), ['t12', 't11', 't13', 't10', 't14']);
  await flush();
  w.runTimers();
  await flush();
  const got2 = fetched(w);
  assert.equal(got2.length, 9, 'remaining 9 stubs follow in the next bounded batch');
  assert.equal(new Set(got.concat(got2)).size, 21, 'both bounded batches cover every stub once');
  assert.deepEqual(got2.slice(-2), ['t2', 't1'], 'the farthest non-visible topics go last');
  // No anchor at all: board order from the first topic, as before.
  const w2 = world(many(12), 0);
  w2.ctx.anchorKey = null;
  w2.ctx.boardStubLoadAll();
  assert.deepEqual(fetched(w2), many(12));
  // A wanted stub goes first wherever it stands.
  const w3 = world(many(12), 0, { store: { 'ws.dashboard.board-card./s/sess/': 't:t2' } });
  w3.ctx.anchorKey = null;
  w3.ctx.stubSt().want.add('t9');
  w3.ctx.boardStubLoadAll();
  assert.deepEqual(fetched(w3).slice(0, 3), ['t9', 't2', 't1']);
});

test('a frame page with &anchor= keeps the anchor store key of its plain frame URL', () => {
  const w = world(many(4), 4, { search: '?frame=1&anchor=t2' });
  assert.equal(w.ctx.ANCHOR_STORE, 'ws.dashboard.board-card./s/sess/?frame=1');
  assert.equal(world(many(4), 4, { search: '?frame=1' }).ctx.ANCHOR_STORE, 'ws.dashboard.board-card./s/sess/?frame=1');
});

test('the paced install fills near stubs at once and the rest in budgeted slices, one per frame', async () => {
  const w = world(many(40), 4, { raf: true, parseMs: 2 });
  w.markNear(4); // t4..t6 near: wanted at once
  w.calls.frames.length = 0;
  const reconciles = () => w.ctx.virtualStats.fullReconciles;
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 1, 'first request fetches only a bounded viewport-first batch');
  assert.equal(fetched(w).length, 12, 'bounded batch avoids monolithic 36-topic fetch');
  assert.deepEqual(fetched(w).slice(0, 3), ['t4', 't5', 't6'], 'wanted stubs lead the request');
  const afterAnswer = stubsLeft(w);
  assert.equal(afterAnswer, 33, 'near stubs filled, rest queued or deferred to later batches');
  for (const n of w.nodes.slice(4, 7)) {
    assert.equal(stub(n), false, 'near body commits with the answer');
    assert.equal(collapsed(n), true, 'hydration waits for reconciliation');
  }
  w.runFrame();
  for (const n of w.nodes.slice(4, 7)) assert.equal(collapsed(n), false, 'near bodies hydrate in the yielded settle');
  assert.equal(stub(w.nodes[39]), true, 'the farthest stub waits for a later batch');
  assert.equal(w.calls.frames.length, 1, 'the queue drains on the next frame');
  const r0 = reconciles();
  const perSlice = [];
  while (w.calls.frames.length) {
    const before = stubsLeft(w);
    w.runFrame();
    perSlice.push(before - stubsLeft(w));
  }
  assert.ok(w.ctx.virtualStore.size <= 20, 'far bodies obey the LRU cap');
  assert.ok(perSlice.length >= 3, `the batch queue spans frames (${perSlice.join(',')})`);
  assert.ok(perSlice.every(n => n >= 0 && n <= 3), `each slice stays within the 6 ms budget at 2 ms a parse (${perSlice.join(',')})`);
  assert.ok(reconciles() - r0 <= 1, `far fills reconcile once at the end, not per slice (${reconciles() - r0})`);
  assert.equal(w.calls.parsed.length, 12, 'each body in the batch parsed once');
  // Drain the remaining 2 batches of 12.
  while (w.calls.timers.length || w.calls.frames.length) {
    w.runTimers();
    await flush();
    while (w.calls.frames.length) w.runFrame();
  }
  assert.equal(w.calls.fetches.length, 3, '36 stubs fetch across three bounded 12-topic batches');
  assert.equal(w.calls.parsed.length, 36, 'every stub parsed once across all batches');
  for (const n of w.nodes.slice(4)) assert.equal(w.ctx.WsBoardVirtual.hasStashed(n.getAttribute('data-topic')) || stub(n) || !collapsed(n), true);
});

test('a queued stub scrolled near or asked for installs at once without waiting for its slice', async () => {
  const w = world(many(40), 4, { raf: true, parseMs: 2 });
  w.markNear(1);
  w.runTimers();
  await flush();
  // t12 is in the first 12-stub batch (t4..t15) and waits in the paced queue.
  assert.equal(stub(w.nodes[12]), true, 't12 is queued');
  w.markNear(12); // the virtualization hydrates t10..t14: boardStubWant
  await flush();
  assert.equal(w.calls.fetches.length, 1, 'a queued body is never fetched again');
  assert.equal(stub(w.nodes[12]) || collapsed(w.nodes[12]), false, 'the wanted stub fills and mounts');
  assert.equal(body(w.nodes[12]), true);
  assert.ok(stubsLeft(w) > 0, 'the rest still waits for slices');
  // A jump drains the pending batch incrementally without blocking in one synchronous slice.
  const waiting = w.ctx.boardStubWait();
  assert.ok(waiting && typeof waiting.then === 'function');
  await flush();
  const filled = await waiting;
  assert.ok(filled > 0);
  assert.ok(w.ctx.virtualStore.size <= 20);
  w.runFrame(); // stale frame finds nothing left to do
});

test('search flushes queued stubs incrementally so their bodies are searchable', async () => {
  const w = world(many(30), 4, { raf: true, parseMs: 2 });
  w.markNear(1);
  w.runTimers();
  await flush();
  assert.ok(stubsLeft(w) > 0);
  assert.equal(w.ctx.WsBoardVirtual.searchRoots('t28').length, 0, 'a far stub has no body to search');
  w.ctx.WsBoardVirtual.beginSearch();
  const pending = w.ctx.WsBoardVirtual.hydrateLazySearch();
  assert.equal(w.board.getAttribute('aria-busy'), 'true', 'loading feedback sets aria-busy while hydrating');
  assert.ok(w.board.hasAttribute('data-wb-stub-loading'), 'loading feedback sets data-wb-stub-loading');
  let rounds = 0;
  let settled = false;
  pending.then(() => { settled = true; });
  while (!settled && rounds++ < 50) await flush();
  const n = await pending;
  assert.ok(n > 0);
  assert.ok(rounds >= 2, `search flush yields across multiple slices (${rounds})`);
  assert.equal(w.board.hasAttribute('aria-busy'), false, 'loading feedback clears on completion');
  assert.equal(w.board.hasAttribute('data-wb-stub-loading'), false, 'data-wb-stub-loading clears on completion');
  assert.equal(w.ctx.WsBoardVirtual.searchRoots('t28').length, 1);
  w.ctx.WsBoardVirtual.endSearch();
  assert.ok(w.ctx.virtualStore.size <= 20);
  assert.ok(w.calls.fetches.length >= 2 && w.calls.fetches.length <= 3, 'search fetches remaining stubs in bounded batches');
});

test('a stream update to a queued stub wins over its stale queued body', async () => {
  const w = world(many(40), 4, { raf: true, parseMs: 2 });
  w.markNear(1);
  w.runTimers();
  await flush();
  // t10..t12 are queued inside the first 12-stub batch (t4..t15).
  assert.equal(stub(w.nodes[10]) && stub(w.nodes[11]) && stub(w.nodes[12]), true);
  // t10: stashed by the stream (far collapsed card), t11: replaced whole,
  // t12: a newer stub head (data-th moved on).
  assert.equal(w.ctx.virtualStashUpdate(w.nodes[10], fullTopic('t10', 'v2')), true);
  const fresh = fullTopic('t11', 'v2');
  w.board.replaceChild(fresh, w.nodes[11]);
  w.nodes[12].setAttribute('data-th', 'v2');
  while (w.calls.frames.length) w.runFrame();
  assert.equal(w.ctx.WsBoardVirtual.hasStashed('t11'), false, 'no stale body stashed for the replaced topic');
  assert.equal(w.nodes[10].getAttribute('data-th'), 'v2', 'the stream revision wins even if its body is evicted');
  assert.equal(w.ctx.virtualEvictedMeta.get('t10')?.hash || revOf(w, w.nodes[10]), 'v2');
  assert.equal(revOf(w, fresh), 'v2', 'the replaced topic is left alone');
  assert.equal(stub(w.nodes[12]), true, 'a newer head waits for the stream');
  assert.ok(!w.calls.parsed.includes('t11') && !w.calls.parsed.includes('t12'), 'stale bodies are not even parsed');
  assert.equal(stub(w.nodes[13]), false, 'the others fill');
});

// --- shell frame src with the saved board anchor -----------------------------
test('the shell frame src carries the saved board anchor as &anchor=, and nothing without one', () => {
  const source = readAssetSource('wsdashboard', 'shell.js');
  const store = {};
  const memoMap = new Map();
  const context = vm.createContext({
    memos: {},
    encodeURIComponent,
    window: { sessionStorage: { getItem: k => (k in store ? store[k] : null) } },
  });
  vm.runInContext(func(source, 'src') + func(source, 'srcAnchor'), context);
  const f = { path: '/s/abc', hash: '#entry=e1', rid: 'abc' };
  const src = () => context.src(f, context.srcAnchor(f));
  assert.equal(src(), '/s/abc?frame=1#entry=e1', 'no saved anchor: no param');
  store['ws.dashboard.board-card./s/abc?frame=1'] = 't:topic one/&x';
  assert.equal(src(), '/s/abc?frame=1&anchor=topic%20one%2F%26x#entry=e1');
  store['ws.dashboard.board-card./s/abc?frame=1'] = 'c:card';
  assert.equal(src(), '/s/abc?frame=1#entry=e1', 'a non-topic card sends nothing');
  store['ws.dashboard.board-card./s/abc?frame=1'] = 't:';
  assert.equal(src(), '/s/abc?frame=1#entry=e1', 'an empty stem sends nothing');
  store['ws.dashboard.board-card./s/abc?frame=1'] = 't:bad\nline';
  assert.equal(src(), '/s/abc?frame=1#entry=e1', 'a control character sends nothing');
  delete store['ws.dashboard.board-card./s/abc?frame=1'];
  // The shell memo's key beside the offset stands in when storage has none.
  context.memos['ws.board-offset'] = { get: k => memoMap.get(k) };
  memoMap.set('/s/abc', 't:kept\n120');
  assert.equal(src(), '/s/abc?frame=1&anchor=kept#entry=e1');
  memoMap.set('/s/abc', 'garbage');
  assert.equal(src(), '/s/abc?frame=1#entry=e1');
  assert.equal(context.src({ path: '/', hash: '', rid: '' }, context.srcAnchor({ path: '/', hash: '', rid: '' })), '/?frame=1', 'the index takes no anchor');
  // shStart builds a new frame's src through it.
  const host = readAssetSource('wsdashboard', 'dashboard-shell-host.js');
  const els = [];
  const ctx2 = vm.createContext({
    window: { WsShell: { pagePath: () => '/s/abc', cacheLimit: 1, src: context.src, srcAnchor: context.srcAnchor } },
    location: { hash: '' }, shFrames: [], shOn: null, shWant: null, shIndex: 0, doc: { title: 't', createElement: () => { const el = {}; els.push(el); return el; } },
    shPush() {}, shHistoryIndex: () => 0, shCompanionTarget() {}, shDrop() {}, shAdd: (el, f) => ({ el, f }),
    $: () => ({ appendChild() {} }), shNative() {}, shRid() {}, shHead() {}, shLayout() {}, shScroll() {},
  });
  vm.runInContext(func(host, 'shStart'), ctx2);
  memoMap.set('/s/abc', 't:kept\n1');
  ctx2.shStart({ path: '/s/abc', hash: '', rid: 'abc' }, false);
  assert.equal(els[0].src, '/s/abc?frame=1&anchor=kept');
  memoMap.clear();
  ctx2.shStart({ path: '/s/abc', hash: '', rid: 'abc' }, false);
  assert.equal(els[1].src, '/s/abc?frame=1');
});

test('synchronous near install spills to the paced queue at the slice budget', async () => {
  const w = world(many(20), 4, { raf: true, parseMs: 4 });
  w.ctx.virtualIsNearNode = () => true;
  w.ctx.stubSettle = () => {}; // Isolate response admission from subsequent viewport requests.
  w.ctx.stubSt().want.add('t19');
  w.runTimers();
  await flush();
  assert.equal(w.calls.parsed.length, 2, 'two 4 ms parses exhaust the 6 ms budget');
  assert.equal(w.calls.parsed[0], 't19', 'wanted target parses first');
  assert.equal(w.ctx.stubSt().queue.length, 10);
});


test('Quick Look settles loading and aria-busy after terminal stub failure without rehydrating', async () => {
  const opts = { failures: 4 };
  const w = world(names, 8, opts), c = w.ctx, sec = w.nodes[9];
  const overview = readAssetSource('wsdashboard', 'overview.js');
  const extract = (start, end) => overview.slice(overview.indexOf('  function ' + start), overview.indexOf('  function ' + end));
  const stage = makeEl('div'), loadingEl = { hidden: true };
  sec.setAttribute('data-overview-live', '');
  w.ctx.$('bcol').scrollTop = 480;
  let hydrated = 0;
  c.preview = { node: sec, stage, loadingEl };
  c.on = true;
  c.o = { onPreview(node) { hydrated++; c.virtualHydrate(node); } };
  c.syncPlaceholder = () => {};
  vm.runInContext(extract('setPreviewLoading(', 'syncPreviewMark(') + extract('onStubFilled(', 'onPreviewRemoved('), c);
  c.WsOverview = { onStubFilled: c.onStubFilled };
  c.setPreviewLoading(true);
  c.o.onPreview(sec);
  for (let attempt = 1; attempt <= 4; attempt++) {
    w.runTimers();
    await flush();
    assert.equal(c.preview.loading, attempt < 4, 'loading tracks retry budget, attempt ' + attempt);
    assert.equal(loadingEl.hidden, attempt === 4);
    assert.equal(stage.getAttribute('aria-busy'), attempt < 4 ? 'true' : null);
  }
  assert.equal(w.calls.fetches.length, 4);
  assert.equal(c.stubSt().load, null);
  assert.equal(w.calls.timers.length, 0);
  assert.equal(hydrated, 1, 'terminal callback does not request hydration again');
  assert.equal(sec.hasAttribute('data-wb-stub'), true, 'failure retains the retryable stub');
  assert.equal(w.ctx.$('bcol').scrollTop, 480);
  // Switching away and back after exhaustion must also settle immediately.
  c.setPreviewLoading(true);
  c.o.onPreview(sec);
  assert.equal(c.preview.loading, false);
  assert.equal(stage.hasAttribute('aria-busy'), false);
  assert.equal(w.calls.fetches.length, 4);
  // A stream reopen permits successful loading and the ordinary fill callback.
  c.connected(true);
  c.setPreviewLoading(true);
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 5);
  assert.equal(sec.hasAttribute('data-wb-stub'), false);
  assert.equal(c.preview.loading, false);
  assert.equal(loadingEl.hidden, true);
  assert.equal(stage.hasAttribute('aria-busy'), false);
  assert.equal(hydrated, 3, 'successful fill still runs normal preview hydration');
  assert.equal(w.ctx.$('bcol').scrollTop, 480);
});


for (const reset of ['state', 'generation', 'both']) {
  for (const failures of [0, 3]) {
    test('stale stub rejection cannot retry or settle the next preview: ' + reset + ', failures=' + failures, async () => {
      const w = world(names, 8), c = w.ctx, pending = [];
      const overview = readAssetSource('wsdashboard', 'overview.js');
      const extract = (start, end) => overview.slice(overview.indexOf('  function ' + start), overview.indexOf('  function ' + end));
      c.fetch = () => new Promise((resolve, reject) => pending.push({ resolve, reject }));
      c.on = true;
      c.o = { onPreview() { assert.fail('terminal/stale failure must not rehydrate'); } };
      c.syncPlaceholder = () => {};
      vm.runInContext(extract('setPreviewLoading(', 'syncPreviewMark(') + extract('onStubFilled(', 'onPreviewRemoved('), c);
      c.WsOverview = { onStubFilled: c.onStubFilled };
      c.stubSt().fails = failures;
      w.runTimers();
      const old = c.stubSt(), oldLoad = old.load;
      assert.equal(pending.length, 1, 'session A request is gated');
      if (reset !== 'generation') c.stubState = undefined;
      if (reset !== 'state') {
        const gen = c.BoardViewport.generation();
        c.BoardViewport.generation = () => gen + 1;
      }
      // Session B can begin fetching while the old request still owns its promise.
      if (reset === 'generation') c.stubSession();
      const stage = makeEl('div'), loadingEl = { hidden: true };
      c.preview = { node: w.nodes[9], stage, loadingEl };
      c.setPreviewLoading(true);
      c.stubSt().fails = 3;
      const current = c.stubSt(), currentLoad = c.boardStubLoadAll();
      assert.equal(pending.length, 2, 'session B request is also gated');
      pending[0].reject(new Error('late rejection from A'));
      assert.equal(await oldLoad, 0);
      assert.equal(c.stubSt(), current);
      assert.equal(current.fails, 3, 'A cannot consume B retry budget');
      assert.equal(c.preview.loading, true, 'A cannot settle B preview');
      assert.equal(loadingEl.hidden, false);
      assert.equal(stage.getAttribute('aria-busy'), 'true');
      assert.equal(w.calls.timers.length, 0, 'A cannot schedule retries');
      // Generation-only reset reuses the state; the stale completion must not clear B's load.
      assert.equal(current.load, currentLoad);
      pending[1].reject(new Error('B terminal failure'));
      assert.equal(await currentLoad, 0);
      assert.equal(current.fails, 4);
      assert.equal(c.preview.loading, false);
      assert.equal(loadingEl.hidden, true);
      assert.equal(stage.hasAttribute('aria-busy'), false);
    });
  }
}

test('a scheduled stub retry cannot fetch after its session state was discarded', async () => {
  const w = world(names, 8, { failures: 1 });
  w.runTimers();
  await flush();
  assert.equal(w.calls.timers.length, 1, 'A has scheduled a retry');
  w.ctx.stubState = undefined;
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 1, 'A retry cannot start a fetch in B');
});

function recordStubSpans(w) {
  const spans = [];
  w.ctx.WsJank = { begin(kind, op) { return { op }; }, end(tok, meta) { spans.push({ op: tok.op, ...meta }); } };
  return spans;
}
test('fills yield before anchor reconciliation, then docked mounts yield in bounded slices', async () => {
  const w = world(many(10), 8, { raf: true, docked: ['d0', 'd1', 'd2', 'd3', 'd4'] });
  const c = w.ctx, spans = recordStubSpans(w), events = [];
  const col = c.$('bcol');
  col.scrollTop = 400;
  let mountHeight = 0;
  const anchorY = () => 1000 + (w.nodes.concat(w.docked).filter(n => !stub(n)).length - 8) * 20 + mountHeight;
  const anchorOffset = () => anchorY() - col.scrollTop;
  const before = anchorOffset(), tokens = [];
  let depth = 0, heldOffset;
  c.BoardScroll = {
    beginUpdate(reason) { if (!depth++) heldOffset = anchorOffset(); const token = { reason, offset: heldOffset }; tokens.push(token); events.push('begin:' + reason); return token; },
    commitUpdate(token) { if (!--depth) col.scrollTop = anchorY() - token.offset; events.push('commit:' + token.reason); },
  };
  c.virtualReconcile = opt => opt && opt.resumable ? (function* () { events.push('reconcile'); })() : events.push('reconcile');
  c.virtualHydrate = sec => { sec.removeAttribute('data-wb-virtual'); };
  c.mountFrames = sec => { events.push('mount:' + c.topicKey(sec)); mountHeight += 10; w.clock.t += 4; };
  c.virtualIsNearNode = () => true;
  w.runTimers(); await flush();
  assert.ok(spans.some(s => s.op === 'boardStubFill'));
  assert.equal(events.includes('reconcile'), false, 'JSON continuation does not settle geometry');
  assert.equal(events.some(e => e.startsWith('mount:')), false, 'JSON continuation does not mount docked frames');
  assert.equal(tokens[0].offset, before, 'capture precedes the DOM commits');
  w.runFrame();
  assert.equal(anchorOffset(), before, 'yielded settle restores the pre-write anchor');
  assert.ok(events.includes('reconcile'));
  assert.equal(events.some(e => e.startsWith('mount:')), false, 'docked mounting has its own yield');
  w.runFrame();
  assert.equal(events.filter(e => e.startsWith('mount:')).length, 2, 'two 4ms mounts exhaust one 6ms slice');
  assert.equal(anchorOffset(), before);
  while (w.calls.frames.length) { w.runFrame(); assert.equal(anchorOffset(), before, 'anchor survives every docked slice'); }
  const docks = spans.filter(s => s.op === 'boardStubDocked');
  assert.deepEqual(docks.map(s => [s.count, s.slice, s.remaining]), [[2, 0, 3], [2, 1, 1], [1, 2, 0]]);
  for (const op of ['boardStubInstall', 'boardStubFill', 'boardStubSettle', 'boardStubDocked']) assert.ok(spans.some(s => s.op === op), op);
  assert.ok(docks.every(s => s.generation === c.BoardViewport.generation() && !s.cancelled));
});
for (const boundary of ['settle', 'drain', 'docked']) test('stale generation discards yielded stub ' + boundary, async () => {
  const w = world(many(12), 4, { raf: true, docked: ['d0'] });
  const c = w.ctx, spans = recordStubSpans(w);
  c.virtualIsNearNode = () => boundary !== 'drain';
  w.runTimers(); await flush();
  if (boundary !== 'settle') w.runFrame();
  const parsed = w.calls.parsed.length, mounted = w.calls.mounted.length;
  const gen = c.BoardViewport.generation();
  c.BoardViewport.generation = () => gen + 1;
  while (w.calls.frames.length) w.runFrame();
  assert.equal(w.calls.parsed.length, parsed);
  assert.equal(w.calls.mounted.length, mounted);
  const op = boundary === 'settle' ? 'boardStubSettle' : boundary === 'drain' ? 'boardStubFill' : 'boardStubDocked';
  assert.ok(spans.some(s => s.op === op && s.cancelled), op + ' records cancellation');
  const old = c.stubSt();
  c.stubSession();
  assert.notEqual(c.stubSt(), old, 'a board-only generation reset discards the old queues');
});

test('yielded settle refreshes an anchor batch expired by the viewport frame boundary', async () => {
  const w = world(many(8), 4, { raf: true }), c = w.ctx;
  let epoch = 0, depth = 0, hydrations = 0;
  c.BoardScroll = {
    beginUpdate() { depth++; return { epoch }; },
    commitUpdate(token) { if (token.epoch === epoch) depth--; },
  };
  c.virtualIsNearNode = () => true;
  c.virtualHydrate = () => { assert.ok(depth > 0, 'hydration stays in one fresh synchronous batch'); hydrations++; };
  c.virtualReconcile = function* () { assert.ok(depth > 0); };
  w.runTimers(); await flush();
  assert.equal(depth, 1);
  epoch++; depth = 0; // The real viewport expires open batches before its next frame.
  w.runFrame();
  assert.equal(hydrations, 4);
  assert.equal(depth, 0, 'fresh batch closes even when the older token is inert');
});

test('evicted metadata survives the real topics fetch and install; idle loading skips evicted bodies', async () => {
  const w = world(names, 8);
  const meta = {hash:'v1', scrollTop:123, answers:{draft:'text'}, openDetails:[], frameH:{doc:'320px'}, history:[]};
  w.ctx.virtualEvictedMeta.set('t9', meta);
  await w.ctx.boardStubLoadAll();
  await flush();
  assert.equal(w.calls.fetches.some(url => new URL(url, 'http://x').searchParams.getAll('name').includes('t9')), false);
  let answers, heights;
  w.ctx.writeAnswers = (_, value) => { answers = value; };
  w.ctx.setFrameHeights = (_, value) => { heights = value; };
  w.ctx.virtualHydrate(w.nodes[9]);
  await flush();
  assert.equal(w.ctx.virtualEvictedMeta.has('t9'), false);
  assert.equal(w.nodes[9].scrollTop, 123);
  assert.deepEqual(answers, meta.answers);
  assert.deepEqual(heights, meta.frameH);
  assert.equal(stub(w.nodes[9]), false, 'far topic may collapse again after restoring');
});

for (const [destination, entryIds] of [[0,false], [64,false], [64,true], [999,false]]) test('chained jump searches distinct evicted batches: ' + destination + '/' + entryIds, async () => {
  const all = Array.from({length:65}, (_, i) => String(i));
  const w = world(all, 0, {entryIds}), c = w.ctx;
  for (const n of w.nodes) c.virtualEvictedMeta.set(c.topicKey(n), {hash:'v1'});
  let landed = null, fallback = 0;
  c.doc.body = {classList:{contains:() => false}};
  c.grid = null; c.tkApi = null;
  c.boardBoxes = () => [w.board];
  c.boardQ = () => [{disabled:false}];
  c.loadClosed = () => { fallback++; return null; };
  c.inBoard = n => !!n && w.board.contains(n);
  c.WsBoardScroll = null;
  c.WsCards.unfoldTopic = target => { landed = target.id; };
  c.wbHistory.loadTarget = (owner, id) => {
    const target = owner.querySelector('#' + id);
    if (target) target.scrollIntoView = () => { landed = id; };
    return target;
  };
  // Use the real jump, stub fetch, paced install, target hydration and LRU.
  const source = readAssetSource('wsdashboard', 'dashboard.js');
  vm.runInContext(func(source, 'cancelBoardJump') + func(source, 'boardJump'), c);
  const id = entryIds ? 'e' + (destination + 1) : 'item-' + destination;
  c.boardJump(id);
  await flush();
  assert.equal(landed, destination === 999 ? null : id);
  assert.equal(fallback, destination === 999 ? 1 : 0);
  const requested = w.calls.fetches.flatMap(url => new URL(url, 'http://x').searchParams.getAll('name'));
  assert.equal(new Set(requested).size, requested.length, 'no candidate fetched twice');
  assert.equal(requested.length, destination === 0 ? 12 : 65);
  assert.ok(c.virtualStore.size <= 20, 'reclaim after landing or exhaustion');
  assert.equal(c.boardJump.attempt.stubPending, 0);
});

for (const historyFetch of [false, true]) test('palette drains over 128 evictions; history=' + historyFetch, async () => {
  const all = Array.from({length: 170}, (_, i) => `palette${i}`);
  const w = world(all, 160, {paletteTerms:true}), c = w.ctx;
  for (const n of w.nodes.slice(0, 160)) c.virtualCollapse(n);
  assert.ok(c.virtualEvictedMeta.has('palette3'), 'selected hit starts LRU-evicted');
  assert.ok(stub(w.nodes[169]), 'fixture also includes server stubs');
  const palette = readAssetSource('wsdashboard', 'dashboard-tracker-palette.js');
  c.boardQ = s => w.board.querySelectorAll(s);
  c.q = (s, root) => root ? root.querySelectorAll(s) : [];
  c.framed = false;
  c.root = w.board;
  c.wbHistoryFetch = historyFetch;
  vm.runInContext(palette.slice(palette.indexOf('  function paletteText('), palette.indexOf('  function tkMount(')), c);
  c.WsBoardPaletteBridge.beginSearch?.();
  c.WsBoardPaletteBridge.beginSearch?.();
  const rows = await c.WsBoardPaletteBridge.hydrate();
  const batches = w.calls.fetches.map(url => new URL(url, 'http://x').searchParams.getAll('name'));
  assert.ok(batches.length >= 3, 'search reaches beyond two batches');
  assert.ok(batches.every(names => names.length <= 12), 'requests stay bounded');
  assert.equal(new Set(batches.flat()).size, batches.flat().length, 'each body fetched once');
  for (const name of all) {
    assert.ok(rows.some(r => r.kind === 'board-body' && r.title === `body-${name}`), `body row ${name}`);
    assert.ok(rows.some(r => r.kind === 'board-entry' && r.title === `entry-${name}`), `entry row ${name}`);
  }
  assert.ok(c.virtualStore.size > 20);
  // The modal restores focus before picking, but must keep the detached hit
  // until palettePick hydrates it; reclaiming first would turn it into a stub.
  const modal = fs.readFileSync(path.join(__dirname, '../../../frontend/src/command-modal.ts'), 'utf8');
  vm.runInContext(func(modal, 'executeBoardPick').replace('row: BoardIndexRow', 'row').replace('): void', ')'), c);
  const selected = rows.find(r => r.kind === 'board-entry' && r.topic === 'palette3');
  assert.ok(c.virtualEvictedMeta.has('palette3') === false);
  assert.ok(collapsed(w.nodes[3]));
  c.paletteSearchBridge = c.WsBoardPaletteBridge;
  c.activeSessionWin = c;
  let closed = false, landed = null;
  c.close = () => { closed = true; c.paletteSearchBridge?.endSearch(); };
  c.WsCards.unfoldTopic = () => {};
  c.WsBoardAnchor = {hydrate:c.virtualHydrate};
  c.live = false;
  c.wbHistory.loadTarget = (owner, id, prepare) => {
    assert.equal(closed, true, 'modal restores focus before navigation');
    const hit = owner.querySelector(`#${id}`);
    if (hit) { prepare(); hit.focus = () => { landed = id; }; }
    return hit;
  };
  c.executeBoardPick(selected);
  assert.equal(landed, selected.entry, 'real palettePick lands on the formerly evicted entry');
  assert.ok(c.virtualStore.size <= 20, 'pick releases suspension after hydration');
  c.WsBoardPaletteBridge.endSearch();
  c.WsBoardPaletteBridge.endSearch();
  assert.ok(c.virtualStore.size <= 20);
  const before = w.calls.fetches.length;
  w.runTimers(); await flush();
  await c.boardStubLoadAll(); await flush();
  assert.equal(w.calls.fetches.length, before, 'idle prefetch never reloads evictions');
  const evicted = w.nodes.find(n => stub(n));
  assert.ok(evicted);
  c.virtualHydrate(evicted);
  await flush();
  const name = evicted.getAttribute('data-topic');
  c.WsBoardVirtual.hydrateForTarget(`entry-${name}`);
  assert.ok(w.board.querySelector(`#entry-${name}`), 'jump target lands after demand fetch, even if reconciliation collapsed it again');
  c.WsBoardVirtual.beginSearch();
  c.virtualReset();
  for (const n of w.nodes) {
    n.removeAttribute('data-wb-virtual');
    if (n.children.length === 1) n.appendChild(makeEl('div'));
    c.virtualCollapse(n);
  }
  const inUse = w.nodes.filter(n => c.virtualIsNearNode(n) || c.stubSt().want.has(c.topicKey(n))).length;
  assert.ok(c.virtualStore.size <= 20 + inUse, 'reset ends search suspension; in-use bodies have a separate allowance');
});

test('stubSettleSlice budgets per-topic virtualHydrate work and coalesces full reconciliation until drained', async () => {
  const w = world(many(10), 4, { raf: true });
  const c = w.ctx, spans = recordStubSpans(w), events = [];
  c.virtualIsNearNode = () => true;
  c.virtualHydrate = sec => { events.push('hydrate:' + c.topicKey(sec)); w.clock.t += 4; };
  c.virtualReconcile = opt => (function* () { if (opt && opt.full) events.push('reconcile'); })();
  w.runTimers();
  await flush();
  assert.equal(events.length, 0, 'hydration waits for yielded settle frames');
  w.runFrame();
  assert.deepEqual(events, ['hydrate:t4', 'hydrate:t5'], 'first 6 ms settle slice hydrates 2 topics and defers reconcile');
  w.runFrame();
  assert.deepEqual(events, ['hydrate:t4', 'hydrate:t5', 'hydrate:t6', 'hydrate:t7'], 'second slice hydrates next 2 topics and still defers reconcile');
  w.runFrame();
  assert.deepEqual(events, ['hydrate:t4', 'hydrate:t5', 'hydrate:t6', 'hydrate:t7', 'hydrate:t8', 'hydrate:t9'], 'exhausted hydration slice defers the tail');
  w.runFrame();
  assert.equal(events.at(-1), 'reconcile', 'next slice completes the coalesced tail');
  const settles = spans.filter(s => s.op === 'boardStubSettle');
  assert.deepEqual(settles.map(s => [s.count, s.slice, s.remaining]), [[2, 0, 4], [2, 1, 2], [2, 2, 0], [0, 3, 0]]);
});

test('async incremental stubFlush cancels on attempt.cancelled or generation change and clears loading state', async () => {
  for (const mode of ['attempt', 'generation']) {
    const w = world(many(16), 4, { raf: true, parseMs: 4 });
    const c = w.ctx, spans = recordStubSpans(w);
    w.markNear(1);
    w.runTimers();
    await flush();
    const attempt = { cancelled: false };
    const p = c.stubFlushAsync(attempt);
    assert.equal(w.board.getAttribute('aria-busy'), 'true');
    assert.ok(w.board.hasAttribute('data-wb-stub-loading'));
    assert.ok(stubsLeft(w) > 0, 'first 6 ms slice leaves remaining stubs queued');
    const parsedBeforeCancel = w.calls.parsed.length;
    if (mode === 'attempt') attempt.cancelled = true;
    else {
      const gen = c.BoardViewport.generation();
      c.BoardViewport.generation = () => gen + 1;
    }
    await flush();
    assert.equal(await p, 0, 'cancelled incremental flush resolves 0');
    assert.equal(w.calls.parsed.length, parsedBeforeCancel, 'no further stubs parse after cancellation');
    assert.equal(w.board.hasAttribute('aria-busy'), false, 'aria-busy cleared on cancellation');
    assert.equal(w.board.hasAttribute('data-wb-stub-loading'), false, 'data-wb-stub-loading cleared on cancellation');
    assert.ok(spans.some(s => s.op === 'boardStubFlush' && s.cancelled === true), 'cancellation recorded');
  }
});


for (const bounded of [true, false]) test('resumable full reconcile matches one-shot state, bounded=' + bounded, () => {
  function prepare() {
    const w = world(many(18), 18, {raf:true});
    w.ctx.BoardViewport.bounded = () => bounded;
    w.ctx.virtualIsNearNode = sec => Number(w.ctx.topicKey(sec).slice(1)) < 3;
    if (!bounded) for (const sec of w.nodes) w.ctx.virtualCollapse(sec);
    return w;
  }
  const one = prepare(), sliced = prepare();
  one.ctx.virtualReconcile({full:true});
  const st = sliced.ctx.stubSession();
  st.reconcile = true;
  let visits = 0, slices = 0;
  const hydrate = sliced.ctx.virtualHydrate, collapse = sliced.ctx.virtualCollapse;
  sliced.ctx.virtualHydrate = (...args) => { visits++; sliced.clock.t += 4; return hydrate(...args); };
  sliced.ctx.virtualCollapse = (...args) => { visits++; sliced.clock.t += 4; return collapse(...args); };
  do {
    const before = visits;
    sliced.ctx.stubSettleSlice(st, st.gen);
    assert.ok(visits - before <= 2, 'a slice cannot run a whole-board hydrate/collapse burst');
    assert.ok(++slices < 100);
  } while (st.tail || st.reconcile);
  const state = w => w.nodes.map(n => [n.hasAttribute('data-wb-virtual'), n.children.length]);
  assert.deepEqual(state(sliced), state(one));
  assert.deepEqual(Array.from(sliced.ctx.virtualStore.keys()), Array.from(one.ctx.virtualStore.keys()));
  assert.ok(slices > 1);
});

test('generation reset abandons an in-progress reconciliation tail', () => {
  const w = world(many(15), 15, {raf:true}), c = w.ctx;
  c.virtualIsNearNode = () => false;
  const collapse = c.virtualCollapse;
  let writes = 0;
  c.virtualCollapse = (...args) => { writes++; w.clock.t += 4; return collapse(...args); };
  c.stubSettleSchedule([]);
  w.runFrame();
  assert.ok(writes > 0 && writes < 15);
  const before = writes, gen = c.BoardViewport.generation();
  c.BoardViewport.generation = () => gen + 1;
  w.runFrame();
  assert.equal(writes, before);
});


// Load the real cursor and group/held handling; only chip rendering and its
// query API are instrumented, so pass snapshots expose stale-index reuse.
function chipWorld() {
  const w = world([], 0, {raf:true}), c = w.ctx;
  const asset = fs.readFileSync(path.join(__dirname, '../assets/dashboard-wbupdate-cards.js'), 'utf8');
  const extracted = ['wbUpdateGroupHeld', 'hydrateWbUpdateGroup', 'hydrateWbUpdateItems', 'wbUpdateSyncSteps'].map(name => {
    const match = asset.match(new RegExp('^  function\\*? ' + name + '\\([^\\n]*\\{[\\s\\S]*?^  \\}', 'm'));
    assert.ok(match, 'missing production function ' + name);
    return match[0];
  }).join('\n');
  const group = ids => ({chips:ids.map(id => ({id})), classList:{toggle(k,v){this.value=v;}}});
  const live = group(['1','2','3','4']), history = group(['5','6']), held = group(['7','8']);
  const root = {groups:[live, held], templates:[{content:{groups:[history], querySelectorAll(){}}}], querySelectorAll(){}};
  const log = {begins:0, ends:0, depth:0, writes:[], reads:[]};
  const store = new Map(Array.from({length:8}, (_, i) => [String(i+1), 'old']));
  let snapshot;
  const api = {
    beginPass(board) {
      assert.equal(board, w.board);
      assert.equal(log.depth++, 0, 'no nested or retained query pass');
      log.begins++;
      snapshot = new Map(store);
    },
    endPass() { assert.equal(--log.depth, 0); log.ends++; snapshot = null; },
  };
  c.entriesBox = () => root;
  c.q = (sel, el) => sel === '.wbupdate-items' ? el.groups || [] : sel === '.wbupdate-item-id' ? el.chips || [] : el.templates || [];
  c.WsPanelFreeze = {panelOf: g => g === held ? held : null, defer: () => true};
  c.wbUpdateQueryBoard = () => api;
  c.wbUpdateItemID = chip => chip.id;
  c.readBoardQuestionState = id => {
    assert.equal(log.depth, 1);
    log.reads.push(id);
    return snapshot.get(id);
  };
  c.hydrateWbUpdateChip = (chip, id, state) => {
    log.writes.push([id, state]);
    w.clock.t += 2;
    return true;
  };
  vm.runInContext(extracted, c);
  c.virtualReconcile = function* () {};
  return Object.assign(w, {log, store, live, history, held});
}

test('wbupdate shares one pass per lookup slice across groups and detached history, skipping held groups', () => {
  function run(sliced) {
    const w = chipWorld(), c = w.ctx, st = c.stubSession();
    st.reconcile = true;
    if (!sliced) {
      const steps = c.wbUpdateSyncSteps();
      assert.equal(steps.next().done, true, 'omitted budget runs one whole slice');
      assert.equal(w.log.begins, 1);
      assert.equal(w.log.ends, 1);
      assert.equal(w.log.depth, 0);
    } else {
      let rounds = 0;
      do {
        const before = w.log.writes.length, passes = w.log.begins;
        c.stubSettleSlice(st, st.gen);
        const count = w.log.writes.length - before;
        assert.ok(count <= 3, 'all chips share the caller slice budget');
        assert.equal(w.log.begins - passes, count ? 1 : 0, 'one index per lookup slice');
        assert.equal(w.log.depth, 0, 'release before returning or yielding');
        assert.equal(w.log.begins, w.log.ends);
        assert.ok(++rounds < 10, 'cursor finishes');
      } while (st.reconcile || st.tail);
      assert.equal(w.log.begins, 2);
    }
    assert.equal(w.held.classList.value, undefined);
    assert.equal(w.live.classList.value, true);
    assert.equal(w.history.classList.value, true);
    assert.deepEqual(w.log.reads, ['1','2','3','4','5','6']);
    return w.log.writes;
  }
  assert.deepEqual(run(true), run(false));
});

test('wbupdate releases its pass on a throwing lookup and refreshes the index between slices', () => {
  const w = chipWorld(), c = w.ctx;
  let end = w.clock.t + c.STUB_SLICE_MS;
  const steps = c.wbUpdateSyncSteps(undefined, () => w.clock.t < end);
  assert.equal(steps.next().done, false);
  assert.deepEqual(w.log.writes, [['1','old'],['2','old'],['3','old']]);
  assert.equal(w.log.depth, 0);
  w.store.set('4', 'replacement');
  end = w.clock.t + c.STUB_SLICE_MS;
  assert.equal(steps.next().done, true);
  assert.deepEqual(w.log.writes[3], ['4','replacement'], 'next slice sees intervening DOM revision');
  assert.equal(w.log.begins, 2);
  assert.equal(w.log.ends, 2);

  const failed = chipWorld();
  failed.ctx.readBoardQuestionState = () => { throw new Error('lookup failed'); };
  assert.throws(() => failed.ctx.wbUpdateSyncSteps().next(), /lookup failed/);
  assert.equal(failed.log.begins, 1);
  assert.equal(failed.log.ends, 1);
  assert.equal(failed.log.depth, 0);
});

test('wbupdate consumes the reconciliation deadline instead of starting a fresh chip budget', async () => {
  for (const flushSlice of [false, true]) {
    const w = chipWorld(), c = w.ctx, st = c.stubSession();
    c.virtualReconcile = function* () { w.clock.t += c.STUB_SLICE_MS - 2; };
    st.reconcile = true;
    const pending = flushSlice ? c.stubFlushAsync() : null;
    if (!flushSlice) c.stubSettleSlice(st, st.gen);
    assert.deepEqual(w.log.writes, [['1','old']], 'only the caller remaining budget is available');
    assert.equal(w.clock.t, c.STUB_SLICE_MS);
    assert.equal(w.log.depth, 0);
    if (pending) {
      await flush();
      await pending;
    } else {
      while (st.tail) c.stubSettleSlice(st, st.gen);
    }
    assert.equal(w.log.writes.length, 6);
    assert.equal(w.log.depth, 0);
  }
});

function drainStubFrames(w) {
  let frames = 0;
  while (w.calls.frames.length) {
    assert.ok(++frames < 100, 'settlement must quiesce instead of spinning');
    w.runFrame();
  }
}

test('search coalesces rapid real fetch batches and resolves before its one owed chip sweep', async () => {
  const w = world(many(40), 4, {raf:true}), c = w.ctx;
  let sweeps = 0;
  c.virtualReconcile = function* () {};
  c.wbUpdateSyncSteps = function* () { sweeps++; };
  const p = c.boardStubSearch({});
  await flush();
  assert.ok(await p > 0, 'flush/search handshake resolves without frames');
  assert.ok(w.calls.fetches.length >= 3, 'multiple bounded fetch batches');
  const st = c.stubSt();
  assert.equal(st.searches, 0);
  assert.equal(st.reconcile, false);
  assert.equal(st.tail, null);
  assert.equal(st.chips, true);
  assert.equal(sweeps, 0, 'search promises do not wait for the owed sweep');
  drainStubFrames(w);
  assert.equal(sweeps, 1);
  assert.equal(st.chips, false);
  w.runFrame();
  assert.equal(sweeps, 1);
});

for (const ending of ['failure', 'cancellation', 'generation']) {
  test('search leaves a final chip sweep on ' + ending + ' only in the same generation', async () => {
    const w = chipWorld(), c = w.ctx, st = c.stubSession(), attempt = {};
    let release;
    // Hold at the wait boundary after a real reconcile has incurred chip debt.
    c.boardStubWait = () => new Promise(resolve => { release = resolve; });
    const p = c.boardStubSearch(attempt);
    st.reconcile = true;
    c.stubSettleSlice(st, st.gen);
    assert.equal(st.chips, true);
    assert.equal(w.log.begins, 0);
    if (ending === 'failure') {
      // Exercise the search rejection cleanup rather than just an empty batch.
      c.boardStubWait = () => Promise.reject(new Error('fetch failed'));
      release(1);
    } else {
      if (ending === 'cancellation') attempt.cancelled = true;
      else {
        c.BoardViewport.generation = () => st.gen + 1;
        const fresh = c.stubSession();
        assert.notEqual(fresh, st);
        assert.equal(fresh.chips, false);
      }
      release(0);
    }
    await p;
    assert.equal(st.searches, 0);
    assert.equal(w.log.begins, 0);
    drainStubFrames(w);
    assert.equal(w.log.writes.length, ending === 'generation' ? 0 : 6);
    assert.equal(w.log.depth, 0);
    assert.equal(c.stubSt().loading, 0);
  });
}

test('concurrent search owners defer chips until the last owner ends', async () => {
  const w = chipWorld(), c = w.ctx, st = c.stubSession(), a = {}, b = {};
  const releases = new Map();
  c.boardStubWait = attempt => new Promise(resolve => releases.set(attempt, resolve));
  const pa = c.boardStubSearch(a), pb = c.boardStubSearch(b);
  assert.equal(st.searches, 2);
  st.reconcile = true;
  c.stubSettleSlice(st, st.gen);
  assert.equal(st.chips, true);
  releases.get(a)(0);
  await pa;
  w.runFrame();
  assert.equal(st.searches, 1);
  assert.equal(w.log.begins, 0, 'first completion cannot release another owner');
  assert.equal(st.chips, true);
  releases.get(b)(0);
  await pb;
  assert.equal(st.searches, 0);
  drainStubFrames(w);
  assert.equal(w.log.writes.length, 6);
  assert.equal(st.chips, false);
  assert.equal(st.loading, 0);
});

test('an old generation search cannot release the new generation search owner or sweep', async () => {
  const w = chipWorld(), c = w.ctx, old = c.stubSession(), a = {}, b = {};
  const releases = new Map();
  c.boardStubWait = attempt => new Promise(resolve => releases.set(attempt, resolve));
  const pa = c.boardStubSearch(a);
  old.reconcile = true;
  c.stubSettleSlice(old, old.gen);
  const gen = old.gen;
  c.BoardViewport.generation = () => gen + 1;
  const fresh = c.stubSession();
  const pb = c.boardStubSearch(b);
  fresh.reconcile = true;
  c.stubSettleSlice(fresh, fresh.gen);
  releases.get(a)(0);
  await pa;
  drainStubFrames(w);
  assert.equal(fresh.searches, 1);
  assert.equal(fresh.chips, true);
  assert.equal(w.log.begins, 0, 'stale completion cannot sweep the replacement board');
  releases.get(b)(0);
  await pb;
  drainStubFrames(w);
  assert.equal(fresh.searches, 0);
  assert.equal(fresh.chips, false);
  assert.equal(w.log.writes.length, 6);
});

test('a failed fetch after a successful search batch still schedules the owed sweep', async () => {
  const w = world(many(40), 4, {raf:true}), c = w.ctx, fetch = c.fetch;
  let sweeps = 0;
  c.virtualReconcile = function* () {};
  c.wbUpdateSyncSteps = function* () { sweeps++; };
  c.fetch = url => w.calls.fetches.length ? Promise.reject(new Error('offline')) : fetch(url);
  const pending = c.boardStubSearch({});
  await flush();
  assert.ok(await pending > 0, 'successful first batch is retained after later fetch failure');
  assert.ok(stubsLeft(w) > 0, 'failed later batch remains unfilled');
  assert.equal(c.stubSt().searches, 0);
  assert.equal(c.stubSt().chips, true);
  assert.equal(sweeps, 0);
  drainStubFrames(w);
  assert.equal(sweeps, 1);
  assert.equal(c.stubSt().chips, false);
  assert.equal(c.stubSt().loading, 0);
});

for (const mode of ['ordinary', 'jump']) {
  test('nonsearch ' + mode + ' settlement keeps chip synchronization immediate', async () => {
    const w = world(many(10), 4, {raf:true}), c = w.ctx;
    let sweeps = 0;
    c.virtualReconcile = function* () {};
    c.wbUpdateSyncSteps = function* () { sweeps++; };
    if (mode === 'jump') {
      const pending = c.boardStubWait({});
      await flush();
      assert.ok(await pending > 0);
      assert.equal(sweeps, 1, 'jump waits for chips without an enclosing search');
    } else {
      w.runTimers();
      await flush();
      drainStubFrames(w);
      assert.equal(sweeps, 1);
    }
    assert.equal(c.stubSt().searches, 0);
    assert.equal(c.stubSt().chips, false);
  });
}


function bindRealForm(w) {
  const c = w.ctx;
  c.document = c.doc;
  c.doc.getElementById = () => null;
  c.doc.addEventListener = () => {};
  c.WsBoardNotes = {syncPills() {}, get() { return null; }};
  c.BoardPopupComposer = {shared() { return {isOpen() { return false; }, open(target) { w.calls.popup = target; }}; }};
  const form = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/form.js'), 'utf8');
  vm.runInContext('(function () {' + form + '})()', c);
}

function assertPanelBound(w, sec) {
  const pen = sec.querySelector('button.pfmention'), slot = sec.querySelector('[data-panel-note-slot]');
  assert.ok(pen && slot);
  const key = 'panel:' + w.ctx.topicKey(sec) + ':547';
  assert.equal(pen.getAttribute('data-bpc-key'), key);
  assert.equal(pen.getAttribute('data-bpc-title'), '[' + w.ctx.topicKey(sec) + '#547] Panel recap');
  assert.equal(slot.getAttribute('data-bpc-key'), key);
  w.ctx.wbBindBoard(sec);
  assert.equal(pen.listeners.click.length, 1, 'binding is idempotent');
  assert.equal(slot.listeners.click.length, 1, 'pill binding is idempotent');
  pen.listeners.click[0]();
  assert.equal(w.calls.popup.key, key, 'pencil opens the panel composer');
}

test('boot-collapsed children bind real panel pencils and pill slots on restore', () => {
  const w = world(['boot'], 1, {panelNotes:true});
  w.ctx.virtualCollapse(w.nodes[0]); // Boot virtualizes before form.js runs.
  bindRealForm(w);
  assert.equal(w.ctx.virtualHydrate(w.nodes[0]), true);
  assertPanelBound(w, w.nodes[0]);
});

test('docked stub fill binds real panel pencils and pill slots before frame mounting', async () => {
  const w = world(['near'], 1, {panelNotes:true, docked:['docked']});
  bindRealForm(w);
  await w.ctx.boardStubLoadAll();
  await flush();
  assertPanelBound(w, w.docked[0]);
});

test('more than 20 protected bodies leave room for an unprotected wanted fetch and mount', async () => {
  const w = world(many(25), 21);
  w.ctx.virtualIsNearNode = () => false;
  for (const sec of w.nodes.slice(0, 21)) {
    sec.setAttribute('data-open-asks', 'true');
    w.ctx.virtualCollapse(sec);
  }
  const wanted = w.nodes[24];
  w.ctx.virtualIsNearNode = sec => sec === wanted;
  w.ctx.anchorMark(wanted);
  w.ctx.boardStubWant(wanted);
  await flush();
  assert.equal(stub(wanted) || collapsed(wanted), false);
  assert.equal(body(wanted), true);
  for (let i = 0; i < 4; i++) {
    w.ctx.virtualHydrate(wanted);
    w.runTimers();
    await flush();
  }
  assert.equal(w.calls.fetches.length, 1, 'successful hydration does not refetch');
  assert.equal(w.ctx.virtualStore.has('t0'), true, 'open-ask bodies stay retained');
});

test('missing successful responses stop per-revision retries and resume on stream reconnect or changed hash', async () => {
  const w = world(['missing'], 0);
  delete w.server.missing;
  const sec = w.nodes[0];
  w.ctx.boardStubWant(sec);
  await flush();
  for (let i = 0; i < 6; i++) {
    w.ctx.virtualHydrate(sec);
    w.runTimers();
    await w.ctx.boardStubLoadAll();
    await flush();
  }
  assert.equal(w.calls.fetches.length, 1, 'missing topic cannot cause a refetch loop');
  w.ctx.boardStubStreamOpen();
  w.runTimers(); await flush();
  assert.equal(w.calls.fetches.length, 2, 'reconnect permits one retry');
  sec.setAttribute('data-th', 'v2'); w.server.missing = 'v2';
  w.ctx.boardStubWant(sec); await flush();
  assert.equal(w.calls.fetches.length, 3, 'new revision retries immediately');
  assert.equal(stub(sec) || collapsed(sec), false);
});


test('incremental panel insertion binds eagerly even when another topic triggers legacy fallback', () => {
  const w = world(['patch', 'missing'], 2);
  bindRealForm(w);
  const c = w.ctx, sec = w.nodes[0];
  c.onSessionReset = () => {};
  vm.runInContext(fs.readFileSync(path.join(__dirname, '../assets/dashboard-board-json.js'), 'utf8'), c);
  const topic = {entries_order:[], entries:{}};
  const input = {boardJson:true, order:['patch', 'missing'], hashes:{patch:'v2', missing:'v2'}, topics:{patch:sec, missing:w.nodes[1]}, shellHTML:''};
  c.boardJsonActive = true; c.boardJsonInput = input; c.boardJsonSlow = false;
  c.boardJsonComposition = {isComposing() {return false;}};
  c.boardJsonAdopt = () => false;
  c.boardJsonCtrl = {
    topic: () => topic, applied: () => topic,
    patchTopic(section) {
      section.appendChild(makeEl('div', {class:'topic-stream'}, [
        makeEl('article', {class:'wb-entry', 'data-panel':'547'}, [
          makeEl('span', {class:'entry-recap', 'data-fixture-text':'Panel recap'}),
          makeEl('button', {class:'ibtn pfmention', 'data-bpc-trigger':'', 'data-bpc-kind':'panel'}),
          makeEl('span', {class:'bpc-pill-slot', 'data-panel-note-slot':''}),
        ]),
      ]));
      return {status:'patched', mutations:1, inserted:[section]};
    },
  };
  c.anchorNode = key => key === 't:patch' ? sec : null;
  c.boardAdmitUserCloses = () => {};
  c.boardReadGuards = () => ({});
  c.boardSeen = {};
  c.swap = () => {w.calls.fallback = true;};
  const apply = c.boardJsonPrepare('new', input);
  assert.equal(typeof apply, 'function');
  apply();
  assert.equal(w.calls.fallback, true, 'missing sibling exercises the early fallback return');
  assertPanelBound(w, sec);
});

test('settle slice runs each post pass once per topic and wbRail.refresh once per slice after BoardScroll commit', async () => {
  const w = world(many(8), 4, { raf: true, ledger: true });
  const c = w.ctx, events = [], writeQueue = [];
  c.virtualIsNearNode = () => true;
  const origBegin = c.BoardScroll.beginUpdate.bind(c.BoardScroll);
  const origCommit = c.BoardScroll.commitUpdate.bind(c.BoardScroll);
  c.BoardScroll.beginUpdate = (why, ...rest) => { events.push('begin:' + why); return origBegin(why, ...rest); };
  c.BoardScroll.commitUpdate = token => { events.push('commit:' + (token && token.reason)); return origCommit(token); };
  c.wsWritePhase = fn => { events.push('queueRich'); writeQueue.push(fn); };
  c.watchBoard = sec => events.push('watch:' + c.topicKey(sec));
  c.bandBoard = sec => events.push('band:' + c.topicKey(sec));
  c.mountFramesPaced = sec => events.push('frames:' + c.topicKey(sec));
  c.mountFrames = sec => events.push('framesImmediate:' + c.topicKey(sec));
  c.WsCards.decorate = sec => events.push('decorate:' + c.topicKey(sec));
  c.fmtTimes = sec => events.push('fmtTimes:' + c.topicKey(sec));
  const origCount = c.wsResidencyLedger.countDomNodes;
  c.wsResidencyLedger.countDomNodes = sec => {
    const k = c.topicKey(sec);
    if (k && Number(k.slice(1)) >= 4) events.push('count:' + k);
    return origCount(sec);
  };
  const origSetSurface = c.wsResidencyLedger.setSurfaceItemNodes;
  c.wsResidencyLedger.setSurfaceItemNodes = (surface, k, count) => {
    if (surface === 'board' && Number(String(k).slice(1)) >= 4) events.push('surface:' + k);
    return origSetSurface(surface, k, count);
  };
  c.mermaid = secs => secs.forEach(sec => events.push('mermaid:' + c.topicKey(sec)));
  c.math = secs => secs.forEach(sec => events.push('math:' + c.topicKey(sec)));
  c.wbRail = { refresh() { events.push('rail:refresh'); } };

  w.runTimers();
  await flush();
  assert.equal(events.some(e => e.startsWith('watch:') || e === 'rail:refresh'), false, 'post passes wait for settle slice');
  events.length = 0;

  w.runFrame();
  const commitIdx = events.lastIndexOf('commit:stub-settle');
  assert.ok(commitIdx >= 0, 'stub-settle commit runs');
  const postEvents = events.slice(commitIdx + 1);
  assert.equal(events.slice(0, commitIdx).some(e => /^(watch|band|frames|decorate|fmtTimes|count|surface|rail):/.test(e)), false, 'no post pass runs before BoardScroll commit');
  for (const k of ['t4', 't5', 't6', 't7']) {
    for (const pass of ['watch', 'band', 'frames', 'decorate', 'fmtTimes', 'count', 'surface']) {
      assert.equal(postEvents.filter(e => e === `${pass}:${k}`).length, 1, `${pass} runs once for ${k}`);
    }
    assert.equal(events.includes(`mermaid:${k}`), false, 'mermaid waits for queued wsWritePhase');
    assert.equal(events.includes(`math:${k}`), false, 'math waits for queued wsWritePhase');
  }
  assert.equal(postEvents.filter(e => e === 'rail:refresh').length, 1, 'wbRail.refresh runs once per slice');
  assert.ok(postEvents.lastIndexOf('rail:refresh') > postEvents.lastIndexOf('surface:t7'), 'wbRail.refresh runs after topic post loop');

  while (writeQueue.length) writeQueue.shift()();
  for (const k of ['t4', 't5', 't6', 't7']) {
    assert.equal(events.filter(e => e === `mermaid:${k}`).length, 1, `mermaid runs once for ${k}`);
    assert.equal(events.filter(e => e === `math:${k}`).length, 1, `math runs once for ${k}`);
  }
});

test('manual load when residency ceiling is full hydrates without re-pausing and clears paused UI', async () => {
  const w = world(many(8), 2, { raf: true, ledger: true });
  const c = w.ctx;
  c.wsWritePhase = fn => fn();
  c.wsResidencyLedger.configure({ connectedNodes: 5 });
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't0', 10);
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), false, 'ceiling starts exhausted');

  // Non-manual background load pauses stubs instead of fetching.
  await c.boardStubLoadAll();
  assert.equal(w.calls.fetches.length, 0);
  const target = w.nodes[5], other = w.nodes[6];
  assert.equal(target.getAttribute('data-wb-residency-paused'), '1');
  const btn = target.querySelector('.wb-residency-load');
  assert.ok(btn && btn.listeners.click && btn.listeners.click.length === 1, 'paused stub exposes Load topic button');

  const hydrateOpts = [];
  const origHydrate = c.virtualHydrate;
  c.virtualHydrate = (sec, opts) => {
    hydrateOpts.push({ key: c.topicKey(sec), opts: opts ? { ...opts } : null });
    return origHydrate(sec, opts);
  };
  const immediateMounted = [], pacedMounted = [];
  c.mountFrames = sec => immediateMounted.push(c.topicKey(sec));
  c.mountFramesPaced = sec => pacedMounted.push(c.topicKey(sec));

  // Clicking the Load topic button invokes virtualHydrate(sec, { immediate: true, manual: true }).
  btn.listeners.click[0]();
  assert.equal(c.stubSt().manual.has('t5'), true, 'manual key tracked in stub state');
  // A concurrent/subsequent non-manual load check must not re-pause the manual key.
  await c.boardStubLoadAll();
  assert.equal(w.calls.fetches.length, 1);
  await flush();

  assert.equal(target.hasAttribute('data-wb-residency-paused'), false, 'paused attribute cleared on fill');
  assert.equal(target.querySelector('.wb-residency-load'), null, 'Load topic button removed on fill');
  w.runFrame();

  assert.equal(stub(target) || collapsed(target), false, 'manual target is hydrated');
  assert.equal(body(target), true);
  assert.equal(target.hasAttribute('data-wb-residency-paused'), false, 'manual target is not re-paused');
  assert.equal(target.querySelector('.wb-residency-load'), null);
  assert.ok(immediateMounted.includes('t5'), 'manual load runs immediate mountFrames');
  assert.equal(pacedMounted.includes('t5'), false, 'manual load does not downgrade to mountFramesPaced');
  const settleCall = hydrateOpts.find(h => h.key === 't5' && h.opts && h.opts.deferPost);
  assert.deepEqual(settleCall && settleCall.opts, { deferPost: true, manual: true, immediate: true });
  assert.equal(other.getAttribute('data-wb-residency-paused'), '1', 'non-manual stub remains paused');
  assert.equal(stub(other) && collapsed(other), true);
});

test('residency overshoot stays bounded within one settle slice and next slice sees updated counts', async () => {
  const w = world(many(10), 2, { raf: true, ledger: true });
  const c = w.ctx;
  c.wsWritePhase = fn => fn();
  c.virtualIsNearNode = () => true;
  c.wsResidencyLedger.configure({ connectedNodes: 10 });
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't0', 4);
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't1', 4);
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), true, 'starts below ceiling (8 <= 10)');

  // Make each hydrated topic cost 3 ms so STUB_SLICE_MS (6 ms) caps each slice at 2 topics.
  const sliceHydrates = [];
  const origHydrate = c.virtualHydrate;
  c.virtualHydrate = (sec, opts) => {
    const ok = origHydrate(sec, opts);
    if (ok) {
      w.clock.t += 3;
      sliceHydrates.push(c.topicKey(sec));
    }
    return ok;
  };

  w.runTimers();
  await flush();
  assert.equal(sliceHydrates.length, 0, 'hydration waits for settle slices');

  // Slice 1 hydrates 2 topics (t2, t3), crossing ceiling 10 -> post-slice pass updates ledger to 16.
  w.runFrame();
  assert.deepEqual(sliceHydrates, ['t2', 't3'], 'first slice hydrates one 2-topic slice');
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), false, 'next slice sees updated counts and closed gate');

  // Drain remaining slices; gate must block auto-expansion of t4..t9.
  while (w.calls.frames.length) w.runFrame();
  assert.deepEqual(sliceHydrates, ['t2', 't3'], 'overshoot beyond ceiling stays <= 1 slice (2 topics)');
  for (const n of w.nodes.slice(4)) {
    assert.equal(collapsed(n), true, `${c.topicKey(n)} remains collapsed`);
    assert.equal(n.getAttribute('data-wb-residency-paused'), '1', `${c.topicKey(n)} is marked residency-paused`);
  }
});

test('wanted (non-manual) stub bypasses residency pause when ceiling is exhausted, preserves immediate when requested, and clears st.want', async () => {
  const w = world(many(8), 2, { raf: true, ledger: true });
  const c = w.ctx;
  c.wsWritePhase = fn => fn();
  c.wsResidencyLedger.configure({ connectedNodes: 5 });
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't0', 10);
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), false, 'ceiling starts exhausted');

  const hydrateOpts = [];
  const origHydrate = c.virtualHydrate;
  c.virtualHydrate = (sec, opts) => {
    hydrateOpts.push({ key: c.topicKey(sec), opts: opts ? { ...opts } : null });
    return origHydrate(sec, opts);
  };
  const immediateMounted = [], pacedMounted = [];
  c.mountFrames = sec => immediateMounted.push(c.topicKey(sec));
  c.mountFramesPaced = sec => pacedMounted.push(c.topicKey(sec));

  // Mark t5 as wanted (non-manual) and t6 as wanted with immediate: true.
  const t5 = w.nodes[5], t6 = w.nodes[6], other = w.nodes[7];
  c.virtualIsNearNode = sec => sec === w.nodes[0] || sec === t5 || sec === t6;
  assert.equal(c.virtualHydrate(t5), false);
  assert.equal(c.stubSt().want.has('t5'), true);
  assert.equal(c.stubSt().manual.has('t5'), false);
  await flush();
  assert.equal(c.virtualHydrate(t6, { immediate: true }), false);
  assert.equal(c.stubSt().wantImmediate.has('t6'), true);
  assert.equal(c.stubSt().manual.has('t6'), false);
  await flush();
  while (w.calls.frames.length) w.runFrame();

  for (const [n, k] of [[t5, 't5'], [t6, 't6']]) {
    assert.equal(stub(n) || collapsed(n), false, `${k} wanted stub settles hydrated`);
    assert.equal(body(n), true);
    assert.equal(n.hasAttribute('data-wb-residency-paused'), false, `${k} is not paused`);
    assert.equal(n.querySelector('.wb-residency-load'), null);
    assert.equal(c.stubSt().want.has(k), false, `st.want cleared for ${k}`);
    assert.equal(c.stubSt().wantImmediate.has(k), false, `st.wantImmediate cleared for ${k}`);
  }
  const t5Call = hydrateOpts.find(h => h.key === 't5' && h.opts && h.opts.deferPost);
  const t6Call = hydrateOpts.find(h => h.key === 't6' && h.opts && h.opts.deferPost);
  assert.deepEqual(t5Call && t5Call.opts, { deferPost: true });
  assert.deepEqual(t6Call && t6Call.opts, { deferPost: true, immediate: true });
  assert.ok(pacedMounted.includes('t5'), 'non-immediate wanted stub uses paced mount');
  assert.ok(immediateMounted.includes('t6'), 'immediate wanted stub uses immediate mount');
  assert.equal(pacedMounted.includes('t6'), false, 'navigation never takes the paced path');
  assert.equal(other.getAttribute('data-wb-residency-paused'), '1', 'non-manual non-wanted stub stays paused');
  assert.equal(stub(other) && collapsed(other), true);
});

test('direct hydration before settle clears immediate intent for a later paced request', async () => {
  const w = world(['t6'], 0, { raf: true });
  const c = w.ctx, topic = w.nodes[0], mounts = [];
  c.mountFrames = sec => mounts.push('immediate:' + c.topicKey(sec));
  c.mountFramesPaced = sec => mounts.push('paced:' + c.topicKey(sec));

  assert.equal(c.virtualHydrate(topic, { immediate: true }), false);
  const st = c.stubSt();
  await st.load;
  assert.equal(st.wantImmediate.has('t6'), true);
  assert.equal(st.mount[0], topic, 'body installed, settle frame still queued');
  assert.equal(c.virtualHydrate(topic, { immediate: true }), true);
  assert.equal(st.want.has('t6'), false);
  assert.equal(st.wantImmediate.has('t6'), false, 'direct hydrate consumed the request');
  assert.deepEqual(mounts, ['immediate:t6']);

  // A new revision misses the cache before the pending mount can clear stale intent.
  assert.equal(c.virtualCollapse(topic), true);
  topic.setAttribute('data-th', 'v2');
  w.server.t6 = 'v2';
  assert.equal(c.virtualHydrate(topic), false);
  await st.load;
  w.runFrame();
  assert.equal(topic.querySelector('.tdoc').getAttribute('data-rev'), 'v2');
  assert.deepEqual(mounts, ['immediate:t6', 'paced:t6']);
});

test('boardStubWait batch preserves wanted bypass when ceiling is exhausted', async () => {
  const w = world(many(8), 2, { raf: true, ledger: true });
  const c = w.ctx;
  c.wsWritePhase = fn => fn();
  c.wsResidencyLedger.configure({ connectedNodes: 5 });
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't0', 10);

  const wanted = w.nodes[4];
  c.virtualIsNearNode = sec => sec === w.nodes[0] || sec === wanted;
  c.stubSt().want.add('t4');
  const pending = c.boardStubWait();
  assert.ok(pending && typeof pending.then === 'function');
  await flush();
  const res = await pending;
  assert.ok(res > 0);
  assert.equal(stub(wanted) || collapsed(wanted), false, 'wanted target in boardStubWait settles hydrated');
  assert.equal(wanted.hasAttribute('data-wb-residency-paused'), false);
  assert.equal(c.stubSt().want.has('t4'), false, 'st.want cleared after boardStubWait');
});

test('same-hash stub canonical replacement intentionally updates both lazy inputs', () => {
  const w = world(names, 3), c = w.ctx, key = 't9';
  const stubNode = w.nodes[9].cloneNode(true), filled = fullTopic(key);
  let value = stubNode, writes = 0;
  const descriptor = {enumerable:true, configurable:true, get:()=>value, set:n=>{writes++;value=n;}};
  const topics = {}, otherTopics = {};
  Object.defineProperty(topics,key,descriptor); Object.defineProperty(otherTopics,key,descriptor);
  c.boardRendered = {topics}; c.boardLatest = {html:{topics:otherTopics}};
  c.boardStubCanon(key,'wrong',filled);
  assert.equal(writes,0); assert.equal(value,stubNode,'different revision cannot overwrite canonical stub');
  c.boardStubCanon(key,c.topicSeen(stubNode),filled);
  assert.equal(writes,1,'shared accessor is intentionally replaced once; the second input already sees full bytes');
  assert.equal(c.boardRendered.topics[key],c.boardLatest.html.topics[key]);
  assert.equal(c.boardRendered.topics[key].hasAttribute('data-wb-stub'),false);
  // Independent snapshots must each receive the same-hash full replacement.
  c.boardRendered = {topics:{[key]:stubNode}}; c.boardLatest = {html:{topics:{[key]:stubNode.cloneNode(true)}}};
  c.boardStubCanon(key,c.topicSeen(stubNode),filled);
  for (const input of [c.boardRendered,c.boardLatest.html]) {
    assert.equal(input.topics[key].hasAttribute('data-wb-stub'),false);
    assert.notEqual(input.topics[key],filled);
  }
});
