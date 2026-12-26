// Run by TestBoardClosedPageChipBrowser; no history or paging functions are replaced.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, rawIDs] = process.argv.slice(2);
const ids = JSON.parse(rawIDs);
const budget = process.env.CI && !/^(false|0)$/i.test(process.env.CI) ? 30000 : 10000;
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport: { width: 1440, height: 950 }, reducedMotion: 'reduce' });
    tab.setDefaultTimeout(budget);
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    // Establish a real persisted reader fold before the unloaded panel exists
    // (v2 records are explicit reader folds only).
    await tab.addInitScript(({ panel, entry }) => {
      localStorage.setItem('ws.whiteboard.panels.v2', JSON.stringify([
        { key: 'livesession/' + panel, folded: true, read: entry, seen: entry },
      ]));
    }, ids);
    await tab.goto(base + '/s/livesession');
    const active = tab.locator('iframe.sframe.on');
    await active.waitFor();
    const page = await (await active.elementHandle()).contentFrame();
    await page.waitForFunction(() => window.WsBoardAnchor?.free() && window.wbBoardJump);
    await page.locator('section.topic[data-topic="source"]').evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
    const chip = page.locator('#' + ids.chip + ' .wb-rechip');
    await chip.waitFor();
    assert.equal(await page.locator('#' + ids.panel).count(), 0, 'target is absent before the click');
    assert.equal(await page.locator('template[data-history-topic="destination"]').count(), 0, 'no deferred target shortcut');
    const from = Number(await page.locator('button.closed-more[data-closed-next]').first().getAttribute('data-closed-next'));
    assert.equal(from, 30, 'initial response contains only the first closed page');
    const closed = cursor => tab.waitForResponse(r => {
      const u = new URL(r.url());
      return u.pathname === '/s/livesession/closed' && Number(u.searchParams.get('from')) === cursor;
    });
    // Register both waits before the click: production retries can fetch the
    // second page immediately after committing the first one.
    const first = closed(from), second = closed(from + 30);
    // Observe the arrival before clicking: closed-page commit and virtual
    // remounting can replace the flashed node before response parsing ends.
    // This records DOM evidence without replacing navigation or loader code.
    await page.evaluate(entry => {
      const selector = '#' + entry + ' > .entry-panel.flash';
      window.__closedChipArrival = false;
      window.__closedChipObserver = new MutationObserver(records => {
        if (document.querySelector(selector) || records.some(r =>
          r.target.nodeType === 1 && r.target.matches?.(selector))) {
          window.__closedChipArrival = true;
        }
      });
      window.__closedChipObserver.observe(document.documentElement, { subtree: true, childList: true, attributes: true, attributeFilter: ['class'] });
    }, ids.entry);
    await chip.click();
    const responses = await Promise.all([first, second]);
    for (const response of responses) assert.equal(response.status(), 200);
    const payload = await responses[1].json();
    assert(payload.html.includes('data-topic="destination"'), 'real second closed response contains destination');
    // Reply chips pin an entry version (eN). A closed/historical version
    // need not carry the stable latest-panel id (pN); inspect the actual
    // pinned entry's panel, as the cross-topic chip acceptance test does.
    const targetSelector = '#' + ids.entry + ' > .entry-panel';
    await page.waitForFunction(() => window.__closedChipArrival).catch(async err => {
      console.error('closed-chip DOM', await page.evaluate(({ entry, panel }) => ({
        arrival: window.__closedChipArrival,
        entry: document.getElementById(entry)?.outerHTML,
        panel: document.getElementById(panel)?.outerHTML,
        destination: document.querySelector('section.topic[data-topic="destination"]')?.outerHTML,
      }), ids));
      throw err;
    });
    await page.evaluate(() => window.__closedChipObserver.disconnect());
    const panel = page.locator(targetSelector);
    await panel.waitFor({ state: 'visible' }).catch(async err => {
      console.error('arrival state', JSON.stringify(await page.evaluate(entry => {
        const e = document.getElementById(entry), rows = [];
        for (let n = e; n && rows.length < 12; n = n.parentElement) {
          const r = n.getBoundingClientRect(), s = getComputedStyle(n);
          rows.push({tag:n.tagName,id:n.id,cls:n.className,open:n.open,display:s.display,visibility:s.visibility,rect:[r.x,r.y,r.width,r.height]});
        }
        return {key:window.WsBoardAnchor.key(), entry:e?.outerHTML,rows,destination:document.querySelector('section.topic[data-topic="destination"]')?.outerHTML};
      }, ids.entry)));
      throw err;
    });
    // A visible panel can precede the jump's end: wait for paging to settle and
    // the destination to be the mounted selection, then let viewport frames run.
    await page.waitForFunction(() => {
      const more = document.querySelector('button.closed-more[data-closed-next]');
      const topic = document.querySelector('section.topic[data-topic="destination"]');
      return (!more || (!more.disabled && !more.wbClosedLoad)) &&
        window.WsBoardAnchor?.key() === 't:destination' && !!topic &&
        !['data-wb-virtual', 'data-state-filtered', 'data-wb-offwindow'].some(a => topic.hasAttribute(a));
    });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    assert.equal(await page.evaluate(() => window.WsBoardAnchor.key()), 't:destination', 'selection survives the settled viewport');
    const landed = await panel.evaluate(p => {
      const r = p.getBoundingClientRect();
      return { folded: !p.open && !p.hasAttribute('data-open'),
        topic: p.closest('section.topic')?.dataset.topic,
        inView: r.top >= 0 && r.top < innerHeight && r.height > 0,
        paged: !!p.closest('.closed-page') };
    });
    assert.deepEqual(landed, { folded: true, topic: 'destination', inView: true, paged: true });
    const saved = await page.evaluate(() => JSON.parse(localStorage.getItem('ws.whiteboard.panels.v2')));
    assert.equal(saved.find(r => r.key === 'livesession/' + ids.panel).folded, true, 'quiet landing preserves the persisted fold');
    assert.deepEqual(errors, []);
    console.log('two real closed responses fetched; target mounted, flashed and reached without unfolding');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
