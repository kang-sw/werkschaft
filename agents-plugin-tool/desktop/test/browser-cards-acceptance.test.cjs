'use strict';
// The parts of the native browser-card acceptance that need no Electron: its
// synthetic site, what its evidence keeps, and the order it accepts as proof.
const test = require('node:test');
const assert = require('node:assert/strict');
const { ORIGIN, DEMO, browserPages, traceEvent, hidOnAnswer, assertReveal } = require('./acceptance/browser-cards.electron.cjs');

test('the synthetic site answers only its own host', async () => {
  const pages = browserPages();
  assert.equal(new URL(ORIGIN).hostname.endsWith('.invalid'), true);
  assert.equal(pages.respond({ url: 'https://camera-card.invalid/' }), undefined);
  const plain = await pages.respond({ url: ORIGIN + '/alpha' }).text();
  assert.equal(plain.includes('id="field"'), false);
  const form = await pages.respond({ url: ORIGIN + '/alpha/form' }).text();
  assert.equal(form.includes('id="field"'), true);
  assert.equal(form.includes(DEMO), false, 'only a restored page can hold the demo input');
});

test('the failing page fails only while it is broken', () => {
  const pages = browserPages();
  assert.equal(pages.respond({ url: ORIGIN + '/alpha/broken' }).type, 'default');
  pages.state.broken = true;
  assert.equal(pages.respond({ url: ORIGIN + '/alpha/broken' }).type, 'error');
  assert.equal(pages.respond({ url: ORIGIN + '/alpha' }).type, 'default');
});

test('evidence keeps no still, page text or address', () => {
  const secret = 'data:image/jpeg;base64,AAAA';
  assert.deepEqual(traceEvent({ id: 'f1-c1', event: 'snapshot', gen: 3, dataUrl: secret }), { id: 'f1-c1', event: 'snapshot', gen: 3, jpeg: true });
  assert.equal(traceEvent({ id: 'f1-c1', event: 'snapshot', gen: 3, dataUrl: 'data:image/png;base64,AAAA' }).jpeg, false);
  assert.deepEqual(traceEvent({ id: 'f1-c1', event: 'context-menu', x: 1, y: 2, linkUrl: ORIGIN, pageUrl: ORIGIN, selectionText: DEMO, isEditable: true }),
    { id: 'f1-c1', event: 'context-menu', x: 1, y: 2 });
  assert.deepEqual(traceEvent({ id: 'f1-c1', event: 'load-failed', url: ORIGIN, code: -2, description: 'ERR_FAILED' }),
    { id: 'f1-c1', event: 'load-failed', code: -2 });
});

test('a hide counts only after the answer for the still that was sent', () => {
  const sent = { event: 'snapshot', gen: 4, jpeg: true }, ready = { op: 'snapshotReady', gen: 4 }, hide = { visible: false };
  assert.equal(hidOnAnswer([sent, ready, hide]), true);
  assert.equal(hidOnAnswer([sent, hide, ready]), false, 'the time limit hid it first');
  assert.equal(hidOnAnswer([sent, hide]), false);
  assert.equal(hidOnAnswer([{ ...sent, gen: 3 }, ready, hide]), false);
  assert.equal(hidOnAnswer([{ ...sent, jpeg: false }, ready, hide]), false);
  assert.equal(hidOnAnswer([sent, ready]), false, 'nothing was hidden');
});

test('a reveal is announced, shown and confirmed as one generation', () => {
  const reveal = { event: 'reveal', gen: 5 }, show = { visible: true }, shown = { event: 'shown', gen: 5 };
  assertReveal([reveal, show, shown]);
  assert.throws(() => assertReveal([show, reveal, shown]));
  assert.throws(() => assertReveal([reveal, shown, show]));
  assert.throws(() => assertReveal([reveal, show, { ...shown, gen: 6 }]));
});
