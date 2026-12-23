const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const { readAssetSource } = require('./asset-source.cjs');
const sandbox = {};
vm.runInNewContext(readAssetSource('wswhiteboard', 'board-popup-composer.js'), sandbox);
for (const [name, vw, railRight, visible, expected] of [
  ['desktop rail', 1700, 280, true, 288],
  ['narrow rail shrinks popup', 600, 280, true, 288],
  ['phone rail fallback 375', 375, 292, true, 8],
  ['phone rail fallback 320', 320, 292, true, 8],
  ['hidden rail', 700, 280, false, 8],
  ['offscreen rail', 700, -12, true, 8],
  ['standalone', 320, 0, false, 8],
]) test(name, () => {
  const style = {};
  const rail = railRight ? { getClientRects: () => [1], getBoundingClientRect: () => ({ right: railRight, width: 280 }) } : null;
  const doc = { documentElement: {}, querySelector: () => rail, defaultView: { getComputedStyle: () => ({ visibility: visible ? 'visible' : 'hidden', display: 'flex' }) } };
  const el = { style, get offsetWidth() { return Math.min(370, vw - 16, parseFloat(style.maxWidth)); }, offsetHeight: 190, setAttribute() {} };
  sandbox.BoardPopupComposer.prototype.reposition.call({ _isOpen: true, _target: { anchorRect: { left: 8, right: 100, top: 400, bottom: 420 } }, _doc: doc, _win: { innerWidth: vw, innerHeight: 900 }, _el: el });
  assert.equal(parseFloat(style.left), expected);
  assert.ok(parseFloat(style.left) + el.offsetWidth <= vw - 8);
});

// Live-element anchors whose measurement is unusable (zero-size/pre-layout)
// must defer to a bounded next-frame retry instead of clamping to the
// minimum corner; finite snapshot point anchors place immediately.
function liveFixture(initialRect) {
  const style = {};
  let rect = initialRect, rafCb = null, rafCount = 0;
  const cancelled = [];
  const anchorEl = { isConnected: true, getBoundingClientRect: () => rect, getClientRects: () => [rect] };
  const doc = { documentElement: {}, querySelector: () => null, defaultView: { getComputedStyle: () => ({ visibility: 'visible', display: 'block' }) } };
  const win = {
    innerWidth: 1200, innerHeight: 900,
    requestAnimationFrame: fn => { rafCb = fn; rafCount += 1; return rafCount; },
    cancelAnimationFrame: id => cancelled.push(id),
  };
  const el = { style, get offsetWidth() { return Math.min(370, parseFloat(style.maxWidth) || 370); }, offsetHeight: 190, setAttribute() {} };
  const self = Object.assign(Object.create(sandbox.BoardPopupComposer.prototype), { _isOpen: true, _target: { anchorEl }, _doc: doc, _win: win, _el: el, _rafId: 0 });
  return {
    self, style, cancelled,
    setRect(r) { rect = r; },
    rafCount: () => rafCount,
    flushRaf() { const cb = rafCb; rafCb = null; if (cb) cb(); return !!cb; },
  };
}
const ZERO_RECT = { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 };
const USABLE_RECT = { left: 900, top: 200, right: 980, bottom: 240, width: 80, height: 40 };

test('zero-rect live anchor defers, then places from the recovered rect', () => {
  const f = liveFixture(ZERO_RECT);
  sandbox.BoardPopupComposer.prototype.reposition.call(f.self);
  assert.equal(f.style.left, undefined, 'no placement from an unusable measure');
  assert.equal(f.rafCount(), 1, 'one retry frame scheduled');
  sandbox.BoardPopupComposer.prototype.reposition.call(f.self);
  assert.equal(f.rafCount(), 2, 'fresh external call cancels the pending frame and schedules a reset chain');
  assert.deepEqual(f.cancelled, [1], 'superseded pending frame cancelled');
  f.setRect(USABLE_RECT);
  assert.ok(f.flushRaf());
  assert.equal(parseFloat(f.style.left), 610);
  assert.equal(parseFloat(f.style.top), 248);
  assert.equal(f.self._rafId, 0, 'pending retry frame cleared after placement');
});

test('fresh external reposition resets a nearly spent retry chain', () => {
  const f = liveFixture(ZERO_RECT);
  sandbox.BoardPopupComposer.prototype.reposition.call(f.self);
  for (let i = 0; i < 58; i++) assert.ok(f.flushRaf(), 'retry frame pending');
  const staleId = f.self._rafId;
  assert.ok(staleId, 'a retry frame is pending near the budget limit');
  sandbox.BoardPopupComposer.prototype.reposition.call(f.self);
  assert.ok(f.cancelled.includes(staleId), 'stale pending frame cancelled by the fresh trigger');
  assert.ok(f.self._rafId && f.self._rafId !== staleId, 'fresh chain scheduled');
  f.setRect(USABLE_RECT);
  assert.ok(f.flushRaf(), 'fresh chain frame fires');
  assert.equal(parseFloat(f.style.left), 610, 'popup recovers instead of stranding after the spent chain');
  assert.equal(parseFloat(f.style.top), 248);
});

test('persistently unusable live anchor stops after a bounded retry', () => {
  const f = liveFixture(ZERO_RECT);
  sandbox.BoardPopupComposer.prototype.reposition.call(f.self);
  for (let i = 0; i < 200 && f.flushRaf(); i++) {}
  assert.ok(f.rafCount() > 0 && f.rafCount() <= 60, `bounded retries, got ${f.rafCount()}`);
  assert.equal(f.style.left, undefined, 'never stranded at the fallback corner');
  assert.equal(f.flushRaf(), false, 'no frame remains scheduled');
});

test('finite zero-size snapshot point anchor places immediately', () => {
  const style = {};
  let rafCount = 0;
  const doc = { documentElement: {}, querySelector: () => null, defaultView: { getComputedStyle: () => ({ visibility: 'visible', display: 'flex' }) } };
  const el = { style, get offsetWidth() { return Math.min(370, parseFloat(style.maxWidth) || 370); }, offsetHeight: 190, setAttribute() {} };
  const self = {
    _isOpen: true,
    _target: { anchorRect: { left: 500, right: 500, top: 300, bottom: 300, width: 0, height: 0 } },
    _doc: doc,
    _win: { innerWidth: 1200, innerHeight: 900, requestAnimationFrame: () => { rafCount += 1; return 1; } },
    _el: el,
  };
  sandbox.BoardPopupComposer.prototype.reposition.call(self);
  assert.equal(rafCount, 0, 'snapshot points never wait for dimensions');
  assert.equal(parseFloat(style.left), 130);
  assert.equal(parseFloat(style.top), 308);
});

test('unbinding cancels a pending anchor-retry frame (close/destroy path)', () => {
  const cancelled = [];
  const self = {
    _win: { cancelAnimationFrame: id => cancelled.push(id) },
    _rafId: 7, _listenersBound: false,
    _doc: { removeEventListener() {} },
  };
  sandbox.BoardPopupComposer.prototype._unbindOpenListeners.call(self);
  assert.deepEqual(cancelled, [7]);
  assert.equal(self._rafId, 0);
});
