'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const playwright = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, controlBase, output] = process.argv.slice(2);
const errors = [];
const unexpected = [];

function write(name, value) {
  fs.writeFileSync(path.join(output, name + '.json'), JSON.stringify(value, null, 2));
}

async function until(fn, msg, limit = 8000) {
  const start = Date.now();
  while (Date.now() - start < limit) {
    if (await fn()) return;
    await new Promise(r => setTimeout(r, 40));
  }
  throw new Error('timed out: ' + msg);
}

(async () => {
  const browser = await playwright.chromium.launch({ headless: true });
  let context = null, tab = null, page = null;
  try {
    const allowed = [new URL(base).host, new URL(controlBase).host];
    context = await browser.newContext({ viewport: { width: 2800, height: 1000 }, colorScheme: 'light' });
    const reqs = [];
    const wsLog = [];
    const conLog = [];
    tab = await context.newPage();
    tab.on('console', m => conLog.push(m.type() + ':' + m.text()));
    tab.on('requestfailed', req => reqs.push('FAIL ' + req.url() + ' ' + (req.failure() && req.failure().errorText)));
    tab.on('websocket', ws => {
      wsLog.push('open:' + ws.url());
      ws.on('framereceived', f => wsLog.push('recv:' + String(f.payload).slice(0, 120)));
      ws.on('close', () => wsLog.push('close:' + ws.url()));
    });
    tab.on('request', req => {
      const url = req.url();
      reqs.push(req.method() + ' ' + url);
      if ((url.startsWith('http://') || url.startsWith('https://')) && !allowed.includes(new URL(url).host)) {
        unexpected.push(url);
      }
    });
    tab.on('pageerror', e => errors.push({ message: e.message, stack: e.stack }));

    async function action(id, kind) {
      const res = await fetch(`${controlBase}/action?id=${encodeURIComponent(id)}&action=${encodeURIComponent(kind)}`, { method: 'POST' });
      assert.equal(res.status, 200);
    }

    async function load(id) {
      await tab.goto(`${base}/s/${id}`);
      await until(async () => {
        const handle = await tab.locator('iframe.sframe.on').elementHandle();
        page = handle && await handle.contentFrame();
        return page && (await page.locator('.board-toolbar').count()) > 0;
      }, 'active session frame');
      await page.locator('.board-toolbar').waitFor({ state: 'attached' });
      if (!(await page.locator('#bcol').isVisible())) {
        await page.locator('#tabbar [data-tab="board"], #conv-right-group [data-cv-right="board"]').first().click();
      }
      await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
      await until(async () => await page.evaluate(() => document.documentElement.getAttribute('data-gal') === 'col'), '4-column gallery active');
    }

    async function select(value) {
      await page.locator(`.board-state-inline .board-state-radio[data-filter="${value}"]`).click();
      await until(async () => await page.locator(`.board-state-radio[data-filter="${value}"]`).getAttribute('aria-checked') === 'true', 'filter selected ' + value);
    }

    async function boardStateCheck(value) {
      const nodes = await page.locator('#r-board section.topic[data-topic]').evaluateAll(els => els.map(n => ({
        name: n.dataset.topic,
        state: n.dataset.state || '',
        closed: n.classList.contains('closed'),
        asks: n.dataset.openAsks === 'true',
        tickets: n.dataset.openTickets === 'true',
        filtered: n.hasAttribute('data-state-filtered'),
        display: getComputedStyle(n).display
      })));
      for (const n of nodes) {
        const visible = value !== 'cards' && (value === 'all' || (value === 'asks' ? n.asks : value === 'tickets' ? n.tickets : n.closed ? value === 'closed' : value === 'open' || (value !== 'closed' && n.state === value)));
        assert.equal(n.filtered, !visible, 'board topic ' + n.name + ' filtered mismatch under ' + value);
        if (!visible) assert.equal(n.display, 'none', 'filtered board topic display none: ' + n.name);
        else assert.notEqual(n.display, 'none', 'visible board topic rendered: ' + n.name);
      }
    }

    async function pinnedVisible(name) {
      const loc = page.locator(`#bgal section.topic[data-topic="${name}"]`);
      assert.equal(await loc.count(), 1, name + ' is in pinned gallery');
      const state = await loc.evaluate(n => ({
        filtered: n.hasAttribute('data-state-filtered'),
        display: getComputedStyle(n).display,
        rect: n.getBoundingClientRect()
      }));
      assert.equal(state.filtered, false, name + ' in #bgal must not have data-state-filtered');
      assert.notEqual(state.display, 'none', name + ' in #bgal must not be display:none');
      assert(state.rect.width > 0 && state.rect.height > 0, name + ' in #bgal has visible box');
    }

    await action('filterordinary', 'reset');
    await load('filterordinary');
    await select('all');

    // 1. Pin implementing0 into Pinned Panel Gallery, then apply every non-matching board filter.
    const impl0 = page.locator('section.topic[data-topic="implementing0"]');
    await impl0.locator('.tpin').click();
    await until(async () => await page.locator('#bgal section.topic[data-topic="implementing0"]').count() === 1, 'implementing0 pinned into #bgal');

    for (const f of ['waiting', 'discussing', 'asks', 'tickets', 'closed', 'cards', 'awaiting-confirmation', 'open']) {
      await select(f);
      await pinnedVisible('implementing0');
      await boardStateCheck(f);
    }

    // 2. Pin discussing1 while discussing filter is active, then switch to non-matching waiting filter.
    await select('discussing');
    const disc1 = page.locator('#r-board section.topic[data-topic="discussing1"]');
    await disc1.locator('.tpin').click();
    await until(async () => await page.locator('#bgal section.topic[data-topic="discussing1"]').count() === 1, 'discussing1 pinned while filtered');
    await pinnedVisible('discussing1');
    await pinnedVisible('implementing0');

    await select('waiting');
    await pinnedVisible('discussing1');
    await pinnedVisible('implementing0');
    await boardStateCheck('waiting');

    // 3. SSE update while filtered keeps pinned gallery cards visible while updating board filter.
    await action('filterordinary', 'transition');
    const apply = page.locator('.oq-updates');
    await until(async () => {
      if (await apply.count() && await apply.first().isVisible()) return true;
      const wc = await page.locator('.board-state-radio[data-filter="waiting"] .board-state-count').textContent();
      return wc.trim() === '0';
    }, 'SSE update offered or admitted').catch(async err => {
      const diag = await page.evaluate(() => ({
        url: location.href,
        stream: window.WsStreamState && window.WsStreamState(),
        booting: window.wsDashboardBooting,
        wc: document.querySelector('.board-state-radio[data-filter="waiting"] .board-state-count')?.textContent,
        oq: [...document.querySelectorAll('.oq-updates')].map(el => ({ hidden: el.hidden, text: el.textContent, parentHidden: el.parentElement && el.parentElement.hidden, disp: getComputedStyle(el).display })),
        w0: document.querySelector('#r-board section.topic[data-topic="waiting0"]')?.getAttribute('data-state')
      }));
      throw new Error(err.message + ' diag=' + JSON.stringify(diag) + ' ws=' + JSON.stringify(wsLog) + ' con=' + JSON.stringify(conLog.slice(-10)) + ' reqs=' + JSON.stringify(reqs.slice(-15)));
    });
    if (await apply.count() && await apply.first().isVisible()) await apply.first().click();
    await until(async () => (await page.locator('.board-state-radio[data-filter="waiting"] .board-state-count').textContent()).trim() === '0', 'waiting count drops to 0 after transition');
    await until(async () => (await page.locator('#r-board section.topic[data-topic="waiting0"][data-state="discussing"]').count()) === 1, 'SSE state transition landed');
    await pinnedVisible('discussing1');
    await pinnedVisible('implementing0');
    await boardStateCheck('waiting');

    // 4. Reload with persisted waiting filter keeps both pinned gallery cards visible.
    await tab.reload();
    await until(async () => {
      const handle = await tab.locator('iframe.sframe.on').elementHandle();
      page = handle && await handle.contentFrame();
      return page && (await page.locator('.board-state-radio[data-filter="waiting"]').getAttribute('aria-checked')) === 'true';
    }, 'persisted waiting filter after reload');
    await pinnedVisible('discussing1');
    await pinnedVisible('implementing0');
    await boardStateCheck('waiting');

    // 5. Switch to the gallery page holding implementing0 and unpin it back to the filtered board.
    const firstDot = page.locator('#bgal .gal-dot.page').first();
    if (await firstDot.count()) await firstDot.click();
    await page.locator('#bgal section.topic[data-topic="implementing0"] .tpin').click();
    await until(async () => (await page.locator('#r-board section.topic[data-topic="implementing0"]').count()) === 1, 'implementing0 unpinned back to board');
    await pinnedVisible('discussing1');
    await boardStateCheck('waiting');

    // 6. Clearing filter back to all shows unpinned implementing0 again on main board.
    await select('all');
    await boardStateCheck('all');
    await pinnedVisible('discussing1');

    assert.deepEqual(errors, [], 'no page errors');
    assert.deepEqual(unexpected, [], 'no external requests');
    write('result', { ok: true });
    console.log('PASS pinned cards ignore board filter in Chromium');
  } finally {
    if (context) await context.close();
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
