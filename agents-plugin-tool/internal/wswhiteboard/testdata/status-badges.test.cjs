'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const source = fs.readFileSync(path.join(__dirname, '../assets/form.js'), 'utf8');
test('topic status buttons navigate to the first match without mutating answers across rebinding', () => {
  const visits = [], unfolds = [];
  function element(cls, attrs = {}) {
    return {
      attrs, cls, on: {},
      classList: {contains: c => cls.includes(c)},
      getAttribute(k) {return this.attrs[k] ?? null;},
      hasAttribute(k) {return k in this.attrs;},
      setAttribute(k,v) {this.attrs[k] = String(v);},
      addEventListener(k, fn) {(this.on[k] ||= []).push(fn);},
      querySelector() {return null;}, querySelectorAll() {return [];},
      focus(options) {this.focused = options;}
    };
  }
  const makeRow = (id, cls, attrs = {}, checked = false) => {
    const el = element(cls, {'data-id': id, ...attrs});
    el.box = {checked}; el.opt = {pressed: false};
    el.querySelector = s => s.includes('label.') ? el.box :
      s.includes('aria-pressed') && el.opt.pressed ? el.opt : null;
    return el;
  };
  const ackDone = makeRow('1', ['arow'], {}, true);
  const held = makeRow('2', ['card','policy','wb-held']);
  const answered = makeRow('3', ['ckrow']);
  const open = makeRow('4', ['card','policy']);
  const ack = makeRow('5', ['arow']);
  const rows = [ackDone, held, answered, open, ack, makeRow('6',['card','policy'])];
  const asks = element(['tbody','wb-asks']);
  asks.querySelectorAll = () => rows;
  const topic = element(['topic']);
  topic.querySelector = s => s === 'div.tbody.wb-asks' ? asks : null;
  asks.parentElement = topic;
  rows.forEach(r => {r.parentElement = asks;});
  const buttons = ['open','ans','held','ack'].map(kind => {
    const b = element([], {'data-tbar-ask': kind});
    b.closest = s => s === '.topic' ? topic : null;
    return b;
  });
  const doc = {
    documentElement: element([]), getElementById: () => null, addEventListener() {},
    querySelectorAll: s => s === 'button[data-tbar-ask]' ? buttons : []
  };
  const notes = new Map([['item:3', 'pending note']]);
  const window = {
    WsBoardNotes: { getText: key => notes.get(key) || '', syncPills() {} },
    BoardPopupComposer: { shared: () => ({isOpen: () => false}) },
    wbHistory: {navigate: (el, opts) => visits.push([el, opts.behavior])},
    WsCards: {unfoldTopic: t => unfolds.push(t)}
  };
  const ctx = vm.createContext({window, document: doc, console, setTimeout: () => 1, clearTimeout() {}});
  const run = () => vm.runInContext('(function(){\n' + source + '\n})();', ctx);
  run(); run();
  const snapshot = () => JSON.stringify(rows.map(r => [r.box.checked, notes.get('item:' + r.attrs['data-id']) || '', r.opt.pressed, r.cls, r.attrs['data-no']]));
  const before = snapshot();
  for (const [i, target] of [open, answered, held, ack].entries()) {
    assert.equal(buttons[i].on.click.length, 1);
    buttons[i].on.click[0]({preventDefault() {}, stopPropagation() {}});
    assert.equal(visits[i][0], target);
    assert.equal(visits[i][1], 'instant');
    assert.equal(target.attrs.tabindex, '-1');
    assert.equal(target.focused.preventScroll, true);
    assert.equal(snapshot(), before, 'navigation preserves checks, picks, notes, held and no state');
  }
  assert.deepEqual(unfolds, [topic,topic,topic,topic]);
  asks.querySelectorAll = () => [];
  buttons.forEach((b,i) => {
    b.on.click[0]({preventDefault() {}, stopPropagation() {}});
    assert.equal(visits[4+i][0], asks, 'empty category falls back to question region');
  });
});
