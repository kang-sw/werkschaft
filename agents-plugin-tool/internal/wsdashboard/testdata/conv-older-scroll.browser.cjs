// Usage: node conv-older-scroll.browser.cjs <base>
// Scrolls a 400-entry conversation upward with real wheel input. Each older
// page is held at the network, then released while the reader's top entry is
// sampled: it must stay at the same viewport offset (the prepended height is
// compensated), and one page must not chain into the next while the wheel is
// still moving.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const sleep = ms => new Promise(r => setTimeout(r, ms));

// The first entry whose bottom is below the pane's top, with its offset.
const probe = () => {
  const c = document.getElementById('convo'), top = c.getBoundingClientRect().top + c.clientTop;
  const all = Array.from(c.querySelectorAll('[data-entry]'));
  let first = null;
  for (const e of all) { const r = e.getBoundingClientRect(); if (r.height && r.bottom > top + 1) { first = e; break; } }
  return {
    st: Math.round(c.scrollTop), sh: c.scrollHeight, n: all.length, mode: c.getAttribute('data-scroll'),
    key: first && first.getAttribute('data-entry'), off: first ? Math.round(first.getBoundingClientRect().top - top) : null
  };
};

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: 'block' });
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
    let held = null, fetches = 0;
    const violations = [];
    await page.route(/\/history\?/, route => {
      fetches++;
      if (held) { violations.push('a page was requested while one is in flight'); route.continue(); return; }
      held = route;
    });
    await page.goto(base + '/s/leadsess');
    await page.locator('iframe.sframe.on').waitFor({ timeout: 10000 });
    const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await frame.waitForSelector('#convo [data-entry]', { timeout: 10000 });
    await sleep(800);
    const box = await frame.locator('#convo').boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await frame.evaluate(() => { const c = document.getElementById('convo'); c.scrollTop = c.scrollHeight; });
    await sleep(500);
    const start = await frame.evaluate(probe);
    assert(start.n >= 20 && start.n <= 60, 'initial entries drawn: ' + start.n);

    let drawn = start.n;
    for (let cycle = 1; cycle <= 2; cycle++) {
      // Wheel up in trackpad-sized steps until the page request is held.
      for (let i = 0; i < 600 && !held; i++) { await page.mouse.wheel(0, -90); await sleep(16); }
      assert(held, `cycle ${cycle}: no older page requested`);
      await sleep(100);
      const before = await frame.evaluate(probe);
      assert(before.st < 160, `cycle ${cycle}: page requested away from the top: ${before.st}`);
      // 1. The page lands with no input: the entry at the top stays put.
      await held.continue();
      held = null;
      await frame.waitForFunction(want => document.querySelectorAll('#convo [data-entry]').length >= want, drawn + 50, { timeout: 5000 });
      const settled = await frame.evaluate(probe);
      assert.equal(settled.n, drawn + 50, `cycle ${cycle}: one page of 50 entries: ${JSON.stringify(settled)}`);
      assert.equal(settled.key, before.key, `cycle ${cycle}: the top entry changed: ${JSON.stringify([before, settled])}`);
      assert(Math.abs(settled.off - before.off) <= 2, `cycle ${cycle}: the top entry moved in the viewport: ${JSON.stringify([before, settled])}`);
      assert(settled.st > 1000, `cycle ${cycle}: scroll rocketed to the top: ${JSON.stringify(settled)}`);
      drawn += 50;
      // 2. The reader's momentum goes on across the new page: no chain of
      // pages, and the view only moves by what the wheel delivered.
      for (let i = 0; i < 30; i++) {
        await page.mouse.wheel(0, -20); await sleep(16);
        const s = await frame.evaluate(probe);
        assert(s.st > 1000 && s.n === drawn, `cycle ${cycle}: runaway after the page: ${JSON.stringify(s)}`);
      }
      assert.equal(fetches, cycle, `cycle ${cycle}: requests ${fetches}`);
    }
    assert.deepEqual(violations, [], 'unexpected fetches');
    assert.deepEqual(errors, [], 'page errors');
    console.log('PASS fetches=' + fetches);
    await context.close();

    // The framed page's viewport-first window (24 rows) still fills a
    // 1440p pane, so opening it fetches no older page; a pane it does not
    // fill loads the older page at once (nearTop), never leaving a gap.
    const tall = await browser.newContext({ viewport: { width: 2560, height: 1440 }, serviceWorkers: 'block' });
    const tallPage = await tall.newPage();
    let loadFetches = 0;
    await tallPage.route(/\/history\?/, route => { loadFetches++; route.continue(); });
    await tallPage.goto(base + '/s/leadsess');
    await tallPage.locator('iframe.sframe.on').waitFor({ timeout: 10000 });
    const tallFrame = await (await tallPage.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await tallFrame.waitForSelector('#convo [data-entry]', { timeout: 10000 });
    await sleep(800);
    const fill = await tallFrame.evaluate(() => {
      const c = document.getElementById('convo'), box = c.querySelector('.centries');
      return { n: c.querySelectorAll('.centries > [data-entry]:not([hidden])').length, trimmed: box && box.getAttribute('data-trimmed'), sh: c.scrollHeight, ch: c.clientHeight };
    });
    console.log('FILL-1440 ' + JSON.stringify(Object.assign(fill, { loadFetches })));
    assert(fill.sh > fill.ch || loadFetches > 0, '24 rows neither fill the pane nor load the older page: ' + JSON.stringify(fill));
    await tall.close();
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
