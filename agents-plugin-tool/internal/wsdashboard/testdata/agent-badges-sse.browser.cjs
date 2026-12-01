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
      const topic = frame.locator('.topic[data-topic="work"]');
      await topic.waitFor();
      assert.equal(await frame.locator('.wb-agent').count(), 0);
      assert.equal(await topic.locator('a[href="/s/boardsession"]').count(), 0);
      const documentIdentity = await frame.evaluate(() => {
        window.__badgeDocument = 'same-document';
        return document.documentElement.dataset.rid;
      });
      assert.equal(documentIdentity, 'livesession');
      await page.request.get(process.argv[3] + '/?value=idle');
      await page.request.get(process.argv[3] + '/?value=closed');
      await page.reload();
      await page.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement?.dataset.rid === 'livesession');
      const reloadedFrame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await reloadedFrame.locator('.topic[data-topic="work"]').waitFor();
      assert.equal(await reloadedFrame.locator('.wb-agent').count(), 0);
      assert.equal(await reloadedFrame.locator('.topic[data-topic="work"] a[href="/s/boardsession"]').count(), 0);
      console.log(theme + ': topic card omits agent badges across SSE/reloaded states PASS');
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exit(1); });
