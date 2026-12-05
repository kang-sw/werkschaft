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
      document.getElementById('layout-agent-turn')?.remove();
      if (shown) {
       const turn = document.createElement('details');
       turn.id = 'layout-agent-turn'; turn.className = 'd-turn';
       turn.setAttribute('data-conv-turn', '1');
       turn.innerHTML = '<summary class="d-turn-sum"><span class="d-turn-head">Layout worker</span></summary><div data-conv-turn-drawer><span data-agent-action="spawn" data-agent-id="layout-worker" data-agent-harness="codex" data-agent-role="Layout worker"></span><span data-agent-action="send" data-agent-id="layout-worker"></span></div>';
       document.querySelector('#convo .centries').appendChild(turn);
      }
     }, withBadges);
     if (withBadges) await page.waitForFunction(() => !!document.querySelector('#layout-agent-turn > summary').edgeBadge);

     await page.evaluate(shown => {
      const row = document.querySelector('#convo-shell > .cbadges');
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
      const row = shell.querySelector(':scope > .cbadges');
      const conv = cv.querySelector('.conv');
      const bubble = cv.querySelector('.msg.fromlead .bub');
      return {
       shell: box(shell), composer: box(c), convo: box(cv),
       bubble: box(bubble), badges: box(row), interrupt: box(document.getElementById('ibadge')),
       meter: box(c.querySelector('.sb-ctx')),
       grid: getComputedStyle(shell).gridTemplateRows.split(' ').length,
       convPad: [getComputedStyle(conv).paddingLeft, getComputedStyle(conv).paddingRight],
       composerPad: [getComputedStyle(c).paddingLeft, getComputedStyle(c).paddingRight],
       ticks: c.querySelectorAll('.sb-bar .m-tick').length,
       soft: c.querySelectorAll('.sb-bar .m-soft').length,
      };
     });
     const label = JSON.stringify({ width, theme, withBadges, p });
     assert.equal(p.grid, 3, label);
     assert.ok(Math.abs((p.composer.left - p.shell.left) - (p.shell.right - p.composer.right)) < 1, label);
     assert.ok(Math.abs(p.bubble.left - p.composer.left) < 1, label);
     assert.ok(Math.abs(p.bubble.right - p.composer.right) < 1, label);
     assert.deepEqual(p.convPad, p.composerPad, label);
     assert.equal(p.convPad[0], p.convPad[1], label);
     assert.ok(p.badges.bottom <= p.composer.top, label);
     assert.ok(p.interrupt.bottom <= p.meter.top, label);
     assert.equal(p.ticks, 0, label);
     assert.equal(p.soft, 1, label);
     if (withBadges) {
      await page.locator('#layout-agent-turn > summary').scrollIntoViewIfNeeded();
      await page.evaluate(() => { WsEdgeBadges.sync(); document.querySelector('#layout-agent-turn > summary').edgeBadge.dataset.layoutBadge = '1'; });
      const badge = page.locator('.d-edge-overlay [data-layout-badge]');
      const b = await badge.boundingBox();
      const cv = await page.locator('#convo').boundingBox();
      assert.ok(b.x >= cv.x && b.x + b.width <= cv.x + cv.width, label);
     }
     if (!withBadges) assert.equal(p.badges.height, 0, label);
    }
   }
  }
  // Both exact milestone values remain reachable through the context tooltip.
  await page.locator('#composer .sb-ctx').focus();
  await page.locator('#composer .ctx-tip').waitFor({ state: 'visible' });
  const tooltip = await page.locator('#composer .ctx-tip').innerText();
  assert.match(tooltip, /133,333/);
  assert.match(tooltip, /156,667/);
  // Regression for consumers that previously searched within #composer.
  assert.ok(await page.locator('#convo-shell > .cbadges #sbadge').count());
  console.log('conversation/composer geometry: dark/light, 1280/760/420, status row visible/empty, milestone tooltip PASS');
 } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exit(1); });
