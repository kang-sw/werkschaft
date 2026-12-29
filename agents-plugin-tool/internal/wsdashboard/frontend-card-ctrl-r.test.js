// Offline behavioral coverage: execute shipped functions with isolated host/DOM fixtures.
const assert = require('node:assert/strict');
const test = require('node:test');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const assets = new Map();
function source(file) {
  if (!assets.has(file)) assets.set(file, readAssetSource('wsdashboard', file));
  return assets.get(file);
}
function functions(file, names) {
  return names.map(name => {
    const match = ('\n' + source(file)).match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
    assert.ok(match, 'missing shipped function ' + name);
    return match[0];
  }).join('');
}
function run(c, code) { return vm.runInContext(code, c); }
function element(tag = 'div', attrs = {}, parent = null) {
  const listeners = new Map();
  const el = {
    nodeType: 1, tagName: tag.toUpperCase(), style: {}, isConnected: true,
    parentElement: parent, parentNode: parent, children: [], hidden: false,
    getAttribute: k => Object.hasOwn(attrs, k) ? attrs[k] : null,
    hasAttribute: k => Object.hasOwn(attrs, k),
    setAttribute(k, v) { attrs[k] = String(v); },
    removeAttribute(k) { delete attrs[k]; },
    matches(selector) {
      return selector.split(',').some(s => {
        s = s.trim();
        const tag = s.match(/^[a-z]+/i);
        if (tag && tag[0].toUpperCase() !== this.tagName) return false;
        for (const m of s.matchAll(/#([\w-]+)/g)) if (attrs.id !== m[1]) return false;
        for (const m of s.matchAll(/\.([\w-]+)/g)) if (!this.classList.contains(m[1])) return false;
        for (const m of s.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)) {
          if (!this.hasAttribute(m[1]) || m[2] !== undefined && attrs[m[1]] !== m[2]) return false;
        }
        return true;
      });
    },
    closest(s) { for (let n = this; n; n = n.parentElement) if (n.matches(s)) return n; return null; },
    contains(n) { for (; n; n = n.parentElement) if (n === this) return true; return false; },
    appendChild(n) { n.parentElement = n.parentNode = this; this.children.push(n); return n; },
    querySelector() { return null; },
    addEventListener(type, fn, options) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push({ fn, options });
    },
    removeEventListener(type, fn, options) {
      listeners.set(type, (listeners.get(type) || []).filter(x => x.fn !== fn || x.options !== options));
    },
    dispatch(type, event = {}) { for (const x of listeners.get(type) || []) x.fn(event); },
    listeners
  };
  el.classList = { contains: c => (attrs.class || '').split(/\s+/).includes(c) };
  if (parent) parent.children.push(el);
  return el;
}
function cardWorld({ mac = false, desktop = true, layout = 'split' } = {}) {
  const root = element('html'), body = element('body', {}, root);
  const grid = element('div', { id: 'grid', 'data-layout': layout, 'data-tab': 'board' }, body);
  const bcol = element('div', { id: 'bcol' }, grid), convo = element('div', { id: 'convo' }, grid);
  const doc = element();
  Object.assign(doc, { body, documentElement: root, activeElement: body, getElementById: id => ({ grid, bcol, convo })[id] });
  const calls = [], units = new Map();
  const navigator = { platform: mac ? 'MacIntel' : 'Win32', userAgent: desktop ? 'Werkschaft/0.56' : 'Mozilla/5.0' };
  const window = { navigator };
  const c = vm.createContext({
    doc, window, board: bcol, navigator,
    opt: { isHidden: () => !!c.hidden, forceResyncBoard: () => { calls.push('board'); return true; } },
    globalMounts: {}, unitOf: el => units.get(el), finishCard: u => { calls.push(['finish', u]); return true; }
  });
  run(c, functions('dashboard-actions.js', ['desktopShell']));
  c.opt.desktopShell = c.desktopShell;
  const file = source('cards-mount.js');
  run(c, file.slice(file.indexOf('  var CARD_RELOAD_WHEEL_OPTS'), file.indexOf('  // Session content has a shorter lifetime')));
  window.WsCards = { reloadFocusedCard: c.reloadFocusedCard };
  window.WsPreview = { reload: u => { calls.push(['preview', u]); return true; } };
  window.WsWeb = { reload: u => { calls.push(['web', u]); return true; } };
  c.bindCardReload();
  function card(kind, global = false) {
    const el = element('article', { class: 'bcard', 'data-kind': kind, [global ? 'data-global-card' : 'data-card']: 'c' }, bcol);
    const u = { el, data: { path: 'draft.md' }, explorer: { refresh: () => { calls.push(['explorer', u]); } } };
    units.set(el, u);
    return u;
  }
  function key(target = doc.activeElement, overrides = {}) {
    const ev = { key: 'r', ctrlKey: !mac, metaKey: mac, target, defaultPrevented: false,
      preventDefault() { this.defaultPrevented = true; }, ...overrides };
    doc.dispatch('keydown', ev);
    return ev.defaultPrevented;
  }
  return { c, doc, root, body, grid, bcol, convo, calls, window, card, key,
    track: (el, type = 'pointerdown') => doc.dispatch(type, { target: el }) };
}

for (const kind of ['preview', 'web', 'explorer']) test('session ' + kind + ' reloads only its host, including iframe/header focus', () => {
  const w = cardWorld(), card = w.card(kind);
  const target = element(kind === 'explorer' ? 'header' : 'iframe', {}, card.el);
  w.doc.activeElement = target;
  assert.equal(w.key(), true);
  assert.deepEqual(w.calls, [[kind, card]]);
  w.calls.length = 0;
  assert.equal(w.window.WsCards.reloadFocusedCard(w.doc.activeElement), true, 'Electron relay shares dispatcher');
  assert.deepEqual(w.calls, [[kind, card]]);
});
for (const kind of ['preview', 'web', 'explorer']) test('global ' + kind + ' uses actual globalMounts handle shape', () => {
  const w = cardWorld(), card = w.card(kind, true);
  w.c.globalMounts.c = { card, handle: kind === 'explorer'
    ? { explorer: () => ({ refresh() { w.calls.push('global explorer'); } }) }
    : { reload() { w.calls.push('global ' + kind); } } };
  assert.equal(w.key(card.el), true);
  assert.deepEqual(w.calls, ['global ' + kind]);
  w.c.globalMounts.c.unavail = true;
  assert.equal(w.key(card.el), false);
});

for (const layout of ['split', 'tabs', 'unified']) test('non-focusable click/body fallback and stale iframe isolation: ' + layout, () => {
  const w = cardWorld({ layout });
  if (layout === 'unified') w.grid.setAttribute('data-cv-unified', '');
  const card = w.card('preview'), header = element('header', {}, card.el);
  w.track(header);
  assert.equal(w.doc.activeElement, w.body);
  assert.equal(w.key(), true);
  assert.deepEqual(w.calls, [['preview', card]]);
  w.calls.length = 0;
  const frame = element('iframe', { class: 'doc-frame', 'data-srcdoc': '<p>panel</p>' }, w.bcol);
  // Focusing a nested frame produces no pointerdown/focusin in the session document.
  w.doc.activeElement = frame;
  assert.equal(w.key(), true);
  assert.deepEqual(w.calls, ['board'], 'concrete board iframe must skip stale lastCardEl');
});
for (const invalid of ['disconnected', 'hidden', 'board', 'conversation', 'session']) test('last-card fallback clears/ignores ' + invalid, () => {
  const w = cardWorld(), card = w.card('preview');
  w.track(element('header', {}, card.el));
  if (invalid === 'disconnected') card.el.isConnected = false;
  if (invalid === 'hidden') card.el.style.display = 'none';
  if (invalid === 'board') w.track(w.bcol);
  if (invalid === 'conversation') w.track(w.convo, 'focusin');
  if (invalid === 'session') { w.c.hidden = true; w.doc.dispatch('ws-page-visibility'); w.c.hidden = false; }
  assert.equal(w.key(), invalid === 'board');
  assert.deepEqual(w.calls, invalid === 'board' ? ['board'] : []);
});

test('wheel/whitespace context, layout, hidden board and listener lifecycle', () => {
  const w = cardWorld();
  assert.equal(w.key(), false);
  w.track(w.bcol, 'wheel');
  assert.equal(w.key(), true);
  w.track(w.convo, 'wheel');
  assert.equal(w.key(), false);
  w.track(w.bcol);
  assert.equal(w.key(), true);
  for (const hide of ['display', 'gallery', 'session']) {
    if (hide === 'display') w.bcol.style.display = 'none';
    if (hide === 'gallery') w.root.setAttribute('data-gal-away', '');
    if (hide === 'session') w.c.hidden = true;
    assert.equal(w.key(), false);
    w.bcol.style.display = ''; w.root.removeAttribute('data-gal-away'); w.c.hidden = false;
    assert.equal(w.key(), false, 'hidden context cannot revive stale board intent');
    w.track(w.bcol);
  }
  w.grid.setAttribute('data-layout', 'tabs');
  w.grid.setAttribute('data-tab', 'conv');
  assert.equal(w.key(), false);
  w.grid.setAttribute('data-tab', 'board');
  assert.equal(w.key(), true);
  const wheel = w.doc.listeners.get('wheel')[0];
  assert.equal(wheel.options.capture, true); assert.equal(wheel.options.passive, true);
  w.c.bindCardReload();
  assert.equal(w.doc.listeners.get('keydown').length, 1);
  w.c.unbindCardReload();
  for (const list of w.doc.listeners.values()) assert.equal(list.length, 0);
});

for (const mac of [false, true]) test('platform modifier/repeat/composition and desktop gating: mac=' + mac, () => {
  const w = cardWorld({ mac }), card = w.card('preview');
  assert.equal(w.key(card.el), true);
  for (const flags of [{ ctrlKey: mac, metaKey: !mac }, { shiftKey: true }, { altKey: true },
    { repeat: true }, { isComposing: true }, { keyCode: 229 }, { key: 's' }, { defaultPrevented: true }]) {
    const before = w.calls.length;
    w.key(card.el, flags);
    assert.equal(w.calls.length, before);
  }
  const browser = cardWorld({ mac, desktop: false });
  assert.equal(browser.doc.listeners.size, 0, 'non-Electron browser binds no card reload listeners');
  const preview = browser.card('preview');
  browser.track(preview.el);
  assert.equal(browser.key(preview.el), false);
  browser.track(browser.bcol);
  assert.equal(browser.key(browser.bcol), false);
  assert.deepEqual(browser.calls, []);
});
test('terminal, unsupported card, editable and bang-history targets remain native', () => {
  for (const kind of ['terminal', 'panel', 'scratchpad']) {
    const w = cardWorld(), card = w.card(kind);
    assert.equal(w.key(card.el), false);
    assert.deepEqual(w.calls, []);
  }
  for (const attrs of [{ class: 'xterm' }, { class: 'tm-host' }, { contenteditable: '' }]) {
    const w = cardWorld(), card = w.card('preview');
    const host = element('div', attrs, card.el), child = element('span', {}, host);
    assert.equal(w.key(child), false);
    w.doc.activeElement = child;
    assert.equal(w.key(card.el), false, 'active terminal/editable also protects retargeted key events');
    assert.deepEqual(w.calls, []);
  }
  for (const tag of ['input', 'textarea', 'select']) {
    const w = cardWorld(), card = w.card('preview');
    const input = element(tag, {}, card.el); input.value = '!git';
    assert.equal(w.key(input), false);
    assert.deepEqual(w.calls, []);
  }
});

test('shell relay follows focused same-origin owner rather than active session', () => {
  const w = cardWorld(), preview = w.card('preview');
  w.doc.activeElement = element('iframe', { sandbox: 'allow-scripts' }, preview.el);
  const shellDoc = { activeElement: null }, calls = [];
  const c = vm.createContext({ doc: shellDoc, shell: true, shHidden: false,
    shOn: { el: { contentWindow: { WsCards: { reloadFocusedCard() { throw Error('wrong active session'); } } } } },
    window: {}, location: { origin: 'http://dashboard' } });
  run(c, functions('dashboard-shell-bridge.js', ['cardReloadShortcut']));
  for (const cls of ['sframe', 'ws-cm-frame', 'ws-mini-chat-frame']) {
    const owner = element('iframe', { class: cls });
    owner.contentDocument = w.doc;
    owner.contentWindow = { location: { origin: 'http://dashboard' }, WsCards: w.window.WsCards };
    shellDoc.activeElement = owner;
    c.cardReloadShortcut();
    assert.deepEqual(w.calls.pop(), ['preview', preview]);
  }
  for (const target of [element(), element('iframe'), Object.assign(element('iframe'), {
    contentDocument: w.doc, contentWindow: { location: { origin: 'https://foreign' }, WsCards: w.window.WsCards }
  }), Object.assign(element('iframe'), { contentDocument: w.doc, contentWindow: {} })]) {
    shellDoc.activeElement = target; c.cardReloadShortcut();
  }
  const denied = element('iframe');
  Object.defineProperty(denied, 'contentDocument', { get() { throw Error('cross origin'); } });
  shellDoc.activeElement = denied; c.cardReloadShortcut();
  assert.deepEqual(w.calls, []);
  c.shell = false; c.window.WsCards = { reloadFocusedCard: el => calls.push(el) };
  shellDoc.activeElement = preview.el; c.cardReloadShortcut();
  assert.deepEqual(calls, [preview.el]);
});

function previewWorld(w) {
  const c = w.c;
  Object.assign(c, {
    KIND: 'preview', panes: [], paneByEl: new WeakMap(), sessionActive: true,
    cards: { icon: () => '' }, mk: (tag, cls) => element(tag, { class: cls || '' }), wsT: s => s,
    bindPreviewHostWheel: () => () => {}, clearPreviewFrame() {}, clearBody() {},
    resetPreviewScroll() {}, restoreView() {}, previewKeyNoLine: d => d.path, viewState: () => ({}),
    isActive: card => !card.disposed, renderBanners() {},
    resolvePendingGuard(st, ok) { if (st.guard) { st.guard.resolve(ok); st.guard = null; } },
    load: card => w.calls.push(['load', card]),
    reloadSourceInPlace: card => w.calls.push(['source', card])
  });
  run(c, functions('preview.js', ['isCardDirty']) + functions('preview-edit.js', ['confirmDiscard', 'requestReload']));
  // Evaluate the exported object methods themselves, retaining production closures.
  const file = source('preview-edit.js');
  const object = file.slice(file.indexOf('  window.WsPreview = {'));
  const method = (name, next) => object.slice(object.indexOf('\n    ' + name + ':'), object.indexOf('\n    ' + next + ':'));
  run(c, 'window.WsPreview = {' + method('reload', 'paneFor') + method('paneFor', 'mountGlobal') +
    method('createPane', 'open') + '};');
  return c;
}
test('inline preview WeakMap registers actual createPane handle and removes it on destroy', () => {
  const w = cardWorld(); previewWorld(w);
  const el = element('div', { class: 'file-preview-pane' }, w.bcol);
  const pane = w.window.WsPreview.createPane(el);
  assert.equal(w.window.WsPreview.paneFor(el), pane);
  assert.equal(pane.reload(), false);
  pane.open('inline.md');
  w.calls.length = 0;
  assert.equal(w.key(element('span', {}, el)), true);
  assert.equal(w.calls.length, 1); assert.equal(w.calls[0][0], 'load');
  assert.equal(w.calls[0][1].data.path, 'inline.md');
  pane.destroy();
  assert.equal(w.window.WsPreview.paneFor(el), null);
  assert.equal(pane.reload(), false);
  assert.equal(w.key(el), false);
});
test('actual preview requestReload waits for dirty confirmation, decline and disposed owner', async () => {
  const w = cardWorld(); previewWorld(w);
  const card = w.card('preview');
  card._pvEdit = { viewOnly: false, sourceLoaded: true, draftText: 'unsaved', baseText: 'saved' };
  const frame = element('iframe', {}, card.el);
  assert.equal(w.key(frame), true);
  assert.deepEqual(w.calls, []);
  assert.equal(card._pvEdit.guard.reason, 'reload');
  card._pvEdit.guard.resolve(false); await Promise.resolve();
  assert.deepEqual(w.calls, []); assert.equal(card._pvEdit.draftText, 'unsaved');
  w.key(frame); card._pvEdit.guard.resolve(true); await Promise.resolve();
  assert.deepEqual(w.calls, [['source', card]]);
  w.calls.length = 0;
  w.key(frame); card.disposed = true; card._pvEdit.guard.resolve(true); await Promise.resolve();
  assert.deepEqual(w.calls, []);
});

function mockupWorld(mode) {
  const w = cardWorld(), lifecycle = [];
  const f = element('iframe', { class: 'doc-frame mockup-frame', 'data-mockup-src': '/s/r/board/mockup?entry=e1', src: '/old' }, w.bcol);
  f.style.height = '300px'; f.contentWindow = {};
  const p = element('div', { class: 'doc-frame mockup-frame' });
  p.style.height = '321px';
  p.parentNode = { replaceChild(old, placeholder) { assert.equal(old, f); assert.equal(placeholder, p); f.isConnected = true; lifecycle.push('restore'); } };
  Object.assign(w.c, {
    mockupObserver: { unobserve: x => { assert.equal(x, p); lifecycle.push('unobserve'); } },
    frameWins: new Map(), virtualStats: { frameIndexes: 0 },
    unmountFrame(frame) { assert.equal(frame, f); if (mode === 'selection') return undefined; f.isConnected = false; return p; },
    mountFrame(placeholder, opts) { assert.equal(placeholder, p); assert.equal(opts.manual, true); return mode === 'declined' ? p : element('iframe'); },
    convoFrameSwap() { lifecycle.push('swap'); }, trackMockup() { lifecycle.push('track'); },
    frameCapMount() { lifecycle.push('mount'); }, frameCapRelease() {}, frameCapReleasePaused() {}
  });
  run(w.c, functions('dashboard-frames.js', ['mockupReloadUrl', 'reloadFrameInPlace', 'remountMockupFrame']));
  w.c.opt.remountMockupFrame = w.c.remountMockupFrame;
  return { ...w, f, p, lifecycle };
}
for (const mode of ['mounted', 'selection', 'declined']) test('mockup URL-only reload handles ' + mode + ' without board resync', () => {
  const w = mockupWorld(mode);
  assert.equal(w.key(w.f), true);
  assert.deepEqual(w.calls, []);
  if (mode !== 'mounted') assert.equal(w.f.getAttribute('src'), '/s/r/board/mockup?entry=e1');
  if (mode === 'declined') {
    assert.deepEqual(w.lifecycle, ['unobserve', 'restore', 'swap', 'track', 'mount']);
    assert.equal(w.f.style.height, '321px');
    assert.equal(w.c.frameWins.get(w.f.contentWindow), w.f);
    assert.equal(w.c.virtualStats.frameIndexes, 1);
  }
});
test('fullscreen external URL reloads alone; ordinary srcdoc frames force board', () => {
  const w = mockupWorld('selection');
  const external = element('iframe', { class: 'wsv-fullscreen-frame', src: 'https://example.test/mockup' }, w.bcol);
  assert.equal(w.key(external), true); assert.deepEqual(w.calls, []);
  assert.equal(external.getAttribute('src'), 'https://example.test/mockup');
  for (const cls of ['doc-frame', 'wsv-fullscreen-frame']) {
    const frame = element('iframe', { class: cls, srcdoc: '<p>inline</p>' }, w.bcol);
    assert.equal(w.key(frame), true);
  }
  assert.deepEqual(w.calls, ['board', 'board']);
});

function streamWorld() {
  const w = cardWorld(), streams = [], timers = new Map();
  const boardEl = element('div', { 'data-region': 'board', 'data-h': 'old-board' }, w.bcol);
  const regions = ['rail', 'tree', 'entries', 'panels'].map(name => element('div', { 'data-region': name, 'data-h': 'held-' + name }));
  regions.push(boardEl);
  const c = w.c;
  Object.assign(c, {
    window: w.window, mainStream: null, mainRetry: null, mainProbe: null, mainRetryAttempt: 0, mainEpoch: 0,
    boardResyncEpoch: null, boardResyncManual: false, connectPending: null, shHidden: false,
    assetsSkewed: false, migrationPlaceholder: false, shell: false, worktree: false, framed: false, rid: 'r', mode: 'live',
    modeHash: 'held-mode', hiddenRegions: { rail: { hash: 'new-rail' }, board: { hash: 'hidden-board' } },
    boardLatest: { hash: 'old-board' }, streamBaselines: { board: {}, rail: { hash: 'rail' } },
    boardJsonStats: { rejections: 0, downgrades: 0 }, boardJsonActive: false, boardJsonCtrl: null,
    boardJsonDirty: new Set(), boardJsonReady: true, daemonBridgeEnabled: false,
    boardReturnTimer: 0, boardReturnFresh: false, companionRelay: null, companionStreamReady: true,
    routerStack: null, railAttention: null, daemonTabId: '', wsApplyDisabledHarnessBadgesInUpdates() {},
    q: selector => { assert.equal(selector, '[data-region]'); return regions; },
    region: name => name === 'board' ? boardEl : null,
    docHidden: () => false, flushRegionApplies() {},
    streamInputReconnect: () => [], streamInputRecord() {},
    railNoteDisconnect() {}, companionStream() {}, connected() {}, trackerLost() {},
    companionSettled() {}, boardMotionReset() {},
    streamReconnectDelay: () => 0,
    setTimeout(fn) { const id = timers.size + 1; timers.set(id, fn); return id; },
    clearTimeout(id) { timers.delete(id); },
    queueRegionApply: ev => w.calls.push(ev),
    openStream(path, handlers) {
      const stream = { path, handlers, closed: false, close() { this.closed = true; } };
      streams.push(stream); return stream;
    }
  });
  w.window.WebSocket = function () {};
  run(c, functions('dashboard-board.js', ['pageHidden', 'held']) +
    functions('dashboard-board-json.js', ['boardJsonDowngrade', 'boardJsonReject']) +
    functions('dashboard-stream-reload.js', ['stopMainStream']) +
    functions('dashboard-stream-connect.js', ['connect', 'canForceResyncBoard', 'boardResyncInFlight', 'forceResyncBoard']));
  w.c.opt.forceResyncBoard = c.forceResyncBoard;
  return { ...w, streams, timers, boardEl };
}
test('board-only resync uses real held hashes and arms single-flight after stopMainStream', () => {
  const w = streamWorld(), c = w.c;
  assert.equal(w.key(w.bcol), true);
  const first = w.streams[0], url = new URL(first.path, 'http://dashboard');
  assert.equal(url.searchParams.get('h'), 'rail.new-rail,tree.held-tree,entries.held-entries,panels.held-panels,mode.held-mode');
  assert.equal(url.searchParams.get('railrows'), '1');
  for (const name of ['tree', 'entry', 'panel']) assert.equal(url.searchParams.get(name + 'rows'), '1');
  assert.equal(c.streamBaselines.board, undefined);
  assert.ok(c.streamBaselines.rail);
  assert.equal(c.boardJsonStats.rejections, 1);
  assert.equal(c.boardJsonSlow, true);
  assert.equal(c.boardResyncEpoch, c.mainEpoch);
  assert.equal(w.key(w.bcol), true);
  assert.equal(w.streams.length, 1);
  assert.equal(w.key(w.bcol, { repeat: true }), false);
  first.handlers.events.region({ name: 'board', hash: 'fresh', html: '<section>new</section>' });
  assert.equal(c.boardResyncEpoch, null);
  assert.equal(w.calls[0].forced, true);
  assert.equal(w.key(w.bcol), true);
  assert.equal(w.streams.length, 2);
});
for (const boundary of ['close', 'stop', 'drop', 'gone', 'resumed']) test('board resync guard releases on ' + boundary, () => {
  const w = streamWorld(), c = w.c;
  w.key(w.bcol);
  const first = w.streams[0];
  if (boundary === 'close') first.close();
  if (boundary === 'stop') c.stopMainStream();
  if (boundary === 'drop') first.handlers.drop();
  if (boundary === 'gone') first.handlers.events.gone();
  if (boundary === 'resumed') first.handlers.events.resumed({ regions: ['board'] });
  assert.equal(c.boardResyncInFlight(), false);
  assert.equal(w.key(w.bcol), true);
  assert.equal(w.streams.length, 2);
});
test('failed stream open and hidden/no-WebSocket early returns leave next resync usable', () => {
  const w = streamWorld(), c = w.c, open = c.openStream;
  c.openStream = () => { throw Error('transport failed'); };
  assert.throws(() => c.forceResyncBoard(), /transport failed/);
  assert.equal(c.boardResyncInFlight(), false);
  c.openStream = open;
  for (const field of ['shHidden', 'WebSocket']) {
    c.boardResyncManual = true;
    if (field === 'shHidden') c.shHidden = true; else w.window.WebSocket = null;
    c.connect(true);
    assert.equal(c.boardResyncInFlight(), false);
    assert.equal(c.connectPending, null);
    c.shHidden = false; w.window.WebSocket = function () {};
    assert.equal(c.forceResyncBoard(), true);
    c.stopMainStream();
  }
});
test('deferred boardJsonStart coalesces presses and cancellation/rejection releases guard', async () => {
  for (const settle of ['resolve', 'reject', 'stop']) {
    const w = streamWorld(), c = w.c;
    c.boardJsonReady = false;
    let resolve, reject, starts = 0;
    const pending = new Promise((yes, no) => { resolve = yes; reject = no; });
    c.boardJsonStart = () => { starts++; return pending; };
    w.key(w.bcol); w.key(w.bcol);
    assert.equal(starts, 1); assert.equal(w.streams.length, 0);
    assert.equal(c.boardResyncInFlight(), true);
    if (settle === 'stop') c.stopMainStream();
    c.boardJsonReady = true;
    if (settle === 'reject') reject(Error('bootstrap failed')); else resolve();
    // Causal promise barrier: bootstrap continuation was registered first.
    await pending.catch(() => {});
    assert.equal(w.streams.length, settle === 'resolve' ? 1 : 0);
    if (settle === 'resolve') {
      assert.equal(c.boardResyncEpoch, c.mainEpoch);
      w.key(w.bcol); assert.equal(w.streams.length, 1);
      w.streams[0].close();
    }
    assert.equal(c.boardResyncInFlight(), false);
    w.key(w.bcol);
    assert.equal(w.streams.length, settle === 'resolve' ? 2 : 1);
  }
});
test('snapshot arrival also releases guard through production onBoardJSON', () => {
  const w = streamWorld(), c = w.c;
  c.boardJsonReceive = ev => ({ rev: ev.rev, boardJson: true });
  w.key(w.bcol);
  w.streams[0].handlers.events['board-json-snapshot']({ rev: 'new-rev' });
  assert.equal(c.boardResyncInFlight(), false);
  assert.equal(w.calls[0].html.forced, true);
  assert.equal(w.calls[0].hash, 'new-rev');
});

// Staging/morph host boundaries model DOM replacement. Protection, staging,
// capture/restore ordering and forced stream delivery execute shipped functions.
function boardApplyWorld() {
  const w = streamWorld(), c = w.c, restored = [];
  const topic = key => element('section', { class: 'topic', 'data-topic': key });
  const composer = topic('composer'), note = topic('notes'), changed = topic('other');
  const input = element('textarea', {}, composer);
  input.value = 'unfocused textarea draft'; input.defaultValue = '';
  const oldTopics = { composer, notes: note, other: changed };
  const nextTopics = { composer: topic('composer'), notes: topic('notes'), other: topic('other') };
  const noteDraft = { key: 'note:n', topic: 'notes', text: 'unfocused board note' };
  const popup = { text: 'popup draft', isOpen: () => true, currentTarget: () => ({ topic: 'composer' }),
    reanchor(el) { assert.equal(el, w.boardEl); restored.push('popup'); } };
  const answers = { answer: 'expanded' }, heights = { frame: '450px' }, history = { page: 'lazy hydrated content' };
  const anchor = { topic: 'other', offset: 75 }, scroller = { scrollTop: 240 };
  let mounted, releaseDuringStage;
  Object.assign(c, {
    boardPending: {}, boardImmediate: {}, boardOwn: {}, boardPaged: {}, boardRelease: false,
    boardRendered: { topics: oldTopics, order: Object.keys(oldTopics), hashes: {} },
    boardLatest: { hash: 'before', html: { topics: oldTopics } },
    boardReturnTimer: 0, deferred: null, ctext: null, mpend: null, live: false, TL_REGIONS: {},
    root: w.root,
    topicKey: n => n.getAttribute('data-topic'), topicSeen: n => n === oldTopics[n.getAttribute('data-topic')] ? 'old' : 'new',
    boardBoxes: () => [w.boardEl], anchorVisibleCards: () => [changed],
    boardAdmitUserCloses() {}, boardRenderBlockers: () => ['changed'],
    boardWithSnap: fn => fn(),
    streamInputResolve: (name, hash, html) => html,
    boardRead: fn => fn(w.boardEl), readAnswers: () => answers, frameHeights: () => heights,
    captureBoardHistory: () => history, anchorCards: () => anchor,
    boardKeep: () => ({ h: { apply() { restored.push('keep'); }, end() {} } }),
    scrollState: () => [[scroller, scroller.scrollTop]],
    restoreScroll: saved => { saved.forEach(([s, top]) => { s.scrollTop = top; }); restored.push('scroll'); },
    anchorSettle: saved => { assert.equal(saved, anchor); restored.push('anchor'); },
    morphBoard(el, staged) {
      assert.equal(el, w.boardEl); mounted = staged;
      assert.equal(staged.topics.composer, composer, 'open composer owner survives');
      assert.equal(staged.topics.notes, note, 'unfocused stored note owner survives');
      assert.equal(staged.topics.other, nextTopics.other, 'force bypasses read-only visible latch');
      scroller.scrollTop = 999;
      return [staged.topics.other];
    },
    writeAnswers(n, saved) { assert.equal(saved, answers); restored.push('answers'); },
    setFrameHeights(n, saved) { assert.equal(saved, heights); restored.push('heights'); },
    boardChoiceResets: () => ({}),
    q: (selector, box) => {
      if (selector === '[data-region]') return [w.boardEl];
      if (selector === '.wb-csr-conflict, textarea, input:not(:disabled)') { assert.equal(box, w.boardEl); return [input]; }
      return [];
    },
    queueRegionApply: ev => {
      const apply = c.prepareSwap(ev.name, ev.hash, ev.html, false, ev.forced);
      assert.equal(typeof apply, 'function'); apply();
    }
  });
  Object.assign(w.window, {
    BoardPopupComposer: { shared: () => popup },
    WsBoardNotes: { entries: () => [noteDraft], syncPills() { restored.push('notes'); } },
    wbHistory: { init() {}, restore(n, saved) { assert.equal(saved, history); restored.push('history'); } }
  });
  for (const name of ['bandBoard', 'watchBoard', 'restoreOpen', 'fmtTimes', 'sweepOutImgs', 'mountFrames',
    'syncSpinnerPhases', 'indexFrames', 'bindCapsuleNotes', 'mermaid', 'math', 'syncChips', 'applySent',
    'boardRecordPending', 'boardPendingBadge', 'boardHoldIndicators', 'boardReturnApply', 'boardApplied']) c[name] = () => {};
  run(c, functions('dashboard-board-staging.js', ['boardGuards', 'boardStageSnap', 'boardStageInput']) +
    functions('dashboard-board.js', ['prepareSwap']));
  const originalSnap = c.boardStageSnap;
  c.boardStageSnap = input => { releaseDuringStage = c.boardRelease; return originalSnap(input); };
  w.doc.activeElement = element('button', {}, w.convo);
  return { ...w, restored, input, popup, noteDraft, scroller, note, nextTopics,
    mounted: () => mounted, releaseDuringStage: () => releaseDuringStage };
}

function coalescedBoardWorld() {
  const w = boardApplyWorld(), c = w.c, frames = [], resets = [], applied = [], stagedForce = [];
  const original = c.boardRendered.topics;
  let liveTopics = original;
  const topicHTML = (key, hash) => '<section class="topic" data-topic="' + key + '" data-th="' + hash + '"></section>';
  const snapshot = hash => ['composer', 'notes', 'other'].map(key => topicHTML(key, hash)).join('');
  // Only parsing/DOM installation are host fixtures; transport, patch, queue,
  // prepareSwap and guarded staging below execute shipped code.
  Object.assign(c, {
    boardSeen: {}, boardUserCloses: new Map(), boardFailed: null, boardJsonInput: null,
    hiddenRegions: {}, docHidden: () => !!w.doc.hidden, tlHeld: {}, tlHold() {}, tlCount() {}, tlShown() {},
    onSessionReset: fn => resets.push(fn), sessionRaf: fn => frames.push(fn),
    frag(html) {
      const nodes = Array.from(html.matchAll(/<section class="topic" data-topic="([^"]+)" data-th="([^"]+)"><\/section>/g),
        m => element('section', { class: 'topic', 'data-topic': m[1], 'data-th': m[2] }));
      return { childNodes: nodes, firstElementChild: nodes[0] || null };
    },
    topicSeen: n => n.getAttribute('data-th'),
    anchorVisibleCards: () => [c.boardRendered.topics.other],
    anchorNode: key => c.boardRendered.topics[key.slice(2)],
    boardMotionDelta() {},
    morphBoard(el, staged) {
      assert.equal(el, w.boardEl);
      // Like morphBoard, unchanged hashes retain their mounted topic nodes.
      for (const key of staged.order) {
        if (liveTopics[key] && c.topicSeen(staged.topics[key]) === c.topicSeen(liveTopics[key])) staged.topics[key] = liveTopics[key];
      }
      liveTopics = staged.topics;
      assert.equal(staged.topics.composer, original.composer, 'live composer survives coalescing');
      assert.equal(staged.topics.notes, original.notes, 'unfocused note survives coalescing');
      applied.push(staged); return [staged.topics.other];
    },
    // applyRegions isolates runtime failures. Surface them as test failures.
    console: { error(...args) { throw Error(args.map(String).join(' ')); } }
  });
  for (const n of Object.values(original)) n.setAttribute('data-th', 'old');
  run(c, source('dashboard-stream-input.js') +
    functions('dashboard-board.js', ['boardInputFull', 'boardSwapIsolated', 'boardRestoreSwap', 'boardInputHash', 'boardKeepFailed', 'boardApplyError', 'applyRegions']));
  const stream = source('dashboard-stream.js');
  run(c, stream.slice(stream.indexOf('  var pendingRegions ='), stream.indexOf('  var lastBootId =')) +
    functions('dashboard-session-swap.js', ['showRegions']));
  const stage = c.boardStageInput;
  c.boardStageInput = (input, force) => {
    stagedForce.push(!!(force || input.forced));
    return stage(input, force);
  };
  const frame = () => { assert.ok(frames.length, 'scheduled frame'); frames.shift()(); };
  return { ...w, frames, resets, applied, stagedForce, snapshot, topicHTML, frame };
}
for (const successor of ['delta', 'full']) {
  for (const visibility of ['visible', 'held', 'hidden-receive']) {
    test('manual classic refresh survives ' + successor + ' coalescing while ' + visibility, () => {
      const w = coalescedBoardWorld(), c = w.c;
      assert.equal(w.key(w.bcol), true);
      const events = w.streams[0].handlers.events;
      if (visibility === 'hidden-receive') w.doc.hidden = true;
      events.region({ name: 'board', hash: 'snapshot', html: w.snapshot('snapshot') });
      assert.equal(c.boardResyncInFlight(), false, 'guard settles on first reception');
      assert.equal(w.applied.length, 0, 'snapshot waits for staging');
      if (visibility === 'held') { w.doc.hidden = true; c.pendingVisibility(); }
      if (successor === 'delta') events['board-topics']({ hash: 'latest', order: ['composer', 'notes', 'other'],
        topics: [{ key: 'other', hash: 'latest', html: w.topicHTML('other', 'latest') }] });
      else events.region({ name: 'board', hash: 'latest', html: w.snapshot('latest') });
      assert.equal(w.applied.length, 0);
      if (visibility !== 'visible') {
        assert.equal(c.hiddenRegions.board.hash, 'latest');
        w.doc.hidden = false; c.showRegions();
      }
      while (w.frames.length) w.frame();
      assert.equal(w.applied.length, 1, 'only newest coalesced input installs');
      assert.equal(w.applied[0].topics.other.getAttribute('data-th'), 'latest', 'soft visible hold bypassed');
      assert.deepEqual(w.stagedForce, [true]);
      assert.equal(c.boardRelease, false);
      assert.equal(c.boardPending.composer, 'edit'); assert.equal(c.boardPending.notes, 'edit');
      assert.equal(w.input.value, 'unfocused textarea draft');
      assert.equal(w.noteDraft.text, 'unfocused board note');
      assert.equal(w.scroller.scrollTop, 240);
      assert.equal(!!c.streamInputGet('board').forced, false, 'object marker consumed at staging');
      events['board-topics']({ hash: 'ordinary', order: ['composer', 'notes', 'other'],
        topics: [{ key: 'other', hash: 'ordinary', html: w.topicHTML('other', 'ordinary') }] });
      w.frame();
      assert.deepEqual(w.stagedForce, [true, false], 'ordinary successor stays unforced');
      assert.equal(w.applied[1].topics.other, w.applied[0].topics.other, 'ordinary visible hold restored');
      assert.equal(c.boardPending.other, 'read');
    });
  }
}


test('ordinary board recovery does not acquire manual refresh intent', () => {
  const w = coalescedBoardWorld(), c = w.c;
  c.connect(true);
  const events = w.streams[0].handlers.events;
  events.region({ name: 'board', hash: 'snapshot', html: w.snapshot('snapshot') });
  events['board-topics']({ hash: 'latest', order: ['composer', 'notes', 'other'],
    topics: [{ key: 'other', hash: 'latest', html: w.topicHTML('other', 'latest') }] });
  w.frame();
  assert.deepEqual(w.stagedForce, [false]);
  assert.equal(w.applied[0].topics.other.getAttribute('data-th'), 'old');
  assert.equal(c.boardPending.other, 'read');
});

function jsonCoalescedWorld() {
  const w = coalescedBoardWorld(), c = w.c;
  let revision, projections = {}, adoptions = 0;
  const order = ['composer', 'notes', 'other'];
  const apply = (ev, snapshot) => {
    revision = ev.rev;
    const names = snapshot ? order : Object.keys(ev.changed || {});
    if (snapshot) projections = {};
    for (const name of names) projections[name] = { th: snapshot ? 'old' : ev.changed[name], after: '', nodes: {} };
    return { ok: true, topics: order, changedTopics: names, orderChanged: snapshot, removedTopics: [] };
  };
  Object.assign(c, {
    boardJsonInput: null, boardJsonLegacyApply: null, boardJsonShell: '', boardJsonShellRef: null,
    boardJsonSlow: true, boardJsonOrderDirty: false, boardJsonFramePending: {},
    boardJsonStats: { snapshots: 0, deltas: 0, slow: 0, rejections: 0, downgrades: 0, slowReasons: { coalesced: 0 } },
    boardJsonSection: name => c.boardRendered.topics[name],
    boardJsonAdoptAll() { adoptions++; },
    boardJsonCtrl: {
      applySnapshot: ev => apply(ev, true), applyDelta: ev => apply(ev, false),
      resetProjection() {}, shell: () => ({ ref: 'shell' }), assembleShell: () => '',
      order: () => order, topic: name => projections[name], applied: () => null, rev: () => revision,
      captureTopic(name) { const html = w.topicHTML(name, projections[name].th); return () => html; }
    }
  });
  run(c, functions('dashboard-board-json.js',
    ['boardJsonLazyTopic', 'boardJsonLazyAfter', 'boardJsonReceive', 'boardJsonPrepare']));
  // Keep this host on its legacy fallback: it has no keyed DOM patch adapter.
  // The real prepare still decides whether matching initial SSR may be adopted.
  return { ...w, adoptions: () => adoptions };
}
for (const successor of ['initial', 'revision', 'topic']) {
  for (const hidden of [false, true]) {
    test('manual JSON refresh bypasses matching adoption through ' + successor + (hidden ? ' hide/reveal' : ''), () => {
      const w = jsonCoalescedWorld(), c = w.c;
      assert.equal(w.key(w.bcol), true);
      const events = w.streams[0].handlers.events;
      events['board-json-snapshot']({ rev: 'snapshot' });
      assert.equal(c.boardResyncInFlight(), false);
      if (hidden) { w.doc.hidden = true; c.pendingVisibility(); }
      if (successor !== 'initial') events['board-json-delta']({ rev: 'latest',
        changed: successor === 'topic' ? { composer: 'latest', notes: 'latest', other: 'latest' } : {} });
      assert.equal(w.applied.length, 0);
      if (hidden) { w.doc.hidden = false; c.showRegions(); }
      while (w.frames.length) w.frame();
      assert.equal(w.applied.length, 1);
      assert.equal(w.adoptions(), 0, 'manual matching snapshot reaches guarded staging');
      assert.deepEqual(w.stagedForce, [true]);
      assert.equal(w.applied[0].topics.other.getAttribute('data-th'), successor === 'topic' ? 'latest' : 'old');
      assert.equal(c.boardJsonInput.forced, false);
      if (successor === 'topic') {
        assert.equal(c.boardPending.composer, 'edit'); assert.equal(c.boardPending.notes, 'edit');
      }
      assert.equal(w.input.value, 'unfocused textarea draft');
      assert.equal(w.noteDraft.text, 'unfocused board note');
      events['board-json-delta']({ rev: 'ordinary', changed: { other: 'ordinary' } });
      w.frame();
      assert.deepEqual(w.stagedForce, [true, false], 'ordinary JSON update stays unforced');
      assert.equal(w.applied[1].topics.other, w.applied[0].topics.other);
      assert.equal(c.boardPending.other, 'read');
    });
  }
}

test('stream force-resync preserves unfocused drafts, answers, heights, lazy history and anchor', () => {
  const w = boardApplyWorld(), { c, restored, input, popup, noteDraft, scroller, note, nextTopics } = w;
  assert.equal(w.key(w.bcol), true);
  w.streams[0].handlers.events.region({ name: 'board', hash: 'after', html: {
    topics: nextTopics, order: Object.keys(nextTopics), hashes: {}
  } });
  assert.equal(w.releaseDuringStage(), true);
  assert.equal(c.boardRelease, false, 'temporary release restored');
  assert.equal(c.boardPending.composer, 'edit'); assert.equal(c.boardPending.notes, 'edit');
  assert.equal(input.value, 'unfocused textarea draft'); assert.equal(popup.text, 'popup draft');
  assert.equal(noteDraft.text, 'unfocused board note'); assert.equal(scroller.scrollTop, 240);
  assert.equal(w.mounted().topics.notes, note);
  for (const boundary of ['answers', 'heights', 'history', 'notes', 'popup', 'scroll', 'anchor', 'keep']) assert.ok(restored.includes(boundary), boundary);
  assert.equal(w.doc.activeElement.parentElement, w.convo, 'focus stays elsewhere');
});

test('real WebSocket error/close drops release epoch guard once and allow recovery', () => {
  for (const event of ['onerror', 'onclose']) {
    const w = streamWorld(), c = w.c, sockets = [];
    class FakeSocket {
      constructor(url) { this.url = url; this.readyState = 1; sockets.push(this); }
      close() { this.closed = true; }
      send() {}
    }
    FakeSocket.OPEN = 1;
    c.WebSocket = w.window.WebSocket = FakeSocket;
    c.location = { protocol: 'http:', host: 'dashboard' };
    run(c, functions('dashboard-stream.js', ['openStream']));
    w.key(w.bcol);
    w.key(w.bcol);
    assert.equal(sockets.length, 1);
    sockets[0][event]();
    sockets[0][event]();
    assert.equal(c.boardResyncInFlight(), false);
    assert.equal(w.timers.size, 1, 'one reconnect scheduled despite duplicate close/error');
    w.key(w.bcol);
    assert.equal(sockets.length, 2);
    assert.equal(w.timers.size, 0, 'explicit reconnect cancels retry');
    c.mainStream.close();
    assert.equal(c.boardResyncInFlight(), false);
    w.key(w.bcol);
    assert.equal(sockets.length, 3);
  }
});

test('shipped web reload distinguishes native header and DOM web host', () => {
  const w = cardWorld(), c = w.c, card = w.card('web');
  const calls = [];
  Object.assign(c, { isActive: u => !u.disposed,
    register(u, target, force) { assert.equal(u, card); assert.equal(target, null); assert.equal(force, true); calls.push('DOM'); } });
  run(c, functions('webcard.js', ['reload']));
  w.window.WsWeb.reload = c.reload;
  card.w = { ext: { on: true, live: () => true, reload: () => calls.push('native') } };
  assert.equal(w.key(element('header', {}, card.el)), true);
  card.w.ext.on = false;
  assert.equal(w.key(element('iframe', { class: 'wc-frame' }, card.el)), true);
  card.disposed = true;
  assert.equal(w.key(card.el), false);
  assert.deepEqual(calls, ['native', 'DOM']);
});

test('shipped global mount handles dispatch preview/web/explorer exactly once', () => {
  for (const kind of ['preview', 'web', 'explorer']) {
    const w = cardWorld(), c = w.c, card = w.card(kind, true);
    card.body = element('div', {}, card.el);
    const calls = [];
    if (kind === 'preview') {
      previewWorld(w);
      Object.assign(c, { globalPreviews: [], normGlobalData: d => d });
      run(c, functions('preview-edit.js', ['mountGlobal']));
    } else if (kind === 'web') {
      Object.assign(c, { WN: null, globalCards: [], build() {}, str: s => String(s || ''), isActive: () => true,
        register(u, target, forced) { assert.equal(u, card); assert.equal(forced, true); calls.push('web'); } });
      card.w = {};
      run(c, functions('webcard.js', ['reload', 'mountGlobal']));
    } else {
      Object.assign(c, { globalExplorers: [], lists: {},
        loadRoot(force) { assert.equal(force, true); calls.push('explorer'); },
        startGlobalExplorer(entry) { entry.explorer = { refresh: c.refresh }; } });
      run(c, functions('files-views.js', ['refresh']) + functions('files-dom.js', ['mountGlobal']));
    }
    const handle = c.mountGlobal(card);
    c.globalMounts.c = { card, handle };
    w.calls.length = 0;
    assert.equal(w.key(card.el), true);
    if (kind === 'preview') assert.deepEqual(w.calls, [['load', card]]);
    else assert.deepEqual(calls, [kind]);
  }
});

test('global dirty preview retains edits until its actual mount handle confirmation', async () => {
  const w = cardWorld(), c = previewWorld(w), card = w.card('preview', true);
  card.body = element('div', {}, card.el);
  Object.assign(c, { globalPreviews: [], normGlobalData: d => d });
  run(c, functions('preview-edit.js', ['mountGlobal']));
  c.globalMounts.c = { card, handle: c.mountGlobal(card) };
  card._pvEdit = { viewOnly: false, sourceLoaded: true, baseText: '', draftText: 'global draft' };
  w.calls.length = 0;
  w.key(card.el);
  assert.deepEqual(w.calls, []);
  card._pvEdit.guard.resolve(false); await Promise.resolve();
  assert.equal(card._pvEdit.draftText, 'global draft'); assert.deepEqual(w.calls, []);
  w.key(card.el); card._pvEdit.guard.resolve(true); await Promise.resolve();
  assert.deepEqual(w.calls, [['source', card]]);
});

test('inline pane reload also uses actual dirty requestReload guard', async () => {
  const w = cardWorld(); previewWorld(w);
  const el = element('div', { class: 'file-preview-pane' }, w.bcol);
  const pane = w.window.WsPreview.createPane(el);
  pane.open('dirty-inline.md');
  const view = w.calls[0][1];
  view._pvEdit = { viewOnly: false, sourceLoaded: true, baseText: 'base', draftText: 'inline draft' };
  w.calls.length = 0;
  w.track(el);
  assert.equal(w.key(), true);
  assert.deepEqual(w.calls, []);
  view._pvEdit.guard.resolve(false); await Promise.resolve();
  assert.equal(view._pvEdit.draftText, 'inline draft');
  assert.deepEqual(w.calls, []);
  w.key(el); view._pvEdit.guard.resolve(true); await Promise.resolve();
  assert.deepEqual(w.calls, [['source', view]]);
  pane.destroy();
});
