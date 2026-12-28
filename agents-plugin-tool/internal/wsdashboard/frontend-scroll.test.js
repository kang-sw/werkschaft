const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const source = ['dashboard.js', 'dashboard-layout-answers.js'].map(f => fs.readFileSync(__dirname + '/assets/' + f, 'utf8')).join('');

test('scroll restoration coalesces read phase, keeps owners, and yields to input', () => {
  const frames = [], events = {}, order = [];
  const pane = (name, value) => ({ isConnected: true, get scrollTop() { order.push('read:' + name); return value; }, set scrollTop(v) { order.push('write:' + name); value = v; } });
  const a = pane('a', 30), b = pane('b', 40), owned = pane('owned', 50);
  owned.wbScrollOwner = true;
  const context = { Map, requestAnimationFrame(fn) { frames.push(fn); return frames.length; }, window: { addEventListener(type, fn) { events[type] = fn; } } };
  vm.createContext(context);
  vm.runInContext(source.slice(source.indexOf('  var scrollRestore ='), source.indexOf('  // #convo\'s scroll position has one owner')) + '\nthis.restore = restoreScroll;', context);
  context.restore([[a, 10], [b, 20], [owned, 0]]);
  context.restore([[a, 99]]);
  assert.equal(frames.length, 1);
  assert.deepEqual(order, []);
  frames.shift()();
  assert.deepEqual(order, ['read:a', 'read:b', 'write:a', 'write:b']);
  assert.equal(a.scrollTop, 10);
  order.length = 0;
  context.restore([[a, 100]]); events.wheel(); frames.shift()();
  assert.deepEqual(order, []);
});

test('scrollState never snapshots #convo: its position belongs to ConvoScroll', () => {
  const read = [];
  const pane = (name, value) => ({ id: name, isConnected: true, get scrollTop() { read.push(name); return value; } });
  const tree = pane('r-tree', 5), convo = pane('convo', 60);
  const context = { Map, PANES: ['bcol', 'r-tree', 'convo'], paneVisible: { 'r-tree': true, convo: true }, paneObserver: {}, doc: { scrollingElement: null },
    $: id => ({ 'r-tree': tree, convo })[id] || null, requestAnimationFrame() { return 1; }, window: { addEventListener() {} } };
  vm.createContext(context);
  vm.runInContext(source.slice(source.indexOf('  var scrollSnap = null;'), source.indexOf('  var scrollRestore =')) + '\nthis.state = scrollState;', context);
  const state = context.state();
  assert.deepEqual(Array.from(state, p => p[0].id), ['r-tree']);
  assert.deepEqual(read, ['r-tree'], '#convo is not even read');
});

test('conversation pagination keeps the reading position through ConvoScroll anchors, not pixels', () => {
  const frames = [], calls = [], readPhases = [], timers = [];
  const convo = { isConnected: true, scrollTop: 80, scrollHeight: 1000 };
  const context = { Map, convo, requestAnimationFrame(fn) { frames.push(fn); return 1; },
    wsReadPhase(fn) { readPhases.push(fn); },
    window: { addEventListener() {} }, epoch: 1, histEpoch: 1, histBusy: true, histEnd: false, histPromise: null, histBefore: '', box: {}, opts: {}, prevOldestAt: '',
    sessionCurrent: () => () => true, setTimeout(fn) { timers.push(fn); return timers.length; },
    ConvoScroll: { captureAnchor() { calls.push('capture'); return { m: 'reading' }; }, restoreAnchor(tok, sync) { calls.push(['restore', tok.m, sync]); } },
    frag: html => html, mergeEntries() { calls.push('merge'); convo.scrollHeight += 1500; return []; },
    sweepOutImgs() {}, mermaid() {}, math() {}, emitAuditEvent() {}, nearTop() { calls.push('nearTop'); }, res: { before: 'e1' }
  };
  vm.createContext(context);
  const convCore = readAssetSource('wsdashboard', 'dashboard-conversation.js');
  const conversation = readAssetSource('wsdashboard', 'dashboard-conv-navigation.js');
  const residencyLoad = conversation.match(/^    var residencyLoad = .*$/m)[0];
  const pagination = conversation.split('}).then(function (res) {')[1].split('    }, function () {')[0];
  const firstEntry = convCore.slice(convCore.indexOf('  function firstEntryEl('), convCore.indexOf('  function lastEntryEl('));
  vm.runInContext(firstEntry + '\n(function(){' + residencyLoad + pagination + '})()', context);
  assert.deepEqual(calls, ['capture', 'merge', ['restore', 'reading', true]]);
  assert.deepEqual(readPhases, [context.nearTop]);
  assert.equal(convo.scrollTop, 80, 'the page itself writes no scrollTop');
  assert.equal(frames.length, 0);
});
