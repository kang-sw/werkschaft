const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const cfg = JSON.parse(process.argv[2]);
(async () => {
  const browser = await chromium.launch({ headless: true });
  let page;
  const diagnostics = [];
  try {
    page = await browser.newPage({ viewport: { width: 1800, height: 1000 }, locale: 'en-US' });
    const errors = [];
    page.on('pageerror', e => { errors.push(e.message); diagnostics.push(e.message); });
    page.on('console', msg => { if (msg.type() === 'error') diagnostics.push(msg.text()); });
    await page.goto(cfg.base + '/s/ackhost');
    await page.waitForFunction(() => !!window.WsRail);
    const first = page.locator('#r-rail .rs[data-rid="ackfirst"]');
    const second = page.locator('#r-rail .rs[data-rid="acksecond"]');
    await page.waitForFunction(() => {
      const row = document.querySelector('#r-rail .rs[data-rid="ackfirst"]');
      return row?.querySelector('.d-qbn-sub')?.textContent === '\u00d72';
    });
    assert.equal(await first.getAttribute('data-asks'), '1 2', 'held announced item excluded');
    assert.equal(await second.getAttribute('data-asks'), '4', 'announced-only row needs attention');
    assert.equal(await second.locator('.d-qbn-sub').textContent(), '\u00d71');
    const worktree = first.locator('xpath=ancestor::*[contains(concat(" ",normalize-space(@class)," ")," rwt ")][1]');
    await worktree.locator('.wthd-tog').click();
    await page.mouse.move(1700, 900);
    await page.evaluate(() => document.activeElement?.blur());
    assert.equal(await worktree.locator('.wthd-tog').getAttribute('aria-expanded'), 'false', 'worktree collapsed');
    await page.waitForFunction(() => document.querySelector('#r-rail .rwt.wtcol .wt-rollup-qbn')?.textContent === '\u00d73');
    const response = await fetch(cfg.control);
    assert.equal(response.status, 204);
    await page.waitForFunction(() => {
      const row = document.querySelector('#r-rail .rs[data-rid="ackfirst"]');
      return row?.getAttribute('data-asks') === '1' &&
        document.querySelector('#r-rail .rwt.wtcol .wt-rollup-qbn')?.textContent === '\u00d72';
    });
    assert.deepEqual(errors, []);
    console.log('PASS policy + technical + announced rollup \u00d73; held acknowledgement update \u00d72');
  } catch (err) {
    if (page) {
      console.error(JSON.stringify({url:page.url(), console:diagnostics, rail:await page.evaluate(() => ({
        html:document.querySelector('#r-rail')?.innerHTML,
        rows:[...document.querySelectorAll('#r-rail .rs')].map(row => ({id:row.dataset.rid, asks:row.dataset.asks, count:row.querySelector('.d-qbn-sub')?.textContent})),
        folds:[...document.querySelectorAll('#r-rail .wthd-tog')].map(el => ({expanded:el.getAttribute('aria-expanded'), classes:el.closest('.rwt').className}))
      }))}));
    }
    throw err;
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
