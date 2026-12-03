'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { harness, parse } = require('./conv-live-harness.cjs');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const turn = (key) => `<details data-entry="${key}" data-conv-turn="1" data-turn-key="t${key}"></details>`;
const card = (key, topic = 'a', rows = '') => `<article class="wbupdate" data-entry="${key}"><div class="wbupdate-head"><b>Whiteboard</b><time class="t" data-ms="${1700000000000 + Number(key) * 60000}"></time></div><section class="wbupdate-topic" data-wb-topic="${topic}"><div class="wbupdate-bar"><a data-wb-jump="${topic}" data-wb-topic="${topic}">Topic</a></div><div class="wbupdate-rows">${rows}</div></section></article>`;
const logs = (n) => `<div class="wbupdate-log-well"><div class="wbupdate-log" data-wb-element="e${n}">${n}</div></div>`;
const items = (n) => `<div class="wbupdate-items"><a class="wbupdate-item-id" data-wb-jump="${n}" data-wb-topic="a">(${n})</a></div>`;
function setup(html) {
  const h = harness({});
  const toggle = parse('<button aria-pressed="true"></button>')[0];
  h.sandbox.$ = (id) => id === 'wbonly' ? toggle : null;
  h.sandbox.wsTn = (k, n) => k + ':' + n;
  h.merge(html);
  return { ...h, toggle, sync: () => h.api.wbFoldSync() };
}
const merged = h => h.box.querySelectorAll('[data-wb-merged-card]');
const keys = h => h.box.children.filter(n => n.hasAttribute('data-entry')).map(n => n.getAttribute('data-entry'));

test('mail-woken cards merge above both turns, combine chronological rows and preserve originals', () => {
  const h = setup(turn('01') + card('02', 'a', logs(1)) + turn('03') + card('04', 'a', logs(2) + '<div class="wbupdate-panel"><a data-wb-jump="p1">panel</a></div>' + items(1) + items(2)));
  const originals = h.box.children.slice();
  h.sync();
  const m = merged(h)[0];
  assert.equal(merged(h).length, 1);
  assert.equal(h.box.firstElementChild, m);
  assert.equal(m.nextElementSibling.getAttribute('data-wb-cluster-key'), 't01');
  assert.equal(m.nextElementSibling.wbCount.textContent, 'js.conv.cluster.turns:2');
  assert.equal(m.querySelectorAll('.wbupdate-topic').length, 1);
  assert.equal(m.querySelectorAll('.wbupdate-log-well').length, 1);
  assert.deepEqual(m.querySelectorAll('.wbupdate-log').map(n => n.textContent), ['1','2']);
  assert.equal(m.querySelectorAll('.wbupdate-item-id').length, 2);
  assert.equal(m.querySelectorAll('[data-wb-jump="p1"]').length, 1);
  assert.match(m.querySelector('.t').textContent, /\d\d:\d\d\.\.\d\d:\d\d/);
  assert.deepEqual(h.box.children.filter(n => n.hasAttribute('data-entry')), originals);
  h.sync();
  assert.equal(merged(h)[0], m);
  h.toggle.setAttribute('aria-pressed', 'false'); h.sync();
  assert.equal(merged(h).length, 0);
  assert.equal(h.box.querySelectorAll('[data-wb-merged]').length, 0);
});

for (const [name, middle] of [
  ['different topic', card('03', 'b')], ['user', '<div data-entry="03" class="msg user">Hi</div>'],
  ['assistant', '<div data-entry="03" class="msg fromlead">Hi</div>'],
  ['failed turn', '<details data-entry="03" data-conv-turn="1" data-turn-failed="1"></details>'],
  ['live turn', '<details data-entry="03" data-conv-turn="1" class="d-turn-live"></details>'],
  ['diagnostic', '<article data-entry="03" class="wbupdate"><p class="wbeffect-note">error</p></article>']
]) test(name + ' breaks coalescing', () => {
  const h = setup(card('02') + middle + card('04')); h.sync();
  assert.equal(merged(h).length, 0);
});

test('SSE append and history prepend reuse keyed entries without duplicate presentations', () => {
  const h = setup(card('04') + turn('05') + card('06')); h.sync();
  h.merge(turn('07') + card('08')); h.sync();
  h.merge(card('02') + turn('03')); h.sync();
  assert.deepEqual(keys(h), ['02','03','04','05','06','07','08']);
  assert.equal(merged(h).length, 1);
  assert.equal(merged(h)[0].querySelectorAll('.wbupdate-topic').length, 1);
  h.box.querySelector('[data-entry="04"]').remove();
  h.sync(); assert.equal(merged(h).length, 1);
});

test('previous topic bounds the preceding turn run; ordered topic sets must match', () => {
  const h = setup(turn('01') + card('02', 'b') + turn('03') + card('04') + turn('05') + card('06'));
  h.sync();
  assert.equal(merged(h)[0].nextElementSibling.getAttribute('data-wb-cluster-key'), 't03');
  assert.equal(h.box.firstElementChild.getAttribute('data-entry'), '01');
  const g = setup(card('02') + card('04').replace('</article>', '<section class="wbupdate-topic" data-wb-topic="b"><div class="wbupdate-rows"></div></section></article>'));
  g.sync(); assert.equal(merged(g).length, 0);
});

test('merged item chips use production hydration and receive live state updates', () => {
  const h = setup(card('02', 'a', items(1)) + turn('03') + card('04', 'a', items(2)));
  h.sandbox.WB_QCAP_CLASSES = { check: 'check' };
  h.sandbox.wbUpdateItemID = chip => chip.getAttribute('data-wb-item-id') || chip.textContent.match(/\d+/)[0];
  let state = 'open';
  h.sandbox.readBoardQuestionState = () => ({ state, cls: 'check', clsName: 'st-' + state, text: state, title: 'Question' });
  h.sandbox.wbUpdateQueryBoard = () => null;
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, '..', 'assets', 'dashboard-wbupdate-cards.js'), 'utf8'), h.sandbox);
  h.sync();
  const m = merged(h)[0];
  assert.equal(m.querySelectorAll('[data-wb-state="open"]').length, 2);
  state = 'settled'; h.sandbox.hydrateWbUpdateItems(h.box);
  assert.equal(m.querySelectorAll('[data-wb-state="settled"]').length, 2);
});

test('user-initiated placement and equal clocks; eviction removes stale presentations', () => {
  const h = setup(card('02') + turn('03') + turn('04') + card('05'));
  h.box.querySelector('[data-entry="05"]').querySelector('.t').setAttribute('data-ms', '1700000120000');
  h.sync();
  assert.equal(h.box.firstElementChild, merged(h)[0]);
  assert.equal(h.box.querySelector('[data-wb-cluster-key]').wbCount.textContent, 'js.conv.cluster.turns:2');
  assert.doesNotMatch(merged(h)[0].querySelector('.t').textContent, /\.\./);
  h.box.querySelector('[data-entry="02"]').remove(); h.sync();
  assert.equal(merged(h).length, 0);
  assert.equal(h.box.querySelectorAll('[data-wb-merged]').length, 0);
});

test('unchanged merge sync performs no insertions or layout probes', () => {
  const h = setup(turn('01') + card('02') + turn('03') + card('04')); h.sync();
  h.box.insertBefore = () => { throw new Error('unchanged sync moved a card'); };
  h.sandbox.getComputedStyle = () => { throw new Error('unexpected style probe'); };
  h.sync();
});
