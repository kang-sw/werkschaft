// Run through TestWhiteboardReplyPairBrowser on a disposable daemon.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, output, idsJSON] = process.argv.slice(2);
const ids = JSON.parse(idsJSON);
const url = new URL(base);
assert(['localhost', '127.0.0.1', '[::1]'].includes(url.hostname) && url.port !== '29417');
async function activeSessionFrame(tab) {
  const deadline = Date.now() + 15000;
  while (Date.now() < deadline) {
    const el = tab.locator('iframe.sframe.on');
    if (await el.count()) {
      const handle = await el.elementHandle();
      const frame = handle && await handle.contentFrame();
      if (frame && await frame.locator('html').getAttribute('data-mode').catch(() => null) === 'history') return frame;
    }
    await new Promise(resolve => setTimeout(resolve, 40));
  }
  assert.fail('active production session frame did not reach history mode');
}
async function until(fn, label, ms = 8000) {
  const deadline = Date.now() + ms;
  let last;
  while (Date.now() < deadline) {
    last = await fn();
    if (last) return last;
    await new Promise(resolve => setTimeout(resolve, 30));
  }
  assert.fail(label + ' (last: ' + JSON.stringify(last) + ')');
}
const rects = (page, sel) => page.evaluate(s => {
  const el = document.querySelector(s);
  if (!el) return null;
  const r = el.getBoundingClientRect(), cs = getComputedStyle(el);
  return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, height: r.height, display: cs.display, visibility: cs.visibility, bg: cs.backgroundColor, border: cs.borderTopWidth };
}, sel);
const overflow = page => page.evaluate(() => [...document.querySelectorAll('.wbeffects, .wbupdate-pair, .wbupdate-reply')]
  .filter(n => n.scrollWidth > n.clientWidth + 1).map(n => n.className));
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['dark', 'light']) {
      const tab = await browser.newPage({ viewport: { width: 1280, height: 900 }, reducedMotion: 'reduce', locale: 'en-US', colorScheme: theme });
      tab.setDefaultTimeout(15000);
      const errors = [], consoleErrors = [];
      tab.on('console', m => { if (m.type() === 'error' && !/\/api\/(locks|alerts\/history)\b/.test(m.location().url || '')) consoleErrors.push(m.text() + ' ' + JSON.stringify(m.location())); });
      tab.on('pageerror', e => errors.push(e.message));
      await tab.route('**/favicon.ico', route => route.fulfill({ status: 204 }));
      // startIndexedDaemon leaves d.config nil, so /api/config/snapshot returns 500.
      await tab.route('**/api/config/snapshot?**', route => route.fulfill({ json: { entries: [], scope: new URL(route.request().url()).searchParams.get('scope') } }));
      await tab.goto(base + '/s/boardsession');
      const page = await activeSessionFrame(tab);
      const convo = page.locator('#convo');
      if (!(await convo.isVisible())) await page.locator('#tabbar [data-tab="convo"], #conv-sys-group [data-tab-id="main"]').first().click();
      await convo.waitFor({ state: 'visible' });
      await tab.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
      await page.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
      await page.locator('.wbupdate-pair').waitFor({ state: 'attached' });

      // One merged card: bar on top, the reply band, then the preview.
      assert.equal(await page.locator('.wbupdate-pair').count(), 1, theme + ': one pair card');
      const bar = '.wbupdate-pair > div.wbupdate-pair-bar', band = '.wbupdate-pair > .wbupdate-pair-band', pbody = '.wbupdate-pair > .wbupdate-pair-body';
      assert.equal(await page.locator(bar).getAttribute('aria-expanded'), null, theme + ': static header has no aria-expanded');
      assert.equal(await page.locator('.wbupdate-pair').getAttribute('data-open'), null, theme + ': pair card has no data-open');
      assert.equal(await page.locator('.wbupdate-pair .wbupdate-pair-chev').count(), 0, theme + ': pair card has no chevron');
      assert.equal(await page.locator('.wbupdate-pair button.wbupdate-pair-bar').count(), 0, theme + ': pair card has no button header');
      let b = await rects(page, bar), r = await rects(page, band), p = await rects(page, pbody);
      assert(b && r && p, theme + ': bar, band and body present');
      assert(b.bottom <= r.top + 0.5 && r.bottom <= p.top + 0.5, `${theme}: bar above band above preview ${JSON.stringify({ b, r, p })}`);
      assert(b.height > 0 && r.height > 0 && p.height > 0, theme + ': all three visible');
      assert(/PAIRED-REPLY/.test(await page.locator(band).textContent()), theme + ': the first reply is the band');
      assert.equal(await page.locator('.wbupdate-pair .wbupdate-rechip').count(), 0, theme + ': the pair card carries no chip');
      assert.equal(await page.locator('.wbupdate-pair .wbupdate-pair-pid').textContent().then(s => s.trim()), '#p2', theme + ': bar shows the panel id');
      assert.equal(r.border, '0px', theme + ': borderless band');
      assert.notEqual(b.bg, r.bg, theme + ': bar and band are distinct tonal surfaces');
      assert(await page.locator('.wbupdate-pair .wbupdate-reply-about').count() === 1, theme + ': about strip kept in the band');

      // Standalone replies keep their chips; the pair's reply is not repeated.
      assert.equal(await page.locator('.wbupdate-reply').count(), 5, theme + ': five reply blocks in total');
      const second = page.locator('.wbupdate-reply').filter({ hasText: 'SECOND-REPLY' });
      const later = page.locator('.wbupdate-reply').filter({ hasText: 'LATER-REPLY' });
      const cross = page.locator('.wbupdate-reply').filter({ hasText: 'CROSS-REPLY' });
      const pending = page.locator('.wbupdate-reply').filter({ hasText: 'PENDING-REPLY' });
      assert.equal(await second.locator('xpath=ancestor::*[contains(@class,"wbupdate-pair")]').count(), 0, theme + ': second reply stays standalone');
      const secondChip = second.locator('.wbupdate-reply-foot a.wbupdate-rechip');
      assert.equal(await secondChip.getAttribute('data-wb-jump'), ids.v1, theme + ': second reply chip pins the version');
      assert.equal(await secondChip.locator('.pid').textContent(), '#p2');
      const laterChip = later.locator('.wbupdate-reply-foot a.wbupdate-rechip');
      assert.equal(await laterChip.getAttribute('data-wb-jump'), ids.notes, theme + ': later-turn reply chip pins the earlier version');
      assert.equal(await laterChip.getAttribute('data-wb-quiet'), '1');
      const crossChip = cross.locator('.wbupdate-reply-foot a.wbupdate-rechip');
      assert.equal(await crossChip.getAttribute('data-wb-jump'), ids.design, theme + ': cross-topic reply chip pins the other topic panel version');
      assert.equal(await crossChip.getAttribute('data-wb-quiet'), '1');
      assert.equal(await crossChip.getAttribute('data-wb-topic'), null, theme + ': cross-topic chip is board-wide, not scoped to reply topic');
      assert.equal(await crossChip.locator('.pid').textContent(), '#' + ids.designPanel);
      const pendChip = pending.locator('.wbupdate-reply-foot .wbupdate-rechip.pending');
      assert.equal(await pendChip.count(), 1, theme + ': pending chip');
      assert.equal(await pendChip.getAttribute('aria-disabled'), 'true');
      assert.equal(await pendChip.evaluate(n => n.tagName), 'SPAN', theme + ': pending chip is inert, not a link');
      assert(/ghost/.test(await pendChip.textContent()), theme + ': pending chip names the stem');

      // Preview body stays permanently expanded and clipped to four lines.
      p = await rects(page, pbody);
      assert(p && p.height > 0 && p.display !== 'none' && p.visibility === 'visible', theme + ': preview always visible ' + JSON.stringify(p));
      const clipped = await page.evaluate(() => { const e = document.querySelector('.wbupdate-pair-body .wbupdate-panel-body'); return e.scrollHeight > e.clientHeight + 1; });
      assert(clipped, theme + ': long preview is clipped to its four lines');
      await page.locator('.wbeffects').filter({ has: page.locator('.wbupdate-pair') }).first().screenshot({ path: path.join(output, `reply-pair-${theme}.png`) });

      for (const width of [480, 1280]) {
        await tab.setViewportSize({ width, height: 900 });
        if (!(await convo.isVisible())) await page.locator('#tabbar [data-tab="convo"], #conv-sys-group [data-tab-id="main"]').first().click();
        await page.evaluate(() => new Promise(res => requestAnimationFrame(() => requestAnimationFrame(res))));
        assert.deepEqual(await overflow(page), [], `${theme}: no overflow at ${width}px`);
      }

      // Real board navigation through a spy on the board owner's loadTarget: the
      // resolved chip asks for its pinned version in quiet mode and leaves the
      // board panel closed, the plain #eN jump is not quiet, and the pending
      // chip adds no navigation of its own.
      await page.evaluate(() => {
        window.__lt = [];
        const h = window.wbHistory, orig = h.loadTarget;
        window.__mountTarget = id => orig.call(h, document, id, null, false, { quiet: true });
        h.loadTarget = function (root, id, unfold, fetched, opts) { window.__lt.push([id, opts || null]); return orig.apply(this, arguments); };
      });
      const calls = () => page.evaluate(() => window.__lt.splice(0));
      const panelOpen = id => page.evaluate(i => { const d = document.querySelector('[id="' + i + '"] div.entry-panel'); return d ? window.wbPanel.isOpen(d) : null; }, id);
      // A panel may be off the live DOM: its topic collapsed by virtualization,
      // or its row still folded in a history gap. Mount it (bypassing the spy),
      // then close and read it back in one evaluate.
      const closeBoardPanel = async (id, label) => {
        try {
          return await until(() => page.evaluate(i => {
            const find = () => document.querySelector('[id="' + i + '"] div.entry-panel');
            window.WsBoardVirtual?.hydrateForTarget?.(i);
            if (!find()) window.__mountTarget(i);
            const d = find();
            if (!d) return null;
            window.wbPanel.setOpen(d, false);
            d.classList.remove('flash');
            return { open: window.wbPanel.isOpen(d) };
          }, id), label);
        } catch (err) {
          const state = await page.evaluate(i => {
            const el = document.querySelector('[id="' + i + '"]');
            const topics = el ? [el.closest('section.topic')].filter(Boolean) : [...document.querySelectorAll('section.topic[data-topic]')];
            return { element: !!el, panel: !!el?.querySelector('div.entry-panel'), topics: topics.map(t => ({
              topic: t.getAttribute('data-topic'), virtual: t.getAttribute('data-wb-virtual'), stub: t.getAttribute('data-wb-stub'),
              offwindow: t.getAttribute('data-wb-offwindow'), articles: t.querySelectorAll('article').length,
              panels: t.querySelectorAll('div.entry-panel').length, gaps: t.querySelectorAll('.history-gap').length })) };
          }, id);
          throw new Error(err.message + ' ' + id + ' ' + JSON.stringify(state));
        }
      };
      // Clicking the static paired header jumps non-quietly to the paired panel
      // ID (p2), not the entry ID (ids.v1), and leaves the preview expanded.
      await page.locator(bar).click();
      await until(() => page.evaluate(() => window.__lt.length > 0), theme + ': paired header click reaches the board owner');
      const headerCalls = await calls();
      assert.deepEqual(headerCalls, [['p2', null]], theme + ': paired header click navigates non-quietly to panel p2, not entry ' + ids.v1);
      const pairStatus = await page.locator('.wbupdate-pair').locator('xpath=ancestor::section[contains(@class,"wbupdate-topic")]').locator('.wbupdate-status').textContent();
      assert.equal((pairStatus || '').trim(), '', theme + ': paired header jump shows no elementmissing status');
      p = await rects(page, pbody);
      assert(p && p.height > 0 && p.display !== 'none' && p.visibility === 'visible', theme + ': preview remains visible after header click');
      // Board panels render open; close this one so "stays closed" is a real check.
      assert.equal((await closeBoardPanel(ids.notes, theme + ': board panel available to close')).open, false, theme + ': board panel closed before the chip click');
      await laterChip.click();
      await until(() => page.evaluate(i => !!document.activeElement && document.activeElement.id === i, ids.notes), theme + ': the chip focuses the pinned board entry');
      assert.deepEqual(await calls(), [[ids.notes, { quiet: true }]], theme + ': chip navigates quietly to the pinned version');
      assert.equal(await panelOpen(ids.notes), false, theme + ': a quiet chip jump leaves the board panel closed');
      // Cross-topic .wbupdate-rechip: lands quietly on the other topic's panel,
      // keeps the panel closed, flashes it, and shows no elementmissing status.
      assert.equal((await closeBoardPanel(ids.design, theme + ': cross-topic board panel available to close')).open, false, theme + ': cross-topic board panel closed before chip click');
      await crossChip.click();
      await until(() => page.evaluate(i => !!document.activeElement && document.activeElement.id === i, ids.design), theme + ': cross-topic chip focuses the other topic panel entry');
      assert.deepEqual(await calls(), [[ids.design, { quiet: true }]], theme + ': cross-topic chip navigates quietly to the pinned version');
      assert.equal(await panelOpen(ids.design), false, theme + ': cross-topic chip leaves the other topic panel closed');
      assert.equal(await page.evaluate(i => !!document.querySelector('[id="' + i + '"] div.entry-panel.flash'), ids.design), true, theme + ': cross-topic chip flashes the other topic panel');
      const crossStatus = await cross.locator('xpath=ancestor::section[contains(@class,"wbupdate-topic")]').locator('.wbupdate-status').textContent();
      assert.equal((crossStatus || '').trim(), '', theme + ': cross-topic chip shows no elementmissing status');
      await second.locator('.wbupdate-reply-jump').click();
      await until(() => page.evaluate(() => window.__lt.length > 0), theme + ': the #eN jump reaches the board owner');
      assert.deepEqual((await calls()).map(c => c[1]), [null], theme + ': a plain #eN jump is not quiet');
      await pendChip.click({ force: true });
      await new Promise(r => setTimeout(r, 400));
      // Inert: no pin to jump to, so the click only falls through to the reply
      // row's own-entry jump (as clicking its prose does), never a quiet jump.
      assert.deepEqual(await calls(), [['e90', null]], theme + ': the pending chip adds no navigation of its own');
      assert.deepEqual(errors, []);
      assert.deepEqual(consoleErrors, []);
      console.log(`PASS ${theme}: merged card order, static header jump, preview always visible, chips (resolved/pending), quiet navigation, no overflow`);
      await tab.close();
    }
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
