'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { harness, parse } = require('./conv-live-harness.cjs');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const turn = (key) => `<details data-entry="${key}" data-conv-turn="1" class="turnline"></details>`;
const card = (key, topic = 'a', rows = '') => `<article class="wbupdate" data-entry="${key}"><div class="wbupdate-head"><b>Whiteboard</b><time class="t" data-ms="${1700000000000 + Number(key) * 60000}"></time></div><section class="wbupdate-topic" data-wb-topic="${topic}"><div class="wbupdate-bar"><a data-wb-jump="${topic}" data-wb-topic="${topic}">Topic</a></div><div class="wbupdate-rows">${rows}</div></section></article>`;
const logs = (n) => `<div class="wbupdate-log-well"><div class="wbupdate-log" data-wb-element="e${n}">${n}</div></div>`;
const items = (n) => `<div class="wbupdate-items"><a class="wbupdate-item-id" data-wb-jump="${n}" data-wb-topic="a">(${n})</a></div>`;
function setup(html) {
  const h = harness({});
  const toggle = parse('<button id="session-controls-trigger" data-wbonly="1"></button>')[0];
  h.sandbox.$ = (id) => id === 'session-controls-trigger' ? toggle : null;
  h.sandbox.wsTn = (k, n) => k + ':' + n;
  h.merge(html);
  return { ...h, toggle };
}
const merged = h => h.box.querySelectorAll('[data-wb-merged-card]');
const keys = h => h.box.children.filter(n => n.hasAttribute('data-entry')).map(n => n.getAttribute('data-entry'));

for (const posture of [true, false]) test(`whiteboard cards remain chronological with posture ${posture}`, () => {
  const h = setup(turn('01') + card('02', 'a', logs(1)) + turn('03') + card('04', 'a', logs(2) + items(1)));
  h.toggle.setAttribute('data-wbonly', posture ? '1' : '0');
  const originals = h.box.children.slice();
  h.merge(turn('05') + card('06', 'b', logs(3)));
  h.merge(card('00', 'a', logs(0)));
  assert.deepEqual(keys(h), ['00','01','02','03','04','05','06']);
  assert.equal(merged(h).length, 0);
  assert.equal(h.box.querySelectorAll('[data-wb-merged]').length, 0);
  for (const row of originals) { assert.ok(h.box.children.includes(row)); assert.equal(row.hidden, false); }
  assert.deepEqual(h.box.querySelectorAll('.wbupdate-log').map(n => n.textContent), ['0','1','2','3']);
  assert.equal(h.box.querySelectorAll('.wbupdate-item-id').length, 1);
});
