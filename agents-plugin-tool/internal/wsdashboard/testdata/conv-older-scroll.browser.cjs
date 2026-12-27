// Usage: node conv-older-scroll.browser.cjs <base> [near|edge|date-edge|other-day|wheeling|phone|card|hidden|topic] [floor] [wbonly 0|1]
// Scrolls a multi-page conversation upward with real wheel input. Each older
// page is held at the network, then released while the reader's top entry is
// sampled: it must stay at the same viewport offset (the prepended height is
// compensated), and one page must not chain into the next while the wheel is
// still moving. "edge" keeps wheeling until the pane sits at scrollTop 0
// before the page lands, as trackpad momentum does (261129-1735). floor is
// the scrollTop the reader stays above while wheeling on after a page lands.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, scenario = 'near', floorArg = '160', wbArg = '0'] = process.argv.slice(2);
const floor = Number(floorArg), wbOnly = wbArg === '1';

// The first two laid-out entries whose bottom is below the pane's top, with
// their offsets. Both original chronological rows must survive paging.
const probe = () => {
  const c = document.getElementById('convo'), top = c.getBoundingClientRect().top + c.clientTop;
  const all = Array.from(c.querySelectorAll('[data-entry]'));
  const seen = [];
  for (const e of all) {
    const r = e.getBoundingClientRect();
    if (r.height && r.bottom > top + 1) { seen.push({ key: e.getAttribute('data-entry'), off: Math.round(r.top - top) }); if (seen.length === 2) break; }
  }
  return { st: Math.round(c.scrollTop), sh: c.scrollHeight, n: all.length, mode: c.getAttribute('data-scroll'), seen };
};
const offOf = (key) => {
  const c = document.getElementById('convo'), top = c.getBoundingClientRect().top + c.clientTop;
  const e = c.querySelector('[data-entry="' + key + '"]'), r = e && e.getBoundingClientRect();
  return r && r.height ? Math.round(r.top - top) : null;
};
// Skip transient date and topic headers to measure body text. The oldest loaded
// row carries that line inside its box and loses it when an older page of the
// same day lands, which moves the box edge while the text stays still.
const textOffOf = (key) => {
  const c = document.getElementById('convo'), top = c.getBoundingClientRect().top + c.clientTop;
  const e = c.querySelector('[data-entry="' + key + '"]');
  if (!e) return null;
  const walker = document.createTreeWalker(e, NodeFilter.SHOW_TEXT), range = document.createRange();
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (!node.textContent.trim() || node.parentElement.closest('.conv-date-sep, .wbupdate-bar')) continue;
    range.selectNodeContents(node);
    const r = range.getClientRects()[0];
    if (r && r.height) return r.top - top;
  }
  return null;
};
const nextFrames = (scope, n = 1) => scope.evaluate(count => new Promise(resolve => {
  let left = count;
  const step = () => (--left <= 0 ? resolve() : requestAnimationFrame(step));
  requestAnimationFrame(step);
}), n);
const waitForScrollQuiescence = (scope, label) => waitUntil(label, async () => {
  const a = await scope.evaluate(probe);
  await nextFrames(scope, 2);
  const b = await scope.evaluate(probe);
  return a.st === b.st && a.n === b.n;
});

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const viewport = scenario === 'phone' ? { width: 390, height: 844 } : { width: 1440, height: 900 };
    const context = await browser.newContext({ viewport, serviceWorkers: 'block' });
    applyDefaultTimeouts(context);
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
    let held = null, fetches = 0;
    const violations = [];
    await page.route(/\/history\?/, route => {
      fetches++;
      if (held) { violations.push('a page was requested while one is in flight'); route.continue(); return; }
      held = route;
    });
    await page.goto(base + '/s/leadsess');
    await page.locator('iframe.sframe.on').waitFor();
    const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await frame.waitForSelector('#convo [data-entry]', { state: 'attached' });
    await frame.waitForFunction(() => {
      const c = document.getElementById('convo');
      return !!c && c.querySelectorAll('[data-entry]').length > 0;
    });
    await nextFrames(frame, 2);
    if (wbOnly) {
      await frame.waitForFunction(() => {
        const b = document.querySelector('#convo .centries');
        const trimmed = Number(b?.getAttribute('data-trimmed') || 0);
        const n = b ? b.querySelectorAll('[data-entry]').length : 0;
        return trimmed > 0 && n > 0 && n < 50;
      });
      assert.equal(await frame.evaluate(() => document.getElementById('session-controls-trigger')?.getAttribute('data-wbonly')), '1', 'whiteboard-only is on');
      const win = await frame.evaluate(() => { const b = document.querySelector('#convo .centries'); return { trimmed: Number(b.getAttribute('data-trimmed') || 0), n: b.querySelectorAll('[data-entry]').length }; });
      assert(win.trimmed > 0 && win.n < 50, 'framed page draws a windowed entry set: ' + JSON.stringify(win));
    }
    const box = await frame.locator('#convo').boundingBox();
    if (scenario === 'phone') assert(box && box.width > 0 && box.width <= viewport.width, 'phone pane: ' + JSON.stringify(box));
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await frame.evaluate(() => { const c = document.getElementById('convo'); c.scrollTop = c.scrollHeight; });
    await frame.waitForFunction(() => {
      const c = document.getElementById('convo');
      return Math.abs(c.scrollHeight - c.clientHeight - c.scrollTop) <= 2;
    });
    await waitForScrollQuiescence(frame, 'initial conversation scroll settled');
    const start = await frame.evaluate(probe);
    assert(start.n >= 12 && start.n <= 60, 'initial entries drawn: ' + start.n);

    let drawn = start.n;
    for (let cycle = 1; cycle <= 2; cycle++) {
      // Wheel up in trackpad-sized steps until the page request is held.
      for (let i = 0; i < 600 && !held; i++) { await page.mouse.wheel(0, -90); await nextFrames(frame, 1); }
      assert(held, `cycle ${cycle}: no older page requested`);
      const atTop = scenario !== 'near' && scenario !== 'date-edge';
      if (atTop) {
        // Momentum carries the pane onto its top edge and keeps delivering
        // wheel events there, which scroll nothing.
        for (let i = 0; i < 40 && (await frame.evaluate(probe)).st > 0; i++) { await page.mouse.wheel(0, -90); await nextFrames(frame, 1); }
        for (let i = 0; i < 5; i++) { await page.mouse.wheel(0, -90); await nextFrames(frame, 1); }
      }
      const wheeling = scenario === 'wheeling';
      if (!wheeling) await waitForScrollQuiescence(frame, `cycle ${cycle} scroll settled before page release`);
      if (scenario === 'date-edge') {
        // Land once with a clipped date and once with it entirely above the pane.
        await frame.evaluate(st => { document.getElementById('convo').scrollTop = st; }, cycle === 1 ? 45 : 60);
        await waitForScrollQuiescence(frame, `cycle ${cycle} date edge position settled`);
      }
      const before = await frame.evaluate(probe);
      assert(before.st < 160, `cycle ${cycle}: page requested away from the top: ${before.st}`);
      if (atTop) assert.equal(before.st, 0, `cycle ${cycle}: the pane is not at its top edge`);
      assert(before.seen.length === 2, `cycle ${cycle}: two entries in view: ${JSON.stringify(before)}`);
      const chronology = await frame.evaluate(() => {
        const rows = [...document.querySelector('#convo .centries').children].filter(n => n.hasAttribute('data-entry'));
        return { keys: rows.map(n => n.getAttribute('data-entry')), hidden: rows.filter(n => n.hidden || n.hasAttribute('data-wb-folded')).length };
      });
      assert.deepEqual(chronology.keys, [...new Set(chronology.keys)].sort(), 'unique chronological rows');
      if (scenario === 'hidden' && cycle === 2) {
        assert.equal(chronology.hidden, 1);
        assert.equal(chronology.keys[1], before.seen[0].key, 'hidden marker precedes the dated row');
      } else assert.equal(chronology.hidden, 0, 'prompt posture never hides ring rows');
      const reader = frame.locator('#convo [data-entry="' + before.seen[0].key + '"]');
      if (scenario === 'card' && cycle === 1) assert.equal(await reader.locator('.conv-date-body').count(), 1);
      if (scenario === 'topic' && cycle === 2) assert(await reader.locator('.wbupdate-bar').isVisible());
      // 1. Hold the reader's text even when the date line leaves its row.
      const textWas = await frame.evaluate(textOffOf, before.seen[0].key);
      const dateBottom = await frame.evaluate(key => {
        const c = document.getElementById('convo');
        const date = c.querySelector('[data-entry="' + key + '"] > .conv-date-sep');
        return date ? date.getBoundingClientRect().bottom - c.getBoundingClientRect().top - c.clientTop : null;
      }, before.seen[0].key);
      if (atTop) assert(dateBottom > 0, 'oldest date is visible before landing');
      if (scenario === 'date-edge') {
        assert.equal(before.st, cycle === 1 ? 45 : 60);
        assert(dateBottom !== null && (dateBottom > 0) === (cycle === 1), 'date bottom: ' + dateBottom);
      }
      if (wheeling) {
        // Release on a real wheel event at the edge (clamped to zero).
        await frame.evaluate(() => {
          window.edgeWheel = false;
          document.getElementById('convo').addEventListener('wheel', e => {
            window.edgeWheel = e.deltaY < 0 && e.currentTarget.scrollTop === 0;
          }, { once: true, passive: true });
        });
        await page.mouse.wheel(0, -20);
        await frame.waitForFunction(() => window.edgeWheel);
      }
      if (scenario === 'other-day') {
        // Keep the real page and cursor, but move its logical timestamps
        // back two days per load so the date on the original row stays.
        const response = await held.fetch(), json = await response.json();
        json.html = json.html.replace(/data-at="([^"]+)"/g, (_, at) =>
          'data-at="' + new Date(Date.parse(at) - cycle * 2 * 86400000).toISOString() + '"');
        await held.fulfill({ response, json });
      } else await held.continue();
      held = null;
      await frame.waitForFunction(want => document.querySelectorAll('#convo [data-entry]').length > want, drawn);
      // Continue the gesture as soon as the rows arrive, before settling.
      const wheelDelta = wheeling ? -20 : 0;
      if (wheeling) await page.mouse.wheel(0, wheelDelta);
      await waitForScrollQuiescence(frame, `cycle ${cycle} prepended page settled`);
      const settled = await frame.evaluate(probe);
      const kept = [];
      for (const s of before.seen) kept.push({ key: s.key, was: s.off, now: await frame.evaluate(offOf, s.key) });
      assert(kept.every(k => k.now !== null), "both chronological anchors survive paging");
      const watch = { key: kept[0].key, was: textWas, now: await frame.evaluate(textOffOf, kept[0].key) };
      assert(watch.was !== null && watch.now !== null, `cycle ${cycle}: the reader's row has no measurable text: ${JSON.stringify(watch)}`);
      if (scenario !== 'near') {
        const keptDate = await frame.evaluate(key => !!document.querySelector('#convo [data-entry="' + key + '"] > .conv-date-sep'), watch.key);
        assert.equal(keptDate, scenario === 'other-day', 'date separator on original row');
      }
      console.log('cycle', cycle, { st: before.st, dateBottom, was: watch.was, now: watch.now, wheelDelta });
      if (scenario === 'topic' && cycle === 2) assert.equal(await reader.getAttribute('data-wb-cont'), '1');
      const stable = scenario === 'near' && before.st > 0
        ? Math.abs(Math.round(watch.now) - Math.round(watch.was)) <= 2
        : Math.abs(watch.now - watch.was + wheelDelta) <= 1;
      assert(stable, `cycle ${cycle}: the reader's row moved in the viewport: ${JSON.stringify({ watch, kept, before, settled })}`);
      assert(settled.st > Math.max(floor, 1000), `cycle ${cycle}: scroll rocketed to the top: ${JSON.stringify(settled)}`);
      assert.equal(fetches, cycle, `cycle ${cycle}: pages chained without input: ${fetches} requests ${JSON.stringify(settled)}`);
      drawn = settled.n;
      // 2. The reader's momentum goes on across the new page: no chain of
      // pages, and the view only moves by what the wheel delivered.
      for (let i = 0; i < 30; i++) {
        await page.mouse.wheel(0, -20); await nextFrames(frame, 1);
        const s = await frame.evaluate(probe);
        assert(s.st >= floor && s.n === drawn,`cycle ${cycle}: runaway after the page: ${JSON.stringify(s)}`);
      }
      assert.equal(fetches, cycle, `cycle ${cycle}: requests ${fetches}`);
    }
    assert.deepEqual(violations, [], 'unexpected fetches');
    assert.deepEqual(errors, [], 'page errors');
    console.log('PASS scenario=' + scenario + ' fetches=' + fetches);
    await context.close();

    // The framed page's viewport-first window (12 rows) either fills a
    // 1440p pane, so opening it fetches no older page, or the pane loads
    // the older page at once (nearTop), never leaving a gap.
    const tall = await browser.newContext({ viewport: { width: 2560, height: 1440 }, serviceWorkers: 'block' });
    applyDefaultTimeouts(tall);
    const tallPage = await tall.newPage();
    applyDefaultTimeouts(tallPage);
    let loadFetches = 0;
    await tallPage.route(/\/history\?/, route => { loadFetches++; route.continue(); });
    await tallPage.goto(base + '/s/leadsess');
    await tallPage.locator('iframe.sframe.on').waitFor();
    const tallFrame = await (await tallPage.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await tallFrame.waitForSelector('#convo [data-entry]');
    await tallFrame.waitForFunction(() => {
      const c = document.getElementById('convo');
      return !!c && c.querySelectorAll('[data-entry]').length > 0;
    });
    await nextFrames(tallFrame, 2);
    await waitForScrollQuiescence(tallFrame, 'tall frame initial conversation settled');
    const fill = await tallFrame.evaluate(() => {
      const c = document.getElementById('convo'), box = c.querySelector('.centries');
      return { n: c.querySelectorAll('.centries > [data-entry]:not([hidden])').length, trimmed: box && box.getAttribute('data-trimmed'), sh: c.scrollHeight, ch: c.clientHeight };
    });
    console.log('FILL-1440 ' + JSON.stringify(Object.assign(fill, { loadFetches })));
    assert(fill.sh > fill.ch || loadFetches > 0, '12 rows neither fill the pane nor load the older page: ' + JSON.stringify(fill));
    await tall.close();
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
