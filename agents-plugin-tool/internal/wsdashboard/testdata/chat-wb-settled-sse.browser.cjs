const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

(async () => {
  const browser = await chromium.launch({ headless: true });
  const frames = [];
  try {
    const page = await browser.newPage({ reducedMotion: 'reduce', viewport: { width: 1600, height: 900 } });
    page.setDefaultTimeout(15000);
    // The WebSocket transport carries the same server event stream as SSE.
    page.on('pageerror', error => console.error('PAGEERROR:', error));
    page.on('websocket', socket => {
      socket.on('framereceived', event => {
        const message = JSON.parse(event.payload);
        frames.push({ url: socket.url(), event: message.event,
          data: message.event === 'wb-items' ? message.data : { name: message.data?.name, hash: message.data?.hash } });
      });
      socket.on('socketerror', error => console.error('SOCKETERROR:', error));
    });
    // The initial stream can replace entries after the document is ready.
    // Observe its final initial event and applied entries hash before inserting
    // synthetic chips that are intentionally absent from the server fixture.
    const initialStream = page.waitForEvent('websocket', {
      predicate: socket => socket.url().includes('/s/livesession/events'),
    }).then(async socket => {
      let entriesHash = '';
      socket.on('framereceived', event => {
        const message = JSON.parse(event.payload);
        if (message.event === 'region' && message.data.name === 'entries') entriesHash = message.data.hash;
      });
      await socket.waitForEvent('framereceived', {
        predicate: event => JSON.parse(event.payload).event === 'execjobs',
        timeout: 15000,
      });
      return entriesHash;
    });
    await page.goto(process.argv[2] + '/s/livesession');
    await page.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement?.dataset.rid === 'livesession');
    const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await frame.waitForFunction(() => !!window.WsWbUpdateCards);
    await frame.waitForFunction(hash => !hash || document.querySelector('#r-entries')?.dataset.h === hash,
      await initialStream);
    await frame.evaluate(() => {
      window.__settledDocument = 'same-document';
      const entries = document.querySelector('#r-entries .centries');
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
  } catch (error) {
    console.error('STREAM FRAMES:', JSON.stringify(frames));
    throw error;
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
