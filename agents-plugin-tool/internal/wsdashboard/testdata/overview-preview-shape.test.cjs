'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const overviewSrc = readAssetSource('wsdashboard', 'overview.js');
const schedulerSrc = require('./scheduler-source.cjs')();
const boardCSS = readAssetSource('wsdashboard', 'dashboard-board.css');
const overviewCSS = readAssetSource('wsdashboard', 'dashboard-overview.css');
const shellCSS = readAssetSource('wsdashboard', 'dashboard-shell.css');

function makeMiniDom() {
  const stats = { rafs: 0 };

  function matchSingle(el, sel) {
    sel = sel.trim();
    if (!sel) return false;
    const m = sel.match(/^([a-z0-9]*)((?:[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\])*)$/i);
    if (!m) return false;
    if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
    const tokens = m[2].match(/[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\]/g) || [];
    return tokens.every(tok => {
      if (tok[0] === '.') return el.classList.contains(tok.slice(1));
      if (tok[0] === '#') return el.getAttribute('id') === tok.slice(1);
      const eq = tok.indexOf('=');
      if (eq < 0) return el.hasAttribute(tok.slice(1, -1));
      const k = tok.slice(1, eq);
      const v = tok.slice(eq + 2, -2);
      return el.getAttribute(k) === v;
    });
  }

  class El {
    constructor(tag, attrs = {}, children = []) {
      this.nodeType = 1;
      this.tagName = tag.toUpperCase();
      this.attrs = {};
      this.children = [];
      this.parentNode = null;
      this.style = {
        _vars: {},
        setProperty(k, v) { this._vars[k] = String(v); },
        getPropertyValue(k) { return this._vars[k] || ''; },
      };
      this.hidden = false;
      this.inert = false;
      this.scrollTop = 0;
      this._text = attrs._text || '';
      this._rect = attrs._rect || { top: 20, bottom: 108, left: 0, right: 400, width: 400, height: 88 };
      this.listeners = {};
      for (const [k, v] of Object.entries(attrs)) {
        if (k === '_text' || k === '_rect') continue;
        this.attrs[k] = String(v);
      }
      const self = this;
      this.classList = {
        contains: c => (self.attrs.class || '').split(/\s+/).filter(Boolean).includes(c),
        add: c => {
          const parts = (self.attrs.class || '').split(/\s+/).filter(Boolean);
          if (!parts.includes(c)) parts.push(c);
          self.attrs.class = parts.join(' ');
        },
        remove: c => {
          self.attrs.class = (self.attrs.class || '').split(/\s+/).filter(x => x && x !== c).join(' ');
        },
        toggle: (c, force) => {
          const has = self.classList.contains(c);
          const want = force === undefined ? !has : !!force;
          if (want) self.classList.add(c);
          else self.classList.remove(c);
          return want;
        },
      };
      for (const ch of children) this.appendChild(ch);
    }
    get parentElement() { return this.parentNode; }
    get firstChild() { return this.children[0] || null; }
    get firstElementChild() { return this.children[0] || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i >= 0 ? this.parentNode.children[i + 1] || null : null;
    }
    get className() { return this.attrs.class || ''; }
    set className(v) { this.attrs.class = String(v); }
    get id() { return this.attrs.id || ''; }
    set id(v) { this.attrs.id = String(v); }
    get textContent() {
      if (this.children.length === 0) return this._text;
      return this._text + this.children.map(c => c.textContent).join('');
    }
    set textContent(v) {
      this._text = String(v);
      this.children.forEach(c => { c.parentNode = null; });
      this.children = [];
    }
    get isConnected() {
      for (let p = this; p; p = p.parentNode) if (p === html) return true;
      return false;
    }
    hasAttribute(k) { return k in this.attrs; }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    removeAttribute(k) { delete this.attrs[k]; }
    appendChild(n) {
      if (n.parentNode) n.parentNode.removeChild(n);
      n.parentNode = this;
      this.children.push(n);
      return n;
    }
    insertBefore(n, ref) {
      if (n.parentNode) n.parentNode.removeChild(n);
      n.parentNode = this;
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i < 0) this.children.push(n);
      else this.children.splice(i, 0, n);
      return n;
    }
    removeChild(n) {
      const i = this.children.indexOf(n);
      if (i >= 0) this.children.splice(i, 1);
      n.parentNode = null;
      return n;
    }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    contains(n) {
      for (let p = n; p; p = p.parentNode) if (p === this) return true;
      return false;
    }
    closest(sel) {
      const parts = sel.split(',').map(s => s.trim());
      for (let p = this; p; p = p.parentNode) {
        if (parts.some(part => matchSingle(p, part))) return p;
      }
      return null;
    }
    cloneNode(deep) {
      const copyAttrs = Object.assign({}, this.attrs);
      copyAttrs._text = this._text;
      copyAttrs._rect = Object.assign({}, this._rect);
      const clone = new El(this.tagName.toLowerCase(), copyAttrs);
      if (deep) {
        for (const ch of this.children) clone.appendChild(ch.cloneNode(true));
      }
      return clone;
    }
    querySelectorAll(sel) {
      const parts = sel.split(',').map(s => s.trim()).filter(Boolean);
      const hasChild = parts.some(s => s.includes(' > '));
      if (hasChild) {
        const out = [];
        for (const s of parts) {
          if (s.includes(' > ')) {
            const fromScope = s.startsWith(':scope > ');
            const chain = (fromScope ? s.slice(':scope > '.length) : s).split(' > ').map(x => x.trim());
            let cur = fromScope ? [this] : this.querySelectorAll(chain.shift());
            for (const seg of chain) {
              const next = [];
              for (const node of cur) {
                for (const ch of node.children) {
                  if (matchSingle(ch, seg)) next.push(ch);
                }
              }
              cur = next;
            }
            for (const hit of cur) if (!out.includes(hit)) out.push(hit);
          } else {
            for (const hit of this.querySelectorAll(s)) if (!out.includes(hit)) out.push(hit);
          }
        }
        return out;
      }
      const out = [];
      (function walk(node) {
        for (const ch of node.children) {
          if (parts.some(s => matchSingle(ch, s))) out.push(ch);
          walk(ch);
        }
      })(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    getBoundingClientRect() { return Object.assign({}, this._rect); }
    focus() { doc.activeElement = this; }
    addEventListener(type, fn) { (this.listeners[type] || (this.listeners[type] = [])).push(fn); }
    removeEventListener(type, fn) {
      if (!this.listeners[type]) return;
      this.listeners[type] = this.listeners[type].filter(f => f !== fn);
    }
  }

  const html = new El('html');
  const body = new El('body');
  html.appendChild(body);
  const docListeners = {};
  const doc = {
    documentElement: html,
    body,
    scrollingElement: html,
    activeElement: null,
    createElement: tag => new El(tag),
    createElementNS: (ns, tag) => {
      assert.equal(ns, 'http://www.w3.org/2000/svg');
      const el = new El(tag);
      el.namespaceURI = ns;
      return el;
    },
    getElementById: id => html.querySelector('#' + id),
    querySelector: sel => html.querySelector(sel),
    querySelectorAll: sel => html.querySelectorAll(sel),
    addEventListener: (t, fn) => { (docListeners[t] || (docListeners[t] = [])).push(fn); },
    dispatch: (t, evt) => { (docListeners[t] || []).forEach(fn => fn(evt)); },
  };
  return { El, html, body, doc, stats };
}

function collectIds(el, out = []) {
  if (el.hasAttribute('id')) out.push(el.getAttribute('id'));
  for (const ch of el.children) collectIds(ch, out);
  return out;
}

function installScheduler(ctx, win, microtasks) {
  vm.runInContext(schedulerSrc, ctx);
  assert.equal(typeof win.wsLayoutScheduler?.flush, 'function', 'production layout-phase scheduler installed');
  return function flush() {
    for (let round = 0; round < 64; round++) {
      win.wsLayoutScheduler.flush();
      while (microtasks.length) microtasks.shift()();
      const pending = win.wsLayoutScheduler.pending();
      if (!pending.reads && !pending.writes && !pending.postReads && !pending.trailingWrites) break;
    }
  };
}

function openPreview(options = {}, agents) {
  const { El, body, doc, stats } = makeMiniDom();
  const grid = new El('main', { class: 'dgrid live' });
  const bcol = new El('div', { id: 'bcol', _rect: { top: 0, bottom: 900, left: 20, right: 540, width: 520, height: 900 } });
  const board = new El('div', { id: 'r-board', class: 'r-board' });
  const toolbar = new El('div', { class: 'board-toolbar', _rect: { top: -80, bottom: -40, height: 40 } }, [
    new El('button', { class: 'board-overview', _rect: { top: -80, bottom: -40, height: 40 } }),
  ]);
  const bgal = new El('div', { id: 'bgal', class: 'bgal' }, [
    new El('div', { class: 'gal-viewport' }),
    new El('div', { class: 'gal-rail' }),
  ]);
  bgal.hidden = true;

  const sourceAgo = new El('time', { class: 'tago', 'data-at': '1700000000000', datetime: '2023-11-14T22:13:20Z', title: 'November 14, 2023 at 22:13', _text: '5m' });
  const topic = new El('section', {
    class: 'topic quiet',
    id: 'topic-alpha',
    'data-topic': 'alpha',
    'data-state': 'discussing',
    'data-size': 'open',
    _rect: { top: 20, bottom: 512, height: 492 },
  }, [
    new El('div', { class: 'tophead', id: 'th-alpha' }, [
      new El('div', { class: 'tbar', id: 'tb-alpha' }, [
        new El('span', { class: 'tname', id: 'tn-alpha', _text: 'Alpha Topic' }),
        sourceAgo,
        new El('span', { class: 'topic-state dw', role: 'button', tabindex: '0', 'aria-expanded': 'true', 'aria-label': 'Discussing' }, [
          new El('span', { class: 'wb-state-pill discuss', id: 'pill-alpha', _text: 'Discussing' }),
        ]),
      ]),
      new El('div', { class: 'trecap', id: 'rc-alpha' }, [
        new El('div', { class: 'rtext', _text: 'Formatted recap text' }),
      ]),
    ]),
    new El('div', { class: 'tbody', id: 'body-alpha', _text: 'Full body should not be cloned' }),
  ]);

  const card = new El('div', {
    class: 'bcard',
    id: 'card-term-1',
    'data-card': 'term-1',
    'data-kind': 'terminal',
    'data-file-state': 'preview',
    'data-exited': '',
    'data-size': 'open',
    _rect: { top: 118, bottom: 154, height: 36 },
  }, [
    new El('div', { class: 'bc-in', id: 'bcin-term-1' }, [
      new El('div', { class: 'bc-hd', id: 'bchd-term-1' }, [
        new El('span', { class: 'bc-nm', id: 'bcnm-term-1', _text: 'Terminal 1' }),
        new El('span', { class: 'bc-kind', _text: 'TERM' }),
      ]),
      new El('div', { class: 'bc-body', id: 'bcbody-term-1', _text: 'xterm body should not be cloned' }),
    ]),
  ]);

  board.appendChild(toolbar);
  board.appendChild(topic);
  board.appendChild(card);
  bcol.appendChild(board);
  grid.appendChild(bcol);
  body.appendChild(grid);
  body.appendChild(bgal);

  const cachedHeights = new Map([[topic, 420], [card, 180]]);
  const microtasks = [];
  const released = [];
  const settled = [], navigations = [];
  const storage = {};
  const win = {
    innerWidth: 1600,
    innerHeight: 900,
    matchMedia: () => ({ matches: true }),
    WsCards: { isFourCol: () => true, relayout: () => {} },
    wbHistory: { navigate(n, opts) {
      navigations.push([n.getAttribute('data-topic'), n.parentNode.className, n.hasAttribute('data-overview-live'), opts.alignBottom, opts.behavior]);
    } },
    WsBoardAnchor: {
      free: () => false,
      windowInfo: () => ({
        indexOf: n => (cachedHeights.has(n) ? 0 : -1),
        heightOf: n => cachedHeights.get(n),
      }),
      releaseNode: (n, opts) => released.push({ n, opts }),
      settle: opts => settled.push(opts || null),
    },
    wsT: k => k,
    addEventListener: () => {},
    removeEventListener: () => {},
  };

  const ctx = vm.createContext({
    document: doc,
    window: win,
    sessionStorage: {
      getItem: k => (k in storage ? storage[k] : null),
      setItem: (k, v) => { storage[k] = String(v); },
      removeItem: k => { delete storage[k]; },
    },
    getComputedStyle: () => ({ overflowY: 'visible', marginBottom: '6px', scrollPaddingTop: '0', getPropertyValue: () => '' }),
    requestAnimationFrame: () => { stats.rafs++; return 1; },
    performance: { now: () => 0 },
    innerHeight: 900,
    innerWidth: 1600,
    setTimeout: () => 1,
    clearTimeout: () => {},
    queueMicrotask: fn => microtasks.push(fn),
    wsT: k => k,
    Event: function Event(type) { this.type = type; },
  });
  vm.runInContext(overviewSrc, ctx);
  const flush = installScheduler(ctx, win, microtasks);

  if (agents) win.WsOverviewAgents = { createController: hooks => { agents.jumpToTopic = hooks.jumpToTopic; return agents; } };
  win.WsOverview.mount({
    board,
    toolbar,
    rid: 'test-rid',
    place: () => {},
    keep: () => {},
    ...options,
  });

  // Enter Overview: standalone overlay mounts on body and alpha enters Quick Look.
  win.WsOverview.toggle();
  flush();
  assert.equal(win.WsOverview.active(), true);
  return { ctx, win, body, board, bgal, toolbar, topic, doc, flush, stats, sourceAgo, released, navigations };
}

test('Quick Look waits for the mounted topic body, skips failed fills, refreshes and non-topic previews', () => {
  let stub = true;
  const { win, topic, doc, flush, navigations } = openPreview({
    onPreview(node) { if (stub) node.setAttribute('data-wb-stub', ''); },
  });
  assert.deepEqual(navigations, []);
  win.WsOverview.onStubFilled(null);
  assert.deepEqual(navigations, []);
  stub = false;
  topic.removeAttribute('data-wb-stub');
  win.WsOverview.onStubFilled(topic);
  const landing = ['alpha', 'overview-preview-stage', true, true, 'instant'];
  assert.deepEqual(navigations, [landing]);
  win.WsOverview.refresh();
  flush();
  const key = key => {
    doc.dispatch('keydown', { key, target: doc.activeElement, preventDefault() {}, stopImmediatePropagation() {} });
    flush();
  };
  key('ArrowDown');
  win.WsOverview.onStubFilled(topic);
  assert.deepEqual(navigations, [landing]);
  key('ArrowUp');
  assert.deepEqual(navigations, [landing, landing]);
});

for (const action of ['click', 'Enter', 'agent']) test('Overview ' + action + ' selects the topic after preview return and releases the lease', () => {
  const agents = { enter() {}, onLayoutMode() {}, refreshRows() {}, exit() {} };
  const { win, board, topic, doc, navigations } = openPreview({}, agents);
  const selections = [];
  win.WsBoardAnchor.select = (node, opts) => selections.push([
    node === topic, node.parentNode === board, node.hasAttribute('data-overview-live'), opts.alignBottom, opts.force,
  ]);
  const event = { target: doc.activeElement, key: action, preventDefault() {}, stopImmediatePropagation() {} };
  if (action === 'agent') agents.jumpToTopic('alpha');
  else doc.dispatch(action === 'Enter' ? 'keydown' : 'click', event);
  assert.deepEqual(navigations, [['alpha', 'overview-preview-stage', true, true, 'instant']]);
  assert.deepEqual(selections, [[true, true, true, true, true]]);
  assert.equal(topic.hasAttribute('data-overview-live'), false);
  assert.equal(doc.activeElement, topic);
});

test('Overview exit restores the live preview and releases callbacks through independent failures', () => {
  const errors = [], events = [];
  function fail() { throw Error('SECRET entry body'); }
  const { ctx, win, body, board, bgal, toolbar, topic, doc } = openPreview({
    place(on) { events.push(on); if (!on) fail(); },
    changed() { if (events.at(-1) === false) fail(); },
  }, { enter() {}, onLayoutMode() {}, refreshRows() {}, exit: fail });
  ctx.console = { error: (...args) => errors.push(args) };
  const overview = win.WsOverview;
  assert.equal(overview.previewNode(), topic);
  const docked = bgal.querySelectorAll('.gal-viewport, .gal-rail');
  assert.equal(docked.length, 2);
  assert.ok(docked.every(el => el.inert));
  win.removeEventListener = fail;
  win.WsCards.syncHoldAll = fail;
  win.WsCards.relayout = fail;
  doc.activeElement = topic;
  topic.blur = fail;
  body.querySelector('.d-ov-scroll').removeEventListener = fail;
  body.querySelector('.d-ov-layer').remove = fail;
  body.querySelector('.overview-preview').remove = fail;
  ctx.sessionStorage.removeItem = fail;
  overview.onRelease(fail);
  overview.onRelease(() => events.push('release'));
  overview.exit(null, () => events.push('done'));
  assert.deepEqual(events, [true, false, 'release', 'done']);
  assert.equal(overview.active(), false);
  assert.equal(overview.holding(), false);
  assert.equal(overview.previewNode(), null);
  assert.equal(doc.documentElement.hasAttribute('data-overview'), false);
  assert.equal(doc.documentElement.hasAttribute('data-overview-preview'), false);
  assert.equal(toolbar.querySelector('.board-overview').getAttribute('aria-pressed'), 'false');
  assert.equal(body.querySelector('.d-ov-layer, .overview-preview, .overview-placeholder'), null);
  assert.equal(topic.parentNode, board);
  assert.equal(topic.hasAttribute('data-overview-live'), false);
  assert.ok(docked.every(el => !el.inert && !el.hasAttribute('aria-hidden')));
  doc.dispatch('click', { target: body, preventDefault: fail, stopImmediatePropagation: fail });
  assert.deepEqual(errors.map(args => args[1]), ['agents exit', 'unbind preview', 'preview holds',
    'preview blur', 'preview host', 'preview layout', 'overlay scroll', 'overlay layer',
    'place', 'save', 'changed', 'changed holds', 'release callback']);
  assert.ok(errors.every(args => args[0] === 'Board navigation failed'));
  assert.doesNotMatch(JSON.stringify(errors), /SECRET/);
});

// WsOverview.after exits synchronously. Observe the waiting slot inside notifyDone,
// then verify the real staging continuation has already freed it at dispatch.
for (const phase of ['agents exit', 'unbind preview', 'preview holds', 'preview blur', 'preview host',
  'overlay layer', 'place', 'save', 'changed', 'release callback', 'shell retry']) {
  test('Overview releases navigation and the live topic after isolated ' + phase + ' failure', () => {
    const errors = [], events = [];
    const fail = () => { throw Error('SECRET topic body'); };
    let leaving = false;
    const { ctx, win, body, board, topic, bgal, doc } = openPreview({
      place(on) { leaving = !on; if (!on && phase === 'place') fail(); },
      changed() { if (leaving && phase === 'changed') fail(); },
    }, { enter() {}, onLayoutMode() {}, refreshRows() {}, exit() { if (phase === 'agents exit') fail(); } });
    const overview = win.WsOverview;
    const docked = bgal.querySelectorAll('.gal-viewport, .gal-rail');
    assert.ok(overview.previewNode() === topic && topic.parentNode !== board);
    assert.ok(docked.length === 2 && docked.every(el => el.inert));
    Object.assign(ctx, {
      doc, framed: false, onSessionReset() {}, boardAfterApply: [], boardRendered: null, boardPending: {}, boardReleaseFrame: null, deferred: null,
      q: (selector, box) => box.querySelectorAll(selector), boardDragHeld: null,
      boardQ: selector => board.querySelectorAll(selector), boardBoxes: () => [board],
      anchorUserScroll: 0, anchorCards: () => board.querySelectorAll('section.topic[data-topic]'),
      topicKey: n => n.getAttribute('data-topic'),
      anchorSelect(n) { events.push(['land', n === topic, ctx.boardAfterApply.overviewNav == null]); },
      console: { error: (...args) => errors.push(args) },
    });
    const reporter = readAssetSource('wsdashboard', 'dashboard-board.js')
      .match(/^  function boardApplyError\([\s\S]*?^  \}/m)[0];
    vm.runInContext(reporter + '\n' + readAssetSource('wsdashboard', 'dashboard-board-staging.js'), ctx);
    if (phase === 'unbind preview') win.removeEventListener = fail;
    if (phase === 'preview holds') win.WsCards.syncHoldAll = () => { delete win.WsCards.syncHoldAll; fail(); };
    if (phase === 'preview blur') { doc.activeElement = topic; topic.blur = fail; }
    if (phase === 'preview host') body.querySelector('.overview-preview').remove = fail;
    if (phase === 'overlay layer') body.querySelector('.d-ov-layer').remove = fail;
    if (phase === 'save') ctx.sessionStorage.removeItem = fail;
    if (phase === 'release callback') overview.onRelease(fail);
    const shell = phase === 'shell retry';
    overview.onRelease(() => events.push(['release', !!ctx.boardAfterApply[shell ? 0 : 'overviewNav']]));
    if (shell) {
      assert.equal(ctx.boardApplyPending(() => {
        events.push(['shell', ctx.boardAfterApply.length]);
        fail();
      }, { lifecycle: true }), false);
    }
    win.wbPill.home();
    assert.deepEqual(events, [['release', true], ...(shell ? [['shell', 0]] : []), ['land', true, true]]);
    assert.equal(leaving, true);
    assert.equal(overview.active(), false);
    assert.equal(overview.holding(), false);
    assert.equal(overview.previewNode(), null);
    assert.equal(ctx.boardAfterApply.length, 0);
    assert.ok(ctx.boardAfterApply.overviewNav == null);
    assert.equal(doc.documentElement.hasAttribute('data-overview'), false);
    assert.equal(doc.documentElement.hasAttribute('data-overview-preview'), false);
    assert.equal(body.querySelector('.d-ov-layer, .overview-preview, .overview-placeholder'), null);
    assert.ok(topic.parentNode === board && !topic.hasAttribute('data-overview-live'));
    assert.ok(docked.every(el => !el.inert && !el.hasAttribute('aria-hidden')));
    doc.dispatch('click', { target: body, preventDefault: fail, stopImmediatePropagation: fail });
    assert.deepEqual(errors.map(args => args.slice(0, 2)), [['Board navigation failed', phase]]);
    assert.doesNotMatch(JSON.stringify(errors), /SECRET/);
  });
}

test('a cancelled landing releases its preview lease and runs done despite a failed hold sync', () => {
  const { ctx, win, body, board, topic } = openPreview();
  const errors = [], events = [];
  ctx.console = { error: (...args) => errors.push(args) };
  let cancel;
  win.wbPill = { beforeNavigate(retry, intent) {
    assert.equal(intent.reconcileOrder, true);
    cancel = intent.cancel;
    return false;
  } };
  win.WsCards.syncHoldAll = () => { throw Error('SECRET'); };
  win.WsOverview.exit(body.querySelector('.d-ov-card'), () => events.push('done'));
  assert.equal(topic.parentNode, board);
  assert.equal(topic.hasAttribute('data-overview-live'), true);
  assert.deepEqual(events, []);
  cancel();
  assert.equal(topic.hasAttribute('data-overview-live'), false);
  assert.deepEqual(events, ['done']);
  assert.deepEqual(errors.map(args => args[1]), ['changed holds', 'landing holds']);
  assert.doesNotMatch(JSON.stringify(errors), /SECRET/);
});

test('outside click only dismisses Overview and leaves subsequent clicks alone', () => {
  const { win, body, doc, topic, board } = openPreview();
  let prevented = 0, stopped = 0, navigated = 0;
  win.wbPill = { beforeNavigate() { navigated++; return true; } };
  const click = { target: body, preventDefault() { prevented++; }, stopImmediatePropagation() { stopped++; } };
  doc.dispatch('click', click);
  doc.dispatch('click', click);
  assert.deepEqual([prevented, stopped, navigated], [1, 1, 0]);
  assert.equal(win.WsOverview.active(), false);
  assert.equal(topic.parentNode, board);
});

test('translucent overlay renders summary cards and Quick Look locks inert placeholder height from BoardViewport cache', () => {
  const { win, body, board, bgal, topic, doc, flush, stats, sourceAgo, released } = openPreview();
  assert.equal(stats.rafs, 0, 'Overview entry queues 0 rAF');

  const layer = body.querySelector('.d-ov-layer');
  assert.ok(layer, 'standalone translucent overlay mounted on body');
  const ovCards = layer.querySelectorAll('.d-ov-card');
  assert.equal(ovCards.length, 2, 'overlay renders lightweight summary cards for topic and bcard');
  assert.equal(ovCards[0].getAttribute('data-ov-topic'), 'alpha');
  const topicAgo = ovCards[0].querySelector('.d-ov-ago');
  const topicHead = ovCards[0].querySelector('.d-ov-head');
  assert.equal(topicHead.children[1].className, 'd-ov-title');
  assert.equal(topicHead.children[2], topicAgo);
  assert.equal(topicHead.children[3].className, 'd-ov-badges');
  assert.equal(topicAgo.tagName, 'TIME');
  assert.equal(topicAgo.getAttribute('data-at'), '1700000000000');
  assert.equal(topicAgo.getAttribute('datetime'), '2023-11-14T22:13:20Z');
  assert.equal(topicAgo.getAttribute('title'), 'November 14, 2023 at 22:13');
  assert.equal(topicAgo.textContent, '5m');
  assert.equal(topicAgo.hidden, false);
  const cardAgo = ovCards[1].querySelector('.d-ov-ago');
  assert.equal(cardAgo.hidden, true, 'bcard overview timestamps stay hidden');
  assert.equal(cardAgo.hasAttribute('data-at'), false, 'bcard overview timestamps have no stale data-at');
  let agoAttrWrites = 0;
  let agoTextWrites = 0;
  const originalAgoSetAttribute = topicAgo.setAttribute.bind(topicAgo);
  const originalAgoTextDescriptor = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(topicAgo), 'textContent');
  topicAgo.setAttribute = (...args) => { agoAttrWrites++; return originalAgoSetAttribute(...args); };
  Object.defineProperty(topicAgo, 'textContent', {
    configurable: true,
    get: originalAgoTextDescriptor.get.bind(topicAgo),
    set: value => { agoTextWrites++; return originalAgoTextDescriptor.set.call(topicAgo, value); },
  });
  win.WsOverview.refresh();
  flush();
  assert.equal(agoAttrWrites, 0, 'unchanged timestamp attributes are not rewritten');
  assert.equal(agoTextWrites, 0, 'unchanged timestamp text is not rewritten');
  sourceAgo.setAttribute('data-at', '1700000300000');
  sourceAgo.setAttribute('datetime', '2023-11-14T22:18:20Z');
  sourceAgo.setAttribute('title', 'November 14, 2023 at 22:18');
  sourceAgo.textContent = '6m';
  win.WsOverview.refresh();
  flush();
  assert.equal(topicAgo.getAttribute('data-at'), '1700000300000');
  assert.equal(topicAgo.getAttribute('datetime'), '2023-11-14T22:18:20Z');
  assert.equal(topicAgo.getAttribute('title'), 'November 14, 2023 at 22:18');
  assert.equal(topicAgo.textContent, '6m');
  sourceAgo.parentNode.removeChild(sourceAgo);
  win.WsOverview.refresh();
  flush();
  assert.equal(topicAgo.hidden, true, 'unstamped topics hide the overview timestamp');
  assert.equal(topicAgo.hasAttribute('data-at'), false, 'unstamped topics clear stale timestamp attributes');
  const icon = ovCards[0].querySelector('svg');
  assert.equal(icon.namespaceURI, 'http://www.w3.org/2000/svg');
  assert.equal(icon.getAttribute('aria-hidden'), 'true');
  const mapping = {
    implementing: 'st-impl', researching: 'st-research', discussing: 'st-discuss',
    waiting: 'st-wait', 'awaiting-confirmation': 'st-confirm', closed: 'check',
    unknown: 'st-wait', '': 'st-wait',
  };
  for (const [state, glyph] of Object.entries(mapping)) {
    topic.setAttribute('data-state', state);
    win.WsOverview.refresh();
    flush();
    assert.equal(ovCards[0].querySelector('use').getAttribute('href'), '#i-' + glyph, state);
  }
  topic.removeAttribute('data-state');
  topic.classList.add('closed');
  win.WsOverview.refresh();
  flush();
  assert.equal(ovCards[0].querySelector('use').getAttribute('href'), '#i-check');
  topic.classList.remove('closed');
  topic.setAttribute('data-state', 'discussing');
  win.WsOverview.refresh();
  flush();
  assert.equal(ovCards[1].querySelector('use').getAttribute('href'), '#i-board');

  assert.equal(ovCards[0].getAttribute('role'), 'button');
  assert.equal(ovCards[0].getAttribute('aria-label'), 'Alpha Topic');
  assert.equal(ovCards[0].querySelector('.d-ov-title').textContent, 'Alpha Topic');
  assert.equal(ovCards[0].querySelector('.d-ov-recap').textContent, 'Formatted recap text');
  assert.equal(ovCards[0].classList.contains('d-ov-here'), true);
  assert.equal(ovCards[0].classList.contains('d-ov-previewing'), true);
  assert.equal(doc.activeElement, ovCards[0], 'keyboard focus lands on the overlay summary card');

  const topicPh = board.querySelector('.overview-placeholder');
  assert.ok(topicPh, 'topic placeholder inserted into board');
  assert.equal(topicPh.tagName, 'SECTION', 'topic placeholder uses <section>');
  assert.equal(topicPh.inert, true, 'placeholder itself is inert');
  assert.equal(topicPh.getAttribute('aria-hidden'), 'true', 'placeholder is aria-hidden');
  assert.equal(topicPh.style.height, '420px', 'placeholder locks exact cached BoardViewport height');
  assert.equal(topicPh.getAttribute('data-overview-target-topic'), 'alpha');
  assert.equal(topicPh.hasAttribute('data-topic'), false, 'placeholder must not carry data-topic');
  assert.equal(topicPh.classList.contains('overview-previewing'), true);
  assert.equal(topicPh.classList.contains('topic'), true);
  assert.equal(topicPh.classList.contains('quiet'), true);
  assert.equal(topicPh.getAttribute('data-state'), 'discussing');
  assert.equal(topicPh.getAttribute('data-size'), 'open');
  assert.equal(topicPh.hasAttribute('data-board-held'), false);
  assert.equal(released.length, 1);
  assert.equal(released[0].n, topic);
  assert.equal(released[0].opts.keepCoords, true);

  const clonedHead = topicPh.querySelector(':scope > .tophead');
  assert.ok(clonedHead, 'topic placeholder clones :scope > .tophead');
  assert.equal(clonedHead.inert, true, 'cloned .tophead must be inert');
  assert.equal(clonedHead.getAttribute('aria-hidden'), 'true', 'cloned .tophead must be aria-hidden');
  assert.equal(topicPh.querySelector('.tbody'), null, 'topic body must not be cloned into placeholder');
  assert.deepEqual(collectIds(topicPh), [], 'topic placeholder subtree must contain 0 id attributes');

  const stageTopic = bgal.querySelector('.overview-preview-stage > section.topic[data-topic="alpha"]');
  assert.ok(stageTopic, 'live topic moved into .overview-preview-stage');
  assert.equal(stageTopic.hasAttribute('data-overview-live'), true);
  assert.ok(collectIds(stageTopic).includes('th-alpha'), 'live topic keeps its original ids');

  // ArrowDown switches roving focus and Quick Look preview to .bcard[data-card="term-1"].
  doc.dispatch('keydown', {
    key: 'ArrowDown',
    target: ovCards[0],
    preventDefault: () => {},
    stopImmediatePropagation: () => {},
  });
  flush();

  assert.equal(doc.activeElement, ovCards[1], 'ArrowDown moves roving focus to second overlay card');
  assert.equal(ovCards[1].classList.contains('d-ov-previewing'), true);
  const cardPh = board.querySelector('.overview-placeholder');
  assert.ok(cardPh, 'bcard placeholder inserted into board');
  assert.equal(cardPh.inert, true);
  assert.equal(cardPh.getAttribute('aria-hidden'), 'true');
  assert.equal(cardPh.style.height, '180px', 'bcard placeholder locks cached BoardViewport height');
  assert.equal(cardPh.getAttribute('data-overview-target-card'), 'term-1');
  assert.equal(cardPh.hasAttribute('data-card'), false, 'placeholder must not carry data-card');
  assert.equal(cardPh.classList.contains('overview-previewing'), true);
  assert.equal(cardPh.classList.contains('bcard'), true);
  assert.equal(cardPh.getAttribute('data-kind'), 'terminal');
  assert.equal(cardPh.getAttribute('data-file-state'), 'preview');
  assert.equal(cardPh.hasAttribute('data-exited'), true);
  assert.equal(cardPh.getAttribute('data-size'), 'open');
  assert.equal(cardPh.querySelector('.bc-body'), null, 'bcard body must not be cloned into placeholder');
  assert.deepEqual(collectIds(cardPh), [], 'bcard placeholder subtree must contain 0 id attributes');

  assert.ok(bgal.querySelector('.overview-preview-stage > .bcard[data-card="term-1"]'));
  assert.ok(board.querySelector('section.topic[data-topic="alpha"]'));
  assert.equal(topic.hasAttribute('data-overview-live'), false);
});

test('dashboard-overview.css and dashboard-board.css obey stacking, zero-folding, and zero-:has() contracts', () => {
  assert.match(overviewCSS, /\.d-ov-dot > \.i\s*\{[^}]*width: 15px;[^}]*height: 15px;[^}]*flex-shrink: 0/);
  assert.doesNotMatch(overviewCSS, /\.d-ov-dot[^}]*background:/, 'state indicator is an SVG glyph');
  assert.match(shellCSS, /--z-overview:\s*50;/, 'shell token defines --z-overview: 50 between panels (40) and popovers (60)');
  assert.match(overviewCSS, /\.d-ov-layer\s*\{[^}]*z-index:\s*var\(--z-overview,\s*50\)/, 'overlay layer stacks at --z-overview');
  assert.match(boardCSS, /\.board-state-pop\.tpop\s*\{[^}]*z-index:\s*var\(--z-popovers,\s*60\)/, 'board state popover stacks above overview at --z-popovers');

  // Obsolete :root[data-overview] #bcol folding and flow-mode overrides are retired from dashboard-board.css.
  assert.doesNotMatch(boardCSS, /:root\[data-overview\]\s+\.r-board\s+section\.topic/, 'no in-board Overview folding rules in dashboard-board.css');
  assert.doesNotMatch(boardCSS, /:root\[data-overview\]\s+\.dgrid/, 'no in-board Overview free-canvas reset in dashboard-board.css');

  // Dedicated overview stylesheet uses 0 :has(), clean inset ring, and dims closed non-quiet titles only on overlay cards.
  assert.doesNotMatch(overviewCSS, /:has\(/, 'dashboard-overview.css must not use :has() selectors');
  assert.match(overviewCSS, /\.d-ov-head\s*>\s*\.d-ov-ago\s*\{[^}]*flex:\s*none;[^}]*min-inline-size:\s*0;[^}]*font-size:\s*11\.5px;[^}]*color:\s*var\(--wb-muted-fg\);[^}]*white-space:\s*nowrap;[^}]*font-variant-numeric:\s*tabular-nums;/, 'Overview timestamps use the compact tbar timestamp layout');
  assert.match(overviewCSS, /\.d-ov-title\s*\{[^}]*min-width:\s*0;[^}]*overflow:\s*hidden;[^}]*text-overflow:\s*ellipsis;[^}]*white-space:\s*nowrap;/, 'long Overview titles truncate beside fixed timestamp/badge content');
  assert.match(overviewCSS, /\.d-ov-badges\s*\{[^}]*flex:\s*none;[^}]*max-width:\s*65%;[^}]*overflow:\s*hidden;/, 'Overview badges remain bounded beside long titles');
  assert.match(overviewCSS, /\.d-ov-card\.d-ov-closed:not\(\.d-ov-quiet\)\s+\.d-ov-title\s*\{\s*opacity:\s*0?\.7;\s*\}/);
  assert.doesNotMatch(overviewCSS, /\.overview-preview-stage[^}]*\.tname\s*\{[^}]*opacity\s*:/);
  assert.match(overviewCSS, /\.r-board\s+\.overview-placeholder\s*\{[^}]*box-shadow:\s*inset 0 0 0 1\.5px var\(--wb-primary\)/);
  assert.match(overviewCSS, /\.d-ov-closed-sep\s*\{[^}]*height:\s*1px;[^}]*background:\s*var\(--wb-line\);/, 'closed boundary separator uses the canonical --wb-line hairline');
  assert.doesNotMatch(overviewCSS, /\.overview-placeholder[^{}]*\{[^}]*dashed/, 'placeholder must not use dashed border');
});

test('folded topic placeholder keeps <section> selector match and overlay card retains accessible name', () => {
  const { El, body, doc } = makeMiniDom();
  const grid = new El('main', { class: 'dgrid live' });
  const bcol = new El('div', { id: 'bcol', _rect: { top: 0, bottom: 900, left: 20, right: 540, width: 520, height: 900 } });
  const board = new El('div', { id: 'r-board', class: 'r-board' });
  const toolbar = new El('div', { class: 'board-toolbar', _rect: { top: -80, bottom: -40, height: 40 } }, [
    new El('button', { class: 'board-overview', _rect: { top: -80, bottom: -40, height: 40 } }),
  ]);
  const bgal = new El('div', { id: 'bgal', class: 'bgal' }, [
    new El('div', { class: 'gal-viewport' }),
    new El('div', { class: 'gal-rail' }),
  ]);
  bgal.hidden = true;

  const foldedTopic = new El('section', {
    class: 'topic',
    id: 'topic-folded',
    'data-topic': 'folded-spec',
    'data-state': 'discussing',
    'data-size': 'fold',
    _rect: { top: 20, bottom: 60, height: 40 },
  }, [
    new El('div', { class: 'tophead', id: 'th-folded' }, [
      new El('div', { class: 'tbar', id: 'tb-folded' }, [
        new El('span', { class: 'tname', _text: 'Folded Spec Topic' }),
        new El('button', { class: 'topic-state wb-topic-fold', 'aria-expanded': 'true', 'aria-label': 'Fold', _text: 'Fold' }),
      ]),
      new El('div', { class: 'tsub' }, [
        new El('div', { class: 'trecap' }, [
          new El('div', { class: 'rtext', _text: 'Recap hidden when folded' }),
        ]),
      ]),
    ]),
    new El('div', { class: 'tbody', _text: 'Body' }),
  ]);

  board.appendChild(toolbar);
  board.appendChild(foldedTopic);
  bcol.appendChild(board);
  grid.appendChild(bcol);
  body.appendChild(grid);
  body.appendChild(bgal);

  const storage = {};
  const microtasks = [];
  const win = {
    innerWidth: 1600,
    innerHeight: 900,
    matchMedia: () => ({ matches: true }),
    WsCards: { isFourCol: () => true, relayout: () => {} },
    wbHistory: { navigate() {} },
    wsT: k => k,
    addEventListener: () => {},
    removeEventListener: () => {},
  };
  const ctx = vm.createContext({
    document: doc,
    window: win,
    sessionStorage: {
      getItem: k => (k in storage ? storage[k] : null),
      setItem: (k, v) => { storage[k] = String(v); },
      removeItem: k => { delete storage[k]; },
    },
    getComputedStyle: () => ({ overflowY: 'visible', marginBottom: '6px', scrollPaddingTop: '0', getPropertyValue: () => '' }),
    requestAnimationFrame: () => 1,
    performance: { now: () => 0 },
    innerHeight: 900,
    innerWidth: 1600,
    setTimeout: () => 1,
    clearTimeout: () => {},
    queueMicrotask: fn => microtasks.push(fn),
    wsT: k => k,
    Event: function Event(type) { this.type = type; },
  });
  vm.runInContext(overviewSrc, ctx);
  const flush = installScheduler(ctx, win, microtasks);
  win.WsOverview.mount({ board, toolbar, rid: 'folded-rid', place: () => {}, keep: () => {} });
  win.WsOverview.toggle();
  flush();

  const ovCard = body.querySelector('.d-ov-card[data-ov-topic="folded-spec"]');
  assert.ok(ovCard, 'overlay summary card rendered for folded topic');
  assert.equal(ovCard.getAttribute('role'), 'button');
  assert.equal(ovCard.getAttribute('aria-label'), 'Folded Spec Topic');
  assert.equal(doc.activeElement, ovCard, 'keyboard focus lands on the overlay summary card');

  const ph = board.querySelector('.overview-placeholder');
  assert.ok(ph, 'folded topic placeholder inserted');
  assert.equal(ph.tagName, 'SECTION', 'folded placeholder must be <section> to match dashboard-board.css folded rules');
  assert.equal(ph.classList.contains('topic'), true);
  assert.equal(ph.getAttribute('data-size'), 'fold');
  assert.equal(ph.hasAttribute('data-max'), false);
  assert.equal(ph.hasAttribute('data-overview-live'), false);
  assert.equal(ph.inert, true);
  assert.equal(ph.getAttribute('aria-hidden'), 'true');
  assert.match(
    boardCSS,
    /section\.topic\[data-size="fold"\]:not\(\[data-max\]\):not\(\[data-overview-live\]\) > \.tophead > :not\(\.tbar\),[\s\S]*?\{ display: none !important; \}/,
    'folded CSS rule hides cloned .tsub/.trecap on <section class="topic" data-size="fold">'
  );
  assert.match(
    boardCSS,
    /section\.topic\[data-size="fold"\]:not\(\[data-max\]\):not\(\[data-overview-live\]\) > \.tophead > \.tbar \{ padding-right: 12px; \}/,
    'folded CSS rule preserves folded header padding on <section class="topic" data-size="fold">'
  );
});


test('Overview opening chooses the board centerline topic using cached virtual geometry', () => {
  const fn = overviewSrc.match(/  function currentBoardKey\(\) \{[\s\S]*?\n  \}/)[0];
  const nodes = [0, 1, 2, 3].map(i => ({ id: i, getBoundingClientRect() { assert.fail('free canvas must use cached geometry'); } }));
  const scroll = { scrollTop: 250 };
  const ctx = vm.createContext({
    window: { WsBoardAnchor: { free: () => true, windowInfo: () => ({ list: nodes, posOf: n => n.id * 300, heightOf: () => 300 }) } },
    o: { board: {} }, scroller: () => scroll, view: () => ({ top: 80, bottom: 680 }), keyOf: n => n?.id,
  });
  vm.runInContext(fn, ctx);
  assert.equal(ctx.currentBoardKey(), 1, 'centerline is in topic 1 while top edge is in topic 0');
  scroll.scrollTop = 300;
  assert.equal(ctx.currentBoardKey(), 2, 'a centerline on a boundary belongs to the following topic');
  scroll.scrollTop = 2000;
  assert.equal(ctx.currentBoardKey(), 3, 'short content below the last topic clamps to the last topic');
});

test('Overview centers its own scroll viewport with natural edge clamping', () => {
  const fn = overviewSrc.match(/  function revealOverlayCard\(card, center\) \{[\s\S]*?\n  \}/)[0];
  let top = 0, cardY = 1000;
  const scroll = { get scrollTop() { return top; }, set scrollTop(v) { top = Math.max(0, Math.min(1600, v)); }, getBoundingClientRect: () => ({ top: 80, bottom: 480 }) };
  const card = { getBoundingClientRect: () => ({ top: 80 + cardY - top, bottom: 180 + cardY - top }) };
  const ctx = vm.createContext({ overlay: { scroll } });
  vm.runInContext(fn, ctx);
  ctx.revealOverlayCard(card, true);
  assert.equal(top, 850);
  cardY = 0;
  ctx.revealOverlayCard(card, true);
  assert.equal(top, 0);
  cardY = 1950;
  ctx.revealOverlayCard(card, true);
  assert.equal(top, 1600);
});

test('Overview closed-separator decision keeps the boundary at the trailing closed block only', () => {
  const fn = overviewSrc.match(/  function closedSepAt\(cards\) \{[\s\S]*?\n  \}/)[0];
  const ctx = vm.createContext({});
  vm.runInContext(fn, ctx);
  const row = closed => ({ classList: { contains: c => c === 'd-ov-closed' ? closed : false } });
  const open = row(false), closed = row(true);
  assert.equal(ctx.closedSepAt([open, open, closed, closed]), 2, 'mixed list separates right before the trailing closed block');
  assert.equal(ctx.closedSepAt([open, open]), -1, 'all-open list has no separator');
  assert.equal(ctx.closedSepAt([closed, closed]), -1, 'all-closed list has no separator');
  assert.equal(ctx.closedSepAt([]), -1, 'empty list has no separator');
  // Active filters drop rows before this decision, so a view hiding one side
  // reduces to the all-open or all-closed shapes and never separates.
  assert.equal(ctx.closedSepAt([closed, closed]), -1, 'closed-only filtered view has no separator');
  assert.equal(ctx.closedSepAt([open, open]), -1, 'open-only filtered view has no separator');
  // A rare closed-with-open-asks topic sorted into shown above an active row
  // must never lift the separator above that active row.
  assert.equal(ctx.closedSepAt([closed, open, closed, closed]), 2, 'interleaved closed row above an active row never raises the separator');
});

test('Overview list reconciles one boundary separator before the trailing closed topics', () => {
  const { El, body, doc } = makeMiniDom();
  const grid = new El('main', { class: 'dgrid live' });
  const bcol = new El('div', { id: 'bcol', _rect: { top: 0, bottom: 900, left: 20, right: 540, width: 520, height: 900 } });
  const board = new El('div', { id: 'r-board', class: 'r-board' });
  const toolbar = new El('div', { class: 'board-toolbar', _rect: { top: -80, bottom: -40, height: 40 } }, [
    new El('button', { class: 'board-overview', _rect: { top: -80, bottom: -40, height: 40 } }),
  ]);
  const bgal = new El('div', { id: 'bgal', class: 'bgal' }, [
    new El('div', { class: 'gal-viewport' }),
    new El('div', { class: 'gal-rail' }),
  ]);
  bgal.hidden = true;

  function topicEl(id, title, closed) {
    return new El('section', {
      class: 'topic' + (closed ? ' closed' : ''),
      id: 'topic-' + id,
      'data-topic': id,
      'data-state': closed ? 'closed' : 'discussing',
      'data-size': 'open',
      _rect: { top: 20, bottom: 512, height: 492 },
    }, [
      new El('div', { class: 'tophead' }, [
        new El('div', { class: 'tbar' }, [
          new El('span', { class: 'tname', _text: title }),
        ]),
      ]),
      new El('div', { class: 'tbody', _text: 'Body' }),
    ]);
  }
  const alpha = topicEl('alpha', 'Alpha', false);
  const beta = topicEl('beta', 'Beta', true);
  const gamma = topicEl('gamma', 'Gamma', true);
  board.appendChild(toolbar);
  board.appendChild(alpha);
  board.appendChild(beta);
  board.appendChild(gamma);
  bcol.appendChild(board);
  grid.appendChild(bcol);
  body.appendChild(grid);
  body.appendChild(bgal);

  const heights = new Map([[alpha, 420], [beta, 420], [gamma, 420]]);
  const microtasks = [];
  const win = {
    innerWidth: 1600,
    innerHeight: 900,
    matchMedia: () => ({ matches: true }),
    WsCards: { isFourCol: () => true, relayout: () => {} },
    wbHistory: { navigate() {} },
    WsBoardAnchor: {
      free: () => false,
      windowInfo: () => ({ indexOf: n => (heights.has(n) ? 0 : -1), heightOf: n => heights.get(n) }),
      releaseNode: () => {},
      settle: () => {},
    },
    wsT: k => k,
    addEventListener: () => {},
    removeEventListener: () => {},
  };
  const storage = {};
  const ctx = vm.createContext({
    document: doc,
    window: win,
    sessionStorage: {
      getItem: k => (k in storage ? storage[k] : null),
      setItem: (k, v) => { storage[k] = String(v); },
      removeItem: k => { delete storage[k]; },
    },
    getComputedStyle: () => ({ overflowY: 'visible', marginBottom: '6px', scrollPaddingTop: '0', getPropertyValue: () => '' }),
    requestAnimationFrame: () => 1,
    performance: { now: () => 0 },
    innerHeight: 900,
    innerWidth: 1600,
    setTimeout: () => 1,
    clearTimeout: () => {},
    queueMicrotask: fn => microtasks.push(fn),
    wsT: k => k,
    Event: function Event(type) { this.type = type; },
  });
  vm.runInContext(overviewSrc, ctx);
  const flush = installScheduler(ctx, win, microtasks);
  win.WsOverview.mount({ board, toolbar, rid: 'sep-rid', place: () => {}, keep: () => {} });
  win.WsOverview.toggle();
  flush();

  const list = body.querySelector('.d-ov-list');
  const seps = () => list.querySelectorAll('.d-ov-closed-sep');
  assert.equal(seps().length, 1, 'mixed open/closed board renders exactly one boundary separator');
  const sep = seps()[0];
  assert.equal(sep.getAttribute('role'), 'separator');
  assert.equal(sep.getAttribute('aria-hidden'), 'true');
  assert.equal(list.children.indexOf(sep), 1, 'separator sits directly before the trailing closed block');
  assert.equal(list.children[2].querySelector('.d-ov-card').getAttribute('data-ov-topic'), 'beta', 'first trailing closed row follows the separator');

  win.WsOverview.refresh();
  flush();
  win.WsOverview.refresh();
  flush();
  assert.equal(seps().length, 1, 'repeated refreshes never duplicate the separator');
  assert.equal(list.children.indexOf(seps()[0]), 1, 'separator keeps its position across refreshes');

  // Active filters drop rows from boardItems entirely, hiding the closed side.
  beta.setAttribute('data-state-filtered', '');
  gamma.setAttribute('data-state-filtered', '');
  win.WsOverview.refresh();
  flush();
  assert.equal(seps().length, 0, 'filter hiding the closed side removes the separator');

  beta.removeAttribute('data-state-filtered');
  gamma.removeAttribute('data-state-filtered');
  win.WsOverview.refresh();
  flush();
  assert.equal(seps().length, 1, 'separator returns when the closed side returns');

  // Closing the last open topic leaves no active/non-closed row above.
  alpha.classList.add('closed');
  alpha.setAttribute('data-state', 'closed');
  win.WsOverview.refresh();
  flush();
  assert.equal(seps().length, 0, 'all-closed board has no boundary separator');
});

test('Overview preview restore clears stale data-wbcv on topic children and notifies onRestorePreview', () => {
  const restored = [];
  const { win, board, topic, doc } = openPreview({
    onRestorePreview(node) { restored.push(node); },
  });
  const topicBody = topic.querySelector('#body-alpha');
  topicBody.setAttribute('data-wbcv', '');
  assert.equal(topicBody.hasAttribute('data-wbcv'), true);

  // Returning the previewed topic to #r-board drops stale narrow-width
  // content-visibility marks before landing/settleBottom measures #bcol.
  doc.dispatch('keydown', { key: 'Escape', target: doc.activeElement, preventDefault() {}, stopImmediatePropagation() {} });
  assert.equal(topic.parentNode, board);
  assert.equal(topicBody.hasAttribute('data-wbcv'), false);
  assert.deepEqual(restored, [topic]);

  // Discarding a preview on session remount must not invoke onRestorePreview.
  const discarded = [];
  const second = openPreview({
    onRestorePreview(node) { discarded.push(node); },
  });
  const secondBody = second.topic.querySelector('#body-alpha');
  secondBody.setAttribute('data-wbcv', '');
  second.win.WsOverview.mount({
    board: second.board,
    toolbar: second.toolbar,
    rid: 'next-rid',
    place: () => {},
    keep: () => {},
    onRestorePreview(node) { discarded.push(node); },
  });
  assert.equal(secondBody.hasAttribute('data-wbcv'), true);
  assert.deepEqual(discarded, []);
});
