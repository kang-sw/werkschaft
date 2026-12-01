const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['light', 'dark']) {
      const page = await browser.newPage({ colorScheme: theme, viewport: { width: 1100, height: 700 } });
      await page.request.get(process.argv[2] + '/status?value=running');
      await page.goto(process.argv[2]);
      const badge = page.locator('.wb-agent');
      await badge.waitFor();
      assert.equal(await badge.getAttribute('href'), '/s/child123');
      assert.equal(await badge.getAttribute('data-wb-nav'), null);
      assert.match(await badge.innerText(), /review.*running.*large.*model-1/s);
      const styles = await badge.evaluate(el => {
        const s = getComputedStyle(el), box = el.getBoundingClientRect();
        return { color: s.color, bg: s.backgroundColor, border: s.borderWidth, width: box.width, height: box.height, numeric: s.fontVariantNumeric };
      });
      assert.equal(styles.border, '0px');
      assert.equal(styles.numeric, 'tabular-nums');
      assert.ok(styles.width > 100 && styles.height > 10, JSON.stringify(styles));
      assert.notEqual(styles.color, styles.bg);
      await page.request.get(process.argv[2] + '/status?value=done');
      await page.reload();
      assert.match(await badge.innerText(), /idle/);
      await page.request.get(process.argv[2] + '/status?value=closed');
      await page.reload();
      assert.equal(await badge.count(), 1);
      assert.equal(await badge.getAttribute('data-agent-status'), 'closed');
      assert.match(await badge.innerText(), /closed/);
      await badge.click();
      await page.waitForURL('**/s/child123');
      assert.equal(await page.locator('#session').innerText(), 'Related agent session');
      console.log(theme + ': tonal badge, refreshed idle, retained closed relation, session link PASS');
      await page.close();
    }
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exit(1); });
