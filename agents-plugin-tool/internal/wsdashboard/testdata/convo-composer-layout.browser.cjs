const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

(async () => {
 const browser = await chromium.launch({ headless: true });
 try {
  const tab = await browser.newPage();
  await tab.goto(process.argv[2] + '/s/livesession');
  const frameEl = tab.locator('iframe.sframe.on');
  await frameEl.waitFor({ state: 'visible' });
  const page = await (await frameEl.elementHandle()).contentFrame();
  await page.locator('#composer .sb-ctx').waitFor();
  await page.locator('#convo .msg.fromlead .bub').first().waitFor();
  for (const width of [1280, 760, 420]) {
   await tab.setViewportSize({ width, height: 800 });
   for (const theme of ['dark', 'light']) {
    await page.evaluate(t => document.documentElement.dataset.theme = t, theme);
    for (const withBadges of [false, true]) {
     await page.evaluate(shown => {
     }, withBadges);

     await page.evaluate(shown => {
      const row = document.querySelector('#composer > .cbadges');
      for (const child of row.children) child.hidden = true;
      row.querySelectorAll('.sbwrap > *').forEach(n => n.hidden = true);
      row.querySelector('.sbwrap').hidden = false;
      document.getElementById('ibadge').hidden = !shown;
      document.getElementById('sbadge').hidden = !shown;
      document.getElementById('bgbadge').hidden = !shown;
      if (shown) {
       document.querySelector('#sbadge .slabel').textContent = '3';
       document.querySelector('#bgbadge .blabel').textContent = '2';
      }
     }, withBadges);
     const p = await page.evaluate(() => {
      const box = el => {
       const r = el.getBoundingClientRect();
       return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, height: r.height };
      };
      const shell = document.getElementById('convo-shell');
      const c = document.getElementById('composer');
      const cv = document.getElementById('convo');
      const row = c.querySelector(':scope > .cbadges');
      const conv = cv.querySelector('.conv');
      const bubble = cv.querySelector('.msg.fromlead .bub');
      return {
       shell: box(shell), composer: box(c), convo: box(cv),
       bubble: box(bubble), badges: box(row), interrupt: box(document.getElementById('ibadge')),
       meter: box(c.querySelector('.sb-ctx')),
       footer: box(c.querySelector('.cfoot')), attach: box(c.querySelector('#cattach')),
       grid: getComputedStyle(shell).gridTemplateRows.split(' ').length,
       convPad: [getComputedStyle(conv).paddingLeft, getComputedStyle(conv).paddingRight],
       composerPad: [getComputedStyle(c).paddingLeft, getComputedStyle(c).paddingRight],
       ticks: c.querySelectorAll('.sb-bar .m-tick').length,
       soft: c.querySelectorAll('.sb-bar .m-soft').length,
      };
     });
     const label = JSON.stringify({ width, theme, withBadges, p });
     assert.equal(p.grid, 2, label);
     assert.ok(Math.abs(p.convo.left - p.composer.left) <= 1, label);
     assert.ok(Math.abs(p.convo.right - p.composer.right) <= 1, label);
     assert.ok(Math.abs(p.bubble.left - (p.composer.left + parseFloat(p.composerPad[0]))) < 1, label);
     assert.ok(Math.abs(p.bubble.right - (p.composer.right - parseFloat(p.composerPad[1]))) < 1, label);
     assert.deepEqual(p.convPad, p.composerPad, label);
     assert.equal(p.convPad[0], p.convPad[1], label);
     if (withBadges) assert.ok(p.badges.top <= p.composer.top + 1 && p.badges.bottom >= p.composer.top - 1, label);
     assert.ok(p.interrupt.bottom <= p.meter.top + 9, label);
     assert.ok(p.attach.top >= p.footer.top - 1 && p.attach.bottom <= p.footer.bottom + 1, label);
     assert.equal(p.ticks, 0, label);
     assert.equal(p.soft, 1, label);
     if (!withBadges) assert.equal(p.badges.height, 0, label);
    }
   }
  }
  // The retired tooltip is gone; hovering the 32px row reveals the morphed
  // bar with its soft/hard threshold labels instead (decision 2698).
  assert.equal(await page.locator('#composer .ctx-tip').count(), 0);
  await tab.setViewportSize({ width: 1280, height: 800 });
  await page.locator('#composer .sb-top').hover();
  await page.waitForFunction(() => document.getElementById('r-ctx').classList.contains('sb-open'));
  assert.match(await page.locator('#composer .sb-th.soft').innerText(), /110K/);
  assert.match(await page.locator('#composer .sb-th.hard').innerText(), /180K/);
  await tab.mouse.move(0, 0);
  // Regression for consumers that previously searched within #composer.
  assert.ok(await page.locator('#composer > .cbadges #sbadge').count());
  console.log('conversation/composer geometry: dark/light, 1280/760/420, status row visible/empty, reveal thresholds PASS');
 } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exit(1); });
