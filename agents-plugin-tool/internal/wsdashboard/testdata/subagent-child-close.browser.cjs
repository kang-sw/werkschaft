const assert = require('node:assert/strict');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { closeFixture, preview } = require('./rail-close-browser-helpers.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.env.CHILD_BASE, shots = process.env.WS_SUBAGENT_SHOTS;
(async () => {
  const b = await chromium.launch({headless: true});
  try {
    for (const theme of ['dark', 'light']) {
      const ctx = await b.newContext({viewport: {width: 1560, height: 840}, deviceScaleFactor: 2});
      const tab = await ctx.newPage(), errors = [];
      applyDefaultTimeouts(tab);
      tab.on('pageerror', e => errors.push(e.message));
      await tab.goto(`${base}/s/boardsession`);
      const frame = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
      const openedRail = !await tab.locator('#gear').isVisible();
      if (openedRail) await tab.locator('#railbtn').click();
      await tab.locator('#gear').click();
      await tab.locator(`#gmenu [data-theme-set="${theme}"]`).click();
      await tab.locator(`html[data-theme="${theme}"]`).waitFor();
      await frame.locator(`html[data-theme="${theme}"]`).waitFor();
      await tab.keyboard.press('Escape');
      if (openedRail) { await tab.keyboard.press('Escape'); await tab.locator('html:not(.rail-open)').waitFor(); }
      const button = tab.locator('[data-child-close]');
      await button.waitFor({state: 'visible'});
      await tab.waitForFunction(() => !!window.WsRailClose);
      await tab.evaluate(() => document.fonts.ready);
      const geom = await tab.evaluate(() => {
        const top = document.querySelector('.dwrap > .top');
        const btn = top.querySelector('[data-child-close]');
        const lbl = btn.querySelector('.tph-close-lbl');
        const tr = top.getBoundingClientRect();
        const br = btn.getBoundingClientRect();
        const lr = lbl.getBoundingClientRect();
        const cs = getComputedStyle(btn);
        const lcs = getComputedStyle(lbl);
        return {
          hasTph: btn.classList.contains('tph') && btn.classList.contains('tph-close'),
          topH: tr.height, topB: tr.bottom,
          btnT: br.top, btnH: br.height, btnB: br.bottom,
          scrollW: btn.scrollWidth, clientW: btn.clientWidth,
          whiteSpace: cs.whiteSpace,
          lblDisplay: lcs.display, lblH: lr.height,
        };
      });
      assert.equal(geom.hasTph, true, 'child-close carries .tph and .tph-close classes');
      assert.equal(geom.topH, 36, 'topbar height stays 36px');
      assert.ok(geom.btnT >= 0, 'child-close sits inside the topbar');
      assert.equal(geom.btnH, 24, 'child-close height equals 24px topbar pill');
      assert.ok(geom.btnB <= geom.topB + 0.5, 'child-close bottom does not hang past topbar');
      assert.equal(geom.whiteSpace, 'nowrap', 'child-close stays single-line');
      assert.ok(geom.scrollW <= geom.clientW + 0.5, 'child-close does not overflow horizontally');
      assert.notEqual(geom.lblDisplay, 'none', 'child-close label shows on wide strip');
      assert.ok(geom.lblH <= 20, 'child-close label renders on one line');
      if (shots) await tab.screenshot({path: `${shots}/child-page-${theme}.png`});
      await tab.setViewportSize({width: 460, height: 840});
      await tab.locator('.dwrap > .top.tch').waitFor();
      const compact = await tab.evaluate(() => {
        const top = document.querySelector('.dwrap > .top');
        const btn = top.querySelector('[data-child-close]');
        const lbl = btn.querySelector('.tph-close-lbl');
        const tr = top.getBoundingClientRect();
        const br = btn.getBoundingClientRect();
        return { btnT: br.top, btnW: br.width, btnH: br.height, btnB: br.bottom, topB: tr.bottom, lblDisplay: getComputedStyle(lbl).display };
      });
      assert.ok(compact.btnT >= 0, 'compact child-close sits inside topbar');
      assert.equal(compact.btnW, 24, 'compact child-close collapses to 24px handle');
      assert.equal(compact.btnH, 24, 'compact child-close keeps 24px height');
      assert.ok(compact.btnB <= compact.topB + 0.5, 'compact child-close stays inside topbar');
      assert.equal(compact.lblDisplay, 'none', 'compact child-close hides label');
      await tab.setViewportSize({width: 1560, height: 840});
      await tab.locator('.dwrap > .top:not(.tch)').waitFor();
      const plan = { target: { id: 'boardsession', label: 'Idle child', state: 'idle' } };
      const calls = await closeFixture(tab, { boardsession: plan });
      // Both activations arrive before the preview response.
      await button.evaluate(b => { b.click(); b.click(); });
      const dialog = await preview(tab, plan);
      assert.deepEqual(calls, ['boardsession/close-preview']);
      if (process.env.WS_RAIL_CAPTURE_DIR) {
        await tab.screenshot({ path: process.env.WS_RAIL_CAPTURE_DIR + '/idle-child-' + theme + '.png' });
      }
      await tab.keyboard.press('Escape');
      await dialog.waitFor({ state: 'detached' });
      assert.ok(await button.evaluate(el => el === document.activeElement));
      assert.deepEqual(calls, ['boardsession/close-preview']);
      await button.click();
      await preview(tab, plan);
      await dialog.locator('.pbtn.danger').click();
      await tab.locator('[data-child-close]:disabled').waitFor();
      await button.evaluate(el => el.dispatchEvent(new MouseEvent('click', { bubbles: true })));
      assert.deepEqual(calls, ['boardsession/close-preview', 'boardsession/close-preview',
        'boardsession/close', 'boardsession/close-outcome']);
      assert.deepEqual(errors, []);
      await ctx.close();
    }
    console.log('child close browser acceptance ok');
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
