// Real daemon routes/assets; selected independently by TestTopicRangeGapBrowser.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates, finding] = process.argv.slice(2);
const SEL = 'section.topic[data-topic="range"]';

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, locale: 'en-US', reducedMotion: 'reduce' });
    const tab = await context.newPage(), errors = [], requests = [];
    tab.setDefaultTimeout(15000);
    tab.on('pageerror', e => errors.push(e.message));
    let hold = null;
    function holdNext() {
      const h = {};
      const fetched = new Promise(r => { h.fetched = r; });
      // The event wait bounds missing-request failures without a fixed sleep.
      h.arrived = tab.waitForRequest(/\/s\/boardsession\/topic\?/).then(() => fetched);
      h.gate = new Promise(r => { h.open = r; });
      h.release = () => { if (hold === h) hold = null; h.open(); };
      hold = h;
      return h;
    }
    await tab.route(/\/s\/boardsession\/topic\?/, async route => {
      const rec = { query: new URL(route.request().url()).search.slice(1) };
      requests.push(rec);
      const gate = hold;
      const response = await route.fetch();
      rec.status = response.status();
      rec.body = await response.json();
      if (gate) { gate.fetched(rec); await gate.gate; }
      await route.fulfill({ response });
    });
    await tab.goto(base + '/s/boardsession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor({ state: 'visible' });
    const page = await (await host.elementHandle()).contentFrame();
    const ready = () => page.waitForFunction(sel => {
      const h = document.querySelector(sel + ' .wb-history');
      return h && h._wbHistoryBound && !h._wbHistoryFilling && !h._wbHistoryPending.length;
    }, SEL);
    const settled = () => page.waitForFunction(sel => !document.querySelector(sel + ' [data-loading]'), SEL);
    const button = (dir = 'up') => page.locator(SEL + ' .history-gap').first().locator(`[data-load="${dir}"]`);
    await ready();

    if (finding === 'F1') {
      const gap = page.locator(SEL + ' .history-gap').first();
      const label = await gap.locator('.gap-label').textContent();
      assert.equal(await gap.getAttribute('data-before'), '361', 'hidden run immediately below the cursor');
      const h = holdNext();
      await button().click();
      const rec = await h.arrived;
      h.release();
      await settled();
      assert.notEqual(await gap.locator('.gap-label').textContent(), label, 'F1: one click crosses 220 hidden raw entries and changes the visible count');
      assert.equal(await page.locator(SEL + ' .history-live .wb-entry[data-entry="e140"]').count(), 1, 'next renderable entry inserted once');
      assert.equal(rec.query, 'name=range&before=361&limit=50');
      assert(requests.length <= 2, 'bounded per-click request count');
    } else if (finding === 'F2') {
      // Use eager markup from the real route to exercise local admission,
      // whose pending op can wait forever on a never-sized frame.
      const eager = await (await context.request.get(base + '/s/boardsession/topic?name=range')).json();
      const expected = await page.evaluate(({ sel, html }) => {
        const t = document.createElement('template'); t.innerHTML = html;
        const gap = document.querySelector(sel + ' .history-gap');
        const payload = gap.querySelector('template[data-history-gap]').content;
        payload.append(...t.content.querySelector('.history-gap template[data-history-gap]').content.childNodes);
        gap.removeAttribute('data-lazy');
        const row = payload.lastElementChild;
        row.insertAdjacentHTML('beforeend', '<div class="entry-panel" data-open><button type="button" class="entry-panel-head" aria-expanded="true">Never sized</button><div class="entry-body"><iframe class="doc-frame" title="unready"></iframe></div></div>');
        return row.previousElementSibling.getAttribute('data-row');
      }, { sel: SEL, html: eager.topics[0].html });
      await button().click();
      await page.waitForFunction(sel => {
        const h = document.querySelector(sel + ' .wb-history'), op = h._wbHistoryPending[0];
        return op && !op.busy && !op.done && op.row && op.row.querySelector('.doc-frame:not([style])');
      }, SEL);
      const lifecycle = await page.evaluate(({ sel, key }) => {
        const section = document.querySelector(sel), h = section.querySelector('.wb-history');
        const gap = h.querySelector('.history-gap'), op = h._wbHistoryPending[0];
        // Real dashboard virtualization serializes the body and rebuilds it.
        // Focus on the clicked button would retain the body, so move it out.
        document.activeElement.blur();
        const collapsed = window.WsBoardVirtual.collapse(section, { isTopic: true });
        const detached = !h.isConnected;
        const hydrated = window.WsBoardVirtual.hydrate(section, { immediate: true });
        const next = section.querySelector('.history-gap template[data-history-gap]');
        return { collapsed, detached, hydrated, nextRowKept: !!next?.content.querySelector('.timeline-row[data-row="' + key + '"]'), released: op.done && !h._wbHistoryPending.includes(op) };
      }, { sel: SEL, key: expected });
      assert.deepEqual(lifecycle, { collapsed: true, detached: true, hydrated: true, nextRowKept: true, released: true }, 'F2: virtual collapse releases the waiting admission');
      await button().click();
      await page.waitForFunction(({ sel, key }) => !!document.querySelector(sel + ' .history-live > .timeline-row[data-row="' + key + '"]'), { sel: SEL, key: expected });
      console.log('F2: same gap loads its next row after real collapse/hydrate with an unready frame');
    } else if (finding === 'F3') {
      const old = await page.evaluate(() => document.documentElement.getAttribute('data-board-incarnation'));
      const oldGap = await page.evaluateHandle(sel => document.querySelector(sel + ' .history-gap'), SEL);
      await fetch(updates);
      const pending = page.locator('.wb-oq-top .oq-updates');
      await Promise.race([
        pending.waitFor({ state: 'visible' }).then(() => pending.click()),
        page.waitForFunction(g => !g.isConnected, oldGap)
      ]);
      await page.waitForFunction(g => !g.isConnected, oldGap);
      const incarnation = await page.evaluate(() => document.querySelector('template[data-history-images][data-board-incarnation]').getAttribute('data-board-incarnation'));
      assert.notEqual(incarnation, old, 'fixture board actually crossed a load boundary');
      assert.equal(await page.evaluate(() => document.documentElement.getAttribute('data-board-incarnation')), incarnation, 'F3: real SSE board apply refreshes the root incarnation');
      const h = holdNext();
      await button().click();
      const rec = await h.arrived;
      assert.equal(rec.body.incarnation, incarnation);
      h.release();
      await page.waitForFunction(sel => !!document.querySelector(sel + ' .history-live .wb-entry[data-entry="e140"]'), SEL);
      // Opening the retained earlier panel version uses the actual entry=
      // route and BoardDB body renderer, after the same SSE load boundary.
      const entry = holdNext();
      await page.evaluate(sel => { window.wbPanel.setOpen(document.querySelector(sel + ' article[data-entry="e185"] div.entry-panel'), true); }, SEL);
      const body = await entry.arrived;
      assert.equal(body.query, 'name=range&entry=e185');
      assert.equal(body.body.incarnation, incarnation);
      entry.release();
      await page.waitForFunction(sel => {
        const body = document.querySelector(sel + ' article[data-entry="e185"] .entry-body');
        return body && !body.hasAttribute('data-lazy') && body.innerHTML.length > 0;
      }, SEL);
      console.log('F3: new-incarnation range rows and earlier panel entry body apply after real SSE board swap');
    } else if (finding === 'F5') {
      const h = holdNext();
      await page.evaluate(sel => {
        const section = document.querySelector(sel), gaps = section.querySelectorAll('.history-gap');
        // Make the long leading gap the newest gap for the public restore
        // path. It then starts rangeAuto (not an explicit click).
        gaps[1].remove();
        window.wbHistory.restore(section, [{ key: 'range', rows: [], loaded: ['e1'], entries: [], folds: [] }]);
      }, SEL);
      const automatic = await h.arrived;
      assert.equal(automatic.query, 'name=range&before=141&limit=50');
      assert.equal(await page.evaluate(sel => !!document.querySelector(sel + ' .wb-history')._wbRangeAuto, SEL), true, 'automatic page is held');
      await button().click();
      h.release();
      await page.waitForFunction(sel => {
        const g = document.querySelector(sel + ' .history-gap');
        return g && g.getAttribute('data-before') === '41' && !g.hasAttribute('data-loading');
      }, SEL);
      assert.deepEqual(requests.map(r => r.query), ['name=range&before=141&limit=50', 'name=range&before=91&limit=50'], 'F5: one queued click runs once against the cursor advanced by the automatic page');
    } else if (finding === 'F9') {
      for (const dir of ['up', 'down']) {
        if (dir === 'down') { await page.goto(page.url()); await ready(); }
        const gap = page.locator(SEL + ' .history-gap[data-gap-dir="both"]');
        await gap.scrollIntoViewIfNeeded();
        // Compute in-frame hit testing and top-level mouse coordinates
        // separately: locator.boundingBox includes the iframe's offset.
        const hit = await gap.evaluate((g, dir) => {
          const r = g.getBoundingClientRect(), x = r.left + r.width / 2;
          const y = dir === 'up' ? r.top + 0.25 : r.bottom - 0.25;
          const target = document.elementFromPoint(x, y);
          return { gap: target.closest('.history-gap') === g, button: !!target.closest('[data-load]') };
        }, dir);
        assert.deepEqual(hit, { gap: true, button: false }, 'fixture pointer hits the gap border outside both buttons');
        const box = await gap.boundingBox(), h = holdNext();
        await tab.mouse.click(box.x + box.width / 2, dir === 'up' ? box.y + 0.25 : box.y + box.height - 0.25);
        const rec = await h.arrived;
        assert.equal(rec.query, dir === 'up' ? 'name=range&before=181&limit=50' : 'name=range&after=141&limit=50', 'F9: border follows its vertical button band');
        h.release();
        await page.waitForFunction(sel => !document.querySelector(sel + ' .history-gap[data-gap-dir="both"]'), SEL);
      }
    } else if (finding === 'FOLD') {
      // The latest batch is one long log run, folded whole into a 1-line run
      // (no latest-three tail since the 1-line fold runs). A closed fold
      // counts at its expanded height, so the initial fill reads no range page, instead of every page until 1000 collapsed px.
      const m = await page.evaluate(sel => {
        const h = document.querySelector(sel + ' .wb-history'), f = h.querySelector('.history-live details.wb-lfold');
        if (!f) return null;
        const bar = f.getBoundingClientRect().height, shut = !f.open;
        f.open = true; const full = f.getBoundingClientRect().height; f.open = false;
        return { shut, bar, full, lazy: h.querySelectorAll('.history-gap[data-lazy]').length };
      }, SEL);
      assert(m && m.shut && m.bar < 200 && m.full >= 1000 && m.lazy >= 1, 'FOLD: one collapsed fold over a lazy gap ' + JSON.stringify(m));
      assert.deepEqual(requests.map(r => r.query), [], 'FOLD: the initial fill fetched range pages');
      // An explicit load admits the older batch as its own row, as the eager
      // render has it, and leaves the live fold whole.
      await button().click();
      await page.waitForFunction(sel => !!document.querySelector(sel + ' .history-live [id="e140"]'), SEL);
      await settled();
      const loaded = await page.evaluate(sel => {
        const live = document.querySelector(sel + ' .history-live'), f = live.querySelector('[id="e141"]').closest('details.wb-lfold');
        const row = live.querySelector('[id="e140"]').closest('.timeline-row');
        return { row: row.getAttribute('data-row'), count: row.getAttribute('data-count'), key: f.getAttribute('data-key'), n: f.querySelectorAll('.wb-entry').length, lbl: f.querySelector('.lbl').textContent };
      }, SEL);
      assert.deepEqual([loaded.row, loaded.count, loaded.key, loaded.n, loaded.lbl.split(' ')[0]], ['e101', '40', 'system:e141', 50, '50'], 'FOLD: eager rows after the load ' + JSON.stringify(loaded));
    } else throw new Error('unknown finding ' + finding);
    await settled();
    assert.deepEqual(errors, [], 'no browser errors');
    console.log(`${finding}: PASS (${requests.map(r => r.query).join(' | ')})`);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
