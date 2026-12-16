const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const {makeEl, makeTopic, loadVirtualWorld} = require('./board-virtualize-harness.cjs');
// Deliver selectionchange as the board's document listener does. The handler
// queues a topic count refresh through the layout scheduler, which this harness
// does not load; that refresh is out of scope here, so it is dropped without
// leaving a scheduler stub behind for the code under test.
function selectionChanged(ctx) {
  const had = Object.prototype.hasOwnProperty.call(ctx, 'wsWritePhase'), prev = ctx.wsWritePhase;
  ctx.wsWritePhase = () => {};
  try { ctx.virtualSelectionChanged(); } finally { if (had) ctx.wsWritePhase = prev; else delete ctx.wsWritePhase; }
}
function world(nodes) {
  const w = loadVirtualWorld(nodes, true);
  w.ctx.virtualIsNearNode = () => false;
  return w;
}
test('scalar collapse preserves kept asks and exact sibling order; target holds leave scalar state inert', () => {
  const sec = makeTopic('scalar', {withAsk:true});
  sec.appendChild(makeEl('div', {id:'tail'}));
  const {ctx} = world([sec]);
  const ask = sec.children[2], oldBody = sec.children[1];
  assert.equal(ctx.virtualCollapse(sec), true);
  const rec = ctx.virtualStore.get('scalar');
  assert.equal(rec.children, null); assert.equal(rec.stashed, null);
  assert.equal(rec.ids.tail, true);
  assert.equal(ctx.wsResidencyLedger.snapshot().detachedNodes.total, 0);
  ctx.wsWritePhase = () => {};
  const release = ctx.WsBoardVirtual.holdTarget('scalar');
  assert.equal(ctx.wsResidencyLedger.snapshot().detachedNodes.total, 0);
  release(); release();
  assert.equal(ctx.wsResidencyLedger.snapshot().detachedNodes.total, 0);
  assert.equal(ctx.virtualHydrateForTarget('tail'), true);
  assert.equal(sec.children[2], ask);
  assert.equal(sec.children[3].id, 'tail');
  assert.notEqual(sec.children[1], oldBody);
  assert.equal(ctx.wsResidencyLedger.snapshot().detachedNodes.total, 0);
});
test('byte eviction preserves scalar recovery and stale installs never win', () => {
  const sec = makeTopic('cold');
  const {ctx} = world([sec]);
  ctx.virtualCollapse(sec, null, {preScrollTop:91});
  const gen = ctx.BoardViewport.generation();
  assert.equal(ctx.virtualInstallStub('cold', makeTopic('cold'), {generation:gen+1}), false);
  assert.equal(ctx.virtualInstallStub('cold', makeTopic('cold'), {revision:'wrong'}), false);
  ctx.wsResidencyLedger.configure({cacheBytes:1});
  // A subsequent cache admission forces aggregate trimming.
  ctx.boardBodyCache.set('pressure', {html:'force trim'});
  assert.equal(ctx.virtualStore.has('cold'), false);
  assert.equal(ctx.virtualEvictedMeta.get('cold').scrollTop, 91);
  let demand;
  ctx.boardStubWant = (s, opts) => {demand = opts;};
  assert.equal(ctx.virtualHydrate(sec, {manual:true}), false);
  assert.equal(demand.manual, true);
});
test('stale cached revision falls back to demand; selection protects an interaction island', () => {
  const sec = makeTopic('edit');
  const {ctx} = world([sec]);
  ctx.virtualCollapse(sec);
  sec.setAttribute('data-th','v2');
  let wanted = 0;
  ctx.boardStubWant = () => {wanted++;};
  assert.equal(ctx.virtualHydrate(sec), false); assert.equal(wanted,1);
  ctx.virtualInstallStub('edit', makeTopic('edit', {rev:'v2'}));
  ctx.virtualHydrate(sec);
  const selected = sec.children[1];
  ctx.getSelection = () => ({isCollapsed:false,anchorNode:selected,focusNode:selected});
  // A browser delivers selectionchange with every new selection, and the board's
  // selection read caches between those events. This harness document dispatches
  // no events, so deliver it the way the listener would.
  selectionChanged(ctx);
  let evictions = 0; ctx.wbHistory.evictOffscreen = () => {evictions++;};
  ctx.virtualBatchCollapse([sec]);
  assert.equal(sec.hasAttribute('data-wb-virtual'), false);
  assert.equal(evictions,1);
  assert.equal(ctx.wsResidencyLedger.hasLease('topic:edit','selection'),true);
  ctx.getSelection = () => null;
  selectionChanged(ctx);
  ctx.virtualBatchCollapse([sec]);
  assert.equal(ctx.wsResidencyLedger.hasLease('topic:edit','selection'),false);
  ctx.virtualReset();
  assert.equal(ctx.wsResidencyLedger.snapshot().detachedNodes.total,0);
});
test('question state consumes scalar metadata without retaining DOM', () => {
  const {ctx,board} = world([]);
  ctx.wsT = k => k;
  vm.runInContext(fs.readFileSync(path.join(__dirname,'../assets/dashboard-wbupdate-state.js'),'utf8'),ctx);
  const card = makeEl('div', {class:'card policy sent-held','data-id':'42'});
  const meta = ctx.wbUpdateExtractScalarMeta([card]);
  assert.equal(meta.open['42'].__wbScalar,true);
  ctx.virtualStore.set('q',{wbUpdateMeta:meta});
  const state = ctx.readBoardQuestionState('42');
  assert.equal(state.state,'sent'); assert.equal(state.cls,'policy');
  assert.equal(JSON.stringify(meta).includes('nodeType'),false);
});
test('evicting or dropping a collapsed body force-forgets its whiteboard row strings', () => {
  const sec = makeTopic('gone');
  const {ctx} = world([sec]);
  const forgot = [];
  ctx.wbHistory.forgetTopic = (k, o) => forgot.push(k + ':' + !!(o && o.force));
  assert.equal(ctx.virtualCollapse(sec), true);
  assert.deepEqual(forgot, [], 'a restorable collapsed body keeps its row strings');
  ctx.wsResidencyLedger.configure({cacheBytes:1});
  ctx.boardBodyCache.set('pressure', {html:'force trim'});
  assert.equal(ctx.virtualStore.has('gone'), false);
  assert.ok(forgot.includes('gone:true'), 'byte eviction force-forgets the evicted topic');
  forgot.length = 0;
  ctx.virtualTakeCollapsed('taken');
  assert.deepEqual(forgot, [], 'a taken body moves with its strings');
  ctx.virtualDropCollapsed('dropped');
  assert.deepEqual(forgot, ['dropped:true']);
});
test('a stub transition node drains on the next write phase when hydrate never runs', () => {
  const sec = makeTopic('stub');
  const {ctx} = world([sec]);
  const writes = [];
  ctx.wsWritePhase = (fn, o) => writes.push({fn, key: o && o.key});
  assert.equal(ctx.virtualCollapse(sec), true);
  const node = makeTopic('stub');
  assert.equal(ctx.virtualInstallStub('stub', node, {transitionNode: node}), true);
  assert.ok(ctx.wsResidencyLedger.snapshot().detachedNodes.total > 0);
  assert.deepEqual(writes.map(w => w.key), ['transition-drain:stub']);
  writes.forEach(w => w.fn());
  assert.equal(ctx.virtualTransitionNodes.has('stub'), false);
  assert.equal(ctx.wsResidencyLedger.snapshot().detachedNodes.total, 0);
  assert.equal(sec.hasAttribute('data-wb-virtual'), true, 'the cached body still hydrates from its HTML');
});
test('describe reuses a valid keyed topic count and cache protection never counts', () => {
  const sec = makeTopic('memo');
  sec.setAttribute('data-test-docked', '1');
  const {ctx} = world([sec]);
  const ledger = ctx.wsResidencyLedger, orig = ledger.countDomNodes;
  let counts = 0;
  ledger.countDomNodes = n => { counts++; return orig(n); };
  ctx.virtualDescribeNode(sec);
  const first = counts;
  assert.ok(first > 0);
  ctx.virtualDescribeNode(sec);
  assert.equal(counts, first, 'unchanged topic reuses its count');
  assert.equal(ctx.virtualCacheProtected('memo'), true);
  assert.equal(counts, first, 'cache protection reads flags only');
  assert.equal(ledger.hasLease('topic:memo', 'docked'), true);
  assert.equal(ledger.snapshot().protectedResidency.nodes, orig(sec));
  ctx.virtualInvalidateCounts('memo');
  ctx.virtualDescribeNode(sec);
  assert.ok(counts > first, 'invalidating memo recounts that topic');
});
test('board and whiteboard surface totals reconcile without double-counting history rows', () => {
  const sec = makeTopic('hist');
  const host = makeEl('div', { class: 'wb-history', 'data-history': 'hist' });
  const live = makeEl('div', { class: 'history-live' });
  const row1 = makeEl('article', { class: 'timeline-row', 'data-row': 'e1' }, [makeEl('div', { class: 'row-body' }, [makeEl('span')])]);
  const row2 = makeEl('div', { class: 'wb-history-spacer', 'data-row': 'e2' });
  const gap = makeEl('div', { class: 'history-gap' }, [makeEl('span', { class: 'gap-label' })]);
  live.appendChild(row1);
  live.appendChild(row2);
  live.appendChild(gap);
  host.appendChild(live);
  sec.appendChild(host);

  const origMatches = (n, sel) => sel.split(',').some(s => s.trim().slice(1).split('.').every(c => n.classList.contains(c)));
  [row1, row2, gap].forEach(n => { n.matches = sel => origMatches(n, sel); });
  const origSecQSA = sec.querySelectorAll.bind(sec);
  sec.querySelectorAll = sel => sel === '.wb-history' ? [host] : origSecQSA(sel);
  host.querySelector = sel => sel === '.history-live' ? live : null;

  const { ctx } = world([sec]);
  const ledger = ctx.wsResidencyLedger;
  const actual = ledger.countDomNodes(sec);

  // Before stream.js initializes the host, whiteboard reports 0 and board owns the full topic.
  ctx.virtualDescribeNode(sec);
  let snap = ledger.snapshot();
  assert.equal(snap.connectedNodes.whiteboard, 0);
  assert.equal(snap.connectedNodes.board, actual);
  assert.equal(snap.connectedNodes.board + snap.connectedNodes.whiteboard, actual);

  // Once stream.js tracks the host, whiteboard reports row1 + row2; board excludes them while leases keep full residency.
  host._wbRollingOwner = 'history-host:1';
  const wbCount = ledger.countDomNodes(row1) + ledger.countDomNodes(row2);
  ledger.setSurfaceItemNodes('whiteboard', host._wbRollingOwner, wbCount);
  sec.setAttribute('data-test-docked', '1');
  ctx.virtualDescribeNode(sec);

  snap = ledger.snapshot();
  assert.equal(snap.connectedNodes.whiteboard, wbCount);
  assert.equal(snap.connectedNodes.board, actual - wbCount);
  assert.equal(snap.connectedNodes.board + snap.connectedNodes.whiteboard, actual);
  assert.equal(snap.protectedResidency.nodes, actual, 'topic protection lease retains full topic residency');
});
