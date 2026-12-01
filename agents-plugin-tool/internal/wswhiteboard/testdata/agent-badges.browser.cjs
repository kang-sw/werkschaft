const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['light', 'dark']) {
      const page = await browser.newPage({ colorScheme: theme, viewport: { width: 1100, height: 700 } });
      await page.request.get(process.argv[2] + '/status?value=running');
      await page.goto(process.argv[2]);
      const topic = page.locator('.topic[data-topic="work"]');
      await topic.waitFor();
      assert.equal(await topic.locator('.tname').innerText(), 'Work');
      assert.equal(await page.locator('.wb-agent').count(), 0);
      assert.equal(await topic.locator('a[href="/s/child123"]').count(), 0);
      await page.request.get(process.argv[2] + '/status?value=done');
      await page.reload();
      await topic.waitFor();
      assert.equal(await page.locator('.wb-agent').count(), 0);
      await page.request.get(process.argv[2] + '/status?value=closed');
      await page.reload();
      await topic.waitFor();
      assert.equal(await page.locator('.wb-agent').count(), 0);
      console.log(theme + ': topic card omits agent badges across running/done/closed states PASS');
      await page.close();
    }
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exit(1); });
