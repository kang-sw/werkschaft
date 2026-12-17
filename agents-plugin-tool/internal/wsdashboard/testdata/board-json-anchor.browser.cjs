'use strict';
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, controls] = process.argv.slice(2);
const shots = process.env.WS_BOARD_HOLD_SHOTS;

async function exercise(browser, legacy) {
  const tab = await browser.newPage({ viewport: { width: 1440, height: 900 }, reducedMotion: 'no-preference' });
  applyDefaultTimeouts(tab);
  let page;
  const errors = [], sockets = [];
  tab.on('pageerror', e => errors.push(e.message));
  tab.on('websocket', ws => sockets.push(ws.url().includes('board_json_v1')));
  const publish = async op => assert.equal((await fetch(controls + '?op=' + op)).status, 204);
  async function settled() {
    await page.evaluate(() => { window.quietFrames = 0; });
    await page.waitForFunction(() => {
      const p = wsLayoutScheduler.pending(), s = WsBoardScroll;
      const idle = s.ready() && !s.active() && !s.scrolling() && !s.keeping() &&
        !p.reads && !p.writes && !p.postReads && !p.trailingWrites && !p.frame && !p.holds && !p.flushing;
      window.quietFrames = idle ? window.quietFrames + 1 : 0;
      return window.quietFrames >= 3;
    });
  }
  const measure = () => page.evaluate(() => {
    const col = document.querySelector('#bcol'), s = WsBoardScroll, stats = __wsBoardJsonStats;
    const pill = document.querySelector('.wb-oq-bot button.oq-unread');
    const row = document.getElementById(probe.id);
    return {
      id: row?.id, y: row?.getBoundingClientRect().top - col.getBoundingClientRect().top,
      top: col.scrollTop, max: col.scrollHeight - col.clientHeight, model: s.model().maxScroll(),
      unread: wbPill.unread, label: pill?.getClientRects().length ? pill.textContent : '',
      pending: wbPill.pending, active: s.active(), keeping: !!s.keeping(), state: s.state(),
      starts: probe.starts, commits: probe.commits, smooth: probe.smooth,
      deltas: stats.deltas, patched: stats.patched, fallback: stats.fallback, slow: stats.slow,
    };
  });
  async function update(op, count) {
    const before = await measure();
    await publish(op);
    await page.waitForFunction(n => probe.commits.length > n, before.starts);
    await settled();
    let after = await measure();
    console.log(legacy ? 'legacy' : 'json', op, JSON.stringify(after), 'drift', after.y - before.y);
    assert.equal(after.starts - before.starts, 1, 'single board capture including fallback');
    assert.deepEqual(after.commits.slice(before.starts).map(c => c.arrivals), [count]);
    assert.equal(after.deltas - before.deltas, legacy ? 0 : 1);
    if (legacy && op === 'anchor-grow' && after.pending) {
      // The classic reader can stage edits to exposed text. Explicit
      // release is a separate user operation with no new arrivals.
      assert.equal(after.pending, 1);
      assert.equal(after.y, before.y);
      await page.evaluate(() => wbPill.apply());
      await settled();
      after = await measure();
      assert.equal(after.starts, before.starts + 2);
      assert.equal(after.commits.at(-1).arrivals, 0);
      console.log('legacy release', JSON.stringify(after), 'drift', after.y - before.y);
    }
    assert.equal(after.pending, 0);
    assert.equal(after.keeping || after.active, false);
    assert(Math.abs(after.max - after.model) <= 1);
    return after;
  }
  try {
    if (legacy) {
      await publish('anchor');
      await tab.goto(base);
      await tab.evaluate(() => localStorage.setItem('ws.boardJson', '0'));
    }
    await tab.goto(base + '/s/boardsession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor();
    page = await (await host.elementHandle()).contentFrame();
    await page.waitForFunction(legacy => window.WsBoardAnchor?.select &&
      (legacy || window.__wsBoardJsonStats?.snapshots === 1), legacy);
    const alpha = page.locator('section.topic[data-topic="alpha"]');
    await alpha.evaluate(n => WsBoardAnchor.select(n, { smooth: false }));
    console.log('session', await page.evaluate(() => [document.body.className, WsBoardScroll.state(), document.getElementById('bcol').clientHeight, !!window.wbPill?.tail]));
    const frame = alpha.locator('#p1 iframe.doc-frame');
    await frame.waitFor();
    const panel = await (await frame.elementHandle()).contentFrame();
    await panel.getByText('Reading notes.').waitFor();
    await settled();
    assert.equal(sockets.includes(true), !legacy);
    assert(sockets.length > 0);
    const row = alpha.locator('.wb-entry').filter({ hasText: 'Reading row 06.' });
    await row.waitFor();
    await row.evaluate(el => {
      const col = document.querySelector('#bcol'), s = WsBoardScroll;
      const begin = s.beginUpdate, commit = s.commitUpdate, scroll = col.scrollTo;
      const probe = window.probe = { id: el.id, starts: 0, commits: [], smooth: [] };
      s.beginUpdate = function(reason) {
        if (reason === 'board') probe.starts++;
        return begin.apply(this, arguments);
      };
      s.commitUpdate = function(token) {
        if (token?.reason === 'board') {
          probe.commits.push({ arrivals: token.arrivals, follow: token.follow });
          // The board has applied the WS patch, but its scheduled scroll
          // correction has not run. Inject the competing gesture now.
          if (probe.interrupt === 'wheel') {
            col.dispatchEvent(new WheelEvent('wheel', { deltaY: -110, bubbles: true }));
            col.scrollTop = probe.target;
          } else if (probe.interrupt === 'drag') {
            col.dispatchEvent(new PointerEvent('pointerdown', { pointerId: 42, bubbles: true }));
            probe.dragged = s.drag({ on: true, id: 42, scr: col }, -110);
            col.dispatchEvent(new PointerEvent('pointerup', { pointerId: 42, bubbles: true }));
          }
          probe.interrupt = null;
        }
        return commit.apply(this, arguments);
      };
      col.scrollTo = function(options) {
        if (options.behavior === 'smooth') probe.smooth.push(options.top);
        return scroll.apply(this, arguments);
      };
      const box = el.getBoundingClientRect();
      col.scrollTop += box.top + box.height / 2 - col.getBoundingClientRect().top - col.clientHeight / 2;
    });
    await settled();
    const initial = await measure();
    console.log('reading', JSON.stringify(initial));
    assert(initial.id && initial.y > 0 && initial.y < 450 && initial.top > 0 && initial.max - initial.top > 300);
    const history = (result, unread) => {
      assert.equal(result.id, initial.id);
      assert(Math.abs(result.y - initial.y) <= 1, 'reading row drifted ' + (result.y - initial.y) + 'px');
      assert.equal(result.unread, unread);
      assert.equal(Number(result.label.match(/\d+/)?.[0] || 0), unread);
      assert.deepEqual(result.smooth, []);
    };
    history(initial, 0);
    const grown = await update('anchor-grow', 0);
    history(grown, 0);
    assert(grown.top > initial.top + 30, 'mutation above the row required compensation');
    assert.equal(grown.patched - initial.patched, legacy ? 0 : 1);

    const oldHeight = await frame.evaluate(n => n.offsetHeight);
    // An off-screen document suspends its own size observer. Deliver the
    // late height from its real browsing context through the host bridge.
    const current = await (await frame.elementHandle()).contentFrame();
    await current.evaluate(height => {
      const docKey = document.querySelector('meta[name="wb-doc-key"]').content;
      parent.postMessage({ wbDoc: 'height', docKey, height }, '*');
    }, oldHeight + 154);
    await page.waitForFunction(h => document.querySelector('#p1 iframe').offsetHeight === h, oldHeight + 154);
    await settled();
    const resized = await measure();
    console.log('late panel', resized.top - grown.top, 'drift', resized.y - initial.y);
    history(resized, 0);
    assert(resized.top > grown.top + 50);
    const burst = await update('anchor-burst', 2);
    history(burst, 2);
    if (!legacy) {
      assert.equal(burst.slow, 0);
      const order = await update('anchor-reorder', 0);
      history(order, 2);
      assert(order.top < burst.top - 30);
      assert.equal(await page.locator('#r-board > section.topic').first().getAttribute('data-topic'), 'alpha');
      history(await update('anchor-reorder', 0), 2);
      // Break only beta's live projection. Alpha must still patch once.
      await page.locator('section.topic[data-topic="beta"] > .tophead').evaluate(n => n.remove());
      await settled();
      const previous = await measure();
      const mixed = await update('anchor-mixed', 1);
      history(mixed, 3);
      assert.deepEqual([mixed.patched - previous.patched, mixed.slow - previous.slow, mixed.fallback - previous.fallback], [1, 1, 1]);
      assert.equal(await alpha.locator('.wb-entry').filter({ hasText: 'Mixed arrival.' }).count(), 1);
      assert.equal(await page.locator('section.topic[data-topic="beta"] .wb-entry').filter({ hasText: 'Revised other topic.' }).count(), 1);
      if (shots) await tab.screenshot({ path: path.join(shots, 'board-history-unread.png') });
    }
    await page.locator('.wb-oq-bot button.oq-unread').click();
    await settled();
    const bottom = await measure();
    console.log('pill landing', JSON.stringify(bottom));
    assert(Math.abs(bottom.max - bottom.top) <= 1);
    assert.equal(bottom.unread, 0);
    assert.equal(bottom.label, '');
    assert.deepEqual(bottom.smooth, []);
    const live = await update('append', 1);
    assert(live.max > bottom.max);
    assert.equal(live.commits.at(-1).follow, true);
    assert(live.smooth.length > 0);
    assert(Math.abs(live.smooth.at(-1) - live.max) <= 1);
    assert(Math.abs(live.top - live.max) <= 1);
    assert.equal(live.unread, 0);
    assert.equal(live.label, '');
    if (!legacy && shots) await tab.screenshot({ path: path.join(shots, 'board-live-tail.png') });
    if (!legacy) {
      for (const gesture of ['wheel', 'drag']) {
        const before = await measure();
        const target = before.top - 110;
        await page.evaluate(args => Object.assign(probe, args), { interrupt: gesture, target });
        const result = await update('anchor-burst', 2);
        assert.equal(result.commits.at(-1).follow, true, 'the interrupted update began at the tail');
        if (gesture === 'drag') assert.equal(await page.evaluate(() => probe.dragged), true);
        assert(Math.abs(result.top - target) <= 1, gesture + ' lost its chosen position');
        assert.deepEqual(result.smooth, before.smooth, 'interrupted update cannot glide');
        assert.equal(result.unread, 2);
        await page.locator('.wb-oq-bot button.oq-unread').click();
        await settled();
        const landed = await measure();
        assert.equal(landed.unread, 0);
        assert(Math.abs(landed.top - landed.max) <= 1);
      }
    }
    assert.deepEqual(errors, []);
  } catch (error) {
    console.error('anchor diagnostics', { legacy, errors, sockets }, await page?.evaluate(() => ({
      stats: window.__wsBoardJsonStats, state: window.WsBoardScroll?.state(), probe: window.probe,
      topics: [...document.querySelectorAll('section.topic')].map(t => [t.dataset.topic, t.querySelectorAll('.wb-entry').length]),
    })));
    throw error;
  } finally { await tab.close(); }
}

(async () => {
  const browser = await chromium.launch();
  try {
    console.log('Chromium', browser.version());
    await exercise(browser, false);
    await exercise(browser, true);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
