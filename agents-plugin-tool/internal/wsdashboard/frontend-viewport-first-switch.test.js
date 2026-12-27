// Priority #2 CPU reduction, Phase A: a warm session switch pays for the
// visible viewport only. One coalesced board reveal, viewport-band frame
// mounting and unpausing, no layout reads inside the switch burst (companion
// stage, relay), cached time formatters, and no emulator in a hidden pane.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const { installDocumentFragments } = require('./testdata/document-fragments.cjs');

const dashSrc = readAssetSource('wsdashboard', 'dashboard.js');
const framesSrc = readAssetSource('wsdashboard', 'dashboard-frames.js');
const revealSrc = readAssetSource('wsdashboard', 'dashboard-board-reveal.js');
const virtualSrc = readAssetSource('wsdashboard', 'dashboard-board-virtual.js');
const termSrc = readAssetSource('wsdashboard', 'terminal.js');
const bridgeSrc = readAssetSource('wsdashboard', 'dashboard-shell-bridge.js');
// The reveal fragment shares the controller's dirty-flag table from gesture.js.
const vpDirtySrc = readAssetSource('wsdashboard', 'dashboard-board-gesture.js').match(/^var VP_DIRTY = [^;]+;$/m)[0];
const asset = name => fs.readFileSync(path.join(__dirname, 'assets', name), 'utf8');

function extractFunc(source, name, indent = '  ') {
  const re = new RegExp('\\n' + indent + 'function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n' + indent + 'function ' + name + '\\([\\s\\S]*?\\n' + indent + '\\}\\n');
  const m = source.match(re);
  assert.ok(m, 'missing function ' + name);
  return m[0];
}

// --- 1. one coalesced reveal per shown:true ----------------------------------
function revealCtx() {
  const rafs = [], docH = {};
  const calls = { invalidate: [] };
  const col = { clientHeight: 700, clientWidth: 900 };
  const ctx = {
    calls, rafs, docH, col,
    doc: { hidden: false, documentElement: { hasAttribute: () => false }, addEventListener: (t, f) => { (docH[t] ||= []).push(f); } },
    shHidden: false,
    $: id => (id === 'bcol' ? col : null),
    BoardViewport: { invalidate: (f, s) => calls.invalidate.push({ f, s }) },
    requestAnimationFrame: fn => { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame: id => { rafs[id - 1] = null; },
    flush() { for (let i = 0; i < 10 && rafs.some(Boolean); i++) rafs.splice(0).forEach(f => f && f()); },
  };
  ctx.window = { addEventListener() {} };
  vm.createContext(ctx);
  vm.runInContext(vpDirtySrc + '\n' + revealSrc + '\nboardRevealInit();', ctx);
  return ctx;
}

test('shown:true coalesces to one BoardViewport.invalidate in a rAF after style writes', () => {
  const ctx = revealCtx();
  // The shown handler: syncPageVisibility emits ws-page-visibility, then boardRevealSchedule().
  ctx.docH['ws-page-visibility'].forEach(f => f());
  assert.equal(ctx.calls.invalidate.length, 0, 'no viewport work inside syncPageVisibility / the event');
  vm.runInContext('boardRevealSchedule();', ctx);
  assert.equal(ctx.calls.invalidate.length, 0, 'scheduling reads nothing');
  assert.equal(ctx.rafs.filter(Boolean).length, 1, 'the event and the explicit schedule merge into one pending pass');
  ctx.flush();
  assert.equal(ctx.calls.invalidate.length, 1, 'exactly one coalesced invalidate');
  // Repeated edges inside one burst still coalesce.
  for (let i = 0; i < 4; i++) ctx.docH['ws-page-visibility'].forEach(f => f());
  vm.runInContext('boardRevealSchedule();', ctx);
  ctx.flush();
  assert.equal(ctx.calls.invalidate.length, 2);
});

test('a hidden edge schedules nothing, and a pass landing hidden is dropped', () => {
  const ctx = revealCtx();
  ctx.shHidden = true;
  ctx.docH['ws-page-visibility'].forEach(f => f());
  assert.equal(ctx.rafs.length, 0);
  ctx.shHidden = false;
  ctx.docH['ws-page-visibility'].forEach(f => f());
  ctx.shHidden = true;
  ctx.flush();
  assert.equal(ctx.calls.invalidate.length, 0);
});

test('the pinned shown:true anchor survives and syncPageVisibility reads no layout itself', () => {
  assert.ok(bridgeSrc.includes('shHidden = false;\n        if (window.WsWebNative) window.WsWebNative.frameHidden(false);\n        syncPageVisibility();'), 'pinned shown handler text');
  const body = extractFunc(dashSrc, 'syncPageVisibility');
  assert.ok(!/boardReveal|getComputedStyle|clientHeight|getBoundingClientRect/.test(body), 'syncPageVisibility only toggles the attribute and dispatches');
  assert.ok(revealSrc.includes('doc.addEventListener("ws-page-visibility", boardRevealVisible)'));
  assert.ok(!revealSrc.includes('addEventListener("ws-page-visibility", boardRevealNow)'));
});

// --- 2. viewport-band frames --------------------------------------------------
function framesCtx(opts = {}) {
  const posts = [], bands = [], mounted = [];
  const mkTopic = (name, near) => ({
    name, wbNear: near, isConnected: true,
    matches: () => false,
    getAttribute: k => (k === 'data-topic' ? name : null),
    hasAttribute: () => false,
  });
  const mkFrame = (topic, id) => ({
    id, wbParked: false,
    // A mounted frame: frameOwnNear keeps it, so only the topic band decides.
    tagName: 'IFRAME', hasAttribute: k => k === 'data-srcdoc',
    parentNode: { closest: () => topic },
    posted: [],
  });
  const ctx = {
    // This fixture isolates band dispatch; the cap permits every mount.
    frameCapBand() {},
    posts, bands, mounted, shHidden: false, topicNear: {}, NEAR: '100% 0px',
    mountTimer: 0, mountList: [], mountTask: false, mountGen: 0, frameSizeFrame: 0, frameSizes: new Map(), clearTimeout() {}, cancelAnimationFrame() {},
    frameInOverviewPreview: () => false,
    root: { hasAttribute: () => false },
    window: {
      wbHistory: { bands: true, watch: () => 1 },
      WsBoardVirtual: { isNear: (t, slots) => !!(opts.isNear && opts.isNear(t, slots)) },
    },
    bandTopic: t => { bands.push(t.name); },
    convoFrame: () => false,
    mountFramesPaced: t => { mounted.push(t.name); },
    unmountFrames: () => {},
    frameReveal: () => {},
    postDoc: (f, m) => { posts.push([f.id, m.wbDoc, m.paused]); },
    frameList: [],
    q: sel => (sel === 'iframe.doc-frame[data-srcdoc]' || sel === 'iframe.doc-frame' ? ctx.frameList.slice() : []),
    mkTopic, mkFrame,
  };
  vm.createContext(ctx);
  const code = ['syncMockupFrames', 'frameNear', 'frameOwnNear', 'pauseDocFrames', 'wakeFrames', 'topicProject', 'topicBand', 'boardBands'].map(n => extractFunc(framesSrc, n)).join('');
  vm.runInContext(code, ctx);
  return ctx;
}

test('pauseDocFrames(false) sizes and unpauses only frames in the NEAR band; the rest stay parked', () => {
  const ctx = framesCtx();
  const nearT = ctx.mkTopic('near', true), farT = ctx.mkTopic('far', false), unseenT = ctx.mkTopic('unseen', undefined);
  const a = ctx.mkFrame(nearT, 'a'), b = ctx.mkFrame(farT, 'b'), c = ctx.mkFrame(unseenT, 'c');
  ctx.frameList = [a, b, c];
  ctx.pauseDocFrames(true);
  assert.deepEqual(ctx.posts.splice(0).map(p => p.join(':')), ['a:pause:true', 'b:pause:true', 'c:pause:true']);
  assert.ok([a, b, c].every(f => f.wbParked), 'every hidden frame is parked');
  ctx.pauseDocFrames(false);
  assert.deepEqual(ctx.posts.splice(0).map(p => p.join(':')), ['a:pause:false', 'a:size:'], 'only the NEAR frame is unpaused and sized');
  assert.equal(a.wbParked, false);
  assert.equal(b.wbParked, true);
  assert.equal(c.wbParked, true);
});

test('a never-paused frame not near at the first show is parked, so its topic coming near still sizes it', () => {
  const ctx = framesCtx();
  const t = ctx.mkTopic('t', undefined), f = ctx.mkFrame(t, 'f');
  ctx.frameList = [f];
  ctx.pauseDocFrames(false);
  assert.deepEqual(ctx.posts, [], 'no size request while it is far');
  assert.equal(f.wbParked, true, 'marked for the lazy wake, not forgotten');
  ctx.topicBand(t, { rect: { width: 1, height: 1 }, visible: true }, true);
  assert.deepEqual(ctx.posts.map(p => p.join(':')), ['f:pause:false', 'f:size:']);
});

test('a parked frame wakes when its topic reports visible in the NEAR band, and not for far reports or while hidden', () => {
  const ctx = framesCtx();
  const t = ctx.mkTopic('t', false), f = ctx.mkFrame(t, 'f');
  f.wbParked = true;
  ctx.frameList = [f];
  const rect = { width: 100, height: 100 };
  ctx.topicBand(t, { rect, visible: true }, false);
  assert.equal(ctx.posts.length, 0, 'a FAR report never wakes');
  ctx.shHidden = true;
  ctx.topicBand(t, { rect, visible: true }, true);
  assert.equal(ctx.posts.length, 0, 'nothing wakes while the page is hidden');
  ctx.shHidden = false;
  ctx.topicBand(t, { rect, visible: false }, true);
  assert.equal(ctx.posts.length, 0, 'near-but-not-visible report does not wake');
  ctx.mounted.length = 0;
  ctx.topicBand(t, { rect, visible: true }, true);
  assert.deepEqual(ctx.posts.map(p => p.join(':')), ['f:pause:false', 'f:size:']);
  assert.equal(f.wbParked, false);
  assert.deepEqual(ctx.mounted, ['t'], 'the near topic still mounts its placeholders');
  ctx.topicBand(t, { rect, visible: true }, true);
  assert.equal(ctx.posts.length, 2, 'an awake frame is not told twice');
});

test('frameNear: the free-canvas window is not near; only the band and anchor +-2 are', () => {
  const seen = [];
  const ctx = framesCtx({ isNear: (t, slots) => { seen.push(slots); return t.name === 'anchorNeighbor' && slots === 2; } });
  const far = ctx.mkTopic('windowOnly', false), near = ctx.mkTopic('banded', true), nb = ctx.mkTopic('anchorNeighbor', false);
  assert.equal(ctx.frameNear(ctx.mkFrame(far, 'x')), false, 'a topic inside the 7-17 topic window but outside the band is not near');
  assert.equal(ctx.frameNear(ctx.mkFrame(near, 'y')), true);
  assert.equal(ctx.frameNear(ctx.mkFrame(nb, 'z')), true, 'the anchor card neighbor stays near');
  assert.ok(seen.every(s => s === 2), 'frameNear always asks the tight anchor +-2 window, never the free-canvas one');
  const max = ctx.mkTopic('max', false); max.matches = () => true;
  assert.equal(ctx.frameNear(ctx.mkFrame(max, 'm')), true, 'maximized / overview-live topics keep their frames');
});

// --- 3. virtualIsNearNode / unbounded hydration -------------------------------
function virtualCtx(over = {}) {
  const list = Array.from({ length: 20 }, (_, i) => ({ i, hasAttribute: () => false }));
  // A flow board by default; tests flip `free` to hand the window to the controller.
  const mounted = new Set();
  const ctx = {
    list, mounted, free: false, boardLedger: null,
    BoardViewport: {
      free: () => ctx.free,
      isNear: (n, slots) => (typeof slots === 'number' ? Math.abs(n.i - 10) <= slots : mounted.has(n)),
    },
    anchorSized: { bounded: false },
    virtualNearSlots: 2,
    anchorCards: () => list,
    anchorCache: null,
    anchorCurrent: () => list[10],
    virtualIsItemExempt: () => false,
    virtualDescribeFlags: () => ({}),
    ...over,
  };
  vm.createContext(ctx);
  vm.runInContext(extractFunc(virtualSrc, 'virtualExcluded') + extractFunc(virtualSrc, 'virtualIsNearNode'), ctx);
  return ctx;
}

test('virtualIsNearNode never answers true for every topic when #bcol is unbounded or unmeasured', () => {
  const ctx = virtualCtx();
  const near = ctx.list.filter(s => ctx.virtualIsNearNode(s));
  assert.deepEqual(near.map(s => s.i), [8, 9, 10, 11, 12], 'unbounded: anchor +-2 only');
  assert.equal(ctx.virtualIsNearNode(ctx.list[0]), false);
  assert.equal(ctx.virtualIsNearNode(ctx.list[19]), false);
  ctx.virtualNearSlots = 1;
  assert.equal(ctx.list.filter(s => ctx.virtualIsNearNode(s)).length, 3, 'a smaller window is respected');
  assert.equal(ctx.virtualIsNearNode(null), true, 'a missing node stays permissive');
});

test('virtualIsNearNode keeps the bounded window and exemptions; a free board asks the controller mount set', () => {
  const ctx = virtualCtx({ virtualNearSlots: 5, anchorSized: { bounded: true } });
  assert.equal(ctx.virtualIsNearNode(ctx.list[15]), true);
  assert.equal(ctx.virtualIsNearNode(ctx.list[16]), false);
  ctx.free = true;
  ctx.mounted.add(ctx.list[0]);
  assert.equal(ctx.virtualIsNearNode(ctx.list[0]), true, 'a free board keeps its mounted cards near');
  assert.equal(ctx.virtualIsNearNode(ctx.list[1]), false, 'an unmounted card is not near');
  assert.equal(ctx.virtualIsNearNode(ctx.list[0], 1), false, 'a tight query ignores the mount set');
  assert.equal(ctx.virtualIsNearNode(ctx.list[11], 1), true);
  assert.equal(ctx.virtualIsNearNode(ctx.list[12], 1), false);
  ctx.virtualIsItemExempt = () => true;
  assert.equal(ctx.virtualIsNearNode(ctx.list[1]), true, 'an exempt item (open ask) stays hydrated when bounded');
  assert.equal(ctx.virtualIsNearNode(ctx.list[1], 1), false);
});

function reconcileCtx(hidden) {
  const list = Array.from({ length: 12 }, (_, i) => ({ i, hasAttribute: () => false }));
  const hydrated = [];
  const ctx = {
    list, hydrated, boardLedger: null,
    anchorSized: { bounded: false }, virtualInitialized: true, virtualLastBounded: false, virtualLastNearSlots: 2, virtualNearSlots: 2,
    BoardViewport: { free: () => false, bounded: () => false },
    virtualExemptSet: new Set(), virtualExemptDirty: new Set(),
    virtualStore: new Map(list.map(s => [s.i, {}])),
    anchorCards: () => list, anchorCache: null, anchorCurrent: () => list[6],
    virtualFindTopic: k => list[k], virtualIsItemExempt: () => false, virtualDescribeFlags: () => ({}),
    virtualHydrate: sec => { hydrated.push(sec.i); return true; }, virtualPrune: () => 0,
    virtualInvalidateCounts() {},
    boardRevealHidden: () => hidden,
  };
  vm.createContext(ctx);
  vm.runInContext(extractFunc(virtualSrc, 'virtualExcluded') + extractFunc(virtualSrc, 'virtualIsNearNode') + extractFunc(virtualSrc, 'virtualReconcile'), ctx);
  return ctx;
}

test('virtualReconcile while hidden and unbounded hydrates the anchor window only; a shown unbounded column still hydrates all', () => {
  const hid = reconcileCtx(true);
  assert.equal(hid.virtualReconcile(), true);
  assert.deepEqual(hid.hydrated.sort((a, b) => a - b), [4, 5, 6, 7, 8]);
  const shown = reconcileCtx(false);
  shown.virtualReconcile();
  assert.equal(shown.hydrated.length, 12, 'an unbounded page column has no windowing: all topics hydrate');
});

test('boardJump, selected-topic palette navigation and anchorRestore do not depend on the near window', async () => {
  const jump = extractFunc(framesSrc, 'boardJump');
  assert.ok(jump.includes('virtualHydrateForTarget(id)') && jump.includes('virtualHydrateLazyTopics()'));
  assert.ok(!/isNear|virtualIsNearNode|frameNear/.test(jump));
  const paletteSrc = readAssetSource('wsdashboard', 'dashboard-tracker-palette.js');
  const topic = 'far-selected-topic', events = [];
  let nearQueries = 0, bulkHydrations = 0, releaseOverview = null, landedTarget = null, signalExit;
  const overviewExit = new Promise(resolve => { signalExit = resolve; });
  const section = {
    tagName: 'SECTION', parentElement: null, offsetWidth: 0,
    classList: { remove() {}, add() {} },
    setAttribute() {}, focus() {},
  };
  const ctx = {
    doc: { body: { classList: { contains: () => false } } },
    window: {
      WsOverview: { holding: () => true, exit(kind, done) { releaseOverview = done; signalExit(); } },
      wbHistory: { navigate(target) { landedTarget = target; events.push('land'); } },
      WsBoardVirtual: {
        isNear() { nearQueries++; return false; },
        holdTarget(k) {
          events.push('hold:' + k);
          const release = ctx.virtualHoldTarget(k);
          return function () { events.push('release:' + k); release(); };
        },
      },
    },
    live: false,
    cancelBoardJump() {},
    region: () => ({}),
    sessionCurrent: () => () => true,
    boardStubTarget(name) { events.push('mount:' + name); return section; },
    loadClosedTopic(name) { events.push('load:' + name); return Promise.resolve(true); },
    virtualFindTopic: k => (k === topic ? section : null),
    virtualMarkExemptDirty() {}, virtualReclaim() {},
    virtualIsNearNode() { nearQueries++; return false; },
    virtualHydrate() { bulkHydrations++; return true; },
    virtualHydrateForTarget() { bulkHydrations++; return true; },
    virtualHydrateLazyTopics() { bulkHydrations++; return true; },
    setTimeout: () => 0,
  };
  vm.createContext(ctx);
  const code = 'var paletteNav = null, effectJumpEpoch = 0, virtualTargets = new Map();\n'
    + ['paletteEnd', 'paletteCancel', 'palettePick', 'paletteLand'].map(n => extractFunc(paletteSrc, n)).join('')
    + extractFunc(virtualSrc, 'virtualLanding')
    + extractFunc(virtualSrc, 'virtualHoldTarget');
  vm.runInContext(code, ctx);
  const completion = ctx.palettePick({ kind: 'board-topic', topic });
  assert.deepEqual(events, ['hold:' + topic], 'the selected topic is held before any exit, load, mount or landing');
  assert.deepEqual([...ctx.virtualTargets.keys()], [topic], 'only the selected topic is held');
  assert.equal(ctx.virtualLanding('t:' + topic), true);
  const first = await Promise.race([
    overviewExit.then(() => 'exit'),
    completion.then(() => 'complete'),
  ]);
  assert.equal(first, 'exit', 'navigation waits for the held overview exit request');
  assert.deepEqual(events, ['hold:' + topic], 'mount and landing wait for the held overview to exit');
  assert.equal(typeof releaseOverview, 'function', 'the held overview exit received its callback');
  releaseOverview();
  await completion;
  assert.deepEqual(events, ['hold:' + topic, 'load:' + topic, 'mount:' + topic, 'land', 'release:' + topic]);
  assert.equal(landedTarget, section, 'the palette lands on the mounted section identity');
  assert.equal(ctx.virtualLanding('t:' + topic), false, 'release clears the target hold');
  assert.equal(ctx.virtualTargets.size, 0);
  assert.equal(nearQueries, 0, 'selected-topic navigation never queries the near window');
  assert.equal(bulkHydrations, 0, 'selected-topic navigation never bulk-hydrates');
  const view = readAssetSource('wsdashboard', 'dashboard-session-view.js');
  assert.ok(!/isNear|virtualIsNearNode|frameNear/.test(view), 'anchorRestore / boardOffsetTake never consult the near window');
});

// --- 4. companion stage + relay ----------------------------------------------
test('companion invalidated() reads no layout; the slot rect is read by the scheduled frame', () => {
  const src = readAssetSource('wsdashboard', 'dashboard-companion-stage-layout.js');
  // layout() itself is phased: it queues one coalesced wsReadPhase job whose
  // readLayout() takes the rects, then applies them in a write phase.
  const fn = ['invalidated', 'railDocked', 'layout'].map(name => extractFunc(src, name, '    ')).join('\n');
  let rectReads = 0, scheduled = 0, applied = 0;
  const reads = [], writes = [];
  const slot = { hidden: false, getBoundingClientRect() { rectReads++; return { width: 200, height: 200, left: 0, bottom: 0 }; } };
  const ctx = {
    S: { frame: 1, dirty: false, doc: { hidden: false }, cancel: { signal: { aborted: false } }, wideMq: null, root: { getAttribute: () => null, hasAttribute: () => false }, vrmRailVisible: true, rail: { querySelector: () => slot }, home: { x: 0, y: 0 } },
    deps: { isVrm: () => true, schedule: () => { scheduled++; } },
    window: {
      innerWidth: 1600,
      wsReadPhase: (job) => { reads.push(job); return { cancel() {} }; },
      wsWritePhase: (job) => { writes.push(job); return { cancel() {} }; },
    },
    RAIL_MIN_WIDTH: 1000,
    readLayout: () => ({ slotRect: slot.getBoundingClientRect() }),
    flushLayout: () => { applied++; ctx.S.dirty = false; },
  };
  vm.createContext(ctx);
  vm.runInContext('var layoutFrame = null, layoutSnapshot = null;\n' + fn, ctx);
  for (let i = 0; i < 5; i++) ctx.invalidated();
  assert.equal(rectReads, 0, 'zero synchronous getBoundingClientRect in the switch burst');
  assert.equal(ctx.S.dirty, true, 'the dirty flag makes the scheduled animate() frame run layout()');
  assert.equal(scheduled, 5, 'every call defers to the coalesced scheduler');
  assert.equal(reads.length, 1, 'the burst coalesces into one read-phase layout job');
  reads.shift()();
  assert.equal(rectReads, 1, 'the slot rect is read by the scheduled read phase');
  assert.equal(writes.length, 1, 'the measured layout applies in a write phase');
  writes.shift()();
  assert.equal(applied, 1);
  const animate = readAssetSource('wsdashboard', 'dashboard-companion-stage.js');
  assert.ok(/if \(S\.dirty\) \{ layoutCtrl\.layout\(\);/.test(animate), 'a dirty animate() tick defers to the phased layout()');
});

function relayEnv() {
  let rectReads = 0, styleReads = 0;
  const timers = new Map(), microtasks = [], rectPhases = new Set(); let tid = 0;
  const el = { classList: { contains: () => true }, closest: () => null, getBoundingClientRect() { rectReads++; rectPhases.add(ctx.window.wsLayoutScheduler.phase()); return { width: 100, height: 100, left: 1, top: 1, right: 101, bottom: 101 }; } };
  const listeners = {};
  const ctx = vm.createContext({
    doc: { body: { classList: { contains: () => false } }, querySelector: () => null, addEventListener: (n, f) => { (listeners[n] ||= []).push(f); } },
    window: {
      WsShell: { companionContext: () => ({ landmarks: {} }) }, addEventListener() {},
      getComputedStyle: () => { styleReads++; return { visibility: 'visible' }; },
    },
    AbortController, MutationObserver: class { observe() {} disconnect() {} }, ResizeObserver: class { observe() {} disconnect() {} },
    performance: { now: () => 5000 },
    setTimeout(fn) { timers.set(++tid, fn); return tid; }, clearTimeout(id) { timers.delete(id); },
    queueMicrotask: fn => microtasks.push(fn),
    rid: 'lead', lead: {}, boardLatest: null, TL_ASK: 'ask', companionStreamReady: true,
    q: () => [], boardQ: () => [], region: () => ({}), hudReadData: () => ({ roots: [], completed: 0 }),
    entriesBox: () => ({ children: [] }), $: () => el, pageHidden: () => false,
    showRegions: () => {}, shPost: () => {}, innerHeight: 1000, innerWidth: 1000,
  });
  installDocumentFragments(ctx);
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-companion-relay.js') + '\nthis.relay = startCompanionRelay();', ctx);
  // Microtasks carry the semantic reveal; the timer queue frames the shared
  // layout scheduler (the fixture window has no requestAnimationFrame).
  const drainMicrotasks = () => { while (microtasks.length) microtasks.shift()(); };
  const flush = () => { const work = [...timers.values()]; timers.clear(); work.forEach(f => f()); };
  return { ctx, flush, drainMicrotasks, rectPhases, reads: () => ({ rect: rectReads, style: styleReads }), listeners };
}

// The semantic baseline/publish passes never read layout; landmark geometry is
// read only by the relay's shared read-phase job.
test('relay visible() defers the baseline reconcile and its pass reads no layout; only the published pass does', () => {
  const env = relayEnv();
  assert.deepEqual(env.reads(), { rect: 0, style: 0 }, 'visible() itself reads no layout');
  env.drainMicrotasks(); // reveal pass: reconcile(true) -> collect() -> publish
  assert.deepEqual(env.reads(), { rect: 0, style: 0 }, 'the baseline and semantic publish passes are geometry-free');
  env.flush(); // shared scheduler frame: the geometry read phase
  assert.ok(env.reads().rect > 0, 'the published context still carries landmarks');
  assert.deepEqual([...env.rectPhases], ['read'], 'landmark rects are read only inside the shared read phase');
  env.ctx.relay.dispose();
});

// --- 5. fmtTime formatter cache ----------------------------------------------
function fmtCtx(skipFile) {
  const created = [];
  class DTF { constructor(l, o) { created.push([l, Object.keys(o).join(',')]); } format(ms) { return 'F' + ms; } }
  class NoLocaleDate extends Date { toLocaleString() { throw new Error('cold toLocaleString'); } toLocaleDateString() { throw new Error('cold toLocaleDateString'); } }
  const ctx = {
    created, Intl: { DateTimeFormat: DTF }, Date: NoLocaleDate, Math, Number,
    wsI18n: { lang: 'en' }, wsT: (k, v) => k + ':' + v,
    q: () => [], docHidden: () => false, shHidden: false, window: { MutationObserver: function () {} },
    tickSets: null, fmted: [],
  };
  vm.createContext(ctx);
  vm.runInContext('var tickSets, tickLast;'+extractFunc(dashSrc, 'tickTrack'), ctx);
  const body = ['two', 'dur', 'relAge', 'relAgo', 'fmtTime'].map(n => extractFunc(dashSrc, n)).join('');
  vm.runInContext(skipFile ? body : asset('dashboard-time-format.js') + body, ctx);
  return ctx;
}

function timeEl(attrs) {
  const writes = { text: 0, title: 0 };
  let text = '', title = '';
  return {
    writes, wsFmt: undefined, classList: { toggle() {} }, isConnected: true,
    getAttribute: k => (k in attrs ? attrs[k] : null),
    get textContent() { return text; }, set textContent(v) { writes.text++; text = v; },
    get title() { return title; }, set title(v) { writes.title++; title = v; },
  };
}

test('fmtTime reuses one cached Intl.DateTimeFormat per kind and language', () => {
  const ctx = fmtCtx();
  const els = [];
  for (let i = 1; i <= 30; i++) els.push(timeEl({ 'data-ms': String(1700000000000 + i), 'data-f': i % 3 === 0 ? 'wd' : i % 3 === 1 ? 'dt' : 'hm' }));
  els.forEach(e => ctx.fmtTime(e, 1700000100000));
  assert.ok(ctx.created.length <= 3, 'wd, dt and the title formatter are built once, not per element: ' + JSON.stringify(ctx.created));
  assert.equal(els[0].textContent, 'F1700000000001');
  assert.equal(els[0].title, 'F1700000000001');
  els.forEach(e => ctx.fmtTime(e, 1700000100000));
  assert.ok(ctx.created.length <= 3, 'a second pass builds nothing and the per-element wsFmt guard returns early');
  ctx.wsI18n.lang = 'ko';
  els.forEach(e => ctx.fmtTime(e, 1700000100000));
  assert.ok(ctx.created.length <= 6 && ctx.created.some(c => c[0] === 'ko'), 'a language change rebuilds');
});

test('wsDtf has no top-level initializer: dashboard.js formats times before the sibling file runs (single concatenated IIFE)', () => {
  const ctx = fmtCtx(true);
  const e = timeEl({ 'data-ms': '1700000000001', 'data-f': 'dt' });
  vm.runInContext('fmtTime(__el, 1700000100000);\n' + asset('dashboard-time-format.js'), Object.assign(ctx, { __el: e }));
  assert.equal(e.textContent, 'F1700000000001', 'a call placed before the file text runs works');
  assert.ok(!/^  var [^\n]*=/m.test(asset('dashboard-time-format.js')), 'no top-level var initializer');
});

test('fmtTime guards the user format: unchanged label and title are not rewritten', () => {
  const ctx = fmtCtx();
  const ms = Date.parse('2026-11-29T05:00:00Z');
  const e = timeEl({ 'data-ms': String(ms), 'data-f': 'user', datetime: '2026-11-29T14:00:00+09:00' });
  const now = ms + 3 * 3600 * 1000;
  ctx.fmtTime(e, now);
  assert.deepEqual([e.writes.text, e.writes.title], [1, 1]);
  const label = e.textContent;
  ctx.fmtTime(e, now + 1000);
  ctx.fmtTime(e, now + 2000);
  assert.deepEqual([e.writes.text, e.writes.title], [1, 1], 'ticks with the same label write nothing');
  assert.equal(e.textContent, label);
  assert.equal(e.title, '2026-11-29T14:00:00+09:00');
  const recent = timeEl({ 'data-ms': String(ms), 'data-f': 'user', datetime: '2026-11-29T14:00:00+09:00' });
  ctx.fmtTime(recent, ms + 60000);
  ctx.fmtTime(recent, ms + 120000);
  assert.equal(recent.writes.text, 2, 'a minute-resolution label that changed is still written');
});

test('tickTimes skips detached time elements', () => {
  const seen = [];
  const ctx = {
    docHidden: () => false, shHidden: false, window: { MutationObserver: function () {} }, Date, q: () => [],
    fmtTime: t => seen.push(t.id), pace() {},
    tickLast: 0, tickSets: { times: new Map([[{ id: 'live', isConnected: true }, 0], [{ id: 'stashed', isConnected: false }, 0]]), paces: new Set() },
  };
  vm.createContext(ctx);
  vm.runInContext(extractFunc(dashSrc, 'tickTimes'), ctx);
  ctx.tickTimes();
  assert.deepEqual(seen, ['live']);
});

// --- 6. terminal.js activate gate --------------------------------------------
test('terminal activate(c) opens no emulator for a hidden pane or unfolded card, but still previews a near folded card', () => {
  let loads = 0, starts = 0;
  const ctx = {
    emulator: () => { loads++; return Promise.resolve(); },
    start: () => { starts++; },
    mk: () => ({ appendChild() {} }), wsT: k => k,
  };
  vm.createContext(ctx);
  vm.runInContext(extractFunc(termSrc, 'shows') + extractFunc(termSrc, 'activate'), ctx);
  const card = (folded, h, w) => ({ folded, t: { gone: false, term: null, starting: false, io: { disconnect() { this.off = true; } }, host: { clientHeight: h, clientWidth: w, appendChild() {} } } });
  const hidden = card(false, 0, 0);
  ctx.activate(hidden);
  assert.equal(loads, 0, 'drawer closed / pane display:none: xterm never instantiates');
  assert.equal(hidden.t.starting, false);
  assert.equal(hidden.t.io.off, undefined, 'the observer stays so a later reveal starts it');
  const shown = card(false, 300, 500);
  ctx.activate(shown);
  assert.equal(loads, 1);
  assert.equal(shown.t.starting, true);
  const folded = card(true, 0, 0);
  ctx.activate(folded);
  assert.equal(loads, 2, 'a near folded card keeps its last-line preview emulator');
  return Promise.resolve().then(() => assert.equal(starts, 2));
});

test('an out-of-range time never throws out of the cached formatter, and later times still format', () => {
  const ctx = fmtCtx();
  // The real Intl throws a RangeError on these; the fake mirrors that.
  ctx.Intl.DateTimeFormat = class { format(ms) { if (!isFinite(ms) || Math.abs(ms) > 8.64e15) throw new RangeError('Invalid time value'); return 'F' + ms; } };
  const els = ['1e20', 'Infinity', '1700000000001', '-1e20', '1700000000002'].map(ms => timeEl({ 'data-ms': ms, 'data-f': 'dt' }));
  assert.doesNotThrow(() => els.forEach(e => ctx.fmtTime(e, 1700000100000)));
  assert.equal(els[0].textContent, '');
  assert.equal(els[1].textContent, '');
  assert.equal(els[2].textContent, 'F1700000000001');
  assert.equal(els[4].textContent, 'F1700000000002', 'the pass continued past the bad elements');
  assert.equal(els[4].title, 'F1700000000002');
  // The real formatter, same wrapper.
  const real = vm.createContext({ Intl, wsI18n: { lang: 'en' } });
  vm.runInContext(asset('dashboard-time-format.js'), real);
  assert.equal(vm.runInContext('wsDtf("dt").format(1e20)', real), '');
  assert.equal(vm.runInContext('wsDtf("t").format(Infinity)', real), '');
  assert.ok(vm.runInContext('wsDtf("wd").format(1700000000000)', real).length > 0);
});

// --- 7. post-reveal wake backstop -------------------------------------------
test('boardRevealNow sweeps near topics after settle and wakes their parked frames, IO-independent', () => {
  const ctx = revealCtx();
  const order = [], woken = [];
  const mk = (name, near) => ({ name, wbNear: near });
  const topics = [mk('a', true), mk('b', false), mk('c', undefined), mk('d', true)];
  ctx.BoardViewport.invalidate = () => order.push('invalidate');
  ctx.wakeFrames = t => { order.push('wake:' + t.name); woken.push(t.name); };
  ctx.q = sel => (sel === 'section.topic[data-topic]' ? topics : []);
  ctx.docH['ws-page-visibility'].forEach(f => f());
  assert.deepEqual(woken, [], 'nothing wakes inside the event: the sweep rides the coalesced pass');
  ctx.flush();
  assert.deepEqual(order, ['invalidate', 'wake:a', 'wake:d'], 'only topics the bands reported near wake, after the viewport invalidates');
  // A hidden pass wakes nothing.
  ctx.shHidden = true;
  vm.runInContext('boardRevealNow();', ctx);
  assert.deepEqual(woken, ['a', 'd']);
});

test('the sweep reuses wakeFrames: a parked frame wakes once, an awake one is left alone', () => {
  const ctx = framesCtx();
  const t = ctx.mkTopic('t', true), parked = ctx.mkFrame(t, 'p'), awake = ctx.mkFrame(t, 'w');
  parked.wbParked = true;
  ctx.frameList = [parked, awake];
  ctx.q = sel => (sel === 'iframe.doc-frame[data-srcdoc]' ? ctx.frameList.slice() : []);
  ctx.wakeFrames(t);
  ctx.wakeFrames(t);
  assert.deepEqual(ctx.posts.map(p => p.join(':')), ['p:pause:false', 'p:size:']);
});
