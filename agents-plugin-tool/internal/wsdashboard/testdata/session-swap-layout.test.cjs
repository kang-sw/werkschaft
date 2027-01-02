// Offline swap/initial-boot layout contracts. Geometry getters model a dirty
// browser layout; each read after a mutation counts a synchronous flush.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const test = require('node:test');
const { createHarness } = require('./convo-scroll-harness.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const asset = name => fs.readFileSync(path.join(__dirname, '..', 'assets', name), 'utf8');
const dashboardHead = () => asset('dashboard.js') + asset('dashboard-layout-answers.js');
function fn(file, name) {
  const src = file === 'cards-toolbar.js' ? readAssetSource('wsdashboard', file) : file === 'dashboard.js' ? dashboardHead() : asset(file);
  const match = src.match(new RegExp('^  function ' + name + '\\([^\\n]*\\{[\\s\\S]*?^  \\}', 'm'));
  assert.ok(match, name);
  return match[0];
}
function phases(ctx) {
  const frames = new Map(); let next = 0;
  ctx.window ||= ctx;
  ctx.window.performance = { now: () => 0 }; // Ordering fixture; budget coverage uses its own fake clock.
  ctx.requestAnimationFrame = ctx.window.requestAnimationFrame = f => { frames.set(++next, f); return next; };
  ctx.cancelAnimationFrame = ctx.window.cancelAnimationFrame = id => frames.delete(id);
  ctx.setTimeout ||= () => 0;
  ctx.clearTimeout ||= () => {};
  vm.createContext(ctx);
  vm.runInContext(asset('../../wswhiteboard/assets/layout-phase.js'), ctx);
  return { tick() { const due = [...frames.values()]; frames.clear(); due.forEach(f => f()); }, frames };
}
function world(extra = {}) {
  const log = [], nodes = {}, crumbs = [];
  let dirty = true, flushes = 0;
  function write(name) { dirty = true; log.push('w:' + name); }
  function read(name) { if (dirty) { flushes++; dirty = false; } log.push('r:' + name); }
  function node(id, shown = true) {
    const attrs = new Map(), props = new Map(); let top = 0;
    const el = { id, shown, hidden: !shown, isConnected: true, children: [],
      getAttribute: k => attrs.get(k) ?? null, hasAttribute: k => attrs.has(k),
      setAttribute(k, v) { attrs.set(k, String(v)); write(id + ':' + k); },
      removeAttribute(k) { attrs.delete(k); write(id + ':' + k); },
      toggleAttribute(k, on) { if (on) this.setAttribute(k, ''); else this.removeAttribute(k); },
      classList: { remove: k => write(id + ':class:' + k) },
      style: new Proxy({ getPropertyValue: k => props.get(k) || '', setProperty(k, v) { props.set(k, v); write(id + ':style:' + k); } }, { set(o, k, v) { o[k] = v; write(id + ':style:' + k); return true; } }),
      getBoundingClientRect() { read(id + ':rect'); return { left: 100, top: 40, bottom: 540, width: 500, height: 500 }; },
      getClientRects() { read(id + ':visible'); return shown ? [1] : []; },
      replaceChildren() { write(id + ":html"); },
      querySelector: () => null, closest: () => nodes.wrap,
      contains(n) { for (let p = n; p; p = p.parentNode) if (p === el) return true; return false; },
    };
    Object.defineProperties(el, {
      scrollTop: { get() { read(id + ':scrollTop'); return top; }, set(v) { top = v; write(id + ':scrollTop'); } },
      clientWidth: { get() { read(id + ':clientWidth'); return 1600; } },
      clientHeight: { get() { read(id + ':clientHeight'); return 300; } },
      scrollHeight: { get() { read(id + ':scrollHeight'); return 1000; } },
      innerHTML: { set(v) { write(id + ':html'); } },
    });
    nodes[id] = el; return el;
  }
  ['root', 'body', 'wrap', 'grid', 'convo', 'bcol', 'r-tree', 'r-board', 'files', 'chead'].forEach(id => node(id));
  const ctx = { window: null, root: nodes.root, grid: nodes.grid, convo: nodes.convo, fpane: nodes.files, chead: nodes.chead,
    doc: { title: '', body: nodes.body, documentElement: nodes.root, scrollingElement: null },
    $: id => nodes[id] || null, q: () => [], region: name => nodes['r-' + name], visible: el => !!el && el.getClientRects().length > 0,
    swapGen: 1, sessionCurrent: () => () => true, bootingPanes: false, swapBoot: true, paneRevealQueued: false, PANES: ['bcol', 'r-tree', 'convo'], PANE: { convo: 'convo', board: 'bcol' },
    paneVisible: {}, paneScroll: {}, filesSeen: false, filesTab: null, filesSheet: null, filePreview: null,
    cvOff: () => false, tabDot: () => null, ctabDot: () => null, queueSyncConvoBottom() {}, boardRevealSchedule() {}, convMotionRelayout() {},
    nearTop() {}, splitFiles: () => true, parseFloat, Math, Object, Array, Number,
    getComputedStyle(el) { read(el.id + ':computedStyle'); return { paddingRight: '16px' }; },
    WsJank: { crumb(kind, op) { crumbs.push({ kind, op }); }, begin(kind, op, only) { assert.equal(only, true); return { kind, op, start: performance.now() }; }, end(t) { crumbs.push({ op: t.op, duration: performance.now() - t.start }); } },
    ConvoScroll: { pinPhased() { ctx.wsReadPhase(() => { read('pin'); ctx.wsWritePhase(() => write('pin')); }); } },
    ...extra,
  };
  ctx.window = ctx;
  const scheduler = phases(ctx);
  ctx.sessionRaf = ctx.requestAnimationFrame;
  for (const name of ['revealPanes', 'readPanes', 'applyPanes']) vm.runInContext(fn('dashboard.js', name), ctx);
  vm.runInContext(fn('dashboard-board-mount.js', 'syncFilePreviewPhased'), ctx);
  ctx.syncFilePreview = ctx.syncFilePreviewPhased;
  return { ctx, nodes, node, log, write, read, crumbs, scheduler, get flushes() { return flushes; } };
}

test('initial boot and swap complete all real pane/preview preparation before one measurement batch', async () => {
  for (const initial of [true, false]) {
    const w = world(), { ctx: c, nodes: n, write } = w;
    n.files.shown = false;
    c.filesSheet = { el: w.node('sheet') };
    c.filesSheet.el.setAttribute('data-max', '');
    c.filePreview = { el: w.node('preview'), current: () => true };
    Object.assign(c, {
      live: true, sessionBooted: !initial, worktree: '', gmenu: {}, INPUT_KEY: 'input', EXTRA_MOTION_KEY: 'motion', hostedPage: false, handedPage: false, mode: 'live', cardBoard: null,
      location: { hash: '' }, load: () => null,
      setLayout() { write('layout'); c.revealPanes(); }, setInput() { write('input'); }, setExtraMotion() { write('motion'); },
      setTab() { write('tab'); c.revealPanes(); }, setCtab() { write('ctab'); c.revealPanes(); },
      restoreOpen() { write('details'); }, postDoc() {}, bindCapsuleNotes() { write('notes'); }, boardBoxes: () => [], mountFramesPaced() {},
      bandBoard() {}, boardRestoreReload() { c.wsReadPhase(() => { w.read('board-size'); c.wsWritePhase(() => write('board-apply')); }); },
      applySent() { write('sent'); }, startDraftRecovery() {}, tlCount() { write('timeline'); }, apScan() {}, syncBadge() { write('badge'); },
      fmtTimes() { write('times'); }, mermaid() {}, math() {}, restoreSessionView() {}, entryJumpFromHash() {},
      frag() { return { cloneNode() { return {}; } }; }, boardInputFull: () => ({}),
      sessionAfterPaint() {},
      streamInputSeedFragment(){}, bindSession() {}, SWAP_ROOT: [], sessionBootHooks: [() => write('hook')], sessionRun: list => list.forEach(f => f()),
      connect() { assert.equal(w.flushes, 1, 'connect follows the yielded layout flush'); },
    });
    c.wbForm = () => write('wbForm'); c.wbHistory = { sweep: () => write('history-sweep') };
    for (const name of ['swapStepBegin', 'swapStep', 'applySwapContent', 'applySwap']) vm.runInContext(fn('dashboard-session-swap.js', name), c);
    vm.runInContext(fn('dashboard-lifecycle.js', 'bootSession'), c);
    if (initial) { c.bootSession(); write('remaining-initial-writes'); c.swapBoot = false; c.wsLayoutFlush(true); }
    else {
      const tasks = []; c.setTimeout = f => { tasks.push(f); return tasks.length; };
      const applied = c.applySwap({ boot: { root: {} }, regions: { board: { html: '<p>new</p>', h: 'h' } } });
      assert.equal(w.flushes, 0, 'JSON continuation only prepares writes');
      while (tasks.length) { tasks.shift()(); await Promise.resolve(); }
      await applied;
      w.scheduler.tick();
      assert.ok(w.crumbs.some(c => c.op === 'postSwap'), 'first layout commit is recorded');
    }
    assert.equal(w.flushes, 1, initial ? 'initial boot' : 'swap');
    const firstRead = w.log.findIndex(x => x.startsWith('r:'));
    const lastRead = w.log.findLastIndex(x => x.startsWith('r:'));
    assert.ok(firstRead > w.log.indexOf('w:times'));
    assert.ok(w.log.slice(firstRead, lastRead + 1).every(x => x.startsWith('r:')), w.log.join('\n'));
    assert.ok(w.log.includes('w:preview:style:width'));
    assert.ok(w.log.includes('w:sheet:style:--files-dock-height'));
    assert.equal(c.paneVisible.convo, true);
    assert.equal(c.swapBoot, false);
    for (const op of ['bootPanes', 'bootBoard', 'bootComposer', 'bootFormat', 'bootScroll']) assert.ok(w.crumbs.some(x => x.op === op && x.duration >= 0), op);
  }
});

test('pane application uses cached visibility without geometry and preserves file notifications', () => {
  const w = world(), { ctx: c } = w, notifications = [];
  c.filesTab = { shown: () => notifications.push('files-shown'), hidden: () => notifications.push('files-hidden') };
  c.revealPanes(); c.swapBoot = false; c.wsLayoutFlush();
  assert.deepEqual(notifications, [], 'callbacks with their own geometry wait for rendering');
  w.scheduler.tick();
  assert.deepEqual(notifications, ['files-shown']);
  const after = w.log.findIndex(x => x === 'w:pin');
  assert.ok(after >= 0);
  assert.ok(w.log.slice(after).every(x => !x.startsWith('r:')));
});

test('a narrow file preview migrates before geometry reads, retaining options', () => {
  const w = world(), { ctx: c } = w, opened = [];
  c.splitFiles = () => false;
  c.filePreview = { current: () => true, close() { w.write('preview-close'); return { path: 'a.txt', options: { line: 5, keep: true } }; } };
  c.WsPreview = { open: (p, o) => opened.push([p, o]) };
  c.revealPanes();
  c.swapBoot = false; c.wsLayoutFlush();
  assert.deepEqual(JSON.parse(JSON.stringify(opened)), [['a.txt', { line: 5, keep: false }]]);
  assert.ok(w.log.indexOf('w:preview-close') < w.log.findIndex(x => x.startsWith('r:')));
});

function scrollWorld() {
  const h = createHarness({ atBottom: false });
  phases(h.context);
  h.context.swapBoot = true;
  const log = [];
  for (const key of ['layoutReads', 'controllerWrites']) {
    let value = h.L[key];
    Object.defineProperty(h.L, key, { get: () => value, set(v) { if (v > value) log.push(key === 'layoutReads' ? 'read' : 'write'); value = v; } });
  }
  return { h, log };
}

test('a boot pin measures before writing once, dedupes queuePin, and leaves FOLLOW intact', () => {
  const { h, log } = scrollWorld();
  h.cs.pinPhased(); h.cs.queuePin(); h.cs.pinPhased();
  assert.deepEqual(log, []);
  h.context.swapBoot = false; h.context.wsLayoutFlush();
  assert.equal(h.top, h.max);
  assert.equal(h.mode, 'follow');
  assert.equal(log.filter(x => x === 'write').length, 1);
  assert.ok(log.slice(log.indexOf('write')).every(x => x === 'write'));
});

test('session reset queues no old conversation measurement; the new boot owns its snapshot', () => {
  const { h, log } = scrollWorld(), c = h.context;
  h.cs.reset();
  c.wsLayoutFlush(); // A discarded session must leave no measurement effects.
  assert.deepEqual(log, []);
  h.stream(120);
  h.cs.pinPhased();
  c.swapBoot = false; c.wsLayoutFlush();
  assert.equal(h.top, h.max, 'the next session pins from its own geometry');
  assert.equal(h.mode, 'follow');
});

test('saved reading overrides a queued pin and places from a geometry snapshot without post-write reads', () => {
  const { h, log } = scrollWorld();
  h.cs.pinPhased();
  h.cs.place(h.rows.e8, 24);
  assert.deepEqual(log, [], 'reading mode changes during preparation; no geometry until flush');
  h.context.swapBoot = false; h.context.wsLayoutFlush();
  assert.equal(h.mode, 'reading');
  assert.equal(h.top, 8 * 60 - 24);
  assert.equal(log.filter(x => x === 'write').length, 1);
  assert.ok(log.slice(log.indexOf('write')).every(x => x === 'write'));
  h.setH('e0', 120); h.frame();
  assert.equal(h.top, 8 * 60 - 24 + 60, 'later growth compensates once from the restored anchor');
});

test('nearTop uses planned pin/restore, starts at most one request, and never recursively queues itself', () => {
  for (const [top, shown, count] of [[700, true, 0], [40, true, 1], [160, true, 0], [40, false, 0]]) {
    const w = world(), { ctx: c, nodes: n } = w, requests = [];
    const box = w.node('entries-box'), oldest = w.node('oldest'), entries = w.node('r-entries');
    oldest.setAttribute('data-entry', 'oldest-key'); oldest.setAttribute('data-at', '123');
    box.firstElementChild = oldest;
    entries.querySelector = selector => { assert.equal(selector, '.centries'); return box; };
    n.convo.getClientRects = () => { w.read('convo:visible'); return shown ? [1] : []; };
    n.convo.addEventListener = () => {};
    c.ConvoScroll.plannedTop = () => top;
    c.rid = 'current';
    c.fetch = url => { requests.push(url); w.log.push('fetch'); return new Promise(() => {}); };
    // nearTop also nudges the conversation residency window; its own contracts
    // live in conversation-residency.test.cjs.
    c.queueConvoResidency = () => {};
    const conversation = readAssetSource('wsdashboard', 'dashboard-conversation.js');
    vm.runInContext(conversation.slice(conversation.indexOf('  function entriesBox('), conversation.indexOf('  function frag(')), c);
    const firstEntryMatch = conversation.match(/^  function firstEntryEl\([^\n]*\{[\s\S]*?^  \}/m);
    assert.ok(firstEntryMatch, 'firstEntryEl');
    vm.runInContext(firstEntryMatch[0], c);
    const navigation = readAssetSource('wsdashboard', 'dashboard-conv-navigation.js');
    vm.runInContext(navigation.slice(navigation.indexOf('  var histBefore ='), navigation.indexOf('  // --- #entry=')), c);
    c.wsWritePhase(() => w.write('boot-apply'));
    c.nearTop(); c.nearTop(); c.nearTop();
    c.swapBoot = false; c.wsLayoutFlush();
    assert.equal(requests.length, count, `planned top=${top}, visible=${shown}`);
    if (count) assert.equal(requests[0], '/s/current/history?n=50&before=oldest-key');
    assert.equal(w.flushes, 1, w.log.join('\n'));
    const applied = w.log.indexOf('w:boot-apply');
    assert.ok(applied > w.log.findLastIndex(x => x.startsWith('r:')), w.log.join('\n'));
    if (count) assert.ok(w.log.indexOf('fetch') > applied);
    assert.equal(w.scheduler.frames.size, 0);
  }
});

test('saved session restoration keeps its row/offset, root scroll and readiness; a hash keeps navigation precedence', () => {
  for (const hash of ['', '#entry=e4']) {
    const { h } = scrollWorld(), c = h.context;
    const placements = [];
    Object.assign(c, { shell: false, convo: h.convo, paneScroll: {}, PANES: ['convo', 'bcol'], sessionViewReady: false,
      location: { pathname: '/s/new', hash }, doc: { scrollingElement: { id: 'document' } },
      sessionViews: () => [{ page: '/s/new', panes: {}, top: 81, board: [], conversation: { entry: 'e8', offset: 24 } }],
      sessionBoardReloadPending: () => false, placeSessionScroll: (el, top) => placements.push([el.id, top]),
      restoreSessionBoard: () => assert.fail('empty current board records need no legacy restore'),
    });
    for (const name of ['restoreSessionConversation', 'restoreSessionView']) vm.runInContext(fn('dashboard-session-view.js', name), c);
    h.cs.pinPhased(); c.restoreSessionView(); c.swapBoot = false; c.wsLayoutFlush();
    assert.equal(c.sessionViewReady, true);
    if (hash) { assert.equal(h.mode, 'follow'); assert.deepEqual(placements, []); }
    else {
      assert.equal(h.mode, 'reading'); assert.equal(h.top, 456);
      assert.equal(c.paneScroll.convo, 456);
      assert.deepEqual(placements, [['document', 81]]);
    }
  }
});

test('phased toolbar fitting prepares widest mode and advances failed probes only on future frames', () => {
  const w = world(), { ctx: c } = w, toolbar = w.node('toolbar'), face = w.node('face'), row = w.node('row');
  toolbar.firstChild = face; face.firstChild = row;
  Object.assign(c, { toolbar, opt: {}, toolbarFit: { probing: false }, stateUI: null, toolbarFitSeq: 0, cardsPhasedLayout: false,
    toolbarContentSig: () => 'counts', readStatePop: () => null,
    applyToolbarFit: mode => toolbar.setAttribute('data-toolbar-fit', mode),
    toolbarRowFits() { w.read('fit'); return toolbar.getAttribute('data-toolbar-fit') === 'compact'; },
  });
  vm.runInContext(fn('cards-toolbar.js', 'fitToolbarPhased'), c);
  c.fitToolbarPhased(() => w.write('arrange-four-cols'));
  assert.equal(toolbar.getAttribute('data-toolbar-fit'), '');
  assert.equal(w.flushes, 0);
  c.wsLayoutFlush();
  assert.equal(toolbar.getAttribute('data-toolbar-fit'), 'compact');
  assert.equal(c.toolbarFit.probing, true);
  assert.equal(w.flushes, 1);
  w.scheduler.tick();
  assert.equal(c.toolbarFit.probing, false);
  assert.equal(toolbar.getAttribute('data-toolbar-fit'), 'compact');
  assert.equal(w.flushes, 2, 'one new pass in the next rendering frame');
});

test('toolbar height changes do not rearm fitting, while new widths and content still do', () => {
  const c = { opt: { toolbar: {} }, toolbarFit: {}, stateUI: null, fits: [] };
  c.window = c;
  let resized, mutated;
  const frames = [];
  c.requestAnimationFrame = f => { frames.push(f); return frames.length; };
  c.addEventListener = () => {};
  c.ResizeObserver = function (f) { resized = f; this.observe = () => {}; };
  c.MutationObserver = function (f) { mutated = f; this.observe = () => {}; };
  c.doc = {};
  c.mk = () => ({ setAttribute() {}, appendChild() {}, addEventListener() {} });
  c.wsT = key => key; c.licon = () => '';
  c.buildStateFilter = c.mk;
  c.fitToolbar = force => c.fits.push(force);
  vm.createContext(c);
  vm.runInContext(fn('cards-toolbar.js', 'buildToolbar'), c);
  c.buildToolbar();
  const resize = (width, height) => resized([{ contentRect: { width, height } }]);
  resize(600, 50); frames.shift()();
  resize(600, 34); resize(600, 50);
  assert.equal(frames.length, 0, 'our fitting mode height changes do not request another fit');
  resize(400, 34); frames.shift()();
  mutated([{ target: { closest: () => null } }]);
  resize(0, 0); frames.shift()();
  resize(400, 34); frames.shift()();
  assert.deepEqual(c.fits, [false, false, true, false, false], 'width, content and hidden-to-shown transitions still invalidate');
});

test('four-column fit keeps the cached/inline rail reservation without a computed-style read during boot', () => {
  const w = world(), c = w.ctx;
  Object.assign(c, { cardsPhasedLayout: true, railReserveLast: 328, opt: { split: true }, board: null, convow: 0, G: { C: { WIDE: 1600 } },
    getComputedStyle: () => assert.fail('boot must reuse the rail width'),
  });
  for (const [file, name] of [['cards-drag.js', 'readRailReserve'], ['cards-gallery-nav.js', 'canFitFourCol']]) vm.runInContext(fn(file, name), c);
  assert.equal(c.readRailReserve(), 328);
  assert.equal(c.canFitFourCol(2600, false), true);
  assert.equal(c.canFitFourCol(2200, false), false);
  c.root.setAttribute('data-rail-collapsed', 'true');
  assert.equal(c.canFitFourCol(2200, false), true);
  assert.equal(c.canFitFourCol(3000, true), false);
  c.root.removeAttribute('data-rail-collapsed');
  c.root.style.setProperty('--rail-w', '450px');
  assert.equal(c.readRailReserve(), 458);
});

test('textarea fallback prepares text once and coalesces boot measurements before applying height', () => {
  const w = world(), c = w.ctx;
  c.ctext = w.node('ctext'); c.ctext.parentNode = {}; c.ctext.value = 'first';
  c.cmeasure = w.node('measure');
  Object.defineProperty(c.cmeasure, 'offsetHeight', { get() { w.read('composer-height'); return 70; } });
  Object.assign(c, { chl: null, ctextFieldSizing: false, ctextFrame: 0, ctextPhaseQueued: false });
  for (const name of ['prepareCtextMeasure', 'ctextHeight', 'grow']) vm.runInContext(fn('dashboard-composer-input.js', name), c);
  c.grow(); c.ctext.value = 'latest\n'; c.grow();
  assert.equal(w.flushes, 0);
  assert.equal(c.cmeasure.textContent, 'latest\n\u200b');
  c.swapBoot = false; c.wsLayoutFlush();
  assert.equal(c.ctext.style.height, '70px');
  assert.equal(w.log.filter(x => x === 'r:composer-height').length, 1);
  const applied = w.log.indexOf('w:ctext:style:height');
  assert.ok(applied > w.log.indexOf('r:composer-height'));
});

function swapWorld(realScope = false) {
  const w = world(), c = w.ctx, requests = [], messages = [], fallbacks = [], events = [];
  let epoch = 0;
  c.root.setAttribute('data-kind', 'live');
  Object.assign(c, { framed: true, compact: false, worktree: '', mode: 'live', rid: 'old', swapGen: 0, swapping: false, shStaged: false,
    WsShell: { src: m => m.path }, history: { state: {}, replaceState() {} },
    location: { replace: src => fallbacks.push(src), reload: () => fallbacks.push('reload') },
    fetch(url) { return new Promise((resolve, reject) => requests.push({ url, resolve, reject })); },
    sessionAfterPaint: fn => fn(), swapStep: (_op, fn) => fn(),
    saveDraft: () => null, resetSession() { epoch++; c.held = true; events.push('spinner', 'companion-reset'); },
    WsCards: { releaseSessionHold() { c.held = false; events.push('gallery-release'); } },
    sessionCurrent() { const current = epoch; return () => current === epoch; }, sessionAbort: () => null,
    agClearLoading() { events.push('unlock'); }, shPost: (type, msg) => messages.push({ type, ...msg }),
    applySwap(a) { c.WsCards.releaseSessionHold(); events.push('apply:' + a.boot.rid); }, swapShown() { events.push('shown'); },
  });
  const idle = new Map(), listeners = new Map(); let idleID = 0;
  if (realScope) {
    c.doc.addEventListener = (name, fn) => listeners.set(name, fn);
    c.pageHidden = () => !!c.hidden;
    c.requestIdleCallback = fn => { idle.set(++idleID, fn); return idleID; };
    c.cancelIdleCallback = id => idle.delete(id);
    vm.runInContext(asset('dashboard-session-scope.js'), c);
    const reset = c.resetSession;
    c.resetSession = () => { c.sessionEpoch++; c.sessionDispose(); c.sessionRun(c.sessionResetHooks); reset(); };
    c.applySwap = a => { c.currentContent = a.boot.rid; c.WsCards.releaseSessionHold(); events.push('apply:' + a.boot.rid); };
    c.shUnstage = () => { c.shStaged = false; events.push('unstage:' + c.currentContent); };
    c.showRegions = () => events.push('regions:' + c.currentContent);
    c.pauseDocFrames = paused => events.push('pause:' + paused);
    c.mountFramesPaced = () => events.push('mount:' + c.currentContent);
    c.tickTimes = () => {};
    vm.runInContext(fn('dashboard-session-swap.js', 'swapShown'), c);
  }
  vm.runInContext(fs.readFileSync(path.join(__dirname, '../assets/dashboard-cancel-journal.js'), 'utf8'), c);
  for (const name of ['swapStepBegin', 'swapCapable', 'prepareCancelLeave', 'swapSession']) vm.runInContext(fn('dashboard-session-swap.js', name), c);
  const settle = () => new Promise(resolve => setImmediate(resolve));
  const reply = (i, rid) => requests[i].resolve({ ok: true, json: async () => ({ v: 1, kind: 'live', boot: { rid } }) });
  const swap = rid => c.swapSession({ rid, path: '/s/' + rid, hash: '' });
  const frame = () => w.scheduler.tick();
  const flushIdle = () => { const due = [...idle.values()]; idle.clear(); due.forEach(fn => fn()); };
  const wake = () => listeners.get('ws-page-visibility')();
  return { c, requests, messages, fallbacks, events, settle, reply, swap, frame, flushIdle, wake };
}

test('real chained after-paint scheduler reveals current nonempty content after geometry settles', async () => {
  const w = swapWorld(true);
  w.swap('next'); await w.settle(); w.reply(0, 'next'); await w.settle();
  assert.ok(w.c.shStaged);
  assert.ok(!w.events.some(x => x.startsWith('mount:')));
  w.frame(); w.flushIdle();
  assert.ok(!w.events.some(x => x.startsWith('mount:')), 'first frame is not the reveal');
  w.frame();
  assert.ok(!w.events.some(x => x.startsWith('mount:')), 'idle slice follows both paints');
  w.flushIdle();
  assert.equal(w.c.shStaged, false);
  assert.deepEqual(w.events.filter(x => /^(unstage|regions|mount):/.test(x)), ['unstage:next', 'regions:next', 'mount:next']);
});

test('real after-paint reveal survives hidden/wake and pauses between every chained phase', async () => {
  for (const pauseAt of ['before', 'first-frame', 'second-frame', 'idle']) {
    const w = swapWorld(true);
    w.c.hidden = pauseAt === 'before';
    w.swap('next'); await w.settle(); w.reply(0, 'next'); await w.settle();
    if (pauseAt !== 'before') {
      if (pauseAt !== 'first-frame') w.frame();
      if (pauseAt === 'idle') w.frame();
      w.c.hidden = true;
    }
    w.frame(); w.frame(); w.flushIdle();
    assert.ok(w.c.shStaged, pauseAt);
    assert.ok(!w.events.includes('mount:next'), pauseAt);
    w.c.hidden = false; w.wake();
    w.frame(); w.frame(); w.flushIdle();
    assert.equal(w.c.shStaged, false, pauseAt);
    assert.equal(w.events.filter(x => x === 'mount:next').length, 1, pauseAt);
  }
});

test('reset and superseding swap suppress queued stale reveal at both frame and idle boundaries', async () => {
  for (const queuedAt of ['frame', 'idle']) {
    for (const action of ['reset', 'supersede']) {
      const w = swapWorld(true);
      w.swap('first'); await w.settle(); w.reply(0, 'first'); await w.settle();
      if (queuedAt === 'idle') { w.frame(); w.frame(); }
      if (action === 'reset') w.c.resetSession();
      else { w.swap('second'); await w.settle(); }
      w.frame(); w.frame(); w.flushIdle();
      assert.ok(!w.events.includes('mount:first'), queuedAt + ':' + action);
      if (action === 'supersede') {
        w.reply(1, 'second'); await w.settle();
        w.frame(); w.frame(); w.flushIdle();
        assert.deepEqual(w.events.filter(x => x.startsWith('mount:')), ['mount:second']);
      }
    }
  }
});

test('superseded responses never apply or unlock the current swap; loading and companion reset precede fetch', async () => {
  const w = swapWorld();
  w.swap('first'); await w.settle();
  assert.deepEqual(w.events, ['spinner', 'companion-reset']);
  w.swap('second'); await w.settle();
  w.reply(0, 'first'); await w.settle();
  assert.deepEqual(w.messages, []);
  assert.equal(w.c.swapping, true);
  assert.equal(w.c.held, true, 'a superseded response cannot release the newer hold');
  assert.ok(!w.events.includes('unlock'));
  w.reply(1, 'second'); await w.settle();
  assert.deepEqual(w.messages.map(m => [m.ok, m.rid]), [[true, 'second']]);
  assert.ok(w.events.includes('apply:second'));
  assert.ok(!w.events.includes('apply:first'));
  assert.equal(w.c.swapping, false);
  assert.equal(w.c.held, false, 'incoming mount releases the hold');
});

test('HTTP/invalid-fragment/apply errors unlock and fall back; cancellation reloads and ignores a late response', async () => {
  for (const failure of ['HTTP', 'fragment', 'apply', 'abort']) {
    const w = swapWorld();
    if (failure === 'apply') w.c.applySwap = () => { throw new Error('boot'); };
    w.swap('next'); await w.settle();
    if (failure === 'abort') w.requests[0].reject(new Error('AbortError'));
    else if (failure === 'HTTP') w.requests[0].resolve({ ok: false, status: 500 });
    else w.reply(0, failure === 'fragment' ? 'wrong' : 'next');
    await w.settle();
    assert.equal(w.c.swapping, false, failure);
    assert.equal(w.c.held, false, failure + ' releases gallery hold before fallback');
    assert.ok(w.events.includes('unlock'), failure);
    assert.deepEqual(w.fallbacks, ['/s/next']);
    assert.deepEqual(w.messages.map(m => m.ok), [false]);
  }
  const w = swapWorld(); w.swap('next'); await w.settle();
  w.c.swapSession({ rid: '' });
  w.reply(0, 'next'); await w.settle();
  assert.deepEqual(w.fallbacks, ['reload']);
  assert.equal(w.c.held, false, 'empty-RID cancellation releases gallery hold');
  assert.deepEqual(w.messages, []);
  assert.ok(w.events.includes('unlock'));
});

test('an invalidated session releases the hold; a stale pending leave retains the newer hold', async () => {
  const w = swapWorld();
  w.swap('next'); await w.settle();
  w.c.resetSession(); // Invalidate the session without superseding swapGen.
  w.reply(0, 'next'); await w.settle();
  assert.equal(w.c.held, false);
  assert.equal(w.c.swapping, false);
  assert.deepEqual(w.fallbacks, []);

  const next = swapWorld();
  next.swap('first'); await next.settle();
  let done;
  next.c.waitForCancelLeave = () => new Promise(resolve => { done = resolve; });
  next.c.swapSession({ rid: '' });
  next.swap('second'); await next.settle();
  done(); await next.settle();
  assert.equal(next.c.held, true, 'the older cancellation cannot reveal the current shell');
  assert.deepEqual(next.fallbacks, []);
  next.reply(1, 'second'); await next.settle();
  assert.equal(next.c.held, false);
});

test('boot exceptions release both the pane write guard and swap mode', () => {
  const w = world(), c = w.ctx;
  Object.assign(c, { live: true, gmenu: null, worktree: '', cardBoard: null, INPUT_KEY: '', load: () => null,
    setLayout() {}, setInput() { throw new Error('input'); }, SWAP_ROOT: [], streamInputSeedFragment(){}, bindSession() {},
  });
  for (const name of ['swapStepBegin', 'swapStep', 'applySwapContent', 'applySwap']) vm.runInContext(fn('dashboard-session-swap.js', name), c);
  vm.runInContext(fn('dashboard-lifecycle.js', 'bootSession'), c);
  assert.throws(() => c.applySwap({ boot: {} }), /input/);
  assert.equal(c.swapBoot, false);
  assert.equal(c.bootingPanes, false);
});


test('hidden or empty saved conversation returns to FOLLOW and pins when shown', () => {
  for (const hidden of [true, false]) {
    const { h } = scrollWorld(), c = h.context;
    if (hidden) h.hide();
    h.cs.pinPhased();
    h.cs.place(hidden ? h.rows.e8 : h.convo, 24);
    c.swapBoot = false; c.wsLayoutFlush();
    assert.equal(h.mode, 'follow');
    assert.equal(h.attr, 'follow');
    if (hidden) h.show();
    assert.equal(h.top, h.max);
  }
});

test('saved folded or absorbed entry matches synchronous placement and keeps its fallback anchor', () => {
  for (const attr of ['hidden', 'data-turn-absorbed', 'data-wb-folded', 'data-wb-clustered']) {
    const { h } = scrollWorld(), c = h.context;
    h.drag(360); h.hideRow('e8', attr);
    h.cs.place(h.rows.e8, 24);
    c.swapBoot = false; c.wsLayoutFlush();
    assert.equal(h.mode, 'reading');
    assert.equal(h.top, 360, attr + ': unsized target leaves the current view alone');
    h.setH('e0', 120); h.frame();
    assert.equal(h.top, 420, attr + ': later growth compensates from the sized fallback');
    h.replaceRow('e8', 60); h.frame();
    assert.equal(h.top, 480, attr + ': an unhidden reference keeps the sized fallback, not a bogus zero-box offset');
  }
});

test('toolbar refits requested during a multi-frame probe run after commit with the newest width', () => {
  const w = world(), c = w.ctx, toolbar = w.node('toolbar'), face = w.node('face'), row = w.node('row');
  toolbar.firstChild = face; face.firstChild = row;
  let width = 120, commits = 0;
  toolbar.getBoundingClientRect = () => ({ width });
  Object.assign(c, { toolbar, opt: {}, toolbarFit: { probing: false }, stateUI: null, toolbarFitSeq: 0, cardsPhasedLayout: false,
    wsDashboardBooting: true, toolbarContentSig: () => 'counts', readStatePop: () => { commits++; return null; },
    placeStatePop() {}, applyToolbarFit: mode => toolbar.setAttribute('data-toolbar-fit', mode),
    toolbarRowFits() { return width >= 500 || toolbar.getAttribute('data-toolbar-fit') === 'tight'; },
  });
  for (const name of ['fitToolbar', 'fitToolbarPhased']) vm.runInContext(fn('cards-toolbar.js', name), c);
  c.fitToolbarPhased(() => { c.fitToolbar(false); c.fitToolbar(true); });
  c.wsLayoutFlush();
  for (let i = 0; i < 5; i++) w.scheduler.tick();
  assert.equal(commits, 1, 'the full probe consumes invalidations from preparation');
  assert.equal(c.toolbarFit.pending, false);
  commits = 0;
  c.fitToolbarPhased(() => {});
  c.wsLayoutFlush(); // widest failed; compact is prepared for the next frame
  c.fitToolbar(true); // fonts changed during the probe
  width = 600;
  c.fitToolbar(false); // resize must retain the pending force from font load
  assert.equal(c.toolbarFit.pendingForce, true);
  c.wsDashboardBooting = false; // The retained toolbar's pending probe outlives boot.
  for (let i = 0; i < 8; i++) w.scheduler.tick();
  assert.equal(commits, 2, 'pending calls coalesce into one fresh probe');
  assert.equal(toolbar.getAttribute('data-toolbar-fit'), '', 'new wide viewport returns to the widest mode');
  assert.equal(c.toolbarFit.probing, false);
  assert.equal(c.toolbarFit.pending, false);
  assert.equal(c.toolbarFit.width, 600);
  const probes = commits;
  c.wsDashboardBooting = true;
  c.fitToolbarPhased(() => {});
  c.fitToolbar(false); // The toolbar's own ResizeObserver fires during fitting.
  c.wsDashboardBooting = false;
  for (let i = 0; i < 8; i++) w.scheduler.tick();
  assert.equal(commits, probes + 2, 'one fit plus one cache read, with no repeated widest-mode probe');
  assert.equal(c.toolbarFit.probing, false);
  assert.equal(c.toolbarFit.pending, false);
  c.fitToolbarPhased(() => {});
  c.fitToolbar(false);
  c.wsLayoutFlush(); // Commit the probe; its pending cache read is next.
  c.wsWritePhase(() => { width = 700; c.fitToolbar(true); });
  c.wsLayoutFlush(); // This write runs after the cache read and before its commit.
  for (let i = 0; i < 8; i++) w.scheduler.tick();
  assert.equal(c.toolbarFit.width, 700, 'a forced request between cache read and commit is consumed');
  assert.equal(c.toolbarFit.probing, false);
  assert.equal(c.toolbarFit.pending, false);
});

test('reset drops a queued board settle so the next board can schedule its own', () => {
  const w = world(), c = w.ctx;
  c.wsReadPhase(() => assert.fail('old read'));
  c.wsWritePhase(() => assert.fail('old settle'));
  c.lpReset(); c.wsLayoutFlush();
  let settled = false;
  c.wsWritePhase(() => { settled = true; }); c.wsLayoutFlush();
  assert.equal(settled, true, 'the next board can schedule a settle');
});

test('BoardViewport flush writes scrollTop once in APPLY with zero post-write geometry reads', () => {
  const w = world(), c = w.ctx;
  const col = w.node('bcol'), board = w.node('r-board');
  board.parentNode = col; col.clientHeight = 600; col.clientWidth = 800;
  col.classList.contains = name => name === 'bcol';
  col.getBoundingClientRect = () => { w.read('bcol:rect'); return { top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600 }; };
  board.getBoundingClientRect = () => { w.read('board:rect'); return { top: 0, bottom: 1200, left: 0, right: 800, width: 800, height: 1200 }; };
  // Real topic shape (a .tophead plus body) on a board taller than the band, so
  // PUBLISH reaches the dial sync and virtualReconcile's off-band collapse.
  const topics = Array.from({ length: 24 }, (_, i) => {
    const t = w.node('t' + i), head = w.node('h' + i), body = w.node('b' + i);
    t.tagName = 'SECTION'; t.nodeType = head.nodeType = body.nodeType = 1; t.setAttribute('data-topic', 't' + i); t.classList = { contains: k => k === 'topic', add() {}, remove() {} };
    head.classList = body.classList = { contains: () => false, add() {}, remove() {} };
    t.childNodes = [head, body]; head.parentNode = body.parentNode = t;
    body.outerHTML = '<div class="tbody"></div>'; // collapse caches bodies as HTML
    t.querySelector = s => (s === ':scope > .tophead' && t.childNodes.includes(head) ? head : null); t.querySelectorAll = () => []; t.closest = () => null;
    t.removeChild = ch => { t.childNodes.splice(t.childNodes.indexOf(ch), 1); ch.parentNode = null; w.write(t.id + ':removeChild'); return ch; };
    t.offsetHeight = 320; t.parentNode = board; board.children.push(t); return t;
  });
  const dial = [];
  Object.assign(c, {
    location: { pathname: '/s/test', search: '' }, topicKey: n => n && n.getAttribute && n.getAttribute('data-topic'),
    getComputedStyle: () => { w.read('bcol:style'); return { overflowY: 'auto', paddingTop: '0px' }; },
    doc: { hidden: false, body: w.node('body'), elementsFromPoint: () => [], documentElement: w.node('root'), createElement: tag => w.node(tag) },
    Map, Set, WeakMap, boardDialScroll: at => dial.push(at),
  });
  for (const f of ['dashboard-board-virtual.js', 'dashboard-board-gesture.js', 'dashboard-board-free-canvas.js', 'dashboard-board-scroll.js', 'dashboard-board-anchor.js']) {
    vm.runInContext(readAssetSource('wsdashboard', f), c);
  }
  c.BoardViewport.bind(col);
  c.BoardViewport.select(topics[3], { smooth: false });
  assert.equal(c.BoardViewport.free(), false, 'mounting selection waits for the boot layout pass');
  c.swapBoot = false;
  c.wsLayoutFlush();
  const lastWrite = w.log.findLastIndex(x => x.startsWith('w:'));
  assert.equal(w.log.filter(x => x === 'w:bcol:scrollTop').length, 1, 'APPLY writes scrollTop once');
  assert.ok(w.log.slice(lastWrite + 1).every(x => !x.startsWith('r:')), 'zero geometry reads after APPLY writes');
  assert.equal(c.BoardViewport.free(), true, 'the board is in free mode, so PUBLISH runs its free branch');
  assert.ok(dial.length > 0 && dial.every(Number.isFinite), 'PUBLISH syncs the dial: ' + dial);
  const collapsed = topics.filter(t => t.hasAttribute('data-wb-virtual'));
  assert.ok(collapsed.length > 0 && collapsed.every(t => !c.BoardViewport.mountedSet().has(t)), 'PUBLISH collapses off-band topics only');
  assert.ok(collapsed.every(t => t.childNodes.length === 1 && t.querySelector(':scope > .tophead')), 'collapse keeps each head');
});

test('initial module failure releases boot flags and flushes pending work on its first frame', () => {
  const c = { document: { documentElement: {} } }, frames = [];
  c.window = c; c.requestAnimationFrame = f => frames.push(f);
  vm.createContext(c);
  const source = dashboardHead();
  const setup = source.slice(source.indexOf('  var doc ='), source.indexOf('  // HTTP and stream failures'));
  assert.throws(() => vm.runInContext(setup + '; throw new Error("later module");', c), /later module/);
  assert.equal(c.swapBoot, true);
  let flushed = 0; c.wsLayoutFlush = () => flushed++;
  frames.shift()();
  assert.equal(c.swapBoot, false); assert.equal(c.wsDashboardBooting, false); assert.equal(flushed, 1);
});


function toolbarWorld() {
  const w = world(), c = w.ctx, toolbar = w.node('toolbar'), face = w.node('face'), row = w.node('row');
  toolbar.firstChild = face; face.firstChild = row;
  Object.assign(c, { toolbar, opt: {}, toolbarFit: { probing: false }, stateUI: null, toolbarFitSeq: 0, cardsPhasedLayout: false,
    wsDashboardBooting: false, toolbarContentSig: () => 'counts', readStatePop: () => null, placeStatePop() {},
    applyToolbarFit: mode => toolbar.setAttribute('data-toolbar-fit', mode),
    toolbarRowFits() { w.read('fit'); return toolbar.getAttribute('data-toolbar-fit') === 'compact'; },
  });
  for (const name of ['fitToolbar', 'fitToolbarPhased']) vm.runInContext(fn('cards-toolbar.js', name), c);
  return w;
}

test('post-boot audit and observer toolbar invalidations share reads and reuse the settled cache', () => {
  const w = toolbarWorld(), c = w.ctx;
  let queued = 0;
  const readPhase = c.window.wsReadPhase;
  c.window.wsReadPhase = (...args) => { queued++; return readPhase(...args); };
  w.write('audit-mount');
  const before = w.log.length;
  c.fitToolbar(true); c.fitToolbar(false); c.fitToolbar(true);
  assert.equal(w.log.length, before, 'invalidations neither measure nor prepare modes inline');
  assert.equal(queued, 1, 'three invalidations queue only one toolbar read');
  c.wsReadPhase(() => w.read('peer')); c.wsWritePhase(() => w.write('peer'));
  c.wsLayoutFlush();
  assert.equal(w.flushes, 1);
  assert.ok(w.log.indexOf('r:peer') < w.log.indexOf('w:toolbar:data-toolbar-fit'));
  for (let i = 0; i < 6; i++) w.scheduler.tick();
  assert.equal(c.toolbarFit.probing, false);
  assert.equal(c.toolbar.getAttribute('data-toolbar-fit'), 'compact');
  const modes = w.log.filter(x => x === 'w:toolbar:data-toolbar-fit').length;
  c.fitToolbar(false); c.fitToolbar(false); c.wsLayoutFlush();
  assert.equal(w.log.filter(x => x === 'w:toolbar:data-toolbar-fit').length, modes, 'own resize uses cache without resetting widest mode');
  assert.equal(c.toolbarFit.probing, false);
  assert.equal(w.scheduler.frames.size, 0, 'unchanged notifications settle without a probe loop');
});

test('post-boot toolbar callbacks cannot cross teardown and standalone fitting uses the scheduler', () => {
  const w = toolbarWorld(), c = w.ctx;
  c.fitToolbar(true);
  c.opt = null; c.toolbarFitSeq++; // cards-mount off() invalidates retained outer callbacks.
  c.lpReset(); c.wsLayoutFlush();
  assert.equal(w.log.length, 0, 'the kept old read has no effects after teardown');
  c.opt = {}; c.toolbarFit = { probing: false }; c.fitToolbar(true);
  for (let i = 0; i < 6; i++) w.scheduler.tick();
  assert.equal(c.toolbarFit.probing, false, 'a fresh mount can fit');

  const before = w.log.length;
  c.fitToolbar(true);
  assert.equal(w.log.length, before, 'standalone invalidations also wait for the scheduler');
  for (let i = 0; i < 6; i++) w.scheduler.tick();
  assert.ok(w.log.slice(before).includes('r:toolbar:rect'));
  assert.equal(c.toolbar.getAttribute('data-toolbar-fit'), 'compact');
});

test('synchronous FOLLOW restore during boot retains phased reads and writes', () => {
  const { h, log } = scrollWorld();
  const tok = h.cs.captureAnchor();
  h.cs.restoreAnchor(tok, true);
  assert.deepEqual(log, []);
  h.context.swapBoot = false; h.context.wsLayoutFlush();
  assert.equal(h.top, h.max);
  assert.equal(log.filter(x => x === 'write').length, 1);
  assert.ok(log.slice(log.indexOf('write')).every(x => x === 'write'));
});

function filterFocusWorld(initialMode = 'dropdown') {
  const w = world(), c = w.ctx, toolbar = w.node('toolbar'), face = w.node('face'), row = w.node('row');
  toolbar.firstChild = face; face.firstChild = row;
  const focusLog = [];
  function el(id, parent = null) {
    const n = w.node(id);
    n.parentNode = parent;
    n.hidden = false;
    n.rendered = true;
    n.closest = sel => {
      if (sel !== '[hidden]') return null;
      for (let p = n; p; p = p.parentNode) if (p.hidden) return p;
      return null;
    };
    n.getClientRects = () => (n.rendered && !n.closest('[hidden]') && n.isConnected ? [1] : []);
    n.focus = opts => { focusLog.push({ id, opts }); c.doc.activeElement = n; };
    return n;
  }
  const root = el('state-root'), inline = el('state-inline', root), trigger = el('state-trigger', root), pop = el('state-pop', root);
  const outside = el('outside-btn');
  const inlineRadios = {
    discussing: el('inline-discussing', inline),
    waiting: el('inline-waiting', inline),
    implementing: el('inline-implementing', inline),
  };
  const popOptions = {
    discussing: el('opt-discussing', pop),
    waiting: el('opt-waiting', pop),
    implementing: el('opt-implementing', pop),
  };
  inline.querySelector = sel => {
    const m = sel.match(/^\[data-filter="([^"]+)"\]$/);
    return m ? inlineRadios[m[1]] || null : null;
  };
  let targetMode = initialMode, closes = 0;
  const stateUI = {
    root, inline, trigger, pop,
    close(back) {
      closes++;
      pop.hidden = true;
      if (back) trigger.focus({ preventScroll: true });
    },
  };
  function syncVisibility(mode) {
    const narrow = mode === 'dropdown' || mode === 'tight';
    inline.hidden = narrow;
    trigger.hidden = !narrow;
    // Simulate real browser blur when hiding an ancestor of activeElement.
    const a = c.doc.activeElement;
    if (a && a !== c.doc.body && a.closest && a.closest('[hidden]')) c.doc.activeElement = c.doc.body;
  }
  c.doc.activeElement = c.doc.body;
  syncVisibility(initialMode);
  if (initialMode) toolbar.setAttribute('data-toolbar-fit', initialMode);
  Object.assign(c, {
    toolbar, opt: {}, stateUI, stateFilter: 'discussing', toolbarFitSeq: 0, cardsPhasedLayout: false,
    wsDashboardBooting: false,
    toolbarFit: { probing: false, pending: false, pendingForce: false, modes: ['', 'compact', 'dropdown', 'tight'], width: 500, actsWidth: 0, contentSig: 'c|discussing' },
    toolbarContentSig: () => (inline.hidden ? 'c|' + c.stateFilter : 'c'),
    readStatePop: () => null, placeStatePop() {},
    applyToolbarFit(mode) {
      if (mode) toolbar.setAttribute('data-toolbar-fit', mode);
      else toolbar.removeAttribute('data-toolbar-fit');
      syncVisibility(mode);
    },
    toolbarRowFits() { return (toolbar.getAttribute('data-toolbar-fit') || '') === targetMode; },
  });
  for (const name of ['fitToolbar', 'fitToolbarPhased']) vm.runInContext(fn('cards-toolbar.js', name), c);
  return {
    w, c, toolbar, stateUI, inlineRadios, popOptions, outside, focusLog,
    setTargetMode(m) { targetMode = m; },
    get closes() { return closes; },
    drain() { for (let i = 0; i < 12 && w.scheduler.frames.size > 0; i++) w.scheduler.tick(); },
  };
}

test('fitToolbarPhased keeps focus on a newly focused option during a same-mode refit', () => {
  const f = filterFocusWorld('dropdown');
  f.stateUI.pop.hidden = false;
  f.c.doc.activeElement = f.popOptions.discussing;
  f.c.fitToolbarPhased(() => {});
  // Move focus to the next option before the multi-frame probe finishes.
  f.c.stateFilter = 'waiting';
  f.c.doc.activeElement = f.popOptions.waiting;
  f.drain();
  assert.equal(f.c.doc.activeElement, f.popOptions.waiting);
  assert.deepEqual(f.focusLog, [], 'same-mode refit must not steal focus back to discussing');
});

test('fitToolbarPhased restores focus in same-mode only when fitting lost it to body, disconnected, or unrendered', () => {
  // 1. Trigger blurred to body during wide probe -> restored to trigger.
  const f = filterFocusWorld('dropdown');
  f.stateUI.pop.hidden = true;
  f.c.doc.activeElement = f.stateUI.trigger;
  f.c.fitToolbarPhased(() => {});
  assert.equal(f.c.doc.activeElement, f.c.doc.body, 'wide probe hides trigger and blurs focus');
  f.drain();
  assert.equal(f.c.doc.activeElement, f.stateUI.trigger, 'same-mode refit restores lost trigger focus');
  assert.equal(f.focusLog.length, 1);

  // 2. Active element unrendered (0 client rects) -> counts as lost and restores trigger.
  const f2 = filterFocusWorld('dropdown');
  f2.stateUI.pop.hidden = true;
  f2.c.doc.activeElement = f2.stateUI.trigger;
  f2.c.fitToolbarPhased(() => {});
  f2.outside.rendered = false;
  f2.c.doc.activeElement = f2.outside;
  f2.drain();
  assert.equal(f2.c.doc.activeElement, f2.stateUI.trigger, 'unrendered activeElement counts as lost focus');

  // 3. Popover closed during probe -> hidden earlier option must not be refocused.
  const f3 = filterFocusWorld('dropdown');
  f3.stateUI.pop.hidden = false;
  f3.c.doc.activeElement = f3.popOptions.discussing;
  f3.c.fitToolbarPhased(() => {});
  f3.stateUI.pop.hidden = true;
  f3.c.doc.activeElement = f3.c.doc.body;
  f3.drain();
  assert.equal(f3.c.doc.activeElement, f3.c.doc.body, 'hidden option is never refocused');
  assert.deepEqual(f3.focusLog, []);
});

test('fitToolbarPhased transfers focus across mode switches when in filter or lost, and never steals outside focus', () => {
  // Wide -> narrow with focus in inline radio (blurred to body when inline hides) -> transfers to trigger.
  const w2n = filterFocusWorld('');
  w2n.c.doc.activeElement = w2n.inlineRadios.discussing;
  w2n.setTargetMode('dropdown');
  w2n.c.fitToolbarPhased(() => {});
  w2n.drain();
  assert.equal(w2n.c.doc.activeElement, w2n.stateUI.trigger, 'wide-to-narrow transfers focus to trigger');

  // Narrow -> wide with open popover option focused -> closes popover and transfers to checked inline radio.
  const n2w = filterFocusWorld('dropdown');
  n2w.stateUI.pop.hidden = false;
  n2w.c.stateFilter = 'waiting';
  n2w.c.doc.activeElement = n2w.popOptions.waiting;
  n2w.setTargetMode('');
  n2w.c.fitToolbarPhased(() => {});
  n2w.drain();
  assert.equal(n2w.stateUI.pop.hidden, true);
  assert.equal(n2w.c.doc.activeElement, n2w.inlineRadios.waiting, 'narrow-to-wide transfers focus to checked inline radio');

  // Narrow -> wide when focus moved outside filter during probe -> leaves outside element focused.
  const stealN2W = filterFocusWorld('dropdown');
  stealN2W.stateUI.pop.hidden = false;
  stealN2W.c.doc.activeElement = stealN2W.popOptions.discussing;
  stealN2W.setTargetMode('');
  stealN2W.c.fitToolbarPhased(() => {});
  stealN2W.c.doc.activeElement = stealN2W.outside;
  stealN2W.drain();
  assert.equal(stealN2W.stateUI.pop.hidden, true);
  assert.equal(stealN2W.c.doc.activeElement, stealN2W.outside, 'narrow-to-wide must not steal focus moved outside filter');
  assert.deepEqual(stealN2W.focusLog, []);

  // Wide -> narrow when focus moved outside filter during probe -> leaves outside element focused.
  const stealW2N = filterFocusWorld('');
  stealW2N.c.doc.activeElement = stealW2N.inlineRadios.discussing;
  stealW2N.setTargetMode('dropdown');
  stealW2N.c.fitToolbarPhased(() => {});
  stealW2N.c.doc.activeElement = stealW2N.outside;
  stealW2N.drain();
  assert.equal(stealW2N.c.doc.activeElement, stealW2N.outside, 'wide-to-narrow must not steal focus moved outside filter');
  assert.deepEqual(stealW2N.focusLog, []);
});

test('pendingRefit replacing a probe never restores a stale earlier active option', () => {
  const f = filterFocusWorld('dropdown');
  f.stateUI.pop.hidden = false;
  f.c.doc.activeElement = f.popOptions.discussing;
  // First selectFilter triggers fitToolbar(false) before moving focus to waiting.
  f.c.stateFilter = 'waiting';
  f.c.fitToolbar(false);
  f.c.doc.activeElement = f.popOptions.waiting;
  // Frame 1: pendingRefit sees changed sig and launches fitToolbarPhased(() => {}).
  f.w.scheduler.tick();
  assert.equal(f.c.toolbarFit.probing, true);
  // While that probe runs, a second ArrowDown moves to implementing and queues another refit.
  f.c.stateFilter = 'implementing';
  f.c.fitToolbar(false);
  f.c.doc.activeElement = f.popOptions.implementing;
  f.drain();
  assert.equal(f.c.toolbarFit.probing, false);
  assert.equal(f.c.toolbarFit.pending, false);
  assert.equal(f.c.doc.activeElement, f.popOptions.implementing);
  assert.deepEqual(f.focusLog, [], 'neither discussing nor waiting may be restored over implementing');
});

test('restoreSessionBoard batches all reads across records before any writes and placeSessionScroll splits read/write phases', () => {
  const order = [];
  const reads = [], writes = [];
  const makePanel = key => ({
    key,
    isConnected: true,
    getBoundingClientRect() { order.push('read:panel:' + key); return { top: 20, height: 0 }; },
  });
  const p1 = makePanel('p1'), p2 = makePanel('p2');
  const t1 = { key: 't1', panels: [p1], isConnected: true };
  const t2 = { key: 't2', panels: [p2], isConnected: true };
  const scroller = {
    id: 'bcol',
    wbScrollOwner: true,
    isConnected: true,
    clientTop: 2,
    scrollTop: 50,
    firstElementChild: { isConnected: true, getBoundingClientRect() { order.push('read:ref'); return { top: 100 }; } },
    getBoundingClientRect() { order.push('read:scroller'); return { top: 10 }; },
  };
  const c = {
    Number, Array,
    doc: { scrollingElement: { id: 'doc', isConnected: true } },
    $: () => scroller,
    visible: el => { order.push('read:visible:' + el.id); return true; },
    boardBoxes: () => [{}],
    q: () => [t1, t2],
    topicKey: n => n.key,
    boardLivePanels: n => n.panels,
    boardPanelKey: p => p.key,
    wsReadPhase: fn => reads.push(fn),
    wsWritePhase: fn => writes.push(fn),
    window: {
      WsCards: { unfoldTopic() {} },
      wbHistory: {
        keeping: () => false,
        loadTarget(_box, key) { order.push('write:load:' + key); return { key }; },
        place(n, opts) { order.push('write:place:' + (n.key || 'ref') + ':' + (opts.readingOffset ?? opts.offset)); },
      },
    },
  };
  vm.createContext(c);
  vm.runInContext(fn('dashboard-session-view.js', 'placeSessionScroll') + '\n' + fn('dashboard-session-view.js', 'restoreSessionBoard'), c);
  c.restoreSessionBoard([
    { scroller: 'bcol', topic: 't1', key: 'p1', offset: 12, top: 0 },
    { scroller: 'bcol', topic: 't2', key: 'p2', offset: 34, top: 0 },
  ]);
  assert.equal(order.length, 0, 'restoreSessionBoard defers reads to wsReadPhase');
  assert.equal(reads.length, 1);
  reads.shift()();
  assert.ok(order.every(x => x.startsWith('read:')), 'all reads run before any write: ' + order.join(','));
  assert.equal(writes.length, 1);
  writes.shift()();
  const lastRead = order.findLastIndex(x => x.startsWith('read:'));
  const firstWrite = order.findIndex(x => x.startsWith('write:'));
  assert.ok(firstWrite > lastRead, 'all writes follow all reads: ' + order.join(','));
  assert.deepEqual(order.slice(firstWrite), ['write:load:p1', 'write:place:p1:12', 'write:load:p2', 'write:place:p2:34']);

  // placeSessionScroll splits read/write phases when el.wbScrollOwner is set.
  order.length = 0;
  c.placeSessionScroll(scroller, 20);
  assert.equal(order.length, 0);
  reads.shift()();
  assert.deepEqual(order, ['read:scroller', 'read:ref']);
  writes.shift()();
  assert.deepEqual(order, ['read:scroller', 'read:ref', 'write:place:ref:118']);
});
