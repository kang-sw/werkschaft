const { test, fs, assert, vm, path, readAssetSource, wbDir, prelude, defaultStreamBundle, createHarness, rowHtml, gapHtml, topicHtml, makeRowsRange } = require('./frontend-loaf-phase2-harness.cjs');

test('Delta Important 2: rehydrate retains identity-guarded unfilled snapshot while parse is queued behind another topic', async () => {
  const h = createHarness();
  const row1WithFold =
    '<div class="timeline-row" data-row="e1" data-count="1" data-from="e1" data-to="e1" data-h="100">' +
      '<article class="wb-entry" id="e1" data-entry="e1"><details data-key="fold-e1"></details></article>' +
    '</div>';
  const fullGapRows = row1WithFold + makeRowsRange(2, 15, 100);
  const targetFullHtml = topicHtml('target', { lazy: false, gapRows: fullGapRows, gapCount: 15, anchor: 16, anchorH: 100 });
  const targetLazyHtml = topicHtml('target', { lazy: true, gapRows: '', gapCount: 15, anchor: 16, anchorH: 100 });

  // Initial board: target has e1..e15 (1500px > 1000px WINDOW_PX) plus anchor e16, and reader had
  // owner-loaded e1 (outside bottom 1000px window) and opened fold-e1.
  const board0 = h.setDocument('<div id="r-board">' + targetFullHtml + '</div>');
  const sec0 = board0.querySelector('section.topic[data-topic="target"]');
  h.seenMap.set(sec0, { visible: true });
  h.visibleMap.set(sec0, true);
  h.window.wbHistory.restore(board0, [{
    key: 'target',
    shown: true,
    rows: ['e1', 'e16'],
    entries: ['e1', 'e16'],
    loaded: ['e1'],
    folds: [['fold-e1', true]],
    pending: [],
  }]);
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.ok(sec0.querySelector('.history-live > [data-row="e1"]'), 'initial board has owner-loaded e1 in live DOM');
  assert.equal(sec0.querySelector('details[data-key="fold-e1"]').open, true, 'initial board has fold-e1 open');

  const snap1 = h.window.wbHistory.capture(board0);
  assert.ok(snap1[0].entries.includes('e1'), 'snap1 captured owner-loaded e1');
  assert.ok(snap1[0].loaded.includes('e1'), 'snap1 recorded e1 as owner-loaded');

  // Refresh 1 delivers lazy target shell alongside blocker templates that will occupy hydrateQueue.
  const board1 = h.setDocument(
    '<div id="r-board">' +
      '<div id="target-wrap">' + targetLazyHtml + '</div>' +
      '<div id="blocker-wrap">' +
        '<template data-history-topic="blocker-1" data-lazy="1"></template>' +
        '<template data-history-topic="blocker-2" data-lazy="1"></template>' +
      '</div>' +
    '</div>'
  );
  const targetWrap = board1.querySelector('[id="target-wrap"]');
  const blockerWrap = board1.querySelector('[id="blocker-wrap"]');
  const sec1 = targetWrap.querySelector('section.topic[data-topic="target"]');
  h.seenMap.set(sec1, { visible: true });
  h.visibleMap.set(sec1, true);

  // Restore snap1 onto lazy target shell -> starts rehydrate fetch for target.
  h.window.wbHistory.restore(targetWrap, snap1);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1, 'target rehydrate fetch in flight');
  assert.equal(h.requests[0].query, 'name=target');
  const reqTarget1 = h.requests[0];

  // Occupy hydrateQueue with blocker-1 + blocker-2 so hydrateScheduled === 'slice' with blocker-2 queued.
  const blockerDone = h.window.wbHistory.hydrateAll(blockerWrap);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 2, 'blocker batch fetch in flight');
  h.requests[1].resolve([
    { name: 'blocker-1', html: topicHtml('blocker-1', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) },
    { name: 'blocker-2', html: topicHtml('blocker-2', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) },
  ]);
  await h.drainMicrotasks();
  assert.equal(h.idleQueue.size, 1, 'blocker-2 holds hydrateQueue on an idle slice');

  // Resolve target fetch 1 and drain microtasks WITHOUT draining idle slices:
  // target's response has resolved, but its hydrate+restore parse job is still queued behind blocker-2.
  reqTarget1.resolve([{ name: 'target', html: targetFullHtml }]);
  await h.drainMicrotasks();
  assert.ok(sec1.querySelector('.history-gap[data-lazy]'), 'target shell is still lazy while parse is queued behind blocker-2');

  // Refresh 2 captures target shell while target's parse job is queued:
  // carried() MUST still find snap1 in unfilled and preserve e1 + fold-e1!
  const snap2 = h.window.wbHistory.capture(targetWrap);
  assert.ok(snap2[0].entries.includes('e1'), 'snap2 preserved owner-loaded e1 while target parse was queued');
  assert.ok(snap2[0].rows.includes('e1'), 'snap2 preserved row e1 while target parse was queued');
  assert.ok(snap2[0].loaded.includes('e1'), 'snap2 preserved loaded e1 while target parse was queued');
  assert.deepEqual(snap2[0].folds.find(f => f[0] === 'fold-e1'), ['fold-e1', true], 'snap2 preserved open fold-e1');

  // Replace sec1 with refresh 2's lazy shell (sec2) and restore snap2 -> overwrites unfilled with snap2.
  const sec2 = h.parse(targetLazyHtml).querySelector('section.topic');
  sec1.remove();
  targetWrap.appendChild(sec2);
  h.seenMap.set(sec2, { visible: true });
  h.visibleMap.set(sec2, true);
  h.window.wbHistory.restore(targetWrap, snap2);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 3, 'refresh 2 started its own target rehydrate fetch');
  const reqTarget2 = h.requests[2];

  // Drain idle slices so blocker-2 and stale parse job from refresh 1 complete while reqTarget2 is still in flight.
  while (await h.stepIdle()) await h.drainMicrotasks();
  await blockerDone;
  // Identity guard check: stale refresh 1 completion must NOT have deleted refresh 2's unfilled entry.
  const snap2b = h.window.wbHistory.capture(targetWrap);
  assert.ok(snap2b[0].entries.includes('e1'), 'stale refresh-1 completion did not clear refresh-2 unfilled entry');

  // Resolve refresh 2's fetch and drain idle slices -> e1 and fold-e1 are restored into live DOM!
  reqTarget2.resolve([{ name: 'target', html: targetFullHtml }]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.ok(sec2.querySelector('.history-live > [data-row="e1"]'), 'owner-loaded e1 survived into restored live DOM');
  assert.ok(sec2.querySelector('[id="e1"]'), 'entry e1 present in restored live DOM');
  assert.equal(sec2.querySelector('details[data-key="fold-e1"]').open, true, 'fold-e1 open state survived into restored live DOM');
});

test('269 deferred templates resolve in one linear pass; template init never scans siblings', () => {
  const h = createHarness();
  const board = h.setDocument('<div id="r-board"><button class="closed-more"></button>' +
    Array.from({length: 269}, (_, i) => '<template data-history-topic="t' + i + '" data-lazy></template>').join('') + '</div>').querySelector('[id="r-board"]');
  const templates = board.querySelectorAll('template');
  let steps = 0, scans = 0;
  templates.forEach((tpl, i) => Object.defineProperty(tpl, 'previousElementSibling', {
    get() { steps++; return i ? templates[i - 1] : board.children[0]; }
  }));
  const query = board.querySelectorAll.bind(board);
  board.querySelectorAll = sel => { scans++; return query(sel); };
  h.window.wbHistory.init(board);
  h.stepFrame();
  assert.ok(steps <= 271, 'one sibling read per template, plus first host resolution: ' + steps);
  steps = 0; scans = 0;
  h.window.wbHistory.init(templates[0]);
  h.stepFrame();
  assert.equal(scans, 0, 'template-only init must not query parent');
  assert.ok(steps <= 2);
  const watch = h.watches.find(w => w.node === board.children[0] && !w.unwatched);
  assert.ok(watch);
  assert.equal(board.children[0]._wbDeferredTpls.size, 269);
});

test('morphBoard retains all 269 identical lazy templates and replaces changed attributes', () => {
  const source = readAssetSource('wsdashboard', 'dashboard-board.js');
  const fn = source.slice(source.indexOf('  function morphBoard('), source.indexOf('  // --- incremental board inputs'));
  function template(i, rev = '1') {
    const attrs = { 'data-history-topic': 't' + i, 'data-lazy': rev };
    return { nodeType: 1, tagName: 'TEMPLATE', attributes: Object.entries(attrs).map(([name,value]) => ({name,value})),
      getAttribute: k => attrs[k] ?? null, hasAttribute: k => k in attrs,
      classList: { contains: () => false }, matches: () => false };
  }
  const old = Array.from({length:269}, (_,i) => template(i));
  let incoming = Array.from({length:269}, (_,i) => template(i)), wanted;
  const c = vm.createContext({ Map, Array, Object, boardSwapGen: 0, boardSeen: {}, boardLone: Object.create(null), topicKey: () => null,
    boardNodes: () => incoming, frameKeep: () => [], frameGrafts: () => [], frameKept() {},
    window: { WsCards: { docked: () => [], weave: want => ({board: want, pins: []}), settle: (_,p) => { wanted = p.board; } } } });
  vm.runInContext(fn, c);
  assert.equal(c.morphBoard({children: old}, {}).length, 0);
  old.forEach((n,i) => assert.equal(wanted[i], n));
  incoming[135] = template(135, '2');
  assert.equal(c.morphBoard({children: old}, {}).length, 1);
  assert.equal(wanted[135], incoming[135]);
});

test('WebSocket state messages leave pending region applies on their scheduled frame', () => {
  const source = readAssetSource('wsdashboard', 'dashboard-stream.js');
  const fn = source.slice(source.indexOf('  function openStream('), source.indexOf('  // Immutable tree inputs'));
  let socket, flushes = 0, handled = 0;
  function WS() { socket = this; }
  WS.OPEN = 1;
  const c = vm.createContext({ window: {}, WebSocket: WS, location: {protocol: 'http:', host: 'localhost'}, pageHidden: () => false,
    flushRegionApplies: () => flushes++, doc: {addEventListener() {}, removeEventListener() {}},
    JSON, encodeURIComponent });
  vm.runInContext(fn, c);
  const state = ['tracker','execjobs','usercmd','board-audit','memos','ephemeral-calls','companion','daemon-grant-state'];
  const dom = ['conv-reveal','account-changed','openai-consent','wb-items'];
  assert.match(fn, /\^\(conv-reveal\|account-changed\|openai-consent\|wb-items\)\$/);
  const events = Object.fromEntries([...state,...dom].map(e => [e, () => handled++]));
  c.openStream('/events', {events});
  state.forEach(event => socket.onmessage({data: JSON.stringify({event})}));
  assert.equal(handled, state.length);
  assert.equal(flushes, 0);
  dom.forEach(event => socket.onmessage({data: JSON.stringify({event})}));
  assert.equal(flushes, dom.length);
  assert.match(readAssetSource('wsdashboard', 'dashboard-board-stub.js'), /STUB_BATCH = 12[,;]/);
});

test('inserted section init re-arms retained trailing lazy templates on its new host', () => {
  const h = createHarness();
  const board = h.setDocument('<div id="r-board"><template data-history-topic="older" data-lazy></template></div>').querySelector('[id="r-board"]');
  const sec = h.parse(topicHtml('inserted', { noGap: true, anchor: 1 })).querySelector('section.topic');
  board.insertBefore(sec, board.children[0]);
  h.window.wbHistory.init(sec);
  h.stepFrame();
  assert.ok(h.watches.some(w => !w.unwatched && w.node === sec && w.opt.margin === '800px'));
  assert.equal(sec._wbDeferredTpls.size, 1);
});

test('inserted inert templates skip all board decoration and restoration passes', () => {
  const source = readAssetSource('wsdashboard', 'dashboard-board.js');
  const start = source.indexOf('ins.forEach(function (n) {', source.indexOf('ins = morphBoard'));
  const end = source.indexOf('// The morph retains unchanged', start);
  const calls = [];
  const c = vm.createContext({ ins: [], stageJank: null, window: { wbHistory: { init: n => calls.push(n) } } });
  const lazy = {tagName: 'TEMPLATE', hasAttribute: () => true};
  const inert = {tagName: 'TEMPLATE', hasAttribute: () => false};
  c.ins = [lazy, inert];
  // All later passes are deliberately absent: reaching one fails this test.
  vm.runInContext(source.slice(start, end), c);
  assert.deepEqual(calls, [lazy]);
});

test('offscreen restore rehydrate clears loading overlay after reveal', async () => {
  const h = createHarness();
  const board = h.setDocument('<div>' + topicHtml('restore-spinner', {lazy: true, gapCount: 2, anchor: 3}) + '</div>');
  const sec = board.querySelector('section.topic'), history = sec.querySelector('.wb-history');
  h.visibleMap.set(sec, false); h.seenMap.set(sec, {visible: false});
  h.window.wbHistory.restore(board, [{key: 'restore-spinner', shown: true, rows: ['e1','e2','e3'], loaded: [], pending: []}]);
  await h.drainMicrotasks();
  assert.ok(history.querySelector('[data-wb-history-placeholder]'));
  h.requests[0].resolve([{name: 'restore-spinner', html: topicHtml('restore-spinner', {gapRows: makeRowsRange(1,2), gapCount: 2, anchor: 3})}]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();
  h.visibleMap.set(sec, true); h.seenMap.set(sec, {visible: true});
  const watch = h.watches.find(w => !w.unwatched && w.node === sec && w.opt.margin === '800px');
  assert.ok(watch);
  watch.opt.onChange({visible: true});
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.equal(history.querySelector('.history-gap[data-lazy]'), null);
  assert.equal(history.querySelector('[data-wb-history-placeholder]'), null);
  assert.equal(history.hasAttribute('data-loading'), false);
  assert.equal(history._wbHistoryFilling, false);
});

for (const mockup of [true, false]) test('hydrated frame readiness clears overlay, mockup=' + mockup, () => {
  const h = createHarness();
  const board = h.setDocument('<div>' + topicHtml('frame-spinner', {noGap: true}) + '</div>');
  const sec = board.querySelector('section.topic'), history = sec.querySelector('.wb-history');
  const row = history.querySelector('.timeline-row');
  row.appendChild(h.parse('<div class="entry-panel" data-open><div class="entry-body"><iframe class="doc-frame' + (mockup ? ' mockup-frame' : '') + '"></iframe></div></div>').querySelector('.entry-panel'));
  history.setAttribute('data-loading', '1');
  history.appendChild(h.parse('<div data-wb-history-placeholder="1"></div>').querySelector('div'));
  const live = history.querySelector('.history-live');
  live.style.minHeight = '500px'; live.setAttribute('data-wb-reserved-h', '500');
  h.visibleMap.set(sec, true); h.seenMap.set(sec, {visible: true});
  h.window.wbHistory.init(board);
  h.stepFrame();
  assert.equal(history.querySelector('[data-wb-history-placeholder]'), null);
  assert.equal(history.hasAttribute('data-loading'), false);
  assert.equal(history._wbHistoryFilling, !mockup, 'ordinary document keeps resize-driven sizing');
  if (!mockup) assert.equal(live.style.minHeight, '500px', 'reservation stays until frame sizing');
});

test('restored owner-loaded pending operation finishes initial fill and clears overlay', async () => {
  const h = createHarness();
  const board = h.setDocument('<div>' + topicHtml('loaded-spinner', {gapRows: makeRowsRange(1,2), gapCount: 2, anchor: 3}) + '</div>');
  const sec = board.querySelector('section.topic'), history = sec.querySelector('.wb-history');
  h.visibleMap.set(sec, false); h.seenMap.set(sec, {visible: false});
  history.setAttribute('data-loading', '1');
  history.appendChild(h.parse('<div data-wb-history-placeholder="1"></div>').querySelector('div'));
  h.window.wbHistory.restore(board, [{key: 'loaded-spinner', rows: ['e3'], loaded: [], pending: [{row: 'e3', next: 'e2', direction: 'up', height: 0, loaded: true}]}]);
  await h.drainMicrotasks();
  assert.equal(history._wbHistoryPending.length, 0);
  assert.equal(history._wbHistoryFilling, false);
  assert.equal(history.querySelector('[data-wb-history-placeholder]'), null);
  assert.equal(history.hasAttribute('data-loading'), false);
});

test('empty rehydrate response releases overlay and pending marker for retry', async () => {
  const h = createHarness();
  const board = h.setDocument('<div>' + topicHtml('retry-spinner', {lazy: true, anchor: 3}) + '</div>');
  const sec = board.querySelector('section.topic'), history = sec.querySelector('.wb-history');
  h.visibleMap.set(sec, false); h.seenMap.set(sec, {visible: false});
  h.window.wbHistory.restore(board, [{key: 'retry-spinner', shown: true, rows: ['e1','e3'], loaded: [], pending: []}]);
  await h.drainMicrotasks();
  assert.ok(history.querySelector('[data-wb-history-placeholder]'));
  h.requests[0].resolve([]);
  await h.drainMicrotasks();
  h.stepFrame();
  assert.equal(history._wbFillPending, false);
  assert.equal(history.querySelector('[data-wb-history-placeholder]'), null);
  assert.equal(history.hasAttribute('data-loading'), false);
  assert.ok(history.querySelector('.history-gap[data-lazy]'), 'lazy content remains eligible for retry');
});

test('restore indexes changed subtrees once and retains materialized history for repeated saved keys', () => {
  const h = createHarness();
  const board = h.mount('<div>' + topicHtml('live', { noGap: true }) +
    '<template data-history-topic="deferred">' + topicHtml('deferred', { noGap: true }) + '</template></div>');
  h.window.wbHistory.init(board);
  h.stepFrame();
  const original = board.querySelectorAll;
  const scans = new Map();
  board.querySelectorAll = function (selector) {
    scans.set(selector, (scans.get(selector) || 0) + 1);
    return original.call(this, selector);
  };
  const saved = Array.from({ length: 80 }, (_, i) => ({ key: 'missing' + i }));
  saved.push({ key: 'live' }, { key: 'deferred' }, { key: 'deferred' });
  const keeps = h.stat.keepCount;
  h.window.wbHistory.restore(board, saved);
  assert.equal(scans.get('.wb-history'), 2, 'init and restore each enumerate histories once');
  assert.equal(scans.get('template[data-history-topic]'), 1, 'missing saved keys share one template scan');
  assert.equal(h.stat.keepCount - keeps, 4, 'live restore, materialized init, and both deferred restores');
  assert.equal(board.querySelectorAll('section.topic').length, 2);
});

test('capture reuses one row enumeration for membership and owner-loaded rows', () => {
  const h = createHarness();
  const board = h.mount(topicHtml('rows', { noGap: true }));
  const history = board.querySelector('.wb-history'), original = history.querySelectorAll;
  let scans = 0;
  history.querySelectorAll = function (selector) {
    if (selector === '.timeline-row') scans++;
    return original.call(this, selector);
  };
  const saved = h.window.wbHistory.capture(board);
  assert.equal(scans, 1);
  assert.deepEqual(Array.from(saved[0].rows), ['e100']);
});

test('init and IO reveals defer fill to one shared later frame with one read round', () => {
  const h = createHarness();
  const board = h.mount('<div>' + ['a','b','c'].map(name => topicHtml(name, {
    gapRows: makeRowsRange(1,20), gapCount: 20, anchor: 21
  })).join('') + '</div>');
  const topics = Array.from(board.querySelectorAll('section.topic'));
  topics.forEach(topic => h.seenMap.set(topic, {visible:false}));
  h.window.wbHistory.init(board);
  assert.ok(topics.every(t => t.querySelectorAll('.timeline-row').length === 1));
  // Init's residency sweep rides the layout scheduler's own frame; settle it
  // so the reveal batch below is measured alone.
  h.stepFrame();
  assert.ok(topics.every(t => t.querySelectorAll('.timeline-row').length === 1));
  // Scroller adoption is a separate one-time write/read before admission.
  h.window.historyKit.own([h.defaultScroller]);
  h.resetCounters();
  h.watches.filter(w => w.opt.margin === '800px').forEach(w => w.opt.onChange({visible:true}));
  assert.equal(h.stat.reads, 0, 'IO callbacks perform no geometry reads');
  assert.equal(h.rafQueue.size, 1, 'all revealed histories share one resume frame');
  h.stepFrame();
  assert.ok(topics.every(t => t.querySelectorAll('.timeline-row').length === 21));
  assert.ok(h.stat.forcedLayouts <= 2, 'one admission read phase plus refresh/keep phase for the batch');

  const fresh = h.mount(topicHtml('swap', {gapRows: makeRowsRange(1,20), gapCount:20, anchor:21}));
  h.window.wbHistory.init(fresh);
  assert.equal(fresh.querySelectorAll('.timeline-row').length, 1, 'swap init admits nothing in its own frame');
  h.stepFrame();
  assert.equal(fresh.querySelectorAll('.timeline-row').length, 21, 'next frame fills the initial window');
});

for (const mode of ['reveal','owner','restore','target']) for (const cancel of [false,true]) {
  test('lazy ' + mode + ' promise reads zero geometry; frame continuation cancelled=' + cancel, async () => {
    const h = createHarness();
    const board = h.mount(topicHtml('lazy', {lazy:true, anchor:21, gapCount:20}));
    const topic = board.querySelector('section.topic'), history = topic.querySelector('.wb-history');
    h.seenMap.set(topic, {visible:false});
    h.window.wbHistory.init(board);
    let waiting;
    if (mode === 'restore') {
      h.window.wbHistory.restore(board, [{key:'lazy',shown:true,rows:['e1','e21']}]);
    } else if (mode === 'target') {
      h.window.wbHistory.loadTarget(board, 'e1');
      waiting = h.window.wbHistory.loading('e1');
    } else if (mode === 'owner') {
      const button = history.querySelector('[data-load="up"]');
      history.on.click[0]({target:button});
    } else {
      h.watches.find(w => w.opt.margin === '800px').opt.onChange({visible:true});
    }
    await h.drainMicrotasks();
    assert.equal(h.requests.length,1);
    h.resetCounters();
    h.requests[0].resolve([{name:'lazy',html:topicHtml('lazy',{
      gapRows:makeRowsRange(1,20),gapCount:20,anchor:21
    })}]);
    await h.drainMicrotasks();
    assert.equal(h.stat.reads,0,'fetch response only queues parsing');
    await h.stepOneIdleSlice(false);
    assert.equal(h.stat.readTasks.promise || 0,0,'post-parse promise continuations read no geometry');
    assert.equal(history.querySelectorAll('.timeline-row').length,1,'hydrated payload remains inert until frame');
    assert.ok(h.rafQueue.size > 0);
    h.resetCounters();
    if (cancel) {
      h.window.wbHistory.reset();
      h.stepFrame();
      await h.drainMicrotasks();
      if (waiting) assert.equal(await waiting,null,'reset settles a navigation waiter');
      assert.equal(h.stat.reads,0,'reset cancels the geometric continuation');
      assert.equal(history.querySelectorAll('.timeline-row').length,1);
    } else {
      h.stepFrame();
      await h.drainMicrotasks();
      if (waiting) assert.equal(await waiting,true);
      assert.ok(h.stat.readTasks.frame > 0,'frame owns geometry');
      assert.equal(h.stat.readTasks.promise || 0,0);
      assert.ok(history.querySelectorAll('.timeline-row').length > 1,'frame admits rows');
    }
  });
}

test('paused resume frames perform no geometry and restart only on page visibility', () => {
  const h = createHarness();
  const board = h.mount(topicHtml('paused', {gapRows:makeRowsRange(1,20),gapCount:20,anchor:21}));
  h.window.wbHistory.init(board);
  h.document.documentElement.setAttribute('data-animation-paused','');
  h.resetCounters(); h.stepFrame();
  assert.equal(h.stat.reads,0);
  assert.equal(board.querySelectorAll('.timeline-row').length,1);
  h.document.documentElement.removeAttribute('data-animation-paused');
  h.dispatchDoc('ws-page-visibility'); h.stepFrame();
  assert.equal(board.querySelectorAll('.timeline-row').length,21);
});

for (const [file, name, call] of [
  ['dashboard-rail.js','admissionToast','admissionToast({approve:1},true)'],
  ['dashboard-workspace-admission.js','wsAdmissionToast','wsAdmissionToast("saved",true)']
]) test(name + ' measures anchor placement before toast writes and preserves animation restart', () => {
  const source = readAssetSource('wsdashboard', file);
  const start = source.indexOf('  function ' + name + '(');
  const body = source.slice(start,source.indexOf('\n  }',start)+4);
  const order = [];
  const anchor = {hidden:false,get offsetHeight(){order.push('read:anchor');return 20;},
    getBoundingClientRect(){order.push('read:bounds');return {top:80};}};
  const rail = {querySelector(){return anchor;},appendChild(n){order.push('write:append');n.parentNode=this;},
    getBoundingClientRect(){order.push('read:bounds');return {bottom:120};}};
  let toast;
  const c = {railEl:rail,rtoastEl:null,rtoastTimer:0,region:()=>rail,wsT:()=> 'saved',
    mk(){toast={style:{},setAttribute(){order.push('write:attr');},
      set textContent(x){order.push('write:text');},set className(x){order.push('write:class');},
      get offsetWidth(){order.push('read:animation');return 100;},
      classList:{add(){order.push('write:show');},remove(){}}};return toast;},
    Math,setTimeout(){return 1;},clearTimeout(){}};
  const delegateStart = source.indexOf('  function railToast(');
  const delegate = name === 'admissionToast' ? source.slice(delegateStart, source.indexOf('\n  }', delegateStart) + 4) : '';
  vm.runInNewContext(body + '\n' + delegate + '\n' + call,c);
  const writes = order.findIndex(x => x.startsWith('write:'));
  assert.ok(order.indexOf('read:anchor') < writes);
  assert.ok(order.lastIndexOf('read:bounds') < writes);
  assert.equal(toast.style.bottom,'48px');
  assert.ok(order.indexOf('read:animation') > writes,'intentional CSS transition restart retained');
  assert.equal(order.at(-1),'write:show');
});

test('sizeFileSurfaces batches all geometry reads before style writes across docked sheet and preview', () => {
  const source = readAssetSource('wsdashboard', 'dashboard-board-mount.js');
  const start = source.indexOf('  function sizeFileSurfaces(');
  const end = source.indexOf('\n  function syncFilePreview(', start);
  const body = source.slice(start, end);
  const order = [];
  const styleTarget = name => ({
    setProperty(k, v) { order.push('write:' + name + ':' + k); this[k] = v; },
    removeProperty(k) { order.push('write:' + name + ':rm:' + k); delete this[k]; },
    set width(v) { order.push('write:' + name + ':width'); this._w = v; },
    get width() { return this._w || ''; },
  });
  const docEl = { style: styleTarget('root'), get clientWidth() { order.push('read:vw'); return 1920; } };
  const bodyAttrs = new Set();
  const sheetAttrs = new Set(['data-max']);
  const sheetEl = {
    hidden: false,
    style: styleTarget('sheet'),
    hasAttribute: k => sheetAttrs.has(k),
    setAttribute(k) { sheetAttrs.add(k); },
    removeAttribute(k) { sheetAttrs.delete(k); },
  };
  const docBody = {
    hasAttribute: k => bodyAttrs.has(k),
    setAttribute(k) { bodyAttrs.add(k); },
    removeAttribute(k) { bodyAttrs.delete(k); },
  };
  const previewEl = { style: styleTarget('preview') };
  const col = { getBoundingClientRect() { order.push('read:col'); return { left: 10, right: 410, top: 20, width: 400, height: 800 }; } };
  const grid = {
    getBoundingClientRect() { order.push('read:grid'); return { top: 20, height: 800 }; },
    closest() { return {}; },
  };
  const bcol = { getBoundingClientRect() { order.push('read:bcol'); return { left: 420, right: 1600 }; } };
  const c = {
    Math, parseFloat,
    splitFiles: () => true,
    filesSheet: { el: sheetEl },
    filePreview: { el: previewEl, current: () => ({ path: 'a.txt' }) },
    grid, chead: col,
    window: { getComputedStyle() { order.push('read:style'); return { paddingRight: '16px' }; } },
    doc: { documentElement: docEl, body: docBody },
    $: id => (id === 'conv-gal' ? col : id === 'bcol' ? bcol : null),
  };
  vm.runInNewContext(body + '\nsizeFileSurfaces();', c);
  const lastRead = order.findLastIndex(x => x.startsWith('read:'));
  const firstWrite = order.findIndex(x => x.startsWith('write:'));
  assert.ok(lastRead >= 0 && firstWrite > lastRead, 'all reads precede style writes: ' + order.join(','));
  assert.equal(order.filter(x => x.startsWith('read:')).length, 5, 'bounded single read round');
  assert.equal(previewEl.style.width, '1484px');
});

test('applyConvo skips computed style reads when unset and defers boot clamping to wsReadPhase/wsWritePhase', () => {
  const source = readAssetSource('wsdashboard', 'cards-drag.js');
  const start = source.indexOf('  function writeConvo(');
  const end = source.indexOf('\n  var CONVO_W_KEY =', start);
  const body = source.slice(start, end);
  let styleReads = 0, readJobs = [], writeJobs = [];
  const props = new Map(), attrs = new Set();
  const root = {
    hasAttribute: k => attrs.has(k),
    setAttribute: k => attrs.add(k),
    removeAttribute: k => attrs.delete(k),
    style: {
      getPropertyValue: k => props.get(k) || '',
      setProperty(k, v) { props.set(k, v); },
      removeProperty(k) { props.delete(k); },
    },
  };
  const c = {
    Math, Infinity, Number,
    CONVW_MIN: 280, SPLITB_MIN: 320,
    convoWanted: 0, convoFreeze: 0, convow: 0,
    opt: { split: {} },
    doc: { documentElement: root },
    getComputedStyle() { styleReads++; return { gridTemplateColumns: '400px 400px' }; },
    window: {
      swapBoot: false,
      wsReadPhase(fn) { readJobs.push(fn); },
      wsWritePhase(fn) { writeJobs.push(fn); },
    },
    cardsPhasedLayout: false,
    mountEpoch: 1,
  };
  vm.runInNewContext(body, c);
  c.applyConvo();
  assert.equal(styleReads, 0, 'unset convo width skips tracks() getComputedStyle');
  c.convoWanted = 600;
  c.window.swapBoot = true;
  c.applyConvo();
  assert.equal(props.get('--convow'), '600px', 'saved width applies immediately before layout');
  assert.equal(styleReads, 0, 'boot applyConvo performs 0 synchronous getComputedStyle reads');
  assert.equal(readJobs.length, 1, 'clamping queues one wsReadPhase job');
  readJobs.shift()();
  assert.equal(styleReads, 1, 'clamping reads once inside wsReadPhase');
  assert.equal(writeJobs.length, 1, 'clamping queues one wsWritePhase write');
  writeJobs.shift()();
  assert.equal(props.get('--convow'), '480px', 'clamped to 400 + 400 - 320 in wsWritePhase');
});

test('viewFlush batches all scroll reads before writes and wheel cancels pending deferred scroll restoration', () => {
  const scrollSrc = readAssetSource('wsdashboard', 'cards-scroll.js');
  const viewSrc = readAssetSource('wsdashboard', 'cards-view-state.js');
  const order = [];
  function makeBody(id, h) {
    let st = 0, sl = 0;
    return {
      id, isConnected: true, hidden: false,
      hasAttribute: () => false,
      get clientWidth() { order.push('read:' + id + ':cw'); return 400; },
      get clientHeight() { order.push('read:' + id + ':ch'); return 300; },
      get scrollHeight() { order.push('read:' + id + ':sh'); return h; },
      get scrollWidth() { order.push('read:' + id + ':sw'); return 600; },
      get scrollTop() { return st; },
      set scrollTop(v) { order.push('write:' + id + ':st=' + v); st = v; },
      get scrollLeft() { return sl; },
      set scrollLeft(v) { order.push('write:' + id + ':sl=' + v); sl = v; },
    };
  }
  const b1 = makeBody('b1', 1200), b2 = makeBody('b2', 1200);
  const c1 = { id: 'c1', body: b1, _viewInput: 0, k: { resumeView: card => c.scrollResume(card, '_previewScroll', true) } };
  const c2 = { id: 'c2', body: b2, _viewInput: 0, k: { resumeView: card => c.scrollResume(card, '_previewScroll', true) } };
  const listeners = [], readJobs = [], writeJobs = [];
  const doc = { body: null, addEventListener() {} };
  const c = {
    Math, Map, Set, WeakMap, Number, String, Array, Object, isFinite,
    doc,
    requestAnimationFrame() {},
    window: {
      addEventListener(type) { listeners.push(type); },
      wsReadPhase(fn) { readJobs.push(fn); },
      wsWritePhase(fn) { writeJobs.push(fn); },
    },
    cards: [c1, c2],
    galCursor: { scope: 'session', id: '' },
    globalMounts: {},
    mountEpoch: 1,
    cardsPhasedLayout: false,
    galEl: null,
    page: 1,
    finishVisibleCards() {},
    store: { views: {} },
    viewKey: () => 'session',
    save() {},
  };
  vm.runInNewContext(scrollSrc + '\n' + viewSrc, c);
  assert.ok(listeners.includes('wheel'), 'wheel is registered as scroll cancellation intent');
  c1._previewScroll = { scrollTop: 250, scrollLeft: 0 };
  c2._previewScroll = { scrollTop: 400, scrollLeft: 0 };
  c.viewFlush();
  const lastRead = order.findLastIndex(x => x.startsWith('read:'));
  const firstWrite = order.findIndex(x => x.startsWith('write:'));
  assert.ok(lastRead >= 0 && firstWrite > lastRead, 'all scroll reads precede all scroll writes: ' + order.join(','));
  assert.equal(b1.scrollTop, 250);
  assert.equal(b2.scrollTop, 400);
  // Phased boot path: intervening user scroll input between read and write phases prevents override.
  order.length = 0;
  c.cardsPhasedLayout = true;
  b1.scrollTop = 75;
  c1._previewScroll = { scrollTop: 300, scrollLeft: 0 };
  c.viewFlush();
  assert.equal(readJobs.length, 1);
  readJobs.shift()();
  assert.equal(writeJobs.length, 1);
  c1._viewInput = 1; // user scrolled before write phase
  writeJobs.shift()();
  assert.equal(b1.scrollTop, 75, 'intervening user scroll input is never overridden');
});

test('chunked board decoration slices offscreen topics, preserves node identity, and cancels on mountEpoch', () => {
  const unitSrc = readAssetSource('wsdashboard', 'cards-unit.js');
  const end = unitSrc.indexOf('\n  // wrapTopic separates');
  assert.ok(end > 0, 'chunked decorate helpers exist');
  const body = unitSrc.slice(0, end);
  let clock = 0;
  const frames = [];
  const decorated = [];
  function mkTopic(i) {
    const attrs = new Map([['data-topic', 't' + i]]);
    const bar = {
      firstChild: null,
      classList: { contains: cls => cls === 'tbar' },
      querySelector: sel => (sel === '.topic-state' ? { getAttribute: () => null, setAttribute() {} } : null),
      insertBefore() {},
      firstElementChild: null,
    };
    const head = {
      classList: { contains: cls => cls === 'tophead' },
      firstElementChild: bar,
      nextElementSibling: null,
    };
    bar.nextElementSibling = null;
    return {
      id: 'topic-t' + i,
      nodeType: 1,
      isConnected: true,
      parentNode: null,
      firstElementChild: head,
      hasAttribute: k => attrs.has(k),
      getAttribute: k => (attrs.has(k) ? attrs.get(k) : null),
      setAttribute: (k, v) => { attrs.set(k, String(v)); if (k === 'data-wb-fold-owner') { clock += 3; decorated.push(t); } },
      removeAttribute: k => { attrs.delete(k); },
      querySelectorAll: () => [],
      matches: () => true,
    };
    var t;
  }
  const topics = Array.from({ length: 24 }, (_, i) => {
    const t = mkTopic(i);
    const origSet = t.setAttribute;
    t.setAttribute = (k, v) => { origSet(k, v); if (k === 'data-wb-fold-owner') decorated[decorated.length - 1] = t; };
    return t;
  });
  const board = {
    contains: n => topics.includes(n),
    querySelectorAll: () => topics,
  };
  for (const t of topics) t.parentNode = board;
  const c = {
    Array, String, Date,
    board, galEl: null, cvPages: null,
    opt: {}, topics: {}, maxed: null,
    mountEpoch: 1,
    performance: { now: () => clock },
    requestAnimationFrame: fn => { frames.push(fn); return frames.length; },
    cancelAnimationFrame() {},
    window: {},
    child(el, cls) {
      for (let n = el && el.firstElementChild; n; n = n.nextElementSibling) if (n.classList && n.classList.contains(cls)) return n;
      return null;
    },
    ibtn() { return { getAttribute: () => null, setAttribute() {} }; },
    wsT: s => s,
    docked: () => false,
    filtered() {},
    wrapTopic() {},
    unwrapTopic() {},
    countTopics() {},
    syncUnheldAsks() {},
    viewFlush() {},
    viewFinish() {},
  };
  vm.runInNewContext(body, c);
  c.decorate(null, true);
  assert.equal(decorated.length, 12, 'sync head decorates DECORATE_SYNC_HEAD=12 topics immediately');
  assert.equal(frames.length, 1, 'remaining 12 offscreen topics schedule a yielded rAF slice');
  assert.equal(decorated[0], topics[0], 'live topic DOM node identity preserved');
  // One 6 ms slice at 3 ms/topic processes 2 topics and schedules the next slice.
  frames.shift()();
  assert.equal(decorated.length, 14, 'one 6 ms slice processes 2 offscreen topics');
  assert.equal(frames.length, 1);
  // Explicit interaction/reveal finishes a queued offscreen topic synchronously.
  c.ensureTopicDecorated(topics[23]);
  assert.equal(decorated.includes(topics[23]), true, 'offscreen topic finishes synchronously on demand');
  // Session/mount epoch change cancels all remaining queued slices.
  c.mountEpoch++;
  const beforeCancel = decorated.length;
  while (frames.length) frames.shift()();
  assert.equal(decorated.length, beforeCancel, 'stale decorate slices are discarded on mountEpoch change');
});
