const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['light', 'dark']) {
      const context = await browser.newContext({ colorScheme: theme, reducedMotion: 'reduce', viewport: { width: 1600, height: 900 } });
      context.setDefaultTimeout(12000);
      await context.addInitScript(() => {
        const Native = window.WebSocket;
        window.__badgeStreamMessages = [];
        window.WebSocket = class extends Native {
          constructor(...args) {
            super(...args);
            this.addEventListener('message', event => window.__badgeStreamMessages.push(event.data));
          }
        };
      });
      const page = await context.newPage();
      const diagnostics = [];
      const record = value => { diagnostics.push(value); if (diagnostics.length > 80) diagnostics.shift(); };
      page.on('console', msg => { if (msg.type() === 'error') record('console: ' + msg.text()); });
      page.on('pageerror', err => record('pageerror: ' + err.stack));
      page.on('requestfailed', req => record('requestfailed: ' + req.url() + ' ' + req.failure()?.errorText));
      page.on('response', res => { if (res.status() >= 400) record('HTTP ' + res.status() + ': ' + res.url()); });
      page.on('websocket', ws => {
        record('websocket: ' + ws.url());
        ws.on('framereceived', event => record('stream: ' + String(event.payload).slice(0, 500)));
        ws.on('socketerror', err => record('socketerror: ' + err));
        ws.on('close', () => record('websocket closed: ' + ws.url()));
      });
      try {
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
      assert.equal(await frame.locator('.wbag .wb-agent').count(), 1);
      assert.equal(await topic.locator('.wbag a[href="/s/boardsession"]').count(), 1);
      const documentIdentity = await frame.evaluate(() => {
        window.__badgeDocument = 'same-document';
        return document.documentElement.dataset.rid;
      });
      assert.equal(documentIdentity, 'livesession');
      // Wait for a server event: the initial HTML can arrive before subscription.
      await frame.waitForFunction(() => window.__badgeStreamMessages.length > 0);
      const idleRes = await page.request.get(process.argv[3] + '/?value=idle');
      assert.equal(idleRes.status(), 204);
      await waitForLiveSSEState('idle');
      assert.equal(await frame.locator('.wbag .bd').innerText(), '1/1');
      assert.equal(await frame.locator('.wb-agent-strip').count(), 0);
      assert.equal(await frame.locator('.wb-agent-state').innerText(), 'idle');
      assert.equal(await frame.evaluate(() => window.__badgeDocument), 'same-document');
      assert.equal(await frame.locator('.wbag .wb-agent').count(), 1);
      assert.equal(await topic.locator('.wbag a[href="/s/boardsession"]').count(), 1);
      const closedRes = await page.request.get(process.argv[3] + '/?value=closed');
      assert.equal(closedRes.status(), 204);
      await waitForLiveSSEState('closed');
      assert.equal(await frame.locator('.wbag .bd').innerText(), '0/1');
      assert.equal(await frame.locator('.wb-agent-strip').count(), 0);
      assert.equal(await frame.evaluate(() => window.__badgeDocument), 'same-document');
      assert.equal(await frame.locator('.wbag .wb-agent').count(), 1);
      assert.equal(await topic.locator('.wbag a[href="/s/boardsession"]').count(), 1);
      await page.reload();
      await page.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement?.dataset.rid === 'livesession');
      const reloadedFrame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await reloadedFrame.locator('.topic[data-topic="work"]').waitFor();
      await reloadedFrame.waitForFunction(() => document.querySelector('.topic[data-topic="work"] .tsub .rtext')?.textContent?.includes('agent state: closed'));
      assert.equal(await reloadedFrame.locator('.wbag .wb-agent').count(), 1);
      assert.equal(await reloadedFrame.locator('.wbag a[href="/s/boardsession"]').count(), 1);
      await reloadedFrame.locator('.wbag .dbtn').click();
      await reloadedFrame.locator('.wbag .wb-agent').click();
      await page.waitForURL('**/s/boardsession');
      console.log(theme + ': same-document SSE counts and navigation PASS');
      } catch (err) {
        console.error(theme + ' diagnostics: ' + JSON.stringify(diagnostics, null, 2));
        for (const liveFrame of page.frames()) {
          console.error('frame: ' + liveFrame.url(), await liveFrame.evaluate(() => ({
            ready: document.readyState, visibility: document.visibilityState,
            streams: window.__badgeStreamMessages?.slice(-4),
            scripts: Array.from(document.scripts, script => script.src || 'inline:' + script.textContent.slice(0, 100)),
          })).catch(error => String(error)));
        }
        throw err;
      } finally { await context.close(); }
    }
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exit(1); });
