const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const cfg = JSON.parse(process.argv[2]);
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1800, height: 1000 }, locale: 'en-US' });
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.goto(cfg.base + '/s/ackfirst');
    await page.waitForFunction(() => !!window.WsRail);
    const first = page.locator('#r-rail .rs[data-rid="ackfirst"]');
    const second = page.locator('#r-rail .rs[data-rid="acksecond"]');
    await page.waitForFunction(() => {
      const row = document.querySelector('#r-rail .rs[data-rid="ackfirst"]');
      return row?.querySelector('.d-qbn-sub')?.textContent === '횞2';
    });
    assert.equal(await first.getAttribute('data-asks'), '1 2', 'held announced item excluded');
    assert.equal(await second.getAttribute('data-asks'), '4', 'announced-only row needs attention');
    assert.equal(await second.locator('.d-qbn-sub').textContent(), '횞1');
    const worktree = first.locator('xpath=ancestor::*[contains(concat(" ",normalize-space(@class)," ")," rwt ")][1]');
    await worktree.locator('.wthd-tog').click();
    await page.mouse.move(1700, 900);
    await page.evaluate(() => document.activeElement?.blur());
    assert.equal(await worktree.locator('.wthd-tog').getAttribute('aria-expanded'), 'false', 'worktree collapsed');
    await page.waitForFunction(() => document.querySelector('#r-rail .rwt.wtcol .wt-rollup-qbn')?.textContent === '횞3');
    const response = await fetch(cfg.control);
    assert.equal(response.status, 204);
    await page.waitForFunction(() => {
      const row = document.querySelector('#r-rail .rs[data-rid="ackfirst"]');
      return row?.getAttribute('data-asks') === '1' &&
        document.querySelector('#r-rail .rwt.wtcol .wt-rollup-qbn')?.textContent === '횞2';
    });
    assert.deepEqual(errors, []);
    console.log('PASS policy + technical + announced rollup 횞3; held acknowledgement update 횞2');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
