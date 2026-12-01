const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['light', 'dark']) {
      const context = await browser.newContext({ colorScheme: theme, reducedMotion: 'reduce', viewport: { width: 1600, height: 900 } });
      context.setDefaultTimeout(12000);
      const page = await context.newPage();
      await page.request.get(process.argv[3] + '/?value=running');
      await page.goto(process.argv[2] + '/s/livesession');
      await page.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement?.dataset.rid === 'livesession');
      const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      const badge = frame.locator('.wb-agent');
      await badge.waitFor();
      assert.match(await badge.innerText(), /running/);
      const documentIdentity = await frame.evaluate(() => {
        window.__badgeDocument = 'same-document';
        return document.documentElement.dataset.rid;
      });
      assert.equal(documentIdentity, 'livesession');
      await page.request.get(process.argv[3] + '/?value=idle');
      await frame.waitForFunction(() => document.querySelector('.wb-agent-state')?.textContent === 'idle');
      assert.equal(await frame.evaluate(() => window.__badgeDocument), 'same-document');
      await page.request.get(process.argv[3] + '/?value=closed');
      await frame.waitForFunction(() => document.querySelector('.wb-agent')?.dataset.agentStatus === 'closed');
      assert.equal(await badge.count(), 1);
      assert.equal(await badge.getAttribute('data-wb-nav'), null);
      assert.equal(await badge.getAttribute('href'), '/s/boardsession');
      await badge.click();
      await page.waitForURL('**/s/boardsession');
      await page.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement?.dataset.rid === 'boardsession');
      console.log(theme + ': live SSE idle/closed badge, closed retention and dashboard session navigation PASS');
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exit(1); });
