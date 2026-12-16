const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('../../wsdashboard/testdata/asset-source.cjs');

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage();
    await page.setContent(`<style>
      button { position:absolute; top:40px; left:40px; width:240px; height:40px }
      .sticky { position:fixed; top:0; left:130px; width:60px; height:90px; z-index:4 }
    </style>
    <a id="start" href="#" style="position:absolute;top:150px">Start</a><section class="topic" data-topic="a"><div class="wb-history" data-history="a">
      <div class="history-live"><div class="history-gap" data-lazy data-after="0" data-before="10" data-count="9">
        <span class="gap-label"></span><span class="gap-range"></span>
        <button data-load="up">Load more logs</button><template data-history-gap></template>
      </div></div>
    </div></section><div class="sticky"></div>`);
    await page.evaluate(() => {
      window.moves = 0;
      window.historyKit = {
        keep: () => ({ apply() {}, visible: () => false }),
        pin: () => ({ apply() {} }),
        seen: () => null,
        watch: () => ({ unwatch() {} }),
        jump: () => { window.moves++; }
      };
    });
    const script = readAssetSource('wswhiteboard', 'stream.js')
      .replace('var kit = viewKit(window);', 'var kit = window.historyKit;')
      .replace('window.wbHistory = {', 'window.rangeLabelTest = rangeLabel; window.wbHistory = {')
      .replace('h._wbHistoryFilling = true;\n      if (topicVisible(h, snap)) resume(h); else fillLater(h);', '');
    await page.addScriptTag({ content: readAssetSource('wswhiteboard', 'layout-phase.js') });
    await page.addScriptTag({ content: script });
    await page.evaluate(() => window.wbHistory.init(document));
    // The center probe is occluded, while the left button edge is clickable.
    await page.mouse.click(60, 60);
    assert.equal(await page.evaluate(() => window.moves), 0, 'pointer focus must not jump');
    await page.focus('#start');
    await page.keyboard.press('Tab');
    assert.equal(await page.evaluate(() => window.moves), 1, 'keyboard focus still navigates');
    // Exercise the same label rebuild used after fold cuts and merges.
    const range = await page.evaluate(() => {
      const fold = document.createElement('details');
      fold.innerHTML = '<summary><span class="lbl"></span></summary>' +
        '<article class="wb-entry"><time class="entry-at" data-at="1000" data-stamp="2026-12-08 12:00">12:00</time></article>' +
        '<article class="wb-entry"><time class="entry-at" data-at="2000" data-stamp="2026-12-08 13:00">13:00</time></article>';
      window.wsT = (key, n, range) => n + ' events · ' + range;
      window.wbAgoText = () => '1d ago';
      window.rangeLabelTest(fold, '12:00', '13:00');
      const label = fold.querySelector('.wb-range-at');
      return [label.textContent, label.title, label.dataset.fromAt, label.dataset.toAt];
    });
    assert.deepEqual(range, ['1d ago', '2026-12-08 12:00 – 13:00', '1000', '2000']);
    const undated = await page.evaluate(() => {
      const results = [];
      for (const at of ['', '0', '-1', 'invalid', 'Infinity']) {
        const fold = document.createElement('details');
        fold.innerHTML = '<summary><span class="lbl"></span></summary>' +
          '<article class="wb-entry"><time class="entry-at" data-at="'+at+'">unknown</time></article>' +
          '<article class="wb-entry"><time class="entry-at" data-at="2000" data-stamp="2026-12-08 13:00">13:00</time></article>';
        window.rangeLabelTest(fold, '', '13:00');
        const label = fold.querySelector('.wb-range-at');
        results.push([label.hasAttribute('data-from-at'), label.hasAttribute('data-to-at'), label.title]);
      }
      return results;
    });
    for (const result of undated) assert.deepEqual(result, [false, false, '']);
    console.log('PASS Chromium focus and dynamic fold range assertions');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
