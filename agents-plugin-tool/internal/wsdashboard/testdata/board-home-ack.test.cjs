// Offline contract: shipped board functions only, no daemon or child process.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const test = require('node:test');
const { readAssetSource } = require('./asset-source.cjs');
const source = readAssetSource('wsdashboard', 'dashboard.js');
const animation = readAssetSource('wsdashboard', 'dashboard-animation.js');
function funcs(names) {
  return `
    var boardFailed = null, boardOwn = {}, boardUserCloses = new Map(), boardJsonActive = false;
    var boardSeen = {}, boardImmediate, boardRendered;
    ${names.includes('prepareSwap') ? '' : `
      function region() { return { getAttribute() { return 'old'; } }; }
      function prepareSwap(...args) {
        const apply = () => { swap(...args); return true; };
        apply.dispose = () => {};
        return apply;
      }`}
  ` + ['boardSwapIsolated', 'boardOrderBatch', ...names].map(name => {
    const found = source.match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
    assert.ok(found, 'missing shipped function ' + name);
    return found[0];
  }).join('');
}
for (const latched of [[], ['T20'], ['T20', 'NEW']]) {
  test('up-arrow keeps all pending signals until apply, then selects the first topic: latches=' + (latched.join(',') || 'none'), () => {
    const c = vm.createContext({ assert });
    vm.runInContext(`
      var latched = ${JSON.stringify(latched)};
      var swaps = 0, rendered = 'old', selected = [], first = { key: 'T01' };
      var window = { wbPill: { update: function () {} } };
      var deferred = null, boardDragHeld = null, boardOverviewHeld = null, boardAfterApply = [];
      function boardQ() { return []; }
      function topicKey(n) { return n.key; }
      function anchorCards() { return [{ key: null }, first, { key: 'T20' }]; }
      function anchorSelect(n, opt) { selected.push(n); return true; }
      var anchorUserScroll = 0;
      var boardReleaseFrame = { cancel() {} };
      var boardPending = Object.create(null);
      var boardLatest = { hash: 'latest', html: { content: 'new' } };
      latched.forEach(function (k) { boardPending[k] = "selection"; });
      boardPending.T04 = 'edit';
      function swap(name, hash, input, still) {
        swaps++;
        assert.equal(name, 'board'); assert.equal(hash, 'latest'); assert.equal(still, true);
        rendered = input.content;
        boardPending = Object.create(null);
      }
    ` + funcs(['boardBindNavigation', 'boardApplyPending', 'boardBeforeNavigate', 'boardApplied', 'boardHome', 'boardFlushViewed']) + `
      boardBindNavigation(); assert.equal(Object.keys(boardPending).length, latched.length + 1);
      assert.deepEqual(Object.keys(boardPending), latched.concat('T04'));
      assert.equal(window.wbPill.apply, undefined);
      assert.equal(rendered, 'old'); assert.equal(swaps, 0); assert.deepEqual(selected, []);
      window.wbPill.home();
      assert.equal(swaps, 1); assert.equal(rendered, 'new');
      assert.equal(Object.keys(boardPending).length, 0, 'released guard clears after applying the snapshot');
      assert.deepEqual(Object.keys(boardPending), []);
      assert.deepEqual(selected, [first], 'the first topic is selected after apply');

      deferred = {};
      window.wbPill.home();
      assert.equal(boardAfterApply.length, 0, 'edit/selection/IME/deferred holds do not queue home');
      assert.deepEqual(selected, [first, first], 'home selects immediately despite the hold');
    `, c);
  });
}

function returningBoard() {
  const c = vm.createContext({ assert });
  vm.runInContext(animation, c);
  vm.runInContext(`
    function flushRegionApplies() {}
    function holdPendingRegions() {}
    function queueRegionApply(ev) { swap(ev.name, ev.hash, ev.html); }
    var timers = new Map(), nextTimer = 1;
    function setTimeout(fn, ms) { var id = nextTimer++; timers.set(id, { fn: fn, ms: ms }); return id; }
    function clearTimeout(id) { timers.delete(id); }
    var shHidden = false, doc = { hidden: false, scrollingElement: null }, scroller = { scrollTop: 240 };
    var anchor = 360, captures = 0, corrections = 0, morphs = 0;
    var el = { firstElementChild: {}, children: [], contains: function (n) { return n === this || n === this.firstElementChild; }, getAttribute: function () { return this.hash; }, setAttribute: function (k, v) { this.hash = v; }, querySelector: function () { return null; } };
    function region(name) { return name === 'board' ? el : null; }
    function $(id) { return id === 'bcol' ? scroller : null; }
    function boardBoxes() { return [el]; }
    var window = { WebSocket: function () {}, wbPill: { update: function () {} }, wbHistory: {
      keep: function (node, opt) {
        if (opt && opt.capture === false) return { scroller: scroller };
        captures++;
        var y = anchor - scroller.scrollTop;
        return { apply: function () { corrections++; scroller.scrollTop = anchor - y; }, end: function () {} };
      }, init: function () {}, restore: function () {}
    } };
    function boardHome() { throw Error('return must not navigate home'); }
    function topicSeen(n) { return n; }
    var boardPending = { T: "edit" }, boardAfterApply = [];
    var boardReleaseFrame = null;
    var boardReturnTimer = 0, boardReturnFresh = false;
    var boardLatest = { hash: 'held-before-leaving', html: { topics: { T: 'before-leaving' }, order: ['T'] } };
    var boardRendered = { topics: { T: 'old' }, order: ['T'] };
    var boardImmediate = {}, boardHomeWrites = new WeakSet();
    var hiddenRegions = {}, deferred = null, boardOverviewHeld = null, boardDragHeld = null;
    var railGate = null, WsRail = null, railHoverUpdates = null, ctext = null, mpend = null, live = false;
    var TL_REGIONS = {}, tlHeld = {}, sseOn = false;
    function boardStageInput(input) {
      boardPending = {}; boardImmediate = {};
      var topics = Object.assign({}, input.topics), order = input.order.slice();
      boardRendered = { topics: topics, order: order };
      return boardRendered;
    }
    function boardRead() { return {}; }
    function readAnswers() {}
    function frameHeights() {}
    function captureBoardHistory() { return {}; }
    function editing() { return false; }
    function pinned() { return false; }
    function scrollState() { return [[scroller, scroller.scrollTop]]; }
    function restoreScroll(saved) { saved.forEach(function (p) { p[0].scrollTop = p[1]; }); }
    function reducedMotion() { return false; }
    function anchorCards() { return []; }
    function anchorSettle() {}
    function anchorCurrent() { return null; }
    function anchorOwner() { return null; }
    function companionStream() {}
    var companionRelay = null, companionStreamReady = true;
    function morphBoard() { morphs++; anchor += 35; return []; }
    function bandBoard() {}
    function indexFrames() {}
    function bindCapsuleNotes() {}
    function mermaid() {} function math() {}
    function syncChips() {}
    function applySent() {}
    function tlCount() {}
    function tlShown() {}
    function connected() {}
    function railNoteDisconnect() {}
    function trackerLost() {}
    var mainStream = null, mainRetry = null, mainProbe = null, mainEpoch = 0, mainPaused = false;
    var boardResyncEpoch = null, boardResyncManual = false, connectPending = null;
    var migrationPlaceholder = false;
    function wsApplyDisabledHarnessBadgesInUpdates() {}
    var daemonBridgeEnabled = false, daemonTabId = '', assetsSkewed = false;
    var mode = 'live', shell = false, worktree = false, framed = true, rid = 'session';
    function held() { return ''; }
    function boardInputFull(input) { return input; }
    function boardInputPatch(previous, ev) { return ev.next; }
    var streamBaselines = Object.create(null), streamConnected = false, railAttention = null;
    var handlers;
    function openStream(path, h) { handlers = h; return { close: function () {} }; }
  ` + funcs(['docHidden', 'pageHidden', 'prepareSwap', 'swap', 'boardKeep', 'boardBindNavigation',
    'streamInputBuild', 'streamInputRecord', 'streamInputGet', 'streamInputResolve', 'streamInputReconnect',
    'boardApplyPending', 'boardBeforeNavigate', 'boardApplied', 'boardFlushViewed', 'boardReturnShown', 'boardReturnEnd',
    'boardReturnApply', 'stopMainStream', 'syncMainStream', 'connect', 'showRegions']) + `
    boardBindNavigation();
  `, c);
  return c;
}

for (const restored of [false, true]) test('shell return applies pre-existing and reconnect holds in place, restore=' + restored, () => {
  const c = returningBoard();
  vm.runInContext(`
    assert.equal(Object.keys(boardPending).length, 1);
    shHidden = true; syncMainStream();
    assert.equal(mainPaused, true);
    assert.equal(Object.keys(boardPending).length, 1, 'leaving alone does not mutate the board');
    ${restored ? "hiddenRegions.board = { hash: 'while-hidden', html: { topics: { T: 'hidden' }, order: ['T'] } };" : ''}
    shHidden = false; syncMainStream(); showRegions();
    assert.equal(boardRendered.topics.T, ${restored ? "'hidden'" : "'before-leaving'"});
    assert.equal(Object.keys(boardPending).length, 0);
    assert.ok(boardReturnTimer, 'old restore does not consume the reconnect window');
    handlers.events['board-topics']({ hash: 'reconnect', next: { topics: { T: 'current' }, order: ['T'] } });
    assert.equal(boardRendered.topics.T, 'current');
    assert.equal(Object.keys(boardPending).length, 0);
    assert.equal(boardReturnTimer, 0, 'first fresh snapshot ends the exemption');
    assert.equal(timers.size, 0);
    handlers.events['board-topics']({ hash: 'reading-again', next: { topics: { T: 'later' }, order: ['T'] } });
    assert.equal(boardRendered.topics.T, 'later', 'reading does not defer subsequent updates');
    assert.equal(Object.keys(boardPending).length, 0);
  `, c);
});

test('an already-current reconnect snapshot also closes the return window', () => {
  const c = returningBoard();
  vm.runInContext(`
    shHidden = true; syncMainStream(); shHidden = false; syncMainStream();
    assert.ok(boardReturnTimer);
    var before = morphs;
    handlers.events.region({ name: 'board', hash: boardLatest.hash, html: boardLatest.html });
    assert.equal(morphs, before, 'current bytes need no second morph');
    assert.equal(boardReturnTimer, 0);
    assert.equal(Object.keys(boardPending).length, 0);
  `, c);
});

test('shell return with no new snapshot expires; browser-tab visibility alone never opens it', () => {
  const c = returningBoard();
  vm.runInContext(`
    doc.hidden = true; syncMainStream();
    doc.hidden = false; syncMainStream(); showRegions();
    assert.equal(boardReturnTimer, 0);
    assert.equal(Object.keys(boardPending).length, 1, 'browser-tab visibility keeps existing hold behavior');
    shHidden = true; syncMainStream(); shHidden = false; syncMainStream();
    assert.equal(Object.keys(boardPending).length, 0);
    var timeout = timers.get(boardReturnTimer);
    assert.equal(timeout.ms, 1500);
    timeout.fn(); assert.equal(boardReturnTimer, 0);
    handlers.events.region({ name: 'board', hash: 'after-timeout', html: { topics: { T: 'later' }, order: ['T'] } });
    assert.equal(Object.keys(boardPending).length, 0);
    assert.equal(boardRendered.topics.T, 'later');
    shHidden = true; syncMainStream(); shHidden = false; syncMainStream();
    assert.ok(boardReturnTimer);
    shHidden = true; syncMainStream();
    assert.equal(boardReturnTimer, 0, 'leaving again cancels the old window');
  `, c);
});

function docHomeWorld(opts = {}) {
  const documentMode = opts.documentMode !== false;
  const hasTopic = opts.hasTopic !== false;
  const bumpOnSwap = !!opts.bumpOnSwap;
  const c = vm.createContext({ assert });
  vm.runInContext(`
    var swaps = 0, rendered = 'old', selected = [], jumps = [], flashed = [];
    var first = {
      key: 'T01',
      closest: function (sel) { return ${documentMode ? "sel === '.dgrid.board' ? {} : null" : "null"}; }
    };
    var window = {
      wbPill: { update: function () {} },
      wbHistory: { jump: function (node, opt) { jumps.push({ node: node, opt: opt }); } }
    };
    var deferred = null, boardDragHeld = null, boardOverviewHeld = null, boardAfterApply = [];
    function boardQ() { return []; }
    function topicKey(n) { return n.key; }
    function anchorCards() { return ${hasTopic ? "[{ key: null }, first, { key: 'T20' }]" : "[{ key: null }]"}; }
    function anchorSelect(n, opt) { selected.push({ node: n, opt: opt }); return true; }
    var anchorUserScroll = 0, boardReleaseFrame = null;
    var boardPending = Object.create(null);
    var boardLatest = { hash: 'latest', html: { content: 'new' } };
    boardPending.T04 = 'edit';
    function swap(name, hash, input, still) {
      swaps++;
      rendered = input.content;
      boardPending = Object.create(null);
      ${bumpOnSwap ? "anchorUserScroll++;" : ""}
    }
  ` + funcs(['boardBindNavigation', 'boardApplyPending', 'boardBeforeNavigate', 'boardApplied', 'boardHome', 'boardFlushViewed']) + `
    boardBindNavigation();
  `, c);
  return c;
}

test('document-flow home selects first with still:true and routes top:0 through wbHistory.jump', () => {
  const c = docHomeWorld({ documentMode: true });
  vm.runInContext(`
    window.wbPill.home();
    assert.equal(swaps, 1);
    assert.equal(rendered, 'new');
    assert.equal(Object.keys(boardPending).length, 0);
    assert.deepEqual(selected, [{ node: first, opt: { still: true } }]);
    assert.deepEqual(jumps, [{ node: first, opt: { top: 0, behavior: 'instant' } }]);
  `, c);
});

test('document-flow home runs still select plus doc jump immediately while held', () => {
  const c = docHomeWorld({ documentMode: true });
  vm.runInContext(`
    deferred = {};
    window.wbPill.home();
    assert.equal(swaps, 1);
    assert.equal(rendered, 'new');
    assert.equal(Object.keys(boardPending).length, 0);
    assert.equal(boardAfterApply.length, 0);
    assert.deepEqual(selected, [{ node: first, opt: { still: true } }]);
    assert.deepEqual(jumps, [{ node: first, opt: { top: 0, behavior: 'instant' } }]);
  `, c);
});

test('document-flow home does not wait for a deferred release after user input', () => {
  const c = docHomeWorld({ documentMode: true });
  vm.runInContext(`
    deferred = {};
    window.wbPill.home();
    assert.equal(boardAfterApply.length, 0);
    assert.deepEqual(selected, [{ node: first, opt: { still: true } }]);
    assert.deepEqual(jumps, [{ node: first, opt: { top: 0, behavior: 'instant' } }]);
  `, c);
});

test('document-flow home suppresses doc scroll on stale synchronous generation or missing first topic', () => {
  const staleSync = docHomeWorld({ documentMode: true, bumpOnSwap: true });
  vm.runInContext(`
    window.wbPill.home();
    assert.equal(swaps, 1);
    assert.deepEqual(selected, []);
    assert.deepEqual(jumps, []);
  `, staleSync);

  const noTopic = docHomeWorld({ documentMode: true, hasTopic: false });
  vm.runInContext(`
    window.wbPill.home();
    assert.equal(swaps, 1);
    assert.deepEqual(selected, []);
    assert.deepEqual(jumps, []);
  `, noTopic);
});

test('live board home preserves anchorSelect smooth:false and never calls wbHistory.jump', () => {
  const c = docHomeWorld({ documentMode: false });
  vm.runInContext(`
    window.wbPill.home();
    assert.equal(swaps, 1);
    assert.deepEqual(selected, [{ node: first, opt: { smooth: false } }]);
    assert.deepEqual(jumps, []);
  `, c);
});
