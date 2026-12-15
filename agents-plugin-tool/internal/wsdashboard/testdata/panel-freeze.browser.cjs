// Run by TestPanelFreezeBrowser against the dashboard and its session frame.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport: { width: 2560, height: 820 }, reducedMotion: 'reduce' });
    applyDefaultTimeouts(tab);
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    await tab.addInitScript(() => {
      if (window !== window.top) return;
      localStorage.setItem('ws.dashboard.cards.livesession', JSON.stringify({
        cards: [], topics: [{ n: 'Reading', p: 1, a: 0, b: 0 }],
        gallery: { v: 1, active: 'p1', pages: [{ id: 'p1', root: { topic: 'Reading' } }], rev: 1 }
      }));
    });
    await tab.goto(base + '/s/livesession');
    const active = tab.locator('iframe.sframe.on');
    await active.waitFor({ state: 'visible' });
    const page = await (await active.elementHandle()).contentFrame();
    assert(page, 'active session frame exists');
    const item = page.locator('#bgal .gal-page[data-page="p1"][data-active] .gal-pbody #e20');
    await item.waitFor({ state: 'visible' });
    const probe = await item.evaluateHandle(row => {
      const body = row.closest('.gal-pbody');
      const pane = body.closest('.gal-pane');
      const galleryPage = pane.closest('.gal-page');
      const state = { body, pane, galleryPage, row, skipped: false };
      body.addEventListener('contentvisibilityautostatechange', event => {
        if (event.target === body) state.skipped = event.skipped;
      });
      body.scrollTop += row.getBoundingClientRect().top - body.getBoundingClientRect().top - body.clientHeight / 3;
      return state;
    });
    const reading = () => probe.evaluate(({ body, row }) => {
      const rect = row.getBoundingClientRect();
      const offset = rect.top - body.getBoundingClientRect().top;
      return {
        scrollTop: body.scrollTop, offset,
        midScroll: body.scrollTop > 0 && body.scrollTop + body.clientHeight < body.scrollHeight,
        visible: row.checkVisibility({ contentVisibilityAuto: true }) &&
          offset >= 0 && offset + rect.height <= body.clientHeight
      };
    });
    const before = await reading();
    assert(before.midScroll && before.visible, 'reference entry is in view mid-scroll: ' + JSON.stringify(before));

    // Move several pages away to clear Chromium's rendering margin. Avoid
    // geometry reads inside the skipped subtree until the user returns.
    await page.locator('#bgal .gal-dot[data-sys="ticketmap"]').click();
    const skip = await page.waitForFunction(({ body, pane, galleryPage, skipped }) =>
      !galleryPage.hasAttribute('data-active') && pane.hasAttribute('data-wb-frozen') &&
      getComputedStyle(body).contentVisibility === 'auto' && skipped, probe);

    await page.locator('#bgal .gal-dot[data-page-id="p1"]').click();
    await page.waitForFunction(({ body, pane, galleryPage, row }) =>
      galleryPage.hasAttribute('data-active') && !pane.hasAttribute('data-wb-frozen') &&
      getComputedStyle(body).contentVisibility === 'visible' &&
      row.checkVisibility({ contentVisibilityAuto: true }), probe);
    // Thaw can queue a follow-up read/write pass to restore a lost offset.
    await page.evaluate(() => new Promise(resolve => wsWritePhase(() => wsReadPhase(resolve))));
    const after = await reading();
    console.log(JSON.stringify({ before, skipped: await skip.jsonValue(), after }));
    assert.deepEqual(after, before, 'scrollTop and the visible entry position survive skip and thaw');
    assert.deepEqual(errors, [], 'no browser script errors');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
