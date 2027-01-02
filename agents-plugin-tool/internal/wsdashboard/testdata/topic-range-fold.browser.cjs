'use strict';
// TestTopicRangeFoldBrowser runs each scenario in a fresh session frame.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, scenario] = process.argv.slice(2);
const topic = 'section.topic[data-topic="range"]';
const stub = id => topic + ' details.system-run[data-stub="1"][data-entries~="' + id + '"]';
const initial = 'name=range&before=312&limit=50&stubs=1';
const small = 'name=range&fold=e302&through=e305&before=306&limit=200';

(async () => {
  const browser = await chromium.launch({ headless: true });
  const reads = [], errors = [];
  try {
    const tab = await browser.newPage({ viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
    applyDefaultTimeouts(tab);
    tab.on('pageerror', e => errors.push(e.message));
    const route = /\/s\/boardsession\/topic\?/;
    tab.on('request', r => {
      if (route.test(r.url())) reads.push(new URL(r.url()).search.slice(1));
    });
    await tab.goto(base + '/s/boardsession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor();
    const page = await (await host.elementHandle()).contentFrame();
    await page.waitForFunction(sel => {
      const h = document.querySelector(sel + ' .wb-history');
      return h?._wbHistoryBound && !h._wbHistoryFilling && !h.querySelector('[data-loading]') &&
        h.querySelectorAll('details[data-stub="1"]').length === 3;
    }, topic);
    assert.deepEqual(reads, [initial]);
    const live = page.locator(topic + ' .history-live');
    assert.equal(await live.locator('details[data-stub="1"] .wb-entry').count(), 0);
    assert.equal(await live.locator(':scope > .timeline-row').count(), 51);
    assert.equal(await live.locator('.history-gap').getAttribute('data-count'), '55', 'gap counts members');
    const fold = page.locator(stub('e303'));
    const link = async id => {
      await live.evaluate((root, id) => {
        const a = document.createElement('a');
        a.href = '#' + id;
        a.textContent = 'Jump to ' + id;
        root.closest('.topic').append(a);
      }, id);
      await page.locator(topic + ' a[href="#' + id + '"]').click();
    };

    if (scenario === 'retry') {
      // Keep the actual payload and bounds. Only corrupt the positive
      // marker, which must prevent even a well-formed 200 from mounting.
      let release;
      const gate = new Promise(resolve => { release = resolve; });
      await tab.route(route, async intercepted => {
        const response = await intercepted.fetch();
        const body = await response.json();
        await gate;
        body.fold.last = 'e304';
        await intercepted.fulfill({ response, json: body });
      }, { times: 1 });
      try {
        await fold.locator('summary').click();
        await fold.locator('[role="status"]').waitFor();
        // A second consumer asks for the same members during native open.
        await link('e303');
        await page.waitForFunction(() => !!window.wbHistory.target('e303'));
      } finally { release(); }
      const retry = fold.locator('.wb-fold-retry');
      await retry.waitFor();
      assert.deepEqual(reads, [initial, small], 'link joined the pending toggle');
      assert.equal(await fold.locator('.wb-entry').count(), 0);
      await retry.click();
      await fold.locator('#e303').waitFor();
      assert.deepEqual(await fold.locator(':scope > .wb-entry').evaluateAll(nodes => nodes.map(n => n.id)),
        ['e302', 'e303', 'e304', 'e305']);
      assert.equal(await fold.locator('.wb-fold-status').count(), 0);
      assert.deepEqual(reads, [initial, small, small]);
    } else if (scenario === 'jump') {
      await link('e308');
      await page.waitForFunction(() => {
        const node = document.querySelector('details[open].wb-show-sys > #e308.flash');
        if (!node) return false;
        const r = node.getBoundingClientRect();
        return r.height > 0 && node.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2));
      });
      assert.deepEqual(reads, [initial, 'name=range&fold=e307&through=e311&before=312&limit=200']);
    } else if (scenario === 'restore') {
      const empty = await fold.evaluate(f => f.outerHTML);
      await fold.locator('summary').click();
      await fold.locator('#e303').waitFor();
      await fold.locator('.wb-fsys').click();
      await fold.locator('#e304').waitFor();
      // Replay the server's empty disclosure in the same binding. The
      // members must already be present when restore returns, before the
      // browser dispatches the new details element's toggle.
      const before = await fold.evaluate((f, empty) => {
        const section = f.closest('.topic'), saved = window.wbHistory.capture(section);
        const top = f.querySelector('#e304').getBoundingClientRect().top;
        const scrolled = document.scrollingElement.scrollTop;
        f.outerHTML = empty;
        window.wbHistory.restore(section, saved);
        return { top, scrolled, restored: !!section.querySelector('details[open].wb-show-sys > #e304') };
      }, empty);
      assert(before.restored && before.scrolled > 0, JSON.stringify(before));
      await fold.locator('summary[aria-expanded="true"]').waitFor();
      const after = await fold.evaluate(f => ({ top: f.querySelector('#e304').getBoundingClientRect().top,
        scrolled: document.scrollingElement.scrollTop }));
      assert(Math.abs(before.top - after.top) <= 1 && Math.abs(before.scrolled - after.scrolled) <= 1,
        JSON.stringify({ before, after }));
      assert.deepEqual(reads, [initial, small], 'no expansion or range refetch');
    } else if (scenario === 'budget') {
      const big = page.locator(stub('e201'));
      const snapshot = () => page.evaluate(() => window.wsResidencyLedger.snapshot());
      const before = await snapshot();
      await big.locator('summary').click();
      await big.locator('#e299').waitFor();
      await page.waitForFunction(n => window.wsResidencyLedger.snapshot().connectedNodes.whiteboard >= n + 200,
        before.connectedNodes.whiteboard);
      const expanded = await snapshot();
      assert.equal(await big.locator(':scope > .wb-entry').count(), 200);
      assert.equal(await live.locator(':scope > .timeline-row').count(), 51, 'one row holds the entire run');
      assert(expanded.connectedNodes.total <= expanded.limits.connectedNodes);
      await live.locator('.history-gap [data-load="up"]').click();
      await page.waitForFunction(sel => {
        const root = document.querySelector(sel + ' .history-live');
        return root.querySelector('.wb-history-spacer') && !root.querySelector('[data-loading]') &&
          root.querySelectorAll(':scope > .timeline-row').length <= 80;
      }, topic);
      const rolled = await snapshot();
      assert.equal(rolled.limits.whiteboardRows, 80);
      assert(rolled.connectedNodes.total <= rolled.limits.connectedNodes);
      assert.equal(await live.locator('.history-gap').getAttribute('data-count'), '5');
      assert.deepEqual(reads, [initial, 'name=range&fold=e101&through=e300&before=301&limit=200',
        'name=range&before=56&limit=50&stubs=1']);
    } else throw new Error('unknown scenario ' + scenario);
    assert.deepEqual(errors, []);
    console.log(scenario, reads);
  } catch (err) {
    console.error({ scenario, reads, errors });
    throw err;
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
