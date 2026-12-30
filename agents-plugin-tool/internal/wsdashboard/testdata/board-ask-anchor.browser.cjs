'use strict';
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, controls, mode] = process.argv.slice(2);

async function settled(page) {
  await page.evaluate(() => { window.quiet = 0; });
  await page.waitForFunction(() => {
    const s = WsBoardScroll, root = window.reader;
    const idle = !Object.values(wsLayoutScheduler.pending()).some(Boolean) &&
      (!s.free() || (s.ready() && !s.scrolling() && !s.active())) && !s.keeping() &&
      !wbHistory.keeping(root) && (!root.wbViewOwner || root.wbViewOwner.ready());
    window.quiet = idle ? window.quiet + 1 : 0;
    return window.quiet >= 3;
  });
}

async function exercise(browser) {
  const tab = await browser.newPage({ viewport: { width: mode === 'dock' ? 2560 : 1440, height: 900 }, reducedMotion: 'reduce' });
  applyDefaultTimeouts(tab);
  const errors = [];
  tab.on('pageerror', e => errors.push(e.message));
  if (mode === 'dock') await tab.addInitScript(() => {
    if (location.pathname !== '/s/boardsession') return;
    localStorage.setItem('ws.dashboard.cards.boardsession', JSON.stringify({
      cards: [], topics: [{ n: 'alpha', p: 1 }],
      gallery: { v: 1, rev: 1, active: 'topic', pages: [{ id: 'topic', root: { topic: 'alpha' } }] }
    }));
    localStorage.setItem('ws.dashboard.bgal.cursor', '{"scope":"session"}');
  });
  await tab.goto(base + '/s/boardsession');
  const page = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
  await page.waitForFunction(() => window.__wsBoardJsonStats?.snapshots === 1 && window.WsCards?.bound());
  if (mode === 'dock') {
    await page.locator('.gal-dot.page[data-page-id="topic"]').evaluate(n => n.click());
  }
  await page.locator('.wb-asks #item-1').waitFor();
  const actual = await page.evaluate(() => {
    const ask = document.getElementById('item-1'), col = document.getElementById('bcol');
    const topic = window.viewed = ask.closest('section.topic');
    const root = window.reader = wbHistory.keep(ask, { capture: false }).scroller;
    window.read = fn => new Promise((resolve, reject) => wsReadPhase(() => {
      try { resolve(fn()); } catch (error) { reject(error); }
    }));
    window.place = fn => read(fn).then(top => new Promise(resolve => wsWritePhase(() => {
      root.scrollTop = top;
      resolve();
    })));
    if (root === col && WsBoardAnchor.free() && col.contains(topic)) return 'column';
    if (root === document.scrollingElement && !WsBoardAnchor.free() && topic.closest('.dgrid.board > #bcol')) return 'document';
    if (root.matches('#bgal .gal-page[data-active] section.topic > .gal-pbody') && WsCards.docked().includes(topic)) return 'dock';
    return root.tagName + '#' + root.id + '.' + root.className + ' in ' + document.querySelector('#grid').className;
  });
  assert.equal(actual, mode);
  await settled(page);
  const update = async op => {
    const n = await page.evaluate(() => __wsBoardJsonStats.deltas);
    assert.equal((await fetch(controls + '?op=' + op)).status, 204);
    await page.waitForFunction(n => __wsBoardJsonStats.deltas > n && WsBoardState().renderedHash === WsBoardState().latestHash, n);
    await settled(page);
    assert.deepEqual(await page.evaluate(() => [
      __wsBoardJsonStats.fallback, WsBoardState().pending, viewed.isConnected, reader.isConnected,
      document.querySelectorAll('[data-wb-stub],[data-wb-virtual],.oq-updates,.oq-pull,[data-board-held]').length
    ]), [0, [], true, true, 0]);
  };
  // A stuck jump bar can release as we move into the asks. Recenter on
  // the settled reading band after that transition.
  const center = () => page.evaluate(() => place(() => {
    const r = document.getElementById('item-1').getBoundingClientRect();
    const point = WsBoardScroll.captureReading(reader).chain[0];
    return reader.scrollTop + r.top + r.height / 2 - point.node.getBoundingClientRect().top - point.offset;
  }));
  await center();
  await settled(page);
  await center();
  await settled(page);
  const position = () => page.evaluate(() => read(() => {
    const item = document.getElementById('item-1'), anchor = WsBoardScroll.captureReading(reader);
    const point = anchor.chain[0], line = point.node.getBoundingClientRect().top + point.offset;
    const origin = reader.matches('.gal-pbody') ? reader.getBoundingClientRect().top + reader.clientTop - reader.scrollTop :
      viewed.getBoundingClientRect().top;
    return { key: anchor.key, ask: !!anchor.ask && item.contains(point.node), top: reader.scrollTop,
      depth: line - origin, history: item.matches('.wb-hitem[data-item="1"]') && viewed.contains(item),
      distance: line - item.getBoundingClientRect().bottom };
  }));
  const before = await position();
  assert(before.ask && before.key === 't:alpha' && before.top > 0, JSON.stringify(before));
  // Check that the pane and document actually ran a center transaction.
  // An unchanged scrollTop alone would also pass for an ignored dock.
  await page.evaluate(() => {
    const delta = WsBoardScroll.readingDelta;
    window.restoredAsk = false;
    WsBoardScroll.readingDelta = function(anchor, root) {
      if (root === reader && anchor.key === 't:alpha' && anchor.ask) window.restoredAsk = true;
      return delta.apply(this, arguments);
    };
  });
  await update('ask-settle');
  const after = await position();
  console.log(mode, { before, after });
  assert.equal(await page.locator('.wb-asks #item-1').count(), 0);
  assert(after.history && after.distance > 100, 'the old id now belongs to a distinct earlier history row');
  assert.equal(after.key, before.key);
  assert(Math.abs(after.depth - before.depth) <= 1, 'the same topic depth stays on the reading line');
  if (mode !== 'column') assert(await page.evaluate(() => restoredAsk), 'the active scroller restored the vanished ask');
  if (mode !== 'dock') assert(after.top > before.top + 20, 'the earlier topic grew and required compensation');

  if (mode === 'column') {
    await page.evaluate(() => place(() => reader.scrollHeight - reader.clientHeight - 12));
    await settled(page);
    const extent = () => page.evaluate(() => read(() => {
      const max = reader.scrollHeight - reader.clientHeight;
      const last = viewed.querySelector('#item-6').getBoundingClientRect();
      return { max, gap: max - reader.scrollTop, height: last.height,
        trailing: reader.getBoundingClientRect().bottom + max - reader.scrollTop - last.bottom };
    }));
    const full = await extent();
    assert(Math.abs(full.gap - 12) <= 1);
    await update('ask-shrink');
    const short = await extent();
    console.log('bottom clamp', { full, short });
    assert(full.height > short.height + 50 && full.max > short.max + 12);
    assert(Math.abs(short.gap) <= 1, 'shrink clamps at the native maximum');
    assert(Math.abs(short.trailing - full.trailing) <= 1, 'no padding or spacer added below the last ask');
  }
  assert.deepEqual(errors, []);
}

(async () => {
  const browser = await chromium.launch();
  try { await exercise(browser); } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
