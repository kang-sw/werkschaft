// Run through TestModelHistoryEntriesBrowser against disposable fixture sessions.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates] = process.argv.slice(2);
const screenshots = process.env.MODEL_HISTORY_SCREENSHOTS || '';
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [1440, 420]) {
      const context = await browser.newContext({ viewport: { width, height: 900 }, locale: 'en-US' });
      const tab = await context.newPage(), errors = [], events = [];
      tab.on('pageerror', e => errors.push(e.message));
      tab.on('websocket', ws => ws.on('framereceived', f => {
        try { events.push(JSON.parse(f.payload)); } catch {}
      }));
      assert.equal((await fetch(updates)).status, 204);
      await tab.goto(base + '/s/livesession');
      const host = tab.locator('iframe.sframe.on');
      await host.waitFor({ state: 'visible' });
      const page = await (await host.elementHandle()).contentFrame();
      await page.locator('#r-entries .centries [data-entry]').first().waitFor({ state: 'attached' });
      if (!(await page.locator('#convo').isVisible())) await page.locator('#tabbar [data-tab="convo"], #conv-sys-group [data-tab-id="main"]').first().click();
      // The initial stream sends mode; entries already match the page's held hash.
      const deadline = Date.now() + 15000;
      while (!events.some(e => e.event === 'region' && e.data.name === 'mode')) {
        assert(Date.now() < deadline, 'initial session mode delivered');
        await new Promise(resolve => setTimeout(resolve, 20));
      }
      assert.equal(await page.locator('.modelhistory-trigger').count(), 0, 'trigger absent at load');
      assert.equal(await page.locator('.modelhistory-popover').count(), 0, 'popover absent at load');
      await page.evaluate(() => {
        window.originalBox = document.querySelector('#r-entries .centries');
        window.originalEntries = [...window.originalBox.children];
      });
      for (const model of ['first-model', 'second-model', 'third-model', '', 'restored-model']) {
        const hash = await page.locator('#r-head').getAttribute('data-h');
        assert.equal((await fetch(updates + '?model=' + encodeURIComponent(model))).status, 204);
        await page.waitForFunction(h => document.querySelector('#r-head').getAttribute('data-h') !== h, hash);
        assert.equal(await page.locator('.modelhistory-trigger, .modelhistory-popover, template.modelhistory-source').count(), 0, 'model changes never restore removed history UI');
        assert.equal(await page.evaluate(() => {
          const root = document.querySelector('#r-entries'), box = root.querySelector(':scope > .centries');
          return root.querySelector(':scope > .thead').nextElementSibling === box &&
            box === window.originalBox && box.children.length === window.originalEntries.length &&
            window.originalEntries.every((n, i) => box.children[i] === n);
        }), true, 'model changes preserve shell order and entry identity');
      }
      if (screenshots && width === 1440) {
        fs.mkdirSync(screenshots, { recursive: true });
        await tab.screenshot({ path: path.join(screenshots, 'clean-header.png') });
      }
      assert.deepEqual(errors, [], 'no page errors');
      console.log(width + ': removed history UI stays absent across model updates; entry identity retained');
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exit(1); });
