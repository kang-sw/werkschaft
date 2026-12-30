'use strict';
// Static Chromium regression: no daemon, server fixture or Go executable.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {readAssetSource} = require('../../wsdashboard/testdata/asset-source.cjs');
const assets = path.join(__dirname, '../assets');
(async () => {
  const browser = await chromium.launch({headless: true,
    ...(process.env.WS_CHROMIUM_EXECUTABLE ? {executablePath: process.env.WS_CHROMIUM_EXECUTABLE} : {})});
  try {
    const page = await browser.newPage({viewport: {width: 1200, height: 800}, reducedMotion: 'no-preference'});
    const errors = [];
    page.on('pageerror', e => errors.push(String(e)));
    await page.setContent(`<style>${fs.readFileSync(path.join(assets, 'page-sticky.css'), 'utf8')}</style>
      <style>#bcol{height:700px;overflow:auto}.topic{height:500px}.card{height:80px}</style>
      <div id="bcol"><section class="topic"><div class="card policy" id="item-a">Question</div></section>
      <section class="topic"><div class="card policy" id="item-b">Question</div></section>
      <section class="topic"><div class="card policy" id="item-c">Question</div></section></div>`);
    await page.evaluate(() => { window.wsT = (key, count) => count == null ? key : key + ' ' + count; });
    await page.addScriptTag({content: fs.readFileSync(path.join(assets, fs.existsSync(path.join(assets, 'layout-phase.js')) ? 'layout-phase.js' : '../../wsdashboard/assets/dashboard-layout-phase.js'), 'utf8')});
    await page.addScriptTag({content: readAssetSource('wswhiteboard', 'pill.js')});
    await page.evaluate(() => { document.querySelector('#bcol').scrollTop = 250; });
    async function settle(unread) {
      await page.waitForFunction(count => {
        const pill = document.querySelector('.wb-oq-bot > .oq-pill:not([hidden])');
        if (!pill || pill.wbMeasure || pill.wbGrow?.playState === 'running') return false;
        const button = pill.querySelector('.oq-unread');
        return pill.querySelector('.oq-seg[data-k="open"]:not([hidden]) .n')?.textContent === '1' &&
          button.hidden === !count && (!count || button.textContent.endsWith(' ' + count)) &&
          document.querySelectorAll('.oq-pill').length === 2;
      }, unread);
    }
    await settle(0);
    async function change(unread) {
      return page.evaluate(async unread => {
        const p = document.querySelector('.wb-oq-bot > .oq-pill');
        const before = p.getBoundingClientRect().width;
        window.wbPill.unread = unread; window.wbPill.update();
        const frames = [];
        for (let i = 0; i < 3; i++) frames.push(await new Promise(resolve => requestAnimationFrame(() => resolve(p.getBoundingClientRect().width))));
        return {before, frames};
      }, unread);
    }
    for (const unread of [12345, 0]) {
      const sample = await change(unread);
      assert.ok(Math.abs(sample.frames[0] - sample.before) <= 1, JSON.stringify(sample));
      assert.ok(Math.abs(sample.frames[1] - sample.before) <= 1, JSON.stringify(sample));
      assert.ok(unread ? sample.frames[2] > sample.before : sample.frames[2] < sample.before, JSON.stringify(sample));
      await settle(unread);
      assert.equal(await page.locator('.oq-pill').count(), 2, 'measurement copies leave after the grow starts');
      assert.equal(await page.locator('.wb-oq-bot > .oq-pill').evaluate(p => p.style.width), '', 'final width stays intrinsic');
    }
    // Superseding a pending measurement and teardown must not strand copies
    // or the real capsule's held width.
    await page.evaluate(async () => {
      window.wbPill.unread = 12345; window.wbPill.update();
      await new Promise(requestAnimationFrame);
      window.wbPill.unread = 12; window.wbPill.update();
    });
    await settle(12);
    assert.equal(await page.locator('.oq-pill').count(), 2);
    const originalPills = await page.locator('.oq-pill').elementHandles();
    assert.equal(originalPills.length, 2);
    await page.evaluate(async () => {
      window.wbPill.unread = 0; window.wbPill.update();
      await new Promise(requestAnimationFrame);
      window.wbPill.off();
    });
    assert.equal(await page.locator('.oq-pill').count(), 0, 'teardown removes live pills and measurement copies');
    for (const pill of originalPills) {
      assert.deepEqual(await pill.evaluate(p => ({ connected: p.isConnected, width: p.style.width,
        overflow: p.style.overflow, measure: p.wbMeasure })),
      { connected: false, width: '', overflow: '', measure: null }, 'retired pills release their held geometry');
      await pill.dispose();
    }
    assert.deepEqual(errors, []);
    console.log('pill grow: first painted frames, grow/shrink, supersession and teardown passed');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
