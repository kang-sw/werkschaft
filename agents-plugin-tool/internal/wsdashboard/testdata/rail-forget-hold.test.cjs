// Harness-free: node internal/wsdashboard/testdata/rail-forget-hold.test.cjs
// The rail workspace bar's x (.rforget) forgets only after a full WsHoldConfirm hold.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

function makeHarness() {
  const timers = new Map();
  let nextId = 1;
  let now = 10000;
  const window = new EventTarget();
  const document = Object.assign(new EventTarget(), { hidden: false });
  const rect = { left: 0, top: 0, right: 20, bottom: 20, width: 20, height: 20 };

  function classList() {
    const set = new Set();
    return { add: (...x) => x.forEach(v => set.add(v)), remove: (...x) => x.forEach(v => set.delete(v)), contains: v => set.has(v) };
  }
  function makeEl(cls, parent) {
    const attrs = {};
    const el = Object.assign(new EventTarget(), {
      disabled: false, isConnected: true, parentNode: parent || null, classList: classList(),
      style: { setProperty() {}, removeProperty() {} },
      setAttribute(k, v) { attrs[k] = String(v); },
      getAttribute(k) { return k in attrs ? attrs[k] : null; },
      removeAttribute(k) { delete attrs[k]; },
      getBoundingClientRect() { return rect; },
      contains(o) { for (let c = o; c; c = c.parentNode) if (c === this) return true; return false; },
      closest(sel) {
        for (let c = this; c; c = c.parentNode) if (sel.startsWith('.') && c.cls === sel.slice(1)) return c;
        return null;
      }
    });
    el.cls = cls;
    el.classList.add(cls);
    return el;
  }

  const railEl = makeEl('rail');
  const btn = makeEl('rforget', railEl);
  const forgotten = [];
  const toasts = [];
  const ctx = vm.createContext({
    window, document, railEl,
    Date: { now: () => now },
    setTimeout: (fn, ms) => { const id = nextId++; timers.set(id, { fn, due: now + ms }); return id; },
    clearTimeout: id => timers.delete(id),
    railForget: el => forgotten.push(el),
    toast: m => toasts.push(m),
    wsT: k => k
  });
  vm.runInContext(readAssetSource('wsdashboard', 'hold-confirm.js'), ctx);
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-rail-forget.js'), ctx);

  // The rail's click handler for .rforget (dashboard-rail.js) runs after the delegate's.
  railEl.addEventListener('click', e => { if (e.target.closest('.rforget')) ctx.railForgetHint(); });

  function advance(ms) {
    now += ms;
    for (const [id, t] of [...timers]) if (t.due <= now) { timers.delete(id); t.fn(); }
  }
  function fire(target, type, props = {}) {
    const ev = Object.assign(new Event(type, { bubbles: true, cancelable: true }), { pointerId: 1, clientX: 10, clientY: 10, button: 0, isPrimary: true }, props);
    if (target === btn) { Object.defineProperty(ev, "target", { value: btn }); railEl.dispatchEvent(ev); } else target.dispatchEvent(ev);
    return ev;
  }
  // The browser order of a press: pointerdown, (hold), pointerup on window capture, then click.
  const down = () => fire(btn, 'pointerdown');
  const up = (props) => fire(window, 'pointerup', props);
  const click = () => fire(btn, 'click');
  return { btn, forgotten, toasts, advance, fire, down, up, click, window, ctx };
}

test('rail.js routes the .rforget click to the hint, not to railForget', () => {
  const src = readAssetSource('wsdashboard', 'dashboard.js');
  assert.match(src, /closest\("\.rforget"\);\s*if \(forget\) \{\s*e\.preventDefault\(\);\s*railForgetHint\(\);/);
  assert.doesNotMatch(src, /railForget\(forget\)/);
});

test('a short click never forgets the workspace and shows the hold hint', () => {
  const h = makeHarness();
  h.down();
  h.advance(120);
  h.up();
  h.click();
  assert.equal(h.forgotten.length, 0);
  assert.deepEqual(h.toasts, ['js.hold.hint']);
});

test('early release, pointerleave and pointercancel cancel without forgetting', () => {
  const h = makeHarness();
  h.down(); h.advance(1000); h.up(); h.click();
  h.down(); h.advance(1000); h.fire(h.btn, 'pointerout', { relatedTarget: null }); h.advance(1000);
  h.down(); h.advance(1000); h.fire(h.window, 'pointercancel'); h.advance(1000);
  h.down(); h.advance(1000); h.window.dispatchEvent(new Event('blur')); h.advance(1000);
  assert.equal(h.forgotten.length, 0);
  assert.equal(h.btn.getAttribute('data-hold-state'), null);
  assert.equal(h.btn.classList.contains('d-hold-active'), false);
  assert.equal(h.btn.classList.contains('d-hold-ready'), false);
});

test('a full 1.5s hold forgets exactly once and its trailing click adds no hint', () => {
  const h = makeHarness();
  h.down();
  h.advance(1499);
  assert.equal(h.btn.classList.contains('d-hold-active'), true);
  assert.equal(h.forgotten.length, 0);
  h.advance(1);
  assert.equal(h.btn.classList.contains('d-hold-ready'), true);
  assert.equal(h.forgotten.length, 0, 'forget waits for the release');
  h.up();
  h.click();
  assert.deepEqual(h.forgotten, [h.btn]);
  assert.deepEqual(h.toasts, []);
  h.advance(5000);
  assert.equal(h.forgotten.length, 1);
});
