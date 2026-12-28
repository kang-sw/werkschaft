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
      // These regressions exercise continuation across short eager
      // pages on an older server. The other cases serve real stubs.
      const url = new URL(route.request().url());
      if (finding === 'F5' || finding === 'FOLD') url.searchParams.delete('stubs');
      const response = await route.fetch({ url: url.href });
      rec.status = response.status();
      rec.body = await response.json();
      if (gate) { gate.fetched(rec); await gate.gate; }
      await route.fulfill({ response });
    });
    // The served logs now collapse. Keep the tail tall for explicit
    // click cases, including after an SSE replacement. FOLD below uses
    // the natural height of the live run.
    if (finding !== 'FOLD') await tab.addInitScript(sel => {
      const sheet = new CSSStyleSheet();
      sheet.replaceSync(sel + ' .history-live > .timeline-row:last-child { min-height: 1000px }');
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
    }, SEL);
    await tab.goto(base + '/s/boardsession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor({ state: 'visible' });
    const page = await (await host.elementHandle()).contentFrame();
    const ready = () => page.waitForFunction(sel => {
      const h = document.querySelector(sel + ' .wb-history');
      if (!h?._wbHistoryBound || h._wbHistoryPending.length) return false;
      // A panel with a pending frame size can defer its own automatic
      // measurement. The explicit gap is available as soon as it is idle.
      return !h._wbHistoryFilling || !!h.querySelector('.entry-panel') && !h.querySelector('[data-loading]');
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
      assert.notEqual(await gap.count() ? await gap.locator('.gap-label').textContent() : null, label, 'F1: one click crosses 220 hidden raw entries and changes the visible count');
      assert.equal(await page.locator(SEL + ' .history-live details[data-stub="1"][data-entries~="e140"]').count(), 1, 'next renderable entry inserted once');
      assert.equal(rec.query, 'name=range&before=361&limit=50&stubs=1');
      assert(requests.length <= 4, 'bounded per-click request count');
      assert.equal(rec.body.last_seq, 360, 'raw page retains the hidden suffix');
      for (let i = 1; i < requests.length; i++) {
        assert.equal(requests[i].query, 'name=range&before=' + requests[i-1].body.first_seq + '&limit=50&stubs=1');
      }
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
      await page.waitForFunction(sel => !!document.querySelector(sel + ' .history-live details[data-stub="1"][data-entries~="e140"]'), SEL);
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
      assert.equal(automatic.query, 'name=range&before=141&limit=50&stubs=1');
      assert.equal(await page.evaluate(sel => !!document.querySelector(sel + ' .wb-history')._wbRangeAuto, SEL), true, 'automatic page is held');
      await button().click();
      h.release();
      await settled();
      assert.equal(await page.locator(SEL + ' .history-gap').count(), 0);
      assert.deepEqual(requests.map(r => r.query), [141, 91, 41].map(n => 'name=range&before=' + n + '&limit=50&stubs=1'),
        'F5: the queued click uses the restored cursor and exhausts the short pages');
    } else if (finding === 'F9') {
      for (const dir of ['up', 'down']) {
        if (dir === 'down') { await page.goto(page.url()); await ready(); }
        const gap = page.locator(SEL + ' .history-gap[data-gap-dir="both"]');
        await gap.scrollIntoViewIfNeeded();
        // Compute in-frame hit testing and top-level mouse coordinates
        // separately: locator.boundingBox includes the iframe's offset.
        // Use a whole CSS pixel inside the edge so fractional scaling
        // cannot round the pointer into a button or outside the gap.
        await gap.evaluate(g => { g.style.borderBlockWidth = '3px'; });
        const hit = await gap.evaluate((g, dir) => {
          const r = g.getBoundingClientRect(), x = r.left + r.width / 2;
          const y = dir === 'up' ? r.top + 1 : r.bottom - 1;
          const target = document.elementFromPoint(x, y);
          return { gap: target.closest('.history-gap') === g, button: !!target.closest('[data-load]') };
        }, dir);
        assert.deepEqual(hit, { gap: true, button: false }, 'fixture pointer hits the gap border outside both buttons');
        const box = await gap.boundingBox(), h = holdNext();
        await tab.mouse.click(box.x + box.width / 2, dir === 'up' ? box.y + 1 : box.y + box.height - 1);
        const rec = await h.arrived;
        assert.equal(rec.query, dir === 'up' ? 'name=range&before=181&limit=50&stubs=1' : 'name=range&after=141&limit=50&stubs=1', 'F9: border follows its vertical button band');
        h.release();
        await page.waitForFunction(sel => !document.querySelector(sel + ' .history-gap[data-gap-dir="both"]'), SEL);
      }
    } else if (finding === 'FOLD') {
      const m = await page.evaluate(sel => {
        const live = document.querySelector(sel + ' .history-live');
        const fold = live.querySelector('#e141').closest('details.wb-lfold');
        return {
          shut: !fold.open, bar: fold.getBoundingClientRect().height, key: fold.dataset.key,
          members: fold.querySelectorAll('.wb-entry').length,
          height: [...live.querySelectorAll(':scope > .timeline-row')].reduce((n, r) => n + r.getBoundingClientRect().height, 0),
          lazy: !!live.querySelector('.history-gap[data-lazy]'),
          prior: live.querySelector('#e140')?.closest('.timeline-row')?.dataset.row
        };
      }, SEL);
      assert(m.shut && m.bar > 0 && m.bar < 100, 'FOLD: one visible summary ' + JSON.stringify(m));
      assert.deepEqual([m.key, m.members, m.prior], ['system:e141', 50, 'e101'], 'live batch remains separate');
      assert(requests.length > 1 && requests.length <= 4, 'short folded pages continue within the ceiling');
      let before = 141;
      for (const rec of requests) {
        assert.equal(rec.query, 'name=range&before=' + before + '&limit=50&stubs=1');
        assert(rec.body.first_seq < before);
        before = rec.body.first_seq;
      }
      assert(m.height >= 1000 || requests.length === 4 || !m.lazy && !requests.at(-1).body.remaining,
        'FOLD: the fill reached a valid stop ' + JSON.stringify(m));
    } else throw new Error('unknown finding ' + finding);
    await settled();
    assert.deepEqual(errors, [], 'no browser errors');
    console.log(`${finding}: PASS (${requests.map(r => r.query).join(' | ')})`);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
