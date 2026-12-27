// Run by TestBoardCrossTopicChipBrowser on a disposable daemon.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, idJSON] = process.argv.slice(2);
const ids = JSON.parse(idJSON);
const budget = process.env.CI && !/^(false|0)$/i.test(process.env.CI) ? 30000 : 10000;

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport: { width: 1440, height: 950 }, reducedMotion: 'reduce' });
    tab.setDefaultTimeout(budget);
    const errors = [];
    tab.on('pageerror', e => { errors.push(e.message); console.error('pageerror:', e.message); });
    await tab.goto(base + '/s/livesession');
    const active = tab.locator('iframe.sframe.on');
    await active.waitFor();
    const page = await (await active.elementHandle()).contentFrame();
    await page.waitForFunction(() => window.WsBoardAnchor?.free() && window.wbBoardJump);
    await page.locator('section.topic[data-topic="pair"]').evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
    await page.locator('#' + ids.sameChip + ' .wb-rechip').waitFor();

    async function prepClosed(entryID) {
      await page.evaluate(id => {
        const d = document.querySelector('[id="' + id + '"] > .entry-panel');
        if (d) { window.wbPanel.setOpen(d, false); d.classList.remove('flash'); }
      }, entryID);
    }
    async function checkLanded(entryID, wantTopic) {
      await page.waitForFunction(id => !!document.querySelector('[id="' + id + '"] > .entry-panel.flash'), entryID);
      const got = await page.evaluate(id => {
        const a = document.getElementById(id), d = a && a.querySelector(':scope > .entry-panel');
        const sec = a && a.closest('section.topic');
        const r = d && d.getBoundingClientRect();
        return d && {
          open: d.hasAttribute('data-open'),
          flash: d.classList.contains('flash'),
          topic: sec?.getAttribute('data-topic') || '',
          filtered: !!sec?.hasAttribute('data-state-filtered'),
          inView: r.top >= 0 && r.top < innerHeight && r.height > 0,
        };
      }, entryID);
      assert.deepEqual(got, { open: false, flash: true, topic: wantTopic, filtered: false, inView: true }, wantTopic + ' chip landing: ' + JSON.stringify(got));
    }

    // 1. Same-topic chip stays quiet and lands in "pair".
    await prepClosed(ids.localEntry);
    await page.locator('#' + ids.sameChip + ' .wb-rechip').click();
    await checkLanded(ids.localEntry, 'pair');
    console.log('same-topic board chip ok');

    // 2. Cross-topic chip lands quietly on open topic "other".
    await page.locator('section.topic[data-topic="pair"]').evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
    await prepClosed(ids.otherEntry);
    await page.locator('#' + ids.crossOpenChip + ' .wb-rechip').click();
    await checkLanded(ids.otherEntry, 'other');
    console.log('cross-topic open board chip ok');

    // 3. Cross-topic chip to closed topic "closedref" (filtered out by state filter).
    await page.locator('section.topic[data-topic="pair"]').evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
    await prepClosed(ids.closedEntry);
    const activeFilter = page.locator('.board-state-inline [data-filter="active"]');
    if (await activeFilter.count()) {
      await activeFilter.click();
      await page.waitForFunction(() => !!document.querySelector('section.topic[data-topic="closedref"]')?.hasAttribute('data-state-filtered'));
    }
    await page.locator('#' + ids.crossClosedChip + ' .wb-rechip').click();
    await checkLanded(ids.closedEntry, 'closedref');
    console.log('cross-topic closed/filtered board chip ok');

    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
