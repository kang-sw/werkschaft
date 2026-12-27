const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];

async function ready(page, id) {
  await page.waitForFunction(id => {
    const on = window.WsShellState?.().on;
    return on?.rid === id && on.ready && on.shownSent && !on.swapping && !on.el.inert &&
      on.el.contentDocument.documentElement.dataset.rid === id &&
      on.el.contentDocument.querySelector('#grid:not([inert]) #ctext') &&
      typeof on.el.contentWindow.wsPrepareSessionSwap === 'function';
  }, id);
}

async function swap(page, id) {
  await page.evaluate(id => {
    const link = document.createElement('a');
    link.href = '/s/' + id;
    document.body.append(link);
    link.click();
    link.remove();
  }, id);
  await ready(page, id);
  assert.ok(await page.evaluate(() => window.WsShellState().on.el.contentDocument === window.originalDocument),
    'warm swap to ' + id + ' kept the session document');
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    const dialogs = [], errors = [];
    page.on('pageerror', error => errors.push(error.message));
    page.on('dialog', async dialog => { dialogs.push(dialog.type()); await dialog.accept(); });
    await page.goto(base + '/s/livesession');
    await ready(page, 'livesession');
    await page.evaluate(() => { window.originalDocument = window.WsShellState().on.el.contentDocument; });
    await swap(page, 'livepeer');
    const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await frame.evaluate(() => {
      // Let recovery read the row. Hold only the second request (boot save)
      // through both unload checks, releasing it when the document leaves.
      const locks = navigator.locks, request = locks.request.bind(locks);
      let calls = 0;
      locks.request = (name, ...args) => {
        if (name !== 'ws.dashboard.capture.livesession' || ++calls !== 2) return request(name, ...args);
        const action = args.pop();
        return request(name, ...args, async lock => {
          await new Promise(resolve => {
            window.addEventListener('pagehide', () => resolve(), { once: true });
            window.bootSaveHeld = true;
          });
          return action(lock);
        });
      };
    });
    await swap(page, 'livesession');
    await frame.waitForFunction(() => window.bootSaveHeld);
    await frame.locator('.cfield').click();
    assert.equal(await frame.locator('#ctext').inputValue(), '');
    const prevented = await frame.evaluate(() =>
      !window.dispatchEvent(new Event('beforeunload', { cancelable: true })));
    await page.reload();
    await ready(page, 'livesession');
    assert.deepEqual(errors, []);
    assert.deepEqual({ prevented, dialogs }, { prevented: false, dialogs: [] });
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
