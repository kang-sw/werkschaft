const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['light', 'dark']) {
      const context = await browser.newContext({ colorScheme: theme, reducedMotion: 'reduce', viewport: { width: 1600, height: 900 } });
      context.setDefaultTimeout(12000);
      const page = await context.newPage();
      const waitForLiveSSEState = async expected => {
        const updatePill = frame.locator('.wb-oq-top .oq-updates');
        await frame.waitForFunction(state => {
          const txt = document.querySelector('.topic[data-topic="work"] .tsub .rtext')?.textContent || '';
          if (txt.includes('agent state: ' + state)) return true;
          const pill = document.querySelector('.wb-oq-top .oq-updates');
          return !!(pill && !pill.hidden && pill.offsetParent !== null);
        }, expected);
        const already = await frame.evaluate(state => (document.querySelector('.topic[data-topic="work"] .tsub .rtext')?.textContent || '').includes('agent state: ' + state), expected);
        if (!already && await updatePill.isVisible()) {
          await updatePill.click();
        }
        await frame.waitForFunction(state => (document.querySelector('.topic[data-topic="work"] .tsub .rtext')?.textContent || '').includes('agent state: ' + state), expected);
      };
      await page.request.get(process.argv[3] + '/?value=running');
      await page.goto(process.argv[2] + '/s/livesession');
      await page.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement?.dataset.rid === 'livesession');
      const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      const topic = frame.locator('.topic[data-topic="work"]');
      await topic.waitFor();
      await frame.waitForFunction(() => document.querySelector('.topic[data-topic="work"] .tsub .rtext')?.textContent?.includes('agent state: running'));
      assert.equal(await frame.locator('.wb-agent').count(), 0);
      assert.equal(await topic.locator('a[href="/s/boardsession"]').count(), 0);
      const documentIdentity = await frame.evaluate(() => {
        window.__badgeDocument = 'same-document';
        return document.documentElement.dataset.rid;
      });
      assert.equal(documentIdentity, 'livesession');
      const idleRes = await page.request.get(process.argv[3] + '/?value=idle');
      assert.equal(idleRes.status(), 204);
      await waitForLiveSSEState('idle');
      assert.equal(await frame.evaluate(() => window.__badgeDocument), 'same-document');
      assert.equal(await frame.locator('.wb-agent').count(), 0);
      assert.equal(await topic.locator('a[href="/s/boardsession"]').count(), 0);
      const closedRes = await page.request.get(process.argv[3] + '/?value=closed');
      assert.equal(closedRes.status(), 204);
      await waitForLiveSSEState('closed');
      assert.equal(await frame.evaluate(() => window.__badgeDocument), 'same-document');
      assert.equal(await frame.locator('.wb-agent').count(), 0);
      assert.equal(await topic.locator('a[href="/s/boardsession"]').count(), 0);
      await page.reload();
      await page.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement?.dataset.rid === 'livesession');
      const reloadedFrame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await reloadedFrame.locator('.topic[data-topic="work"]').waitFor();
      await reloadedFrame.waitForFunction(() => document.querySelector('.topic[data-topic="work"] .tsub .rtext')?.textContent?.includes('agent state: closed'));
      assert.equal(await reloadedFrame.locator('.wb-agent').count(), 0);
      assert.equal(await reloadedFrame.locator('.topic[data-topic="work"] a[href="/s/boardsession"]').count(), 0);
      console.log(theme + ': live SSE same-document topic updates and reload omit agent badges PASS');
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exit(1); });
