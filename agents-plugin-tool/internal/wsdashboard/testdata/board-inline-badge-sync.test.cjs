'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const {readAssetSource} = require('./asset-source.cjs');
const {createWorld} = require('./board-scroll-update-harness.cjs');

function applyTopic(mode, {wasOpen = false, open = false, reconcile = false} = {}) {
  const w = createWorld(1), {c} = w, section = w.nodes[0];
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), c);
  const previous = {th: 'r1', entries_order: [], items_order: wasOpen ? ['1'] : []};
  const next = {th: 'r2', entries_order: [], items_order: open ? ['1'] : []};
  const input = {boardJson: true, order: ['t0'], topics: {t0: section}, projections: {t0: next},
    hashes: {t0: 'r2'}, rev: 'b2', shellHTML: ''};
  c.boardRendered = {...input, projections: {t0: previous}};
  c.boardLatest = null;
  c.boardJsonModule = {...require('../../../frontend/src/board-json.ts'), defaultIsProtected: () => false};
  c.boardJsonInput = input;
  c.boardJsonActive = true;
  c.boardJsonDirty.add('t0');
  c.boardJsonReconcileDirty = reconcile;
  c.boardJsonComposition = {isComposing: () => false};
  c.anchorNode = () => section;
  c.virtualIsNearNode = () => mode === 'cold';
  c.anchorSized.bounded = true;
  if (mode !== 'mounted') section.setAttribute('data-wb-virtual', '1');
  if (wasOpen) section.setAttribute('data-open-asks', 'true');
  section.appendChild(w.el('div', {cls: ['tophead']}));
  const attr = mode === 'header' ? 'data-state="waiting"' : mode === 'cold' ? 'data-open-tickets="true"' :
    open ? 'data-open-asks="true"' : '';
  const html = '<section class="topic" data-topic="t0" data-th="r2" ' + attr + '><div class="tophead"></div>' +
    (open ? '<div class="wb-asks"><div class="card policy"></div></div>' : '') + '</section>';
  const calls = [];
  c.virtualInstallStub = () => calls.push('seed');
  if (mode === 'cold') c.virtualHydrate = () => { calls.push('defer'); return false; };
  let applied = previous;
  c.boardJsonCtrl = {
    virtualHeader: () => mode === 'header' ? c.frag(html).firstElementChild : null,
    assembleTopic: () => html,
    applied: () => applied, topic: () => next, adopt: () => false,
    patchTopic(node) {
      assert.equal(mode, 'mounted');
      if (open) node.setAttribute('data-open-asks', 'true');
      else node.removeAttribute('data-open-asks');
      applied = next;
      return {status: 'patched', mutations: 1, inserted: []};
    },
  };
  c.WsCards.countTopics = () => assert.fail('inline patch started a filter pass');
  c.WsCards.syncTopicCounts = () => calls.push('counts');
  c.wbBindBoard = () => {};
  c.applySent = force => {
    assert.equal(force, true);
    section.querySelector('.card')?.classList.add('sent-held');
    calls.push('sent');
  };
  c.wbPill.refresh = () => {
    if (mode === 'full' && open) assert(section.querySelector('.card').classList.contains('sent-held'));
    calls.push('refresh');
  };
  c.wbForm = () => { calls.push('form'); c.wbPill.refresh(); };
  c.syncChips = () => calls.push('chips');
  c.syncWbUpdateItems = () => calls.push('updates');
  assert.equal(c.boardJsonPrepare('b2', input)(), true);
  return calls;
}

test('a full virtual stash refreshes replaced asks once after sent marks, including mixed form passes', () => {
  assert.deepEqual(applyTopic('full', {open: true}), ['sent', 'refresh', 'chips', 'updates', 'counts']);
  assert.deepEqual(applyTopic('full', {open: true, wasOpen: true}), ['sent', 'refresh', 'chips', 'updates']);
  assert.deepEqual(applyTopic('full', {wasOpen: true}), ['sent', 'refresh', 'chips', 'updates', 'counts']);
  assert.deepEqual(applyTopic('full', {open: true, reconcile: true}), ['sent', 'form', 'refresh', 'chips', 'updates', 'counts']);
});

test('virtual state and cold stub ticket metadata reach the toolbar without rescanning asks', () => {
  assert.deepEqual(applyTopic('header'), ['counts']);
  assert.deepEqual(applyTopic('cold'), ['seed', 'defer', 'counts']);
});

test('mounted ask membership changes in either direction publish counts', () => {
  for (const open of [true, false]) {
    assert.deepEqual(applyTopic('mounted', {open, wasOpen: !open}), ['sent', 'form', 'refresh', 'chips', 'updates', 'counts']);
  }
});
