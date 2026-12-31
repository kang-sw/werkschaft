'use strict';
// Safari stopped painting .wb-asks policy cards once data-wbcv put them under
// content-visibility: auto; cvWatch must never stamp them. The open-question
// jump bar and the latest-message footer sentinel are client-only siblings
// that must also stay outside content-visibility management.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const src = readAssetSource('wsdashboard', 'dashboard-frames.js');
const start = src.indexOf('var cvPending');
const end = src.indexOf('// A skipped part whose content changed');
assert.ok(start > 0 && end > start, 'cv block located');

function el(cls, attrs = {}) {
  const a = Object.assign({}, attrs);
  return {
    isConnected: true, children: [],
    classList: { contains: c => cls.includes(c) },
    hasAttribute: k => k in a,
    setAttribute: (k, v) => { a[k] = v; },
    removeAttribute: k => { delete a[k]; },
    attrs: a,
  };
}

function run(topicChildren, reported) {
  const rafs = [];
  let ro;
  class FakeRO {
    constructor(cb) { this.cb = cb; this.observed = new Set(); ro = this; }
    observe(n) { this.observed.add(n); }
    unobserve(n) { this.observed.delete(n); }
  }
  const ctx = { window: { ResizeObserver: FakeRO }, ResizeObserver: FakeRO, requestAnimationFrame: f => rafs.push(f) };
  vm.createContext(ctx);
  vm.runInContext(src.slice(start, end) + '\nthis.cvWatch = cvWatch;', ctx);
  ctx.cvWatch({ children: topicChildren });
  const observed = [...ro.observed];
  // a forced report for every child, as if a stale observer fired for .wb-asks
  ro.cb((reported || observed).map(target => ({ target, contentRect: { height: 100 } })));
  while (rafs.length) rafs.shift()();
  return observed;
}

test('cvWatch skips .wb-asks but still stamps stream and other bodies', () => {
  const head = el(['tophead']), asks = el(['tbody', 'wb-asks']);
  const stream = el(['tbody', 'topic-stream']), other = el(['tbody']);
  const observed = run([head, asks, stream, other]);
  assert.ok(!observed.includes(asks), '.wb-asks never observed');
  assert.ok(!observed.includes(head));
  assert.ok(observed.includes(stream) && observed.includes(other));
  assert.equal('data-wbcv' in asks.attrs, false, '.wb-asks never stamped');
  assert.equal('data-wbcv' in head.attrs, false);
  assert.equal(stream.attrs['data-wbcv'], '');
  assert.equal(other.attrs['data-wbcv'], '');
});

test('a .wb-asks already carrying data-wbcv is cleared, not cv-managed', () => {
  const asks = el(['tbody', 'wb-asks'], { 'data-wbcv': '' });
  const observed = run([asks], []);
  assert.equal(observed.length, 0);
  assert.equal('data-wbcv' in asks.attrs, false);
});

test('a late RO report on .wb-asks is ignored', () => {
  const asks = el(['tbody', 'wb-asks']);
  run([], [asks]);
  assert.equal('data-wbcv' in asks.attrs, false);
});

test('cvWatch never observes or stamps the .wb-pg-bar jump bar', () => {
  const head = el(['tophead']), bar = el(['wb-pg-bar', 'wb-pg-ui']), asks = el(['tbody', 'wb-asks']);
  const stream = el(['tbody', 'topic-stream']);
  const observed = run([head, stream, bar, asks]);
  assert.ok(!observed.includes(bar), '.wb-pg-bar never observed');
  assert.ok(observed.includes(stream));
  assert.equal('data-wbcv' in bar.attrs, false, '.wb-pg-bar never stamped');
  assert.equal(stream.attrs['data-wbcv'], '');
});

test('cvWatch clears the no-editor sentinel and ignores stale resize reports', () => {
  const end = el(['wb-pg-end', 'wb-pg-ui'], { 'data-wbcv': '' });
  const stream = el(['tbody', 'topic-stream']);
  assert.deepEqual(run([stream, end], [stream, end]), [stream]);
  assert.equal('data-wbcv' in end.attrs, false);
  assert.equal(stream.attrs['data-wbcv'], '');
});

test('a .wb-pg-bar already carrying data-wbcv is cleared, and a late RO report on it is ignored', () => {
  const stale = el(['wb-pg-bar', 'wb-pg-ui'], { 'data-wbcv': '' });
  assert.equal(run([stale], []).length, 0);
  assert.equal('data-wbcv' in stale.attrs, false);
  const bar = el(['wb-pg-bar', 'wb-pg-ui']);
  run([], [bar]);
  assert.equal('data-wbcv' in bar.attrs, false);
});
