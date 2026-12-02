const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ reducedMotion: 'reduce', viewport: { width: 1600, height: 900 } });
    page.setDefaultTimeout(15000);
    // The WebSocket transport carries the same server event stream as SSE.
    page.on('pageerror', error => console.error('PAGEERROR:', error));
    await page.goto(process.argv[2] + '/s/livesession');
    await page.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement?.dataset.rid === 'livesession');
    const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await frame.waitForFunction(() => !!window.WsWbUpdateCards);
    await frame.evaluate(() => {
      window.__settledDocument = 'same-document';
      const entries = document.querySelector('#r-entries');
      const group = document.createElement('div');
      group.className = 'wbupdate-items';
      group.innerHTML = '<a class="wbupdate-item-id" data-wb-jump="item-007">(7)</a><a class="wbupdate-item-id" data-wb-jump="item-8">(8)</a>';
      entries.appendChild(group);
      const template = document.createElement('template');
      template.dataset.historyGap = '';
      template.innerHTML = '<div class="wbupdate-items"><a class="wbupdate-item-id" data-wb-jump="item-7">(7)</a></div>';
      entries.appendChild(template);
      window.WsWbUpdateCards.hydrate(entries);
    });
    assert.equal(await frame.locator('.wbupdate-qitem[data-wb-qitem="7"]').getAttribute('data-wb-state'), 'open');
    assert.equal(await frame.locator('.wbupdate-qitem[data-wb-qitem="8"]').getAttribute('data-wb-state'), 'settled',
      'initial server map covers closed topics with no mounted item');
    // Move all board children out of #r-board, as docking/virtualization does.
    await frame.evaluate(() => {
      const detached = document.createElement('div');
      for (const child of Array.from(document.querySelector('#r-board').children)) detached.appendChild(child);
      window.__detachedBoard = detached;
    });
    const response = await page.request.get(process.argv[3]);
    assert.equal(response.status(), 204);
    await frame.waitForFunction(() => document.querySelector('.wbupdate-qitem[data-wb-qitem="7"]')?.dataset.wbState === 'settled');
    assert.equal(await frame.evaluate(() => document.querySelector('template[data-history-gap]').content.querySelector('.wbupdate-qitem').dataset.wbState), 'settled');
    assert.equal(await frame.evaluate(() => window.__settledDocument), 'same-document');
    const colors = await frame.locator('.wbupdate-qitem[data-wb-qitem="7"] .wbupdate-cap').evaluate(el => ({
      background: getComputedStyle(el).backgroundColor,
      mark: getComputedStyle(el.querySelector('.wbupdate-cap-mark')).display,
    }));
    assert.equal(colors.background, 'rgba(0, 0, 0, 0)');
    assert.notEqual(colors.mark, 'none');
    console.log('PASS: initial hydration, capped closed item, stream delta, detached board, collapsed history, settled styling, same document');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
