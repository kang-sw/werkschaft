const assert = require('node:assert/strict');
const GLOBAL_KEY = 'ws.dashboard.bgal.global', STORE_PREFIX = 'ws.dashboard.cards.';

async function runSelectionScenarios(browser, { base, newCtx, openShell, clearDaemonState, apiPost, seedStorage, waitCount, gDot, sDots, waitPos, mirror, swapToSession }) {
    {
      let gpId = '';
      {
        const prep = await newCtx(browser);
        const { page } = await openShell(prep, base, 'livesession');
        await clearDaemonState(page);
        gpId = (await apiPost(page, { action: 'add', kind: 'scratchpad', title: 'PrecPanel', data: { text: 'prec' } })).body.panel.id;
        await prep.close();
      }
      const emptyStore = { cards: [], topics: [], gallery: { v: 1, active: null, pages: [], rev: 1 } };
      const topicStore = topic => ({ cards: [], topics: [{ n: topic, p: 1, a: 0, b: 0 }], gallery: { v: 1, active: 'p1', pages: [{ id: 'p1', root: { topic } }], rev: 1 } });
      {
        const ctx = await newCtx(browser);
        await seedStorage(ctx, { [GLOBAL_KEY]: gpId, [STORE_PREFIX + 'livesession']: emptyStore });
        const { page, errors } = await openShell(ctx, base, 'livesession');
        await waitCount(page.locator(`.gal-global-page[data-global="${gpId}"][data-active]`), 1, '2a wide cold mount restores global');
        assert.equal(await page.locator(`.gal-dot.global[data-global="${gpId}"].active`).count(), 1);
        assert.deepEqual(errors, [], '2a zero errors');
        await ctx.close();
      }
      {
        const ctx = await newCtx(browser);
        await seedStorage(ctx, { [GLOBAL_KEY]: gpId, [STORE_PREFIX + 'livesession']: topicStore('alpha') });
        const { page, errors } = await openShell(ctx, base, 'livesession');
        await waitCount(gDot(page, gpId), 1, '2b global loaded');
        await waitCount(page.locator(`.gal-global-page[data-global="${gpId}"][data-active]`), 1, '2b global migration wins over session memory');
        await sDots(page).first().click();
        await waitPos(page, 0, '2b session cursor restores page');
        await gDot(page, gpId).click();
        await waitCount(page.locator(`.gal-global-page[data-global="${gpId}"][data-active]`), 1, '2b click switches to global');
        assert.equal(await page.evaluate(k => localStorage.getItem(k), GLOBAL_KEY), gpId);
        await sDots(page).first().click();
        await waitPos(page, 0, '2b click switches back to session');
        assert.deepEqual(await page.evaluate(() => JSON.parse(localStorage.getItem('ws.dashboard.bgal.cursor'))), {scope:'session'});
        assert.equal(await page.evaluate(k => localStorage.getItem(k), GLOBAL_KEY), gpId, 'legacy key stays untouched');
        assert.deepEqual(errors, [], '2b zero errors');
        await ctx.close();
      }
      {
        const ctx = await newCtx(browser, 960, 800);
        await seedStorage(ctx, { [GLOBAL_KEY]: gpId, [STORE_PREFIX + 'livesession']: emptyStore });
        const { page, errors } = await openShell(ctx, base, 'livesession');
        await waitCount(mirror(page, `.gal-dot.global[data-global="${gpId}"]`), 1, '2c global loaded in the one-column strip');
        assert.equal(await page.evaluate(() => getComputedStyle(document.querySelector('#bgal > .gal-rail')).display), 'none', '2c one column hides the rail');
        await waitCount(page.locator(`.gal-global-page[data-global="${gpId}"][data-active]`), 1, '2c narrow restores migrated global');
        assert.deepEqual(errors, [], '2c zero errors');
        await ctx.close();
      }
      {
        const ctx = await newCtx(browser);
        await seedStorage(ctx, { [STORE_PREFIX + 'livepeer']: topicStore('Plan') });
        const { tab, page, errors } = await openShell(ctx, base, 'livesession');
        await waitCount(gDot(page, gpId), 1, '2d global loaded');
        await gDot(page, gpId).click();
        await waitCount(page.locator(`.gal-global-page[data-global="${gpId}"][data-active]`), 1, '2d global active');
        await page.evaluate(() => { window.__warmMarker = 'keep'; });
        await swapToSession(tab, page, 'livepeer');
        assert.equal(await page.evaluate(() => window.__warmMarker), 'keep', '2d warm swap kept document');
        await waitCount(page.locator(`.gal-global-page[data-global="${gpId}"][data-active]`), 1, '2d global stays active across warm swap');
        assert.equal(await sDots(page).count(), 1, '2d livepeer retains own session page');
        assert.deepEqual(errors, [], '2d zero errors');
        await ctx.close();
      }

    }
}
module.exports = { runSelectionScenarios };
