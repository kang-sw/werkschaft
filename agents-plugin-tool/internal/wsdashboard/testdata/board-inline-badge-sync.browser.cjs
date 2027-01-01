'use strict';
const assert = require('node:assert/strict');

exports.badges = async ({page, section, scroll, update, idle}) => {
  // Keep one held ask and one local answer above the reading position. Both
  // still count as topics, but neither belongs in the floating open segment.
  await section('T02').locator('.card.policy .opt[data-opt="a"]').click();
  assert(await section('T12').evaluate(n => WsBoardAnchor.select(n, {smooth: false})));
  await section('T12').waitFor({state: 'visible'});
  await idle();
  await scroll('T12', 330);
  await page.evaluate(() => {
    const probe = window.__badge = {refresh: 0, counts: 0, filters: 0, full: 0};
    function track(owner, name, key, when = () => true) {
      const original = owner[name];
      if (typeof original !== 'function') throw Error('missing ' + name);
      owner[name] = function (...args) {
        if (when(...args)) probe[key]++;
        return original.apply(this, args);
      };
    }
    track(wbPill, 'refresh', 'refresh');
    track(WsCards, 'syncTopicCounts', 'counts');
    track(WsBoardScroll, 'beginUpdate', 'filters', reason => reason === 'filter');
    track(WsCards, 'decorate', 'full', scope => !scope);
    probe.draft = __topic('T02').querySelector('.opt[data-opt="a"]');
    probe.reader = __topic('T12');
  });

  const read = () => page.evaluate(() => __read(() => {
    const edge = (side, kind) => Number(document.querySelector(
      '.oq-wrap.wb-oq-' + side + ' .oq-pill:not([inert]) .oq-seg[data-k="' + kind + '"] .n').textContent);
    const badge = selector => {
      const button = document.querySelector(selector);
      const count = button.querySelector('.board-state-count').textContent;
      if (!button.getAttribute('aria-label').endsWith(' ' + count)) throw Error('stale aria label ' + selector);
      if (button.matches('[role=radio]') && (button.dataset.count !== count ||
          button.title !== button.getAttribute('aria-label') || button.hasAttribute('data-zero') !== (count === '0'))) {
        throw Error('stale badge attributes ' + selector);
      }
      return Number(count);
    };
    const {refresh, counts, filters, full, draft, reader} = __badge;
    return {
      refresh, counts, filters, full, deltas: WsBoardState().jsonStats.deltas,
      open: [edge('top', 'open'), edge('bot', 'open')],
      held: [edge('top', 'held'), edge('bot', 'held')],
      asks: ['.board-state-radio', '.board-state-option'].map(s => badge(s + '[data-filter=asks]')),
      trigger: badge('.board-state-trigger[data-filter=open]'),
      protected: [draft.isConnected && draft.getAttribute('aria-pressed') === 'true',
        wbPill.isHeld(__topic('T01').querySelector('.card.policy'))],
      reading: [reader === __topic('T12'), reader.getBoundingClientRect().top, WsBoardScroll.captureReading(__holdScroller())?.key],
      virtual: ['T03', 'T21', 'T12'].map(name => __topic(name).hasAttribute('data-wb-virtual')),
    };
  }));
  let last = await read();
  assert.deepEqual(last.virtual, [true, true, false], JSON.stringify(last));
  assert.deepEqual(last.reading.filter((_, i) => i !== 1), [true, 't:T12'], JSON.stringify(last));
  assert.deepEqual(last.open, [0, 0]);
  assert.deepEqual(last.asks, [2, 2]);
  assert.deepEqual(last.held, [1, 0]);
  assert.deepEqual(last.protected, [true, true]);
  assert.equal(last.trigger, 21);

  async function change(name, op, top, bottom, asks, held = [1, 0]) {
    await update(name, op);
    const now = await read();
    const label = name + ' ' + op + ' ' + JSON.stringify(now);
    assert.equal(now.deltas, last.deltas + 1, label);
    assert.equal(now.refresh, last.refresh + 1, label);
    if (asks !== last.asks[0]) assert.equal(now.counts, last.counts + 1, label);
    assert.deepEqual(now.open, [top, bottom], label);
    assert.deepEqual(now.held, held, label);
    assert.deepEqual(now.asks, [asks, asks], label);
    assert.equal(now.trigger, op === 'close' ? 20 : 21, label);
    assert.deepEqual(now.protected, last.protected, label);
    assert.deepEqual(now.reading, last.reading, label);
    assert.deepEqual(now.virtual, [true, true, false], label);
    assert.equal(now.filters + now.full, 0, label);
    last = now;
  }

  await change('T03', 'ask', 1, 0, 3);
  await change('T21', 'ask', 1, 1, 4);
  await change('T03', 'hold', 0, 1, 4, [2, 0]);
  await change('T03', 'unhold', 1, 1, 4);
  await change('T21', 'hold', 1, 0, 4, [1, 1]);
  await change('T21', 'unhold', 1, 1, 4);
  for (const name of ['T03', 'T21']) {
    await change(name, 'close', +(name !== 'T03'), +(name !== 'T21'), 3);
    // A new ask reopens a closed topic at the top, so T21 joins T03 above.
    await change(name, 'ask', name === 'T21' ? 2 : 1, +(name !== 'T21'), 4);
  }
  await change('T03', 'answer', 1, 0, 3);
  await change('T21', 'answer', 0, 0, 2);
  await change('T12', 'ask', 0, 0, 3);
  await change('T12', 'answer', 0, 0, 2);
};
