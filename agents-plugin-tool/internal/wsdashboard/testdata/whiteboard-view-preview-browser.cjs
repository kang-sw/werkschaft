// Run through TestWhiteboardEffectsViewPreviewBrowser on a disposable daemon.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, output] = process.argv.slice(2);
const url = new URL(base);
assert(['localhost', '127.0.0.1', '[::1]'].includes(url.hostname) && url.port !== '29417');
async function activeSessionFrame(tab) {
  const deadline = Date.now() + 15000;
  while (Date.now() < deadline) {
    const el = tab.locator('iframe.sframe.on');
    if (await el.count()) {
      const handle = await el.elementHandle();
      const frame = handle && await handle.contentFrame();
      if (frame && await frame.locator('html').getAttribute('data-mode').catch(() => null) === 'history') {
        return frame;
      }
    }
    await new Promise(resolve => setTimeout(resolve, 40));
  }
  assert.fail('active production session frame did not reach history mode');
}
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [1280, 360]) {
      const tab = await browser.newPage({ viewport: { width, height: 900 }, reducedMotion: 'reduce', locale: 'en-US' });
      tab.setDefaultTimeout(15000);
      const errors = [], assets = [], consoleErrors = [];
      tab.on('console', m => { if (m.type() === 'error') consoleErrors.push(m.text() + ' ' + JSON.stringify(m.location())); });
      tab.on('pageerror', e => errors.push(e.message));
      tab.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
      tab.on('request', r => {
        if (/ws-view|mermaid/i.test(new URL(r.url()).pathname)) assets.push(r.url());
      });
      await tab.route('**/favicon.ico', route => route.fulfill({ status: 204 }));
      // Opening /s/<id>?frame=1 at top level intentionally redirects to the shell
      // (dashboard.js); enter through the real shell and inspect its active frame.
      await tab.goto(base + '/s/boardsession');
      const page = await activeSessionFrame(tab);
      const convo = page.locator('#convo');
      if (!(await convo.isVisible())) await page.locator('#tabbar [data-tab="convo"], #conv-sys-group [data-tab-id="main"]').first().click();
      await convo.waitFor({ state: 'visible' });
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
      assert.equal(await previews.nth(0).locator('strong').textContent(), 'Receipt & summary');
      assert.equal(await previews.nth(2).locator('.wbupdate-preview-badge').textContent(), 'Diagram');
      assert.equal(await previews.nth(2).locator('strong').textContent(), 'System architecture');
      assert(/雪+…/.test(text[3]) && /Lead words.*…/.test(text[3]), 'ring crop retains independently truncated title and lead');
      for (const preview of await previews.all()) {
        const text = await preview.textContent();
        assert(Array.from(text).length <= 720, 'visible summary stays bounded');
        assert(!/ws:view|v:article|v:lead|v:mermaid|BODY-SECRET|flowchart TD/.test(text), 'no raw XML or body leakage');
        assert.equal(await preview.locator('script,style,iframe,img,svg,canvas,pre.mermaid').count(), 0);
        assert.equal(await preview.locator('.wbupdate-preview-badge').count(), 1);
        const geometry = await preview.evaluate(el => ({
          width: el.clientWidth, scroll: el.scrollWidth, right: el.getBoundingClientRect().right,
          frameWidth: el.ownerDocument.defaultView.innerWidth,
        }));
        assert(geometry.width > 0 && geometry.scroll <= geometry.width + 1 && geometry.right <= geometry.frameWidth + 1,
          'receipt summary fits chat at ' + width + ': ' + JSON.stringify(geometry));
      }
      assert.deepEqual(assets, [], 'receipt page requests no ws-view or Mermaid runtime');
      assert.deepEqual(errors, []);
      assert.deepEqual(consoleErrors, []);
      await tab.screenshot({ path: path.join(output, 'view-preview-' + width + '.png'), fullPage: true });
      console.log('PASS view receipt summaries, safety, caps and geometry at ' + width + 'px');
      await tab.close();
    }
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
