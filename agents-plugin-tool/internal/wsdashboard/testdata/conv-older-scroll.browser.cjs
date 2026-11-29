// Usage: node conv-older-scroll.browser.cjs <base> [near|edge] [floor] [wbonly 0|1]
// Scrolls a multi-page conversation upward with real wheel input. Each older
// page is held at the network, then released while the reader's top entry is
// sampled: it must stay at the same viewport offset (the prepended height is
// compensated), and one page must not chain into the next while the wheel is
// still moving. "edge" keeps wheeling until the pane sits at scrollTop 0
// before the page lands, as trackpad momentum does (261129-1735). floor is
// the scrollTop the reader stays above while wheeling on after a page lands.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, scenario = 'near', floorArg = '160', wbArg = '0'] = process.argv.slice(2);
const floor = Number(floorArg), wbOnly = wbArg === '1';
const sleep = ms => new Promise(r => setTimeout(r, ms));

// The first two laid-out entries whose bottom is below the pane's top, with
// their offsets. The first can be a turn summary an older page supersedes
// (absorbed into a hidden marker); the reader's place is then the second.
const probe = () => {
  const c = document.getElementById('convo'), top = c.getBoundingClientRect().top + c.clientTop;
  const all = Array.from(c.querySelectorAll('[data-entry]'));
  const seen = [];
  for (const e of all) {
    const r = e.getBoundingClientRect();
    if (r.height && r.bottom > top + 1) { seen.push({ key: e.getAttribute('data-entry'), off: Math.round(r.top - top) }); if (seen.length === 2) break; }
  }
  return { st: Math.round(c.scrollTop), sh: c.scrollHeight, n: all.length, mode: c.getAttribute('data-scroll'), seen };
};
const offOf = (key) => {
  const c = document.getElementById('convo'), top = c.getBoundingClientRect().top + c.clientTop;
  const e = c.querySelector('[data-entry="' + key + '"]'), r = e && e.getBoundingClientRect();
  return r && r.height ? Math.round(r.top - top) : null;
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
    await frame.waitForSelector('#convo [data-entry]', { state: 'attached', timeout: 10000 });
    await sleep(800);
    if (wbOnly) {
      assert.equal(await frame.evaluate(() => document.getElementById('wbonly')?.getAttribute('aria-pressed')), 'true', 'whiteboard-only is on');
      // ?frame=1 draws only the newest 24 rows (viewport-first window), so
      // the long hidden run only builds up as older pages land.
      await frame.waitForFunction(() => document.querySelectorAll('#convo .centries > [data-wb-folded]').length > 0, null, { timeout: 5000 });
      const win = await frame.evaluate(() => { const b = document.querySelector('#convo .centries'); return { trimmed: Number(b.getAttribute('data-trimmed') || 0), n: b.querySelectorAll('[data-entry]').length }; });
      assert(win.trimmed > 0 && win.n < 50, 'framed page draws a windowed entry set: ' + JSON.stringify(win));
    }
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
      if (scenario === 'edge') {
        // Momentum carries the pane onto its top edge and keeps delivering
        // wheel events there, which scroll nothing.
        for (let i = 0; i < 40 && (await frame.evaluate(probe)).st > 0; i++) { await page.mouse.wheel(0, -90); await sleep(16); }
        for (let i = 0; i < 5; i++) { await page.mouse.wheel(0, -90); await sleep(16); }
      }
      await sleep(100);
      const before = await frame.evaluate(probe);
      assert(before.st < 160, `cycle ${cycle}: page requested away from the top: ${before.st}`);
      if (scenario === 'edge') assert.equal(before.st, 0, `cycle ${cycle}: the pane is not at its top edge`);
      assert(before.seen.length === 2, `cycle ${cycle}: two entries in view: ${JSON.stringify(before)}`);
      if (wbOnly) {
        // The scenario holds: the top laid-out row is a cluster header, with
        // more than 32 hidden rows before the next laid-out one. Cycle 1 sits
        // on the 24-row window (no long run yet); from cycle 2 the run spans
        // the boundary of the page that landed in cycle 1.
        const run = await frame.evaluate(() => {
          const kids = Array.from(document.querySelector('#convo .centries').children);
          const i = kids.findIndex(k => k.getBoundingClientRect().height > 0);
          let hidden = 0;
          for (let j = i + 1; j < kids.length && !kids[j].getBoundingClientRect().height; j++) hidden++;
          return { header: kids[i] && kids[i].classList.contains('wb-turn-cluster'), hidden };
        });
        assert(cycle < 2 || (run.header && run.hidden > 32), `cycle ${cycle}: no cluster header over a long hidden run: ${JSON.stringify(run)}`);
      }
      // 1. The page lands with no input: the reader's row stays put.
      await held.continue();
      held = null;
      await frame.waitForFunction(want => document.querySelectorAll('#convo [data-entry]').length > want, drawn, { timeout: 5000 });
      await sleep(400);
      const settled = await frame.evaluate(probe);
      const kept = [];
      for (const s of before.seen) kept.push({ key: s.key, was: s.off, now: await frame.evaluate(offOf, s.key) });
      const watch = kept.find(k => k.now !== null);
      assert(watch, `cycle ${cycle}: the reader's rows vanished: ${JSON.stringify([before, settled])}`);
      assert(Math.abs(watch.now - watch.was) <= 2, `cycle ${cycle}: the reader's row moved in the viewport: ${JSON.stringify({ kept, before, settled })}`);
      assert(settled.st > Math.max(floor, 1000), `cycle ${cycle}: scroll rocketed to the top: ${JSON.stringify(settled)}`);
      assert.equal(fetches, cycle, `cycle ${cycle}: pages chained without input: ${fetches} requests ${JSON.stringify(settled)}`);
      drawn = settled.n;
      // 2. The reader's momentum goes on across the new page: no chain of
      // pages, and the view only moves by what the wheel delivered.
      for (let i = 0; i < 30; i++) {
        await page.mouse.wheel(0, -20); await sleep(16);
        const s = await frame.evaluate(probe);
        assert(s.st >= floor && s.n === drawn,`cycle ${cycle}: runaway after the page: ${JSON.stringify(s)}`);
      }
      assert.equal(fetches, cycle, `cycle ${cycle}: requests ${fetches}`);
    }
    assert.deepEqual(violations, [], 'unexpected fetches');
    assert.deepEqual(errors, [], 'page errors');
    console.log('PASS scenario=' + scenario + ' fetches=' + fetches);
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
