const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const sandbox = {};
vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/board-popup-composer.js'), 'utf8'), sandbox);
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
