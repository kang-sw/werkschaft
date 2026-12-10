// Harness-free: node internal/wsdashboard/testdata/rail-hold-dot.test.cjs
'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const railSource = require('./asset-source.cjs').readAssetSource('wsdashboard', 'rail.js');

const { makeMiniDOM } = require('./rail-test-dom.cjs');

function rowHTML(rid, asks, showDot) {
  const dot = showDot ? '<span class="qbn"><svg class="i"><use href="#i-rail-ask"/></svg><span class="d-qbn-sub">×' + showDot + '</span></span>' : '';
  return `<div class="rs" data-rid="${rid}" data-asks="${asks}"><a class="rl" href="/s/${rid}"><span class="rid">${rid}</span></a><a class="drtail" href="/s/${rid}">${dot}<span class="drslot"></span></a><template class="shp-source">hover</template></div>`;
}

function railHTML(headerCount, rowsHTML) {
  const chip = headerCount > 0 ? `<span class="chip policy">${headerCount}</span>` : '';
  return `<div class="rhd">${chip}</div><div class="rlist">${rowsHTML}</div>`;
}

test('rail.js mergeRows hides .qbn on hold and raises no new-question attention or notice on unhold', () => {
  const window = {};
  vm.runInNewContext(railSource, { window });
  const { doc } = makeMiniDOM();

  const initialHTML = railHTML(2, rowHTML('away', '1 2', 2) + rowHTML('shown', '', false));
  const root = doc.createElement('div');
  root.innerHTML = initialHTML;

  const base = window.WsRail.rowInputFull(initialHTML, doc);
  assert.ok(base, 'rowInputFull parses initial rail');

  const attn = window.WsRail.attention();
  const notif = window.WsRail.notices();
  // Baseline first observation (away has open asks 1 and 2, dot visible).
  attn.sync(root.querySelectorAll('.rs[data-rid]'), 'shown', 'New question');
  assert.equal(notif.read(root.querySelectorAll('.rs[data-rid]'), true).length, 0);
  assert.ok(root.querySelectorAll('.rs[data-rid]')[0].querySelector('.qbn'), 'initial away row shows .qbn');

  // 1. All asks in away are held -> server patches away row with .qbn removed, data-asks="1 2" unchanged.
  const heldInput = window.WsRail.rowInputPatch(base, {
    hash: 'h1',
    order: ['away', 'shown'],
    rows: [{ key: 'away', hash: 'r1', html: rowHTML('away', '1 2', false) }]
  }, doc);
  assert.ok(heldInput, 'rowInputPatch accepts hold update');
  const mergedHeld = window.WsRail.mergeRows(root, base, heldInput);
  assert.equal(mergedHeld, true, 'mergeRows patches visible row markup when .qbn hides');
  const awayAfterHold = root.querySelectorAll('.rs[data-rid]')[0];
  assert.equal(awayAfterHold.getAttribute('data-asks'), '1 2', 'data-asks unchanged on hold');
  assert.equal(awayAfterHold.querySelector('.qbn'), null, '.qbn hidden when every open ask is held');

  attn.sync(root.querySelectorAll('.rs[data-rid]'), 'shown', 'New question');
  assert.equal(awayAfterHold.classList.contains('attn'), false, 'holding does not flag attention');
  assert.equal(notif.read(root.querySelectorAll('.rs[data-rid]')).length, 0, 'holding raises no notice');

  // 2. Ask 1 is unheld -> server patches away row with .qbn back, data-asks="1 2" still unchanged.
  const unheldInput = window.WsRail.rowInputPatch(heldInput, {
    hash: 'h2',
    order: ['away', 'shown'],
    rows: [{ key: 'away', hash: 'r2', html: rowHTML('away', '1 2', 1) }]
  }, doc);
  assert.ok(unheldInput, 'rowInputPatch accepts unhold update');
  const mergedUnheld = window.WsRail.mergeRows(root, heldInput, unheldInput);
  assert.equal(mergedUnheld, true, 'mergeRows patches visible row markup when .qbn returns');
  const awayAfterUnhold = root.querySelectorAll('.rs[data-rid]')[0];
  assert.equal(awayAfterUnhold.getAttribute('data-asks'), '1 2', 'data-asks unchanged on unhold');
  assert.ok(awayAfterUnhold.querySelector('.qbn'), '.qbn reappears on unhold');

  assert.match(awayAfterUnhold.querySelector('.qbn').innerHTML, /×1/);
  assert.match(awayAfterUnhold.querySelector('.qbn').innerHTML, /#i-rail-ask/);
  attn.sync(root.querySelectorAll('.rs[data-rid]'), 'shown', 'New question');
  assert.equal(awayAfterUnhold.classList.contains('attn'), false, 'unholding must not flag new-question attention');
  assert.equal(awayAfterUnhold.classList.contains('attn-flash'), false, 'unholding must not flash');
  assert.equal(notif.read(root.querySelectorAll('.rs[data-rid]')).length, 0, 'unholding must not emit a new-question notification');

  // 3. Contrast: an actual new ask ID ("3") arriving in data-asks DOES still flag and notify.
  const newAskInput = window.WsRail.rowInputPatch(unheldInput, {
    hash: 'h3',
    order: ['away', 'shown'],
    rows: [{ key: 'away', hash: 'r3', html: rowHTML('away', '1 2 3', 2) }]
  }, doc);
  assert.equal(window.WsRail.mergeRows(root, unheldInput, newAskInput), true);
  const awayNewAsk = root.querySelectorAll('.rs[data-rid]')[0];
  attn.sync(root.querySelectorAll('.rs[data-rid]'), 'shown', 'New question');
  assert.equal(awayNewAsk.classList.contains('attn'), true, 'real new ask flags attention');
  const events = notif.read(root.querySelectorAll('.rs[data-rid]'));
  assert.equal(events.length, 1);
  assert.equal(events[0].kind, 'ask');
  assert.deepEqual([...events[0].ids], ['3']);
});
