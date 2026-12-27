// Run by TestBoardPairedPanelBrowser against real board region events.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, updates, idJSON] = process.argv.slice(2);
const ids = JSON.parse(idJSON);
const budget = process.env.CI && !/^(false|0)$/i.test(process.env.CI) ? 30000 : 10000;
const card = '#' + ids.paired, plain = '#' + ids.plain;

async function assertDashboardPairedLongNote(page, card) {
  const longNote = 'Long dashboard paired panel note '.repeat(10).trim();
  const emptyRect = await page.evaluate(sel => {
    const p = document.querySelector(sel);
    const head = p.querySelector(':scope > .entry-panel-head');
    const slot = p.querySelector(':scope > [data-panel-note-slot]');
    const band = p.querySelector(':scope > .wb-pair-reply');
    const body = p.querySelector(':scope > .entry-body');
    return {
      slotDisplay: getComputedStyle(slot).display,
      slotHeight: slot.getBoundingClientRect().height,
      recapWidth: head.querySelector('.entry-recap').getBoundingClientRect().width,
      bandTop: band.getBoundingClientRect().top,
      bodyTop: body.getBoundingClientRect().top,
    };
  }, card);
  assert.equal(emptyRect.slotDisplay, 'none');
  assert.equal(emptyRect.slotHeight, 0);

  await page.evaluate(([sel, text]) => {
    const p = document.querySelector(sel);
    const slot = p.querySelector(':scope > [data-panel-note-slot]');
    window.BoardPopupComposer.shared().close('dash-paired-note-fixture');
    window.WsBoardNotes.set(slot.getAttribute('data-bpc-key'), { text });
    window.WsBoardNotes.syncPills(document);
  }, [card, longNote]);
  await waitUntil('dashboard paired note pill visible', () => page.evaluate(sel => {
    const pill = document.querySelector(sel + ' > [data-panel-note-slot] .bpc-pending-pill');
    return !!pill && pill.getBoundingClientRect().height > 0;
  }, card));

  const maxGeo = await page.evaluate(sel => {
    const p = document.querySelector(sel);
    const head = p.querySelector(':scope > .entry-panel-head');
    const tools = p.querySelector(':scope > .entry-panel-tools');
    const slot = p.querySelector(':scope > [data-panel-note-slot]');
    const band = p.querySelector(':scope > .wb-pair-reply');
    const body = p.querySelector(':scope > .entry-body');
    const pr = p.getBoundingClientRect();
    const h = head.getBoundingClientRect(), t = tools.getBoundingClientRect();
    const s = slot.getBoundingClientRect(), b = band.getBoundingClientRect(), bd = body.getBoundingClientRect();
    return {
      overflow: p.scrollWidth - p.clientWidth,
      recapWidth: head.querySelector('.entry-recap').getBoundingClientRect().width,
      sameRow1: Math.abs(h.top - t.top) <= 1,
      slotBelowRow1: s.top >= Math.max(h.bottom, t.bottom) - 1,
      bandBelowSlot: b.top >= s.bottom - 1,
      bodyBelowBand: bd.top >= b.bottom - 1,
      slotWithinCard: s.left >= pr.left && s.right <= pr.right + 1,
      bandHeight: b.height,
      bodyHeight: bd.height,
    };
  }, card);
  assert(maxGeo.overflow <= 1, `maximized paired note overflow: ${JSON.stringify(maxGeo)}`);
  assert(Math.abs(maxGeo.recapWidth - emptyRect.recapWidth) <= 1, `maximized title width preserved (${maxGeo.recapWidth} vs ${emptyRect.recapWidth})`);
  assert(maxGeo.sameRow1 && maxGeo.slotBelowRow1 && maxGeo.bandBelowSlot && maxGeo.bodyBelowBand && maxGeo.slotWithinCard, `maximized paired note geometry: ${JSON.stringify(maxGeo)}`);
  assert(maxGeo.bandHeight > 0 && maxGeo.bodyHeight > 0, `maximized band/body visible: ${JSON.stringify(maxGeo)}`);

  await page.evaluate(sel => {
    const p = document.querySelector(sel);
    const slot = p.querySelector(':scope > [data-panel-note-slot]');
    window.WsBoardNotes.set(slot.getAttribute('data-bpc-key'), { text: '' });
    window.WsBoardNotes.syncPills(document);
  }, card);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport: { width: 1440, height: 950 }, reducedMotion: 'reduce' });
    tab.setDefaultTimeout(budget);
    const errors = [];
    tab.on('pageerror', e => { errors.push(e.message); console.error('pageerror:', e.message); });
    async function open() {
      await tab.goto(base + '/s/livesession');
      const active = tab.locator('iframe.sframe.on');
      await active.waitFor();
      const page = await (await active.elementHandle()).contentFrame();
      await page.waitForFunction(() => window.WsBoardAnchor?.free() && window.wbPanel);
      await page.locator('section.topic[data-topic="pair"]').evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
      await page.locator(card).waitFor();
      // Show the topic from its head, so the card sits below the rail line:
      // a stuck head row hides the zoom group.
      await page.locator('section.topic[data-topic="pair"]').evaluate(el => el.scrollIntoView({ block: 'start' }));
      return page;
    }
    async function update(action) {
      const response = await tab.request.post(updates + '/?action=' + action);
      assert.equal(response.status(), 204);
    }
    // state reads the card's disclosure and the visibility of its parts.
    function state(page) {
      return page.evaluate(sel => {
        const p = document.querySelector(sel), head = p.querySelector(':scope > .entry-panel-head');
        const tools = p.querySelector(':scope > .entry-panel-tools'), band = p.querySelector(':scope > .wb-pair-reply');
        const body = p.querySelector(':scope > .entry-body');
        const shown = n => !!n && n.getClientRects().length > 0 && getComputedStyle(n).visibility !== 'hidden';
        return {
          tag: p.tagName, open: p.hasAttribute('data-open'), max: p.hasAttribute('data-max'),
          aria: head.getAttribute('aria-expanded'), body: shown(body), band: shown(band) && band.getBoundingClientRect().height > 0,
          dmax: shown(tools.querySelector(':scope > .d-max')), dmin: shown(tools.querySelector(':scope > .d-min')),
          zoom: shown(tools.querySelector(':scope > .d-zoom-grp')), position: getComputedStyle(p).position,
          frame: !!body.querySelector('iframe.doc-frame'),
        };
      }, card);
    }
    // admit waits for a live update to reach the shown topic. The update pill
    // holds a change to an exposed topic; apply it as the reader would.
    async function admit(page, marker) {
      const admitted = m => !!document.querySelector('section.topic[data-topic="pair"]')?.textContent.includes(m);
      await page.waitForFunction(m => window.wbPill?.pending > 0 || !!document.querySelector('section.topic[data-topic="pair"]')?.textContent.includes(m), marker);
      if (!(await page.evaluate(admitted, marker))) assert.equal(await page.evaluate(() => window.wbPill.apply()), true, 'the pill applies the held update');
      await page.waitForFunction(admitted, marker);
    }
    async function plainOpen(page) { return page.locator(plain).evaluate(d => d.hasAttribute('data-open')); }

    let page = await open();
    assert.equal(await page.locator(plain).evaluate(d => d.tagName + '|' + !!d.querySelector(':scope > .entry-panel-tools > .d-max')), 'DIV|true', 'the unpaired panel is the same div panel with its tools');
    await page.waitForFunction(sel => document.querySelector(sel)?.querySelector(':scope > .entry-panel-tools > .d-zoom-grp')?.getClientRects().length > 0, card).catch(async err => {
      console.error('zoom state', await page.evaluate(sel => {
        const p = document.querySelector(sel), g = p && p.querySelector('.d-zoom-grp');
        return { attrs: p && Array.from(p.attributes, a => a.name + '=' + a.value).join(' '), tools: p && p.querySelector(':scope > .entry-panel-tools')?.outerHTML.slice(0, 600),
          body: p && p.querySelector(':scope > .entry-body')?.outerHTML.slice(0, 400), grp: g && getComputedStyle(g).display, parent: p && p.parentElement.className };
      }, card));
      throw err;
    });
    let s = await state(page);
    assert.deepEqual([s.tag, s.open, s.aria, s.body, s.band, s.dmax, s.dmin, s.zoom], ['DIV', true, 'true', true, true, true, false, true], 'an open paired card shows its body, band, d-max and zoom group, not d-min: ' + JSON.stringify(s));
    await page.waitForFunction(sel => document.querySelector(sel + ' > .entry-body iframe.doc-frame'), card);
    console.log('open paired card: tools carry d-max and zoom; the body frame mounts while shown');

    // The open head body never folds; only its chevron does.
    await page.locator(card + ' > .entry-panel-head > .entry-recap').click();
    s = await state(page);
    assert.deepEqual([s.open, s.aria, s.body], [true, 'true', true], 'the open head body keeps the card open');
    await page.locator(card + ' > .entry-panel-tools > .pchev').click();
    await page.waitForFunction(sel => !document.querySelector(sel).hasAttribute('data-open'), card);
    s = await state(page);
    assert.deepEqual([s.open, s.aria, s.body, s.band, s.zoom, s.dmax], [false, 'false', false, true, false, true], 'the chevron folds the body and zoom; the reply band and d-max stay');
    // The unpaired panel folds the same way.
    if (!(await plainOpen(page))) await page.locator(plain + ' > .entry-panel-head > .entry-recap').click();
    await page.waitForFunction(sel => document.querySelector(sel).hasAttribute('data-open'), plain);
    await page.locator(plain + ' > .entry-panel-tools > .pchev').click();
    await page.waitForFunction(sel => !document.querySelector(sel).hasAttribute('data-open'), plain);

    await update('log');
    await admit(page, 'LIVE-LOG-MARKER');
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    s = await state(page);
    assert.deepEqual([s.open, s.aria, s.body, s.band], [false, 'false', false, true], 'a live re-render keeps the paired fold');
    assert.equal(await plainOpen(page), false, 'a live re-render keeps the unpaired fold');
    console.log('folds survive a live re-render');

    page = await open();
    s = await state(page);
    assert.deepEqual([s.open, s.aria, s.body, s.band, s.frame], [false, 'false', false, true, false], 'a reload restores the paired fold with its frame left unmounted');
    assert.equal(await plainOpen(page), false, 'a reload restores the unpaired fold');
    await page.locator(card + ' > .entry-panel-head').click();
    await page.waitForFunction(sel => document.querySelector(sel).hasAttribute('data-open') && document.querySelector(sel + ' > .entry-body iframe.doc-frame'), card);
    s = await state(page);
    assert.deepEqual([s.open, s.aria, s.body, s.band, s.zoom], [true, 'true', true, true, true], 'expanding the remounted card mounts its frame and shows the zoom group');
    console.log('folds survive a reload; expand mounts the frame lazily');

    // Scroll the open card's top past the rail line: its head row sticks
    // under the topic head while the body still runs below it.
    const railed = await page.evaluate(async sel => {
      const p = document.querySelector(sel), head = p.querySelector(':scope > .entry-panel-head');
      let sc = p.parentElement;
      while (sc && !(/(auto|scroll)/.test(getComputedStyle(sc).overflowY) && sc.scrollHeight > sc.clientHeight)) sc = sc.parentElement;
      sc = sc || document.scrollingElement;
      const frame = () => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
      p.scrollIntoView({ block: 'start' });
      await frame();
      sc.scrollTop += 160;
      for (let i = 0; i < 30 && !head.classList.contains('wb-panel-stuck'); i++) await frame();
      const tools = p.querySelector(':scope > .entry-panel-tools'), tophead = p.closest('section.topic').querySelector(':scope > .tophead');
      const h = head.getBoundingClientRect(), t = tools.getBoundingClientRect(), top = tophead.getBoundingClientRect(), card = p.getBoundingClientRect();
      return { stuck: head.classList.contains('wb-panel-stuck'), position: getComputedStyle(head).position, toolsPosition: getComputedStyle(tools).position,
        below: h.top >= top.bottom - 1, sameRow: Math.abs(h.top - t.top) < 1, cardAbove: card.top < h.top - 1, chevron: getComputedStyle(tools.querySelector(':scope > .pchev')).position };
    }, card);
    assert.deepEqual(railed, { stuck: true, position: 'sticky', toolsPosition: 'sticky', below: true, sameRow: true, cardAbove: true, chevron: 'static' }, 'the open paired card rails its head row under the topic head');
    await page.locator('section.topic[data-topic="pair"]').evaluate(el => el.scrollIntoView({ block: 'start' }));
    console.log('the rail sticks an open paired card head with its tools');

    await page.locator(card + ' > .entry-panel-tools > .d-max').click();
    await page.waitForFunction(sel => document.querySelector(sel).hasAttribute('data-max'), card);
    s = await state(page);
    assert.deepEqual([s.max, s.open, s.position, s.body, s.band, s.dmin, s.dmax, s.zoom], [true, true, 'fixed', true, true, true, false, true], 'd-max opens the sheet with band, body, d-min and zoom');
    await page.locator(card + ' > .entry-panel-head').click();
    await page.evaluate(() => new Promise(resolve => setTimeout(resolve, 50)));
    s = await state(page);
    assert.deepEqual([s.max, s.open, s.body], [true, true, true], 'the head does not fold a maximized card');
    // Pin maximized header-body click scrolling :scope > .entry-body to top
    // for a non-framed body without folding (unified div.entry-panel[data-max]).
    const pairedMaxScroll = await page.evaluate(sel => {
      const p = document.querySelector(sel), b = p.querySelector(':scope > .entry-body');
      const wasFramed = b.classList.contains('framed');
      const pad = document.createElement('div');
      pad.style.height = '2400px';
      b.classList.remove('framed');
      b.appendChild(pad);
      b.scrollTop = 320;
      const before = b.scrollTop;
      p.querySelector(':scope > .entry-panel-head').click();
      const after = b.scrollTop;
      pad.remove();
      if (wasFramed) b.classList.add('framed');
      return { before, after, open: p.hasAttribute('data-open'), max: p.hasAttribute('data-max') };
    }, card);
    assert.equal(pairedMaxScroll.before > 0, true, 'maximized paired body scrolled before head click: ' + JSON.stringify(pairedMaxScroll));
    assert.deepEqual([pairedMaxScroll.after, pairedMaxScroll.open, pairedMaxScroll.max], [0, true, true], 'maximized paired head click scrolls body to top without folding');
    const shell = await page.locator(card).elementHandle();

    await update('version');
    await admit(page, 'PAIRED-REPLY-TWO');
    await page.waitForFunction(sel => document.querySelector(sel + ' > .wb-pair-reply')?.textContent.includes('PAIRED-REPLY-TWO'), card).catch(async err => {
      console.error('graft state', await page.evaluate(sel => ({ html: document.querySelector(sel)?.outerHTML.slice(0, 800), boardMax: document.documentElement.hasAttribute('data-board-max') }), card));
      throw err;
    });
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    s = await state(page);
    assert.deepEqual([s.max, s.open, s.aria, s.position, s.body, s.band, s.dmin], [true, true, 'true', 'fixed', true, true, true], 'a changed live version keeps the paired sheet open and maximized');
    assert.equal(await shell.evaluate((n, sel) => n === document.querySelector(sel), card), true, 'the sheet keeps its shell across the version');
    await assertDashboardPairedLongNote(page, card);
    console.log('the sheet survives a changed live version (sheetkeep)');

    await page.locator(card + ' > .entry-panel-tools > .d-min').click();
    await page.waitForFunction(sel => !document.querySelector(sel).hasAttribute('data-max'), card);
    s = await state(page);
    assert.deepEqual([s.max, s.open, s.position === 'fixed', s.body, s.band, s.dmin, s.dmax], [false, true, false, true, true, false, true], 'd-min returns the open card to the board');
    // Verify the same maximized head-click scroll-to-top and no-fold contract on the standalone panel.
    await page.locator(plain + ' > .entry-panel-tools > .d-max').click();
    await page.waitForFunction(sel => document.querySelector(sel).hasAttribute('data-max'), plain);
    const plainMaxScroll = await page.evaluate(sel => {
      const p = document.querySelector(sel), b = p.querySelector(':scope > .entry-body');
      const wasFramed = b.classList.contains('framed');
      const pad = document.createElement('div');
      pad.style.height = '2400px';
      b.classList.remove('framed');
      b.appendChild(pad);
      b.scrollTop = 320;
      const before = b.scrollTop;
      p.querySelector(':scope > .entry-panel-head').click();
      const after = b.scrollTop;
      pad.remove();
      if (wasFramed) b.classList.add('framed');
      return { before, after, open: p.hasAttribute('data-open'), max: p.hasAttribute('data-max'), pchevHidden: getComputedStyle(p.querySelector(':scope > .entry-panel-tools > .pchev')).display === 'none' };
    }, plain);
    assert.equal(plainMaxScroll.before > 0, true, 'maximized standalone body scrolled before head click: ' + JSON.stringify(plainMaxScroll));
    assert.deepEqual([plainMaxScroll.after, plainMaxScroll.open, plainMaxScroll.max, plainMaxScroll.pchevHidden], [0, true, true, true], 'maximized standalone head click scrolls body to top without folding and hides pchev');
    await page.locator(plain + ' > .entry-panel-tools > .d-min').click();
    await page.waitForFunction(sel => !document.querySelector(sel).hasAttribute('data-max'), plain);
    assert.deepEqual(errors, []);
    console.log('d-min returns the card');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
