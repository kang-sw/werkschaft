'use strict';
// Offline DOM contracts execute the complete shipped control, without a daemon.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/topic-close.js'), 'utf8');
const tables = path.join(__dirname, '../../wsi18n/tables');
const table = lang => JSON.parse(fs.readFileSync(path.join(tables, lang + '.json'), 'utf8'));
const tick = () => new Promise(resolve => setImmediate(resolve));

function fixture({lang = 'en', incarnation = 'board-1', rid = 'session / one', count = 3, nativePopover = true} = {}) {
  const listeners = {}, windowListeners = {}, observers = [], requests = [];
  let doc, reads = 0;
  class El {
    constructor(tag = 'div', cls = '') {
      this.tagName = tag.toUpperCase(); this.className = cls;
      this.attrs = {}; this.children = []; this.listeners = {}; this.style = {};
      this.hidden = false; this.disabled = false; this.textContent = '';
    }
    get classList() { return {contains: value => this.className.split(/\s+/).includes(value)}; }
    get isConnected() { return this === doc.documentElement || !!(this.parentNode && this.parentNode.isConnected); }
    setAttribute(name, value) { this.attrs[name] = String(value); }
    getAttribute(name) { return this.attrs[name] ?? null; }
    appendChild(child) { this.children.push(child); child.parentNode = this; return child; }
    remove() {
      if (this.parentNode) this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1);
      this.parentNode = null;
    }
    contains(node) { return this === node || this.children.some(child => child.contains(node)); }
    querySelectorAll(selector) {
      const classes = selector.split('.').slice(1);
      assert.ok(selector.startsWith('.') && classes.every(Boolean), 'fixture supports class selectors');
      const found = [];
      const visit = node => {
        if (classes.every(cls => node.classList.contains(cls))) found.push(node);
        node.children.forEach(visit);
      };
      this.children.forEach(visit);
      return found;
    }
    closest(selector) {
      const match = selector === 'section.topic' ? this.tagName === 'SECTION' && this.classList.contains('topic') :
        selector === 'button.wb-topic-close' && this.tagName === 'BUTTON' && this.classList.contains('wb-topic-close');
      return match ? this : this.parentNode ? this.parentNode.closest(selector) : null;
    }
    addEventListener(name, fn) { (this.listeners[name] ||= []).push(fn); }
    focus() { doc.activeElement = this; }
    getBoundingClientRect() {
      reads++;
      return this.classList.contains('wb-topic-close-pop') ?
        {width: 300, height: 170} : {top: 20, bottom: 44, left: 640, right: 664};
    }
  }
  doc = {
    documentElement: new El('html'), body: new El('body'),
    querySelectorAll: selector => doc.documentElement.querySelectorAll(selector),
    createElement: tag => {
      const el = new El(tag);
      if (nativePopover) {
        el.showPopover = () => { el.showed = true; };
        el.hidePopover = () => { el.showed = false; };
      }
      return el;
    },
    addEventListener: (name, fn) => (listeners[name] ||= []).push(fn)
  };
  doc.dispatchEvent = event => {
    for (const fn of listeners[event.type] || []) fn(event);
    return true;
  };
  doc.documentElement.appendChild(doc.body);
  doc.documentElement.setAttribute('data-rid', rid);
  if (incarnation !== null) doc.documentElement.setAttribute('data-board-incarnation', incarnation);
  const topic = doc.body.appendChild(new El('section', 'topic'));
  topic.setAttribute('data-topic', 'topic / stable');
  const button = topic.appendChild(new El('button', 'btn mini wb-topic-close'));
  button.setAttribute('data-open-ask-count', count);
  const dict = table(lang);
  const context = {
    document: doc, Promise,
    CustomEvent: class { constructor(type, options) { this.type = type; this.detail = options.detail; } },
    wsT: (key, ...args) => (dict[key] || key).replace(/\{(\d+)\}/g, (_, index) => String(args[index])),
    innerWidth: 700, innerHeight: 500,
    MutationObserver: class {
      constructor(fn) { this.fn = fn; this.disconnected = false; this.observed = []; observers.push(this); }
      observe(...args) { this.observed.push(args); }
      disconnect() { this.disconnected = true; }
    },
    addEventListener: (name, fn) => (windowListeners[name] ||= []).push(fn),
    fetch: (url, opts) => new Promise((resolve, reject) => { requests.push({url, opts, resolve, reject}); }),
    confirm: () => { throw Error('native confirm is forbidden'); },
    requestAnimationFrame: () => { throw Error('close UI must remain frame-free'); }
  };
  context.window = context;
  vm.createContext(context);
  const load = () => vm.runInContext(source, context);
  load();
  const event = (target, fields = {}) => Object.assign({
    target, prevented: false, stopped: false,
    preventDefault() { this.prevented = true; },
    stopPropagation() { this.stopped = true; }
  }, fields);
  function click(target, force = false) {
    const e = event(target);
    if (!force && target.disabled) return e;
    for (const fn of target.listeners.click || []) fn(e);
    if (!e.stopped) for (const fn of listeners.click || []) fn(e);
    return e;
  }
  function dispatch(name, target = doc.body, fields) {
    const e = event(target, fields);
    for (const fn of listeners[name] || []) fn(e);
    return e;
  }
  const pop = () => doc.body.children.find(child => child.classList.contains('wb-topic-close-pop'));
  function find(cls, node = pop()) {
    if (!node) return null;
    if (node.classList.contains(cls)) return node;
    for (const child of node.children) { const found = find(cls, child); if (found) return found; }
    return null;
  }
  return {doc, topic, button, click, dispatch, requests, pop, find, load, context, listeners,
    reads: () => reads,
    mutate: () => observers.filter(o => !o.disconnected).forEach(o => o.fn([])),
    liveObservers: () => observers.filter(o => !o.disconnected).length};
}

async function run() {
  const f = fixture();
  f.load();
  assert.equal(f.listeners.click.length, 1, 'script reruns must not duplicate listeners');
  const e = f.click(f.button);
  assert.ok(e.prevented && e.stopped);
  assert.ok(f.pop().showed, 'native top layer escapes topic clipping');
  assert.equal(f.pop().attrs.role, 'dialog');
  assert.equal(f.find('wb-topic-close-message').textContent, 'Close this topic? The agent will be notified on the next turn.');
  assert.equal(f.find('wb-topic-close-asks').textContent, '3 open ask(s) will also be withdrawn.');
  assert.equal(f.doc.activeElement, f.find('wb-topic-close-cancel'), 'Cancel gets initial focus');
  assert.equal(f.requests.length, 0, 'opening never sends');
  assert.equal(f.reads(), 2, 'opening performs only two geometry reads');
  assert.equal(f.pop().style.left, '364px');
  assert.equal(f.button.attrs['aria-expanded'], 'true');
  f.click(f.find('wb-topic-close-cancel'));
  assert.equal(f.pop(), undefined);
  assert.equal(f.requests.length, 0);
  assert.equal(f.doc.activeElement, f.button);
  assert.equal(f.liveObservers(), 0);
  f.click(f.button);
  f.dispatch('keydown', f.doc.activeElement, {key: 'Escape'});
  assert.equal(f.pop(), undefined);
  assert.equal(f.doc.activeElement, f.button);
  f.click(f.button);
  f.click(f.doc.body);
  assert.equal(f.pop(), undefined, 'outside click dismisses');
  assert.equal(f.requests.length, 0);
  f.click(f.button);
  f.doc.activeElement = f.find('wb-topic-close-confirm');
  assert.ok(f.dispatch('keydown', f.doc.activeElement, {key: 'Tab'}).prevented);
  assert.equal(f.doc.activeElement, f.find('wb-topic-close-cancel'));
  const OtherElement = f.button.constructor;
  const otherPane = f.doc.body.appendChild(new OtherElement('div'));
  f.dispatch('scroll', otherPane);
  assert.ok(f.pop(), 'auto-follow in another pane preserves confirmation');
  f.dispatch('scroll');
  assert.equal(f.pop(), undefined, 'scroll dismisses without repeated geometry reads');

  f.click(f.button);
  const confirm = f.find('wb-topic-close-confirm');
  f.click(confirm); f.click(confirm, true);
  assert.ok(confirm.disabled && f.find('wb-topic-close-cancel').disabled && f.button.disabled);
  assert.equal(f.pop().attrs['aria-busy'], 'true');
  await tick();
  assert.equal(f.requests.length, 1, 'double confirm sends one request');
  const request = f.requests[0];
  assert.equal(request.url, '/s/session%20%2F%20one/board/close');
  assert.equal(request.opts.method, 'POST');
  assert.equal(request.opts.headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(request.opts.body), {topic: 'topic / stable', incarnation: 'board-1'});
  request.resolve({ok: false, status: 409});
  await tick();
  assert.equal(f.find('wb-topic-close-error').hidden, false, 'HTTP failure is inline');
  assert.equal(f.find('wb-topic-close-error').attrs.role, 'alert');
  assert.equal(confirm.disabled, false, 'failure permits retry');
  assert.equal(f.button.disabled, false);
  f.click(confirm);
  await tick();
  f.requests[1].reject(Error('offline'));
  await tick();
  assert.equal(confirm.disabled, false, 'network failure permits retry');
  f.click(confirm);
  await tick();
  f.requests[2].resolve({ok: true});
  await tick();
  assert.equal(f.pop(), undefined, 'success dismisses');
  assert.equal(f.button.disabled, true, 'stream replaces old control on success');
  assert.equal(f.topic.className, 'topic', 'stream owns the topic close state');

  const legacy = fixture({incarnation: '', nativePopover: false, count: 0});
  legacy.click(legacy.button);
  assert.equal(legacy.find('wb-topic-close-asks').hidden, true);
  assert.ok(legacy.pop().style.top, 'fixed fallback remains anchored');
  legacy.click(legacy.find('wb-topic-close-confirm'));
  await tick();
  assert.equal(JSON.parse(legacy.requests[0].opts.body).incarnation, '', 'empty legacy incarnation is explicitly sent');
  legacy.requests[0].resolve({ok: true});
  await tick();

  const missing = fixture({incarnation: null});
  missing.click(missing.button);
  missing.click(missing.find('wb-topic-close-confirm'));
  await tick();
  assert.equal(missing.requests.length, 0, 'absent incarnation must never send');
  assert.equal(missing.find('wb-topic-close-error').hidden, false);

  for (const attr of ['data-rid', 'data-board-incarnation']) {
    const stale = fixture();
    stale.click(stale.button);
    stale.doc.documentElement.setAttribute(attr, 'replacement');
    // Confirmation rechecks identity even before MutationObserver delivery.
    stale.click(stale.find('wb-topic-close-confirm'));
    await tick();
    assert.equal(stale.requests.length, 0);
    assert.equal(stale.pop(), undefined);
  }
  for (const change of [
    f => f.doc.documentElement.setAttribute('data-board-incarnation', 'new-board'),
    f => f.doc.documentElement.setAttribute('data-rid', 'new-session'),
    f => f.topic.remove(),
    f => { f.topic.className = 'topic closed'; }
  ]) {
    const stale = fixture();
    stale.click(stale.button);
    change(stale); stale.mutate();
    assert.equal(stale.pop(), undefined, 'stale popover dismisses on mutation');
    assert.equal(stale.liveObservers(), 0);
  }
  const inflight = fixture();
  inflight.click(inflight.button);
  inflight.click(inflight.find('wb-topic-close-confirm'));
  await tick();
  inflight.dispatch('keydown', inflight.doc.activeElement, {key: 'Escape'});
  assert.equal(inflight.pop(), undefined, 'Escape can dismiss an in-flight confirmation');
  inflight.requests[0].resolve({ok: true});
  await tick();
  assert.equal(inflight.pop(), undefined);

  const replaced = fixture();
  replaced.click(replaced.button);
  replaced.click(replaced.find('wb-topic-close-confirm'));
  await tick();
  // A topic morph removes the trigger while the original request is pending.
  const replacement = replaced.button.constructor;
  const nextButton = replaced.topic.appendChild(new replacement('button', 'wb-topic-close'));
  nextButton.setAttribute('data-open-ask-count', '3');
  replaced.button.remove(); replaced.mutate();
  replaced.click(nextButton);
  assert.ok(replaced.find('wb-topic-close-confirm').disabled, 'replacement inherits pending state');
  replaced.requests[0].reject(Error('offline'));
  await tick();
  assert.equal(replaced.find('wb-topic-close-confirm').disabled, false, 'replacement recovers after original request fails');
  assert.equal(nextButton.disabled, false);
  assert.equal(replaced.find('wb-topic-close-error').hidden, false);
  replaced.click(replaced.find('wb-topic-close-confirm'));
  await tick();
  assert.equal(replaced.requests.length, 2, 'replacement can retry');
  replaced.requests[1].resolve({ok: true});
  await tick();
  assert.equal(replaced.pop(), undefined);

  const closed = fixture();
  closed.topic.className = 'topic closed';
  closed.click(closed.button);
  assert.equal(closed.pop(), undefined, 'closed topics cannot open confirmation');

  const locales = fs.readdirSync(tables).filter(name => name.endsWith('.json')).map(name => name.slice(0, -5));
  assert.equal(locales.length, 11);
  for (const lang of locales) {
    const localized = fixture({lang});
    localized.click(localized.button);
    const dict = table(lang);
    for (const suffix of ['label', 'question', 'message', 'asks', 'cancel', 'confirm', 'error']) {
      assert.ok(dict['js.wb.topic.close.' + suffix], lang + ': missing ' + suffix);
    }
    assert.equal(localized.find('wb-topic-close-message').textContent, dict['js.wb.topic.close.message']);
    assert.equal(localized.find('wb-topic-close-cancel').textContent, dict['js.wb.topic.close.cancel']);
    assert.equal(localized.find('wb-topic-close-confirm').textContent, dict['js.wb.topic.close.confirm']);
    assert.equal(localized.find('wb-topic-close-asks').textContent, dict['js.wb.topic.close.asks'].replace('{0}', '3'));
  }
  assert.equal(table('ko')['js.wb.topic.close.message'], '이 토픽을 닫을까요? 에이전트에게는 다음 턴에 전달됩니다');
}
module.exports = run;
if (require.main === module) require('node:test')('direct topic close UI and locale contracts', run);
