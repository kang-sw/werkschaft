// Run through TestTopicRangeGapBrowser, against a disposable fixture session.
// Explicit loads on lazy gaps read bounded /topic range pages only, merge
// seam-cut system folds, hold the reader's row, replay replaced gaps, and end
// with exactly the eager rows.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates, theme, layout] = process.argv.slice(2);
const TOPIC = 'range', SEL = `section.topic[data-topic="${TOPIC}"]`;

// Row signature: everything the eager row and the merged range row must share.
function snapshot({ html, sel }) {
  const sig = row => ({
    row: row.getAttribute('data-row'), count: row.getAttribute('data-count'),
    from: row.getAttribute('data-from'), to: row.getAttribute('data-to'),
    inputs: [...row.querySelectorAll(':scope > .owner-input .input-excerpt')].map(n => n.textContent),
    folds: [...row.querySelectorAll(':scope > details.system-run')].map(f => ({
      key: f.getAttribute('data-key'), anchor: f.getAttribute('data-history-anchor'),
      fromAt: f.querySelector(':scope > summary .wb-range-at').getAttribute('data-from-at'),
      toAt: f.querySelector(':scope > summary .wb-range-at').getAttribute('data-to-at'), n: f.querySelectorAll(':scope > .wb-entry').length
    })),
    entries: [...row.querySelectorAll('.wb-entry[data-entry]')].map(e => e.getAttribute('data-entry'))
  });
  let live;
  if (html) {
    const tpl = document.createElement('template');
    tpl.innerHTML = html;
    live = tpl.content.querySelector('.history-live');
  } else live = document.querySelector(sel + ' .history-live');
  const out = [];
  for (const n of live.children) {
    if (n.matches('.history-gap') && html) out.push(...[...n.querySelector('template[data-history-gap]').content.children].map(sig));
    else if (n.matches('.history-gap')) out.push({
      gap: true, lazy: n.hasAttribute('data-lazy'), loading: n.hasAttribute('data-loading'),
      after: n.getAttribute('data-after'), before: n.getAttribute('data-before'), count: n.getAttribute('data-count'),
      from: n.getAttribute('data-from'), to: n.getAttribute('data-to'),
      label: n.querySelector('.gap-label').textContent, range: n.querySelector('.gap-range').textContent
    });
    else out.push(sig(n));
  }
  return out;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, locale: 'en-US', reducedMotion: 'reduce' });
    await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
    const tab = await context.newPage(), errors = [], requests = [];
    tab.on('pageerror', e => errors.push(e.message));
    let hold = null;
    function holdNext() {
      const h = {};
      h.arrived = new Promise(r => { h.arrive = r; });
      h.gate = new Promise(r => { h.open = r; });
      h.release = () => { if (hold === h) hold = null; h.open(); };
      hold = h;
      return h;
    }
    await tab.route(/\/s\/boardsession\/topic\?/, async route => {
      const url = new URL(route.request().url());
      const rec = { query: url.search.slice(1), params: [...url.searchParams.keys()].sort().join(','), body: null };
      requests.push(rec);
      const gate = hold;
      // Model a pre-stub daemon that ignores the new flag. Keep the
      // client's original query above to check opt-in on every request.
      url.searchParams.delete('stubs');
      const response = await route.fetch({ url: url.href });
      const text = await response.text();
      rec.status = response.status();
      try { rec.body = JSON.parse(text); } catch {}
      if (gate) { gate.arrive(rec); await gate.gate; }
      await route.fulfill({ response, body: text });
    });
    // Keep the served tail tall and make the first handed-off page
    // cover one window. The next click crosses the remaining page seam.
    await tab.addInitScript(sel => {
      const sheet = new CSSStyleSheet();
      sheet.replaceSync(sel + ' .history-live > .timeline-row:last-child { min-height: 1000px }' +
        sel + ' .timeline-row:has(#e140) { min-height: 1000px }');
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
    }, SEL);
    await tab.goto(base + '/s/boardsession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor({ state: 'visible' });
    const page = await (await host.elementHandle()).contentFrame();
    await page.locator(SEL + ' .history-gap[data-lazy]').first().waitFor({ state: 'attached' });
    assert.equal(await page.evaluate(() => document.documentElement.getAttribute('data-theme')), theme, 'board frame theme');
    assert.equal(await page.evaluate(() => { const g = document.querySelector('.dgrid'); return g && (g.classList.contains('board') ? 'board' : 'live'); }), layout, 'page layout');
    // board: the document scrolls; live: the free #bcol the board's center anchor owns.
    assert.equal(await page.evaluate(() => { const c = document.getElementById('bcol'); return c.hasAttribute('data-board-free') && window.WsBoardScroll.owns(c); }), layout === 'live', 'scroller owner');
    const state = () => page.evaluate(snapshot, { sel: SEL });
    const gaps = async () => (await state()).filter(n => n.gap);
    const frames = () => page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    await page.waitForFunction(sel => {
      const h = document.querySelector(sel + ' .wb-history');
      return h && h._wbHistoryBound && !h._wbHistoryFilling && !h._wbHistoryPending.length;
    }, SEL);
    await frames();
    assert.deepEqual(requests.map(r => r.query), [], 'opening the board reads no topic history');
    // Every log now folds into a 1-line run, so the fixture topic fits the
    // viewport; give the scroller room below so an insert above the reader
    // can be compensated (the anchor checks below need scroll travel). A
    // sheet, not inline style: the live update below replaces the section;
    // padding, not margin: a trailing margin adds no scroll overflow.
    await page.evaluate(sel => {
      const s = document.createElement('style');
      s.textContent = `${sel}{padding-bottom:3000px}`;
      document.head.appendChild(s);
    }, SEL);
    await frames();
    const initial = await gaps();
    assert.deepEqual(initial.map(g => [g.lazy, g.after, g.before]), [[true, '0', '141'], [true, '141', '181']], 'leading and middle lazy gaps');
    const leadCount = +initial[0].count;

    // The complete eager section (legacy name= route), read with the page's
    // cookies but outside its routes.
    const legacy = await (await context.request.get(base + '/s/boardsession/topic?name=' + TOPIC, { headers: { 'accept-language': 'en-US' } })).json();
    assert.equal((legacy.topics || []).length, 1, 'legacy section: ' + JSON.stringify(legacy).slice(0, 300));
    const eager = await page.evaluate(snapshot, { html: legacy.topics[0].html, sel: SEL });

    const gapButton = (i, dir) => page.locator(`${SEL} .history-live > .history-gap`).nth(i).locator(`[data-load="${dir}"]`);
    const settled = () => page.waitForFunction(sel => !document.querySelector(sel + ' .history-gap[data-loading]'), SEL);
    const entryIds = () => page.evaluate(sel => [...document.querySelectorAll(sel + ' .history-live .wb-entry[data-entry]')].map(e => e.getAttribute('data-entry')), SEL);
    // First row the reader sees in the board scroller, and its viewport offset.
    const anchor = () => page.evaluate(sel => {
      const live = document.querySelector(sel + ' .history-live');
      let top = 0, bottom = innerHeight;
      for (let p = live.parentElement; p; p = p.parentElement) {
        if (/auto|scroll/.test(getComputedStyle(p).overflowY) && p.scrollHeight > p.clientHeight) {
          const r = p.getBoundingClientRect(); top = Math.max(top, r.top); bottom = Math.min(bottom, r.bottom); break;
        }
      }
      const row = [...live.children].find(n => {
        const r = n.getBoundingClientRect();
        return n.matches('.timeline-row') && r.height > 0 && r.bottom > top + 1 && r.top < bottom - 1;
      });
      // The node itself: a seam merge may re-key the row it survives as.
      window.__rangeAnchor = row;
      window.__rangeRows = [...live.children].map(n => [n, n.getAttribute('data-row') || n.className, n.getBoundingClientRect().top]);
      return row && { row: row.getAttribute('data-row'), top: row.getBoundingClientRect().top, doc: document.scrollingElement.scrollTop + '/' + document.getElementById('bcol').scrollTop };
    }, SEL);
    const anchorNow = () => page.evaluate(() => {
      const n = window.__rangeAnchor;
      return { top: n && n.isConnected ? n.getBoundingClientRect().top : null, doc: document.scrollingElement.scrollTop + '/' + document.getElementById('bcol').scrollTop,
        rows: window.__rangeRows.filter(r => r[0].isConnected).slice(0, 8).map(r => r[1] + ':' + (r[0].getBoundingClientRect().top - r[2]).toFixed(1)).join(' ') };
    });

    // 1. A live update replacing the topic while a page is in flight: the
    //    detached answer is discarded, then a fresh query fills its live gap.
    let h = holdNext();
    await gapButton(0, 'up').click();
    let rec = await h.arrived;
    assert.equal(rec.query, `name=${TOPIC}&before=141&limit=50&stubs=1`, 'up asks one page before the gap');
    const oldGap = await page.evaluateHandle(sel => document.querySelector(sel + ' .history-gap'), SEL);
    await fetch(updates);
    const pending = page.locator('.wb-oq-top .oq-updates');
    await Promise.race([
      pending.waitFor({ state: 'visible' }).then(() => pending.click()),
      page.waitForFunction(g => !g.isConnected, oldGap)
    ]);
    await page.waitForFunction(g => !g.isConnected, oldGap);
    await page.waitForFunction(sel => /Edited range body marker/.test(document.querySelector(sel).innerHTML) ||
      [...document.querySelectorAll(sel + ' .doc-frame')].some(f => /Edited range body marker/.test(f.getAttribute('data-srcdoc') || f.getAttribute('srcdoc') || '')), SEL);
    h.release();
    await page.waitForFunction(sel => {
      const g = document.querySelector(sel + ' .history-gap');
      return g && g.getAttribute('data-before') === '91' && !g.hasAttribute('data-loading');
    }, SEL);
    await frames();
    let now = await gaps();
    assert.equal(requests.length, 2, 'detached explicit page re-issues one fresh request');
    assert.equal(requests[1].query, rec.query, 'equivalent live gap uses its current cursors');
    assert.deepEqual(now.map(g => [g.lazy, g.after, g.before, g.count]), [[true, '0', '91', String(leadCount - 50)], [true, initial[1].after, initial[1].before, initial[1].count]], 'fresh handoff narrows the replacement gap');
    assert.equal((await entryIds()).filter(id => +id.slice(1) < 141).length, 50, 'handoff inserts each entry once');
    const handed = now, handedFolds = await page.evaluate(html => {
      const t = document.createElement('template'); t.innerHTML = html;
      return t.content.querySelectorAll('details.system-run').length;
    }, requests[1].body.rows_html);

    // 2. A board incarnation change while in flight drops the answer too.
    h = holdNext();
    await gapButton(0, 'up').click();
    rec = await h.arrived;
    assert.equal(rec.query, `name=${TOPIC}&before=91&limit=50&stubs=1`);
    const liveIncarnation = await page.evaluate(() => document.documentElement.getAttribute('data-board-incarnation'));
    assert.equal(rec.body.incarnation, liveIncarnation, 'range answers carry the live incarnation');
    await page.evaluate(() => document.documentElement.setAttribute('data-board-incarnation', 'replaced-board'));
    h.release();
    await settled(); await frames();
    now = await gaps();
    assert.deepEqual(now.map(g => [g.lazy, g.after, g.before, g.count]), handed.map(g => [true, g.after, g.before, g.count]), 'other incarnation leaves gaps intact');
    await page.evaluate(v => document.documentElement.setAttribute('data-board-incarnation', v), liveIncarnation);

    // 3. Walk the leading gap: bounded multi-page click, anchored reader.
    const seen = new Set();
    let before = 91, count = leadCount - 50, clicks = 0, responseFolds = handedFolds;
    while ((await gaps()).some(g => g.after === '0')) {
      assert(++clicks <= 5, 'leading gap ends');
      h = holdNext();
      const start = requests.length;
      await gapButton(0, 'up').click();
      rec = await h.arrived;
      await frames();
      const a0 = await anchor();
      h.release();
      await settled(); await frames(); await frames();
      const a1 = await anchorNow();
      const pages = requests.slice(start);
      assert(pages.length >= 1 && pages.length <= 4, 'bounded pages per click');
      for (const pageRead of pages) {
        assert.equal(pageRead.query, `name=${TOPIC}&before=${before}&limit=50&stubs=1`, 'exclusive raw cursor');
        assert.equal(pageRead.params, 'before,limit,name,stubs');
        const body = pageRead.body;
        const ids = await page.evaluate(html => {
          const t = document.createElement('template'); t.innerHTML = html;
          return { entries: [...t.content.querySelectorAll('.wb-entry[data-entry]')].map(e => +e.getAttribute('data-entry').slice(1)),
            folds: t.content.querySelectorAll('details.system-run').length, sections: t.content.querySelectorAll('section').length };
        }, body.rows_html);
        assert(ids.entries.length > 0 && ids.entries.length <= 50, 'bounded slice');
        assert.equal(body.last_seq, before - 1, 'no skipped raw cursor');
        assert(ids.entries.every(n => n < before && n >= body.first_seq && !seen.has(n)), 'disjoint slices');
        assert.equal(ids.sections, 0, 'rows only');
        ids.entries.forEach(n => seen.add(n));
        responseFolds += ids.folds;
        count -= ids.entries.length;
        before = body.first_seq;
      }
      assert(a0 && a1.top !== null && Math.abs(a1.top - a0.top) <= 1, `anchor ${a0 && a0.row} moved ${a0 && a1.top - a0.top}px (scroll ${a0 && a0.doc} -> ${a1.doc}; rows ${a1.rows})`);
      const all = await entryIds();
      assert.equal(new Set(all).size, all.length, 'no duplicate entries');
      const lead = (await gaps()).find(g => g.after === '0');
      const body = pages.at(-1).body;
      if (lead) {
        assert.equal(lead.before, String(body.first_seq), 'gap cursor moves to first_seq');
        assert.equal(+lead.count, count, 'gap count drops by inserted entries');
        assert.equal(lead.label, `⋯ ${count} history entries`);
        assert.equal(lead.to, '', 'the moved edge clock is unknown');
        assert.equal(lead.range, '', 'no partial clock range is shown');
        assert.equal(lead.lazy, true);
      } else assert.equal(body.remaining, 0, 'gap ends with the topic start');
    }
    assert.equal(clicks, 1, 'one click crosses both short pages after handoff');
    assert.equal(count, 0, 'every counted entry arrived');

    // 4. Down on the middle gap: after=<data-after>, rows past it dropped.
    h = holdNext();
    await gapButton(0, 'down').click();
    rec = await h.arrived;
    await frames();
    const m0 = await anchor();
    h.release();
    await settled(); await frames(); await frames();
    assert.equal(rec.query, `name=${TOPIC}&after=141&limit=50&stubs=1`, 'down asks after the gap cursor only');
    assert.equal(rec.params, 'after,limit,name,stubs');
    const m1 = await anchorNow();
    assert(m0 && m1.top !== null && Math.abs(m1.top - m0.top) <= 1, `middle anchor ${m0 && m0.row} moved ${m0 && m1.top - m0.top}px (scroll ${m0 && m0.doc} -> ${m1.doc}; rows ${m1.rows})`);
    assert.deepEqual(await gaps(), [], 'every gap is gone');

    // 5. The walked DOM is the eager topic, folds merged across page seams.
    const final = await state();
    assert.deepEqual(final, eager, 'final rows equal the eager rows');
    const leadFolds = final.filter(r => r.entries.some(e => +e.slice(1) < 141)).reduce((n, r) => n + r.folds.length, 0);
    assert(responseFolds > leadFolds, 'seam-cut folds were merged');
    const all = await entryIds();
    assert.equal(new Set(all).size, all.length, 'no duplicate entries');
    assert.equal(all.length, 186, 'every entry once');
    assert(requests.every(r => /(?:^|&)(?:before|after)=/.test(r.query)), 'no legacy whole-topic read: ' + requests.map(r => r.query).join(' | '));
    assert.deepEqual(errors, [], 'no page errors');
    console.log(`${layout} ${theme}: ${requests.length} range reads, ${clicks} leading clicks, ${responseFolds} leading page folds -> ${leadFolds} folds, scroll doc/#bcol ${m1.doc}, eager parity`);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exit(1); });
