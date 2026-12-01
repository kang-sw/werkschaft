const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
function fixture(snapshot) {
  const window = {location: {search: '?session=live'}, parent: {document: {querySelector: () => ({getAttribute: () => 'live', querySelector: () => ({getAttribute: () => 'agy'})})}}};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../assets/dashboard-settings-rows.js'), 'utf8'), {window, URLSearchParams});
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
test('completed no-session snapshot never reads stale parent badge', () => {
  const {window} = fixture({});
  assert.equal(window.WsSettingsRows.sessionHarness({}), '');
  assert.equal(window.WsSettingsRows.sessionHarness(null), 'agy');
  window.location.search = '';
  assert.equal(window.WsSettingsRows.sessionHarness(null), '');
  window.location.search = '?session=archived';
  assert.equal(window.WsSettingsRows.sessionHarness(null), '');
});
