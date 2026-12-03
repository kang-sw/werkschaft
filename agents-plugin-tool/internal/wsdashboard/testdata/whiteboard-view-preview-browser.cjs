// Run through TestWhiteboardEffectsViewPreviewBrowser on a disposable daemon.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, output] = process.argv.slice(2);
const url = new URL(base);
assert(['localhost', '127.0.0.1', '[::1]'].includes(url.hostname) && url.port !== '29417');
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [1280, 360]) {
      const page = await browser.newPage({ viewport: { width, height: 900 }, reducedMotion: 'reduce', locale: 'en-US' });
      const errors = [], assets = [];
      page.on('pageerror', e => errors.push(e.message));
      page.on('request', r => {
        if (/ws-view|mermaid/i.test(new URL(r.url()).pathname)) assets.push(r.url());
      });
      await page.goto(base + '/s/boardsession?frame=1');
      const convo = page.locator('#convo');
      if (!(await convo.isVisible())) await page.locator('[data-tab="convo"]').first().click();
      const previews = page.locator('.wbupdate-panel-body');
      await previews.nth(3).waitFor({ state: 'attached' });
      assert.equal(await previews.count(), 4);
      const text = await previews.allTextContents();
      for (const i of [0, 1]) {
        for (const expected of ['Context', 'Receipt & summary', 'Readable subtitle', 'Keep the important point.']) {
          assert(text[i].includes(expected), 'semantic metadata survives raw cut: ' + expected);
        }
      }
      assert(text[1].includes('Before prose.') && text[1].includes('After prose.'));
      assert(text[2].includes('System architecture'));
      for (const preview of await previews.all()) {
        const text = await preview.textContent();
        assert(Array.from(text).length <= 720, 'visible summary stays bounded');
        assert(!/ws:view|v:article|v:lead|v:mermaid|BODY-SECRET|flowchart TD/.test(text), 'no raw XML or body leakage');
        assert.equal(await preview.locator('script,style,iframe,img,svg,canvas,pre.mermaid').count(), 0);
        assert.equal(await preview.locator('.wbupdate-preview-badge').count(), 1);
        const geometry = await preview.evaluate(el => ({
          width: el.clientWidth, scroll: el.scrollWidth, right: el.getBoundingClientRect().right,
        }));
        assert(geometry.width > 0 && geometry.scroll <= geometry.width + 1 && geometry.right <= width + 1,
          'receipt summary fits chat at ' + width + ': ' + JSON.stringify(geometry));
      }
      assert.deepEqual(assets, [], 'receipt page requests no ws-view or Mermaid runtime');
      assert.deepEqual(errors, []);
      await page.screenshot({ path: path.join(output, 'view-preview-' + width + '.png'), fullPage: true });
      console.log('PASS view receipt summaries, safety, caps and geometry at ' + width + 'px');
      await page.close();
    }
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
