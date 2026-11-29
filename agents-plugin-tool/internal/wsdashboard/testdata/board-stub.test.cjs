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
    open: false,
    scrollTop: 0,
    style: { setProperty() {}, removeProperty() {}, getPropertyValue() { return ''; } },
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
    closest() { return null; },
    querySelector(sel) {
      if (sel === ':scope > .tophead') return el.children.find(c => c.classList.contains('tophead')) || null;
      return el.querySelectorAll(sel)[0] || null;
    },
    querySelectorAll(sel) {
      const out = [];
      const topic = /^section\.topic\[data-topic="([^"]*)"\]$/.exec(sel);
      (function walk(node) {
        for (const c of node.children) {
          const isTopic = c.tagName === 'SECTION' && c.classList.contains('topic');
          let hit = false;
          if (topic) hit = isTopic && c.getAttribute('data-topic') === topic[1];
          else if (sel === 'section.topic[data-wb-stub]') hit = isTopic && c.hasAttribute('data-wb-stub');
          else if (sel === 'section.topic[data-topic]') hit = isTopic && c.hasAttribute('data-topic');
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

const flush = () => new Promise(r => setImmediate(r));

// world serves a board of names: the first `whole` drawn in full, the rest
// as stubs; the fetch answers each stub's full section from `server`.
function world(names, whole, opts = {}) {
  const nodes = names.map((n, i) => (i < whole ? fullTopic(n) : stubTopic(n)));
  // opts.docked: stubs the board placed outside its region (a docked card).
  const docked = (opts.docked || []).map(n => stubTopic(n));
  const board = makeEl('div', { id: 'r-board', class: 'r-board' }, nodes);
  const bcol = makeEl('div', { id: 'bcol' }, [board]);
  const dock = makeEl('div', { id: 'dock' }, docked);
  const body = makeEl('body', {}, [bcol, dock]);
  const server = Object.assign({}, ...names.concat(opts.docked || []).map(n => ({ [n]: 'v1' })), opts.server || {});
  const parsed = new Map();
  const calls = { fetches: [], timers: [], mounted: [], connected: [] };
  const canon = () => ({ topics: Object.fromEntries(nodes.map(n => [n.getAttribute('data-topic'), n.cloneNode(true)])) });
  const ctx = {
    window: null,
    rid: 'sess',
    location: { pathname: '/s/sess/', search: '' },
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
          const node = parsed.get(html) || null;
          tpl.content = { firstElementChild: node, childNodes: node ? [node] : [] };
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
        parsed.set(html, fullTopic(n, server[n]));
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
  ctx.wbHistory = { capture: () => [], init: () => {}, restore: () => {} };
  ctx.WsCards = { isDocked: () => false, decorate: () => {} };
  vm.createContext(ctx);
  vm.runInContext(src, ctx);
  ctx.anchorSized.bounded = true;
  ctx.boardRendered = canon();
  ctx.boardLatest = { hash: 'h', html: canon() };
  return { ctx, nodes, docked, board, server, calls, runTimers() { const t = calls.timers.splice(0); t.forEach(x => x.fn()); return t; } };
}

const names = Array.from({ length: 10 }, (_, i) => `t${i}`);
const stub = n => n.hasAttribute('data-wb-stub');
const collapsed = n => n.hasAttribute('data-wb-virtual');
const body = n => n.children.length > 1;

test('the idle fill installs every stub body in one request: near stubs mount, far ones hydrate at once on scroll-near', async () => {
  const w = world(names, 4);
  // Loading the page schedules the fill; its timer runs at idle.
  assert.equal(w.calls.timers.length, 1);
  w.ctx.anchorMark(w.nodes[1]); // t0..t3 near: no stub near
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
  w.ctx.anchorMark(w.nodes[8]);
  assert.equal(collapsed(w.nodes[8]), false);
  assert.equal(body(w.nodes[8]), true);
  assert.equal(w.nodes[8].children[1].getAttribute('data-rev'), 'v1');
  assert.equal(w.calls.fetches.length, 1);
});

test('a stub wanted before the fill (scrolled near) fetches at once, shares one request, and mounts on arrival', async () => {
  const w = world(names, 3);
  w.ctx.anchorMark(w.nodes[2]); // t3, t4 near and still stubs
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
  w.ctx.anchorMark(w.nodes[0]);
  // The stream brings t9 v2 before the fill: morphBoard stashes it on the far
  // collapsed card, which stops being a stub.
  assert.equal(w.ctx.virtualStashUpdate(w.nodes[9], fullTopic('t9', 'v2')), true);
  assert.equal(stub(w.nodes[9]), false, 'the stashed update strips data-wb-stub');
  assert.equal(w.nodes[9].getAttribute('data-th'), 'v2');
  // A near stub is not stashed: morphBoard replaces it with the full topic.
  w.ctx.anchorMark(w.nodes[5]);
  const near = w.nodes[4];
  assert.equal(w.ctx.virtualStashUpdate(near, fullTopic('t4', 'v2')), false);
  w.runTimers();
  await flush();
  assert.ok(!new URL(w.calls.fetches[0], 'http://x').searchParams.getAll('name').includes('t9'), 'a stashed update is no stub to fill');
  w.ctx.anchorMark(w.nodes[9]);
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
  const target = id => ({ id, tagName: 'DIV', hasAttribute: () => false, closest: () => null, scrollIntoView() { events.push('scroll:' + id); } });
  const context = vm.createContext({
    window: {}, doc: { body: { classList: { contains: () => false } } }, grid: null, tkApi: null,
    $: id => nodes[id] || null, boardBoxes: () => [], inBoard: n => !!n && Object.values(nodes).includes(n),
    virtualHydrateForTarget: id => { events.push('hydrate:' + id); return false; },
    boardStubWait: () => (Object.keys(nodes).length ? null : new Promise(r => { resolveFill = r; })),
  });
  vm.runInContext(func(readAssetSource('wsdashboard', 'dashboard.js'), 'boardJump'), context);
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
