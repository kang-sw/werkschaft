'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const {readAssetSource} = require('./asset-source.cjs');
function harness(docked = false) {
  const listeners = {}, timers = new Map();
  let timer = 0;
  const c = vm.createContext({Map, Set, console, framed: false, rid: 'r', boardIncarnation: 'i',
    onSessionReset(f) {listeners.reset = f;},
    doc: {addEventListener(n, f) {listeners[n] = f;}}, window: {},
    setTimeout(f) {timers.set(++timer, f); return timer;}, clearTimeout(t) {timers.delete(t);},
    boardOwn: {}, boardRendered: null, boardPaged: {},
    boardPending: {}, boardImmediate: {}});
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-staging.js'), c);
  vm.runInContext(`boardBoxes = function(){return window.WsCards.docked();};
    q = function(){return [];}; topicSeen = function(n){return n.hash;};
    boardFlushViewed = function(){flushes++; if (canonical) boardStageInput(canonical);};
    var flushes = 0, canonical = null;
    var live = {querySelector:function(){return null;}, contains:function(){return false;}};
    window.WsCards = {docked:function(){return ${docked ? '[live]' : '[]'};}};`, c);
  function node(closed, hash) {return {hash, classList: {contains: k => k === 'closed' && closed}};}
  const old = node(false, 'old'), closed = node(true, 'closed');
  c.boardRendered = {topics: {T: old}};
  const input = n => ({topics: {T: n}, order: ['T']});
  const attempt = {};
  const signal = (phase, extra = {}) => listeners['wb-topic-close-admission']({detail: {rid: 'r', incarnation: 'i', topic: 'T', phase, attempt, ...extra}});
  return {c, old, closed, timers, input, signal, reset: () => listeners.reset(), stage: n => c.boardStageInput(input(n))};
}
for (const docked of [false, true]) test(`user close admits closed canonical bytes, docked=${docked}`, () => {
  const h = harness(docked);
  h.signal('start');
  assert.equal(h.stage({hash: 'intermediate', classList: {contains: () => false}}).topics.T.hash, 'intermediate');
  h.signal('confirmed');
  assert.equal(h.stage(h.closed).topics.T, h.closed);
  assert.equal(h.c.boardImmediate.T, true);
  assert.equal(h.c.boardUserCloses.size, 0);
  assert.equal(Object.keys(h.c.boardPending).length, 0);
});
test('confirmed retries buffered canonical close through staging', () => {
  const h = harness();
  h.c.canonical = h.input(h.closed);
  h.signal('start');
  h.stage(h.closed);
  assert.equal(h.c.boardImmediate.T, undefined);
  h.signal('confirmed');
  assert.equal(h.c.boardImmediate.T, true);
  assert.equal(h.timers.size, 0);
  assert.equal(h.c.flushes, 1);
  assert.equal(h.c.boardRendered.topics.T, h.closed);
});
for (const reason of ['agent', 'cancel', 'rid', 'incarnation', 'reset', 'expiry']) test(`${reason} admits live updates without an owner marker`, () => {
  const h = harness();
  if (reason !== 'agent') h.signal('start', reason === 'rid' ? {rid: 'other'} : reason === 'incarnation' ? {incarnation: 'other'} : {});
  if (reason === 'cancel') h.signal('cancel');
  if (reason === 'reset') h.c.boardOwn = {};
  if (reason === 'expiry') for (const f of h.timers.values()) f();
  assert.equal(h.stage(h.closed).topics.T, h.closed);
  assert.equal(h.c.boardPending.T, undefined);
  assert.equal(h.c.boardImmediate.T, undefined);
  assert.equal(h.c.boardUserCloses.size, 0);
});

test('old HTTP completion cannot clear or confirm a new attempt after reset', () => {
  const h = harness();
  const previous = {}, current = {};
  h.signal('start', {attempt: previous});
  h.c.boardOwn = {};
  h.signal('start', {attempt: current});
  h.signal('cancel', {attempt: previous});
  h.signal('confirmed', {attempt: previous});
  assert.equal(h.c.flushes, 0);
  assert.equal(h.c.boardUserCloses.size, 1);
  assert.equal(h.stage(h.closed).topics.T, h.closed);
  assert.equal(h.c.boardImmediate.T, undefined);
  h.signal('confirmed', {attempt: current});
  h.stage(h.closed);
  assert.equal(h.c.boardImmediate.T, true);
});
test('session reset immediately clears markers and timers', () => {
  const h = harness();
  h.signal('start');
  h.reset();
  assert.equal(h.c.boardUserCloses.size, 0);
  assert.equal(h.timers.size, 0);
});
