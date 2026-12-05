const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '..', 'assets', 'dashboard-compact-composer.js'), 'utf8');
const start = source.indexOf('function attachComposerSendHold');
const helperBoundary = '\n\n  // --- pure helpers';
const end = source.indexOf(helperBoundary, start);
assert(start >= 0 && end > start, 'send hold helper is present');

class Target extends EventTarget {
  constructor() {
    super();
    this._disabled = false;
    this.mutationObservers = new Set();
    this.ownerDocument = null;
    this.style = { values: {}, setProperty: (key, value) => { this.style.values[key] = value; } };
    this.classes = new Set();
    this.attributes = new Map();
  }
  get disabled() { return this._disabled; }
  set disabled(value) {
    this._disabled = !!value;
    for (const observer of this.mutationObservers) observer.enqueue({ attributeName: 'disabled' });
  }
  get classList() {
    return {
      add: (...names) => names.forEach((name) => this.classes.add(name)),
      remove: (...names) => names.forEach((name) => this.classes.delete(name)),
      contains: (name) => this.classes.has(name),
    };
  }
  setAttribute(key, value) { this.attributes.set(key, String(value)); }
  getAttribute(key) { return this.attributes.get(key) ?? null; }
  removeAttribute(key) { this.attributes.delete(key); }
  contains(node) { return node === this; }
  flushMutations() { for (const observer of [...this.mutationObservers]) observer.flush(); }
  getBoundingClientRect() { return { left: 10, top: 10, right: 110, bottom: 50 }; }
}

class FakeMutationObserver {
  constructor(callback) { this.callback = callback; this.target = null; this.records = []; }
  observe(target) { this.target = target; target.mutationObservers.add(this); }
  enqueue(record) { this.records.push(record); }
  flush() {
    if (!this.records.length) return;
    const records = this.records;
    this.records = [];
    this.callback(records);
  }
  disconnect() {
    if (this.target) this.target.mutationObservers.delete(this);
    this.target = null;
  }
}

function makeHarness(busy = true, withSteer = true) {
  let clock = 1000;
  let nextTimer = 1;
  const timers = new Map();
  const document = new Target();
  const window = new Target();
  document.defaultView = window;
  const button = new Target();
  button.ownerDocument = document;
  const context = vm.createContext({
    Date: { now: () => clock },
    setTimeout: (fn, ms) => { const id = nextTimer++; timers.set(id, { fn, due: clock + ms }); return id; },
    clearTimeout: (id) => timers.delete(id),
    MutationObserver: FakeMutationObserver,
    document,
    window,
  });
  vm.runInContext(source.slice(start, end), context);
  let followUps = 0;
  let steers = 0;
  const holdOptions = {
    isBusy: () => busy,
    onFollowUp: () => followUps++,
  };
  if (withSteer) holdOptions.onSteer = () => steers++;
  const detach = context.attachComposerSendHold(button, holdOptions);
  function fire(target, type, props = {}) {
    const event = new Event(type, { bubbles: true, cancelable: true });
    for (const [key, value] of Object.entries({ ...props, target })) Object.defineProperty(event, key, { configurable: true, value });
    target.dispatchEvent(event);
    return event;
  }
  function advance(ms) {
    clock += ms;
    for (;;) {
      const due = [...timers.entries()].filter(([, timer]) => timer.due <= clock).sort((a, b) => a[1].due - b[1].due)[0];
      if (!due) break;
      timers.delete(due[0]);
      due[1].fn();
    }
  }
  return { button, document, window, fire, advance, flushMutations: () => button.flushMutations(), detach, counts: () => ({ followUps, steers }) };
}

test('busy short pointer release sends Follow-up and suppresses synthetic click', () => {
  const h = makeHarness();
  let clicks = 0;
  h.button.addEventListener('click', () => clicks++);
  h.fire(h.button, 'pointerdown', { button: 0, isPrimary: true, pointerId: 1 });
  h.advance(749);
  h.fire(h.document, 'pointerup', { pointerId: 1, clientX: 50, clientY: 30 });
  const click = h.fire(h.button, 'click');
  assert.deepEqual(h.counts(), { followUps: 1, steers: 0 });
  assert.equal(clicks, 0);
  assert.equal(click.defaultPrevented, true);
  assert.equal(h.button.classList.contains('ws-csend-hold-active'), false);
});

test('busy hold arms the amber cue and sends Steer at 750ms', () => {
  const h = makeHarness();
  h.fire(h.button, 'pointerdown', { button: 0, isPrimary: true, pointerId: 2 });
  h.advance(750);
  assert.equal(h.button.classList.contains('ws-csend-hold-armed'), true);
  assert.equal(h.button.getAttribute('data-ws-csend-hold'), 'armed');
  h.fire(h.document, 'pointerup', { pointerId: 2, clientX: 50, clientY: 30 });
  assert.deepEqual(h.counts(), { followUps: 0, steers: 1 });
});

test('pointer leave, outside release, pointercancel, blur, and disabled hold cancel without sending', () => {
  for (const cancelAction of ['leave', 'outside', 'cancel', 'blur', 'disabled']) {
    const h = makeHarness();
    h.fire(h.button, 'pointerdown', { button: 0, isPrimary: true, pointerId: 3 });
    h.advance(300);
    if (cancelAction === 'leave') h.fire(h.button, 'pointerleave');
    if (cancelAction === 'outside') h.fire(h.document, 'pointerup', { pointerId: 3, clientX: 500, clientY: 500 });
    if (cancelAction === 'cancel') h.fire(h.document, 'pointercancel', { pointerId: 3 });
    if (cancelAction === 'blur') h.fire(h.window, 'blur');
    if (cancelAction === 'disabled') { h.button.disabled = true; h.flushMutations(); h.advance(500); }
    assert.deepEqual(h.counts(), { followUps: 0, steers: 0 }, cancelAction);
    assert.equal(h.button.classList.contains('ws-csend-hold-active'), false, cancelAction);
  }
});

test('disabling an armed hold cancels it irreversibly, even after re-enable', () => {
  const h = makeHarness();
  h.fire(h.button, 'pointerdown', { button: 0, isPrimary: true, pointerId: 5 });
  h.advance(750);
  assert.equal(h.button.classList.contains('ws-csend-hold-armed'), true);
  h.button.disabled = true;
  h.button.disabled = false;
  h.flushMutations();
  assert.equal(h.button.classList.contains('ws-csend-hold-active'), false);
  assert.equal(h.button.classList.contains('ws-csend-hold-armed'), false);
  h.fire(h.document, 'pointerup', { pointerId: 5, clientX: 50, clientY: 30 });
  assert.deepEqual(h.counts(), { followUps: 0, steers: 0 });
});

test('cancelled pointer gestures suppress delayed pointer clicks but not keyboard activation', () => {
  const delayed = makeHarness();
  let delayedClicks = 0;
  delayed.button.addEventListener('click', () => delayedClicks++);
  delayed.fire(delayed.button, 'pointerdown', { button: 0, isPrimary: true, pointerId: 6 });
  delayed.fire(delayed.button, 'pointerleave');
  delayed.advance(1000);
  delayed.fire(delayed.document, 'pointerup', { pointerId: 6, clientX: 50, clientY: 30 });
  const delayedClick = delayed.fire(delayed.button, 'click', { detail: 1, pointerType: 'mouse' });
  assert.equal(delayedClick.defaultPrevented, true);
  assert.equal(delayedClicks, 0);

  const keyboard = makeHarness();
  let keyboardClicks = 0;
  keyboard.button.addEventListener('click', () => keyboardClicks++);
  keyboard.fire(keyboard.button, 'pointerdown', { button: 0, isPrimary: true, pointerId: 7 });
  keyboard.fire(keyboard.button, 'pointerleave');
  const keyboardClick = keyboard.fire(keyboard.button, 'click', { detail: 0, pointerType: '' });
  assert.equal(keyboardClick.defaultPrevented, false);
  assert.equal(keyboardClicks, 1);
  keyboard.fire(keyboard.document, 'pointerup', { pointerId: 7, clientX: 500, clientY: 500 });
});

test('idle and follow-up-only armed holds use the ordinary send path', () => {
  const h = makeHarness(false);
  h.fire(h.button, 'pointerdown', { button: 0, isPrimary: true, pointerId: 4 });
  assert.equal(h.button.classList.contains('ws-csend-hold-active'), true);
  h.advance(750);
  assert.equal(h.button.classList.contains('ws-csend-hold-armed'), true);
  h.fire(h.document, 'pointerup', { pointerId: 4, clientX: 50, clientY: 30 });
  assert.deepEqual(h.counts(), { followUps: 1, steers: 0 });

  const followOnly = makeHarness(true, false);
  followOnly.fire(followOnly.button, 'pointerdown', { button: 0, isPrimary: true, pointerId: 5 });
  assert.equal(followOnly.button.classList.contains('ws-csend-hold-active'), true);
  followOnly.advance(750);
  assert.equal(followOnly.button.classList.contains('ws-csend-hold-armed'), true);
  followOnly.fire(followOnly.document, 'pointerup', { pointerId: 5, clientX: 50, clientY: 30 });
  assert.deepEqual(followOnly.counts(), { followUps: 1, steers: 0 });
});

test('captured pointermove exit cancels immediately and cannot re-arm on return', () => {
  const h = makeHarness();
  h.fire(h.button, 'pointerdown', { button: 0, isPrimary: true, pointerId: 8 });
  h.advance(300);
  h.fire(h.document, 'pointermove', { pointerId: 9, clientX: 500, clientY: 500 });
  assert.equal(h.button.classList.contains('ws-csend-hold-active'), true);
  h.fire(h.document, 'pointermove', { pointerId: 8, clientX: 500, clientY: 500 });
  assert.equal(h.button.classList.contains('ws-csend-hold-active'), false);
  assert.equal(h.button.getAttribute('data-ws-csend-hold'), null);
  h.advance(750);
  h.fire(h.document, 'pointermove', { pointerId: 8, clientX: 50, clientY: 30 });
  assert.equal(h.button.classList.contains('ws-csend-hold-armed'), false);
  h.fire(h.document, 'pointerup', { pointerId: 8, clientX: 50, clientY: 30 });
  assert.deepEqual(h.counts(), { followUps: 0, steers: 0 });
  h.detach();
});
