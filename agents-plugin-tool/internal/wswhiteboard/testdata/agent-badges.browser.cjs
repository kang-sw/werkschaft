const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['light', 'dark']) {
      const page = await browser.newPage({ colorScheme: theme });
      await page.request.get(process.argv[2] + '/status?value=running');
      await page.goto(process.argv[2]);
      // OS scheme no longer switches the theme: pin the root's data-theme.
      await page.evaluate(value => document.documentElement.setAttribute('data-theme', value), theme);
      const topic = page.locator('.topic[data-topic="work"]');
      assert.equal(await topic.locator('.wbag .bd').innerText(), '1/1');
      for (const width of [320, 340, 520, 760]) {
        await page.setViewportSize({ width, height: 700 });
        const boxes = await topic.evaluate(el => {
          const lead = el.querySelector('.tlead').getBoundingClientRect();
          const badge = el.querySelector('.wbag').getBoundingClientRect();
          const next = el.querySelector('.tago').getBoundingClientRect();
          return { lead: lead.right, badge: badge.right, next: next.left };
        });
        assert.ok(boxes.badge <= boxes.lead + 1 && boxes.lead <= boxes.next + 1, JSON.stringify(boxes));
        assert.equal(await topic.locator('.wb-agent-strip').count(), 0);
      }
      for (const [status, count] of [['done', '1/1'], ['failed', '0/1'], ['closed', '0/1']]) {
        await page.request.get(process.argv[2] + '/status?value=' + status);
        await page.reload();
        await page.evaluate(value => document.documentElement.setAttribute('data-theme', value), theme);
        assert.equal(await topic.locator('.wbag .bd').innerText(), count);
        assert.equal(await topic.locator('.wb-agent-strip').count(), 0);
        if (status === 'failed') assert.equal(await topic.locator('.wbag .dbtn.wb-ag-warn').count(), 1);
      }
      await page.request.get(process.argv[2] + '/status?value=closed&history=1');
      await page.reload();
      await page.evaluate(value => document.documentElement.setAttribute('data-theme', value), theme);
      assert.equal(await topic.locator('.wbag .bd').innerText(), '0/4');
      await topic.locator('.wbag .dbtn').click();
      assert.equal(await topic.locator('.wbag-history').getAttribute('open'), null);
      await topic.locator('.wbag-history summary').click();
      assert.equal(await topic.locator('.wbag .wb-agent').count(), 4);
      await topic.locator('.wbag .wb-agent[href="/s/child123"]').click();
      await page.waitForURL('**/s/child123');
      assert.equal(await page.locator('#session').innerText(), 'Related agent session');
      console.log(theme + ': badge counts, split popover, narrow collision, no agent strip, navigation PASS');
      await page.close();
    }
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exit(1); });
