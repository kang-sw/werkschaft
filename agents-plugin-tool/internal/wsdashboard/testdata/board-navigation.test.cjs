// Offline navigation contracts: production functions only, no daemon/process.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { makeEl, makeTopic, loadVirtualWorld } = require('./board-virtualize-harness.cjs');
const dashboard = readAssetSource('wsdashboard', 'dashboard.js');
const stream = readAssetSource('wswhiteboard', 'stream.js');
function func(source, name, indent = '  ') {
  const found = source.match(new RegExp('\\n' + indent + 'function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n' + indent + 'function ' + name + '\\([\\s\\S]*?\\n' + indent + '\\}\\n'));
  assert.ok(found, 'missing production function ' + name);
  return found[0];
}
function environment(pending) {
  const events = [], nodes = {}, oldNodes = {};
  let context;
  function node(id, topic) {
    const n = { id, tagName: id.startsWith('topic-') ? 'SECTION' : 'DIV', isConnected: true,
      hasAttribute: key => key === 'data-topic', getAttribute: key => key === 'id' ? n.id : key === 'data-id' ? null : 'topic',
      closest(selector) { return selector === '.wb-history' ? null : topic || n; },
      matches: selector => /^(item|check)-/.test(id) && selector.includes('.card.policy[data-id]'),
      querySelector: selector => { const match = /^\[id="([^"]+)"\]$/.exec(selector); return match ? nodes[match[1]] || null : null; },
      classList: { remove() {}, add() {}, toggle() {}, contains() { return false; } },
      scrollIntoView() { assert.equal(nodes[n.id], n, 'scroll the applied live node'); events.push('scroll:' + n.id); },
      setAttribute() {}, focus() { events.push('focus:' + id); }
    };
    return n;
  }
  function populate() {
    const topic = nodes['topic-aa'] = node('topic-aa');
    nodes.p33 = node('p33', topic); nodes['item-44'] = node('item-44', topic);
  }
  populate();
  if (pending) { Object.assign(oldNodes, nodes); delete nodes.p33; delete nodes['item-44']; }
  context = vm.createContext({ assert, events,
    paletteNav: null, AbortController, sessionCurrent: () => () => true,
    anchorUserScroll: 0, virtualComposing: null, boardJsonComposition: null,
    boardFailed: null, boardJsonActive: false, boardOwn: {}, boardSeen: {}, boardImmediate: {}, boardRendered: null, boardUserCloses: new Map(),
    prepareSwap(...args) {
      context.reconciledOrder = !!args[6];
      const apply = () => { context.swap(...args); return true; };
      apply.dispose = () => {};
      return apply;
    },
    region: () => ({ getAttribute: () => 'old' }), loadClosedTopic: () => Promise.resolve(true),
    boardStubTarget: () => Promise.resolve(nodes['topic-aa']), ignorePendingAck: false,
    BoardViewport: { beginUpdate() { return {}; }, commitUpdate() {} },
    boardNoteMeta: topic => ({ kind: "topic", topic, key: "topic:" + topic }), window: { wbPill: {}, WsCards: null },
    doc: { body: { classList: { contains: () => false } } }, root: { getAttribute: () => null },
    $: id => nodes[id], boardBoxes: () => [{}], boardQ: selector => selector === '.wb-csr-choice-notice' ? [] : Object.values(nodes).filter(n => n.tagName === 'SECTION'), toast() {},
    ASK_SELECTOR: '.card.policy[id^="item-"]',
    inBoard: n => !!n && Object.values(nodes).includes(n), q: () => [],
    grid: null, live: false, tkApi: null, effectJumpEpoch: 0,
    boardPending: pending ? { T: "edit" } : {},
    boardReleaseFrame: null, deferred: null, boardDragHeld: null, boardOverviewHeld: null, boardAfterApply: [],
    boardLatest: { hash: 'latest', html: {} }, boardHome() {},
    swap() {
      events.push('apply'); Object.values(nodes).forEach(n => { n.isConnected = false; }); populate();
      context.boardPending = {};
    }, setTimeout() {}, setTab() {}, tabShown: () => true,
    loadClosed() { throw Error('applied topic must exist before closed-page lookup'); },
    go() { throw Error('not a session navigation'); }
  });
  vm.runInContext(['boardApplyError', 'boardSwapIsolated', 'boardBindNavigation', 'boardApplyPending', 'boardBeforeNavigate', 'boardApplied', 'boardReturnApply', 'boardReturnEnd', 'boardFlushViewed', 'boardOrderBatch', 'boardJump', 'cancelBoardJump', 'effectTopic', 'effectJump', 'paletteCancel', 'paletteEnd', 'palettePick', 'paletteLand', 'focusTopicNote'].map(name => func(dashboard, name)).join('') + '\nboardBindNavigation();', context);
  context.window.wbHistory = { loadTarget(root, id) {
    if (!context.ignorePendingAck) assert.equal(Object.keys(context.boardPending).length, 0, 'apply before materialization');
    events.push('load:' + id); if (nodes[id]) nodes[id].scrollIntoView(); return nodes[id] || null;
  } };
  context.window.wbHistory.seekPalette = async (owner, row) => {
    const id = row.entry || row.panel || 'item-' + row.id;
    if (!context.ignorePendingAck) assert.equal(Object.keys(context.boardPending).length, 0, 'apply before seek');
    events.push('load:' + id);
    const target = nodes[id];
    if (target) context.window.wbHistory.navigate(target);
    return target;
  };
  context.window.wbHistory.navigate = n => n.scrollIntoView();
  return { context, nodes, oldNodes, events };
}

function heldBoard() {
  const h = environment(false), { context: c, nodes, events } = h;
  c.ignorePendingAck = true;
  const beta = nodes['topic-aa'];
  beta.getAttribute = () => 'beta';
  let open = false;
  const pen = { click() { open = !open; events.push('pen'); } };
  beta.querySelector = sel => sel === '.tnote-toggle' ? pen : null;
  c.window.BoardPopupComposer = {};
  c.ensureBoardPopup = () => ({
    isOpen: () => open, currentTarget: () => ({ key: 'topic:beta' }),
    getEditorElement: () => ({ focus() { events.push('refocus'); } })
  });
  c.boardPending = { alpha: 'edit' };
  c.swap = () => {
    c.boardApplied();
  };
  return h;
}

test('Overview and shell retries release their slots before dispatch even when callbacks throw', () => {
  const { context: c, events } = environment(false);
  const callbacks = [], errors = [];
  let holding = true;
  c.console = { error: (...args) => errors.push(args) };
  c.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn) };
  function fail() { throw Error('SECRET topic body'); }
  c.boardBeforeNavigate(() => events.push('stale'), { cancel: fail });
  c.boardBeforeNavigate(() => { events.push(['navigation', c.boardAfterApply.overviewNav]); fail(); });
  c.boardApplyPending(() => { events.push(['shell', c.boardAfterApply.length]); fail(); }, { lifecycle: true });
  c.boardApplied.syncStamps = fail;
  assert.equal(callbacks.length, 2);
  holding = false;
  callbacks.splice(0).forEach(fn => fn());
  assert.deepEqual(events, [['navigation', null], ['shell', 0]]);
  assert.deepEqual(errors.map(args => args[1]), ['cancel', 'overview retry', 'sync stamps', 'shell retry']);
  assert.ok(errors.every(args => args[0] === 'Board navigation failed'));
  assert.doesNotMatch(JSON.stringify(errors), /SECRET/);
  holding = true;
  c.boardApplied.syncStamps = null;
  c.boardBeforeNavigate(() => events.push('new destination'));
  c.boardApplyPending(() => events.push('new shell'), { lifecycle: true });
  holding = false;
  callbacks.splice(0).forEach(fn => fn());
  assert.deepEqual(events.slice(2), ['new destination', 'new shell']);
});

test('failed Overview registration releases both slots and cancels the pending destination', () => {
  const { context: c, events } = environment(false);
  const errors = [];
  c.console = { error: (...args) => errors.push(args) };
  c.window.WsOverview = { holding: () => true, after() { throw Error('SECRET'); } };
  c.boardBeforeNavigate(() => events.push('stale'), { cancel: () => events.push('cancel') });
  c.boardApplyPending(() => events.push('shell'), { lifecycle: true });
  assert.equal(c.boardAfterApply.overviewNav, null);
  assert.equal(c.boardAfterApply.length, 0);
  assert.deepEqual(events, ['cancel']);
  assert.deepEqual(errors.map(args => args[1]), ['overview registration', 'shell registration']);
});

for (const kind of ['card', 'chip']) test(kind + ' only suppresses intersecting ranges without touching the board hold', () => {
  const { context: c, events } = environment(false);
  const warnings = [];
  const node = { getAttribute: () => 'topic-aa' };
  const target = { closest: sel => sel === (kind === 'chip' ? '[data-wb-nav]' : '.wbupdate-topic[data-wb-topic]') ? node : null };
  let selected = {};
  c.hostSelectionHeld = false;
  c.console = { warn: (...args) => warnings.push(args) };
  c.window.WsBoardSelection = { activeIn() { c.hostSelectionHeld = true; return true; } };
  c.window.getSelection = () => ({ isCollapsed: false, rangeCount: 3, getRangeAt: i => ({
    collapsed: i === 0, intersectsNode: n => i === 0 || (i === 2 && n === selected)
  }) });
  c.entriesBox = () => ({ contains: n => n === node });
  c.effectJump = c.effectJumpTo = () => events.push('jump');
  vm.runInContext(['conversationSelectionIntersects', 'effectJumpClick', 'conversationBoardActivate']
    .map(name => func(dashboard, name)).join(''), c);
  const click = kind === 'chip' ? c.conversationBoardActivate : c.effectJumpClick;
  const event = { type: 'click', target, button: 0, preventDefault() { events.push('prevent'); } };
  click(event);
  assert.deepEqual(events, ['prevent', 'jump']);
  assert.deepEqual(warnings, []);
  selected = node;
  click(event);
  assert.deepEqual(events, ['prevent', 'jump']);
  assert.deepEqual(warnings, [['Board navigation skipped', 'selection']]);
  assert.equal(c.hostSelectionHeld, false);
});

for (const order of ['overview-first', 'shell-first']) {
  test('superseded Overview navigation keeps the shell-return callback (' + order + ')', () => {
    const { context: c, events } = heldBoard();
    let holding = true, flushes = 0, clears = 0;
    const callbacks = [];
    c.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn) };
    c.boardReturnTimer = 1;
    c.boardReturnFresh = true;
    c.clearTimeout = () => { clears++; };
    c.boardFlushViewed = () => { flushes++; c.boardPending = {}; };
    if (order === 'shell-first') c.boardReturnApply();
    c.boardBeforeNavigate(() => events.push('first'), { cancel: () => events.push('cancel:first') });
    c.boardBeforeNavigate(() => events.push('second'));
    if (order === 'overview-first') c.boardReturnApply();
    assert.equal(callbacks.length, 2, 'Overview and shell continuations coexist');
    assert.deepEqual(events, ['cancel:first']);
    holding = false;
    callbacks.splice(0).forEach(fn => fn());
    assert.equal(events.filter(event => event === 'second').length, 1, 'newest navigation fires once');
    assert.equal(flushes, 1, 'shell return applies its pending snapshot once');
    assert.equal(clears, 1, 'shell return completes once');
    assert.equal(c.boardAfterApply.length, 0);
    assert.equal(c.boardReturnTimer, 0, 'shell return releases after Overview navigation');
    assert.equal(callbacks.length, 0, 'released callbacks are not retained for a second fire');
  });
}

test('edit-held navigation opens the unrelated beta pen without queueing navigation', () => {
  const { context: c, events } = heldBoard();
  c.focusTopicNote('alpha');
  assert.equal(c.boardAfterApply.length, 0);
  for (let i = 0; i < 5; i++) c.focusTopicNote('beta');
  assert.equal(events.filter(e => e === 'pen').length, 1);
  assert.equal(events.filter(e => e === 'refocus').length, 4);
  assert.deepEqual(c.boardPending, { alpha: 'edit' });
  assert.equal(Object.keys(c.boardPending).length, 1);
  assert.equal(c.boardAfterApply.length, 0);
  c.boardJump('p33');
  assert.equal(c.boardAfterApply.length, 0);
  c.focusTopicNote('beta');
  assert.equal(events.at(-1), 'refocus');
});

test('edit-held composer and board-wide navigation do not wait for a release', () => {
  const { context: c, events } = heldBoard();
  c.effectJump('topic-aa', 'topic-aa', (found, exact) => { assert.ok(found && exact); c.focusTopicNote('beta'); });
  assert.ok(events.includes('pen'));
  c.effectJump('topic-aa', 'p33', () => events.push('landed'), { boardWide: true });
  assert.ok(events.includes('landed'));
  assert.equal(c.boardAfterApply.length, 0);
});

test('held stream recap chip lands directly without a navigation retry', () => {
  const { context: c, nodes, events } = heldBoard();
  const topic = nodes['topic-aa'];
  c.pending = 0;
  c.clearTimeout = () => {};
  c.FLASH = 2000;
  const recap = {
    getAttribute: () => 'e7',
    closest: selector => selector === '.topic' ? topic : null,
    querySelector: () => ({})
  };
  c.window.clearTimeout = () => {};
  c.window.setTimeout = () => 1;
  c.window.wbHistory = {
    loadTarget(root, id) {
      assert.equal(root, topic);
      events.push('stream:' + id);
      return topic;
    }
  };
  const stream = readAssetSource('wswhiteboard', 'stream-events.js');
  vm.runInContext(func(stream, 'cancel') + func(stream, 'jump'), c);
  assert.equal(c.jump(recap), topic);
  assert.deepEqual(events, ['stream:e7']);
  assert.equal(c.boardAfterApply.length, 0);
});

test('newer Overview navigation cancels a superseded palette before its acknowledgement', async () => {
  const { context: c, events } = heldBoard();
  const callbacks = [];
  let holding = true;
  c.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn) };
  c.window.WsBoardVirtual = { holdTarget: name => () => events.push('release:' + name) };
  const alpha = c.palettePick({ kind: 'board-topic', topic: 'alpha' });
  c.focusTopicNote('beta');
  assert.equal(callbacks.length, 1);
  await alpha;
  assert.deepEqual(events, ['release:alpha']);
  assert.ok(!events.some(event => event === 'focus:topic-aa' || event === 'scroll:topic-aa'));
  holding = false;
  callbacks.shift()();
  assert.deepEqual(events, ['release:alpha', 'scroll:topic-aa', 'pen']);
});

for (const guard of ['selection', 'IME', 'drag', 'deferred', 'raw', 'target']) {
  test('held navigation respects ' + guard + ' while another topic has a draft', () => {
    const { context: c, events } = heldBoard();
    if (guard === 'selection') c.boardPending.alpha = 'selection';
    if (guard === 'IME') c.boardJsonComposition = { isComposing: () => true };
    if (guard === 'drag') c.boardDragHeld = {};
    if (guard === 'deferred') c.deferred = {};
    if (guard === 'raw') c.boardLatest = { raw: '<div></div>' };
    if (guard === 'target') c.boardPending.beta = 'edit';
    for (let i = 0; i < 5; i++) c.focusTopicNote('beta');
    assert.equal(c.boardAfterApply.length, 0, guard + ' does not queue navigation');
    assert.ok(events.includes('scroll:topic-aa') || events.includes('pen'));
    assert.equal(c.boardAfterApply.length, 0);
  });
}

test('held navigation releases superseded palette leases once and settles on session cancellation', async () => {
  const { context: c, events } = heldBoard();
  c.window.WsBoardVirtual = { holdTarget: name => () => events.push('release:' + name) };
  const first = c.palettePick({ kind: 'board-topic', topic: 'alpha' });
  const second = c.palettePick({ kind: 'board-topic', topic: 'alpha' });
  await first;
  assert.deepEqual(events, ['release:alpha']);
  assert.equal(c.paletteNav.cancelled, false, 'the newer target still owns its lease');
  c.focusTopicNote('beta');
  await second;
  assert.equal(c.paletteNav, null);
  assert.deepEqual(events, ['release:alpha', 'scroll:topic-aa', 'pen', 'focus:topic-aa', 'scroll:topic-aa', 'release:alpha']);
  const third = c.palettePick({ kind: 'board-topic', topic: 'alpha' });
  c.paletteCancel(); // session reset hook
  await third;
  c.boardPending = {};
  c.boardApplied();
  assert.deepEqual(events.slice(3), ['focus:topic-aa', 'scroll:topic-aa', 'release:alpha', 'release:alpha']);
});

for (const pending of [false, true]) for (const id of ['topic-aa', 'p33', 'item-44']) {
  for (const entry of ['boardJump', 'effectJump']) test(entry + ' applies before navigation, pending=' + pending + ', ' + id, () => {
    const { context, nodes, events } = environment(pending);
    if (entry === 'boardJump') context.boardJump(id); else context.effectJump('topic-aa', id);
    assert.equal(events.filter(e => e === 'apply').length, pending ? 1 : 0);
    assert.ok(events.includes('scroll:' + id));
    if (pending) assert.equal(events[0], 'apply');
    assert.equal(Object.keys(context.boardPending).length, 0);
    if (pending) assert.equal(context.reconciledOrder, id === 'topic-aa');
    if (entry === 'effectJump') assert.ok(events.includes('focus:' + id));
  });
}

test('explicit topic routes opt in only for the requested destination, including held conversation docks', async () => {
  const { context: c, nodes, events } = environment(false);
  const topic = nodes['topic-aa'], calls = [];
  c.window.wbHistory.navigate = (n, opts) => calls.push([n.id, opts.alignBottom === true, opts.behavior, opts.keep]);
  c.window.WsCards = { convo: { holds: n => n === topic }, unfoldTopic() {} };
  c.grid = {};
  c.tabShown = () => false;
  c.setTab = tab => events.push('tab:' + tab);
  c.boardJump(topic.id);
  assert.deepEqual(events, [], 'held topic stays in the conversation dock without scrollIntoView');
  c.effectJump(topic.id, topic.id);
  await c.palettePick({ kind: 'board-topic', topic: 'topic' });
  await c.palettePick({ kind: 'board-body', topic: 'topic' }); // no .tdoc
  c.boardQ = selector => selector === 'section.topic[data-topic]' ? [topic] : [];
  c.effectJump(topic.id, 'p44');
  c.effectJump(topic.id, 'e101', null, { boardWide: true });
  assert.deepEqual(calls, [true, true, true, false, false, false].map(bottom => [topic.id, bottom, 'instant', true]));
});

test('doc-frame routes validated topic jumps and preserves missing exact-target fallback', () => {
  const { context: c, events } = environment(false);
  const source = readAssetSource('wsdashboard', 'dashboard-frames-nav.js');
  const start = source.indexOf('  window.addEventListener("message"');
  const listener = source.slice(start, source.indexOf('\n  });', start) + 6);
  const frame = { getAttribute: () => 'frame' };
  c.docFrame = () => frame;
  c.convoFrame = c.routerFrame = () => false;
  c.window.addEventListener = (_, fn) => { c.receive = fn; };
  c.window.wbHistory.navigate = (n, opts) => events.push([n.id, opts.alignBottom === true]);
  vm.runInContext(func(source, 'str') + listener, c);
  for (const payload of [{ id: 'topic-aa' }, { topic: 'topic-aa', id: 'topic-aa' }, { topic: 'topic-aa', id: 'p44' }]) {
    c.receive({ data: { wbDoc: 'jump', docKey: 'frame', ...payload } });
  }
  assert.deepEqual(events.filter(Array.isArray), [['topic-aa', true], ['topic-aa', true], ['topic-aa', false]]);
});

test('invalid board navigation and session palette navigation do not apply updates', () => {
  const { context, events } = environment(true);
  context.boardJump('p0'); context.effectJump('other/session', 'p33');
  context.go = () => events.push('session'); context.palettePick({ kind: 'session', href: '/s/other' });
  assert.deepEqual(events, ['session']);
  assert.equal(Object.keys(context.boardPending).length, 1);
});

for (const pending of [false, true]) test('palette and topic-note navigation use the same apply hook, pending=' + pending, async () => {
  for (const entry of ['palette', 'note']) {
    const { context, nodes, events } = environment(pending);
    if (entry === 'palette') await context.palettePick({ kind: 'board-topic', topic: 'topic' });
    else {
      context.topicNote = () => ({ hidden: false, closest: () => nodes['topic-aa'], focus() { events.push('note'); } });
      context.focusTopicNote('topic');
    }
    assert.equal(events.filter(e => e === 'apply').length, pending ? 1 : 0);
    assert.ok(events.includes('scroll:topic-aa'));
    if (pending) {
      assert.equal(events[0], 'apply');
      assert.equal(context.reconciledOrder, entry === 'palette');
    }
  }
});

for (const entry of ['fragment', 'effect', 'palette']) test(entry + ' delegates its resolved target to board navigation after selecting the board', async () => {
  const { context, nodes, events } = environment(false);
  context.grid = {}; context.live = true;
  context.tabShown = () => false;
  context.setTab = tab => events.push('tab:' + tab);
  context.window.wbHistory.navigate = node => { events.push('navigate:' + node.id); return node; };
  if (entry === 'fragment') context.boardJump('topic-aa');
  else if (entry === 'effect') context.effectJump('topic-aa', 'topic-aa');
  else await context.palettePick({ kind: 'board-item', topic: 'topic', id: '44' });
  const id = entry === 'palette' ? 'item-44' : 'topic-aa';
  assert.ok(events.includes('navigate:' + id));
  assert.ok(!events.includes('scroll:' + id), 'the helper owns landing geometry');
  if (entry !== 'fragment') assert.ok(events.indexOf('tab:board') < events.indexOf('navigate:' + id));
});

test('palette retained entry relies on history materialization and preserves palette focus', async () => {
  const { context, events } = environment(false);
  context.window.wbHistory.navigate = node => { events.push('navigate:' + node.id); return node; };
  await context.palettePick({ kind: 'board-entry', topic: 'topic', entry: 'p33' }, { keep: true });
  assert.ok(events.includes('load:p33'));
  assert.ok(events.includes('navigate:p33'), 'seekPalette owns navigation');
  assert.ok(!events.includes('focus:p33'));
});

for (const entry of ['fragment', 'effect']) test(entry + ' selects the board before materializing and resolves item/check aliases', () => {
  const { context, nodes, events } = environment(false);
  nodes['check-44'] = nodes['item-44']; nodes['check-44'].id = 'check-44'; delete nodes['item-44'];
  context.grid = {}; context.tabShown = () => false;
  context.setTab = tab => events.push('tab:' + tab);
  context.window.wbHistory.navigate = node => { events.push('navigate:' + node.id); return node; };
  if (entry === 'fragment') context.boardJump('item-44');
  else context.effectJump('topic-aa', 'item-44');
  assert.equal(events[0], 'tab:board');
  assert.ok(events.includes('navigate:check-44') || events.includes('load:check-44'));
});

for (const entry of ['fragment', 'effect']) test(entry + ' waits for a lazy check alias before landing', async () => {
  const { context, nodes, events } = environment(false);
  const target = nodes['item-44']; target.id = 'check-44'; delete nodes['item-44'];
  let finish, loaded = false;
  const pending = new Promise(resolve => { finish = resolve; });
  context.window.wbHistory.loadTarget = (root, id) => {
    events.push('load:' + id);
    if (id === 'check-44' && loaded) { nodes[id] = target; events.push('land:' + id); return target; }
    return null;
  };
  context.window.wbHistory.loading = id => id === 'check-44' && !loaded ? pending : null;
  context.loadClosed = () => { throw Error('alias lookup must not fetch closed topics'); };
  const results = [];
  if (entry === 'fragment') assert.equal(context.boardJump('item-44'), true);
  else context.effectJump('topic-aa', 'item-44', (topic, exact) => results.push([topic, exact]));
  assert.deepEqual(results, []);
  assert.ok(!events.includes('land:check-44'));
  loaded = true; finish(true);
  await new Promise(resolve => setImmediate(resolve));
  assert.ok(events.includes('land:check-44'));
  if (entry === 'effect') assert.deepEqual(results, [[true, true]]);
});

test('a consumed board link is not handled a second time', () => {
  assert.match(dashboard, /if \(e\.defaultPrevented \|\| !a \|\| !inBoard\(a\)/);
});

for (const pending of [false, true]) test('a host-rendered #p link click reaches boardJump past form.js, pending=' + pending, () => {
  const { context, nodes, oldNodes, events } = environment(pending);
  const unfolded = [];
  context.window.WsCards = { unfoldTopic: n => unfolded.push(n.id) };
  vm.runInContext(func(dashboard, 'boardLinkClick') + 'window.wbBoardJump = boardJump;', context);
  // form.js binds the board's in-page links; its listener runs first (on the anchor).
  const listeners = [];
  const anchor = { hasAttribute: () => false, getAttribute: k => (k === 'href' ? '#p33' : null), addEventListener: (t, fn) => listeners.push(fn) };
  anchor.closest = sel => (sel === 'a[href]' ? anchor : null);
  const inBoard = context.inBoard;
  context.inBoard = n => n === anchor || inBoard(n);
  context.once = () => true;
  context.q = () => [anchor];
  vm.runInContext(func(readAssetSource('wswhiteboard', 'form.js'), 'inPageLinks'), context);
  context.inPageLinks({});
  context.q = () => [];
  // The mounted (possibly stale) panel form.js would otherwise navigate to.
  context.window.wbHistory.resolveTarget = id => (pending ? oldNodes : nodes)[id];
  context.window.wbHistory.navigate = () => events.push('form-navigate');
  const e = { target: anchor, button: 0, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
  assert.equal(listeners.length, 1);
  listeners.forEach(fn => fn(e));
  assert.equal(e.defaultPrevented, false, 'form.js leaves the click to the dashboard');
  context.boardLinkClick(e);
  assert.equal(e.defaultPrevented, true);
  assert.ok(!events.includes('form-navigate'));
  if (pending) assert.equal(events[0], 'apply');
  assert.ok(events.includes('scroll:p33'), 'lands on the live node');
  assert.deepEqual(unfolded, ['p33'], 'the destination topic unfolds');
  assert.equal(Object.keys(context.boardPending).length, 0);
});

test('boardJump quiet option preserves panel folds and forwards quiet to loadTarget', () => {
  const { context, nodes, events } = environment(false);
  const seenOpts = [];
  const panel = { tagName: 'DIV', open: false, matches: s => s === '.entry-panel', parentNode: nodes['topic-aa'],
    classList: { contains: c => c === 'entry-panel' } };
  context.wbPanelApi = () => ({ isOpen: p => p.open, setOpen: (p, on) => { p.open = on; } });
  const entry = { id: 'e42', tagName: 'ARTICLE', isConnected: true, parentNode: panel,
    closest: s => (s === '.wb-history' ? {} : s === '.wb-pair-reply' ? null : nodes['topic-aa']),
    classList: { contains: () => false }, hasAttribute: () => false };
  nodes.e42 = entry;
  const origInBoard = context.inBoard;
  context.inBoard = n => n === entry || n === panel || origInBoard(n);
  context.window.wbHistory.loadTarget = (root, id, unfold, fetched, opts) => {
    seenOpts.push(opts || null);
    events.push('load:' + id);
    return nodes[id] || null;
  };
  assert.equal(context.boardJump('e42', { quiet: true }), entry);
  assert.deepEqual(seenOpts.map(o => o && o.quiet), [true]);
  assert.equal(panel.open, false, 'quiet boardJump keeps panel disclosure closed');
  assert.equal(context.boardJump('e42'), entry);
  assert.deepEqual(seenOpts.map(o => o && o.quiet), [true, false]);
  assert.deepEqual(seenOpts.map(o => o.keep), [true, true]);
  assert.equal(panel.open, true, 'non-quiet boardJump opens panel disclosure');
});

// Use the real admission gate, virtual cache, history claim and final landing.
function latestJump() {
  const { context: c, events } = environment(false);
  const sec = makeTopic('aa');
  const { ctx, board, bcol } = loadVirtualWorld([sec]);
  bcol.scrollTop = 137;
  function pair(root) {
    const reply = makeEl('div', { class: 'wb-pair-reply', id: 'e42', 'data-entry': 'e42' });
    root.appendChild(makeEl('div', { class: 'entry-panel' }, [makeEl('div', { class: 'entry-body' }), reply]));
    return reply;
  }
  Object.assign(c, {
    $: ctx.$, boardBoxes: () => [board], boardQ: () => [], inBoard: node => board.contains(node),
    virtualHydrateForTarget: ctx.virtualHydrateForTarget,
    wbPanelApi: () => ({ setOpen: () => events.push('open-panel') }),
    targets: new Map(), seeks: new Set(), seekHold() {}, historyEpoch: 0, fetchFailures: 0,
    rangeBoard: () => board, resume: (_, run) => run(), isStub: () => false,
    lazyIn: () => false, deferredPending: () => [],
    materialize(root, id) {
      const node = root.querySelector('#' + id);
      // The virtual DOM fixture implements add/remove but lacks the flash toggle.
      if (node) node.classList.toggle = (name, on) => {
        if (on) node.classList.add(name);
        else node.classList.remove(name);
        return on;
      };
      return node;
    },
    navigate(node, opts) {
      assert.notEqual(opts.alignBottom, true, 'latest entry keeps the exact landing');
      events.push('land:' + node.id + ':' + opts.keep);
    },
  });
  vm.runInContext(['valid', 'loadTarget', 'loading', 'landTarget', 'openTarget'].map(name => func(stream, name)).join(''), c);
  c.window.WsBoardScroll = { owns: () => true, jump: () => events.push('fallback') };
  c.window.wbHistory = {
    loadTarget(root, id, unfold, fetched, opts) {
      events.push('lookup:' + id + ':' + fetched);
      return c.loadTarget(root, id, unfold, fetched, opts);
    },
    loading: c.loading, navigate: () => events.push('fallback'),
  };
  const jump = () => c.boardJump('e42', { onMiss: () => events.push('miss') });
  return { c, ctx, sec, bcol, events, pair, jump };
}

function latestFooterJump() {
  const h = latestJump(), { c, sec, events } = h;
  const pager = readAssetSource('wswhiteboard', 'pill-pager.js');
  const rec = { topic: sec, bar: { isConnected: true }, stopped: false };
  sec.setAttribute('data-latest-message-entry', 'e41');
  c.st = {};
  c.console = { warn: (...args) => events.push(args) };
  c.window.wbBoardJump = c.boardJump;
  vm.runInContext(['latestEntry', 'jumpLatest'].map(name => func(pager, name)).join(''), c);
  return { ...h, rec, click: () => c.jumpLatest(new WeakRef(rec), false) };
}

for (const held of [false, true]) test('latest footer resolves after admission and freezes through history retry, held=' + held, async () => {
  const { c, sec, events, click } = latestFooterJump();
  const callbacks = [], load = Promise.withResolvers();
  let holding = held, flushes = 0;
  c.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn) };
  c.boardFlushViewed = options => {
    if (options?.keep) return;
    flushes++;
    sec.setAttribute('data-latest-message-entry', 'e42');
    events.push('apply');
  };
  c.lazyIn = () => true;
  c.hydrateTarget = () => load.promise;
  click();
  if (held) {
    assert.deepEqual(events, [], 'no lookup before admission');
    holding = false;
    callbacks.splice(0).forEach(fn => fn());
  }
  assert.deepEqual(events, ['apply', 'lookup:e42:false']);
  assert.equal(flushes, 1, 'the pager does not double gate admission');
  sec.setAttribute('data-latest-message-entry', 'e43');
  sec.appendChild(makeEl('article', { id: 'e42' }));
  load.resolve(1);
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(events, ['apply', 'lookup:e42:false', 'lookup:e42:true', 'land:e42:true']);
  assert.equal(flushes, 1, 'retry keeps the admitted snapshot');
});

for (const current of ['e42', 'e0', 'p42', null]) test('latest footer diagnoses its valid resolved target or initial fallback: ' + current, () => {
  const { c, sec, events, click } = latestFooterJump();
  c.boardFlushViewed = () => {
    if (current === null) sec.isConnected = false;
    else sec.setAttribute('data-latest-message-entry', current);
  };
  click();
  const target = current === 'e42' ? 'e42' : 'e41';
  assert.equal(events[0], 'lookup:' + target + ':false');
  if (current !== null) assert.deepEqual(events[1], ['Latest message unavailable', sec.getAttribute('data-topic'), target]);
  else assert.equal(events.length, 1, 'unmounted footer suppresses diagnostics');
});

test('boardJump reports a live terminal miss synchronously once without moving the reader', () => {
  const { jump, bcol, events } = latestJump();
  jump();
  assert.deepEqual(events, ['lookup:e42:false', 'miss']);
  assert.equal(bcol.scrollTop, 137);
});

test('boardJump hydrates a virtual paired reply and lands on the fresh band once', () => {
  const { jump, c, ctx, sec, pair, events } = latestJump();
  const old = pair(sec);
  assert.equal(ctx.virtualCollapse(sec), true);
  assert.equal(c.$('e42'), null);
  const target = jump();
  assert.equal(target, c.$('e42'));
  assert.notEqual(target, old);
  assert.ok(target.classList.contains('wb-pair-reply'));
  assert.ok(target.classList.contains('flash'));
  assert.deepEqual(events, ['lookup:e42:false', 'land:e42:true']);
});

for (const [outcome, after] of [
  ['found', ['lookup:e42:true', 'land:e42:true']],
  ['missing', ['miss']],
  ['rejected', ['miss']],
  ['replaced', ['lookup:e42:true', 'miss']],
  ['cancelled', []],
  ['superseded', ['lookup:e43:false', 'land:e43:true']],
]) {
  test('boardJump claims pending history and respects its outcome: ' + outcome, async () => {
    const { jump, c, sec, pair, bcol, events } = latestJump();
    const load = Promise.withResolvers();
    c.lazyIn = () => true;
    c.hydrateTarget = () => load.promise;
    if (outcome === 'replaced') {
      // Remove the loaded target after history resolves, before boardJump retries.
      c.window.wbHistory.loading = id => c.loading(id).then(ok => {
        c.$(id).remove();
        return ok;
      });
    }
    assert.equal(jump(), true);
    assert.deepEqual(events, ['lookup:e42:false']);
    const attempt = c.boardJump.attempt;
    if (outcome === 'cancelled') c.cancelBoardJump();
    if (outcome === 'superseded') {
      sec.appendChild(makeEl('article', { id: 'e43' }));
      c.boardJump('e43');
    }
    if (['found', 'replaced', 'superseded'].includes(outcome)) pair(sec);
    if (outcome === 'rejected') load.reject(new Error('history unavailable'));
    else load.resolve(1);
    // Drain the load, claim and boardJump promise reactions in this turn.
    await new Promise(resolve => setImmediate(resolve));
    assert.deepEqual(events, ['lookup:e42:false', ...after]);
    assert.equal(attempt.controller.signal.aborted, outcome === 'cancelled' || outcome === 'superseded');
    assert.equal(bcol.scrollTop, 137);
  });
}

for (const found of [true, false]) test('boardJump awaits a stub fill before landing or reporting a miss, found=' + found, async () => {
  const { jump, c, ctx, sec, pair, events, bcol } = latestJump();
  sec.children[1].remove();
  sec.setAttribute('data-wb-stub', '1');
  sec.setAttribute('data-wb-virtual', '1');
  const fill = Promise.withResolvers();
  Object.assign(c, {
    boardStubs: () => [sec], topicKey: ctx.topicKey, stubState: null, stubLoadingApply() {},
    boardStubLoadAll: () => fill.promise, stubFlushAsync: () => Promise.resolve(0),
  });
  c.BoardViewport.generation = () => 1;
  vm.runInContext(['stubSt', 'stubSession', 'stubCurrent', 'stubAttemptAlive', 'stubLoading', 'boardStubWait']
    .map(name => func(dashboard, name)).join(''), c);
  assert.equal(jump(), true);
  assert.deepEqual(events, ['lookup:e42:false']);
  assert.equal(c.stubState.loading, 1);
  if (found) {
    const incoming = makeTopic('aa');
    pair(incoming);
    assert.equal(ctx.virtualInstallStub('aa', incoming), true);
    fill.resolve(1);
  } else fill.reject(new Error('stub unavailable'));
  await c.stubState.wait;
  assert.equal(c.stubState.loading, 0);
  assert.equal(c.boardJump.attempt.stubPending, 0);
  assert.deepEqual(events, found ? ['lookup:e42:false', 'lookup:e42:false', 'land:e42:true'] : ['lookup:e42:false', 'miss']);
  assert.equal(bcol.scrollTop, 137);
});

test('boardJump defers a closed-page miss until the failed request releases its cursor', async () => {
  const { jump, c, events, bcol } = latestJump();
  const more = makeEl('button', { 'data-closed-next': '10' });
  const page = Promise.withResolvers();
  c.boardQ = selector => selector === 'button.closed-more[data-closed-next]' ? [more] : [];
  c.boardImageStamp = () => 1;
  c.boardSwapGen = 1;
  c.rid = 'session';
  c.fetch = c.window.fetch = () => page.promise;
  vm.runInContext(func(dashboard, 'loadClosed'), c);
  assert.equal(jump(), true);
  assert.equal(more.disabled, true);
  assert.deepEqual(events, ['lookup:e42:false']);
  page.resolve({ ok: false, status: 503 });
  await more.wbClosedLoad;
  assert.equal(more.disabled, false);
  assert.deepEqual(events, ['lookup:e42:false', 'miss']);
  assert.equal(bcol.scrollTop, 137);
});

test('boardJump keeps a held miss silent and drops the superseded destination on gate release', () => {
  const { jump, c, sec, events } = latestJump();
  let holding = true;
  const callbacks = [];
  c.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn) };
  assert.equal(jump(), true);
  sec.appendChild(makeEl('article', { id: 'e43' }));
  c.boardJump('e43');
  assert.equal(callbacks.length, 1);
  assert.deepEqual(events, []);
  holding = false;
  callbacks[0]();
  assert.deepEqual(events, ['lookup:e43:false', 'land:e43:true']);
});

test('explicit recap resolves its applied topic before materializing the target', () => {
  const { context, nodes, events } = environment(true);
  const old = nodes['topic-aa'];
  context.document = { getElementById: id => nodes[id] };
  context.cancel = () => {}; context.FLASH = 2000;
  context.window.clearTimeout = () => {}; context.window.setTimeout = () => 1;
  context.window.wbHistory.loadTarget = (root, id) => {
    assert.equal(root, nodes['topic-aa']); events.push('materialize'); nodes[id].scrollIntoView(); return nodes[id];
  };
  vm.runInContext(func(readAssetSource('wswhiteboard', 'stream.js'), 'jump'), context);
  context.jump({ closest: () => old, getAttribute: () => 'p33' });
  assert.deepEqual(events, ['apply', 'materialize', 'scroll:p33']);
});

test('automatic history restoration does not acknowledge pending updates', () => {
  const { context, nodes, events } = environment(false);
  context.boardPending = { T: 'edit' };
  context.document = {}; context.valid = () => true;
  context.materialize = () => { events.push('materialize'); return nodes.p33; };
  context.openTarget = () => {}; context.panelState = null; context.navigate = n => n.scrollIntoView();
  vm.runInContext(func(readAssetSource('wswhiteboard', 'stream.js'), 'landTarget') + func(readAssetSource('wswhiteboard', 'stream.js'), 'loadTarget'), context);
  context.loadTarget(nodes['topic-aa'], 'p33');
  assert.deepEqual(events, ['materialize', 'scroll:p33']);
  assert.equal(Object.keys(context.boardPending).length, 1);
});

for (const entry of ['palette', 'effect', 'fragment']) test('Overview defers explicit ' + entry + ' navigation, then applies before lookup', async () => {
  const { context, events } = environment(true), callbacks = [];
  let holding = true;
  context.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn),
    exit: (target, done) => callbacks.push(done), pick: () => false };
  let picked;
  if (entry === 'palette') picked = context.palettePick({ kind: 'board-topic', topic: 'topic' });
  else if (entry === 'effect') context.effectJump('topic-aa', 'p33');
  else assert.equal(context.boardJump('p33'), true);
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(callbacks.length, 1);
  assert.ok(!events.some(e => e.startsWith('scroll:')));
  holding = false; callbacks.shift()();
  await picked;
  assert.equal(events[0], 'apply');
  assert.ok(events.includes('scroll:' + (entry === 'palette' ? 'topic-aa' : 'p33')));
  assert.equal(Object.keys(context.boardPending).length, 0);
});

test('direct Overview target selection applies before landing on its fresh identity', () => {
  const { context, nodes, events } = environment(true);
  let holding = true;
  context.window.WsOverview = { holding: () => holding, after: fn => { holding = false; fn(); } };
  Object.assign(context, {
    o: { place() {}, toolbar: null }, on: true, preview: null, agentsCtrl: null,
    root: { removeAttribute() {} },
    ITEM: 'section.topic',
    keyOf: n => ({ topic: n.id }),
    findBoardNode: key => nodes[key.topic],
    unbindPreviewCancel() {}, teardownPreview() {}, unmountOverlay() {},
    save() {}, changed() {}, notifyDone() { holding = false; },
    clearance: () => 0, keep: () => events.push('competing keep'), flash() {},
  });
  context.window.WsBoardAnchor = {
    free: () => false, bounded: () => false,
    select(n, opts) { events.push(['select', n === nodes['topic-aa'], opts.alignBottom, opts.keep, opts.force]); },
  };
  const source = readAssetSource('wsdashboard', 'overview.js');
  vm.runInContext(func(source, 'overviewStep') + func(source, 'resolveTarget') + func(source, 'commitLand') + func(source, 'exit'), context);
  context.exit(nodes['topic-aa']);
  assert.equal(context.on, false);
  assert.deepEqual(events, ['apply', ['select', true, true, true, true], 'focus:topic-aa']);
});

test('held navigation shares one overview exit and only the latest jump survives', () => {
  const { context: c, events } = environment(true);
  const callbacks = [];
  let holding = true;
  c.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn) };
  for (let i = 0; i < 10; i++) c.boardJump('p33');
  c.boardJump('item-44');
  assert.equal(callbacks.length, 1);
  assert.ok(c.boardAfterApply.overviewNav);
  holding = false;
  callbacks.shift()();
  assert.deepEqual(events, ['apply', 'load:item-44', 'scroll:item-44']);
  assert.equal(c.boardAfterApply.length, 0);
  assert.equal(c.boardAfterApply.overviewNav, null);
});

test('edit-held overview exit completes cleanup immediately without a navigation queue', () => {
  const { context: c, nodes, events } = heldBoard();
  const preview = nodes['topic-aa'];
  preview.removeAttribute = name => events.push('remove:' + name);
  Object.assign(c, {
    o: { place() {}, toolbar: null }, on: true, preview: { node: preview }, agentsCtrl: null,
    root: { removeAttribute() {} }, ITEM: 'section.topic',
    keyOf: () => ({ topic: 'beta' }), matchesKey: () => true,
    findBoardNode: key => key ? preview : null,
    unbindPreviewCancel() {}, teardownPreview() {}, unmountOverlay() {},
    save() {}, changed() {}, notifyDone() {},
    flash() {},
  });
  c.window.WsBoardAnchor = { bounded: () => true, select(n, opts) { events.push(['select', n === preview, opts.alignBottom]); } };
  const source = readAssetSource('wsdashboard', 'overview.js');
  vm.runInContext(func(source, 'overviewStep') + func(source, 'resolveTarget') + func(source, 'commitLand') + func(source, 'exit'), c);
  c.exit(preview, () => events.push('done'));
  assert.deepEqual(events, [['select', true, true], 'remove:data-overview-live', 'focus:topic-aa', 'done']);
  assert.equal(c.boardAfterApply.length, 0);
});

test('pill segment rematerializes an applied history target rather than scrolling a detached node', () => {
  const { context, nodes, events } = environment(true);
  const old = {
    id: 'item-44', isConnected: true,
    getAttribute(key) { return key === 'data-id' ? '0044' : key === 'id' ? this.id : null; }
  };
  const apply = context.window.wbPill.apply;
  context.st = context.window.wbPill;
  context.st.apply = function (retry) {
    const ready = apply(retry);
    if (ready) old.isConnected = false;
    return ready;
  };
  context.target = { top: { open: old } }; context.d = context.doc;
  context.d.getElementById = () => null; // The revised row is in an inert gap.
  context.d.querySelectorAll = () => [];
  nodes['item-44'] = {
    id: 'item-44',
    getAttribute(key) { return key === 'data-id' ? '0044' : key === 'id' ? this.id : null; },
    scrollIntoView() { events.push('scroll:item-44'); }
  };
  context.window.wbHistory.loadTarget = (root, id) => { events.push('materialize:' + id); nodes[id].scrollIntoView(); return nodes[id]; };
  const source = readAssetSource('wswhiteboard', 'pill.js');
  vm.runInContext('var ASK_SELECTOR = ".card.policy[id^=\\"item-\\"]";' + func(source, 'itemKey') + func(source, 'click'), context);
  context.click('top')({ target: { closest(selector) { return selector === '.oq-seg' ? { getAttribute: () => 'open' } : null; } } });
  assert.deepEqual(events, ['apply', 'materialize:item-44', 'scroll:item-44']);
});

test('held navigation uses the original pill target ID after segment and node replacement', () => {
  const { context: c, nodes, events } = heldBoard();
  c.st = c.window.wbPill;
  let holding = true;
  const callbacks = [];
  c.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn) };
  c.target = { top: { open: nodes['item-44'] } };
  c.d = { getElementById: id => nodes[id] };
  vm.runInContext('var ASK_SELECTOR = ".card.policy[id^=\\"item-\\"]";' + func(readAssetSource('wswhiteboard', 'pill.js'), 'itemKey') + func(readAssetSource('wswhiteboard', 'pill.js'), 'click'), c);
  const event = { target: { closest: sel => sel === '.oq-seg' ? { getAttribute: () => 'open' } : null } };
  c.click('top')(event);
  assert.ok(c.boardAfterApply.overviewNav);
  event.target = null;
  c.target.top.open = nodes.p33;
  nodes['item-44'].isConnected = false;
  nodes['item-44'] = { id: 'item-44', scrollIntoView() { events.push('fresh'); } };
  holding = false;
  callbacks.shift()();
  c.boardApplied();
  assert.deepEqual(events, ['fresh']);
  assert.deepEqual(c.boardPending, { alpha: 'edit' });
  assert.equal(c.boardAfterApply.overviewNav, null);
});

test('boardJump accepts any positive decimal item/check id', () => {
  for (const id of ['item-1234567', 'check-98765432101']) {
    const { context, nodes, events } = environment(false);
    nodes[id] = nodes['item-44']; nodes[id].id = id; delete nodes['item-44'];
    assert.ok(context.boardJump(id), id + ' is navigable');
    assert.ok(events.includes('scroll:' + id));
  }
});

for (const outcome of ['found', 'missing', 'superseded']) test('effect jump waits for evicted body: ' + outcome, async () => {
  const { context, nodes, events } = environment(false);
  const target = nodes.p33;
  delete nodes.p33;
  const topic = nodes['topic-aa'];
  let loading = true, finish;
  topic.hasAttribute = key => key === 'data-topic' || (key === 'data-wb-stub' && loading);
  const pending = new Promise(resolve => { finish = resolve; });
  context.window.WsBoardAnchor = { hydrate() {} };
  context.boardStubWait = () => pending;
  const results = [];
  context.effectJump('topic-aa', 'p33', (found, exact) => results.push([found, exact]));
  assert.deepEqual(results, [], 'no premature missing result');
  assert.ok(!events.includes('focus:topic-aa'));
  if (outcome === 'superseded') context.effectJump('topic-aa', 'item-44');
  loading = false;
  if (outcome !== 'missing') nodes.p33 = target;
  finish(1);
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(results, outcome === 'superseded' ? [] : [[true, outcome === 'found']]);
  assert.equal(events.includes('focus:p33'), outcome === 'found');
});

for (const opts of [{ revealOnly: true }, { open: false }]) test('reveal-only topic navigation focuses the section without opening the note editor (' + JSON.stringify(opts) + ')', () => {
  const { context: c, events, nodes } = heldBoard();
  c.window.wbHistory.navigate = (n, options) => events.push([n.id, options.alignBottom, options.keep, options.behavior]);
  nodes['topic-aa'].focus = options => { assert.equal(options.preventScroll, true); events.push('focus:topic-aa'); };
  c.focusTopicNote('beta', opts);
  assert.deepEqual(events[0], ['topic-aa', true, true, 'instant']);
  assert.ok(events.includes('focus:topic-aa'), 'topic section focused');
  assert.ok(!events.includes('pen'), 'no synthetic pen click');
  assert.ok(!events.includes('refocus'), 'no editor re-focus');
});

test('reveal-only navigation never re-focuses an already-open note editor', () => {
  const { context: c, events } = heldBoard();
  c.window.WsBoardAnchor = { owner: n => n, select: (n, opts) => events.push(['edit', !!opts.alignBottom]) };
  c.focusTopicNote('beta');
  assert.deepEqual(events[0], ['edit', false]);
  assert.equal(events.filter(e => e === 'pen').length, 1, 'explicit action opens the editor');
  c.focusTopicNote('beta', { revealOnly: true });
  assert.equal(events.filter(e => e === 'pen').length, 1, 'no second pen click');
  assert.equal(events.filter(e => e === 'refocus').length, 0, 'open editor is not re-focused');
  assert.ok(events.includes('focus:topic-aa'), 'topic section takes focus');
});

test('reveal-only opts survive the beforeNavigate gate continuation', async () => {
  const { context: c, events } = heldBoard();
  const callbacks = [];
  let holding = true;
  c.window.WsOverview = { holding: () => holding, after: fn => callbacks.push(fn) };
  c.window.WsBoardVirtual = { holdTarget: name => () => events.push('release:' + name) };
  const alpha = c.palettePick({ kind: 'board-topic', topic: 'alpha' });
  c.focusTopicNote('beta', { revealOnly: true });
  assert.equal(callbacks.length, 1, 'navigation held by the gate');
  await alpha;
  holding = false;
  callbacks.shift()();
  assert.ok(events.includes('scroll:topic-aa'), 'topic revealed after the gate');
  assert.ok(events.includes('focus:topic-aa'), 'topic section focused after the gate');
  assert.ok(!events.includes('pen'), 'deferred reveal still never clicks the pen');
  assert.ok(!events.includes('refocus'), 'deferred reveal still never re-focuses the editor');
});

function topicHashPage() {
  const h = environment(false), { context: c, events } = h;
  const frames = [], disposers = new Set(), listeners = new Map();
  c.doc.addEventListener = (type, fn) => listeners.set(type, fn);
  c.doc.removeEventListener = type => listeners.delete(type);
  c.window.wbHistory.navigate = (n, opts) => events.push([n.id, opts.alignBottom, opts.behavior]);
  Object.assign(c, {
    location: { hash: '', pathname: '/s/A', search: '' }, shHidden: false, pendingTopicHash: null,
    sessionScoped(fn) { disposers.add(fn); return fn; }, sessionUnscope(fn) { disposers.delete(fn); },
    sessionRaf(fn) { frames.push(fn); },
  });
  vm.runInContext(['parseTopicHash', 'topicJumpFromHash', 'boardFragmentJump'].map(name => func(dashboard, name)).join(''), c);
  return { ...h, frames, listeners, disposers };
}

test('topic fragment waits for boot and lands once while exact hashes still use boardJump', () => {
  const { context: c, events } = topicHashPage();
  c.location.hash = '#topic-aa';
  c.boardFragmentJump();
  assert.deepEqual(events, []);
  c.topicJumpFromHash();
  assert.deepEqual(events, [['topic-aa', true, 'instant']]);
  c.location.hash = '#p33';
  assert.equal(c.topicJumpFromHash(), false);
  c.boardFragmentJump();
  assert.deepEqual(events.slice(1), ['load:p33', 'scroll:p33']);
  c.location.hash = '#ws-topic=%74opic';
  c.window.history = { replaceState: (_, __, url) => events.push(url) };
  c.topicJumpFromHash();
  assert.deepEqual(events.slice(3), [['topic-aa', true, 'instant'], 'focus:topic-aa', '/s/A']);
});

for (const hash of ['#ws-topic=topic', '#topic-aa', '#entry=X', '']) test('cached shell reopen routes only explicit topic hashes, hash=' + hash, () => {
  const { context: c, events, frames, listeners, disposers } = topicHashPage();
  c.shHidden = true;
  const f = { rid: 'A', path: '/s/A', hash };
  const child = { location: c.location, wsTopicJumpFromHash: c.topicJumpFromHash, wsEntryJumpFromHash: h => events.push(h) };
  const host = vm.createContext({
    rid: 'A', window: { WsShell: { cacheLimit: 2 } }, shHistoryIndex: () => 0,
    shFrames: [{ ready: true, f, el: { contentWindow: child } }], shShow() {},
  });
  vm.runInContext(func(dashboard, 'shStart'), host);
  host.shStart(f, false);
  assert.deepEqual(events, hash === '#entry=X' ? [hash] : []);
  if (hash && hash !== '#entry=X') {
    c.shHidden = false;
    listeners.get('ws-page-visibility')();
    assert.deepEqual(events, [], 'wait for shown frame layout');
    frames.shift()();
    assert.deepEqual(events[0], ['topic-aa', true, 'instant']);
    assert.equal(events.length, hash.startsWith('#ws-topic=') ? 2 : 1);
  }
  assert.equal(listeners.size + frames.length + disposers.size, 0);
});

test('a newer explicit destination supersedes an outstanding cached topic replay', () => {
  const { context: c, events, frames, listeners, disposers } = topicHashPage();
  c.shHidden = true;
  c.topicJumpFromHash('#ws-topic=topic');
  c.shHidden = false;
  listeners.get('ws-page-visibility')();
  c.topicJumpFromHash('#topic-aa');
  frames.shift()();
  assert.deepEqual(events, [['topic-aa', true, 'instant']]);
  assert.equal(listeners.size + disposers.size, 0);
});

test('userAlertGo same-session branch is reveal-only; cross-session and shell routes use the topic hash', () => {
  const { context: c, events } = environment(false);
  const source = readAssetSource('wsdashboard', 'dashboard-notifications.js');
  vm.runInContext(func(source, 'userAlertGo'), c);
  c.rid = 'sess1';
  c.saveDraft = () => events.push('save');
  c.notifGo = id => events.push('notifGo:' + id);
  c.focusTopicNote = (ref, opts) => events.push(['focus', ref, opts]);
  c.go = url => events.push(['go', url]);
  c.shell = false;
  c.userAlertGo('sess1', 'Plan');
  assert.equal(events.length, 1, 'direct same-session jump reveals only');
  assert.equal(events[0][0], 'focus');
  assert.equal(events[0][1], 'Plan');
  assert.equal(events[0][2] && events[0][2].revealOnly, true, 'revealOnly opts forwarded');
  events.length = 0;
  c.userAlertGo('other', 'Plan');
  assert.deepEqual(events, ['save', ['go', '/s/other#ws-topic=Plan']], 'cross-session saves the draft and routes by hash');
  events.length = 0;
  c.shell = true;
  c.userAlertGo('sess1', 'Plan');
  assert.deepEqual(events, [['go', '/s/sess1#ws-topic=Plan']], 'shell same-session routes by hash (cached-frame replay)');
  events.length = 0;
  c.userAlertGo('sess1', '');
  assert.deepEqual(events, ['notifGo:sess1'], 'topic-less jump keeps session navigation');
});
