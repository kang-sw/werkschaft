const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
function fixture(snapshot) {
  const window = {location: {search: '?session=live'}, parent: {document: {querySelector: () => ({getAttribute: () => 'live', querySelector: () => ({getAttribute: () => 'agy'})})}}};
  const rowsBundle = fs.readFileSync(path.join(__dirname, '../assets/dashboard-settings-rows-controls.js'), 'utf8') + '\n;\n' +
    fs.readFileSync(path.join(__dirname, '../assets/dashboard-settings-rows.js'), 'utf8');
  vm.runInNewContext(rowsBundle, {window, URLSearchParams});
  const buckets = new Map();
  const rows = window.WsSettingsRows.create({buckets, getSnapshot: () => snapshot});
  return {window, rows, buckets};
}
for (const harness of ['claude', 'codex', 'agy', 'werk', 'pi-rpc']) {
  test(harness + ' exact overrides and manual buckets', () => {
    const snapshot = {session_harness: harness};
    const {rows, buckets, window} = fixture(snapshot);
    const entries = ['*', harness].map(h => ({key:'workflow.lang', selectors:{harness:h}, layers:[{scope:'global', value:'inherited'}]}));
    assert.equal(window.WsSettingsRows.sessionHarness(snapshot), harness);
    assert.equal(rows.activeBucket('workflow.lang', entries), '*');
    entries[1].layers[0].selected = false;
    assert.equal(rows.activeBucket('workflow.lang', entries), harness);
    buckets.set('workflow.lang', '*');
    assert.equal(rows.activeBucket('workflow.lang', entries), '*');
    const compaction = ['*', harness].map(h => ({key:'compaction.first', selectors:{harness:h}, layers:[{scope:'global', value:'inherited'}]}));
    assert.equal(rows.activeBucket('compaction', compaction), '*');
    compaction.push({key:'compaction.other', selectors:{harness}, layers:[{scope:'project', selected:0}]});
    assert.equal(rows.activeBucket('compaction', compaction), harness);
    buckets.set('compaction', '*');
    assert.equal(rows.activeBucket('compaction', compaction), '*');
  });
}
function eventTarget() {
  const listeners = new Map();
  return {
    addEventListener(type, fn) {
      const list = listeners.get(type) || [];
      if (!list.includes(fn)) list.push(fn);
      listeners.set(type, list);
    },
    removeEventListener(type, fn) {
      const list = listeners.get(type);
      if (!list) return;
      const index = list.indexOf(fn);
      if (index >= 0) list.splice(index, 1);
    },
    dispatch(type, event) {
      for (const fn of [...(listeners.get(type) || [])]) fn(event || {type});
    },
    listenerCount(type) { return (listeners.get(type) || []).length; }
  };
}
function lifecycleFixture(parentDocument, snapshot) {
  const window = eventTarget();
  const childDocument = eventTarget();
  window.location = {search: '?session=live'};
  window.parent = {document: parentDocument};
  const rowsBundle = fs.readFileSync(path.join(__dirname, '../assets/dashboard-settings-rows-controls.js'), 'utf8') + '\n;\n' +
    fs.readFileSync(path.join(__dirname, '../assets/dashboard-settings-rows.js'), 'utf8');
  vm.runInNewContext(rowsBundle, {window, document: childDocument, URLSearchParams});
  const buckets = new Map();
  const rows = window.WsSettingsRows.create({buckets, getSnapshot: () => snapshot});
  return {window, childDocument, rows, buckets};
}
test('settings lifecycle removes account listeners on pagehide without accumulation', () => {
  const parentDocument = eventTarget();
  const snapshot = {session_harness: 'claude'};
  const entries = ['*', 'claude', 'codex'].map(h => ({
    key: 'workflow.lang',
    selectors: {harness: h},
    layers: [{scope: 'global', value: 'inherited', selected: h === 'claude' ? 'claude' : undefined}]
  }));
  const first = lifecycleFixture(parentDocument, snapshot);
  assert.equal(parentDocument.listenerCount('ws-account-changed'), 1);
  assert.equal(first.childDocument.listenerCount('ws-account-changed'), 1);
  assert.equal(first.rows.activeBucket('workflow.lang', entries), 'claude');
  parentDocument.dispatch('ws-account-changed', {detail: {disabled_harnesses: ['claude']}});
  assert.equal(first.rows.activeBucket('workflow.lang', entries), '*');
  first.childDocument.dispatch('ws-account-changed', {detail: {disabled_harnesses: []}});
  assert.equal(first.rows.activeBucket('workflow.lang', entries), 'claude');
  first.window.dispatch('pagehide', {persisted: false});
  assert.equal(parentDocument.listenerCount('ws-account-changed'), 0);
  assert.equal(first.childDocument.listenerCount('ws-account-changed'), 0);
  assert.equal(first.window.listenerCount('pagehide'), 0);
  parentDocument.dispatch('ws-account-changed', {detail: {disabled_harnesses: ['claude']}});
  assert.equal(first.rows.activeBucket('workflow.lang', entries), 'claude');

  const second = lifecycleFixture(parentDocument, snapshot);
  assert.equal(parentDocument.listenerCount('ws-account-changed'), 1);
  assert.equal(second.childDocument.listenerCount('ws-account-changed'), 1);
  assert.equal(second.rows.activeBucket('workflow.lang', entries), 'claude');
  second.childDocument.dispatch('ws-account-changed', {detail: {disabled_harnesses: ['claude']}});
  assert.equal(second.rows.activeBucket('workflow.lang', entries), '*');
  second.window.dispatch('pagehide', {persisted: false});
  assert.equal(parentDocument.listenerCount('ws-account-changed'), 0);
  assert.equal(second.childDocument.listenerCount('ws-account-changed'), 0);
});
test('completed no-session snapshot never reads stale parent badge', () => {
  const {window} = fixture({});
  assert.equal(window.WsSettingsRows.sessionHarness({}), '');
  assert.equal(window.WsSettingsRows.sessionHarness(null), 'agy');
  window.location.search = '';
  assert.equal(window.WsSettingsRows.sessionHarness(null), '');
  window.location.search = '?session=archived';
  assert.equal(window.WsSettingsRows.sessionHarness(null), '');
});
